#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf 'Release render failed: %s\n' "$*" >&2
  exit 1
}

usage() {
  printf '%s\n' \
    "Usage: $0 --lock <release-lock.json> --lock-sha256 <64-hex> --output <render.yaml>" \
    '  --public-host <dns> --public-origin <https://dns>' \
    '  [--control-tls-recovery-host <different-dns>]' \
    '  --oidc-issuer <https-url> --oidc-jwks-url <https-url>' \
    '  --oidc-connect-address <host:port> --oidc-tls-server-name <dns>' \
    '  --promoted-pull-host <dns>' \
    '  --kubernetes-api-service-cidr <ipv4/32|ipv6/128>' \
    '  --kubernetes-api-endpoint-cidrs <host-cidr[,host-cidr...]>' \
    '  --kubernetes-api-endpoint-ports <port[,port...]>' \
    '  --ingress-class <name> --cluster-issuer <name>' \
    '  --ingress-namespace <name> --ingress-pod-name <label-value>' \
    '  --oidc-namespace <name> --oidc-pod-name <label-value>' \
    '  --oidc-pod-component <label-value> --oidc-target-port <port>' \
    '  [--deployment-profile <deployment-profile.json>]' \
    '  [--oidc-authority-profile <oidc-authority-profile.json>; optional Git-owned authority mode]' \
    '  [--model-provider-configuration <json> --model-provider-default-model <model>]'  \
    '  [--authority-registry-configuration <json>]' \
    '  [--native-integration-configuration <json> --native-integration-configuration-sha256 <64-hex>; optional operator routes]' \
    '  [--observability-qualification <json> --observability-qualification-sha256 <64-hex>; optional operator evidence]' \
    '  [--ssh-identity-upload-configuration <json> --ssh-identity-upload-configuration-sha256 <64-hex>; optional direct TLS upload]' \
    '  [--ssh-qualification <json> --ssh-qualification-sha256 <64-hex>; optional pinned operator target qualification]' \
    '  [--disable-observability; exporters only]' \
    '  [--clamav-storage-profile shared-rwx|node-local-rwo; default shared-rwx] [--clamav-mirrors URL[,URL...]]' \
    '  [--session-workspace-profile disabled|SESSION_WORKSPACE_V2; default disabled]' \
    '  [--image-admission-memory-profile default|bounded-2g; default default]' \
    '  [--clamav-mode enabled|disabled; default enabled]' \
    '  [--artifact-antivirus-mode required|disabled; default required, disabled marks ordinary files NOT_SCANNED]' \
    '  [--disable-monitoring-resources; no Prometheus Operator resources]' \
    '  [--profile <web-only>]' \
    '  [--ssh-compose-local-target <json> --ssh-compose-local-target-sha256 <64-hex>]' \
    '  [--ssh-compose-connection <public-connection.json>; repeatable]' \
    '  [--image-policy-inputs-mode direct|versioned; default direct]' \
    '  [--provider-apparmor-profile <empty|kodex-provider-runtime>; optional runtime-only projection]' >&2
}

provider_apparmor_profile=""
provider_apparmor_profile_selected=false
authority_registry_configuration=""
native_integration_configuration=""
native_integration_configuration_sha256=""
observability_qualification=""
observability_qualification_sha256=""
ssh_identity_upload_configuration=""
ssh_identity_upload_configuration_sha256=""
ssh_qualification=""
ssh_qualification_sha256=""
deployment_profile=""
oidc_authority_profile=""
oidc_authority_profile_selected=false
model_provider_configuration=""
model_provider_default_model=""
agent_runner_component=agent-runner
lock_file=""
lock_sha256=""
output=""
public_host=""
public_origin=""
control_tls_recovery_host=""
oidc_issuer=""
oidc_jwks_url=""
oidc_connect_address=""
oidc_tls_server_name=""
promoted_pull_host=""
kubernetes_api_service_cidr=""
kubernetes_api_endpoint_cidrs=""
kubernetes_api_endpoint_ports=""
ingress_class=""
cluster_issuer=""
ingress_namespace=""
ingress_pod_name=""
oidc_namespace=""
oidc_pod_name=""
oidc_pod_component=""
oidc_target_port=""
disable_observability=false
clamav_mode=enabled
clamav_mirrors=""
clamav_storage_profile=shared-rwx
image_admission_memory_profile=default
session_workspace_profile=disabled
artifact_antivirus_mode=required
image_policy_inputs_mode=direct
disable_monitoring_resources=false
profile="web-only"
ssh_compose_connections=()
ssh_compose_local_target=""
ssh_compose_local_digest=""

while (($# > 0)); do
  case "$1" in
    --image-policy-inputs-mode) image_policy_inputs_mode="${2:-}"; shift 2 ;;
    --provider-apparmor-profile) provider_apparmor_profile="${2-}"; provider_apparmor_profile_selected=true; shift 2 ;;
    --authority-registry-configuration) authority_registry_configuration="${2:-}"; shift 2 ;;
    --native-integration-configuration) native_integration_configuration="${2:-}"; shift 2 ;;
    --observability-qualification) observability_qualification="${2:-}"; shift 2 ;;
    --observability-qualification-sha256) observability_qualification_sha256="${2:-}"; shift 2 ;;
    --ssh-identity-upload-configuration) ssh_identity_upload_configuration="${2:-}"; shift 2 ;;
    --ssh-identity-upload-configuration-sha256) ssh_identity_upload_configuration_sha256="${2:-}"; shift 2 ;;
    --ssh-qualification) ssh_qualification="${2:-}"; shift 2 ;;
    --ssh-qualification-sha256) ssh_qualification_sha256="${2:-}"; shift 2 ;;
    --native-integration-configuration-sha256) native_integration_configuration_sha256="${2:-}"; shift 2 ;;
    --model-provider-configuration) model_provider_configuration="${2:-}"; shift 2 ;;
    --model-provider-default-model) model_provider_default_model="${2:-}"; shift 2 ;;
    --deployment-profile) deployment_profile="${2:-}"; shift 2 ;;
    --oidc-authority-profile) oidc_authority_profile="${2:-}"; oidc_authority_profile_selected=true; shift 2 ;;
    --lock) lock_file="${2:-}"; shift 2 ;;
    --lock-sha256) lock_sha256="${2:-}"; shift 2 ;;
    --output) output="${2:-}"; shift 2 ;;
    --public-host) public_host="${2:-}"; shift 2 ;;
    --public-origin) public_origin="${2:-}"; shift 2 ;;
    --control-tls-recovery-host) control_tls_recovery_host="${2:-}"; shift 2 ;;
    --oidc-issuer) oidc_issuer="${2:-}"; shift 2 ;;
    --oidc-jwks-url) oidc_jwks_url="${2:-}"; shift 2 ;;
    --oidc-connect-address) oidc_connect_address="${2:-}"; shift 2 ;;
    --oidc-tls-server-name) oidc_tls_server_name="${2:-}"; shift 2 ;;
    --promoted-pull-host) promoted_pull_host="${2:-}"; shift 2 ;;
    --kubernetes-api-service-cidr) kubernetes_api_service_cidr="${2:-}"; shift 2 ;;
    --kubernetes-api-endpoint-cidrs) kubernetes_api_endpoint_cidrs="${2:-}"; shift 2 ;;
    --kubernetes-api-endpoint-ports) kubernetes_api_endpoint_ports="${2:-}"; shift 2 ;;
    --ingress-class) ingress_class="${2:-}"; shift 2 ;;
    --cluster-issuer) cluster_issuer="${2:-}"; shift 2 ;;
    --ingress-namespace) ingress_namespace="${2:-}"; shift 2 ;;
    --ingress-pod-name) ingress_pod_name="${2:-}"; shift 2 ;;
    --oidc-namespace) oidc_namespace="${2:-}"; shift 2 ;;
    --oidc-pod-name) oidc_pod_name="${2:-}"; shift 2 ;;
    --oidc-pod-component) oidc_pod_component="${2:-}"; shift 2 ;;
    --oidc-target-port) oidc_target_port="${2:-}"; shift 2 ;;
    --disable-observability) disable_observability=true; shift ;;
    --clamav-storage-profile) clamav_storage_profile="${2:-}"; shift 2 ;;
    --session-workspace-profile) session_workspace_profile="${2:-}"; shift 2 ;;
    --image-admission-memory-profile) image_admission_memory_profile="${2:-}"; shift 2 ;;
    --clamav-mirrors) clamav_mirrors="${2:-}"; shift 2 ;;
    --clamav-mode) clamav_mode="${2:-}"; shift 2 ;;
    --artifact-antivirus-mode) artifact_antivirus_mode="${2:-}"; shift 2 ;;
    --disable-monitoring-resources) disable_monitoring_resources=true; shift ;;
    --profile) profile="${2:-}"; shift 2 ;;
    --ssh-compose-local-target)
      [[ -z "$ssh_compose_local_target" && -n "${2:-}" ]] || fail 'one local SSH Compose target is required'
      ssh_compose_local_target="$2"; shift 2 ;;
    --ssh-compose-local-target-sha256)
      [[ -z "$ssh_compose_local_digest" && "${2:-}" =~ ^[a-f0-9]{64}$ ]] || fail 'one local SSH Compose digest is required'
      ssh_compose_local_digest="$2"; shift 2 ;;
    --ssh-compose-connection) ssh_compose_connections+=("${2:-}"); shift 2 ;;
    --help) usage; exit 0 ;;
    *) usage; fail "unsupported argument: $1" ;;
  esac
