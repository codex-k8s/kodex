#!/usr/bin/env bash
set -euo pipefail
umask 077
export PYTHONDONTWRITEBYTECODE=1

fail() {
  printf 'Deploy platform preflight test failed: %s\n' "$*" >&2
  exit 1
}

repository_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
temporary_directory=$(mktemp -d)
trap 'rm -rf -- "$temporary_directory"' EXIT
fake_bin="$temporary_directory/bin"
kubectl_log="$temporary_directory/kubectl.log"
error_log="$temporary_directory/error.log"
require_rejection() {
  grep -Fq -- "$1" "$error_log" || fail "expected rejection was not observed: $1"
}
render_file="$temporary_directory/release.yaml"
mkdir -p "$fake_bin"

cat >"$render_file" <<'YAML'
apiVersion: v1
kind: Namespace
metadata:
  name: kodex-system
---
apiVersion: v1
kind: Namespace
metadata:
  name: kodex-runtime
---
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: examples.policy.kodex.dev
spec:
  group: policy.kodex.dev
  names:
    kind: Example
    plural: examples
  scope: Namespaced
  versions:
    - name: v1alpha1
      served: true
      storage: true
      schema:
        openAPIV3Schema:
          type: object
---
apiVersion: policy.kodex.dev/v1alpha1
kind: Example
metadata:
  name: excluded-custom-resource
  namespace: kodex-system
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: known-resource
  namespace: kodex-system
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: immutable-resource
  namespace: kodex-system
immutable: true
data:
  marker: exact
---
apiVersion: batch/v1
kind: Job
metadata:
  name: recreated-job
  namespace: kodex-system
spec:
  template:
    spec:
      restartPolicy: Never
      containers:
        - name: task
          image: registry.example.com/task@sha256:1111111111111111111111111111111111111111111111111111111111111111
---
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: staff-control-center-public
  namespace: kodex-system
  labels:
    app.kubernetes.io/part-of: kodex
    kodex.dev/owner-intent: "true"
spec:
  secretName: staff-control-center-public-tls
  dnsNames:
    - control.example.com
    - control-recovery.example.com
  issuerRef:
    name: letsencrypt-production
    kind: ClusterIssuer
---
apiVersion: supplychain.kodex.dev/v1alpha1
kind: ImageAdmissionPolicyParameters
metadata:
  name: kodex-image-admission-policy
  namespace: kodex-system
spec:
  revision: exact
---
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicyBinding
metadata:
  name: kodex-image-admission-controller-jobs
  labels:
    app.kubernetes.io/part-of: kodex
    kodex.dev/environment: production
    kodex.dev/profile: web-only
spec:
  policyName: kodex-image-admission-controller-jobs
  validationActions: [Deny]
  paramRef:
    name: kodex-image-admission-policy
    namespace: kodex-system
    parameterNotFoundAction: Deny
  matchResources:
    namespaceSelector:
      matchLabels:
        kubernetes.io/metadata.name: kodex-system
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: secret-broker
  namespace: kodex-system
spec:
  selector:
    matchLabels: {app: secret-broker}
  template:
    metadata:
      labels: {app: secret-broker}
    spec:
      containers:
        - name: secret-broker
          image: registry.example.com/broker@sha256:1111111111111111111111111111111111111111111111111111111111111111
YAML

# Без дополнительного профиля SSH нужен настоящий потребитель без его проекций.
# Обычный ClamAV с общим томом берём из профильной проверки. Для допуска
# установщиком используем тестовый домен без маркера незавершённой подстановки.
python3 -B - "$repository_root/tools/install" "$render_file" <<'PYTHON'
import sys
from pathlib import Path
import yaml

sys.path.insert(0, sys.argv[1])
from test_clamav_profile import fixture

path = Path(sys.argv[2])
resources = list(yaml.safe_load_all(path.read_bytes()))
for resource in fixture():
    if resource["metadata"]["name"] == "unrelated-data":
        continue
    if resource["kind"] == "Deployment":
        for container in resource["spec"]["template"]["spec"]["containers"]:
            container["image"] = container["image"].replace("registry.example.invalid/", "registry.example.com/")
    resources.append(resource)
