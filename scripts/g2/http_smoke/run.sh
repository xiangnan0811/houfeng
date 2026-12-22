#!/usr/bin/env bash
set -euo pipefail
umask 077

case "${1-}" in
  "") [ "$#" -eq 0 ] || { printf 'usage: %s [--browser]\n' "$0" >&2; exit 2; }; unset G2_SMOKE_BROWSER G2_SMOKE_WEB_DIST ;;
  --browser) [ "$#" -eq 1 ] || { printf 'usage: %s [--browser]\n' "$0" >&2; exit 2; }; export G2_SMOKE_BROWSER=1 ;;
  *) printf 'usage: %s [--browser]\n' "$0" >&2; exit 2 ;;
esac

root=$(cd -- "$(dirname -- "$0")/../../.." && pwd -P)
cd "$root"
scratch="$root/.tmp/agent"
[ ! -L "$root/.tmp" ] && [ ! -L "$scratch" ] || { printf 'smoke: checkout scratch must not be a symlink\n' >&2; exit 1; }
mkdir -p -m 0700 "$scratch"
[ "$(realpath "$scratch")" = "$scratch" ] || { printf 'smoke: expected canonical checkout .tmp/agent\n' >&2; exit 1; }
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
check_image clamav/clamav:1.4.7 sha256:ae51453d3ef151976c1c51ef961bcafd159093645fc4ad442b008a819b533efa

if [ "${G2_SMOKE_BROWSER:-0}" = 1 ]; then
  [ "$(node -p 'process.versions.node.split(".")[0]')" = 22 ] || { printf 'smoke: browser requires Node 22\n' >&2; exit 1; }
  node -e 'const p=require("./web/node_modules/playwright/package.json"); if(p.version!=="1.61.1") process.exit(1)'
  export G2_SMOKE_WEB_DIST="$run_root/web-dist"
  (cd web && npm run build -- --outDir "$G2_SMOKE_WEB_DIST")
  chmod -R a+rX "$G2_SMOKE_WEB_DIST"
fi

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
if os.environ.get("G2_SMOKE_BROWSER") == "1":
    paths.update(root / "scripts/g2/http_smoke" / name for name in
                 ("browser_host.py", "browser.mjs", "browser-comparison.mjs", "browser-lifecycle.mjs"))
    web = root / "web"
    for directory, dirs, files in os.walk(web):
        dirs[:] = [name for name in dirs if name not in {"node_modules", "dist", ".git"}]
        paths.update(Path(directory) / name for name in files if not name.endswith(".tsbuildinfo"))
manifest = {
    "commit": subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip(),
    "go_version": subprocess.check_output(["go", "version"], text=True).strip(),
    "go_env": json.loads(subprocess.check_output(
        ["go", "env", "-json", "GOOS", "GOARCH", "GOAMD64", "CGO_ENABLED", "GOFLAGS", "GOWORK", "GOEXPERIMENT", "GOTOOLCHAIN", "GOENV"], text=True)),
    "targets": targets,
    "files": {str(path.relative_to(root)): hashlib.sha256(path.read_bytes()).hexdigest()
              for path in sorted(paths)},
}
if os.environ.get("G2_SMOKE_BROWSER") == "1":
    dist = Path(os.environ["G2_SMOKE_WEB_DIST"])
    manifest["browser"] = {
        "node_version": subprocess.check_output(["node", "--version"], text=True).strip(),
        "playwright_version": json.loads((root / "web/node_modules/playwright/package.json").read_text())["version"],
        "dist_sha256": {str(path.relative_to(dist)): hashlib.sha256(path.read_bytes()).hexdigest()
                        for path in sorted(dist.rglob("*")) if path.is_file()},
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
