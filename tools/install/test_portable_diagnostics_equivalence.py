"""Настоящее окно мастера и CLI на одной одноразовой модели k3d без сети."""

import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import time
import unittest
from unittest.mock import patch

import portable_desktop
import portable_diagnostics as panel
from test_portable_diagnostics import capacity, fixture


# В PATH только эти исполняемые файлы. Таблица ответов построена по штатным
# фикстурам CLI. Неизвестная команда и любой запрос вне заданной цели запрещены.
READER = r'''#!/usr/bin/python3 -IS
import json, sys
from pathlib import Path

program = Path(sys.argv[0])
base = program.parent.parent
args = sys.argv[1:]
if (base / "denied").exists():
    print("synthetic-private-diagnostic", file=sys.stderr)
    sys.exit(1)
if program.name == "kubectl":
    if args[:2] == ["--kubeconfig", str(base / "kubeconfig")]:
        args = args[2:]
    if args[0] == "--context=k3d-kodex":
        assert args[1].startswith("--cache-dir=") and args[2] == "--request-timeout=5s"
        args = args[3:]
    else:
        assert args.pop(0) == "--kubeconfig=" + str(base / "kubeconfig")
key = json.dumps([program.name, *args])
print(json.loads((base / "responses.json").read_text())[key], end='')
'''


