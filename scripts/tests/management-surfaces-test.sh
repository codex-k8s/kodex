#!/usr/bin/env bash
set -euo pipefail

fail() { printf 'Management surfaces test failed: %s\n' "$*" >&2; exit 1; }
repository_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
dev_entrypoint="$repository_root/dev.sh"
bootstrap="$repository_root/infra/management-surfaces/bootstrap.sh"
routes="$repository_root/infra/management-surfaces/routes.yaml"
values="$repository_root/infra/management-surfaces/oauth2-proxy-values.yaml"
lock="$repository_root/infra/management-surfaces/charts.lock.json"
identity="$repository_root/infra/identity/keycloak.yaml"
keycloak_bootstrap="$repository_root/tools/deploy/configure-keycloak.sh"
headlamp_values="$repository_root/infra/management-surfaces/headlamp-values.yaml"
monitoring_values="$repository_root/infra/management-surfaces/kube-prometheus-stack-values.yaml"
temporary_directory=$(mktemp -d)
trap 'rm -rf -- "$temporary_directory"' EXIT

download_chart() {
  local name=$1 chart repository version expected_sha directory archive
  chart=$(jq -er --arg name "$name" '.charts[] | select(.name == $name) | .chart' "$lock")
  repository=$(jq -er --arg name "$name" '.charts[] | select(.name == $name) | .repository' "$lock")
  version=$(jq -er --arg name "$name" '.charts[] | select(.name == $name) | .version' "$lock")
  expected_sha=$(jq -er --arg name "$name" '.charts[] | select(.name == $name) | .sha256' "$lock")
  directory="$temporary_directory/charts/$name"
  mkdir -p "$directory"
  helm pull "$chart" --repo "$repository" --version "$version" --destination "$directory" >/dev/null
  archive=$(find "$directory" -maxdepth 1 -type f -name '*.tgz' -print -quit)
  [[ -n "$archive" ]] || fail "chart archive is absent: $name"
  printf '%s  %s\n' "$expected_sha" "$archive" | sha256sum --check --status ||
    fail "chart digest mismatch: $name"
  printf '%s\n' "$archive"
}

validate_headlamp_render() {
  yq -o=json -I=0 '.' "$1" | jq -s -e '
    [.[] | select(.kind == "ClusterRoleBinding" and
      .metadata.name == "kodex-headlamp-admin")] as $bindings |
    ($bindings | length) == 1 and
    $bindings[0].roleRef == {
      apiGroup: "rbac.authorization.k8s.io",
      kind: "ClusterRole",
      name: "cluster-admin"
    } and
    $bindings[0].subjects == [{
      kind: "ServiceAccount",
      name: "kodex-headlamp",
      namespace: "platform-admin"
    }]
  ' >/dev/null
}

validate_grafana_render() {
  yq -o=json -I=0 '.' "$1" | jq -s -e '
    [.[] | select(
      (.kind == "Deployment" or .kind == "StatefulSet") and
      .metadata.namespace == "observability" and
      .metadata.name == "kodex-monitoring-grafana"
    )] as $workloads |
    ($workloads | length) == 1 and $workloads[0].kind == "StatefulSet"
  ' >/dev/null
}

bash -n "$bootstrap"
bash -n "$keycloak_bootstrap"
session_store_line=$(grep -n 'reconcile-local-proxy-session-store.mjs' "$dev_entrypoint" | cut -d: -f1)
surface_bootstrap_line=$(grep -n 'infra/management-surfaces/bootstrap.sh' "$dev_entrypoint" | cut -d: -f1)
[[ -n "$session_store_line" && -n "$surface_bootstrap_line" &&
  "$session_store_line" -lt "$surface_bootstrap_line" ]] ||
  fail 'local proxy session store is not reconciled before management surfaces'
