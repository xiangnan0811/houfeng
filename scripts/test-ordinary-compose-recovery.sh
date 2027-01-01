#!/usr/bin/env bash
set -euo pipefail

# Explicit, isolated fixture only: the nested daemon has no host networking.
# Current same-build: HOUFENG_WORKER_COMPOSE_E2E=0 HOUFENG_ORDINARY_COLD_CLAMDB=/path/to/clamdb scripts/test-ordinary-compose-recovery.sh
# C83-to-C84 mixed matrix, from ../w07-local-compose-c84-verification:
# for mode in network host; do HOUFENG_ORDINARY_COLD_CLAMDB=/path/to/clamdb HOUFENG_ORDINARY_COMPOSE_RECOVERY_MIXED=1 HOUFENG_ORDINARY_COMPOSE_RECOVERY_PROXY="$mode" scripts/test-ordinary-compose-recovery.sh || exit 1; done
# Worker and clean same-image network recovery acceptance: HOUFENG_WORKER_COMPOSE_E2E=1 HOUFENG_ORDINARY_COLD_CLAMDB=/path/to/clamdb scripts/test-ordinary-compose-recovery.sh
# Managed v1.35.0-to-worker transition: set HOUFENG_WORKER_COMPOSE_E2E=managed.
# Signed v1.36.0 C84 to current ordinary target with same-boot successor: set HOUFENG_WORKER_COMPOSE_E2E=managed-c85.
# Signed v1.37.2 C85 to C87 with same-boot successor: set HOUFENG_WORKER_COMPOSE_E2E=managed-c87.
# Direct v1.37.2 S3 (C84) to the current worker-capable target with isolated MinIO: set HOUFENG_WORKER_COMPOSE_E2E=s3-c87.
# Ordinary current lifecycle matrix, one candidate and test binary: set HOUFENG_WORKER_COMPOSE_E2E=lifecycle.
# Add packaged worker interruption on the very same build with HOUFENG_WORKER_COMPOSE_E2E=joint.
# Packaged Chromium against the isolated ordinary fixture: HOUFENG_WORKER_COMPOSE_E2E=browser.
# C89 pending PDF to current managed upgrade and restore: HOUFENG_WORKER_COMPOSE_E2E=pdf-continuity HOUFENG_ORDINARY_C89_IMAGE=sha256:<local-image-id>.
if [ "$#" -eq 0 ]; then
  deadline=180m
  case ${HOUFENG_WORKER_COMPOSE_E2E:-0} in lifecycle|joint) deadline=960m ;; esac
  exec timeout --signal=TERM --kill-after=120s "$deadline" bash "$0" --deadline-child
fi
if [ "$#" -ne 1 ] || [ "$1" != --deadline-child ]; then
  printf 'usage: %s\n' "$0" >&2
  exit 2
fi
root=$(cd -- "$(dirname -- "$0")/.." && pwd -P)
scratch="$root/.tmp/agent"
[ ! -L "$root/.tmp" ] && [ ! -L "$scratch" ] || { printf 'recovery: checkout scratch must not be a symlink\n' >&2; exit 1; }
mkdir -p -m 0700 "$scratch"
[ -d "$scratch" ] && [ "$(realpath "$scratch")" = "$scratch" ] || { printf 'recovery: expected canonical checkout .tmp/agent\n' >&2; exit 1; }
for tool in docker git go jq mktemp realpath sha256sum stat timeout; do
  command -v "$tool" >/dev/null || { printf 'recovery: missing %s\n' "$tool" >&2; exit 1; }
done
[ "$(go env GOHOSTOS)" = linux ] && [ "$(docker info --format '{{.OSType}}')" = linux ] || { printf 'recovery: Linux Docker and Go required\n' >&2; exit 1; }
docker info --format '{{json .SecurityOptions}}' | jq -e 'type == "array" and all(.[]; (contains("rootless") or contains("userns")) | not)' >/dev/null || { printf 'recovery: rootful Docker without user namespaces required\n' >&2; exit 1; }
clamdb=${HOUFENG_ORDINARY_COLD_CLAMDB-}
[ -n "$clamdb" ] && [ -d "$clamdb" ] && [ ! -L "$clamdb" ] || { printf 'recovery: HOUFENG_ORDINARY_COLD_CLAMDB must name the fixture database\n' >&2; exit 1; }
for signature in main.cvd daily.cvd bytecode.cvd; do
  [ -f "$clamdb/$signature" ] && [ ! -L "$clamdb/$signature" ] || { printf 'recovery: missing %s\n' "$signature" >&2; exit 1; }
done
printf '%s  %s\n' \
  0b2182d229f46981ec8f535382222f7c9dfdd656b250ad47988b910a8d302365 "$clamdb/main.cvd" \
  7a91bb7c2a34c3642385a75b7f1b0319efebfea8dcb88682ea620138c4ead2c9 "$clamdb/daily.cvd" \
  6d4aa01f219e988060fc419f495d07f27e0cdf1a2cccc065971da922c76f7ffb "$clamdb/bytecode.cvd" | sha256sum --check --status || { printf 'recovery: unexpected ClamAV fixture signatures\n' >&2; exit 1; }
for image in docker:29-dind postgres:16.12 clamav/clamav:1.4.3 clamav/clamav:1.4.7; do
  docker image inspect "$image" >/dev/null 2>&1 || { printf 'recovery: local image missing: %s\n' "$image" >&2; exit 1; }
