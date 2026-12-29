"""Мастер использует штатный переход с имитацией API, PostgreSQL и наблюдения Pod."""

from contextlib import nullcontext
import json
from unittest.mock import patch

import yaml

import portable_sandbox as panel
import test_provider_sandbox_transition as fixture
from test_portable_kubernetes import DesktopFixture


class Sandbox(DesktopFixture):
    def setup_profile(self, reconcile=False):
        before = fixture.Tests().reconciliation()[0] if reconcile else fixture.resources()
        self.state = fixture.FakeState(before)
        self.state.namespaces["kube-system"] = "00000000-0000-4000-8000-000000000001"
        previous = self.root / "previous.yaml"
        previous.write_text(yaml.safe_dump_all(before, sort_keys=False))
        self.fields = dict(context="fixture", kubeconfig=str(self.root / "kubeconfig"), directory=str(self.root),
                           mode="reconcile" if reconcile else "enable", previous=str(previous),
                           previous_sha=panel.wizard.checksum(previous.read_bytes()), receipt="", receipt_sha="",
                           receipt_policy=panel.RECEIPTS[0], heads="", heads_sha="")
        original = panel.transition.execute

        def execute(state, *args, **kwargs):
            return original(state, *args, **kwargs, fence_factory=lambda: fixture.FakeFence(state),
                            ready_checker=lambda *_: True, joined_checker=lambda *_: True)

        self.connection = {"kubeconfigSHA256": "a" * 64}
        for context in (
            patch.object(panel.wizard, "sealed_connection", side_effect=lambda config: nullcontext((config, self.connection.copy()))),
            patch.object(panel.transition, "State", return_value=self.state),
            patch.object(panel.transition, "execute", side_effect=execute),
        ):
            context.start()
            self.addCleanup(context.stop)

    def test_exact_plan_then_apply_and_no_repeat(self):
        self.setup_profile()
        plan = panel.execute("plan", self.fields)
        self.assertEqual(plan.action, "apply")
        self.assertFalse(self.state.writes)
        self.connection["kubeconfigSHA256"] = "b" * 64
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, plan)
        self.connection["kubeconfigSHA256"] = "a" * 64
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields)
        self.assertFalse(self.state.writes)
        result = panel.execute("apply", self.fields, plan)
        self.assertIn("подтверждён", result.message)
        self.assertEqual(len(self.state.writes), 3)
        self.assertFalse(self.state.fenced)
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, plan)
        self.assertEqual(panel.execute("readback", self.fields), result)
        self.assertEqual(len(self.state.writes), 3)

    def test_disabling_requires_explicit_warning_and_confirmation(self):
        self.setup_profile()
        self.fields["mode"] = "disable"
        plan = panel.execute("plan", self.fields)
        self.assertIn("потеряют защиту", plan.details)
        self.assertFalse(self.state.writes)
        self.assertEqual(plan.action, "apply")
        result = panel.execute("apply", self.fields, plan)
        self.assertIn("подтверждён", result.message)

    def test_reconciled_policy_joins_and_respects_pinned_versions(self):
        self.setup_profile(True)
        heads = self.root / "heads.json"
        panel.wizard.write_json(heads, fixture.HEADS)
        self.fields.update(heads=str(heads), heads_sha=panel.wizard.checksum(heads.read_bytes()))
        plan = panel.execute("plan", self.fields)
        self.assertIn("остановки контроллера", plan.details)
        with self.assertRaises(fixture.Rejected):
            panel.execute("apply", dict(self.fields, heads_sha="0" * 64), plan)
        self.assertFalse(self.state.writes)
        panel.execute("apply", self.fields, plan)
        self.assertEqual(len(self.state.writes), 5)
        operation = json.loads((self.root / "operation.json").read_bytes())
        self.assertEqual(operation["attempts"][0]["producer_join"], "VERIFIED")

    def test_loss_requires_readback_and_cannot_repeat_first_create(self):
        self.setup_profile()
        plan = panel.execute("plan", self.fields)
        target = panel.transition.profile.transform(fixture.resources(), panel.transition.profile.PROFILE)
        self.state.lost = created = fixture.key(target[-1])
        with self.assertRaises(fixture.Rejected):
            panel.execute("apply", self.fields, plan)
        self.assertEqual(self.state.writes, [created])
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("resume", self.fields, plan)
        readback = panel.execute("readback", self.fields)
        self.assertEqual(readback.action, "resume")
        result = panel.execute("resume", self.fields, readback)
        self.assertIn("подтверждён", result.message)
        self.assertEqual(self.state.writes.count(created), 1)

    def test_busy_or_untrusted_candidate_rejected_before_effect(self):
        self.setup_profile()
        self.state.foreign_runtime = True
        with self.assertRaises(fixture.Rejected):
            panel.execute("plan", self.fields)
        self.state.foreign_runtime = False
        plan = panel.execute("plan", self.fields)
        (self.root / "candidate.yaml").write_text("---\n")
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, plan)
        self.assertFalse(self.state.writes)

    def test_desktop_requires_confirmation_and_fresh_plan(self):
        window = panel.SandboxPanel(self.window(), "fixture", "private")
        self.assertTrue(window.actions["apply"].instate(("disabled",)))
        window.approved = panel.Review("План", "Подтвердите", "apply")
        window.refresh()
        with patch("tkinter.messagebox.askokcancel", return_value=False) as confirm, patch.object(panel, "execute") as execute:
            window.actions["apply"].invoke()
            self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
            execute.assert_not_called()
        window.values["mode"].set(panel.MODES["disable"])
        self.assertTrue(window.actions["apply"].instate(("disabled",)))
        self.assertIsNone(window.approved)
