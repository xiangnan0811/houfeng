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
echo 'Ordinary cold copy recovery checks passed'
