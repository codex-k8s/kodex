"""Проверка точного предварительного плана, потери ответа и восстановления без внешних эффектов."""

from datetime import datetime, timedelta, timezone
import json
import os
import subprocess
from unittest.mock import patch

import portable_backup_run as panel
from test_portable_backup_catalog import BACKUP, OTHER, REVISION, METADATA, DRILL, TARGET
from test_portable_kubernetes import DesktopFixture


class BackupRunTest(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.fields = dict(directory=str(self.root), environment="Стенд", revision=REVISION, prefix="test",
                           days="30", keep="14", target=TARGET, targets_backup_id=BACKUP, targets_approval_id="approval",
                           targets_restore_id="rehearsal")
        self.proof = dict(schemaVersion=1, backupId=BACKUP, restoreId="rehearsal", approvalId="approval",
                          targetSetSha256=TARGET, expiresAt=(datetime.now(timezone.utc)+timedelta(hours=1)).isoformat())
        for name in ("targets", "approval", "credentials", "repository"):
            path = self.root / (name + ".json")
            path.write_text(json.dumps(self.proof if name == "approval" else {"private": "fixture"}))
            path.chmod(0o400)
        self.fields.update(targets_file=str(self.root/"targets.json"), targets_approval=str(self.root/"approval.json"))
        self.plan = dict(digest=REVISION, delete=[OTHER], remaining=14, protected=False, databases=[], stores=[])
        self.commands = []
        self.enterContext(patch.object(panel.targets, "build_controller"))
        self.enterContext(patch.object(panel.shutil, "which", return_value="/tool"))
        self.real_call = panel.call
        self.enterContext(patch.object(panel, "call", side_effect=self.call))

    def call(self, executable, command, env):
        self.commands.append((command, dict(env)))
        return {"inspect-backup-policy":dict(self.plan, databases=["primary"], stores=["archive"]),
                "inspect-retention": self.plan, "retain-reviewed":dict(digest=REVISION, backupId=""),
                "backup-reviewed":dict(digest=REVISION, backupId=BACKUP), "fingerprint-targets":{"targetSetSha256":TARGET},
                "inspect-backup":METADATA, "preflight-restore":{"state":"EMPTY_TARGETS_READY"},
                "restore-drill-reviewed":None, "inspect-restore-drill":DRILL}[command]

    def fields_for(self, step):
        filename = "credentials.json" if step == panel.BACKUP else "repository.json"
        return dict(self.fields, step=panel.STEPS[step], file=str(self.root/filename))

    def test_backup_selects_sources_and_keeps_safe_receipt_across_reopen(self):
        fields = self.fields_for(panel.BACKUP)
        with patch.dict(os.environ, {"AWS_PROFILE":"ignored"}):
            plan = panel.execute("review", fields)
            self.assertEqual(plan.rows, ("База · primary", "Хранилище · archive", "Удаление · "+OTHER))
            self.assertIn(BACKUP, panel.execute("apply", fields, plan))
        self.assertIn(BACKUP, panel.execute("receipt", fields))
        self.assertNotIn("private", repr(plan))
        command, env = self.commands[-1]
        self.assertEqual(command, "backup-reviewed")
        self.assertEqual(env["BACKUP_CONTROLLER_REVIEWED_RETENTION_SHA256"], REVISION)
        self.assertEqual(env["BACKUP_CONTROLLER_RETENTION_MINIMUM_AGE"], "720h")
        self.assertNotIn("AWS_PROFILE", env)
        self.assertNotIn("BACKUP_CONTROLLER_REPOSITORY_CREDENTIALS_FILE", env)

    def test_retention_failure_preserves_verified_backup_and_blocks_recreation(self):
        fields = self.fields_for(panel.BACKUP)
        plan = panel.execute("review", fields)
        partial = dict(status=panel.PARTIAL, digest=REVISION, backupId=BACKUP)
        def run(executable, command, env):
            if command != panel.BACKUP:
                return self.call(executable, command, env)
            return self.real_call(executable, command, env)

        process = subprocess.CompletedProcess([], 1, json.dumps(partial).encode(), b"private-error")
        with patch.object(panel, "call", side_effect=run), patch.object(subprocess, "run", return_value=process) as start:
            result = panel.execute("apply", fields, plan)
            self.assertIsInstance(result, panel.Pending)
            for message in (result, panel.execute("receipt", fields)):
                self.assertIn(BACKUP, message)
                self.assertIn(panel.PARTIAL_NOTICE, message)
                self.assertNotIn("private", message)
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", fields, plan)
            self.assertEqual(start.call_count, 1)
            for code, status in ((1, "UNKNOWN"), (0, panel.PARTIAL), (2, panel.PARTIAL)):
                process.returncode = code
                process.stdout = json.dumps(dict(partial, status=status)).encode()
                with self.assertRaises(panel.wizard.Rejected):
                    self.real_call(self.root / "controller", panel.BACKUP, {})

    def test_pins_catalog_and_rejects_receipt_mismatch_before_second_write(self):
        fields = self.fields_for("retain-reviewed")
        review = panel.execute("review", fields)
        self.plan["delete"] = [BACKUP]
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", fields, review)
        self.assertEqual([cmd for cmd, _ in self.commands], ["inspect-retention"]*2)
        self.plan["digest"] = TARGET
        plan = panel.execute("review", fields)
        for _ in range(2):
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", fields, plan)
        self.assertEqual(sum(cmd=="retain-reviewed" for cmd, _ in self.commands), 1)
        self.assertIn("не подтверждён", panel.execute("receipt", fields))

    def test_protected_catalog_empty_plan_and_scope_validation(self):
        fields = self.fields_for("retain-reviewed")
        for changed in ({"days":"0"},{"keep":"1001"},{"prefix":"../other"},{"revision":"latest"}):
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("review", dict(fields, **changed))
        self.assertFalse(self.commands)
        self.plan.update(protected=True)
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("review", fields)
        self.plan.update(delete=[], remaining=0)
        review = panel.execute("review", fields)
        self.assertIn("Удаление запрещено", review.details)
        self.assertIn("подтверждён", panel.execute("apply", fields, review))

    def test_restore_requires_independent_pins_and_validates_actual_receipt(self):
        fields = self.fields_for(panel.RESTORE)
        for changed in ({"environment":"Рабочая"}, {"targets_approval_id":"foreign"}, {"target":REVISION}):
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("review", dict(fields, **changed))
        plan = panel.execute("review", fields)
        self.assertIn("совпала с планом", panel.execute("apply", fields, plan))
        self.assertEqual([cmd for cmd, _ in self.commands[-5:]], ["fingerprint-targets", "inspect-backup",
                        "preflight-restore", "restore-drill-reviewed", "inspect-restore-drill"])
        env = self.commands[-2][1]
        self.assertEqual(env["BACKUP_CONTROLLER_EXPECTED_APPROVAL_ID"], "approval")
        self.assertEqual(env["BACKUP_CONTROLLER_EXPECTED_TARGET_SHA256"], TARGET)
        self.assertEqual(env["BACKUP_CONTROLLER_REVIEWED_MANIFEST_SHA256"], plan.binding[3].pin)
        self.assertNotIn("BACKUP_CONTROLLER_REVIEWED_MANIFEST_SHA256", self.commands[-1][1])
        self.assertNotIn("hidden-fixture", str(plan.rows))

    def test_missing_permission_or_nonempty_targets_do_not_start_restore(self):
        fields = self.fields_for(panel.RESTORE)
        def denied(*args):
            if args[1] == "preflight-restore":
                raise PermissionError
            return self.call(*args)

        def occupied(*args):
            if args[1] == "preflight-restore":
                return {"state":"NONEMPTY"}
            return self.call(*args)

        for effect, expected in ((denied, PermissionError), (occupied, panel.wizard.Rejected)):
            with patch.object(panel, "call", side_effect=effect), self.assertRaises(expected):
                panel.execute("review", fields)
        self.assertNotIn("restore-drill-reviewed", [cmd for cmd, _ in self.commands])

    def test_tk_lists_exact_deletions_and_requires_fresh_confirmation(self):
        fields = self.fields_for(panel.BACKUP)
        dialog = panel.BackupPanel(self.window(), fields)
        for key in ("directory", "prefix", "file", "revision"):
            dialog.values[key].set(fields[key])
        dialog.start("review")
        self.idle(dialog)
        self.assertIn(OTHER, dialog.preview.get("1.0","end"))
        with patch("tkinter.messagebox.askokcancel", return_value=False):
            dialog.start("apply")
        self.assertEqual(len(self.commands), 1)
        dialog.values["step"].set(panel.STEPS[panel.RESTORE])
        self.assertTrue(dialog.action_buttons["apply"].instate(("disabled",)))
        self.assertNotIn(OTHER, dialog.preview.get("1.0","end"))