done
[ "$(docker image inspect --format '{{.Id}}' docker:29-dind)" = sha256:9a5d43f7d02971b15763b4b88d0e44cfaa858ec8a04b2fd84057b03c6f0e0f96 ] || { printf 'recovery: unexpected dind image\n' >&2; exit 1; }
[ "$(docker image inspect --format '{{.Id}}' postgres:16.12)" = sha256:23d19d971a56051f2509bb6e20efb9a96e225a336ce8174ad78c3e5d050a3610 ] || { printf 'recovery: unexpected PostgreSQL image\n' >&2; exit 1; }
[ "$(docker image inspect --format '{{.Id}}' clamav/clamav:1.4.3)" = sha256:d70ad4caeba524025a5c53c23cc8a9eb0c0d75b2c332d9be58d1e634cb0b2669 ] || { printf 'recovery: unexpected ClamAV image\n' >&2; exit 1; }
[ "$(docker image inspect --format '{{.Id}}' clamav/clamav:1.4.7)" = sha256:ae51453d3ef151976c1c51ef961bcafd159093645fc4ad442b008a819b533efa ] || { printf 'recovery: unexpected ClamAV image\n' >&2; exit 1; }
mixed=${HOUFENG_ORDINARY_COMPOSE_RECOVERY_MIXED:-0}
proxy=${HOUFENG_ORDINARY_COMPOSE_RECOVERY_PROXY:-network}
[[ "$mixed" = 0 || "$mixed" = 1 ]] && [[ "$proxy" = network || "$proxy" = host ]] || { printf 'recovery: invalid fixture mode\n' >&2; exit 1; }
worker_e2e=${HOUFENG_WORKER_COMPOSE_E2E:-0}
lifecycle_cases=(network-clean network-managed host-clean host-managed from-c84 from-c85 from-c87 from-c88)
case "$worker_e2e" in
  joint) worker_e2e=lifecycle; lifecycle_cases+=(worker) ;;
  0|1|managed|managed-c85|managed-c87|s3-c87|lifecycle|browser|pdf-continuity|backup) ;;
  *) printf 'recovery: invalid worker fixture mode\n' >&2; exit 1 ;;
esac
if [ "$worker_e2e" = browser ]; then
  command -v python3 >/dev/null && command -v node >/dev/null || { printf 'recovery: browser fixture requires python3 and node\n' >&2; exit 1; }
  [ "$(node -p 'process.versions.node.split(".")[0]')" = 22 ] || { printf 'recovery: browser fixture requires Node 22\n' >&2; exit 1; }
  (cd "$root" && node -e 'const p=require("./web/node_modules/playwright/package.json"); if(p.version!=="1.61.1") process.exit(1)') || { printf 'recovery: browser fixture requires installed Playwright 1.61.1\n' >&2; exit 1; }
fi
packaged=0
if [[ "$worker_e2e" = managed-c87 || "$worker_e2e" = s3-c87 || "$worker_e2e" = pdf-continuity ]]; then packaged=1; fi
[ "$mixed" = 0 ] || { printf 'recovery: C83-to-C84 mixed recovery requires the matching C84 verification checkout; do not use the current candidate\n' >&2; exit 1; }
release=sha256:d0f39d2c871dce96c4ac01909173fcfa3d7e9079015887ce03cdacaa5ff66e3a
release_commit=3dda1abce4003b17d5525c362fede9601191f2d1
c85=sha256:b045625bb3ad5e6819877105e5390f27120f56284b07d2f9a8eef1c95bb7a235
c87=sha256:2717b6d0982817ba34c412804a223f440ca8cf32e958f857c90c3d1d93ef9a45
c88=sha256:61cd748cb047317b158209371d15019a84d2f24b14c8b8dc94f957a7af53bc61
if [ "$worker_e2e" = managed ]; then
  release=sha256:3127eb024bd6ae37c90e55dbbb8794dad6af37cbbb8c4550195fe439e5e8756d
  release_commit=0d399686b687a44684969fe9724e0116f658aa0c
elif [ "$worker_e2e" = pdf-continuity ]; then
  release=${HOUFENG_ORDINARY_C89_IMAGE-}
  [[ "$release" =~ ^sha256:[0-9a-f]{64}$ ]] || { printf 'recovery: HOUFENG_ORDINARY_C89_IMAGE must be an immutable local image ID\n' >&2; exit 1; }
elif [ "$packaged" = 1 ]; then
  release=sha256:b045625bb3ad5e6819877105e5390f27120f56284b07d2f9a8eef1c95bb7a235
fi
[ "$(docker image inspect --format '{{.Id}}' "$release" 2>/dev/null)" = "$release" ] || { printf 'recovery: pinned release image missing\n' >&2; exit 1; }
[ "$(docker image inspect --format '{{.Os}}/{{.Architecture}}' "$release")" = linux/amd64 ] || { printf 'recovery: unexpected release image platform\n' >&2; exit 1; }
if [ "$packaged" = 0 ] && [ "$worker_e2e" != lifecycle ]; then
  git -C "$root" cat-file -e "$release_commit^{commit}" || { printf 'recovery: release Compose assets unavailable\n' >&2; exit 1; }
