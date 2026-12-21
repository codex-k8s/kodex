#!/usr/bin/env bash
# Проверки grep ниже намеренно сравнивают буквальный shell source, включая $.
# shellcheck disable=SC2016
set -euo pipefail

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
repository_root=$(cd -- "$script_dir/.." && pwd)
policy="$repository_root/deploy/k8s/base/image-supply-chain/provenance-policy.jq"
admission_script=${IMAGE_ADMISSION_FIXTURE_SCRIPT:-$repository_root/deploy/k8s/base/image-supply-chain/image-admission.sh}
[[ -f $admission_script && ! -L $admission_script && -r $admission_script ]] || {
  echo "admission fixture source is not a readable regular file" >&2; exit 1;
}
admission_source_sha256=$(sha256sum "$admission_script" | awk '{print $1}')
fixture_go_args=()
if [[ -n ${IMAGE_ADMISSION_FIXTURE_GO_OVERLAY:-} ]]; then
  [[ -f $IMAGE_ADMISSION_FIXTURE_GO_OVERLAY && ! -L $IMAGE_ADMISSION_FIXTURE_GO_OVERLAY && -r $IMAGE_ADMISSION_FIXTURE_GO_OVERLAY ]] || {
    echo "admission fixture Go overlay is not a readable regular file" >&2; exit 1;
  }
  fixture_go_args+=("-overlay=$IMAGE_ADMISSION_FIXTURE_GO_OVERLAY")
fi
temporary_directory=$(mktemp -d)
trap 'rm -rf -- "$temporary_directory"' EXIT

image_hex=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
base_hex=dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd
frontend_hex=eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee
build_tag=v20260801000000-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
subject=registry.example.test/kodex/control-plane
builder_identity=spiffe://kodex.local/ns/kodex-system/sa/role-image-builder
build_type=https://github.com/moby/buildkit/blob/master/docs/attestations/slsa-definitions.md
tools_digest=sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee
policy_revision=7
grype_database_url=https://grype.anchore.io/databases/v6/vulnerability-db_v6.1.10_2026-12-02T00:25:02Z_1796192834.tar.zst
grype_database_sha256=a9fa80d51dad02ae5848335942f20fb336eda603972a6af8d81ab5959f96a8db
jq -n --arg image "$image_hex" --arg base "$base_hex" --arg frontend "$frontend_hex" \
  --arg subject "$subject" \
  --arg builder "$builder_identity" --arg build_type "$build_type" \
  --arg tools "$tools_digest" --arg policy "$policy_revision" '{
  _type: "https://in-toto.io/Statement/v0.1",
  predicateType: "https://slsa.dev/provenance/v1",
  subject: [{name: $subject, digest: {sha256: $image}}],
  predicate: {
    buildDefinition: {
      buildType: $build_type,
      resolvedDependencies: [{
        uri: "docker-image://docker.io/library/alpine@sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
        digest: {sha256: $base}
      }, {
        uri: "docker-image://registry.example.test/kodex/dockerfile@sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
        digest: {sha256: $frontend}
      }]
    },
    runDetails: {builder: {id: $builder}}
  }
}' >"$temporary_directory/valid.json"
policy_args=(--arg image "$image_hex" --arg base "$base_hex" --arg frontend "$frontend_hex" \
  --arg builder_id "$builder_identity" --arg build_type "$build_type")
# BuildKit формирует Statement v1. Обе версии проходят одинаковую проверку привязок.
for version in v0.1 v1; do
  jq --arg version "$version" '._type = ("https://in-toto.io/Statement/" + $version)' \
    "$temporary_directory/valid.json" >"$temporary_directory/statement.json"
  jq -e "${policy_args[@]}" -f "$policy" "$temporary_directory/statement.json" >/dev/null
  for mutation in \
    'del(._type)' \
    '._type = "https://in-toto.io/Statement/v1.1"' \
    '.subject[0].digest.sha256 = ("0" * 64)' \
    '.predicate.runDetails.builder.id = "https://example.invalid/builder"' \
    '.predicate.buildDefinition.resolvedDependencies += [.predicate.buildDefinition.resolvedDependencies[0]]'; do
    jq "$mutation" "$temporary_directory/statement.json" >"$temporary_directory/invalid-statement.json"
    if jq -e "${policy_args[@]}" -f "$policy" "$temporary_directory/invalid-statement.json" >/dev/null; then
      echo "Ошибка проверки Statement $version при изменении $mutation" >&2
      exit 1
    fi
  done
done

jq '.predicate.buildDefinition.resolvedDependencies[0].digest.sha256 = "invalid"' \
  "$temporary_directory/valid.json" >"$temporary_directory/evil-material.json"
if jq -e "${policy_args[@]}" -f "$policy" "$temporary_directory/evil-material.json" >/dev/null; then
  echo "foreign source material was accepted" >&2
  exit 1
fi

jq 'del(.subject)' "$temporary_directory/valid.json" >"$temporary_directory/no-subject.json"
if jq -e "${policy_args[@]}" \
  -f "$policy" "$temporary_directory/no-subject.json" >/dev/null; then
  echo "provenance without exact subject was accepted" >&2
  exit 1
fi
jq '.predicate.runDetails.builder.id = "spiffe://evil.invalid/builder"' \
  "$temporary_directory/valid.json" >"$temporary_directory/evil-builder.json"
if jq -e "${policy_args[@]}" -f "$policy" "$temporary_directory/evil-builder.json" >/dev/null; then
  echo "untrusted builder was accepted" >&2
  exit 1
fi
jq '.subject += [.subject[0]]' "$temporary_directory/valid.json" >"$temporary_directory/extra-subject.json"
if jq -e "${policy_args[@]}" -f "$policy" "$temporary_directory/extra-subject.json" >/dev/null; then
  echo "extra provenance subject was accepted" >&2
  exit 1
fi
jq '.predicate.buildDefinition.resolvedDependencies +=
  [.predicate.buildDefinition.resolvedDependencies[0]]' \
  "$temporary_directory/valid.json" >"$temporary_directory/duplicate-material.json"
if jq -e "${policy_args[@]}" -f "$policy" "$temporary_directory/duplicate-material.json" >/dev/null; then
  echo "duplicate resolved dependency was accepted" >&2
  exit 1
fi

authority_digest=sha256:abababababababababababababababababababababababababababababababab
tools_image="registry.example.test/kodex/admission-tools@$tools_digest"
admission_image="registry.example.test/kodex/image-admission@sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
policy_sha256=cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc
trusted_base_digest=sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
frontend_sha256=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
runtime_contract_sha256=eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee
pull_host=registry.nodes.example.test
kubectl kustomize "$repository_root/deploy/k8s/overlays/staging/image-supply-chain" \
  >"$temporary_directory/supply.yaml"
for policy_name in kodex-image-admission-controller-jobs \
  kodex-image-admission-proof-release \
  kodex-image-admission-controller-workspaces; do
  POLICY_NAME="$policy_name" yq -e '
    select(.kind == "ValidatingAdmissionPolicy" and .metadata.name == strenv(POLICY_NAME)) |
    .spec.failurePolicy == "Fail"
  ' "$temporary_directory/supply.yaml" >/dev/null || {
    echo "controller admission policy is missing: $policy_name" >&2
    exit 1
  }
done
yq -o=json '
  select(.kind == "Role" and .metadata.name == "image-admission-controller")
' "$temporary_directory/supply.yaml" | jq -e '
  ([.rules[].resources[]] | sort | join(",")) ==
    "configmaps,imageadmissionpolicyparameters,jobs,leases,persistentvolumeclaims" and
  any(.rules[];
    .apiGroups == ["coordination.k8s.io"] and
    .resources == ["leases"] and
    .resourceNames == ["image-admission-controller-leader"] and
    .verbs == ["get", "update"]) and
  any(.rules[];
    .apiGroups == ["supplychain.kodex.dev"] and
    .resources == ["imageadmissionpolicyparameters"] and
    .resourceNames == ["kodex-image-admission-policy"] and
    .verbs == ["get"])
' >/dev/null || {
  echo "image admission controller RBAC expanded beyond bounded resources" >&2
  exit 1
}
yq -o=json '
  select(.kind == "ValidatingAdmissionPolicy" and
    .metadata.name == "kodex-image-admission-controller-jobs")
' "$temporary_directory/supply.yaml" | jq -e '
  .spec.paramKind.apiVersion == "supplychain.kodex.dev/v1alpha1" and
  .spec.paramKind.kind == "ImageAdmissionPolicyParameters" and
  all(.spec.validations[]; (.expression | contains("params.data.")) | not) and
  any(.spec.validations[]; .expression | contains("params.spec.policyRevision"))
