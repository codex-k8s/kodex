#!/usr/bin/env python3
"""Проверяет настоящий startup helper без Kubernetes, сети и credentials."""
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
INSTALLER = ROOT / 'tools/install/deploy-platform.sh'

# Закрытая оснастка выполняет только реальные selector expressions на synthetic YAML.
# PATH пуст: новый внешний вызов в installer не сможет случайно обратиться к кластеру.
HARNESS = r'''#!/usr/bin/env bash
set -euo pipefail
repository_root=$FIXTURE_REPOSITORY
context=synthetic-context
namespace=kodex-system
clamav_storage_profile=$FIXTURE_CLAMAV_STORAGE
materializer_job_name=$FIXTURE_MATERIALIZER_JOB
render_file=$FIXTURE_MANIFEST
provider_arguments=()
[[ "$FIXTURE_PROVIDER_MODE" != deferred ]] || provider_arguments+=(--allow-absent)
yq() { "$FIXTURE_YQ" "$@"; }
stage() {
  printf '%s\n' "$1" >>"$FIXTURE_TRACE"
  [[ "$FIXTURE_SCENARIO" != "fail-$1" ]]
}
fail() { printf 'Startup fixture rejected: %s\n' "$*" >&2; exit 1; }
ensure_email_projection_secret() { stage email-projection; }
apply_render() {
  [[ $# == 2 ]] || fail 'unexpected apply arguments'
  "$FIXTURE_YQ" -r -N "$2 | .kind + \"/\" + .metadata.name" "$FIXTURE_MANIFEST" >"$FIXTURE_SELECTED"
  local selected expected
  selected=$(<"$FIXTURE_SELECTED")
  case "$1" in
    workloads) expected=$'Deployment/control-plane\nDeployment/secret-broker\nDeployment/internal-rpc-authority-readback-attestor\nDeployment/role-image-builder\nDaemonSet/synthetic-pull-guard\nCronJob/synthetic-housekeeping' ;;
    provider-probe-api) expected='Deployment/control-api-gateway' ;;
    provider-probe-client) expected='Deployment/staff-control-center' ;;
    *) fail 'unexpected apply phase' ;;
  esac
  [[ "$selected" == "$expected" ]] || fail 'startup consumer or non-workload selection differs'
  if [[ "$1" == workloads ]]; then stage startup-consumers; else stage "apply:$1"; fi
}
kubectl() {
  [[ $# == 8 && $1 == --context && $2 == "$context" && $3 == -n && $4 == "$namespace" &&
     $5 == rollout && $6 == status && ( $8 == --timeout=15m || ( $7 == deployment/clamav-egress-gateway && $8 == --timeout=5m ) ) ]] || fail 'unexpected Kubernetes command'
  local deployment=${7#deployment/}
  case "$7" in
    deployment/clamav-egress-gateway|deployment/control-plane|deployment/egress-gateway|deployment/kodex-image-registry-promotion|deployment/kodex-image-registry-pull|deployment/kodex-buildkit) ;;
    *) fail 'unexpected readiness target' ;;
  esac
  stage "ready:$deployment"
}
python3() {
  if [[ $1 == "$repository_root/tools/install/provider-bootstrap.py" ]]; then
    [[ $2 == recover && $3 == --context && $4 == "$context" ]] || fail 'unexpected provider bootstrap command'
    if [[ "$FIXTURE_PROVIDER_MODE" == deferred ]]; then
      [[ $# == 5 && $5 == --allow-absent ]] || fail 'deferred provider mode was not forwarded'
    else
      [[ $# == 4 ]] || fail 'unexpected provider bootstrap arguments'
    fi
    stage provider-bootstrap
    return
  fi
  [[ $# == 7 && $1 == -B && $2 == "$repository_root/tools/install/provider_probe_rollout.py" &&
     ( $3 == owners || $3 == gateway ) && $4 == --context && $5 == "$context" &&
     $6 == --render && $7 == "$render_file" ]] || fail 'unexpected provider rollout command'
  stage "probe:$3"
}
apply_job() {
  [[ $# == 1 ]] || fail 'unexpected Job arguments'
  case "$1" in
    "$FIXTURE_MATERIALIZER_JOB") stage materializer-terminal ;;
    clamav-db-bootstrap-aaaaaaaaaaaaaaaa) stage clamav-bootstrap-terminal ;;
    *) fail 'unexpected Job' ;;
  esac
}
wait_workloads() { stage all-workloads-ready; }
prune_role_environment_configmaps() { stage prune-owned-role-catalog; }
# shellcheck source=/dev/null
source "$FIXTURE_FUNCTION"
apply_workloads_after_authority
'''

