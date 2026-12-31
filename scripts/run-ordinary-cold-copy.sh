#!/usr/bin/env bash
# Automatic mode drives the installed controller directly. The original form
# continues existing operations with their staged upgrade.sh and cold.binding.
set -euo pipefail
umask 077
automatic=false
if [[ ${1:-} == --automatic ]]; then
  automatic=true
  shift
fi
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
owned_file request.json && owned_file cold.sh || refuse
id=$(jq -er '.operation_id | select(type=="string" and test("^[a-zA-Z0-9_-]+$"))' request.json)
[[ ${PWD##*/} == "houfeng-upgrade-input-$id" ]] || { echo 'Operation identity mismatch' >&2; exit 1; }
receipt="Ordinary cold upgrade complete: operation_id=$id; target runtime checks passed"

admin() {
  env -i PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin HOME=/root \
    "$controller" "deploy-ordinary-$1" --request-file "$PWD/request.json"
}
record() {
  local tmp
  tmp=$(mktemp .upgrade.XXXXXXXX)
  printf '%s\n' "$2" > "$tmp"
  mv -T -- "$tmp" "$1"
  sync "$1" .
}
rotate_log() {
  if present controller.stderr; then
    owned_file controller.stderr || refuse
    if grep -Fq 'Ordinary cold upgrade complete:' controller.stderr; then
      # Automatic mode can recover a lost completion marker by requesting
      # exact controller proof again. Never infer success from stderr alone.
      $automatic && [[ ${1:-} == replay ]] && grep -Fxq "$receipt" controller.stderr || refuse
    else
      [[ $? == 1 ]] || refuse
    fi
    mv -T -- controller.stderr "$(mktemp controller.stderr.failed.XXXXXXXX)"
  fi
}
success() {
  owned_file upgrade.complete && [[ -s upgrade.complete ]] && owned_file controller.stderr &&
    grep -Fxq "$receipt" controller.stderr
}
run_controller() {
  local status
  rotate_log replay
  admin "$1" 2>controller.stderr || {
    status=$?
    cat controller.stderr >&2
    if [[ $1 == automatic && $status == 42 ]] && grep -Fxq "Ordinary cold copy required: operation_id=$id" controller.stderr; then
      record cold.required "$(sha256sum "$input")"
      return 0
    fi
    return "$status"
  }
  grep -Fxq "$receipt" controller.stderr || refuse
  sync controller.stderr
  record upgrade.complete "$id"
  cat controller.stderr >&2
}

if $automatic; then
  controller=$(type -P houfeng-record-platform-admin)
  [[ $controller == /* ]] || refuse
  input=automatic.binding
  if ! present "$input"; then
    for file in cold cold.binding cold.complete cold.verify resumed controller.stderr upgrade.complete cold.required; do
      if present "$file"; then refuse; fi
    done
    digest=$(sha256sum request.json cold.sh)
    admin baseline
    record "$input" "$digest"
  fi
  owned_file "$input" && [[ $(cat "$input") == "$(sha256sum request.json cold.sh)" ]] || refuse
  if ! present cold.required; then
    if present cold || present cold.binding; then refuse; fi
    if ! present upgrade.complete; then
      run_controller automatic
    fi
    if ! present cold.required; then
      success || refuse
      admin observe
      echo 'Upgrade passed using the official backup' >&2
      exit 0
    fi
  fi
  owned_file cold.required && [[ $(cat cold.required) == "$(sha256sum "$input")" ]] || refuse
  if ! present cold.binding; then rotate_log; fi
else
  input=upgrade.sh
  owned_file "$input" && ! present automatic.binding || refuse
fi
inputs=$(sha256sum request.json "$input")

# Only publish a binding after cold.sh has verified the copy and resumed writers.
# Directory ctime also detects replacement when the filesystem reuses an inode.
binding() {
  local file
  for file in request.json "$input" cold.complete cold.verify resumed; do
    owned_file "$file" || return 1
  done
  [[ -d cold && ! -L cold && -s cold.complete && ! -s cold.verify && -s resumed ]] || return 1
  TZ=UTC stat -c '%d:%i:%z' cold || return 1
  sha256sum request.json "$input" cold.complete resumed
}
if ! present cold.binding; then
  for file in cold.complete cold.verify resumed upgrade.complete controller.stderr; do
    if present "$file"; then refuse; fi
  done
  mkdir -- cold
  identity=$(stat -c '%d:%i' cold)
  bash ./cold.sh
  [[ $(stat -c '%d:%i' cold) == "$identity" && $(sha256sum request.json "$input") == "$inputs" ]] || refuse
  tmp=$(mktemp .cold-binding.XXXXXXXX)
  binding > "$tmp" || refuse
  mv -T -- "$tmp" cold.binding
  sync cold.binding .
fi
owned_file cold.binding && binding | cmp -s - cold.binding || refuse

if present upgrade.complete; then
  # A previous run may have stopped between the success receipt and cleanup.
  success || refuse
elif $automatic; then
  run_controller upgrade
else
  rotate_log
  bash ./upgrade.sh || {
    status=$?
    # A nonzero exit contradicts a completion marker. Never consume it on retry.
    if present upgrade.complete; then mv -T -- cold.binding cold.binding.failed; fi
    exit "$status"
  }
  success || refuse
fi

if $automatic; then
  success || refuse
  admin observe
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
