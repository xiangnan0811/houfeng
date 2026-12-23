import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import test from 'node:test';
import { createRelease, lineage, publication, qualify, releaseNotes } from './release-gate.mjs';

const repo = 'example/control';
const sha = 'a'.repeat(40);
const tag = 'v1.10.0';
const chain = [{ sha, scope: {} }];
const candidate = { repo, sha, tag, chain, notes: '## [1.10.0](link)' };
const event = { ...candidate, event: 'release', eventSha: sha, releaseId: '42' };
const manual = { ...candidate, event: 'workflow_dispatch', eventSha: 'b'.repeat(40) };
const released = { id: 42, tag_name: tag, target_commitish: sha, draft: false, prerelease: false,
  published_at: '2020-01-01T00:00:00Z', assets: ['sha256sums.txt', 'sha256sums.txt.minisig'].map(name => ({ name, state: 'uploaded' })) };

function fixture() {
  const repository = { full_name: repo };
  const run = { repository, head_repository: repository, head_sha: sha, head_branch: 'main', event: 'push',
    path: '.github/workflows/ci.yml', id: 10, run_number: 7, run_attempt: 1, status: 'completed', conclusion: 'success' };
  const jobs = ['changes', 'go', 'web', 'web-browser', 'docker-image', 'record-platform-pg16-catalog (postgres:16.0)',
    'record-platform-pg16-catalog (postgres:16.6)', 'record-platform-pg16-catalog (postgres:16.12)'].map(name =>
    ({ name, run_id: 10, run_attempt: 1, head_sha: sha, status: 'completed', conclusion: 'success', steps: [] }));
  const pr = { number: 7, merge_commit_sha: sha, merged_at: released.published_at, title: 'chore(main): release 1.10.0',
    head: { ref: 'release-please--branches--main', repo: repository }, base: { ref: 'main', repo: repository },
    labels: [{ name: 'autorelease: pending' }] };
  const state = { run, runs: [run], jobs, writes: [], pr, release: null, tagSha: null, latest: { tag_name: 'v1.9.9' } };
  state.get = async (path, options = {}) => {
    if (options.method) state.writes.push([path, options.body]);
    if (path.startsWith('actions/workflows/ci.yml/runs?')) {
      assert.ok(path.includes(`head_sha=${sha}`));
      return { total_count: state.runs.length, workflow_runs: [...state.runs] };
    }
    if (path.startsWith('actions/runs/10/jobs?filter=all')) {
      const page = Number(path.split('page=').at(-1));
      return { total_count: jobs.length, jobs: jobs.slice((page - 1) * 5, page * 5) };
    }
    if (path === `commits/${sha}/pulls`) return [pr];
    if (path === `releases/tags/${tag}` || path === 'releases/42') return state.release;
    if (path === 'releases/latest') return state.latest;
    if (path === `git/ref/tags/${tag}`) return state.tagSha && { object: { type: 'commit', sha: state.tagSha } };
    if (path === 'releases' && options.method === 'POST') {
      state.tagSha = options.body.target_commitish;
      state.release = { ...released, ...options.body };
      return state.release;
    }
    if (path.startsWith('issues/7/labels')) return [];
    throw new Error(`Unexpected fixture API request ${path}`);
  };
  return state;
}

function published() {
  return Object.assign(fixture(), { release: structuredClone(released), tagSha: sha, latest: released });
}

test('first-parent evidence crosses consecutive docs, metadata and browser-only commits', () => {
  const cwd = process.cwd();
  const dir = mkdtempSync(join(tmpdir(), 'release-lineage-'));
  try {
    process.chdir(dir);
    const git = (...args) => execFileSync('git', args, { encoding: 'utf8' }).trim();
    git('init', '-q');
    const ids = [];
    for (const name of ['seed', 'app.go', 'web/index.ts', 'docs/spec/web/test.md', 'docs/guide.md', 'CHANGELOG.md']) {
      execFileSync('mkdir', ['-p', join(dir, name, '..')]);
      writeFileSync(name, name);
      git('add', name);
      git('-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.invalid', 'commit', '-qm', name);
      ids.push(git('rev-parse', 'HEAD'));
    }
    const actual = lineage(ids.at(-1));
    assert.deepEqual(actual.map(item => item.sha), ids.slice(1).reverse());
    assert.deepEqual(actual.map(item => item.scope.postgres), [false, false, false, false, true]);
  } finally {
    process.chdir(cwd);
    rmSync(dir, { recursive: true });
  }
});

