"""Проверки read-only сверки очереди, режима и границ установки."""
from contextlib import redirect_stdout
from io import StringIO
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import bootstrap_completion as completion
from deployment_profile import Rejected
import installation_parked_queue as queue

SCOPE = {
    'cluster_uid': '11111111-1111-1111-1111-111111111111',
    'namespace_uid': '22222222-2222-2222-2222-222222222222',
}
SCHEMA_HEAD = 20261205000100
INITIAL_ROW = {
    'profile': 'INSTALLATION_PARKED_QUEUE_V1',
    'database': 'control_plane',
    'readOnly': 'on',
    'schemaHead': SCHEMA_HEAD,
    'maintenanceEnabled': True,
    'maintenanceVersion': 6,
    'parkedRoots': 1,
    'parkedQueuedNodes': 2,
    'parkedQueuedTurns': 1,
    'unfinishedRoots': 0,
    'activeLeases': 0,
    'openOwnerGates': 0,
    'queueSHA256': 'c' * 64,
}


class ObservationTests(unittest.TestCase):
    state = SimpleNamespace(kubeconfig=Path('/operator.example.invalid/kubeconfig'), context='synthetic-context')

    def test_reads_same_scope_on_both_sides_of_the_readonly_query(self):
        response = SimpleNamespace(returncode=0, stdout=json.dumps(INITIAL_ROW).encode())
        with patch.object(queue.completion, 'identity', return_value=SCOPE) as identity, \
                patch.object(queue.subprocess, 'run', return_value=response) as invoke:
            result = queue.observe(self.state, SCOPE, 6, SCHEMA_HEAD)
            self.assertEqual(identity.call_count, 2)
            self.assertEqual(result['schema'], queue.SCHEMA)
            self.assertEqual(result['context'], self.state.context)
            self.assertEqual(result['observation'], INITIAL_ROW)
            args = invoke.call_args.args[0]
            self.assertEqual(args[:5], ['kubectl', '--kubeconfig', str(self.state.kubeconfig),
                                        '--context', self.state.context])
            self.assertIn(b'BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;', invoke.call_args.kwargs['input'])

    def test_namespace_replacement_rejects_proof(self):
        response = SimpleNamespace(returncode=0, stdout=json.dumps(INITIAL_ROW).encode())
        changed = SCOPE | {'namespace_uid': '33333333-3333-3333-3333-333333333333'}
        for identities, executed in (([changed], False), ([SCOPE, changed], True)):
            with self.subTest(executed=executed), patch.object(queue.completion, 'identity', side_effect=identities), \
                    patch.object(queue.subprocess, 'run', return_value=response) as invoke, \
                    self.assertRaisesRegex(Rejected, 'PARKED_QUEUE_TARGET_MISMATCH'):
                queue.observe(self.state, SCOPE, 6, SCHEMA_HEAD)
            self.assertEqual(invoke.called, executed)

    def test_rejects_closed_scope_drift_and_remaining_work(self):
        for changed, expected in (
            ({'maintenanceEnabled': False}, 'PARKED_QUEUE_MAINTENANCE_CHANGED'),
            ({'maintenanceVersion': 8}, 'PARKED_QUEUE_MAINTENANCE_CHANGED'),
            ({'maintenanceVersion': True}, 'PARKED_QUEUE_READBACK_REJECTED'),
            ({'schemaHead': SCHEMA_HEAD + 1}, 'PARKED_QUEUE_READBACK_REJECTED'),
            ({'unexpected': 1}, 'PARKED_QUEUE_READBACK_REJECTED'),
            ({'unfinishedRoots': 1}, 'PARKED_QUEUE_WORK_REMAINS'),
            ({'activeLeases': 1}, 'PARKED_QUEUE_WORK_REMAINS'),
            ({'openOwnerGates': 1}, 'PARKED_QUEUE_WORK_REMAINS'),
        ):
            response = SimpleNamespace(returncode=0, stdout=json.dumps(INITIAL_ROW | changed).encode())
            with self.subTest(changed=changed), patch.object(queue.completion, 'identity', return_value=SCOPE), \
                    patch.object(queue.subprocess, 'run', return_value=response), self.assertRaisesRegex(Rejected, expected):
                queue.observe(self.state, SCOPE, 6, SCHEMA_HEAD)

    def test_receipt_recovery_requires_same_intent_and_exact_snapshot(self):
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            kubeconfig = directory / 'kubeconfig'
            kubeconfig.touch(mode=0o600)
            receipt = directory / 'receipt.json'
            scope = [
                '--context', self.state.context, '--kubeconfig', str(kubeconfig),
                '--cluster-uid', SCOPE['cluster_uid'], '--namespace-uid', SCOPE['namespace_uid'],
                '--render-sha256', 'd' * 64, '--receipt', str(receipt),
            ]
            observed = {'schema': queue.SCHEMA, 'context': self.state.context, **SCOPE,
                        'queueSQLSHA256': 'e' * 64, 'observation': INITIAL_ROW}

            def invoke(action, parameters, snapshot=observed):
                output = StringIO()
                with patch.object(sys, 'argv', [sys.argv[0], action, *scope, *parameters]), \
                        patch.object(queue, 'observe', return_value=dict(snapshot)), redirect_stdout(output):
                    queue.main()
                return json.loads(output.getvalue())

            captured = invoke('capture', ['--schema-head', str(SCHEMA_HEAD), '--maintenance-version', '6'])
            self.assertEqual(captured['status'], 'PARKED_QUEUE_CAPTURED')
            raw = receipt.read_bytes()
            self.assertEqual(captured['receiptSHA256'], completion.digest(raw))
            verify = ['--receipt-sha256', captured['receiptSHA256']]
            self.assertEqual(invoke('verify', verify)['status'], 'PARKED_QUEUE_VERIFIED')
            self.assertEqual(receipt.read_bytes(), raw)
            with self.assertRaisesRegex(SystemExit, 'PARKED_QUEUE_RECEIPT_SCOPE_MISMATCH'):
                invoke('verify', [*verify, '--render-sha256', 'a' * 64])
            with self.assertRaisesRegex(SystemExit, 'PARKED_QUEUE_CHANGED'):
                invoke('verify', verify, observed | {'observation': INITIAL_ROW | {'queueSHA256': 'a' * 64}})
            self.assertEqual(receipt.read_bytes(), raw)

    def test_receipt_rejects_replaced_links_and_special_files(self):
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            source = directory / 'receipt.json'
            source.write_bytes(b'{}')
            source.chmod(0o600)
            digest = completion.digest(source.read_bytes())
            self.assertEqual(queue.read_pinned_receipt(source, digest), b'{}')
            with self.assertRaisesRegex(Rejected, 'PARKED_QUEUE_RECEIPT_DIGEST_MISMATCH'):
                queue.read_pinned_receipt(source, 'a' * 64)
            alias = directory / 'symlink'
            alias.symlink_to(source)
            with self.assertRaises(OSError):
                queue.read_pinned_receipt(alias, digest)
            pipe = directory / 'pipe'
            os.mkfifo(pipe, 0o600)
            with self.assertRaisesRegex(queue.WizardRejected, 'INPUT_FILE_REJECTED'):
                queue.read_pinned_receipt(pipe, digest)
            os.link(source, directory / 'hardlink')
            with self.assertRaisesRegex(queue.WizardRejected, 'PRIVATE_INPUT_REQUIRED'):
                queue.read_pinned_receipt(source, digest)


