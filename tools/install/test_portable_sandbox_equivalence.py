"""Команды смены профиля и окна мастера используют независимые модели одного начального состояния."""

from contextlib import contextmanager, redirect_stdout
import io
import json
import os
from pathlib import Path
import shutil
import socket
import sys
import time
import unittest
from unittest.mock import patch

import yaml

import portable_sandbox as panel
import test_provider_sandbox_transition as fixture
from test_portable_observations_equivalence import BASE, CONFIG, CONTEXT, ObservationSandbox


CLIENT = r'''#!/usr/bin/python3 -IS
from pathlib import Path
import sys
a = sys.argv[1:]
config = Path("/home/s/.kube/config")
if a[:4] != ["--kubeconfig", str(config), "--context", "k3d-kodex"] or a[5:] != [
    "config", "view", "--minify", "--flatten", "--raw", "-o", "json"]:
    sys.exit(1)
sys.stdout.buffer.write(config.read_bytes())
'''
UID = "10000000-0000-4000-8000-000000000001"
PROFILE = panel.transition.profile.PROFILE
TRANSITION = panel.transition


class State(fixture.FakeState):
    """Фиксируем отказ допуска до эффектов. Вызовы настоящего kubectl здесь исключены."""
    def __init__(self, resources):
        super().__init__(resources)
        self.namespaces["kube-system"] = UID
        self.deny = False
        self.denied = False

    def call(self, args, value=None):
        if self.deny and "--dry-run=server" in args:
            self.denied = True
            raise fixture.Rejected("SERVER_DRY_RUN_DENIED")
        return super().call(args, value)


