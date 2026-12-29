"""Проверяет настоящие shell entrypoints: optional upgrade не повторяет исторические effects."""
import os
import json
import hashlib
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
import yaml
from test_bootstrap_upgrade import fixture

ROOT = Path(__file__).resolve().parents[2]
TEXT = (ROOT/'tools/install/deploy-platform.sh').read_text()
FUNCTION = 'apply_job() {' + TEXT.split('apply_job() {',1)[1].split('\nwait_job_terminal()',1)[0]


class Tests(unittest.TestCase):
    def test_isolated_model_catalog_guard_uses_verified_render_and_target_before_mutation(self):
        guard = '# Отдельный каталог нельзя применять' + TEXT.split(
            '# Отдельный каталог нельзя применять', 1)[1].split('\n# Только проверенная квитанция', 1)[0]
        self.assertLess(TEXT.index(guard), TEXT.index('adoption_result=$(verify_migration_adoption'))
        self.assertLess(TEXT.index(guard), TEXT.index('apply_render custom-resource-definitions'))
        setup = r'''
set -euo pipefail
repository_root=/synthetic
render_file=/synthetic/verified-render.yaml
context=synthetic-context
kubeconfig_arguments=(--kubeconfig /synthetic/kubeconfig)
fail(){ printf '%s\n' "$*" >&2; exit 42; }
yq(){
  [[ "$1" == -N && "$2" == -r && "$3" == *'has("kodex.dev/model-provider-catalog-delivery")'* && "$4" == "$render_file" ]] || exit 91
  printf '%s' "$delivery_target"
}
python3(){
  [[ "$*" == '-B /synthetic/tools/install/model-provider.py check-installation --render /synthetic/verified-render.yaml --context synthetic-context --kubeconfig /synthetic/kubeconfig' ]] || exit 90
  printf 'guard\n'
  [[ "$legacy" != true ]]
}
'''
        for mode in ('prepare-preflight', 'preflight', 'defer-public-tls', 'apply', 'upgrade',
                     'resume-authority-bootstrap', 'resume-authority-published', 'resume-workloads', 'readback'):
            for delivery_target, legacy in (('', 'true'), ('egress-gateway', 'false'), ('egress-gateway', 'true')):
                with self.subTest(mode=mode, delivery_target=delivery_target, legacy=legacy):
                    result = subprocess.run(['bash'], input=setup + '\n' + guard, text=True, capture_output=True,
                                            timeout=5, env={**os.environ, 'mode': mode, 'legacy': legacy,
                                                            'delivery_target': delivery_target})
                    called = mode != 'readback' and delivery_target
                    self.assertEqual(result.returncode, 42 if called and legacy == 'true' else 0, result.stderr)
                    self.assertEqual(result.stdout.strip(), 'guard' if called else '')

    def test_local_model_catalog_guard_checks_only_egress_deployment_apply_stages(self):
        source = (ROOT / 'tools/dev/deploy-local.sh').read_text()
        start = '# Проверяем переход каталога только при применении Deployment базового egress.'
        guard = start + source.split(start, 1)[1].split('\nfilter_render() {', 1)[0]
        self.assertLess(source.index('cp -- "$render_input" "$render"'), source.index(start))
        self.assertLess(source.index(start), source.index('apply_render() {'))
        setup = r'''
set -euo pipefail
script_directory=/synthetic/tools/dev
context=k3d-kodex
render=/synthetic/private-render.yaml
fail(){ printf '%s\n' "$*" >&2; exit 42; }
python3(){
  [[ "$*" == '-B /synthetic/tools/dev/../install/model-provider.py check-installation --render /synthetic/private-render.yaml --context k3d-kodex' ]] || exit 90
  printf 'guard\n'
  [[ "$legacy" != true ]]
}
'''
        for stage, workload, writes_egress in (('full', '', True), ('core', '', True),
                ('core', 'egress-gateway', True), ('core', 'staff-control-center', False),
                ('core', 'control-plane', False), ('core', 'secret-broker', False),
                ('migrate', 'control-plane-migrate', False), ('migrate', '', False), ('data', '', False),
                ('network', '', False), ('integration-egress', '', False), ('supply-chain', '', False),
                ('supply-chain-quiesce', '', False), ('builder-runtime', '', False), ('runtime-rbac', '', False)):
            for mode in ('apply', 'readback'):
                for legacy in ('false', 'true'):
                    with self.subTest(stage=stage, workload=workload, mode=mode, legacy=legacy):
                        env = {**os.environ, 'mode': mode, 'stage': stage, 'selected_workload': workload, 'legacy': legacy}
                        result = subprocess.run(['bash'], input=setup + '\n' + guard, text=True, capture_output=True,
                                                timeout=5, env=env)
                        called = writes_egress and mode == 'apply'
                        self.assertEqual(result.returncode, 42 if called and legacy == 'true' else 0, result.stderr)
                        self.assertEqual(result.stdout.strip(), 'guard' if called else '')

    def test_receipt_selects_one_materializer_from_verified_snapshot_before_mutations(self):
        block = 'materializer_job_name=release-artifact-materializer' + TEXT.split(
            'materializer_job_name=release-artifact-materializer', 1)[1].split('\nrender_filter() {', 1)[0]
        setup = r'''
set -euo pipefail
repository_root=/synthetic
render_file=/synthetic/verified-render.yaml
fail(){ printf '%s\n' "$*" >&2; exit 42; }
python3(){
  [[ "$*" == '-B /synthetic/tools/install/release_materializer.py --render /synthetic/verified-render.yaml' ]] || exit 90
  printf 'select\n' >&2
  [[ "$selected_name" != REJECT ]] || return 1
  printf '%s\n' "$selected_name"
}
'''
        for receipt in (False, True):
            for name in ('release-artifact-materializer', 'release-materializer-' + 'a' * 40,
                         'release-materializer-' + 'a' * 39, 'foreign-job', 'REJECT',
                         'release-artifact-materializer\nrelease-materializer-' + 'b' * 40):
                with self.subTest(receipt=receipt, name=name):
                    arguments = '(--bootstrap-completion-receipt synthetic)' if receipt else '()'
                    script = setup + '\ncompletion_arguments=' + arguments + '\n' + block + '\nprintf "%s\\n" "$materializer_job_name"\n'
                    result = subprocess.run(['bash'], input=script, text=True, capture_output=True, timeout=5,
                                            env={**os.environ, 'selected_name': name})
                    valid = name in ('release-artifact-materializer', 'release-materializer-' + 'a' * 40)
                    self.assertEqual(result.returncode, 0 if valid or not receipt else 42, result.stderr)
                    self.assertEqual(result.stderr.splitlines().count('select'), int(receipt))
                    if result.returncode == 0:
                        self.assertEqual(result.stdout.strip(), name if receipt else 'release-artifact-materializer')
        selection = TEXT.index('materializer_job_name=release-artifact-materializer')
        self.assertLess(selection, TEXT.index('if [[ "$mode" == defer-public-tls ]]; then'))
        self.assertLess(selection, TEXT.index('if [[ "$mode" == prepare-preflight ]]; then', selection))

    def test_upgrade_versioned_materializer_reuses_or_creates_selected_job_and_requires_same_readback(self):
        selection = 'materializer_job_name=release-artifact-materializer' + TEXT.split(
            'materializer_job_name=release-artifact-materializer', 1)[1].split('\nrender_filter() {', 1)[0]
        workloads = 'apply_workloads_after_authority() {' + TEXT.split(
            'apply_workloads_after_authority() {', 1)[1].split('\nif [[ "$mode" == prepare-preflight', 1)[0]
        readback = 'for job_name in ' + TEXT.split('for job_name in ', 1)[1].split('\nfailing_pods=', 1)[0]
        setup = r'''
set -euo pipefail
repository_root=/synthetic
render_file=/synthetic/verified-render.yaml
context=synthetic
namespace=kodex-system
mode=upgrade
profile_mode=portable
clamav_storage_profile=shared-rwx
completion_arguments=(--bootstrap-completion-receipt synthetic)
fail(){ printf '%s\n' "$*" >&2; exit 42; }
python3(){
  case "$1" in
    -B)
      case "$2" in
        */release_materializer.py)
          [[ "$*" == '-B /synthetic/tools/install/release_materializer.py --render /synthetic/verified-render.yaml' ]] || exit 90
          printf 'select\n' >>"$temporary_directory/calls"
          printf '%s\n' "$selected_name" ;;
        */provider_probe_rollout.py)
          [[ "$3" == owners || "$3" == gateway ]] || exit 94
          printf 'probe:%s\n' "$3" >>"$temporary_directory/calls"
          [[ "$3" != "$phase_failure" ]] ;;
        *) exit 93 ;;
      esac ;;
    */authority_registry.py)
      [[ "${*: -1}" == "$selected_name" ]] || exit 91
      printf 'existing:%s\n' "${*: -1}" >>"$temporary_directory/calls"
      [[ "$synthetic_presence" != REJECT ]] || return 1
      printf '%s\n' "$synthetic_presence" ;;
    */provider-bootstrap.py) [[ "$2" == recover ]] || exit 92 ;;
    *) exit 93 ;;
  esac
}
yq(){ [[ "$JOB_NAME" == "$selected_name" ]] || exit 94; printf 'selected-manifest\n'; }
portable_apply_file(){ printf 'apply:%s\n' "$(cat "$1")" >>"$temporary_directory/calls"; }
wait_job_terminal(){ [[ "$1" == "$selected_name" ]] || exit 95; printf 'wait:%s\n' "$1" >>"$temporary_directory/calls"; }
kubectl(){
  if [[ "$*" == *'rollout status '* ]]; then return; fi
  [[ "$*" == *"get job/$selected_name -o jsonpath="* ]] || exit 96
  printf 'readback:%s\n' "$selected_name" >>"$temporary_directory/calls"
  printf '1'
}
ensure_email_projection_secret(){ :; }
apply_render(){ printf 'render:%s\n' "$1" >>"$temporary_directory/calls"; }
wait_workloads(){ :; }
prune_role_environment_configmaps(){ :; }
'''
        selected = 'release-materializer-' + 'b' * 40
        stages = ['render:workloads', 'probe:owners', 'render:provider-probe-api',
                  'probe:gateway', 'render:provider-probe-client']
        for presence, stopped in [(value, '') for value in ('PRESENT', 'ABSENT', 'UNKNOWN', 'REJECT')] + [
            ('PRESENT', 'owners'), ('PRESENT', 'gateway')
        ]:
            with self.subTest(presence=presence, stopped=stopped), tempfile.TemporaryDirectory() as directory:
                script = setup + selection + '\n' + FUNCTION + '\n' + workloads + '\napply_workloads_after_authority\n' + readback
                result = subprocess.run(['bash'], input=script, text=True, capture_output=True, timeout=5,
                    env={**os.environ, 'temporary_directory': directory, 'selected_name': selected,
                         'synthetic_presence': presence, 'phase_failure': stopped})
                calls = (Path(directory) / 'calls').read_text().splitlines()
                expected = ['select']
                if stopped:
                    expected += stages[:stages.index('probe:' + stopped) + 1]
                else:
                    expected += stages + ['existing:' + selected]
                if not stopped and presence in ('PRESENT', 'ABSENT'):
                    if presence == 'ABSENT': expected.append('apply:selected-manifest')
                    expected += ['wait:' + selected, 'readback:' + selected]
                self.assertEqual(result.returncode, 0 if not stopped and presence in ('PRESENT', 'ABSENT') else 42, result.stderr)
                self.assertEqual(calls, expected)

    def test_upgrade_never_reconciles_versioned_materializer_script_by_deleting_it(self):
        function = 'reconcile_immutable_configmaps() {' + TEXT.split(
            'reconcile_immutable_configmaps() {', 1)[1].split('\nprune_role_environment_configmaps()', 1)[0]
        setup = r'''
set -euo pipefail
namespace=kodex-system
context=synthetic
render_file=/synthetic/not-opened
yq(){ printf '%s\n' "$script_name"; }
kubectl(){ printf 'query\n' >>"$test_calls"; [[ "$*" == *" --ignore-not-found -o json" ]]; }
'''
        for mode in ('upgrade', 'apply'):
            with self.subTest(mode=mode), tempfile.TemporaryDirectory() as directory:
                calls = Path(directory) / 'calls'
                result = subprocess.run(['bash'], input=setup + function + '\nreconcile_immutable_configmaps\n',
                    env={**os.environ, 'mode': mode, 'script_name': 'kodex-materializer-script-' + 'a' * 24,
                         'test_calls': str(calls)}, capture_output=True, text=True, timeout=5)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(calls.exists(), mode == 'apply')

    def test_stock_upgrade_excludes_authority_registry_and_publisher_from_the_write_manifest(self):
        function = 'apply_render() {' + TEXT.split('apply_render() {',1)[1].split('\nwait_statefulset()',1)[0]
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)/'source.yaml'
            registry = 'internal-rpc-authority-publisher-target-registry'
            publisher = 'internal-rpc-authority-publisher'
            desired = [('ConfigMap',registry,'kodex-system'), ('Deployment',publisher,'kodex-system'),
                       ('Deployment','synthetic-control-plane','kodex-system'), ('Deployment',publisher,'synthetic')]
            path.write_text(yaml.safe_dump_all([
                {'kind':kind,'metadata':{'name':name,'namespace':namespace}} for kind,name,namespace in desired]))
            setup = r'''
set -euo pipefail
profile_mode=portable
render_filter() {
  yq "$2" "$test_render" >"$test_output"
  printf '%s\n' "$test_output"
}
portable_apply_file() { cat "$1"; }
'''
            for mode, expected in (('upgrade',desired[2:]), ('apply',desired)):
                with self.subTest(mode=mode):
                    result = subprocess.run(['bash'],input=setup+function+'\napply_render synthetic ". | select(.kind != null)"\n',
                        env={**os.environ,'mode':mode,'test_render':str(path),'test_output':str(Path(directory)/'out.yaml')},
                        capture_output=True,text=True,timeout=5)
                    self.assertEqual(result.returncode,0,result.stderr)
                    actual = [(r['kind'],r['metadata']['name'],r['metadata']['namespace'])
                              for r in yaml.safe_load_all(result.stdout)]
                    self.assertEqual(actual,expected)

    def test_stock_upgrade_never_queries_authority_registry_for_immutable_replacement(self):
        function = 'reconcile_immutable_configmaps() {' + TEXT.split('reconcile_immutable_configmaps() {',1)[1].split('\nprune_role_environment_configmaps()',1)[0]
        setup = r'''
set -euo pipefail
namespace=kodex-system
context=synthetic
render_file=/synthetic/not-opened
yq(){ printf '%s\n' internal-rpc-authority-publisher-target-registry; }
kubectl(){ printf '%s\n' "${3:-}" >>"$test_calls"; [[ "$*" == *" --ignore-not-found -o json" ]]; }
'''
        with tempfile.TemporaryDirectory() as directory:
            calls = Path(directory)/'calls'
            for mode, wanted in (('upgrade',False), ('apply',True)):
                if calls.exists(): calls.unlink()
                result = subprocess.run(['bash'],input=setup+function+'\nreconcile_immutable_configmaps\n',
                    env={**os.environ,'mode':mode,'test_calls':str(calls)}, capture_output=True,text=True,timeout=5)
                self.assertEqual(result.returncode,0,result.stderr)
                self.assertEqual(calls.exists(),wanted)

    def test_final_readback_retains_the_verified_upgrade_completion_receipt(self):
        block=TEXT.rsplit('if [[ -n "${profile_mode:-}" ]]; then',1)[1].split('\nfi',1)[0]
        expected=['--bootstrap-completion-receipt','/synthetic/composite.json',
                  '--bootstrap-completion-sha256','a'*64,'--allow-reconciled-bootstrap-completion']
        for arguments in ([],expected):
            setup='set -euo pipefail\nrepository_root=/synthetic\ncontext=synthetic\nrender_file=/synthetic/render.yaml\ncompletion_arguments=('+ ' '.join(arguments)+')\ntimeout(){ shift; "$@"; }\npython3(){ printf "%s\\n" "$@"; }\n'
            result=subprocess.run(['bash'],input=setup+block,text=True,capture_output=True,timeout=5)
            self.assertEqual(result.returncode,0,result.stderr)
            self.assertEqual(result.stdout.splitlines(),['/synthetic/tools/install/portable_state.py','readback',
                '--context','synthetic','--render','/synthetic/render.yaml']+arguments)

    def test_public_tls_rejects_failed_san_and_dns_reads_with_partial_stdout(self):
        functions = TEXT[TEXT.index('canonical_address_list() {'):TEXT.index('if [[ "$mode" == defer-public-tls ]]; then')]
        setup = r'''
set -euo pipefail
context=fixture
temporary_directory="$HOME"
render_file="$HOME/render"
export KODEX_DEPLOY_PUBLIC_CERTIFICATE_NAME=fixture
KODEX_PUBLIC_TLS_ALLOWED_IPV4_ADDRESSES=192.0.2.1
KODEX_PUBLIC_TLS_ALLOWED_IPV6_ADDRESSES=2001:db8::1
fail(){ printf '%s\n' "$*" >&2; exit 42; }
kubectl(){
  [[ "$*" == '--context fixture get clusterissuer.cert-manager.io/fixture -o json' ]] || exit 91
  printf '{"apiVersion":"cert-manager.io/v1","kind":"ClusterIssuer","metadata":{"name":"fixture"},"status":{"conditions":[{"type":"Ready","status":"True"}]}}\n'
}
timeout(){ shift; "$@"; }
dig(){
  if [[ "$scenario" == split ]]; then
    [[ "$4 $5" != 'A recovery.example.org' && "$4 $5" != 'AAAA control.example.org' ]] || return 0
  fi
  case "$4" in A) echo 192.0.2.1 ;; AAAA) echo 2001:db8::1 ;; *) exit 92 ;; esac
}
curl(){
  while [[ "$1" != --resolve ]]; do shift; done
  printf '%s\n' "$2" >&3
  printf 404
}
jq(){
  if [[ "$scenario" == sans && "$2" == '.spec.dnsNames[]' ]]; then
    printf 'control.example.org\n'
    return 1
  fi
  command jq "$@"
}
python3(){
  command python3 "$@" || return 1
  if [[ "$1" == -c && "$scenario" == "dns-$3" ]]; then return 1; fi
}
sort(){
  command sort "$@" || return 1
  if [[ "$scenario" == sort ]]; then return 1; fi
}
exec 3>&1
public_tls_preflight
'''
        hosts = ['control.example.org', 'recovery.example.org']
        endpoints = [f'{host}:80:{ip}' for host in hosts for ip in ('192.0.2.1', '[2001:db8::1]')]
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root/'check.sh').write_text(functions + setup)
            (root/'dns-address-normalization.sh').write_bytes((ROOT/'tools/install/dns-address-normalization.sh').read_bytes())
            (root/'render').write_text(yaml.safe_dump(dict(apiVersion='cert-manager.io/v1', kind='Certificate',
                metadata=dict(namespace='kodex-system', name='fixture', labels={
                    'app.kubernetes.io/part-of': 'kodex', 'kodex.dev/owner-intent': 'true'}),
                spec=dict(dnsNames=hosts, issuerRef=dict(name='fixture', kind='ClusterIssuer')))))
            for scenario in ('sans', 'dns-4', 'dns-6', 'sort', 'both', 'split'):
                with self.subTest(scenario=scenario):
                    result = subprocess.run(['bash', str(root/'check.sh')], env=dict(
                        HOME=directory, PATH=os.environ['PATH'], scenario=scenario),
                        capture_output=True, text=True, timeout=5)
                    self.assertEqual(result.returncode, 0 if scenario in ('both', 'split') else 42, result.stderr)
                    expected = endpoints if scenario in ('both', 'sort') else endpoints[::3] if scenario == 'split' else []
                    self.assertEqual(result.stdout.splitlines(), expected)

    def test_provider_sandbox_resume_distinguishes_absent_profile_and_failed_selection(self):
        start = TEXT.index('  apply_render bootstrap-observability ')
        block = TEXT[start:TEXT.index('  if [[ "$clamav_storage_profile"', start)]
        setup = r'''
set -euo pipefail
repair_api_endpoints=false
fail(){ printf '%s\n' "$*" >&2; exit 42; }
yq(){
  command yq "$@" || return 1
  if [[ "$scenario" == failed ]]; then return 1; fi
}
apply_render(){
  [[ "$1" != bootstrap-observability ]] || return 0
  [[ "$1" == bootstrap-provider-sandbox ]] || exit 91
  command yq -N -r "$2 | .metadata.name" "$render_file"
}
'''
        binding = 'runtime-role-pod-exact-secret-projection'
        for scenario in ('failed', 'present', 'absent'):
            with self.subTest(scenario=scenario), tempfile.TemporaryDirectory() as directory:
                render = Path(directory)/'render'
                labels = {} if scenario == 'absent' else {'kodex.dev/provider-sandbox-profile': 'v1'}
                render.write_text(yaml.safe_dump_all([
                    dict(kind='ConfigMap', metadata=dict(name='fixture', labels=labels)),
                    dict(kind='ConfigMap', metadata=dict(name='unrelated')),
                    dict(kind='ValidatingAdmissionPolicyBinding', metadata=dict(name=binding)),
                ]))
                result = subprocess.run(['bash'], input=setup + block + '\necho continued\n',
                    env=dict(PATH=os.environ['PATH'], render_file=str(render), scenario=scenario),
                    capture_output=True, text=True, timeout=5)
                self.assertEqual(result.returncode, 42 if scenario == 'failed' else 0, result.stderr)
                expected = {'failed': [], 'absent': ['continued'], 'present': ['fixture', binding, 'continued']}
                self.assertEqual(result.stdout.splitlines(), expected[scenario])

    def test_denied_context_job_or_render_cannot_confirm_success_with_stdout(self):
        setup = r'''
set -euo pipefail
context=fixture
namespace=kodex-system
temporary_directory="$HOME"
materializer_job_name=synthetic
completion_arguments=(--bootstrap-completion-receipt receipt)
render_file=fixture
fail(){ printf '%s\n' "$*" >&2; exit 42; }
denied(){ printf '403 private diagnostic\n' >&2; return 1; }
kubectl(){
  case "$*" in
    "config current-context") printf 'fixture\n' ;;
    *' get job/synthetic '*) printf '1\n' ;;
    *) exit 91 ;;
  esac
  denied
}
yq(){ printf 'partial manifest\n'; denied; }
'''
        checks = {
            'context': TEXT[TEXT.index('  kubeconfig_arguments=(--kubeconfig "$kubeconfig")'):
                            TEXT.index('\nnamespace=kodex-system')].split('\nfi\n', 1)[1],
            'job': TEXT[TEXT.index('for job_name in '):TEXT.index('\nfailing_pods=')],
            'render': TEXT[TEXT.index('render_filter() {'):TEXT.index('portable_apply_file() {')]
                      + '\nmanifest=$(render_filter synthetic ".")\n',
        }
        for case, command in checks.items():
            with self.subTest(case=case), tempfile.TemporaryDirectory() as directory:
                result = subprocess.run(['bash'], input=setup + 'migration_adoption_dossier=\n' + command + '\n',
                    env=dict(PATH=os.environ['PATH'], HOME=directory), text=True, capture_output=True, timeout=5)
                self.assertEqual(result.returncode, 42, result.stderr)
                self.assertNotIn('private diagnostic', result.stderr)

    def test_role_catalog_pruning_requires_successful_full_list(self):
        function = TEXT[TEXT.index('prune_role_environment_configmaps() {'):
                        TEXT.index('reconcile_image_admission_policy_parameters() {')]
        setup = r'''
set -euo pipefail
context=fixture
namespace=kodex-system
render_file=fixture
selected=kodex-role-environments-aaaaaaaaaaaa
stale=kodex-role-environments-bbbbbbbbbbbb
fail(){ printf '%s\n' "$*" >&2; exit 42; }
yq(){ printf '%s\n' "$selected"; }
kubectl(){
  case "$*" in
    *" get deployment/control-plane "*)
      printf '{"items":[{"spec":{"template":{"spec":{"volumes":[{"name":"role-environments","configMap":{"name":"%s"}}]}}}}]}\n' "$selected" ;;
    *" get configmaps "*)
      printf '{"items":[{"metadata":{"name":"%s"}},{"metadata":{"name":"%s"}}]}\n' "$selected" "$stale"
      if [[ "$denied" == yes ]]; then printf '403 private diagnostic\n' >&2; return 1; fi ;;
    *" get configmap/$stale "*)
      printf '{"immutable":true,"metadata":{"labels":{"app.kubernetes.io/part-of":"kodex","kodex.dev/owner-intent":"true","app.kubernetes.io/name":"kodex-role-environments"}}}\n' ;;
    *" delete configmap/$stale "*) printf 'deleted\n' >&3 ;;
    *) exit 91 ;;
  esac
}
exec 3>&1
'''
        for denied in ('yes', 'no'):
            with self.subTest(denied=denied):
                result = subprocess.run(['bash'], input=setup + function + '\nprune_role_environment_configmaps\n',
                    env=dict(PATH=os.environ['PATH'], denied=denied), text=True, capture_output=True, timeout=5)
                self.assertEqual(result.stdout, '' if denied == 'yes' else 'deleted\n')
                self.assertEqual(result.returncode, 42 if denied == 'yes' else 0, result.stderr)
                self.assertNotIn('private diagnostic', result.stderr)

    def test_render_error_cannot_skip_or_partially_run_an_object_check(self):
        setup = r'''
set -euo pipefail
namespace=kodex-system
context=fixture
render_file=fixture
mode=apply
public_tls_mode=deferred
preflight_expression=
fail(){ printf '%s\n' "$*" >&2; exit 42; }
exec 3>&1
kubectl(){
  if [[ "$*" == *" api-versions" ]]; then printf 'v1\n'; return; fi
  printf 'called\n' >&3
}
yq(){
  if [[ "$case" == bundle && "$*" == *Certificate* ]]; then return 0; fi
  if [[ "$case" == versions ]]; then printf 'example.org/v1\n'
  elif [[ "$case" == workload ]]; then printf 'Deployment\tfixture\n'
  else printf 'fixture\n'; fi
  return 1
}
'''
        def function(name):
            start = TEXT.index(name + '() {')
            return TEXT[start:TEXT.index('\n}', start) + 2] + '\n' + name
        checks = {
            'immutable': function('reconcile_immutable_configmaps'),
            'certificate': function('wait_trust_material'),
            'bundle': function('wait_trust_material'),
            'workload': function('wait_workloads'),
            'versions': TEXT[TEXT.index('  served_api_versions='):TEXT.index("  preflight_expression+=')'")],
            'crds': TEXT[TEXT.index("  apply_render custom-resource-definitions "):
                         TEXT.index('\n  reconcile_image_admission_policy_parameters\n')],
        }
        for case, command in checks.items():
            with self.subTest(case=case):
                result = subprocess.run(['bash'], input=setup + 'apply_render(){ :; }\n' + command + '\n',
                    env=dict(PATH=os.environ['PATH'], case=case), text=True, capture_output=True, timeout=5)
                self.assertEqual(result.stdout, '')
                self.assertEqual(result.returncode, 42, result.stderr)

    def test_projection_wait_rejects_bad_enumeration_and_denied_secret_bytes(self):
        function = TEXT[TEXT.index('wait_authority_projections() {'):TEXT.index('wait_workloads() {')]
        setup = r'''
set -euo pipefail
context=fixture
namespace=kodex-system
temporary_directory="$HOME"
repository_root=fixture
render_file=fixture
projection_registry=fixture
fail(){ printf '%s\n' "$*" >&2; exit 42; }
python3(){ printf '{"secrets":[{"name":"fixture","dynamic":true,"items":[{"key":"issuance_directive_jti"}]}]}\n' >"$scoped_registry"; }
jq(){
  command jq "$@" || return 1
  if [[ "$scenario" == enumeration && "$1" == -r ]]; then return 1; fi
}
kubectl(){
  printf 'read\n' >&3
  printf '{"type":"Opaque","metadata":{"labels":{"app.kubernetes.io/managed-by":"internal-rpc-authority-publisher","app.kubernetes.io/part-of":"kodex"},"annotations":{"kodex.dev/secret-generation":"0"}}}\n'
  if [[ "$scenario" == denied ]]; then printf '403 private diagnostic\n' >&2; return 1; fi
}
sleep(){ SECONDS=9999; }
exec 3>&1
'''
        for scenario in ('enumeration', 'denied', 'ready'):
            with self.subTest(scenario=scenario), tempfile.TemporaryDirectory() as directory:
                result = subprocess.run(['bash'], input=setup + function + '\nwait_authority_projections all\n',
                    env=dict(PATH=os.environ['PATH'], HOME=directory, scenario=scenario),
                    capture_output=True, text=True, timeout=5)
                self.assertEqual(result.stdout, '' if scenario == 'enumeration' else 'read\n')
                self.assertEqual(result.returncode, 0 if scenario == 'ready' else 42, result.stderr)
                self.assertNotIn('private diagnostic', result.stderr)

    def test_system_assistant_readback_uses_exact_leader_without_corrupting_json(self):
        function='wait_system_assistant() {'+TEXT.split('wait_system_assistant() {',1)[1].split('\n}',1)[0]+'\n}'
        for scenario in ('ready','empty-first','foreign-first','invalid','forward-ready','forward-retry',
                         'denied-pod','denied-pvc','denied-lease','denied-list','partial-list'):
            with self.subTest(scenario=scenario),tempfile.TemporaryDirectory()as directory:
                script=r'''
set -euo pipefail
context=synthetic
namespace=kodex-system
runtime_namespace=kodex-runtime
repository_root=/synthetic
fail(){ printf '%s\n' "$*" >&2; exit 42; }
sleep(){
  printf 'wait\n' >>"$HOME/calls"
  if [[ "$scenario" == denied-* ]]; then SECONDS=9999; fi
}
response(){
  if [[ "$scenario" == "denied-$1" || "$scenario" == partial-list && "$1" == list && ! -e "$HOME/retried" ]]; then
    : >"$HOME/retried"
    printf '403 private diagnostic\n' >&2
    return 1
  fi
}
python3(){
  [[ "$*" == '/synthetic/tools/install/assistant_readback.py --context synthetic --pod synthetic-controller --pod-uid synthetic-leader' ]] || return 23
  printf 'forward\n' >>"$HOME/calls"
  if [[ "$scenario" == forward-retry && ! -e "$HOME/first-forward" ]]; then
    : >"$HOME/first-forward"; return 1
  fi
  printf 'leader-ready\n' >>"$HOME/calls"
}
kubectl(){
  case "$*" in
    *'get pod/system-assistant-warm -o json')
      printf '%s\n' '{"status":{"conditions":[{"type":"Ready","status":"True"}]},"spec":{"volumes":[{"name":"session","persistentVolumeClaim":{"claimName":"synthetic-session"}}]}}'; response pod ;;
    *'get pvc/synthetic-session -o json')
      printf '%s\n' '{"status":{"phase":"Bound"},"spec":{"storageClassName":"synthetic"}}'; response pvc ;;
    *'get lease/runtime-controller-leader -o jsonpath='*) printf '%s' synthetic-leader; response lease ;;
    *'get pods -l app.kubernetes.io/name=runtime-controller -o json')
      if [[ ! -e "$HOME/first-list" ]]; then
        : >"$HOME/first-list"
        case "$scenario" in
          empty-first) return 1 ;;
          foreign-first) printf '%s\n' '{"items":[{"metadata":{"uid":"foreign","name":"foreign"}}]}'; return ;;
          invalid) printf '%s\n' '{invalid'; return ;;
        esac
      fi
      printf '%s\n' '{"items":[{"metadata":{"uid":"foreign","name":"foreign"}},{"metadata":{"uid":"synthetic-leader","name":"synthetic-controller"}}]}'; response list ;;
    *'get --raw /api/v1/namespaces/kodex-system/pods/synthetic-controller:9090/proxy/assistant/readyz')
      printf 'leader-ready\n' >>"$HOME/calls" ;;
    *) printf 'unexpected-command\n' >>"$HOME/calls"; return 23 ;;
  esac
}
'''
                result=subprocess.run(['bash'],input=script+'\n'+function+'\nwait_system_assistant\n',
                    text=True,capture_output=True,timeout=10,
                    env={'PATH':os.environ['PATH'],'HOME':directory,'LANG':'C','scenario':scenario,
                         'assistant_readback_transport':'port-forward'if scenario.startswith('forward-')else'api-proxy'})
                path=Path(directory)/'calls';calls=path.read_text().splitlines()if path.exists()else[]
                self.assertNotIn('private diagnostic',result.stderr)
                if scenario.startswith('denied-'):
                    self.assertEqual(result.returncode,42,result.stderr)
                    self.assertEqual(calls,['wait'])
                elif scenario=='invalid':
                    self.assertNotEqual(result.returncode,0);self.assertNotIn('leader-ready',calls)
                else:
                    self.assertEqual(result.returncode,0,result.stderr)
                    expected={'partial-list':['wait','leader-ready'],'forward-ready':['forward','leader-ready'],
                              'forward-retry':['forward','wait','forward','leader-ready']}
                    self.assertEqual(calls,expected.get(scenario,['wait','leader-ready']if scenario.endswith('-first')else['leader-ready']))

    def test_unknown_assistant_transport_is_rejected_before_cluster_access(self):
        for name in ('portable-release.sh','deploy-platform.sh'):
            result=subprocess.run(['bash',str(ROOT/'tools/install'/name),'--mode','readback',
                '--context','synthetic','--assistant-readback-transport','unsafe'],
                capture_output=True,text=True,timeout=5)
            self.assertNotEqual(result.returncode,0)
            self.assertIn('assistant readback transport is invalid',result.stderr)

    def test_release_reconciliation_distinguishes_denied_and_absent(self):
        sections = (('reconcile_immutable_configmaps', 'prune_role_environment_configmaps'),
                    ('reconcile_image_admission_policy_parameters', 'wait_trust_material'),
                    ('public_tls_descendant_count', 'defer_public_tls'))
        functions = '\n'.join(TEXT[TEXT.index(start+'() {'):TEXT.index(end+'() {')] for start, end in sections)
        setup = r'''
set -euo pipefail
context=fixture
namespace=kodex-system
profile_mode=
public_certificate_name=fixture
fail(){ printf '%s\n' "$*" >&2; exit 42; }
kubectl(){
  case "$*" in
    *" delete "*) printf 'deleted\n' >>"$HOME/calls"; return 0 ;;
    *" get validatingadmissionpolicybinding."*)
      if [[ -e "$HOME/calls" ]]; then kind=readback; else kind=binding; fi ;;
    *" get customresourcedefinition/"*) kind=crd ;;
    *" get imageadmissionpolicyparameters."*) kind=parameter ;;
    *" get configmap/"*) kind=configmap ;;
    *" get certificate/"*) kind=certificate ;;
    *" get certificaterequests."*) kind=descendants ;;
    *) exit 91 ;;
  esac
  if [[ "$denied" == "$kind" ]]; then
    printf 'private diagnostic\n' >&2
    [[ "$kind" != descendants ]] || printf '{"items":[]}\n'
    return 1
  fi
  if [[ "$kind" == binding && "$denied" != bootstrap ]]; then cat "$HOME/binding"; return 0; fi
  if [[ "$kind" == crd && "$denied" != missing_crd || "$kind" == parameter && "$denied" == active ]]; then
    printf '%s\n' "$kind"
    return 0
  fi
  if [[ "$kind" == descendants ]]; then printf '{"items":[]}\n'; return 0; fi
  [[ " $* " == *' --ignore-not-found '* ]] || return 1
}
'''
        checks = {
            'reconcile_immutable_configmaps': ('configmap',),
            'reconcile_image_admission_policy_parameters': ('parameter',),
            'prepare_image_admission_preflight': ('binding', 'parameter', 'crd', 'readback'),
            'retire_owner_managed_public_certificate': ('certificate', 'descendants'),
            'verify_public_tls_deferred': ('certificate', 'descendants'),
        }
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            binding = dict(apiVersion='admissionregistration.k8s.io/v1', kind='ValidatingAdmissionPolicyBinding',
                           metadata=dict(name='kodex-image-admission-controller-jobs'), spec=dict(matchResources={}))
            (root/'binding').write_text(json.dumps(binding))
            (root/'render').write_text(yaml.safe_dump_all([binding, dict(kind='ConfigMap', immutable=True,
                metadata=dict(namespace='kodex-system', name='synthetic'))]))
            for name, failures in checks.items():
                valid = ('bootstrap', 'upgrade') if name.startswith('reconcile_') else ('bootstrap',)
                if name == 'prepare_image_admission_preflight':
                    valid += ('stale', 'missing_crd', 'active')
                for scenario in (*failures, *valid):
                    with self.subTest(name=name, scenario=scenario):
                        calls = root/'calls'
                        calls.unlink(missing_ok=True)
                        result = subprocess.run(['bash'], input=setup + functions + '\n' + name + '\n',
                            env=dict(HOME=directory, PATH=os.environ['PATH'], denied=scenario,
                                     render_file=str(root/'render'), mode='upgrade' if scenario == 'upgrade' else 'apply'),
                            text=True, capture_output=True, timeout=5)
                        self.assertEqual(calls.exists(), name == 'prepare_image_admission_preflight'
                                         and scenario in ('readback', 'stale', 'missing_crd'))
                        self.assertEqual(result.returncode, 42 if scenario in failures else 0, result.stderr)
                        self.assertNotIn('private diagnostic', result.stderr)

    def test_release_seed_requires_confirmed_absence(self):
        functions = TEXT[TEXT.index('ensure_seed_secret() {'):TEXT.index('preflight_recreated_resources() {')]
        setup = r'''
set -euo pipefail
context=fixture
namespace=kodex-system
render_file="$temporary_directory/render.yaml"
fail(){ printf '%s\n' "$*" >&2; exit 42; }
kubectl(){
  if [[ "$*" == "--context fixture -n kodex-system get secret/$target"* ]]; then
    case "$reply" in
      denied) printf 'private diagnostic\n' >&2; return 1 ;;
      truncated) printf 'secret/%s\n' "$target"; return 1 ;;
      foreign) printf 'secret/foreign\n' ;;
      present) printf 'secret/%s\n' "$target" ;;
      absent) [[ "$*" == *" --ignore-not-found -o name" ]] || return 1 ;;
      *) exit 91 ;;
    esac
    return 0
  fi
  [[ "$*" == "--context fixture create "* ]] || exit 92
  printf '%s\n' "$*" >>"$temporary_directory/calls"
}
'''
        for mode in ('preflight', 'apply', 'upgrade'):
            for reply in ('denied', 'truncated', 'foreign', 'present', 'absent'):
                with self.subTest(mode=mode, reply=reply), tempfile.TemporaryDirectory() as directory:
                    target = 'internal-rpc-authority-snapshot'
                    root = Path(directory)
                    (root/'render.yaml').write_text(yaml.safe_dump(dict(apiVersion='v1', kind='Secret',
                        metadata=dict(namespace='kodex-system', name=target))))
                    script = setup + functions + f'\nensure_seed_secret {target}\n'
                    result = subprocess.run(['bash'], input=script, text=True, capture_output=True, timeout=5,
                        env=dict(PATH=os.environ['PATH'], mode=mode, temporary_directory=directory,
                                 target=target, reply=reply))
                    calls = root/'calls'
                    self.assertEqual(calls.exists(), reply == 'absent')
                    self.assertEqual(result.returncode, 0 if reply in ('present', 'absent') else 42, result.stderr)
                    self.assertNotIn('private diagnostic', result.stderr)
                    self.assertNotIn('foreign', result.stderr)
                    if calls.exists():
                        flags = ' --dry-run=server' if mode == 'preflight' else ''
                        self.assertEqual(calls.read_text().splitlines(), [
                            f'--context fixture create{flags} --field-manager=kodex-install -f {root}/seed-{target}.yaml'])
                        self.assertEqual(yaml.safe_load((root/f'seed-{target}.yaml').read_text()),
                                         yaml.safe_load((root/'render.yaml').read_text()))

    def test_email_projection_upgrade_and_preflight_require_existing_without_seed(self):
        function='ensure_email_projection_secret() {'+TEXT.split('ensure_email_projection_secret() {',1)[1].split('\n}',1)[0]+'\n}'
        for mode,arguments in [('upgrade','()'),('preflight','(--existing-only)'),('apply','()')]:
            script='set -euo pipefail\nrepository_root=/synthetic\nrender_file=/synthetic/render.yaml\ncontext=synthetic\nmode='+mode+'\nemail_projection_arguments='+arguments+'\npython3(){ printf "%s\\n" "$@"; }\nfail(){ exit 42; }\n'+function+'\nensure_email_projection_secret --dry-run\n'
            value=subprocess.run(['bash'],input=script,text=True,capture_output=True,timeout=10)
            self.assertEqual(value.returncode,0,value.stderr)
            self.assertEqual('--existing-only'in value.stdout.splitlines(),mode!='apply')
            self.assertIn('--dry-run',value.stdout.splitlines())

    def test_actual_prepare_cli_and_receipt_gate_never_access_cluster(self):
        with tempfile.TemporaryDirectory()as directory:
            root=Path(directory);_,_,previous,target,profile=fixture()
            for name,raw in [('previous.yaml',previous),('target.yaml',target),('profile.json',json.dumps(profile).encode())]:
                p=root/name;p.write_bytes(raw);p.chmod(0o600)
            binary=root/'bin';binary.mkdir();kubectl=binary/'kubectl'
            kubectl.write_text('#!/bin/sh\nprintf called > "$HOME/cluster-access"\nexit 23\n');kubectl.chmod(0o700)
            environment={'PATH':str(binary)+':'+os.environ['PATH'],'HOME':directory,'LANG':'C','PYTHONDONTWRITEBYTECODE':'1'}
            command=['python3',str(ROOT/'tools/install/bootstrap_upgrade.py')]
            value=subprocess.run(command+['prepare','--profile',str(root/'profile.json'),'--previous-render',str(root/'previous.yaml'),
                '--target-render',str(root/'target.yaml'),'--output',str(root/'upgrade.yaml')],env=environment,capture_output=True,text=True,timeout=10)
            self.assertEqual(value.returncode,0,value.stderr)
            self.assertTrue(any(r.get('kind')=='ConfigMap'and r['metadata']['name'].startswith('kodex-bootstrap-upgrade-')
                                for r in yaml.safe_load_all((root/'upgrade.yaml').read_text())))
            value=subprocess.run(command+['verify-apply','--render',str(root/'upgrade.yaml'),'--context','synthetic'],
                env=environment,capture_output=True,text=True,timeout=10)
            self.assertNotEqual(value.returncode,0);self.assertFalse((root/'cluster-access').exists())

    def test_upgrade_rejects_missing_explicit_receipt_before_cluster_access(self):
        for name in ('portable-release.sh','deploy-platform.sh'):
            value = subprocess.run(['bash',str(ROOT/'tools/install'/name),'--mode','upgrade','--context','synthetic',
                '--render','/synthetic/not-opened.yaml'],capture_output=True,text=True,
                env={'PATH':os.environ['PATH'],'HOME':'/synthetic','LANG':'C'},timeout=10)
            self.assertNotEqual(value.returncode,0)
            self.assertIn('upgrade requires',value.stderr)

    def test_resume_check_uses_verified_inputs_and_stops_before_writes(self):
        for stage, preflight, status in (
            ('published', 'preflight-published', 'PUBLISHED_AUTHORITY_RESUME_PREFLIGHT_PASSED'),
            ('bootstrap', 'preflight-resume', 'INITIAL_AUTHORITY_RESUME_PREFLIGHT_PASSED'),
            ('workloads', 'preflight-workloads', 'WORKLOAD_BOOTSTRAP_RESUME_PREFLIGHT_PASSED'),
        ):
            with self.subTest(stage=stage):
                self.check_resume_proof(stage, preflight, status)

    def check_resume_proof(self, stage, preflight, status):
        cluster_uid = '12345678-1000-4000-8000-0123456789ab'
        namespace_uid = '12345678-2000-4000-8000-0123456789ab'
        scenarios = ['matching', 'namespace-replaced', 'no-namespace-pin', 'with-preimage']
        if stage == 'workloads':
            scenarios.extend(['inventory-denied', 'inventory-changed', 'previous-changed', 'approved', 'changed-before-resume'])
        for scenario in scenarios:
            with self.subTest(scenario=scenario), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                render = root / 'render.yaml'
                render.write_text(yaml.safe_dump({
                    'kind': 'ConfigMap', 'metadata': {'name': 'kodex-installation-profile'},
                    'data': {'profile.json': '{"public_tls":{"mode":"external"}}'},
                }))
                receipt = root / 'receipt.json'
                receipt.write_text('fixture completion receipt\n')
                receipt.chmod(0o600)
                kubectl = root / 'kubectl'
                kubectl.write_text(r'''#!/bin/sh
case "$*" in
  'config current-context') printf 'synthetic\n' ;;
  *'get namespace kube-system '*) printf '%s' "$fixture_cluster" ;;
  *'get namespace kodex-system kodex-runtime '*) printf '{"items":[]}' ;;
  *'get namespace kodex-system '*)
    if { [ "$fixture_scenario" = namespace-replaced ] && [ -f "$fixture_dir/proof" ]; } ||
       { [ "$fixture_scenario" = changed-before-resume ] && [ -f "$fixture_dir/checked" ]; }; then
      printf '%s' "$fixture_cluster"
    else
      printf '%s' "$fixture_namespace"
    fi ;;
  *) printf 'unexpected kubectl\n' >>"$fixture_dir/calls"; exit 91 ;;
esac
''')
                python = root / 'python3'
                python.write_text(r'''#!/bin/sh
[ "$1" != -B ] || shift
case "$1" in
  -) cat >/dev/null; printf 'legacy\n' ;;
  */image_policy_inputs.py|*/portable_preflight.py|*/clamav_profile.py|*/ssh_identity_profile.py|*/ssh_qualification_profile.py|*/native_integration_egress.py|*/observability_qualification.py)
    printf '%s %s\n' "${1##*/}" "$2" >>"$fixture_dir/calls" ;;
  */portable_state.py)
    if [ "$2" = readback ]; then
      printf 'state-readback\n' >>"$fixture_dir/calls"
      exit 0
    fi
    [ "$2" = inventory ] && [ "$7" = --inventory ] || exit 95
    [ "$fixture_scenario" != inventory-denied ] || exit 96
    printf 'fixture inventory' > "$8" ;;
  */authority_registry.py)
    [ "$2" = "$fixture_preflight" ] && [ "$3" = --render ] && [ "$4" != "$fixture_dir/render.yaml" ] &&
      [ "$(sha256sum "$4" | cut -d' ' -f1)" = "$fixture_render_sha" ] &&
      [ "$5" = --context ] && [ "$6" = synthetic ] || exit 92
    if [ "$2" = preflight-workloads ]; then
      [ "$7" = --previous-render ] && [ "$8" != "$fixture_dir/render.yaml" ] &&
        [ "$(sha256sum "$8" | cut -d' ' -f1)" = "$fixture_render_sha" ] &&
        [ "$9" = --previous-render-sha256 ] && [ "${10}" = "$fixture_render_sha" ] &&
        [ "${11}" = --buildkit-runtime-profile ] && [ "${12}" = standard ] &&
        [ "${13}" = --preserve-observability-profile ] && [ "${14}" = --repair-egress-secret-access ] || exit 94
      shift 16
    fi
    [ "$7" = --bootstrap-completion-receipt ] && [ "$8" != "$fixture_dir/receipt.json" ] &&
      [ "$(sha256sum "$8" | cut -d' ' -f1)" = "$fixture_receipt_sha" ] &&
      [ "$9" = --bootstrap-completion-sha256 ] && [ "${10}" = "$fixture_receipt_sha" ] || exit 92
    printf 'proof\n' >>"$fixture_dir/calls"
    touch "$fixture_dir/proof"
    printf '{"status":"%s"}\n' "$fixture_status" ;;
  *) printf 'unexpected python3\n' >>"$fixture_dir/calls"; exit 93 ;;
esac
''')
                portable = root / 'tools/install/portable-release.sh'
                portable.parent.mkdir(parents=True)
                portable.write_bytes((ROOT / 'tools/install/portable-release.sh').read_bytes())
                platform = portable.with_name('deploy-platform.sh')
                platform.write_text(r'''#!/bin/sh
[ "$1" = --context ] && [ "$2" = synthetic ] && [ "$3" = --mode ] || exit 97
if [ "$4" = resume-workloads ]; then
  case " $* " in
    *" --previous-render "*" --previous-render-sha256 "*" --preserve-observability-profile --repair-egress-secret-access "*" --bootstrap-completion-sha256 "*) ;;
    *) exit 98 ;;
  esac
  printf 'updated' > "$fixture_dir/preimage/resource-inventory.json"
fi
printf 'phase-%s\n' "$4" >>"$fixture_dir/calls"
[ "$4" != preflight ] || touch "$fixture_dir/checked"
''')
                for executable in (kubectl, python, platform):
                    executable.chmod(0o700)
                render_sha = hashlib.sha256(render.read_bytes()).hexdigest()
                receipt_sha = hashlib.sha256(receipt.read_bytes()).hexdigest()
                env = {'PATH': str(root) + ':' + os.environ['PATH'], 'LANG': 'C', 'fixture_dir': directory,
                       'fixture_cluster': cluster_uid, 'fixture_namespace': namespace_uid, 'fixture_scenario': scenario,
                       'fixture_status': status, 'fixture_preflight': preflight,
                       'fixture_render_sha': render_sha, 'fixture_receipt_sha': receipt_sha}
                mode = 'resume-workloads' if stage == 'workloads' else 'resume-authority-' + stage
                command = ['bash', str(portable), '--mode', mode,
                           '--resume-check-only', '--render', str(render), '--render-sha256', render_sha,
                           '--context', 'synthetic', '--expected-cluster-uid', cluster_uid,
                           '--bootstrap-completion-receipt', str(receipt), '--bootstrap-completion-sha256', receipt_sha]
                if stage == 'workloads':
                    command.extend(['--previous-render', str(render), '--previous-render-sha256', render_sha,
                                    '--preserve-observability-profile', '--repair-egress-secret-access'])
                if scenario != 'no-namespace-pin':
                    command.extend(['--expected-installation-namespace', namespace_uid])
                if scenario == 'previous-changed':
                    command[command.index('--previous-render-sha256') + 1] = 'a' * 64
                applying = scenario in ('inventory-changed', 'approved', 'changed-before-resume')
                if applying:
                    command.remove('--resume-check-only')
                    expected = 'a' * 64 if scenario == 'inventory-changed' else hashlib.sha256(b'fixture inventory').hexdigest()
                    command.extend(['--expected-resume-inventory-sha256', expected])
                if applying or scenario == 'with-preimage':
                    command.extend(['--preimage-directory', str(root / 'preimage')])
                result = subprocess.run(command, env=env, capture_output=True, text=True, timeout=5)
                calls = (root / 'calls').read_text().splitlines() if (root / 'calls').exists() else []
                self.assertFalse(any(call.startswith('unexpected') for call in calls))
                self.assertEqual((root / 'preimage').exists(), applying)
                phases = [call for call in calls if call.startswith('phase-') or call == 'state-readback']
                if scenario == 'approved':
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertEqual(phases, ['phase-prepare-preflight', 'phase-preflight', 'phase-resume-workloads',
                                              'state-readback', 'phase-readback'])
                    self.assertEqual((root / 'preimage/resource-inventory.json').read_bytes(), b'updated')
                    self.assertEqual((root / 'preimage/reviewed-resource-inventory.json').read_bytes(), b'fixture inventory')
                    self.assertEqual((root / 'preimage/candidate-render.yaml').read_bytes(), render.read_bytes())
                    self.assertEqual((root / 'preimage/bootstrap-completion-input.json').read_bytes(), receipt.read_bytes())
                    continue
                if scenario == 'changed-before-resume':
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn('namespace UID mismatch', result.stderr)
                    self.assertEqual(phases, ['phase-prepare-preflight', 'phase-preflight'])
                    continue
                self.assertEqual(phases, [])
                if scenario == 'matching':
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertIn(status, result.stdout)
                    if stage == 'workloads':
                        self.assertEqual(json.loads(result.stdout)['inventorySHA256'], hashlib.sha256(b'fixture inventory').hexdigest())
                else:
                    self.assertNotEqual(result.returncode, 0)
                    self.assertNotIn(status, result.stdout)
                    if scenario == 'inventory-denied':
                        self.assertEqual(result.returncode, 96)
                    else:
                        reason = {'namespace-replaced': 'namespace UID mismatch', 'inventory-changed': 'inventory mismatch',
                                  'previous-changed': 'previous render digest mismatch'}.get(scenario, 'resume check requires')
                        self.assertIn(reason, result.stderr)
                self.assertEqual('proof' in calls, scenario in ('matching', 'namespace-replaced', 'inventory-denied', 'inventory-changed'))

    def test_upgrade_keeps_the_same_render_when_the_input_path_is_replaced(self):
        for mode in ('upgrade', 'prepare-preflight', 'preflight', 'resume-authority-bootstrap',
                     'resume-authority-published', 'resume-workloads', 'readback'):
            with self.subTest(mode=mode):
                self.check_verified_render_snapshot(mode)

    def check_verified_render_snapshot(self, mode):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            render = root / 'original.yaml'
            approved = yaml.safe_dump({'kind': 'ConfigMap', 'metadata': {
                'name': 'approved', 'labels': {'kodex.dev/profile': 'web-only'}}})
            render.write_text(approved)
            render.chmod(0o600)
            kubectl = root / 'kubectl'
            kubectl.write_text('#!/bin/sh\n[ "$*" = "config current-context" ] || exit 91\nprintf "synthetic\\n"\n')
            kubectl.chmod(0o700)
            python = root / 'python3'
            python.write_text(r'''#!/bin/sh
case "$1" in
  -B)
    if [ "$2" = - ] && [ "$4" = synthetic.json ]; then
      # Квитанцию здесь уже моделирует authority stub; новый origin-read не открывает сеть.
      cat >/dev/null
      printf 'legacy\n'
    else
      exec "$test_python" "$@"
    fi ;;
  */authority_registry.py)
    [ "$2" = verify-bootstrap ] && [ "$3" = --render ] && [ "$4" != "$test_render" ] || exit 92
    [ "$(cat "$4")" = "$test_approved" ] || exit 93
    printf '%s\n' "$4" >"$test_directory/snapshot-path"
    printf 'replaced input\n' >"$test_render"
    ;;
  */bootstrap_upgrade.py)
    [ "$2" = verify-apply ] && [ "$3" = --render ] || exit 94
    [ "$4" = "$(cat "$test_directory/snapshot-path")" ] || exit 95
    [ "$(cat "$4")" = "$test_approved" ] || exit 96
    exit 76
    ;;
  */provider_sandbox_profile.py)
    [ "$test_mode" != upgrade ] && [ "$2" = --check ] && [ "$3" = --render ] || exit 98
    [ "$4" = "$(cat "$test_directory/snapshot-path")" ] || exit 95
    [ "$(cat "$4")" = "$test_approved" ] || exit 96
    exit 76
    ;;
  *) exit 97 ;;
esac
''')
            python.chmod(0o700)
            environment = {'PATH':str(root)+':'+os.environ['PATH'], 'HOME':directory, 'LANG':'C',
                           'test_python':sys.executable, 'test_render':str(render), 'test_directory':directory,
                           'test_mode':mode, 'test_approved':approved.strip()}
            value = subprocess.run(['bash', str(ROOT/'tools/install/deploy-platform.sh'), '--mode', mode,
                '--context', 'synthetic', '--render', str(render), '--public-tls-mode', 'external',
                '--bootstrap-completion-receipt', 'synthetic.json', '--bootstrap-completion-sha256', 'a'*64],
                env=environment, capture_output=True, text=True, timeout=10)
            self.assertEqual(value.returncode, 76, value.stderr)
            self.assertEqual(render.read_text(), 'replaced input\n')
            snapshot = Path((root/'snapshot-path').read_text().strip())
            self.assertFalse(snapshot.exists())

    def run_job(self,mode,name,presence='PRESENT'):
        with tempfile.TemporaryDirectory()as directory:
            setup = r'''
set -euo pipefail
context=synthetic
render_file=/synthetic/render.yaml
repository_root=/synthetic
profile_mode=portable
fail() { printf '%s\n' "$*" >&2; exit 42; }
yq() { printf 'synthetic-manifest\n'; }
python3() { printf 'existing-job\n' >>"$temporary_directory/calls"; [[ "$synthetic_presence" != REJECT ]] || return 1; printf '%s\n' "$synthetic_presence"; }
portable_apply_file() { printf 'apply\n' >>"$temporary_directory/calls"; }
portable_delete() { printf 'delete\n' >>"$temporary_directory/calls"; }
wait_job_terminal() { printf 'wait\n' >>"$temporary_directory/calls"; }
kubectl() { printf 'unexpected-kubectl\n' >>"$temporary_directory/calls"; return 1; }
'''
            environment={'PATH':os.environ['PATH'],'HOME':directory,'LANG':'C','mode':mode,'name':name,
                         'synthetic_presence':presence,'temporary_directory':directory}
            value=subprocess.run(['bash'],input=setup+'\n'+FUNCTION+'\napply_job "$name"\n',
                text=True,capture_output=True,env=environment,timeout=10)
            path=Path(directory)/'calls';calls=path.read_text().splitlines()if path.exists()else[]
            return value,calls

    def test_all_five_preserved_effects_are_skipped_without_delete_or_create(self):
        for name in ('email-bridge-migration','internal-rpc-authority-migrate','control-plane-migrate',
                     'kodex-postgresql-runtime-credentials','control-plane-broker-bootstrap'):
            result,calls=self.run_job('upgrade',name)
            self.assertEqual(result.returncode,0,result.stderr);self.assertEqual(calls,[])

    def test_materializer_rejoins_or_creates_once_and_stops_on_unknown_state(self):
        for presence,wanted in [('PRESENT',['existing-job','wait']),('ABSENT',['existing-job','apply','wait'])]:
            result,calls=self.run_job('upgrade','release-artifact-materializer',presence)
            self.assertEqual(result.returncode,0,result.stderr);self.assertEqual(calls,wanted)
        result,calls=self.run_job('upgrade','release-artifact-materializer','REJECT')
        self.assertEqual(result.returncode,42);self.assertEqual(calls,['existing-job'])

    def test_fresh_apply_retains_previous_job_lifecycle(self):
        result,calls=self.run_job('apply','control-plane-migrate')
        self.assertEqual(result.returncode,0,result.stderr);self.assertEqual(calls,['delete','apply','wait'])


