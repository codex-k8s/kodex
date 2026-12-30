"""Получение выпуска через настоящий CLI на искусственном подписанном комплекте без сети."""

from argparse import Namespace
import importlib.util
import json
import os
from pathlib import Path
import shlex
import shutil
import stat
import subprocess
import tempfile
import time
import unittest
from unittest.mock import patch

import portable_release_acquisition as release
import portable_release_discovery as discovery
import portable_upgrade_delivery as delivery
import portable_wizard as wizard
import test_bootstrap_upgrade as bootstrap
import test_verified_installed_release as publisher


TAG = 'v0.1.0-prealpha.7'


class SignedFixture:
    """Сетевые ответы и издатель принадлежат только тесту. Команда и валидатор — из поставки."""

    def __init__(self, case, tag=TAG):
        example = publisher.VerifiedInstalledReleaseTest()
        case.addCleanup(example.doCleanups)
        example.setUp()
        example.signed(tag)
        self.example = example
        self.root = example.root
        self.output = self.root / 'destination'
        self.output.mkdir(mode=0o700)
        self.assets = example.assets
        self.assets.chmod(0o700)
        for file in self.assets.iterdir():
            file.chmod(0o600)
        self.serve(tag, publisher.SOURCE)
        self.node = self.root / 'node'
        launch = shlex.join([shutil.which('node'), '--import', str(self.root / 'offline.mjs')])
        issuer = shlex.join(['--public-key', str(example.public), '--signer-sha256', example.signer])
        self.node.write_text(f'#!/bin/sh\nexec {launch} "$@" {issuer}\n')
        self.node.chmod(0o700)
        case.enterContext(patch.dict(os.environ, PATH=str(self.root) + os.pathsep + os.environ['PATH']))

    def serve(self, tag, revision):
        self.tag = tag
        self.fields = dict(release_tag=tag, release_output=str(self.output), release_bundle='')
        self.git = self.root / 'git'
        self.git.write_text(f"#!/bin/sh\nprintf '%s\\trefs/tags/%s\\n' {revision} {tag}\n")
        self.git.chmod(0o700)
        shim = self.root / 'offline.mjs'
        shim.write_text("""
import { readFileSync } from 'node:fs';
globalThis.fetch = async (url) => {
  const name = url.pathname.split('/').pop();
  if (url.origin !== 'https://github.com' ||
      url.pathname !== '/codex-k8s/kodex/releases/download/' + TAG + '/' + name ||
      !['release-manifest.json','release-manifest.sig','release-lock.json'].includes(name))
    throw new Error('UNEXPECTED_TEST_URL');
  return new Response(readFileSync(new URL('./assets/' + name, import.meta.url)));
};
""".replace("TAG", json.dumps(tag)))

    def local(self):
        return dict(self.fields, release_bundle=str(self.assets))

    def sign_schema(self, control_plane, *, tag=None, revision=publisher.SOURCE):
        if tag:
            self.serve(tag, revision)
        example = self.example
        heads = publisher.HEADS | {'control-plane': control_plane}
        example.lock_path.write_text(json.dumps(dict(example.lock, schema_heads=heads, source_sha=revision)))
        example.lock_sha = wizard.checksum(example.lock_path.read_bytes())
        with patch.object(publisher, 'HEADS', heads), patch.object(publisher, 'SOURCE', revision):
            example.signed(self.tag)