for resource in resources:
    resource["metadata"].setdefault("labels", {})["app.kubernetes.io/part-of"] = "kodex"
    if resource["kind"] in {"Deployment", "Job", "CronJob"}:
        job = resource["spec"]["jobTemplate"] if resource["kind"] == "CronJob" else resource
        for obj in (resource, job, job["spec"]["template"]):
            obj.setdefault("metadata", {}).setdefault("labels", {})["kodex.dev/profile"] = "web-only"
path.write_text(yaml.safe_dump_all(resources, sort_keys=False))
job = next(obj for obj in resources if obj["kind"] == "Job")
job["spec"]["template"]["metadata"]["labels"]["kodex.dev/profile"] = "web-with-mattermost"
path.with_name("retired.yaml").write_text(yaml.safe_dump_all(resources, sort_keys=False))
for kind, version in (("List", "v1"), ("JobList", "batch/v1")):
    grouped = {"apiVersion": version, "kind": kind, "items": [job]}
    path.with_name(kind + ".yaml").write_text(
        yaml.safe_dump_all([grouped if obj is job else obj for obj in resources], sort_keys=False))
PYTHON

cat >"$fake_bin/kubectl" <<'BASH'
#!/bin/bash
set -euo pipefail

{
  printf 'mode=%s args=' "${KODEX_DEPLOY_PUBLIC_TLS_MODE:-unset}"
  printf '%q ' "$@"
  printf '\n'
} >>"$KUBECTL_LOG"

# Список обязательных проекций проверяется по имени, без значений.
if [[ " $* " == *' get secret '* ]]; then
  exit 0
fi

if [[ " $* " == *" config current-context " ]]; then
  printf 'kodex-test\n'
  exit 0
fi
# Модель API публикует только известные группы. Новый Example появится
# после регистрации CRD и не должен попасть в текущий серверный dry-run.
if [[ " $* " == *' get --raw '* ]]; then
  case "${!#}" in
    /apis)
      jq -cn '{"groups":[("apps/v1","batch/v1","apiextensions.k8s.io/v1","cert-manager.io/v1",
        "supplychain.kodex.dev/v1alpha1","admissionregistration.k8s.io/v1") | {versions:[{groupVersion:.}]}]}'
      exit 0 ;;
    /api/v1) kinds='Namespace ConfigMap PersistentVolumeClaim' ;;
    /apis/apps/v1) kinds='Deployment' ;;
    /apis/batch/v1) kinds='Job CronJob' ;;
    /apis/apiextensions.k8s.io/v1) kinds='CustomResourceDefinition' ;;
    /apis/cert-manager.io/v1) kinds='Certificate' ;;
    /apis/supplychain.kodex.dev/v1alpha1) kinds='ImageAdmissionPolicyParameters' ;;
    /apis/admissionregistration.k8s.io/v1) kinds='ValidatingAdmissionPolicyBinding' ;;
    *) exit 8 ;;
  esac
  jq -cn --arg kinds "$kinds" '{resources:[$kinds | split(" ")[] | {
    kind:.,name:((ascii_downcase) + (if endswith("Parameters") then "" else "s" end)),
    namespaced:(. != "Namespace" and . != "CustomResourceDefinition" and . != "ValidatingAdmissionPolicyBinding")}]}'
  exit 0
fi
if [[ " $* " == *' api-versions '* ]]; then
  printf '%s\n' v1 apps/v1 batch/v1 apiextensions.k8s.io/v1 cert-manager.io/v1 \
    supplychain.kodex.dev/v1alpha1 admissionregistration.k8s.io/v1
  exit 0
fi
if [[ " $* " == *' get -f - --ignore-not-found -o json '* ]]; then
  jq -e '.metadata.name and .kind and .apiVersion' >/dev/null
  exit 0
fi
if [[ " $* " == *' get customresourcedefinition/imageadmissionpolicyparameters.supplychain.kodex.dev --ignore-not-found -o name '* ]]; then
  printf 'customresourcedefinition.apiextensions.k8s.io/imageadmissionpolicyparameters.supplychain.kodex.dev\n'
  exit 0
