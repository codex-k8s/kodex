"""Сверка файлов профиля и канала обслуживания через обычный редактор мастера и консольный рендер."""

import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import patch

import portable_deployment_profile as editor
import test_deployment_profile as fixture
from test_portable_gui import NetworkTools


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class SettingsEquivalence(NetworkTools, unittest.TestCase):
    actions = editor.ACTIONS | {"open": "Открыть профиль…"}

    @classmethod
    def setUpClass(cls):
        home = tempfile.TemporaryDirectory()
        cls.addClassCleanup(home.cleanup)
        cls.root = Path(home.name)
        with patch.dict(os.environ, HOME=home.name, KUBECONFIG="/dev/null", KUBERC="off", KUBECTL_KUBERC="false"):
            fixture.ProfileTest.setUpClass()
        cls.source = cls.root / "source.yaml"
        cls.source.write_text(fixture.ProfileTest.installed_source(fixture.ProfileTest.renders["web-only"]))

    def setUp(self):
        directory = tempfile.TemporaryDirectory(dir=self.root)
        self.addCleanup(directory.cleanup)
        self.folder = Path(directory.name)
        self.lock = self.folder / "lock.json"
        self.lock.write_text(json.dumps({"profile": "web-only", "source_sha": "a" * 40, "schema_heads": {
            "control-plane": 5, "email-bridge": 2, "internal-rpc-authority": 8}}))
        self.config = self.folder / "source.json"
        self.rendered = self.folder / "console.yaml"
        self.host = "app.example.invalid"
        # Рендер канала читает локальный kustomize из поставки.
        (self.folder / "kubectl").symlink_to(shutil.which("kubectl"))
        self.enterContext(patch.dict(os.environ, HOME=str(self.folder), PATH=str(self.folder),
                                     KUBECONFIG="/dev/null", KUBERC="off", KUBECTL_KUBERC="false"))

    def cli(self, operation, *, rejected=False):
        args = [sys.executable, "-B", editor.profile.__file__, operation, "--profile", self.config]
        if operation == "render":
            args.extend(["--input", self.source, "--release-lock", self.lock, "--public-host", self.host,
                         "--output", self.rendered])
        result = subprocess.run(args, timeout=60, capture_output=True, umask=0o077)
        self.assertEqual(result.returncode, 1 if rejected else 0)
        if rejected:
            self.assertEqual(result.stderr, b"Deployment profile rejected\n")

    def invoke(self, action, confirm=None):
        button = self.button(action)
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)), action)
        with patch("tkinter.filedialog.askdirectory", return_value=str(self.folder)), \
                patch("tkinter.messagebox.askokcancel", return_value=bool(confirm)) as dialog:
            button.invoke()
            self.assertEqual(dialog.call_count, int(confirm is not None))
            if confirm is not None:
                self.assertEqual(dialog.call_args.kwargs["default"], "cancel")
                self.assertIn(self.host, dialog.call_args.args[1])
                self.assertIn(self.digest, dialog.call_args.args[1])
                if not confirm:
                    return
            deadline = time.monotonic() + 60
            while self.button("render").instate(("disabled",)):
                self.assertLess(time.monotonic(), deadline)
                self.assertEqual(self.status.cget("text"), "Проверяем входные данные…")
                self.window.update()
                time.sleep(0.01)
            return self.status.cget("text")

    def load(self):
        with patch("tkinter.filedialog.askopenfilename", return_value=str(self.config)):
            self.button("open").invoke()
        self.window.update()

    def compare(self, settings, *, check_drift=False):
        self.config.write_text(json.dumps(settings))
        self.cli("validate")
        self.cli("render")
        expected = self.rendered.read_bytes()
        self.digest = hashlib.sha256(expected).hexdigest()

        def exercise():
            self.status = self.frame.grid_slaves(row=8)[0]
            details = self.frame.grid_slaves(row=7)[0]
            self.fill("Ресурсы YAML", self.source)
            self.fill("Ведомость выпуска JSON", self.lock)
            self.fill("Имя хоста без https://", self.host)
            self.load()
            self.assertEqual(self.invoke("validate"), "Профиль допустим.")
            self.assertIn(editor.profile.fingerprint(settings), details.get("1.0", "end"))
            self.assertTrue(self.button("save").instate(("disabled",)))
            self.assertIn("Сверьте список", self.invoke("render"))
            preview = details.get("1.0", "end")
            self.assertIn(self.digest, preview)
            self.assertEqual("control-maintenance" in preview, settings.get("maintenance_channel", False))
            self.invoke("save", False)
            self.assertFalse(list(self.folder.glob("kodex-profile-*")))
            if not check_drift:
                self.config.write_text(json.dumps(settings | {"maintenance_channel": "true"}))
                self.load()
                self.assertIn("Не удалось открыть профиль", self.status.cget("text"))
                self.assertTrue(self.button("save").instate(("disabled",)))
                self.assertEqual(details.get("1.0", "end-1c"), "")
                self.config.write_text(json.dumps(settings))
                self.load()
                self.assertIn("Сверьте список", self.invoke("render"))
            else:
                original = self.lock.read_bytes()
                self.lock.write_bytes(original + b" ")
                self.assertIn("Входные файлы изменились", self.invoke("save", True))
                self.assertTrue(self.button("save").instate(("disabled",)))
                self.assertFalse(list(self.folder.glob("kodex-profile-*")))
                self.lock.write_bytes(original)
                self.assertIn("Сверьте список", self.invoke("render"))
            self.assertIn("Сохранение проверено", self.invoke("save", True))
            saved, = self.folder.glob("kodex-profile-*")
            self.assertIn(saved.name, details.get("1.0", "end"))
            self.assertEqual(saved.stat().st_mode & 0o777, 0o700)
            for name in ("profile.json", "render.yaml"):
                self.assertEqual((saved / name).stat().st_mode & 0o777, 0o600)
            self.assertTrue((saved / "render.yaml").read_bytes() == expected, "profile render mismatch")
            self.assertEqual(json.loads((saved / "profile.json").read_bytes()), settings)
            self.assertTrue(self.button("save").instate(("disabled",)))

        self.open_tool("Профиль развёртывания…", "offline", self.folder / "absent", exercise)

    def test_external(self):
        self.compare(fixture.EXTERNAL)

    def test_channel(self):
        self.compare(fixture.BUNDLED | {"maintenance_channel": True}, check_drift=True)

    def test_reject_profile(self):
        self.config.write_text(json.dumps(fixture.BUNDLED | {"maintenance_channel": "true"}))
        self.cli("validate", rejected=True)
        self.cli("render", rejected=True)

        def exercise():
            self.load()
            self.assertIn("Не удалось открыть профиль", self.frame.grid_slaves(row=8)[0].cget("text"))
            self.assertTrue(self.button("save").instate(("disabled",)))
            self.assertFalse(self.rendered.exists())
            self.assertFalse(list(self.folder.glob("kodex-profile-*")))

        self.open_tool("Профиль развёртывания…", "offline", self.folder / "absent", exercise)

    def test_retired_release(self):
        self.config.write_text(json.dumps(fixture.BUNDLED))
        original = self.lock.read_bytes()
        retired = json.dumps(json.loads(original) | {"profile": "web-with-mattermost"}).encode()
        self.lock.write_bytes(retired)
        with self.subTest(surface="CLI"):
            self.cli("render", rejected=True)
            self.assertFalse(self.rendered.exists())

        def exercise():
            self.status = self.frame.grid_slaves(row=8)[0]
            self.fill("Ресурсы YAML", self.source)
            self.fill("Ведомость выпуска JSON", self.lock)
            self.fill("Имя хоста без https://", self.host)
            self.load()
            self.assertIn("web-only", self.invoke("render"))
            self.assertTrue(self.button("save").instate(("disabled",)))
            self.lock.write_bytes(original)
            self.assertIn("Сверьте список", self.invoke("render"))
            self.digest = self.frame.grid_slaves(row=7)[0].get("1.0", "end-1c").split("SHA-256 · ")[-1]
            self.assertRegex(self.digest, r"^[0-9a-f]{64}$")
            self.lock.write_bytes(retired)
            self.assertIn("web-only", self.invoke("save", True))
            self.assertTrue(self.button("save").instate(("disabled",)))
            self.assertFalse(list(self.folder.glob("kodex-profile-*")))

        self.open_tool("Профиль развёртывания…", "offline", self.folder / "absent", exercise)
