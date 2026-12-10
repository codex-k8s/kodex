#!/usr/bin/env python3
"""Закрытый каталог маршрутов OpenCode; секретный ввод только из файла."""
import argparse
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import re
import secrets
import stat
import subprocess
import sys
import tempfile
from urllib.parse import urlsplit

import jsonschema
import yaml
from referencing import Registry, Resource

ROOT = Path(__file__).resolve().parents[2]
CONFIGURATION_MAX_BYTES = 524288
REGISTRATION_MAX_BYTES = 65536
OPENCODE_ENGINE_VERSION = '2.4.6'


def unique_object(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError()
        result[key] = value
    return result


def configuration(path):
    with Path(path).open("rb") as source:
        if not stat.S_ISREG(os.fstat(source.fileno()).st_mode):
            raise ValueError()
        raw = source.read(CONFIGURATION_MAX_BYTES + 1)
    if not 0 < len(raw) <= CONFIGURATION_MAX_BYTES:
        raise ValueError()
    value = json.loads(raw, object_pairs_hook=unique_object)
    return validate_configuration(value)


def read_regular_file(path, limit, *, private=False):
    """Читает ограниченный обычный файл без следования ссылке и ожидания FIFO."""
    descriptor = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(descriptor, 'rb') as stream:
        info = os.fstat(stream.fileno())
        if not stat.S_ISREG(info.st_mode) or not 0 < info.st_size <= limit:
            raise ValueError()
        if private and (info.st_uid != os.getuid() or stat.S_IMODE(info.st_mode) != 0o600):
            raise ValueError()
        raw = stream.read(limit + 1)
    if not 0 < len(raw) <= limit:
        raise ValueError()
    return raw


def validate_configuration(value):
    runner_schema = json.loads((ROOT / 'contracts/runtime-controller/v10/agent-runner-input.schema.json').read_text())
    schema = json.loads((ROOT / 'contracts/model-provider/v1/catalog.schema.json').read_text())
    registry = Registry().with_resource(runner_schema['$id'], Resource.from_contents(runner_schema))
    jsonschema.Draft202012Validator(schema, registry=registry).validate(value)
    keys, hosts = set(), {}
    default_found = False
    for provider in value['providers']:
        validate_provider(provider)
        identity = 'opencode-' + provider['provider_id']
        if identity in keys:
            raise ValueError()
        keys.add(identity)
        host, pins = urlsplit(provider['base_url']).hostname, sorted(provider['address_cidrs'])
        if host in hosts and hosts[host] != pins:
            raise ValueError()
        hosts[host] = pins
        if identity == value['default_provider']:
            if value['default_model'] not in {model['id'] for model in provider['models']}:
                raise ValueError()
            default_found = True
    if not default_found:
        raise ValueError()
    return value


def zai_coding_plan(revision, addresses, default_model):
    # Coding Plan — самостоятельный маршрут. Обычный paid API и latest SDK metadata не выбираются автоматически.
    models = ('glm-5.3', 'glm-5.3-flash')
    if default_model not in models:
        raise ValueError()
    return validate_configuration({
        'schema': 'kodex.model-provider-catalog/v1', 'managed_by': 'git', 'source_revision': revision,
        'default_provider': 'opencode-zai-coding-plan', 'default_model': default_model,
        'providers': [{
            'schema': 'kodex.model-provider/v1', 'managed_by': 'git', 'source_revision': revision,
            'engine': 'opencode', 'engine_version': OPENCODE_ENGINE_VERSION, 'tool_mode': 'managed_mcp',
            'provider_id': 'zai-coding-plan', 'base_url': 'https://api.z.ai/api/coding/paas/v4',
            'api': 'CHAT_COMPLETIONS', 'route_kind': 'DIRECT', 'address_cidrs': addresses,
            'models': [{'id': model, 'context_window_tokens': 1000000, 'maximum_output_tokens': 32768} for model in models],
        }],
    })


def extend_with_zai_coding_plan(base, preset, select_default):
    revision = preset['source_revision']
    route = preset['providers'][0]
    # Новая редакция каталога сохраняет точные дескрипторы уже допущенных маршрутов.
    providers = list(base['providers'])
    existing = next((provider for provider in providers if provider['provider_id'] == route['provider_id']), None)
    if existing is None:
        providers.append(route)
    elif existing != {**route, 'source_revision': existing['source_revision']}:
        raise ValueError()
    result = {**base, 'source_revision': revision, 'providers': providers}
    if select_default:
        result.update(default_provider=preset['default_provider'], default_model=preset['default_model'])
    return validate_configuration(result)


def prepare_registration(registration_path, configuration_path, revision, addresses, output_path):
    """Готовит новый файл каталога с точным маршрутом и сохраняет действующие определения."""
    target = Path(output_path)
    if (re.fullmatch(r'[a-f0-9]{40}', revision) is None
            or target.resolve() in (Path(registration_path).resolve(), Path(configuration_path).resolve())):
        raise ValueError()
    registration = json.loads(read_regular_file(registration_path, REGISTRATION_MAX_BYTES).decode('utf-8'),
                              object_pairs_hook=unique_object)
    schema = json.loads((ROOT / 'contracts/model-provider/v1/registration.schema.json').read_text())
    jsonschema.Draft202012Validator(schema).validate(registration)
    base = validate_configuration(json.loads(read_regular_file(configuration_path, CONFIGURATION_MAX_BYTES).decode('utf-8'),
                                             object_pairs_hook=unique_object))
    route = {
        **registration,
        'schema': 'kodex.model-provider/v1', 'managed_by': 'git', 'source_revision': revision,
        'engine': 'opencode', 'engine_version': OPENCODE_ENGINE_VERSION, 'tool_mode': 'managed_mcp',
        'address_cidrs': addresses,
    }
    existing = next((provider for provider in base['providers'] if provider['provider_id'] == route['provider_id']), None)
    if existing is None:
        candidate = {**base, 'source_revision': revision, 'providers': [*base['providers'], route]}
    elif existing == {**route, 'source_revision': existing['source_revision']}:
        # Повтор сохраняет прежнюю ревизию маршрута и всю текущую редакцию каталога.
        candidate = base
    else:
        raise ValueError()
    validate_configuration(candidate)
    payload = (json.dumps(candidate, ensure_ascii=False, sort_keys=True, indent=2) + '\n').encode()
    if len(payload) > CONFIGURATION_MAX_BYTES:
        raise ValueError()
    validate_public_registration_route(payload, route['provider_id'])
    with tempfile.NamedTemporaryFile(dir=target.parent, prefix='.model-provider-registration-') as staged:
        staged.write(payload)
        staged.flush()
        os.fsync(staged.fileno())
        try:
            os.link(staged.name, target)
        except FileExistsError:
            if read_regular_file(target, CONFIGURATION_MAX_BYTES, private=True) != payload:
                raise ValueError() from None


def validate_public_registration_route(payload, provider_id):
    """Проверяет дескриптор штатным Go-валидатором без DNS и сетевых запросов."""
    go_env = {key: os.environ[key] for key in ('PATH', 'HOME', 'GOPATH', 'GOMODCACHE', 'GOCACHE', 'TMPDIR')
              if key in os.environ}
    go_env.update(GOENV='off', GOWORK='off', GOTOOLCHAIN='local', GOPROXY='off', GOSUMDB='off')
    subprocess.run(['go', 'run', '-mod=readonly', './cmd/model-provider-registration-validate', 'opencode-' + provider_id],
                   cwd=ROOT / 'services/external/egress-gateway', env=go_env, input=payload, check=True, timeout=120,
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def validate_provider(value):
    if len(json.dumps(value, separators=(',', ':'), ensure_ascii=False).encode()) > 32768:
        raise ValueError()
    endpoint = urlsplit(value['base_url'])
    if (endpoint.scheme != 'https' or endpoint.username or endpoint.password or endpoint.query or endpoint.fragment
            or endpoint.port not in (None, 443) or endpoint.netloc not in (endpoint.hostname, endpoint.hostname + ':443')
            or not re.fullmatch(r'[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?', endpoint.hostname)
            or '.' not in endpoint.hostname or endpoint.hostname.endswith('.')
            or endpoint.path.endswith('/') or '%' in endpoint.path or '\\' in endpoint.path
            or '//' in endpoint.path or '/.' in endpoint.path or ';' in endpoint.path
            or any(part in ('.', '..') for part in endpoint.path.split('/'))):
        raise ValueError()
    try:
        ipaddress.ip_address(endpoint.hostname)
    except ValueError:
        pass
    else:
        raise ValueError()
    pins = value['address_cidrs']
    if len(set(pins)) != len(pins):
        raise ValueError()
    for pin in pins:
        network = ipaddress.ip_network(pin, strict=True)
        address = network.network_address
        if (str(network) != pin or network.prefixlen != network.max_prefixlen or address.is_loopback or address.is_link_local
                or address.is_multicast or address.is_unspecified or getattr(address, 'ipv4_mapped', None)):
            raise ValueError()
    models = value['models']
    if len({model['id'] for model in models}) != len(models):
        raise ValueError()
    for model in models:
        if (model['maximum_output_tokens'] > model['context_window_tokens'] or len(model['id'].encode()) > 128
                or model['id'].strip() != model['id'] or any(ord(c) < 32 or ord(c) == 127 for c in model['id'])):
            raise ValueError()
        api = value.get('api')
        budget = model.get('thinking_budget_tokens')
        if budget is not None and (type(budget) is not int or api != 'MESSAGES'
                                   or budget > model['maximum_output_tokens'] // 2):
            raise ValueError()
        reasoning = model.get('reasoning_effort')
        if reasoning is None:
            continue
        allowed = reasoning['allowed_efforts']
        if (api not in ('CHAT_COMPLETIONS', 'RESPONSES') or reasoning['default_effort'] not in allowed
                or api == 'CHAT_COMPLETIONS' and not set(allowed) <= {'low', 'medium', 'high'}):
            raise ValueError()
    return value


def upsert_named(items, updates):
    # Изменяются только объявленные managed keys; порядок остальных элементов сохраняется.
    seen = set()
    output = []
    for item in items:
        name = item['name']
        if name not in updates:
            output.append(item)
            continue
        if name in seen:
            raise ValueError()
        seen.add(name)
        if updates[name] is not None:
            output.append(updates[name])
    output.extend(value for name, value in updates.items() if name not in seen and value is not None)
    return output


def render(config, path, default_model, *, release_overlay=False):
    if default_model and default_model != config['default_model']:
        raise ValueError()
    target = Path(path)
    resources = [r for r in yaml.safe_load_all(target.read_text()) if r]
    previous_policy = None
    raw = json.dumps(config, ensure_ascii=False, separators=(',', ':'), sort_keys=True)
    name = 'kodex-model-provider-' + hashlib.sha256(raw.encode()).hexdigest()[:16]
    wanted = {'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': name, 'namespace': 'kodex-system', 'labels': {'app.kubernetes.io/part-of': 'kodex'}},
              'immutable': True, 'data': {'provider.json': raw}}
    existing = [item for item in resources if item['kind'] == 'ConfigMap' and item['metadata']['name'] == name and item['metadata'].get('namespace') == 'kodex-system']
    if len(existing) > 1 or existing and existing[0] != wanted:
        raise ValueError()
    if not existing:
        resources.append(wanted)
    seen = set()
    for resource in resources:
        kind, identity = resource['kind'], resource['metadata']['name']
        if kind == 'ConfigMap' and identity.startswith('egress-gateway-policy-'):
            if previous_policy is not None:
                raise ValueError('exact base egress policy required')
            previous_policy = resource['data']['policy.json']
            policy = json.loads(previous_policy, object_pairs_hook=unique_object)
            if 'modelProvider' in policy['spec']:
                raise ValueError()
            policy['spec']['modelProviderCatalog'] = config
            for provider in config['providers']:
                destination = {'hostname': urlsplit(provider['base_url']).hostname, 'port': 443}
                if destination not in policy['spec']['destinations']:
                    policy['spec']['destinations'].append(destination)
            resource['data']['policy.json'] = json.dumps(policy, separators=(',', ':'), sort_keys=True)
            seen.add('egress-gateway')
        if kind == 'Deployment' and identity in ('control-plane', 'secret-broker'):
            pod = resource['spec']['template']['spec']
            container = next(c for c in pod['containers'] if c['name'] == identity)
            prefix = identity.upper().replace('-', '_')
            entries = {
                prefix + '_MODEL_PROVIDER_CONFIGURATION_FILE': {'name': prefix + '_MODEL_PROVIDER_CONFIGURATION_FILE', 'value': '/var/run/config/kodex/model-provider/provider.json'},
                prefix + '_MODEL_PROVIDER_DEFAULT_MODEL': {'name': prefix + '_MODEL_PROVIDER_DEFAULT_MODEL', 'value': default_model} if identity == 'control-plane' and default_model else None,
            }
            container['env'] = upsert_named(container.get('env', []), entries)
            container['volumeMounts'] = upsert_named(container.get('volumeMounts', []), {'model-provider': {'name': 'model-provider', 'mountPath': '/var/run/config/kodex/model-provider', 'readOnly': True}})
            pod['volumes'] = upsert_named(pod.get('volumes', []), {'model-provider': {'name': 'model-provider', 'configMap': {'name': name}}})
            seen.add(identity)
    if seen != {'control-plane', 'secret-broker', 'egress-gateway'}:
        raise ValueError()
    if release_overlay:
        import egress_bootstrap_projection
        resources = egress_bootstrap_projection.bind_release_policy(resources, previous_policy)
    target.write_text(yaml.safe_dump_all(resources, sort_keys=False))


def prepare_auth(config, input_path, output_path):
    path = Path(input_path)
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW)
    try:
        info = os.fstat(fd)
        if not path.is_absolute() or not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or info.st_uid != os.getuid() or info.st_mode & 0o077:
            raise ValueError()
        key = os.read(fd, 16385).decode()
        if not 8 <= len(key.encode()) <= 16384 or any(char.isspace() or ord(char) < 32 or ord(char) == 127 for char in key):
            raise ValueError()
        encoded = json.dumps({'auth_mode': 'gateway-api-key', 'provider_definition_key': config['default_provider'], 'API_KEY': key, 'cache_namespace_key': secrets.token_hex(32)}).encode()
        target = Path(output_path)
        parent = target.parent.stat()
        if not target.is_absolute() or not stat.S_ISDIR(parent.st_mode) or parent.st_mode & 0o077 or parent.st_uid != os.getuid():
            raise ValueError()
        if target.exists():
            existing = os.open(target, os.O_RDONLY | os.O_NOFOLLOW)
            try:
                info = os.fstat(existing)
                if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or info.st_uid != os.getuid() or info.st_mode & 0o077 or info.st_size > 32768:
                    raise ValueError()
                previous = json.loads(os.read(existing, 32769), object_pairs_hook=unique_object)
                expected = json.loads(encoded)
                namespace = previous.pop('cache_namespace_key', '')
                expected.pop('cache_namespace_key')
                if previous != expected or not re.fullmatch(r'[a-f0-9]{64}', namespace):
                    raise ValueError()
                return
            finally:
                os.close(existing)
        out = os.open(target, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
        with os.fdopen(out, 'wb') as stream:
            stream.write(encoded)
    finally:
        os.close(fd)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('mode', choices=('validate', 'render', 'prepare-auth', 'preset-zai-coding-plan', 'prepare-registration'))
    parser.add_argument('--configuration')
    parser.add_argument('--registration')
    parser.add_argument('--source-revision')
    parser.add_argument('--address-cidr', action='append')
    parser.add_argument('--render')
    parser.add_argument('--release-overlay', action='store_true')
    parser.add_argument('--default-model', default='')
    parser.add_argument('--api-key-file')
    parser.add_argument('--output')
    args = parser.parse_args()
    if args.release_overlay and args.mode != 'render':
        raise ValueError()
    if args.mode == 'prepare-registration':
        if (args.render or args.api_key_file or args.default_model or not args.registration or not args.configuration
                or not args.output or not args.source_revision or not args.address_cidr):
            raise ValueError()
        prepare_registration(args.registration, args.configuration, args.source_revision, args.address_cidr, args.output)
        print('Model provider operation completed')
        return
    if args.registration:
        raise ValueError()
    if args.mode == 'preset-zai-coding-plan':
        if args.render or args.api_key_file or not args.output or not args.source_revision or not args.address_cidr:
            raise ValueError()
        config = zai_coding_plan(args.source_revision, args.address_cidr, args.default_model or 'glm-5.3')
        if args.configuration:
            config = extend_with_zai_coding_plan(configuration(args.configuration), config, bool(args.default_model))
        payload = (json.dumps(config, ensure_ascii=False, sort_keys=True, indent=2) + '\n').encode()
        if len(payload) > CONFIGURATION_MAX_BYTES:
            raise ValueError()
        out = os.open(args.output, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
        with os.fdopen(out, 'wb') as stream:
            stream.write(payload)
        print('Model provider operation completed')
        return
    if not args.configuration or args.source_revision or args.address_cidr:
        raise ValueError()
    config = configuration(args.configuration)
    if args.mode == 'render':
        render(config, args.render, args.default_model, release_overlay=args.release_overlay)
    elif args.mode == 'prepare-auth':
        prepare_auth(config, args.api_key_file, args.output)
    print('Model provider operation completed')


if __name__ == '__main__':
    try:
        main()
    except Exception:
        sys.exit('Model provider operation rejected')