class BetaReleaseTest(unittest.TestCase):
    def test_publisher_requires_exact_numbered_beta_in_both_steps(self):
        path = Path(__file__).resolve().parents[1] / 'release/publish-official-oci.py'
        spec = importlib.util.spec_from_file_location('publish_official_oci', path)
        publication = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(publication)
        args = Namespace(tag='v0.1.0-beta.1', stage_sha256='1' * 64, release_id='1')
        with patch.object(publication, 'source_revision', side_effect=RuntimeError('test stop')) as resolve:
            with self.assertRaisesRegex(RuntimeError, 'test stop'):
                publication.prepare(args)
            resolve.assert_called_once_with(args.tag)
            resolve.reset_mock()
            with self.assertRaisesRegex(RuntimeError, 'test stop'):
                publication.publish(args, None)
            resolve.assert_called_once_with(args.tag, verify_signature=True)
            resolve.reset_mock()
            for tag in ('v0.1.0-beta.0', 'v0.1.0-beta', 'v0.1.0-beta.01', 'v0.1.0-beta.1\n',
                        'v0.1.0-beta.1+rev', 'v0.1.0-beta.' + '1' * 64):
                args.tag = tag
                with self.subTest(tag=tag), self.assertRaises(publication.Rejected):
                    publication.prepare(args)
                with self.subTest(tag=tag), self.assertRaises(publication.Rejected):
                    publication.publish(args, None)
            resolve.assert_not_called()

    def test_same_schema_prealpha_to_beta_keeps_signed_lock_and_exact_selection(self):
        tag = 'v0.1.0-beta.1'
        fixture = SignedFixture(self, tag)
        review = release.execute('release-review', fixture.fields)
        saved = release.execute('release-save', fixture.fields, review)
        snapshot = fixture.root / 'installation-release.json'
        snapshot.write_text(json.dumps(dict(profile='web-only', tag='v0.1.0-prealpha.11', schemaHeads=publisher.HEADS)))
        snapshot.chmod(0o600)
        selection = release.prepare_selection(saved, str(snapshot))
        self.assertEqual(selection.channel, 'rc')
        output, digest = release.stage(selection)
        files = release.read_assets(release.pin(str(output)), release.STAGE_LIMITS)
        self.assertEqual(files['verified-lock.json'], review.assets['release-lock.json'])
        self.assertEqual(wizard.checksum(files['stage-receipt.json']), digest)
        receipt = json.loads(files['stage-receipt.json'])
        self.assertEqual(receipt['selectedTag'], tag)
        self.assertEqual(receipt['currentTag'], 'v0.1.0-prealpha.11')

    def test_prealpha_11_to_beta_1_requires_signed_forward_upgrade(self):
        self.check_signed_transition(
            'v0.1.0-prealpha.11', 20261229000100, 'v0.1.0-beta.1', 20261230000400,
            (20261230000400, 20261230000500, 20261230000600, 20261230001200),
            [(20261229000200, 'wait_for_human'), (20261230000100, 'chat_text_review'),
             (20261230000200, 'jira_description'), (20261230000300, 'continuation_revision'),
             (20261230000400, 'workflow_journal_effect')])

    def test_beta_1_to_beta_2_requires_signed_forward_upgrade(self):
        self.check_signed_transition(
            'v0.1.0-beta.1', 20261230000400, 'v0.1.0-beta.2', 20261230000500,
            (20261230000500, 20261230000600, 20261230001200), [(20261230000500, 'model_choice')])

    def test_beta_2_to_beta_3_requires_signed_forward_upgrade(self):
        self.check_signed_transition(
            'v0.1.0-beta.2', 20261230000500, 'v0.1.0-beta.3', 20261230000600,
            (20261230000600, 20261230001200), [(20261230000600, 'github_review_url')])

    def test_beta_3_to_beta_4_requires_signed_forward_upgrade(self):
        self.check_signed_transition(
            'v0.1.0-beta.3', 20261230000600, 'v0.1.0-beta.4', 20261230001200,
            (20261230001200,), [(20261230000700, 'git_workspace'), (20261230000800, 'application_release'), (20261230000900, 'git_workflow'), (20261230001000, 'automations'), (20261230001100, 'git_transfer'), (20261230001200, 'coordinator_retry')])

    def check_signed_transition(self, source_tag, source_version, target_tag, target_version, master_steps, migrations):
        # Оба комплекта подписаны одним тестовым издателем. Снимок воспроизводит
        # подтверждённую исходную версию, а не схему выбранного обновления.
        fixture = SignedFixture(self, source_tag)
        fixture.sign_schema(source_version)
        previous = release.execute('release-review', fixture.local())
        before = json.loads(previous.assets['release-lock.json'])['schema_heads']
        snapshot = fixture.root / 'installation-release.json'
        snapshot.write_text(json.dumps(dict(profile=previous.profile, tag=previous.tag, schemaHeads=before)))
        snapshot.chmod(0o600)
        fixture.sign_schema(target_version, tag=target_tag, revision='b' * 40)
        review = release.execute('release-review', fixture.fields)
        target = release.execute('release-save', fixture.fields, review)
        after = json.loads(target.assets['release-lock.json'])['schema_heads']
        self.assertEqual((previous.tag, target.tag), (source_tag, target_tag))
        self.assertEqual(before, {'control-plane': source_version, 'internal-rpc-authority': 20261115000200,
                                  'email-bridge': 20260905000200})
        self.assertEqual(after, before | {'control-plane': target_version})
        # Подсказка ведёт к схеме работающего мастера. Конкретный комплект разрешает только первый шаг.
        self.assertEqual(release.schema_steps(previous.control_plane), master_steps)
        self.assertEqual(master_steps[0], target.control_plane)

        selection = release.prepare_selection(target, str(snapshot))
        self.assertEqual(selection.channel, 'rc')
        with patch.object(discovery, 'describe', wraps=discovery.describe) as describe:
            result = discovery.check('poll', dict(channel=selection.channel, tag=target.tag, snapshot=str(snapshot)))
        self.assertEqual(describe.call_args.args[0]['status'], 'SCHEMA_CHANGE_REQUIRES_PLAN')
        self.assertIsNone(result.selection)
        self.assertIn(discovery.MESSAGES['SCHEMA_CHANGE_REQUIRES_PLAN'], result.summary)
        with self.assertRaisesRegex(wizard.Rejected, '^STAGE_PLAN$'):
            release.stage(selection)
        self.assertEqual(list(fixture.output.iterdir()), [target.directory])
        self.assertEqual(release.read_assets(target.target), target.assets)
        self.assertEqual(snapshot.read_bytes(), selection.snapshot)

        # «Собрать манифест обновления» сохраняет прежние задания bootstrap.
        # Новое задание применяет только миграции выбранного комплекта в порядке их версий.
        old, new, *_ = bootstrap.fixture(previous.control_plane, target.control_plane)
        for schema in delivery.SCHEMAS:
            with self.subTest(schema=schema), tempfile.TemporaryDirectory(dir=fixture.root) as work:
                self.check_prepared_upgrade(Path(work), schema, old, new, previous, target, before, after, migrations)

    def check_prepared_upgrade(self, directory, schema, old, new, previous, target, before, after, migrations):
        upgrade = release.upgrade
        fields = dict(step=delivery.STEPS['prepare'], schema=schema, directory=str(directory))
        for key, resources, signed, heads in (('previous', old, previous, before), ('target', new, target, after)):
            data = upgrade.installation(resources)
            self.assertEqual(data['source.sha'], signed.revision)
            data.update({'schema-heads.json': json.dumps(heads), 'release-lock.sha256': signed.lock})
            path = directory / (key + '.yaml')
            upgrade.write_new(path, upgrade.render_bytes(resources))
            fields[key] = str(path)
        plan = delivery.execute('review', fields)
        self.assertIn(f'{previous.control_plane} → {target.control_plane}', plan.details)
        delivery.execute('apply', fields, plan)
        output, = directory.glob('upgrade-*.yaml')
        self.assertIn(wizard.checksum(output.read_bytes()), delivery.execute('receipt', fields))
        prepared = upgrade.decode_render(output.read_bytes())
        profile, _ = upgrade.render_profile(prepared)
        self.assertEqual(profile['schema'], upgrade.SCHEMA)
        self.assertEqual(profile['schema_profile'], delivery.SCHEMAS[schema])
        self.assertEqual((profile['from_schema_heads'], profile['to_schema_heads']), (before, after))
        jobs = upgrade.completion.desired_jobs(prepared)
        self.assertEqual(jobs[upgrade.MIGRATION]['spec']['backoffLimit'], 0)
        self.assertEqual(jobs[upgrade.MIGRATION]['spec']['template'],
                         upgrade.completion.desired_jobs(new)[upgrade.MIGRATION]['spec']['template'])
        prior_jobs = upgrade.completion.desired_jobs(old)
        for name in upgrade.PRESERVED:
            self.assertEqual(jobs[name], prior_jobs[name])
        steps = [(version, name) for version, name, _ in release.rehearsal.MIGRATIONS
                 if previous.control_plane < version <= target.control_plane]
        self.assertEqual(steps, migrations)
        for version in [previous.control_plane, *(step[0] for step in steps)]:
            with self.subTest(version=version), patch.dict(upgrade.EXACT_CATALOG_PROOFS):
                del upgrade.EXACT_CATALOG_PROOFS[version]
                self.assertIsNone(release.schema_steps(previous.control_plane))
                with self.assertRaisesRegex(upgrade.Rejected, 'UPGRADE_SCHEMA_PATH_REJECTED'):
                    delivery.execute('review', fields)