(
  # shellcheck source=../../tools/install/load-env.sh
  source "$repository_root/tools/install/load-env.sh"
  kubectl() { printf 'secret/sh.helm.release.v1.oauth2-control-center.v3\n'; }
  helm() {
    case "$1" in
      status) printf '{"name":"oauth2-control-center","namespace":"kodex-system","version":3,"info":{"status":"pending-upgrade"}}\n' ;;
      history)
        printf '[{"revision":1,"status":"superseded"},{"revision":2,"status":"deployed"},{"revision":3,"status":"pending-upgrade"}]\n'
        ;;
      rollback) return 1 ;;
      *) return 1 ;;
    esac
  }
  [[ "$(kodex_helm_status oauth2-control-center kodex-system)" == pending-upgrade ]] || exit 1
  # Из исполняемого сценария нужна только функция, без запуска установки.
  # shellcheck source=/dev/null
  source <(sed -n '/^recover_interrupted_helm_release() {$/,/^}$/p' "$bootstrap")
  if reason=$(recover_interrupted_helm_release oauth2-control-center kodex-system 2>&1); then
    exit 1
  fi
  [[ "$reason" == *'proxy session backend requires explicit compatible recovery'* ]]
) || fail 'Control Center session-store release accepted an incompatible Helm rollback'
# Проверяем буквальные команды сценария до подстановки переменных.
# shellcheck disable=SC2016
routes_apply_line=$(grep -n 'kubectl apply --server-side --field-manager=kodex-management -f "$routes"' \
  "$bootstrap" | cut -d: -f1)
# shellcheck disable=SC2016
oauth2_upgrade_line=$(grep -n 'helm upgrade --install "oauth2-$surface"' "$bootstrap" | cut -d: -f1 | head -n 1)
[[ -n "$routes_apply_line" && -n "$oauth2_upgrade_line" &&
  "$routes_apply_line" -lt "$oauth2_upgrade_line" ]] ||
  fail 'OAuth2 routes and NetworkPolicy are not applied before proxy rollout'
rg -q -- '-s ssoSessionIdleTimeout=43200 -s ssoSessionMaxLifespan=43200' "$keycloak_bootstrap" ||
  fail 'realm SSO lifetime contract is absent'
rg -q -- '-s revokeRefreshToken=true -s refreshTokenMaxReuse=0' "$keycloak_bootstrap" ||
  fail 'realm refresh-token rotation contract is absent'
rg -q -- '\.revokeRefreshToken == true and \.refreshTokenMaxReuse == 0' "$keycloak_bootstrap" ||
  fail 'realm refresh-token rotation readback is absent'
rg -q -- '-s duplicateEmailsAllowed=false -s verifyEmail=false -s accessTokenLifespan=300' "$keycloak_bootstrap" ||
  fail 'realm access token lifetime is not fixed at 300 seconds'
rg -q '"access\.token\.lifespan":"3600"' "$keycloak_bootstrap" ||
  fail 'Control Center access token lifetime override is absent'
rg -q '\.attributes\."access\.token\.lifespan" == "3600"' "$keycloak_bootstrap" ||
  fail 'Control Center access token lifetime readback is absent'
jq -e '
  .schemaVersion == 1 and (.charts | length) == 3 and
  ([.charts[].name] | sort) == ["headlamp","kube-prometheus-stack","oauth2-proxy"] and
  all(.charts[]; (.sha256 | test("^[a-f0-9]{64}$")))
' "$lock" >/dev/null || fail 'management chart lock is invalid'
yq -e '
  .grafana."grafana.ini".analytics.reporting_enabled == false and
  .grafana."grafana.ini".analytics.check_for_updates == false and
  .grafana."grafana.ini".analytics.check_for_plugin_updates == false and
  .grafana."grafana.ini".analytics.feedback_links_enabled == false and
  .grafana."grafana.ini".security.disable_gravatar == true and
  .grafana."grafana.ini".news.news_feed_enabled == false and
  .grafana."grafana.ini".auth.signout_redirect_url ==
    "__KODEX_GRAFANA_SIGNOUT_REDIRECT_URL__"
' "$monitoring_values" >/dev/null || fail 'Grafana external telemetry and content are not disabled'

headlamp_chart=$(download_chart headlamp)
monitoring_chart=$(download_chart kube-prometheus-stack)
KODEX_TEST_MONITORING_CHART="$monitoring_chart" timeout 60s python3 -B \
  "$repository_root/infra/management-surfaces/test_scoped_monitoring.py"
oauth2_chart=$(download_chart oauth2-proxy)
headlamp_render="$temporary_directory/headlamp.yaml"
monitoring_render="$temporary_directory/monitoring.yaml"
rendered_monitoring_values="$temporary_directory/monitoring-values.yaml"
helm template kodex-headlamp "$headlamp_chart" --namespace platform-admin \
  --values "$headlamp_values" >"$headlamp_render"
