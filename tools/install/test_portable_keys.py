"""Настоящие keygen, bootstrap и guard-check с временными файлами и имитацией API."""

import base64
import hashlib
import io
import json
import os
from pathlib import Path
import shlex
import sys
import unittest
from unittest.mock import patch


def fixture():
    """Имитирует только kubectl. Закрытые данные никогда не попадают в вывод теста."""
    root = Path(sys.argv[2])
    args = sys.argv[3:]
    if "--context" not in args or args[args.index("--context") + 1] != "fixture" or (root / "denied").exists():
        sys.exit(1)
    if "config" in args:
        print(json.dumps({"contexts": [{"name": "fixture"}], "current-context": "fixture",
                          "clusters": [{"cluster": {"server": "https://fixture.invalid"}}]}))
        return
    if "get" in args:
        if "secrets" in args:
            return
        path = root / args[args.index("get") + 2]
        if path.exists():
            sys.stdout.buffer.write(path.read_bytes())
            if path.name.startswith("draft-key-backup-") and (root / "expire").exists():
                (root / "expire").unlink()
                path.unlink()
        elif "--ignore-not-found" not in args:
            sys.exit(1)
        return
    path = args[args.index("-f") + 1]
    incoming = json.loads(sys.stdin.buffer.read() if path == "-" else Path(path).read_bytes())
    meta = incoming["metadata"]
    target = root / meta["name"]
    if "create" in args and not target.exists():
        meta.update(uid="fixture-uid", resourceVersion="1")
    elif "replace" in args and target.exists() and meta["resourceVersion"] == json.loads(target.read_text())["metadata"]["resourceVersion"]:
        meta["resourceVersion"] = str(int(meta["resourceVersion"]) + 1)
    else:
        sys.exit(1)
    target.write_text(json.dumps(incoming))
    if target.name == "secret-broker-draft-keyring":
        # Подтверждение брокера моделируется тем же форматом, что в API fixture.
        doc = json.loads(base64.b64decode(incoming["data"]["keyring.json"]))
        entries = [{"ID": value["id"], "Generation": value["generation"]} for value in doc["keys"]]
        manifest = {"revision": doc["revision"], "current": next(v for v in entries if v["ID"] == doc["current"]),
                    "keys": entries, "digest": ""}
        manifest["digest"] = hashlib.sha256(json.dumps(manifest, separators=(",", ":")).encode()).hexdigest()
        guard = json.loads((root / "secret-broker-draft-key-guard").read_text())
        state = json.loads(guard["data"]["state.json"])
        state["manifest"] = manifest
        state["uses"] = [{"id": value["ID"], "generation": value["Generation"], "encryptions": 7} for value in entries]
        guard["data"]["state.json"] = json.dumps(state)
        (root / "secret-broker-draft-key-guard").write_text(json.dumps(guard))
        if (root / "lost").exists():
            sys.exit(1)


if __name__ == "__main__" and len(sys.argv) > 1 and sys.argv[1] == "--fixture":
    fixture()
    sys.exit(0)


import portable_keys as keys
from test_portable_kubernetes import DesktopFixture


class RotationInput(unittest.TestCase):
    def test_invalid_identity_is_rejected_before_any_subcommand(self):
        for mode in ("prepare-rotation", "verify-rotation"):
            for value in ([], ["guard", "", "2"], ["guard", "secret", 2], {"guard": 1, "secret": 1, "2": 1}):
                with self.subTest(mode=mode, value=value), patch.object(sys, "stdin", io.StringIO(json.dumps(value))), \
                        patch.object(sys, "argv", ["recovery", mode, "--context", "fixture", "--keyring-file", "unused"]), \
                        patch.object(keys.draft.Operator, "run", side_effect=AssertionError("unexpected command")), \
                        self.assertRaises(keys.draft.Rejected):
                    keys.draft.main()

    def test_only_explicit_input_reaches_kubectl(self):
        operator = keys.draft.Operator("fixture")
        with patch.object(keys.draft.subprocess, "run") as run:
            run.return_value.returncode = 0
            operator.command(["get", "namespace", keys.draft.NAMESPACE])
            self.assertEqual(run.call_args.kwargs["input"], b"")
            operator.command(["create", "-f", "-"], b"fixture")
            self.assertEqual(run.call_args.kwargs["input"], b"fixture")


