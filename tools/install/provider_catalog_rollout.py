#!/usr/bin/env python3
"""Готовит добавление одного model provider и сверяет публикацию в точной установке."""

import argparse
import copy
import hashlib
import http.client
import importlib.util
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import time
import urllib.error

import yaml

import bootstrap_completion
from bootstrap_upgrade import write_new
from deployment_profile import Rejected, require
from portable_state import State, seal
from provider_catalog_request import REQUEST_REF, read_request, request_for_plan, transition
from provider_probe_rollout import LABEL, POD_DNS, controller, metadata, pod_stopped, read_cohort, technical_pod_readback, valid_uid
from provider_sandbox_transition import bound_fence, postgres_binding, postgres_command, private_json, state_lock

ROOT = Path(__file__).resolve().parents[2]
NAMESPACE = 'kodex-system'
COMPONENTS = ('egress-gateway', 'secret-broker', 'control-plane')
PLAN_SCHEMA = 'kodex.model-provider-publication-plan/v1'
RECEIPT_SCHEMA = 'kodex.model-provider-publication/v1'
PROOF_SCHEMA = 'kodex.model-provider-tls-proof/v1'
LOCAL_PROOF_SCHEMA = 'kodex.local-model-pins/v1'
SHA = re.compile(r'[a-f0-9]{64}')
SOURCE = re.compile(r'[a-f0-9]{40}')
REGISTRATION_FIELDS = ('schema', 'provider_id', 'base_url', 'api', 'route_kind', 'route_version', 'probe_mode', 'models')
MODEL_FIELDS = ('id', 'context_window_tokens', 'maximum_output_tokens', 'image_input', 'reasoning_effort', 'thinking_budget_tokens')


def load_model_installer():
    """Подключает штатный валидатор и рендерер как изолированный модуль."""
    spec = importlib.util.spec_from_file_location('install_model_provider', Path(__file__).with_name('model-provider.py'))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


installer = load_model_installer()


def digest(raw):
    return hashlib.sha256(raw).hexdigest()


def compact(value):
    return json.dumps(value, ensure_ascii=False, separators=(',', ':'), allow_nan=False).encode()


def exact_json(raw):
    return json.loads(raw, object_pairs_hook=installer.unique_object)


def registration(descriptor):
    """Кодирует браузерный отпечаток, сохраняя порядок моделей и вариантов рассуждения."""
    value = {name: descriptor[name] for name in REGISTRATION_FIELDS if name in descriptor}
    value['schema'] = 'kodex.model-provider-registration/v1'
    value['models'] = [{name: model[name] for name in MODEL_FIELDS if name in model}
                       for model in value['models']]
    for model in value['models']:
        if 'reasoning_effort' in model:
            effort = model['reasoning_effort']
            model['reasoning_effort'] = {name: effort[name] for name in ('allowed_efforts', 'default_effort')}
    return value, digest(compact(value))


def write_durable(path, raw):
    """Подтверждает новый приватный файл и его каталог до их использования в owner CAS."""
    write_new(path, raw)
    for value, flags in ((path, os.O_RDONLY | os.O_NOFOLLOW), (path.parent, os.O_RDONLY | os.O_DIRECTORY)):
        descriptor = os.open(value, flags)
        try:
            os.fsync(descriptor)
        finally:
            os.close(descriptor)


def source_identity(expected):
    """Закрепляет чистую опубликованную или подготовленную оператором Git-ревизию."""
    def git(*args):
        return subprocess.run(['git', *args], cwd=ROOT, timeout=15, check=True, capture_output=True).stdout

    actual = git('rev-parse', 'HEAD').decode().strip()
    require(isinstance(expected, str) and SOURCE.fullmatch(expected) and actual == expected and
            not git('status', '--porcelain', '--untracked-files=normal'), 'PROVIDER_PUBLICATION_SOURCE_DRIFT')
    return actual


def deployment_seal(resource):
    """Исключает только серверную ревизию Deployment, меняющуюся после template rollout."""
    value = copy.deepcopy(resource)
    value['metadata'].get('annotations', {}).pop('deployment.kubernetes.io/revision', None)
    return seal(value)


def find_exact(items, name):
    matches = [(index, item) for index, item in enumerate(items) if item.get('name') == name]
    require(len(matches) == 1, 'PROVIDER_PUBLICATION_RESOURCE_CARDINALITY')
    return matches[0]


def read(state, resource, namespace=NAMESPACE, optional=False):
    args = (['-n', namespace] if namespace else []) + ['get', resource, '-o', 'json']
    if optional:
        args.append('--ignore-not-found')
    raw = state.call(args)
    if optional and not raw.strip():
        return None
    require(0 < len(raw) <= 8 << 20, 'PROVIDER_PUBLICATION_READBACK_SIZE')
    return exact_json(raw)


def workload_inventory(state, name, deployment_uid):
    """Читает spec только для Pod и ReplicaSet точного Deployment и его serving selector."""
    projection = ('{range .items[*]}{.kind}{"\\t"}{.metadata.name}{"\\t"}{.metadata.uid}{"\\t"}'
                  '{.metadata.resourceVersion}{"\\t"}{.metadata.namespace}{"\\t"}'
                  '{.metadata.labels.app\\.kubernetes\\.io/name}{"\\t"}{.metadata.ownerReferences}{"\\n"}{end}')
    kinds = {'Pod': 'pods', 'ReplicaSet': 'replicasets.apps'}
    rejected = 'PROVIDER_PUBLICATION_OBJECT_DISCOVERY_CHANGED'

    def discovery():
        raw = state.call(['-n', NAMESPACE, 'get', 'replicasets.apps,pods', '-o', 'jsonpath=' + projection])
        require(len(raw) <= 1 << 20, 'PROVIDER_PUBLICATION_READBACK_SIZE')
        lines = raw.decode().splitlines()
        require(len(lines) <= 4096, 'PROVIDER_PUBLICATION_READBACK_SIZE')
        pins = {}
        for line in lines:
            kind, resource, uid, version, namespace, label, owner_refs = line.split('\t')
            require(kind in kinds and re.fullmatch(POD_DNS, resource) and valid_uid(uid) and version.isdecimal()
                    and namespace == NAMESPACE, rejected)
            owners = exact_json(owner_refs) if owner_refs else []
            require(isinstance(owners, list) and all(isinstance(owner, dict) for owner in owners)
                    and (kind, resource) not in pins, rejected)
            pins[kind, resource] = (uid, version, label, owners)
        replicas = {key: pin for key, pin in pins.items() if key[0] == 'ReplicaSet'
                    and any(owner.get('controller') is True and owner.get('uid') == deployment_uid
                            for owner in pin[3])}
        replica_uids = {pin[0] for pin in replicas.values()}
        scoped = {key: pin for key, pin in pins.items() if key[0] == 'Pod'
                  and (pin[2] == name or any(owner.get('controller') is True and owner.get('uid') in replica_uids
                                            for owner in pin[3]))}
        return replicas | scoped

    before = discovery()
    require(len(before) <= 512, 'PROVIDER_PUBLICATION_READBACK_SIZE')
    result = {kind: [] for kind in kinds}
    identity = sorted(before)
    for offset in range(0, len(identity), 6):
        group = set(identity[offset:offset + 6])
        selectors = [f'{kinds[kind]}/{resource}' for kind, resource in sorted(group)]
        raw = state.call(['-n', NAMESPACE, 'get', *selectors, '-o', 'json'])
        require(0 < len(raw) <= 8 << 20, 'PROVIDER_PUBLICATION_READBACK_SIZE')
        value = exact_json(raw)
        items = value['items'] if value.get('kind') == 'List' else [value]
        for item in items:
            info = item['metadata']
            key = item['kind'], info['name']
            require(key in group and info.get('namespace') == NAMESPACE and before[key] ==
                    (info['uid'], info['resourceVersion'], info.get('labels', {}).get(LABEL, ''),
                     info.get('ownerReferences', [])), rejected)
            group.remove(key)
            result[key[0]].append(item)
        require(not group, rejected)
    require(discovery() == before, rejected)
    return result['ReplicaSet'], result['Pod']


