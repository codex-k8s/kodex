"""Проверки привязки приватной копии к установке и подтверждённому источнику."""

import contextlib
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import portable_backup as backup
import portable_wizard as wizard


class BackupTest(unittest.TestCase):
    def setUp(self):
        stack = contextlib.ExitStack()
        self.addCleanup(stack.close)
        self.directory = Path(stack.enter_context(tempfile.TemporaryDirectory()))
        folder = self.directory / 'cp-pre-migration-F1234b'
        folder.mkdir(mode=0o700)
        self.archive = folder / 'control-plane.dump'
        self.archive.write_bytes(b'PGDMP1234')
        self.archive.chmod(0o600)
        self.binding = dict(
            context='k3d-kodex', clusterUID='cluster', namespaceUID='namespace', statefulSetUID='owner'
        )
        self.receipt = dict(
            scope=backup.SCOPE,
            status='PASS',
            path=str(self.archive),
            **self.binding,
            backend={'database': 'control_plane'},
            bytes=self.archive.stat().st_size,
            sha256=wizard.checksum(self.archive.read_bytes()),
        )
        self.path = folder / 'receipt.json'
        wizard.write_json(self.path, self.receipt)
        self.fields = dict(
            context='k3d-kodex',
            state=str(self.directory),
            kubeconfig=str(self.path),
            backup_receipt=str(self.path),
        )
        self.review = backup.Review('stamp', 'test', True)
        stack.enter_context(
            patch.object(wizard, 'sealed_connection', side_effect=lambda cfg: contextlib.nullcontext((cfg, {})))
        )
        stack.enter_context(patch.object(backup, 'plan', return_value=(self.binding, self.review)))
        self.command = stack.enter_context(
            patch.object(
                subprocess,
                'run',
                return_value=subprocess.CompletedProcess([], 0, stdout=json.dumps(self.receipt).encode()),
            )
        )

    def test_create_and_reopen(self):
        result = backup.execute('backup-create', self.fields, self.review)
        self.assertIn(self.receipt['sha256'], result.summary)
        self.assertFalse(result.changes)
        self.assertEqual(backup.execute('backup-verify', self.fields, None), result)
        self.command.assert_called_once()
        args = self.command.call_args.args[0]
        self.assertEqual(args[0], 'node')
        self.assertTrue(args[1].endswith('control-plane-pre-migration-backup.mjs'))
        self.assertEqual(args[-2:], ['--output-directory', str(self.directory)])

    def test_changed_source_or_wrong_role(self):
        with self.assertRaises(wizard.Rejected):
            backup.execute('backup-create', self.fields, None)
        with self.assertRaises(wizard.Rejected):
            backup.execute('backup-plan', dict(self.fields, context='other'), None)
        self.command.assert_not_called()
        self.command.side_effect = subprocess.CalledProcessError(1, [], stderr=b'private marker')
        with self.assertRaisesRegex(wizard.Rejected, '^BACKUP_UNCONFIRMED$'):
            backup.execute('backup-create', self.fields, self.review)
        self.command.assert_called_once()

    def test_changed_contents_or_target(self):
        with self.assertRaises(wizard.Rejected):
            backup.verify(self.directory, dict(self.binding, clusterUID='other'), self.path)
        self.archive.write_bytes(b'PGDMP4321')
        with self.assertRaises(wizard.Rejected):
            backup.verify(self.directory, self.binding, self.path)

    def test_archive_permissions_and_links(self):
        self.archive.chmod(0o644)
        with self.assertRaises(wizard.Rejected):
            backup.verify(self.directory, self.binding, self.path)
        self.archive.chmod(0o600)
        (self.directory / 'copy').hardlink_to(self.archive)
        with self.assertRaises(wizard.Rejected):
            backup.verify(self.directory, self.binding, self.path)
        self.archive.unlink()
        self.archive.symlink_to(self.directory / 'copy')
        with self.assertRaises(OSError):
            backup.verify(self.directory, self.binding, self.path)
