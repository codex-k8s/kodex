#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf 'Kodex local runner build failed: %s\n' "$*" >&2
  exit 1
}

usage() {
  printf 'Usage: %s --source-root <path> --state-directory <path> --context <context> [--build-only] [--serial-tools] [--image-profile local|full] [--cache-directory <private-path> --expected-manifest sha256:<digest>]\n' "$0" >&2
}

source_root=""
state_directory=""
context=""
build_only=false
serial_tools=false
image_profile=local
image_profile_supplied=false
cache_directory=""
expected_manifest=""
cache_directory_supplied=false
expected_manifest_supplied=false
while (($# > 0)); do
  case "$1" in
    --serial-tools) [[ "$serial_tools" == false ]] || fail 'serial-tools argument is duplicated'; serial_tools=true; shift ;;
    --build-only) [[ "$build_only" == false ]] || fail 'build-only argument is duplicated'; build_only=true; shift ;;
    --source-root) source_root=${2:-}; shift 2 ;;
    --state-directory) state_directory=${2:-}; shift 2 ;;
    --context) context=${2:-}; shift 2 ;;
    --cache-directory)
      [[ "$cache_directory_supplied" == false && $# -ge 2 && -n "${2:-}" ]] || fail 'cache directory argument is invalid'
      cache_directory=$2; cache_directory_supplied=true; shift 2 ;;
    --expected-manifest)
      [[ "$expected_manifest_supplied" == false && $# -ge 2 && "${2:-}" =~ ^sha256:[a-f0-9]{64}$ ]] || fail 'expected manifest argument is invalid'
      expected_manifest=$2; expected_manifest_supplied=true; shift 2 ;;
    --image-profile)
      [[ "$image_profile_supplied" == false ]] || fail 'image profile argument is duplicated'
      image_profile=${2:-}
      image_profile_supplied=true
      (($# >= 2)) || fail 'image profile is required'
      shift 2
      ;;
    --help) usage; exit 0 ;;
    *) usage; fail "unsupported argument: $1" ;;
  esac
done
[[ "$cache_directory_supplied" == "$expected_manifest_supplied" ]] || fail 'cache reuse requires an exact expected manifest'

case "$image_profile" in
  local) image_target=local-runtime ;;
  full) image_target=full-runtime ;;
  *) fail 'image profile is invalid' ;;
esac