@contextmanager
def isolated_services(state):
    # Используем штатную модель API, блокировки БД и ожидания Pod, общую с тестами исполнителя.
    original = TRANSITION.execute

    def invoke(live, *args, **kwargs):
        return original(live, *args, **kwargs, fence_factory=lambda: fixture.FakeFence(live),
                        ready_checker=lambda *_: True, joined_checker=lambda *_: True)

    with patch.object(TRANSITION, "State", return_value=state), patch.object(TRANSITION, "execute", invoke):
        yield


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class SandboxEquivalence(ObservationSandbox, unittest.TestCase):
    actions = panel.ACTIONS

    def test_enable(self):
        self.sandbox(__file__, "enable", CLIENT)

    def test_disable(self):
        self.sandbox(__file__, "disable", CLIENT)

    def test_reconcile(self):
        self.sandbox(__file__, "reconcile", CLIENT)

    def command(self, action, resume=False):
        args = ["provider_sandbox_transition.py", action, "--context", CONTEXT, "--kubeconfig", str(CONFIG),
                "--previous-render", str(self.previous), "--previous-render-sha256", self.previous_sha,
                "--render", str(self.candidate), "--render-sha256", self.digest,
                "--state-directory", str(self.console)]
        if self.reconcile:
            args.extend(["--reconcile-policy", "--schema-heads-file", str(self.heads), "--schema-heads-sha256",
                         self.heads_sha])
        if action == "apply":
            args.append("--maintenance-confirmed")
        if resume:
            args.append("--resume")
        result = io.StringIO()
        with patch.object(sys, "argv", args), redirect_stdout(result):
            TRANSITION.main()
        return json.loads(result.getvalue())

    def initialize(self, mode):
        self.assertEqual(socket.if_nameindex(), [(1, "lo")])
        self.assertEqual(Path.cwd(), Path("/src"))
        self.assertEqual(Path(shutil.which("kubectl")), BASE / "kubectl")
        os.umask(0o077)
        self.change = mode
        self.reconcile = mode == "reconcile"
        self.console, self.desktop = BASE / "console", BASE / "desktop"
        for folder in (self.console, self.desktop):
            folder.mkdir(mode=0o700)
        self.resources = fixture.resources()
        self.heads = BASE / "heads.json"
        if self.reconcile:
            self.resources = fixture.Tests().reconciliation()[0]
            panel.wizard.write_json(self.heads, fixture.HEADS)
            self.heads_sha = panel.wizard.checksum(self.heads.read_bytes())
        elif mode == "disable":
            self.resources = TRANSITION.profile.transform(self.resources, PROFILE)
        self.previous = BASE / "previous.yaml"
        self.previous.write_text(yaml.safe_dump_all(self.resources, sort_keys=False))
        self.previous_sha = panel.wizard.checksum(self.previous.read_bytes())
        self.candidate = self.console / "candidate.yaml"
        self.candidate.write_bytes(self.previous.read_bytes())
        option = ["--reconcile-policy"] if self.reconcile else ["--profile", PROFILE if mode == "enable" else ""]
        self.cli([sys.executable, "-B", "/src/tools/install/provider_sandbox_profile.py",
                  "--render", self.candidate, *option])
        self.digest = panel.wizard.checksum(self.candidate.read_bytes())
        self.created = fixture.key(list(yaml.safe_load_all(self.candidate.read_bytes()))[-1])

    def compare(self):
        state = State(self.resources)
        with isolated_services(state):
            state.deny = True
            with self.assertRaises(fixture.Rejected):
                self.command("plan")
            self.assertTrue(state.denied)
            self.assertFalse(state.writes)
            state.deny = False
            plan = self.command("plan")
            self.assertEqual(plan["phase"], "PROVIDER_PROFILE_PLAN")
            self.assertEqual(plan["server_dry_run"], "PASS")
            if self.change == "enable":
                state.lost = self.created
                with self.assertRaises(fixture.Rejected):
                    self.command("apply")
                self.assertEqual(state.writes, [self.created])
                self.assertIn(self.command("readback")["phase"], panel.RESUMABLE)
                result = self.command("apply", resume=True)
            else:
                result = self.command("apply")
            self.assertEqual(result["phase"], "PROVIDER_PROFILE_APPLIED")
            self.assertEqual(self.command("readback")["phase"], result["phase"])
            self.assertEqual(len(state.writes), 5 if self.reconcile else 3)
            self.assertFalse(state.fenced)
        self.live = State(self.resources)
        with isolated_services(self.live):
            self.open_tool("Изоляция поставщика…", CONTEXT, CONFIG, self.drive)
        self.assertEqual(self.live.writes, state.writes)
        self.assertEqual(self.live.values, state.values)
        self.assertFalse(self.live.fenced)
        for name in ("candidate.yaml", "plan.json", "readback.json"):
            self.assertEqual((self.console / name).read_bytes(), (self.desktop / name).read_bytes(), name)

    def drive(self):
        self.fill("Изменение", panel.MODES[self.change])
        self.fill("Каталог операции (0700)", self.desktop)

        def document(label, path, digest):
            field = self.fill(label, path)
            # У трёх документов одинаковый заголовок поля SHA. Берём следующее за выбранным файлом.
            entry = self.frame.grid_slaves(row=field.grid_info()["row"] + 1, column=1)[0]
            entry.insert(0, digest)
            self.assertEqual(entry.get(), digest)

        document("Прежний манифест", self.previous, self.previous_sha)
        if self.reconcile:
            document("Версии схем для согласования", self.heads, self.heads_sha)
        self.live.deny = True
        self.assertIn(panel.FAILED, self.invoke("plan"))
        self.assertTrue(self.live.denied)
        self.assertTrue(self.button("apply").instate(("disabled",)))
        self.live.deny = False
        review = self.invoke("plan")
        self.assertIn("Проверка плана на сервере пройдена", review)
        for item in (self.previous_sha, self.digest, UID):
            self.assertIn(item, review)
        if self.change == "disable":
            self.assertIn("потеряют защиту", review)
        if self.reconcile:
            self.assertIn("остановки контроллера", review)
        self.invoke("apply", False)
        self.assertFalse(self.live.writes)
        if self.change == "enable":
            self.live.lost = self.created
            self.assertIn(panel.FAILED, self.invoke("apply", True))
            self.assertEqual(self.live.writes, [self.created])
            self.assertTrue(self.button("resume").instate(("disabled",)))
            self.assertIn("Переход прерван", self.invoke("readback"))
            self.assertIn("Переход подтверждён", self.invoke("resume", True))
        else:
            self.assertIn("Переход подтверждён", self.invoke("apply", True))
        self.assertIn("Переход подтверждён", self.invoke("readback"))
        for action in ("apply", "resume"):
            self.assertTrue(self.button(action).instate(("disabled",)))

    def invoke(self, action, decision=None):
        button = self.button(action)
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)))
        with patch("tkinter.messagebox.askokcancel", return_value=decision) as prompt:
            button.invoke()
            if decision is None:
                prompt.assert_not_called()
            else:
                self.assertEqual(prompt.call_args.kwargs["default"], "cancel")
                self.assertIn(self.digest, prompt.call_args.args[1])
                self.assertIn("окно обслуживания", prompt.call_args.args[1])
        deadline = time.monotonic() + 15
        while self.button("plan").instate(("disabled",)):
            self.assertLess(time.monotonic(), deadline)
            self.window.update()
            time.sleep(.01)
        text = self.status.cget("text")
        self.safe(text)
        return text


if __name__ == "__main__":
    case = SandboxEquivalence()
    case.initialize(sys.argv[1])
    case.compare()
    print("PASS")
