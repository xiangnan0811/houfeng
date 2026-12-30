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
# The controller lock does not cover preparation, receipt handling or cleanup.
exec {lock_fd}<.
flock -n "$lock_fd" || { echo 'Cannot lock operation directory' >&2; exit 1; }

refuse() { echo 'Operation evidence incomplete or changed; preserve cold copy for recovery' >&2; exit 1; }
present() { [[ -e $1 || -L $1 ]]; }
owned_file() { [[ -f $1 && ! -L $1 && -O $1 ]]; }
for file in request.json cold.sh upgrade.sh; do
  owned_file "$file" || refuse
done
id=$(jq -er '.operation_id | select(type=="string" and test("^[a-zA-Z0-9_-]+$"))' request.json)
[[ ${PWD##*/} == "houfeng-upgrade-input-$id" ]] || { echo 'Operation identity mismatch' >&2; exit 1; }
receipt="Ordinary cold upgrade complete: operation_id=$id; target runtime checks passed"
inputs=$(sha256sum request.json upgrade.sh)

# Only publish a binding after cold.sh has verified the copy and resumed writers.
# Directory ctime also detects replacement when the filesystem reuses an inode.
binding() {
  local file
  for file in request.json upgrade.sh cold.complete cold.verify resumed; do
    owned_file "$file" || return 1
  done
  [[ -d cold && ! -L cold && -s cold.complete && ! -s cold.verify && -s resumed ]] || return 1
  TZ=UTC stat -c '%d:%i:%z' cold || return 1
  sha256sum request.json upgrade.sh cold.complete resumed
}
if ! present cold.binding; then
  for file in cold.complete cold.verify resumed upgrade.complete controller.stderr; do
    if present "$file"; then refuse; fi
  done
  mkdir -- cold
  identity=$(stat -c '%d:%i' cold)
  bash ./cold.sh
  [[ $(stat -c '%d:%i' cold) == "$identity" && $(sha256sum request.json upgrade.sh) == "$inputs" ]] || refuse
  tmp=$(mktemp .cold-binding.XXXXXXXX)
  binding > "$tmp" || refuse
  mv -T -- "$tmp" cold.binding
fi
owned_file cold.binding && binding | cmp -s - cold.binding || refuse

success() {
  owned_file upgrade.complete && [[ -s upgrade.complete ]] && owned_file controller.stderr &&
    grep -Fxq "$receipt" controller.stderr
}
if present upgrade.complete; then
  # A previous run may have stopped between the success receipt and cleanup.
  success || refuse
else
  if present controller.stderr; then
    owned_file controller.stderr || refuse
    # Never mix a failed attempt's output with the next controller receipt.
    if grep -Fq 'Ordinary cold upgrade complete:' controller.stderr; then
      refuse
    else
      [[ $? == 1 ]] || refuse
    fi
    mv -T -- controller.stderr "$(mktemp controller.stderr.failed.XXXXXXXX)"
  fi
  bash ./upgrade.sh || {
    status=$?
    # A nonzero exit contradicts a completion marker. Never consume it on retry.
    if present upgrade.complete; then mv -T -- cold.binding cold.binding.failed; fi
    exit "$status"
  }
  success || refuse
fi

# An uncertain cleanup is never grounds for replaying a successful upgrade.
cleanup() {
  owned_file cold.binding && binding | cmp -s - cold.binding || return 1
  # mountinfo escapes whitespace and backslashes. Use a literal comparison.
  local target=$PWD/cold
  target=${target//\\/\\134}
  target=${target// /\\040}
  target=${target//$'\t'/\\011}
  target=${target//$'\n'/\\012}
  TARGET="$target" awk '$5 == ENVIRON["TARGET"] || index($5, ENVIRON["TARGET"] "/") == 1 {exit 1}' /proc/self/mountinfo || return 1
  rm -rf --one-file-system -- cold || return 1
  [[ ! -e cold && ! -L cold ]] && rm -- cold.binding
}
if cleanup; then
  echo 'Upgrade passed; temporary cold copy removed' >&2
else
  echo 'Upgrade passed; temporary cold copy cleanup incomplete, inspect this operation before removal' >&2
fi
