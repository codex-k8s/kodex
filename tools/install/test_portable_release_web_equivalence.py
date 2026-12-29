"""Проверка того же подписанного набора в Control Center и check-update без обращения к сети."""

import json
import os
import shutil
from pathlib import Path
import socket
import subprocess
import tempfile
import unittest

from test_portable_observations_equivalence import BASE, ObservationSandbox


APP = Path("/src/services/staff/control-center")
# Не позволяем пустому фильтру или удалению парных проверок дать успешный результат.
CASES = (
    "закрепляет тот же открытый ключ и состав, что и CLI",
    "сверяет с CLI один подписанный набор и его точные контрольные суммы",
    "проверяет рецепт сборки по тем же правилам CLI",
    "отклоняет снятый профиль в подписанном выпуске и установленном снимке вместе с CLI",
    "вместе с CLI отклоняет подписанную ссылку на посторонний образ",
    "закрывает проверку при отсутствии Ed25519 или изменении доверенного отпечатка",
    "повторяет все исходы сравнения CLI verify",
    "использует тот же подписанный набор, что и CLI, без отображения дополнительных полей",
    "отклоняет чужую подпись, подмену предыдущего тега, коммита, lock и схем",
)


def app_mounts(folder):
    app = Path(__file__).resolve().parents[2] / "services/staff/control-center"
    hosts = Path(folder) / "hosts"
    hosts.write_text("127.0.0.1 localhost\n")
    mounts = ["--ro-bind", hosts, "/etc/hosts", "--ro-bind", "/etc/ssl/openssl.cnf", "/etc/ssl/openssl.cnf"]
    mounts.extend(("--ro-bind", Path(shutil.which("awk")).resolve(), BASE / "awk"))
    for name in ("node_modules", "package.json", "src", "tsconfig.json", "tsconfig.app.json",
                 "tsconfig.node.json", "tsconfig.e2e.json", "vite.config.ts"):
        mounts.extend(("--ro-bind", app / name, APP / name))
    return mounts


def run_suite(case, test_path):
    env = dict(PATH=f"{BASE}:/usr/bin", HOME="/tmp", LANG="C.UTF-8", KODEX_DEV_CACHE_DIR="/tmp/vite",
               NO_COLOR="1", RAYON_NUM_THREADS="1", NODE_OPTIONS="--max-old-space-size=440")
    command = ["node", "node_modules/vitest/vitest.mjs", "run", "--maxWorkers=1", "--no-cache",
               "--configLoader", "runner", "--reporter=json", "--outputFile=/tmp/report.json",
               "--testTimeout=25000", test_path]
    result = subprocess.run(command, cwd=APP, env=env, stdin=subprocess.DEVNULL, capture_output=True, timeout=60)
    report = json.loads(Path("/tmp/report.json").read_bytes())
    suite, = report["testResults"]
    case.assertEqual(result.returncode, 0)
    case.assertTrue(report["success"])
    case.assertEqual(report["numPassedTests"], report["numTotalTests"])
    return suite["assertionResults"]


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class ReleaseWebEquivalence(ObservationSandbox, unittest.TestCase):
    def test_release(self):
        with tempfile.TemporaryDirectory() as folder:
            mounts = app_mounts(folder)
            self.sandbox(__file__, "release", "#!/bin/sh\nexit 1\n", mounts,
                         release_files=("publisher-key.pem", "images.json"),
                         extra_files=("release/validate-release-lock.sh",))

    def compare(self):
        self.assertEqual(socket.if_nameindex(), [(1, "lo")])
        self.assertEqual(Path.cwd(), Path("/src"))
        tests = run_suite(self, "src/features/administration/release-bundle.test.ts")
        cases = {test["title"]: test["status"] for test in tests}
        self.assertFalse([title for title in CASES if cases.get(title) != "passed"])


if __name__ == "__main__":
    ReleaseWebEquivalence().compare()
    print("PASS")
