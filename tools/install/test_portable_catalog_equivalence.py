"""CLI и настоящее окно проверяют PostgreSQL и модель S3 в изолированной сети Bubblewrap."""

from datetime import datetime, timedelta, timezone
import hashlib
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
import re
import shutil
from socket import if_nameindex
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
LOCK = PREFIX + "/locks/controller.json"
RECEIPT = BASE + "verification.json"
TARGETS = REPOSITORY.with_name("targets.json")
PROOF = REPOSITORY.with_name("approval.json")
RESTORED = "kodex-restore-fixture"
DRILL = "e2e-restore-fixture"
SERVICE = "seaweedfs-s3.kodex-system.svc.cluster.local"
DATABASE_HOST = "control-plane-postgresql-rw.kodex-system.svc.cluster.local"
DATABASE_HOSTS = (DATABASE_HOST, "email-bridge-postgresql.kodex-system.svc.cluster.local",
                  "internal-rpc-authority-postgresql-rw.kodex-system.svc.cluster.local")


def encode(value):
    return json.dumps(value, separators=(",", ":")).encode()


def digest(payload):
    return "sha256:" + hashlib.sha256(payload).hexdigest()


def documents(target=TARGET, backup=BACKUP, when=WHEN):
    objects = {}

    def add(name, payload):
        key = f"{PREFIX}/backups/{backup}/" + name
        receipt = dict(bucket=BUCKET, key=key, versionId=f"version-{len(objects)}", etag=f"etag-{len(objects)}",
                       checksumSha256=digest(payload), sizeBytes=len(payload))
        objects[key] = (receipt, payload)
        return receipt

    dump = add("database.dump", b"private-fixture-dump")
    schema = add("schema.sql", b"private-fixture-schema")
    blob = add("objects/blob", b"private-fixture-object")
    source = dict(blob, bucket="fixture-source", key="objects/source", versionId="source-version")
    restored = dict(blob, bucket=RESTORED, key=DRILL+"/blob", versionId="restore-version")
    db = dict(name="control-plane", engine="postgresql", serverVersion="180003", schemaKind="goose",
              schemaVersion="goose:123", schemaChecksumSha256=schema["checksumSha256"],
              snapshotStartedAt=when, snapshotFinishedAt=when, dump=dump, schema=schema)
    manifest = add("manifest.json", encode(dict(
        schemaVersion=2, kind="kodex-backup", backupId=backup, state="complete",
        controllerVersion="v1.0", releaseRevision="sha256:"+"2"*64, startedAt=when, completedAt=when,
        consistencyModel="BOUNDED_CRASH_CONSISTENT", consistencyWindowStartedAt=when, consistencyWindowFinishedAt=when,
        databases=[db], platformObjects=[dict(storeName="service", source=source, backup=blob)],
        databaseCount=1, platformObjectCount=1)))
    add("verification.json", encode(dict(schemaVersion=2, kind="kodex-backup-verification", backupId=backup,
                                         manifest=manifest, verifiedAt=when, objectCount=4)))
    request = dict(approvalId="approval", restoreId="rehearsal", backupId=backup, targetSetSha256=target)
    add("restore-drills/rehearsal.json", encode(dict(
        schemaVersion=2, kind="kodex-restore-drill", **request, completedAt=when, requestSha256=digest(encode(request)),
        databases=[dict(name=db["name"], schemaVersion=db["schemaVersion"], targetDigest=target)], objects=[restored])))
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
        if (bucket == "fixture-source" and getattr(self.server, "source", False)
                and self.command in ("HEAD", "GET") and not self.key):
            bucket = self.server.bucket
        if (self.command not in self.server.methods or bucket != self.server.bucket
                or not self.headers.get("Authorization", "").startswith("AWS4-HMAC-SHA256 ")):
            self.send_error(403)
            return False
        return True

    def do_GET(self):
        if self.server.denied:
            self.send_error(403)
            return
        if not self.key and self.command == "HEAD":
            self.send_response(200)
            body = b""
        elif not self.key and "versioning" in self.params:
            self.send_response(200)
            body = b"<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>"
        elif not self.key and "versions" in self.params:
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


