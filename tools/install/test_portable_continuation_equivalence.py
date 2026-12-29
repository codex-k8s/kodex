"""Продолжение прерванной установки с раздельными квитанциями мастера и CLI."""

from contextlib import nullcontext, redirect_stdout, redirect_stderr
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import time
from tkinter import ttk
import unittest
from unittest.mock import patch

import portable_desktop as desktop
import portable_wizard as wizard
from test_portable_gui import NetworkTools, descendants
import test_portable_wizard as fixtures


class Continuation(NetworkTools, unittest.TestCase):
    def prepare(self):
        target = fixtures.WizardTest()
        self.addCleanup(target.doCleanups)
        target.setUp()
        target.saved_workloads()
        self.target = target
        self.completed = False
        self.executed = []
        self.reads = []

        def connection(config, *, static):
            self.assertTrue(static)
            return nullcontext((config, {"resolvedKubeconfigSHA256": fixtures.TARGET["resolvedKubeconfigSHA256"]}))

        self.enterContext(patch.object(wizard, "sealed_connection", side_effect=connection))
        self.enterContext(patch.object(subprocess, "Popen", side_effect=self.native))

    def native(self, args, *, stdout, **options):
        """Вместо изменения установки проверяет команду и сохраняет эффект до потери ответа."""
        def value(key):
            self.assertEqual(args.count(key), 1)
            return args[args.index(key)+1]
        self.assertEqual(args[:2], [str(wizard.ROOT / "install.sh"), "--portable-release"])
        self.assertEqual(value("--context"), "fixture")
        self.assertEqual(value("--expected-cluster-uid"), fixtures.CLUSTER)
        self.assertEqual(value("--expected-installation-namespace"), fixtures.NAMESPACE)
        self.assertEqual(value("--bootstrap-completion-sha256"), self.target.completion[1])
        render = wizard.checksum(Path(value("--render")).read_bytes())
        self.assertEqual(render, value("--render-sha256"))
        mode = value("--mode")
        status = 0
        if mode == "readback":
            self.reads.append(render)
            status = int(not self.completed)
        elif "--resume-check-only" in args:
            self.assertNotIn("--preimage-directory", args)
            result = {"resume-authority-published": dict(status=wizard.RESUME_READY),
                      "resume-authority-bootstrap": dict(status=wizard.INITIAL_RESUME_READY),
                      "resume-workloads": self.target.proof}[mode]
            stdout.write(json.dumps(result).encode() + b"\n")
        else:
            self.assertFalse(self.completed)
            self.assertTrue(Path(value("--preimage-directory")).is_relative_to(self.target.state))
            if mode == "resume-workloads":
                self.assertEqual("--repair-egress-secret-access" in args, self.stage == "workloads-egress")
                self.assertEqual("--repair-kubernetes-api-endpoints" in args, self.stage == "workloads-api")
                self.assertIn("--preserve-observability-profile", args)
                self.assertEqual(value("--buildkit-runtime-profile"), "standard")
                self.assertEqual(value("--expected-resume-inventory-sha256"), self.target.proof["inventorySHA256"])
                self.assertEqual(value("--previous-render-sha256"), self.target.config["render_sha256"])
                self.assertTrue((self.target.state / wizard.WORKLOAD_ATTEMPT / "intent.json").is_file())
            self.executed.append((mode, render, self.target.completion[1]))
            self.completed = True
            status = 1

        class Child:
            def wait(self):
                return status
        return nullcontext(Child())

    def gui(self, root, tabs, pages):
        entries = {item.grid_info()["row"]: item for item in pages["Установка"].winfo_children()
                   if isinstance(item, ttk.Entry)}
        for row, value in ((0, self.target.state), (1, self.target.state / "installation.json")):
            entries[row].delete(0, "end")
            entries[row].insert(0, str(value))
        stage = next(item for item in descendants(pages["Установка"]) if isinstance(item, ttk.Combobox))
        stage.set(desktop.RESUME_STAGES[self.stage])
        buttons = {item.cget("text"): item for item in descendants(root) if isinstance(item, ttk.Button)}

        def click(action, accept=False):
            button = buttons[desktop.ACTIONS[action]]
            self.assertTrue(button.instate(("!disabled",)), action)
            with patch("tkinter.messagebox.askokcancel", return_value=accept) as confirm:
                button.invoke()
                if action == "resume":
                    confirm.assert_called_once()
                    self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
                    self.assertIn(desktop.RESUME_STAGES[self.stage], confirm.call_args.args[1])
            deadline = time.monotonic() + 8
            while buttons[desktop.ACTIONS["preflight"]].instate(("disabled",)):
                self.assertLess(time.monotonic(), deadline)
                root.update()
                time.sleep(.01)
            return str(tabs.master.winfo_children()[-1].cget("text"))

        click("preflight")
        if self.completed:
            if self.stage in wizard.WORKLOAD_PROFILES:
                self.assertTrue(buttons[desktop.ACTIONS["resume"]].instate(("disabled",)))
            self.assertIn("Состояние проверено", click("readback"))
            return
        review = click("resume-plan")
        self.assertIn({"initial": "Публикаций ещё нет", "published": "Политика опубликована",
                       **dict.fromkeys(wizard.WORKLOAD_PROFILES, "Сверьте манифесты")}[self.stage], review)
        click("resume")
        self.assertEqual(self.executed, [])
        self.assertNotIn("продолжена и проверена", click("resume", True))
        self.assertTrue(self.completed)
        self.assertTrue(buttons[desktop.ACTIONS["resume"]].instate(("disabled",)))

    def cli(self, phase, ok=True):
        args = ["portable_wizard.py", "--state-directory", str(self.target.state), "--config",
                str(self.target.state / "installation.json"), "--phase", phase]
        output, error = io.StringIO(), io.StringIO()
        mask = os.umask(0o077)
        try:
            with patch.object(sys, "argv", args), redirect_stdout(output), redirect_stderr(error):
                result = wizard.main()
        finally:
            os.umask(mask)
        self.assertEqual(result, 0 if ok else 1, error.getvalue()[-180:])
        return json.loads(output.getvalue())["status"] if ok else error.getvalue()

    def compare(self, stage):
        self.stage = stage
        self.prepare()
        self.in_desktop(self.gui)
        self.in_desktop(self.gui)
        self.assertEqual(len(self.executed), 1)
        gui = self.executed
        self.assertEqual(self.reads[-1], gui[0][1])
        self.prepare()
        before = self.target.active_target["namespaceUID"]
        self.target.active_target["namespaceUID"] = fixtures.CLUSTER
        self.assertIn("RESUME_TARGET_MISMATCH", self.cli("resume-plan", False))
        self.assertFalse(self.reads or self.executed)
        self.target.active_target["namespaceUID"] = before
        if stage == "published":
            self.assertEqual(self.cli("resume-plan"), wizard.RESUME_READY)
            self.assertIn("RESUME_FAILED", self.cli("resume", False))
            self.assertEqual(self.cli("resume"), "READ_BACK")
        else:
            with wizard.lock_directory(self.target.state):
                config, state = self.target.config, self.target.state
                if stage == "initial":
                    proof = wizard.resume_installation(config, state, initial=True, check_only=True)
                    self.assertEqual(proof["status"], wizard.INITIAL_RESUME_READY)
                    with self.assertRaisesRegex(wizard.Rejected, "INITIAL_RESUME_FAILED"):
                        wizard.resume_installation(config, state, initial=True)
                else:
                    proof = wizard.resume_workloads(config, state, stage)
                    self.assertEqual(proof["status"], wizard.WORKLOAD_RESUME_READY)
                    with self.assertRaisesRegex(wizard.Rejected, "WORKLOAD_RESUME_FAILED"):
                        wizard.resume_workloads(config, state, stage, approval=proof)
        self.assertEqual(self.cli("readback"), "READ_BACK")
        self.assertEqual(self.executed, gui)
        self.assertEqual(self.reads[-1], gui[0][1])

    def test_published(self):
        self.compare("published")

    def test_initial(self):
        self.compare("initial")

    def test_workloads(self):
        self.compare("workloads")

    def test_api(self):
        self.compare("workloads-api")

    def test_egress(self):
        self.compare("workloads-egress")
