#!/usr/bin/env python3
"""Synthetic validation, secret-file and complete optional release render regressions."""
import copy
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import tempfile
import tomllib
import unittest

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location('model_provider', ROOT / 'tools/install/model-provider.py')
MODULE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(MODULE)


def provider_fixture():
    return dict(schema='kodex.model-provider/v1', managed_by='git', source_revision='a' * 40, engine='opencode',
                engine_version='2.4.6', tool_mode='managed_mcp', provider_id='test-gateway',
                base_url='https://gateway.example.invalid/v1', address_cidrs=['192.0.2.4/32'],
                models=[dict(id='vendor/model-v1', context_window_tokens=32768, maximum_output_tokens=1024)])


def fixture():
    first = provider_fixture()
    second = {**provider_fixture(), 'provider_id': 'second-gateway', 'base_url': 'https://second.example.invalid/v1', 'address_cidrs': ['192.0.2.5/32']}
    return dict(schema='kodex.model-provider-catalog/v1', managed_by='git', source_revision=first['source_revision'],
                default_provider='opencode-test-gateway', default_model=first['models'][0]['id'], providers=[first, second])


def registration_fixture():
    return dict(schema='kodex.model-provider-registration/v1', provider_id='candidate-gateway',
                base_url='https://models.example.com/v1', api='CHAT_COMPLETIONS', route_kind='VLLM',
                route_version='0.8.4',
                models=[dict(id='vendor/registered-v1', context_window_tokens=32768, maximum_output_tokens=2048)])


class ModelProviderRegistrationTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.directory = Path(directory.name)
        self.configuration = self.directory / 'installed.json'
        self.registration = self.directory / 'registration.json'
        self.output = self.directory / 'candidate.json'
        self.base = fixture()
        self.configuration.write_text(json.dumps(self.base), encoding='utf-8')
        self.registration.write_text(json.dumps(registration_fixture()), encoding='utf-8')

    def command(self, *addresses, configuration=None, registration=None, output=None, revision='b' * 40):
        command = ['python3', '-B', str(ROOT / 'tools/install/model-provider.py'), 'prepare-registration',
                   '--registration', str(registration or self.registration),
                   '--configuration', str(configuration or self.configuration),
                   '--source-revision', revision, '--output', str(output or self.output)]
        for address in addresses:
            command.extend(('--address-cidr', address))
        return subprocess.run(command, capture_output=True, timeout=135, check=False)

    def test_prepare_registration_appends_without_rewriting_pins_or_default(self):
        installed_bytes = self.configuration.read_bytes()
        registration_bytes = self.registration.read_bytes()
        addresses = ('8.8.8.8/32', '2606:4700:4700::1111/128')
        result = self.command(*addresses)
        self.assertEqual(result.returncode, 0, result.stderr)
        candidate = MODULE.configuration(self.output)
        self.assertEqual(candidate['source_revision'], 'b' * 40)
        self.assertEqual(candidate['default_provider'], self.base['default_provider'])
        self.assertEqual(candidate['default_model'], self.base['default_model'])
        self.assertEqual(candidate['providers'][:-1], self.base['providers'])
        self.assertEqual(candidate['providers'][-1], {
            **registration_fixture(), 'schema': 'kodex.model-provider/v1', 'managed_by': 'git',
            'source_revision': 'b' * 40, 'address_cidrs': list(addresses), 'engine': 'opencode',
            'engine_version': '2.4.6', 'tool_mode': 'managed_mcp',
        })
        self.assertEqual(self.configuration.read_bytes(), installed_bytes)
        self.assertEqual(self.registration.read_bytes(), registration_bytes)
        self.assertEqual(self.output.stat().st_mode & 0o777, 0o600)
        written = self.output.read_bytes()
        inode = self.output.stat().st_ino

        self.assertEqual(self.command(*addresses).returncode, 0)
        self.assertEqual(self.output.read_bytes(), written)
        self.assertEqual(self.output.stat().st_ino, inode)
        repeat = self.directory / 'repeated.json'
        self.assertEqual(self.command(*addresses, configuration=self.output, output=repeat).returncode, 0)
        self.assertEqual(repeat.read_bytes(), written)
        self.assertNotEqual(self.command('8.8.4.4/32', configuration=self.output, output=repeat).returncode, 0)
        self.assertEqual(repeat.read_bytes(), written)

        self.assertNotEqual(self.command('8.8.4.4/32').returncode, 0)
        self.assertEqual(self.output.read_bytes(), written)
        self.assertNotEqual(self.command(*addresses, configuration=self.output, output=self.output).returncode, 0)

    def test_prepare_registration_replays_route_after_another_catalog_release(self):
        addresses = ('8.8.8.8/32',)
        prepared = self.command(*addresses)
        self.assertEqual(prepared.returncode, 0, prepared.stderr)
        candidate = MODULE.configuration(self.output)
        subsequent_catalog = self.directory / 'subsequent-catalog.json'
        candidate['source_revision'] = 'c' * 40
        candidate['providers'].append({**provider_fixture(), 'provider_id': 'another-gateway'})
        candidate['default_provider'] = 'opencode-another-gateway'
        subsequent_catalog.write_text(json.dumps(candidate), encoding='utf-8')
        replay = self.directory / 'replay.json'

        bad_revision = self.command(*addresses, configuration=subsequent_catalog, output=replay, revision='invalid')
        self.assertNotEqual(bad_revision.returncode, 0)
        self.assertFalse(replay.exists())
        repeated = self.command(*addresses, configuration=subsequent_catalog, output=replay, revision='d' * 40)
        self.assertEqual(repeated.returncode, 0, repeated.stderr)
        self.assertEqual(MODULE.configuration(replay), candidate)

        variants = (
            ('url', {'base_url': 'https://different.example.com/v1'}, addresses),
            ('version', {'route_version': '0.8.5'}, addresses),
            ('pins', {}, ('8.8.4.4/32',)),
        )
        for variant, changed, supplied_addresses in variants:
            with self.subTest(variant=variant):
                self.registration.write_text(json.dumps({**registration_fixture(), **changed}), encoding='utf-8')
                rejected_output = self.directory / f'rejected-{variant}.json'
                rejected = self.command(*supplied_addresses, configuration=subsequent_catalog, output=rejected_output,
                                        revision='d' * 40)
                self.assertNotEqual(rejected.returncode, 0)
                self.assertFalse(rejected_output.exists())
                self.assertEqual(MODULE.configuration(replay), candidate)

    def test_prepare_registration_preserves_reasoning_in_immutable_render(self):
        cases = {
            'CHAT_COMPLETIONS': {'reasoning_effort': {'allowed_efforts': ['high', 'low', 'medium'], 'default_effort': 'low'}},
            'RESPONSES': {'reasoning_effort': {
                'allowed_efforts': ['max', 'none', 'minimal', 'low', 'medium', 'high', 'xhigh'], 'default_effort': 'xhigh',
            }},
            'MESSAGES': {'thinking_budget_tokens': 2048},
        }
        prepared = self.configuration
        expected = {}
        for api, settings in cases.items():
            provider_id = 'candidate-' + api.lower().replace('_', '-')
            request = {**registration_fixture(), 'provider_id': provider_id, 'api': api}
            request['models'] = [
                {**request['models'][0], 'maximum_output_tokens': 4097, **settings},
                {**request['models'][0], 'id': 'vendor/no-reasoning'},
            ]
            self.registration.write_text(json.dumps(request), encoding='utf-8')
            output = self.directory / f'{provider_id}.json'
            result = self.command('8.8.8.8/32', configuration=prepared, output=output)
            self.assertEqual(result.returncode, 0, (api, result.stderr))
            prepared = output
            expected[provider_id] = request['models']

        candidate = MODULE.configuration(prepared)
        self.assertEqual(candidate['providers'][:len(self.base['providers'])], self.base['providers'])
        self.assertEqual(
            {route['provider_id']: route['models'] for route in candidate['providers'] if route['provider_id'] in expected},
            expected,
        )
        self.assertEqual(candidate['default_provider'], self.base['default_provider'])
        self.assertEqual(candidate['default_model'], self.base['default_model'])

        resources, _ = release_overlay_fixture()
        rendered = self.directory / 'release.yaml'
        rendered.write_text(MODULE.yaml.safe_dump_all(resources), encoding='utf-8')
        result = subprocess.run(
            ['python3', '-B', str(ROOT / 'tools/install/model-provider.py'), 'render', '--release-overlay',
             '--configuration', str(prepared), '--render', str(rendered)],
            capture_output=True, timeout=120, check=False,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        maps = [resource for resource in MODULE.yaml.safe_load_all(rendered.read_text(encoding='utf-8'))
                if resource['kind'] == 'ConfigMap']
        provider = next(item for item in maps if item['metadata']['name'].startswith('kodex-model-provider-'))
        egress = next(item for item in maps if item['metadata']['name'].startswith('egress-gateway-policy-'))
        normalized = json.dumps(candidate, ensure_ascii=False, separators=(',', ':'), sort_keys=True)
        self.assertTrue(provider['immutable'])
        self.assertEqual(provider['data']['provider.json'], normalized)
        self.assertEqual(json.loads(egress['data']['policy.json'])['spec']['modelProviderCatalog'], candidate)

    def test_prepare_registration_rejects_protocol_crossovers_and_invalid_reasoning(self):
        effort = {'reasoning_effort': {'allowed_efforts': ['low', 'high'], 'default_effort': 'high'}}
        budget = {'thinking_budget_tokens': 1024}
        schema_rejects = (
            ('MESSAGES', effort),
            ('CHAT_COMPLETIONS', budget),
            ('RESPONSES', budget),
            ('CHAT_COMPLETIONS', {'reasoning_effort': {'allowed_efforts': ['none'], 'default_effort': 'none'}}),
            ('RESPONSES', {'reasoning_effort': {'allowed_efforts': ['adaptive'], 'default_effort': 'adaptive'}}),
            ('RESPONSES', {'reasoning_effort': {'allowed_efforts': ['low', 'low'], 'default_effort': 'low'}}),
            ('RESPONSES', {'reasoning_effort': {'allowed_efforts': [], 'default_effort': 'low'}}),
            ('RESPONSES', {'reasoning_effort': {'allowed_efforts': ['low'], 'default_effort': 'low', 'extra': True}}),
            ('RESPONSES', {'reasoning_effort': {'allowed_efforts': ['low']}}),
            ('MESSAGES', {'thinking_budget_tokens': 1023}),
            ('MESSAGES', {'thinking_budget_tokens': 16001, 'maximum_output_tokens': 32768}),
            ('MESSAGES', {'thinking_budget_tokens': True}),
        )
        catalog_rejects = (
            ('RESPONSES', {'reasoning_effort': {'allowed_efforts': ['low'], 'default_effort': 'high'}}),
            ('MESSAGES', {'thinking_budget_tokens': 1024.0}),
            ('MESSAGES', {'thinking_budget_tokens': 1024, 'maximum_output_tokens': 2047}),
        )
        schema = json.loads((ROOT / 'contracts/model-provider/v1/registration.schema.json').read_text(encoding='utf-8'))
        validator = MODULE.jsonschema.Draft202012Validator(schema)
        for api, settings in (*schema_rejects, *catalog_rejects):
            with self.subTest(api=api, settings=settings):
                request = {**registration_fixture(), 'api': api}
                request['models'][0].update(settings)
                # Зависимость от соседнего поля и точное целое wire-значение проверяет каталог.
                self.assertEqual(validator.is_valid(request), (api, settings) in catalog_rejects)
                self.registration.write_text(json.dumps(request), encoding='utf-8')
                self.assertNotEqual(self.command('8.8.8.8/32').returncode, 0)
                self.assertFalse(self.output.exists())

    def test_prepare_registration_denies_reserved_pin_before_publication(self):
        result = self.command('8.8.8.8/32', '192.31.196.1/32')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(b'Model provider operation rejected', result.stderr)
        self.assertNotIn(b'192.31.196.1', result.stderr)
        self.assertFalse(self.output.exists())

    def test_registration_inputs_are_bounded_regular_and_exact(self):
        declaration = registration_fixture()
        broken = (
            {**declaration, 'address_cidrs': ['8.8.8.8/32']},
            {**declaration, 'route_version': ''},
            {**declaration, 'api': 'UNQUALIFIED_SDK'},
            {**declaration, 'base_url': 'https://models.example.com/v1?redirect=opaque'},
            {**declaration, 'models': [{**declaration['models'][0], 'maximum_output_tokens': 100000}]},
        )
        for candidate in broken:
            with self.subTest(candidate=candidate), self.assertRaises((ValueError, MODULE.jsonschema.ValidationError)):
                self.registration.write_text(json.dumps(candidate), encoding='utf-8')
                MODULE.prepare_registration(self.registration, self.configuration, 'b' * 40, ['8.8.8.8/32'], self.output)
        raw = json.dumps(declaration)
        self.registration.write_text(raw[:-1] + ', "provider_id": "other"}', encoding='utf-8')
        with self.assertRaises(ValueError):
            MODULE.prepare_registration(self.registration, self.configuration, 'b' * 40, ['8.8.8.8/32'], self.output)
        self.registration.write_bytes(b' ' * (MODULE.REGISTRATION_MAX_BYTES + 1))
        with self.assertRaises(ValueError):
            MODULE.prepare_registration(self.registration, self.configuration, 'b' * 40, ['8.8.8.8/32'], self.output)

        self.registration.write_text(raw, encoding='utf-8')
        linked = self.directory / 'linked.json'
        linked.symlink_to(self.registration)
        with self.assertRaises(OSError):
            MODULE.prepare_registration(linked, self.configuration, 'b' * 40, ['8.8.8.8/32'], self.output)
        fifo = self.directory / 'config.fifo'
        os.mkfifo(fifo)
        with self.assertRaises(ValueError):
            MODULE.prepare_registration(self.registration, fifo, 'b' * 40, ['8.8.8.8/32'], self.output)

        self.configuration.write_text('{ "providers": [], "providers": [] }', encoding='utf-8')
        with self.assertRaises(ValueError):
            MODULE.prepare_registration(self.registration, self.configuration, 'b' * 40, ['8.8.8.8/32'], self.output)
        self.assertFalse(self.output.exists())


def release_overlay_fixture():
    base = ROOT / 'deploy/k8s/base'
    egress = base / 'egress-gateway'
    resources = [MODULE.yaml.safe_load((base / name / 'deployment.yaml').read_text())
                 for name in ('control-plane', 'secret-broker', 'email-bridge', 'integration-gateway', 'egress-gateway')]
    for resource in resources:
        resource['metadata']['namespace'] = 'kodex-system'
    gateway = resources[-1]['spec']['template']
    container = next(c for c in gateway['spec']['containers'] if c['name'] == 'egress-gateway')
    digest = next(v['value'] for v in container['env'] if v['name'] == 'EGRESS_GATEWAY_EXPECTED_POLICY_DIGEST')
    name = 'egress-gateway-policy-' + digest[:12]
    gateway['metadata']['annotations']['kodex.dev/egress-policy-sha256'] = digest
    next(v for v in gateway['spec']['volumes'] if v['name'] == 'policy')['configMap']['name'] = name
    resources.append({'apiVersion': 'v1', 'kind': 'ConfigMap', 'immutable': True,
                      'metadata': {'name': name, 'namespace': 'kodex-system'},
                      'data': {'policy.json': (egress / 'policy.json').read_text()}})
    for kind in ('mail', 'integration'):
        projection = egress / kind
        resources.append(json.loads((projection / (kind + '-configmap.json')).read_text()))
        patch = json.loads((projection / (kind + '-deployment-patch.json')).read_text())['spec']['template']
        gateway['metadata']['annotations'].update(patch['metadata']['annotations'])
        container['env'].extend(patch['spec']['containers'][0]['env'])
        gateway['spec']['volumes'].extend(patch['spec']['volumes'])
    resources.extend([
        MODULE.yaml.safe_load((base / 'email-bridge/runtime.yaml').read_text()),
        next(MODULE.yaml.safe_load_all((base / 'control-plane/email-projection.yaml').read_text())),
    ])
    return resources, digest


class ModelProviderTests(unittest.TestCase):
    def test_zai_coding_plan_preset_has_exact_endpoint_and_no_cache_overrides(self):
        config = MODULE.zai_coding_plan('a' * 40, ['192.0.2.4/32'], 'glm-5.3')
        provider = config['providers'][0]
        self.assertEqual(provider['base_url'], 'https://api.z.ai/api/coding/paas/v4')
        self.assertEqual(provider['api'], 'CHAT_COMPLETIONS')
        self.assertEqual(provider['engine_version'], '2.4.6')
        self.assertEqual([model['id'] for model in provider['models']], ['glm-5.3', 'glm-5.3-flash'])
        self.assertTrue(all('cache_policy' not in model for model in provider['models']))
        with self.assertRaises(ValueError):
            MODULE.zai_coding_plan('a' * 40, ['0.0.0.0/0'], 'glm-5.3')
        with self.assertRaises(ValueError):
            MODULE.zai_coding_plan('a' * 40, ['192.0.2.4/32'], 'unknown-fallback')

    def test_zai_preset_extends_active_routes_and_preserves_default_unless_selected(self):
        base = fixture()
        with tempfile.TemporaryDirectory() as directory:
            config = Path(directory) / 'provider.json'
            original = json.dumps(base)
            config.write_text(original)
            output = Path(directory) / 'extended.json'
            command = ['python3', str(ROOT / 'tools/install/model-provider.py'), 'preset-zai-coding-plan',
                       '--configuration', str(config), '--source-revision', 'b' * 40,
                       '--address-cidr', '192.0.2.6/32']
            subprocess.run([*command, '--output', str(output)], check=True, capture_output=True, timeout=15)
            result = MODULE.configuration(output)
            self.assertEqual(result['source_revision'], 'b' * 40)
            self.assertEqual(result['default_provider'], base['default_provider'])
            self.assertEqual(result['default_model'], base['default_model'])
            self.assertEqual(result['providers'][:2], base['providers'])
            self.assertEqual(result['providers'][2]['provider_id'], 'zai-coding-plan')
            self.assertEqual(result['providers'][2]['source_revision'], 'b' * 40)
            self.assertEqual(config.read_text(), original)
            self.assertEqual(output.stat().st_mode & 0o777, 0o600)

            new_default = Path(directory) / 'new-default.json'
            subprocess.run([*command, '--default-model', 'glm-5.3-flash', '--output', str(new_default)],
                           check=True, capture_output=True, timeout=15)
            result = MODULE.configuration(new_default)
            self.assertEqual(result['default_provider'], 'opencode-zai-coding-plan')
            self.assertEqual(result['default_model'], 'glm-5.3-flash')

    def test_zai_preset_never_replaces_an_existing_route(self):
        base = fixture()
        preset = MODULE.zai_coding_plan('b' * 40, ['192.0.2.6/32'], 'glm-5.3')
        extended = MODULE.extend_with_zai_coding_plan(base, preset, False)
        self.assertEqual(MODULE.extend_with_zai_coding_plan(extended, preset, False), extended)
        same_route = MODULE.zai_coding_plan('c' * 40, ['192.0.2.6/32'], 'glm-5.3')
        next_catalog = MODULE.extend_with_zai_coding_plan(extended, same_route, False)
        self.assertEqual(next_catalog['providers'], extended['providers'])
        self.assertEqual(next_catalog['source_revision'], 'c' * 40)
        changed_egress = MODULE.zai_coding_plan('c' * 40, ['192.0.2.7/32'], 'glm-5.3')
        with self.assertRaises(ValueError):
            MODULE.extend_with_zai_coding_plan(extended, changed_egress, False)

    def test_exact_chat_and_responses_reasoning_effort_policy(self):
        value = fixture()
        provider = value['providers'][0]
        provider['api'] = 'CHAT_COMPLETIONS'
        policy = dict(allowed_efforts=['low', 'high'], default_effort='high')
        provider['models'][0]['reasoning_effort'] = policy
        self.assertEqual(MODULE.validate_configuration(value), value)

        policy['default_effort'] = 'medium'
        with self.assertRaises(ValueError):
            MODULE.validate_configuration(value)
        policy['default_effort'] = 'high'
        provider['api'] = 'RESPONSES'
        policy.update(allowed_efforts=['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'], default_effort='none')
        self.assertEqual(MODULE.validate_configuration(value), value)
        for api in ('CHAT_COMPLETIONS', 'MESSAGES', None):
            with self.subTest(api=api):
                if api is None:
                    del provider['api']
                else:
                    provider['api'] = api
                with self.assertRaises(ValueError):
                    MODULE.validate_configuration(value)
        provider['api'] = 'RESPONSES'
        policy.update(allowed_efforts=['adaptive'], default_effort='adaptive')
        with self.assertRaises(MODULE.jsonschema.ValidationError):
            MODULE.validate_configuration(value)

    def test_exact_messages_thinking_budget(self):
        value = fixture()
        provider = value['providers'][0]
        provider['api'] = 'MESSAGES'
        model = provider['models'][0]
        model.update(maximum_output_tokens=4096, thinking_budget_tokens=2048)
        self.assertEqual(MODULE.validate_configuration(value), value)
        for invalid in (False, None, 1023, 16001, 1024.5):
            with self.subTest(budget=invalid):
                model['thinking_budget_tokens'] = invalid
                with self.assertRaises(MODULE.jsonschema.ValidationError):
                    MODULE.validate_configuration(value)
        for invalid in (1024.0, 2049):
            with self.subTest(budget=invalid):
                model['thinking_budget_tokens'] = invalid
                with self.assertRaises(ValueError):
                    MODULE.validate_configuration(value)
        model['thinking_budget_tokens'] = 1024
        for api in ('RESPONSES', 'CHAT_COMPLETIONS', None):
            with self.subTest(api=api):
                if api is None:
                    del provider['api']
                else:
                    provider['api'] = api
                with self.assertRaises(ValueError):
                    MODULE.validate_configuration(value)

    def assert_role_catalog_authority(self, resources, expected_component):
        deployment = next(item for item in resources if item['kind'] == 'Deployment' and item['metadata']['name'] == 'control-plane')
        pod = deployment['spec']['template']
        container = next(item for item in pod['spec']['containers'] if item['name'] == 'control-plane')
        field = next(item for item in container['env'] if item['name'] == 'CONTROL_PLANE_DEFAULT_ROLE_IMAGE_REFERENCE')
        selector = field['valueFrom']['configMapKeyRef']
        parameters = next(item for item in resources if item['kind'] == 'ConfigMap' and item['metadata']['name'] == selector['name'])
        default_image = parameters['data'][selector['key']]
        catalog_map = next(item for item in resources if item['kind'] == 'ConfigMap' and item['metadata']['name'].startswith('kodex-role-environments-'))
        catalog_raw = catalog_map['data']['catalog.json']
        catalog = json.loads(catalog_raw)
        standard = next(item for item in catalog['environments'] if item['key'] == 'standard')
        documents = next(item for item in catalog['environments'] if item['key'] == 'documents')
        self.assertEqual(standard['baseImageReference'] + '@' + standard['baseImageDigest'], default_image)
        self.assertEqual(parameters['data']['trustedRoleBaseRepository'], standard['baseImageReference'])
        self.assertEqual(parameters['data']['trustedRoleBaseDigest'], standard['baseImageDigest'])
        for name in ('control-plane', 'role-image-builder', 'kodex-buildkit'):
            consumer = next(item for item in resources if item['kind'] == 'Deployment' and item['metadata']['name'] == name)
            annotations = consumer['spec']['template']['metadata']['annotations']
            self.assertEqual(annotations['kodex.dev/trusted-role-base-repository'], standard['baseImageReference'])
            if name != 'control-plane':
                self.assertEqual(annotations['kodex.dev/trusted-role-base-digest'], standard['baseImageDigest'])
            if name == 'role-image-builder':
                container = next(item for item in consumer['spec']['template']['spec']['containers'] if item['name'] == name)
                reference = next(item for item in container['env'] if item['name'] == 'ROLE_IMAGE_BUILDER_TRUSTED_ROLE_BASE_REPOSITORY')
                self.assertEqual(reference['valueFrom']['fieldRef']['fieldPath'], "metadata.annotations['kodex.dev/trusted-role-base-repository']")
        self.assertEqual(standard['baseImageReference'], 'pull.example.invalid/kodex/' + expected_component)
        self.assertEqual(documents['baseImageReference'], 'pull.example.invalid/kodex/role-base-documents')
        self.assertEqual(documents['available'], expected_component == 'agent-runner')
        buildkit = next(r for r in resources if r['kind'] == 'Deployment' and r['metadata']['name'] == 'kodex-buildkit')
        config = next(r for r in resources if r['kind'] == 'ConfigMap' and r['metadata']['name'] == 'kodex-buildkit-config')['data']['buildkitd.toml']
        self.assertEqual(buildkit['spec']['template']['metadata']['annotations']['kodex.dev/buildkit-config-sha256'], hashlib.sha256(config.encode()).hexdigest())
        transport = tomllib.loads(config)['registry']['pull.example.invalid']
        self.assertNotIn('http', transport); self.assertNotIn('insecure', transport)
        self.assertEqual(transport['ca'], ['/var/run/secrets/kodex/buildkit/tls/pull-ca.pem'])
        self.assertEqual(len(transport['keypair']), 1)
        digest = hashlib.sha256(catalog_raw.encode()).hexdigest()
        self.assertTrue(catalog_map['immutable'])
        self.assertEqual(catalog_map['metadata']['name'], 'kodex-role-environments-' + digest[:12])
        self.assertEqual(pod['metadata']['annotations']['kodex.dev/role-environments-sha256'], digest)

    def test_secret_is_file_only_and_configuration_is_closed(self):
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            config, key, output = directory / 'provider.json', directory / 'key', directory / 'auth.json'
            config.write_text(json.dumps(fixture()))
            key.write_text('synthetic-gateway-key')
            key.chmod(0o600)
            value = MODULE.configuration(config)
            MODULE.prepare_auth(value, key, output)
            secret = json.loads(output.read_text())
            self.assertEqual(secret['auth_mode'], 'gateway-api-key')
            self.assertEqual(secret['provider_definition_key'], 'opencode-test-gateway')
            self.assertEqual(output.stat().st_mode & 0o777, 0o600)
            first = output.read_bytes()
            MODULE.prepare_auth(value, key, output)
            self.assertEqual(first, output.read_bytes())
            self.assertRegex(secret['cache_namespace_key'], r'^[a-f0-9]{64}$')
            key.write_text('synthetic-other-key')
            with self.assertRaises(ValueError):
                MODULE.prepare_auth(value, key, output)
            self.assertEqual(first, output.read_bytes())
            invalid = fixture()
            invalid['API_KEY'] = 'synthetic-gateway-key'
            config.write_text(json.dumps(invalid))
            with self.assertRaises(Exception):
                MODULE.configuration(config)

    def test_catalog_rejects_ambiguous_defaults_sources_and_shared_host_pins(self):
        import copy
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary) / 'catalog.json'
            invalid = [provider_fixture()]
            for mutate in (
                lambda c: c.update(default_provider='opencode-missing'),
                lambda c: c.update(default_model='missing-model'),
                lambda c: c['providers'][1].update(provider_id=c['providers'][0]['provider_id']),
                lambda c: c.update(source_revision='invalid'),
                lambda c: c['providers'][1].update(source_revision='invalid'),
                lambda c: c['providers'][1].update(base_url=c['providers'][0]['base_url']),
                lambda c: c.update(unregistered=True),
            ):
                candidate = copy.deepcopy(fixture())
                mutate(candidate)
                invalid.append(candidate)
            for candidate in invalid:
                path.write_text(json.dumps(candidate))
                with self.assertRaises(Exception):
                    MODULE.configuration(path)
            candidate = fixture()
            candidate['providers'][1]['base_url'] = candidate['providers'][0]['base_url'] + '/second'
            candidate['providers'][1]['address_cidrs'] = candidate['providers'][0]['address_cidrs'][:]
            path.write_text(json.dumps(candidate))
            self.assertEqual(MODULE.configuration(path), candidate)
            path.write_text(json.dumps(candidate).replace('"managed_by": "git"', '"managed_by": "git", "managed_by": "git"', 1))
            with self.assertRaises(ValueError):
                MODULE.configuration(path)

    def test_auth_reapply_rejects_missing_namespace_without_rewriting(self):
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            key, output = directory / 'key', directory / 'auth.json'
            key.write_text('synthetic-gateway-key')
            key.chmod(0o600)
            MODULE.prepare_auth(fixture(), key, output)
            value = json.loads(output.read_text())
            value.pop('cache_namespace_key')
            output.write_text(json.dumps(value))
            before = output.read_bytes()
            with self.assertRaises(ValueError):
                MODULE.prepare_auth(fixture(), key, output)
            self.assertEqual(before, output.read_bytes())

    def test_unsupported_role_base_engine_is_rejected_before_render(self):
        with tempfile.TemporaryDirectory()as temporary:
            directory=Path(temporary);lock=directory/'lock.json';lock.write_text('{"role_base_runtime_engine":"codex"}')
            config=directory/'provider.json';config.write_text(json.dumps(fixture()))
            value=subprocess.run([str(ROOT/'tools/release/render-web-only.sh'),'--lock',str(lock),'--lock-sha256',hashlib.sha256(lock.read_bytes()).hexdigest(),
                '--output',str(directory/'render.yaml'),'--public-host','console.example.invalid','--public-origin','https://console.example.invalid','--model-provider-configuration',str(config),'--model-provider-default-model','vendor/model-v1'],capture_output=True,timeout=15)
            self.assertNotEqual(value.returncode,0)
            self.assertIn(b'OpenCode requires a matching role-base runtime profile',value.stderr)

    def test_release_overlay_rebinds_base_policy_and_consumers_without_broadening_network(self):
        import egress_bootstrap_projection as egress
        import native_integration_egress as native

        resources, old_digest = release_overlay_fixture()
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            output, config = directory / 'release.yaml', directory / 'provider.json'
            untouched = {'apiVersion': 'v1', 'kind': 'ConfigMap', 'immutable': True,
                         'metadata': {'name': 'synthetic-foreign-policy', 'namespace': 'kodex-system'},
                         'data': {'policy.json': '{}'}}
            resources.append(untouched)
            output.write_text(MODULE.yaml.safe_dump_all(resources))
            config.write_text(json.dumps(fixture()))
            args = ['python3', '-B', str(ROOT / 'tools/install/model-provider.py'), 'render', '--release-overlay',
                    '--configuration', str(config), '--render', str(output)]
            subprocess.run(args, check=True, capture_output=True, timeout=120)
            rendered = list(MODULE.yaml.safe_load_all(output.read_text()))
            self.assertIn(untouched, rendered)
            self.assertEqual(native.container(rendered, 'integration-gateway'), native.container(resources, 'integration-gateway'))
            template, container = native.container(rendered, 'egress-gateway')
            env = {value['name']: value['value'] for value in container['env'] if 'value' in value}
            digest = env['EGRESS_GATEWAY_EXPECTED_POLICY_DIGEST']
            revision = env['EGRESS_GATEWAY_EXPECTED_POLICY_REVISION']
            self.assertNotEqual(digest, old_digest)
            self.assertEqual(template['metadata']['annotations']['kodex.dev/egress-policy-sha256'], digest)
            name = next(v for v in template['spec']['volumes'] if v['name'] == 'policy')['configMap']['name']
            self.assertEqual(name, 'egress-gateway-policy-' + digest[:12])
            new = native.selected(rendered, 'ConfigMap', name)
            old = native.selected(resources, 'ConfigMap', 'egress-gateway-policy-' + old_digest[:12])
            self.assertTrue(new['immutable'])
            original = json.loads(old['data']['policy.json'])
            final = json.loads(new['data']['policy.json'])
            hosts = [{'hostname': name, 'port': 443} for name in ('gateway.example.invalid', 'second.example.invalid')]
            original['spec']['destinations'].extend(hosts)
            original['spec']['modelProviderCatalog'] = fixture()
            self.assertEqual(final, original)
            self.assertEqual(egress.bind_owner_policy(rendered), rendered)
            for kind in ('mail', 'integration'):
                volume = next(v for v in template['spec']['volumes'] if v['name'] == kind + '-policy')
                projection = native.selected(rendered, 'ConfigMap', volume['configMap']['name'])
                raw = projection['data'][kind + '-policy.json']
                self.assertEqual(json.loads(raw)['gatewayPolicyDigest'], digest)
                self.assertEqual(hashlib.sha256(raw.encode()).hexdigest(), env['EGRESS_GATEWAY_' + kind.upper() + '_POLICY_DIGEST'])

            policy = directory / 'policy.json'
            policy.write_text(new['data']['policy.json'])
            startup = ['./cmd/integration-projection', '-policy', str(policy), '-revision', revision]
            egress.run_producer([*startup, '-digest', digest, '-output', str(directory / 'accepted')])
            rejected = subprocess.run(['go', 'run', *startup, '-digest', old_digest, '-output', str(directory / 'rejected')],
                                      cwd=ROOT / 'services/external/egress-gateway', env={**os.environ, 'GOWORK': 'off'},
                                      capture_output=True, timeout=120)
            self.assertNotEqual(rejected.returncode, 0)
            self.assertIn(b'policy digest does not match expected digest', rejected.stderr)
            self.assertFalse((directory / 'rejected').exists())

            drift = copy.deepcopy(resources)
            drift_policy = native.selected(drift, 'ConfigMap', 'egress-gateway-policy-' + old_digest[:12])
            changed = json.loads(drift_policy['data']['policy.json'])
            changed['spec']['destinations'].append({'hostname': 'drift.example.invalid', 'port': 443})
            drift_policy['data']['policy.json'] = json.dumps(changed)
            native_document = {'schema': native.SCHEMA, 'generation': 1, 'gateway_policy_digest': old_digest,
                               'destinations': [{'hostname': 'gitlab.example.invalid', 'port': 443, 'address_cidrs': ['10.77.0.4/32']}]}
            for baseline, error in ((drift, 'previous base policy digest differs'),
                                    (native.transform(resources, native_document), 'NATIVE_BASE_POLICY_MISMATCH')):
                with self.subTest(error=error):
                    output.write_text(MODULE.yaml.safe_dump_all(baseline))
                    before = output.read_bytes()
                    with self.assertRaisesRegex(ValueError, error):
                        MODULE.render(fixture(), output, '', release_overlay=True)
                    self.assertEqual(output.read_bytes(), before)

    def test_complete_optional_render_binds_images_provider_and_egress(self):
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            inventory = json.loads((ROOT / 'tools/release/images.json').read_text())['images']
            lock = {'role_base_runtime_engine': 'opencode', 'schema_version': 2, 'profile': 'web-only', 'source_sha': 'b' * 40, 'build_run_id': 'local',
                    'registry': {'push': 'ghcr.io', 'node_pull': 'pull.example.invalid', 'repository_prefix': 'kodex'},
                    'images': [{'component': item['component'], 'repository': 'kodex/' + item['component'],
                                'digest': 'sha256:' + 'c' * 64,
                                'pull_ref': 'pull.example.invalid/kodex/' + item['component'] + '@sha256:' + 'c' * 64} for item in inventory],
                    'external_images': [{'component': 'admission-tools', 'digest': 'sha256:' + 'd' * 64,
                                         'pull_ref': 'tools.example.invalid/admission@sha256:' + 'd' * 64}],
                    'role_image_input': {'repository': 'kodex/role-image-inputs', 'manifest_digest': 'sha256:' + 'e' * 64,
                                         'payload_sha256': 'f' * 64, 'source_sha256': 'a' * 64,
                                         'pull_ref': 'pull.example.invalid/kodex/role-image-inputs@sha256:' + 'e' * 64}}
            lock_path, output, config = directory / 'lock.json', directory / 'render.yaml', directory / 'provider.json'
            lock_path.write_text(json.dumps(lock))
            preset = MODULE.zai_coding_plan('b' * 40, ['192.0.2.6/32'], 'glm-5.3')
            catalog = MODULE.extend_with_zai_coding_plan(fixture(), preset, False)
            config.write_text(json.dumps(catalog))
            authority=directory/'authority.json';authority.write_text(json.dumps({'schema':'kodex.authority-registry/v1','source_revision':1}))
            args = [str(ROOT / 'tools/release/render-web-only.sh'), '--lock', str(lock_path), '--lock-sha256', hashlib.sha256(lock_path.read_bytes()).hexdigest(),
                    '--output', str(output), '--public-host', 'console.example.invalid', '--public-origin', 'https://console.example.invalid',
                    '--oidc-issuer', 'https://sso.example.invalid/realms/test', '--oidc-jwks-url', 'https://sso.example.invalid/realms/test/protocol/openid-connect/certs',
                    '--oidc-connect-address', 'keycloak.kodex-identity.svc:8443', '--oidc-tls-server-name', 'sso.example.invalid',
                    '--promoted-pull-host', 'pull.example.invalid', '--kubernetes-api-service-cidr', '192.0.2.10/32',
                    '--kubernetes-api-endpoint-cidrs', '192.0.2.11/32', '--kubernetes-api-endpoint-ports', '6443', '--ingress-class', 'nginx',
                    '--cluster-issuer', 'test-issuer', '--ingress-namespace', 'ingress-nginx', '--ingress-pod-name', 'ingress-nginx',
                    '--oidc-namespace', 'kodex-identity', '--oidc-pod-name', 'keycloak', '--oidc-pod-component', 'identity', '--oidc-target-port', '8443',
                    '--model-provider-configuration', str(config), '--model-provider-default-model', 'vendor/model-v1', '--disable-observability', '--disable-monitoring-resources', '--authority-registry-configuration', str(authority)]
            result = subprocess.run(args, cwd=ROOT, capture_output=True, timeout=150,
                                    env={**os.environ, 'GOMAXPROCS': '2', 'GOFLAGS': '-p=1', 'GOWORK': 'off'})
            self.assertEqual(result.returncode, 0, (result.stdout + result.stderr).decode()[-3000:])
            resources = [item for item in MODULE.yaml.safe_load_all(output.read_text()) if item]
            self.assertFalse(any(item['apiVersion'] == 'monitoring.coreos.com/v1' for item in resources))
            authority_cm=next(item for item in resources if item['kind']=='ConfigMap'and item['metadata']['name']=='internal-rpc-authority-publisher-target-registry')
            self.assertEqual(MODULE.yaml.safe_load(authority_cm['data']['key-delivery-targets.yaml'])['source_revision'],1)
            for item in resources:
                if item['kind'] in ('Deployment', 'StatefulSet', 'DaemonSet', 'Job'):
                    for container in item['spec']['template']['spec']['containers']:
                        self.assertIn(dict(name='OTEL_SDK_DISABLED', value='true'), container['env'])
            projections = [item for item in resources if item['kind'] == 'ConfigMap' and item['metadata']['name'].startswith('kodex-model-provider-')]
            self.assertEqual(len(projections), 1)
            self.assertEqual(json.loads(projections[0]['data']['provider.json']), catalog)
            self.assertTrue(projections[0]['immutable'])
            self.assertTrue(all(item['metadata'].get('labels',{}).get('app.kubernetes.io/part-of')=='kodex' for item in resources if item['kind']!='Secret'))
            for identity in ('control-plane', 'secret-broker'):
                deployment = next(item for item in resources if item['kind'] == 'Deployment' and item['metadata']['name'] == identity)
                pod = deployment['spec']['template']['spec']
                container = next(item for item in pod['containers'] if item['name'] == identity)
                env = {item['name']: item.get('value') for item in container['env']}
                self.assertIn(identity.upper().replace('-', '_') + '_MODEL_PROVIDER_CONFIGURATION_FILE', env)
                self.assertTrue(any(item.get('configMap', {}).get('name') == projections[0]['metadata']['name'] for item in pod['volumes']))
            policy = next(json.loads(item['data']['policy.json']) for item in resources if item['kind'] == 'ConfigMap' and item['metadata']['name'].startswith('egress-gateway-policy-'))
            self.assertEqual(policy['spec']['modelProviderCatalog'], catalog)
            for host in ('gateway.example.invalid', 'second.example.invalid', 'api.z.ai',
                         'ghcr.io', 'pkg-containers.githubusercontent.com'):
                self.assertIn({'hostname': host, 'port': 443}, policy['spec']['destinations'])
            from referencing import Registry, Resource
            import jsonschema
            schemas = [json.loads((ROOT / path).read_text()) for path in (
                'contracts/runtime-controller/v10/agent-runner-input.schema.json',
                'contracts/model-provider/v1/catalog.schema.json',
            )]
            registry = Registry().with_resources((item['$id'], Resource.from_contents(item)) for item in schemas)
            policy_schema = json.loads((ROOT / 'contracts/egress/v1/egress-gateway-policy.schema.json').read_text())
            jsonschema.Draft202012Validator(policy_schema, registry=registry).validate(policy)

            gateway = next(item for item in resources if item['kind'] == 'Deployment' and item['metadata']['name'] == 'egress-gateway')
            container = next(item for item in gateway['spec']['template']['spec']['containers'] if item['name'] == 'egress-gateway')
            environment = {item['name']: item.get('value') for item in container['env']}
            owner = next(item for item in resources if item['kind'] == 'Deployment' and item['metadata']['name'] == 'control-plane')
            owner_container = next(item for item in owner['spec']['template']['spec']['containers'] if item['name'] == 'control-plane')
            owner_env = {item['name']: item.get('value') for item in owner_container['env']}
            self.assertEqual(owner_env['CONTROL_PLANE_EMAIL_GATEWAY_POLICY_DIGEST'], environment['EGRESS_GATEWAY_EXPECTED_POLICY_DIGEST'])
            for kind in ('mail', 'integration'):
                projection = next(item for item in resources if item['kind'] == 'ConfigMap' and kind + '-policy.json' in item.get('data', {}))
                raw = projection['data'][kind + '-policy.json']
                self.assertEqual(json.loads(raw)['gatewayPolicyDigest'], environment['EGRESS_GATEWAY_EXPECTED_POLICY_DIGEST'])
                self.assertEqual(hashlib.sha256(raw.encode()).hexdigest(), environment['EGRESS_GATEWAY_' + kind.upper() + '_POLICY_DIGEST'])
                volume = next(item for item in gateway['spec']['template']['spec']['volumes'] if item['name'] == kind + '-policy')
                self.assertEqual(volume['configMap']['name'], projection['metadata']['name'])
            import copy, egress_bootstrap_projection
            self.assertEqual(egress_bootstrap_projection.bind_owner_policy(resources), resources)
            for workload, field_name in (
                ('control-plane', 'CONTROL_PLANE_EMAIL_GATEWAY_POLICY_DIGEST'),
                ('egress-gateway', 'EGRESS_GATEWAY_EXPECTED_POLICY_DIGEST'),
            ):
                for variant in ('duplicate', 'missing', 'valueFrom', 'malformed', 'namespace'):
                    invalid = copy.deepcopy(resources)
                    deployment = next(r for r in invalid if r['kind'] == 'Deployment' and r['metadata']['name'] == workload)
                    env = next(c for c in deployment['spec']['template']['spec']['containers'] if c['name'] == workload)['env']
                    entry = next(e for e in env if e['name'] == field_name)
                    if variant == 'duplicate':
                        env.append(copy.deepcopy(entry))
                    elif variant == 'missing':
                        env.remove(entry)
                    elif variant == 'valueFrom':
                        entry['valueFrom'] = {'fieldRef': {'fieldPath': 'metadata.name'}}
                    elif variant == 'malformed':
                        entry['value'] = 'invalid'
                    else:
                        deployment['metadata']['namespace'] = 'foreign'
                    with self.subTest(workload=workload, variant=variant), self.assertRaises(ValueError):
                        egress_bootstrap_projection.bind_owner_policy(invalid)
            nonempty = copy.deepcopy(resources)
            projection = next(item for item in nonempty if item['kind'] == 'ConfigMap' and 'integration-policy.json' in item.get('data', {}))
            policy_document = json.loads(projection['data']['integration-policy.json'])
            policy_document['generation'] = 2
            projection['data']['integration-policy.json'] = json.dumps(policy_document)
            with self.assertRaisesRegex(ValueError, 'empty bootstrap'):
                egress_bootstrap_projection.bind(nonempty)
            first_render = output.read_bytes()
            MODULE.render(catalog, output, 'vendor/model-v1')
            self.assertEqual(first_render, output.read_bytes())
            role_catalog = next(json.loads(item['data']['catalog.json']) for item in resources if item['kind'] == 'ConfigMap' and item['metadata']['name'].startswith('kodex-role-environments-'))
            standard = next(item for item in role_catalog['environments'] if item['key'] == 'standard')
            self.assertTrue(standard['baseImageReference'].endswith('/agent-runner'))
            self.assert_role_catalog_authority(resources, 'agent-runner')
            import provider_sandbox_profile
            for selected in (provider_sandbox_profile.PROFILE, ''):
                policy_arguments = ['--image-policy-inputs-mode', 'versioned'] if selected == provider_sandbox_profile.PROFILE else []
                rendered = subprocess.run(args + ['--provider-apparmor-profile', selected] + policy_arguments, cwd=ROOT, capture_output=True, timeout=150,
                                          env={**os.environ, 'GOMAXPROCS': '2', 'GOFLAGS': '-p=1', 'GOWORK': 'off'})
                self.assertEqual(rendered.returncode, 0, 'optional provider sandbox render failed')
                actual = list(filter(None, MODULE.yaml.safe_load_all(output.read_text())))
                expected = provider_sandbox_profile.transform(resources, selected)
                if policy_arguments:
                    import copy, image_policy_inputs, promoted_registry
                    expected = image_policy_inputs.transform(expected, 'versioned')
                    self.assertTrue(image_policy_inputs.validate_render(actual))
                    self.assertEqual(promoted_registry.bind(copy.deepcopy(actual), lock), actual)
                self.assertEqual(actual, expected)
                self.assertEqual(provider_sandbox_profile.active(actual), selected)
            # Без каталога inference остаётся недоступен; образ исполнения остаётся OpenCode.
            baseline_args = list(args)
            for option in ('--model-provider-configuration', '--model-provider-default-model'):
                index = baseline_args.index(option)
                del baseline_args[index:index + 2]
            lock.pop('role_base_runtime_engine')
            lock['registry']['repository_prefix'] = 'synthetic-source'
            for image in lock['images']:
                image['repository'] = 'synthetic-source/' + image['component']
                image['pull_ref'] = lock['registry']['node_pull'] + '/' + image['repository'] + '@' + image['digest']
            lock['role_image_input']['repository'] = 'synthetic-source/role-image-inputs'
            lock['role_image_input']['pull_ref'] = lock['registry']['node_pull'] + '/' + lock['role_image_input']['repository'] + '@' + lock['role_image_input']['manifest_digest']
            lock_path.write_text(json.dumps(lock))
            baseline_args[baseline_args.index('--lock-sha256') + 1] = hashlib.sha256(lock_path.read_bytes()).hexdigest()
            baseline = subprocess.run(baseline_args, cwd=ROOT, capture_output=True, timeout=150,
                                      env={**os.environ, 'GOMAXPROCS': '2', 'GOFLAGS': '-p=1', 'GOWORK': 'off'})
            self.assertEqual(baseline.returncode, 0, (baseline.stdout + baseline.stderr).decode()[-3000:])
            baseline_resources = list(filter(None, MODULE.yaml.safe_load_all(output.read_text())))
            self.assert_role_catalog_authority(baseline_resources, 'agent-runner')
            self.assertFalse(any(item['kind'] == 'ConfigMap' and item['metadata']['name'].startswith('kodex-model-provider-') for item in baseline_resources))


if __name__ == '__main__':
    unittest.main()
