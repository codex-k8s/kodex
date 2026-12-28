"""Проверка точного профиля выпуска и границ подтверждения без доступа к реестру и Kubernetes."""

from contextlib import contextmanager
import json
import uuid
from unittest.mock import patch

import portable_change_delivery as panel
from test_portable_kubernetes import DesktopFixture


class ChangeDeliveryTest(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.uid, self.ns = str(uuid.uuid4()), str(uuid.uuid4())
        self.scope = dict(context="fixture", clusterUID=self.uid, namespaceUID=self.ns)
        self.plan = dict(schema="kodex.stable-image-publication/v2", **self.scope,
                         image=dict(component="control-plane", digest="sha256:" + "1"*64))
        self.config = self.root / "config"
        self.config.write_bytes(b"fixture")
        self.config.chmod(0o600)
        self.path = self.root / "plan.json"
        self.save()
        self.fields = dict(context="fixture", kubeconfig=str(self.config), directory=str(self.root),
                           plan=str(self.path), tool=panel.TOOLS["registry"][0], step=panel.STEPS["apply"])

        @contextmanager
        def target(fields):
            yield dict(fields, kubeconfig="/sealed"), ({"kubeconfigSHA256": panel.wizard.checksum(b"fixture")}, self.uid, "c"*40)

        for stub in (patch.object(panel, "target", target),
                     patch.object(panel.wizard, "namespace_uid", side_effect=lambda _, key: self.uid if key == "kube-system" else self.ns)):
            stub.start()
            self.addCleanup(stub.stop)
        invoked = patch.object(panel, "invoke")
        self.invoke = invoked.start()
        self.addCleanup(invoked.stop)

    def save(self):
        self.path.write_text(json.dumps(self.plan))
        self.path.chmod(0o600)

    def run_step(self, step):
        fields = dict(self.fields, step=panel.STEPS[step])
        return panel.execute("apply", fields, panel.execute("review", fields))

    def test_published_ack_requires_readback_and_never_promises_node_pull(self):
        self.invoke.side_effect = [OSError(), json.dumps(dict(status="PASS", phase="REGISTRY_PUBLICATION_ONLY",
                                                              nodePull="NOT_RUN", **self.plan["image"]))]
        with self.assertRaises(OSError):
            self.run_step("apply")
        with self.assertRaises(panel.wizard.Rejected):
            self.run_step("apply")
        self.assertIn("не проверялась", self.run_step("readback"))
        self.assertIn("Повторный запуск", self.run_step("apply"))
        self.assertEqual(self.invoke.call_count, 2)
        first = self.invoke.call_args_list[0].args[0]
        self.assertEqual(first[first.index("--approved-plan-sha")+1], panel.fingerprint(self.plan))
        self.assertNotIn("--approved-plan-sha", self.invoke.call_args.args[0])

    def test_changed_document_or_destination_fails_before_launch(self):
        review = panel.execute("review", self.fields)
        self.plan["image"]["component"] = "email-bridge"
        self.save()
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, review)
        self.plan["clusterUID"] = str(uuid.uuid4())
        self.save()
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("review", self.fields)
        self.invoke.assert_not_called()

    def test_frontend_pending_then_exact_rollout(self):
        self.fields.update(tool=panel.TOOLS["frontend"][0])
        target = dict(uid=str(uuid.uuid4()), name="staff-control-center", releaseID=str(uuid.uuid4()),
                      source=dict(revision="d"*40), cache=dict(identity="e"*64))
        self.plan = dict(kind="FRONTEND_DEPENDENCIES", context="fixture", namespaceUID=self.ns, target=target)
        self.save()
        self.invoke.side_effect = ['{"status":"UNKNOWN"}', json.dumps(dict(status="PASS", releaseID=target["releaseID"],
                                                                          revision="d"*40, cacheIdentity="e"*64))]
        self.assertIsInstance(self.run_step("apply"), panel.Pending)
        self.assertEqual(self.invoke.call_args.kwargs["accept_status"], {2: ("UNKNOWN",)})
        self.assertIn("подтверждены", self.run_step("observe"))
        self.assertNotIn("--confirm", self.invoke.call_args.args[0])

    def test_telegram_partial_result_requires_new_confirmation_by_the_same_journal(self):
        self.fields.update(tool=panel.TOOLS["telegram"][0], publication=str(self.config))
        self.plan = dict(target=self.scope, createID=str(uuid.uuid4()), planPath=str(self.path),
                         evidencePath=str(self.path)+".evidence",
                         objects=[dict(request=dict(apiVersion="v1", kind="Service", metadata=dict(name="receiver")))])
        self.save()
        row = dict(resource="v1|Service|receiver", state="ABSENT")
        result = dict(schema="kodex.telegram-resource-create-readback/v1", planSHA256=panel.fingerprint(self.plan),
                      qualification="NOT_ACTIVATED_NOT_INSTALLED", resources=[row], state="INCOMPLETE")
        self.invoke.side_effect = [OSError(), json.dumps(result),
                                   json.dumps(dict(result, resources=[dict(row, state="CREATED_DORMANT", uid=str(uuid.uuid4()))],
                                                   state="CREATED_DORMANT"))]
        with self.assertRaises(OSError):
            self.run_step("apply")
        self.assertIn("Отсутствуют", self.run_step("status"))
        self.assertIn("не активированы", self.run_step("apply"))
        self.assertEqual(self.invoke.call_count, 3)

    def test_form_closes_profiles_and_cancel_never_runs(self):
        dialog = panel.ChangeDeliveryPanel(self.window(), "fixture", str(self.config))
        for tool, (name, _, modes) in panel.TOOLS.items():
            dialog.values["tool"].set(name)
            for mode in modes.split():
                dialog.values["step"].set(panel.STEPS[mode])
                self.assertEqual(dialog.table.get_children(), panel.inputs(tool, mode))
        dialog.values["tool"].set(self.fields["tool"])
        dialog.values["step"].set(self.fields["step"])
        dialog.values["directory"].set(str(self.root))
        dialog.documents["plan"] = str(self.path)
        dialog.start("review")
        self.idle(dialog)
        self.assertIn("control-plane", dialog.status.get())
        with patch("tkinter.messagebox.askokcancel", return_value=False):
            dialog.start("apply")
        self.invoke.assert_not_called()

    def test_telegram_port_and_node_plans_validate_outputs(self):
        for tool, key in (("egress", "planSHA256"), ("port", "repairSHA256")):
            data = {"status": "PLAN_ONLY", key: panel.fingerprint(self.plan)}
            self.assertIn("План подготовлен", panel.outcome(tool, "plan", data, None, self.path)[0])
            data[key] = "d"*64
            with self.assertRaises(panel.wizard.Rejected):
                panel.outcome(tool, "plan", data, None, self.path)

    def test_component_configuration_never_supplies_runner_options(self):
        fields = dict(self.fields, configuration=str(self.path))
        files, pins = panel.load("components", "prepare", fields)
        self.assertEqual(set(pins), {"configuration"})
        command = panel.arguments("components", "prepare", files, "fixture", "/sealed", self.root / "out", None, None)
        self.assertEqual(command[2:], ["prepare", "--configuration", str(self.path), "--output", str(self.root / "out")])
