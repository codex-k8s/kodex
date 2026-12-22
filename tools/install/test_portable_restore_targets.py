"""Проверка локальной сверки целей восстановления. Все имена и входные данные синтетические."""

from datetime import datetime, timedelta, timezone
import json
import os
from pathlib import Path
import stat
import subprocess
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

import portable_restore_targets as targets
import portable_wizard as wizard


DIGEST = 'sha256:' + 'c' * 64
BACKUP = '20261211T102030Z-' + 'e' * 16


def instant(seconds):
    return (datetime.now(timezone.utc) + timedelta(seconds=seconds)).isoformat()


def input_file(path, data):
    if path.exists():
        path.unlink()
    path.write_text(data if isinstance(data, str) else json.dumps(data))
    path.chmod(0o400)


def specification():
    def database(name, database):
        return dict(name=name, host='postgres.test', port=5432, adminDatabase='postgres', database=database,
                    user='restore', password='synthetic-testing-only', tlsMode='verify-full',
                    tlsServerName='postgres.test', caFile='/synthetic/ca.pem')
    return dict(schemaVersion=1, databases=[
        database('control-plane', 'restore_control'), database('authority', 'restore_authority'),
    ], objectStore=dict(name='restore', endpoint='https://s3.test', region='test', bucket='restore',
                        accessKeyId='synthetic-identity', secretAccessKey='synthetic-testing-only'))


class Fixture(unittest.TestCase):
    def setUp(self):
        output = TemporaryDirectory()
        self.addCleanup(output.cleanup)
        self.directory = Path(output.name).resolve()
        self.path = self.directory / 'targets.json'
        self.approval = self.directory / 'approval.json'
        self.fields = dict(targets_file=str(self.path), targets_environment='production',
                           targets_directory=str(self.directory))
        self.pins = dict(backupId=BACKUP, approvalId='owner-test', restoreId='drill-test')
        input_file(self.path, specification())

    def bind(self, **overrides):
        data = dict(schemaVersion=1, targetSetSha256=DIGEST, expiresAt=instant(300), **self.pins)
        data.update(overrides)
        input_file(self.approval, data)
        self.fields.update(targets_approval=str(self.approval), targets_backup_id=BACKUP,
                           targets_approval_id='owner-test', targets_restore_id='drill-test')
        return data


