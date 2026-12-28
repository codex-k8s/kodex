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
            data = dict(clusterUID=UID, context="k3d-kodex", policies=[])
            api.wizard.write_json(Path(argv[-1]), data)
            return json.dumps(dict(status="PASS", phase="PLAN_ONLY", planSHA256=api.fingerprint(data),
                                   endpointIPs=[self.ip], endpointPorts=[6443], policyCount=5)).encode()
        if mode in ("timer-readback", "install-timer"):
            self.assertTrue(kwargs["user_bus"])
            self.assertEqual(kubeconfig, "temporary")
            self.assertEqual(kwargs["connection_binding"]["resolvedKubeconfigSHA256"], "a" * 64)
        if mode in ("timer-readback", "readback") and argv[0] == "node":
            phase = "OPERATOR_TIMER_VERIFIED" if mode == "timer-readback" else "EXACT_API_DESTINATIONS"
            return json.dumps({"status": "PASS", "phase": phase}).encode()
        if mode in ("install-timer", "reconcile"):
            self.assertIn("--approved-plan-sha", argv)
            self.assertIn("--reviewed-endpoints-sha256", argv)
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