def target(state):
    """Закрепляет identity кластера и namespace отдельно от имени kubeconfig context."""
    result = {}
    for key, name in (('clusterUID', 'kube-system'), ('namespaceUID', NAMESPACE)):
        resource = read(state, 'namespace/' + name, None)
        facts = resource.get('metadata', {})
        require(resource.get('apiVersion') == 'v1' and resource.get('kind') == 'Namespace' and
                facts.get('name') == name and not facts.get('deletionTimestamp') and
                bootstrap_completion.uuid_value(facts.get('uid')), 'PROVIDER_PUBLICATION_TARGET_INVALID')
        result[key] = facts['uid']
    return result


def catalog_mount(deployment, name):
    """Извлекает одну read-only проекцию каталога и закрытую ссылку контейнера."""
    facts = metadata(deployment)
    require(deployment['apiVersion'] == 'apps/v1' and deployment['kind'] == 'Deployment' and
            facts['name'] == name and deployment['spec']['selector']['matchLabels']['app.kubernetes.io/name'] == name,
            'PROVIDER_PUBLICATION_DEPLOYMENT_INVALID')
    spec = deployment['spec']['template']['spec']
    index, volume = find_exact(spec['volumes'], 'model-provider')
    pos, container = find_exact(spec['containers'], name)
    _, mount = find_exact(container['volumeMounts'], 'model-provider')
    require(mount == {'name': 'model-provider', 'mountPath': installer.CATALOG_MOUNT_PATH, 'readOnly': True} and
            set(volume) == {'name', 'configMap'} and set(volume['configMap']) <= {'name', 'defaultMode'} and
            re.fullmatch(r'kodex-model-provider-[a-f0-9]{16}', volume['configMap'].get('name', '')),
            'PROVIDER_PUBLICATION_MOUNT_INVALID')
    prefix = name.upper().replace('-', '_')
    _, file = find_exact(container['env'], prefix + '_MODEL_PROVIDER_CONFIGURATION_FILE')
    require(file == {'name': file['name'], 'value': installer.CATALOG_MOUNT_PATH + '/provider.json'},
            'PROVIDER_PUBLICATION_MOUNT_INVALID')
    digest_index = None
    if name == 'egress-gateway':
        require(facts.get('annotations', {}).get(installer.CATALOG_DELIVERY_ANNOTATION) == installer.CATALOG_DELIVERY_PROFILE,
                'PROVIDER_PUBLICATION_ISOLATED_CATALOG_REQUIRED')
        digest_index, pin = find_exact(container['env'], installer.EGRESS_CATALOG_DIGEST_ENV)
        require(set(pin) == {'name', 'value'} and SHA.fullmatch(pin['value']), 'PROVIDER_PUBLICATION_EGRESS_PIN_INVALID')
    return volume['configMap']['name'], index, pos, digest_index


def live_catalog(state, name):
    """Сверяет точные байты, имя и устойчивую identity смонтированного ConfigMap."""
    resource = read(state, 'configmap/' + name)
    facts = metadata(resource)
    require(resource.get('apiVersion') == 'v1' and resource.get('kind') == 'ConfigMap' and facts['name'] == name and
            not resource.get('binaryData') and not facts.get('ownerReferences') and
            set(resource.get('data', {})) == {'provider.json'}, 'PROVIDER_PUBLICATION_CATALOG_CONFIGMAP_INVALID')
    raw = resource['data']['provider.json']
    exact = installer.catalog_configmap(raw)
    require(resource.get('immutable') is True and exact['metadata']['name'] == name and
            facts.get('labels', {}).get('app.kubernetes.io/part-of') == 'kodex' and
            0 < len(raw.encode()) <= installer.CONFIGURATION_MAX_BYTES,
            'PROVIDER_PUBLICATION_CATALOG_CONFIGMAP_INVALID')
    value = installer.validate_configuration(exact_json(raw))
    return resource, raw, value


def snapshot(state):
    """Принимает одну наблюдаемую ревизию prior catalogue из трёх точных workloads."""
    deployments = {name: read(state, 'deployment.apps/' + name) for name in COMPONENTS}
    mounts = {name: catalog_mount(deployment, name) for name, deployment in deployments.items()}
    names = {mount[0] for mount in mounts.values()}
    require(len(names) == 1, 'PROVIDER_PUBLICATION_BASELINE_COHORT_MIXED')
    resource, raw, value = live_catalog(state, names.pop())
    egress = deployments['egress-gateway']
    _, _, pos, pin = mounts['egress-gateway']
    require(egress['spec']['template']['spec']['containers'][pos]['env'][pin]['value'] == digest(raw.encode()),
            'PROVIDER_PUBLICATION_EGRESS_PIN_DRIFT')
    base_name = installer.gateway_base_name(egress)
    base = read(state, 'configmap/' + base_name)
    require(metadata(base)['name'] == base_name, 'PROVIDER_PUBLICATION_BASE_POLICY_INVALID')
    installer.require_isolated_base(base)
    bindings = read_cohort(state, deployments)
    for name in COMPONENTS:
        require(bindings[name][:2] == (deployments[name]['metadata']['uid'], deployments[name]['metadata']['resourceVersion']),
                'PROVIDER_PUBLICATION_BASELINE_DRIFT')
    return deployments, resource, raw, value, base


def validate_append(before, after, request_sha, desired_source):
    """Разрешает один append либо точный replay с сохранением default и всех прежних записей."""
    prior, desired = before['providers'], after['providers']
    if after == before:
        matches = [item for item in prior if registration(item)[1] == request_sha]
        require(len(matches) == 1, 'PROVIDER_PUBLICATION_REPLAY_MISMATCH')
        return matches[0], True
    require(after == {**before, 'providers': [*prior, desired[-1]], 'source_revision': desired_source} and
            desired[-1]['source_revision'] == desired_source and registration(desired[-1])[1] == request_sha,
            'PROVIDER_PUBLICATION_NOT_APPEND_ONLY')
    return desired[-1], False


def operator_proof(path, binding, source, prior_sha, request_sha, *, local=False):
    """Связывает операторское подтверждение проверки TLS с желаемой заявкой и установкой."""
    raw = bootstrap_completion.private_bytes(path, 16384)
    proof = exact_json(raw)
    pins = proof.get('verifiedPins', [])
    require(set(proof) == {'schema', 'sourceSha', 'catalogSha256', 'registrationSha256', 'verifiedPins', *binding} and
            proof['schema'] == (LOCAL_PROOF_SCHEMA if local else PROOF_SCHEMA) and proof['sourceSha'] == source and
            proof['catalogSha256'] == prior_sha and proof['registrationSha256'] == request_sha and
            all(proof[field] == value for field, value in binding.items()) and isinstance(pins, list) and 1 <= len(pins) <= 32 and
            all(isinstance(pin.get('cidr'), str) and
                (set(pin) == {'cidr'} if local else set(pin) == {'cidr', 'peerCertificateSha256'} and
                 isinstance(pin['peerCertificateSha256'], str) and SHA.fullmatch(pin['peerCertificateSha256']))
                for pin in pins) and len({pin['cidr'] for pin in pins}) == len(pins), 'PROVIDER_PUBLICATION_TLS_PROOF_INVALID')
    return [pin['cidr'] for pin in pins], digest(raw)


