"""Штатный план двух служб и границы диалога без доступа к кластеру."""

import json
from pathlib import Path
from unittest.mock import patch

import portable_paired_release as panel
from test_portable_kubernetes import DesktopFixture


class PairedRelease(DesktopFixture):
    @classmethod
    def setUpClass(cls):
        # Статическая оснастка штатного валидатора без ввода пользователя и сетевых вызовов.
        cls.sample = panel.run(["node", "--input-type=module"], b"""
            import {pairedTokenReleaseFixture} from './fixtures/paired-token-release-synthetic.mjs';
            import {planPairedTokenRelease} from './paired-token-release-plan.mjs';
            import {fingerprint} from './scoped-release.mjs';
            const fixture=pairedTokenReleaseFixture();
            const plan=planPairedTokenRelease(fixture.manifest,fixture.current());
            console.log(JSON.stringify({manifest:fixture.manifest,plan,digest:fingerprint(plan)}));
        """, cwd=panel.CLI.parent, timeout=15)

    def setUp(self):
        super().setUp()
        sample = json.loads(self.sample)
        self.manifest, self.plan, self.digest = sample["manifest"], sample["plan"], sample["digest"]
        self.context = self.manifest["target"]["context"]
        self.fields = dict(context=self.context, directory=str(self.root))
        for key in ("kubeconfig", "input", "plan", "effect-journal", "open-plan", "open-evidence"):
            path = self.root / key
            path.touch(mode=0o600)
            path.write_bytes(b"synthetic fixture")
            self.fields[key] = str(path)
        Path(self.fields["input"]).write_text(json.dumps({"manifest": self.manifest}))
        view = {"current-context": self.context, "contexts": [{"name": self.context}],
                "clusters": [{"cluster": {"server": "https://synthetic.invalid"}}], "users": [{"user": {}}]}
        mock = patch.object(panel.wizard, "kubectl_bytes", return_value=json.dumps(view).encode())
        mock.start()
        self.addCleanup(mock.stop)

    def simulate(self, argv, timeout):
        self.assertEqual(argv[:2], ["node", str(panel.CLI)])
        self.assertIn(argv[2], panel.ACTIONS)
        self.assertLessEqual(timeout, 210)
        args = dict(zip(argv[3::2], argv[4::2], strict=True))
        self.assertNotEqual(args["--kubeconfig"], self.fields["kubeconfig"])
        self.assertEqual(json.loads(Path(args["--input"]).read_bytes())["manifest"], self.manifest)
        output = Path(args["--output"])
        self.assertFalse(output.exists())
        if argv[2] == "terminal-status":
            for key in ("plan", "effect-journal", "open-plan", "open-evidence"):
                self.assertEqual(args["--" + key], self.fields[key])
            result = dict(schema="kodex.paired-same-schema-api-terminal/v1", phase="ISOLATED_API_READY",
                          components=self.plan["components"], executorSHA="e" * 40, sourceSHA=self.manifest["sourceSHA"],
                          targetSHA256=panel.fingerprint(self.manifest["target"]), manifestSHA256=panel.fingerprint(self.manifest),
                          releaseReadiness="BLOCKED_NATIVE_RESTORE_CONSUMER_UNBOUND")
            summary = dict(terminalSHA256=panel.fingerprint(result), state=result["phase"],
                           releaseReadiness=result["releaseReadiness"])
        else:
            self.assertEqual("--plan" in args, argv[2] == "status")
            result = dict(schema="kodex.paired-token-release-record/v1", executorSHA="e" * 40, plan=self.plan)
            summary = dict(planSHA256=self.digest, state=self.plan["state"], releaseReadiness=self.plan["releaseReadiness"])
        panel.wizard.write_json(output, result)
        return json.dumps(summary).encode()

    def test_native_fingerprint_and_three_steps_only_write_new_private_reports(self):
        outputs = set()
        self.assertEqual(panel.fingerprint(self.plan), self.digest)
        with patch.object(panel, "run", side_effect=self.simulate):
            for mode in panel.ACTIONS:
                approved = panel.inspect(mode, self.fields)
                message, output = panel.inspect(mode, self.fields, approved)
                self.assertIn("заблокирован", message)
                self.assertIn("control-plane", message)
                self.assertIn("integration-gateway", message)
                self.assertNotIn("beforeSpec", message)
                self.assertNotIn("synthetic fixture", message)
                self.assertEqual(output.stat().st_mode & 0o777, 0o600)
                if mode == "plan":
                    self.fields["plan"] = str(output)
                outputs.add(output)
            self.assertEqual(len(outputs), 3)

    def test_deny_unapproved_commands_permissions_changed_destination_and_journal(self):
        with patch.object(panel, "run") as command:
            for action in ("apply", "resume", "rollback"):
                with self.assertRaises(panel.wizard.Rejected):
                    panel.inspect(action, self.fields)
            with self.assertRaises(panel.wizard.Rejected):
                panel.inspect("plan", dict(self.fields, context="other"))
            approval = panel.inspect("terminal-status", self.fields)
            journal = Path(self.fields["effect-journal"])
            journal.write_bytes(b"other")
            with self.assertRaises(panel.wizard.Rejected):
                panel.inspect("terminal-status", self.fields, approval)
            journal.chmod(0o644)
            with self.assertRaises(panel.wizard.Rejected):
                panel.inspect("terminal-status", self.fields)
            command.assert_not_called()

    def test_real_cli_rejects_incomplete_manifest_input_before_discovery(self):
        approval = panel.inspect("plan", self.fields)
        with self.assertRaises(panel.wizard.Rejected):
            panel.inspect("plan", self.fields, approval)
        self.assertFalse(list(self.root.glob("paired-*.json")))

    def test_output_cannot_claim_completion_or_opening_traffic(self):
        for state in ("APPLIED", "READY"):
            self.plan["state"] = state
            self.digest = panel.fingerprint(self.plan)
            with patch.object(panel, "run", side_effect=self.simulate), self.assertRaises(panel.wizard.Rejected):
                panel.inspect("status", self.fields, panel.inspect("status", self.fields))

    def test_dialog_cancel_then_access_denied(self):
        window = panel.PairedReleasePanel(self.window(), self.context, self.fields["kubeconfig"])
        window.values["directory"].set(self.fields["directory"])
        window.values["input"].set(self.fields["input"])
        with patch("tkinter.messagebox.askokcancel", side_effect=[False, True]) as confirm, \
                patch.object(panel, "run", side_effect=PermissionError("synthetic internal details")) as command:
            window.actions["plan"].invoke()
            self.idle(window)
            self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
            command.assert_not_called()
            window.actions["plan"].invoke()
            self.idle(window)
            self.assertEqual(window.status.get(), panel.FAILED)
            command.assert_called_once()