if [[ "$serial_tools" == true ]]; then
  [[ "$image_profile" == full && "$cache_directory_supplied" == false ]] ||
    fail 'serial tools require a full build without archive reuse'
  [[ "$state_directory" != *[,\":]* && "$state_directory" != *$'\n'* && "$state_directory" != *$'\r'* ]] ||
    fail 'serial tools cache path is invalid'
fi

[[ "$source_root" == /* && -f "$source_root/services/jobs/agent-runner/Dockerfile" ]] ||
  fail 'source root is invalid'
[[ "$state_directory" == /* && "$state_directory" != / ]] || fail 'state directory is invalid'
[[ "$build_only" == true || -n "$context" ]] || fail 'exact context is required'
for command_name in docker jq sha256sum tar python3 git; do
  command -v "$command_name" >/dev/null 2>&1 || fail "$command_name is required"
done
docker buildx version >/dev/null 2>&1 || fail 'docker buildx is required'

builder=kodex-local-dev
verifier="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../release" && pwd)/runner-binary-provenance.py"
revision=$(git -C "$source_root" rev-parse HEAD)

private_directory() {
  [[ "$1" == /* && -d "$1" && ! -L "$1" && "$(realpath -e -- "$1")" == "$1" &&
    "$(stat -c '%u:%a' -- "$1")" == "$(id -u):700" ]] || fail 'cache reuse directory is unsafe'
}
reuse_archive_guard() {
  local mode size
  private_directory "$cache_directory"
  [[ -f "$archive" && ! -L "$archive" && "$(realpath -e -- "$archive")" == "$archive" &&
    "$(stat -c '%u:%h' -- "$archive")" == "$(id -u):1" ]] || fail 'cache reuse archive is unsafe or absent'
  mode=$(stat -c '%a' -- "$archive"); size=$(stat -c '%s' -- "$archive")
  # OCI может сохранять mode664 старого builder; private700 parent закрывает доступ.
  [[ $((8#$mode & 8#7002)) == 0 && $((8#$mode & 8#0400)) != 0 &&
    "$size" -gt 0 && "$size" -le 8589934592 ]] || fail 'cache reuse archive mode or size is invalid'
}
reuse_fingerprint() {
  stat -c '%d:%i:%u:%a' -- "$cache_directory"
  stat -c '%d:%i:%s:%y:%z:%u:%a:%h' -- "$archive"
}
if [[ "$cache_directory_supplied" == true ]]; then
  for command_name in realpath stat id; do
    command -v "$command_name" >/dev/null 2>&1 || fail 'cache reuse tool is absent'
  done
  private_directory "$cache_directory"
  private_directory "$state_directory"
  if [[ -e "$state_directory/agent-runner-image" || -L "$state_directory/agent-runner-image" ]]; then
    [[ -f "$state_directory/agent-runner-image" && ! -L "$state_directory/agent-runner-image" &&
      "$(stat -c '%u:%a:%h' -- "$state_directory/agent-runner-image")" == "$(id -u):600:1" ]] || fail 'existing runner pin is unsafe'
  fi
else
  cache_directory="$state_directory/cache"
  install -d -m 0700 "$cache_directory"
fi
input_digest=$(python3 -B "$verifier" input --source-root "$source_root" --revision "$revision" --image-profile "$image_profile")
[[ "$input_digest" =~ ^[a-f0-9]{64}$ ]] || fail 'runner input digest is invalid'

repository=registry.local.kodex/kodex/agent-runner
tag="$repository:local-$input_digest"
archive="$cache_directory/agent-runner-$input_digest.oci.tar"
if [[ "$cache_directory_supplied" == true ]]; then
  reuse_archive_guard
  archive_fingerprint=$(reuse_fingerprint)
fi
if [[ ! -s "$archive" ]]; then
  if [[ "$build_only" == true ]]; then
    docker buildx inspect "$builder" >/dev/null 2>&1 || fail 'existing local builder is required'
  else
    "$source_root/tools/dev/ensure-local-buildx-builder.sh" "$builder"
  fi
  next_archive="$archive.next"
  rm -f "$next_archive"
  # BuildKit получает только tracked inputs чистого worktree. Сохраняем mode,
  # входящий в provenance и COPY cache key; metadata Git и private files не входят.
  build_context=$(mktemp -d "$cache_directory/runner-source.XXXXXXXX")
  tool_cache=""
  cleanup_context() {
    rm -rf -- "$build_context"
    if [[ -n "$tool_cache" ]]; then rm -rf -- "$tool_cache"; fi
  }
  trap cleanup_context EXIT
  git -C "$source_root" ls-files -z -- services/jobs/agent-runner libs/go \
    | python3 -c '
import pathlib, sys
files = sys.stdin.buffer.read().split(b"\0")
entries = set()
for raw in filter(None, files):
    path = pathlib.PurePosixPath(raw.decode())
    if path.is_absolute() or ".." in path.parts:
        raise SystemExit("RUNNER_CONTEXT_PATH_INVALID")
    entries.add(str(path))
    entries.update(str(parent) for parent in path.parents if str(parent) != ".")
sys.stdout.buffer.write(b"".join(entry.encode() + b"\0" for entry in sorted(entries)))
' \
    | tar -C "$source_root" --null --no-recursion --files-from=- -cf - \
    | tar --same-permissions -x -C "$build_context"
  # Сам контекст находится внутри private cache0700; metadata его корня тоже
  # сохраняется для COPY checksum. Доступ снаружи закрывает родительский каталог.
  chmod --reference="$source_root" "$build_context"
  build_args=(--builder "$builder" --file "$build_context/services/jobs/agent-runner/Dockerfile"
    --label "kodex.dev/runner-image-profile=$image_profile" --platform linux/amd64 --provenance=false --sbom=false)
  cache_args=()
  if [[ "$serial_tools" == true ]]; then
    # Каталоги принадлежат только этой сборке. Промежуточные образы не публикуются.
    # Явный экспорт сохраняет оба результата даже при сборке мусора в BuildKit.
    private_directory "$cache_directory"
    tool_cache=$(mktemp -d "$cache_directory/runner-tools.XXXXXXXX")
    for stage in toolchain-build platform-cli-build; do
      target="$tool_cache/$stage"
      docker buildx build "${build_args[@]}" --target "$stage" \
        --output type=cacheonly --cache-to "type=local,dest=$target,mode=min" "$build_context"
      digest=$(jq -er '.manifests | select(length == 1) | .[0].digest' "$target/index.json") ||
        fail 'runner tools cache manifest is unavailable'
      [[ "$digest" =~ ^sha256:[a-f0-9]{64}$ ]] || fail 'runner tools cache manifest is invalid'
      cache_args+=(--cache-from "type=local,src=$target,digest=$digest")
    done
  fi
  docker buildx build "${build_args[@]}" "${cache_args[@]}" --target "$image_target" \
    --tag "$tag" \
    --output "type=oci,dest=$next_archive" \
    "$build_context"
  cleanup_context
  trap - EXIT
  [[ -s "$next_archive" ]] || fail 'runner OCI archive was not produced'
  mv "$next_archive" "$archive"
fi

manifest_digest=$(tar -xOf "$archive" index.json | jq -er '
  if (.manifests | length) != 1 then error("one image manifest is required")
  else .manifests[0].digest end
') || fail 'runner OCI manifest digest is unavailable'
[[ "$manifest_digest" =~ ^sha256:[a-f0-9]{64}$ ]] || fail 'runner OCI manifest digest is invalid'
[[ "$expected_manifest_supplied" == false || "$manifest_digest" == "$expected_manifest" ]] || fail 'runner OCI manifest differs from the expected manifest'
exact_reference="$repository@$manifest_digest"

# Проверка одинакова для нового OCI и cache hit; прежний output неизменяем.
provenance="$cache_directory/agent-runner-$input_digest-$revision.provenance.json"
provenance_phase=verify
if [[ "$cache_directory_supplied" == true ]]; then
  [[ -f "$provenance" && ! -L "$provenance" ]] || fail 'cache reuse exact source provenance is absent'
fi
if [[ -e "$provenance" || -L "$provenance" ]]; then provenance_phase=check; fi
python3 -B "$verifier" "$provenance_phase" --source-root "$source_root" \
  --revision "$revision" --archive "$archive" --expected-manifest "$manifest_digest" \
  --expected-input-digest "$input_digest" --image-profile "$image_profile" --repository "$repository" --output "$provenance"

if [[ "$cache_directory_supplied" == true ]]; then
  reuse_archive_guard
  [[ "$(reuse_fingerprint)" == "$archive_fingerprint" ]] || fail 'cache reuse archive changed during verification'
fi

# Подготовка immutable OCI проходит те же provenance guards, но не меняет кластер
# и не публикует installed pin. Доставка остаётся отдельным проверяемым действием.
if [[ "$build_only" == true ]]; then
  printf '{"status":"PASS","phase":"LOCAL_OCI_BUILD_ONLY","sourceSHA":"%s","imageDigest":"%s","imageProfile":"%s"}\n' "$revision" "$manifest_digest" "$image_profile"
  exit 0
fi

"$source_root/tools/dev/import-local-image.sh" --context "$context" --archive "$archive" \
  --repository "$repository" --tag "$tag" --exact-reference "$exact_reference" >/dev/null

if [[ "$cache_directory_supplied" == true ]]; then
  reuse_archive_guard
  private_directory "$state_directory"
  [[ "$(reuse_fingerprint)" == "$archive_fingerprint" ]] || fail 'cache reuse archive changed during import'
fi

# Публикуем только координаты проверенного OCI. При частичной записи
# render отбрасывает несовпадающий digest, не подставляя нынешний Dockerfile.
recipe_sha=$(git --no-replace-objects -C "$source_root" cat-file blob "$revision:services/jobs/agent-runner/Dockerfile" | sha256sum | awk '{print $1}')
recipe_pin=$(mktemp "$state_directory/.agent-runner-source.XXXXXXXX")
printf '{"imageDigest":"%s","sourceRevision":"%s","target":"%s","dockerfileSha256":"%s"}\n' \
  "$manifest_digest" "$revision" "$image_target" "$recipe_sha" >"$recipe_pin"
mv -T -- "$recipe_pin" "$state_directory/agent-runner-source.json"
printf '%s\n' "$exact_reference" >"$state_directory/agent-runner-image"
chmod 0600 "$state_directory/agent-runner-image"
printf 'Kodex local runner image ready: %s\n' "$exact_reference"
