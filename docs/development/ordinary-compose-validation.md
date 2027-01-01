# Ordinary Compose management verification

`scripts/test-compose-management.sh --outer` runs the protected ordinary Compose and isolated source V1 launch fixtures against the current checkout. It uses the ownership-checked record-platform PostgreSQL runner to create four isolated host-network databases, then builds the current Center, content processor, admin, and deploy test executables with the current Go toolchain and `CGO_ENABLED=0`.

Run on a Linux host with a rootful Docker daemon, Go, `jq`, and the other standard shell utilities used by the record-platform runner. The caller must first have an immutable, locally available Linux image for the host architecture and supply its exact image ID:

```bash
HOUFENG_COMPOSE_TEST_BASE_IMAGE_ID=sha256:1f2403136cb0aef651921f255f5155701f36083e64764b3134c573438e13b46a \
  scripts/test-compose-management.sh --outer
```

The runner checks the exact local fixture image ID, OS, and architecture without pulling an image. The checkout needs a real `.tmp/agent` directory. Four loopback ports selected by the outer runner must be available, as must `127.0.0.2:5432` for the role-fence fixture. A root container runs the actual `deploy-prepare-storage --scope compose` command against a private maintenance volume to prepare the ordinary guard and private source directory. The test container mounts the maintenance root read-only and the same `source/` child at a separate writable path for the host view. It runs as UID 10002/GID 10001 with all capabilities dropped and uses a read-only image, private writable tmpfs directories, and host networking. Both containers run without a Docker socket. The fixed `/usr/local/bin` paths contain the current fixture executables.

The selected tests are `TestPostgresIntegrationComposeInitialize`, `TestPostgresIntegrationComposeBirthLaunchPublication`, `TestPostgresIntegrationComposeLocalNamespace`, `TestPostgresIntegrationComposeSourceV1LaunchHandoff`, and `TestPostgresIntegrationRecordLedgerApplicationRoleFence`. The runner converts the test binary's verbose stream with `go tool test2json` and requires RUN and PASS evidence for each selected test and every observed descendant. Skips, failures, missing parents, and execution or evidence-conversion errors fail the run. It reports test names without printing PostgreSQL URLs or credentials. Temporary resources have per-run ownership labels and are removed only after ownership checks.

`--internal` requires the outer runner's ownership and run identifiers, four matching running PostgreSQL containers, and their distinct loopback endpoints. The source V1 handoff fixture starts with quiescent, independent APP and W2 databases. It verifies real enrollment, replacement and readback of the protected launch files for the current executables, and the resulting APP admission and V1 heartbeat. The plain PostgreSQL `TestPostgresIntegrationSourceMaintenanceInterlock` covers source interlock behavior with its isolated launch seam. Actual Compose writer fencing and network handoff require separate deployment evidence. The ordinary fixture covers protected launch, membership projection, and heartbeat. Two-image cold-upgrade acceptance uses the separate runner below.

The source fixture verifies that both mount views load the same protected configuration and guard identity, and that an exclusive lock through the host view blocks a shared lock through the container view.

### Ordinary HTTP and deletion smoke

`scripts/test-ordinary-compose-recovery.sh` uses the `go.mod` toolchain for both the fixture and candidate image. Its private evidence includes `host-go-version.txt` and `go-version.txt`. Recovery must distinguish a corrupt orphan payload from an inconsistent survivor notification audit. Both must stop before publication. The store tests also read fixed gzip streams from Go 1.26.2 and 1.27.5, independently of the toolchain used for the Compose run.

Run from the checkout root on Linux amd64 with the Go version in `go.mod`,
Python 3.9 or later, OpenSSL, rootful Docker, Btrfs under `.tmp/agent`, and free loopback
ports 5432 and 16002. Use the same pinned ClamAV database as the ordinary
recovery fixture. The local images are `postgres:16.12`, `clamav/clamav:1.4.7`
and `linnea7171/houfeng:v1.19.0`. The last image supplies the container
filesystem. The runner builds all four executables from the checkout and
mounts them read-only. The `g2-http-smoke` mode of the PostgreSQL runner
starts all four databases by the same pinned image ID used for SQL readback.
The outer runner also owns cleanup of registered smoke containers on cancellation.

```bash
HOUFENG_ORDINARY_COLD_CLAMDB=/path/to/clamdb \
  bash scripts/g2/http_smoke/run.sh
```

The runner uses disposable PostgreSQL databases and prints the private run
directory under `.tmp/agent`. Keep the results private. The smoke interrupts
Center during an upload, checks the partial file across restart, then uses a
restricted driver to run deletion and replay. Both public deletion routes
must still return `503 deletion_safety_unavailable`. The [ordinary acceptance
contract](../spec/contracts/records/integration-recovery.md) separately
requires interrupting the packaged Compose deletion worker during a task.

### Ordinary browser cleanup and Comparison

For the combined run use the same offline inputs and free ports as the HTTP
smoke, the Node version in `.node-version`, the locked dependencies under `web/`
and the Chromium build for the installed Playwright version.

```bash
HOUFENG_ORDINARY_COLD_CLAMDB=/path/to/clamdb \
  bash scripts/g2/http_smoke/run.sh --browser
```

