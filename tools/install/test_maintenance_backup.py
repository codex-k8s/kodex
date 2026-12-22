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
