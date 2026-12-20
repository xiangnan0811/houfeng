#!/bin/sh
set -eu

usage() {
  cat >&2 <<'USAGE'
Usage: sh houfeng-agent-install.sh --version VERSION [--server-url URL (--enrollment-token TOKEN | --enrollment-token-file PATH | --enrollment-token-stdin)] [--release-repo OWNER/REPO] [--release-source direct|center|proxy] [--release-proxy HTTPS_PREFIX] [--insecure-allow-http] [--reenroll] [--install-missing-deps | --no-install-missing-deps] [--enable-online-upgrades | --enable-online-upgrades-existing] [--upgrade-center-key PUBLIC_KEY | --upgrade-setup-stdin] [--upgrade-expected-instance ID --upgrade-expected-session ID --upgrade-expected-producer ID] [--upgrade-from-version OLD_VERSION] [--upgrade-updater-version VERSION]
       sh houfeng-agent-install.sh --disable-online-upgrades

Installs houfeng-agent on Linux systemd hosts. The enrollment token is sensitive
and will be written to /etc/houfeng-agent/token with restrictive permissions.
Prefer --enrollment-token-file or --enrollment-token-stdin. Passing
--enrollment-token can expose the secret through shell history and process list
inspection while the installer is running.

Normal upgrades preserve existing session credentials. --reenroll explicitly
stops the agent and replaces those credentials with the supplied enrollment token.

HTTPS setup uses --upgrade-setup-stdin to read a one-use setup grant from the
first input line. With --enrollment-token-stdin the remaining input is the
enrollment token. Existing agents can use --enable-online-upgrades-existing
without changing credentials, configuration, or queue. --upgrade-from-version
replaces a supported older agent; --upgrade-updater-version installs a helper
from a newer signed release while preserving the current agent version.
--release-source direct|center|proxy selects the release download source;
--release-proxy supplies the HTTPS proxy prefix for proxy mode. Without a
source option, an existing updater source is preserved, otherwise direct is used.
Explicit --upgrade-center-key retains the legacy pinned-key mode.
--disable-online-upgrades stops the helper and explicitly archives its managed
state; pending activation must first be resolved through the managed workflow.
If disable is interrupted, rerun the same command: it resumes from
/var/lib/houfeng-agent-updater-decommission.json and can use the temporary
/usr/local/bin/houfeng-agent-updater-decommission executable.

If minisign is missing, --install-missing-deps allows this installer to install
a pinned upstream minisign verifier into /usr/local/bin after checking its
tarball SHA256. Without that flag, interactive runs ask before installing and
non-interactive runs fail closed.
USAGE
}

fail() {
  printf '%s\n' "houfeng-agent install: $*" >&2
  exit 1
}

info() {
  printf '%s\n' "houfeng-agent install: $*"
}

SERVER_URL=""
ENROLLMENT_TOKEN=""
ENROLLMENT_TOKEN_FILE=""
READ_ENROLLMENT_TOKEN_STDIN=0
AGENT_VERSION=""
UPGRADE_FROM_VERSION=""
UPGRADE_UPDATER_VERSION=""
READ_UPGRADE_SETUP_STDIN=0
UPGRADE_EXPECTED_INSTANCE=""
UPGRADE_EXPECTED_SESSION=""
UPGRADE_EXPECTED_PRODUCER=""
MINISIGN_PENDING_INSTALL=0
UPGRADE_SETUP_GRANT=""
RELEASE_REPO="xiangnan0811/houfeng"
RELEASE_SOURCE=""
RELEASE_PROXY=""
SOURCE_EXPLICIT=0
PROXY_EXPLICIT=0
INSECURE_ALLOW_HTTP=0
INSTALL_MISSING_DEPS=""
REENROLL=0
ENABLE_ONLINE_UPGRADES=0
EXISTING_ONLINE_UPGRADES=0
DISABLE_ONLINE_UPGRADES=0
UPGRADE_CENTER_KEY=""
EXISTING_CENTER_PIN=""
RETAIN_PIN_FLAG=""
TEMP_TOKEN=""
HOUFENG_CHECKSUM_MINISIGN_PUBLIC_KEY="RWS4uZTCLx9cUtaBrFBtbPxBmqIcEPiKAcQcAD4M63rnLndpdC/KvYNz"
HOUFENG_MINISIGN_BOOTSTRAP_VERSION="0.12"
HOUFENG_MINISIGN_BOOTSTRAP_SHA256="9a599b48ba6eb7b1e80f12f36b94ceca7c00b7a5173c95c3efc88d9822957e73"
HOUFENG_MINISIGN_BOOTSTRAP_URL="https://github.com/jedisct1/minisign/releases/download/0.12/minisign-0.12-linux.tar.gz"

while [ "$#" -gt 0 ]; do
  case "$1" in
    --server-url)
      [ "$#" -ge 2 ] || fail "--server-url requires a value"
      SERVER_URL="$2"
      shift 2
      ;;
    --enrollment-token)
      [ "$#" -ge 2 ] || fail "--enrollment-token requires a value"
      ENROLLMENT_TOKEN="$2"
      shift 2
      ;;
    --enrollment-token-file)
      [ "$#" -ge 2 ] || fail "--enrollment-token-file requires a value"
      ENROLLMENT_TOKEN_FILE="$2"
      shift 2
      ;;
    --enrollment-token-stdin)
      READ_ENROLLMENT_TOKEN_STDIN=1
      shift
      ;;
    --version)
      [ "$#" -ge 2 ] || fail "--version requires a value"
      AGENT_VERSION="$2"
      shift 2
      ;;
    --release-repo)
      [ "$#" -ge 2 ] || fail "--release-repo requires a value"
      RELEASE_REPO="$2"
      shift 2
      ;;
    --release-source)
      [ "$#" -ge 2 ] || fail "--release-source requires a value"
      RELEASE_SOURCE="$2"
      SOURCE_EXPLICIT=1
      shift 2
      ;;
    --release-proxy)
      [ "$#" -ge 2 ] || fail "--release-proxy requires a value"
      RELEASE_PROXY="$2"
      PROXY_EXPLICIT=1
      shift 2
      ;;
    --insecure-allow-http)
      INSECURE_ALLOW_HTTP=1
      shift
      ;;
    --reenroll)
      REENROLL=1
      shift
      ;;
    --enable-online-upgrades)
      ENABLE_ONLINE_UPGRADES=1
      shift
      ;;
    --enable-online-upgrades-existing)
      EXISTING_ONLINE_UPGRADES=1
      shift
      ;;
    --disable-online-upgrades)
      DISABLE_ONLINE_UPGRADES=1
      shift
      ;;
    --upgrade-center-key)
      [ "$#" -ge 2 ] || fail "--upgrade-center-key requires a value"
      UPGRADE_CENTER_KEY="$2"
      shift 2
      ;;
    --upgrade-from-version)
      [ "$#" -ge 2 ] || fail "--upgrade-from-version requires a value"
      UPGRADE_FROM_VERSION="$2"
      shift 2
      ;;
    --upgrade-updater-version)
      [ "$#" -ge 2 ] || fail "--upgrade-updater-version requires a value"
      UPGRADE_UPDATER_VERSION="$2"
      shift 2
      ;;
    --upgrade-setup-stdin)
      READ_UPGRADE_SETUP_STDIN=1
      shift
      ;;
    --upgrade-expected-instance)
      [ "$#" -ge 2 ] || fail "--upgrade-expected-instance requires a value"
      UPGRADE_EXPECTED_INSTANCE="$2"
      shift 2
      ;;
    --upgrade-expected-session)
      [ "$#" -ge 2 ] || fail "--upgrade-expected-session requires a value"
      UPGRADE_EXPECTED_SESSION="$2"
      shift 2
      ;;
    --upgrade-expected-producer)
      [ "$#" -ge 2 ] || fail "--upgrade-expected-producer requires a value"
      UPGRADE_EXPECTED_PRODUCER="$2"
      shift 2
      ;;
    --install-missing-deps)
      [ "$INSTALL_MISSING_DEPS" != "no" ] || fail "--install-missing-deps and --no-install-missing-deps are mutually exclusive"
      INSTALL_MISSING_DEPS="yes"
      shift
      ;;
    --no-install-missing-deps)
      [ "$INSTALL_MISSING_DEPS" != "yes" ] || fail "--install-missing-deps and --no-install-missing-deps are mutually exclusive"
      INSTALL_MISSING_DEPS="no"
      shift
      ;;
    --help|-h)
      usage
      exit 0
      ;;
    *)
      fail "unknown option: $1"
      ;;
  esac
done

[ "$(id -u)" -eq 0 ] || fail "must run as root (use sudo)"
command -v flock >/dev/null 2>&1 || fail "flock is required to serialize installer operations"
[ ! -L /run/houfeng-agent-retrofit.lock ] || fail "untrusted installer lock"
umask 077
exec 9>/run/houfeng-agent-retrofit.lock
flock -n 9 || fail "another installer operation is running"
if [ "$DISABLE_ONLINE_UPGRADES" = "1" ]; then
  [ -z "$AGENT_VERSION$SERVER_URL$ENROLLMENT_TOKEN$ENROLLMENT_TOKEN_FILE$UPGRADE_CENTER_KEY$UPGRADE_FROM_VERSION$UPGRADE_UPDATER_VERSION$UPGRADE_EXPECTED_INSTANCE$UPGRADE_EXPECTED_SESSION$UPGRADE_EXPECTED_PRODUCER$INSTALL_MISSING_DEPS" ] &&
    [ "$READ_ENROLLMENT_TOKEN_STDIN" = "0" ] && [ "$READ_UPGRADE_SETUP_STDIN" = "0" ] && [ "$REENROLL" = "0" ] && [ "$ENABLE_ONLINE_UPGRADES" = "0" ] && [ "$EXISTING_ONLINE_UPGRADES" = "0" ] && [ "$SOURCE_EXPLICIT" = 0 ] && [ "$PROXY_EXPLICIT" = 0 ] || fail "--disable-online-upgrades must be run separately"
  command -v systemctl >/dev/null 2>&1 || fail "systemctl is required"
  DECOMMISSION_HELPER=/usr/local/bin/houfeng-agent-updater
  if [ ! -x "$DECOMMISSION_HELPER" ]; then DECOMMISSION_HELPER=/usr/local/bin/houfeng-agent-updater-decommission; fi
  [ -x "$DECOMMISSION_HELPER" ] || fail "updater is missing; resolve interrupted managed state locally"
  WAS_UPDATER_ACTIVE=0
  if systemctl is-active --quiet houfeng-agent-updater.service; then
    WAS_UPDATER_ACTIVE=1
    systemctl stop houfeng-agent-updater.service || fail "could not stop updater"
  fi
  if ! "$DECOMMISSION_HELPER" decommission; then
    if [ "$WAS_UPDATER_ACTIVE" = "1" ] && [ -f /etc/houfeng-agent-updater/config.json ] && [ -f /var/lib/houfeng-agent-updater/state.json ]; then
      systemctl start "houfeng-agent-updater.service" || :
    fi
    fail "managed disable did not complete; resolve pending activation or rerun --disable-online-upgrades"
  fi
  info "online upgrades disabled and managed state archived; ordinary reenrollment may now be run explicitly"
  exit 0
fi
[ "$EXISTING_ONLINE_UPGRADES" = "1" ] || [ -n "$SERVER_URL" ] || fail "--server-url is required"
[ -n "$AGENT_VERSION" ] || fail "--version is required"
[ "$PROXY_EXPLICIT" = 0 ] || [ "$SOURCE_EXPLICIT" = 1 ] || fail "--release-proxy requires --release-source proxy"
if [ "$SOURCE_EXPLICIT" = 1 ]; then
  case "$RELEASE_SOURCE" in
    direct|center) [ "$PROXY_EXPLICIT" = 0 ] || fail "--release-proxy requires --release-source proxy" ;;
    proxy) [ "$PROXY_EXPLICIT" = 1 ] && [ -n "$RELEASE_PROXY" ] || fail "proxy source requires --release-proxy" ;;
    *) fail "invalid release source" ;;
  esac