The browser uses the production Web build from this checkout and the isolated
Center over loopback HTTPS. The runner supplies temporary Comparison signing
material and disposable login data. Keep the run directory private. The plain
HTTP smoke does not require Chromium or establish browser cleanup.

The runner checks the loaded application scripts against the measured build.
It compares APP receipts with the original browser registrations and IndexedDB
state after a lost acknowledgement, an aborted transaction and reconnection.
It also distinguishes session expiry from explicit logout, checks startup
expiry of old drafts and verifies that reconciliation cannot enumerate records
outside the user's access. The Comparison case keeps a saved result with its own evidence
and copy lineage after the original record is purged. To exercise damaged
Comparison evidence separately in a disposable signed C88 database, run

```bash
HOUFENG_RECORD_PLATFORM_POSTGRES_IMAGE=postgres:16.12 \
  bash scripts/test-record-platform-integration.sh pg16-catalog -- \
  go test -count=1 -v ./internal/center/store -run '^TestPostgresIntegrationC88ComparisonDamage$'
```

These checks cannot establish erasure of offline devices or downloaded copies.
These unqualified fixtures keep the public permanent deletion routes closed.

### Ordinary installation, managed upgrades and recovery

Use the Linux amd64, rootful Docker and offline ClamAV setup above with
`docker:29-dind`, `postgres:16.12`, `clamav/clamav:1.4.3` and `clamav/clamav:1.4.7`. Keep the published
amd64 images for v1.36.0, v1.37.2, v1.38.0 and v1.40.0 available locally by
image ID. Run from the checkout root with Btrfs under `.tmp/agent`.

```bash
HOUFENG_ORDINARY_COLD_CLAMDB=/path/to/clamdb \
  HOUFENG_WORKER_COMPOSE_E2E=lifecycle bash scripts/test-ordinary-compose-recovery.sh
```

For the separate automatic backup and disaster recovery check, use the same
fixture inputs with `HOUFENG_WORKER_COMPOSE_E2E=backup`. The authenticated
Center requests a real host-side capture, downloads the encrypted archive and
checks its checksum. After independent verification the fixture removes the
source stack and its three images from the private nested daemon. The temporary
wizard provisions the images and verifies a clean target. Check startup, attachment readback and
an existing Agent advancing beyond the old replay window without duplicate facts.

The isolated runner uses one candidate image and test binary. It exercises
fresh installation and same-image recovery for both `network` and `host`
proxies, including a managed deployment. The host-mode cold upgrades start
from ordinary C84, C85 and C87. The C88 case enrolls the released v1.40.0
build first, then upgrades the managed installation to the candidate without
repeating enrollment. Keep each case's logs and restore reports private.

The clean restore cases require an authenticated archive containing a
contradictory notification audit to fail before target publication. They also
check that incomplete legacy evidence remains intact and corrupt payloads block
publication. Run the two database cuts and rollback checks separately with

```bash
HOUFENG_RECORD_PLATFORM_POSTGRES_IMAGE=postgres:16.12 \
  bash scripts/test-record-platform-integration.sh pg16-catalog -- \
  go test -count=1 -v ./internal/center/store -run '^TestPostgresIntegration(C88ProductionCapabilities|RecordTrashPolicyIssuer)$'
```

For C92 acceptance, also cover direct cold upgrades from exact C89, PDF jobs
that were previewed, published or revoked, and pending PDF file or dispatched
write obligations. Verify manual and policy issuance reject unresolved legacy
file identity before fencing, and that prepare applies the same check. Exercise
safe continuation and worker takeover of already-issued work, terminal replay,
and a subsequent backup. Check rule and activation preservation on upgrade and
automatic cleanup disabled after same-image restore. These are required cases,
not a claim that this runner or candidate has passed them. C89 archives do not
restore across images into C92; the existing C83→C84 exception is unchanged.

The separate PDF continuity fixture uses an immutable locally available Linux
amd64 C89 image ID and the same offline inputs:

```bash
HOUFENG_ORDINARY_COLD_CLAMDB=/path/to/clamdb \
  HOUFENG_ORDINARY_C89_IMAGE='sha256:<local-c89-image-id>' \
  HOUFENG_WORKER_COMPOSE_E2E=pdf-continuity bash scripts/test-ordinary-compose-recovery.sh
```

It selects the isolated C89 pending-PDF to managed C92 upgrade and same-image
restore case. Preserve its private evidence; invoking it is not a passing result.
After restore, prior-incarnation artifacts remain ineligible for V2 purge even
when restore provenance can support ordinary GC.

The managed startup checks run within one Linux boot. A cold upgrade preserves
the physical database and attachment namespace. An empty-target restore must
admit the new physical identity, reject the old one and accept the original
Agent session's queued data exactly once. The separate `HOUFENG_WORKER_COMPOSE_E2E=1`
run covers interruption and takeover of work by the packaged deletion worker.

