#!/usr/bin/env bash
set -euo pipefail

# Локальный CI/CD потребляет уже проверенный render по точному digest.
# Ни токен GitHub, ни изменение Variables/Secrets/runner policy здесь не нужны.
fail() { printf 'Portable release failed: %s\n' "$*" >&2; exit 1; }
mode=""
signed_tag=""
signed_bundle=""
source_profile=()
source_profile_sha=""
context=""
kubeconfig=""
expected_cluster_uid=""
expected_installation_namespace=""
parked_queue_receipt=""
parked_queue_sha=""
resume_check_only=false
expected_resume_inventory_sha=""
migration_adoption_dossier=""
migration_adoption=false
kubeconfig_arguments=()
adoption_arguments=()
render=""
expected_sha=""
preimage=""
upgrade_readback=""
previous_render=""
previous_sha=""
buildkit_profile=standard
repair_api_endpoints=false
clamav_mode=enabled
clamav_mirrors=""
clamav_storage_profile=shared-rwx
artifact_antivirus_mode=required
image_policy_inputs_mode=direct
provider_profile_arguments=()
previous_arguments=()
preserve_observability_profile=false
arguments=()
repair_egress_secret_access=false
component_image_profile=""
component_image_sha=""
base_release_lock=""
previous_component_image_profile=""
previous_component_image_sha=""
completion_receipt=""
completion_sha=""
completion_origin=""
allow_reconciled_completion=false
completion_arguments=()
assistant_readback_transport=api-proxy
require_model_readiness=false
assistant_readback_arguments=()