fi
if [ "$READ_UPGRADE_SETUP_STDIN" = "1" ] && [ "$EXISTING_ONLINE_UPGRADES" = "0" ]; then ENABLE_ONLINE_UPGRADES=1; fi
[ "$AGENT_VERSION" != "dev" ] || fail "release version must not be dev; publish a release and regenerate the command"
[ "$ENABLE_ONLINE_UPGRADES" = "0" ] || [ "$EXISTING_ONLINE_UPGRADES" = "0" ] || fail "online upgrade modes are mutually exclusive"
if [ "$ENABLE_ONLINE_UPGRADES" = "1" ] || [ "$EXISTING_ONLINE_UPGRADES" = "1" ]; then
  [ -n "$UPGRADE_CENTER_KEY" ] || [ "$READ_UPGRADE_SETUP_STDIN" = "1" ] || fail "--upgrade-center-key is required unless --upgrade-setup-stdin is supplied"
  [ -z "$UPGRADE_CENTER_KEY" ] || [ "$READ_UPGRADE_SETUP_STDIN" = "0" ] || fail "setup grant and explicit Center key are mutually exclusive"
else
  [ -z "$UPGRADE_CENTER_KEY" ] && [ "$READ_UPGRADE_SETUP_STDIN" = "0" ] || fail "online upgrade authorization requires an online upgrade mode"
fi
[ "$EXISTING_ONLINE_UPGRADES" = "0" ] || [ "$REENROLL" = "0" ] || fail "retrofit cannot reenroll"
if [ "$EXISTING_ONLINE_UPGRADES" = "1" ] && [ "$READ_UPGRADE_SETUP_STDIN" = "1" ]; then
  [ -n "$UPGRADE_EXPECTED_INSTANCE" ] && [ -n "$UPGRADE_EXPECTED_SESSION" ] && [ -n "$UPGRADE_EXPECTED_PRODUCER" ] || fail "instance, session and producer are required for managed retrofit"
else
  [ -z "$UPGRADE_EXPECTED_INSTANCE$UPGRADE_EXPECTED_SESSION$UPGRADE_EXPECTED_PRODUCER" ] || fail "expected authority requires managed retrofit"
fi
if [ -n "$UPGRADE_FROM_VERSION" ]; then
  [ "$EXISTING_ONLINE_UPGRADES" = "1" ] || fail "--upgrade-from-version requires --enable-online-upgrades-existing"
  # These published tags contain the v2 protocol and queue introduced in c64d0e3b.
  case "$UPGRADE_FROM_VERSION" in
    v1.27.4|v1.27.5|v1.28.0|v1.28.1|v1.28.2|v1.28.3|v1.29.0|v1.29.1) ;;
    *) fail "unsupported existing Agent version for compatible retrofit" ;;
  esac
  printf '%s\n' "$AGENT_VERSION" | grep -Eq '^v(0|[1-9][0-9]{0,9})\.(0|[1-9][0-9]{0,9})\.(0|[1-9][0-9]{0,9})$' || fail "target version must be a stable v-prefixed release"
  awk -v old="$UPGRADE_FROM_VERSION" -v new="$AGENT_VERSION" 'BEGIN { sub(/^v/, "", old); sub(/^v/, "", new); split(old, a, "."); split(new, b, "."); for (i=1;i<=3;i++) { if (b[i]+0 > a[i]+0) exit 0; if (b[i]+0 < a[i]+0) exit 1 } exit 1 }' || fail "target version must be newer than the existing version"
fi
if [ -n "$UPGRADE_UPDATER_VERSION" ]; then
  [ "$EXISTING_ONLINE_UPGRADES" = "1" ] && [ -z "$UPGRADE_FROM_VERSION" ] || fail "--upgrade-updater-version requires an existing same-version agent"
  printf '%s\n' "$UPGRADE_UPDATER_VERSION" | grep -Eq '^v(0|[1-9][0-9]{0,9})\.(0|[1-9][0-9]{0,9})\.(0|[1-9][0-9]{0,9})$' || fail "updater version must be a stable release"
fi
UPGRADE_UPDATER_VERSION="${UPGRADE_UPDATER_VERSION:-$AGENT_VERSION}"
if [ "$READ_UPGRADE_SETUP_STDIN" = "1" ]; then RETAIN_PIN_FLAG=--retain-pin; fi
MANAGED_RETRY=0
if [ "$EXISTING_ONLINE_UPGRADES" = "0" ]; then
  for managed_path in /etc/houfeng-agent-updater /var/lib/houfeng-agent-updater /var/lib/houfeng-agent-updater-decommission.json /var/lib/houfeng-agent-retrofit /usr/local/bin/houfeng-agent-updater /usr/local/bin/houfeng-agent-updater-decommission /etc/systemd/system/houfeng-agent-updater.service /etc/systemd/system/houfeng-agent-updater-recover.service /etc/systemd/system/houfeng-agent.service.d/online-upgrade.conf; do
    if [ -e "$managed_path" ] || [ -L "$managed_path" ]; then
      [ "$ENABLE_ONLINE_UPGRADES" = "1" ] || fail "managed or interrupted updater state exists; disable online upgrades first"
      MANAGED_RETRY=1
    fi
  done
fi
if [ "$EXISTING_ONLINE_UPGRADES" = "0" ] && [ "$ENABLE_ONLINE_UPGRADES" = "0" ]; then
  [ ! -L /var/lib/houfeng-agent-updater.lock ] || fail "untrusted updater lock"
  exec 8>/var/lib/houfeng-agent-updater.lock
  flock -n 8 || fail "updater state is busy"
fi

TOKEN_SOURCE_COUNT=0
[ -n "$ENROLLMENT_TOKEN" ] && TOKEN_SOURCE_COUNT=$((TOKEN_SOURCE_COUNT + 1))
[ -n "$ENROLLMENT_TOKEN_FILE" ] && TOKEN_SOURCE_COUNT=$((TOKEN_SOURCE_COUNT + 1))
[ "$READ_ENROLLMENT_TOKEN_STDIN" = "1" ] && TOKEN_SOURCE_COUNT=$((TOKEN_SOURCE_COUNT + 1))
if [ "$EXISTING_ONLINE_UPGRADES" = "1" ]; then
  [ "$TOKEN_SOURCE_COUNT" -eq 0 ] || fail "retrofit does not accept an enrollment token"
  [ -z "$SERVER_URL" ] || fail "retrofit preserves the existing server URL"
else
  [ "$TOKEN_SOURCE_COUNT" -eq 1 ] || fail "exactly one enrollment token source is required"
fi

if [ "$READ_UPGRADE_SETUP_STDIN" = "1" ]; then
  IFS= read -r UPGRADE_SETUP_GRANT || fail "setup grant line required"
  [ -n "$UPGRADE_SETUP_GRANT" ] || fail "setup grant must not be empty"
  case "$UPGRADE_SETUP_GRANT" in *[!A-Za-z0-9._~-]*) fail "invalid setup grant" ;; esac
fi
if [ -n "$ENROLLMENT_TOKEN_FILE" ]; then
  [ -r "$ENROLLMENT_TOKEN_FILE" ] || fail "--enrollment-token-file is not readable"
  ENROLLMENT_TOKEN="$(tr -d '\r\n' < "$ENROLLMENT_TOKEN_FILE")"
fi
if [ "$READ_ENROLLMENT_TOKEN_STDIN" = "1" ]; then
  ENROLLMENT_TOKEN="$(tr -d '\r\n')"
fi
[ "$EXISTING_ONLINE_UPGRADES" = "1" ] || [ -n "$ENROLLMENT_TOKEN" ] || fail "enrollment token must not be empty"

if [ "$EXISTING_ONLINE_UPGRADES" = "0" ]; then
  case "$SERVER_URL" in
    https://*) ;;
    http://*)
      [ "$INSECURE_ALLOW_HTTP" = "1" ] || fail "--server-url http requires --insecure-allow-http"
      ;;
    *) fail "--server-url must be an absolute http(s) URL" ;;
  esac
fi

OS="$(uname -s 2>/dev/null || true)"
[ "$OS" = "Linux" ] || fail "unsupported OS: $OS (Linux required)"

ARCH="$(uname -m 2>/dev/null || true)"
case "$ARCH" in
  x86_64|amd64)
    ASSET_ARCH="amd64"
    MINISIGN_ARCH="x86_64"
    ;;
  aarch64|arm64)
    ASSET_ARCH="arm64"
    MINISIGN_ARCH="aarch64"
    ;;
  *) fail "unsupported architecture: $ARCH (linux/amd64 or linux/arm64 required)" ;;
esac

# Match the detector's fixed dependency lookup, not an inherited custom PATH.
# Missing detector tools must never stop or replace an existing Agent.
DETECTOR_BASH=""
DETECTOR_JQ=""
for detector_dir in /usr/bin /bin; do
  if [ -z "$DETECTOR_BASH" ] && [ -f "$detector_dir/bash" ] && [ -x "$detector_dir/bash" ]; then
    DETECTOR_BASH="$detector_dir/bash"
  fi
  if [ -z "$DETECTOR_JQ" ] && [ -f "$detector_dir/jq" ] && [ -x "$detector_dir/jq" ]; then
    DETECTOR_JQ="$detector_dir/jq"
  fi
done
[ -n "$DETECTOR_BASH" ] || fail "IP quality detector requires Bash >=4 in /usr/bin or /bin; install it manually and rerun (existing Agent unchanged)"
[ -n "$DETECTOR_JQ" ] || fail "IP quality detector requires jq in /usr/bin or /bin; install it manually and rerun (existing Agent unchanged)"
if ! (unset BASH_ENV ENV; "$DETECTOR_BASH" --noprofile --norc -c '[ "${BASH_VERSINFO[0]}" -ge 4 ]'); then
  fail "IP quality detector requires Bash >=4; install it manually and rerun (existing Agent unchanged)"
fi
if ! "$DETECTOR_JQ" --version >/dev/null 2>&1; then
  fail "IP quality detector requires working jq; repair it manually and rerun (existing Agent unchanged)"
fi

command -v systemctl >/dev/null 2>&1 || fail "systemctl not found; systemd is required"
[ -d /run/systemd/system ] || fail "systemd does not appear to be running on this host"
for required_cmd in awk grep getent groupadd useradd install chown chmod mktemp mv; do
  command -v "$required_cmd" >/dev/null 2>&1 || fail "$required_cmd is required"
done

DOWNLOADER=""
if command -v curl >/dev/null 2>&1; then
  DOWNLOADER="curl"
elif command -v wget >/dev/null 2>&1; then
  DOWNLOADER="wget"
else
  fail "curl or wget is required"
fi

if command -v sha256sum >/dev/null 2>&1; then
  SHA256="sha256sum"
elif command -v shasum >/dev/null 2>&1; then
  SHA256="shasum -a 256"
else
  fail "sha256sum or shasum is required"
