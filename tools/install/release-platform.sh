#!/usr/bin/env bash
set -euo pipefail
unset GH_TOKEN GITHUB_TOKEN KODEX_GITHUB_OWNER_PAT KODEX_GITHUB_ARC_TOKEN
unset -v "${!GIT_@}"
export GH_HOST=github.com

fail() {
  printf 'Kodex release orchestration failed: %s\n' "$*" >&2
  exit 1
}

usage() {
  printf 'Usage: %s --context <exact-context> --owner-pat-file <path> --workflow-sha-file <path> [--expected-workflow-sha <sha>] [--profile web-only] [--public-tls-mode deferred|enabled]\n' \
    "$0" >&2
}

context=""
owner_pat_file=""
workflow_sha_file=""
expected_workflow_sha=""
profile=web-only
public_tls_mode=enabled
model_provider_configuration=""
model_provider_default_model=""
while (($# > 0)); do
  case "$1" in
    --context) context="${2:-}"; shift 2 ;;
    --owner-pat-file) owner_pat_file="${2:-}"; shift 2 ;;
    --expected-workflow-sha)
      [[ -z "$expected_workflow_sha" && "${2:-}" =~ ^[a-f0-9]{40}$ ]] || fail 'invalid workflow SHA'
      expected_workflow_sha=$2; shift 2 ;;
    --workflow-sha-file) workflow_sha_file="${2:-}"; shift 2 ;;
    --model-provider-configuration) model_provider_configuration="${2:-}"; shift 2 ;;
    --model-provider-default-model) model_provider_default_model="${2:-}"; shift 2 ;;
    --profile) profile="${2:-}"; shift 2 ;;
    --public-tls-mode) public_tls_mode="${2:-}"; shift 2 ;;
    --help) usage; exit 0 ;;
    *) usage; fail "unsupported argument: $1" ;;
  esac
done

[[ -n "$context" ]] || fail 'exact Kubernetes context is required'
[[ "$profile" == web-only ]] || fail 'profile is invalid'
[[ "$public_tls_mode" == deferred || "$public_tls_mode" == enabled ]] ||
  fail 'public TLS mode is invalid'
[[ -f "$owner_pat_file" && -s "$owner_pat_file" && ! -L "$owner_pat_file" ]] ||
  fail 'owner PAT file is invalid'
[[ -f "$workflow_sha_file" && ! -L "$workflow_sha_file" ]] ||
  fail 'workflow SHA file is invalid'