done

case "$image_admission_memory_profile" in
  default|bounded-2g) ;;
  *) fail 'image admission memory profile is invalid' ;;
esac

if [[ -n "$ssh_compose_local_target$ssh_compose_local_digest" ]]; then
  [[ -n "$ssh_compose_local_target" && -n "$ssh_compose_local_digest" ]] || fail 'local SSH Compose target and digest must be paired'
fi

script_directory=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
repository_root=$(cd -- "$script_directory/../.." && pwd -P)
if [[ "$oidc_authority_profile_selected" == true && -z "$oidc_authority_profile" ]]; then
  fail 'OIDC authority profile path is required'
fi
if [[ -n "$oidc_authority_profile" ]]; then
  python3 "$repository_root/tools/install/oidc_authority_profile.py" validate --profile "$oidc_authority_profile" ||
    fail 'OIDC authority profile is invalid'
fi
case "$image_policy_inputs_mode" in direct|versioned) ;; *) fail 'image policy inputs mode is invalid' ;; esac
if [[ -n "$model_provider_configuration" ]]; then
  python3 "$repository_root/tools/install/model-provider.py" validate --configuration "$model_provider_configuration" >/dev/null || fail 'model provider configuration is invalid'
  agent_runner_component=agent-runner
elif [[ -n "$model_provider_default_model" ]]; then
  fail 'model provider default requires configuration'
fi
if [[ -n "$deployment_profile" ]]; then
  python3 "$repository_root/tools/install/deployment_profile.py" validate --profile "$deployment_profile" ||
    fail 'deployment profile is invalid'
  if [[ "$(jq -r '.identity.mode' "$deployment_profile")" == external ]]; then
    # Профиль владеет exact OIDC inputs; противоречащие CLI значения отклоняются.
    profile_issuer=$(jq -r '.identity.issuer' "$deployment_profile")
    profile_jwks=$(jq -r '.identity.jwks_url' "$deployment_profile")
    profile_connect="$(jq -r '.identity.connect_host' "$deployment_profile"):443"
    profile_sni=$(python3 -c 'import sys,urllib.parse;print(urllib.parse.urlsplit(sys.argv[1]).hostname)' "$profile_issuer")
    [[ -z "$oidc_issuer" || "$oidc_issuer" == "$profile_issuer" ]] || fail 'OIDC issuer input conflict'
    [[ -z "$oidc_jwks_url" || "$oidc_jwks_url" == "$profile_jwks" ]] || fail 'OIDC JWKS input conflict'
    [[ -z "$oidc_connect_address" || "$oidc_connect_address" == "$profile_connect" ]] || fail 'OIDC connect input conflict'
    [[ -z "$oidc_tls_server_name" || "$oidc_tls_server_name" == "$profile_sni" ]] || fail 'OIDC SNI input conflict'
    [[ -z "$oidc_namespace$oidc_pod_name$oidc_pod_component$oidc_target_port" ]] ||
      fail 'external OIDC forbids bundled workload selectors'
    oidc_issuer=$profile_issuer
    oidc_jwks_url=$profile_jwks
    oidc_connect_address=$profile_connect
    oidc_tls_server_name=$profile_sni
    # Только промежуточная форма; оба edges заменяются exact ipBlocks до output.
    oidc_namespace=external-oidc-not-installed
    oidc_pod_name=external-oidc-not-installed
    oidc_pod_component=identity-provider
    oidc_target_port=443
  fi
fi

[[ -r "$lock_file" ]] || fail 'release lock is not readable'
if [[ -n "$model_provider_configuration" ]]; then
  [[ "$(jq -r '.role_base_runtime_engine // "opencode"' "$lock_file")" == opencode ]] || fail 'OpenCode requires a matching role-base runtime profile'
fi
[[ "$profile" == "web-only" ]] || fail 'release profile is invalid'
[[ "$lock_sha256" =~ ^[a-f0-9]{64}$ && "$lock_sha256" != 0000000000000000000000000000000000000000000000000000000000000000 ]] ||
  fail 'release lock SHA-256 is invalid'
[[ -n "$output" ]] || fail 'output path is required'
[[ "$public_host" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ && "$public_host" == *.* ]] || fail 'public host is invalid'
[[ "$public_origin" == "https://$public_host" ]] || fail 'public origin must be the exact HTTPS public host'
if [[ -n "$control_tls_recovery_host" ]]; then
  [[ "$control_tls_recovery_host" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ &&
    "$control_tls_recovery_host" == *.* ]] ||
    fail 'Control Center TLS recovery host is invalid'
  [[ "$control_tls_recovery_host" != "$public_host" ]] ||
    fail 'Control Center TLS recovery host must differ from the public host'
