"""Проверка границы между заявкой из Control Center и локальным исполнителем копии."""

import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import maintenance_backup as worker
import portable_backup as backup
import portable_wizard as wizard


class MaintenanceBackupTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.fields = dict(context='k3d-kodex', state=tmp.name, kubeconfig='/ignored')
        self.operation = 'f' * 64
        self.fingerprint = 'c' * 64
        self.steps = []
        self.phases = []
        self.deny = ''
        self.lost = ''
        self.commands = patch.object(backup, 'execute', side_effect=self.local)
        self.commands.start()
        self.addCleanup(self.commands.stop)
        self.disk = patch.object(worker.shutil, 'disk_usage')
        self.disk.start().return_value.free = worker.RESERVE
        self.addCleanup(self.disk.stop)

    def local(self, action, fields, review):
        self.steps.append(action)
        directory = Path(fields['state'])
        with wizard.lock_directory(directory):
            pass
        if action == 'backup-plan':
            return backup.Review(self.fingerprint, 'закрыто', True)
        if action == 'backup-create':
            self.assertEqual(self.fingerprint, review.digest)
            folder = directory / 'cp-pre-migration-F1234b'
            folder.mkdir(mode=0o700)
            (folder / 'control-plane.dump').write_bytes(b'PGDMP1234')
            wizard.write_json(folder / 'receipt.json', {})
        if self.lost == action:
            raise TimeoutError
        if action == 'backup-verify':
            self.assertEqual(Path(fields['backup_receipt']).parent.parent, directory)
        if action == 'backup-trial':
            self.assertEqual(review.digest, 'a' * 64)
        return backup.Review('a' * 64, 'закрыто', False)

    def authorize(self, phase):
        self.phases.append(phase)
        return phase != self.deny

    def perform(self, action='CREATE', observe=False):
        return worker.execute(self.fields, self.operation, 'c' * 64, action, self.authorize, observe=observe)

    def test_create_and_restore_receipt_is_observed_without_repeat(self):
        result = self.perform('CREATE_AND_TEST')
        self.assertEqual(result, worker.Evidence('a' * 64, 9, True))
        self.assertEqual(self.perform('CREATE_AND_TEST', True), result)
        with self.assertRaises(wizard.Rejected):
            self.perform('CREATE_AND_TEST')
        with self.assertRaises(wizard.Rejected):
            self.perform(observe=True)
        self.assertEqual(self.steps.count('backup-create'), 1)
        self.assertEqual(self.steps.count('backup-trial'), 1)
        self.assertNotIn(self.fields['state'], json.dumps(vars(result)))

    def test_lost_reply_never_recreates_archive(self):
        self.lost = 'backup-create'
        with self.assertRaises(TimeoutError):
            self.perform()
        with self.assertRaises(wizard.Rejected):
            self.perform()
        self.assertEqual(self.perform(observe=True), worker.Evidence('a' * 64, 9, False))
        self.assertEqual(self.steps.count('backup-create'), 1)

    def test_restoration_with_unknown_outcome_is_not_replayed(self):
        self.lost = 'backup-trial'
        with self.assertRaises(TimeoutError):
            self.perform('CREATE_AND_TEST')
        with self.assertRaisesRegex(wizard.Rejected, worker.UNKNOWN):
            self.perform('CREATE_AND_TEST', True)
        self.assertEqual(self.steps.count('backup-trial'), 1)

    def test_deny_invalid_input_and_drift_before_creation(self):
        for value in ('../other', 'f' * 65, 'A' * 64, ''):
            with self.assertRaises(wizard.Rejected):
                worker.output(self.fields, value)
        with self.assertRaises(wizard.Rejected):
            self.perform('other')
        self.deny = 'CREATING'
        with self.assertRaises(wizard.Rejected):
            self.perform()
        self.deny = ''
        self.fingerprint = 'e' * 64
        with self.assertRaises(wizard.Rejected):
            self.perform()
        self.assertNotIn('backup-create', self.steps)

    def test_revocation_before_trial(self):
        self.deny = 'TESTING'
        with self.assertRaises(wizard.Rejected):
            self.perform('CREATE_AND_TEST')
        self.assertNotIn('backup-trial', self.steps)

    def test_substituted_folder_and_ambiguous_backup(self):
        self.perform()
        folder = worker.output(self.fields, self.operation)
        (folder / 'cp-pre-migration-F1234c').mkdir(mode=0o700)
        with self.assertRaises(wizard.Rejected):
            self.perform(observe=True)
        folder.rename(folder.with_name('before'))
        folder.symlink_to(folder.with_name('before'))
        with self.assertRaises(wizard.Rejected):
            self.perform(observe=True)

    def request(self, step='REQUESTED', expired=False):
        import maintenance_backup_queue as queue

        self.changes = []

        def database(statement, **fields):
            self.changes.append(statement)
            return {'changed': fields['after'] != queue.database.sql_text(self.deny)}

        return queue.Request(database, self.fingerprint, self.operation, 3, step, 'CREATE', expired)

    def test_expired_request_and_revoked_owner_have_no_local_effect(self):
        for expired in (False, True):
            with self.subTest(expired=expired):
                request = self.request(expired=expired)
                self.deny = 'CREATING'
                request.process(self.fields)
                self.assertEqual('FAILED', request.step)
                self.assertFalse(self.steps)

    def test_lost_create_reply_only_verifies_receipt_on_restart(self):
        request = self.request()
        self.lost = 'backup-create'
        request.process(self.fields)
        self.assertEqual(request.step, 'UNCONFIRMED')
        request.process(self.fields)
        self.assertEqual(request.step, 'SUCCEEDED')
        self.assertEqual(self.steps.count('backup-create'), 1)
        self.assertEqual(self.steps.count('backup-verify'), 1)

    def test_lost_confirmed_trial_response_checks_local_proof(self):
        self.perform('CREATE_AND_TEST')
        request = self.request('TESTING')
        request.action = 'CREATE_AND_TEST'
        request.process(self.fields)
        self.assertEqual(request.step, 'SUCCEEDED')
        self.assertEqual(self.steps.count('backup-trial'), 1)
        self.assertEqual(self.steps.count('backup-create'), 1)

    def test_repeated_observation_does_not_change_version_on_failure(self):
        request = self.request('UNCONFIRMED')
        request.process(self.fields)
        self.assertEqual(request.step, 'UNCONFIRMED')
        self.assertEqual(request.version, 3)
        self.assertNotIn('backup-create', self.steps)

    def test_expired_unknown_result_releases_only_the_failed_request(self):
        for started in (False, True):
            with self.subTest(started=started):
                directory = worker.output(self.fields, self.operation)
                if started:
                    self.perform()
                    marker = directory / 'intent.json'
                    before = marker.read_bytes()
                request = self.request('UNCONFIRMED', expired=True)
                self.steps.clear()
                request.process(self.fields)
                self.assertEqual(request.step, 'FAILED')
                self.assertEqual(request.version, 4)
                self.assertEqual(self.steps, ['backup-plan'])
                if started:
                    self.assertEqual(marker.read_bytes(), before)
                else:
                    self.assertFalse(directory.exists())

    def test_expiry_respects_competing_worker_target_and_version(self):
        self.perform()
        directory = worker.output(self.fields, self.operation)
        request = self.request('UNCONFIRMED', expired=True)
        for lock in (worker.worker_guard(directory), wizard.lock_directory(directory)):
            with lock, self.assertRaisesRegex(wizard.Rejected, 'WORK_DIRECTORY_IN_USE'):
                request.process(self.fields)
        with patch.object(worker, 'offer', return_value='4' * 64), self.assertRaises(wizard.Rejected):
            request.process(self.fields)
        self.assertFalse(self.changes)
        self.deny = 'FAILED'
        request.process(self.fields)
        self.assertEqual(request.step, 'UNCONFIRMED')
        self.assertEqual(request.version, 3)

    def test_missing_node_prevents_offer_and_does_not_claim_success(self):
        import maintenance_backup_service as service

        with patch.object(service.shutil, 'which', return_value=None):
            with self.assertRaisesRegex(wizard.Rejected, 'BACKUP_NODE_REQUIRED'):
                service.backup_node()
        with self.assertRaisesRegex(wizard.Rejected, 'BACKUP_NODE_REQUIRED'):
            service.backup_node('node')
        request = self.request()
        with patch.object(worker, 'execute', side_effect=wizard.Rejected('BACKUP_NODE_REQUIRED')):
            request.process(self.fields)
        self.assertEqual('FAILED', request.step)
        with patch.object(worker, 'execute') as execute:
            self.request('UNCONFIRMED').process(self.fields)
            self.assertTrue(execute.call_args.kwargs['observe'])

    def test_worker_validates_the_operator_executable_without_path_lookup(self):
        import maintenance_backup_service as service

        executable = Path(self.fields['state']) / 'node'
        executable.touch(mode=0o700)
        with patch.object(service, 'command') as run, patch.object(service.shutil, 'which', return_value=None):
            run.return_value.returncode = 0
            run.return_value.stdout = b'v24.0.0'
            self.assertEqual(service.backup_node(str(executable)), str(executable))
            run.assert_called_once_with([str(executable), '--version'])

    def trial_request(self):
        request = self.request()
        request.action = 'TEST_LATEST'
        request.source = dict(operation=self.operation, digest='a' * 64, size=9)
        request.operation = 'b' * 64
        return request

    def test_trial_reuses_archive_and_has_an_independent_receipt(self):
        self.perform('CREATE_AND_TEST')
        original = worker.output(self.fields, self.operation)
        first = (original / 'restored.json').read_bytes()
        request = self.trial_request()
        request.process(self.fields)
        self.assertEqual('SUCCEEDED', request.step)
        second = worker.output(self.fields, request.operation)
        self.assertFalse(list(second.glob('cp-pre-migration-*')))
        self.assertEqual(first, (original / 'restored.json').read_bytes())
        self.assertEqual(wizard.read_json(second / 'restored.json')['source'], request.source)
        request.step = 'UNCONFIRMED'
        request.process(self.fields)
        self.assertEqual('SUCCEEDED', request.step)
        self.assertEqual(self.steps.count('backup-create'), 1)
        self.assertEqual(self.steps.count('backup-trial'), 2)

    def test_rehearsal_must_recheck_target_before_renewing_service(self):
        request = self.request()
        request.action = 'CREATE_AND_TEST'
        original = worker.offer

        def changed_after_restore(fields):
            if 'backup-trial' in self.steps:
                return 'd' * 64
            return original(fields)

        with patch.object(worker, 'offer', side_effect=changed_after_restore):
            request.process(self.fields)
        self.assertEqual('UNCONFIRMED', request.step)
        request.process(self.fields)
        self.assertEqual('SUCCEEDED', request.step)
        self.assertEqual(1, self.steps.count('backup-create'))
        self.assertEqual(1, self.steps.count('backup-trial'))

    def test_previous_success_cannot_confirm_lost_rehearsal(self):
        self.perform('CREATE_AND_TEST')
        self.lost = 'backup-trial'
        request = self.trial_request()
        request.process(self.fields)
        self.assertEqual('UNCONFIRMED', request.step)
        request.process(self.fields)
        self.assertEqual('UNCONFIRMED', request.step)
        self.assertEqual(self.steps.count('backup-trial'), 2)

    def test_archive_must_match_source_intent_digest_and_size(self):
        self.perform()
        for index, bad in enumerate((dict(digest='b' * 64), dict(size=55), dict(operation='d' * 64))):
            request = self.trial_request()
            request.operation = str(index) * 64
            request.source.update(bad)
            request.process(self.fields)
            self.assertEqual('FAILED', request.step)
        self.assertNotIn('backup-trial', self.steps)

    def test_trial_revocation_preserves_archive(self):
        self.perform()
        self.deny = 'TESTING'
        request = self.trial_request()
        request.process(self.fields)
        self.assertNotIn('backup-trial', self.steps)
        self.assertEqual('UNCONFIRMED', request.step)
        self.assertEqual(self.perform(observe=True), worker.Evidence('a' * 64, 9, False))


