"""Проверка таймера K3s в изоляции. Тестовые команды не обращаются к кластеру."""

import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parents[2] / "tools/dev/reconcile-local-ingress.sh"

KUBECTL = r'''#!/usr/bin/env python3
import json
import os
from pathlib import Path
import sys

args = sys.argv[1:]
mode = os.environ["FIXTURE"]
local = mode.startswith("local")
changed = Path("delete").exists()
service_ip = "10.43.0.10"
target = "192.0.2.2" if local else service_ip
if mode == "cluster-dual":
    target += ",2001:db8::1"
if local and not changed and mode != "local-ok":
    target = "192.0.2.1"
if mode == "cluster-stale":
    target = "10.43.0.2"

if args[:2] == ["config","current-context"]:
    print("loopback-test")
elif args[:2] == ["config","view"]:
    print("https://127.0.0.1:6443")
elif "--raw=/readyz" in args:
    print("ok")
elif "nodes" in args:
    address = "192.0.2.1" if mode == "local-node-race" and Path("read").exists() else "192.0.2.2"
    print(json.dumps({"items":[{"metadata":{"name":"node"},"status":{"addresses":[{"type":"InternalIP","address":address}]}}]}))
elif "service/traefik" in args:
    spec = {"type":"LoadBalancer","externalTrafficPolicy":"Local" if local else "Cluster",
            "clusterIP":service_ip,"clusterIPs":[service_ip]}
    if mode == "cluster-dual":
        spec["clusterIPs"].append("2001:db8::1")
    if mode == "local-race" and Path("read").exists():
        spec["externalTrafficPolicy"]="Cluster"
    print(json.dumps({"metadata":{"uid":"service","resourceVersion":"1","labels":{"app.kubernetes.io/instance":"kodex-local-traefik-kube-system"}},"spec":spec}))
elif "deployment/traefik" in args:
    print(json.dumps({"metadata":{"annotations":{"meta.helm.sh/release-name":"kodex-local-traefik"}}}))
elif "daemonsets" in args:
    source = {"valueFrom":{"fieldRef":{"fieldPath":"status.hostIPs"}}} if local else {"value":target}
    print(json.dumps({"items":[{"metadata":{"uid":"daemon","generation":1,"name":"svclb","labels":{
        "svccontroller.k3s.cattle.io/svcname":"traefik","svccontroller.k3s.cattle.io/svcnamespace":"kube-system"}},
        "spec":{"template":{"spec":{"containers":[{"name":"lb-tcp-443","env":[{"name":"DEST_IPS",**source}]}]}}}}]}))
elif "daemonset/svclb" in args and "get" in args:
    print(json.dumps({"metadata":{"uid":"daemon","generation":2 if mode=="local-ds-race" else 1}}))
elif "pods" in args:
    new = changed and mode != "local-still-old"
    owner = {"name":"svclb","kind":"DaemonSet","uid":"old-daemon" if mode=="local-wrong" else "daemon","controller":True}
    print(json.dumps({"items":[{"metadata":{"name":"pod-new" if new else "pod-old","uid":"new" if new else "old",
                    "resourceVersion":"47","ownerReferences":[owner]},
            "spec":{"nodeName":"node"},"status":{"phase":"Running","containerStatuses":[{"name":"lb-tcp-443","ready":True}]}}]}))
elif "exec" in args:
    Path("read").touch()
    print(target)
elif "delete" in args:
    if changed:
        Path("duplicate").touch()
    Path("delete").write_text(json.dumps({"args":args,"stdin":sys.stdin.read()}))
    if mode=="local-lost":
        sys.exit(1)
elif "rollout" in args:
    pass
else:
    sys.exit(2)
'''


class IngressTargetTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        kubectl = self.root / "kubectl"
        kubectl.write_text(KUBECTL)
        kubectl.chmod(0o700)
        (self.root / "config").touch(mode=0o600)
        # Не задерживаем проверку тайм-аута старого Pod.
        delay = self.root / "sleep"
        delay.write_text("#!/bin/sh\nexit 0\n")
        delay.chmod(0o700)

    def invoke(self, fixture, mode="apply"):
        return subprocess.run(
            ["bash", str(SCRIPT), "--context", "loopback-test", "--mode", mode],
            env={"FIXTURE":fixture, "KUBECONFIG":str(self.root / "config"),
                 "PATH":str(self.root) + os.pathsep + "/usr/bin:/bin"},
            cwd=self.root, stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=15)

    def test_correct_cluster_and_local_addresses_survive_timer(self):
        for fixture in ("cluster", "cluster-dual", "local-ok"):
            with self.subTest(fixture=fixture):
                (self.root / "delete").unlink(missing_ok=True)
                result = self.invoke(fixture)
                self.assertFalse((self.root / "delete").exists())
                self.assertEqual(result.returncode, 0, result.stderr)

    def test_no_replacement_without_exact_authority_or_when_policy_changes(self):
        for fixture, mode in (("local", "readback"), ("cluster-stale","apply"), ("local-wrong","apply"), ("local-race","apply"),
                              ("local-node-race","apply"), ("local-ds-race","apply")):
            with self.subTest(fixture=fixture):
                (self.root / "delete").unlink(missing_ok=True)
                (self.root / "read").unlink(missing_ok=True)
                result = self.invoke(fixture, mode)
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse((self.root / "delete").exists())

    def test_stale_local_pod_is_replaced_once_and_pinned(self):
        result = self.invoke("local")
        self.assertEqual(result.returncode, 0, result.stderr)
        receipt = json.loads((self.root / "delete").read_text())
        self.assertIn("/api/v1/namespaces/kube-system/pods/pod-old", receipt["args"])
        self.assertEqual(json.loads(receipt["stdin"])["preconditions"], {"uid":"old","resourceVersion":"47"})
        self.assertEqual(self.invoke("local").returncode, 0)
        self.assertFalse((self.root / "duplicate").exists())

    def test_lost_reply_is_reconciled_without_another_delete(self):
        self.assertNotEqual(self.invoke("local-lost").returncode, 0)
        self.assertTrue((self.root / "delete").exists())
        self.assertEqual(self.invoke("local-lost").returncode, 0)
        self.assertFalse((self.root / "duplicate").exists())

    def test_same_pod_is_not_proof_of_replacement(self):
        self.assertNotEqual(self.invoke("local-still-old").returncode, 0)


if __name__ == "__main__":
    unittest.main()
