#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf 'Release build failed: %s\n' "$*" >&2
  exit 1
}

usage() {
  printf '%s\n' \
    "Usage: $0 --source-sha <40-hex> --output <release-lock.json>" \
    '  --registry-push <host[:port][/prefix]> --node-pull <host[:port][/prefix]>' \
    '  [--repository-prefix <path>] [--build-proxy <url> --build-no-proxy <list>]' \
    '  [--profile <web-only|web-with-mattermost>] [--build-run-id <digits>]' \
    '  [--parallelism <1..4>] [--build-recipe-source-sha <40-hex>] [--role-base-runtime-engine opencode]' \
    '  [--authority-build-directory <new-private-directory>]' >&2
}

source_sha=""
build_recipe_source_sha=""
build_recipe=null
authority_build_directory=""
output=""
registry_push=""
node_pull=""
repository_prefix="kodex"
build_proxy=""
build_no_proxy=""
build_run_id="${GITHUB_RUN_ID:-local}"
profile="web-only"
parallelism=2
role_base_runtime_engine=opencode

while (($# > 0)); do
  case "$1" in
    --role-base-runtime-engine) role_base_runtime_engine="${2:-}"; shift 2 ;;
    --source-sha) source_sha="${2:-}"; shift 2 ;;
    --build-recipe-source-sha) build_recipe_source_sha="${2:-}"; shift 2 ;;
    --authority-build-directory) authority_build_directory="${2:?authority build directory is required}"; shift 2 ;;
    --output) output="${2:-}"; shift 2 ;;
    --registry-push) registry_push="${2:-}"; shift 2 ;;
    --node-pull) node_pull="${2:-}"; shift 2 ;;
    --repository-prefix) repository_prefix="${2:-}"; shift 2 ;;
    --build-proxy) build_proxy="${2:-}"; shift 2 ;;
    --build-no-proxy) build_no_proxy="${2:-}"; shift 2 ;;
    --build-run-id) build_run_id="${2:-}"; shift 2 ;;
    --profile) profile="${2:-}"; shift 2 ;;
    --parallelism) parallelism="${2:-}"; shift 2 ;;
    --help) usage; exit 0 ;;
    *) usage; fail "unsupported argument: $1" ;;
  esac
done

[[ "$role_base_runtime_engine" == opencode ]] || fail 'unsupported role base runtime engine'
role_base_component=agent-runner

