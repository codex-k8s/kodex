"""Доступность старого каталога при выпуске нового и восстановление после потери подтверждения."""

from contextlib import ExitStack
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from deployment_profile import Rejected
import provider_catalog_online as online
import provider_catalog_rollout as rollout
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
        stack.enter_context(patch.object(rollout, 'technical_pod_readback', side_effect=self.state.technical))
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

    def before_write(self):
        self.assertEqual(self.owner.item['state'], 'APPLYING')
        self.assertTrue(all(d['spec']['replicas'] == 1 for d in self.state.deployments.values()))

    def apply(self):
        return online.update(self.state, self.plan, self.sha, self.path, self.owner.read(), self.fence)['step']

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
        self.assertEqual(self.state.actions, ['catalog', 'egress-gateway'])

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