grafana_signout_redirect='https://grafana.example.test/oauth2/sign_out?rd=https%3A%2F%2Fsso.example.test%2Frealms%2Fkodex%2Fprotocol%2Fopenid-connect%2Flogout%3Fid_token_hint%3D%7Bid_token%7D%26post_logout_redirect_uri%3Dhttps%253A%252F%252Fgrafana.example.test%252F'
GRAFANA_ORIGIN=https://grafana.example.test \
GRAFANA_SIGNOUT_REDIRECT_URL="$grafana_signout_redirect" yq '
  (.. | select(tag == "!!str")) |= (
    sub("__KODEX_GRAFANA_ORIGIN__"; strenv(GRAFANA_ORIGIN)) |
    sub("__KODEX_GRAFANA_SIGNOUT_REDIRECT_URL__"; strenv(GRAFANA_SIGNOUT_REDIRECT_URL))
  )
' "$monitoring_values" >"$rendered_monitoring_values"
helm template kodex-monitoring "$monitoring_chart" --namespace observability \
  --values "$rendered_monitoring_values" >"$monitoring_render"
validate_headlamp_render "$headlamp_render" || fail 'Headlamp exact binding render is invalid'
validate_grafana_render "$monitoring_render" || fail 'Grafana exact StatefulSet render is invalid'
GRAFANA_SIGNOUT_REDIRECT_URL="$grafana_signout_redirect" yq -e '
  .grafana."grafana.ini".auth.signout_redirect_url ==
    strenv(GRAFANA_SIGNOUT_REDIRECT_URL)
' "$rendered_monitoring_values" >/dev/null || fail 'Grafana logout chain render is invalid'

mkdir -p "$temporary_directory/bin"
cat >"$temporary_directory/bin/go" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
[[ "${1:-}" == run ]]
EOF
cat >"$temporary_directory/bin/helm" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" == template ]]; then
  release=${2:-}
  values=""
  while (($# > 0)); do
    case "$1" in
      --values) values=${2:-}; shift 2 ;;
      *) shift ;;
    esac
  done
  if [[ "$release" == oauth2-control-center ]]; then
    [[ -n "$values" && -f "$values" ]]
    "$FIXTURE_REAL_HELM" template "$release" "$FIXTURE_OAUTH2_CHART" --namespace kodex-system --values "$values" |
      yq -e '
        select(.kind == "Deployment" and .metadata.name == "oauth2-control-center") |
        .spec.template.spec.containers[] | select(.name == "oauth2-proxy") |
        ([.args[] | select(test("^--allowed-role="))] | sort | join("|")) ==
          "--allowed-role=kodex-login|--allowed-role=kodex-owner" and
        ([.args[] | select(test("^--allowed-group="))] | length) == 0
      ' >/dev/null
  elif [[ "$release" == oauth2-grafana ]]; then
    [[ -n "$values" && -f "$values" ]]
    yq -e '
      (.extraArgs | tag) == "!!seq" and
      ([.extraArgs[] | select(test("^--allowed-group="))] | sort | join("|")) ==
        "--allowed-group=kodex-admins|--allowed-group=kodex-developers|--allowed-group=kodex-monitoring|--allowed-group=kodex-owners" and
      ([.extraArgs[] | select(. == "--oidc-groups-claim=groups")] | length) == 1 and
      ([.extraArgs[] | select(. == "--whitelist-domain=grafana.example.test")] | length) == 1 and
      ([.extraArgs[] | select(. == "--whitelist-domain=sso.example.test")] | length) == 1 and
      ([.extraArgs[] | select(test("^--allowed-role="))] | length) == 0
    ' "$values" >/dev/null
  fi
  exit 0
fi
[[ "${1:-}" == pull ]]
chart=${2:-}
[[ -z "${FAKE_HELM_LOG:-}" ]] || printf 'pull %s\n' "$chart" >>"$FAKE_HELM_LOG"
destination=""
while (($# > 0)); do
  case "$1" in
    --destination) destination=${2:-}; shift 2 ;;
    *) shift ;;
  esac
done
case "$chart" in
  headlamp) source=${FIXTURE_HEADLAMP_CHART:?} ;;
  kube-prometheus-stack) source=${FIXTURE_MONITORING_CHART:?} ;;
  oauth2-proxy) source=${FIXTURE_OAUTH2_CHART:?} ;;
  *) exit 1 ;;
esac
[[ -n "$destination" ]]
cp -- "$source" "$destination/$(basename -- "$source")"
EOF
cat >"$temporary_directory/bin/kubectl" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
arguments=" $* "
if [[ "$arguments" == *' get secrets -l owner=helm,name='*' -o name ' ]]; then
  exit 0
