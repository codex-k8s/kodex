#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf 'Kodex Teleport route bootstrap failed: %s\n' "$*" >&2
  exit 1
}

usage() {
  printf '%s\n' \
    "Usage: $0 --context <exact-context> --mode inventory|preflight|apply|readback" \
    '  --host <exact-DNS> --backend-address <private-IPv4>' \
    '  --backend-ca-file <path> --ingress-class <name> --cluster-issuer <name>' \
    '  --allowed-ipv4-addresses <comma-list> [--allowed-ipv6-addresses <comma-list>]' \
    '  [--kubernetes-group <name>] [--preserve-existing] [--reviewed-route-sha256 <sha256>]' \
    '  [--route-checkpoint <private-attempt-directory>]' >&2
}

require_review=false
reviewed=""
checkpoint=""
context=""
mode=""
host=""
backend_address=""
backend_ca_file=""
ingress_class=""
cluster_issuer=""
allowed_ipv4_addresses=""
allowed_ipv6_addresses=""
kubernetes_group=kodex-teleport-dev-observers
while (($# > 0)); do
  case "$1" in
    --context) context=${2:-}; shift 2 ;;
    --preserve-existing) require_review=true; shift ;;
    --route-checkpoint) checkpoint=${2:-}; [[ "$checkpoint" == /* ]] || fail 'invalid route checkpoint'; shift 2 ;;
    --reviewed-route-sha256) reviewed=${2:-}; shift 2 ;;
    --mode) mode=${2:-}; shift 2 ;;
    --host) host=${2:-}; shift 2 ;;
    --backend-address) backend_address=${2:-}; shift 2 ;;
    --backend-ca-file) backend_ca_file=${2:-}; shift 2 ;;
    --ingress-class) ingress_class=${2:-}; shift 2 ;;
    --cluster-issuer) cluster_issuer=${2:-}; shift 2 ;;
    --allowed-ipv4-addresses) allowed_ipv4_addresses=${2:-}; shift 2 ;;
    --allowed-ipv6-addresses) allowed_ipv6_addresses=${2:-}; shift 2 ;;
    --kubernetes-group) kubernetes_group=${2:-}; shift 2 ;;
    --help) usage; exit 0 ;;
    *) usage; fail "unsupported argument: $1" ;;
  esac
done

case "$mode" in inventory|preflight|apply|readback) ;; *) fail 'mode is invalid' ;; esac
[[ -z "$checkpoint" || ( "$mode" != inventory && "$require_review" == true ) ]] || fail 'invalid route checkpoint mode'
[[ -n "$context" && "$(kubectl config current-context)" == "$context" ]] ||
  fail 'Kubernetes context mismatch'
# Helm должен проверять ту же цель и личность, что и kubectl.
unset -v "${!HELM_KUBE@}" HELM_DRIVER_SQL_CONNECTION_STRING
export HELM_KUBECONTEXT="$context"
case "${HELM_DRIVER:-secret}" in
  secret|secrets|configmap|configmaps) ;;
  *) fail 'unsupported Helm storage requires separate review' ;;
esac
[[ "${context,,}" != *prod* && "${context,,}" != *production* ]] ||
  fail 'production context is forbidden'
for dns_name in "$host" "$ingress_class" "$cluster_issuer"; do
  [[ "$dns_name" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ ]] || fail 'DNS-like argument is invalid'
done
[[ "$host" == *.* ]] || fail 'Teleport host must be an exact DNS name'
[[ "$kubernetes_group" =~ ^[a-z0-9]([a-z0-9:-]*[a-z0-9])?$ ]] ||
  fail 'Teleport Kubernetes group is invalid'
python3 - "$backend_address" <<'PY' || fail 'Teleport backend address must be a private non-loopback IPv4 address'
import ipaddress
import sys

address = ipaddress.ip_address(sys.argv[1])
if address.version != 4 or not address.is_private or address.is_loopback or address.is_unspecified:
    raise SystemExit(1)
PY
# До подготовки первого узла сертификата ещё нет. Опись ничего не публикует.
if [[ "$mode" != inventory ]]; then
  [[ "$backend_ca_file" == /* && -f "$backend_ca_file" && ! -L "$backend_ca_file" ]] ||
    fail 'Teleport backend CA file is invalid'
  openssl x509 -in "$backend_ca_file" -noout -checkend 2592000 >/dev/null ||
    fail 'Teleport backend CA certificate expires too soon'
  ca_sha=$(sha256sum <"$backend_ca_file" | cut -d' ' -f1)
fi
for command_name in curl helm jq kubectl openssl python3 yq; do
  command -v "$command_name" >/dev/null 2>&1 || fail "$command_name is required"
done

# В Helm 4 список без фильтров состояния охватывает все статусы. Helm 3
# при том же вызове может скрыть незавершённый или удалённый выпуск.
helm_version=$(helm version --short 2>/dev/null) || fail 'Helm 4 version check failed'
[[ "$helm_version" =~ ^v4\.[0-9]+\.[0-9]+(\+[A-Za-z0-9.-]+)?$ ]] || fail 'Helm 4 is required'

script_directory=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
repository_root=$(cd -- "$script_directory/../.." && pwd -P)
check_public_host() {
  "$repository_root/tools/dev/preflight-public-hosts.sh" --hosts "$host" \
    --allowed-ipv4-addresses "$allowed_ipv4_addresses" \
    --allowed-ipv6-addresses "$allowed_ipv6_addresses" \
    --context "$context" --backend-address "$backend_address"
}

namespace=teleport
service_name=teleport-host
transport_name=teleport-host
certificate_name=teleport-tls
role_name=kodex-teleport-dev-observer
binding_name=kodex-teleport-dev-observers

# Один порядок для мастера, прямого запуска и удалённого стенда.
# При неизвестном состоянии ничего не заменяем. Значения Secret не выводим.
declare -A revisions
declare -A positions
completed=0
identity_template='{{.metadata.uid}} {{.metadata.resourceVersion}} '
identity_template+='{{if .metadata.deletionTimestamp}}retiring {{end}}'
identity_template+='{{with .metadata.annotations}}{{if index . "meta.helm.sh/release-name"}}helm {{end}}{{end}}'
identity_template+='{{range .metadata.managedFields}}{{if eq .manager "kodex-teleport-route"}}route '
identity_template+='{{else if or (eq .manager "cert-manager") (eq .manager "cert-manager-certificates-issuing")}}issuer {{end}}{{end}}'
if [[ -n "$reviewed" ]]; then
  [[ "$require_review" == true && "$mode" == apply ]] || fail 'unexpected route approval'
fi

route_inventory() {
  local completeness=${1:-partial} inventory object value uid revision managers previous history index=0
  [[ "$(kubectl config current-context)" == "$context" ]] || fail 'Kubernetes context changed'
  inventory=""
  rows=""
  for object in namespace/teleport \
      certificates.cert-manager.io/teleport-tls \
      secret/teleport-host-internal-ca \
      service/teleport-host \
      endpointslices.discovery.k8s.io/teleport-host \
      serverstransports.traefik.io/teleport-host \
      ingress/teleport-host \
      clusterrole/kodex-teleport-dev-observer \
      clusterrolebinding/kodex-teleport-dev-observers \
      secret/teleport-tls; do
    # При первой установке пространства имён и его CRD может ещё не быть.
    # Кластерные роль и привязка всё равно требуют проверки.
    value=""
    if [[ "$object" == namespace/* || "$object" == clusterrole* || -n "${revisions[namespace/teleport]}" ]]; then
      value=$(kubectl -n "$namespace" get "$object" --ignore-not-found --show-managed-fields=true \
        -o "go-template=$identity_template")
    fi
    if [[ -z "$value" && "$completeness" == complete ]]; then
      fail "published Teleport route object is absent: $object"
    fi
    if [[ -n "$value" ]]; then
      read -r uid revision managers <<<"$value"
      [[ "$uid" =~ ^[a-zA-Z0-9-]+$ && "$revision" =~ ^[0-9]+$ ]] || fail 'route object identity rejected'
      [[ " $managers " != *' retiring '* && " $managers " != *' helm '* ]] ||
        fail 'retiring or Helm-owned route object requires separate review'
      if [[ "$object" == namespace/teleport ]]; then
        helm --namespace "$namespace" list --filter '^teleport$' -o json 2>/dev/null |
          jq -e '. == []' >/dev/null || fail 'existing Helm release requires separate review'
        # Helm пропускает повреждённые записи и читает только одно хранилище.
        # Для обоих хранилищ достаточно наличия имени записи этого выпуска.
        history=$(kubectl -n "$namespace" get secrets,configmaps -l owner=helm,name=teleport -o name 2>/dev/null) ||
          fail 'Helm release inventory unavailable'
        [[ -z "$history" ]] || fail 'existing Helm release requires separate review'
        kubectl -n "$namespace" get deployment,statefulset,service,ingress -l app.kubernetes.io/instance=teleport -o json |
          jq -e '.items == []' >/dev/null || fail 'legacy Teleport objects require separate review'
      fi
      # Секрет TLS выпускает cert-manager. Он может появиться или смениться
      # в ходе выпуска сертификата. Остальные существующие UID закреплены
      # при подтверждении и не должны смениться в процессе публикации.
      previous=${revisions[$object]:-}
      if [[ "$object" == secret/teleport-tls ]]; then
        [[ " $managers " == *' issuer '* && -n "${revisions[certificates.cert-manager.io/teleport-tls]}" ]] ||
          fail 'unrecognized TLS secret owner'
      else
        [[ " $managers " == *' route '* ]] || fail 'unrecognized route owner'
        if [[ "$completeness" == complete && -n "$previous" && "${previous%% *}" != "$uid" ]]; then
          fail 'published Teleport route object was replaced'
        fi
      fi
    fi
    revisions[$object]=$value
    positions[$object]=$index
    index=$((index + 1))
    rows+=${rows:+,}
    if [[ -n "$value" ]]; then rows+="$uid:$revision"; else rows+="-"; fi
    inventory+="$object:$value;"
  done
  route_sha=$(printf '%s' "$inventory" | sha256sum | cut -d' ' -f1)
}

route_progress() {
  [[ "$(sha256sum <"$backend_ca_file" | cut -d' ' -f1)" == "$ca_sha" ]] || fail 'backend CA changed'
  if [[ -n "$checkpoint" ]]; then
    completed=$(python3 -B "$script_directory/route-checkpoint.py" "$1" "$checkpoint" "$rows" "$ca_sha")
  fi
}

if [[ "$mode" != readback ]]; then
  route_inventory
  if [[ "$mode" == inventory ]]; then
    printf '%s\n' "$route_sha"
    exit 0
  fi
  if [[ "$mode" == preflight ]]; then
    route_progress measure
    printf 'Kodex Teleport route baseline: %s %s %s\n' "$rows" "$ca_sha" "$completed"
    printf 'Kodex Teleport route identity: %s\n' "$route_sha"
    printf 'Kodex Teleport route preflight completed\n'
    exit 0
  fi
  if [[ "$require_review" == true ]]; then
    [[ "$reviewed" == "$route_sha" ]] || fail 'reviewed Teleport route inventory changed'
  fi
  route_progress measure
  ((completed < 9)) || fail 'completed publication requires readback'
  # Прямой apply фиксирует исходное состояние сам. Проверка ACME может занять минуты.
  before_challenge=$route_sha
  check_public_host
  route_inventory
  [[ "$before_challenge" == "$route_sha" ]] || fail 'Teleport route changed during ACME preflight'
  route_progress seal
fi

write_object() {
  local object=$1 uid revision rest
  shift
  if [[ -z "${revisions[$object]}" ]]; then
    kubectl create --field-manager=kodex-teleport-route -f - "$@"
  else
    read -r uid revision rest <<<"${revisions[$object]}"
    REVIEWED_UID="$uid" REVIEWED_REVISION="$revision" yq -o=yaml \
      '.metadata.uid = strenv(REVIEWED_UID) | .metadata.resourceVersion = strenv(REVIEWED_REVISION)' - |
      kubectl apply --server-side --field-manager=kodex-teleport-route -f - "$@"
  fi
}

publish() {
  local object=$1
  if [[ -z "$checkpoint" ]]; then
    write_object "$object" >/dev/null
  elif ((positions[$object] < completed)); then
    cat >/dev/null
  else
    yq -o=json -I=0 '.' - |
      python3 -B "$script_directory/route-checkpoint.py" intent "$checkpoint" "$object" "$ca_sha" |
      write_object "$object" -o json |
      python3 -B "$script_directory/route-checkpoint.py" ack "$checkpoint" "$object" "$ca_sha"
  fi
}

render_kubernetes_role() {
  yq -n -o=yaml '
    .apiVersion = "rbac.authorization.k8s.io/v1" |
    .kind = "ClusterRole" |
    .metadata.name = "kodex-teleport-dev-observer" |
    .metadata.labels."app.kubernetes.io/part-of" = "kodex-dev" |
    .rules = [
      {"nonResourceURLs":["/api","/api/*","/apis","/apis/*","/healthz","/livez","/readyz","/version"],"verbs":["get"]},
      {"apiGroups":[""],"resources":["configmaps","endpoints","events","namespaces","nodes","persistentvolumeclaims","persistentvolumes","pods","pods/log","replicationcontrollers","resourcequotas","serviceaccounts","services"],"verbs":["get","list","watch"]},
      {"apiGroups":["apps"],"resources":["daemonsets","deployments","replicasets","statefulsets"],"verbs":["get","list","watch"]},
      {"apiGroups":["batch"],"resources":["cronjobs","jobs"],"verbs":["get","list","watch"]},
      {"apiGroups":["networking.k8s.io"],"resources":["ingresses","networkpolicies"],"verbs":["get","list","watch"]},
      {"apiGroups":["cert-manager.io"],"resources":["certificates","certificaterequests","clusterissuers","issuers"],"verbs":["get","list","watch"]},
      {"apiGroups":["apiextensions.k8s.io"],"resources":["customresourcedefinitions"],"verbs":["get","list","watch"]},
      {"apiGroups":["admissionregistration.k8s.io"],"resources":["mutatingwebhookconfigurations","validatingadmissionpolicies","validatingadmissionpolicybindings","validatingwebhookconfigurations"],"verbs":["get","list","watch"]}
    ]
  '
}

if [[ "$mode" == apply ]]; then
  kubectl create namespace "$namespace" --dry-run=client -o yaml |
    yq -o=yaml '.metadata.labels."app.kubernetes.io/part-of" = "kodex-dev"' - |
    publish namespace/teleport

  HOST="$host" CLUSTER_ISSUER="$cluster_issuer" yq -n -o=yaml '
    .apiVersion = "cert-manager.io/v1" |
    .kind = "Certificate" |
    .metadata.name = "teleport-tls" |
    .metadata.namespace = "teleport" |
    .metadata.labels."app.kubernetes.io/part-of" = "kodex-dev" |
    .spec.secretName = "teleport-tls" |
    .spec.dnsNames = [strenv(HOST)] |
    .spec.issuerRef.name = strenv(CLUSTER_ISSUER) |
    .spec.issuerRef.kind = "ClusterIssuer" |
    .spec.issuerRef.group = "cert-manager.io"
  ' | publish certificates.cert-manager.io/teleport-tls
  kubectl -n "$namespace" wait --for=condition=Ready "certificate/$certificate_name" \
    --timeout=10m >/dev/null || fail 'Teleport public certificate is not ready'

  kubectl -n "$namespace" create secret generic teleport-host-internal-ca \
    --from-file=ca.crt="$backend_ca_file" --dry-run=client -o yaml |
    publish secret/teleport-host-internal-ca

  yq -n -o=yaml '
      .apiVersion = "v1" |
      .kind = "Service" |
      .metadata.name = "teleport-host" |
      .metadata.namespace = "teleport" |
      .metadata.labels."app.kubernetes.io/name" = "teleport-host-route" |
      .metadata.labels."app.kubernetes.io/part-of" = "kodex-dev" |
      .metadata.annotations."traefik.ingress.kubernetes.io/service.serverstransport" =
        "teleport-teleport-host@kubernetescrd" |
      .spec.ports = [{"name":"https","port":443,"protocol":"TCP","targetPort":3080}]
    ' | publish service/teleport-host
  BACKEND_ADDRESS="$backend_address" yq -n -o=yaml '
      .apiVersion = "discovery.k8s.io/v1" |
      .kind = "EndpointSlice" |
      .metadata.name = "teleport-host" |
      .metadata.namespace = "teleport" |
      .metadata.labels."kubernetes.io/service-name" = "teleport-host" |
      .metadata.labels."app.kubernetes.io/part-of" = "kodex-dev" |
      .addressType = "IPv4" |
      .ports = [{"name":"https","protocol":"TCP","port":3080}] |
      .endpoints = [{"addresses":[strenv(BACKEND_ADDRESS)],"conditions":{"ready":true}}]
    ' | publish endpointslices.discovery.k8s.io/teleport-host
  HOST="$host" yq -n -o=yaml '
      .apiVersion = "traefik.io/v1alpha1" |
      .kind = "ServersTransport" |
      .metadata.name = "teleport-host" |
      .metadata.namespace = "teleport" |
      .spec.serverName = strenv(HOST) |
      .spec.rootCAsSecrets = ["teleport-host-internal-ca"] |
      .spec.insecureSkipVerify = false
    ' | publish serverstransports.traefik.io/teleport-host
  HOST="$host" INGRESS_CLASS="$ingress_class" yq -n -o=yaml '
      .apiVersion = "networking.k8s.io/v1" |
      .kind = "Ingress" |
      .metadata.name = "teleport-host" |
      .metadata.namespace = "teleport" |
      .metadata.labels."app.kubernetes.io/part-of" = "kodex-dev" |
      .metadata.annotations."traefik.ingress.kubernetes.io/router.entrypoints" = "websecure" |
      .metadata.annotations."traefik.ingress.kubernetes.io/service.serversscheme" = "https" |
      .spec.ingressClassName = strenv(INGRESS_CLASS) |
      .spec.tls = [{"hosts":[strenv(HOST)],"secretName":"teleport-tls"}] |
      .spec.rules = [{
        "host":strenv(HOST),
        "http":{"paths":[{"path":"/","pathType":"Prefix","backend":{"service":{"name":"teleport-host","port":{"number":443}}}}]}
      }]
    ' | publish ingress/teleport-host

  render_kubernetes_role |
    publish clusterrole/kodex-teleport-dev-observer
  KUBERNETES_GROUP="$kubernetes_group" yq -n -o=yaml '
      .apiVersion = "rbac.authorization.k8s.io/v1" |
      .kind = "ClusterRoleBinding" |
      .metadata.name = "kodex-teleport-dev-observers" |
      .metadata.labels."app.kubernetes.io/part-of" = "kodex-dev" |
      .roleRef = {"apiGroup":"rbac.authorization.k8s.io","kind":"ClusterRole","name":"kodex-teleport-dev-observer"} |
      .subjects = [{"apiGroup":"rbac.authorization.k8s.io","kind":"Group","name":strenv(KUBERNETES_GROUP)}]
    ' | publish clusterrolebinding/kodex-teleport-dev-observers
fi

# В том числе после неопределённого результата apply. Прежняя опись могла
# быть пустой. Для подтверждения требуются все объекты и стабильная версия
# на протяжении сверки конфигурации и публичного входа.
route_inventory complete
route_progress complete
before_readback=$route_sha
kubectl -n "$namespace" get secret teleport-host-internal-ca -o json | jq -e \
  --rawfile expected "$backend_ca_file" '
    .type == "Opaque" and .data == {"ca.crt":($expected | @base64)}
  ' >/dev/null || fail 'Teleport backend CA readback failed'
kubectl -n "$namespace" get certificate "$certificate_name" -o json | jq -e \
  --arg host "$host" --arg issuer "$cluster_issuer" '
    .metadata.generation as $generation |
    .spec.secretName == "teleport-tls" and .spec.dnsNames == [$host] and
    .spec.issuerRef == {name:$issuer, kind:"ClusterIssuer", group:"cert-manager.io"} and
    any(.status.conditions[]?; .type == "Ready" and .status == "True" and
      (.observedGeneration == null or .observedGeneration == $generation))
  ' >/dev/null || fail 'Teleport certificate readback failed'
kubectl -n "$namespace" get service "$service_name" -o json | jq -e '
  .spec.clusterIP != null and
  ([.spec.ports[] | select(.name == "https" and .port == 443 and .targetPort == 3080)] | length) == 1 and
  .metadata.annotations["traefik.ingress.kubernetes.io/service.serverstransport"] ==
    "teleport-teleport-host@kubernetescrd"
' >/dev/null || fail 'Teleport host Service readback failed'
kubectl -n "$namespace" get endpointslice "$service_name" -o json | jq -e \
  --arg backend "$backend_address" '
    .addressType == "IPv4" and
    [.endpoints[] | select(.conditions.ready == true) | .addresses[]] == [$backend] and
    [.ports[] | select(.name == "https" and .protocol == "TCP") | .port] == [3080]
  ' >/dev/null || fail 'Teleport host EndpointSlice readback failed'
kubectl -n "$namespace" get serverstransport "$transport_name" -o json | jq -e \
  --arg host "$host" '
    .spec.serverName == $host and
    .spec.rootCAsSecrets == ["teleport-host-internal-ca"] and
    .spec.insecureSkipVerify == false
  ' >/dev/null || fail 'Teleport backend TLS identity readback failed'
kubectl -n "$namespace" get ingress "$service_name" -o json | jq -e \
  --arg host "$host" --arg ingress_class "$ingress_class" '
    .spec.ingressClassName == $ingress_class and
    .spec.rules[0].host == $host and
    .spec.tls[0].secretName == "teleport-tls" and
    .spec.rules[0].http.paths[0].backend.service.name == "teleport-host"
  ' >/dev/null || fail 'Teleport host Ingress readback failed'
expected_role=$(render_kubernetes_role | yq -o=json -I=0 '.')
actual_role=$(kubectl get clusterrole "$role_name" -o json)
jq -n -e --argjson expected "$expected_role" --argjson actual "$actual_role" '
  def normalize_rule:
    {
      apiGroups: ((.apiGroups // []) | sort),
      nonResourceURLs: ((.nonResourceURLs // []) | sort),
      resourceNames: ((.resourceNames // []) | sort),
      resources: ((.resources // []) | sort),
      verbs: ((.verbs // []) | sort)
    } | with_entries(select((.value | length) > 0));
  def normalize_rules: [.rules[] | normalize_rule] | sort_by(tojson);
  ($actual | normalize_rules) == ($expected | normalize_rules) and
  ($actual.metadata.labels["app.kubernetes.io/part-of"] == "kodex-dev")
' >/dev/null || fail 'Teleport Kubernetes role differs from the exact bounded read-only profile'
kubectl get clusterrolebinding "$binding_name" -o json | jq -e \
  --arg group "$kubernetes_group" '
    .roleRef == {"apiGroup":"rbac.authorization.k8s.io","kind":"ClusterRole","name":"kodex-teleport-dev-observer"} and
    .subjects == [{"apiGroup":"rbac.authorization.k8s.io","kind":"Group","name":$group}]
  ' >/dev/null || fail 'Teleport Kubernetes group binding readback failed'
curl --proto '=https' --tlsv1.2 --fail --silent --show-error \
  "https://$host/webapi/ping" | jq -e '.auth.type == "github"' >/dev/null ||
  fail 'Teleport public GitHub authentication endpoint readback failed'
route_inventory complete
[[ "$before_readback" == "$route_sha" ]] || fail 'Teleport route changed during readback'
[[ "$(sha256sum <"$backend_ca_file" | cut -d' ' -f1)" == "$ca_sha" ]] || fail 'backend CA changed'
printf 'Kodex Teleport route bootstrap completed: %s\n' "$mode"
