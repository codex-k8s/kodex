"""Сверка мастера и CLI на общем наборе синтетических слоёв OCI без доступа к кластеру."""

from contextlib import redirect_stderr, redirect_stdout
import importlib.util
import io
import json
import os
from pathlib import Path
import stat
import subprocess
from types import SimpleNamespace
from unittest.mock import patch

import portable_image_evidence as panel
from test_portable_kubernetes import DesktopFixture

diagnostic = panel.diagnostic
spec = importlib.util.spec_from_file_location(
    "image_diagnostic_fixture", Path(diagnostic.__file__).with_name("test_read_image_vulnerabilities.py"))
fixtures = importlib.util.module_from_spec(spec)
spec.loader.exec_module(fixtures)


class ImageEvidenceTests(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.select(risk=True)
        self.denied = None
        self.resources = dict(zip(("pod", "replicaset", "deployment"), fixtures.chain()))
        self.calls = []
        self.view = {"current-context": panel.CONTEXT,
                     "contexts": [{"name": panel.CONTEXT, "context": {"user": "fixture", "cluster": "fixture"}}],
                     "clusters": [{"name": "fixture", "cluster": {"server": "https://synthetic.invalid"}}],
                     "users": [{"name": "fixture", "user": {"token": "private-marker"}}]}
        self.content = self.enterContext(patch.object(panel.wizard, "input_bytes",
                                                     return_value=fixtures.encoded(self.view)))
        self.local = self.enterContext(patch.object(panel.wizard, "kubectl_bytes",
                                                   side_effect=lambda *_: fixtures.encoded(self.view)))
        info = SimpleNamespace(st_mode=stat.S_IFREG | 0o600, st_uid=os.getuid())
        self.enterContext(patch.object(diagnostic, "os", SimpleNamespace(
            lstat=lambda path: info if path == panel.KUBECONFIG else os.lstat(path),
            getuid=os.getuid, environ={"PATH": "/fixture"})))
        self.cli = False
        self.snapshots = set()
        self.enterContext(patch.object(diagnostic.subprocess, "run", side_effect=self.kubectl))

    def select(self, risk):
        self.fixture = fixtures.Evidence(risk=risk)
        self.fields = dict(context=panel.CONTEXT, kubeconfig=panel.KUBECONFIG, deployment_uid=fixtures.DEP_UID,
                           artifact_ref=fixtures.ARTIFACT, image_digest=fixtures.IMAGE,
                           evidence_manifest_digest=self.fixture.manifest_digest(),
                           vulnerability_sha256=self.fixture.sha, projection_sha256=self.fixture.projection_sha,
                           admission_receipt_sha256=self.fixture.receipt_sha,
                           risk_acceptance_sha256=self.fixture.risk_sha)

    def kubectl(self, command, **options):
        self.assertEqual(command[:6], ["kubectl", "--context", panel.CONTEXT, "--namespace", "kodex-system",
                                       "--request-timeout=10s"])
        path = options["env"]["KUBECONFIG"]
        if self.cli:
            self.assertEqual(path, panel.KUBECONFIG)
        else:
            self.assertNotEqual(path, panel.KUBECONFIG)
            self.snapshots.add(path)
            self.assertEqual(Path(path).read_bytes(), fixtures.encoded(self.view))
            self.assertEqual(stat.S_IMODE(Path(path).stat().st_mode), 0o600)
        self.assertEqual(options["stderr"], subprocess.DEVNULL)
        args = command[6:]
        self.calls.append(args[0])
        if self.denied == args[0]:
            return subprocess.CompletedProcess(command, 1, b"private-marker", b"private-marker")
        if args[0] == "get":
            value = [self.resources["pod"]["name"]] if args[1] == "pods" else self.resources[args[1]]
            raw = fixtures.encoded(value)
        else:
            self.assertEqual(args[:5], ["exec", self.resources["pod"]["name"], "--container", "registry", "--"])
            self.assertEqual(args[8], "evidence-readback")
            path = args[-2]
            if path.endswith("/link"):
                raw = self.fixture.manifest_digest().encode()
            elif path.endswith("/" + self.fixture.manifest_digest()[7:] + "/data"):
                raw = fixtures.encoded(self.fixture.document)
            else:
                raw = self.fixture.read(path, int(args[-1]))
        return subprocess.CompletedProcess(command, 0, raw)

    def assert_private(self, text):
        for marker in ("private-marker", "Private human", "usr_privateactor", "private.invalid", "locations",
                       "decidedByActor", "rawReport", "synthetic-public-key", "synthetic-not-a-signature-proof"):
            self.assertNotIn(marker, text)

    def test_exact_cli_and_panel_result_with_and_without_risk(self):
        for risk in (False, True):
            with self.subTest(risk=risk):
                self.select(risk)
                argv = []
                for key, value in self.fields.items():
                    if value:
                        argv.extend(("--" + key.replace("_", "-"), value))
                out, err = io.StringIO(), io.StringIO()
                with patch.object(self, "cli", True), redirect_stdout(out), redirect_stderr(err):
                    self.assertEqual(diagnostic.main(argv), 0)
                self.assertEqual(err.getvalue(), "")
                expected = json.loads(out.getvalue())
                self.calls.clear()
                message, report = panel.verify(self.fields)
                self.assertEqual(report, expected)
                self.assertEqual(len(self.snapshots), 1)
                self.assertFalse(Path(self.snapshots.pop()).exists())
                self.assertEqual(self.calls.count("exec"), 3 + len(diagnostic.ENTRIES))
                self.assertEqual(report["riskAcceptancePresent"], risk)
                self.assertIn("Подпись не проверялась", message)
                text = panel.details(report)
                self.assertIn("Блокирующих · 2", text)
                self.assertIn("Без исправления · 1", text)
                self.assertIn("Исключённых · 1", text)
                self.assertIn("GHSA-abcd-2345-vwx8", text)
                self.assert_private(message + text + out.getvalue())

    def test_unsupported_target_and_invalid_inputs_stop_before_local_read(self):
        for key in self.fields:
            with self.subTest(key=key):
                self.assertIsNone(panel.verify(dict(self.fields, **{key: "private-marker"}))[1])
        self.content.assert_not_called()
        self.local.assert_not_called()
        self.assertEqual(self.calls, [])

    def test_snapshot_is_private_and_never_a_cli_target_override(self):
        private = self.root / "private"
        private.write_bytes(fixtures.encoded(self.view))
        private.chmod(0o644)
        options = SimpleNamespace(**self.fields)
        with self.assertRaisesRegex(diagnostic.Rejected, "INVALID_KUBECONFIG_METADATA"):
            diagnostic.diagnostic_result(options, _snapshot=str(private))
        private.chmod(0o600)
        options.kubeconfig = str(private)
        with self.assertRaisesRegex(diagnostic.Rejected, "INVALID_REGISTRY_BINDING"):
            diagnostic.diagnostic_result(options, _snapshot=str(private))
        args = [arg for key, value in self.fields.items() for arg in ("--" + key.replace("_", "-"), value)]
        error = io.StringIO()
        with redirect_stderr(error), self.assertRaises(SystemExit) as result:
            diagnostic.main([*args, "--snapshot", "private-marker"])
        self.assertEqual(result.exception.code, 2)
        self.assert_private(error.getvalue())
        self.assertEqual(self.calls, [])

    def test_disabled_tls_and_external_login_handlers_refused_before_registry(self):
        for key in ("exec", "auth-provider", "as", "as-groups", "as-uid", "as-user-extra", "tokenFile"):
            self.local.reset_mock()
            self.view["users"][0]["user"] = {key: {}}
            with patch.object(panel.wizard, "input_bytes", return_value=fixtures.encoded(self.view)):
                self.assertIsNone(panel.verify(self.fields)[1])
                self.local.assert_not_called()
            # Подмена пользователя уже в снимке также запрещена до сетевых запросов.
            self.assertIsNone(panel.verify(self.fields)[1])
            self.local.assert_called_once()
        self.view["users"][0]["user"] = {}
        self.view["clusters"][0]["cluster"]["insecure-skip-tls-verify"] = True
        self.assertIsNone(panel.verify(self.fields)[1])
        self.assertEqual(self.calls, [])

    def test_snapshot_rejects_external_proxy_or_non_static_identity_before_registry(self):
        for target, key, value in (
                ("cluster", "proxy-url", "https://proxy.invalid"),
                ("cluster", "certificate-authority", "/external/ca"),
                ("user", "client-key", "/external/key"),
                ("user", "client-certificate", "/external/cert"),
                ("user", "token", "")):
            with self.subTest(key=key):
                row = self.view[target + "s"][0][target]
                with patch.dict(row, {key: value}):
                    self.assertIsNone(panel.verify(self.fields)[1])
                self.assertEqual(self.calls, [])

    def test_read_and_exec_permission_denials_never_disclose_output_or_retry(self):
        for verb in ("get", "exec"):
            self.calls.clear()
            self.denied = verb
            message, report = panel.verify(self.fields)
            self.assertIsNone(report)
            self.assertIn("pods/exec", message)
            self.assert_private(message)
            self.assertEqual(self.calls.count(verb), 1)
            self.assertEqual(self.calls[-1], verb)

    def test_changed_connection_or_owner_drops_result(self):
        self.content.side_effect = [fixtures.encoded(self.view)] * 3 + [b"after"]
        self.assertIsNone(panel.verify(self.fields)[1])
        self.assertTrue(self.snapshots)
        self.content.side_effect = None
        self.calls.clear()
        self.resources["deployment"]["uid"] = "99999999-9999-9999-9999-999999999999"
        message, report = panel.verify(self.fields)
        self.assertIn("UID", message)
        self.assertIsNone(report)
        self.assertNotIn("exec", self.calls)

    def test_unmatched_pins_and_changed_source_never_expose_partial_report(self):
        for key in ("projection_sha256", "admission_receipt_sha256", "vulnerability_sha256", "risk_acceptance_sha256"):
            with self.subTest(key=key):
                self.assertEqual(panel.verify(dict(self.fields, **{key: "f"*64})), (panel.MISMATCH, None))
        self.fixture.blobs["sha256:" + self.fixture.sha] = b"private-marker"
        self.assertEqual(panel.verify(self.fields), (panel.MISMATCH, None))

    def test_hidden_panel_cancel_progress_invalidation_and_failure(self):
        dialog = panel.ImageEvidencePanel(self.window(), panel.CONTEXT, panel.KUBECONFIG)
        for key, value in self.fields.items():
            dialog.values[key].set(value)
        click = dialog.actions["verify"].invoke
        with patch("tkinter.messagebox.askokcancel", return_value=False) as confirm:
            click()
            self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
            self.assertIn(fixtures.DEP_UID, confirm.call_args.args[1])
            self.assert_private(str(confirm.call_args))
            self.content.assert_not_called()
        with patch("tkinter.messagebox.askokcancel", return_value=True):
            click()
            self.assertTrue(dialog.pending)
            self.assertTrue(dialog.actions["verify"].instate(("disabled",)))
            self.idle(dialog)
            self.assertIn("Блокирующих · 2", dialog.output.get("1.0", "end"))
            self.assert_private(dialog.output.get("1.0", "end"))
            dialog.values["projection_sha256"].set("f"*64)
            self.assertFalse(dialog.output.get("1.0", "end").strip())
            self.denied = "exec"
            click()
            self.idle(dialog)
            self.assertIn("pods/exec", dialog.status.get())
            self.assert_private(dialog.status.get())
            self.assertFalse(dialog.output.get("1.0", "end").strip())
            self.assertIsNone(dialog.timer)
