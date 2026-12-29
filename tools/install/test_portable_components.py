"""Штатные проверки состава, синтетические эффекты и отказ до изменения узла."""

import json
import os
from pathlib import Path
import shutil
import subprocess
from unittest.mock import patch

import portable_components as panel
import portable_operation as common
from test_portable_kubernetes import DesktopFixture


class WorkflowCheckout(DesktopFixture):
    """Реальный Git без удалённого репозитория и без пользовательских настроек."""

    def setUp(self):
        super().setUp()
        self.checkout = self.root / "source"
        self.checkout.mkdir()
        self.bin = self.root / "bin"
        self.bin.mkdir()
        for name in ("bash", "git", "dirname", "stat"):
            (self.bin / name).symlink_to(shutil.which(name, path=os.defpath))
        env = patch.dict(os.environ, {"HOME": str(self.root), "PATH": str(self.bin), "LANG": "C"}, clear=True)
        env.start()
        self.addCleanup(env.stop)
        self.git("init", "-q", "--separate-git-dir", str(self.root / "metadata"))
        helper = self.checkout / "tools/install"
        helper.mkdir(parents=True)
        shutil.copy(panel.INSTALL, self.checkout)
        shutil.copy(panel.INSTALL.parent / "tools/install/load-env.sh", helper)
        (self.checkout / ".gitignore").write_text("ignored/\n")
        self.git("add", ".")
        self.git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "Проверка")
        self.sha = self.git("rev-parse", "HEAD").strip()

    def git(self, *args):
        return subprocess.check_output(["git", *args], cwd=self.checkout, timeout=5, text=True)

    def shell(self, source):
        return subprocess.run(["bash", "-c", 'source "$1"; kodex_workflow_revision "$2" ""', "fixture",
                               self.checkout / "tools/install/load-env.sh", source], capture_output=True,
                              text=True, timeout=5)

    def test_archive_cannot_take_parent_revision_or_redirect_checkout(self):
        for folder in ("ignored", "untracked"):
            source = self.checkout / folder
            source.mkdir()
            shutil.copy(panel.INSTALL, source)
            self.assertEqual(self.git("-C", folder, "rev-parse", "HEAD").strip(), self.sha)
            self.assertEqual(self.git("-C", folder, "status", "--porcelain", "--untracked-files=no"), "")
            for overrides in ({}, dict(GIT_DIR=str(self.root / "metadata"), GIT_WORK_TREE=str(source))):
                with patch.dict(os.environ, overrides), patch.object(panel.wizard, "ROOT", source):
                    with self.assertRaises(panel.wizard.Rejected):
                        panel.revision()
                    self.assertNotEqual(self.shell(source).returncode, 0)
        # Файл .git допустим. Навязанный извне рабочий каталог и индекс исключаются.
        with patch.dict(os.environ, dict(GIT_DIR=str(self.root / "missing"), GIT_WORK_TREE=str(self.root),
                                         GIT_INDEX_FILE=str(self.root / "wrong-index"))), \
                patch.object(panel.wizard, "ROOT", self.checkout):
            self.assertEqual(panel.revision(), self.sha)
            self.assertEqual(self.shell(self.checkout).stdout, self.sha)

    def test_all_on_bare_metal_installs_tools_before_checking_main(self):
        # PATH содержит только локальные утилиты. Доступ к сети и кластеру не нужен.
        (self.bin / "git").rename(self.bin / "git-ready")
        host = self.checkout / "tools/install/prepare-host.sh"
        host.write_text('#!/usr/bin/python3 -IS\nfrom pathlib import Path\n'
                        'root = Path.home() / "bin"\n'
                        'for cmd in ("git", "gh"):\n    (root/(cmd+"-ready")).rename(root/cmd)\n')
        host.chmod(0o700)
        gh = self.bin / "gh-ready"
        gh.write_text('#!/bin/bash\n[[ "$1" == api && "$2" == */git/ref/heads/main ]] || exit 1\n'
                      'printf "read" >"$HOME/ref"\nexit 1\n')
        gh.chmod(0o700)
        fields = ("NAMESPACE KUBECONFIG KUBE_CONTEXT SERVER_PUBLIC_IP HOST_OPERATOR_USER ACME_EMAIL INGRESS_CLASS "
                  "CLUSTER_ISSUER OIDC_HOST CONTROL_HOST GRAFANA_HOST HEADLAMP_HOST INGRESS_NAMESPACE INGRESS_POD_NAME "
                  "KEYCLOAK_ADMIN_USERNAME KEYCLOAK_ADMIN_INITIAL_PASSWORD OWNER_USERNAME OWNER_EMAIL OWNER_INITIAL_PASSWORD "
                  "OIDC_CONNECT_ADDRESS OIDC_TARGET_PORT OIDC_TLS_SERVER_NAME OIDC_NAMESPACE OIDC_POD_NAME OIDC_POD_COMPONENT "
                  "REGISTRY_HOST PROMOTED_PULL_HOST GITHUB_ARC_TOKEN GITHUB_OWNER_PAT PUBLIC_TLS_ALLOWED_IPV4_ADDRESSES "
                  "S3_ENDPOINT S3_REGION S3_BUCKET S3_ACCESS_KEY S3_SECRET_KEY PUBLIC_IPV4_CIDR")
        values = dict.fromkeys(fields.split(), "synthetic")
        values.update(INSTALL_MODE="bare-metal", NAMESPACE="kodex-system")
        env = panel.write(self.root, "configuration", "".join(f"KODEX_{k}={v}\n" for k, v in values.items()).encode())
        result = subprocess.run([self.checkout / "install.sh", "--components", "all", "--non-interactive",
                                 "--env-file", env], capture_output=True, timeout=8)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(b"GitHub main revision unavailable or changed", result.stderr)
        self.assertEqual((self.root / "ref").read_text(), "read")
        self.assertFalse((self.checkout / ".kodex-material").exists())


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

    def test_helm_driver_checked_before_plan_and_after_confirmation(self):
        with patch.dict(os.environ, HELM_DRIVER="secrets"):
            review = panel.install("plan", self.fields)
        self.kubectl.reset_mock()
        self.identity.reset_mock()
        for driver in ("configmap", "configmaps", "sql", "memory", "unknown-driver"):
            with self.subTest(driver=driver), patch.dict(os.environ, HELM_DRIVER=driver), patch.object(panel, "invoke") as run:
                for action in ("plan", "apply"):
                    with self.assertRaisesRegex(common.UnsupportedHelmStorage, "^HELM_STORAGE_UNSUPPORTED$"):
                        panel.install(action, self.fields, review)
                run.assert_not_called()
        self.kubectl.assert_not_called()
        self.identity.assert_not_called()
        self.assertEqual(set(self.root.iterdir()), {self.env, self.root / "kube"})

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