fi
umask 077
workspace=$(mktemp -d "$scratch/ordinary-recovery.XXXXXXXX")
workspace_identity=$(stat -c '%d:%i:%u' "$workspace")
run=${workspace##*/}
runner=ordinary-recovery
owner=$(id -u)
name="houfeng-$run"
volume="$name-docker"
if [ "$worker_e2e" = lifecycle ]; then volume="$name-docker-network-clean"; fi
tag="houfeng-ordinary-recovery:$run"
successor_tag=
container_id=
asset_container=
asset_image_expected=
volume_created=
cleanup() {
  local status=$? inspection id found_runner found_run found_owner image_tag preserve=0 acceptance=
  trap - EXIT INT TERM
  set +e
  fail_cleanup() { [ "$status" -ne 0 ] || status=1; }
  if [ -n "$asset_container" ]; then
    inspection=$(timeout 8s docker container inspect --format '{{.Id}}|{{.Image}}|{{index .Config.Labels "com.houfeng.records.runner"}}|{{index .Config.Labels "com.houfeng.records.run"}}|{{index .Config.Labels "com.houfeng.records.owner"}}' "$asset_container" 2>/dev/null)
    IFS='|' read -r id asset_image found_runner found_run found_owner <<<"$inspection"
    if [ "$id" = "$asset_container" ] && [ "$asset_image" = "$asset_image_expected" ] && [ "$found_runner" = "$runner" ] && [ "$found_run" = "$run" ] && [ "$found_owner" = "$owner" ]; then
      timeout 10s docker rm "$asset_container" >/dev/null || fail_cleanup
    else
      fail_cleanup; printf 'recovery: refusing unverified asset container cleanup\n' >&2
    fi
  fi
  if [ -n "$container_id" ]; then
    inspection=$(timeout 8s docker container inspect --format '{{.Id}}|{{index .Config.Labels "com.houfeng.records.runner"}}|{{index .Config.Labels "com.houfeng.records.run"}}|{{index .Config.Labels "com.houfeng.records.owner"}}' "$container_id" 2>/dev/null)
    IFS='|' read -r id found_runner found_run found_owner <<<"$inspection"
    if [ "$id" = "$container_id" ] && [ "$found_runner" = "$runner" ] && [ "$found_run" = "$run" ] && [ "$found_owner" = "$owner" ]; then
      if [ -d "$workspace" ] && [ ! -L "$workspace" ] && [ "$(realpath "$workspace")" = "$workspace" ] && [ "$(stat -c '%d:%i:%u' "$workspace")" = "$workspace_identity" ]; then
        if [ "$status" -eq 0 ]; then
          timeout 20s docker exec "$container_id" sh -ec 'find /fixture-restores -mindepth 1 -maxdepth 1 -exec rm -rf -- {} +' || { preserve=1; fail_cleanup; }
        fi
        timeout 20s docker cp "$container_id:/root/fixture-evidence/." "$workspace/" >/dev/null 2>&1 || { preserve=1; fail_cleanup; }
      else
        preserve=1; fail_cleanup
      fi
      if [ "$status" -ne 0 ]; then preserve=1; fi
      if [ "$preserve" -eq 0 ]; then timeout 20s docker rm -f "$container_id" >/dev/null || { preserve=1; fail_cleanup; }; else timeout 20s docker stop --time 5 "$container_id" >/dev/null || true; printf 'recovery: retained owned host %s and volume %s\n' "$container_id" "$volume" >&2; fi
    else
      preserve=1; fail_cleanup; printf 'recovery: refusing unverified container cleanup\n' >&2
    fi
  fi
  if [ -n "$volume_created" ]; then
    inspection=$(timeout 8s docker volume inspect --format '{{.Name}}|{{index .Labels "com.houfeng.records.runner"}}|{{index .Labels "com.houfeng.records.run"}}|{{index .Labels "com.houfeng.records.owner"}}' "$volume" 2>/dev/null)
    IFS='|' read -r id found_runner found_run found_owner <<<"$inspection"
    if [ "$id" = "$volume" ] && [ "$found_runner" = "$runner" ] && [ "$found_run" = "$run" ] && [ "$found_owner" = "$owner" ]; then
      if [ "$preserve" -eq 0 ]; then timeout 10s docker volume rm "$volume" >/dev/null || fail_cleanup; fi
    else fail_cleanup; printf 'recovery: refusing unverified volume cleanup\n' >&2; fi
  fi
  for image_tag in "$successor_tag" "$tag"; do
    [ -n "$image_tag" ] || continue
    inspection=$(timeout 8s docker image inspect --format '{{.Id}}|{{index .Config.Labels "com.houfeng.records.runner"}}|{{index .Config.Labels "com.houfeng.records.run"}}|{{index .Config.Labels "com.houfeng.records.owner"}}' "$image_tag" 2>/dev/null)
    if [ -n "$inspection" ]; then
      IFS='|' read -r id found_runner found_run found_owner <<<"$inspection"
      if [ "$found_runner" = "$runner" ] && [ "$found_run" = "$run" ] && [ "$found_owner" = "$owner" ]; then timeout 10s docker image rm "$image_tag" >/dev/null || fail_cleanup; else fail_cleanup; fi
    elif [ "$status" -eq 0 ] && { [ "$worker_e2e" = 1 ] || [ "$worker_e2e" = lifecycle ]; }; then
      fail_cleanup; printf 'recovery: missing image during cleanup: %s\n' "$image_tag" >&2
    fi
  done
  if [ "$status" -eq 0 ]; then
    case "$worker_e2e" in
      1) acceptance='PASS isolated worker and clean ordinary recovery e2e' ;;
      lifecycle)
        acceptance='PASS ordinary lifecycle matrix'
        if [ "$HOUFENG_WORKER_COMPOSE_E2E" = joint ]; then acceptance='PASS joint ordinary lifecycle and worker matrix'; fi ;;
    esac
    if [ -n "$acceptance" ]; then
      if ! { printf '%s\n' "$acceptance" >"$workspace/.acceptance.tmp" && mv -- "$workspace/.acceptance.tmp" "$workspace/acceptance.txt"; }; then fail_cleanup; fi
      if [ "$status" -eq 0 ]; then printf '%s\n' "$acceptance"; fi
    fi
  fi
  printf 'recovery: private evidence retained at %s\n' "$workspace"
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 124' TERM
cd "$root"
extract_release_assets() {
  local input=$1 destination=$2 asset
  [ "$(docker image inspect --format '{{.Id}}|{{.Os}}/{{.Architecture}}' "$input" 2>/dev/null)" = "$input|linux/amd64" ] || { printf 'recovery: pinned release image missing or wrong platform: %s\n' "$input" >&2; exit 1; }
  asset_image_expected=$input
  asset_container=$(docker create --read-only --network none --label "com.houfeng.records.runner=$runner" --label "com.houfeng.records.run=$run" --label "com.houfeng.records.owner=$owner" --entrypoint /bin/false "$input")
  [[ "$asset_container" =~ ^[0-9a-f]{64}$ ]] || { printf 'recovery: invalid release asset container\n' >&2; exit 1; }
  [ "$(docker container inspect --format '{{.Image}}' "$asset_container")" = "$input" ] || { printf 'recovery: asset container image mismatch\n' >&2; exit 1; }
  for asset in compose.yaml compose.proxy-network.yaml compose.proxy-host.yaml; do
    docker cp "$asset_container:/usr/share/houfeng/compose/$asset" "$destination$asset"
    sha256sum "$destination$asset" >>"$workspace/release-assets.sha256"
  done
  docker rm "$asset_container" >/dev/null
  asset_container=
}
if [ "$packaged" = 1 ]; then
  extract_release_assets "$release" "$workspace/released-"
fi
if [ "$worker_e2e" = lifecycle ]; then
  extract_release_assets "$release" "$workspace/released-"
  for version in c85 c87 c88; do
    mkdir "$workspace/$version-assets"
    extract_release_assets "${!version}" "$workspace/$version-assets/"
  done