def desired_rollout(deployments, base, candidate, directory):
    """Выводит target через production рендерер и разрешает только два вида изменений."""
    file = directory / 'render.yaml'
    file.write_text(yaml.safe_dump_all([base, *deployments.values()], sort_keys=False))
    _, plane = find_exact(deployments['control-plane']['spec']['template']['spec']['containers'], 'control-plane')
    defaults = [env for env in plane['env'] if env['name'] == 'CONTROL_PLANE_MODEL_PROVIDER_DEFAULT_MODEL']
    require(len(defaults) <= 1 and all(env == {'name': env['name'], 'value': candidate['default_model']} for env in defaults),
            'PROVIDER_PUBLICATION_DEFAULT_DRIFT')
    installer.render(candidate, file, candidate['default_model'] if defaults else '', preserve_catalog_volume_mode=True)
    resources = list(yaml.safe_load_all(file.read_text()))
    catalog = next(item for item in resources if item['kind'] == 'ConfigMap' and
                   item['metadata']['name'].startswith(installer.CATALOG_CONFIGMAP_PREFIX))
    result = {}
    raw = catalog['data']['provider.json']
    new_name = catalog['metadata']['name']
    for name, before in deployments.items():
        after = next(item for item in resources if item['kind'] == 'Deployment' and item['metadata']['name'] == name)
        expected = copy.deepcopy(before)
        _, index, pos, pin = catalog_mount(before, name)
        expected_pod = expected['spec']['template']['spec']
        expected_pod['volumes'][index]['configMap']['name'] = new_name
        if pin is not None:
            expected_pod['containers'][pos]['env'][pin]['value'] = digest(raw.encode())
        require(expected == after, 'PROVIDER_PUBLICATION_RENDER_SCOPE_CHANGED')
        result[name] = {'uid': before['metadata']['uid'], 'before': deployment_seal(before), 'after': deployment_seal(after)}
        if name == 'control-plane':
            stopped = copy.deepcopy(before)
            result[name]['replicas'] = stopped['spec']['replicas']
            stopped['spec']['replicas'] = 0
            result[name]['stopped'] = deployment_seal(stopped)
    return catalog, result


def extract(state, output):
    """Сохраняет только закрытый приватный каталог, пригодный для проверки оператором."""
    binding = target(state)
    _, _, raw, _, _ = snapshot(state)
    require(target(state) == binding, 'PROVIDER_PUBLICATION_TARGET_DRIFT')
    write_durable(output, raw.encode())
    return {**binding, 'catalogSha256': digest(raw.encode()), 'state': 'EXTRACTED'}


def export_request(state, ref, output):
    """Сохраняет байты точной заявки в новый приватный файл после двух owner reads."""
    binding = target(state)
    postgres = postgres_binding(state)
    previous, _ = read_request(state, postgres, ref)
    request, raw = read_request(state, postgres, ref, with_document=True)
    require(previous == request and target(state) == binding and postgres_binding(state) == postgres,
            'PROVIDER_PUBLICATION_REQUEST_DRIFT')
    write_durable(output, raw)
    return {key: request[key] for key in ('ref', 'version', 'state', 'registrationSha256')}


def create_plan(state, source, registration_path, tls_proof, output, request_ref, *, review_attempt=None):
    """Строит immutable append-only план от свежего mounted catalogue и точного Git-снимка."""
    source_identity(source)
    binding = target(state)
    deployments, prior_resource, prior_raw, prior, base = snapshot(state)
    request = bootstrap_completion.private_bytes(registration_path, installer.REGISTRATION_MAX_BYTES)
    value = exact_json(request)
    require(isinstance(value, dict) and value.get('schema') == 'kodex.model-provider-registration/v1',
            'PROVIDER_PUBLICATION_REGISTRATION_INVALID')
    canonical, request_sha = registration(value)
    require(value == canonical, 'PROVIDER_PUBLICATION_REGISTRATION_INVALID')
    prior_sha = digest(prior_raw.encode())
    postgres = postgres_binding(state)
    stored, _ = read_request(state, postgres, request_ref)
    require(stored['state'] == 'SUBMITTED' and stored['registrationSha256'] == request_sha == digest(request),
            'PROVIDER_PUBLICATION_REQUEST_DRIFT')
    pins, tls_proof_sha = operator_proof(tls_proof, binding, source, prior_sha, request_sha,
                                            local=value['base_url'].startswith('http://'))
    with tempfile.TemporaryDirectory() as work:
        path = Path(work)
        (path / 'request.json').write_bytes(request)
        (path / 'before.json').write_text(prior_raw)
        installer.prepare_registration(path / 'request.json', path / 'before.json', source, pins, path / 'after.json')
        candidate = installer.configuration(path / 'after.json')
        provider, replay = validate_append(prior, candidate, request_sha, source)
        if replay:
            catalog = installer.catalog_configmap(prior_raw)
            resources = {name: {'uid': resource['metadata']['uid'], 'before': deployment_seal(resource), 'after': deployment_seal(resource)}
                         for name, resource in deployments.items()}
        else:
            catalog, resources = desired_rollout(deployments, base, candidate, path)
    source_identity(source)
    require(read_request(state, postgres, request_ref)[0] == stored, 'PROVIDER_PUBLICATION_REQUEST_DRIFT')
    current, current_resource, current_raw, _, current_base = snapshot(state)
    require(target(state) == binding and postgres_binding(state) == postgres and seal(base) == seal(current_base) and
            base['metadata']['uid'] == current_base['metadata']['uid'] and
            prior_resource['metadata']['uid'] == current_resource['metadata']['uid'] and prior_raw == current_raw and
            all(resources[name]['uid'] == current[name]['metadata']['uid'] and resources[name]['before'] == deployment_seal(current[name])
                for name in COMPONENTS), 'PROVIDER_PUBLICATION_BASELINE_DRIFT')
    plan = {'schema': PLAN_SCHEMA, 'context': state.context, 'sourceSha': source, **binding,
            'requestRef': request_ref, 'requestVersion': stored['version'],
            'registrationSha256': request_sha, 'definitionKey': 'opencode-' + provider['provider_id'],
            'operatorTLSProofSha256': tls_proof_sha, 'priorCatalog': {'name': prior_resource['metadata']['name'],
                'uid': prior_resource['metadata']['uid'], 'sha256': prior_sha},
            'basePolicy': {'name': base['metadata']['name'], 'uid': base['metadata']['uid'], 'seal': seal(base),
                           'digest': egress_base_digest(deployments['egress-gateway'])},
            'catalog': catalog, 'deployments': resources, 'replay': replay, 'postgres': postgres}
    if review_attempt is not None:
        require(SHA.fullmatch(review_attempt), 'PROVIDER_PUBLICATION_REVIEW_INVALID')
        plan['reviewAttemptSha256'] = review_attempt
    raw = compact(plan)
    write_durable(output, raw)
    return publication(plan, 'PLANNED', digest(raw))


