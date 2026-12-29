#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf 'Kodex installation failed: %s\n' "$*" >&2
  exit 1
}

usage() {
  printf '%s\n' \
    "Usage: $0 [--env-file <path>] [--components <comma-list|all>] [--non-interactive] [--check-configuration] [--expected-workflow-sha <sha>]" \
    'Components: host,cert-manager,identity,trust,management,registry,arc,secrets,platform' \
    'Verified release: install.sh --signed-release --tag <tag> --output-parent <private-directory>' \
    'Desktop installation: install.sh --desktop' \
    'Interactive installation: install.sh --portable-wizard --help' \
    'Local delivery: install.sh --portable-release --help' >&2
}

# Пароли и ключи передаются потребителям через отдельные входные файлы.
protect_install_credentials() {
  export -n KODEX_GITHUB_OWNER_PAT KODEX_GITHUB_ARC_TOKEN \
    KODEX_KEYCLOAK_ADMIN_INITIAL_PASSWORD KODEX_OWNER_INITIAL_PASSWORD \
    KODEX_RELEASE_REGISTRY_PASSWORD KODEX_S3_ACCESS_KEY KODEX_S3_SECRET_KEY KODEX_SENTRY_DSN
}
protect_install_credentials
repository_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
# Явно выбранный локальный delivery path не читает legacy GitHub bootstrap env.
if [[ "${1:-}" == --signed-release ]]; then
  shift
  exec node "$repository_root/tools/release/check-update.mjs" acquire "$@"
fi
if [[ "${1:-}" == --portable-release ]]; then
  shift
  exec "$repository_root/tools/install/portable-release.sh" "$@"
fi
if [[ "${1:-}" == --desktop ]]; then
  [[ $# == 1 ]] || fail 'desktop mode does not accept additional arguments'
  exec python3 -B "$repository_root/tools/install/portable_desktop.py"
fi
if [[ "${1:-}" == --portable-wizard ]]; then
  shift
  exec python3 -B "$repository_root/tools/install/portable_wizard.py" "$@"
fi
env_file="$repository_root/.kodex-env"
expected_workflow_sha=""
components=""
non_interactive=false
check_configuration=false
while (($# > 0)); do
  case "$1" in
    --env-file) env_file="${2:-}"; shift 2 ;;
    --expected-workflow-sha)
      [[ -z "$expected_workflow_sha" && "${2:-}" =~ ^[a-f0-9]{40}$ ]] || fail 'invalid workflow SHA'
      expected_workflow_sha=$2; shift 2 ;;
    --components) components="${2:-}"; shift 2 ;;
    --non-interactive) non_interactive=true; shift ;;
    --check-configuration) check_configuration=true; non_interactive=true; shift ;;
    --help) usage; exit 0 ;;
    *) usage; fail "unsupported argument: $1" ;;
  esac
done

# shellcheck source=tools/install/load-env.sh
source "$repository_root/tools/install/load-env.sh"
unset GH_TOKEN GITHUB_TOKEN
kodex_load_env "$env_file" || exit 1
protect_install_credentials
kodex_require_env KODEX_INSTALL_MODE KODEX_NAMESPACE KODEX_KUBECONFIG \
  KODEX_KUBE_CONTEXT || exit 1
[[ "$KODEX_INSTALL_MODE" == bare-metal || "$KODEX_INSTALL_MODE" == existing-kubernetes ]] ||
  fail 'KODEX_INSTALL_MODE must be bare-metal or existing-kubernetes'
[[ "$KODEX_NAMESPACE" == kodex-system ]] ||
  fail 'the current release supports the isolated kodex-system namespace only'
KODEX_INGRESS_SERVICE_NAME=${KODEX_INGRESS_SERVICE_NAME:-${KODEX_INGRESS_POD_NAME:-}}
KODEX_PUBLIC_TLS_MODE=${KODEX_PUBLIC_TLS_MODE:-enabled}
KODEX_DISABLE_OBSERVABILITY=${KODEX_DISABLE_OBSERVABILITY:-true}
KODEX_MANAGEMENT_SURFACES=${KODEX_MANAGEMENT_SURFACES:-all}
export KODEX_INGRESS_SERVICE_NAME KODEX_PUBLIC_TLS_MODE KODEX_DISABLE_OBSERVABILITY \
  KODEX_MANAGEMENT_SURFACES
