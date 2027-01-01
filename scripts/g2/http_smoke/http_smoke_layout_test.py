"""Layout and preflight checks for the isolated HTTP smoke runner."""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest import mock


HERE = Path(__file__).resolve().parent
CHECKOUT = HERE.parents[2]
sys.path.insert(0, str(HERE))
import bootstrap
import browser_host
import runtime


class SmokeLayoutTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.checkout = Path(self.temp.name) / "checkout"
        self.agent = self.checkout / ".tmp" / "agent"
        self.root = self.agent / "owned"
        self.root.mkdir(parents=True, mode=0o700)
        self.scripts = self.checkout / "scripts"
        self.scripts.mkdir()
        self.binaries = Path(self.temp.name) / "bin"
        self.binaries.mkdir()
        self.probes = Path(self.temp.name) / "probes"
        self.probes.mkdir()
        for name in bootstrap.BINARY_NAMES:
            (self.binaries / name).write_bytes(b"\x7fELFfixture-" + name.encode())
        self.env = {
            "G2_SMOKE_RUN_ROOT": str(self.root),
            "G2_SMOKE_BIN_DIR": str(self.binaries),
            "HOUFENG_POSTGRES_INTEGRATION": "1",
            "HOUFENG_RECORD_PLATFORM_EPHEMERAL_OWNER": "fixture",
            "HOUFENG_RECORD_PLATFORM_PROBE_WORKSPACE": str(self.probes),
            "HOUFENG_RECORDS_RUN_ID": "fixture",
            "HOUFENG_DATABASE_URL": "postgres://postgres:password@127.0.0.1:5432/postgres?sslmode=disable",
        }

    def rejected(self, value):
        env = dict(self.env)
        if value is None:
            del env["G2_SMOKE_RUN_ROOT"]
        else:
            env["G2_SMOKE_RUN_ROOT"] = str(value)
        with mock.patch.object(bootstrap, "CHECKOUT", self.checkout), \
             mock.patch.dict(os.environ, env, clear=True), \
             mock.patch.object(sys, "argv", ["bootstrap.py"]), \
             mock.patch.object(bootstrap.subprocess, "run") as invoke, \
             mock.patch.object(bootstrap, "btrfs") as filesystem:
            with self.assertRaises(bootstrap.Failure):
                bootstrap.run()
            invoke.assert_not_called()
            filesystem.assert_not_called()

    def browser_child(self, source, callbacks):
        child = self.root / "child.py"
        child.write_text(source)
        spawn = subprocess.Popen
        def launch(_args, **kwargs):
            return spawn([sys.executable, str(child)], **kwargs)
        initial = {"base": "https://127.0.0.1:1", "username": "synthetic", "password": "private-value", "actor_id": "usr_1", "dist": str(self.root)}
        with mock.patch.object(browser_host.subprocess, "Popen", side_effect=launch):
            return browser_host.run(self.root, initial, *callbacks, timeout=5)

    def test_browser_bridge_exchanges_named_actions_and_cleans_private_files(self):
        calls = []
        source = '''import json, os, sys
initial = json.loads(sys.stdin.readline())
assert initial["password"] == "private-value"
assert os.getcwd() == initial["dist"]
assert "HOUFENG_DATABASE_URL" not in os.environ
open("browser.png", "w").write("private")
print(json.dumps({"action":"observe","record_id":"rec_1"}), flush=True)
assert json.loads(sys.stdin.readline()) == {"targets": []}
print(json.dumps({"action":"purge","record_id":"rec_1","retained_id":"rec_2"}), flush=True)
assert json.loads(sys.stdin.readline())["operation_id"] == "rpo_1"
print(json.dumps({"action":"complete","status":"PASS","checks":["browser-check"]}), flush=True)
'''
        result = self.browser_child(source, (lambda record, retained: calls.append((record, retained)) or {"status": "PASS", "operation_id": "rpo_1"}, lambda record: {"targets": []}))
        self.assertEqual(result, {"status": "PASS", "checks": ["browser-check"]})
        self.assertEqual(calls, [("rec_1", "rec_2")])
        self.assertEqual((self.root / "browser.png").read_text(), "private")
        self.assertFalse((self.root / "browser-tmp").exists())

    def test_browser_bridge_rejects_unapproved_sql_and_duplicate_checks(self):
        for source in (
            '''import json,sys; sys.stdin.readline(); print(json.dumps({"action":"observe","record_id":"rec_1' or true --"}), flush=True)''',
            'import json,sys; sys.stdin.readline(); print(json.dumps({"action":"complete","status":"PASS","checks":["same","same"]}), flush=True)',
        ):
            with self.subTest(source=source), self.assertRaises(browser_host.BrowserFailure):
                self.browser_child(source, (lambda *_: self.fail("unexpected purge"), lambda *_: self.fail("unexpected observe")))

    def test_missing_root(self):
        self.rejected(None)

    def test_scripts_root(self):
        target = self.scripts / "owned"
        target.mkdir(mode=0o700)
        self.rejected(target)

    def test_outside_agent(self):
        self.rejected(self.checkout)

    def test_symlink_root_and_ancestor(self):
        link = self.agent / "link"
        link.symlink_to(self.root, target_is_directory=True)
        self.rejected(link)
        (self.root / "nested").mkdir(mode=0o700)
        self.rejected(link / "nested")

    def test_wrong_mode(self):
        self.root.chmod(0o750)
        self.rejected(self.root)

    def test_relative_parent_traversal_and_missing_rejected(self):
        self.rejected("relative")
        self.rejected(str(self.agent / "owned" / ".." / "owned"))
        self.rejected(self.agent / "missing")

    def test_wrong_owner(self):
        with mock.patch.object(bootstrap.os, "getuid", return_value=os.getuid() + 1):
            self.rejected(self.root)

    def test_valid_root_confines_output(self):
        before = {p.name: p.read_bytes() for p in HERE.iterdir() if p.is_file()}
        with mock.patch.object(bootstrap, "CHECKOUT", self.checkout), \
             mock.patch.dict(os.environ, self.env, clear=True), \
             mock.patch.object(sys, "argv", ["bootstrap.py"]), \
             mock.patch.object(bootstrap, "btrfs", return_value=True) as filesystem, \
             mock.patch.object(runtime, "stage_clamdb", return_value=self.root / "clamdb"), \
             mock.patch.object(bootstrap, "Proxy", side_effect=bootstrap.Failure("fixture stop")), \
             mock.patch.object(bootstrap.subprocess, "run", return_value=mock.Mock(returncode=0)):
            with self.assertRaisesRegex(bootstrap.Failure, "fixture stop"):
                bootstrap.run()
        filesystem.assert_called_once_with(self.root)
        runs = list(self.root.iterdir())
        self.assertEqual(len(runs), 1)
        run = runs[0]
        self.assertTrue(run.is_dir())
        self.assertTrue(run.name.startswith("run-"))
        self.assertEqual(json.loads((run / "result.json").read_text())["run_dir"], str(run))
        self.assertFalse((run / "pg.env").exists())
        self.assertEqual(list(self.scripts.iterdir()), [])
        self.assertEqual({p.name: p.read_bytes() for p in HERE.iterdir() if p.is_file()}, before)

    def test_production_storage_precedes_deploy_init_with_same_maintenance(self):
        commands = []

        def command(args, log=None, timeout=300):
            commands.append(args)
            if "deploy-init" in args:
                raise bootstrap.Failure("fixture stop after storage")
            if args[:2] == ["docker", "create"]:
                return b"a" * 64
            if "{{.State.ExitCode}}" in args:
                return b"0"
            return b""

        with mock.patch.object(bootstrap, "CHECKOUT", self.checkout), \
             mock.patch.dict(os.environ, self.env, clear=True), \
             mock.patch.object(sys, "argv", ["bootstrap.py"]), \
             mock.patch.object(bootstrap, "btrfs", return_value=True), \
             mock.patch.object(runtime, "stage_clamdb", return_value=self.root / "clamdb"), \
             mock.patch.object(runtime, "remove_owned"), \
             mock.patch.object(bootstrap, "Proxy"), \
             mock.patch.object(bootstrap, "command", side_effect=command), \
             mock.patch.object(bootstrap.subprocess, "run", return_value=mock.Mock(returncode=0)):
            with self.assertRaisesRegex(bootstrap.Failure, "fixture stop after storage"):
                bootstrap.run()

        storage_index = next(i for i, args in enumerate(commands) if "deploy-prepare-storage --scope compose" in args[-1])
        deploy_index = next(i for i, args in enumerate(commands) if "deploy-init" in args)
        self.assertLess(storage_index, deploy_index)
        stage_index = next(i for i, args in enumerate(commands) if "deploy-stage-secrets" in args)
        self.assertLess(storage_index, stage_index)
        self.assertLess(stage_index, deploy_index)
        storage, deploy = commands[storage_index], commands[deploy_index]
        self.assertIn("HOUFENG_RECORD_DELETION_WORKER_WIRED=true", storage)
        self.assertIn("HOUFENG_ATTACHMENT_BLOB_BACKEND=local", deploy)
        self.assertEqual(storage[storage.index("--user") + 1], "0:0")
        self.assertIn("--network=none", storage)
        self.assertIn(f"type=bind,src={self.binaries / 'houfeng-record-platform-admin'},dst=/usr/local/bin/houfeng-record-platform-admin,readonly", storage)
        storage_mount = next(arg for arg in storage if ",dst=/var/lib/houfeng-maintenance" in arg)
        self.assertIn(storage_mount, deploy)
        self.assertIn("test -f /var/lib/houfeng-maintenance/ordinary/disposition.json", storage[-1])
        result = json.loads((next(self.root.iterdir()) / "result.json").read_text())
        self.assertTrue(result["stages"]["production_storage_prepared"])

    def test_missing_storage_disposition_stops_before_deploy_init(self):
        commands = []

        def command(args, log=None, timeout=300):
            commands.append(args)
            if "deploy-prepare-storage --scope compose" in args[-1]:
                raise bootstrap.Failure("fixture missing disposition")
            return b""

        with mock.patch.object(bootstrap, "CHECKOUT", self.checkout), \
             mock.patch.dict(os.environ, self.env, clear=True), \
             mock.patch.object(sys, "argv", ["bootstrap.py"]), \
             mock.patch.object(bootstrap, "btrfs", return_value=True), \
             mock.patch.object(runtime, "stage_clamdb", return_value=self.root / "clamdb"), \
             mock.patch.object(runtime, "remove_owned"), \
             mock.patch.object(bootstrap, "Proxy"), \
             mock.patch.object(bootstrap, "command", side_effect=command), \
             mock.patch.object(bootstrap.subprocess, "run", return_value=mock.Mock(returncode=0)):
            with self.assertRaisesRegex(bootstrap.Failure, "ordinary disposition is missing"):
                bootstrap.run()
        self.assertFalse(any("deploy-init" in args for args in commands))
        result = json.loads((next(self.root.iterdir()) / "result.json").read_text())
        self.assertNotIn("production_storage_prepared", result["stages"])

    def test_scanner_fixture_validation_and_staging(self):
        source = self.agent / "signatures"
        source.mkdir()
        values = {name: ("fixture-" + name).encode() for name in runtime.CLAM_PINS}
        pins = {name: hashlib.sha256(value).hexdigest() for name, value in values.items()}
        for name, value in values.items():
            (source / name).write_bytes(value)
        (source / "unverified.extra").write_bytes(b"extra")
        with mock.patch.object(runtime, "CLAM_PINS", pins):
            for name, env in (("missing-variable", {}), ("missing-directory", {"HOUFENG_ORDINARY_COLD_CLAMDB": str(source / "absent")})):
                with self.subTest(name=name), mock.patch.dict(os.environ, env, clear=True):
                    with self.assertRaises(runtime.RuntimeFailure):
                        runtime.stage_clamdb(self.root)
            link = self.agent / "link-signatures"
            link.symlink_to(source, target_is_directory=True)
            with mock.patch.dict(os.environ, {"HOUFENG_ORDINARY_COLD_CLAMDB": str(link)}, clear=True):
                with self.assertRaises(runtime.RuntimeFailure):
                    runtime.stage_clamdb(self.root)
            with mock.patch.dict(os.environ, {"HOUFENG_ORDINARY_COLD_CLAMDB": str(source)}, clear=True):
                staged = runtime.stage_clamdb(self.root)
                self.assertEqual({p.name: p.read_bytes() for p in staged.iterdir()}, values)
                for p in staged.iterdir(): p.unlink()
                staged.rmdir()
                (source / "main.cvd").write_bytes(b"wrong")
                with self.assertRaises(runtime.RuntimeFailure):
                    runtime.stage_clamdb(self.root)
                for p in (self.root / "clamdb").iterdir(): p.unlink()
                (self.root / "clamdb").rmdir()
                (source / "main.cvd").unlink()
                (source / "main.cvd").symlink_to(source / "daily.cvd")
                with self.assertRaises(runtime.RuntimeFailure):
                    runtime.stage_clamdb(self.root)

    def test_missing_host_io_migration_rejects_before_runtime(self):
        commands = []
        def command(args, log=None, timeout=300):
            commands.append(args)
            if args[:2] == ["docker", "create"]: return b"a" * 64
            if "{{.State.ExitCode}}" in args: return b"0"
            if log and log.name == "ledger.log":
                self.assertIn("0091_telemetry_windows.sql", args[-1])
                self.assertIn("0092_host_io_pressure.sql", args[-1])
                return b"1|1|1|1|1|1|0|0"
            return b""
        with mock.patch.object(bootstrap, "CHECKOUT", self.checkout), \
             mock.patch.dict(os.environ, self.env, clear=True), \
             mock.patch.object(sys, "argv", ["bootstrap.py"]), \
             mock.patch.object(bootstrap, "btrfs", return_value=True), \
             mock.patch.object(runtime, "stage_clamdb", return_value=self.root / "clamdb"), \
             mock.patch.object(runtime, "remove_owned"), \
             mock.patch.object(runtime, "run") as run, \
             mock.patch.object(bootstrap, "Proxy"), \
             mock.patch.object(bootstrap, "command", side_effect=command), \
             mock.patch.object(bootstrap.subprocess, "run", return_value=mock.Mock(returncode=0)):
            with self.assertRaisesRegex(bootstrap.Failure, "ordinary C92 migration ledger mismatch"):
                bootstrap.run()
        run.assert_not_called()
        self.assertFalse(any("deploy-local-namespace" in args for args in commands))
        result = json.loads((next(self.root.iterdir()) / "result.json").read_text())
        self.assertEqual(result["status"], "NOT_READY")
        self.assertNotIn("ordinary_c92_ledger", result["stages"])

    def test_cleanup_failure_rejects_complete_runtime(self):
        identity = {"version": 1, "namespace_id": "n", "incarnation_id": "i", "request_id": "r"}
        def command(args, log=None, timeout=300):
            if args[:2] == ["docker", "create"]: return b"a" * 64
            if "{{.State.ExitCode}}" in args: return b"0"
            if log and log.name == "namespace-readback.log":
                return b"11|22\n" + json.dumps(identity).encode()
            if log and log.name == "ledger.log": return b"1|1|1|1|1|1|1|0"
            if log and log.name == "namespace-db.log": return b"n|i|r|active|11|22"
            return b""
        with mock.patch.object(bootstrap, "CHECKOUT", self.checkout), \
             mock.patch.dict(os.environ, self.env, clear=True), \
             mock.patch.object(sys, "argv", ["bootstrap.py"]), \
             mock.patch.object(bootstrap, "btrfs", return_value=True), \
             mock.patch.object(runtime, "stage_clamdb", return_value=self.root / "clamdb"), \
             mock.patch.object(runtime, "remove_owned"), \
             mock.patch.object(runtime, "run", return_value={"status": "PASS", "deletion": {"status": "PASS"}}), \
             mock.patch.object(bootstrap, "Proxy"), \
             mock.patch.object(bootstrap, "command", side_effect=command), \
             mock.patch.object(bootstrap.subprocess, "run", return_value=mock.Mock(returncode=1)):
            with self.assertRaisesRegex(bootstrap.Failure, "cleanup or required evidence failed"):
                bootstrap.run()
        result = json.loads((next(self.root.iterdir()) / "result.json").read_text())
        self.assertEqual(result["status"], "NOT_READY")
        self.assertFalse(result["stages"]["private_input_cleanup"])

    def test_registration_precedes_container_creation(self):
        def command(args, log=None, timeout=300):
            if args[:2] == ["docker", "create"]:
                name = args[args.index("--name") + 1]
                token = name.removeprefix("houfeng-capability-")
                self.assertRegex(token, r"^[0-9a-f]{32}$")
                self.assertTrue((self.probes / name).is_file())
                self.assertIn("com.houfeng.records.runner=record-platform", args)
                self.assertIn("com.houfeng.records.run=fixture", args)
                self.assertIn("com.houfeng.records.owner=fixture", args)
                self.assertIn("com.houfeng.records.capability=" + token, args)
                raise bootstrap.Failure("creation interrupted")
            return b""
        with mock.patch.object(bootstrap, "CHECKOUT", self.checkout), \
             mock.patch.dict(os.environ, self.env, clear=True), \
             mock.patch.object(sys, "argv", ["bootstrap.py"]), \
             mock.patch.object(bootstrap, "btrfs", return_value=True), \
             mock.patch.object(runtime, "stage_clamdb", return_value=self.root / "clamdb"), \
             mock.patch.object(bootstrap, "Proxy"), \
             mock.patch.object(bootstrap, "command", side_effect=command), \
             mock.patch.object(bootstrap.subprocess, "run", return_value=mock.Mock(returncode=0)):
            with self.assertRaisesRegex(bootstrap.Failure, "creation interrupted"):
                bootstrap.run()
        self.assertEqual(len(list(self.probes.iterdir())), 1)

    def test_registration_is_exclusive(self):
        with mock.patch.dict(os.environ, self.env, clear=True), mock.patch.object(runtime.secrets, "token_hex", return_value="c" * 32):
            name, token, labels = runtime.register_container()
            self.assertEqual(name, "houfeng-capability-" + token)
            self.assertIn("com.houfeng.records.capability=" + token, labels)
            with self.assertRaises(FileExistsError):
                runtime.register_container()

    def test_owned_container_is_removed_by_id(self):
        token, container = "c" * 32, "a" * 64
        with mock.patch.dict(os.environ, self.env, clear=True):
            info = {"Id": container, "Name": "/houfeng-capability-" + token, "Config": {"Labels": runtime.ownership_labels(token)}}
            with mock.patch.object(runtime, "invoke", side_effect=[json.dumps(info).encode(), b""]) as invoke:
                runtime.remove_owned(container, token)
                self.assertEqual(invoke.call_args_list[-1].args[0], ["docker", "rm", "-f", container])

    def test_cancellation_removes_temporary_credentials_before_diagnostics(self):
        def interrupted(args, timeout=60):
            self.assertEqual(args[0], "openssl")
            (self.root / "tls.key").write_text("secret")
            runtime.cancelled = True
            raise RuntimeError("interrupted")
        with mock.patch.object(runtime, "cancelled", False), \
             mock.patch.object(runtime, "invoke", side_effect=interrupted) as invoke, \
             mock.patch.object(runtime.subprocess, "run") as subprocess_run:
            with self.assertRaisesRegex(RuntimeError, "interrupted"):
                runtime.run(None, None, self.root, 0, "", "", {}, None)
            self.assertFalse((self.root / "tls.key").exists())
            invoke.assert_called_once()
            subprocess_run.assert_not_called()

    def test_unverified_container_is_not_removed(self):
        env = {"HOUFENG_RECORDS_RUN_ID": "run", "HOUFENG_RECORD_PLATFORM_EPHEMERAL_OWNER": "owner"}
        token = "b" * 32
        info = {"Id": "a" * 64, "Name": "/houfeng-capability-" + token, "Config": {"Labels": {}}}
        with mock.patch.dict(os.environ, env, clear=True), mock.patch.object(runtime, "invoke", return_value=json.dumps(info).encode()) as invoke:
            with self.assertRaises(runtime.RuntimeFailure):
                runtime.remove_owned("a" * 64, token)
            invoke.assert_called_once()


if __name__ == "__main__":
    unittest.main()
