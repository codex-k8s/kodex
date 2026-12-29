#!/usr/bin/env bash
set +x
set -euo pipefail
umask 077

fail() {
  printf 'Kodex local node registry configuration failed: %s\n' "$*" >&2
  exit 1
}

usage() {
  printf '%s\n' \
    'Usage: configure-local-node-registry.sh --mode apply|readback' \
    '  --context <exact-context> --material-directory <path>' \
    '  --promoted-pull-host <dns> [--bind-platform-registry]' >&2
}

# shellcheck source=lib/node-registry.sh
source "${BASH_SOURCE[0]%"${BASH_SOURCE[0]##*/}"}lib/node-registry.sh"
kodex_node_registry_parse "$@"
set --

case "$mode" in apply|readback) ;; *) fail 'mode is invalid' ;; esac
[[ -n "$context" && "$(kubectl config current-context)" == "$context" ]] ||
  fail 'Kubernetes context mismatch'
[[ "${context,,}" != *prod* && "${context,,}" != *production* ]] ||
  fail 'production context is forbidden'
[[ -d "$material_directory" && ! -L "$material_directory" ]] ||
  fail 'material directory is invalid'
[[ "$promoted_pull_host" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ &&
  "$promoted_pull_host" == *.* ]] || fail 'promoted pull host is invalid'
script_directory=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
if [[ "$context" == k3d-* ]]; then
  platform_registry_arguments=()
  [[ "$bind_platform_registry" != true ]] || platform_registry_arguments+=(--bind-platform-registry)
  exec "$script_directory/configure-k3d-node-registry.sh" --mode "$mode" \
    --context "$context" --material-directory "$material_directory" \
    --promoted-pull-host "$promoted_pull_host" "${platform_registry_arguments[@]}"
fi
for command_name in jq kubectl openssl sha256sum stat sudo systemctl yq; do
  command -v "$command_name" >/dev/null 2>&1 || fail "$command_name is required"
done

kodex_node_registry_read_material

temporary_directory=$(mktemp -d)
trap 'rm -rf -- "$temporary_directory"; unset username password' EXIT

printf '%s' "$username" >"$temporary_directory/username"
printf '%s' "$password" >"$temporary_directory/password"
unset username password

# shellcheck source=../install/node-registry-activation.sh
source "$script_directory/../install/node-registry-activation.sh"
registry_begin local "$mode" "$temporary_directory" "$ca_file" "$certificate_file" "$private_key_file" "$context"
existing_json_file="$temporary_directory/existing.json"
printf '{}\n' >"$existing_json_file"
if [[ "$registry_initial" != *\;absent\; ]]; then
  sudo -n yq -o=json "$registry_config" 2>/dev/null |
    jq -c 'if type == "object" then . else {} end' >"$existing_json_file"
fi
registry_select_tls "$existing_json_file" "$promoted_pull_host"
system_ca="$registry_generation/ca.crt"
system_certificate="$registry_generation/client.crt"
system_private_key="$registry_generation/client.key"
expected_json_file="$temporary_directory/expected.json"
kodex_node_registry_render
registry_activate

printf 'Kodex local node registry configuration completed: %s\n' "$mode"
