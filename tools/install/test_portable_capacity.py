"""Проверки мастера без доступа к дискам, Docker и реальному PostgreSQL."""

from unittest.mock import patch

import portable_capacity as panel
from test_portable_kubernetes import DesktopFixture

fixture = panel._module("test_local_postgresql_cpu")


class CapacityTest(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.fields = dict(directory=str(self.root), sha="a" * 40, operation=panel.OPERATIONS["cpu"])
        client = fixture.Client(fixture.fixture())
        self.client = client
        config = self.root / "source"
        config.touch(mode=0o600)
        for override in (patch.object(panel.cpu, "Kubectl", return_value=client),
                         patch.object(panel.cpu, "KUBECONFIG", str(config))):
            override.start()
            self.addCleanup(override.stop)

    def test_exact_change_then_readback_after_restart(self):
        plan = panel.execute("plan", self.fields)
        self.assertEqual(self.client.commands, [])
        self.assertEqual(plan.pins["cpu_limit"], "2")
        result = panel.execute("apply", self.fields, plan)
        self.assertTrue(result["changed"])
        self.assertEqual(result["cpu_limit"], "4")
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, plan)
        self.assertEqual(panel.execute("observe", self.fields)["status"], "READY")
        self.assertEqual(len(self.client.commands), 2)

    def test_wrong_target_and_changed_pod_no_write(self):
        plan = panel.execute("plan", self.fields)
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", dict(self.fields, operation=panel.OPERATIONS["reserve"]), plan)
        self.client.value[1]["metadata"]["uid"] = "33333333-3333-4333-8333-333333333333"
        with self.assertRaises(panel.cpu.Failure):
            panel.execute("apply", self.fields, plan)
        self.assertEqual(self.client.commands, [])

    def test_capacity_denies_unpinned_helper(self):
        with patch.object(panel, "HELPER", self.root / "handler"), patch.object(panel.subprocess, "run") as call:
            with self.assertRaises((panel.wizard.Rejected, OSError)):
                panel.prepare("apply", self.fields["sha"])
            call.assert_not_called()

    def test_recovery_checks_stage_and_binds_journal(self):
        with patch.object(panel, "storage_command", return_value={"phase": "SWITCHING",
                          "fingerprint": "0"*64, "journalDigest": "1"*64}) as command:
            with self.assertRaises(panel.wizard.Rejected):
                panel.prepare("retire", "")
            self.fields["operation"] = panel.OPERATIONS["resume"]
            plan = panel.execute("plan", self.fields)
            panel.execute("apply", self.fields, plan)
            command.assert_called_with("resume", self.fields["sha"], plan.pins)

    def test_uncertain_disk_operation_never_repeated(self):
        self.fields["operation"] = panel.OPERATIONS["reserve"]
        with patch.object(panel.reserve, "execute", side_effect=[{"fingerprint": "0"*64},
                                                              {"status": "UNKNOWN"}]) as call:
            plan = panel.execute("plan", self.fields)
            for _ in range(2):
                with self.assertRaises(panel.wizard.Rejected):
                    panel.execute("apply", self.fields, plan)
            self.assertEqual(call.call_count, 2)
        with patch.object(panel.reserve, "snapshot", return_value={"binding": {"superblock": {
                "Reserved block count": 10}}, "availableBytes": 2048}):
            self.assertEqual(panel.execute("observe", self.fields)["reservedBlocks"], 10)

    def test_confirmation_and_edit(self):
        view = panel.CapacityPanel(self.window())
        view.values["directory"].set(str(self.root))
        view.actions["plan"].invoke()
        self.idle(view)
        self.assertIsNotNone(view.plan)
        with patch("tkinter.messagebox.askokcancel", return_value=False):
            view.actions["apply"].invoke()
        self.assertEqual(self.client.commands, [])
        view.values["operation"].set(panel.OPERATIONS["apply"])
        self.assertTrue(view.actions["apply"].instate(["disabled"]))
        self.assertIsNone(view.plan)