fi
# Never source agent.env: it is a systemd environment file, not shell code.
# A configured source is read only from a root-owned, non-writable file.
SOURCE_FILE=/etc/houfeng-agent-updater/release-source.json
if [ "$SOURCE_EXPLICIT" = 0 ] && { [ -e "$SOURCE_FILE" ] || [ -L "$SOURCE_FILE" ]; }; then
  command -v stat >/dev/null 2>&1 && command -v wc >/dev/null 2>&1 || fail "stat and wc are required"
  for source_path in /etc /etc/houfeng-agent-updater "$SOURCE_FILE"; do
    [ ! -L "$source_path" ] && [ "$(stat -c %u "$source_path")" = 0 ] && [ "$((0$(stat -c %a "$source_path") & 022))" -eq 0 ] || fail "untrusted release source configuration"
  done
  [ -f "$SOURCE_FILE" ] && [ "$(wc -c < "$SOURCE_FILE")" -le 4096 ] || fail "invalid release source configuration"
  "$DETECTOR_JQ" -e 'type == "object" and ((.mode == "direct" or .mode == "center") and (keys == ["mode"]) or (.mode == "proxy" and (keys == ["mode", "proxy"]) and (.proxy | type == "string")))' "$SOURCE_FILE" >/dev/null || fail "invalid release source configuration"
  RELEASE_SOURCE="$("$DETECTOR_JQ" -r '.mode' "$SOURCE_FILE")"
  RELEASE_PROXY="$("$DETECTOR_JQ" -r '.proxy // ""' "$SOURCE_FILE")"
fi
RELEASE_SOURCE="${RELEASE_SOURCE:-direct}"

# The proxy prefix has a deliberately narrow syntax so it cannot carry
# credentials, URL escapes, or a second embedded GitHub URL.
valid_proxy() {
  [ "${#1}" -le 1024 ] || return 1
  case "$1" in *[!A-Za-z0-9:/._~-]*) return 1 ;; esac
  LC_ALL=C awk -v url="$1" 'BEGIN {
    if (url !~ /^https:\/\//) exit 1
    sub(/^https:\/\//, "", url)
    n = split(url, pieces, "/"); authority = pieces[1]
    if (authority == "" || authority ~ /[^A-Za-z0-9.:-]/) exit 1
    count = split(authority, hp, ":"); if (count > 2 || hp[1] == "") exit 1
    if (count == 2 && (hp[2] !~ /^[0-9]+$/ || hp[2] + 0 < 1 || hp[2] + 0 > 65535)) exit 1
    host = hp[1]; if (length(host) > 253) exit 1
    labels = split(host, parts, ".")
    for (i = 1; i <= labels; i++) if (parts[i] == "" || length(parts[i]) > 63 || parts[i] !~ /^[A-Za-z0-9-]+$/ || parts[i] ~ /^-/ || parts[i] ~ /-$/) exit 1
    if (host ~ /^[0-9.]+$/) { if (labels != 4) exit 1; for (i = 1; i <= 4; i++) if (parts[i] + 0 > 255 || (length(parts[i]) > 1 && parts[i] ~ /^0/)) exit 1 }
    for (i = 2; i <= n; i++) if (pieces[i] == "" || pieces[i] == "." || pieces[i] == ".." || pieces[i] !~ /^[A-Za-z0-9._~-]+$/ || tolower(pieces[i]) == "github.com") exit 1
  }'
}
if [ "$RELEASE_SOURCE" = proxy ]; then
  [ "${#RELEASE_PROXY}" -le 1024 ] || fail "invalid HTTPS release proxy"
  while [ "${RELEASE_PROXY%/}" != "$RELEASE_PROXY" ]; do RELEASE_PROXY="${RELEASE_PROXY%/}"; done
  valid_proxy "$RELEASE_PROXY" || fail "invalid HTTPS release proxy"
fi
valid_center() {
  case "$1" in *'?'*|*'#'*|*'%'*|*'\'*|*' '*|*'	'*|*'
'*) return 1 ;; esac
  LC_ALL=C awk -v url="$1" 'BEGIN {
    if (url !~ /^https:\/\// || url ~ /[[:cntrl:]]/) exit 1
    sub(/^https:\/\//, "", url)
    n = split(url, pieces, "/"); authority = pieces[1]
    if (authority == "" || authority ~ /@/ || authority ~ /:$/) exit 1
    if (substr(authority, 1, 1) == "[") {
      end = index(authority, "]"); if (end < 3) exit 1
      host = substr(authority, 2, end-2); suffix = substr(authority, end+1)
      if (host !~ /^[A-Za-z0-9:.]+$/ || (suffix != "" && suffix !~ /^:[0-9]+$/)) exit 1
      port = substr(suffix, 2)
    } else {
      count = split(authority, hp, ":"); if (count > 2 || hp[1] == "" || hp[1] ~ /[][[:cntrl:]]/) exit 1
      port = count == 2 ? hp[2] : ""
    }
    if (port != "" && (port !~ /^[0-9]+$/ || port + 0 < 1 || port + 0 > 65535)) exit 1
    for (i = 2; i <= n; i++) if (pieces[i] == "" || pieces[i] == "." || pieces[i] == "..") exit 1
  }'
}
if [ "$RELEASE_SOURCE" = center ]; then
  if [ "$EXISTING_ONLINE_UPGRADES" = 1 ]; then
    command -v stat >/dev/null 2>&1 && command -v wc >/dev/null 2>&1 || fail "stat and wc are required"
    for source_path in /etc /etc/houfeng-agent /etc/houfeng-agent/agent.env; do
      [ ! -L "$source_path" ] && [ "$(stat -c %u "$source_path")" = 0 ] && [ "$((0$(stat -c %a "$source_path") & 022))" -eq 0 ] || fail "untrusted agent configuration"
    done
    [ -f /etc/houfeng-agent/agent.env ] && [ "$(wc -c < /etc/houfeng-agent/agent.env)" -le 16384 ] || fail "invalid agent configuration"
    RELEASE_CENTER="$(awk '/^HOUFENG_AGENT_SERVER_URL=/ { n++; value=substr($0, 26) } END { if (n != 1) exit 1; print value }' /etc/houfeng-agent/agent.env)" || fail "invalid agent Center URL"
  else
    RELEASE_CENTER="$SERVER_URL"
  fi
  while [ "${RELEASE_CENTER%/}" != "$RELEASE_CENTER" ]; do RELEASE_CENTER="${RELEASE_CENTER%/}"; done
  valid_center "$RELEASE_CENTER" || fail "invalid HTTPS release Center URL"
fi

# Before choosing downloads, recover a managed transaction only from a bounded,
# root-owned record. Its hashes are checked against signed manifests below.
RETROFIT_BACKUP_DIR=/var/lib/houfeng-agent-retrofit
RECORDED_TRANSACTION=0
LEGACY_RECORDED_TRANSACTION=0
if [ "$READ_UPGRADE_SETUP_STDIN" = "1" ] && [ ! -f /etc/houfeng-agent-updater/config.json ] && { [ -e "$RETROFIT_BACKUP_DIR" ] || [ -L "$RETROFIT_BACKUP_DIR" ]; }; then
  command -v stat >/dev/null 2>&1 && command -v wc >/dev/null 2>&1 || fail "stat and wc are required to inspect the installation record"
  [ -d /var/lib ] && [ ! -L /var/lib ] && [ "$(stat -c %u /var/lib)" = 0 ] && [ "$((0$(stat -c %a /var/lib) & 022))" -eq 0 ] || fail "untrusted installation record parent"
  [ -d "$RETROFIT_BACKUP_DIR" ] && [ ! -L "$RETROFIT_BACKUP_DIR" ] && [ "$(stat -c %u "$RETROFIT_BACKUP_DIR")" = 0 ] && [ "$((0$(stat -c %a "$RETROFIT_BACKUP_DIR") & 022))" -eq 0 ] || fail "untrusted installation record"
  saved_versions="$RETROFIT_BACKUP_DIR/versions"
  [ -f "$saved_versions" ] && [ ! -L "$saved_versions" ] && [ "$(stat -c %u "$saved_versions")" = 0 ] && [ "$((0$(stat -c %a "$saved_versions") & 022))" -eq 0 ] || fail "untrusted installation record file"
  [ "$(wc -c < "$saved_versions")" -le 4096 ] || fail "installation record is too large"
  saved_lines="$(wc -l < "$saved_versions" | tr -d ' ')"
  saved_first="$(awk 'NR == 1 {print; exit}' "$saved_versions")"
  if [ "$EXISTING_ONLINE_UPGRADES" = "1" ] && [ "$saved_lines" = 4 ]; then
    LEGACY_RECORDED_TRANSACTION=1
  elif [ "$EXISTING_ONLINE_UPGRADES" = "1" ] && { [ "$saved_lines" = 9 ] || [ "$saved_lines" = 10 ]; }; then
    saved_source="$saved_first"
    saved_old_sum="$(awk 'NR == 2 {print; exit}' "$saved_versions")"
    saved_target="$(awk 'NR == 3 {print; exit}' "$saved_versions")"
    saved_target_sum="$(awk 'NR == 4 {print; exit}' "$saved_versions")"
    saved_repo="$(awk 'NR == 5 {print; exit}' "$saved_versions")"
    saved_updater_sum="$(awk 'NR == 6 {print; exit}' "$saved_versions")"
    [ "$(awk 'NR == 7 {print; exit}' "$saved_versions")" = "$UPGRADE_EXPECTED_INSTANCE" ] && [ "$(awk 'NR == 8 {print; exit}' "$saved_versions")" = "$UPGRADE_EXPECTED_SESSION" ] && [ "$(awk 'NR == 9 {print; exit}' "$saved_versions")" = "$UPGRADE_EXPECTED_PRODUCER" ] || fail "retrofit record authority differs from this command"
    saved_updater_version="$saved_target"
    if [ "$saved_lines" = 10 ]; then saved_updater_version="$(awk 'NR == 10 {print; exit}' "$saved_versions")"; fi
    [ -z "$UPGRADE_FROM_VERSION" ] || [ "$UPGRADE_FROM_VERSION" = "$saved_source" ] || [ "$UPGRADE_FROM_VERSION" = "$saved_target" ] || fail "retrofit record source differs from this command"
    if [ "$saved_source" = "$saved_target" ]; then
      UPGRADE_FROM_VERSION=""
    else
      case "$saved_source" in v1.27.4|v1.27.5|v1.28.0|v1.28.1|v1.28.2|v1.28.3|v1.29.0|v1.29.1) ;; *) fail "unsupported recorded retrofit source" ;; esac
      UPGRADE_FROM_VERSION="$saved_source"
      awk -v old="$saved_source" -v new="$saved_target" 'BEGIN { sub(/^v/, "", old); sub(/^v/, "", new); split(old, a, "."); split(new, b, "."); for (i=1;i<=3;i++) { if (b[i]+0 > a[i]+0) exit 0; if (b[i]+0 < a[i]+0) exit 1 } exit 1 }' || fail "recorded retrofit target must be newer than its source"
    fi
    RECORDED_TRANSACTION=retrofit
  elif [ "$EXISTING_ONLINE_UPGRADES" = "0" ] && [ "$saved_first" = fresh ] && { [ "$saved_lines" = 6 ] || [ "$saved_lines" = 7 ] || [ "$saved_lines" = 8 ]; }; then
    saved_repo="$(awk 'NR == 2 {print; exit}' "$saved_versions")"
    saved_target="$(awk 'NR == 3 {print; exit}' "$saved_versions")"
    saved_target_sum="$(awk 'NR == 4 {print; exit}' "$saved_versions")"
    saved_updater_sum="$(awk 'NR == 5 {print; exit}' "$saved_versions")"
    [ "$(awk 'NR == 6 {print; exit}' "$saved_versions")" = "$SERVER_URL" ] && [ "$(awk 'NR == 7 {print; exit}' "$saved_versions")" = "$UPGRADE_CENTER_KEY" ] || fail "installation record Center differs from this command"
    saved_updater_version="$saved_target"
    if [ "$saved_lines" = 8 ]; then saved_updater_version="$(awk 'NR == 8 {print; exit}' "$saved_versions")"; fi
    RECORDED_TRANSACTION=fresh
  else
    fail "invalid installation record"
  fi
  if [ "$RECORDED_TRANSACTION" != 0 ]; then
    [ "$saved_repo" = "$RELEASE_REPO" ] || fail "installation record release repository differs from this command"
    for saved_version in "$saved_target" "$saved_updater_version"; do
      printf '%s\n' "$saved_version" | grep -Eq '^v(0|[1-9][0-9]{0,9})\.(0|[1-9][0-9]{0,9})\.(0|[1-9][0-9]{0,9})$' || fail "invalid recorded release version"
    done
    for saved_sum in "$saved_target_sum" "$saved_updater_sum" ${saved_old_sum:+"$saved_old_sum"}; do
      printf '%s\n' "$saved_sum" | grep -Eq '^[0-9a-f]{64}$' || fail "invalid recorded release digest"
    done
    AGENT_VERSION="$saved_target"
    UPGRADE_UPDATER_VERSION="$saved_updater_version"
  fi
