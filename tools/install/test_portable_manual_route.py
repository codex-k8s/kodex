"""Одна и та же публикация из мастера и штатного CLI на синтетической установке."""

from contextlib import contextmanager, nullcontext
from unittest.mock import patch

import portable_manual_route as panel
import provider_catalog_rollout as rollout
from test_portable_kubernetes import DesktopFixture
from test_provider_catalog_rollout import (CLUSTER, SOURCE, MAINTENANCE, FakeFence, FakeInstallation, FakeRequestOwner,
                                           setup_publication)


class RouteFixture(DesktopFixture):
    @contextmanager
    def target(self, fields):
        yield {"kubeconfig": "sealed", "context": "synthetic"}, ({}, CLUSTER["clusterUID"], SOURCE)

    def setUp(self):
        super().setUp()
        self.plan, deployments, initial, base = setup_publication(self.root)
        self.installation = FakeInstallation(deployments, initial, base)
        self.owner = FakeRequestOwner(self.plan, state="SUBMITTED")
        self.fields = dict(context="synthetic", kubeconfig="synthetic", directory=str(self.root))
        for key in ("plan", "closed-plan", "closed-evidence"):
            path = self.root / key
            panel.wizard.write_json(path, self.plan if key == "plan" else {})
            self.fields[key] = str(path)
        for obj, name, effect in ((panel, "target", self.target),
                                  (panel.wizard, "namespace_uid", lambda *_: CLUSTER["clusterUID"]),
                                  (rollout, "State", lambda *_: self.installation),
                                  (rollout, "maintenance_readback", lambda *_: MAINTENANCE),
                                  (rollout, "bound_fence", lambda *_: nullcontext(FakeFence())),
                                  (rollout, "source_identity", lambda *_: None),
                                  (rollout, "target", lambda *_: CLUSTER),
                                  (rollout, "technical_pod_readback", self.installation.technical),
                                  (rollout, "owner_definition_ready", lambda *_, **_options: True),
                                  (rollout, "request_for_plan", self.owner.read),
                                  (rollout, "transition", self.owner.transition)):
            mock = patch.object(obj, name, side_effect=effect)
            mock.start()
            self.addCleanup(mock.stop)


class ManualRoute(RouteFixture):
    def run_step(self, step):
        fields = dict(self.fields, step=panel.STEPS[step])
        return panel.execute("apply", fields, panel.execute("review", fields))

    def test_exact_native_publication_reconciles_missing_ack_and_orders_cas(self):
        self.assertIn("одобрен", self.run_step("approve"))
        self.installation.unknown = True
        self.assertIsInstance(self.run_step("apply-next"), panel.Pending)
        with self.assertRaises(panel.wizard.Rejected):
            self.run_step("apply-next")
        self.assertIn("подтверждено", self.run_step("reconcile"))
        self.assertNotIn("Каталог опубликован", self.run_step("readback"))
        for phase in rollout.PHASES[1:]:
            self.assertIn(panel.PHASES[phase], self.run_step("apply-next"))
            self.assertIn("подтверждено", self.run_step("reconcile"))
        self.assertIn("опубликован", self.run_step("apply-next"))
        self.assertIn("опубликован", self.run_step("readback"))
        self.assertEqual(self.installation.actions, list(rollout.PHASES))
        self.assertEqual(self.owner.actions, ["approve", "begin", "reconcile", "resume", "publish"])

    def test_acknowledgement_unapplied_requires_unchanged_preimage(self):
        self.run_step("approve")
        with self.assertRaises(panel.wizard.Rejected):
            self.run_step("acknowledge")
        self.installation.unknown = True
        self.installation.applied_before_unknown = False
        self.run_step("apply-next")
        self.assertIsInstance(self.run_step("reconcile"), panel.Pending)
        self.assertIn("Исходная версия подтверждена", self.run_step("acknowledge"))
        self.installation.unknown = False
        self.assertIn("Шаг отправлен", self.run_step("apply-next"))

    def test_changed_request_stale_review_or_unreadable_plan_cannot_publish(self):
        fields = dict(self.fields, step=panel.STEPS["approve"])
        review = panel.execute("review", fields)
        self.assertIn(self.plan["requestRef"], review.details)
        self.assertIn("8.8.8.8/32", review.details)
        self.owner.item["version"] += 1
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", fields, review)
        (self.root / "plan").chmod(0o644)
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("review", fields)
        self.assertFalse(self.owner.actions)
        self.assertFalse(self.installation.actions)

    def test_invalid_ref_and_non_public_addresses_before_dial(self):
        for value in ("127.0.0.1/32", "10.0.0.1/32", "8.8.8.0/24", "224.0.0.1/32", "::1/128"):
            with self.assertRaises(panel.wizard.Rejected):
                panel.addresses([value])
        with self.assertRaises(panel.wizard.Rejected):
            self.run_step("export-request")

    def test_dialog_cancel_and_change_drop_approval(self):
        dialog = panel.RoutePanel(self.window(), "synthetic", "private")
        dialog.values["directory"].set(str(self.root))
        dialog.values["step"].set(panel.STEPS["approve"])
        with patch("tkinter.filedialog.askopenfilename", return_value=self.fields["plan"]):
            dialog.choose()
        dialog.start("review")
        self.idle(dialog)
        self.assertIsInstance(dialog.approved, panel.Review)
        with patch("tkinter.messagebox.askokcancel", return_value=False):
            dialog.start("apply")
        self.assertFalse(self.owner.actions)
        dialog.values["step"].set(panel.STEPS["tls"])
        self.assertFalse(dialog.documents)
        self.assertTrue(dialog.action_buttons["apply"].instate(("disabled",)))
