#!/usr/bin/env python3
"""Проверяет режимы доступа к источнику в штатной задаче копирования выпуска."""
import base64
import json
import os
from pathlib import Path
import shlex
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / 'deploy/k8s/base/image-supply-chain/release-artifact-materializer.sh'
GENERATOR = ROOT / 'tools/install/generate-material.sh'
SOURCE = 'registry.synthetic.test'
DESTINATION = 'kodex-image-registry-promotion.kodex-system.svc.cluster.local:5003'
DIGEST = 'sha256:' + '1' * 64
COMPONENTS = {
    'CONTROL_PLANE': 'control-plane',
    'DOCKERFILE': 'dockerfile',
    'AGENT_RUNNER': 'agent-runner',
    'ROLE_BASE_DOCUMENTS': 'role-base-documents',
    'ROLE_IMAGE_INPUT': 'role-image-inputs',
}
REGCTL = '''#!/usr/bin/python3
import json
import os
from pathlib import Path
import sys

configuration = Path(os.environ["REGCTL_CONFIG"])
docker = Path(os.environ["DOCKER_CONFIG"]) / "config.json"
if sys.argv[1:3] == ["registry", "set"]:
    source = os.environ["RELEASE_SOURCE_REGISTRY"]
    flags = [source, "--tls", "enabled"]
    if source not in json.loads(docker.read_text())["auths"]:
        flags.append("--skip-check")
    assert sys.argv[3:] == flags
    configuration.write_text("{}")
elif sys.argv[1:3] == ["image", "copy"]:
    auths = json.loads(docker.read_text())["auths"]
    assert sorted(auths) == json.loads(os.environ["EXPECTED_AUTH_HOSTS"])
    assert sys.argv[3].startswith(os.environ["RELEASE_SOURCE_REGISTRY"] + "/fixture/")
    assert sys.argv[3].endswith("@" + os.environ["EXPECTED_DIGEST"])
    destination = sys.argv[4].split("/", 1)[0]
    assert destination in auths
    policy = json.loads(configuration.read_text())["hosts"][destination]
    assert policy["tls"] == "enabled" and policy["clientKey"] == "fixture-key"
    with (configuration.parent / "copies").open("a") as output:
        output.write(sys.argv[4] + "\\n")
elif sys.argv[1:3] == ["image", "digest"]:
    print(os.environ["READBACK_DIGEST"])
else:
    raise AssertionError("Unexpected registry invocation")
'''


def registry_config(host):
    auth = base64.b64encode(b'fixture-user:fixture-password').decode()
    return json.dumps({'auths': {host: {'auth': auth}}})


