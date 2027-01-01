# Houfeng local, Docker Compose, and systemd deployment guide

> Authentication note: the center requires a username + password login for
> protected application API routes; health, public installer, token-authenticated agent routes and authentication endpoints have their own semantics.
> First-startup credentials come from `HOUFENG_INITIAL_USERNAME` and
> `HOUFENG_INITIAL_PASSWORD` or `HOUFENG_INITIAL_PASSWORD_FILE`; once the
> `users` table is populated those variables are ignored. Session cookies are
> `__Host-` scoped, Secure, HttpOnly, and SameSite=Strict; the deployment
> **must** terminate HTTPS at a reverse proxy for authenticated browser use.
> See the **Authentication** section below.

## Scope

规范正文见 [APP ACL 与迁移](../spec/contracts/platform/app-acl-current.md)、[Compose authority](../spec/contracts/platform/compose-authority.md)及[生产 Compose 合同](../spec/contracts/platform/production-compose.md)。本页给出操作顺序与恢复步骤；更改权限、迁移或拓扑时同步所属合同。

This guide describes the current deployment paths for `候风 / Houfeng Fleet Control Plane`: one Go center process serving API + web UI, one isolated attachment content-processor process, one required ClamAV scanner, one PostgreSQL database, and one or more Go agents managed by systemd on the monitored hosts. Ordinary single-host local Compose also runs a separate V2 deletion worker for already-issued work. Agents are not containerized.

This repository does not currently document package-manager repositories, Kubernetes deployment, automatic upgrades, or non-systemd agent installation.

### VPS lifecycle fresh-install boundary

`0067_refactor_vps_monitoring_lifecycle.sql` introduces the VPS/session lifecycle model for fresh installations. Existing VPS, monitoring, service/domain or related business data that needs conversion causes initialization to fail explicitly. There is no old-state conversion, compatibility alias, or automatic data deletion. Do not rebuild an existing environment as an implicit upgrade step; rebuilding requires a separate operator decision and appropriate backup.

Deploy a matching Center, SPA and Agent candidate together. The new Agent session credentials and unbuffered online signals are required; mixed old/new Agent operation is unsupported. After a Center restart, archival of previously enrolled assets requires a fresh receiver-health check and a new preview. The 180-minute waiting period uses durable heartbeat and session issuance times across restarts.

### IP quality product protocol upgrade and rollback

For the product revision 1 report upgrade, deploy the compatible **Center first,
then Agents**. The Center advertises `product_revision=1`; new Agents talking to
an older or unsupported plan omit all product/details/checks fields and do not
probe mail. Old Agent reports and queued 18-provider carriers remain accepted by
the new Center. C77 is additive; no historical report is re-collected or backfilled.

Once any Agent has persisted revision 1 reports in its sync queue, rolling the
Center back to a version that does not recognize that protocol is unsupported.
Before such a rollback, stop new IP-quality collection and verify those queues
have drained into a compatible Center. If a queue still contains revision 1
reports, restore a compatible Center instead. **Never delete or rewrite the queue
to downgrade it**, and never weaken strict request decoding or the Agent's
HTTP-400 discard policy to conceal incompatibility.

Source credentials are optional, self-owned keys stored only by Center settings.
They are not sent to Agents. Clearing a key prevents new use/cache reuse and fences
in-flight authenticated results at finalization; previously completed historical
business facts remain immutable. Changing a key or refreshing the page does not
reopen old enrichment snapshots: request a new report for new data.

## Build artifacts

From the repository root:

```bash
make build-center VERSION=v1.2.3
go build -trimpath -o bin/houfeng-content-processor ./cmd/houfeng-content-processor
make build-agent
cd web && npm ci && npm run build
```

Expected local outputs:

- `bin/houfeng-center` stamped with the release version used by generated install commands
- `bin/houfeng-content-processor`
- `bin/houfeng-agent`
- `web/dist/`

For agent installation and online upgrade, the published GitHub Release contains Linux Agent and updater binaries, compatibility metadata, corresponding source, licenses, the checksum manifest and its detached Minisign signature. The release workflow builds, signs and uploads these assets on `release.published`:

```bash
make build-agent-release VERSION=v1.2.3
```

Center caches verified Agent release files under `/var/lib/houfeng/agent-release-cache`. A cold cache requires Center connectivity to GitHub and its release asset hosts. During an outage, specify an already cached version instead of requesting the latest tag. Each architecture and the pinned minisign bootstrap archive are fetched on demand. A cached manifest alone does not guarantee that a binary is available.

The cache is disposable. It can be omitted from backups. Removing it while Center is stopped makes the next request cold. The current Compose definition persists the cache in `./data/agent-release-cache`. An image-only upgrade retaining an older definition without this mount loses the container-local cache on recreation. Keep signed deployment and recovery recipes intact.

The 1 GiB cache budget includes reservations for downloads in progress. Center evicts least recently used idle entries first and reserves 128 MiB of filesystem headroom. Individual files are limited to 128 MiB and metadata files to 64 KiB. Center admits up to eight concurrent fills and sixteen public downloads, with a three-minute fill timeout and at most two attempts per file. Binary responses are paced at 4 MiB/s per connection with a two-minute write deadline.

### Choosing an Agent download source

Upgrade Center first. A new updater checks the signed attempt's source with Center before downloading. If Center lacks the policy endpoint or cannot be authenticated, preparation stops before switching the Agent. An already accepted switch can recover without this lookup. For a helper retaining a pinned Center key, the local HTTPS Center address must still present that key.

For a host without GitHub access, select Center in the instance's installation or **准备在线升级** dialog. Save the override before generating the command. Use **Agent 升级记录** to set the global default and inspect the cache. Clearing an instance override restores inheritance. To return to GitHub, save direct access. Regenerate commands after changing the policy. New upgrade batches and authorized rollbacks use the policy saved when each is created.

For a manual installation, add `--release-source center` before the stdin here-document. Center must have the matching signed release assets or access to GitHub. The installer also fetches the pinned minisign archive through Center when dependency installation is enabled. Keep the original release repository and version arguments. Without a saved Center policy the updater retains its local selection, which defaults to direct.

For an enrolled host, generate a fresh **准备在线升级** command and run it as the host administrator. It reads the existing HTTPS address from the trusted local configuration. Do not add `--server-url`, re-enroll, disable upgrades or clear the queue. An older direct-only updater needs this one-time replacement, even if Center has already been upgraded. Resolve pending switches first. If an interrupted installation resumes with an older recorded helper, finish recovery and then generate the preparation command again.

Use `--release-source direct` to explicitly restore GitHub access. For a trusted prefix proxy, use `--release-source proxy --release-proxy 'https://proxy.example/files/'`. The proxy must serve the bytes at the prefixed GitHub URL without a redirect. Do not put credentials in the prefix. A failed transfer never selects a different source. The host verifies the signed manifest independently in every mode.

A saved setting does not prove a download succeeded. Check the host capability and last observed source, then use the upgrade batch outcome and a fresh non-backfilled sample to confirm the switch. A reverse proxy must pass `/api/agent/releases/` and `/api/agent/upgrade-source` to Center. Allow enough time for a cold upstream fill before the first response byte.

### Local release outputs

Local `make build-agent-release` outputs under `dist/`:

- `houfeng-agent_v1.2.3_linux_amd64`
- `houfeng-agent_v1.2.3_linux_arm64`
- `houfeng-agent-updater_v1.2.3_linux_amd64`
- `houfeng-agent-updater_v1.2.3_linux_arm64`
- `agent-upgrade.json`
- `houfeng-agent_v1.2.3_source.tar.gz`
- `houfeng-agent_v1.2.3_licenses.txt`
- `sha256sums.txt`

`build-agent-release` fails before building or creating release outputs if the tracked working tree or index differs from `HEAD`, or if any non-ignored untracked file exists. Ignored scratch is permitted and untouched. This prevents current-tree binaries from being paired silently with a different HEAD source archive; use `make build-agent` for a dirty development candidate instead.

The local target does not sign the manifest. The release workflow additionally creates `sha256sums.txt.minisig`. The manifest covers the binaries, compatibility metadata, source archive and license bundle. The source archive is the complete tracked release `HEAD`, including project and third-party licenses, detector source/assets, upstream original, modification notes, SHA256SUMS, Go module files, Makefile and workflow. Use a clean release checkout for corresponding-source evidence.

`build-agent-release` stamps the heartbeat version with the `VERSION` used in artifact names. Center serves the installer; GitHub Release supplies binaries, corresponding source and signed checksums, not token authority. Configure `HOUFENG_RELEASE_MINISIGN_PRIVATE_KEY` to match the installer-pinned public key, and `HOUFENG_RELEASE_MINISIGN_PASSWORD` if encrypted. The target host needs minisign: `--install-missing-deps` retains the existing pinned static-verifier download/SHA256/install flow before release verification.

IP quality detector runtime dependencies are **Bash >=4 and jq**, installed in `/usr/bin` or `/bin`; it uses shell builtins and the Agent's private fetch helper, not curl/dig/bc. The installer preflights these before downloads, stopping the service or changing existing Agent files; missing/broken dependencies require manual operator repair, even with `--install-missing-deps`. No apt/yum/dnf/apk or new detector dependency installation is performed. The existing separately consented, checksum-pinned minisign bootstrap remains unchanged. If dependencies disappear after installation, the four script-backed service probes and keyless geo fallback report `detector_dependency_missing`; monitoring, five public risk sources, the retained three probes and PTR/mail do not exit or silently use old algorithms.

Houfeng's original code is licensed under [AGPL-3.0-only](../../LICENSE) by explicit owner choice. The embedded IPQuality fork retains its upstream license/source/provenance; other third-party components retain their own licenses and notices. Subprocess execution is not an AGPL exemption. Distributors must retain corresponding source and build materials; operators of modified network-facing versions must offer users the corresponding source of their actual version under AGPL section 13, including local changes rather than only linking upstream. See the [project license and source policy](../../README.md#license-and-corresponding-source) and [IP quality contract](../spec/contracts/ip-quality.md). Local verification alone does not authorize publication or production deployment.

The login and sidebar footers offer source and license links. Official image builds set Docker `SOURCE_URL` to the exact checked-out GitHub revision; custom builds must set it to their own published corresponding source (`VITE_SOURCE_URL` for a direct web build). `/licenses.txt` contains the project license and complete third-party notice wording, with line endings and trailing whitespace normalized; the image also retains them under `/usr/share/licenses/houfeng/` and keeps OS-package notices under `/usr/share/doc`. After dependency or toolchain updates, regenerate the tracked bundle with `node scripts/collect-licenses.mjs` (installed npm dependencies and the go.mod toolchain required), then check it with `node scripts/collect-licenses.mjs --check`. Image publication waits for the signed source/license assets to upload successfully.

Monitoring upload and download rates come from the interface selected by the Agent. A missing or invalid current rate displays an em dash. The first reading establishes a counter baseline and a later comparable reading can produce a valid rate, including zero. System uptime uses the sampled host uptime.

## PostgreSQL pre-R1 provisioning

Every target PostgreSQL database must be provisioned immediately after it is
created and before R1 migrations or any APP credential is used. Connect as the
bootstrap superuser or the owner of `pg_catalog.pg_control_system()` and run:

```bash
psql -X -v ON_ERROR_STOP=1 --dbname "$BOOTSTRAP_DATABASE_URL" \
  --file docs/deploy/app-acl-r2-pre-r1-provisioning.sql
```

`BOOTSTRAP_DATABASE_URL` must authenticate a principal distinct from the
application principal in `HOUFENG_DATABASE_URL`. The SQL verifies that its
current actor is a superuser or the function owner; naming an application role
in the command is not sufficient. Keep the bootstrap password in the database
client's secret mechanism or a mode-0600 file rather than a command argument or
tracked environment file.

The provisioning transaction resolves the zero-argument function by catalog
signature, requires owner OID 10, revokes PUBLIC `EXECUTE`, and verifies the
resulting explicit owner-only ACL. Stock PostgreSQL 16 grants PUBLIC
`EXECUTE`; an unprovisioned database is therefore intentionally rejected by
APP ACL R2 bootstrap. Neither application migrations nor the R2 bootstrap
repairs this privilege. Repeat this step for every newly created target
database before distributing direct-migrator, runtime, or admin credentials.

## Center environment

Minimum `/etc/houfeng/center.env`:

```dotenv
HOUFENG_HTTP_ADDR=:8080
HOUFENG_WEB_DIST_DIR=/opt/houfeng/web/dist
HOUFENG_DATABASE_URL=postgres://houfeng:houfeng@127.0.0.1:5432/houfeng?sslmode=disable
HOUFENG_DATABASE_REQUIRE_TLS=false
HOUFENG_PUBLIC_BASE_URL=https://center.example.com
HOUFENG_INCIDENT_SWEEP_INTERVAL=5s
HOUFENG_INITIAL_USERNAME=admin
HOUFENG_INITIAL_PASSWORD=replace-me-with-a-real-password
HOUFENG_SESSION_HMAC_KEY=replace-me-with-32-plus-random-bytes
HOUFENG_RECORDS_ENABLED=false
HOUFENG_RECORD_INSTANCE_ID=
HOUFENG_RECORD_DEPLOYMENT_ID=
HOUFENG_RECORD_INSTANCE_KIND=
HOUFENG_RECORD_INSTANCE_CAPABILITY=
HOUFENG_COMPARISON_ENABLED=false
HOUFENG_PORTABILITY_ENABLED=false
HOUFENG_COMPARISON_INTENT_KEYRING=/etc/houfeng/comparison-intent
HOUFENG_COMPARISON_INTENT_KEY_ID=cmp_current
HOUFENG_COMPARISON_ADMISSION_BUDGET_BYTES=67108864
HOUFENG_PASSWORD_BCRYPT_COST=10
HOUFENG_TRUSTED_PROXIES=
HOUFENG_ATTACHMENT_BLOB_BACKEND=local
HOUFENG_ATTACHMENT_BLOB_ROOT=/var/lib/houfeng/attachments
HOUFENG_CLAMAV_NETWORK=tcp
HOUFENG_CLAMAV_ADDRESS=127.0.0.1:3310
HOUFENG_CLAMAV_DIAL_TIMEOUT=5s
HOUFENG_CLAMAV_OPERATION_TIMEOUT=2m
HOUFENG_CLAMAV_CHUNK_SIZE=65536
HOUFENG_CLAMAV_RESPONSE_LIMIT=4096
HOUFENG_CONTENT_PROCESSOR_MAX_ATTEMPTS=3
HOUFENG_TELEGRAM_BOT_TOKEN=
HOUFENG_TELEGRAM_CHAT_ID=
```

`HOUFENG_DATABASE_URL`, `HOUFENG_INITIAL_USERNAME`, an initial password source, and `HOUFENG_SESSION_HMAC_KEY` are required for center startup. Use `HOUFENG_INITIAL_PASSWORD_FILE` instead of `HOUFENG_INITIAL_PASSWORD` when the password is provided by a file or secret mount; the file value takes precedence. Use `HOUFENG_SESSION_HMAC_KEY_FILE` instead of `HOUFENG_SESSION_HMAC_KEY` when the session HMAC secret is provided by a file or secret mount; the file value takes precedence. The session HMAC secret must be at least 32 bytes and must stay stable across restarts; rotating it invalidates existing browser sessions and any agent enrollment/sync token hashes already migrated to the HMAC format. `HOUFENG_PUBLIC_BASE_URL` is optional for center startup, but required to generate one-command install commands and to enable production Host allowlisting. Set it to the externally reachable absolute `http(s)` URL that target agents can access, for example `https://center.example.com` or `http://203.0.113.10:8080`; it must not include query or fragment, and the center normalizes trailing slashes when generating commands. `HOUFENG_TRUSTED_PROXIES` is optional and should only list the exact reverse-proxy CIDRs that are allowed to supply forwarded client IP headers; `0.0.0.0/0` and `::/0` are rejected. `HOUFENG_DATABASE_REQUIRE_TLS=true` makes startup reject database URLs without `sslmode=require`, `sslmode=verify-ca`, or `sslmode=verify-full`; enable it for external/production PostgreSQL. `HOUFENG_PASSWORD_BCRYPT_COST` defaults to Go bcrypt's default cost and can be raised after benchmarking login and password-change latency on the target host. `HOUFENG_LOG_FILE` is optional; when set, center writes application logs to both stdout and the configured file, and startup fails if the file cannot be opened. The deployment Telegram default is disabled unless both Telegram values are set; the effective channel may still be page-overridden, inherited, or explicitly disabled in the settings singleton. Use `.env.example` as the full local variable inventory; the systemd snippets below are deployment-shaped examples and must include the required auth seed vars on first startup.

Direct and systemd deployments should leave `HOUFENG_LOG_FILE` unset and use
stdout/journald. The optional file API remains available, but its host must
rotate that file separately; Docker logging options do not bound custom files.
This setup does not change shared journald configuration.