test('candidate detection ignores a manifest reformat and recognizes a version bump', () => {
  const dir = mkdtempSync(join(tmpdir(), 'release-detect-'));
  try {
    const output = join(dir, 'outputs');
    const script = fileURLToPath(new URL('./release-gate.mjs', import.meta.url));
    const git = (...args) => execFileSync('git', args, { cwd: dir });
    const manifest = '.release-please-manifest.json';
    git('init', '-q');
    for (const json of ['{".":"1.9.9"}', '{ ".": "1.9.9" }', '{ ".": "1.10.0" }']) {
      writeFileSync(join(dir, manifest), json);
      git('add', manifest);
      git('-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.invalid', 'commit', '-qm', 'fixture');
      if (json.startsWith('{ ')) execFileSync(process.execPath, [script, 'detect'], {
        cwd: dir, env: { ...process.env, GITHUB_OUTPUT: output },
      });
    }
    assert.equal(readFileSync(output, 'utf8'), 'release=false\nrelease=true\n');
  } finally {
    rmSync(dir, { recursive: true });
  }
});

test('release notes select only the exact approved version', () => {
  assert.equal(releaseNotes(`# Changelog\n## Unreleased\npreview\n${candidate.notes}\n### Fixes\nfix\n## [1.9.9](prev)`, tag),
    `${candidate.notes}\n### Fixes\nfix`);
  assert.throws(() => releaseNotes('## Unreleased', tag));
});

test('partial rerun inherits only successful unaffected jobs in the same run across pages', async () => {
  const f = fixture();
  f.run.run_attempt = 2;
  f.jobs[1].conclusion = 'failure';
  f.jobs.push({ ...f.jobs[1], run_attempt: 2, conclusion: 'success' });
  assert.equal(await qualify(f.get, repo, chain), false);
  f.jobs.at(-1).conclusion = 'failure';
  await assert.rejects(qualify(f.get, repo, chain), /successful go/);
});

for (const [name, mutate] of Object.entries({
  'wrong workflow': f => { f.run.path = '.github/workflows/other.yml'; },
  'PR run': f => { f.run.event = 'pull_request'; },
  'other repository': f => { f.run.repository.full_name = 'other/repo'; },
  'wrong SHA': f => { f.run.head_sha = 'b'.repeat(40); },
  'wrong branch': f => { f.run.head_branch = 'feature'; },
  'canceled run': f => { f.run.conclusion = 'cancelled'; },
  'newer failed run': f => f.runs.push({ ...f.run, id: 11, run_number: 8, conclusion: 'failure' }),
  'missing catalog': f => f.jobs.pop(),
  'skipped catalog': f => { f.jobs.at(-1).conclusion = 'skipped'; },
  'other run jobs': f => { f.jobs[0].run_id = 9; },
  'future attempt': f => { f.jobs[0].run_attempt = 2; },
  'stale jobs': f => { f.run.run_attempt = 2; },
  'duplicate job': f => f.jobs.push({ ...f.jobs[1] }),
  'wrong release PR': f => { f.pr.head.ref = 'other'; },
  'conflicting tag': f => { f.tagSha = 'b'.repeat(40); },
  'tagged but deleted': f => { f.pr.labels = [{ name: 'autorelease: tagged' }]; },
})) test(`no writes on ${name}`, async () => {
  const f = fixture();
  mutate(f);
  await assert.rejects(createRelease(f.get, candidate));
  assert.deepEqual(f.writes, []);
});

