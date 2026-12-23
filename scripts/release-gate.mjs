import { execFileSync } from 'node:child_process';
import { appendFileSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { classifyPaths } from './ci-scope.mjs';
import { validateReleaseManifest } from './verify-ci.mjs';

const manifest = '.release-please-manifest.json';
const stable = /^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/;
const catalogs = ['16.0', '16.6', '16.12'].map(v => `record-platform-pg16-catalog (postgres:${v})`);
const required = ['changes', 'go', 'web', 'web-browser', 'docker-image', ...catalogs];

function check(ok, message) {
  if (!ok) throw new Error(message);
}

function newer(tag, previous) {
  check(stable.test(tag) && stable.test(previous), 'Expected stable release tags');
  const old = previous.slice(1).split('.');
  for (const [i, part] of tag.slice(1).split('.').entries()) {
    if (part !== old[i]) return BigInt(part) > BigInt(old[i]);
  }
  return false;
}

function git(...args) {
  return execFileSync('git', args, { encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 });
}

// Each comparison is local to one first-parent transition. A browser-only
// change cannot supply evidence for an earlier backend change.
export function lineage(sha) {
  const chain = [];
  for (;;) {
    const parent = git('rev-parse', `${sha}^1`).trim();
    const paths = git('diff', '--name-only', '--no-renames', '-z', parent, sha, '--').split('\0').slice(0, -1);
    const scope = classifyPaths(paths);
    chain.push({ sha, scope });
    if (Object.values(scope).every(Boolean)) return chain;
    sha = parent;
  }
}

async function api(path, { method = 'GET', body, optional = false } = {}) {
  const token = path.startsWith('actions/') ? process.env.CI_TOKEN : process.env.GH_TOKEN;
  const response = await fetch(`https://api.github.com/repos/${process.env.GITHUB_REPOSITORY}/${path}`, {
    method, headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
    body: JSON.stringify(body), signal: AbortSignal.timeout(30000),
  });
  if (optional && response.status === 404) return null;
  check(response.ok, `${method} ${path}: HTTP ${response.status}`);
  if (response.status !== 204) return response.json();
}

async function currentRun(get, repo, sha) {
  const result = await get(`actions/workflows/ci.yml/runs?branch=main&event=push&head_sha=${sha}&per_page=100`);
  check(result.total_count === result.workflow_runs.length, 'Incomplete workflow history');
  for (const run of result.workflow_runs) {
    check(run.path === '.github/workflows/ci.yml' && run.event === 'push' && run.head_branch === 'main' &&
      run.repository.full_name === repo && run.head_repository.full_name === repo && run.head_sha === sha &&
      Number.isSafeInteger(run.id) && Number.isSafeInteger(run.run_number) && run.run_attempt > 0, `Wrong CI identity for ${sha}`);
  }
  return result.workflow_runs.sort((a, b) => b.run_number - a.run_number)[0];
}

async function effectiveJobs(get, run, scope) {
  const jobs = new Map();
  let count = 0;
  for (let page = 1;; page++) {
    const data = await get(`actions/runs/${run.id}/jobs?filter=all&per_page=100&page=${page}`);
    for (const job of data.jobs) {
      check(job.run_id === run.id && job.head_sha === run.head_sha && Number.isInteger(job.run_attempt) &&
        job.run_attempt >= 1 && job.run_attempt <= run.run_attempt, `Invalid job identity: ${job.name}`);
      const prev = jobs.get(job.name);
      check(prev?.run_attempt !== job.run_attempt, `Duplicate job: ${job.name}`);
      if (!prev || prev.run_attempt < job.run_attempt) jobs.set(job.name, job);
    }
    count += data.jobs.length;
    if (count === data.total_count) break;
    check(count < data.total_count && data.jobs.length > 0, 'Incomplete CI jobs');
  }
  check([...jobs.values()].some(job => job.run_attempt === run.run_attempt), 'Missing current attempt');
  function success(name, step) {
    const job = jobs.get(name);
    check(job?.status === 'completed' && job.conclusion === 'success' &&
      (!step || job.steps.some(s => s.name === step && s.conclusion === 'success')), `Missing successful ${name} ${step ?? ''}`);
  }
  for (const name of required) success(name);
  if (scope.go) success('go-check');
  if (scope.web) success('web', 'Verify Web');
  if (scope.image) success('docker-image', 'Build candidate image without publishing');
  if (scope.browser) for (const shard of [1, 2]) success(`web-browser-shard (${shard})`);
  if (scope.postgres) {
    success('business-postgres');
    for (const name of catalogs) success(name, 'Run strict PG16 catalog evidence');
  }
}

export async function qualify(get, repo, chain, { wait = false, historical = false } = {}) {
  const deadline = Date.now() + 90 * 60_000;
  const evidence = [];
  let expired = false;
  for (const { sha, scope } of chain) {
    let run = await currentRun(get, repo, sha);
    while (wait && run?.status !== 'completed' && Date.now() < deadline) {
      console.log(`Waiting for push/main CI ${sha} (${run?.status ?? 'not visible'})`);
      await delay(30000);
      run = await currentRun(get, repo, sha);
    }
    if (!run && historical) {
      expired = true;
      continue;
    }
    check(run?.status === 'completed' && run.conclusion === 'success', `No successful current CI for ${sha}`);
    await effectiveJobs(get, run, scope);
    evidence.push(run);
  }
  for (const run of evidence.reverse()) {
    const now = await currentRun(get, repo, run.head_sha);
    check(now?.id === run.id && now.run_attempt === run.run_attempt && now.status === 'completed' &&
      now.conclusion === 'success', `CI changed for ${run.head_sha}`);
    console.log(`Verified ${run.head_sha} run ${run.id} attempt ${run.run_attempt}`);
  }
  return expired;
}

async function tagCommit(get, tag) {
  const ref = await get(`git/ref/tags/${tag}`, { optional: true });
  if (!ref) return null;
  let { object } = ref;
  while (object.type === 'tag') object = (await get(`git/tags/${object.sha}`)).object;
  check(object.type === 'commit', `Invalid release tag ${tag}`);
  return object.sha;
}

function publicRelease(release, tag, sha) {
  check(release?.tag_name === tag && release.target_commitish === sha && release.draft === false &&
    release.prerelease === false && Number.isSafeInteger(release.id) && Date.parse(release.published_at) > 0,
  `Expected published ${tag} at ${sha}`);
}

export async function createRelease(get, { repo, tag, sha, notes, chain }) {
  const prs = (await get(`commits/${sha}/pulls`)).filter(pr => pr.merge_commit_sha === sha && pr.merged_at &&
    pr.base.repo.full_name === repo && pr.base.ref === 'main' && pr.head.repo?.full_name === repo &&
    pr.head.ref === 'release-please--branches--main');
  check(prs.length === 1 && prs[0].title === `chore(main): release ${tag.slice(1)}`, 'Expected one merged release PR');
  const pr = prs[0];
  const labels = pr.labels.map(label => label.name);
  const pending = labels.includes('autorelease: pending');
  const tagged = labels.includes('autorelease: tagged');
  check(pending || tagged, 'Missing Release Please label');
  const path = `releases/tags/${tag}`;
  let release = await get(path, { optional: true });
  if (!release) {
    check(pending && !tagged, 'Cannot recreate a tagged release');
    await qualify(get, repo, chain, { wait: true });
    const latest = await get('releases/latest');
    const existing = await tagCommit(get, tag);
    check(existing === null || existing === sha, 'Tag points to another commit');
    release = await get('releases', { method: 'POST', body: {
      tag_name: tag, target_commitish: sha, name: tag, body: notes, draft: false, prerelease: false,
      make_latest: String(newer(tag, latest.tag_name)),
    } });
  }
  publicRelease(release, tag, sha);
  check(await tagCommit(get, tag) === sha, 'Published tag changed');
  const base = `issues/${pr.number}/labels`;
  if (!tagged) await get(base, { method: 'POST', body: { labels: ['autorelease: tagged'] } });
  if (pending) await get(`${base}/autorelease%3A%20pending`, { method: 'DELETE' });
}

export async function publication(get, { repo, tag, sha, chain, event, releaseId, eventSha, historicalMode }) {
  check(event === 'workflow_dispatch' || (event === 'release' && eventSha === sha), 'Unexpected publication source');
  const release = await get(`releases/tags/${tag}`);
  publicRelease(release, tag, sha);
  check(!releaseId || String(release.id) === releaseId, 'Release ID changed');
  const manual = event === 'workflow_dispatch';
  const historical = manual && Date.parse(release.published_at) < Date.now() - 90 * 86400000 &&
    ['sha256sums.txt', 'sha256sums.txt.minisig'].every(name => release.assets.some(a => a.name === name && a.state === 'uploaded'));
  const expired = await qualify(get, repo, chain, { historical });
  check(!historicalMode || String(expired) === historicalMode, 'Historical recovery mode changed');
  check(await tagCommit(get, tag) === sha, 'Tag/source mismatch');
  const current = await get(`releases/${release.id}`);
  publicRelease(current, tag, sha);
  check(current.id === release.id, 'Release replaced');
  const latest = !manual && (await get('releases/latest')).id === release.id;
  return { release_id: release.id, historical: expired, update_latest: latest };
}

export function releaseNotes(text, tag) {
  const sections = text.split(/(?=^## )/m).filter(section => section.startsWith(`## [${tag.slice(1)}](`));
  check(sections.length === 1, `Missing or ambiguous notes for ${tag}`);
  return sections[0].trim();
}

async function main() {
  const env = process.env;
  const sha = git('rev-parse', 'HEAD').trim();
  const repo = env.GITHUB_REPOSITORY;
  const tag = `v${validateReleaseManifest('.')['.']}`;
  const previous = `v${JSON.parse(git('show', `HEAD^1:${manifest}`))['.']}`;
  if (process.argv[2] === 'detect') {
    appendFileSync(env.GITHUB_OUTPUT, `release=${tag !== previous}\n`);
    return;
  }
  check(newer(tag, previous), 'Expected a version increase at release SHA');
  const chain = lineage(sha);
  if (env.GITHUB_EVENT_NAME === 'push') {
    check(env.GITHUB_REF === 'refs/heads/main' && sha === env.GITHUB_SHA, 'Wrong release candidate');
    const notes = releaseNotes(readFileSync('CHANGELOG.md', 'utf8'), tag);
    await createRelease(api, { repo, sha, tag, chain, notes });
    return;
  }
  const manual = env.GITHUB_EVENT_NAME === 'workflow_dispatch';
  check(manual ? env.GITHUB_REF === 'refs/heads/main' : env.GITHUB_REF === `refs/tags/${tag}`, 'Wrong event ref');
  check(tag === `v${env.VERSION}` && (!env.SOURCE_SHA || env.SOURCE_SHA === sha), 'Wrong version or checkout');
  const result = await publication(api, { repo, sha, tag, chain, event: env.GITHUB_EVENT_NAME,
    eventSha: env.GITHUB_SHA, releaseId: env.RELEASE_ID, historicalMode: env.HISTORICAL });
  for (const [name, value] of Object.entries(result)) appendFileSync(env.GITHUB_OUTPUT, `${name}=${value}\n`);
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) await main();
