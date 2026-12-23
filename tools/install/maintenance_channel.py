"""Подготовка профиля отдельного канала по установленному Control Center без импорта секретов."""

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
    owner['env'].append({'name': FLAG, 'value': 'true'})
    resources.extend(channel)
