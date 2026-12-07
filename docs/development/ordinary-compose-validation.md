# Ordinary Compose management verification

`scripts/test-compose-management.sh --outer` runs the protected ordinary Compose producer and database integration fixtures against the current checkout. It uses the ownership-checked record-platform PostgreSQL runner to create four isolated host-network databases, then builds the current center, content processor, admin, and deploy test executables with the current Go toolchain and `CGO_ENABLED=0`.

Run on a Linux host with a rootful Docker daemon, Go, `jq`, and the other standard shell utilities used by the record-platform runner. The caller must first have an immutable, locally available Linux image for the host architecture and supply its exact image ID:

```bash
HOUFENG_COMPOSE_TEST_BASE_IMAGE_ID=sha256:1f2403136cb0aef651921f255f5155701f36083e64764b3134c573438e13b46a \
  scripts/test-compose-management.sh --outer
```

The shown ID is the supplied local fixture base; the runner checks that the image exists locally and that its ID, OS, and architecture match. It does not pull an image. The checkout must have a real `tmp/agent` directory. Four loopback ports selected by the outer runner must be available, as must `127.0.0.2:5432` for the role-fence fixture. A separate root container runs the actual `deploy-prepare-storage --scope compose` command against a private maintenance volume, creating the root marker and ordinary guard. The test container mounts that same volume read-only, runs as UID 10002/GID 10001 with all capabilities dropped, and uses a read-only image, private writable tmpfs directories, and host networking. Neither container receives a Docker socket. The fixed `/usr/local/bin` paths contain the newly built executables; they are fixture executables and are not a production image deployment.

The selected tests are `TestPostgresIntegrationComposeInitialize`, `TestPostgresIntegrationComposeBirthLaunchPublication`, `TestPostgresIntegrationComposeLocalNamespace`, `TestPostgresIntegrationSourceMaintenanceInterlock`, and `TestPostgresIntegrationRecordLedgerApplicationRoleFence`. The runner converts the test binary's verbose stream with `go tool test2json` and requires RUN and PASS evidence for each selected test and every observed descendant; skips, failures, missing parents, and execution or evidence-conversion errors fail the run. It reports test names rather than printing PostgreSQL URLs or credentials. Temporary resources have per-run ownership labels and are removed only after ownership checks.

`--internal` is the outer runner's child entry point, not a substitute for it. It requires the outer runner's ownership and run identifiers, four matching running PostgreSQL containers, and their distinct loopback endpoints. The historical source fixture uses its explicitly isolated launch seam and covers its existing source interlock, not a new source deployment scenario. The protected ordinary fixture verifies the real current executables, launch publication, membership projection, and heartbeat; it does not establish the separate two-image cold-upgrade acceptance.

### Cold upgrades and proxy cutover

Use `scripts/test-ordinary-cold-upgrade.sh` from the checkout root on a disposable
Linux amd64 host with rootful Docker and no user namespaces. It starts an owned
nested daemon. Supply `HOUFENG_ORDINARY_COLD_CLAMDB` with the path to real local
`main.cvd`, `daily.cvd`, and `bytecode.cvd` files, and pre-load `docker:29-dind`,
`postgres:16.12`, and `clamav/clamav:1.4.3`.

For the historical chain, pre-load `linnea7171/houfeng:v1.28.0` (C81) and
`linnea7171/houfeng:v1.31.0` (C82). Use a checkout containing those release
commits and v1.27.5. The runner takes each released Compose recipe from its
fixed commit and archives the v1.27.5 source from
`ddd8892517c508f0b2efd1f5cd8eb11fdfb53319`. If you supply a local archive via
`HOUFENG_ORDINARY_COLD_RELEASE_SOURCE`, use a plain Git tar archive of that
commit with SHA-256 `ab4ec6eb2256cb2dd893c4b29424dcf866f818e8007b29c845705eb6fc61c7a7`.
The C81→C82 assertions belong to these versioned images. The current-checkout
candidate is exercised against a C82 READY predecessor and separately as a
replacement with the same migration and privilege contract. Exact replay uses
the same request for each completed operation.

To run the released predecessor, the three consecutive READY transitions, the
database-network fence, and the custom host-port cutover and cutback:

```bash
HOUFENG_ORDINARY_COLD_CLAMDB=/path/to/clamdb \
HOUFENG_ORDINARY_COLD_SUCCESSOR_ONLY=1 \
  bash scripts/test-ordinary-cold-upgrade.sh
```

Omit `HOUFENG_ORDINARY_COLD_SUCCESSOR_ONLY` to include the other cold-upgrade
cases. The runner requires each selected case to pass and retains private
evidence under `tmp/agent/`. The proxy rehearsal uses isolated HTTPS forwarding
to exercise both routes and authenticated readback. Use the deployment guide
to verify the actual NPM instance during a live migration.

Earlier cold-upgrade acceptance used an owned nested Docker host and ran the
historical C81→C82 path. The v1.33.2 production run separately verified a managed
same-migration C83 successor and exact request replay on the same boot. Neither
run establishes acceptance for a different candidate or consecutive real
systemd boots. Arm64 cold-path evidence is cross-build only, and lost-commit and
pre-lock backend cases have component coverage only. G2 remains NOT_READY and
permanent-deletion HTTP remains CLOSED.