valid_registry_path() {
  [[ "$1" =~ ^[a-z0-9][a-z0-9.:-]*(/[a-z0-9][a-z0-9._/-]*)?$ ]] &&
    [[ "$1" != *://* && "$1" != *@* && "$1" != */ && "$1" != *//* ]]
}

[[ "$source_sha" =~ ^[a-f0-9]{40}$ ]] || fail 'source SHA must be exact lowercase 40-hex'
[[ "$profile" == "web-only" || "$profile" == "web-with-mattermost" ]] || fail 'release profile is invalid'
[[ -n "$output" ]] || fail 'output path is required'
[[ "$parallelism" =~ ^[1-4]$ ]] || fail 'parallelism must be between 1 and 4'
valid_registry_path "$registry_push" || fail 'registry push path is invalid'
valid_registry_path "$node_pull" || fail 'node pull path is invalid'
registry_push_host=${registry_push%%/*}
[[ "$registry_push_host" == *.* && ("$registry_push_host" != *:* || "$registry_push_host" == *:443) ]] ||
  fail 'registry push endpoint must use external HTTPS port 443'
[[ "$repository_prefix" =~ ^[a-z0-9][a-z0-9._/-]*$ && "$repository_prefix" != */ && "$repository_prefix" != *//* ]] ||
  fail 'repository prefix is invalid'
[[ "$build_run_id" == local || "$build_run_id" =~ ^[0-9]+$ ]] || fail 'build run ID is invalid'
if [[ -n "$authority_build_directory" ]]; then
  case "$node_pull:$repository_prefix" in
    registry.local.kodex:kodex|kodex-image-registry-pull.kodex-system.svc.cluster.local:kodex) ;;
    *) fail 'authority publisher requires a supported immutable pull registry and repository' ;;
  esac
  authority_build_parent=$(dirname -- "$authority_build_directory")
  authority_build_parent_resolved=$(realpath -e -- "$authority_build_parent") ||
    fail 'authority build output parent must exist'
  [[ "$authority_build_directory" == /* && "$authority_build_directory" != */ &&
     "$authority_build_directory" != *","* && "$authority_build_directory" != *$'\n'* &&
     "$authority_build_parent" == "$authority_build_parent_resolved" &&
     -d "$authority_build_parent" && ! -e "$authority_build_directory" && ! -L "$authority_build_directory" ]] ||
    fail 'authority build directory must be a new absolute path without symlinks'
  command -v python3 >/dev/null 2>&1 || fail 'python3 is required to verify the authority archive'
fi
if [[ -n "$build_proxy" || -n "$build_no_proxy" ]]; then
  [[ "$build_proxy" =~ ^https?://[^[:space:]]+$ && -n "$build_no_proxy" ]] ||
    fail 'build proxy and no-proxy must be configured together'
  [[ "${HTTPS_PROXY:-}" == "$build_proxy" && "${HTTP_PROXY:-}" == "$build_proxy" &&
     "${NO_PROXY:-}" == "$build_no_proxy" ]] ||
    fail 'build proxy environment does not match the explicit release configuration'
fi

for command_name in git go jq sha256sum tar; do
  command -v "$command_name" >/dev/null 2>&1 || fail "$command_name is required"
done

repository_root=$(git rev-parse --show-toplevel)
[[ "$(git -C "$repository_root" rev-parse HEAD)" == "$source_sha" ]] || fail 'HEAD does not match source SHA'
[[ -z "$(git -C "$repository_root" status --porcelain --untracked-files=no)" ]] ||
  fail 'tracked worktree changes are forbidden'
"$repository_root/scripts/tests/go-toolchain-contract-test.sh" >/dev/null ||
  fail 'Go toolchain and Docker build context contract failed'
manifest="$repository_root/tools/release/images.json"
jq -e '.schema_version == 2 and (.images | length > 0)' "$manifest" >/dev/null || fail 'image manifest is invalid'

buildctl_path=${BUILDCTL_PATH:-/var/run/kodex-tools/buildctl}
buildkit_host=${BUILDKIT_HOST:-unix:///var/run/buildkit/buildkitd.sock}
[[ -x "$buildctl_path" ]] || fail 'buildctl is not executable'
[[ "$buildkit_host" == unix:///* ]] || fail 'BuildKit must use a local Unix socket'

proxy_frontend_options=()
if [[ -n "$build_proxy" ]]; then
  proxy_frontend_options=(
    --opt "build-arg:HTTPS_PROXY=$build_proxy"
    --opt "build-arg:HTTP_PROXY=$build_proxy"
    --opt "build-arg:https_proxy=$build_proxy"
    --opt "build-arg:http_proxy=$build_proxy"
    --opt "build-arg:NO_PROXY=$build_no_proxy"
    --opt "build-arg:no_proxy=$build_no_proxy"
  )
fi

temporary_directory=$(mktemp -d)
authority_build_stage=""
build_pids=()
cleanup() {
  # Контекст нельзя удалять, пока дочерняя сборка продолжает его читать.
  if ((${#build_pids[@]} > 0)); then
    kill -- "${build_pids[@]}" 2>/dev/null || true
    for build_pid in "${build_pids[@]}"; do wait "$build_pid" 2>/dev/null || true; done
  fi
  rm -rf -- "$temporary_directory"
  if [[ -n "$authority_build_stage" ]]; then
    rm -rf -- "$authority_build_stage"
  fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
metadata_directory="$temporary_directory/metadata"
source_context="$temporary_directory/source"
mkdir -p "$metadata_directory" "$source_context"
git -C "$repository_root" archive "$source_sha" | tar -x -C "$source_context"
authority_source_context="$source_context"
if [[ -n "$authority_build_directory" ]]; then
  authority_build_stage=$(mktemp -d "$authority_build_parent/.kodex-authority-build.XXXXXXXX")
  authority_archive="$authority_build_stage/internal-rpc-authority.oci.tar"
  if [[ -n "$build_recipe_source_sha" ]]; then
    # Архив издателя строится из точного исходного контекста до подмены рецепта runner.
    authority_source_context="$temporary_directory/authority-source"
    mkdir "$authority_source_context"
    cp -a -- "$source_context/." "$authority_source_context/"
  fi
fi
if [[ -n "$build_recipe_source_sha" ]]; then
  release_tools_directory=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
  release_tools_root=$(git -C "$release_tools_directory" rev-parse --show-toplevel)
  build_recipe=$(python3 "$release_tools_directory/build-recipe.py" \
    --repository "$repository_root" --tooling-root "$release_tools_root" \
    --source-sha "$source_sha" --recipe-sha "$build_recipe_source_sha" --context "$source_context") ||
    fail 'explicit build recipe compatibility failed'
fi

admission_tools_component=image-admission-tools
admission_tools_destination="$registry_push/$repository_prefix/$admission_tools_component:$source_sha"
admission_tools_dockerfile=infra/admission-tools/Dockerfile
[[ -f "$source_context/$admission_tools_dockerfile" ]] || fail 'admission tools Dockerfile is missing'
"$buildctl_path" --addr "$buildkit_host" build \
  --frontend dockerfile.v0 \
  --local context="$source_context" \
  --local dockerfile="$source_context/$(dirname -- "$admission_tools_dockerfile")" \
  --opt filename="$(basename -- "$admission_tools_dockerfile")" \
  --opt platform=linux/amd64 \
  --opt "build-arg:SOURCE_SHA=$source_sha" \
  "${proxy_frontend_options[@]}" \
  --output "type=image,name=$admission_tools_destination,push=true" \
  --metadata-file "$metadata_directory/$admission_tools_component.json"
admission_tools_digest=$(jq -r '."containerimage.digest" // empty' \
  "$metadata_directory/$admission_tools_component.json")
[[ "$admission_tools_digest" =~ ^sha256:[a-f0-9]{64}$ && \
  "$admission_tools_digest" != sha256:0000000000000000000000000000000000000000000000000000000000000000 ]] ||
  fail 'BuildKit returned an invalid admission tools digest'
admission_tools_build_ref="$registry_push/$repository_prefix/$admission_tools_component@$admission_tools_digest"
admission_tools_pull_ref="$node_pull/$repository_prefix/$admission_tools_component@$admission_tools_digest"

wait_build_batch() {
  local failed=false build_pid
  for build_pid in "${build_pids[@]}"; do
    wait "$build_pid" || failed=true
  done
  build_pids=()
  [[ "$failed" == false ]] || fail 'component build failed'
}

build_component() {
  local component="$1" dockerfile="$2" target="$3" destination agent_runner_digest
  local component_context="$source_context"
  local -a target_options=() component_options=() output_options=()
  [[ "$component" =~ ^[a-z0-9-]+$ ]] || fail 'invalid component name'
  "$repository_root/tools/release/validate-image-dockerfile-path.sh" "$dockerfile" ||
    fail "invalid Dockerfile path for $component"
  [[ -f "$repository_root/$dockerfile" ]] || fail "Dockerfile is missing for $component"
  case "$component:$target" in
    role-image-builder:runtime|image-admission:admission-runtime|image-admission-controller:admission-controller-runtime|registry-pull-authorizer:registry-pull-runtime|email-bridge:runtime|email-bridge-migration:migration|integration-synthetic:synthetic|*:) ;;
    *) fail "unexpected Dockerfile target for $component" ;;
  esac

  destination="$registry_push/$repository_prefix/$component:$source_sha"
  if [[ "$component" == agent-runner ]]; then
    [[ -z "$target" ]] || target_options=(--target "$target")
    env -u BASH_ENV -u ENV \
      PATH="$repository_root/tools/release/shims:$PATH" \
      BUILDCTL_PATH="$buildctl_path" BUILDKIT_HOST="$buildkit_host" \
      KODEX_BUILDKIT_METADATA_FILE="$metadata_directory/$component.json" \
      KODEX_AGENT_RUNNER_DESTINATION="$destination" \
      KODEX_RELEASE_BUILD_PROXY="$build_proxy" \
      KODEX_RELEASE_BUILD_NO_PROXY="$build_no_proxy" \
      "$repository_root/scripts/build-agent-runner-image.sh" \
        --builder docker --context "$source_context" --dockerfile "$source_context/$dockerfile" \
        --tag "$destination" --network host "${target_options[@]}"
    return
  fi

  [[ -z "$target" ]] || target_options=(--opt "target=$target")
  if [[ "$component" == image-admission ]]; then
    component_options=(--opt "build-arg:ADMISSION_TOOLS_IMAGE=$admission_tools_build_ref")
  elif [[ "$component" == role-base-documents ]]; then
    agent_runner_digest=$(jq -r '."containerimage.digest" // empty' "$metadata_directory/$role_base_component.json")
    [[ "$agent_runner_digest" =~ ^sha256:[a-f0-9]{64}$ ]] || fail 'agent-runner digest is unavailable for role base'
    component_options=(--opt "build-arg:AGENT_RUNNER_IMAGE=$registry_push/$repository_prefix/$role_base_component@$agent_runner_digest")
  fi
  output_options=(--output "type=image,name=$destination,push=true")
  if [[ "$component" == internal-rpc-authority && -n "$authority_build_stage" ]]; then
    component_context="$authority_source_context"
    component_options+=(--opt platform=linux/amd64)
    # Оба экспортёра получают один граф и используют одинаковые OCI media types.
    output_options=(
      --output "type=image,name=$destination,push=true,oci-mediatypes=true"
      --output "type=oci,name=registry.local.kodex/kodex/$component:$source_sha,dest=$authority_archive,oci-mediatypes=true"
    )
  fi
  exec "$buildctl_path" --addr "$buildkit_host" build \
    --frontend dockerfile.v0 \
    --local context="$component_context" \
    --local dockerfile="$component_context/$(dirname -- "$dockerfile")" \
    --opt filename="$(basename -- "$dockerfile")" \
    --opt "build-arg:SOURCE_SHA=$source_sha" \
    --opt "build-arg:VERSION=$source_sha" \
    "${target_options[@]}" \
    "${component_options[@]}" \
    "${proxy_frontend_options[@]}" \
    "${output_options[@]}" \
    --metadata-file "$metadata_directory/$component.json"
}

while IFS=$'\t' read -r component dockerfile target; do
  if [[ "$component" == agent-runner ]]; then
    # Специализированная сборка runner владеет собственной цепочкой процессов.
    # Она не входит в параллельный пул обычных buildctl процессов.
    wait_build_batch
    (build_component "$component" "$dockerfile" "$target")
    continue
  fi
  # role-base потребляет exact digest runner, а не будущий mutable tag.
  [[ "$component" != role-base-documents ]] || wait_build_batch
  build_component "$component" "$dockerfile" "$target" &
  build_pids+=("$!")
  ((${#build_pids[@]} < parallelism)) || wait_build_batch
done < <(jq -r '.images[] | [.component, .dockerfile, (.target // "")] | @tsv' "$manifest")
wait_build_batch

role_image_input_result="$temporary_directory/role-image-input.json"
(
  cd -- "$repository_root/tools/release/role-image-input-publisher"
  GOWORK=off go run . \
    --repository "$registry_push/$repository_prefix/role-image-inputs" \
    --source-sha "$source_sha" >"$role_image_input_result"
)
role_image_input_manifest_digest=$(jq -er '.manifestDigest' "$role_image_input_result")
role_image_input_payload_sha256=$(jq -er '.payloadSha256' "$role_image_input_result")
role_image_input_source_sha256=$(jq -er '.sourceSha256' "$role_image_input_result")
[[ "$role_image_input_manifest_digest" =~ ^sha256:[a-f0-9]{64}$ ]] || fail 'role image input manifest digest is invalid'
[[ "$role_image_input_payload_sha256" =~ ^[a-f0-9]{64}$ ]] || fail 'role image input payload digest is invalid'
[[ "$role_image_input_source_sha256" =~ ^[a-f0-9]{64}$ ]] || fail 'role image input source digest is invalid'

images_json="$temporary_directory/images.json"
printf '[]' >"$images_json"
while IFS= read -r component; do
  digest=$(jq -r '."containerimage.digest" // empty' "$metadata_directory/$component.json")
  [[ "$digest" =~ ^sha256:[a-f0-9]{64}$ && "$digest" != sha256:0000000000000000000000000000000000000000000000000000000000000000 ]] ||
    fail "BuildKit returned an invalid digest for $component"
  jq --arg component "$component" \
    --arg repository "$repository_prefix/$component" \
    --arg digest "$digest" \
    --arg pull_ref "$node_pull/$repository_prefix/$component@$digest" \
    '. + [{component:$component,repository:$repository,digest:$digest,pull_ref:$pull_ref}]' \
    "$images_json" >"$images_json.next"
  mv "$images_json.next" "$images_json"
done < <(jq -r '.images[].component' "$manifest")

if [[ -n "$authority_build_stage" ]]; then
  authority_digest=$(jq -er '.[] | select(.component == "internal-rpc-authority") | .digest' "$images_json")
  authority_dockerfile=$(jq -er '.images[] | select(.component == "internal-rpc-authority") | .dockerfile' "$manifest")
  archive_sha256=$(sha256sum "$authority_archive" | cut -d ' ' -f 1)
  context_sha256=$(git -C "$repository_root" archive "$source_sha" | sha256sum | cut -d ' ' -f 1)
  chmod 0600 -- "$authority_archive"
  (umask 077; jq -n --arg source "$source_sha" --arg context "$context_sha256" --arg digest "$authority_digest" \
    --arg archive "$archive_sha256" --arg dockerfile "$authority_dockerfile" \
    '{schema:"kodex.stable-local-build/v1",component:"internal-rpc-authority",
      sourceSHA:$source,contextSHA256:$context,imageDigest:$digest,archiveSHA256:$archive,dockerfile:$dockerfile,
      target:"",admission:"NOT_RUN",publication:"NOT_RUN",nodePull:"NOT_RUN"}' >"$authority_build_stage/build.json")
  # Квитанция относится к тому же дайджесту, который попадёт в release lock.
  python3 "$repository_root/tools/dev/verify-platform-image-archive.py" --stable \
    "$authority_build_stage/build.json" "$authority_archive" "$authority_build_stage/verified.oci.tar" ||
    fail 'authority archive does not match the release image'
  chmod 0600 -- "$authority_build_stage/verified.oci.tar"
  mv -fT -- "$authority_build_stage/verified.oci.tar" "$authority_archive"
fi

schema_heads=$(python3 "$repository_root/tools/release/schema-heads.py" \
  --repository "$repository_root" --source-sha "$source_sha")
if [[ -n "$authority_build_stage" ]]; then
  mv -nT -- "$authority_build_stage" "$authority_build_directory"
  [[ ! -e "$authority_build_stage" ]] || fail 'authority build destination changed'
  authority_build_stage=""
  printf 'Authority build archive and receipt created: %s\n' "$authority_build_directory"
fi
jq -n \
  --argjson schema_heads "$schema_heads" \
  --argjson build_recipe "$build_recipe" \
  --arg role_base_runtime_engine "$role_base_runtime_engine" \
  --arg profile "$profile" \
  --arg source_sha "$source_sha" \
  --arg build_run_id "$build_run_id" \
  --arg registry_push "$registry_push" \
  --arg node_pull "$node_pull" \
  --arg repository_prefix "$repository_prefix" \
  --arg admission_tools_ref "$admission_tools_pull_ref" \
  --arg admission_tools_digest "$admission_tools_digest" \
  --arg role_input_repository "$repository_prefix/role-image-inputs" \
  --arg role_input_manifest_digest "$role_image_input_manifest_digest" \
  --arg role_input_payload_sha256 "$role_image_input_payload_sha256" \
  --arg role_input_source_sha256 "$role_image_input_source_sha256" \
  --arg role_input_pull_ref "$node_pull/$repository_prefix/role-image-inputs@$role_image_input_manifest_digest" \
  --slurpfile images "$images_json" \
  '{schema_version:2,profile:$profile,source_sha:$source_sha,build_run_id:$build_run_id,schema_heads:$schema_heads,
    registry:{push:$registry_push,node_pull:$node_pull,repository_prefix:$repository_prefix},
    external_images:[{component:"admission-tools",pull_ref:$admission_tools_ref,digest:$admission_tools_digest}],
    role_image_input:{repository:$role_input_repository,manifest_digest:$role_input_manifest_digest,
      payload_sha256:$role_input_payload_sha256,source_sha256:$role_input_source_sha256,pull_ref:$role_input_pull_ref},
    images:$images[0]} + (if $build_recipe == null then {} else {build_recipe:$build_recipe} end) +
    {role_base_runtime_engine:$role_base_runtime_engine}' | jq -S . >"$output"
printf 'Release lock created: %s\n' "$output"
