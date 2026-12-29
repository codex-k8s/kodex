"""Сверка источника и квитанции очистки в Control Center и клиенте TLS без доступа к кластеру."""

import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

from test_portable_observations_equivalence import BASE, ObservationSandbox


APP = Path("/src/services/staff/control-center")


class ManagedFile(ObservationSandbox, unittest.TestCase):
    def test_source_and_cleanup(self):
        app = Path(__file__).resolve().parents[2] / "services/staff/control-center"
        with tempfile.TemporaryDirectory() as folder:
            hosts = Path(folder) / "hosts"
            hosts.write_text("127.0.0.1 localhost\n")
            mounts = ["--ro-bind", hosts, "/etc/hosts", "--ro-bind", "/etc/ssl/openssl.cnf", "/etc/ssl/openssl.cnf"]
            for name in ("node_modules", "package.json", "src", "tsconfig.json", "tsconfig.app.json",
                         "tsconfig.node.json", "tsconfig.e2e.json", "vite.config.ts"):
                mounts.extend(("--ro-bind", app / name, APP / name))
            self.sandbox(__file__, "managed-file", "#!/bin/sh\nexit 1\n", mounts)

    def compare(self):
        env = dict(PATH=f"{BASE}:/usr/bin", HOME="/tmp", LANG="C.UTF-8", KODEX_DEV_CACHE_DIR="/tmp/vite",
                   KODEX_TEST_FILE_PAIR="1", NO_COLOR="1", RAYON_NUM_THREADS="1")
        def observe(cwd, args):
            result = subprocess.run(["node", *args], cwd=cwd, env=env, stdin=subprocess.DEVNULL,
                                    capture_output=True, timeout=30)
            self.assertEqual(result.returncode, 0, (result.stderr + result.stdout)[-750:].decode(errors="replace"))
            values = {}
            for line in result.stdout.decode().splitlines():
                if line.startswith(("FILE_SOURCE ", "FILE_CLEANUP ")):
                    key, value = line.split(" ", 1)
                    self.assertNotIn(key, values)
                    values[key] = json.loads(value)
            self.assertEqual(set(values), {"FILE_SOURCE", "FILE_CLEANUP"})
            return values

        terminal = observe("/src", ["--test", "--test-reporter=spec", "tools/dev/managed-kubernetes-file.test.mjs"])
        web = observe(APP, ["node_modules/vitest/vitest.mjs", "run", "--maxWorkers=1", "--no-cache",
                            "--configLoader", "runner", "src/features/runs/kubernetes-file-input.test.ts",
                            "src/features/runs/kubernetes-file-cleanup.test.ts"])
        self.assertEqual(terminal, web)
        self.assertEqual(web["FILE_CLEANUP"]["cleanupReceipt"]["version"], 4)
        self.assertEqual(web["FILE_CLEANUP"]["cleanupReceipt"]["sourceRef"], web["FILE_SOURCE"]["sourceRef"])


if __name__ == "__main__":
    ManagedFile().compare()
    print("PASS")
