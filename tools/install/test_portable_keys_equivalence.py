"""CLI и окно «Ключи установки» на одноразовых ключах и изолированной модели Kubernetes."""

import base64
import hashlib
import json
import os
from pathlib import Path
import shutil
import sys
import time
import unittest
from unittest.mock import patch

import portable_keys as keys
from test_portable_gui import NetworkTools
import test_portable_keys as fixture


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class KeyEquivalence(NetworkTools, unittest.TestCase):
    actions = keys.ACTIONS

    def setUp(self):
        previous = os.umask(0o077)
        self.addCleanup(os.umask, previous)
        self.fixture = fixture.KeyActions()
        self.fixture.setUp()
        self.addCleanup(self.fixture.doCleanups)
        self.root = self.fixture.root
        self.cli_dir = self.root / "console"
        self.gui_dir = self.root / "desktop"
        for folder in (self.cli_dir, self.gui_dir):
            folder.mkdir(mode=0o700)
        self.displayed = []

    def cluster(self):
        self.api = self.fixture.setup_cluster()
        # Даже при повреждении подмены kubectl поиск команды не должен
        # продолжаться в системных каталогах с настоящими клиентами.
        tools = self.root / "bin"
        for command in ("bash", "python3", "jq", "dirname", "mktemp", "cmp", "stat", "cp", "rm", "sleep"):
            (tools / command).symlink_to(shutil.which(command))
        env = patch.dict(os.environ, PATH=str(tools), HOME=str(self.root), KUBECONFIG="/dev/null")
        env.start()
        self.addCleanup(env.stop)
        self.target = ["--context", "fixture", "--kubeconfig-file", str(self.root / "source")]

    def recovery(self, mode, *extra):
        return keys.run([sys.executable, "-IB", keys.draft.__file__, mode, *self.target, *extra])

    def open(self, exercise):
        self.open_tool("Ключи установки…", "fixture", self.root / "source", exercise)

    def invoke(self, action, decision=None, expected=""):
        button = self.button(action)
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)))
        confirmations = []
        box = str(self.window) + ".__tk__messagebox"
        deadline = time.monotonic() + 100
        call = self.window.tk.call

        def confirm():
            nonlocal timer
            if call("winfo", "exists", box):
                confirmations.append((str(call(box + ".cancel", "cget", "-default")),
                                      str(call(box + ".msg", "cget", "-text"))))
                call(box + "." + (decision or "cancel"), "invoke")
            elif time.monotonic() < deadline and button.instate(("disabled",)):
                timer = self.window.after(30, confirm)

        button.invoke()
        self.assertTrue(button.instate(("disabled",)))
        self.assertIn("Проверка прав", self.status.cget("text"))
        timer = self.window.after(30, confirm)
        try:
            while button.instate(("disabled",)):
                self.assertLess(time.monotonic(), deadline)
                self.window.update()
                time.sleep(0.01)
        finally:
            self.window.after_cancel(timer)
        self.assertEqual(len(confirmations), int(decision is not None), action)
        if decision:
            default, summary = confirmations[0]
            self.assertEqual(default, "active")
            self.assertTrue(expected in summary, action)
            self.displayed.append(summary)
        message = self.status.cget("text")
        self.displayed.append(message)
        return message

    def test_check_backup_after_loss_of_projection(self):
        self.cluster()
        projection = self.api / keys.draft.KEYRING
        projection.unlink()
        self.recovery("preserve")
        before = {p.name: p.read_bytes() for p in self.api.iterdir()}

        def exercise():
            self.fill("Каталог файлов и журнала", self.gui_dir)
            self.assertIn("Резерв проверен", self.invoke("preserve", "ok", "Сверить существующий резерв"))
            self.assertIn("Проекция · отсутствует", self.invoke("state"))

        self.open(exercise)
        self.assertTrue(before == {p.name: p.read_bytes() for p in self.api.iterdir()})

    def test_owner_signing_files(self):
        def generate(folder):
            return keys.run(["go", "run", "./cmd/ssh-compose-owner-keygen",
                             "--private-file", str(folder / "owner-private.key"),
                             "--public-file", str(folder / "owner-public.json")],
                            cwd=keys.wizard.ROOT / "libs/go/sshcompose")

        def verify(folder):
            private, public = folder / "owner-private.key", folder / "owner-public.json"
            for path in (private, public):
                self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            raw = private.read_bytes()
            self.assertEqual(len(raw), 64)
            digest = hashlib.sha256(raw[32:]).hexdigest()
            self.assertTrue(json.loads(public.read_bytes()) == {digest: base64.b64encode(raw[32:]).decode()})
            return digest

        generate(self.cli_dir)
        expected = verify(self.cli_dir)

        def exercise():
            self.fill("Каталог файлов и журнала", self.cli_dir)
            self.assertTrue(expected in self.invoke("verify"))
            self.fill("Каталог файлов и журнала", self.gui_dir)
            self.gui_dir.chmod(0o755)
            with self.assertRaises(keys.wizard.Rejected):
                generate(self.gui_dir)
            self.assertEqual(self.invoke("keygen"), keys.FAILED)
            self.gui_dir.chmod(0o700)
            self.assertIn("отменено", self.invoke("keygen", "cancel", "owner-private.key"))
            self.assertFalse(list(self.gui_dir.iterdir()))
            result = self.invoke("keygen", "ok", "owner-public.json")
            digest = verify(self.gui_dir)
            self.assertTrue(digest in result)
            self.assertEqual(self.invoke("keygen"), keys.FAILED)
            with self.assertRaises(keys.wizard.Rejected):
                generate(self.gui_dir)
            self.assertEqual(digest, verify(self.gui_dir))

        def resumed():
            self.fill("Каталог файлов и журнала", self.gui_dir)
            self.assertTrue(verify(self.gui_dir) in self.invoke("verify"))

        self.open(exercise)
        self.open(resumed)
        text = "".join(self.displayed) + "".join(path.read_text() for path in self.gui_dir.glob("operation-*.json"))
        self.assertFalse(base64.b64encode((self.gui_dir / "owner-private.key").read_bytes()).decode() in text)

    def test_rotation_requires_acknowledged_source(self):
        self.cluster()
        guard = self.api / keys.draft.GUARD
        first = guard.read_bytes()
        second = self.cli_dir / "next-r2.json"
        third = self.cli_dir / "next-r3.json"
        generate = [str(self.root / "keys"), "rotate"]
        bootstrap = [str(keys.wizard.ROOT / "tools/install/bootstrap-secret-drafts.sh"), "rotate", *self.target]
        for revision, source, output in ((1, self.root / "initial.json", second), (2, second, third)):
            keys.run([*generate, "--input-file", str(source), "--output-file", str(output),
                      "--expected-revision", str(revision)])
        keys.run([*bootstrap, "--keyring-file", str(second), "--expected-revision", "1"])
        acknowledged = guard.read_bytes()

        # Ответа брокера ещё нет. Новая проекция и обе копии уже существуют.
        guard.write_bytes(first)
        before = {p.name: p.read_bytes() for p in self.api.iterdir()}

        def exercise():
            self.fill("Каталог файлов и журнала", self.gui_dir)
            self.fill("Файл для сверки или применения", third)
            state = self.invoke("state")
            self.assertIn("Совпадение не подтверждено", state)
            self.assertIn("Брокер · ревизия 1", state)
            self.assertIn("Проекция · ревизия 2", state)
            self.assertEqual(self.invoke("prepare"), keys.FAILED)
            self.assertEqual(self.invoke("rotate"), keys.FAILED)
            self.assertFalse(any(self.gui_dir.iterdir()))

        self.open(exercise)
        self.assertTrue(before == {p.name: p.read_bytes() for p in self.api.iterdir()})
        with self.assertRaises(keys.wizard.Rejected):
            keys.run([*bootstrap, "--keyring-file", str(third), "--expected-revision", "2"])
        self.assertTrue(before == {p.name: p.read_bytes() for p in self.api.iterdir()})

        # Позднее подтверждение разрешает завершить сверку без повторной записи.
        guard.write_bytes(acknowledged)
        before[guard.name] = acknowledged
        keys.run([*bootstrap, "--keyring-file", str(second), "--expected-revision", "1"])
        self.assertTrue(before == {p.name: p.read_bytes() for p in self.api.iterdir()})

    def test_preserve_export_restore_and_unacknowledged_rotation(self):
        self.cluster()
        projection = self.api / keys.draft.KEYRING
        guard = self.api / keys.draft.GUARD
        original = guard.read_bytes()
        next(self.api.glob("draft-key-backup-*")).unlink()
        initial = self.root / "console-api"
        shutil.copytree(self.api, initial)
        candidate = self.gui_dir / "draft-next-r2.json"

        def exercise():
            self.fill("Каталог файлов и журнала", self.gui_dir)
            self.assertIn("Резерв · отсутствует", self.invoke("state"))
            denied = self.api / "denied"
            denied.touch()
            with self.assertRaises(keys.wizard.Rejected):
                self.recovery("preserve")
            self.assertEqual(self.invoke("preserve"), keys.FAILED)
            denied.unlink()
            self.assertIn("отменено", self.invoke("preserve", "cancel", "Создать неизменяемый резерв"))
            self.assertFalse(list(self.api.glob("draft-key-backup-*")))
            self.assertFalse(list(self.gui_dir.glob("operation-*.json")))
            self.assertIn("Резерв проверен", self.invoke("preserve", "ok", "Создать неизменяемый резерв"))
            self.assertIn("Резерв выгружен", self.invoke("export", "ok", "draft-key-backup-r1-"))
            exported = next(self.gui_dir.glob("draft-key-backup-r1-*.json"))
            self.assertEqual(exported.stat().st_mode & 0o777, 0o400)
            projection.unlink()
            self.assertIn("совпадают", self.invoke("restore", "ok", "Создать отсутствующую проекцию"))
            self.assertTrue(guard.read_bytes() == original)
            self.assertIn("Файл готов", self.invoke("prepare", "ok", "draft-next-r2.json"))
            self.assertEqual(candidate.stat().st_mode & 0o777, 0o400)
            self.assertIn("отменено", self.invoke("rotate", "cancel", "резерв следующей ревизии"))
            self.assertTrue(guard.read_bytes() == original)
            self.assertFalse(list(self.api.glob("draft-key-backup-r2-*")))
            lost = self.api / "lost"
            lost.touch()
            self.assertEqual(self.invoke("rotate", "ok", "Новая ревизия 2"), keys.FAILED)
            lost.unlink()

        def resumed():
            self.fill("Каталог файлов и журнала", self.gui_dir)
            self.fill("Файл для сверки или применения", candidate)
            state = self.invoke("state")
            self.assertIn("Сверка пройдена", state)
            self.assertIn("Брокер · ревизия 2", state)
            before = projection.read_bytes()
            self.assertEqual(self.invoke("rotate"), keys.FAILED)
            self.assertTrue(before == projection.read_bytes())

        self.open(exercise)
        self.open(resumed)
        receipts = list(self.gui_dir.glob("operation-*.json"))
        self.assertEqual(len(receipts), 9)
        unfinished = [p for p in receipts if not p.name.endswith(".done.json") and not p.with_suffix(".done.json").exists()]
        self.assertEqual(len(unfinished), 1)
        self.assertEqual(json.loads(unfinished[0].read_text()), {"action": "rotate", "revision": 1, "status": "STARTED"})
        text = "".join(self.displayed) + "".join(path.read_text() for path in receipts)
        for key in json.loads(candidate.read_bytes())["keys"]:
            self.assertFalse(key["material"] in text)

        # Возвращаем начальное состояние в модели API. Для точного сравнения
        # объектов публикуем тот же проверенный файл через штатный bootstrap.
        gui_api = self.root / "desktop-api"
        self.api.rename(gui_api)
        initial.rename(self.api)
        self.recovery("preserve")
        exported = Path(self.recovery("export", "--output-directory", str(self.cli_dir)).decode().strip())
        self.assertTrue(exported.read_bytes() == (self.gui_dir / exported.name).read_bytes())
        projection.unlink()
        bootstrap = keys.wizard.ROOT / "tools/install/bootstrap-secret-drafts.sh"
        keys.run([str(bootstrap), "restore", *self.target, "--keyring-file", str(exported)])
        self.assertTrue(guard.read_bytes() == original)
        cli_next = self.cli_dir / candidate.name
        keys.run([str(self.root / "keys"), "rotate", "--input-file", str(exported),
                  "--output-file", str(cli_next), "--expected-revision", "1"])
        # Генерация случайна. Сверяем сохранённые ключи и поколение нового.
        first, second = (json.loads(path.read_bytes()) for path in (cli_next, candidate))
        self.assertTrue(first["keys"][:-1] == second["keys"][:-1] == json.loads(exported.read_bytes())["keys"])
        for value in (first, second):
            self.assertEqual(value["revision"], 2)
            self.assertEqual(value["keys"][-1]["generation"], 2)
            self.assertTrue(value["current"] == value["keys"][-1]["id"])
        keys.run([str(bootstrap), "rotate", *self.target, "--keyring-file", str(candidate), "--expected-revision", "1"])
        self.assertEqual({p.name for p in self.api.iterdir()}, {p.name for p in gui_api.iterdir()})
        for item in self.api.iterdir():
            self.assertTrue(json.loads(item.read_bytes()) == json.loads((gui_api / item.name).read_bytes()))