class SchemaGuideTest(unittest.TestCase):
    def test_prealpha_seven_releases_match_approved_bootstrap_paths(self):
        source = 20261214000100
        expected = (
            20261217000100, 20261217000300, 20261217000400, 20261218000100,
            20261218000200, 20261222000100, 20261222000200, 20261222000300,
            20261222000400, 20261222000500, 20261222000600, 20261222000700, 20261223000100, 20261224000200, 20261229000100, 20261230000400, 20261230000500, 20261230000600, 20261230001200,
        )
        self.assertEqual(release.schema_steps(source), expected)
        upgrade = release.upgrade
        for index, before in enumerate((source, *expected[:-1])):
            for after in expected[index:]:
                profile = dict(
                    schema=upgrade.SCHEMA, managed_by='git', schema_profile='plain',
                    previous_render_sha256='1' * 64, target_render_sha256='2' * 64,
                    previous_source_sha='a' * 40, target_source_sha='b' * 40,
                    from_schema_heads=publisher.HEADS | {'control-plane': before},
                    to_schema_heads=publisher.HEADS | {'control-plane': after},
                )
                with self.subTest(before=before, after=after):
                    if after == expected[index]:
                        self.assertEqual(upgrade.validate(profile), profile)
                    else:
                        with self.assertRaisesRegex(upgrade.Rejected, 'UPGRADE_SCHEMA_PATH_REJECTED'):
                            upgrade.validate(profile)

    def test_notice_follows_signed_schema_even_with_same_tag(self):
        fixture = SignedFixture(self)
        for source, expected in (
            (20261214000100, 'Прямой переход запрещён'),
            (20261223000100, 'Прямой переход запрещён'),
            (20261224000100, 'Прямой переход запрещён'),
            (20261224000200, 'Прямой переход запрещён'),
            (20261228000300, 'Прямой переход запрещён'),
            (20261228000400, 'Прямой переход запрещён'),
            (20261229000100, 'Прямой переход запрещён'),
            (20261230000300, 'Прямой переход запрещён'),
            (20261230000400, 'Прямой переход запрещён'),
            (20261230000500, 'Прямой переход запрещён'),
            (20261230000600, 'одного шага'),
            (20261230000700, 'Прямой переход запрещён'),
            (20261230000800, 'Прямой переход запрещён'),
            (20261230000900, 'Прямой переход запрещён'),
            (20261230001000, 'Прямой переход запрещён'),
            (20261230001100, 'одного шага'),
            (20261230001200, 'совпадает'),
            (20261217000200, 'путь к схеме мастера не найден'),
            (release.upgrade.CURRENT_IMAGE_SCHEMA + 1, 'Не выполняйте откат'),
        ):
            with self.subTest(source=source):
                fixture.sign_schema(source)
                review = release.execute('release-review', fixture.local())
                self.assertEqual(review.control_plane, source)
                self.assertEqual(review.tag, TAG)
                with patch.object(release.subprocess, 'Popen') as launch:
                    details = release.schema_details(review)
                    launch.assert_not_called()
                self.assertIn(expected, release.schema_notice(source))
                self.assertIn(str(source), details)
                if source == 20261223000100:
                    self.assertIn('20261224000100 → 20261224000200', details)
                    self.assertIn('129 → 130', details)
                    self.assertEqual(release.schema_steps(source), (20261224000200, 20261229000100, 20261230000400, 20261230000500, 20261230000600, 20261230001200))
                if source == 20261224000200:
                    self.assertIn('130 → 131', details)
                    self.assertIn('выдача результатов', details)
                    self.assertEqual(release.schema_steps(source), (20261229000100, 20261230000400, 20261230000500, 20261230000600, 20261230001200))
                if source == 20261228000300:
                    self.assertNotIn('130 → 131', details)
                    self.assertIn('выдачу результатов', details)
                    self.assertEqual(release.schema_steps(source), (20261228000400, 20261229000100, 20261230000400, 20261230000500, 20261230000600, 20261230001200))
                self.assertEqual('в тестовом журнале' in details, 20261230000400 in (release.schema_steps(source) or ()))
                self.assertEqual('выбора модели на следующий ход' in details,
                                 20261230000500 in (release.schema_steps(source) or ()))
                self.assertEqual('проверенные ссылки на рецензии' in details,
                                 20261230000600 in (release.schema_steps(source) or ()))
                self.assertEqual('обмен Git в рабочей области' in details,
                                 source < 20261230000700 and 20261230001200 in (release.schema_steps(source) or ()))
                self.assertEqual('Выпуск приложения' in details, source < 20261230000800 and 20261230001200 in (release.schema_steps(source) or ()))
                self.assertEqual('Повтор хода координатора' in details, 20261230001200 in (release.schema_steps(source) or ()))
                self.assertEqual('Передача Git поддерживает' in details, source < 20261230001100 and 20261230001200 in (release.schema_steps(source) or ()))
                self.assertEqual('Автоматизации сохраняют правила' in details, source < 20261230001000 and 20261230001200 in (release.schema_steps(source) or ()))
                self.assertEqual('предложений GitHub и GitLab' in details, source < 20261230000900 and 20261230001200 in (release.schema_steps(source) or ()))
                if source == 20261230000700:
                    self.assertEqual(release.schema_steps(source), (20261230000800, 20261230000900, 20261230001000, 20261230001100, 20261230001200))
                if source == 20261230000800:
                    self.assertEqual(release.schema_steps(source), (20261230000900, 20261230001000, 20261230001100, 20261230001200))
                if source == 20261230000900:
                    self.assertEqual(release.schema_steps(source), (20261230001000, 20261230001100, 20261230001200))
                if source == 20261230001000:
                    self.assertEqual(release.schema_steps(source), (20261230001100, 20261230001200))
                if source in (20261230000600, 20261230001100):
                    self.assertEqual(release.schema_steps(source), (20261230001200,))
                if source == 20261230000500:
                    self.assertEqual(release.schema_steps(source), (20261230000600, 20261230001200))
                if source == 20261230000400:
                    self.assertEqual(release.schema_steps(source), (20261230000500, 20261230000600, 20261230001200))
                if source == 20261230000300:
                    self.assertNotIn('история продолжения', details)
                    self.assertEqual(release.schema_steps(source), (20261230000400, 20261230000500, 20261230000600, 20261230001200))
                if source == 20261229000100:
                    self.assertIn('ожидания решения человека', details)
                    self.assertEqual(release.schema_steps(source), (20261230000400, 20261230000500, 20261230000600, 20261230001200))
                if source == 20261228000400:
                    self.assertIn('локальные модели по HTTP', details)
                    self.assertEqual(release.schema_steps(source), (20261229000100, 20261230000400, 20261230000500, 20261230000600, 20261230001200))
                self.assertIn('Установка и политика RPC не проверялись', details)
                self.assertEqual('Наличие комплектов не проверялось' in details, source in (20261214000100, 20261223000100, 20261224000100, 20261224000200, 20261228000300, 20261228000400, 20261229000100, 20261230000300, 20261230000400, 20261230000500, 20261230000700, 20261230000800, 20261230000900, 20261230001000))
                self.assertEqual('Если действует политика RPC 125' in details, source == 20261214000100)
                self.assertEqual('Пробное восстановление' in details, source not in release.rehearsal.RESTORED)
                self.assertEqual(list(fixture.output.iterdir()), [])

    def test_combined_bundle_needs_every_catalog_proof(self):
        upgrade = release.upgrade
        with patch.dict(upgrade.EXACT_CATALOG_PROOFS):
            del upgrade.EXACT_CATALOG_PROOFS[20261224000100]
            self.assertIsNone(upgrade.combined_predecessor(20261224000200))
            self.assertIsNone(release.schema_steps(20261223000100))

    def test_every_room_migration_is_required(self):
        upgrade = release.upgrade
        for intermediate in (20261228000100, 20261228000200, 20261228000250, 20261228000300, 20261228000400):
            with patch.dict(upgrade.EXACT_CATALOG_PROOFS):
                del upgrade.EXACT_CATALOG_PROOFS[intermediate]
                self.assertIsNone(upgrade.combined_predecessor(20261229000100))
                self.assertIsNone(release.schema_steps(20261224000200))

    def test_unknown_gaps_and_ambiguous_routes_never_suggest_a_plan(self):
        upgrade = release.upgrade
        for predecessors in ((), (20261222000700, 20261222000600), (upgrade.CURRENT_IMAGE_SCHEMA,)):
            with patch.dict(upgrade.EXACT_CATALOG_FORWARD, {upgrade.CURRENT_IMAGE_SCHEMA: predecessors}):
                self.assertIsNone(release.schema_steps(20261214000100))
                self.assertIn('Не включайте обслуживание', release.schema_notice(20261214000100))
        with patch.dict(upgrade.EXACT_CATALOG_PROOFS):
            del upgrade.EXACT_CATALOG_PROOFS[20261222000700]
            self.assertIsNone(release.schema_steps(20261214000100))
        self.assertIsNone(release.schema_steps(20261217000200))