def publication(plan, state, plan_sha, components=None):
    """Публикует только bounded метаданные выпуска без адресов и реквизитов установки."""
    value = {'schema': RECEIPT_SCHEMA, 'requestRef': plan['requestRef'], 'definitionKey': plan['definitionKey'], 'state': state,
             'registrationSha256': plan['registrationSha256'], 'catalogSha256': digest(plan['catalog']['data']['provider.json'].encode()),
             'planSha256': plan_sha}
    if components is not None:
        value['components'] = components
    return value


def egress_base_digest(deployment):
    _, container = find_exact(deployment['spec']['template']['spec']['containers'], 'egress-gateway')
    _, expected = find_exact(container['env'], 'EGRESS_GATEWAY_EXPECTED_POLICY_DIGEST')
    require(set(expected) == {'name', 'value'} and SHA.fullmatch(expected['value']), 'PROVIDER_PUBLICATION_BASE_POLICY_INVALID')
    return expected['value']


def load_plan(path, expected, state):
    """Сверяет immutable bytes плана и точную установку до использования readback."""
    plan = bootstrap_completion.pinned_json(path, expected, 1 << 20)
    require(isinstance(plan, dict) and ('reviewAttemptSha256' not in plan or SHA.fullmatch(plan['reviewAttemptSha256']))
            and set(plan) - {'reviewAttemptSha256'} == {'schema', 'context', 'sourceSha', 'clusterUID', 'namespaceUID', 'registrationSha256',
                          'definitionKey', 'requestRef', 'requestVersion', 'operatorTLSProofSha256', 'priorCatalog',
                          'basePolicy', 'catalog', 'deployments', 'replay', 'postgres'} and
            plan['schema'] == PLAN_SCHEMA and plan['context'] == state.context and
            REQUEST_REF.fullmatch(plan['requestRef']) and type(plan['requestVersion']) is int and
            0 < plan['requestVersion'] < 2**63 and
            re.fullmatch(r'opencode-[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?', plan['definitionKey']) and
            all(SHA.fullmatch(plan[name]) for name in ('registrationSha256', 'operatorTLSProofSha256')) and
            set(plan['deployments']) == set(COMPONENTS) and type(plan['replay']) is bool,
            'PROVIDER_PUBLICATION_PLAN_INVALID')
    require(target(state) == {field: plan[field] for field in ('clusterUID', 'namespaceUID')}, 'PROVIDER_PUBLICATION_TARGET_DRIFT')
    target_provider(plan)
    return plan


def target_provider(plan):
    """Извлекает ровно согласованный маршрут, включая повторную публикацию."""
    raw = plan['catalog']['data']['provider.json']
    require(plan['catalog'] == installer.catalog_configmap(raw), 'PROVIDER_PUBLICATION_PLAN_INVALID')
    configuration = installer.validate_configuration(exact_json(raw))
    matches = [item for item in configuration['providers'] if 'opencode-' + item['provider_id'] == plan['definitionKey']]
    require(len(matches) == 1 and registration(matches[0])[1] == plan['registrationSha256'], 'PROVIDER_PUBLICATION_PLAN_INVALID')
    return matches[0]


def egress_policy_matches(response, desired_catalog, desired_base):
    """Проверяет только штатные digest и состояния, читая ограниченный технический ответ."""
    if response.status != 200:
        return False
    raw = response.read(4097)
    if len(raw) > 4096:
        return False
    try:
        value = exact_json(raw)
    except (ValueError, RecursionError):
        return False
    return (
        isinstance(value, dict)
        and value.get('modelProviderCatalogDigest') == desired_catalog
        and value.get('digest') == desired_base
        and value.get('policyState') == 'ACTIVE'
        and value.get('processState') == 'READY'
        and value.get('resolverState') == 'CONFIGURED'
    )


def consumer_ready(state, name, pods, catalog_digest, base_digest):
    """Проверяет обслуживаемую политику либо готовность каждой реплики между двумя чтениями состава группы."""
    require(name in COMPONENTS and pods, 'PROVIDER_PUBLICATION_COHORT_DRIFT')
    try:
        if name == 'egress-gateway':
            return all(technical_pod_readback(
                state, pod, '/policy', lambda response: egress_policy_matches(response, catalog_digest, base_digest)
            ) for pod in pods)
        return all(technical_pod_readback(state, pod, '/readyz', lambda response: response.status == 204)
                   for pod in pods)
    except (OSError, http.client.HTTPException, subprocess.SubprocessError):
        return False


def owner_definition_ready(state, plan, provider, *, staged=False):
    """Сверяет точный дескриптор и доступность с ожидаемой фазой публикации."""
    visibility = 'NOT enabled' if staged else 'enabled'
    definition = plan['definitionKey'].encode().hex()
    descriptor = compact(provider).hex()
    statement = (
        'BEGIN READ ONLY; SET LOCAL statement_timeout=\'5s\'; '
        f'SELECT count(*) = 1 FROM control_plane.provider_definitions WHERE {visibility} '
        f"AND stable_key = convert_from(decode('{definition}', 'hex'), 'UTF8') AND adapter_key = stable_key "
        "AND capabilities->>'managedBy' = 'git' "
        f"AND capabilities->'modelProvider' = convert_from(decode('{descriptor}', 'hex'), 'UTF8')::jsonb; ROLLBACK;\n"
    )
    require(postgres_binding(state) == plan['postgres'], 'PROVIDER_PUBLICATION_POSTGRES_DRIFT')
    result = subprocess.run(postgres_command(state), input=statement.encode(), timeout=20, check=True, capture_output=True)
    return result.stdout.strip() == b't' and postgres_binding(state) == plan['postgres']