while (($#)); do
  case "$1" in
    --kubeconfig) [[ -n "${2:-}" ]] || fail 'explicit kubeconfig is required'; kubeconfig="${2:-}"; shift 2 ;;
    --migration-adoption-dossier) [[ -n "${2:-}" ]] || fail 'migration adoption dossier is required'; migration_adoption_dossier="${2:-}"; shift 2 ;;
    --assistant-readback-transport) assistant_readback_transport="${2:-}"; shift 2 ;;
    --require-model-readiness) require_model_readiness=true; shift ;;
    --mode) mode="${2:-}"; shift 2 ;;
    --signed-tag) [[ -n "${2:-}" ]] || fail 'signed release tag is required'; signed_tag="$2"; shift 2 ;;
    --source-profile-sha256) [[ "${2:-}" =~ ^[0-9a-f]{64}$ && -z "$source_profile_sha" ]] || fail 'one exact release source digest is required'; source_profile_sha="$2"; shift 2 ;;
    --source-profile) [[ "${2:-}" == /* && ${#source_profile[@]} -eq 0 ]] || fail 'one absolute release source profile is required'; source_profile=(--source-profile "$2"); shift 2 ;;
    --signed-bundle) [[ -n "${2:-}" ]] || fail 'signed release bundle is required'; signed_bundle="$2"; shift 2 ;;
    --context) context="${2:-}"; shift 2 ;;
    --expected-cluster-uid) expected_cluster_uid="${2:-}"; shift 2 ;;
    --expected-installation-namespace) expected_installation_namespace="${2:-}"; shift 2 ;;
    --parked-queue-receipt) [[ -n "${2:-}" ]] || fail 'parked queue receipt is required'; parked_queue_receipt="$2"; shift 2 ;;
    --parked-queue-sha256) [[ -n "${2:-}" ]] || fail 'parked queue digest is required'; parked_queue_sha="$2"; shift 2 ;;
    --resume-check-only) resume_check_only=true; shift ;;
    --expected-resume-inventory-sha256)
      [[ "${2:-}" =~ ^[a-f0-9]{64}$ ]] || fail 'resume inventory digest is invalid'
      expected_resume_inventory_sha="$2"; shift 2 ;;
    --render) render="${2:-}"; shift 2 ;;
    --render-sha256) expected_sha="${2:-}"; shift 2 ;;
    --preimage-directory) preimage="${2:-}"; shift 2 ;;
    --readback-upgrade-from) [[ -n "${2:-}" ]] || fail 'guarded upgrade preimage is required'; upgrade_readback="$2"; shift 2 ;;
    --previous-render) previous_render="${2:-}"; shift 2 ;;
    --previous-render-sha256) previous_sha="${2:-}"; shift 2 ;;
    --image-policy-inputs-mode) image_policy_inputs_mode="${2:-}"; shift 2 ;;
    --preserve-observability-profile) preserve_observability_profile=true; shift ;;
    --clamav-storage-profile) clamav_storage_profile="${2:-}"; shift 2 ;;
    --clamav-mirrors) clamav_mirrors="${2:-}"; shift 2 ;;
    --clamav-mode) clamav_mode="${2:-}"; shift 2 ;;
    --artifact-antivirus-mode) artifact_antivirus_mode="${2:-}"; shift 2 ;;
    --repair-kubernetes-api-endpoints) repair_api_endpoints=true; shift ;;
    --repair-egress-secret-access) repair_egress_secret_access=true; shift ;;
    --bootstrap-completion-receipt) completion_receipt="${2:-}"; shift 2 ;;
    --bootstrap-completion-sha256) completion_sha="${2:-}"; shift 2 ;;
    --allow-reconciled-bootstrap-completion) allow_reconciled_completion=true; shift ;;
    --component-image-profile) component_image_profile="${2:-}"; shift 2 ;;
    --component-image-profile-sha256) component_image_sha="${2:-}"; shift 2 ;;
    --base-release-lock) base_release_lock="${2:-}"; shift 2 ;;
    --previous-component-image-profile) previous_component_image_profile="${2:-}"; shift 2 ;;
    --previous-component-image-profile-sha256) previous_component_image_sha="${2:-}"; shift 2 ;;
    --provider-apparmor-profile) provider_profile_arguments=(--provider-apparmor-profile "${2-}"); shift 2 ;;
    --buildkit-runtime-profile) buildkit_profile="${2:-}"; shift 2 ;;
    --oidc-ca-file|--ingress-deployment|--ingress-controller|--ingress-namespace|--ingress-service) arguments+=("$1" "${2:-}"); shift 2 ;;
    --help)
      printf '%s\n' '  [--kubeconfig <absolute-file> --migration-adoption-dossier <absolute-private-json>; migrated-schema adoption]'
      printf '%s\n' '  [--assistant-readback-transport api-proxy|port-forward; default api-proxy]'
      printf '%s\n' '  [--require-model-readiness; readback after provider authorization in a deferred profile]'
      printf '%s\n' '  [--signed-tag <tag> --signed-bundle <private-directory> [--source-profile <private-json> [--source-profile-sha256 <64-hex>]]; verify publisher and render before applying]'
      printf '%s\n' '  [--expected-cluster-uid <kube-system UID>; checks the target before each phase]'
      printf '%s\n' '  [--expected-installation-namespace <kodex-system UID|absent>; absent only for apply]'
      printf '%s\n' '  [--parked-queue-receipt <private-json> --parked-queue-sha256 <64-hex>; guarded same-schema upgrade/readback]'
      printf '%s\n' '  Same-schema API or Control Center image upgrades can verify a timed-out patch by readback without repeating it.'
      printf '%s\n' '  Keep maintenance enabled until final readiness and any requested queue verification succeed.'
      printf '%s\n' '  [--readback-upgrade-from <existing-private-directory>; readback only, with original render SHA and explicit cluster scope]'
      printf '%s\n' '  [--expected-resume-inventory-sha256 <64-hex>; bind resume-workloads to a successful check]'
      printf '%s\n' '  [--resume-check-only; authority or workload resume with exact namespace and completion receipt]'
      printf '%s\n' 'Usage: portable-release.sh --mode plan|preflight|preflight-install|apply|upgrade|resume-authority-bootstrap|resume-authority-published|resume-workloads|readback --render <yaml> --render-sha256 <64-hex> [--context <exact-context>]' \
        '  [--oidc-ca-file <pem>] [--ingress-controller <name> --ingress-namespace <name>]' \
        '  [--preimage-directory <new-private-directory>; required for apply/upgrade]'
      printf '%s\n' '  [--previous-render <yaml> --previous-render-sha256 <64-hex> --buildkit-runtime-profile standard|nested-userns; resume-workloads only]'
      printf '%s\n' '  [--image-policy-inputs-mode direct|versioned; default direct; materialized in pinned render]'
      printf '%s\n' '  [--preserve-observability-profile; workload resume only]'
  printf '%s\n' '  [--clamav-storage-profile shared-rwx|node-local-rwo; default shared-rwx] [--clamav-mirrors URL[,URL...]]'
      printf '%s\n' '  [--clamav-mode enabled|disabled; default enabled]'
      printf '%s\n' '  [--artifact-antivirus-mode required|disabled; default required]'
      printf '%s\n' '  [--repair-kubernetes-api-endpoints; explicit workload resume repair from pinned endpoint anchors]'
      printf '%s\n' '  [--bootstrap-completion-receipt <json> --bootstrap-completion-sha256 <64-hex> [--allow-reconciled-bootstrap-completion]; continuation/readback]'
      printf '%s\n' '  [--repair-egress-secret-access; explicit workload resume repair]'
      printf '%s\n' '  [--component-image-profile <json> --component-image-profile-sha256 <64-hex> --base-release-lock <json>; workload resume only]'
      printf '%s\n' '  [--previous-component-image-profile <json> --previous-component-image-profile-sha256 <64-hex>; exact component predecessor]'
      printf '%s\n' '  [--provider-apparmor-profile <empty|kodex-provider-runtime>; explicit runtime-only projection]'
      exit 0 ;;
    *) fail 'unsupported argument' ;;
  esac
done
case "$mode" in plan|preflight|preflight-install|apply|upgrade|resume-authority-bootstrap|resume-authority-published|resume-workloads|readback) ;; *) fail 'mode is invalid' ;; esac
case "$assistant_readback_transport" in api-proxy|port-forward) ;; *) fail 'assistant readback transport is invalid' ;; esac
assistant_readback_arguments=(--assistant-readback-transport "$assistant_readback_transport")
if [[ "$require_model_readiness" == true ]]; then
  [[ "$mode" == readback ]] || fail 'explicit model readiness requires readback'
  assistant_readback_arguments+=(--require-model-readiness)
fi
if [[ "$mode" == upgrade ]]; then
  [[ -n "$completion_receipt" && "$completion_sha" =~ ^[a-f0-9]{64}$ && "$allow_reconciled_completion" == true ]] || fail 'upgrade requires an explicit forward migration completion receipt'
fi
case "$image_policy_inputs_mode" in direct|versioned) ;; *) fail 'image policy inputs mode is invalid' ;; esac
case "$clamav_storage_profile" in shared-rwx|node-local-rwo) ;; *) fail 'ClamAV storage profile is invalid' ;; esac
case "$clamav_mode" in enabled|disabled) ;; *) fail 'ClamAV mode is invalid' ;; esac
case "$artifact_antivirus_mode" in required|disabled) ;; *) fail 'Artifact antivirus mode is invalid' ;; esac
[[ "$expected_sha" =~ ^[a-f0-9]{64}$ ]] || fail 'exact render digest is required'
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
if [[ -n "$upgrade_readback" ]]; then
  [[ "$mode" == readback && -z "$render$preimage$completion_receipt$completion_sha$parked_queue_receipt$parked_queue_sha$migration_adoption_dossier" &&
     "$allow_reconciled_completion" == false ]] || fail 'guarded upgrade recovery requires readback with saved inputs'
  # Квитанции берутся из прежней попытки. Маркер связывает её с исходным SHA рендера.
  readback_pins=$(python3 -B - "$root/tools/install" "$upgrade_readback" "$expected_sha" <<'PYREADBACK'
import re
import sys

sys.path.insert(0, sys.argv[1])
from portable_wizard import Rejected, path_of, private_directory, read_file, require

def saved_digest(path):
    raw = read_file(path, 65, private=True)
    require(re.fullmatch(rb"[a-f0-9]{64}\n", raw), "SAVED_DIGEST_REJECTED")
    return raw[:-1].decode("ascii")

try:
    directory = path_of(sys.argv[2])
    private_directory(directory)
    require(saved_digest(directory / "upgrade-started.sha256") == sys.argv[3], "UPGRADE_INTENT_MISMATCH")
    print(saved_digest(directory / "bootstrap-completion-input.sha256") + ":" + saved_digest(directory / "parked-queue.sha256"))
except Rejected as error:
    raise SystemExit(f"Guarded upgrade recovery failed: {error}") from None
except OSError:
    raise SystemExit("Guarded upgrade recovery failed: SAVED_INPUT_UNAVAILABLE") from None
PYREADBACK
  )
  IFS=: read -r completion_sha parked_queue_sha <<<"$readback_pins"
  render="$upgrade_readback/candidate-render.yaml"
  completion_receipt="$upgrade_readback/bootstrap-completion-input.json"
  parked_queue_receipt="$upgrade_readback/parked-queue.json"
  allow_reconciled_completion=true
fi
[[ -f "$render" && ! -L "$render" ]] || fail 'regular render file is required'
[[ "$mode" == plan || -n "$context" ]] || fail 'exact context is required'
[[ -z "$expected_cluster_uid" || "$expected_cluster_uid" =~ ^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$ ]] || fail 'cluster UID is invalid'
if [[ -n "$expected_installation_namespace" ]]; then
  case "$mode" in apply|upgrade|resume-authority-bootstrap|resume-authority-published|resume-workloads|readback) ;; *) fail 'namespace guard is not supported for this mode' ;; esac
  [[ -n "$expected_cluster_uid" ]] || fail 'namespace guard requires a cluster UID'
  [[ ( "$mode" == apply && "$expected_installation_namespace" == absent ) || "$expected_installation_namespace" =~ ^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$ ]] || fail 'installation namespace UID is invalid'
fi
if [[ -n "$parked_queue_receipt$parked_queue_sha" ]]; then
  [[ ( "$mode" == upgrade || "$mode" == readback ) &&
     "$parked_queue_receipt" == /* && "$parked_queue_sha" =~ ^[a-f0-9]{64}$ &&
     -n "$kubeconfig" && -n "$expected_cluster_uid" && -n "$expected_installation_namespace" ]] ||
    fail 'parked queue requires explicit upgrade/readback scope and receipt digest'
fi
if [[ -n "$expected_resume_inventory_sha" ]]; then
  [[ "$mode" == resume-workloads && "$resume_check_only" == false && -n "$expected_installation_namespace" &&
     -n "$completion_receipt" && "$allow_reconciled_completion" == false ]] || fail 'resume inventory requires a pinned workload continuation'
fi
if [[ "$resume_check_only" == true ]]; then
  [[ ( "$mode" == resume-authority-published || "$mode" == resume-authority-bootstrap || "$mode" == resume-workloads ) && -n "$expected_installation_namespace" &&
     -n "$completion_receipt" && "$allow_reconciled_completion" == false &&
     -z "$preimage$migration_adoption_dossier" ]] || fail 'resume check requires a pinned resume without apply inputs'
fi
if [[ -n "$kubeconfig" ]]; then
  [[ "$kubeconfig" == /* && -f "$kubeconfig" && ! -L "$kubeconfig" ]] || fail 'explicit kubeconfig must be an absolute regular file'
  export KUBECONFIG="$kubeconfig"
  kubeconfig_arguments=(--kubeconfig "$kubeconfig")
fi
[[ -z "$migration_adoption_dossier" || "$migration_adoption_dossier" == /* ]] || fail 'migration adoption dossier must be absolute'
[[ -z "$migration_adoption_dossier" ]] || adoption_arguments=(--migration-adoption-dossier "$migration_adoption_dossier")
umask 077
temporary=$(mktemp -d)
trap 'rm -rf -- "$temporary"' EXIT
cp -- "$render" "$temporary/render.yaml"
[[ "$(sha256sum "$temporary/render.yaml" | awk '{print $1}')" == "$expected_sha" ]] || fail 'render digest mismatch'
if [[ -n "$source_profile_sha" ]]; then
  [[ ${#source_profile[@]} -gt 0 ]] || fail 'release source digest requires a source profile'
  source_profile+=(--source-profile-sha256 "$source_profile_sha")
fi
if [[ -n "$signed_tag$signed_bundle" || ${#source_profile[@]} -gt 0 ]]; then
  [[ -n "$signed_tag" && "$signed_bundle" == /* && -z "$component_image_profile" ]] || fail 'exact signed release bundle and tag are required'
  node "$root/tools/release/check-update.mjs" acquire --tag="$signed_tag" \
    --bundle "$signed_bundle" "${source_profile[@]}" --output-parent "$temporary" >"$temporary/signed-release.json"
  python3 -B - "$root/tools/install" "$temporary/render.yaml" "$temporary/signed-release.json" "$mode" <<'PYRELEASE'
import sys
from pathlib import Path
import yaml
sys.path.insert(0, sys.argv[1])
from verified_installed_release import verify_acquired_render
from deployment_profile import Rejected
try:
    verify_acquired_render(Path(sys.argv[2]), Path(sys.argv[3]),
                           fresh=sys.argv[4] in ("apply", "preflight-install"))
except Rejected as error:
    raise SystemExit(f'Portable release failed: {error}') from None
except (OSError, TypeError, ValueError, KeyError, yaml.YAMLError):
    raise SystemExit('Portable release failed: SIGNED_RELEASE_RENDER_REJECTED') from None
PYRELEASE
fi
if [[ "$mode" == apply ]]; then
  # Проверяем тот же private snapshot до inventory и любых установочных effects.
  # У прежнего forward был отдельный профиль, но ещё не было версионного имени Job.
  yq -N -o=json -I=0 'select(.metadata.namespace == "kodex-system" and
    ((.apiVersion == "batch/v1" and .kind == "Job" and
      (.metadata.name | test("^release-materializer-[a-f0-9]{40}$"))) or
     (.apiVersion == "v1" and .kind == "ConfigMap" and
      (.metadata.name | test("^kodex-bootstrap-upgrade-[a-f0-9]{24}$")))))' "$temporary/render.yaml" |
    jq -se 'length == 0' >/dev/null || fail 'prepared upgrade render requires verified completion receipt and upgrade mode'
fi
if [[ "$mode" == resume-workloads ]]; then
  [[ -f "$previous_render" && ! -L "$previous_render" && "$previous_sha" =~ ^[a-f0-9]{64}$ ]] || fail 'exact previous render is required'
  cp -- "$previous_render" "$temporary/previous.yaml"
  [[ "$(sha256sum "$temporary/previous.yaml" | awk '{print $1}')" == "$previous_sha" ]] || fail 'previous render digest mismatch'
  case "$buildkit_profile" in standard|nested-userns) ;; *) fail 'BuildKit runtime profile is invalid' ;; esac
  previous_arguments=("${provider_profile_arguments[@]}" --previous-render "$temporary/previous.yaml" --previous-render-sha256 "$previous_sha" --buildkit-runtime-profile "$buildkit_profile")
  [[ "$preserve_observability_profile" != true ]] || previous_arguments+=(--preserve-observability-profile)
  [[ "$repair_api_endpoints" != true ]] || previous_arguments+=(--repair-kubernetes-api-endpoints)
  [[ "$repair_egress_secret_access" != true ]] || previous_arguments+=(--repair-egress-secret-access)
else
  [[ "$preserve_observability_profile" == false ]] || fail 'observability preservation requires workload resume'
  [[ "$repair_egress_secret_access" == false ]] || fail 'egress secret repair only applies to workload resume'
  [[ "$repair_api_endpoints" == false ]] || fail 'API endpoint repair only applies to workload resume'
  [[ -z "$previous_render" && -z "$previous_sha" ]] || fail 'previous render only applies to workload resume'
  [[ "$buildkit_profile" == standard ]] || fail 'BuildKit profile must be materialized in the pinned render before fresh apply'
fi
if [[ -n "$previous_component_image_profile$previous_component_image_sha" ]]; then
  [[ "$mode" == resume-workloads && -n "$component_image_profile" && -f "$previous_component_image_profile" && ! -L "$previous_component_image_profile" && "$previous_component_image_sha" =~ ^[a-f0-9]{64}$ ]] || fail 'exact component predecessor requires workload target profile'
  cp -- "$previous_component_image_profile" "$temporary/previous-component-image.json"
  [[ "$(sha256sum "$temporary/previous-component-image.json" | awk '{print $1}')" == "$previous_component_image_sha" ]] || fail 'component predecessor digest mismatch'
  previous_arguments+=(--previous-component-image-profile "$temporary/previous-component-image.json" --previous-component-image-profile-sha256 "$previous_component_image_sha")
fi
if [[ -n "$component_image_profile$component_image_sha$base_release_lock" ]]; then
  [[ "$mode" == resume-workloads ]] || fail 'component image profile requires workload resume'
  [[ -f "$component_image_profile" && ! -L "$component_image_profile" && -f "$base_release_lock" && ! -L "$base_release_lock" && "$component_image_sha" =~ ^[a-f0-9]{64}$ ]] || fail 'exact component image profile and base lock are required'
  cp -- "$component_image_profile" "$temporary/component-image.json"
  cp -- "$base_release_lock" "$temporary/base-release-lock.json"
  [[ "$(sha256sum "$temporary/component-image.json" | awk '{print $1}')" == "$component_image_sha" ]] || fail 'component image profile digest mismatch'
  predecessor_arguments=()
  [[ -z "$previous_component_image_profile$previous_component_image_sha" ]] || predecessor_arguments=(--previous-component-image-profile "$temporary/previous-component-image.json" --previous-component-image-profile-sha256 "$previous_component_image_sha")
  python3 "$root/tools/install/component_image_profile.py" --check --render "$temporary/render.yaml" --configuration "$temporary/component-image.json" --configuration-sha256 "$component_image_sha" --base-release-lock "$temporary/base-release-lock.json" "${predecessor_arguments[@]}"
  previous_arguments+=(--component-image-profile "$temporary/component-image.json" --component-image-profile-sha256 "$component_image_sha" --base-release-lock "$temporary/base-release-lock.json")
fi
if [[ -n "$completion_receipt$completion_sha" || "$allow_reconciled_completion" == true ]]; then
  case "$mode" in upgrade|preflight|resume-authority-bootstrap|resume-authority-published|resume-workloads|readback) ;; *) fail 'completion receipt requires continuation or readback' ;; esac
  [[ -n "$completion_receipt" && "$completion_sha" =~ ^[a-f0-9]{64}$ ]] || fail 'exact completion receipt is required'
  # Проверка private mode/owner/hash до snapshot: cp не должен легализовать открытый input.
  completion_origin=$(python3 - "$root/tools/install" "$completion_receipt" "$completion_sha" "$allow_reconciled_completion" <<'PYLOAD'
import sys
sys.path.insert(0,sys.argv[1])
import bootstrap_completion
receipt = bootstrap_completion.load(sys.argv[2],sys.argv[3],sys.argv[4]=='true')
print(receipt['origin'])
PYLOAD
  )
  [[ "$completion_origin" != MIGRATED_SCHEMA_ADOPTION ]] || migration_adoption=true
  cp -- "$completion_receipt" "$temporary/bootstrap-completion.json"
  completion_arguments=(--bootstrap-completion-receipt "$temporary/bootstrap-completion.json" --bootstrap-completion-sha256 "$completion_sha")
  [[ "$allow_reconciled_completion" != true ]] || completion_arguments+=(--allow-reconciled-bootstrap-completion)
fi
if [[ -n "$parked_queue_receipt" ]]; then
  [[ "$completion_origin" == SAME_SCHEMA_IMAGE_UPGRADE ]] || fail 'parked queue requires a same-schema completion receipt'
  # Проверка передаёт в rollout точные приватные байты, даже если исходный файл изменится.
  python3 -B - "$root/tools/install" "$parked_queue_receipt" "$parked_queue_sha" "$temporary/parked-queue.json" <<'PYQUEUE'
from pathlib import Path
import sys
sys.path.insert(0, sys.argv[1])
from bootstrap_upgrade import write_new
from deployment_profile import Rejected
from installation_parked_queue import read_pinned_receipt
from portable_wizard import Rejected as WizardRejected

try:
    write_new(Path(sys.argv[4]), read_pinned_receipt(Path(sys.argv[2]), sys.argv[3]))
except (OSError, Rejected, WizardRejected):
    raise SystemExit('Parked queue receipt rejected') from None
PYQUEUE
fi
if [[ "$migration_adoption" == true ]]; then
  case "$mode" in upgrade|preflight|readback) ;; *) fail 'migration adoption requires upgrade or its preflight/readback' ;; esac
fi
verify_migration_adoption() {
  local phase=$1
  python3 "$root/tools/install/bootstrap_upgrade.py" verify-apply \
    --render "$temporary/render.yaml" --context "$context" "${completion_arguments[@]}" \
    "${kubeconfig_arguments[@]}" "${adoption_arguments[@]}" --migration-adoption-phase "$phase"
}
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
  python3 "$root/tools/install/bootstrap_upgrade.py" verify-apply --render "$temporary/render.yaml" --context "$context" "${completion_arguments[@]}" "${kubeconfig_arguments[@]}"
fi
if ((${#provider_profile_arguments[@]})); then
  python3 "$root/tools/install/provider_sandbox_profile.py" --check --render "$temporary/render.yaml" --profile "${provider_profile_arguments[1]}"
fi
python3 "$root/tools/install/image_policy_inputs.py" --check --mode "$image_policy_inputs_mode" --render "$temporary/render.yaml"
timeout 60s python3 "$root/tools/install/portable_preflight.py" --plan \
  --render "$temporary/render.yaml" --sha256 "$expected_sha"
python3 "$root/tools/install/clamav_profile.py" --check --mode "$clamav_mode" --artifact-antivirus-mode "$artifact_antivirus_mode" --storage-profile "$clamav_storage_profile" --mirrors "$clamav_mirrors" --render "$temporary/render.yaml"
python3 -B "$root/tools/install/ssh_identity_profile.py" --check --render "$temporary/render.yaml"
python3 -B "$root/tools/install/ssh_qualification_profile.py" --check --render "$temporary/render.yaml"
python3 "$root/tools/install/native_integration_egress.py" --check --render "$temporary/render.yaml"
python3 "$root/tools/install/observability_qualification.py" --check --render "$temporary/render.yaml"
[[ "$mode" != plan ]] || exit 0
[[ "$(kubectl config current-context)" == "$context" ]] || fail 'current Kubernetes context mismatch'
verify_target_cluster() {
  if [[ -n "$expected_cluster_uid" ]]; then
    local actual
    actual=$(kubectl --context "$context" --request-timeout=15s get namespace kube-system -o jsonpath='{.metadata.uid}') || fail 'cannot read cluster UID'
    [[ "$actual" == "$expected_cluster_uid" ]] || fail 'Kubernetes cluster UID mismatch'
  fi
}
verify_installation_namespace() {
  if [[ -n "$expected_installation_namespace" ]]; then
    local actual
    actual=$(kubectl --context "$context" --request-timeout=15s get namespace kodex-system --ignore-not-found -o jsonpath='{.metadata.uid}') || fail 'cannot read installation namespace UID'
    [[ "${actual:-absent}" == "$expected_installation_namespace" ]] || fail 'installation namespace UID mismatch'
  fi
}
write_inventory() {
  timeout 180s python3 "$root/tools/install/portable_state.py" inventory \
    --context "$context" --render "$temporary/render.yaml" --inventory "$1"
}
verify_parked_queue() {
  [[ -n "$parked_queue_receipt" ]] || return 0
  python3 -B "$root/tools/install/installation_parked_queue.py" verify \
    --context "$context" --kubeconfig "$kubeconfig" --cluster-uid "$expected_cluster_uid" \
    --namespace-uid "$expected_installation_namespace" --render-sha256 "$expected_sha" \
    --receipt "$temporary/parked-queue.json" --receipt-sha256 "$parked_queue_sha"
}
verify_target_cluster
verify_installation_namespace
verify_parked_queue >/dev/null
timeout 60s python3 "$root/tools/install/portable_preflight.py" \
  --render "$temporary/render.yaml" --sha256 "$expected_sha" --context "$context" "${arguments[@]}"
[[ "$mode" != preflight ]] || exit 0
tls_mode=$(yq -r 'select(.kind == "ConfigMap" and .metadata.name == "kodex-installation-profile") | .data."profile.json"' "$temporary/render.yaml" | jq -r '.public_tls.mode')
[[ "$tls_mode" != managed ]] || tls_mode=enabled
if [[ "$mode" == preflight-install || ( "$mode" == apply && -n "$expected_installation_namespace" ) ]]; then
  # Проверка TLS, inventory и admission до создания каталога preimage и любых записей.
  write_inventory "$temporary/preflight-inventory.json"
  "$root/tools/install/deploy-platform.sh" --context "$context" --mode preflight \
    --render "$temporary/render.yaml" --public-tls-mode "$tls_mode" \
    --clamav-mode "$clamav_mode" --artifact-antivirus-mode "$artifact_antivirus_mode" \
    --clamav-storage-profile "$clamav_storage_profile" --clamav-mirrors "$clamav_mirrors" "${arguments[@]}" "${kubeconfig_arguments[@]}"
  [[ "$mode" != preflight-install ]] || exit 0
fi
if [[ "$mode" == resume-authority-published || "$mode" == resume-authority-bootstrap || "$mode" == resume-workloads ]]; then
  resume_preflight=preflight-published
  resume_arguments=()
  [[ "$mode" != resume-authority-bootstrap ]] || resume_preflight=preflight-resume
  if [[ "$mode" == resume-workloads ]]; then
    resume_preflight=preflight-workloads
    resume_arguments=("${previous_arguments[@]}" --clamav-mode "$clamav_mode" --artifact-antivirus-mode "$artifact_antivirus_mode"
      --clamav-storage-profile "$clamav_storage_profile" --clamav-mirrors "$clamav_mirrors")
  fi
  resume_proof=$(timeout 180s python3 "$root/tools/install/authority_registry.py" "$resume_preflight" \
    --render "$temporary/render.yaml" --context "$context" "${resume_arguments[@]}" "${completion_arguments[@]}")
  if [[ "$mode" == resume-workloads && "$resume_check_only" == true ]]; then
    write_inventory "$temporary/resume-inventory.json"
    inventory_sha=$(sha256sum "$temporary/resume-inventory.json" | awk '{print $1}')
    resume_proof=$(jq -ce --arg digest "$inventory_sha" '. + {inventorySHA256: $digest}' <<<"$resume_proof")
  fi
  verify_target_cluster
  verify_installation_namespace
  [[ -n "$expected_resume_inventory_sha" ]] || printf '%s\n' "$resume_proof"
  [[ "$resume_check_only" != true ]] || exit 0
fi
if [[ "$mode" == apply || "$mode" == upgrade || "$mode" == resume-authority-bootstrap || "$mode" == resume-authority-published || "$mode" == resume-workloads ]]; then
  verify_target_cluster
  [[ -n "$preimage" && "$preimage" == /* && ! -e "$preimage" ]] || fail 'new absolute preimage directory is required'
  mkdir -m 0700 -- "$preimage"
  cp -- "$temporary/render.yaml" "$preimage/candidate-render.yaml"
  if [[ -n "$component_image_profile" ]]; then
    cp -- "$temporary/component-image.json" "$preimage/component-image.json"
    cp -- "$temporary/base-release-lock.json" "$preimage/base-release-lock.json"
    [[ -z "$previous_component_image_profile" ]] || cp -- "$temporary/previous-component-image.json" "$preimage/previous-component-image.json"
  fi
  # Только metadata и image pins: никаких Secret, env values или DB dumps.
  kubectl --context "$context" --request-timeout=15s get namespace kodex-system kodex-runtime --ignore-not-found -o json |
    jq '{items:[.items[] | select(.metadata.name == "kodex-system" or .metadata.name == "kodex-runtime") | {metadata:{name:.metadata.name,uid:.metadata.uid,resourceVersion:.metadata.resourceVersion}}]}' >"$preimage/namespaces.json"
  for namespace in kodex-system kodex-runtime; do
    if jq -e --arg namespace "$namespace" 'any(.items[]; .metadata.name == $namespace)' "$preimage/namespaces.json" >/dev/null; then
      kubectl --context "$context" -n "$namespace" --request-timeout=15s get deployments,statefulsets,pvc -o json |
        jq '{items:[.items[] | {kind,metadata:{name:.metadata.name,uid:.metadata.uid,resourceVersion:.metadata.resourceVersion},images:[.spec.template.spec.containers[]?.image]}]}' >"$preimage/$namespace-metadata.json"
    fi
  done
  write_inventory "$preimage/resource-inventory.json"
  if [[ -n "$expected_resume_inventory_sha" ]]; then
    [[ "$(sha256sum "$preimage/resource-inventory.json" | awk '{print $1}')" == "$expected_resume_inventory_sha" ]] ||
      fail 'workload resume inventory mismatch'
    # При применении portable_state меняет рабочий inventory. Сохраняем согласованный снимок отдельно.
    cp -- "$preimage/resource-inventory.json" "$preimage/reviewed-resource-inventory.json"
    sync -f -- "$preimage"
    printf '%s\n' "$resume_proof"
  fi
  verify_installation_namespace
  if [[ "$mode" != apply ]] && ((${#completion_arguments[@]} == 0)); then
    python3 "$root/tools/install/bootstrap_completion.py" capture --render "$temporary/render.yaml" --context "$context" --output "$preimage/bootstrap-completion.json"
    completion_sha=$(sha256sum "$preimage/bootstrap-completion.json" | awk '{print $1}')
    completion_arguments=(--bootstrap-completion-receipt "$preimage/bootstrap-completion.json" --bootstrap-completion-sha256 "$completion_sha")
  elif ((${#completion_arguments[@]})); then
    cp -- "$temporary/bootstrap-completion.json" "$preimage/bootstrap-completion-input.json"
  fi
  if [[ -n "$parked_queue_receipt" ]]; then
    cp -- "$temporary/parked-queue.json" "$preimage/parked-queue.json"
    printf '%s\n' "$parked_queue_sha" > "$preimage/parked-queue.sha256"
    printf '%s\n' "$completion_sha" > "$preimage/bootstrap-completion-input.sha256"
    sync -f -- "$preimage"
  fi
  # Preimage metadata не заменяет backup данных или разрешение на schema downgrade.
  phases=(prepare-preflight preflight apply)
  [[ "$mode" != upgrade ]] || phases=(prepare-preflight preflight upgrade)
  [[ "$mode" != resume-authority-bootstrap ]] || phases=(prepare-preflight preflight resume-authority-bootstrap)
  [[ "$mode" != resume-authority-published ]] || phases=(prepare-preflight preflight resume-authority-published)
  [[ "$mode" != resume-workloads ]] || phases=(prepare-preflight preflight resume-workloads)
  for phase in "${phases[@]}"; do
    verify_target_cluster
    if [[ "$phase" == prepare-preflight || "$mode" == upgrade || "$mode" == resume-authority-published || "$mode" == resume-authority-bootstrap || "$mode" == resume-workloads ]]; then verify_installation_namespace; fi
    verify_parked_queue >/dev/null
    if [[ "$phase" == prepare-preflight && -n "$parked_queue_receipt" ]]; then
      printf '%s\n' "$expected_sha" > "$preimage/upgrade-started.sha256"
      sync -f -- "$preimage"
      printf '%s\n' 'Guarded upgrade readback inputs saved in the preimage directory. Keep maintenance enabled until readback succeeds.' >&2
    fi
    if [[ "$phase" == apply && -n "$expected_installation_namespace" ]]; then
      verify_installation_namespace
      printf '%s\n' "$expected_sha" > "$preimage/apply-started.sha256"
      sync -f -- "$preimage"
    fi
    phase_arguments=()
    [[ "$mode" != upgrade ]] || phase_arguments+=(--existing-email-projection-only)
    if [[ "$phase" == apply ]]; then phase_arguments=(--bootstrap-completion-output "$preimage/bootstrap-completion.json"); fi
    "$root/tools/install/deploy-platform.sh" --context "$context" --mode "$phase" \
      --render "$temporary/render.yaml" --public-tls-mode "$tls_mode" \
      --portable-inventory "$preimage/resource-inventory.json" --clamav-mode "$clamav_mode" --artifact-antivirus-mode "$artifact_antivirus_mode" --clamav-storage-profile "$clamav_storage_profile" --clamav-mirrors "$clamav_mirrors" "${arguments[@]}" "${previous_arguments[@]}" "${completion_arguments[@]}" "${phase_arguments[@]}" "${assistant_readback_arguments[@]}" "${kubeconfig_arguments[@]}" "${adoption_arguments[@]}"
  done
fi
if [[ "$mode" == apply && -f "$preimage/bootstrap-completion.json" ]]; then
  completion_sha=$(sha256sum "$preimage/bootstrap-completion.json" | awk '{print $1}')
  completion_arguments=(--bootstrap-completion-receipt "$preimage/bootstrap-completion.json" --bootstrap-completion-sha256 "$completion_sha")
fi
if [[ "$migration_adoption" == true ]]; then
  verify_migration_adoption readback
fi
verify_target_cluster
if [[ "$mode" != apply ]]; then verify_installation_namespace; fi
timeout 180s python3 "$root/tools/install/portable_state.py" readback \
  --context "$context" --render "$temporary/render.yaml" "${completion_arguments[@]}"
"$root/tools/install/deploy-platform.sh" --context "$context" --mode readback \
  --render "$temporary/render.yaml" --public-tls-mode "$tls_mode" --clamav-mode "$clamav_mode" --artifact-antivirus-mode "$artifact_antivirus_mode" --clamav-storage-profile "$clamav_storage_profile" --clamav-mirrors "$clamav_mirrors" "${arguments[@]}" "${completion_arguments[@]}" "${assistant_readback_arguments[@]}" "${kubeconfig_arguments[@]}" "${adoption_arguments[@]}"
if [[ -n "$expected_installation_namespace" && "$mode" != apply ]]; then
  verify_target_cluster
  verify_installation_namespace
fi
verify_parked_queue
