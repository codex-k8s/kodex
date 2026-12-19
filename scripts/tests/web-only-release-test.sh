#!/usr/bin/env bash
set -euo pipefail

fail() { printf 'Web-only release test failed: %s\n' "$*" >&2; exit 1; }
repository_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
python3 -B "$repository_root/scripts/tests/portable-rbac-test.py"
temporary_directory=$(mktemp -d)
trap 'rm -rf -- "$temporary_directory"' EXIT
render="$temporary_directory/render.yaml"
kubectl kustomize "$repository_root/deploy/k8s/profiles/web-only" >"$render"
optional_render="$temporary_directory/with-mattermost.yaml"
kubectl kustomize "$repository_root/deploy/k8s/profiles/web-with-mattermost" >"$optional_render"
# Реальные оба profiles должны доставлять совместимый opt-in всем consumers.
PYTHONPATH="$repository_root/tools/install" python3 - "$render" "$optional_render" <<'PYTHON'
import sys,yaml
from workspace_storage_profile import transform, PROFILE
for path in sys.argv[1:]:
    with open(path) as stream: original=list(filter(None,yaml.safe_load_all(stream)))
    # Unmaterialized base содержит прежний ABI pin; final release renderer задаёт ABI5.
    for item in original:
        if item['kind']=='ConfigMap' and 'roleRuntimeContractRevision' in item.get('data',{}):
            item['data']['roleRuntimeContractRevision']='5'
    # Проверяем конечную политику шлюза на обоих профилях. Порт 80 не открывает
    # служебные адреса и не предоставляется потребителям шлюза.
    from ipaddress import ip_address, ip_network
    gateway=next(item for item in original if item['kind']=='NetworkPolicy' and item['metadata']['name']=='egress-gateway-exact-runtime-paths')
    rules=[rule for rule in gateway['spec']['egress'] if {'protocol':'TCP','port':80} in rule.get('ports',[])]
    assert len(rules)==1 and len(rules[0]['to'])==2 and len(rules[0]['ports'])==1
    blocks=[peer['ipBlock'] for peer in rules[0]['to']]
    def public_route(value):
        address=ip_address(value)
        return any(address in ip_network(block['cidr']) and all(address not in ip_network(exclusion) for exclusion in block['except']) for block in blocks)
    assert all(map(public_route, ['93.184.216.34', '2606:4700:4700::1111']))
    assert not any(map(public_route, ['10.0.0.1','100.64.0.1','127.0.0.1','169.254.169.254','172.16.0.1','192.168.0.1','192.0.2.1','::1','2001:db8::1','fc00::1','fe80::1']))
    selected=transform(original, PROFILE)
    assert transform(selected, PROFILE)==selected
    assert transform(original, 'disabled')==original