class MaterializerCredentialsTest(unittest.TestCase):
    def test_generator_creates_only_anonymous_source_config(self):
        text = GENERATOR.read_text()
        start = text.index('create_release_source_credential() {')
        stop = text.index('internal_pull_host=', start)
        with tempfile.TemporaryDirectory() as temporary:
            output = Path(temporary)
            script = ('set -euo pipefail\numask 077\noutput_directory="$1"\n'
                      'release_registry_anonymous=true\n'
                      'create_registry_credential() { exit 19; }\n' +
                      text[start:stop] + '\ncreate_release_source_credential\n')
            result = subprocess.run(['/bin/bash', '-s', '--', temporary], input=script, text=True,
                                    capture_output=True, timeout=5)
            self.assertEqual(result.returncode, 0, result.stderr)
            source = output / 'registry/release-source'
            self.assertEqual([path.name for path in source.iterdir()], ['dockerconfig.json'])
            config = source / 'dockerconfig.json'
            self.assertEqual(json.loads(config.read_text()), {'auths': {}})
            self.assertEqual(config.stat().st_mode & 0o777, 0o600)

    def test_generator_rejects_anonymous_with_credential_file_before_writes(self):
        with tempfile.TemporaryDirectory() as temporary:
            output = Path(temporary) / 'material'
            result = subprocess.run(['/bin/bash', str(GENERATOR), '--output-directory', str(output),
                                     '--release-registry-host', SOURCE, '--promoted-pull-host',
                                     'pull.synthetic.test', '--release-registry-anonymous',
                                     '--release-registry-username-file', '/fixture-user'],
                                    text=True, capture_output=True, timeout=5)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn('anonymous release registry access conflicts with credential files', result.stderr)
            self.assertFalse(output.exists())

    def execute_materializer(self, source, destination, expected_hosts, readback=DIGEST):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            identity = root / 'identity'
            (identity / 'source').mkdir(parents=True)
            (identity / 'destination').mkdir()
            if source is not None:
                (identity / 'source/config.json').write_text(source)
            (identity / 'destination/config.json').write_text(destination)
            for name, value in {'ca.pem': 'fixture-ca', 'tls.crt': 'fixture-cert',
                                'tls.key': 'fixture-key'}.items():
                (identity / 'destination' / name).write_text(value)
            regctl = root / 'regctl'
            regctl.write_text(REGCTL)
            regctl.chmod(0o700)
            shell = SCRIPT.read_text().replace('/identity/', shlex.quote(str(identity)) + '/')
            shell = shell.replace('work=/work/registry', 'work=' + shlex.quote(str(root / 'work')))
            env = {'PATH': str(root) + os.pathsep + os.defpath, 'RELEASE_SOURCE_REGISTRY': SOURCE,
                   'RELEASE_SOURCE_SHA': '1' * 40, 'EXPECTED_AUTH_HOSTS': json.dumps(sorted(expected_hosts)),
                   'EXPECTED_DIGEST': DIGEST, 'READBACK_DIGEST': readback}
            for variable, component in COMPONENTS.items():
                env[variable + '_SOURCE_REF'] = f'{SOURCE}/fixture/{component}@{DIGEST}'
                env[variable + ('_MANIFEST_DIGEST' if variable == 'ROLE_IMAGE_INPUT' else '_DIGEST')] = DIGEST
            result = subprocess.run(['/bin/sh', '-s'], input=shell, capture_output=True, text=True,
                                    env=env, timeout=5)
            self.assertFalse((root / 'work/regctl.json').exists())
            self.assertFalse((root / 'work/docker/config.json').exists())
            self.assertNotIn('fixture-password', result.stderr + result.stdout)
            copy_log = root / 'work/copies'
            return result, copy_log.read_text().splitlines() if copy_log.exists() else []

    def test_explicit_anonymous_and_existing_authenticated_sources(self):
        for source, expected_hosts in (('{"auths":{}}', [DESTINATION]),
                                       (registry_config(SOURCE), [SOURCE, DESTINATION])):
            with self.subTest(expected_hosts=expected_hosts):
                result, copies = self.execute_materializer(source, registry_config(DESTINATION), expected_hosts)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(len(copies), len(COMPONENTS))

    def test_missing_ambiguous_and_invalid_source_configs_fail_before_copy(self):
        for source in (None, '', '{}', '{"auths":[]}', '{"auths":{}} {"auths":{}}',
                       '{"auths":{},"credsStore":"other"}', registry_config('foreign.synthetic.test')):
            with self.subTest(source=source):
                result, copies = self.execute_materializer(source, registry_config(DESTINATION), [])
                self.assertIn('registry credential is invalid', result.stderr)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(copies, [])

    def test_anonymous_source_requires_destination_identity(self):
        result, copies = self.execute_materializer('{"auths":{}}', '{"auths":{}}', [])
        self.assertIn('registry credential is invalid', result.stderr)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(copies, [])

    def test_anonymous_source_rejects_mismatched_destination_digest(self):
        result, copies = self.execute_materializer('{"auths":{}}', registry_config(DESTINATION),
                                                   [DESTINATION], 'sha256:' + '2' * 64)
        self.assertIn('release artifact digest mismatch', result.stderr)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(len(copies), 1)


if __name__ == '__main__':
    unittest.main()