fi
# Use the checkout's Go release for the fixture and image. Keep the host
# version in the receipt as well, so an accidental toolchain drift is visible.
fixture_go=$(awk '$1=="go" {print $2; exit}' go.mod)
[[ "$fixture_go" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || exit 1
go version >"$workspace/host-go-version.txt"
export GOTOOLCHAIN="go$fixture_go"
go version >"$workspace/go-version.txt"
printf 'RUN candidate image build\n'
docker build --pull=false --network=host --label "com.houfeng.records.runner=$runner" --label "com.houfeng.records.run=$run" --label "com.houfeng.records.owner=$owner" --build-arg "GO_VERSION=$fixture_go" --build-arg "VERSION=$run" -t "$tag" . >"$workspace/build.log" 2>&1 || { printf 'recovery: image build failed; see private evidence\n' >&2; exit 1; }
image=$(docker image inspect --format '{{.Id}}' "$tag")
[[ "$image" =~ ^sha256:[0-9a-f]{64}$ ]] || exit 1
CGO_ENABLED=0 GOOS=linux go test -c -o "$workspace/deploy.test" ./internal/center/deploy >"$workspace/build-test.log" 2>&1 || { printf 'recovery: test compilation failed; see private evidence\n' >&2; exit 1; }
images=("$tag" "$release" postgres:16.12 clamav/clamav:1.4.3 clamav/clamav:1.4.7)
if [ "$worker_e2e" = s3-c87 ]; then
  minio=minio/minio:RELEASE.2024-12-18T13-15-44Z
  minio_id=$(docker image inspect --format '{{.Id}}' "$minio")
  [ "$minio_id" = sha256:6aed1b6949018d1659310e66dc076711c9a9efeffa578b337ac3d1b82e0e9153 ] || { printf 'recovery: unexpected MinIO image\n' >&2; exit 1; }
  images+=("$minio")
fi
if [ "$worker_e2e" = managed ] || [ "$worker_e2e" = managed-c85 ] || [ "$worker_e2e" = managed-c87 ] || [ "$worker_e2e" = lifecycle ]; then
  # A distinct same-build image keeps the executable and recipe bytes exact.
  successor_tag="houfeng-ordinary-recovery:$run-successor"
  mkdir "$workspace/successor-context"
  printf 'FROM %s\nLABEL com.houfeng.records.fixture.successor="true"\n' "$tag" | \
    docker build --pull=false --network=none -f - -t "$successor_tag" "$workspace/successor-context" >"$workspace/successor-build.log" 2>&1
  successor=$(docker image inspect --format '{{.Id}}' "$successor_tag")
  [ "$successor" != "$image" ] || { printf 'recovery: successor image identity did not change\n' >&2; exit 1; }
  images+=("$successor_tag")
fi
if [ "$worker_e2e" = lifecycle ]; then images+=("$c85" "$c87" "$c88"); fi
docker save -o "$workspace/images.tar" "${images[@]}"
volume_created=$(docker volume create --label "com.houfeng.records.runner=$runner" --label "com.houfeng.records.run=$run" --label "com.houfeng.records.owner=$owner" "$volume")
[ "$volume_created" = "$volume" ] || exit 1
mkdir -m 0755 "$workspace/restore-targets"
dind_log_args=()
fixture_host_log=restore-target-filesystem.log
worker_log_args=(--log-driver=syslog --log-opt syslog-address=udp://127.0.0.1:15146 --log-opt 'tag=hf-{{.ID}}')
if [ "$worker_e2e" = 1 ]; then dind_log_args=("${worker_log_args[@]}"); fi
start_fixture_host() {
container_id=$(docker create --name "$name" --privileged --network none --label "com.houfeng.records.runner=$runner" --label "com.houfeng.records.run=$run" --label "com.houfeng.records.owner=$owner" --mount "type=volume,source=$volume,destination=/var/lib/docker" --mount "type=bind,source=$workspace/restore-targets,destination=/fixture-restores" docker:29-dind --feature=containerd-snapshotter=false "${dind_log_args[@]}")
[[ "$container_id" =~ ^[0-9a-f]{64}$ ]] || exit 1
docker start "$container_id" >/dev/null
docker exec "$container_id" sh -ec 'install -d -o 0 -g 0 -m 0755 /srv; mkdir -p /root/fixture-input/clamdb /root/fixture-evidence /root/fixture-tmp'
docker exec "$container_id" sh -ec 'chown 0:0 /fixture-restores; stat -f -c "restore-target-filesystem-magic=%t" /fixture-restores' | tee "$workspace/$fixture_host_log"
docker cp "$workspace/images.tar" "$container_id:/root/fixture-input/images.tar"
docker cp "$workspace/deploy.test" "$container_id:/root/fixture-input/deploy.test"
docker exec "$container_id" sh -ec 'install -d -o 0 -g 0 -m 0755 /usr/local/libexec/houfeng-fixture; install -o 0 -g 10001 -m 0550 /root/fixture-input/deploy.test /usr/local/libexec/houfeng-fixture/deploy.test; rm /root/fixture-input/deploy.test'
for asset in compose.yaml compose.proxy-network.yaml compose.proxy-host.yaml; do docker cp "$root/$asset" "$container_id:/root/fixture-input/$asset"; done
for asset in compose.yaml compose.proxy-network.yaml compose.proxy-host.yaml; do
  if [ "$packaged" = 0 ] && [ "$worker_e2e" != lifecycle ]; then
    git show "$release_commit:$asset" >"$workspace/released-$asset"
  fi
  docker cp "$workspace/released-$asset" "$container_id:/root/fixture-input/released-$asset"
  if [ "$packaged" = 1 ] || [ "$worker_e2e" = lifecycle ]; then
    expected_digest=$(sha256sum "$workspace/released-$asset")
    expected_digest=${expected_digest%% *}
    staged_digest=$(docker exec "$container_id" sha256sum "/root/fixture-input/released-$asset")
    staged_digest=${staged_digest%% *}
    [ "$expected_digest" = "$staged_digest" ] || { printf 'recovery: staged release asset differs: %s\n' "$asset" >&2; exit 1; }
  fi
done
if [[ "$worker_e2e" = managed* || "$worker_e2e" = s3-c87 || "$worker_e2e" = lifecycle ]]; then
  docker exec "$container_id" mkdir -p /root/fixture-input/v135
  for asset in compose.yaml compose.proxy-network.yaml compose.proxy-host.yaml; do
    docker cp "$workspace/released-$asset" "$container_id:/root/fixture-input/v135/$asset"
  done
fi
for signature in main.cvd daily.cvd bytecode.cvd; do docker cp "$clamdb/$signature" "$container_id:/root/fixture-input/clamdb/$signature"; done
ready=0
for _ in {1..120}; do if docker exec "$container_id" docker info >/dev/null 2>&1; then ready=1; break; fi; sleep 1; done
[ "$ready" = 1 ] || { printf 'recovery: nested daemon unavailable\n' >&2; exit 1; }
docker exec "$container_id" sh -ec 'if [ -L /usr/bin/docker ]; then source=$(readlink -f /usr/bin/docker); rm /usr/bin/docker; cp "$source" /usr/bin/docker; elif [ ! -e /usr/bin/docker ]; then cp "$(command -v docker)" /usr/bin/docker; fi; chmod 0755 /usr/bin/docker'
if ! docker exec "$container_id" /usr/bin/docker compose version --short >/dev/null 2>&1; then
  plugin=$(docker info --format '{{json .ClientInfo.Plugins}}' | jq -er '.[] | select(.Name == "compose") | .Path' | head -n 1)
  [ -f "$plugin" ] || { printf 'recovery: local Compose plugin missing\n' >&2; exit 1; }
  docker exec "$container_id" mkdir -p /usr/local/lib/docker/cli-plugins
  docker cp "$plugin" "$container_id:/usr/local/lib/docker/cli-plugins/docker-compose"
  docker exec "$container_id" chmod 0755 /usr/local/lib/docker/cli-plugins/docker-compose
fi
docker exec "$container_id" sh -ec 'docker load -i /root/fixture-input/images.tar >/root/fixture-evidence/load.log 2>&1; rm /root/fixture-input/images.tar'
[ "$(docker exec "$container_id" docker image inspect --format '{{.Id}}' "$tag")" = "$image" ] || { printf 'recovery: candidate image ID changed\n' >&2; exit 1; }
[ "$(docker exec "$container_id" docker image inspect --format '{{.Id}}' "$release")" = "$release" ] || { printf 'recovery: loaded release image ID changed\n' >&2; exit 1; }
for input in postgres:16.12 clamav/clamav:1.4.3 clamav/clamav:1.4.7; do
  [ "$(docker exec "$container_id" docker image inspect --format '{{.Id}}' "$input")" = "$(docker image inspect --format '{{.Id}}' "$input")" ] || { printf 'recovery: loaded input image ID changed\n' >&2; exit 1; }
done
}
run_worker_cases() {
  local log=$1 test_name
  docker exec -e TMPDIR=/root/fixture-tmp -e HOUFENG_WORKER_COMPOSE_E2E=1 -e "HOUFENG_ORDINARY_COMPOSE_RECOVERY_IMAGE=$image" "$container_id" /usr/local/libexec/houfeng-fixture/deploy.test -test.v -test.count=1 -test.timeout=45m -test.run '^TestWorkerComposeE2E$' >"$log" 2>&1 || { printf 'recovery: worker fixture failed; see private evidence\n' >&2; exit 1; }
  for test_name in TestWorkerComposeE2E TestWorkerComposeE2E/worker TestWorkerComposeE2E/archive-cut TestWorkerComposeE2E/worker-kill; do
    grep -Fxq "=== RUN   $test_name" "$log" && grep -Fq -- "--- PASS: $test_name " "$log" || { printf 'recovery: worker fixture missing RUN/PASS for %s\n' "$test_name" >&2; exit 1; }
  done
}
require_recovery_cases() {
  local log=$1 child
  for child in legacy_incomplete_preserves_payloads corrupt_authenticated_archive_refuses_publication corrupt_collaboration_audit_refuses_publication; do
    grep -Fxq "=== RUN   TestOrdinaryComposeRecoveryE2E/$child" "$log" && grep -Fq -- "--- PASS: TestOrdinaryComposeRecoveryE2E/$child " "$log" || { printf 'recovery: missing RUN/PASS for %s\n' "$child" >&2; exit 1; }
  done
}
start_fixture_host
printf '%s\n' "$image" >"$workspace/image-id"
if [ "$worker_e2e" != 1 ] && [ "$worker_e2e" != lifecycle ]; then rm -- "$workspace/images.tar"; fi
if [ "$worker_e2e" = lifecycle ]; then
  # Each case owns a fresh nested daemon and volume, including any resources
  # deliberately abandoned by its interruption tests.
  sha256sum "$workspace/deploy.test" "$root/compose.yaml" "$root/compose.proxy-network.yaml" "$root/compose.proxy-host.yaml" >"$workspace/candidate-inputs.sha256"
  test_digest=$(sha256sum "$workspace/deploy.test")
  test_digest=${test_digest%% *}
  printf 'c84-recipe-image=%s\n' "$release" >"$workspace/release-sources.txt"
  for case_name in "${lifecycle_cases[@]}"; do
    case_dir="$workspace/$case_name"
    mkdir -m 0700 "$case_dir"
    if [ "$case_name" != network-clean ]; then
      volume="$name-docker-$case_name"
      volume_created=$(docker volume create --label "com.houfeng.records.runner=$runner" --label "com.houfeng.records.run=$run" --label "com.houfeng.records.owner=$owner" "$volume")
      [ "$volume_created" = "$volume" ] || exit 1
      fixture_host_log="$case_name-restore-target-filesystem.log"
      dind_log_args=()
      if [ "$case_name" = worker ]; then dind_log_args=("${worker_log_args[@]}"); fi
      start_fixture_host
    fi
    docker exec "$container_id" sh -ec 'docker version; docker compose version; printf "host-id="; hostname; printf "boot-id="; cat /proc/sys/kernel/random/boot_id; sha256sum /usr/local/libexec/houfeng-fixture/deploy.test' >"$case_dir/runtime.txt"
    staged_test_digest=$(docker exec "$container_id" sha256sum /usr/local/libexec/houfeng-fixture/deploy.test)
    [ "${staged_test_digest%% *}" = "$test_digest" ] || { printf 'recovery: staged test binary changed\n' >&2; exit 1; }
    printf 'case=%s\nouter-container=%s\nouter-volume=%s\ncandidate=%s\nsuccessor=%s\nc84=%s\nc85=%s\nc87=%s\nc88=%s\n' \
      "$case_name" "$container_id" "$volume" "$image" "$successor" "$release" "$c85" "$c87" "$c88" >>"$case_dir/runtime.txt"
    for input in "$image" "$successor" "$release" "$c85" "$c87" "$c88"; do
      [ "$(docker exec "$container_id" docker image inspect --format '{{.Id}}' "$input")" = "$input" ] || { printf 'recovery: lifecycle image ID changed: %s\n' "$input" >&2; exit 1; }
    done
    case "$case_name" in
      worker) test_name=TestWorkerComposeE2E ;;
      network-clean|host-clean) test_name=TestOrdinaryComposeRecoveryE2E ;;
      network-managed|host-managed) test_name=TestManagedOrdinaryComposeRecoveryE2E ;;
      *) test_name=TestManagedLocalBootSameBoot ;;
    esac
    printf 'RUN lifecycle %s\n' "$case_name"
    test_status=0
    case "$case_name" in
      worker) run_worker_cases "$case_dir/test.log" ;;
      network-*|host-*)
        case_proxy=${case_name%%-*}
        docker exec -e TMPDIR=/root/fixture-tmp -e HOUFENG_ORDINARY_COMPOSE_RECOVERY_E2E=1 \
          -e "HOUFENG_ORDINARY_COMPOSE_RECOVERY_IMAGE=$image" -e HOUFENG_ORDINARY_COMPOSE_RECOVERY_MIXED=0 \
          -e "HOUFENG_ORDINARY_COMPOSE_RECOVERY_PROXY=$case_proxy" "$container_id" /usr/local/libexec/houfeng-fixture/deploy.test \
          -test.v -test.count=1 -test.timeout=160m -test.run "^${test_name}$" >"$case_dir/test.log" 2>&1 || test_status=$?
        ;;
      *)
        old=$release target=$image next=$successor
        case "$case_name" in
          from-c84) asset_dir= ;;
          from-c85) old=$c85; asset_dir="$workspace/c85-assets" ;;
          from-c87) old=$c87; asset_dir="$workspace/c87-assets" ;;
          from-c88) old=$c85; target=$c88; next=$image; asset_dir="$workspace/c85-assets" ;;
        esac
        docker exec "$container_id" mkdir -p /root/fixture-input/candidate
        for asset in compose.yaml compose.proxy-network.yaml compose.proxy-host.yaml; do
          if [ -n "$asset_dir" ]; then docker cp "$asset_dir/$asset" "$container_id:/root/fixture-input/v135/$asset"; fi
          docker cp "$root/$asset" "$container_id:/root/fixture-input/candidate/$asset"
          if [ "$case_name" = from-c88 ]; then docker cp "$workspace/c88-assets/$asset" "$container_id:/root/fixture-input/$asset"; fi
        done
        printf 'predecessor=%s\ntarget=%s\nnext=%s\nfixture=%s\n' "$old" "$target" "$next" "$case_name" >>"$case_dir/runtime.txt"
        docker exec "$container_id" sh -ec 'sha256sum /root/fixture-input/v135/compose*.yaml /root/fixture-input/compose*.yaml /root/fixture-input/candidate/compose*.yaml' >"$case_dir/recipe-assets.sha256"
        docker exec -e TMPDIR=/root/fixture-tmp -e HOUFENG_ORDINARY_COLD_E2E=1 \
          -e HOUFENG_ORDINARY_COLD_BASE_RECIPE=/root/fixture-input/v135/compose.yaml -e "HOUFENG_MANAGED_C85_FIXTURE=$case_name" \
          -e "HOUFENG_MANAGED_LOCAL_BOOT_VM_PREDECESSOR_IMAGE=$old" -e "HOUFENG_ORDINARY_COLD_TARGET_BASE_IMAGE=$target" \
          -e "HOUFENG_MANAGED_LOCAL_BOOT_SAME_BOOT_SUCCESSOR_IMAGE=$next" "$container_id" /usr/local/libexec/houfeng-fixture/deploy.test \
          -test.v -test.count=1 -test.timeout=70m -test.run "^${test_name}$" >"$case_dir/test.log" 2>&1 || test_status=$?
        ;;
    esac
    mkdir -m 0700 "$case_dir/cli-evidence"
    docker cp "$container_id:/root/fixture-evidence/." "$case_dir/cli-evidence/" || { printf 'recovery: cannot retain %s evidence\n' "$case_name" >&2; exit 1; }
    docker exec "$container_id" docker ps --all --quiet --no-trunc >"$case_dir/remaining-containers.txt" || { printf 'recovery: cannot inspect %s cleanup\n' "$case_name" >&2; exit 1; }
    docker exec "$container_id" docker network ls --filter type=custom --quiet --no-trunc >"$case_dir/remaining-networks.txt"
    docker exec "$container_id" docker volume ls --quiet >"$case_dir/remaining-volumes.txt"
    printf 'remaining-containers=%s\nremaining-networks=%s\nremaining-volumes=%s\n' \
      "$(wc -l <"$case_dir/remaining-containers.txt")" "$(wc -l <"$case_dir/remaining-networks.txt")" "$(wc -l <"$case_dir/remaining-volumes.txt")" >>"$case_dir/runtime.txt"
    [ "$test_status" -eq 0 ] && grep -Fxq "=== RUN   $test_name" "$case_dir/test.log" && grep -q "^--- PASS: $test_name " "$case_dir/test.log" || { printf 'recovery: lifecycle %s failed or missing RUN/PASS\n' "$case_name" >&2; exit 1; }
    if [ "$test_name" = TestOrdinaryComposeRecoveryE2E ]; then
      require_recovery_cases "$case_dir/test.log"
    fi
    if grep -Eq '^[[:space:]]*--- (SKIP|FAIL):|^FAIL([[:space:]]|$)' "$case_dir/test.log"; then
      printf 'recovery: lifecycle %s skipped or failed\n' "$case_name" >&2; exit 1
    else
      [ "$?" -eq 1 ] || { printf 'recovery: lifecycle evidence scan failed\n' >&2; exit 1; }
    fi
    inspection=$(docker container inspect --format '{{.Id}}|{{index .Config.Labels "com.houfeng.records.runner"}}|{{index .Config.Labels "com.houfeng.records.run"}}|{{index .Config.Labels "com.houfeng.records.owner"}}' "$container_id")
    [ "$inspection" = "$container_id|$runner|$run|$owner" ] || { printf 'recovery: refusing unverified lifecycle host cleanup\n' >&2; exit 1; }
    # A refused restore can leave a private database with a bind mount in the
    # restore target. Stop nested containers before removing target files.
    docker exec "$container_id" sh -ec 'ids=$(docker ps --quiet); [ -z "$ids" ] || docker stop --time 10 $ids >/dev/null'
    docker exec "$container_id" sh -ec 'find /fixture-restores -mindepth 1 -maxdepth 1 -exec rm -rf -- {} +; [ -z "$(find /fixture-restores -mindepth 1 -maxdepth 1 -print -quit)" ]'
    timeout 30s docker stop --time 20 "$container_id" >/dev/null
    inspection=$(docker container inspect --format '{{.Id}}|{{.State.Running}}|{{index .Config.Labels "com.houfeng.records.runner"}}|{{index .Config.Labels "com.houfeng.records.run"}}|{{index .Config.Labels "com.houfeng.records.owner"}}' "$container_id")
    [ "$inspection" = "$container_id|false|$runner|$run|$owner" ] || { printf 'recovery: refusing unverified stopped host cleanup\n' >&2; exit 1; }
    timeout 20s docker rm "$container_id" >/dev/null
    container_id=
    inspection=$(docker volume inspect --format '{{.Name}}|{{index .Labels "com.houfeng.records.runner"}}|{{index .Labels "com.houfeng.records.run"}}|{{index .Labels "com.houfeng.records.owner"}}' "$volume")
    [ "$inspection" = "$volume|$runner|$run|$owner" ] || { printf 'recovery: refusing unverified lifecycle volume cleanup\n' >&2; exit 1; }
    timeout 20s docker volume rm "$volume" >/dev/null
    volume_created=
    printf 'teardown=verified\n' >>"$case_dir/runtime.txt"
    sha256sum "$case_dir/test.log" "$case_dir/runtime.txt" >"$case_dir/evidence.sha256"
    printf 'PASS lifecycle %s\n' "$case_name"
  done
  rm -- "$workspace/images.tar"
