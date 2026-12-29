"""Полномочия. Проверки на стендовых данных без обращений к кластеру и sudo."""

from contextlib import contextmanager
import json
from pathlib import Path
import tempfile
from unittest.mock import patch

import portable_authority as panel
from test_portable_kubernetes import DesktopFixture


class Authority(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.uid = "10000000-0000-4000-8000-000000000001"
        self.intent = "10000000-0000-4000-8000-000000000002"
        self.job = "10000000-0000-4000-8000-000000000003"
        self.fields = dict(context="synthetic", directory=str(self.root), source=str(self.root), revision="f" * 40,
                           kubeconfig="private", tool=panel.TOOLS["freshness-status"][0], step=panel.MODES["plan"])
        self.plan = dict(action="freshness-status", context=self.fields["context"], intent=self.intent)
        self.sample = dict(version=1, maximumAgeSeconds=300, consumers=["private-sentinel"])
        self.status = "RUNNING"
        self.calls = []
        for obj, name, effect in ((panel, "target", self.target), (panel, "invoke", self.invoke),
                                  (panel.wizard, "namespace_uid", lambda *_: self.uid),
                                  (panel.wizard, "kubectl_bytes", self.logs), (panel.wizard, "kubectl", self.read)):
            mock = patch.object(obj, name, side_effect=effect)
            mock.start()
            self.addCleanup(mock.stop)

    @contextmanager
    def target(self, fields):
        yield {"kubeconfig": "sealed", "context": fields["context"]}, ({}, self.uid, "a" * 40)

    def invoke(self, argv, *_args, **kwargs):
        self.assertEqual(argv[0], "node")
        self.assertEqual(kwargs["kubeconfig"], "sealed")
        self.calls.append(argv)
        if argv[2] == "plan":
            self.path = Path(argv[argv.index("--output") + 1])
            panel.wizard.write_json(self.path, self.plan)
            return ("Freshness plan: " + panel.fingerprint(self.plan)).encode()
        plan = Path(argv[argv.index("--plan") + 1])
        self.assertNotEqual(plan, self.path)
        self.assertEqual(json.loads(plan.read_bytes()), self.plan)
        if argv[2] == "apply":
            self.assertIn("APPLY-STAGING-AUTHORITY-FRESHNESS", argv)
            panel.wizard.write_json(Path(argv[argv.index("--evidence") + 1]), dict(status="INTENT"))
        return json.dumps(dict(status=self.status, intent=self.intent, jobUID=self.job,
                               job="authority-freshness-" + self.intent)).encode()

    def logs(self, pinned, *args):
        self.assertEqual(args[1], "job/authority-freshness-" + self.intent)
        return (json.dumps(self.sample) + "\n").encode() * (45 if self.plan["action"] == "freshness-watch" else 1)

    def read(self, *_):
        return dict(metadata=dict(uid=self.job, annotations={"kodex.dev/freshness-plan-sha256": panel.fingerprint(self.plan)}),
                    status=dict(succeeded=1))

    def approved(self):
        return panel.execute("apply", self.fields, panel.execute("review", self.fields))

    def generated(self):
        self.assertIn("План сохранён", self.approved())
        self.fields.update(step=panel.MODES["apply"], plan=str(self.path))

    def test_running_then_job_identity_and_bounded_result(self):
        self.generated()
        self.assertIsInstance(self.approved(), panel.Pending)
        with self.assertRaises(panel.wizard.Rejected):
            self.approved()
        self.assertEqual(len(self.calls), 2)
        self.fields.update(step=panel.MODES["observe"])
        self.status = "SUCCEEDED"
        report = self.approved()
        self.assertIn("300 с", report)
        self.fields.update(step=panel.MODES["apply"])
        self.assertIn("подтвердил", panel.execute("receipt", self.fields))
        self.assertIn("Повторный запуск", self.approved())
        self.fields.update(step=panel.MODES["observe"])
        self.assertNotIn("private-sentinel", report)
        with patch.object(panel.wizard, "kubectl", return_value={"metadata": {"uid": self.intent}}):
            with self.assertRaises(panel.wizard.Rejected):
                self.approved()

    def test_all_steps_and_confirmations_match_their_executor(self):
        for tool, (_, _, _, modes) in panel.TOOLS.items():
            for mode in modes.split():
                with self.subTest(tool=tool, mode=mode), tempfile.TemporaryDirectory() as directory:
                    keys = panel.fields_for(tool, mode)
                    params = {name: "value" for name in keys}
                    argv = panel.arguments(tool, mode, params, "synthetic", self.root / "out", Path(directory))
                    source = Path(argv[1]).read_text()
                    for value in argv:
                        if value.startswith("--"):
                            self.assertIn(value, source)
                    if mode in ("apply", "restore"):
                        self.assertIn(argv[argv.index("--confirm") + 1], source)
                    if mode == "observe":
                        self.assertNotIn("--confirm", argv)
        for args in (("x", "plan"), ("rotation-watch", "apply"), ("watcher", "apply")):
            with self.assertRaises(panel.wizard.Rejected):
                panel.fields_for(*args)

    def test_activate_requires_same_intent_and_version(self):
        self.plan["action"] = "freshness-activate"
        sample = dict(intent=self.intent, jobUID=self.job, job="authority-freshness-" + self.intent, status="SUCCEEDED")
        for version, age, activation in ((1, 300, None), (2, 300, self.intent), (2, 30, self.job)):
            self.sample.update(version=version, maximumAgeSeconds=age, activationId=activation)
            with self.assertRaises(panel.wizard.Rejected):
                panel.report("freshness-activate", self.plan, json.dumps(sample), {})
        self.sample["activationId"] = self.intent
        self.assertIn("30 с", panel.report("freshness-activate", self.plan, json.dumps(sample), {}))
        self.plan["action"] = "freshness-watch"
        self.assertIn("45", panel.report("freshness-watch", self.plan, json.dumps(sample), {}))

    def test_change_material_provider_or_plan_before_effect(self):
        self.generated()
        approved = panel.execute("review", self.fields)
        self.uid = self.job
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, approved)
        self.uid = "10000000-0000-4000-8000-000000000001"
        panel.wizard.write_json(self.path, dict(self.plan, revision="a" * 40), replace=True)
        with self.assertRaises(FileNotFoundError):
            panel.execute("apply", self.fields, approved)
        self.assertEqual(len(self.calls), 1)
        with patch.object(panel, "invoke", return_value=self.job.encode()):
            with self.assertRaises(panel.wizard.Rejected):
                panel.check_local("repair", "default", self.uid)
        with self.assertRaises(panel.wizard.Rejected):
            panel.check_local("readers", "non-default", self.uid)

    def test_rotation_exact_status_or_abort(self):
        plan = dict(action="rotate", ownerOperationID=self.uid, context="synthetic")
        with self.assertRaises(panel.wizard.Rejected):
            panel.check_plan("rotation-watch", plan, "synthetic", {"operation-id": self.intent})
        after = dict(operationId=self.uid, status="RETIRED")
        self.assertIn("RETIRED", panel.rotation("rotation-watch", plan, dict(state=after)))
        with self.assertRaises(panel.wizard.Rejected):
            panel.rotation("rotation-watch", plan, dict(state=dict(after, operationId=self.intent)))
        plan.update(action="abort", rotation=dict(intentID=self.uid, sourceRevision=2, sourceDigestSHA256="d" * 64))
        after = dict(intentId=self.uid, status="ABORTED", sourceRevision=2, sourceDigestSHA256="d" * 64)
        self.assertIn("ABORTED", panel.rotation("abort", plan, dict(state=after)))
        with self.assertRaises(panel.wizard.Rejected):
            panel.rotation("abort", plan, dict(state=dict(after, sourceRevision=3)))

    def test_recovery_only_succeeds_on_verified_readers_and_restored_policy(self):
        plan = dict(targets=[{}])
        row = dict(state="AFTER", ready=True, binariesVerified=False)
        self.assertIsInstance(panel.report("readers", plan,
            json.dumps(dict(planSHA256=panel.fingerprint(plan), targets=[row])), {}), panel.Pending)
        for state in ("DRIFT", "PARTITION_POLICY"):
            with self.assertRaises(panel.wizard.Rejected):
                panel.report("outage", dict(intent=self.intent, changes=[{}]),
                             json.dumps(dict(intent=self.intent, states=[dict(state=state)])), {})

    def test_gui_step_cancellation_and_reset(self):
        dialog = panel.AuthorityPanel(self.window(), self.fields["context"], self.fields["kubeconfig"])
        for key, value in self.fields.items():
            dialog.values[key].set(value)
        dialog.start("review")
        self.idle(dialog)
        self.assertIsInstance(dialog.approved, panel.Review)
        with patch("tkinter.messagebox.askokcancel", return_value=False):
            dialog.start("apply")
        self.assertFalse(self.calls)
        dialog.values["tool"].set(panel.TOOLS["rotation-watch"][0])
        self.assertEqual(dialog.fields()["step"], panel.MODES["observe"])
        self.assertTrue(dialog.action_buttons["apply"].instate(("disabled",)))
        self.assertIsNone(dialog.approved)