fi
if [[ "$*" == 'config current-context' ]]; then
  printf 'fixture-context\n'
  exit 0
fi
if [[ "$arguments" == *' apply '* ]]; then
  manifest=""
  while (($# > 0)); do
    case "$1" in
      -f) manifest=${2:-}; shift 2 ;;
      *) shift ;;
    esac
  done
  if [[ -f "$manifest" ]] && grep -q 'oauth2-control-center-exact-paths' "$manifest"; then
    yq -e '
      select(.kind == "NetworkPolicy" and .metadata.name == "oauth2-control-center-exact-paths") |
      .spec.egress[].ports[] | select(.port == 8443 and (.port | tag) == "!!int")
    ' "$manifest" >/dev/null
    yq -e '
      select(.kind == "NetworkPolicy" and .metadata.name == "sso-oauth2-proxy-ingress") |
      .spec.ingress[].ports[] | select(.port == 8443 and (.port | tag) == "!!int")
    ' "$manifest" >/dev/null
  fi
  exit 0
fi
if [[ "$arguments" == *' get service sso -o json '* ]]; then
  printf '{"spec":{"clusterIP":"10.43.99.185","ports":[{"port":443}]}}\n'
  exit 0
fi
if [[ "$arguments" =~ \ rollout\ status\ deployment/(oauth2-control-center|oauth2-grafana|oauth2-headlamp|kodex-headlamp)\  ]]; then
  exit 0
fi
if [[ "$arguments" == *' get deployment oauth2-'*' -o json '* ]]; then
  if [[ "$arguments" == *' get deployment oauth2-grafana '* ]]; then
    role_flags='["--whitelist-domain=grafana.example.test","--whitelist-domain=sso.example.test","--oidc-groups-claim=groups","--allowed-group=kodex-admins","--allowed-group=kodex-owners","--allowed-group=kodex-monitoring","--allowed-group=kodex-developers"]'
    if [[ -n "${FAKE_GRAFANA_EXTRA:-}" ]]; then
      role_flags=$(jq -c --arg field "$FAKE_GRAFANA_EXTRA" '. + [$field]' <<<"$role_flags")
    fi
  elif [[ "$arguments" == *' get deployment oauth2-control-center '* ]]; then
    role_flags=${FAKE_CONTROL_CENTER_ROLE_FLAGS:-'["--allowed-role=kodex-login","--allowed-role=kodex-owner"]'}
  else
    role_flags=${FAKE_HEADLAMP_ROLE_FLAGS:-'["--allowed-role=admin"]'}
  fi
  printf '{"spec":{"template":{"spec":{"hostAliases":[{"ip":"10.43.99.185","hostnames":["sso.example.test"]}],"containers":[{"name":"oauth2-proxy","args":%s}]}}}}\n' "$role_flags"
  exit 0
fi
if [[ "$arguments" == *' get networkpolicy oauth2-'*'-exact-paths -o json '* ]]; then
  printf '%s\n' '{"spec":{"egress":[{"ports":[{"protocol":"UDP","port":53}]},{"ports":[{"protocol":"TCP","port":8443}],"to":[{"namespaceSelector":{"matchLabels":{"kubernetes.io/metadata.name":"identity"}},"podSelector":{"matchLabels":{"app.kubernetes.io/name":"sso","app.kubernetes.io/component":"identity-provider"}}}]}]}}'
  exit 0
fi
if [[ "$arguments" == *' get networkpolicy sso-oauth2-proxy-ingress -o json '* ]]; then
  printf '%s\n' '{"spec":{"podSelector":{"matchLabels":{"app.kubernetes.io/name":"sso","app.kubernetes.io/component":"identity-provider"}},"policyTypes":["Ingress"],"ingress":[{"from":[{"namespaceSelector":{"matchLabels":{"kubernetes.io/metadata.name":"kodex-system"}},"podSelector":{"matchLabels":{"app.kubernetes.io/instance":"oauth2-control-center"}}},{"namespaceSelector":{"matchLabels":{"kubernetes.io/metadata.name":"observability"}},"podSelector":{"matchLabels":{"app.kubernetes.io/instance":"oauth2-grafana"}}},{"namespaceSelector":{"matchLabels":{"kubernetes.io/metadata.name":"platform-admin"}},"podSelector":{"matchLabels":{"app.kubernetes.io/instance":"oauth2-headlamp"}}}],"ports":[{"protocol":"TCP","port":8443}]}]}}'
  exit 0
