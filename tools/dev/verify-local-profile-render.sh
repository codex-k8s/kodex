#!/usr/bin/env bash
set -euo pipefail

render=${1:?render path is required}
profile=${2:?deployment profile is required}
mattermost_host=${3:-}
script_directory=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
python3 "$script_directory/validate-local-mattermost-host.py" "$profile" "$mattermost_host"
targets=$(yq -r '
  select(.kind == "ConfigMap" and .metadata.name == "internal-rpc-authority-publisher-target-registry") |
  .data."key-delivery-targets.yaml"
' "$render" | yq -o=json -I=0 '.targets // []' | jq '[.[] | select(.workload_id == "interaction-gateway")]')
yq -o=json -I=0 '.' "$render" | jq -s -e --arg profile "$profile" \
  --argjson targets "$targets" --arg mattermostHost "$mattermost_host" '
  def exact($kind;$name):
    [.[] | select(.kind == $kind and .metadata.namespace == "kodex-system" and
      .metadata.name == $name)] |
    if length == 1 then .[0] else error("local profile resource is missing or ambiguous") end;
  def mattermost_binding:
    exact("ConfigMap";"interaction-gateway-runtime") as $interactionConfig |
    exact("Deployment";"interaction-gateway").spec.template as $interaction |
    ($interaction.spec.containers | map(select(.name == "interaction-gateway"))) as $adapters |
    $interactionConfig.data.INTERACTION_GATEWAY_ALLOWED_HOSTS == $mattermostHost and
    $interactionConfig.data.INTERACTION_GATEWAY_EGRESS_PROXY_URL ==
      "http://egress-gateway.kodex-system.svc.cluster.local:8080" and
    ($interaction.metadata.annotations["kodex.dev/mattermost-host"] // "") == $mattermostHost and
    ($adapters | length) == 1 and
    $adapters[0].envFrom == [{configMapRef:{name:"interaction-gateway-runtime"}}] and
    all($adapters[0].env[]?;
      .name != "INTERACTION_GATEWAY_ALLOWED_HOSTS" and .name != "INTERACTION_GATEWAY_EGRESS_PROXY_URL") and
    (if $mattermostHost == "" then true else
      exact("Deployment";"egress-gateway").spec.template as $egress |
      $egress.metadata.annotations["kodex.dev/egress-policy-sha256"] as $digest |
      ("egress-gateway-policy-" + $digest[0:12]) as $policyName |
      exact("ConfigMap";$policyName) as $policy |
      ($digest | test("^[a-f0-9]{64}$")) and
      $policy.immutable == true and
      ([.[] | select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
        (.metadata.name | startswith("egress-gateway-policy-"))) | .metadata.name] == [$policyName]) and
      ([$egress.spec.volumes[] | select(.name == "policy") | .configMap.name] == [$policyName]) and
      ([$egress.spec.containers[] | select(.name == "egress-gateway") | .env[] |
        select(.name == "EGRESS_GATEWAY_EXPECTED_POLICY_DIGEST") | .value] == [$digest]) and
      ([$policy.data["policy.json"] | fromjson | .spec.destinations[] |
        select(.hostname == $mattermostHost)] == [{hostname:$mattermostHost,port:443}])
    end);
  mattermost_binding and
  any(.[]; .kind == "ConfigMap" and .metadata.name == "kodex-dev-source-provenance" and
    .data.deploymentProfile == $profile) and
  all(.[] | select(.kind == "Deployment");
    .spec.template.metadata.annotations["kodex.dev/deployment-profile"] == $profile) and
  ([.[] | select(.kind == "Deployment" and .metadata.name == "interaction-gateway")] as $workloads |
      ($workloads | length) == 1 and
      ($targets | length) == 1 and $targets[0].role == "AUTHORIZATION_ISSUER" and
      $targets[0].startup_readback_required == true and
      $targets[0].namespace == "kodex-system" and $targets[0].service_account == "interaction-gateway" and
      ($workloads[0].spec.template.spec |
        .serviceAccountName == "interaction-gateway" and
        ([.containers[].name] | sort) == ["interaction-gateway", "internal-rpc-authority-issuer", "platform-worker-grant-agent"] and
        all(.containers[];
          .command == ["/workspace/tools/dev/run-go-hot-reload.sh"] and
          all(["dev-source", "dev-go-mod", "dev-go-sumdb", "dev-go-tools"][] as $name |
            [.volumeMounts[] | select(.name == $name)]; length == 1 and .[0].readOnly == true)) and
        any(.initContainers[]; .name == "internal-rpc-authority-socket-init" and
          .command == ["/workspace/tools/dev/run-authority-socket-init.sh"])) and
      any(.[]; .kind == "Deployment" and .metadata.name == "control-plane" and
        any(.spec.template.spec.containers[] | select(.name == "control-plane") | .env[];
          .name == "CONTROL_PLANE_INTERACTION_GRANT_TRUST_FILE")) and
      any(.[]; .kind == "NetworkPolicy" and .metadata.name == "control-plane-exact-runtime-paths" and
        any(.spec.ingress[]?.from[]?;
          .podSelector.matchLabels["app.kubernetes.io/name"] == "interaction-gateway")))
' >/dev/null || {
  printf 'Local deployment profile render is incomplete or mismatched\n' >&2
  exit 1
}

# Проверяем содержимое того же policy.json штатным producer, даже если
# аннотация, ссылка на ConfigMap и allowlist согласованы между собой.
if [[ -n "$mattermost_host" ]]; then
  policy_file=$(mktemp)
  trap 'rm -f -- "$policy_file"' EXIT
  expected_digest=$(yq -N -r '
    select(.kind == "Deployment" and .metadata.namespace == "kodex-system" and
      .metadata.name == "egress-gateway") |
    .spec.template.metadata.annotations."kodex.dev/egress-policy-sha256"
  ' "$render")
  yq -N -r '
    select(.kind == "ConfigMap" and .metadata.namespace == "kodex-system" and
      (.metadata.name | test("^egress-gateway-policy-"))) | .data."policy.json"
  ' "$render" >"$policy_file"
  actual_digest=$(
    cd -- "$script_directory/../../services/external/egress-gateway"
    GOWORK=off go run ./cmd/policy-digest "$policy_file"
  ) || exit 1
  if [[ "$actual_digest" != "$expected_digest" ]]; then
    printf 'Local Mattermost egress policy digest differs from its pinned content\n' >&2
    exit 1
  fi
fi