print('Workspace storage profile render: PASS')
PYTHON
# Gateway остаётся внутренним Service: публичный API принадлежит ingress PWA.
# Каждый overlay должен собираться отдельно, без ссылки на удалённый Ingress.
for gateway_environment in staging production; do
  gateway_render="$temporary_directory/gateway-$gateway_environment.yaml"
  kubectl kustomize "$repository_root/deploy/k8s/overlays/$gateway_environment/control-api-gateway" >"$gateway_render"
  yq -o=json -I=0 '.' "$gateway_render" | jq -s -e --arg environment "$gateway_environment" '
    map(select(.kind != null)) as $resources |
    all($resources[]; .kind != "Ingress") and
    ([ $resources[] | select(.kind == "Deployment" and .metadata.name == "control-api-gateway") ] | length) == 1 and
    any($resources[];
      .kind == "Deployment" and .metadata.name == "control-api-gateway" and
      .metadata.namespace == "kodex-system" and
      .metadata.labels."kodex.dev/environment" == $environment and
      .spec.template.metadata.labels."kodex.dev/environment" == $environment) and
    any($resources[];
      .kind == "Service" and .metadata.name == "control-api-gateway" and
      .metadata.namespace == "kodex-system" and (.spec.type // "ClusterIP") == "ClusterIP")
  ' >/dev/null || fail "standalone gateway overlay has an invalid boundary: $gateway_environment"
done
yq -o=json -I=0 '.' "$render" | jq -s '.' >"$temporary_directory/base.json"
yq -o=json -I=0 '.' "$optional_render" | jq -s '.' >"$temporary_directory/optional.json"
jq -n -e --slurpfile base "$temporary_directory/base.json" \
  --slurpfile optional "$temporary_directory/optional.json" '
  def identities: map(select(.kind != null) |
    [.apiVersion, .kind, (.metadata.namespace // ""), .metadata.name]);
  (($base[0] | identities) - ($optional[0] | identities) | length) == 0
' >/dev/null || fail 'optional profile omits common deployment resources'
for profile_render in "$render" "$optional_render"; do
  yq -r 'select(.kind == "ConfigMap" and .metadata.name == "internal-rpc-authority-publisher-target-registry") |
    .data."key-delivery-targets.yaml"' "$profile_render" |
    yq -o=json -I=0 '.' >"$profile_render.targets.json"
done
jq -n -e --slurpfile base "$render.targets.json" \
  --slurpfile optional "$optional_render.targets.json" '
  ($base[0].targets - $optional[0].targets | length) == 0 and
  ($base[0] | del(.targets)) == ($optional[0] | del(.targets))
' >/dev/null || fail 'optional profile changes or omits common authority targets'

yq -o=json -I=0 '.' "$render" | jq -s -e '
  map(select(.kind != null)) as $resources |
  ($resources | length) > 0 and
  ($resources | group_by([.apiVersion,.kind,(.metadata.namespace // ""),.metadata.name]) |
    all(.[]; length == 1))
' >/dev/null || fail 'release render has duplicate resources'
if yq -e 'select(.kind == "SecretProviderClass" or
  (.apiVersion | test("secrets.hashicorp.com|vault.banzaicloud.com")))' "$render" >/dev/null 2>&1; then
  fail 'release render contains a retired secret provider resource'
fi
yq -e 'select(.apiVersion == "cert-manager.io/v1" and .kind == "Certificate" and
    .metadata.name == "staff-control-center-public") |
  .metadata.labels["app.kubernetes.io/part-of"] == "kodex" and
  .metadata.labels["kodex.dev/owner-intent"] == "true" and
  .spec.secretName == "staff-control-center-public-tls"' "$render" >/dev/null ||
  fail 'public TLS Certificate disagrees with the installer ownership contract'
[[ $(yq -N -r 'select(.kind == "StatefulSet") | .metadata.name' "$render" | sort -u | wc -l) -eq 3 ]] ||
  fail 'web-only stateful dependency count is invalid'
for workload in kodex-postgresql kodex-nats email-bridge-postgresql; do
  WORKLOAD_NAME="$workload" yq -e \
    'select(.kind == "StatefulSet" and .metadata.name == strenv(WORKLOAD_NAME))' "$render" >/dev/null ||
    fail "stateful dependency is absent: $workload"
done
yq -o=json -I=0 '.' "$render" | jq -s -e '
  any(.[];
    .kind == "Deployment" and .metadata.name == "session-archive" and
    .metadata.namespace == "kodex-system" and
    any(.spec.template.spec.containers[];
      .name == "session-archive" and
      .image == "kodex-image-registry.kodex-system.svc.cluster.local:5000/kodex/session-archive@sha256:0000000000000000000000000000000000000000000000000000000000000000" and
      (.image as $sessionImage |
        any(.env[];
          .name == "SESSION_ARCHIVE_WORKER_IMAGE" and .value == $sessionImage))) and
    any(.spec.template.spec.containers[];
      .name == "internal-rpc-authority-issuer") and
    any(.spec.template.spec.containers[];
      .name == "platform-worker-grant-agent")) and
  any(.[];
    .kind == "NetworkPolicy" and
    .metadata.name == "session-archive-exact-paths" and
    any(.spec.egress[];
      any(.to[]?;
        .ipBlock.cidr == "__KODEX_KUBERNETES_API_SERVICE_CIDR__") and
      any(.ports[]?; .protocol == "TCP" and .port == 443)))
' >/dev/null || fail 'session archive release wiring is incomplete'
yq -o=json -I=0 '.' "$render" | jq -s -e '
  any(.[];
    .kind == "Deployment" and .metadata.name == "control-plane" and
    any(.spec.template.spec.containers[];
      .name == "control-plane" and
      any(.env[]; .name == "CONTROL_PLANE_SECRET_BROKER_TARGET" and
        .value == "dns:///secret-broker.kodex-system.svc:8443") and
      any(.env[]; .name == "CONTROL_PLANE_SECRET_BROKER_TLS_SERVER_NAME" and
        .value == "secret-broker.kodex-system.svc.cluster.local") and
      any(.env[]; .name == "CONTROL_PLANE_PROVIDER_AUTHORITY_RESOLVER_TARGET" and
        .value == "dns:///127.0.0.1:8443") and
      any(.env[]; .name == "CONTROL_PLANE_PROVIDER_AUTHORITY_RESOLVER_TLS_SERVER_NAME" and
        .value == "control-plane.kodex-system.svc.cluster.local")) and
    any(.spec.template.spec.containers[];
      .name == "internal-rpc-authority-issuer" and
      .readinessProbe.httpGet.path == "/readyz" and
      any(.env[]; .name == "INTERNAL_RPC_AUTHORITY_POSTGRES_EXPECTED_SESSION_USER" and
        .valueFrom.secretKeyRef.name == "internal-rpc-authority-control-plane-issuer-postgresql")) and
    any(.spec.template.spec.containers[];
      .name == "control-plane-platform-worker-grant-agent" and
      .readinessProbe.httpGet.path == "/readyz") and
    ([.spec.template.spec.volumes[]?.secret.secretName |
      select(. == "internal-rpc-authority-control-plane-issuer-key" or
        . == "internal-rpc-authority-control-plane-issuer-postgresql" or
        . == "internal-rpc-authority-control-plane-issuer-readback-credential" or
        . == "internal-rpc-authority-control-plane-issuer-readback-possession" or
        . == "internal-rpc-authority-control-plane-issuer-restore-credential" or
        . == "internal-rpc-authority-control-plane-issuer-restore-ack")] | unique | length) == 6) and
  any(.[];
    .kind == "Deployment" and .metadata.name == "secret-broker" and
    any(.spec.template.spec.containers[];
      .name == "secret-broker" and
      any(.env[]; .name == "INTERNAL_RPC_AUTHORITY_VERIFIER_SOCKET" and
        .value == "/run/kodex/internal-rpc-authority/verifier.sock")) and
    any(.spec.template.spec.containers[];
      .name == "internal-rpc-authority-verifier" and
      .readinessProbe.httpGet.path == "/readyz" and
      any(.env[]; .name == "INTERNAL_RPC_AUTHORITY_WORKLOAD_ID" and .value == "secret-broker") and
      any(.env[]; .name == "INTERNAL_RPC_AUTHORITY_POSTGRES_EXPECTED_SESSION_USER" and
        .valueFrom.secretKeyRef.name == "internal-rpc-authority-secret-broker-verifier-postgresql")) and
    ([.spec.template.spec.volumes[]?.secret.secretName |
      select(. == "internal-rpc-authority-secret-broker-verifier-postgresql" or
        . == "internal-rpc-authority-secret-broker-verifier-readback-credential" or
        . == "internal-rpc-authority-secret-broker-verifier-readback-possession" or
        . == "internal-rpc-authority-secret-broker-verifier-restore-credential" or
        . == "internal-rpc-authority-secret-broker-verifier-restore-ack")] | unique | length) == 5)
' >/dev/null || fail 'provider credential authority sidecars and readiness are incomplete'
yq -o=json -I=0 '.' "$render" | jq -s -e '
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
    .kind == "Deployment" and .metadata.name == "runtime-controller" and
    .spec.template.spec.terminationGracePeriodSeconds == 240 and
    any(.spec.template.spec.volumes[]?;
      .name == "runtime-egress-ca" and .secret.secretName == "runtime-egress-proxy-ca" and
      .secret.items == [{"key":"tls.crt","path":"ca.crt"}]) and
    any(.spec.template.spec.containers[]?.volumeMounts[]?;
      .name == "runtime-egress-ca" and .readOnly == true and
      .mountPath == "/var/run/config/kodex/runtime-controller/egress-ca")) and
  any($resources[];
    .kind == "NetworkPolicy" and
    .metadata.name == "runtime-controller-exact-paths" and
    any(.spec.egress[];
      any(.to[]?.podSelector.matchLabels?;
        .["app.kubernetes.io/name"] == "secret-broker" and
        .["app.kubernetes.io/component"] == "secret-broker") and
      any(.ports[]?; .protocol == "TCP" and .port == 8443))) and
  any($resources[];
    .kind == "NetworkPolicy" and .metadata.name == "runtime-controller-exact-paths" and
    any(.spec.egress[];
      .ports == [{"protocol":"TCP","port":8087}] and
      .to == [{"podSelector":{"matchLabels":{"app.kubernetes.io/name":"egress-gateway",
        "app.kubernetes.io/component":"platform-egress"}}}])) and
  any($resources[];
    .kind == "NetworkPolicy" and .metadata.name == "egress-gateway-exact-runtime-paths" and
    any(.spec.ingress[];
      .ports == [{"protocol":"TCP","port":8087}] and
      .from == [{"namespaceSelector":{"matchLabels":{"kubernetes.io/metadata.name":"kodex-system"}},
        "podSelector":{"matchLabels":{"app.kubernetes.io/name":"runtime-controller",
          "app.kubernetes.io/component":"internal-controller"}}}])) and
  any($resources[];
    .kind == "Service" and .metadata.name == "egress-gateway" and
    any(.spec.ports[]?;
      .name == "web-read-tls" and .port == 8087 and .targetPort == "web-read-tls")) and
  any($resources[];
    .kind == "Deployment" and .metadata.name == "egress-gateway" and
    any(.spec.template.spec.containers[]?.ports[]?;
      .name == "web-read-tls" and .containerPort == 8087 and .protocol == "TCP")) and
  any($resources[];
    .kind == "PrometheusRule" and .metadata.name == "runtime-controller" and
    any(.spec.groups[].rules[];
      .alert == "RuntimeWorkspaceCanaryFailed" and
      .annotations.runbook_url ==
        "https://github.com/codex-k8s/kodex/blob/main/docs/runbooks/runtime-controller.md"))
' >/dev/null || fail 'runtime controller credential projection render contract is incomplete'
yq -o=json -I=0 '.' "$render" | jq -s -e '
  any(.[]; .kind == "NetworkPolicy" and
    .metadata.name == "control-plane-internal-rpc-authority-issuer-exact-paths" and
    any(.spec.egress[]; any(.to[]?.podSelector.matchLabels?;
      .["app.kubernetes.io/name"] == "kodex-postgresql") and
      any(.ports[]; .protocol == "TCP" and .port == 5432)) and
    any(.spec.egress[]; any(.to[]?.podSelector.matchLabels?;
      .["app.kubernetes.io/name"] == "internal-rpc-authority-readback-attestor") and
      any(.ports[]; .protocol == "TCP" and .port == 8443)) and
    any(.spec.egress[]; any(.to[]?.podSelector.matchLabels?;
      .["app.kubernetes.io/name"] == "internal-rpc-authority-restore-controller") and
      any(.ports[]; .protocol == "TCP" and .port == 8443))) and
  any(.[]; .kind == "NetworkPolicy" and .metadata.name == "control-plane-exact-runtime-paths" and
    any(.spec.egress[]; any(.to[]?.podSelector.matchLabels?;
      .["app.kubernetes.io/name"] == "secret-broker" and
      .["app.kubernetes.io/component"] == "secret-broker") and
      any(.ports[]; .protocol == "TCP" and .port == 8443))) and
  any(.[]; .kind == "NetworkPolicy" and .metadata.name == "secret-broker-exact-runtime-paths" and
    any(.spec.ingress[]; any(.from[]?.podSelector.matchLabels?;
      .["app.kubernetes.io/name"] == "control-plane") and
      any(.ports[]; .protocol == "TCP" and .port == 8443)) and
    any(.spec.ingress[]; any(.from[]?.podSelector.matchLabels?;
      .["app.kubernetes.io/name"] == "runtime-controller" and
      .["app.kubernetes.io/component"] == "internal-controller") and
      any(.ports[]; .protocol == "TCP" and .port == 8443)) and
    any(.spec.ingress[]; any(.from[]?.podSelector.matchLabels?;
      .["app.kubernetes.io/name"] == "stt-tts-service" and
      .["app.kubernetes.io/component"] == "internal-service") and
      any(.ports[]; .protocol == "TCP" and .port == 8443))) and
  any(.[]; .kind == "Service" and .metadata.name == "secret-broker" and
    any(.spec.ports[]; .name == "verify-metrics" and .port == 9092)) and
  any(.[]; .kind == "Role" and .metadata.name == "internal-rpc-authority-publisher" and
    (["internal-rpc-authority-control-plane-issuer-key",
      "internal-rpc-authority-control-plane-issuer-readback-credential",
      "internal-rpc-authority-control-plane-issuer-readback-possession",
      "internal-rpc-authority-control-plane-issuer-restore-credential",
      "internal-rpc-authority-control-plane-issuer-restore-ack",
      "internal-rpc-authority-secret-broker-verifier-readback-credential",
      "internal-rpc-authority-secret-broker-verifier-readback-possession",
      "internal-rpc-authority-secret-broker-verifier-restore-credential",
      "internal-rpc-authority-secret-broker-verifier-restore-ack"] -
      .rules[0].resourceNames | length) == 0 and
    (.rules[0].verbs | sort) == ["get", "update"]) and
  any(.[]; .kind == "Role" and .metadata.name == "secret-broker-runtime-secrets" and
    (.rules[0].resources | sort) == ["secrets"] and
    (.rules[0].verbs | sort) == ["create", "delete", "get", "list", "update"]) and
  any(.[]; .kind == "RoleBinding" and .metadata.name == "internal-rpc-authority-publisher" and
    (.rules | not) and .roleRef.kind == "Role" and
    .roleRef.name == "internal-rpc-authority-publisher")
' >/dev/null || fail 'provider credential TLS and exact network paths are incomplete'
yq -N -r '
  select(.kind == "ConfigMap" and
    .metadata.name == "internal-rpc-authority-publisher-target-registry") |
  .data["key-delivery-targets.yaml"]
' "$render" | yq -e '
  .source_revision == 9 and
  ([.targets[] | select(.workload_id == "control-plane" and
    .role == "AUTHORIZATION_ISSUER" and
    .database_identity.login_principal == "ira_control_plane_issuer_g1" and
    .auth_private_key.secret_name == "internal-rpc-authority-control-plane-issuer-key" and
    .readback.credential_secret_name == "internal-rpc-authority-control-plane-issuer-readback-credential" and
    .readback.possession_key_secret_name == "internal-rpc-authority-control-plane-issuer-readback-possession" and
    .restore_coordination.role_credential_secret_name == "internal-rpc-authority-control-plane-issuer-restore-credential" and
    .restore_coordination.ack_key_secret_name == "internal-rpc-authority-control-plane-issuer-restore-ack")] | length) == 1 and
  ([.targets[] | select(.workload_id == "secret-broker" and
    .role == "AUTHORIZATION_VERIFIER" and
    .database_identity.login_principal == "ira_secret_broker_verifier_g1" and
    .readback.credential_secret_name == "internal-rpc-authority-secret-broker-verifier-readback-credential" and
    .readback.possession_key_secret_name == "internal-rpc-authority-secret-broker-verifier-readback-possession" and
    .restore_coordination.role_credential_secret_name == "internal-rpc-authority-secret-broker-verifier-restore-credential" and
    .restore_coordination.ack_key_secret_name == "internal-rpc-authority-secret-broker-verifier-restore-ack")] | length) == 1
' >/dev/null || fail 'provider credential publisher delivery targets are incomplete'
expected_policy_revision=$(jq -er '.policy_revision' \
  "$repository_root/deploy/k8s/base/internal-rpc-authority-publisher/authority-policy.json")
yq -N -r '
  select(.kind == "ConfigMap" and
    .metadata.name == "internal-rpc-authority-publisher-target-registry") |
  .data["authority-policy.json"]
' "$render" | jq -e --argjson expected_revision "$expected_policy_revision" '
  .policy_revision == $expected_revision and
  ([.policy.operation_bindings[] |
    select(.operation_id | startswith("platform.runtime-secret-drafts.")) |
    select(.caller_workload_id == "control-api-gateway" and
      .target_workload_id == "secret-broker" and
      .authority_proof_producer_id == "control-plane.oidc-secret-draft") |
    .full_method] | sort) == ([
      "/secretbroker.v1.SecretBrokerService/SaveSecretDraft",
      "/secretbroker.v1.SecretBrokerService/ValidateSecretDraft",
      "/secretbroker.v1.SecretBrokerService/PublishSecretDraft",
      "/secretbroker.v1.SecretBrokerService/DiscardSecretDraft",
      "/secretbroker.v1.SecretBrokerService/CheckSecretDraftReadiness"] | sort) and
  ([.policy.authority_proof_producers[] |
    select(.producer_id == "secret-broker.provider-credential-materializer" and
      .caller_workload_id == "control-plane" and
      .application_credential == "PLATFORM_WORKER_GRANT" and
      .authority_sources == ["DOMAIN_STATE"] and
      (.allowed_operation_ids | index("platform.provider-credentials.cleanup")) != null)] | length) == 1 and
  ([.policy.operation_bindings[] |
    select(.operation_id == "platform.provider-credentials.cleanup" and
      .permission == "platform.provider-credentials.cleanup" and
      .full_method == "/controlplane.v1.ProviderCredentialMaterializerService/CleanupProviderCredential" and
      .caller_workload_id == "control-plane" and
      .caller_spiffe_id == "spiffe://kodex.local/ns/kodex-system/sa/control-plane" and
      .target_workload_id == "secret-broker" and
      .target_spiffe_id == "spiffe://kodex.local/ns/kodex-system/sa/secret-broker" and
      .audience == "urn:kodex:internal-rpc:secret-broker" and
      .target_tls_server_name == "secret-broker.kodex-system.svc.cluster.local" and
      .authority_proof_producer_id == "secret-broker.provider-credential-materializer" and
      .authority_sources == ["DOMAIN_STATE"] and
      .project_required == false)] | length) == 1 and
  ([.policy.operation_bindings[] |
    select(.operation_id == "platform.runtime.credentials.materialize" and
      .caller_workload_id == "runtime-controller" and
      .target_workload_id == "secret-broker" and
      .project_required == true and
      .full_method == "/secretbroker.v1.RuntimeCredentialProjectionService/MaterializeRuntimeCredentials")] | length) == 1 and
  ([.policy.operation_bindings[] |
    select(.operation_id == "platform.runtime.credentials.system-assistant.materialize" and
      .caller_workload_id == "runtime-controller" and
      .target_workload_id == "secret-broker" and
      .project_required == false and
      .full_method == "/secretbroker.v1.RuntimeCredentialProjectionService/MaterializeSystemAssistantCredentials")] | length) == 1 and
  ([.policy.operation_bindings[] |
    select(.operation_id == "platform.stt.credential.project" and
      .caller_workload_id == "stt-tts-service" and
      .target_workload_id == "secret-broker" and
      .project_required == false and
      .full_method == "/stt.v1.TranscriptionCredentialProjectionService/ProjectTranscriptionCredential")] | length) == 1
' >/dev/null || fail 'secret broker protected operation profiles are incomplete'
for job in kodex-postgresql-runtime-credentials internal-rpc-authority-migrate \
  control-plane-migrate control-plane-broker-bootstrap release-artifact-materializer \
  email-bridge-migration; do
  JOB_NAME="$job" yq -e 'select(.kind == "Job" and .metadata.name == strenv(JOB_NAME))' \
    "$render" >/dev/null || fail "release Job is absent: $job"
done
yq -o=json -I=0 '.' "$render" | jq -s -e '
  any(.[];
    .kind == "Job" and .metadata.name == "release-artifact-materializer" and
    any(.spec.template.spec.containers[0].env[];
      .name == "CONTROL_PLANE_SOURCE_REF" and
      (.value | contains("__KODEX_CONTROL_PLANE_SOURCE_REF__"))) and
    any(.spec.template.spec.containers[0].env[];
      .name == "CONTROL_PLANE_DIGEST" and
      .value == "sha256:0000000000000000000000000000000000000000000000000000000000000000") and
    any(.spec.template.spec.containers[0].env[];
      .name == "DOCKERFILE_SOURCE_REF" and
      (.value | contains("__KODEX_DOCKERFILE_SOURCE_REF__"))) and
    any(.spec.template.spec.containers[0].env[];
      .name == "DOCKERFILE_DIGEST" and
      .value == "sha256:0000000000000000000000000000000000000000000000000000000000000000"))
' >/dev/null || fail 'release bootstrap artifacts are absent from materialization'
python3 -B "$repository_root/scripts/tests/install-workload-startup-test.py"

yq -e 'select(.kind == "ValidatingAdmissionPolicy" and
    .metadata.name == "internal-rpc-authority-restore-anchor-forward-only") |
  .spec.failurePolicy == "Fail" and
  ([.spec.matchConditions[] | select(.name == "exact-resource" and
    (.expression | contains("internal-rpc-authority-restore-evidence")))] | length == 1) and
  ([.spec.matchConditions[] | select(.name == "namespace-not-terminating" and
    (.expression | contains("namespaceObject != null")) and
    (.expression | contains("!has(namespaceObject.metadata.deletionTimestamp)")))] | length == 1) and
  ([.spec.validations[] | select((.expression | contains("request.operation")) and
    (.expression | contains("UPDATE"))) |
    select(.message == "restore evidence deletion is forbidden")] | length == 1)' \
  "$render" >/dev/null ||
  fail 'restore evidence policy does not preserve active protection and namespace teardown'

yq -o=json -I=0 '.' "$render" | jq -s -e '
  map(select(.kind != null)) as $resources |
  any($resources[];
    .kind == "ConfigMap" and
    .metadata.name == "kodex-image-admission-policy" and
    .data.providerAppArmorProfile == "") and
  any($resources[];
    .kind == "ValidatingAdmissionPolicy" and
    .metadata.name == "runtime-revision-exact-configmap-projection" and
    .spec.failurePolicy == "Fail" and
    ([.spec.validations[].expression] | join(" ") | contains(
      "workspace-policy.json")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "provider-auth.sha256")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "size(object.data) == 9")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "runtime.kodex.dev/execution-binding-digest")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "runtime.kodex.dev/organization-hash"))) and
  any($resources[];
    .kind == "ValidatingAdmissionPolicyBinding" and
    .metadata.name == "runtime-revision-exact-configmap-projection" and
    .spec.policyName == "runtime-revision-exact-configmap-projection" and
    .spec.validationActions == ["Deny"]) and
  any($resources[];
    .kind == "ValidatingAdmissionPolicy" and
    .metadata.name == "runtime-execution-ticket-exact-projection" and
    .spec.failurePolicy == "Fail" and
    ([.spec.validations[].expression] | join(" ") | contains(
      "system:serviceaccount:kodex-system:runtime-controller")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "!has(object.stringData)")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "size(object.data) == 2")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "^environment-[a-f0-9]{16}$")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "runtime.kodex.dev/environment-digest"))) and
  any($resources[];
    .kind == "ValidatingAdmissionPolicyBinding" and
    .metadata.name == "runtime-execution-ticket-exact-projection" and
    .spec.policyName == "runtime-execution-ticket-exact-projection" and
    .spec.validationActions == ["Deny"]) and
  any($resources[];
    .kind == "ValidatingAdmissionPolicy" and
    .metadata.name == "runtime-execution-service-account" and
    .spec.failurePolicy == "Fail" and
    ([.spec.matchConditions[].expression] | join(" ") | contains(
      "system:serviceaccount:kodex-system:runtime-controller")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "runtime-sa-[a-f0-9]{16}"))) and
  any($resources[];
    .kind == "ValidatingAdmissionPolicy" and
    .metadata.name == "runtime-execution-network-policy" and
    .spec.failurePolicy == "Fail" and
    .spec.paramKind == {"apiVersion":"v1","kind":"ConfigMap"} and
    ([.spec.validations[].expression] | join(" ") | contains(
      "params.data['\''kubernetes-api-service-cidr'\'']"))) and
  any($resources[];
    .kind == "ValidatingAdmissionPolicyBinding" and
    .metadata.name == "runtime-execution-network-policy" and
    .spec.paramRef.name == "runtime-materialization-admission-parameters" and
    .spec.paramRef.namespace == "kodex-system" and
    .spec.paramRef.parameterNotFoundAction == "Deny") and
  any($resources[];
    .kind == "ValidatingAdmissionPolicy" and
    .metadata.name == "runtime-role-pod-exact-secret-projection" and
    .spec.failurePolicy == "Fail" and
    .spec.paramKind == {"apiVersion":"v1","kind":"ConfigMap"} and
    ([.spec.validations[].expression] | join(" ") | contains(
      "object.spec.terminationGracePeriodSeconds == 150")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "runtime-sa-[a-f0-9]{16}")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "item.valueFrom.secretKeyRef.name")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "runtime.kodex.dev/credential-projection-name")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "runtime-credentials-[a-f0-9]{40}")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "container.name != '\''provider-runtime'\''")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "runtime-projection-[a-f0-9]{16}")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "mount.name == '\''runtime-ticket'\''")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "mount.mountPath == '\''/workspace/input'\''")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "fsGroupChangePolicy == '\''OnRootMismatch'\''")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "quantity('\''1Gi'\'')")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "container.securityContext.allowPrivilegeEscalation == false")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "params.data['\''providerAppArmorProfile'\''] == '\'''\''")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "!has(variables.providerContainers[0].securityContext.appArmorProfile)")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "params.data['\''providerAppArmorProfile'\''] == '\''kodex-provider-runtime'\''")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "providerContainers[0].securityContext.appArmorProfile.localhostProfile")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "runtime-provider-credential-relay")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "params.data['\''nodeReadbackImage'\'']")) and
    ([.spec.validations[].expression] | join(" ") | contains(
      "compareTo(quantity('\''100m'\''))"))) and
  any($resources[];
    .kind == "ValidatingAdmissionPolicyBinding" and
    .metadata.name == "runtime-role-pod-exact-secret-projection" and
    .spec.policyName == "runtime-role-pod-exact-secret-projection" and
    .spec.paramRef.name == "kodex-image-admission-policy" and
    .spec.paramRef.namespace == "kodex-system" and
    .spec.paramRef.parameterNotFoundAction == "Deny" and
    .spec.validationActions == ["Deny"]) and
  any($resources[];
    .kind == "Role" and .metadata.name == "runtime-controller" and
    any(.rules[];
      .apiGroups == [""] and .resources == ["secrets"] and
      ((.verbs | sort) == (["create", "delete", "get"] | sort))) and
    any(.rules[];
      .apiGroups == [""] and .resources == ["configmaps"] and
      ((.verbs | sort) == (["create", "delete", "get", "list"] | sort)))) and
  any($resources[];
    .kind == "ServiceAccount" and .metadata.name == "agent-runner" and
    .automountServiceAccountToken == false)