fi
if [[ " $* " == *' get imageadmissionpolicyparameters.supplychain.kodex.dev/kodex-image-admission-policy --ignore-not-found '* ]]; then
  if [[ "${KODEX_TEST_PARAMETER_PRESENT:-false}" == true ]]; then
    printf 'imageadmissionpolicyparameters.supplychain.kodex.dev/kodex-image-admission-policy\n'
  fi
  exit 0
fi
if [[ " $* " == *' get validatingadmissionpolicybinding.admissionregistration.k8s.io/kodex-image-admission-controller-jobs --ignore-not-found '* ]]; then
  [[ ! -e "$KODEX_TEST_BINDING_REMOVED" && "${KODEX_TEST_BINDING_PRESENT:-false}" == true ]] || exit 0
  policy_name=kodex-image-admission-controller-jobs
  [[ "${KODEX_TEST_BINDING_MISMATCH:-false}" != true ]] || policy_name=unexpected-policy
  jq -n --arg policy_name "$policy_name" '{
    metadata:{labels:{
      "app.kubernetes.io/part-of":"kodex",
      "kodex.dev/environment":"production",
      "kodex.dev/profile":"web-only"
    }},
    spec:{
      policyName:$policy_name,
      validationActions:["Deny"],
      paramRef:{name:"kodex-image-admission-policy",namespace:"kodex-system",
        parameterNotFoundAction:"Deny"},
      matchResources:{
        matchPolicy:"Equivalent",
        namespaceSelector:{matchLabels:{
          "kubernetes.io/metadata.name":"kodex-system"
        }},
        objectSelector:{}
      }
    }
  }'
  exit 0
fi
if [[ " $* " == *' get clusterissuer.cert-manager.io/letsencrypt-production '* ]]; then
  ready=${KODEX_TEST_CLUSTER_ISSUER_READY:-true}
  jq -n --arg ready "$ready" '{
    apiVersion:"cert-manager.io/v1",kind:"ClusterIssuer",
    metadata:{name:"letsencrypt-production"},
    status:{conditions:[{type:"Ready",status:(if $ready == "true" then "True" else "False" end)}]}
  }'
  exit 0
fi
if [[ " $* " == *' delete validatingadmissionpolicybinding.admissionregistration.k8s.io/kodex-image-admission-controller-jobs '* ]]; then
  : >"$KODEX_TEST_BINDING_REMOVED"
  exit 0
fi
if [[ " $* " == *' get certificate/staff-control-center-public '* ]]; then
  if [[ "${KODEX_TEST_PUBLIC_CERT_PRESENT:-false}" == true &&
    ! -e "$KODEX_TEST_PUBLIC_CERT_REMOVED" ]]; then
    owner=${KODEX_TEST_PUBLIC_CERT_OWNER:-true}
    jq -n --arg owner "$owner" '{
      apiVersion:"cert-manager.io/v1",kind:"Certificate",
      metadata:{name:"staff-control-center-public",namespace:"kodex-system",labels:{
        "app.kubernetes.io/part-of":(if $owner == "true" then "kodex" else "foreign" end),
        "kodex.dev/owner-intent":"true"
      }}
    }'
    exit 0
  fi
  [[ " $* " == *" --ignore-not-found "* ]]
  exit
fi
if [[ " $* " == *' get certificaterequests.cert-manager.io,orders.acme.cert-manager.io,challenges.acme.cert-manager.io '* ]]; then
  if [[ "${KODEX_TEST_PUBLIC_DESCENDANT_ONCE:-false}" == true &&
    ! -e "$KODEX_TEST_PUBLIC_DESCENDANT_OBSERVED" ]]; then
    : >"$KODEX_TEST_PUBLIC_DESCENDANT_OBSERVED"
    printf '{"items":[{"metadata":{"name":"staff-control-center-public-1"}}]}\n'
    exit 0
  fi
  printf '{"items":[]}\n'
  exit 0
