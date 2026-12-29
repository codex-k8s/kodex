"""Проверки выбора профиля, восстановления и отказа до повторного эффекта."""

from contextlib import contextmanager
import json
from pathlib import Path
import re
import sys
from unittest.mock import patch

import portable_maintenance as panel
import portable_operation as common
from test_portable_kubernetes import DesktopFixture


class Maintenance(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.uid = "10000000-0000-4000-8000-000000000001"
        self.intent = "10000000-0000-4000-8000-000000000002"
        self.kube = self.root / "private"
        self.kube.touch(mode=0o600)
        self.kube.write_bytes(b"synthetic-material")
        self.identity = (dict(kubeconfigSHA256=panel.wizard.checksum(self.kube.read_bytes())), self.uid, "a" * 40)
        self.calls = []
        self.fields = dict(context="synthetic", directory=str(self.root), source=str(self.root), revision="f" * 40,
                           kubeconfig=str(self.kube), tool=panel.TOOLS["migration"][0], mode=panel.MODES["plan"],
                           profile="mailbox-observation")
        self.migration = dict(kind="CONTROL_PLANE_MIGRATION", migrationVersion="20260908000500", clusterUID=self.uid,
                              profile=self.fields["profile"], hidden="private-sentinel")
        self.status = "RUNNING"
        for obj, name, effect in ((panel, "target", self.target), (panel, "invoke", self.invoke),
                                  (panel.wizard, "namespace_uid", lambda *_: self.uid)):
            mock = patch.object(obj, name, side_effect=effect)
            mock.start()
            self.addCleanup(mock.stop)

    @contextmanager
    def target(self, fields):
        yield {"kubeconfig": "sealed", "context": fields["context"]}, self.identity

    def invoke(self, argv, *_args, **kwargs):
        self.assertEqual(argv[0], "node")
        self.assertEqual(kwargs["kubeconfig"], "sealed")
        self.calls.append(argv)
        if argv[2] == "plan":
            self.plan = Path(argv[argv.index("--plan") + 1])
            panel.wizard.write_json(self.plan, self.migration)
            return json.dumps(dict(status="PLANNED", planSHA256=panel.fingerprint(self.migration))).encode()
        if argv[2] == "apply":
            self.assertIn("APPLY-STAGING-CP-MIGRATION", argv)
            panel.wizard.write_json(Path(argv[argv.index("--evidence") + 1]), dict(status="INTENT"), replace=True)
        return json.dumps(dict(status=self.status, details="private-sentinel")).encode()

    def approved(self):
        return panel.execute("apply", self.fields, panel.execute("review", self.fields))

    def test_unknown_effect_warning_only_for_recorded_attempts(self):
        window = panel.MaintenancePanel.__new__(panel.MaintenancePanel)
        for key, label in panel.MODES.items():
            fields = dict(tool=panel.TOOLS["migration"][0], profile="legacy", mode=label)
            message = window.apply_failure(fields)
            if key in ("status", "inspect"):
                self.assertIn("повторите сверку", message)
            elif key == "plan" or key.startswith("plan-"):
                self.assertIn("План не подтверждён", message)
            elif key == "apply-artifact-grant-catalog":
                self.assertIn(common.UNKNOWN, message)
                self.assertIn("сверить существующее задание", message)
            else:
                self.assertEqual(message, common.UNKNOWN)

    def test_exact_native_profiles_and_modes(self):
        def registry(name, marker):
            source = (panel.wizard.ROOT / "tools/release" / name).read_text().split(marker, 1)[1].split("\n};", 1)[0]
            return set(re.findall("^  '?([a-z0-9-]+)'?: ?[{]", source, re.M))
        self.assertEqual(set(panel.LEGACY), registry("control-plane-migration.mjs", "const profiles = {"))
        self.assertEqual(set(panel.IMMUTABLE) - {panel.WORKFLOW},
                         registry("control-plane-immutable-migration.mjs", "const immutableProfiles"))
        self.assertIn("abort", panel.modes("migration", panel.WORKFLOW))
        self.assertIn("retry", panel.modes("migration", panel.PERSONAL[1]))
        self.assertNotIn("retry", panel.modes("migration", panel.TELEGRAM[1]))
        self.assertNotIn("stop", panel.modes("migration", "legacy"))
        self.assertNotIn("cancel-stop", panel.modes("backup-stop", panel.SENTRY[1]))
        for tool, profile, mode in (("x", panel.WORKFLOW, "plan"), ("migration", "unknown", "apply"),
                                    ("migration", panel.PERSONAL[0], "abort")):
            with self.assertRaises(panel.wizard.Rejected):
                panel.slots(tool, profile, mode)

    def test_only_executor_flags_and_valid_document_labels(self):
        for tool, (_, program) in panel.TOOLS.items():
            source = (panel.wizard.ROOT / "tools/release" / (program + ".mjs")).read_text()
            for profile in panel.profiles(tool):
                for mode in panel.modes(tool, profile):
                    with self.subTest(tool=tool, profile=profile, mode=mode):
                        required, optional = panel.slots(tool, profile, mode)
                        self.assertEqual(len(set(required + optional)), len(required + optional))
                        self.assertLessEqual(set(required + optional), set(panel.FILES))
                        files = {key: str(self.root / key) for key in required}
                        if "stopped-plan" in files:
                            panel.wizard.write_json(Path(files["stopped-plan"]), dict(sourceSHA="a" * 40), replace=True)
                        opts = panel.arguments(tool, profile, mode, "test", str(self.kube),
                            files, dict.fromkeys(files, "d" * 64), self.root / "plan",
                            dict(source=dict(revision="a" * 40)), "a" * 40, "d" * 64)
                        flags = [key for key in opts if key.startswith("--")]
                        self.assertEqual(len(flags), len(set(flags)))
                        self.assertLessEqual(set(flags), set(re.findall("--[a-z-]+", source)))
                        if mode in ("status", "inspect"):
                            self.assertNotIn("--confirm", flags)
                            self.assertNotIn("--approved-plan-sha", flags)

    def test_real_worker_rejects_unrelated_context_before_contact(self):
        argv = panel.arguments("worker", "—", "plan", "synthetic", str(self.kube), {}, {}, self.root / "result",
                               None, self.identity[2], "")
        with self.assertRaises(panel.wizard.Rejected):
            common.invoke(argv, 10)
        self.assertFalse((self.root / "result").exists())

    def test_plan_and_restart_status_without_replay(self):
        self.assertIn("План сохранён", self.approved())
        self.fields.update(mode=panel.MODES["apply"], plan=str(self.plan))
        self.assertIsInstance(self.approved(), panel.Pending)
        with self.assertRaises(panel.wizard.Rejected):
            self.approved()
        self.assertIn("Дождитесь", panel.execute("receipt", self.fields))
        self.status = "PASS"
        self.fields["mode"] = panel.MODES["inspect"]
        result = self.approved()
        self.assertIn("PASS", result)
        self.assertNotIn("private-sentinel", result)
        self.fields["mode"] = panel.MODES["apply"]
        self.assertIn("подтвердил", panel.execute("receipt", self.fields))
        self.assertIn("Повторный запуск", self.approved())
        self.assertEqual([argv[2] for argv in self.calls], ["plan", "apply", "inspect"])

    def test_verified_no_effect_allows_explicit_retry_only_same_evidence(self):
        self.approved()
        self.fields.update(mode=panel.MODES["apply"], plan=str(self.plan))
        self.status = "UNKNOWN"
        with self.assertRaises(panel.wizard.Rejected):
            self.approved()
        self.fields["mode"] = panel.MODES["inspect"]
        self.status = "CREATE_NOT_ATTEMPTED"
        self.assertIn("Действие не выполнялось", self.approved())
        self.fields["mode"] = panel.MODES["apply"]
        self.status = "PASS"
        self.assertIn("PASS", self.approved())
        self.assertEqual([argv[2] for argv in self.calls], ["plan", "apply", "inspect", "apply"])

    def test_observation_does_not_promote_check_or_stale_resource_version(self):
        self.assertEqual(list(panel.observations("migration", {"status":"PASS","operation":"check"}, {})),
                         [("check","VERIFIED")])
        self.assertFalse(list(panel.observations("backup-stop",{"state":"BEFORE","resourceVersion":"2"},
                                                 {"beforeResourceVersion":"1"})))
        self.assertFalse(list(panel.observations("mail",{"stage":"stopped","podsGone":False},{})))
        self.assertFalse(list(panel.observations("migration",{"status":"RESERVED_NOT_CREATED"},{})))

    def test_catalog_recovery_binds_attempt_journal_and_receipt(self):
        plan = dict(self.migration, profile=panel.PERSONAL[1], migrationVersion="20261114170000")
        path = self.root / "plan"
        journal = self.root / "migration.jsonl"
        other = self.root / "other.jsonl"
        panel.wizard.write_json(path, plan)
        for file in (journal, other):
            panel.wizard.write_json(file, {"type": "HEADER"})
        self.fields.update(plan=str(path), evidence=str(journal), profile=plan["profile"],
                           mode=panel.MODES["apply-artifact-grant-catalog"], repair="b" * 64)
        with patch.object(panel, "invoke", side_effect=panel.wizard.Rejected("SYNTHETIC_LOST_ACK")):
            with self.assertRaises(panel.wizard.Rejected):
                self.approved()

        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("review", dict(self.fields, evidence=str(other)))
        review = panel.execute("review", self.fields)
        self.assertIn("Новое задание не создаётся", review.details)
        journal.write_bytes(journal.read_bytes() + b'{"type":"CHANGED"}\n')
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, review)
        self.assertEqual(self.calls, [])

        valid = dict(status="ARTIFACT_GRANT_CATALOG_APPLIED", jobUID=self.uid, schemaVersion=20261121000100,
                     migrationPlanSHA256=panel.fingerprint(plan), planSHA256=self.fields["repair"])
        for wrong in (dict(migrationPlanSHA256="a" * 64), dict(planSHA256="d" * 64),
                      dict(jobUID="private-sentinel"), dict(schemaVersion=20261114170000), dict(status="PASS")):
            with patch.object(panel, "invoke", return_value=json.dumps(valid | wrong).encode()):
                with self.assertRaises(panel.wizard.Rejected):
                    self.approved()
            self.assertIn(common.UNKNOWN, panel.execute("receipt", self.fields))
        with patch.object(panel, "invoke", return_value=json.dumps(valid).encode()) as run:
            self.assertIn(self.uid, self.approved())
            self.assertEqual(run.call_args.args[0][-2:], ["--artifact-grant-catalog-recovery-sha",
                                                          panel.wizard.checksum(journal.read_bytes())])
            self.assertIn("подтвердил завершение", panel.execute("receipt", self.fields))
            self.assertIn("Повторный запуск", self.approved())
            run.assert_called_once()

    def test_unknown_result_blocks_replay_and_new_profile_cannot_adopt_plan(self):
        self.approved()
        self.fields.update(mode=panel.MODES["apply"], plan=str(self.plan))
        self.status = "UNKNOWN"
        for _ in range(2):
            with self.assertRaises(panel.wizard.Rejected):
                self.approved()
        self.assertIn(common.UNKNOWN, panel.execute("receipt", self.fields))
        self.fields.update(profile="legacy")
        with self.assertRaises(panel.wizard.Rejected):
            self.approved()
        self.assertEqual(len(self.calls), 2)

    def test_reject_incomplete_pairs_changed_evidence_kubeconfig_and_rights(self):
        self.approved()
        self.fields.update(mode=panel.MODES["apply"], plan=str(self.plan))
        approved = panel.execute("review", self.fields)
        panel.wizard.write_json(Path(str(self.plan) + ".jsonl"), {"status": "INTENT"})
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, approved)
        self.kube.write_bytes(b"changed")
        with self.assertRaises(panel.wizard.Rejected):
            self.approved()
        self.plan.chmod(0o644)
        with self.assertRaises(panel.wizard.Rejected):
            self.approved()
        self.assertEqual(len(self.calls), 1)
        fields = dict(self.fields, mode=panel.MODES["plan"], profile="outbox-index")
        for key in ("base-render", "publication-plan", "publication-evidence", "predecessor-plan"):
            path = self.root / key
            panel.wizard.write_json(path, {})
            fields[key] = str(path)
        with self.assertRaises(panel.wizard.Rejected):
            panel.documents(fields)

    def test_pause_cancel_stop_and_state_guard(self):
        plan = dict(maintenanceID=self.intent, deploymentUID=self.uid)
        def read(item, mode="status"):
            return panel.result("backup-stop", panel.WORKFLOW, mode, json.dumps(item), None, self.identity, plan)
        self.assertIsInstance(read(dict(plan, type="OBSERVED", state="CONVERGING")), panel.Pending)
        self.assertIn("STOPPED", read(dict(plan, type="OBSERVED", state="STOPPED")))
        with self.assertRaises(panel.wizard.Rejected):
            read(dict(plan, type="OBSERVED", state="STOPPED", deploymentUID=self.intent))
        for closed in (False, True):
            result = dict(state="BEFORE", boundaryClosed=closed, outcome="UNBOUND_NOT_STARTED")
            if closed:
                self.assertIn("UNBOUND_NOT_STARTED", read(result, "cancel-stop"))
            else:
                with self.assertRaises(panel.wizard.Rejected):
                    read(result, "cancel-stop")

    def test_historical_inspector_rejection_keeps_attempt_unconfirmed(self):
        def incompatible(*args, **kwargs):
            script = ("import sys; print('private-sentinel', file=sys.stderr); "
                      "print('PORTABLE_INSPECTOR_KUBECONFIG_BINDING_UNSUPPORTED'); sys.exit(1)")
            return common.invoke([sys.executable, "-c", script], 5, kubeconfig=str(self.kube),
                                 connection_binding={"resolvedKubeconfigSHA256": "a" * 64})

        dialog = panel.MaintenancePanel(self.window(), self.fields["context"], str(self.kube))
        for key, value in self.fields.items():
            dialog.values[key].set(value)
        dialog.start("review")
        self.idle(dialog)
        with patch.object(panel, "invoke", incompatible), patch("tkinter.messagebox.askokcancel", return_value=True):
            dialog.start("apply")
            self.idle(dialog)
        self.assertIn("отклонила защищённый снимок", dialog.status.get())
        self.assertIn("не подтверждён", dialog.status.get())
        self.assertNotIn("private-sentinel", dialog.status.get())
        self.assertIsNone(dialog.approved)

    def test_dialog_cancellation_and_file_input_revocation(self):
        dialog = panel.MaintenancePanel(self.window(), self.fields["context"], str(self.kube))
        for key, value in self.fields.items():
            dialog.values[key].set(value)
        dialog.start("review")
        self.idle(dialog)
        self.assertIsInstance(dialog.approved, panel.Review)
        with patch("tkinter.messagebox.askokcancel", return_value=False):
            dialog.start("apply")
        self.assertFalse(self.calls)
        dialog.values["tool"].set(panel.TOOLS["api-cancel"][0])
        self.assertEqual(set(dialog.table.get_children()), {"target", "closed-plan", "closed-evidence"})
        self.assertTrue(dialog.action_buttons["apply"].instate(("disabled",)))
        self.assertIsNone(dialog.approved)
        with patch("tkinter.filedialog.askopenfilename", return_value=str(self.root / "target")):
            dialog.choose()
        self.assertEqual(dialog.documents, {"target": str(self.root / "target")})
        dialog.values["tool"].set(panel.TOOLS["archive"][0])
        self.assertFalse(dialog.documents)
        self.assertEqual(dialog.fields()["mode"], panel.MODES["inspect"])
