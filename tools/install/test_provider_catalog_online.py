"""Доступность старого каталога при выпуске нового и восстановление после потери подтверждения."""

from contextlib import ExitStack, nullcontext
from copy import deepcopy
from io import BytesIO
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

from deployment_profile import Rejected
import provider_catalog_online as online
import provider_catalog_rollout as rollout
import provider_catalog_service as service
from test_provider_catalog_rollout import CLUSTER, FakeFence, FakeInstallation, FakeRequestOwner, setup_publication


class OnlinePublicationTests(unittest.TestCase):
    def setUp(self):
        stack = ExitStack()
        self.addCleanup(stack.close)
        directory = Path(stack.enter_context(tempfile.TemporaryDirectory()))
        self.path = directory / 'progress.json'
        self.plan, deployments, initial, base = setup_publication(directory)
        self.state = FakeInstallation(deployments, initial, base)
        self.owner = FakeRequestOwner(self.plan, 'APPLYING')
        self.fence = FakeFence()
        self.steps = []
        self.sha = 'd' * 64
        stack.enter_context(patch.object(rollout, 'target', return_value=CLUSTER))
        self.unavailable = set()
        stack.enter_context(patch.object(rollout, 'technical_pod_readback', side_effect=self.technical))
        self.definition = stack.enter_context(patch.object(rollout, 'owner_definition_ready', return_value=True))
        stack.enter_context(patch.object(rollout, 'request_for_plan', side_effect=self.owner.read))
        stack.enter_context(patch.object(rollout, 'transition', side_effect=self.owner.transition))
        self.network = stack.enter_context(patch.object(online, 'verify_network'))
        stack.enter_context(
            patch.object(online, 'progress', side_effect=lambda *args: self.steps.append(args[4:]))
        )
        self.state.before_effect = self.before_write
        for key, deployment in self.state.deployments.items():
            spec = deployment['spec']
            spec['strategy'] = {'type': 'RollingUpdate', 'rollingUpdate': {'maxUnavailable': 0, 'maxSurge': 1}}
            spec['minReadySeconds'] = 10
        candidate = rollout.exact_json(self.plan['catalog']['data']['provider.json'])
        self.plan['catalog'], self.plan['deployments'] = rollout.desired_rollout(
            self.state.deployments, base, candidate, directory
        )

    def technical(self, state, pod, path, verify):
        """Отвечает от имени точного Pod независимо от статуса Ready в модели Kubernetes."""
        name = pod.removesuffix('-synthetic')
        self.assertIn(name, rollout.COMPONENTS)
        if name == 'egress-gateway':
            self.assertEqual(path, '/policy')
            mount = rollout.catalog_mount(state.deployments[name], name)[0]
            raw = state.configmaps[mount]['data']['provider.json']
            response = BytesIO(rollout.compact({
                'modelProviderCatalogDigest': rollout.digest(raw.encode()), 'digest': self.plan['basePolicy']['digest'],
                'policyState': 'ACTIVE', 'processState': 'READY', 'resolverState': 'CONFIGURED',
            }))
            response.status = 200
        else:
            self.assertEqual(path, '/readyz')
            response = BytesIO()
            response.status = 204
        if name in self.unavailable or not state.technical(state, pod, path, verify):
            response.status = 503
        return verify(response)

    def before_write(self):
        self.assertEqual(self.owner.item['state'], 'APPLYING')
        self.assertTrue(all(d['spec']['replicas'] == 1 for d in self.state.deployments.values()))

    def apply(self):
        result = online.update(self.state, self.plan, self.sha, self.path, self.owner.read(), self.fence)
        previous = rollout.exact_json(self.state.configmaps[self.plan['priorCatalog']['name']]['data']['provider.json'])
        for name, deployment in self.state.deployments.items():
            current = rollout.catalog_mount(deployment, name)[0]
            config = rollout.exact_json(self.state.configmaps[current]['data']['provider.json'])
            self.assertEqual(config['providers'][:len(previous['providers'])], previous['providers'])
            self.assertEqual(deployment['spec']['replicas'], 1)
        return result['step']

    def local_route(self):
        candidate = rollout.exact_json(self.plan['catalog']['data']['provider.json'])
        provider = candidate['providers'][-1]
        provider.pop('route_version')
        provider.update(base_url='http://192.168.10.50:8080/api/v1', address_cidrs=['192.168.10.50/32'],
                        route_kind='DIRECT', probe_mode='MAX_TOKENS', models=[])
        self.plan['registrationSha256'] = self.owner.item['registrationSha256'] = rollout.registration(provider)[1]
        base = self.state.configmaps[self.plan['basePolicy']['name']]
        self.plan['catalog'], self.plan['deployments'] = rollout.desired_rollout(
            self.state.deployments, base, candidate, self.path.parent
        )

    def test_local_network_blocks_publication_and_recovers_without_duplicate_writes(self):
        self.local_route()
        commands = self.state.call
        policies = []

        def call(args, value=None):
            if args[:2] == ['get', 'servicecidrs.networking.k8s.io']:
                return b'10.43.0.0/16'
            if args[:2] == ['get', 'nodes']:
                return b'10.42.0.0/24' if 'podCIDRs' in args[-1] else b'192.168.10.49 worker-a'
            if args[:3] == ['-n', rollout.NAMESPACE, 'get'] and args[3].startswith('networkpolicy.networking.k8s.io/'):
                return rollout.compact(policies[0]) if policies else b''
            if isinstance(value, dict) and value.get('kind') == 'NetworkPolicy':
                policies.append(value)
                raise Rejected('UNKNOWN_RESULT')
            return commands(args, value)

        self.state.call = call
        self.network.side_effect = Rejected('PROVIDER_DNS_FAILED')
        with self.assertRaisesRegex(Rejected, 'DNS_FAILED'):
            self.apply()
        self.assertEqual(self.steps[-1], ('RECOVERY_REQUIRED', 'DNS_FAILED'))
        self.assertFalse(policies)
        self.network.side_effect = None
        with self.assertRaisesRegex(Rejected, 'UNKNOWN_RESULT'):
            self.apply()
        self.assertEqual(self.steps[-1], ('RECOVERY_REQUIRED', 'COMPONENT_UNAVAILABLE'))
        self.assertFalse(self.path.exists())
        self.assertFalse(self.state.actions)

        for step in online.STEPS.values():
            self.assertEqual(self.apply(), step)
            self.assertEqual(self.apply(), 'OBSERVED')
        before = self.path.read_bytes()
        port = policies[0]['spec']['egress'][0]['ports'][0]
        port['port'] = 8081
        with self.assertRaisesRegex(Rejected, 'LOCAL_NETWORK_DRIFT'):
            self.apply()
        self.assertEqual(self.steps[-1], ('RECOVERY_REQUIRED', 'TARGET_CHANGED'))
        self.assertEqual(self.path.read_bytes(), before)
        self.assertFalse(self.owner.actions)
        port['port'] = 8080
        self.assertEqual(self.apply(), 'PUBLISHED')
        self.assertEqual(self.owner.actions, ['publish'])
        self.assertEqual(self.state.actions, list(online.STEPS))
        self.assertEqual(len(policies), 1)

    def test_local_request_change_prevents_policy_write(self):
        self.local_route()
        with (
            patch.object(rollout, 'request_for_plan', return_value={}),
            patch.object(online.lan, 'ensure_policy') as policy,
        ):
            with self.assertRaisesRegex(Rejected, 'PREIMAGE_DRIFT'):
                self.apply()
        self.assertEqual(self.steps[-1], ('RECOVERY_REQUIRED', 'TARGET_CHANGED'))
        policy.assert_not_called()
        self.assertFalse(self.state.actions)

    def test_partial_broker_outage_blocks_cutover_then_recovers(self):
        for expected in ('CATALOG', 'OBSERVED', 'EGRESS', 'OBSERVED', 'BROKER'):
            self.assertEqual(self.apply(), expected)
        self.state.broker_ready = False
        for _ in range(2):
            self.assertEqual(self.apply(), 'AWAITING_READBACK')
        self.assertEqual(self.state.actions, ['catalog', 'egress-gateway', 'secret-broker'])
        self.assertEqual(self.owner.item['state'], 'APPLYING')
        self.state.broker_ready = True
        for expected in ('OBSERVED', 'CONTROL_PLANE', 'OBSERVED'):
            self.assertEqual(self.apply(), expected)
        self.definition.return_value = False
        self.assertEqual(self.apply(), 'AWAITING_READBACK')
        self.assertTrue(self.definition.call_args.kwargs['staged'])
        self.definition.return_value = True
        self.assertEqual(self.apply(), 'PUBLISHED')
        self.assertEqual(self.owner.actions, ['publish'])
        self.assertEqual(self.state.actions, list(online.STEPS))
        self.assertTrue(all(d['spec']['replicas'] == 1 for d in self.state.deployments.values()))

    def test_unknown_write_is_observed_before_next_command(self):
        self.state.unknown = True
        self.assertEqual(self.apply(), 'RECOVERY_REQUIRED')
        self.assertEqual(self.apply(), 'OBSERVED')
        self.assertEqual(self.state.actions, ['catalog'])
        self.assertEqual(self.owner.actions, ['reconcile', 'resume'])
        self.state.unknown = True
        self.assertEqual(self.apply(), 'RECOVERY_REQUIRED')
        self.assertEqual(self.apply(), 'OBSERVED')
        self.assertEqual(self.state.actions, ['catalog', 'egress-gateway'])

    def test_lost_reply_without_effect_needs_same_preimage(self):
        self.apply()
        self.apply()
        self.state.unknown = True
        self.state.applied_before_unknown = False
        self.assertEqual(self.apply(), 'RECOVERY_REQUIRED')
        self.state.deployments['egress-gateway']['metadata']['resourceVersion'] = '7777'
        with self.assertRaisesRegex(Rejected, 'UNKNOWN_PREIMAGE_CHANGED'):
            self.apply()
        self.assertEqual(self.steps[-1], ('RECOVERY_REQUIRED', 'TARGET_CHANGED'))
        self.assertEqual(self.state.actions, ['catalog', 'egress-gateway'])
        self.assertEqual(self.owner.actions, ['reconcile'])

    def test_lost_reply_without_effect_retries_only_the_pinned_update(self):
        for expected in ('CATALOG', 'OBSERVED'):
            self.assertEqual(self.apply(), expected)
        self.state.unknown = True
        self.state.applied_before_unknown = False
        self.assertEqual(self.apply(), 'RECOVERY_REQUIRED')
        self.assertEqual(self.owner.item['state'], 'RECONCILIATION_REQUIRED')
        intent = online.journal(self.path, self.sha)['intent']
        self.state.unknown = False
        self.assertEqual(self.apply(), 'EGRESS')
        self.assertEqual(online.journal(self.path, self.sha)['intent'], intent)
        for expected in ('OBSERVED', 'BROKER', 'OBSERVED', 'CONTROL_PLANE', 'OBSERVED', 'PUBLISHED'):
            self.assertEqual(self.apply(), expected)
        self.assertEqual(self.state.actions, ['catalog', 'egress-gateway', 'egress-gateway', 'secret-broker', 'control-plane'])
        self.assertEqual(self.owner.actions, ['reconcile', 'resume', 'publish'])

    def test_publication_rejects_stop_and_unsafe_rolling(self):
        with self.assertRaisesRegex(Rejected, 'ONLINE_STEP'):
            rollout.phase_operation(self.state, self.plan, 'stop-control-plane', online=True)
        for key in rollout.COMPONENTS:
            spec = self.state.deployments[key]['spec']
            spec['strategy']['rollingUpdate']['maxUnavailable'] = 1
            with self.assertRaisesRegex(Rejected, 'ROLLING_STRATEGY_REQUIRED'):
                online.require_rolling(self.state.deployments[key])

    def test_expired_decision_cannot_start(self):
        with patch.object(rollout, 'transition', return_value={'state': 'SUBMITTED'}) as transition:
            online.begin(self.state, self.plan, self.sha, {'state': 'APPROVED'}, True)
            self.assertEqual(transition.call_args.args[-1], 'invalidate')
        self.assertFalse(self.state.actions)
        self.network.assert_not_called()

    def test_outage_before_broker_update_holds_old_catalog(self):
        for expected in ('CATALOG', 'OBSERVED', 'EGRESS', 'OBSERVED'):
            self.assertEqual(self.apply(), expected)
        self.state.broker_ready = False
        for _ in range(2):
            self.assertEqual(self.apply(), 'AWAITING_READBACK')
        self.assertEqual(self.state.actions, ['catalog', 'egress-gateway'])
        self.assertEqual(self.steps[-1], ('BROKER', 'COMPONENT_UNAVAILABLE'))
        for name in ('secret-broker', 'control-plane'):
            self.assertEqual(rollout.catalog_mount(self.state.deployments[name], name)[0], self.plan['priorCatalog']['name'])
        self.state.broker_ready = True
        for expected in ('BROKER', 'OBSERVED', 'CONTROL_PLANE', 'OBSERVED', 'PUBLISHED'):
            self.assertEqual(self.apply(), expected)
        self.assertEqual(self.owner.actions, ['publish'])
        self.assertEqual(self.state.actions, list(online.STEPS))

    def test_outage_after_dry_run_blocks_first_effect(self):
        call = self.state.call

        def dry_run(args, value=None):
            result = call(args, value)
            if '--dry-run=server' in args:
                self.state.broker_ready = False
            return result

        with patch.object(self.state, 'call', side_effect=dry_run):
            self.assertEqual(self.apply(), 'AWAITING_READBACK')
        self.assertFalse(self.state.actions)
        self.assertFalse(self.path.exists())
        self.state.broker_ready = True
        self.assertEqual(self.apply(), 'CATALOG')

    def test_control_plane_ack_loss_waits_for_current_cohort_and_fresh_tls(self):
        for expected in ('CATALOG', 'OBSERVED', 'EGRESS', 'OBSERVED', 'BROKER', 'OBSERVED'):
            self.assertEqual(self.apply(), expected)
        self.state.unknown = True
        self.assertEqual(self.apply(), 'RECOVERY_REQUIRED')
        self.state.broker_ready = False
        self.assertEqual(self.apply(), 'AWAITING_READBACK')
        self.assertEqual(self.owner.item['state'], 'RECONCILIATION_REQUIRED')
        self.state.broker_ready = True
        self.assertEqual(self.apply(), 'OBSERVED')
        self.network.side_effect = Rejected('PROVIDER_TLS_PROOF_HANDSHAKE_FAILED')
        self.assertEqual(self.apply(), 'AWAITING_READBACK')
        self.assertEqual(self.steps[-1], ('VERIFYING', 'TLS_FAILED'))
        self.assertNotIn(('VERIFYING',), self.steps)
        self.assertEqual(self.owner.item['state'], 'APPLYING')
        self.network.side_effect = None
        self.assertEqual(self.apply(), 'PUBLISHED')
        self.assertEqual(self.state.actions, list(online.STEPS))
        self.assertEqual(self.owner.actions, ['reconcile', 'resume', 'publish'])

    def test_denied_server_preflight_preserves_plan_and_reports_only_code(self):
        for expected in ('CATALOG', 'OBSERVED'):
            self.assertEqual(self.apply(), expected)
        call = self.state.call

        def denied(args, value=None):
            if '--dry-run=server' in args:
                raise Rejected('PRIVATE_DETAIL')
            return call(args, value)

        with patch.object(self.state, 'call', side_effect=denied), self.assertRaises(Rejected):
            self.apply()
        self.assertEqual(self.state.actions, ['catalog'])
        self.assertEqual(self.steps[-1], ('EGRESS', 'COMPONENT_UNAVAILABLE'))
        self.assertIsNone(online.journal(self.path, self.sha)['intent'])
        self.assertEqual(self.apply(), 'EGRESS')

    def test_last_verification_rejects_late_failure_before_publish(self):
        for expected in ('CATALOG', 'OBSERVED', 'EGRESS', 'OBSERVED', 'BROKER', 'OBSERVED', 'CONTROL_PLANE', 'OBSERVED'):
            self.assertEqual(self.apply(), expected)
        self.network.side_effect = lambda _: setattr(self.state, 'broker_ready', False)
        self.assertEqual(self.apply(), 'AWAITING_READBACK')
        self.assertEqual(self.steps[-1], ('VERIFYING', 'COMPONENT_UNAVAILABLE'))
        self.assertFalse(self.owner.actions)
        self.state.broker_ready = True
        self.network.side_effect = None
        self.assertEqual(self.apply(), 'PUBLISHED')
        self.assertEqual(self.state.actions, list(online.STEPS))
        self.assertEqual(self.owner.actions, ['publish'])

    def test_direct_unavailability_with_stale_green_pods_prevents_first_effect(self):
        for name in rollout.COMPONENTS:
            with self.subTest(component=name):
                self.unavailable.add(name)
                self.assertFalse(online.ready_for_write(self.state, self.plan, []))
                self.assertEqual(self.apply(), 'AWAITING_READBACK')
                self.unavailable.remove(name)
                self.assertEqual(self.steps[-1], ('CATALOG', 'COMPONENT_UNAVAILABLE'))
                self.assertFalse(self.state.actions)
                self.assertFalse(self.path.exists())
        self.assertEqual(self.apply(), 'CATALOG')

    def test_unavailable_first_consumer_cannot_confirm_lost_write(self):
        for expected in ('CATALOG', 'OBSERVED'):
            self.assertEqual(self.apply(), expected)
        self.state.unknown = True
        self.assertEqual(self.apply(), 'RECOVERY_REQUIRED')
        pending = self.path.read_bytes()
        with patch.object(rollout, 'technical_pod_readback', return_value=False):
            for _ in range(2):
                self.assertEqual(self.apply(), 'AWAITING_READBACK')
                self.assertEqual(self.path.read_bytes(), pending)
                self.assertEqual(self.owner.item['state'], 'RECONCILIATION_REQUIRED')
                self.assertEqual(self.steps[-1], ('RECOVERY_REQUIRED', 'COMPONENT_UNAVAILABLE'))
        self.assertEqual(self.state.actions, ['catalog', 'egress-gateway'])
        for expected in ('OBSERVED', 'BROKER', 'OBSERVED', 'CONTROL_PLANE', 'OBSERVED', 'PUBLISHED'):
            self.assertEqual(self.apply(), expected)
        self.assertEqual(self.state.actions, list(online.STEPS))
        self.assertEqual(self.owner.actions, ['reconcile', 'resume', 'publish'])

    def test_lost_reply_without_effect_cannot_resume_during_outage(self):
        self.state.unknown = True
        self.state.applied_before_unknown = False
        self.assertEqual(self.apply(), 'RECOVERY_REQUIRED')
        pending = self.path.read_bytes()
        self.state.broker_ready = False
        self.state.unknown = False
        self.assertEqual(self.apply(), 'AWAITING_READBACK')
        self.assertEqual(self.owner.item['state'], 'RECONCILIATION_REQUIRED')
        self.assertEqual(self.owner.actions, ['reconcile'])
        self.assertEqual(self.steps[-1], ('RECOVERY_REQUIRED', 'COMPONENT_UNAVAILABLE'))
        self.assertEqual(self.state.actions, ['catalog'])
        self.assertEqual(self.path.read_bytes(), pending)
        self.state.broker_ready = True
        self.assertEqual(self.apply(), 'CATALOG')
        self.assertEqual(self.owner.actions, ['reconcile', 'resume'])

    def test_missing_intent_cannot_confirm_unknown_catalog(self):
        self.state.unknown = True
        self.assertEqual(self.apply(), 'RECOVERY_REQUIRED')
        self.path.unlink()
        with self.assertRaisesRegex(Rejected, 'JOURNAL_DRIFT'):
            self.apply()
        self.assertEqual(self.steps[-1], ('RECOVERY_REQUIRED', 'TARGET_CHANGED'))
        self.assertEqual(self.state.actions, ['catalog'])
        self.assertEqual(self.owner.actions, ['reconcile'])
        self.assertFalse(self.path.exists())

    def test_control_plane_readiness_lost_during_tls_holds_activation(self):
        for expected in ('CATALOG', 'OBSERVED', 'EGRESS', 'OBSERVED', 'BROKER', 'OBSERVED', 'CONTROL_PLANE', 'OBSERVED'):
            self.assertEqual(self.apply(), expected)
        self.network.side_effect = lambda _: self.unavailable.add('control-plane')
        self.assertEqual(self.apply(), 'AWAITING_READBACK')
        self.network.assert_called_once()
        self.assertNotIn(('VERIFYING',), self.steps)
        self.network.side_effect = None
        self.unavailable.clear()
        self.assertEqual(self.steps[-1], ('VERIFYING', 'COMPONENT_UNAVAILABLE'))
        self.assertFalse(self.owner.actions)
        self.assertEqual(self.owner.item['state'], 'APPLYING')
        self.assertEqual(self.apply(), 'PUBLISHED')
        self.assertEqual(self.owner.actions, ['publish'])
        self.assertEqual(self.state.actions, list(online.STEPS))

    def test_rollout_object_replaced_during_final_tls_cannot_activate(self):
        for expected in ('CATALOG', 'OBSERVED', 'EGRESS', 'OBSERVED', 'BROKER', 'OBSERVED', 'CONTROL_PLANE', 'OBSERVED'):
            self.assertEqual(self.apply(), expected)
        candidate = self.state.configmaps[self.plan['catalog']['metadata']['name']]

        def replace_same_bytes(_plan):
            candidate['metadata']['uid'] = '05c9d873-06bb-46bc-9c38-4e16b035cc97'

        self.network.side_effect = replace_same_bytes
        with self.assertRaisesRegex(Rejected, 'CATALOG_DRIFT'):
            self.apply()
        self.assertNotIn(('VERIFYING',), self.steps)
        self.assertEqual(self.steps[-1], ('RECOVERY_REQUIRED', 'TARGET_CHANGED'))
        self.assertFalse(self.owner.actions)
        self.assertEqual(self.state.actions, list(online.STEPS))

    def test_changed_cohort_during_health_checks_requires_fresh_readback(self):
        def replace_revision(state, pod, path, verify):
            if pod == 'control-plane-synthetic':
                state.deployments['secret-broker']['metadata']['resourceVersion'] += '1'
            return self.technical(state, pod, path, verify)

        with patch.object(rollout, 'technical_pod_readback', side_effect=replace_revision):
            self.assertEqual(self.apply(), 'AWAITING_READBACK')
        self.assertEqual(self.steps[-1], ('CATALOG', 'COMPONENT_UNAVAILABLE'))
        self.assertFalse(self.state.actions)
        self.assertFalse(self.path.exists())
        self.assertEqual(self.apply(), 'CATALOG')

    def test_unknown_first_consumer_requires_matching_ready_readback(self):
        for expected in ('CATALOG', 'OBSERVED'):
            self.assertEqual(self.apply(), expected)
        stale = rollout.observed_catalog(self.state, self.plan, self.sha, staged=True)
        self.state.unknown = True
        self.assertEqual(self.apply(), 'RECOVERY_REQUIRED')
        with patch.object(rollout, 'observed_catalog', return_value=stale):
            self.assertEqual(self.apply(), 'AWAITING_READBACK')
        self.assertEqual(self.owner.item['state'], 'RECONCILIATION_REQUIRED')
        self.assertEqual(self.owner.actions, ['reconcile'])
        self.assertEqual(self.apply(), 'OBSERVED')
        self.assertEqual(self.owner.actions, ['reconcile', 'resume'])
        self.assertEqual(self.state.actions, ['catalog', 'egress-gateway'])

    def test_incomplete_or_foreign_journal_refuses_recovery(self):
        self.state.unknown = True
        self.assertEqual(self.apply(), 'RECOVERY_REQUIRED')
        log = online.journal(self.path, self.sha)
        for payload in (
            b'{', rollout.compact({**log, 'plan': 'a' * 64}),
            rollout.compact({**log, 'intent': {'step': 'secret-broker', 'version': '2'}}),
            rollout.compact({**log, 'intent': {'step': 'catalog', 'version': '1'}}),
            rollout.compact({**log, 'started': True}),
        ):
            self.path.write_bytes(payload)
            with self.assertRaisesRegex(Rejected, 'JOURNAL_DRIFT'):
                self.apply()
            self.assertEqual(self.steps[-1], ('RECOVERY_REQUIRED', 'TARGET_CHANGED'))
        self.assertEqual(self.state.actions, ['catalog'])
        self.assertEqual(self.owner.actions, ['reconcile'])
        rollout.private_json(self.path, log)
        self.assertEqual(self.apply(), 'OBSERVED')
        self.assertEqual(self.owner.actions, ['reconcile', 'resume'])

    def test_outage_while_recording_verification_waits_for_recovery(self):
        for expected in ('CATALOG', 'OBSERVED', 'EGRESS', 'OBSERVED', 'BROKER', 'OBSERVED', 'CONTROL_PLANE', 'OBSERVED'):
            self.assertEqual(self.apply(), expected)

        def record(*args):
            self.steps.append(args[4:])
            if args[4:] == ('VERIFYING',):
                self.unavailable.add('secret-broker')

        with patch.object(online, 'progress', side_effect=record):
            self.assertEqual(self.apply(), 'AWAITING_READBACK')
        self.assertEqual(self.steps[-1], ('VERIFYING', 'COMPONENT_UNAVAILABLE'))
        self.assertFalse(self.owner.actions)
        self.unavailable.clear()
        self.assertEqual(self.apply(), 'PUBLISHED')
        self.assertEqual(self.owner.actions, ['publish'])
        self.assertEqual(self.state.actions, list(online.STEPS))

    def test_rollback_of_confirmed_consumer_is_target_drift(self):
        previous = rollout.exact_json(rollout.compact(self.state.deployments['egress-gateway']))
        for expected in ('CATALOG', 'OBSERVED', 'EGRESS', 'OBSERVED'):
            self.assertEqual(self.apply(), expected)
        previous['metadata']['resourceVersion'] = '888'
        self.state.deployments['egress-gateway'] = previous
        with self.assertRaisesRegex(Rejected, 'OBSERVED_DRIFT'):
            self.apply()
        self.assertEqual(self.steps[-1], ('RECOVERY_REQUIRED', 'TARGET_CHANGED'))
        self.assertEqual(self.state.actions, ['catalog', 'egress-gateway'])
        self.assertFalse(self.owner.actions)