class AcquisitionTest(unittest.TestCase):
    def setUp(self):
        self.fixture = SignedFixture(self)
        self.fields = self.fixture.fields

    def test_historical_package_cannot_be_saved_as_a_new_installation(self):
        self.fixture.example.historical_profile()
        self.fixture.example.signed(TAG)
        for fields in (self.fields, self.fixture.local()):
            with self.assertRaisesRegex(wizard.Rejected, '^RELEASE_REJECTED$'):
                release.execute('release-review', fields)
        self.assertEqual(list(self.fixture.output.iterdir()), [])
        name = release.bundle_name(release.read_assets(release.pin(str(self.fixture.assets))))
        saved = self.fixture.output / name
        shutil.copytree(self.fixture.assets, saved)
        fields = dict(release_tag=TAG, release_saved=str(saved))
        original = {asset.name: asset.read_bytes() for asset in saved.iterdir()}
        with self.assertRaisesRegex(wizard.Rejected, '^RELEASE_REJECTED$'):
            release.execute('release-readback', fields)
        self.assertEqual({asset.name: asset.read_bytes() for asset in saved.iterdir()}, original)

    def test_exact_cli_equivalence_stable_readback_and_retry(self):
        output = self.fixture.output
        cli = self.fixture.root / 'cli'
        cli.mkdir(mode=0o700)
        completed = subprocess.run(
            [str(wizard.ROOT / 'install.sh'), '--signed-release', '--tag', TAG,
             '--bundle', str(self.fixture.assets), '--output-parent', str(cli)],
            capture_output=True, check=True, timeout=30, umask=0o077,
            env={'PATH': os.environ['PATH'], 'HOME': str(self.fixture.root)},
        )
        receipt = json.loads(completed.stdout)
        self.assertEqual(receipt['status'], 'RELEASE_ACQUIRED')
        preview = release.execute('release-review', self.fields)
        self.assertFalse(preview.saved)
        self.assertEqual(list(output.iterdir()), [])
        self.assertEqual(preview.revision, receipt['sourceSHA'])
        self.assertEqual(preview.lock, receipt['releaseLockSHA256'])
        result = release.execute('release-save', self.fields, preview)
        self.assertTrue(result.saved)
        self.assertEqual(result.directory, preview.directory)
        self.assertEqual(stat.S_IMODE(result.directory.stat().st_mode), 0o700)
        self.assertEqual(set(p.name for p in result.directory.iterdir()), set(release.ASSET_LIMITS))
        expected = Path(receipt['directory'])
        for name in release.ASSET_LIMITS:
            path = result.directory / name
            self.assertEqual(path.read_bytes(), (expected / name).read_bytes())
            self.assertEqual(stat.S_IMODE(path.stat().st_mode), 0o600)
        check = release.execute('release-readback', dict(release_tag=TAG, release_saved=str(result.directory)))
        self.assertEqual(check.assets, preview.assets)
        self.assertTrue(check.saved)
        original = (result.directory / 'release-lock.json').stat()
        local = self.fixture.local()
        replay = release.execute('release-save', local, release.execute('release-review', local))
        self.assertEqual(list(output.iterdir()), [result.directory])
        self.assertEqual(replay.directory, result.directory)
        self.assertEqual(original.st_ctime_ns, (result.directory / 'release-lock.json').stat().st_ctime_ns)

    def test_target_replaced_or_changed_after_approval(self):
        preview = release.execute('release-review', self.fields)
        output = self.fixture.output
        output.rename(self.fixture.root / 'old')
        output.mkdir(mode=0o700)
        with patch.object(release, 'invoke') as launch:
            with self.assertRaisesRegex(wizard.Rejected, 'RELEASE_CHANGED'):
                release.execute('release-save', self.fields, preview)
            launch.assert_not_called()
        self.assertEqual(list(output.iterdir()), [])
        output.chmod(0o755)
        with self.assertRaisesRegex(wizard.Rejected, 'RELEASE_DIRECTORY'):
            release.execute('release-review', self.fields)

    def test_replacement_during_acquisition_or_publication_does_not_redirect_files(self):
        output = self.fixture.output
        untrusted = self.fixture.root / 'untrusted'
        untrusted.mkdir(mode=0o700)
        original = release.invoke

        def replaced(*args):
            result = original(*args)
            output.rename(self.fixture.root / 'moved')
            output.symlink_to(untrusted)
            return result

        with patch.object(release, 'invoke', side_effect=replaced), self.assertRaises(wizard.Rejected):
            release.execute('release-review', self.fields)
        self.assertEqual(list(untrusted.iterdir()), [])
        output.unlink()
        (self.fixture.root / 'moved').rename(output)
        preview = release.execute('release-review', self.fields)
        write = release.write_assets

        def replaced_after_open(parent, assets):
            output.rename(self.fixture.root / 'moved')
            output.symlink_to(untrusted)
            write(parent, assets)

        with patch.object(release, 'write_assets', side_effect=replaced_after_open), self.assertRaises(wizard.Rejected):
            release.execute('release-save', self.fields, preview)
        self.assertEqual(list(untrusted.iterdir()), [])

    def test_rejects_replaced_signature_changed_tag_and_local_source(self):
        local = self.fixture.local()
        preview = release.execute('release-review', local)
        signature = self.fixture.assets / 'release-manifest.sig'
        signature.write_bytes(b'0' * 64)
        with self.assertRaises(wizard.Rejected):
            release.execute('release-save', local, preview)
        self.assertEqual(list(self.fixture.output.iterdir()), [])
        self.fixture.example.signed(TAG)
        self.fixture.git.write_text(f"#!/bin/sh\nprintf '%s\\trefs/tags/%s\\n' {'f'*40} {TAG}\n")
        with self.assertRaisesRegex(wizard.Rejected, 'RELEASE_REJECTED'):
            release.execute('release-review', self.fields)
        self.assertEqual(list(self.fixture.output.iterdir()), [])

    def test_incomplete_or_linked_output_is_never_repaired_in_place(self):
        preview = release.execute('release-review', self.fields)
        preview.directory.mkdir(mode=0o700)
        lock = preview.directory / 'release-lock.json'
        lock.write_bytes(b'partial')
        lock.chmod(0o600)
        for _ in range(2):
            candidate = release.execute('release-review', self.fields)
            with self.assertRaisesRegex(wizard.Rejected, 'RELEASE_WRITE'):
                release.execute('release-save', self.fields, candidate)
            with self.assertRaises(wizard.Rejected):
                release.execute('release-readback', dict(release_tag=TAG, release_saved=str(preview.directory)))
            self.assertEqual(lock.read_bytes(), b'partial')
            if not lock.is_symlink():
                lock.rename(self.fixture.root / 'other')
                lock.symlink_to(self.fixture.root / 'other')
        self.assertEqual(list(preview.directory.iterdir()), [lock])

    def test_valid_but_different_signed_set_needs_a_new_confirmation(self):
        preview = release.execute('release-review', self.fields)
        saved = release.execute('release-save', self.fields, preview)
        pending = release.execute('release-review', self.fields)
        changed = self.fixture.example
        changed.lock_path.write_text(json.dumps(dict(changed.lock, build_run_id='111')))
        changed.lock_sha = wizard.checksum(changed.lock_path.read_bytes())
        changed.signed(TAG)
        replacement = release.execute('release-review', self.fields)
        self.assertNotEqual(replacement.lock, preview.lock)
        with self.assertRaisesRegex(wizard.Rejected, 'RELEASE_CHANGED'):
            release.execute('release-save', self.fields, pending)
        self.assertEqual(list(self.fixture.output.iterdir()), [saved.directory])
        for name, content in replacement.assets.items():
            (saved.directory / name).write_bytes(content)
        with self.assertRaisesRegex(wizard.Rejected, 'RELEASE_CHANGED'):
            release.execute('release-readback', dict(release_tag=TAG, release_saved=str(saved.directory)))

    def test_write_failure_never_commits_a_signature_or_overwrites_partial_data(self):
        preview = release.execute('release-review', self.fields)
        with patch.object(release.os, 'fsync', side_effect=OSError), self.assertRaisesRegex(
                wizard.Rejected, 'RELEASE_WRITE'):
            release.execute('release-save', self.fields, preview)
        self.assertFalse((preview.directory / 'release-manifest.sig').exists())
        with self.assertRaises(wizard.Rejected):
            release.execute('release-readback', dict(release_tag=TAG, release_saved=str(preview.directory)))
        other = self.fixture.root / 'retry'
        other.mkdir(mode=0o700)
        fields = dict(self.fields, release_output=str(other))
        recovered = release.execute('release-save', fields, release.execute('release-review', fields))
        self.assertEqual(recovered.assets, preview.assets)

    def test_picker_does_not_follow_links_in_any_directory_component(self):
        alias = self.fixture.root / 'alias'
        alias.symlink_to(self.fixture.root)
        with patch.object(release, 'invoke') as launch:
            for name in ('release_output', 'release_bundle'):
                with self.assertRaisesRegex(wizard.Rejected, 'RELEASE_DIRECTORY'):
                    release.execute('release-review', self.fields | {name: str(alias / 'destination')})
            launch.assert_not_called()

    def test_no_environment_or_diagnostics_are_forwarded_to_the_form(self):
        self.fixture.node.write_text('#!/bin/sh\necho "synthetic diagnostic" >&2\nexit 1\n')
        with patch.dict(os.environ, NODE_OPTIONS='synthetic diagnostic'), patch.object(
                release.subprocess, 'Popen', wraps=subprocess.Popen) as invoked:
            with self.assertRaises(wizard.Rejected) as rejected:
                release.execute('release-review', self.fields)
        self.assertEqual(str(rejected.exception), 'RELEASE_REJECTED')
        self.assertNotIn('synthetic', release.HELP[str(rejected.exception)])
        self.assertNotIn('NODE_OPTIONS', invoked.call_args.kwargs['env'])
        self.assertNotIn('--public-key', invoked.call_args.args[0])
        self.assertNotIn('--signer-sha256', invoked.call_args.args[0])

    def test_readback_rejects_changed_bytes_extra_links_and_invalid_rights(self):
        preview = release.execute('release-review', self.fields)
        result = release.execute('release-save', self.fields, preview)
        fields = dict(release_tag=TAG, release_saved=str(result.directory))
        signature = result.directory / 'release-manifest.sig'
        signature.chmod(0o644)
        with self.assertRaisesRegex(wizard.Rejected, 'RELEASE_SOURCE'):
            release.execute('release-readback', fields)
        signature.chmod(0o600)
        link = self.fixture.root / 'link'
        os.link(signature, link)
        with self.assertRaisesRegex(wizard.Rejected, 'RELEASE_SOURCE'):
            release.execute('release-readback', fields)
        link.unlink()
        signature.write_bytes(b'0' * 64)
        with self.assertRaisesRegex(wizard.Rejected, 'RELEASE_REJECTED'):
            release.execute('release-readback', fields)

    def test_cancelled_process_unavailable_and_timeout_do_not_write(self):
        self.fixture.git.write_text('#!/bin/sh\nexit 1\n')
        with self.assertRaisesRegex(wizard.Rejected, 'RELEASE_UNAVAILABLE'):
            release.execute('release-review', self.fields)
        self.fixture.node.write_text('#!/bin/sh\nsleep 30 &\nwait\n')
        start = time.monotonic()
        with patch.object(release, 'TIMEOUT', 0.1), self.assertRaisesRegex(wizard.Rejected, 'RELEASE_TIMEOUT'):
            release.execute('release-review', self.fields)
        self.assertLess(time.monotonic() - start, 5)
        self.assertEqual(list(self.fixture.output.iterdir()), [])

    def test_disallows_arbitrary_action_options_and_stale_approval(self):
        with patch.object(release, 'invoke') as invoke:
            for tag in ('', '--public-key', 'tag\nargument', ' space'):
                with self.assertRaisesRegex(wizard.Rejected, 'RELEASE_TAG'):
                    release.execute('release-review', dict(self.fields, release_tag=tag))
            with self.assertRaisesRegex(wizard.Rejected, 'UNKNOWN_OPERATION'):
                release.execute('install', self.fields)
            with self.assertRaisesRegex(wizard.Rejected, 'RELEASE_CHANGED'):
                release.execute('release-save', self.fields)
            invoke.assert_not_called()


