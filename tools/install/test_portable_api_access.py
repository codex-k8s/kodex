"""Адреса назначения, унаследованное подтверждение и постоянная конфигурация таймера."""

from contextlib import contextmanager
import json
import os
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

import portable_api_access as api
import portable_operation as operation

UID = "11111111-1111-4111-8111-111111111111"


class AccessTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.folder = Path(temp.name)
        self.key = self.folder / ".kube" / "config"
        self.key.parent.mkdir()
        api.wizard.write_json(self.key, {"synthetic": True})
        self.fields = dict(context="k3d-kodex", uid=UID, directory=temp.name, kubeconfig=str(self.key), edge="",
                           namespace="kodex-system", name="example", selector="app.kubernetes.io/name=sample")
        self.ip = "192.0.2.1"
        self.calls = []
        self.version = b"rendered"
        self.lost = False
        self.abort_after = None
        self.writes = []
        self.rules = [dict(name=f"rule-{i}", uid=f"uid-{i}", resourceVersion="1", metadata="original",
                           before="old" if i < 2 else "target", after="target") for i in range(5)]
        for stub in (patch.object(api, "target", self.target),
                     patch.object(api.Path, "home", return_value=self.folder),
                     patch.object(api.wizard, "kubectl", return_value=None),
                     patch.object(api.wizard, "namespace_uid", return_value="namespace"),
                     patch.object(api, "invoke", side_effect=self.cli)):
            stub.start()
            self.addCleanup(stub.stop)

    @contextmanager
    def target(self, fields):
        yield {"kubeconfig": "temporary", "context": fields["context"]}, (
            {"kubeconfigSHA256": api.wizard.checksum(self.key.read_bytes()), "resolvedKubeconfigSHA256": "a" * 64}, UID, "1"*40)

    def cli(self, argv, timeout, *, kubeconfig, **kwargs):
        mode = argv[2]
        self.calls.append((mode, kubeconfig))
        if mode == "plan":
            policies = [dict(name=p["name"], uid=p["uid"]) for p in self.rules]
            data = dict(clusterUID=UID, context="k3d-kodex", policies=policies)
            api.wizard.write_json(Path(argv[-1]), data)
            return json.dumps(dict(status="PASS", phase="PLAN_ONLY", planSHA256=api.fingerprint(data),
                                   endpointIPs=[self.ip], endpointPorts=[6443], policyCount=5,
                                   policyPins=self.rules)).encode()
        if mode in ("timer-readback", "install-timer"):
            self.assertTrue(kwargs["user_bus"])
            self.assertEqual(kubeconfig, "temporary")
            self.assertEqual(kwargs["connection_binding"]["resolvedKubeconfigSHA256"], "a" * 64)
        if mode in ("timer-readback", "readback") and argv[0] == "node":
            if mode == "readback":
                self.assertIn("--reviewed-endpoints-sha256", argv)
                self.assertTrue(all(p["before"] == p["after"] for p in self.rules))
            phase = "OPERATOR_TIMER_VERIFIED" if mode == "timer-readback" else "EXACT_API_DESTINATIONS"
            return json.dumps({"status": "PASS", "phase": phase, "policyPins": self.rules}).encode()
        if mode in ("install-timer", "reconcile"):
            self.assertIn("--approved-plan-sha", argv)
            self.assertIn("--reviewed-endpoints-sha256", argv)
            if mode == "reconcile":
                self.assertEqual(argv[argv.index("--reviewed-policies-sha256")+1], api.fingerprint(self.rules))
                for rule in self.rules:
                    if rule["before"] != rule["after"]:
                        if self.abort_after == len(self.writes):
                            raise TimeoutError()
                        rule.update(resourceVersion="2", before=rule["after"])
                        self.writes.append(rule["name"])
            if self.lost:
                raise TimeoutError()
            return b'{"status":"PASS"}'
        if mode == "discover":
            return json.dumps(dict(service_ip="192.0.2.7", service_ports=[443], endpoint_ips=[self.ip],
                                   endpoint_ports=[6443])).encode()
        if mode == "render":
            return self.version
        if mode == "apply":
            self.assertTrue(kwargs["owner_approval"])
            self.assertEqual(argv[-2:], ["--reviewed-render-sha256", api.wizard.checksum(self.version)])
        return b"ok"

    def call(self, step, action="review", approval=None):
        return api.execute(action, dict(self.fields, step=api.STEPS[step]), approval)

    def test_owner_flag_not_issued_by_form(self):
        with patch.dict(os.environ, {"KODEX_OWNER_APPROVED": ""}):
            self.assertIn("недоступна", self.call("policy"))
            with self.assertRaises(api.wizard.Rejected):
                operation.invoke([sys.executable, "-c", "pass"], 3, owner_approval=True)
        with patch.dict(os.environ, {"KODEX_OWNER_APPROVED": "true"}):
            argv = [sys.executable, "-c", "import os;print('KODEX_OWNER_APPROVED' in os.environ)"]
            self.assertEqual(operation.invoke(argv, 3).strip(), b"False")
            self.assertEqual(operation.invoke(argv, 3, owner_approval=True).strip(), b"True")
            self.call("policy", "apply", self.call("policy"))
            self.assertIn("подтверждено", self.call("policy", "readback"))

    def test_timer(self):
        self.call("timer", "apply", self.call("timer"))
        self.assertIn("подтверждено", self.call("timer", "readback"))
        self.assertTrue(all(path == "temporary" for _, path in self.calls))
        self.fields["kubeconfig"] = str(self.folder / "transient")
        with self.assertRaises(api.wizard.Rejected):
            self.call("timer")

    def test_lost_response_and_endpoint_drift(self):
        approval = self.call("reconcile")
        self.ip = "192.0.2.4"
        with self.assertRaises(api.wizard.Rejected):
            self.call("reconcile", "apply", approval)
        self.lost = True
        with self.assertRaises(TimeoutError):
            self.call("reconcile", "apply", self.call("reconcile"))
        self.assertIn("подтверждено", self.call("reconcile", "readback"))
        self.assertEqual(self.calls.count(("reconcile", "temporary")), 1)

    def interrupt(self, after):
        approval = self.call("reconcile")
        self.abort_after = after
        with self.assertRaises(TimeoutError):
            self.call("reconcile", "apply", approval)
        self.abort_after = None
        return approval

    def stop_after_write(self, review, stage):
        save = api.wizard.write_json

        def stop(path, value, **kwargs):
            save(path, value, **kwargs)
            if path.parent != Path(self.fields["directory"]):
                return
            if (stage == "proof" and path.name.endswith(".api.json") or
                    stage == "plan" and path.name == "api-" + api.fingerprint(value) + ".json" or
                    stage == "start" and value.get("state") == "STARTED" and not path.name.endswith("-last.json") or
                    stage == "last" and path.name.endswith("-last.json")):
                raise InterruptedError(stage)

        with patch.object(api.wizard, "write_json", side_effect=stop), self.assertRaisesRegex(InterruptedError, stage):
            self.call("reconcile", "apply", review)

    def test_interruption_before_publication_never_blocks_a_new_confirmation(self):
        for stage in ("proof", "plan", "start", "last"):
            with self.subTest(stage=stage):
                path = self.folder / stage
                path.mkdir(mode=0o700)
                self.fields["directory"] = str(path)
                self.rules = [dict(p, before="old", resourceVersion="1") if i < 2 else p
                              for i, p in enumerate(self.rules)]
                self.writes.clear()
                self.calls.clear()
                self.stop_after_write(self.call("reconcile"), stage)
                self.assertNotIn(("reconcile", "temporary"), self.calls)
                self.assertFalse(list(path.glob("*.pointer.json")))
                self.assertIn("нет попыток", self.call("reconcile", "readback"))
                self.call("reconcile", "apply", self.call("reconcile"))
                self.assertEqual(self.writes, ["rule-0", "rule-1"])
                self.assertIn("подтверждено", self.call("reconcile", "readback"))

    def test_interruption_after_pointer_has_all_material_for_readback(self):
        replace = os.replace

        def stop(source, destination):
            replace(source, destination)
            if Path(destination).name.endswith(".pointer.json"):
                raise InterruptedError("published")

        review = self.call("reconcile")
        with patch.object(os, "replace", side_effect=stop), self.assertRaisesRegex(InterruptedError, "published"):
            self.call("reconcile", "apply", review)
        self.assertNotIn(("reconcile", "temporary"), self.calls)
        with self.assertRaisesRegex(api.wizard.Rejected, "OPERATION_READBACK_REQUIRED"):
            self.call("reconcile")
        self.assertIn("Изменений нет", self.call("reconcile", "readback"))
        self.call("reconcile", "apply", self.call("reconcile"))
        self.assertEqual(self.writes, ["rule-0", "rule-1"])

    def test_unpublished_resumption_keeps_the_previous_binding(self):
        self.interrupt(1)
        self.call("reconcile", "readback")
        pointer, = self.folder.glob("*.pointer.json")
        saved = pointer.read_bytes()
        self.stop_after_write(self.call("reconcile"), "last")
        self.assertEqual(pointer.read_bytes(), saved)
        self.rules[0]["resourceVersion"] = "9"
        with self.assertRaises(api.wizard.Rejected):
            self.call("reconcile")
        self.rules[0]["resourceVersion"] = "2"
        self.assertIn("Осталось — 1", self.call("reconcile", "readback"))
        self.assertEqual(self.writes, ["rule-0"])
        self.call("reconcile", "apply", self.call("reconcile"))
        self.assertEqual(self.writes, ["rule-0", "rule-1"])

    def test_interrupted_resumption_without_new_patch_retains_the_binding(self):
        self.interrupt(1)
        self.call("reconcile", "readback")
        self.interrupt(1)
        self.assertIn("Новых изменений нет", self.call("reconcile", "readback"))
        review = self.call("reconcile")
        self.rules[0]["resourceVersion"] = "9"
        with self.assertRaises(api.wizard.Rejected):
            self.call("reconcile")
        self.rules[0]["resourceVersion"] = "2"
        self.call("reconcile", "apply", review)
        self.assertEqual(self.writes, ["rule-0", "rule-1"])

    def test_timer_completion_requires_an_intact_snapshot(self):
        self.interrupt(1)
        self.call("reconcile", "readback")
        snapshot, = self.folder.glob("api-remainder-*.json")
        self.rules[1].update(resourceVersion="8", before="target")
        snapshot.unlink()
        with self.assertRaises(api.wizard.Rejected):
            self.call("reconcile", "readback")
        api.wizard.write_json(snapshot, {"rules": self.rules})
        with self.assertRaises(api.wizard.Rejected):
            self.call("reconcile", "readback")
        self.assertFalse(list(self.folder.glob("*.completion.json")))
        self.assertEqual(self.writes, ["rule-0"])

    def test_timer_completion_preserves_the_checked_prefix_and_history(self):
        self.interrupt(1)
        self.call("reconcile", "readback")
        resolution, = self.folder.glob("*.resolution.json")
        saved = resolution.read_bytes()
        self.rules[1].update(resourceVersion="8", before="target")
        for index, key in [(0, "resourceVersion"), (0, "before"), (0, "metadata"), (1, "uid"), (1, "metadata")]:
            with self.subTest(index=index, key=key):
                previous = self.rules[index][key]
                self.rules[index][key] = "foreign"
                with self.assertRaises(api.wizard.Rejected):
                    self.call("reconcile", "readback")
                self.rules[index][key] = previous
                self.assertFalse(list(self.folder.glob("*.completion.json")))
        for _ in range(2):
            self.assertIn("подтверждено", self.call("reconcile", "readback"))
        self.assertEqual(resolution.read_bytes(), saved)
        self.assertEqual(len(list(self.folder.glob("*.completion.json"))), 1)
        self.assertNotIn("Продолжение", self.call("reconcile").details)
        self.rules[0]["resourceVersion"] = "9"
        with self.assertRaises(api.wizard.Rejected):
            self.call("reconcile", "readback")
        self.assertEqual(self.calls.count(("reconcile", "temporary")), 1)
        self.assertEqual(self.writes, ["rule-0"])

    def test_partial_readback_after_restart_needs_fresh_explicit_approval(self):
        original = self.interrupt(1)
        with self.assertRaisesRegex(api.wizard.Rejected, "OPERATION_READBACK_REQUIRED"):
            self.call("reconcile", "apply", original)
        for _ in range(2):
            self.assertIn("Осталось — 1", self.call("reconcile", "readback"))
        with self.assertRaises(api.wizard.Rejected):
            self.call("reconcile", "apply", original)
        review = self.call("reconcile")
        self.assertIn("Продолжение", review.details)
        self.assertIn("rule-1", review.details)
        self.assertNotIn("rule-0", review.details)
        self.assertEqual(self.writes, ["rule-0"])
        self.call("reconcile", "apply", review)
        self.assertIn("подтверждено", self.call("reconcile", "readback"))
        self.assertEqual(self.writes, ["rule-0", "rule-1"])

    def test_no_effect_allows_only_a_new_review(self):
        original = self.interrupt(0)
        self.assertIn("Изменений нет", self.call("reconcile", "readback"))
        with self.assertRaises(api.wizard.Rejected):
            self.call("reconcile", "apply", original)
        self.assertFalse(self.writes)
        self.call("reconcile", "apply", self.call("reconcile"))
        self.assertEqual(self.writes, ["rule-0", "rule-1"])

    def test_partial_state_rejects_drift_before_and_after_readback(self):
        self.interrupt(1)
        initial = [dict(p) for p in self.rules]
        plan, = self.folder.glob("api-" + "?" * 64 + ".json")
        original = plan.read_bytes()
        plan.write_bytes(b"{}")
        with self.assertRaises(api.wizard.Rejected):
            self.call("reconcile", "readback")
        plan.write_bytes(original)
        for index, key in [(0, "metadata"), (0, "after"), (0, "before"), (1, "uid"),
                           (1, "before"), (1, "resourceVersion"), (2, "resourceVersion")]:
            with self.subTest(index=index, key=key):
                self.rules[index][key] = "foreign"
                with self.assertRaises(api.wizard.Rejected):
                    self.call("reconcile", "readback")
                self.rules[index] = dict(initial[index])
        self.ip = "192.0.2.2"
        with self.assertRaises(api.wizard.Rejected):
            self.call("reconcile", "readback")
        self.ip = "192.0.2.1"
        self.call("reconcile", "readback")
        review = self.call("reconcile")
        self.rules[1]["resourceVersion"] = "9"
        for action in ("review", "apply"):
            with self.assertRaises(api.wizard.Rejected):
                self.call("reconcile", action, review)
        self.assertEqual(self.writes, ["rule-0"])

    def test_completed_patch_does_not_confirm_concurrent_change(self):
        approval = self.call("reconcile")

        def mutate_after_write(*args, **kwargs):
            report = self.cli(*args, **kwargs)
            if args[0][2] == "reconcile":
                self.rules[0]["metadata"] = "foreign"
            return report

        with patch.object(api, "invoke", side_effect=mutate_after_write):
            with self.assertRaises(api.wizard.Rejected):
                self.call("reconcile", "apply", approval)
        with self.assertRaises(api.wizard.Rejected):
            self.call("reconcile", "readback")
        with self.assertRaisesRegex(api.wizard.Rejected, "OPERATION_READBACK_REQUIRED"):
            self.call("reconcile", "apply", approval)
        self.assertEqual(self.writes, ["rule-0", "rule-1"])