elif [ "$worker_e2e" = pdf-continuity ]; then
  printf 'RUN isolated C89 pending PDF to managed C92 upgrade and restore\n'
  docker exec -e TMPDIR=/root/fixture-tmp -e HOUFENG_ORDINARY_PDF_CONTINUITY_E2E=1 \
    -e "HOUFENG_ORDINARY_C89_IMAGE=$release" -e "HOUFENG_ORDINARY_COMPOSE_RECOVERY_IMAGE=$image" \
    "$container_id" /usr/local/libexec/houfeng-fixture/deploy.test -test.v -test.count=1 -test.timeout=85m \
    -test.run '^TestOrdinaryPDFContinuityE2E$' >"$workspace/test.log" 2>&1 || { printf 'recovery: PDF continuity fixture failed; see private evidence\n' >&2; exit 1; }
  grep -Fxq '=== RUN   TestOrdinaryPDFContinuityE2E' "$workspace/test.log" && grep -q '^--- PASS: TestOrdinaryPDFContinuityE2E ' "$workspace/test.log" && ! grep -Eq '^[[:space:]]*--- (SKIP|FAIL):|^FAIL([[:space:]]|$)' "$workspace/test.log" || { printf 'recovery: PDF continuity fixture did not complete\n' >&2; exit 1; }
  printf 'PASS isolated C89 pending PDF to managed C92 upgrade and restore\n'
