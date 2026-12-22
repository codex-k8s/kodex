"""Доступность, подтверждение и возобновление поставки из окна оператора."""

import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import portable_policy as policy
import portable_wizard as wizard


class TransitionTest(unittest.TestCase):
    def setUp(self):
        scope = tempfile.TemporaryDirectory()
        self.addCleanup(scope.cleanup)
        self.directory = Path(scope.name)
        self.config = dict(context='local', kubeconfig='/private/config')
        self.profile = next(iter(policy.PROFILES))
        self.tx = policy.Transition(self.directory, 'a' * 40, self.config, self.profile, 'cluster')
        self.target = dict(clusterUID='cluster', resources=[])
        wizard.write_json(self.tx.path('target'), self.target)

    def test_exact_target_and_issuer(self):
        for step in policy.STEPS:
            args = self.tx.command(step, 'plan', fresh='status-1')
            self.assertEqual(args[0], 'node')
            self.assertIn(str(self.tx.path('target')), args)
            self.assertIn('/private/config', args)
            self.assertNotIn('--confirm', args)
            if step in ('project', 'rotate'):
                self.assertIn('--maintenance-plan', args)
                self.assertIn('--traffic-evidence', args)
            if step == 'open':
                self.assertIn('--isolation-plan', args)
                self.assertIn('--closed-evidence', args)
        self.assertIn('APPLY-SEARCH-AND-ROUTES-AUTHORITY', self.tx.command('rotate', 'apply'))
        self.assertNotIn('--confirm', self.tx.command('rotate', 'resume'))
        self.assertIn(
            '--await-authority-status', self.tx.command('restore', 'apply', digest='b' * 64, fresh='status-2')
        )
        with self.assertRaises(wizard.Rejected):
            self.tx.command('isolate', 'apply', digest='abc')

    def test_approval_expires_when_plan_changes(self):
        data = dict(
            action='isolate', authorityTransition=self.profile, sourceSHA=self.tx.revision, target=self.target
        )
        wizard.write_json(self.tx.path('isolate'), data)
        old = self.tx.execute('policy-plan', 'isolate', None)
        wizard.write_json(self.tx.path('isolate'), data | {'nonce': 'another'}, replace=True)
        with patch.object(policy, 'invoke') as call, self.assertRaises(wizard.Rejected):
            self.tx.execute('policy-apply', 'isolate', old)
        call.assert_not_called()

    def test_lost_ack_does_not_repeat_close(self):
        wizard.write_json(
            self.tx.path('close'), dict(action='close', sourceSHA=self.tx.revision, target=self.target)
        )
        self.tx.path('close', True).touch(mode=0o600)
        prior = self.tx.execute('policy-plan', 'close', None)
        with patch.object(policy, 'invoke', return_value=b'{"state":"CLOSED"}') as call:
            result = self.tx.execute('policy-apply', 'close', prior)
        self.assertIn('остановлен', result.summary)
        call.assert_called_once()
        self.assertEqual(call.call_args.args[0][2], 'status')

    def test_never_reads_another_profile_or_target(self):
        with patch.object(policy, 'invoke', side_effect=[b'b' * 40, b''] * 3):
            policy.bind(self.target, self.directory, self.config, {}, self.profile)
            for profile, target in [
                (self.profile, dict(clusterUID='replaced')),
                ('PROVIDER_ROUTE_DECISION_126_127', self.target),
            ]:
                with self.assertRaises(wizard.Rejected):
                    policy.bind(target, self.directory, self.config, {}, profile)

    def test_status_signal_and_unknown_result(self):
        line = b'{"status":"WAITING_FOR_AUTHORITY_STATUS","intentID":"x"}'
        self.assertTrue(policy.waiting(line, 'x'))
        self.assertFalse(policy.waiting(line, 'y'))
        self.assertFalse(policy.waiting(line[:-1], 'x'))
        with patch.object(subprocess, 'run', side_effect=subprocess.CalledProcessError(1, [], stderr=b'fixture')):
            with self.assertRaisesRegex(wizard.Rejected, '^POLICY_OUTCOME_UNKNOWN$'):
                policy.invoke(['node'])
        with self.assertRaises(wizard.Rejected):
            policy.outcome(policy.Review('rotate', '', 'hash'), dict(phase='FAILED'))

    def test_cannot_restore_on_unfinished_rotation(self):
        for phase in ('PROMOTED', 'DELIVERED'):
            with patch.object(
                policy,
                'invoke',
                return_value=json.dumps(dict(phase='SUCCEEDED', state=dict(operationStatus=phase))),
            ):
                with self.assertRaises(wizard.Rejected):
                    self.tx.fresh_status('status-2')
