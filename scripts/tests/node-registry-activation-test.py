#!/usr/bin/env python3
"""Изолированная проверка повтора и сверки настройки реестра без обращения к узлу."""

import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

from node_registry_fixture import registry_fixture

ROOT = Path(__file__).resolve().parents[2]


class RegistryActivationTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.config = registry_fixture(self.root)
        self.receipt = self.root / "host/run/kodex-k3s-registry.activation"
        self.effects = self.root / "effects"
        self.effects.touch()
        self.material = self.root / "material/node-pull"
        self.material.mkdir(mode=0o700, parents=True)
        self.tmp = self.root / "tmp"
        self.tmp.mkdir(mode=0o700)
        self.credentials = {}
        for name in ("username", "password", "source-user", "source-pass", "client.crt", "client.key", "ca.crt"):
            self.rotate(name)
        self.script = ROOT / "tools/dev/configure-local-node-registry.sh"
        self.args = ["--context", "local-fixture", "--material-directory", str(self.material.parent),
                     "--promoted-pull-host", "pull.fixture.invalid"]
        self.env = dict(PATH=f"{self.root}:/usr/bin:/bin", FIXTURE_ROOT=str(self.root),
                        TMPDIR=str(self.tmp), REAL_JQ=shutil.which("jq"), EXPECTED_CONTEXT="local-fixture")

    def rotate(self, name):
        key = str(len(self.credentials))
        value = f"SENTINEL_{name}_REGISTRY_0123456789_{key}_SYNTHETIC"
        self.credentials[key] = value
        (self.root / "values.json").write_text(json.dumps(self.credentials))
        file = self.material / name
        file.write_text(value)
        file.chmod(0o600)

    def use_bare_profile(self):
        # Меняем только проверку root в одноразовой копии и принудительно
        # направляем команды root в тот же изолированный заменитель sudo.
        install = ROOT / "tools/install"
        self.script = self.root / "configure-node-registry.sh"
        original = (install / self.script.name).read_text()
        helper = install / "node-registry-activation.sh"
        self.assertIn("((EUID == 0))", original)
        self.assertIn("registry_privilege=()", helper.read_text())
        self.script.write_text(original.replace("((EUID == 0))", '[[ -d "$FIXTURE_ROOT/host" ]]'))
        (self.root / helper.name).write_text(helper.read_text().replace(
            "registry_privilege=()", "registry_privilege=(sudo -n)"))
        self.args = ["--registry-host", "source.fixture.invalid", "--promoted-pull-host", "pull.fixture.invalid",
                     "--username-file", str(self.material / "source-user"),
                     "--password-file", str(self.material / "source-pass"),
                     "--promoted-pull-username-file", str(self.material / "username"),
                     "--promoted-pull-password-file", str(self.material / "password")]

    def command(self, mode="apply", success=True, **options):
        before = self.effects.read_text()
        result = subprocess.run(["bash", str(self.script), "--mode", mode, *self.args],
                                env=self.env | {"MODE": mode} | options,
                                stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=20)
        external = result.stdout
        for path in (self.root / "calls.jsonl", self.receipt, self.effects):
            if path.exists():
                external += path.read_bytes()
        for value in self.credentials.values():
            self.assertNotIn(value.encode(), external)
            self.assertNotIn(hashlib.sha256(value.encode()).hexdigest().encode(), external)
        if self.config.exists():
            self.assertNotIn(hashlib.sha256(self.config.read_bytes()).hexdigest().encode(), external)
        self.assertEqual(result.returncode == 0, success, result.stdout)
        if mode == "readback":
            self.assertEqual(before, self.effects.read_text())
        self.assertEqual(list(self.tmp.iterdir()), [])
        return self.effects.read_text()[len(before):].splitlines()

    def test_bare_repeat_drift_and_lost_ack(self):
        self.use_bare_profile()
        self.assertEqual(self.command().count("restart"), 1)
        self.assertEqual(self.command(), [])
        self.command("readback")
        self.rotate("source-pass")
        self.command("readback", success=False)
        self.assertEqual(self.command(success=False, LOST_RESPONSE="1").count("restart"), 1)
        self.command("readback")
        self.assertNotIn("restart", self.command())
        self.assertEqual(self.command(), [])
        self.config.write_text("{}")
        self.command("readback", success=False)
        self.assertEqual(self.command().count("restart"), 1)

    def test_local_tls_rotation_and_partial_install(self):
        self.command()
        self.assertEqual(self.command(), [])
        self.rotate("client.key")
        self.rotate("client.crt")
        self.assertNotIn("restart", self.command(success=False, FAIL_MOVE="client.crt"))
        self.command("readback", success=False)
        self.assertEqual(self.command().count("restart"), 1)
        self.command("readback")
        self.assertEqual(self.command(), [])

    def test_no_blind_retry_and_unconfirmed_generation(self):
        self.use_bare_profile()
        self.assertEqual(self.command(success=False, NO_RESTART="1").count("restart"), 1)
        self.command("readback", success=False)
        self.assertEqual(self.command(success=False), [])
        (self.root / "instance").write_text("a"*32)
        self.command("readback")
        self.assertNotIn("restart", self.command())
        self.assertEqual(self.command(success=False, STATE_ERROR="1"), [])
        self.assertEqual(self.command(success=False, STALE_READY="1"), [])
        self.command("readback", success=False)

    def test_command_success_without_new_instance_is_not_activation(self):
        self.use_bare_profile()
        self.assertEqual(self.command(success=False, FALSE_SUCCESS="1").count("restart"), 1)
        self.command("readback", success=False)
        self.assertEqual(self.command(success=False), [])

    def test_untrusted_or_missing_evidence(self):
        self.use_bare_profile()
        self.command()
        self.receipt.unlink()
        self.command("readback", success=False)
        self.assertEqual(self.command().count("restart"), 1)
        self.receipt.chmod(0o644)
        self.assertEqual(self.command(success=False), [])
        self.receipt.chmod(0o600)
        self.config.unlink()
        self.config.symlink_to(self.material / "password")
        self.assertEqual(self.command(success=False), [])


if __name__ == "__main__":
    unittest.main()