elif [ "$worker_e2e" = backup ]; then
  printf 'RUN isolated automatic backup and disaster recovery\n'
  docker exec -e TMPDIR=/root/fixture-tmp -e HOUFENG_BACKUP_RECOVERY_E2E=1 -e "HOUFENG_BACKUP_FIXTURE_OWNER=$owner" \
    -e "HOUFENG_ORDINARY_COMPOSE_RECOVERY_IMAGE=$image" \
    "$container_id" /usr/local/libexec/houfeng-fixture/deploy.test -test.v -test.count=1 -test.timeout=30m \
    -test.run '^TestAutomaticBackupRecoveryE2E$' >"$workspace/test.log" 2>&1 || { printf 'recovery: backup fixture failed; see private evidence\n' >&2; exit 1; }
  grep -q '^--- PASS: TestAutomaticBackupRecoveryE2E ' "$workspace/test.log" && ! grep -Eq '^[[:space:]]*--- (SKIP|FAIL):' "$workspace/test.log" || exit 1
  printf 'PASS isolated automatic backup and disaster recovery\n'
elif [ "$worker_e2e" = browser ]; then
  printf 'RUN packaged ordinary Chromium e2e\n'
  python3 -B "$root/scripts/g2/http_smoke/p8_browser_host.py" "$container_id" "$image" "$workspace" "$root"
