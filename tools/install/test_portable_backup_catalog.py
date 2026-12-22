"""Проверка чтения резервных копий без сборки, сети, учётных данных и обращения к БД."""

import json
import os
from pathlib import Path
import subprocess
from tempfile import TemporaryDirectory
import threading
import time
import unittest
from unittest.mock import patch

import portable_backup_catalog as catalog
import portable_wizard as wizard


BACKUP = '20261104T100203Z-' + 'b'*16
OTHER = '20261105T100203Z-' + 'c'*16
TARGET = 'sha256:' + 'd'*64
REVISION = 'sha256:' + 'a'*64
WHEN = '2026-11-04T10:02:03.123456789Z'
METADATA = dict(backupId=BACKUP, state='VERIFIED', manifestSha256='sha256:'+'1'*64,
                manifestVersion='hidden-fixture', controllerVersion='v1.0', releaseRevision='sha256:'+'2'*64,
                startedAt=WHEN, completedAt=WHEN, consistencyStartedAt=WHEN, consistencyFinishedAt=WHEN,
                databases=[dict(name='control-plane', schemaVersion='goose:123', schemaSha256='sha256:'+'3'*64)],
                objectCount=2, payloadBytes=1000)
READBACK = dict(backup=METADATA, lock=dict(state='ABSENT', expiresAt='0001-01-01T00:00:00Z'), payloadsVerified=True)
REQUEST = ('{"approvalId":"approval","restoreId":"rehearsal","backupId":"' + BACKUP +
           '","targetSetSha256":"' + TARGET + '"}')
DRILL = dict(backup=METADATA, approvalId='approval', restoreId='rehearsal', targetSetSha256=TARGET,
             requestSha256='sha256:' + wizard.checksum(REQUEST.encode()), completedAt=WHEN, databaseCount=1, objectCount=2)
LIST = dict(complete=True, backupIds=[BACKUP, OTHER])


