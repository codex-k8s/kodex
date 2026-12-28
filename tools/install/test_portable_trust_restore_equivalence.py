"""Пара inspect-manifest и двух экранных фаз восстановления. Контроллер и Kubernetes синтетические."""

from datetime import datetime
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch
import uuid

import yaml
import portable_authority_restore as restore
from test_portable_trust_fixture import BASE, CLIENT, DesktopPair
from test_portable_trust_equivalence import metadata, namespace, uid, write

OPERATOR = BASE / "operator"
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
        if mode in ("foreign","complete"):
            data["status"]=dict(succeeded=1,conditions=[dict(type="Complete",status="True")])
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
        folder = cls.enterClassContext(tempfile.TemporaryDirectory())
        cls.operator = Path(folder, "operator")
        env = {k: os.environ[k] for k in ("PATH","HOME","GOCACHE","GOPATH","GOMODCACHE","TMPDIR") if k in os.environ}
        env.update(GOENV="off", GOWORK="off", GOTOOLCHAIN="local", GOPROXY="off", CGO_ENABLED="0",
                   GOMAXPROCS="1", GOMEMLIMIT="700MiB")
        subprocess.run(["go","build","-p=1","-mod=readonly","-buildvcs=false","-o",cls.operator,
                        "./cmd/internal-rpc-authority-restore-operator"], env=env, stdin=subprocess.DEVNULL,
                       cwd=restore.wizard.ROOT / "services/internal/internal-rpc-authority", timeout=300, check=True)

    def test_prepare(self):
        self.isolated("prepare")

    def test_complete(self):
        self.isolated("complete")

    def isolated(self, phase):
        self.sandbox(__file__, phase, STUB, ["--ro-bind", self.operator, OPERATOR,
                                             "--ro-bind", restore.TEMPLATE, TEMPLATE])

    def build(self, argv, **kwargs):
        self.assertEqual(argv[:5], ["go", "build", "-mod=readonly", "-buildvcs=false", "-p=3"])
        self.assertEqual(argv[5::2], ["-o","./cmd/internal-rpc-authority-restore-operator"])
        shutil.copy(OPERATOR, argv[6])
        (BASE / "inspected").touch()

    def exercise(self):
        phase = sys.argv[1]
        name = "authority-" + phase + "-" + RESTORE.replace("-", "")
        key = str(uuid.uuid5(uuid.UUID(RESTORE), name + "-idempotency"))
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
        self.mode("foreign")
        state.update(restore_id=RESTORE, coordination_revision=2, phase="PREPARED" if phase=="prepare" else "COMPLETED")
        state[phase+"_idempotency_key"]=uid(16)
        publish()
        self.assertIn("Проверьте права", self.invoke("readback"))
        state[phase+"_idempotency_key"]=key
        publish()
        self.assertIn("Подготовка подтверждена" if phase=="prepare" else "Контроллер подтвердил", self.invoke("readback"))


if __name__=="__main__":
    case=RestoreEquivalence()
    case.prepare()
    with patch.object(restore,"TEMPLATE",TEMPLATE), patch.object(restore,"subprocess",SimpleNamespace(run=case.build, DEVNULL=subprocess.DEVNULL)):
        case.open("Восстановление БД полномочий…","Политика RPC",restore,case.exercise)
    print("PASS")