class PreparationTest(unittest.TestCase):
    def setUp(self):
        self.fixture = SignedFixture(self)
        fields = self.fixture.local()
        review = release.execute('release-review', fields)
        self.review = release.execute('release-save', fields, review)
        self.snapshot = self.fixture.root / 'installation-release.json'
        self.write()

    def write(self, tag='v0.1.0-prealpha.6', heads=publisher.HEADS):
        self.snapshot.write_text(json.dumps(dict(profile='web-only', tag=tag, schemaHeads=heads)))
        self.snapshot.chmod(0o600)
        return release.prepare_selection(self.review, str(self.snapshot))

    def test_stage_with_signed_assets_and_cli_verification(self):
        selection = self.write()
        output, digest = release.stage(selection)
        self.assertEqual(selection.channel, 'rc')
        self.assertEqual(output.parent, self.fixture.output)
        files = release.read_assets(release.pin(str(output)), release.STAGE_LIMITS)
        self.assertEqual(files['verified-lock.json'], self.review.assets['release-lock.json'])
        self.assertEqual(wizard.checksum(files['stage-receipt.json']), digest)
        receipt = json.loads(files['stage-receipt.json'])
        self.assertEqual(receipt['installationSHA256'], wizard.checksum(self.snapshot.read_bytes()))
        self.assertEqual(receipt['selectedTag'], TAG)
        self.assertEqual(receipt['candidate']['sourceSHA'], publisher.SOURCE)
        self.assertEqual(receipt['candidate']['releaseLockSHA256'], self.review.lock)

    def test_unchanged_tag_and_schema_change_do_not_write(self):
        for selection, reason in [(self.write(TAG), 'STAGE_SELECTION'),
                                  (self.write(heads=publisher.HEADS | {'control-plane': 123}), 'STAGE_PLAN')]:
            self.snapshot.write_bytes(selection.snapshot)
            with self.assertRaisesRegex(wizard.Rejected, reason):
                release.stage(selection)
        self.assertEqual(list(self.fixture.output.iterdir()), [self.review.directory])

    def test_retired_snapshot_is_rejected_before_stage_confirmation(self):
        snapshot = json.loads(self.snapshot.read_text())
        self.snapshot.write_text(json.dumps(snapshot | {"profile": "web-with-mattermost"}))
        with self.assertRaisesRegex(wizard.Rejected, '^STAGE_INSTALLATION$'):
            release.prepare_selection(self.review, str(self.snapshot))
        self.assertEqual(list(self.fixture.output.iterdir()), [self.review.directory])

    def test_reject_replaced_source_and_unsafe_input(self):
        selection = self.write()
        self.snapshot.chmod(0o644)
        with self.assertRaisesRegex(wizard.Rejected, 'STAGE_INSTALLATION'):
            release.prepare_selection(self.review, str(self.snapshot))
        self.snapshot.chmod(0o600)
        self.snapshot.write_bytes(selection.snapshot + b' ')
        with self.assertRaisesRegex(wizard.Rejected, 'RELEASE_CHANGED'):
            release.stage(selection)
        selection = self.write()
        (self.review.directory / 'release-manifest.sig').write_bytes(b'0' * 64)
        with self.assertRaisesRegex(wizard.Rejected, 'RELEASE_CHANGED'):
            release.stage(selection)
        self.assertEqual(list(self.fixture.output.iterdir()), [self.review.directory])
