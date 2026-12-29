#!/usr/bin/env bash
set -euo pipefail

fail() { printf 'Management surfaces bootstrap failed: %s\n' "$*" >&2; exit 1; }
usage() {
  printf '%s\n' \
    "Usage: $0 --context <exact-context> --mode preflight|apply-monitoring|apply-surfaces|readback|reconcile" \
    '  [--management-surfaces all|control-center-grafana|control-center]' \
    '  [--kubeconfig <absolute-path> --monitoring-scope cluster|kodex]' \
    '  [--expected-cluster-uid <uid> --expected-observability-uid <uid> --expected-system-uid <uid>]' \
    '  [--monitoring-render-file <new-absolute-private-file> (preflight only)]' \
    '  --oidc-issuer <https-url> --oidc-connect-address <service.namespace.svc.cluster.local:port>' \
    '  --oidc-target-port <port> [--oidc-ca-file <absolute-path>] --control-center-host <dns> --grafana-host <dns>' \
    '  --headlamp-host <dns>' \
    '  --ingress-class <name> --cluster-issuer <name> --ingress-namespace <name>' \
    '  --ingress-pod-name <label> --kubernetes-api-service-cidr <host-cidr>' \
    '  --kubernetes-api-endpoint-cidrs <host-cidr[,host-cidr...]>' \
    '  --kubernetes-api-endpoint-ports <port[,port...]>' >&2
}

context=""
kubeconfig=""
monitoring_scope=cluster
expected_cluster_uid=""
expected_observability_uid=""
expected_system_uid=""
monitoring_render_file=""
mode=""
management_surfaces=all
oidc_issuer=""
oidc_connect_address=""
oidc_target_port=""
oidc_ca_file=""
control_center_host=""
grafana_host=""
headlamp_host=""
ingress_class=""
cluster_issuer=""
ingress_namespace=""
ingress_pod_name=""
kubernetes_api_service_cidr=""
kubernetes_api_endpoint_cidrs=""
kubernetes_api_endpoint_ports=""
while (($# > 0)); do
  case "$1" in
    --context) context="${2:-}"; shift 2 ;;
    --kubeconfig) kubeconfig="${2:-}"; shift 2 ;;
    --monitoring-scope) monitoring_scope="${2:-}"; shift 2 ;;
    --expected-cluster-uid) expected_cluster_uid="${2:-}"; shift 2 ;;
    --expected-observability-uid) expected_observability_uid="${2:-}"; shift 2 ;;
    --expected-system-uid) expected_system_uid="${2:-}"; shift 2 ;;
    --monitoring-render-file) monitoring_render_file="${2:-}"; shift 2 ;;
    --mode) mode="${2:-}"; shift 2 ;;
    --management-surfaces) management_surfaces="${2:-}"; shift 2 ;;
    --oidc-issuer) oidc_issuer="${2:-}"; shift 2 ;;
    --oidc-connect-address) oidc_connect_address="${2:-}"; shift 2 ;;
    --oidc-target-port) oidc_target_port="${2:-}"; shift 2 ;;
    --oidc-ca-file) oidc_ca_file="${2:-}"; shift 2 ;;
    --control-center-host) control_center_host="${2:-}"; shift 2 ;;
    --grafana-host) grafana_host="${2:-}"; shift 2 ;;
    --headlamp-host) headlamp_host="${2:-}"; shift 2 ;;
    --ingress-class) ingress_class="${2:-}"; shift 2 ;;
    --cluster-issuer) cluster_issuer="${2:-}"; shift 2 ;;
    --ingress-namespace) ingress_namespace="${2:-}"; shift 2 ;;
    --ingress-pod-name) ingress_pod_name="${2:-}"; shift 2 ;;
    --kubernetes-api-service-cidr) kubernetes_api_service_cidr="${2:-}"; shift 2 ;;
    --kubernetes-api-endpoint-cidrs) kubernetes_api_endpoint_cidrs="${2:-}"; shift 2 ;;
    --kubernetes-api-endpoint-ports) kubernetes_api_endpoint_ports="${2:-}"; shift 2 ;;
    --help) usage; exit 0 ;;
    *) usage; fail "unsupported argument: $1" ;;
  esac
done

