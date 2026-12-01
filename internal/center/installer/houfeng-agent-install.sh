#!/bin/sh
set -eu

usage() {
  cat >&2 <<'USAGE'
Usage: sh houfeng-agent-install.sh --version VERSION [--server-url URL (--enrollment-token TOKEN | --enrollment-token-file PATH | --enrollment-token-stdin)] [--release-repo OWNER/REPO] [--insecure-allow-http] [--reenroll] [--install-missing-deps | --no-install-missing-deps] [--enable-online-upgrades | --enable-online-upgrades-existing] [--upgrade-center-key PUBLIC_KEY] [--upgrade-from-version OLD_VERSION]
       sh houfeng-agent-install.sh --disable-online-upgrades

Installs houfeng-agent on Linux systemd hosts. The enrollment token is sensitive
and will be written to /etc/houfeng-agent/token with restrictive permissions.
Prefer --enrollment-token-file or --enrollment-token-stdin. Passing
--enrollment-token can expose the secret through shell history and process list
inspection while the installer is running.

Normal upgrades preserve existing session credentials. --reenroll explicitly
stops the agent and replaces those credentials with the supplied enrollment token.

Online upgrades are opt-in and require the Center's upgrade public key.
--enable-online-upgrades-existing retrofits an already enrolled, compatible
agent without replacing its configuration, credentials, queue, or service unit.
By default its binary must match --version. To replace an older compatible
release, supply its exact version with --upgrade-from-version. Both versions
must have signed release manifests; no enrollment token is used.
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
RELEASE_REPO="xiangnan0811/houfeng"
INSECURE_ALLOW_HTTP=0
INSTALL_MISSING_DEPS=""
REENROLL=0
ENABLE_ONLINE_UPGRADES=0
EXISTING_ONLINE_UPGRADES=0
DISABLE_ONLINE_UPGRADES=0
UPGRADE_CENTER_KEY=""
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
  [ -z "$AGENT_VERSION$SERVER_URL$ENROLLMENT_TOKEN$ENROLLMENT_TOKEN_FILE$UPGRADE_CENTER_KEY$UPGRADE_FROM_VERSION$INSTALL_MISSING_DEPS" ] &&
    [ "$READ_ENROLLMENT_TOKEN_STDIN" = "0" ] && [ "$REENROLL" = "0" ] && [ "$ENABLE_ONLINE_UPGRADES" = "0" ] && [ "$EXISTING_ONLINE_UPGRADES" = "0" ] || fail "--disable-online-upgrades must be run separately"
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
[ "$AGENT_VERSION" != "dev" ] || fail "release version must not be dev; publish a release and regenerate the command"
[ "$ENABLE_ONLINE_UPGRADES" = "0" ] || [ "$EXISTING_ONLINE_UPGRADES" = "0" ] || fail "online upgrade modes are mutually exclusive"
if [ "$ENABLE_ONLINE_UPGRADES" = "1" ] || [ "$EXISTING_ONLINE_UPGRADES" = "1" ]; then
  [ -n "$UPGRADE_CENTER_KEY" ] || fail "--upgrade-center-key is required for online upgrades"
else
  [ -z "$UPGRADE_CENTER_KEY" ] || fail "--upgrade-center-key requires an online upgrade mode"
fi
[ "$EXISTING_ONLINE_UPGRADES" = "0" ] || [ "$REENROLL" = "0" ] || fail "retrofit cannot reenroll"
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
if [ "$EXISTING_ONLINE_UPGRADES" = "0" ]; then
  [ ! -L /var/lib/houfeng-agent-updater.lock ] || fail "untrusted updater lock"
  exec 8>/var/lib/houfeng-agent-updater.lock
  flock -n 8 || fail "updater state is busy"
fi
if [ "$EXISTING_ONLINE_UPGRADES" = "0" ]; then
  for managed_path in /etc/houfeng-agent-updater /var/lib/houfeng-agent-updater /var/lib/houfeng-agent-updater-decommission.json /var/lib/houfeng-agent-retrofit /usr/local/bin/houfeng-agent-updater /usr/local/bin/houfeng-agent-updater-decommission /etc/systemd/system/houfeng-agent-updater.service /etc/systemd/system/houfeng-agent-updater-recover.service /etc/systemd/system/houfeng-agent.service.d/online-upgrade.conf; do
    [ ! -e "$managed_path" ] && [ ! -L "$managed_path" ] || fail "managed or interrupted updater state exists; run this installer with --disable-online-upgrades first, then explicitly reenroll"
  done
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

ASSET="houfeng-agent_${AGENT_VERSION}_linux_${ASSET_ARCH}"
BASE_URL="https://github.com/${RELEASE_REPO}/releases/download/${AGENT_VERSION}"
TMPDIR="$(mktemp -d)"
RETROFIT_ACTIVE=0
RETROFIT_STOP_ATTEMPTED=0
RETROFIT_CANDIDATE=""
RETROFIT_BACKUP_DIR=/var/lib/houfeng-agent-retrofit
cleanup() {
  cleanup_status=$?
  trap - EXIT INT TERM
  set +e
  if [ "$RETROFIT_ACTIVE" = "1" ]; then
    if [ "$RETROFIT_STOP_ATTEMPTED" = "1" ]; then
      if [ ! -f "$RETROFIT_BACKUP_DIR/previous-agent" ] || [ "$OLD_SUM" != "$($SHA256 "$RETROFIT_BACKUP_DIR/previous-agent" | awk '{print $1}')" ]; then
        printf '%s\n' 'houfeng-agent install: rollback image invalid; retained state requires manual recovery' >&2
        cleanup_status=1
      else
        if systemctl stop houfeng-agent; then
          systemctl stop houfeng-agent-updater.service houfeng-agent-updater-recover.service >/dev/null 2>&1 || :
          if systemctl is-active --quiet houfeng-agent-updater.service; then
            printf '%s\n' 'houfeng-agent install: updater still active; retained state requires manual recovery' >&2
            cleanup_status=1
            return "$cleanup_status"
          fi
          if [ -f /var/lib/houfeng-agent-updater/state.json ] && ! "$DETECTOR_JQ" -e --arg version "$AGENT_VERSION" --arg digest "$EXPECTED_SUM" '
            .format_version == 1 and .installed.version == $version and .installed.sha256 == $digest and
            .pending == null and .previous == null and .last == null and .consumed == {}
          ' /var/lib/houfeng-agent-updater/state.json >/dev/null; then
            printf '%s\n' 'houfeng-agent install: updater has changed state; retained state requires manual recovery' >&2
            return 1
          fi
          systemctl disable houfeng-agent-updater.service >/dev/null 2>&1 || :
          rm -f /etc/systemd/system/houfeng-agent.service.d/online-upgrade.conf /etc/systemd/system/houfeng-agent-updater.service /etc/systemd/system/houfeng-agent-updater-recover.service /usr/local/bin/houfeng-agent-updater
          rm -rf /etc/houfeng-agent-updater /var/lib/houfeng-agent-updater
          systemctl daemon-reload || cleanup_status=1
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
  if [ "$DOWNLOADER" = "curl" ]; then
    curl -fsSL "$url" -o "$dest"
  else
    wget -q "$url" -O "$dest"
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

install_online_updater() {
  install -o root -g root -m 0755 "${TMPDIR}/${UPDATER_ASSET}" /usr/local/bin/houfeng-agent-updater
  /usr/local/bin/houfeng-agent-updater init --center-key "$UPGRADE_CENTER_KEY" --release-repo "$RELEASE_REPO" --version "$AGENT_VERSION" --asset-sha256 "$EXPECTED_SUM"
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
  UPDATER_ASSET="houfeng-agent-updater_${AGENT_VERSION}_linux_${ASSET_ARCH}"
  download "${BASE_URL}/${UPDATER_ASSET}" "${TMPDIR}/${UPDATER_ASSET}"
  UPDATER_SUM="$(awk -v asset="$UPDATER_ASSET" '$2 == asset { sum = $1; n++ } END { if (n != 1) exit 1; print sum }' "${TMPDIR}/sha256sums.txt" || true)"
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
fi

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
  for occupied in "$RETROFIT_BACKUP_DIR" /etc/houfeng-agent-updater /var/lib/houfeng-agent-updater /var/lib/houfeng-agent-updater-decommission.json /usr/local/bin/houfeng-agent-updater /usr/local/bin/houfeng-agent-updater-decommission /etc/systemd/system/houfeng-agent-updater.service /etc/systemd/system/houfeng-agent-updater-recover.service /etc/systemd/system/houfeng-agent.service.d/online-upgrade.conf; do
    [ ! -e "$occupied" ] && [ ! -L "$occupied" ] || fail "existing or interrupted updater state requires manual recovery: $occupied"
  done
  [ -f /usr/local/bin/houfeng-agent ] && [ ! -L /usr/local/bin/houfeng-agent ] || fail "existing agent binary is missing or ambiguous"
  [ -f /etc/houfeng-agent/agent.env ] || fail "existing agent configuration is missing"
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
  [ "$OLD_SUM" = "$($SHA256 /usr/local/bin/houfeng-agent | awk '{print $1}')" ] || fail "installed agent does not match the signed existing version"
  systemctl is-active --quiet houfeng-agent || fail "existing agent service must be active for unambiguous retrofit"
  AGENT_PID="$(systemctl show --property=MainPID --value houfeng-agent.service)"
  case "$AGENT_PID" in ''|*[!0-9]*|0) fail "existing agent service has no stable MainPID" ;; esac
  [ "$OLD_SUM" = "$($SHA256 "/proc/${AGENT_PID}/exe" | awk '{print $1}')" ] || fail "running agent does not match the signed existing version"
  running_inode="$(stat -Lc '%d:%i' "/proc/${AGENT_PID}/exe")" || fail "cannot identify running agent inode"
  installed_inode="$(stat -c '%d:%i' /usr/local/bin/houfeng-agent)" || fail "cannot identify installed agent inode"
  [ -n "$running_inode" ] && [ "$running_inode" = "$installed_inode" ] || fail "running agent does not use the installed agent inode"
  RETROFIT_CANDIDATE="$(mktemp /usr/local/bin/.houfeng-agent-candidate.XXXXXX)"
  install -o root -g root -m 0755 "${TMPDIR}/${ASSET}" "$RETROFIT_CANDIDATE"
  [ "$EXPECTED_SUM" = "$($SHA256 "$RETROFIT_CANDIDATE" | awk '{print $1}')" ] || fail "candidate changed before local check"
  systemd-run --quiet --wait --pipe --collect --service-type=exec --uid=houfeng-agent --property=EnvironmentFile=/etc/houfeng-agent/agent.env --property=NoNewPrivileges=yes "$RETROFIT_CANDIDATE" upgrade-local-check || fail "candidate cannot read the existing v2 session and queue"
  [ "$(systemctl show --property=MainPID --value houfeng-agent.service)" = "$AGENT_PID" ] || fail "existing agent changed during local check"
  mkdir -m 0700 "$RETROFIT_BACKUP_DIR"
  install -o root -g root -m 0500 /usr/local/bin/houfeng-agent "$RETROFIT_BACKUP_DIR/previous-agent"
  [ "$OLD_SUM" = "$($SHA256 "$RETROFIT_BACKUP_DIR/previous-agent" | awk '{print $1}')" ] || fail "rollback image does not match signed existing version"
  printf '%s\n%s\n%s\n%s\n' "${UPGRADE_FROM_VERSION:-$AGENT_VERSION}" "$OLD_SUM" "$AGENT_VERSION" "$EXPECTED_SUM" > "$RETROFIT_BACKUP_DIR/versions"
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
  install_online_updater
  systemctl start "houfeng-agent"
  systemctl is-active --quiet houfeng-agent || fail "upgraded agent did not start"
  NEW_PID="$(systemctl show --property=MainPID --value houfeng-agent.service)"
  case "$NEW_PID" in ''|*[!0-9]*|0) fail "upgraded agent has no stable MainPID" ;; esac
  [ "$EXPECTED_SUM" = "$($SHA256 "/proc/${NEW_PID}/exe" | awk '{print $1}')" ] || fail "running agent does not match the signed candidate"
  new_inode="$(stat -Lc '%d:%i' "/proc/${NEW_PID}/exe")" || fail "cannot identify upgraded agent inode"
  installed_inode="$(stat -c '%d:%i' /usr/local/bin/houfeng-agent)" || fail "cannot identify installed agent inode"
  [ -n "$new_inode" ] && [ "$new_inode" = "$installed_inode" ] && [ "$(systemctl show --property=MainPID --value houfeng-agent.service)" = "$NEW_PID" ] || fail "upgraded agent process changed during verification"
  RETROFIT_ACTIVE=0
  info "online upgrades enabled; verified previous agent retained at $RETROFIT_BACKUP_DIR/previous-agent"
  exit 0
fi

# Stop before replacing the credential inode. An old process must not overwrite
# the new bootstrap token, and systemd must bind the new writable token inode.
if [ "$REENROLL" = "1" ] && systemctl is-active --quiet houfeng-agent; then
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
install -o root -g root -m 0755 "${TMPDIR}/${ASSET}" /usr/local/bin/houfeng-agent

cat > /etc/houfeng-agent/agent.env <<EOF_ENV
HOUFENG_AGENT_SERVER_URL=${SERVER_URL}
HOUFENG_AGENT_TOKEN_FILE=/etc/houfeng-agent/token
HOUFENG_AGENT_BUFFER_FILE=/var/lib/houfeng-agent/sync-buffer.json
HOUFENG_AGENT_BUFFER_MAX_ENTRIES=65536
HOUFENG_AGENT_BUFFER_MAX_AGE=72h
HOUFENG_AGENT_BUFFER_MAX_BYTES=67108864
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
