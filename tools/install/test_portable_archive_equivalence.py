"""Два снимка одной базы через консоль и Tk, затем независимое восстановление в две пустые базы."""

from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import os
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import patch

import portable_backup as backup
from test_portable_gui import NetworkTools


def uid(index):
    return f"10000000-0000-4000-8000-{index:012d}"


# Граница имитации — чтение метаданных Kubernetes и переход из Pod на приватный сокет.
# Нельзя выполнить произвольную команду или выбрать другой источник.
CLIENT = """
import json
import os
from pathlib import Path
import sys

root = Path(__file__).parent.parent
a = sys.argv[1:]
def check(ok):
    if not ok:
        raise SystemExit(2)

def uid(index):
    return f"10000000-0000-4000-8000-{index:012d}"

check(a[0] == "--kubeconfig" and Path(a[1]).read_bytes() == (root / "expected").read_bytes())
check(a[2:4] == ["--context", "k3d-kodex"] and a[4] in {
    "--request-timeout=12s", "--request-timeout=15s", "--request-timeout=30s", "--request-timeout=600s"})
a = a[5:]
if a == ["config", "view", "--minify", "--flatten", "--raw", "-o", "json"]:
    print(Path(sys.argv[2]).read_text(), end="")
    sys.exit(0)
if a[:2] == ["-n", "kodex-system"]:
    a = a[2:]
if a[0] == "exec":
    check(a[:8] == ["exec", "kodex-postgresql-0", "-c", "postgresql", "--", "env", "-i",
                    "PATH=/usr/local/bin:/usr/bin:/bin"])
    check(a[9:14] == ["--host=/var/run/postgresql", "--port=5432", "--username=postgres",
                       "--dbname=control_plane", "--no-password"])
    if (root / "deny").exists():
        print("private-diagnostic", file=sys.stderr)
        sys.exit(1)
    if a[8] == "psql" and (root / "rotate").exists():
        # После опознания источника оператор заменяет свой файл подключения.
        (root / "config").write_text("{}")
    if a[8] == "pg_dump":
        check(a[14:] == ["--format=custom"])
        with (root / "dumps").open("a") as out:
            print("dump", file=out)
    else:
        check(a[8] == "psql" and a[14:-1] == ["-X", "-A", "-t", "-v", "ON_ERROR_STOP=1", "-c"])
        check(a[-1].startswith("SELECT pg_catalog.json_build_object(") and ";" not in a[-1])
    tool = (root / "bin" / a[8]).resolve()
    os.execve(tool, [str(tool), "--host=" + str(root / "socket"), *a[10:]],
              {key: os.environ[key] for key in ("HOME", "LD_LIBRARY_PATH") if key in os.environ})
check(a[0] == "get" and a[-2:] == ["-o", "json"])
resource = "/".join(a[1:-2])
if resource in ("namespace/kube-system", "namespace/kodex-system"):
    name = resource.split("/")[1]
    index = 2 if name == "kodex-system" else (5 if (root / "drift").exists() else 1)
    doc = dict(kind="Namespace", apiVersion="v1", metadata=dict(name=name, uid=uid(index)))
elif resource in ("statefulset.apps/kodex-postgresql", "statefulset/kodex-postgresql"):
    doc = dict(kind="StatefulSet", metadata=dict(namespace="kodex-system", name="kodex-postgresql", uid=uid(3)),
               spec=dict(replicas=1), status=dict(readyReplicas=1))
elif resource == "pods":
    doc = dict(items=[dict(metadata=dict(name="kodex-postgresql-0", uid=uid(4),
                          ownerReferences=[dict(kind="StatefulSet", controller=True, uid=uid(3))]),
                          status=dict(phase="Running", containerStatuses=[dict(name="postgresql", ready=True,
                                      containerID="fixture", imageID="postgresql", restartCount=0)]))])
else:
    sys.exit(2)
print(json.dumps(doc))
"""


