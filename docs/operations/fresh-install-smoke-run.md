# Houfeng fresh-install smoke run

## Purpose

This smoke run verifies the current first operating path for `候风 / Houfeng Fleet Control Plane`:

1. build and start the center against PostgreSQL;
2. log in with the initial admin user;
3. create a VPS as the business subject;
4. create the VPS-scoped MonitoringInstance from the VPS detail page;
5. generate a center-owned one-command agent install command;
6. enroll/sync an agent;
7. create a Target and ProbeItem;
8. receive observations;
9. trigger and recover an incident;
10. verify events and notification records.

The primary onboarding path starts at the VPS detail page: create or open the VPS, create the VPS-scoped MonitoringInstance there, then use the generated install command from the MonitoringInstance onboarding page or `POST /api/monitoring-instances/{monitoring_instance_id}/install-command`. Manual enrollment-token issuance is kept only as an API/troubleshooting fallback.

## Evidence levels

- **Automated:** repository commands that can run in a complete development environment.
- **Local PostgreSQL required:** live center process and reachable PostgreSQL.
- **Linux systemd agent required:** full one-command installer path on a Linux `amd64` or `arm64` host running systemd.
- **Manual / notification-provider required:** optional Telegram/Feishu delivery evidence or operator-captured UI screenshots.

## Lifecycle acceptance on an isolated fresh database

Use a new database and matching Center/Agent binaries. The lifecycle migration refuses old business data requiring conversion; this procedure does not authorize deleting an existing environment.

After onboarding, verify these actions from the VPS detail page and API readback:

1. Save arbitrary usage tags and a fixed resource expiry without a subscription. Set the renewal intent to not renew, verify the provider auto-renew check is still independent, and retain that intent after a one-time renewal.
2. Pause monitoring: collection stops but fresh online evidence continues. Retire once: the default monitoring list and running abnormal counts exclude it, history remains accessible, and a new repeated transition is rejected. Retry the original idempotent request and verify no duplicate audit.
3. Reinstall through explicit reenrollment: the instance ID stays the same, a new session appears in phase history, and the old session never regains collection or command permissions.
4. Link one service and domain to two VPS assets. End one association and verify its snapshot/history plus the other current association. Exercise overlapping shared maintenance and manual pause before ending one maintenance action.
5. Check archive preview with a running, paused and retired Agent. A fresh heartbeat from any session blocks archival. Previously enrolled resources need 180 minutes since the latest trusted heartbeat or session issuance, plus a fresh Center receiver-health check. After a restart or reception failure, wait for a healthy check and open a fresh preview. Inspect the structured reason, last trusted online time and any upcoming eligibility time. Use the PostgreSQL regression tests for deterministic boundary and fault-injection checks. Do not alter a live environment's clock or safety rows.
6. For a truly never-enrolled VPS, explicitly confirm that exception with name/reason and the current preview digest. Submit with one idempotency key and retry after simulated response loss. Verify current relations end, exclusive probes stop, shared objects remain, and historical records survive.
7. Start an old Agent after archive: the VPS remains archived and one follow-up records its online evidence. Restore the VPS and verify idle usage, retired monitoring, closed associations, and no replay of old commands.
8. Repeat desktop/mobile and dark/light browser checks. Verify a late response after switching VPS cannot change the new object's dialog or qualification, and a stale preview never automatically resubmits.

Capture local process, API, PostgreSQL and browser evidence separately. These checks do not establish release, signed-installer or production acceptance.

For a repeatable isolated protocol regression, run `bash scripts/test-vps-lifecycle-live.sh` from the repository root. It builds matching binaries, starts disposable PostgreSQL, and checks live enrollment, pause, retirement, reenrollment, replay rejection, shared relations, restoration and archived-agent follow-ups. `--keep` retains that disposable environment for browser checks; create the reported workspace's `STOP` file to clean up. Its archive-reappearance case deliberately ages safety timestamps inside the disposable fixture: this proves transaction behavior, not an elapsed 180-minute observation in a real deployment. The fixture uses the core profile with Records disabled and does not verify signed release installation or Records deployment.