fi
if [[ "$arguments" == *' get clusterrolebinding kodex-headlamp-admin -o json '* ]]; then
  [[ "${FAKE_HEADLAMP_BINDING_NAME:?}" == kodex-headlamp-admin ]] || exit 1
  printf '{"metadata":{"name":"kodex-headlamp-admin"},"roleRef":{"apiGroup":"rbac.authorization.k8s.io","kind":"ClusterRole","name":"%s"},"subjects":[{"kind":"ServiceAccount","name":"kodex-headlamp","namespace":"platform-admin"}]}\n' \
    "${FAKE_HEADLAMP_BINDING_ROLE:?}"
  exit 0
fi
if [[ "$arguments" == *' rollout status statefulset/kodex-monitoring-grafana '* ]]; then
  [[ "${FAKE_GRAFANA_KIND:?}" == StatefulSet ]]
  exit
fi
if [[ "$arguments" == *' rollout status deployment/kodex-monitoring-grafana '* ]]; then
  [[ "${FAKE_GRAFANA_KIND:?}" == Deployment ]]
  exit
fi
if [[ "$arguments" == *' get prometheus -o json '* ||
  "$arguments" == *' get alertmanager -o json '* ]]; then
  printf '{"items":[{"status":{"availableReplicas":1}}]}\n'
  exit 0
fi
if [[ "$arguments" == *' get ingress kodex-grafana -o jsonpath='* ]]; then
  printf 'grafana.example.test'
  exit 0
fi
if [[ "$arguments" == *' get ingress kodex-headlamp -o jsonpath='* ]]; then
  printf 'headlamp.example.test'
  exit 0
fi
if [[ "$arguments" == *' get ingress kodex-grafana -o json '* ]]; then
  printf '{"metadata":{"annotations":{"traefik.ingress.kubernetes.io/router.middlewares":"observability-oauth2-grafana-chain@kubernetescrd"}}}\n'
  exit 0
fi
if [[ "$arguments" == *' get ingress kodex-headlamp -o json '* ]]; then
  printf '{"metadata":{"annotations":{"traefik.ingress.kubernetes.io/router.middlewares":"platform-admin-oauth2-headlamp-chain@kubernetescrd"}}}\n'
  exit 0
fi
if [[ "$arguments" == *' get ingress staff-control-center -o json '* ]]; then
  jq -cn --arg chain "${FAKE_CONTROL_CENTER_CHAIN:-kodex-system-oauth2-control-center-chain@kubernetescrd,kodex-system-staff-control-center-retry@kubernetescrd}" \
    '{metadata:{annotations:{"traefik.ingress.kubernetes.io/router.middlewares":$chain}}}'
  exit 0
fi
if [[ "$arguments" == *' get ingress staff-control-center-api -o json '* ]]; then
  jq -cn --arg service "${FAKE_API_SERVICE:-control-api-gateway}" --arg port "${FAKE_API_PORT:-https}" \
    '{metadata:{annotations:{"traefik.ingress.kubernetes.io/router.middlewares":"kodex-system-oauth2-control-center-auth@kubernetescrd","traefik.ingress.kubernetes.io/router.priority":"200"}},spec:{rules:[{http:{paths:[{path:"/api/v1",pathType:"Prefix",backend:{service:{name:$service,port:{name:$port}}}}]}}]}}'
  exit 0
fi
if [[ "$arguments" == *' get service staff-control-center -o json '* ]]; then
  printf '{"metadata":{"annotations":{"traefik.ingress.kubernetes.io/service.serverstransport":"kodex-system-staff-control-center@kubernetescrd"}}}\n'
  exit 0
fi
printf 'Unexpected kubectl fixture call: %s\n' "$*" >&2
exit 1
EOF
chmod 0700 "$temporary_directory/bin/go" "$temporary_directory/bin/helm" \
  "$temporary_directory/bin/kubectl"

