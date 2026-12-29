"""Подготовка профиля отдельного канала по установленному Control Center без импорта секретов."""

from copy import deepcopy
import re
import subprocess
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[2]
PROFILE = ROOT / 'deploy/k8s/base/control-maintenance'
NAME = 'control-maintenance'
SYSTEM = 'kodex-system'
FRONTEND = 'staff-control-center'
FLAG = 'CONTROL_PLANE_MAINTENANCE_CHANNEL_ENABLED'


def require(valid):
    if not valid:
        raise ValueError('MAINTENANCE_CHANNEL_PROFILE_MISMATCH')


def resource(values, kind, name):
    matches = [
        item
        for item in values
        if item['kind'] == kind and item['metadata']['name'] == name and item['metadata']['namespace'] == SYSTEM
    ]
    require(len(matches) == 1)
    return matches[0]['spec']


def render(values):
    """Берём адрес, точный ingress и образ из проверенного снимка установки. Новый домен не принимаем."""
    staff = resource(values, 'Deployment', FRONTEND)
    api = resource(values, 'Ingress', FRONTEND + '-api')
    ingress = resource(values, 'NetworkPolicy', FRONTEND + '-ingress')
    (container,) = staff['template']['spec']['containers']
    image = container['image']
    require(
        container['name'] == FRONTEND
        and re.fullmatch(r'[a-z0-9.:-]+(?:/[a-z0-9._-]+)*/kodex/staff-control-center@sha256:[0-9a-f]{64}', image)
        and not image.endswith('0' * 64)
    )
    (route,) = api['rules']
    (source,) = ingress['ingress']
    (peer,) = source['from']
    host = route['host']
    require(len(host) <= 253 and '.' in host)
    require(api['tls'] == [{'hosts': [host], 'secretName': FRONTEND + '-public-tls'}])
    require(route['http']['paths'][0]['backend']['service']['name'] == FRONTEND)
    require(source['ports'] == [{'port': 8443, 'protocol': 'TCP'}])
    mapping = {
        '__KODEX_PUBLIC_HOST__': host,
        '__KODEX_INGRESS_CLASS__': api['ingressClassName'],
        '__KODEX_INGRESS_NAMESPACE__': peer['namespaceSelector']['matchLabels']['kubernetes.io/metadata.name'],
        '__KODEX_INGRESS_POD_NAME__': peer['podSelector']['matchLabels']['app.kubernetes.io/name'],
    }
    raw = subprocess.run(
        ['kubectl', 'kustomize', str(PROFILE)], capture_output=True, check=True, timeout=15, text=True
    ).stdout
    for template, value in mapping.items():
        require(all(re.fullmatch(r'[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?', label) for label in value.split('.')))
        require(template in raw)
        raw = raw.replace(template, value)
    require('__KODEX_' not in raw)
    resources = list(yaml.safe_load_all(raw))
    result = resource(resources, 'Deployment', NAME)
    (target,) = result['template']['spec']['containers']
    require(target['name'] == NAME and result['replicas'] == 0)
    target['image'] = image
    require(resource(resources, 'NetworkPolicy', NAME)['ingress'] == ingress['ingress'])
    require(resource(resources, 'Ingress', NAME + '-api')['rules'][0]['host'] == host)
    attach_listener(values, resources, result)
    return resources


def attach(resources):
    """Добавляет профиль при установке. Действующий кластер обновляется отдельно по плану поставки."""
    require(not any(item['metadata']['name'].startswith(NAME) for item in resources))
    (ingress,) = [
        item for item in resources if item['kind'] == 'Ingress' and item['metadata']['name'] == FRONTEND + '-api'
    ]
    require(
        ingress['metadata']['annotations']['traefik.ingress.kubernetes.io/router.middlewares']
        == 'kodex-system-oauth2-control-center-auth@kubernetescrd'
    )
    spec = resource(resources, 'Deployment', 'control-plane')
    (owner,) = [item for item in spec['template']['spec']['containers'] if item['name'] == 'control-plane']
    require(not any(item['name'] == FLAG for item in owner['env']))
    channel = render(resources)
    # Канал создаётся после Kustomize основного профиля. Его селекторы остаются прежними.
    for item in channel:
        if item['kind'] == 'Deployment':
            for obj in (item, item['spec']['template']):
                require(obj['metadata']['labels'].setdefault('kodex.dev/profile', 'web-only') == 'web-only')
    owner['env'].append({'name': FLAG, 'value': 'true'})
    resources.extend(channel)


