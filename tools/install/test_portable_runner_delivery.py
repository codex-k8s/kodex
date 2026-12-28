"""Проверки эквивалентности команд перехода и защиты от неявного повтора."""

from contextlib import contextmanager
import json
from pathlib import Path
import re
from unittest.mock import patch

import portable_runner_delivery as panel
import portable_wizard as wizard
from test_portable_kubernetes import DesktopFixture


class RunnerDelivery(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.uid = "10000000-0000-4000-8000-000000000001"
        self.worker = "runtime-controller"
        self.fields = dict(context="default", directory=str(self.root), worker=self.worker,
                           source=str(self.root), contract=panel.CONTRACT[0], incident="2531", revision="f" * 40,
                           until="2026-12-28T15:00:00Z", job="synthetic-job")
        self.image = "registry.example.invalid/kodex/agent-runner@sha256:" + "d" * 64
        for key in panel.TEXT:
            if key.endswith("-image") or key == "runner-reference":
                self.fields[key] = self.image
        self.fields["runner-digest"] = "sha256:" + "d" * 64
        self.fields["rollout-timeout-seconds"] = "600"
        self.plan = dict(target=self.worker, id=self.uid, readerImage=self.image, uid=self.uid, context="default",
                         clusterUID=self.uid, namespaceUID=self.uid, phase="rolling", operations=[],
                         incident="https://github.com/codex-k8s/kodex/issues/2531",
                         afterSpecSHA256="2"*64, beforeSpecSHA256="1"*64, hidden="private-sentinel")
        for key in (*panel.FILES, "kubeconfig"):
            path = self.root / key
            wizard.write_json(path, self.plan if key == "plan" else {"private": "private-sentinel"})
            self.fields[key] = str(path)
        self.connection = {"resolvedKubeconfigSHA256": "e" * 64}
        self.calls = []
        self.ready = True
        self.reply = None
        self.local = patch.object(panel, "verify_local_k3s")
        self.guard = self.local.start()
        self.addCleanup(self.local.stop)
        for obj, name, effect in ((panel, "target", self.target), (panel, "invoke", self.invoke),
                                  (wizard, "sealed_connection", self.sealed),
                                  (wizard, "namespace_uid", lambda *_: self.uid)):
            stub = patch.object(obj, name, side_effect=effect)
            stub.start()
            self.addCleanup(stub.stop)

    @contextmanager
    def target(self, fields):
        yield dict(context=fields["context"], kubeconfig="pinned"), (self.connection, self.uid, "a" * 40)

    @contextmanager
    def sealed(self, fields):
        yield dict(context=fields["context"], kubeconfig="pinned"), self.connection

    def invoke(self, argv, *_args, **kwargs):
        self.assertEqual(kwargs["kubeconfig"], "pinned")
        if "--kubeconfig" in argv:
            self.assertEqual(argv[argv.index("--kubeconfig") + 1], self.fields["kubeconfig"])
            self.assertEqual(kwargs.get("connection_binding"), self.connection)
        else:
            self.assertIsNone(kwargs.get("connection_binding"))
        self.calls.append(argv)
        if argv[2] == "plan":
            output = Path(argv[argv.index("--output") + 1])
            self.fields["plan"] = str(output)
            wizard.write_json(output, self.plan)
            if "--k3s-sudo" in argv or "proof-hold" in argv[1]:
                return ("Image admission quiesce plan: " + panel.fingerprint(self.plan)).encode()
            return json.dumps(dict(self.plan, status="PLANNED")).encode()
        if argv[2] == "inspect" and "--bundle" in argv:
            output = Path(argv[argv.index("--output") + 1])
            verified = dict(id=self.uid, phase=self.plan["phase"], planSHA256=panel.fingerprint(self.plan))
            if not self.ready:
                verified["planSHA256"] = "0"*64
            wizard.write_json(output, dict(activeAdmissionJobs=0, admissionWorkspaces=0, verified=verified))
            return b'{"status":"INSPECTED"}'
        if argv[2] == "inspect" and "--target" in argv:
            output = Path(argv[argv.index("--output") + 1])
            spec = "2" * 64 if self.ready else "1" * 64
            wizard.write_json(output, dict(self.plan, pods=[{}], specSHA256=spec))
            return b'{"status":"PASS"}'
        if "--evidence" in argv:
            wizard.write_json(Path(argv[argv.index("--evidence") + 1]), dict(step=argv[2]), replace=True)
        if self.reply is None:
            raise wizard.Rejected("OPERATION_UNCONFIRMED")
        return json.dumps(dict(self.reply, hidden="private-sentinel")).encode()

    def action(self, tool, step, phase="—", action="apply"):
        self.fields.update(tool=panel.TOOLS[tool][0], step=panel.STEPS[step], phase=phase)
        if action != "apply":
            return panel.execute(action, self.fields)
        review = panel.execute("review", self.fields)
        self.assertNotIn("private-sentinel", review.details)
        self.assertNotIn("private-sentinel", repr(review))
        message = panel.execute("apply", self.fields, review)
        self.assertNotIn("private-sentinel", message)
        return message

    def test_native_program_flags_phases_and_confirmations(self):
        for tool, (title, script, modes) in panel.TOOLS.items():
            source = (wizard.ROOT / "tools/release" / (script + ".mjs")).read_text()
            for step in modes.split():
                for phase in panel.phases(tool, step):
                    with self.subTest(tool=tool, step=step, phase=phase):
                        self.fields.update(tool=title, step=panel.STEPS[step], phase=phase)
                        params, _, plan = panel.inputs(self.fields)
                        argv = panel.arguments(tool, step, self.fields, params, plan, self.root / "result",
                                               self.root / "journal")
                        self.assertEqual(argv[0], "node")
                        self.assertEqual(Path(argv[1]).name, script + ".mjs")
                        self.assertEqual(argv[2], step)
                        self.assertIn(step, source)
                        flags = [value for value in argv if value.startswith("--")]
                        self.assertTrue(set(flags) <= set(re.findall("--[a-z0-9-]+", source)))
                        self.assertEqual(len(set(flags)), len(flags))
                        self.assertEqual("--confirm" in flags, step in panel.MUTATIONS)
                        if "--confirm" in flags:
                            self.assertIn(argv[argv.index("--confirm") + 1], source)
                        if phase != "—":
                            self.assertIn(phase, argv)
                        self.assertEqual("--k3s-sudo" in flags, tool in panel.LOCAL)
                        self.assertNotIn("private-sentinel", repr(argv))

    def test_finished_phase_preserves_success_and_allows_distinct_plan(self):
        for tool, phase in (("binding", "—"), ("default", "—"), ("worker", "rolling"), ("policy", "schema")):
            with self.subTest(tool=tool):
                self.calls.clear()
                for index in (1, 2):
                    self.plan.update(id=f"operation-{index}", phase=phase)
                    self.reply = dict(id=self.plan["id"], status="PASS", phase=phase)
                    self.action(tool, "plan", phase)
                    self.assertIn("подтвердил шаг", self.action(tool, "apply"))
                    self.assertIn("Повторный запуск", self.action(tool, "apply"))
                    self.assertIn("подтвердил завершение", self.action(tool, "apply", action="receipt"))
                    self.assertEqual(sum(call[2] == "apply" for call in self.calls), index)

    def test_worker_target_spec_and_uid_are_checked_after_uncertain_write(self):
        self.action("worker", "plan", "rolling")
        with self.assertRaises(wizard.Rejected):
            self.action("worker", "apply")
        self.ready = False
        self.assertIn("прежняя", self.action("worker", "inspect"))
        with self.assertRaises(wizard.Rejected):
            self.action("worker", "apply")
        self.ready = True
        self.assertIn("проверены", self.action("worker", "inspect"))
        self.assertIn("подтвердил", self.action("worker", "apply", action="receipt"))
        self.assertIn("Повторный запуск", self.action("worker", "apply"))
        self.assertEqual(sum(call[2] == "apply" for call in self.calls), 1)
        self.uid = "10000000-0000-4000-8000-000000000002"
        with self.assertRaises(wizard.Rejected):
            self.action("worker", "inspect")

    def test_policy_unknown_requires_exact_phase_proof_before_reconciliation(self):
        self.plan["phase"] = "maintenance"
        self.action("policy", "plan", "maintenance")
        with self.assertRaises(wizard.Rejected):
            self.action("policy", "apply")
        self.ready = False
        with self.assertRaises(wizard.Rejected):
            self.action("policy", "inspect")
        self.assertIn("не подтверждён", self.action("policy", "apply", action="receipt"))
        self.ready = True
        self.assertIn("по плану подтверждён", self.action("policy", "inspect"))
        self.assertIn("Повторный запуск", self.action("policy", "apply"))
        self.assertEqual(sum(call[2] == "apply" for call in self.calls), 1)
        self.assertIn("--plan", self.calls[-1])

    def test_quiesce_local_guard_and_wait_require_same_native_journal(self):
        self.guard.side_effect = PermissionError
        with self.assertRaises(PermissionError):
            self.action("pause", "plan")
        self.assertEqual(self.calls, [])
        self.guard.side_effect = None
        self.action("pause", "plan")
        self.reply = dict(phase="terminal", status="WAIT")
        self.assertIsInstance(self.action("pause", "apply", "terminal"), panel.Pending)
        with self.assertRaises(wizard.Rejected):
            self.action("pause", "apply", "terminal")
        self.reply["status"] = "PASS"
        self.action("pause", "resume", "terminal")
        self.assertIn("подтвердил", self.action("pause", "apply", "terminal", "receipt"))
        self.assertEqual([call[2] for call in self.calls], ["plan", "apply", "resume"])
        for call in self.calls[1:]:
            self.assertEqual(call[call.index("--evidence") + 1], str(Path(self.fields["plan"]).with_suffix(".jsonl")))

    def test_drifted_plan_unknown_phase_and_unpaired_inputs_are_rejected(self):
        self.action("binding", "plan")
        Path(self.fields["plan"]).write_text('{"uid":"drift"}')
        with self.assertRaises(wizard.Rejected):
            self.action("binding", "apply")
        with self.assertRaises(wizard.Rejected):
            self.action("worker", "plan", "--target")
        self.fields["buildkit-image"] = ""
        with self.assertRaises(wizard.Rejected):
            self.action("policy", "prepare")
        for field in panel.TEXT:
            if field not in ("source", "contract"):
                with self.assertRaises(wizard.Rejected):
                    panel.text_value(field, "--confirm")
        self.assertEqual(len(self.calls), 1)

    def test_default_and_binding_drift_are_never_verified(self):
        plan = dict(self.plan, afterSHA256="a"*64)
        self.reply = dict(status="INSPECTED", state="NEW", uid=self.uid, id=self.uid, specSHA256="a"*64)
        self.assertEqual(panel.output_record("binding", "inspect", None, json.dumps(self.reply), plan)[1], "VERIFIED")
        with self.assertRaises(wizard.Rejected):
            panel.output_record("binding", "inspect", None, json.dumps(dict(self.reply, uid="replaced")), plan)
        state = self.root / "states"
        wizard.write_json(state, dict(status="INSPECTED", id=self.uid,
                          states=[dict(name=self.worker, status="NEW"), dict(name="control-plane", status="DRIFT")]))
        with self.assertRaises(wizard.Rejected):
            panel.output_record("default", "inspect", state, None, plan)

    def test_tk_all_steps_and_cancel(self):
        ui = panel.RunnerDeliveryPanel(self.window(), "default", self.fields["kubeconfig"])
        for tool, (title, _, modes) in panel.TOOLS.items():
            ui.values["tool"].set(title)
            for step in modes.split():
                ui.values["step"].set(panel.STEPS[step])
                for phase in panel.phases(tool, step):
                    ui.values["phase"].set(phase)
                    required, optional = panel.slots(tool, step, phase, panel.WORKERS[0])
                    self.assertEqual(ui.table.get_children(), tuple(k for k in required + optional if k in panel.FILES))
        ui.approved = panel.Review("apply", "Проверка", ())
        with patch("tkinter.messagebox.askokcancel", return_value=False), patch.object(ui, "run") as run:
            ui.start("apply")
        run.assert_not_called()
