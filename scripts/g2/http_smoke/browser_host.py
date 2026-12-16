"""Private JSONL bridge between Chromium and the isolated smoke runtime."""
import json
import os
from pathlib import Path
import queue
import re
import signal
import shutil
import subprocess
import sys
import threading
import time

RECORD = re.compile(r"^(?:rec_[a-z0-9]{1,64}|rec2_[0-9a-f]{32})$")
LABEL = re.compile(r"^[A-Za-z0-9][A-Za-z0-9_.:/ -]{0,159}$")
MAX_LINE = 65536


class BrowserFailure(Exception):
    pass


def run(run_dir, initial, purge, observe, timeout=1500):
    """Run one browser session, servicing only the two named operations."""
    env = {key: os.environ[key] for key in ("PATH", "HOME", "LANG", "LC_ALL", "PLAYWRIGHT_BROWSERS_PATH") if key in os.environ}
    browser_tmp = run_dir / "browser-tmp"
    browser_tmp.mkdir(mode=0o700)
    env["TMPDIR"] = str(browser_tmp)
    script = Path(__file__).resolve().parent / "browser.mjs"
    process = subprocess.Popen(["node", str(script)], cwd=run_dir, env=env,
                               stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                               stderr=subprocess.PIPE, start_new_session=True)
    lines = queue.Queue(maxsize=128)
    errors = bytearray()

    def stdout_reader():
        try:
            while True:
                line = process.stdout.readline(MAX_LINE + 1)
                if not line:
                    break
                lines.put(line, timeout=5)
                if len(line) > MAX_LINE or not line.endswith(b"\n"):
                    break
        except (OSError, queue.Full):
            pass
        finally:
            try: lines.put(None, timeout=5)
            except queue.Full: pass

    def stderr_reader():
        while True:
            chunk = process.stderr.read(4096)
            if not chunk:
                break
            if len(errors) < MAX_LINE:
                errors.extend(chunk[:MAX_LINE - len(errors)])

    threading.Thread(target=stdout_reader, daemon=True).start()
    stderr_thread = threading.Thread(target=stderr_reader, daemon=True)
    stderr_thread.start()
    deadline = time.monotonic() + timeout
    completed = None
    observed = set()
    comparison_purged = set()

    def send(value):
        process.stdin.write((json.dumps(value, separators=(",", ":")) + "\n").encode())
        process.stdin.flush()

    try:
        send(initial)
        while True:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise BrowserFailure("browser deadline exceeded")
            try: line = lines.get(timeout=remaining)
            except queue.Empty as exc: raise BrowserFailure("browser deadline exceeded") from exc
            if line is None:
                break
            if len(line) > MAX_LINE or not line.endswith(b"\n"):
                raise BrowserFailure("browser protocol line exceeded limit")
            try: message = json.loads(line)
            except (UnicodeDecodeError, ValueError) as exc: raise BrowserFailure("invalid browser JSON") from exc
            if not isinstance(message, dict):
                raise BrowserFailure("invalid browser message")
            action = message.get("action")
            if completed is not None:
                raise BrowserFailure("browser sent data after completion")
            if action == "purge" and set(message) == {"action", "record_id", "retained_id"}:
                record, retained = message["record_id"], message["retained_id"]
                if not isinstance(record, str) or not RECORD.fullmatch(record) or not isinstance(retained, str) or (retained and not RECORD.fullmatch(retained)) or retained == record:
                    raise BrowserFailure("invalid browser purge identity")
                send(purge(record, retained))
                if retained:
                    comparison_purged.add(record)
            elif action == "observe" and set(message) == {"action", "record_id"}:
                record = message["record_id"]
                if not isinstance(record, str) or not RECORD.fullmatch(record):
                    raise BrowserFailure("invalid browser observation identity")
                send(observe(record))
                observed.add(record)
            elif action == "complete" and set(message) == {"action", "status", "checks"}:
                checks = message["checks"]
                if message["status"] != "PASS" or not isinstance(checks, list) or not checks or any(not isinstance(item, str) or not LABEL.fullmatch(item) for item in checks) or len(set(checks)) != len(checks) or not comparison_purged.intersection(observed):
                    raise BrowserFailure("invalid browser completion evidence")
                completed = {"status": "PASS", "checks": checks}
                process.stdin.close()
            else:
                raise BrowserFailure("unsupported browser protocol message")
        remaining = max(0, deadline - time.monotonic())
        try: status = process.wait(timeout=remaining)
        except subprocess.TimeoutExpired as exc: raise BrowserFailure("browser exit deadline exceeded") from exc
        if status != 0 or completed is None:
            raise BrowserFailure("browser exited with status " + str(status) + " without successful completion")
        return completed
    finally:
        if process.poll() is None:
            try: os.killpg(process.pid, signal.SIGTERM)
            except ProcessLookupError: pass
            try: process.wait(timeout=5)
            except subprocess.TimeoutExpired:
                try: os.killpg(process.pid, signal.SIGKILL)
                except ProcessLookupError: pass
                process.wait()
        try: os.killpg(process.pid, signal.SIGKILL)
        except ProcessLookupError: pass
        stderr_thread.join(timeout=2)
        shutil.rmtree(browser_tmp)
        # Diagnostics are deliberately restricted to simple labels, never raw
        # browser output, which could contain requests or session credentials.
        if process.returncode or completed is None:
            (run_dir / "browser.png").unlink(missing_ok=True)
            for raw in errors.decode("utf-8", "replace").splitlines()[-20:]:
                match = re.fullmatch(r"BROWSER_FAILURE ([A-Za-z0-9_.-]{1,80}) ([A-Za-z0-9_.-]{1,80})", raw.strip())
                if match and not any(secret and secret in raw for secret in (initial.get("password"), initial.get("username"))):
                    print("browser: step=" + match.group(1) + " class=" + match.group(2), file=sys.stderr)