class MigrationAdoptionShellTests(unittest.TestCase):
    def test_entrypoints_forward_explicit_scope_and_stop_before_mutation_on_rejected_adoption(self):
        for entry, modes in (('deploy-platform.sh', ('prepare-preflight', 'preflight', 'upgrade', 'readback')),
                             ('portable-release.sh', ('preflight', 'upgrade', 'readback'))):
            for mode in modes:
                with self.subTest(entry=entry, mode=mode), tempfile.TemporaryDirectory() as directory:
                    base = Path(directory)
                    render = base / 'render.yaml'
                    render.write_text('kind: ConfigMap\n')
                    receipt = base / 'receipt.json'
                    receipt.write_text('{}')
                    kubeconfig = base / 'explicit-config'
                    kubeconfig.write_text('synthetic fixture, never consumed by kubectl')
                    dossier = base / 'dossier.json'
                    dossier.write_text('{}')
                    binary = base / 'bin'
                    binary.mkdir()
                    # Перехватываем каждый subprocess; никакого настоящего Kubernetes IO.
                    stub = '#!' + sys.executable + '\n' + r'''
import json, os, pathlib, sys
args = sys.argv[1:]
with open(os.environ['CALLS'], 'a') as stream:
    stream.write(json.dumps({'command': pathlib.Path(sys.argv[0]).name,
                             'args': args, 'kubeconfig': os.environ.get('KUBECONFIG')}) + '\n')
if pathlib.Path(sys.argv[0]).name == 'kubectl':
    assert args == ['config', 'current-context'], args
    print('synthetic')
elif '-' in args:
    body = sys.stdin.read()
    if 'write_new(' in body:
        pathlib.Path(args[-1]).write_bytes(pathlib.Path(args[-2]).read_bytes())
    elif 'bootstrap_completion.load' in body:
        print('adoption')
elif 'verify-apply' in args:
    sys.exit(73)
'''
                    for name in ('python3', 'kubectl'):
                        path = binary / name
                        path.write_text(stub)
                        path.chmod(0o700)
                    digest = hashlib.sha256(render.read_bytes()).hexdigest()
                    arguments = ['bash', str(ROOT / 'tools/install' / entry), '--mode', mode,
                                 '--context', 'synthetic', '--render', str(render),
                                 '--kubeconfig', str(kubeconfig), '--migration-adoption-dossier', str(dossier),
                                 '--bootstrap-completion-receipt', str(receipt),
                                 '--bootstrap-completion-sha256', 'a' * 64, '--allow-reconciled-bootstrap-completion']
                    if entry == 'portable-release.sh':
                        arguments += ['--render-sha256', digest]
                    calls_path = base / 'calls'
                    result = subprocess.run(arguments, capture_output=True, text=True, timeout=5,
                        env={**os.environ, 'PATH': str(binary) + ':' + os.environ['PATH'],
                             'CALLS': str(calls_path), 'KUBECONFIG': '/ambient-must-not-win'})
                    self.assertEqual(result.returncode, 73, result.stderr)
                    calls = [json.loads(line) for line in calls_path.read_text().splitlines()]
                    self.assertTrue(all(call['kubeconfig'] == str(kubeconfig) for call in calls))
                    verify = calls[-1]['args']
                    self.assertIn('verify-apply', verify)
                    for flag, value in (('--kubeconfig', str(kubeconfig)),
                                        ('--migration-adoption-dossier', str(dossier)),
                                        ('--migration-adoption-phase', 'readback' if mode == 'readback' else 'begin')):
                        self.assertEqual(verify[verify.index(flag) + 1], value)
                    self.assertFalse(any(call['command'] == 'kubectl' and call['args'] !=
                                         ['config', 'current-context'] for call in calls))

    def test_committed_begin_redirects_every_mutating_phase_to_readback_and_unknown_status_stops(self):
        for entry in ('deploy-platform.sh', 'portable-release.sh'):
            source = (ROOT / 'tools/install' / entry).read_text()
            gate = 'if [[ "$migration_adoption" == true || -n "$migration_adoption_dossier" ]]; then' + source.split(
                'if [[ "$migration_adoption" == true || -n "$migration_adoption_dossier" ]]; then', 1)[1].split('\nfi', 1)[0] + '\nfi\n'
            for mode in ('prepare-preflight', 'preflight', 'upgrade'):
                for status in ('MIGRATED_ROLLOUT_COMMITTED', 'MIGRATED_ROLLOUT_VERIFIED', 'UNKNOWN'):
                    script = r'''
set -euo pipefail
migration_adoption=true
migration_adoption_dossier=/synthetic/dossier
fail(){ exit 42; }
verify_migration_adoption(){ printf 'phase:%s\n' "$1" >&2; printf '{"status":"%s"}\n' "$synthetic_status"; }
''' + gate + '\nprintf "mode:%s\\n" "$mode"\n'
                    result = subprocess.run(['bash'], input=script, capture_output=True, text=True, timeout=5,
                        env={**os.environ, 'mode': mode, 'synthetic_status': status})
                    self.assertEqual(result.returncode, 42 if status == 'UNKNOWN' else 0, result.stderr)
                    if status != 'UNKNOWN':
                        expected_mode = 'readback' if status.endswith('_COMMITTED') else mode
                        self.assertIn('mode:' + expected_mode, result.stdout)
                        self.assertEqual(result.stderr.splitlines(), ['phase:begin'] +
                                         (['phase:readback'] if expected_mode == 'readback' else []))
            self.assertLess(source.index(gate.rstrip()), source.index('if [[ "$mode" == prepare-preflight ]]'
                if entry == 'deploy-platform.sh' else 'phases=(prepare-preflight preflight apply)'))

    def test_only_exact_installation_configmap_is_excluded_from_generic_adoption_apply(self):
        function = 'apply_render() {' + TEXT.split('apply_render() {', 1)[1].split('\nwait_statefulset()', 1)[0]
        resources = [
            {'apiVersion': api, 'kind': kind, 'metadata': {'name': name, 'namespace': namespace}}
            for api, kind, name, namespace in (
                ('v1', 'ConfigMap', 'kodex-installation-profile', 'kodex-system'),
                ('v1', 'ConfigMap', 'other', 'kodex-system'),
                ('v1', 'ConfigMap', 'kodex-installation-profile', 'other'),
                ('v1', 'Secret', 'kodex-installation-profile', 'kodex-system'),
                ('other/v1', 'ConfigMap', 'kodex-installation-profile', 'kodex-system'))]
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory)
            source = base / 'source.yaml'
            source.write_text(yaml.safe_dump_all(resources))
            setup = r'''
set -euo pipefail
mode=upgrade
profile_mode=portable
render_filter(){ yq "$2" "$test_render" >"$test_output"; printf '%s\n' "$test_output"; }
portable_apply_file(){ cat "$1"; }
'''
            for adoption in ('true', 'false'):
                result = subprocess.run(['bash'], input=setup + function + '\napply_render synthetic "."\n',
                    capture_output=True, text=True, timeout=5, env={**os.environ,
                        'migration_adoption': adoption, 'test_render': str(source),
                        'test_output': str(base / 'out.yaml')})
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(list(yaml.safe_load_all(result.stdout)), resources[1:] if adoption == 'true' else resources)

    def test_profile_reconciliation_and_final_commit_order_cannot_bypass_adoption(self):
        function = 'reconcile_immutable_configmaps() {' + TEXT.split('reconcile_immutable_configmaps() {', 1)[1].split(
            '\nprune_role_environment_configmaps()', 1)[0]
        result = subprocess.run(['bash'], input=r'''
set -euo pipefail
mode=upgrade
migration_adoption=true
namespace=kodex-system
render_file=/synthetic/not-opened
yq(){ printf 'kodex-installation-profile\n'; }
kubectl(){ printf 'unexpected query/delete' >&2; exit 91; }
''' + function + '\nreconcile_immutable_configmaps\n', capture_output=True, text=True, timeout=5)
        self.assertEqual(result.returncode, 0, result.stderr)
        commit = TEXT.index('  verify_migration_adoption commit')
        self.assertGreater(commit, TEXT.index('[[ -z "$failing_runtime_pods" ]]'))
        self.assertLess(commit, TEXT.index('portable_state.py" readback', commit))
        self.assertIn('if [[ "$migration_adoption" == true && "$mode" == upgrade ]]; then', TEXT[:commit])
        portable = (ROOT / 'tools/install/portable-release.sh').read_text()
        for line in portable.splitlines():
            if '"${assistant_readback_arguments[@]}"' in line:
                self.assertIn('"${kubeconfig_arguments[@]}" "${adoption_arguments[@]}"', line)
        self.assertLess(portable.rindex('  verify_migration_adoption readback'), portable.index('portable_state.py" readback'))

    def test_final_commit_failure_stops_full_readback_and_readback_never_commits(self):
        tail = '# Единственная запись profile выполняется' + TEXT.split(
            '# Единственная запись profile выполняется', 1)[1].split("\nprintf 'Kodex platform deployment completed:", 1)[0]
        for mode, rejected, expected in (
                ('upgrade', '', ['commit', 'readback', 'full-readback']),
                ('upgrade', 'commit', ['commit']),
                ('upgrade', 'readback', ['commit', 'readback']),
                ('readback', '', ['readback', 'full-readback'])):
            with self.subTest(mode=mode, rejected=rejected):
                script = r'''
set -euo pipefail
migration_adoption=true
profile_mode=portable
provider_mode=deferred
assistant_status=DEFERRED
repository_root=/synthetic
context=synthetic
render_file=/synthetic/render.yaml
completion_arguments=()
verify_migration_adoption(){ printf '%s\n' "$1"; [[ "$1" != "$reject_phase" ]]; }
python3(){ printf 'full-readback\n'; }
timeout(){ shift; "$@"; }
''' + tail
                result = subprocess.run(['bash'], input=script, capture_output=True, text=True, timeout=5,
                    env={**os.environ, 'mode': mode, 'reject_phase': rejected})
                self.assertEqual(result.returncode, 1 if rejected else 0, result.stderr)
                lines = result.stdout.splitlines()
                self.assertEqual(lines if rejected else lines[:-1], expected)
                if not rejected:
                    self.assertEqual(json.loads(lines[-1]), {"modelProvider": "deferred", "assistantReadiness": "DEFERRED"})