elif [ "$worker_e2e" = 1 ]; then
  printf 'RUN isolated stock Compose deletion worker e2e\n'
  run_worker_cases "$workspace/test.log"
  if grep -Eq '^[[:space:]]*--- (SKIP|FAIL):|^FAIL([[:space:]]|$)' "$workspace/test.log"; then
    printf 'recovery: worker fixture skipped or failed\n' >&2; exit 1
  else
    [ "$?" -eq 1 ] || { printf 'recovery: worker evidence scan failed\n' >&2; exit 1; }
  fi
  printf 'Verified isolated stock Compose deletion worker e2e\n'
  # The worker's UDP syslog receiver exits with its test process. Start the
  # clean fixture on the same owned Docker volume with the normal log driver,
  # retaining the worker's private evidence before replacing the nested host.
  mkdir -m 0700 "$workspace/worker-evidence"
  docker cp "$container_id:/root/fixture-evidence/." "$workspace/worker-evidence/"
  inspection=$(docker container inspect --format '{{.Id}}|{{index .Config.Labels "com.houfeng.records.runner"}}|{{index .Config.Labels "com.houfeng.records.run"}}|{{index .Config.Labels "com.houfeng.records.owner"}}' "$container_id")
  [ "$inspection" = "$container_id|$runner|$run|$owner" ] || { printf 'recovery: refusing unverified container replacement\n' >&2; exit 1; }
  timeout 30s docker stop --time 20 "$container_id" >/dev/null
  docker rm "$container_id" >/dev/null
  container_id=
  dind_log_args=()
  fixture_host_log=ordinary-restore-target-filesystem.log
  start_fixture_host
  rm -- "$workspace/images.tar"
  printf 'RUN clean ordinary same-image network recovery e2e\n'
  docker exec -e TMPDIR=/root/fixture-tmp -e HOUFENG_ORDINARY_COMPOSE_RECOVERY_E2E=1 -e "HOUFENG_ORDINARY_COMPOSE_RECOVERY_IMAGE=$image" -e HOUFENG_ORDINARY_COMPOSE_RECOVERY_MIXED=0 -e HOUFENG_ORDINARY_COMPOSE_RECOVERY_PROXY=network "$container_id" /usr/local/libexec/houfeng-fixture/deploy.test -test.v -test.count=1 -test.timeout=100m -test.run '^TestOrdinaryComposeRecoveryE2E$' >"$workspace/ordinary-test.log" 2>&1 || { printf 'recovery: clean ordinary fixture failed; see private evidence\n' >&2; exit 1; }
  grep -Fxq '=== RUN   TestOrdinaryComposeRecoveryE2E' "$workspace/ordinary-test.log" && grep -q '^--- PASS: TestOrdinaryComposeRecoveryE2E ' "$workspace/ordinary-test.log" || { printf 'recovery: clean ordinary fixture missing RUN/PASS\n' >&2; exit 1; }
  if grep -Eq '^[[:space:]]*--- (SKIP|FAIL):|^FAIL([[:space:]]|$)' "$workspace/ordinary-test.log"; then
    printf 'recovery: clean ordinary fixture skipped or failed\n' >&2; exit 1
  else
    [ "$?" -eq 1 ] || { printf 'recovery: clean ordinary evidence scan failed\n' >&2; exit 1; }
  fi
  require_recovery_cases "$workspace/ordinary-test.log"
  printf 'Verified clean ordinary same-image network recovery e2e\n'
