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

        def sealed(config, *, static):
            self.assertTrue(static)
            return contextlib.nullcontext((config, {}))

        stack.enter_context(patch.object(wizard, 'sealed_connection', side_effect=sealed))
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

    def test_pinned_node_executable_missing_before_spawn(self):
        self.command.side_effect = FileNotFoundError()
        fields = dict(self.fields, backup_node='/trusted/node')
        with self.assertRaisesRegex(wizard.Rejected, '^BACKUP_NODE_REQUIRED$'):
            backup.execute('backup-create', fields, self.review)
        self.assertEqual(self.command.call_args.args[0][0], fields['backup_node'])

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

    def test_trial_requires_same_confirmed_file(self):
        def read_copy(stream):
            self.assertEqual(stream.read(), b'PGDMP1234')
            return '20261222000100'

        with patch.object(backup.portable_rehearsal, 'restore', side_effect=read_copy) as restore:
            review = backup.execute('backup-verify', self.fields, None)
            for wrong in [None, self.review, backup.Review('other', 'other', False, self.path)]:
                with self.assertRaises(wizard.Rejected):
                    backup.execute('backup-trial', self.fields, wrong)
            restore.assert_not_called()
            self.assertIn('20261222000100', backup.execute('backup-trial', self.fields, review).summary)
            restore.assert_called_once()
            self.command.assert_not_called()

    def test_trial_failure_removes_only_the_disposable_container(self):
        rehearsal = backup.portable_rehearsal
        with patch.object(
            rehearsal, 'docker', side_effect=[b'a' * 64, b'ready', b'', wizard.Rejected('failed'), b'']
        ) as run:
            with self.archive.open('rb') as stream, self.assertRaises(wizard.Rejected):
                rehearsal.restore(stream)
            start = run.call_args_list[0].args[0]
            self.assertTrue(
                {
                    '--network=none',
                    '--rm',
                    '--read-only',
                    '--cap-drop=ALL',
                    '--pull=never',
                    '--log-driver=none',
                    rehearsal.IMAGE,
                }.issubset(start)
            )
            self.assertNotIn(str(self.directory), str(start))
            self.assertEqual(run.call_args.args[0], ['rm', '-f', '-v', 'a' * 64])

    def test_rehearsal_pins_each_forward_migration_file(self):
        rehearsal = backup.portable_rehearsal
        migrations = wizard.ROOT / 'services/internal/control-plane/cmd/cli/migrations'
        versions = [version for version, _, _ in rehearsal.MIGRATIONS]
        self.assertEqual(versions, sorted(rehearsal.RESTORED)[1:])
        self.assertEqual(versions[-1], rehearsal.upgrade.CURRENT_IMAGE_SCHEMA)
        for version, name, digest in rehearsal.MIGRATIONS:
            with self.subTest(version=version, name=name):
                sql = migrations / f'{version}_{name}.sql'
                self.assertEqual(wizard.checksum(sql.read_bytes()), digest)

    def test_trial_requires_exact_restore_profile_and_unchanged_counts(self):
        rehearsal = backup.portable_rehearsal

        def proof(version, **changes):
            value = dict(
                database='control_plane',
                readOnly='on',
                serverVersionNum=180003,
                gooseVersion=version,
                historySHA256=rehearsal.upgrade.EXACT_CATALOG_PROOFS[version][0],
                catalogSHA256=rehearsal.RESTORED[version],
                publicSequenceSafe=True,
            )
            return json.dumps(value | changes).encode()

        versions = [
            20261218000200, 20261222000100, 20261222000200, 20261222000300,
            20261222000400, 20261222000500, 20261222000600, 20261222000700, 20261223000100, 20261224000100, 20261224000200,
            20261228000100, 20261228000200, 20261228000250, 20261228000300, 20261228000400, 20261229000100, 20261229000200, 20261230000100, 20261230000200, 20261230000300, 20261230000400, 20261230000500, 20261230000600, 20261230000700, 20261230000800, 20261230000900, 20261230001000, 20261230001100, 20261230001200,
        ]
        old, private, *_, predecessor, new = versions
        for changes in [
            dict(publicSequenceSafe=1),
            dict(historySHA256=''),
            dict(catalogSHA256=''),
            dict(readOnly='off'),
        ]:
            with self.assertRaises(wizard.Rejected):
                rehearsal.check(proof(old, **changes))
        with patch.object(rehearsal, 'docker', return_value=proof(new)) as query:
            self.assertEqual(rehearsal.trial(query), str(new))
            query.assert_called_once()
        def migrated(version):
            return proof(version, catalogSHA256=rehearsal.MIGRATED[version])

        # После миграции без изменения порядка объектов оба каталога могут совпадать.
        for source, version in zip(versions, versions[1:]):
            if rehearsal.MIGRATED[version] == rehearsal.RESTORED[version]:
                self.assertEqual(rehearsal.check(migrated(version)), version)
                self.assertEqual(rehearsal.check(proof(version), restored_from=source), version)
            else:
                with self.assertRaises(wizard.Rejected):
                    rehearsal.check(migrated(version))
                with self.assertRaises(wizard.Rejected):
                    rehearsal.check(proof(version), restored_from=source)
            with self.assertRaises(wizard.Rejected):
                rehearsal.check(proof(version, catalogSHA256='0' * 64), restored_from=source)
        counts = b'1|2|3\n'
        for i in range(len(versions) - 1):
            sequence = versions[i:]
            start = sequence[0]
            answers = [proof(start), counts]
            for target in sequence[1:]:
                catalog = migrated(target)
                if start < 20261230001100 and target == 20261230001200:
                    catalog = proof(target, catalogSHA256='34ab6178022f81510a743ac1dc390ec041a696bc7a00169d85b8f44b55f7ee4c')
                answers.extend([b'', catalog, counts])
            with patch.object(rehearsal, 'docker', side_effect=answers) as query:
                self.assertEqual(rehearsal.trial(query), ' → '.join(map(str, sequence)))
        # Нельзя подменять итог многошаговой пробы каталогом от соседнего перехода.
        for start, wrong in (
            (20261230000600, migrated(20261230001200)),
            (20261230001100, proof(20261230001200, catalogSHA256=rehearsal.AFTER_GIT_TRANSFER[20261230001200])),
        ):
            with self.subTest(start=start), self.assertRaises(wizard.Rejected):
                rehearsal.check(wrong, restored_from=start)
        with self.assertRaises(wizard.Rejected):
            rehearsal.check(proof(private, catalogSHA256='08bffdf824b061874208c1bf40f67b65c79b097eb3ba4bc1482515fa43f2fbf0'))
        with patch.object(
            rehearsal, 'docker', side_effect=[proof(predecessor), b'1|2|3\n', b'', migrated(new), b'1|2|4\n']
        ) as query:
            with self.assertRaises(wizard.Rejected):
                rehearsal.trial(query)
        # Отсутствие эталона блокирует пробу до отправки DDL даже для одной миграции.
        answers = [proof(predecessor), counts]
        for missing in (predecessor, new):
            with self.subTest(missing=missing), patch.dict(rehearsal.upgrade.EXACT_CATALOG_PROOFS):
                del rehearsal.upgrade.EXACT_CATALOG_PROOFS[missing]
                with patch.object(rehearsal, 'docker', side_effect=answers) as query:
                    with self.assertRaises(wizard.Rejected):
                        rehearsal.trial(query)
                    self.assertLessEqual(query.call_count, 2)
        changed = (*rehearsal.MIGRATIONS[:-1], (new, rehearsal.MIGRATIONS[-1][1], '0' * 64))
        with patch.object(rehearsal, 'MIGRATIONS', changed), patch.object(
            rehearsal, 'docker', side_effect=[proof(predecessor), counts]
        ) as query:
            with self.assertRaises(wizard.Rejected):
                rehearsal.trial(query)
            self.assertEqual(query.call_count, 2)