[[ "$KODEX_PUBLIC_TLS_MODE" == deferred || "$KODEX_PUBLIC_TLS_MODE" == enabled ]] ||
  fail 'KODEX_PUBLIC_TLS_MODE must be deferred or enabled'
[[ "$KODEX_DISABLE_OBSERVABILITY" == true || "$KODEX_DISABLE_OBSERVABILITY" == false ]] ||
  fail 'KODEX_DISABLE_OBSERVABILITY must be true or false'
case "$KODEX_MANAGEMENT_SURFACES" in
  all|control-center-grafana|control-center) ;;
  *) fail 'KODEX_MANAGEMENT_SURFACES is invalid' ;;
esac
if [[ "$KODEX_DISABLE_OBSERVABILITY" == false && -z "${KODEX_SENTRY_DSN:-}" ]]; then
  fail 'KODEX_SENTRY_DSN is required when external observability exporters are enabled'
fi

all_components=(host cert-manager identity trust management registry arc secrets platform)
if [[ -z "$components" ]]; then
  if [[ -t 0 && "$non_interactive" == false ]]; then
    selected=()
    for component in "${all_components[@]}"; do
      default=yes
      [[ "$KODEX_INSTALL_MODE" == bare-metal || "$component" != host ]] || default=no
      prompt='Y/n'
      [[ "$default" == no ]] && prompt='y/N'
      read -r -p "Install $component? [$prompt] " answer
      answer=${answer:-$default}
      [[ "$answer" =~ ^([Yy]|yes)$ ]] && selected+=("$component")
    done
    components=$(IFS=,; printf '%s' "${selected[*]}")
  elif [[ "$KODEX_INSTALL_MODE" == bare-metal ]]; then
    components=all
  else
    components=cert-manager,identity,trust,management,registry,arc,secrets,platform
  fi
fi
[[ -n "$components" ]] || fail 'no installation components were selected'
[[ "$components" != all ]] || components=$(IFS=,; printf '%s' "${all_components[*]}")
declare -A selected_components=()
IFS=',' read -r -a requested_components <<<"$components"
for component in "${requested_components[@]}"; do
  [[ " ${all_components[*]} " == *" $component "* ]] || fail "unknown component: $component"
  selected_components[$component]=true
done
component_selected() { [[ "${selected_components[$1]:-}" == true ]]; }
any_component_selected() {
  local component
  for component in "$@"; do
    component_selected "$component" && return 0
  done
  return 1
}
if any_component_selected cert-manager trust management arc; then
  kodex_helm_target "$KODEX_KUBE_CONTEXT"
