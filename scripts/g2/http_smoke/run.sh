#!/usr/bin/env bash
set -euo pipefail
umask 077

root=$(cd -- "$(dirname -- "$0")/../../.." && pwd -P)
cd "$root"
scratch="$root/tmp/agent"
[ ! -L "$root/tmp" ] && [ ! -L "$scratch" ] || { printf 'smoke: checkout scratch must not be a symlink\n' >&2; exit 1; }
mkdir -p -m 0700 "$scratch"
[ "$(realpath "$scratch")" = "$scratch" ] || { printf 'smoke: expected canonical checkout tmp/agent\n' >&2; exit 1; }
run_root=$(mktemp -d "$scratch/g2-http.XXXXXXXX")
printf 'smoke work path: %s\n' "$run_root"
export TMPDIR="$run_root" G2_SMOKE_RUN_ROOT="$run_root" G2_SMOKE_BIN_DIR="$run_root/bin"
export HOUFENG_RECORDS_RUN_ID="${run_root##*/}"
export GOOS=linux GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0 GOFLAGS= GOWORK=off GOEXPERIMENT=
export GOENV=off GOTOOLCHAIN=local
mkdir -m 0700 "$G2_SMOKE_BIN_DIR"

required_go=$(awk '$1 == "go" {print $2; exit}' go.mod)
actual_go=$(go env GOVERSION)
[ "$actual_go" = "go$required_go" ] || { printf 'smoke: go.mod requires Go %s, found %s\n' "$required_go" "$actual_go" >&2; exit 1; }

check_image() {
  local image=$1 expected=$2 actual
  actual=$(docker image inspect --format '{{.Id}}' "$image")
  [ "$actual" = "$expected" ] || { printf 'smoke: unexpected image ID for %s\n' "$image" >&2; return 1; }
  printf '%s %s\n' "$image" "$actual" >> "$run_root/images.txt"
}
check_image linnea7171/houfeng:v1.19.0 sha256:2174524f429a23e5bb319b5fbd66b7599263cc22fb86d76f600279ab5e6a9041
check_image postgres:16.12 sha256:23d19d971a56051f2509bb6e20efb9a96e225a336ce8174ad78c3e5d050a3610
check_image clamav/clamav:1.4.3 sha256:d70ad4caeba524025a5c53c23cc8a9eb0c0d75b2c332d9be58d1e634cb0b2669

# Record the selected local Go sources, embedded files, harness and toolchain.
python3 -B - "$root" "$run_root/source-manifest.json" <<'PY'
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys

root, output = Path(sys.argv[1]), Path(sys.argv[2])
targets = ("./cmd/houfeng-center", "./cmd/houfeng-content-processor",
           "./cmd/houfeng-record-platform-admin", "./scripts/g2/http_smoke")
template = ('{{if .Module}}{{if .Module.Main}}'
            '{{range .GoFiles}}{{$.Dir}}/{{.}}\n{{end}}'
            '{{range .SFiles}}{{$.Dir}}/{{.}}\n{{end}}'
            '{{range .SysoFiles}}{{$.Dir}}/{{.}}\n{{end}}'
            '{{range .EmbedFiles}}{{$.Dir}}/{{.}}\n{{end}}'
            '{{end}}{{end}}')
sources = subprocess.check_output(["go", "list", "-deps", "-f", template, *targets], text=True)
paths = {root / name for name in (
    "go.mod", "go.sum", "scripts/test-record-platform-integration.sh",
    "scripts/lib/records-runner-lifecycle.sh", "scripts/g2/http_smoke/run.sh",
    "scripts/g2/http_smoke/bootstrap.py", "scripts/g2/http_smoke/runtime.py",
    "scripts/g2/http_smoke/http-attachment.py")}
paths.update(Path(line) for line in sources.splitlines() if line)
manifest = {
    "commit": subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip(),
    "go_version": subprocess.check_output(["go", "version"], text=True).strip(),
    "go_env": json.loads(subprocess.check_output(
        ["go", "env", "-json", "GOOS", "GOARCH", "GOAMD64", "CGO_ENABLED", "GOFLAGS", "GOWORK", "GOEXPERIMENT", "GOTOOLCHAIN", "GOENV"], text=True)),
    "targets": targets,
    "files": {str(path.relative_to(root)): hashlib.sha256(path.read_bytes()).hexdigest()
              for path in sorted(paths)},
}
output.write_text(json.dumps(manifest, indent=2, sort_keys=True) + "\n")
os.chmod(output, 0o600)
PY

go build -trimpath -ldflags '-s -w' -o "$G2_SMOKE_BIN_DIR/houfeng-center" ./cmd/houfeng-center
go build -trimpath -ldflags '-s -w' -o "$G2_SMOKE_BIN_DIR/houfeng-content-processor" ./cmd/houfeng-content-processor
go build -trimpath -ldflags '-s -w' -o "$G2_SMOKE_BIN_DIR/houfeng-record-platform-admin" ./cmd/houfeng-record-platform-admin
go build -trimpath -ldflags '-s -w' -o "$G2_SMOKE_BIN_DIR/deletion-smoke" ./scripts/g2/http_smoke
chmod 0755 "$G2_SMOKE_BIN_DIR"/*
sha256sum "$G2_SMOKE_BIN_DIR"/* > "$run_root/binaries.sha256"

exec scripts/test-record-platform-integration.sh g2-http-smoke -- python3 -B scripts/g2/http_smoke/bootstrap.py