readback_arguments=(
  --context fixture-context
  --mode readback
  --oidc-issuer https://sso.example.test/realms/kodex
  --oidc-connect-address sso.identity.svc.cluster.local:443
  --oidc-target-port 8443
  --control-center-host control.example.test
  --grafana-host grafana.example.test
  --headlamp-host headlamp.example.test
  --ingress-class traefik
  --cluster-issuer fixture-issuer
  --ingress-namespace kube-system
  --ingress-pod-name traefik
  --kubernetes-api-service-cidr 10.43.0.1/32
  --kubernetes-api-endpoint-cidrs 192.0.2.20/32
  --kubernetes-api-endpoint-ports 6443
)
run_readback() {
  local binding_name=$1 binding_role=$2 grafana_kind=$3
  PATH="$temporary_directory/bin:$PATH" \
    FIXTURE_HEADLAMP_CHART="$headlamp_chart" \
    FIXTURE_MONITORING_CHART="$monitoring_chart" \
    FIXTURE_OAUTH2_CHART="$oauth2_chart" \
    FAKE_HEADLAMP_BINDING_NAME="$binding_name" \
    FAKE_HEADLAMP_BINDING_ROLE="$binding_role" \
    FAKE_GRAFANA_KIND="$grafana_kind" \
    "$bootstrap" "${readback_arguments[@]}"
}
expect_readback_rejected() {
  local binding_name=$1 binding_role=$2 grafana_kind=$3 expected_error=$4 label=$5
  if run_readback "$binding_name" "$binding_role" "$grafana_kind" \
    >"$temporary_directory/$label.out" 2>"$temporary_directory/$label.err"; then
    fail "management readback accepted $label"
  fi
  if ! grep -Fq "$expected_error" "$temporary_directory/$label.err"; then
    cat "$temporary_directory/$label.err" >&2
    fail "management readback rejected $label for an unexpected reason"
  fi
}

if ! run_readback kodex-headlamp-admin cluster-admin StatefulSet \
  >"$temporary_directory/readback.out" 2>"$temporary_directory/readback.err"; then
  cat "$temporary_directory/readback.err" >&2
  fail 'management readback rejected the exact pinned chart resources'
fi
for invalid_roles in \
  '["--allowed-role=kodex-owner"]' \
  '["--allowed-role=kodex-login"]' \
  '["--allowed-role=kodex-owner","--allowed-role=kodex-login","--allowed-role=another"]' \
  '["--allowed-role=kodex-owner","--allowed-role=kodex-login","--allowed-group=another"]'; do
  FAKE_CONTROL_CENTER_ROLE_FLAGS="$invalid_roles" expect_readback_rejected \
    kodex-headlamp-admin cluster-admin StatefulSet \
    'Control Center OAuth2 Proxy role gate mismatch' invalid-control-center-roles
done
for extra in --allowed-group=other --allowed-role=other --oidc-groups-claim=other --whitelist-domain=other.example.test; do
  FAKE_GRAFANA_EXTRA="$extra" expect_readback_rejected \
    kodex-headlamp-admin cluster-admin StatefulSet 'OAuth2 Proxy group gate mismatch' invalid-grafana-permissions
done
for roles in '["--allowed-role=admin","--allowed-role=other"]' '["--allowed-role=admin","--allowed-group=other"]'; do
  FAKE_HEADLAMP_ROLE_FLAGS="$roles" expect_readback_rejected \
    kodex-headlamp-admin cluster-admin StatefulSet 'OAuth2 Proxy role gate mismatch' invalid-headlamp-permissions
done
# Portable release не добавляет retry hot-reload; обе закрытые цепочки сохраняют OAuth2.
FAKE_CONTROL_CENTER_CHAIN=kodex-system-oauth2-control-center-chain@kubernetescrd \
  run_readback kodex-headlamp-admin cluster-admin StatefulSet >/dev/null ||
  fail 'management readback rejected the portable release OAuth2 chain'
for invalid_chain in absent kodex-system-staff-control-center-retry@kubernetescrd \
  kodex-system-oauth2-control-center-chain@kubernetescrd,unknown@kubernetescrd; do
  FAKE_CONTROL_CENTER_CHAIN="$invalid_chain" expect_readback_rejected \
    kodex-headlamp-admin cluster-admin StatefulSet \
    'Control Center OAuth2 middleware is absent' invalid-control-center-chain
done
FAKE_API_SERVICE=staff-control-center run_readback kodex-headlamp-admin cluster-admin StatefulSet >/dev/null ||
  fail 'management readback rejected the portable API TLS route'
FAKE_API_SERVICE=unknown expect_readback_rejected kodex-headlamp-admin cluster-admin StatefulSet \
  'Control Center API must preserve application authorization responses' unknown-api-service