fi
material_directory=${KODEX_MATERIAL_DIRECTORY:-$repository_root/.kodex-material}
[[ "$material_directory" == /* ]] || material_directory="$repository_root/$material_directory"
if component_selected host && [[ "$KODEX_INSTALL_MODE" != bare-metal ]]; then
  fail 'host component is available only in bare-metal mode'
fi
component_selected management && ! component_selected identity &&
  fail 'management requires identity in the same installation run'
component_selected arc && ! component_selected registry &&
  fail 'the bundled ARC profile requires the bundled registry component'

if component_selected host; then
  kodex_require_env KODEX_SERVER_PUBLIC_IP || exit 1
fi
if component_selected cert-manager; then
  kodex_require_env KODEX_ACME_EMAIL KODEX_INGRESS_CLASS || exit 1
fi
if component_selected identity; then
  kodex_require_env KODEX_OIDC_HOST KODEX_CONTROL_HOST KODEX_GRAFANA_HOST \
    KODEX_HEADLAMP_HOST KODEX_INGRESS_CLASS KODEX_CLUSTER_ISSUER \
    KODEX_INGRESS_NAMESPACE KODEX_INGRESS_POD_NAME \
    KODEX_KEYCLOAK_ADMIN_USERNAME KODEX_KEYCLOAK_ADMIN_INITIAL_PASSWORD \
    KODEX_OWNER_USERNAME KODEX_OWNER_EMAIL KODEX_OWNER_INITIAL_PASSWORD || exit 1
fi
if component_selected management; then
  kodex_require_env KODEX_CONTROL_HOST KODEX_GRAFANA_HOST KODEX_HEADLAMP_HOST \
    KODEX_OIDC_CONNECT_ADDRESS KODEX_OIDC_TARGET_PORT \
    KODEX_INGRESS_CLASS KODEX_CLUSTER_ISSUER KODEX_INGRESS_NAMESPACE \
    KODEX_INGRESS_POD_NAME || exit 1
fi
if any_component_selected identity management registry arc secrets platform; then
  kodex_require_env KODEX_REGISTRY_HOST KODEX_PROMOTED_PULL_HOST || exit 1
fi
if component_selected arc; then
  kodex_require_env KODEX_GITHUB_ARC_TOKEN KODEX_GITHUB_OWNER_PAT \
    KODEX_INGRESS_NAMESPACE KODEX_INGRESS_POD_NAME KODEX_INGRESS_SERVICE_NAME || exit 1
fi
if any_component_selected arc platform; then
  kodex_require_env KODEX_GITHUB_OWNER_PAT KODEX_CONTROL_HOST KODEX_OIDC_HOST \
    KODEX_OIDC_CONNECT_ADDRESS KODEX_OIDC_TLS_SERVER_NAME \
    KODEX_OIDC_NAMESPACE KODEX_OIDC_POD_NAME KODEX_OIDC_POD_COMPONENT \
    KODEX_OIDC_TARGET_PORT KODEX_INGRESS_CLASS KODEX_CLUSTER_ISSUER \
    KODEX_INGRESS_NAMESPACE KODEX_INGRESS_POD_NAME || exit 1
fi
if component_selected platform; then
  if [[ "$KODEX_PUBLIC_TLS_MODE" == enabled &&
    -z "${KODEX_PUBLIC_TLS_ALLOWED_IPV4_ADDRESSES:-}" &&
    -z "${KODEX_PUBLIC_TLS_ALLOWED_IPV6_ADDRESSES:-}" ]]; then
    fail 'at least one public TLS allowed address is required in enabled mode'
  fi
fi
if [[ -n "${KODEX_CONTROL_TLS_RECOVERY_HOST:-}" ]]; then
  [[ "$KODEX_CONTROL_TLS_RECOVERY_HOST" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ &&
    "$KODEX_CONTROL_TLS_RECOVERY_HOST" == *.* ]] ||
    fail 'KODEX_CONTROL_TLS_RECOVERY_HOST must be an exact lowercase DNS name'
  [[ "$KODEX_CONTROL_TLS_RECOVERY_HOST" != "$KODEX_CONTROL_HOST" ]] ||
    fail 'KODEX_CONTROL_TLS_RECOVERY_HOST must differ from KODEX_CONTROL_HOST'
fi
if component_selected secrets; then
  [[ -z "${KODEX_OPENAI_AUTH_JSON_B64:-}${KODEX_OPENAI_AUTH_JSON_FILE:-}" ]] ||
    fail 'retired CLI bootstrap is unsupported; configure a model provider API-key file'
  if [[ -n "${KODEX_MODEL_PROVIDER_API_KEY_FILE:-}" ]]; then
    [[ -n "${KODEX_MODEL_PROVIDER_CONFIGURATION_FILE:-}" ]] || fail 'model provider configuration is required for an API-key bootstrap'
  fi
  kodex_require_env KODEX_S3_ENDPOINT KODEX_S3_REGION KODEX_S3_BUCKET \
    KODEX_S3_ACCESS_KEY KODEX_S3_SECRET_KEY || exit 1
fi
if ! component_selected registry && any_component_selected secrets platform &&
  [[ ! -e "$material_directory" ]]; then
  kodex_require_env KODEX_RELEASE_REGISTRY_USERNAME KODEX_RELEASE_REGISTRY_PASSWORD || exit 1
fi
if [[ -n "$expected_workflow_sha" ]] && ! any_component_selected arc platform; then
  fail 'workflow SHA requires ARC or platform'
fi
# Мастер проверяет тот же набор обязательных полей без открытия внешних соединений.
if [[ "$check_configuration" == true ]]; then
  if component_selected host; then
    [[ -n "${KODEX_HOST_OPERATOR_USER:-${SUDO_USER:-}}" ]] || fail 'host operator is required'
  fi
  if component_selected management; then
    kodex_require_env KODEX_PUBLIC_IPV4_CIDR || exit 1
  fi
  if component_selected registry; then
    kodex_require_env KODEX_INGRESS_CLASS KODEX_CLUSTER_ISSUER || exit 1
  fi
  if ! component_selected registry && any_component_selected identity management &&
    [[ ! -e "$material_directory" ]]; then
    kodex_require_env KODEX_RELEASE_REGISTRY_USERNAME KODEX_RELEASE_REGISTRY_PASSWORD || exit 1
  fi
  printf 'Kodex installation configuration checked\n'
  exit 0
fi
if component_selected host; then
  host_operator_user=${KODEX_HOST_OPERATOR_USER:-${SUDO_USER:-}}
  [[ -n "$host_operator_user" ]] ||
    fail 'KODEX_HOST_OPERATOR_USER is required when no sudo operator is available'
  "$repository_root/tools/install/prepare-host.sh" --mode apply \
    --server-public-ip "$KODEX_SERVER_PUBLIC_IP" \
    --server-public-ipv6-address "${KODEX_SERVER_PUBLIC_IPV6_ADDRESS:-}" \
    --operator-user "$host_operator_user"
fi
if any_component_selected arc platform; then
  # На чистом узле Git и gh устанавливает prepare-host.sh.
  unset -v "${!GIT_@}"
  expected_workflow_sha=$(kodex_workflow_revision "$repository_root" "$expected_workflow_sha") ||
    fail 'workflow checkout mismatch'
  GH_TOKEN=$KODEX_GITHUB_OWNER_PAT kodex_workflow_main "$expected_workflow_sha" ||
    fail 'GitHub main revision unavailable or changed'
fi

export KUBECONFIG=$KODEX_KUBECONFIG
export KUBECTL_KUBERC=false KUBERC=off
[[ -f "$KUBECONFIG" && -r "$KUBECONFIG" ]] || fail 'Kubernetes configuration is absent'
installer_temporary_directory=$(mktemp -d)
trap 'rm -rf -- "$installer_temporary_directory"' EXIT
# Дочерние shell/Python/Node helpers получают те же явные flags; исходный
# kubeconfig и выбранный в нём current-context остаются без изменений.
export KODEX_TARGET_KUBECTL=${KODEX_TARGET_KUBECTL:-$(command -v kubectl)}
export KODEX_TARGET_KUBECONFIG=$KODEX_KUBECONFIG
export KODEX_TARGET_CONTEXT=$KODEX_KUBE_CONTEXT
mkdir -m 0700 "$installer_temporary_directory/bin"
cp "$repository_root/tools/install/target_kubectl.py" "$installer_temporary_directory/bin/kubectl"
chmod 0700 "$installer_temporary_directory/bin/kubectl"
export PATH="$installer_temporary_directory/bin:$PATH"
[[ "$(kubectl config current-context)" == "$KODEX_KUBE_CONTEXT" ]] || fail 'Kubernetes context mismatch'
kubectl get --raw=/readyz >/dev/null || fail 'Kubernetes API is unavailable'
if component_selected platform && ! component_selected secrets; then
  kubectl -n "$KODEX_NAMESPACE" get secret/kodex-external-s3 -o json | jq -e '
    ((.data | keys | sort) == (["access-key", "bucket", "endpoint", "region", "secret-key"] | sort)) and
    all(.data[]; type == "string" and length > 0)
  ' >/dev/null || fail 'pre-provisioned kodex-external-s3 Secret is absent or invalid'
  kubectl -n kodex-runtime get secret/kodex-external-s3 -o json | jq -e '
    ((.data | keys | sort) == (["access-key", "secret-key"] | sort)) and
    all(.data[]; type == "string" and length > 0)
  ' >/dev/null || fail 'pre-provisioned runtime S3 credential projection is absent or invalid'
fi

ensure_core_material() {
  if [[ ! -e "$material_directory" ]]; then
    local -a arguments=(
      --output-directory "$material_directory" \
      --release-registry-host "$KODEX_REGISTRY_HOST" \
      --promoted-pull-host "$KODEX_PROMOTED_PULL_HOST"
    )
    if ! component_selected registry; then
      printf '%s' "$KODEX_RELEASE_REGISTRY_USERNAME" \
        >"$installer_temporary_directory/registry-username"
      printf '%s' "$KODEX_RELEASE_REGISTRY_PASSWORD" \
        >"$installer_temporary_directory/registry-password"
      chmod 0600 "$installer_temporary_directory/registry-username" \
        "$installer_temporary_directory/registry-password"
      arguments+=(
        --release-registry-username-file "$installer_temporary_directory/registry-username"
        --release-registry-password-file "$installer_temporary_directory/registry-password"
      )
    fi
    "$repository_root/tools/install/generate-material.sh" "${arguments[@]}"
  fi
  [[ -d "$material_directory/projections" && -d "$material_directory/registry" ]] ||
    fail 'installation material directory is incomplete'
  jq -e --arg host "$KODEX_REGISTRY_HOST" '
    (.auths | keys) == [$host] and (.auths[$host].auth | type == "string" and length > 0)
  ' "$material_directory/registry/release-source/dockerconfig.json" >/dev/null ||
    fail 'installation material targets another release registry'
  "$repository_root/tools/install/reconcile-pull-docker-config.sh" \
    --material-directory "$material_directory" \
    --promoted-pull-host "$KODEX_PROMOTED_PULL_HOST"
  if any_component_selected secrets platform; then
    local reconciliation_result
    reconciliation_result=$("$repository_root/tools/install/reconcile-nats-runtime-users.sh" \
      --material-directory "$material_directory")
    case "$reconciliation_result" in
      changed|unchanged) ;;
      *) fail 'NATS runtime user reconciliation returned an invalid result' ;;
    esac
  fi
  chmod 0700 "$material_directory"
  install -d -m 0700 "$material_directory/inputs" "$material_directory/github"
}

write_env_input() {
  local key=$1 output=$2 value=${!1:-}
  [[ -n "$value" ]] || fail "$key is required"
  printf '%s' "$value" >"$output"
  chmod 0600 "$output"
}

if any_component_selected identity management registry arc secrets platform; then
  ensure_core_material
fi
if any_component_selected secrets platform; then
  "$repository_root/tools/install/materialize-nats-runtime-users.sh" \
    --context "$KODEX_KUBE_CONTEXT" --material-directory "$material_directory" \
    --security-profile protected
fi
if any_component_selected arc platform; then
  write_env_input KODEX_GITHUB_OWNER_PAT "$material_directory/inputs/github-owner-pat"
fi
if component_selected arc; then
  write_env_input KODEX_GITHUB_ARC_TOKEN "$material_directory/inputs/github-arc-token"
fi

provider_auth_file="$material_directory/inputs/model-provider-auth.json"
provider_mode=deferred
if [[ -n "${KODEX_MODEL_PROVIDER_CONFIGURATION_FILE:-}" ]]; then
  python3 "$repository_root/tools/install/model-provider.py" validate --configuration "$KODEX_MODEL_PROVIDER_CONFIGURATION_FILE" >/dev/null || fail 'model provider configuration is invalid'
fi
if component_selected secrets && [[ -n "${KODEX_MODEL_PROVIDER_API_KEY_FILE:-}" ]]; then
  python3 "$repository_root/tools/install/model-provider.py" prepare-auth --configuration "$KODEX_MODEL_PROVIDER_CONFIGURATION_FILE" \
    --api-key-file "$KODEX_MODEL_PROVIDER_API_KEY_FILE" --output "$provider_auth_file" >/dev/null || fail 'model provider bootstrap rejected'
  provider_mode=configured
fi

if component_selected cert-manager; then
  "$repository_root/tools/install/bootstrap-cert-manager.sh" \
    --context "$KODEX_KUBE_CONTEXT" --mode apply \
    --acme-email "$KODEX_ACME_EMAIL" --ingress-class "$KODEX_INGRESS_CLASS" \
    --acme-server "${KODEX_ACME_SERVER:-https://acme-v02.api.letsencrypt.org/directory}"
fi

if component_selected identity || component_selected management; then
  if [[ ! -d "$material_directory/identity" && ! -d "$material_directory/management" ]]; then
    for binding in \
      KODEX_KEYCLOAK_ADMIN_USERNAME:admin-username \
      KODEX_KEYCLOAK_ADMIN_INITIAL_PASSWORD:admin-password \
      KODEX_OWNER_USERNAME:owner-username \
      KODEX_OWNER_EMAIL:owner-email \
      KODEX_OWNER_INITIAL_PASSWORD:owner-password; do
      key=${binding%%:*}; name=${binding#*:}
      write_env_input "$key" "$material_directory/inputs/$name"
    done
    "$repository_root/tools/deploy/generate-identity-material.sh" \
      --material-directory "$material_directory" \
      --admin-username-file "$material_directory/inputs/admin-username" \
      --admin-initial-password-file "$material_directory/inputs/admin-password" \
      --owner-username-file "$material_directory/inputs/owner-username" \
      --owner-email-file "$material_directory/inputs/owner-email" \
      --owner-initial-password-file "$material_directory/inputs/owner-password"
  fi
  [[ -d "$material_directory/identity" && -d "$material_directory/management" ]] ||
    fail 'identity installation material is incomplete'
fi

if component_selected identity; then
  "$repository_root/tools/deploy/materialize-identity-secrets.sh" \
    --context "$KODEX_KUBE_CONTEXT" --material-directory "$material_directory" \
    --management-surfaces "$KODEX_MANAGEMENT_SURFACES"
  "$repository_root/infra/identity/bootstrap.sh" --context "$KODEX_KUBE_CONTEXT" \
    --mode apply --oidc-host "$KODEX_OIDC_HOST" \
    --ingress-class "$KODEX_INGRESS_CLASS" --cluster-issuer "$KODEX_CLUSTER_ISSUER" \
    --ingress-namespace "$KODEX_INGRESS_NAMESPACE" --ingress-pod-name "$KODEX_INGRESS_POD_NAME"
  keycloak_arguments=(
    --context "$KODEX_KUBE_CONTEXT"
    --management-surfaces "$KODEX_MANAGEMENT_SURFACES"
    --public-origin "https://$KODEX_CONTROL_HOST"
    --grafana-origin "https://$KODEX_GRAFANA_HOST"
    --headlamp-origin "https://$KODEX_HEADLAMP_HOST"
  )
  if [[ -n "${KODEX_KEYCLOAK_SMTP_CONFIG_FILE:-}" ]]; then
    [[ "$KODEX_KEYCLOAK_SMTP_CONFIG_FILE" == /* &&
      -f "$KODEX_KEYCLOAK_SMTP_CONFIG_FILE" &&
      ! -L "$KODEX_KEYCLOAK_SMTP_CONFIG_FILE" ]] ||
      fail 'KODEX_KEYCLOAK_SMTP_CONFIG_FILE is invalid'
    keycloak_arguments+=(--smtp-config-file "$KODEX_KEYCLOAK_SMTP_CONFIG_FILE")
  fi
  "$repository_root/tools/deploy/configure-keycloak.sh" \
    --mode apply "${keycloak_arguments[@]}"
  "$repository_root/tools/deploy/configure-keycloak.sh" \
    --mode readback "${keycloak_arguments[@]}"
fi

if component_selected trust; then
  "$repository_root/infra/service-infrastructure/bootstrap.sh" \
    --context "$KODEX_KUBE_CONTEXT" --mode apply-controllers
  "$repository_root/infra/service-infrastructure/bootstrap.sh" \
    --context "$KODEX_KUBE_CONTEXT" --mode readback
fi

# Выполняет выбранную фазу management bootstrap с прежними общими аргументами.
# Вызывающие ветви сохраняют проверки, порядок фаз и обработку отказа; значения
# передаются буквально, без изменения переменных или чтения env-файлов.
bootstrap_management_surfaces() {
  "$repository_root/infra/management-surfaces/bootstrap.sh" \
    --context "$KODEX_KUBE_CONTEXT" --mode "$1" \
    --management-surfaces "$KODEX_MANAGEMENT_SURFACES" \
    --oidc-issuer "https://$KODEX_OIDC_HOST/realms/kodex" \
    --oidc-connect-address "$KODEX_OIDC_CONNECT_ADDRESS" \
    --oidc-target-port "$KODEX_OIDC_TARGET_PORT" \
    --control-center-host "$KODEX_CONTROL_HOST" --grafana-host "$KODEX_GRAFANA_HOST" \
    --headlamp-host "$KODEX_HEADLAMP_HOST" \
    --ingress-class "$KODEX_INGRESS_CLASS" --cluster-issuer "$KODEX_CLUSTER_ISSUER" \
    --ingress-namespace "$KODEX_INGRESS_NAMESPACE" --ingress-pod-name "$KODEX_INGRESS_POD_NAME" \
    --kubernetes-api-service-cidr "$api_service_ip/32" \
    --kubernetes-api-endpoint-cidrs "$api_endpoint_cidrs" \
    --kubernetes-api-endpoint-ports "$api_endpoint_ports"
}

if component_selected management; then
  kodex_require_env KODEX_PUBLIC_IPV4_CIDR || exit 1
  api_service_ip=$(kubectl -n default get service kubernetes -o json | jq -er '.spec.clusterIP')
  api_endpoint_cidrs=$(kubectl -n default get endpoints kubernetes -o json | jq -er '
    [.subsets[]?.addresses[]?.ip | . + "/32"] | unique | sort | select(length > 0) | join(",")
  ')
  api_endpoint_ports=$(kubectl -n default get endpoints kubernetes -o json | jq -er '
    [.subsets[]?.ports[]?.port | tostring] | unique | sort | select(length > 0) | join(",")
  ')
  bootstrap_management_surfaces apply-monitoring
  bootstrap_management_surfaces apply-surfaces
fi

registry_docker_config="$material_directory/github/release-registry-dockerconfig.json"
if any_component_selected arc platform; then
  install -m 0600 "$material_directory/registry/release-source/dockerconfig.json" \
    "$registry_docker_config"
fi
if component_selected registry; then
  kubectl create namespace kodex-infra --dry-run=client -o yaml |
    kubectl apply --server-side --field-manager=kodex-install -f - >/dev/null
  "$repository_root/infra/bootstrap-registry/bootstrap.sh" \
    --context "$KODEX_KUBE_CONTEXT" --mode apply \
    --registry-host "$KODEX_REGISTRY_HOST" --ingress-class "$KODEX_INGRESS_CLASS" \
    --cluster-issuer "$KODEX_CLUSTER_ISSUER" \
    --username-file "$material_directory/registry/release-source/username" \
    --password-file "$material_directory/registry/release-source/password" \
    --docker-config-output "$registry_docker_config"
  chmod 0600 "$registry_docker_config"
  "$repository_root/infra/bootstrap-registry/bootstrap.sh" \
    --context "$KODEX_KUBE_CONTEXT" --mode readback \
    --registry-host "$KODEX_REGISTRY_HOST" --ingress-class "$KODEX_INGRESS_CLASS" \
    --cluster-issuer "$KODEX_CLUSTER_ISSUER" \
    --username-file "$material_directory/registry/release-source/username" \
    --password-file "$material_directory/registry/release-source/password"
  if [[ "$KODEX_INSTALL_MODE" == bare-metal ]]; then
    "$repository_root/tools/install/configure-node-registry.sh" --mode apply \
      --registry-host "$KODEX_REGISTRY_HOST" \
      --username-file "$material_directory/registry/release-source/username" \
      --password-file "$material_directory/registry/release-source/password" \
      --promoted-pull-host "$KODEX_PROMOTED_PULL_HOST" \
      --promoted-pull-username-file "$material_directory/registry/pull/username" \
      --promoted-pull-password-file "$material_directory/registry/pull/password"
  fi
fi

if component_selected secrets; then
  provider_arguments=(--provider-mode "$provider_mode")
  [[ "$provider_mode" == deferred ]] || provider_arguments+=(--provider-auth-file "$provider_auth_file")
  "$repository_root/tools/install/materialize-secrets.sh" \
    --context "$KODEX_KUBE_CONTEXT" --material-directory "$material_directory" \
    --oidc-ca-file /etc/ssl/certs/ca-certificates.crt "${provider_arguments[@]}"

  if [[ -n "${KODEX_SENTRY_DSN:-}" ]]; then
    write_env_input KODEX_SENTRY_DSN "$installer_temporary_directory/sentry-dsn"
    for sentry_secret in kodex-sentry internal-rpc-authority-sentry; do
      kubectl -n kodex-system create secret generic "$sentry_secret" \
        --from-file="dsn=$installer_temporary_directory/sentry-dsn" --dry-run=client -o yaml |
        kubectl apply --server-side --force-conflicts \
          --field-manager=kodex-install -f - >/dev/null
    done
  fi
  for input in ENDPOINT REGION BUCKET ACCESS_KEY SECRET_KEY; do
    write_env_input "KODEX_S3_$input" "$installer_temporary_directory/s3-$input"
  done
  kubectl -n kodex-system create secret generic kodex-external-s3 \
    --from-file=endpoint="$installer_temporary_directory/s3-ENDPOINT" \
    --from-file=region="$installer_temporary_directory/s3-REGION" \
    --from-file=bucket="$installer_temporary_directory/s3-BUCKET" \
    --from-file=access-key="$installer_temporary_directory/s3-ACCESS_KEY" \
    --from-file=secret-key="$installer_temporary_directory/s3-SECRET_KEY" \
    --dry-run=client -o yaml |
    kubectl apply --server-side --force-conflicts \
      --field-manager=kodex-install -f - >/dev/null
  kubectl -n kodex-runtime create secret generic kodex-external-s3 \
    --from-file=access-key="$installer_temporary_directory/s3-ACCESS_KEY" \
    --from-file=secret-key="$installer_temporary_directory/s3-SECRET_KEY" \
    --dry-run=client -o yaml |
    kubectl apply --server-side --force-conflicts \
      --field-manager=kodex-install -f - >/dev/null
fi

workflow_sha_file="$installer_temporary_directory/workflow-sha"
owner_actor_id_file="$material_directory/github/owner-actor-id"
if any_component_selected arc platform; then
  kodex_workflow_revision "$repository_root" "$expected_workflow_sha" >/dev/null || fail 'workflow checkout mismatch'
  printf '%s' "$expected_workflow_sha" >"$workflow_sha_file"
  chmod 0600 "$workflow_sha_file"
  install -m 0600 "$workflow_sha_file" "$material_directory/github/workflow-sha"
  [[ -s "$registry_docker_config" ]] || fail 'release registry Docker configuration is absent'
  "$repository_root/tools/install/configure-github.sh" \
    --context "$KODEX_KUBE_CONTEXT" --mode apply \
    --expected-workflow-sha "$expected_workflow_sha" \
    --owner-pat-file "$material_directory/inputs/github-owner-pat" \
    --workflow-sha-file "$workflow_sha_file" \
    --registry-docker-config-file "$registry_docker_config" \
    --owner-actor-id-file "$owner_actor_id_file"
  "$repository_root/tools/install/configure-github.sh" \
    --context "$KODEX_KUBE_CONTEXT" --mode readback \
    --expected-workflow-sha "$expected_workflow_sha" \
    --owner-pat-file "$material_directory/inputs/github-owner-pat" \
    --workflow-sha-file "$workflow_sha_file" \
    --registry-docker-config-file "$registry_docker_config" \
    --owner-actor-id-file "$owner_actor_id_file"
fi

if component_selected arc; then
  kodex_workflow_revision "$repository_root" "$expected_workflow_sha" >/dev/null || fail 'workflow checkout mismatch'
  GH_TOKEN=$KODEX_GITHUB_OWNER_PAT kodex_workflow_main "$expected_workflow_sha" ||
    fail 'GitHub main revision unavailable or changed'
  "$repository_root/infra/arc/bootstrap.sh" --context "$KODEX_KUBE_CONTEXT" \
    --mode apply --github-pat-file "$material_directory/inputs/github-arc-token" \
    --registry-namespace kodex-infra --release-registry-host "$KODEX_REGISTRY_HOST" \
    --ingress-namespace "$KODEX_INGRESS_NAMESPACE" \
    --ingress-pod-name "$KODEX_INGRESS_POD_NAME" \
    --ingress-service-name "$KODEX_INGRESS_SERVICE_NAME" \
    --workflow-sha-file "$workflow_sha_file" \
    --build-owner-actor-id-file "$owner_actor_id_file" \
    --deploy-owner-actor-id-file "$owner_actor_id_file"
fi

if component_selected platform; then
  "$repository_root/tools/install/verify-oidc-target.sh" \
    --context "$KODEX_KUBE_CONTEXT" --namespace "$KODEX_OIDC_NAMESPACE" \
    --pod-name "$KODEX_OIDC_POD_NAME" \
    --pod-component "$KODEX_OIDC_POD_COMPONENT" \
    --target-port "$KODEX_OIDC_TARGET_PORT"
  provider_render_arguments=()
  if [[ -n "${KODEX_MODEL_PROVIDER_CONFIGURATION_FILE:-}" ]]; then
    provider_render_arguments+=(--model-provider-configuration "$KODEX_MODEL_PROVIDER_CONFIGURATION_FILE")
    [[ -z "${KODEX_MODEL_PROVIDER_DEFAULT_MODEL:-}" ]] || provider_render_arguments+=(--model-provider-default-model "$KODEX_MODEL_PROVIDER_DEFAULT_MODEL")
  fi
  "$repository_root/tools/install/release-platform.sh" --context "$KODEX_KUBE_CONTEXT" \
    --expected-workflow-sha "$expected_workflow_sha" \
    --owner-pat-file "$material_directory/inputs/github-owner-pat" \
    --workflow-sha-file "$workflow_sha_file" --profile web-only \
    --public-tls-mode "$KODEX_PUBLIC_TLS_MODE" "${provider_render_arguments[@]}"
fi

if component_selected management; then
  bootstrap_management_surfaces readback
fi

if any_component_selected arc platform; then
  kodex_workflow_revision "$repository_root" "$expected_workflow_sha" >/dev/null || fail 'workflow checkout mismatch'
fi
printf 'Kodex installation completed: mode=%s components=%s\n' \
  "$KODEX_INSTALL_MODE" "$components"