class InstallerTests(unittest.TestCase):
    def installer_fixture(self, directory, *, interruption='', desktop_environment=None, signed=None):
        source = Path(__file__).resolve().parent
        installer = directory / 'tools' / 'install'
        installer.mkdir(parents=True)
        shutil.copyfile(source / 'portable-release.sh', installer / 'portable-release.sh')
        binaries = directory / 'bin'
        binaries.mkdir()

        def executable(path, text):
            path.write_text(text)
            path.chmod(0o700)

        deploy = """#!/bin/bash
set -eu
[[ "$1" == --context && "$2" == synthetic-context && "$3" == --mode ]]
printf 'deploy:%s\n' "$4" >> "$QUEUE_FIXTURE_LOG"
case "$4:$QUEUE_FIXTURE_INTERRUPTION" in
    prepare-preflight:before-upgrade) exit 75 ;;
    upgrade:after-upgrade) touch "$QUEUE_FIXTURE_STATE"; exit 75 ;;
    readback:before-upgrade|readback:after-upgrade)
        [[ -f "$QUEUE_FIXTURE_STATE" ]] || { printf 'Prepared release is not serving\n' >&2; exit 76; }
        ;;
esac
"""
        if interruption == 'image-patch-timeout':
            # Исполняем штатный выбор способа записи из deploy-platform.sh.
            # Единственный документ в этом рендере — обновляемый шлюз.
            platform = (source / 'deploy-platform.sh').read_text()
            functions = platform[platform.index('portable_apply_file() {'):platform.index('wait_statefulset() {')]
            origin = platform[platform.index('  completion_origin=$(python3'):platform.index('  [[ "$completion_origin"')]
            deploy += functions + r'''
if [[ "$4" == upgrade ]]; then
  context=$2
  mode=$4
  profile_mode=external
  repository_root=$QUEUE_FIXTURE_DIR
  allow_reconciled_completion=false
  completion_arguments=()
  while (($#)); do
    case "$1" in
      --render) render_file=$2; shift ;;
      --portable-inventory) portable_inventory=$2; shift ;;
      --bootstrap-completion-receipt) completion_receipt=$2; completion_arguments+=("$1" "$2"); shift ;;
      --bootstrap-completion-sha256) completion_sha=$2; completion_arguments+=("$1" "$2"); shift ;;
      --allow-reconciled-bootstrap-completion) allow_reconciled_completion=true; completion_arguments+=("$1") ;;
    esac
    shift
  done
''' + origin + r'''
  render_filter() { printf '%s' "$render_file"; }
  apply_render provider-probe-api '.'
fi
'''
        executable(installer / 'deploy-platform.sh', deploy)
        executable(binaries / 'kubectl', """#!/bin/bash
set -eu
if [[ "$*" == 'config current-context' ]]; then printf '%s' synthetic-context; exit; fi
case "$*" in
    *'get namespace kube-system ') exit 99 ;;
    *'get namespace kube-system '*) printf '%s' 11111111-1111-1111-1111-111111111111 ;;
    *'get namespace kodex-system --ignore-not-found -o jsonpath='*) printf '%s' 22222222-2222-2222-2222-222222222222 ;;
    *'get namespace kodex-system kodex-runtime '*) printf '%s' '{"items":[]}' ;;
    *) exit 98 ;;
esac
""")
        executable(binaries / 'yq', "#!/bin/bash\nprintf '%s' '{\"public_tls\":{\"mode\":\"external\"}}'\n")
        executable(binaries / 'python3', f"#!{sys.executable}\n" + r"""
import hashlib, json, os, sys
from pathlib import Path

args = sys.argv[1:]
if args[0] == '-B':
    args = args[1:]
if args[0] == '-':
    os.execv(sys.executable, [sys.executable, '-B', *args])
script = Path(args[0]).name
if script == 'installation_parked_queue.py':
    def option(name):
        return args[args.index(name) + 1]
    witness = Path(option('--receipt'))
    assert witness.name == 'parked-queue.json'
    assert witness.parent != Path(os.environ['QUEUE_FIXTURE_DIR'])
    assert hashlib.sha256(witness.read_bytes()).hexdigest() == option('--receipt-sha256')
    assert option('--render-sha256') == os.environ['QUEUE_FIXTURE_RENDER_SHA']
    assert option('--cluster-uid') == '11111111-1111-1111-1111-111111111111'
    assert option('--namespace-uid') == '22222222-2222-2222-2222-222222222222'
    log = Path(os.environ['QUEUE_FIXTURE_LOG'])
    history = log.read_text().splitlines() if log.exists() else []
    with log.open('a') as output:
        output.write('queue:verify\n')
    if os.environ.get('QUEUE_FIXTURE_NATIVE'):
        real = Path(os.environ['PYTHONPATH']) / script
        os.execv(sys.executable, [sys.executable, '-B', str(real), *args[1:]])
    if history.count('queue:verify') + 1 == int(os.environ['QUEUE_FIXTURE_FAIL_CHECK']):
        sys.exit('PARKED_QUEUE_CHANGED')
    print('{"status":"PARKED_QUEUE_VERIFIED","parkedRoots":1}')
elif script == 'portable_state.py' and args[1] in ('inventory','apply') and os.environ['QUEUE_FIXTURE_INTERRUPTION'] == 'image-patch-timeout':
    import portable_state
    from test_installation_parked_queue import SCOPE
    from test_portable_state import ImageUpdateState, image_update
    state = ImageUpdateState(image_update()[1], SCOPE)
    portable_state.State = lambda context: state
    sys.argv = args
    try:
        portable_state.main()
    finally:
        with Path(os.environ['QUEUE_FIXTURE_LOG']).open('a') as output:
            output.write('gateway:patch\n' * state.updates)
    if args[1] == 'apply':
        desired = image_update()[0]
        current = state.get(desired)
        portable_state.verify_resource(desired, current)
        portable_state.verify_workload_ready(current)
        if os.environ.get('QUEUE_FIXTURE_NATIVE'):
            Path(os.environ['QUEUE_FIXTURE_STATE']).write_text(json.dumps(current))
        with Path(os.environ['QUEUE_FIXTURE_LOG']).open('a') as output:
            output.write('gateway:ready\n')
elif script == 'portable_state.py' and args[1] == 'readback' and os.environ.get('QUEUE_FIXTURE_NATIVE'):
    import portable_state
    desired = json.loads(Path(args[args.index('--render') + 1]).read_bytes())
    current = json.loads(Path(os.environ['QUEUE_FIXTURE_STATE']).read_bytes())
    portable_state.verify_resource(desired, current)
    portable_state.verify_workload_ready(current)
    with Path(os.environ['QUEUE_FIXTURE_LOG']).open('a') as output:
        output.write('gateway:readback\n')
elif script == 'portable_state.py' and args[1] == 'inventory':
    Path(args[args.index('--inventory') + 1]).write_text('{}')
elif script not in {
    'bootstrap_upgrade.py', 'image_policy_inputs.py', 'portable_preflight.py', 'clamav_profile.py',
    'ssh_identity_profile.py', 'ssh_qualification_profile.py', 'native_integration_egress.py',
    'observability_qualification.py', 'portable_state.py',
}:
    sys.exit(97)
""")
        render = directory / 'render.yaml'
        source_receipt = directory / 'source-queue.json'
        kubeconfig = directory / 'kubeconfig'
        prior = directory / 'completion.json'
        log = directory / 'calls.log'
        preimage = directory / 'preimage'
        render_body = 'kind: ConfigMap\n'
        selection = {}
        if signed is not None:
            # Настоящий комплект и исходный рендер мастера проходят проверку до эмулятора кластера.
            (directory / 'tools' / 'release').symlink_to(source.parent / 'release', target_is_directory=True)
            render_body = Path(signed['render']).read_text()
            selection = {key: signed[key] for key in ('signed_tag', 'signed_bundle', 'source_profile', 'source_profile_sha256')}
        if interruption == 'image-patch-timeout':
            from test_portable_state import image_update
            render_body = json.dumps(image_update()[0])
        for path, body in (
            (render, render_body),
            (source_receipt, '{"fixture":"parked metadata"}\n'),
            (kubeconfig, 'fixture\n'),
            (prior, json.dumps({
                'schema': completion.SCHEMA, 'origin': 'SAME_SCHEMA_IMAGE_UPGRADE', **SCOPE,
                'created_at': '2026-01-01T00:00:00Z',
                'jobs': [{'name': name, 'job_uid': SCOPE['namespace_uid'], 'desired_sha256': 'a' * 64,
                          'observed_seal': 'b' * 64, 'completion_time': None} for name in completion.JOBS],
                'evidence': {key: 'd' * 64 for key in ('previous_receipt_sha256', 'previous_render_sha256',
                             'upgrade_profile_sha256', 'schema_proof_sha256')} |
                             {'prepared_render_sha256': completion.digest(render_body.encode())},
            })),
        ):
            path.write_text(body)
            path.chmod(0o600)
        render_sha = completion.digest(render.read_bytes())
        environment = os.environ | {
            'PATH': str(binaries) + os.pathsep + os.environ['PATH'],
            'PYTHONPATH': str(source),
            'QUEUE_FIXTURE_DIR': str(directory), 'QUEUE_FIXTURE_LOG': str(log),
            'QUEUE_FIXTURE_RENDER_SHA': render_sha,
            'QUEUE_FIXTURE_INTERRUPTION': interruption,
            'QUEUE_FIXTURE_NATIVE': '',
            'QUEUE_FIXTURE_STATE': str(directory / 'prepared-release-serving'),
        }
        if desktop_environment is not None:
            # В изолированной парной проверке очередь читает штатный CLI.
            # Подменён только клиент Kubernetes и окружение одного выпуска.
            self.assertEqual(interruption, 'image-patch-timeout')
            self.assertEqual(source, Path('/src/tools/install'))
            self.assertEqual(shutil.which('kubectl'), '/fixture/kubectl')
            environment['QUEUE_FIXTURE_NATIVE'] = '1'
            desktop_environment.update({k: v for k, v in environment.items()
                                        if k.startswith('QUEUE_FIXTURE_') or k in ('PATH', 'PYTHONPATH')})
            (binaries / 'kubectl').unlink()
            shutil.copy2(source.parents[1] / 'install.sh', directory / 'install.sh')
            (installer / 'portable-release.sh').chmod(0o700)

        def invoke(action='upgrade', *, fail_check=0, recover=False, extra=(), wizard_readback=False, wizard_upgrade=False):
            arguments = [
                'bash', str(installer / 'portable-release.sh'), '--mode', action,
                '--render-sha256', render_sha,
                '--context', 'synthetic-context', '--kubeconfig', str(kubeconfig),
                '--expected-cluster-uid', SCOPE['cluster_uid'], '--expected-installation-namespace', SCOPE['namespace_uid'],
            ]
            if recover:
                arguments += ['--readback-upgrade-from', str(preimage)]
            else:
                arguments += [
                    '--render', str(render), '--bootstrap-completion-receipt', str(prior),
                    '--bootstrap-completion-sha256', completion.digest(prior.read_bytes()),
                    '--allow-reconciled-bootstrap-completion', '--parked-queue-receipt', str(source_receipt),
                    '--parked-queue-sha256', completion.digest(source_receipt.read_bytes()),
                ]
                if action == 'upgrade':
                    arguments += ['--preimage-directory', str(preimage)]
            if wizard_upgrade:
                import portable_wizard as wizard
                config = dict(context="synthetic-context", render=str(render),
                              render_sha256=render_sha, kubeconfig=str(kubeconfig), **selection)
                target = dict(clusterUID=SCOPE["cluster_uid"], namespaceUID=SCOPE["namespace_uid"])
                command = wizard.installation_command(
                    config, "queue-upgrade", directory, target=target,
                    completion=(prior, completion.digest(prior.read_bytes())),
                    queue=(source_receipt, completion.digest(source_receipt.read_bytes())))
                self.assertEqual(command[1:4], ["--portable-release", "--mode", "upgrade"])
                arguments = ["bash", str(installer / "portable-release.sh"), *command[2:]]
            if wizard_readback:
                import portable_wizard as wizard
                config = dict(context="synthetic-context", render=str(preimage / "candidate-render.yaml"),
                              render_sha256=render_sha, kubeconfig=str(kubeconfig), **selection)
                target = dict(clusterUID=SCOPE["cluster_uid"], namespaceUID=SCOPE["namespace_uid"])
                command = wizard.installation_command(config, "upgrade-readback", directory, target=target)
                self.assertEqual(command[1:4], ["--portable-release", "--mode", "readback"])
                arguments = ["bash", str(installer / "portable-release.sh"), *command[2:]]
            before = len(log.read_text().splitlines()) if log.exists() else 0
            result = subprocess.run(
                [*arguments, *extra], env=environment | {'QUEUE_FIXTURE_FAIL_CHECK': str(fail_check)},
                capture_output=True, text=True, timeout=45 if signed else 12,
            )
            after = log.read_text().splitlines() if log.exists() else []
            return result, after[before:]

        return invoke, preimage, source_receipt

    def test_gateway_image_timeout_rejoins_without_repeating_the_write_or_skipping_queue_readback(self):
        with tempfile.TemporaryDirectory() as temporary:
            invoke, preimage, _ = self.installer_fixture(Path(temporary), interruption='image-patch-timeout')
            result, log = invoke()
            self.assertEqual(log.count('gateway:patch'), 1, (log, result.stderr))
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn('image update confirmed by readback after timeout', result.stderr)
            self.assertEqual(log[-5:], ['deploy:upgrade', 'gateway:patch', 'gateway:ready',
                                        'deploy:readback', 'queue:verify'])
            self.assertEqual(log.count('queue:verify'), 5)
            self.assertEqual(json.loads(result.stdout)['status'], 'PARKED_QUEUE_VERIFIED')
            record = json.loads((preimage / 'resource-inventory.json').read_text())
            item = record['resources']['apps/v1|Deployment|kodex-system|control-api-gateway']
            self.assertEqual(item['uid'], '33333333-3333-3333-3333-333333333333')

    def test_gateway_image_rejoin_still_requires_the_parked_queue(self):
        with tempfile.TemporaryDirectory() as temporary:
            invoke, _, _ = self.installer_fixture(Path(temporary), interruption='image-patch-timeout')
            result, log = invoke(fail_check=5)
            self.assertEqual(result.returncode, 1)
            self.assertEqual(log.count('gateway:patch'), 1)
            self.assertEqual(log[-3:], ['gateway:ready', 'deploy:readback', 'queue:verify'])
            self.assertIn('PARKED_QUEUE_CHANGED', result.stderr)
            self.assertNotIn('PARKED_QUEUE_VERIFIED', result.stdout)

    def test_guarded_upgrade_captures_preimage_and_verifies_each_phase(self):
        with tempfile.TemporaryDirectory() as temporary:
            invoke, preimage, source = self.installer_fixture(Path(temporary))
            result, log = invoke()
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(log, ['queue:verify', 'queue:verify', 'deploy:prepare-preflight', 'queue:verify',
                                   'deploy:preflight', 'queue:verify', 'deploy:upgrade', 'deploy:readback', 'queue:verify'])
            self.assertEqual((preimage / 'parked-queue.json').read_bytes(), source.read_bytes())
            self.assertEqual((preimage / 'parked-queue.sha256').read_text().strip(), completion.digest(source.read_bytes()))
            self.assertTrue((preimage / 'upgrade-started.sha256').is_file())
            self.assertEqual(result.stdout.strip(), '{"status":"PARKED_QUEUE_VERIFIED","parkedRoots":1}')

    def test_guarded_upgrade_rejects_drift_before_first_effect_and_after_readback(self):
        for check in (2, 5):
            with self.subTest(check=check), tempfile.TemporaryDirectory() as temporary:
                invoke, preimage, _ = self.installer_fixture(Path(temporary))
                result, log = invoke(fail_check=check)
                self.assertEqual(result.returncode, 1, result.stderr)
                self.assertIn('PARKED_QUEUE_CHANGED', result.stderr)
                self.assertNotIn('PARKED_QUEUE_VERIFIED', result.stdout)
                self.assertEqual('deploy:prepare-preflight' in log, check == 5)
                self.assertEqual((preimage / 'upgrade-started.sha256').is_file(), check == 5)

    def test_graphical_upgrade_uses_same_readbacks_and_preimage_as_cli(self):
        for check in (0, 2, 5):
            outcomes = []
            for graphical in (False, True):
                with self.subTest(check=check, graphical=graphical), tempfile.TemporaryDirectory() as temporary:
                    invoke, preimage, _ = self.installer_fixture(Path(temporary))
                    result, log = invoke(fail_check=check, wizard_upgrade=graphical)
                    self.assertEqual(result.returncode, 1 if check else 0, result.stderr)
                    outcomes.append((log, result.stdout, (preimage / "upgrade-started.sha256").exists()))
            self.assertEqual(outcomes[0], outcomes[1])

    def test_graphical_readback_checks_queue_before_and_after_without_reapplying(self):
        for interruption, code in (("after-upgrade", 0), ("before-upgrade", 76)):
            with self.subTest(interruption=interruption), tempfile.TemporaryDirectory() as temporary:
                invoke, _, _ = self.installer_fixture(Path(temporary), interruption=interruption)
                self.assertEqual(invoke()[0].returncode, 75)
                for _ in range(2):
                    result, calls = invoke(wizard_readback=True)
                    self.assertEqual(result.returncode, code, result.stderr)
                    self.assertEqual(calls, ["queue:verify", "deploy:readback"] + (
                        ["queue:verify"] if code == 0 else []))
                    self.assertEqual("PARKED_QUEUE_VERIFIED" in result.stdout, code == 0)

    def test_interrupted_upgrade_readback_reuses_saved_evidence_without_retry(self):
        for interruption, readback_code in (('before-upgrade', 76), ('after-upgrade', 0)):
            with self.subTest(interruption=interruption), tempfile.TemporaryDirectory() as temporary:
                invoke, preimage, source_receipt = self.installer_fixture(Path(temporary), interruption=interruption)
                interrupted, calls = invoke()
                self.assertEqual(interrupted.returncode, 75, interrupted.stderr)
                self.assertIn('Keep maintenance enabled until readback succeeds', interrupted.stderr)
                self.assertEqual(calls.count('deploy:upgrade'), int(interruption == 'after-upgrade'))
                self.assertIn('deploy:prepare-preflight', calls)
                self.assertNotIn('deploy:readback', calls)
                pinned = {path.name: path.read_bytes() for path in preimage.iterdir() if path.is_file()}
                source_receipt.unlink()
                recovered, calls = invoke('readback', recover=True)
                self.assertEqual(recovered.returncode, readback_code, recovered.stderr)
                self.assertEqual(calls, ['queue:verify', 'deploy:readback'] + (
                    ['queue:verify'] if readback_code == 0 else []))
                self.assertEqual('PARKED_QUEUE_VERIFIED' in recovered.stdout, readback_code == 0)
                self.assertEqual(
                    {path.name: path.read_bytes() for path in preimage.iterdir() if path.is_file()}, pinned)

    def test_recovery_rejects_mixed_inputs_and_unconfirmed_intent(self):
        with tempfile.TemporaryDirectory() as temporary:
            invoke, preimage, _ = self.installer_fixture(Path(temporary), interruption='after-upgrade')
            self.assertEqual(invoke()[0].returncode, 75)
            for action, extra in (
                ('upgrade', ()), ('readback', ('--render-sha256', 'd' * 64)),
                ('readback', ('--render', str(preimage / 'candidate-render.yaml'))),
                ('readback', ('--expected-cluster-uid', '33333333-3333-3333-3333-333333333333')),
            ):
                with self.subTest(action=action, extra=extra):
                    result, calls = invoke(action, recover=True, extra=extra)
                    self.assertEqual(result.returncode, 1)
                    self.assertEqual(calls, [])
            (preimage / 'upgrade-started.sha256').unlink()
            result, calls = invoke('readback', recover=True)
            self.assertEqual(result.returncode, 1)
            self.assertIn('Guarded upgrade recovery', result.stderr)
            self.assertEqual(calls, [])

    def test_recovery_rejects_changed_preimage_bytes_and_linked_digests(self):
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            invoke, preimage, _ = self.installer_fixture(directory, interruption='after-upgrade')
            self.assertEqual(invoke()[0].returncode, 75)
            for name in ('candidate-render.yaml', 'bootstrap-completion-input.json', 'parked-queue.json'):
                with self.subTest(name=name):
                    path = preimage / name
                    original = path.read_bytes()
                    path.write_bytes(original + b'\n')
                    result, calls = invoke('readback', recover=True)
                    self.assertNotEqual(result.returncode, 0)
                    self.assertEqual(calls, [])
                    path.write_bytes(original)
            digest = preimage / 'bootstrap-completion-input.sha256'
            outside = directory / 'copied-digest'
            digest.rename(outside)
            digest.symlink_to(outside)
            result, calls = invoke('readback', recover=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn('Guarded upgrade recovery', result.stderr)
            self.assertEqual(calls, [])


if __name__ == '__main__':
    unittest.main()