fi


ASSET="houfeng-agent_${AGENT_VERSION}_linux_${ASSET_ARCH}"
BASE_URL="https://github.com/${RELEASE_REPO}/releases/download/${AGENT_VERSION}"
TMPDIR="$(mktemp -d)"
RETROFIT_ACTIVE=0
RETROFIT_STOP_ATTEMPTED=0
RETROFIT_CANDIDATE=""
staged_helper=""
RESTART_UPDATER=0
RESTART_AGENT=0
TEMP_INSTALL_RECORD=""
source_tmp=""
STAGED_AGENT=""
FRESH_AGENT_PUBLISHED=0
cleanup() {
  cleanup_status=$?
  trap - EXIT INT TERM
  set +e
  flock -u 8 2>/dev/null || :
  exec 8>&-
  if [ "$RESTART_AGENT" = "1" ]; then systemctl start houfeng-agent >/dev/null 2>&1 || :; fi
  if [ "$RESTART_UPDATER" = "1" ]; then systemctl start houfeng-agent-updater >/dev/null 2>&1 || :; fi
  [ -z "$TEMP_INSTALL_RECORD" ] || rm -rf "$TEMP_INSTALL_RECORD"
  [ -z "$source_tmp" ] || rm -f "$source_tmp"
  [ -z "$staged_helper" ] || rm -f "$staged_helper"
  [ -z "$STAGED_AGENT" ] || rm -f "$STAGED_AGENT"
  if [ "$RETROFIT_ACTIVE" = "1" ]; then
    if [ "$RETROFIT_STOP_ATTEMPTED" = "1" ]; then
      if [ ! -f "$RETROFIT_BACKUP_DIR/previous-agent" ] || [ "$OLD_SUM" != "$($SHA256 "$RETROFIT_BACKUP_DIR/previous-agent" | awk '{print $1}')" ]; then
        printf '%s\n' 'houfeng-agent install: rollback image invalid; retained state requires manual recovery' >&2
        cleanup_status=1
      else
        if systemctl stop houfeng-agent; then
          rollback_file="$(mktemp /usr/local/bin/.houfeng-agent-rollback.XXXXXX)" &&
            install -o root -g root -m 0755 "$RETROFIT_BACKUP_DIR/previous-agent" "$rollback_file" &&
            sync -f "$rollback_file" && mv -f "$rollback_file" /usr/local/bin/houfeng-agent &&
            sync -f /usr/local/bin && systemctl start "houfeng-agent" || {
              printf '%s\n' 'houfeng-agent install: rollback incomplete; retained state requires manual recovery' >&2
              cleanup_status=1
            }
        else
          printf '%s\n' 'houfeng-agent install: cannot stop Agent for rollback; retained state requires manual recovery' >&2
          cleanup_status=1
        fi
      fi
    fi
    printf '%s\n' 'houfeng-agent install: retrofit failed; verified rollback image retained' >&2
  fi
  [ -z "$RETROFIT_CANDIDATE" ] || rm -f "$RETROFIT_CANDIDATE"
  [ -z "$TEMP_TOKEN" ] || rm -f "$TEMP_TOKEN"
  rm -rf "$TMPDIR"
  exit "$cleanup_status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

download() {
  url="$1"
  dest="$2"
  case "$RELEASE_SOURCE" in
    center)
      if [ "$url" = "$HOUFENG_MINISIGN_BOOTSTRAP_URL" ]; then
        url="$RELEASE_CENTER/api/agent/releases/bootstrap/minisign-0.12-linux.tar.gz"
      else
        release_path="${url#https://github.com/${RELEASE_REPO}/releases/download/}"
        [ "$release_path" != "$url" ] || fail "invalid release download"
        url="$RELEASE_CENTER/api/agent/releases/$release_path"
      fi ;;
    proxy) url="$RELEASE_PROXY/$url" ;;
  esac
  if [ "$DOWNLOADER" = "curl" ]; then
    if [ "$RELEASE_SOURCE" = direct ]; then
      curl -g -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 15 --max-time 360 --retry 2 "$url" -o "$dest"
    else
      curl -g -fsSL --max-redirs 0 --connect-timeout 15 --max-time 360 --retry 2 "$url" -o "$dest"
    fi
  else
    # Older Wget versions do not support --retry-on-http-error. Bound
    # network and HTTP failures here, keeping the same URL on each try.
    set -- -q --tries=1 --timeout=360 --connect-timeout=15
    if [ "$RELEASE_SOURCE" != direct ]; then set -- "$@" --max-redirect=0; fi
    attempt=1
    while :; do
      if wget "$@" "$url" -O "$dest"; then return 0; else status=$?; fi
      case "$status" in 4|8) ;; *) return "$status" ;; esac
      [ "$attempt" -lt 3 ] || return "$status"
      sleep "$attempt"
      attempt=$((attempt + 1))
    done
  fi
}

ask_yes_no_from_tty() {
  prompt="$1"
  [ -r /dev/tty ] && [ -w /dev/tty ] || return 1
  printf '%s' "$prompt" > /dev/tty
  IFS= read answer < /dev/tty || return 1
  case "$answer" in
    y|Y|yes|YES|Yes) return 0 ;;
    *) return 1 ;;
  esac
}

ensure_minisign() {
  if command -v minisign >/dev/null 2>&1; then
    return 0
  fi

  info "minisign is required to verify release checksums but is not installed"
  info "the installer can install minisign ${HOUFENG_MINISIGN_BOOTSTRAP_VERSION} to /usr/local/bin/minisign after checking the tarball SHA256"
  info "if you decline, the agent install/upgrade will stop before changing the agent binary, config, token, or systemd unit"

  case "$INSTALL_MISSING_DEPS" in
    yes) ;;
    no)
      fail "minisign is required to verify release checksums; dependency installation was disabled by --no-install-missing-deps"
      ;;
    "")
      if ! ask_yes_no_from_tty "Install minisign now? [y/N] "; then
        fail "minisign is required to verify release checksums; rerun with --install-missing-deps or install minisign manually"
      fi
      ;;
    *) fail "invalid dependency installation mode" ;;
  esac

  command -v tar >/dev/null 2>&1 || fail "tar is required to install missing minisign"
  info "downloading minisign ${HOUFENG_MINISIGN_BOOTSTRAP_VERSION}"
  download "$HOUFENG_MINISIGN_BOOTSTRAP_URL" "${TMPDIR}/minisign-${HOUFENG_MINISIGN_BOOTSTRAP_VERSION}-linux.tar.gz"
  ACTUAL_MINISIGN_BOOTSTRAP_SUM="$($SHA256 "${TMPDIR}/minisign-${HOUFENG_MINISIGN_BOOTSTRAP_VERSION}-linux.tar.gz" | awk '{print $1}')"
  [ "$HOUFENG_MINISIGN_BOOTSTRAP_SHA256" = "$ACTUAL_MINISIGN_BOOTSTRAP_SUM" ] || fail "minisign bootstrap checksum mismatch"
  tar -xzf "${TMPDIR}/minisign-${HOUFENG_MINISIGN_BOOTSTRAP_VERSION}-linux.tar.gz" -C "$TMPDIR"
  [ -f "${TMPDIR}/minisign-linux/${MINISIGN_ARCH}/minisign" ] || fail "minisign bootstrap archive does not contain linux/${MINISIGN_ARCH} binary"
  if [ "$READ_UPGRADE_SETUP_STDIN" = "1" ]; then
    PATH="${TMPDIR}/minisign-linux/${MINISIGN_ARCH}:$PATH"
    MINISIGN_PENDING_INSTALL=1
    return 0
  fi
  install -o root -g root -m 0755 "${TMPDIR}/minisign-linux/${MINISIGN_ARCH}/minisign" /usr/local/bin/minisign
  case ":$PATH:" in
    *:/usr/local/bin:*) ;;
    *) PATH="/usr/local/bin:$PATH" ;;
  esac
  command -v minisign >/dev/null 2>&1 || fail "minisign installation did not make minisign available"
  info "minisign installed to /usr/local/bin/minisign"
}

info "detected linux/${ASSET_ARCH} with systemd"
ensure_minisign
info "downloading release asset ${ASSET} from ${RELEASE_REPO}"
download "${BASE_URL}/${ASSET}" "${TMPDIR}/${ASSET}"
download "${BASE_URL}/sha256sums.txt" "${TMPDIR}/sha256sums.txt"
download "${BASE_URL}/sha256sums.txt.minisig" "${TMPDIR}/sha256sums.txt.minisig"

minisign -Vm "${TMPDIR}/sha256sums.txt" -P "$HOUFENG_CHECKSUM_MINISIGN_PUBLIC_KEY" -x "${TMPDIR}/sha256sums.txt.minisig"
info "checksum manifest signature verified"

EXPECTED_SUM="$(awk -v asset="$ASSET" '$2 == asset { sum = $1; n++ } END { if (n != 1) exit 1; print sum }' "${TMPDIR}/sha256sums.txt" || true)"
[ -n "$EXPECTED_SUM" ] || fail "sha256sums.txt does not contain ${ASSET}"
ACTUAL_SUM="$($SHA256 "${TMPDIR}/${ASSET}" | awk '{print $1}')"
[ "$EXPECTED_SUM" = "$ACTUAL_SUM" ] || fail "checksum mismatch for ${ASSET}"

info "checksum verified"

publish_online_updater() {
  if [ -e /usr/local/bin/houfeng-agent-updater ] || [ -L /usr/local/bin/houfeng-agent-updater ]; then
    [ -f /usr/local/bin/houfeng-agent-updater ] && [ ! -L /usr/local/bin/houfeng-agent-updater ] && [ "$(stat -c %u /usr/local/bin/houfeng-agent-updater)" = 0 ] && [ "$((0$(stat -c %a /usr/local/bin/houfeng-agent-updater) & 022))" -eq 0 ] || fail "untrusted existing updater binary"
    [ "$UPDATER_SUM" != "$($SHA256 /usr/local/bin/houfeng-agent-updater | awk '{print $1}')" ] || return 0
  fi
  staged_helper="$(mktemp /usr/local/bin/.houfeng-updater.XXXXXX)"
  install -o root -g root -m 0755 "${TMPDIR}/${UPDATER_ASSET}" "$staged_helper"
  sync -f "$staged_helper" && mv -f "$staged_helper" /usr/local/bin/houfeng-agent-updater && sync -f /usr/local/bin || fail "could not publish verified updater"
  staged_helper=""
}