class DiagnosticsTest(Fixture):
    def setUp(self):
        super().setUp()
        controller = patch.object(targets, 'fingerprint', return_value=DIGEST)
        self.fingerprint = controller.start()
        self.addCleanup(controller.stop)

    def test_digest_only_without_cluster_or_approval(self):
        with patch.object(wizard, 'sealed_connection') as connection:
            review, _ = targets.execute('targets-check', self.fields)
        self.fingerprint.assert_called_once_with('production', self.path)
        connection.assert_not_called()
        self.assertIn('не выполнялось', review.summary)
        self.assertNotIn('compared', review.diagnostic())
        self.assertFalse(review.diagnostic()['restoreExecuted'])
        self.assertFalse(review.diagnostic()['approvalIssued'])
        self.assertFalse(review.diagnostic()['remoteStateChecked'])

    def test_approval_report_without_credentials_and_matching_readback_after_restart(self):
        self.bind()
        initial, _ = targets.execute('targets-check', self.fields)
        saved, note = targets.execute('targets-save', self.fields, initial)
        self.assertIn('перечитан', note)
        report, = self.directory.glob('restore-check-*/report.json')
        self.assertEqual(stat.S_IMODE(report.stat().st_mode), 0o600)
        self.assertEqual(stat.S_IMODE(report.parent.stat().st_mode), 0o700)
        content = report.read_text()
        self.assertEqual(json.loads(content)['compared']['backupId'], BACKUP)
        self.assertEqual(json.loads(content)['targetSetSha256'], DIGEST)
        for hidden in ('postgres.test', 'synthetic-identity', 'synthetic-testing-only', 's3.test', str(self.directory)):
            self.assertNotIn(hidden, content + saved.summary + repr(saved) + note)
        self.fields['targets_report'] = str(report)
        repeated, _ = targets.execute('targets-readback', self.fields)
        self.assertEqual(saved, repeated)
        targets.execute('targets-save', self.fields, repeated)
        self.assertEqual(len(list(self.directory.glob('restore-check-*/report.json'))), 2)
        self.assertEqual(report.read_text(), content)
        report.write_text(content.replace('"restoreExecuted": false', '"restoreExecuted": true'))
        with self.assertRaisesRegex(wizard.Rejected, 'TARGETS_REPORT'):
            targets.execute('targets-readback', self.fields)

    def test_expected_pins_must_be_independent_and_match_exactly(self):
        self.bind()
        for key in ('targets_approval', 'targets_backup_id', 'targets_restore_id', 'targets_approval_id'):
            with self.subTest(key=key), self.assertRaisesRegex(wizard.Rejected, 'TARGETS_IDENTITY'):
                targets.check(dict(self.fields, **{key: ''}))
        self.fingerprint.assert_not_called()
        for change in (dict(backupId=BACKUP[:-1] + 'f'), dict(restoreId='other'), dict(approvalId='other'),
                       dict(targetSetSha256='sha256:' + 'e' * 64), dict(schemaVersion=True), dict(extra=True)):
            self.bind(**change)
            with self.subTest(change=change), self.assertRaisesRegex(wizard.Rejected, 'TARGETS_APPROVAL'):
                targets.check(self.fields)
        valid = self.bind()
        input_file(self.approval, '{"schemaVersion":1,' + json.dumps(valid)[1:])
        with self.assertRaisesRegex(wizard.Rejected, 'TARGETS_APPROVAL'):
            targets.check(self.fields)

    def test_expiry_now_and_in_the_future(self):
        for value in (instant(-30), instant(86460), '2034-01-01', 'bad', '2020-03-01T10:00:00+00:60'):
            self.bind(expiresAt=value)
            with self.subTest(value=value), self.assertRaisesRegex(wizard.Rejected, 'TARGETS_EXPIRY'):
                targets.check(self.fields)
        self.bind(expiresAt='2030-01-01T00:00:00.123456789Z')
        expiry = targets.timestamp('2030-01-01T00:00:00.123456789Z', 'invalid')
        with patch.object(targets.time, 'time_ns', return_value=expiry - 86400 * 10**9):
            review = targets.check(self.fields)
        for now in (expiry, expiry - 86400 * 10**9 - 1):
            with patch.object(targets.time, 'time_ns', return_value=now), self.assertRaisesRegex(
                    wizard.Rejected, 'TARGETS_EXPIRY'):
                targets.execute('targets-save', self.fields, review)
        self.assertFalse(list(self.directory.glob('restore-check-*')))

    def test_file_boundaries_stop_before_running_controller(self):
        def refused():
            with self.assertRaisesRegex(wizard.Rejected, 'TARGETS_FILE'):
                targets.check(self.fields)
        self.directory.chmod(0o755)
        refused()
        self.directory.chmod(0o700)
        for mode in (0o600, 0o444, 0o440, 0o777):
            self.path.chmod(mode)
            refused()
        self.path.chmod(0o400)
        os.link(self.path, self.directory / 'link')
        refused()
        self.path.unlink()
        self.path.symlink_to(self.directory / 'link')
        refused()
        self.path.unlink()
        os.mkfifo(self.path, 0o400)
        refused()
        self.path.unlink()
        for data in ('', 'x' * (targets.LIMIT + 1)):
            input_file(self.path, data)
            refused()
        self.fingerprint.assert_not_called()

    def test_configuration_replacement_during_or_after_review_blocks_save(self):
        review = targets.check(self.fields)
        self.bind()
        with self.assertRaisesRegex(wizard.Rejected, 'TARGETS_CHANGED'):
            targets.execute('targets-save', self.fields, review)
        review = targets.check(self.fields)
        self.bind()
        with self.assertRaisesRegex(wizard.Rejected, 'TARGETS_CHANGED'):
            targets.execute('targets-save', self.fields, review)

        def replace_file(*_):
            input_file(self.path, specification())
            return DIGEST

        self.fingerprint.side_effect = replace_file
        with self.assertRaisesRegex(wizard.Rejected, 'TARGETS_CHANGED'):
            targets.check(self.fields)
        self.assertFalse(list(self.directory.glob('restore-check-*')))

    def test_failure_does_not_create_report_or_dispatch_restore_operations(self):
        for action in ('restore-drill', 'cleanup-restore-drill', 'preflight-restore', ''):
            with self.assertRaisesRegex(wizard.Rejected, 'UNKNOWN_OPERATION'):
                targets.execute(action, self.fields)
        with self.assertRaisesRegex(wizard.Rejected, 'TARGETS_CHANGED'):
            targets.execute('targets-save', self.fields)
        with self.assertRaisesRegex(wizard.Rejected, 'TARGETS_REJECTED'):
            targets.check(dict(self.fields, targets_environment='invalid'))
        self.fingerprint.assert_not_called()


