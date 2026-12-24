#!/usr/bin/env bash
set -euo pipefail

render=${1:?render path is required}
profile=${2:?deployment profile is required}
[[ $# == 2 && "$profile" == web-only ]] || exit 1
targets=$(yq -r '
  select(.kind == "ConfigMap" and .metadata.name == "internal-rpc-authority-publisher-target-registry") |
  .data."key-delivery-targets.yaml"
' "$render" | yq -o=json -I=0 '.targets // []' | jq '[.[] | select(.workload_id == "interaction-gateway")]')
yq -o=json -I=0 '.' "$render" | jq -s -e --arg profile "$profile" \
  --argjson targets "$targets" '
  def exact($kind;$name):
    [.[] | select(.kind == $kind and .metadata.namespace == "kodex-system" and
      .metadata.name == $name)] |
    if length == 1 then .[0] else error("local profile resource is missing or ambiguous") end;
  def interaction_binding:
    exact("ConfigMap";"interaction-gateway-runtime") as $interactionConfig |
    exact("Deployment";"interaction-gateway").spec.template as $interaction |
    ($interaction.spec.containers | map(select(.name == "interaction-gateway"))) as $adapters |
    $interactionConfig.data.INTERACTION_GATEWAY_ALLOWED_HOSTS == null and
    $interactionConfig.data.INTERACTION_GATEWAY_EGRESS_PROXY_URL ==
      "http://egress-gateway-openapi.kodex-system.svc.cluster.local:8088" and
    $interaction.metadata.annotations["kodex.dev/mattermost-host"] == null and
    ($adapters | length) == 1 and
    $adapters[0].envFrom == [{configMapRef:{name:"interaction-gateway-runtime"}}] and
    all($adapters[0].env[]?;
      .name != "INTERACTION_GATEWAY_ALLOWED_HOSTS" and .name != "INTERACTION_GATEWAY_EGRESS_PROXY_URL");
  interaction_binding and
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
