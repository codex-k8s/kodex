#!/bin/sh
set -eu

fail() {
  printf 'Release artifact materializer failed: %s\n' "$*" >&2
  exit 1
}

for command_name in base64 jq regctl sleep; do
  command -v "$command_name" >/dev/null 2>&1 || fail "$command_name is unavailable"
done

case "${RELEASE_SOURCE_REGISTRY:-}" in
  *://*|*/*|*@*|*' '*) fail 'release source registry is invalid' ;;
esac
release_source_hostname=${RELEASE_SOURCE_REGISTRY%:443}
case "$release_source_hostname" in
  *.*) ;;
  *) fail 'release source registry is invalid' ;;
esac
case "$RELEASE_SOURCE_REGISTRY" in
  "$release_source_hostname"|"$release_source_hostname:443") ;;
  *) fail 'release source registry must use HTTPS port 443' ;;
esac

destination_registry=kodex-image-registry-promotion.kodex-system.svc.cluster.local:5003
work=/work/registry
mkdir -p "$work/docker"
umask 077
export REGCTL_CONFIG="$work/regctl.json"
export DOCKER_CONFIG="$work/docker"
trap 'rm -f -- "$REGCTL_CONFIG" "$REGCTL_CONFIG.next" "$DOCKER_CONFIG/config.json"' EXIT
source_config=/identity/source/config.json
destination_config=/identity/destination/config.json

credential() {
  config_file=$1
  registry=$2
  encoded=$(jq -ers --arg registry "$registry" '
    if length == 1 then .[0] else error("invalid registry credential") end |
    . as $root |
    ($root.credsStore // "") == "" and (($root.credHelpers // {}) | length) == 0 and
    ($root.auths | length) == 1 and ($root.auths[$registry].auth | type == "string") |
    if . then $root.auths[$registry].auth else error("invalid registry credential") end
  ' "$config_file" 2>/dev/null) || fail 'registry credential is invalid'
  decoded=$(printf '%s' "$encoded" | base64 -d 2>/dev/null) || fail 'registry credential is invalid'
  case "$decoded" in
    *:*) ;;
    *) fail 'registry credential is invalid' ;;
  esac
  username=${decoded%%:*}
  password=${decoded#*:}
  test -n "$username" && test -n "$password" || fail 'registry credential is empty'
}

# Пустой auths явно выбирает анонимное чтение только из источника.
source_anonymous=false
if jq -es 'length == 1 and (.[0] | type == "object" and keys == ["auths"] and .auths == {})' \
  "$source_config" >/dev/null 2>&1; then
  source_anonymous=true
else
  credential "$source_config" "$RELEASE_SOURCE_REGISTRY"
fi
credential "$destination_config" "$destination_registry"
jq -es '
  {auths: (reduce .[] as $config ({}; . + $config.auths))}
' "$source_config" "$destination_config" >"$DOCKER_CONFIG/config.json" ||
  fail 'merge registry credentials'
jq -e --arg source "$RELEASE_SOURCE_REGISTRY" --arg destination "$destination_registry" \
  --argjson anonymous "$source_anonymous" '
  (.auths | keys | sort) == (if $anonymous then [$destination] else ([$source, $destination] | sort) end)
' "$DOCKER_CONFIG/config.json" >/dev/null || fail 'merged registry credential scope is invalid'

if [ "$source_anonymous" = true ]; then
  # Анонимный токен GHCR выдаётся на конкретный репозиторий. Проверяем
  # доступ при чтении закреплённого образа, с обычной проверкой TLS.
  regctl registry set "$RELEASE_SOURCE_REGISTRY" --tls enabled --skip-check >/dev/null
else
  regctl registry set "$RELEASE_SOURCE_REGISTRY" --tls enabled >/dev/null
fi
# regctl принимает PEM как значения флагов, а не пути. Не передаём private key
# через argv: дополняем изолированный config напрямую из bounded mount.
jq --arg registry "$destination_registry" \
  --rawfile ca /identity/destination/ca.pem \
  --rawfile certificate /identity/destination/tls.crt \
  --rawfile key /identity/destination/tls.key '
    .hosts[$registry] = {
      hostname: $registry,
      tls: "enabled",
      regcert: $ca,
      clientCert: $certificate,
      clientKey: $key,
      reqConcurrent: 3
    }
  ' "$REGCTL_CONFIG" >"$REGCTL_CONFIG.next" || fail 'configure destination registry trust'
mv "$REGCTL_CONFIG.next" "$REGCTL_CONFIG"

copy_exact() {
  source_ref=$1
  destination_repository=$2
  expected_digest=$3
  case "$source_ref" in
    "$RELEASE_SOURCE_REGISTRY"/*@"$expected_digest") ;;
    *) fail 'release source reference is outside the exact lock' ;;
  esac
  case "$expected_digest" in
    sha256:????????????????????????????????????????????????????????????????) ;;
    *) fail 'release source digest is invalid' ;;
  esac
  destination_tag="$destination_registry/$destination_repository:release-${RELEASE_SOURCE_SHA}"
  regctl image copy "$source_ref" "$destination_tag" >/dev/null || fail 'copy exact release artifact'
  actual_digest=""
  readback_attempt=1
  while [ "$readback_attempt" -le 6 ]; do
    if actual_digest=$(regctl image digest "$destination_tag"); then
      break
    fi
    [ "$readback_attempt" -lt 6 ] || fail 'read back release artifact'
    readback_attempt=$((readback_attempt + 1))
    sleep 5
  done
  test "$actual_digest" = "$expected_digest" || fail 'release artifact digest mismatch'
}

copy_exact "$CONTROL_PLANE_SOURCE_REF" kodex/control-plane "$CONTROL_PLANE_DIGEST"
copy_exact "$DOCKERFILE_SOURCE_REF" kodex/dockerfile "$DOCKERFILE_DIGEST"
case "${AGENT_RUNNER_DESTINATION_REPOSITORY:-kodex/agent-runner}" in
  kodex/agent-runner) ;;
  *) fail 'agent runner destination repository is invalid' ;;
esac
copy_exact "$AGENT_RUNNER_SOURCE_REF" "${AGENT_RUNNER_DESTINATION_REPOSITORY:-kodex/agent-runner}" "$AGENT_RUNNER_DIGEST"
copy_exact "$ROLE_BASE_DOCUMENTS_SOURCE_REF" kodex/role-base-documents "$ROLE_BASE_DOCUMENTS_DIGEST"
copy_exact "$ROLE_IMAGE_INPUT_SOURCE_REF" kodex/role-image-inputs "$ROLE_IMAGE_INPUT_MANIFEST_DIGEST"

printf 'Release artifact materialization completed\n'