fi
if [[ " $* " == *' get namespace/kodex-system -o json '* ]]; then
  printf '{"metadata":{"uid":"20000000-0000-4000-8000-000000000001"}}\n'
  exit 0
fi
if [[ " $* " == *' get secret/runtime-provider-openai-default-r1 -o json '* ||
  " $* " == *' get configmap/runtime-provider-openai-default-metadata -o json '* ]]; then
  auth='{"auth_mode":"gateway-api-key","provider_definition_key":"opencode-test","API_KEY":"synthetic-provider-fixture"}'
  digest=$(printf '%s' "$auth" | sha256sum | awk '{print $1}')
  if [[ " $* " == *' get secret/'* ]]; then
    jq -n --arg auth "$(printf '%s' "$auth" | base64 -w0)" --arg sha "$digest" '{
      metadata:{name:"runtime-provider-openai-default-r1",namespace:"kodex-runtime",
        labels:{"app.kubernetes.io/managed-by":"secret-broker","app.kubernetes.io/part-of":"kodex",
          "provider-credentials.kodex.dev/credential":"true"},
        annotations:{"provider-credentials.kodex.dev/account-ref":"pacc_synthetic",
          "provider-credentials.kodex.dev/content-sha256":$sha},
        uid:"10000000-0000-4000-8000-000000000001",resourceVersion:"7"},
      immutable:true,type:"Opaque",data:{"auth.json":$auth,"auth.sha256":($sha | @base64)}
    }'
  else
    jq -n --arg digest "$digest" '{
      metadata:{name:"runtime-provider-openai-default-metadata",namespace:"kodex-system",
        annotations:{"kodex.dev/provider-account-key":"default-opencode-test"}},
      data:{secretName:"runtime-provider-openai-default-r1",
        secretUID:"10000000-0000-4000-8000-000000000001",
        secretResourceVersion:"7",contentSHA256:$digest}
    }'
  fi
  exit 0
fi
if [[ " $* " =~ " get secret/"(internal-rpc-authority-restore-evidence|internal-rpc-authority-snapshot)" --ignore-not-found -o name " ]]; then
  printf 'secret/%s\n' "${BASH_REMATCH[1]}"
  exit 0
fi
if [[ " $* " == *' get configmap/immutable-resource --ignore-not-found '* ]]; then
  exit 0
fi
if [[ " $* " == *' wait --for=condition=Ready certificate/staff-control-center-public '* &&
  "${KODEX_TEST_PUBLIC_CERT_READY:-true}" != true ]]; then
  exit 1
fi
if [[ " $* " == *' delete certificate/staff-control-center-public '* ]]; then
  : >"$KODEX_TEST_PUBLIC_CERT_REMOVED"
  exit 0
