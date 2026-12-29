"""Штатные сценарии Helm с настоящими клиентами и локальной моделью API."""

import os
from pathlib import Path
import subprocess
import sys
import unittest

from test_portable_teleport_helm import HOME, ROOT, check, run_fixture


SCRIPTS = {
    "tools/install/bootstrap-cert-manager.sh": "apply",
    "infra/arc/bootstrap.sh": "apply",
    "infra/service-infrastructure/bootstrap.sh": "apply-controllers",
    "infra/management-surfaces/bootstrap.sh": "reconcile",
}
PREPARE = """fail() { exit 51; }
source tools/install/load-env.sh
kodex_helm_target default
"""
UPGRADE = """
kodex_helm_require_ready teleport teleport
helm upgrade --install teleport "$HOME/chart" --namespace teleport --dry-run=server
"""


def exercise(api, origin, _cert):
    env = dict(os.environ, HELM_KUBEAPISERVER=origin + "/other", HELM_KUBECONTEXT="other",
               HELM_KUBEASUSER="other", HELM_KUBETOKEN="other")
    config = HOME / "install"
    config.write_text("KODEX_INSTALL_MODE=bare-metal\nKODEX_NAMESPACE=kodex-system\n"
                      "KODEX_KUBECONFIG=/tmp/example\nKODEX_KUBE_CONTEXT=default\n")
    api.helm, api.history = set(), set()
    commands = [[file, "--context", "default", "--mode", mode] for file, mode in SCRIPTS.items()]
    commands.append(["install.sh", "--non-interactive", "--components", "all", "--env-file", config])
    for command in commands:
        for driver in ("configmap", "memory", "sql"):
            result = subprocess.run(["bash", *command], timeout=5, capture_output=True,
                                    env=env | {"HELM_DRIVER": driver})
            if result.returncode == 0 or b"Helm Secret storage is required" not in result.stderr:
                raise AssertionError((command[0], driver, "unsafe storage accepted or late rejection"))

    chart = HOME / "chart"
    chart.mkdir()
    (chart / "Chart.yaml").write_text("apiVersion: v2\nname: test\nversion: 0.1.0\n")
    api.storage = "secrets"
    for status in (None, "deployed", "failed", "uninstalled", "pending-install", "pending-upgrade",
                   "uninstalling", "damaged", "stale", "denied"):
        api.status = status
        api.helm.clear()
        api.history.clear()
        result = subprocess.run(["bash", "-eu", "-o", "pipefail", "-c", PREPARE + UPGRADE],
                                timeout=10, capture_output=True, env=env)
        if status in (None, "uninstalled", "deployed", "failed"):
            if result.returncode or (b"Installing it now" in result.stdout) != (status in (None, "uninstalled")):
                raise AssertionError((status, "unexpected Helm install or upgrade decision"))
        elif result.returncode != 51:
            raise AssertionError((status, "expected refusal before upgrade"))
        if api.history != {"secrets"} or not api.helm <= {"secrets"}:
            raise AssertionError((status, "wrong release inventory"))
    if api.changes or api.other or api.wrong_identity or api.broad:
        raise AssertionError("Unexpected write, identity, target or selector")


class HelmBootstrap(unittest.TestCase):
    def test_driver_and_history(self):
        path = Path(__file__).resolve()
        run_fixture(self, path, path, ROOT / "install.sh", ROOT / "tools/install/load-env.sh",
                    *(ROOT / script for script in SCRIPTS))


if __name__ == "__main__":
    if sys.argv[1:] == ["--fixture"]:
        check(exercise)
        print("PASS")
    else:
        unittest.main()
