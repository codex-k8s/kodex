"""Операторский мастер до запуска Control Center использует проверки существующей поставки."""

from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

import portable_desktop as desktop
import portable_wizard as wizard


class DesktopTest(unittest.TestCase):
    def setUp(self):
        directory = TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.state = Path(directory.name)
        self.config = dict(schema=wizard.FORMAT, identity="bundled", tls="managed",
                           context="fixture", kubeconfig="/private/kubeconfig", render="/private/render",
                           render_sha256="a"*64)
        self.fields = dict(state=str(self.state), **self.config)
        self.candidate = dict(images=["fixture"], sourceSHA="b"*40, renderSHA256="a"*64, schemaHeads={"test": 1})
        self.receipt = dict(schema=wizard.PREFLIGHT_FORMAT, configuration=self.config, plan=self.candidate,
                            target=dict(clusterUID="fixture", hasInstallation=False), preflight=dict(storageClasses=["fast"]))
        render = patch.object(wizard, "render_options", side_effect=lambda config: config)
        render.start()
        self.addCleanup(render.stop)

    def test_apply_requires_original_preview_after_restart(self):
        with patch.object(wizard, "preflight", return_value=self.receipt) as prepare:
            review = desktop.execute("preflight", self.fields)
            self.assertEqual(review.classes, ("fast",))
            self.assertNotIn("/private", review.summary)
            self.assertEqual(desktop.execute("preflight", self.fields), review)
            prepare.assert_called_once()
        with patch.object(wizard, "reconcile", return_value={"status": "READ_BACK"}) as apply:
            with self.assertRaises(wizard.Rejected):
                desktop.execute("apply", self.fields)
            self.assertEqual(desktop.execute("apply", self.fields, review), "READ_BACK")
            self.receipt["target"]["clusterUID"] = "changed"
            wizard.write_json(self.state / "preflight.json", self.receipt, replace=True)
            with self.assertRaises(wizard.Rejected):
                desktop.execute("apply", self.fields, review)
            apply.assert_called_once_with(self.config, self.state)

    def test_unknown_action_lock_and_rights(self):
        with self.assertRaises(wizard.Rejected):
            desktop.execute("exec", self.fields)
        with wizard.lock_directory(self.state), self.assertRaises(wizard.Rejected):
            desktop.execute("plan", self.fields)
        self.state.chmod(0o755)
        with self.assertRaises(wizard.Rejected):
            desktop.execute("plan", self.fields)

    def test_resume_precondition_and_probe_class(self):
        with patch.object(wizard, "preflight", return_value=self.receipt):
            review = desktop.execute("preflight", self.fields)
        with patch.object(wizard, "resume_installation", side_effect=wizard.Rejected("RESUME_PLAN_MISMATCH")) as resume:
            with self.assertRaises(wizard.Rejected):
                desktop.execute("resume", self.fields, review)
            resume.assert_called_once_with(self.config, self.state, check_only=True)
        with patch.object(wizard, "probe_storage") as probe:
            with self.assertRaises(wizard.Rejected):
                desktop.execute("probe-storage", self.fields, review, "other")
            probe.assert_not_called()

    def test_default_storage_and_failed_probe(self):
        self.receipt["preflight"] = {"storageClasses": [], "storageClassUIDs": {"standard": "uid"}}
        with patch.object(wizard, "preflight", return_value=self.receipt):
            review = desktop.execute("preflight", self.fields)
        self.assertEqual(review.classes, ("standard",))
        with patch.object(wizard, "probe_storage", return_value={"status": "STORAGE_PROBE_FAILED"}):
            with self.assertRaisesRegex(wizard.Rejected, "STORAGE_PROBE_FAILED"):
                desktop.execute("probe-storage", self.fields, review, "standard")
        self.assertIn("SHA-256", wizard.failure_help("RENDER_DIGEST_MISMATCH"))
