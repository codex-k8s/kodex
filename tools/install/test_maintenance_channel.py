"""Проверка итоговых прав, точек входа и привязки к установленному интерфейсу."""

import unittest
import subprocess
from functools import lru_cache

import yaml
from copy import deepcopy

from maintenance_channel import ROOT, FRONTEND, NAME, SYSTEM, render, resource


def item(kind, name, **spec):
    return {'kind': kind, 'metadata': {'namespace': SYSTEM, 'name': name}, 'spec': spec}


@lru_cache(maxsize=1)
def gateway_resources():
    raw = subprocess.run(['kubectl', 'kustomize', str(ROOT / 'deploy/k8s/profiles/web-only')],
                         capture_output=True, check=True, timeout=60, text=True).stdout
    return [v for v in yaml.safe_load_all(raw.replace('0' * 64, 'b' * 64))
            if v and v['metadata']['name'].startswith('control-api-gateway')
            and v['kind'] in ('Deployment', 'NetworkPolicy')]


def installed():
    host = 'control.example.invalid'
    image = 'registry.example.invalid:5000/kodex/staff-control-center@sha256:' + 'b' * 64
    return [
        item('Deployment', FRONTEND, template={'spec': {'containers': [{'name': FRONTEND, 'image': image}]}}),
        item(
            'Ingress',
            FRONTEND + '-api',
            ingressClassName='traefik',
            tls=[{'hosts': [host], 'secretName': FRONTEND + '-public-tls'}],
            rules=[{'host': host, 'http': {'paths': [{'backend': {'service': {'name': FRONTEND}}}]}}],
        ),
        item(
            'NetworkPolicy',
            FRONTEND + '-ingress',
            ingress=[
                {
                    'from': [
                        {
                            'namespaceSelector': {'matchLabels': {'kubernetes.io/metadata.name': 'ingress'}},
                            'podSelector': {'matchLabels': {'app.kubernetes.io/name': 'ingress-controller'}},
                        }
                    ],
                    'ports': [{'protocol': 'TCP', 'port': 8443}],
                }
            ],
        ),
    ] + deepcopy(gateway_resources())


