"""Две команды оператора из CLI и заданий Tk с отдельными моделями CNPG и контроллера."""

from datetime import datetime
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys
import tempfile
import time
from types import SimpleNamespace
import unittest
from unittest.mock import patch
import uuid

import yaml
import portable_authority_restore as restore
from test_portable_trust_fixture import BASE, CLIENT, DesktopPair
from test_portable_trust_equivalence import metadata, namespace, uid, write

OPERATOR = BASE / "operator"
PEER = BASE / "peer"
PRIVATE = Path("/tmp/restore")
CONTROLLER = "internal-rpc-authority-restore-controller.kodex-system.svc"
TEMPLATE = BASE / "template"
WHEN = "2026-10-25T13:03:04Z"
RESTORE = uid(12)
DIGEST = "b" * 64
IMAGE = "ghcr.io/codex-k8s/kodex/internal-rpc-authority@sha256:" + DIGEST
STUB = CLIENT + r'''
if a == ["create","-f","-","-o","json"]:
    review = json.load(sys.stdin)
    if review["kind"]!="SelfSubjectAccessReview" or review["spec"]["resourceAttributes"]!=dict(
        namespace=ns,group="batch",resource="jobs",verb="create"):
        fail()
    if mode=="deny":
        (root/"denied").touch()
    emit(dict(status=dict(allowed=mode!="deny",denied=mode=="deny")))
if a[:2]!=["-n",ns]:
    fail()
job = root/"submitted"
if a[2:7] == ["create","-f","-","-o","json"] and a[7:] in ([],["--dry-run=server"]):
    data = json.load(sys.stdin)
    if data["metadata"]["name"] != fixture["name"] or data["kind"]!="Job" or job.exists():
        fail()
    if a[7:]:
        if mode=="parallel":
            data["spec"]["parallelism"]=2
        (root/"preview").write_text(json.dumps(data))
    else:
        data["metadata"]["uid"]=fixture["uid"]
        job.write_text(json.dumps(data))
    emit(data)
if a[2]=="get" and a[5:]==["--ignore-not-found","-o","json"]:
    if a[3:5]==["job",fixture["name"]]:
        if not job.exists():
            emit("")
        data=json.loads(job.read_bytes())
        if mode in ("parallel","complete"):
            data["status"]=dict(succeeded=1,conditions=[dict(type="Complete",status="True")])
        if mode=="parallel":
            data["spec"]["completions"]=2
        emit(data)
    if a[3]+"/"+a[4] in fixture:
        emit(fixture[a[3]+"/"+a[4]])
fail()
'''


