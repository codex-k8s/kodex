"""Настоящее окно каталога и CLI читают одни версии объектов S3 через TLS внутри Bubblewrap."""

import hashlib
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
import re
import shutil
import ssl
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from unittest.mock import patch
from urllib.parse import parse_qs, urlsplit

import portable_backup_catalog as panel
from test_portable_gui import NetworkTools, descendants


BACKUP = "20261104T100203Z-" + "b" * 16
WHEN = "2026-11-04T10:02:03Z"
BUCKET = "fixture-backup"
PREFIX = "kodex/site"
BASE = f"{PREFIX}/backups/{BACKUP}/"
TARGET = "sha256:" + "d" * 64
REVISION = "sha256:" + "a" * 64
BINARY = Path("/fixture/backup-controller")
REPOSITORY = Path("/tmp/catalog/repository.json")
PRIVATE = "private-fixture"


def encode(value):
    return json.dumps(value, separators=(",", ":")).encode()


def digest(payload):
    return "sha256:" + hashlib.sha256(payload).hexdigest()


def documents():
    objects = {}

    def add(name, payload):
        key = BASE + name
        receipt = dict(bucket=BUCKET, key=key, versionId=f"version-{len(objects)}", etag=f"etag-{len(objects)}",
                       checksumSha256=digest(payload), sizeBytes=len(payload))
        objects[key] = (receipt, payload)
        return receipt

    dump = add("database.dump", b"private-fixture-dump")
    schema = add("schema.sql", b"private-fixture-schema")
    blob = add("objects/blob", b"private-fixture-object")
    source = dict(blob, bucket="fixture-source", key="objects/source", versionId="source-version")
    restored = dict(blob, bucket="fixture-restore", key="drill/blob", versionId="restore-version")
    db = dict(name="control-plane", engine="postgresql", serverVersion="180003", schemaKind="goose",
              schemaVersion="goose:123", schemaChecksumSha256=schema["checksumSha256"],
              snapshotStartedAt=WHEN, snapshotFinishedAt=WHEN, dump=dump, schema=schema)
    manifest = add("manifest.json", encode(dict(
        schemaVersion=2, kind="kodex-backup", backupId=BACKUP, state="complete",
        controllerVersion="v1.0", releaseRevision="sha256:"+"2"*64, startedAt=WHEN, completedAt=WHEN,
        consistencyModel="BOUNDED_CRASH_CONSISTENT", consistencyWindowStartedAt=WHEN, consistencyWindowFinishedAt=WHEN,
        databases=[db], platformObjects=[dict(storeName="service", source=source, backup=blob)],
        databaseCount=1, platformObjectCount=1)))
    add("verification.json", encode(dict(schemaVersion=2, kind="kodex-backup-verification", backupId=BACKUP,
                                         manifest=manifest, verifiedAt=WHEN, objectCount=4)))
    request = dict(approvalId="approval", restoreId="rehearsal", backupId=BACKUP, targetSetSha256=TARGET)
    add("restore-drills/rehearsal.json", encode(dict(
        schemaVersion=2, kind="kodex-restore-drill", **request, completedAt=WHEN, requestSha256=digest(encode(request)),
        databases=[dict(name=db["name"], schemaVersion=db["schemaVersion"], targetDigest=TARGET)], objects=[restored])))
    return objects