class KeyActions(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.fields = {"context": "fixture", "directory": str(self.root), "file": "",
                       "kubeconfig": str(self.root / "source")}

    def test_owner_generation_cli_refusal_symlinks_and_restart(self):
        review = keys.signing("keygen", self.fields)
        public = self.root / "owner-public.json"
        private = self.root / "owner-private.key"
        public.symlink_to(self.root / "missing")
        with self.assertRaises(keys.wizard.Rejected):
            keys.signing("keygen", self.fields, review)
        self.assertFalse(private.exists())
        public.unlink()
        result = keys.signing("keygen", self.fields, review)
        self.assertEqual(keys.signing("verify", self.fields), result)
        self.assertTrue(all(path.stat().st_mode & 0o777 == 0o600 for path in (private, public)))
        with self.assertRaises(keys.wizard.Rejected):
            keys.signing("keygen", self.fields)
        public.write_text('{"invalid": "invalid"}')
        with self.assertRaises(keys.wizard.Rejected):
            keys.signing("verify", self.fields)
        self.root.chmod(0o755)
        with self.assertRaises(keys.wizard.Rejected):
            keys.signing("keygen", self.fields)

    def test_cancel_and_denied_do_not_leak_material(self):
        panel = keys.KeyPanel(self.window(), "fixture", self.fields["kubeconfig"])
        panel.values["directory"].set(str(self.root))
        with patch("tkinter.messagebox.askokcancel", return_value=False) as confirm, patch.object(keys, "run") as run:
            panel.actions["keygen"].invoke()
            self.idle(panel)
            self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
            run.assert_not_called()
            self.assertIn("отменено", panel.status.get())
        with patch.object(keys, "drafts", side_effect=ValueError("private-data")):
            panel.actions["state"].invoke()
            self.idle(panel)
            self.assertEqual(panel.status.get(), keys.FAILED)
        self.assertFalse(list(self.root.iterdir()))

    def setup_cluster(self):
        tools = self.root / "bin"
        tools.mkdir(mode=0o700)
        api = self.root / "api"
        api.mkdir(mode=0o700)
        (api / keys.draft.NAMESPACE).write_text(json.dumps({"metadata": {"name": keys.draft.NAMESPACE, "uid": "ns"}}))
        source = self.root / "source"
        source.touch(mode=0o600)
        binary = self.root / "keys"
        keys.run(["go", "build", "-o", str(binary), "./cmd/secret-draft-keys"],
                 cwd=keys.wizard.ROOT / "services/internal/secret-broker")
        (tools / "go").write_text('#!/bin/sh\n[ "$1" = run ] && [ "$2" = ./cmd/secret-draft-keys ] || exit 1\n'
                                  'shift 2\nexec ' + shlex.quote(str(binary)) + ' "$@"\n')
        (tools / "kubectl").write_text('#!/bin/sh\nexec python3 -B ' +
                                      shlex.join([str(Path(__file__).resolve()), "--fixture", str(api)]) + ' "$@"\n')
        for path in tools.iterdir():
            path.chmod(0o700)
        environment = patch.dict(os.environ, PATH=str(tools) + os.pathsep + os.environ["PATH"])
        environment.start()
        self.addCleanup(environment.stop)
        initial = self.root / "initial.json"
        keys.run([str(binary), "generate", "--output-file", str(initial)])
        keys.run([str(keys.wizard.ROOT / "tools/install/bootstrap-secret-drafts.sh"), "ensure",
                  "--context", "fixture", "--kubeconfig-file", str(source), "--keyring-file", str(initial)])
        return api

    def execute(self, action):
        review = keys.drafts(action, self.fields)
        return keys.drafts(action, self.fields, review)

    def test_drift_between_confirmation_and_export_rejects_before_reading_backup(self):
        operator = keys.Operator("fixture")
        preview = ("ns", {}, {"revision": 1})
        with patch.object(operator, "snapshot", return_value=("ns", {}, {"revision": 2})), \
                patch.object(operator, "get") as get, self.assertRaises(keys.draft.Rejected):
            operator.export(self.root, expected=preview)
        get.assert_not_called()
        self.assertFalse(list(self.root.iterdir()))

    def test_check_only_confirmation_never_recreates_disappearing_backup(self):
        api = self.setup_cluster()
        approved = keys.drafts("preserve", self.fields)
        self.assertIn("Сверить существующий резерв", approved.details)
        (api / "expire").touch()
        with self.assertRaises((keys.wizard.Rejected, keys.draft.Rejected)):
            keys.drafts("preserve", self.fields, approved)
        self.assertFalse((api / "expire").exists())
        self.assertFalse(list(api.glob("draft-key-backup-*")))

    def test_real_bootstrap_recovery_and_interrupted_rotation(self):
        api = self.setup_cluster()
        (api / "denied").touch()
        with self.assertRaises(keys.wizard.Rejected):
            keys.drafts("state", self.fields)
        (api / "denied").unlink()
        next(api.glob("draft-key-backup-*")).unlink()
        self.execute("preserve")
        _, selected = self.execute("export")
        self.fields["file"] = selected
        self.assertTrue(Path(selected).stat().st_mode & 0o777 == 0o400)
        guard = api / keys.draft.GUARD
        before = guard.read_bytes()
        (api / keys.draft.KEYRING).unlink()
        self.execute("restore")
        self.assertTrue(guard.read_bytes() == before)
        self.assertIn("Сверка пройдена", keys.drafts("state", self.fields)[0])
        _, selected = self.execute("prepare")
        self.fields["file"] = selected
        approved = keys.drafts("rotate", self.fields)
        keys.run([str(self.root / "keys"), "rotate", "--input-file", str(self.root / "initial.json"),
                  "--output-file", str(self.root / "other.json"), "--expected-revision", "1"])
        with self.assertRaises(keys.wizard.Rejected):
            keys.drafts("rotate", dict(self.fields, file=str(self.root / "other.json")), approved)
        self.assertTrue(guard.read_bytes() == before)
        (api / "lost").touch()
        with self.assertRaises(keys.wizard.Rejected):
            keys.drafts("rotate", self.fields, approved)
        message = keys.drafts("state", self.fields)[0]
        self.assertIn("Сверка пройдена", message)
        self.assertIn("ревизия 2", message)
        with self.assertRaises(keys.wizard.Rejected):
            keys.drafts("rotate", self.fields, approved)
        audits = list(self.root.glob("operation-*.json"))
        self.assertEqual(len(audits), 9)
        for value in json.loads(Path(selected).read_bytes())["keys"]:
            self.assertFalse(any(value["material"] in p.read_text() for p in audits))
            self.assertFalse(value["material"] in message + repr(approved))


if __name__ == "__main__":
    unittest.main()
