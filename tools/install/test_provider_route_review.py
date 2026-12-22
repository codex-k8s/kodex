"""Проверка границы между заявкой и свидетельством установщика."""

from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from deployment_profile import Rejected
import provider_route_review as review


class RouteReviewTests(unittest.TestCase):
    def setUp(self):
        self.state = review.rollout.State('cluster')
        self.item = dict(ref='preg_' + 'r'*24, version=1, registrationSha256='b'*64, lease='2026-01-01T00:05:00Z')
        self.binding = {'backend': {'system': '234', 'database': 123}}
        self.plan = dict(postgres=self.binding, registrationSha256='b'*64, requestRef=self.item['ref'],
                         requestVersion=1, catalog={'data': {'provider.json': '{}'}},
                         clusterUID='d3612d96-70f9-41b8-a85a-c41cc10ed7e5',
                         namespaceUID='d3612d96-70f9-41b8-a85a-c41cc10ed7e6')

    def test_expired_worker_cannot_finish_another_attempt(self):
        with patch.object(review.requests, 'execute', return_value={'step':'SUPERSEDED'}) as execute:
            result = review.finish(self.state, self.binding, self.item, plan=self.plan,
                                   sha=review.rollout.digest(review.rollout.compact(self.plan)), addresses=['1.1.1.1/32'])
            self.assertEqual(result, {'step':'SUPERSEDED'})
            sql = execute.call_args.args[2]
            self.assertIn('v.expires_at>clock_timestamp()', sql)
            self.assertIn(review.requests.sql_text(self.item['lease']), sql)
            self.assertIn("r.state='SUBMITTED'", sql)
            self.assertNotIn('UPDATE control_plane.model_provider_route_registrations', sql)

    def test_different_plan_or_tenant_cannot_be_submitted(self):
        with patch.object(review.requests, 'execute') as execute:
            for change in ({'postgres':{}}, {'requestVersion': 2}, {'requestRef':'preg_'+'x'*24}, {'registrationSha256':'f'*64}):
                plan = self.plan | change
                with self.assertRaises(Rejected):
                    review.finish(self.state, self.binding, self.item, plan=plan,
                                  sha=review.rollout.digest(review.rollout.compact(plan)), addresses=['1.1.1.1/32'])
            execute.assert_not_called()

    def test_dns_tls_and_unknown_failures_hide_details(self):
        for error, expected in ((Rejected('PROVIDER_DNS_NON_PUBLIC'), 'ADDRESS_DENIED'),
                                (Rejected('PROVIDER_DNS_FAILED'), 'DNS_FAILED'),
                                (Rejected('PROVIDER_TLS_PROOF_HANDSHAKE_FAILED'), 'TLS_FAILED'),
                                (Rejected('PROVIDER_TLS_PROOF_CANDIDATE_REJECTED'), 'CATALOG_CONFLICT'),
                                (Rejected('PROVIDER_PUBLICATION_TARGET_DRIFT'), 'TARGET_CHANGED'),
                                (OSError('private details'), 'COMPONENT_UNAVAILABLE')):
            self.assertEqual(review.failure(error), expected)

    def test_lost_write_response_is_not_a_negative_verdict(self):
        with tempfile.TemporaryDirectory() as work, patch.object(review.rollout, 'source_identity'), \
                patch.object(review.rollout,'postgres_binding',return_value=self.binding), \
                patch.object(review,'claim',side_effect=[self.item,{}]), \
                patch.object(review,'prepare',return_value={'plan':self.plan}) as prepare, \
                patch.object(review,'finish',side_effect=OSError) as finish:
            with self.assertRaises(OSError):
                review.check_next(self.state, 'a'*40, Path(work))
            self.assertEqual(review.check_next(self.state,'a'*40,Path(work)), {'step':'IDLE'})
            finish.assert_called_once()
            prepare.assert_called_once()
