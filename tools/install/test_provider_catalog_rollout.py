"""Проверяет штатный append-only рендер, fences и возобновление установки без кластера."""

from contextlib import nullcontext
import copy
import json
import subprocess
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import uuid

import yaml

import provider_catalog_rollout as rollout
import provider_catalog_request as request_owner
from deployment_profile import Rejected
from portable_state import seal
from test_model_provider import fixture, registration_fixture, live_egress_fixture


SOURCE = 'b' * 40
REQUEST = 'preg_' + 'e' * 24
CLUSTER = {'clusterUID': str(uuid.UUID(int=14)), 'namespaceUID': str(uuid.UUID(int=15))}
MAINTENANCE = {'maintenanceID': 'maintenance-fixture', 'deploymentUID': 'api-fixture', 'serviceUID': 'service-fixture'}


def resource_metadata(resource, index):
    resource['metadata'].update(uid=str(uuid.UUID(int=index)), resourceVersion=str(index), namespace=rollout.NAMESPACE)


def setup_publication(directory):
    manifests, _ = live_egress_fixture()
    previous = fixture()
    rendered = directory / 'baseline.yaml'
    rendered.write_text(yaml.safe_dump_all(manifests))
    rollout.installer.render(previous, rendered, '')
    resources = list(yaml.safe_load_all(rendered.read_text()))
    deployments = {item['metadata']['name']: item for item in resources if item['kind'] == 'Deployment'
                   and item['metadata']['name'] in rollout.COMPONENTS}
    for index, deployment in enumerate(deployments.values(), 1):
        resource_metadata(deployment, index)
        deployment['metadata'].setdefault('labels', {})['app.kubernetes.io/part-of'] = 'kodex'
        deployment['spec']['replicas'] = 1
    initial = next(item for item in resources if item['metadata']['name'].startswith(rollout.installer.CATALOG_CONFIGMAP_PREFIX))
    base = next(item for item in resources if item['metadata']['name'].startswith('egress-gateway-policy-'))
    resource_metadata(initial, 10)
    resource_metadata(base, 11)
    request = registration_fixture()
    _, fingerprint = rollout.registration(request)
    profile = {**request, 'schema': 'kodex.model-provider/v1', 'managed_by': 'git', 'source_revision': SOURCE,
               'engine': 'opencode', 'engine_version': '2.4.6', 'tool_mode': 'managed_mcp', 'address_cidrs': ['8.8.8.8/32']}
    candidate = {**previous, 'providers': [*previous['providers'], profile], 'source_revision': SOURCE}
    catalog, desired = rollout.desired_rollout(deployments, base, candidate, directory)
    plan = {'schema': rollout.PLAN_SCHEMA, 'context': 'synthetic', **CLUSTER, 'sourceSha': SOURCE, 'definitionKey': 'opencode-candidate-gateway',
            'registrationSha256': fingerprint, 'requestRef': REQUEST, 'requestVersion': 1, 'operatorTLSProofSha256': 'c' * 64, 'replay': False, 'deployments': desired,
            'basePolicy': {'name': base['metadata']['name'], 'uid': base['metadata']['uid'], 'seal': seal(base),
                           'digest': rollout.egress_base_digest(deployments['egress-gateway'])},
            'priorCatalog': {'name': initial['metadata']['name'], 'uid': initial['metadata']['uid'],
                             'sha256': rollout.digest(initial['data']['provider.json'].encode())}, 'catalog': catalog, 'postgres': {}}
    return plan, deployments, initial, base


class FakeFence:
    io_lock = nullcontext()

    def send(self, sql):
        if not any(table in sql for table in ('installation_maintenance', 'provider_model_catalog_tasks')):
            raise AssertionError('unexpected SQL')

    def line(self):
        return b't'

    def before_write(self):
        pass

    def ping(self):
        pass