' >/dev/null || {
  echo "image admission policy does not use typed parameters" >&2
  exit 1
}
fixture_policy_config_map=$(yq -o=json -I=0 '
  select(.kind == "ConfigMap" and .metadata.name == "kodex-image-admission-policy") |
  .data
' "$temporary_directory/supply.yaml" | jq -Sc .)
fixture_policy_parameters=$(yq -o=json -I=0 '
  select(.kind == "ImageAdmissionPolicyParameters" and
    .metadata.name == "kodex-image-admission-policy") |
  .spec
' "$temporary_directory/supply.yaml" | jq -Sc .)
[[ -n "$fixture_policy_parameters" &&
  "$fixture_policy_parameters" == "$fixture_policy_config_map" ]] || {
  echo "typed admission policy parameters drifted from ConfigMap projection" >&2
  exit 1
}
if grep -Fq 'component: kube-apiserver' "$temporary_directory/supply.yaml" ||
  ! grep -Fq 'cidr: __KODEX_KUBERNETES_API_SERVICE_CIDR__' "$temporary_directory/supply.yaml"; then
  echo "image admission controller Kubernetes API destination is not render-bound" >&2
  exit 1
fi
render_pull_host=registry-pull.invalid
render_tools_image=admission-tools.invalid/kodex/image-admission-tools@sha256:0000000000000000000000000000000000000000000000000000000000000000
render_admission_image=kodex-image-registry.kodex-system.svc.cluster.local:5000/kodex/image-admission@sha256:0000000000000000000000000000000000000000000000000000000000000000
[[ $(yq eval-all '
  select(.kind == "ConfigMap" and .metadata.name == "kodex-image-admission-policy") |
  .data.pullRegistryHost
' "$temporary_directory/supply.yaml" | grep -Fxc "$render_pull_host") -eq 1 ]]
[[ $(yq eval-all '
  select(.kind == "Deployment" and .metadata.name == "kodex-image-registry-pull") |
  .spec.template.spec.containers[] | select(.name == "certificate-guard") |
  .env[] | select(.name == "SERVER_NAME") |
  .value
' "$temporary_directory/supply.yaml" |
  grep -Fxc "$render_pull_host") -eq 1 ]]
[[ $(yq eval-all '
  select(.kind == "IngressRouteTCP" and .metadata.name == "kodex-image-registry-pull") |
  .spec.routes[].match
' "$temporary_directory/supply.yaml" | grep -Fxc "HostSNI(\`$render_pull_host\`)") -eq 1 ]]
[[ $(grep -F -c 'name: REGISTRY_HTTP_TLS_CLIENTCAS_0' "$temporary_directory/supply.yaml") -eq 3 ]]
[[ $(yq '
  select(.kind == "Deployment") |
  .spec.template.spec.containers[].env[]? |
  select(.name == "CLIENT_AUTH_REQUIRED" and .value == "true") |
  .name
' "$temporary_directory/supply.yaml" | grep -F -c CLIENT_AUTH_REQUIRED) -eq 4 ]]
grep -Fq 'kubernetes.io/metadata.name: __KODEX_INGRESS_NAMESPACE__' \
  "$temporary_directory/supply.yaml"
grep -Fq 'app.kubernetes.io/name: __KODEX_INGRESS_POD_NAME__' \
  "$temporary_directory/supply.yaml"
[[ $(grep -F -c "$render_tools_image" "$temporary_directory/supply.yaml") -ge 5 ]]
for binary in registry-pull-authorizer registry-write-authorizer; do
  expected_binary_image="$render_admission_image"
  if [[ "$binary" == registry-pull-authorizer ]]; then
    expected_binary_image=kodex-image-registry.kodex-system.svc.cluster.local:5000/kodex/registry-pull-authorizer@sha256:0000000000000000000000000000000000000000000000000000000000000000
  fi
  binary_images=$(MC195_BINARY="/usr/local/bin/$binary" yq eval-all '
    select(.kind == "Deployment" or .kind == "DaemonSet") |
    .spec.template.spec.containers[] | select(.command[]? == strenv(MC195_BINARY)) | .image' \
    "$temporary_directory/supply.yaml" | grep -v '^---$')
  if [[ -z $binary_images ]] || grep -Fvx "$expected_binary_image" <<<"$binary_images" >/dev/null; then
    echo "$binary does not use the image that contains the compiled binary" >&2
    exit 1
  fi
done
grep -Fq 'openssl x509 -in /identity/tls.crt -checkend 900' "$temporary_directory/supply.yaml"
grep -Fq 'DOCKER_CONFIG_FILE' "$temporary_directory/supply.yaml"
grep -Fq 'registry-pull.invalid/kodex/control-plane@sha256:0000000000000000000000000000000000000000000000000000000000000000' "$temporary_directory/supply.yaml"
grep -Fq 'registry-pull.invalid/kodex/agent-runner@sha256:0000000000000000000000000000000000000000000000000000000000000000' "$temporary_directory/supply.yaml"
push_relative_urls=$(yq eval-all 'select(.kind == "Deployment" and .metadata.name == "kodex-image-registry-push") |
  .spec.template.spec.containers[] | select(.name == "registry") | .env[] |
  select(.name == "REGISTRY_HTTP_RELATIVEURLS") | .value' "$temporary_directory/supply.yaml")
[[ $push_relative_urls == "true" ]] || { echo "staging registry does not return relative upload locations" >&2; exit 1; }
grep -Fq 'kodex-image-registry-evidence.kodex-system.svc.cluster.local:5007/evidence/role-image-admission' \
  "$temporary_directory/supply.yaml"
grep -Fq 'REGISTRY_AUTHORIZATION_PROFILE' "$temporary_directory/supply.yaml"
grep -Fq 'copy_exact "$CONTROL_PLANE_SOURCE_REF" kodex/control-plane "$CONTROL_PLANE_DIGEST"' \
  "$repository_root/deploy/k8s/base/image-supply-chain/release-artifact-materializer.sh"
grep -Fq 'copy_exact "$DOCKERFILE_SOURCE_REF" kodex/dockerfile "$DOCKERFILE_DIGEST"' \
  "$repository_root/deploy/k8s/base/image-supply-chain/release-artifact-materializer.sh"
grep -Fq 'readback_attempt=1' \
  "$repository_root/deploy/k8s/base/image-supply-chain/release-artifact-materializer.sh"
if yq eval-all 'select(.kind == "NetworkPolicy" and .metadata.name == "kodex-image-registry-evidence") |
  .spec.ingress[].from[].podSelector.matchExpressions[]?.values[]' "$temporary_directory/supply.yaml" |
  grep -Fqx sign; then
  echo "signer received evidence registry network authority" >&2
  exit 1
fi
[[ $(yq eval-all '
  select(.kind == "Deployment" and .metadata.name == "kodex-image-registry-pull") |
  .spec.template.metadata.annotations."kodex.dev/pull-credential-generation"
' "$temporary_directory/supply.yaml" | grep -Fxc '0') -eq 1 ]]
[[ $(grep -F -c 'pullCredentialGeneration: "0"' \
  "$temporary_directory/supply.yaml") -eq 2 ]]
grep -Fq 'valueFrom: {configMapKeyRef: {name: kodex-image-admission-policy, key: pullCredentialGeneration}}' \
  "$repository_root/deploy/k8s/base/image-supply-chain/registry.yaml"
grep -Fq 'docker-content-digest:' "$repository_root/deploy/k8s/base/image-supply-chain/registry-readiness.sh"
grep -Fq '/tmp/registry-applied.der' "$repository_root/deploy/k8s/base/image-supply-chain/registry-readiness.sh"
grep -Fq 'RELOAD_PROCESS_PATTERN' "$repository_root/deploy/k8s/base/image-supply-chain/registry-readiness.sh"
grep -Fq 'readiness_check_succeeded=false' \
  "$repository_root/deploy/k8s/base/image-supply-chain/registry-readiness.sh"
grep -Fq 'mark_readiness_failure' \
  "$repository_root/deploy/k8s/base/image-supply-chain/registry-readiness.sh"
[[ $(grep -F -c -- '--max-time 15' \
  "$repository_root/deploy/k8s/base/image-supply-chain/registry-readiness.sh") -eq 2 ]]
if grep -Fq -- '--max-time 3' \
  "$repository_root/deploy/k8s/base/image-supply-chain/registry-readiness.sh"; then
  echo "registry readiness still uses the short artifact readback timeout" >&2
  exit 1
fi
grep -Fq '.spec.template.metadata.annotations."kodex.dev/release-revision" = strenv(SOURCE_SHA)' \
  "$repository_root/tools/release/render-web-only.sh"
grep -Fq '.spec.template.metadata.annotations."kodex.dev/trusted-role-base-repository" = strenv(TRUSTED_ROLE_BASE_REPOSITORY)' \
  "$repository_root/tools/release/render-web-only.sh"
grep -Fq '.spec.template.metadata.annotations."kodex.dev/frontend-sha256" = strenv(FRONTEND_SHA256)' \
  "$repository_root/tools/release/render-web-only.sh"
grep -Fq '.spec.template.metadata.annotations."kodex.dev/trusted-role-base-digest" = strenv(AGENT_RUNNER_DIGEST)' \
  "$repository_root/tools/release/render-web-only.sh"
[[ $(grep -F -c 'with(select(.kind == "Deployment" and .metadata.name == "role-image-builder")' \
  "$repository_root/tools/release/render-web-only.sh") -eq 1 ]]
grep -Fq 'role_environment_catalog_name="kodex-role-environments-${role_environment_catalog_sha256:0:12}"' \
  "$repository_root/tools/release/render-web-only.sh"
grep -Fq '.metadata.annotations."kodex.dev/role-environments-sha256" =' \
  "$repository_root/tools/release/render-web-only.sh"
grep -Fq 'prune_role_environment_configmaps' \
  "$repository_root/tools/install/deploy-platform.sh"
role_builder_deployment=$(kubectl kustomize \
  "$repository_root/deploy/k8s/overlays/staging/role-image-builder" | yq -o=json -I=0 '
    select(.kind == "Deployment" and .metadata.name == "role-image-builder")
  ')
jq -e '
  .spec.template.metadata.annotations."kodex.dev/release-revision" ==
    "0000000000000000000000000000000000000000" and
  .spec.template.metadata.annotations."kodex.dev/trusted-role-base-repository" ==
    "kodex-image-registry.kodex-system.svc.cluster.local:5000/kodex/agent-runner" and
  .spec.template.metadata.annotations."kodex.dev/trusted-role-base-digest" ==
    "sha256:0000000000000000000000000000000000000000000000000000000000000000" and
  .spec.template.metadata.annotations."kodex.dev/frontend-sha256" ==
    "0000000000000000000000000000000000000000000000000000000000000000" and
  (.spec.template.spec.containers[] | select(.name == "role-image-builder") |
    ([.env[] | select(.name == "ROLE_IMAGE_BUILDER_EXPECTED_BUILDER_SHA256")] ==
      [{name:"ROLE_IMAGE_BUILDER_EXPECTED_BUILDER_SHA256",valueFrom:{configMapKeyRef:{name:"kodex-image-admission-policy",key:"builderSHA256"}}}]) and
    any(.env[];
      .name == "ROLE_IMAGE_BUILDER_TRUSTED_ROLE_BASE_REPOSITORY" and
      .valueFrom.fieldRef.fieldPath ==
        "metadata.annotations[\u0027kodex.dev/trusted-role-base-repository\u0027]") and
    any(.env[];
      .name == "ROLE_IMAGE_BUILDER_TRUSTED_ROLE_BASE_DIGEST" and
      .valueFrom.fieldRef.fieldPath ==
        "metadata.annotations[\u0027kodex.dev/trusted-role-base-digest\u0027]") and
    any(.env[];
      .name == "ROLE_IMAGE_BUILDER_EXPECTED_FRONTEND_SHA256" and
      .valueFrom.fieldRef.fieldPath ==
        "metadata.annotations[\u0027kodex.dev/frontend-sha256\u0027]"))
' <<<"$role_builder_deployment" >/dev/null || {
  echo "role image builder pod revision does not own exact release inputs" >&2
  exit 1
}
# Реальные shell-фрагменты проверяют exact credential files, argv и cleanup.
python3 "$repository_root/scripts/tests/registry-credential-files-test.py"
grep -Fq 'base-registry-client.crt' "$repository_root/deploy/k8s/base/image-supply-chain/buildkitd.toml"
grep -Fq 'staging-registry-client.crt' "$repository_root/deploy/k8s/base/image-supply-chain/buildkitd.toml"
grep -Fq '[grpc.tls]' "$repository_root/deploy/k8s/base/image-supply-chain/buildkitd.toml"
grep -A1 -F '[cdi]' "$repository_root/deploy/k8s/base/image-supply-chain/buildkitd.toml" |
  grep -Fq 'disabled = true'
grep -Fq 'staging/readiness:userns-probe,push=true' \
  "$repository_root/deploy/k8s/base/image-supply-chain/buildkit.yaml"
buildkit_deployment=$(yq -o=json -I=0 '
  select(.kind == "Deployment" and .metadata.name == "kodex-buildkit")
' "$temporary_directory/supply.yaml")
jq -e '
  .spec.template.spec.hostUsers == false and
  (.spec.template.spec.containers[] | select(.name == "buildkitd") |
    .image == "moby/buildkit:v0.35.1@sha256:baf6138eb8c37644800c7c913fba051e840ebb9ba13eaf92d92ef9a1712d0b4c" and
    .securityContext.privileged == true and
    .securityContext.runAsUser == 0 and
    .securityContext.runAsGroup == 0 and
    any(.env[];
      .name == "KODEX_BUILDKIT_READINESS_BASE_REPOSITORY" and
      .valueFrom.fieldRef.fieldPath ==
        "metadata.annotations[\u0027kodex.dev/trusted-role-base-repository\u0027]") and
    any(.env[];
      .name == "KODEX_BUILDKIT_READINESS_BASE_DIGEST" and
      .valueFrom.fieldRef.fieldPath ==
        "metadata.annotations[\u0027kodex.dev/trusted-role-base-digest\u0027]") and
    any(.env[];
      .name == "KODEX_BUILDKIT_READINESS_FRONTEND_SHA256" and
      .valueFrom.fieldRef.fieldPath ==
        "metadata.annotations[\u0027kodex.dev/frontend-sha256\u0027]") and
    (any(.volumeMounts[]?; .name == "image-policy") | not) and
    .readinessProbe.timeoutSeconds == 180 and
    (.readinessProbe.exec.command[-1] | contains("/var/run/config/kodex/image-policy") | not) and
    (.readinessProbe.exec.command[-1] | contains("fail_policy_input"))) and
  (any(.spec.template.spec.volumes[]?; .name == "image-policy") | not)
' <<<"$buildkit_deployment" >/dev/null || {
  echo "BuildKit user namespace or rendered readiness boundary is incomplete" >&2
  exit 1
}
buildkit_readiness=$(jq -r '
  .spec.template.spec.containers[] | select(.name == "buildkitd") |
  .readinessProbe.exec.command[-1]
' <<<"$buildkit_deployment")
readiness_bin="$temporary_directory/buildkit-readiness-bin"
mkdir "$readiness_bin"
cat >"$readiness_bin/buildctl" <<'EOF'
#!/bin/sh
set -eu
dockerfile_directory=""
while [ "$#" -gt 0 ]; do
  if [ "$1" = "--local" ] && [ "$#" -ge 2 ]; then
    case "$2" in
      dockerfile=*) dockerfile_directory=${2#dockerfile=} ;;
    esac
    shift 2
    continue
  fi
  shift
done
[ -n "$dockerfile_directory" ]
grep -Fqx "# syntax=kodex-image-registry.kodex-system.svc.cluster.local:5000/kodex/dockerfile@sha256:$KODEX_BUILDKIT_READINESS_FRONTEND_SHA256" \
  "$dockerfile_directory/Dockerfile"
grep -Fqx "FROM $KODEX_BUILDKIT_READINESS_BASE_REPOSITORY@$KODEX_BUILDKIT_READINESS_BASE_DIGEST AS verify" \
  "$dockerfile_directory/Dockerfile"
grep -Fqx 'RUN ["/bin/sh","-c","test -x /usr/local/bin/kodex-init && test -x /usr/local/bin/kodex-agent-runner && printf ready > /tmp/kodex-readiness"]' \
  "$dockerfile_directory/Dockerfile"
grep -Fqx 'FROM scratch' "$dockerfile_directory/Dockerfile"
grep -Fqx 'COPY --from=verify /tmp/kodex-readiness /kodex-readiness' \
  "$dockerfile_directory/Dockerfile"
printf 'called\n' >>"$KODEX_BUILDKIT_READINESS_CALLS"
EOF
chmod 0555 "$readiness_bin/buildctl"
readiness_calls="$temporary_directory/buildkit-readiness-calls"
readiness_base_repository=kodex-image-registry.kodex-system.svc.cluster.local:5000/kodex/agent-runner
readiness_base_digest=sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
readiness_frontend_sha256=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
KODEX_BUILDKIT_READINESS_BASE_REPOSITORY="$readiness_base_repository" \
KODEX_BUILDKIT_READINESS_BASE_DIGEST="$readiness_base_digest" \
KODEX_BUILDKIT_READINESS_FRONTEND_SHA256="$readiness_frontend_sha256" \
KODEX_BUILDKIT_READINESS_CALLS="$readiness_calls" \
PATH="$readiness_bin:$PATH" /bin/sh -ec "$buildkit_readiness"
[[ $(wc -l <"$readiness_calls") -eq 1 ]] || {
  echo "valid BuildKit readiness inputs did not execute exactly one build" >&2
  exit 1
}
expect_buildkit_readiness_rejection() {
  failure_name=$1
  repository=$2
  base_digest=$3
  frontend_sha256=$4
  : >"$readiness_calls"
  if KODEX_BUILDKIT_READINESS_BASE_REPOSITORY="$repository" \
    KODEX_BUILDKIT_READINESS_BASE_DIGEST="$base_digest" \
    KODEX_BUILDKIT_READINESS_FRONTEND_SHA256="$frontend_sha256" \
    KODEX_BUILDKIT_READINESS_CALLS="$readiness_calls" \
    PATH="$readiness_bin:$PATH" /bin/sh -ec "$buildkit_readiness" >/dev/null 2>&1; then
    echo "$failure_name was accepted by BuildKit readiness" >&2
    exit 1
  fi
  [[ ! -s "$readiness_calls" ]] || {
    echo "$failure_name reached BuildKit before rejection" >&2
    exit 1
  }
}
expect_buildkit_readiness_rejection "foreign repository scheme" \
  "https://$readiness_base_repository" "$readiness_base_digest" "$readiness_frontend_sha256"
expect_buildkit_readiness_rejection "short base digest" \
  "$readiness_base_repository" sha256:abcd "$readiness_frontend_sha256"
expect_buildkit_readiness_rejection "non-lowercase frontend digest" \
  "$readiness_base_repository" "$readiness_base_digest" \
  BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB
yq -o=json 'select(.spec.template.spec != null)' "$temporary_directory/supply.yaml" |
  jq -s -e '
    all(.[];
      (([((.spec.template.spec.initContainers // []) +
           (.spec.template.spec.containers // []))[] |
         .securityContext.privileged // false] | any) | not) or
      (.spec.template.spec.hostUsers == false))
  ' >/dev/null || {
    echo "privileged workload escapes the mandatory Pod user namespace" >&2
    exit 1
  }
if grep -Fq -- '--oci-worker-no-process-sandbox' \
  "$repository_root/deploy/k8s/base/image-supply-chain/buildkit.yaml" ||
  grep -Eq '^[[:space:]]*rootless[[:space:]]*=[[:space:]]*true' \
  "$repository_root/deploy/k8s/base/image-supply-chain/buildkitd.toml"; then
  echo "BuildKit process sandbox or rootful userns worker contract was weakened" >&2
  exit 1
fi
for runtime_tool in curl openssl pgrep; do
  grep -Eq "RUN for tool in .*${runtime_tool}" \
    "$repository_root/infra/admission-tools/Dockerfile" || {
      echo "admission tools image omits runtime readiness tool: $runtime_tool" >&2
      exit 1
    }
done
for dockerfile in \
  "$repository_root/infra/admission-tools/Dockerfile" \
  "$repository_root/tools/dev/Dockerfile.local-image-supply-chain"; do
  if ! grep -Fq './cmd/image-tool-inventory-validator' "$dockerfile" ||
    ! grep -Fq '/out/image-tool-inventory-validator /usr/local/bin/image-tool-inventory-validator' "$dockerfile" ||
    ! grep -Eq 'RUN for tool in .*image-tool-inventory-validator' "$dockerfile"; then
    echo "admission tools image omits the bounded inventory validator" >&2
    exit 1
  fi
  if ! grep -Fq './cmd/image-vulnerability-report-validator' "$dockerfile" ||
    ! grep -Fq '/out/image-vulnerability-report-validator /usr/local/bin/image-vulnerability-report-validator' "$dockerfile" ||
    ! grep -Eq 'RUN for tool in .*image-vulnerability-report-validator' "$dockerfile"; then
    echo "admission tools image omits the bounded vulnerability report validator" >&2
    exit 1
  fi
  grep -Fq "ADD --checksum=sha256:$grype_database_sha256" "$dockerfile" || {
    echo "admission tools image does not pin the Grype database checksum: $dockerfile" >&2
    exit 1
  }
  grep -Fq "$grype_database_url" "$dockerfile" || {
    echo "admission tools image does not pin the Grype database URL: $dockerfile" >&2
    exit 1
  }
  for contract in \
    'GRYPE_DB_CACHE_DIR=/var/lib/grype/db' \
    'GRYPE_DB_AUTO_UPDATE=false' \
    'GRYPE_DB_VALIDATE_AGE=true' \
    'GRYPE_DB_MAX_ALLOWED_BUILT_AGE=720h' \
    'GRYPE_CHECK_FOR_APP_UPDATE=false' \
    'grype db import /tmp/grype-db.tar.zst' \
    'grype db status >/dev/null'; do
    grep -Fq "$contract" "$dockerfile" || {
      echo "admission tools image omits the offline Grype database contract: $contract" >&2
      exit 1
    }
  done
done
# Cleanup credential path также выполняется в общей fixture выше.
yq eval-all -e '
  select(.kind == "CronJob" and .metadata.name == "kodex-registry-cleanup") |
  (.spec.jobTemplate.spec.template.spec.volumes[] |
    select(.name == "script").configMap.defaultMode) == 365
' "$temporary_directory/supply.yaml" >/dev/null || {
  echo "registry cleanup script is unreadable for the non-root workload" >&2
  exit 1
}
if rg -q 'staging-push|STAGING_DOCKER' \
  "$repository_root/deploy/k8s/base/role-image-builder"; then
  echo "builder still receives staging push authority" >&2
  exit 1
fi
if rg -q 'BuildSecretRefs|buildSecretRefs|build_secret_refs|role-image-builder-secret-resolver|input-authority' \
  "$repository_root/contracts" "$repository_root/libs/go/controlplaneapi" \
  "$repository_root/services/internal/control-plane" "$repository_root/services/external/control-api-gateway" \
  "$repository_root/services/jobs/role-image-builder" "$repository_root/deploy/k8s/base/role-image-builder"; then
  echo "removed build credential field or authority remains" >&2
  exit 1
fi
if yq eval-all 'select(.kind == "NetworkPolicy" and .metadata.name == "role-image-builder-exact-egress") |
  .spec.egress[].ports[]?.port' \
  "$repository_root/deploy/k8s/base/role-image-builder/networkpolicy.yaml" | grep -Fxq 5001; then
  echo "builder still has staging push egress" >&2
  exit 1
fi
mkdir "$temporary_directory/bin"
cat >"$temporary_directory/bin/kubectl" <<EOF
#!/bin/sh
policy_revision=\${FIXTURE_POLICY_REVISION:-7}
cat <<JSON
{"immutable":true,"metadata":{"labels":{"kodex.dev/owner-intent":"true"},"annotations":{"kodex.dev/admission-tools-sha256":"$tools_digest"}},"data":{"toolsImage":"$tools_image","admissionImage":"$admission_image","authorityImage":"registry.example.test/kodex/internal-rpc-authority@$authority_digest","promotionRepository":"kodex-image-registry-promotion.kodex-system.svc.cluster.local:5003/kodex/roles","promotionEvidenceRepository":"kodex-image-registry-promotion.kodex-system.svc.cluster.local:5003/kodex/evidence","evidenceRepository":"kodex-image-registry-evidence.kodex-system.svc.cluster.local:5007/evidence/role-image-admission","promotedPullRepository":"registry.example.test/kodex/roles","policyRevision":"\$policy_revision","policySHA256":"$policy_sha256","builderIdentity":"$builder_identity","buildType":"$build_type","trustedRoleBaseRepository":"registry.example.test/kodex/agent-runner","trustedRoleBaseDigest":"$trusted_base_digest","roleRuntimeContractRevision":"1","roleRuntimeContractSHA256":"$runtime_contract_sha256","requiredTools":"base64,cmp,cosign,grype,image-admission-bridge,image-tool-inventory-validator,image-vulnerability-report-validator,jq,regctl,sha256sum,syft,tr,wc"}}
JSON
EOF
chmod 0555 "$temporary_directory/bin/kubectl"
PATH="$temporary_directory/bin:$PATH" \
  "$repository_root/tools/render-image-admission-job.sh" staging \
  "$build_tag" \
  >"$temporary_directory/admission.yaml"
PATH="$temporary_directory/bin:$PATH" \
  "$repository_root/tools/render-image-admission-job.sh" production \
  "$build_tag" \
  >"$temporary_directory/admission-production.yaml"
policy_json=$(PATH="$temporary_directory/bin:$PATH" kubectl)
for phase in claim scan sign admit promote; do
  IMAGE_ADMISSION_POLICY_JSON="$policy_json" \
    "$repository_root/tools/render-image-admission-job.sh" staging "$build_tag" "$phase" \
    >"$temporary_directory/admission-$phase.yaml"
  [[ $(yq eval-all 'select(.kind == "Job") | .metadata.labels."kodex.dev/image-admission-phase"' \
    "$temporary_directory/admission-$phase.yaml" | grep -Fxc "$phase") -eq 1 ]]
done
[[ $(yq eval-all 'select(.kind == "PersistentVolumeClaim") | .metadata.name' \
  "$temporary_directory/admission-claim.yaml" | grep -c '^mc-admit-') -eq 1 ]]
for phase in scan sign admit promote; do
  pvc_names=$(yq eval-all 'select(.kind == "PersistentVolumeClaim") | .metadata.name' \
    "$temporary_directory/admission-$phase.yaml") || exit 1
  if grep -v '^---$' <<<"$pvc_names" | grep '[^[:space:]]' >/dev/null; then
    printf 'Unexpected PVC in admission phase: %s\n' "$phase" >&2
    exit 1
  fi
done
[[ $(yq eval-all 'select(.kind == "Job") | .metadata.name' \
  "$temporary_directory/admission.yaml" | grep -c '^mc-admit-') -eq 5 ]]
[[ $(yq eval-all 'select(.kind == "Job") | .metadata.name' \
  "$temporary_directory/admission-production.yaml" | grep -c '^mc-admit-') -eq 5 ]]
if ! yq eval-all -e '
  select(.kind == "Job") |
  .spec.backoffLimit == 0
' "$temporary_directory/admission.yaml" "$temporary_directory/admission-production.yaml" \
  >/dev/null 2>&1; then
  echo "admission Job retained an internal pod retry" >&2
  exit 1
fi
if ! yq eval-all -e '
  select(.kind == "Job" and .metadata.labels."kodex.dev/image-admission-phase" == "scan") |
  .spec.template.spec.containers[0].resources.requests.memory == "2Gi" and
  .spec.template.spec.containers[0].resources.limits.memory == "16Gi" and
  (.spec.template.spec.volumes[] | select(.name == "tmp") | .emptyDir.sizeLimit) == "32Gi"
' "$temporary_directory/admission.yaml" >/dev/null 2>&1; then
  echo "scan Job does not have its bounded memory and temporary storage profile" >&2
  exit 1
fi
if yq eval-all -e '
  select(.kind == "Job" and .metadata.labels."kodex.dev/image-admission-phase" != "scan") |
  select(
    .spec.template.spec.containers[0].resources.limits.memory != "1Gi" or
    (.spec.template.spec.volumes[] | select(.name == "tmp") | .emptyDir.sizeLimit) != "64Mi"
  )
' "$temporary_directory/admission.yaml" >/dev/null 2>&1; then
  echo "non-scan admission Job changed its memory or temporary storage profile" >&2
  exit 1
fi
if yq eval-all -e '
  select(.kind == "Job") |
  select(
    .spec.template.metadata.labels."kodex.dev/local-profile" != null or
    any(.spec.template.spec.initContainers[]?.env[]?;
      .name == "OTEL_SDK_DISABLED")
  )
' "$temporary_directory/admission.yaml" "$temporary_directory/admission-production.yaml" \
  >/dev/null 2>&1; then
  echo "non-local admission renderer enabled local telemetry policy" >&2
  exit 1
fi
for service_account in kodex-image-scanner kodex-image-signer \
  image-admission image-promotion; do
  grep -Fq "serviceAccountName: $service_account" "$temporary_directory/admission.yaml"
done
FIXTURE_POLICY_REVISION=8 PATH="$temporary_directory/bin:$PATH" \
  "$repository_root/tools/render-image-admission-job.sh" staging \
  "$build_tag" \
  >"$temporary_directory/admission-policy-8.yaml"
claim_7=$(yq eval-all 'select(.kind == "PersistentVolumeClaim") | .metadata.name' \
  "$temporary_directory/admission.yaml")
claim_8=$(yq eval-all 'select(.kind == "PersistentVolumeClaim") | .metadata.name' \
  "$temporary_directory/admission-policy-8.yaml")
[[ -n $claim_7 && -n $claim_8 && $claim_7 != "$claim_8" ]] || {
  echo "policy revision reused admission evidence storage" >&2
  exit 1
}
grep -Fq 'serviceAccountName: role-image-builder' \
  "$repository_root/deploy/k8s/base/role-image-builder/deployment.yaml"
grep -Fq 'image-admission-bridge claim' \
  "$admission_script"
grep -Fq 'IMAGE_OWNER_PROMOTION_READBACK_SHA256_FILE' \
  "$admission_script"
grep -Fq 'IMAGE_OWNER_ADMISSION_RECEIPT_OCI_MANIFEST_DIGEST_FILE' \
  "$admission_script"
grep -Fq 'signatureSHA256:$signature_sha' \
  "$admission_script"
grep -Fq 'regctl artifact put "$@" "$evidence_tag"' \
  "$admission_script"
grep -Fq 'regctl artifact get "$evidence_reference" --file "$evidence_name"' \
  "$admission_script"
grep -Fq '"check-for-app-update": false' \
  "$admission_script"
grep -Fq 'parallelism: 1' \
  "$admission_script"
grep -Fq '"ca-cert": "/identity/ca.pem"' \
  "$admission_script"
grep -Fq '"tls-cert": "/identity/registry-client.crt"' \
  "$admission_script"
grep -Fq '"tls-key": "/identity/registry-client.key"' \
  "$admission_script"
grep -Fq 'syft --config /tmp/syft.json --from registry "$source_ref"' \
  "$admission_script"
grep -Fq 'fail "SBOM generation failed"' \
  "$admission_script"
grep -Fq 'fail "vulnerability scan failed"' \
  "$admission_script"
grep -Fq 'kodex.dev/fix-available-high-or-critical/v1' \
  "$repository_root/deploy/k8s/base/image-supply-chain/vulnerability-policy.jq"
grep -Fq 'unresolvedNoFixMatchCount' \
  "$repository_root/deploy/k8s/base/image-supply-chain/vulnerability-policy.jq"
grep -Fq '.blockingMatchCount == 0' \
  "$admission_script"
if grep -Fq -- '--fail-on high' \
  "$admission_script"; then
  echo "admission discards the complete vulnerability report through fail-on" >&2
  exit 1
fi
cat >"$temporary_directory/vulnerability-no-fix.json" <<'EOF'
{"matches":[{"vulnerability":{"severity":"Critical","fix":{"state":"wont-fix","versions":[]}}}]}
EOF
jq --argjson policy_revision 1 --arg policy_sha256 "$(printf 'a%.0s' {1..64})" \
  -f "$repository_root/deploy/k8s/base/image-supply-chain/vulnerability-policy.jq" \
  "$temporary_directory/vulnerability-no-fix.json" >"$temporary_directory/vulnerability-no-fix.result.json"
jq -e '
  .kodexPolicy.highOrCriticalMatchCount == 1 and
  .kodexPolicy.blockingMatchCount == 0 and
  .kodexPolicy.unresolvedNoFixMatchCount == 1 and
  (.matches | length) == 1
' "$temporary_directory/vulnerability-no-fix.result.json" >/dev/null
cat >"$temporary_directory/vulnerability-fixable.json" <<'EOF'
{"matches":[{"vulnerability":{"severity":"High","fix":{"state":"fixed","versions":["2.0.0"]}}}]}
EOF
jq --argjson policy_revision 1 --arg policy_sha256 "$(printf 'b%.0s' {1..64})" \
  -f "$repository_root/deploy/k8s/base/image-supply-chain/vulnerability-policy.jq" \
  "$temporary_directory/vulnerability-fixable.json" >"$temporary_directory/vulnerability-fixable.result.json"
jq -e '
  .kodexPolicy.highOrCriticalMatchCount == 1 and
  .kodexPolicy.blockingMatchCount == 1 and
  .kodexPolicy.unresolvedNoFixMatchCount == 0 and
  (.matches | length) == 1
' "$temporary_directory/vulnerability-fixable.result.json" >/dev/null
if rg -q -- 'admission\.evidence\.json' "$admission_script"; then
  echo "admission evidence still reserializes signed payloads" >&2
  exit 1
fi
if grep -Fq 'issuedAt' \
  "$admission_script"; then
  echo "admission receipt contains non-deterministic issue time" >&2
  exit 1
fi
if grep -Eq -- '--output-signature|--signature([ =]|$)' \
  "$admission_script"; then
  echo "admission still uses removed Cosign detached-signature flags" >&2
  exit 1
fi
grep -Fq -- '--bundle /work/image-digest.sigstore.json' \
  "$admission_script"
grep -Fq -- '--bundle "$evidence_directory/$signed_name.sigstore.json"' \
  "$admission_script"
grep -Fq 'load_promotion_claim' \
  "$admission_script"
promotion_uses_emptydir=$(yq eval-all 'select(.kind == "Job" and .metadata.labels."kodex.dev/image-admission-phase" == "promote") |
  .spec.template.spec.volumes[] | select(.name == "work") | .emptyDir != null' "$temporary_directory/admission.yaml")
[[ $promotion_uses_emptydir == "true" ]] || {
  echo "promotion still shares admission PVC" >&2
  exit 1
}
if sed -n '/^  promote)/,/^  \*)/p' \
  "$admission_script" |
  grep -Fq 'load_owner_claim'; then
  echo "promotion still depends on admission PVC claim" >&2
  exit 1
fi
promotion_body=$(sed -n '/^  promote)/,/^  \*)/p' \
  "$admission_script")
grep -Fq 'restore_evidence_entries "$evidence_reference"' <<<"$promotion_body"
grep -Fq 'verify_recovered_evidence /work/evidence' <<<"$promotion_body"
if grep -Eq 'cosign\.key|sign-blob' <<<"$promotion_body"; then
  echo "promotion received evidence signing authority" >&2
  exit 1
fi
grep -Fq 'cosign signing-config create' "$admission_script" || {
  echo "image admission does not materialize an explicit signing configuration" >&2
  exit 1
}
for offline_signing_contract in \
  '--no-default-fulcio' \
  '--no-default-rekor' \
  '--no-default-oidc' \
  '--no-default-tsa' \
  '--signing-config /work/cosign-signing-config.json' \
  '--insecure-ignore-tlog'; do
  grep -Fq -- "$offline_signing_contract" "$admission_script" || {
    echo "offline signing contract is absent: $offline_signing_contract" >&2
    exit 1
  }
done
[[ $(grep -Fc 'cosign verify-blob' "$admission_script") -eq $(grep -Fc -- '--insecure-ignore-tlog' "$admission_script") ]] || {
  echo "not every key-based blob verification disables the unavailable transparency log" >&2
  exit 1
}
grep -Fq 'image-admission-bridge authorize-promotion' <<<"$promotion_body"
authorize_line=$(grep -n 'image-admission-bridge authorize-promotion' <<<"$promotion_body" | cut -d: -f1)
copy_line=$(grep -n 'regctl image copy "$evidence_reference"' <<<"$promotion_body" | cut -d: -f1)
[[ $authorize_line -lt $copy_line ]] || { echo "evidence was promoted before owner authorization" >&2; exit 1; }

cat >"$temporary_directory/bin/cosign" <<'EOF'
#!/bin/sh
set -eu
[ "${1:-}" = verify-blob ] || exit 1
shift
public_key=
bundle=
payload=
while [ "$#" -gt 0 ]; do
  case "$1" in
    --key) public_key=$2; shift 2 ;;
    --bundle) bundle=$2; shift 2 ;;
    --insecure-ignore-tlog) shift ;;
    --*) exit 1 ;;
    *) payload=$1; shift ;;
  esac
done
[ -r "$public_key" ] && [ -r "$bundle" ] && [ -r "$payload" ] || exit 1
decoded_signature=$(mktemp)
trap 'rm -f -- "$decoded_signature"' EXIT HUP INT TERM
jq -er '.mediaType == "application/vnd.dev.sigstore.bundle.v0.3+json" and
  (.messageSignature.signature | type == "string" and length > 0)' "$bundle" >/dev/null
jq -er '.messageSignature.signature' "$bundle" | base64 -d >"$decoded_signature"
openssl dgst -sha256 -verify "$public_key" -signature "$decoded_signature" "$payload" >/dev/null
EOF
chmod 0555 "$temporary_directory/bin/cosign"
cat >"$temporary_directory/bin/regctl" <<'EOF'
#!/bin/sh
set -eu
[ "$#" -eq 5 ] && [ "$1" = artifact ] && [ "$2" = get ] &&
  [ "$3" = "$FIXTURE_EVIDENCE_REFERENCE" ] && [ "$4" = --file ] || exit 1
evidence_digest=$(jq -er --arg name "$5" '.layers[] |
  select(.annotations["org.opencontainers.image.title"] == $name) | .digest' \
  "$FIXTURE_EVIDENCE_MANIFEST")
cat "$FIXTURE_EVIDENCE_BLOBS/${evidence_digest#sha256:}"
EOF
chmod 0555 "$temporary_directory/bin/regctl"

evidence_entries_fixture() {
  cat <<'EOF'
image-digest.subject|application/vnd.kodex.image-digest.v1+text
image-digest.sigstore.json|application/vnd.dev.sigstore.bundle.v0.3+json
provenance.json|application/vnd.kodex.provenance-binding.v2+json
provenance.sigstore.json|application/vnd.dev.sigstore.bundle.v0.3+json
native-provenance.json|application/vnd.kodex.native-provenance.v1+json
native-provenance.sigstore.json|application/vnd.dev.sigstore.bundle.v0.3+json
tool-inventory.json|application/vnd.kodex.image-tool-inventory-binding.v1+json
tool-inventory.sigstore.json|application/vnd.dev.sigstore.bundle.v0.3+json
sbom.json.part-0|application/vnd.kodex.sbom-byte-part.v1+octet-stream
sbom.json.part-1|application/vnd.kodex.sbom-byte-part.v1+octet-stream
sbom.json.part-2|application/vnd.kodex.sbom-byte-part.v1+octet-stream
sbom.json.part-3|application/vnd.kodex.sbom-byte-part.v1+octet-stream
sbom.sigstore.json|application/vnd.dev.sigstore.bundle.v0.3+json
vulnerability.json.part-0|application/vnd.kodex.vulnerability-byte-part.v1+octet-stream
vulnerability.json.part-1|application/vnd.kodex.vulnerability-byte-part.v1+octet-stream
vulnerability.json.part-2|application/vnd.kodex.vulnerability-byte-part.v1+octet-stream
vulnerability.json.part-3|application/vnd.kodex.vulnerability-byte-part.v1+octet-stream
vulnerability.sigstore.json|application/vnd.dev.sigstore.bundle.v0.3+json
vulnerability-report.json|application/vnd.kodex.image-vulnerability-report.v1+json
vulnerability-report.sigstore.json|application/vnd.dev.sigstore.bundle.v0.3+json
risk-acceptance.json|application/vnd.kodex.image-risk-acceptance.v1+json
risk-acceptance.sigstore.json|application/vnd.dev.sigstore.bundle.v0.3+json
signature.binding.json|application/vnd.kodex.signature-binding.v2+json
admission.receipt.json|application/vnd.kodex.admission-receipt.v3+json
admission.receipt.sigstore.json|application/vnd.dev.sigstore.bundle.v0.3+json
cosign.pub|application/vnd.dev.cosign.public-key.v1+pem
EOF
}

# Исполняем producer из исходника, а не отдельную копию разбиения fixture.
prepare_evidence_chunks_fixture() {
  chunks_function=$(awk '
    $0 == "prepare_evidence_chunks() {" { found = 1 }
    found { print }
    found && $0 == "}" { exit }
  ' "$admission_script")
  [[ -n $chunks_function ]] || { echo 'evidence chunk producer is absent' >&2; exit 1; }
  sh -eu -c 'fail() { echo "image admission failed: $1" >&2; exit 1; }
    eval "$1"
    prepare_evidence_chunks "$2"' fixture "$chunks_function" "$1"
}

production_entries_function=$(awk '
  $0 == "evidence_entries() {" { found = 1 }
  found { print }
  found && $0 == "}" { exit }
' "$admission_script")
production_entries=$(sh -eu -c 'eval "$1"; evidence_entries' fixture "$production_entries_function")
[[ "$production_entries" == "$(evidence_entries_fixture)" ]] || {
  echo 'OCI v5 fixture entry registry differs from production' >&2; exit 1;
}

write_evidence_manifest_fixture() {
  evidence_directory=$1
  manifest_file=$2
  prepare_evidence_chunks_fixture "$evidence_directory"
  layer_file=$manifest_file.layers
  : >"$layer_file"
  while IFS='|' read -r evidence_name evidence_media_type; do
    evidence_path="$evidence_directory/$evidence_name"
    evidence_digest="sha256:$(sha256sum "$evidence_path" | awk '{print $1}')"
    evidence_size=$(wc -c <"$evidence_path" | tr -d ' ')
    jq -cn --arg media "$evidence_media_type" --arg digest "$evidence_digest" \
      --argjson size "$evidence_size" --arg title "$evidence_name" \
      '{mediaType:$media,digest:$digest,size:$size,
        annotations:{"org.opencontainers.image.title":$title}}' >>"$layer_file"
  done <<EOF
$(evidence_entries_fixture)
EOF
  jq -Ssc --arg artifact imgart_fixture123 --arg image "$image_digest" \
    --arg policy "$policy_revision" --arg policy_sha "$policy_sha256" \
    '{schemaVersion:2,mediaType:"application/vnd.oci.image.manifest.v1+json",
      artifactType:"application/vnd.kodex.image-admission-evidence.v5",
      config:{mediaType:"application/vnd.kodex.image-admission-evidence.config.v5+json",
        digest:"sha256:44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a",size:2},
      layers:.,annotations:{
        "kodex.dev/artifact-id":$artifact,
        "kodex.dev/evidence-schema":"kodex.dev/image-admission-evidence/v5",
        "kodex.dev/image-digest":$image,
        "kodex.dev/policy-revision":$policy,
        "kodex.dev/policy-sha256":$policy_sha}}' "$layer_file" >"$manifest_file"
}

sign_evidence_fixture() {
  payload_file=$1
  bundle_file=$2
  signature=$(openssl dgst -sha256 -sign "$temporary_directory/evidence-private.pem" "$payload_file" |
    base64 | tr -d '\n')
  jq -cn --arg signature "$signature" \
    '{mediaType:"application/vnd.dev.sigstore.bundle.v0.3+json",
      verificationMaterial:{publicKey:{hint:"fixture"}},
      messageSignature:{messageDigest:{algorithm:"SHA2_256",digest:"fixture"},signature:$signature}}' \
    >"$bundle_file"
}

expect_evidence_failure() {
  failure_name=$1
  evidence_directory=$2
  evidence_manifest=$3
  expected_receipt=${4:-$receipt_sha}
  evidence_manifest_digest="sha256:$(sha256sum "$evidence_manifest" | awk '{print $1}')"
  if PATH="$temporary_directory/bin:$PATH" \
    sh "$admission_script" validate-evidence \
    imgart_fixture123 "$image_digest" "$expected_receipt" "$evidence_directory" "$evidence_manifest" \
    "$evidence_manifest_digest" "$policy_revision" "$policy_sha256" ACCEPTED PROJECT org_fixture123 prj_fixture123 >/dev/null 2>&1; then
    echo "$failure_name was accepted" >&2
    exit 1
  fi
}

image_digest=sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
evidence_source="$temporary_directory/evidence-source"
evidence_blobs="$temporary_directory/evidence-blobs"
evidence_recovered="$temporary_directory/evidence-recovered"
mkdir "$evidence_source" "$evidence_blobs" "$evidence_recovered"
openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 \
  -out "$temporary_directory/evidence-private.pem" >/dev/null 2>&1
openssl pkey -pubout -in "$temporary_directory/evidence-private.pem" \
  -out "$evidence_source/cosign.pub" >/dev/null 2>&1
printf '%s\n' "$image_digest" >"$evidence_source/image-digest.subject"
cat >"$evidence_source/provenance.json" <<EOF
{
  "specSHA256": "1111111111111111111111111111111111111111111111111111111111111111",
  "schema": "kodex.dev/image-provenance-binding/v2",
  "scopeKind": "PROJECT", "organizationRef": "org_fixture123", "projectRef": "prj_fixture123",
  "policySHA256": "$policy_sha256",
  "manifestDigest": "$image_digest",
  "immutableBuildSHA256": "2222222222222222222222222222222222222222222222222222222222222222",
  "policyRevision": $policy_revision,
  "builderId": "$builder_identity",
  "buildType": "$build_type"
}
EOF
cat >"$evidence_source/native-provenance.json" <<'EOF'
[
  { "predicate": { "runDetails": { "builder": { "id": "fixture" } } },
    "subject": [{ "name": "role-image" }] }
]
EOF
cat >"$evidence_source/sbom.json" <<'EOF'
{
  "packages": [ { "versionInfo": "1.0", "name": "fixture" } ],
  "spdxVersion": "SPDX-2.3",
  "name": "unsorted-fixture"
}
EOF
cat >"$evidence_source/vulnerability.json" <<'EOF'
{
  "matches": [ ],
  "descriptor": { "configuration": { "fail-on-severity": "high" }, "name": "grype" }
}
EOF
# Полные JSON остаются крупнее отдельного OCI layer; подпись закрепляет их целиком.
jq -cn --slurpfile sbom "$evidence_source/sbom.json" \
  '$sbom[0] + {retainedContent:("x" * 25663211)}' >"$evidence_source/sbom.next.json"
mv "$evidence_source/sbom.next.json" "$evidence_source/sbom.json"
jq -cn --slurpfile report "$evidence_source/vulnerability.json" \
  '$report[0] + {retainedContent:("y" * 18000000)}' >"$evidence_source/vulnerability.next.json"
mv "$evidence_source/vulnerability.next.json" "$evidence_source/vulnerability.json"
provenance_sha=$(sha256sum "$evidence_source/provenance.json" | awk '{print $1}')
# Canonical manifest fixture: все probes честно MISSING, capabilities не назначаются.
jq -jcn --argjson names '["bash","curl","git","gh","jq","yq","ripgrep","make","just","go","goimports","gofumpt","golangci-lint","staticcheck","goose","sqlc","buf","protoc","protoc-gen-go","protoc-gen-go-grpc","grpcurl","mockgen","oapi-codegen","node","npm","pnpm","yarn","typescript","eslint","prettier","vite","vue-tsc","vitest","playwright","chromium","playwright-mcp","wscat","opencode","corepack","python3","pip","kubectl","kustomize","helm","buildctl","docker","shellcheck","hadolint","govulncheck","gitleaks"]' \
  '{schema:"kodex.dev/image-tool-inventory/v1",specSHA256:("1"*64),immutableBuildSHA256:("2"*64),runtimeContractSHA256:("3"*64),platform:"linux/amd64",tools:[$names|to_entries[]|{name:.value,status:"MISSING",path:"",version:"",sha256:"",required:(.key<38)}]}' \
  >"$temporary_directory/tool-manifest.json"
tool_manifest_sha=$(sha256sum "$temporary_directory/tool-manifest.json" | awk '{print $1}')
jq -cn --arg image "$image_digest" --arg provenance "$provenance_sha" --arg sha "$tool_manifest_sha" \
  --slurpfile manifest "$temporary_directory/tool-manifest.json" \
  '{schema:"kodex.dev/image-tool-inventory-binding/v1",imageDigest:$image,provenanceSHA256:$provenance,platforms:[{platformDigest:$image,manifestSHA256:$sha,manifest:$manifest[0]}]}' \
  >"$evidence_source/tool-inventory.json"
(cd "$repository_root/services/jobs/role-image-builder" &&
  GOTOOLCHAIN=go1.26.12 go build "${fixture_go_args[@]}" -o "$temporary_directory/bin/image-tool-inventory-validator" ./cmd/image-tool-inventory-validator &&
  GOTOOLCHAIN=go1.26.12 go build "${fixture_go_args[@]}" -o "$temporary_directory/bin/image-vulnerability-report-validator" ./cmd/image-vulnerability-report-validator)
export PATH="$temporary_directory/bin:$PATH"
sbom_sha=$(sha256sum "$evidence_source/sbom.json" | awk '{print $1}')
jq --argjson policy_revision "$policy_revision" --arg policy_sha256 "$policy_sha256" \
  -f "$repository_root/deploy/k8s/base/image-supply-chain/vulnerability-policy.jq" \
  "$evidence_source/vulnerability.json" >"$evidence_source/vulnerability.next.json"
mv "$evidence_source/vulnerability.next.json" "$evidence_source/vulnerability.json"
base64 <"$evidence_source/vulnerability.json" | tr -d '\n' >"$temporary_directory/report.base64"
jq -cn --rawfile source "$temporary_directory/report.base64" \
  --arg image "$image_digest" --arg sbom "$sbom_sha" --argjson policy "$policy_revision" --arg policy_sha "$policy_sha256" \
  '{binding:{schema:"kodex.dev/image-vulnerability-report/v1",artifactRef:"imgart_fixture123",imageDigest:$image,
    reportSHA256:"",sbomSHA256:$sbom,scopeKind:"PROJECT",organizationRef:"org_fixture123",projectRef:"prj_fixture123",
    recipeRef:"imgrec_fixture123",recipeVersion:1,recipeGeneration:1,buildRef:"imgbld_fixture123",buildVersion:1,
    buildAttempt:1,policyRevision:$policy,policySHA256:$policy_sha},reportBytesBase64:$source}' \
  >"$temporary_directory/report.input.json"
image-vulnerability-report-validator project <"$temporary_directory/report.input.json" >"$evidence_source/vulnerability-report.json"
projection_sha=$(sha256sum "$evidence_source/vulnerability-report.json" | awk '{print $1}')
: >"$evidence_source/risk-acceptance.json"
: >"$evidence_source/risk-acceptance.sigstore.json"
for signed_name in image-digest provenance native-provenance tool-inventory sbom vulnerability vulnerability-report; do
  signed_file="$evidence_source/$signed_name.json"
  [[ $signed_name == image-digest ]] && signed_file="$evidence_source/image-digest.subject"
  sign_evidence_fixture "$signed_file" "$evidence_source/$signed_name.sigstore.json"
done
signature_identity=$(sha256sum "$evidence_source/cosign.pub" | awk '{print $1}')
cat >"$evidence_source/signature.binding.json" <<EOF
{
  "verification": "cosign-key-v1", "version": "v2",
  "admissionAttemptRef": "imgadm_fixture123", "admissionAttempt": 1, "fence": 1,
  "vulnerabilityReportProjectionSHA256": "$projection_sha", "riskAcceptanceSHA256": "",
  "verdict": "ACCEPTED", "signatureIdentity": "$signature_identity",
  "policySHA256": "$policy_sha256", "policyRevision": "$policy_revision",
  "imageDigest": "$image_digest"
}
EOF
provenance_sha=$(sha256sum "$evidence_source/provenance.json" | awk '{print $1}')
sbom_sha=$(sha256sum "$evidence_source/sbom.json" | awk '{print $1}')
vulnerability_sha=$(sha256sum "$evidence_source/vulnerability.json" | awk '{print $1}')
signature_sha=$(sha256sum "$evidence_source/signature.binding.json" | awk '{print $1}')
inventory_sha=$(sha256sum "$evidence_source/tool-inventory.json" | awk '{print $1}')
cat >"$evidence_source/admission.receipt.json" <<EOF
{
  "verdict": "ACCEPTED",
  "version": "v3", "artifactId": "imgart_fixture123",
  "admissionAttemptRef": "imgadm_fixture123", "admissionAttempt": 1, "fence": 1,
  "vulnerabilityReportProjectionSHA256": "$projection_sha", "riskAcceptanceSHA256": "",
  "toolInventorySHA256": "$inventory_sha",
  "signatureSHA256": "$signature_sha",
  "imageDigest": "$image_digest",
  "policySHA256": "$policy_sha256", "policyRevision": "$policy_revision",
  "vulnerabilityEvidenceSHA256": "$vulnerability_sha",
  "signatureIdentity": "$signature_identity",
  "specSHA256": "1111111111111111111111111111111111111111111111111111111111111111",
  "sbomSHA256": "$sbom_sha",
  "immutableBuildSHA256": "2222222222222222222222222222222222222222222222222222222222222222",
  "provenanceSHA256": "$provenance_sha"
}
EOF
sign_evidence_fixture "$evidence_source/admission.receipt.json" "$evidence_source/admission.receipt.sigstore.json"
receipt_sha=$(sha256sum "$evidence_source/admission.receipt.json" | awk '{print $1}')
jq -S . "$evidence_source/admission.receipt.json" >"$temporary_directory/evidence-reencoded.json"
if cmp -s "$evidence_source/admission.receipt.json" "$temporary_directory/evidence-reencoded.json"; then
  echo "byte-preservation fixture unexpectedly uses canonical JSON" >&2
  exit 1
fi

evidence_manifest="$temporary_directory/evidence-manifest.json"
write_evidence_manifest_fixture "$evidence_source" "$evidence_manifest"
while IFS=$'\t' read -r evidence_name evidence_digest; do
  cp "$evidence_source/$evidence_name" "$evidence_blobs/${evidence_digest#sha256:}"
done < <(jq -r '.layers[] | [.annotations["org.opencontainers.image.title"],.digest] | @tsv' \
  "$evidence_manifest")
evidence_manifest_digest="sha256:$(sha256sum "$evidence_manifest" | awk '{print $1}')"
evidence_reference="fixture.invalid/evidence@$evidence_manifest_digest"
FIXTURE_EVIDENCE_REFERENCE="$evidence_reference" FIXTURE_EVIDENCE_MANIFEST="$evidence_manifest" \
  FIXTURE_EVIDENCE_BLOBS="$evidence_blobs" PATH="$temporary_directory/bin:$PATH" \
  sh "$admission_script" validate-evidence-recovery \
  imgart_fixture123 "$image_digest" "$receipt_sha" "$evidence_reference" "$evidence_manifest" \
  "$evidence_manifest_digest" "$policy_revision" "$policy_sha256" ACCEPTED "$evidence_recovered" PROJECT org_fixture123 prj_fixture123
while IFS='|' read -r evidence_name evidence_media_type; do
  cmp -s "$evidence_source/$evidence_name" "$evidence_recovered/$evidence_name" || {
    echo "OCI evidence byte round-trip changed $evidence_name" >&2
    exit 1
  }
done <<EOF
$(evidence_entries_fixture)
EOF
[[ $(sha256sum "$evidence_recovered/admission.receipt.json" | awk '{print $1}') == "$receipt_sha" ]]
[[ $(sha256sum "$evidence_recovered/signature.binding.json" | awk '{print $1}') == "$signature_sha" ]]
[[ $(jq '.layers | length' "$evidence_manifest") == 26 ]]
for logical_name in sbom vulnerability; do
  cmp -s "$evidence_source/$logical_name.json" "$evidence_recovered/$logical_name.json" || {
    echo 'chunked logical evidence did not retain all signed bytes' >&2; exit 1;
  }
done
[[ $(wc -c <"$evidence_recovered/sbom.json") -gt 25663211 ]]
[[ $(wc -c <"$evidence_recovered/sbom.json.part-0") == 16777216 ]]
[[ ! -s "$evidence_recovered/sbom.json.part-2" && ! -s "$evidence_recovered/sbom.json.part-3" ]]
jq '.artifactType = "application/vnd.kodex.image-admission-evidence.v3" |
  .config.mediaType = "application/vnd.kodex.image-admission-evidence.config.v3+json" |
  .annotations["kodex.dev/evidence-schema"] = "kodex.dev/image-admission-evidence/v3"' \
  "$evidence_manifest" >"$temporary_directory/evidence-old-schema.json"
expect_evidence_failure 'old v3 evidence schema' "$evidence_recovered" "$temporary_directory/evidence-old-schema.json"
jq '.layers |= reverse' "$evidence_manifest" >"$temporary_directory/evidence-reordered.json"
expect_evidence_failure 'reordered evidence chunks' "$evidence_recovered" "$temporary_directory/evidence-reordered.json"
jq '(.layers[] | select(.annotations["org.opencontainers.image.title"] == "sbom.json.part-0") | .size) = 1' \
  "$evidence_manifest" >"$temporary_directory/evidence-short-first.json"
expect_evidence_failure 'short nonfinal evidence chunk' "$evidence_recovered" "$temporary_directory/evidence-short-first.json"
jq '(.layers[] | select(.annotations["org.opencontainers.image.title"] == "sbom.json.part-2") | .size) = 1' \
  "$evidence_manifest" >"$temporary_directory/evidence-nontrailing-empty.json"
expect_evidence_failure 'nontrailing empty evidence chunk' "$evidence_recovered" "$temporary_directory/evidence-nontrailing-empty.json"
jq '(.layers[] | select(.annotations["org.opencontainers.image.title"] == "sbom.json.part-0") | .size) = 16777217' \
  "$evidence_manifest" >"$temporary_directory/evidence-oversized-chunk.json"
expect_evidence_failure 'oversized evidence chunk' "$evidence_recovered" "$temporary_directory/evidence-oversized-chunk.json"
jq '(.layers[] | select(.annotations["org.opencontainers.image.title"] | startswith("sbom.json.part-")) | .size) = 0' \
  "$evidence_manifest" >"$temporary_directory/evidence-empty-logical.json"
expect_evidence_failure 'empty logical chunk sequence' "$evidence_recovered" "$temporary_directory/evidence-empty-logical.json"
jq '.layers |= map(.size = 16777216)' "$evidence_manifest" >"$temporary_directory/evidence-total-overflow.json"
expect_evidence_failure 'evidence exceeding global 64Mi bound' "$evidence_recovered" "$temporary_directory/evidence-total-overflow.json"
cp -a "$evidence_recovered" "$temporary_directory/evidence-chunk-mutated"
printf 'x' >>"$temporary_directory/evidence-chunk-mutated/sbom.json.part-1"
expect_evidence_failure 'mutated evidence chunk bytes' "$temporary_directory/evidence-chunk-mutated" "$evidence_manifest"
cp -a "$evidence_recovered" "$temporary_directory/evidence-chunk-missing"
rm "$temporary_directory/evidence-chunk-missing/sbom.json.part-3"
expect_evidence_failure 'missing trailing empty chunk' "$temporary_directory/evidence-chunk-missing" "$evidence_manifest"
# Producer не обрезает источник за пределами фиксированного четырёхчастного бюджета.
mkdir "$temporary_directory/evidence-source-overflow"
dd if=/dev/zero of="$temporary_directory/evidence-source-overflow/sbom.json" \
  bs=16777216 count=4 2>/dev/null
printf 'x' >>"$temporary_directory/evidence-source-overflow/sbom.json"
printf '{}\n' >"$temporary_directory/evidence-source-overflow/vulnerability.json"
if prepare_evidence_chunks_fixture "$temporary_directory/evidence-source-overflow" >/dev/null 2>&1; then
  echo 'oversized logical source was truncated into accepted evidence chunks' >&2; exit 1;
fi

cp -a "$evidence_recovered" "$temporary_directory/evidence-byte-mutated"
printf ' ' >>"$temporary_directory/evidence-byte-mutated/sbom.json"
expect_evidence_failure "mutated OCI evidence byte" "$temporary_directory/evidence-byte-mutated" "$evidence_manifest"
jq '.layers[0].size += 1' "$evidence_manifest" >"$temporary_directory/evidence-descriptor-mismatch.json"
expect_evidence_failure "mismatched OCI evidence descriptor" "$evidence_recovered" \
  "$temporary_directory/evidence-descriptor-mismatch.json"
jq 'del(.layers[0])' "$evidence_manifest" >"$temporary_directory/evidence-missing.json"
expect_evidence_failure "OCI evidence manifest with missing layer" "$evidence_recovered" \
  "$temporary_directory/evidence-missing.json"
jq '.layers += [.layers[0]]' "$evidence_manifest" >"$temporary_directory/evidence-duplicate.json"
expect_evidence_failure "OCI evidence manifest with duplicate layer" "$evidence_recovered" \
  "$temporary_directory/evidence-duplicate.json"
jq '.layers[0].annotations["org.opencontainers.image.title"] = "foreign.json"' \
  "$evidence_manifest" >"$temporary_directory/evidence-foreign.json"
expect_evidence_failure "OCI evidence manifest with foreign layer" "$evidence_recovered" \
  "$temporary_directory/evidence-foreign.json"
cp -a "$evidence_recovered" "$temporary_directory/evidence-signature-mutated"
jq '.messageSignature.signature += "A"' \
  "$temporary_directory/evidence-signature-mutated/sbom.sigstore.json" \
  >"$temporary_directory/evidence-signature-mutated/sbom.sigstore.next.json"
mv "$temporary_directory/evidence-signature-mutated/sbom.sigstore.next.json" \
  "$temporary_directory/evidence-signature-mutated/sbom.sigstore.json"
write_evidence_manifest_fixture "$temporary_directory/evidence-signature-mutated" \
  "$temporary_directory/evidence-signature-mutated.json"
expect_evidence_failure "mutated Sigstore evidence bundle" \
  "$temporary_directory/evidence-signature-mutated" "$temporary_directory/evidence-signature-mutated.json"

# Полный отказ относится только к реальным blocking findings, не к technical failure.
rejected_source="$temporary_directory/evidence-rejected"
cp -a "$evidence_recovered" "$rejected_source"
jq '.matches = [
  {artifact:{name:"fixture",version:"1.0",type:"go-module"},
    vulnerability:{id:"CVE-2026-12345",severity:"High",fix:{state:"fixed",versions:["2.0.0"]}}},
  {artifact:{name:"fixture-low",version:"1.0",type:"npm"},
    vulnerability:{id:"GHSA-2345-2345-2345",severity:"Low",fix:{state:"fixed",versions:[">= 2.0.0"]}}},
  {artifact:{name:"fixture-medium",version:"1.0",type:"npm"},
    vulnerability:{id:"GO-2026-1234",severity:"Medium",fix:{state:"not-fixed",versions:[]}}},
  {artifact:{name:"fixture-unknown",version:"1.0",type:"npm"},
    vulnerability:{id:"OTHER-1234",severity:"Unknown",fix:{state:"unknown",versions:[]}}}
] | .ignoredMatches = [
  {artifact:{name:"fixture-ignored",version:"1.0",type:"npm"},
    vulnerability:{id:"CVE-2026-12346",severity:"Critical",fix:{state:"fixed",versions:["2.0.0"]}}}
]' "$rejected_source/vulnerability.json" >"$rejected_source/vulnerability.next.json"
jq --argjson policy_revision "$policy_revision" --arg policy_sha256 "$policy_sha256" \
  -f "$repository_root/deploy/k8s/base/image-supply-chain/vulnerability-policy.jq" \
  "$rejected_source/vulnerability.next.json" >"$rejected_source/vulnerability.json"
rm "$rejected_source/vulnerability.next.json"
base64 <"$rejected_source/vulnerability.json" | tr -d '\n' >"$temporary_directory/rejected-report.base64"
jq -cn --slurpfile report "$rejected_source/vulnerability-report.json" \
  --rawfile source "$temporary_directory/rejected-report.base64" \
  '{binding:($report[0] + {reportSHA256:""}),reportBytesBase64:$source}' \
  >"$temporary_directory/rejected-report.input.json"
image-vulnerability-report-validator project <"$temporary_directory/rejected-report.input.json" \
  >"$rejected_source/vulnerability-report.json"
jq -e '.matchCount == 5 and .blockingMatchCount == 1 and .suppressedMatchCount == 1 and
  .uniqueAdvisoryCount == 5 and
  any(.severityCounts[]; .severity == "LOW" and .matchCount == 1) and
  any(.severityCounts[]; .severity == "MEDIUM" and .matchCount == 1) and
  any(.severityCounts[]; .severity == "UNKNOWN" and .matchCount == 1)' \
  "$rejected_source/vulnerability-report.json" >/dev/null
rejected_projection_sha=$(sha256sum "$rejected_source/vulnerability-report.json" | awk '{print $1}')
rejected_report_sha=$(sha256sum "$rejected_source/vulnerability.json" | awk '{print $1}')
jq -cn --slurpfile binding "$rejected_source/signature.binding.json" --arg projection "$rejected_projection_sha" \
  '$binding[0] + {verdict:"REJECTED",signatureIdentity:"not-applicable-rejected",vulnerabilityReportProjectionSHA256:$projection}' \
  >"$rejected_source/signature.next.json"
mv "$rejected_source/signature.next.json" "$rejected_source/signature.binding.json"
rejected_signature_sha=$(sha256sum "$rejected_source/signature.binding.json" | awk '{print $1}')
jq -cn --slurpfile receipt "$rejected_source/admission.receipt.json" \
  --arg projection "$rejected_projection_sha" --arg report "$rejected_report_sha" --arg signature "$rejected_signature_sha" \
  '$receipt[0] + {verdict:"REJECTED",signatureIdentity:"not-applicable-rejected",signatureSHA256:$signature,
    vulnerabilityEvidenceSHA256:$report,vulnerabilityReportProjectionSHA256:$projection}' \
  >"$rejected_source/receipt.next.json"
mv "$rejected_source/receipt.next.json" "$rejected_source/admission.receipt.json"
for rejected_bundle in "$rejected_source"/*.sigstore.json; do : >"$rejected_bundle"; done
rejected_receipt_sha=$(sha256sum "$rejected_source/admission.receipt.json" | awk '{print $1}')
rejected_manifest="$temporary_directory/evidence-rejected-manifest.json"
write_evidence_manifest_fixture "$rejected_source" "$rejected_manifest"
rejected_manifest_digest="sha256:$(sha256sum "$rejected_manifest" | awk '{print $1}')"
sh "$admission_script" validate-evidence imgart_fixture123 "$image_digest" "$rejected_receipt_sha" \
  "$rejected_source" "$rejected_manifest" "$rejected_manifest_digest" "$policy_revision" "$policy_sha256" \
  REJECTED PROJECT org_fixture123 prj_fixture123

# Новое решение и свежая attempt не изменяют исходные rejected bytes/receipt.
risk_source="$temporary_directory/evidence-risk-accepted"
cp -a "$rejected_source" "$risk_source"
jq -jcn --slurpfile report "$risk_source/vulnerability-report.json" \
  --arg projection "$rejected_projection_sha" --arg receipt "$rejected_receipt_sha" \
  --arg evidence "$rejected_manifest_digest" '
  $report[0] as $r |
  {schema:"kodex.dev/image-risk-acceptance/v1",decisionRef:"imgrisk_fixture123",decisionVersion:1,action:"ACCEPT_RISK",
   scopeKind:$r.scopeKind,organizationRef:$r.organizationRef,projectRef:$r.projectRef,artifactRef:$r.artifactRef,
   imageDigest:$r.imageDigest,reportSHA256:$r.reportSHA256,projectionSHA256:$projection,sourceAdmissionRevision:1,
   sourceAdmissionReceiptSHA256:$receipt,sourceEvidenceManifestDigest:$evidence,recipeRef:$r.recipeRef,
   recipeVersion:$r.recipeVersion,recipeGeneration:$r.recipeGeneration,buildRef:$r.buildRef,buildVersion:$r.buildVersion,
   buildAttempt:$r.buildAttempt,policyRevision:$r.policyRevision,policySHA256:$r.policySHA256,
   reason:"Риск оценён для точного тестового образа",decidedByActorRef:"act_fixture123",decidedAt:"2026-10-05T06:00:00Z"}' \
  >"$risk_source/risk-acceptance.json"
image-vulnerability-report-validator risk <"$risk_source/risk-acceptance.json"
risk_sha=$(sha256sum "$risk_source/risk-acceptance.json" | awk '{print $1}')
signature_identity=$(sha256sum "$risk_source/cosign.pub" | awk '{print $1}')
jq -cn --slurpfile binding "$risk_source/signature.binding.json" --arg identity "$signature_identity" --arg risk "$risk_sha" '
  $binding[0] + {verdict:"ACCEPTED",signatureIdentity:$identity,admissionAttemptRef:"imgadm_fixture456",
    admissionAttempt:2,fence:2,riskAcceptanceSHA256:$risk}' >"$risk_source/signature.next.json"
mv "$risk_source/signature.next.json" "$risk_source/signature.binding.json"
risk_signature_sha=$(sha256sum "$risk_source/signature.binding.json" | awk '{print $1}')
jq -cn --slurpfile receipt "$risk_source/admission.receipt.json" \
  --arg identity "$signature_identity" --arg risk "$risk_sha" --arg signature "$risk_signature_sha" '
  $receipt[0] + {verdict:"ACCEPTED",signatureIdentity:$identity,signatureSHA256:$signature,
    admissionAttemptRef:"imgadm_fixture456",admissionAttempt:2,fence:2,riskAcceptanceSHA256:$risk}' \
  >"$risk_source/receipt.next.json"
mv "$risk_source/receipt.next.json" "$risk_source/admission.receipt.json"
for signed_name in image-digest provenance native-provenance tool-inventory sbom vulnerability \
  vulnerability-report risk-acceptance admission.receipt; do
  signed_file="$risk_source/$signed_name.json"
  [[ $signed_name == image-digest ]] && signed_file="$risk_source/image-digest.subject"
  sign_evidence_fixture "$signed_file" "$risk_source/$signed_name.sigstore.json"
done
risk_receipt_sha=$(sha256sum "$risk_source/admission.receipt.json" | awk '{print $1}')
risk_manifest="$temporary_directory/evidence-risk-manifest.json"
write_evidence_manifest_fixture "$risk_source" "$risk_manifest"
risk_manifest_digest="sha256:$(sha256sum "$risk_manifest" | awk '{print $1}')"
sh "$admission_script" validate-evidence imgart_fixture123 "$image_digest" "$risk_receipt_sha" \
  "$risk_source" "$risk_manifest" "$risk_manifest_digest" "$policy_revision" "$policy_sha256" \
  ACCEPTED PROJECT org_fixture123 prj_fixture123
[[ $(sha256sum "$rejected_source/admission.receipt.json" | awk '{print $1}') == "$rejected_receipt_sha" ]]
for retained_name in provenance.json native-provenance.json tool-inventory.json sbom.json vulnerability.json vulnerability-report.json; do
  cmp -s "$rejected_source/$retained_name" "$risk_source/$retained_name" || {
    echo "risk acceptance changed retained immutable source bytes" >&2; exit 1;
  }
done

# Даже согласованные новые hashes/signatures не легализуют чужую decision tuple.
for risk_mutation in recipe-generation report-hash attempt-fence; do
  mutated_risk="$temporary_directory/evidence-risk-$risk_mutation"
  cp -a "$risk_source" "$mutated_risk"
  if [[ $risk_mutation == attempt-fence ]]; then
    jq -cn --slurpfile binding "$mutated_risk/signature.binding.json" \
      '$binding[0] + {fence:1}' >"$mutated_risk/signature.next.json"
  else
    mutation_filter='.recipeGeneration = 2'
    [[ $risk_mutation != report-hash ]] || mutation_filter='.reportSHA256 = ("f" * 64)'
    jq -jc "$mutation_filter" "$mutated_risk/risk-acceptance.json" >"$mutated_risk/risk.next.json"
    mv "$mutated_risk/risk.next.json" "$mutated_risk/risk-acceptance.json"
    mutated_risk_sha=$(sha256sum "$mutated_risk/risk-acceptance.json" | awk '{print $1}')
    jq -cn --slurpfile binding "$mutated_risk/signature.binding.json" --arg risk "$mutated_risk_sha" \
      '$binding[0] + {riskAcceptanceSHA256:$risk}' >"$mutated_risk/signature.next.json"
    jq -cn --slurpfile receipt "$mutated_risk/admission.receipt.json" --arg risk "$mutated_risk_sha" \
      '$receipt[0] + {riskAcceptanceSHA256:$risk}' >"$mutated_risk/receipt.next.json"
    mv "$mutated_risk/receipt.next.json" "$mutated_risk/admission.receipt.json"
  fi
  mv "$mutated_risk/signature.next.json" "$mutated_risk/signature.binding.json"
  mutated_signature_sha=$(sha256sum "$mutated_risk/signature.binding.json" | awk '{print $1}')
  jq -cn --slurpfile receipt "$mutated_risk/admission.receipt.json" --arg signature "$mutated_signature_sha" \
    '$receipt[0] + {signatureSHA256:$signature}' >"$mutated_risk/receipt.next.json"
  mv "$mutated_risk/receipt.next.json" "$mutated_risk/admission.receipt.json"
  sign_evidence_fixture "$mutated_risk/risk-acceptance.json" "$mutated_risk/risk-acceptance.sigstore.json"
  sign_evidence_fixture "$mutated_risk/admission.receipt.json" "$mutated_risk/admission.receipt.sigstore.json"
  mutated_receipt_sha=$(sha256sum "$mutated_risk/admission.receipt.json" | awk '{print $1}')
  mutated_manifest="$temporary_directory/evidence-risk-$risk_mutation.json"
  write_evidence_manifest_fixture "$mutated_risk" "$mutated_manifest"
  expect_evidence_failure "risk acceptance with foreign $risk_mutation" "$mutated_risk" "$mutated_manifest" "$mutated_receipt_sha"
done
cp -a "$risk_source" "$temporary_directory/evidence-risk-unsigned-receipt"
: >"$temporary_directory/evidence-risk-unsigned-receipt/admission.receipt.sigstore.json"
write_evidence_manifest_fixture "$temporary_directory/evidence-risk-unsigned-receipt" \
  "$temporary_directory/evidence-risk-unsigned-receipt.json"
expect_evidence_failure "risk acceptance without signed new receipt" \
  "$temporary_directory/evidence-risk-unsigned-receipt" "$temporary_directory/evidence-risk-unsigned-receipt.json" "$risk_receipt_sha"

auth=$(printf 'pull-reader:current-password' | base64 | tr -d '\n')
jq -n --arg host "$pull_host" --arg auth "$auth" '{auths:{($host):{auth:$auth}}}' \
  >"$temporary_directory/dockerconfig.json"
SERVER_NAME="$pull_host" PULL_CREDENTIAL_GENERATION=3 \
  DOCKER_CONFIG_FILE="$temporary_directory/dockerconfig.json" \
  sh "$repository_root/deploy/k8s/base/image-supply-chain/registry-readiness.sh" \
  validate-docker-config >/dev/null
jq '.auths = {"registry.other.invalid": .auths["registry.nodes.example.test"]}' \
  "$temporary_directory/dockerconfig.json" >"$temporary_directory/stale-dockerconfig.json"
if SERVER_NAME="$pull_host" PULL_CREDENTIAL_GENERATION=4 \
  DOCKER_CONFIG_FILE="$temporary_directory/stale-dockerconfig.json" \
  sh "$repository_root/deploy/k8s/base/image-supply-chain/registry-readiness.sh" \
  validate-docker-config >/dev/null 2>&1; then
  echo "stale pull credential generation was accepted" >&2
  exit 1
fi
if PATH="$temporary_directory/bin:$PATH" \
  "$repository_root/tools/render-image-admission-job.sh" staging \
  "$build_tag" \
  attacker.invalid/tools@sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff \
  >/dev/null 2>&1; then
  echo "caller-selected admission tools image was accepted" >&2
  exit 1
fi

jq -n '{User:"10001:10001",
  Entrypoint:["/usr/local/bin/kodex-init","entrypoint","/usr/local/bin/kodex-agent-runner"],
  Cmd:["runtime-session"]}' >"$temporary_directory/runtime-config.json"
sh "$admission_script" \
  validate-runtime-config "$temporary_directory/runtime-config.json"
jq '.Entrypoint = ["/bin/sh"]' "$temporary_directory/runtime-config.json" \
  >"$temporary_directory/unsafe-runtime-config.json"
if sh "$admission_script" \
  validate-runtime-config "$temporary_directory/unsafe-runtime-config.json" >/dev/null 2>&1; then
  echo "unsafe role runtime ABI was accepted" >&2
  exit 1
fi

[[ $(sha256sum "$admission_script" | awk '{print $1}') == "$admission_source_sha256" ]] || {
  echo "admission fixture source changed during verification" >&2; exit 1;
}
echo "image supply-chain negative fixtures passed"
