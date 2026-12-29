"""Проверяет TLS-квитанцию через штатный валидатор и синтетические сокеты, без внешнего доступа."""

from contextlib import ExitStack
import copy
import ipaddress
import os
from pathlib import Path
import socket
import ssl
import stat
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import call, patch

from deployment_profile import Rejected
import model_provider_tls_proof as proof
from test_model_provider import fixture, registration_fixture


SOURCE = 'b' * 40
REQUEST = 'preg_' + 'e' * 24
CLUSTER = {'clusterUID': '00000000-0000-0000-0000-000000000001',
           'namespaceUID': '00000000-0000-0000-0000-000000000002'}
PINS = ['8.8.8.8/32', '2606:4700:4700::1111/128']


class ModelProviderTLSProofTests(unittest.TestCase):
    def setUp(self):
        private = tempfile.TemporaryDirectory()
        self.addCleanup(private.cleanup)
        directory = Path(private.name)
        self.registration = directory / 'registration.json'
        self.output = directory / 'proof.json'
        self.state = SimpleNamespace(context='synthetic')
        self.catalog = fixture()
        self.catalog_raw = proof.rollout.compact(self.catalog).decode()
        deployments = {'egress-gateway': {'metadata': {'uid': 'fixture-gateway', 'resourceVersion': '1'}}}
        resource = {'metadata': {'uid': 'fixture-catalog', 'resourceVersion': '2'}}
        base = {'metadata': {'uid': 'fixture-base', 'resourceVersion': '3'}}
        self.baseline = deployments, resource, self.catalog_raw, self.catalog, base
        self.document = registration_fixture()
        self.request = {'ref': REQUEST, 'version': 1, 'state': 'SUBMITTED'}
        self.write_registration()

        mocks = ExitStack()
        self.addCleanup(mocks.close)
        self.target = mocks.enter_context(patch.object(proof.rollout, 'target', return_value=CLUSTER))
        self.snapshot = mocks.enter_context(patch.object(proof.rollout, 'snapshot', return_value=self.baseline))
        self.source = mocks.enter_context(patch.object(proof.rollout, 'source_identity'))
        mocks.enter_context(patch.object(proof.rollout, 'postgres_binding', return_value={'fixtureOwner': True}))
        self.read_request = mocks.enter_context(patch.object(proof.rollout, 'read_request', return_value=(self.request, None)))
        self.context = mocks.enter_context(patch.object(proof, 'tls_context')).return_value
        self.socket = mocks.enter_context(patch.object(proof.socket, 'socket'))
        self.lookup = mocks.enter_context(patch.object(proof.socket, 'getaddrinfo', side_effect=AssertionError('unexpected DNS')))
        self.raw_socket = self.socket.return_value.__enter__.return_value
        self.secured = self.context.wrap_socket.return_value.__enter__.return_value
        self.secured.getpeercert.return_value = b'synthetic certificate DER'

    def write_registration(self):
        canonical, expected = proof.rollout.registration(self.document)
        raw = proof.rollout.compact(canonical)
        self.registration.write_bytes(raw)
        self.registration.chmod(0o600)
        self.request['registrationSha256'] = expected

    def create(self, pins=None):
        return proof.create_proof(self.state, SOURCE, REQUEST, self.registration,
                                  PINS if pins is None else pins, self.output)

    def automatic(self):
        return proof.create_proof(self.state, SOURCE, REQUEST, self.registration, None, self.output)

    def test_http_private_proof_is_not_a_certificate(self):
        self.document.update(base_url='http://192.168.10.50:8080/api/v1', models=[], route_kind='DIRECT')
        self.document.pop('route_version')
        self.write_registration()
        self.state.call = lambda args: (b'10.43.0.0/16' if 'servicecidrs' in args[1] else
                                        b'10.42.0.0/24' if 'podCIDRs' in args[-1] else b'192.168.10.49')
        self.assertEqual(self.automatic()['state'], 'LOCAL_PINS_VERIFIED')
        data = proof.rollout.exact_json(self.output.read_bytes())
        self.assertEqual(data['verifiedPins'], [{'cidr': '192.168.10.50/32'}])
        args = (self.output, CLUSTER, SOURCE, data['catalogSha256'], data['registrationSha256'])
        with self.assertRaises(Rejected):
            proof.rollout.operator_proof(*args)
        self.assertEqual(proof.rollout.operator_proof(*args, local=True)[0], ['192.168.10.50/32'])
        self.socket.assert_not_called()
        self.lookup.assert_not_called()

    def test_http_special_or_mixed_address_is_never_probed(self):
        for host in ('8.8.8.8', '127.0.0.1', '169.254.169.254', 'kubernetes.default.svc',
                     'metadata.google.internal', 'localhost', '192.168.10.50:80@foo.local'):
            with self.subTest(host=host), self.assertRaises(Rejected):
                proof.resolve_registration_pins('http://' + host + ':8080/v1')
        with patch.object(proof, 'resolve_exact', return_value=set(map(ipaddress.ip_address,
                         ('8.8.8.8', '192.168.10.50')))), self.assertRaises(Rejected):
            proof.resolve_registration_pins('http://llama.office.internal:8080/v1')
        self.socket.assert_not_called()

    def test_dns_full_set_and_image_registration(self):
        self.document['models'][0]['image_input'] = True
        self.write_registration()
        addresses = {ipaddress.ip_interface(pin).ip for pin in PINS}
        with patch.object(proof, 'resolve_exact', return_value=addresses) as resolve:
            self.assertEqual(self.automatic()['state'], 'TLS_VERIFIED')
        self.assertEqual(resolve.call_args_list, [call('models.example.com.')] * 2)
        receipt = proof.rollout.exact_json(self.output.read_bytes())
        self.assertEqual([entry['cidr'] for entry in receipt['verifiedPins']], PINS)
        self.assertEqual(receipt['registrationSha256'], proof.rollout.digest(self.registration.read_bytes()))

    def test_dns_mixed_networks_and_changed_answer(self):
        external = ipaddress.ip_address('8.8.8.8')
        for denied in ('10.0.0.1', '::1', '169.254.169.254', 'ff02::1', '::ffff:127.0.0.1'):
            with patch.object(proof, 'resolve_exact', return_value={external, ipaddress.ip_address(denied)}):
                with self.assertRaisesRegex(Rejected, 'PROVIDER_DNS_NON_PUBLIC'):
                    self.automatic()
        with patch.object(proof, 'resolve_exact', side_effect=Rejected('OIDC_DNS_FAILED')):
            with self.assertRaisesRegex(Rejected, 'PROVIDER_DNS_FAILED'):
                self.automatic()
        self.socket.assert_not_called()
        with patch.object(proof, 'resolve_exact', side_effect=[{external}, {ipaddress.ip_address('1.1.1.1')}]):
            with self.assertRaisesRegex(Rejected, 'PROVIDER_DNS_CHANGED'):
                self.automatic()
        self.assertFalse(self.output.exists())

    def test_invalid_or_cancelled_request_never_resolves(self):
        with patch.object(proof, 'resolve_exact') as resolve:
            for endpoint in ('https://host.svc.cluster.local/v1', 'http://example.org/v1', 'https://a@b.example/v1'):
                with self.assertRaises(Rejected):
                    proof.resolve_registration_pins(endpoint)
            self.request['state'] = 'CANCELLED'
            with self.assertRaisesRegex(Rejected, 'PROVIDER_TLS_PROOF_REQUEST_DRIFT'):
                self.automatic()
            resolve.assert_not_called()

    def test_exact_publication_proof_from_literal_ipv4_and_ipv6(self):
        status = self.create()
        self.assertEqual(self.socket.call_args_list, [call(socket.AF_INET, socket.SOCK_STREAM, socket.IPPROTO_TCP),
                                                     call(socket.AF_INET6, socket.SOCK_STREAM, socket.IPPROTO_TCP)])
        self.assertEqual(self.raw_socket.method_calls, [call.settimeout(5), call.connect(('8.8.8.8', 443)), call.settimeout(5),
                                                        call.settimeout(5), call.connect(('2606:4700:4700::1111', 443, 0, 0)),
                                                        call.settimeout(5)])
        self.assertEqual(self.context.wrap_socket.call_args_list, [call(self.raw_socket, server_hostname='models.example.com')] * 2)
        self.assertEqual(self.secured.method_calls, [call.getpeercert(binary_form=True)] * 2)
        self.lookup.assert_not_called()
        self.assertEqual(self.source.call_args_list, [call(SOURCE)] * 3)
        self.assertEqual(self.snapshot.call_count, 3)
        self.assertEqual(self.read_request.call_args_list, [call(self.state, {'fixtureOwner': True}, REQUEST)] * 3)
        self.assertEqual(stat.S_IMODE(self.output.stat().st_mode), 0o600)
        raw = self.output.read_bytes()
        self.assertEqual(status, {'state': 'TLS_VERIFIED', 'proofSha256': proof.rollout.digest(raw), 'pinCount': 2})
        data = proof.rollout.exact_json(raw)
        self.assertEqual(data, {'schema': proof.rollout.PROOF_SCHEMA, **CLUSTER, 'sourceSha': SOURCE,
                                'catalogSha256': proof.rollout.digest(self.catalog_raw.encode()),
                                'registrationSha256': self.request['registrationSha256'],
                                'verifiedPins': [{'cidr': pin, 'peerCertificateSha256': proof.rollout.digest(b'synthetic certificate DER')}
                                                 for pin in PINS]})
        self.assertEqual(proof.rollout.operator_proof(self.output, CLUSTER, SOURCE, data['catalogSha256'],
                                                     data['registrationSha256']), (PINS, status['proofSha256']))

    def test_production_public_pin_guard_runs_before_any_socket(self):
        for pin in ('10.0.0.1/32', '100.64.1.1/32', '192.0.2.4/32', '::ffff:808:808/128',
                    '64:ff9b::808:808/128', '2001:db8::1/128', '8.8.8.0/24', '8.8.8.8', '8.8.8.8.example.com'):
            with self.subTest(pin=pin), self.assertRaisesRegex(Rejected, 'PROVIDER_TLS_PROOF_CANDIDATE_REJECTED'):
                self.create([PINS[0], pin])
        with self.assertRaisesRegex(Rejected, 'PROVIDER_TLS_PROOF_PINS_INVALID'):
            self.create([PINS[0], PINS[0]])
        self.socket.assert_not_called()
        self.assertFalse(self.output.exists())

    def test_owner_registration_and_route_drift_are_blocked_before_socket(self):
        self.read_request.return_value = self.request | {'version': 2, 'state': 'CANCELLED'}, None
        with self.assertRaisesRegex(Rejected, 'PROVIDER_TLS_PROOF_REQUEST_DRIFT'):
            self.create()
        self.read_request.return_value = self.request, None
        self.document['base_url'] = 'https://models.example.com/v1#redirect'
        self.write_registration()
        with self.assertRaisesRegex(Rejected, 'PROVIDER_TLS_PROOF_CANDIDATE_REJECTED'):
            self.create()
        self.socket.assert_not_called()
        self.assertFalse(self.output.exists())

    def test_catalog_or_owner_change_during_probe_does_not_publish_proof(self):
        altered = copy.deepcopy(self.baseline)
        altered[1]['metadata']['resourceVersion'] = '7'
        self.snapshot.side_effect = [self.baseline, self.baseline, altered]
        with self.assertRaisesRegex(Rejected, 'PROVIDER_TLS_PROOF_TARGET_DRIFT'):
            self.create([PINS[0]])
        self.socket.assert_called_once()
        self.assertFalse(self.output.exists())

        self.socket.reset_mock()
        self.snapshot.side_effect = None
        self.read_request.side_effect = [(self.request, None), (self.request, None), (self.request | {'version': 2}, None)]
        with self.assertRaisesRegex(Rejected, 'PROVIDER_TLS_PROOF_REQUEST_DRIFT'):
            self.create([PINS[0]])
        self.socket.assert_called_once()
        self.assertFalse(self.output.exists())

    def test_untrusted_certificate_closes_socket_and_leaves_no_proof(self):
        self.context.wrap_socket.side_effect = ssl.SSLCertVerificationError('synthetic private certificate detail')
        with self.assertRaisesRegex(Rejected, '^PROVIDER_TLS_PROOF_HANDSHAKE_FAILED$'):
            self.create([PINS[0]])
        self.socket.return_value.__exit__.assert_called_once()
        self.secured.getpeercert.assert_not_called()
        self.assertFalse(self.output.exists())

    def test_existing_output_or_linked_input_is_rejected_before_probe(self):
        self.output.write_bytes(b'previous locked proof')
        with self.assertRaisesRegex(Rejected, 'PROVIDER_TLS_PROOF_OUTPUT_EXISTS'):
            self.create()
        self.assertEqual(self.output.read_bytes(), b'previous locked proof')
        self.output.unlink()
        os.link(self.registration, self.registration.with_name('linked.json'))
        with self.assertRaisesRegex(proof.FileRejected, 'PRIVATE_INPUT_REQUIRED'):
            self.create()
        self.socket.assert_not_called()


class TLSContextTests(unittest.TestCase):
    def test_system_trust_verifies_dns_san_and_ignores_key_log_env(self):
        with patch.dict(os.environ, {'SSLKEYLOGFILE': '/synthetic/private/keylog'}, clear=True):
            context = proof.tls_context()
        self.assertTrue(context.check_hostname)
        self.assertEqual(context.verify_mode, ssl.CERT_REQUIRED)
        self.assertFalse(context.hostname_checks_common_name)
        self.assertIsNone(context.keylog_filename)
        with patch.dict(os.environ, {'SSL_CERT_FILE': '/synthetic/forged-ca'}, clear=True):
            with self.assertRaisesRegex(Rejected, 'PROVIDER_TLS_PROOF_CA_OVERRIDE_REJECTED'):
                proof.tls_context()


if __name__ == '__main__':
    unittest.main()