class FakeInstallation:
    context = 'synthetic'
    kubeconfig = Path('/synthetic/config')

    def __init__(self, deployments, initial, base):
        self.deployments = copy.deepcopy(deployments)
        self.configmaps = {item['metadata']['name']: item for item in (initial, base)}
        self.actions = []
        self.unknown = False
        self.applied_before_unknown = True
        self.before_effect = lambda: None
        self.broker_depends_on_plane = False
        self.broker_ready = True
        self.alter_inventory = lambda replicasets, pods: None
        self.alter_scoped_read = lambda resources: None
        self.scoped_reads = []

    def call(self, args, value=None):
        if args[:3] == ['-n', rollout.NAMESPACE, 'get']:
            if args[3] == 'replicasets.apps,pods':
                assert args[-1].startswith('jsonpath=')
                replicasets, pods = self.inventory()
                self.alter_inventory(replicasets, pods)
                lines = []
                for resource in replicasets + pods:
                    info = resource['metadata']
                    lines.append('\t'.join((resource['kind'], info['name'], info['uid'], info['resourceVersion'],
                                            info['namespace'], info.get('labels', {}).get(rollout.LABEL, ''),
                                            json.dumps(info['ownerReferences']))))
                return '\n'.join(lines).encode()
            if args[3].startswith(('replicasets.apps/', 'pods/')):
                replicasets, pods = self.inventory()
                self.alter_inventory(replicasets, pods)
                requested = args[3:-2]
                self.scoped_reads.extend(requested)
                items = [item for key, group in (('replicasets.apps', replicasets), ('pods', pods)) for item in group
                         if key + '/' + item['metadata']['name'] in requested]
                self.alter_scoped_read(items)
                return rollout.compact({'kind': 'List', 'items': items})
            if args[3] in ('replicasets.apps', 'pods'):
                replicasets, pods = self.inventory()
                self.alter_inventory(replicasets, pods)
                return rollout.compact({'items': replicasets if args[3] == 'replicasets.apps' else pods})
            kind, name = args[3].split('/')
            resource = self.deployments.get(name) if kind == 'deployment.apps' else self.configmaps.get(name)
            if resource is None and '--ignore-not-found' in args:
                return b''
            if resource is not None:
                if kind == 'deployment.apps':
                    resource = self.observed_deployment(name)
                return rollout.compact(resource)
        if args[2] == 'create':
            action = 'catalog'
        elif args[2] == 'patch':
            name = args[3].split('/')[1]
            action = 'stop-control-plane' if value[-1].get('value') == 0 else name
        else:
            raise AssertionError('unexpected scope')
        if '--dry-run=server' in args:
            return b''
        self.before_effect()
        self.actions.append(action)
        if self.unknown and not self.applied_before_unknown:
            raise Rejected('UNKNOWN')
        if action == 'catalog':
            resource = copy.deepcopy(value)
            resource_metadata(resource, 12)
            self.configmaps[resource['metadata']['name']] = resource
        else:
            resource = self.deployments[name]
            for change in value:
                paths = change['path'].split('/')[1:]
                parent = resource
                for item in paths[:-1]:
                    parent = parent[int(item)] if isinstance(parent, list) else parent[item]
                if change['op'] == 'test':
                    if parent[paths[-1]] != change['value']:
                        raise Rejected('CAS_DRIFT')
                else:
                    parent[paths[-1]] = change['value']
            resource['metadata']['resourceVersion'] += '1'
            resource['metadata'].setdefault('annotations', {})['deployment.kubernetes.io/revision'] = '2'
            if action == 'stop-control-plane' and self.broker_depends_on_plane:
                self.broker_ready = False
        if self.unknown:
            self.unknown = False
            raise Rejected('UNKNOWN')
        return b''

    def observed_deployment(self, name):
        resource = copy.deepcopy(self.deployments[name])
        replicas = resource['spec']['replicas']
        ready = 0 if name == 'secret-broker' and not self.broker_ready else replicas
        resource['metadata']['generation'] = 1
        resource['status'] = {'observedGeneration': 1, 'replicas': replicas, 'updatedReplicas': replicas,
                              'readyReplicas': ready, 'availableReplicas': ready}
        return resource

    def inventory(self):
        replicasets, pods = [], []
        for index, (name, resource) in enumerate(self.deployments.items(), 1):
            replicas = resource['spec']['replicas']
            replica = {'apiVersion': 'apps/v1', 'kind': 'ReplicaSet', 'metadata': {'name': name + '-fixture',
                       'ownerReferences': [{'apiVersion': 'apps/v1', 'kind': 'Deployment', 'name': name,
                                            'uid': resource['metadata']['uid'], 'controller': True}]},
                       'spec': {'replicas': replicas}, 'status': {'replicas': replicas}}
            resource_metadata(replica, 100 + index)
            replicasets.append(replica)
            if replicas == 0:
                continue
            ready = name != 'secret-broker' or self.broker_ready
            spec = copy.deepcopy(resource['spec']['template']['spec'])
            status = {'phase': 'Running', 'conditions': [{'type': 'Ready', 'status': 'True' if ready else 'False'}]}
            for field, status_field in (('containers', 'containerStatuses'), ('initContainers', 'initContainerStatuses')):
                status[status_field] = []
                for container in spec.get(field, []):
                    running = field == 'containers' or container.get('restartPolicy') == 'Always'
                    state = {'running': {'startedAt': '2026-12-14T05:30:00Z'}} if running else {'terminated': {'exitCode': 0}}
                    status[status_field].append({'name': container['name'], 'ready': ready, 'restartCount': 0,
                                                 'imageID': container['image'].rsplit('@', maxsplit=1)[-1],
                                                 'containerID': 'containerd://fixture-' + container['name'], 'state': state})
            pod = {'apiVersion': 'v1', 'kind': 'Pod', 'metadata': {'name': name + '-synthetic',
                   'labels': {'app.kubernetes.io/name': name},
                   'ownerReferences': [{'apiVersion': 'apps/v1', 'kind': 'ReplicaSet', 'name': replica['metadata']['name'],
                                        'uid': replica['metadata']['uid'], 'controller': True}]},
                   'spec': spec, 'status': status}
            resource_metadata(pod, 200 + index)
            if not ready:
                pod['metadata']['resourceVersion'] += '1'
            pods.append(pod)
        return replicasets, pods

    def technical(self, _state, pod, _path, _verify):
        return pod != 'secret-broker-synthetic' or self.broker_ready