FAKE_API_PORT=http expect_readback_rejected kodex-headlamp-admin cluster-admin StatefulSet \
  'Control Center API must preserve application authorization responses' insecure-api-port
expect_readback_rejected kodex-headlamp cluster-admin StatefulSet \
  'Headlamp cluster-admin binding mismatch' wrong-binding-name
expect_readback_rejected kodex-headlamp-admin view StatefulSet \
  'Headlamp cluster-admin binding mismatch' wrong-binding-role
expect_readback_rejected kodex-headlamp-admin cluster-admin Deployment \
  'Grafana rollout failed' wrong-grafana-kind

headlamp_free_log="$temporary_directory/headlamp-free-helm.log"
FIXTURE_REAL_HELM=$(command -v helm) \
PATH="$temporary_directory/bin:$PATH" \
  FIXTURE_HEADLAMP_CHART="$headlamp_chart" \
  FIXTURE_MONITORING_CHART="$monitoring_chart" \
  FIXTURE_OAUTH2_CHART="$oauth2_chart" \
  FAKE_HELM_LOG="$headlamp_free_log" \
  "$bootstrap" "${readback_arguments[@]/readback/preflight}" \
    --management-surfaces control-center-grafana >/dev/null ||
  fail 'Headlamp-free management preflight failed'
grep -Fxq 'pull oauth2-proxy' "$headlamp_free_log" ||
  fail 'Headlamp-free profile omitted OAuth2 Proxy'
grep -Fxq 'pull kube-prometheus-stack' "$headlamp_free_log" ||
  fail 'Headlamp-free profile omitted monitoring'
if grep -Fxq 'pull headlamp' "$headlamp_free_log"; then
  fail 'Headlamp-free profile downloaded the Headlamp chart'
fi
rg -Fq 'management_surfaces=control-center-grafana' "$repository_root/dev.sh" ||
  fail 'local development does not default to the Headlamp-free profile'

for surface in control-center grafana headlamp; do
  rg -q "oauth2-$surface" "$bootstrap" || fail "OAuth2 surface is absent: $surface"
  MIDDLEWARE_NAME="oauth2-$surface-errors" yq -e '
    select(.kind == "Middleware" and .metadata.name == strenv(MIDDLEWARE_NAME)) |
    .spec.errors.statusRewrites."401" == 302
  ' "$routes" >/dev/null || fail "OAuth2 browser redirect is absent: $surface"
done
for surface in control-center grafana headlamp; do
  MIDDLEWARE_NAME="oauth2-$surface-auth" yq -o=json -I=0 '
    select(.kind == "Middleware" and .metadata.name == strenv(MIDDLEWARE_NAME)) |
    .spec.forwardAuth
  ' "$routes" | jq -e --arg cookie "_kodex_${surface//-/_}_oauth2" '
    .addAuthCookiesToResponse == [$cookie, $cookie + "_0", $cookie + "_1",
      $cookie + "_2", $cookie + "_3"] and
    .authResponseHeaders == ["X-Auth-Request-User", "X-Auth-Request-Email", "X-Auth-Request-Groups"]
  ' >/dev/null || fail "exact OAuth2 response cookie list is invalid: $surface"
done
for ingress in kodex-grafana kodex-headlamp; do
  INGRESS_NAME="$ingress" yq -e \
    'select(.kind == "Ingress" and .metadata.name == strenv(INGRESS_NAME))' "$routes" >/dev/null ||
    fail "management Ingress is absent: $ingress"
done
kubectl kustomize "$repository_root/deploy/k8s/profiles/web-only" | yq -e \
  'select(.kind == "Ingress" and .metadata.name == "staff-control-center")' >/dev/null ||
  fail 'Control Center Ingress is absent from the platform release'
kubectl kustomize "$repository_root/deploy/k8s/profiles/web-only" | yq -e '
  select(.kind == "Ingress" and .metadata.name == "staff-control-center-api") |
  .metadata.annotations["traefik.ingress.kubernetes.io/router.middlewares"] ==
    "kodex-system-oauth2-control-center-auth@kubernetescrd" and
  .metadata.annotations["traefik.ingress.kubernetes.io/router.priority"] == "200" and
  .spec.rules[0].http.paths[0].path == "/api/v1" and
  .spec.rules[0].http.paths[0].pathType == "Prefix"
