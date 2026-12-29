"""Штатные проверки состава, синтетические эффекты и отказ до изменения узла."""

import json
from pathlib import Path
from unittest.mock import patch

import portable_components as panel
import portable_operation as common
from test_portable_kubernetes import DesktopFixture


class Components(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.env = self.root / "configuration"
        self.env.touch(mode=0o600)
        kube = panel.write(self.root, "kube", b"private-synthetic")
        self.config = dict(KODEX_INSTALL_MODE="existing-kubernetes", KODEX_NAMESPACE="kodex-system",
                           KODEX_KUBECONFIG=str(kube), KODEX_KUBE_CONTEXT="synthetic",
                           KODEX_MATERIAL_DIRECTORY=str(self.root / "material"))
        self.fields = dict.fromkeys(panel.PARTS, "0")
        self.fields.update(trust="1", directory=str(self.root), env=str(self.env), surfaces="Из файла", access="0")
        self.save()
        self.uid = "10000000-0000-4000-8000-000000000001"
        view = {"current-context": "synthetic", "contexts": [{"name": "synthetic", "context": {"cluster": "test", "user": "test"}}],
                "clusters": [{"name": "test", "cluster": {"server": "https://synthetic.invalid"}}], "users": [{"name": "test", "user": {"token": "synthetic-value"}}]}
        mock = patch.object(panel.wizard, "kubectl_bytes", return_value=json.dumps(view).encode())
        self.kubectl = mock.start()
        self.addCleanup(mock.stop)
        identity = patch.object(panel.wizard, "namespace_uid", return_value=self.uid)
        self.identity = identity.start()
        self.addCleanup(identity.stop)
        self.calls = []

    def save(self):
        self.env.write_text("".join(f"{key}={value}\n" for key, value in self.config.items()))

    def simulate(self, argv, *args, **kwargs):
        if "--check-configuration" in argv:
            return common.invoke(argv, *args, **kwargs)
        self.calls.append(argv)
        data = panel.parse(Path(argv[2]).read_bytes())
        self.assertNotEqual(data["KODEX_KUBECONFIG"], self.config["KODEX_KUBECONFIG"])
        self.assertEqual(argv[3:5], ["--non-interactive", "--components"])
        self.assertNotIn("synthetic-value", str(argv))
        release = "Kodex exact release completed: source_sha=" + "a" * 40 + " build_run_id=11 render_run_id=12\n"
        return (release + "Kodex installation completed: mode=existing-kubernetes components=" + argv[5] + "\n").encode()

    def test_native_install_configuration_rejects_bad_dependencies_before_contact(self):
        for fields in (dict(self.fields, arc="1"), dict(self.fields, management="1"),
                       dict(self.fields, **{"cert-manager": "1"}), dict(self.fields, secrets="1"),
                       dict(self.fields, registry="1"), dict(self.fields, trust="0")):
            with self.assertRaises(panel.wizard.Rejected):
                panel.install("plan", fields)
        self.kubectl.assert_not_called()
        self.assertFalse((self.root / "material").exists())
        self.assertEqual(set(self.root.iterdir()), {self.env, self.root / "kube"})

    def test_install_configuration_is_data_and_cannot_override_executor(self):
        for tail in ("KODEX_TARGET_KUBECTL=/synthetic", "KODEX_KUBE_CONTEXT=other", "PATH=/synthetic",
                     "KODEX_ACME_EMAIL=$(synthetic)", "KODEX_ACME_EMAIL=synthetic\x00"):
            self.save()
            with self.env.open("a") as stream:
                stream.write(tail + "\n")
            with self.assertRaises(panel.wizard.Rejected):
                panel.install("plan", self.fields)
        self.save()
        self.env.chmod(0o644)
        with self.assertRaises(panel.wizard.Rejected):
            panel.install("plan", self.fields)
        self.kubectl.assert_not_called()

    def test_all_cluster_components_share_closed_install_and_publish_safe_result(self):
        for key in ("ACME_EMAIL INGRESS_CLASS OIDC_HOST CONTROL_HOST GRAFANA_HOST HEADLAMP_HOST CLUSTER_ISSUER "
                    "INGRESS_NAMESPACE INGRESS_POD_NAME KEYCLOAK_ADMIN_USERNAME KEYCLOAK_ADMIN_INITIAL_PASSWORD "
                    "OWNER_USERNAME OWNER_EMAIL OWNER_INITIAL_PASSWORD OIDC_CONNECT_ADDRESS OIDC_TARGET_PORT "
                    "REGISTRY_HOST PROMOTED_PULL_HOST GITHUB_ARC_TOKEN GITHUB_OWNER_PAT OIDC_TLS_SERVER_NAME "
                    "OIDC_NAMESPACE OIDC_POD_NAME OIDC_POD_COMPONENT PUBLIC_TLS_ALLOWED_IPV4_ADDRESSES "
                    "S3_ENDPOINT S3_REGION S3_BUCKET S3_ACCESS_KEY S3_SECRET_KEY PUBLIC_IPV4_CIDR").split():
            self.config["KODEX_" + key] = "synthetic.invalid" if key.endswith("HOST") else "synthetic-value"
        self.save()
        fields = self.fields | dict.fromkeys(list(panel.PARTS)[1:], "1") | {"surfaces": "С Grafana"}
        with patch.object(panel, "revision", return_value="a" * 40), patch.object(panel, "invoke", side_effect=self.simulate):
            approved = panel.install("plan", fields)
            self.assertNotIn("synthetic-value", approved.details)
            self.assertIn("С Grafana", approved.details)
            self.assertIn(self.uid, approved.details)
            self.assertFalse(self.calls)
            message = panel.install("apply", fields, approved)
            self.assertIn("№11", message)
            self.assertIn("№12", message)
            self.assertIn("подтвердил", panel.install("status", fields))
            self.assertEqual(self.calls[0][5:], [",".join(list(panel.PARTS)[1:]), "--expected-workflow-sha", "a" * 40])
            self.assertFalse(Path(self.calls[0][2]).exists())
            for path in self.root.glob("components-*.json"):
                self.assertEqual(set(json.loads(path.read_bytes())), {"action", "attempt", "time", "state", "scope", "evidence"})
                self.assertNotIn("synthetic-value", path.read_text())

    def test_drift_rejects_write_and_unknown_result_prevents_replay(self):
        with patch.object(panel, "invoke", side_effect=self.simulate):
            review = panel.install("plan", self.fields)
            self.identity.return_value = "20000000-0000-4000-8000-000000000001"
            with self.assertRaises(panel.wizard.Rejected):
                panel.install("apply", self.fields, review)
            self.identity.return_value = self.uid
            self.config["KODEX_S3_ACCESS_KEY"] = "synthetic-value"
            self.save()
            with self.assertRaises(panel.wizard.Rejected):
                panel.install("apply", self.fields, review)
            self.assertFalse(self.calls)
            review = panel.install("plan", self.fields)
        def fail(argv, *args, **kwargs):
            if "--check-configuration" in argv:
                return common.invoke(argv, *args, **kwargs)
            self.calls.append(argv)
            raise PermissionError("synthetic-private-diagnostic")
        with patch.object(panel, "invoke", side_effect=fail):
            with self.assertRaises(PermissionError):
                panel.install("apply", self.fields, review)
            self.assertIn(common.UNKNOWN, panel.install("status", self.fields))
            with self.assertRaisesRegex(panel.wizard.Rejected, "OPERATION_READBACK_REQUIRED"):
                panel.install("apply", self.fields, review)
            self.assertEqual(len(self.calls), 1)

    def test_namespace_replacement_during_installation_cannot_be_confirmed(self):
        def replace(argv, *args, **kwargs):
            result = self.simulate(argv, *args, **kwargs)
            if "--check-configuration" not in argv:
                self.identity.side_effect = lambda _, name: self.uid if name == "kube-system" else "20000000-0000-4000-8000-000000000002"
            return result

        with patch.object(panel, "invoke", side_effect=replace):
            review = panel.install("plan", self.fields)
            with self.assertRaises(panel.wizard.Rejected):
                panel.install("apply", self.fields, review)
            self.assertIn(common.UNKNOWN, panel.install("status", self.fields))
            review = panel.install("plan", self.fields)
            with self.assertRaisesRegex(panel.wizard.Rejected, "OPERATION_READBACK_REQUIRED"):
                panel.install("apply", self.fields, review)
            self.assertEqual(len(self.calls), 1)

    def test_external_connection_source_rejected_before_namespace_read(self):
        view = json.loads(self.kubectl.return_value)
        view["users"][0]["user"] = {"tokenFile": "/fixture/variable"}
        self.kubectl.return_value = json.dumps(view).encode()
        with self.assertRaises(panel.wizard.Rejected):
            panel.install("plan", self.fields)
        self.identity.assert_not_called()

    def test_host_gate_refuses_wrong_mode_and_absent_second_login(self):
        fields = self.fields | {"host": "1", "trust": "0"}
        with self.assertRaises(panel.wizard.Rejected):
            panel.install("plan", fields)
        self.config.update(KODEX_INSTALL_MODE="bare-metal", KODEX_SERVER_PUBLIC_IP="192.0.2.1",
                           KODEX_HOST_OPERATOR_USER="operator")
        self.save()
        def local(argv, *args, **kwargs):
            if "--check-configuration" in argv:
                return common.invoke(argv, *args, **kwargs)
            self.calls.append(argv)
        with patch.object(panel, "machine", return_value=("synthetic", "node", "boot")), \
                patch.object(panel, "invoke", side_effect=local):
            with self.assertRaises(panel.wizard.Rejected):
                panel.install("plan", fields)
            fields["access"] = "1"
            panel.install("apply", fields, panel.install("plan", fields))
            panel.install("status", fields)
            self.assertEqual([cmd[2] for cmd in self.calls], ["preflight", "preflight", "apply", "readback"])
            self.kubectl.assert_not_called()

    def test_reset_requires_backup_and_exact_machine_never_executes_real_reset(self):
        backup = panel.write(self.root, "backup", b"synthetic-only")
        fields = dict(directory=str(self.root), machine="synthetic", confirmation="DESTROY-KODEX-HOST", empty="1",
                      access="1", backup=str(backup), digest=panel.wizard.checksum(backup.read_bytes()))
        with patch.object(panel, "machine", return_value=("synthetic", "node", "boot")) as target, \
                patch.object(panel, "invoke") as invoke:
            for key in ("access", "empty", "machine", "digest", "confirmation"):
                with self.assertRaises(panel.wizard.Rejected):
                    panel.reset("plan", fields | {key: ""})
            review = panel.reset("plan", fields)
            target.return_value = ("synthetic", "other", "boot")
            with self.assertRaises(panel.wizard.Rejected):
                panel.reset("apply", fields, review)
            invoke.assert_not_called()
            target.return_value = ("synthetic", "node", "boot")
            with patch.object(panel.os.path, "lexists", return_value=False):
                panel.reset("apply", fields, review)
            invoke.assert_called_once_with([str(panel.RESET), "--confirm-destroy", "DESTROY-KODEX-HOST"], 1800)

    def test_dialog_invalidation_and_cancel_do_not_write(self):
        dialog = panel.ComponentsPanel(self.window(), str(self.root))
        dialog.values["trust"].set("1")
        dialog.values["env"].set(str(self.env))
        with patch.object(panel, "invoke", side_effect=self.simulate), \
                patch("tkinter.messagebox.askokcancel", return_value=False) as confirm:
            dialog.action_buttons["plan"].invoke()
            self.idle(dialog)
            self.assertTrue(dialog.approved)
            dialog.action_buttons["apply"].invoke()
            self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
            dialog.values["arc"].set("1")
            self.assertFalse(dialog.approved)
            self.assertFalse(self.calls)
