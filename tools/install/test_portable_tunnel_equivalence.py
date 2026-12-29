"""Одна оснастка TLS и настоящий TCP на loopback для клиента и окна мастера."""

from contextlib import contextmanager
import hashlib
import json
import os
from pathlib import Path
import re
import selectors
import shutil
import socket
import subprocess
import tempfile
import time
import unittest
from unittest.mock import patch

import portable_kubernetes_tunnel as tunnel
from test_portable_gui import NetworkTools


SERVICE = tunnel.CLI.parent / "fixtures/managed-kubernetes-port-forward-service.mjs"
AUTH = ["--run-ref", "run_synthetic", "--node-ref", "nod_synthetic"]
SCOPE = [*AUTH, "--invocation-ref", "inv_synthetic", "--stream-ref", "kst_synthetic"]
HOST = "127.0.0.1"


def line(child):
    with selectors.DefaultSelector() as selector:
        selector.register(child.stdout, selectors.EVENT_READ)
        if not selector.select(10):
            raise TimeoutError("Fixture response timed out")
    raw = child.stdout.readline(65536)
    if not raw.endswith(b"\n"):
        raise ValueError("Incomplete fixture response")
    return raw.rstrip(b"\n")


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class TunnelEquivalence(NetworkTools, unittest.TestCase):
    actions = tunnel.ACTIONS

    @contextmanager
    def server(self):
        with tempfile.TemporaryDirectory() as home:
            self.node = shutil.which("node")
            self.assertTrue(self.node, "Node.js 24.17+ required")
            env = dict(PATH=os.environ["PATH"], HOME=home, TMPDIR=home, LC_ALL="C")
            with subprocess.Popen([self.node, SERVICE], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                  stderr=subprocess.DEVNULL, bufsize=0, env=env) as self.service:
                try:
                    self.files = json.loads(line(self.service))
                    self.assertRegex(self.files["origin"], r"^https://localhost:[0-9]+$")
                    self.session = Path(self.files["session"])
                    self.assertTrue(self.session.is_relative_to(Path(home)))
                    self.token = Path(self.files["tokenFile"])
                    self.cli_state = self.session.with_name("console.json")
                    yield
                finally:
                    self.service.stdin.close()
                    try:
                        self.service.wait(timeout=5)
                    except subprocess.TimeoutExpired:
                        self.service.kill()
                        raise
                self.assertEqual(self.service.returncode, 0)

    def state(self, change="state"):
        self.service.stdin.write(change.encode() + b"\n")
        return json.loads(line(self.service))

    def args(self, command, *args):
        return [self.node, tunnel.CLI, command, "--origin", self.files["origin"], "--session-file", self.cli_state,
                "--ca-file", self.files["ca"], *args]

    def cli(self, command, *args, refused=False):
        result = subprocess.run(self.args(command, *args), timeout=12, stdin=subprocess.DEVNULL,
                                capture_output=True, env={"LC_ALL": "C"})
        self.assertEqual(result.returncode, 2 if refused else 0)
        self.assertFalse(b"synthetic-owner-token-" in result.stdout + result.stderr)
        self.assertFalse(b"private-fixture-denial" in result.stdout + result.stderr)
        if refused:
            self.assertEqual(result.stdout, b"")
        else:
            return result.stdout.rstrip(b"\n")

    def login(self, refused=False):
        result = self.cli("login", "--token-file", self.token, refused=refused)
        if not refused:
            self.assertEqual(json.loads(result), {"sessionCreated": True})
            self.private(self.cli_state)

    def private(self, path):
        self.assertEqual(path.stat().st_mode & 0o777, 0o600)
        self.assertFalse(b"synthetic-owner-token-" in path.read_bytes())

    def desktop(self, exercise):
        def drive():
            self.fill("Адрес Control Center (HTTPS)", self.files["origin"])
            self.fill("Сертификат CA при необходимости", self.files["ca"])
            self.fill("Файл входа для новой сессии", self.token)
            self.fill("Запуск", "run_synthetic")
            self.fill("Узел", "nod_synthetic")
            with patch("tkinter.filedialog.asksaveasfilename", return_value=str(self.session)):
                exercise()

        self.open_tool("Туннель Kubernetes…", "offline", self.token.parent / "absent", drive)

    def shown(self):
        status = self.status.cget("text")
        self.assertFalse(any(value in status for value in ("synthetic-owner-token-", "private-fixture-",
                                                           "__Host-kodex-", "session.json")))
        return status

    def wait(self, condition):
        deadline = time.monotonic() + 15
        while not condition():
            self.assertLess(time.monotonic(), deadline)
            self.window.update()
            time.sleep(0.01)
        return self.shown()

    def invoke(self, action, confirm=None, *, stay=False):
        button = self.button(action)
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)), action)
        with patch("tkinter.messagebox.askokcancel", return_value=bool(confirm)) as dialog:
            button.invoke()
            self.assertEqual(dialog.call_count, int(confirm is not None))
            if confirm is not None:
                self.assertEqual(dialog.call_args.kwargs["default"], "cancel")
                details = dialog.call_args.kwargs["detail"]
                self.assertFalse("synthetic-owner-token-" in details)
                if action == "forward":
                    self.assertIn("18080 → 8080", details)
                    self.assertIn("127.0.0.1:авто", details)
                if not confirm:
                    return
            self.assertTrue(self.button("list").instate(("disabled",)))
            if stay:
                self.assertTrue(self.button("stop").instate(("!disabled",)))
                return self.wait(lambda: "Порты открыты" in self.shown() or self.button("list").instate(("!disabled",)))
            return self.wait(lambda: self.button("list").instate(("!disabled",)))

    def profile(self):
        self.fill("Вызов", "inv_synthetic")
        self.fill("Поток", "kst_synthetic")
        result = self.invoke("profile")
        self.assertIn("18080 → 8080", result)
        self.assertTrue(self.button("forward").instate(("!disabled",)))
        return result

    def test_login(self):
        with self.server():
            def exercise():
                self.invoke("login", False)
                self.assertFalse(self.session.exists())
                self.assertEqual(self.state("deny")["logins"], 0)
                self.login(refused=True)
                self.assertIn("Сессия не подтверждена", self.invoke("login", True))
                self.assertFalse(self.session.exists() or self.cli_state.exists())
                self.assertEqual(self.state("allow")["logins"], 0)
                self.login()
                self.assertIn("Сессия подтверждена", self.invoke("login", True))
                self.private(self.session)
                self.assertEqual(self.state()["logins"], 2)
                before = self.session.read_bytes()
                self.invoke("login", False)
                self.assertIn("Потоков на странице", self.invoke("list"))
                self.login(refused=True)
                self.assertIn("Сессия не подтверждена", self.invoke("login", True))
                self.assertEqual(self.state()["logins"], 2)
                self.assertTrue(before == self.session.read_bytes())
                # При отказе старый файл сохраняется. Нельзя продолжать от его имени
                # без повторного явного выбора после подтверждённой смены сессии.
                self.assertEqual(self.invoke("list"), tunnel.ERROR)
                self.fill("Существующий файл сессии", self.session)
                self.assertIn("Потоков на странице", self.invoke("list"))
                denied_file = self.session.with_name("denied.json")
                self.state("deny")
                with patch("tkinter.filedialog.asksaveasfilename", return_value=str(denied_file)):
                    self.assertIn("Сессия не подтверждена", self.invoke("login", True))
                self.state("allow")
                self.assertFalse(denied_file.exists())
                self.assertEqual(self.invoke("list"), tunnel.ERROR)
                self.assertTrue(before == self.session.read_bytes())

            self.desktop(exercise)

    def test_discovery(self):
        with self.server():
            self.login()
            first = json.loads(self.cli("list", *AUTH))
            second = json.loads(self.cli("list", *AUTH, "--page-token", first["nextPageToken"]))
            profile = json.loads(self.cli("profile", *SCOPE))

            def exercise():
                self.invoke("login", True)
                for page, action in ((first, "list"), (second, "next")):
                    self.assertIn("Потоков на странице  1", self.invoke(action))
                    item, = page["items"]
                    text = " · ".join(item[key] for key in ("invocationRef", "streamRef", "state"))
                    selected = self.fill("Найденные потоки", text)
                    selected.event_generate("<<ComboboxSelected>>")
                    self.window.update()
                    self.assertEqual(self.button("next").instate(("!disabled",)), bool(page["nextPageToken"]))
                display = self.invoke("profile")
                for field in ("targetRef", "hardDeadline"):
                    self.assertIn(profile[field], display)
                self.assertIn(profile["resource"]["namespace"] + "/" + profile["resource"]["name"], display)
                self.assertIn("18080 → 8080", display)
                self.assertTrue(self.button("forward").instate(("!disabled",)))
                self.state("deny")
                self.cli("profile", *SCOPE, refused=True)
                self.assertEqual(self.invoke("profile"), tunnel.ERROR)
                self.assertTrue(self.button("forward").instate(("disabled",)))
                self.assertEqual(self.state("allow")["opens"], 0)
                self.assertEqual(self.invoke("profile"), display)
                self.fill("Поток", "kst_changed")
                self.assertTrue(self.button("forward").instate(("disabled",)))

            self.desktop(exercise)

    def transfer(self, port):
        with socket.create_connection((HOST, port), timeout=5) as client:
            client.sendall(b"hello")
            client.shutdown(socket.SHUT_WR)
            output = client.makefile("rb")
            with output:
                self.assertEqual(output.read(6), b"HELLO")
        deadline = time.monotonic() + 5
        while self.state()["cursor"] != 3:
            self.assertLess(time.monotonic(), deadline)
            time.sleep(0.02)

    def closed(self, port):
        with socket.socket() as test:
            test.settimeout(1)
            self.assertNotEqual(test.connect_ex((HOST, port)), 0)

    def forward_cli(self, *, drift=False):
        self.login()
        digest = hashlib.sha256(self.cli("profile", *SCOPE)).hexdigest()
        if drift:
            self.state("drift")
        args = self.args("forward", *SCOPE, "--map", "0:0", "--desktop-profile", digest)
        with subprocess.Popen(args, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                              bufsize=0, env={"LC_ALL": "C"}) as child:
            try:
                if drift:
                    self.assertEqual(child.wait(timeout=10), 2)
                    self.assertEqual(child.stdout.read(), b"")
                    return
                endpoint, = json.loads(line(child))["listening"]
                self.assertEqual(endpoint["host"], HOST)
                port = endpoint["localPort"]
                self.transfer(port)
                child.stdin.close()
                result = json.loads(line(child))
                self.assertTrue(result["deliveryComplete"] and result["nativeConnectionsJoined"])
                self.assertEqual(child.wait(timeout=10), 0)
                self.closed(port)
            finally:
                if child.poll() is None:
                    child.kill()

    def close_dialog(self):
        # Обычное закрытие дочернего окна не должно оставлять обращения к уничтоженным командам Tcl.
        call = self.window.tk.call
        call(self.window.protocol("WM_DELETE_WINDOW"))
        self.assertFalse(self.window.winfo_exists())
        for event in call("after", "info"):
            command, _ = call("after", "info", event)
            if str(command).endswith("progress"):
                self.assertTrue(call("info", "commands", command), "stale forwarding timer after close")

    def test_profile_changed(self):
        with self.server():
            self.forward_cli(drift=True)
            self.assertEqual(self.state()["opens"], 0)
        with self.server():
            def exercise():
                self.invoke("login", True)
                self.profile()
                self.state("drift")
                self.assertEqual(self.invoke("forward", True), tunnel.INCOMPLETE)
                self.assertEqual(self.state()["opens"], 0)
                self.assertTrue(self.button("forward").instate(("disabled",)))

            self.desktop(exercise)

    def test_loopback(self):
        with self.server():
            self.forward_cli()
            expected = self.state()
            self.assertEqual(expected, dict(logins=1, opens=1, submitted=2, cursor=3))
        with self.server():
            def exercise():
                self.invoke("login", True)
                self.profile()
                self.invoke("forward", False)
                self.assertEqual(self.state()["opens"], 0)
                opened = self.invoke("forward", True, stay=True)
                try:
                    match = re.search(r"Пара 0 → 127\.0\.0\.1:(\d+)", opened)
                    self.assertIsNotNone(match)
                    port = int(match[1])
                    self.transfer(port)
                finally:
                    if self.button("stop").instate(("!disabled",)):
                        self.assertIn("Передача завершена локально", self.invoke("stop"))
                self.closed(port)
                self.assertTrue(self.button("forward").instate(("disabled",)))
                self.assertEqual(self.state(), expected)
                self.close_dialog()

            self.desktop(exercise)
