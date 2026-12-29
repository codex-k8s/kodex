"""Проверка матрицы миграций, неизменности плана прав и восстановления после потери ответа."""

import json
from pathlib import Path
import subprocess
from unittest.mock import patch

import portable_database as panel
from test_portable_kubernetes import DesktopFixture


class DatabaseTest(DesktopFixture):
    def setUp(self):
        super().setUp()
        build = patch.object(panel, "build")
        build.start()
        self.addCleanup(build.stop)
        self.ca = self.root / "ca.pem"
        self.ca.write_bytes(b"synthetic ca")
        self.ca.chmod(0o600)
        self.file = self.root / "dsn"
        self.fields = dict(directory=str(self.root), step=panel.STEPS["repair"], file=str(self.file))
        self.acl = dict(version=20261028000100, expected=7, missing=["SELECT control_plane.session_archives"],
                        target="a" * 64, digest="b" * 64)
        self.sent = []
        self.failure = False
        self.prepare("control-plane")
        fake = patch.object(subprocess, "run", side_effect=self.invoke)
        fake.start()
        self.addCleanup(fake.stop)

    def prepare(self, service):
        self.service = service
        self.key, host = panel.SERVICES[service]
        database = service.replace("-", "_")
        self.host = host + ".kodex-system.svc.cluster.local"
        self.dsn = (f"postgresql://{database}_migrator:" + "f" * 64 + f"@{self.host}:5432/{database}"
                    + f"?sslmode=verify-full&sslrootcert={self.ca}")
        self.write(self.dsn)

    def write(self, value):
        self.file.unlink(missing_ok=True)
        self.file.write_text(value)
        self.file.chmod(0o400)

    def invoke(self, argv, *, env, **_):
        self.assertNotIn("f" * 64, str(argv) + str(env))
        self.assertNotIn("PGPASSWORD", env)
        sealed = Path(env[self.key])
        self.assertNotEqual(sealed, self.file)
        self.assertEqual(sealed.stat().st_mode & 0o777, 0o400)
        self.assertIn(self.host, sealed.read_text())
        self.assertEqual((sealed.parent / "ca.pem").read_bytes(), self.ca.read_bytes())
        if self.service == "internal-rpc-authority":
            self.assertEqual(env["INTERNAL_RPC_AUTHORITY_POSTGRES_TLS_SERVER_NAME"], self.host)
        self.sent.append(argv[1])
        if argv[1] == panel.REPAIR:
            self.assertEqual(env[panel.EXPECTED], self.acl["digest"])
            self.assertNotIn("PGOPTIONS", env)
            self.acl.update(missing=[], digest="c" * 64)
            if self.failure:
                raise subprocess.TimeoutExpired(argv, 1)
        else:
            self.assertEqual(env["PGOPTIONS"], "-c default_transaction_read_only=on")
            self.assertNotIn(panel.EXPECTED, env)
        if argv[1] == "status":
            files = sorted((panel.SOURCE / self.service / "cmd/cli/migrations").glob("*.sql"))
            raw = "".join(f"2026/12/27 20:05:01     {('Pending' if f == files[-1] else 'Sun Dec 27 20:05:01 2026'):<24} -- {f.name}\n"
                          for f in files)
            return subprocess.CompletedProcess(argv, 0, b"", raw.encode())
        if argv[1] == "check":
            return subprocess.CompletedProcess(argv, 0, b"PostgreSQL connection check completed\n", b"")
        self.assertIn(argv[1], (panel.REPAIR, panel.INSPECT))
        return subprocess.CompletedProcess(argv, 0, json.dumps(self.acl).encode(), b"")

    def test_check_and_all_three_version_lists_are_read_only(self):
        self.assertIn("TLS", panel.execute("review", dict(self.fields, step=panel.STEPS["check"])))
        for service in panel.SERVICES:
            self.prepare(service)
            fields = dict(self.fields, step=panel.STEPS[service])
            self.assertIn("Ожидают применения 1 из", panel.execute("review", fields))
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", fields)
            with self.assertRaises(panel.wizard.Rejected):
                panel.versions(service, b"partial")
        self.assertEqual(self.sent, ["check", "status", "status", "status"])

    def test_no_endpoint_override_no_tls_downgrade_no_unprotected_file(self):
        for old, replaced in (("verify-full", "require"), ("_migrator", "_runtime"), ("-rw.", "-ro."),
                              ("?sslmode", "?options=unsafe&sslmode"), (":5432", ":7777")):
            self.write(self.dsn.replace(old, replaced))
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("review", self.fields)
        self.file.chmod(0o644)
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("review", self.fields)
        self.assertEqual(self.sent, [])

    def test_changed_plan_or_certificate_prevents_mutation(self):
        review = panel.execute("review", self.fields)
        self.assertNotIn("f" * 64, str(review))
        self.acl.update(digest="c" * 64)
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, review)
        self.acl.update(digest="b" * 64)
        self.ca.write_bytes(b"changed")
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, review)
        self.assertNotIn(panel.REPAIR, self.sent)

    def test_lost_reply_is_resolved_only_by_the_original_target(self):
        self.failure = True
        review = panel.execute("review", self.fields)
        with self.assertRaises(subprocess.TimeoutExpired):
            panel.execute("apply", self.fields, review)
        self.acl.update(target="d" * 64)
        self.assertIn("ещё нет попыток", panel.execute("readback", self.fields))
        self.acl.update(target="a" * 64)
        self.assertIn("подтвердил завершение", panel.execute("readback", self.fields))
        self.assertIn("Все права доступны", panel.execute("review", self.fields))
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, review)
        self.assertEqual(self.sent.count(panel.REPAIR), 1)
        for file in self.root.glob("*.json"):
            self.assertNotIn("f" * 64, file.read_text())

    def test_dialog_preview_cancel_confirm_and_readback(self):
        window = panel.DatabasePanel(self.window())
        for key, value in self.fields.items():
            window.values[key].set(value)
        window.start("review")
        self.idle(window)
        self.assertIn(self.acl["missing"][0], window.preview.get("1.0", "end"))
        with patch("tkinter.messagebox.askokcancel", return_value=False):
            window.start("apply")
        self.assertEqual(self.sent, [panel.INSPECT])
        with patch("tkinter.messagebox.askokcancel", return_value=True):
            window.start("apply")
        self.idle(window)
        self.assertIn("восстановлены", window.status.get())
        window.start("readback")
        self.idle(window)
        self.assertIn("Недостающих прав 0", window.status.get())
        self.assertEqual(self.sent.count(panel.REPAIR), 1)
