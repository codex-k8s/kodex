"""Проверки закрепления временных ресурсов и восстановления очистки мастером."""

from contextlib import nullcontext
from copy import deepcopy
import io
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
from uuid import uuid4

import portable_storage_probe as storage
import portable_wizard as wizard


TABLE = {"PersistentVolume": "pv", "PersistentVolumeClaim": "pvc", "StorageClass": "storageclasses", "Pod": "pods"}
IMAGE = "docker.io/library/postgres:18.3-alpine3.23@sha256:" + "a" * 64
CONNECTION = {"clusterUID": "12345678-1000-4000-8000-0123456789ab"}
SETTINGS = {"provisioner": "fixture.local/volume", "volumeBindingMode": "WaitForFirstConsumer",
            "mountOptions": ["noatime"], "parameters": {"profile": "fixture"}, "reclaimPolicy": "Delete"}


class Cluster:
    def __init__(self):
        self.resources = {}
        self.creates = []
        self.deletes = []
        self.lost_ack = None
        self.fail_writer = False
        self.mutate_claim = False
        self.mutate_pod = False
        self.put({"kind": "Namespace", "metadata": {"name": "kube-system", "uid": CONNECTION["clusterUID"]}})
        self.original = self.put({"kind": "StorageClass", "metadata": {"name": "original", "annotations": {
            "storageclass.kubernetes.io/is-default-class": "true"}}, **SETTINGS})
        self.put({"kind": "PersistentVolume", "metadata": {"name": "available"},
                  "spec": {"storageClassName": "original", "persistentVolumeReclaimPolicy": "Delete"}})

    def put(self, resource):
        metadata = resource["metadata"]
        metadata.setdefault("uid", str(uuid4()))
        self.resources[resource["kind"], metadata.get("namespace"), metadata["name"]] = resource
        return deepcopy(resource)

    def get(self, kind, name, namespace=None):
        return deepcopy(self.resources.get(("PersistentVolume" if kind == "pv" else kind, namespace, name)))

    def list(self, kind, namespace=None):
        return [deepcopy(resource) for (key, scope, _), resource in self.resources.items()
                if TABLE.get(key) == kind and scope == namespace]

    def create(self, resource, *, dry_run=False):
        resource = deepcopy(resource)
        kind = resource["kind"]
        metadata = resource["metadata"]
        if dry_run:
            if kind == "PersistentVolumeClaim" and self.mutate_claim:
                resource["spec"]["storageClassName"] = "original"
            if kind == "Pod" and self.mutate_pod:
                resource["spec"]["containers"][0]["command"] = ["/bin/true"]
            return resource
        self.creates.append(deepcopy(resource))
        if kind == "PersistentVolumeClaim":
            resource["status"] = {"phase": "Pending"}
        if kind == "Pod":
            namespace = metadata["namespace"]
            claim = self.resources["PersistentVolumeClaim", namespace, storage.CLAIM]
            if metadata["name"] == "writer":
                assert claim["status"]["phase"] == "Pending"
                assert claim["spec"]["storageClassName"] != "original"
                self.put({"kind": "PersistentVolume", "metadata": {"name": "dynamic", "annotations": {
                    "pv.kubernetes.io/provisioned-by": SETTINGS["provisioner"]}}, "spec": {
                    "storageClassName": claim["spec"]["storageClassName"],
                    "claimRef": {"uid": claim["metadata"]["uid"], "namespace": namespace, "name": storage.CLAIM},
                    "persistentVolumeReclaimPolicy": "Delete",
                }})
                claim["spec"]["volumeName"] = "dynamic"
                claim["status"]["phase"] = "Bound"
            else:
                assert claim["spec"]["volumeName"] == "dynamic"
                assert resource["spec"]["volumes"][0]["persistentVolumeClaim"]["readOnly"]
            resource["status"] = {"phase": "Failed" if self.fail_writer else "Succeeded", "containerStatuses": [{
                "name": "probe", "imageID": IMAGE, "state": {"terminated": {"exitCode": 0}},
            }]}
        created = self.put(resource)
        if kind == self.lost_ack:
            raise storage.ProbeError("STORAGE_PROBE_API_TIMEOUT")
        return created

    def delete(self, path, uid):
        self.deletes.append(path)
        name = path.split("/")[-1]
        expected = [key for key, resource in self.resources.items()
                    if key[2] == name and resource["metadata"]["uid"] == uid]
        assert len(expected) == 1, (path, uid)
        key, = expected
        resource = self.resources.pop(key)
        if key[0] == "PersistentVolumeClaim" and resource["spec"].get("volumeName") == "dynamic":
            self.resources.pop(("PersistentVolume", None, "dynamic"))


class StorageProbeTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.state = Path(temp.name)
        self.journal = self.state / storage.ACTIVE
        self.kube = Cluster()
        self.uid = self.kube.original["metadata"]["uid"]
        self.attempt = storage.new_attempt(CONNECTION, "original", self.uid, SETTINGS)
        wizard.write_json(self.journal, self.attempt)
        self.probe = self.from_journal()

    def from_journal(self):
        return storage.Probe(self.kube, self.journal, wizard.read_json(self.journal),
                             lambda path, value: wizard.write_json(path, value, replace=True))

    def test_source_class_maps_binding_mode_from_the_preflight_receipt(self):
        details = {"bindingMode": "WaitForFirstConsumer", "provisioner": SETTINGS["provisioner"], "reclaimPolicy": "Delete"}
        self.assertEqual(storage.source_settings(self.kube.original, "original", self.uid, details), SETTINGS)
        with self.assertRaisesRegex(storage.ProbeError, "STORAGE_PROBE_CLASS_CHANGED"):
            storage.source_settings(self.kube.original, "original", self.uid, details | {"bindingMode": "Immediate"})

    def test_isolated_class_has_same_parameters_and_reclaims_only_its_dynamic_volume(self):
        self.probe.measure(SETTINGS, IMAGE)
        clone = next(row for row in self.kube.creates if row["kind"] == "StorageClass")
        self.assertEqual(storage.class_settings(clone), SETTINGS)
        self.assertNotEqual(clone["metadata"]["name"], "original")
        self.assertIn("false", clone["metadata"]["annotations"].values())
        writer, reader = [row for row in self.kube.creates if row["kind"] == "Pod"]
        self.assertNotEqual(writer["spec"]["containers"][0]["command"], reader["spec"]["containers"][0]["command"])
        self.assertFalse(writer["spec"]["automountServiceAccountToken"])
        self.assertFalse(reader["spec"]["enableServiceLinks"])
        result = self.probe.finish(recovered=False)
        self.assertEqual(result["status"], "STORAGE_PROBE_PASSED")
        self.assertTrue(result["ioVerified"] and result["volumeReclaimed"])
        self.assertEqual(set(self.kube.resources), {("Namespace", None, "kube-system"),
                                                    ("StorageClass", None, "original"), ("PersistentVolume", None, "available")})
        self.assertFalse(any("/persistentvolumes/" in path for path in self.kube.deletes))
        self.assertTrue(self.kube.deletes[-1].endswith("/storageclasses/" + self.probe.name))

    def test_lost_create_ack_reads_same_object_without_new_mutation(self):
        self.kube.lost_ack = "StorageClass"
        self.probe.measure(SETTINGS, IMAGE)
        self.assertEqual(sum(row["kind"] == "StorageClass" for row in self.kube.creates), 1)
        self.assertIsNotNone(wizard.read_json(self.journal)["objects"]["class"])
        self.assertEqual(self.probe.finish(recovered=False)["status"], "STORAGE_PROBE_PASSED")

    def test_interrupted_measurement_recovers_only_cleanup(self):
        with patch.object(self.probe, "verify_bound_volume", side_effect=KeyboardInterrupt):
            with self.assertRaises(KeyboardInterrupt):
                self.probe.measure(SETTINGS, IMAGE)
        self.assertEqual(len(self.kube.creates), 4)
        result = self.from_journal().finish(recovered=True)
        self.assertEqual(result["status"], "STORAGE_PROBE_CLEANED_UP")
        self.assertFalse(result["ioVerified"])
        self.assertTrue(result["volumeReclaimed"])
        self.assertEqual(len(self.kube.creates), 4)

    def test_same_name_replacement_blocks_deletes(self):
        self.probe.measure(SETTINGS, IMAGE)
        self.kube.resources["Namespace", None, self.probe.name]["metadata"]["uid"] = str(uuid4())
        with self.assertRaisesRegex(storage.ProbeError, "STORAGE_PROBE_OWNERSHIP_CONFLICT"):
            self.from_journal().finish(recovered=True)
        self.assertFalse(self.kube.deletes)
        self.assertTrue(self.journal.is_file())

    def test_unresolved_create_cannot_become_success_or_trigger_another_create(self):
        self.probe.data["objects"]["namespace"] = None
        self.probe.save("namespace")
        with self.assertRaisesRegex(storage.ProbeError, "STORAGE_PROBE_CREATE_UNCONFIRMED"):
            self.from_journal().finish(recovered=True)
        self.assertFalse(self.kube.creates or self.kube.deletes)
        self.assertTrue(self.journal.is_file())

    def test_failed_writer_keeps_reason_and_reclaims_its_volume(self):
        self.kube.fail_writer = True
        with self.assertRaisesRegex(storage.ProbeError, "STORAGE_PROBE_POD_FAILED") as error:
            self.probe.measure(SETTINGS, IMAGE)
        self.probe.fail(str(error.exception))
        result = self.probe.finish(recovered=False)
        self.assertEqual(result["status"], "STORAGE_PROBE_FAILED")
        self.assertEqual(result["failure"], {"stage": "writer", "code": "STORAGE_PROBE_POD_FAILED"})
        self.assertTrue(result["volumeReclaimed"])
        self.assertFalse(result["ioVerified"])

    def test_dry_run_which_redirects_claim_to_original_class_stops_before_create(self):
        self.kube.mutate_claim = True
        with self.assertRaisesRegex(storage.ProbeError, "STORAGE_PROBE_CLAIM_CLASS_CHANGED"):
            self.probe.measure(SETTINGS, IMAGE)
        self.probe.fail("STORAGE_PROBE_CLAIM_CLASS_CHANGED")
        self.assertEqual([row["kind"] for row in self.kube.creates], ["Namespace", "StorageClass"])
        result = self.probe.finish(recovered=False)
        self.assertEqual(result["status"], "STORAGE_PROBE_FAILED")
        self.assertFalse(result["volumeReclaimed"])

    def test_dry_run_which_replaces_the_measurement_command_stops_before_pod_creation(self):
        self.kube.mutate_pod = True
        with self.assertRaisesRegex(storage.ProbeError, "STORAGE_PROBE_POD_SPEC_CHANGED"):
            self.probe.measure(SETTINGS, IMAGE)
        self.probe.fail("STORAGE_PROBE_POD_SPEC_CHANGED")
        self.assertNotIn("Pod", [row["kind"] for row in self.kube.creates])
        self.assertEqual(self.probe.finish(recovered=False)["status"], "STORAGE_PROBE_FAILED")

    def test_resume_rejects_replaced_cluster_before_kubernetes_writes(self):
        receipt = {"schema": wizard.PREFLIGHT_FORMAT, "configuration": {}, "target": CONNECTION}
        wizard.write_json(self.state / "preflight.json", receipt)
        with patch.object(wizard, "sealed_connection", return_value=nullcontext(({}, {}))), \
             patch.object(wizard, "namespace_uid", return_value=str(uuid4())), \
             patch.object(storage, "Kubernetes", return_value=self.kube):
            with self.assertRaisesRegex(wizard.Rejected, "STORAGE_PROBE_TARGET_CHANGED"):
                wizard.probe_storage({}, self.state)
        self.assertFalse(self.kube.creates or self.kube.deletes)

    def test_terminal_uses_one_action_and_returns_to_saved_plan(self):
        receipt = {"preflight": {"storageClassDetails": {"original": SETTINGS}}}
        probe_result = {"status": "STORAGE_PROBE_PASSED", "failure": None, "receipt": "proof.json"}
        self.journal.unlink()
        stdout = io.StringIO()
        with patch.object(wizard, "ask", side_effect=["!", "", ""]), \
             patch.object(wizard, "probe_storage", return_value=probe_result) as launch, \
             patch("sys.stdout", stdout):
            self.assertEqual(wizard.installation_action({"context": "fixture"}, self.state, receipt, options=("1",)), "")
        launch.assert_called_once_with({"context": "fixture"}, self.state, "original")
        self.assertIn("Маркер записан и прочитан", stdout.getvalue())


if __name__ == "__main__":
    unittest.main()
