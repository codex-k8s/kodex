#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf 'Kodex platform deployment failed: %s\n' "$*" >&2
  exit 1
}

usage() {
  printf '%s\n' '  [--kubeconfig <absolute-file> --migration-adoption-dossier <absolute-private-json>; migrated-schema adoption]' >&2
  printf '%s\n' '  [--assistant-readback-transport api-proxy|port-forward; default api-proxy]' >&2
  printf '%s\n' '  [--require-model-readiness; readback after provider authorization in a deferred profile]' >&2
  printf '%s\n' \
    "Usage: $0 --context <exact-context> --mode defer-public-tls|prepare-preflight|preflight|apply|upgrade|resume-authority-bootstrap|resume-authority-published|resume-workloads|readback" \
    '  --render <exact-release.yaml> --public-tls-mode deferred|enabled|external' \
    '  [--oidc-ca-file <pem> --ingress-controller <name> --ingress-namespace <name>]' >&2
  printf '%s\n' '  [--previous-render <yaml> --previous-render-sha256 <64-hex> --buildkit-runtime-profile standard|nested-userns; resume-workloads only]' >&2
  printf '%s\n' '  [--bootstrap-completion-receipt <json> --bootstrap-completion-sha256 <64-hex> [--allow-reconciled-bootstrap-completion]; continuation/readback]' >&2
  printf '%s\n' '  [--repair-egress-secret-access; explicit workload resume repair]' >&2
  printf '%s\n' '  [--component-image-profile <json> --component-image-profile-sha256 <64-hex> --base-release-lock <json>; workload resume only]' >&2
  printf '%s\n' '  [--previous-component-image-profile <json> --previous-component-image-profile-sha256 <64-hex>; exact component predecessor]' >&2
  printf '%s\n' '  [--preserve-observability-profile; workload resume only]'
  printf '%s\n' '  [--clamav-storage-profile shared-rwx|node-local-rwo; default shared-rwx] [--clamav-mirrors URL[,URL...]]' >&2
  printf '%s\n' '  [--provider-apparmor-profile <empty|kodex-provider-runtime>; explicit runtime-only projection]' >&2
}

context=""
kubeconfig=""
migration_adoption_dossier=""
migration_adoption=false
kubeconfig_arguments=()
adoption_arguments=()
completion_receipt=""
completion_sha=""
allow_reconciled_completion=false
mode=""
render_file=""
public_tls_mode=enabled
portable_arguments=()
portable_inventory=""
provider_profile_arguments=()
previous_arguments=()
preserve_observability_profile=false
repair_api_endpoints=false
clamav_mode=enabled
clamav_mirrors=""
clamav_storage_profile=shared-rwx
artifact_antivirus_mode=required
repair_egress_secret_access=false
component_image_requested=false
previous_component_image_requested=false
component_arguments=()
completion_arguments=()
completion_output=""
assistant_readback_transport=api-proxy
require_model_readiness=false
# Upgrade и его preflight сохраняют опубликованную проекцию без seed Secret.
email_projection_arguments=()

while (($# > 0)); do
  case "$1" in
    --kubeconfig) [[ -n "${2:-}" ]] || fail 'explicit kubeconfig is required'; kubeconfig="${2:-}"; shift 2 ;;
    --migration-adoption-dossier) [[ -n "${2:-}" ]] || fail 'migration adoption dossier is required'; migration_adoption_dossier="${2:-}"; shift 2 ;;
    --assistant-readback-transport) assistant_readback_transport="${2:-}"; shift 2 ;;
    --require-model-readiness) require_model_readiness=true; shift ;;
    --bootstrap-completion-receipt) completion_receipt="${2:-}"; completion_arguments+=("$1" "${2:-}"); shift 2 ;;
    --bootstrap-completion-sha256) completion_sha="${2:-}"; completion_arguments+=("$1" "${2:-}"); shift 2 ;;
    --allow-reconciled-bootstrap-completion) allow_reconciled_completion=true; completion_arguments+=("$1"); shift ;;
    --bootstrap-completion-output) completion_output="${2:-}"; shift 2 ;;
    --existing-email-projection-only) email_projection_arguments=(--existing-only); shift ;;
    --portable-inventory) portable_inventory="${2:-}"; shift 2 ;;
    --context) context="${2:-}"; shift 2 ;;
    --mode) mode="${2:-}"; shift 2 ;;
    --render) render_file="${2:-}"; shift 2 ;;
    --oidc-ca-file|--ingress-deployment|--ingress-controller|--ingress-namespace|--ingress-service) portable_arguments+=("$1" "${2:-}"); shift 2 ;;
    --public-tls-mode) public_tls_mode="${2:-}"; shift 2 ;;
    --preserve-observability-profile) preserve_observability_profile=true; shift ;;
    --clamav-storage-profile) clamav_storage_profile="${2:-}"; shift 2 ;;
    --clamav-mirrors) clamav_mirrors="${2:-}"; shift 2 ;;
    --clamav-mode) clamav_mode="${2:-}"; shift 2 ;;
    --artifact-antivirus-mode) artifact_antivirus_mode="${2:-}"; shift 2 ;;
    --repair-kubernetes-api-endpoints) repair_api_endpoints=true; previous_arguments+=("$1"); shift ;;
    --repair-egress-secret-access) repair_egress_secret_access=true; previous_arguments+=("$1"); shift ;;
    --component-image-profile|--component-image-profile-sha256|--base-release-lock) component_image_requested=true; component_arguments+=("$1" "${2:-}"); previous_arguments+=("$1" "${2:-}"); shift 2 ;;
    --previous-component-image-profile|--previous-component-image-profile-sha256) previous_component_image_requested=true; component_arguments+=("$1" "${2:-}"); previous_arguments+=("$1" "${2:-}"); shift 2 ;;
    --provider-apparmor-profile) provider_profile_arguments=(--profile "${2-}"); previous_arguments+=("$1" "${2-}"); shift 2 ;;
    --previous-render|--previous-render-sha256|--buildkit-runtime-profile) previous_arguments+=("$1" "${2:-}"); shift 2 ;;
    --help) usage; exit 0 ;;
    *) usage; fail "unsupported argument: $1" ;;
  esac
done

if ((${#completion_arguments[@]})); then
  case "$mode" in upgrade|prepare-preflight|preflight|resume-authority-bootstrap|resume-authority-published|resume-workloads|readback) ;; *) fail 'completion receipt only applies to continuation or readback' ;; esac
fi
[[ "$mode" != upgrade || ${#completion_arguments[@]} -gt 0 ]] || fail 'upgrade requires verified completion receipt'
[[ -z "$completion_output" || "$mode" == apply ]] || fail 'completion capture output requires fresh apply'
[[ -n "$context" ]] || fail 'exact Kubernetes context is required'
[[ "$require_model_readiness" != true || "$mode" == readback ]] || fail 'explicit model readiness requires readback'
case "$assistant_readback_transport" in api-proxy|port-forward) ;; *) fail 'assistant readback transport is invalid' ;; esac
case "$mode" in
  defer-public-tls|prepare-preflight|preflight|apply|upgrade|resume-authority-bootstrap|resume-authority-published|resume-workloads|readback) ;;
  *) fail 'mode is invalid' ;;
esac
case "$clamav_storage_profile" in shared-rwx|node-local-rwo) ;; *) fail 'ClamAV storage profile is invalid' ;; esac
case "$clamav_mode" in enabled|disabled) ;; *) fail 'ClamAV mode is invalid' ;; esac
case "$artifact_antivirus_mode" in required|disabled) ;; *) fail 'Artifact antivirus mode is invalid' ;; esac
case "$public_tls_mode" in deferred|enabled|external) ;; *) fail 'public TLS mode is invalid' ;; esac
if [[ "$component_image_requested" == true ]]; then
  case "$mode" in prepare-preflight|preflight|resume-workloads) ;; *) fail 'component image override requires workload resume' ;; esac
fi
[[ "$previous_component_image_requested" != true || "$component_image_requested" == true ]] || fail 'component predecessor requires target profile and base lock'
if [[ "$repair_egress_secret_access" == true ]]; then
  case "$mode" in prepare-preflight|preflight|resume-workloads) ;; *) fail 'egress secret repair requires workload resume' ;; esac
fi
if [[ "$repair_api_endpoints" == true ]]; then
  case "$mode" in prepare-preflight|preflight|resume-workloads) ;; *) fail 'API endpoint repair requires workload resume' ;; esac
fi
if [[ "$preserve_observability_profile" == true ]]; then
  case "$mode" in prepare-preflight|preflight|resume-workloads) ;; *) fail 'observability preservation requires workload resume' ;; esac
  previous_arguments+=(--preserve-observability-profile)
fi
[[ -f "$render_file" && -s "$render_file" && ! -L "$render_file" ]] ||
  fail 'release render is invalid'
for command_name in jq kubectl rg sha256sum sort yq python3; do
  command -v "$command_name" >/dev/null 2>&1 || fail "$command_name is required"