## Prerequisites

```bash
go version
node --version
npm --version
psql --version
```

The loopback HTTP examples below are for local API/manual-agent checks. For a remote Linux installer or browser run, use a reachable HTTPS origin with the reverse proxy configured by the [deployment guide](../deploy/local-and-systemd.md), set `HOUFENG_PUBLIC_BASE_URL` to it, and replace API/browser origins consistently. A remote agent cannot reach this center through its own `127.0.0.1`.

Required center environment:

```bash
export HOUFENG_HTTP_ADDR=:8080
export HOUFENG_WEB_DIST_DIR=web/dist
export HOUFENG_DATABASE_URL='postgres://houfeng:houfeng@localhost:5432/houfeng?sslmode=disable'
export HOUFENG_DATABASE_REQUIRE_TLS=false
export HOUFENG_PUBLIC_BASE_URL='http://127.0.0.1:8080'
export HOUFENG_INCIDENT_SWEEP_INTERVAL=5s
export HOUFENG_INITIAL_USERNAME=admin
export HOUFENG_INITIAL_PASSWORD='replace-me-with-a-real-password'
export HOUFENG_SESSION_HMAC_KEY='replace-me-with-32-plus-random-bytes'
```

`HOUFENG_PUBLIC_BASE_URL` is required for generated install commands. It must be an externally reachable absolute `http(s)` URL without query or fragment. For production-like one-command testing, build `houfeng-center` with a real release version and ensure the matching GitHub Release contains the Linux agent assets published by the release workflow before generating the command; `VERSION=dev` intentionally makes install-command generation return a configuration error.

Build:

```bash
cd web && npm ci && npm run build
cd ..
make build-center VERSION=v1.2.3
make build-agent-release VERSION=v1.2.3
```

Local build outputs expected under `dist/`:

- `houfeng-agent_v1.2.3_linux_amd64`
- `houfeng-agent_v1.2.3_linux_arm64`
- `houfeng-agent-updater_v1.2.3_linux_amd64`
- `houfeng-agent-updater_v1.2.3_linux_arm64`
- `agent-upgrade.json`
- `houfeng-agent_v1.2.3_source.tar.gz`
- `houfeng-agent_v1.2.3_licenses.txt`
- `sha256sums.txt`

The release workflow additionally signs the checksum manifest as `sha256sums.txt.minisig`; the local build target does not generate this signature.

The release target first rejects tracked/index changes and non-ignored untracked files before building or creating outputs; ignored scratch remains allowed and unchanged. For a dirty local candidate, use the manual `make build-agent` path rather than producing a release with mismatched corresponding source.

The release workflow uploads both binaries, the complete tracked release-HEAD source archive, the project/third-party license bundle and signed checksums on `release.published`. The archive includes embedded detector source/assets, license, original upstream source, modification notes/hash manifest and Go/build materials; archive and license-bundle hashes are covered by the same signed manifest. Use a clean checkout to verify source correspondence; dirty local builds are not release evidence. Houfeng-owned code is explicitly licensed under AGPL-3.0-only; third-party licenses and actual-version corresponding-source obligations remain applicable, with no subprocess exemption. All publication jobs use one resolved source commit. The installer itself remains served by Center at `/api/agent/install.sh`.

For API-only local smoke on the same machine, `make build-agent` plus the manual fallback appendix can still verify enroll/sync behavior, but it does not verify the release-asset installer path.

## Start center

```bash
./bin/houfeng-center > /tmp/houfeng-center.log 2>&1 &
CENTER_PID=$!
```

Health check:

```bash
curl -fsS http://127.0.0.1:8080/api/healthz
```

Expected: HTTP 200 JSON response containing center health metadata.

Stop the center at the end with `kill "$CENTER_PID"`. If you also start a local foreground/background agent through the troubleshooting appendix, stop it too.

## Effective-settings, restart, and upgrade acceptance (local only)