An empty `HOUFENG_TRUSTED_PROXIES` trusts no forwarded headers: requests behind
a reverse proxy share the actual socket peer's IP budget. Sync allows 2400
requests per IP and 2400 globally per sliding minute; enrollment remains 120
per IP and 1000 globally. These are per-Center-process resource budgets, not a
hardware throughput guarantee. Forty current Agents at the normal three-second
sync cadence make about 800 requests/minute in steady state. If each round
attempts two queued historical batches and one fresh batch, the modeled rate
is about 2400 requests/minute, the entire global budget even before
other traffic; a genuine shared NAT also shares one IP budget. Actual request
rates depend on latency, failures and replay cooldown, and this arithmetic is
not a capacity guarantee.

Each round durably queues the current batch, attempts up to two older batches
in FIFO order, then attempts the current batch. A retryable backlog failure
still permits the fresh attempt; cooldown postpones historical retries. During
an offline period sampling and network retries follow their separate backoff
schedules. A 429 indicates an IP or global request budget rejection; a 503
can indicate that all 32 shared sync slots are occupied. Both receiver
rejections send `Retry-After: 5`; the Agent bounds the delay to 1–60 seconds.
The 4 MiB sync body limit also remains.

Open **设置 → 运行诊断** with the existing supervisor session to inspect this
Center process. Check the one-minute admission budget and shared slot peak
together. Successful HTTP replies can coexist with a backlog of alert work.
If the slots are full, compare pool waits, batch latency, queue duration and
notification failures before adding Agents. Compare cumulative counters across
refreshes within the same process lifetime. A restart clears this history.

The database series uses five-minute samples kept in memory for about one day.
Compare growth with table and index sizes, dead rows and retention progress.
PostgreSQL may reuse space after cleanup without shrinking files. Cumulative
cluster WAL generation does not measure retained WAL. Inspect the corresponding
volumes separately for WAL, logs, attachments and backup exports. The cache
volume is only the volume containing Center's upgrade artifact directory.
No new mounts, database grants or monitoring services are needed.

The 32 slots cover receiving and post-commit alert work together: a slot is
released only after both the HTTP response and its alert task finish. A
`recorded` ACK confirms committed facts, not completed alert evaluation or
notification. Slow database work, queued evaluations or notification delivery
can therefore keep slots occupied after ACKs and cause capacity 503s. Per-instance
alert tasks execute in commit order. Queueing, evaluation and sending share the
first 13 seconds of a 15-second task budget; recording notification results has
at most two seconds within the overall deadline. A task that expires in the queue is not
started. Alert work is in memory and can be lost on process failure. Configure
trusted proxies only for the actual proxy peers; correctly resolved clients
behind a genuine NAT still share its IP budget.

The `5s` host sampling tier remains the wire identifier for the fastest tier;
current Agents sample it every three seconds and older Agents every five.
The probe `5s` tier still targets five seconds, with probes taken on the first
subsequent sync round (typically intervals of three or six seconds). The
heartbeat alert's default five-second interval is a separate logical policy:
12 missing intervals give 60 seconds to the first stale state, with escalation
at 120 and 240 seconds. Existing custom policies remain unchanged.

On Linux, host network rates count all bytes on one selected interface in the
Agent's network namespace, not just Agent traffic. Automatic selection requires
an unambiguous supported default route and does not select veth; advanced
routing can use the existing `HOUFENG_AGENT_NETWORK_INTERFACE` override. A
first snapshot, changed interface, counter reset or unavailable counters yields
a missing rate, not zero. Historical legacy samples used an interface sum;
a history bucket mixing valid legacy and uplink scopes has no network rate.
This is separate from Center network-namespace counters.

`HOUFENG_TELEGRAM_BOT_TOKEN` and `HOUFENG_TELEGRAM_CHAT_ID` are deployment
defaults, not a one-time import into the database. `HOUFENG_INCIDENT_SWEEP_INTERVAL`
is likewise the deployment sweep default (normalized to positive whole
seconds; an omitted value uses the program default of 5 seconds). Center
captures these inputs in its successful startup snapshot; settings requests do
not reread `.env`, secret mounts, or the process environment.

When the settings singleton is absent, or its ownership is `inherit`, the
effective Telegram and sweep values come from that startup snapshot. A page
`override` persists its own Telegram pair or sweep seconds and wins after
restart, process/repository recreation, and upgrade. `disabled` persists an
explicit empty Telegram configuration and prevents deployment fallback.
Restoring `inherit` clears the page-owned Telegram credentials, or resets the
raw sweep value to the program default, so the next read uses the current
deployment snapshot. Saving unrelated settings must not import a deployment
token or turn an effective inherited sweep into a database override.

`GET /api/settings` is read-only with respect to storage when no singleton
exists: it returns resolved defaults without seeding a row. `PUT /api/settings`
uses the locked latest row; an omitted Telegram block or sweep mode preserves
the raw ownership/value, while explicit modes perform the documented
inherit/override/disabled action. Both methods are private, `no-store`, and
never return raw secrets. The deployment-settings overview
(`GET /api/settings/deployment`) is supervisor-only and an immutable allowlist
snapshot; it is not a writable environment editor.

For an upgrade, stop old settings writers and follow the applicable migration
contract before starting the new Center. The persisted ownership and values
are the authority across the upgrade; changing deployment values takes effect
only after the new process starts and only for inherited settings. Do not
reconstruct a repository or import environment values as an upgrade
substitute.


Attachment storage has no implicit backend when Records runtime admission is enabled. `local` requires an absolute private directory that is neither `/` nor another broad system path. S3 deployments set `HOUFENG_ATTACHMENT_BLOB_BACKEND=s3`, endpoint, bucket, and TLS mode, and load credentials through `HOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE` and `HOUFENG_ATTACHMENT_S3_SECRET_KEY_FILE`; do not put credential values in the environment file. Center and processor must use the same immutable Blob backend and scanner settings.

### Local Blob namespace admission

The C81 local-storage contract requires an admitted namespace before Center or
content-processor starts. Ordinary fresh Compose performs this one-shot admission
after db-init and before either writer. Its UID/GID10001 initializer checks the
direct platform-admin connection, records three random UUIDs in the separate
UID10001-owned `data/local-namespace-init` journal, and reuses them on exact
retry. The administrator credential is a read-only staged file available only to
that initializer, not to the runtime processes. Creating an empty directory or
applying schema alone is insufficient. S3 selection does not initialize a local
namespace. Actual fresh-install acceptance remains a separate evidence gate.
The namespace marker is published atomically. On a source-enrolled stack, the
one-shot verifies an existing matching binding only; it never provisions one.

For a direct or systemd deployment using a fresh isolated tree with all business
writers stopped, run the built admin executable as the actual BlobRoot owner,
with a direct platform-admin SQL login supplied only through a private one-shot
request outside BlobRoot:

```bash
houfeng-record-platform-admin local-namespace provision --request-file /run/houfeng-local-provision/request.json
```

The strict JSON fields are `database_url`, absolute canonical `root`, `namespace_id`,
`incarnation_id`, `request_id`, numeric `owner_uid`, and numeric `owner_gid`. Preserve the three
random UUID identities for exact retry. The invoking user owns the private request directory
and mode-0600 request. The command consumes the credential input before DB access. After an
ambiguous failure keep writers stopped and resolve the same identities. Never leave privileged
credentials in the business volume/runtime configuration, invoke the participant as root, or
relax ownership to make it succeed.

The tree uses 0700 directories, 0600 marker/lock/temp files and a dedicated fixed provision
lock. Runtime opens the admitted physical binding without mkdir, repair or rebind; changed
marker/directory/anchor identity fails closed. Both processes share one actual Linux
filesystem/flock domain; btrfs is supported. The local writer also requires `O_TMPFILE`,
user xattrs, and access to its own `/proc/self/fd` on procfs so an initialized, durably
registered inode can be linked without extra capabilities. Missing support fails closed;
there is no named-file fallback. Keep namespace rows, historical incarnations, anchors,
obligations and registered temporary targets in the coordinated recovery point.

