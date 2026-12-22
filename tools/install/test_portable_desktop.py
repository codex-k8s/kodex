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

    def test_concurrent_window_reports_busy_directory_without_starting_a_second_check(self):
        with patch.object(wizard, "preflight") as preflight:
            with wizard.lock_directory(self.state):
                with self.assertRaises(wizard.Rejected) as rejected:
                    desktop.execute("preflight", self.fields)
                preflight.assert_not_called()
                self.assertIn("уже выполняется операция", wizard.failure_help(str(rejected.exception)))
            preflight.return_value = self.receipt
            desktop.execute("preflight", self.fields)
            preflight.assert_called_once()

    def test_default_storage_and_failed_probe(self):
        self.receipt["preflight"] = {"storageClasses": [], "storageClassUIDs": {"standard": "uid"}}
        with patch.object(wizard, "preflight", return_value=self.receipt):
            review = desktop.execute("preflight", self.fields)
        self.assertEqual(review.classes, ("standard",))
        with patch.object(wizard, "probe_storage", return_value={"status": "STORAGE_PROBE_FAILED"}):
            with self.assertRaisesRegex(wizard.Rejected, "STORAGE_PROBE_FAILED"):
                desktop.execute("probe-storage", self.fields, review, "standard")
        self.assertIn("SHA-256", wizard.failure_help("RENDER_DIGEST_MISMATCH"))

    def test_route_service_does_not_expose_status_payload_or_stale_success(self):
        import subprocess
        import provider_catalog_service as routes

        folder = self.state / ('provider-routes-' + wizard.checksum(b'fixture')[:16])
        folder.mkdir(mode=0o700)
        response = subprocess.CompletedProcess([], 0, stdout=b'active\n')
        with patch.object(routes, 'command', return_value=response) as control, patch.object(routes.time, 'time', return_value=500):
            self.assertIn('первой проверки', routes.service('routes-status', self.fields))
            status = folder / 'status.json'
            wizard.write_json(status, dict(step='PUBLISHED', updated=100))
            self.assertIn('свежего подтверждения нет', routes.service('routes-status', self.fields))
            wizard.write_json(status, dict(step='PUBLISHED', updated=499), replace=True)
            self.assertEqual(routes.service('routes-status', self.fields), routes.HELP['PUBLISHED'])
            wizard.write_json(status, dict(step='PRIVATE', updated=499), replace=True)
            self.assertNotIn('PRIVATE', routes.service('routes-status', self.fields))
            self.assertEqual(control.call_args.args[0], ['systemctl', '--user', 'is-active', routes.unit_name(folder, 'fixture')])
            status.chmod(0o644)
            with self.assertRaises(wizard.Rejected):
                routes.service('routes-status', self.fields)
            response.returncode = 1
            with self.assertRaisesRegex(wizard.Rejected, 'ROUTE_SERVICE_STOP_UNKNOWN'):
                routes.service('routes-stop', self.fields)
            self.assertTrue(status.is_file())

    def test_route_service_refuses_untrusted_context_before_execution(self):
        import provider_catalog_service as routes

        with patch.object(routes, 'command') as command:
            for action in routes.ACTIONS:
                with self.assertRaises(wizard.Rejected):
                    routes.service(action, dict(self.fields, context='../wrong'))
            command.assert_not_called()