class MaintenanceChannel(unittest.TestCase):
    def test_reconnect_capacity_after_gateway_replacement(self):
        source = installed()
        for objects, deployment in [(source, 'control-api-gateway'), (render(deepcopy(source)), NAME)]:
            containers = resource(objects, 'Deployment', deployment)['template']['spec']['containers']
            gateway, = [c for c in containers if c['name'] == 'control-api-gateway']
            values = {e['name']: e.get('value') for e in gateway['env']}
            with self.subTest(deployment=deployment):
                self.assertEqual(values['CONTROL_API_GATEWAY_PER_SUBJECT_WEBSOCKET_CONCURRENCY'], '16')
                self.assertEqual(values['CONTROL_API_GATEWAY_MAXIMUM_WEBSOCKET_CONCURRENCY'], '128')
                self.assertEqual(values['CONTROL_API_GATEWAY_RATE_LIMIT'], '120')

    def test_listener_environment_and_sso(self):
        source = installed()
        labels = resource(source, 'Deployment', 'control-api-gateway')['template']['metadata']['labels']
        labels['kodex.dev/environment'] = 'local-test'
        objects = render(source)
        target = resource(objects, 'Deployment', NAME)['template']['metadata']['labels']
        self.assertEqual(target['kodex.dev/environment'], 'local-test')
        self.assertEqual(target['app.kubernetes.io/name'], NAME)
        sso, = [obj for obj in objects if obj['metadata']['name'] == NAME + '-to-sso']
        self.assertEqual(sso['metadata']['namespace'], '__KODEX_OIDC_NAMESPACE__')
        self.assertEqual(sso['spec']['podSelector']['matchLabels']['app.kubernetes.io/name'], '__KODEX_OIDC_POD_NAME__')
        self.assertEqual(sso['spec']['ingress'], [{
            'ports': [{'protocol': 'TCP', 'port': '__KODEX_OIDC_TARGET_PORT__'}],
            'from': [{'namespaceSelector': {'matchLabels': {'kubernetes.io/metadata.name': SYSTEM}},
                      'podSelector': resource(objects, 'NetworkPolicy', NAME + '-api')['podSelector']}],
        }])
        del labels['kodex.dev/environment']
        with self.assertRaises(ValueError):
            render(source)

    def test_isolated_route(self):
        source = installed()
        objects = render(deepcopy(source))
        pod = resource(objects, 'Deployment', NAME)['template']['spec']
        self.assertFalse(pod['automountServiceAccountToken'])
        self.assertEqual(
            pod['containers'][0]['image'], source[0]['spec']['template']['spec']['containers'][0]['image']
        )
        self.assertEqual(resource(objects, 'NetworkPolicy', NAME)['egress'], [])
        route = resource(objects, 'Ingress', NAME + '-api')['rules'][0]['http']['paths']
        self.assertEqual([(r['path'], r['pathType']) for r in route], [
            ('/maintenance/v1/check', 'Exact'),
            ('/maintenance/api/v1/administration', 'Exact'),
            ('/maintenance/api/v1/administration/backups', 'Exact'),
            ('/maintenance/api/v1/administration/availability', 'Exact'),
        ])
        (role,) = [o for o in objects if o['kind'] == 'Role']
        self.assertEqual(
            [(r['resources'], r['resourceNames'], r['verbs']) for r in role['rules']],
            [
                (
                    ['deployments'],
                    [
                        NAME,
                        'control-api-gateway',
                        'control-plane',
                        'secret-broker',
                        'egress-gateway',
                        'staff-control-center',
                    ],
                    ['get'],
                ),
                (['deployments/scale'], [NAME], ['update']),
                (['configmaps'], [NAME + '-window'], ['get', 'update']),
            ],
        )
        (conf,) = [
            o['data']['channel.conf'] for o in objects if o['kind'] == 'ConfigMap' and 'channel.conf' in o['data']
        ]
        for required in [
            'ssl_verify_client on;',
            'CN=kodex-maintenance-ingress',
            'access_log off;',
            'alias /var/run/window/check;',
        ]:
            self.assertIn(required, conf)
        self.assertEqual(conf.count('proxy_pass '), 3)
        for path in ('/api/v1/administration', '/api/v1/administration/backups', '/api/v1/administration/availability'):
            self.assertIn('if ($request_uri != /maintenance' + path + ') { return 404; }', conf)
            self.assertIn('proxy_pass https://administration' + path + ';', conf)
        self.assertIn('proxy_ssl_verify on;', conf)
        self.assertIn('proxy_ssl_name control-api.kodex.local;', conf)
        self.assertIn('proxy_next_upstream off;', conf)
        ca, = [v['secret'] for v in pod['volumes'] if v['name'] == 'gateway-ca']
        self.assertEqual(ca['items'], [{'key': 'ca.crt', 'path': 'ca.crt'}])
        self.assertEqual(ca['secretName'], 'control-api-gateway-public-tls-material')
        egress = resource(objects, 'NetworkPolicy', NAME + '-api')['egress']
        ingress = resource(objects, 'NetworkPolicy', 'control-api-from-maintenance')
        self.assertEqual(ingress['ingress'], [])
        self.assertNotIn('control-api-gateway', str(egress))
        self.assertNotIn('stt-tts-service', str(egress))
        self.assertIn('127.0.0.1:9443', conf)
        self.assertNotIn('control-api-gateway.', conf)
        self.assertEqual(pod['serviceAccountName'], NAME)
        proxy, gateway, issuer = pod['containers']
        self.assertEqual(len(proxy['volumeMounts']), 5)
        self.assertEqual(issuer['name'], 'internal-rpc-authority-issuer')
        listen, = [v for v in gateway['env'] if v['name'] == 'CONTROL_API_GATEWAY_HTTP_LISTEN']
        self.assertEqual(listen['value'], '127.0.0.1:9443')
        self.assertNotIn('127.0.0.1:9443', str(source))
        self.assertEqual(len({v['name'] for v in pod['volumes']}), len(pod['volumes']))
        for destination in ('control-plane', 'secret-broker', 'kodex-nats', 'kodex-postgresql',
                            'internal-rpc-authority-readback-attestor', 'internal-rpc-authority-restore-controller'):
            policy = resource(objects, 'NetworkPolicy', NAME + '-to-' + destination)
            self.assertEqual(policy['ingress'][0]['from'], [
                {'podSelector': resource(objects, 'NetworkPolicy', NAME + '-api')['podSelector']}])

    def test_missing_issuer_and_unknown_listener(self):
        for mode in ('issuer', 'listener', 'destination'):
            source = installed()
            pod = resource(source, 'Deployment', 'control-api-gateway')['template']['spec']
            if mode == 'issuer':
                pod['containers'].pop()
            elif mode == 'listener':
                pod['containers'][0]['ports'][0]['containerPort'] = 9999
            else:
                net = resource(source, 'NetworkPolicy', 'control-api-gateway-exact-runtime-paths')
                net['egress'][0]['to'] = [{}]
            with self.assertRaises(ValueError):
                render(source)

    def test_reject_ambiguous_peers_and_mutable_image(self):
        objects = installed()
        objects[0]['spec']['template']['spec']['containers'][0]['image'] = 'example.invalid/latest'
        with self.assertRaises(ValueError):
            render(objects)
        objects = installed()
        objects[2]['spec']['ingress'][0]['from'].append({})
        with self.assertRaises(ValueError):
            render(objects)