This subsection is an acceptance procedure for the deployment/page ownership
boundary. Use a disposable local PostgreSQL database and a loopback Center
(`127.0.0.1` on a task-specific port). Generate clearly fake Telegram tokens
and chat IDs such as A/B sentinels; never use a real provider credential, a
production database, or a production URL. Do not trigger an enabled Center
notifier against the public Telegram endpoint; use the loopback harness below
for delivery assertions, and do not add a Center environment variable or test
backdoor for a fake provider.

### Fresh row, effective reads, and real restart

1. Start the Center with an empty settings singleton,
   `HOUFENG_TELEGRAM_BOT_TOKEN=<fake-A>`,
   `HOUFENG_TELEGRAM_CHAT_ID=<chat-A>`, and
   `HOUFENG_INCIDENT_SWEEP_INTERVAL=60s`. Log in as a supervisor and read
   `GET /api/settings`, `GET /api/dashboard`, and the deployment snapshot.
   The settings response must show Telegram `mode=inherit`, effective
   `source=deployment`, `active=true`, safe token presence/mask, and
   `incident_sweep.mode=inherit` with `deployment_seconds=60`; the dashboard
   must report only effective configured booleans. Query the disposable
   database to confirm that GET did not create `center_settings`.
2. Use the real Settings page (or a valid current full-form PUT fixture; do
   not replay the masked GET response) to save Telegram `mode=override` with
   only a changed chat ID and no `bot_token`, plus sweep
   `incident_sweep_mode=override` with 17 seconds. The response and a direct
   notification read must prove that the lock-local merge retained fake-A,
   stored the new chat, and made sweep 17 page-owned. Saving an unrelated
   subscription field in between must not import a token or change sweep
   ownership.
3. Stop this Center process and start a new process against the same
   disposable database with fake-B/chat-B and
   `HOUFENG_INCIDENT_SWEEP_INTERVAL=90s`. This is a real process restart, not
   a second repository constructor. The override must still use fake-A/new
   chat/17 seconds. The deployment summary may show B/90, but it must not
   replace the effective database values.
4. Save Telegram `mode=disabled`, stop/restart once more if needed, and verify
   that the effective channel is inactive, Dashboard reports
   `telegram_configured=false`, and incident plus subscription dispatches are
   suppressed without contacting the loopback provider despite deployment B.
   Save `mode=inherit` and sweep `incident_sweep_mode=inherit`; verify the
   response now uses fake-B/chat-B and 90 seconds. The raw row must have empty
   Telegram credentials and inherited ownership; a later restart with another
   deployment value is allowed to change this effective state.
5. Confirm strict failures with the same database: outer/body or optional
   fields set to JSON `null`, blank/whitespace or masked override tokens,
   half-configured override credentials, unknown/empty modes, and old
   runtime-managed wire keys all return 400 and leave the row unchanged.
   Confirm `Cache-Control: private, no-store` on GET/PUT and that raw
   sentinels never appear in API errors, logs, or browser DOM.

For notification delivery evidence, use a throwaway Go harness that calls the
real repository/dispatcher and constructs
`notify.NewTelegramNotifierWithBaseURL` with a loopback HTTP receiver. The
receiver may return `{"ok":true}` and must assert the expected
`/bot<fake-token>/sendMessage` path and chat ID for inherited, override,
disabled, and restored states. This proves local HTTP-provider wiring only; it
does not prove delivery by Telegram and must never send to Telegram.

### Cold C74 migration and new-runtime preservation

Use the repository's actual isolated C74 PostgreSQL fixture and migrator, not a
test-only `CenterSettings` reconstruction or a repository re-instantiation:

1. Start the old C74 Center/runtime against the disposable database, with an
   existing settings row whose sweep is a non-default value (for example 17),
   then stop **all old settings writers**.
2. Run the real registered migrator from C74 to the new schema and inspect
   the committed row. The migration must preserve the old sweep value and
   mark the existing row page-owned; an absent singleton must remain absent.
   Repeat the migrator and verify it does not rewrite the value/ownership.
