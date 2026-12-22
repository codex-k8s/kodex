"""Проверка доступности после наложения настроек окружений, включая общие компоненты."""

import json
from pathlib import Path
import subprocess
import sys
import time
import unittest

import yaml


K8S = Path(__file__).resolve().parents[2] / "deploy/k8s"
ROUTES = ("control-plane", "control-api-gateway", "staff-control-center", "secret-broker", "egress-gateway")


PORTS = dict(zip(ROUTES, ("grpc", "https", "https", "grpc", "connect"), strict=True))


def ready_pods(items):
    """Считает уникальные обслуживающие Pod с рабочим портом. Метрики и удаляемые реплики не учитываются."""
    result = {name: set() for name in ROUTES}
    for item in items:
        meta = item["metadata"]
        labels = meta["labels"]
        name = labels.get("kubernetes.io/service-name")
        if (name not in result or meta.get("deletionTimestamp") or meta.get("namespace") != "kodex-system"
                or labels.get("endpointslice.kubernetes.io/managed-by") != "endpointslice-controller.k8s.io"):
            continue
        # У Pod миграции та же метка приложения, но отдельный EndpointSlice с ports: null.
        if not any(port.get("name") == PORTS[name] and port.get("protocol") == "TCP"
                   and port.get("port") for port in (item.get("ports") or [])):
            continue
        for endpoint in item.get("endpoints") or []:
            flags = endpoint.get("conditions", {})
            target = endpoint.get("targetRef", {})
            if (flags.get("ready") is True and flags.get("serving") is True
                    and flags.get("terminating") is False and target.get("kind") == "Pod"
                    and target.get("namespace") == meta["namespace"] and target.get("uid")
                    and endpoint.get("addresses")):
                result[name].add(target["uid"])
    return result


def observe_local():
    """Только явный запуск на k3d-kodex. Повторное чтение с ограничением времени, без записи в кластер."""
    selector = "kubernetes.io/service-name in (" + ",".join(ROUTES) + ")"
    command = ["kubectl", "--context=k3d-kodex", "--request-timeout=5s", "-n", "kodex-system",
               "get", "endpointslices", "-l", selector, "-o", "json"]
    start = time.monotonic()
    previous = None
    failed = False
    while time.monotonic() - start < 180:
        before = time.monotonic()
        try:
            raw = subprocess.check_output(command, timeout=7, stderr=subprocess.DEVNULL)
            current = ready_pods(json.loads(raw)["items"])
        except (KeyError, TypeError, ValueError, subprocess.SubprocessError, OSError):
            print("EndpointSlice observation failed", file=sys.stderr)
            return 2
        counts = {key: len(value) for key, value in current.items()}
        changed = [] if previous is None else [key for key in ROUTES if previous[key] != current[key]]
        failed |= min(counts.values()) < 2
        print(json.dumps(dict(utc=time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
                              counts=counts, changed=changed)), flush=True)
        previous = current
        time.sleep(max(0, 2 - (time.monotonic() - before)))
    return int(failed)


class RollingAvailabilityTest(unittest.TestCase):
    def test_endpoint_readiness(self):
        name = "control-plane"
        flags = {"ready": True, "serving": True, "terminating": False}
        endpoint = {"addresses": ["192.0.2.1"], "conditions": flags,
                    "targetRef": {"kind": "Pod", "namespace": "kodex-system", "uid": "one"}}
        item = {"metadata": {"namespace": "kodex-system", "labels": {
            "kubernetes.io/service-name": name,
            "endpointslice.kubernetes.io/managed-by": "endpointslice-controller.k8s.io"}},
                "ports": [{"name": "grpc", "protocol": "TCP", "port": 8443}], "endpoints": [endpoint]}
        self.assertEqual(ready_pods([item, item])[name], {"one"})
        self.assertEqual(ready_pods([item])["control-api-gateway"], set())
        for wrong in ({"terminating": True}, {"ready": False}, {"serving": False}):
            self.assertFalse(ready_pods([item | {"endpoints": [endpoint | {"conditions": flags | wrong}]}])[name])
        self.assertFalse(ready_pods([item | {"ports": []}])[name])
        job = item | {"ports": None, "endpoints": [endpoint | {"targetRef": endpoint["targetRef"] | {"uid": "job"}}]}
        self.assertFalse(ready_pods([job])[name])
        self.assertEqual(ready_pods([job, item])[name], {"one"})
        self.assertFalse(ready_pods([item | {"endpoints": None}])[name])

    def test_route_consumers(self):
        for name in ROUTES:
            paths = [K8S / "base" / name, K8S / "overlays/production" / name]
            if name != "staff-control-center":
                paths.append(K8S / "overlays/staging" / name)
            for path in paths:
                with self.subTest(path=path):
                    rendered = subprocess.check_output(["kustomize", "build", path], timeout=15)
                    deployment, = [item for item in yaml.safe_load_all(rendered)
                                   if item["kind"] == "Deployment" and item["metadata"]["name"] == name]
                    spec = deployment["spec"]
                    self.assertGreaterEqual(spec["replicas"], 2)
                    self.assertEqual(spec["strategy"]["type"], "RollingUpdate")
                    update = spec["strategy"]["rollingUpdate"]
                    self.assertEqual(update["maxUnavailable"], 0)
                    self.assertGreaterEqual(update["maxSurge"], 1)
                    primary, = [item for item in spec["template"]["spec"]["containers"] if item["name"] == name]
                    if name == "control-plane":
                        pod = spec["template"]["spec"]
                        timings = {c["name"]: c["lifecycle"]["preStop"]["sleep"]["seconds"]
                                   for c in pod["containers"]}
                        self.assertEqual(timings.pop(name), 10)
                        self.assertEqual(set(timings), {"internal-rpc-authority-issuer",
                                                        "internal-rpc-authority-verifier",
                                                        "control-plane-platform-worker-grant-agent",
                                                        "skill-scanner"})
                        for seconds in timings.values():
                            self.assertGreaterEqual(seconds, 10 + 3 * 10)
                            self.assertGreaterEqual(pod["terminationGracePeriodSeconds"], seconds + 15)
                    probe = primary["readinessProbe"]
                    self.assertGreaterEqual(spec["minReadySeconds"], 2 * probe.get("periodSeconds", 10))
                    self.assertLess(spec["minReadySeconds"], spec.get("progressDeadlineSeconds", 600))


if __name__ == "__main__":
    if sys.argv[1:] == ["--observe-local"]:
        sys.exit(observe_local())
    unittest.main()
