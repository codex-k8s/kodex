#!/usr/bin/env bash
set -euo pipefail
umask 022

fail() {
  printf 'Kodex remote disposable cluster contract test failed: %s\n' "$*" >&2
  exit 1
}

repository_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
temporary_directory=$(mktemp -d)
trap 'rm -rf -- "$temporary_directory"' EXIT
fake_bin="$temporary_directory/bin"
mkdir -p "$fake_bin"

cat >"$fake_bin/kubectl" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
case "$*" in
  'config current-context') printf 'default\n' ;;
  'get --raw=/readyz') printf 'ok\n' ;;
  "get namespace kube-system -o jsonpath={.metadata.uid}")
    printf '11111111-1111-1111-1111-111111111111'
    ;;
  'config view --minify --raw -o json')
    printf '%s\n' '{"clusters":[{"cluster":{"server":"https://127.0.0.1:6443","certificate-authority-data":"Zml4dHVyZS1jYQ=="}}]}'
    ;;
  '-n kodex-system get deployment/image-admission-controller -o json')
    jq -cn --arg name "${KODEX_TEST_POLICY_NAME:-kodex-image-admission-policy}" '{spec:{template:{spec:{containers:[{name:"image-admission-controller",env:[{name:"IMAGE_ADMISSION_CONTROLLER_POLICY_CONFIG_MAP",value:$name}]}]}}}}'
    ;;
  '-n kodex-system get configmap/kodex-image-admission-policy -o json'|'-n kodex-system get configmap/kodex-image-admission-policy-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa -o json')
    printf '%s\n' '{"immutable":true,"data":{"providerAppArmorProfile":"kodex-provider-runtime"}}'
    ;;
  '-n kodex-system get deployment/runtime-controller -o json')
    printf '%s\n' '{"spec":{"template":{"spec":{"containers":[{"name":"runtime-controller","env":[{"name":"RUNTIME_CONTROLLER_PROVIDER_APPARMOR_PROFILE","value":"kodex-provider-runtime"}]}]}}}}'
    ;;
  "-n kodex-runtime get pods -l runtime.kodex.dev/mode=warm -o json")
    printf '%s\n' '{"items":[{"metadata":{"name":"system-assistant-warm"},"status":{"phase":"Running","containerStatuses":[{"name":"provider-runtime","ready":true}]},"spec":{"containers":[{"name":"provider-runtime","securityContext":{"runAsUser":10002,"runAsGroup":10002,"allowPrivilegeEscalation":false,"capabilities":{"drop":["ALL"]},"seccompProfile":{"type":"Unconfined"},"appArmorProfile":{"type":"Localhost","localhostProfile":"kodex-provider-runtime"}}}]}}]}'
    ;;
  -n\ kodex-runtime\ exec\ system-assistant-warm\ -c\ provider-runtime\ --\ sh\ -c*)
    exit 0
    ;;
  delete\ *) printf '%s\n' "$*" >>"${KODEX_TEST_DELETE_LOG:?}" ;;
  'get namespace kodex-runtime'|'get namespace kodex-system'|'get namespace identity'|'get namespace kodex-trust')
    exit 1
    ;;
  *) printf 'unexpected kubectl call: %s\n' "$*" >&2; exit 1 ;;
esac
EOF
cat >"$fake_bin/sudo" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
[[ ${1:-} != -n ]] || shift
case "${1:-} ${2:-}" in
  'test -f') [[ -f "${KODEX_TEST_MARKER_FILE:?}" ]] ;;
  'test -L') exit 1 ;;
  'test -e') [[ -e "${KODEX_TEST_MARKER_FILE:?}" ]] ;;
  'stat -c') printf '0:0:600\n' ;;
  'cat --') cat "${KODEX_TEST_MARKER_FILE:?}" ;;
  'cat /etc/rancher/k3s/k3s.yaml') cat "${KODEX_TEST_KUBECONFIG_SOURCE:?}" ;;
  *)
    if [[ -x ${1:-} || ${1:-} == env ]]; then
      exec "$@"
    fi
    printf 'unexpected sudo call: %s\n' "$*" >&2
    exit 1
    ;;
