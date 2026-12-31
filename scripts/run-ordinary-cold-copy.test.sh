#!/usr/bin/env bash
set -euo pipefail
umask 077
repo=$(cd "$(dirname "$0")/.." && pwd -P)
wrapper=$repo/scripts/run-ordinary-cold-copy.sh
mkdir -p "$repo/.tmp/agent"
[[ $(realpath "$repo/.tmp/agent") == "$repo/.tmp/agent" ]]
scratch=$(mktemp -d "$repo/.tmp/agent/cold-copy.XXXXXXXX")
trap 'rm -rf -- "$scratch"' EXIT
trap 'echo "Failure in ${scenario:-setup} at line $LINENO" >&2' ERR

stage() {
  scenario=$1
  op=$scratch/houfeng-upgrade-input-$scenario
  mkdir "$op"
  cd "$op"
  printf '{"operation_id":"%s"}\n' "$scenario" > request.json
  cat > cold.sh <<'COLD'
set -eu
printf c >> captures
printf original > cold/data
printf complete > cold.complete
: > cold.verify
printf restored > resumed
if [[ -e interrupt ]]; then exit 42; fi
COLD
  cat > upgrade.sh <<'UPGRADE'
set -eu
printf u >> attempts
[[ $(cat cold/data) == original ]]
if [[ -e blocked ]]; then echo 'precheck failed' > controller.stderr; exit 23; fi
id=$(jq -r .operation_id request.json)
echo "Ordinary cold upgrade complete: operation_id=$id; target runtime checks passed" > controller.stderr
printf done > upgrade.complete
if [[ -e conflict ]]; then exit 24; fi
if [[ -e replace ]]; then mv cold retained; mkdir cold; echo unrelated > cold/other; fi
UPGRADE
}
run() { bash "$wrapper" "$op" 2>result; }
expect_refusal() {
  if run; then echo "Unexpected success: $scenario" >&2; exit 1; fi
}
blocked() {
  stage "$1"
  touch blocked
  expect_refusal
  [[ $(cat cold/data) == original && $(cat attempts) == u ]]
  rm blocked
}

stage fresh
run
[[ ! -e cold && -s upgrade.complete && $(cat attempts) == u ]]
expect_refusal
[[ $(cat attempts) == u ]]

blocked retry
run
[[ ! -e cold && $(cat attempts) == uu && $(cat captures) == c ]]
grep -Fxq 'precheck failed' controller.stderr.failed.*

blocked completed
bash ./upgrade.sh
run
[[ ! -e cold && $(cat attempts) == uu && $(cat captures) == c ]]

stage interrupted
touch interrupt
expect_refusal
expect_refusal
[[ -f cold/data && ! -e attempts && $(cat captures) == c ]]

stage contradiction
touch conflict
expect_refusal
expect_refusal
[[ -f cold/data && $(cat attempts) == u ]]

stage replacedDuringUpgrade
touch replace
run
grep -Fq 'cleanup incomplete' result
[[ -f cold/other && -f retained/data ]]

for case_name in legacy request copy link verify partial wrongID receiptOnly locked; do
  blocked "$case_name"
  case $case_name in
    legacy) rm cold.binding ;;
    request) echo ' ' >> request.json ;;
    copy) mv cold saved; cp -a saved cold ;;
    link) mv cold saved; ln -s saved cold ;;
    verify) echo mismatch > cold.verify ;;
    partial) echo done > upgrade.complete ;;
    wrongID) echo done > upgrade.complete; echo 'Ordinary cold upgrade complete: operation_id=other; target runtime checks passed' > controller.stderr ;;
    receiptOnly) echo "Ordinary cold upgrade complete: operation_id=$case_name; target runtime checks passed" > controller.stderr ;;
    locked) exec {fd}<.; flock -n "$fd" ;;
  esac
  expect_refusal
  [[ -f cold/data && $(cat attempts) == u && $(cat captures) == c ]]
done

# Exercise the host protocol in private operation directories. The controller
# fixture records every launch so a replay during observation cannot pass.
cat > "$scratch/houfeng-record-platform-admin" <<'ADMIN'
#!/usr/bin/env bash
set -eu
[[ $2 == --request-file && $3 == "$PWD/request.json" ]]
id=$(jq -r .operation_id request.json)
case $1 in
  deploy-ordinary-baseline) printf b >> phases; [[ ! -e no_baseline ]]; exit ;;
  deploy-ordinary-automatic)
    printf a >> phases
    [[ ! -e failed ]] || exit 23
    if [[ -e major ]]; then
      echo "Ordinary cold copy required: operation_id=${id}" >&2
      [[ ! -e wrong_status ]] || exit 1
      exit 42
    fi
    [[ ! -e no_receipt ]] || exit 42
    [[ ! -e cold ]]
    ;;
  deploy-ordinary-upgrade)
    printf u >> phases
    [[ $(cat cold/data) == original && ! -e blocked ]] || exit 23
    ;;
  deploy-ordinary-observe)
    printf o >> phases
    [[ -s upgrade.complete && ! -e unhealthy ]] || exit 1
    if [[ -e major ]]; then [[ $(cat cold/data) == original ]]; fi
    exit 0
    ;;
  *) exit 2 ;;
esac
echo "Ordinary cold upgrade complete: operation_id=$id; target runtime checks passed" >&2
ADMIN
chmod 700 "$scratch/houfeng-record-platform-admin"
auto_upgrade() { PATH="$scratch:$PATH" bash "$wrapper" --automatic "$op" 2>result; }

stage compatible
rm upgrade.sh
touch unhealthy
if auto_upgrade; then exit 1; fi
[[ $(cat phases) == bao && ! -e captures && ! -e cold ]]
rm unhealthy
auto_upgrade
[[ $(cat phases) == baoo && ! -e captures ]]

stage migration
touch major blocked
if auto_upgrade; then exit 1; fi
[[ $(cat phases) == bau && -s cold/data ]]
rm blocked
touch unhealthy
if auto_upgrade; then exit 1; fi
[[ $(cat phases) == bauuo && -s cold/data && $(cat captures) == c ]]
expect_refusal
rm unhealthy
auto_upgrade
[[ $(cat phases) == bauuoo && ! -e cold && $(cat captures) == c ]]

for scenario in fast_receipt cold_receipt; do
  stage "$scenario"
  if [[ $scenario == cold_receipt ]]; then touch major; fi
  touch unhealthy
  if auto_upgrade; then exit 1; fi
  rm unhealthy upgrade.complete
  auto_upgrade
  if [[ $scenario == cold_receipt ]]; then
    [[ $(cat phases) == bauouo && $(cat captures) == c && ! -e cold ]]
  else
    [[ $(cat phases) == baoao && ! -e captures ]]
  fi
  grep -Fq 'Ordinary cold upgrade complete:' controller.stderr.failed.*
done

for scenario in failed no_receipt wrong_status no_baseline; do
  stage "$scenario"
  touch "$scenario"
  if [[ $scenario == wrong_status ]]; then touch major; fi
  if auto_upgrade; then exit 1; fi
  [[ ! -e captures && ! -e cold && ! -e upgrade.complete ]]
done

stage changed
touch failed
if auto_upgrade; then exit 1; fi
rm failed
echo ' ' >> request.json
if auto_upgrade; then exit 1; fi
[[ $(cat phases) == ba && ! -e cold ]]
echo 'Ordinary cold copy recovery checks passed'
