"""Получение выпуска через настоящий CLI на искусственном подписанном комплекте без сети."""

import json
import os
from pathlib import Path
import shlex
import shutil
import stat
import subprocess
import time
import unittest
from unittest.mock import patch

import portable_release_acquisition as release
import portable_wizard as wizard
import test_verified_installed_release as publisher


TAG = 'v0.1.0-prealpha.7'


class SignedFixture:
    """Сетевые ответы и издатель принадлежат только тесту. Команда и валидатор — из поставки."""

    def __init__(self, case):
        example = publisher.VerifiedInstalledReleaseTest()
        case.addCleanup(example.doCleanups)
        example.setUp()
        example.signed(TAG)
        self.example = example
        self.root = example.root
        self.output = self.root / 'destination'
        self.output.mkdir(mode=0o700)
        self.assets = example.assets
        self.assets.chmod(0o700)
        for file in self.assets.iterdir():
            file.chmod(0o600)
        self.fields = dict(release_tag=TAG, release_output=str(self.output), release_bundle='')
        self.git = self.root / 'git'
        self.git.write_text(f"#!/bin/sh\nprintf '%s\\trefs/tags/%s\\n' {publisher.SOURCE} {TAG}\n")
        self.git.chmod(0o700)
        shim = self.root / 'offline.mjs'
        shim.write_text("""
import { readFileSync } from 'node:fs';
globalThis.fetch = async (url) => {
  const name = url.pathname.split('/').pop();
  if (url.origin !== 'https://github.com' ||
      url.pathname !== '/codex-k8s/kodex/releases/download/v0.1.0-prealpha.7/' + name ||
      !['release-manifest.json','release-manifest.sig','release-lock.json'].includes(name))
    throw new Error('UNEXPECTED_TEST_URL');
  return new Response(readFileSync(new URL('./assets/' + name, import.meta.url)));
};
""")
        self.node = self.root / 'node'
        launch = shlex.join([shutil.which('node'), '--import', str(shim)])
        issuer = shlex.join(['--public-key', str(example.public), '--signer-sha256', example.signer])
        self.node.write_text(f'#!/bin/sh\nexec {launch} "$@" {issuer}\n')
        self.node.chmod(0o700)
        case.enterContext(patch.dict(os.environ, PATH=str(self.root) + os.pathsep + os.environ['PATH']))

    def local(self):
        return dict(self.fields, release_bundle=str(self.assets))


class AcquisitionTest(unittest.TestCase):
    def setUp(self):
        self.fixture = SignedFixture(self)
        self.fields = self.fixture.fields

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
