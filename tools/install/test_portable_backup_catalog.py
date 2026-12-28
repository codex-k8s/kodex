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
        self.assertEqual(set(catalog.ACTIONS), {'list-verified', 'inspect-candidate', 'verify-reviewed', 'inspect-backup', 'inspect-verification',
                                               'inspect-restore-drill', 'preflight-restore',
                                               'inspect-restore-targets', 'inspect-restore-cleanup'})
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

    def test_reviewed_verification_rejects_mismatch_and_unconfirmed_output(self):
        proposal = dict(METADATA, state='REVIEW_REQUIRED')
        planned = self.request('inspect-candidate', proposal).snapshot
        self.assertFalse(planned.verified)
        with patch.object(catalog.subprocess, 'run') as command:
            for action, reply, previous in (
                    ('inspect-backup', proposal, None), ('inspect-candidate', METADATA, None),
                    ('inspect-verification', READBACK, planned), ('inspect-restore-drill', DRILL, planned),
                    ('verify-reviewed', proposal, None), ('verify-reviewed', dict(proposal, manifestVersion='new'), planned)):
                with self.subTest(action=action), self.assertRaises(wizard.Rejected):
                    self.request(action, reply, previous)
            command.assert_not_called()
            for receipt in (None, dict(METADATA, manifestVersion='new'), METADATA):
                command.reset_mock()
                command.side_effect = subprocess.TimeoutExpired('fixture', 5) if receipt is None else None
                self.process.communicate.side_effect = [(json.dumps(payload).encode(), None) for payload in (proposal, receipt)]
                if receipt != METADATA:
                    with self.assertRaisesRegex(wizard.Rejected, 'VERIFY_UNCERTAIN'):
                        self.request('verify-reviewed', proposal, planned)
                else:
                    result = self.request('verify-reviewed', proposal, planned)
                    self.assertTrue(result.snapshot.verified)
                    self.assertEqual(result.snapshot.metadata, planned.metadata)
                    self.assertEqual(self.launch.call_args.args[0][-1], 'inspect-backup')
                command.assert_called_once()
                self.assertEqual(command.call_args.args[0][-1], 'verify-reviewed')
                self.assertEqual(command.call_args.kwargs['env']['BACKUP_CONTROLLER_REVIEWED_MANIFEST_SHA256'], planned.pin)
                self.assertNotIn('BACKUP_CONTROLLER_REVIEWED_MANIFEST_SHA256', self.launch.call_args.kwargs['env'])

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

    def stage_files(self):
        target = self.file.with_name('targets.json')
        target.write_bytes(b'local-fixture')
        target.chmod(0o400)
        proof = self.file.with_name('approval.json')
        proof.write_text(json.dumps(dict(schemaVersion=1, backupId=BACKUP, approvalId='approval',
                                         restoreId='rehearsal', targetSetSha256=TARGET, expiresAt=WHEN)))
        proof.chmod(0o400)
        self.fields.update(environment='staging', targets_file=str(target), targets_approval=str(proof))
        self.enterContext(patch.object(catalog.targets, 'fingerprint', return_value=TARGET))
        return target, proof

    def test_empty_targets_are_separate_from_a_completed_restore(self):
        reply = dict(state='EMPTY_TARGETS_READY')
        with self.assertRaisesRegex(wizard.Rejected, 'CATALOG_TARGET'):
            self.request('preflight-restore', reply)
        target, _ = self.stage_files()
        self.fields.update(backup_id='', restore_id='', targets_approval='')
        self.assertIn('папка S3 пуста', self.request('preflight-restore', reply).message)
        env = self.launch.call_args.kwargs['env']
        self.assertEqual(env['BACKUP_CONTROLLER_RESTORE_TARGETS_FILE'], str(target))
        self.assertNotIn('BACKUP_CONTROLLER_RESTORE_APPROVAL_FILE', env)
        self.assertNotIn('BACKUP_CONTROLLER_BACKUP_ID', env)
        with self.assertRaisesRegex(wizard.Rejected, 'CATALOG_INVALID'):
            self.request('preflight-restore', dict(reply, extra='unknown'))
        self.fields.update(target=REVISION)
        self.launch.reset_mock()
        with self.assertRaisesRegex(wizard.Rejected, 'CATALOG_TARGET'):
            self.request('preflight-restore', reply)
        self.launch.assert_not_called()

    def test_exact_restore_receipt_and_historical_inspection_without_cleanup(self):
        target, proof = self.stage_files()
        current = self.request('inspect-backup', METADATA).snapshot
        for action, state, count in [('inspect-restore-targets', 'RESTORED_CONTENT_PRESENT', 2),
                                     ('inspect-restore-cleanup', 'REMAINING', 1),
                                     ('inspect-restore-cleanup', 'EMPTY', 0)]:
            reply = dict(operation=action, state=state, remainingObjects=count)
            self.launch.reset_mock()
            self.process.communicate.side_effect = [(json.dumps(v).encode(), None) for v in (DRILL, reply)]
            result = self.request(action, reply, current)
            self.assertEqual(result.snapshot, current)
            self.assertIn(str(count), result.message)
            self.assertEqual([call.args[0][-1] for call in self.launch.call_args_list],
                             ['inspect-restore-drill', action])
            env = self.launch.call_args.kwargs['env']
            self.assertEqual(env['BACKUP_CONTROLLER_RESTORE_TARGETS_FILE'], str(target))
            self.assertEqual(env['BACKUP_CONTROLLER_RESTORE_APPROVAL_FILE'], str(proof))
            for invalid in [dict(reply, remainingObjects=True), dict(reply, remainingObjects=3),
                            dict(reply, operation='cleanup-restore-drill'), dict(reply, remainingObjects=-1),
                            dict(reply, remainingObjects=0 if count else 1)]:
                with self.assertRaises(wizard.Rejected):
                    catalog.target_result(action, invalid, current)

    def test_readback_rejects_changed_pins_and_missing_or_replaced_inputs(self):
        target, _ = self.stage_files()
        current = self.request('inspect-backup', METADATA).snapshot
        self.launch.reset_mock()
        self.fields['approval_id'] = 'another'
        with self.assertRaisesRegex(wizard.Rejected, 'TARGETS_APPROVAL'):
            self.request('inspect-restore-cleanup', DRILL, current)
        self.launch.assert_not_called()
        self.fields['approval_id'] = 'approval'
        with self.assertRaisesRegex(wizard.Rejected, 'CATALOG_CHANGED'):
            self.request('inspect-restore-cleanup', dict(DRILL, backup=dict(METADATA, manifestVersion='new')), current)
        self.assertEqual(self.launch.call_count, 1)
        self.launch.reset_mock()
        self.build.side_effect = lambda _: target.chmod(0o600)
        with self.assertRaisesRegex(wizard.Rejected, 'TARGETS_CHANGED'):
            self.request('preflight-restore', dict(state='EMPTY_TARGETS_READY'))
        self.launch.assert_not_called()

    def review_cleanup(self, remaining=1):
        self.stage_files()
        current = self.request('inspect-backup', METADATA).snapshot
        reply = dict(operation='inspect-restore-cleanup', state='REMAINING' if remaining else 'EMPTY',
                     remainingObjects=remaining)
        self.process.communicate.side_effect = [(json.dumps(v).encode(), None) for v in (DRILL, reply)]
        return self.request('inspect-restore-cleanup', reply, current).cleanup

    def test_empty_or_historical_target_never_offers_deletion(self):
        self.assertIsNone(self.review_cleanup())

    def test_expired_proof_allows_read_only(self):
        with patch.object(catalog.targets.time, 'time_ns', return_value=catalog.targets.timestamp(WHEN, 'time')):
            self.assertIsNone(self.review_cleanup())

    def test_cleanup_rechecks_fresh_proof_and_requires_independent_empty_read(self):
        now = catalog.targets.timestamp(WHEN, 'time') - 60 * 10**9
        with patch.object(catalog.targets.time, 'time_ns', return_value=now) as clock:
            approved = self.review_cleanup()
            self.assertEqual(approved.remaining, 1)
            latest = dict(operation='inspect-restore-cleanup', state='REMAINING', remainingObjects=1)
            absent = dict(operation='inspect-restore-cleanup', state='EMPTY', remainingObjects=0)
            done = dict(operation='cleanup-restore-drill', state='EMPTY', remainingObjects=0)
            def replies(*items):
                self.process.communicate.side_effect = [(json.dumps(v).encode(), None) for v in items]
                self.launch.reset_mock()
            with patch.object(catalog.subprocess, 'run') as command:
                command.return_value.stdout = json.dumps(done).encode()
                replies(DRILL, absent)
                with self.assertRaisesRegex(wizard.Rejected, 'CLEANUP_CHANGED'):
                    catalog.clean_drill(self.fields, approved)
                command.assert_not_called()
                replies(DRILL, latest, absent)
                result = catalog.clean_drill(self.fields, approved)
                self.assertIn('Очистка подтверждена', result.message)
                self.assertIsNone(result.cleanup)
                self.assertEqual(command.call_count, 1)
                self.assertEqual(command.call_args.args[0][-1], 'cleanup-restore-drill')
                self.assertEqual(command.call_args.kwargs['env']['BACKUP_CONTROLLER_RESTORE_APPROVAL_FILE'],
                                 self.fields['targets_approval'])
                self.assertEqual([call.args[0][-1] for call in self.launch.call_args_list],
                                 ['inspect-restore-drill', 'inspect-restore-cleanup', 'inspect-restore-cleanup'])
                replies(DRILL, latest, latest)
                with self.assertRaisesRegex(wizard.Rejected, 'CLEANUP_UNCERTAIN'):
                    catalog.clean_drill(self.fields, approved)
                self.assertEqual(command.call_count, 2)
                replies(DRILL, latest)
                command.side_effect = subprocess.TimeoutExpired('controller', 90)
                with self.assertRaisesRegex(wizard.Rejected, 'CLEANUP_UNCERTAIN'):
                    catalog.clean_drill(self.fields, approved)
                self.assertEqual(command.call_count, 3)
                clock.return_value += 61 * 10**9
                with self.assertRaisesRegex(wizard.Rejected, 'TARGETS_EXPIRY'):
                    catalog.clean_drill(self.fields, approved)
                self.assertEqual(command.call_count, 3)

    def test_staging_window_requires_confirmation_before_connection(self):
        import test_portable_desktop as desktop_tests
        self.stage_files()

        def loop(root, children, ttk, filedialog, messagebox):
            import tkinter as tk
            parent = next(item for item in root.winfo_children() if item.winfo_manager() == 'pack')
            fields = {key: tk.StringVar(value=self.fields.get(key, '')) for key in
                      ('targets_file', 'targets_approval', 'targets_backup_id', 'targets_restore_id', 'targets_approval_id')}
            catalog.open_catalog(root, parent, 'staging', fields)
            root.update()
            page = next(item for item in root.winfo_children() if item.winfo_manager() == 'pack')
            entries = {item.grid_info()['row']: item for item in page.winfo_children() if isinstance(item, ttk.Entry)}
            controls = {item.cget('text'): item for item in children(page) if isinstance(item, ttk.Button)}
            self.assertIn('disabled', controls['Проверить остаток'].state())
            for row, value in [(1,str(self.file)), (3,REVISION), (7,TARGET)]:
                entries[row].insert(0, value)
            button = controls['Проверить пустоту целей']
            with patch.object(messagebox, 'askokcancel', side_effect=[False, True]) as confirm:
                button.invoke()
                self.assertEqual(confirm.call_args.kwargs['default'], 'cancel')
                self.launch.assert_not_called()
                self.process.communicate.return_value = (b'{"state":"EMPTY_TARGETS_READY"}', None)
                button.invoke()
                deadline = time.monotonic() + 4
                while 'disabled' in button.state() and time.monotonic() < deadline:
                    root.update()
                    time.sleep(0.01)
            self.assertEqual(self.launch.call_args.args[0][-1], 'preflight-restore')
            self.assertTrue(any('папка S3 пуста' in str(item.cget('text')) for item in children(page)
                                if isinstance(item, ttk.Label)))
            controls['Назад'].invoke()

        desktop_tests.RestoreTargetsDesktopTest.run_hidden(self, loop)

    def test_staging_cleanup_requires_explicit_confirmation_and_clears_plan(self):
        import test_portable_desktop as desktop_tests
        self.stage_files()

        def loop(root, children, ttk, filedialog, messagebox):
            import tkinter as tk
            parent = next(item for item in root.winfo_children() if item.winfo_manager() == 'pack')
            fields = {key: tk.StringVar(value=self.fields.get(key, '')) for key in
                      ('targets_file', 'targets_approval', 'targets_backup_id', 'targets_restore_id', 'targets_approval_id')}
            catalog.open_catalog(root, parent, 'staging', fields)
            root.update()
            page = next(item for item in root.winfo_children() if item.winfo_manager() == 'pack')
            entries = {item.grid_info()['row']: item for item in page.winfo_children() if isinstance(item, ttk.Entry)}
            controls = {item.cget('text'): item for item in children(page) if isinstance(item, ttk.Button)}
            cleanup = controls['Очистить объекты пробы…']
            self.assertIn('disabled', cleanup.state())
            for row, name in [(1,'file'), (3,'revision'), (4,'backup_id'), (5,'restore_id'), (6,'approval_id'), (7,'target')]:
                entries[row].insert(0, self.fields[name])

            def click(label):
                button = controls[label]
                self.assertNotIn('disabled', button.state())
                button.invoke()
                deadline = time.monotonic() + 5
                while 'disabled' in controls['Назад'].state() and time.monotonic() < deadline:
                    root.update()
                    time.sleep(0.01)
                self.assertNotIn('disabled', controls['Назад'].state())

            pending = dict(operation='inspect-restore-cleanup', state='REMAINING', remainingObjects=2)
            observed = dict(operation='inspect-restore-cleanup', state='EMPTY', remainingObjects=0)
            self.process.communicate.side_effect = [(json.dumps(v).encode(), None) for v in
                                                    (METADATA, DRILL, pending, DRILL, pending, observed)]
            now = catalog.targets.timestamp(WHEN, 'time') - 60 * 10**9
            with patch.object(catalog.targets.time, 'time_ns', return_value=now), \
                    patch.object(messagebox, 'askokcancel', side_effect=[True, False, True]) as confirm, \
                    patch.object(catalog.subprocess, 'run') as command:
                command.return_value.stdout = json.dumps(dict(observed, operation='cleanup-restore-drill')).encode()
                click('Открыть копию')
                self.assertIn('disabled', cleanup.state())
                click('Проверить остаток')
                click('Очистить объекты пробы…')
                command.assert_not_called()
                self.assertEqual(confirm.call_args.kwargs['default'], 'cancel')
                self.assertIn(TARGET, confirm.call_args.args[1])
                click('Очистить объекты пробы…')
                self.assertEqual(command.call_count, 1)
                self.assertIn('disabled', cleanup.state())
                self.assertTrue(any('Очистка подтверждена' in str(item.cget('text')) for item in children(page)
                                    if isinstance(item, ttk.Label)))
            controls['Назад'].invoke()

        desktop_tests.RestoreTargetsDesktopTest.run_hidden(self, loop)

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
            find, inspect, verify, drill = (controls[catalog.ACTIONS[key]] for key in
                                            ('list-verified', 'inspect-backup', 'inspect-verification', 'inspect-restore-drill'))
            self.assertTrue({catalog.ACTIONS[key] for key in catalog.TARGET_READS}.isdisjoint(controls))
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
            prepare = controls[catalog.ACTIONS['inspect-candidate']]
            apply = controls[catalog.ACTIONS['verify-reviewed']]
            self.assertIn('disabled', apply.state())
            click(prepare, dict(METADATA, state='REVIEW_REQUIRED'))
            self.assertIn('Только манифест', status())
            self.assertNotIn('disabled', apply.state())
            for blocked in (use, drill, verify):
                self.assertIn('disabled', blocked.state())
            with patch.object(messagebox, 'askokcancel', return_value=False) as confirm, patch.object(catalog, 'verify_reviewed') as verify_write:
                apply.invoke()
                confirm.assert_called_once()
                verify_write.assert_not_called()
            click(inspect, METADATA)
            self.assertIn('disabled', apply.state())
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
