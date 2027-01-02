"""Доступность, подтверждение и возобновление поставки из окна оператора."""

from dataclasses import replace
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
        self.tx = policy.Transition(self.directory, 'a' * 40, self.config, self.profile, 'cluster', {'KUBECONFIG': '/private/snapshot'})
        self.target = dict(clusterUID='cluster', resources=[])
        wizard.write_json(self.tx.path('target'), self.target)

    def test_restore_failure_only_projects_known_terminal_diagnostic(self):
        diagnostic = json.dumps(dict(status='FAIL_OR_UNKNOWN', code=policy.ROLLOUT)).encode()
        with patch.object(policy, 'invoke'), patch.object(wizard, 'read_json', return_value={'intentID': 'fixture'}), \
                patch.object(subprocess, 'Popen') as launch:
            process = launch.return_value.__enter__.return_value
            process.returncode = 1
            for raw, expected in ((b'private-sentinel\n' + diagnostic, policy.ROLLOUT),
                                  (diagnostic + b'\nprivate-sentinel', policy.UNKNOWN),
                                  (diagnostic.replace(b'}', b',"detail":"private-sentinel"}'), policy.UNKNOWN),
                                  (diagnostic.replace(b'}', b',"code":"other"}'), policy.UNKNOWN),
                                  (b'private-sentinel', policy.UNKNOWN), (b'', policy.UNKNOWN)):
                process.communicate.return_value = (b'', raw)
                with self.assertRaises(wizard.Rejected) as rejected:
                    self.tx.restore('plan', None)
                self.assertEqual(launch.call_args.kwargs['env'], self.tx.environment)
                self.assertEqual(str(rejected.exception), expected)
                self.assertNotIn('private-sentinel', policy.HELP.get(expected, ''))
        self.assertIn('вытеснения', policy.HELP[policy.ROLLOUT])
        self.assertIn('Сменить политику Control Plane', policy.HELP[policy.ROLLOUT])

    def test_only_checked_connection_reaches_rotation_before_and_after_source_change(self):
        selected = self.directory / 'selected'
        selected.touch(mode=0o600)
        fields = dict(context='local', kubeconfig=str(selected), state=str(self.directory),
                      policy_profile=self.profile, policy_step='status')
        view = {'current-context': 'local',
                'contexts': [{'name': 'local', 'context': {'cluster': 'one', 'user': 'reader'}}],
                'clusters': [{'name': 'one', 'cluster': {'server': 'https://one.invalid'}}],
                'users': [{'name': 'reader', 'user': {'token': 'private-sentinel'}}]}
        raw = json.dumps(view).encode()
        selected.write_bytes(raw)
        receipt = self.directory / ('rpc-' + self.profile.rsplit('_', 1)[1]) / 'binding.json'
        events = []

        def observe(state):
            events.append(('target', str(state.kubeconfig)))
            self.assertNotEqual(events[-1][1], str(selected))
            self.assertEqual(Path(state.kubeconfig).read_bytes(), raw)
            return self.target

        def run(args, **options):
            if args[0] == 'git':
                return subprocess.CompletedProcess(args, 0, stdout=b'a' * 40 if args[1] == 'rev-parse' else b'')
            self.assertEqual(args[0], 'node')
            self.assertEqual(args[args.index('--kubeconfig') + 1], str(selected))
            self.assertNotIn('private-sentinel', str(args))
            snapshot = options['env']['KUBECONFIG']
            self.assertEqual(snapshot, events[-1][1])
            self.assertEqual(options['env']['KODEX_PORTABLE_CONNECTION_SHA256'], wizard.checksum(raw))
            self.assertNotIn('private-sentinel', str(options['env']))
            selected.write_bytes(b'changed')
            self.assertEqual(Path(snapshot).read_bytes(), raw)
            events.append(('plan', snapshot))
            wizard.write_json(Path(args[args.index('--output') + 1]), dict(
                context='local', kubeconfig=str(selected), action='status', revision='a' * 40,
                source=str(wizard.ROOT), policyTransition=dict(profile=self.profile, targetProfile=self.target)))
            return subprocess.CompletedProcess(args, 0, stdout=b'{}')

        with patch.object(wizard, 'kubectl_bytes', return_value=raw), patch.object(policy, 'live_target', observe), \
                patch.object(subprocess, 'run', run):
            with self.assertRaises(wizard.Rejected):
                policy.execute('policy-plan', fields, None)
            self.assertEqual([kind for kind, _ in events], ['target', 'plan'])
            self.assertFalse(Path(events[-1][1]).exists())
            self.assertEqual(wizard.read_json(receipt)['kubeconfig'], str(selected))
            self.assertNotIn(events[-1][1], receipt.read_text())
            selected.write_bytes(raw)
            self.assertEqual(policy.execute('policy-plan', fields, None).step, 'status')
            self.assertEqual([kind for kind, _ in events], ['target', 'plan', 'target'])
        for source in (dict(user={'exec': {'command': 'other'}}), dict(cluster={'proxy-url': 'https://other.invalid'})):
            candidate = json.loads(raw)
            candidate['users'][0]['user'].update(source.get('user', {}))
            candidate['clusters'][0]['cluster'].update(source.get('cluster', {}))
            with patch.object(wizard, 'kubectl_bytes', return_value=json.dumps(candidate).encode()), \
                    patch.object(policy, 'live_target') as live, self.assertRaises(wizard.Rejected):
                policy.execute('policy-plan', fields, None)
            live.assert_not_called()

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

    def test_policy_preflight_blocks_close_plan_and_rechecks_before_apply(self):
        for profile in ('WORKFLOWS_131_132', 'NODE_RETRY_132_133'):
            with self.subTest(profile=profile):
                tx = replace(self.tx, profile=profile)
                for action in ('policy-plan', 'policy-apply'):
                    prior = None
                    if action == 'policy-apply':
                        wizard.write_json(tx.path('close'), dict(action='close', sourceSHA=tx.revision, target=self.target))
                        with patch.object(policy, 'invoke', return_value=b''):
                            prior = tx.execute('policy-plan', 'close', None)
                    with patch.object(policy, 'invoke', side_effect=wizard.Rejected(policy.INVALID)) as call:
                        with self.assertRaises(wizard.Rejected):
                            tx.execute(action, 'close', prior)
                    call.assert_called_once()
                    args = call.call_args.args[0]
                    self.assertEqual(args[2], 'plan')
                    self.assertEqual(args[args.index('--action') + 1], 'status')
                    self.assertEqual(args[args.index('--policy-transition') + 1], profile)
                    self.assertEqual(args[args.index('--source') + 1], str(wizard.ROOT))
                    self.assertEqual(args[args.index('--revision') + 1], tx.revision)
                    self.assertEqual(args[-2:], ['--check-predecessor', 'true'])
                    self.assertFalse(tx.path('close', True).exists())
                tx.path('close').unlink()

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
        binding = dict(resolvedKubeconfigSHA256='c' * 64)
        with patch.object(policy, 'invoke', side_effect=[b'b' * 40, b''] * 3):
            policy.bind(self.target, self.directory, self.config, binding, self.profile, self.config)
            for profile, target in [
                (self.profile, dict(clusterUID='replaced')),
                ('PROVIDER_ROUTE_DECISION_126_127', self.target),
            ]:
                with self.assertRaises(wizard.Rejected):
                    policy.bind(target, self.directory, self.config, binding, profile, self.config)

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
                return_value=json.dumps(dict(phase='SUCCEEDED', jobUID='c1032862-0195-43c5-9d82-19e4f94189af', state=dict(operationStatus=phase))),
            ):
                with self.assertRaises(wizard.Rejected):
                    self.tx.fresh_status('status-2')

    def test_diagnose_only_observes_original_operation(self):
        uid = 'c1032862-0195-43c5-9d82-19e4f94189af'
        target = dict(profile=self.profile, targetProfile=self.target, environment=dict(evidence=dict(resourceVersion='1')))
        original = dict(self.config, action='rotate', revision=self.tx.revision, source=str(wizard.ROOT),
                        ownerOperationID=uid, namespaceUID='namespace', policyTransition=target)
        wizard.write_json(self.tx.path('rotate'), original)
        with patch.object(policy, 'invoke') as call, self.assertRaises(wizard.Rejected):
            self.tx.execute('policy-diagnose', 'rotate', None)
        call.assert_not_called()
        receipt = self.tx.path('rotate', True)
        receipt.write_bytes(b'{"status":"RUNNING"}\n')
        receipt.chmod(0o600)
        for failure in ('none', 'other', 'stale', 'replacement', 'insufficient', 'pending', 'drift'):
            calls = []
            def invoke(args, *, env):
                self.assertEqual(env, self.tx.environment)
                mode = args[2]
                calls.append(mode)
                self.assertNotIn('rotate', args)
                if mode == 'plan':
                    self.assertEqual(args[args.index('--action')+1], 'status')
                    candidate = json.loads(json.dumps(original))
                    candidate['action'] = 'status'
                    candidate['policyTransition']['environment']['evidence']['resourceVersion'] = '2'
                    if failure == 'drift':
                        candidate['policyTransition']['environment']['evidence']['uid'] = 'changed'
                    wizard.write_json(Path(args[args.index('--output')+1]), candidate)
                    return b'{}'
                if mode == 'apply':
                    return json.dumps(dict(phase='RUNNING', jobUID=uid))
                self.assertEqual(mode, 'observe')
                state = dict(operationStatus='RETIRING' if failure == 'pending' else 'RETIRED',
                             actualReadbackCount=15 if failure == 'insufficient' else 18,
                             expectedReadbackCount=16, operationId='other' if failure == 'other' else uid)
                return json.dumps(dict(phase='FAILED' if failure == 'stale' else 'SUCCEEDED',
                                       jobUID='changed' if failure == 'replacement' else uid, state=state))
            with self.subTest(failure=failure), patch.object(policy, 'invoke', invoke), patch.object(policy.time, 'sleep'):
                if failure in ('none', 'pending'):
                    report = self.tx.execute('policy-diagnose', 'rotate', None)
                    self.assertIn('18, требуется 16', report.summary)
                    self.assertEqual('Ротация завершена' in report.summary, failure == 'none')
                else:
                    with self.assertRaises(wizard.Rejected):
                        self.tx.execute('policy-diagnose', 'rotate', None)
                self.assertEqual(calls, ['plan'] if failure == 'drift' else ['plan', 'apply', 'observe'])
                self.assertEqual(receipt.read_bytes(), b'{"status":"RUNNING"}\n')