fi
if [[ " $* " == *' apply '* ]]; then
  dry_run=false
  [[ " $* " != *" --dry-run=server "* ]] || dry_run=true
  manifest=""
  while (($# > 0)); do
    if [[ "$1" == -f ]]; then
      manifest=${2:-}
      break
    fi
    shift
  done
  if [[ "$manifest" == - ]]; then
    name=$(jq -er '.kind + "/" + .metadata.name')
    printf 'resource mode=%s name=%s\n' "$KODEX_DEPLOY_PUBLIC_TLS_MODE" "$name" >>"$KUBECTL_LOG"
    exit 0
  fi
  [[ -n "$manifest" && -s "$manifest" ]] || exit 11
  if [[ "$dry_run" == true ]]; then
    [[ "$(yq -N -r '.kind + "/" + .metadata.name' "$manifest")" == CustomResourceDefinition/examples.policy.kodex.dev ]] || exit 11
  fi
  public=no
  custom=no
  rg -q 'name: staff-control-center-public' "$manifest" && public=yes
  rg -q 'name: excluded-custom-resource' "$manifest" && custom=yes
  printf 'manifest mode=%s public=%s custom=%s\n' \
    "${KODEX_DEPLOY_PUBLIC_TLS_MODE:-unset}" "$public" "$custom" >>"$KUBECTL_LOG"
  exit 0
fi
if [[ " $* " == *' create '* ]]; then
  manifest=""
  while (($# > 0)); do
    if [[ "$1" == -f ]]; then
      manifest=${2:-}
      break
    fi
    shift
  done
  [[ -n "$manifest" && -s "$manifest" ]] || exit 12
  [[ "$(yq -N -r '.metadata.generateName' "$manifest")" == kodex-preflight- ]] || exit 12
  immutable=no
  job=no
  rg -q 'immutable: true' "$manifest" && immutable=yes
  rg -q 'kind: Job' "$manifest" && job=yes
  printf 'create mode=%s immutable=%s job=%s\n' \
    "${KODEX_DEPLOY_PUBLIC_TLS_MODE:-unset}" "$immutable" "$job" >>"$KUBECTL_LOG"
  exit 0
fi
if [[ " $* " == *' wait --for=condition=Established customresourcedefinition/examples.policy.kodex.dev '* ||
  " $* " == *' wait --for=condition=Ready certificate/staff-control-center-public '* ]]; then
  exit 0
fi
exit 19
BASH
chmod +x "$fake_bin/kubectl"

cat >"$fake_bin/dig" <<'BASH'
#!/usr/bin/env bash
set -euo pipefail
printf '%q ' "$@" >>"$KODEX_TEST_DNS_LOG"
printf '\n' >>"$KODEX_TEST_DNS_LOG"
case " $* " in
  *' AAAA '*) printf '%s\n' "${KODEX_TEST_DNS_AAAA_ADDRESSES:-}" ;;
  *' A '*) printf '%s\n' "${KODEX_TEST_DNS_A_ADDRESSES:-}" ;;
  *) exit 20 ;;
esac
BASH
chmod +x "$fake_bin/dig"

cat >"$fake_bin/curl" <<'BASH'
#!/usr/bin/env bash
set -euo pipefail
resolve=""
while (($# > 0)); do
  if [[ "$1" == --resolve ]]; then
    resolve=${2:-}
    break
  fi
  shift
done
[[ -n "$resolve" ]] || exit 21
printf '%s\n' "$resolve" >>"$KODEX_TEST_HTTP_LOG"
[[ -z "${KODEX_TEST_HTTP_FAIL_ADDRESS:-}" || "$resolve" != *"${KODEX_TEST_HTTP_FAIL_ADDRESS}"* ]] || exit 7
printf '%s' "${KODEX_TEST_HTTP_STATUS:-404}"
BASH
chmod +x "$fake_bin/curl"

export PATH="$fake_bin:$PATH"
export KUBECTL_LOG=$kubectl_log
export KODEX_TEST_BINDING_REMOVED="$temporary_directory/binding-removed"
export KODEX_TEST_PUBLIC_CERT_REMOVED="$temporary_directory/public-certificate-removed"
export KODEX_TEST_PUBLIC_DESCENDANT_OBSERVED="$temporary_directory/public-descendant-observed"
export KODEX_TEST_DNS_LOG="$temporary_directory/dns.log"
export KODEX_TEST_HTTP_LOG="$temporary_directory/http.log"
export KODEX_TEST_DNS_A_ADDRESSES=203.0.113.10
export KODEX_TEST_DNS_AAAA_ADDRESSES=
export KODEX_PUBLIC_TLS_ALLOWED_IPV4_ADDRESSES=203.0.113.10
export KODEX_PUBLIC_TLS_ALLOWED_IPV6_ADDRESSES=

# Прямой вызов получает готовый файл без проверок внешней оболочки.
for mode in apply readback; do
  for fixture in retired List JobList; do
    : >"$kubectl_log"
    if "$repository_root/tools/install/deploy-platform.sh"       --context kodex-test --mode "$mode" --render "$temporary_directory/$fixture.yaml"       --public-tls-mode enabled >/dev/null 2>"$error_log"; then
      fail "$mode accepted a retired Job template profile: $fixture"
    fi
    require_rejection 'INSTALL_TARGET_PROFILE_REJECTED'
    [[ $(<"$kubectl_log") == 'mode=unset args=config current-context ' ]] ||
      fail "retired Job template profile reached Kubernetes: $fixture"
  done
done

# Отказ на неверном профиле должен предшествовать всем операциям записи.
for profile in ssh clamav; do
  : >"$kubectl_log"
  if [[ "$profile" == ssh ]]; then
    sed 's/name: secret-broker$/name: missing-broker/' "$render_file" >"$temporary_directory/rejected.yaml"
    reason='SSH qualification profile check rejected'
  else
    sed 's|/usr/sbin/clamd|/missing/clamd|' "$render_file" >"$temporary_directory/rejected.yaml"
    reason='ClamAV profile rejected'
  fi
  if "$repository_root/tools/install/deploy-platform.sh" \
    --context kodex-test --mode preflight --render "$temporary_directory/rejected.yaml" \
    --public-tls-mode enabled >/dev/null 2>"$error_log"; then
    fail "preflight accepted an invalid $profile profile"
  fi
  require_rejection "$reason"
  ! grep -Eq ' args=.* (apply|create|delete|patch|replace) ' "$kubectl_log" ||
    fail "invalid $profile profile reached Kubernetes writes"
done

# CRD проверяется файлом, известные серверу ресурсы — по одному из stdin.
# Сверяем точный состав каждого прохода, включая отсутствие нового типа Example.
expected_resources=(
  Namespace/kodex-system Namespace/kodex-runtime
  ConfigMap/known-resource ImageAdmissionPolicyParameters/kodex-image-admission-policy
  ValidatingAdmissionPolicyBinding/kodex-image-admission-controller-jobs
  Deployment/secret-broker Deployment/control-plane Deployment/clamav-egress-gateway
  CronJob/clamav-db-updater PersistentVolumeClaim/clamav-database
)
for tls_mode in enabled deferred; do
  expected=("${expected_resources[@]}")
  [[ "$tls_mode" != enabled ]] || expected+=(Certificate/staff-control-center-public)
  apply_count=$((1 + ${#expected[@]}))
  for _ in 1 2; do
    : >"$kubectl_log"
    "$repository_root/tools/install/deploy-platform.sh" \
      --context kodex-test --mode preflight --render "$render_file" \
      --public-tls-mode "$tls_mode" >/dev/null
    [[ "$(grep -c ' args=.* apply ' "$kubectl_log")" == "$apply_count" ]] ||
      fail 'preflight did not execute both server-side apply phases'
    [[ "$(grep -c ' args=.* apply .*--server-side .*--dry-run=server .*--field-manager=kodex-install ' \
      "$kubectl_log")" == "$apply_count" ]] ||
      fail 'preflight did not use server-side dry-run with the release field manager'
    ! grep -Fq -- '--dry-run=client' "$kubectl_log" ||
      fail 'client-side dry-run remains in platform preflight'
    grep -Fxq "manifest mode=$tls_mode public=no custom=no" "$kubectl_log" ||
      fail 'preflight did not validate the CRD independently'
    actual=$(sed -n "s/^resource mode=$tls_mode name=//p" "$kubectl_log" | sort)
    [[ "$actual" == "$(printf '%s\n' "${expected[@]}" | sort)" ]] ||
      fail "known resource set mismatch for TLS mode $tls_mode"
    [[ "$(grep -c ' args=.* create ' "$kubectl_log")" == 2 &&
      "$(grep -c ' args=.* create .*--dry-run=server .*--field-manager=kodex-install ' "$kubectl_log")" == 2 ]] ||
      fail 'recreated resources were not validated with server-side create dry-run'
    [[ "$(grep -c 'create mode=.* immutable=yes job=no' "$kubectl_log")" == 1 ]] ||
      fail 'immutable ConfigMaps were not validated independently'
    [[ "$(grep -c 'create mode=.* immutable=no job=yes' "$kubectl_log")" == 1 ]] ||
      fail 'Jobs were not validated independently'
    ! grep -Eq ' args=.* (delete|patch|replace) ' "$kubectl_log" ||
      fail 'preflight mutated the Kubernetes API'
  done
done

: >"$kubectl_log"
rm -f "$KODEX_TEST_BINDING_REMOVED"
KODEX_TEST_PARAMETER_PRESENT=true KODEX_TEST_BINDING_PRESENT=true \
  "$repository_root/tools/install/deploy-platform.sh" \
    --context kodex-test --mode prepare-preflight --render "$render_file" \
    --public-tls-mode deferred >/dev/null
! grep -q ' args=.* delete ' "$kubectl_log" ||
  fail 'preflight preparation removed an active binding'

: >"$kubectl_log"
rm -f "$KODEX_TEST_BINDING_REMOVED"
if KODEX_TEST_PARAMETER_PRESENT=false KODEX_TEST_BINDING_PRESENT=true \
  KODEX_TEST_BINDING_MISMATCH=true \
  "$repository_root/tools/install/deploy-platform.sh" \
    --context kodex-test --mode prepare-preflight --render "$render_file" \
    --public-tls-mode deferred >/dev/null 2>"$error_log"; then
  fail 'preflight preparation accepted an unknown binding'
fi
require_rejection 'stale image admission policy binding differs from exact render'
! grep -q ' args=.* delete ' "$kubectl_log" ||
  fail 'preflight preparation removed an unknown binding'

: >"$kubectl_log"
rm -f "$KODEX_TEST_BINDING_REMOVED"
KODEX_TEST_PARAMETER_PRESENT=false KODEX_TEST_BINDING_PRESENT=true \
  KODEX_TEST_BINDING_MISMATCH=false \
  "$repository_root/tools/install/deploy-platform.sh" \
    --context kodex-test --mode prepare-preflight --render "$render_file" \
    --public-tls-mode deferred >/dev/null
[[ "$(grep -c ' delete validatingadmissionpolicybinding.admissionregistration.k8s.io/kodex-image-admission-controller-jobs ' \
  "$kubectl_log")" == 1 ]] ||
  fail 'preflight preparation did not retire the exact stale binding'
[[ -e "$KODEX_TEST_BINDING_REMOVED" ]] ||
  fail 'stale binding deletion did not complete'

: >"$kubectl_log"
rm -f "$KODEX_TEST_PUBLIC_CERT_REMOVED"
KODEX_TEST_PUBLIC_CERT_PRESENT=true \
  "$repository_root/tools/install/deploy-platform.sh" \
  --context kodex-test --mode defer-public-tls --render "$render_file" \
  --public-tls-mode deferred >/dev/null
grep -q ' delete certificate/staff-control-center-public ' "$kubectl_log" ||
  fail 'deferred mode did not retire the public Certificate'
! grep -q ' args=.* apply ' "$kubectl_log" ||
  fail 'deferred mode applied release resources'

: >"$kubectl_log"
: >"$KODEX_TEST_DNS_LOG"
: >"$KODEX_TEST_HTTP_LOG"
KODEX_TEST_DNS_AAAA_ADDRESSES=2001:db8::10 \
KODEX_PUBLIC_TLS_ALLOWED_IPV6_ADDRESSES=2001:db8::10 \
  "$repository_root/tools/install/deploy-platform.sh" \
    --context kodex-test --mode preflight --render "$render_file" \
    --public-tls-mode enabled >/dev/null
[[ "$(wc -l <"$KODEX_TEST_HTTP_LOG")" == 4 ]] ||
  fail 'dual-stack preflight did not probe every SAN/address pair'

: >"$kubectl_log"
if KODEX_TEST_DNS_AAAA_ADDRESSES=2001:db8::99 \
  KODEX_PUBLIC_TLS_ALLOWED_IPV6_ADDRESSES='' \
  "$repository_root/tools/install/deploy-platform.sh" \
    --context kodex-test --mode preflight --render "$render_file" \
    --public-tls-mode enabled >/dev/null 2>"$error_log"; then
  fail 'preflight accepted an unauthorized AAAA address'
fi
require_rejection 'public TLS SAN resolves to an unauthorized IPv6 address'
! grep -q ' args=.* apply ' "$kubectl_log" ||
  fail 'unauthorized AAAA reached Kubernetes apply'

: >"$kubectl_log"
if KODEX_PUBLIC_TLS_ALLOWED_IPV4_ADDRESSES=203.0.113.10,198.51.100.20 \
  "$repository_root/tools/install/deploy-platform.sh" \
    --context kodex-test --mode preflight --render "$render_file" \
    --public-tls-mode enabled >/dev/null 2>"$error_log"; then
  fail 'preflight accepted an unused allowed IPv4 address'
fi
require_rejection 'public TLS allowed IPv4 addresses differ from the rendered SAN DNS snapshot'
! grep -q ' args=.* apply ' "$kubectl_log" ||
  fail 'an inexact IPv4 allowlist reached Kubernetes apply'

: >"$kubectl_log"
if KODEX_TEST_HTTP_FAIL_ADDRESS=203.0.113.10 \
  "$repository_root/tools/install/deploy-platform.sh" \
    --context kodex-test --mode preflight --render "$render_file" \
    --public-tls-mode enabled >/dev/null 2>"$error_log"; then
  fail 'preflight accepted an unreachable HTTP-01 endpoint'
fi
require_rejection 'public TLS HTTP-01 endpoint is unreachable'
! grep -q ' args=.* apply ' "$kubectl_log" ||
  fail 'unreachable HTTP-01 endpoint reached Kubernetes apply'

: >"$kubectl_log"
if KODEX_TEST_CLUSTER_ISSUER_READY=false \
  "$repository_root/tools/install/deploy-platform.sh" \
    --context kodex-test --mode preflight --render "$render_file" \
    --public-tls-mode enabled >/dev/null 2>"$error_log"; then
  fail 'preflight accepted a non-ready ClusterIssuer'
fi
require_rejection 'public TLS ClusterIssuer is not ready'
! grep -q ' args=.* apply ' "$kubectl_log" ||
  fail 'non-ready ClusterIssuer reached Kubernetes apply'

: >"$kubectl_log"
rm -f "$KODEX_TEST_PUBLIC_CERT_REMOVED"
rm -f "$KODEX_TEST_PUBLIC_DESCENDANT_OBSERVED"
if KODEX_TEST_PUBLIC_CERT_PRESENT=true KODEX_TEST_PUBLIC_CERT_READY=false \
  KODEX_TEST_PUBLIC_DESCENDANT_ONCE=true \
  "$repository_root/tools/install/deploy-platform.sh" \
    --context kodex-test --mode apply --render "$render_file" \
    --public-tls-mode enabled >/dev/null 2>"$error_log"; then
  fail 'apply accepted a public Certificate readiness failure'
fi
require_rejection 'Certificate is not ready: staff-control-center-public'
grep -q ' delete certificate/staff-control-center-public ' "$kubectl_log" ||
  fail 'readiness failure did not retire the owner-managed public Certificate'
[[ -e "$KODEX_TEST_PUBLIC_CERT_REMOVED" ]] ||
  fail 'owner-managed public Certificate deletion did not complete'
[[ -e "$KODEX_TEST_PUBLIC_DESCENDANT_OBSERVED" ]] ||
  fail 'readiness cleanup did not wait for public TLS descendants'

: >"$kubectl_log"
rm -f "$KODEX_TEST_PUBLIC_CERT_REMOVED"
if KODEX_TEST_PUBLIC_CERT_PRESENT=true KODEX_TEST_PUBLIC_CERT_READY=false \
  KODEX_TEST_PUBLIC_CERT_OWNER=false \
  "$repository_root/tools/install/deploy-platform.sh" \
    --context kodex-test --mode apply --render "$render_file" \
    --public-tls-mode enabled >/dev/null 2>"$error_log"; then
  fail 'apply accepted an unmanaged public Certificate readiness failure'
fi
require_rejection 'public TLS Certificate is not owned by Kodex'
! grep -q ' delete certificate/staff-control-center-public ' "$kubectl_log" ||
  fail 'readiness cleanup deleted an unmanaged public Certificate'
[[ ! -e "$KODEX_TEST_PUBLIC_CERT_REMOVED" ]] ||
  fail 'unmanaged public Certificate deletion marker exists'

printf 'Deploy platform preflight test passed\n'