class ControllerBoundaryTest(Fixture):
    def test_exact_command_and_closed_diagnostics(self):
        for value in (b'{}', b'{"targetSetSha256":"invalid"}',
                      json.dumps(dict(targetSetSha256=DIGEST, extra='do-not-show')).encode(),
                      b'{"targetSetSha256":"one","targetSetSha256":"two"}', b'x' * 129):
            with patch.object(targets, 'build_controller'), patch.object(
                    subprocess, 'run', return_value=subprocess.CompletedProcess([], 0, stdout=value)) as command:
                with self.assertRaisesRegex(wizard.Rejected, '^TARGETS_REJECTED$'):
                    targets.check(self.fields)
                self.assertEqual(command.call_args.args[0][1:], ['fingerprint-targets'])
                self.assertEqual(command.call_args.kwargs['env'], {
                    'DEPLOYMENT_ENVIRONMENT': 'production', 'BACKUP_CONTROLLER_RESTORE_TARGETS_FILE': str(self.path)})
                self.assertEqual(command.call_args.kwargs['stderr'], subprocess.DEVNULL)
        with patch.object(subprocess, 'run', side_effect=subprocess.TimeoutExpired('do-not-show', 1)) as command:
            with self.assertRaisesRegex(wizard.Rejected, '^TARGETS_BUILD$'):
                targets.check(self.fields)
            self.assertEqual(command.call_args.kwargs['env']['GOPROXY'], 'off')
            self.assertNotIn('BACKUP_CONTROLLER_RESTORE_TARGETS_FILE', command.call_args.kwargs['env'])


class LocalControllerParityTest(Fixture):
    """Отдельный прогон требует Go и его заполненного локального кеша без доступа к сети."""

    def test_fingerprint_matches_real_controller_and_rejects_admin_database(self):
        executable = self.directory / 'backup-controller'
        targets.build_controller(executable)
        result = subprocess.run(
            [str(executable), 'fingerprint-targets'], check=True, capture_output=True, timeout=15,
            env={'DEPLOYMENT_ENVIRONMENT': 'production', 'BACKUP_CONTROLLER_RESTORE_TARGETS_FILE': str(self.path)},
        )
        expected = json.loads(result.stdout)['targetSetSha256']
        self.bind(targetSetSha256=expected)
        # Повторно используем только что собранный бинарный файл для нескольких входов.
        with patch.object(targets, 'build_controller', side_effect=lambda path: os.link(executable, path)):
            review, _ = targets.execute('targets-check', self.fields)
            self.assertEqual(review.digest, expected)
            spec = specification()
            spec['databases'].reverse()
            spec['databases'][0]['password'] = 'another-synthetic-value'
            input_file(self.path, spec)
            self.assertEqual(targets.check(self.fields).digest, expected)
            spec['databases'][0]['database'] = 'another_name'
            input_file(self.path, spec)
            with self.assertRaisesRegex(wizard.Rejected, 'TARGETS_APPROVAL'):
                targets.check(self.fields)
            spec['databases'][0]['database'] = 'postgres'
            input_file(self.path, spec)
            with self.assertRaisesRegex(wizard.Rejected, 'TARGETS_REJECTED'):
                targets.check(self.fields)