class RepositoryReader(BaseHTTPRequestHandler):
    """Фиксируем только метод, ключ и версию. Не читаем другие ресурсы и не журналируем заголовки."""

    def log_message(self, *_):
        pass

    def parse_request(self):
        if not super().parse_request():
            self.server.calls.append(("INVALID", "", None, None))
            return False
        url = urlsplit(self.path)
        self.params = parse_qs(url.query, keep_blank_values=True)
        bucket, _, self.key = url.path.removeprefix("/").partition("/")
        self.server.calls.append((self.command, self.key, self.params.get("prefix"), self.params.get("versionId")))
        if (self.command not in ("GET", "HEAD") or bucket != BUCKET
                or not self.headers.get("Authorization", "").startswith("AWS4-HMAC-SHA256 ")):
            self.send_error(403)
            return False
        return True

    def do_GET(self):
        if not self.key and "versions" in self.params:
            prefix, = self.params["prefix"]
            versions = []
            for key, (receipt, _) in self.server.objects.items():
                if key.startswith(prefix):
                    versions.append(f'<Version><Key>{key}</Key><VersionId>{receipt["versionId"]}</VersionId>'
                                    f'<IsLatest>true</IsLatest><ETag>"{receipt["etag"]}"</ETag>'
                                    f'<Size>{receipt["sizeBytes"]}</Size></Version>')
            body = ('<ListVersionsResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">'
                    '<IsTruncated>false</IsTruncated>' + ''.join(versions) + '</ListVersionsResult>').encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/xml")
        elif self.key in self.server.objects:
            receipt, body = self.server.objects[self.key]
            if self.params.get("versionId") != [receipt["versionId"]]:
                self.send_error(404)
                return
            self.send_response(200)
            self.send_header("x-amz-version-id", receipt["versionId"])
            self.send_header("x-amz-meta-kodex-sha256", receipt["checksumSha256"])
            self.send_header("ETag", '"' + receipt["etag"] + '"')
            if self.server.corrupt == self.key:
                body = b"!" + body[1:]
        else:
            self.send_error(403)
            return
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        if self.command == "GET":
            self.wfile.write(body)

    do_HEAD = do_GET


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class CatalogEquivalence(NetworkTools, unittest.TestCase):
    actions = panel.ACTIONS

    @classmethod
    def setUpClass(cls):
        # Одна штатная сборка обслуживает обе ветви сравнения. Внутри изоляции
        # нет Go, пользовательских каталогов, учётных данных и внешних адресов.
        folder = tempfile.TemporaryDirectory()
        cls.addClassCleanup(folder.cleanup)
        cls.binary = Path(folder.name, "backup-controller")
        panel.targets.build_controller(cls.binary)

    def test_backup(self):
        self.sandbox("backup")

    def test_drill(self):
        self.sandbox("drill")

    def sandbox(self, case):
        display = re.fullmatch(r":([0-9]+)(?:\.0)?", os.environ["DISPLAY"])
        self.assertIsNotNone(display, "Local Xvfb required")
        socket = "/tmp/.X11-unix/X" + display[1]
        args = ["bwrap", "--unshare-all", "--die-with-parent", "--new-session",
                "--ro-bind", "/usr", "/usr", "--symlink", "usr/bin", "/bin",
                "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib64", "/lib64",
                "--ro-bind", "/etc/fonts", "/etc/fonts", "--proc", "/proc", "--dev", "/dev",
                "--tmpfs", "/tmp", "--tmpfs", "/etc/ssl", "--ro-bind", socket, socket,
                "--ro-bind", os.environ["XAUTHORITY"], "/xauth", "--ro-bind", self.binary, BINARY,
                "--ro-bind", Path(__file__).parent.resolve(), "/src/tools/install",
                "--chdir", "/tmp", "--clearenv", "--setenv", "LANG", "C.UTF-8",
                "--setenv", "PATH", "/usr/lib/postgresql/18/bin:/usr/bin:/bin", "--setenv", "HOME", "/tmp",
                "--setenv", "DISPLAY", os.environ["DISPLAY"], "--setenv", "XAUTHORITY", "/xauth",
                sys.executable, "-B", "/src/tools/install/" + Path(__file__).name, case]
        result = subprocess.run(args, stdin=subprocess.DEVNULL, capture_output=True, timeout=70)
        self.assertTrue(PRIVATE.encode() not in result.stderr + result.stdout)
        self.assertEqual(result.returncode, 0, result.stderr.decode(errors="replace")[-1400:])
        self.assertNotIn(b"Traceback", result.stderr)
        self.assertEqual(result.stdout.strip(), b"PASS")

    def start_fixture(self):
        self.assertEqual(Path.cwd(), Path("/tmp"))
        self.assertIn(self.case, ("backup", "drill"))
        self.assertTrue(BINARY.is_file() and os.stat("/etc/ssl").st_dev != os.stat("/etc").st_dev)
        self.assertEqual(Path(__file__).parent, Path("/src/tools/install"))
        os.umask(0o077)
        # Сертификат и ключ живут только в одноразовой файловой системе.
        trust = Path("/etc/ssl/certs/ca-certificates.crt")
        trust.parent.mkdir()
        subprocess.run(["openssl", "req", "-config", "/dev/null", "-x509", "-newkey", "rsa:2048",
                        "-nodes", "-days", "1", "-subj", "/CN=127.0.0.1", "-addext", "subjectAltName=IP:127.0.0.1",
                        "-keyout", "server.key", "-out", trust], stdin=subprocess.DEVNULL,
                       capture_output=True, timeout=15, check=True)
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.load_cert_chain(trust, "server.key")
        self.server = HTTPServer(("127.0.0.1", 0), RepositoryReader)
        self.server.socket = context.wrap_socket(self.server.socket, server_side=True)
        self.server.objects, self.server.calls, self.server.corrupt = documents(), [], None
        thread = threading.Thread(target=self.server.serve_forever)
        thread.start()
        self.addCleanup(self.server.server_close)
        self.addCleanup(thread.join)
        self.addCleanup(self.server.shutdown)
        REPOSITORY.parent.mkdir()
        REPOSITORY.write_bytes(encode(dict(schemaVersion=1, destination=dict(
            name="repository", endpoint=f"https://127.0.0.1:{self.server.server_port}",
            region="us-east-1", bucket=BUCKET, usePathStyle=True, accessKeyId=PRIVATE, secretAccessKey=PRIVATE))))
        REPOSITORY.chmod(0o400)

    def console(self, action, ok=True, target=TARGET):
        env = dict(PATH=os.environ["PATH"], AWS_EC2_METADATA_DISABLED="true", DEPLOYMENT_ENVIRONMENT="staging",
                   HOME="/tmp", BACKUP_CONTROLLER_WORK_DIRECTORY="/tmp",
                   BACKUP_CONTROLLER_REPOSITORY_CREDENTIALS_FILE=str(REPOSITORY),
                   BACKUP_CONTROLLER_REPOSITORY_PREFIX=PREFIX, BACKUP_CONTROLLER_RELEASE_REVISION=REVISION)
        if action != "list-verified":
            env["BACKUP_CONTROLLER_BACKUP_ID"] = BACKUP
        if action == "inspect-restore-drill":
            env.update(BACKUP_CONTROLLER_RESTORE_ID="rehearsal", BACKUP_CONTROLLER_EXPECTED_APPROVAL_ID="approval",
                       BACKUP_CONTROLLER_EXPECTED_TARGET_SHA256=target)
        self.server.calls.clear()
        result = subprocess.run([BINARY, action], env=env, stdin=subprocess.DEVNULL, capture_output=True, timeout=15)
        self.assertTrue(PRIVATE.encode() not in result.stdout + result.stderr)
        self.assertEqual(result.returncode == 0, ok, action)
        self.assertTrue(self.server.calls)
        self.assertTrue(all(call[0] in ("GET", "HEAD") for call in self.server.calls))
        self.expected = self.server.calls.copy()
        self.server.calls.clear()
        if ok:
            return json.loads(result.stdout)
        self.assertFalse(result.stdout)

    def invoke(self, action, decision=None):
        button = self.button(action)
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)))
        confirmation = []

        def confirm():
            call = self.window.tk.call
            box = ".__tk__messagebox"
            confirmation.append((str(call(box + ".cancel", "cget", "-default")),
                                 str(call(box + ".msg", "cget", "-text"))))
            call(box + "." + decision, "invoke")

        if decision:
            self.window.after(80, confirm)
        button.invoke()
        if decision:
            self.assertEqual(len(confirmation), 1)
            self.assertEqual(confirmation[0][0], "active")
            self.assertIn(BACKUP, confirmation[0][1])
            self.assertNotIn(PRIVATE, confirmation[0][1])
            if decision == "cancel":
                self.assertEqual(self.server.calls, [])
                return
        deadline = time.monotonic() + 15
        while self.cancel.instate(("!disabled",)):
            self.assertLess(time.monotonic(), deadline)
            self.window.update()
            time.sleep(.01)
        self.assertEqual(self.server.calls, self.expected)
        self.assertNotIn(PRIVATE, self.info.cget("text") + self.status.cget("text"))
        return self.status.cget("text")

    def exercise(self, root, tabs, pages):
        from tkinter import ttk

        recovery = pages["Цели пробы"]
        tabs.select(recovery)
        root.update()
        entry = next(w for w in descendants(recovery) if isinstance(w, ttk.Combobox))
        entry.set("Стенд")
        browse = next(w for w in descendants(recovery) if isinstance(w, ttk.Button) and w.cget("text") == "Копии в S3…")
        self.assertTrue(browse.winfo_viewable())
        browse.invoke()
        root.update()
        self.window, self.frame = root, root.pack_slaves()[0]
        self.info = self.frame.grid_slaves(row=9)[0]
        self.status = self.frame.grid_slaves(row=11)[0]
        self.cancel = next(w for w in descendants(self.frame) if isinstance(w, ttk.Button)
                           and w.cget("text") == "Отменить чтение")
        self.use = next(w for w in descendants(self.frame) if isinstance(w, ttk.Button)
                        and w.cget("text") == "Перенести ID в цели пробы")
        for row, value in ((1, REPOSITORY), (2, PREFIX), (3, REVISION), (5, "rehearsal"), (6, "approval"), (7, TARGET)):
            item = self.frame.grid_slaves(row=row, column=1)[0]
            item.delete(0, "end")
            item.insert(0, str(value))
        selector = self.frame.grid_slaves(row=4, column=1)[0]
        listed = self.console("list-verified")
        self.assertEqual(listed, {"complete": True, "backupIds": [BACKUP]})
        self.assertIn("Копий с квитанцией проверки · 1", self.invoke("list-verified"))
        self.assertEqual(list(selector.cget("values")), listed["backupIds"])
        selector.current(0)
        metadata = self.console("inspect-backup")
        self.assertEqual(metadata["backupId"], BACKUP)
        self.assertEqual(metadata["objectCount"], 1)
        self.assertEqual(metadata["payloadBytes"], sum(self.server.objects[BASE + name][0]["sizeBytes"]
                                                       for name in ("database.dump", "schema.sql", "objects/blob")))
        self.assertIn("отдельно не проверялись", self.invoke("inspect-backup"))
        info = self.info.cget("text")
        pin = digest((metadata["manifestSha256"] + "\n" + metadata["manifestVersion"]).encode())
        for part in (metadata["manifestSha256"], metadata["releaseRevision"], metadata["completedAt"],
                     f'Объём · {metadata["payloadBytes"]} байт', pin):
            self.assertIn(part, info)
        self.assertNotIn(metadata["manifestVersion"], info)
        self.assertTrue(self.use.instate(("!disabled",)))
        if self.case == "backup":
            result = self.console("inspect-verification")
            self.assertEqual(result["backup"], metadata)
            self.assertTrue(result["payloadsVerified"])
            self.assertEqual(result["lock"]["state"], "ABSENT")
            for name in ("database.dump", "schema.sql", "objects/blob"):
                key = BASE + name
                self.assertIn(("GET", key, None, [self.server.objects[key][0]["versionId"]]), self.expected)
            self.invoke("inspect-verification", "cancel")
            self.assertIn("точным версиям. Блокировка · нет", self.invoke("inspect-verification", "ok"))
            self.server.corrupt = BASE + "database.dump"
            self.console("inspect-verification", ok=False)
            self.assertEqual(self.invoke("inspect-verification", "ok"), panel.DENIED["inspect-verification"])
        else:
            result = self.console("inspect-restore-drill")
            self.assertEqual(result["backup"], metadata)
            self.assertEqual(result["targetSetSha256"], TARGET)
            self.assertEqual((result["restoreId"], result["approvalId"], result["databaseCount"], result["objectCount"]),
                             ("rehearsal", "approval", 1, 1))
            self.assertIn("совпала с планом", self.invoke("inspect-restore-drill"))
            wrong = "sha256:"+"e"*64
            field = self.frame.grid_slaves(row=7, column=1)[0]
            field.delete(0, "end")
            field.insert(0, wrong)
            self.console("inspect-restore-drill", ok=False, target=wrong)
            self.assertEqual(self.invoke("inspect-restore-drill"), panel.DENIED["inspect-restore-drill"])
        self.assertEqual(self.info.cget("text"), "")
        self.assertTrue(self.use.instate(("disabled",)))
        self.assertTrue(self.button("inspect-verification").instate(("disabled",)))
        if self.case == "backup":
            self.server.corrupt = BASE + "verification.json"
            self.console("list-verified", ok=False)
            self.assertEqual(self.invoke("list-verified"), panel.DENIED["list-verified"])
            self.assertFalse(selector.cget("values"))
            self.assertEqual(self.info.cget("text"), "")
            self.assertTrue(self.use.instate(("disabled",)))


if __name__ == "__main__":
    case = CatalogEquivalence()
    case.case = sys.argv[1]
    try:
        case.start_fixture()
        with patch.object(panel.targets, "build_controller", lambda path: shutil.copy(BINARY, path)):
            case.in_desktop(case.exercise)
    finally:
        case.doCleanups()
    print("PASS")