' >/dev/null || fail 'Control Center API Ingress does not preserve application authorization responses'
kubectl kustomize "$repository_root/deploy/k8s/profiles/web-only" | yq -e '
  select(.kind == "Service" and .metadata.name == "staff-control-center") |
  .metadata.annotations["traefik.ingress.kubernetes.io/service.serverstransport"] ==
    "kodex-system-staff-control-center@kubernetescrd"
' >/dev/null || fail 'Control Center Service does not select its TLS ServersTransport'
if kubectl kustomize "$repository_root/deploy/k8s/profiles/web-only" | yq -e '
  select(.kind == "Ingress" and .metadata.name == "staff-control-center") |
  .metadata.annotations | has("traefik.ingress.kubernetes.io/service.serverstransport")
' >/dev/null 2>&1; then
  fail 'Control Center ServersTransport annotation is attached to Ingress instead of Service'
fi
yq -e '.extraArgs."allowed-role" == "__KODEX_ALLOWED_ROLE__"' "$values" >/dev/null ||
  fail 'OAuth2 Proxy role gate is absent'
for group in kodex-admins kodex-owners kodex-monitoring kodex-developers; do
  rg -Fq -- "--allowed-group=$group" "$bootstrap" ||
    fail "Grafana OAuth2 group gate is absent: $group"
done
rg -Fq -- '--oidc-groups-claim=groups' "$bootstrap" ||
  fail 'Grafana OAuth2 groups claim is absent'
rg -Fq -- '--provider-ca-file=/oidc-provider-ca/ca.crt' "$bootstrap" ||
  fail 'OAuth2 Proxy private OIDC CA is not wired'
rg -Fq -- '--use-system-trust-store=true' "$bootstrap" ||
  fail 'OAuth2 Proxy private OIDC CA replaces the system trust store'
rg -Fq -- '--oidc-ca-file "$oidc_ca_file"' "$repository_root/dev.sh" ||
  fail 'local development does not pass the OIDC CA to management surfaces'
yq -e '
  (.hostAliases | length) == 1 and
  .hostAliases[0].ip == "__KODEX_OIDC_CONNECT_IP__" and
  (.hostAliases[0].hostnames | length) == 1 and
  .hostAliases[0].hostnames[0] == "__KODEX_OIDC_HOST__"
' "$values" >/dev/null || fail 'OAuth2 Proxy internal OIDC host alias is absent'
for policy in \
  oauth2-control-center-exact-paths \
  oauth2-grafana-exact-paths \
  oauth2-headlamp-exact-paths; do
  POLICY_NAME="$policy" yq -e '
    select(.kind == "NetworkPolicy" and .metadata.name == strenv(POLICY_NAME)) |
    .spec.egress[] |
    select(
      (.ports | length) == 1 and
      .ports[0].protocol == "TCP" and
      .ports[0].port == "__KODEX_OIDC_TARGET_PORT__" and
      (.to | length) == 1 and
      .to[0].namespaceSelector.matchLabels["kubernetes.io/metadata.name"] == "identity" and
      .to[0].podSelector.matchLabels["app.kubernetes.io/name"] == "sso" and
      .to[0].podSelector.matchLabels["app.kubernetes.io/component"] == "identity-provider"
    )
  ' "$routes" >/dev/null || fail "OAuth2 Proxy exact Keycloak egress is absent: $policy"
done
POLICY_NAME=sso-oauth2-proxy-ingress yq -e '
  select(.kind == "NetworkPolicy" and .metadata.name == strenv(POLICY_NAME)) |
  (.spec.ingress[0].from | length) == 3 and
  .spec.ingress[0].ports[0].port == "__KODEX_OIDC_TARGET_PORT__"
' "$routes" >/dev/null || fail 'Keycloak exact OAuth2 Proxy ingress is absent'
yq -e '
  select(.kind == "Service" and .metadata.name == "sso") |
  .metadata.annotations["traefik.ingress.kubernetes.io/service.serverstransport"] ==
    "identity-sso-public@kubernetescrd"
' "$identity" >/dev/null || fail 'SSO Service does not select its TLS ServersTransport'
yq -e '
  select(.kind == "ServersTransport" and .metadata.name == "sso-public") |
  .spec.serverName == "__KODEX_OIDC_HOST__" and .spec.insecureSkipVerify == false
' "$identity" >/dev/null || fail 'SSO ServersTransport does not enforce exact TLS identity'
if rg -qi 'vault' "$repository_root/infra/management-surfaces"; then
  fail 'retired Vault management surface remains active'
fi
printf 'Management surfaces test completed\n'
