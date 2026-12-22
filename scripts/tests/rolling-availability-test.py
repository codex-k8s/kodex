"""Проверка доступности после наложения настроек окружений, включая общие компоненты."""

from pathlib import Path
import subprocess
import unittest

import yaml


K8S = Path(__file__).resolve().parents[2] / "deploy/k8s"
ROUTES = ("control-plane", "control-api-gateway", "staff-control-center", "secret-broker", "egress-gateway")


class RollingAvailabilityTest(unittest.TestCase):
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
                    probe = primary["readinessProbe"]
                    self.assertGreaterEqual(spec["minReadySeconds"], 2 * probe.get("periodSeconds", 10))
                    self.assertLess(spec["minReadySeconds"], spec.get("progressDeadlineSeconds", 600))


if __name__ == "__main__":
    unittest.main()