class CatalogTest(unittest.TestCase):
    def setUp(self):
        folder = TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.file = Path(folder.name) / 'repository.json'
        self.file.write_bytes(b'local-fixture')
        self.file.chmod(0o400)
        self.fields = dict(environment='production', file=str(self.file), revision=REVISION, prefix='kodex/site',
                           backup_id=BACKUP, restore_id='rehearsal', approval_id='approval', target=TARGET)
        self.cancelled = threading.Event()
        self.build = self.enterContext(patch.object(catalog.targets, 'build_controller'))
        self.enterContext(patch.object(catalog.shutil, 'which', return_value='/fixture/tool'))
        self.launch = self.enterContext(patch.object(catalog.subprocess, 'Popen'))
        self.process = self.launch.return_value.__enter__.return_value
        self.process.returncode = 0

    def request(self, action, result, snapshot=None, listing=None):
        raw = result if isinstance(result, bytes) else json.dumps(result).encode()
        self.process.communicate.return_value = (raw, None)
        return catalog.execute(action, self.fields, snapshot, self.cancelled, listing)

    def test_closed_commands_and_explicit_environment(self):
        self.assertEqual(set(catalog.ACTIONS), {'list-verified', 'inspect-backup', 'inspect-verification',
                                               'inspect-restore-drill'})
        for action in ('backup', 'verify', 'restore-drill', 'serve', 'retain', 'cleanup-restore-drill', 'unknown', ''):
            with self.subTest(action=action), self.assertRaises(wizard.Rejected):
                self.request(action, LIST)
        self.build.assert_not_called()
        self.launch.assert_not_called()
        listing = self.request('list-verified', LIST)
        self.assertEqual(listing.ids, (OTHER, BACKUP))
        self.assertNotIn('BACKUP_CONTROLLER_BACKUP_ID', self.launch.call_args.kwargs['env'])
        with patch.dict(os.environ, {'BACKUP_CONTROLLER_CREDENTIALS_FILE': 'ignored', 'AWS_PROFILE': 'ignored'}):
            current = self.request('inspect-backup', METADATA, listing=listing.catalog).snapshot
        argv, = self.launch.call_args.args
        options = self.launch.call_args.kwargs
        self.assertEqual(argv, [str(options['cwd'] / 'backup-controller'), 'inspect-backup'])
        self.assertEqual(options['stdin'], subprocess.DEVNULL)
        self.assertEqual(options['stderr'], subprocess.DEVNULL)
        self.assertFalse(options.get('shell'))
        self.assertEqual(options['env'], {
            'PATH': os.environ.get('PATH', os.defpath), 'HOME': str(options['cwd']),
            'AWS_EC2_METADATA_DISABLED': 'true', 'DEPLOYMENT_ENVIRONMENT': 'production',
            'BACKUP_CONTROLLER_WORK_DIRECTORY': str(options['cwd']),
            'BACKUP_CONTROLLER_REPOSITORY_CREDENTIALS_FILE': str(self.file),
            'BACKUP_CONTROLLER_REPOSITORY_PREFIX': 'kodex/site',
            'BACKUP_CONTROLLER_RELEASE_REVISION': REVISION,
            'BACKUP_CONTROLLER_BACKUP_ID': BACKUP,
        })
        self.assertNotIn(str(self.file), repr(current))
        self.assertNotIn('hidden-fixture', current.summary())
        self.assertIn(METADATA['releaseRevision'], current.summary())
        result = self.request('inspect-verification', READBACK, current)
        self.assertIn('точным версиям', result.message)
        result = self.request('inspect-restore-drill', DRILL, current)
        self.assertIn('совпала с планом', result.message)
        env = self.launch.call_args.kwargs['env']
        self.assertEqual(env['BACKUP_CONTROLLER_RESTORE_ID'], 'rehearsal')
        self.assertEqual(env['BACKUP_CONTROLLER_EXPECTED_APPROVAL_ID'], 'approval')
        self.assertEqual(env['BACKUP_CONTROLLER_EXPECTED_TARGET_SHA256'], TARGET)
        self.assertNotIn('BACKUP_CONTROLLER_RESTORE_TARGETS_FILE', env)
        self.assertNotIn('BACKUP_CONTROLLER_RESTORE_APPROVAL_FILE', env)

    def test_repository_identity_and_input_scope_checked_before_use(self):
        for key, value in (('environment', 'local'), ('prefix', '../site'), ('prefix', 'kodex//two'),
                           ('revision', 'sha256:'+'0'*64), ('revision', 'tag'), ('backup_id', 'not-an-id')):
            with self.subTest(key=key), patch.dict(self.fields, {key: value}), self.assertRaises(wizard.Rejected):
                self.request('inspect-backup', METADATA)
        self.file.chmod(0o600)
        with self.assertRaisesRegex(wizard.Rejected, 'CATALOG_SOURCE'):
            self.request('list-verified', LIST)
        self.file.chmod(0o400)
        link = self.file.with_name('backup.json')
        self.file.rename(link)
        self.file.symlink_to(link)
        with self.assertRaisesRegex(wizard.Rejected, 'CATALOG_SOURCE'):
            self.request('list-verified', LIST)
        self.file.unlink()
        link.rename(self.file)
        self.file.parent.chmod(0o755)
        with self.assertRaisesRegex(wizard.Rejected, 'CATALOG_SOURCE'):
            self.request('list-verified', LIST)
        self.file.parent.chmod(0o700)
        self.build.assert_not_called()
        self.launch.assert_not_called()

    def test_metadata_and_catalog_must_not_survive_file_rotation(self):
        listing = self.request('list-verified', LIST)
        current = self.request('inspect-backup', METADATA).snapshot
        self.launch.reset_mock()
        self.file.unlink()
        self.file.write_bytes(b'replacement')
        self.file.chmod(0o400)
        with self.assertRaisesRegex(wizard.Rejected, 'CATALOG_CHANGED'):
            self.request('inspect-backup', METADATA, listing=listing.catalog)
        with self.assertRaisesRegex(wizard.Rejected, 'CATALOG_CHANGED'):
            self.request('inspect-verification', READBACK, current)
        self.launch.assert_not_called()
        self.build.side_effect = lambda _: self.file.chmod(0o600)
        with self.assertRaisesRegex(wizard.Rejected, 'CATALOG_SOURCE'):
            self.request('list-verified', LIST)
        self.launch.assert_not_called()

    def test_catalog_bounds_and_no_partial_success(self):
        self.assertFalse(self.request('list-verified', dict(complete=True, backupIds=[])).ids)
        ids = [f'20261104T100203Z-{index:016x}' for index in range(17)]
        self.assertEqual(len(self.request('list-verified', dict(complete=True, backupIds=ids[:16])).ids), 16)
        for value in (dict(LIST, complete=1), dict(LIST, complete=False), dict(LIST, backupIds=ids),
                      dict(LIST, backupIds=[BACKUP, BACKUP]), dict(LIST, backupIds=[BACKUP, 'bad']),
                      dict(LIST, other='hidden-fixture'), b'{"complete":false,"complete":true,"backupIds":[]}',
                      b' '*(catalog.targets.LIMIT+1), b'{}{}', b'not-json'):
            with self.subTest(kind=type(value)), self.assertRaisesRegex(wizard.Rejected, 'CATALOG_INVALID'):
                self.request('list-verified', value)

    def test_reject_foreign_versions_and_missing_proof(self):
        for change in (dict(backupId=OTHER), dict(state='READY'), dict(payloadBytes=True), dict(objectCount=-1),
                       dict(databases=[]), dict(databases=METADATA['databases']*2), dict(manifestVersion=''),
                       dict(startedAt='2030-01-01T00:00:00Z'), dict(manifestSha256='broken')):
            with self.subTest(change=change), self.assertRaises(wizard.Rejected):
                self.request('inspect-backup', METADATA | change)
        current = self.request('inspect-backup', METADATA).snapshot
        for change in (dict(payloadsVerified=False), dict(payloadsVerified=1), dict(lock=dict(state='UNKNOWN')),
                       dict(lock=dict(state='ABSENT')), dict(backup=dict(METADATA, manifestVersion='changed'))):
            with self.subTest(change=change), self.assertRaises(wizard.Rejected):
                self.request('inspect-verification', READBACK | change, current)
        for state in ('ACTIVE', 'EXPIRED'):
            lock = dict(state=state, operation='verify', snapshotSha256=TARGET, expiresAt=WHEN)
            result = self.request('inspect-verification', dict(READBACK, lock=lock), current)
            self.assertIn(catalog.LOCKS[state], result.message)
        for change in (dict(approvalId='another'), dict(restoreId='another'), dict(targetSetSha256=REVISION),
                       dict(requestSha256=REVISION), dict(databaseCount=True), dict(objectCount=1),
                       dict(backup=dict(METADATA, manifestSha256=REVISION))):
            with self.subTest(change=change), self.assertRaises(wizard.Rejected):
                self.request('inspect-restore-drill', DRILL | change, current)
        self.launch.reset_mock()
        with patch.dict(self.fields, restore_id=''), self.assertRaisesRegex(wizard.Rejected, 'CATALOG_DRILL'):
            self.request('inspect-restore-drill', DRILL, current)
        with patch.dict(self.fields, prefix='other'), self.assertRaisesRegex(wizard.Rejected, 'CATALOG_CHANGED'):
            self.request('inspect-verification', READBACK, current)
        self.launch.assert_not_called()

    def test_denial_timeout_and_cancel_never_publish_a_result(self):
        self.process.returncode = 1
        with self.assertRaisesRegex(wizard.Rejected, 'CATALOG_READ'):
            self.request('list-verified', LIST)
        self.process.returncode = 0
        with patch.object(catalog.time, 'monotonic', side_effect=[0, 61]), self.assertRaisesRegex(
                wizard.Rejected, 'CATALOG_TIMEOUT'):
            self.request('list-verified', LIST)
        self.process.kill.assert_called_once()

        def during_read(timeout=None):
            if timeout is not None:
                self.cancelled.set()
                raise subprocess.TimeoutExpired('fixture', timeout)
            return b'', None

        self.process.communicate.side_effect = during_read
        with self.assertRaisesRegex(wizard.Rejected, 'CATALOG_CANCELLED'):
            self.request('list-verified', LIST)
        self.assertEqual(self.process.kill.call_count, 2)
        self.build.side_effect = lambda _: self.cancelled.set()
        self.launch.reset_mock()
        with self.assertRaisesRegex(wizard.Rejected, 'CATALOG_CANCELLED'):
            self.request('list-verified', LIST)
        self.launch.assert_not_called()

    def test_hidden_window_selects_only_reviewed_id_and_clears_errors(self):
        import test_portable_desktop as desktop_tests

        def loop(root, children, ttk, filedialog, messagebox):
            root.update()
            tabs = next(item for item in children(root) if isinstance(item, ttk.Notebook))
            target = next(item for item in tabs.winfo_children() if tabs.tab(item, 'text') == 'Цели пробы')
            tabs.select(target)
            root.update()
            old_close = root.protocol('WM_DELETE_WINDOW')
            transfer = next(item for item in target.winfo_children()
                            if isinstance(item, ttk.Entry) and item.grid_info()['row'] == 3)
            opener = next(item for item in children(target) if isinstance(item, ttk.Button)
                          and item.cget('text') == 'Копии в S3…')
            opener.invoke()
            root.update()
            page = next(item for item in root.winfo_children() if item.winfo_manager() == 'pack')
            controls = {item.cget('text'): item for item in children(page) if isinstance(item, ttk.Button)}
            entries = {item.grid_info()['row']: item for item in page.winfo_children() if isinstance(item, ttk.Entry)}
            find, inspect, verify, drill = (controls[label] for label in catalog.ACTIONS.values())
            use = controls['Перенести ID в цели пробы']

            def click(button, value):
                self.process.communicate.return_value = (json.dumps(value).encode(), None)
                self.assertNotIn('disabled', button.state())
                button.invoke()
                deadline = time.monotonic() + 4
                while 'disabled' in find.state() and time.monotonic() < deadline:
                    root.update()
                    time.sleep(0.01)
                self.assertNotIn('disabled', find.state())
                self.assertEqual(root.state(), 'withdrawn')

            def status():
                return ' '.join(str(item.cget('text')) for item in children(page) if isinstance(item, ttk.Label))

            with patch.object(filedialog, 'askopenfilename', return_value=str(self.file)):
                controls['Обзор…'].invoke()
            entries[3].insert(0, REVISION)
            self.assertIn('disabled', use.state())
            click(find, LIST)
            self.assertEqual(entries[4].cget('values'), (OTHER, BACKUP))
            entries[4].current(1)
            click(inspect, METADATA)
            self.assertIn(METADATA['manifestSha256'], status())
            self.assertNotIn('hidden-fixture', status())
            self.assertNotIn('disabled', use.state())
            self.launch.reset_mock()
            with patch.object(messagebox, 'askokcancel', side_effect=[False, True]):
                click(verify, READBACK)
                self.launch.assert_not_called()
                click(verify, READBACK)
                self.assertIn('точным версиям', status())
            for row, value in enumerate(('rehearsal', 'approval', TARGET), start=5):
                entries[row].insert(0, value)
            click(drill, DRILL)
            self.assertIn('совпала с планом', status())
            entries[5].insert('end', 'x')
            self.assertNotIn('совпала с планом', status())
            self.process.returncode = 1
            click(drill, DRILL)
            self.assertNotIn(METADATA['manifestSha256'], status())
            self.assertIn('disabled', use.state())
            self.assertEqual(transfer.get(), '')
            self.process.returncode = 0
            click(inspect, METADATA)
            entries[2].insert('end', '/other')
            self.assertIn('disabled', use.state())
            click(inspect, METADATA)
            use.invoke()
            root.update()
            self.assertEqual(root.protocol('WM_DELETE_WINDOW'), old_close)
            self.assertEqual(transfer.get(), BACKUP)
            self.assertEqual(root.state(), 'withdrawn')

        desktop_tests.RestoreTargetsDesktopTest.run_hidden(self, loop)