class PreparedRenderFreshGuardTests(unittest.TestCase):
    def run_entrypoint(self, entry, resource, *, replace_input=False):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory)
            render = base / 'render.yaml'
            render.write_text(yaml.safe_dump(resource))
            render.chmod(0o600)
            binary = base / 'bin'
            binary.mkdir()
            kubectl = binary / 'kubectl'
            # Полный entrypoint не может вызвать настоящий kubectl, даже до исправления.
            kubectl.write_text('#!/bin/sh\nprintf "%s\\n" "$*" >>"$TEST_KUBECTL_CALLS"\n'
                               '[ "$*" = "config current-context" ] || exit 91\nprintf synthetic\n')
            kubectl.chmod(0o700)
            python = binary / 'python3'
            python.write_text('#!' + sys.executable + '\n' + r'''
import hashlib, os, pathlib, stat, sys
args = sys.argv[1:]
path = pathlib.Path(args[-1] if args[0:2] == ['-B', '-'] else args[args.index('--render') + 1])
original = pathlib.Path(os.environ['TEST_ORIGINAL'])
with open(os.environ['TEST_HELPER_CALLS'], 'a') as stream:
    stream.write(path.name + '\n')
if os.environ['TEST_REPLACE'] == 'true':
    original.write_text('replaced input\n')
    assert path != original
    assert hashlib.sha256(path.read_bytes()).hexdigest() == os.environ['TEST_SHA']
    assert stat.S_IMODE(path.stat().st_mode) == 0o600
# Первый pure helper завершает оснастку до inventory, admission или effects.
sys.exit(77)
''')
            python.chmod(0o700)
            digest = hashlib.sha256(render.read_bytes()).hexdigest()
            arguments = ['bash', str(ROOT / 'tools/install' / entry), '--mode', 'apply',
                         '--context', 'synthetic', '--render', str(render)]
            if entry == 'portable-release.sh':
                arguments += ['--render-sha256', digest]
            kubectl_calls = base / 'kubectl-calls'
            helper_calls = base / 'helper-calls'
            result = subprocess.run(arguments, capture_output=True, text=True, timeout=5,
                env={**os.environ, 'PATH': str(binary) + ':' + os.environ['PATH'],
                     'TEST_KUBECTL_CALLS': str(kubectl_calls), 'TEST_HELPER_CALLS': str(helper_calls),
                     'TEST_ORIGINAL': str(render), 'TEST_REPLACE': str(replace_input).lower(), 'TEST_SHA': digest})
            calls = kubectl_calls.read_text().splitlines() if kubectl_calls.exists() else []
            helpers = helper_calls.read_text().splitlines() if helper_calls.exists() else []
            return result, calls, helpers

    def test_prepared_render_is_rejected_by_both_entrypoints_before_inventory_or_effects(self):
        for entry in ('deploy-platform.sh', 'portable-release.sh'):
            for api, kind, name in (('batch/v1', 'Job', 'release-materializer-' + 'b' * 40),
                                    ('v1', 'ConfigMap', 'kodex-bootstrap-upgrade-' + 'a' * 24)):
                with self.subTest(entry=entry, kind=kind):
                    resource = {'apiVersion': api, 'kind': kind, 'metadata': {'namespace': 'kodex-system', 'name': name}}
                    result, calls, helpers = self.run_entrypoint(entry, resource)
                    self.assertEqual(result.returncode, 1, result.stderr)
                    self.assertIn('prepared upgrade render requires verified completion receipt and upgrade mode', result.stderr)
                    self.assertTrue(all(call == 'config current-context' for call in calls))
                    self.assertEqual(helpers, [])

    def test_legitimate_fresh_apply_consumes_same_private_snapshot_after_input_replacement(self):
        resource = {'apiVersion': 'batch/v1', 'kind': 'Job', 'metadata': {
            'namespace': 'kodex-system', 'name': 'release-artifact-materializer'}}
        for entry in ('deploy-platform.sh', 'portable-release.sh'):
            with self.subTest(entry=entry):
                result, calls, helpers = self.run_entrypoint(entry, resource, replace_input=True)
                self.assertEqual(result.returncode, 77, result.stderr)
                self.assertTrue(all(call == 'config current-context' for call in calls))
                self.assertEqual(len(helpers), 1)

    def test_guard_is_exact_and_readonly_plan_and_upgrade_are_unchanged(self):
        for entry in ('deploy-platform.sh', 'portable-release.sh'):
            source = (ROOT / 'tools/install' / entry).read_text()
            command = source.index('  yq -N -o=json -I=0')
            start = source.rfind('if [[ "$mode" == apply ]]; then', 0, command)
            guard = source[start:source.index('\nfi', command) + len('\nfi')] + '\n'
            for mode in ('apply', 'plan', 'upgrade', 'readback'):
                for api, kind, name, namespace, blocked in (
                    ('batch/v1', 'Job', 'release-materializer-' + 'a' * 40, 'kodex-system', True),
                    ('v1', 'ConfigMap', 'kodex-bootstrap-upgrade-' + 'a' * 24, 'kodex-system', True),
                    ('v1', 'ConfigMap', 'kodex-bootstrap-upgrade-' + 'a' * 23, 'kodex-system', False),
                    ('v1', 'ConfigMap', 'kodex-bootstrap-upgrade-' + 'a' * 24, 'other', False),
                    ('v1', 'Service', 'kodex-bootstrap-upgrade-' + 'a' * 24, 'kodex-system', False),
                    ('batch/v1', 'Job', 'release-artifact-materializer', 'kodex-system', False),
                    ('batch/v1', 'Job', 'release-materializer-' + 'a' * 39, 'kodex-system', False),
                    ('batch/v1', 'Job', 'release-materializer-' + 'a' * 41, 'kodex-system', False),
                    ('batch/v1', 'Job', 'release-materializer-' + 'a' * 40, 'other', False),
                    ('v1', 'ConfigMap', 'release-materializer-' + 'a' * 40, 'kodex-system', False),
                    ('other/v1', 'Job', 'release-materializer-' + 'a' * 40, 'kodex-system', False)):
                    with self.subTest(entry=entry, mode=mode, api=api, kind=kind, name=name, namespace=namespace), tempfile.TemporaryDirectory() as directory:
                        path = Path(directory) / 'render.yaml'
                        path.write_text(yaml.safe_dump({'apiVersion': api, 'kind': kind,
                            'metadata': {'name': name, 'namespace': namespace}}))
                        (Path(directory) / 'verified-render.yaml').write_bytes(path.read_bytes())
                        result = subprocess.run(['bash'], input='set -euo pipefail\nfail(){ exit 42; }\n' + guard,
                            capture_output=True, text=True, timeout=5,
                            env={**os.environ, 'render_file': str(path), 'temporary': directory,
                                 'temporary_directory': directory, 'mode': mode})
                        self.assertEqual(result.returncode, 42 if blocked and mode == 'apply' else 0, result.stderr)


if __name__=='__main__':unittest.main()
