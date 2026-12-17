"""Run packaged Chromium against a network-isolated ordinary Compose host."""
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys
import threading
import time
from urllib.parse import urlsplit


def main():
    if len(sys.argv) != 5:
        raise SystemExit("usage: p8_browser_host.py CONTAINER IMAGE WORKSPACE ROOT")
    container, image, workspace, root = sys.argv[1:]
    docker = shutil.which("docker")
    if docker is None:
        raise RuntimeError("docker unavailable")
    testbin = "/usr/local/libexec/houfeng-fixture/deploy.test"
    log = Path(workspace) / "p8-browser-test.log"
    browser_log = Path(workspace) / "p8-browser.log"
    test = subprocess.Popen([docker, "exec", "-e", "TMPDIR=/root/fixture-tmp", "-e", "HOUFENG_P8_BROWSER_E2E=1", "-e", "HOUFENG_ORDINARY_COMPOSE_RECOVERY_IMAGE=" + image, container, testbin, "-test.v", "-test.count=1", "-test.timeout=65m", "-test.run=^TestP8BrowserComposeE2E$"], stdout=log.open("wb"), stderr=subprocess.STDOUT)
    listener = None
    stopping = threading.Event()
    outcome = {"status": "FAIL"}
    try:
        deadline = time.monotonic() + 20 * 60
        control = None
        while time.monotonic() < deadline:
            if test.poll() is not None:
                raise RuntimeError("packaged fixture exited before browser setup")
            response = subprocess.run([docker, "exec", container, "cat", "/fixture-restores/p8-browser-control.json"], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=10)
            if response.returncode == 0 and response.stdout:
                control = json.loads(response.stdout)
                break
            time.sleep(0.5)
        if control is None:
            raise RuntimeError("packaged fixture did not become ready")
        base = urlsplit(control["base"])
        if base.scheme != "https" or base.hostname != "127.0.0.1" or not base.port or base.path or base.query or base.fragment:
            raise RuntimeError("invalid isolated fixture origin")
        listener = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        listener.bind(("127.0.0.1", base.port))
        listener.listen(64)
        listener.settimeout(1)

        def forward(client):
            proc = subprocess.Popen([docker, "exec", "-i", "-e", "HOUFENG_P8_BRIDGE_PORT=" + str(base.port), container, testbin, "-test.run=^TestP8BrowserTCPBridge$", "-test.timeout=10m"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
            def upstream():
                try:
                    while data := client.recv(65536):
                        proc.stdin.write(data)
                        proc.stdin.flush()
                except (OSError, BrokenPipeError):
                    pass
                finally:
                    try: proc.stdin.close()
                    except OSError: pass
            writer = threading.Thread(target=upstream, daemon=True)
            writer.start()
            try:
                while data := os.read(proc.stdout.fileno(), 65536):
                    client.sendall(data)
            except OSError:
                pass
            finally:
                client.close()
                try: proc.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()

        def accept():
            while not stopping.is_set():
                try: client, _ = listener.accept()
                except socket.timeout: continue
                except OSError: break
                threading.Thread(target=forward, args=(client,), daemon=True).start()
        threading.Thread(target=accept, daemon=True).start()
        browser_tmp = Path(workspace) / "p8-browser-tmp"
        browser_tmp.mkdir(mode=0o700)
        env = {key: os.environ[key] for key in ("PATH", "HOME", "LANG", "LC_ALL", "PLAYWRIGHT_BROWSERS_PATH") if key in os.environ}
        env["TMPDIR"] = str(browser_tmp)
        with browser_log.open("wb") as output:
            browser = subprocess.run(["node", str(Path(root) / "scripts/g2/http_smoke/p8-browser.mjs")], input=json.dumps(control).encode() + b"\n", stdout=output, stderr=subprocess.STDOUT, cwd=workspace, env=env, timeout=30*60)
        if browser.returncode:
            raise RuntimeError("packaged Chromium scenario failed; see private browser log")
        outcome = {"status": "PASS"}
    finally:
        if listener is not None:
            stopping.set()
            listener.close()
        subprocess.run([docker, "exec", "-i", container, "sh", "-c", "umask 077; cat > /fixture-restores/p8-browser-result.json.tmp && mv /fixture-restores/p8-browser-result.json.tmp /fixture-restores/p8-browser-result.json"], input=json.dumps(outcome).encode(), stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=10, check=False)
        try:
            status = test.wait(timeout=120)
        except subprocess.TimeoutExpired:
            test.kill()
            test.wait()
            raise RuntimeError("packaged fixture did not finish")
        if status or outcome["status"] != "PASS":
            raise RuntimeError("packaged browser fixture failed; see private evidence")
    text = log.read_text(errors="replace")
    if "=== RUN   TestP8BrowserComposeE2E\n" not in text or "--- PASS: TestP8BrowserComposeE2E " not in text or "--- SKIP:" in text:
        raise RuntimeError("packaged browser fixture missing RUN/PASS")
    print("PASS packaged P8 Chromium")


if __name__ == "__main__":
    try: main()
    except Exception as exc:
        print("p8 browser:", str(exc), file=sys.stderr)
        raise SystemExit(1)