# Call with the updater lock held, after init or the second check-setup.
persist_release_source() {
  [ "$SOURCE_EXPLICIT" = 1 ] && [ "$SOURCE_CAPABLE" = 1 ] || return 0
  for source_path in /etc /etc/houfeng-agent-updater; do
    [ -d "$source_path" ] && [ ! -L "$source_path" ] && [ "$(stat -c %u "$source_path")" = 0 ] && [ "$((0$(stat -c %a "$source_path") & 022))" -eq 0 ] || fail "untrusted release source directory"
  done
  if [ -e "$SOURCE_FILE" ] || [ -L "$SOURCE_FILE" ]; then
    [ -f "$SOURCE_FILE" ] && [ ! -L "$SOURCE_FILE" ] && [ "$(stat -c %u "$SOURCE_FILE")" = 0 ] && [ "$((0$(stat -c %a "$SOURCE_FILE") & 022))" -eq 0 ] || fail "untrusted release source configuration"
  fi
  source_tmp="$(mktemp /etc/houfeng-agent-updater/.release-source.XXXXXX)" || fail "could not stage release source"
  if [ "$RELEASE_SOURCE" = proxy ]; then
    printf '{"mode":"proxy","proxy":"%s"}\n' "$RELEASE_PROXY" > "$source_tmp"
  else
    printf '{"mode":"%s"}\n' "$RELEASE_SOURCE" > "$source_tmp"
  fi
  chmod 0600 "$source_tmp" && sync -f "$source_tmp" && mv -f "$source_tmp" "$SOURCE_FILE" && sync -f /etc/houfeng-agent-updater || fail "could not persist release source"
  source_tmp=""
}

install_online_updater() {
  publish_online_updater
  if [ -n "$EXISTING_CENTER_PIN" ]; then
    /usr/local/bin/houfeng-agent-updater init --center-key "$EXISTING_CENTER_PIN" --release-repo "$RELEASE_REPO" --version "$AGENT_VERSION" --asset-sha256 "$EXPECTED_SUM"
  elif [ "$READ_UPGRADE_SETUP_STDIN" = "1" ]; then
    /usr/local/bin/houfeng-agent-updater init --center-from-agent-config --release-repo "$RELEASE_REPO" --version "$AGENT_VERSION" --asset-sha256 "$EXPECTED_SUM"
  else
    /usr/local/bin/houfeng-agent-updater init --center-key "$UPGRADE_CENTER_KEY" --release-repo "$RELEASE_REPO" --version "$AGENT_VERSION" --asset-sha256 "$EXPECTED_SUM"
  fi
  if [ "$SOURCE_EXPLICIT" = 1 ] && [ "$SOURCE_CAPABLE" = 1 ]; then
    [ ! -L /var/lib/houfeng-agent-updater.lock ] || fail "untrusted updater lock"
    exec 8>/var/lib/houfeng-agent-updater.lock
    flock -n 8 || fail "updater state is busy"
    persist_release_source
    flock -u 8
    exec 8>&-
  fi
  cat > /etc/systemd/system/houfeng-agent-updater-recover.service <<'EOF_RECOVER'
[Unit]
Description=Recover Houfeng agent upgrade state before startup
Before=houfeng-agent.service houfeng-agent-updater.service

[Service]
Type=oneshot
ExecStart=/usr/local/bin/houfeng-agent-updater recover
RemainAfterExit=yes
EOF_RECOVER
  cat > /etc/systemd/system/houfeng-agent-updater.service <<'EOF_UPDATER'
[Unit]
Description=Houfeng agent privileged upgrade helper
After=network-online.target houfeng-agent-updater-recover.service
Wants=network-online.target
Requires=houfeng-agent-updater-recover.service
Before=houfeng-agent.service

[Service]
Type=simple
ExecStart=/usr/local/bin/houfeng-agent-updater serve
Restart=always
RestartSec=5s

[Install]
WantedBy=multi-user.target
EOF_UPDATER
  install -d -o root -g root -m 0755 /etc/systemd/system/houfeng-agent.service.d
  cat > /etc/systemd/system/houfeng-agent.service.d/online-upgrade.conf <<'EOF_DEPENDENCY'
[Unit]
Requires=houfeng-agent-updater-recover.service
Wants=houfeng-agent-updater.service
After=houfeng-agent-updater-recover.service houfeng-agent-updater.service
EOF_DEPENDENCY
  systemctl daemon-reload
  systemctl enable "houfeng-agent-updater"
  systemctl start "houfeng-agent-updater"
}

if [ "$ENABLE_ONLINE_UPGRADES" = "1" ] || [ "$EXISTING_ONLINE_UPGRADES" = "1" ]; then
  UPDATER_ASSET="houfeng-agent-updater_${UPGRADE_UPDATER_VERSION}_linux_${ASSET_ARCH}"
  UPDATER_BASE_URL="https://github.com/${RELEASE_REPO}/releases/download/${UPGRADE_UPDATER_VERSION}"
  if [ "$UPGRADE_UPDATER_VERSION" = "$AGENT_VERSION" ]; then
    UPDATER_MANIFEST="${TMPDIR}/sha256sums.txt"
  else
    download "${UPDATER_BASE_URL}/sha256sums.txt" "${TMPDIR}/updater-sha256sums.txt"
    download "${UPDATER_BASE_URL}/sha256sums.txt.minisig" "${TMPDIR}/updater-sha256sums.txt.minisig"
    minisign -Vm "${TMPDIR}/updater-sha256sums.txt" -P "$HOUFENG_CHECKSUM_MINISIGN_PUBLIC_KEY" -x "${TMPDIR}/updater-sha256sums.txt.minisig"
    UPDATER_MANIFEST="${TMPDIR}/updater-sha256sums.txt"
  fi
  download "${UPDATER_BASE_URL}/${UPDATER_ASSET}" "${TMPDIR}/${UPDATER_ASSET}"
  UPDATER_SUM="$(awk -v asset="$UPDATER_ASSET" '$2 == asset { sum = $1; n++ } END { if (n != 1) exit 1; print sum }' "$UPDATER_MANIFEST" || true)"
  [ -n "$UPDATER_SUM" ] || fail "sha256sums.txt does not contain ${UPDATER_ASSET}"
  [ "$UPDATER_SUM" = "$($SHA256 "${TMPDIR}/${UPDATER_ASSET}" | awk '{print $1}')" ] || fail "checksum mismatch for ${UPDATER_ASSET}"
  download "${BASE_URL}/agent-upgrade.json" "${TMPDIR}/agent-upgrade.json"
  METADATA_SUM="$(awk -v asset="agent-upgrade.json" '$2 == asset { sum = $1; n++ } END { if (n != 1) exit 1; print sum }' "${TMPDIR}/sha256sums.txt" || true)"
  [ -n "$METADATA_SUM" ] && [ "$METADATA_SUM" = "$($SHA256 "${TMPDIR}/agent-upgrade.json" | awk '{print $1}')" ] || fail "signed upgrade metadata checksum mismatch"
  ASSET_SIZE="$(wc -c < "${TMPDIR}/${ASSET}" | tr -d ' ')"
  if [ "$ASSET_ARCH" = "amd64" ]; then OTHER_ARCH=arm64; else OTHER_ARCH=amd64; fi
  OTHER_ASSET="houfeng-agent_${AGENT_VERSION}_linux_${OTHER_ARCH}"
  OTHER_SUM="$(awk -v asset="$OTHER_ASSET" '$2 == asset { sum = $1; n++ } END { if (n != 1) exit 1; print sum }' "${TMPDIR}/sha256sums.txt" || true)"
  [ -n "$OTHER_SUM" ] || fail "signed manifest does not identify ${OTHER_ASSET}"
  "$DETECTOR_JQ" -e --arg version "$AGENT_VERSION" --arg arch "$ASSET_ARCH" --arg digest "$EXPECTED_SUM" --arg other "$OTHER_ARCH" --arg other_digest "$OTHER_SUM" --argjson size "$ASSET_SIZE" '
    .version == $version and .revision == 2 and .queue_format == 2 and
    (.assets | keys == ["amd64", "arm64"]) and .compatibility == 1 and .min_updater == 1 and
    .assets[$arch].sha256 == $digest and .assets[$arch].size == $size and
    .assets[$other].sha256 == $other_digest and
    (.assets[$other].size | type == "number" and . > 0 and . <= 134217728 and floor == .)
  ' "${TMPDIR}/agent-upgrade.json" >/dev/null || fail "signed upgrade metadata is incompatible or does not describe the agent"
if [ "$RECORDED_TRANSACTION" != 0 ]; then
  [ "$EXPECTED_SUM" = "$saved_target_sum" ] && [ "$UPDATER_SUM" = "$saved_updater_sum" ] || fail "recorded release digest does not match signed manifest"
  if [ -e /usr/local/bin/houfeng-agent-updater ] || [ -L /usr/local/bin/houfeng-agent-updater ]; then
    [ -f /usr/local/bin/houfeng-agent-updater ] && [ ! -L /usr/local/bin/houfeng-agent-updater ] && [ "$(stat -c %u /usr/local/bin/houfeng-agent-updater)" = 0 ] && [ "$((0$(stat -c %a /usr/local/bin/houfeng-agent-updater) & 022))" -eq 0 ] && [ "$UPDATER_SUM" = "$($SHA256 /usr/local/bin/houfeng-agent-updater | awk '{print $1}')" ] || fail "interrupted helper does not match its signed release"
  fi
  if [ "$RECORDED_TRANSACTION" = fresh ]; then
    [ -f /usr/local/bin/houfeng-agent ] && [ ! -L /usr/local/bin/houfeng-agent ] && [ "$EXPECTED_SUM" = "$($SHA256 /usr/local/bin/houfeng-agent | awk '{print $1}')" ] || fail "interrupted agent does not match its signed release"
  fi
fi
fi
SOURCE_CAPABLE=0
if [ "$ENABLE_ONLINE_UPGRADES" = "1" ] || [ "$EXISTING_ONLINE_UPGRADES" = "1" ]; then
  chmod 0755 "${TMPDIR}/${UPDATER_ASSET}"
  if "${TMPDIR}/${UPDATER_ASSET}" release-source-capable >/dev/null 2>&1; then
    SOURCE_CAPABLE=1
  elif [ "$RELEASE_SOURCE" != direct ] || [ "$SOURCE_EXPLICIT" = 1 ]; then
    if [ "$RECORDED_TRANSACTION" != 0 ] || [ "$LEGACY_RECORDED_TRANSACTION" = 1 ]; then
      info "recorded helper does not support release sources; prepare online upgrades again after this transaction completes"
    else
      fail "verified updater does not support the selected release source; prepare with a newer updater"
    fi
  fi
fi
if [ "$READ_UPGRADE_SETUP_STDIN" = "1" ]; then
  chmod 0755 "${TMPDIR}/${UPDATER_ASSET}"
  if [ "$EXISTING_ONLINE_UPGRADES" = "1" ]; then
    "${TMPDIR}/${UPDATER_ASSET}" check-center-url --center-from-agent-config || fail "invalid HTTPS Center URL"
  else
    "${TMPDIR}/${UPDATER_ASSET}" check-center-url --center-url "$SERVER_URL" || fail "invalid HTTPS Center URL"
  fi
fi
if [ "$READ_UPGRADE_SETUP_STDIN" = "1" ] && [ "$EXISTING_ONLINE_UPGRADES" = "0" ] && [ "$MINISIGN_PENDING_INSTALL" = "1" ]; then
  install -o root -g root -m 0755 "${TMPDIR}/minisign-linux/${MINISIGN_ARCH}/minisign" /usr/local/bin/minisign
  MINISIGN_PENDING_INSTALL=0
fi

AGENT_WAITS_REMAINING=29

verify_agent_once() {
  NEW_PID="$(systemctl show --property=MainPID --value houfeng-agent.service)" || return 1
  case "$NEW_PID" in ''|*[!0-9]*) return 1 ;; esac
  case "$NEW_PID" in *[1-9]*) ;; *) return 1 ;; esac
  [ "$1" = "$($SHA256 "/proc/${NEW_PID}/exe" 2>/dev/null | awk '{print $1}')" ] || return 1
  new_inode="$(stat -Lc '%d:%i' "/proc/${NEW_PID}/exe" 2>/dev/null)" || return 1
  installed_inode="$(stat -c '%d:%i' /usr/local/bin/houfeng-agent 2>/dev/null)" || return 1
  [ -n "$new_inode" ] && [ "$new_inode" = "$installed_inode" ] || return 1
  agent_process_active "$NEW_PID"
}

