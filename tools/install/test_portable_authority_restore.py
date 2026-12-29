"""Проверки независимого контура восстановления без обращения к кластеру и служебным ключам."""

from contextlib import contextmanager
from copy import deepcopy
import json
import uuid
from unittest.mock import patch

import portable_authority_restore as panel
from test_portable_kubernetes import DesktopFixture


def metadata(name):
    return dict(name=name, namespace=panel.NS, uid=str(uuid.uuid4()), generation=1, resourceVersion="1")


class RestoreTest(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.cluster = str(uuid.uuid4())
        self.fields = dict(directory=str(self.root),context="testing", phase=panel.STEPS["prepare"],
                           restore=str(uuid.uuid4()),when="2026-10-25T13:03:04Z",image="b"*64)
        self.image = "ghcr.io/codex-k8s/kodex/internal-rpc-authority@sha256:" + self.fields["image"]
        self.cron = next(row for row in panel.wizard.yaml.safe_load_all(panel.TEMPLATE.read_bytes())
                         if row and row["kind"]=="CronJob" and row["metadata"]["name"] == panel.OPERATOR)
        self.cron["metadata"].update(metadata(panel.OPERATOR))
        self.cron["spec"]["jobTemplate"]["spec"]["template"]["spec"]["containers"][0]["image"] = self.image
        self.ns = dict(kind="Namespace", metadata=dict(name=panel.NS,uid=str(uuid.uuid4()),
                       labels={"kodex.dev/environment":"staging"}))
        self.controller = dict(kind="Deployment",metadata=metadata("internal-rpc-authority-restore-controller"),
                               spec=dict(template=dict(spec=dict(containers=[dict(name="restore-controller",image=self.image)]))))
        self.meta = metadata(panel.COORD)
        self.state = dict(database_cluster_id=panel.DB,coordination_revision=1,phase="OPEN",restore_id=str(uuid.uuid4()))
        self.allowed = True
        self.jobs = {}
        self.lost = False
        @contextmanager
        def target(fields):
            yield self.fields,({},self.cluster,"c"*40)
        self.enterContext(patch.object(panel,"target",target))
        self.enterContext(patch.object(panel,"resource", side_effect=self.resource))
        self.enterContext(patch.object(panel,"submit",side_effect=self.submit))
        self.enterContext(patch.object(panel.wizard,"namespace_uid",
                          side_effect=lambda _,name: self.cluster if name=="kube-system" else self.ns["metadata"]["uid"]))
        self.real_inspect = panel.inspect
        self.inspector = self.enterContext(patch.object(panel,"inspect", return_value="a"*64))

    def resource(self, config, namespace, kind, name):
        if kind == "job":
            return self.jobs.get(name)
        if kind == "cronjob" and name != panel.OPERATOR:
            row = next(item for item in panel.wizard.yaml.safe_load_all(panel.TEMPLATE.read_bytes())
                       if item and item["kind"]=="CronJob" and item["metadata"]["name"] == name)
            row["metadata"].update(metadata(name))
            row["spec"]["jobTemplate"]["spec"]["template"]["spec"]["containers"][0]["image"] = self.image
            return row
        return {"configmap":dict(kind="ConfigMap",metadata=self.meta,data={"state.json":json.dumps(self.state)}),
                "cronjob":self.cron,"deployment":self.controller,"namespace":self.ns}[kind]

    def submit(self,config,doc,*,dry_run=False):
        if dry_run:
            return deepcopy(doc)
        if doc["kind"]=="SelfSubjectAccessReview":
            return dict(status=dict(allowed=self.allowed))
        name = doc["metadata"]["name"]
        self.assertNotIn(name,self.jobs)
        job = deepcopy(doc)
        job["metadata"]["uid"]=str(uuid.uuid4())
        self.jobs[name]=job
        if self.lost:
            raise TimeoutError
        return job

    def apply(self):
        review = panel.execute("review", self.fields)
        return panel.execute("apply",self.fields,review)

    def test_native_snapshot_digest_rejects_wal_drift_and_foreign_cluster(self):
        plugin = "barman-cloud.cloudnative-pg.io"
        source = dict(apiVersion="postgresql.cnpg.io/v1",kind="Cluster",metadata=metadata(panel.DB),
                      spec=dict(plugins=[dict(name=plugin,isWALArchiver=True,parameters=dict(barmanObjectName=panel.BACKUP))]))
        backup = dict(apiVersion=source["apiVersion"],kind="Backup",metadata=metadata(panel.BACKUP),
                      spec=dict(cluster=dict(name=panel.DB),method="plugin",pluginConfiguration=dict(name=plugin)),
                      status=dict(phase="completed",method="plugin",serverName=panel.DB,majorVersion=18,
                                  backupId="opaque",backupName="example",beginWal="000000010000000000000001",
                                  endWal="000000010000000000000002",beginLSN="0/1",endLSN="0/2",
                                  stoppedAt="2026-10-25T13:00:00Z"))
        def read(*args):
            return source if args[-1]==panel.DB else backup
        with patch.object(panel,"resource",side_effect=read):
            digest = self.real_inspect({}, self.fields["when"])
            source["metadata"]["resourceVersion"]="2"
            self.assertNotEqual(digest, self.real_inspect({}, self.fields["when"]))
            backup["status"]["endWal"]="000000020000000000000002"
            with self.assertRaises(panel.wizard.Rejected):
                self.real_inspect({}, self.fields["when"])
            source["metadata"]["name"]="foreign"
            backup["status"]["endWal"]="000000010000000000000002"
            with self.assertRaises(panel.wizard.Rejected):
                self.real_inspect({}, self.fields["when"])

    def test_prepare_lost_ack_and_completion_require_job_and_controller(self):
        self.lost = True
        with self.assertRaises(TimeoutError):
            self.apply()
        self.lost = False
        with self.assertRaises(panel.wizard.Rejected):
            self.apply()
        restore = self.fields["restore"]
        name,key,_ = panel.identifiers("prepare",restore)
        job = self.jobs[name]
        env = {row["name"]:row.get("value") for row in job["spec"]["template"]["spec"]["containers"][0]["env"]}
        self.assertEqual(env[panel.ENV+"RESTORE_ACTION"],"prepare-reviewed")
        self.assertEqual(env[panel.ENV+"EXPECTED_BACKUP_MANIFEST_SHA256"],"a"*64)
        self.assertEqual(env[panel.ENV+"IDEMPOTENCY_KEY"],key)
        self.assertIn("выполняется",panel.execute("readback", self.fields))
        job["status"]=dict(succeeded=1,conditions=[dict(type="Complete",status="True")])
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("readback",self.fields)
        self.state.update(phase="QUIESCING",restore_id=restore,prepare_idempotency_key=key,
                          backup_manifest_digest_sha256="a"*64,coordination_revision=2,
                          recovery_target_unix=int(panel.datetime.fromisoformat(self.fields["when"]).timestamp()))
        self.assertIn("останавливается", panel.execute("readback", self.fields))
        self.fields.update(phase=panel.STEPS["complete"])
        with self.assertRaises(panel.wizard.Rejected):
            self.apply()
        self.state.update(phase="PREPARED")
        self.assertIsInstance(self.apply(),panel.Pending)
        name,key,_ = panel.identifiers("complete",restore)
        self.jobs[name]["status"] = deepcopy(job["status"])
        self.state.update(phase="COMPLETED",complete_idempotency_key=key,coordination_revision=3)
        self.assertIn("подтвердил",panel.execute("readback", self.fields))
        self.jobs[name]["metadata"]["uid"]=str(uuid.uuid4())
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("readback",self.fields)
        self.assertEqual(len(self.jobs),2)

    def test_readback_requires_next_coordination_revision(self):
        self.assertIsInstance(self.apply(), panel.Pending)
        name, key, _ = panel.identifiers("prepare", self.fields["restore"])
        self.jobs[name]["status"] = dict(succeeded=1, conditions=[dict(type="Complete",status="True")])
        self.state.update(phase="QUIESCING", restore_id=self.fields["restore"], prepare_idempotency_key=key,
                          backup_manifest_digest_sha256="a"*64,
                          recovery_target_unix=int(panel.datetime.fromisoformat(self.fields["when"]).timestamp()))
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("readback", self.fields)
        self.assertFalse(list(self.root.glob("*.resolution.json")))
        self.state["coordination_revision"] += 1
        self.assertIn("останавливается", panel.execute("readback", self.fields))

    def test_parallel_or_repeated_job_rejected_before_and_after_submission(self):
        self.assertIsInstance(self.apply(), panel.Pending)
        actual = next(iter(self.jobs.values()))
        expected = deepcopy(actual)
        expected["metadata"].pop("uid")
        for dry_run in (True, False):
            actual["spec"].update(parallelism=1, completions=1, suspend=False, completionMode="NonIndexed")
            panel.validate_job(actual, expected, dry_run=dry_run)
            for key, value in (("parallelism",2), ("completions",2), ("suspend",True), ("completionMode","Indexed")):
                with self.subTest(dry_run=dry_run, key=key), self.assertRaises(panel.wizard.Rejected):
                    changed = deepcopy(actual)
                    changed["spec"][key] = value
                    panel.validate_job(changed, expected, dry_run=dry_run)

    def test_denial_foreign_image_and_manifest_drift_before_job(self):
        self.allowed=False
        with self.assertRaises(panel.wizard.Rejected):
            self.apply()
        self.allowed=True
        review = panel.execute("review",self.fields)
        self.inspector.return_value="b"*64
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply",self.fields,review)
        self.controller["spec"]["template"]["spec"]["containers"][0]["image"]="other"
        with self.assertRaises(panel.wizard.Rejected):
            self.apply()
        self.assertFalse(self.jobs)

    def test_tk_rejects_changed_time_and_cancellation(self):
        dialog = panel.RestorePanel(self.window(), "testing", "")
        for key in ("directory","when","restore","image"):
            dialog.values[key].set(self.fields[key])
        dialog.start("review")
        self.idle(dialog)
        self.assertIn(self.fields["restore"],dialog.status.get())
        with patch("tkinter.messagebox.askokcancel",return_value=False):
            dialog.start("apply")
        dialog.values["when"].set("2026-10-25T13:03:05Z")
        self.assertIsNone(dialog.approved)
        self.assertFalse(self.jobs)
