"""Границы диагностики k3d без соединения с реальным стендом."""

import importlib.util
import os
from pathlib import Path
from unittest.mock import patch

from test_portable_kubernetes import DesktopFixture
import portable_diagnostics as panel

capacity = panel._module("test_staging_capacity_preflight")
spec = importlib.util.spec_from_file_location("test_recovery", panel.wizard.ROOT / "tools/release/test_evicted_pod_metadata_recovery.py")
fixture = importlib.util.module_from_spec(spec)
spec.loader.exec_module(fixture)


class Diagnostics(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.kubeconfig = self.root / "source"
        self.kubeconfig.touch(mode=0o600)
        self.fields = {"context": "k3d-kodex", "kubeconfig": str(self.kubeconfig), "directory": str(self.root)}

    def test_private_connection_failure_stops_every_action_before_contact(self):
        self.kubeconfig.chmod(0o644)
        with patch.object(panel, "measure") as measure, patch.object(panel, "prove") as proof, \
                patch.object(panel, "cleanup") as cleanup:
            for action in panel.ACTIONS:
                with self.subTest(action=action):
                    result = panel.execute(action, self.fields)
                    self.assertEqual(result, panel.Report(panel.FAILURES["KUBECONFIG_FILE_UNAVAILABLE"]))
            for call in (measure, proof, cleanup):
                call.assert_not_called()

    def test_capacity_matches_cli_and_does_not_expose_raw_config_or_stats(self):
        case = capacity.CapacityTests()
        case.setUp()
        case.args.kubeconfig = str(self.kubeconfig)
        for action in ("recovery", "bounded-qa"):
            if action == "bounded-qa":
                case.bounded_qa()
            fields = dict(self.fields, budget=str(case.args.budget_bytes), reserve=str(case.args.reserve_bytes),
                          **dict(zip(panel.UIDS, capacity.UIDS)))
            with patch.object(panel.capacity.subprocess, "run", side_effect=case.response):
                result = panel.execute(action, fields)
                self.assertIn("не резервируется", result.message)
                self.assertNotIn("synthetic", result.details)
                for name in panel.capacity.NODES:
                    self.assertIn(name, result.details)
                    self.assertIn(str(case.summaries[name]["node"]["fs"]["availableBytes"]), result.details)
                no_room = panel.execute(action, dict(fields, reserve=str(600 * capacity.GIB)))
                self.assertEqual(no_room.message, panel.FAILURES["FILESYSTEM_BUDGET_UNSAFE"])
            with patch.object(panel.capacity.Reader, "get", side_effect=panel.capacity.Failure("KUBERNETES_READ_FAILED")):
                self.assertEqual(panel.execute(action, fields).message, panel.FAILURES["KUBERNETES_READ_FAILED"])
        self.assertIn("только ограниченная проверка", result.message)

    def test_proof_depends_on_cli_and_is_not_an_authorization(self):
        case = panel._module("test_deploy_local_cutover").EvictedProofTest()
        case.setUp()
        path = self.root / "targets.json"
        panel.wizard.write_json(path, case.targets)
        fields = dict(self.fields, workload=case.workload, deployment=case.uid,
                      selector=case.selector, targets=str(path))
        with patch.object(panel.absence, "BoundedCommands", return_value=case.command) as runner:
            report = panel.execute("prove", fields)
            self.assertIn("подтверждена", report.message)
            self.assertFalse(report.digest)
            self.assertEqual(case.boundaries, 2)
            self.assertEqual(runner.call_args.kwargs["kubeconfig"], str(self.kubeconfig))
            case.tasks += "a" * 64 + "\n"
            self.assertEqual(panel.execute("prove", fields).message, panel.FAILURES["RECOVERY_RUNTIME_ABSENCE_NOT_PROVEN"])
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("prove", dict(fields, context="other"))

    def test_real_metadata_cli_lost_ack_manual_status_and_pin(self):
        case = fixture.RecoveryTest()
        case.setUp()
        self.addCleanup(case.doCleanups)
        directory = case.directory
        fields = dict(self.fields, directory=str(directory), target=str(directory / "target.json"),
                      kubeconfig=str(directory / "kubeconfig"), count="2", attempts="1")
        with patch.dict(os.environ, PATH=str(directory / "bin") + os.pathsep + os.environ["PATH"]):
            approved = panel.execute("plan", fields)
            self.assertTrue(approved.digest)
            plan = case.read("recovery-plan.json")
            self.assertEqual(approved.digest, fixture.RECOVERY.fingerprint(plan))
            for pod in plan["preimage"]["pods"]:
                self.assertIn(pod["metadata"]["uid"], approved.details)
            self.assertNotIn("spec", approved.details)
            self.assertFalse(panel.execute("apply", fields).digest)
            Path(fields["kubeconfig"]).write_text("changed")
            self.assertFalse(panel.execute("apply", fields, approved).digest)
            self.assertEqual(case.read()["effects"], [])
            Path(fields["kubeconfig"]).write_text("synthetic")
            case.edit(lambda state: state.update(lostACK=True))
            self.assertEqual(panel.execute("apply", fields, approved).message, panel.UNKNOWN)
            self.assertEqual(len(case.read()["effects"]), 1)
            retry = panel.execute("apply", fields, approved)
            self.assertEqual(retry.message, panel.FAILURES["RECOVERY_UNKNOWN_STATUS_REQUIRED"])
            resume = panel.execute("status", fields)
            self.assertEqual(resume.digest, approved.digest)
            self.assertEqual(len(case.read()["effects"]), 1)
            case.edit(lambda state: state.pop("lostACK"))
            result = panel.execute("apply", fields, resume)
            self.assertIn("Завершено", result.message)
            self.assertFalse(result.digest)
            self.assertEqual(panel.execute("status", fields), result)
            self.assertEqual(len(case.read()["effects"]), 2)

    def test_hidden_panel_cancel_and_input_change_disable_cleanup(self):
        window = panel.DiagnosticsPanel(self.window(), "k3d-kodex", str(self.kubeconfig))
        window.values["mode"].set(panel.PAGES[2])
        self.assertTrue(window.actions["apply"].instate(("disabled",)))
        window.show(panel.Report("Сверьте", "Данные", "a" * 64))
        with patch("tkinter.messagebox.askokcancel", return_value=False) as confirm, patch.object(panel, "execute") as execute:
            window.actions["apply"].invoke()
            self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
            execute.assert_not_called()
        window.values["attempts"].set("2")
        self.assertTrue(window.actions["apply"].instate(("disabled",)))
        self.assertIsNone(window.approved)
