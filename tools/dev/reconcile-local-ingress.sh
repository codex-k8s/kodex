#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf 'Kodex local ingress reconciliation failed: %s\n' "$*" >&2
  exit 1
}

usage() {
  printf 'Usage: %s --context <exact-context> --mode apply|readback\n' "$0" >&2
}

context=""
mode=""
while (($# > 0)); do
  case "$1" in
    --context) context=${2:-}; shift 2 ;;
    --mode) mode=${2:-}; shift 2 ;;
    --help) usage; exit 0 ;;
    *) usage; fail "unsupported argument: $1" ;;
  esac
done

[[ -n "${KUBECONFIG:-}" && -f "$KUBECONFIG" && -n "$context" ]] ||
  fail 'explicit kubeconfig and context are required'
case "$mode" in apply|readback) ;; *) fail 'mode is invalid' ;; esac
[[ "$(kubectl config current-context)" == "$context" ]] || fail 'Kubernetes context mismatch'
[[ "$(kubectl config view --minify -o jsonpath='{.clusters[0].cluster.server}')" == 'https://127.0.0.1:6443' ]] ||
  fail 'Kubernetes API is not the local loopback cluster'
kubectl --context "$context" get --raw=/readyz >/dev/null || fail 'Kubernetes API is unavailable'

nodes=$(kubectl --context "$context" get nodes -o json)
[[ "$(jq -r '.items | length' <<<"$nodes")" == 1 ]] || fail 'exactly one local node is required'
node=$(jq -er '.items[0].metadata.name | select(length > 0)' <<<"$nodes") ||
  fail 'local node identity is unavailable'

service=$(kubectl --context "$context" -n kube-system get service/traefik -o json)
jq -e '.metadata.labels["app.kubernetes.io/instance"] == "kodex-local-traefik-kube-system" and .spec.type == "LoadBalancer"' <<<"$service" >/dev/null ||
  fail 'Traefik Service is not owned by the local Kodex release'
deployment=$(kubectl --context "$context" -n kube-system get deployment/traefik -o json)
jq -e '.metadata.annotations["meta.helm.sh/release-name"] == "kodex-local-traefik"' <<<"$deployment" >/dev/null ||
  fail 'Traefik Deployment is not owned by the local Kodex release'

daemonsets=$(kubectl --context "$context" -n kube-system get daemonsets -o json)
controller=$(jq -ec '[.items[] | select(.metadata.labels["svccontroller.k3s.cattle.io/svcname"] == "traefik" and
  .metadata.labels["svccontroller.k3s.cattle.io/svcnamespace"] == "kube-system" and
  .metadata.deletionTimestamp == null)] | if length == 1 then .[0] else empty end' <<<"$daemonsets") ||
  fail 'exactly one Traefik ServiceLB DaemonSet is required'
daemonset=$(jq -er '.metadata.name | select(length > 0)' <<<"$controller")
owner_uid=$(jq -er '.metadata.uid | select(length > 0)' <<<"$controller")

read_service_pod() {
  kubectl --context "$context" -n kube-system get pods -l "app=$daemonset" -o json |
    jq -ec --arg name "$daemonset" --arg uid "$owner_uid" --arg node "$node" '
      [.items[] | select(.spec.nodeName == $node and .metadata.deletionTimestamp == null and
        .status.phase == "Running" and (.status.containerStatuses | length) > 0 and
        all(.status.containerStatuses[]; .ready == true) and
        any(.metadata.ownerReferences[]?; .controller == true and .kind == "DaemonSet" and
          .name == $name and .uid == $uid)) | .metadata |
        select((.name | test("^[a-z0-9][a-z0-9.-]+$")) and (.uid | length) > 0 and
          (.resourceVersion | length) > 0)] | if length == 1 then .[0] else empty end'
}

identity=$(read_service_pod) || fail 'exactly one owned Traefik ServiceLB Pod is required'
pod=$(jq -er .name <<<"$identity")
target_ips=$(kubectl --context "$context" -n kube-system exec "$pod" -c lb-tcp-443 -- printenv DEST_IPS) ||
  fail 'ServiceLB target IP readback failed'