3. Start the new Center with deployment sweep 90 and fake-B credentials. A
   migrated row still reads as page-owned 17 until an explicit inherit/reset;
   only then does the new process use deployment 90. Exercise the deployment
   snapshot endpoint with a supervisor and repeat it as a normal active admin:
   the former receives only the allowlisted safe snapshot, while the latter
   receives 403 and no values (unauthenticated is 401; non-GET is 405).

Record local PostgreSQL, process, API, browser, migration, and loopback
provider evidence separately. This subsection establishes neither CI nor
release nor production acceptance; no step authorizes real Telegram traffic or
production deployment.

## Step 0: Log in and keep a session cookie

Protected application API routes require the session cookie. `/api/healthz`, public installer and agent token-authenticated routes, and authentication endpoints such as login have their own authentication semantics. Log in once and reuse the cookie jar for every protected center API call below.

```bash
umask 077
HOUFENG_SMOKE_DIR="$(mktemp -d)"
COOKIE_JAR="$HOUFENG_SMOKE_DIR/cookie.txt"
curl -fsS -c "$COOKIE_JAR" -b "$COOKIE_JAR" \
  -X POST http://127.0.0.1:8080/api/auth/login \
  -H 'Content-Type: application/json' \
  -d '{
    "username": "'"$HOUFENG_INITIAL_USERNAME"'",
    "password": "'"$HOUFENG_INITIAL_PASSWORD"'"
  }'
```

Expected: HTTP 200 JSON response with the current user and a `__Host-houfeng_session` cookie in `$COOKIE_JAR`.

## Step 1: Create a VPS and its scoped MonitoringInstance

```bash
VPS_CREATE_KEY="$(openssl rand -hex 16)"
curl -fsS -b "$COOKIE_JAR" -X POST http://127.0.0.1:8080/api/vps \
  -H "Idempotency-Key: $VPS_CREATE_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
    "display_name": "smoke-vps-01",
    "provider_name": "local",
    "region": "local",
    "city": "local",
    "ipv4": "127.0.0.1",
    "ssh_host": "127.0.0.1",
    "labels": ["smoke", "fresh-install"],
    "note": "fresh-install smoke VPS"
  }'
```

Generate each idempotency key once per create intent; retries of that same request reuse its key and body. The VPS and scoped MonitoringInstance use separate keys.

Record the returned `vps_id`, then create the monitoring instance through the VPS-scoped contract:

```bash
MONITORING_CREATE_KEY="$(openssl rand -hex 16)"
curl -fsS -b "$COOKIE_JAR" -X POST 'http://127.0.0.1:8080/api/vps/<vps_id>/monitoring-instances' \
  -H "Idempotency-Key: $MONITORING_CREATE_KEY" \
  -H 'Content-Type: application/json' \
  -d '{}'
```

Record the returned `monitoring_instance_id`. It permanently belongs to this VPS. A second current instance, independent collection POST, cross-VPS relinking and unlinking are rejected. Retired instances remain in VPS history.

## Step 2: Generate the one-command install command

Preferred UI path:

1. Open `http://127.0.0.1:8080/`.
2. Log in.
3. Open `/vps`, create or open the smoke VPS, then click **创建并接入 agent** from the VPS detail page.
4. After the scoped MonitoringInstance is created, click **生成一键安装命令** and copy the command shown by the center.

API equivalent:

```bash
curl -fsS -b "$COOKIE_JAR" \
  -X POST 'http://127.0.0.1:8080/api/monitoring-instances/<monitoring_instance_id>/install-command'
```

Expected response fields:

- `command`
- `issued_at`
- `expires_at`
- `installer_url`
- `public_base_url`
- `agent_version`
- `release_repo`

The generated command downloads the center-served `/api/agent/install.sh`, passes a 30-minute one-time enrollment token, and tells the installer which GitHub Release repository/version to use for the Linux agent binary. Regenerating the command invalidates the previous active token for that MonitoringInstance.