[[ -n "$context" ]] || fail 'exact context is required'
# shellcheck source=../../tools/install/load-env.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/../../tools/install/load-env.sh"
kodex_helm_target "$context"
case "$monitoring_scope" in cluster|kodex) ;; *) fail 'monitoring scope is invalid' ;; esac
if [[ -n "$kubeconfig" ]]; then
  [[ "$kubeconfig" == /* && -f "$kubeconfig" ]] || fail 'absolute kubeconfig is required'
  # Каждый вызов адресует выбранный контекст, не изменяя host defaults.
  kubectl() { command kubectl --kubeconfig "$kubeconfig" --context "$context" "$@"; }
  helm() { command helm --kubeconfig "$kubeconfig" --kube-context "$context" "$@"; }
fi
if [[ "$monitoring_scope" == kodex ]]; then
  [[ -n "$kubeconfig" && "$management_surfaces" == control-center-grafana ]] ||
    fail 'Kodex monitoring requires explicit kubeconfig and control-center-grafana surfaces'
  for uid in "$expected_cluster_uid" "$expected_observability_uid" "$expected_system_uid"; do
    [[ "$uid" =~ ^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$ ]] ||
      fail 'expected namespace UID is required for Kodex monitoring'
  done
  [[ "$(kubectl get namespace kube-system -o jsonpath='{.metadata.uid}')" == "$expected_cluster_uid" &&
     "$(kubectl get namespace observability -o jsonpath='{.metadata.uid}')" == "$expected_observability_uid" &&
     "$(kubectl get namespace kodex-system -o jsonpath='{.metadata.uid}')" == "$expected_system_uid" ]] ||
    fail 'Kodex monitoring target UID mismatch'
  # Существующие общие CRD только читаются: chart не устанавливает их повторно.
  kubectl get crd prometheuses.monitoring.coreos.com alertmanagers.monitoring.coreos.com \
    servicemonitors.monitoring.coreos.com >/dev/null || fail 'monitoring CRDs must already exist'
fi
case "$mode" in preflight|apply-monitoring|apply-surfaces|readback|reconcile) ;; *) fail 'mode is invalid' ;; esac
if [[ -n "$monitoring_render_file" ]]; then
  [[ "$mode" == preflight && "$monitoring_scope" == kodex && "$monitoring_render_file" == /* ]] ||
    fail 'monitoring render output requires scoped preflight and absolute path'
fi
case "$management_surfaces" in all|control-center-grafana|control-center) ;; *) fail 'management surfaces are invalid' ;; esac
include_grafana=false
include_headlamp=false
[[ "$management_surfaces" == control-center ]] || include_grafana=true
[[ "$management_surfaces" == all ]] && include_headlamp=true
[[ "$oidc_issuer" =~ ^https://[a-zA-Z0-9._:-]+/realms/[a-zA-Z0-9._-]+$ ]] || fail 'OIDC issuer is invalid'
[[ "$oidc_connect_address" =~ ^([a-z0-9]([a-z0-9-]*[a-z0-9])?)\.([a-z0-9]([a-z0-9-]*[a-z0-9])?)\.svc\.cluster\.local:([1-9][0-9]{0,4})$ ]] ||
  fail 'OIDC connect address must identify an exact in-cluster Service'
oidc_service_name=${BASH_REMATCH[1]}
oidc_service_namespace=${BASH_REMATCH[3]}
oidc_service_port=${BASH_REMATCH[5]}
((10#$oidc_service_port <= 65535)) || fail 'OIDC connect Service port is invalid'
if [[ ! "$oidc_target_port" =~ ^[1-9][0-9]{0,4}$ ]] || ((10#$oidc_target_port > 65535)); then
  fail 'OIDC target port is invalid'
fi
if [[ -n "$oidc_ca_file" ]]; then
  [[ "$oidc_ca_file" == /* && -f "$oidc_ca_file" && ! -L "$oidc_ca_file" ]] ||
    fail 'OIDC CA file must be an absolute regular file'
  openssl x509 -in "$oidc_ca_file" -noout -checkend 3600 >/dev/null ||
    fail 'OIDC CA certificate is invalid or expires too soon'
fi
for host in "$control_center_host" "$grafana_host" "$headlamp_host"; do
  [[ "$host" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ && "$host" == *.* ]] || fail 'surface host is invalid'
done
oidc_origin=${oidc_issuer%/realms/*}
oidc_host=${oidc_origin#https://}
host_count=$(printf '%s\n' "$oidc_host" "$control_center_host" "$grafana_host" "$headlamp_host" |
  sort -u | wc -l)
[[ "$host_count" -eq 4 ]] || fail 'OIDC and management hosts must be unique'
for value in "$ingress_class" "$cluster_issuer" "$ingress_namespace" "$ingress_pod_name"; do
  [[ "$value" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ ]] || fail 'deployment selector is invalid'
done
for command_name in go helm jq kubectl openssl sha256sum yq; do
  command -v "$command_name" >/dev/null 2>&1 || fail "$command_name is required"
done
if [[ -z "$kubeconfig" ]]; then
  [[ "$(kubectl config current-context)" == "$context" ]] || fail 'current Kubernetes context mismatch'
fi

script_directory=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
repository_root=$(cd -- "$script_directory/../.." && pwd -P)
validator="$repository_root/tools/release/validate-host-cidr.go"
go run "$validator" "$kubernetes_api_service_cidr" >/dev/null || fail 'Kubernetes API Service CIDR is invalid'
oidc_connect_ip=$(kubectl -n "$oidc_service_namespace" get service "$oidc_service_name" -o json | jq -er \
  --argjson service_port "$oidc_service_port" '
    select(.spec.clusterIP != null and .spec.clusterIP != "None") |
    select(any(.spec.ports[]; .port == $service_port)) |
    .spec.clusterIP
  ') || fail 'OIDC connect Service or port is unavailable'
go run "$validator" "$oidc_connect_ip/32" >/dev/null || fail 'OIDC connect Service does not have an IPv4 ClusterIP'
IFS=',' read -r -a api_endpoint_cidrs <<<"$kubernetes_api_endpoint_cidrs"
IFS=',' read -r -a api_endpoint_ports <<<"$kubernetes_api_endpoint_ports"
((${#api_endpoint_cidrs[@]} >= 1 && ${#api_endpoint_cidrs[@]} <= 16)) || fail 'Kubernetes API endpoint CIDR count is invalid'
((${#api_endpoint_ports[@]} >= 1 && ${#api_endpoint_ports[@]} <= 8)) || fail 'Kubernetes API endpoint port count is invalid'
for cidr in "${api_endpoint_cidrs[@]}"; do go run "$validator" "$cidr" >/dev/null || fail 'Kubernetes API endpoint CIDR is invalid'; done
for port in "${api_endpoint_ports[@]}"; do
  if [[ ! "$port" =~ ^[1-9][0-9]{0,4}$ ]] || ((10#$port > 65535)); then
    fail 'Kubernetes API endpoint port is invalid'
  fi
done

lock_file="$script_directory/charts.lock.json"
jq -e '
  .schemaVersion == 1 and (.charts | length) == 3 and
  ([.charts[].name] | unique | length) == 3 and
  all(.charts[];
    (.name | test("^[a-z0-9-]+$")) and (.chart | test("^[a-z0-9-]+$")) and
    (.version | test("^[0-9]+\\.[0-9]+\\.[0-9]+$")) and (.sha256 | test("^[a-f0-9]{64}$")))
' "$lock_file" >/dev/null || fail 'management chart lock is invalid'

temporary_directory=$(mktemp -d)
trap 'rm -rf -- "$temporary_directory"' EXIT
download_chart() {
  local name=$1 chart repository version expected_sha directory archive
  chart=$(jq -er --arg name "$name" '.charts[] | select(.name == $name) | .chart' "$lock_file")
  repository=$(jq -er --arg name "$name" '.charts[] | select(.name == $name) | .repository' "$lock_file")
  version=$(jq -er --arg name "$name" '.charts[] | select(.name == $name) | .version' "$lock_file")
  expected_sha=$(jq -er --arg name "$name" '.charts[] | select(.name == $name) | .sha256' "$lock_file")
  directory="$temporary_directory/charts/$name"
  mkdir -p "$directory"
  helm pull "$chart" --repo "$repository" --version "$version" --destination "$directory" >/dev/null
  archive=$(find "$directory" -maxdepth 1 -type f -name '*.tgz' -print -quit)
  [[ -n "$archive" ]] || fail "chart archive is absent: $name"
  printf '%s  %s\n' "$expected_sha" "$archive" | sha256sum --check --status || fail "chart digest mismatch: $name"
  printf '%s\n' "$archive"
}

recover_interrupted_helm_release() {
  local release=$1 namespace=$2 phase=${3:-recover} status rollback_revision
  status=$(kodex_helm_status "$release" "$namespace") || fail "Helm release history is unreadable: $release"
  case "$status" in
    pending-upgrade|pending-rollback)
      [[ "$release" != kodex-monitoring || "$monitoring_scope" != kodex ]] ||
        fail 'scoped monitoring requires explicit compatible recovery, not Helm history rollback'
      [[ "$release" != oauth2-control-center ]] ||
        fail 'proxy session backend requires explicit compatible recovery, not Helm history rollback'
      [[ "$phase" != inspect ]] || return 0
      rollback_revision=$(helm history "$release" --namespace "$namespace" --max 20 -o json |
        jq -er '
          [.[] | select(.status == "deployed" or .status == "superseded")] |
          sort_by(.revision | tonumber) | last | .revision | tostring
        ') || fail "safe Helm rollback revision is absent: $release"
      helm rollback "$release" "$rollback_revision" --namespace "$namespace" \
        --wait --timeout 10m >/dev/null || fail "Helm rollback failed: $release"
      ;;
    absent|deployed|failed|uninstalled) ;;
    *) fail "Helm release requires explicit recovery: $release" ;;
  esac
}

oauth2_chart=$(download_chart oauth2-proxy)
monitoring_chart=""
headlamp_chart=""
[[ "$include_grafana" == false ]] || monitoring_chart=$(download_chart kube-prometheus-stack)
[[ "$include_headlamp" == false ]] || headlamp_chart=$(download_chart headlamp)

routes="$temporary_directory/routes.yaml"
OIDC_TARGET_PORT="$oidc_target_port" INGRESS_CLASS="$ingress_class" CLUSTER_ISSUER="$cluster_issuer" \
INGRESS_NAMESPACE="$ingress_namespace" INGRESS_POD_NAME="$ingress_pod_name" \
GRAFANA_HOST="$grafana_host" HEADLAMP_HOST="$headlamp_host" \
KUBERNETES_API_SERVICE_CIDR="$kubernetes_api_service_cidr" yq '
  (.. | select(tag == "!!str")) |= (
    sub("__KODEX_OIDC_TARGET_PORT__"; strenv(OIDC_TARGET_PORT)) |
    sub("__KODEX_INGRESS_CLASS__"; strenv(INGRESS_CLASS)) |
    sub("__KODEX_CLUSTER_ISSUER__"; strenv(CLUSTER_ISSUER)) |
    sub("__KODEX_INGRESS_NAMESPACE__"; strenv(INGRESS_NAMESPACE)) |
    sub("__KODEX_INGRESS_POD_NAME__"; strenv(INGRESS_POD_NAME)) |
    sub("__KODEX_GRAFANA_HOST__"; strenv(GRAFANA_HOST)) |
    sub("__KODEX_HEADLAMP_HOST__"; strenv(HEADLAMP_HOST)) |
    sub("__KODEX_KUBERNETES_API_SERVICE_CIDR__"; strenv(KUBERNETES_API_SERVICE_CIDR))
  )
' "$script_directory/routes.yaml" >"$routes"
if [[ "$include_headlamp" == false ]]; then
  yq -i '
    select(.metadata.namespace != "platform-admin") |
    with(select(.kind == "NetworkPolicy" and .metadata.name == "sso-oauth2-proxy-ingress");
      .spec.ingress[0].from = [.spec.ingress[0].from[] |
        select(.namespaceSelector.matchLabels."kubernetes.io/metadata.name" != "platform-admin")])
  ' "$routes"
fi
if [[ "$include_grafana" == false ]]; then
  yq -i '
    select(.metadata.namespace != "observability") |
    with(select(.kind == "NetworkPolicy" and .metadata.name == "sso-oauth2-proxy-ingress");
      .spec.ingress[0].from = [.spec.ingress[0].from[] |
        select(.namespaceSelector.matchLabels."kubernetes.io/metadata.name" != "observability")])
  ' "$routes"
fi
OIDC_TARGET_PORT="$oidc_target_port" yq -i '
  with(select(.kind == "NetworkPolicy" and
    ((.metadata.name | test("^oauth2-.+-exact-paths$")) or
      .metadata.name == "sso-oauth2-proxy-ingress"));
    (.spec.egress[]?.ports[]? | select(.port == strenv(OIDC_TARGET_PORT)).port) =
      (strenv(OIDC_TARGET_PORT) | tonumber) |
    (.spec.ingress[]?.ports[]? | select(.port == strenv(OIDC_TARGET_PORT)).port) =
      (strenv(OIDC_TARGET_PORT) | tonumber))
' "$routes"
endpoint_destinations=$(printf '%s\n' "${api_endpoint_cidrs[@]}" | jq -Rsc 'split("\n") | map(select(length > 0) | {ipBlock:{cidr:.}})')
endpoint_ports=$(printf '%s\n' "${api_endpoint_ports[@]}" | jq -Rsc 'split("\n") | map(select(length > 0) | {protocol:"TCP",port:tonumber})')
endpoint_rule=$(jq -cn --argjson to "$endpoint_destinations" --argjson ports "$endpoint_ports" '{to:$to,ports:$ports}')
if [[ "$include_headlamp" == true ]]; then
  KUBERNETES_API_ENDPOINT_RULE="$endpoint_rule" yq -i '
    with(select(.kind == "NetworkPolicy" and
      .metadata.namespace == "platform-admin" and .metadata.name == "headlamp-exact-paths");
      .spec.egress += [(strenv(KUBERNETES_API_ENDPOINT_RULE) | from_json)])
  ' "$routes"
fi
! grep -Eq '__KODEX_[A-Z0-9_]+__' "$routes" || fail 'management route render contains placeholders'
kubectl apply --dry-run=client --validate=false -f "$routes" >/dev/null

render_monitoring_values="$temporary_directory/monitoring-values.yaml"
monitoring_render_args=()
if [[ "$include_grafana" == true ]]; then
  grafana_post_logout_redirect=$(jq -rn --arg url "https://$grafana_host/" '$url | @uri')
  grafana_provider_logout="$oidc_issuer/protocol/openid-connect/logout?id_token_hint={id_token}&post_logout_redirect_uri=$grafana_post_logout_redirect"
  grafana_provider_logout_redirect=$(jq -rn --arg url "$grafana_provider_logout" '$url | @uri')
  grafana_signout_redirect="https://$grafana_host/oauth2/sign_out?rd=$grafana_provider_logout_redirect"
  GRAFANA_ORIGIN="https://$grafana_host" \
  GRAFANA_SIGNOUT_REDIRECT_URL="$grafana_signout_redirect" yq '
    (.. | select(tag == "!!str")) |= (
      sub("__KODEX_GRAFANA_ORIGIN__"; strenv(GRAFANA_ORIGIN)) |
      sub("__KODEX_GRAFANA_SIGNOUT_REDIRECT_URL__"; strenv(GRAFANA_SIGNOUT_REDIRECT_URL))
    )
  ' "$script_directory/kube-prometheus-stack-values.yaml" >"$render_monitoring_values"
  if [[ "$monitoring_scope" == kodex ]]; then
    python3 "$script_directory/scoped-monitoring.py" values <"$render_monitoring_values" \
      >"$render_monitoring_values.scoped"
    mv "$render_monitoring_values.scoped" "$render_monitoring_values"
    monitoring_renderer="$script_directory/scoped-monitoring.py"
    case "$(helm version --short)" in
      v4.*)
        # Helm 4 использует plugin API; каталог существует только до завершения команды.
        export HELM_PLUGINS="$temporary_directory/plugins"
        mkdir -p "$HELM_PLUGINS/kodex-scoped-monitoring"
        SCOPED_RENDERER="$monitoring_renderer" python3 - <<'PY' >"$HELM_PLUGINS/kodex-scoped-monitoring/plugin.yaml"
import os
import yaml
yaml.safe_dump({'name': 'kodex-scoped-monitoring', 'version': '1.0.0',
                'type': 'postrenderer/v1', 'apiVersion': 'v1', 'runtime': 'subprocess',
                'runtimeConfig': {'platformCommand': [{'command': os.environ['SCOPED_RENDERER']}]}},
               __import__('sys').stdout)
PY
        monitoring_renderer=kodex-scoped-monitoring
        ;;
      v3.*) ;;
      *) fail 'unsupported Helm postrenderer version' ;;
    esac
    monitoring_render_args=(--skip-crds --post-renderer "$monitoring_renderer"
      --post-renderer-args postrender
      --post-renderer-args "--api-service-cidr=$kubernetes_api_service_cidr"
      --post-renderer-args "--api-endpoint-cidrs=$kubernetes_api_endpoint_cidrs"
      --post-renderer-args "--api-endpoint-ports=$kubernetes_api_endpoint_ports")
  fi
fi

render_oauth_values() {
  local surface=$1 host=$2 role=$3 issuer=$4 output=$5
  local cookie_name="_kodex_${surface//-/_}_oauth2" tls_secret
  case "$surface" in
    control-center) tls_secret=staff-control-center-public-tls ;;
    grafana) tls_secret=kodex-grafana-public-tls ;;
    headlamp) tls_secret=kodex-headlamp-public-tls ;;
    *) fail 'unsupported OAuth2 surface' ;;
  esac
  OAUTH2_SECRET="oauth2-$surface" OAUTH2_COOKIE_NAME="$cookie_name" OIDC_ISSUER="$issuer" \
  OIDC_CONNECT_IP="$oidc_connect_ip" OIDC_HOST="$oidc_host" \
  SURFACE_HOST="$host" SURFACE_ORIGIN="https://$host" ALLOWED_ROLE="$role" \
  INGRESS_CLASS="$ingress_class" SURFACE_TLS_SECRET="$tls_secret" yq '
    .fullnameOverride = strenv(OAUTH2_SECRET) |
    (.. | select(tag == "!!str")) |= (
      sub("__KODEX_OAUTH2_SECRET__"; strenv(OAUTH2_SECRET)) |
      sub("__KODEX_OAUTH2_COOKIE_NAME__"; strenv(OAUTH2_COOKIE_NAME)) |
      sub("__KODEX_OIDC_ISSUER__"; strenv(OIDC_ISSUER)) |
      sub("__KODEX_OIDC_CONNECT_IP__"; strenv(OIDC_CONNECT_IP)) |
      sub("__KODEX_OIDC_HOST__"; strenv(OIDC_HOST)) |
      sub("__KODEX_SURFACE_HOST__"; strenv(SURFACE_HOST)) |
      sub("__KODEX_SURFACE_ORIGIN__"; strenv(SURFACE_ORIGIN)) |
      sub("__KODEX_ALLOWED_ROLE__"; strenv(ALLOWED_ROLE)) |
      sub("__KODEX_INGRESS_CLASS__"; strenv(INGRESS_CLASS)) |
      sub("__KODEX_SURFACE_TLS_SECRET__"; strenv(SURFACE_TLS_SECRET))
    )
  ' "$script_directory/oauth2-proxy-values.yaml" >"$output"
  if [[ "$surface" == control-center ]]; then
    yq eval-all 'select(fileIndex == 0) * select(fileIndex == 1)' \
      "$output" "$script_directory/control-center-session-store-values.yaml" >"$output.session"
    mv "$output.session" "$output"
  fi
  if [[ -n "$oidc_ca_file" ]]; then
    yq -i '
      .extraArgs."provider-ca-file" = "/oidc-provider-ca/ca.crt" |
      .extraArgs."use-system-trust-store" = "true" |
      .extraVolumes = ((.extraVolumes // []) + [{
        "name": "oidc-provider-ca",
        "configMap": {
          "name": "oauth2-oidc-provider-ca",
          "items": [{"key": "ca.crt", "path": "ca.crt"}]
        }
      }]) |
      .extraVolumeMounts = ((.extraVolumeMounts // []) + [{
        "name": "oidc-provider-ca",
        "mountPath": "/oidc-provider-ca",
        "readOnly": true
      }])
    ' "$output"
  fi
  if [[ "$surface" == control-center ]]; then
    yq -i '
      .extraArgs = ([.extraArgs | to_entries[] | "--" + .key + "=" + (.value | tostring)] + [
        "--allowed-role=kodex-login"
      ])
    ' "$output"
  elif [[ "$surface" == grafana ]]; then
    OIDC_HOST="$oidc_host" yq -i '
      .extraArgs = ([.extraArgs | to_entries[] |
        select(.key != "allowed-role") |
        "--" + .key + "=" + (.value | tostring)] + [
          "--whitelist-domain=" + strenv(OIDC_HOST),
          "--oidc-groups-claim=groups",
          "--allowed-group=kodex-admins",
          "--allowed-group=kodex-owners",
          "--allowed-group=kodex-monitoring",
          "--allowed-group=kodex-developers"
        ])
    ' "$output"
  fi
}

apply_oidc_ca() {
  local namespace=$1
  [[ -n "$oidc_ca_file" ]] || return 0
  kubectl -n "$namespace" create configmap oauth2-oidc-provider-ca \
    --from-file="ca.crt=$oidc_ca_file" --dry-run=client -o yaml |
    kubectl apply --server-side --field-manager=kodex-management -f - >/dev/null
}

oauth_bindings=("control-center|kodex-system|$control_center_host|kodex-owner|$oidc_issuer")
secret_bindings=(control-center:kodex-system)
readback_bindings=(oauth2-control-center:kodex-system:kodex-owner)
policy_bindings=(oauth2-control-center-exact-paths:kodex-system)
ingress_bindings=()
if [[ "$include_grafana" == true ]]; then
  oauth_bindings+=("grafana|observability|$grafana_host|kodex-owner|$oidc_issuer")
  secret_bindings+=(grafana:observability)
  readback_bindings+=(oauth2-grafana:observability:kodex-owner)
  policy_bindings+=(oauth2-grafana-exact-paths:observability)
  ingress_bindings+=("kodex-grafana|observability|$grafana_host")
fi
if [[ "$include_headlamp" == true ]]; then
  oauth_bindings+=("headlamp|platform-admin|$headlamp_host|admin|$oidc_origin/realms/master")
  secret_bindings+=(headlamp:platform-admin)
  readback_bindings+=(oauth2-headlamp:platform-admin:admin)
  policy_bindings+=(oauth2-headlamp-exact-paths:platform-admin)
  ingress_bindings+=("kodex-headlamp|platform-admin|$headlamp_host")
fi

if [[ "$mode" == preflight || "$mode" == reconcile ]]; then
  if [[ "$include_grafana" == true ]]; then
    helm template kodex-monitoring "$monitoring_chart" --namespace observability --values "$render_monitoring_values" \
      "${monitoring_render_args[@]}" >"$temporary_directory/monitoring-render.yaml"
    if [[ -n "$monitoring_render_file" ]]; then
      python3 - "$temporary_directory/monitoring-render.yaml" "$monitoring_render_file" <<'PY'
import os
from pathlib import Path
import stat
import sys
source, target = map(Path, sys.argv[1:])
parent = target.parent.lstat()
if not stat.S_ISDIR(parent.st_mode) or parent.st_uid != os.getuid() or stat.S_IMODE(parent.st_mode) != 0o700:
    raise SystemExit('Monitoring render output requires owned private directory')
with os.fdopen(os.open(target, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600), 'wb') as output:
    output.write(source.read_bytes())
PY
    fi
  fi
  for binding in "${oauth_bindings[@]}"; do
    IFS='|' read -r surface namespace host role issuer <<<"$binding"
    values="$temporary_directory/oauth-$surface.yaml"
    render_oauth_values "$surface" "$host" "$role" "$issuer" "$values"
    helm template "oauth2-$surface" "$oauth2_chart" --namespace "$namespace" --values "$values" >/dev/null
  done
  if [[ "$include_headlamp" == true ]]; then
    helm template kodex-headlamp "$headlamp_chart" --namespace platform-admin --values "$script_directory/headlamp-values.yaml" >/dev/null
  fi
  if [[ "$mode" == preflight ]]; then
    printf 'Management surfaces preflight completed\n'
    exit 0
  fi
fi

# Сверяем всю выбранную группу до изменения пространств, маршрутов и сертификатов.
if [[ ( "$mode" == apply-monitoring || "$mode" == reconcile ) && "$include_grafana" == true ]]; then
  recover_interrupted_helm_release kodex-monitoring observability inspect
fi
if [[ "$mode" == apply-surfaces || "$mode" == reconcile ]]; then
  if [[ "$include_headlamp" == true ]]; then
    recover_interrupted_helm_release kodex-headlamp platform-admin inspect
  fi
  for binding in "${secret_bindings[@]}"; do
    recover_interrupted_helm_release "oauth2-${binding%%:*}" "${binding#*:}" inspect
  done
fi
if [[ "$include_grafana" == true && "$mode" != readback ]]; then
  observability_namespace="$temporary_directory/observability-namespace.yaml"
  yq 'select(.metadata.name == "observability")' "$script_directory/namespaces.yaml" \
    >"$observability_namespace"
  kubectl apply --server-side --field-manager=kodex-management \
    -f "$observability_namespace" >/dev/null
fi
if [[ "$include_headlamp" == true && "$mode" != readback ]]; then
  platform_admin_namespace="$temporary_directory/platform-admin-namespace.yaml"
  yq 'select(.metadata.name == "platform-admin")' "$script_directory/namespaces.yaml" \
    >"$platform_admin_namespace"
  kubectl apply --server-side --field-manager=kodex-management \
    -f "$platform_admin_namespace" >/dev/null
fi
if [[ ( "$mode" == apply-monitoring || "$mode" == reconcile ) && "$include_grafana" == true ]]; then
  kubectl -n observability get secret grafana-admin >/dev/null 2>&1 || fail 'Grafana admin Secret is absent'
  recover_interrupted_helm_release kodex-monitoring observability
  helm upgrade --install kodex-monitoring "$monitoring_chart" --namespace observability \
    --values "$render_monitoring_values" "${monitoring_render_args[@]}" --atomic --wait --timeout 20m
fi

if [[ "$mode" == apply-surfaces || "$mode" == reconcile ]]; then
  # Приложение не создаёт dependency/credentials и не возвращает cookie store при отказе.
  kubectl -n kodex-system get statefulset proxy-session-store -o json |
    jq -e '.spec.replicas == 1 and .status.readyReplicas == 1' >/dev/null ||
    fail 'owned proxy session store must be ready before management surfaces'

  for binding in "${secret_bindings[@]}"; do
    surface=${binding%%:*}; namespace=${binding#*:}
    kubectl -n "$namespace" get secret "oauth2-$surface" >/dev/null 2>&1 || fail "OAuth2 Secret is absent: $surface"
    apply_oidc_ca "$namespace"
  done
  if [[ "$include_headlamp" == true ]]; then
    recover_interrupted_helm_release kodex-headlamp platform-admin
    helm upgrade --install kodex-headlamp "$headlamp_chart" --namespace platform-admin \
      --values "$script_directory/headlamp-values.yaml" --atomic --wait --timeout 10m
  fi
  # Новые OAuth2 Proxy должны получить точный путь к issuer до OIDC discovery
  # на старте; Helm не сможет завершить rollout под прежней egress policy.
  kubectl apply --server-side --field-manager=kodex-management -f "$routes" >/dev/null
  for binding in "${oauth_bindings[@]}"; do
    IFS='|' read -r surface namespace host role issuer <<<"$binding"
    values="$temporary_directory/oauth-$surface.yaml"
    render_oauth_values "$surface" "$host" "$role" "$issuer" "$values"
    recover_interrupted_helm_release "oauth2-$surface" "$namespace"
    if [[ "$surface" == control-center ]]; then
      # Старый Helm revision может содержать несовместимый cookie-store.
      helm upgrade --install "oauth2-$surface" "$oauth2_chart" --namespace "$namespace" \
        --values "$values" --wait --timeout 10m
    else
      helm upgrade --install "oauth2-$surface" "$oauth2_chart" --namespace "$namespace" \
        --values "$values" --atomic --wait --timeout 10m
    fi
  done
fi

if [[ "$mode" == readback || "$mode" == reconcile ]]; then
  for binding in "${readback_bindings[@]}"; do
    IFS=: read -r deployment namespace role <<<"$binding"
    kubectl -n "$namespace" rollout status "deployment/$deployment" --timeout=3m >/dev/null || fail "OAuth2 Proxy rollout failed: $deployment"
    if [[ "$deployment" == oauth2-grafana ]]; then
      kubectl -n "$namespace" get deployment "$deployment" -o json | jq -e \
        --arg oidc_host "$oidc_host" --arg oidc_ip "$oidc_connect_ip" \
        --arg issuer_whitelist "--whitelist-domain=$oidc_host" \
        --arg surface_whitelist "--whitelist-domain=$grafana_host" '
        ["--allowed-group=kodex-admins", "--allowed-group=kodex-owners",
          "--allowed-group=kodex-monitoring", "--allowed-group=kodex-developers"] as $groups |
        any(.spec.template.spec.containers[];
          .name == "oauth2-proxy" and
          ([.args[] | select(test("^--(allowed-group|allowed-role|oidc-groups-claim|whitelist-domain)(=|$)"))] | sort)
            == (($groups + ["--oidc-groups-claim=groups",$issuer_whitelist,$surface_whitelist]) | sort)) and
        .spec.template.spec.hostAliases == [{ip:$oidc_ip, hostnames:[$oidc_host]}]
      ' >/dev/null || fail "OAuth2 Proxy group gate mismatch: $deployment"
    elif [[ "$deployment" == oauth2-control-center ]]; then
      kubectl -n "$namespace" get deployment "$deployment" -o json | jq -e \
        --arg role "--allowed-role=$role" --arg oidc_host "$oidc_host" --arg oidc_ip "$oidc_connect_ip" '
        any(.spec.template.spec.containers[]; .name == "oauth2-proxy" and
          ([.args[] | select(test("^--allowed-(role|group)(=|$)"))] | sort) == (["--allowed-role=kodex-login",$role] | sort)) and
        .spec.template.spec.hostAliases == [{ip:$oidc_ip, hostnames:[$oidc_host]}]
      ' >/dev/null || fail "Control Center OAuth2 Proxy role gate mismatch: $deployment"
    else
      kubectl -n "$namespace" get deployment "$deployment" -o json | jq -e \
        --arg role "--allowed-role=$role" --arg oidc_host "$oidc_host" --arg oidc_ip "$oidc_connect_ip" '
        any(.spec.template.spec.containers[]; .name == "oauth2-proxy" and
          [.args[] | select(test("^--allowed-(role|group)(=|$)"))] == [$role]) and
        .spec.template.spec.hostAliases == [{ip:$oidc_ip, hostnames:[$oidc_host]}]
      ' >/dev/null || fail "OAuth2 Proxy role gate mismatch: $deployment"
    fi
    if [[ -n "$oidc_ca_file" ]]; then
      kubectl -n "$namespace" get deployment "$deployment" -o json | jq -e '
        any(.spec.template.spec.containers[];
          .name == "oauth2-proxy" and
          (.args | index("--provider-ca-file=/oidc-provider-ca/ca.crt")) != null and
          (.args | index("--use-system-trust-store=true")) != null and
          any(.volumeMounts[]?;
            .name == "oidc-provider-ca" and
            .mountPath == "/oidc-provider-ca" and
            .readOnly == true)) and
        any(.spec.template.spec.volumes[]?;
          .name == "oidc-provider-ca" and
          .configMap.name == "oauth2-oidc-provider-ca" and
          .configMap.items == [{key:"ca.crt",path:"ca.crt"}])
      ' >/dev/null || fail "OAuth2 Proxy OIDC CA mismatch: $deployment"
    fi
  done
  for binding in "${policy_bindings[@]}"; do
    IFS=: read -r policy namespace <<<"$binding"
    kubectl -n "$namespace" get networkpolicy "$policy" -o json | jq -e \
      --argjson target_port "$oidc_target_port" '
      any(.spec.egress[];
        .ports == [{protocol:"TCP",port:$target_port}] and
        .to == [{
          namespaceSelector:{matchLabels:{"kubernetes.io/metadata.name":"identity"}},
          podSelector:{matchLabels:{
            "app.kubernetes.io/name":"sso",
            "app.kubernetes.io/component":"identity-provider"
          }}
        }]
      )
    ' >/dev/null || fail "OAuth2 Proxy OIDC egress mismatch: $policy"
  done
  expected_sso_sources='[{"namespaceSelector":{"matchLabels":{"kubernetes.io/metadata.name":"kodex-system"}},"podSelector":{"matchLabels":{"app.kubernetes.io/instance":"oauth2-control-center"}}}]'
  if [[ "$include_grafana" == true ]]; then
    expected_sso_sources=$(jq -c '. + [{namespaceSelector:{matchLabels:{"kubernetes.io/metadata.name":"observability"}},podSelector:{matchLabels:{"app.kubernetes.io/instance":"oauth2-grafana"}}}]' <<<"$expected_sso_sources")
  fi
  if [[ "$include_headlamp" == true ]]; then
    expected_sso_sources=$(jq -c '. + [{namespaceSelector:{matchLabels:{"kubernetes.io/metadata.name":"platform-admin"}},podSelector:{matchLabels:{"app.kubernetes.io/instance":"oauth2-headlamp"}}}]' <<<"$expected_sso_sources")
  fi
  kubectl -n identity get networkpolicy sso-oauth2-proxy-ingress -o json | jq -e \
    --argjson target_port "$oidc_target_port" --argjson expected_sources "$expected_sso_sources" '
    .spec.podSelector.matchLabels == {
      "app.kubernetes.io/name":"sso",
      "app.kubernetes.io/component":"identity-provider"
    } and
    .spec.policyTypes == ["Ingress"] and
    .spec.ingress == [{
      from:$expected_sources,
      ports:[{protocol:"TCP",port:$target_port}]
    }]
  ' >/dev/null || fail 'Keycloak OAuth2 Proxy ingress mismatch'
  if [[ "$include_headlamp" == true ]]; then
    kubectl -n platform-admin rollout status deployment/kodex-headlamp --timeout=3m >/dev/null || fail 'Headlamp rollout failed'
    kubectl get clusterrolebinding kodex-headlamp-admin -o json | jq -e '
      .metadata.name == "kodex-headlamp-admin" and
      .roleRef == {
        apiGroup: "rbac.authorization.k8s.io",
        kind: "ClusterRole",
        name: "cluster-admin"
      } and
      .subjects == [{
        kind: "ServiceAccount",
        name: "kodex-headlamp",
        namespace: "platform-admin"
      }]
    ' >/dev/null || fail 'Headlamp cluster-admin binding mismatch'
  else
    excluded=$(kubectl -n platform-admin get deployment kodex-headlamp --ignore-not-found -o name) ||
      fail 'cannot verify absence of excluded Headlamp deployment'
    [[ -z "$excluded" ]] || fail 'excluded Headlamp deployment is still installed'
    excluded=$(kubectl get clusterrolebinding kodex-headlamp-admin --ignore-not-found -o name) ||
      fail 'cannot verify absence of excluded Headlamp cluster-admin binding'
    [[ -z "$excluded" ]] || fail 'excluded Headlamp cluster-admin binding is still installed'
  fi
  if [[ "$include_grafana" == true ]]; then
    kubectl -n observability rollout status statefulset/kodex-monitoring-grafana --timeout=3m >/dev/null || fail 'Grafana rollout failed'
    kubectl -n observability get prometheus -o json | jq -e '
      (.items | length) == 1 and (.items[0].status.availableReplicas // 0) >= 1
    ' >/dev/null || fail 'Prometheus readback failed'
    kubectl -n observability get alertmanager -o json | jq -e '
      (.items | length) == 1 and (.items[0].status.availableReplicas // 0) >= 1
    ' >/dev/null || fail 'Alertmanager readback failed'
  fi
  for binding in "${ingress_bindings[@]}"; do
    IFS='|' read -r ingress namespace host <<<"$binding"
    [[ "$(kubectl -n "$namespace" get ingress "$ingress" -o jsonpath='{.spec.rules[0].host}')" == "$host" ]] || fail "surface Ingress mismatch: $ingress"
    kubectl -n "$namespace" get ingress "$ingress" -o json | jq -e '
      .metadata.annotations["traefik.ingress.kubernetes.io/router.middlewares"] | test("oauth2-.+-chain@kubernetescrd$")
    ' >/dev/null || fail "surface OAuth2 middleware is absent: $ingress"
  done
  kubectl -n kodex-system get ingress staff-control-center -o json | jq -e '
    .metadata.annotations["traefik.ingress.kubernetes.io/router.middlewares"] as $chain |
    (["kodex-system-oauth2-control-center-chain@kubernetescrd",
      "kodex-system-oauth2-control-center-chain@kubernetescrd,kodex-system-staff-control-center-retry@kubernetescrd"] | index($chain)) != null
  ' >/dev/null || fail 'Control Center OAuth2 middleware is absent'
  kubectl -n kodex-system get ingress staff-control-center-api -o json | jq -e '
    .metadata.annotations["traefik.ingress.kubernetes.io/router.middlewares"] ==
      "kodex-system-oauth2-control-center-auth@kubernetescrd" and
    .metadata.annotations["traefik.ingress.kubernetes.io/router.priority"] == "200" and
    (.spec.rules[0].http.paths as $paths |
      any(["staff-control-center", "control-api-gateway"][]; . as $service |
        $paths == [{path:"/api/v1", pathType:"Prefix",
          backend:{service:{name:$service,port:{name:"https"}}}}]))
  ' >/dev/null || fail 'Control Center API must preserve application authorization responses'
fi

printf 'Management surfaces bootstrap completed: %s\n' "$mode"
