"""Проверки CLI, профилей и безопасного повторного запуска мастера."""

import copy
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import yaml

import portable_wizard as wizard
from deployment_profile import transform
from test_deployment_profile import BUNDLED, EXTERNAL


NAMESPACE = "12345678-1000-4000-8000-0123456789ab"
CLUSTER = "12345678-2000-4000-8000-0123456789ab"
TARGET = {"clusterUID": CLUSTER, "namespaceUID": NAMESPACE, "hasControlPlane": False,
          "kubeconfigSHA256": "a" * 64, "oidcCASHA256": None}
STORAGE = {"classes": [], "usesDefaultClass": False, "usesStaticVolumes": False}
HEADS = {"control-plane": 1, "internal-rpc-authority": 2, "email-bridge": 3}


class WizardTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        render = subprocess.run(["kubectl", "kustomize", str(wizard.ROOT / "deploy/k8s/profiles/web-only")],
                                capture_output=True, check=True, text=True, timeout=60)
        cls.resources = [item for item in yaml.safe_load_all(
            render.stdout.replace("__KODEX_PUBLIC_HOST__", "app.example.invalid")) if item is not None]

    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.state = Path(directory.name)
        self.config = {"schema": wizard.FORMAT, "identity": "bundled", "tls": "managed", "context": "fixture",
                       "kubeconfig": str(self.state / "kubeconfig"), "render": str(self.state / "candidate.yaml"),
                       "render_sha256": "f" * 64}
        self.candidate = {"status": "PLANNED", "sourceSHA": "1" * 40, "schemaHeads": HEADS, "storage": STORAGE}

    def stage_render(self, identity, tls):
        profile = {"version": 1, "identity": copy.deepcopy((BUNDLED if identity == "bundled" else EXTERNAL)["identity"]),
                   "public_tls": copy.deepcopy((BUNDLED if tls == "managed" else EXTERNAL)["public_tls"])}
        result = transform(self.resources, profile, "app.example.invalid")
        result[-1]["data"].update({"source.sha": self.candidate["sourceSHA"], "release-lock.sha256": "1" * 64,
                                  "schema-heads.json": json.dumps(HEADS)})
        raw = yaml.safe_dump_all(result).encode()
        Path(self.config["render"]).write_bytes(raw)
        return self.config | {"identity": identity, "tls": tls, "render_sha256": wizard.checksum(raw)} | (
            {"oidc_ca_file": str(self.state / "ca.pem")} if identity == "external" else {}) | (
            {"ingress_namespace": "ingress", "ingress_deployment": "controller", "ingress_service": "ingress"}
            if tls == "external" else {})

    def plan_cli(self, config, name):
        config_path = self.state / name
        config_path.touch(mode=0o600)
        config_path.write_text(json.dumps(config))
        return subprocess.run([str(wizard.ROOT / "install.sh"), "--portable-wizard", "--phase", "plan",
                               "--state-directory", str(self.state), "--config", str(config_path)],
                              capture_output=True, text=True, timeout=90)

    def saved_preflight(self, **overrides):
        receipt = {"schema": wizard.PREFLIGHT_FORMAT, "configuration": self.config, "target": TARGET,
                   "plan": self.candidate, "preflight": {"storageClasses": [], "defaultStorageClass": None, "storageClassUIDs": {},
                                                         "volumeProvisioning": "NOT_RUN"}} | overrides
        wizard.write_json(self.state / "preflight.json", receipt)
        (self.state / "preflight.json").chmod(0o600)

    def test_four_profiles_through_shell_plan_without_a_kubeconfig(self):
        for identity in wizard.IDENTITY:
            for tls in wizard.TLS:
                with self.subTest(identity=identity, tls=tls):
                    result = self.plan_cli(self.stage_render(identity, tls), f"{identity}-{tls}.json")
                    if result.returncode:
                        logs = [file.read_text()[-1200:] for file in self.state.glob("plan-*.log")]
                        self.fail((result.stderr, logs))
                    summary = json.loads(result.stdout)
                    self.assertEqual((summary["identityMode"], summary["publicTLSMode"]), (identity, tls))
                    self.assertEqual(summary["schemaHeads"], HEADS)
                    self.assertTrue(summary["images"])
                    self.assertTrue(summary["storage"]["usesDefaultClass"])
        self.assertFalse((self.state / "preimage").exists())

    def test_tampered_render_and_wrong_profile_rejected(self):
        valid = self.stage_render("bundled", "managed")
        denied = self.plan_cli(valid | {"render_sha256": "0" * 64}, "wrong-digest.json")
        self.assertIn("RENDER_DIGEST_MISMATCH", denied.stderr)
        denied = self.plan_cli(valid | {"identity": "external", "oidc_ca_file": str(self.state / "ca")}, "wrong-topology.json")
        self.assertIn("SELECTED_PROFILE_DIFFERS_FROM_RENDER", denied.stderr)
        self.assertFalse((self.state / "preflight.json").exists())

    def test_missing_storage_rejected_and_latest_default_selected(self):
        storage_class = {"metadata": {"name": "fixture", "uid": NAMESPACE, "creationTimestamp": "2026-01-01T00:00:00Z", "annotations": {
            "storageclass.kubernetes.io/is-default-class": "true"}}}
        with patch.object(wizard, "kubectl", return_value={"items": [storage_class]}):
            mode = STORAGE | {"usesDefaultClass": True}
            self.assertEqual(wizard.check_storage(self.config, mode)["defaultStorageClass"], "fixture")
            with self.assertRaisesRegex(wizard.Rejected, "STORAGE_CLASS_MISSING"):
                wizard.check_storage(self.config, mode | {"classes": ["absent"]})
        other = copy.deepcopy(storage_class)
        other["metadata"]["name"] = "other"
        other["metadata"]["uid"] = CLUSTER
        other["metadata"]["creationTimestamp"] = "2026-01-02T00:00:00Z"
        with patch.object(wizard, "kubectl", return_value={"items": [storage_class, other]}):
            self.assertEqual(wizard.check_storage(self.config, mode)["defaultStorageClass"], "other")

    def test_existing_installation_and_drift_do_not_reach_apply(self):
        self.saved_preflight()
        with patch.object(wizard, "installer") as call:
            for delta in ({"clusterUID": "other"}, {"hasControlPlane": True}, {"kubeconfigSHA256": "changed"}):
                with self.subTest(delta=delta), patch.object(wizard, "target_state", return_value=TARGET | delta):
                    with self.assertRaisesRegex(wizard.Rejected, "PREFLIGHT_TARGET_MISMATCH"):
                        wizard.reconcile(self.config, self.state)
            with self.assertRaisesRegex(wizard.Rejected, "PREFLIGHT_CONFIGURATION_MISMATCH"):
                wizard.reconcile(self.config | {"context": "wrong"}, self.state)
        call.assert_not_called()

    def test_apply_and_retry_only_check_native_readback(self):
        self.saved_preflight()
        def native(_, mode, state, *, target):
            self.assertEqual(target["clusterUID"], CLUSTER)
            if mode == "apply":
                (state / "preimage").mkdir(mode=0o700)
                raise wizard.Rejected("APPLY_FAILED")
        with patch.object(wizard, "plan", return_value=self.candidate), patch.object(wizard, "target_state", return_value=TARGET), \
             patch.object(wizard, "installer", side_effect=native) as installer:
            with self.assertRaisesRegex(wizard.Rejected, "APPLY_FAILED"):
                wizard.reconcile(self.config, self.state)
            self.assertEqual(wizard.reconcile(self.config, self.state)["status"], "READ_BACK")
        self.assertEqual([call.args[1] for call in installer.call_args_list], ["apply", "readback"])

    def test_plan_input_and_concurrent_operations_fail_closed(self):
        with self.assertRaisesRegex(wizard.Rejected, "CONFIGURATION_SCHEMA_REJECTED"):
            wizard.validate(self.config | {"password": "synthetic"})
        with self.assertRaisesRegex(wizard.Rejected, "ABSOLUTE_PATH_REQUIRED"):
            wizard.validate(self.config | {"render": "relative"})
        with wizard.lock_directory(self.state):
            with self.assertRaisesRegex(wizard.Rejected, "WORK_DIRECTORY_IN_USE"):
                with wizard.lock_directory(self.state):
                    self.fail("second operation obtained the lock")


if __name__ == "__main__":
    unittest.main()
