"""Продолжение прерванной установки с раздельными квитанциями мастера и CLI."""

from contextlib import nullcontext, redirect_stdout, redirect_stderr
import io
import json
import os
from pathlib import Path
import shutil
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
from test_portable_observations_equivalence import ObservationSandbox, BASE
import test_portable_continuation_fixture as simulated


class InstallationWindow:
    def controls(self, root, tabs, pages, timeout=8):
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
            deadline = time.monotonic() + timeout
            while buttons[desktop.ACTIONS["preflight"]].instate(("disabled",)):
                self.assertLess(time.monotonic(), deadline)
                root.update()
                time.sleep(.01)
            return str(tabs.master.winfo_children()[-1].cget("text"))

        return buttons, click


class Continuation(InstallationWindow, NetworkTools, unittest.TestCase):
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
        buttons, click = self.controls(root, tabs, pages)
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


class NativeContinuation(InstallationWindow, ObservationSandbox, unittest.TestCase):
    def isolated(self, stage):
        self.sandbox(__file__, stage, "#!/bin/sh\nexec /usr/bin/python3 -IS /src/tools/install/"
                     'test_portable_continuation_fixture.py "$@"\n',
                     mounts=["--ro-bind", wizard.ROOT / "install.sh", "/src/install.sh", "--ro-bind",
                             shutil.which("yq"), BASE / "yq", "--ro-bind", shutil.which("awk"), BASE / "awk"], timeout=220,
                     extra_files=("install/portable-release.sh", "install/deploy-platform.sh",
                                  "install/dns-address-normalization.sh"))

    def test_resume_published(self):
        self.isolated("published")

    def test_resume_initial(self):
        self.isolated("initial")

    def test_resume_workloads(self):
        self.isolated("workloads")

    def prepare(self):
        self.target = fixtures.WizardTest()
        self.target.setUp()
        simulated.interrupted(self.target, self.stage)

    def cli_path(self):
        target = self.target
        mode = {"initial": "resume-authority-bootstrap", "published": "resume-authority-published",
                "workloads": "resume-workloads"}[self.stage]
        config, state = target.config, target.state
        common = ["--render", config["render"], "--render-sha256", config["render_sha256"],
                  "--context", "fixture", "--kubeconfig", config["kubeconfig"],
                  "--expected-cluster-uid", fixtures.CLUSTER, "--expected-installation-namespace", fixtures.NAMESPACE,
                  "--bootstrap-completion-receipt", str(target.completion[0]),
                  "--bootstrap-completion-sha256", target.completion[1]]
        command = [str(wizard.ROOT / "install.sh"), "--portable-release", "--mode"]
        resume = [*command, mode, *common]
        if self.stage == "workloads":
            resume += ["--previous-render", str(state / "preimage/candidate-render.yaml"),
                       "--previous-render-sha256", config["render_sha256"], "--preserve-observability-profile",
                       "--buildkit-runtime-profile", "standard"]
        check = [*resume, "--resume-check-only"]
        model = simulated.state()
        simulated.persist(model | {"runs": 1})
        self.assertIn("Authority registry profile rejected", self.cli(check, ok=False))
        self.assertEqual(simulated.state(), model | {"runs": 1})
        simulated.persist(model)
        proof = json.loads(self.cli(check).splitlines()[-1])
        self.assertEqual(simulated.state(), model)
        self.assertEqual(proof["migrations"], "VERIFIED_NOT_REPEATED")
        if self.stage == "workloads":
            self.inventory = proof["inventorySHA256"]
            resume.extend(["--expected-resume-inventory-sha256", self.inventory])
            changed = simulated.replacement()
            simulated.persist(changed)
            self.assertIn("workload resume inventory mismatch", self.cli(
                [*resume, "--preimage-directory", str(state / "changed")], ok=False))
            self.assertEqual(changed, simulated.state())
            simulated.persist(model)
        output = self.cli([*resume, "--preimage-directory", str(state / "resumed")], timeout=90)
        self.assertIn("Kodex platform deployment completed: " + mode, output)
        self.assertIn("Kodex platform deployment completed: readback", output)
        self.assertIn("BOOTSTRAP_COMPLETION_VERIFIED", output)
        self.check_evidence(state / "resumed")
        result = simulated.state()
        self.assertIn("Kodex platform deployment completed: readback", self.cli([*command, "readback", *common]))
        self.assertEqual(result, simulated.state())

    def check_evidence(self, directory):
        self.assertEqual((directory / "candidate-render.yaml").read_bytes(),
                         Path(self.target.config["render"]).read_bytes())
        self.assertEqual((directory / "bootstrap-completion-input.json").read_bytes(),
                         self.target.completion[0].read_bytes())
        if self.stage == "workloads":
            reviewed = directory / "reviewed-resource-inventory.json"
            self.assertEqual(wizard.checksum(reviewed.read_bytes()), self.inventory)
        self.assertEqual((directory / "resource-inventory.json").stat().st_mode & 0o777, 0o600)

    def workloads(self, root, tabs, pages):
        import portable_upgrade_delivery as panel
        buttons, _ = self.controls(root, tabs, pages)
        entries = {item.grid_info()["row"]: item for item in pages["Установка"].winfo_children()
                   if isinstance(item, ttk.Entry)}
        for row, key in ((3, "context"), (4, "kubeconfig")):
            entries[row].delete(0, "end")
            entries[row].insert(0, self.target.config[key])
        panel_class = panel.UpgradeDeliveryPanel
        opened = []
        with patch.object(panel, "UpgradeDeliveryPanel", side_effect=lambda *a: opened.append(panel_class(*a))):
            buttons["Продолжение установки и обновление…"].invoke()
        ui, = opened
        root.update()
        self.assertTrue(ui.window.winfo_viewable())
        ui.values["step"].set(panel.STEPS["inspect" if self.done else "resume"])
        ui.values["directory"].set(str(self.target.state))

        def click(action, accept=False):
            button = ui.action_buttons[action]
            self.assertTrue(button.instate(("!disabled",)))
            with patch("tkinter.messagebox.askokcancel", return_value=accept) as confirm:
                button.invoke()
                if action == "apply":
                    confirm.assert_called_once()
                    self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
            deadline = time.monotonic() + 80
            while ui.pending:
                self.assertLess(time.monotonic(), deadline)
                root.update()
                time.sleep(.01)
            return ui.status.get()

        if self.done:
            self.assertIn(self.target.config["render_sha256"], click("receipt"))
            self.assertIn("Сверить результат запуска служб", click("review"))
            self.assertIn("Запуск служб подтверждён", click("apply", True))
            return
        model = simulated.state()
        simulated.persist(model | {"runs": 1})
        click("review")
        self.assertTrue(ui.action_buttons["apply"].instate(("disabled",)))
        self.assertEqual(simulated.state(), model | {"runs": 1})
        simulated.persist(model)
        review = click("review")
        self.assertIn("Служб найдено · 2", review)
        self.assertIn(self.inventory, review)
        click("apply")
        self.assertEqual(simulated.state(), model)
        self.assertFalse(wizard.workload_started(self.target.state))
        changed = simulated.replacement()
        simulated.persist(changed)
        self.assertNotIn("Запуск рабочих служб подтверждён", click("apply", True))
        self.assertFalse(wizard.workload_started(self.target.state))
        self.assertEqual(changed, simulated.state())
        simulated.persist(model)
        self.assertIn(self.inventory, click("review"))
        self.assertIn("Запуск рабочих служб подтверждён", click("apply", True))
        intent = wizard.read_json(self.target.state / wizard.WORKLOAD_ATTEMPT / "intent.json")
        self.assertEqual(intent["inventorySHA256"], self.inventory)

    def gui(self, root, tabs, pages):
        _, click = self.controls(root, tabs, pages, timeout=80)
        click("preflight")
        if self.done:
            self.assertIn("Состояние проверено", click("readback"))
            return
        model = simulated.state()
        simulated.persist(model | {"runs": 1})
        self.assertNotIn(self.message, click("resume-plan"))
        self.assertEqual(simulated.state(), model | {"runs": 1})
        simulated.persist(model)
        click("preflight")
        self.assertIn(self.message, click("resume-plan"))
        click("resume")
        self.assertEqual(simulated.state(), model)
        self.assertIn("Установка продолжена и проверена", click("resume", True))
        self.assertIn("Состояние проверено", click("resume", True))

    def run_isolated(self, stage):
        self.stage = stage
        self.message = "Публикаций ещё нет" if stage == "initial" else "Политика опубликована"
        self.prepare()
        self.cli_path()
        cli = simulated.state()
        self.assertEqual(cli["history"], 1)
        expected = ["create/" + name for name in simulated.SERVICES]
        if stage == "workloads":
            expected.remove("create/control-plane")
        else:
            expected.append("create/" + simulated.JOB)
        if stage == "initial":
            expected = ["patch/" + simulated.REGISTRY, "patch/" + simulated.PUBLISHER, *expected]
        self.assertEqual(cli["events"], expected)
        self.target.doCleanups()
        self.prepare()
        self.done = False
        self.in_desktop(self.workloads if stage == "workloads" else self.gui)
        self.assertEqual(simulated.state(), cli)
        preimage, = self.target.state.glob("*/preimage")
        self.check_evidence(preimage)
        self.done = True
        self.in_desktop(self.workloads if stage == "workloads" else self.gui)
        self.assertEqual(simulated.state(), cli)
        self.target.doCleanups()


if __name__ == "__main__":
    simulated.setup()
    NativeContinuation().run_isolated(sys.argv[1])
    print("PASS")