agent_process_active() {
  agent_state="$(systemctl show --property=MainPID --property=ActiveState houfeng-agent.service)" || return 1
  printf '%s\n' "$agent_state" | awk -F= -v pid="$1" '
    $1 == "MainPID" { p++; if ($2 != pid) bad = 1 }
    $1 == "ActiveState" { a++; if ($2 != "active") bad = 1 }
    END { exit !(p == 1 && a == 1 && !bad) }
  '
}

wait_for_agent() {
  while :; do
    if verify_agent_once "$1"; then return 0; fi
    [ "$AGENT_WAITS_REMAINING" -gt 0 ] || return 1
    sleep 1 || return 1
    AGENT_WAITS_REMAINING=$((AGENT_WAITS_REMAINING - 1))
  done
}

if [ "$EXISTING_ONLINE_UPGRADES" = "1" ]; then
  for required_cmd in systemd-run flock stat sync wc; do
    command -v "$required_cmd" >/dev/null 2>&1 || fail "$required_cmd is required for retrofit"
  done
  # An executable staged under this trusted directory is traversable by the
  # unprivileged account, but cannot be replaced by it after verification.
  for parent in /usr /usr/local /usr/local/bin /var /var/lib /run; do
    [ -d "$parent" ] && [ ! -L "$parent" ] || fail "untrusted retrofit directory: $parent"
    owner="$(stat -c %u "$parent")"
    mode="$(stat -c %a "$parent")"
    [ "$owner" = "0" ] && [ "$((0$mode & 022))" -eq 0 ] || fail "untrusted retrofit directory: $parent"
  done
  if [ "$READ_UPGRADE_SETUP_STDIN" = "1" ]; then
    [ -f /etc/houfeng-agent/agent.env ] || fail "existing agent configuration is missing"
    RETROFIT_CANDIDATE="$(mktemp /usr/local/bin/.houfeng-agent-candidate.XXXXXX)"
    install -o root -g root -m 0755 "${TMPDIR}/${ASSET}" "$RETROFIT_CANDIDATE"
    [ "$EXPECTED_SUM" = "$($SHA256 "$RETROFIT_CANDIDATE" | awk '{print $1}')" ] || fail "candidate changed before local authority check"
    LOCAL_AUTHORITY="$(systemd-run --quiet --wait --pipe --collect --service-type=exec --uid=houfeng-agent --property=EnvironmentFile=/etc/houfeng-agent/agent.env --property=NoNewPrivileges=yes "$RETROFIT_CANDIDATE" upgrade-local-authority)" || fail "cannot read local agent authority"
    printf '%s\n' "$LOCAL_AUTHORITY" | "$DETECTOR_JQ" -e --arg instance "$UPGRADE_EXPECTED_INSTANCE" --arg session "$UPGRADE_EXPECTED_SESSION" --arg producer "$UPGRADE_EXPECTED_PRODUCER" '
      .instance_id == $instance and .session_id == $session and .producer_id == $producer
    ' >/dev/null || fail "local agent instance does not match this setup command (instance, session or producer differs)"
    LOCAL_AUTHORITY=""
    if [ "$MINISIGN_PENDING_INSTALL" = "1" ]; then
      install -o root -g root -m 0755 "${TMPDIR}/minisign-linux/${MINISIGN_ARCH}/minisign" /usr/local/bin/minisign
      MINISIGN_PENDING_INSTALL=0
      info "minisign installed to /usr/local/bin/minisign"
    fi
  fi
  if [ "$READ_UPGRADE_SETUP_STDIN" = "1" ] && [ -f /etc/houfeng-agent-updater/config.json ] && [ -f /usr/local/bin/houfeng-agent-updater ]; then
    [ -f /usr/local/bin/houfeng-agent-updater ] && [ ! -L /usr/local/bin/houfeng-agent-updater ] || fail "existing updater binary is missing or ambiguous"
    helper_owner="$(stat -c %u /usr/local/bin/houfeng-agent-updater)"
    helper_mode="$(stat -c %a /usr/local/bin/houfeng-agent-updater)"
    [ "$helper_owner" = 0 ] && [ "$((0$helper_mode & 022))" -eq 0 ] || fail "untrusted existing updater binary"
    "${TMPDIR}/${UPDATER_ASSET}" check-setup --release-repo "$RELEASE_REPO" --version "$AGENT_VERSION" --asset-sha256 "$EXPECTED_SUM" --retain-pin || fail "existing updater does not match this setup"
    EXISTING_CENTER_PIN="$("$DETECTOR_JQ" -r 'if (.center_origin // "") == "" then .center_key else "" end' /etc/houfeng-agent-updater/config.json)" || fail "invalid updater configuration"
    if systemctl is-active --quiet houfeng-agent-updater.service; then
      RESTART_UPDATER=1
      systemctl stop houfeng-agent-updater.service || fail "could not stop updater"
    fi
    [ ! -L /var/lib/houfeng-agent-updater.lock ] || fail "untrusted updater lock"
    exec 8>/var/lib/houfeng-agent-updater.lock
    flock -n 8 || fail "updater state is busy"
    "${TMPDIR}/${UPDATER_ASSET}" check-setup --release-repo "$RELEASE_REPO" --version "$AGENT_VERSION" --asset-sha256 "$EXPECTED_SUM" --retain-pin || fail "updater changed during setup"
    publish_online_updater
    persist_release_source
    flock -u 8
    exec 8>&-
    if [ ! -f /etc/systemd/system/houfeng-agent-updater.service ] || [ ! -f /etc/systemd/system/houfeng-agent-updater-recover.service ] || [ ! -f /etc/systemd/system/houfeng-agent.service.d/online-upgrade.conf ]; then
      install_online_updater
    fi
    systemctl daemon-reload || fail "could not reload updater units"
    systemctl enable houfeng-agent-updater || fail "could not enable updater"
    systemctl is-active --quiet houfeng-agent || systemctl start houfeng-agent || fail "agent could not start"
    systemctl start houfeng-agent-updater || fail "updater could not start"
    RESTART_UPDATER=0
    printf '%s\n' "$UPGRADE_SETUP_GRANT" | /usr/local/bin/houfeng-agent-updater setup || fail "could not queue upgrade setup grant"
    UPGRADE_SETUP_GRANT=""
    info "upgrade setup queued for the existing helper"
    exit 0
  fi
  # A regenerated command may see the already-running target and omit the
  # original source version. Recover it only from a trusted transaction whose
  # target is the independently verified installed release.
  if [ "$READ_UPGRADE_SETUP_STDIN" = "1" ] && [ -z "$UPGRADE_FROM_VERSION" ] && [ -d "$RETROFIT_BACKUP_DIR" ] && [ -f "$RETROFIT_BACKUP_DIR/versions" ]; then
    [ ! -L "$RETROFIT_BACKUP_DIR" ] && [ "$(stat -c %u "$RETROFIT_BACKUP_DIR")" = 0 ] && [ "$((0$(stat -c %a "$RETROFIT_BACKUP_DIR") & 022))" -eq 0 ] || fail "untrusted retrofit backup"
    saved_versions="$RETROFIT_BACKUP_DIR/versions"
    [ ! -L "$saved_versions" ] && [ "$(stat -c %u "$saved_versions")" = 0 ] && [ "$((0$(stat -c %a "$saved_versions") & 022))" -eq 0 ] || fail "untrusted retrofit backup file"
    saved_source="$(awk 'NR == 1 {print; exit}' "$saved_versions")"
    saved_target="$(awk 'NR == 3 {print; exit}' "$saved_versions")"
    saved_target_sum="$(awk 'NR == 4 {print; exit}' "$saved_versions")"
    if [ "$saved_target" = "$AGENT_VERSION" ] && [ "$saved_target_sum" = "$EXPECTED_SUM" ] && [ -f /usr/local/bin/houfeng-agent ] && [ ! -L /usr/local/bin/houfeng-agent ] && [ "$EXPECTED_SUM" = "$($SHA256 /usr/local/bin/houfeng-agent | awk '{print $1}')" ]; then
      case "$saved_source" in
        v1.27.4|v1.27.5|v1.28.0|v1.28.1|v1.28.2|v1.28.3|v1.29.0|v1.29.1) UPGRADE_FROM_VERSION="$saved_source" ;;
        "$AGENT_VERSION") ;;
        *) fail "unsupported recorded retrofit source" ;;
      esac
    fi
  fi
  OLD_SUM="$EXPECTED_SUM"
  if [ -n "$UPGRADE_FROM_VERSION" ]; then
    OLD_ASSET="houfeng-agent_${UPGRADE_FROM_VERSION}_linux_${ASSET_ARCH}"
    OLD_BASE_URL="https://github.com/${RELEASE_REPO}/releases/download/${UPGRADE_FROM_VERSION}"
    download "${OLD_BASE_URL}/sha256sums.txt" "${TMPDIR}/old-sha256sums.txt"
    download "${OLD_BASE_URL}/sha256sums.txt.minisig" "${TMPDIR}/old-sha256sums.txt.minisig"
    minisign -Vm "${TMPDIR}/old-sha256sums.txt" -P "$HOUFENG_CHECKSUM_MINISIGN_PUBLIC_KEY" -x "${TMPDIR}/old-sha256sums.txt.minisig"
    OLD_SUM="$(awk -v asset="$OLD_ASSET" '$2 == asset { sum = $1; n++ } END { if (n != 1) exit 1; print sum }' "${TMPDIR}/old-sha256sums.txt" || true)"
    [ -n "$OLD_SUM" ] || fail "old signed manifest does not identify the existing agent"
  fi
  if [ "$RECORDED_TRANSACTION" = retrofit ]; then
    [ "$OLD_SUM" = "$saved_old_sum" ] || fail "recorded source digest does not match signed manifest"
  fi
  RESUMED_BACKUP=0
  STARTED_SOURCE=0
  if [ "$READ_UPGRADE_SETUP_STDIN" = "1" ] && [ -d "$RETROFIT_BACKUP_DIR" ]; then
    [ ! -L "$RETROFIT_BACKUP_DIR" ] && [ "$(stat -c %u "$RETROFIT_BACKUP_DIR")" = 0 ] && [ "$((0$(stat -c %a "$RETROFIT_BACKUP_DIR") & 022))" -eq 0 ] || fail "untrusted retrofit backup"
    for saved in "$RETROFIT_BACKUP_DIR/previous-agent" "$RETROFIT_BACKUP_DIR/versions"; do
      [ -f "$saved" ] && [ ! -L "$saved" ] && [ "$(stat -c %u "$saved")" = 0 ] && [ "$((0$(stat -c %a "$saved") & 022))" -eq 0 ] || fail "untrusted retrofit backup file"
    done
    expected_backup="$(printf '%s\n%s\n%s\n%s\n' "${UPGRADE_FROM_VERSION:-$AGENT_VERSION}" "$OLD_SUM" "$AGENT_VERSION" "$EXPECTED_SUM")"
    recorded_backup="$(cat "$RETROFIT_BACKUP_DIR/versions")"
    expected_transaction="$(printf '%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n' "${UPGRADE_FROM_VERSION:-$AGENT_VERSION}" "$OLD_SUM" "$AGENT_VERSION" "$EXPECTED_SUM" "$RELEASE_REPO" "$UPDATER_SUM" "$UPGRADE_EXPECTED_INSTANCE" "$UPGRADE_EXPECTED_SESSION" "$UPGRADE_EXPECTED_PRODUCER")"
    expected_transaction_with_updater="$(printf '%s\n%s' "$expected_transaction" "$UPGRADE_UPDATER_VERSION")"
    [ "$recorded_backup" = "$expected_backup" ] || { [ "$recorded_backup" = "$expected_transaction" ] && [ "$UPGRADE_UPDATER_VERSION" = "$AGENT_VERSION" ]; } || [ "$recorded_backup" = "$expected_transaction_with_updater" ] || fail "retrofit backup does not match this command"
    [ "$OLD_SUM" = "$($SHA256 "$RETROFIT_BACKUP_DIR/previous-agent" | awk '{print $1}')" ] || fail "retrofit backup digest mismatch"
    [ -f /usr/local/bin/houfeng-agent ] && [ ! -L /usr/local/bin/houfeng-agent ] || fail "existing agent binary is missing or ambiguous"
    current_sum="$($SHA256 /usr/local/bin/houfeng-agent | awk '{print $1}')"
    [ "$current_sum" = "$OLD_SUM" ] || [ "$current_sum" = "$EXPECTED_SUM" ] || fail "interrupted retrofit binary is ambiguous"
    if [ "$current_sum" = "$EXPECTED_SUM" ]; then
      if [ "$recorded_backup" = "$expected_backup" ] && [ -e /usr/local/bin/houfeng-agent-updater ]; then
        [ -f /usr/local/bin/houfeng-agent-updater ] && [ ! -L /usr/local/bin/houfeng-agent-updater ] && [ "$(stat -c %u /usr/local/bin/houfeng-agent-updater)" = 0 ] && [ "$((0$(stat -c %a /usr/local/bin/houfeng-agent-updater) & 022))" -eq 0 ] && [ "$UPDATER_SUM" = "$($SHA256 /usr/local/bin/houfeng-agent-updater | awk '{print $1}')" ] || fail "legacy interrupted helper does not match the signed release"
      fi
      [ ! -e /var/lib/houfeng-agent-updater-decommission.json ] && [ ! -e /usr/local/bin/houfeng-agent-updater-decommission ] || fail "interrupted decommission requires its own recovery"
      systemctl is-active --quiet houfeng-agent-updater.service && fail "updater is active with incomplete configuration"
      RESUMED_TARGET_PID=""
      if systemctl is-active --quiet houfeng-agent; then
        verify_agent_once "$EXPECTED_SUM" || fail "running agent does not match the recorded target"
        RESUMED_TARGET_PID="$NEW_PID"
      fi
      start_resumed_target_if_needed() {
        if ! systemctl is-active --quiet houfeng-agent; then
          systemctl start houfeng-agent || fail "agent could not start"
          wait_for_agent "$EXPECTED_SUM" || fail "started agent did not verify as the recorded target"
          RESUMED_TARGET_PID="$NEW_PID"
        elif [ -z "$RESUMED_TARGET_PID" ] || ! agent_process_active "$RESUMED_TARGET_PID"; then
          verify_agent_once "$EXPECTED_SUM" || fail "running agent does not match the recorded target"
          RESUMED_TARGET_PID="$NEW_PID"
        fi
      }
      if [ -f /etc/systemd/system/houfeng-agent.service.d/online-upgrade.conf ]; then
        install_online_updater
        start_resumed_target_if_needed
      else
        start_resumed_target_if_needed
        install_online_updater
        if ! agent_process_active "$RESUMED_TARGET_PID"; then
          verify_agent_once "$EXPECTED_SUM" || fail "running agent does not match the recorded target"
        fi
      fi
      printf '%s\n' "$UPGRADE_SETUP_GRANT" | /usr/local/bin/houfeng-agent-updater setup || fail "could not queue upgrade setup grant"
      UPGRADE_SETUP_GRANT=""
      info "upgrade setup resumed for the existing helper"
      exit 0
    fi
    if [ "$current_sum" != "$OLD_SUM" ]; then
      systemctl stop houfeng-agent || fail "could not stop interrupted agent"
      restore_file="$(mktemp /usr/local/bin/.houfeng-agent-restore.XXXXXX)"
      install -o root -g root -m 0755 "$RETROFIT_BACKUP_DIR/previous-agent" "$restore_file"
      sync -f "$restore_file" && mv -f "$restore_file" /usr/local/bin/houfeng-agent && sync -f /usr/local/bin || fail "could not restore verified previous agent"
    fi
    if ! systemctl is-active --quiet houfeng-agent; then
      systemctl start houfeng-agent || fail "could not restart verified previous agent"
      STARTED_SOURCE=1
    fi
    RESUMED_BACKUP=1
  fi
  for occupied in /etc/houfeng-agent-updater /var/lib/houfeng-agent-updater /var/lib/houfeng-agent-updater-decommission.json /usr/local/bin/houfeng-agent-updater /usr/local/bin/houfeng-agent-updater-decommission /etc/systemd/system/houfeng-agent-updater.service /etc/systemd/system/houfeng-agent-updater-recover.service /etc/systemd/system/houfeng-agent.service.d/online-upgrade.conf; do
    [ ! -e "$occupied" ] && [ ! -L "$occupied" ] || fail "existing or interrupted updater state requires manual recovery: $occupied"
  done
  [ "$RESUMED_BACKUP" = "1" ] || { [ ! -e "$RETROFIT_BACKUP_DIR" ] && [ ! -L "$RETROFIT_BACKUP_DIR" ]; } || fail "existing or interrupted retrofit backup requires manual recovery"
  [ -f /usr/local/bin/houfeng-agent ] && [ ! -L /usr/local/bin/houfeng-agent ] || fail "existing agent binary is missing or ambiguous"
  [ -f /etc/houfeng-agent/agent.env ] || fail "existing agent configuration is missing"
  [ "$OLD_SUM" = "$($SHA256 /usr/local/bin/houfeng-agent | awk '{print $1}')" ] || fail "installed agent does not match the signed existing version"
  if [ "$STARTED_SOURCE" = "1" ]; then
    wait_for_agent "$OLD_SUM" || fail "started agent did not verify as the signed existing version"
  else
    verify_agent_once "$OLD_SUM" || fail "running agent does not match the signed existing version"
  fi
  AGENT_PID="$NEW_PID"
  if [ -z "$RETROFIT_CANDIDATE" ]; then
    RETROFIT_CANDIDATE="$(mktemp /usr/local/bin/.houfeng-agent-candidate.XXXXXX)"
    install -o root -g root -m 0755 "${TMPDIR}/${ASSET}" "$RETROFIT_CANDIDATE"
  fi
  [ "$EXPECTED_SUM" = "$($SHA256 "$RETROFIT_CANDIDATE" | awk '{print $1}')" ] || fail "candidate changed before local check"
  systemd-run --quiet --wait --pipe --collect --service-type=exec --uid=houfeng-agent --property=EnvironmentFile=/etc/houfeng-agent/agent.env --property=NoNewPrivileges=yes "$RETROFIT_CANDIDATE" upgrade-local-check || fail "candidate cannot read the existing v2 session and queue"
  [ "$(systemctl show --property=MainPID --value houfeng-agent.service)" = "$AGENT_PID" ] || fail "existing agent changed during local check"
  if [ "$RESUMED_BACKUP" = "0" ]; then
    mkdir -m 0700 "$RETROFIT_BACKUP_DIR"
    install -o root -g root -m 0500 /usr/local/bin/houfeng-agent "$RETROFIT_BACKUP_DIR/previous-agent"
  fi
  [ "$OLD_SUM" = "$($SHA256 "$RETROFIT_BACKUP_DIR/previous-agent" | awk '{print $1}')" ] || fail "rollback image does not match signed existing version"
  if [ "$READ_UPGRADE_SETUP_STDIN" = "1" ]; then
    printf '%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n' "${UPGRADE_FROM_VERSION:-$AGENT_VERSION}" "$OLD_SUM" "$AGENT_VERSION" "$EXPECTED_SUM" "$RELEASE_REPO" "$UPDATER_SUM" "$UPGRADE_EXPECTED_INSTANCE" "$UPGRADE_EXPECTED_SESSION" "$UPGRADE_EXPECTED_PRODUCER" "$UPGRADE_UPDATER_VERSION" > "$RETROFIT_BACKUP_DIR/versions"
  else
    printf '%s\n%s\n%s\n%s\n' "${UPGRADE_FROM_VERSION:-$AGENT_VERSION}" "$OLD_SUM" "$AGENT_VERSION" "$EXPECTED_SUM" > "$RETROFIT_BACKUP_DIR/versions"
  fi
  sync -f "$RETROFIT_BACKUP_DIR/previous-agent"
  sync -f "$RETROFIT_BACKUP_DIR/versions"
  sync -f "$RETROFIT_BACKUP_DIR"
  sync -f /var/lib
  RETROFIT_ACTIVE=1
  RETROFIT_STOP_ATTEMPTED=1
  systemctl stop houfeng-agent || fail "could not stop existing agent"
  [ "$OLD_SUM" = "$($SHA256 /usr/local/bin/houfeng-agent | awk '{print $1}')" ] || fail "existing binary changed before cutover"
  [ "$EXPECTED_SUM" = "$($SHA256 "$RETROFIT_CANDIDATE" | awk '{print $1}')" ] || fail "candidate changed before cutover"
  sync -f "$RETROFIT_CANDIDATE"
  mv -f "$RETROFIT_CANDIDATE" /usr/local/bin/houfeng-agent
  RETROFIT_CANDIDATE=""
  sync -f /usr/local/bin
  systemctl start "houfeng-agent"
  wait_for_agent "$EXPECTED_SUM" || fail "upgraded agent did not start with the signed candidate"
  RETROFIT_ACTIVE=0
  install_online_updater
  if [ "$READ_UPGRADE_SETUP_STDIN" = "1" ]; then
    printf '%s\n' "$UPGRADE_SETUP_GRANT" | /usr/local/bin/houfeng-agent-updater setup || fail "could not queue upgrade setup grant"
    UPGRADE_SETUP_GRANT=""
  fi
  info "online upgrades enabled; verified previous agent retained at $RETROFIT_BACKUP_DIR/previous-agent"
  exit 0