class MaintenanceServiceUpgradeTest(unittest.TestCase):
    def setUp(self):
        from contextlib import ExitStack, nullcontext
        import maintenance_backup_service as service

        self.service = service
        self.stack = ExitStack()
        self.addCleanup(self.stack.close)
        self.fields = dict(context='k3d-kodex', state=self.stack.enter_context(tempfile.TemporaryDirectory()),
                           kubeconfig='/private/fixture')
        self.folder, self.config = service.target(self.fields)
        self.source = 'b' * 40
        self.token = 'a' * 32
        self.identity = 'c' * 64
        self.legacy_target = self.identity
        self.schema = service.upgrade.CURRENT_IMAGE_SCHEMA
        self.receipt = dict(ready=True, updated=100, invocation=self.token, source=self.source,
                            target=self.identity, schema=self.schema)
        self.backend = dict(backend=dict(system='1234', database=9), statefulSetUID='synthetic')
        self.validation = self.stack.enter_context(patch.object(service.rollout, 'source_identity'))
        self.stack.enter_context(patch.object(service, 'command', side_effect=self.command))
        self.stack.enter_context(patch.object(service, 'backup_node', return_value='/synthetic/node'))
        self.stack.enter_context(patch.object(service, 'time'))
        service.time.time.return_value = 110
        self.stack.enter_context(patch.object(wizard, 'sealed_connection',
                                              side_effect=lambda config: nullcontext((config, 'connection'))))
        self.stack.enter_context(patch.object(service.rollout, 'State'))
        self.stack.enter_context(patch.object(service.rollout, 'postgres_binding', return_value=self.backend))
        self.stack.enter_context(patch.object(worker, 'offer', return_value=self.identity))
        self.stack.enter_context(patch.object(service.availability, 'target', return_value=self.identity))
        self.query = self.stack.enter_context(patch.object(service.database, 'execute', return_value={
            'matches': True, 'step': 'SUCCEEDED', 'schema': self.schema,
        }))
        self.actions = []
        self.lost = False

    def command(self, args):
        from types import SimpleNamespace
        value = ''
        if args[0] == 'git':
            value = self.source
        elif args[:4] == ['systemctl', '--user', 'show', '--property=ExecStart']:
            value = 'ExecStart={ argv[]=python fixture.py --target ' + self.legacy_target + ' ; }'
        elif args[:3] == ['systemctl', '--user', 'show']:
            if self.token:
                value = 'ActiveState=active\nLoadState=loaded\nInvocationID=' + self.token
            else:
                value = 'ActiveState=inactive\nLoadState=not-found'
        elif args[:3] == ['systemctl', '--user', 'stop']:
            self.actions.append('stop')
            self.token = None
            if self.lost:
                raise wizard.Rejected('BACKUP_SERVICE_UNKNOWN')
        elif args[0] == 'systemd-run':
            self.assertIsNone(self.token)
            self.assertEqual(args[args.index('--source-sha') + 1], self.source)
            self.assertEqual(args[args.index('--target') + 1], self.identity)
            self.assertIn('--user', args)
            self.actions.append('start')
            self.token = 'e' * 32
        else:
            self.fail('unexpected external command')
        return SimpleNamespace(returncode=0, stdout=value.encode())

    def write(self, record):
        wizard.write_json(self.folder / 'status.json', record, replace=True)

    def test_legacy_replacement_cannot_reuse_old_heartbeat(self):
        self.write(dict(ready=True, updated=100))
        self.assertIn('Версия', self.service.service('copies-status', self.fields))
        self.service.service('copies-start', self.fields)
        self.assertEqual(self.actions, ['stop', 'start'])
        self.assertNotIn('Подключено', self.service.service('copies-status', self.fields))
        with self.assertRaisesRegex(wizard.Rejected, 'BACKUP_SERVICE_UNKNOWN'):
            self.service.service('copies-start', self.fields)
        self.write(self.receipt | dict(invocation=self.token))
        self.assertIn('Подключено', self.service.service('copies-status', self.fields))
        self.service.service('copies-start', self.fields)
        self.assertEqual(self.actions, ['stop', 'start'])

    def test_stale_disabled_or_mismatched_unit_is_never_ready(self):
        for drift in (dict(updated=-200), dict(updated=111), dict(source='d'*40),
                      dict(invocation='f'*32), dict(ready=False), dict(schema=1)):
            self.write(self.receipt | drift)
            self.assertNotIn('Подключено', self.service.service('copies-status', self.fields))
        self.token = None
        self.write(self.receipt)
        self.assertIn('выключен', self.service.service('copies-status', self.fields))
        self.assertFalse(self.actions)

    def test_drift_busy_request_and_unsupported_schema_leave_service_untouched(self):
        self.write(self.receipt | dict(source='d'*40))
        for drift in (dict(matches=False), dict(step='REQUESTED'), dict(step='UNCONFIRMED'),
                      dict(step='CREATING'), dict(step='TESTING'), dict(schema=self.schema+1)):
            with self.subTest(drift=drift), patch.dict(self.query.return_value, drift):
                with self.assertRaises(wizard.Rejected):
                    self.service.service('copies-start', self.fields)
        self.write(self.receipt | dict(target='e'*64))
        with self.assertRaisesRegex(wizard.Rejected, 'BACKUP_TARGET_CHANGED'):
            self.service.service('copies-start', self.fields)
        self.assertFalse(self.actions)

    def test_wrong_legacy_unit_and_wrong_active_target_refused(self):
        self.write(dict(ready=True, updated=100))
        self.legacy_target = 'e' * 64
        with self.assertRaisesRegex(wizard.Rejected, 'BACKUP_TARGET_CHANGED'):
            self.service.service('copies-start', self.fields)
        self.write(self.receipt | dict(target=self.legacy_target))
        with self.assertRaisesRegex(wizard.Rejected, 'BACKUP_TARGET_CHANGED'):
            self.service.service('copies-status', self.fields)
        self.assertFalse(self.actions)

    def test_handoff_respects_both_worker_generations(self):
        self.write(dict(ready=True, updated=100))
        for lock in (worker.worker_guard(self.folder / 'fixture'), self.service.control_guard(self.folder)):
            with lock:
                for action in ('copies-stop', 'copies-start'):
                    with self.assertRaisesRegex(wizard.Rejected, 'WORK_DIRECTORY_IN_USE'):
                        self.service.service(action, self.fields)
        self.write(self.receipt)
        with self.service.control_guard(self.folder), self.assertRaisesRegex(wizard.Rejected, 'WORK_DIRECTORY_IN_USE'):
            self.service.service('copies-status', self.fields)
        self.assertFalse(self.actions)
        self.service.service('copies-stop', self.fields)
        self.assertEqual(self.actions, ['stop'])

    def test_no_start_after_lost_stop_or_concurrent_restart(self):
        self.write(self.receipt | dict(source='d'*40))
        with patch.object(self.service, 'invocation', side_effect=[self.token, 'd'*32]):
            with self.assertRaisesRegex(wizard.Rejected, 'BACKUP_SERVICE_UNKNOWN'):
                self.service.service('copies-start', self.fields)
        self.assertFalse(self.actions)
        self.lost = True
        with self.assertRaisesRegex(wizard.Rejected, 'BACKUP_SERVICE_UNKNOWN'):
            self.service.service('copies-start', self.fields)
        self.assertEqual(self.actions, ['stop'])
        self.assertIn('выключен', self.service.service('copies-status', self.fields))

    def test_availability_replacement_has_its_own_queue_and_lock(self):
        self.folder, self.config = self.service.target(self.fields, prepare=True)
        self.write(self.receipt | dict(source='d'*40))
        with wizard.lock_directory(self.folder), self.assertRaisesRegex(wizard.Rejected, 'WORK_DIRECTORY_IN_USE'):
            self.service.service('readiness-start', self.fields)
        self.service.service('readiness-start', self.fields)
        self.assertIn('control_plane.installation_availability', self.query.call_args.args[2])
        self.assertEqual(self.actions, ['stop', 'start'])

    def test_worker_keeps_previous_receipt_during_status_check(self):
        from types import SimpleNamespace
        service = self.service
        args = SimpleNamespace(state_directory=str(self.folder), availability=False, source_sha=self.source,
                               target=self.identity, node='/synthetic/node', kubeconfig=self.fields['kubeconfig'])
        self.write(self.receipt)
        service.time.sleep.side_effect = StopIteration()
        with patch.object(service.os, 'umask'), patch.object(service.os, 'environ', {'INVOCATION_ID':self.token}), \
                service.control_guard(self.folder), patch.object(service.queue, 'cycle') as cycle:
            with self.assertRaises(StopIteration):
                service.serve(args)
        cycle.assert_not_called()
        service.time.sleep.assert_called_once_with(1)
        self.assertEqual(wizard.read_json(self.folder / 'status.json'), self.receipt)

    def test_worker_stops_offering_on_source_drift(self):
        from types import SimpleNamespace
        service = self.service
        args = SimpleNamespace(state_directory=str(self.folder), availability=False, source_sha=self.source,
                               target=self.identity, node='/synthetic/node', kubeconfig=self.fields['kubeconfig'])
        service.time.sleep.side_effect = [None, StopIteration()]
        self.validation.side_effect = [None, None, wizard.Rejected('BACKUP_SERVICE_RELEASE')]
        with patch.object(service.os, 'umask'), patch.object(service.os, 'environ', {'INVOCATION_ID':self.token}), \
                patch.object(service.os, 'access', return_value=True), patch.object(service.queue, 'cycle') as cycle:
            with self.assertRaises(StopIteration):
                service.serve(args)
        cycle.assert_called_once()
        self.assertEqual(wizard.read_json(self.folder / 'status.json'), self.receipt | dict(ready=False, updated=110))

    def test_offer_is_fenced_to_the_rehearsal_profile(self):
        queue = self.service.queue
        self.query.return_value = {'step':'READY'}
        self.assertEqual(queue.cycle(None, self.config, self.identity, self.backend), 'READY')
        statement = self.query.call_args.args[2]
        self.assertIn('public.goose_db_version WHERE is_applied', statement)
        self.assertIn(queue.SCHEMA_GUARD, statement)
        self.assertEqual(max(queue.SUPPORTED), self.schema)
        self.assertNotIn(str(self.schema+1), statement)