def attach_listener(values, resources, result):
    """Тот же подписанный шлюз с локальным слушателем. У публичного сервиса остаётся свой селектор."""
    gateway = 'control-api-gateway'
    workload = resource(values, 'Deployment', gateway)
    environment = 'kodex.dev/environment'
    label = workload['template']['metadata']['labels'].get(environment)
    require(isinstance(label, str) and label.strip())
    result['template']['metadata']['labels'][environment] = label
    pod = deepcopy(workload['template']['spec'])
    require(pod['automountServiceAccountToken'] is False and pod['serviceAccountName'] == gateway)
    api, issuer = pod['containers']
    require(api['name'] == gateway and issuer['name'] == 'internal-rpc-authority-issuer')
    require([c['name'] for c in pod['initContainers']] == ['internal-rpc-authority-socket-init'])
    for container in [api, issuer, *pod['initContainers']]:
        require(re.fullmatch(r'[^@]+@sha256:[0-9a-f]{64}', container['image'])
                and not container['image'].endswith('0' * 64))
    listen, = [e for e in api['env'] if e['name'] == 'CONTROL_API_GATEWAY_HTTP_LISTEN']
    https, = [p for p in api['ports'] if p['name'] == 'https']
    require(listen.get('value') == ':8443' and https['containerPort'] == 8443)
    listen['value'] = '127.0.0.1:9443'
    https.update(name='local-api', containerPort=9443)
    channel = result['template']['spec']
    require(not {v['name'] for v in pod['volumes']} & {v['name'] for v in channel['volumes']})
    pod['serviceAccountName'] = NAME
    if 'serviceAccount' in pod:
        pod['serviceAccount'] = NAME
    pod['containers'] = channel['containers'] + pod['containers']
    pod['volumes'] = channel['volumes'] + pod['volumes']
    result['template']['spec'] = pod
    attach_network(values, resources, gateway)


def attach_network(values, resources, gateway):
    """Разрешаем только исходящие зависимости и встречные правила, без входа основного шлюза."""
    key = 'app.kubernetes.io/name'
    target = resource(resources, 'NetworkPolicy', NAME + '-api')
    source = {'podSelector': deepcopy(target['podSelector'])}
    for suffix in ('-exact-runtime-paths', '-internal-rpc-authority-exact-paths'):
        net = resource(values, 'NetworkPolicy', gateway + suffix)
        require(net['podSelector']['matchLabels'][key] == gateway)
        for rule in net['egress']:
            require(rule.get('to') and rule.get('ports'))
            if any(peer.get('podSelector', {}).get('matchLabels', {}).get(key) == 'stt-tts-service'
                   for peer in rule['to']):
                continue
            require(all('podSelector' in peer and peer['podSelector'] for peer in rule['to']))
            if rule not in target['egress']:
                target['egress'].append(deepcopy(rule))
    peers = {'control-plane': 8443, 'secret-broker': 8443, 'kodex-nats': 4222, 'kodex-postgresql': 5432,
             'internal-rpc-authority-readback-attestor': 8443, 'internal-rpc-authority-restore-controller': 8443}
    for target_name, port in peers.items():
        dest = {'matchLabels': {key: target_name}}
        require(any(peer.get('podSelector', {}).get('matchLabels', {}).get(key) == target_name
                    and {'port': port, 'protocol': 'TCP'} in rule['ports']
                    for rule in target['egress'] for peer in rule['to']))
        resources.append({
            'apiVersion': 'networking.k8s.io/v1', 'kind': 'NetworkPolicy',
            'metadata': {'namespace': SYSTEM, 'name': NAME + '-to-' + target_name},
            'spec': {'podSelector': dest, 'policyTypes': ['Ingress'],
                     'ingress': [{'from': [deepcopy(source)], 'ports': [{'protocol': 'TCP', 'port': port}]}]},
        })

    # Для встроенного SSO нужна встречная сторона уже проверенного пути получения ключей.
    namespace_key = 'kubernetes.io/metadata.name'
    component = 'app.kubernetes.io/component'
    (sso, ports), = [(peer, rule['ports']) for rule in target['egress'] for peer in rule['to']
            if peer['podSelector'].get('matchLabels', {}).get(component)
            in ('identity-provider', '__KODEX_OIDC_POD_COMPONENT__')
            and len(rule['ports']) == 1 and rule['ports'][0]['protocol'] == 'TCP']
    port = ports[0]['port']
    require(port == '__KODEX_OIDC_TARGET_PORT__' or (type(port) is int and 1 <= port <= 65535))
    namespace = sso['namespaceSelector']['matchLabels'][namespace_key]
    require(namespace and sso['podSelector']['matchLabels'].get(key))
    source['namespaceSelector'] = {'matchLabels': {namespace_key: SYSTEM}}
    resources.append({
        'apiVersion': 'networking.k8s.io/v1', 'kind': 'NetworkPolicy',
        'metadata': {'namespace': namespace, 'name': NAME + '-to-sso'},
        'spec': {'podSelector': deepcopy(sso['podSelector']), 'policyTypes': ['Ingress'],
                 'ingress': [{'from': [source], 'ports': deepcopy(ports)}]},
    })
