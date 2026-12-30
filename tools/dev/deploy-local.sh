#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf 'Kodex local deployment failed: %s\n' "$*" >&2
  exit 1
}

usage() {
  printf '%s\n' \
    'Usage: deploy-local.sh --context <exact-context> --mode apply|readback' \
    '  --render <path> --state-directory <path> [--tls-mode local-ca|public-acme]' \
    '  [--security-profile protected|trusted-cluster] [--stage full|data|network|migrate|supply-chain|supply-chain-quiesce|builder-runtime|core|integration-egress|runtime-rbac]' \
    '  [--workload <exact-core-deployment|stt-tts-service|control-plane-migrate|control-plane-broker-bootstrap>]' >&2
}

context=""
mode=""
render=""
state_directory=""
tls_mode=local-ca
security_profile=protected
stage=full
selected_workload=""
while (($# > 0)); do
  case "$1" in
    --context) context=${2:-}; shift 2 ;;
    --mode) mode=${2:-}; shift 2 ;;
    --render) render=${2:-}; shift 2 ;;
    --state-directory) state_directory=${2:-}; shift 2 ;;
    --tls-mode) tls_mode=${2:-}; shift 2 ;;
    --security-profile) security_profile=${2:-}; shift 2 ;;
    --stage) stage=${2:-}; shift 2 ;;
    --workload) selected_workload=${2:-}; shift 2 ;;
    --help) usage; exit 0 ;;
    *) usage; fail "unsupported argument: $1" ;;
  esac
done

[[ -n "$context" ]] || fail 'exact Kubernetes context is required'
case "$mode" in apply|readback) ;; *) fail 'mode is invalid' ;; esac
case "$tls_mode" in local-ca|public-acme) ;; *) fail 'development TLS mode is invalid' ;; esac
case "$security_profile" in protected|trusted-cluster) ;; *) fail 'security profile is invalid' ;; esac
case "$stage" in full|data|network|migrate|supply-chain|supply-chain-quiesce|builder-runtime|core|integration-egress|runtime-rbac) ;; *) fail 'deployment stage is invalid' ;; esac
[[ "$stage" == full || "$security_profile" == trusted-cluster ]] || fail 'data stage requires trusted-cluster'
[[ "$security_profile" == protected || "$stage" != full ]] || fail 'trusted-cluster full stage is not implemented yet'
if [[ -n "$selected_workload" ]]; then
  if [[ "$stage" == migrate ]]; then
    [[ "$selected_workload" == control-plane-migrate || "$selected_workload" == control-plane-broker-bootstrap ]] ||
      fail 'migration workload selection requires control-plane-migrate or control-plane-broker-bootstrap'
  else
    [[ "$stage" == core && "$selected_workload" =~ ^(control-plane|control-api-gateway|staff-control-center|egress-gateway|secret-broker|automation-scheduler|integration-gateway|interaction-gateway|integration-synthetic|email-bridge|stt-tts-service|clamav-db-updater|session-archive|artifact-retention)$ ]] ||
      fail 'workload selection requires an exact core deployment'
  fi
fi
[[ -f "$render" && -s "$render" && ! -L "$render" ]] || fail 'local render is invalid'
[[ "$state_directory" == /* && "$state_directory" != / && -d "$state_directory" &&
  ! -L "$state_directory" ]] || fail 'state directory is invalid'
for command_name in docker jq kubectl openssl sha256sum yq python3; do
  command -v "$command_name" >/dev/null 2>&1 || fail "$command_name is required"
done
[[ "${context,,}" != *prod* && "${context,,}" != *production* ]] ||
  fail 'production context is forbidden'

namespace=kodex-system
runtime_namespace=kodex-runtime
script_directory=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
object_storage_secret_name=""
temporary_directory=$(mktemp -d)
kubectl_binary=$(command -v kubectl)
kubectl_home=${HOME:-}
[[ "$kubectl_home" == /* && -d "$kubectl_home" ]] || fail 'explicit HOME is required for local Kubernetes access'
# Discovery/cache не создаются внутри source checkout при очищенном env.
kubectl() {
  env HOME="$kubectl_home" "$kubectl_binary" --context="$context" \
    --cache-dir="$temporary_directory/kubectl-cache" "$@"
}
image_admission_controller_restore_replicas=""
image_admission_policy_owner_coherent=true
# Подстановки exact локальных имён выполняются только на приватной копии:
# исходный проверенный render может одновременно читать другой readback.
render_input=$render
render="$temporary_directory/render.yaml"
cp -- "$render_input" "$render"
chmod 0600 "$render"

cleanup_on_exit() {
  if [[ -n "$image_admission_controller_restore_replicas" &&
    "$image_admission_policy_owner_coherent" == true ]]; then
    kubectl -n "$namespace" scale deployment/image-admission-controller \
      --replicas="$image_admission_controller_restore_replicas" >/dev/null 2>&1 || true
  fi
  rm -rf -- "$temporary_directory"
}
trap cleanup_on_exit EXIT
[[ "$(kubectl config current-context)" == "$context" ]] || fail 'Kubernetes context mismatch'

# Проверяем переход каталога только при применении Deployment базового egress.
if [[ "$mode" == apply ]] && { [[ "$stage" == full ]] ||
  [[ "$stage" == core && ( -z "$selected_workload" || "$selected_workload" == egress-gateway ) ]]; }; then
  python3 -B "$script_directory/../install/model-provider.py" check-installation --render "$render" \
    --context "$context" || fail 'model provider deployment boundary rejected'
fi

filter_render() {
  local name=$1 expression=$2 output
  output="$temporary_directory/$name.yaml"
  yq "$expression" "$render" >"$output"
  [[ -s "$output" ]] || fail "local deployment phase is empty: $name"
  printf '%s' "$output"
}

canonical_runtime_admission_specs() {
  # Утверждённые Kubernetes v1 defaults, не удаление отличающихся live полей.
  jq -scS 'map(
    if .matchConstraints != null then
      .matchConstraints |= (
        .matchPolicy //= "Equivalent" |
        .namespaceSelector //= {} | .objectSelector //= {} |
        (.resourceRules[]?, .excludeResourceRules[]?) |= (.scope //= "*")
      )
    elif .matchResources != null then
      .matchResources |= (
        .matchPolicy //= "Equivalent" |
        .namespaceSelector //= {} | .objectSelector //= {} |
        (.resourceRules[]?, .excludeResourceRules[]?) |= (.scope //= "*")
      )
    else . end
  )'
}

# CP владеет поколением OpenAPI egress-policy. Локальный apply Deployment
# сохраняет его exact live-поля вместо попытки вернуть bootstrap generation 1.
preserve_live_egress_projection() {
  local output=$1 live="$temporary_directory/egress-live.json" \
    live_service="$temporary_directory/egress-service-live.json" \
    live_network_policy="$temporary_directory/egress-network-policy-live.json" \
    updated="$temporary_directory/egress-updated.yaml"
  local projection_targets
  projection_targets=$(yq -N -r '
    select(
      (.kind == "Deployment" and .metadata.name == "egress-gateway") or
      (.kind == "Service" and .metadata.name == "egress-gateway-openapi") or
      (.kind == "NetworkPolicy" and .metadata.name == "egress-gateway-integration-destinations")
    ) | .metadata.name
  ' "$output")
  [[ -n "$projection_targets" ]] || return 0
  kubectl -n "$namespace" get deployment/egress-gateway --ignore-not-found -o json >"$live" ||
    fail 'local egress Deployment discovery failed'
  [[ -s "$live" ]] || return 0
  jq -e '
    .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
    .metadata.labels["kodex.dev/local-profile"] == "hot-reload" and
    .metadata.labels["kodex.dev/security-profile"] == "trusted-cluster" and
    (.spec.template.metadata.annotations["kodex.dev/integration-egress-generation"] as $generation |
      ($generation | test("^[1-9][0-9]*$")) and
      .spec.template.metadata.labels["kodex.dev/integration-egress-generation"] == $generation) and
    (.spec.template.metadata.annotations["kodex.dev/integration-egress-source-digest"] | test("^[a-f0-9]{64}$")) and
    ([.spec.template.spec.containers[] | select(.name == "egress-gateway") |
      .env[] | select(.name == "EGRESS_GATEWAY_INTEGRATION_POLICY_DIGEST") | .value] as $digests |
      ($digests | length) == 1 and ($digests[0] | test("^[a-f0-9]{64}$")) and
      ([.spec.template.spec.volumes[] | select(.name == "integration-policy") | .configMap.name] ==
        ["egress-gateway-integration-" + $digests[0][:24]]))
  ' "$live" >/dev/null || fail 'live egress projection is not exact and owner-controlled'
  local policy_name
  policy_name=$(jq -r '.spec.template.spec.volumes[] | select(.name == "integration-policy") | .configMap.name' "$live")
  kubectl -n "$namespace" get "configmap/$policy_name" -o json | jq -e '
    .immutable == true and .metadata.labels["app.kubernetes.io/name"] == "egress-gateway" and
    .metadata.labels["app.kubernetes.io/component"] == "platform-egress" and
    (.data["integration-policy.json"] | fromjson | .generation | type == "number")
  ' >/dev/null || fail 'live egress immutable policy readback failed'
  local expected_digest actual_digest
  expected_digest=$(jq -r '.spec.template.spec.containers[] | select(.name == "egress-gateway") |
    .env[] | select(.name == "EGRESS_GATEWAY_INTEGRATION_POLICY_DIGEST") | .value' "$live")
  actual_digest=$(kubectl -n "$namespace" get "configmap/$policy_name" -o json |
    jq -j '.data["integration-policy.json"]' | sha256sum | awk '{print $1}')
  [[ "$actual_digest" == "$expected_digest" ]] || fail 'live egress policy digest changed'
  kubectl -n "$namespace" get service/egress-gateway-openapi -o json >"$live_service" ||
    fail 'local egress Service discovery failed'
  kubectl -n "$namespace" get networkpolicy/egress-gateway-integration-destinations -o json >"$live_network_policy" ||
    fail 'local egress NetworkPolicy discovery failed'
  jq -e --arg generation "$(jq -r '.spec.template.metadata.annotations["kodex.dev/integration-egress-generation"]' "$live")" '
    .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
    .metadata.labels["kodex.dev/local-profile"] == "hot-reload" and
    .metadata.labels["kodex.dev/security-profile"] == "trusted-cluster" and
    .spec.selector["app.kubernetes.io/name"] == "egress-gateway" and
    .spec.selector["app.kubernetes.io/component"] == "platform-egress" and
    .spec.selector["kodex.dev/integration-egress-generation"] == $generation
  ' "$live_service" >/dev/null || fail 'live egress Service projection is not exact'
  jq -e '
    .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
    .metadata.labels["kodex.dev/local-profile"] == "hot-reload" and
    .metadata.labels["kodex.dev/security-profile"] == "trusted-cluster" and
    .spec.podSelector.matchLabels["app.kubernetes.io/name"] == "egress-gateway" and
    .spec.podSelector.matchLabels["app.kubernetes.io/component"] == "platform-egress" and
    ((.spec | has("egress") | not) or (.spec.egress | type == "array"))
  ' "$live_network_policy" >/dev/null || fail 'live egress NetworkPolicy projection is not exact'
  yq -N -o=json -I=0 '.' "$output" | jq -s \
    --slurpfile live "$live" \
    --slurpfile liveService "$live_service" \
    --slurpfile liveNetworkPolicy "$live_network_policy" '
    ($live[0].spec.template) as $template |
    ($template.spec.containers[] | select(.name == "egress-gateway") |
      .env[] | select(.name == "EGRESS_GATEWAY_INTEGRATION_POLICY_DIGEST")) as $policyEnv |
    ($template.spec.volumes[] | select(.name == "integration-policy")) as $policyVolume |
    .[] | if .kind == "Deployment" and .metadata.name == "egress-gateway" then
      .spec.template.metadata.annotations["kodex.dev/integration-egress-generation"] =
        $template.metadata.annotations["kodex.dev/integration-egress-generation"] |
      .spec.template.metadata.annotations["kodex.dev/integration-egress-source-digest"] =
        $template.metadata.annotations["kodex.dev/integration-egress-source-digest"] |
      .spec.template.metadata.labels["kodex.dev/integration-egress-generation"] =
        $template.metadata.labels["kodex.dev/integration-egress-generation"] |
      .spec.template.spec.containers |= map(if .name == "egress-gateway" then
        .env |= map(if .name == "EGRESS_GATEWAY_INTEGRATION_POLICY_DIGEST" then $policyEnv else . end)
      else . end) |
      .spec.template.spec.volumes |= map(if .name == "integration-policy" then $policyVolume else . end)
    elif .kind == "Service" and .metadata.name == "egress-gateway-openapi" then
      .spec.selector = $liveService[0].spec.selector
    elif .kind == "NetworkPolicy" and .metadata.name == "egress-gateway-integration-destinations" then
      # Kubernetes canonicalizes an empty deny-all egress list by omitting the
      # field from live JSON. Restore the equivalent explicit list expected by
      # the rendered manifest instead of writing null back into the resource.
      .spec.egress = ($liveNetworkPolicy[0].spec.egress // [])
    else . end
  ' | yq -p=json -P >"$updated" || fail 'local egress projection preservation failed'
  # JSON→YAML roundtrip не должен превращать строковые env вроде "off" в bool.
  yq -i '
    (select(.kind == "Deployment") | .spec.template.spec |
      (.initContainers[]?, .containers[]?) | .env[]? |
      select(has("value")) | .value) style="double"
  ' "$updated"
  mv -- "$updated" "$output"
}

# Старые локальные запуски меняли cache-volume обычным kubectl patch, поэтому
# поле оставалось у случайного field manager и блокировало следующий trusted
# render после переноса state directory. Забираем только exact hostPath после
# проверки принадлежности Deployment локальному профилю.
reconcile_frontend_cache_field_ownership() {
  local output=$1 desired live
  desired=$(yq -N -r '
    select(.kind == "Deployment" and .metadata.name == "staff-control-center") |
    .spec.template.spec.volumes[] | select(.name == "dev-node-modules") | .hostPath.path
  ' "$output")
  [[ -n "$desired" ]] || return 0
  [[ "$desired" == "$state_directory"/cache/frontend-v1/*/node_modules ]] ||
    fail 'rendered frontend cache path is outside the trusted local state directory'
  live=$(kubectl -n "$namespace" get deployment/staff-control-center --ignore-not-found -o json) ||
    fail 'local frontend Deployment discovery failed'
  [[ -n "$live" ]] || return 0
  jq -e '
    .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
    .metadata.labels["kodex.dev/local-profile"] == "hot-reload" and
    .metadata.labels["kodex.dev/security-profile"] == "trusted-cluster"
  ' <<<"$live" >/dev/null || fail 'live frontend Deployment is not owned by the trusted local profile'
  jq -n --arg path "$desired" '{
    apiVersion:"apps/v1",
    kind:"Deployment",
    metadata:{name:"staff-control-center",namespace:"kodex-system"},
    spec:{template:{spec:{volumes:[{
      name:"dev-node-modules",
      hostPath:{path:$path,type:"Directory"}
    }]}}}
  }' | kubectl apply --server-side --force-conflicts \
    --field-manager=kodex-local-cache-migration -f - >/dev/null
}

apply_render() {
  local name=$1 expression=$2 output
  output=$(filter_render "$name" "$expression")
  if [[ "$security_profile" == trusted-cluster ]]; then
    verify_local_resource_ownership "$output"
    preserve_live_egress_projection "$output"
    reconcile_frontend_cache_field_ownership "$output"
    kubectl apply --server-side --field-manager=kodex-local-dev -f "$output" >/dev/null
    return
  fi
  bash "$script_directory/migrate-worker-grant-strategy.sh" "$output"
  kubectl apply --server-side --force-conflicts --field-manager=kodex-local-dev -f "$output" >/dev/null
}

verify_local_resource_ownership() {
  python3 - "$1" "$context" <<'PY'
import json
import subprocess
import sys
import yaml
for resource in yaml.safe_load_all(open(sys.argv[1])):
    if not resource:
        continue
    metadata = resource['metadata']
    command = ['kubectl', '--context', sys.argv[2], 'get', resource['kind'], metadata['name'],
               '--ignore-not-found', '--show-managed-fields', '-o', 'json']
    if metadata.get('namespace'):
        command.extend(['-n', metadata['namespace']])
    current = subprocess.run(command, check=True, capture_output=True).stdout
    if not current:
        continue
    current_metadata = json.loads(current)['metadata']
    labels = current_metadata.get('labels', {})
    local_labels = labels.get('app.kubernetes.io/part-of') == 'kodex' and labels.get('kodex.dev/local-profile') == 'hot-reload'
    local_created = labels.get('kodex.dev/security-profile') == 'trusted-cluster' and any(
        entry.get('manager') == 'kodex-local-dev' and entry.get('operation') == 'Apply'
        for entry in current_metadata.get('managedFields', []))
    if not (local_labels or local_created):
        raise SystemExit('Existing resource ownership mismatch: ' + resource['kind'] + '/' + metadata['name'])
PY
}

cleanup_local_frontend_transport() {
  kubectl get customresourcedefinition/serverstransports.traefik.io >/dev/null 2>&1 || return 0
  kubectl -n "$namespace" delete \
    serverstransport.traefik.io/staff-control-center \
    --ignore-not-found --wait=true --timeout=2m >/dev/null ||
    fail 'obsolete local frontend ServersTransport cleanup failed'
}

