#!/usr/bin/env bash
# Wrapper for installations that already stage cold.sh and upgrade.sh in a
# private, per-operation request directory. The controller owns no snapshots.
set -euo pipefail
umask 077
if [[ $# != 1 || $1 != /* || $1 == / || $(realpath -e -- "$1") != "$1" ]]; then
  echo 'Expected one canonical absolute operation directory' >&2
  exit 2
fi
cd -- "$1"
[[ $(stat -c '%u:%a' .) == "$EUID:700" ]] || { echo 'Operation directory must be private' >&2; exit 1; }
for file in request.json cold.sh upgrade.sh; do
  [[ -f $file && ! -L $file && -O $file ]] || { echo 'Invalid staged operation file' >&2; exit 1; }
done
id=$(jq -er '.operation_id | select(type=="string" and test("^[a-zA-Z0-9_-]+$"))' request.json)
[[ ${PWD##*/} == "houfeng-upgrade-input-$id" ]] || { echo 'Operation identity mismatch' >&2; exit 1; }
for file in cold.complete cold.verify upgrade.complete controller.stderr; do
  [[ ! -e $file && ! -L $file ]] || { echo 'Existing operation requires recovery' >&2; exit 1; }
done
# mkdir must be exclusive. Never adopt a copy from an interrupted operation.
mkdir -- cold
identity=$(stat -c '%d:%i' cold)
bash ./cold.sh
[[ -s cold.complete && -f cold.verify && ! -s cold.verify && -s resumed ]]
bash ./upgrade.sh
[[ -s upgrade.complete && -f controller.stderr && ! -L controller.stderr ]]
grep -Fxq "Ordinary cold upgrade complete: operation_id=$id; target runtime checks passed" controller.stderr

# An uncertain cleanup is never grounds for replaying a successful upgrade.
cleanup() {
  [[ -d cold && ! -L cold && $(stat -c '%d:%i' cold) == "$identity" ]] || return 1
  # mountinfo escapes whitespace and backslashes. Use a literal comparison.
  local target=$PWD/cold
  target=${target//\\/\\134}
  target=${target// /\\040}
  target=${target//$'\t'/\\011}
  target=${target//$'\n'/\\012}
  TARGET="$target" awk '$5 == ENVIRON["TARGET"] || index($5, ENVIRON["TARGET"] "/") == 1 {exit 1}' /proc/self/mountinfo || return 1
  rm -rf --one-file-system -- cold || return 1
  [[ ! -e cold && ! -L cold ]]
}
if cleanup; then
  echo 'Upgrade passed; temporary cold copy removed' >&2
else
  echo 'Upgrade passed; temporary cold copy cleanup incomplete, inspect this operation before removal' >&2
fi
