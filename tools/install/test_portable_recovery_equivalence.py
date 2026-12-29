"""Сравнение шагов CLI с окнами пробы. В Bubblewrap работает только модель API Kubernetes."""

import base64
from datetime import datetime, timedelta, timezone
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import portable_backup_run as run
import portable_drill as panel
import test_portable_catalog_equivalence as catalog
from test_portable_gui import descendants
from test_portable_observations_equivalence import BASE, CONFIG, ObservationSandbox


ROOT = panel.wizard.ROOT
SOURCE = "deploy/k8s/base/platform-state/"
CLUSTER = "eecf7cd0-b13d-4782-941d-81327283ba08"
TARGET = "kodex-qa-restore-fixture"
JOB_UID = "10000000-0000-4000-8000-000000000008"
PREFIX = "qa-1830-fixture"
REVISION = "sha256:" + "d" * 64
PROJECTION = Path("/var/run/secrets/kodex/backup-controller/restore")

# Этот клиент не умеет исполнять переданную команду и читает только данные текущей пробы.
CLIENT = r'''#!/usr/bin/python3 -IS
import base64, json, os, sys
from pathlib import Path
root = Path(__file__).parent
config = Path("/home/s/.kube/config")
mode = (root / "mode").read_text()
a = sys.argv[1:]


def check(ok):
    if not ok:
        (root / "unexpected").touch()
        sys.exit(1)


def emit(value):
    print(json.dumps(value))
    sys.exit(0)


def verify(path):
    check(path.read_bytes() == config.read_bytes())
    check(path.stat().st_mode & 0o777 == 0o600)


def read(name):
    return json.loads((root / name).read_bytes())


namespaces = read("namespaces")
if a[0] == "--kubeconfig":
    verify(Path(a[1]))
    check(a[2:4] == ["--context", "k3d-kodex"] and a[4] in ("--request-timeout=12s", "--request-timeout=10s"))
    a = a[5:]
    if a == ["config", "view", "--minify", "--flatten", "--raw", "-o", "json"]:
        sys.stdout.buffer.write(config.read_bytes())
        sys.exit(0)
    check(a[-3:] == ["--ignore-not-found", "-o", "json"])
    if a[:2] == ["get", "namespace"]:
        emit(namespaces[a[2]])
    check(a[:3] == ["-n", "kodex-qa-restore-fixture", "get"])
    if a[3:5] == ["secret", "backup-controller-restore-approval"]:
        doc = read("grant")
        if mode == "changed":
            (root / "changed").touch()
            doc["metadata"]["resourceVersion"] = "51"
        emit(doc)
    check(a[3] == "job")
    pre = read("preflight")
    if a[4] == pre["metadata"]["name"]:
        emit(pre)
    check(a[4] == read("expected")["metadata"]["name"])
    if not (root / "submitted").exists():
        sys.exit(0)
    doc = read("submitted")
    if mode == "replace":
        (root / "replaced").touch()
        doc["metadata"]["uid"] = "10000000-0000-4000-8000-000000000009"
    doc["spec"].update(completions=1, parallelism=1, suspend=False, completionMode="NonIndexed")
    if mode == "parallel":
        (root / "parallel").touch()
        doc["spec"]["parallelism"] = 2
    doc["status"] = pre["status"] if (root / "completed").exists() else dict(active=1)
    emit(doc)

verify(Path(os.environ["KUBECONFIG"]))
check(a[:2] == ["--context", "k3d-kodex"])
if a[2] == "--request-timeout=12s":
    check(a[3:] == ["create", "-f", "-", "-o", "json"])
    doc = json.load(sys.stdin)
    if doc["kind"] == "SelfSubjectAccessReview":
        attrs = doc["spec"]["resourceAttributes"]
        check(attrs["namespace"] == "kodex-qa-restore-fixture")
        check(attrs["resource"] in ("secrets", "jobs"))
        if mode == "overpowered" and attrs["resource"] == "secrets":
            (root / "overpowered").touch()
        doc["status"] = dict(allowed=attrs["resource"] == "jobs" or mode == "overpowered")
        emit(doc)
    check(doc["kind"] == "Job" and mode == "normal")
    doc["metadata"]["uid"] = "10000000-0000-4000-8000-000000000008"
    with (root / "submitted").open("x") as stream:
        json.dump(doc, stream)
    emit(doc)

check(a[2] == "--request-timeout=20s")
a = a[3:]
if a == ["get", "namespace", "kodex-system", "-o", "jsonpath={.metadata.labels}"]:
    emit(namespaces["kodex-system"]["metadata"]["labels"])
if (root / "reader-target").exists():
    target = (root / "reader-target").read_text()
    check(target in ("reader-cli", "reader-gui"))
    state = root / target
    name = "qa-reader-fixture"
    namespace = "kodex-system"
    selectors = ["-n", namespace, "get"]
    resources = {"secret": "Secret", "configmap": "ConfigMap", "job": "Job", "pod": "Pod"}
    uids = {kind: "20000000-0000-4000-8000-00000000000" + str(i)
            for i, kind in enumerate(resources.values(), 1)}
    labels = read("plan")["labels"]
    values = {"admin-password": "a" * 64, "kodex_backup_reader": "b" * 64}

    def trace(*action):
        with (state / "actions").open("a") as stream:
            print(*action, file=stream)

    if a[0] == "create":
        doc = json.load(sys.stdin)
        kind = doc["kind"]
        check(kind in ("Secret", "ConfigMap", "Job"))
        check(doc["metadata"] == dict(namespace=namespace, name=name, labels=labels))
        if a == ["create", "--dry-run=server", "-f", "-", "-o", "name"]:
            check(kind == "Job")
            trace("dry-run", kind)
            (state / "preview").write_text(json.dumps(doc))
            print("job.batch/" + name)
            sys.exit(0)
        check(a == ["create", "-f", "-", "-o", "jsonpath={.metadata.uid}"])
        if kind == "Secret":
            check(doc["immutable"] is True and doc["type"] == "Opaque")
            check(doc.pop("data") == {k: base64.b64encode(v.encode()).decode() for k, v in values.items()})
        elif kind == "ConfigMap":
            check(doc["immutable"] is True and list(doc["data"]) == ["reconcile.sh"])
        else:
            check(doc == read(target + "/preview"))
        trace("create", kind)
        with (state / kind).open("x") as stream:
            json.dump(doc, stream)
        sys.stdout.write(uids[kind])
        sys.exit(0)
    if a == selectors + ["pods", "-l", "app.kubernetes.io/name=backup-controller", "-o",
                         r'jsonpath={range .items[*]}{.status.phase}{"\n"}{end}']:
        trace("check-consumers")
        print("Succeeded")
        sys.exit(0)
    if a == selectors + ["pods", "-l", "batch.kubernetes.io/controller-uid=" + uids["Job"], "-o", "json"]:
        trace("check-owner")
        meta = dict(uid=uids["Pod"], namespace=namespace, labels=labels, name=name + "-pod",
                    ownerReferences=[dict(kind="Job", uid=uids["Job"], controller=True)])
        emit({"items": [dict(metadata=meta, status=dict(phase="Succeeded"))]})
    if a == ["-n", namespace, "logs", "pod/" + name + "-pod", "-c", "reconcile", "--tail=20"]:
        trace("read-logs")
        print("PostgreSQL backup reader reconciliation verified")
        sys.exit(0)
    if a[:3] == selectors and a[3] == "secret" and a[5] == "-o" and a[6].startswith("jsonpath={.data."):
        key = a[6][len("jsonpath={.data."):-1]
        check(a[6] == "jsonpath={.data." + key + "}" and len(a) == 7)
        trace("read-key", a[4], key)
        if a[4] == name:
            check((state / "Secret").exists() and key in values)
            value = values[key]
        elif (a[4], key) == ("kodex-postgresql-bootstrap", "password"):
            value = values["admin-password"]
        else:
            check((a[4], key) == ("kodex-postgresql-runtime-credentials", "kodex_backup_reader"))
            value = values[key] + "\n"
        sys.stdout.write(base64.b64encode(value.encode()).decode())
        sys.exit(0)
    if a[:3] == selectors and a[4] in (name, name + "-pod"):
        kind = resources[a[3].lower()]
        check(a[4] == (name + "-pod" if kind == "Pod" else name))
        if a[5:] == ["--ignore-not-found", "-o", "jsonpath={.metadata.uid}"]:
            if (state / kind).exists():
                sys.stdout.write(uids[kind])
            sys.exit(0)
        doc = read(target + "/" + ("Job" if kind == "Pod" else kind))
        if a[5:] == ["-o", "jsonpath={.metadata.labels}"]:
            emit(doc["metadata"]["labels"])
        if a[5:] == ["-o", 'jsonpath={.metadata.uid}{"|"}{.metadata.resourceVersion}']:
            sys.stdout.write(uids[kind] + "|42")
            sys.exit(0)
        if kind == "ConfigMap":
            check(a[5:] == ["-o", r"jsonpath={.data.reconcile\.sh}"])
            sys.stdout.write(doc["data"]["reconcile.sh"])
            sys.exit(0)
        check(kind == "Job" and a[5:] == ["-o", "json"])
        doc["metadata"]["uid"] = uids[kind]
        doc["spec"].update(completions=1, parallelism=1, suspend=False, completionMode="NonIndexed")
        doc["status"] = dict(succeeded=1)
        if mode == "retry":
            trace("retry-drift")
            doc["spec"]["backoffLimit"] = 1
        emit(doc)
check(a[0] == "-n" and a[2] == "get" and a[5:] == ["-o", 'jsonpath={.metadata.uid}{"|"}{.metadata.resourceVersion}'])
if a[3] == "namespace":
    check(a[1] == a[4])
    uid = namespaces[a[1]]["metadata"]["uid"]
else:
    check(a[1] == "kodex-system")
    index = [("statefulset", "kodex-postgresql"), ("secret", "kodex-postgresql-runtime-credentials"),
             ("secret", "kodex-postgresql-bootstrap"), ("configmap", "backup-controller-postgresql-ca")].index(tuple(a[3:5]))
    uid = "10000000-0000-4000-8000-00000000000" + str(index + 1)
    if mode == "denied" and index == 1:
        (root / "denied").touch()
        sys.exit(1)
    if mode == "changed" and index == 1:
        (root / "changed").touch()
        sys.stdout.write(uid + "|31")
        sys.exit(0)
sys.stdout.write(uid + "|30")
'''


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class RecoveryEquivalence(ObservationSandbox, unittest.TestCase):
    def isolated(self, case, files):
        yq = shutil.which("yq")
        self.assertIsNotNone(yq, "yq required")
        mounts = ["--ro-bind", yq, BASE / "yq"]
        for name in files:
            path = ROOT / name
            self.assertTrue(path.is_file() and path.resolve() == path)
            mounts.extend(("--ro-bind", path, Path("/src") / name))
        if case == "reader":
            return self.sandbox(__file__, case, CLIENT, mounts)
        # Утилиты и адреса пробы доступны только в изоляции. Внешний
        # kubectl не монтируется, файловая система целей живёт в tmpfs.
        with tempfile.TemporaryDirectory() as work:
            local = Path(work)
            catalog.panel.targets.build_controller(local / "controller")
            hosts = "127.0.0.1 localhost " + catalog.SERVICE + " " + " ".join(catalog.DATABASE_HOSTS)
            (local / "hosts").write_text(hosts + "\n")
            (local / "passwd").write_text(f"fixture:x:{os.getuid()}:{os.getgid()}::/tmp:/bin/sh\n")
            mounts.extend(("--ro-bind", local / "hosts", "/etc/hosts", "--ro-bind", local / "passwd", "/etc/passwd",
                           "--tmpfs", "/etc/ssl", "--tmpfs", "/var", "--tmpfs", "/work",
                           "--ro-bind", local / "controller", catalog.BINARY))
            root = Path(shutil.which("initdb") or "/usr/lib/postgresql/18/bin/initdb").resolve().parents[4]
            self.assertTrue((root / "lib/postgresql/18/bin/initdb").is_file(), "PostgreSQL 18 required")
            if root != Path("/usr"):
                for item in ("lib/postgresql/18", "share/postgresql"):
                    mounts.extend(("--ro-bind", root / item, "/pg/usr/" + item))
                if (root.parent / "libs").is_dir():
                    for lib in ("libicudata.so.76", "libicui18n.so.76", "libicuuc.so.76", "libxml2.so.2"):
                        mounts.extend(("--ro-bind", root.parent / "libs" / lib, "/pg/libs/" + lib))
            self.sandbox(__file__, case, CLIENT, mounts, timeout=110)

    def test_reader(self):
        self.isolated("reader", [SOURCE + "postgresql/reconcile-runtime-credentials.sh",
                                 SOURCE + "postgresql-runtime-credentials.yaml"])

    def test_restore(self):
        files = [SOURCE + "postgresql/10-bootstrap.sql", SOURCE + "postgresql.yaml",
                 "deploy/k8s/base/backup-controller/restore-drill-job.template.yaml"]
        for service in ("control-plane", "internal-rpc-authority"):
            migrations = ROOT / "services/internal" / service / "cmd/cli/migrations"
            sql = list(migrations.glob("*.sql"))
            self.assertTrue(sql)
            files.extend(path.relative_to(ROOT) for path in sql)
        self.isolated("restore", files)

    def prepare(self):
        self.assertEqual(socket.if_nameindex(), [(1, "lo")])
        self.assertEqual(ROOT, Path("/src"))
        self.assertEqual(Path.cwd(), ROOT)
        self.assertEqual(Path(shutil.which("kubectl")), BASE / "kubectl")
        # В изолированной копии учитываем шаблоны и SQL в проверке чистой ревизии.
        self.cli(["git", "init", "-q"])
        self.cli(["git", "add", "."])
        self.cli(["git", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "Поставка"])
        self.mode("normal")
        self.directory = BASE / "receipts"
        self.directory.mkdir(mode=0o700)
        labels = {"kodex.dev/environment": "staging", "kodex.dev/local-profile": "hot-reload",
                  "app.kubernetes.io/part-of": "kodex"}
        self.namespaces = {name: dict(kind="Namespace", metadata=dict(name=name, uid=uid, labels=labels))
                           for name, uid in (("kube-system", CLUSTER), ("kodex-system", panel.NAMESPACE_UID))}
        self.save("namespaces", self.namespaces)

    def save(self, name, data):
        (BASE / name).write_text(json.dumps(data))

    def window(self, name, drive):
        self.open_tool(name + "…", panel.CONTEXT, CONFIG, drive, tab="Цели пробы")
        self.assertFalse((BASE / "unexpected").exists())

    def reader(self):
        from tkinter import ttk
        self.actions = panel.ACTIONS
        cli = [sys.executable, "-B", ROOT / "tools/dev/scoped_backup_reader.py"]
        output = BASE / "plan"
        create = cli + ["plan", "--run", "fixture", "--output", output]
        result = json.loads(self.cli(create))
        plan = json.loads(output.read_bytes())
        sha = panel.fingerprint(plan)
        self.assertEqual(result, dict(planSHA256=sha, state="PLAN_ONLY"))
        self.assertEqual(plan["clusterUID"], CLUSTER)
        self.assertEqual(plan["reader"]["resourceVersion"], "30")

        def drive():
            self.fill("Шаг", panel.STEPS["reader-plan"])
            self.fill("Личный каталог (0700)", self.directory)
            self.fill(panel.PARAMS["run"][0], "fixture")
            review = self.operation("review")
            self.assertIn(CLUSTER, review)
            self.assertIn(panel.NAMESPACE_UID, review)
            self.operation("apply", "cancel")
            self.assertFalse(list(self.directory.iterdir()))
            self.mode("denied")
            self.cli(create[:-1] + [BASE / "missing"], ok=False)
            self.assertTrue((BASE / "denied").exists())
            self.mode("denied")
            self.safe(self.operation("apply", "ok"))
            self.assertTrue((BASE / "denied").exists())
            self.assertFalse(list(self.directory.glob("*.json")))
            self.mode("normal")
            self.operation("review")
            completed = self.operation("apply", "ok")
            self.assertIn("План сохранён", completed)
            self.assertIn(sha, completed)
            generated, = self.directory.glob("reader-plan-*.json")
            self.assertEqual(generated.stat().st_mode & 0o777, 0o600)
            self.assertTrue(output.read_bytes() == generated.read_bytes(), "reader plan differs")
            self.fill("Шаг", panel.STEPS["reader-apply"])
            self.frame.update_idletasks()
            self.fill(panel.PARAMS["approved-plan-sha"][0], sha)
            table = next(w for w in descendants(self.frame) if isinstance(w, ttk.Treeview))
            button = next(w for w in descendants(self.frame)
                          if isinstance(w, ttk.Button) and w.cget("text") == "Выбрать файл…")
            table.selection_set("plan")
            with patch("tkinter.filedialog.askopenfilename", return_value=str(generated)):
                button.invoke()
            self.assertIn(sha, self.operation("review"))
            self.mode("changed")
            rejection = self.cli(cli + ["apply", "--plan", output, "--approved-plan-sha", sha,
                                        "--output", BASE / "refused"], ok=False)
            self.assertIn("BACKUP_READER_PLAN_CHANGED", rejection)
            (BASE / "changed").unlink()
            report = self.operation("apply", "ok")
            self.safe(report)
            self.assertTrue((BASE / "changed").exists())
            self.assertNotIn("Задание создано", report)
            self.assertFalse(list(self.directory.glob("reader-apply-*.json*")))
            self.reader_result(cli, output, generated, sha, table, button)

        self.window("Проба на отдельном стенде", drive)

    def reader_result(self, cli, plan, generated, sha, table, button):
        # Одинаковые исходные данные в двух независимых моделях кластера.
        # Журнал отклонённого изменения выше остаётся на месте.
        left, right = BASE / "reader-cli", BASE / "reader-gui"
        folder = BASE / "success"
        for path in (left, right, folder):
            path.mkdir(mode=0o700)
        target = BASE / "reader-target"
        proof = BASE / "cli-receipt"
        pins = ["--plan", plan, "--approved-plan-sha", sha]
        apply = cli + ["apply", *pins, "--output", proof]
        readback = cli + ["readback", *pins, "--receipt", proof]
        target.write_text(left.name)
        self.mode("normal")
        self.assertEqual(json.loads(self.cli(apply)), dict(state="JOB_CREATED_NOT_VERIFIED"))
        self.assertIn("BACKUP_READER_ATTEMPT_REQUIRES_READBACK", self.cli(apply, ok=False))
        self.mode("retry")
        self.assertIn("BACKUP_READER_JOB_SPEC_CHANGED", self.cli(readback, ok=False))
        self.mode("normal")
        result = json.loads(self.cli(readback))
        self.assertEqual(result, dict(state="READER_AUTHENTICATION_VERIFIED", planSHA256=sha,
                                     databases=["control_plane", "internal_rpc_authority"],
                                     jobUID="20000000-0000-4000-8000-000000000003",
                                     podUID="20000000-0000-4000-8000-000000000004"))
        self.assertEqual(json.loads(self.cli(readback)), result)

        def step(name, receipt=None):
            self.fill("Шаг", panel.STEPS["reader-" + name])
            self.frame.update_idletasks()
            self.fill("Личный каталог (0700)", folder)
            self.fill(panel.PARAMS["approved-plan-sha"][0], sha)
            for key, path in (("plan", generated), ("receipt", receipt)):
                if path:
                    table.selection_set(key)
                    with patch("tkinter.filedialog.askopenfilename", return_value=str(path)):
                        button.invoke()
            self.assertIn(sha, self.operation("review"))

        target.write_text(right.name)
        step("apply")
        self.operation("apply", "cancel")
        self.assertFalse(list(right.iterdir()))
        report = self.operation("apply", "ok")
        self.assertIn("Задание создано", report)
        self.assertIn("Дождитесь завершения", self.operation("receipt"))
        receipt, = folder.glob("reader-apply-*.json")
        self.assertIn(receipt.name, report)
        for suffix in ("", ".intent", ".secret", ".config", ".job"):
            first, second = (Path(str(path) + suffix) for path in (proof, receipt))
            for path in (first, second):
                self.assertEqual(path.stat().st_mode & 0o777, 0o600)
                self.assertTrue(all(c * 64 not in path.read_text() for c in "ab"))
            self.assertTrue(first.read_bytes() == second.read_bytes(), "reader receipts differ")
        step("apply")
        self.assertNotIn("Задание создано", self.operation("apply", "ok"))
        self.assertIn("Дождитесь завершения", self.operation("receipt"))
        self.mode("retry")
        step("readback", receipt)
        self.assertNotIn("Исполнитель подтвердил", self.operation("apply", "ok"))
        self.assertFalse(list(folder.glob("*.resolution.json")))
        self.mode("normal")
        step("readback", receipt)
        confirmed = self.operation("apply", "ok")
        self.assertIn("Исходная попытка подтверждена", confirmed)
        step("readback", receipt)
        repeated = self.operation("apply", "ok")
        self.assertIn("Исполнитель подтвердил шаг", repeated)
        for report in (confirmed, repeated):
            self.safe(report)
            for detail in (result["jobUID"], result["podUID"], *result["databases"]):
                self.assertIn(detail, report)
        step("apply")
        self.assertIn("подтвердил завершение", self.operation("receipt"))
        self.assertIn(sha, self.operation("review"))
        self.assertIn("Повторный запуск не выполнялся", self.operation("apply", "ok"))
        for item in ("actions", "preview", "Secret", "ConfigMap", "Job"):
            self.assertTrue((left / item).read_bytes() == (right / item).read_bytes(), item)
        self.assertEqual((right / "actions").read_text().splitlines(), [
            "check-consumers", "dry-run Job", "read-key kodex-postgresql-bootstrap password",
            "read-key kodex-postgresql-runtime-credentials kodex_backup_reader", "create Secret",
            "read-key qa-reader-fixture admin-password", "read-key qa-reader-fixture kodex_backup_reader",
            "create ConfigMap", "check-consumers", "create Job", "retry-drift",
            "check-owner", "read-logs", "check-owner", "read-logs"])
        # Отдельно проверяем, что новый путь квитанции не разрешает CLI
        # повторить создание прежней цели или повторно прочитать ключи.
        target.write_text(left.name)
        self.assertIn("TARGET_ALREADY_EXISTS_READBACK_REQUIRED",
                      self.cli(apply[:-1] + [BASE / "second"], ok=False))
        self.assertEqual((left / "actions").read_text(), (right / "actions").read_text() + "check-consumers\n")
        job = json.loads((right / "Job").read_bytes())["spec"]
        self.assertEqual((job["backoffLimit"], job["activeDeadlineSeconds"]), (0, 180))
        pod = job["template"]["spec"]
        self.assertFalse(pod["automountServiceAccountToken"])
        self.assertEqual(pod["serviceAccountName"], "backup-controller")
        container, = pod["containers"]
        self.assertIn(dict(name="KODEX_RUNTIME_CREDENTIAL_SCOPE", value="backup-reader"), container["env"])
        self.assertEqual([item["key"] for volume in pod["volumes"] if "secret" in volume
                          for item in volume["secret"]["items"]], ["kodex_backup_reader", "admin-password"])

    def sql(self, database, query):
        return subprocess.run(["psql", "-XAt", "-v", "ON_ERROR_STOP=1", "-U", "fixture", "-h", "/tmp",
                               "-d", database], input=query, text=True, capture_output=True, check=True,
                              timeout=10).stdout.strip()

    def controller(self, command, env, *, ok=True):
        environment = dict(PATH=os.environ["PATH"], HOME="/tmp", AWS_EC2_METADATA_DISABLED="true", GOMAXPROCS="1")
        result = subprocess.run([catalog.BINARY, command], env={**environment, **env}, stdin=subprocess.DEVNULL,
                                capture_output=True, timeout=20)
        self.assertTrue(catalog.PRIVATE.encode() not in result.stdout + result.stderr)
        self.assertEqual(result.returncode, 0 if ok else 1, command)
        if result.stdout and ok:
            return json.loads(result.stdout)

    def source(self, fixture):
        # Утилиты PostgreSQL работают с единственным сервером на loopback
        # в изоляции. Роль модели Kubernetes остаётся у закрытого клиента.
        self.assertEqual(socket.if_nameindex(), [(1, "lo")])
        self.assertEqual(Path.cwd(), Path("/src"))
        os.environ["PATH"] = f"{BASE}:/pg/usr/lib/postgresql/18/bin:/usr/lib/postgresql/18/bin:/usr/bin:/bin"
        if Path("/pg/libs").is_dir():
            os.environ["LD_LIBRARY_PATH"] = "/pg/libs"
        self.assertEqual(Path(shutil.which("kubectl")), BASE / "kubectl")
        os.chdir("/tmp")
        fixture.case = "create"
        fixture.start_fixture()
        fixture.postgres()
        fixture.setup_targets()
        os.chdir(ROOT)
        fixture.server.objects.clear()
        fixture.server.source = True
        fixture.server.restore_intents = {PREFIX + "/restores/qa-restore-" + suffix + "/intent.json"
                                          for suffix in ("direct", "fixture")}
        self.sql("postgres", "CREATE TABLE checkpoint_row (id int PRIMARY KEY, label text); "
                 "INSERT INTO checkpoint_row VALUES (7, 'before-copy');")
        source = dict(name="control-plane", host="127.0.0.1", port=5432, database="postgres",
                      user="fixture", password=catalog.PRIVATE, tlsMode="verify-full", tlsServerName="127.0.0.1",
                      caFile="/etc/ssl/certs/ca-certificates.crt", schemaKind="declared", declaredSchemaVersion="v1")
        destination = json.loads(catalog.REPOSITORY.read_bytes())["destination"]
        store = dict(destination, name="service", bucket="fixture-source", prefix="empty")
        credentials = catalog.REPOSITORY.with_name("credentials.json")
        credentials.write_bytes(catalog.encode(dict(schemaVersion=1, databases=[source], objectStores=[store],
                                                     destination=destination)))
        credentials.chmod(0o400)
        extra = dict(BACKUP_CONTROLLER_CREDENTIALS_FILE=str(credentials),
                     BACKUP_CONTROLLER_RELEASE_REVISION=REVISION)
        review = fixture.console("inspect-backup-policy", extra=extra)
        result = fixture.console("backup-reviewed", extra=dict(extra, BACKUP_CONTROLLER_REVIEWED_RETENTION_SHA256=review["digest"]))
        self.sql("postgres", "UPDATE checkpoint_row SET label='after-copy';")
        PROJECTION.mkdir(parents=True)
        shutil.copyfile(catalog.REPOSITORY, PROJECTION / "repository.json").chmod(0o400)
        backup = result["backupId"]
        self.repository = dict(DEPLOYMENT_ENVIRONMENT="staging", BACKUP_CONTROLLER_REPOSITORY_PREFIX=PREFIX,
                               BACKUP_CONTROLLER_RELEASE_REVISION=REVISION,
                               BACKUP_CONTROLLER_REPOSITORY_CREDENTIALS_FILE=str(PROJECTION / "repository.json"))
        meta = self.controller("inspect-backup", dict(self.repository, BACKUP_CONTROLLER_BACKUP_ID=backup))
        self.assertEqual(meta["backupId"], backup)
        return backup, catalog.digest((meta["manifestSha256"] + "\n" + meta["manifestVersion"]).encode())

    def targets(self, database):
        target = json.loads(catalog.TARGETS.read_bytes())
        target["databases"][0]["database"] = database
        path = PROJECTION / "targets.json"
        path.unlink(missing_ok=True)
        path.write_bytes(catalog.encode(target))
        path.chmod(0o400)
        return self.controller("fingerprint-targets", self.repository)["targetSetSha256"]

    def restored(self, database, backup, target, suffix):
        proof = self.controller("inspect-restore-drill", dict(
            self.repository, BACKUP_CONTROLLER_BACKUP_ID=backup, BACKUP_CONTROLLER_RESTORE_ID="qa-restore-" + suffix,
            BACKUP_CONTROLLER_EXPECTED_APPROVAL_ID="qa-approval-" + suffix,
            BACKUP_CONTROLLER_EXPECTED_TARGET_SHA256=target))
        self.assertEqual(proof["targetSetSha256"], target)
        self.assertEqual(proof["approvalId"], "qa-approval-" + suffix)
        self.assertEqual(proof["restoreId"], "qa-restore-" + suffix)
        self.assertEqual(proof["backup"]["backupId"], backup)
        self.assertEqual((proof["databaseCount"], proof["objectCount"]), (1, 0))
        self.assertEqual(self.sql(database, "SELECT id, label FROM checkpoint_row;"), "7|before-copy")
        self.assertEqual(self.sql("postgres", "SELECT id, label FROM checkpoint_row;"), "7|after-copy")
        return proof["backup"]

    def restore(self):
        fixture = catalog.CatalogEquivalence()
        try:
            # Идентификатор репозитория берём из шаблона реальной пробы.
            with patch.object(catalog, "PREFIX", PREFIX), patch.object(catalog, "LOCK", PREFIX + "/locks/controller.json"):
                self.restore_window(fixture)
        finally:
            fixture.doCleanups()

    def restore_window(self, fixture):
        from tkinter import Text
        self.actions = run.ACTIONS
        cli = [sys.executable, "-B", ROOT / "tools/dev/scoped_backup_drill.py"]
        backup, manifest = self.source(fixture)
        expires = (datetime.now(timezone.utc) + timedelta(hours=1)).strftime("%Y-%m-%dT%H:%M:%SZ")
        approval = PROJECTION / "approval.json"
        direct = self.targets("cli_restore")
        self.cli(cli + ["render-approval", "--run", "direct", "--backup-id", backup, "--target-sha", direct,
                        "--expires-at", expires, "--output", BASE / "direct"])
        approval.write_text(json.loads((BASE / "direct").read_bytes())["stringData"]["approval.json"])
        approval.chmod(0o400)
        self.controller("restore-drill", self.repository)
        expected = self.restored("cli_restore", backup, direct, "direct")
        approval.unlink()
        destination = self.targets("gui_restore")
        self.assertNotEqual(destination, direct)
        self.cli(cli + ["render-restore", "--run", "fixture", "--image",
                        "registry.local.kodex/kodex/backup-controller@" + REVISION, "--prefix", PREFIX,
                        "--output", BASE / "render"])
        self.cli(cli + ["render-approval", "--run", "fixture", "--backup-id", backup, "--target-sha", destination,
                        "--expires-at", expires, "--output", BASE / "approval"])
        grant = json.loads((BASE / "approval").read_bytes())
        raw = grant.pop("stringData")["approval.json"]
        approval.write_text(raw)
        approval.chmod(0o400)
        grant["data"] = {"approval.json": base64.b64encode(raw.encode()).decode()}
        grant["metadata"].update(uid="10000000-0000-4000-8000-000000000005", resourceVersion="50")
        self.save("grant", grant)
        rendered = json.loads((BASE / "render").read_bytes())
        namespace = next(item for item in rendered["resources"] if item["kind"] == "Namespace")
        namespace["metadata"]["uid"] = "10000000-0000-4000-8000-000000000006"
        self.namespaces[TARGET] = namespace
        self.save("namespaces", self.namespaces)
        pre = rendered["preflightJob"]
        pre_container, = pre["spec"]["template"]["spec"]["containers"]
        self.assertEqual(pre_container["args"], ["preflight-restore"])
        pre_env = {item["name"]: item["value"] for item in pre_container["env"]}
        self.assertEqual(self.controller("preflight-restore", pre_env), {"state": "EMPTY_TARGETS_READY"})
        pre["metadata"]["uid"] = "10000000-0000-4000-8000-000000000007"
        pre["status"] = dict(succeeded=1, conditions=[dict(type="Complete", status="True")])
        self.save("preflight", pre)
        template = rendered["restoreJob"]
        self.save("expected", template)
        submitted = BASE / "submitted"

        def drive():
            self.fill("Операция", run.STEPS[run.RESTORE])
            self.frame.update_idletasks()
            self.fill("Личный журнал (0700)", self.directory)
            self.fill("Среда", "Стенд")
            self.fill("SHA-256 выпуска", REVISION)
            self.fill("Префикс копий", PREFIX)
            self.fill("Контекст", panel.CONTEXT)
            self.fill("Kubeconfig оператора", CONFIG)
            self.fill("ID копии", backup)
            self.fill("ID пробы", "qa-restore-fixture")
            self.fill("ID допуска", "qa-approval-fixture")
            self.fill("SHA-256 целей", destination)
            self.fill("SHA-256 версии манифеста", manifest)
            self.mode("overpowered")
            self.safe(self.operation("review"))
            self.assertTrue((BASE / "overpowered").exists())
            self.assertTrue(self.button("apply").instate(("disabled",)))
            self.mode("normal")
            review = self.operation("review")
            for key in (backup, PREFIX, TARGET, namespace["metadata"]["uid"], template["metadata"]["name"],
                        "qa-approval-fixture", expires):
                self.assertIn(key, review)
            preview = next(w for w in descendants(self.frame) if isinstance(w, Text)).get("1.0", "end")
            for pin in (REVISION, manifest, destination):
                self.assertIn(pin, preview)
            self.operation("apply", "cancel")
            self.assertFalse(submitted.exists())
            self.mode("changed")
            self.safe(self.operation("apply", "ok"))
            self.assertTrue((BASE / "changed").exists())
            self.assertFalse(submitted.exists())
            self.assertFalse(list(self.directory.glob("*.json")))
            self.mode("normal")
            self.assertEqual(self.operation("review"), review)
            self.assertIn(JOB_UID, self.operation("apply", "ok"))
            job = json.loads(submitted.read_bytes())
            self.assertEqual(job["metadata"].pop("uid"), JOB_UID)
            annotations = job["metadata"].pop("annotations")
            proof, = self.directory.glob("*.plan.json")
            binding = json.loads(proof.read_bytes())
            self.assertEqual(binding["expires"], expires)
            self.assertEqual(annotations, {"kodex.dev/restore-attempt": proof.name.split(".")[0].split("-")[-1],
                                           "kodex.dev/restore-plan": binding["binding"]})
            # Лишь однократная команда и явно выбранные пины дополняют шаблон CLI.
            container = template["spec"]["template"]["spec"]["containers"][0]
            self.assertEqual(container["args"], ["restore-drill"])
            container["args"] = ["restore-drill-reviewed"]
            for key, value in (("BACKUP_ID", backup), ("RESTORE_ID", "qa-restore-fixture"),
                               ("EXPECTED_APPROVAL_ID", "qa-approval-fixture"), ("EXPECTED_TARGET_SHA256", destination),
                               ("REVIEWED_MANIFEST_SHA256", manifest), ("EXPECTED_APPROVAL_EXPIRY", expires)):
                container["env"].append(dict(name="BACKUP_CONTROLLER_" + key, value=value))
            self.assertEqual(job, template)
            self.assertIn("ещё не завершено", self.operation("receipt"))
            # Команда фиксирована, а поля окружения и их состав уже сверены
            # с шаблоном, допуском и выбором оператора из настоящего окна.
            actual, = job["spec"]["template"]["spec"]["containers"]
            env = {item["name"]: item["value"] for item in actual["env"]}
            self.assertEqual(len(env), len(actual["env"]))
            before = fixture.server.objects.copy()
            self.controller("restore-drill-reviewed", dict(env, BACKUP_CONTROLLER_REVIEWED_MANIFEST_SHA256=REVISION), ok=False)
            self.assertTrue(fixture.server.objects == before)
            self.assertEqual(self.controller("preflight-restore", pre_env), {"state": "EMPTY_TARGETS_READY"})
            self.controller("restore-drill-reviewed", env)
            self.assertEqual(self.restored("gui_restore", backup, destination, "fixture"), expected)
            saved = fixture.server.objects.copy()
            self.assertTrue(fixture.server.restore_intents.issubset(saved))
            fixture.server.calls.clear()
            self.controller("restore-drill-reviewed", env)
            self.assertTrue(fixture.server.objects == saved)
            self.assertEqual([(method, key) for method, key, *_ in fixture.server.calls
                              if method not in ("GET", "HEAD")], [("PUT", catalog.LOCK), ("DELETE", catalog.LOCK)])
            self.assertEqual(self.restored("gui_restore", backup, destination, "fixture"), expected)
            (BASE / "completed").touch()
            self.mode("replace")
            self.assertNotIn("Проба завершена", self.operation("receipt"))
            self.assertTrue((BASE / "replaced").exists())
            self.mode("parallel")
            self.assertNotIn("Проба завершена", self.operation("receipt"))
            self.assertTrue((BASE / "parallel").exists())
            self.assertFalse(list(self.directory.glob("*.resolution.json")))
            self.mode("normal")
            verified = self.operation("receipt")
            self.assertIn("Проба завершена", verified)
            self.assertIn(JOB_UID, verified)
            self.assertIn("подтвердил завершение", self.operation("receipt"))
            self.assertNotIn("Создать одно задание", self.operation("review"))
            self.assertTrue(self.button("apply").instate(("disabled",)))

        self.window("Копирование и хранение в S3", drive)


if __name__ == "__main__":
    case = RecoveryEquivalence()
    case.prepare()
    if sys.argv[1] == "reader":
        case.reader()
    else:
        case.restore()
    print("PASS")
