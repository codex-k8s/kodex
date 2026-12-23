"""Проверка итоговых прав, точек входа и привязки к установленному интерфейсу."""

import unittest
from copy import deepcopy

from maintenance_channel import FRONTEND, NAME, SYSTEM, render, resource


def item(kind, name, **spec):
    return {'kind': kind, 'metadata': {'namespace': SYSTEM, 'name': name}, 'spec': spec}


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
    ]


class MaintenanceChannel(unittest.TestCase):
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
        self.assertEqual(len(egress), 2)
        self.assertEqual(egress[1]['to'], [{'podSelector': ingress['podSelector']}])
        self.assertEqual(egress[1]['ports'], [{'protocol': 'TCP', 'port': 8443}])
        labels = resource(objects, 'Deployment', NAME)['template']['metadata']['labels']
        self.assertEqual(ingress['ingress'][0]['from'], [{'podSelector': {'matchLabels': labels}}])

    def test_reject_ambiguous_peers_and_mutable_image(self):
        objects = installed()
        objects[0]['spec']['template']['spec']['containers'][0]['image'] = 'example.invalid/latest'
        with self.assertRaises(ValueError):
            render(objects)
        objects = installed()
        objects[2]['spec']['ingress'][0]['from'].append({})
        with self.assertRaises(ValueError):
            render(objects)