test('metadata checks alone cannot qualify business inputs or a failed parent', async () => {
  const f = fixture();
  await assert.rejects(qualify(f.get, repo, [{ sha, scope: { web: true } }]), /Verify Web/);
  const parent = 'b'.repeat(40);
  const get = (path, opts) => path.includes(parent)
    ? { total_count: 1, workflow_runs: [{ ...f.run, head_sha: parent, conclusion: 'failure' }] } : f.get(path, opts);
  await assert.rejects(qualify(get, repo, [...chain, { sha: parent, scope: { go: true } }]), /No successful/);
});

test('evidence is checked again after jobs are read', async () => {
  const f = fixture();
  let reads = 0;
  await assert.rejects(createRelease(async (path, opts) => {
    if (path.startsWith('actions/workflows/') && ++reads === 2) f.runs = [{ ...f.run, run_attempt: 2 }];
    return f.get(path, opts);
  }, candidate), /CI changed/);
  assert.deepEqual(f.writes, []);
});

test('exact creation, lost response recovery and interrupted label transition are idempotent', async () => {
  const f = fixture();
  await assert.rejects(createRelease(async (path, opts) => {
    const result = await f.get(path, opts);
    if (path === 'releases') throw new Error('lost response');
    return result;
  }, candidate), /lost response/);
  assert.deepEqual(f.writes[0], ['releases', { tag_name: tag, name: tag, body: candidate.notes, target_commitish: sha,
    draft: false, prerelease: false, make_latest: 'true' }]);
  await createRelease(f.get, candidate);
  assert.deepEqual(f.writes.slice(1).map(([path]) => path), ['issues/7/labels', 'issues/7/labels/autorelease%3A%20pending']);
  f.pr.labels.push({ name: 'autorelease: tagged' });
  f.writes = [];
  await createRelease(f.get, candidate);
  assert.deepEqual(f.writes.map(([path]) => path), ['issues/7/labels/autorelease%3A%20pending']);
});

test('latest is forward-only, automatic and re-evaluated on retry', async () => {
  const f = fixture();
  f.latest = { tag_name: 'v1.11.0' };
  f.tagSha = sha;
  await createRelease(f.get, candidate);
  assert.equal(f.writes[0][1].make_latest, 'false');
  assert.equal((await publication(f.get, event)).update_latest, false);
  f.latest = released;
  assert.equal((await publication(f.get, event)).update_latest, true);
  assert.equal((await publication(f.get, manual)).update_latest, false);
});

test('manual historical recovery requires a pre-existing signed release and genuinely empty history', async () => {
  const f = published();
  f.runs = [];
  assert.deepEqual(await publication(f.get, manual), { release_id: 42, historical: true, update_latest: false });
  await assert.rejects(publication(f.get, event), /No successful/);
  f.release.published_at = new Date().toISOString();
  await assert.rejects(publication(f.get, manual), /No successful/);
  f.release.published_at = released.published_at;
  f.release.assets.pop();
  await assert.rejects(publication(f.get, manual), /No successful/);
  assert.deepEqual(f.writes, []);
});

test('historical dispatch rejects API errors, known failures, tag drift, replacement and wrong event identity', async () => {
  const f = published();
  await assert.rejects(publication((path, opts) => {
    if (path.startsWith('actions/')) throw new Error('HTTP 403');
    return f.get(path, opts);
  }, manual), /403/);
  for (const status of ['queued', 'in_progress']) {
    f.run.status = status;
    await assert.rejects(publication(f.get, manual), /No successful/);
  }
  f.run.status = 'completed';
  f.run.conclusion = 'failure';
  await assert.rejects(publication(f.get, manual), /No successful/);
  f.runs = [];
  f.tagSha = 'other';
  await assert.rejects(publication(f.get, manual), /mismatch/);
  await assert.rejects(publication(f.get, { ...manual, releaseId: '41' }), /ID changed/);
  await assert.rejects(publication(f.get, { ...event, eventSha: 'other' }), /source/);
  f.release.draft = true;
  await assert.rejects(publication(f.get, manual), /published/);
});
