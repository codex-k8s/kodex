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
