"""Манифесты и планы штатных CLI, неизвестный эффект и разрешение только конкретного шага."""

from contextlib import contextmanager
import json
import subprocess
import sys
from unittest.mock import patch

import portable_drill as panel
from test_portable_kubernetes import DesktopFixture


class DrillTest(DesktopFixture):
    @contextmanager
    def target(self, fields):
        yield {"kubeconfig": "sealed"}, ((), "cluster", "a" * 40)

    def setUp(self):
        super().setUp()
        self.plan = {"run": "fixture"}
        panel.wizard.write_json(self.root / "plan.json", self.plan)
        self.fields = {"directory": str(self.root), "run": "fixture", "context": panel.CONTEXT,
                       "plan": str(self.root / "plan.json"), "approved-plan-sha": panel.fingerprint(self.plan),
                       "image": "registry.local.kodex/kodex/backup-controller@sha256:" + "b" * 64}
        for item in (patch.object(panel, "target", side_effect=self.target),
                     patch.object(panel.wizard, "namespace_uid", return_value=panel.NAMESPACE_UID)):
            item.start()
            self.addCleanup(item.stop)

    def step(self, step, **kw):
        fields = dict(self.fields, step=panel.STEPS[step], **kw)
        return panel.execute("apply", fields, panel.execute("review", fields))

    def test_real_render_and_offline_static_plan_equal_cli(self):
        source = panel.wizard.ROOT / "tools/dev"
        snapshot = json.loads((source / "fixtures/static-backup-s3-snapshot.json").read_bytes())
        panel.wizard.write_json(self.root / "snapshot", snapshot)
        self.fields.update({"owner-nonce": "a" * 32, "snapshot": str(self.root / "snapshot")})
        for step in ("render-pull", "static-plan"):
            with self.subTest(step=step):
                cli = self.root / ("cli-" + step)
                script, command = panel.program(step)
                args = [sys.executable, "-B", source / script, command, "--output", cli]
                for key in panel.ARGUMENTS[step].split():
                    args.extend(("--" + key, self.fields[key]))
                subprocess.run(args, check=True, timeout=10, capture_output=True)
                self.assertIn("В кластере ничего", self.step(step))
                actual = next(self.root.glob(step + "-*.json"))
                self.assertEqual(actual.read_bytes(), cli.read_bytes())
                self.assertEqual(actual.stat().st_mode & 0o777, 0o600)
        panel.target.assert_not_called()

    def test_rejects_foreign_context_uid_bad_image_and_drift_before_effect(self):
        with patch.object(panel, "invoke") as call:
            for step, fields in (("reader-plan", {"context": "other"}), ("reader-plan", {"run": "--flag"}),
                                 ("render-backup", {"image": "latest"}), ("reader-apply", {"approved-plan-sha": "0"*64})):
                with self.assertRaises(panel.wizard.Rejected):
                    self.step(step, **fields)
            with patch.object(panel.wizard, "namespace_uid", return_value="other"):
                with self.assertRaises(panel.wizard.Rejected):
                    self.step("reader-plan")
            fields = dict(self.fields, step=panel.STEPS["reader-apply"])
            review = panel.execute("review", fields)
            panel.wizard.write_json(self.root / "plan.json", {"run": "other"}, replace=True)
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", fields, review)
            call.assert_not_called()

    def test_denial_or_lost_reply_blocks_replay_and_permits_reader_verification(self):
        with patch.object(panel, "invoke", side_effect=panel.wizard.Rejected("DENIED")) as call:
            for _ in range(2):
                with self.assertRaises(panel.wizard.Rejected):
                    self.step("reader-apply")
            self.assertEqual(call.call_count, 1)
            self.assertEqual(call.call_args.kwargs["kubeconfig"], "sealed")
            fields = dict(self.fields, step=panel.STEPS["reader-apply"])
            self.assertIn("не подтверждён", panel.execute("receipt", fields))
        job = "11111111-1111-4111-8111-111111111111"
        pod = "22222222-2222-4222-8222-222222222222"
        plan = self.fields["approved-plan-sha"]
        path = self.root / "receipt.json"
        resources = [dict(kind=kind, identity={"uid": uid}) for kind, uid in
                     (("Secret", "33333333-3333-4333-8333-333333333333"),
                      ("ConfigMap", "44444444-4444-4444-8444-444444444444"), ("Job", job))]
        panel.wizard.write_json(path, dict(planSHA256=plan, state="JOB_CREATED_NOT_VERIFIED", resources=resources))
        result = dict(state="READER_AUTHENTICATION_VERIFIED", planSHA256=plan, jobUID=job, podUID=pod,
                      databases=["control_plane", "internal_rpc_authority"])
        for invalid in (dict(state=result["state"]), dict(result, planSHA256="0" * 64), dict(result, jobUID=pod),
                        dict(result, podUID=job), dict(result, podUID="private-diagnostic"),
                        dict(result, databases=["control_plane", "private-diagnostic"]),
                        dict(result, databases=["control_plane"]), dict(result, extra="private-diagnostic")):
            with patch.object(panel, "invoke", return_value=json.dumps(invalid).encode()):
                with self.assertRaises(panel.wizard.Rejected) as rejected:
                    self.step("reader-readback", receipt=str(path))
                self.assertNotIn("private-diagnostic", str(rejected.exception))
                self.assertIn("не подтверждён", panel.execute("receipt", fields))
        with patch.object(panel, "invoke", return_value=json.dumps(result).encode()):
            report = self.step("reader-readback", receipt=str(path))
            for item in ("подтвердил", job, pod, *result["databases"]):
                self.assertIn(item, report)
            self.assertIn("подтвердил", panel.execute("receipt", fields))
            self.assertIn("Повторный запуск", self.step("reader-apply"))

    def test_delete_is_pending_until_verified_and_input_is_pinned(self):
        self.plan = {"name": "temporary", "namespace": "kodex-system", "kind": "Job",
                     "identity": {"uid": "11111111-1111-4111-8111-111111111111"}}
        panel.wizard.write_json(self.root / "plan.json", self.plan, replace=True)

        def remove(args, *_args, **_kw):
            path = args[args.index("--receipt")+1]
            self.assertNotEqual(str(path), self.fields["plan"])
            self.assertEqual(panel.wizard.read_json(path), self.plan)
            return b'{"state":"DELETE_REQUESTED_REQUIRE_ABSENCE_READBACK"}'

        with patch.object(panel, "invoke", side_effect=remove):
            self.assertIsInstance(self.step("cleanup-resource", receipt=self.fields["plan"]), panel.Pending)
            with self.assertRaises(panel.wizard.Rejected):
                self.step("cleanup-resource", receipt=self.fields["plan"])
            self.plan["identity"]["uid"] = "22222222-2222-4222-8222-222222222222"
            panel.wizard.write_json(self.root / "plan.json", self.plan, replace=True)
            self.assertIsInstance(self.step("cleanup-resource", receipt=self.fields["plan"]), panel.Pending)
        with patch.object(panel, "invoke", return_value=b'{"state":"ABSENT"}'):
            with self.assertRaises(panel.wizard.Rejected):
                self.step("readback-absence", receipt=self.fields["plan"])
        result = json.dumps(dict(state="ABSENT", uid=self.plan["identity"]["uid"])).encode()
        with patch.object(panel, "invoke", return_value=result) as call:
            self.assertIn("подтвердил", self.step("readback-absence", receipt=self.fields["plan"]))
            self.assertIn("Повторный запуск", self.step("cleanup-resource", receipt=self.fields["plan"]))
            self.assertEqual(call.call_count, 1)

    def test_dialog_cancel_and_silent_change_do_not_reuse_approval(self):
        dialog = panel.DrillPanel(self.window(), panel.CONTEXT, "")
        for key in ("run", "image", "directory"):
            dialog.values[key].set(self.fields[key])
        dialog.start("review")
        self.idle(dialog)
        self.assertIsInstance(dialog.approved, panel.Review)
        with patch("tkinter.messagebox.askokcancel", return_value=False), patch.object(panel, "invoke") as call:
            dialog.start("apply")
            call.assert_not_called()
        for step in panel.STEPS:
            dialog.values["step"].set(panel.STEPS[step])
            required, extra = panel.slots(step, dialog.fields())
            self.assertEqual(set(dialog.table.get_children()), (set(required) & set(panel.DOCUMENTS)) | set(extra))
            self.assertTrue(dialog.action_buttons["apply"].instate(("disabled",)))
