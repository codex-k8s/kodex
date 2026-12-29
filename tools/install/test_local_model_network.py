"""Проверка точного правила для локального инференса и повторного чтения после потери ответа."""

import json
from types import SimpleNamespace
import unittest
from unittest.mock import Mock

from deployment_profile import Rejected
import local_model_network as lan


class LocalNetworkTests(unittest.TestCase):
    def setUp(self):
        self.provider = {'provider_id': 'office', 'base_url': 'http://office.lan:8080/api/v1',
                         'address_cidrs': ['192.168.10.50/32']}
        self.created = []
        self.fence = Mock()
        self.state = SimpleNamespace(call=self.call)

    def call(self, args, value=None):
        if args[0] == 'get':
            if 'servicecidrs' in args[1]:
                return b'10.43.0.0/16'
            if 'podCIDRs' in args[-1]:
                return b'10.42.0.0/24 10.42.1.0/24'
            return b'192.168.10.49 worker-a'
        if 'create' in args:
            self.created.append(value)
            raise Rejected('UNKNOWN_RESULT')
        return json.dumps(self.created[0]).encode() if self.created else b''

    def test_local_host_matches_review_url_limits(self):
        label = 'a' * 63
        host = (label + '.') * 3 + 'b' * 61
        base = 'http://office.lan:8080/'
        longest = base + 'v' * (512 - len(base))
        self.assertEqual(lan.local_host(f'http://{host}:65535'), host)
        self.assertEqual(lan.local_host(longest), 'office.lan')
        self.assertEqual(lan.local_host('http://1.lan:1/Aa0.-~_/_/~/-'), '1.lan')
        for address in (f'http://{host}a:80', f'http://{label}a.lan:80', longest + 'v',
                        'http://office:80', 'http://office.3lan:80', 'http://office.1:80',
                        base + 'api+one/v1', base + 'api:one/v1', base + '.internal', base + 'v1/'):
            with self.subTest(address=address), self.assertRaises(ValueError):
                lan.local_host(address)

    def test_cluster_destinations(self):
        for addr in ('10.42.1.12', '10.43.0.1', '192.168.10.49', '127.0.0.1', '169.254.169.254', '8.8.8.8'):
            with self.subTest(addr=addr), self.assertRaises(Rejected):
                lan.check_cluster(self.state, [addr + '/32'])
        self.assertEqual(self.created, [])

    def test_reconcile_policy_without_second_write(self):
        args = (self.state, self.provider, 'kodex-system', self.fence)
        with self.assertRaisesRegex(Rejected, 'UNKNOWN_RESULT'):
            lan.ensure_policy(*args)
        lan.ensure_policy(*args)
        self.fence.before_write.assert_called_once()
        self.assertEqual(len(self.created), 1)
        rule = self.created[0]['spec']['egress'][0]
        self.assertEqual(rule, {'ports': [{'protocol': 'TCP', 'port': 8080}],
                                'to': [{'ipBlock': {'cidr': '192.168.10.50/32'}}]})
        rule['ports'][0]['port'] = 8081
        with self.assertRaisesRegex(Rejected, 'NETWORK_DRIFT'):
            lan.ensure_policy(*args)
        self.assertEqual(len(self.created), 1)