' >/dev/null ||
  fail 'runtime Secret materialization admission boundary is incomplete'
if yq -o=json -I=0 '.' "$render" | jq -s -e '
  any(.[];
    .kind == "Secret" and
    ((.data // {}) | keys | any(. == "runtime.json" or
      test("^environment-[a-f0-9]{16}$"))))
' >/dev/null; then
  fail 'release render embeds a runtime input or environment Secret projection'
fi

secret_references="$temporary_directory/secret-references"
secret_producers="$temporary_directory/secret-producers"
rg -Fq 'create secret generic kodex-external-s3' "$repository_root/install.sh" ||
  fail 'external object storage Secret does not have an installer producer'
{
  yq -N -r '.. | select(tag == "!!map" and has("secretName")) | .secretName' "$render"
  yq -N -r '.. | select(tag == "!!map" and has("secretKeyRef")) | .secretKeyRef.name' "$render"
  yq -N -r '.. | select(tag == "!!map" and has("secretRef")) | .secretRef.name' "$render"
  yq -N -r '
    select(.kind == "Deployment" or .kind == "StatefulSet" or
      .kind == "DaemonSet" or .kind == "Job" or .kind == "CronJob") |
    (.spec.template.spec.imagePullSecrets // [])[]?.name
  ' "$render"
  yq -N -r '
    select(.kind == "ServiceAccount") |
    (.imagePullSecrets // [])[]?.name
  ' "$render"
} | sed '/^null$/d;/^$/d' | sort -u >"$secret_references"
{
  jq -r '.secrets[].name' "$repository_root/tools/install/secret-projections.json"
  printf '%s\n' \
    internal-rpc-authority-bootstrap-roots \
    internal-rpc-authority-sentry \
    backup-controller-credentials \
    kodex-installation-ca \
    kodex-external-s3 \
    kodex-integration-credentials \
    kodex-nats-credentials \
    kodex-postgresql-bootstrap \
    kodex-postgresql-runtime-credentials \
    kodex-sentry \
    runtime-provider-openai-default-r1
  yq -N -r 'select(.kind == "Secret") | .metadata.name' "$render"
  yq -N -r 'select(.kind == "Certificate") | .spec.secretName' "$render"
} | sed '/^null$/d;/^$/d' | sort -u >"$secret_producers"
missing_secrets=$(comm -23 "$secret_references" "$secret_producers")
[[ -z "$missing_secrets" ]] ||
  fail "release references Kubernetes Secrets without a producer: ${missing_secrets//$'\n'/,}"
yq -e '
  select(.kind == "Deployment" and .metadata.name == "backup-controller") |
  (.spec.strategy.type == "Recreate") and
  (.spec.template.spec.automountServiceAccountToken == false)
' "$render" >/dev/null || fail 'backup-controller release workload contract is incomplete'
yq -e '
  select(.kind == "Deployment" and .metadata.name == "backup-controller") |
  .spec.template.spec.containers[] |
  select(.name == "backup-controller") |
  .image | test("/backup-controller@sha256:[a-f0-9]{64}$")
' "$render" >/dev/null || fail 'backup-controller release image reference is invalid'
yq -e '
  select(.kind == "Deployment" and .metadata.name == "backup-controller") |
  .spec.template.spec.volumes[] |
  select(.name == "credentials") |
  .secret.secretName == "backup-controller-credentials"
' "$render" >/dev/null || fail 'backup-controller credential projection is invalid'
yq -e '
  select(.kind == "Deployment" and .metadata.name == "backup-controller") |
  .spec.template.spec.volumes[] |
  select(.name == "tls") |
  .configMap.name == "backup-controller-postgresql-ca"
' "$render" >/dev/null || fail 'backup-controller PostgreSQL CA projection is invalid'
jq -e '
  any(.images[];
    .component == "backup-controller" and
    .dockerfile == "services/jobs/backup-controller/Dockerfile")
' "$repository_root/tools/release/images.json" >/dev/null ||
  fail 'backup-controller image contract is absent'
if yq -e 'select(.kind == "ServiceAccount" and
  ((.imagePullSecrets // []) | length > 0))' "$render" >/dev/null 2>&1; then
  fail 'ServiceAccount bypasses the canonical node registry credential path'
fi

postgres_clients="$temporary_directory/postgres-clients"
postgres_allowed_clients="$temporary_directory/postgres-allowed-clients"
yq -o=json -I=0 '.' "$render" | jq -sr '
  .[] |
  (if .kind == "CronJob" then .spec.jobTemplate.spec.template
  elif (.kind == "Deployment" or .kind == "StatefulSet" or
    .kind == "DaemonSet" or .kind == "Job") then .spec.template
  else empty end) as $template |
  select(any($template.spec.containers[]?.env[]?;
    (.name // "") | test("POSTGRES.*DSN_FILE$"))) |
  $template.metadata.labels["app.kubernetes.io/name"]
' | sort -u >"$postgres_clients"
yq -o=json -I=0 '.' "$render" | jq -sr '
  .[] |
  select(.kind == "NetworkPolicy" and
    .spec.podSelector.matchLabels["app.kubernetes.io/name"] == "kodex-postgresql") |
  .spec.ingress[]? | select(any(.ports[]?; .port == 5432)) |
  .from[]?.podSelector |
  .matchLabels["app.kubernetes.io/name"] //
  (.matchExpressions[]? | select(.key == "app.kubernetes.io/name" and .operator == "In") | .values[])
' | sort -u >"$postgres_allowed_clients"
missing_postgres_clients=$(comm -23 "$postgres_clients" "$postgres_allowed_clients")
[[ -z "$missing_postgres_clients" ]] ||
  fail "PostgreSQL DSN consumers are denied by NetworkPolicy: ${missing_postgres_clients//$'\n'/,}"
grep -Fxq kodex-postgresql-runtime-credentials "$postgres_allowed_clients" ||
  fail 'PostgreSQL credential reconciler is denied by NetworkPolicy'

startup_readback_targets="$temporary_directory/startup-readback-targets"
attestor_ingress_clients="$temporary_directory/attestor-ingress-clients"
yq -N -r '
  select(.kind == "ConfigMap" and
    .metadata.name == "internal-rpc-authority-publisher-target-registry") |
  .data["key-delivery-targets.yaml"]
' "$render" | yq -N -r '
  .targets[] |
  select(.startup_readback_required == true) |
  .workload_id
' | sort -u >"$startup_readback_targets"
yq -o=json -I=0 '.' "$render" | jq -sr '
  .[] | select(.kind == "NetworkPolicy" and
    .spec.podSelector.matchLabels["app.kubernetes.io/name"] == "internal-rpc-authority-readback-attestor") |
  .spec.ingress[]? | select(any(.ports[]?; .port == 8443)) |
  .from[]?.podSelector |
  .matchLabels["app.kubernetes.io/name"] //
  (.matchExpressions[]? | select(.key == "app.kubernetes.io/name" and .operator == "In") | .values[])
' | sort -u >"$attestor_ingress_clients"
missing_readback_clients=$(comm -23 "$startup_readback_targets" "$attestor_ingress_clients")
[[ -z "$missing_readback_clients" ]] ||
  fail "startup readback targets are denied by attestor NetworkPolicy: ${missing_readback_clients//$'\n'/,}"

yq -o=json -I=0 '.' "$render" | jq -s -e '
  any(.[];
    .kind == "CronJob" and
    .metadata.name == "internal-rpc-authority-restore-recovery" and
    any(.spec.jobTemplate.spec.template.spec.containers[];
      .name == "recovery" and
      any(.volumeMounts[];
        .name == "postgresql-ca" and
        .mountPath == "/var/run/config/kodex/internal-rpc-authority/postgresql" and
        .readOnly == true)) and
    any(.spec.jobTemplate.spec.template.spec.volumes[];
      .name == "postgresql-ca" and
      .configMap.name == "internal-rpc-authority-postgresql-ca" and
      any(.configMap.items[];
        .key == "ca.pem" and .path == "ca.pem")))
' >/dev/null || fail 'restore recovery PostgreSQL CA mount disagrees with its DSN'

for policy in internal-rpc-authority-restore-controller-exact-paths \
  internal-rpc-authority-restore-jobs-exact-paths \
  internal-rpc-authority-restore-pitr-telemetry; do
  yq -o=json -I=0 '.' "$render" | jq -s -e --arg policy "$policy" '
    any(.[];
      .kind == "NetworkPolicy" and .metadata.name == $policy and
      any(.spec.egress[];
        any(.to[]?; .ipBlock.cidr == "__KODEX_KUBERNETES_API_SERVICE_CIDR__") and
        any(.ports[]?; .protocol == "TCP" and .port == 443)))
  ' >/dev/null ||
    fail "restore workload is denied access to the Kubernetes API: $policy"
done
for policy in kodex-image-admission-controller-exact-paths \
  runtime-controller-exact-paths \
  session-archive-exact-paths \
  internal-rpc-authority-publisher-exact-paths \
  internal-rpc-authority-restore-controller-exact-paths \
  internal-rpc-authority-restore-jobs-exact-paths \
  internal-rpc-authority-restore-pitr-telemetry; do
  [[ $(sed -n '/^api_client_policy_count=/,/^if /p' \
    "$repository_root/tools/release/render-web-only.sh" |
    rg -F ".metadata.name == \"$policy\"" | wc -l) -eq 2 ]] ||
    fail "Kubernetes API endpoint render registry omits a client: $policy"
done
yq -o=json -I=0 '.' "$render" | jq -s -e '
  any(.[];
    .kind == "Deployment" and .metadata.name == "role-image-builder" and
    any(.spec.template.spec.containers[]?.volumeMounts[]?;
      .name == "work" and .mountPath == "/work"))
' >/dev/null || fail 'role image builder workspace mount is not materializable'
yq -o=json -I=0 '.' "$render" | jq -s -e '
  any(.[];
    .kind == "ConfigMap" and .metadata.name == "role-image-builder-runtime" and
    .data.ROLE_IMAGE_BUILDER_WORKSPACE_ROOT == "/work")
' >/dev/null || fail 'role image builder workspace configuration disagrees with its mount'

# Проверяем probes после настоящего kustomize и тех же адресных local transforms,
# не запуская cache/bootstrap/сборки из entrypoint локального renderer.
check_builder_startup_probes() {
  yq -o=json -I=0 'select(.kind == "Deployment" and .metadata.name == "role-image-builder")' "$1" |
    jq -s -e '
      [.[].spec.template.spec.containers[] | select(.name == "role-image-builder")] as $containers |
      ($containers | length) == 1 and
      ($containers[0] |
        .startupProbe.httpGet == {path:"/healthz", port:"metrics"} and
        .startupProbe.timeoutSeconds == 2 and .startupProbe.periodSeconds == 2 and
        .startupProbe.failureThreshold == 225 and
        ((.startupProbe.failureThreshold - 1) * .startupProbe.periodSeconds) >= (120 + 300) and
        .readinessProbe == {httpGet:{path:"/readyz", port:"metrics"}, timeoutSeconds:2, periodSeconds:5, failureThreshold:2} and
        .livenessProbe == {httpGet:{path:"/healthz", port:"metrics"}, timeoutSeconds:2, periodSeconds:10, failureThreshold:3})
    ' >/dev/null || return 1
  yq -o=json -I=0 'select(.kind == "ConfigMap" and .metadata.name == "role-image-builder-runtime")' "$1" |
    jq -s -e 'length == 1 and
      .[0].data.ROLE_IMAGE_BUILDER_STARTUP_TIMEOUT == "30s" and
      .[0].data.ROLE_IMAGE_BUILDER_INFRASTRUCTURE_READINESS_TIMEOUT == "180s"' >/dev/null
}
local_generic_probe_transform=$(awk \
  '$0 == "  with(select(.kind == \"Deployment\" or .kind == \"StatefulSet\" or .kind == \"Job\");" {capture=1}
   capture {print; if ($0 == "  ) |") exit}' \
  "$repository_root/tools/dev/render-local.sh" | sed '$s/ |$//')
local_builder_probe_transform=$(awk \
  '$0 == "  with(select(.kind == \"Deployment\" and .metadata.name == \"role-image-builder\");" {capture=1}
   capture {print; if ($0 == "  ) |") exit}' \
  "$repository_root/tools/dev/render-local.sh" | sed '$s/ |$//')
[[ -n "$local_generic_probe_transform" && -n "$local_builder_probe_transform" ]] ||
  fail 'local builder startup transformations are absent'
for profile_render in "$render" "$optional_render"; do
  check_builder_startup_probes "$profile_render" ||
    fail 'release builder probes do not preserve the maximum cold startup budget'
  SOURCE_REVISION=1 SOURCE_DIGEST=fixture DEPLOYMENT_PROFILE=fixture \
    yq "$local_generic_probe_transform" "$profile_render" >"$temporary_directory/generic-probes.yaml"
  if check_builder_startup_probes "$temporary_directory/generic-probes.yaml"; then
    fail 'generic local startup budget unexpectedly satisfies the builder cold path'
  fi
  SOURCE_REVISION=1 RUNNER_DIGEST=fixture FRONTEND_SHA256=fixture \
    yq "$local_builder_probe_transform" "$temporary_directory/generic-probes.yaml" >"$temporary_directory/local-builder-probes.yaml"
  check_builder_startup_probes "$temporary_directory/local-builder-probes.yaml" ||
    fail 'local builder transform loses the maximum cold startup budget or changes readiness/liveness'
  for probe_render in generic-probes local-builder-probes; do
    yq -o=json -I=0 'select(.kind == "Deployment" or .kind == "StatefulSet" or .kind == "Job")' \
      "$temporary_directory/$probe_render.yaml" |
      jq -s -S 'map({name:.metadata.name, containers:[(.spec.template.spec.containers[]?, .spec.template.spec.initContainers[]?) |
        {name, startupProbe, readinessProbe, livenessProbe} |
        if .name == "role-image-builder" then del(.startupProbe) else . end]})' \
      >"$temporary_directory/$probe_render.json"
  done
  cmp -s "$temporary_directory/generic-probes.json" "$temporary_directory/local-builder-probes.json" ||
    fail 'builder local exception changes probes of another container'
done
for environment in staging production; do
  kubectl kustomize "$repository_root/deploy/k8s/overlays/$environment/role-image-builder" \
    >"$temporary_directory/$environment-builder.yaml"
  check_builder_startup_probes "$temporary_directory/$environment-builder.yaml" ||
    fail "$environment builder probes do not preserve the maximum cold startup budget"
done

for script in "$repository_root/install.sh" "$repository_root/tools/install"/*.sh; do
  bash -n "$script"
done
if rg -qi 'vault|secrets-store\.csi|SecretProviderClass' \
  "$repository_root/deploy/k8s/profiles/web-only" \
  "$repository_root/tools/install/secret-projections.json"; then
  fail 'active release profile references retired secret delivery'
fi
printf 'Web-only release test completed\n'