def source():
    plugin = "barman-cloud.cloudnative-pg.io"
    cluster = dict(apiVersion="postgresql.cnpg.io/v1", kind="Cluster",
                   metadata=dict(metadata(restore.DB, 3), resourceVersion="4", generation=1),
                   spec=dict(plugins=[dict(name=plugin, isWALArchiver=True, parameters=dict(barmanObjectName=restore.BACKUP))]))
    backup = dict(apiVersion=cluster["apiVersion"], kind="Backup", metadata=dict(metadata(restore.BACKUP, 4), resourceVersion="5", generation=1),
                  spec=dict(cluster=dict(name=restore.DB), method="plugin", pluginConfiguration=dict(name=plugin)),
                  status=dict(phase="completed", method="plugin", serverName=restore.DB, majorVersion=18,
                              backupId="opaque", backupName="example", beginWal="000000010000000000000001",
                              endWal="000000010000000000000002", beginLSN="0/1", endLSN="0/2",
                              stoppedAt="2026-10-25T13:00:00Z"))
    return dict(cluster=cluster, backup=backup, recoveryTarget=WHEN)


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class RestoreEquivalence(DesktopPair, unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        super().setUpClass()
        # Один настоящий исполняемый файл для обеих сторон сравнения. Внутри
        # bwrap нет кэшей Go, исходных учётных данных и сетевого подключения.
        folder = Path(cls.enterClassContext(tempfile.TemporaryDirectory()))
        cls.operator = folder / "operator"
        cls.peer = folder / "peer"
        cls.hosts = folder / "hosts"
        cls.hosts.write_text(f"127.0.0.1 {CONTROLLER}\n")
        env = {k: os.environ[k] for k in ("PATH","HOME","GOCACHE","GOPATH","GOMODCACHE","TMPDIR") if k in os.environ}
        env.update(GOENV="off", GOWORK="off", GOTOOLCHAIN="local", GOPROXY="off", CGO_ENABLED="0",
                   GOMAXPROCS="1", GOMEMLIMIT="700MiB")
        # В изоляции порт 443 недоступен. Меняется только TCP-маршрут API
        # в одноразовой сборке, имя, TLS, проверка CA и обработка ответа штатные.
        original = restore.wizard.ROOT / "libs/go/kubernetestransport/client.go"
        routed = folder / "client.go"
        raw = original.read_text()
        marker = "transport := &http.Transport{\n"
        if raw.count(marker) != 1 or raw.count("import (\n") != 1:
            raise AssertionError("Unexpected Kubernetes transport source")
        routed.write_text(raw.replace("import (\n", 'import (\n"context"\n"net"\n').replace(marker, marker + '''
            DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
                if network != "tcp" || address != "kubernetes.default.svc:443" {
                    return nil, errors.New("unexpected fixture route")
                }
                return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:10443")
            },
        '''))
        overlay = write(folder / "route.json", {"Replace": {str(original): str(routed)}})
        build = ["go","build","-p=1","-mod=readonly","-buildvcs=false"]
        for args in (["-overlay",overlay,"-o",cls.operator,"./cmd/internal-rpc-authority-restore-operator"],
                     ["-o",cls.peer,Path(__file__).with_name("testdata").resolve() / "restore_peer.go"]):
            subprocess.run([*build, *args], env=env, stdin=subprocess.DEVNULL,
                           cwd=restore.wizard.ROOT / "services/internal/internal-rpc-authority", timeout=300, check=True)

    def test_prepare(self):
        self.isolated("prepare")

    def test_complete(self):
        self.isolated("complete")

    def isolated(self, phase):
        self.sandbox(__file__, phase, STUB, ["--ro-bind", self.operator, OPERATOR, "--ro-bind", self.peer, PEER,
                                             "--ro-bind", self.hosts, "/etc/hosts", "--tmpfs", "/var",
                                             "--ro-bind", restore.TEMPLATE, TEMPLATE])

    def build(self, argv, **kwargs):
        self.assertEqual(argv[:5], ["go", "build", "-mod=readonly", "-buildvcs=false", "-p=3"])
        self.assertEqual(argv[5::2], ["-o","./cmd/internal-rpc-authority-restore-operator"])
        shutil.copy(OPERATOR, argv[6])
        (BASE / "inspected").touch()

    def projected_files(self):
        self.assertEqual(socket.if_nameindex(), [(1, "lo")])
        self.assertNotEqual(os.stat("/var").st_dev, os.stat("/").st_dev)
        PRIVATE.mkdir(mode=0o700)
        for name, hosts in (("server", "kubernetes.default.svc,DNS:" + CONTROLLER), ("client", "operator.invalid")):
            subprocess.run(["/usr/bin/openssl", "req", "-config", "/dev/null", "-x509", "-newkey", "rsa:2048",
                            "-nodes", "-days", "1", "-subj", "/CN=" + name, "-addext", "subjectAltName=DNS:" + hosts,
                            "-keyout", name + ".key", "-out", name + ".crt"], cwd=PRIVATE, stdin=subprocess.DEVNULL,
                           capture_output=True, timeout=15, check=True)
        for name in ("api-token", "operator-token"):
            (PRIVATE / name).write_text(uuid.uuid4().hex)
        self.redact = [(PRIVATE / name).read_bytes() for name in ("api-token", "operator-token")]
        tls = "secrets/kodex/internal-rpc-authority/restore-operator/tls/"
        for name, location in (
                ("client.crt", tls + "tls.crt"), ("client.key", tls + "tls.key"),
                ("server.crt", "config/kodex/internal-rpc-authority/restore-operator/controller-ca.pem"),
                ("server.crt", "secrets/kubernetes.io/serviceaccount/ca.crt"),
                ("api-token", "secrets/tokens/kubernetes-api/token"),
                ("operator-token", "secrets/tokens/restore-operator/token")):
            path = Path("/var/run") / location
            path.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(PRIVATE / name, path)
            path.chmod(0o400)

    def compare(self, snapshot, phase, env, key, trace, manifest):
        self.projected_files()
        write(PRIVATE / "cluster", snapshot["cluster"])
        write(PRIVATE / "backup", snapshot["backup"])
        # У прямой команды собственные входы. Пути сертификатов и токенов,
        # адрес API и SNI берутся из штатных значений бинарного файла.
        direct = {restore.ENV + k: v for k, v in dict(
            RESTORE_ACTION=phase + "-reviewed", RESTORE_ID=RESTORE, IDEMPOTENCY_KEY=key, CORRELATION_ID=trace,
            RECOVERY_TARGET=WHEN, EXPECTED_BACKUP_MANIFEST_SHA256=manifest,
            CNPG_BACKUP_NAME=restore.BACKUP, CNPG_BARMAN_OBJECT_NAME=restore.BACKUP).items()}
        job = {k:v for k,v in env.items() if k.startswith(restore.ENV)}
        expected = dict(method=phase.title() + "Restore", command=dict(
            restore_id=RESTORE, database_cluster_id=restore.DB, idempotency_key=key,
            correlation_id=trace, recovery_target_time={"seconds": int(datetime.fromisoformat(WHEN).timestamp())},
            backup_manifest_digest_sha256=manifest))
        journal = PRIVATE / "events"

        def run(fields, ok=True, *, denied=False):
            position = journal.stat().st_size
            runenv = dict(fields, DEPLOYMENT_ENVIRONMENT="staging", OTEL_SDK_DISABLED="true", GOMAXPROCS="1")
            result = subprocess.run([OPERATOR], env=runenv, timeout=25, capture_output=True, stdin=subprocess.DEVNULL)
            output = result.stdout + result.stderr
            events = journal.read_bytes()[position:]
            self.assertFalse(any(value in output + events for value in self.redact))
            self.assertEqual(result.returncode, 0 if ok else 1, output)
            calls = [json.loads(row) for row in events.splitlines()]
            self.assertEqual(calls[:2], [{"read":"backup"}, {"read":"cluster"}])
            if denied:
                self.assertEqual(calls[2:], [{"denied": expected["method"]}])
            else:
                self.assertEqual(calls[2:], [expected] if ok else [])
            return calls

        with journal.open("xb") as log, subprocess.Popen(
                [PEER], cwd=PRIVATE, env={"GOMAXPROCS":"1"}, stdin=subprocess.DEVNULL, stdout=log) as peer:
            try:
                deadline = time.monotonic() + 6
                while not (PRIVATE / "ready").exists():
                    self.assertIsNone(peer.poll())
                    self.assertLess(time.monotonic(), deadline)
                    time.sleep(0.01)
                # Подмена версии после согласования запрещает оба RPC.
                changed = json.loads((PRIVATE / "cluster").read_bytes())
                changed["metadata"]["resourceVersion"] = "33"
                write(PRIVATE / "cluster", changed)
                for fields in (direct, job):
                    run(fields, ok=False)
                write(PRIVATE / "cluster", snapshot["cluster"])
                # Подмена токена оператора токеном API отклоняется после
                # проверки сертификата и успешного разрешения манифеста.
                for fields in (direct, job):
                    wrong = dict(fields)
                    wrong[restore.ENV + "RESTORE_OPERATOR_TOKEN_FILE"] = job[restore.ENV + "KUBERNETES_TOKEN_FILE"]
                    run(wrong, ok=False, denied=True)
                baseline = run(direct)
                result = run(job)
                self.assertEqual(result, baseline)
                return result[-1]["command"]
            finally:
                peer.terminate()
                peer.wait(timeout=5)

    def exercise(self):
        phase = sys.argv[1]
        name = "authority-" + phase + "-" + RESTORE.replace("-", "")
        key = str(uuid.uuid5(uuid.UUID(RESTORE), name + "-idempotency"))
        trace = str(uuid.uuid5(uuid.UUID(RESTORE), name + "-correlation"))
        snapshot = source()
        command = [OPERATOR, "inspect-manifest"]
        manifest = self.cli(command, data=json.dumps(snapshot).encode()).strip()
        self.assertRegex(manifest, "^[a-f0-9]{64}$")
        data = dict(namespace(), name=name, uid=uid(9))
        control = "internal-rpc-authority-restore-controller"
        data["deployment/" + control] = dict(kind="Deployment", metadata=metadata(control,5),
            spec=dict(template=dict(spec=dict(containers=[dict(name="restore-controller",image=IMAGE)]))))
        for i, doc in enumerate(yaml.safe_load_all(TEMPLATE.read_bytes()), 15):
            if doc and doc["kind"]=="CronJob":
                scheduled = doc["metadata"]["name"]
                doc["metadata"].update(metadata(scheduled,i))
                doc["spec"]["jobTemplate"]["spec"]["template"]["spec"]["containers"][0]["image"] = IMAGE
                data["cronjob/" + scheduled] = doc
        data["backups.postgresql.cnpg.io/" + restore.BACKUP] = snapshot["backup"]
        data["clusters.postgresql.cnpg.io/" + restore.DB] = snapshot["cluster"]
        state = dict(database_cluster_id=restore.DB, coordination_revision=1,
                     phase="OPEN" if phase=="prepare" else "PREPARED",
                     restore_id=uid(11) if phase=="prepare" else RESTORE,
                     recovery_target_unix=int(datetime.fromisoformat(WHEN).timestamp()),backup_manifest_digest_sha256=manifest)

        def publish():
            data["configmap/" + restore.COORD] = dict(kind="ConfigMap", metadata=metadata(restore.COORD,8),
                                                     data={"state.json":json.dumps(state)})
            write(BASE / "responses",data)

        publish()
        self.fill("Этап", restore.STEPS[phase])
        self.fill("Личный журнал (0700)", self.folder)
        self.fill("UUID восстановления", RESTORE)
        self.fill("Время UTC (ГГГГ-ММ-ДДTчч:мм:ссZ)", WHEN)
        self.fill("Согласованный SHA-256 образа", DIGEST)
        self.mode("deny")
        self.assertIn("Проверьте права", self.invoke("review"))
        self.assertTrue((BASE / "denied").exists())
        self.assertFalse((BASE / "preview").exists())
        self.mode("ready")
        snapshot["backup"]["status"]["endWal"]="000000020000000000000002"
        publish()
        self.cli(command, data=json.dumps(snapshot).encode(), ok=False)
        self.assertIn("Проверьте права", self.invoke("review"))
        self.assertTrue(self.button("apply").instate(("disabled",)))
        self.assertTrue((BASE / "inspected").exists())
        self.assertFalse((BASE / "preview").exists())
        snapshot["backup"]["status"]["endWal"]="000000010000000000000002"
        publish()
        self.mode("parallel")
        self.assertIn("Проверьте права", self.invoke("review"))
        self.assertTrue(self.button("apply").instate(("disabled",)))
        self.assertFalse((BASE / "submitted").exists())
        self.assertEqual(json.loads((BASE / "preview").read_bytes())["spec"]["parallelism"], 2)
        self.mode("ready")
        self.assertIn(manifest, self.invoke("review"))
        self.invoke("apply", False)
        self.assertFalse((BASE / "submitted").exists())
        self.assertIn(uid(9), self.invoke("apply", True))
        submitted=json.loads((BASE / "submitted").read_bytes())
        self.assertEqual(submitted["spec"],json.loads((BASE / "preview").read_bytes())["spec"])
        env={v["name"]:v.get("value") for v in submitted["spec"]["template"]["spec"]["containers"][0]["env"]}
        for field,value in (("RESTORE_ACTION",phase+"-reviewed"),("RESTORE_ID",RESTORE),
                            ("IDEMPOTENCY_KEY",key),("RECOVERY_TARGET",WHEN),("EXPECTED_BACKUP_MANIFEST_SHA256",manifest)):
            self.assertTrue(env["INTERNAL_RPC_AUTHORITY_"+field]==value,field)
        self.assertIn("ещё выполняется",self.invoke("readback"))
        observed = self.compare(snapshot, phase, env, key, trace, manifest)
        self.mode("complete")
        state.update(restore_id=observed["restore_id"], coordination_revision=2,
                     recovery_target_unix=observed["recovery_target_time"]["seconds"],
                     backup_manifest_digest_sha256=observed["backup_manifest_digest_sha256"],
                     phase="QUIESCING" if phase=="prepare" else "COMPLETED")
        state[phase+"_idempotency_key"]=uid(16)
        publish()
        self.assertIn("Проверьте права", self.invoke("readback"))
        state[phase+"_idempotency_key"]=observed["idempotency_key"]
        state["coordination_revision"] = 1
        publish()
        self.assertIn("Проверьте права", self.invoke("readback"))
        state["coordination_revision"] = 2
        publish()
        self.mode("parallel")
        self.assertIn("Проверьте права", self.invoke("readback"))
        self.assertFalse(list(self.folder.glob("*.resolution.json")))
        self.mode("complete")
        if phase=="prepare":
            self.assertIn("останавливается", self.invoke("readback"))
            state.update(phase="PREPARED",coordination_revision=3)
            publish()
        expected = "Подготовка подтверждена" if phase=="prepare" else "Контроллер подтвердил"
        self.assertIn(expected, self.invoke("readback"))
        self.assertIn(expected, self.invoke("readback"))
        self.assertEqual(json.loads((BASE / "submitted").read_bytes()), submitted)
        resolution, = self.folder.glob("*.resolution.json")
        self.assertEqual(json.loads(resolution.read_bytes())["state"], "VERIFIED")
        for entry in self.folder.iterdir():
            if entry.is_file():
                self.assertFalse(any(value in entry.read_bytes() for value in self.redact))


if __name__=="__main__":
    case=RestoreEquivalence()
    case.prepare()
    with patch.object(restore,"TEMPLATE",TEMPLATE), patch.object(restore,"subprocess",SimpleNamespace(run=case.build, DEVNULL=subprocess.DEVNULL)):
        case.open("Восстановление БД полномочий…","Политика RPC",restore,case.exercise)
    print("PASS")