done
if [[ -n "$kubeconfig" ]]; then
  [[ "$kubeconfig" == /* && -f "$kubeconfig" && ! -L "$kubeconfig" ]] || fail 'explicit kubeconfig must be an absolute regular file'
  export KUBECONFIG="$kubeconfig"
  kubeconfig_arguments=(--kubeconfig "$kubeconfig")
fi
[[ -z "$migration_adoption_dossier" || "$migration_adoption_dossier" == /* ]] || fail 'migration adoption dossier must be absolute'
current_context=$(kubectl config current-context 2>/dev/null) || fail 'cannot verify current Kubernetes context'
[[ "$current_context" == "$context" ]] || fail 'current Kubernetes context mismatch'

namespace=kodex-system
runtime_namespace=kodex-runtime
public_certificate_name=staff-control-center-public
export KODEX_DEPLOY_PUBLIC_TLS_MODE=$public_tls_mode
export KODEX_DEPLOY_PUBLIC_CERTIFICATE_NAME=$public_certificate_name
repository_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
temporary_directory=$(mktemp -d)
trap 'rm -rf -- "$temporary_directory"' EXIT
if [[ "$mode" == upgrade ]]; then
  # Сохраняем требования upgrade к приватности исходного файла.
  python3 -B - "$repository_root/tools/install" "$render_file" "$temporary_directory/verified-render.yaml" <<'PY'
import sys
from pathlib import Path

sys.path.insert(0, sys.argv[1])
from bootstrap_completion import private_bytes
from bootstrap_upgrade import write_new
from deployment_profile import Rejected

try:
    write_new(Path(sys.argv[3]), private_bytes(Path(sys.argv[2]), 8 << 20))
except (OSError, Rejected):
    raise SystemExit('Upgrade render snapshot rejected') from None
PY
elif [[ "$mode" == apply ]] || ((${#completion_arguments[@]})); then
  # Подготовка admission, resume и readback потребляют байты из того же снимка.
  (umask 077; cp -- "$render_file" "$temporary_directory/verified-render.yaml")
fi
if [[ "$mode" == apply || "$mode" == upgrade ]] || ((${#completion_arguments[@]})); then
  render_file="$temporary_directory/verified-render.yaml"
fi
# Prepared upgrade render не является fresh-install input: bootstrap effects не повторяются.
if [[ "$mode" == apply ]]; then
  # У прежнего forward был отдельный профиль, но ещё не было версионного имени Job.
  yq -N -o=json -I=0 'select(.metadata.namespace == "kodex-system" and
    ((.apiVersion == "batch/v1" and .kind == "Job" and
      (.metadata.name | test("^release-materializer-[a-f0-9]{40}$"))) or
     (.apiVersion == "v1" and .kind == "ConfigMap" and
      (.metadata.name | test("^kodex-bootstrap-upgrade-[a-f0-9]{24}$")))))' "$render_file" |
    jq -se 'length == 0' >/dev/null || fail 'prepared upgrade render requires verified completion receipt and upgrade mode'
fi
# Прямой вызов не проходит через portable-release.sh. Берём уже зафиксированный
# снимок, не затрагивая исторические задания при обновлении или сверке.
if [[ "$mode" == apply ]]; then
  python3 -B - "$repository_root/tools/install" "$render_file" <<'PY'
import sys
from pathlib import Path

import yaml

sys.path.insert(0, sys.argv[1])
from deployment_profile import Rejected, require_web_only_target

try:
    resources = yaml.safe_load_all(Path(sys.argv[2]).read_bytes())
    require_web_only_target(item for item in resources if item is not None)
except (OSError, Rejected, yaml.YAMLError, ValueError):
    raise SystemExit("INSTALL_TARGET_PROFILE_REJECTED") from None
PY
fi
# Отдельный каталог нельзя применять поверх установленной встроенной политики без отдельного перехода.
if [[ "$mode" != readback ]]; then
  catalog_delivery_target=$(yq -N -r '
    select(kind == "map") |
    select(.kind == "Deployment" and .metadata.namespace == "kodex-system" and .metadata.name == "egress-gateway") |
    select(.metadata.annotations | has("kodex.dev/model-provider-catalog-delivery")) | .metadata.name' "$render_file") ||
    fail 'model provider delivery profile read failed'
  if [[ -n "$catalog_delivery_target" ]]; then
    python3 -B "$repository_root/tools/install/model-provider.py" check-installation --render "$render_file" \
      --context "$context" "${kubeconfig_arguments[@]}" || fail 'model provider deployment boundary rejected'
  fi
fi
# Только проверенная квитанция определяет adoption; переданный dossier сам допуска не даёт.
if ((${#completion_arguments[@]})); then
  completion_origin=$(python3 -B - "$repository_root/tools/install" "$completion_receipt" "$completion_sha" "$allow_reconciled_completion" <<'PYORIGIN'
import sys
sys.path.insert(0, sys.argv[1])
import bootstrap_completion
receipt = bootstrap_completion.load(sys.argv[2], sys.argv[3], sys.argv[4] == 'true')
print('adoption' if receipt['origin'] == bootstrap_completion.ADOPTION_ORIGIN else receipt['origin'])
PYORIGIN
  )
  [[ "$completion_origin" != adoption ]] || migration_adoption=true
fi
if [[ "$migration_adoption" == true ]]; then
  case "$mode" in upgrade|prepare-preflight|preflight|readback) ;; *) fail 'migration adoption requires upgrade or its preflight/readback' ;; esac
fi
[[ -z "$migration_adoption_dossier" ]] || adoption_arguments=(--migration-adoption-dossier "$migration_adoption_dossier")
verify_migration_adoption() {
  local phase=$1
  python3 "$repository_root/tools/install/bootstrap_upgrade.py" verify-apply \
    --render "$render_file" --context "$context" "${completion_arguments[@]}" \
    "${kubeconfig_arguments[@]}" "${adoption_arguments[@]}" --migration-adoption-phase "$phase"
}
if ((${#completion_arguments[@]})); then
  python3 "$repository_root/tools/install/authority_registry.py" verify-bootstrap \
    --render "$render_file" --context "$context" "${completion_arguments[@]}"
fi
if [[ "$migration_adoption" == true || -n "$migration_adoption_dossier" ]]; then
  adoption_phase=begin
  [[ "$mode" != readback ]] || adoption_phase=readback
  adoption_result=$(verify_migration_adoption "$adoption_phase")
  if [[ "$adoption_phase" == begin ]]; then
    adoption_status=$(jq -er '.status | select(. == "MIGRATED_ROLLOUT_VERIFIED" or . == "MIGRATED_ROLLOUT_COMMITTED")' <<<"$adoption_result") || fail 'migration adoption begin status rejected'
    if [[ "$adoption_status" == MIGRATED_ROLLOUT_COMMITTED ]]; then
      # Повтор exact committed release — только проверка, даже при исходном upgrade.
      mode=readback
      verify_migration_adoption readback
    fi
  fi
elif [[ "$mode" == upgrade ]]; then
  python3 "$repository_root/tools/install/bootstrap_upgrade.py" verify-apply --render "$render_file" --context "$context" "${completion_arguments[@]}" "${kubeconfig_arguments[@]}"
fi
if [[ "$component_image_requested" == true ]]; then
  python3 "$repository_root/tools/install/component_image_profile.py" --check --render "$render_file" "${component_arguments[@]}"
fi
python3 "$repository_root/tools/install/provider_sandbox_profile.py" --check --render "$render_file" "${provider_profile_arguments[@]}"
python3 -B "$repository_root/tools/install/ssh_identity_profile.py" --check --render "$render_file" || fail 'SSH identity upload profile check rejected'
python3 -B "$repository_root/tools/install/ssh_qualification_profile.py" --check --render "$render_file" || fail 'SSH qualification profile check rejected'
python3 "$repository_root/tools/install/clamav_profile.py" --check --mode "$clamav_mode" --artifact-antivirus-mode "$artifact_antivirus_mode" --storage-profile "$clamav_storage_profile" --mirrors "$clamav_mirrors" --render "$render_file"
python3 "$repository_root/tools/install/native_integration_egress.py" --check --render "$render_file"
python3 "$repository_root/tools/install/observability_qualification.py" --check --render "$render_file"
installation_profile=$(yq -r 'select(.kind == "ConfigMap" and .metadata.name == "kodex-installation-profile") | .data."profile.json"' "$render_file")
profile_mode=$(jq -r '.public_tls.mode' <<<"$installation_profile")
provider_mode=configured
if [[ -n "$installation_profile" ]]; then
  provider_mode=$(jq -r '.model_provider // "configured"' <<<"$installation_profile")
fi
case "$provider_mode" in configured|deferred) ;; *) fail 'model provider mode is invalid' ;; esac
if [[ "$profile_mode" == external || "$public_tls_mode" == external ]]; then
  [[ "$profile_mode" == external && "$public_tls_mode" == external ]] || fail 'public TLS profile input conflict'
fi
if [[ -n "${profile_mode:-}" ]]; then
  [[ "$profile_mode" != managed || "$public_tls_mode" == enabled ]] || fail 'portable managed TLS requires enabled mode'
  if [[ "$mode" == apply || "$mode" == resume-authority-bootstrap || "$mode" == resume-authority-published || "$mode" == resume-workloads || "$mode" == prepare-preflight ]]; then
    [[ -f "$portable_inventory" && ! -L "$portable_inventory" ]] || fail 'portable inventory is required before mutation'
  fi
  [[ "$mode" != defer-public-tls ]] || fail 'portable profile does not use ACME deferral'
  timeout 60s python3 "$repository_root/tools/install/portable_preflight.py" \
    --render "$render_file" --sha256 "$(sha256sum "$render_file" | awk '{print $1}')" \
    --context "$context" "${portable_arguments[@]}" >/dev/null || fail 'portable dependency preflight rejected'
fi
projection_registry="$repository_root/tools/install/secret-projections.json"
jq -e '
  .version == 1 and .namespace == "kodex-system" and (.secrets | length > 0) and
  ([.secrets[].name] | length == (unique | length)) and
  all(.secrets[]; (.items | type == "array" and length > 0) and
    ([.items[].key] | length == (unique | length)) and
    all(.items[]; ((.required // true) | type == "boolean")))
' "$projection_registry" >/dev/null || fail 'secret projection registry is invalid'
rg -n '__KODEX_[A-Z0-9_]+__|\.invalid|sha256:0{64}|kind: (Vault|SecretProviderClass)' \
  "$render_file" >/dev/null && fail 'release render contains unresolved or retired resources'
yq -e 'select(.kind == "Namespace" and .metadata.name == "kodex-system")' \
  "$render_file" >/dev/null || fail 'Kodex namespace is absent from the release render'
yq -e 'select(.kind == "Namespace" and .metadata.name == "kodex-runtime")' \
  "$render_file" >/dev/null || fail 'Kodex runtime namespace is absent from the release render'
yq -o=json -I=0 '.' "$render_file" | jq -s -e '
  map(select(.kind != null)) as $resources |
  ($resources | length) > 0 and
  ($resources | group_by([.apiVersion,.kind,(.metadata.namespace // ""),.metadata.name]) |
    all(.[]; length == 1))
' >/dev/null || fail 'release render has duplicate resource identities'

required_secret_names=$(jq -r '.secrets[].name' "$projection_registry" | sort -u)
while IFS= read -r secret_name; do
  [[ -n "$secret_name" ]] || continue
  kubectl --context "$context" -n "$namespace" get secret "$secret_name" >/dev/null 2>&1 ||
    fail "required Kubernetes Secret is absent: $secret_name"
done <<<"$required_secret_names"
for secret_name in kodex-installation-ca kodex-postgresql-bootstrap \
  kodex-postgresql-runtime-credentials kodex-nats-credentials \
  internal-rpc-authority-bootstrap-roots; do
  kubectl --context "$context" -n "$namespace" get secret "$secret_name" >/dev/null 2>&1 ||
    fail "installation Secret is absent: $secret_name"
done
secret_name=runtime-execution-client-tls
kubectl --context "$context" -n "$runtime_namespace" get secret "$secret_name" >/dev/null 2>&1 ||
  fail "installation runtime Secret is absent: $secret_name"

provider_arguments=()
[[ "$provider_mode" != deferred ]] || provider_arguments+=(--allow-absent)
provider_metadata=$(python3 "$repository_root/tools/install/provider-bootstrap.py" verify-metadata \
  --context "$context" "${provider_arguments[@]}") || fail 'provider credential metadata contract is invalid'

materializer_job_name=release-artifact-materializer
if ((${#completion_arguments[@]})); then
  # Выбираем Job один раз по тому же защищённому render, который прошёл receipt gates.
  materializer_job_name=$(python3 -B "$repository_root/tools/install/release_materializer.py" \
    --render "$render_file") || fail 'release materializer contract rejected'
  [[ "$materializer_job_name" == release-artifact-materializer || \
     "$materializer_job_name" =~ ^release-materializer-[a-f0-9]{40}$ ]] || \
    fail 'release materializer Job identity is invalid'
fi

render_filter() {
  local name=$1 expression=$2 output
  output="$temporary_directory/$name.yaml"
  yq "$expression" "$render_file" >"$output" 2>/dev/null || fail "cannot select release phase: $name"
  [[ -s "$output" ]] || fail "release phase is empty: $name"
  printf '%s' "$output"
}

portable_apply_file() {
  local image_arguments=()
  # Это две отдельные фазы с одним Deployment и обязательной последующей проверкой готовности.
  if [[ "$mode" == upgrade && "${completion_origin:-}" == SAME_SCHEMA_IMAGE_UPGRADE &&
        ( "${2:-}" == provider-probe-api || "${2:-}" == provider-probe-client ) ]]; then
    image_arguments=("${completion_arguments[@]}")
  fi
  python3 "$repository_root/tools/install/portable_state.py" apply \
    --context "$context" --render "$render_file" --inventory "$portable_inventory" --manifest "$1" "${image_arguments[@]}"
}

portable_delete() {
  python3 "$repository_root/tools/install/portable_state.py" delete \
    --context "$context" --render "$render_file" --inventory "$portable_inventory" \
    --kind "$1" --name "$2" --namespace "${3:-kodex-system}"
}

apply_render() {
  local name=$1 expression=$2 output
  if [[ "$mode" == upgrade ]]; then
    # Publisher и registry принадлежат owner lifecycle ротации полномочий.
    expression="($expression) | select(.metadata.namespace != \"kodex-system\" or
      ((.kind != \"ConfigMap\" or .metadata.name != \"internal-rpc-authority-publisher-target-registry\") and
       (.kind != \"Deployment\" or .metadata.name != \"internal-rpc-authority-publisher\")))"
  fi
  if [[ "${migration_adoption:-false}" == true ]]; then
    # Только этот exact CM принадлежит финальному adoption CAS, не generic apply.
    expression="($expression) | select(.apiVersion != \"v1\" or .kind != \"ConfigMap\" or
      .metadata.namespace != \"kodex-system\" or .metadata.name != \"kodex-installation-profile\")"
  fi
  output=$(render_filter "$name" "$expression")
  if [[ -n "${profile_mode:-}" ]]; then
    portable_apply_file "$output" "$name"
  else
    kubectl --context "$context" apply --server-side --field-manager=kodex-install \
      -f "$output" >/dev/null
  fi
}

wait_statefulset() {
  kubectl --context "$context" -n "$namespace" rollout status "statefulset/$1" \
    --timeout=15m >/dev/null || fail "StatefulSet rollout failed: $1"
}

apply_job() {
  local name=$1 job_file="$temporary_directory/job-$1.yaml"
  if [[ "$mode" == upgrade ]]; then
    case "$name" in
      email-bridge-migration|internal-rpc-authority-migrate|control-plane-migrate|kodex-postgresql-runtime-credentials|control-plane-broker-bootstrap)
        # Genuine composite receipt уже проверен до первой mutation; historical effects не повторяются.
        return ;;
    esac
  fi
  JOB_NAME="$name" yq 'select(.kind == "Job" and .metadata.name == strenv(JOB_NAME))' \
    "$render_file" >"$job_file"
  [[ -s "$job_file" ]] || fail "release Job is absent: $name"
  if [[ "$mode" == resume-workloads || "$mode" == upgrade ]]; then
    local presence
    presence=$(python3 "$repository_root/tools/install/authority_registry.py" existing-job \
      --context "$context" --render "$render_file" --job-name "$name") || fail 'existing bootstrap Job rejected'
    if [[ "$presence" == PRESENT ]]; then
      wait_job_terminal "$name"
      return
    fi
    [[ "$presence" == ABSENT ]] || fail 'bootstrap Job state is unknown'
    portable_apply_file "$job_file"
    wait_job_terminal "$name"
    return
  fi
  if [[ -n "${profile_mode:-}" ]]; then
    portable_delete Job "$name"
    portable_apply_file "$job_file"
  else
    kubectl --context "$context" -n "$namespace" delete "job/$name" \
      --ignore-not-found --wait=true --timeout=5m >/dev/null
    kubectl --context "$context" apply --server-side --field-manager=kodex-install \
      -f "$job_file" >/dev/null
  fi
  wait_job_terminal "$name"
}

wait_job_terminal() {
  local name=$1 deadline=$((SECONDS + 1200)) state
  while ((SECONDS < deadline)); do
    state=$(kubectl --context "$context" -n "$namespace" get "job/$name" -o json)
    if jq -e 'any(.status.conditions[]?; .type == "Complete" and .status == "True")' \
      <<<"$state" >/dev/null; then
      return
    fi
    if jq -e 'any(.status.conditions[]?; .type == "Failed" and .status == "True")' \
      <<<"$state" >/dev/null; then
      kubectl --context "$context" -n "$namespace" logs "job/$name" --all-containers \
        --tail=200 >&2 || true
      fail "release Job failed: $name"
    fi
    sleep 2
  done
  kubectl --context "$context" -n "$namespace" logs "job/$name" --all-containers \
    --tail=200 >&2 || true
  fail "release Job timed out: $name"
}

ensure_seed_secret() {
  local name=$1 seed="$temporary_directory/seed-$1.yaml" existing
  local create_arguments=()
  [[ "$mode" != preflight ]] || create_arguments=(--dry-run=server)
  existing=$(kubectl --context "$context" -n "$namespace" get "secret/$name" \
    --ignore-not-found -o name 2>/dev/null) || fail "cannot verify release seed Secret: $name"
  if [[ -n "$existing" ]]; then
    [[ "$existing" == "secret/$name" ]] || fail "unexpected release seed Secret identity: $name"
    return 0
  fi
  SECRET_NAME="$name" yq '
    select(.kind == "Secret" and .metadata.namespace == "kodex-system" and
      .metadata.name == strenv(SECRET_NAME))
  ' "$render_file" >"$seed"
  [[ -s "$seed" ]] || fail "release seed Secret is absent: $name"
  kubectl --context "$context" create "${create_arguments[@]}" --field-manager=kodex-install -f "$seed" >/dev/null
}

ensure_email_projection_secret() {
  local projection_arguments=("${email_projection_arguments[@]}")
  [[ "$mode" != upgrade ]] || projection_arguments=(--existing-only)
  python3 "$repository_root/tools/install/email_projection.py" \
    --render "$render_file" --context "$context" "${projection_arguments[@]}" "$@" || fail 'email projection bootstrap rejected'
}

preflight_recreated_resources() {
  local name=$1 expression=$2 source output
  source=$(render_filter "preflight-$name-source" "$expression")
  output="$temporary_directory/preflight-$name.yaml"
  yq '
    .metadata.generateName = "kodex-preflight-" |
    del(.metadata.name)
  ' "$source" >"$output"
  kubectl --context "$context" create --dry-run=server \
    --field-manager=kodex-install -f "$output" >/dev/null
}

reconcile_immutable_configmaps() {
  local name current expected current_content expected_content names
  names=$(yq -N -r '
    select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
      .immutable == true) | .metadata.name
  ' "$render_file" | sort -u) || fail 'cannot enumerate immutable ConfigMaps'
  while IFS= read -r name; do
    [[ -n "$name" ]] || continue
    [[ "${migration_adoption:-false}" != true || "$name" != kodex-installation-profile ]] || continue
    [[ "$mode" != upgrade || "$name" != internal-rpc-authority-publisher-target-registry ]] || continue
    # Версия рецепта является новой immutable identity; прежнюю историю не удаляем.
    [[ "$mode" != upgrade || ! "$name" =~ ^kodex-materializer-script-[a-f0-9]{24}$ ]] || continue
    current=$(kubectl --context "$context" -n "$namespace" get \
      "configmap/$name" --ignore-not-found -o json 2>/dev/null) ||
      fail "cannot read immutable ConfigMap: $name"
    [[ -n "$current" ]] || continue
    expected=$(CONFIGMAP_NAME="$name" yq -o=json -I=0 '
      select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
        .metadata.name == strenv(CONFIGMAP_NAME))
    ' "$render_file")
    [[ -n "$expected" ]] || fail "immutable ConfigMap is absent from render: $name"
    current_content=$(jq -S -c \
      '{immutable:.immutable,data:.data,binaryData:.binaryData}' <<<"$current")
    expected_content=$(jq -S -c \
      '{immutable:.immutable,data:.data,binaryData:.binaryData}' <<<"$expected")
    if [[ "$current_content" == "$expected_content" ]]; then
      continue
    fi
    jq -e '
      .immutable == true and
      .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
      .metadata.labels["kodex.dev/owner-intent"] == "true"
    ' <<<"$current" >/dev/null ||
      fail "immutable ConfigMap is not owned by Kodex: $name"
    if [[ -n "${profile_mode:-}" ]]; then
      portable_delete ConfigMap "$name"
    else
      kubectl --context "$context" -n "$namespace" delete "configmap/$name" \
        --wait=true --timeout=3m >/dev/null
    fi
  done <<<"$names"
}

prune_role_environment_configmaps() {
  [[ -z "${profile_mode:-}" ]] || return 0
  local expected name current referenced names
  expected=$(yq -N -r '
    select(.kind == "ConfigMap" and
      .metadata.labels["app.kubernetes.io/name"] == "kodex-role-environments") |
    .metadata.name
  ' "$render_file")
  [[ "$expected" =~ ^kodex-role-environments-[a-f0-9]{12}$ ]] ||
    fail 'rendered role environment catalog name is invalid'
  referenced=$(kubectl --context "$context" -n "$namespace" get \
    deployment/control-plane deployment/role-image-builder -o json | jq -r '
      [.items[].spec.template.spec.volumes[]? |
        select(.name == "role-environments").configMap.name] | unique | .[]
    ')
  [[ "$referenced" == "$expected" ]] ||
    fail 'workloads do not reference one exact role environment catalog'
  names=$(kubectl --context "$context" -n "$namespace" get configmaps \
    -l app.kubernetes.io/name=kodex-role-environments -o json 2>/dev/null | jq -r '.items[].metadata.name') || fail 'cannot enumerate role environment ConfigMaps'
  while IFS= read -r name; do
    [[ -n "$name" && "$name" != "$expected" ]] || continue
    current=$(kubectl --context "$context" -n "$namespace" get "configmap/$name" -o json)
    jq -e '
      .immutable == true and
      .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
      .metadata.labels["kodex.dev/owner-intent"] == "true" and
      .metadata.labels["app.kubernetes.io/name"] == "kodex-role-environments"
    ' <<<"$current" >/dev/null ||
      fail "role environment catalog is not owned by Kodex: $name"
    if [[ -n "${profile_mode:-}" ]]; then
      portable_delete ConfigMap "$name"
    else
      kubectl --context "$context" -n "$namespace" delete "configmap/$name" \
        --wait=true --timeout=3m >/dev/null
    fi
  done <<<"$names"
}

reconcile_image_admission_policy_parameters() {
  local name=kodex-image-admission-policy current expected current_spec expected_spec
  current=$(kubectl --context "$context" -n "$namespace" get \
    "imageadmissionpolicyparameters.supplychain.kodex.dev/$name" --ignore-not-found -o json 2>/dev/null) ||
    fail 'cannot read image admission policy parameters'
  [[ -n "$current" ]] || return 0
  expected=$(PARAMETERS_NAME="$name" yq -o=json -I=0 '
    select(.apiVersion == "supplychain.kodex.dev/v1alpha1" and
      .kind == "ImageAdmissionPolicyParameters" and
      .metadata.namespace == "kodex-system" and
      .metadata.name == strenv(PARAMETERS_NAME))
  ' "$render_file")
  [[ -n "$expected" ]] || fail 'image admission policy parameters are absent from render'
  current_spec=$(jq -S -c '.spec' <<<"$current")
  expected_spec=$(jq -S -c '.spec' <<<"$expected")
  if [[ "$current_spec" == "$expected_spec" ]]; then
    return 0
  fi
  jq -e '
    .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
    .metadata.labels["kodex.dev/owner-intent"] == "true"
  ' <<<"$current" >/dev/null ||
    fail 'image admission policy parameters are not owned by Kodex'
  if [[ -n "${profile_mode:-}" ]]; then
    portable_delete ImageAdmissionPolicyParameters "$name"
  else
    kubectl --context "$context" -n "$namespace" delete \
      "imageadmissionpolicyparameters.supplychain.kodex.dev/$name" \
      --wait=true --timeout=3m >/dev/null
  fi
}

prepare_image_admission_preflight() {
  [[ -z "${profile_mode:-}" ]] || return 0
  local parameters=kodex-image-admission-policy
  local binding=kodex-image-admission-controller-jobs
  local current expected current_identity expected_identity resource
  current=$(kubectl --context "$context" get \
    "validatingadmissionpolicybinding.admissionregistration.k8s.io/$binding" \
    --ignore-not-found -o json 2>/dev/null) || fail 'cannot read image admission policy binding'
  [[ -n "$current" ]] || return 0
  # До первого применения выпуска тип параметров может ещё не существовать.
  resource=$(kubectl --context "$context" get \
    customresourcedefinition/imageadmissionpolicyparameters.supplychain.kodex.dev \
    --ignore-not-found -o name 2>/dev/null) || fail 'cannot verify image admission policy CRD'
  if [[ -n "$resource" ]]; then
    resource=$(kubectl --context "$context" -n "$namespace" get \
      "imageadmissionpolicyparameters.supplychain.kodex.dev/$parameters" \
      --ignore-not-found -o name 2>/dev/null) || fail 'cannot read image admission policy parameters'
    [[ -z "$resource" ]] || return 0
  fi
  expected=$(BINDING_NAME="$binding" yq -o=json -I=0 '
    select(.apiVersion == "admissionregistration.k8s.io/v1" and
      .kind == "ValidatingAdmissionPolicyBinding" and
      .metadata.name == strenv(BINDING_NAME))
  ' "$render_file")
  [[ -n "$expected" ]] || fail 'image admission policy binding is absent from render'
  current_identity=$(jq -S -c '
    .spec.matchResources.matchPolicy //= "Equivalent" |
    .spec.matchResources.objectSelector //= {} |
    {labels:(.metadata.labels // {}),spec:.spec}
  ' <<<"$current")
  expected_identity=$(jq -S -c '
    .spec.matchResources.matchPolicy //= "Equivalent" |
    .spec.matchResources.objectSelector //= {} |
    {labels:(.metadata.labels // {}),spec:.spec}
  ' <<<"$expected")
  [[ "$current_identity" == "$expected_identity" ]] ||
    fail 'stale image admission policy binding differs from exact render'
  kubectl --context "$context" delete \
    "validatingadmissionpolicybinding.admissionregistration.k8s.io/$binding" \
    --wait=true --timeout=3m >/dev/null
  resource=$(kubectl --context "$context" get \
    "validatingadmissionpolicybinding.admissionregistration.k8s.io/$binding" \
    --ignore-not-found -o name 2>/dev/null) || fail 'cannot verify image admission policy binding deletion'
  [[ -z "$resource" ]] || fail 'stale image admission policy binding remains after deletion'
  printf 'Stale image admission policy binding retired before preflight\n'
}

wait_trust_material() {
  local resource_name certificates bundles
  certificates=$(yq -N -r '
    select(.kind == "Certificate" and
      (strenv(KODEX_DEPLOY_PUBLIC_TLS_MODE) == "enabled" or
       .metadata.name != strenv(KODEX_DEPLOY_PUBLIC_CERTIFICATE_NAME))) |
    .metadata.name
  ' "$render_file" | sort -u) || fail 'cannot enumerate trust Certificates'
  while IFS= read -r resource_name; do
    [[ -n "$resource_name" ]] || continue
    if ! kubectl --context "$context" -n "$namespace" wait --for=condition=Ready \
      "certificate/$resource_name" --timeout=10m >/dev/null; then
      if [[ "$public_tls_mode" == enabled && "$resource_name" == "$public_certificate_name" ]]; then
        retire_owner_managed_public_certificate
      fi
      fail "Certificate is not ready: $resource_name"
    fi
  done <<<"$certificates"
  bundles=$(yq -N -r 'select(.kind == "Bundle") | .metadata.name' "$render_file" | sort -u) || fail 'cannot enumerate trust Bundles'
  while IFS= read -r resource_name; do
    [[ -n "$resource_name" ]] || continue
    kubectl --context "$context" wait --for=condition=Synced \
      "bundle/$resource_name" --timeout=10m >/dev/null ||
      fail "trust Bundle is not synced: $resource_name"
  done <<<"$bundles"
}

public_tls_descendant_count() {
  kubectl --context "$context" -n "$namespace" get \
    certificaterequests.cert-manager.io,orders.acme.cert-manager.io,challenges.acme.cert-manager.io \
    -o json 2>/dev/null | jq -e --arg prefix "$public_certificate_name-" '
      [.items[] | select(.metadata.name | startswith($prefix))] | length
    '
}

retire_owner_managed_public_certificate() {
  [[ -z "${profile_mode:-}" ]] || fail 'portable TLS repair requires a separate fenced operation'
  local certificate_json deadline count
  certificate_json=$(kubectl --context "$context" -n "$namespace" get \
    "certificate/$public_certificate_name" --ignore-not-found -o json 2>/dev/null) ||
    fail 'cannot read public TLS Certificate'
  if [[ -n "$certificate_json" ]]; then
    jq -e \
      --arg namespace "$namespace" \
      --arg name "$public_certificate_name" '
        .apiVersion == "cert-manager.io/v1" and
        .kind == "Certificate" and
        .metadata.namespace == $namespace and
        .metadata.name == $name and
        .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
        .metadata.labels["kodex.dev/owner-intent"] == "true"
      ' <<<"$certificate_json" >/dev/null ||
      fail 'public TLS Certificate is not owned by Kodex'
    kubectl --context "$context" -n "$namespace" delete \
      "certificate/$public_certificate_name" --wait=true --timeout=3m >/dev/null
  fi
  deadline=$((SECONDS + 180))
  while ((SECONDS < deadline)); do
    count=$(public_tls_descendant_count) || fail 'cannot read public TLS ACME descendants'
    [[ "$count" == 0 ]] && return 0
    sleep 2
  done
  fail 'public TLS ACME descendants were not garbage-collected'
}

verify_public_tls_deferred() {
  local certificate count
  certificate=$(kubectl --context "$context" -n "$namespace" get \
    "certificate/$public_certificate_name" --ignore-not-found -o name 2>/dev/null) ||
    fail 'cannot read public TLS Certificate'
  [[ -z "$certificate" ]] || fail 'deferred public TLS Certificate remains active'
  count=$(public_tls_descendant_count) || fail 'cannot read public TLS ACME descendants'
  [[ "$count" == 0 ]] ||
    fail 'deferred public TLS ACME descendants remain active'
}

defer_public_tls() {
  retire_owner_managed_public_certificate
}

canonical_address_list() {
  local family=$1 value=$2
  python3 - "$family" "$value" <<'PY'
import ipaddress
import sys

family = int(sys.argv[1])
raw = sys.argv[2]
if not raw:
    raise SystemExit(0)
values = raw.split(",")
if any(not value or value.strip() != value for value in values):
    raise SystemExit("address list must be a comma-separated list without whitespace")
canonical = []
for value in values:
    if any(marker in value for marker in ("*", "/", "%")):
        raise SystemExit("wildcards, CIDRs and scoped addresses are forbidden")
    address = ipaddress.ip_address(value)
    if address.version != family:
        raise SystemExit(f"address family mismatch: {value}")
    canonical.append(str(address))
if len(canonical) != len(set(canonical)):
    raise SystemExit("duplicate address")
print("\n".join(sorted(canonical)))
PY
}

# shellcheck source=dns-address-normalization.sh
source "${BASH_SOURCE[0]%"${BASH_SOURCE[0]##*/}"}dns-address-normalization.sh"

public_tls_http_probe() {
  local san=$1 address=$2 timeout_seconds=$3 resolve_address http_code
  resolve_address=$address
  [[ "$address" != *:* ]] || resolve_address="[$address]"
  http_code=$(timeout "${timeout_seconds}s" curl --silent --show-error \
    --output /dev/null --write-out '%{http_code}' --noproxy '*' \
    --connect-timeout "$timeout_seconds" --max-time "$timeout_seconds" \
    --resolve "$san:80:$resolve_address" --header "Host: $san" \
    "http://$san/.well-known/acme-challenge/kodex-preflight-$$-$RANDOM") ||
    fail "public TLS HTTP-01 endpoint is unreachable: $san/$address"
  [[ "$http_code" =~ ^[1-4][0-9]{2}$ ]] ||
    fail "public TLS HTTP-01 endpoint returned an invalid status: $san/$address/$http_code"
}

public_tls_preflight() {
  local certificate_file="$temporary_directory/public-certificate.json"
  local certificate_count issuer_name issuer_kind issuer_group issuer_json
  local dns_timeout_seconds=${KODEX_PUBLIC_TLS_DNS_TIMEOUT_SECONDS:-10}
  local http_timeout_seconds=${KODEX_PUBLIC_TLS_HTTP_TIMEOUT_SECONDS:-10}
  local allowed_ipv4_raw=${KODEX_PUBLIC_TLS_ALLOWED_IPV4_ADDRESSES:-}
  local allowed_ipv6_raw=${KODEX_PUBLIC_TLS_ALLOWED_IPV6_ADDRESSES:-}
  local allowed_ipv4_output allowed_ipv6_output san dns_output address normalized names
  local -a allowed_ipv4=() allowed_ipv6=() sans=() san_ipv4=() san_ipv6=()
  local -a observed_ipv4=() observed_ipv6=()

  for command_name in curl dig python3 timeout; do
    command -v "$command_name" >/dev/null 2>&1 || fail "$command_name is required for public TLS preflight"
  done
  [[ "$dns_timeout_seconds" =~ ^[1-9][0-9]?$ ]] ||
    fail 'KODEX_PUBLIC_TLS_DNS_TIMEOUT_SECONDS must be between 1 and 99'
  [[ "$http_timeout_seconds" =~ ^[1-9][0-9]?$ ]] ||
    fail 'KODEX_PUBLIC_TLS_HTTP_TIMEOUT_SECONDS must be between 1 and 99'

  certificate_count=$(yq -o=json -I=0 '
    select(.apiVersion == "cert-manager.io/v1" and .kind == "Certificate" and
      .metadata.namespace == "kodex-system" and
      .metadata.name == strenv(KODEX_DEPLOY_PUBLIC_CERTIFICATE_NAME))
  ' "$render_file" | jq -s 'length')
  [[ "$certificate_count" == 1 ]] || fail 'exactly one public TLS Certificate is required in render'
  yq -o=json -I=0 '
    select(.apiVersion == "cert-manager.io/v1" and .kind == "Certificate" and
      .metadata.namespace == "kodex-system" and
      .metadata.name == strenv(KODEX_DEPLOY_PUBLIC_CERTIFICATE_NAME))
  ' "$render_file" >"$certificate_file"
  jq -e '
    .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
    .metadata.labels["kodex.dev/owner-intent"] == "true" and
    (.spec.dnsNames | type == "array" and length > 0) and
    all(.spec.dnsNames[];
      type == "string" and
      test("^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$") and
      (contains("*") | not)) and
    (.spec.dnsNames | length == (unique | length)) and
    (.spec.issuerRef.name | type == "string" and
      test("^[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?$")) and
    (.spec.issuerRef.kind // "Issuer") == "ClusterIssuer" and
    (.spec.issuerRef.group // "cert-manager.io") == "cert-manager.io"
  ' "$certificate_file" >/dev/null || fail 'public TLS Certificate contract is invalid'

  issuer_name=$(jq -r '.spec.issuerRef.name' "$certificate_file")
  issuer_kind=$(jq -r '.spec.issuerRef.kind // "Issuer"' "$certificate_file")
  issuer_group=$(jq -r '.spec.issuerRef.group // "cert-manager.io"' "$certificate_file")
  [[ "$issuer_kind" == ClusterIssuer && "$issuer_group" == cert-manager.io ]] ||
    fail 'public TLS Certificate must reference an exact cert-manager ClusterIssuer'
  issuer_json=$(kubectl --context "$context" get \
    "clusterissuer.cert-manager.io/$issuer_name" -o json 2>/dev/null) ||
    fail "public TLS ClusterIssuer is absent: $issuer_name"
  jq -e --arg name "$issuer_name" '
    .apiVersion == "cert-manager.io/v1" and .kind == "ClusterIssuer" and
    .metadata.name == $name and
    any(.status.conditions[]?; .type == "Ready" and .status == "True")
  ' <<<"$issuer_json" >/dev/null || fail "public TLS ClusterIssuer is not ready: $issuer_name"

  allowed_ipv4_output=$(canonical_address_list 4 "$allowed_ipv4_raw") ||
    fail 'KODEX_PUBLIC_TLS_ALLOWED_IPV4_ADDRESSES is invalid'
  allowed_ipv6_output=$(canonical_address_list 6 "$allowed_ipv6_raw") ||
    fail 'KODEX_PUBLIC_TLS_ALLOWED_IPV6_ADDRESSES is invalid'
  mapfile -t allowed_ipv4 <<<"$allowed_ipv4_output"
  mapfile -t allowed_ipv6 <<<"$allowed_ipv6_output"
  [[ -n "$allowed_ipv4_output" || -n "$allowed_ipv6_output" ]] ||
    fail 'at least one public TLS allowed address is required'
  names=$(jq -er '.spec.dnsNames[]' "$certificate_file") || fail 'cannot enumerate public TLS SANs'
  mapfile -t sans <<<"$names"

  for san in "${sans[@]}"; do
    dns_output=$(timeout "$((dns_timeout_seconds + 2))s" \
      dig +time="$dns_timeout_seconds" +tries=1 +short A "$san") ||
      fail "public TLS DNS A lookup failed: $san"
    normalized=$(canonical_dns_addresses 4 <<<"$dns_output") ||
      fail "cannot normalize public TLS IPv4 addresses: $san"
    san_ipv4=()
    [[ -z "$normalized" ]] || mapfile -t san_ipv4 <<<"$normalized"
    dns_output=$(timeout "$((dns_timeout_seconds + 2))s" \
      dig +time="$dns_timeout_seconds" +tries=1 +short AAAA "$san") ||
      fail "public TLS DNS AAAA lookup failed: $san"
    normalized=$(canonical_dns_addresses 6 <<<"$dns_output") ||
      fail "cannot normalize public TLS IPv6 addresses: $san"
    san_ipv6=()
    [[ -z "$normalized" ]] || mapfile -t san_ipv6 <<<"$normalized"
    ((${#san_ipv4[@]} + ${#san_ipv6[@]} > 0)) ||
      fail "public TLS SAN has no A or AAAA records: $san"
    for address in "${san_ipv4[@]}"; do
      printf '%s\n' "${allowed_ipv4[@]}" | grep -Fxq -- "$address" ||
        fail "public TLS SAN resolves to an unauthorized IPv4 address: $san/$address"
      observed_ipv4+=("$address")
      public_tls_http_probe "$san" "$address" "$http_timeout_seconds"
    done
    for address in "${san_ipv6[@]}"; do
      printf '%s\n' "${allowed_ipv6[@]}" | grep -Fxq -- "$address" ||
        fail "public TLS SAN resolves to an unauthorized IPv6 address: $san/$address"
      observed_ipv6+=("$address")
      public_tls_http_probe "$san" "$address" "$http_timeout_seconds"
    done
  done

  normalized=$(printf '%s\n' "${observed_ipv4[@]}" | sed '/^$/d' | sort -u) ||
    fail 'cannot collect public TLS IPv4 addresses'
  [[ "$normalized" == "$allowed_ipv4_output" ]] ||
    fail 'public TLS allowed IPv4 addresses differ from the rendered SAN DNS snapshot'
  normalized=$(printf '%s\n' "${observed_ipv6[@]}" | sed '/^$/d' | sort -u) ||
    fail 'cannot collect public TLS IPv6 addresses'
  [[ "$normalized" == "$allowed_ipv6_output" ]] ||
    fail 'public TLS allowed IPv6 addresses differ from the rendered SAN DNS snapshot'
}

if [[ "$mode" == defer-public-tls ]]; then
  [[ "$public_tls_mode" == deferred ]] ||
    fail 'defer-public-tls requires deferred public TLS mode'
  defer_public_tls
  verify_public_tls_deferred
  printf 'Kodex public TLS issuance deferred\n'
  exit 0
fi

wait_authority_projections() {
	local phase=${1:-all} name required_keys allowed_keys event_scoped deadline secret_json scoped_registry projections
	[[ "$phase" == bootstrap || "$phase" == all ]] ||
		fail "authority projection phase is invalid: $phase"
	scoped_registry="$temporary_directory/authority-projections-$phase.json"
  python3 "$repository_root/tools/install/authority_registry.py" projection-plan \
    --render "$render_file" --projection-registry "$projection_registry" --output "$scoped_registry"
  jq -e '(.secrets | length) > 0' "$scoped_registry" >/dev/null || fail 'rendered authority projections are absent'
	projections=$(jq -r --arg phase "$phase" '
		.secrets[] |
		select(.dynamic == true) |
		select($phase == "all" or
			(any(.items[]; .key == "issuance_directive_jti") | not)) |
		[.name,
			([.items[] | select(.required != false) | .key] | sort | @json),
			([.items[].key] | sort | @json),
			(any(.items[]; .key == "issuance_directive_jti") | tostring)] | @tsv' \
			"$scoped_registry") || fail 'cannot enumerate authority Secret projections'
	while IFS=$'\t' read -r name required_keys allowed_keys event_scoped; do
		[[ -n "$name" ]] || continue
		deadline=$((SECONDS + 600))
		while ((SECONDS < deadline)); do
			if secret_json=$(kubectl --context "$context" -n "$namespace" \
				get secret "$name" -o json 2>/dev/null) &&
				jq -e --argjson required "$required_keys" --argjson allowed "$allowed_keys" \
				--argjson event_scoped "$event_scoped" '
				(.metadata.annotations["kodex.dev/secret-generation"] // "") as $generation |
				(.data // {}) as $data |
				([$data | keys[] | select(. != "_generation")] | sort) as $actual |
				.metadata.labels["app.kubernetes.io/managed-by"] ==
					"internal-rpc-authority-publisher" and
				.metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
				.type == "Opaque" and
				(
					($event_scoped and $generation == "0" and ($data | length) == 0) or
					(
						($generation | test("^[1-9][0-9]*$")) and
						(($data["_generation"] // "" | @base64d) == $generation) and
						(($required - $actual) | length == 0) and
						(($actual - $allowed) | length == 0) and
						($data | length) > 1 and
						all($data[]; type == "string" and length > 0)
					)
				)
			' <<<"$secret_json" >/dev/null 2>&1; then
				break
			fi
      sleep 2
    done
    ((SECONDS < deadline)) || fail "authority Secret projection is not ready: $name"
	done <<<"$projections"
}

wait_workloads() {
  local kind name resource workloads
  workloads=$(yq -N -r '
    select(.kind == "Deployment" or .kind == "StatefulSet" or .kind == "DaemonSet") |
    [.kind,.metadata.name] | @tsv
  ' "$render_file" | sort -u) || fail 'cannot enumerate release workloads'
  while IFS=$'\t' read -r kind name; do
    [[ -n "$kind" && -n "$name" ]] || continue
    resource=${kind,,}
    kubectl --context "$context" -n "$namespace" rollout status "$resource/$name" \
      --timeout=15m >/dev/null || fail "workload rollout failed: $kind/$name"
  done <<<"$workloads"
}

wait_system_assistant() {
	local deadline warm_json pvc_name pvc_json leader_uid pods_json leader_pod endpoint
	deadline=$((SECONDS + 15 * 60))
	while ((SECONDS < deadline)); do
		if warm_json=$(kubectl --context "$context" -n "$runtime_namespace" get pod/system-assistant-warm -o json 2>/dev/null) &&
			[[ -n "$warm_json" ]] && jq -e '
			any(.status.conditions[]?; .type == "Ready" and .status == "True")
		' <<<"$warm_json" >/dev/null; then
			pvc_name=$(jq -r '.spec.volumes[]? | select(.name == "session") | .persistentVolumeClaim.claimName // ""' <<<"$warm_json")
			if pvc_json=$(kubectl --context "$context" -n "$runtime_namespace" get "pvc/$pvc_name" -o json 2>/dev/null) &&
				[[ -n "$pvc_json" ]] && jq -e '
				.status.phase == "Bound" and
				(.spec.storageClassName | type == "string" and length > 0)
			' <<<"$pvc_json" >/dev/null; then
				break
			fi
		fi
		sleep 2
	done
	((SECONDS < deadline)) || fail 'system assistant warm Pod or session PVC is not ready'

	deadline=$((SECONDS + 2 * 60))
	while ((SECONDS < deadline)); do
		if ! leader_uid=$(kubectl --context "$context" -n "$namespace" get lease/runtime-controller-leader \
			-o jsonpath='{.spec.holderIdentity}' 2>/dev/null) || [[ -z "$leader_uid" ]] ||
			! pods_json=$(kubectl --context "$context" -n "$namespace" get pods \
				-l app.kubernetes.io/name=runtime-controller -o json 2>/dev/null); then
			sleep 2
			continue
		fi
		leader_pod=$(jq -r --arg uid "$leader_uid" \
			'[.items[]? | select(.metadata.uid == $uid) | .metadata.name] | first // ""' \
			<<<"$pods_json")
		if [[ -n "$leader_pod" ]]; then
			if [[ "${assistant_readback_transport:-api-proxy}" == port-forward ]]; then
				if python3 "$repository_root/tools/install/assistant_readback.py" --context "$context" \
					--pod "$leader_pod" --pod-uid "$leader_uid" >/dev/null 2>&1; then
					return
				fi
			else
				endpoint="/api/v1/namespaces/$namespace/pods/${leader_pod}:9090/proxy/assistant/readyz"
				if kubectl --context "$context" get --raw "$endpoint" >/dev/null 2>&1; then
					return
				fi
			fi
		fi
		sleep 2
	done
	fail 'system assistant readiness was not reported by the runtime-controller leader'
}

verify_runtime_namespace_boundary() {
  local controller=system:serviceaccount:kodex-system:runtime-controller
  local broker=system:serviceaccount:kodex-system:secret-broker
  local runner=system:serviceaccount:kodex-runtime:agent-runner
  local actual verb resource target_namespace expected principal status
  local diagnostic="$temporary_directory/runtime-rbac.stderr"
  while IFS='|' read -r expected verb resource target_namespace principal; do
    status=0
    actual=$(kubectl --context "$context" auth can-i "$verb" "$resource" \
      --namespace "$target_namespace" --as "$principal" 2>"$diagnostic") || status=$?
    # Ожидаемый запрет CLI возвращает exit1; ошибка проверки не считается запретом.
    [[ ! -s "$diagnostic" ]] || fail 'runtime namespace RBAC check unavailable'
    case "$status:$actual" in
      0:yes|1:no) ;;
      *) fail 'runtime namespace RBAC response is invalid' ;;
    esac
    [[ "$actual" == "$expected" ]] ||
      fail "runtime namespace RBAC mismatch: $verb $resource $target_namespace expected=$expected"
  done <<EOF
yes|create|pods|$runtime_namespace|$controller
yes|create|secrets|$runtime_namespace|$controller
yes|create|persistentvolumeclaims|$runtime_namespace|$controller
yes|update|leases|$namespace|$controller
no|get|secrets|$namespace|$controller
yes|create|secrets|$runtime_namespace|$broker
yes|delete|secrets|$runtime_namespace|$broker
no|get|secrets|$namespace|$broker
no|get|secrets|$runtime_namespace|$runner
no|create|pods|$runtime_namespace|$runner
EOF
}

apply_workloads_after_authority() {
  ensure_email_projection_secret
  # Фоновые consumers начинают authority readback вместе. Старый HTTP gateway
  # не передаёт modelId, поэтому до смены owners платная проба недоступна.
  # Main role-image-builder сохраняет собственные readiness gates зависимостей.
	apply_render workloads '
    select(.kind == "Deployment" or .kind == "DaemonSet" or .kind == "CronJob") |
    select(.kind != "Deployment" or .metadata.namespace != "kodex-system" or
      (.metadata.name != "control-api-gateway" and .metadata.name != "staff-control-center"))
  '
  if [[ "$clamav_storage_profile" == node-local-rwo ]]; then
    kubectl --context "$context" -n "$namespace" rollout status deployment/clamav-egress-gateway --timeout=5m >/dev/null ||
      fail 'ClamAV egress gateway is unavailable before database bootstrap'
    local clamav_bootstrap_job
    clamav_bootstrap_job=$(yq -r 'select(.kind == "Job" and .metadata.annotations."kodex.dev/clamav-bootstrap-sha256" != null) | .metadata.name' "$render_file")
    [[ "$clamav_bootstrap_job" =~ ^clamav-db-bootstrap-[a-f0-9]{16}$ ]] || fail 'exact ClamAV bootstrap Job is required'
    apply_job "$clamav_bootstrap_job"
  fi
  kubectl --context "$context" -n "$namespace" rollout status deployment/control-plane --timeout=15m >/dev/null ||
    fail 'control plane is unavailable before provider bootstrap'
  python3 "$repository_root/tools/install/provider-bootstrap.py" recover --context "$context" "${provider_arguments[@]}"
  python3 -B "$repository_root/tools/install/provider_probe_rollout.py" owners --context "$context" --render "$render_file" ||
    fail 'provider probe owner rollout is incomplete'
  apply_render provider-probe-api '
    select(.kind == "Deployment" and .metadata.namespace == "kodex-system" and .metadata.name == "control-api-gateway")
  '
  # Прежний gateway игнорирует тело этой команды. Новый клиент выпускается
  # только после ухода всех таких Pod, включая уже исключённые из endpoints.
  python3 -B "$repository_root/tools/install/provider_probe_rollout.py" gateway --context "$context" --render "$render_file" ||
    fail 'provider probe gateway rollout is incomplete'
  apply_render provider-probe-client '
    select(.kind == "Deployment" and .metadata.namespace == "kodex-system" and .metadata.name == "staff-control-center")
  '
  for dependency in egress-gateway kodex-image-registry-promotion; do
    kubectl --context "$context" -n "$namespace" rollout status "deployment/$dependency" \
      --timeout=15m >/dev/null || fail "release materializer dependency failed: $dependency"
  done
  apply_job "$materializer_job_name"
  for dependency in kodex-image-registry-pull kodex-buildkit; do
    kubectl --context "$context" -n "$namespace" rollout status "deployment/$dependency" \
      --timeout=15m >/dev/null || fail "role image builder dependency failed: $dependency"
  done
  wait_workloads
  prune_role_environment_configmaps
}

if [[ "$mode" == prepare-preflight ]]; then
  prepare_image_admission_preflight
  printf 'Kodex platform preflight preparation completed\n'
  exit 0
fi

if [[ "$mode" == preflight ]]; then
  if [[ "$public_tls_mode" == enabled ]]; then
    public_tls_preflight
  fi
  crd_file=$(render_filter preflight-custom-resource-definitions \
    'select(.kind == "CustomResourceDefinition")')
  kubectl --context "$context" apply --server-side --dry-run=server \
    --field-manager=kodex-install \
    -f "$crd_file" >/dev/null

  preflight_expression='select(
    (strenv(KODEX_DEPLOY_PUBLIC_TLS_MODE) == "enabled" or
     .kind != "Certificate" or
     .metadata.name != strenv(KODEX_DEPLOY_PUBLIC_CERTIFICATE_NAME)) and
    .kind != "CustomResourceDefinition" and .kind != "Secret" and
    .kind != "Job" and (.kind != "ConfigMap" or .immutable != true)'
  served_api_versions=$(kubectl --context "$context" --request-timeout=15s api-versions)
  # Переменные ниже принадлежат yq, не Bash.
  # shellcheck disable=SC2016
  rendered_api_versions=$(yq -N -r '
    select(.kind == "CustomResourceDefinition") |
    .spec.group as $group | .spec.versions[] | select(.served == true) |
    $group + "/" + .name
  ' "$render_file" | sort -u) || fail 'cannot enumerate CustomResourceDefinition API versions'
  while IFS= read -r api_version; do
    [[ -n "$api_version" ]] || continue
    [[ "$api_version" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?/v[0-9][a-z0-9]*$ ]] ||
      fail "rendered CustomResourceDefinition API version is invalid: $api_version"
    if ! rg -Fx -- "$api_version" <<<"$served_api_versions" >/dev/null; then
      preflight_expression+=" and .apiVersion != \"$api_version\""
    fi
  done <<<"$rendered_api_versions"
  preflight_expression+=')'
  known_resources_file=$(render_filter preflight-known-resources "$preflight_expression")
  python3 "$repository_root/tools/install/portable_state.py" preflight-apply \
    --context "$context" --render "$render_file" --manifest "$known_resources_file"
  preflight_recreated_resources immutable-configmaps \
    'select(.kind == "ConfigMap" and .immutable == true)'
  preflight_recreated_resources jobs 'select(.kind == "Job")'
  ensure_seed_secret internal-rpc-authority-restore-evidence
  ensure_seed_secret internal-rpc-authority-snapshot
  ensure_email_projection_secret --dry-run
  printf 'Kodex platform deployment preflight completed\n'
  exit 0
fi

if [[ "$mode" == apply || "$mode" == upgrade ]]; then
  if [[ "$public_tls_mode" == deferred ]]; then
    defer_public_tls
  elif [[ "$public_tls_mode" == enabled ]]; then
    public_tls_preflight
  fi
  apply_render custom-resource-definitions 'select(.kind == "CustomResourceDefinition")'
  rendered_crds=$(yq -N -r 'select(.kind == "CustomResourceDefinition") | .metadata.name' "$render_file") || fail 'cannot enumerate CustomResourceDefinitions'
  while IFS= read -r resource_name; do
    [[ -n "$resource_name" ]] || continue
    kubectl --context "$context" wait --for=condition=Established \
      "customresourcedefinition/$resource_name" --timeout=3m >/dev/null ||
      fail "CustomResourceDefinition was not established: $resource_name"
  done <<<"$rendered_crds"

  reconcile_image_admission_policy_parameters
  ensure_seed_secret internal-rpc-authority-restore-evidence
  ensure_seed_secret internal-rpc-authority-snapshot
  reconcile_immutable_configmaps
  # Параметры должны существовать до включения bindings с parameterNotFoundAction=Deny.
  # Порядок документов Kustomize не является порядком зависимостей Kubernetes API.
  apply_render foundation-namespaces 'select(.kind == "Namespace")'
  apply_render foundation-parameters '
    select(.kind == "ConfigMap" or .kind == "ImageAdmissionPolicyParameters")
  '
  apply_render foundation '
    select(.kind != "CustomResourceDefinition" and .kind != "Deployment" and
      .kind != "StatefulSet" and .kind != "DaemonSet" and .kind != "Job" and
      .kind != "CronJob" and .kind != "Secret" and .kind != "Namespace" and
      .kind != "ConfigMap" and .kind != "ImageAdmissionPolicyParameters" and
      (strenv(KODEX_DEPLOY_PUBLIC_TLS_MODE) == "enabled" or
       .kind != "Certificate" or
       .metadata.name != strenv(KODEX_DEPLOY_PUBLIC_CERTIFICATE_NAME)))
  '
  wait_trust_material
  apply_render statefulsets 'select(.kind == "StatefulSet")'
  wait_statefulset kodex-postgresql
  wait_statefulset kodex-nats
  wait_statefulset email-bridge-postgresql

  apply_job email-bridge-migration
  apply_job internal-rpc-authority-migrate
  apply_job control-plane-migrate
  apply_job kodex-postgresql-runtime-credentials
  apply_job control-plane-broker-bootstrap
  if [[ -n "$completion_output" ]]; then
    python3 "$repository_root/tools/install/bootstrap_completion.py" capture \
      --render "$render_file" --context "$context" --output "$completion_output"
    completion_sha=$(sha256sum "$completion_output" | awk '{print $1}')
    completion_arguments=(--bootstrap-completion-receipt "$completion_output" --bootstrap-completion-sha256 "$completion_sha")
  fi

  if [[ "$mode" == apply ]]; then
    apply_render authority-publisher '
      select(.kind == "Deployment" and .metadata.name == "internal-rpc-authority-publisher")
    '
  fi
	# Publisher materializes bootstrap keys before it can become Ready: full
	# readiness requires readbacks from workloads applied in the next phase.
	wait_authority_projections bootstrap

  apply_workloads_after_authority

fi

if [[ "$mode" == resume-authority-bootstrap ]]; then
  [[ -n "$profile_mode" ]] || fail 'authority resume requires a portable profile'
  python3 "$repository_root/tools/install/authority_registry.py" preflight-resume --render "$render_file" --context "$context" "${completion_arguments[@]}"
  apply_render authority-registry 'select(.kind == "ConfigMap" and .metadata.name == "internal-rpc-authority-publisher-target-registry")'
  apply_render authority-publisher 'select(.kind == "Deployment" and .metadata.name == "internal-rpc-authority-publisher")'
  wait_authority_projections bootstrap
  apply_workloads_after_authority
fi

if [[ "$mode" == resume-authority-published ]]; then
  [[ -n "$profile_mode" ]] || fail 'published authority resume requires a portable profile'
  python3 "$repository_root/tools/install/authority_registry.py" preflight-published --render "$render_file" --context "$context" "${completion_arguments[@]}"
  wait_authority_projections bootstrap
  apply_workloads_after_authority
fi

if [[ "$mode" == resume-workloads ]]; then
  [[ -n "$profile_mode" ]] || fail 'workload resume requires a portable profile'
  python3 "$repository_root/tools/install/authority_registry.py" preflight-workloads \
    --render "$render_file" --context "$context" "${previous_arguments[@]}" --clamav-mode "$clamav_mode" --artifact-antivirus-mode "$artifact_antivirus_mode" --clamav-storage-profile "$clamav_storage_profile" --clamav-mirrors "$clamav_mirrors" "${completion_arguments[@]}"
  # Только profile assets/parameters/policy; authority registry и publisher history прежние.
  apply_render bootstrap-observability '
    select(.metadata.labels."kodex.dev/observability-profile" == "disabled" and
      (.kind == "ConfigMap" or .kind == "ValidatingAdmissionPolicy" or
       .kind == "ImageAdmissionPolicyParameters"))
  '
  if [[ "$repair_api_endpoints" == true ]]; then
    apply_render bootstrap-api-endpoint-repair '
      select(.kind == "NetworkPolicy" and
        (.metadata.name == "control-plane-exact-runtime-paths" or
         .metadata.name == "secret-broker-exact-runtime-paths" or
         .metadata.name == "internal-rpc-authority-publisher-exact-paths"))
    '
  fi
  sandbox_profile=$(yq -N -r '
    select(.kind == "ConfigMap" and .metadata.labels."kodex.dev/provider-sandbox-profile" == "v1") | .kind
  ' "$render_file") || fail 'cannot read provider sandbox profile from release render'
  if [[ -n "$sandbox_profile" ]]; then
    apply_render bootstrap-provider-sandbox '
      select((.kind == "ConfigMap" and .metadata.labels."kodex.dev/provider-sandbox-profile" == "v1") or
        (.kind == "ValidatingAdmissionPolicyBinding" and .metadata.name == "runtime-role-pod-exact-secret-projection"))
    '
  fi
  if [[ "$clamav_storage_profile" == node-local-rwo ]]; then
    apply_render bootstrap-clamav-local-storage 'select(.kind == "PersistentVolumeClaim" and .metadata.name == "clamav-database-local")'
  fi
  wait_authority_projections bootstrap
  apply_workloads_after_authority
fi

if [[ "$public_tls_mode" == deferred ]]; then
  verify_public_tls_deferred
fi
wait_trust_material
wait_authority_projections all
wait_workloads
verify_runtime_namespace_boundary
assistant_pod=""
if [[ "$provider_metadata" == DEFERRED ]]; then
  assistant_pod=$(kubectl --context "$context" -n "$runtime_namespace" get pod system-assistant-warm \
    --ignore-not-found --request-timeout=10s -o name) || fail 'system assistant state readback failed'
fi
if [[ "$provider_metadata" != DEFERRED || "$require_model_readiness" == true || -n "$assistant_pod" ]]; then
  wait_system_assistant
  assistant_status=READY
else
  assistant_status=DEFERRED
fi
if ((${#completion_arguments[@]})); then
  python3 "$repository_root/tools/install/authority_registry.py" verify-bootstrap \
    --render "$render_file" --context "$context" "${completion_arguments[@]}"
fi
for job_name in kodex-postgresql-runtime-credentials internal-rpc-authority-migrate \
  control-plane-migrate control-plane-broker-bootstrap "$materializer_job_name" \
  email-bridge-migration; do
  if ((${#completion_arguments[@]})) && [[ "$job_name" != "$materializer_job_name" ]]; then
    # Только пять bootstrap Jobs уже проверены по receipt; другие Jobs обязательны live.
    continue
  fi
  job_succeeded=$(kubectl --context "$context" -n "$namespace" get "job/$job_name" \
    -o jsonpath='{.status.succeeded}' 2>/dev/null) || fail "cannot read Job status: $job_name"
  [[ "$job_succeeded" == 1 ]] || fail "Job readback failed: $job_name"
done
failing_pods=$(kubectl --context "$context" -n "$namespace" get pods -o json | jq -r '
  [.items[] | select(any(.status.containerStatuses[]?;
    .state.waiting.reason == "CrashLoopBackOff" or .state.waiting.reason == "ImagePullBackOff" or
    .state.waiting.reason == "ErrImagePull" or .state.waiting.reason == "CreateContainerConfigError")) |
    .metadata.name] | join(",")
')
[[ -z "$failing_pods" ]] || fail "failing Pods remain: $failing_pods"
failing_runtime_pods=$(kubectl --context "$context" -n "$runtime_namespace" get pods -o json | jq -r '
  [.items[] | select(any(.status.containerStatuses[]?;
    .state.waiting.reason == "CrashLoopBackOff" or .state.waiting.reason == "ImagePullBackOff" or
    .state.waiting.reason == "ErrImagePull" or .state.waiting.reason == "CreateContainerConfigError")) |
    .metadata.name] | join(",")
')
[[ -z "$failing_runtime_pods" ]] || fail "failing runtime Pods remain: $failing_runtime_pods"
# Единственная запись profile выполняется после всех существующих Job/workload gates.
if [[ "$migration_adoption" == true && "$mode" == upgrade ]]; then
  verify_migration_adoption commit
fi
if [[ "$migration_adoption" == true ]]; then
  verify_migration_adoption readback
fi
if [[ -n "${profile_mode:-}" ]]; then
  timeout 180s python3 "$repository_root/tools/install/portable_state.py" readback \
    --context "$context" --render "$render_file" "${completion_arguments[@]}"
fi
printf '{"modelProvider":"%s","assistantReadiness":"%s"}\n' "$provider_mode" "$assistant_status"
printf 'Kodex platform deployment completed: %s render_sha256=%s\n' \
  "$mode" "$(sha256sum "$render_file" | awk '{print $1}')"
