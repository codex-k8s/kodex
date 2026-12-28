"""Адресные переходы мастера с синтетическим Kubernetes и изолированным каталогом оператора."""

import json
from pathlib import Path
import re
from unittest.mock import patch

import portable_release_steps as panel
import portable_operation as common
from test_portable_kubernetes import DesktopFixture


class ReleaseSteps(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.kube = self.root / "kube"
        self.kube.touch(mode=0o600)
        self.kube.write_bytes(b"synthetic-material")
        self.plan = self.root / "plan.json"
        self.source = "a" * 40
        self.uid = "10000000-0000-4000-8000-000000000001"
        self.value = {"targets": [{"name": "control-plane", "requested": {"image": "test@sha256:" + "b" * 64}}],
                      "context": "k3d-kodex", "clusterUID": self.uid, "hidden": "do-not-show"}
        panel.wizard.write_json(self.plan, self.value)
        self.view = {"current-context": "k3d-kodex", "contexts": [{"name": "k3d-kodex"}],
                     "clusters": [{"cluster": {"server": "https://synthetic.invalid"}}], "users": [{"user": {}}]}
        self.fields = dict(context="k3d-kodex", kubeconfig=str(self.kube), directory=str(self.root),
                           plan=str(self.plan), mode=panel.MODES["apply"], tool=panel.TOOLS["stable-go-release"][0])
        for obj, name, effect in ((panel.wizard, "kubectl_bytes", lambda *_: json.dumps(self.view).encode()),
                                  (panel.wizard, "namespace_uid", lambda *_: self.uid), (panel, "invoke", self.invoke)):
            mock = patch.object(obj, name, side_effect=effect)
            mock.start()
            self.addCleanup(mock.stop)
        self.calls = []
        self.status = "PASS"

    def invoke(self, argv, *_args, **kwargs):
        if argv[0] == "git":
            return self.source.encode() if argv[1] == "rev-parse" else b""
        self.calls.append(argv)
        self.assertEqual(argv[0], "node")
        self.assertNotIn(str(self.kube), argv)
        self.assertEqual(json.loads(Path(kwargs["kubeconfig"]).read_text()), self.view)
        self.assertNotIn("do-not-show", str(argv))
        if "--output" in argv:
            output = Path(argv[argv.index("--output") + 1])
            panel.wizard.write_json(output, self.value)
        if "--kubeconfig" in argv:
            panel.wizard.write_json(Path(argv[argv.index("--evidence") + 1]), self.value)
            self.link = Path(argv[argv.index("--kubeconfig") + 1])
            self.assertEqual(self.link.resolve(), Path(kwargs["kubeconfig"]))
            path = Path(argv[argv.index("--plan") + 1])
            self.assertNotEqual(path, self.plan)
            self.assertEqual(json.loads(path.read_text()), self.value)
            return b'{"results":[{"status":"PASS"}]}'
        return json.dumps({"status": self.status}).encode()

    def test_closed_actions_use_only_flags_in_their_actual_executor(self):
        for tool, (_, modes, _) in panel.TOOLS.items():
            for mode in modes.split():
                with self.subTest(tool=tool, mode=mode):
                    fields = panel.fields_for(tool, mode)
                    params = {name: "value" for name in fields}
                    argv = panel.arguments(tool, mode, params, "k3d-kodex", self.plan, "b" * 64, self.source, "fixture")
                    source = Path(argv[1]).read_text()
                    if tool == "stable-public-helm":
                        source += (Path(argv[1]).parent / ("stable-system-helm-" +
                                   ("plan" if mode == "plan" else "release") + ".mjs")).read_text()
                    flags = [key for key in argv if key.startswith("--")]
                    self.assertLessEqual(set(flags), set(re.findall(r"--[a-z-]+", source)))
                    self.assertEqual(len(flags), len(set(flags)))
                    if mode in panel.CHANGES:
                        self.assertTrue("--approved-plan-sha" in flags or "--confirm" in flags)
        for args in (("x", "apply"), ("stable-go-release", "continue")):
            with self.assertRaises(panel.wizard.Rejected):
                panel.fields_for(*args)

    def test_real_js_fingerprint_and_safe_plan_summary(self):
        data = self.plan.read_bytes()
        digest, review = panel.plan_details(data)
        native = common.invoke(["node", "--input-type=module", "-e",
            'import { fingerprint } from "./tools/release/stable-inventory.mjs";'
            'import { readFileSync } from "node:fs"; console.log(fingerprint(JSON.parse(readFileSync(0))));'],
            15, payload=data)
        self.assertEqual(native.decode().strip(), digest)
        self.assertIn("control-plane", review)
        self.assertIn("b" * 64, review)
        self.assertNotIn("do-not-show", review)
        with self.assertRaises(panel.wizard.Rejected):
            panel.plan_details(json.dumps(dict(plan=self.value, planSHA256="0" * 64)))

    def test_apply_and_lost_ack_status_do_not_expose_stdout(self):
        review = panel.execute("plan", self.fields)
        self.assertIn(self.uid, review.details)
        self.assertNotIn("do-not-show", review.details)
        self.assertFalse(self.calls)
        report = panel.execute("apply", self.fields, review)
        self.assertIn("проверка шага прошла", report)
        self.assertIn(panel.fingerprint(self.value), self.calls[0])
        self.assertIn("подтвердил завершение", panel.execute("status", self.fields))
        self.status = "UNKNOWN"
        for _ in range(2):
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", self.fields, panel.execute("plan", self.fields))
        self.assertEqual(len(self.calls), 2)
        self.assertIn(common.UNKNOWN, panel.execute("status", self.fields))

    def test_running_scanner_needs_independent_readback(self):
        self.fields.update(tool=panel.TOOLS["artifact-scanner-release"][0])
        self.status = "RUNNING"
        self.assertIsInstance(panel.execute("apply", self.fields, panel.execute("plan", self.fields)), common.Pending)
        self.assertIn("Дождитесь", panel.execute("status", self.fields))
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, panel.execute("plan", self.fields))
        self.status = "PASS"
        self.fields.update(mode=panel.MODES["readback"])
        self.assertIn("проверка шага прошла", panel.execute("apply", self.fields, panel.execute("plan", self.fields)))
        self.assertEqual([argv[2] for argv in self.calls], ["apply", "readback"])

    def test_portable_release_passes_only_pinned_config_and_plan(self):
        self.fields.update(tool=panel.TOOLS["scoped-release"][0], profile="Переносимый Control Center")
        panel.execute("apply", self.fields, panel.execute("plan", self.fields))
        self.assertFalse(self.link.is_symlink())
        self.assertIn("portable-pwa", self.calls[0])

    def test_changed_cluster_executor_material_or_plan_block_effect(self):
        for key in ("source", "uid", "kube", "plan"):
            with self.subTest(key=key):
                review = panel.execute("plan", self.fields)
                if key == "source":
                    self.source = "c" * 40
                elif key == "uid":
                    self.uid = "10000000-0000-4000-8000-000000000002"
                elif key == "kube":
                    self.kube.write_bytes(b"synthetic-new")
                else:
                    panel.wizard.write_json(self.plan, {}, replace=True)
                with self.assertRaises(panel.wizard.Rejected):
                    panel.execute("apply", self.fields, review)
        self.assertFalse(self.calls)
        self.view["users"][0]["user"]["exec"] = {}
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("plan", self.fields)
        for name, value in (("targets", "control-plane,--other"), ("physical-host", "x/y"), ("incident", "-9")):
            with self.assertRaises(panel.wizard.Rejected):
                panel.normalized(name, value)

    def test_gui_cancel_and_revision_change_reset_approval(self):
        dialog = panel.ReleasePanel(self.window(), self.fields["context"], str(self.kube))
        for key, value in self.fields.items():
            dialog.values[key].set(value)
        dialog.start("plan")
        self.idle(dialog)
        self.assertIsInstance(dialog.approved, panel.Review)
        with patch("tkinter.messagebox.askokcancel", return_value=False):
            dialog.start("apply")
        self.assertFalse(self.calls)
        dialog.values["tool"].set(panel.TOOLS["stable-public-identity-plan"][0])
        self.assertEqual(dialog.fields()["mode"], panel.MODES["plan"])
        self.assertTrue(dialog.action_buttons["apply"].instate(("disabled",)))
        self.assertIsNone(dialog.approved)
        dialog.start("plan")
        self.idle(dialog)
        with patch("tkinter.messagebox.askokcancel", return_value=True):
            dialog.start("apply")
            self.idle(dialog)
        self.assertIn("План сохранён", dialog.status.get())
        self.assertEqual(len(self.calls), 1)