def observed_catalog(state, plan, plan_sha, *, broker_resume=None, staged=False, online=False):
    """Сверяет exact mounted bytes и живой cohort до terminal PUBLISHED."""
    prior = plan['priorCatalog']
    prior_resource, prior_raw, previous = live_catalog(state, prior['name'])
    require(prior_resource['metadata']['uid'] == prior['uid'] and digest(prior_raw.encode()) == prior['sha256'],
            'PROVIDER_PUBLICATION_BASELINE_DRIFT')
    raw = plan['catalog']['data']['provider.json']
    candidate = installer.validate_configuration(exact_json(raw))
    provider, replay = validate_append(previous, candidate, plan['registrationSha256'], plan['sourceSha'])
    require(replay == plan['replay'], 'PROVIDER_PUBLICATION_PLAN_INVALID')
    desired_name = plan['catalog']['metadata']['name']
    catalog_digest = digest(raw.encode())
    deployments = {name: read(state, 'deployment.apps/' + name) for name in COMPONENTS}
    base = plan['basePolicy']
    current_base = read(state, 'configmap/' + base['name'])
    require(installer.gateway_base_name(deployments['egress-gateway']) == base['name'] and
            metadata(current_base)['uid'] == base['uid'] and seal(current_base) == base['seal'] and
            egress_base_digest(deployments['egress-gateway']) == base['digest'], 'PROVIDER_PUBLICATION_BASE_POLICY_DRIFT')
    components = {}
    eligible = {}
    saw_prior = False
    for name in COMPONENTS:
        deployment = deployments[name]
        intent = plan['deployments'][name]
        mounted, *_ = catalog_mount(deployment, name)
        fingerprint = deployment_seal(deployment)
        require(intent['uid'] == deployment['metadata']['uid'], 'PROVIDER_PUBLICATION_DEPLOYMENT_REPLACED')
        if mounted == desired_name and fingerprint == intent['after']:
            require(not saw_prior, 'PROVIDER_PUBLICATION_ORDER_DRIFT')
            eligible[name] = deployment
        elif name == 'control-plane' and fingerprint == intent.get('stopped') and mounted == prior['name']:
            require(not saw_prior, 'PROVIDER_PUBLICATION_ORDER_DRIFT')
            components[name] = {'state': 'STOPPED_PRIOR', 'catalogSha256': prior['sha256']}
            continue
        else:
            require(mounted == prior['name'] and fingerprint == intent['before'], 'PROVIDER_PUBLICATION_DEPLOYMENT_DRIFT')
            saw_prior = True
        components[name] = {'state': 'AWAITING_READBACK' if name in eligible else 'PRIOR',
                            'catalogSha256': catalog_digest if name in eligible else prior['sha256']}
    if not eligible:
        return publication(plan, 'PLANNED', plan_sha, components)
    same, live_raw, _ = live_catalog(state, desired_name)
    require(live_raw == raw, 'PROVIDER_PUBLICATION_CATALOG_DRIFT')
    resume_deployment = None
    if broker_resume is not None:
        require(components['control-plane']['state'] == 'STOPPED_PRIOR' and 'secret-broker' in eligible,
                'PROVIDER_PUBLICATION_CP_RESUME_PREIMAGE_REQUIRED')
        resume_deployment = eligible.pop('secret-broker')
        require(broker_resume_fingerprint(state, resume_deployment, same['metadata']['uid']) == broker_resume,
                'PROVIDER_PUBLICATION_BROKER_RESUME_DRIFT')
    try:
        cohort = read_cohort(state, eligible)
        for name, deployment in eligible.items():
            require(cohort[name][:2] == (deployment['metadata']['uid'], deployment['metadata']['resourceVersion']),
                    'PROVIDER_PUBLICATION_COHORT_DRIFT')
            pods = cohort[name][3]
            if online or name != 'control-plane':
                require(consumer_ready(state, name, pods, catalog_digest, base['digest']),
                        'PROVIDER_PUBLICATION_COMPONENT_NOT_READY')
            if name == 'control-plane':
                require(owner_definition_ready(state, plan, provider, staged=staged), 'PROVIDER_PUBLICATION_DEFINITION_NOT_READY')
        require(read_cohort(state, eligible) == cohort and target(state) ==
                {field: plan[field] for field in ('clusterUID', 'namespaceUID')}, 'PROVIDER_PUBLICATION_COHORT_DRIFT')
        current, current_raw, _ = live_catalog(state, desired_name)
        require(current_raw == raw and current['metadata']['uid'] == same['metadata']['uid'], 'PROVIDER_PUBLICATION_CATALOG_DRIFT')
    except (Rejected, OSError, urllib.error.URLError, subprocess.SubprocessError):
        return publication(plan, 'AWAITING_READBACK', plan_sha, components)
    if resume_deployment is not None:
        require(broker_resume_fingerprint(state, resume_deployment, same['metadata']['uid']) == broker_resume,
                'PROVIDER_PUBLICATION_BROKER_RESUME_DRIFT')
    for name in eligible:
        components[name]['state'] = 'SERVED' if name == 'egress-gateway' else 'MOUNTED_AND_READY'
    if resume_deployment is not None:
        components['secret-broker']['state'] = 'MOUNTED_WAITING_CONTROL_PLANE'
    return publication(plan, 'PUBLISHED' if len(eligible) == len(COMPONENTS) else 'AWAITING_DEPLOYMENT', plan_sha, components)


def with_request_state(receipt, request):
    """Отличает готовность consumers от сохранённой квитанции публикации."""
    if receipt['state'] == 'PUBLISHED' and request['state'] != 'PUBLISHED':
        receipt['state'] = 'AWAITING_PUBLICATION'
    return receipt | {'requestState': request['state'], 'requestVersion': request['version']}


def approve_plan(state, plan, plan_sha):
    """Однократно закрепляет одобренный exact план в durable заявке."""
    source_identity(plan['sourceSha'])
    request = request_for_plan(state, plan, plan_sha)
    if request['state'] == 'SUBMITTED':
        request = transition(state, plan, plan_sha, request, 'approve')
    if request['state'] == 'PUBLISHED':
        return with_request_state(observed_catalog(state, plan, plan_sha), request)
    return with_request_state(publication(plan, request['state'], plan_sha), request)


def publish_after_readback(state, plan, plan_sha, request, allow_begin=False):
    """Фиксирует PUBLISHED только после готовности всех потребителей и exact owner descriptor."""
    receipt = observed_catalog(state, plan, plan_sha)
    if receipt['state'] != 'PUBLISHED' or request['state'] == 'PUBLISHED':
        return with_request_state(receipt, request)
    if request['state'] == 'APPROVED' and allow_begin:
        request = transition(state, plan, plan_sha, request, 'begin')
    require(request['state'] in ('APPLYING', 'RECONCILIATION_REQUIRED'), 'PROVIDER_PUBLICATION_REQUEST_NOT_APPLYING')
    current = installer.validate_configuration(exact_json(plan['catalog']['data']['provider.json']))
    descriptor = next(provider for provider in current['providers']
                      if 'opencode-' + provider['provider_id'] == plan['definitionKey'])
    request = transition(state, plan, plan_sha, request, 'publish', descriptor)
    return with_request_state(receipt, request)


PHASES = ('catalog', 'egress-gateway', 'secret-broker', 'stop-control-plane', 'control-plane')


def broker_resume_fingerprint(state, deployment, catalog_uid, ready=None):
    """Закрепляет прежний состав и процессы брокера независимо от статуса readiness его RPC к CP."""
    name = 'secret-broker'
    facts = metadata(deployment)
    uid = facts['uid']
    replicas = deployment['spec']['replicas']
    require(facts['name'] == name and replicas > 0, 'PROVIDER_PUBLICATION_BROKER_RESUME_DRIFT')
    owned = {}
    active = []
    replicasets, workload_pods = workload_inventory(state, name, uid)
    for replica in replicasets:
        if not any(owner.get('controller') is True and owner.get('uid') == uid
                   for owner in replica['metadata'].get('ownerReferences', [])):
            continue
        info = metadata(replica)
        locator = (info['name'], info['uid'])
        count = replica['spec'].get('replicas')
        require(locator not in owned and controller(replica, 'Deployment') == (name, uid) and
                (count == replicas or count == replica.get('status', {}).get('replicas', 0) == 0),
                'PROVIDER_PUBLICATION_BROKER_RESUME_DRIFT')
        owned[locator] = replica
        if count == replicas:
            active.append(locator)
    require(len(active) == 1, 'PROVIDER_PUBLICATION_BROKER_RESUME_DRIFT')
    owned_uids = {locator[1] for locator in owned}
    pods = {}
    pod_revisions = {}
    for pod in workload_pods:
        if pod_stopped(pod) or not (pod['metadata'].get('labels', {}).get('app.kubernetes.io/name') == name or
                any(owner.get('controller') is True and owner.get('uid') in owned_uids
                    for owner in pod['metadata'].get('ownerReferences', []))):
            continue
        info = metadata(pod)
        status = pod['status']
        require(info['name'] not in pods and controller(pod, 'ReplicaSet') == active[0] and
                status.get('phase') == 'Running' and not pod['spec'].get('ephemeralContainers') and
                not status.get('ephemeralContainerStatuses') and status.get('containerStatuses') and
                all(item.get('state', {}).get('running') and item.get('containerID')
                    for item in status['containerStatuses']),
                'PROVIDER_PUBLICATION_BROKER_RESUME_DRIFT')
        pod_revisions[info['name']] = (info['uid'], info['resourceVersion'])
        # Ready меняется при остановке CP. UID, spec, image/container IDs и state процессов остаются прежними.
        processes = {field: sorted(({key: item.get(key) for key in ('name', 'imageID', 'containerID', 'restartCount', 'state')}
                                    for item in status.get(field, [])), key=lambda item: item['name'])
                     for field in ('containerStatuses', 'initContainerStatuses')}
        pods[info['name']] = {'uid': info['uid'], 'seal': seal(pod), 'processes': processes}
    require(len(pods) == len({revision[0] for revision in pod_revisions.values()}) == replicas,
            'PROVIDER_PUBLICATION_BROKER_RESUME_DRIFT')
    current = read(state, 'deployment.apps/' + name)
    require(metadata(current)['uid'] == uid and metadata(current)['resourceVersion'] == facts['resourceVersion'],
            'PROVIDER_PUBLICATION_BROKER_RESUME_DRIFT')
    if ready is not None:
        rs_revisions = {locator: item['metadata']['resourceVersion'] for locator, item in owned.items()}
        require(ready == (uid, facts['resourceVersion'], rs_revisions, pod_revisions),
                'PROVIDER_PUBLICATION_BROKER_RESUME_DRIFT')
    return digest(compact({'uid': uid, 'catalogUID': catalog_uid, 'deployment': deployment_seal(current), 'pods': dict(sorted(pods.items())),
                           'sets': [(locator, seal(item)) for locator, item in sorted(owned.items())]}))


