"""Адреса локального инференса и точная политика выхода шлюза после согласования заявки."""

import ipaddress
import json
import re
from urllib.parse import urlsplit

from deployment_profile import require

PRIVATE = tuple(map(ipaddress.ip_network, ('10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16')))
DENIED = 'PROVIDER_DNS_NON_PUBLIC'
LABEL = re.compile(r'[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?')
LOCAL_PATH = re.compile(r'(?:/[a-zA-Z0-9_~-][a-zA-Z0-9._~-]*)*')


def private(address):
    """Отсекает также специальные диапазоны, считающиеся частными в стандартной библиотеке."""
    return any(address in network for network in PRIVATE)


def local_host(value):
    """Разрешает только канонический адрес с явным портом до первого DNS-запроса."""
    if len(value) > 512:
        raise ValueError()
    u = urlsplit(value)
    host = u.hostname or ''
    if (u.scheme != 'http' or not u.port or u.netloc != f'{host}:{u.port}' or value != u.geturl()
            or u.query or u.fragment or any(c in value for c in '%\\; \r\n\t')
            or not LOCAL_PATH.fullmatch(u.path) or len(host) > 253):
        raise ValueError()
    try:
        addr = ipaddress.ip_address(host)
    except ValueError:
        labels = host.split('.')
        if (len(labels) < 2 or not all(LABEL.fullmatch(label) for label in labels)
                or not 'a' <= labels[-1][0] <= 'z'):
            raise ValueError() from None
        if any(host == suffix or host.endswith('.' + suffix)
               for suffix in ('localhost', 'svc', 'cluster.local', 'arpa', 'onion', 'invalid',
                              'localhost.localdomain', 'metadata.google.internal')):
            raise ValueError() from None
    else:
        if not private(addr):
            raise ValueError()
    return host


def check_cluster(state, pins):
    """Запрещает служебные сети и все адреса узлов до публикации маршрута."""
    def rows(resource, expression):
        data = state.call(['get', resource, '-o', 'jsonpath=' + expression])
        require(0 < len(data) <= 1 << 20, DENIED)
        return data.decode().split()

    services = rows('servicecidrs.networking.k8s.io', '{.items[*].spec.cidrs[*]}')
    pods = rows('nodes', '{.items[*].spec.podCIDRs[*]}')
    nodes = rows('nodes', '{.items[*].status.addresses[*].address}')
    networks = [ipaddress.ip_network(value) for value in services + pods]
    require(services and pods and nodes and pins, DENIED)
    for pin in pins:
        prefix = ipaddress.ip_network(pin)
        addr = prefix.network_address
        require(private(addr) and prefix.prefixlen == 32 and str(addr) not in nodes
                and all(addr not in network for network in networks), DENIED)


def policy(provider, namespace):
    """Ограничивает отдельное правило одним портом и подтверждёнными адресами одной заявки."""
    return {
        'apiVersion': 'networking.k8s.io/v1', 'kind': 'NetworkPolicy',
        'metadata': {'namespace': namespace, 'name': 'inference-' + provider['provider_id']},
        'spec': {
            'podSelector': {'matchLabels': {'app.kubernetes.io/name': 'egress-gateway',
                                            'app.kubernetes.io/component': 'platform-egress'}},
            'policyTypes': ['Egress'],
            'egress': [{'to': [{'ipBlock': {'cidr': pin}} for pin in provider['address_cidrs']],
                        'ports': [{'protocol': 'TCP', 'port': urlsplit(provider['base_url']).port}]}],
        },
    }


def ensure_policy(state, provider, namespace, fence):
    """Создаёт правило один раз. После потери ответа сверяет его и не заменяет чужое правило."""
    pins = provider['address_cidrs']
    check_cluster(state, pins)
    desired = policy(provider, namespace)
    name = desired['metadata']['name']
    get = ['-n', namespace, 'get', 'networkpolicy.networking.k8s.io/' + name,
           '-o', 'json', '--ignore-not-found']
    raw = state.call(get)
    if not raw.strip():
        fence.before_write()
        state.call(['-n', namespace, 'create', '-f', '-'], desired)
        raw = state.call(get)
    actual = json.loads(raw)
    metadata = actual['metadata']
    require(metadata.get('namespace') == namespace and metadata.get('name') == name
            and not metadata.get('deletionTimestamp') and actual.get('spec') == desired['spec'],
            'PROVIDER_PUBLICATION_LOCAL_NETWORK_DRIFT')