class LocalDatabase:
    """Изолированная база без сетевого слушателя для сравнений разных профилей."""

    def pg_tool(self, name, *args):
        process = subprocess.run([self.pg / name, *args], env=self.env, stdin=subprocess.DEVNULL,
                                 capture_output=True, timeout=30)
        self.assertEqual(process.returncode, 0, name)
        return process.stdout.decode().strip()

    def start_db(self):
        self.assertRegex(self.pg_tool("postgres", "--version"), r"PostgreSQL\) 18\.")
        data = self.root / "pgdata"
        self.pg_tool("initdb", "-D", data, "-U", "postgres", "--no-sync", "--auth-host=reject",
                     "--auth-local=trust", "--locale=C", "--encoding=UTF8")
        self.server = subprocess.Popen([self.pg / "postgres", "-D", data, "-k", self.sock, "-p", "5432",
                                        "-c", "listen_addresses=", "-c", "shared_buffers=16MB", "-c", "max_connections=12"],
                                       stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                                       env=self.env)
        self.addCleanup(self.stop_db)
        self.connection = ["-h", self.sock, "-p", "5432", "-U", "postgres"]
        deadline = time.monotonic() + 15
        while True:
            self.assertIsNone(self.server.poll())
            self.assertLess(time.monotonic(), deadline)
            ready = subprocess.run([self.pg / "pg_isready", *self.connection, "-d", "postgres"], env=self.env,
                                   stdin=subprocess.DEVNULL, capture_output=True, timeout=5)
            if ready.returncode == 0:
                break
            time.sleep(0.05)
        self.assertEqual(self.sql("postgres", "SHOW listen_addresses"), "")

    def stop_db(self):
        self.server.send_signal(signal.SIGINT)
        try:
            self.server.wait(timeout=10)
        except subprocess.TimeoutExpired:
            self.server.kill()
            self.server.wait(timeout=5)
            raise

    def sql(self, database, query):
        return self.pg_tool("psql", *self.connection, "-XAt", "-d", database, "-v", "ON_ERROR_STOP=1", "-c", query)


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class ArchiveEquivalence(LocalDatabase, NetworkTools, unittest.TestCase):
    actions = backup.ACTIONS
    verified = "Архив и квитанция совпадают. Восстановление не выполнялось."

    def setUp(self):
        if not shutil.which("postgres"):
            self.skipTest("PostgreSQL 18 required on PATH")
        self.pg = Path(shutil.which("postgres")).resolve().parent
        home = tempfile.TemporaryDirectory()
        self.addCleanup(home.cleanup)
        self.root = Path(home.name)
        self.gui, self.cli, self.tools, self.sock = (self.root / name for name in ("gui", "cli", "bin", "socket"))
        for folder in (self.gui, self.cli, self.tools, self.sock):
            folder.mkdir(mode=0o700)
        for name in ("psql", "pg_dump", "pg_restore"):
            (self.tools / name).symlink_to(self.pg / name)
        (self.tools / "node").symlink_to(shutil.which("node"))
        client = self.tools / "kubectl"
        client.write_text(f"#!{sys.executable} -I\n" + CLIENT)
        client.chmod(0o700)
        self.config = self.root / "config"
        self.config.write_text(json.dumps({
            "current-context": "k3d-kodex",
            "contexts": [{"name": "k3d-kodex", "context": {"cluster": "fixture", "user": "local"}}],
            "clusters": [{"name": "fixture", "cluster": {"server": "https://fixture.invalid"}}],
            "users": [{"name": "local", "user": {"token": "private-fixture"}}],
        }))
        (self.root / "expected").write_bytes(self.config.read_bytes())
        self.config.chmod(0o600)
        self.env = {k: os.environ[k] for k in ("LANG", "LD_LIBRARY_PATH") if k in os.environ}
        self.env.update(PATH=str(self.tools), HOME=home.name, KUBECONFIG="/dev/null")
        self.enterContext(patch.dict(os.environ, self.env | {k: os.environ[k] for k in ("DISPLAY", "XAUTHORITY")
                                                             if k in os.environ}, clear=True))
        self.start_db()
        self.sql("postgres", "CREATE DATABASE control_plane")
        self.sql("control_plane", """
            CREATE SCHEMA control_plane;
            CREATE TABLE control_plane.runs(id integer PRIMARY KEY, detail text);
            CREATE TABLE control_plane.artifact_heads(run_id integer REFERENCES control_plane.runs);
            INSERT INTO control_plane.runs VALUES (17, 'private-row'), (18, 'another-row');
            INSERT INTO control_plane.artifact_heads VALUES (17), (18);
        """)

    def console(self, failure=None):
        cmd = ["node", backup.wizard.ROOT / "tools/deploy/control-plane-pre-migration-backup.mjs",
               "--context", "k3d-kodex", "--kubeconfig", self.config, "--cluster-uid", uid(1),
               "--namespace-uid", uid(2), "--output-directory", self.cli]
        result = subprocess.run(cmd, env=self.env, stdin=subprocess.DEVNULL, capture_output=True, timeout=30)
        self.assertNotIn(b"private-", result.stdout + result.stderr)
        if failure:
            self.assertEqual(result.returncode, 1)
            self.assertEqual(result.stderr.decode().strip(), "Control-plane backup failed: " + failure)
            self.assertEqual(list(self.cli.iterdir()), [])
            return
        self.assertEqual(result.returncode, 0, result.stderr)
        return json.loads(result.stdout)

    def open(self, root, tabs, pages):
        from tkinter import ttk

        self.window = root
        self.frame = pages["Установка"]
        tabs.select(self.frame)
        root.update()
        self.fill("Рабочий каталог (0700)", self.gui)
        self.fill("Контекст Kubernetes", "k3d-kodex")
        self.fill("Kubeconfig (0600)", self.config)
        self.frame = pages["Копия базы"]
        tabs.select(self.frame)
        root.update()
        self.summary, self.status = [w for w in tabs.master.winfo_children() if isinstance(w, ttk.Label)][-2:]

    def invoke(self, action, confirm=None, receipt=None):
        button = self.button(action)
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)), action)
        with patch("tkinter.filedialog.askopenfilename", return_value=str(receipt)) as files, \
                patch("tkinter.messagebox.askokcancel", return_value=bool(confirm)) as dialog:
            button.invoke()
            self.assertEqual(files.call_count, int(receipt is not None))
            self.assertEqual(dialog.call_count, int(confirm is not None))
            if confirm is not None:
                self.assertEqual(dialog.call_args.kwargs["default"], "cancel")
                for target in (str(self.gui), uid(1), uid(3)):
                    self.assertIn(target, dialog.call_args.args[1])
                if not confirm:
                    return
            self.assertTrue(self.button("backup-plan").instate(("disabled",)))
            deadline = time.monotonic() + 30
            while self.button("backup-plan").instate(("disabled",)):
                self.assertLess(time.monotonic(), deadline)
                self.assertIn(self.actions[action], self.status.cget("text"))
                self.window.update()
                time.sleep(0.01)
            self.assertNotIn("private-", self.summary.cget("text") + self.status.cget("text"))
            return self.status.cget("text")

    def snapshot(self, root, tabs, pages):
        self.open(root, tabs, pages)
        self.assertTrue(self.button("backup-create").instate(("disabled",)))
        self.assertIn("Проверьте источник", self.invoke("backup-plan"))
        self.invoke("backup-create", False)
        for marker, reason, message in (
            ("drift", "BACKUP_TARGET_CHANGED", "Источник копии изменился"),
            ("deny", "BACKUP_KUBERNETES_READ_FAILED", "Проверьте доступ"),
        ):
            flag = self.root / marker
            flag.touch()
            self.console(reason)
            self.assertIn(message, self.invoke("backup-create", True))
            self.assertTrue(self.button("backup-create").instate(("disabled",)))
            self.assertFalse(list(self.gui.glob("cp-pre-migration-*")))
            self.assertFalse((self.root / "dumps").exists())
            flag.unlink()
            self.assertIn("Проверьте источник", self.invoke("backup-plan"))
        self.first = self.console()
        self.assertEqual(self.invoke("backup-create", True), self.verified)
        self.assertTrue(self.button("backup-create").instate(("disabled",)))
        self.assertTrue(self.button("backup-trial").instate(("!disabled",)))
        self.receipt, = self.gui.glob("cp-pre-migration-*/receipt.json")
        self.second = json.loads(self.receipt.read_bytes())
        self.assertIn(self.second["sha256"], self.summary.cget("text"))

    def readback(self, root, tabs, pages):
        self.open(root, tabs, pages)
        self.assertEqual(self.invoke("backup-verify", receipt=self.receipt), self.verified)
        self.assertIn(self.second["sha256"], self.summary.cget("text"))
        self.assertTrue(self.button("backup-trial").instate(("!disabled",)))
        archive = Path(self.second["path"])
        data = archive.read_bytes()
        archive.write_bytes(data[:-1] + bytes([data[-1] ^ 1]))
        self.assertIn("целостность архива", self.invoke("backup-verify", receipt=self.receipt))
        self.assertEqual(self.summary.cget("text"), "")
        self.assertTrue(self.button("backup-trial").instate(("disabled",)))

    def test_connection_refused(self):
        value = json.loads(self.config.read_bytes())
        value["users"][0]["user"] = {"exec": {"command": "fixture.invalid"}}
        self.config.write_text(json.dumps(value))
        (self.root / "expected").write_bytes(self.config.read_bytes())
        self.console("PORTABLE_KUBERNETES_CONNECTION_REJECTED")

        def refuse(root, tabs, pages):
            self.open(root, tabs, pages)
            self.assertIn("Внешние обработчики входа", self.invoke("backup-plan"))
            self.assertTrue(self.button("backup-create").instate(("disabled",)))

        self.in_desktop(refuse)
        self.assertFalse((self.root / "dumps").exists())

    def test_changed_connection(self):
        (self.root / "rotate").touch()
        receipt = self.console()
        self.assertEqual(self.config.read_text(), "{}")
        self.assertEqual(receipt["status"], "PASS")
        self.assertEqual((self.root / "dumps").read_text().splitlines(), ["dump"])

    def test_concurrent_commit(self):
        """Приостановить реальный pg_dump на посторонней таблице после фиксации снимка."""
        self.sql("control_plane", "CREATE TABLE control_plane.hold (id integer)")
        with ThreadPoolExecutor(max_workers=1) as work:
            with subprocess.Popen([self.pg / "psql", *self.connection, "-XqAt", "-d", "control_plane",
                                   "-v", "ON_ERROR_STOP=1"], env=self.env, stdin=subprocess.PIPE,
                                  stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True) as blocker:
                try:
                    blocker.stdin.write("BEGIN; LOCK TABLE control_plane.hold IN ACCESS EXCLUSIVE MODE; SELECT 1;\n")
                    blocker.stdin.flush()
                    self.assertEqual(blocker.stdout.readline().strip(), "1")
                    future = work.submit(self.console)
                    deadline = time.monotonic() + 15
                    while self.sql("control_plane", "SELECT count(*) FROM pg_stat_activity WHERE "
                                   "application_name = 'pg_dump' AND wait_event_type = 'Lock'") != "1":
                        if future.done():
                            future.result()
                            self.fail("dump bypassed the lock")
                        self.assertLess(time.monotonic(), deadline)
                        time.sleep(0.1)
                    self.sql("control_plane", "BEGIN; SET LOCAL statement_timeout = '2s'; "
                             "INSERT INTO control_plane.runs VALUES (19, 'later'); "
                             "INSERT INTO control_plane.artifact_heads VALUES (19); COMMIT")
                    self.assertEqual(self.counts("control_plane"), "3|3")
                finally:
                    blocker.stdin.close()
                    blocker.wait(timeout=5)
            receipt = future.result()
        self.sql("postgres", "CREATE DATABASE earlier")
        self.pg_tool("pg_restore", *self.connection, "--exit-on-error", "-d", "earlier", receipt["path"])
        self.assertEqual(self.counts("earlier"), "2|2")
        self.assertEqual(self.counts("control_plane"), "3|3")

    def counts(self, database):
        return self.sql(database, "SELECT (SELECT count(*) FROM control_plane.runs), "
                        "(SELECT count(*) FROM control_plane.artifact_heads)")

    def test_backup(self):
        self.in_desktop(self.snapshot)
        keys = ("status", "scope", "restore", "clusterUID", "namespaceUID", "context", "backend",
                "statefulSetUID", "podName", "podUID", "containerID", "imageID", "restarts")
        self.assertEqual({k: self.first[k] for k in keys}, {k: self.second[k] for k in keys})
        self.assertEqual(self.first["restore"], "NOT RUN")
        self.assertEqual(self.first["backend"]["database"], "control_plane")
        for parent, result, database in ((self.cli, self.first, "cli_copy"), (self.gui, self.second, "gui_copy")):
            receipt, = parent.glob("cp-pre-migration-*/receipt.json")
            archive = receipt.parent / "control-plane.dump"
            self.assertEqual(json.loads(receipt.read_bytes()), result)
            self.assertNotIn(b"private-", receipt.read_bytes())
            self.assertEqual(result["path"], str(archive))
            self.assertEqual(receipt.parent.stat().st_mode & 0o777, 0o700)
            for path in (receipt, archive):
                self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            self.assertEqual(hashlib.sha256(archive.read_bytes()).hexdigest(), result["sha256"])
            self.sql("postgres", "CREATE DATABASE " + database)
            self.pg_tool("pg_restore", *self.connection, "--exit-on-error", "-d", database, archive)
            rows = self.sql(database, "SELECT id, detail FROM control_plane.runs JOIN control_plane.artifact_heads "
                            "ON run_id = id ORDER BY id")
            self.assertEqual(rows, "17|private-row\n18|another-row")
        self.in_desktop(self.readback)
        self.assertEqual((self.root / "dumps").read_text().splitlines(), ["dump", "dump"])