Set `HOUFENG_WORKER_COMPOSE_E2E=joint` in the lifecycle command to run the
packaged worker cases as well. The runner reuses the exact candidate image and
test executable on a separate isolated Docker host with the worker log driver.
Check the per-case runtime files, test logs and final `acceptance.txt` together.
The packaged local cases exercise real V2 confirmation and worker completion.
The unqualified four-program smoke still checks refusal. Automatic cleanup
requires explicit opt-in and stays off on an empty-target archive restore.

Use `HOUFENG_WORKER_COMPOSE_E2E=browser` with the same offline inputs and the
local Web toolchain to test the qualified packaged application in Chromium.
Keep all fixture data private. This check exercises destructive actions only
inside the disposable deployment.

### Cold upgrades and proxy cutover

Use `scripts/test-ordinary-cold-upgrade.sh` from the checkout root on a disposable
Linux amd64 host with rootful Docker and no user namespaces. It starts an owned
nested daemon. Supply `HOUFENG_ORDINARY_COLD_CLAMDB` with the path to real local
`main.cvd`, `daily.cvd`, and `bytecode.cvd` files, and pre-load `docker:29-dind`,
`postgres:16.12`, `clamav/clamav:1.4.3`, and `clamav/clamav:1.4.7`.

To validate C91 to C92 independently, select an immutable local C91 image
(for example the Linux amd64 image of v1.48.1) and build the target from the
checkout. This route uses the isolated daemon and real signature inputs above.
It does not require the C84 historical images.

```bash
HOUFENG_ORDINARY_COLD_CLAMDB=/path/to/clamdb \
HOUFENG_ORDINARY_C91_IMAGE="$(docker image inspect --format '{{.Id}}' linnea7171/houfeng:v1.48.1)" \
  bash scripts/test-ordinary-cold-upgrade.sh --c91-only
```

Require an explicit pass for the C91 case. Check that automatic replacement
requests a cold copy before publishing an intent, the migration appends one
source and one manifest, the signed membership and old samples survive, and
replaying the same request preserves the result. Replay the old Agent batch,
then send the four new readings through the sync API and check their stored
values after a second replay. Use the same-image recovery fixture to verify restored
readings and use the S3 fixture for the object-storage upgrade path.

For the historical chain, use locally available `linnea7171/houfeng:v1.28.0`
(C81), `linnea7171/houfeng:v1.31.0` (C82), and the published v1.33.3 Linux
amd64 image (C83). The C83 image may be untagged or loaded from an existing
cache: the runner uses its exact image ID
`sha256:339bdede3bef993460bbd8a0f93b09decad1d0f3adfc035a59d36fa49db3c649`,
the config digest of published amd64 manifest
`sha256:c9b5af028e3ce33debb471fc39b18939fec38a86121a485c465639551c3e0251`
in release index `sha256:c6b2139a20a5959ee4a61b20076f912dd674be24de3141eb13f8ad5add635330`.
It verifies the ID, platform, release version and source revision before copying
the image into the nested daemon; no image pull is performed for it.

Use a checkout containing those release commits and v1.27.5. The runner takes
each released Compose recipe from its fixed commit and archives the v1.27.5
source from `ddd8892517c508f0b2efd1f5cd8eb11fdfb53319`. If you supply a local
archive via `HOUFENG_ORDINARY_COLD_RELEASE_SOURCE`, use a plain Git tar archive
of that commit with SHA-256 `ab4ec6eb2256cb2dd893c4b29424dcf866f818e8007b29c845705eb6fc61c7a7`.
The C81→C82 and C82→C83 assertions use the versioned released images. The
first C84 image follows the exact C83 READY predecessor and then
a different C84 image replaces it with the same migration and privilege
contract. Exact replay uses the same request for each completed operation.
The runner selects v1.35.0 and v1.36.0 for the two C84 targets, using the
Compose files packaged in each image. To include the historical C90 to C91
upgrade, supply `HOUFENG_ORDINARY_C90_IMAGE`. Its default C91 target is
v1.48.1. For these defaults the runner uses cached Linux amd64 images by ID
or pulls the pinned release digests before building. Offline runs need the
same images cached locally.

To run the released predecessor, the consecutive READY transitions, the
database-network fence, and the custom host-port cutover and cutback:

```bash
HOUFENG_ORDINARY_COLD_CLAMDB=/path/to/clamdb \
  bash scripts/test-ordinary-cold-upgrade.sh --successor-only
```

Omit `--successor-only` to include the other cold-upgrade cases. The existing
`HOUFENG_ORDINARY_COLD_SUCCESSOR_ONLY=1` selection also remains available.
The runner requires each selected case to pass and retains private
evidence under `.tmp/agent/`. The proxy rehearsal uses isolated HTTPS forwarding
to exercise both routes and authenticated readback. Use the deployment guide
to verify the actual NPM instance during a live migration.

Earlier cold-upgrade acceptance used an owned nested Docker host and ran the
historical C81→C82 path. The v1.33.2 production run separately verified a managed
same-migration C83 successor and exact request replay on the same boot. Neither
run establishes acceptance for a different candidate or consecutive real
systemd boots. Arm64 cold-path evidence is cross-build only, and lost-commit and
pre-lock backend cases have component coverage only. Overall G2 remains NOT_READY.