def capture_broker_resume(state, plan, catalog_uid):
    """Сохраняет доказательство готовности точного брокера до CAS остановки Control Plane."""
    name = 'secret-broker'
    deployment = read(state, 'deployment.apps/' + name)
    intent = plan['deployments'][name]
    require(metadata(deployment)['uid'] == intent['uid'] and deployment_seal(deployment) == intent['after'],
            'PROVIDER_PUBLICATION_BROKER_RESUME_DRIFT')
    ready = read_cohort(state, {name: deployment})[name]
    require(all(technical_pod_readback(state, pod, '/readyz', lambda response: response.status == 204) for pod in ready[3]),
            'PROVIDER_PUBLICATION_BROKER_NOT_READY')
    catalog, raw, _ = live_catalog(state, plan['catalog']['metadata']['name'])
    require(catalog['metadata']['uid'] == catalog_uid and raw == plan['catalog']['data']['provider.json'],
            'PROVIDER_PUBLICATION_CATALOG_DRIFT')
    return broker_resume_fingerprint(state, deployment, catalog_uid, ready)


def require_stopped(state, deployment):
    """Проверяет observed scale-down и полный набор собственных ReplicaSet и Pod."""
    name = deployment['metadata']['name']
    require(deployment['spec'].get('replicas') == 0 and deployment['metadata']['generation'] ==
            deployment.get('status', {}).get('observedGeneration') and
            all(deployment['status'].get(field, 0) == 0 for field in ('replicas', 'readyReplicas', 'availableReplicas', 'updatedReplicas')),
            'PROVIDER_PUBLICATION_STOP_PENDING')
    uid = deployment['metadata']['uid']
    sets, pods = workload_inventory(state, name, uid)
    owned = set()
    for replica in sets:
        owners = replica['metadata'].get('ownerReferences', [])
        if any(owner.get('controller') is True and owner.get('uid') == uid for owner in owners):
            require(controller(replica, 'Deployment') == (name, uid) and replica['spec'].get('replicas') ==
                    replica.get('status', {}).get('replicas', 0) == 0, 'PROVIDER_PUBLICATION_STOP_PENDING')
            owned.add(replica['metadata']['uid'])
    for pod in pods:
        facts = pod['metadata']
        if facts.get('labels', {}).get('app.kubernetes.io/name') == name or any(
                owner.get('controller') is True and owner.get('uid') in owned for owner in facts.get('ownerReferences', [])):
            require(pod_stopped(pod), 'PROVIDER_PUBLICATION_STOP_PENDING')
    after = read(state, 'deployment.apps/' + name)
    require(after['metadata']['uid'] == uid and after['metadata']['resourceVersion'] == deployment['metadata']['resourceVersion'],
            'PROVIDER_PUBLICATION_STOP_PENDING')


def maintenance_readback(state, closed_plan, evidence):
    """Читает уже подтверждённое штатное закрытие API и отсутствие Service endpoints."""
    plan = exact_json(bootstrap_completion.private_bytes(closed_plan, 1 << 20))
    require(plan.get('schema') == 'kodex.component-api-maintenance-plan/v1' and plan.get('action') == 'close' and
            plan.get('target', {}).get('context') == state.context, 'PROVIDER_PUBLICATION_MAINTENANCE_REQUIRED')
    events = [exact_json(line) for line in bootstrap_completion.private_bytes(evidence, 4 << 20).splitlines()]
    require(events and events[0].get('schema') == 'kodex.component-api-maintenance-evidence/v1' and
            events[0].get('maintenanceID') == plan.get('maintenanceID') and
            any(event.get('type') == 'INTENT' and event.get('step') == 'apply' and
                any(later.get('type') == 'OBSERVED' and later.get('state') == 'CLOSED' and
                    later.get('maintenanceID') == plan['maintenanceID'] and later.get('deploymentUID') == plan['deploymentUID']
                    for later in events[index+1:]) for index, event in enumerate(events)) and
            not any(event.get('type') == 'CLOSE_CANCEL_INTENT' for event in events),
            'PROVIDER_PUBLICATION_MAINTENANCE_REQUIRED')
    command = ['node', str(ROOT / 'tools/release/component-api-maintenance.mjs'), 'status', '--context', state.context,
               '--kubeconfig', str(state.kubeconfig), '--plan', str(closed_plan), '--evidence', str(evidence)]
    result = subprocess.run(command, cwd=ROOT, timeout=60, check=True, capture_output=True)
    value = exact_json(result.stdout)
    require(value.get('state') == 'CLOSED' and value.get('deploymentUID') == plan['deploymentUID'] and
            value.get('maintenanceID') == plan['maintenanceID'], 'PROVIDER_PUBLICATION_MAINTENANCE_REQUIRED')
    service = read(state, 'service/control-api-gateway')
    facts = metadata(service)
    require(service.get('apiVersion') == 'v1' and service.get('kind') == 'Service' and facts['name'] == 'control-api-gateway',
            'PROVIDER_PUBLICATION_MAINTENANCE_REQUIRED')
    slices = exact_json(state.call(['-n', NAMESPACE, 'get', 'endpointslices.discovery.k8s.io',
                                   '-l', 'kubernetes.io/service-name=control-api-gateway', '-o', 'json']))['items']
    for endpoint_slice in slices:
        owners = endpoint_slice['metadata'].get('ownerReferences', [])
        require(endpoint_slice['metadata'].get('namespace') == NAMESPACE and
                any(owner.get('kind') == 'Service' and owner.get('uid') == facts['uid'] and
                    owner.get('name') == facts['name'] for owner in owners) and not endpoint_slice.get('endpoints'),
                'PROVIDER_PUBLICATION_MAINTENANCE_ENDPOINTS_REMAIN')
    return {'maintenanceID': value['maintenanceID'], 'deploymentUID': value['deploymentUID'], 'serviceUID': facts['uid']}


