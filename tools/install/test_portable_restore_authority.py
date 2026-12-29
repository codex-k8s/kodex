"""Штатный шаблон Job, синтетические ресурсы и закрытая имитация операций API."""

import base64
from contextlib import nullcontext
from copy import deepcopy
from datetime import datetime, timedelta, timezone
from unittest.mock import patch

import portable_backup_run as panel
import portable_restore_authority as service
from test_portable_kubernetes import DesktopFixture

IMAGE = "sha256:" + "a"*64
BACKUP = "20261228T120000Z-0102030405060708"
TARGET = "sha256:" + "b"*64
MANIFEST = "sha256:" + "c"*64
UID = "00112233-0000-0000-0000-123456789abc"
OTHER = "11223344-0000-0000-0000-123456789abc"
COMPLETE = dict(conditions=[dict(type="Complete", status="True")], succeeded=1)


class RestoreJobTest(DesktopFixture):
    @classmethod
    def setUpClass(cls):
        super().setUpClass()
        cls.render = service.drill.restore_resources("fixture", "registry.local.kodex/kodex/backup-controller@" + IMAGE,
                                                     "qa-1830-fixture")

    def setUp(self):
        super().setUp()
        self.fields = dict(directory=str(self.root), step=panel.STEPS[panel.RESTORE], environment="Стенд",
                           context=service.drill.CONTEXT, kubeconfig="fixture", revision=IMAGE, prefix="qa-1830-fixture",
                           targets_backup_id=BACKUP, targets_restore_id="qa-restore-fixture", manifest=MANIFEST,
                           targets_approval_id="qa-approval-fixture", target=TARGET)
        source = dict(kind="Namespace", metadata=dict(name="kodex-system", uid=service.drill.SOURCE_UID,
                      labels={"kodex.dev/environment": "staging", "kodex.dev/local-profile": "hot-reload",
                              "app.kubernetes.io/part-of": "kodex"}))
        namespace = self.render["namespace"]
        ns = service.drill.resource("Namespace", namespace, None, "fixture")
        ns["metadata"]["uid"] = UID
        self.expires = (datetime.now(timezone.utc) + timedelta(hours=1)).isoformat()
        self.grant = service.drill.approval_resource("fixture", BACKUP, TARGET, self.expires)
        self.grant["metadata"].update(uid=UID, resourceVersion="32")
        self.grant["data"] = {"approval.json": base64.b64encode(
            self.grant.pop("stringData")["approval.json"].encode()).decode()}
        self.pre = deepcopy(self.render["preflightJob"])
        self.pre["metadata"]["uid"] = UID
        self.pre["status"] = COMPLETE
        self.resources = {"kodex-system": source, namespace: ns, service.APPROVAL: self.grant,
                          self.pre["metadata"]["name"]: self.pre}
        self.creates = []
        self.elevated = False
        self.lost = False
        self.enterContext(patch.object(service.drill, "restore_resources", side_effect=lambda *a: deepcopy(self.render)))
        self.enterContext(patch.object(service, "target", return_value=nullcontext(({}, ({}, UID, "revision")))))
        self.enterContext(patch.object(service.wizard, "namespace_uid", return_value=UID))
        self.enterContext(patch.object(service, "resource", side_effect=lambda *a: self.resources.get(a[-1])))
        self.enterContext(patch.object(service, "submit", side_effect=self.submit))

    def submit(self, config, document):
        if document["kind"] == "SelfSubjectAccessReview":
            attrs = document["spec"]["resourceAttributes"]
            self.assertEqual(self.render["namespace"], attrs["namespace"])
            return dict(document, status=dict(allowed=attrs["resource"] == "jobs" or self.elevated))
        self.assertEqual(document["kind"], "Job")
        job = deepcopy(document)
        job["metadata"]["uid"] = UID
        self.creates.append(job)
        self.resources[job["metadata"]["name"]] = job
        if self.lost:
            raise TimeoutError
        return job

    def test_submit_with_review_and_cross_restart_readback(self):
        plan = panel.execute("review", self.fields)
        self.assertFalse(self.creates)
        self.assertIn(MANIFEST, str(plan.rows))
        self.assertIsInstance(panel.execute("apply", self.fields, plan), panel.Pending)
        job, = self.creates
        pod = job["spec"]["template"]["spec"]
        container, = pod["containers"]
        self.assertEqual(["restore-drill-reviewed"], container["args"])
        self.assertFalse(pod["automountServiceAccountToken"])
        self.assertEqual(job["spec"]["backoffLimit"], 0)
        env = {row["name"]: row["value"] for row in container["env"]}
        for key, value in dict(REVIEWED_MANIFEST_SHA256=MANIFEST, EXPECTED_APPROVAL_ID="qa-approval-fixture",
                               EXPECTED_TARGET_SHA256=TARGET, BACKUP_ID=BACKUP, RESTORE_ID="qa-restore-fixture",
                               EXPECTED_APPROVAL_EXPIRY=self.expires).items():
            self.assertEqual(env["BACKUP_CONTROLLER_" + key], value)
        self.assertIn("не завершено", panel.execute("receipt", dict(self.fields)))
        job["status"] = COMPLETE
        job["metadata"]["uid"] = OTHER
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("receipt", self.fields)
        job["metadata"]["uid"] = UID
        self.assertIn("сверил квитанцию", panel.execute("receipt", self.fields))
        self.assertIn("подтвердил завершение", panel.execute("receipt", self.fields))
        self.assertEqual(1, len(self.creates))

    def test_single_attempt_and_pod_boundary_apply_to_both_jobs(self):
        for key in ("preflightJob", "restoreJob"):
            expected = self.render[key]
            actual = deepcopy(expected)
            actual["metadata"]["uid"] = UID
            actual["spec"].update(completions=1, parallelism=1, suspend=False, completionMode="NonIndexed")
            self.assertEqual(service.check_job(actual, expected), UID)
            for name, value in (("parallelism", 2), ("completions", 2), ("completionMode", "Indexed"),
                                ("suspend", True), ("initContainers", [{"name": "unexpected"}])):
                with self.subTest(job=key, field=name):
                    changed = deepcopy(actual)
                    spec = changed["spec"]
                    if name == "initContainers":
                        spec = spec["template"]["spec"]
                    spec[name] = value
                    with self.assertRaises(panel.wizard.Rejected):
                        service.check_job(changed, expected)
        self.assertFalse(service.complete({"status": dict(COMPLETE, terminating=1)}))

    def test_lost_create_ack_and_foreign_claim(self):
        plan = panel.execute("review", self.fields)
        self.lost = True
        with self.assertRaises(TimeoutError):
            panel.execute("apply", self.fields, plan)
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, plan)
        job, = self.creates
        job["status"] = COMPLETE
        container = job["spec"]["template"]["spec"]["containers"][0]
        container["args"] = ["restore-drill"]
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("receipt", self.fields)
        container["args"] = [service.ACTION]
        self.assertIn("сверил квитанцию", panel.execute("receipt", self.fields))

    def test_denies_own_approval_foreign_scope_failed_preflight_and_replacement(self):
        plan = panel.execute("review", self.fields)
        for change in (dict(environment="Рабочая"), dict(targets_backup_id=BACKUP[:-1]+"e"), dict(manifest=TARGET)):
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", dict(self.fields, **change), plan)
        for item, change in ((self.grant, dict(immutable=False)), (self.grant["metadata"], dict(uid=OTHER)),
                             (self.pre, dict(status=dict(failed=1)))):
            with patch.dict(item, change), self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", self.fields, plan)
        with patch.object(service.time, "time_ns", return_value=service.targets.timestamp(self.expires, "test")), \
                self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, plan)
        self.elevated = True
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("review", self.fields)
        self.assertFalse(self.creates)