fi

# A root-owned transaction record binds retries to the verified release and Center.
if [ "$ENABLE_ONLINE_UPGRADES" = "1" ]; then
  for required_cmd in stat sync; do command -v "$required_cmd" >/dev/null 2>&1 || fail "$required_cmd is required"; done
  [ -d /var/lib ] && [ ! -L /var/lib ] && [ "$(stat -c %u /var/lib)" = 0 ] && [ "$((0$(stat -c %a /var/lib) & 022))" -eq 0 ] || fail "untrusted installation record parent"
  [ ! -e /var/lib/houfeng-agent-updater-decommission.json ] && [ ! -e /usr/local/bin/houfeng-agent-updater-decommission ] || fail "interrupted decommission requires its own recovery"
  install_record="$(printf 'fresh\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n' "$RELEASE_REPO" "$AGENT_VERSION" "$EXPECTED_SUM" "$UPDATER_SUM" "$SERVER_URL" "$UPGRADE_CENTER_KEY" "$UPGRADE_UPDATER_VERSION")"
  if [ -e "$RETROFIT_BACKUP_DIR" ] || [ -L "$RETROFIT_BACKUP_DIR" ]; then
    [ -d "$RETROFIT_BACKUP_DIR" ] && [ ! -L "$RETROFIT_BACKUP_DIR" ] && [ "$(stat -c %u "$RETROFIT_BACKUP_DIR")" = 0 ] && [ "$((0$(stat -c %a "$RETROFIT_BACKUP_DIR") & 022))" -eq 0 ] || fail "untrusted installation record"
    [ -f "$RETROFIT_BACKUP_DIR/versions" ] && [ ! -L "$RETROFIT_BACKUP_DIR/versions" ] && [ "$(stat -c %u "$RETROFIT_BACKUP_DIR/versions")" = 0 ] && [ "$((0$(stat -c %a "$RETROFIT_BACKUP_DIR/versions") & 022))" -eq 0 ] || fail "untrusted installation record"
    if [ ! -f /etc/houfeng-agent-updater/config.json ]; then
      legacy_install_record="$(printf 'fresh\n%s\n%s\n%s\n%s\n%s\n%s\n' "$RELEASE_REPO" "$AGENT_VERSION" "$EXPECTED_SUM" "$UPDATER_SUM" "$SERVER_URL" "$UPGRADE_CENTER_KEY")"
      [ "$(cat "$RETROFIT_BACKUP_DIR/versions")" = "$install_record" ] || { [ "$UPGRADE_UPDATER_VERSION" = "$AGENT_VERSION" ] && [ "$(cat "$RETROFIT_BACKUP_DIR/versions")" = "$legacy_install_record" ]; } || fail "installation record does not match this command"
    fi
  elif [ "$MANAGED_RETRY" = "1" ] && [ ! -f /etc/houfeng-agent-updater/config.json ]; then
    fail "interrupted installation lacks a verified record"
  fi
  if [ -f /etc/houfeng-agent-updater/config.json ]; then
    # Preserve the existing managed baseline even when Center now offers a
    # newer release. Verify the installed version against its own signed
    # manifest before changing credentials or publishing the helper.
    INSTALLED_VERSION="$("${TMPDIR}/${UPDATER_ASSET}" installed-version)" || fail "existing updater baseline is unavailable"
    printf '%s\n' "$INSTALLED_VERSION" | grep -Eq '^v(0|[1-9][0-9]{0,9})\.(0|[1-9][0-9]{0,9})\.(0|[1-9][0-9]{0,9})$' || fail "existing updater baseline is not a stable release"
    INSTALLED_ASSET="houfeng-agent_${INSTALLED_VERSION}_linux_${ASSET_ARCH}"
    INSTALLED_BASE_URL="https://github.com/${RELEASE_REPO}/releases/download/${INSTALLED_VERSION}"
    download "${INSTALLED_BASE_URL}/sha256sums.txt" "${TMPDIR}/installed-sha256sums.txt"
    download "${INSTALLED_BASE_URL}/sha256sums.txt.minisig" "${TMPDIR}/installed-sha256sums.txt.minisig"
    minisign -Vm "${TMPDIR}/installed-sha256sums.txt" -P "$HOUFENG_CHECKSUM_MINISIGN_PUBLIC_KEY" -x "${TMPDIR}/installed-sha256sums.txt.minisig"
    INSTALLED_SUM="$(awk -v asset="$INSTALLED_ASSET" '$2 == asset { sum = $1; n++ } END { if (n != 1) exit 1; print sum }' "${TMPDIR}/installed-sha256sums.txt" || true)"
    [ -n "$INSTALLED_SUM" ] || fail "installed signed manifest does not identify the existing agent"
    AGENT_VERSION="$INSTALLED_VERSION"
    EXPECTED_SUM="$INSTALLED_SUM"
    MANAGED_BASELINE=1
    [ -f /etc/houfeng-agent/agent.env ] && grep -Fx "HOUFENG_AGENT_SERVER_URL=${SERVER_URL}" /etc/houfeng-agent/agent.env >/dev/null || fail "existing Agent Center differs"
    "${TMPDIR}/${UPDATER_ASSET}" check-setup --release-repo "$RELEASE_REPO" --version "$AGENT_VERSION" --asset-sha256 "$EXPECTED_SUM" --center-key "$UPGRADE_CENTER_KEY" $RETAIN_PIN_FLAG || fail "existing updater does not match this setup"
    EXISTING_CENTER_PIN="$("$DETECTOR_JQ" -r 'if (.center_origin // "") == "" then .center_key else "" end' /etc/houfeng-agent-updater/config.json)" || fail "invalid updater configuration"
    if systemctl is-active --quiet houfeng-agent-updater.service; then
      RESTART_UPDATER=1
      systemctl stop houfeng-agent-updater.service || fail "could not stop updater"
    fi
  fi
  [ ! -L /var/lib/houfeng-agent-updater.lock ] || fail "untrusted updater lock"
  exec 8>/var/lib/houfeng-agent-updater.lock
  flock -n 8 || fail "updater state is busy"
  if [ -f /etc/houfeng-agent-updater/config.json ]; then
    "${TMPDIR}/${UPDATER_ASSET}" check-setup --release-repo "$RELEASE_REPO" --version "$AGENT_VERSION" --asset-sha256 "$EXPECTED_SUM" --center-key "$UPGRADE_CENTER_KEY" $RETAIN_PIN_FLAG || fail "updater changed during setup"
    publish_online_updater
    persist_release_source
  fi
  # A fresh managed record is active as soon as it is renamed into place.
  # Publish the verified Agent first so every recorded retry sees its target.
  if [ "$READ_UPGRADE_SETUP_STDIN" = "1" ] && [ ! -f /etc/houfeng-agent-updater/config.json ]; then
    if [ "$RECORDED_TRANSACTION" != fresh ]; then
      if [ "$REENROLL" = "1" ] && systemctl is-active --quiet houfeng-agent; then
        RESTART_AGENT=1
        systemctl stop houfeng-agent || fail "could not stop agent for reenrollment"
      fi
      STAGED_AGENT="$(mktemp /usr/local/bin/.houfeng-agent-install.XXXXXX)"
      install -o root -g root -m 0755 "${TMPDIR}/${ASSET}" "$STAGED_AGENT"
      [ "$EXPECTED_SUM" = "$($SHA256 "$STAGED_AGENT" | awk '{print $1}')" ] || fail "agent changed before publication"
      sync -f "$STAGED_AGENT" && mv -f "$STAGED_AGENT" /usr/local/bin/houfeng-agent && sync -f /usr/local/bin || fail "could not publish verified agent"
      STAGED_AGENT=""
    fi
    FRESH_AGENT_PUBLISHED=1
  fi
  if [ ! -e "$RETROFIT_BACKUP_DIR" ]; then
    TEMP_INSTALL_RECORD="$(mktemp -d /var/lib/.houfeng-agent-install.XXXXXX)"
    printf '%s\n' "$install_record" > "$TEMP_INSTALL_RECORD/versions"
    sync -f "$TEMP_INSTALL_RECORD/versions" && sync -f "$TEMP_INSTALL_RECORD" && mv "$TEMP_INSTALL_RECORD" "$RETROFIT_BACKUP_DIR" && sync -f /var/lib || fail "could not persist installation record"
    TEMP_INSTALL_RECORD=""
  fi