esac
EOF
cat >"$fake_bin/id" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
case "${1:-}" in
  -nG) printf 'fixture docker\n' ;;
  *) /usr/bin/id "$@" ;;
esac
EOF
cat >"$fake_bin/docker" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
[[ "${1:-}" == info ]]
EOF
chmod +x "$fake_bin"/*

marker_file="$temporary_directory/cluster-identity.json"
kubeconfig="$temporary_directory/kubeconfig"
delete_log="$temporary_directory/delete.log"
ca_sha256=$(printf 'fixture-ca' | sha256sum | awk '{print $1}')
jq -n --arg ca_sha256 "$ca_sha256" '{version:1,
  clusterUID:"11111111-1111-1111-1111-111111111111",
  apiEndpoint:"https://127.0.0.1:6443",caSHA256:$ca_sha256}' >"$marker_file"
printf 'fixture\n' >"$kubeconfig"
: >"$delete_log"
export PATH="$fake_bin:$PATH"
export KODEX_TEST_MARKER_FILE="$marker_file"
export KODEX_TEST_KUBECONFIG_SOURCE="$kubeconfig"
export KODEX_TEST_DELETE_LOG="$delete_log"

if KODEX_DEV_TLS_MODE=public-acme "$repository_root/dev.sh" status \
  --kubeconfig "$kubeconfig" --context default \
  --state-directory "$temporary_directory/state" >/dev/null 2>&1; then
  fail 'public development accepted a command without marker and expected SHA'
fi

if "$repository_root/dev.sh" down --kubeconfig "$kubeconfig" --context default \
  --state-directory "$temporary_directory/state" \
  --cluster-marker /var/lib/kodex-dev/cluster-identity.json >/dev/null 2>&1; then
  fail 'down accepted a missing disposable confirmation'
fi
[[ ! -s "$delete_log" ]] || fail 'down mutated the cluster before confirmation'

KODEX_DEV_CONFIRM_DOWN=I_UNDERSTAND_THIS_REMOVES_KODEX_FROM_THE_BOUND_DISPOSABLE_CLUSTER \
  "$repository_root/dev.sh" down --kubeconfig "$kubeconfig" --context default \
    --state-directory "$temporary_directory/state" \
    --cluster-marker /var/lib/kodex-dev/cluster-identity.json >/dev/null
[[ -s "$delete_log" ]] || fail 'confirmed down did not execute deletion commands'

for mismatch in clusterUID apiEndpoint caSHA256; do
  : >"$delete_log"
  jq --arg mismatch "$mismatch" '
    if $mismatch == "clusterUID" then .clusterUID = "22222222-2222-2222-2222-222222222222"
    elif $mismatch == "apiEndpoint" then .apiEndpoint = "https://127.0.0.1:7443"
    else .caSHA256 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
    end
  ' "$marker_file" >"$marker_file.tmp"
  mv "$marker_file.tmp" "$marker_file"
  if KODEX_DEV_CONFIRM_DOWN=I_UNDERSTAND_THIS_REMOVES_KODEX_FROM_THE_BOUND_DISPOSABLE_CLUSTER \
    "$repository_root/dev.sh" down --kubeconfig "$kubeconfig" --context default \
      --state-directory "$temporary_directory/state" \
      --cluster-marker /var/lib/kodex-dev/cluster-identity.json >/dev/null 2>&1; then
    fail "down accepted a disposable cluster marker mismatch: $mismatch"
  fi
  [[ ! -s "$delete_log" ]] || fail "marker mismatch reached a deletion command: $mismatch"
  jq -n --arg ca_sha256 "$ca_sha256" '{version:1,
    clusterUID:"11111111-1111-1111-1111-111111111111",
    apiEndpoint:"https://127.0.0.1:6443",caSHA256:$ca_sha256}' >"$marker_file"
done

source_fixture="$temporary_directory/source-repository"
source_state="$temporary_directory/source-state"
mkdir -p "$source_fixture/tools/dev/lib"
cp "$repository_root/dev.sh" "$source_fixture/dev.sh"
cp "$repository_root/tools/dev/lib/cluster-identity.sh" "$source_fixture/tools/dev/lib/cluster-identity.sh"
cp "$repository_root/tools/dev/resolve-local-profile.sh" "$source_fixture/tools/dev/resolve-local-profile.sh"
for helper in configure-local-api-endpoint.sh bootstrap-cluster.sh deploy-local.sh \
  install-user-render-tools.sh install-user-material-tools.sh install-user-nss-tools.sh; do
  cat >"$source_fixture/tools/dev/$helper" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
exit 0
EOF
done
cp "$repository_root/tools/dev/prepare-local-credentials.sh" "$source_fixture/tools/dev/"
cp "$repository_root/tools/dev/local_credentials.py" "$source_fixture/tools/dev/"
cp "$repository_root/tools/dev/lib/local-credentials.sh" "$source_fixture/tools/dev/lib/"
chmod +x "$source_fixture/dev.sh" "$source_fixture/tools/dev"/*.sh
git -C "$source_fixture" init -q
git -C "$source_fixture" config user.name 'Kodex contract'
git -C "$source_fixture" config user.email 'contract@kodex.local'
git -C "$source_fixture" add .
git -C "$source_fixture" commit -qm 'fixture'
source_revision=$(git -C "$source_fixture" rev-parse HEAD)
source_digest=$(
  cd -- "$source_fixture"
  {
    printf 'BASE_TREE\0%s\0' "$(git rev-parse 'HEAD^{tree}')"
    git diff --no-ext-diff --binary HEAD --
  } | sha256sum | awk '{print $1}'
)
mkdir -p "$source_state"
cat >"$source_state/render.yaml" <<EOF
apiVersion: v1
kind: ConfigMap
metadata:
  name: kodex-dev-source-provenance
  namespace: kodex-system
data:
  sourceRevision: "$source_revision"
  sourceContentSHA256: "$source_digest"
  sourceDirty: "false"
EOF
"$source_fixture/dev.sh" status --kubeconfig "$kubeconfig" --context default \
  --state-directory "$source_state" --cluster-marker /var/lib/kodex-dev/cluster-identity.json \
  --expected-sha "$source_revision" >/dev/null
jq -e --arg revision "$source_revision" --arg digest "$source_digest" '
  .headSHA == $revision and .renderedSHA == $revision and
  .currentContentSHA256 == $digest and .renderedContentSHA256 == $digest and
  .renderedDirty == false and .dirty == false and
  .renderContentMatches == true and .liveWorkloadsMatch == true and
  .shaAttested == true
' "$source_state/source-provenance-status.json" >/dev/null ||
  fail 'clean source provenance was not attested'

printf '\n# hot reload\n' >>"$source_fixture/tools/dev/deploy-local.sh"
"$source_fixture/dev.sh" status --kubeconfig "$kubeconfig" --context default \
  --state-directory "$source_state" --cluster-marker /var/lib/kodex-dev/cluster-identity.json \
  --expected-sha "$source_revision" >/dev/null
jq -e --arg revision "$source_revision" --arg rendered_digest "$source_digest" '
  .headSHA == $revision and .renderedSHA == $revision and
  .renderedContentSHA256 == $rendered_digest and
  .currentContentSHA256 != $rendered_digest and .renderedDirty == false and .dirty == true and
  .renderContentMatches == false and .shaAttested == false
' "$source_state/source-provenance-status.json" >/dev/null ||
  fail 'dirty hot reload source was incorrectly attested as an exact SHA'

git -C "$source_fixture" add tools/dev/deploy-local.sh
git -C "$source_fixture" commit -qm 'stale fixture'
stale_revision=$(git -C "$source_fixture" rev-parse HEAD)
if "$source_fixture/dev.sh" status --kubeconfig "$kubeconfig" --context default \
  --state-directory "$source_state" --cluster-marker /var/lib/kodex-dev/cluster-identity.json \
  --expected-sha "$stale_revision" >/dev/null 2>&1; then
  fail 'status accepted a rendered revision from another HEAD'
fi

fixture_root="$temporary_directory/repository"
mkdir -p "$fixture_root/tools/dev/lib" "$fixture_root/tools/install" \
  "$fixture_root/infra/teleport"
cp "$repository_root/tools/dev/remote-dev.sh" "$fixture_root/tools/dev/remote-dev.sh"
cp "$repository_root/tools/dev/lib/cluster-identity.sh" "$fixture_root/tools/dev/lib/cluster-identity.sh"
cp "$repository_root/tools/dev/source-git-trust.mjs" "$fixture_root/tools/dev/source-git-trust.mjs"
cp "$repository_root/tools/dev/stale-playwright-processes.mjs" \
  "$fixture_root/tools/dev/stale-playwright-processes.mjs"
cp "$repository_root/tools/install/load-env.sh" "$fixture_root/tools/install/load-env.sh"
cat >"$fixture_root/tools/install/prepare-host.sh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >>"${KODEX_TEST_HOST_COMMAND_LOG:?}"
[[ "$*" == *'--mode readback'* ]]
[[ "$*" == *'--operator-user '* ]]
EOF
cat >"$fixture_root/infra/teleport/bootstrap-host.sh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >>"${KODEX_TEST_TELEPORT_HOST_COMMAND_LOG:?}"
[[ "$*" == *'--mode readback'* ]]
EOF
cat >"$fixture_root/infra/teleport/bootstrap.sh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >>"${KODEX_TEST_TELEPORT_ROUTE_COMMAND_LOG:?}"
[[ -f ${KUBECONFIG:?} ]]
case "$*" in
  *'--mode inventory'*)
    [[ "${KODEX_TEST_ROUTE_CONFLICT:-}" != true ]] || exit 78
    printf '%064d\n' 42 ;;
  *'--mode apply'*) [[ "$*" == *"--preserve-existing --reviewed-route-sha256 $(printf '%064d' 42)"* ]] ;;
  *'--mode readback'*) ;;
  *) exit 79 ;;
esac
EOF
cat >"$fixture_root/dev.sh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >"${KODEX_TEST_REMOTE_COMMAND_LOG:?}"
kubeconfig=""
while (($# > 0)); do
  case "$1" in
    --kubeconfig) kubeconfig=${2:?}; shift 2 ;;
    *) shift ;;
  esac
done
[[ -f "$kubeconfig" && "$(stat -c '%a' "$kubeconfig")" == 600 ]]
printf '%s\n' "$kubeconfig" >"${KODEX_TEST_TEMP_KUBECONFIG_LOG:?}"
EOF
chmod +x "$fixture_root/dev.sh" "$fixture_root/tools/dev/remote-dev.sh" \
  "$fixture_root/tools/install/load-env.sh" \
  "$fixture_root/tools/install/prepare-host.sh" \
  "$fixture_root/infra/teleport/bootstrap-host.sh" \
  "$fixture_root/infra/teleport/bootstrap.sh"
cp "$repository_root/tools/dev/reset-local.sh" "$fixture_root/tools/dev/reset-local.sh"
cat >"$fixture_root/tools/dev/runtime-secret-maintenance.sh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >"${KODEX_TEST_REMOTE_COMMAND_LOG:?}"
[[ -f ${KUBECONFIG:?} && "$(stat -c '%a' "$KUBECONFIG")" == 600 ]]
printf '%s\n' "$KUBECONFIG" >"${KODEX_TEST_TEMP_KUBECONFIG_LOG:?}"
EOF
git -C "$fixture_root" init -q
git -C "$fixture_root" config user.name 'Kodex contract'
git -C "$fixture_root" config user.email 'contract@kodex.local'
git -C "$fixture_root" add .
git -C "$fixture_root" commit -qm 'fixture'
git -C "$fixture_root" remote add origin https://github.com/codex-k8s/kodex.git
expected_sha=$(git -C "$fixture_root" rev-parse HEAD)

env_file="$temporary_directory/remote.env"
cat >"$env_file" <<EOF
KODEX_REMOTE_SERVER_PUBLIC_IP=192.0.2.10
KODEX_REMOTE_CONTROL_HOST=control.example.test
KODEX_REMOTE_OIDC_HOST=sso.example.test
KODEX_REMOTE_TELEPORT_HOST=teleport.example.test
KODEX_REMOTE_REGISTRY_HOST=registry.example.test
KODEX_REMOTE_PROMOTED_PULL_HOST=pull.example.test
KODEX_REMOTE_ACME_EMAIL=owner@example.test
KODEX_REMOTE_PUBLIC_TLS_ALLOWED_IPV4_ADDRESSES=192.0.2.10
KODEX_REMOTE_STATE_DIRECTORY=$temporary_directory/remote-state
KODEX_REMOTE_TELEPORT_GITHUB_CLIENT_ID=fixture-client
KODEX_REMOTE_TELEPORT_GITHUB_CLIENT_SECRET=fixture-secret
EOF
chmod 0600 "$env_file"
remote_command_log="$temporary_directory/remote-command.log"
temporary_kubeconfig_log="$temporary_directory/temporary-kubeconfig.log"
host_command_log="$temporary_directory/host-command.log"
teleport_host_command_log="$temporary_directory/teleport-host-command.log"
teleport_route_command_log="$temporary_directory/teleport-route-command.log"
export KODEX_TEST_REMOTE_COMMAND_LOG="$remote_command_log"
export KODEX_TEST_TEMP_KUBECONFIG_LOG="$temporary_kubeconfig_log"
export KODEX_TEST_HOST_COMMAND_LOG="$host_command_log"
export KODEX_TEST_TELEPORT_HOST_COMMAND_LOG="$teleport_host_command_log"
export KODEX_TEST_TELEPORT_ROUTE_COMMAND_LOG="$teleport_route_command_log"

env_symlink="$temporary_directory/remote-link.env"
ln -s "$env_file" "$env_symlink"
if "$fixture_root/tools/dev/remote-dev.sh" status --env-file "$env_symlink" \
  --expected-sha "$expected_sha" >/dev/null 2>&1; then
  fail 'remote command accepted a symlinked private env'
fi
chmod 0644 "$env_file"
if "$fixture_root/tools/dev/remote-dev.sh" status --env-file "$env_file" \
  --expected-sha "$expected_sha" >/dev/null 2>&1; then
  fail 'remote command accepted a group/world-readable private env'
fi
chmod 0600 "$env_file"
checkout_env="$fixture_root/.kodex-remote-env"
cp "$env_file" "$checkout_env"
chmod 0600 "$checkout_env"
if "$fixture_root/tools/dev/remote-dev.sh" status --env-file "$checkout_env" \
  --expected-sha "$expected_sha" >/dev/null 2>&1; then
  fail 'remote command accepted private env inside the source checkout'
fi
rm -f -- "$checkout_env"

jq -n --arg ca_sha256 "$ca_sha256" '{version:1,
  clusterUID:"11111111-1111-1111-1111-111111111111",
  apiEndpoint:"https://127.0.0.1:6443",caSHA256:$ca_sha256}' >"$marker_file"
for action in up teleport; do
  : >"$teleport_route_command_log"
  if KODEX_TEST_ROUTE_CONFLICT=true "$fixture_root/tools/dev/remote-dev.sh" "$action" \
    --env-file "$env_file" --expected-sha "$expected_sha" >/dev/null 2>&1; then
    fail 'remote command accepted a conflicting Teleport release'
  fi
  rg -Fq -- '--mode inventory' "$teleport_route_command_log" ||
    fail 'remote command did not inspect the existing Teleport route'
  [[ ! -s "$teleport_host_command_log" && ! -s "$remote_command_log" ]] ||
    fail 'remote command mutated the host or applications before checking the route'
done
: >"$teleport_route_command_log"
"$fixture_root/tools/dev/remote-dev.sh" up --env-file "$env_file" \
  --expected-sha "$expected_sha" >/dev/null
rg -F -- '--cluster-marker /var/lib/kodex-dev/cluster-identity.json' \
  "$remote_command_log" >/dev/null || fail 'remote command omitted the disposable marker'
rg -F -- "--expected-sha $expected_sha" "$remote_command_log" >/dev/null ||
  fail 'remote command omitted the expected SHA'
temporary_kubeconfig=$(<"$temporary_kubeconfig_log")
[[ ! -e "$temporary_kubeconfig" ]] || fail 'temporary kubeconfig survived the remote command'
rg -F -- '--mode readback' "$host_command_log" >/dev/null ||
  fail 'remote up omitted host hardening readback'
rg -F -- '--operator-user ' "$host_command_log" >/dev/null ||
  fail 'remote up omitted the exact SSH operator identity'
rg -F -- '--mode readback' "$teleport_host_command_log" >/dev/null ||
  fail 'remote up omitted host-owned Teleport readback'
rg -F -- '--mode apply' "$teleport_route_command_log" >/dev/null ||
  fail 'remote up omitted the in-cluster Teleport route apply'

application_env="$temporary_directory/application.env"
sed '/^KODEX_REMOTE_TELEPORT_/d' "$env_file" >"$application_env"
chmod 0600 "$application_env"
: >"$teleport_host_command_log"
: >"$teleport_route_command_log"
jq -n --arg root "$fixture_root" --arg revision "$expected_sha" '{
  version:1,profile:"component-revisions",components:[{sources:[{
    path:$root,revision:$revision,mountedPath:$root
  }]}]
}' >"$temporary_directory/components.json"
chmod 0600 "$temporary_directory/components.json"
for application_command in status smoke e2e acceptance; do
  KODEX_TEST_POLICY_NAME=kodex-image-admission-policy-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa \
    "$fixture_root/tools/dev/remote-dev.sh" "$application_command" --env-file "$application_env" \
      --expected-sha "$expected_sha" --component-manifest "$temporary_directory/components.json" >/dev/null
  rg -F -- "--component-manifest $temporary_directory/components.json" "$remote_command_log" >/dev/null ||
    fail 'remote application entrypoint lost the component manifest'
done
[[ ! -s "$teleport_host_command_log" && ! -s "$teleport_route_command_log" ]] ||
  fail 'application acceptance invoked deferred Teleport'
"$fixture_root/tools/dev/remote-dev.sh" status --env-file "$env_file" \
  --expected-sha "$expected_sha" --access-profile teleport >/dev/null
[[ -s "$teleport_host_command_log" && -s "$teleport_route_command_log" ]] ||
  fail 'explicit Teleport profile omitted readback'
if KODEX_TEST_POLICY_NAME=unrelated-policy "$fixture_root/tools/dev/remote-dev.sh" status \
  --env-file "$application_env" --expected-sha "$expected_sha" >/dev/null 2>&1; then
  fail 'provider readback accepted an unrelated policy name'
fi

for maintenance_mode in plan apply; do
  maintenance_args=(--plan-file "$temporary_directory/orphan.json")
  if [[ "$maintenance_mode" == plan ]]; then
    maintenance_args+=(--secret-name exact-metadata-target)
  fi
  "$fixture_root/tools/dev/remote-dev.sh" "orphan-$maintenance_mode" --env-file "$env_file" \
    --expected-sha "$expected_sha" "${maintenance_args[@]}" >/dev/null
  rg -F -- "--mode $maintenance_mode" "$remote_command_log" >/dev/null || fail 'maintenance mode was lost'
  rg -F -- "--expected-sha $expected_sha" "$remote_command_log" >/dev/null || fail 'maintenance source pin was lost'
  rg -F -- '--cluster-marker /var/lib/kodex-dev/cluster-identity.json' "$remote_command_log" >/dev/null || fail 'maintenance marker was lost'
  temporary_kubeconfig=$(<"$temporary_kubeconfig_log")
  [[ ! -e "$temporary_kubeconfig" ]] || fail 'maintenance kubeconfig survived'
done
"$fixture_root/tools/dev/remote-dev.sh" reset-local --env-file "$env_file" \
  --expected-sha "$expected_sha" --confirm DELETE-KODEX-LOCAL-DATA >/dev/null
rg -F -- '--mode reset' "$remote_command_log" >/dev/null || fail 'reset wrapper was bypassed'
temporary_kubeconfig=$(<"$temporary_kubeconfig_log")
[[ ! -e "$temporary_kubeconfig" ]] || fail 'reset kubeconfig survived'

printf '\n# dirty\n' >>"$fixture_root/dev.sh"
if "$fixture_root/tools/dev/remote-dev.sh" up --env-file "$env_file" \
  --expected-sha "$expected_sha" >/dev/null 2>&1; then
  fail 'initial remote deployment accepted a dirty checkout'
fi
if "$fixture_root/tools/dev/remote-dev.sh" status --env-file "$env_file" \
  --expected-sha "$expected_sha" >/dev/null 2>&1; then
  fail 'exact source trust accepted a dirty status harness'
fi
git -C "$fixture_root" checkout -q -- dev.sh

git -C "$fixture_root" remote set-url origin https://github.com/codex-k8s/kodex-old.git
if "$fixture_root/tools/dev/remote-dev.sh" status --env-file "$env_file" \
  --expected-sha "$expected_sha" >/dev/null 2>&1; then
  fail 'remote command accepted an unexpected origin URL'
fi
git -C "$fixture_root" remote set-url origin https://github.com/codex-k8s/kodex.git
if "$fixture_root/tools/dev/remote-dev.sh" status --env-file "$env_file" \
  --expected-sha 0000000000000000000000000000000000000000 >/dev/null 2>&1; then
  fail 'remote command accepted an unexpected HEAD'
fi

if rg -n 'KODEX_REMOTE_KUBECONFIG|k3s/k3s\.yaml.*kodex-dev-remote' \
  "$repository_root/tools/dev/remote-dev.sh" >/dev/null; then
  fail 'remote flow retains a permanent operator kubeconfig'
fi
# Сверяем строки исходного сценария с буквальными именами переменных.
# shellcheck disable=SC2016
for teleport_ownership_contract in \
  'infra/teleport/bootstrap-host.sh' \
  'infra/teleport/bootstrap.sh' \
  'sudo -n env KUBECONFIG="$kubeconfig"' \
  'teleport_backend_address=10.254.254.1'; do
  rg -Fq -- "$teleport_ownership_contract" "$repository_root/tools/dev/remote-dev.sh" ||
    fail "host-owned Teleport orchestration is absent: $teleport_ownership_contract"
done
# Сверяем строки исходного сценария с буквальными именами переменных.
# shellcheck disable=SC2016
for teleport_tls_contract in \
  'Environment=SSL_CERT_FILE=/var/lib/teleport/certs/trust-bundle.pem' \
  'SSL_CERT_FILE="$trust_bundle_file" tctl "$@"' \
  'cat "$system_ca_file" "$ca_certificate_file" >"$temporary_bundle"' \
  'openssl verify -CAfile "$trust_bundle_file" "$proxy_certificate_file"'; do
  rg -Fq -- "$teleport_tls_contract" "$repository_root/infra/teleport/bootstrap-host.sh" ||
    fail "host Teleport backend trust contract is absent: $teleport_tls_contract"
done
rg -Fq '(.proxy_service.public_addr | length) == 1' \
  "$repository_root/infra/teleport/bootstrap-host.sh" ||
  fail 'host Teleport public address readback does not reject additional addresses'
for teleport_kubeconfig_contract in \
  'install_teleport_kubeconfig' \
  '.clusters[0].name = strenv(KUBE_CLUSTER_NAME)' \
  '.contexts[0].name = strenv(KUBE_CLUSTER_NAME)' \
  '."current-context" = strenv(KUBE_CLUSTER_NAME)' \
  'readback_teleport_kubeconfig'; do
  rg -Fq -- "$teleport_kubeconfig_contract" "$repository_root/infra/teleport/bootstrap-host.sh" ||
    fail "host Teleport kubeconfig contract is absent: $teleport_kubeconfig_contract"
done
if rg -Fq '.kubernetes_service.kube_cluster_name' \
  "$repository_root/infra/teleport/bootstrap-host.sh"; then
  fail 'host Teleport combines mutually exclusive kubeconfig and cluster name fields'
fi

extract_teleport_function() {
  local function_name=$1
  awk -v signature="${function_name}() {" '
    $0 == signature { capture = 1 }
    capture { print }
    capture && /^}$/ { exit }
  ' "$repository_root/infra/teleport/bootstrap-host.sh"
}
teleport_fixture_directory=$temporary_directory/teleport
data_directory=$teleport_fixture_directory/data
kubeconfig=$teleport_fixture_directory/source-kubeconfig
teleport_kubeconfig=$data_directory/kubeconfig
# Переменную читает подключённая ниже функция рендера.
# shellcheck disable=SC2034
kube_cluster_name=kodex-dev
mkdir -p "$data_directory"
cat >"$kubeconfig" <<'EOF'
apiVersion: v1
kind: Config
clusters:
  - name: default
    cluster:
      server: https://127.0.0.1:6443
contexts:
  - name: default
    context:
      cluster: default
      user: default
current-context: default
users:
  - name: default
    user:
      token: fixture
EOF
# shellcheck disable=SC1090
source <(extract_teleport_function render_teleport_kubeconfig)
# shellcheck disable=SC1090
source <(extract_teleport_function install_teleport_kubeconfig)
install_teleport_kubeconfig
yq -e '
  .clusters[0].name == "kodex-dev" and
  .contexts[0].name == "kodex-dev" and
  .contexts[0].context.cluster == "kodex-dev" and
  .contexts[0].context.user == "default" and
  ."current-context" == "kodex-dev"
' "$teleport_kubeconfig" >/dev/null ||
  fail 'host Teleport kubeconfig normalization is not executable'
yq -e '.clusters[0].name == "default" and ."current-context" == "default"' \
  "$kubeconfig" >/dev/null || fail 'host Teleport mutated the root-owned source kubeconfig'

# Сверяем строки исходного сценария с буквальными именами переменных.
# shellcheck disable=SC2016
for marker_contract in \
  'create_cluster_marker' \
  'sudo -n install -m 0600 -o root -g root "$temporary_marker" "$cluster_marker"' \
  'verify_cluster_marker'; do
  rg -Fq -- "$marker_contract" "$repository_root/tools/dev/remote-dev.sh" ||
    fail "root-owned cluster marker contract is absent: $marker_contract"
done
rg -Fq '.stableDuringCommand = true' "$repository_root/dev.sh" ||
  fail 'E2E source evidence does not require a stable start and end fingerprint'

printf 'Kodex remote disposable cluster contract tests passed\n'
