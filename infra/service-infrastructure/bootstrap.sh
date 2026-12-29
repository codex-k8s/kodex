#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf 'Service infrastructure bootstrap failed: %s\n' "$*" >&2
  exit 1
}

usage() {
  printf '%s\n' \
    "Usage: $0 --context <exact-context> --mode preflight|apply-controllers|readback" >&2
}

expected_context=""
mode=""
while (($# > 0)); do
  case "$1" in
    --context) expected_context="${2:-}"; shift 2 ;;
    --mode) mode="${2:-}"; shift 2 ;;
    --help) usage; exit 0 ;;
    *) usage; fail "unsupported argument: $1" ;;
  esac
done

[[ -n "$expected_context" ]] || fail 'exact context is required'
# shellcheck source=../../tools/install/load-env.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/../../tools/install/load-env.sh"
kodex_helm_target "$expected_context"
[[ "$mode" == preflight || "$mode" == apply-controllers || "$mode" == readback ]] ||
  fail 'mode is invalid'

for command_name in helm jq kubectl sha256sum; do
  command -v "$command_name" >/dev/null 2>&1 || fail "$command_name is required"
done
[[ "$(kubectl config current-context)" == "$expected_context" ]] || fail 'current Kubernetes context mismatch'

script_directory=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
lock_file="$script_directory/charts.lock.json"
jq -e '
  .schemaVersion == 1 and (.charts | length) == 1 and
  ([.charts[].name] | unique | length) == 1 and
  all(.charts[];
    (.name | test("^[a-z0-9-]+$")) and
    (.chart | test("^[a-z0-9-]+$")) and
    (.version | test("^v?[0-9]+\\.[0-9]+\\.[0-9]+$")) and
    (.sha256 | test("^[a-f0-9]{64}$")))
' "$lock_file" >/dev/null || fail 'chart lock is invalid'

kubectl get namespace cert-manager >/dev/null 2>&1 || fail 'cert-manager namespace is absent'
kubectl -n cert-manager wait --for=condition=Available deployment/cert-manager --timeout=180s >/dev/null ||
  fail 'cert-manager is unavailable'

if [[ "$mode" == preflight ]]; then
  printf 'Service infrastructure preflight completed\n'
  exit 0
fi

download_directory=$(mktemp -d)
trap 'rm -rf -- "$download_directory"' EXIT

download_chart() {
  local name=$1
  local chart repository version expected_sha chart_directory archive
  chart=$(jq -er --arg name "$name" '.charts[] | select(.name == $name) | .chart' "$lock_file")
  repository=$(jq -er --arg name "$name" '.charts[] | select(.name == $name) | .repository' "$lock_file")
  version=$(jq -er --arg name "$name" '.charts[] | select(.name == $name) | .version' "$lock_file")
  expected_sha=$(jq -er --arg name "$name" '.charts[] | select(.name == $name) | .sha256' "$lock_file")
  chart_directory="$download_directory/$name"
  mkdir -p "$chart_directory"
  if [[ "$repository" == oci://* ]]; then
    helm pull "$repository" --version "$version" --destination "$chart_directory" >/dev/null
  else
    helm repo add "kodex-$name" "$repository" --force-update >/dev/null
    helm pull "kodex-$name/$chart" --version "$version" --destination "$chart_directory"
  fi
  archive=$(find "$chart_directory" -maxdepth 1 -type f -name '*.tgz' -print -quit)
  [[ -n "$archive" ]] || fail "chart archive is absent: $name"
  printf '%s  %s\n' "$expected_sha" "$archive" | sha256sum --check --status ||
    fail "chart digest mismatch: $name"
  printf '%s\n' "$archive"
}

require_ready_deployment_by_selector() {
  local namespace=$1
  local selector=$2
  local description=$3
  local deployment_list deployment_name identity

  deployment_list=$(kubectl -n "$namespace" get deployment -l "$selector" -o json) ||
    fail "$description deployment query failed"
  # Пока rollout ждёт, объект с тем же именем может быть пересоздан.
  # Сверяем привязку к выпуску и поколению из исходной выборки.
  identity=$(jq -ce '
    select((.items | length) == 1) | .items[0].metadata |
    select(.deletionTimestamp == null and (.name | type == "string" and length > 0) and
      (.uid | type == "string" and length > 0) and (.generation | type == "number" and . > 0)) |
    {name,uid,generation}
  ' <<<"$deployment_list") || fail "$description deployment identity is unavailable or ambiguous"
  deployment_name=$(jq -r '.name' <<<"$identity")
  kubectl -n "$namespace" rollout status "deployment/$deployment_name" --timeout=180s >/dev/null ||
    fail "$description deployment rollout is incomplete"
  kubectl -n "$namespace" get deployment "$deployment_name" -o json |
    jq -e --argjson expected "$identity" --arg ns "$namespace" --arg selector "$selector" '
    .metadata as $meta |
    ($meta | {name,uid,generation}) == $expected and
    $meta.namespace == $ns and $meta.deletionTimestamp == null and
    all($selector | split(",")[] | split("="); $meta.labels[.[0]] == .[1]) and
    (.spec.replicas // 0) > 0 and
    .status.replicas == .spec.replicas and
    (.status.terminatingReplicas // 0) == 0 and
    .status.observedGeneration == .metadata.generation and
    (.status.updatedReplicas // 0) == .spec.replicas and
    (.status.readyReplicas // 0) == .spec.replicas and
    (.status.availableReplicas // 0) == .spec.replicas
  ' >/dev/null || fail "$description deployment is not fully ready"
}

if [[ "$mode" == apply-controllers ]]; then
  kodex_helm_require_ready kodex-trust-manager cert-manager
  python3 "$script_directory/../../tools/install/ensure_namespace.py" --context "$expected_context" --namespace kodex-trust

  trust_chart=$(download_chart trust-manager)
  helm upgrade --install kodex-trust-manager "$trust_chart" \
    --namespace cert-manager --values "$script_directory/trust-manager-values.yaml" \
    --rollback-on-failure --wait --timeout 10m
fi

if [[ "$mode" == readback ]]; then
  kubectl get customresourcedefinition bundles.trust.cert-manager.io >/dev/null 2>&1 ||
    fail "required CRD is absent: bundles.trust.cert-manager.io"
  require_ready_deployment_by_selector cert-manager \
    'app.kubernetes.io/instance=kodex-trust-manager,app.kubernetes.io/name=trust-manager' \
    'trust-manager'
fi

printf 'Service infrastructure bootstrap completed: %s\n' "$mode"
