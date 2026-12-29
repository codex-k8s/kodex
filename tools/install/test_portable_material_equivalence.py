"""Реальные локальные файлы и TLS на loopback с раздельными одноразовыми допусками."""

import json
import os
from pathlib import Path
import shutil
import tempfile
import time
import unittest
from unittest.mock import patch

import portable_kubernetes as panel
from test_portable_gui import NetworkTools


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class MaterialEquivalence(NetworkTools, unittest.TestCase):
    actions = panel.ACTIONS

    def setUp(self):
        home = tempfile.TemporaryDirectory()
        self.addCleanup(home.cleanup)
        self.root = Path(home.name)
        env = patch.dict(os.environ, HOME=home.name, KUBECONFIG="/dev/null")
        env.start()
        self.addCleanup(env.stop)
        self.sample = panel._module("test_managed_kubernetes_identity_export").IdentityExport()
        self.sample.setUp()
        self.addCleanup(self.sample.doCleanups)
        self.private = self.sample.config["users"][1]["user"]["token"]

    def show(self, exercise):
        self.open_tool("Файлы Kubernetes…", "offline", self.root / "absent", exercise)

    def invoke(self, action, confirm=None):
        button = self.button(action)
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)))
        # Заменяется только ввод решения оператора, включая контроль безопасного умолчания.
        with patch("tkinter.messagebox.askokcancel", return_value=bool(confirm)) as dialog:
            button.invoke()
            if action != "export" or confirm:
                self.assertTrue(self.button("inspect").instate(("disabled",)))
                self.assertIn(self.status.cget("text"), ("Сверяем допуск без обращения к сети…", "Проверяем локальный файл…"))
            deadline = time.monotonic() + 10
            while self.button("inspect").instate(("disabled",)):
                self.assertLess(time.monotonic(), deadline)
                self.window.update()
                time.sleep(0.01)
            self.assertEqual(dialog.call_count, int(confirm is not None))
            if confirm is not None:
                self.assertEqual(dialog.call_args.kwargs["default"], "cancel")
                details = dialog.call_args.kwargs["detail"]
                self.assertFalse(self.private in details)
                if action != "export":
                    self.assertIn("Сервер TLS localhost", details)
                    self.assertIn("target_fixture01", details)
        status = self.status.cget("text")
        self.assertFalse(self.private in status)
        return status

    def metadata(self, expected):
        from tkinter import ttk
        for label, key in (("SHA-256", "contentSHA256"), ("Размер в байтах", "contentBytes")):
            row = next(w.grid_info()["row"] for w in self.frame.winfo_children()
                       if isinstance(w, ttk.Label) and w.cget("text") == label)
            self.assertEqual(self.frame.grid_slaves(row=row, column=1)[0].get(), str(expected[key]))

    def test_export(self):
        sample = self.sample
        sample.binary = shutil.which("kubectl")
        self.assertIsNotNone(sample.binary, "kubectl required for local export")
        self.assertEqual(sample.invoke("--target-context", "operator-context").returncode, 0)
        output = self.root / "gui"
        check = panel._module("test_managed_kubernetes_identity").SetupCLI()
        check.material = sample.output
        expected = json.loads(check.invoke("inspect", "--kubeconfig", sample.output).stdout)

        def exercise():
            self.fill("Исходный kubeconfig", sample.source)
            self.fill("Локальный контекст", "chosen")
            self.fill("Контекст из Control Center", "operator-context")
            with patch("tkinter.filedialog.asksaveasfilename", return_value=str(output)):
                self.invoke("export", False)
                self.assertFalse(output.exists())
                self.assertIn("Укажите эти метаданные", self.invoke("export", True))
                self.metadata(expected)
                self.assertTrue(output.read_bytes() == sample.output.read_bytes())
                self.assertEqual(output.stat().st_mode & 0o777, 0o600)
                self.assertIn("Проверьте права", self.invoke("export", True))
                self.assertTrue(output.read_bytes() == sample.output.read_bytes())
                self.assertTrue(self.button("upload").instate(("disabled",)))

        self.show(exercise)

    def transfer(self, identity, status=200, **options):
        if identity:
            case = panel._module("test_managed_kubernetes_identity").SetupCLI()
            operation = panel.IDENTITY
        else:
            fixture = panel._module("test_managed_kubernetes_resource_material")
            case = fixture.MaterialCLI()
            self.private = fixture.SENSITIVE
            operation = "kubernetes.create"
        case.setUpClass()
        self.addCleanup(case.tearDownClass)
        case.setUp()
        self.addCleanup(case.doCleanups)
        if identity:
            self.sample.binary = shutil.which("kubectl")
            self.assertIsNotNone(self.sample.binary)
            self.assertEqual(self.sample.invoke("--target-context", "operator-context", output=self.sample.output).returncode, 0)
            case.material.write_bytes(self.sample.output.read_bytes())
        inspect = ("--kubeconfig",) if identity else ("--operation", operation, "--secret-file")
        case.material.chmod(0o644)
        self.assertEqual(case.invoke("inspect", *inspect, case.material).returncode, 2)
        case.material.chmod(0o600)
        expected = json.loads(case.invoke("inspect", *inspect, case.material).stdout)

        def run():
            return case.run_tls(status) if identity else case.tls_case(status=status, **options)

        result = run()
        unknown = status != 200 or options.get("drop_ack")
        self.assertEqual(result.returncode, 3 if unknown else 0)
        state = panel.UNKNOWN if unknown else json.loads(result.stdout)["state"]

        def desktop(action, flag, admission, *_):
            self.assertEqual(flag, "--admission-file")

            def exercise():
                self.fill("Содержимое или операция", operation)
                self.fill("Одноразовый допуск (0600)", admission)
                if action == "upload":
                    self.fill("Экспорт, Secret или patch (JSON)", case.material)
                    case.material.chmod(0o644)
                    self.assertIn("Проверьте права", self.invoke("inspect"))
                    self.assertTrue(self.button("upload").instate(("disabled",)))
                    case.material.chmod(0o600)
                    self.assertIn("Укажите эти метаданные", self.invoke("inspect"))
                    self.metadata(expected)
                self.assertIn("Отменено", self.invoke(action, False))
                folder = self.root / ".kodex-kubernetes-uploads"
                self.assertFalse(folder.exists())
                self.assertIn(state, self.invoke(action, True))
                if action == "upload":
                    self.assertTrue(self.button("upload").instate(("disabled",)))
                    self.assertEqual(len(list(folder.iterdir())), 1)
                    self.invoke("inspect")
                    self.assertEqual(self.invoke(action, True), panel.UNKNOWN)

            self.show(exercise)

        # Сервер каждого прохода сам сверяет единственный запрос, маршрут, тело и допуск.
        with patch.object(case, "invoke", side_effect=desktop):
            run()

    def test_identity(self):
        self.transfer(True)

    def test_identity_redirect(self):
        self.transfer(True, 307)

    def test_secret(self):
        self.transfer(False)

    def test_secret_lost_response(self):
        self.transfer(False, drop_ack=True)

    def test_secret_observe(self):
        self.transfer(False, action="observe")