def phase_operation(state, plan, step, *, online=False):
    """Возвращает точный preimage либо доказывает уже наблюдённый результат фазы."""
    require(not online or step in ('catalog', *COMPONENTS), 'PROVIDER_PUBLICATION_ONLINE_STEP_INVALID')
    desired = plan['catalog']
    desired_name = desired['metadata']['name']
    if step == 'catalog':
        current = read(state, 'configmap/' + desired_name, optional=True)
        if current is None:
            return ['-n', NAMESPACE, 'create', '-f', '-', '-o', 'name'], desired, None
        live, raw, _ = live_catalog(state, desired_name)
        require(raw == desired['data']['provider.json'] and current['metadata']['uid'] == live['metadata']['uid'],
                'PROVIDER_PUBLICATION_CATALOG_DRIFT')
        return None, None, live['metadata']['uid']
    name = 'control-plane' if step == 'stop-control-plane' else step
    deployment = read(state, 'deployment.apps/' + name)
    intent = plan['deployments'][name]
    facts = metadata(deployment)
    require(facts['uid'] == intent['uid'], 'PROVIDER_PUBLICATION_DEPLOYMENT_REPLACED')
    fingerprint = deployment_seal(deployment)
    before = intent['stopped'] if step == 'control-plane' and not online else intent['before']
    after = intent['stopped'] if step == 'stop-control-plane' else intent['after']
    if fingerprint == after:
        if step == 'stop-control-plane':
            require_stopped(state, deployment)
        return None, None, facts['resourceVersion']
    require(fingerprint == before, 'PROVIDER_PUBLICATION_DEPLOYMENT_DRIFT')
    if step == 'control-plane' and not online:
        require_stopped(state, deployment)
    expected = copy.deepcopy(deployment)
    operations = [{'op': 'test', 'path': '/metadata/uid', 'value': facts['uid']},
                  {'op': 'test', 'path': '/metadata/resourceVersion', 'value': facts['resourceVersion']}]
    if name == 'control-plane' and not online:
        replicas = 0 if step == 'stop-control-plane' else intent['replicas']
        operations.append({'op': 'replace', 'path': '/spec/replicas', 'value': replicas})
        expected['spec']['replicas'] = replicas
    if step != 'stop-control-plane':
        mounted, volume, container, pin = catalog_mount(deployment, name)
        require(mounted == plan['priorCatalog']['name'], 'PROVIDER_PUBLICATION_DEPLOYMENT_DRIFT')
        template = expected['spec']['template']['spec']
        template['volumes'][volume]['configMap']['name'] = desired_name
        operations.append({'op': 'replace', 'path': f'/spec/template/spec/volumes/{volume}/configMap/name', 'value': desired_name})
        if pin is not None:
            sha = digest(desired['data']['provider.json'].encode())
            template['containers'][container]['env'][pin]['value'] = sha
            operations.append({'op': 'replace', 'path': f'/spec/template/spec/containers/{container}/env/{pin}/value', 'value': sha})
    require(deployment_seal(expected) == after, 'PROVIDER_PUBLICATION_PLAN_INVALID')
    return ['-n', NAMESPACE, 'patch', 'deployment.apps/' + name, '--type=json', '--patch-file', '/dev/stdin', '-o', 'name'], operations, facts['resourceVersion']


def wait_network_consumer(state, plan, plan_sha, name, fence):
    """Держит штатный PostgreSQL fence до положительного readback смены сетевого потребителя."""
    deadline = time.monotonic() + 60
    expected = 'SERVED' if name == 'egress-gateway' else 'MOUNTED_AND_READY'
    while time.monotonic() < deadline:
        fence.ping()
        receipt = observed_catalog(state, plan, plan_sha)
        if receipt['components'][name]['state'] == expected:
            return
        time.sleep(2)


def require_phase_consumers(state, plan, plan_sha, step, broker_resume):
    """Требует живой egress и подходящее доказательство брокера перед изменениями Deployment."""
    if step == 'control-plane':
        require(isinstance(broker_resume, str) and SHA.fullmatch(broker_resume),
                'PROVIDER_PUBLICATION_BROKER_RESUME_REQUIRED')
        broker_state = 'MOUNTED_WAITING_CONTROL_PLANE'
    else:
        broker_resume = None
        broker_state = 'MOUNTED_AND_READY'
    receipt = observed_catalog(state, plan, plan_sha, broker_resume=broker_resume)
    if step in ('secret-broker', 'stop-control-plane', 'control-plane'):
        require(receipt['components']['egress-gateway']['state'] == 'SERVED', 'PROVIDER_PUBLICATION_EGRESS_NOT_READY')
    if step in ('stop-control-plane', 'control-plane'):
        require(receipt['components']['secret-broker']['state'] == broker_state, 'PROVIDER_PUBLICATION_BROKER_NOT_READY')