Source-enabled adoption and V2 source initialization are unsupported; retained
source V1 has a separate contract. The local UID10001 participant cannot acquire
the source outer guard or activate source recovery. Ordinary cold upgrade accepts
an unbound released BlobRoot only when the UID/GID10001 `0700` root contains
exactly an empty UID/GID10001 `0700` `sha256` directory and the database has no
existing local blob references. A missing or empty BlobRoot is refused for cold
upgrade; fresh installation retains its separate initialization behavior. The
controller checks references before ACTIVE and again after fencing; the
initializer checks the physical tree. Populated legacy roots are refused before
any change. New-boot admission is available only through the explicitly enrolled
managed local boot procedure below; copied physical namespace adoption is not
supported. Do not delete markers or invent a new UUID to force admission. A database
inventory with `physical_evidence=not_observed` proves neither physical inventory
nor stopped writers. See the [local I/O contract](../spec/contracts/platform/delivery-primitives.md#scenario-本地持久写入跨进程锁与清理).


> Note: `HOUFENG_WEB_DIST_DIR` defaults to `web/dist`, but the configured directory must exist and contain the built SPA; otherwise center `/` returns 404 and the UI is unavailable. Production deployments should point it at the installed `web/dist` path.

## Local center run

```bash
export HOUFENG_HTTP_ADDR=:8080
export HOUFENG_WEB_DIST_DIR=web/dist
export HOUFENG_DATABASE_URL='postgres://houfeng:houfeng@localhost:5432/houfeng?sslmode=disable'
export HOUFENG_DATABASE_REQUIRE_TLS=false
export HOUFENG_PUBLIC_BASE_URL='http://localhost:8080'
export HOUFENG_INITIAL_USERNAME=admin
export HOUFENG_INITIAL_PASSWORD='replace-me-with-a-real-password'
export HOUFENG_SESSION_HMAC_KEY='replace-me-with-32-plus-random-bytes'
make build-center
./bin/houfeng-center
```

The center applies embedded migrations on startup and serves API plus the built web UI. The default center version is `dev`, so one-command install generation returns a configuration error instead of pointing at nonexistent release assets. For production one-command installs, build `houfeng-center` with a real release version and publish matching agent assets so generated install commands point at a real release.

## Docker Compose deployment

The release bundle is the ordinary single-host production path. It runs only
published images and needs no source checkout, local build, helper launcher, or
manual database command for a fresh installation. Use local rootful Docker with
Compose support, an existing Nginx Proxy Manager (NPM) deployment in either
supported proxy mode, and an HTTPS hostname whose DNS already reaches NPM.

For a new installation choose a protected, canonical path whose ancestors are
root-owned, non-writable by other users, free of symlinks, and traversable by the
UID10002/GID10001 native upgrade participant. A user-owned `0700` home directory
is not sufficient for that host operation. Verify `/srv` meets these conditions;
the following creates a new `/srv/houfeng` and fails if it already exists. Run
these commands and subsequent Compose operations in a root shell. Control files,
including Compose assets, `.env`, and upgrade requests, must stay root-owned and
not writable by UID10002; `.env` and private requests must remain private. Do not
chmod a user's home directory or relocate an existing identity to force an upgrade.
An existing installation with unsafe or inaccessible ancestors must be refused.
Download the four assets from the same GitHub Release:

```bash
sudo -i
mkdir /srv/houfeng || exit 1
chown root:10001 /srv/houfeng
chmod 0750 /srv/houfeng
cd /srv/houfeng
sudo install -d -o 10001 -g 10001 -m 0700 optional-secrets optional-secrets/comparison-keyring optional-secrets/s3
curl -fL https://github.com/xiangnan0811/houfeng/releases/latest/download/compose.yaml -o compose.yaml
curl -fL https://github.com/xiangnan0811/houfeng/releases/latest/download/compose.proxy-network.yaml -o compose.proxy-network.yaml
curl -fL https://github.com/xiangnan0811/houfeng/releases/latest/download/compose.proxy-host.yaml -o compose.proxy-host.yaml
curl -fL https://github.com/xiangnan0811/houfeng/releases/latest/download/compose.env.example -o .env
chmod 0600 .env
${EDITOR:-vi} .env
```

Fill every value required by the selected mode in **Must change** before
validation. The downloaded `HOUFENG_IMAGE` is already pinned to the matching
`vX.Y.Z` image; do not replace it with `latest`. **Recommended** contains the
stable project name, the fixed Records profile marker, proxy/session choices,
and local-storage choice. **Optional** contains integrations that may remain
blank. Keep `COMPOSE_PROJECT_NAME=houfeng` stable across upgrades and restores.
Generate every blank secret independently with `openssl rand -hex 32`, paste
the raw hex without quotes, and never reuse a value. Hex avoids dotenv traps
from `$`, `#`, and quote characters.
`HOUFENG_RECORDS_ENABLED=true` describes a production invariant: the Compose
service pins it true because database initialization converges and admits the
current Records ACL. Permanent deletion is pinned false because this profile
does not deliver the required external witness.

### Verify the Compose downloads (optional)

To verify a signed release before a new installation or upgrade, choose its
exact `vX.Y.Z` tag and start in an empty staging directory. Run the following
with Bash, `curl`, `sha256sum`, `cmp`, and `minisign`. Use the project release key
shown here from a trusted copy of this guide.

```bash
(
  set -euo pipefail
  read -r -p 'Expected Houfeng release tag (vX.Y.Z): ' release
  [[ "$release" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
  asset_url="https://github.com/xiangnan0811/houfeng/releases/download/$release"
  assets=(compose.yaml compose.proxy-network.yaml compose.proxy-host.yaml compose.env.example)
  for asset in "${assets[@]}" compose-sha256sums.txt compose-sha256sums.txt.minisig; do
    curl -fsSL "$asset_url/$asset" -o "$asset"
  done
  minisign -Vm compose-sha256sums.txt -x compose-sha256sums.txt.minisig \
    -P RWS4uZTCLx9cUtaBrFBtbPxBmqIcEPiKAcQcAD4M63rnLndpdC/KvYNz
  sha256sum "${assets[@]}" | cmp - compose-sha256sums.txt
  test "$(grep -E '^[[:space:]]*(export[[:space:]]+)?HOUFENG_IMAGE[[:space:]]*[:=]' compose.env.example)" \
    = "HOUFENG_IMAGE=docker.io/linnea7171/houfeng:$release"
  printf 'Verified Compose assets for %s\n' "$release"
)
```

Continue only if the command succeeds. A signature, checksum, or release tag
mismatch means you should discard that staging copy and download the chosen
release again. For a fresh installation, use the verified Compose files and
copy the verified template to `.env` before configuring it. For an upgrade,
use the verified Compose files and update the existing private `.env` as
described in [Upgrade, rollback, and secret rotation](#upgrade-rollback-and-secret-rotation).
Earlier releases without the two signature assets use their original download
instructions.

### Nginx Proxy Manager

Select exactly one of the reviewed modes through `COMPOSE_FILE`. Do not load both
mode files at once.

#### Shared-network mode (default)

Keep the template default:

```dotenv
COMPOSE_FILE=compose.yaml:compose.proxy-network.yaml
```

From the existing NPM Compose directory, inspect the networks already joined by
its `app` service:

```bash
docker inspect "$(docker compose ps -q app)" \
  --format '{{range $name, $_ := .NetworkSettings.Networks}}{{$name}}{{"\n"}}{{end}}'
```

If that deployment uses another service name, substitute it for `app`. Set
`HOUFENG_PROXY_NETWORK` to the exact existing user-defined network reported by
the command. Do not invent a network name: a missing external network makes
startup fail rather than creating a substitute. Houfeng joins the network
already used by NPM; this does not require editing NPM's Compose
configuration. Only `houfeng` gains that external-network membership, with the
stable alias `houfeng`, and no Houfeng service publishes a host port. Use the NPM
upstream `http://houfeng:16001`.

#### Host-proxy mode

An NPM deployment already using `network_mode: host` cannot resolve the
shared-network alias. Keep NPM in its existing host-network configuration and
check the Docker server version before changing `.env`:

```bash
docker version --format '{{.Server.Version}}'
```

Docker Engine 28.0.0 or newer is required. Earlier Engines may allow another
host on the same L2 segment to reach a localhost-published container port, so
they are unsupported; this deployment contract does not substitute a guessed
host-firewall workaround. Select the host overlay and leave the network value
blank:

```dotenv
COMPOSE_FILE=compose.yaml:compose.proxy-host.yaml
HOUFENG_PROXY_NETWORK=
```

Use the NPM upstream `http://127.0.0.1:16001`. This mode publishes Center TCP
16001 only to the fixed host IPv4 loopback address; it does not expose a public
or LAN bind and does not change Center's private PostgreSQL/ClamAV network.

#### Common NPM and startup settings

In NPM create a Proxy Host with:

- domain name equal to the host in `HOUFENG_PUBLIC_BASE_URL`;
- scheme `http` and the forward hostname/port for the selected mode above;
- **Websockets Support** and **Block Common Exploits** enabled;
- a valid certificate and **Force SSL** enabled.

Set `HOUFENG_TRUSTED_PROXIES` only when forwarded client IPs are required, and
then only to an exact **observed socket-peer source CIDR** for the selected mode.
With an empty value, NPM's `X-Forwarded-For` is ignored and all proxied traffic
shares NPM's actual peer-IP budget. Inspect the source seen by Center rather
than assuming that NPM's configured upstream address is also its source.
Do not automatically trust an entire Docker subnet or guess `127.0.0.0/8`;
broad ranges such as `0.0.0.0/0` and `::/0` are rejected. Reconfirm the exact
peer after proxy/network changes; no environment-specific address is a default.
Apply appropriate request-body, rate, and connection limits in NPM. Center Host
validation is derived from `HOUFENG_PUBLIC_BASE_URL`. Rejection storms immediately
invalidate archive safety in memory and are coalesced by the five-second health
observer, not written to PostgreSQL or logged once per rejected request.

After selecting one mode and completing `.env`, render the merged model before
pulling or starting anything:

```bash
docker compose config
docker compose pull
docker compose up -d
```

#### Move an existing custom-port installation to a published mode

Schedule a brief interruption. Save the private legacy Compose files and `.env`
and record the current NPM forward hostname and port. Keep the same project
directory, `COMPOSE_PROJECT_NAME`, public HTTPS origin, credentials, and data
binds. Choose the [shared-network](#shared-network-mode-default) or
[host-proxy](#host-proxy-mode) mode that matches the existing NPM installation.
With host-proxy mode, confirm Docker Engine 28+ and that the fixed loopback port
16001 is available for Center. Prepare the matching release Compose files,
select the official overlay, and render with `docker compose config`. Verify
that Center will have precisely the network and port exposure described above
and that database and attachment bindings are unchanged. The rendered model may
contain credentials. Review it privately.

- **Healthy ordinary `CLEAN` installation, same build.** Use the published
  Compose assets for the running release. Verify the rendered Center image
  resolves to the running container's image ID. Apply the configuration with
  `docker compose up -d --no-deps --no-build --pull never houfeng` in the same
  project directory. This switches the endpoint by recreating Center alone.
- **Completed cold upgrade (`COMMITTED_READY_FOR_RESTART`), including managed
  boot.** Stage the official overlay as the incoming recipe for a supported
  [cold successor](#upgrade-rollback-and-secret-rotation). Keep the predecessor
  healthy in its existing containers until the controller runs. Take the
  coordinated recovery point required for that operation. When replacing a
  bound `.env`, base file, or overlay, move the original file aside to a
  protected directory on the same filesystem before installing its replacement.
  Use the controller to recreate the protected services and retain the new
  managed inventory where applicable.

If an operation is in progress or its outcome is uncertain, resolve it using
the [cold operation recovery instructions](#cold-operation-recovery) before
changing the proxy recipe. This cutover procedure applies to ordinary deployments.

Check the new endpoint from NPM's network context with `/api/healthz` and the
public hostname as the `Host` header. Once healthy, change the NPM upstream to
`http://houfeng:16001` or `http://127.0.0.1:16001`, as selected. Keep the public
domain, TLS and WebSocket settings. Verify public HTTPS health, sign in and read
an existing record or attachment, and reconfirm the socket peer if you use
`HOUFENG_TRUSTED_PROXIES`.

For a same-build `CLEAN` cutback, restore the saved private files in the same
project, recreate only Center with the same command, verify the old endpoint,
then restore the old NPM upstream and repeat the HTTPS and sign-in checks. For
a cold successor that refused before publishing a new handoff or intent and
left the predecessor healthy, move its original bound files back to their
original paths and keep its NPM route. Restoring copies would change the file
identities used by exact replay.
Once the cold transition has started, preserve the bound inputs and follow the
original request's recovery instructions. Switching NPM back can only restore
traffic if a compatible Center is still serving the old endpoint. After commit,
use the supported recovery path for the new deployment if the new route cannot
be restored.

### Topology and initialization

The stack contains these services:

- `houfeng-storage-init` prepares UID/GID-owned data directories and the
  ordinary guard and root marker;
- `houfeng-secrets-init` stages the scoped operator database secrets;
- `db` runs pinned PostgreSQL 16 with its bootstrap secret;
- `houfeng-db-init` runs as UID/GID 10002 with supplementary GID10001, provisions
  the scoped database logins, converges the current schema, verifies or creates
  the signed activation history, projects ordinary V2 membership and publishes
  the protected launch bindings;
- `houfeng-local-namespace-init` runs as UID/GID10001 after db-init, admitting a
  fresh local namespace with the separate staged platform-admin file; for S3 it
  does not initialize local storage;
- `houfeng-record-authority` verifies the signed state and active contract,
  atomically renews the distinct `compose-center` API and `compose-processor`
  worker memberships, and exposes a loopback-only health probe;
- `clamav` maintains the malware-signature cache and scans attachment content;
- `houfeng` serves the baked Web UI and API as UID/GID 10001;
- `houfeng-content-processor` runs as UID/GID 10001 with a read-only root, no
  capabilities, `no-new-privileges`, core dumps disabled, and a bounded private
  tmpfs. It reads its launch and deployment ID through the read-only public
  `center-config` mount. Worker claim, renewal and completion require its own
  live membership at effect time; heartbeat renewal alone does not prove liveness;
- `houfeng-record-deletion-worker` runs as UID/GID 10001 on ordinary C90
  Compose with a read-only root and dropped capabilities. It consumes already-issued
  V2 operations using its existing restricted database login. Its private health
  channels do not expose deletion APIs. S3 cleanup requires the original storage
  binding, exact object version and proof that writes have finished. An unresolved
  presigned upload blocks cleanup even if its temporary version has been removed.

On a qualified ordinary local installation, review the deletion preview and
confirm to permanently delete an active or trashed record. Unarchive archived
records first. This removes online data only. Older backups, exported copies
and offline devices can still contain the data.

Automatic trash cleanup starts off on new installations and when upgrading
from C88. Saving retention or capacity rules does not enable cleanup. Turn it
on in the trash settings. Each explicit activation gives existing trash a
full retention period, preserving any longer grace already granted. Over the
capacity limit, records can be removed before their retention deadline once
grace and the 24-hour minimum have elapsed. You can review and manually
confirm selected records earlier. Turning cleanup off stops new automatic
requests. Already issued deletions finish. Restarts and ordinary upgrades
preserve the setting. Restoring an archive to a new target keeps the rules
and turns cleanup off until you explicitly enable it again.

On ordinary local C90, any PDF export file or dispatched write must have a
provable identity under the local cleanup contract before permanent deletion.
A preview with no file or dispatched write does not require a file cleanup.
If identity evidence is unavailable, a new manual or automatic request is refused
before the permanent deletion fence is committed. An already issued operation
must continue through its recorded cleanup responsibility; do not remove its
fence or invent file identities to force progress. Backups remain unavailable
while an operation is still `online_purging`; retry after it finishes.
The official PDF processor uses stdin, memory and stdout, and now runs with an
unwritable working directory. Older official processors could leave an empty
temporary directory after process death; it contained no record data.

Before activation or fencing a legacy local installation for a C90 cold upgrade,
the controller checks both the selected Compose Center and the captured live
Center: `TMPDIR` must be unset or empty, and no persistent bind or volume may
cover `/`, `/tmp`, or a path beneath `/tmp`. A tmpfs is allowed. Failure returns
`predecessor-private-temp`. This check does not apply to S3 or an already-C90
same-version successor. The existing upgrade procedure and permissions are
unchanged. C89 archives cannot be restored across images into C90; the existing
same-image restore and C83→C84 exception retain their original scope.

S3 and protected source installations keep public permanent deletion closed.
No additional deployment setting, credential or service is required. See the
[trash policy contract](../spec/contracts/records/deletion-recovery.md#回收站自动策略)
for protected historical data and accounting.

New S3 attachment uploads go through the authenticated Center content endpoint.
The browser uses the same upload flow as local storage. The bytes count toward
Center bandwidth and are subject to the reverse proxy's request size and timeout
limits. Center verifies the declared length and SHA-256 before sending the object
to S3. No new credentials or bucket permissions are required. Upgrading does not
revoke previously issued S3 upload URLs. Older versions could discard the last
trace of an upload with an edit draft. On an S3 upgrade with incomplete history,
records already present at cutover and records published from pre-upgrade drafts
remain ineligible for permanent deletion. They can still be read and edited.
New records created from new drafts use the managed upload protocol.

Storage, secret-staging, database and namespace initialization are one-shot
gates. Center and processor wait for the namespace initializer, and Center also
waits for healthy authority. Seeing all four initializer containers in
`Exited (0)` state is expected. Catalog, identity, signed-state, membership,
migration, namespace or runtime-admission drift fails closed. Genuine fresh V2
and exact-repeat initialization preserve the signed state and receipts while
bounded heartbeat expiry may renew. An active ordinary V1 installation requires
the explicit cold upgrade below; normal init cannot silently replace its launch.

Compose secrets come from the private root `.env` and are scoped to the services
that need them. PostgreSQL gets bootstrap only. The stager receives bootstrap and
the four operator database-role secrets, has a read-only data parent with staged
secrets masked, and writes service-specific directories. The namespace-only
platform-admin file is UID10002:GID10001 mode `0440` under a `0750` directory;
only the namespace initializer mounts that directory read-only. Center receives
runtime, initial-admin and session secrets; the processor receives only staged
runtime credentials. Neither receives platform-admin, deletion-worker, bootstrap,
migrator or authority credentials. The authority uses only its generated private
state and database credential.

Storage preparation creates the ordinary root marker and permanent guard under
`maintenance/`. The namespace initializer mounts the maintenance parent read-only
to read the public marker and guard; private operation state remains unreadable
to UID10001. Management checks the durable disposition while holding the guard;
ACTIVE survives controller death and prevents ordinary protected work. Do not
delete, replace, or reset the guard, marker, or operation journal to recover.

C81 requires an independent `HOUFENG_RECORD_DELETION_WORKER_PASSWORD`. Generate
it separately with `openssl rand -hex 32`; do not reuse another database password.
Initialization binds the constrained `houfeng_record_deletion_worker` login and
automatically stages its existing secret for db-init and the worker on both
backends. No additional secret or manual staging step is required.
On C81 both permanent-deletion HTTP routes return `503 deletion_safety_unavailable`.
On ordinary local C90, manual permanent deletion requires an eligible deployment,
healthy runtime and current record authorization. Full G2/J remains NOT_READY.

All local durable state is visible in the deployment directory:

The authority's private bundle is under `data/records-authority`, Center receives
only `data/center-config`, and staged service files remain under `data/secrets`.
The derived worker secret directory is excluded from portable archives; existing
initialization regenerates its local Compose copy on restore.

```text
data/
├── attachments/
├── center-config/
│   ├── deployment-id
│   ├── birth-launch.json
│   └── birth-launch-processor.json
├── clamav/
├── local-namespace-init/
│   ├── bootstrap.lock
│   └── identity.json
├── postgres/
├── records-authority/
│   ├── private/
│   │   ├── activation-ledger.jsonl
│   │   ├── activation-receipt.json
│   │   ├── authority-key
│   │   └── database-secret
│   └── public/
│       └── deployment-id
└── secrets/
    ├── db-init/
    ├── local-namespace-init/
    ├── deletion-worker/
    └── processor/
```

All services share Docker's `local` logging driver with `max-size: "10m"`,
`max-file: "3"`, and compression enabled. Center writes only stdout; no log
directory is mounted. Existing `data/logs` is not deleted and remains part of
existing backups, but no longer receives new Center logs. Operators retain or
remove those historical files according to their retention requirements.

`optional-secrets/` contains optional runtime credentials and must
remain owned by UID/GID `10001` and mode `0700` so the non-root containers can
traverse their scoped bind mounts. Install an optional key file with
`sudo install -o 10001 -g 10001 -m 0400 SOURCE DEST`; do not loosen permissions
to make a host-side copy succeed. `optional-secrets/comparison-keyring/` is
mounted only into Center. Center and processor share `optional-secrets/s3/`.
For S3, the deletion worker reads the same two files from a read-only mount.
All three use the same endpoint, bucket and TLS mode. This shares the existing
provider identity. S3 data remains outside the local `./data` migration unit.
The worker checks versioning and Object Lock before taking work. If those
reads fail, check access to the configured bucket and its existing credentials.
No objects are deleted during the startup check.
For local storage, Compose creates an empty `optional-secrets/local/` for the
worker's mount. Keep it empty.
The namespace initializer exits without creating a local namespace when the selected
backend is S3; it does not switch the deployment to local storage.

### Health and troubleshooting

`docker compose ps` must show PostgreSQL, ClamAV, Center, and the Records
authority healthy, the processor running, and all four initializer services
completed successfully. Verify the public route through NPM in either mode;
shared-network mode has no host port, while host-proxy mode has only the reviewed
IPv4-loopback mapping:

```bash
docker compose ps
docker compose logs --tail=100 houfeng houfeng-record-authority houfeng-content-processor clamav
docker compose exec -T db pg_isready -U postgres -d houfeng
curl -fsS https://center.example.com/api/healthz
```

Inspect the running configuration with
`docker inspect --format '{{json .HostConfig.LogConfig}}' "$(docker compose ps -q houfeng)"`.
For rotation acceptance, use an isolated disposable container with these
rendered options, emit more than 30 MiB of sanitized logs, and check rotation
and recent-log readability. Do not fill production disks for this test. These
limits cover container logs, not PostgreSQL WAL, backups, attachments, or the
whole host.

Replace the example HTTPS origin with `HOUFENG_PUBLIC_BASE_URL`. Keep shared
diagnostics free of passwords, cookies, provider credentials, enrollment
commands, and tokens. If an initializer failed, inspect it explicitly with
`docker compose logs houfeng-storage-init houfeng-secrets-init houfeng-db-init houfeng-local-namespace-init`;
do not bypass its dependency or start Center manually. Authority health failure
belongs in `docker compose logs houfeng-record-authority`; do not replace the
deployment ID or edit its private files to force readiness.

In host-proxy mode, an optional host-local check can isolate the Center mapping
from NPM while retaining the configured public Host authority:

```bash
curl -fsS -H 'Host: center.example.com' http://127.0.0.1:16001/api/healthz
```

### Authenticated Records and attachments check

Agree on the production footprint before creating a draft. **Draft-only** ends
with discard. **Publish and archive** leaves the archived record, revision, and
attachment in production. If archive fails, the test record may remain active.
Use a uniquely named synthetic record, a harmless synthetic text file, and an
authorized subject.

The user signs in separately in a dedicated browser at the production HTTPS
origin. Once the authenticated Records list loads successfully, the user gives
one readiness signal. The verifier confirms readiness in that same browser by
checking the loaded list or a successful `GET /api/records` response. Enter
credentials only on the sign-in page and keep the browser session private.

Confirm the draft discard path before creating the draft. For publication,
confirm the archive path and establish archive authorization for the planned
subject and visibility before creating the draft. For example, read an existing
active record with the same subject and visibility via `GET /api/records/{id}`
and check `capabilities.archive`. Leave that record untouched. Use draft-only if
you cannot establish the required access. Reconfirm the preflight with the
current session and the final draft's subject and visibility before publishing.

1. Create the synthetic draft and wait for **草稿已同步**. Upload the synthetic
   text file through **管理材料**. Wait for `available` after the safety check,
   confirm the file appears in the draft materials, and recheck draft sync.
2. For draft-only or an upload that cannot complete, use **丢弃** in the drafts
   list and verify the draft disappears. If the attachment processor is still
   busy, wait for it to finish and retry the discard.
3. If publishing, read back the new record and its revision. Open the text
   preview, download the original, and compare its bytes or SHA-256 with the
   uploaded file. Carry out the agreed archive step even if the attachment
   readback fails. Report the attachment failure separately.
4. Read the new active record and confirm its own `capabilities.archive` is
   `true`. Choose **归档** on the record detail page and confirm. Read the
   refreshed detail and verify it displays **已归档**. On an earlier release
   without the button, use the same authenticated browser session to send
   `POST /api/records/{id}/archive` with a fresh `Idempotency-Key` and verify
   `lifecycle: archived` via `GET /api/records/{id}`. If the result is
   ambiguous, read the latest detail first. Retry the same request with its
   original key only if it still reads as active, the current session still
   has archive permission, and its revision, lock version and authorization
   epoch are unchanged. If readback or authorization blocks cleanup, report
   the last verified state. Leave permanent deletion outside this procedure.

### Backup, restore, and host migration

Protected source backup and recovery were released in v1.40.0 for local
attachments on rootful Linux Compose, a proven fresh C83→C84 source generation,
a protected never-installed birth state, and provable absence of historical V1
deletion ledger use. This scope was accepted in isolated environments; it is not
production acceptance of protected recovery. Protected source backup and recovery
with historical V1 deletion ledger use are permanently unsupported. Reject
ambiguous history, installed or previously disabled birth lineage, unproven birth
state, and S3. Positive continuity recovery for installed or previously disabled
sticky birth lineage is permanently unsupported and is not a K requirement.
The ordinary procedures below retain their existing scope. See the
[recovery contract](../spec/contracts/records/integration-recovery.md) and
[local recovery acceptance](../design/local-recovery.md#本地恢复).

#### Automatic Center backup and disaster recovery

For ordinary local C90 on rootful Linux Docker, keep the private age identity
on your recovery device. Use only its public `age1…` recipient on the production
host. Existing keys work. Save a separate copy of your recovery identity before
relying on any encrypted backup. The dashboard never asks for the private key.

From the live Compose directory as root, extract the official controller and
install the project-specific systemd service. Use the actual deployment path
and the public recipient of your independently stored identity. Installation
checks the running deployment and refuses to replace a different public recipient.
The ordinary managed upgrade refreshes an installed controller from the exact
target image. If changing the running image outside that upgrade path, repeat
installation with its matching binary before relying on scheduled backups.

```bash
cd /srv/houfeng
install -d -m 0700 /root/houfeng-controllers
docker cp "$(docker compose ps -q houfeng):/usr/local/bin/houfeng-backup" /root/houfeng-controllers/houfeng-backup
/root/houfeng-controllers/houfeng-backup install --project-directory /srv/houfeng --recipient "$recovery_recipient"
```

The service checks every minute. The first run covers the most recently elapsed
slot. A catch-up before 04:00 leaves today's cut scheduled. In **系统设置 → 备份与恢复**, a supervisor can
schedule a Beijing time, pause automatic captures, create a manual cut, inspect
errors and download ciphertext. The default is 04:00 with three daily cuts and
up to three additional manual or identity cuts. Enrollments, replacements,
revocations and changes to the registered updater key are grouped over five
minutes. A missed day is caught up once. A manual or daily cut covers changes
already observed. The service retries failures after five minutes. See the
project's `houfeng-backup@` unit journal if the page reports an error. Existing
notification channels receive rate-limited failure and overdue alerts.

The official coordinated cut briefly pauses writes and allows reads. It keeps
committed data, attachments, deployment configuration, authority and Agent
registrations. Agents keep running. Their token files and queues stay on their
own VPS. An older recovery point may still contain subsequently deleted data.
Changes after the cut can be lost, including data already acknowledged by the
old Center and no longer queued. Special CLI archives have separate retention.

**Independent storage.** Replicate only `/srv/houfeng.backups/export/`, never
its parent, which contains private staging data. Copy completed `.age` files,
matching `.age.sha256` and `.age.images` files and the entire `recovery-images/` inventory. Ignore
hidden work files and preserve earlier remote versions when local copies expire.
Xirang or another independent transfer job controls access, retries and failure
alerts. Use a trusted destination and keep access to the copies independent of
both applications. Image assets use one copy per immutable image ID and require
additional space. Keep them for every retained recovery point. The directory
contains no private recovery key. Protect its integrity, particularly the image
inventory, which is operator-supplied input to Docker.

**One-time verifier update for ClamAV 1.4.7.** Before the first daily or full
check of backups made with the new scanner, replace the standalone
`houfeng-backup` on each independent verifier with the binary from the same
trusted Houfeng release as the new Center. The host upgrade cannot update
that remote copy. Older tools reject the new image inventory key even without
an identity file. The updated tool also verifies existing 1.4.3 inventories.
Keep the existing schedules, archive files, sidecars and private key in place.

Both checks support a read-only copy, including a mount owned by a different
account. Check the independent copy daily. On a trusted verifier run the second command
weekly using the separate `0600` identity. The first check compares hashes
for ciphertext and image assets. An empty or stale destination fails
the check when no valid copy exists within 48 hours. Full verification also
compares the authenticated archive identity against its image inventory. For a
separate writable archive store, `--prune` on the **second** command retains the
union of the latest seven daily and four weekly representatives. Use it only
when writers are stopped and the store is dedicated to this deployment. Skip
pruning when the storage provider manages version retention.

```bash
houfeng-backup offsite --directory /srv/recovery/export
houfeng-backup offsite --directory /srv/recovery/export --identity-file /srv/recovery-key/identity.txt
```

Every quarter rehearse a restore to an isolated empty target. Use the private
network procedure below and check login, business data, attachment contents and
Agent coverage. Never expose the rehearsal to real Agents or notification
endpoints. After success an optional `--rehearsal-receipt` file containing
`{"status":"success","completed_at":"2026-12-19T10:30:00Z"}` with the actual
RFC3339 completion time lets the verifier report when another drill is due.

**Recovery after host loss.** On the same or a fresh host, prepare a clean target
under a protected parent. Keep the original directory intact. Restore the
trusted inventory alongside the archives. Obtain `houfeng-restore` from the
exact image used to create the selected backup. If necessary, load the matching
Houfeng image tar from `recovery-images/` after checking its recorded digest,
then extract the binary from a stopped container. Set `archive` to the absolute
path of the selected `.age` file. Its `.images` sidecar identifies the matching
inventory. Use the following in a root Bash session with a trusted export.

```bash
(
  set -eu
  images=$(dirname "$archive")/recovery-images
  ref=$(grep -Ex '[0-9a-f]{64}' "$archive.images")
  image=$(grep -Eo '"build":"sha256:[0-9a-f]{64}"' "$images/$ref.json" | cut -d '"' -f4)
  [[ $image =~ ^sha256:[0-9a-f]{64}$ ]]
  if ! docker image inspect "$image" >/dev/null 2>&1; then
    tar="$images/${image#sha256:}.tar"
    printf '%s  %s\n' "$(cat "$tar.sha256")" "$tar" | sha256sum -c -
    docker load --input "$tar"
  fi
  docker image inspect "$image" >/dev/null
  install -d -m 0700 /root/houfeng-recovery
  cd /root/houfeng-recovery
  container=$(docker create --network none --entrypoint /bin/false "$image")
  trap 'docker rm "$container"' EXIT
  docker cp "$container:/usr/local/bin/houfeng-restore" ./houfeng-restore
  ./houfeng-restore wizard --project-directory /srv/houfeng-restored --archive-directory "$(dirname "$archive")"
)
```

Open the private loopback URL printed in the terminal. On a remote host forward
the printed port over SSH to the same local port. Keep the link private. Select
an archive or upload it and supply the identity only in this temporary wizard.
The wizard stages input on the target filesystem, verifies the archive, checks
matching images and refuses conflicting service tags. Do not change Docker tags
concurrently. Confirm the original Center is isolated and exclude any credentials
revoked after the cut. The wizard cancels outstanding one-shot work and verifies
the stopped deployment. Keep the operation directory on interruption. A failed
apply can require a new empty target. Stop the wizard when finished. Inactive
steps expire after 30 minutes, and the service closes shortly after startup.

Before startup ensure the archived proxy mode, network, domain and HTTPS endpoint
are available. Allow ClamAV to obtain signatures or provide a valid cache. After
startup check fresh heartbeats. Matching surviving Agents can resume on the same
URL even when their local queue has moved ahead. Agents created or re-enrolled
after the cut may require new enrollment. Never reset their batch counters. Keep
only one Center live and install automatic backup for the new deployment.

#### Coordinated command-line recovery

Use `houfeng-backup` and `houfeng-restore` for ordinary local Compose on rootful
Linux Docker. Run the backup binary from the source image and normally run the
restore binary from the selected target image. The default target is the exact
image recorded in the backup. For a same-image ordinary restore from a historical
C84 or C85 image, a newer trusted restore binary is also accepted when the selected
image's admin is positively identified as lacking the evidence recovery command.
The image and deployment assets remain those recorded in the archive. Use the
same restore binary for an exact `apply` retry of this exceptional operation.
Standalone `verify` requires a restore CLI that understands the newer operation
receipt: the same binary can verify it, as can another compatible binary with a
different digest. Evidence-capable targets still require the matching restore
binary for `plan` and `apply`; the existing C83→C84 forward path continues to
use the target image's binary. Keep the X25519
age identity independently of the source and its backup files. Use its public
`age1…` recipient on the source. Give the private identity file to the verifier
or recovery host only, with mode `0600`.

For managed local boot, `create` requires the current boot and committed
operation to be ready. If a cold upgrade or startup was interrupted, complete
it before creating the backup. An ordinary local C90 migration delayed until a
later host move still requires a verified coordinated archive, the matching
images and recovery identity, and an empty target under the ordinary procedure
below. A prior host's boot admission does not authorize the new physical target.

Keep source `.env` and deployment assets private. They must describe the live
Compose deployment, including its proxy mode and binding or shared network.
Before choosing a cut, stop the Agents that
will be recovered, including still-running evidence-only Agents, and collect
their current credential files and durable v2 buffers under one root-owned
private directory as `<session-id>/sync-token` and `<session-id>/sync-queue.json`.
Keep them stopped until the source cut completes. For an installation with no
Agents, omit `--agent-state-directory`.

```bash
houfeng-backup plan --project-directory /srv/houfeng
houfeng-backup create --project-directory /srv/houfeng \
  --archive /srv/backups/houfeng.age --recipient "$recovery_recipient"
houfeng-backup verify --archive /srv/backups/houfeng.age \
  --identity-file /srv/recovery-key/identity.txt
```

Supply `--agent-state-directory` to `plan` and `create` for the coordinated Agent
files. The source continues to serve reads while the cut pauses writes. If the cut
times out, retry the capture after the reported cause clears. Transfer the
verified ciphertext off-host. Use an empty target and a backup produced by your
own trusted deployment. Keep the source Houfeng and PostgreSQL images available
locally by their exact IDs.

When some Agent hosts are unavailable, pass `--allow-missing-agent-state` to
`plan` and `create`. Supply complete file pairs for the Agents you can stop and
collect. Each supplied pair must pass the same validation. The reports list
the included sessions and active sessions whose local files are missing. The
database retains every registration and all committed data. After restore,
only the included sessions have files in the handoff directory. Work pending
only in an omitted Agent's local queue remains with that Agent or another backup.

```bash
houfeng-restore plan --project-directory /srv/houfeng-restored \
  --archive /srv/backups/houfeng.age --identity-file /srv/recovery-key/identity.txt
houfeng-restore apply --project-directory /srv/houfeng-restored \
  --archive /srv/backups/houfeng.age --identity-file /srv/recovery-key/identity.txt
houfeng-restore verify --project-directory /srv/houfeng-restored \
  --archive /srv/backups/houfeng.age --identity-file /srv/recovery-key/identity.txt
```

For direct forward recovery from the ordinary v1.32.1 C83 contract, use a C84
image that includes forward restore support and keep both Houfeng images
available locally. Add `--target-image-id sha256:<target-image-id>` to both
`plan` and `apply`, using the local image ID from `docker image inspect`.
`plan` checks the images and archive. `apply` checks the restored C83 database
and completes the forward transition in isolation. The output reports the
selected target separately from the source archive identity. Run `verify`
as shown above. It reads the image selection from the restore operation record.
Keep the same flag and ID when repeating `apply` for the completed operation.
Other version transitions, including downgrade, are currently refused.

With a target image that supports evidence recovery, `apply` verifies recovered
evidence and rebuilds the Comparison index before publishing the stopped target.
`evidence_recovery` is `verified` after full index verification and removal of
payloads with no snapshot references. With historical Comparison imports that
lack provenance, it is `legacy-incomplete`. The restore preserves those records
and skips immediate cleanup. An exact `apply` retry reports the recorded outcome.
For a positively identified historical admin without that command, evidence
recovery does not run: the operation has no `evidence_recovery` outcome, and
historical evidence is left untouched by that step. This is distinct from
`legacy-incomplete`, which records an executed recovery with incomplete provenance.

The resulting deployment is stopped. Preserve the private operation directory
after an interrupted restore and choose a new empty target for retry. If the
backup includes Agent state, the verified handoff files are in
`<project-directory>.houfeng-restore/bundle/agents/`. With the old deployment
isolated, restore the paired files on the stopped Agents before reconnecting
them to this recovery point. Retain their normal local ownership and modes.
For a private rehearsal, use the base Compose file with a temporary override
setting `networks.default.internal: true` and omit both public proxy overlays.
This also blocks outbound delivery to notification endpoints whose settings
came from the database. Use `docker compose exec` or a disposable client inside
that network for readback. The isolated scanner requires a valid local ClamAV
signature cache because it cannot fetch signatures during the rehearsal.
Stop the rehearsal stack before starting the intended proxy mode with
`--pull never`. Keep the old source isolated before routing traffic or starting
the restored Agents.

<a id="protected-source-recovery-candidate"></a>

#### Protected source recovery

This procedure describes the released path for a qualifying generation-one C84
source deployment. Use the backup binary from the approved recovery controller
image and the restore binary from the approved target image. Keep the source
Houfeng and PostgreSQL images available by their recorded local image IDs. Keep
the original `.env` from source activation: capture uses the approved live C84
image for its Compose checks and stores that file in the authenticated archive.

Preserve the existing database and authority state as a matched pair. Manually
reusing old authority state with a replacement database is unsupported; a valid
signature alone cannot detect that mismatch. Do not infer eligibility from an
empty table or missing configuration: the source history must establish both the
fresh C83→C84 transition and absence of historical V1 deletion ledger use. The
protected birth state must establish never-installed. If either history is
ambiguous, or the source has used the historical V1 deletion ledger, do not
proceed. The exclusion applies to protected source backup and recovery; existing
V1 continuation, replay and cursor contracts remain separate. If W2 contains an
unlocatable legacy source obligation attributed to another deployment, a
backup-only capture may proceed when that obligation is unrelated, but final
transfer and the initial restore `apply` refuse it.

Keep both request files in root-owned `0700` directories outside the source and
target data trees. Each file is root-owned `0600` and contains a compact JSON
object with the fields in the order below and one trailing newline. Use the
original protected enrollment request and source maintenance configuration for
the captured deployment. The requests pin the expected values; the controller
checks them against the actual databases, Docker state and registered cutpoint.

- Capture fields in order: `version` (1), `capture_id` (nonzero lowercase
  UUID), `purpose` (`backup` or `final_transfer`), `birth_expectation`
  (`never-installed`), `enrollment_request_file`, `control_config_path`,
  `enrollment_recovery_id`, `project`, `working_directory`,
  `database_container_id`, `controller_image_id`, `image_id`,
  `database_image_id`, `deployment_id`, `application` and `witness`. Use the
  full Docker container ID and `sha256:` image IDs. Each database identity has
  `id`, `system_identifier` (decimal string), `database_oid`, `database_name`
  and `epoch`, in that order.
- Restore fields in order: `version` (1), `capture_id`,
  `enrollment_recovery_id`, `birth_expectation` (`never-installed`), `target`,
  `project`, `image_id` (the approved target image) and `reader_database_url`.
  Use the independent W2 reader endpoint reachable from both the recovery host
  and restored services. Keep this file with the operation records.

Use the existing protected source operator session for direct maintenance
connections. Capture uses `HOUFENG_SOURCE_APP_BOOTSTRAP_DATABASE_URL` and
`HOUFENG_SOURCE_WITNESS_BOOTSTRAP_DATABASE_URL`. Final transfer also uses
`HOUFENG_SOURCE_WITNESS_PROVISIONER_DATABASE_URL`. Initial restore apply needs
both `HOUFENG_SOURCE_WITNESS_BOOTSTRAP_DATABASE_URL` and
`HOUFENG_SOURCE_WITNESS_PROVISIONER_DATABASE_URL` for the existing W2 authority.
Keep credentials out of command arguments and shared logs. Use the same Agent
options as for ordinary backup.

```bash
houfeng-backup plan --project-directory "$SOURCE_DIR" \
  --source-request-file "$CAPTURE_REQUEST"
houfeng-backup create --project-directory "$SOURCE_DIR" \
  --source-request-file "$CAPTURE_REQUEST" --archive "$ARCHIVE" \
  --recipient "$RECOVERY_RECIPIENT"
houfeng-backup verify --archive "$ARCHIVE" --identity-file "$AGE_IDENTITY"

houfeng-restore plan --project-directory "$TARGET_DIR" \
  --source-request-file "$RESTORE_REQUEST" --archive "$ARCHIVE" \
  --identity-file "$AGE_IDENTITY"
houfeng-restore apply --project-directory "$TARGET_DIR" \
  --source-request-file "$RESTORE_REQUEST" --archive "$ARCHIVE" \
  --identity-file "$AGE_IDENTITY"
houfeng-restore verify --project-directory "$TARGET_DIR" \
  --source-request-file "$RESTORE_REQUEST" --archive "$ARCHIVE" \
  --identity-file "$AGE_IDENTITY"
houfeng-restore apply --project-directory "$TARGET_DIR" \
  --source-request-file "$RESTORE_REQUEST" --archive "$ARCHIVE" \
  --identity-file "$AGE_IDENTITY" --activate-source
```

A `backup` restarts the original fenced services. A `final_transfer` leaves the
original deployment stopped and records the final cut in W2. Use that archive
for forward recovery and keep the original endpoint stopped throughout the move.
A pre-seal interruption can leave a private plaintext stage near the archive;
keep it protected and retry with the original request, paths and recipient. The
exact retry cleans up the stage after sealing the ciphertext.

Final transfer checks whether the original attachment cleanup obligations can
be carried forward. A confirmed blocker before fencing leaves the source
available. A blocker confirmed after fencing and before final stop restores the
original services and keeps W2 at the original generation. Replay the original
request after a same-boot interruption. After a host reboot, the controller can
verify the recorded fence and W2 and restart the exact original database, but
the original C84 application's attachment namespace requires its recorded boot
identity. Resuming the original protected C84 application across a boot after an
interrupted transfer is permanently unsupported. Same-boot recovery with the
original request remains supported, as do fencing the original source after a
completed handoff and admitting the recovered target after its reboot. If a
final stop intent exists or the W2 write outcome is unknown, keep the source
fenced. A delayed move to another host requires the durably read-back final
transfer archive and W2's matching registered final cut; a `backup` archive or
an unknown W2 outcome does not establish a completed handoff. Once a fenced
refusal has completed, a blocker that can be resolved may be addressed on the
running source before using a new capture request. Unsupported historical V1
deletion ledger use is not eligible for retry through this recovery path.

Before advancing W2, restore verifies the evidence recovered in the private APP
database. The report's `evidence_recovery` is `verified` when the Comparison
index passes and unreferenced payloads are collected. Historical Comparison
imports without provenance are preserved and report `legacy-incomplete`, with
no immediate cleanup. `verify` reads the outcome from the original checkpoint.
A failure during this evidence pass leaves W2 at its original generation.

If restore preparation is interrupted before `prepared.json` is published, the
incomplete operation directory is retained and retrying that target cannot
finish preparation. A fresh empty target and a restore request naming it may be
used only when the absence of the first W2 generation write is proven. If that
write occurred or its outcome is unknown, retain the same target and request;
do not start another target. Keep the original request and operation records.
After the first W2 generation write, continue with the same target and request.

The first restore publishes `sealed_closed`. Activate the same target only when
ready to restore the recorded Compose ingress. Keep the original requests,
archives, deployment directories and adjacent operation records until the move
is complete. Retry other interrupted commands with their original inputs. After
a reboot during or after activation, repeat the same `apply --activate-source`
command: it checks the recovered database and attachment namespace under the
source guard before admitting the new boot. The controller prepares the stock
scanner image before opening the target. Permanent-deletion HTTP stays closed.

If `retire` committed on the protected source but `deliver` had not run at
final transfer, the restore controller completes the pending retirement against
W2 before opening the target. If interrupted, repeat `apply` with the original
request and target. Keep the old source stopped. Do not edit the archive or
start a second recovery to deliver the retirement.

For a new protected restore on Btrfs, the controller records the filesystem and
subvolume identities during preparation. Linux may assign a different device
number after a reboot. Repeat the same activation command against the original
target and operation directory. Replacing a directory, switching to a snapshot,
or losing access to the recorded filesystem identity prevents activation.
Older operations recorded only device and inode numbers and still require an
exact match. If they no longer match, preserve the deployment and operation
records. Do not edit receipts or create another recovery request to bypass the
check.

#### Cold recovery point before an upgrade

Use this procedure for a migration, a change in deployment or storage contract,
an unclassified upgrade, or a direct cold upgrade. For a compatible ordinary
local replacement the [automatic upgrade](#automatic-ordinary-upgrade) can
reuse the latest official backup without stopping PostgreSQL to make a copy.

PostgreSQL, local attachments, and Records authority state must be captured with
the namespace journal as one logical recovery point. The matching public deployment ID,
signed ledger, authority key, generated database credential, activation receipt,
and namespace UUID journal are not reproducible cache data. Stop the whole stack
with `docker compose down` and copy the private deployment directory while
PostgreSQL is stopped. Include `compose.yaml`, `compose.proxy-network.yaml`,
`compose.proxy-host.yaml`, `.env`, `optional-secrets/`, and the entire `data/` tree.
Protect the copy as secret material. A database-only, attachment-only,
authority-only, or live unordered copy is incomplete; restore PostgreSQL and Records authority state together.

For a recovery point immediately before a subsequent ordinary cold upgrade,
stop the running project services and PostgreSQL while retaining their
containers. Use the current controller-managed Compose recipe to stop the
project. After copying the stopped state, start the same containers and check
the previous target's health before running the upgrade. The successor's
preflight requires that PostgreSQL container and the previous target's actual
running processes.

The permanent guard and durable operation state under `maintenance/` are outside
the rollback unit: retain them and never replace an active disposition with an
older copy. A copied data tree does not authorize a new-host or new physical
namespace rebind. An enrolled managed local installation may resume on a new
kernel boot only after the controller checks the recorded PostgreSQL and physical
namespace evidence as described below. The operator must also ensure that this is
the original host and that its storage is not concurrently used by a clone. Do not
start a second copied authority, silently adopt populated unbound storage, or claim
host-migration acceptance from a copy. Physical recovery and source handoff require
separate authorization and an independently supported procedure.

For S3, a valid recovery point instead requires a coordinated PostgreSQL dump
and object-version manifest. The Compose bundle does not claim cross-storage
snapshot orchestration; use a separately reviewed recovery procedure.

### Upgrade, rollback, and secret rotation

Preserve the permanent maintenance guard and operation state. Use the
[automatic upgrade](#automatic-ordinary-upgrade) for an ordinary local
installation or take a coordinated cold recovery point before running the
direct controller. An ordinary installation with active V1 or a completed
cold upgrade requires the explicit root controller on
local rootful Docker. The target image must already be present and pinned by
immutable image ID; the controller extracts and checks its actual static admin,
Center and processor executables. Stop unsupervised host writers, external restart
controllers and manual starts before the operation and keep them stopped until
the controller has completed the target restart and application proof. The
controller fences and joins the project containers and isolates the target DB.
The child receives neither Docker credentials/socket nor permission to rewrite
operator Compose files, `.env`, or the restart recipe. The controller validates
the protected path and non-writable control files before controlled recreation.

The `.env` `COMPOSE_FILE` must select exactly `compose.yaml` and one published
proxy overlay: `compose.proxy-network.yaml` or `compose.proxy-host.yaml`.
The controller pins the selected files and refuses any other selection before
making changes. A wrong-checksum or unsupported C81 predecessor is also refused
before any change.

Install the host `houfeng-record-platform-admin` binary as root-owned and not
group- or world-writable, under root-controlled directories that UID10002 can
traverse; the binary must also be executable by UID10002. For example, use a
root-controlled `/usr/local/bin` with an executable mode such as `0755`. The
trusted preparation stage re-executes this host controller binary as UID10002
before launching the pinned target. A copy under `/root` or another inaccessible
`0700` directory is refused with a preflight error.

The host controller must run as root with effective `CAP_KILL` and
`CAP_SYS_PTRACE` retained for the entire operation. Native spawn and probe check
both before creating any child and refuse otherwise. `CAP_KILL` permits pidfd
cancellation and kernel delivery of the parent-death SIGKILL to the UID10002
participant; `CAP_SYS_PTRACE` permits independent `/proc` inspection of that
nondumpable child. Plain host root normally has both. Capability-dropping sudo,
systemd units and containers must retain them; the UID10002 participant itself
runs with zero capabilities.

Native preparation and the participant share the host mount namespace. They can
access files according to the permissions of trusted UID10002; there is no
Landlock, chroot, separate mount namespace, or other kernel filesystem sandbox.
The trust boundary includes root, UID10002 and the root-selected target code for
the whole operation. The participant instead uses the exact pinned target,
typed selected paths, a minimal environment, private pipes for the five database
credentials, no capabilities, no-new-privileges and race-free descriptor closure.
It has no Docker access; the per-deployment guard and SQL admission enforce the
operation's state boundaries. No LSM, sysctl or persistent host-configuration
change is required.

The controller first acquires the permanent `.ordinary-controller.lock` in the
working directory (for the example, `/srv/houfeng/.ordinary-controller.lock`),
then the ordinary exclusive guard. A
missing `maintenance/ordinary` guard is bootstrapped with a journal; root-marker
continuity prevents a silent rebind. Preserve both locks, the marker and the
operation records; established missing or conflicting state fails closed.

The controller requires a clean environment: ambient `PG*` and `SSL_CERT*`
variables are rejected rather than ignored. Its native participant uses a minimal
environment and trusts UID10002 processes for the duration of the operation;
this is not isolation from a hostile peer running as UID10002. Containment of
the privileged helper on control EOF or SIGKILL does not change normal runtime
container Docker SIGTERM behavior.

The request is canonical compact JSON with one trailing newline.
Both automatic and direct upgrades use the prerequisites above. A v1.33.2 production ordinary
successor completed with target runtime checks passed; exact request replay also
succeeded and preserved container IDs, start times, restart counts and managed
boot evidence. Earlier cold-path acceptance used an owned nested Docker host;
arm64 was cross-built only, and lost-commit and pre-lock backend cases have
component coverage only. These observations do not establish real Linux systemd
VM acceptance across consecutive boots. G2 remains NOT_READY; eligible ordinary
local C90 deployments retain their limited permanent-deletion access under the
current contract.

For each upgrade, extract the admin executable and systemd unit from the exact
pinned target image after selecting its image ID as shown below. The image must
already be present locally.

Invoke the installed controller by its absolute path. Prepare the new release
assets and use a fresh operation ID and request. Start with the previous target
services healthy and the same PostgreSQL container, database and admitted storage.
The controller checks the last READY operation, its actual running executables
and its database and published launch bindings. Updating the unit does not stop
or restart the running services.
Successors can use the same migration and privilege contract when supported by
the selected controller and target. The C83 build supports the registered
C82→C83 cold operation to apply 0083 and preserve the signed membership
binding. An active C81 predecessor first uses the historical C81→C82 path with
its matching controller and release; do not assume a later controller supports
every earlier predecessor. Normal initialization refuses a schema change for an
active ordinary deployment. The installed controller and target image's admin
executable must be byte-identical for a successor. PostgreSQL may have restarted
since the last completed operation; a new operation binds the current
postmaster. Once bound, an interrupted operation must retain that postmaster for
exact cold retry. Once the successor is ACTIVE, only that exact request can
resume the transition, including after the successor manifest is committed.
Run the controller to change the deployed version.
If the preflight refuses at `predecessor-storage` with the previous READY
still in force and no new intent, restore the existing storage settings and
use a fresh operation ID. Keep the refused operation's records.

To continue from a completed local attachment boot recovery, append the top-level
field `"accept_recovered_local_boot":true` after `secrets` when creating the new
canonical request. Start with the recovered services running and the previous
operation READY. Keep its linked operation records and the exact retained admin,
Center, and processor binaries under `maintenance/ordinary-targets`. The new
controller authenticates that predecessor and verifies that the three binaries
agree on the boot IDs and attachment marker. It checks the existing database
incarnation and physical directory before and after fencing.

For an unmanaged #651 continuation, the controller mounts the verified proof
read-only into the namespace initializer, Center, and processor. Keep the linked
operation files, proof and staged credentials with the deployment. An exact
retry uses the original request, controller, target and proof on the applicable
boot. For later recreation use only the committed Compose recipe, including its
selected base and proxy overlay, `.env`, and the operation's generated
`maintenance/ordinary-operations/<operation-id>/compose-override.yaml`; the
override supplies the proof mount and staged secret bindings. For C87–C90 the
controller also handles Compose versions that reject duplicate worker security
options during merging. It omits the duplicate stock `no-new-privileges:true`
from the verified base in memory. The frozen override supplies the option.
Directly merging the three original files with Compose 5.1.3 can still fail
on the duplicate. Do not edit the retained files to work around this. A plain Compose
recreation without it is not a continuation. Retained starts also require the
applicable proof for the current boot and physical namespace. A separate
authorized recovery is required on another boot. Managed continuation uses the
current admission below and relies on the exact retained container IDs.
Credential rotations for either recovery path require a controlled operation
that preserves the applicable proof and staged credential bindings.

In a root shell on the Docker host, first choose a unique stable operation ID
containing only lowercase letters, digits, `_` or `-`, at most 128 characters.
Prepare seven distinct root-owned, single-link `0400` or `0600` files in a
protected, non-symlinked directory: `/root/private/bootstrap`,
`/root/private/runtime`, `/root/private/admin`, `/root/private/worker`,
`/root/private/migrator`, `/root/private/initial-password`, and
`/root/private/session-hmac-key`. The first five contain the corresponding
database passwords, not URLs; the last two provide Center's initial-password
and session-HMAC secret for faithful target Compose recreation, not credentials
for HTTP acceptance proof. The session-HMAC file must contain the old Center's
actual key, witnessed before fencing; this operation must not rotate it
implicitly. Keep these private files out of shell arguments, environment
variables, Compose assets, and the business data tree. Preserve the original
request and credential files, including their paths, metadata and values, after
the controller binds them; use the same files for exact retry.
The controller recreates the selected target using file-backed secrets from a
root-only `0700` private store containing `0444` files. Per-secret commitments
are stored in a root-private record; shared intent contains only its nonce-bound
digest. Raw values do not go into Docker client arguments, environment, or the
durable journal.

The following uses `jq`, an existing project named `houfeng` in `/srv/houfeng`,
and the immutable ID of the locally present target image. Before the first
controller invocation, prepare the target release's selected Compose assets
and set `HOUFENG_IMAGE` in the existing root-controlled `.env` to the exact
target image reference resolving to that ID. Stage both the target application
and the scanner selected by those assets locally before starting the controller:
use `docker compose pull houfeng clamav`, or preload both images from an offline
source. If `clamav-image-preflight` fails, check that the scanner for the selected
recipe is present locally for the target platform before retrying the same request.
The controller recreates the scanner with `--pull never`. Preserve the
existing secret values and other deployment configuration. For an intentional
proxy change, follow
[the custom-port migration procedure](#move-an-existing-custom-port-installation-to-a-published-mode).
Keep the existing private `.env`. The running predecessor continues to use its
existing containers until the controller performs the transition.
The first invocation can bind `.env` and the selected Compose files. Once
bound, preserve their contents and file identities for retry.
The root-owned request directory must be new. Use a different directory for a
later request.

```bash
cd /srv/houfeng
read -r -p 'Unique operation ID: ' operation_id
read -r -p 'Locally present target image ID (sha256:...): ' target_image_id
database_container_id=$(docker inspect --format '{{.Id}}' "$(docker compose ps -q db)")
docker image inspect "$target_image_id" >/dev/null
umask 077
operation_directory="/root/houfeng-upgrade-input-$operation_id"
mkdir -m 700 "$operation_directory" &&
jq -cn --arg operation_id "$operation_id" \
  --arg database_container_id "$database_container_id" --arg target_image_id "$target_image_id" \
  '{version:1,operation_id:$operation_id,project:"houfeng",working_directory:"/srv/houfeng",database_container_id:$database_container_id,target_image_id:$target_image_id,secrets:{bootstrap:"/root/private/bootstrap",runtime:"/root/private/runtime",platform_admin:"/root/private/admin",deletion_worker:"/root/private/worker",migrator:"/root/private/migrator",initial_password:"/root/private/initial-password",session_hmac_key:"/root/private/session-hmac-key"}}' \
  > "$operation_directory/request.json"
```

Install the target controller and unit using the selected image ID:

```bash
target_container=$(docker create --pull never --entrypoint /bin/false "$target_image_id")
target_files=$(mktemp -d)
docker cp "$target_container:/usr/local/bin/houfeng-record-platform-admin" "$target_files/admin" &&
  docker cp "$target_container:/usr/share/houfeng/systemd/houfeng-local-boot@.service" "$target_files/houfeng-local-boot@.service" &&
  install -o root -g root -m 0755 "$target_files/admin" /usr/local/bin/houfeng-record-platform-admin &&
  install -o root -g root -m 0644 "$target_files/houfeng-local-boot@.service" /etc/systemd/system/houfeng-local-boot@.service &&
  systemctl daemon-reload
docker rm "$target_container"
rm -r "$target_files"
```

If extraction or installation fails, correct the cause before invoking the controller.

Before invoking the controller, include the applicable optional fields in this
new request if enrolling managed local boot or continuing #651, as described
below. Keep the compact canonical field order.

#### Automatic ordinary upgrade

For an ordinary local deployment, stage the existing host `cold.sh` beside
`request.json` in the private operation directory. It must only prepare the
coordinated cold copy described above, verify it and restart the original
containers. Keep the same `cold.complete`, empty `cold.verify` and `resumed`
markers as in the cold wrapper below. Remove any site-specific fleet availability
checks from that helper. Use the target controller installed above and run
this command from the checkout for initial execution and retries:

```bash
PATH=/usr/local/bin:/usr/bin:/bin scripts/run-ordinary-cold-copy.sh --automatic "$operation_directory"
```

This mode calls the controller directly, without a staged `upgrade.sh`. It
records the current Agent state before selection. An offline VPS, an uneven
reporting history or the time of day does not block the upgrade. Separate
protocol transitions still follow their version-specific coordination rules.

For a verified compatible local C92 replacement the controller can reuse the
latest published official backup of this deployment. It checks the ciphertext
and matching recovery images while services are running. This avoids a new full
copy and a database stop for backup. It still reads the files and fences writers
during the actual transition. The production host does not need a recovery key.
The checks do not replace independent decryption and restore rehearsals.

**Recovery can lose all changes after the selected backup.** Check the archive
ID in `controller.stderr` for the selected point. This includes acknowledged
Agent reports, business writes and identity changes. Records deleted later can
reappear. If disaster recovery becomes necessary, isolate the source, exclude
revoked identities and restore to an empty target with the archive's own images
and independent identity. Never copy an older database over a running deployment.

Migrations, different release majors, unknown release labels, changed Compose
content and missing or unsuitable backups take the cold path. Older backup
catalogs lack deployment evidence. The first upgrade can therefore still need
a cold copy until the refreshed backup service publishes a new archive. Generic
controller failures never trigger a cold copy. Correct the cause and repeat the
same command with the original files, operation ID and target.

If only the exact success line survived an interruption, automatic mode saves
the old log and obtains fresh controller confirmation using the same request.
After runtime confirmation the same receiver must remain healthy for 30 seconds.
Pending reconnects, pre-existing outages and newly missing live heartbeats are
reported separately. Agent counts never gate cleanup. Historical backfill and
stale receipts do not establish current connectivity. Keep
`request.json.observation.json` and all operation files for retries. If observation
fails, the temporary copy stays in place. Rerunning with both success markers
repeats observation and cleanup without replaying the upgrade. Successful
observation releases backup retention protection and removes only the bound
temporary cold copy, if one was created. Normal archive rotation continues.

#### Direct cold upgrade and existing operations

For a direct operation with an independently prepared cold recovery point, run:

```bash
env -i PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin HOME=/root \
  /usr/local/bin/houfeng-record-platform-admin deploy-ordinary-upgrade --request-file "$operation_directory/request.json"
```

On success the controller writes `Ordinary cold upgrade complete: operation_id=<id>; target runtime checks passed` to stderr. A successful retry of the same request also prints this line. The persisted `COMMITTED_READY_FOR_RESTART` state can appear before the runtime checks finish. Use the command's exit status and the recovery instructions below if the outcome is uncertain.

The controller does not create or delete operator backups. For existing host automation that stages both `cold.sh` and `upgrade.sh` alongside `request.json`, keep the original cold-only command for **both the initial run and every retry**. This mode trusts `upgrade.sh` to complete its checks before publishing success and does not perform the automatic observation. Pass the canonical absolute operation directory. Running `upgrade.sh` directly bypasses cleanup. Never switch modes during an operation.

```bash
scripts/run-ordinary-cold-copy.sh "$operation_directory"
```

The wrapper locks the operation directory with `flock` and creates `cold/` exclusively. `cold.sh` must populate it, finish verification (`cold.complete`, empty `cold.verify`) and record `resumed`. After it exits successfully, the wrapper records `cold.binding`. Keep the original request, scripts, markers and copy in place. After correcting a failed precheck, rerun the command above. It reuses the verified copy and runs only `upgrade.sh`, preserving prior failure logs. Interrupted cold preparation, legacy copies without a binding, changed inputs or conflicting success evidence require recovery inspection. The wrapper never adopts those copies.

`upgrade.sh` must capture the controller's stderr in `controller.stderr` and write `upgrade.complete` only after success. On initial or resumed success the wrapper checks both the completion marker and exact runtime success line, then removes only the bound temporary `cold/`. If interrupted after both were written, the same command only finishes cleanup. A cleanup warning after success calls for inspecting the retained copy, never replaying the upgrade. This wrapper is unnecessary for the direct controller command above. Managed `.backups/export` and recovery images are separate.

Ordinary Compose C92 adds optional disk wait, queue depth and I/O pressure readings. Existing samples remain unchanged and have no readings for these fields. Local and S3 upgrades from C91 require the existing cold upgrade procedure. Allow space and downtime for the temporary cold copy. The ordinary local automatic command selects the cold path for this migration. No manual SQL or additional secrets are required.

If interrupted, keep the operation files and resume the same request. After the C92 transaction commits, a C91 runtime cannot open the upgraded database. For disaster recovery, isolate the writers and restore the database, attachment state and authority together under the applicable recovery contract. Restore eligible C91 archives with their own images into an empty target before upgrading. The C92 upgrade does not authorize cross-image archive restoration.

The ordinary Compose successor C91 adds compressed monitoring history. The historical C90 to C91 check uses matching immutable local images. The [isolated upgrade checks](../development/ordinary-compose-validation.md) include a separate C91 to C92 run. Only a completed successful run with the matching inputs verifies each path.

The database container ID must be its full 64 lowercase hexadecimal characters;
the image ID must be `sha256:` followed by 64 lowercase hexadecimal characters.
The command validates the canonical paths, ownership and request shape. If it
fails or its outcome is uncertain, correct the reported external condition and
retry the original canonical request with the same operation ID, controller and
immutable target image. Retain the selected Compose files, `.env`, generated
override and credential files with their original contents, paths and bound file
identities, together with the operation, guard and any applicable proof and
handoff records. A transition that still needs to resume requires its original
PostgreSQL postmaster and any applicable same-boot proof. A sealed managed READY
operation has a separate [runtime verification path](#cold-operation-recovery).
Do not rerun request creation, reset the guard, or restart old writers while ACTIVE.

Ordinary C85 and C84 installations use the existing cold-upgrade command to
reach C87. This includes direct S3 installations at C84. Retain the current
backend and its storage identity. The controller verifies the signed predecessor,
closes the previous launch and appends one successor. After interruption, resume
the same request. Do not convert storage or replace credentials during upgrade.

### Opt-in managed local Compose boot

Managed local boot explicitly authorizes resumption of this ordinary Compose
installation on later kernel boots of the **same Linux host**, after checking the
same PostgreSQL system identifier and database OID, database bind and admitted
physical attachment namespace. It is not host migration or storage rebind.
Use local rootful Docker without user namespaces and an ordinary local attachment
backend. Source-enrolled, installed-birth, S3 and unbound namespaces are outside
the supported path; changed device or inode and missing or mismatched evidence
are refused. A healthy ordinary V2 deployment with CLEAN disposition or a
completed READY operation, including a supported #651 recovery, can enter
through the existing cold controller when the predecessor and target pass its
catalog and binary checks. Preserve all operation, guard and
namespace records.

The observed filesystem, mount, device and inode pins can detect replacement of
the PostgreSQL bind root or attachment namespace when their recorded identities
change; an ordinary copied data tree does not authorize adoption. These local
checks cannot independently distinguish a complete VM clone or a coordinated
rollback that preserves all local evidence. The operator must trust root and
ensure exclusive use of the original host and storage; do not run a cloned
installation or restore a coordinated rollback as managed boot recovery.

For this support slice PostgreSQL and ClamAV data binds must be on the OS root
filesystem, with the same physical filesystem and mount identity as `/`. Docker
can start those independently managed containers before this unit runs, so a
separately mounted data volume is not an admitted baseline. Attachment and other
required bind sources still need the correct mount ordering and identity checks.

For enrollment, prepare the canonical cold upgrade request as above, adding
`"managed_local_boot":true` **after** its existing fields (after
`accept_recovered_local_boot` if present). Run the same cold controller while
the predecessor is healthy. For a #651 recovered predecessor also supply the
existing `"accept_recovered_local_boot":true` consent. The controller derives
enrollment from that protected approval and operation; editing a READY journal or
placing a file in the mount is not enrollment. Later cold successors inherit
managed mode from the committed predecessor; omit `managed_local_boot` from
their requests. They must use the current admission. A proof from an older boot
has expired: first complete managed boot for the current boot before beginning a new successor.
Keep the original request and private inputs. Before granting startup to the new
writers, the cold controller saves `managed-boot-inventory.json` in the protected
operation directory. On a later kernel boot, the unit can resume a READY
operation from this inventory even if power was lost before the final runtime
proof. A power loss while ACTIVE or before inventory publication requires
[separate recovery](#cold-operation-recovery). Preserve the operation and evidence.

For the new request above, before its first invocation, this appends the managed
field while keeping compact JSON and its terminating newline:

```bash
boot_request_tmp=$(mktemp "$operation_directory/request.XXXXXXXX")
jq -c '. + {managed_local_boot:true}' "$operation_directory/request.json" > "$boot_request_tmp" &&
  mv -- "$boot_request_tmp" "$operation_directory/request.json"
```

For the #651 predecessor use
`jq -c '. + {accept_recovered_local_boot:true,managed_local_boot:true}'` in that
command instead. These commands apply only before the operation begins; an ACTIVE
operation requires its original request unchanged.

Install the admin binary and unit from the same pinned target image using the
extraction above. For a project in `/srv/houfeng`, enable the path instance once:

```bash
unit=$(systemd-escape --path --template=houfeng-local-boot@.service /srv/houfeng)
systemctl enable --now "$unit"
```

Use the absolute canonical project directory in `systemd-escape`; `%f` passes
that directory to the one-shot `deploy-local-boot --project-directory` command.
The unit requires and follows Docker and orders the project directory mount.
If the project or another required retained-container bind source is on a
separate filesystem, add `RequiresMountsFor=` with its absolute path in a
root-owned `docker.service` drop-in and run `systemctl daemon-reload`. Docker
must see the source when it restores the container. PostgreSQL and ClamAV
binds remain on the root filesystem as required above. The publisher validates
the selected protected READY intent, committed container inventory, database
and physical namespace. It uses committed staged credentials and does not need
`.env` or the seven original secret files. On a new boot it stages the current
admission, runs the verify-only initializer and publishes `ready.json` after success.
An interrupted initializer can be rerun. Docker retains the original restart
policies for authority, Center, processor and the deletion worker. During managed
startup these processes can wait up to two minutes for the current boot's
verified ready receipt. A missing ready file or an earlier boot's proof can be
normal during publication. The processes remain unavailable until verification
succeeds. Invalid permissions, operation or deployment mismatches and revoked
starts fail immediately. On timeout Docker can retry under the existing policy.
After publication, the local deletion worker can wait another 30 seconds for
a previously expired processor lease to be renewed. It cannot claim work until
its normal admission checks succeed.
Same-boot replay leaves
the existing admission and ready gate unchanged and does not start or stop
services, including a deliberately stopped service. Check `systemctl status "$unit"`
and its journal if admission fails, and preserve its evidence.

The root-protected `maintenance/ordinary-boot` directory is mounted read-only
for authority, namespace initializer, Center, processor and the deletion worker
when selected. Its root-owned,
single-link mode-0444 `admission.json` records the original and current boot,
marker digest and namespace, incarnation and request identities. The separate
`ready.json` binds the operation and deployment to the exact admission bytes
and the directory identity. All four long-running processes check the current
proof through the read-only bind before startup. The cold handoff stops new
predecessor starts even if the previous ready file survives. Already-running
processes keep their ordinary database, lease and storage checks until the cold
fence stops them and drains their SQL transactions before upgrading the database.
If interrupted after handoff, preserve the bound inputs and follow
[cold operation recovery](#cold-operation-recovery).
For routine restart, use the existing retained container IDs recorded in the
committed inventory: after the current boot's admission and ready gate are in
place, `docker start <retained-container-id>` starts a deliberately stopped
container, and `docker restart <retained-container-id>` restarts a running one.
Use the ID for the intended service. Docker retains its restart policy and the
service checks its proof at startup. Manual Compose recreation changes IDs and
invalidates managed boot and cold successor preflight.

For a later cold upgrade, follow the ordinary upgrade procedure with the current
proof and a fresh request; managed mode is inherited. Keep external unsupervised
writers stopped as required by that procedure. No systemd stop/start cycle is
needed. This authorization does not enable permanent-deletion HTTP; the
v1.33.2 production successor and replay observations above do not establish
real Linux systemd VM acceptance across consecutive boots, which remains separate
from isolated nested-Docker and synthetic-boot evidence.

#### Isolated acceptance rehearsal

Use a disposable Linux VM with systemd, local rootful Docker, no user namespace,
and free loopback port 16001. The same-boot test cleans up its own Compose
project; the VM reboot fixture deliberately retains it until guest disposal.
Never run these fixtures on a production host. Prepare local `postgres:16.12`,
`clamav/clamav:1.4.3`, `clamav/clamav:1.4.7`, predecessor and candidate images without pulling during
the test. Copy the candidate's three Compose files into `/root/fixture-input/`
and real ClamAV `main.cvd`, `daily.cvd`, `bytecode.cvd` into its `clamdb/`
subdirectory. Create `/root/fixture-evidence` mode 0700. Compile the fixture in
the candidate checkout and install it at a root-controlled executable path:

```bash
install -d -o root -g root -m 0755 /usr/local/libexec
go test -c -o /usr/local/libexec/houfeng-managed-boot-test ./internal/center/deploy
chmod 0755 /usr/local/libexec/houfeng-managed-boot-test
```

For same-boot isolation use a predecessor with distinct Center and processor
executables from the candidate, and a third locally present current-contract
successor image with a distinct image ID. The test enrolls, verifies replay and
an intentional stop, then performs a successor without another opt-in:

```bash
HOUFENG_ORDINARY_COLD_E2E=1 \
HOUFENG_MANAGED_LOCAL_BOOT_VM_PREDECESSOR_IMAGE="$predecessor_image_id" \
HOUFENG_ORDINARY_COLD_TARGET_BASE_IMAGE="$candidate_image_id" \
HOUFENG_MANAGED_LOCAL_BOOT_SAME_BOOT_SUCCESSOR_IMAGE="$successor_image_id" \
  /usr/local/libexec/houfeng-managed-boot-test -test.run '^TestManagedLocalBootSameBoot$' -test.v -test.timeout=35m
```

For the real-boot rehearsal use a published predecessor that the target
controller admits. For a C83 target, v1.31.0 provides a published C82
predecessor. Start the preparation as root and keep it running while
configuring the unit. It remains alive until the VM reboot so the fixture
cleanup cannot remove the project:

```bash
umask 077
HOUFENG_MANAGED_LOCAL_BOOT_VM_PREPARE=1 \
HOUFENG_MANAGED_LOCAL_BOOT_VM_PREDECESSOR_IMAGE="$predecessor_image_id" \
HOUFENG_ORDINARY_COLD_TARGET_BASE_IMAGE="$candidate_image_id" \
  /usr/local/libexec/houfeng-managed-boot-test -test.run '^TestManagedLocalBootVMPrepare$' -test.v -test.timeout=50m > /root/fixture-evidence/vm-prepare.log 2>&1 &
```

Wait for `/root/fixture-evidence/managed-local-boot-vm.json`. This private file
contains the fixture's session cookie and TLS private key; do not publish or copy
it into general logs. As root, obtain its `Work` and `Admin` values, install
`Admin` at `/usr/local/bin/houfeng-record-platform-admin`, and install the unit
from the candidate image as above. Enable the escaped `Work` path instance without
starting it, and add any required mount drop-in. Reboot the guest, verify that the
unit completed successfully, then run:

```bash
HOUFENG_MANAGED_LOCAL_BOOT_VM_VERIFY=1 \
  /usr/local/libexec/houfeng-managed-boot-test -test.run '^TestManagedLocalBootVMVerify$' -test.v -test.timeout=15m
```

Repeat the real reboot and verification for a second consecutive boot. Each
verification checks the boot admission and ready gate before waiting for writers,
then the pre-existing session and attachment hash, a new upload and processor
result, PostgreSQL identity and physical device/inode. It advances its private
witness only after success. The preparation process being terminated by reboot
is expected and is not itself a passed Go test. Retain sanitized observations
and report any incomplete step.

An isolated nested VM preparation previously reached managed enrollment from a
published C82 CLEAN predecessor. That observation does not establish consecutive
real boots or external access; retain the separate real-boot evidence above.

### Continue an offline source V1 launch after lease expiry

For a standard C83/V1 source enrollment that already completed on both APP and
W2, keep the original guarded, fenced Compose project and its private request.
The existing local management operator can explicitly prepare the launch with:

```bash
houfeng-record-platform-admin source-authority continue-compose-launch \
  --request-file "$ORIGINAL_PRIVATE_REQUEST"
```

This uses the existing credentials and the original sealed RID. Keep external
writers, authority renewal, and restart controllers stopped. If the operation
is interrupted, rerun the same command with the same request; preserve its seal,
preparation record, registry and files. Do not make another RID, renew the old
lease, or repair a mismatched fence to make it pass. Incomplete enrollment or
unrecognized state is refused rather than completed by this command.

`prepared_closed` means both bindings were durably published and the successor
is still closed. It does not authorize opening launch, reconnecting networking,
or starting services. This is not the ordinary cold-upgrade path.

### Prepare source dual membership without starting services

For an exact `prepared_closed` C83 source enrollment without installed birth,
the existing operator can authorize the C84 APP upgrade and dual inventory in
one fenced operation. Use the admin executable from the approved local C84
image and pass that image's full immutable image ID:

```bash
houfeng-record-platform-admin source-authority prepare-compose-dual-admission \
  --request-file "$ORIGINAL_PRIVATE_REQUEST" --target-image-id "$C84_IMAGE_ID"
```

Keep the original guard and writer isolation. Use the same request and the same
C84 image for exact retry. This does not re-enroll or rotate W2 credentials. It
migrates APP, creates both signed memberships pending, and prepares the matching
C84 launch while still closed. `dual_prepared_closed` does not admit a writer,
reconnect networking, or enable ordinary cold upgrade or managed boot for an
existing source. Deploying the target workloads and opening their launch still
require explicit authorization and their existing source/W2 runtime inputs.

### Explicitly activate and restore the prepared source deployment

`dual_prepared_closed` is not permission to start services. Once the original
RID, fixed C84 image, existing W2 endpoint and original Compose ingress are
approved for restoration, run the current host admin executable from the
existing root Compose operator shell:

```bash
houfeng-record-platform-admin source-authority activate-compose-launch \
  --request-file "$ORIGINAL_PRIVATE_REQUEST" --target-image-id "$C84_IMAGE_ID"
```

Keep the original request, image, guard, `.env`, released Compose files and
source evidence unchanged. The controller automatically uses UID10002 for the
private source request and launch gate; do not make the request or `.env`
readable to a new principal. Keep unmanaged writers and external restart
controllers stopped through restoration. The approved W2 reader endpoint must
be reachable from the deployed containers, not just the host. The command uses
only the existing reader in an existing read-only mount and does not require
new operator secrets, mounts, proxy configuration or a generic `compose up`.

The command opens the same revision with writers still stopped, verifies dual
renewal first on the maintenance path and then from the normal authority,
restores the original networking, and starts the processor before exposing the
Center at the existing ingress. It returns `restored` only after runtime
readback. This is not permission to run ordinary cold upgrade or managed boot
against an enrolled source; permanent-deletion HTTP stays closed.
The original maintenance bridge remains empty so an interrupted replay can
isolate APP on the same network ID. Keep the bridge with the operation records.

After an interruption, rerun the same command with the exact same inputs.
Do not start containers manually, remove the journal, change the network, or
substitute an image to get past a refusal. If a writer may have started, the
controller must stop and join it and settle old database sessions before it
continues. This does not reverse writes already committed.

### Cold operation recovery

Keep the durable operation, its private request and the guard state. An
interruption may leave ACTIVE even after both processes exit; protected ordinary
work stays closed. If the transition still needs to resume, retry the exact
request and target with the original PostgreSQL postmaster and any applicable
same-boot proof. If PostgreSQL has restarted in this case, keep protected
services stopped and preserve the evidence for separately authorized recovery.
Keep the guard, disposition, journal, database and launch files intact.

For a managed READY operation with a sealed inventory and valid admission and
ready gate for the current boot, the exact request can also verify the retained
deployment after PostgreSQL has restarted. The controller checks the retained
containers, database and attachment identity without running Compose. On a new
boot, first let managed boot publish the valid current gate from the sealed
inventory. Then use the original request to verify runtime readiness.

Unknown state, changed physical namespace, source-enrolled/installed-birth state
or an unsupported prior private 0081 checksum fails closed. The supported path
preserves authentic signed V1 history and uses the same already-admitted physical
namespace. V2 exact repeat verifies existing receipts and state; heartbeat expiry
can legitimately renew.

Do not roll an older image over a database migrated by an incompatible release.
A cold recovery point is not proof that copying or restoring to a different
physical namespace is supported. Keep the old writers stopped after a failed
transition and resolve the durable operation before any controlled restart.
G2 remains NOT_READY; eligible ordinary local C90 deployments retain their
limited permanent-deletion access under the current contract.

Compose does not include the value behind an environment-sourced secret in its
service configuration hash. A plain `docker compose up -d` therefore does not
guarantee that a completed initializer or running application container will be
recreated after a password-only edit. For an unmanaged ordinary installation
without a local boot continuation proof, use this controlled sequence for a
runtime, deletion-worker, migrator, or platform-admin password rotation:

```bash
docker compose stop houfeng houfeng-content-processor houfeng-record-deletion-worker
${EDITOR:-vi} .env
docker compose run --rm houfeng-secrets-init
docker compose run --rm houfeng-db-init
docker compose up -d --force-recreate houfeng houfeng-content-processor houfeng-record-deletion-worker
docker compose ps
```

The explicit secret-staging run is required: Compose does not include an
environment-backed secret's value in the completed one-shot service hash, and
db-init, processor and deletion worker intentionally read their staged read-only
files. Do not restart the application services if either staging or initialization
fails. PostgreSQL's
bootstrap password must be rotated inside PostgreSQL and in `.env` as one
controlled operation before running the same initializer/recreation sequence;
changing only `.env` locks the initializer out. Change the Center admin password
in the authenticated UI after first startup because seed credentials are
ignored once users exist. Rotating `HOUFENG_SESSION_HMAC_KEY` requires explicit
Center recreation and invalidates browser sessions and HMAC-backed agent
credentials, so plan reauthentication/re-enrollment before doing it.

`docker compose down` removes containers and the private default network but
does not delete bind-mounted data. Never delete `./data` unless intentionally
discarding the entire deployment and its recovery point.

## Agent environment

Minimum `/etc/houfeng-agent/agent.env`:

```dotenv
HOUFENG_AGENT_SERVER_URL=http://127.0.0.1:8080
HOUFENG_AGENT_TOKEN_FILE=/etc/houfeng-agent/token
HOUFENG_AGENT_BUFFER_FILE=/var/lib/houfeng-agent/sync-buffer.json
HOUFENG_AGENT_BUFFER_MAX_ENTRIES=4096
HOUFENG_AGENT_BUFFER_MAX_AGE=72h
HOUFENG_AGENT_BUFFER_MAX_BYTES=8388608
```

The token file initially contains an enrollment token issued from the MonitoringInstance onboarding workflow. After enrollment, `houfeng-agent` replaces it with session-scoped credentials so restarts do not reuse the consumed token. Ordinary binary upgrades preserve that session. Explicit reset/reenrollment downgrades old sessions to evidence-only; its center-generated command includes `--reenroll`, stops the running service and atomically replaces the credential file with the new bootstrap token before restarting. The first enrollment creates a new session on the same instance. Create or open the VPS first and use the generated command rather than manually changing the credential file.

Run the agent under the dedicated `houfeng-agent` system user created by the installer. Do not add that user to privileged groups such as `docker` unless the operator accepts the host-control risk. Diagnostic command output is redacted by the agent before upload and by the center before persistence, but redaction is best effort and the remaining text can still reveal operational details such as service names, disk layout, process state, and recent kernel or systemd messages.

## Local agent run

```bash
export HOUFENG_AGENT_SERVER_URL=http://127.0.0.1:8080
export HOUFENG_AGENT_TOKEN_FILE=/tmp/houfeng-agent-token
install -d -m 0700 /tmp/houfeng-agent
export HOUFENG_AGENT_BUFFER_FILE=/tmp/houfeng-agent/sync-buffer.json
make build-agent
./bin/houfeng-agent
```

Use a private agent state directory for the sync buffer. A buffer file placed directly under `/tmp` can fail on hosts where the agent cannot tighten permissions on the shared `/tmp` directory.

On upgrade the previous installer values `65536`, `72h`, `67108864` together
are interpreted as the old default and adopt the new limits. Other configured
combinations remain overrides. If you intentionally require the old sizes with
that exact duration, write the duration as `72h0m0s`. An outage can evict older
telemetry. After an hour, host sampling slows to once per five minutes and up to
ten ordinary samples are grouped before a disk write. A crash can lose the
unwritten tail. Completed command results bypass this delay. A previously
validated Agent uses its private local plan checkpoint to restart offline, then
rechecks Center protocol support before sending any data.

## systemd installation example

Install `clamav-daemon` and `poppler-utils` from the target distribution first. Configure ClamAV to listen only on `127.0.0.1:3310` (or adapt both environment files to a private Unix socket that the `houfeng` user can access), update signatures, and prove the daemon is healthy before starting Houfeng. Center and processor intentionally run as the same unprivileged `houfeng` user so they can access one private Blob tree; the monitored-host agent remains the separate `houfeng-agent` user.

Create the service user and install the center/processor runtime files:

```bash
getent passwd houfeng >/dev/null || sudo useradd --system --home-dir /opt/houfeng --shell /usr/sbin/nologin houfeng
sudo install -d -o houfeng -g houfeng -m 0755 /opt/houfeng
sudo install -d -o houfeng -g houfeng -m 0755 /opt/houfeng/web
sudo install -d -o houfeng -g houfeng -m 0755 /opt/houfeng/docs
sudo install -d -o houfeng -g houfeng -m 0750 /var/log/houfeng
sudo install -d -o houfeng -g houfeng -m 0700 /var/lib/houfeng/attachments
sudo cp -a web/dist /opt/houfeng/web/
sudo cp -a docs/deploy /opt/houfeng/docs/
sudo install -o root -g root -m 0755 bin/houfeng-center /usr/local/bin/houfeng-center
sudo install -o root -g root -m 0755 bin/houfeng-content-processor /usr/local/bin/houfeng-content-processor
sudo install -d -o root -g houfeng -m 0750 /etc/houfeng
sudo tee /etc/houfeng/center.env >/dev/null <<'EOF'
HOUFENG_HTTP_ADDR=:8080
HOUFENG_WEB_DIST_DIR=/opt/houfeng/web/dist
HOUFENG_DATABASE_URL=postgres://houfeng:houfeng@127.0.0.1:5432/houfeng?sslmode=disable
HOUFENG_DATABASE_REQUIRE_TLS=false
HOUFENG_PUBLIC_BASE_URL=https://center.example.com
HOUFENG_INCIDENT_SWEEP_INTERVAL=5s
HOUFENG_INITIAL_USERNAME=admin
HOUFENG_INITIAL_PASSWORD=replace-me-with-a-real-password
HOUFENG_SESSION_HMAC_KEY=replace-me-with-32-plus-random-bytes
HOUFENG_PASSWORD_BCRYPT_COST=10
HOUFENG_ATTACHMENT_BLOB_BACKEND=local
HOUFENG_ATTACHMENT_BLOB_ROOT=/var/lib/houfeng/attachments
HOUFENG_CLAMAV_NETWORK=tcp
HOUFENG_CLAMAV_ADDRESS=127.0.0.1:3310
HOUFENG_CLAMAV_DIAL_TIMEOUT=5s
HOUFENG_CLAMAV_OPERATION_TIMEOUT=2m
HOUFENG_CLAMAV_CHUNK_SIZE=65536
HOUFENG_CLAMAV_RESPONSE_LIMIT=4096
HOUFENG_CONTENT_PROCESSOR_MAX_ATTEMPTS=3
HOUFENG_TELEGRAM_BOT_TOKEN=
HOUFENG_TELEGRAM_CHAT_ID=
EOF
sudo tee /etc/houfeng/content-processor.env >/dev/null <<'EOF'
HOUFENG_DATABASE_URL=postgres://houfeng:houfeng@127.0.0.1:5432/houfeng?sslmode=disable
HOUFENG_ATTACHMENT_BLOB_BACKEND=local
HOUFENG_ATTACHMENT_BLOB_ROOT=/var/lib/houfeng/attachments
HOUFENG_CLAMAV_NETWORK=tcp
HOUFENG_CLAMAV_ADDRESS=127.0.0.1:3310
HOUFENG_CLAMAV_DIAL_TIMEOUT=5s
HOUFENG_CLAMAV_OPERATION_TIMEOUT=2m
HOUFENG_CLAMAV_CHUNK_SIZE=65536
HOUFENG_CLAMAV_RESPONSE_LIMIT=4096
HOUFENG_CONTENT_PROCESSOR_WORKSPACE_ROOT=/run/houfeng-content-processor
HOUFENG_CONTENT_PROCESSOR_OWNER_ID=systemd-processor
HOUFENG_CONTENT_PROCESSOR_LEASE_DURATION=5m
HOUFENG_CONTENT_PROCESSOR_CLEANUP_TIMEOUT=30s
HOUFENG_CONTENT_PROCESSOR_RECONCILIATION_MAX_ITEMS=100
HOUFENG_CONTENT_PROCESSOR_RECONCILIATION_MAX_RUNTIME=30s
HOUFENG_CONTENT_PROCESSOR_RECONCILIATION_RETRY_DELAY=1s
HOUFENG_CONTENT_PROCESSOR_MAX_ATTEMPTS=3
HOUFENG_CONTENT_PROCESSOR_JOB_TTL=24h
HOUFENG_PDFINFO_BINARY=/usr/bin/pdfinfo
HOUFENG_PDFTOPPM_BINARY=/usr/bin/pdftoppm
EOF
sudo chown root:houfeng /etc/houfeng/center.env
sudo chown root:houfeng /etc/houfeng/content-processor.env
sudo chmod 0640 /etc/houfeng/center.env /etc/houfeng/content-processor.env
sudo install -o root -g root -m 0644 docs/deploy/systemd/houfeng-center.service /etc/systemd/system/houfeng-center.service
sudo install -o root -g root -m 0644 docs/deploy/systemd/houfeng-content-processor.service /etc/systemd/system/houfeng-content-processor.service
sudo systemctl daemon-reload
sudo systemctl enable --now houfeng-center houfeng-content-processor
```

For S3, replace the local backend lines in both environment files with the same endpoint/bucket/TLS settings and private `HOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE` / `HOUFENG_ATTACHMENT_S3_SECRET_KEY_FILE` paths. Grant the `houfeng` user read access to those mode-restricted files; never put S3 credentials directly in a tracked unit or environment example. The processor unit creates its private `0700` runtime workspace, sets `LimitCORE=0`, and grants writes only to that workspace and the durable Blob path.

For record-backed processor work, configure the processor's own complete
`HOUFENG_RECORD_INSTANCE_ID`, `HOUFENG_RECORD_DEPLOYMENT_ID` (or its `_FILE`),
`HOUFENG_RECORD_INSTANCE_KIND`, and `HOUFENG_RECORD_INSTANCE_CAPABILITY` against
an actually admitted deployment member. Reusing the API instance name does not
establish processor membership. Ordinary Compose provisions its distinct worker
identity; direct/systemd deployments must supply and admit their own processor
identity and launch configuration.

An enrolled source also requires the independent reader URL in
`HOUFENG_DELETION_WITNESS_DATABASE_URL` (or its `_FILE`) and the exact physical
identity file in `HOUFENG_SOURCE_WITNESS_IDENTITY_FILE`. The processor verifies
the APP enrollment binding with the same validator as Center and closes its
witness pool when the runtime exits. Without witness configuration, source
authorization checks APP enrollment and rejects enrolled record effects;
standalone processing and existing cleanup retain their own authorization paths.
Partial or invalid supplied witness configuration is a startup error. This
configuration does not enable birth certification or permanent deletion.

Then create or open the VPS in the web UI and use **创建并接入 agent** from the VPS detail page. That action creates the scoped MonitoringInstance and opens its onboarding workspace. The primary path is the generated one-command installer. During early development, the same generated command is also the accepted agent upgrade path for an already-bound systemd monitoring instance:

1. Click **生成一键安装命令**.
2. Copy the command shown by the center.
3. Run it on the target Linux systemd host with root privileges or a sudo-capable account.

The generated command has this shape:

```sh
tmp_installer="$(mktemp)" && curl -fsSL 'https://center.example.com/api/agent/install.sh' -o "$tmp_installer" && sudo sh "$tmp_installer" --server-url 'https://center.example.com' --enrollment-token-stdin --install-missing-deps --version 'v1.2.3' --release-repo 'xiangnan0811/houfeng' <<'HOUFENG_ENROLLMENT_TOKEN'
<token>
HOUFENG_ENROLLMENT_TOKEN
status=$?; rm -f "$tmp_installer"; test "$status" -eq 0
```

Important behavior:

- The command is generated by the center from `HOUFENG_PUBLIC_BASE_URL`; the browser must not guess the production URL from its current origin.
- `POST /api/monitoring-instances/{monitoring_instance_id}/install-command` issues a fresh 30-minute one-time enrollment token. Regenerating a command invalidates the previous active token for that MonitoringInstance.
- Explicit reenrollment is distinct from a binary upgrade: when token issuance observes a pending instance with prior sessions, the generated command includes `--reenroll`. This path replaces old session credentials with the new bootstrap token after stopping the service; an ordinary installer rerun retains its existing session credentials. Old sessions can still report minimal online evidence and never regain collection or command permissions.
- If the center was built with the placeholder `dev` version or without `HOUFENG_PUBLIC_BASE_URL`, command generation returns a configuration error instead of guessing.
- `/api/agent/install.sh` is a public, read-only script route served by the deployed center. It contains no deployment-specific token until the generated command feeds a token through `--enrollment-token-stdin` at execution time.
- GitHub Release also hosts `houfeng-agent_<version>_source.tar.gz` and `houfeng-agent_<version>_licenses.txt` alongside the two Linux binaries, `sha256sums.txt` and `sha256sums.txt.minisig`; the install script is served by Center, not GitHub raw/release assets. The installer downloads only the selected binary and signed checksums; source and license assets remain independently verifiable in that manifest. The workflow resolves its source ref to one commit before either asset or image builds, including manual dispatches.
- `--install-missing-deps` grants consent only for the existing minisign recovery. Manual runs can omit it for a minisign prompt or pass `--no-install-missing-deps`; it never installs Bash, jq or other detector dependencies.
- Treat the generated command as a secret: do not paste it into tickets, chat, screenshots, process logs, or shell transcripts you plan to share.

The installer supports Linux systemd hosts on `amd64` and `arm64`. It fails before writing runtime files when the OS, architecture, service manager, downloader, or checksum tools are unsupported. If `minisign` is missing, the generated command allows downloading upstream `minisign` 0.12, verifies its pinned tarball SHA256 and installs the matching static binary to `/usr/local/bin/minisign`; declining dependency recovery stops before agent changes. The installer downloads the selected release asset and signed checksums, verifies the manifest signature and exact checksum entry, then replaces the agent binary and changes systemd state. It writes `agent.env`, creates the state directory, installs the unit, reloads systemd, enables and starts or restarts the service. Token files use mode `0600`: ordinary binary upgrades preserve existing session credentials; an explicit `--reenroll` command first stops the service and atomically replaces them with the new bootstrap token. Neither path requires a separate manual restart.

If an old command fails with `houfeng-agent install: minisign is required to verify release checksums`, first inspect the copied command. Commands generated by `v0.55.0` do not contain `--install-missing-deps`, and the `v0.55.0` installer stops immediately when `minisign` is missing. This is especially visible on Debian 11 bullseye and older Ubuntu hosts where `apt install minisign` may return `E: Unable to locate package minisign`. This is not a reason to disable signature verification or edit release checksum files.

Use the fixed-center recovery path:

1. Discard the old generated command and its one-time enrollment token.
2. Use the matching Center/Agent candidate for the current fresh installation. The historical `v0.55.1` installer fix does not permit mixed old/new protocols or conversion of an existing business database.
3. Confirm the center is serving a fixed installer before regenerating commands:

   ```bash
   curl -fsSL https://center.example.com/api/agent/install.sh | grep -- '--install-missing-deps'
   ```

4. Regenerate the MonitoringInstance install/upgrade command from the fixed center.
5. Confirm the regenerated command includes `--install-missing-deps`, and that `--version` points at the fixed release whose GitHub Release contains `houfeng-agent_<version>_linux_amd64`, `houfeng-agent_<version>_linux_arm64`, `sha256sums.txt`, and `sha256sums.txt.minisig`.
6. Run the regenerated command on the target host.

If the center cannot be upgraded immediately, manually install a trusted compatible `minisign` verifier as a temporary host-level workaround, then rerun the old command. Keep this as an emergency bridge only; the durable fix is a regenerated command from a fixed center.

Manual installation remains a troubleshooting fallback when investigating installer failures:

```bash
getent passwd houfeng-agent >/dev/null || sudo useradd --system --home-dir /var/lib/houfeng-agent --shell /usr/sbin/nologin houfeng-agent
sudo install -d -o houfeng-agent -g houfeng-agent -m 0750 /etc/houfeng-agent
sudo install -d -o houfeng-agent -g houfeng-agent -m 0750 /var/lib/houfeng-agent
sudo install -o root -g root -m 0755 bin/houfeng-agent /usr/local/bin/houfeng-agent
sudo tee /etc/houfeng-agent/agent.env >/dev/null <<'EOF'
HOUFENG_AGENT_SERVER_URL=https://center.example.com
HOUFENG_AGENT_TOKEN_FILE=/etc/houfeng-agent/token
HOUFENG_AGENT_BUFFER_FILE=/var/lib/houfeng-agent/sync-buffer.json
HOUFENG_AGENT_BUFFER_MAX_ENTRIES=4096
HOUFENG_AGENT_BUFFER_MAX_AGE=72h
HOUFENG_AGENT_BUFFER_MAX_BYTES=8388608
EOF
sudo chown root:houfeng-agent /etc/houfeng-agent/agent.env
sudo chmod 0640 /etc/houfeng-agent/agent.env
printf '%s' '<30-minute-one-time-enrollment-token>' | sudo tee /etc/houfeng-agent/token >/dev/null
sudo chown houfeng-agent:houfeng-agent /etc/houfeng-agent/token
sudo chmod 0600 /etc/houfeng-agent/token
sudo install -o root -g root -m 0644 docs/deploy/systemd/houfeng-agent.service /etc/systemd/system/houfeng-agent.service
sudo systemctl daemon-reload
sudo systemctl enable houfeng-agent
if systemctl is-active --quiet houfeng-agent; then
  sudo systemctl restart houfeng-agent
else
  sudo systemctl start houfeng-agent
fi
```

Adjust users, paths, PostgreSQL URL, TLS/reverse-proxy setup, public center URL, and token file ownership for the target host. Do not start or restart the agent until `/etc/houfeng-agent/token` contains a valid unexpired enrollment token or post-enrollment sync credentials.

### Enable Agent online upgrades

Agent online upgrades are available to existing Center administrators by default. A standard HTTPS Center uses its existing deployment credentials for a stable signing identity. An installation that already supplied `HOUFENG_AGENT_UPGRADE_SIGNING_KEY_FILE` retains that signer for its previously pinned updaters and unresolved attempts. Keep its file with the deployment backup while those updaters use it.

For a new Linux systemd host, run the standard installation command from Center. It installs the signed updater and registers its identity automatically alongside ordinary enrollment.

For a connected host installed before this behavior, open its monitoring instance, choose **管理 → 准备在线升级…**, and run the copied command once as the host administrator. It preserves the binding, credentials, and queued samples. A supported updater-capable signed version retains the Agent, so a later compatible newer release can be previewed; a supported older Agent may instead reach the desired signed release during preparation.

Verify the actual running version, the registered updater's signed live report bound to the current full session, a fresh trusted heartbeat and a valid non-backfilled sample; check a later sample for sustained sync. Choose **管理 → 在线升级 agent…** to preview the release: if the report's version and digest match that release and the host is otherwise eligible, the preview shows **主机已是目标版本** (`already_installed`), so no batch for that same release is needed. The monitoring list provides bulk upgrade, with canary confirmation and subsequent wave release.

Automatic setup uses the configured HTTPS Center. An HTTP-only instance retains ordinary monitoring.

An unreachable host without an updater needs a trusted host access channel to enable it. An issued activation permit can remain in progress during a disconnect. Wait for actual reconciliation before retrying the same host. For a locally committed target that cannot re-establish sync, use the trusted host management channel and follow the [recovery contract](../spec/contracts/agent-upgrade.md). Preserve the queue and credentials during recovery.

An authorized root operator can explicitly disable online upgrades using the installer with `--disable-online-upgrades`. This archives the updater state and identity without clearing the Agent queue or credentials. An unresolved local activation blocks disablement. An interrupted disablement can be resumed with the same installer option. Once it completes, an explicit ordinary re-enrollment can proceed under the existing enrollment contract.

If the updater identity is lost while a permit remains unresolved, keep the VPS reservation. Recover the existing trusted updater identity and durable state through an authorized host channel if available. Inspect the installed digest, updater journal and current sync evidence. Reconnect the original identity for reconciliation before replacing a pinned key. Preserve any contradictory or incomplete evidence for manual investigation.

### Select and diagnose the Agent uplink

The Linux Agent automatically uses a single identifiable default-route interface. For policy routing, equal-cost paths, different IPv4 and IPv6 uplinks, or a default route through a veth link, set `HOUFENG_AGENT_NETWORK_INTERFACE` to the exact interface name. Select the accounting layer that matches the traffic you want to monitor, such as a bond, VLAN, or physical uplink. The reading includes all bytes on that interface.

For a systemd installation, use `sudo systemctl edit houfeng-agent` to keep the override in a drop-in across installer upgrades. Replace `ens3` with the actual uplink name.

```ini
[Service]
Environment=HOUFENG_AGENT_NETWORK_INTERFACE=ens3
```

After applying an approved configuration change, restart `houfeng-agent` and inspect `journalctl -u houfeng-agent`. The Agent logs the selection mode, interface and changes or unavailable reasons. Check default routes with `ip -4 route show default` and `ip -6 route show default`. Compare successive `/proc/net/dev` counters for the chosen interface over the same interval as the Agent samples.

Older Agents counted all non-loopback interfaces, including internal container traffic. Those stored readings retain their original meaning. A v2 replay keeps the collection-time meaning even if the Agent binary has since changed. Upgrade the Agent on the monitored host to start collecting uplink rates. A Center upgrade alone does not change the host's counters or reconstruct historical uplink traffic.

## Authentication

The center protects application API routes with a session-cookie auth layer. Health, authentication endpoints (including public login), public installer download, and token-authenticated agent enroll/sync routes have their own semantics. Required environment variables:

| Variable | Required | Default | Purpose |
| --- | --- | --- | --- |
| `HOUFENG_INITIAL_USERNAME` | yes | — | Admin username seeded on first startup. |
| `HOUFENG_INITIAL_PASSWORD` | yes | — | Admin password seeded on first startup (bcrypt-hashed before persisting). |
| `HOUFENG_INITIAL_PASSWORD_FILE` | no | — | File path containing the initial admin password; takes precedence over `HOUFENG_INITIAL_PASSWORD`. |
| `HOUFENG_INITIAL_DISPLAY_NAME` | no | username | Display name for the seed user. |
| `HOUFENG_SESSION_TTL` | no | `168h` | Rolling session lifetime; refreshed on each authenticated request. |
| `HOUFENG_SESSION_HMAC_KEY` | yes | — | At least 32-byte HMAC secret for hashing session IDs at rest; keep stable across restarts. |
| `HOUFENG_SESSION_HMAC_KEY_FILE` | no | — | File path containing the session HMAC secret; takes precedence over `HOUFENG_SESSION_HMAC_KEY`. |
| `HOUFENG_RECORDS_ENABLED` | no | `false` | Enables the records/evidence platform. |
| `HOUFENG_RECORD_INSTANCE_ID` | no | — | Optional 0051 membership instance id. Must be set together with the other three record-identity variables. |
| `HOUFENG_RECORD_DEPLOYMENT_ID` | no | — | Optional `dp-` + 64 hex deployment id bound into the named AdmissionGate. |
| `HOUFENG_RECORD_INSTANCE_KIND` | no | — | Optional instance kind: `api`, `worker`, or `recovery`. |
| `HOUFENG_RECORD_INSTANCE_CAPABILITY` | no | — | Optional membership capability token. Empty or unactivated membership still fail-closes writes. |
| `HOUFENG_COMPARISON_ENABLED` | no | `false` | Enables the comparison workbench routes. Requires `HOUFENG_RECORDS_ENABLED=true` and a mounted comparison HMAC keyring. |
| `HOUFENG_COMPARISON_INTENT_KEYRING` | no | — | Directory of independent 0400 comparison HMAC keys. Required when comparison is enabled. Mount the path; do not COPY key bytes into the image. Do not reuse session, deletion, or backup keys. |
| `HOUFENG_COMPARISON_INTENT_KEY_ID` | no | — | Current key file name inside the comparison keyring. Required when comparison is enabled. |
| `HOUFENG_COMPARISON_ADMISSION_BUDGET_BYTES` | no | `67108864` | Process-local comparison admission budget. Must be at least 8 MiB. |
| `HOUFENG_PORTABILITY_ENABLED` | no | `false` | Enables record export preview/download routes. Requires `HOUFENG_RECORDS_ENABLED=true`. |
| `HOUFENG_PASSWORD_BCRYPT_COST` | no | Go bcrypt default cost | Cost used for newly seeded or changed passwords; validate with a latency benchmark before raising. |

Behavior:

- On first startup with an empty `users` table, the center creates a single
  admin user from the environment variables.
- On subsequent startups (any rows present in `users`) the variables are
  **ignored**; password rotation is done through the authenticated change-password
  flow, not by re-setting the env var.
- Sessions are stored in the `sessions` table, persisted by HMAC hash rather
  than plaintext session ID, and delivered as Secure + HttpOnly +
  SameSite=Strict cookies named `__Host-houfeng_session`.
  The HMAC secret is loaded from `HOUFENG_SESSION_HMAC_KEY` or
  `HOUFENG_SESSION_HMAC_KEY_FILE`; rotating it invalidates existing browser
  sessions. A background worker sweeps expired rows hourly.
- Agent enrollment/sync endpoints continue to authenticate via enrollment or sync tokens (independent of the user session layer); `/api/agent/install.sh` is a public read-only installer script and does not carry a token by itself.

### HTTPS requirement

The session cookie carries the `Secure` attribute. Browsers will not send it over plain HTTP, so authenticated deployments must terminate HTTPS at a reverse proxy (Caddy, Nginx, etc.) and forward to `HOUFENG_HTTP_ADDR`. Running the center directly on a public network without HTTPS will break browser login and **must not** be done.

## Reverse proxy and TLS

Houfeng can run behind a local reverse proxy that terminates TLS and forwards to `HOUFENG_HTTP_ADDR`. The center itself remains the single API/UI process.

## Operational verification

After local/systemd startup:

```bash
curl -fsS http://127.0.0.1:8080/api/healthz
systemctl status houfeng-center
systemctl status houfeng-content-processor
systemctl status clamav-daemon
systemctl status houfeng-agent
sudo test -d /var/lib/houfeng/attachments
sudo test "$(stat -c '%a' /var/lib/houfeng/attachments)" = 700
journalctl -u houfeng-center -n 100 --no-pager
journalctl -u houfeng-content-processor -n 100 --no-pager
journalctl -u houfeng-agent -n 100 --no-pager
```

After Docker Compose startup:

```bash
docker compose ps
docker compose logs --tail=100 houfeng houfeng-content-processor clamav
docker compose exec -T db pg_isready -U postgres -d houfeng
curl -fsS https://center.example.com/api/healthz
```

Continue with `docs/operations/fresh-install-smoke-run.md` for the full fresh-install path.

## VPS lifecycle installation boundary

Migration `0067` supports a fresh business installation only. Existing VPS,
MonitoringInstance, service, domain, Target or subscription data that needs
conversion causes an explicit rejection. The older state preflight cannot make
that database eligible; a clean preflight is not permission to map old states
or delete data. Released migrations `0065`/`0066` and their historical snapshots
remain unchanged, but their old upgrade procedure is not the current path.

Use a separately provisioned empty database for local acceptance and deploy
matching Center, SPA and Agent binaries. Run migrations through the configured
owner or current scoped-migrator path before starting writers. Do not mix old
and new Center writers or Agent protocols. Preserve the previous environment;
rebuilding it requires its own explicit authorization and verified recovery
material.

Application rollback never reverses migrations. Do not drop lifecycle history,
session evidence or constraints to make an old binary start. Recover forward
with a matching candidate, or restore a coordinated pre-change recovery point
through a separately authorized procedure with all writers stopped.

If an explicit live heartbeat window was saved, the stored
`center_settings.retention_policy` contains `live_heartbeat_days`. Older Center
binaries reject that key when reading settings. Before an otherwise supported
application rollback, clear the field and save in a version that supports it.
Verify that the stored JSON no longer contains the key before switching images.
Recover deleted heartbeats through an authorized restore of a coordinated backup
if needed. See the [retention contract](../spec/contracts/retention.md#实时心跳短窗口).

## Coordinated v2 Agent sync upgrade (C79 → C80)

This is an operator procedure, not permission to upgrade a running deployment.
C80 removes the old permanent replay tables and requires protocol revision 2;
Center and every Agent must cross this boundary together. Retain the configured
30-day raw and 365-day daily-aggregate policy; the migration does not rebuild
assets, monitoring identities, credentials, raw observations, or business history.

1. While still on the old version, correct trusted-proxy CIDRs from the actual
   socket peer and verify queues can drain. If necessary, use a separately
   reviewed receiver-budget-only fix; never run the v2 binary against C79.
2. Inventory **every** old Agent writer, including paused, retired, and
   evidence-only sessions. Stop each old Agent, then read its actual buffer file
   and require a valid empty JSON array. Nonempty means restart that old Agent,
   let it drain, stop it, and check again. Never delete or truncate the queue.
   Missing, unreadable, invalid, offline, or unaccounted-for Agents block the
   cutover; do not assume their queues are empty.
3. With all Agent and Center writers stopped, capture one coordinated recovery
   point containing PostgreSQL, attachments, Records authority, and every Agent's
   credentials and buffer. Preserve existing historical `data/logs` in backups.
4. Use the configured scoped migrator to converge C80, then start the matching
   Center and verify `/api/healthz` advertises revision `2` and replay window
   `131072`. Upgrade every Agent while preserving credentials and empty buffers.
   The new Agent checks capabilities before rewriting the queue, creates its
   durable producer/sequence envelope, and fails closed on nonempty legacy data.
5. Start the upgraded Agents and verify current heartbeats, bounded receipts,
   queue drainage, and readable rotated logs. Old-protocol sync must return
   HTTP 426 without refreshing trusted online evidence or writing facts.

After C80, do not roll back to a Center or Agent that cannot understand v2.
Never restore only a database or only an Agent buffer snapshot, and never
renumber a rejected queue or automatically re-enroll to conceal a conflict.
The ordinary disaster recovery wizard above permits surviving Agents to keep
valid newer v2 queues while the old Center is isolated. Coordinated rollback
outside this procedure requires separate authorization, all writers stopped, restoration of
the same coordinated recovery point, and renewed admission/protocol checks.
Local isolated upgrade drills do not establish that a production fleet has
completed this inventory, drain, backup, or upgrade.
