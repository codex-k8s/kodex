"""Полный путь переносимого обновления и частичной установки на синтетической цели."""

from contextlib import contextmanager
import json
import os
from pathlib import Path
import subprocess
import sys
from unittest.mock import patch

import yaml

import bootstrap_upgrade as upgrade
from deployment_profile import Rejected
import portable_operation
import portable_upgrade_delivery as panel
import portable_wizard as wizard
import test_bootstrap_upgrade as native
import test_buildkit_runtime_profile
import test_component_image_profile
import test_kubernetes_api_profile
from test_portable_kubernetes import DesktopFixture


class Delivery(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.fields = dict(context="synthetic", directory=str(self.root), schema="С резервированием",
                           kubeconfig=str(self.root / "kubeconfig"), mirrors="")
        self.fields.update((key, options[0]) for key, (_, options) in panel.POLICY.items())

    def stage(self, key, raw):
        path = self.root / key
        upgrade.write_new(path, raw)
        self.fields[key] = str(path)
        return path

    def action(self, step, action="apply"):
        self.fields["step"] = panel.STEPS[step]
        if action != "apply":
            return panel.execute(action, self.fields)
        review = panel.execute("review", self.fields)
        return panel.execute("apply", self.fields, review)

    @contextmanager
    def target(self, fields):
        yield dict(context=fields["context"], kubeconfig="pinned"), ({}, self.uid, "a" * 40)

    def prepare(self):
        _, ready, (old, new), original, prior = native.UpgradeTests().prepared()
        self.uid, self.ns = original["cluster_uid"], original["namespace_uid"]
        self.stage("previous", old)
        self.stage("target", new)
        self.action("prepare")
        path, = self.root.glob("upgrade-*.yaml")
        self.assertEqual(path.read_bytes(), upgrade.render_bytes(ready))
        self.assertIn("Копия базы", self.action("prepare", "review").details)
        self.fields["render"] = str(path)
        self.assertIn(wizard.checksum(path.read_bytes()), self.action("prepare", "receipt"))
        self.stage("original", json.dumps(original).encode())
        self.fields["receipt-sha"] = wizard.checksum((self.root / "original").read_bytes())
        return native.UpgradeState(ready, prior)

    def capture(self):
        state = self.prepare()

        def run(argv, *_args, **kwargs):
            self.assertEqual(argv[2], upgrade.__file__)
            self.assertEqual(argv[3], "capture")
            self.assertEqual(argv[argv.index("--kubeconfig") + 1], "pinned")
            with patch.object(sys, "argv", argv[2:]), patch.object(state, "discover", create=True), \
                    patch.object(upgrade, "State", return_value=state), patch.object(upgrade, "verify_schemas"), \
                    patch.object(upgrade, "schema_proof", return_value="f" * 64):
                upgrade.main()

        with patch.object(panel, "target", self.target), patch.object(wizard, "namespace_uid", return_value=self.ns), \
                patch.object(panel, "invoke", side_effect=run):
            self.assertIn("после миграции", self.action("capture"))
            self.assertIn("Квитанция", self.action("capture", "receipt"))
            receipt, = self.root.glob("completion-*.json")
            self.fields["receipt-sha"] = wizard.checksum(receipt.read_bytes())
            self.fields["receipt"] = str(receipt)

    def test_exact_cli_bytes_for_image_only_and_no_hidden_migration(self):
        _, _, before, after, profile = native.fixture(upgrade.CURRENT_IMAGE_SCHEMA, upgrade.CURRENT_IMAGE_SCHEMA)
        profile.update(schema=upgrade.IMAGE_SCHEMA, upgrade_kind=upgrade.IMAGE_KIND)
        self.stage("previous", before)
        self.stage("target", after)
        self.stage("profile", json.dumps(profile).encode())
        self.action("prepare")
        path, = self.root.glob("upgrade-*.yaml")
        result = self.root / "native"
        subprocess.run([sys.executable, "-B", upgrade.__file__, "prepare", "--profile", self.fields["profile"],
                        "--previous-render", self.fields["previous"], "--target-render", self.fields["target"],
                        "--output", str(result)], check=True, timeout=30)
        self.assertEqual(path.read_bytes(), result.read_bytes())
        self.assertIn("пяти заданий", self.action("prepare", "review").details)
        with patch.object(panel.completion, "load", return_value={"origin": upgrade.IMAGE_ORIGIN}), \
                patch.object(panel, "invoke") as invoke, self.assertRaises(wizard.Rejected):
            self.fields["receipt-sha"] = wizard.checksum(b"receipt")
            self.stage("receipt", b"receipt")
            self.stage("configuration", b"{}")
            self.fields["render"] = str(path)
            self.action("apply")
        invoke.assert_not_called()

    def test_forward_capture_lost_ack_and_readback_are_scoped(self):
        self.capture()
        self.stage("configuration", json.dumps(dict(schema=wizard.FORMAT, identity="bundled", tls="managed",
                   tls_ipv4="192.0.2.1", context=self.fields["context"], kubeconfig=self.fields["kubeconfig"],
                   render=self.fields["previous"], render_sha256="b" * 64)).encode())
        calls = []

        def run(argv, *_args, **kwargs):
            calls.append(argv)
            self.assertEqual(kwargs["tls"], {"tls_ipv4": "192.0.2.1"})
            self.assertEqual(argv[argv.index("--expected-cluster-uid") + 1], self.uid)
            self.assertEqual(argv[argv.index("--expected-installation-namespace") + 1], self.ns)
            self.assertEqual(argv[argv.index("--bootstrap-completion-sha256") + 1], self.fields["receipt-sha"])
            self.assertIn("--allow-reconciled-bootstrap-completion", argv)
            self.assertNotIn("--parked-queue-receipt", argv)
            if "--preimage-directory" in argv:
                self.assertIn("upgrade", argv)
                raise wizard.Rejected("OPERATION_UNCONFIRMED")
            self.assertIn("readback", argv)
            return b"hidden"

        with patch.object(panel, "target", self.target), patch.object(wizard, "namespace_uid",
                  side_effect=lambda _, key: self.uid if key == "kube-system" else self.ns), \
                patch.object(wizard, "render_options", side_effect=lambda fields: fields), \
                patch.object(panel, "invoke", side_effect=run):
            with self.assertRaisesRegex(wizard.Rejected, "OPERATION_UNCONFIRMED"):
                self.action("apply")
            with self.assertRaisesRegex(wizard.Rejected, "OPERATION_READBACK_REQUIRED"):
                self.action("apply")
            self.assertIn("не подтверждён", self.action("apply", "receipt"))
            self.assertIn("завершена", self.action("observe"))
            self.assertIn("подтвердил", self.action("apply", "receipt"))
            self.assertIn("Повторный запуск", self.action("apply"))
            self.assertEqual(len(calls), 2)
            Path(self.fields["render"]).write_bytes(b"drift")
            with self.assertRaises(Rejected):
                self.action("observe")

    def test_no_access_no_capture_and_no_arbitrary_environment(self):
        self.prepare()
        with patch.object(panel, "target", side_effect=PermissionError), patch.object(panel, "invoke") as invoke, \
                self.assertRaises(PermissionError):
            self.action("capture")
        invoke.assert_not_called()
        with self.assertRaises(wizard.Rejected):
            portable_operation.invoke(["false"], 1, tls={"PATH": "arbitrary"})
        ip = "192.0.2.1"
        actual = portable_operation.invoke([sys.executable, "-c",
            "import os;print(os.environ['KODEX_PUBLIC_TLS_ALLOWED_IPV4_ADDRESSES'])"], 5, tls={"tls_ipv4": ip})
        self.assertEqual(actual.decode().strip(), ip)
        self.fields["receipt-sha"] = "0" * 64
        with self.assertRaises(wizard.Rejected):
            self.action("capture")

    def test_composed_workload_profile_and_exact_cli_flags(self):
        resources, image, _, lock, component = test_component_image_profile.fixture()
        resources += test_kubernetes_api_profile.fixture() + test_buildkit_runtime_profile.fixture()
        self.stage("lock", lock)
        self.stage("component", component)
        self.fields.update(buildkit="nested-userns", api="Исправить", egress="Исправить")
        _, pins = panel.documents("resume", self.fields)
        profile = panel.selected_profile(self.fields, pins)
        raw = yaml.safe_dump_all(resources).encode()
        desired = list(yaml.safe_load_all(profile.render(raw)))
        self.assertEqual(desired[0]["spec"]["template"]["spec"]["containers"][0]["image"], image["image_ref"])
        self.assertEqual(desired[0]["spec"]["template"]["spec"]["securityContext"]["fsGroup"], 10001)
        self.assertIn("nested-userns", desired[-2]["metadata"]["labels"].values())
        input_data = wizard.WorkloadInputs(panel.workloads.STAGE, self.root / "original", wizard.checksum(raw),
                                           inventory_sha256="e" * 64, profile=profile)
        config = dict(context="synthetic", render="prepared", render_sha256="f" * 64, kubeconfig="pinned")
        target = dict(clusterUID="fixture", namespaceUID="fixture")
        for mode in ("workload-resume-plan", "workload-resume"):
            argv = wizard.installation_command(config | profile.options(), mode, self.root, target=target,
                                               completion=(self.root / "receipt", "a" * 64), workload=input_data)
            for flag in ("--repair-egress-secret-access", "--repair-kubernetes-api-endpoints",
                         "--component-image-profile-sha256", "--base-release-lock", "--preserve-observability-profile"):
                self.assertIn(flag, argv)
            self.assertEqual("--expected-resume-inventory-sha256" in argv, mode == "workload-resume")
            self.assertEqual("--resume-check-only" in argv, mode == "workload-resume-plan")
        Path(self.fields["component"]).write_bytes(component + b"\n")
        with self.assertRaises(Rejected):
            profile.render(raw)

    def test_desktop_profiles_and_cancel(self):
        ui = panel.UpgradeDeliveryPanel(self.window(), "synthetic", self.fields["kubeconfig"])
        for step, title in panel.STEPS.items():
            ui.values["step"].set(title)
            self.assertEqual(ui.table.get_children(), panel.REQUIRED[step] + panel.OPTIONAL.get(step, ()))
        ui.approved = panel.Review("resume", "Подтвердите", ())
        with patch("tkinter.messagebox.askokcancel", return_value=False), patch.object(ui, "run") as run:
            ui.start("apply")
        run.assert_not_called()


class NonRegularInputs(DesktopFixture):
    def test_fifo_rejected_before_profile_processing(self):
        fifo = self.root / "no-writer"
        os.mkfifo(fifo, 0o600)
        manifest = self.root / "render.yaml"
        manifest.write_text("---\n")
        for module, call, expected in (
            ("bootstrap_completion", "private_bytes(path)", "PRIVATE_COMPLETION_INPUT_REQUIRED"),
            ("component_image_profile", "read_json(path, 1024)", "COMPONENT_IMAGE_FILE_REJECTED"),
            ("ssh_qualification_profile", "main()", "SSH_QUALIFICATION_CONFIGURATION_REJECTED"),
        ):
            with self.subTest(module=module):
                script = ("from pathlib import Path\nimport sys\nimport " + module + " as profile\n"
                          "from deployment_profile import Rejected\npath = Path(sys.argv[-1])\n"
                          "try: profile." + call + "\nexcept Rejected as exc: print(exc)\n")
                result = subprocess.run([sys.executable, "-B", "-c", script, "--render", str(manifest),
                                         "--configuration", str(fifo)], cwd=wizard.ROOT / "tools/install",
                                        capture_output=True, timeout=4, text=True)
                self.assertEqual(result.returncode, 0, result.stderr[:240])
                self.assertEqual(result.stdout.strip(), expected)

    def test_replaced_render_is_not_truncated(self):
        import ssh_qualification_profile as profile
        manifest = self.root / "render.yaml"
        manifest.write_bytes(b"kind: ConfigMap")
        config = self.root / "configuration"
        config.write_bytes(b"{}")
        args = ["ssh_qualification_profile.py", "--render", str(manifest), "--configuration",
                str(config), "--configuration-sha256", wizard.checksum(config.read_bytes())]

        def replace_before_write(resources, _):
            alternative = self.root / "other"
            alternative.write_bytes(b"replacement")
            alternative.replace(manifest)
            return resources

        with patch.object(sys, "argv", args), patch.object(profile, "transform", side_effect=replace_before_write):
            with self.assertRaisesRegex(Rejected, "SSH_QUALIFICATION_RENDER_REJECTED"):
                profile.main()
        self.assertEqual(manifest.read_bytes(), b"replacement")