owner_pat_mode=$(stat -c '%a' "$owner_pat_file")
(((8#$owner_pat_mode & 0077) == 0)) || fail 'owner PAT file permissions are too broad'
workflow_sha_mode=$(stat -c '%a' "$workflow_sha_file")
(((8#$workflow_sha_mode & 0077) == 0)) || fail 'workflow SHA file permissions are too broad'
for command_name in gh git jq kubectl sha256sum; do
  command -v "$command_name" >/dev/null 2>&1 || fail "$command_name is required"
done
[[ "$(kubectl config current-context)" == "$context" ]] || fail 'current Kubernetes context mismatch'

repository=codex-k8s/kodex
repository_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
# shellcheck source=tools/install/load-env.sh
source "$repository_root/tools/install/load-env.sh"
source_sha=$(kodex_workflow_revision "$repository_root" "$expected_workflow_sha") ||
  fail 'workflow checkout mismatch'
[[ -z "$expected_workflow_sha" || "$source_sha" == "$(<"$workflow_sha_file")" ]] ||
  fail 'workflow SHA file differs from the expected revision'

verify_release_revision() {
  kodex_workflow_revision "$repository_root" "$source_sha" >/dev/null &&
    [[ "$source_sha" == "$(<"$workflow_sha_file")" ]] || fail 'workflow checkout mismatch'
}
GH_TOKEN=$(<"$owner_pat_file")
kodex_workflow_main "$source_sha" || fail 'GitHub main revision unavailable or changed'
temporary_directory=$(mktemp -d)
trap 'rm -rf -- "$temporary_directory"' EXIT

owner_actor_id=$(GH_TOKEN="$GH_TOKEN" gh api user --jq '.id | tostring')
[[ "$owner_actor_id" =~ ^[1-9][0-9]*$ ]] || fail 'owner actor identity is invalid'
if [[ -z "$expected_workflow_sha" ]]; then
  workflow_sha_temporary=$(mktemp "$(dirname -- "$workflow_sha_file")/.workflow-sha.XXXXXX")
  printf '%s' "$source_sha" >"$workflow_sha_temporary"
  chmod 0600 "$workflow_sha_temporary"
  mv -- "$workflow_sha_temporary" "$workflow_sha_file"
fi
owner_actor_id_file="$temporary_directory/owner-actor-id"
printf '%s' "$owner_actor_id" >"$owner_actor_id_file"
chmod 0600 "$owner_actor_id_file"
for policy_mode in apply readback; do
  verify_release_revision
  kodex_workflow_main "$source_sha" || fail 'GitHub main revision unavailable or changed'
  GH_TOKEN="$GH_TOKEN" "$repository_root/infra/github/bootstrap-actions-policy.sh" \
    --mode "$policy_mode" --workflow-sha-file "$workflow_sha_file" \
    --build-owner-actor-id-file "$owner_actor_id_file" \
    --deploy-owner-actor-id-file "$owner_actor_id_file"
done

authorize_runner_gate() {
  local namespace=$1 expected_job=$2 expected_workflow=$3 gate_json resource_version
  local hook_sha mounted_sha pod deadline patch current_data pods observed
  verify_release_revision
  kodex_workflow_main "$source_sha" || fail 'GitHub main revision unavailable or changed'
  gate_json=$(kubectl --context "$context" -n "$namespace" \
    get configmap kodex-runner-owner-gate -o json)
  resource_version=$(jq -er '.metadata.resourceVersion | select(test("^[1-9][0-9]*$"))' \
    <<<"$gate_json") || fail "runner owner gate resourceVersion is invalid: $namespace"
  jq -e \
    --arg owner_actor_id "$owner_actor_id" \
    --arg expected_job "$expected_job" \
    --arg expected_workflow "$expected_workflow" '
      def exact_line($actual; $expected):
        $actual == $expected or $actual == ($expected + "\n");
      .data["expected-owner-actor-id"] == $owner_actor_id and
      exact_line(.data["expected-job"]; $expected_job) and
      exact_line(.data["expected-workflow-ref"]; $expected_workflow) and
      (.data["expected-workflow-sha"] | test("^[a-f0-9]{40}$")) and
      (.data["job-started.sh"] | type == "string" and length > 0)
    ' <<<"$gate_json" >/dev/null || fail "runner owner gate contract mismatch: $namespace"
  hook_sha=$(jq -j '.data["job-started.sh"]' <<<"$gate_json" | sha256sum | awk '{print $1}')
  [[ "$hook_sha" == "$(sha256sum "$repository_root/infra/arc/job-started-owner-gate.sh" | awk '{print $1}')" ]] ||
    fail "runner owner gate hook mismatch: $namespace"
  current_data=$(jq -c '.data' <<<"$gate_json")
  patch=$(jq -cn \
    --arg resource_version "$resource_version" \
    --argjson current_data "$current_data" \
    --arg source_sha "$source_sha" '[
      {op:"test",path:"/metadata/resourceVersion",value:$resource_version},
      {op:"test",path:"/data/expected-owner-actor-id",value:$current_data["expected-owner-actor-id"]},
      {op:"test",path:"/data/expected-job",value:$current_data["expected-job"]},
      {op:"test",path:"/data/expected-workflow-ref",value:$current_data["expected-workflow-ref"]},
      {op:"replace",path:"/data/expected-workflow-sha",value:$source_sha}
    ]')
  kubectl --context "$context" -n "$namespace" patch configmap kodex-runner-owner-gate \
    --type=json --patch "$patch" >/dev/null || fail "update runner owner gate: $namespace"
  kubectl --context "$context" -n "$namespace" get configmap kodex-runner-owner-gate -o json |
    jq -e --arg source_sha "$source_sha" \
      '.data["expected-workflow-sha"] == $source_sha' >/dev/null ||
    fail "runner owner gate readback mismatch: $namespace"

  deadline=$((SECONDS + 180))
  pods=$(kubectl --context "$context" -n "$namespace" get pods -o json | jq -er '
    .items | select(type == "array") |
    map(select(any(.spec.volumes[]?; .configMap.name == "kodex-runner-owner-gate")) | .metadata.name) |
    select(all(.[]; type == "string" and length > 0)) | join("\n")
  ') || fail "runner owner gate pod list is unavailable: $namespace"
  while IFS= read -r pod; do
    [[ -n "$pod" ]] || continue
    mounted_sha=""
    while true; do
      observed=$(kubectl --context "$context" -n "$namespace" get pod "$pod" --ignore-not-found -o name) ||
        fail "runner owner gate pod lookup failed: $namespace/$pod"
      [[ -n "$observed" ]] || break
      [[ "$observed" == "pod/$pod" ]] || fail "runner owner gate pod mismatch: $namespace/$pod"
      ((SECONDS < deadline)) || fail "runner owner gate projection did not refresh: $namespace/$pod"
      if mounted_sha=$(kubectl --context "$context" -n "$namespace" exec "$pod" -c runner -- \
        cat /var/run/kodex-owner-gate/expected-workflow-sha 2>/dev/null) &&
        [[ "$mounted_sha" == "$source_sha" ]]; then
        break
      fi
      sleep 2
    done
  done <<<"$pods"
}

authorize_runner_gate kodex-ci build \
  'codex-k8s/kodex/.github/workflows/build-release.yml@refs/heads/main'
authorize_runner_gate kodex-ci-deploy render \
  'codex-k8s/kodex/.github/workflows/deploy-production.yml@refs/heads/main'

find_run() {
  local workflow=$1 title=$2 started_at=$3 deadline=$((SECONDS + 180)) run_id
  while ((SECONDS < deadline)); do
    run_id=$(GH_TOKEN="$GH_TOKEN" gh run list --repo "$repository" --workflow "$workflow" \
      --event workflow_dispatch --limit 30 \
      --json databaseId,displayTitle,headSha,createdAt | jq -r \
      --arg title "$title" --arg sha "$source_sha" --arg started_at "$started_at" '
        [.[] | select(.displayTitle == $title and .headSha == $sha and
          .createdAt >= $started_at)] | sort_by(.databaseId) | reverse | .[0].databaseId // empty
      ')
    if [[ "$run_id" =~ ^[1-9][0-9]*$ ]]; then
      printf '%s' "$run_id"
      return
    fi
    sleep 2
  done
  fail "GitHub Actions run was not registered: $workflow"
}

build_title="Build Kodex $source_sha"
verify_release_revision
kodex_workflow_main "$source_sha" || fail 'GitHub main revision unavailable or changed'
build_started_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)
GH_TOKEN="$GH_TOKEN" gh workflow run build-release.yml --repo "$repository" --ref main \
  -f "source_sha=$source_sha"
build_run_id=$(find_run build-release.yml "$build_title" "$build_started_at")
GH_TOKEN="$GH_TOKEN" gh run watch "$build_run_id" --repo "$repository" --exit-status --interval 10 ||
  fail "release build failed: $build_run_id"
GH_TOKEN="$GH_TOKEN" gh run download "$build_run_id" --repo "$repository" \
  --name "release-lock-$source_sha" --dir "$temporary_directory/release-lock"
release_lock="$temporary_directory/release-lock/release-lock.json"
release_lock_sha_file="$temporary_directory/release-lock/release-lock.sha256"
[[ -s "$release_lock" && -s "$release_lock_sha_file" ]] || fail 'release lock artifact is incomplete'
release_lock_sha256=$(<"$release_lock_sha_file")
[[ "$release_lock_sha256" =~ ^[a-f0-9]{64}$ ]] || fail 'release lock SHA-256 is invalid'
[[ "$(sha256sum "$release_lock" | awk '{print $1}')" == "$release_lock_sha256" ]] ||
  fail 'release lock digest mismatch'

render_title="Render Kodex $source_sha from $build_run_id"
verify_release_revision
kodex_workflow_main "$source_sha" || fail 'GitHub main revision unavailable or changed'
render_started_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)
GH_TOKEN="$GH_TOKEN" gh workflow run deploy-production.yml --repo "$repository" --ref main \
  -f "source_sha=$source_sha" -f "build_run_id=$build_run_id" \
  -f "release_lock_sha256=$release_lock_sha256"
render_run_id=$(find_run deploy-production.yml "$render_title" "$render_started_at")
GH_TOKEN="$GH_TOKEN" gh run watch "$render_run_id" --repo "$repository" --exit-status --interval 10 ||
  fail "release render failed: $render_run_id"
GH_TOKEN="$GH_TOKEN" gh run download "$render_run_id" --repo "$repository" \
  --name "$profile-render-$source_sha" --dir "$temporary_directory/render"
render_file="$temporary_directory/render/release.yaml"
render_sha_file="$temporary_directory/render/release.sha256"
[[ -s "$render_file" && -s "$render_sha_file" ]] || fail 'release render artifact is incomplete'
[[ "$(sha256sum "$render_file" | awk '{print $1}')" == "$(<"$render_sha_file")" ]] ||
  fail 'release render digest mismatch'

# Public CI sees only the synthetic release render; deployment-specific routing stays in this local overlay.
# Public CI получает лишь synthetic release render; deployment-specific routing остаётся в local overlay.
if [[ -n "$model_provider_configuration" ]]; then
  env -u GH_TOKEN python3 -B "$repository_root/tools/install/model-provider.py" render --configuration "$model_provider_configuration" \
    --render "$render_file" --default-model "$model_provider_default_model" >/dev/null || fail 'local model provider overlay rejected'
  sha256sum "$render_file" | awk '{print $1}' >"$render_sha_file"
elif [[ -n "$model_provider_default_model" ]]; then
  fail 'model provider default requires configuration'
fi

verify_release_revision
if [[ "$public_tls_mode" == deferred ]]; then
  "$repository_root/tools/install/deploy-platform.sh" --context "$context" \
    --mode defer-public-tls --render "$render_file" --public-tls-mode deferred
fi
"$repository_root/tools/install/deploy-platform.sh" --context "$context" \
  --mode prepare-preflight --render "$render_file" --public-tls-mode "$public_tls_mode"
"$repository_root/tools/install/deploy-platform.sh" --context "$context" \
  --mode preflight --render "$render_file" --public-tls-mode "$public_tls_mode"
verify_release_revision
"$repository_root/tools/install/deploy-platform.sh" --context "$context" \
  --mode apply --render "$render_file" --public-tls-mode "$public_tls_mode"
"$repository_root/tools/install/deploy-platform.sh" --context "$context" \
  --mode readback --render "$render_file" --public-tls-mode "$public_tls_mode"
printf 'Kodex exact release completed: source_sha=%s build_run_id=%s render_run_id=%s\n' \
  "$source_sha" "$build_run_id" "$render_run_id"