WORKLOADS = [
    ('Deployment', 'control-plane'), ('Deployment', 'secret-broker'),
    ('Deployment', 'internal-rpc-authority-readback-attestor'), ('Deployment', 'role-image-builder'),
    ('Deployment', 'control-api-gateway'), ('Deployment', 'staff-control-center'),
    ('DaemonSet', 'synthetic-pull-guard'), ('CronJob', 'synthetic-housekeeping'),
    ('ConfigMap', 'not-a-workload'), ('Job', 'not-a-startup-job'), ('StatefulSet', 'not-a-startup-statefulset'),
]
STAGES = [
    'email-projection', 'startup-consumers', 'ready:control-plane', 'provider-bootstrap',
    'probe:owners', 'apply:provider-probe-api', 'probe:gateway', 'apply:provider-probe-client',
    'ready:egress-gateway', 'ready:kodex-image-registry-promotion', 'materializer-terminal',
    'ready:kodex-image-registry-pull', 'ready:kodex-buildkit', 'all-workloads-ready', 'prune-owned-role-catalog',
]


def installer_helper():
    """Извлекает единственную canonical top-level функцию; исходная реализация не копируется."""
    source = INSTALLER.read_text()
    signature = 'apply_workloads_after_authority() {\n'
    if source.count(signature) != 1:
        raise AssertionError('exact installer startup helper is required')
    start = source.index(signature)
    end = source.index('\n}\n', start) + 3
    return source[start:end]


class InstallWorkloadStartupTest(unittest.TestCase):
    def test_real_helper_keeps_consumers_and_fail_closed_gates(self):
        bash, yq = shutil.which('bash'), shutil.which('yq')
        self.assertTrue(bash and yq, 'Bash and repository yq are required')
        with tempfile.TemporaryDirectory(prefix='kodex-startup-contract-') as directory:
            temporary = Path(directory)
            (temporary / 'empty-path').mkdir()
            helper = temporary / 'helper.sh'; helper.write_text(installer_helper())
            harness = temporary / 'harness.sh'; harness.write_text(HARNESS)
            fixture = temporary / 'workloads.yaml'
            fixture.write_text('---\n'.join('apiVersion: v1\nkind: '+kind+'\nmetadata:\n  name: '+name+
                                             '\n  namespace: kodex-system\n' for kind, name in WORKLOADS))
            for script in (helper, harness):
                syntax = subprocess.run([bash, '-n', str(script)], capture_output=True, timeout=5)
                self.assertEqual(syntax.returncode, 0, 'generated Bash fixture syntax differs')
            with fixture.open('a') as stream:stream.write('---\napiVersion: batch/v1\nkind: Job\nmetadata:\n  name: clamav-db-bootstrap-aaaaaaaaaaaaaaaa\n  annotations:\n    kodex.dev/clamav-bootstrap-sha256: '+ 'a'*64+'\n')
            scenarios=[]
            for profile, provider_mode in [('shared-rwx', 'configured'), ('node-local-rwo', 'deferred')]:
                stages=STAGES if profile=='shared-rwx' else STAGES[:2]+['ready:clamav-egress-gateway','clamav-bootstrap-terminal']+STAGES[2:]
                scenarios += [(profile, provider_mode, 'success', stages)]
                scenarios += [(profile, provider_mode, 'fail-'+stage, stages[:index+1]) for index, stage in enumerate(stages)]
            for materializer in ('release-artifact-materializer', 'release-materializer-' + 'a' * 40):
                for index, (profile, provider_mode, scenario, expected) in enumerate(scenarios):
                    with self.subTest(materializer=materializer, profile=profile, provider_mode=provider_mode, scenario=scenario):
                        trace = temporary / f'trace-{materializer}-{index}'
                        selected = temporary / f'selected-{materializer}-{index}'
                        environment = {'PATH': str(temporary/'empty-path'), 'HOME': directory,
                                       'FIXTURE_REPOSITORY': str(ROOT), 'FIXTURE_YQ': yq, 'FIXTURE_CLAMAV_STORAGE': profile,
                                       'FIXTURE_PROVIDER_MODE': provider_mode,
                                       'FIXTURE_MATERIALIZER_JOB': materializer,
                                       'FIXTURE_FUNCTION': str(helper), 'FIXTURE_MANIFEST': str(fixture),
                                       'FIXTURE_TRACE': str(trace), 'FIXTURE_SELECTED': str(selected), 'FIXTURE_SCENARIO': scenario}
                        result = subprocess.run([bash, '--noprofile', '--norc', str(harness)], env=environment,
                                                cwd=directory, capture_output=True, timeout=5)
                        actual = trace.read_text().splitlines() if trace.exists() else []
                        self.assertEqual(result.returncode == 0, scenario == 'success', 'wrong startup outcome: '+scenario+' ' + result.stderr.decode(errors='replace')[:512])
                        self.assertEqual(actual, expected, 'mandatory gate was skipped or later effect ran: '+scenario)


if __name__ == '__main__':
    unittest.main()