readback_local_frontend_transport() {
  kubectl get customresourcedefinition/serverstransports.traefik.io >/dev/null 2>&1 || return 0
  if kubectl -n "$namespace" get \
    serverstransport.traefik.io/staff-control-center >/dev/null 2>&1; then
    fail 'obsolete local frontend ServersTransport is still present'
  fi
  kubectl -n "$namespace" get \
    serverstransport.traefik.io/control-api-gateway -o json | jq -e '
      .spec.serverName == "control-api-gateway.kodex-system.svc" and
      .spec.insecureSkipVerify == false and
      .spec.rootCAs == [{secret:"control-api-gateway-public-tls-material"}] and
      ((.spec.rootCAsSecrets // []) | length) == 0
    ' >/dev/null || fail 'local Control API ServersTransport readback failed'
  kubectl -n "$namespace" get service/control-api-gateway -o json | jq -e '
    .metadata.annotations["traefik.ingress.kubernetes.io/service.serverstransport"] ==
      "kodex-system-control-api-gateway@kubernetescrd"
  ' >/dev/null || fail 'local Control API Service transport readback failed'
  kubectl -n "$namespace" get ingress/staff-control-center-api -o json | jq -e '
    .spec.rules[0].http.paths == [{
      path:"/api/v1",pathType:"Prefix",
      backend:{service:{name:"control-api-gateway",port:{name:"https"}}}
    }] and
    .metadata.annotations["traefik.ingress.kubernetes.io/router.middlewares"] ==
      "kodex-system-oauth2-control-center-auth@kubernetescrd"
  ' >/dev/null || fail 'local Control API direct Ingress readback failed'
  kubectl -n "$namespace" get ingress/staff-control-center -o json | jq -e '
    .metadata.annotations["traefik.ingress.kubernetes.io/router.middlewares"] ==
      "kodex-system-oauth2-control-center-chain@kubernetescrd,kodex-system-staff-control-center-retry@kubernetescrd"
  ' >/dev/null || fail 'local frontend middleware Ingress readback failed'
  kubectl -n "$namespace" get middleware.traefik.io/staff-control-center-retry -o json | jq -e '
    .spec.retry == {attempts:4,initialInterval:"100ms"}
  ' >/dev/null || fail 'local frontend retry Middleware readback failed'
}

apply_image_admission_crd() {
  local output="$temporary_directory/image-admission-crd.yaml"
  yq 'select(.kind == "CustomResourceDefinition" and
    .metadata.name == "imageadmissionpolicyparameters.supplychain.kodex.dev")' \
    "$render" >"$output"
  [[ -s "$output" ]] || fail 'image admission policy CRD is absent from local render'
  kubectl apply --server-side --force-conflicts --field-manager=kodex-local-dev \
    -f "$output" >/dev/null
  kubectl wait --for=condition=Established \
    customresourcedefinition/imageadmissionpolicyparameters.supplychain.kodex.dev \
    --timeout=3m >/dev/null || fail 'image admission policy CRD is not Established'
  readback_local_image_admission_crd
}

canonical_image_admission_crd_spec() {
  # Только документированные defaults API v1; все прочие поля сохраняются.
  jq -scS 'map(.conversion //= {strategy:"None"} | .preserveUnknownFields //= false)'
}

readback_local_image_admission_crd() {
  local expected actual resource
  expected=$(yq -o=json -I=0 'select(.kind == "CustomResourceDefinition" and
    .metadata.name == "imageadmissionpolicyparameters.supplychain.kodex.dev") | .spec' \
    "$render" | canonical_image_admission_crd_spec) || fail 'image admission CRD source is invalid'
  [[ "$(jq -r length <<<"$expected")" == 1 ]] || fail 'image admission CRD registry is incomplete'
  resource=$(kubectl get customresourcedefinition/imageadmissionpolicyparameters.supplychain.kodex.dev -o json) ||
    fail 'image admission CRD readback failed'
  jq -e 'any(.status.conditions[]?; .type == "Established" and .status == "True")' \
    <<<"$resource" >/dev/null || fail 'image admission CRD is not Established'
  actual=$(jq -c .spec <<<"$resource" | canonical_image_admission_crd_spec) || fail 'image admission CRD spec is invalid'
  [[ "$actual" == "$expected" ]] || fail 'image admission CRD spec readback mismatch'
}

readback_local_quiesced_pods() {
  local uid=$1 workload=$2 selector=$3 pods=$4 replica_sets evicted proof jobs='[]' job name job_names
  jq -e '.items | type == "array"' <<<"$pods" >/dev/null ||
    fail 'supply-chain quiesce Pod inventory is invalid'
  if jq -e '.items | length == 0' <<<"$pods" >/dev/null; then return 0; fi
  replica_sets=$(kubectl -n "$namespace" get replicasets -l "$selector" -o json) ||
    fail 'supply-chain quiesce ReplicaSet inventory is unavailable'
  job_names=$(jq -r '[.items[].metadata.ownerReferences[]? | select(.controller == true and .kind == "Job") |
    .name] | unique[]' <<<"$pods") || fail 'supply-chain quiesce Job references are invalid'
  if [[ -n "$job_names" ]]; then
    [[ "$workload" == control-plane ]] || fail 'supply-chain quiesce Job owner is unsupported'
    while IFS= read -r name; do
      [[ "$name" =~ ^control-plane-(migrate|broker-bootstrap)-[a-f0-9]{12}$ ]] ||
        fail 'supply-chain quiesce Job name is unsupported'
      job=$(kubectl -n "$namespace" get "job/$name" -o json) ||
        fail 'supply-chain quiesce Job owner is unavailable'
      jobs=$(printf '%s\n%s\n' "$jobs" "$job" | jq -sc '.[0] + [.[1]]') ||
        fail 'supply-chain quiesce Job owner is invalid'
    done <<<"$job_names"
    printf '%s\n%s\n' "$pods" "$jobs" | jq -sc '{pods:.[0].items,jobs:.[1]}' |
      python3 "$script_directory/prove-k3d-evicted-pods.py" validate-terminal-jobs control-plane \
        >/dev/null 2>/dev/null || fail 'supply-chain quiesce terminal Job owner proof failed'
  fi
  if ! jq -e --arg uid "$uid" --arg workload "$workload" --arg namespace "$namespace" \
    --arg selector "$selector" --slurpfile sets <(printf '%s' "$replica_sets") \
    --slurpfile jobs <(printf '%s' "$jobs") '
    def controller: [.metadata.ownerReferences[]? | select(.controller == true)];
    def stopped($spec; $statuses; $regular_init):
      ($spec // []) as $containers | ($statuses // []) as $states |
      ($containers | type == "array") and ($states | type == "array") and
      all($containers[]; .name | type == "string" and test("^[a-z0-9]([a-z0-9-]*[a-z0-9])?$")) and
      ([$containers[].name] | sort) == ([$states[].name] | sort) and
      ([$containers[].name] | unique | length) == ($containers | length) and
      all($states[]; . as $state |
        (.ready == false or ($regular_init and .ready == true and .started == false and
          .state.terminated.reason == "Completed" and .state.terminated.exitCode == 0 and
          any($containers[]; .name == $state.name and .restartPolicy == null))) and
        (.started == null or .started == false) and
        (.state | type == "object" and keys == ["terminated"]) and
        (.state.terminated | type == "object") and
        (.state.terminated.reason == "Completed" or .state.terminated.reason == "Error" or
          .state.terminated.reason == "OOMKilled") and
        (.state.terminated.exitCode | type == "number" and floor == . and . >= 0) and
        (.state.terminated.finishedAt | type == "string" and
          test("^[1-9][0-9]{3}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\\.[0-9]+)?Z$")));
    ($selector | split(",") | map(split("=") | {key:.[0],value:.[1]}) | from_entries) as $labels |
    ($sets[0].items | type == "array") and
    all(.items[];
      .metadata.namespace == $namespace and
      (.metadata.uid | test("^[a-f0-9-]{36}$")) and
      (.metadata.labels as $actual | all($labels | to_entries[]; .value == $actual[.key])) and
      (.status.phase == "Succeeded" or .status.phase == "Failed") and
      (controller as $owners | ($owners | length) == 1 and
        (($owners[0].apiVersion == "batch/v1" and $owners[0].kind == "Job" and
          any($jobs[0][]; .metadata.uid == $owners[0].uid and .metadata.name == $owners[0].name and
            .metadata.namespace == $namespace)) or
        ($owners[0].apiVersion == "apps/v1" and $owners[0].kind == "ReplicaSet" and
        any($sets[0].items[];
          .metadata.namespace == $namespace and .metadata.uid == $owners[0].uid and
          .metadata.name == $owners[0].name and
          (controller as $parents | ($parents | length) == 1 and
            $parents[0].apiVersion == "apps/v1" and $parents[0].kind == "Deployment" and
            $parents[0].uid == $uid and $parents[0].name == $workload))))) and
      (.spec.containers | type == "array" and length > 0) and
      ((.status.phase == "Failed" and .status.reason == "Evicted" and
        any(.metadata.ownerReferences[]?; .controller == true and .kind == "ReplicaSet")) or
        ((.status.reason != "NodeLost" and .status.reason != "ContainerStatusUnknown") and
          stopped(.spec.containers; .status.containerStatuses; false) and
          stopped(.spec.initContainers; .status.initContainerStatuses; true) and
          stopped(.spec.ephemeralContainers; .status.ephemeralContainerStatuses; false))))
  ' <<<"$pods" >/dev/null; then return 1; fi
  evicted=$(jq -c '[.items[] | select(.status.phase == "Failed" and .status.reason == "Evicted") |
    {name:.metadata.name,uid:.metadata.uid,nodeName:.spec.nodeName}]' <<<"$pods") ||
    fail 'supply-chain Evicted Pod inventory is invalid'
  if jq -e 'length > 0' <<<"$evicted" >/dev/null; then
    [[ "${security_profile:-}" == trusted-cluster && "${stage:-}" == supply-chain-quiesce &&
      "$context" == k3d-kodex ]] || fail 'supply-chain Evicted Pod proof profile is unsupported'
    proof="$temporary_directory/evicted-pod-proof.json"
    # Только read-only native CRI proof; неизвестный runtime не повторяется 180 секунд.
    (umask 077
      HOME=/home/s KUBECONFIG=/home/s/.kube/config python3 "$script_directory/prove-k3d-evicted-pods.py" \
        --context "$context" --deployment "$workload" --deployment-uid "$uid" --selector "$selector" \
        --cache-directory "$temporary_directory/evicted-kubectl-cache" \
        <<<"$evicted" >"$proof" 2>"$temporary_directory/evicted-pod-proof.stderr"
    ) || fail 'supply-chain Evicted Pod process absence proof failed'
    jq -e --argjson count "$(jq length <<<"$evicted")" '
      . == {status:"PASS",code:"EVICTED_POD_PROCESSES_ABSENT",nodes:2,pods:$count,snapshots:2,
        targetSandboxes:0,targetContainers:0,targetTasks:0,orphanContainers:0,unresolvedTasks:0}
    ' "$proof" >/dev/null || fail 'supply-chain Evicted Pod process proof is invalid'
  fi
}

quiesce_local_supply_chain_workload() {
  local workload=$1 deployment uid resource_version replicas selector attempt stopped_spec pods final_pods inventory
  declare -gA supply_chain_quiesce_uids supply_chain_quiesce_specs
  case "$workload" in control-api-gateway|image-admission-controller|role-image-builder|runtime-controller|control-plane|artifact-retention) ;;
    *) fail 'supply-chain quiesce workload is invalid' ;; esac
  if [[ "$workload" == artifact-retention ]]; then
    # Первый запуск допускает только доказанное отсутствие exact Deployment и
    # его Pod/ReplicaSet consumers. Ошибка API и неизвестный inventory не absence.
    inventory=$(kubectl -n "$namespace" get deployments --field-selector metadata.name=artifact-retention -o json) ||
      fail 'artifact retention bootstrap Deployment inventory is unavailable'
    jq -e --arg namespace "$namespace" '
      (.kind == "List" or .kind == "DeploymentList") and
      (.metadata.continue // "") == "" and (.metadata.remainingItemCount // 0) == 0 and
      (.items | type == "array" and length <= 1) and
      all(.items[]; .kind == "Deployment" and .metadata.namespace == $namespace and
        .metadata.name == "artifact-retention")
    ' <<<"$inventory" >/dev/null || fail 'artifact retention bootstrap Deployment inventory is invalid'
    if jq -e '.items | length == 0' <<<"$inventory" >/dev/null; then
      [[ -z "${supply_chain_quiesce_retention_inventory:-}" ||
        "$supply_chain_quiesce_retention_inventory" == ABSENT ]] ||
        fail 'artifact retention bootstrap Deployment inventory changed'
      inventory=$(kubectl -n "$namespace" get replicasets,pods -l app.kubernetes.io/name=artifact-retention -o json) ||
        fail 'artifact retention bootstrap consumer inventory is unavailable'
      jq -e '(.kind == "List") and (.metadata.continue // "") == "" and
        (.metadata.remainingItemCount // 0) == 0 and (.items | type == "array" and length == 0)' \
        <<<"$inventory" >/dev/null || fail 'artifact retention bootstrap consumers are not absent'
      inventory=$(kubectl -n "$namespace" get deployments --field-selector metadata.name=artifact-retention -o json) ||
        fail 'artifact retention bootstrap final Deployment inventory is unavailable'
      jq -e '(.kind == "List" or .kind == "DeploymentList") and (.metadata.continue // "") == "" and
        (.metadata.remainingItemCount // 0) == 0 and (.items | type == "array" and length == 0)' \
        <<<"$inventory" >/dev/null || fail 'artifact retention bootstrap final Deployment inventory changed'
      supply_chain_quiesce_retention_inventory=ABSENT
      return
    fi
    [[ "${supply_chain_quiesce_retention_inventory:-EXISTS}" == EXISTS ]] ||
      fail 'artifact retention bootstrap Deployment inventory changed'
    supply_chain_quiesce_retention_inventory=EXISTS
  fi
  deployment=$(kubectl -n "$namespace" get "deployment/$workload" -o json) ||
    fail 'supply-chain quiesce Deployment is unavailable'
  jq -e --arg namespace "$namespace" --arg workload "$workload" '
    .metadata.namespace == $namespace and .metadata.name == $workload and
    .metadata.deletionTimestamp == null and
    (.metadata.uid | test("^[a-f0-9-]{36}$")) and
    (.metadata.resourceVersion | test("^[0-9]+$")) and
    .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
    .metadata.labels["kodex.dev/local-profile"] == "hot-reload" and
    .metadata.labels["kodex.dev/security-profile"] == "trusted-cluster" and
    (.spec.replicas == 0 or .spec.replicas == 1) and
    (.spec.selector.matchExpressions // [] | length) == 0 and
    (.spec.selector.matchLabels | type == "object" and length > 0) and
    all(.spec.selector.matchLabels | to_entries[];
      (.key | test("^[A-Za-z0-9./_-]+$")) and (.value | test("^[A-Za-z0-9._-]+$"))) and
    (.spec.template.metadata.labels as $labels |
      all(.spec.selector.matchLabels | to_entries[]; .value == $labels[.key]))
  ' <<<"$deployment" >/dev/null || fail 'supply-chain quiesce Deployment is not exactly owned'
  uid=$(jq -r .metadata.uid <<<"$deployment")
  resource_version=$(jq -r .metadata.resourceVersion <<<"$deployment")
  replicas=$(jq -r .spec.replicas <<<"$deployment")
  stopped_spec=$(jq -cS '.spec | .replicas = 0' <<<"$deployment")
  if [[ -n "${supply_chain_quiesce_uids[$workload]:-}" ]]; then
    [[ "${supply_chain_quiesce_uids[$workload]}" == "$uid" &&
      "${supply_chain_quiesce_specs[$workload]}" == "$stopped_spec" ]] ||
      fail 'supply-chain quiesce original Deployment changed'
  else
    supply_chain_quiesce_uids[$workload]=$uid
    supply_chain_quiesce_specs[$workload]=$stopped_spec
  fi
  selector=$(jq -r '.spec.selector.matchLabels | to_entries | sort_by(.key) |
    map(.key + "=" + .value) | join(",")' <<<"$deployment")
  if [[ "$mode" == apply && "$replicas" == 1 ]]; then
    kubectl -n "$namespace" scale "deployment/$workload" --replicas=0 \
      --current-replicas="$replicas" --resource-version="$resource_version" >/dev/null ||
      fail 'supply-chain quiesce scale precondition failed'
  fi
  for attempt in $(seq 1 180); do
    deployment=$(kubectl -n "$namespace" get "deployment/$workload" -o json) ||
      fail 'supply-chain quiesce Deployment readback failed'
    jq -e --arg uid "$uid" '.metadata.uid == $uid' <<<"$deployment" >/dev/null ||
      fail 'supply-chain quiesce Deployment identity changed'
    [[ "$(jq -cS '.spec | .replicas = 0' <<<"$deployment")" == "$stopped_spec" ]] ||
      fail 'supply-chain quiesce Deployment spec changed'
    if jq -e '(.spec.replicas == 0) and (.status.replicas // 0) == 0 and
      (.status.availableReplicas // 0) == 0' <<<"$deployment" >/dev/null; then
      pods=$(kubectl -n "$namespace" get pods -l "$selector" -o json) ||
        fail 'supply-chain quiesce Pod inventory is unavailable'
      # Исторический terminal Pod не читается как живой процесс только после
      # полного status/lineage proof; phase сам по себе недостаточен.
      if readback_local_quiesced_pods "$uid" "$workload" "$selector" "$pods"; then
        deployment=$(kubectl -n "$namespace" get "deployment/$workload" -o json) ||
          fail 'supply-chain quiesce final Deployment readback failed'
        jq -e --arg uid "$uid" '.metadata.uid == $uid and .metadata.deletionTimestamp == null and
          .spec.replicas == 0 and (.status.replicas // 0) == 0 and (.status.availableReplicas // 0) == 0' \
          <<<"$deployment" >/dev/null || fail 'supply-chain quiesce final Deployment identity changed'
        [[ "$(jq -cS .spec <<<"$deployment")" == "$stopped_spec" ]] ||
          fail 'supply-chain quiesce final Deployment spec changed'
        final_pods=$(kubectl -n "$namespace" get pods -l "$selector" -o json) ||
          fail 'supply-chain quiesce final Pod inventory is unavailable'
        # Kubelet может обновить terminal status или удалить уже доказанный Pod.
        # Принимается только subset тех же immutable identities/spec, не новый
        # UID или повторное исполнение. Свежий terminal/CRI proof обязателен.
        jq -e --slurpfile before <(printf '%s' "$pods") '
          def pin: {uid:.metadata.uid,name:.metadata.name,namespace:.metadata.namespace,
            labels:.metadata.labels,owners:.metadata.ownerReferences,spec,
            phase:.status.phase,reason:.status.reason};
          (.items | type == "array") and
          ($before[0].items | map(.metadata.uid) | unique | length) == ($before[0].items | length) and
          (.items | map(.metadata.uid) | unique | length) == (.items | length) and
          all(.items[]; pin as $current | any($before[0].items[]; pin == $current))
        ' <<<"$final_pods" >/dev/null ||
          fail 'supply-chain quiesce final Pod inventory changed'
        readback_local_quiesced_pods "$uid" "$workload" "$selector" "$final_pods" ||
          fail 'supply-chain quiesce final Pod process proof failed'
        # Native CRI proof ограничен своим budget; после него повторно fencing
        # Deployment исключает возобновление writer во время readback.
        deployment=$(kubectl -n "$namespace" get "deployment/$workload" -o json) ||
          fail 'supply-chain quiesce final Deployment readback failed'
        jq -e --arg uid "$uid" '.metadata.uid == $uid and .metadata.deletionTimestamp == null and
          .spec.replicas == 0 and (.status.replicas // 0) == 0 and (.status.availableReplicas // 0) == 0' \
          <<<"$deployment" >/dev/null || fail 'supply-chain quiesce final Deployment identity changed'
        [[ "$(jq -cS .spec <<<"$deployment")" == "$stopped_spec" ]] ||
          fail 'supply-chain quiesce final Deployment spec changed'
        return 0
      fi
    fi
    [[ "$mode" == apply && "$attempt" -lt 180 ]] || fail 'supply-chain quiesce Deployment did not stop'
    sleep 1
  done
  fail 'supply-chain quiesce Deployment did not stop'
}

require_idle_local_supply_chain_owner() {
  # Существующий repo-owned read-only SQL, без runtime credential или raw output.
  local output="$temporary_directory/supply-chain-owner-idle.json" pins
  command -v node >/dev/null 2>&1 || fail 'node is required for the owner idle check'
  (umask 077
    kubectl -n "$namespace" --request-timeout=30s exec -i kodex-postgresql-0 -- \
      psql -X -qAt -v ON_ERROR_STOP=1 -U postgres -d control_plane \
      <"$script_directory/supply-chain-owner-readback.sql" >"$output" \
      2>"$temporary_directory/supply-chain-owner-idle.stderr"
  ) || fail 'supply-chain owner idle read failed'
  node --input-type=module - "$output" "$script_directory/../release/runner-policy-model.mjs" <<'JS'
import { readFileSync, statSync } from 'node:fs';
import { pathToFileURL } from 'node:url';
try {
  const file = process.argv[2];
  const info = statSync(file);
  if (!info.isFile() || info.size > 16384) throw new Error();
  const { requireIdle } = await import(pathToFileURL(process.argv[3]));
  requireIdle(JSON.parse(readFileSync(file, 'utf8')));
} catch {
  process.stderr.write('Supply-chain fresh idle owner state required\n');
  process.exitCode = 1;
}
JS
  pins=$(jq -cS '{promotedArtifactCount,promotedPinsSHA256}' "$output") ||
    fail 'supply-chain published pins read failed'
  if [[ -n "${supply_chain_quiesce_promoted_pins:-}" ]]; then
    [[ "$supply_chain_quiesce_promoted_pins" == "$pins" ]] ||
      fail 'supply-chain published pins changed during quiesce'
  fi
  supply_chain_quiesce_promoted_pins=$pins
}

readback_local_supply_chain_configuration() {
  local expected actual
  expected=$(yq -o=json -I=0 'select(.kind == "ConfigMap" and
    .metadata.namespace == "kodex-system" and
    (.metadata.name == "control-plane-runtime" or .metadata.name == "kodex-platform-endpoints")) |
    {"name": .metadata.name, "data": .data, "binaryData": .binaryData, "immutable": .immutable}' \
    "$render" | jq -scS 'sort_by(.name)') || fail 'supply-chain configuration source is invalid'
  [[ "$(jq -r 'map(.name) | join(",")' <<<"$expected")" == control-plane-runtime,kodex-platform-endpoints ]] ||
    fail 'supply-chain configuration registry is incomplete'
  actual=$(kubectl -n "$namespace" get configmap/control-plane-runtime configmap/kodex-platform-endpoints -o json |
    jq -cS '[.items[] | {name:.metadata.name,data,binaryData,immutable}] | sort_by(.name)') ||
    fail 'supply-chain configuration readback failed'
  [[ "$actual" == "$expected" ]] || fail 'supply-chain configuration readback mismatch'
}

readback_local_claim_evidence_network() {
  local expected actual
  expected=$(yq -o=json -I=0 'select(.kind == "NetworkPolicy" and
    .metadata.namespace == "kodex-system" and
    (.metadata.name == "kodex-image-registry-evidence" or
     .metadata.name == "kodex-image-admission-claim-evidence-exact-path")) |
    {"name": .metadata.name, "spec": .spec}' "$render" |
    jq -scS 'map(.spec |= (.ingress //= [] | .egress //= [])) | sort_by(.name)') ||
    fail 'claim evidence network source is invalid'
  [[ "$(jq -r 'map(.name) | join(",")' <<<"$expected")" == kodex-image-admission-claim-evidence-exact-path,kodex-image-registry-evidence ]] ||
    fail 'claim evidence network registry is incomplete'
  actual=$(kubectl -n "$namespace" get networkpolicy/kodex-image-registry-evidence \
    networkpolicy/kodex-image-admission-claim-evidence-exact-path -o json |
    jq -cS '[.items[] | {name:.metadata.name,spec} | .spec |= (.ingress //= [] | .egress //= [])] | sort_by(.name)') ||
    fail 'claim evidence network readback failed'
  [[ "$actual" == "$expected" ]] || fail 'claim evidence network readback mismatch'
}

pause_local_image_admission_controller() {
  local controller replicas
  controller=$(kubectl -n "$namespace" get \
    deployment/image-admission-controller -o json 2>/dev/null || true)
  [[ -n "$controller" ]] || return 0
  jq -e --arg namespace "$namespace" '
    .metadata.namespace == $namespace and
    .metadata.name == "image-admission-controller" and
    .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
    .metadata.labels["kodex.dev/local-profile"] == "hot-reload" and
    ((.spec.replicas // 0) == 0 or (.spec.replicas // 0) == 1)
  ' <<<"$controller" >/dev/null ||
    fail 'image admission controller is not owned by the local Kodex profile'
  replicas=$(jq -er '.spec.replicas // 0' <<<"$controller")
  ((replicas > 0)) || return 0
  kubectl -n "$namespace" scale deployment/image-admission-controller \
    --replicas=0 >/dev/null || fail 'local image admission controller cannot be paused'
  image_admission_controller_restore_replicas=$replicas
  for attempt in $(seq 1 180); do
    controller=$(kubectl -n "$namespace" get \
      deployment/image-admission-controller -o json) ||
      fail 'paused local image admission controller is unavailable'
    if jq -e '
      (.spec.replicas // 0) == 0 and
      (.status.replicas // 0) == 0 and
      (.status.availableReplicas // 0) == 0
    ' <<<"$controller" >/dev/null; then
      return 0
    fi
    ((attempt < 180)) || fail 'local image admission controller did not stop'
    sleep 1
  done
}

require_empty_local_image_admission_runs() {
  # Обновление ABI не является terminal receipt: старую workspace не удаляем.
  local inventory
  inventory=$(kubectl -n "$namespace" get jobs,persistentvolumeclaims \
    -l 'app.kubernetes.io/name=kodex-image-admission,kodex.dev/image-admission-orchestrated=true' \
    -o json) || fail 'local image admission upgrade inventory is unavailable'
  jq -e '.items | type == "array" and length == 0' <<<"$inventory" >/dev/null ||
    fail 'local image admission upgrade requires an empty managed Job and workspace inventory'
}

handover_local_image_admission_pause() {
  [[ "$security_profile" == trusted-cluster ]] || return 0
  [[ "$context" == k3d-kodex && "$mode" == apply && ( "$stage" == supply-chain || "$stage" == full ) ]] || fail 'image admission pause handover profile is invalid'
  local controller desired location patch expected
  controller=$(kubectl -n "$namespace" get deployment/image-admission-controller --ignore-not-found --show-managed-fields=true -o json) || fail 'image admission pause handover read failed'
  [[ -n "$controller" ]] || return 0
  location=$(jq -c '[.spec.template.spec.containers | to_entries[] | select(.value.name == "image-admission-controller") |
    .key as $container | .value.env | to_entries[] | select(.value.name == "IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS") |
    {path:["template","spec","containers",$container,"env",.key,"value"], entry:.value}] |
    if length == 0 then null elif length == 1 and (.[0].entry == {name:"IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS",value:"true"} or
      .[0].entry == {name:"IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS",value:"false"}) then .[0] else error("invalid pause input") end' <<<"$controller") || fail 'image admission pause handover input is invalid'
  [[ "$location" != null && "$(jq -r '.entry.value' <<<"$location")" == true ]] || return 0
  desired=$(yq -o=json -I=0 'select(.kind == "Deployment" and .metadata.namespace == "kodex-system" and .metadata.name == "image-admission-controller") |
    .spec.template.spec.containers[] | select(.name == "image-admission-controller")' "$render" | jq -sre 'if length==1 and
    ([.[0].env[]? | select(.name=="IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS")] == [{name:"IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS",value:"false"}]) then .[0].image else error("invalid resume image") end') || fail 'image admission pause handover render is invalid'
  jq -e --arg image "$desired" --arg namespace "$namespace" '
    .metadata.name=="image-admission-controller" and .metadata.namespace==$namespace and
    (.metadata.uid|test("^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")) and (.metadata.resourceVersion|test("^[0-9]+$")) and
    .metadata.labels["app.kubernetes.io/part-of"]=="kodex" and .metadata.labels["kodex.dev/local-profile"]=="hot-reload" and
    .spec.replicas==0 and (.status.replicas//0)==0 and (.status.readyReplicas//0)==0 and (.status.availableReplicas//0)==0 and
    ([.spec.template.spec.containers[]|select(.name=="image-admission-controller")|.image]==[$image]) and
    ([.metadata.managedFields[]? | select(.fieldsV1["f:spec"]["f:template"]["f:spec"]["f:containers"]["k:{\"name\":\"image-admission-controller\"}"]["f:env"]["k:{\"name\":\"IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS\"}"]|has("f:value"))] |
      length==1 and (.[0] as $owner | $owner.fieldsType=="FieldsV1" and $owner.apiVersion=="apps/v1" and ($owner.subresource//"")=="" and
      (($owner.manager=="kubectl-patch" and $owner.operation=="Update") or ($owner.manager=="kodex-local-dev" and (["Update","Apply"]|index($owner.operation))!=null))))
  ' <<<"$controller" >/dev/null || fail 'image admission pause handover ownership is invalid'
  readback_local_control_plane_image_policy
  readback_local_supply_chain_deployment_inputs control-plane
  readback_local_supply_chain_deployment_inputs control-api-gateway
  require_empty_local_image_admission_runs
  patch=$(jq -c --argjson location "$location" '[{op:"test",path:"/metadata/uid",value:.metadata.uid},{op:"test",path:"/metadata/resourceVersion",value:.metadata.resourceVersion},
    {op:"test",path:"/spec",value:.spec},{op:"replace",path:("/spec/"+($location.path|map(tostring)|join("/"))),value:"false"}]' <<<"$controller")
  expected=$(jq -c --argjson location "$location" '.spec|setpath($location.path;"false")' <<<"$controller")
  kubectl -n "$namespace" patch deployment/image-admission-controller --type=json --field-manager=kodex-local-dev -p "$patch" >/dev/null || fail 'image admission pause handover CAS failed'
  kubectl -n "$namespace" get deployment/image-admission-controller -o json | jq -e --arg uid "$(jq -r '.metadata.uid' <<<"$controller")" --argjson expected "$expected" '.metadata.uid==$uid and .spec==$expected' >/dev/null || fail 'image admission pause handover readback failed'
}

require_local_image_admission_policy_upgrade() {
  [[ "$stage" == supply-chain || "$stage" == full ]] ||
    fail 'immutable image admission upgrade requires supply-chain or full activation'
  require_empty_local_image_admission_runs
}

readback_local_image_admission_controller_rbac() {
  local expected actual
  expected=$(yq -o=json -I=0 '
    select((.kind == "Role" or .kind == "RoleBinding") and
      .metadata.namespace == "kodex-system" and .metadata.name == "image-admission-controller") |
    {"kind": .kind, "rules": .rules, "roleRef": .roleRef, "subjects": .subjects}
  ' "$render" | jq -scS 'sort_by(.kind)')
  [[ "$(jq -r length <<<"$expected")" == 2 ]] ||
    fail 'image admission controller RBAC registry is incomplete'
  actual=$(kubectl -n "$namespace" get role/image-admission-controller \
    rolebinding/image-admission-controller -o json | jq -cS '
      [.items[] | {kind, rules, roleRef, subjects}] | sort_by(.kind)
    ') || fail 'image admission controller RBAC readback failed'
  [[ "$actual" == "$expected" ]] || fail 'image admission controller RBAC readback mismatch'
}

readback_local_supply_chain_deployment_inputs() {
  local workload=$1 expected actual
  # Это exact Deployment input/readiness gate, не доказательство ELF работающего CP.
  expected=$(WORKLOAD="$workload" yq -o=json -I=0 '
    select(.kind == "Deployment" and .metadata.namespace == "kodex-system" and
      .metadata.name == strenv(WORKLOAD)) | .spec.template
  ' "$render" | jq -scS '
    if length != 1 then error("deployment input is ambiguous") else .[0] end |
    {revision: .metadata.annotations["kodex.dev/source-revision"],
     content: .metadata.annotations["kodex.dev/source-content-sha256"],
     images: [.spec.containers[], .spec.initContainers[]? | {name,image}] | sort_by(.name)}
  ') || fail 'supply-chain Deployment source input is invalid'
  jq -e '(.revision | test("^[a-f0-9]{40}$")) and
    (.content | test("^[a-f0-9]{64}$"))' <<<"$expected" >/dev/null ||
    fail 'supply-chain Deployment source pins are absent'
  actual=$(kubectl -n "$namespace" get "deployment/$workload" -o json | jq -cS '
    if .status.observedGeneration != .metadata.generation or
      (.status.updatedReplicas // 0) != .spec.replicas or
      (.status.availableReplicas // 0) != .spec.replicas or
      (.status.replicas // 0) != .spec.replicas then error("deployment rollout is incomplete") else . end |
    .spec.template |
    {revision: .metadata.annotations["kodex.dev/source-revision"],
     content: .metadata.annotations["kodex.dev/source-content-sha256"],
     images: [.spec.containers[], .spec.initContainers[]? | {name,image}] | sort_by(.name)}
  ') || fail 'supply-chain Deployment input readback failed'
  [[ "$actual" == "$expected" ]] || fail 'supply-chain Deployment input readback mismatch'
}

require_local_artifact_retention_migration() {
  local output digest name
  # Не применяем миграцию из worker rollout: требуется завершённый exact Job
  # того же render, а прежний Completed Job с другим source не подходит.
  output=$(filter_render artifact-retention-migration '
    select(.kind == "Job" and .metadata.namespace == "kodex-system" and
      .metadata.name == "control-plane-migrate")
  ')
  yq -o=json -I=0 '.' "$output" | jq -se 'length == 1' >/dev/null ||
    fail 'artifact retention migration render is ambiguous'
  digest=$(sha256sum "$output" | awk '{print $1}')
  name="control-plane-migrate-${digest:0:12}"
  kubectl -n "$namespace" get "job/$name" -o json | jq -e --arg name "$name" --arg digest "$digest" '
    .kind == "Job" and .metadata.namespace == "kodex-system" and .metadata.name == $name and
    .metadata.deletionTimestamp == null and
    .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
    .metadata.labels["kodex.dev/local-profile"] == "hot-reload" and
    .metadata.labels["kodex.dev/security-profile"] == "trusted-cluster" and
    .metadata.annotations["kodex.dev/job-input-sha256"] == $digest and
    (.status.succeeded // 0) == 1 and (.status.active // 0) == 0 and
    any(.status.conditions[]?; .type == "Complete" and .status == "True") and
    all(.status.conditions[]?; .type != "Failed" or .status != "True")
  ' >/dev/null || fail 'artifact retention requires the completed exact control plane migration'
}

readback_local_artifact_retention() {
  local expected actual
  # Worker возобновляется только явно после forward migrations. Нулевой rollout
  # не считается Ready, а проверка source inputs не является доказательством ELF.
  expected=$(yq -o=json -I=0 '
    select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
      .metadata.name == "artifact-retention-runtime")
  ' "$render" | jq -scS 'if length == 1 then .[0] | {data,immutable} else error("retention configuration is ambiguous") end') ||
    fail 'artifact retention runtime configuration is invalid'
  actual=$(kubectl -n "$namespace" get configmap/artifact-retention-runtime -o json |
    jq -cS 'if .kind != "ConfigMap" or .metadata.namespace != "kodex-system" or
      .metadata.name != "artifact-retention-runtime" or .metadata.deletionTimestamp != null or
      .metadata.labels["app.kubernetes.io/part-of"] != "kodex" or
      .metadata.labels["kodex.dev/local-profile"] != "hot-reload" or
      .metadata.labels["kodex.dev/security-profile"] != "trusted-cluster"
      then error("retention configuration owner mismatch") else {data,immutable} end') ||
    fail 'artifact retention runtime configuration readback failed'
  [[ "$actual" == "$expected" ]] || fail 'artifact retention runtime configuration readback mismatch'
  WORKLOAD=artifact-retention yq -o=json -I=0 '
    select(.kind == "Deployment" and .metadata.namespace == "kodex-system" and
      .metadata.name == strenv(WORKLOAD)) | .spec.replicas
  ' "$render" | jq -se 'length == 1 and .[0] == 1' >/dev/null ||
    fail 'artifact retention rendered replica count is invalid'
  kubectl -n "$namespace" get deployment/artifact-retention -o json | jq -e '
    .metadata.namespace == "kodex-system" and .metadata.name == "artifact-retention" and
    .metadata.deletionTimestamp == null and
    .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
    .metadata.labels["kodex.dev/local-profile"] == "hot-reload" and
    .metadata.labels["kodex.dev/security-profile"] == "trusted-cluster" and
    .spec.replicas == 1 and .status.observedGeneration == .metadata.generation and
    .status.replicas == 1 and .status.updatedReplicas == 1 and
    .status.readyReplicas == 1 and .status.availableReplicas == 1
  ' >/dev/null || fail 'artifact retention worker is not exactly ready'
  readback_local_supply_chain_deployment_inputs artifact-retention
}

reconcile_local_immutable_image_admission_policy() {
  local desired current desired_digest current_digest
  desired=$(yq -o=json -I=0 '
    select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
      .metadata.name == "kodex-image-admission-policy")
  ' "$render")
  [[ -n "$desired" && "$desired" != null ]] ||
    fail 'local immutable image admission ConfigMap is absent'
  current=$(kubectl -n "$namespace" get \
    configmap/kodex-image-admission-policy -o json 2>/dev/null || true)
  if [[ -n "$current" ]]; then
    desired_digest=$(jq -Sc '{immutable,data,annotations:.metadata.annotations}' \
      <<<"$desired" | sha256sum | awk '{print $1}')
    current_digest=$(jq -Sc '{immutable,data,annotations:.metadata.annotations}' \
      <<<"$current" | sha256sum | awk '{print $1}')
    if [[ "$current_digest" != "$desired_digest" ]]; then
      jq -e '
        .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
        .metadata.labels["kodex.dev/local-profile"] == "hot-reload"
      ' <<<"$current" >/dev/null ||
        fail 'immutable image admission ConfigMap is not owned by the local Kodex profile'
      require_local_image_admission_policy_upgrade
      kubectl -n "$namespace" delete configmap/kodex-image-admission-policy \
        --wait=true --timeout=2m >/dev/null
    fi
  fi

  desired=$(yq -o=json -I=0 '
    select(.apiVersion == "supplychain.kodex.dev/v1alpha1" and
      .kind == "ImageAdmissionPolicyParameters" and
      .metadata.namespace == "kodex-system" and
      .metadata.name == "kodex-image-admission-policy")
  ' "$render")
  [[ -n "$desired" && "$desired" != null ]] ||
    fail 'local ImageAdmissionPolicyParameters is absent'
  current=$(kubectl -n "$namespace" get \
    imageadmissionpolicyparameters/kodex-image-admission-policy -o json 2>/dev/null || true)
  [[ -n "$current" ]] || return 0
  desired_digest=$(jq -Sc '.spec' <<<"$desired" | sha256sum | awk '{print $1}')
  current_digest=$(jq -Sc '.spec' <<<"$current" | sha256sum | awk '{print $1}')
  [[ "$current_digest" != "$desired_digest" ]] || return 0
  jq -e '
    .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
    .metadata.labels["kodex.dev/local-profile"] == "hot-reload"
  ' <<<"$current" >/dev/null ||
    fail 'immutable image admission policy is not owned by the local Kodex profile'
  require_local_image_admission_policy_upgrade
  kubectl -n "$namespace" delete \
    imageadmissionpolicyparameters/kodex-image-admission-policy \
    --wait=true --timeout=2m >/dev/null
}

reconcile_local_mutable_configmaps() {
  local name current
  while IFS= read -r name; do
    [[ -n "$name" ]] || continue
    current=$(kubectl -n "$namespace" get "configmap/$name" -o json 2>/dev/null || true)
    [[ -n "$current" ]] || continue
    jq -e '.immutable == true' <<<"$current" >/dev/null 2>&1 || continue
    jq -e '
      .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
      .metadata.labels["kodex.dev/local-profile"] == "hot-reload"
    ' <<<"$current" >/dev/null ||
      fail "immutable ConfigMap is not owned by the local Kodex profile: $name"
    kubectl -n "$namespace" delete "configmap/$name" --wait=true --timeout=2m >/dev/null
  done < <(yq -N -r '
    select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
      .immutable != true and
      .metadata.labels."app.kubernetes.io/part-of" == "kodex" and
      .metadata.labels."kodex.dev/local-profile" == "hot-reload") |
    .metadata.name
  ' "$render" | sort -u)
}

wait_for_pod_uid_replacement() {
  local pod=$1 previous_uid=$2 deadline=$((SECONDS + 180)) current current_uid
  while ((SECONDS < deadline)); do
    current=$(kubectl -n "$namespace" get "pod/$pod" -o json 2>/dev/null || true)
    if [[ -z "$current" ]]; then
      return
    fi
    current_uid=$(jq -r '.metadata.uid // ""' <<<"$current")
    if [[ -n "$current_uid" && "$current_uid" != "$previous_uid" ]]; then
      return
    fi
    sleep 1
  done
  kubectl -n "$namespace" get "pod/$pod" -o wide >&2 || true
  fail "local StatefulSet Pod retained its previous UID after deletion: $pod"
}

reconcile_local_statefulset_rollout() {
  local workload state current_revision update_revision pod pod_uid
  for workload in "$@"; do
    state=$(kubectl -n "$namespace" get "statefulset/$workload" -o json)
    current_revision=$(jq -r '.status.currentRevision // ""' <<<"$state")
    update_revision=$(jq -r '.status.updateRevision // ""' <<<"$state")
    [[ -n "$current_revision" && -n "$update_revision" &&
      "$current_revision" != "$update_revision" ]] || continue
    while IFS=$'\t' read -r pod pod_uid; do
      [[ -n "$pod" && -n "$pod_uid" ]] || continue
      kubectl -n "$namespace" delete "pod/$pod" --ignore-not-found --wait=false >/dev/null
      wait_for_pod_uid_replacement "$pod" "$pod_uid"
    done < <(kubectl -n "$namespace" get pods -o json | jq -r --arg workload "$workload" '
      .items[] |
      select(any(.metadata.ownerReferences[]?;
        .kind == "StatefulSet" and .name == $workload)) |
      [.metadata.name, .metadata.uid] | @tsv
    ')
  done
}

wait_job() {
  local name=$1 deadline=$((SECONDS + 900)) state
  while ((SECONDS < deadline)); do
    state=$(kubectl -n "$namespace" get "job/$name" -o json 2>/dev/null || true)
    if jq -e 'any(.status.conditions[]?; .type == "Complete" and .status == "True")' \
      <<<"$state" >/dev/null 2>&1; then
      return
    fi
    if jq -e 'any(.status.conditions[]?; .type == "Failed" and .status == "True")' \
      <<<"$state" >/dev/null 2>&1; then
      if [[ "$security_profile" == protected ]]; then
        kubectl -n "$namespace" logs "job/$name" --all-containers --tail=200 >&2 || true
      fi
      fail "local Job failed: $name"
    fi
    sleep 2
  done
  if [[ "$security_profile" == protected ]]; then
    kubectl -n "$namespace" logs "job/$name" --all-containers --tail=200 >&2 || true
  fi
  fail "local Job timed out: $name"
}

bootstrap_clamav_database() {
  local output="$temporary_directory/clamav-db-bootstrap.yaml" digest name state
  # shellcheck disable=SC2016 # $job is a yq variable, not a shell variable.
  yq 'select(.kind == "CronJob" and .metadata.name == "clamav-db-updater") |
    .spec.jobTemplate as $job |
    {
      "apiVersion":"batch/v1",
      "kind":"Job",
      "metadata":($job.metadata // {}),
      "spec":$job.spec
    } |
    .metadata.namespace = "kodex-system" |
    (.spec.template.spec.containers[] | select(.command[1] == "/etc/kodex-freshclam/update.sh")).env +=
      [{"name":"KODEX_CLAMAV_BOOTSTRAP","value":"true"}]
  ' "$render" >"$output"
  [[ -s "$output" ]] || fail 'ClamAV bootstrap Job source is absent'
  digest=$(sha256sum "$output" | awk '{print $1}')
  name="clamav-db-bootstrap-${digest:0:12}"
  JOB_NAME="$name" JOB_INPUT_DIGEST="$digest" yq -i '
    .metadata.name = strenv(JOB_NAME) |
    .metadata.labels."app.kubernetes.io/part-of" = "kodex" |
    .metadata.labels."kodex.dev/local-profile" = "hot-reload" |
    .metadata.labels."kodex.dev/security-profile" = "trusted-cluster" |
    .metadata.labels."kodex.dev/clamav-bootstrap" = "true" |
    .metadata.annotations."kodex.dev/job-input-sha256" = strenv(JOB_INPUT_DIGEST)
  ' "$output"
  state=$(kubectl -n "$namespace" get "job/$name" --ignore-not-found -o json) ||
    fail 'ClamAV bootstrap Job discovery failed'
  if [[ -n "$state" ]]; then
    jq -e '
      .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
      .metadata.labels["kodex.dev/local-profile"] == "hot-reload" and
      .metadata.labels["kodex.dev/security-profile"] == "trusted-cluster" and
      .metadata.labels["kodex.dev/clamav-bootstrap"] == "true"
    ' <<<"$state" >/dev/null || fail 'ClamAV bootstrap Job ownership mismatch'
    if jq -e 'any(.status.conditions[]?; .type == "Complete" and .status == "True")' \
      <<<"$state" >/dev/null; then
      return 0
    fi
    if jq -e 'any(.status.conditions[]?; .type == "Failed" and .status == "True")' \
      <<<"$state" >/dev/null; then
      kubectl -n "$namespace" delete "job/$name" --wait=true --timeout=2m >/dev/null ||
        fail 'failed ClamAV bootstrap Job cleanup failed'
    fi
  fi
  if ! kubectl -n "$namespace" get "job/$name" >/dev/null 2>&1; then
    verify_local_resource_ownership "$output"
    kubectl apply --server-side --field-manager=kodex-local-dev -f "$output" >/dev/null
  fi
  wait_job "$name"
}

verify_email_projection_generation() {
  local source_file="$temporary_directory/mail-current.json" expected actual
  expected=$(yq -r 'select(.kind == "ConfigMap" and .metadata.name == "kodex-dev-source-provenance") |
    .data.mailSourceSHA256' "$render")
  [[ "$expected" =~ ^[a-f0-9]{64}$ ]] || fail 'mail source provenance is missing'
  bash "$script_directory/read-local-mail-configuration.sh" "$source_file" || fail 'mail source readback failed'
  actual=$(jq -cS '.' "$source_file" | sha256sum | awk '{print $1}')
  [[ "$actual" == "$expected" ]] || fail 'mail source changed; regenerate the exact local render'
}

ensure_email_projection_secret() {
  local name=email-bridge-mailbox-projection state output expected acknowledgement created_uid="" actual_uid
  output="$temporary_directory/email-projection-bootstrap.yaml"
  expected="$temporary_directory/email-projection-bootstrap.json"
  state=$(kubectl -n "$namespace" get "secret/$name" --ignore-not-found --request-timeout=20s -o json) ||
    fail 'email projection Secret discovery failed'
  if [[ -z "$state" ]]; then
    yq 'select(.kind == "Secret" and .metadata.name == "email-bridge-mailbox-projection")' "$render" >"$output"
    yq -o=json -I=0 '.' "$output" >"$expected" || fail 'canonical email projection bootstrap is invalid'
    jq -s -e '
      length == 1 and .[0].apiVersion == "v1" and .[0].kind == "Secret" and
      .[0].metadata.namespace == "kodex-system" and
      .[0].metadata.labels."app.kubernetes.io/managed-by" == "control-plane" and
      .[0].metadata.uid == null and .[0].metadata.resourceVersion == null and
      (.[0].metadata.ownerReferences == null or .[0].metadata.ownerReferences == []) and
      .[0].type == "Opaque" and (.[0].immutable == null or .[0].immutable == false) and
      (.[0].data == null or .[0].data == {}) and
      (.[0].stringData | keys == ["mailboxes.json"]) and
      (.[0].stringData."mailboxes.json" | fromjson | .version == "email-bridge/v1")
    ' "$expected" >/dev/null 2>&1 || fail 'canonical email projection bootstrap is invalid'
    # Пустой bootstrap не применяется поверх опубликованного CP поколения.
    # Successful create закрепляет UID API-ответа до последующего GET.
    if acknowledgement=$(kubectl -n "$namespace" create --field-manager=kodex-local-dev --request-timeout=20s -f "$output" -o json 2>/dev/null); then
      jq -e --slurpfile expected "$expected" '
        ($expected | length) == 1 and .apiVersion == "v1" and .kind == "Secret" and
        .metadata.name == "email-bridge-mailbox-projection" and .metadata.namespace == "kodex-system" and
        .metadata.labels."app.kubernetes.io/managed-by" == "control-plane" and
        (.metadata.uid | type == "string" and length > 0) and
        .metadata.deletionTimestamp == null and
        (.metadata.ownerReferences == null or .metadata.ownerReferences == []) and
        .type == "Opaque" and (.immutable == null or .immutable == false) and
        (.data | keys == ["mailboxes.json"]) and
        .data."mailboxes.json" == ($expected[0].stringData."mailboxes.json" | @base64)
      ' <<<"$acknowledgement" >/dev/null 2>&1 || fail 'email projection Secret create ACK is invalid'
      created_uid=$(jq -er '.metadata.uid' <<<"$acknowledgement")
    fi
    # Unknown outcome допускает лишь прежний readback существующей проекции, без второго create.
    state=$(kubectl -n "$namespace" get "secret/$name" --request-timeout=20s -o json) ||
      fail 'email projection Secret readback failed'
  fi
  jq -e '
    .apiVersion == "v1" and .kind == "Secret" and .metadata.name == "email-bridge-mailbox-projection" and
    .metadata.namespace == "kodex-system" and
    .metadata.labels."app.kubernetes.io/managed-by" == "control-plane" and
    (.metadata.uid | type == "string" and length > 0) and
    .metadata.deletionTimestamp == null and
    (.metadata.ownerReferences == null or .metadata.ownerReferences == []) and
    .type == "Opaque" and (.immutable == null or .immutable == false) and
    (.data | keys == ["mailboxes.json"]) and (.data."mailboxes.json" | type == "string")
  ' <<<"$state" >/dev/null 2>&1 || fail 'email projection Secret ownership readback failed'
  actual_uid=$(jq -er '.metadata.uid' <<<"$state")
  [[ -z "$created_uid" || "$created_uid" == "$actual_uid" ]] || fail 'email projection Secret UID changed after create ACK'
}

apply_job() {
  local name=$1 output
  output="$temporary_directory/job-$name.yaml"
  JOB_NAME="$name" yq 'select(.kind == "Job" and .metadata.name == strenv(JOB_NAME))' \
    "$render" >"$output"
  [[ -s "$output" ]] || fail "local Job is absent: $name"
  if [[ "$security_profile" == trusted-cluster ]]; then
    local digest
    digest=$(sha256sum "$output" | awk '{print $1}')
    name="$name-${digest:0:12}"
    JOB_NAME="$name" JOB_INPUT_DIGEST="$digest" yq -i '
      .metadata.name = strenv(JOB_NAME) |
      .metadata.annotations."kodex.dev/job-input-sha256" = strenv(JOB_INPUT_DIGEST)
    ' "$output"
    verify_local_resource_ownership "$output"
    kubectl apply --server-side --field-manager=kodex-local-dev -f "$output" >/dev/null
    wait_job "$name"
    return
  fi
  kubectl -n "$namespace" delete "job/$name" --ignore-not-found --wait=true --timeout=3m >/dev/null
  kubectl apply --server-side --force-conflicts --field-manager=kodex-local-dev -f "$output" >/dev/null
  wait_job "$name"
}

wait_certificates() {
  local name
  while IFS= read -r name; do
    [[ -n "$name" ]] || continue
    kubectl -n "$namespace" wait --for=condition=Ready "certificate/$name" --timeout=5m >/dev/null ||
      fail "local Certificate is not ready: $name"
  done < <(yq -N -r 'select(.kind == "Certificate" and .metadata.namespace == "kodex-system") | .metadata.name' "$render" | sort -u)
  while IFS= read -r name; do
    [[ -n "$name" ]] || continue
    kubectl wait --for=condition=Synced "bundle/$name" --timeout=5m >/dev/null ||
      fail "local trust Bundle is not synced: $name"
  done < <(yq -N -r 'select(.kind == "Bundle") | .metadata.name' "$render" | sort -u)
}

ensure_seed_secrets() {
  local name output names existing
  names=$(yq -N -r 'select(.kind == "Secret") | .metadata.name' "$render" | sort -u) ||
    fail 'cannot enumerate local seed Secrets'
  while IFS= read -r name; do
    [[ -n "$name" ]] || continue
    existing=$(kubectl -n "$namespace" get "secret/$name" --ignore-not-found -o name 2>/dev/null) ||
      fail "cannot verify local seed Secret: $name"
    if [[ -n "$existing" ]]; then
      [[ "$existing" == "secret/$name" ]] || fail "unexpected local seed Secret identity: $name"
      continue
    fi
    output="$temporary_directory/secret-$name.yaml"
    SECRET_NAME="$name" yq 'select(.kind == "Secret" and .metadata.name == strenv(SECRET_NAME))' \
      "$render" >"$output"
    kubectl create --field-manager=kodex-local-dev -f "$output" >/dev/null
  done <<<"$names"
}

readback_local_object_storage_secret() {
  local state
  [[ -n "$object_storage_secret_name" ]] || fail 'local object storage Secret name is absent'
  state=$(kubectl -n "$namespace" get "secret/$object_storage_secret_name" -o json 2>/dev/null) ||
    fail 'local object storage Secret is absent'
  jq -e '
    .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
    .metadata.labels["app.kubernetes.io/name"] == "seaweedfs" and
    .metadata.labels["app.kubernetes.io/component"] == "object-storage" and
    .metadata.labels["kodex.dev/local-profile"] == "hot-reload" and
    .immutable == true and
    ((.data | keys | sort) ==
      (["access-key","bucket","endpoint","region","s3.json","secret-key"] | sort)) and
    ((.data.endpoint | @base64d) ==
      "http://seaweedfs-s3.kodex-system.svc.cluster.local:8333") and
    ((.data.region | @base64d) == "us-east-1") and
    ((.data.bucket | @base64d) == "kodex-artifacts") and
    ((.data["access-key"] | @base64d) | length == 32 and test("^[a-f0-9]+$")) and
    ((.data["secret-key"] | @base64d) | length == 64 and test("^[a-f0-9]+$")) and
    ((.data["s3.json"] | @base64d | fromjson) as $config |
      ($config.identities | length) == 1 and
      $config.identities[0].name == "control-plane" and
      ($config.identities[0].credentials | length) == 1 and
      $config.identities[0].credentials[0].accessKey ==
        (.data["access-key"] | @base64d) and
      $config.identities[0].credentials[0].secretKey ==
        (.data["secret-key"] | @base64d) and
      ($config.identities[0].actions | sort) ==
        (["Admin","List","Read","Tagging","Write"] | sort))
  ' <<<"$state" >/dev/null || fail 'local object storage Secret readback failed'
}

discover_local_object_storage_secret() {
  local state
  state=$(kubectl -n "$namespace" get secrets \
    -l 'kodex.dev/local-credential=object-storage' -o json) ||
    fail 'local object storage Secret discovery failed'
  object_storage_secret_name=$(jq -er '
    [.items[] | select(
      .immutable == true and
      .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
      .metadata.labels["kodex.dev/local-profile"] == "hot-reload"
    )] |
    if length == 1 then .[0].metadata.name
    elif length == 0 then error("local object storage Secret is absent")
    else error("multiple local object storage Secrets are present") end
  ' <<<"$state") || fail 'local object storage Secret discovery is ambiguous'
  readback_local_object_storage_secret
}

readback_session_archive_worker_secret() {
  local source runtime source_file="$temporary_directory/session-archive-source-secret.json"
  [[ -n "$object_storage_secret_name" ]] || fail 'session archive object storage Secret name is absent'
  source=$(kubectl -n "$namespace" get "secret/$object_storage_secret_name" -o json) ||
    fail 'session archive source object storage Secret is absent'
  runtime=$(kubectl -n "$runtime_namespace" get "secret/$object_storage_secret_name" -o json) ||
    fail 'session archive runtime object storage Secret is absent'
  printf '%s' "$source" >"$source_file"
  chmod 0600 "$source_file"
  jq -e --arg name "$object_storage_secret_name" --slurpfile source "$source_file" '
    .metadata.name == $name and .metadata.namespace == "kodex-runtime" and
    .metadata.labels["app.kubernetes.io/name"] == "session-archive" and
    .metadata.labels["app.kubernetes.io/component"] == "archive-worker" and
    .metadata.labels["kodex.dev/local-credential"] == "session-archive-object-storage" and
    .metadata.labels["kodex.dev/local-profile"] == "hot-reload" and
    .immutable == true and
    (.data | keys | sort) == (["access-key", "secret-key"] | sort) and
    .data["access-key"] == $source[0].data["access-key"] and
    .data["secret-key"] == $source[0].data["secret-key"]
  ' <<<"$runtime" >/dev/null || fail 'session archive runtime object storage Secret readback failed'
}

readback_session_archive() {
  local deployment expected_image endpoint_slices target_registry resource
  expected_image=$(yq -N -r '
    select(.kind == "Deployment" and .metadata.name == "session-archive") |
    .spec.template.spec.containers[] |
    select(.name == "session-archive") |
    .env[] |
    select(.name == "SESSION_ARCHIVE_WORKER_IMAGE") |
    .value
  ' "$render")
  [[ "$expected_image" =~ ^[a-z0-9][a-z0-9./:_-]*@sha256:[a-f0-9]{64}$ ]] ||
    fail 'rendered session archive worker image is invalid'

  deployment=$(kubectl -n "$namespace" get deployment/session-archive -o json) ||
    fail 'session archive Deployment is absent'
  jq -e --arg image "$expected_image" '
    .metadata.namespace == "kodex-system" and
    .spec.replicas == 1 and .status.readyReplicas == 1 and
    .spec.template.spec.serviceAccountName == "session-archive" and
    ([.spec.template.spec.containers[].name] | sort) ==
      (["internal-rpc-authority-issuer", "platform-worker-grant-agent", "session-archive"] | sort) and
    any(.spec.template.spec.containers[];
      .name == "session-archive" and
      .image == $image and .imagePullPolicy == "IfNotPresent" and
      any(.env[];
        .name == "SESSION_ARCHIVE_WORKER_IMAGE" and .value == $image))
  ' <<<"$deployment" >/dev/null || fail 'session archive Deployment readback failed'

  kubectl -n "$namespace" get configmap/session-archive-runtime -o json | jq -e '
    .metadata.namespace == "kodex-system" and
    .data.SESSION_ARCHIVE_WORKER_NAMESPACE == "kodex-runtime"
  ' >/dev/null || fail 'session archive exact worker namespace readback failed'

  for resource in serviceaccount/session-archive \
    networkpolicy/session-archive-default-deny \
    networkpolicy/session-archive-exact-paths \
    networkpolicy/session-archive-internal-rpc-authority-exact-paths; do
    kubectl -n "$namespace" get "$resource" >/dev/null 2>&1 ||
      fail "session archive controller resource is absent: $resource"
  done
  for resource in serviceaccount/session-archive-worker \
    role/session-archive-controller role/session-archive-worker \
    rolebinding/session-archive-controller rolebinding/session-archive-worker \
    networkpolicy/session-archive-worker-default-deny \
    networkpolicy/session-archive-worker-object-storage; do
    kubectl -n "$runtime_namespace" get "$resource" >/dev/null 2>&1 ||
      fail "session archive worker resource is absent: $resource"
  done
  readback_session_archive_worker_secret

  kubectl -n "$runtime_namespace" get role/session-archive-controller -o json | jq -e '
    ([.rules[] | {apiGroups:(.apiGroups | sort), resources:(.resources | sort), verbs:(.verbs | sort)}] | sort_by(.resources[0])) ==
    ([
      {apiGroups:[""], resources:["configmaps"], verbs:["create","delete","deletecollection"]},
      {apiGroups:[""], resources:["persistentvolumeclaims"], verbs:["create","delete","get"]},
      {apiGroups:[""], resources:["pods"], verbs:["list"]},
      {apiGroups:["batch"], resources:["jobs"], verbs:["create","delete","deletecollection","get","list"]}
    ] | sort_by(.resources[0]))
  ' >/dev/null || fail 'session archive controller runtime Role is broader than required'
  kubectl -n "$runtime_namespace" get role/session-archive-worker -o json | jq -e '
    (.rules | length) == 0
  ' >/dev/null || fail 'session archive worker received Kubernetes API permissions'
  kubectl -n "$runtime_namespace" get serviceaccount/session-archive-worker -o json | jq -e '
    .automountServiceAccountToken == false
  ' >/dev/null || fail 'session archive worker ServiceAccount token automount is enabled'
  kubectl -n "$runtime_namespace" get rolebinding/session-archive-controller -o json | jq -e '
    (.subjects | length) == 1 and .subjects[0].kind == "ServiceAccount" and
    .subjects[0].name == "session-archive" and .subjects[0].namespace == "kodex-system" and
    .roleRef.kind == "Role" and .roleRef.name == "session-archive-controller"
  ' >/dev/null || fail 'session archive controller cross-namespace RoleBinding is invalid'
  kubectl -n "$runtime_namespace" get rolebinding/session-archive-worker -o json | jq -e '
    (.subjects | length) == 1 and .subjects[0].kind == "ServiceAccount" and
    .subjects[0].name == "session-archive-worker" and .subjects[0].namespace == "kodex-runtime" and
    .roleRef.kind == "Role" and .roleRef.name == "session-archive-worker"
  ' >/dev/null || fail 'session archive worker RoleBinding is invalid'
  kubectl -n "$runtime_namespace" get networkpolicy/session-archive-worker-default-deny -o json | jq -e '
    .spec.podSelector.matchLabels["session-archive.kodex.dev/managed"] == "true" and
    (.spec.policyTypes | sort) == (["Egress","Ingress"] | sort) and
    ((.spec.ingress // []) | length) == 0 and ((.spec.egress // []) | length) == 0
  ' >/dev/null || fail 'session archive worker default-deny policy is invalid'
  kubectl -n "$runtime_namespace" get networkpolicy/session-archive-worker-object-storage -o json | jq -L "$script_directory/../lib" -e '
  include "runtime-boundaries";
    kodex_session_archive_storage_policy
  ' >/dev/null || fail 'session archive worker object-storage policy is invalid'

  kubectl auth can-i create jobs.batch -n "$runtime_namespace" \
    --as=system:serviceaccount:kodex-system:session-archive | grep -qx yes ||
    fail 'session archive controller cannot create runtime worker Jobs'
  if kubectl auth can-i create jobs.batch -n "$namespace" \
    --as=system:serviceaccount:kodex-system:session-archive | grep -qx yes; then
    fail 'session archive controller can create worker Jobs in kodex-system'
  fi
  if kubectl auth can-i list pods -n "$runtime_namespace" \
    --as=system:serviceaccount:kodex-runtime:session-archive-worker | grep -qx yes; then
    fail 'session archive worker can access the Kubernetes API'
  fi

  for resource in serviceaccount/session-archive-worker role/session-archive-controller \
    role/session-archive-worker rolebinding/session-archive-controller \
    rolebinding/session-archive-worker networkpolicy/session-archive-worker-default-deny \
    networkpolicy/session-archive-worker-object-storage; do
    if kubectl -n "$namespace" get "$resource" >/dev/null 2>&1; then
      fail "session archive worker resource leaked into kodex-system: $resource"
    fi
  done
  for resource in jobs configmaps; do
    kubectl -n "$namespace" get "$resource" \
      -l 'session-archive.kodex.dev/managed=true' -o json | jq -e '.items | length == 0' >/dev/null ||
      fail "session archive managed $resource leaked into kodex-system"
  done
  kubectl -n "$namespace" get persistentvolumeclaims -o json | jq -e '
    [.items[] | select(.metadata.name | startswith("runtime-session-"))] | length == 0
  ' >/dev/null || fail 'session archive session PVC leaked into kodex-system'

  target_registry=$(kubectl -n "$namespace" get \
    configmap/internal-rpc-authority-publisher-target-registry -o jsonpath='{.data.key-delivery-targets\.yaml}')
  yq -e '
    [.targets[] | select(
      .workload_id == "session-archive" and
      .service_account == "session-archive" and
      .startup_readback_required == true
    )] | length == 1
  ' <<<"$target_registry" >/dev/null || fail 'session archive authority target readback failed'

  endpoint_slices=$(kubectl -n "$namespace" get endpointslice \
    -l kubernetes.io/service-name=session-archive -o json)
  jq -e '
    any(.items[];
      any(.ports[]?; .name == "metrics" and .protocol == "TCP" and .port == 9090) and
      any(.endpoints[]?; .conditions.ready == true and (.addresses | length) > 0)
    )
  ' <<<"$endpoint_slices" >/dev/null || fail 'session archive EndpointSlice readback failed'
}

ensure_local_object_storage_secret() {
  local secret_directory="$temporary_directory/object-storage-secret" state manifest digest current current_digest
  state=$(kubectl -n "$namespace" get secrets \
    -l 'kodex.dev/local-credential=object-storage' -o json | jq -c '
      [.items[] | select(
        .immutable == true and
        ((.data["access-key"] | @base64d) | length == 32 and test("^[a-f0-9]+$")) and
        ((.data["secret-key"] | @base64d) | length == 64 and test("^[a-f0-9]+$"))
      )] |
      if length > 1 then error("multiple local object storage credentials")
      elif length == 1 then .[0] else empty end
    ')
  if [[ -z "$state" ]]; then
    state=$(kubectl -n "$namespace" get secret/kodex-external-s3 --ignore-not-found -o json 2>/dev/null) ||
      fail 'cannot verify legacy object storage Secret'
    if [[ -n "$state" ]] && ! jq -e '
      .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
      .metadata.labels["kodex.dev/local-profile"] == "hot-reload"
    ' <<<"$state" >/dev/null; then
      fail 'legacy object storage Secret is not owned by the local Kodex profile'
    fi
    if [[ -z "$state" ]] || ! jq -e '
      ((.data["access-key"] | @base64d) | length == 32 and test("^[a-f0-9]+$")) and
      ((.data["secret-key"] | @base64d) | length == 64 and test("^[a-f0-9]+$"))
    ' <<<"$state" >/dev/null 2>&1; then
      install -d -m 0700 "$secret_directory"
      printf '%s' "$(openssl rand -hex 16)" >"$secret_directory/access-key"
      printf '%s' "$(openssl rand -hex 32)" >"$secret_directory/secret-key"
      printf '%s' 'http://seaweedfs-s3.kodex-system.svc.cluster.local:8333' >"$secret_directory/endpoint"
      printf '%s' 'us-east-1' >"$secret_directory/region"
      printf '%s' 'kodex-artifacts' >"$secret_directory/bucket"
      jq -n --rawfile access_key "$secret_directory/access-key" \
        --rawfile secret_key "$secret_directory/secret-key" '
          {identities:[{name:"control-plane",credentials:[{
            accessKey:$access_key,secretKey:$secret_key
          }],actions:["Admin","Read","List","Tagging","Write"]}]}
        ' >"$secret_directory/s3.json"
      chmod 0600 "$secret_directory"/*
      state=$(kubectl -n "$namespace" create secret generic object-storage-candidate \
        --from-file=access-key="$secret_directory/access-key" \
        --from-file=secret-key="$secret_directory/secret-key" \
        --from-file=endpoint="$secret_directory/endpoint" \
        --from-file=region="$secret_directory/region" \
        --from-file=bucket="$secret_directory/bucket" \
        --from-file=s3.json="$secret_directory/s3.json" \
        --dry-run=client -o json)
    fi
    digest=$(jq -Sc '.data' <<<"$state" | sha256sum | awk '{print $1}')
    object_storage_secret_name="kodex-external-s3-local-${digest:0:16}"
    manifest=$(jq --arg name "$object_storage_secret_name" '
      .metadata = {name:$name,namespace:"kodex-system",labels:{
        "app.kubernetes.io/part-of":"kodex",
        "app.kubernetes.io/name":"seaweedfs",
        "app.kubernetes.io/component":"object-storage",
        "app.kubernetes.io/managed-by":"tools-dev",
        "kodex.dev/local-profile":"hot-reload",
        "kodex.dev/local-credential":"object-storage"
      }} | .immutable = true | del(.status)
    ' <<<"$state")
    current=$(kubectl -n "$namespace" get "secret/$object_storage_secret_name" --ignore-not-found -o json 2>/dev/null) ||
      fail 'cannot verify object storage Secret'
    if [[ -n "$current" ]]; then
      current_digest=$(jq -Sc '.data' <<<"$current" | sha256sum | awk '{print $1}')
      [[ "$current_digest" == "$digest" ]] || fail 'content-addressed object storage Secret differs'
    else
      kubectl create --field-manager=kodex-local-dev -f - <<<"$manifest" >/dev/null
    fi
  else
    object_storage_secret_name=$(jq -r '.metadata.name' <<<"$state")
  fi
  OBJECT_STORAGE_SECRET_NAME="$object_storage_secret_name" yq -i '
    (.. | select(tag == "!!str")) |=
      sub("^kodex-external-s3$"; strenv(OBJECT_STORAGE_SECRET_NAME))
  ' "$render"
  readback_local_object_storage_secret
}

ensure_session_archive_worker_secret() {
  local source manifest current source_digest current_digest stale names
  source=$(kubectl -n "$namespace" get "secret/$object_storage_secret_name" -o json) ||
    fail 'session archive source object storage Secret is absent'
  manifest=$(jq --arg name "$object_storage_secret_name" '
    {
      apiVersion:"v1",
      kind:"Secret",
      metadata:{
        name:$name,
        namespace:"kodex-runtime",
        labels:{
          "app.kubernetes.io/part-of":"kodex",
          "app.kubernetes.io/name":"session-archive",
          "app.kubernetes.io/component":"archive-worker",
          "app.kubernetes.io/managed-by":"tools-dev",
          "kodex.dev/local-profile":"hot-reload",
          "kodex.dev/local-credential":"session-archive-object-storage"
        }
      },
      immutable:true,
      type:"Opaque",
      data:{
        "access-key":.data["access-key"],
        "secret-key":.data["secret-key"]
      }
    }
  ' <<<"$source")
  source_digest=$(jq -Sc '.data' <<<"$manifest" | sha256sum | awk '{print $1}')
  current=$(kubectl -n "$runtime_namespace" get "secret/$object_storage_secret_name" --ignore-not-found -o json 2>/dev/null) ||
    fail 'cannot verify session archive runtime Secret'
  if [[ -n "$current" ]]; then
    current_digest=$(jq -Sc '.data' <<<"$current" | sha256sum | awk '{print $1}')
    [[ "$current_digest" == "$source_digest" ]] ||
      fail 'content-addressed session archive runtime Secret differs'
  else
    kubectl create --field-manager=kodex-local-dev -f - <<<"$manifest" >/dev/null
  fi
  names=$(kubectl -n "$runtime_namespace" get secrets \
    -l 'kodex.dev/local-credential=session-archive-object-storage' \
    -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}' 2>/dev/null) ||
    fail 'cannot enumerate session archive runtime Secrets'
  while IFS= read -r stale; do
    [[ -n "$stale" && "$stale" != "$object_storage_secret_name" ]] || continue
    kubectl -n "$runtime_namespace" delete "secret/$stale" --wait=true --timeout=2m >/dev/null
  done <<<"$names"
  readback_session_archive_worker_secret
}

cleanup_legacy_session_archive_worker_resources() {
  kubectl -n "$namespace" delete --ignore-not-found \
    serviceaccount/session-archive-worker \
    role/session-archive-controller role/session-archive-worker \
    rolebinding/session-archive-controller rolebinding/session-archive-worker \
    networkpolicy/session-archive-worker-default-deny \
    networkpolicy/session-archive-worker-object-storage >/dev/null
}

write_local_backup_controller_credentials() {
  local output=$1
  local s3_state="$temporary_directory/backup-controller-s3.json"
  local postgresql_state="$temporary_directory/backup-controller-postgresql.json"

  kubectl -n "$namespace" get "secret/$object_storage_secret_name" -o json >"$s3_state" ||
    fail 'local object storage Secret is unavailable for backup-controller'
  kubectl -n "$namespace" get secret/kodex-postgresql-runtime-credentials -o json \
    >"$postgresql_state" ||
    fail 'local PostgreSQL credentials are unavailable for backup-controller'
  chmod 0600 "$s3_state" "$postgresql_state"

  jq -n --slurpfile s3 "$s3_state" --slurpfile postgresql "$postgresql_state" '
    def secret($document; $key):
      ($document.data[$key] // error("required Secret key is absent")) |
      @base64d | rtrimstr("\n");
    ($s3[0]) as $storage |
    ($postgresql[0]) as $database |
    (secret($storage; "endpoint")) as $endpoint |
    (secret($storage; "region")) as $region |
    (secret($storage; "access-key")) as $accessKey |
    (secret($storage; "secret-key")) as $secretKey |
    (secret($storage; "bucket")) as $artifactBucket |
    if $endpoint != "http://seaweedfs-s3.kodex-system.svc.cluster.local:8333" or
      $region != "us-east-1" or $artifactBucket != "kodex-artifacts" or
      ($accessKey | length) == 0 or ($secretKey | length) == 0
    then error("local object storage contract is invalid")
    else {
      schemaVersion: 1,
      destination: {
        name: "backup-repository",
        endpoint: $endpoint,
        region: $region,
        bucket: "kodex-backups",
        accessKeyId: $accessKey,
        secretAccessKey: $secretKey,
        usePathStyle: true,
        allowInsecureLocal: true
      },
      databases: [
        {
          name: "control-plane",
          host: "kodex-postgresql.kodex-system.svc.cluster.local",
          port: 5432,
          database: "control_plane",
          user: "kodex_backup_reader",
          password: secret($database; "kodex_backup_reader"),
          tlsMode: "verify-full",
          tlsServerName: "kodex-postgresql.kodex-system.svc.cluster.local",
          caFile: "/var/run/secrets/kodex/backup-controller/tls/ca.pem",
          schemaKind: "goose"
        },
        {
          name: "internal-rpc-authority",
          host: "kodex-postgresql.kodex-system.svc.cluster.local",
          port: 5432,
          database: "internal_rpc_authority",
          user: "kodex_backup_reader",
          password: secret($database; "kodex_backup_reader"),
          tlsMode: "verify-full",
          tlsServerName: "kodex-postgresql.kodex-system.svc.cluster.local",
          caFile: "/var/run/secrets/kodex/backup-controller/tls/ca.pem",
          schemaKind: "goose"
        }
      ],
      objectStores: [
        {
          name: "artifacts",
          endpoint: $endpoint,
          region: $region,
          bucket: $artifactBucket,
          prefix: "organizations",
          accessKeyId: $accessKey,
          secretAccessKey: $secretKey,
          usePathStyle: true,
          allowInsecureLocal: true
        },
        {
          name: "session-archives",
          endpoint: $endpoint,
          region: $region,
          bucket: "kodex-session-archives",
          prefix: "session-archive/v3",
          accessKeyId: $accessKey,
          secretAccessKey: $secretKey,
          usePathStyle: true,
          allowInsecureLocal: true
        }
      ]
    } end
  ' >"$output" || fail 'build local backup-controller credentials'
  chmod 0600 "$output"
}

readback_local_backup_controller_secret() {
  local expected=$1 state actual expected_digest actual_digest
  state=$(kubectl -n "$namespace" get secret/backup-controller-credentials -o json 2>/dev/null) ||
    fail 'local backup-controller credentials Secret is absent'
  jq -e '
    .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
    .metadata.labels["app.kubernetes.io/name"] == "backup-controller" and
    .metadata.labels["app.kubernetes.io/managed-by"] == "tools-dev" and
    .metadata.labels["kodex.dev/local-profile"] == "hot-reload" and
    ((.data | keys) == ["credentials.json"])
  ' <<<"$state" >/dev/null || fail 'local backup-controller Secret metadata is invalid'
  actual="$temporary_directory/backup-controller-credentials-readback.json"
  jq -er '.data["credentials.json"] | @base64d' <<<"$state" >"$actual" ||
    fail 'local backup-controller Secret payload is unavailable'
  chmod 0600 "$actual"
  expected_digest=$(jq -Sc '.' "$expected" | sha256sum | awk '{print $1}')
  actual_digest=$(jq -Sc '.' "$actual" | sha256sum | awk '{print $1}')
  [[ "$actual_digest" == "$expected_digest" ]] ||
    fail 'local backup-controller Secret content readback failed'
}

ensure_local_backup_controller_secret() {
  local credentials="$temporary_directory/backup-controller-credentials.json" credentials_digest
  write_local_backup_controller_credentials "$credentials"
  credentials_digest=$(jq -Sc '.' "$credentials" | sha256sum | awk '{print $1}')
  [[ "$credentials_digest" =~ ^[a-f0-9]{64}$ ]] ||
    fail 'local backup-controller credentials digest is invalid'
  BACKUP_CONTROLLER_CREDENTIALS_DIGEST="$credentials_digest" yq -i '
    with(select(.kind == "Deployment" and .metadata.name == "backup-controller");
      .spec.template.metadata.annotations["kodex.dev/backup-credentials-sha256"] =
        strenv(BACKUP_CONTROLLER_CREDENTIALS_DIGEST)
    )
  ' "$render"
  kubectl -n "$namespace" create secret generic backup-controller-credentials \
    --from-file=credentials.json="$credentials" \
    --dry-run=client -o yaml |
    yq '
      .metadata.labels = {
        "app.kubernetes.io/part-of":"kodex",
        "app.kubernetes.io/name":"backup-controller",
        "app.kubernetes.io/component":"backup-job",
        "app.kubernetes.io/managed-by":"tools-dev",
        "kodex.dev/local-profile":"hot-reload"
      }
    ' |
    kubectl apply --server-side --force-conflicts --field-manager=kodex-local-dev -f - >/dev/null
  readback_local_backup_controller_secret "$credentials"
}

verify_local_backup_controller() {
  local deadline=$((SECONDS + 900)) status
  while ((SECONDS < deadline)); do
    status=$(kubectl -n "$namespace" exec deployment/backup-controller \
      -c backup-controller -- wget -qO- http://127.0.0.1:9090/status 2>/dev/null || true)
    if jq -e '
      .state == "idle" and
      (.lastVerifiedBackup | type == "string" and length > 0) and
      (.lastSuccessAt | type == "string" and length > 0)
    ' <<<"$status" >/dev/null 2>&1; then
      return
    fi
    sleep 3
  done
  kubectl -n "$namespace" logs deployment/backup-controller \
    -c backup-controller --tail=200 >&2 || true
  fail 'local backup-controller did not produce a verified backup'
}

wait_warm_runtime() {
  local pod=system-assistant-warm deadline=$((SECONDS + 300))
  while ((SECONDS < deadline)); do
    kubectl -n "$runtime_namespace" get "pod/$pod" >/dev/null 2>&1 && break
    sleep 2
  done
  kubectl -n "$runtime_namespace" get "pod/$pod" >/dev/null 2>&1 ||
    fail 'local warm runtime Pod was not materialized'
  if kubectl -n "$runtime_namespace" wait --for=condition=Ready "pod/$pod" --timeout=5m >/dev/null; then
    return
  fi
  kubectl -n "$runtime_namespace" get "pod/$pod" -o wide >&2 || true
  kubectl -n "$runtime_namespace" describe "pod/$pod" >&2 || true
  while IFS= read -r container; do
    [[ -n "$container" ]] || continue
    printf '%s\n' "--- $pod/$container ---" >&2
    kubectl -n "$runtime_namespace" logs "pod/$pod" -c "$container" --tail=200 >&2 || true
  done < <(kubectl -n "$runtime_namespace" get "pod/$pod" \
    -o jsonpath='{range .spec.initContainers[*]}{.name}{"\n"}{end}{range .spec.containers[*]}{.name}{"\n"}{end}')
  fail 'local warm runtime Pod is unavailable'
}

wait_stable_workloads() {
	local deadline=$((SECONDS + 300)) stable_since=0 snapshot
	while ((SECONDS < deadline)); do
		snapshot=$(kubectl -n "$namespace" get pods,replicasets,statefulsets -o json)
		if jq -e '
			([.items[] |
				select(.kind == "ReplicaSet" and (.spec.replicas // 0) > 0) |
				.metadata.name]) as $activeReplicaSets |
			([.items[] |
				select(.kind == "StatefulSet" and (.spec.replicas // 0) > 0) |
				.metadata.name]) as $activeStatefulSets |
			[.items[] |
				select(.kind == "Pod") |
				select(
					.metadata.name == "system-assistant-warm" or
					any(.metadata.ownerReferences[]?;
						(.kind == "ReplicaSet" and (.name as $name | $activeReplicaSets | index($name) != null)) or
						(.kind == "StatefulSet" and (.name as $name | $activeStatefulSets | index($name) != null)))
				)] as $workloads |
      ($workloads | length) > 0 and
      all($workloads[];
        .status.phase == "Running" and
        (.status.containerStatuses | length) > 0 and
        all(.status.containerStatuses[]; .ready == true)
      )
    ' <<<"$snapshot" >/dev/null; then
      ((stable_since > 0)) || stable_since=$SECONDS
      if ((SECONDS - stable_since >= 20)); then
        return
      fi
    else
      stable_since=0
    fi
    sleep 2
  done
  kubectl -n "$namespace" get pods -o wide >&2 || true
  fail 'local workloads did not retain a stable Ready state'
}

readback_local_runtime_materialization_admission() {
  local admission_name admission_kind expected_admission actual_admission resource
  local deadline=$((SECONDS + 180))
  # До запуска owner/controller проверяем полный spec и свежую компиляцию
  # всех runtime policies. Один snapshot связывает spec, generation и warnings.
  for admission_name in runtime-execution-ticket-exact-projection \
    runtime-execution-service-account runtime-execution-rbac \
    runtime-execution-network-policy runtime-revision-exact-configmap-projection \
    runtime-role-pod-exact-secret-projection; do
    for admission_kind in ValidatingAdmissionPolicy ValidatingAdmissionPolicyBinding; do
      expected_admission=$(ADMISSION_KIND="$admission_kind" ADMISSION_NAME="$admission_name" \
        yq -o=json -I=0 'select(.kind == strenv(ADMISSION_KIND) and
          .metadata.name == strenv(ADMISSION_NAME)) | .spec' "$render" | canonical_runtime_admission_specs)
      [[ "$(jq -r length <<<"$expected_admission")" == 1 ]] ||
        fail 'runtime materialization admission registry is incomplete'
      while true; do
        ((SECONDS < deadline)) || fail 'runtime materialization admission compilation is not current'
        resource=$(kubectl --request-timeout=10s get "$admission_kind/$admission_name" -o json) ||
          fail 'runtime materialization admission readback failed'
        actual_admission=$(jq -c .spec <<<"$resource" | canonical_runtime_admission_specs) ||
          fail 'runtime materialization admission readback failed'
        [[ "$actual_admission" == "$expected_admission" ]] ||
          fail 'runtime materialization admission readback mismatch'
        if [[ "$admission_kind" != ValidatingAdmissionPolicy ]]; then break; fi
        if jq -e '
          (.metadata.generation | type == "number" and . > 0) and
          .status.observedGeneration == .metadata.generation
        ' <<<"$resource" >/dev/null; then
          # Kubernetes 1.35.5 status controller публикует observedGeneration
          # после Check в одной ApplyStatus. Пустой optional typeChecking
          # может отсутствовать после SSA; свежесть доказывает generation.
          jq -e '
            (.status.typeChecking | . == null or type == "object") and
            (.status.typeChecking.expressionWarnings |
              . == null or (type == "array" and length == 0))
          ' <<<"$resource" >/dev/null ||
            fail 'runtime materialization admission has compilation warnings or invalid type checking status'
          break
        fi
        sleep 1
      done
    done
  done
}

readback_local_image_admission_policies() {
  local admission_name admission_kind expected_admission actual_admission resource attempt
  # Полный закрытый набор относится к одному executable contract; presence
  # не доказывает, что Job renderer обслуживается актуальной policy.
  for admission_name in kodex-image-admission-controller-jobs \
    kodex-image-admission-controller-workspaces kodex-image-admission-proof-release; do
    for admission_kind in ValidatingAdmissionPolicy ValidatingAdmissionPolicyBinding; do
      expected_admission=$(ADMISSION_KIND="$admission_kind" ADMISSION_NAME="$admission_name" \
        yq -o=json -I=0 'select(.kind == strenv(ADMISSION_KIND) and
          .metadata.name == strenv(ADMISSION_NAME)) | .spec' "$render" | canonical_runtime_admission_specs)
      [[ "$(jq -r length <<<"$expected_admission")" == 1 ]] ||
        fail 'image admission policy registry is incomplete'
      for attempt in $(seq 1 180); do
        resource=$(kubectl get "$admission_kind/$admission_name" -o json) ||
          fail 'image admission policy readback failed'
        if [[ "$admission_kind" != ValidatingAdmissionPolicy ]] || jq -e '
          .status.observedGeneration == .metadata.generation and
          (.metadata.generation | type == "number" and . > 0)
        ' <<<"$resource" >/dev/null; then break; fi
        ((attempt < 180)) || fail 'image admission policy compilation is not current'
        sleep 1
      done
      if [[ "$admission_kind" == ValidatingAdmissionPolicy ]]; then
        jq -e '(.status.typeChecking.expressionWarnings // [] | length) == 0' \
          <<<"$resource" >/dev/null || fail 'image admission policy has compilation warnings'
      fi
      actual_admission=$(jq -c .spec <<<"$resource" | canonical_runtime_admission_specs) ||
        fail 'image admission policy readback failed'
      [[ "$actual_admission" == "$expected_admission" ]] ||
        fail 'image admission policy readback mismatch'
    done
  done
}

readback_local_control_plane_image_policy() {
  local expected_policy current_policy deployment replica_sets replica_set_uid pods pod_name actual_process expected_process
  expected_policy=$(yq -o=json -I=0 '
    select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
      .metadata.name == "kodex-image-admission-policy") |
    .data | {"policySHA256": .policySHA256, "policyRevision": .policyRevision}
  ' "$render" | jq -sc 'if length == 1 then .[0] else null end')
  jq -e '
    (.policySHA256 | type == "string" and test("^[a-f0-9]{64}$")) and
    .policySHA256 != ("0" * 64) and
    (.policyRevision | type == "string" and test("^[1-9][0-9]*$"))
  ' <<<"$expected_policy" >/dev/null || fail 'control-plane image policy projection is invalid'
  current_policy=$(kubectl -n "$namespace" get configmap/kodex-image-admission-policy -o json |
    jq -c '{policySHA256:.data.policySHA256,policyRevision:.data.policyRevision}') ||
    fail 'control-plane live image policy is unavailable'
  [[ "$(jq -Sc . <<<"$current_policy")" == "$(jq -Sc . <<<"$expected_policy")" ]] ||
    fail 'control-plane live image policy readback mismatch'
  deployment=$(kubectl -n "$namespace" get deployment/control-plane -o json) ||
    fail 'control-plane image policy Deployment is unavailable'
  jq -e --argjson policy "$expected_policy" --arg namespace "$namespace" '
    .metadata.namespace == $namespace and .metadata.name == "control-plane" and
    .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
    .metadata.labels["kodex.dev/local-profile"] == "hot-reload" and
    .metadata.labels["kodex.dev/security-profile"] == "trusted-cluster" and
    .status.observedGeneration == .metadata.generation and
    .spec.replicas == 1 and .status.updatedReplicas == 1 and
    .status.availableReplicas == 1 and (.status.replicas // 0) == 1 and
    .spec.template.metadata.annotations["kodex.dev/runtime-admission-policy-sha256"] == $policy.policySHA256 and
    .spec.template.metadata.annotations["kodex.dev/image-policy-revision"] == $policy.policyRevision and
    ([.spec.template.spec.containers[] | select(.name == "control-plane") | .env[] |
      select(.name == "CONTROL_PLANE_IMAGE_POLICY_SHA256") | .value] == [$policy.policySHA256]) and
    ([.spec.template.spec.containers[] | select(.name == "control-plane") | .env[] |
      select(.name == "CONTROL_PLANE_IMAGE_POLICY_REVISION") | .value] == [$policy.policyRevision])
  ' <<<"$deployment" >/dev/null || fail 'control-plane image policy Deployment readback mismatch'
  replica_sets=$(kubectl -n "$namespace" get replicasets -l app.kubernetes.io/name=control-plane -o json) ||
    fail 'control-plane image policy ReplicaSet is unavailable'
  replica_set_uid=$(jq -er --argjson deployment "$deployment" --argjson policy "$expected_policy" '
    [.items[] | select(.metadata.namespace == $deployment.metadata.namespace and
      .metadata.deletionTimestamp == null and
      any(.metadata.ownerReferences[]?; .kind == "Deployment" and .controller == true and
        .uid == $deployment.metadata.uid) and
      .spec.template.metadata.annotations["kodex.dev/runtime-admission-policy-sha256"] == $policy.policySHA256 and
      .spec.template.metadata.annotations["kodex.dev/image-policy-revision"] == $policy.policyRevision and
      .spec.replicas == 1)] |
    if length == 1 then .[0].metadata.uid else error("control-plane policy ReplicaSet is not unique") end
  ' <<<"$replica_sets") || fail 'control-plane image policy ReplicaSet readback mismatch'
  pods=$(kubectl -n "$namespace" get pods -l app.kubernetes.io/name=control-plane -o json) ||
    fail 'control-plane image policy Pod is unavailable'
  pod_name=$(jq -er --argjson policy "$expected_policy" --arg namespace "$namespace" --arg replicaSetUID "$replica_set_uid" '
    [.items[] | select(.metadata.namespace == $namespace and
      .metadata.deletionTimestamp == null and .status.phase == "Running" and
      .metadata.labels["app.kubernetes.io/name"] == "control-plane" and
      .metadata.labels["kodex.dev/security-profile"] == "trusted-cluster" and
      any(.metadata.ownerReferences[]?; .kind == "ReplicaSet" and .controller == true and .uid == $replicaSetUID) and
      .metadata.annotations["kodex.dev/runtime-admission-policy-sha256"] == $policy.policySHA256 and
      .metadata.annotations["kodex.dev/image-policy-revision"] == $policy.policyRevision and
      any(.status.conditions[]?; .type == "Ready" and .status == "True") and
      ([.status.containerStatuses[]? | select(.name == "control-plane" and .ready == true)] | length) == 1)] |
    if length == 1 then .[0].metadata.name else error("control-plane policy Pod is not unique") end
  ' <<<"$pods") || fail 'control-plane image policy Ready Pod readback mismatch'
  # Читаем только два публичных policy-поля exact работающего Go child;
  # env supervisor и mounted ConfigMap не доказывают конфигурацию процесса.
  # shellcheck disable=SC2016
  actual_process=$(kubectl -n "$namespace" exec "$pod_name" -c control-plane -- sh -eu -c '
    count=0
    result=""
    for entry in /proc/[0-9]*/exe; do
      target=$(readlink "$entry" 2>/dev/null) || continue
      case "$target" in
        /go/build-cache/runtime-control-plane/build/main|"/go/build-cache/runtime-control-plane/build/main (deleted)") ;;
        *) continue ;;
      esac
      process=${entry%/exe}
      started=$(awk '\''{sub(/^.*\) /, ""); print $20}'\'' "$process/stat")
      result=$(tr "\000" "\n" < "$process/environ" | awk -F= '\''
        $1 == "CONTROL_PLANE_IMAGE_POLICY_REVISION" {revision=$2; revisions++}
        $1 == "CONTROL_PLANE_IMAGE_POLICY_SHA256" {digest=$2; digests++}
        END {if (revisions != 1 || digests != 1) exit 1; print revision; print digest}
      '\'') || exit 1
      [ "$started" = "$(awk '\''{sub(/^.*\) /, ""); print $20}'\'' "$process/stat")" ] || exit 1
      [ "$(readlink "$entry")" = "$target" ] || exit 1
      count=$((count + 1))
    done
    [ "$count" = 1 ] || exit 1
    printf "%s\n" "$result"
  ') || fail 'control-plane image policy process readback failed'
  expected_process=$(jq -r '.policyRevision,.policySHA256' <<<"$expected_policy")
  [[ "$actual_process" == "$expected_process" ]] ||
    fail 'control-plane image policy process readback mismatch'
}

readback_local_image_admission_controller_resume() {
  # Отсутствующий env не снимает reader-owned pause при strategic merge apply.
  yq -o=json -I=0 '
    select(.kind == "Deployment" and .metadata.namespace == "kodex-system" and
      .metadata.name == "image-admission-controller") |
    .spec.template.spec.containers[] | select(.name == "image-admission-controller") |
    .env[]? | select(.name == "IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS")
  ' "$render" | jq -se '
    length == 1 and .[0] == {name: "IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS", value: "false"}
  ' >/dev/null || fail 'image admission controller resume render is invalid'
  kubectl -n "$namespace" get deployment/image-admission-controller -o json | jq -e '
    [.spec.template.spec.containers[] | select(.name == "image-admission-controller") |
      .env[]? | select(.name == "IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS")] |
    length == 1 and .[0] == {name: "IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS", value: "false"}
  ' >/dev/null || fail 'image admission controller resume readback mismatch'
}

readback_local_image_supply_chain() {
  local expected_policy actual_policy policy_resource controller workloads expected_deployments
  local expected_digest actual_digest catalog_expected_digest catalog_actual_digest
  local expected_admission_configuration actual_admission_configuration
  local target_registry promoted_pull_host resource name
  readback_local_image_admission_policies
  readback_local_image_admission_controller_rbac
  readback_local_image_admission_controller_resume
  if [[ "$security_profile" == trusted-cluster ]]; then
    readback_local_control_plane_image_policy
  fi
  expected_admission_configuration=$(yq -o=json -I=0 '
    select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
      .metadata.name == "kodex-image-admission") | .data
  ' "$render" | jq -cS '.')
  [[ -n "$expected_admission_configuration" && "$expected_admission_configuration" != null ]] ||
    fail 'rendered image admission runtime configuration is absent'
  actual_admission_configuration=$(kubectl -n "$namespace" get \
    configmap/kodex-image-admission -o json | jq -cS '.data') ||
    fail 'live image admission runtime configuration is absent'
  [[ "$actual_admission_configuration" == "$expected_admission_configuration" ]] ||
    fail 'live image admission runtime configuration readback mismatch'
  expected_policy=$(yq -o=json -I=0 '
    select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
      .metadata.name == "kodex-image-admission-policy") | .data
  ' "$render")
  [[ -n "$expected_policy" && "$expected_policy" != null ]] ||
    fail 'rendered image admission policy is absent'
  actual_policy=$(kubectl -n "$namespace" get \
    configmap/kodex-image-admission-policy -o json | jq -cS '.data') ||
    fail 'image admission policy ConfigMap is absent'
  expected_digest=$(jq -cS . <<<"$expected_policy" | sha256sum | awk '{print $1}')
  actual_digest=$(jq -cS . <<<"$actual_policy" | sha256sum | awk '{print $1}')
  [[ "$actual_digest" == "$expected_digest" ]] ||
    fail 'image admission policy ConfigMap readback mismatch'

  catalog_expected_digest=$(yq -N -r '
    select(.kind == "ConfigMap" and .metadata.name == "kodex-role-environments") |
    .data."catalog.json" | from_json | to_json
  ' "$render" | jq -cS . | sha256sum | awk '{print $1}')
  catalog_actual_digest=$(kubectl -n "$namespace" get configmap/kodex-role-environments -o json |
    jq -cS '.data["catalog.json"] | fromjson' | sha256sum | awk '{print $1}') ||
    fail 'role environment catalog is absent'
  [[ "$catalog_actual_digest" == "$catalog_expected_digest" ]] ||
    fail 'role environment catalog readback mismatch'

  policy_resource=$(kubectl -n "$namespace" get \
    imageadmissionpolicyparameters/kodex-image-admission-policy -o json) ||
    fail 'ImageAdmissionPolicyParameters is absent'
  actual_digest=$(jq -cS '.spec' <<<"$policy_resource" | sha256sum | awk '{print $1}')
  [[ "$actual_digest" == "$expected_digest" ]] ||
    fail 'immutable image admission policy readback mismatch'
  controller=$(kubectl -n "$namespace" get deployment/runtime-controller -o json) ||
    fail 'runtime-controller Deployment is absent'
  jq -e --argjson policy "$expected_policy" '
    .spec.template.metadata.annotations[
      "kodex.dev/runtime-admission-policy-sha256"] == $policy.policySHA256 and
    ([.spec.template.spec.containers[] |
      select(.name == "runtime-controller") | .env[] |
      select(.name == "RUNTIME_CONTROLLER_PROMOTED_ROLE_IMAGE_REPOSITORY") |
      .value] | first) == $policy.promotedPullRepository and
    ([.spec.template.spec.containers[] |
      select(.name == "runtime-controller") | .env[] |
      select(.name == "RUNTIME_CONTROLLER_DEFAULT_ROLE_IMAGE_REFERENCE") |
      .value] | first) == $policy.nodeReadbackImage and
    ([.spec.template.spec.containers[] |
      select(.name == "runtime-controller") | .env[] |
      select(.name == "RUNTIME_CONTROLLER_ROLE_RUNTIME_CONTRACT_REVISION") |
      .value] | first) == $policy.roleRuntimeContractRevision and
    ([.spec.template.spec.containers[] |
      select(.name == "runtime-controller") | .env[] |
      select(.name == "RUNTIME_CONTROLLER_ROLE_RUNTIME_CONTRACT_SHA256") |
      .value] | first) == $policy.roleRuntimeContractSHA256
  ' <<<"$controller" >/dev/null ||
    fail 'runtime-controller materialization config readback mismatch'
  workloads=$(kubectl -n "$namespace" get deployments -o json) ||
    fail 'local Deployments are unavailable for policy readback'
  if [[ "$security_profile" == trusted-cluster ]]; then
    expected_deployments=$(yq -o=json -I=0 '
      select(.kind == "Deployment" and .metadata.namespace == "kodex-system" and
        (.metadata.name | test("^(kodex-image-registry-(pull|push|promotion|staging-read|evidence)|kodex-buildkit|image-admission-controller|role-image-builder|runtime-controller)$"))) |
      .metadata.name
    ' "$render" | jq -sc 'unique | sort')
  else
    expected_deployments=$(yq -o=json -I=0 '
      select(.kind == "Deployment" and .metadata.namespace == "kodex-system") |
      .metadata.name
    ' "$render" | jq -sc 'unique | sort')
  fi
  jq -e --argjson policy "$expected_policy" \
    --argjson expected_deployments "$expected_deployments" \
    -f "$script_directory/readback-rendered-deployments.jq" \
    <<<"$workloads" >/dev/null ||
    fail 'local Deployment admission policy materialization readback mismatch'
  jq -e '
    .metadata.labels["kodex.dev/local-profile"] == "hot-reload" and
    (.spec.orchestrationRevision | test("^[a-f0-9]{40}$")) and
    (.spec.toolsImage | test("@sha256:[a-f0-9]{64}$")) and
    (.spec.admissionImage | test("@sha256:[a-f0-9]{64}$")) and
    (.spec.authorityImage | test("@sha256:[a-f0-9]{64}$")) and
    (.spec.nodeReadbackImage | test("@sha256:[a-f0-9]{64}$")) and
    (.spec.trustedRoleBaseDigest | test("^sha256:[a-f0-9]{64}$")) and
    (.spec.pullCredentialGeneration | tonumber) > 0 and
    (.spec.policyRevision | tonumber) > 0 and
    ([.spec.toolsImage,.spec.admissionImage,.spec.authorityImage,
      .spec.nodeReadbackImage,.spec.trustedRoleBaseDigest,.spec.policySHA256,
      .spec.frontendSHA256,.spec.toolchainSHA256,
      .spec.roleRuntimeContractSHA256] |
      all(test("0{64}") | not))
  ' <<<"$policy_resource" >/dev/null || fail 'image admission policy is unresolved'

  for resource in \
    customresourcedefinition/imageadmissionpolicyparameters.supplychain.kodex.dev \
    validatingadmissionpolicy/kodex-image-admission-controller-jobs \
    validatingadmissionpolicybinding/kodex-image-admission-controller-jobs \
    validatingadmissionpolicy/kodex-image-admission-proof-release \
    validatingadmissionpolicybinding/kodex-image-admission-proof-release \
    validatingadmissionpolicy/kodex-image-admission-controller-workspaces \
    validatingadmissionpolicybinding/kodex-image-admission-controller-workspaces; do
    kubectl get "$resource" >/dev/null 2>&1 ||
      fail "cluster-scoped image supply-chain resource is absent: $resource"
  done
  for name in kodex-image-registry-pull kodex-image-registry-push \
    kodex-image-registry-promotion kodex-image-registry-staging-read \
    kodex-image-registry-evidence kodex-buildkit image-admission-controller \
    role-image-builder; do
    kubectl -n "$namespace" get "deployment/$name" >/dev/null 2>&1 ||
      fail "image supply-chain Deployment is absent: $name"
  done
  for name in kodex-image-registry-pull kodex-image-registry-push \
    kodex-image-registry-promotion kodex-image-registry-staging-read \
    kodex-image-registry-evidence kodex-buildkit image-admission-controller \
    role-image-builder; do
    kubectl -n "$namespace" get "service/$name" >/dev/null 2>&1 ||
      fail "image supply-chain Service is absent: $name"
  done
  for name in kodex-image-registry-staging kodex-image-registry-promoted; do
    kubectl -n "$namespace" get "persistentvolumeclaim/$name" >/dev/null 2>&1 ||
      fail "image supply-chain PVC is absent: $name"
  done

  kubectl -n "$namespace" get deployment/kodex-buildkit -o json | jq -e '
    .spec.replicas == 1 and .status.readyReplicas == 1 and
    .spec.template.spec.hostUsers == false and
    any(.spec.template.spec.containers[];
      .name == "buildkitd" and .securityContext.privileged == true and
      .securityContext.runAsUser == 0 and
      any(.args[]; . == "--config=/var/run/config/kodex/buildkit/buildkitd.toml"))
  ' >/dev/null || fail 'BuildKit user-namespace/readiness contract failed'

  if [[ "$security_profile" == protected ]]; then
    target_registry=$(kubectl -n "$namespace" get \
      configmap/internal-rpc-authority-publisher-target-registry \
      -o jsonpath='{.data.key-delivery-targets\.yaml}')
    yq -e '
      [.targets[] | select(
        (.workload_id == "image-admission" and
         .service_account == "image-admission") or
        (.workload_id == "image-promotion" and
         .service_account == "image-promotion") or
        (.workload_id == "role-image-builder" and
         .service_account == "role-image-builder")
      )] | length == 3
    ' <<<"$target_registry" >/dev/null ||
      fail 'image supply-chain authority targets readback failed'
  fi

  promoted_pull_host=$(jq -er '.pullRegistryHost' <<<"$expected_policy")
  "$script_directory/configure-local-node-registry.sh" --mode readback \
    --context "$context" --material-directory "$state_directory/material" \
    --promoted-pull-host "$promoted_pull_host" >/dev/null
}

if [[ "$security_profile" == trusted-cluster ]]; then
  python3 - "$render" "$script_directory" "$context" <<'PY'
import json
import ipaddress
import os
from pathlib import Path
import subprocess
import sys
from urllib.parse import urlsplit
import yaml
sys.path.insert(0, sys.argv[2])
import local_hot_reload
import trusted_cluster_render
config = json.loads(subprocess.check_output(['kubectl', '--context', sys.argv[3],
                                            'config', 'view', '--minify', '-o', 'json']))
server = urlsplit(config['clusters'][0]['cluster']['server'])
try:
    api_address = ipaddress.ip_address(server.hostname or '')
except ValueError:
    api_address = None
if (server.scheme != 'https' or api_address is None or
        api_address.version != 4 or not api_address.is_loopback):
    raise SystemExit('Local trusted deployment requires loopback Kubernetes API')
resources = [obj for obj in yaml.safe_load_all(open(sys.argv[1])) if obj]
trusted_cluster_render.verify(resources, 'trusted-cluster')
control = next(obj for obj in resources if obj['kind'] == 'Deployment' and obj['metadata']['name'] == 'control-plane')
annotations = control['spec']['template']['metadata']['annotations']
source = str(Path(sys.argv[2]).resolve().parents[1])
if annotations['kodex.dev/source-root'] != source:
    raise SystemExit('Trusted deployment source root mismatch')
local_hot_reload.verify(resources, source, annotations['kodex.dev/cache-root'], os.getuid(), os.getgid())
PY
  if [[ "$stage" == supply-chain-quiesce ]]; then
    # Публичный stop barrier до переноса source. Ошибка и EXIT не возобновляют
    # hot-reload readers/writers; только новый supply-chain apply снимает паузу.
    image_admission_policy_owner_coherent=false
    require_idle_local_supply_chain_owner
    # Проверяем inventory до первого stop; повтор ниже закрывает гонку с writers.
    require_empty_local_image_admission_runs
    for workload in control-api-gateway image-admission-controller role-image-builder \
      runtime-controller control-plane artifact-retention; do
      quiesce_local_supply_chain_workload "$workload"
    done
    require_empty_local_image_admission_runs
    require_idle_local_supply_chain_owner
    for workload in control-api-gateway image-admission-controller role-image-builder \
      runtime-controller control-plane artifact-retention; do
      mode=readback quiesce_local_supply_chain_workload "$workload"
    done
    exit 0
  fi
  if [[ "$mode" == apply && "$stage" == data ]]; then
    verify_email_projection_generation
    ensure_local_object_storage_secret
    apply_render image-admission-crd 'select(.kind == "CustomResourceDefinition")'
    kubectl wait --for=condition=Established \
      customresourcedefinition/imageadmissionpolicyparameters.supplychain.kodex.dev --timeout=3m >/dev/null
    reconcile_local_immutable_image_admission_policy
    # Параметры должны существовать до активации закрытых admission bindings.
    apply_render admission-parameters 'select(.kind == "ConfigMap")'
    apply_render foundation '
      select(.kind != "Deployment" and .kind != "StatefulSet" and .kind != "Job" and
        .kind != "CronJob" and
        .kind != "Secret" and .kind != "CustomResourceDefinition" and .kind != "Namespace")
    '
    ensure_email_projection_secret
    ensure_session_archive_worker_secret
    wait_certificates
    apply_render statefulsets 'select(.kind == "StatefulSet")'
    reconcile_local_statefulset_rollout \
      kodex-postgresql kodex-nats seaweedfs email-bridge-postgresql
  else
    discover_local_object_storage_secret
    OBJECT_STORAGE_SECRET_NAME="$object_storage_secret_name" yq -i '
      (.. | select(tag == "!!str")) |=
        sub("^kodex-external-s3$"; strenv(OBJECT_STORAGE_SECRET_NAME))
    ' "$render"
  fi
  for workload in kodex-postgresql kodex-nats seaweedfs email-bridge-postgresql; do
    kubectl -n "$namespace" rollout status "statefulset/$workload" --timeout=10m >/dev/null ||
      fail "local StatefulSet is unavailable: $workload"
  done
  readback_local_object_storage_secret
  if [[ "$stage" == runtime-rbac ]]; then
    if [[ "$mode" == apply ]]; then
      apply_render runtime-controller-workload-rbac '
        select(.kind == "Role" and .metadata.name == "runtime-controller" and
          .metadata.namespace == "kodex-runtime")
      '
    fi
    kubectl -n "$runtime_namespace" get role/runtime-controller -o json | jq -e '
      .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
      .metadata.labels["kodex.dev/local-profile"] == "hot-reload" and
      .metadata.labels["kodex.dev/security-profile"] == "trusted-cluster" and
      any(.rules[]; .apiGroups == [""] and
        .resources == ["persistentvolumeclaims"] and
        .verbs == ["get", "create", "update"])
    ' >/dev/null || fail 'runtime-controller PVC promotion RBAC readback failed'
  fi
  if [[ "$stage" == integration-egress ]]; then
    if [[ "$mode" == apply ]]; then
      # Только объекты этой проекции: остальные живые policy/workload не меняем.
      apply_render integration-egress-admission-policies '
        select(.kind == "ValidatingAdmissionPolicy" and
          (.metadata.name | test("^(egress-mail-configmap-publication|egress-integration-configmap-publication|control-plane-egress-configmap-boundary)$")))
      '
      apply_render integration-egress-admission-bindings '
        select(.kind == "ValidatingAdmissionPolicyBinding" and
          (.metadata.name | test("^(egress-mail-configmap-publication|egress-integration-configmap-publication|control-plane-egress-configmap-boundary)$")))
      '
      apply_render integration-egress-configuration '
        select(.kind == "ConfigMap" and
          (.metadata.name == "integration-gateway-runtime" or
           (.metadata.name | test("^egress-gateway-integration-[a-f0-9]{24}$"))))
      '
      apply_render integration-egress-rbac '
        select(((.kind == "Role" or .kind == "RoleBinding") and
            .metadata.name == "control-plane-email-projection-writer") or
          ((.kind == "ClusterRole" or .kind == "ClusterRoleBinding") and
            .metadata.name == "control-plane-mail-publication-admission-reader"))
      '
      apply_render integration-egress-service '
        select(.kind == "Service" and
          (.metadata.name == "egress-gateway" or .metadata.name == "egress-gateway-openapi"))
      '
      apply_render integration-egress-network '
        select(.kind == "NetworkPolicy" and
          (.metadata.name | test("^(egress-gateway-integration-destinations|egress-gateway-exact-runtime-paths|integration-gateway-exact-runtime-paths)$")))
      '
    fi
    for resource in \
      validatingadmissionpolicy/egress-mail-configmap-publication \
      validatingadmissionpolicy/egress-integration-configmap-publication \
      validatingadmissionpolicy/control-plane-egress-configmap-boundary; do
      kubectl get "$resource" -o json | jq -e '
        .metadata.generation > 0 and
        .status.observedGeneration == .metadata.generation and
        (.status.typeChecking.expressionWarnings // [] | length) == 0
      ' >/dev/null || fail "integration egress admission is not observed: $resource"
    done
    kubectl -n "$namespace" get service/egress-gateway service/egress-gateway-openapi \
      configmap/integration-gateway-runtime \
      networkpolicy/egress-gateway-integration-destinations >/dev/null ||
      fail 'integration egress foundation readback failed'
    kubectl -n "$namespace" get service/egress-gateway-openapi -o json | jq -e '
      .spec.type == "ClusterIP" and
      (.spec.selector | length) == 3 and
      .spec.selector["app.kubernetes.io/name"] == "egress-gateway" and
      .spec.selector["app.kubernetes.io/component"] == "platform-egress" and
      (.spec.selector["kodex.dev/integration-egress-generation"] | test("^[1-9][0-9]*$")) and
      (.spec.ports | sort_by(.port)) == [
        {name:"openapi-connect",port:8083,targetPort:"openapi-connect",protocol:"TCP"},
        {name:"chat-connect",port:8088,targetPort:"chat-connect",protocol:"TCP"}]
    ' >/dev/null || fail 'OpenAPI egress Service does not select one exact generation'
  fi
  if [[ "$stage" == network && "$mode" == apply ]]; then
    apply_render network-policies 'select(.kind == "NetworkPolicy")'
  fi
  if [[ "$stage" == migrate ]]; then
    if [[ "$mode" == apply && -z "$selected_workload" ]]; then
      apply_render migration-configuration '
        select(.kind == "ConfigMap" and .metadata.name == "kodex-postgresql-runtime-credentials")
      '
    fi
    for job in seaweedfs-bucket-bootstrap control-plane-migrate email-bridge-migration \
      kodex-postgresql-runtime-credentials control-plane-broker-bootstrap; do
      [[ -z "$selected_workload" || "$job" == "$selected_workload" ]] || continue
      if [[ "$mode" == apply ]]; then
        apply_job "$job"
      else
        job_output=$(filter_render "readback-$job" "select(.kind == \"Job\" and .metadata.name == \"$job\")")
        job_digest=$(sha256sum "$job_output" | awk '{print $1}')
        wait_job "$job-${job_digest:0:12}"
      fi
    done
  fi
  if [[ "$stage" == supply-chain ]]; then
    if [[ "$mode" == apply ]]; then
      # Любая partial apply оставляет admission controller остановленным.
      image_admission_policy_owner_coherent=false
      pause_local_image_admission_controller
      require_empty_local_image_admission_runs
      # Materialization policy обновляется до нового controller: hot reload
      # не должен создавать Pod по новому layout при прежней admission policy.
      apply_render runtime-materialization-admission '
        select((.kind == "ValidatingAdmissionPolicy" or
                .kind == "ValidatingAdmissionPolicyBinding") and
          (.metadata.name | test("^runtime-(execution-ticket-exact-projection|execution-service-account|execution-rbac|execution-network-policy|revision-exact-configmap-projection|role-pod-exact-secret-projection)$")))
      '
      readback_local_runtime_materialization_admission
      "$script_directory/configure-local-node-registry.sh" --mode apply \
        --context "$context" --material-directory "$state_directory/material" \
        --promoted-pull-host "$(yq -N -r '
          select(.kind == "ConfigMap" and
            .metadata.name == "kodex-image-admission-policy") |
          .data.pullRegistryHost
        ' "$render")" >/dev/null
      ensure_seed_secrets
      # Trusted профиль не запускает publisher: exact закрытый реестр встроен в CP.
      command -v node >/dev/null 2>&1 || fail 'node is required for the control-plane service policy check'
      node "$script_directory/../release/service-identity-policy.mjs" check \
        "$script_directory/../../deploy/k8s/base/internal-rpc-authority-publisher/authority-policy.json" \
        "$script_directory/../../services/internal/control-plane/internal/app/service-identity-classification.json" \
        "$script_directory/../../services/internal/control-plane/internal/app/service-identity-policy.json" >/dev/null ||
        fail 'control-plane exact service identity policy source check failed'
      # Goose применяет только forward migration текущего source, до нового CP.
      # Completed Job связан с exact source/render digest, не с прежним именем.
      apply_job control-plane-migrate
      apply_image_admission_crd
      apply_render image-admission-claim-evidence-network '
        select(.kind == "NetworkPolicy" and .metadata.namespace == "kodex-system" and
          (.metadata.name == "kodex-image-registry-evidence" or
           .metadata.name == "kodex-image-admission-claim-evidence-exact-path"))
      '
      readback_local_claim_evidence_network
      # Claim/scan/sign/admit/promote читают общий скрипт и policy-фильтры:
      # новый builder не должен обслуживаться прежней схемой provenance.
      apply_render image-admission-runtime-configuration '
        select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
          .metadata.name == "kodex-image-admission")
      '
      reconcile_local_immutable_image_admission_policy
      apply_render image-admission-owner-intent '
        select(
          (.kind == "ConfigMap" and
           .metadata.name == "kodex-image-admission-policy") or
          (.kind == "ImageAdmissionPolicyParameters" and
           .metadata.name == "kodex-image-admission-policy"))
      '
      # Parameters уже применены, controller остановлен. Сначала exact policy,
      # затем её binding и полный spec readback до запуска нового renderer.
      apply_render image-admission-controller-policies '
        select(.kind == "ValidatingAdmissionPolicy" and
          (.metadata.name | test("^kodex-image-admission-(controller-jobs|controller-workspaces|proof-release)$")))
      '
      apply_render image-admission-controller-bindings '
        select(.kind == "ValidatingAdmissionPolicyBinding" and
          (.metadata.name | test("^kodex-image-admission-(controller-jobs|controller-workspaces|proof-release)$")))
      '
      readback_local_image_admission_policies
      apply_render image-admission-controller-rbac '
        select((.kind == "Role" or .kind == "RoleBinding") and
          .metadata.namespace == "kodex-system" and .metadata.name == "image-admission-controller")
      '
      readback_local_image_admission_controller_rbac
      apply_render image-registry-workloads '
        select(.kind == "Deployment" and
          (.metadata.name | test("^kodex-image-registry-(pull|push|promotion|staging-read|evidence)$")))
      '
      # Seed сам bounded ждёт promotion endpoint. Pull readiness проверяет exact
      # promoted image, поэтому до импорта её ждать нельзя.
      "$script_directory/seed-local-image-supply-chain.sh" --context "$context" \
        --state-directory "$state_directory" --render "$render"
      # Builder проверяет новый trusted runner digest при старте; сначала
      # публикуем тот же exact catalog, иначе Deployment уйдёт в restart loop.
      apply_render role-environment-catalog '
        select(.kind == "ConfigMap" and .metadata.name == "kodex-role-environments")
      '
      # Новый builder читает exact toolchain из ConfigMap уже при старте.
      # Прежний digest нельзя оставлять до ожидания Ready новой binary.
      apply_render supply-chain-builder-configuration '
        select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
          .metadata.name == "role-image-builder-runtime")
      '
      apply_render buildkit-workload '
        select(.kind == "Deployment" and .metadata.name == "kodex-buildkit")
      '
      kubectl -n "$namespace" rollout status deployment/kodex-buildkit --timeout=15m >/dev/null ||
        fail 'local BuildKit is unavailable after registry seed'
      apply_render image-admission-owner-configuration '
        select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
          (.metadata.name == "control-plane-runtime" or .metadata.name == "kodex-platform-endpoints"))
      '
      readback_local_supply_chain_configuration
      apply_render image-admission-control-plane-owner '
        select(.kind == "Deployment" and .metadata.namespace == "kodex-system" and
          .metadata.name == "control-plane")
      '
      kubectl -n "$namespace" rollout status deployment/control-plane --timeout=15m >/dev/null ||
        fail 'control-plane is unavailable after image admission policy publication'
      readback_local_control_plane_image_policy
      readback_local_supply_chain_deployment_inputs control-plane
      apply_render image-admission-control-api-reader '
        select(.kind == "Deployment" and .metadata.namespace == "kodex-system" and
          .metadata.name == "control-api-gateway")
      '
      kubectl -n "$namespace" rollout status deployment/control-api-gateway --timeout=15m >/dev/null ||
        fail 'control API gateway is unavailable after image admission owner publication'
      readback_local_supply_chain_deployment_inputs control-api-gateway
      handover_local_image_admission_pause
      apply_render image-supply-chain-controllers '
        select(.kind == "Deployment" and
          (.metadata.name | test("^(image-admission-controller|role-image-builder|runtime-controller)$")))
      '
      image_admission_controller_restore_replicas=""
      image_admission_policy_owner_coherent=true
    fi
    readback_local_runtime_materialization_admission
    readback_local_image_admission_crd
    readback_local_claim_evidence_network
    readback_local_supply_chain_configuration
    readback_local_control_plane_image_policy
    for workload in control-plane control-api-gateway kodex-image-registry-pull kodex-image-registry-push \
      kodex-image-registry-promotion kodex-image-registry-staging-read \
      kodex-image-registry-evidence kodex-buildkit image-admission-controller \
      role-image-builder runtime-controller; do
      kubectl -n "$namespace" rollout status "deployment/$workload" --timeout=15m >/dev/null ||
        fail "local image supply-chain Deployment is unavailable: $workload"
      readback_local_supply_chain_deployment_inputs "$workload"
    done
    readback_local_image_supply_chain
  fi
  if [[ "$stage" == builder-runtime ]]; then
    desired_builder=$(yq -o=json -I=0 '
      select(.kind == "ConfigMap" and .metadata.name == "role-image-builder-runtime") | .data
    ' "$render")
    desired_policy_toolchain=$(yq -r '
      select(.kind == "ConfigMap" and .metadata.name == "kodex-image-admission-policy") |
      .data.toolchainSHA256
    ' "$render")
    desired_policy_sha=$(yq -r '
      select(.kind == "ConfigMap" and .metadata.name == "kodex-image-admission-policy") |
      .data.policySHA256
    ' "$render")
    current_policy=$(kubectl -n "$namespace" get configmap/kodex-image-admission-policy -o json) ||
      fail 'local image admission policy is unavailable'
    current_builder=$(kubectl -n "$namespace" get configmap/role-image-builder-runtime -o json) ||
      fail 'local role image builder configuration is unavailable'
    current_workload=$(kubectl -n "$namespace" get deployment/role-image-builder -o json) ||
      fail 'local role image builder Deployment is unavailable'
    current_control_plane=$(kubectl -n "$namespace" get deployment/control-plane -o json) ||
      fail 'local control-plane Deployment is unavailable'
    desired_image=$(yq -r '
      select(.kind == "Deployment" and .metadata.name == "role-image-builder") |
      .spec.template.spec.containers[] | select(.name == "role-image-builder") | .image
    ' "$render")
    desired_toolchain=$(jq -r '.ROLE_IMAGE_BUILDER_EXPECTED_TOOLCHAIN_SHA256' <<<"$desired_builder")
    [[ "$desired_toolchain" =~ ^[a-f0-9]{64}$ &&
      "$desired_toolchain" == "$desired_policy_toolchain" &&
      "$desired_toolchain" == "$(jq -r '.data.toolchainSHA256' <<<"$current_policy")" ]] ||
      fail 'role image builder toolchain does not match the live immutable admission policy'
    [[ "$desired_policy_sha" =~ ^[a-f0-9]{64}$ &&
      "$desired_policy_sha" == "$(jq -r '.data.policySHA256' <<<"$current_policy")" &&
      "$desired_policy_sha" == "$(jq -r '
        [.spec.template.spec.containers[].env[]? |
          select(.name == "CONTROL_PLANE_IMAGE_POLICY_SHA256") | .value] | unique | first
      ' <<<"$current_control_plane")" ]] ||
      fail 'control-plane and role image builder do not share the live admission policy'
    for resource in "$current_policy" "$current_builder" "$current_workload" "$current_control_plane"; do
      jq -e '
        .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
        .metadata.labels["kodex.dev/local-profile"] == "hot-reload" and
        .metadata.labels["kodex.dev/security-profile"] == "trusted-cluster"
      ' <<<"$resource" >/dev/null || fail 'role image builder resource is not owned by the local profile'
    done
    [[ "$desired_image" == "$(jq -r '
      .spec.template.spec.containers[] | select(.name == "role-image-builder") | .image
    ' <<<"$current_workload")" ]] ||
      fail 'builder-runtime stage cannot change the role image builder binary'
    jq -e --argjson desired "$desired_builder" '
      (.data | del(.ROLE_IMAGE_BUILDER_EXPECTED_TOOLCHAIN_SHA256)) ==
      ($desired | del(.ROLE_IMAGE_BUILDER_EXPECTED_TOOLCHAIN_SHA256))
    ' <<<"$current_builder" >/dev/null ||
      fail 'builder-runtime stage cannot change unrelated builder configuration'
    if [[ "$mode" == apply ]]; then
      apply_render role-image-builder-runtime '
        select(.kind == "ConfigMap" and .metadata.name == "role-image-builder-runtime")
      '
      kubectl -n "$namespace" rollout restart deployment/role-image-builder >/dev/null ||
        fail 'local role image builder could not restart after configuration change'
    fi
    kubectl -n "$namespace" rollout status deployment/role-image-builder --timeout=5m >/dev/null ||
      fail 'local role image builder is unavailable after configuration change'
    actual_toolchain=$(kubectl -n "$namespace" exec deployment/role-image-builder \
      -c role-image-builder -- printenv ROLE_IMAGE_BUILDER_EXPECTED_TOOLCHAIN_SHA256) ||
      fail 'role image builder toolchain Pod readback failed'
    [[ "$actual_toolchain" == "$desired_toolchain" ]] ||
      fail 'role image builder Pod toolchain does not match the admission policy'
  fi
  if [[ "$stage" == core ]]; then
    if [[ "$selected_workload" == artifact-retention ]]; then
      require_local_artifact_retention_migration
    fi
    if [[ "$mode" == apply ]]; then
      if [[ "$selected_workload" == session-archive ]]; then
        # Worker находится в runtime namespace: Secret не наследуется из system.
        ensure_session_archive_worker_secret
        apply_render session-archive-local-configuration '
          select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
            .metadata.name == "session-archive-runtime")
        '
      fi
      if [[ -z "$selected_workload" || "$selected_workload" == control-plane ]]; then
        # Каталог должен быть применён до старта CP, не только в supply-chain:
        # процесс загружает его при запуске и не перечитывает projected volume.
        apply_render core-role-environment-catalog '
          select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
            .metadata.name == "kodex-role-environments")
        '
      fi
      # Точечный rollout должен сначала получить свои source-bound настройки.
      # CA, секреты и конфигурации других компонентов здесь не публикуются.
      case "$selected_workload" in
        "")
          apply_render core-runtime-configuration '
            select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
              (.metadata.name == "control-plane-runtime" or
               .metadata.name == "secret-broker-runtime" or
               .metadata.name == "kodex-platform-endpoints" or
               (.metadata.name | test("^staff-control-center-runtime-[a-z0-9]+$"))))
          '
          ;;
        control-plane)
          apply_render core-runtime-configuration '
            select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
              (.metadata.name == "control-plane-runtime" or
               .metadata.name == "kodex-platform-endpoints"))
          '
          ;;
        secret-broker)
          apply_render core-runtime-configuration '
            select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
              .metadata.name == "secret-broker-runtime")
          '
          ;;
        control-api-gateway)
          apply_render core-runtime-configuration '
            select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
              .metadata.name == "kodex-platform-endpoints")
          '
          ;;
        staff-control-center)
          apply_render core-runtime-configuration '
            select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
              (.metadata.name | test("^staff-control-center-runtime-[a-z0-9]+$")))
          '
          ;;
      esac
      if [[ "$selected_workload" == artifact-retention ]]; then
        apply_render artifact-retention-foundation '
          select(.metadata.namespace == "kodex-system" and
            (((.kind == "ServiceAccount" or .kind == "Service" or .kind == "PodDisruptionBudget") and
              .metadata.name == "artifact-retention") or
             (.kind == "NetworkPolicy" and
              (.metadata.name == "artifact-retention-deny-all" or
               .metadata.name == "artifact-retention-exact-runtime-paths"))))
        '
        apply_render artifact-retention-runtime-configuration '
          select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
            .metadata.name == "artifact-retention-runtime")
        '
      fi
      if [[ -z "$selected_workload" || "$selected_workload" == clamav-db-updater ]]; then
        apply_render clamav-db-updater-foundation '
          select((.kind == "ServiceAccount" and .metadata.name == "clamav-db-updater") or
            (.kind == "PersistentVolumeClaim" and .metadata.name == "clamav-database") or
            (.kind == "ConfigMap" and
              (.metadata.name == "clamav-db-updater-config" or
               .metadata.name == "clamav-egress-policy")) or
            (.kind == "Service" and .metadata.name == "clamav-egress-gateway") or
            (.kind == "NetworkPolicy" and
              (.metadata.name == "clamav-db-updater-deny-all" or
               .metadata.name == "clamav-db-updater-exact-runtime-paths" or
               .metadata.name == "clamav-egress-gateway-deny-all" or
               .metadata.name == "clamav-egress-gateway-exact-runtime-paths")))
        '
        apply_render clamav-egress-workload '
          select(.kind == "Deployment" and .metadata.name == "clamav-egress-gateway")
        '
        kubectl -n "$namespace" rollout status deployment/clamav-egress-gateway --timeout=5m >/dev/null ||
          fail 'ClamAV egress gateway is unavailable before database bootstrap'
        bootstrap_clamav_database
        apply_render clamav-db-updater-schedule '
          select(.kind == "CronJob" and .metadata.name == "clamav-db-updater")
        '
      fi
      if [[ -z "$selected_workload" || "$selected_workload" == control-plane ]]; then
        apply_render core-scanner-config 'select(.kind == "ConfigMap" and .metadata.name == "control-plane-skill-scanner")'
        apply_render core-project-purge-rbac '
          select((.kind == "Role" or .kind == "RoleBinding") and
            .metadata.name == "control-plane-project-purge" and
            .metadata.namespace == "kodex-runtime")
        '
      fi
      if [[ "$selected_workload" == integration-synthetic ]]; then
        apply_render integration-synthetic-foundation '
          select(
            (.kind == "Certificate" and .metadata.name == "integration-synthetic-server") or
            (.kind == "ServiceAccount" and .metadata.name == "integration-synthetic") or
            (.kind == "Service" and .metadata.name == "integration-synthetic") or
            (.kind == "NetworkPolicy" and
              (.metadata.name == "integration-synthetic-default-deny" or
               .metadata.name == "integration-synthetic-exact-runtime-paths" or
               .metadata.name == "integration-gateway-exact-runtime-paths")))
        '
        kubectl -n "$namespace" wait --for=condition=Ready \
          certificate/integration-synthetic-server --timeout=2m >/dev/null ||
          fail 'local integration fixture certificate is unavailable'
      fi
      if [[ -z "$selected_workload" || "$selected_workload" == interaction-gateway ]]; then
        apply_render interaction-hook-transport '
          select(.metadata.namespace == "kodex-system" and (
            ((.kind == "Certificate" or .kind == "ServersTransport" or .kind == "Middleware") and
              .metadata.name == "interaction-gateway-hooks") or
            (.kind == "NetworkPolicy" and .metadata.name == "interaction-gateway-exact-runtime-paths") or
            (.kind == "Service" and .metadata.name == "interaction-gateway")))
        '
        kubectl -n "$namespace" wait --for=condition=Ready certificate/interaction-gateway-hooks --timeout=2m >/dev/null ||
          fail 'local interaction HTTPS certificate is unavailable'
      fi
      case "$selected_workload" in
        integration-gateway|interaction-gateway)
          apply_render "$selected_workload-local-configuration" \
            "select(.kind == \"ConfigMap\" and .metadata.name == \"$selected_workload-runtime\")"
          ;;
      esac
      if [[ "$selected_workload" == artifact-retention ]]; then
        apply_render artifact-retention-deployment '
          select(.kind == "Deployment" and .metadata.namespace == "kodex-system" and
            .metadata.name == "artifact-retention")
        '
      elif [[ "$selected_workload" == clamav-db-updater ]]; then
        :
      elif [[ -n "$selected_workload" ]]; then
        apply_render core-application "select(.kind == \"Deployment\" and .metadata.name == \"$selected_workload\")"
      else
      apply_render core-applications '
        select(.kind == "Deployment" and
          (.metadata.name | test("^(control-plane|control-api-gateway|staff-control-center|egress-gateway|secret-broker|automation-scheduler|integration-gateway|interaction-gateway|integration-synthetic|email-bridge)$")))
      '
      fi
    fi
    if [[ -z "$selected_workload" || "$selected_workload" == clamav-db-updater ]]; then
      kubectl -n "$namespace" get cronjob/clamav-db-updater \
        deployment/clamav-egress-gateway service/clamav-egress-gateway \
        persistentvolumeclaim/clamav-database configmap/clamav-db-updater-config >/dev/null ||
        fail 'ClamAV updater foundation is unavailable'
      kubectl -n "$namespace" rollout status deployment/clamav-egress-gateway --timeout=5m >/dev/null ||
        fail 'ClamAV egress gateway is unavailable'
    fi
    for workload in egress-gateway control-plane secret-broker control-api-gateway \
      staff-control-center automation-scheduler integration-gateway interaction-gateway integration-synthetic email-bridge stt-tts-service session-archive artifact-retention; do
      [[ "$workload" != stt-tts-service || "$selected_workload" == stt-tts-service ]] || continue
      [[ "$workload" != session-archive || "$selected_workload" == session-archive ]] || continue
      [[ "$workload" != artifact-retention || "$selected_workload" == artifact-retention ]] || continue
      [[ -z "$selected_workload" || "$selected_workload" == "$workload" ]] || continue
      kubectl -n "$namespace" rollout status "deployment/$workload" --timeout=5m >/dev/null ||
        fail "local core Deployment is unavailable: $workload"
      if [[ "$mode" == apply && "$workload" == interaction-gateway ]]; then
        apply_render interaction-hook-ingress '
          select(.kind == "Ingress" and .metadata.namespace == "kodex-system" and
            .metadata.name == "interaction-gateway-hooks")
        '
      fi
      if [[ "$workload" == artifact-retention ]]; then
        readback_local_artifact_retention
      fi
    done
  fi
  printf 'Kodex trusted-cluster stage completed: %s; application acceptance is not verified\n' "$stage"
  exit 0
fi

if [[ "$mode" == apply ]]; then
  verify_email_projection_generation
  ensure_local_object_storage_secret
  ensure_local_backup_controller_secret
  ensure_seed_secrets
  apply_image_admission_crd
  image_admission_policy_owner_coherent=false
  pause_local_image_admission_controller
  require_empty_local_image_admission_runs
  reconcile_local_immutable_image_admission_policy
  reconcile_local_mutable_configmaps
  apply_render foundation '
    select(.kind != "Deployment" and .kind != "StatefulSet" and .kind != "Job" and
      .kind != "CronJob" and
      .kind != "Secret" and .kind != "CustomResourceDefinition")
  '
  cleanup_local_frontend_transport
  ensure_email_projection_secret
  ensure_session_archive_worker_secret
  cleanup_legacy_session_archive_worker_resources
  wait_certificates
  apply_render statefulsets 'select(.kind == "StatefulSet")'
  reconcile_local_statefulset_rollout kodex-postgresql kodex-nats seaweedfs email-bridge-postgresql
  for workload in kodex-postgresql kodex-nats seaweedfs email-bridge-postgresql; do
    kubectl -n "$namespace" rollout status "statefulset/$workload" --timeout=10m >/dev/null ||
      fail "local StatefulSet is unavailable: $workload"
  done

  apply_job seaweedfs-bucket-bootstrap

  apply_job internal-rpc-authority-migrate
  apply_job control-plane-migrate
  apply_job email-bridge-migration
  apply_job kodex-postgresql-runtime-credentials
  apply_job control-plane-broker-bootstrap

  apply_render authority-publisher '
    select(.kind == "Deployment" and .metadata.name == "internal-rpc-authority-publisher")
  '
  apply_render image-registry-workloads '
    select(.kind == "Deployment" and
      (.metadata.name | test("^kodex-image-registry-(pull|push|promotion|staging-read|evidence)$")))
  '
  "$script_directory/seed-local-image-supply-chain.sh" --context "$context" \
    --state-directory "$state_directory" --render "$render"
  apply_render buildkit-workload '
    select(.kind == "Deployment" and .metadata.name == "kodex-buildkit")
  '
  kubectl -n "$namespace" rollout status deployment/kodex-buildkit --timeout=15m >/dev/null ||
    fail 'local BuildKit is unavailable after registry seed'
  apply_render application-workloads '
    select(.kind == "Deployment" and
      .metadata.name != "internal-rpc-authority-publisher" and
      .metadata.name != "kodex-buildkit" and
      .metadata.name != "image-admission-controller" and
      .metadata.name != "role-image-builder" and
      (.metadata.name | test("^kodex-image-registry-") | not))
  '
  # Publisher и его readers запускаются совместно; ждать его до readers нельзя.
  kubectl -n "$namespace" rollout status deployment/internal-rpc-authority-publisher --timeout=15m >/dev/null ||
    fail 'internal RPC authority publisher is unavailable before image admission activation'
  # CP seed назначает accountRef; каталог и warm не могут предшествовать импорту.
  kubectl -n "$namespace" rollout status deployment/control-plane --timeout=15m >/dev/null ||
    fail 'control plane is unavailable before provider bootstrap'
  handover_local_image_admission_pause
  apply_render image-admission-workloads '
    select(.kind == "Deployment" and
      (.metadata.name == "image-admission-controller" or
       .metadata.name == "role-image-builder"))
  '
  image_admission_controller_restore_replicas=""
  image_admission_policy_owner_coherent=true
  python3 "$script_directory/../install/provider-bootstrap.py" recover --context "$context"
else
  discover_local_object_storage_secret
  readback_session_archive_worker_secret
fi

readback_local_frontend_transport
wait_certificates
readback_local_object_storage_secret
expected_backup_credentials="$temporary_directory/backup-controller-credentials-expected.json"
write_local_backup_controller_credentials "$expected_backup_credentials"
readback_local_backup_controller_secret "$expected_backup_credentials"
for workload in kodex-postgresql kodex-nats seaweedfs email-bridge-postgresql; do
  kubectl -n "$namespace" rollout status "statefulset/$workload" --timeout=10m >/dev/null ||
    fail "local StatefulSet is unavailable: $workload"
done
while IFS= read -r workload; do
  [[ -n "$workload" ]] || continue
  kubectl -n "$namespace" rollout status "deployment/$workload" --timeout=15m >/dev/null || {
    kubectl -n "$namespace" get pods -l "app.kubernetes.io/name=$workload" -o wide >&2 || true
    kubectl -n "$namespace" logs "deployment/$workload" --all-containers --tail=120 >&2 || true
    fail "local Deployment is unavailable: $workload"
  }
done < <(yq -N -r 'select(.kind == "Deployment") | .metadata.name' "$render" | sort -u)

for job in seaweedfs-bucket-bootstrap internal-rpc-authority-migrate control-plane-migrate \
  email-bridge-migration kodex-postgresql-runtime-credentials control-plane-broker-bootstrap; do
  [[ "$(kubectl -n "$namespace" get "job/$job" -o jsonpath='{.status.succeeded}')" == 1 ]] ||
    fail "local Job readback failed: $job"
done

kubectl -n "$namespace" get endpointslice \
  -l kubernetes.io/service-name=seaweedfs-s3 -o json | jq -e '
    any(.items[];
      any(.ports[]?; .name == "s3" and .protocol == "TCP" and .port == 8333) and
      any(.endpoints[]?; .conditions.ready == true and (.addresses | length) > 0)
    )
  ' >/dev/null || fail 'SeaweedFS S3 EndpointSlice readback failed'

readback_session_archive
readback_local_image_supply_chain

wait_warm_runtime
wait_stable_workloads
verify_local_backup_controller

failing=$(kubectl -n "$namespace" get pods -o json | jq -r '
  [.items[] | select(any(.status.containerStatuses[]?;
    .state.waiting.reason == "CrashLoopBackOff" or .state.waiting.reason == "ImagePullBackOff" or
    .state.waiting.reason == "ErrImagePull" or .state.waiting.reason == "CreateContainerConfigError")) |
    .metadata.name] | join(",")
')
[[ -z "$failing" ]] || fail "failing local Pods remain: $failing"

printf 'Kodex local deployment completed: %s\n' "$mode"