def apply_next(state, plan, plan_sha, directory, closed_plan, closed_evidence, readback_only=False, acknowledge_unapplied=False):
    """Выполняет максимум один CAS, а после неизвестного результата допускает только сверку."""
    source_identity(plan['sourceSha'])
    # Только онлайн-служба сверяет служебные адреса и устанавливает правило для одобренной пары адреса и порта.
    require(not target_provider(plan)['base_url'].startswith('http://'), 'PROVIDER_PUBLICATION_LOCAL_REQUIRES_ONLINE')
    require(directory.is_absolute() and directory.parent.resolve() == directory.parent,
            'PROVIDER_PUBLICATION_STATE_DIRECTORY_INVALID')
    with state_lock(directory):
        request = request_for_plan(state, plan, plan_sha)
        require(request['state'] != 'SUBMITTED', 'PROVIDER_PUBLICATION_REQUEST_APPROVAL_REQUIRED')
        if plan['replay'] or request['state'] == 'PUBLISHED':
            return publish_after_readback(state, plan, plan_sha, request, allow_begin=plan['replay'])
        journal_path = directory / 'operation.json'
        bound = maintenance_readback(state, closed_plan, closed_evidence)
        journal = exact_json(bootstrap_completion.private_bytes(journal_path)) if journal_path.exists() else {
            'planSha256': plan_sha, 'maintenance': bound, 'observed': [], 'intent': None, 'catalogUID': None, 'unapplied': [],
        }
        observed, pending = journal['observed'], journal['intent']
        require(journal['planSha256'] == plan_sha and journal['maintenance'] == bound and isinstance(observed, list) and
                observed == list(PHASES[:len(observed)]) and
                (pending is None or len(observed) < len(PHASES) and pending['step'] == PHASES[len(observed)]),
                'PROVIDER_PUBLICATION_JOURNAL_DRIFT')
        if 'catalog' in observed:
            current, raw, _ = live_catalog(state, plan['catalog']['metadata']['name'])
            require(current['metadata']['uid'] == journal['catalogUID'] and raw == plan['catalog']['data']['provider.json'],
                    'PROVIDER_PUBLICATION_CATALOG_DRIFT')
        if len(observed) == len(PHASES):
            return publish_after_readback(state, plan, plan_sha, request)
        step = PHASES[len(observed)]
        broker_resume = journal.get('brokerResumeSHA256')
        args, value, version = phase_operation(state, plan, step)
        if args is not None or step not in ('stop-control-plane', 'control-plane'):
            require_phase_consumers(state, plan, plan_sha, step, broker_resume)
        if args is None:
            require(pending is not None or step == 'catalog', 'PROVIDER_PUBLICATION_UNOWNED_TRANSITION')
            if request['state'] == 'RECONCILIATION_REQUIRED':
                if not readback_only:
                    return with_request_state(publication(plan, 'RECONCILIATION_REQUIRED', plan_sha), request) | {'phase': step}
                require(pending is not None, 'PROVIDER_PUBLICATION_JOURNAL_DRIFT')
                request = transition(state, plan, plan_sha, request, 'resume')
            journal['observed'].append(step)
            if step == 'catalog':
                journal['catalogUID'] = version
            journal['intent'] = None
            private_json(journal_path, journal)
            return with_request_state(publication(plan, 'PHASE_OBSERVED', plan_sha), request) | {'phase': step}
        if pending is not None:
            if acknowledge_unapplied:
                require(readback_only and pending['beforeVersion'] == version,
                        'PROVIDER_PUBLICATION_UNKNOWN_PREIMAGE_CHANGED')
                if request['state'] == 'RECONCILIATION_REQUIRED':
                    request = transition(state, plan, plan_sha, request, 'resume')
                journal['unapplied'].append(pending)
                journal['intent'] = None
                private_json(journal_path, journal)
                return with_request_state(publication(plan, 'UNAPPLIED_PREIMAGE_CONFIRMED', plan_sha), request) | {'phase': step}
            return with_request_state(publication(plan, 'RECONCILIATION_REQUIRED', plan_sha), request) | {'phase': step}
        require(request['state'] != 'RECONCILIATION_REQUIRED', 'PROVIDER_PUBLICATION_JOURNAL_RECONCILIATION_REQUIRED')
        if readback_only:
            return with_request_state(publication(plan, 'AWAITING_APPLY', plan_sha), request) | {'phase': step}
        with bound_fence(state, plan['postgres'], True) as fence:
            with fence.io_lock:
                fence.send('SELECT enabled FROM control_plane.installation_maintenance WHERE singleton FOR SHARE;\n')
                require(fence.line() == b't', 'PROVIDER_PUBLICATION_APPLICATION_MAINTENANCE_REQUIRED')
                fence.send("LOCK TABLE control_plane.provider_model_catalog_tasks, control_plane.provider_credential_renewal_tasks IN SHARE MODE NOWAIT; "
                           "SELECT NOT EXISTS (SELECT 1 FROM control_plane.provider_model_catalog_tasks WHERE state = 'CLAIMED') "
                           "AND NOT EXISTS (SELECT 1 FROM control_plane.provider_credential_renewal_tasks "
                           "WHERE state IN ('CLAIMED','AUTHORIZED','UNKNOWN_OUTCOME'));\n")
                require(fence.line() == b't', 'PROVIDER_PUBLICATION_PROVIDER_WORK_REMAINS')
            require(phase_operation(state, plan, step) == (args, value, version), 'PROVIDER_PUBLICATION_PREIMAGE_DRIFT')
            require(maintenance_readback(state, closed_plan, closed_evidence) == bound,
                    'PROVIDER_PUBLICATION_MAINTENANCE_DRIFT')
            state.call([*args, '--dry-run=server'], value)
            if step == 'stop-control-plane':
                journal['brokerResumeSHA256'] = capture_broker_resume(state, plan, journal['catalogUID'])
            elif step == 'control-plane':
                require_phase_consumers(state, plan, plan_sha, step, broker_resume)
            if request['state'] == 'APPROVED':
                request = transition(state, plan, plan_sha, request, 'begin')
            require(request['state'] == 'APPLYING' and request_for_plan(state, plan, plan_sha) == request,
                    'PROVIDER_PUBLICATION_REQUEST_NOT_APPLYING')
            fence.before_write()
            journal['intent'] = {'step': step, 'beforeVersion': version}
            private_json(journal_path, journal)
            try:
                state.call(args, value)
            except (Rejected, OSError, subprocess.SubprocessError):
                request = transition(state, plan, plan_sha, request, 'reconcile')
                return with_request_state(publication(plan, 'RECONCILIATION_REQUIRED', plan_sha), request) | {'phase': step}
            if step in ('egress-gateway', 'secret-broker'):
                wait_network_consumer(state, plan, plan_sha, step, fence)
        return with_request_state(publication(plan, 'AWAITING_PHASE_OBSERVATION', plan_sha), request) | {'phase': step}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_subparsers(dest='mode', required=True)
    for mode in ('extract', 'check-next', 'serve', 'export-request', 'plan', 'approve', 'readback', 'apply-next', 'reconcile'):
        child = modes.add_parser(mode)
        child.add_argument('--context', required=True)
        child.add_argument('--kubeconfig', type=Path, required=True)
        if mode in ('check-next', 'serve'):
            child.add_argument('--source-sha', required=True)
            child.add_argument('--state-directory', type=Path, required=True)
        elif mode in ('approve', 'readback', 'apply-next', 'reconcile'):
            child.add_argument('--plan', type=Path, required=True)
            child.add_argument('--plan-sha256', required=True)
            if mode in ('apply-next', 'reconcile'):
                child.add_argument('--state-directory', type=Path, required=True)
                child.add_argument('--closed-plan', type=Path, required=True)
                child.add_argument('--closed-evidence', type=Path, required=True)
                if mode == 'reconcile':
                    child.add_argument('--acknowledge-unapplied', action='store_true')
        else:
            child.add_argument('--output', type=Path, required=True)
        if mode in ('plan', 'export-request'):
            child.add_argument('--request-ref', required=True)
        if mode == 'plan':
            child.add_argument('--source-sha', required=True)
            child.add_argument('--registration', type=Path, required=True)
            child.add_argument('--tls-proof', type=Path, required=True)
    args = parser.parse_args()
    try:
        state = State(args.context, args.kubeconfig)
        if args.mode == 'extract':
            result = extract(state, args.output)
        elif args.mode == 'serve':
            import signal
            import sys
            from provider_catalog_online import serve
            signal.signal(signal.SIGTERM, lambda *_: sys.exit(0))
            from portable_wizard import Rejected as ConnectionRejected
            try:
                serve(state, args.source_sha, args.state_directory)
            except ConnectionRejected:
                raise Rejected('PROVIDER_PUBLICATION_CONNECTION_REQUIRED') from None
            return
        elif args.mode == 'check-next':
            from provider_route_review import check_next
            result = check_next(state, args.source_sha, args.state_directory)
        elif args.mode == 'export-request':
            result = export_request(state, args.request_ref, args.output)
        elif args.mode == 'plan':
            result = create_plan(state, args.source_sha, args.registration, args.tls_proof, args.output, args.request_ref)
        else:
            plan = load_plan(args.plan, args.plan_sha256, state)
            if args.mode == 'readback':
                request = request_for_plan(state, plan, args.plan_sha256)
                result = with_request_state(observed_catalog(state, plan, args.plan_sha256), request)
            elif args.mode == 'approve':
                result = approve_plan(state, plan, args.plan_sha256)
            else:
                result = apply_next(state, plan, args.plan_sha256, args.state_directory,
                                    args.closed_plan, args.closed_evidence, args.mode == 'reconcile',
                                    getattr(args, 'acknowledge_unapplied', False))
    except Rejected as err:
        raise SystemExit(str(err)) from None
    except (OSError, ValueError, KeyError, TypeError, IndexError, subprocess.SubprocessError, yaml.YAMLError):
        raise SystemExit('PROVIDER_PUBLICATION_INPUT_REJECTED') from None
    print(compact(result).decode())


if __name__ == '__main__':
    main()