class OnlineApprovalTests(unittest.TestCase):
    """Между проверкой и решением могут смениться версия обработчика и Pod той же базы."""

    @classmethod
    def setUpClass(cls):
        with tempfile.TemporaryDirectory() as work:
            cls.fixture = setup_publication(Path(work))

    def setUp(self):
        stack = ExitStack()
        self.addCleanup(stack.close)
        base = Path(stack.enter_context(tempfile.TemporaryDirectory()))
        self.plan, deployments, initial, policy = deepcopy(self.fixture)
        self.state = FakeInstallation(deployments, initial, policy)
        self.folder = base / ('provider-routes-' + service.wizard.checksum(self.state.context.encode())[:16])
        self.folder.mkdir(mode=0o700)
        self.plan['postgres'] = {
            'podUID': '00000000-0000-0000-0000-000000000101',
            'statefulSetUID': '00000000-0000-0000-0000-000000000102',
            'backend': {'system': '234', 'database': 16384},
        }
        self.plan['reviewAttemptSha256'] = 'e' * 64
        self.binding = self.plan['postgres'].copy()
        self.source = self.plan['sourceSha']
        self.raw = rollout.compact(self.plan)
        self.sha = rollout.digest(self.raw)
        self.file = self.folder / (self.sha + '.json')
        rollout.write_durable(self.file, self.raw)
        self.item = dict(ref=self.plan['requestRef'], state='APPROVED', version=self.plan['requestVersion'] + 1,
                         registrationSha256=self.plan['registrationSha256'], **online.requests.pins(self.plan, self.sha))
        self.head = dict(ref=self.item['ref'], sha=self.sha, expired=False)
        stack.enter_context(patch.object(rollout, 'source_identity'))
        stack.enter_context(patch.object(rollout, 'target', return_value=CLUSTER))
        stack.enter_context(patch.object(rollout, 'postgres_binding', return_value=self.binding))
        stack.enter_context(patch.object(online, 'next_publication', return_value=self.head))
        self.read = stack.enter_context(patch.object(online.requests, 'read_request', side_effect=self.read_owner))
        self.write = stack.enter_context(patch.object(online.requests, 'execute', side_effect=self.invalidate))
        self.check = stack.enter_context(patch.object(online.review, 'check_next', return_value={'step': 'CHECKING'}))
        self.begin = stack.enter_context(patch.object(online, 'begin', return_value={'state': 'APPLYING'}))
        self.update = stack.enter_context(patch.object(online, 'update'))
        fence = stack.enter_context(patch.object(online, 'PublicationFence'))
        self.fence = fence.return_value.__enter__.return_value
        self.fence.line.return_value = rollout.compact(self.binding['backend'])

    def read_owner(self, state, binding, ref):
        self.assertEqual(binding, self.binding)
        self.assertEqual(ref, self.item['ref'])
        return self.item.copy(), None

    def invalidate(self, state, binding, sql):
        self.assertEqual(binding, self.binding)
        self.assertIn('transition_model_provider_route_registration', sql)
        self.assertIn(online.requests.sql_text('invalidate'), sql)
        self.assertIn(online.requests.sql_text(self.sha), sql)
        self.item.update(state='SUBMITTED', version=self.item['version'] + 1,
                         **dict.fromkeys(online.requests.PIN_FIELDS))
        self.head.clear()
        # Ответ потерян после фиксации. Повторная команда недопустима.
        raise TimeoutError

    def cycle(self):
        return online.cycle(self.state, self.source, self.folder)['step']

    def require_recheck(self):
        self.assertEqual(self.cycle(), 'SUBMITTED')
        self.assertEqual(self.cycle(), 'CHECKING')
        self.write.assert_called_once()
        self.fence.before_write.assert_called_once()
        self.check.assert_called_once()
        self.begin.assert_not_called()
        self.update.assert_not_called()
        self.assertFalse(self.state.actions)
        self.assertEqual(self.file.read_bytes(), self.raw)

    def test_new_source_requires_new_review(self):
        self.source = 'a' * 40
        self.require_recheck()

    def test_restarted_database_requires_new_review_even_after_expiry(self):
        self.binding['podUID'] = '00000000-0000-0000-0000-000000000103'
        self.head['expired'] = True
        self.require_recheck()

    def test_unchanged_approval_uses_normal_preflight(self):
        self.assertEqual(self.cycle(), 'APPLYING')
        self.begin.assert_called_once()
        self.write.assert_not_called()

    def test_changed_source_does_not_replace_active_or_unrelated_work(self):
        self.source = 'a' * 40
        original = self.item.copy()
        for change in (
            {'state': 'APPLYING'}, {'state': 'RECONCILIATION_REQUIRED'}, {'state': 'PUBLISHED'},
            {'version': 3}, {'registrationSha256': 'c' * 64}, {'planSha256': 'd' * 64},
            {'catalogSha256': 'a' * 64}, {'namespaceUID': CLUSTER['clusterUID']},
        ):
            with self.subTest(change=change), self.assertRaises(Rejected):
                self.item = original | change
                self.cycle()
        self.item = original
        for change in (
            {'statefulSetUID': self.binding['podUID']},
            {'backend': self.binding['backend'] | {'database': 123}},
            {'backend': self.binding['backend'] | {'system': '345'}},
        ):
            with self.subTest(change=change), self.assertRaises(Rejected):
                self.binding.update(self.plan['postgres'] | change)
                self.cycle()
        self.write.assert_not_called()
        self.update.assert_not_called()
        self.begin.assert_not_called()

    def test_decision_is_read_again_after_taking_the_publication_lock(self):
        self.source = 'a' * 40
        self.fence.before_write.side_effect = lambda: self.item.update(state='APPLYING', version=3)
        with self.assertRaisesRegex(Rejected, 'REQUEST_DRIFT'):
            self.cycle()
        self.assertEqual(self.read.call_count, 2)
        self.write.assert_not_called()
        self.update.assert_not_called()

    def test_journal_or_changed_plan_blocks_reset(self):
        self.source = 'a' * 40
        progress = self.folder / (self.sha + '.progress.json')
        rollout.write_durable(progress, b'{}')
        with self.assertRaisesRegex(Rejected, 'JOURNAL_DRIFT'):
            self.cycle()
        progress.unlink()
        progress.symlink_to(self.folder / 'missing')
        with self.assertRaisesRegex(Rejected, 'JOURNAL_DRIFT'):
            self.cycle()
        progress.unlink()
        self.file.write_bytes(self.raw + b' ')
        with self.assertRaisesRegex(Rejected, 'DIGEST_MISMATCH'):
            self.cycle()
        self.write.assert_not_called()

    def test_alternate_connection_never_starts_publication(self):
        with self.assertRaisesRegex(Rejected, 'TRANSITION_INVALID'):
            online.requests.transition(self.state, self.plan, self.sha, self.item, 'begin',
                                       invalidation_binding=self.binding)
        self.write.assert_not_called()

    def test_new_service_can_start_to_reset_old_approval_without_writing(self):
        fields = dict(context=self.state.context, kubeconfig=str(self.state.kubeconfig), state=str(self.folder.parent))
        source = subprocess.CompletedProcess([], 0, stdout=b'a' * 40)
        with (
            patch.object(service, 'command', return_value=source) as run,
            patch.object(service.wizard, 'sealed_connection', return_value=nullcontext((fields, {}))),
            patch.object(rollout, 'State', return_value=self.state),
        ):
            service.service('routes-start', fields)
            self.assertEqual(run.call_args.args[0][0], 'systemd-run')
        self.write.assert_not_called()