# При Cluster K3s направляет трафик на адреса Service. Смена адреса узла
# не требует перезапуска, а за смену самого шаблона отвечает контроллер K3s.
policy=$(jq -er '.spec.externalTrafficPolicy' <<<"$service")
if [[ "$policy" == Cluster ]]; then
  expected=$(jq -er '.spec | (.clusterIPs // [.clusterIP]) |
    select(length > 0 and all(.[]; type == "string" and test("^[0-9a-fA-F:.]+$"))) | join(",")' <<<"$service") ||
    fail 'Traefik Service cluster IPs are unavailable'
  [[ "$target_ips" == "$expected" ]] || fail 'ServiceLB target does not match the Service; check the K3s controller'
  printf 'Kodex local ingress Service addresses are current\n'
  exit 0
fi
[[ "$policy" == Local ]] || fail 'unknown Traefik traffic policy'
jq -e '[.spec.template.spec.containers[] | select(.name == "lb-tcp-443") |
  .env[] | select(.name == "DEST_IPS") | .valueFrom.fieldRef.fieldPath] |
  . == ["status.hostIPs"] or . == ["status.hostIP"]' <<<"$controller" >/dev/null ||
  fail 'ServiceLB does not use node addresses'
node_ip=$(jq -er '[.items[0].status.addresses[] | select(.type == "InternalIP" and
  (.address | test("^[0-9.]+$"))) | .address] | if length == 1 then .[0] else empty end' <<<"$nodes") ||
  fail 'one local node IPv4 is required'
if [[ ",$target_ips," == *",$node_ip,"* ]]; then
  printf 'Kodex local ingress target is current: %s\n' "$node_ip"
  exit 0
fi
[[ "$mode" == apply ]] || fail 'ServiceLB target IP is stale; apply mode is required'
[[ "$target_ips" =~ ^[0-9A-Fa-f:.]+(,[0-9A-Fa-f:.]+)*$ ]] || fail 'invalid ServiceLB target IP readback'

# Независимый запуск таймера или dev.sh мог изменить адрес и владельца.
# Прежний снимок не разрешает удалить новый Pod с тем же именем.
kubectl --context "$context" get nodes -o json |
  jq -e --arg node "$node" --arg ip "$node_ip" '
    (.items | length) == 1 and .items[0].metadata.name == $node and
    any(.items[0].status.addresses[]; .type == "InternalIP" and .address == $ip)' >/dev/null ||
  fail 'local node changed before reconciliation'
kubectl --context "$context" -n kube-system get "daemonset/$daemonset" -o json |
  jq -e --arg uid "$owner_uid" --argjson generation "$(jq -e .metadata.generation <<<"$controller")" '
    .metadata.uid == $uid and .metadata.generation == $generation and .metadata.deletionTimestamp == null' >/dev/null ||
  fail 'ServiceLB controller changed before reconciliation'
current=$(kubectl --context "$context" -n kube-system get service/traefik -o json)
jq -e --argjson before "$service" '.metadata.uid == $before.metadata.uid and
  .metadata.resourceVersion == $before.metadata.resourceVersion and
  .spec == $before.spec and .metadata.deletionTimestamp == null' <<<"$current" >/dev/null ||
  fail 'Traefik Service changed before reconciliation'
options=$(jq -ec '{apiVersion:"v1",kind:"DeleteOptions",preconditions:{uid,resourceVersion}}' <<<"$identity")
kubectl --context "$context" delete --raw "/api/v1/namespaces/kube-system/pods/$pod" --filename=- <<<"$options" >/dev/null ||
  fail 'ServiceLB Pod deletion unconfirmed; read the current state before retrying'
kubectl --context "$context" -n kube-system rollout status "daemonset/$daemonset" --timeout=2m >/dev/null ||
  fail 'Traefik ServiceLB rollout did not complete'
for ((attempt=0; attempt<30; attempt++)); do
  if replacement=$(read_service_pod) &&
    [[ "$(jq -r .uid <<<"$replacement")" != "$(jq -r .uid <<<"$identity")" ]] &&
    pod=$(jq -er .name <<<"$replacement") &&
    target_ips=$(kubectl --context "$context" -n kube-system exec "$pod" -c lb-tcp-443 -- printenv DEST_IPS 2>/dev/null); then
    [[ ",$target_ips," == *",$node_ip,"* ]] || fail 'recreated ServiceLB still has a stale target IP'
    printf 'Kodex local ingress target reconciled: %s\n' "$node_ip"
    exit 0
  fi
  sleep 2
done
fail 'recreated ServiceLB target IP readback failed'