class FakeRequestOwner:
    def __init__(self, plan, state='APPROVED'):
        self.item = {'ref': REQUEST, 'version': 1 if state == 'SUBMITTED' else 2,
                     'state': state, 'registrationSha256': plan['registrationSha256']}
        self.actions = []

    def read(self, *args, **kwargs):
        return copy.deepcopy(self.item)

    def transition(self, _state, _plan, _sha, before, action, descriptor=None):
        if self.item != before:
            raise AssertionError('stale request transition')
        states = {'approve': ('SUBMITTED', 'APPROVED'), 'begin': ('APPROVED', 'APPLYING'),
                  'reconcile': ('APPLYING', 'RECONCILIATION_REQUIRED'), 'resume': ('RECONCILIATION_REQUIRED', 'APPLYING'),
                  'publish': ('APPLYING', 'PUBLISHED')}
        prior, desired = states[action]
        if prior != before['state'] or (action == 'publish') != (descriptor is not None):
            raise AssertionError('unexpected request transition')
        self.item.update(state=desired, version=self.item['version'] + 1)
        self.actions.append(action)
        return self.read()


class Tests(unittest.TestCase):
    def test_scoped_inventory_reads_owned_and_labelled_pods_only(self):
        uid = str(uuid.UUID(int=101))
        deployment = {'metadata': {'uid': uid}, 'spec': {'replicas': 1, 'template': {'spec': {}}}}
        placeholder = {'metadata': {'name': 'config-fixture'}}
        installation = FakeInstallation({'secret-broker': deployment}, placeholder, placeholder)

        def extra_pods(_replicasets, pods):
            owned = pods[0]
            owned['metadata']['labels'] = {}
            claimed = copy.deepcopy(owned)
            claimed['metadata'].update(name='foreign-serving', labels={rollout.LABEL: 'secret-broker'},
                                       ownerReferences=[{'uid': str(uuid.UUID(int=102)), 'controller': True}])
            resource_metadata(claimed, 501)
            unrelated = copy.deepcopy(claimed)
            unrelated['metadata'].update(name='unrelated', labels={})
            unrelated['spec']['synthetic'] = 'x' * (8 << 20)
            resource_metadata(unrelated, 502)
            pods.extend((claimed, unrelated))

        installation.alter_inventory = extra_pods
        replicasets, pods = rollout.workload_inventory(installation, 'secret-broker', uid)
        self.assertEqual(len(replicasets), 1)
        self.assertEqual({pod['metadata']['name'] for pod in pods}, {'secret-broker-synthetic', 'foreign-serving'})
        self.assertNotIn('pods/unrelated', installation.scoped_reads)
        installation.alter_scoped_read = lambda items: items[0]['metadata'].update(resourceVersion='987')
        with self.assertRaisesRegex(Rejected, 'PROVIDER_PUBLICATION_OBJECT_DISCOVERY_CHANGED'):
            rollout.workload_inventory(installation, 'secret-broker', uid)

    def test_image_input_fingerprint(self):
        request = rollout.exact_json(b'{"schema":"kodex.model-provider-registration/v1","provider_id":"test-provider","base_url":"https://api.example.com/v1","api":"CHAT_COMPLETIONS","route_kind":"DIRECT","models":[{"id":"research/model:7b","context_window_tokens":32768,"maximum_output_tokens":8192,"image_input":true}]}')
        self.assertEqual(rollout.registration(request)[1], '439a26e71fcdf79e50f881383f99210faa3b6081617c359d070bfe2f2c8252cd')
        del request['models'][0]['image_input']
        self.assertNotEqual(rollout.registration(request)[1], '439a26e71fcdf79e50f881383f99210faa3b6081617c359d070bfe2f2c8252cd')

    def test_browser_registration_fingerprint(self):
        request = dict(models=[dict(maximum_output_tokens=8192, id='research/model:7b', context_window_tokens=32768),
                               dict(id='large/tool-model', context_window_tokens=2_000_000, maximum_output_tokens=1)],
                       route_version='1.12.3-rc5', schema='kodex.model-provider-registration/v1', provider_id='test-provider',
                       base_url='https://api.example.com:443/custom/v1', api='RESPONSES', route_kind='LITELLM')
        self.assertEqual(rollout.registration(request)[1], '15d34bd6edd07a82fc81cc5ce9ad006cbe23bbb7b05b83d1808e5245e3ee9899')

    def test_append_and_replay_preserve_existing_profiles(self):
        with tempfile.TemporaryDirectory() as directory:
            plan, _, _, _ = setup_publication(Path(directory))
            before = fixture()
            after = json.loads(plan['catalog']['data']['provider.json'])
            profile, replay = rollout.validate_append(before, after, plan['registrationSha256'], SOURCE)
            self.assertFalse(replay)
            self.assertEqual(profile['address_cidrs'], ['8.8.8.8/32'])
            self.assertTrue(rollout.validate_append(after, after, plan['registrationSha256'], 'd' * 40)[1])
            for mutate in (lambda value: value.update(default_model='other'),
                           lambda value: value['providers'][0].update(address_cidrs=['1.1.1.1/32']),
                           lambda value: value['providers'].reverse()):
                altered = copy.deepcopy(after)
                mutate(altered)
                with self.assertRaises(Rejected):
                    rollout.validate_append(before, altered, plan['registrationSha256'], SOURCE)

    def test_live_catalog_rollout_preserves_observed_mount_mode_and_exact_spec(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            plan, deployments, _, base = setup_publication(path)
            candidate = json.loads(plan['catalog']['data']['provider.json'])
            for name in ('control-plane', 'secret-broker'):
                deployment = deployments[name]
                _, volume, _, _ = rollout.catalog_mount(deployment, name)
                deployment['spec']['template']['spec']['volumes'][volume]['configMap']['defaultMode'] = 0o644
            catalog, desired = rollout.desired_rollout(deployments, base, candidate, path)
            self.assertEqual(catalog, plan['catalog'])
            rendered = list(yaml.safe_load_all((path / 'render.yaml').read_text()))
            for name, deployment in deployments.items():
                mounted, volume, container, pin = rollout.catalog_mount(deployment, name)
                self.assertNotEqual(mounted, catalog['metadata']['name'])
                expected = copy.deepcopy(deployment)
                pod = expected['spec']['template']['spec']
                pod['volumes'][volume]['configMap']['name'] = catalog['metadata']['name']
                if pin is not None:
                    pod['containers'][container]['env'][pin]['value'] = rollout.digest(catalog['data']['provider.json'].encode())
                after = next(item for item in rendered if item['kind'] == 'Deployment' and item['metadata']['name'] == name)
                self.assertEqual(after, expected)
                self.assertEqual(desired[name]['before'], rollout.deployment_seal(deployment))
                self.assertEqual(desired[name]['after'], rollout.deployment_seal(expected))

    def test_reconciles_lost_ack_and_orders_cas_operations(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            plan, deployments, initial, base = setup_publication(path)
            installation = FakeInstallation(deployments, initial, base)
            owner = FakeRequestOwner(plan)
            installation.before_effect = lambda: self.assertEqual(owner.item['state'], 'APPLYING')
            def apply(reconcile=False):
                return rollout.apply_next(installation, plan, 'd' * 64, path / 'state', None, None, readback_only=reconcile)
            with patch.object(rollout, 'maintenance_readback', return_value=MAINTENANCE), \
                    patch.object(rollout, 'bound_fence', side_effect=lambda *args: nullcontext(FakeFence())), \
                    patch.object(rollout, 'source_identity'), patch.object(rollout, 'target', return_value=CLUSTER), \
                    patch.object(rollout, 'technical_pod_readback', side_effect=installation.technical), \
                    patch.object(rollout, 'owner_definition_ready', return_value=True), \
                    patch.object(rollout, 'request_for_plan', side_effect=owner.read), \
                    patch.object(rollout, 'transition', side_effect=owner.transition):
                installation.unknown = True
                first = apply()
                self.assertEqual(first['state'], 'RECONCILIATION_REQUIRED')
                self.assertEqual(first['requestState'], 'RECONCILIATION_REQUIRED')
                self.assertEqual(apply()['state'], 'RECONCILIATION_REQUIRED')
                self.assertEqual(apply(reconcile=True)['state'], 'PHASE_OBSERVED')
                for phase in rollout.PHASES[1:]:
                    self.assertEqual(apply()['phase'], phase)
                    self.assertEqual(apply()['state'], 'PHASE_OBSERVED')
                receipt = apply()
                self.assertEqual(receipt['state'], 'PUBLISHED')
                self.assertEqual(installation.actions, list(rollout.PHASES))
                self.assertEqual(owner.actions, ['begin', 'reconcile', 'resume', 'publish'])
                self.assertEqual(receipt['requestState'], 'PUBLISHED')
                self.assertNotIn('8.8.8.8', json.dumps(receipt))

    def test_control_plane_restart_uses_pre_stop_broker_proof_until_health_recovers(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            plan, deployments, initial, base = setup_publication(path)
            installation = FakeInstallation(deployments, initial, base)
            installation.broker_depends_on_plane = True
            owner = FakeRequestOwner(plan)

            def apply(reconcile=False):
                return rollout.apply_next(installation, plan, 'd' * 64, path / 'state', None, None, readback_only=reconcile)

            with patch.object(rollout, 'maintenance_readback', return_value=MAINTENANCE), \
                    patch.object(rollout, 'bound_fence', side_effect=lambda *args: nullcontext(FakeFence())), \
                    patch.object(rollout, 'source_identity'), patch.object(rollout, 'target', return_value=CLUSTER), \
                    patch.object(rollout, 'technical_pod_readback', side_effect=installation.technical), \
                    patch.object(rollout, 'owner_definition_ready', return_value=True), \
                    patch.object(rollout, 'request_for_plan', side_effect=owner.read), \
                    patch.object(rollout, 'transition', side_effect=owner.transition):
                for phase in rollout.PHASES[:3]:
                    self.assertEqual(apply()['phase'], phase)
                    self.assertEqual(apply()['state'], 'PHASE_OBSERVED')

                installation.unknown = True
                self.assertEqual(apply()['state'], 'RECONCILIATION_REQUIRED')
                self.assertFalse(installation.broker_ready)
                with self.assertRaisesRegex(Rejected, 'LIVE_WORKLOAD_NOT_READY'):
                    broker = installation.observed_deployment('secret-broker')
                    rollout.read_cohort(installation, {'secret-broker': broker})
                self.assertEqual(apply(reconcile=True)['phase'], 'stop-control-plane')

                def broker_object(resources):
                    return next(item for item in resources if item['metadata']['name'].startswith('secret-broker-'))

                def add_foreign_pod(_replicasets, pods):
                    foreign = copy.deepcopy(broker_object(pods))
                    foreign['metadata']['name'] = 'secret-broker-foreign'
                    resource_metadata(foreign, 600)
                    pods.append(foreign)

                def replace_pod(_replicasets, pods):
                    resource_metadata(broker_object(pods), 601)

                def add_foreign_rs(replicasets, _pods):
                    foreign = copy.deepcopy(broker_object(replicasets))
                    foreign['metadata']['name'] = 'secret-broker-other'
                    resource_metadata(foreign, 602)
                    replicasets.append(foreign)

                def change_catalog_mount(_replicasets, pods):
                    volume = next(item for item in broker_object(pods)['spec']['volumes'] if item['name'] == 'model-provider')
                    volume['configMap']['name'] = initial['metadata']['name']

                for alter in (add_foreign_pod, replace_pod, add_foreign_rs, change_catalog_mount):
                    installation.alter_inventory = alter
                    with self.assertRaisesRegex(Rejected, 'BROKER_RESUME_DRIFT'):
                        apply()
                    self.assertEqual(installation.actions, list(rollout.PHASES[:4]))
                installation.alter_inventory = lambda *_: None
                self.assertEqual(apply()['phase'], 'control-plane')
                self.assertEqual(apply()['state'], 'PHASE_OBSERVED')
                self.assertEqual(apply()['state'], 'AWAITING_READBACK')
                self.assertEqual(owner.item['state'], 'APPLYING')
                installation.broker_ready = True
                self.assertEqual(apply()['state'], 'PUBLISHED')
                self.assertEqual(installation.actions, list(rollout.PHASES))
                self.assertEqual(owner.actions, ['begin', 'reconcile', 'resume', 'publish'])

    def test_uncertain_untouched_preimage_never_reissues_write(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            plan, deployments, initial, base = setup_publication(path)
            installation = FakeInstallation(deployments, initial, base)
            installation.unknown = True
            installation.applied_before_unknown = False
            owner = FakeRequestOwner(plan)
            with patch.object(rollout, 'maintenance_readback', return_value=MAINTENANCE), \
                    patch.object(rollout, 'bound_fence', side_effect=lambda *args: nullcontext(FakeFence())), \
                    patch.object(rollout, 'source_identity'), patch.object(rollout, 'target', return_value=CLUSTER), \
                    patch.object(rollout, 'request_for_plan', side_effect=owner.read), \
                    patch.object(rollout, 'transition', side_effect=owner.transition):
                for _ in range(2):
                    outcome = rollout.apply_next(installation, plan, 'd' * 64, path / 'state', None, None)
                    self.assertEqual(outcome['state'], 'RECONCILIATION_REQUIRED')
                self.assertEqual(installation.actions, ['catalog'])


    def test_extract_and_plan_use_mounted_catalog_and_operator_proof(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            prior, deployments, initial, base = setup_publication(path)
            state = FakeInstallation(deployments, initial, base)
            request_file, proof_file, output = (path / name for name in ('request.json', 'tls-proof.json', 'plan.json'))
            request_file.write_bytes(rollout.compact(registration_fixture()))
            request_file.chmod(0o600)
            proof = {'schema': rollout.PROOF_SCHEMA, **CLUSTER, 'sourceSha': SOURCE,
                     'catalogSha256': prior['priorCatalog']['sha256'], 'registrationSha256': prior['registrationSha256'],
                     'verifiedPins': [{'cidr': '8.8.8.8/32', 'peerCertificateSha256': 'e' * 64}]}
            proof_file.write_bytes(rollout.compact(proof))
            proof_file.chmod(0o600)
            observed_snapshot = (deployments, initial, initial['data']['provider.json'], fixture(), base)
            owner = FakeRequestOwner(prior, 'SUBMITTED')
            with patch.object(rollout, 'target', return_value=CLUSTER), \
                    patch.object(rollout, 'snapshot', return_value=observed_snapshot), \
                    patch.object(rollout, 'source_identity', return_value=SOURCE), \
                    patch.object(rollout, 'postgres_binding', return_value={}), \
                    patch.object(rollout, 'read_request', return_value=(owner.item, None)), \
                    patch.object(rollout.installer, 'validate_public_registration_route') as validator:
                extract = rollout.extract(state, path / 'extracted.json')
                self.assertEqual(extract['catalogSha256'], prior['priorCatalog']['sha256'])
                receipt = rollout.create_plan(state, SOURCE, request_file, proof_file, output, REQUEST)
                self.assertEqual(receipt['state'], 'PLANNED')
                self.assertEqual(receipt['registrationSha256'], prior['registrationSha256'])
                self.assertEqual(rollout.load_plan(output, receipt['planSha256'], state)['catalog'], prior['catalog'])
                self.assertEqual(validator.call_count, 1)
                proof['namespaceUID'] = str(uuid.UUID(int=42))
                proof_file.write_bytes(rollout.compact(proof))
                with self.assertRaisesRegex(Rejected, 'TLS_PROOF_INVALID'):
                    rollout.create_plan(state, SOURCE, request_file, proof_file, path / 'invalid.json', REQUEST)
                self.assertFalse((path / 'invalid.json').exists())

    def test_local_route_requires_online_network_checks_even_for_replay(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            plan, deployments, initial, base = setup_publication(path)
            catalog = json.loads(plan['catalog']['data']['provider.json'])
            provider = catalog['providers'][-1]
            provider.update(base_url='http://192.168.10.50:8080/api/v1', address_cidrs=['192.168.10.50/32'],
                            route_kind='DIRECT', models=[])
            provider.pop('route_version')
            plan['catalog'] = rollout.installer.catalog_configmap(rollout.compact(catalog).decode())
            plan['registrationSha256'] = rollout.registration(provider)[1]
            state = FakeInstallation(deployments, initial, base)
            for replay in (False, True):
                plan['replay'] = replay
                with patch.object(rollout, 'source_identity'), self.assertRaisesRegex(Rejected, 'LOCAL_REQUIRES_ONLINE'):
                    rollout.apply_next(state, plan, 'd' * 64, path / 'state', None, None)
            self.assertEqual(state.actions, [])

    def test_missing_maintenance_never_writes(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            plan, deployments, initial, base = setup_publication(path)
            state = FakeInstallation(deployments, initial, base)
            owner = FakeRequestOwner(plan)
            with patch.object(rollout, 'source_identity'), \
                    patch.object(rollout, 'request_for_plan', side_effect=owner.read), \
                    patch.object(rollout, 'maintenance_readback', side_effect=Rejected('NO_MAINTENANCE')), \
                    self.assertRaisesRegex(Rejected, 'NO_MAINTENANCE'):
                rollout.apply_next(state, plan, 'd' * 64, path / 'state', None, None)
            self.assertEqual(state.actions, [])

    def test_exact_technical_readback_rejects_mismatched_policy(self):
        from io import BytesIO
        class Response(BytesIO):
            status = 200
        value = {'modelProviderCatalogDigest': 'a' * 64, 'digest': 'b' * 64,
                 'policyState': 'ACTIVE', 'processState': 'READY', 'resolverState': 'CONFIGURED'}
        self.assertTrue(rollout.egress_policy_matches(Response(rollout.compact(value)), 'a' * 64, 'b' * 64))
        for malformed in (b'[]', b'null', b'{', b'{"digest":1,"digest":2}', b'[' * 2000 + b']' * 2000):
            self.assertFalse(rollout.egress_policy_matches(Response(malformed), 'a' * 64, 'b' * 64))
        for field in value:
            unhealthy = {**value, field: 'wrong'}
            self.assertFalse(rollout.egress_policy_matches(Response(rollout.compact(unhealthy)), 'a' * 64, 'b' * 64))


    def test_one_unresponsive_replica_blocks_technical_readback(self):
        for name in rollout.COMPONENTS:
            with self.subTest(component=name), patch.object(
                rollout, 'technical_pod_readback', side_effect=[True, TimeoutError()]
            ) as readback:
                pods = ['first', 'second']
                self.assertFalse(rollout.consumer_ready(None, name, pods, 'a' * 64, 'b' * 64))
                self.assertEqual([call.args[1] for call in readback.call_args_list], pods)

    def test_request_export_uses_two_equal_owner_reads(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'request.json'
            raw = rollout.compact(registration_fixture())
            record = {'ref': REQUEST, 'version': 1, 'state': 'SUBMITTED', 'registrationSha256': rollout.digest(raw)}
            state = object()
            with patch.object(rollout, 'target', return_value=CLUSTER), \
                    patch.object(rollout, 'postgres_binding', return_value={}), \
                    patch.object(rollout, 'read_request', side_effect=[(record, None), (record, raw)]) as read:
                self.assertEqual(rollout.export_request(state, REQUEST, path), record)
                self.assertEqual(path.read_bytes(), raw)
                read.assert_called()
                self.assertEqual(read.call_count, 2)
                self.assertEqual(read.call_args.kwargs, {'with_document': True})
            missing = path.with_name('drift.json')
            with patch.object(rollout, 'target', return_value=CLUSTER), \
                    patch.object(rollout, 'postgres_binding', return_value={}), \
                    patch.object(rollout, 'read_request', side_effect=[(record, None), ({**record, 'version': 2}, raw)]), \
                    self.assertRaisesRegex(Rejected, 'REQUEST_DRIFT'):
                rollout.export_request(state, REQUEST, missing)
            self.assertFalse(missing.exists())

    def test_approval_is_reconciled_without_repeating_the_pg_cas(self):
        plan = {'requestRef': REQUEST, 'requestVersion': 1, **CLUSTER, 'registrationSha256': 'c' * 64,
                'catalog': {'data': {'provider.json': 'synthetic-catalog'}},
                'postgres': {'backend': {'system': '773089298345452', 'database': 16384}}}
        before = {'ref': REQUEST, 'version': 1, 'state': 'SUBMITTED', 'registrationSha256': plan['registrationSha256'],
                  **dict.fromkeys(request_owner.PIN_FIELDS)}
        plan_sha = 'd' * 64
        after = {**before, **request_owner.pins(plan, plan_sha), 'version': 2, 'state': 'APPROVED'}
        with patch.object(request_owner, 'read_request', side_effect=[(before, None), (after, None)]), \
                patch.object(request_owner, 'execute', side_effect=subprocess.TimeoutExpired('psql', 20)) as run:
            self.assertEqual(request_owner.transition(object(), plan, plan_sha, before, 'approve'), after)
            run.assert_called_once()
            sql = run.call_args.args[2]
            self.assertIn('transition_model_provider_route_registration', sql)
            self.assertIn("session_user = 'postgres'", sql)
            self.assertIn('pg_catalog.pg_control_system()', sql)
            self.assertTrue(sql.endswith('COMMIT;\n'))
        with patch.object(request_owner, 'read_request', side_effect=[(before, None), (before, None)]), \
                patch.object(request_owner, 'execute', side_effect=subprocess.TimeoutExpired('psql', 20)) as run, \
                self.assertRaisesRegex(Rejected, 'TRANSITION_UNCONFIRMED'):
            request_owner.transition(object(), plan, plan_sha, before, 'approve')
        run.assert_called_once()

    def test_only_exact_approved_plan_can_continue(self):
        plan = {'requestRef': REQUEST, 'requestVersion': 1, **CLUSTER, 'registrationSha256': 'c' * 64,
                'catalog': {'data': {'provider.json': 'synthetic-catalog'}}, 'postgres': {}}
        row = {'ref': REQUEST, 'version': 2, 'state': 'APPROVED', 'registrationSha256': plan['registrationSha256'],
               **request_owner.pins(plan, 'a' * 64)}
        with patch.object(request_owner, 'read_request', return_value=(row, None)), \
                self.assertRaisesRegex(Rejected, 'REQUEST_PLAN_DRIFT'):
            request_owner.request_for_plan(object(), plan, 'b' * 64)
        ready = rollout.with_request_state({'state': 'PUBLISHED'}, row)
        self.assertEqual(ready, {'state': 'AWAITING_PUBLICATION', 'requestState': 'APPROVED', 'requestVersion': 2})


if __name__ == '__main__':
    unittest.main()
