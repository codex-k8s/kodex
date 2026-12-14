#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf 'Kodex local RoleImage render contract test failed: %s\n' "$*" >&2
  exit 1
}

usage() {
  printf 'Usage: %s [--source-root <path>] [--cache-root <path>] [--profile web-only|web-with-mattermost]\n' "$0" >&2
}

source_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
cache_root=""
deployment_profile=web-only
while (($# > 0)); do
  case "$1" in
    --source-root) source_root=${2:-}; shift 2 ;;
    --cache-root) cache_root=${2:-}; shift 2 ;;
    --profile) deployment_profile=${2:-}; shift 2 ;;
    --help) usage; exit 0 ;;
    *) usage; fail "unsupported argument: $1" ;;
  esac
done

[[ "$source_root" == /* && -x "$source_root/tools/dev/render-local.sh" &&
  -x "$source_root/tools/render-image-admission-job.sh" ]] ||
  fail 'source root is invalid'
# Полный набор16synthetic cases занимает более30s;каждый subprocess по-прежнему bounded10/15s.
timeout 90s python3 "$source_root/scripts/tests/registry-credential-files-test.py"
timeout 30s python3 "$source_root/scripts/tests/worker-grant-rollout-test.py"
timeout 30s python3 "$source_root/scripts/tests/local-runtime-config-selectors-test.py"
# Общий cache не пересекается с исходниками: его writable mounts не должны
# открывать Pod доступ на запись к serving clone.
[[ -n "$cache_root" ]] || cache_root="${XDG_CACHE_HOME:-$HOME/.cache}/kodex-dev/render-contract"
[[ "$cache_root" == /* && "$cache_root" != / && "$cache_root" != "$HOME" ]] ||
  fail 'cache root is invalid'
for command_name in git jq kubectl readelf rg sha256sum yq; do
  command -v "$command_name" >/dev/null 2>&1 || fail "$command_name is required"
done

for singleton_flag in --public-origin --grafana-origin --headlamp-origin; do
  flag_count=$(rg -o --fixed-strings -- "$singleton_flag" "$source_root/dev.sh" | wc -l)
  [[ "$flag_count" == 1 ]] || fail "dev.sh duplicates singleton Keycloak flag: $singleton_flag"
done
binding_cleanup_line=$(rg -n -F \
  'kubectl delete validatingadmissionpolicybindings.admissionregistration.k8s.io' \
  "$source_root/dev.sh" | cut -d: -f1)
policy_cleanup_line=$(rg -n -F \
  'kubectl delete validatingadmissionpolicies.admissionregistration.k8s.io' \
  "$source_root/dev.sh" | cut -d: -f1)
namespace_cleanup_line=$(rg -n -F \
  'for namespace in kodex-runtime kodex-system kodex-secret-drafts identity kodex-trust; do' \
  "$source_root/dev.sh" | cut -d: -f1)
[[ "$binding_cleanup_line" -lt "$policy_cleanup_line" &&
  "$policy_cleanup_line" -lt "$namespace_cleanup_line" ]] ||
  fail 'local reset does not remove fail-closed admission guards before namespaces'
for admission_resource in \
  internal-rpc-authority-restore-anchor-forward-only \
  internal-rpc-authority-restore-pitr-cluster-owner \
  kodex-image-admission-controller-jobs \
  kodex-image-admission-controller-workspaces \
  runtime-execution-network-policy \
  runtime-execution-rbac \
  runtime-execution-service-account \
  runtime-execution-ticket-exact-projection \
  runtime-revision-exact-configmap-projection \
  runtime-role-pod-exact-secret-projection; do
  rg -F "$admission_resource" "$source_root/dev.sh" >/dev/null ||
    fail "local reset omits admission resource: $admission_resource"
done
if rg -n 'GOSUMDB[=:][[:space:]]*off|GOSUMDB="?off' \
  "$source_root/tools/dev/run-go-hot-reload.sh" "$source_root/tools/dev/render-local.sh" >/dev/null; then
  fail 'local hot reload must not disable Go checksum database verification'
fi
rootless_regctl_writes=$(rg -c --fixed-strings 'docker run --rm --user 0:0' \
  "$source_root/tools/dev/build-local-image-supply-chain.sh")
[[ "$rootless_regctl_writes" == 2 ]] ||
  fail 'both rootless Docker regctl writes must use container root for the private bind mount'
for admission_tools_dockerfile in \
  "$source_root/infra/admission-tools/Dockerfile" \
  "$source_root/tools/dev/Dockerfile.local-image-supply-chain"; do
  rg -F 'bash=5.2.37-r0' "$admission_tools_dockerfile" >/dev/null ||
    fail "image admission runtime omits the pinned renderer shell: $admission_tools_dockerfile"
  rg 'RUN for tool in .*bash' "$admission_tools_dockerfile" >/dev/null ||
    fail "image admission runtime does not verify the renderer shell: $admission_tools_dockerfile"
done
for authenticated_registry_script in \
  "$source_root/deploy/k8s/base/image-supply-chain/image-admission.sh" \
  "$source_root/tools/dev/seed-local-image-supply-chain.sh"; do
  rg -F 'export REGCTL_CONFIG=' "$authenticated_registry_script" >/dev/null ||
    fail 'registry helper omits private configuration'
  if rg 'regctl registry (set|login)' "$authenticated_registry_script" >/dev/null; then
    fail 'private configuration must precede the first authenticated registry operation'
  fi
done
rg -F -- "-name 'agent-runner-*.oci.tar' -print | LC_ALL=C sort" \
  "$source_root/tools/dev/seed-local-image-supply-chain.sh" >/dev/null ||
  fail 'runner OCI cache selection is not deterministic'
if rg -F 'multiple local runner archives match the exact digest' \
  "$source_root/tools/dev/seed-local-image-supply-chain.sh" >/dev/null; then
  fail 'equivalent exact-digest runner archives must not block repeatable local seed'
fi
seed_rootless_writes=$(rg -c --fixed-strings 'docker run --rm --network host --user 0:0' \
  "$source_root/tools/dev/seed-local-image-supply-chain.sh")
[[ "$seed_rootless_writes" == 1 ]] ||
  fail 'rootless Docker registry seed must use container root for its private bind mount'
rg -Fq -- "-ec 'rm -rf /work/docker /work/home'" \
  "$source_root/tools/dev/seed-local-image-supply-chain.sh" ||
  fail 'registry seed cleanup cannot remove container-owned temporary state'
rg -Fq 'serverstransport.traefik.io/staff-control-center' \
  "$source_root/tools/dev/deploy-local.sh" ||
  fail 'local deploy does not remove the obsolete frontend ServersTransport'
catalog_apply_line=$(rg -n -F 'apply_render role-environment-catalog' \
  "$source_root/tools/dev/deploy-local.sh" | cut -d: -f1)
builder_apply_line=$(rg -n -F 'apply_render image-supply-chain-controllers' \
  "$source_root/tools/dev/deploy-local.sh" | cut -d: -f1)
[[ -n "$catalog_apply_line" && -n "$builder_apply_line" &&
  "$catalog_apply_line" -lt "$builder_apply_line" ]] ||
  fail 'new trusted runner digest must enter the catalog before builder rollout'
builder_configuration_apply_line=$(rg -n -F 'apply_render supply-chain-builder-configuration' \
  "$source_root/tools/dev/deploy-local.sh" | cut -d: -f1)
[[ -n "$builder_configuration_apply_line" &&
  "$catalog_apply_line" -lt "$builder_configuration_apply_line" &&
  "$builder_configuration_apply_line" -lt "$builder_apply_line" ]] ||
  fail 'exact builder toolchain configuration must precede supply-chain controller rollout'
core_configuration_first_line=$(rg -n -F 'apply_render core-runtime-configuration' \
  "$source_root/tools/dev/deploy-local.sh" | head -n 1 | cut -d: -f1)
core_configuration_last_line=$(rg -n -F 'apply_render core-runtime-configuration' \
  "$source_root/tools/dev/deploy-local.sh" | tail -n 1 | cut -d: -f1)
core_deployment_first_line=$(rg -n -F 'apply_render core-application' \
  "$source_root/tools/dev/deploy-local.sh" | head -n 1 | cut -d: -f1)
[[ -n "$core_configuration_first_line" && -n "$core_configuration_last_line" &&
  -n "$core_deployment_first_line" &&
  "$core_configuration_first_line" -le "$core_configuration_last_line" &&
  "$core_configuration_last_line" -lt "$core_deployment_first_line" ]] ||
  fail 'source-bound core runtime configuration must precede selected application rollout'
rg -Fq 'role environment catalog readback mismatch' \
  "$source_root/tools/dev/deploy-local.sh" ||
  fail 'local deploy does not compare the applied role environment catalog'
timeout 120s bash "$source_root/scripts/tests/local-go-cache-contract-test.sh" >/dev/null ||
  fail 'shared Go cache behavior or writable-mount rejection is invalid'
configure_calls=$(rg -c --fixed-strings 'tools/deploy/configure-keycloak.sh' "$source_root/dev.sh")
origin_argument_uses=$(rg -c --fixed-strings '"${keycloak_origin_arguments[@]}"' "$source_root/dev.sh")
[[ "$configure_calls" == 2 && "$origin_argument_uses" == 2 ]] ||
  fail 'dev.sh Keycloak apply/readback must share one singleton origin argument set'
# ABI upgrade сохраняет owner history: существующие Jobs/PVC блокируют переход.
for cleanup_contract in \
  'require_empty_local_image_admission_runs' \
  'pause_local_image_admission_controller' \
  'image_admission_controller_restore_replicas' \
  'deployment/image-admission-controller' \
  '--replicas=0' \
  '(.status.availableReplicas // 0) == 0' \
  'app.kubernetes.io/name=kodex-image-admission,kodex.dev/image-admission-orchestrated=true' \
  'get jobs,persistentvolumeclaims'; do
  rg -F -- "$cleanup_contract" "$source_root/tools/dev/deploy-local.sh" >/dev/null ||
    fail "local admission upgrade omits contract: $cleanup_contract"
done
if rg -F 'cleanup_local_image_admission_runs() {' "$source_root/tools/dev/deploy-local.sh" >/dev/null ||
   rg -F 'delete jobs,persistentvolumeclaims' "$source_root/tools/dev/deploy-local.sh" >/dev/null; then
  fail 'local admission upgrade must preserve managed Job and workspace history'
fi
timeout 90s python3 "$source_root/tools/dev/test_deploy_local_selection.py" \
  DeployLocalSelectionTest.test_upgrade_empty_inventory_is_non_destructive_and_fails_closed \
  DeployLocalSelectionTest.test_immutable_policy_change_is_guarded_before_each_delete

deployment_readback_filter="$source_root/tools/dev/readback-rendered-deployments.jq"
[[ -f "$deployment_readback_filter" && ! -L "$deployment_readback_filter" ]] ||
  fail 'rendered Deployment readback filter is unavailable'
policy_fixture='{"policySHA256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}'
workloads_fixture='{"items":[
  {"metadata":{"name":"runtime-controller"},"spec":{"template":{"metadata":{"annotations":{"kodex.dev/runtime-admission-policy-sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},"spec":{"containers":[{"name":"runtime-controller","env":[]}]}}}},
  {"metadata":{"name":"oauth2-control-center"},"spec":{"template":{"metadata":{"annotations":{}},"spec":{"containers":[{"name":"oauth2-proxy","env":[]}]}}}}
]}'
jq -e --argjson policy "$policy_fixture" \
  --argjson expected_deployments '["runtime-controller"]' \
  -f "$deployment_readback_filter" <<<"$workloads_fixture" >/dev/null ||
  fail 'rendered Deployment readback rejects an unrelated managed surface'
if jq -e --argjson policy "$policy_fixture" \
  --argjson expected_deployments '["runtime-controller","secret-broker"]' \
  -f "$deployment_readback_filter" <<<"$workloads_fixture" >/dev/null; then
  fail 'rendered Deployment readback accepts an absent expected workload'
fi

temporary_directory=$(mktemp -d)
trap 'rm -rf -- "$temporary_directory"' EXIT
install -d -m 0700 "$cache_root"
render="$temporary_directory/render.yaml"

python3 - "$source_root" "$temporary_directory/provider.json" <<'PYCONFIG'
import json, sys
from pathlib import Path
sys.path.insert(0, str(Path(sys.argv[1]) / 'tools/install'))
from test_model_provider import fixture
Path(sys.argv[2]).write_text(json.dumps(fixture()))
PYCONFIG

mattermost_host=""
profile_arguments=(--profile "$deployment_profile")
if [[ "$deployment_profile" == web-with-mattermost ]]; then
  mattermost_host=chat.example.com
  profile_arguments+=(--mattermost-host "$mattermost_host")
fi
for invalid_host in "" '*.example.com' 'chat..example.com' 'chat.-bad.example.com' \
  'https://chat.example.com' 'chat.example.com:443' 'CHAT.example.com' '127.0.0.1'; do
  if "$source_root/tools/dev/render-local.sh" --profile web-with-mattermost \
      --mattermost-host "$invalid_host" --source-root "$source_root" >"$temporary_directory/negative.log" 2>&1 ||
    ! rg -q 'Mattermost host' "$temporary_directory/negative.log"; then
    fail 'Mattermost local renderer does not reject an invalid or absent exact DNS host'
  fi
done
if "$source_root/tools/dev/render-local.sh" --profile web-only \
    --mattermost-host chat.example.com --source-root "$source_root" >"$temporary_directory/negative.log" 2>&1 ||
  ! rg -q 'Mattermost host is forbidden' "$temporary_directory/negative.log"; then
  fail 'web-only local renderer accepts a Mattermost host'
fi

render_arguments=(
  --model-provider-configuration "$temporary_directory/provider.json" --model-provider-default-model vendor/model-v1
  "${profile_arguments[@]}"
  --source-root "$source_root" --cache-root "$cache_root"
  --public-host control.127.0.0.1.nip.io
  --oidc-host sso.127.0.0.1.nip.io
  --tls-mode public-acme
  --kubernetes-service-cidr 10.43.0.1/32
  --kubernetes-endpoint-cidr 127.0.0.1/32 --kubernetes-endpoint-port 6443
  --runner-image registry.local.kodex/kodex/agent-runner@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
  --session-archive-image registry.local.kodex/kodex/session-archive@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
  --stt-hot-reload-image registry.local.kodex/kodex/stt-hot-reload@sha256:5555555555555555555555555555555555555555555555555555555555555555
  --integration-hot-reload-image registry.local.kodex/kodex/integration-hot-reload@sha256:6666666666666666666666666666666666666666666666666666666666666666
  --backup-controller-image registry.local.kodex/kodex/backup-controller@sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc
  --promoted-pull-host pull.127.0.0.1.nip.io
  --role-image-builder-image registry.local.kodex/kodex/role-image-builder@sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd
  --image-admission-image registry.local.kodex/kodex/image-admission@sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee
  --image-admission-tools-image registry.local.kodex/kodex/image-admission-tools@sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff
  --authority-image registry.local.kodex/kodex/internal-rpc-authority@sha256:1111111111111111111111111111111111111111111111111111111111111111
  --provider-apparmor-profile kodex-provider-runtime
  --authority-source-revision 1
  --role-image-input-manifest-digest sha256:2222222222222222222222222222222222222222222222222222222222222222
  --role-image-input-payload-sha256 3333333333333333333333333333333333333333333333333333333333333333
  --role-image-input-source-sha256 4444444444444444444444444444444444444444444444444444444444444444
)
render_role_image_profile() {
  "$source_root/tools/dev/render-local.sh" "${render_arguments[@]}" --output "$1" >/dev/null
}
render_role_image_profile "$render"

if [[ "$deployment_profile" == web-with-mattermost ]]; then
  repeated_render="$temporary_directory/repeated-render.yaml"
  render_role_image_profile "$repeated_render"
  "$source_root/tools/dev/verify-local-profile-render.sh" "$repeated_render" "$deployment_profile" "$mattermost_host"
  mattermost_projection() {
    yq -o=json -I=0 '.' "$1" | jq -scS '
      map(select(.metadata.namespace == "kodex-system") |
        if .kind == "Deployment" and .metadata.name == "interaction-gateway" then
          .spec.template.metadata.annotations["kodex.dev/mattermost-host"]
        elif .kind == "ConfigMap" and (.metadata.name == "interaction-gateway-runtime" or
               (.metadata.name | startswith("egress-gateway-policy-"))) then
          {name:.metadata.name,data:.data}
        else empty end)
    '
  }
  [[ "$(mattermost_projection "$render")" == "$(mattermost_projection "$repeated_render")" ]] ||
    fail 'repeated render changes the exact Mattermost egress projection'
fi

stt_image=registry.local.kodex/kodex/stt-hot-reload@sha256:5555555555555555555555555555555555555555555555555555555555555555
platform_builder_image=pull.127.0.0.1.nip.io/kodex/role-image-builder@sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd
yq -o=json -I=0 '.' "$render" | jq -s -e --arg image "$platform_builder_image" '
  any(.[]; .kind == "Deployment" and .metadata.name == "role-image-builder" and
    any(.spec.template.spec.containers[];
      .name == "role-image-builder" and .image == $image and .imagePullPolicy == "IfNotPresent"))
' >/dev/null || fail 'platform builder does not use the durable promoted pull pin'
platform_archive_image=pull.127.0.0.1.nip.io/kodex/session-archive@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
yq -o=json -I=0 '.' "$render" | jq -s -e --arg image "$platform_archive_image" '
  [.[] | select(.kind == "Deployment" and .metadata.name == "session-archive")] as $deployments |
  [$deployments[0].spec.template.spec.containers[] | select(.name == "session-archive")] as $containers |
  ($deployments | length) == 1 and ($containers | length) == 1 and
  $containers[0].image == $image and
  ([$containers[0].env[] | select(.name == "SESSION_ARCHIVE_WORKER_IMAGE").value] == [$image])
' >/dev/null || fail 'platform archive controller or worker still depends on an ephemeral node cache'
"$source_root/tools/dev/verify-local-profile-render.sh" "$render" "$deployment_profile" "$mattermost_host"
opposite_profile=web-only
[[ "$deployment_profile" != web-only ]] || opposite_profile=web-with-mattermost
if "$source_root/tools/dev/verify-local-profile-render.sh" "$render" "$opposite_profile" >/dev/null 2>&1; then
  fail 'profile verifier accepted a render from another profile'
fi
profile_negative="$temporary_directory/profile-negative.yaml"
for mutation in \
  'select(.kind != "Deployment" or .metadata.name != "interaction-gateway")' \
  '(select(.kind == "Deployment" and .metadata.name == "interaction-gateway") | .spec.template.spec.containers) |= map(select(.name != "platform-worker-grant-agent"))' \
  '(select(.kind == "ConfigMap" and .metadata.name == "internal-rpc-authority-publisher-target-registry") | .data."key-delivery-targets.yaml") |= (from_yaml | .targets |= map(select(.workload_id != "interaction-gateway")) | to_yaml)'; do
  yq "$mutation" "$render" >"$profile_negative"
  if "$source_root/tools/dev/verify-local-profile-render.sh" "$profile_negative" "$deployment_profile" "$mattermost_host" >/dev/null 2>&1; then
    fail "profile verifier accepted missing interaction gateway material: $mutation"
  fi
done
if [[ "$deployment_profile" == web-with-mattermost ]]; then
  for mutation in \
    '(select(.kind == "ConfigMap" and .metadata.name == "interaction-gateway-runtime") | .data.INTERACTION_GATEWAY_ALLOWED_HOSTS) = "foreign.example.com"' \
    '(select(.kind == "Deployment" and .metadata.name == "interaction-gateway") | .spec.template.metadata.annotations."kodex.dev/mattermost-host") = "foreign.example.com"' \
    '(select(.kind == "ConfigMap" and (.metadata.name | test("^egress-gateway-policy-"))) | .data."policy.json") |= (from_json | .spec.destinations |= map(select(.hostname != "chat.example.com")) | to_json)' \
    '(select(.kind == "ConfigMap" and (.metadata.name | test("^egress-gateway-policy-"))) | .data."policy.json") |= (from_json | .metadata.revision = "release-local-fixture" | to_json)' \
    '(select(.kind == "Deployment" and .metadata.name == "egress-gateway") | .spec.template.spec.volumes[] | select(.name == "policy") | .configMap.name) = "different-policy"'; do
    yq "$mutation" "$render" >"$profile_negative"
    if "$source_root/tools/dev/verify-local-profile-render.sh" "$profile_negative" \
        "$deployment_profile" "$mattermost_host" >/dev/null 2>&1; then
      fail 'local Mattermost verifier accepted an inconsistent egress or adapter projection'
    fi
  done
fi
"$source_root/tools/dev/verify-local-stt-render.sh" "$render" "$stt_image"
stt_negative="$temporary_directory/stt-negative.yaml"
for mutation in \
  'select(.kind != "Deployment" or .metadata.name != "stt-tts-service")' \
  '(select(.kind == "Deployment" and .metadata.name == "stt-tts-service") | .spec.template.spec.containers) |= map(select(.name != "internal-rpc-authority-issuer"))' \
  '(select(.kind == "Deployment" and .metadata.name == "stt-tts-service") | .spec.template.spec.containers[] | select(.name == "stt-tts-service") | .readinessProbe.exec) = {"command":["true"]}' \
  '(select(.kind == "Deployment" and .metadata.name == "stt-tts-service") | .spec.template.spec.containers[] | .volumeMounts[] | select(.name == "dev-go-mod") | .readOnly) = false' \
  '(select(.kind == "Deployment" and .metadata.name == "stt-tts-service") | .spec.template.spec.containers[] | select(.name == "stt-tts-service") | .image) = "golang:latest"' \
  '(select(.kind == "ConfigMap" and .metadata.name == "internal-rpc-authority-publisher-target-registry") | .data."key-delivery-targets.yaml") |= (from_yaml | .targets |= map(select(.workload_id != "stt-tts-service")) | to_yaml)' \
  '(select(.kind == "NetworkPolicy" and .metadata.name == "stt-tts-service-exact-runtime-paths") | .spec.egress[].ports[] | select(.port == 8081) | .port) = 8080'; do
  yq "$mutation" "$render" >"$stt_negative"
  if "$source_root/tools/dev/verify-local-stt-render.sh" "$stt_negative" "$stt_image" >/dev/null 2>&1; then
    fail "local STT verifier accepted a broken render: $mutation"
  fi
done

integration_image=registry.local.kodex/kodex/integration-hot-reload@sha256:6666666666666666666666666666666666666666666666666666666666666666
"$source_root/tools/dev/verify-local-integration-render.sh" "$render" "$integration_image"
integration_negative="$temporary_directory/integration-negative.yaml"
for mutation in \
  '(select(.kind == "Deployment" and .metadata.name == "integration-gateway") | .spec.template.spec.containers[] | select(.name == "integration-gateway") | .image) = "docker.io/library/golang:1.26.12-alpine3.24"' \
  '(select(.kind == "Deployment" and .metadata.name == "integration-gateway") | .spec.template.spec.containers[] | select(.name == "integration-gateway") | .securityContext.readOnlyRootFilesystem) = false' \
  '(select(.kind == "Deployment" and .metadata.name == "integration-gateway") | .spec.template.spec.volumes[] | select(.name == "configuration-writeback-scratch") | .emptyDir) = {}'; do
  yq "$mutation" "$render" >"$integration_negative"
  if "$source_root/tools/dev/verify-local-integration-render.sh" "$integration_negative" "$integration_image" >/dev/null 2>&1; then
    fail 'local integration verifier accepted a broken runtime image or storage boundary'
  fi
done

bash "$source_root/scripts/tests/local-email-render-contract-test.sh" "$render"

yq -o=json -I=0 '.' "$render" | jq -s -e '
  . as $resources |
  ["control-plane", "secret-broker", "email-bridge", "runtime-controller",
    "integration-gateway", "interaction-gateway", "automation-scheduler",
    "artifact-retention", "session-archive", "role-image-builder"] as $workers |
  all($workers[]; . as $name |
    any($resources[]; .kind == "Deployment" and .metadata.name == $name and
      .spec.replicas == 1 and .spec.strategy == {type:"Recreate"} and
      any(.spec.template.spec.containers[]?, .spec.template.spec.initContainers[]?;
        (.name | endswith("platform-worker-grant-agent")))))
' >/dev/null || fail 'local worker grant Deployments do not serialize their rollout'

air_version=$(jq -er '.tools.air.version | select(test("^v[0-9]+\\.[0-9]+\\.[0-9]+$"))' \
  "$source_root/tools/dev/components.lock.json")
air_binary="$cache_root/go-tools/air-$air_version"
[[ -x "$air_binary" ]] || fail 'pinned Air executable is absent from the local tool cache'
[[ "$(stat -c '%a' "$air_binary")" == 555 ]] || fail 'pinned Air executable is not read-only executable for every runtime UID'
if readelf -l "$air_binary" | rg -q 'Requesting program interpreter'; then
  fail 'pinned Air executable is dynamically linked and is not portable into the Alpine hot-reload image'
fi

policy_json=$(yq -o=json -I=0 '
  select(.kind == "ConfigMap" and .metadata.name == "kodex-image-admission-policy")
' "$render")
[[ -n "$policy_json" && "$policy_json" != null ]] || fail 'rendered owner intent is absent'
yq -o=json -I=0 '.' "$render" | jq -s -e '
  (first(.[] | select(.kind == "ConfigMap" and
    .metadata.name == "kodex-image-admission-policy")) | .data) as $intent |
  (first(.[] | select(.kind == "ImageAdmissionPolicyParameters" and
    .metadata.name == "kodex-image-admission-policy")) | .spec) as $parameters |
  $intent == $parameters and
  $intent.providerAppArmorProfile == "kodex-provider-runtime"
' >/dev/null || fail 'provider AppArmor profile is not projected into admission parameters'
yq -o=json -I=0 '.' "$render" | jq -s -e '
  any(.[];
    .kind == "NetworkPolicy" and
    .metadata.name == "platform-postgresql-exact-clients" and
    any(.spec.ingress[].from[]?.podSelector;
      .matchLabels["app.kubernetes.io/name"] == "kodex-image-admission" and
      .matchLabels["app.kubernetes.io/component"] == "image-admission" and
      any(.matchExpressions[]?;
        .key == "kodex.dev/image-admission-phase" and
        .operator == "In" and
        (.values | sort) == (["admit","claim","promote"] | sort))))
' >/dev/null || fail 'PostgreSQL ingress omits protected image-admission jobs'
yq -o=json -I=0 '.' "$render" | jq -s -e '
  any(.[];
    .kind == "NetworkPolicy" and
    .metadata.name == "internal-rpc-authority-readback-attestor-exact-paths" and
    any(.spec.ingress[].from[]?.podSelector;
      .matchLabels["app.kubernetes.io/name"] == "kodex-image-admission" and
      .matchLabels["app.kubernetes.io/component"] == "image-admission" and
      any(.matchExpressions[]?;
        .key == "kodex.dev/image-admission-phase" and
        .operator == "In" and
        (.values | sort) == (["admit","claim","promote"] | sort))))
' >/dev/null || fail 'authority attestor ingress omits protected image-admission jobs'
yq -o=json -I=0 '.' "$render" | jq -s -e '
  all(.[] | select(.kind == "NetworkPolicy");
    all((
      ([.spec.podSelector // empty] +
       [.spec.ingress[]?.from[]?.podSelector // empty] +
       [.spec.egress[]?.to[]?.podSelector // empty])[]
    );
      (((.matchLabels["kodex.dev/image-admission-phase"]? != null) or
        any(.matchExpressions[]?;
          .key == "kodex.dev/image-admission-phase")) | not) or
      (.matchLabels["app.kubernetes.io/name"] == "kodex-image-admission" and
       .matchLabels["app.kubernetes.io/component"] == "image-admission")))
' >/dev/null || fail 'image-admission NetworkPolicy selector is based on phase without exact workload identity'
yq -o=json -I=0 '.' "$render" | jq -s -e '
  any(.[];
    .kind == "NetworkPolicy" and
    .metadata.name == "kodex-image-registry-promotion" and
    any(.spec.ingress[].from[]?.podSelector;
      .matchLabels["app.kubernetes.io/name"] == "release-artifact-materializer" and
      .matchLabels["app.kubernetes.io/component"] == "release-bootstrap" and
      .matchLabels["kodex.dev/release-artifact-materializer"] == "true"))
' >/dev/null || fail 'promotion registry ingress does not bind the materializer to its exact workload identity'
yq -o=json -I=0 '.' "$render" | jq -s -e '
  any(.[];
    .kind == "ValidatingAdmissionPolicy" and
    .metadata.name == "kodex-image-admission-controller-jobs" and
    any(.spec.validations[]?.expression;
      contains("object.metadata.labels['"'"'app.kubernetes.io/name'"'"'] == '"'"'kodex-image-admission'"'"'") and
      contains("object.metadata.labels['"'"'app.kubernetes.io/component'"'"'] == '"'"'image-admission'"'"'") and
      contains("object.spec.template.metadata.labels['"'"'kodex.dev/image-admission-phase'"'"'] ==") and
      contains("variables.phase") and
      contains("object.spec.template.metadata.labels['"'"'kodex.dev/image-admission-id'"'"'] ==") and
      contains("variables.admissionId")))
' >/dev/null || fail 'image-admission admission policy does not bind Job and PodTemplate identities'
expected_runtime_contract_digest=$(
  jq -cS . "$source_root/contracts/runtime-controller/v10/agent-runner-input.schema.json" |
    sha256sum | awk '{print $1}'
)
actual_policy_digest=$(jq -cS '.data | del(.orchestrationRevision, .policySHA256)' \
  <<<"$policy_json" | sha256sum | awk '{print $1}')
jq -e --arg policy "$actual_policy_digest" --arg runtime "$expected_runtime_contract_digest" '
  .data.policySHA256 == $policy and
  .data.roleRuntimeContractRevision == "5" and
  .data.roleRuntimeContractSHA256 == $runtime
' <<<"$policy_json" >/dev/null ||
  fail 'local policy or role runtime contract identity is not content-addressed'
source_revision=$(git -C "$source_root" rev-parse HEAD)
source_digest=$(
  cd -- "$source_root"
  {
    printf 'BASE_TREE\0%s\0' "$(git rev-parse 'HEAD^{tree}')"
    git diff --no-ext-diff --binary HEAD --
    while IFS= read -r -d '' path; do
      printf 'UNTRACKED\0%s\0' "$path"
      if [[ -L "$path" ]]; then
        printf 'SYMLINK\0%s\0' "$(readlink -- "$path")"
      elif [[ -f "$path" ]]; then
        sha256sum -- "$path"
      else
        printf 'OTHER\0'
      fi
    done < <(git ls-files --others --exclude-standard -z)
  } | sha256sum | awk '{print $1}'
)
source_dirty=false
[[ -z "$(git -C "$source_root" status --porcelain --untracked-files=all)" ]] || source_dirty=true
yq -o=json -I=0 '.' "$render" | jq -s -e \
  --arg source_revision "$source_revision" --arg source_digest "$source_digest" \
  --arg source_dirty "$source_dirty" --arg profile "$deployment_profile" '
    . as $resources |
    (first($resources[] | select(.kind == "ConfigMap" and
      .metadata.namespace == "kodex-system" and
      .metadata.name == "kodex-dev-source-provenance")) | .data) as $provenance |
    ($provenance | del(.mailSourceSHA256, .mailConfigurationRevision, .mailConfigurationDigest, .mailPolicyDigest)) == {
      sourceRevision:$source_revision,
      deploymentProfile:$profile,
      sourceContentSHA256:$source_digest,
      sourceDirty:$source_dirty
    } and
    all($resources[] | select(.kind == "Deployment" or .kind == "StatefulSet" or
      .kind == "Job");
      .spec.template.metadata.annotations["kodex.dev/source-revision"] ==
        $source_revision and
      .spec.template.metadata.annotations["kodex.dev/source-content-sha256"] ==
        $source_digest and
      .spec.template.metadata.annotations["kodex.dev/deployment-profile"] == $profile)
  ' >/dev/null || fail 'rendered source provenance is not bound to the actual worktree content'
[[ "$actual_policy_digest" != "$source_digest" &&
  "$expected_runtime_contract_digest" != "$source_digest" ]] ||
  fail 'policy, role runtime contract, and source revision identities unexpectedly collide'
yq -o=json -I=0 '.' "$render" | jq -s -e '
  all(.[];
    .kind != "ServersTransport" or .metadata.name != "staff-control-center") and
  any(.[];
    .kind == "Service" and .metadata.name == "staff-control-center" and
    (.metadata.annotations // {} |
      has("traefik.ingress.kubernetes.io/service.serverstransport") | not) and
    .spec.ports == [{"name":"http","port":8080,"targetPort":"http","protocol":"TCP"}]) and
  any(.[];
    .kind == "Role" and .metadata.name == "image-admission-controller" and
    any(.rules[];
      .apiGroups == ["batch"] and .resources == ["jobs"] and
      (.verbs | sort) == (["create","delete","get","list"] | sort)) and
    any(.rules[];
      .apiGroups == [""] and .resources == ["persistentvolumeclaims"] and
      (.verbs | sort) == (["create","delete","get","list","update"] | sort)))
' >/dev/null || fail 'image admission controller cannot clean terminal jobs and workspaces'
yq -o=json -I=0 '.' "$render" | jq -s -e '
  any(.[];
    .kind == "Ingress" and .metadata.name == "staff-control-center" and
    .metadata.annotations["traefik.ingress.kubernetes.io/router.middlewares"] ==
      "kodex-system-oauth2-control-center-chain@kubernetescrd,kodex-system-staff-control-center-retry@kubernetescrd" and
    .spec.rules[0].http.paths[0].backend.service.port.name == "http") and
  any(.[];
    .kind == "Ingress" and .metadata.name == "staff-control-center-api" and
    .metadata.annotations["traefik.ingress.kubernetes.io/router.middlewares"] ==
      "kodex-system-oauth2-control-center-auth@kubernetescrd" and
    .spec.rules[0].http.paths[0].backend.service ==
      {name:"control-api-gateway",port:{name:"https"}})
' >/dev/null || fail 'public hot-reload render does not enforce Control Center OAuth routing'
yq -o=json -I=0 '.' "$render" | jq -s -e '
  all(.[] | select(.kind == "Deployment" or .kind == "StatefulSet" or
      .kind == "Job");
    all(((.spec.template.spec.initContainers // []) +
        (.spec.template.spec.containers // []))[];
      ([.env[]? | select(.name == "OTEL_SDK_DISABLED" and .value == "true")] |
        length) == 1))
' >/dev/null || fail 'local render does not disable telemetry in every workload container'
yq -o=json -I=0 '.' "$render" | jq -s -e '
  (first(.[] | select(.kind == "ConfigMap" and
    .metadata.name == "kodex-image-admission-policy")) | .data) as $policy |
  all(.[] | select(.kind == "Deployment" or .kind == "StatefulSet" or
      .kind == "Job");
    .spec.template.metadata.annotations[
      "kodex.dev/runtime-admission-policy-sha256"] == $policy.policySHA256 and
    all(((.spec.template.spec.initContainers // []) +
        (.spec.template.spec.containers // []))[];
      all((.env // [])[];
        .valueFrom.configMapKeyRef.name != "kodex-image-admission-policy"))) and
  any(.[];
    .kind == "Deployment" and .metadata.name == "runtime-controller" and
    .spec.template.metadata.annotations["kodex.dev/controller-image"] ==
      ([.spec.template.spec.containers[] |
        select(.name == "runtime-controller") | .image] | first) and
    .spec.template.metadata.annotations["kodex.dev/authority-image"] ==
      ([ (.spec.template.spec.containers[]?, .spec.template.spec.initContainers[]?) |
        select(.name == "internal-rpc-authority-issuer") | .image] | first) and
    all(.spec.template.metadata.annotations["kodex.dev/controller-image"],
        .spec.template.metadata.annotations["kodex.dev/authority-image"];
      test("@sha256:[a-f0-9]{64}$")) and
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
      .value] | first) == $policy.roleRuntimeContractSHA256)
' >/dev/null || fail 'runtime-controller annotations do not match effective hot-reload images'
yq -o=json -I=0 '.' "$render" | jq -s -e '
  first(.[] | select(.kind == "Deployment" and .metadata.name == "runtime-controller")) |
  .spec.template.spec as $pod |
  any($pod.volumes[];
    .name == "artifact-spool" and .emptyDir.sizeLimit == "2Gi" and
    (.emptyDir.medium // "") == "") and
  any($pod.containers[];
    .name == "runtime-controller" and
    .resources.requests["ephemeral-storage"] == "128Mi" and
    .resources.limits["ephemeral-storage"] == "2Gi" and
    any(.volumeMounts[];
      .name == "artifact-spool" and
      .mountPath == "/var/lib/kodex/runtime-controller/artifact-spool" and
      (.readOnly // false) == false and .subPath == "controller")) and
  any($pod.initContainers[];
    .name == "artifact-spool-init" and .securityContext.runAsUser == 10001 and
    .command == ["/bin/sh", "-ec"] and
    any(.volumeMounts[]; .name == "artifact-spool" and has("subPath") == false)) and
  all(($pod.containers + ($pod.initContainers // []))[];
    .name == "runtime-controller" or .name == "artifact-spool-init" or
    all(.volumeMounts[]?; .name != "artifact-spool"))
' >/dev/null || fail 'runtime-controller artifact spool storage boundary is invalid'
yq -o=json -I=0 '.' "$render" | jq -s -e '
  any(.[];
    .kind == "Deployment" and .metadata.name == "internal-rpc-authority-publisher" and
    any(.spec.template.spec.volumes[];
      .name == "dev-go-tools" and (.hostPath.path | endswith("/go-tools"))) and
    any(.spec.template.spec.volumes[];
      .name == "dev-go-sumdb" and (.hostPath.path | endswith("/go-sumdb"))) and
    any(.spec.template.spec.volumes[];
      .name == "dev-build-publisher" and
      (.hostPath.path | endswith("/go-build-v2/internal-rpc-authority-publisher-publisher"))) and
    any(.spec.template.spec.containers[];
      .name == "publisher" and .command == ["/workspace/tools/dev/run-go-hot-reload.sh"] and
      any(.volumeMounts[]; .name == "dev-go-tools" and .mountPath == "/go/tools" and
        .readOnly == true) and
      any(.volumeMounts[]; .name == "dev-go-mod" and .mountPath == "/go/pkg/mod" and
        .readOnly == true) and
      any(.volumeMounts[]; .name == "dev-go-sumdb" and .mountPath == "/go/pkg/sumdb" and
        .readOnly == true) and
      any(.volumeMounts[]; .name == "dev-build-publisher" and
        .mountPath == "/go/build-cache" and (.readOnly // false) == false) and
      any(.env[]; .name == "GOMODCACHE" and .value == "/go/pkg/mod") and
      any(.env[]; .name == "GOCACHE" and .value == "/go/build-cache/cache") and
      any(.env[]; .name == "GOTMPDIR" and (.value | startswith("/go/build-cache/"))) and
      all(.env[]; .name != "GOSUMDB" or .value != "off"))) and
  any(.[];
    .kind == "PersistentVolumeClaim" and
    .metadata.name == "kodex-image-registry-evidence" and
    .metadata.labels["app.kubernetes.io/name"] == "kodex-image-registry" and
    .metadata.labels["kodex.dev/local-profile"] == "hot-reload" and
    .spec.accessModes == ["ReadWriteOnce"] and
    .spec.resources.requests.storage == "10Gi") and
  any(.[];
    .kind == "Deployment" and .metadata.name == "kodex-image-registry-evidence" and
    any(.spec.template.spec.volumes[];
      .name == "data" and
      .persistentVolumeClaim.claimName == "kodex-image-registry-evidence")) and
  any(.[];
    .kind == "Deployment" and .metadata.name == "kodex-image-registry-pull" and
    any(.spec.template.spec.containers[];
      .name == "certificate-guard" and
      any(.env[];
        .name == "READBACK_IMAGE" and
        .value == "pull.127.0.0.1.nip.io/kodex/control-plane@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")))
' >/dev/null || fail 'hot-reload frontend, tool, evidence PVC, or pull readiness contract is invalid'
yq -o=json -I=0 '.' "$render" | jq -s -e '
  first(.[] | select(.kind == "Deployment" and .metadata.name == "staff-control-center")) |
  .spec.template.spec as $pod |
  any($pod.volumes[]; .name == "dev-node-modules" and
    (.hostPath.path | test("/frontend-v1/[a-f0-9]{64}/node_modules$"))) and
  any($pod.volumes[]; .name == "dev-frontend-tmp" and has("emptyDir")) and
  any($pod.containers[]; .image as $image |
    .name == "staff-control-center" and
    any(.env[]; .name == "KODEX_DEV_NODE_IMAGE" and .value == $image) and
    any(.env[]; .name == "KODEX_DEV_CACHE_DIR" and .value == "/tmp/vite-cache") and
    any(.volumeMounts[]; .name == "dev-node-modules" and .readOnly == true) and
    any(.volumeMounts[]; .name == "dev-frontend-source" and .readOnly == true) and
    any(.volumeMounts[]; .name == "dev-frontend-identity" and .readOnly == true) and
    any(.volumeMounts[]; .name == "runtime-config" and .readOnly == true))
' >/dev/null || fail 'frontend offline cache boundary is invalid'
expected_frontend_sha256=$("$source_root/tools/dev/resolve-local-dockerfile-frontend.sh" \
  --source-root "$source_root" --format digest)
actual_frontend_sha256=$(jq -er '.data.frontendSHA256' <<<"$policy_json")
[[ "$actual_frontend_sha256" == "$expected_frontend_sha256" ]] ||
  fail 'owner intent frontend digest does not match the versioned frontend source'
jobs="$temporary_directory/admission-jobs.yaml"
IMAGE_ADMISSION_POLICY_JSON="$policy_json" \
  "$source_root/tools/render-image-admission-job.sh" staging \
  "v20260830000000-$source_revision" all >"$jobs"

yq -o=json -I=0 '.' "$jobs" | jq -s -e '
  ([.[] | select(.kind == "PersistentVolumeClaim")] | length) == 1 and
  ([.[] | select(.kind == "Job") |
    .metadata.labels["kodex.dev/image-admission-phase"]] | sort) ==
      (["admit","claim","promote","scan","sign"] | sort) and
  all(.[] | select(.kind == "Job");
    .spec.backoffLimit == 0 and
    .spec.template.metadata.labels["kodex.dev/local-profile"] == "hot-reload" and
    (.spec.template.spec.containers | length) > 0 and
    all(.spec.template.spec.containers[];
      .image | test("@sha256:[a-f0-9]{64}$"))) and
  all(.[] | select(.kind == "Job" and
      (.metadata.labels["kodex.dev/image-admission-phase"] |
        IN("claim", "admit", "promote")));
    ([.spec.template.spec.initContainers[] |
      select(.name == "internal-rpc-authority-issuer") |
      .env[]? |
      select(.name == "OTEL_SDK_DISABLED" and .value == "true")] |
      length) == 1 and
    any(.spec.template.spec.initContainers[];
      .name == "internal-rpc-authority-issuer" and
      any(.volumeMounts[];
        .name == "authority-bootstrap-roots" and
        .mountPath == "/usr/local/share/internal-rpc-authority/manifest-root" and
        .readOnly == true)) and
    any(.spec.template.spec.volumes[];
      .name == "authority-bootstrap-roots" and
      .secret.secretName == "internal-rpc-authority-bootstrap-roots" and
      .secret.defaultMode == 444 and
      .secret.items == [
        {"key":"manifest-root-public.jwk","path":"bootstrap-public.jwk"},
        {"key":"manifest-root-metadata.json","path":"bootstrap-metadata.json"}
      ]) and
    any(.spec.template.spec.volumes[];
      .name == "authority-sockets" and
      .emptyDir.sizeLimit == "64Mi"))
' >/dev/null || fail 'real admission renderer did not materialize all exact phases'

yq -o=json -I=0 '.' "$render" | jq -s -e '
  any(.[];
    .kind == "Deployment" and .metadata.name == "secret-broker" and
    all(.spec.template.spec.initContainers[]?; .name != "codex-cli-install") and
    all(.spec.template.spec.containers[]?;
      all(.env[]?; .name != "SECRET_BROKER_CODEX_BINARY") and
      all(.volumeMounts[]?; .name != "codex-cli")) and
    all(.spec.template.spec.volumes[]?; .name != "codex-cli"))
' >/dev/null || fail 'secret-broker retains a retired runtime dependency'

if rg -n '__KODEX_[A-Z0-9_]+__|@sha256:0{64}' "$render" "$jobs" >/dev/null; then
  fail 'rendered supply-chain contains unresolved values'
fi
python3 - "$render" "$jobs" <<'PY'
import json, re, sys, yaml
from pathlib import Path
for path in sys.argv[1:]:
    raw = Path(path).read_text()
    hosts = set(re.findall(r'[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+)*\.invalid\b', raw))
    assert hosts <= {'gateway.example.invalid', 'second.example.invalid'}, 'unresolved synthetic render hostname'
resources = list(filter(None, yaml.safe_load_all(Path(sys.argv[1]).read_text())))
providers = [r for r in resources if r['kind'] == 'ConfigMap' and r['metadata']['name'].startswith('kodex-model-provider-')]
assert len(providers) == 1
catalog = json.loads(providers[0]['data']['provider.json'])
assert catalog['schema'] == 'kodex.model-provider-catalog/v1'
assert catalog['default_provider'] == 'opencode-test-gateway'
assert catalog['default_model'] == 'vendor/model-v1'
assert {p['provider_id']: p['base_url'] for p in catalog['providers']} == {
    'test-gateway': 'https://gateway.example.invalid/v1',
    'second-gateway': 'https://second.example.invalid/v1',
}
for r in resources:
    if r['kind'] in ('Deployment', 'StatefulSet', 'Job'):
        pod = r['spec']['template']['spec']
        for c in pod.get('initContainers', []) + pod.get('containers', []):
            for e in c.get('env', []):
                if e['name'] == 'GOWORK':
                    assert e['value'] == 'off', 'YAML scalar changed the Go workspace setting'
PY

printf 'Kodex local RoleImage render contract test passed\n'