fi
[[ "$oidc_issuer" =~ ^https://[a-zA-Z0-9._:-]+(/[^[:space:]]*)?$ ]] || fail 'OIDC issuer is invalid'
[[ "$oidc_jwks_url" =~ ^https://[a-zA-Z0-9._:-]+(/[^[:space:]]*)?$ ]] || fail 'OIDC JWKS URL is invalid'
[[ "$oidc_connect_address" =~ ^[a-zA-Z0-9._-]+:[1-9][0-9]{0,4}$ ]] || fail 'OIDC connect address is invalid'
[[ "$oidc_tls_server_name" =~ ^[a-zA-Z0-9]([a-zA-Z0-9.-]*[a-zA-Z0-9])?$ ]] ||
  fail 'OIDC TLS server name is invalid'
[[ "$promoted_pull_host" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ && "$promoted_pull_host" == *.* ]] ||
  fail 'promoted pull host is invalid'
for dns_label in "$ingress_class" "$cluster_issuer" "$ingress_namespace" "$ingress_pod_name" \
  "$oidc_namespace" "$oidc_pod_name" "$oidc_pod_component"; do
  [[ "$dns_label" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ ]] || fail 'deployment selector is invalid'
done
[[ "$oidc_target_port" =~ ^[1-9][0-9]{0,4}$ && "$oidc_target_port" -le 65535 ]] ||
  fail 'OIDC target port is invalid'

for command_name in go kubectl yq jq sha256sum; do
  command -v "$command_name" >/dev/null 2>&1 || fail "$command_name is required"
done

script_directory=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
repository_root=$(cd -- "$script_directory/../.." && pwd -P)
go run "$repository_root/tools/release/validate-host-cidr.go" "$kubernetes_api_service_cidr" >/dev/null ||
  fail 'Kubernetes API Service CIDR is invalid'

[[ -n "$kubernetes_api_endpoint_cidrs" &&
  ! "$kubernetes_api_endpoint_cidrs" =~ [[:space:]] &&
  "$kubernetes_api_endpoint_cidrs" != ,* &&
  "$kubernetes_api_endpoint_cidrs" != *, &&
  "$kubernetes_api_endpoint_cidrs" != *,,* ]] ||
  fail 'Kubernetes API endpoint CIDRs must be a nonempty comma-separated list without whitespace'
IFS=',' read -r -a api_endpoint_cidrs <<<"$kubernetes_api_endpoint_cidrs"
((${#api_endpoint_cidrs[@]} >= 1 && ${#api_endpoint_cidrs[@]} <= 16)) ||
  fail 'Kubernetes API endpoint CIDRs must contain between one and 16 values'
declare -A seen_api_endpoint_cidrs=()
for cidr in "${api_endpoint_cidrs[@]}"; do
  go run "$repository_root/tools/release/validate-host-cidr.go" "$cidr" >/dev/null ||
    fail "Kubernetes API endpoint CIDR is invalid: $cidr"
  [[ "$cidr" != "$kubernetes_api_service_cidr" ]] ||
    fail 'Kubernetes API endpoint CIDRs must not repeat the Service CIDR'
  [[ -z "${seen_api_endpoint_cidrs[$cidr]:-}" ]] ||
    fail "Kubernetes API endpoint CIDR is duplicated: $cidr"
  seen_api_endpoint_cidrs[$cidr]=true
done

[[ -n "$kubernetes_api_endpoint_ports" &&
  ! "$kubernetes_api_endpoint_ports" =~ [[:space:]] &&
  "$kubernetes_api_endpoint_ports" != ,* &&
  "$kubernetes_api_endpoint_ports" != *, &&
  "$kubernetes_api_endpoint_ports" != *,,* ]] ||
  fail 'Kubernetes API endpoint ports must be a nonempty comma-separated list without whitespace'
IFS=',' read -r -a api_endpoint_ports <<<"$kubernetes_api_endpoint_ports"
((${#api_endpoint_ports[@]} >= 1 && ${#api_endpoint_ports[@]} <= 8)) ||
  fail 'Kubernetes API endpoint ports must contain between one and eight values'
declare -A seen_api_endpoint_ports=()
for port in "${api_endpoint_ports[@]}"; do
  [[ "$port" =~ ^[1-9][0-9]{0,4}$ ]] ||
    fail "Kubernetes API endpoint port is invalid: $port"
  ((10#$port <= 65535)) ||
    fail "Kubernetes API endpoint port is invalid: $port"
  [[ -z "${seen_api_endpoint_ports[$port]:-}" ]] ||
    fail "Kubernetes API endpoint port is duplicated: $port"
  seen_api_endpoint_ports[$port]=true
done

source_sha=$(jq -er '.source_sha' "$lock_file")
"$script_directory/validate-release-lock.sh" \
  --lock "$lock_file" --source-sha "$source_sha" --sha256 "$lock_sha256" --profile "$profile" >/dev/null

temporary_directory=$(mktemp -d)
trap 'rm -rf -- "$temporary_directory"' EXIT
rendered="$temporary_directory/$profile.yaml"
if [[ "$image_admission_memory_profile" == bounded-2g ]]; then
  # Доверенный component добавляет только Go budget; requests/limits и admission
  # guards остаются прежними. Пути задаются репозиторием, не входным manifest.
  python3 - "$temporary_directory" "$repository_root" "$profile" <<'PY'
import json, os, pathlib, sys
target, root, profile = map(pathlib.Path, sys.argv[1:])
(target / 'kustomization.yaml').write_text(json.dumps({
    'apiVersion': 'kustomize.config.k8s.io/v1beta1', 'kind': 'Kustomization',
    'resources': [os.path.relpath(root / 'deploy/k8s/profiles' / profile, target)],
    'components': [os.path.relpath(root / 'deploy/k8s/components/image-admission-memory-budget', target)],
}))
PY
  kubectl kustomize "$temporary_directory" --load-restrictor=LoadRestrictionsNone >"$rendered"
else
  kubectl kustomize "$repository_root/deploy/k8s/profiles/$profile" >"$rendered"
fi

# SSH targets поступают только из явно выбранных public connection snapshots.
# Каждый документ добавляет exact /32(/128):22; wildcard и тестовый IP отсутствуют.
for ssh_compose_connection in "${ssh_compose_connections[@]}"; do
  python3 "$repository_root/tools/ssh-compose/target.py" network-policy \
    --connection "$ssh_compose_connection" --yaml-document >>"$rendered" ||
    fail 'SSH Compose connection render rejected'
done
if ((${#ssh_compose_connections[@]} > 0)) || [[ -n "$ssh_compose_local_target" ]]; then
  yq -i '
    with(select(.kind == "Deployment" and .metadata.name == "control-plane");
      .spec.template.spec.volumes += [{"name":"ssh-compose-signing","secret":{"secretName":"kodex-ssh-compose-signing","defaultMode":288}}] |
      (.spec.template.spec.containers[] | select(.name == "control-plane")) |= (
        .env += [{"name":"CONTROL_PLANE_SSH_COMPOSE_SIGNING_KEY_FILE","value":"/var/run/secrets/kodex/ssh-compose-signing/private-key"}] |
        .volumeMounts += [{"name":"ssh-compose-signing","mountPath":"/var/run/secrets/kodex/ssh-compose-signing","readOnly":true}]
      )
    )
  ' "$rendered"
fi

while IFS=$'\t' read -r component pull_ref; do
  COMPONENT="$component" PULL_REF="$pull_ref" yq -i '
    (.. | select(tag == "!!str")) |= sub(
      "[A-Za-z0-9._:/-]+/" + strenv(COMPONENT) + "@sha256:[a-f0-9]{64}";
      strenv(PULL_REF)
    )
  ' "$rendered"
done < <(jq -r '.images[] | [.component,.pull_ref] | @tsv' "$lock_file")

"$script_directory/pin-backup-controller-release.sh" "$lock_file" "$rendered"

registry_push=$(jq -er '.registry.push' "$lock_file")
node_pull=$(jq -er '.registry.node_pull' "$lock_file")
repository_prefix=$(jq -er '.registry.repository_prefix' "$lock_file")
release_source_registry=${registry_push%%/*}
release_source_hostname=${release_source_registry%:443}
agent_runner_ref=$(jq -er --arg component "$agent_runner_component" '.images[] | select(.component == $component) | .pull_ref' "$lock_file")
agent_runner_digest=$(jq -er --arg component "$agent_runner_component" '.images[] | select(.component == $component) | .digest' "$lock_file")
control_plane_digest=$(jq -er '.images[] | select(.component == "control-plane") | .digest' "$lock_file")
role_base_documents_digest=$(jq -er '.images[] | select(.component == "role-base-documents") | .digest' "$lock_file")
frontend_digest=$(jq -er '.images[] | select(.component == "dockerfile") | .digest' "$lock_file")
role_input_manifest_digest=$(jq -er '.role_image_input.manifest_digest' "$lock_file")
role_input_payload_sha256=$(jq -er '.role_image_input.payload_sha256' "$lock_file")
role_input_source_sha256=$(jq -er '.role_image_input.source_sha256' "$lock_file")
authority_ref=$(jq -er '.images[] | select(.component == "internal-rpc-authority") | .pull_ref' "$lock_file")
admission_ref=$(jq -er '.images[] | select(.component == "image-admission") | .pull_ref' "$lock_file")
admission_tools_ref=$(jq -er '.external_images[] | select(.component == "admission-tools") | .pull_ref' "$lock_file")
admission_tools_digest=$(jq -er '.external_images[] | select(.component == "admission-tools") | .digest' "$lock_file")
frontend_sha256=${frontend_digest#sha256:}
oidc_origin=$(printf '%s\n' "$oidc_issuer" | sed -E 's#^(https://[^/]+).*$#\1#')

PUBLIC_HOST="$public_host" \
PUBLIC_ORIGIN="$public_origin" \
OIDC_ISSUER="$oidc_issuer" \
OIDC_JWKS_URL="$oidc_jwks_url" \
OIDC_CONNECT_ADDRESS="$oidc_connect_address" \
OIDC_TLS_SERVER_NAME="$oidc_tls_server_name" \
OIDC_ORIGIN="$oidc_origin" \
PULL_REGISTRY_HOST="$promoted_pull_host" \
KUBERNETES_API_SERVICE_CIDR="$kubernetes_api_service_cidr" yq -i '
  (.. | select(tag == "!!str")) |= (
    sub("__KODEX_PUBLIC_HOST__"; strenv(PUBLIC_HOST)) |
    sub("__KODEX_PUBLIC_ORIGIN__"; strenv(PUBLIC_ORIGIN)) |
    sub("__KODEX_OIDC_ISSUER__"; strenv(OIDC_ISSUER)) |
    sub("__KODEX_OIDC_JWKS_URL__"; strenv(OIDC_JWKS_URL)) |
    sub("__KODEX_OIDC_CONNECT_ADDRESS__"; strenv(OIDC_CONNECT_ADDRESS)) |
    sub("__KODEX_OIDC_TLS_SERVER_NAME__"; strenv(OIDC_TLS_SERVER_NAME)) |
    sub("__KODEX_OIDC_ORIGIN__"; strenv(OIDC_ORIGIN)) |
    sub("__KODEX_KUBERNETES_API_SERVICE_CIDR__"; strenv(KUBERNETES_API_SERVICE_CIDR)) |
    sub("registry-pull\\.invalid"; strenv(PULL_REGISTRY_HOST))
  )
' "$rendered"

if [[ -n "$control_tls_recovery_host" ]]; then
  CONTROL_TLS_RECOVERY_HOST="$control_tls_recovery_host" yq -i '
    with(select(.kind == "Certificate" and
      .metadata.name == "staff-control-center-public");
      .spec.dnsNames += [strenv(CONTROL_TLS_RECOVERY_HOST)])
  ' "$rendered"
fi
expected_control_tls_names=1
[[ -z "$control_tls_recovery_host" ]] || expected_control_tls_names=2
EXPECTED_CONTROL_TLS_NAMES="$expected_control_tls_names" \
PUBLIC_HOST="$public_host" RECOVERY_HOST="$control_tls_recovery_host" yq -e '
  select(.kind == "Certificate" and
    .metadata.name == "staff-control-center-public") |
  (.spec.dnsNames | length) == (strenv(EXPECTED_CONTROL_TLS_NAMES) | tonumber) and
  (.spec.dnsNames[0] == strenv(PUBLIC_HOST)) and
  (strenv(RECOVERY_HOST) == "" or .spec.dnsNames[1] == strenv(RECOVERY_HOST))
' "$rendered" >/dev/null || fail 'Control Center TLS DNS names are invalid'

api_endpoint_destinations=$(printf '%s\n' "${api_endpoint_cidrs[@]}" |
  jq -Rsc 'split("\n") | map(select(length > 0) | {ipBlock:{cidr:.}})')
api_endpoint_tcp_ports=$(printf '%s\n' "${api_endpoint_ports[@]}" |
  jq -Rsc 'split("\n") | map(select(length > 0) | {protocol:"TCP",port:tonumber})')
api_endpoint_rule=$(jq -cn \
  --argjson to "$api_endpoint_destinations" \
  --argjson ports "$api_endpoint_tcp_ports" \
  '{to:$to,ports:$ports}')
api_client_policy_count=$(yq -o=json '
  select(.kind == "NetworkPolicy" and (
    .metadata.name == "kodex-image-admission-controller-exact-paths" or
    .metadata.name == "runtime-controller-exact-paths" or
    .metadata.name == "session-archive-exact-paths" or
    .metadata.name == "internal-rpc-authority-publisher-exact-paths" or
    .metadata.name == "internal-rpc-authority-restore-controller-exact-paths" or
    .metadata.name == "internal-rpc-authority-restore-jobs-exact-paths" or
    .metadata.name == "internal-rpc-authority-restore-pitr-telemetry"
  )) | .metadata.name
' "$rendered" | jq -s 'length')
[[ "$api_client_policy_count" == "7" ]] ||
  fail 'release profile must contain exactly seven Kubernetes API client policies'
KUBERNETES_API_ENDPOINT_RULE="$api_endpoint_rule" yq -i '
  with(select(.kind == "NetworkPolicy" and (
    .metadata.name == "kodex-image-admission-controller-exact-paths" or
    .metadata.name == "runtime-controller-exact-paths" or
    .metadata.name == "session-archive-exact-paths" or
    .metadata.name == "internal-rpc-authority-publisher-exact-paths" or
    .metadata.name == "internal-rpc-authority-restore-controller-exact-paths" or
    .metadata.name == "internal-rpc-authority-restore-jobs-exact-paths" or
    .metadata.name == "internal-rpc-authority-restore-pitr-telemetry"
  ));
    .spec.egress += [(strenv(KUBERNETES_API_ENDPOINT_RULE) | from_json)]
  )
' "$rendered"

python3 "$repository_root/tools/install/kubernetes_api_profile.py" --render "$rendered"
case "$clamav_storage_profile" in shared-rwx|node-local-rwo) ;; *) fail 'ClamAV storage profile is invalid' ;; esac
case "$clamav_mode" in enabled|disabled) ;; *) fail 'ClamAV mode is invalid' ;; esac
case "$artifact_antivirus_mode" in required|disabled) ;; *) fail 'Artifact antivirus mode is invalid' ;; esac

if [[ "$disable_observability" == true ]]; then
  yq -i '
    with(select(.kind == "Deployment" or .kind == "StatefulSet" or .kind == "DaemonSet" or .kind == "Job");
      .spec.template.spec.containers[] |= (
        .env = ((.env // []) | map(select(.name != "OTEL_SDK_DISABLED")) +
          [{"name":"OTEL_SDK_DISABLED","value":"true"}])
      )
    ) |
    with(select(.kind == "CronJob");
      .spec.jobTemplate.spec.template.spec.containers[] |= (
        .env = ((.env // []) | map(select(.name != "OTEL_SDK_DISABLED")) +
          [{"name":"OTEL_SDK_DISABLED","value":"true"}])
      )
    )
  ' "$rendered"
fi

INGRESS_CLASS="$ingress_class" \
CLUSTER_ISSUER="$cluster_issuer" \
INGRESS_NAMESPACE="$ingress_namespace" \
INGRESS_POD_NAME="$ingress_pod_name" \
OIDC_NAMESPACE="$oidc_namespace" \
OIDC_POD_NAME="$oidc_pod_name" \
OIDC_POD_COMPONENT="$oidc_pod_component" \
OIDC_TARGET_PORT="$oidc_target_port" yq -i '
  (.. | select(tag == "!!str")) |= (
    sub("__KODEX_INGRESS_CLASS__"; strenv(INGRESS_CLASS)) |
    sub("__KODEX_CLUSTER_ISSUER__"; strenv(CLUSTER_ISSUER)) |
    sub("__KODEX_INGRESS_NAMESPACE__"; strenv(INGRESS_NAMESPACE)) |
    sub("__KODEX_INGRESS_POD_NAME__"; strenv(INGRESS_POD_NAME)) |
    sub("__KODEX_OIDC_NAMESPACE__"; strenv(OIDC_NAMESPACE)) |
    sub("__KODEX_OIDC_POD_NAME__"; strenv(OIDC_POD_NAME)) |
    sub("__KODEX_OIDC_POD_COMPONENT__"; strenv(OIDC_POD_COMPONENT))
  ) |
  with(select(.kind == "NetworkPolicy" and (
      .metadata.name == "control-api-gateway-exact-runtime-paths" or
      .metadata.name == "control-plane-exact-runtime-paths"
    ));
    (.spec.egress[] |
      select(.to[]?.namespaceSelector.matchLabels."kubernetes.io/metadata.name" == strenv(OIDC_NAMESPACE)) |
      .ports[0].port) = (strenv(OIDC_TARGET_PORT) | tonumber)
  )
' "$rendered"


runtime_contract_file="$repository_root/contracts/runtime-controller/v10/agent-runner-input.schema.json"
runtime_contract_digest=$(jq -cS . "$runtime_contract_file" | sha256sum | awk '{print $1}')
[[ "$runtime_contract_digest" =~ ^[a-f0-9]{64}$ &&
  "$runtime_contract_digest" != 0000000000000000000000000000000000000000000000000000000000000000 ]] ||
  fail 'role runtime contract digest is invalid'

LOCK_DIGEST="$lock_sha256" \
REGISTRY_PUSH="$registry_push" \
NODE_PULL="$node_pull" \
REPOSITORY_PREFIX="$repository_prefix" \
AGENT_RUNNER_COMPONENT="$agent_runner_component" \
PULL_REGISTRY_HOST="$promoted_pull_host" \
AGENT_RUNNER_REF="$agent_runner_ref" \
AGENT_RUNNER_DIGEST="$agent_runner_digest" \
CONTROL_PLANE_DIGEST="$control_plane_digest" \
AUTHORITY_REF="$authority_ref" \
ADMISSION_REF="$admission_ref" \
ADMISSION_TOOLS_REF="$admission_tools_ref" \
ADMISSION_TOOLS_DIGEST="$admission_tools_digest" \
SOURCE_SHA="$source_sha" \
RUNTIME_CONTRACT_DIGEST="$runtime_contract_digest" \
TRUSTED_ROLE_BASE_REPOSITORY="kodex-image-registry.kodex-system.svc.cluster.local:5000/kodex/$agent_runner_component" \
FRONTEND_SHA256="$frontend_sha256" yq -i '
  (.. | select(tag == "!!str")) |= sub(
    "[A-Za-z0-9._:/-]+/image-admission-tools@sha256:[a-f0-9]{64}";
    strenv(ADMISSION_TOOLS_REF)
  ) |
  with(select(.kind == "ConfigMap" and .metadata.name == "kodex-image-admission-policy");
    .metadata.annotations."kodex.dev/admission-tools-sha256" = strenv(ADMISSION_TOOLS_DIGEST) |
    .data.orchestrationRevision = strenv(SOURCE_SHA) |
    .data.toolsImage = strenv(ADMISSION_TOOLS_REF) |
    .data.admissionImage = strenv(ADMISSION_REF) |
    .data.authorityImage = strenv(AUTHORITY_REF) |
    .data.promotedPullRepository = (strenv(NODE_PULL) + "/" + strenv(REPOSITORY_PREFIX) + "/roles") |
    .data.pullRegistryHost = strenv(PULL_REGISTRY_HOST) |
    .data.pullCredentialGeneration = "1" |
    .data.nodeReadbackImage = (strenv(PULL_REGISTRY_HOST) + "/" + strenv(REPOSITORY_PREFIX) + "/" + strenv(AGENT_RUNNER_COMPONENT) + "@" + strenv(AGENT_RUNNER_DIGEST)) |
    .data.roleImageInputRepository = "kodex-image-registry.kodex-system.svc.cluster.local:5000/kodex/role-image-inputs" |
    .data.policyRevision = "1" |
    .data.policySHA256 = "0000000000000000000000000000000000000000000000000000000000000000" |
    .data.trustedRoleBaseRepository = strenv(TRUSTED_ROLE_BASE_REPOSITORY) |
    .data.trustedRoleBaseDigest = strenv(AGENT_RUNNER_DIGEST) |
    .data.frontendSHA256 = strenv(FRONTEND_SHA256) |
    .data.toolchainSHA256 = strenv(LOCK_DIGEST) |
    .data.roleRuntimeContractRevision = "5" |
    .data.roleRuntimeContractSHA256 = strenv(RUNTIME_CONTRACT_DIGEST)
  ) |
  with(select(.kind == "ConfigMap" and .metadata.name == "role-image-builder-runtime");
    .data.ROLE_IMAGE_BUILDER_EXPECTED_TOOLCHAIN_SHA256 = strenv(LOCK_DIGEST)
  ) |
  with(select(.kind == "Deployment" and .metadata.name == "control-plane");
    .spec.template.metadata.annotations."kodex.dev/agent-runtime-image-digest" = strenv(AGENT_RUNNER_DIGEST)
  ) |
  with(select(.kind == "Deployment" and .metadata.name == "kodex-buildkit");
    .spec.template.metadata.annotations."kodex.dev/release-revision" = strenv(SOURCE_SHA) |
    .spec.template.metadata.annotations."kodex.dev/trusted-role-base-repository" = strenv(TRUSTED_ROLE_BASE_REPOSITORY) |
    .spec.template.metadata.annotations."kodex.dev/frontend-sha256" = strenv(FRONTEND_SHA256) |
    .spec.template.metadata.annotations."kodex.dev/trusted-role-base-digest" = strenv(AGENT_RUNNER_DIGEST)
  ) |
  with(select(.kind == "Deployment" and .metadata.name == "role-image-builder");
    .spec.template.metadata.annotations."kodex.dev/release-revision" = strenv(SOURCE_SHA) |
    .spec.template.metadata.annotations."kodex.dev/trusted-role-base-repository" = strenv(TRUSTED_ROLE_BASE_REPOSITORY) |
    .spec.template.metadata.annotations."kodex.dev/frontend-sha256" = strenv(FRONTEND_SHA256) |
    .spec.template.metadata.annotations."kodex.dev/trusted-role-base-digest" = strenv(AGENT_RUNNER_DIGEST)
  ) |
  with(select(.kind == "Deployment" and .metadata.name == "kodex-image-registry-pull");
    .spec.template.metadata.annotations."kodex.dev/pull-credential-generation" = "1" |
    (.spec.template.spec.containers[] |
      select(.name == "certificate-guard").env[] |
      select(.name == "READBACK_IMAGE").value) =
        (strenv(PULL_REGISTRY_HOST) + "/" + strenv(REPOSITORY_PREFIX) +
          "/control-plane@" + strenv(CONTROL_PLANE_DIGEST))
  )
' "$rendered"

admission_policy_payload=$(yq -o=json -I=0 '
  select(.kind == "ConfigMap" and .metadata.name == "kodex-image-admission-policy") |
  .data | del(.orchestrationRevision, .policySHA256)
' "$rendered" | jq -cS .)
admission_policy_digest=$(printf '%s\n' "$admission_policy_payload" | sha256sum | awk '{print $1}')
[[ "$admission_policy_digest" =~ ^[a-f0-9]{64}$ &&
  "$admission_policy_digest" != 0000000000000000000000000000000000000000000000000000000000000000 ]] ||
  fail 'image admission policy digest is invalid'
POLICY_SHA256="$admission_policy_digest" yq -i '
  with(select(.kind == "ConfigMap" and .metadata.name == "kodex-image-admission-policy");
    .data.policySHA256 = strenv(POLICY_SHA256)
  )
' "$rendered"

admission_policy_json=$(yq -o=json -I=0 '
  select(.kind == "ConfigMap" and .metadata.name == "kodex-image-admission-policy") |
  .data
' "$rendered")
[[ -n "$admission_policy_json" && "$admission_policy_json" != "null" ]] ||
  fail 'image admission policy projection is absent'
builder_sha256=$(jq -er '.builderSHA256 | select(test("^[a-f0-9]{64}$"))' <<<"$admission_policy_json")
builder_image=$(yq -r '
  select(.kind == "Deployment" and .metadata.name == "kodex-buildkit") |
  .spec.template.spec.containers[] | select(.name == "buildkitd") | .image
' "$rendered")
[[ "$builder_image" =~ ^moby/buildkit:v[0-9]+\.[0-9]+\.[0-9]+@sha256:"$builder_sha256"$ ]] ||
  fail 'BuildKit deployment image does not match the admission policy'
ADMISSION_POLICY_JSON="$admission_policy_json" yq -i '
  with(select(
    .apiVersion == "supplychain.kodex.dev/v1alpha1" and
    .kind == "ImageAdmissionPolicyParameters" and
    .metadata.name == "kodex-image-admission-policy"
  );
    .spec = (strenv(ADMISSION_POLICY_JSON) | from_json)
  )
' "$rendered"

# При отдельной замене стадии OpenCode точная ревизия Dockerfile
# отличается от ревизии программы. Обе заданы проверенным release lock.
recipe_args=(--source-root "$repository_root" --image-digest "$agent_runner_digest"
  --revision "$(jq -er '.build_recipe.source_sha // .source_sha' "$lock_file")")
if jq -e 'has("build_recipe")' "$lock_file" >/dev/null; then
  recipe_args+=(--dockerfile-sha256 "$(jq -er '.build_recipe.files[0].sha256' "$lock_file")")
fi
runner_source=$(python3 -B "$script_directory/role-base-source.py" "${recipe_args[@]}")
# Точная пара из проверенного lock сохраняется и при установке из архива без Git.
# Снимок исходника для просмотра не выдаёт разрешений на сборку.
if [[ "$registry_push/$repository_prefix/$agent_runner_component@$agent_runner_digest" == "$agent_runner_ref" &&
      "$agent_runner_ref" == "ghcr.io/codex-k8s/kodex/agent-runner@$agent_runner_digest" ]]; then
  runner_source=$(jq -ce --arg pin "$agent_runner_ref" '. + {publicBaseImage:$pin}' <<<"$runner_source")
fi
role_environment_catalog=$(jq -cn \
  --argjson runner_source "$runner_source" \
  --arg source_revision "$source_sha" \
  --arg source_sha256 "$role_input_source_sha256" \
  --arg manifest_digest "$role_input_manifest_digest" \
  --arg payload_sha256 "$role_input_payload_sha256" \
  --arg agent_runner_digest "$agent_runner_digest" \
  --arg agent_runner_repository "$promoted_pull_host/kodex/$agent_runner_component" \
  --argjson documents_available "$([[ "$agent_runner_component" == agent-runner ]] && printf true || printf false)" \
  --arg documents_repository "$promoted_pull_host/kodex/role-base-documents" \
  --arg documents_digest "$role_base_documents_digest" '
  {schemaVersion:1,
   context:{sourceRef:"urn:kodex:release-source",sourceRevision:$source_revision,
     sourceSha256:$source_sha256,
     contextRef:("oci://kodex-image-registry.kodex-system.svc.cluster.local:5000/kodex/role-image-inputs@" + $manifest_digest),
     contextSha256:$payload_sha256},
   environments:[
     ($runner_source + {key:"standard",nameMessageKey:"role-environments.standard.name",
      descriptionMessageKey:"role-environments.standard.description",unavailableMessageKey:"",
      softwareMessageKeys:["role-environments.software.base"],recommended:true,available:true,
      customInstallationAllowed:false,
      baseImageReference:$agent_runner_repository,
      baseImageDigest:$agent_runner_digest,platforms:[{os:"linux",architecture:"amd64",variant:""}],packages:[],tools:[]}),
     {key:"documents",nameMessageKey:"role-environments.documents.name",
      descriptionMessageKey:"role-environments.documents.description",unavailableMessageKey:"",
      softwareMessageKeys:["role-environments.software.base","role-environments.software.pdf",
        "role-environments.software.ocr","role-environments.software.office"],recommended:false,available:$documents_available,
      customInstallationAllowed:false,
      baseImageReference:$documents_repository,
      baseImageDigest:$documents_digest,platforms:[{os:"linux",architecture:"amd64",variant:""}],packages:[],tools:[]}]}')
role_environment_catalog_sha256=$(printf '%s' "$role_environment_catalog" | sha256sum | awk '{print $1}')
role_environment_catalog_name="kodex-role-environments-${role_environment_catalog_sha256:0:12}"
ROLE_ENVIRONMENT_CATALOG="$role_environment_catalog" \
ROLE_ENVIRONMENT_CATALOG_SHA256="$role_environment_catalog_sha256" \
ROLE_ENVIRONMENT_CATALOG_NAME="$role_environment_catalog_name" yq -i '
  with(select(.kind == "ConfigMap" and .metadata.name == "kodex-role-environments");
    .metadata.name = strenv(ROLE_ENVIRONMENT_CATALOG_NAME) |
    .metadata.annotations."kodex.dev/catalog-sha256" = strenv(ROLE_ENVIRONMENT_CATALOG_SHA256) |
    .data."catalog.json" = strenv(ROLE_ENVIRONMENT_CATALOG)
  ) |
  with(select(.kind == "Deployment" and
      (.metadata.name == "control-plane" or .metadata.name == "role-image-builder"));
    .spec.template.metadata.annotations."kodex.dev/role-environments-sha256" =
      strenv(ROLE_ENVIRONMENT_CATALOG_SHA256) |
    (.spec.template.spec.volumes[] | select(.name == "role-environments").configMap.name) =
      strenv(ROLE_ENVIRONMENT_CATALOG_NAME)
  )
' "$rendered"

agent_runner_source_ref="$registry_push/$repository_prefix/$agent_runner_component@$agent_runner_digest"
control_plane_source_ref="$registry_push/$repository_prefix/control-plane@$control_plane_digest"
role_base_documents_source_ref="$registry_push/$repository_prefix/role-base-documents@$role_base_documents_digest"
role_image_input_source_ref="$registry_push/$repository_prefix/role-image-inputs@$role_input_manifest_digest"
dockerfile_source_ref="$registry_push/$repository_prefix/dockerfile@$frontend_digest"
RELEASE_SOURCE_REGISTRY="$release_source_registry" \
SOURCE_SHA="$source_sha" \
CONTROL_PLANE_SOURCE_REF="$control_plane_source_ref" \
CONTROL_PLANE_DIGEST="$control_plane_digest" \
DOCKERFILE_SOURCE_REF="$dockerfile_source_ref" \
DOCKERFILE_DIGEST="$frontend_digest" \
AGENT_RUNNER_SOURCE_REF="$agent_runner_source_ref" \
AGENT_RUNNER_DIGEST="$agent_runner_digest" \
ROLE_BASE_DOCUMENTS_SOURCE_REF="$role_base_documents_source_ref" \
ROLE_BASE_DOCUMENTS_DIGEST="$role_base_documents_digest" \
ROLE_IMAGE_INPUT_SOURCE_REF="$role_image_input_source_ref" \
ROLE_IMAGE_INPUT_MANIFEST_DIGEST="$role_input_manifest_digest" yq -i '
  with(select(.kind == "Job" and .metadata.name == "release-artifact-materializer");
    (.spec.template.spec.containers[0].env[] | select(.name == "RELEASE_SOURCE_REGISTRY").value) = strenv(RELEASE_SOURCE_REGISTRY) |
    (.spec.template.spec.containers[0].env[] | select(.name == "RELEASE_SOURCE_SHA").value) = strenv(SOURCE_SHA) |
    (.spec.template.spec.containers[0].env[] | select(.name == "CONTROL_PLANE_SOURCE_REF").value) = strenv(CONTROL_PLANE_SOURCE_REF) |
    (.spec.template.spec.containers[0].env[] | select(.name == "CONTROL_PLANE_DIGEST").value) = strenv(CONTROL_PLANE_DIGEST) |
    (.spec.template.spec.containers[0].env[] | select(.name == "DOCKERFILE_SOURCE_REF").value) = strenv(DOCKERFILE_SOURCE_REF) |
    (.spec.template.spec.containers[0].env[] | select(.name == "DOCKERFILE_DIGEST").value) = strenv(DOCKERFILE_DIGEST) |
    (.spec.template.spec.containers[0].env[] | select(.name == "AGENT_RUNNER_SOURCE_REF").value) = strenv(AGENT_RUNNER_SOURCE_REF) |
    (.spec.template.spec.containers[0].env[] | select(.name == "AGENT_RUNNER_DIGEST").value) = strenv(AGENT_RUNNER_DIGEST) |
    (.spec.template.spec.containers[0].env[] | select(.name == "ROLE_BASE_DOCUMENTS_SOURCE_REF").value) = strenv(ROLE_BASE_DOCUMENTS_SOURCE_REF) |
    (.spec.template.spec.containers[0].env[] | select(.name == "ROLE_BASE_DOCUMENTS_DIGEST").value) = strenv(ROLE_BASE_DOCUMENTS_DIGEST) |
    (.spec.template.spec.containers[0].env[] | select(.name == "ROLE_IMAGE_INPUT_SOURCE_REF").value) = strenv(ROLE_IMAGE_INPUT_SOURCE_REF) |
    (.spec.template.spec.containers[0].env[] | select(.name == "ROLE_IMAGE_INPUT_MANIFEST_DIGEST").value) = strenv(ROLE_IMAGE_INPUT_MANIFEST_DIGEST)
  )
' "$rendered"

python3 "$repository_root/tools/install/promoted_registry.py" --render "$rendered" --lock "$lock_file" || fail 'promoted registry projection failed'

if [[ -n "$model_provider_configuration" ]]; then
  python3 "$repository_root/tools/install/model-provider.py" render --configuration "$model_provider_configuration" \
    --render "$rendered" --default-model "$model_provider_default_model" >/dev/null || fail 'model provider projection failed'
fi

egress_revision="release-${source_sha:0:12}"
egress_policy=$(yq -r 'select(.kind == "ConfigMap" and (.metadata.name | test("^egress-gateway-policy-"))) | .data."policy.json"' "$rendered" |
  jq -cS --arg revision "$egress_revision" --arg hostname "$release_source_hostname" '
    .metadata.revision = $revision |
    .spec.destinations = ((.spec.destinations + [{hostname:$hostname,port:443}] +
      (if $hostname == "ghcr.io" then [{hostname:"pkg-containers.githubusercontent.com",port:443}] else [] end)) |
      unique_by([.hostname,.port]) | sort_by(.hostname,.port))
  ')
egress_policy_file="$temporary_directory/egress-policy.json"
printf '%s' "$egress_policy" >"$egress_policy_file"
egress_policy_digest=$(
  cd -- "$repository_root/services/external/egress-gateway"
  GOWORK=off go run ./cmd/policy-digest "$egress_policy_file"
)
egress_policy_name="egress-gateway-policy-${egress_policy_digest:0:12}"
EGRESS_POLICY="$egress_policy" EGRESS_REVISION="$egress_revision" EGRESS_DIGEST="$egress_policy_digest" \
EGRESS_POLICY_NAME="$egress_policy_name" yq -i '
  with(select(.kind == "ConfigMap" and (.metadata.name | test("^egress-gateway-policy-")));
    .metadata.name = strenv(EGRESS_POLICY_NAME) |
    .data."policy.json" = strenv(EGRESS_POLICY)
  ) |
  with(select(.kind == "Deployment" and .metadata.name == "egress-gateway");
    .spec.template.metadata.annotations."kodex.dev/egress-policy-sha256" = strenv(EGRESS_DIGEST) |
    (.spec.template.spec.volumes[] | select(.name == "policy").configMap.name) = strenv(EGRESS_POLICY_NAME) |
    (.spec.template.spec.containers[] | select(.name == "egress-gateway").env[] |
      select(.name == "EGRESS_GATEWAY_EXPECTED_POLICY_REVISION").value) = strenv(EGRESS_REVISION) |
    (.spec.template.spec.containers[] | select(.name == "egress-gateway").env[] |
      select(.name == "EGRESS_GATEWAY_EXPECTED_POLICY_DIGEST").value) = strenv(EGRESS_DIGEST)
  )
' "$rendered"

python3 "$repository_root/tools/install/egress_bootstrap_projection.py" --render "$rendered" ||
  fail 'egress bootstrap projection failed'

# Kustomize versions bundled with kubectl may classify newer cluster-scoped
# APIs as namespaced. Canonicalize their identity before duplicate detection
# and server-side apply.
yq -i '
  with(select(
    .kind == "Namespace" or
    .kind == "CustomResourceDefinition" or
    .kind == "ClusterRole" or
    .kind == "ClusterRoleBinding" or
    .kind == "ValidatingAdmissionPolicy" or
    .kind == "ValidatingAdmissionPolicyBinding" or
    .kind == "ValidatingWebhookConfiguration" or
    .kind == "MutatingWebhookConfiguration" or
    .kind == "ClusterIssuer" or
    .kind == "Bundle"
  ); del(.metadata.namespace))
' "$rendered"

if [[ -n "$ssh_compose_local_target" || -n "$deployment_profile" || -n "$oidc_authority_profile" || -n "$native_integration_configuration$native_integration_configuration_sha256" || -n "$observability_qualification$observability_qualification_sha256" || -n "$ssh_identity_upload_configuration$ssh_identity_upload_configuration_sha256" || -n "$ssh_qualification$ssh_qualification_sha256" ]]; then
  [[ "$(git -C "$repository_root" rev-parse HEAD)" == "$source_sha" ]] ||
    fail 'portable release lock differs from source checkout'
  [[ -z "$(git -C "$repository_root" status --porcelain --untracked-files=no)" ]] ||
    fail 'portable release requires a clean tracked source checkout'
  expected_schema_heads=$(python3 "$repository_root/tools/release/schema-heads.py" \
    --repository "$repository_root" --source-sha "$source_sha")
  jq -e --argjson expected "$expected_schema_heads" '.schema_heads == $expected' "$lock_file" >/dev/null ||
    fail 'portable release lock schema pins differ from source'
fi

if [[ -n "$deployment_profile" ]]; then
  python3 "$repository_root/tools/install/deployment_profile.py" render \
    --profile "$deployment_profile" --input "$rendered" \
    --output "$temporary_directory/profile.yaml" --public-host "$public_host" --release-lock "$lock_file" ||
    fail 'deployment profile render rejected'
  mv -- "$temporary_directory/profile.yaml" "$rendered"
fi

if [[ -n "$oidc_authority_profile" ]]; then
  python3 "$repository_root/tools/install/oidc_authority_profile.py" render \
    --profile "$oidc_authority_profile" --input "$rendered" --output "$temporary_directory/oidc-authority.yaml" ||
    fail 'OIDC authority profile render rejected'
  mv -- "$temporary_directory/oidc-authority.yaml" "$rendered"
fi

if [[ -n "$native_integration_configuration$native_integration_configuration_sha256" ]]; then
  [[ -n "$native_integration_configuration" && "$native_integration_configuration_sha256" =~ ^[a-f0-9]{64}$ ]] ||
    fail 'exact native integration configuration and digest are required'
  python3 "$repository_root/tools/install/native_integration_egress.py" --render "$rendered" \
    --configuration "$native_integration_configuration" --configuration-sha256 "$native_integration_configuration_sha256" ||
    fail 'native integration profile render rejected'
fi

if [[ -n "$observability_qualification$observability_qualification_sha256" ]]; then
  [[ -n "$observability_qualification" && "$observability_qualification_sha256" =~ ^[a-f0-9]{64}$ ]] || fail 'exact observability qualification and digest are required'
  python3 "$repository_root/tools/install/observability_qualification.py" --render "$rendered" \
    --configuration "$observability_qualification" --configuration-sha256 "$observability_qualification_sha256" || fail 'observability qualification render rejected'
fi
python3 "$repository_root/tools/install/observability_qualification.py" --check --render "$rendered" || fail 'observability qualification check rejected'

if [[ -n "$ssh_identity_upload_configuration$ssh_identity_upload_configuration_sha256" ]]; then
  [[ -n "$ssh_identity_upload_configuration" && "$ssh_identity_upload_configuration_sha256" =~ ^[a-f0-9]{64}$ ]] || fail 'exact SSH identity upload configuration and digest are required'
  python3 -B "$repository_root/tools/install/ssh_identity_profile.py" --render "$rendered" \
    --configuration "$ssh_identity_upload_configuration" --configuration-sha256 "$ssh_identity_upload_configuration_sha256" \
    --source-sha "$source_sha" || fail 'SSH identity upload render rejected'
fi
python3 -B "$repository_root/tools/install/ssh_identity_profile.py" --check --render "$rendered" || fail 'SSH identity upload profile check rejected'

if [[ -n "$ssh_qualification$ssh_qualification_sha256" ]]; then
  [[ -n "$ssh_qualification" && "$ssh_qualification_sha256" =~ ^[a-f0-9]{64}$ ]] || fail 'exact SSH qualification and digest are required'
  python3 -B "$repository_root/tools/install/ssh_qualification_profile.py" --render "$rendered" \
    --configuration "$ssh_qualification" --configuration-sha256 "$ssh_qualification_sha256" || fail 'SSH qualification render rejected'
fi
python3 -B "$repository_root/tools/install/ssh_qualification_profile.py" --check --render "$rendered" || fail 'SSH qualification profile check rejected'

python3 "$repository_root/tools/install/workspace_storage_profile.py" --render "$rendered" \
  --profile "$session_workspace_profile" || fail 'workspace storage profile render rejected'

if [[ -n "$ssh_compose_local_target" ]]; then
  local_compose=(python3 -B "$repository_root/tools/ssh-compose/local_profile.py" --target "$ssh_compose_local_target" --sha256 "$ssh_compose_local_digest")
  yq -o=json -I=0 '.' "$rendered" | "${local_compose[@]}" >"$temporary_directory/local-compose.yaml" ||
    fail 'local SSH Compose render rejected'
  mv -- "$temporary_directory/local-compose.yaml" "$rendered"
fi

# Canonicalize duplicate resources before validation. The web-only aggregate may
# include a shared ConfigMap through more than one component base, but the bytes
# must be identical.
yq -o=json '.' "$rendered" | jq -sc '
  map(select(.kind != null)) as $all |
  ($all | group_by([.apiVersion,.kind,(.metadata.namespace // ""),.metadata.name]) |
    map(select((map(tojson) | unique | length) > 1))) as $conflicts |
  if ($conflicts | length) > 0 then error("conflicting resource identities")
  else $all | unique_by([.apiVersion,.kind,(.metadata.namespace // ""),.metadata.name])[] end
' | yq -p=json -P >"$output"

if rg -n 'sha256:0{64}' "$output" >/dev/null; then
  fail 'render contains a zero image digest'
fi
if rg -n '__KODEX_[A-Z0-9_]+__|admission-tools\.invalid|registry-pull\.invalid|https://control\.invalid|control-api\.kodex\.local.*Ingress' "$output" >/dev/null; then
  fail 'render contains an unresolved deployment placeholder'
fi
if rg -n '\$\{[A-Z][A-Z0-9_]*IMAGE[A-Z0-9_]*\}' "$output" >/dev/null; then
  fail 'render contains an unresolved image variable'
fi
yq -o=json -I=0 '.' "$output" | jq -L "$repository_root/tools/lib" -s -e '
  include "runtime-boundaries";
  any(.[]; .kind == "Namespace" and .metadata.name == "kodex-system") and
  kodex_runtime_namespace_access and
  kodex_controller_role_no_system_secrets and
  any(.[];
    .kind == "ValidatingAdmissionPolicyBinding" and
    .metadata.name == "runtime-execution-ticket-exact-projection" and
    .spec.matchResources.namespaceSelector.matchLabels["kubernetes.io/metadata.name"] == "kodex-runtime") and
  any(.[];
    .kind == "ValidatingAdmissionPolicyBinding" and
    .metadata.name == "runtime-revision-exact-configmap-projection" and
    .spec.matchResources.namespaceSelector.matchLabels["kubernetes.io/metadata.name"] == "kodex-runtime") and
  any(.[];
    .kind == "ValidatingAdmissionPolicyBinding" and
    .metadata.name == "runtime-role-pod-exact-secret-projection" and
    .spec.matchResources.namespaceSelector.matchLabels["kubernetes.io/metadata.name"] == "kodex-runtime") and
  all(.[] | select(.kind == "ServiceAccount" and .metadata.name == "agent-runner");
    .metadata.namespace == "kodex-runtime")
' >/dev/null || fail 'release runtime namespace boundary is invalid'
yq -o=json -I=0 '.' "$output" | jq -s -e '
  map(select(.kind != null)) as $resources |
  any($resources[];
    .kind == "ConfigMap" and .metadata.name == "runtime-controller-runtime" and
    .data.RUNTIME_CONTROLLER_SECRET_BROKER_TARGET ==
      "dns:///secret-broker.kodex-system.svc:8443" and
    .data.RUNTIME_CONTROLLER_SECRET_BROKER_TLS_SERVER_NAME ==
      "secret-broker.kodex-system.svc.cluster.local" and
    .data.RUNTIME_CONTROLLER_SECRET_BROKER_CA_FILE ==
      "/var/run/config/kodex/runtime-controller/control-plane/ca.pem") and
  any($resources[];
    .kind == "NetworkPolicy" and
    .metadata.name == "runtime-controller-exact-paths" and
    any(.spec.egress[];
      any(.to[]?.podSelector.matchLabels?;
        .["app.kubernetes.io/name"] == "secret-broker" and
        .["app.kubernetes.io/component"] == "secret-broker") and
      any(.ports[]?; .protocol == "TCP" and .port == 8443))) and
  any($resources[];
    .kind == "ValidatingAdmissionPolicy" and
    .metadata.name == "runtime-execution-ticket-exact-projection" and
    ([.spec.validations[].expression] | join(" ") |
      contains("size(object.data) == 2"))) and
  any($resources[];
    .kind == "ValidatingAdmissionPolicy" and
    .metadata.name == "runtime-revision-exact-configmap-projection" and
    ([.spec.validations[].expression] | join(" ") |
      contains("provider-auth.sha256")) and
    ([.spec.validations[].expression] | join(" ") |
      contains("size(object.data) == 9"))) and
  any($resources[];
    .kind == "PrometheusRule" and .metadata.name == "runtime-controller" and
    any(.spec.groups[].rules[];
      .alert == "RuntimeWorkspaceCanaryFailed" and
      (.annotations.runbook_url | startswith("https://"))))
' >/dev/null || fail 'release runtime credential projection boundary is incomplete'
yq -o=json -I=0 '.' "$output" | jq -s -e '
  any(.[];
    .kind == "NetworkPolicy" and .metadata.name == "control-plane-exact-runtime-paths" and
    ([.spec.ingress[0].from[]? | .podSelector.matchLabels["app.kubernetes.io/name"] // empty] |
      index("secret-broker") != null and index("interaction-gateway") != null))
' >/dev/null || fail 'release Control Plane internal caller ingress is incomplete'

allowed_images="$temporary_directory/allowed-images.txt"
jq -r '.images[].pull_ref,.external_images[].pull_ref' "$lock_file" >"$allowed_images"
yq -N -r '.. | select(has("image")) | .image' "$output" | while IFS= read -r image_ref; do
  case "$image_ref" in
    */"$repository_prefix"/*)
      grep -Fx -- "$image_ref" "$allowed_images" >/dev/null ||
        fail "internal image is outside the release lock: $image_ref"
      ;;
  esac
  [[ "$image_ref" == *@sha256:* ]] || fail "mutable image reference is forbidden: $image_ref"
done

# Проверки общих security/lifecycle contracts выше выполняются до удаления monitors.
if [[ "$disable_monitoring_resources" == true ]]; then
  python3 "$repository_root/tools/install/observability_profile.py" --render "$output" --disabled
fi

if [[ -n "$authority_registry_configuration" ]]; then
  python3 "$repository_root/tools/install/authority_registry.py" render --render "$output" --configuration "$authority_registry_configuration"
fi

if [[ "$provider_apparmor_profile_selected" == true ]]; then
  python3 "$repository_root/tools/install/provider_sandbox_profile.py" --render "$output" --profile "$provider_apparmor_profile" ||
    fail 'provider sandbox profile render rejected'
fi

python3 "$repository_root/tools/install/image_policy_inputs.py" --render "$output" --mode "$image_policy_inputs_mode" ||
  fail 'image policy inputs render rejected'

# Имя и аннотация Job ClamAV закрепляют шаблон CronJob после всех преобразований.
if [[ "$clamav_mode" == disabled || "$artifact_antivirus_mode" == disabled || "$clamav_storage_profile" != shared-rwx || -n "$clamav_mirrors" ]]; then
  python3 "$repository_root/tools/install/clamav_profile.py" --render "$output" --mode "$clamav_mode" --artifact-antivirus-mode "$artifact_antivirus_mode" --storage-profile "$clamav_storage_profile" --mirrors "$clamav_mirrors"
fi

if [[ -n "$ssh_compose_local_target" ]]; then
  yq -o=json -I=0 '.' "$output" | "${local_compose[@]}" --check || fail 'local SSH Compose final projection rejected'
fi

printf 'Web-only render created: %s\n' "$output"