elif [ "$worker_e2e" = s3-c87 ]; then
  [ "$(docker exec "$container_id" docker image inspect --format '{{.Id}}' "$minio")" = "$minio_id" ] || { printf 'recovery: MinIO image identity changed\n' >&2; exit 1; }
  printf 'RUN isolated direct S3 cold upgrade to current ordinary schema\n'
  docker exec -e TMPDIR=/root/fixture-tmp -e HOUFENG_ORDINARY_COLD_E2E=1 -e HOUFENG_S3_C87_FIXTURE=1 \
    -e HOUFENG_ORDINARY_COLD_BASE_RECIPE=/root/fixture-input/v135/compose.yaml \
    -e "HOUFENG_MANAGED_LOCAL_BOOT_VM_PREDECESSOR_IMAGE=$release" -e "HOUFENG_ORDINARY_COLD_TARGET_BASE_IMAGE=$image" \
    "$container_id" /usr/local/libexec/houfeng-fixture/deploy.test -test.v -test.count=1 -test.timeout=45m \
    -test.run '^TestOrdinaryS3ColdUpgradeE2E$' >"$workspace/test.log" 2>&1 || { printf 'recovery: direct S3 fixture failed; see private evidence\n' >&2; exit 1; }
  grep -q '^--- PASS: TestOrdinaryS3ColdUpgradeE2E ' "$workspace/test.log" && ! grep -q '^[[:space:]]*--- SKIP:' "$workspace/test.log" || { printf 'recovery: direct S3 fixture did not complete\n' >&2; exit 1; }
  printf 'PASS isolated direct S3 cold upgrade to current ordinary schema\n'
elif [ "$worker_e2e" = managed ] || [ "$worker_e2e" = managed-c85 ] || [ "$worker_e2e" = managed-c87 ]; then
  [ "$(docker exec "$container_id" docker image inspect --format '{{.Id}}' "$successor_tag")" = "$successor" ] || { printf 'recovery: loaded successor image ID changed\n' >&2; exit 1; }
  printf 'RUN signed predecessor Compose to managed deletion worker e2e (%s)\n' "$worker_e2e"
  docker exec -e TMPDIR=/root/fixture-tmp -e HOUFENG_ORDINARY_COLD_E2E=1 -e HOUFENG_ORDINARY_COLD_BASE_RECIPE=/root/fixture-input/v135/compose.yaml -e "HOUFENG_MANAGED_C85_FIXTURE=$worker_e2e" \
    -e "HOUFENG_MANAGED_LOCAL_BOOT_VM_PREDECESSOR_IMAGE=$release" -e "HOUFENG_ORDINARY_COLD_TARGET_BASE_IMAGE=$image" \
    -e "HOUFENG_MANAGED_LOCAL_BOOT_SAME_BOOT_SUCCESSOR_IMAGE=$successor" "$container_id" /usr/local/libexec/houfeng-fixture/deploy.test \
    -test.v -test.count=1 -test.timeout=45m -test.run '^TestManagedLocalBootSameBoot$' >"$workspace/test.log" 2>&1 || { printf 'recovery: managed worker fixture failed; see private evidence\n' >&2; exit 1; }
  grep -q '^--- PASS: TestManagedLocalBootSameBoot ' "$workspace/test.log" && ! grep -q '^[[:space:]]*--- SKIP:' "$workspace/test.log" || { printf 'recovery: managed worker fixture did not complete\n' >&2; exit 1; }
  printf 'PASS signed predecessor Compose to managed deletion worker e2e (%s)\n' "$worker_e2e"
else
  printf 'RUN clean and managed ordinary Compose recovery e2e (mixed=%s proxy=%s)\n' "$mixed" "$proxy"
  docker exec -e TMPDIR=/root/fixture-tmp -e HOUFENG_ORDINARY_COMPOSE_RECOVERY_E2E=1 -e "HOUFENG_ORDINARY_COMPOSE_RECOVERY_IMAGE=$image" -e "HOUFENG_ORDINARY_COMPOSE_RECOVERY_MIXED=$mixed" -e "HOUFENG_ORDINARY_COMPOSE_RECOVERY_PROXY=$proxy" "$container_id" /usr/local/libexec/houfeng-fixture/deploy.test -test.v -test.count=1 -test.timeout=160m -test.run '^Test(Managed)?OrdinaryComposeRecoveryE2E$' >"$workspace/test.log" 2>&1 || { printf 'recovery: fixture failed; see private evidence\n' >&2; exit 1; }
  grep -q '^--- PASS: TestOrdinaryComposeRecoveryE2E ' "$workspace/test.log" && grep -q '^--- PASS: TestManagedOrdinaryComposeRecoveryE2E ' "$workspace/test.log" && ! grep -q '^[[:space:]]*--- SKIP:' "$workspace/test.log" || { printf 'recovery: fixture did not complete\n' >&2; exit 1; }
  require_recovery_cases "$workspace/test.log"
  printf 'PASS clean and managed ordinary Compose recovery e2e (Agent replay coverage is reported in test.log)\n'
fi