For explicit reset/reenrollment with prior sessions, verify the generated command includes `--reenroll`. It stops the service and atomically replaces the credential file with the new bootstrap token; subsequent enrollment creates a new session on the same instance. A normal binary-upgrade rerun preserves credentials. Verify the old session remains evidence-only and cannot keep collecting simply because its old file existed.

Treat the full command as secret material. Do not paste it into public issues, screenshots, shared shell transcripts, or long-lived logs.

If this step returns `public base URL is not configured`, set `HOUFENG_PUBLIC_BASE_URL` and restart the center. If it returns `agent release version is not configured`, rebuild the center with a real version such as `make build-center VERSION=v1.2.3` and ensure matching release assets exist.

## Step 3: Run the generated installer on a target host

Run the exact generated command once on a Linux systemd `amd64` or `arm64` host with root privileges or a sudo-capable account.

Expected installer behavior:

- detects Linux/systemd and supported architecture before writing runtime files;
- preflights working Bash >=4 and jq in `/usr/bin` or `/bin` before release downloads, service changes or Agent file writes; missing tools stop safely even with `--install-missing-deps`, with manual repair instructions and no package-manager/dependency install (the existing minisign policy below is separate);
- if `minisign` is missing, the generated command's `--install-missing-deps` flag allows the installer to download upstream `minisign` 0.12, verify the pinned tarball SHA256, and install `/usr/local/bin/minisign`;
- downloads `houfeng-agent_<version>_linux_<amd64|arm64>`, `sha256sums.txt`, and `sha256sums.txt.minisig` from the configured GitHub Release;
- verifies the checksum manifest signature with the installer-pinned public key, then verifies the exact checksum entry before replacing `/usr/local/bin/houfeng-agent` or starting the service;
- writes `/etc/houfeng-agent/agent.env` and `/etc/houfeng-agent/token` with restrictive permissions;
- enables and starts `houfeng-agent` with systemd.
- for standard HTTPS onboarding, verifies the matching updater and compatibility metadata and prepares online upgrades as part of the same command. Verify that ordinary administrator access works with no extra upgrade settings and that the instance becomes eligible after its first signed live report. See the [online upgrade guide](../deploy/local-and-systemd.md#enable-agent-online-upgrades) for the existing-host preparation flow.

Expected runtime behavior:

- agent enrolls through `/api/agent/enroll`;
- subsequent syncs call `/api/agent/sync`;
- the embedded detector uses only Bash/jq plus shell builtins and the private Agent fetch helper, not curl/dig/bc. If dependencies later disappear, four script-backed service results and keyless geography become `detector_dependency_missing`, while monitoring and independent probes continue; no old-algorithm fallback is permitted;
- enrollment returns session-scoped credentials; identity confirmation and the first accepted real-time signal change the lifecycle from `待接入` to `已接入`, even before performance samples arrive.

Check from the center machine:

```bash
curl -fsS -b "$COOKIE_JAR" 'http://127.0.0.1:8080/api/monitoring-instances/<monitoring_instance_id>/onboarding'
curl -fsS -b "$COOKIE_JAR" 'http://127.0.0.1:8080/api/monitoring-instances/<monitoring_instance_id>/runtime-facts'
```

On the agent host:

```bash
systemctl status houfeng-agent
journalctl -u houfeng-agent -n 100 --no-pager
```

## Step 4: Create a Target

`127.0.0.1:8080` is evaluated on the executing agent host. Keep it only when that host runs the checked service; otherwise replace host/port with an endpoint reachable from that agent and keep the service lifecycle within the smoke's authorized scope.

```bash
curl -fsS -b "$COOKIE_JAR" -X POST http://127.0.0.1:8080/api/targets \
  -H 'Content-Type: application/json' \
  -d '{
    "name": "smoke-target-localhost",
    "target_type": "service",
    "host": "127.0.0.1",
    "base_port": 8080,
    "run_status": "启用",
    "group": "smoke",
    "labels": ["smoke", "fresh-install"],
    "execution_monitoring_instance_labels": ["smoke"],
    "note": "fresh-install smoke target"
  }'
```

Record the returned `target_id`.

## Step 5: Add a ProbeItem

```bash
curl -fsS -b "$COOKIE_JAR" -X POST 'http://127.0.0.1:8080/api/targets/<target_id>/probe-items' \
  -H 'Content-Type: application/json' \
  -d '{
    "probe_kind": "http",
    "enabled": true,
    "frequency_tier": "5s",
    "timeout_seconds": 3,
    "config": {
      "scheme": "http",
      "path": "/api/healthz",
      "method": "GET",
      "expected_status_range": [200, 299]
    }
  }'
```

Expected: the target detail page and runtime facts show probe observations on the next due sync. Supported frequency tiers are `5s`, `1m`, `5m`, `15m`, and `6h`.

Check:

```bash
curl -fsS -b "$COOKIE_JAR" 'http://127.0.0.1:8080/api/targets/<target_id>/runtime-facts'
```

## Step 6: Trigger an incident

One safe local method is to change the ProbeItem to a failing path or stop the service it checks, then wait for the incident sweep interval.

Check active incidents and events:

```bash
curl -fsS -b "$COOKIE_JAR" 'http://127.0.0.1:8080/api/incidents?object_type=target&object_id=<target_id>&limit=10'
curl -fsS -b "$COOKIE_JAR" 'http://127.0.0.1:8080/api/events?object_type=target&object_id=<target_id>&event_type=incident_started&limit=10'
```

Expected:

- an active target incident appears after repeated failing observations;
- the event response is an object with an `items` array, and `items[]` contains an `incident_started` event;
- notification delivery is attempted only if notification settings are configured and policy allows it.

## Step 7: Recover the incident

Restore the ProbeItem or checked service, wait for successful observations and the incident sweep interval, then check:

```bash
curl -fsS -b "$COOKIE_JAR" 'http://127.0.0.1:8080/api/incidents?object_type=target&object_id=<target_id>&limit=10'
curl -fsS -b "$COOKIE_JAR" 'http://127.0.0.1:8080/api/events?object_type=target&object_id=<target_id>&event_type=incident_recovered&limit=10'
```

Expected:

- active incident clears or moves out of the active list;
- the event response is an object with an `items` array, and `items[]` contains an `incident_recovered` event;
- recovery notification follows current settings.

## Step 8: Verify notification-backed events

Notification-backed event records are visible through the event surface whenever an incident transition created a `notification_records` row. This includes sent, failed, and policy-suppressed notification records; `notification_only=true` does not mean “Telegram/Feishu send succeeded”.

```bash
curl -fsS -b "$COOKIE_JAR" 'http://127.0.0.1:8080/api/events?object_type=target&object_id=<target_id>&notification_only=true&limit=10'
```

Expected:

- if the incident transition emitted a notification decision, the response is an object with an `items` array containing notification-backed event rows even when delivery was suppressed or failed;
- if `items` is empty, verify whether the transition produced no notification decision for the current policy/state before treating the result as expected.

## Step 9: UI verification checkpoints

Open `http://127.0.0.1:8080/` and check the current UI surfaces that are relevant to the smoke:

- Dashboard shows the current workbench and abnormal/asset decision summaries without pretending the smoke proves production health.
- VPS detail shows the smoke VPS identity, billing/observability evidence, and the scoped MonitoringInstance relationship.
- Monitoring page shows the smoke monitoring instance as observation evidence and visible onboarding/binding status.
- MonitoringInstance onboarding page shows generated-command metadata, token expiry, and bound/conflict state truthfully.
- MonitoringInstance detail shows latest host sample and runtime evidence once the agent has synced.
- Targets page shows the smoke target.
- Target detail shows ProbeItem, latest probe observation, incident context, and recent trend evidence.
- Events page filters by object, time, severity/type, notification-only, recovery-only, maintenance-only, and explicit backfilled-event opt-in.
- Settings page shows effective defaults and notification/retention behavior truthfully.

For broader frontend checks, use the local preview and browser-sanity workflow in `docs/development/ui-preview-and-browser-sanity.md` rather than removed historical screenshot flows.

### Troubleshooting: `minisign is required to verify release checksums`

If the installer exits with `houfeng-agent install: minisign is required to verify release checksums`, first inspect the command you copied. A command generated by the stale `v0.55.0` center looks like this in the installer argument list:

```sh
sudo sh "$tmp_installer" --server-url 'https://center.example.com' --enrollment-token-stdin --version 'v0.55.0' --release-repo 'xiangnan0811/houfeng'
```

That command is missing `--install-missing-deps`, and the `v0.55.0` script served from `/api/agent/install.sh` does not know how to bootstrap `minisign`. Debian 11 bullseye can also return `E: Unable to locate package minisign`, so `apt install minisign` is not a reliable smoke-run fix.

Use this recovery path:

1. Discard the old generated command. Do not paste the old enrollment token into a hand-edited command.
2. Use the matching Center/Agent candidate from this fresh-install run. The historical `v0.55.1` installer fix is not a supported mixed-version upgrade or permission to convert the old environment.
3. Verify the center now serves a fixed installer:

   ```bash
   curl -fsSL https://center.example.com/api/agent/install.sh | grep -- '--install-missing-deps'
   ```

4. Regenerate the MonitoringInstance install/upgrade command from the fixed center.
5. Confirm the regenerated command contains `--install-missing-deps` and a non-stale `--version`.
6. Run the regenerated command on the target host.

Do not work around this by disabling signed checksum verification, editing `sha256sums.txt`, using unsigned binaries, or adding `--install-missing-deps` to a command that still downloads the old `v0.55.0` installer. The fixed installer keeps signed manifest verification enabled and only bootstraps the missing verifier after checking the pinned upstream tarball SHA256.

## Troubleshooting fallback: manual enrollment token

Use this only when debugging the installer or doing API-level local verification. It does not verify release artifact download or checksum behavior.

Issue a raw enrollment token:

```bash
curl -fsS -b "$COOKIE_JAR" -X POST 'http://127.0.0.1:8080/api/monitoring-instances/<monitoring_instance_id>/enrollment-token'
```

The response key is `token`. Store it in a private token file:

```bash
printf '%s' '<enrollment_token>' > "$HOUFENG_SMOKE_DIR/agent-token"
chmod 0600 "$HOUFENG_SMOKE_DIR/agent-token"
```

Run a locally built agent:

```bash
export HOUFENG_AGENT_SERVER_URL=http://127.0.0.1:8080
export HOUFENG_AGENT_TOKEN_FILE="$HOUFENG_SMOKE_DIR/agent-token"
export HOUFENG_AGENT_BUFFER_FILE="$HOUFENG_SMOKE_DIR/sync-buffer.json"
export HOUFENG_AGENT_BUFFER_MAX_BYTES=67108864
make build-agent
./bin/houfeng-agent > /tmp/houfeng-agent.log 2>&1 &
AGENT_PID=$!
```

After stopping this smoke's center and any local agent, remove its private cookie/token/buffer directory with `rm -rf -- "$HOUFENG_SMOKE_DIR"`. Do not delete another installation's state.

After successful enrollment, the agent replaces the enrollment token file with session-scoped credentials for that MonitoringInstance. Explicit reenrollment creates a new session; previous credentials remain evidence-only and cannot regain collection or command permissions. Do not reuse a consumed token for another host or VPS.

## Historical evidence snapshot

Earlier live PostgreSQL smoke evidence remains useful as history, but it should not be read as a current installer run:

- 2026-04-29: first full live path evidence with manual token enrollment; Telegram was intentionally disabled.
- 2026-05-02: auth-protected smoke path passed for node/target/probe/incident/event surfaces; local macOS host-sample collection was partial at the time.
- 2026-05-03 follow-up: Darwin hostsample collector was added and a short rerun produced a host sample.

For new evidence, record date, center version, database scope, onboarding path (`install-command` or manual fallback), data source, notification configuration, and any limitations. Do not record full enrollment tokens, sync tokens, passwords, cookies, webhook URLs, or real provider/customer secrets.