fi

# Stop before replacing the credential inode. An old process must not overwrite
# the new bootstrap token, and systemd must bind the new writable token inode.
if [ "$REENROLL" = "1" ] && systemctl is-active --quiet houfeng-agent; then
  RESTART_AGENT=1
  systemctl stop houfeng-agent
fi

if ! getent group houfeng-agent >/dev/null 2>&1; then
  groupadd --system houfeng-agent
fi
if ! getent passwd houfeng-agent >/dev/null 2>&1; then
  useradd --system --gid houfeng-agent --home-dir /var/lib/houfeng-agent --shell /usr/sbin/nologin houfeng-agent
fi

install -d -o root -g houfeng-agent -m 0750 /etc/houfeng-agent
install -d -o houfeng-agent -g houfeng-agent -m 0750 /var/lib/houfeng-agent
if [ "${MANAGED_BASELINE:-0}" != "1" ] && [ "$FRESH_AGENT_PUBLISHED" != "1" ]; then
  install -o root -g root -m 0755 "${TMPDIR}/${ASSET}" /usr/local/bin/houfeng-agent
fi

cat > /etc/houfeng-agent/agent.env <<EOF_ENV
HOUFENG_AGENT_SERVER_URL=${SERVER_URL}
HOUFENG_AGENT_TOKEN_FILE=/etc/houfeng-agent/token
HOUFENG_AGENT_BUFFER_FILE=/var/lib/houfeng-agent/sync-buffer.json
HOUFENG_AGENT_BUFFER_MAX_ENTRIES=4096
HOUFENG_AGENT_BUFFER_MAX_AGE=72h
HOUFENG_AGENT_BUFFER_MAX_BYTES=8388608
EOF_ENV
chown root:houfeng-agent /etc/houfeng-agent/agent.env
chmod 0640 /etc/houfeng-agent/agent.env

if [ "$REENROLL" != "1" ] && [ -f /etc/houfeng-agent/token ] && grep -Eq '"(monitoring_instance_id|node_id)"' /etc/houfeng-agent/token 2>/dev/null && grep -q '"sync_token"' /etc/houfeng-agent/token 2>/dev/null; then
  info "preserving existing post-enrollment token file"
  chown houfeng-agent:houfeng-agent /etc/houfeng-agent/token
  chmod 0600 /etc/houfeng-agent/token
else
  umask 077
  TEMP_TOKEN="$(mktemp /etc/houfeng-agent/token.XXXXXX)"
  printf '%s' "$ENROLLMENT_TOKEN" > "$TEMP_TOKEN"
  chown houfeng-agent:houfeng-agent "$TEMP_TOKEN"
  chmod 0600 "$TEMP_TOKEN"
  mv -f "$TEMP_TOKEN" /etc/houfeng-agent/token
  TEMP_TOKEN=""
fi

cat > /etc/systemd/system/houfeng-agent.service <<'EOF_UNIT'
[Unit]
Description=Houfeng Fleet Control Plane agent
Documentation=file:/opt/houfeng/docs/deploy/local-and-systemd.md
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=houfeng-agent
Group=houfeng-agent
EnvironmentFile=/etc/houfeng-agent/agent.env
ExecStart=/usr/local/bin/houfeng-agent
Restart=always
RestartSec=10s
StateDirectory=houfeng-agent
ReadWritePaths=/var/lib/houfeng-agent /etc/houfeng-agent/token
NoNewPrivileges=true
PrivateTmp=true
ProtectHome=true
ProtectSystem=full

[Install]
WantedBy=multi-user.target
EOF_UNIT
chmod 0644 /etc/systemd/system/houfeng-agent.service
if [ "$ENABLE_ONLINE_UPGRADES" = "1" ]; then
  flock -u 8
  exec 8>&-
fi
if [ "$ENABLE_ONLINE_UPGRADES" = "1" ] && [ -f /etc/systemd/system/houfeng-agent.service.d/online-upgrade.conf ] && { [ ! -f /usr/local/bin/houfeng-agent-updater ] || [ ! -f /etc/systemd/system/houfeng-agent-updater.service ] || [ ! -f /etc/systemd/system/houfeng-agent-updater-recover.service ]; }; then
  install_online_updater
fi

info "installed houfeng-agent binary, config, token file, and systemd unit"
systemctl daemon-reload
systemctl enable houfeng-agent
if systemctl is-active --quiet houfeng-agent; then
  systemctl restart houfeng-agent
  info "houfeng-agent service enabled and restarted"
else
  systemctl start houfeng-agent
  info "houfeng-agent service enabled and started"
fi
RESTART_AGENT=0
if [ "$ENABLE_ONLINE_UPGRADES" = "1" ]; then
  if [ ! -f /etc/houfeng-agent-updater/config.json ] || [ ! -f /usr/local/bin/houfeng-agent-updater ] || [ ! -f /etc/systemd/system/houfeng-agent-updater.service ] || [ ! -f /etc/systemd/system/houfeng-agent-updater-recover.service ] || [ ! -f /etc/systemd/system/houfeng-agent.service.d/online-upgrade.conf ]; then
    install_online_updater
  else
    systemctl daemon-reload || fail "could not reload updater units"
    systemctl enable houfeng-agent-updater || fail "could not enable updater"
    systemctl start houfeng-agent-updater || fail "updater could not start"
  fi
  RESTART_UPDATER=0
fi
if [ "$READ_UPGRADE_SETUP_STDIN" = "1" ]; then
  printf '%s\n' "$UPGRADE_SETUP_GRANT" | /usr/local/bin/houfeng-agent-updater setup || fail "could not queue upgrade setup grant"
  UPGRADE_SETUP_GRANT=""
fi