def descendants(widget):
    for child in widget.winfo_children():
        yield child
        yield from descendants(child)


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class DesktopEquivalence(unittest.TestCase):
    def setUp(self):
        self.case = fixture.RecoveryTest()
        self.case.setUp()
        self.addCleanup(self.case.doCleanups)
        self.directory = self.case.directory
        self.config = self.directory / "kubeconfig"
        self.commands = self.directory / "bin"
        self.sandbox = shutil.which("bwrap")
        previous = os.umask(0o077)
        self.addCleanup(os.umask, previous)
        env = patch.dict(os.environ, PATH=str(self.commands), HOME=str(self.directory), KUBECONFIG="/dev/null")
        env.start()
        self.addCleanup(env.stop)

    def cli(self, args, success=True, **options):
        command = args if args[0] == self.sandbox else [sys.executable, "-IB", *args]
        result = subprocess.run(command, capture_output=True, timeout=30, **options)
        self.assertNotIn(b"synthetic-private", result.stdout + result.stderr)
        self.assertEqual(result.returncode == 0, success, result.stderr)
        return json.loads(result.stdout or result.stderr)

    def reads(self, responses):
        for command in ("kubectl", "docker", "k3d"):
            (self.commands / command).write_text(READER)
        self.case.write("responses.json", responses)

    def desktop(self, page, exercise):
        import tkinter as tk
        from tkinter import ttk

        errors = []
        mainloop = tk.Tk.mainloop

        def drive(root):
            try:
                tabs = next(w for w in descendants(root) if isinstance(w, ttk.Notebook))
                pages = {tabs.tab(w, "text"): w for w in tabs.winfo_children()}
                entries = {w.grid_info()["row"]: w for w in pages["Установка"].winfo_children()
                           if isinstance(w, ttk.Entry)}
                for row, value in ((3, "k3d-kodex"), (4, str(self.config))):
                    entries[row].delete(0, "end")
                    entries[row].insert(0, value)
                tabs.select(pages["Вход и сеть"])
                root.update()
                button = next(w for w in descendants(pages["Вход и сеть"])
                              if isinstance(w, ttk.Button) and w.cget("text") == "Диагностика k3d…")
                self.assertTrue(button.winfo_viewable())
                button.invoke()
                root.update()
                self.window = root.grab_current()
                self.assertTrue(self.window.winfo_viewable())
                self.frame = self.window.winfo_children()[0]
                self.status = self.frame.grid_slaves(row=0)[0]
                self.details = next(w for w in descendants(self.frame) if isinstance(w, tk.Text))
                self.fill("Проверка", panel.PAGES[page])
                root.update()
                exercise()
            except Exception as error:
                errors.append(error)
            finally:
                root.destroy()

        def run(root):
            root.after(10, drive, root)
            mainloop(root)

        with patch.object(tk.Tk, "mainloop", run):
            portable_desktop.main()
        if errors:
            raise errors[0]

    def fill(self, name, value):
        from tkinter import ttk

        label = next(w for w in self.frame.winfo_children() if isinstance(w, ttk.Label) and w.cget("text") == name)
        row = label.grid_info()["row"]
        field = self.frame.grid_slaves(row=row, column=1)[0]
        self.assertTrue(field.winfo_viewable() and field.instate(("!disabled",)))
        if isinstance(field, ttk.Combobox):
            field.current(field.cget("values").index(value))
        elif field.instate(("readonly",)):
            dialog = "askdirectory" if Path(value).is_dir() else "askopenfilename"
            with patch("tkinter.filedialog." + dialog, return_value=str(value)):
                self.frame.grid_slaves(row=row, column=2)[0].invoke()
        else:
            field.delete(0, "end")
            field.insert(0, str(value))
        self.assertEqual(field.get(), str(value))

    def button(self, name):
        from tkinter import ttk
        return next(w for w in descendants(self.frame) if isinstance(w, ttk.Button)
                    and w.cget("text") == panel.ACTIONS[name])

    def invoke(self, name, decision=None, digest=None):
        button = self.button(name)
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)))
        confirmation = []

        def confirm():
            call = self.window.tk.call
            box = str(self.window) + ".__tk__messagebox"
            confirmation.append((str(call(box + ".cancel", "cget", "-default")),
                                 str(call(box + ".msg", "cget", "-text"))))
            call(box + "." + decision, "invoke")

        if decision:
            self.window.after(80, confirm)
        button.invoke()
        if decision:
            self.assertEqual(len(confirmation), 1)
            self.assertEqual(confirmation[0][0], "active")
            self.assertIn(digest, confirmation[0][1])
            if decision == "cancel":
                return
        self.assertIn("Обработка запроса", self.status.cget("text"))
        self.assertFalse(self.details.get("1.0", "end").strip())
        finish = time.monotonic() + 30
        while "Обработка запроса" in self.status.cget("text"):
            self.assertTrue(button.instate(("disabled",)))
            self.assertLess(time.monotonic(), finish)
            self.window.update()
            time.sleep(0.01)
        text = self.status.cget("text") + "\n" + self.details.get("1.0", "end")
        self.assertNotIn("synthetic", text)
        return text

    def test_capacity(self):
        def exercise():
            for profile in ("recovery", "bounded-qa"):
                case = capacity.CapacityTests()
                case.setUp()
                if profile == "bounded-qa":
                    case.bounded_qa()
                case.inspect()
                self.reads({json.dumps(command): case.response(command, timeout=5, check=False).stdout.decode()
                            for command in list(case.calls)})
                cmd = [capacity.C.__file__, "--kubeconfig", str(self.config), *case.argv()]
                for name, value in zip(("kube-system", "kodex-system", *capacity.C.NODES), capacity.UIDS):
                    self.fill("UID " + name, value)
                self.fill("Пиковый рост, байты", case.args.budget_bytes)
                self.fill("Резерв, байты", case.args.reserve_bytes)
                result = self.cli(cmd)
                shown = self.invoke(profile)
                self.assertIn("Место не резервируется", shown)
                self.assertFalse(result["reservationCreated"])
                for node in result["nodes"]:
                    for kind in ("nodefs", "imagefs"):
                        data = node[kind]
                        floor = data["admissionFloorBytes" if profile == "bounded-qa" else "recoveryFloorBytes"]
                        margin = data["remainingAfterBudgetBytes"] - floor - data["reserveBytes"]
                        self.assertIn(f"{node['name']} · {kind}\n{data['availableBytes']} · {floor} · {margin}", shown)
                self.config.chmod(0o644)
                self.assertIn(panel.FAILURES["KUBECONFIG_FILE_UNAVAILABLE"], self.invoke(profile))
                self.assertFalse(self.details.get("1.0", "end").strip(), "stale result after credential rejection")
                self.config.chmod(0o600)
                deny = self.directory / "denied"
                deny.touch()
                code = self.cli(cmd, success=False)["code"]
                self.assertEqual(code, "KUBERNETES_READ_FAILED")
                self.assertIn(panel.FAILURES[code], self.invoke(profile))
                deny.unlink()

        self.desktop(0, exercise)

    def test_absence_proof(self):
        # Консольная команда требует фиксированный домашний каталог. В отдельном
        # пространстве имён он создан заново, без сети и доступа к данным хоста.
        self.assertIsNotNone(self.sandbox, "Bubblewrap required for the CLI fixture")
        case = panel._module("test_deploy_local_cutover").EvictedProofTest()
        case.setUp()
        case.proof()
        self.reads({json.dumps(command): case.command(command) for command in list(case.calls)})
        self.case.write("targets.json", case.targets)
        targets = self.directory / "targets.json"
        script = "/src/tools/dev/prove-k3d-evicted-pods.py"
        command = [self.sandbox, "--unshare-all", "--die-with-parent", "--ro-bind", "/usr", "/usr",
                   "--symlink", "usr/bin", "/bin", "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib64", "/lib64",
                   "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--bind", str(self.directory), "/fixture",
                   "--ro-bind", panel.absence.__file__, script, "--ro-bind", str(self.config), "/home/s/.kube/config",
                   "--chdir", "/fixture", "--clearenv", "--setenv", "HOME", "/home/s", "--setenv", "PATH", "/fixture/bin",
                   "--setenv", "KUBECONFIG", "/home/s/.kube/config", "/usr/bin/python3", "-IB", script,
                   "--context", case.context, "--deployment", case.workload, "--deployment-uid", case.uid,
                   "--selector", case.selector, "--cache-directory", "/fixture/cli-cache"]

        def exercise():
            self.fill("Личный каталог (0700)", self.directory)
            self.fill("Deployment", case.workload)
            self.fill("UID Deployment", case.uid)
            self.fill("Селектор меток", case.selector)
            self.fill("Список Pod (JSON)", targets)
            result = self.cli(command, input=targets.read_bytes())
            self.assertEqual(result["code"], "EVICTED_POD_PROCESSES_ABSENT")
            message = self.invoke("prove")
            self.assertIn(f"Узлов · {result['nodes']}, снимков на узел · {result['snapshots']}, Pod · {result['pods']}", message)
            self.assertIn(case.pod_uid, message)
            (self.directory / "denied").touch()
            self.assertEqual(self.cli(command, False, input=targets.read_bytes())["status"], "FAIL")
            self.assertIn(panel.FAILURES["RECOVERY_RUNTIME_ABSENCE_NOT_PROVEN"], self.invoke("prove"))

        self.desktop(1, exercise)

    def test_restart_after_failed_and_unacknowledged_delete(self):
        case = self.case
        # Одинаковые сбои в обоих проходах. Первый запрос отклонён до
        # записи, второй выполнен до потери ответа. Только status снимает запрет.
        initial = case.read()
        case.passed("plan")
        case.edit(lambda state: state.update(failBefore=True))
        self.assertEqual(json.loads(case.run_cli("apply").stderr)["code"], "RECOVERY_DELETE_OUTCOME_UNKNOWN")
        self.assertEqual(case.read()["effects"], [])
        self.assertEqual(case.passed("status")["absent"], 0)
        case.edit(lambda state: state.update(failBefore=False, lostACK=True))
        self.assertEqual(json.loads(case.run_cli("apply").stderr)["code"], "RECOVERY_DELETE_OUTCOME_UNKNOWN")
        self.assertEqual(len(case.read()["effects"]), 1)
        self.assertEqual(case.passed("status")["absent"], 1)
        case.edit(lambda state: state.update(lostACK=False))
        self.assertEqual(case.passed("apply")["status"], "COMPLETE")
        self.assertEqual(case.passed("status")["absent"], 2)
        cli_state = case.read()
        case.write("state.json", initial)

        def prepare():
            self.fill("Личный каталог (0700)", self.directory)
            self.assertTrue(self.button("apply").instate(("disabled",)))

        def first():
            prepare()
            self.fill("Цель установки (target.json)", self.directory / "target.json")
            self.fill("Ожидается Pod (1–32)", "2")
            display = self.invoke("plan")
            plan = case.read("recovery-plan.json")
            digest = panel.recovery.fingerprint(plan)
            self.assertIn(digest, display)
            for item in plan["preimage"]["pods"]:
                self.assertIn(item["metadata"]["uid"], display)
            expected = case.read("plan.json")
            for value in (expected, plan):
                value.pop("evidencePath")
                value["absence"].pop("at")
            self.assertEqual(expected, plan)
            before = case.read()
            self.invoke("apply", "cancel", digest)
            self.assertIn(digest, self.details.get("1.0", "end"))
            self.assertEqual(case.read(), before)
            self.assertFalse((self.directory / "recovery.jsonl").exists())
            case.edit(lambda state: state.update(failBefore=True))
            self.assertIn(panel.UNKNOWN, self.invoke("apply", "ok", digest))
            self.assertTrue(self.button("apply").instate(("disabled",)))
            self.assertEqual(case.read()["effects"], [])
            self.assertIn("0 из 2", self.invoke("status"))
            case.edit(lambda state: state.update(failBefore=False, lostACK=True))
            self.assertIn(panel.UNKNOWN, self.invoke("apply", "ok", digest))
            self.assertTrue(self.button("apply").instate(("disabled",)))
            self.assertEqual(case.read()["effects"], cli_state["effects"][:1])

        def resumed():
            prepare()
            digest = panel.recovery.fingerprint(case.read("recovery-plan.json"))
            display = self.invoke("status")
            self.assertIn("1 из 2", display)
            self.assertIn(digest, display)
            case.edit(lambda state: state.update(lostACK=False))
            self.assertIn("Завершено", self.invoke("apply", "ok", digest))
            self.assertIn("2 из 2", self.invoke("status"))
            self.assertTrue(self.button("apply").instate(("disabled",)))

        self.desktop(2, first)
        self.desktop(2, resumed)
        self.assertEqual(case.read()["effects"], cli_state["effects"])
        self.assertEqual(case.read()["pods"], cli_state["pods"])

        def journal(path):
            rows = [json.loads(line) for line in (self.directory / path).read_text().splitlines()]
            self.assertEqual(sum(row["type"] == "UNKNOWN" for row in rows), 2)
            return [(row["type"], row.get("uid"), row.get("state")) for row in rows]

        self.assertEqual(journal("events.jsonl"), journal("recovery.jsonl"))
