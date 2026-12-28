"""Эквивалентность мастера и консольных клиентов на синтетических данных."""

import json
from pathlib import Path
import shutil
import subprocess
import tempfile
import time
import unittest
from unittest.mock import patch

import portable_kubernetes as files
import portable_kubernetes_tunnel as tunnel
import portable_wizard as wizard


class DesktopFixture(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        home = patch.object(Path, "home", return_value=self.root)
        home.start()
        self.addCleanup(home.stop)

    def window(self):
        try:
            import tkinter as tk
        except ImportError:
            self.skipTest("Tk unavailable")
        try:
            root = tk.Tk()
        except tk.TclError:
            self.skipTest("Display unavailable")
        root.withdraw()
        self.addCleanup(root.destroy)
        return root

    def idle(self, panel):
        deadline = time.monotonic() + 10
        while panel.pending and time.monotonic() < deadline:
            panel.window.update()
            time.sleep(0.01)
        self.assertFalse(panel.pending)


class MaterialTest(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.source = self.root / "source.json"
        self.source.write_text(json.dumps({"apiVersion": "v1", "kind": "Secret",
            "metadata": {"namespace": "demo", "name": "example"}, "stringData": {"a": "test-private"}}))
        self.source.chmod(0o600)
        self.fields = dict(file=str(self.source), operation="kubernetes.create", admission=str(self.root / "admission"))
        self.view = dict(operation="kubernetes.create", namespace="demo", name="example", generateName="",
                         secretType="Opaque", patchType="", targetRef="target_fixture", materialRef="krs_fixture01",
                         connectionRef="int_fixture", expiresAt="synthetic")
        self.endpoint = dict(tlsServerName="example.invalid", certificateAuthoritySHA256="a"*64)
        self.accepted = (self.view, b"synthetic-permit", self.endpoint, None, None, None)

    def test_digest_matches_exact_cli_output_for_each_operation_and_patch_dialect(self):
        for operation in files.secret.OPERATIONS:
            for dialect in (("MERGE", "STRATEGIC", "JSON") if operation == files.PATCH else ("",)):
                fields = dict(self.fields, operation=operation)
                args = ["--operation", operation]
                if dialect:
                    self.source.write_text("[]" if dialect == "JSON" else "{}")
                    fields.update(name="example", namespace="demo", patch_type=dialect, secret_type="Opaque")
                    args += ["--patch-file", str(self.source), "--patch-type", dialect, "--secret-type", "Opaque",
                             "--name", "example", "--namespace", "demo"]
                else:
                    args += ["--secret-file", str(self.source)]
                result = subprocess.run(["python3", "-I", "-B", files.secret.__file__, "inspect", *args],
                                        capture_output=True, timeout=5, check=True)
                metadata = json.loads(result.stdout)
                actual = files.inspect_file(fields)
                self.assertEqual((actual.digest, actual.size), (metadata["contentSHA256"], metadata["contentBytes"]))
                self.assertNotIn("test-private", str(actual))

    def test_authority_and_material_checked_again_before_network(self):
        with patch.object(files.secret, "admission_input", return_value=self.accepted) as admission, \
                patch.object(files.identity, "dial") as dial:
            approval = files.review(self.fields, "upload")
            self.assertNotIn("test-private", repr(approval))
            self.assertNotIn("synthetic-permit", repr(approval))
            for change in ({"targetRef": "target_other"}, {"name": "other"}):
                admission.return_value = (dict(self.view, **change), *self.accepted[1:])
                with self.assertRaises((wizard.Rejected, files.identity.Rejected)):
                    files.deliver(self.fields, approval)
            admission.return_value = (self.view, b"other-permit", *self.accepted[2:])
            with self.assertRaises(wizard.Rejected):
                files.deliver(self.fields, approval)
            admission.return_value = self.accepted
            self.source.write_text(self.source.read_text().replace("private", "changed"))
            with self.assertRaises(wizard.Rejected):
                files.deliver(self.fields, approval)
            self.source.chmod(0o644)
            with self.assertRaises(files.identity.Rejected):
                files.inspect_file(self.fields)
            dial.assert_not_called()

    def test_actual_tls_upload_ack_loss_unknown_and_observe_without_content(self):
        for kind in ("identity", "secret"):
            fixture = files._module("test_managed_kubernetes_" + ("identity" if kind == "identity" else "resource_material"))
            case = fixture.SetupCLI() if kind == "identity" else fixture.MaterialCLI()
            case.setUpClass()
            try:
                for status in (200, 307):
                    with tempfile.TemporaryDirectory(dir=self.root) as home, patch.object(Path, "home", return_value=Path(home)):
                        case.setUp()
                        if kind == "identity":
                            sample = files._module("test_managed_kubernetes_identity_export").IdentityExport()
                            sample.setUp()
                            self.addCleanup(sample.doCleanups)
                            config = sample.config
                            for name in ("contexts", "users", "clusters"):
                                config[name] = config[name][1:]
                            config["current-context"] = config["contexts"][0]["name"] = "operator-context"
                            case.material.write_text(json.dumps(config))
                        try:
                            def invoke(action, *args):
                                values = dict(self.fields, file=str(case.material), admission=str(args[1]),
                                              operation=files.IDENTITY if kind == "identity" else "kubernetes.create")
                                if action == "observe":
                                    values.pop("file")
                                approved = files.review(values, action)
                                if status == 307:
                                    with self.assertRaises(files.identity.OutcomeUnknown):
                                        files.deliver(values, approved)
                                else:
                                    state = "COMPLETED" if kind == "identity" else "AVAILABLE"
                                    self.assertIn(state, files.deliver(values, approved))
                                if action == "upload":
                                    with self.assertRaises(FileExistsError):
                                        files.deliver(values, approved)
                            with patch.object(case, "invoke", side_effect=invoke):
                                if kind == "identity":
                                    case.run_tls(status)
                                else:
                                    case.tls_case(status=status)
                                    if status == 200:
                                        case.tls_case(action="observe")
                        finally:
                            case.doCleanups()
            finally:
                case.tearDownClass()

    def test_source_with_multiple_contexts_blocked_before_delivery(self):
        sample = files._module("test_managed_kubernetes_identity_export").IdentityExport()
        sample.setUp()
        self.addCleanup(sample.doCleanups)
        view = dict(setupRef="ksu_fixture01", canonicalContext="chosen")
        with self.assertRaises(files.exporter.ExportRejected):
            files.snapshot("upload", view, b"synthetic", {}, sample.source.read_bytes())

    @unittest.skipUnless(shutil.which("kubectl"), "kubectl unavailable")
    def test_local_export_with_no_cluster_and_no_overwrite(self):
        sample = files._module("test_managed_kubernetes_identity_export").IdentityExport()
        sample.setUp()
        self.addCleanup(sample.doCleanups)
        fields = dict(source=str(sample.source), context="chosen", canonical="target")
        info = files.export_context(fields, str(sample.output))
        self.assertEqual(info.digest, wizard.checksum(sample.output.read_bytes()))
        self.assertEqual(json.loads(sample.output.read_text())["current-context"], "target")
        self.assertEqual(sample.output.stat().st_mode & 0o777, 0o600)
        with self.assertRaises(FileExistsError):
            files.export_context(fields, str(sample.output))

    def test_dialog_default_cancel_and_edit_invalidates_review(self):
        panel = files.MaterialPanel(self.window())
        for key, value in self.fields.items():
            panel.values[key].set(value)
        self.assertTrue(panel.actions["upload"].instate(["disabled"]))
        panel.actions["inspect"].invoke()
        self.idle(panel)
        self.assertFalse(panel.actions["upload"].instate(["disabled"]))
        with patch.object(files.secret, "admission_input", return_value=self.accepted), \
                patch("tkinter.messagebox.askokcancel", return_value=False) as confirm, patch.object(files, "deliver") as send:
            panel.actions["upload"].invoke()
            self.idle(panel)
            self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
            self.assertNotIn("test-private", str(confirm.call_args))
            send.assert_not_called()
        panel.values["operation"].set(files.PATCH)
        self.assertTrue(panel.actions["upload"].instate(["disabled"]))
        self.assertEqual(panel.values["digest"].get(), "")


class TunnelTest(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.fields = dict(origin="https://example.invalid", session=str(self.root / "session.json"),
                           token=str(self.root / "token.json"), run="run_fixture01", node="nod_fixture01",
                           stream="kst_fixture01", invocation="inv_fixture01", mapping="0:0")
        self.response = dict(streamRef=self.fields["stream"], invocationRef=self.fields["invocation"],
                             targetRef="target_fixture", resource=dict(namespace="test", name="example"),
                             hardDeadline="test", profile=dict(ports=[dict(port=80, targetPort=8080)],
                             activeConnections=0, maximumActiveConnections=16, admissionReasonCode="",
                             protocol="PORT_FORWARD_SPDY_V1"))

    def read(self):
        raw = json.dumps(self.response).encode()
        with patch.object(subprocess, "run", return_value=subprocess.CompletedProcess([], 0, stdout=raw + b"\n")):
            return tunnel.request("profile", self.fields)

    def test_profile_bounds_command_and_prevents_retargeting(self):
        profile = self.read()
        args = tunnel.command("forward", self.fields, profile=profile)
        self.assertEqual(args[-4:], ["--desktop-profile", profile.digest, "--map", "0:0"])
        self.assertNotIn(self.fields["token"], args)
        for mapping in ("-1:0", "1:123", "0:65536", "0:23 0:44", "0:0 --host 0.0.0.0"):
            with self.assertRaises(wizard.Rejected):
                tunnel.command("forward", dict(self.fields, mapping=mapping), profile=profile)
        for key, value in (("origin", "https://other.invalid"), ("stream", "kst_changed"), ("node", "nod_changed")):
            with self.assertRaises(wizard.Rejected):
                tunnel.command("forward", dict(self.fields, **{key: value}), profile=profile)
        self.response["profile"]["admissionReasonCode"] = "KUBERNETES_ACCESS_DENIED"
        with self.assertRaises(wizard.Rejected):
            tunnel.command("forward", self.fields, profile=self.read())

    def test_no_session_no_network_or_token_leak(self):
        with self.assertRaises(subprocess.CalledProcessError) as failure:
            tunnel.request("list", self.fields)
        self.assertNotIn(self.fields["token"], str(failure.exception))

    def test_dialog_disables_listener_after_target_change(self):
        panel = tunnel.TunnelPanel(self.window())
        for key, value in self.fields.items():
            panel.values[key].set(value)
        with patch.object(tunnel, "request", return_value=self.read()):
            panel.actions["profile"].invoke()
            self.idle(panel)
        self.assertFalse(panel.actions["forward"].instate(["disabled"]))
        with patch("tkinter.messagebox.askokcancel", return_value=False) as confirm, patch.object(tunnel, "forward") as start:
            panel.actions["forward"].invoke()
            self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
            start.assert_not_called()
        panel.values["node"].set("nod_changed")
        self.assertTrue(panel.actions["forward"].instate(["disabled"]))
        self.assertEqual(panel.values["stream"].get(), "")