class MemoryRepository(RepositoryReader):
    """Только условные записи в пустые ключи памяти, удаление строго по квитанции."""

    def do_PUT(self):
        size = int(self.headers.get("Content-Length", "-1"))
        if (self.server.denied or not 0 < size <= 16 << 20 or self.headers.get("If-None-Match") != "*"
                or not (self.key == LOCK or self.key.startswith(PREFIX + "/backups/")
                        or self.key in getattr(self.server, "restore_intents", ()))):
            self.send_error(403)
            return
        if self.key in self.server.objects:
            self.send_error(412)
            return
        body = self.rfile.read(size)
        if self.headers.get("x-amz-meta-kodex-sha256") != digest(body):
            self.send_error(400)
            return
        receipt = dict(bucket=BUCKET, key=self.key, versionId="written-version", etag="written-etag",
                       checksumSha256=digest(body), sizeBytes=size)
        self.server.objects[self.key] = receipt, body
        self.send_response(200)
        self.send_header("x-amz-version-id", receipt["versionId"])
        self.send_header("ETag", '"' + receipt["etag"] + '"')
        self.end_headers()

    def do_DELETE(self):
        entry = self.server.objects.get(self.key)
        if self.server.denied or getattr(self.server, "deny_delete", False) or not entry:
            self.send_error(403)
            return
        receipt = entry[0]
        if self.key == LOCK:
            allowed = self.headers.get("If-Match") == '"' + receipt["etag"] + '"'
        else:
            allowed = self.params.get("versionId") == [receipt["versionId"]]
            if self.server.bucket == RESTORED:
                allowed = allowed and self.headers.get("If-Match") == receipt["etag"]
        if not allowed:
            self.send_error(412)
            return
        del self.server.objects[self.key]
        self.send_response(204)
        self.end_headers()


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

    def test_verify(self):
        self.sandbox("verify")

    def test_targets(self):
        self.sandbox("targets")

    def test_cleanup(self):
        self.sandbox("cleanup")

    def test_preflight(self):
        self.sandbox("preflight")

    def test_create(self):
        self.sandbox("create")

    def test_retention(self):
        self.sandbox("retention")

    def test_database(self):
        import portable_database
        for service in portable_database.SERVICES:
            portable_database.build(service, self.binary.parent / service)
        self.sandbox("database")

    def test_acl(self):
        import portable_database
        portable_database.build("control-plane", self.binary.parent / "cli")
        self.sandbox("acl")

    def sandbox(self, case):
        display = re.fullmatch(r":([0-9]+)(?:\.0)?", os.environ["DISPLAY"])
        self.assertIsNotNone(display, "Local Xvfb required")
        socket = "/tmp/.X11-unix/X" + display[1]
        # Карта имён и учётная запись ОС применяются только внутри нового пространства.
        local = self.binary.parent
        (local / "hosts").write_text("127.0.0.1 localhost " + SERVICE + " " + " ".join(DATABASE_HOSTS) + "\n")
        (local / "passwd").write_text(f"fixture:x:{os.getuid()}:{os.getgid()}::/tmp:/bin/sh\n")
        args = ["bwrap", "--unshare-all", "--die-with-parent", "--new-session",
                "--ro-bind", "/usr", "/usr", "--symlink", "usr/bin", "/bin",
                "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib64", "/lib64",
                "--ro-bind", local / "hosts", "/etc/hosts", "--ro-bind", local / "passwd", "/etc/passwd",
                "--ro-bind", "/etc/fonts", "/etc/fonts", "--proc", "/proc", "--dev", "/dev",
                "--tmpfs", "/tmp", "--tmpfs", "/etc/ssl", "--ro-bind", socket, socket,
                "--ro-bind", os.environ["XAUTHORITY"], "/xauth", "--ro-bind", self.binary, BINARY,
                "--ro-bind", Path(__file__).parent.resolve(), "/src/tools/install",
                "--chdir", "/tmp", "--clearenv", "--setenv", "LANG", "C.UTF-8",
                "--setenv", "PATH", "/usr/lib/postgresql/18/bin:/usr/bin:/bin", "--setenv", "HOME", "/tmp",
                "--setenv", "DISPLAY", os.environ["DISPLAY"], "--setenv", "XAUTHORITY", "/xauth",
                sys.executable, "-B", "/src/tools/install/" + Path(__file__).name, case]
        if case in ("retention", "create", "acl", "database"):
            for name in ("managed-kubernetes-resource-material.py", "managed-kubernetes-identity.py",
                         "managed_kubernetes_identity_export.py", "scoped_backup_drill.py"):
                args[-4:-4] = ["--ro-bind", Path(__file__).resolve().parents[1] / "dev" / name, "/src/tools/dev/" + name]
        if case == "acl":
            args[-4:-4] = ["--ro-bind", local / "cli", "/fixture/cli"]
        if case == "database":
            import portable_database
            for service in portable_database.SERVICES:
                migrations = Path("services/internal") / service / "cmd/cli/migrations"
                args[-4:-4] = ["--ro-bind", local / service, "/fixture/" + service,
                               "--ro-bind", panel.wizard.ROOT / migrations, Path("/src") / migrations]
        if case in ("acl", "database"):
            bootstrap = panel.wizard.ROOT / "deploy/k8s/base/platform-state/postgresql/10-bootstrap.sql"
            args[-4:-4] = ["--ro-bind", bootstrap, "/fixture/bootstrap.sql"]
        if case in ("preflight", "create", "acl", "database"):
            root = Path(shutil.which("initdb") or "/usr/lib/postgresql/18/bin/initdb").resolve().parents[4]
            self.assertTrue((root / "lib/postgresql/18/bin/initdb").is_file(), "PostgreSQL 18 required")
            if root != Path("/usr"):
                extra = []
                for item in ("lib/postgresql/18", "share/postgresql"):
                    extra.extend(("--ro-bind", root / item, "/pg/usr/" + item))
                if (root.parent / "libs").is_dir():
                    for name in ("libicudata.so.76", "libicui18n.so.76", "libicuuc.so.76", "libxml2.so.2"):
                        extra.extend(("--ro-bind", root.parent / "libs" / name, "/pg/libs/" + name))
                    extra.extend(("--setenv", "LD_LIBRARY_PATH", "/pg/libs"))
                args[-4:-4] = extra + ["--setenv", "PATH", "/pg/usr/lib/postgresql/18/bin:/usr/lib/postgresql/18/bin:/usr/bin:/bin"]
        result = subprocess.run(args, stdin=subprocess.DEVNULL, capture_output=True, timeout=130 if case == "acl" else 70)
        self.assertTrue(PRIVATE.encode() not in result.stderr + result.stdout)
        self.assertFalse(b"postgresql://" in result.stderr + result.stdout)
        self.assertEqual(result.returncode, 0, result.stderr.decode(errors="replace")[-2800:])
        self.assertNotIn(b"Traceback", result.stderr)
        self.assertEqual(result.stdout.strip(), b"PASS")

    def start_fixture(self):
        self.assertEqual(Path.cwd(), Path("/tmp"))
        self.assertEqual(if_nameindex(), [(1, "lo")])
        self.assertIn(self.case, ("backup", "drill", "verify", "targets", "cleanup", "preflight", "create", "retention", "acl", "database"))
        self.assertTrue(BINARY.is_file() and os.stat("/etc/ssl").st_dev != os.stat("/etc").st_dev)
        self.assertEqual(Path(__file__).parent, Path("/src/tools/install"))
        os.umask(0o077)
        # Сертификат и ключ живут только в одноразовой файловой системе.
        trust = Path("/etc/ssl/certs/ca-certificates.crt")
        trust.parent.mkdir()
        subprocess.run(["openssl", "req", "-config", "/dev/null", "-x509", "-newkey", "rsa:2048",
                        "-nodes", "-days", "1", "-subj", "/CN=127.0.0.1", "-addext",
                        "subjectAltName=IP:127.0.0.1,DNS:" + ",DNS:".join(DATABASE_HOSTS),
                        "-keyout", "server.key", "-out", trust], stdin=subprocess.DEVNULL,
                       capture_output=True, timeout=15, check=True)
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.load_cert_chain(trust, "server.key")
        self.server = HTTPServer(("127.0.0.1", 0), MemoryRepository)
        self.server.bucket = BUCKET
        self.server.denied = False
        self.server.methods = ("GET", "HEAD") if self.case not in ("verify", "create", "retention", "cleanup") else (
            "GET", "HEAD", "PUT", "DELETE")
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

    def console(self, action, ok=True, target=TARGET, *, append=False, extra=None):
        env = dict(PATH=os.environ["PATH"], AWS_EC2_METADATA_DISABLED="true", DEPLOYMENT_ENVIRONMENT="staging",
                   HOME="/tmp", BACKUP_CONTROLLER_WORK_DIRECTORY="/tmp",
                   BACKUP_CONTROLLER_REPOSITORY_CREDENTIALS_FILE=str(REPOSITORY),
                   BACKUP_CONTROLLER_REPOSITORY_PREFIX=PREFIX, BACKUP_CONTROLLER_RELEASE_REVISION=REVISION)
        if self.case == "create":
            del env["BACKUP_CONTROLLER_REPOSITORY_CREDENTIALS_FILE"]
        if action not in ("preflight-restore", "list-verified") and self.case not in ("retention", "create"):
            env["BACKUP_CONTROLLER_BACKUP_ID"] = BACKUP
        if action in ("inspect-restore-drill", "inspect-restore-targets", "inspect-restore-cleanup", "cleanup-restore-drill"):
            env.update(BACKUP_CONTROLLER_RESTORE_ID="rehearsal", BACKUP_CONTROLLER_EXPECTED_APPROVAL_ID="approval",
                       BACKUP_CONTROLLER_EXPECTED_TARGET_SHA256=target)
        env.update(extra or {})
        self.server.calls.clear()
        result = subprocess.run([BINARY, action], env=env, stdin=subprocess.DEVNULL, capture_output=True, timeout=15)
        self.assertTrue(PRIVATE.encode() not in result.stdout + result.stderr)
        self.assertEqual(result.returncode == 0, ok, action)
        self.assertTrue(self.server.calls)
        self.assertTrue(all(call[0] in self.server.methods for call in self.server.calls))
        self.expected = (self.expected if append else []) + self.server.calls
        self.server.calls.clear()
        if ok:
            return json.loads(result.stdout) if result.stdout else None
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
            self.assertIn(self.target if action in panel.TARGET_READS else BACKUP, confirmation[0][1])
            self.assertNotIn(PRIVATE, confirmation[0][1])
            if decision == "cancel":
                self.assertEqual(self.server.calls, [])
                return
        deadline = time.monotonic() + 15
        while self.button("list-verified").instate(("disabled",)):
            self.assertLess(time.monotonic(), deadline)
            self.window.update()
            time.sleep(.01)
        self.assertEqual(self.server.calls, self.expected)
        self.assertNotIn(PRIVATE, self.info.cget("text") + self.status.cget("text"))
        return self.status.cget("text")

    def verify_candidate(self, pin):
        self.server.objects.pop(RECEIPT)
        self.console("inspect-candidate")
        self.assertIn("Сравните отпечаток", self.invoke("inspect-candidate"))
        self.assertFalse(self.use.instate(("!disabled",)))
        # CLI и окно начинают с одного и того же манифеста без квитанции.
        self.console("inspect-candidate")
        approved = dict(BACKUP_CONTROLLER_REVIEWED_MANIFEST_SHA256=pin)
        self.console("verify-reviewed", append=True, extra=approved)
        self.console("inspect-backup", append=True)
        proof = json.loads(self.server.objects.pop(RECEIPT)[1])
        self.assertEqual(proof["backupId"], BACKUP)
        self.assertNotIn(LOCK, self.server.objects)
        self.invoke("verify-reviewed", "cancel")
        self.assertNotIn(RECEIPT, self.server.objects)
        self.assertIn("подтверждена отдельным чтением", self.invoke("verify-reviewed", "ok"))
        observed = json.loads(self.server.objects.pop(RECEIPT)[1])
        for receipt in (proof, observed):
            datetime.fromisoformat(receipt.pop("verifiedAt"))
        self.assertEqual(proof, observed)
        self.assertNotIn(LOCK, self.server.objects)
        self.assertTrue(self.button("verify-reviewed").instate(("disabled",)))
        self.console("inspect-candidate")
        self.invoke("inspect-candidate")
        self.server.corrupt = BASE + "database.dump"
        self.console("inspect-candidate")
        self.console("verify-reviewed", ok=False, append=True, extra=approved)
        self.assertEqual(self.invoke("verify-reviewed", "ok"), panel.DENIED["verify-reviewed"])
        self.assertNotIn(RECEIPT, self.server.objects)
        self.assertNotIn(LOCK, self.server.objects)
        self.assertTrue(self.button("verify-reviewed").instate(("disabled",)))

        self.server.corrupt = None
        self.server.denied = True
        self.console("inspect-candidate", ok=False)
        self.assertEqual(self.invoke("inspect-candidate"), panel.DENIED["inspect-candidate"])
        self.assertTrue(self.button("verify-reviewed").instate(("disabled",)))

    def postgres(self):
        # Инициализируем одноразовую БД строго внутри пространства Bubblewrap.
        data = Path("/tmp/pgdata")
        Path("/tmp/password").write_text(PRIVATE)
        share = Path(shutil.which("initdb")).parents[4] / "share/postgresql/18"
        admin = "postgres" if self.case in ("database", "acl") else "fixture"
        subprocess.run(["initdb", "-L", share, "-D", data, "-U", admin, "-E", "UTF8", "--locale=C",
                        "--auth-local=trust", "--auth-host=scram-sha-256", "--pwfile=/tmp/password", "--no-sync"],
                       check=True, timeout=15, capture_output=True)
        config = ("-h 127.0.0.1 -k /tmp -p 5432 -c ssl=on -c ssl_key_file=/tmp/server.key "
                  "-c ssl_cert_file=/etc/ssl/certs/ca-certificates.crt -c shared_buffers=12MB -c max_connections=12")
        subprocess.run(["pg_ctl", "-D", data, "-w", "-o", config, "-l", "/tmp/pg.log", "start"],
                       check=True, timeout=12, capture_output=True)
        self.addCleanup(subprocess.run, ["pg_ctl", "-D", data, "-w", "-m", "fast", "stop"],
                        check=True, timeout=10, capture_output=True)

    def setup_targets(self):
        if self.case == "preflight":
            self.postgres()
        self.assertEqual(Path("/etc/hosts").read_text(), "127.0.0.1 localhost " + SERVICE + " " + " ".join(DATABASE_HOSTS) + "\n")
        # Точный адрес ограничен политикой тестового профиля. Здесь он всегда loopback,
        # сеть узла недоступна, в запросах используются только вымышленные реквизиты.
        endpoint = HTTPServer(("127.0.0.1", 8333), MemoryRepository)
        endpoint.bucket, endpoint.methods = RESTORED, ("GET", "HEAD")
        if self.case == "cleanup":
            endpoint.methods += ("DELETE",)
        endpoint.objects, endpoint.denied, endpoint.corrupt = {}, False, None
        endpoint.calls = self.server.calls
        thread = threading.Thread(target=endpoint.serve_forever)
        thread.start()
        self.addCleanup(endpoint.server_close)
        self.addCleanup(thread.join)
        self.addCleanup(endpoint.shutdown)
        self.endpoint = endpoint
        target = dict(name="control-plane", host="127.0.0.1", port=5432, database="restored", adminDatabase="postgres",
                      user="fixture", password=PRIVATE, tlsMode="verify-full", tlsServerName="127.0.0.1",
                      caFile="/etc/ssl/certs/ca-certificates.crt")
        store = dict(name="service", endpoint="http://" + SERVICE + ":8333", region="us-east-1", bucket=RESTORED,
                     prefix=DRILL, accessKeyId=PRIVATE, secretAccessKey=PRIVATE, usePathStyle=True, allowInsecureLocal=True)
        TARGETS.write_bytes(encode(dict(schemaVersion=1, databases=[target], objectStore=store)))
        TARGETS.chmod(0o400)
        result = subprocess.run([BINARY, "fingerprint-targets"], capture_output=True, check=True, timeout=10,
                                env=dict(DEPLOYMENT_ENVIRONMENT="staging", BACKUP_CONTROLLER_RESTORE_TARGETS_FILE=str(TARGETS)))
        self.target = json.loads(result.stdout)["targetSetSha256"]
        self.server.objects = documents(self.target)
        expires = (datetime.now(timezone.utc) + timedelta(hours=1)).strftime("%Y-%m-%dT%H:%M:%SZ")
        PROOF.write_bytes(encode(dict(schemaVersion=1, approvalId="approval", backupId=BACKUP, restoreId="rehearsal",
                                      expiresAt=expires, targetSetSha256=self.target)))
        PROOF.chmod(0o400)

    def check_cleanup(self, restored, entry, extra):
        action = "cleanup-restore-drill"
        key = restored["key"]
        source = self.server.objects.copy()
        expected = dict(operation=action, state="EMPTY", remainingObjects=0)
        self.actions = panel.ACTIONS | panel.CLEANUP_ACTIONS
        self.assertTrue(self.button(action).instate(("disabled",)))

        def preview():
            self.console("inspect-restore-drill", target=self.target)
            return self.console("inspect-restore-cleanup", target=self.target, append=True, extra=extra)

        self.assertEqual(preview()["remainingObjects"], 1)
        self.assertIn("S3 · 1", self.invoke("inspect-restore-cleanup", "ok"))
        self.server.calls.clear()
        self.invoke(action, "cancel")
        self.assertEqual(self.endpoint.objects, {key: entry})
        # Обе ветви повторяют проверку перед записью и независимо читают результат после неё.
        preview()
        self.assertEqual(self.console(action, target=self.target, extra=extra, append=True), expected)
        self.assertEqual(self.console("inspect-restore-cleanup", target=self.target, extra=extra, append=True),
                         dict(expected, operation="inspect-restore-cleanup"))
        self.assertEqual(self.endpoint.objects, {})
        self.assertEqual([call for call in self.expected if call[0] == "DELETE" and call[1] != LOCK],
                         [("DELETE", key, None, [restored["versionId"]])])
        self.endpoint.objects[key] = entry
        self.assertIn("Очистка подтверждена", self.invoke(action, "ok"))
        self.assertEqual(self.endpoint.objects, {})
        self.assertTrue(self.button(action).instate(("disabled",)))
        # Модель утраты права удаления с сохранённым чтением.
        self.endpoint.objects[key] = entry
        self.endpoint.deny_delete = True
        preview()
        self.invoke("inspect-restore-cleanup", "ok")
        preview()
        self.console(action, ok=False, target=self.target, extra=extra, append=True)
        self.assertIn("Очистка не подтверждена", self.invoke(action, "ok"))
        self.assertTrue(self.button(action).instate(("disabled",)))
        self.assertEqual(self.endpoint.objects, {key: entry})
        self.assertEqual(self.server.objects, source)

    def check_targets(self):
        extra = dict(BACKUP_CONTROLLER_RESTORE_TARGETS_FILE=str(TARGETS))
        drill = json.loads(self.server.objects[BASE + "restore-drills/rehearsal.json"][1])
        restored = drill["objects"][0]
        entry = (restored, self.server.objects[BASE + "objects/blob"][1])
        if self.case == "preflight":
            result = self.console("preflight-restore", extra=extra)
            self.assertEqual(result, {"state": "EMPTY_TARGETS_READY"})
            self.invoke("preflight-restore", "cancel")
            self.assertIn("Целевые базы отсутствуют", self.invoke("preflight-restore", "ok"))
            self.endpoint.objects[restored["key"]] = entry
            self.console("preflight-restore", ok=False, extra=extra)
            self.assertEqual(self.invoke("preflight-restore", "ok"), panel.DENIED["preflight-restore"])
            self.endpoint.objects.clear()
            self.endpoint.denied = True
            self.console("preflight-restore", ok=False, extra=extra)
            self.assertEqual(self.invoke("preflight-restore", "ok"), panel.DENIED["preflight-restore"])
            return
        self.endpoint.objects[restored["key"]] = entry
        extra["BACKUP_CONTROLLER_RESTORE_APPROVAL_FILE"] = str(PROOF)
        if self.case == "cleanup":
            return self.check_cleanup(restored, entry, extra)
        for action, state in (("inspect-restore-targets", "RESTORED_CONTENT_PRESENT"),
                              ("inspect-restore-cleanup", "REMAINING")):
            self.console("inspect-restore-drill", target=self.target)
            result = self.console(action, target=self.target, append=True, extra=extra)
            self.assertEqual(result, {"operation": action, "state": state, "remainingObjects": 1})
            self.invoke(action, "cancel")
            self.assertIn("S3 · 1", self.invoke(action, "ok"))
        for denied in (False, True):
            self.endpoint.objects[restored["key"]] = entry if denied else (dict(restored, versionId="foreign"), entry[1])
            self.endpoint.denied = denied
            self.console("inspect-backup")
            self.invoke("inspect-backup")
            self.console("inspect-restore-drill", target=self.target)
            self.console("inspect-restore-targets", ok=False, target=self.target, append=True, extra=extra)
            self.assertEqual(self.invoke("inspect-restore-targets", "ok"), panel.DENIED["inspect-restore-targets"])
            self.assertTrue(self.use.instate(("disabled",)))

    def prepare(self, db, statement):
        subprocess.run(["psql", "-X", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-h", "/tmp", "-d", db],
                       input=statement.encode(), capture_output=True, check=True, timeout=10)

    def run_database(self):
        import portable_database as database

        self.actions = database.ACTIONS
        self.postgres()
        self.prepare("postgres", Path("/fixture/bootstrap.sql").read_text())
        self.prepare("postgres", """
            CREATE ROLE email_bridge_migrator LOGIN NOINHERIT;
            CREATE DATABASE email_bridge;
        """)
        self.prepare("email_bridge", """
            CREATE TABLE public.goose_db_version (
                id integer PRIMARY KEY GENERATED BY DEFAULT AS IDENTITY,
                version_id bigint NOT NULL, is_applied boolean NOT NULL, tstamp timestamp NOT NULL DEFAULT now());
            INSERT INTO public.goose_db_version (version_id, is_applied) VALUES (0, true);
            GRANT SELECT ON public.goose_db_version TO email_bridge_migrator;
        """)

        def inspect():
            for service, (key, name) in database.SERVICES.items():
                user = service.replace("-", "_")
                host = name + ".kodex-system.svc.cluster.local"
                path = REPOSITORY.with_name(service)
                password = os.urandom(32).hex()
                path.write_text(f"postgresql://{user}_migrator:{password}@{host}:5432/{user}"
                                "?sslmode=verify-full&sslrootcert=/etc/ssl/certs/ca-certificates.crt")
                path.chmod(0o400)
                self.prepare("postgres", f"ALTER ROLE {user}_migrator PASSWORD '{password}';")
                env = {key: str(path), "PGOPTIONS": "-c default_transaction_read_only=on"}
                if service == "internal-rpc-authority":
                    env["INTERNAL_RPC_AUTHORITY_POSTGRES_TLS_SERVER_NAME"] = host

                def cli(action, ok=True):
                    result = subprocess.run(["/fixture/" + service, action], env=env, stdin=subprocess.DEVNULL,
                                            capture_output=True, timeout=14)
                    self.assertTrue(password.encode() not in result.stdout + result.stderr)
                    self.assertEqual(result.returncode == 0, ok, service)
                    return result

                self.fill("Файл dsn роли миграций (0400)", path)
                if service == "control-plane":
                    self.fill("Операция", database.STEPS["check"])
                    self.assertEqual(cli("check").stdout.strip(), b"PostgreSQL connection check completed")
                    self.assertIn("проверено по TLS", self.operation("review"))
                self.fill("Операция", database.STEPS[service])
                files = sorted((database.SOURCE / service / "cmd/cli/migrations").glob("*.sql"))
                self.assertTrue(files)
                raw = cli("status").stderr
                self.assertEqual(raw.count(b"Pending"), len(files))
                for migration in files:
                    self.assertIn(migration.name.encode(), raw)
                message = self.operation("review")
                self.assertIn(f"В поставке {files[-1].name[:14]}", message)
                self.assertIn(f"Ожидают применения {len(files)} из {len(files)}.", message)
                self.assertIn("последняя применённая версия отсутствует", message)
                self.prepare(user, f"REVOKE SELECT ON public.goose_db_version FROM {user}_migrator;")
                cli("status", False)
                denied = self.operation("review")
                self.assertNotIn("В поставке", denied)
                self.assertTrue(password not in message + denied)

        with patch.object(database, "build", lambda service, dest: shutil.copy("/fixture/" + service, dest)):
            self.open_tool("Базы данных и права копии…", "offline", "/tmp/absent", inspect, tab="Выпуск")

    def run_acl(self):
        from tkinter import Text
        import portable_database as database

        self.actions = database.ACTIONS
        self.postgres()
        directory = Path("/tmp/receipts")
        directory.mkdir(mode=0o700)
        path = REPOSITORY.with_name("dsn")
        password = os.urandom(32).hex()
        path.write_text(f"postgresql://control_plane_migrator:{password}@{DATABASE_HOST}:5432/control_plane"
                        "?sslmode=verify-full&sslrootcert=/etc/ssl/certs/ca-certificates.crt")
        path.chmod(0o400)

        self.prepare("postgres", Path("/fixture/bootstrap.sql").read_text())
        self.prepare("postgres", f"ALTER ROLE control_plane_migrator PASSWORD '{password}';")

        def cli(command, ok=True, pin=None):
            env = dict(CONTROL_PLANE_POSTGRES_ADMIN_DSN_FILE=str(path))
            if pin:
                env[database.EXPECTED] = pin
            result = subprocess.run(["/fixture/cli", command], env=env, stdin=subprocess.DEVNULL,
                                    capture_output=True, timeout=75)
            self.assertTrue(password.encode() not in result.stdout + result.stderr)
            self.assertEqual(result.returncode == 0, ok, command)
            if ok and command == "up-telegram-notifications":
                return
            if ok:
                return json.loads(result.stdout)
            self.assertFalse(result.stdout)

        # Штатный CLI доводит одноразовую БД до поддерживаемой исторической
        # схемы. Обе ветви получают одинаковый набор пропущенных прав.
        cli("up-telegram-notifications")
        initial = cli(database.INSPECT)
        self.assertEqual(initial["version"], 20261114140000)
        canonical = cli(database.REPAIR, pin=initial["digest"])
        self.assertFalse(canonical["missing"])

        def revoke():
            self.prepare("control_plane", """
                SET ROLE control_plane_owner;
                REVOKE SELECT ON control_plane.session_archives FROM kodex_backup_reader;
            """)
            return cli(database.INSPECT)

        prior = revoke()
        self.assertEqual(prior["missing"], ["SELECT control_plane.session_archives"])
        cli(database.REPAIR, False, initial["digest"])
        self.assertEqual(cli(database.INSPECT), prior)
        self.assertEqual(cli(database.REPAIR, pin=prior["digest"]), canonical)
        self.assertEqual(revoke(), prior)

        def inspect():
            self.fill("Операция", database.STEPS["repair"])
            self.frame.update_idletasks()
            self.fill("Личный журнал (0700)", directory)
            self.fill("Файл dsn роли миграций (0400)", path)
            plan = self.operation("review")
            self.assertIn(str(prior["version"]), plan)
            self.assertIn(prior["target"][:16], plan)
            preview = next(w for w in descendants(self.frame) if isinstance(w, Text)).get("1.0", "end").strip()
            self.assertEqual(preview.splitlines(), prior["missing"])
            self.operation("apply", "cancel")
            self.assertFalse(list(directory.iterdir()))
            self.assertEqual(cli(database.INSPECT), prior)
            # Устаревший план не применяют, даже если операция одобрена в окне.
            self.assertEqual(cli(database.REPAIR, pin=prior["digest"]), canonical)
            stale = self.operation("apply", "ok")
            self.assertNotIn("Права восстановлены", stale)
            self.assertEqual(cli(database.INSPECT), canonical)
            self.assertFalse(list(directory.glob("*.json")))
            self.assertEqual(revoke(), prior)
            self.assertEqual(self.operation("review"), plan)
            result = self.operation("apply", "ok")
            self.assertIn("Права восстановлены", result)
            self.assertEqual(cli(database.INSPECT), canonical)
            report = self.operation("readback")
            self.assertIn(f"Недостающих прав 0 из {prior['expected']}", report)
            self.assertIn("подтвердил завершение", report)
            self.prepare("postgres", "ALTER ROLE control_plane_migrator NOLOGIN;")
            cli(database.INSPECT, False)
            denied = self.operation("review")
            self.assertTrue(self.button("apply").instate(("disabled",)))
            self.assertNotIn(prior["target"][:16], denied)
            self.assertTrue(password not in plan + stale + result + report + denied + preview)

        with patch.object(database, "build", lambda service, dest: shutil.copy("/fixture/cli", dest)):
            self.open_tool("Базы данных и права копии…", "offline", "/tmp/absent", inspect, tab="Выпуск")

    def run_policy(self):
        import portable_backup_run as run

        create = self.case == "create"
        self.actions = run.ACTIONS
        directory = Path("/tmp/receipts")
        directory.mkdir(mode=0o700)
        step = run.BACKUP if create else "retain-reviewed"
        command = "inspect-backup-policy" if create else "inspect-retention"
        credentials = REPOSITORY
        extra = dict(BACKUP_CONTROLLER_RETENTION_MINIMUM_AGE="720h", BACKUP_CONTROLLER_RETENTION_KEEP="1")
        older = "20251104T100203Z-" + "c"*16
        if create:
            self.postgres()
            credentials = REPOSITORY.with_name("credentials.json")
            source = dict(name="control-plane", host="127.0.0.1", port=5432, database="postgres",
                          user="fixture", password=PRIVATE, tlsMode="verify-full", tlsServerName="127.0.0.1",
                          caFile="/etc/ssl/certs/ca-certificates.crt", schemaKind="declared", declaredSchemaVersion="v1")
            destination = json.loads(REPOSITORY.read_bytes())["destination"]
            store = dict(destination, name="service", bucket="fixture-source", prefix="empty")
            credentials.write_bytes(encode(dict(schemaVersion=1, databases=[source], objectStores=[store],
                                                destination=destination)))
            credentials.chmod(0o400)
            extra["BACKUP_CONTROLLER_CREDENTIALS_FILE"] = str(credentials)
            self.server.source = True
        else:
            # Вторая копия старше защищённой точки. Модель выдаёт отдельные версии
            # и проверяет точный идентификатор при удалении каждой из них.
            self.server.objects.update(documents(backup=older, when=WHEN.replace("2026", "2025")))
        initial = self.server.objects.copy()
        review = self.console(command, extra=extra)
        self.assertEqual(review["delete"], [] if create else [older])
        self.assertEqual(review["remaining"], 2 if create else 1)
        self.assertEqual(review["databases"], ["control-plane"] if create else [])
        self.assertEqual(review["stores"], ["service"] if create else [])
        approved = dict(extra, BACKUP_CONTROLLER_REVIEWED_RETENTION_SHA256=review["digest"])
        result = self.console(step, extra=approved)
        self.assertEqual(result["digest"], review["digest"])
        expected = self.policy_result(initial, result["backupId"])
        self.server.objects = initial.copy()

        def run_window():
            from tkinter import Text
            self.fill("Операция", run.STEPS[step])
            self.fill("Личный журнал (0700)", directory)
            self.fill("Среда", "Стенд")
            self.fill("SHA-256 выпуска", REVISION)
            self.fill("Префикс копий", PREFIX)
            self.fill(credentials.name, credentials)
            self.fill("Сохранить копий", "1")
            self.server.denied = True
            self.console(command, ok=False, extra=extra)
            denied = self.operation("review")
            self.assertNotIn(review["digest"], denied)
            self.assertNotIn(PRIVATE, denied)
            self.assertTrue(self.button("apply").instate(("disabled",)))
            self.server.denied = False
            plan = self.operation("review")
            self.assertIn(review["digest"], plan)
            self.assertNotIn(PRIVATE, plan)
            preview = next(w for w in descendants(self.frame) if isinstance(w, Text)).get("1.0", "end").strip()
            self.assertEqual(preview.splitlines(), ["База · control-plane", "Хранилище · service"] if create
                             else ["Удаление · " + older])
            self.server.calls.clear()
            self.operation("apply", "cancel")
            self.assertFalse(self.server.calls or list(directory.iterdir()))
            status = self.operation("apply", "ok")
            self.assertIn("Правила хранения проверены", status)
            self.assertNotIn(PRIVATE, status)
            stored = json.loads(next(directory.glob("*.result.json")).read_bytes())
            self.assertEqual(expected, self.policy_result(initial, stored["backupId"]))
            self.server.calls.clear()
            receipt = self.operation("receipt")
            self.assertIn(stored["backupId"] or run.STEPS[step], receipt)
            self.assertFalse(self.server.calls)

        self.open_tool("Копирование и хранение в S3…", "offline", "/tmp/absent", run_window, tab="Цели пробы")

    def policy_result(self, initial, identifier):
        self.assertNotIn(LOCK, self.server.objects)
        self.assertTrue(all(self.server.objects.get(key) == value for key, value in initial.items()
                            if key.startswith(BASE)))
        if self.case == "retention":
            self.assertEqual(identifier, "")
            self.assertEqual(set(self.server.objects), set(documents()))
            return sorted(self.server.objects)
        self.assertRegex(identifier, panel.targets.BACKUP)
        added = self.server.objects.keys() - initial.keys()
        base = f"{PREFIX}/backups/{identifier}/"
        self.assertTrue(all(key.startswith(base) for key in added))
        manifest = json.loads(self.server.objects[base + "manifest.json"][1])
        proof = json.loads(self.server.objects[base + "verification.json"][1])
        self.assertEqual(proof["backupId"], identifier)
        self.assertEqual(proof["manifest"], self.server.objects[base + "manifest.json"][0])
        self.assertEqual(manifest["databaseCount"], 1)
        self.assertEqual(manifest["platformObjectCount"], 0)
        return (sorted(key.removeprefix(base) for key in added), proof["objectCount"],
                [(row["name"], row["schemaVersion"]) for row in manifest["databases"]])

    def exercise(self, root, tabs, pages):
        from tkinter import ttk

        recovery = pages["Цели пробы"]
        tabs.select(recovery)
        root.update()
        entry = next(w for w in descendants(recovery) if isinstance(w, ttk.Combobox))
        entry.set("Стенд")
        self.target = TARGET
        if self.case in ("targets", "preflight", "cleanup"):
            self.setup_targets()
            self.frame = recovery
            self.fill("Цели · targets.json", TARGETS)
            self.fill("Допуск · approval.json", PROOF)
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
        for row, value in ((1, REPOSITORY), (2, PREFIX), (3, REVISION), (5, "rehearsal"), (6, "approval"), (7, self.target)):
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
        if self.case == "verify":
            self.verify_candidate(pin)
            return
        if self.case in ("targets", "preflight", "cleanup"):
            self.check_targets()
            return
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
            if case.case == "database":
                case.run_database()
            elif case.case == "acl":
                case.run_acl()
            elif case.case in ("retention", "create"):
                case.run_policy()
            else:
                case.in_desktop(case.exercise)
    finally:
        case.doCleanups()
    print("PASS")
