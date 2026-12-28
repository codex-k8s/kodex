"""Проверки доставки доверия и восстановления прерванного шага без живой цели."""

from contextlib import contextmanager
import json
from pathlib import Path
import re
from unittest.mock import patch

import portable_trust_delivery as panel
from test_portable_kubernetes import DesktopFixture


class TrustDelivery(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.uid = "10000000-0000-4000-8000-000000000001"
        self.fields = dict(context="synthetic", directory=str(self.root), source=str(self.root), revision="f" * 40,
                           registry=panel.REGISTRIES[0], executor="", **{"status-job": "authority-freshness-test"})
        for key in (*panel.TITLES, "kubeconfig"):
            path = self.root / key
            panel.wizard.write_json(path, {"key": key, "private": "do-not-log"})
            self.fields[key] = str(path)
        keys = self.root / "material"
        keys.mkdir(mode=0o700)
        for key in panel.MATERIAL:
            panel.wizard.write_json(keys / key, "do-not-log")
        self.fields["material"] = str(keys)
        self.calls = []
        self.reply = None
        self.hashes = {"kubeconfigSHA256": "3" * 64}
        for obj, name, effect in ((panel, "target", self.target), (panel, "invoke", self.invoke),
                                  (panel.wizard, "sealed_connection", self.sealed),
                                  (panel.wizard, "namespace_uid", lambda *_: self.uid)):
            mock = patch.object(obj, name, side_effect=effect)
            mock.start()
            self.addCleanup(mock.stop)

    @contextmanager
    def sealed(self, fields):
        yield dict(context=fields["context"], kubeconfig="pinned"), self.hashes.copy()

    @contextmanager
    def target(self, fields):
        with self.sealed(fields) as (pinned, hashes):
            yield pinned, (hashes, self.uid, "a" * 40)

    def invoke(self, argv, *_args, **kwargs):
        self.assertEqual(kwargs["kubeconfig"], "pinned")
        self.calls.append(argv)
        if argv[2] == "plan":
            path = Path(argv[argv.index("--plan" if "--plan" in argv else "--output") + 1])
            self.fields["plan"] = str(path)
            self.plan = dict(intent="opaque", targets=[dict(name="example")], deploymentUID=self.uid, steps=[1],
                             source=dict(imageRef="registry/issuer@sha256:" + "a" * 64), hidden="do-not-log")
            panel.wizard.write_json(path, self.plan)
            sha = panel.fingerprint(self.plan)
            if "--evidence" in argv:
                self.assertEqual(argv[argv.index("--evidence") + 1], str(path.with_suffix(".jsonl")))
            if "sidecar" in argv[1]:
                return f"Authority sidecar plan: {sha}\n".encode()
            if "source-delivery" in argv[1]:
                return f"Authority source delivery plan: {sha}\n".encode()
            return json.dumps(dict(status="PLAN_ONLY" if "publisher-image" in argv[1] else "PLANNED",
                                   planSHA256=sha)).encode()
        if self.reply is None:
            raise panel.wizard.Rejected("OPERATION_UNCONFIRMED")
        return json.dumps(dict(self.reply, hidden="do-not-log")).encode()

    def action(self, tool, step, action="apply"):
        self.fields.update(tool=panel.TOOLS[tool][0], step=panel.STEPS[step])
        if action != "apply":
            return panel.execute(action, self.fields)
        review = panel.execute("review", self.fields)
        self.assertNotIn("do-not-log", review.details)
        self.assertNotIn("do-not-log", repr(review))
        result = panel.execute("apply", self.fields, review)
        self.assertNotIn("do-not-log", result)
        return result

    def test_only_declared_flags_and_inputs_for_each_executor(self):
        for tool, (_, program, steps) in panel.TOOLS.items():
            source = (panel.wizard.ROOT / "tools/release" / (program + ".mjs")).read_text()
            for step in steps.split():
                with self.subTest(tool=tool, step=step):
                    files, _ = panel.inputs(tool, step, self.fields)
                    path = self.root / "attempt.json"
                    argv = panel.arguments(tool, step, self.fields, files, path, "b" * 64, self.uid, self.uid)
                    self.assertEqual(argv[0], "node")
                    self.assertEqual(Path(argv[1]).name, program + ".mjs")
                    self.assertEqual(argv[2], step)
                    self.assertIn("'" + step + "'", source)
                    self.assertTrue(set(argv[3::2]) <= set(re.findall("--[a-z0-9-]+", source)))
                    self.assertEqual(len(argv[3::2]), len(set(argv[3::2])))
                    self.assertEqual(step in panel.CHANGES, "--confirm" in argv or "--approved-plan-sha" in argv)
                    if "--confirm" in argv:
                        self.assertIn(argv[argv.index("--confirm") + 1], source)
                    self.assertNotIn("--k3s-sudo", argv)
                    self.assertNotIn("do-not-log", repr(argv))
        with self.assertRaises(panel.wizard.Rejected):
            panel.arguments("schema", "rollback", self.fields, {}, self.root, "", "", "")

    def test_migration_waits_for_matching_readback_without_another_create(self):
        for tool, check in (("schema", "observe"), ("migration", "status")):
            self.action(tool, "plan")
            self.reply = dict(status="RUNNING")
            self.assertIsInstance(self.action(tool, "apply"), panel.Pending)
            self.assertIn("принял", self.action(tool, "apply", "receipt"))
            with self.assertRaises(panel.wizard.Rejected):
                self.action(tool, "apply")
            self.reply = dict(status="PASS", migrationVersion="20261115000200")
            self.assertIn("20261115000200", self.action(tool, check))
            self.assertIn("подтвердил", self.action(tool, "apply", "receipt"))
            self.assertIn("Повторный запуск не выполнялся", self.action(tool, "apply"))
        self.assertEqual(sum(call[2] == "apply" for call in self.calls), 2)

    def test_login_unknown_does_not_repeat_or_print_material(self):
        self.action("material", "plan")
        self.reply = dict(status="MATERIAL_STAGED", planSHA256=panel.fingerprint(self.plan))
        self.action("material", "apply")
        self.reply = None
        with self.assertRaises(panel.wizard.Rejected):
            self.action("material", "activate-login")
        self.reply = dict(status="LOGIN_RECONCILIATION_REQUIRED", planSHA256=panel.fingerprint(self.plan))
        self.assertIsInstance(self.action("material", "status"), panel.Pending)
        with self.assertRaises(panel.wizard.Rejected):
            self.action("material", "activate-login")
        self.assertEqual(sum(call[2] == "activate-login" for call in self.calls), 1)
        for path in self.root.glob("trust-*"):
            if str(path) != self.fields["plan"]:
                self.assertNotIn("do-not-log", path.read_text())

    def test_image_unknown_requires_before_or_ready(self):
        self.action("image", "plan")
        with self.assertRaises(panel.wizard.Rejected):
            self.action("image", "apply")
        self.reply = dict(type="OBSERVED", deploymentUID=self.uid, state="CONVERGING")
        self.assertIsInstance(self.action("image", "status"), panel.Pending)
        with self.assertRaises(panel.wizard.Rejected):
            self.action("image", "apply")
        self.reply["state"] = "BEFORE"
        self.action("image", "status")
        self.reply["state"] = "READY"
        self.assertIn("готов", self.action("image", "apply"))
        self.assertEqual(sum(call[2] == "apply" for call in self.calls), 2)

    def test_sidecar_waits_for_observation_and_binary_readback(self):
        self.action("sidecar", "plan")
        self.reply = dict(intent="opaque", status="APPLIED", targets=[dict(name="example", spec="AFTER", ready=True)])
        self.assertIsInstance(self.action("sidecar", "apply"), panel.Pending)
        self.assertIn("проверены", self.action("sidecar", "observe"))
        self.reply["targets"][0]["spec"] = "BEFORE"
        self.assertIsInstance(self.action("sidecar", "rollback"), panel.Pending)
        self.assertIn("исходная", self.action("sidecar", "observe"))
        self.assertIn("подтвердил", self.action("sidecar", "rollback", "receipt"))

    def test_target_private_input_plan_and_approval_rechecked(self):
        self.action("assets", "plan")
        approval = self.action("assets", "apply", "review")
        self.hashes["kubeconfigSHA256"] = "4" * 64
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, approval)
        self.uid = "10000000-0000-4000-8000-000000000002"
        with self.assertRaises(panel.wizard.Rejected):
            self.action("assets", "apply", "review")
        Path(self.fields["plan"]).write_text('{"tampered": true}')
        with self.assertRaises(panel.wizard.Rejected):
            self.action("assets", "apply", "review")
        (Path(self.fields["material"]) / "private.jwk").chmod(0o644)
        with self.assertRaises(panel.wizard.Rejected):
            self.action("material", "plan", "review")
        with patch.object(panel, "target", side_effect=PermissionError), self.assertRaises(PermissionError):
            self.action("migration", "plan")
        self.assertEqual(len(self.calls), 1)

    def test_actual_panel_exposes_only_documents_of_the_selected_step(self):
        ui = panel.TrustDeliveryPanel(self.window(), "synthetic", self.fields["kubeconfig"])
        for tool, (title, _, steps) in panel.TOOLS.items():
            ui.values["tool"].set(title)
            for step in steps.split():
                ui.values["step"].set(panel.STEPS[step])
                self.assertEqual(ui.table.get_children(), panel.documents(tool, step))
                self.assertIsNone(ui.approved)
        ui.approved = panel.Review("rollback", "Проверка", ())
        with patch("tkinter.messagebox.askokcancel", return_value=False):
            ui.start("apply")
        self.assertFalse(self.calls)
