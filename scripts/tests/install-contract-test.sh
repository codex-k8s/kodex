#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf 'Kodex install contract test failed: %s\n' "$*" >&2
  exit 1
}

repository_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
temporary_directory=$(mktemp -d)
cleanup() { rm -rf -- "$temporary_directory"; }
trap cleanup EXIT

export KODEX_INSTALL_MODE=existing-kubernetes
export KODEX_NAMESPACE=kodex-system
export KODEX_KUBECONFIG=/tmp/test-kubeconfig
export KODEX_KUBE_CONTEXT=kodex-test
export KODEX_RELEASE_REGISTRY_PASSWORD='test-registry-password-with-equals=='
export KODEX_CONTROL_TLS_RECOVERY_HOST=control-recovery.example.com
export KODEX_PUBLIC_TLS_ALLOWED_IPV4_ADDRESSES=203.0.113.10
export KODEX_PUBLIC_TLS_ALLOWED_IPV6_ADDRESSES=2001:db8::10
export KODEX_PUBLIC_TLS_DNS_TIMEOUT_SECONDS=7
export KODEX_PUBLIC_TLS_HTTP_TIMEOUT_SECONDS=9
export KODEX_SERVER_PUBLIC_IPV6_ADDRESS=2606:4700:4700::1111
export KODEX_MANAGEMENT_SURFACES=control-center-grafana
export KODEX_KEYCLOAK_SMTP_CONFIG_FILE=/run/user/1000/kodex-smtp.json
env_file="$temporary_directory/.kodex-env"
"$repository_root/tools/install/write-env-file.sh" --output "$env_file" >/dev/null
[[ "$(stat -c '%a' "$env_file")" == 600 ]] || fail '.kodex-env mode differs from 0600'

unset KODEX_INSTALL_MODE KODEX_NAMESPACE KODEX_KUBECONFIG KODEX_KUBE_CONTEXT
unset KODEX_RELEASE_REGISTRY_PASSWORD
unset KODEX_CONTROL_TLS_RECOVERY_HOST
unset KODEX_PUBLIC_TLS_ALLOWED_IPV4_ADDRESSES
unset KODEX_PUBLIC_TLS_ALLOWED_IPV6_ADDRESSES
unset KODEX_PUBLIC_TLS_DNS_TIMEOUT_SECONDS KODEX_PUBLIC_TLS_HTTP_TIMEOUT_SECONDS
unset KODEX_SERVER_PUBLIC_IPV6_ADDRESS
unset KODEX_MANAGEMENT_SURFACES KODEX_KEYCLOAK_SMTP_CONFIG_FILE
# shellcheck source=../../tools/install/load-env.sh
source "$repository_root/tools/install/load-env.sh"
kodex_load_env "$env_file" || fail 'generated .kodex-env was not loaded'
[[ "$KODEX_INSTALL_MODE" == existing-kubernetes && "$KODEX_NAMESPACE" == kodex-system &&
  "$KODEX_RELEASE_REGISTRY_PASSWORD" == 'test-registry-password-with-equals==' &&
  "$KODEX_CONTROL_TLS_RECOVERY_HOST" == control-recovery.example.com &&
  "$KODEX_PUBLIC_TLS_ALLOWED_IPV4_ADDRESSES" == 203.0.113.10 &&
  "$KODEX_PUBLIC_TLS_ALLOWED_IPV6_ADDRESSES" == 2001:db8::10 &&
  "$KODEX_PUBLIC_TLS_DNS_TIMEOUT_SECONDS" == 7 &&
  "$KODEX_PUBLIC_TLS_HTTP_TIMEOUT_SECONDS" == 9 &&
  "$KODEX_SERVER_PUBLIC_IPV6_ADDRESS" == 2606:4700:4700::1111 &&
  "$KODEX_MANAGEMENT_SURFACES" == control-center-grafana &&
  "$KODEX_KEYCLOAK_SMTP_CONFIG_FILE" == /run/user/1000/kodex-smtp.json ]] ||
  fail 'generated .kodex-env readback mismatch'

chmod 0644 "$env_file"
if kodex_load_env "$env_file" >/dev/null 2>&1; then
  fail 'over-permissive .kodex-env was accepted'
fi

for script in install.sh tools/install/bootstrap-cert-manager.sh \
  tools/install/configure-github.sh tools/install/configure-node-registry.sh \
  tools/install/configure-ipv6-ingress-bridge.sh \
  tools/install/deploy-platform.sh tools/install/generate-material.sh \
  tools/install/materialize-nats-runtime-users.sh \
  tools/install/materialize-secrets.sh tools/install/prepare-host.sh \
  tools/install/reconcile-nats-runtime-users.sh \
  tools/install/reconcile-pull-docker-config.sh \
  tools/install/release-platform.sh tools/install/reset-host.sh \
  tools/install/verify-oidc-target.sh tools/install/write-env-file.sh \
  tools/dev/configure-k3d-edge.sh tools/dev/install-tsh-client.sh \
  tools/dev/configure-k3d-node-registry.sh \
  tools/dev/install-user-material-tools.sh \
  tools/dev/install-user-nss-tools.sh tools/dev/install-user-render-tools.sh \
  tools/dev/import-local-image.sh \
  tools/dev/prepare-k3d-hot-reload-cluster.sh tools/dev/preflight-public-hosts.sh \
  tools/dev/remote-dev.sh \
  infra/teleport/bootstrap.sh infra/teleport/bootstrap-host.sh; do
  [[ -x "$repository_root/$script" ]] || fail "installer entrypoint is not executable: $script"
  bash -n "$repository_root/$script"
done
[[ -x "$repository_root/tools/install/prepare-keycloak-smtp.py" ]] ||
  fail 'Keycloak SMTP normalizer is not executable'
[[ -x "$repository_root/tools/dev/htpasswd.py" ]] ||
  fail 'local htpasswd helper is not executable'
python3 -m py_compile "$repository_root/tools/install/prepare-keycloak-smtp.py"
python3 -m py_compile "$repository_root/tools/dev/htpasswd.py"
bash -n "$repository_root/tools/deploy/generate-identity-material.sh" \
  "$repository_root/tools/deploy/materialize-identity-secrets.sh"

smtp_password="$temporary_directory/smtp-password"
smtp_config="$temporary_directory/smtp.json"
smtp_realm="$temporary_directory/smtp-realm.json"
printf '%s' 'fixture-smtp-password' >"$smtp_password"
chmod 0600 "$smtp_password"
jq -n --arg password_file "$smtp_password" '{
  version:1,
  host:"smtp.example.test",
  port:587,
  security:"starttls",
  from:"owner@example.test",
  replyTo:"support@example.test",
  authentication:{mode:"password",username:"owner@example.test",passwordFile:$password_file}
}' >"$smtp_config"
chmod 0600 "$smtp_config"
python3 "$repository_root/tools/install/prepare-keycloak-smtp.py" \
  --config "$smtp_config" --output "$smtp_realm"
[[ "$(stat -c '%a' "$smtp_realm")" == 600 ]] || fail 'Keycloak SMTP realm file is not private'
jq -e '
  .smtpServer == {
    host:"smtp.example.test",port:"587",from:"owner@example.test",
    ssl:"false",starttls:"true",replyTo:"support@example.test",
    auth:"true",user:"owner@example.test",password:"fixture-smtp-password"
  }
' "$smtp_realm" >/dev/null || fail 'Keycloak SMTP realm render mismatch'
chmod 0644 "$smtp_config"
if python3 "$repository_root/tools/install/prepare-keycloak-smtp.py" \
  --config "$smtp_config" --output "$smtp_realm" >/dev/null 2>&1; then
  fail 'over-permissive Keycloak SMTP configuration was accepted'
fi

oidc_fixture="$temporary_directory/oidc-pods.json"
fake_bin="$temporary_directory/bin"
mkdir -p "$fake_bin"
cat >"$fake_bin/kubectl" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if [[ "$*" == 'config current-context' ]]; then
  printf '%s\n' "$FAKE_KUBE_CONTEXT"
  exit 0
fi
selector=""
previous=""
for argument in "$@"; do
  if [[ "$previous" == -l ]]; then selector=$argument; fi
  previous=$argument
done
if [[ "$*" == *' get pods '* ]]; then
  if [[ "$selector" == "$FAKE_OIDC_SELECTOR" ]]; then
    cat "$FAKE_OIDC_FIXTURE"
  else
    printf '%s\n' '{"items":[]}'
  fi
  exit 0
fi
exit 1
EOF
chmod +x "$fake_bin/kubectl"
cat >"$oidc_fixture" <<'EOF'
{"items":[{"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]},"spec":{"containers":[{"ports":[{"protocol":"TCP","containerPort":8443}]}]}}]}
EOF
oidc_verifier="$repository_root/tools/install/verify-oidc-target.sh"
export FAKE_KUBE_CONTEXT=kodex-test
export FAKE_OIDC_SELECTOR='app.kubernetes.io/name=sso,app.kubernetes.io/component=identity-provider'
export FAKE_OIDC_FIXTURE="$oidc_fixture"
PATH="$fake_bin:$PATH" "$oidc_verifier" --context kodex-test --namespace identity \
  --pod-name sso --pod-component identity-provider --target-port 8443 >/dev/null ||
  fail 'valid bundled OIDC target was rejected'
if PATH="$fake_bin:$PATH" "$oidc_verifier" --context kodex-test --namespace identity \
  --pod-name sso --pod-component keycloak --target-port 8443 >/dev/null 2>&1; then
  fail 'OIDC selector without a matching pod was accepted'
fi
if PATH="$fake_bin:$PATH" "$oidc_verifier" --context kodex-test --namespace identity \
  --pod-name sso --pod-component identity-provider --target-port 9443 >/dev/null 2>&1; then
  fail 'OIDC target port absent from the selected workload was accepted'
fi

dockerfile_path_validator="$repository_root/tools/release/validate-image-dockerfile-path.sh"
"$dockerfile_path_validator" infra/dockerfile-frontend/Dockerfile ||
  fail 'canonical Dockerfile frontend path was rejected'
for rejected_dockerfile_path in \
  infra/admission-tools/Dockerfile \
  infra/dockerfile-frontend/Other.Dockerfile \
  infra/dockerfile-frontend/../admission-tools/Dockerfile; do
  if "$dockerfile_path_validator" "$rejected_dockerfile_path" >/dev/null 2>&1; then
    fail "non-canonical infrastructure Dockerfile path was accepted: $rejected_dockerfile_path"
  fi
done

material_assignment_line=$(grep -n '^material_directory=' "$repository_root/install.sh" | cut -d: -f1)
registry_credentials_guard_line=$(grep -n \
  '^if ! component_selected registry && any_component_selected secrets platform &&$' \
  "$repository_root/install.sh" | cut -d: -f1)
[[ -n "$material_assignment_line" && -n "$registry_credentials_guard_line" &&
  "$material_assignment_line" -lt "$registry_credentials_guard_line" ]] ||
  fail 'existing installation material is not resolved before registry credential validation'
sed -n "$((registry_credentials_guard_line + 1))p" "$repository_root/install.sh" |
  grep -Fq '[[ ! -e "$material_directory" ]]' ||
  fail 'existing installation material does not bypass duplicate registry credential input'

rg -n 'Vault|SecretProviderClass|secrets-store\.csi' \
  "$repository_root/install.sh" "$repository_root/tools/install" \
  --glob '!deploy-platform.sh' >/dev/null &&
  fail 'retired secret backend remains in installer'

if rg -Fq 'runtime-user-policy.version" "$version_file"' \
  "$repository_root/tools/install/reconcile-nats-runtime-users.sh"; then
  fail 'NATS reconciliation marks a policy applied before Kubernetes materialization'
fi
rg -Fq 'runtime-user-policy.pending' \
  "$repository_root/tools/install/reconcile-nats-runtime-users.sh" ||
  fail 'NATS reconciliation does not preserve interrupted-upgrade evidence'
rg -Fq 'credential_matches "$material_directory/nats/users/$user_name.creds"' \
  "$repository_root/tools/install/reconcile-nats-runtime-users.sh" ||
  fail 'NATS reconciliation does not compare permissions embedded in material credentials'
rg -Fq 'Kubernetes Secret content readback mismatch' \
  "$repository_root/tools/install/materialize-nats-runtime-users.sh" ||
  fail 'NATS materialization does not compare exact Kubernetes Secret content'
rg -Fq 'Kubernetes Secret ownership readback mismatch' \
  "$repository_root/tools/install/materialize-nats-runtime-users.sh" ||
  fail 'NATS materialization does not bind Secrets to the security profile'
rg -Fq 'NATS credential revocation ordering mismatch' \
  "$repository_root/tools/install/materialize-nats-runtime-users.sh" ||
  fail 'NATS materialization does not prove previous credential revocation ordering'
rg -Fq 'runtime-user-policy.version" "$version_file"' \
  "$repository_root/tools/install/materialize-nats-runtime-users.sh" ||
  fail 'NATS materialization does not commit the cluster-applied policy revision'
rg -Fq -- '--ignore-not-found -o name' \
  "$repository_root/tools/install/materialize-nats-runtime-users.sh" ||
  fail 'NATS materialization does not distinguish absent workloads from API errors'

jq -e '
  .version == 1 and .namespace == "kodex-system" and (.secrets | length > 0) and
  ([.secrets[].name] | length == (unique | length)) and
  all(.secrets[]; (.items | type == "array" and length > 0) and
    ([.items[].key] | length == (unique | length)) and
    all(.items[]; ((.required // true) | type == "boolean")))
' "$repository_root/tools/install/secret-projections.json" >/dev/null ||
  fail 'secret projection registry contract is invalid'
jq -e '
  [.secrets[] | select(.name == "kodex-image-registry-staging-read") |
    .items[] | select(.key == "auth.htpasswd") | .source] == [{
      "type":"material",
      "ref":"kodex/image-registry/staging-read-authorized",
      "field":"htpasswd"
    }]
' "$repository_root/tools/install/secret-projections.json" >/dev/null ||
  fail 'staging-read registry does not consume the authorized identity ACL'
rg -Fq 'for name in staging-read scanner signer admission promotion-staging' \
  "$repository_root/tools/install/generate-material.sh" ||
  fail 'staging-read registry ACL omits an application identity'
rg -Fq 'provider-bootstrap.py" seed' "$repository_root/tools/install/materialize-secrets.sh" ||
  fail 'fresh provider seed bypasses owner state and immutable input selection'
rg -Fq 'provider-bootstrap.py" verify-metadata' "$repository_root/tools/install/materialize-secrets.sh" ||
  fail 'selected provider metadata bypasses the canonical validator'
jq -e '
  def projection($name): [.secrets[] | select(.name == $name)];
  def source_ref($name; $type; $ref):
    projection($name) as $projection |
    ($projection | length) == 1 and
    all($projection[0].items[]; .source.type == $type and .source.ref == $ref) and
    (if $type == "authority" then $projection[0].dynamic == true
     else ($projection[0].dynamic // false) == false end);
  def has_source($name; $key; $type; $ref):
    projection($name) as $projection |
    ($projection | length) == 1 and
    any($projection[0].items[];
      .key == $key and .source.type == $type and .source.ref == $ref);
  source_ref("control-plane-platform-worker-grant-signer"; "material";
    "kodex/platform-worker-grants/control-plane") and
  has_source("control-plane-application-grants"; "control-plane.platform-worker.public.jwk";
    "material"; "kodex/platform-worker-grants/control-plane") and
  source_ref("internal-rpc-authority-control-plane-issuer-key"; "authority";
    "internal-rpc-authority-control-plane-issuer-key") and
  source_ref("internal-rpc-authority-control-plane-issuer-postgresql"; "database";
    "ira_control_plane_issuer_g1") and
  source_ref("internal-rpc-authority-control-plane-issuer-readback-credential"; "authority";
    "control-plane-issuer-readback-credential") and
  source_ref("internal-rpc-authority-control-plane-issuer-readback-possession"; "authority";
    "control-plane-issuer-readback-key") and
  source_ref("internal-rpc-authority-control-plane-issuer-restore-credential"; "authority";
    "control-plane-issuer-restore-credential") and
  source_ref("internal-rpc-authority-control-plane-issuer-restore-ack"; "authority";
    "control-plane-issuer-restore-ack") and
  source_ref("internal-rpc-authority-secret-broker-verifier-postgresql"; "database";
    "ira_secret_broker_verifier_g1") and
  source_ref("internal-rpc-authority-secret-broker-verifier-readback-credential"; "authority";
    "secret-broker-verifier-readback-credential") and
  source_ref("internal-rpc-authority-secret-broker-verifier-readback-possession"; "authority";
    "secret-broker-verifier-readback-key") and
  source_ref("internal-rpc-authority-secret-broker-verifier-restore-credential"; "authority";
    "secret-broker-verifier-restore-credential") and
  source_ref("internal-rpc-authority-secret-broker-verifier-restore-ack"; "authority";
    "secret-broker-verifier-restore-ack")
' "$repository_root/tools/install/secret-projections.json" >/dev/null ||
  fail 'provider credential authority material projections are incomplete'
for workload in artifact-retention email-bridge interaction-gateway; do
  jq -e --arg workload "$workload" '
    .secrets as $secrets |
    (if $workload == "interaction-gateway" then "control-plane-interaction-grant-trust"
     else "control-plane-application-grants" end) as $trust |
    def projection($name): [$secrets[] | select(.name == $name)];
    def exact_source($name; $type; $ref):
      projection($name) as $items |
      ($items | length) == 1 and
      all($items[0].items[]; .source.type == $type and .source.ref == $ref) and
      ($items[0].dynamic // false) == ($type == "authority");
    exact_source($workload + "-platform-worker-grant-signer"; "material";
      "kodex/platform-worker-grants/" + $workload) and
    exact_source("internal-rpc-authority-" + $workload + "-issuer-postgresql";
      "database"; "ira_" + ($workload | gsub("-"; "_")) + "_issuer_g1") and
    all(["issuer-key", "manifest-trust", "proof-trust"][];
      . as $suffix | exact_source("internal-rpc-authority-" + $workload + "-" + $suffix;
        "authority"; "internal-rpc-authority-" + $workload + "-" + $suffix)) and
    all(["readback-credential", "readback-possession", "restore-credential", "restore-ack"][];
      . as $suffix | exact_source("internal-rpc-authority-" + $workload + "-issuer-" + $suffix;
        "authority"; $workload + "-issuer-" +
          (if $suffix == "readback-possession" then "readback-key" else $suffix end))) and
    (projection($trust) | length) == 1 and
    ([$secrets[] | select(.name == $trust) | .items[] |
      select(.key == $workload + ".platform-worker.public.jwk" and
        .source.type == "material" and .source.field == "public-jwk" and
        .source.ref == "kodex/platform-worker-grants/" + $workload)] | length) == 1
  ' "$repository_root/tools/install/secret-projections.json" >/dev/null ||
    fail "optional worker authority projection chain is incomplete: $workload"
done
for role in ira_control_plane_issuer_g1 ira_secret_broker_verifier_g1 ira_stt_tts_service_issuer_g1 ira_stt_tts_service_verifier_g1 ira_email_bridge_issuer_g1 ira_interaction_gateway_issuer_g1 ira_artifact_retention_issuer_g1; do
  rg -Fq "$role" "$repository_root/tools/install/generate-material.sh" ||
    fail "fresh install does not generate PostgreSQL credential: $role"
  rg -Fq "$role" \
    "$repository_root/deploy/k8s/base/platform-state/postgresql/reconcile-runtime-credentials.sh" ||
    fail "PostgreSQL credential reconciler omits runtime principal: $role"
done
[[ $(rg -F -- '-eq "$expected_role_count"' \
  "$repository_root/deploy/k8s/base/platform-state/postgresql/reconcile-runtime-credentials.sh" | wc -l) -eq 2 ]] ||
  fail 'PostgreSQL credential startup and SCRAM readback counts differ from the exact role registry'
for count in 23 2; do
  rg -Fq "expected_role_count=$count" \
    "$repository_root/deploy/k8s/base/platform-state/postgresql/reconcile-runtime-credentials.sh" ||
    fail "PostgreSQL credential profile count is missing: $count"
done
rg -Fq '[.items[].key]' "$repository_root/tools/install/deploy-platform.sh" ||
	fail 'dynamic Secret readback does not use the projection item registry'
jq -e '
	([.secrets[] | select(.dynamic == true and
		(any(.items[]; .key == "issuance_directive_jti") | not))] | length) > 0 and
	([.secrets[] | select(.dynamic == true and
		any(.items[]; .key == "issuance_directive_jti"))] | length) > 0
' "$repository_root/tools/install/secret-projections.json" >/dev/null ||
	fail 'authority bootstrap and runtime projection phases are not represented'
jq -n -e '
	def valid($required; $allowed; $actual):
		(($required - $actual) | length == 0) and
		(($actual - $allowed) | length == 0);
	valid(["current"]; ["current","previous"]; ["current"]) and
	(valid(["current"]; ["current","previous"]; ["previous"]) | not) and
	(valid(["current"]; ["current","previous"]; ["current","unknown"]) | not)
' >/dev/null || fail 'dynamic Secret required and allowed key-set contract is invalid'
for projection_contract in \
	'--argjson event_scoped "$event_scoped"' \
	'$event_scoped and $generation == "0" and ($data | length) == 0' \
	'"app.kubernetes.io/managed-by"] =='; do
	rg -Fq -- "$projection_contract" "$repository_root/tools/install/deploy-platform.sh" ||
		fail "event-scoped authority projection contract is absent: $projection_contract"
done
jq -n -e '
	def valid($event_scoped; $generation; $data; $required; $allowed):
		([$data | keys[] | select(. != "_generation")] | sort) as $actual |
		($event_scoped and $generation == "0" and ($data | length) == 0) or
		(($generation | test("^[1-9][0-9]*$")) and
			(($required - $actual) | length == 0) and
			(($actual - $allowed) | length == 0) and ($data | length) > 1);
	valid(true; "0"; {}; ["current"]; ["current"]) and
	(valid(false; "0"; {}; ["current"]; ["current"]) | not) and
	valid(true; "1"; {_generation:"MQ==",current:"value"}; ["current"]; ["current"]) and
	(valid(true; "0"; {current:"value"}; ["current"]; ["current"]) | not) and
	(valid(true; "1"; {_generation:"MQ==",unknown:"value"}; ["current"]; ["current"]) | not)
' >/dev/null || fail 'event-scoped authority placeholder contract is invalid'
# Номера строк внутри shared helper не являются порядком его исполнения.
# Здесь остаются только top-level barriers; сам helper проверяется исполнением.
first_install_contract_line() {
  local pattern=$1
  awk -v pattern="$pattern" '$0 ~ pattern {print NR; found=1; exit} END {if (!found) exit 1}' \
    "$repository_root/tools/install/deploy-platform.sh"
}
publisher_apply_line=$(first_install_contract_line '^[[:space:]]+apply_render authority-publisher ') ||
  fail 'authority publisher startup call is absent'
bootstrap_wait_line=$(first_install_contract_line '^[[:space:]]+wait_authority_projections bootstrap$') ||
  fail 'bootstrap projection barrier is absent'
workloads_start_line=$(first_install_contract_line '^[[:space:]]+apply_workloads_after_authority$') ||
  fail 'shared workload startup call is absent'
for job_terminal_contract in \
	'.type == "Complete" and .status == "True"' \
	'.type == "Failed" and .status == "True"' \
	'release Job timed out: $name'; do
	rg -Fq -- "$job_terminal_contract" "$repository_root/tools/install/deploy-platform.sh" ||
		fail "release Job terminal-state contract is absent: $job_terminal_contract"
done
if rg -Fq -- 'wait --for=condition=Complete' "$repository_root/tools/install/deploy-platform.sh"; then
	fail 'release Job lifecycle still waits only for successful completion'
fi
full_wait_line=$(first_install_contract_line '^wait_authority_projections all$') ||
  fail 'full authority readback barrier is absent'
assistant_wait_line=$(first_install_contract_line '^[[:space:]]*wait_system_assistant$') ||
  fail 'system assistant readback barrier is absent'
[[ "$publisher_apply_line" -lt "$bootstrap_wait_line" &&
  "$bootstrap_wait_line" -lt "$workloads_start_line" &&
  "$workloads_start_line" -lt "$full_wait_line" &&
  "$full_wait_line" -lt "$assistant_wait_line" ]] ||
  fail 'authority bootstrap, shared workload startup and full readback barriers are misordered'
[[ $(grep -cE '^[[:space:]]+apply_workloads_after_authority$' \
  "$repository_root/tools/install/deploy-platform.sh") == 4 ]] ||
  fail 'fresh/upgrade and continuation startup paths differ from the qualified helper callers'
python3 "$repository_root/scripts/tests/install-workload-startup-test.py" ||
  fail 'shared workload startup lifecycle failed'
for assistant_readback_contract in \
	'pod/system-assistant-warm' \
	'.status.phase == "Bound"' \
	'lease/runtime-controller-leader' \
	'/proxy/assistant/readyz'; do
	rg -Fq -- "$assistant_readback_contract" "$repository_root/tools/install/deploy-platform.sh" ||
		fail "system assistant release readback contract is absent: $assistant_readback_contract"
done
grep -Fq 'RUNTIME_CONTROLLER_STORAGE_CLASS: ""' \
	"$repository_root/deploy/k8s/base/runtime-controller/configmap.yaml" ||
	fail 'runtime session PVC does not use the installation-selected default StorageClass'
if rg -Fq 'gh variable get' "$repository_root/tools/install/configure-github.sh"; then
  fail 'GitHub variable readback relies on an unsupported gh subcommand'
fi
grep -Fq 'repos/$repository/actions/variables/$name' \
  "$repository_root/tools/install/configure-github.sh" ||
  fail 'GitHub variable readback does not use the repository REST endpoint'
grep -Fq 'while ((attempt <= 15))' "$repository_root/tools/install/configure-github.sh" ||
  fail 'GitHub variable readback does not have a bounded retry budget'
for recovery_contract in \
  'set_variable KODEX_CONTROL_TLS_RECOVERY_HOST' \
  'gh variable delete KODEX_CONTROL_TLS_RECOVERY_HOST' \
  '--control-tls-recovery-host "$CONTROL_TLS_RECOVERY_HOST"' \
  '.spec.dnsNames += [strenv(CONTROL_TLS_RECOVERY_HOST)]'; do
  rg -Fq -- "$recovery_contract" "$repository_root/tools/install/configure-github.sh" \
    "$repository_root/.github/workflows/deploy-production.yml" \
    "$repository_root/tools/release/render-web-only.sh" ||
    fail "Control Center TLS recovery contract is absent: $recovery_contract"
done
grep -Fq 'preflight-custom-resource-definitions' \
  "$repository_root/tools/install/deploy-platform.sh" ||
  fail 'platform preflight does not validate CustomResourceDefinitions separately'
grep -Fq '.apiVersion != \"$api_version\"' \
  "$repository_root/tools/install/deploy-platform.sh" ||
  fail 'platform preflight does not exclude exact API versions introduced by the render'
for preflight_contract in \
  'apply --server-side --dry-run=server' \
  '--field-manager=kodex-install' \
  '--mode prepare-preflight' \
  '--public-tls-mode "$KODEX_PUBLIC_TLS_MODE"' \
  'KODEX_PUBLIC_TLS_MODE=deferred|enabled'; do
  rg -Fq -- "$preflight_contract" \
    "$repository_root/tools/install/deploy-platform.sh" \
    "$repository_root/tools/install/release-platform.sh" \
    "$repository_root/install.sh" "$repository_root/docs/runbooks/fresh-install.md" ||
    fail "platform release contract is absent: $preflight_contract"
done
for owner_gate_contract in \
  '--workflow-sha-file "$workflow_sha_file"' \
  'bootstrap-actions-policy.sh' \
  'authorize_runner_gate kodex-ci build' \
  'authorize_runner_gate kodex-ci-deploy render' \
  'runner owner gate projection did not refresh'; do
  rg -Fq -- "$owner_gate_contract" \
    "$repository_root/install.sh" "$repository_root/tools/install/release-platform.sh" ||
    fail "release owner gate refresh contract is absent: $owner_gate_contract"
done
jq -n -e '
  def exact_line($actual; $expected):
    $actual == $expected or $actual == ($expected + "\n");
  exact_line("build\n"; "build") and
  exact_line("codex-k8s/kodex/.github/workflows/build-release.yml@refs/heads/main\n";
    "codex-k8s/kodex/.github/workflows/build-release.yml@refs/heads/main") and
  (exact_line("build\nextra"; "build") | not)
' >/dev/null || fail 'runner owner gate exact-line normalization contract is invalid'
rg -Fq 'reconcile_image_admission_policy_parameters' \
  "$repository_root/tools/install/deploy-platform.sh" ||
  fail 'immutable image admission parameters do not have a release reconciliation path'
(
  context=default
  namespace=kodex-system
  render_file=/dev/null
  kubectl() {
    printf '%s' '{"spec":{"revision":"same"}}'
  }
  yq() {
    printf '%s' '{"spec":{"revision":"same"}}'
  }
  source <(sed -n '/^reconcile_image_admission_policy_parameters() {$/,/^}$/p' \
    "$repository_root/tools/install/deploy-platform.sh")
  reconcile_image_admission_policy_parameters
) || fail 'unchanged image admission parameters make an idempotent apply fail'
grep -Fq 'KODEX_DISABLE_OBSERVABILITY=true' "$repository_root/.kodex-env.example" ||
  fail 'bundled install does not disable unavailable external telemetry exporters by default'
grep -Fq 'KODEX_OIDC_CONNECT_ADDRESS=sso.identity.svc.cluster.local:443' \
  "$repository_root/.kodex-env.example" ||
  fail 'bundled install does not use the OIDC Service port'
grep -Fq 'KODEX_OIDC_POD_COMPONENT=identity-provider' \
  "$repository_root/.kodex-env.example" ||
  fail 'bundled OIDC selector disagrees with the Keycloak workload labels'
rg -Fq 'tools/install/verify-oidc-target.sh' "$repository_root/install.sh" ||
  fail 'platform release does not verify its exact OIDC NetworkPolicy target'
grep -Fq 'KODEX_DISABLE_OBSERVABILITY:-true' \
  "$repository_root/install.sh" "$repository_root/tools/install/configure-github.sh" ||
  fail 'installer and GitHub configuration disagree on the external telemetry default'
pull_material="$temporary_directory/pull-material"
mkdir -p \
  "$pull_material/registry/pull" \
  "$pull_material/material/kodex/image-registry/pull" \
  "$pull_material/projections/kodex-image-registry-pull"
jq -n '{auths:{"kodex-image-registry.kodex-system.svc.cluster.local:5000":{auth:"test-auth"}}}' \
  >"$pull_material/registry/pull/dockerconfig.json"
for target in \
  "$pull_material/material/kodex/image-registry/pull/dockerconfigjson" \
  "$pull_material/projections/kodex-image-registry-pull/pull-dockerconfigjson" \
  "$pull_material/projections/kodex-image-registry-pull/probe-dockerconfig.json"; do
  install -m 0600 "$pull_material/registry/pull/dockerconfig.json" "$target"
done
"$repository_root/tools/install/reconcile-pull-docker-config.sh" \
  --material-directory "$pull_material" --promoted-pull-host images.example.com >/dev/null
pull_sha256=$(sha256sum "$pull_material/registry/pull/dockerconfig.json" | awk '{print $1}')
jq -e '
  (.auths | keys | sort) == [
    "images.example.com",
    "kodex-image-registry.kodex-system.svc.cluster.local:5000"
  ] and ([.auths[].auth] | unique) == ["test-auth"]
' "$pull_material/registry/pull/dockerconfig.json" >/dev/null ||
  fail 'existing pull Docker config was not canonicalized'
"$repository_root/tools/install/reconcile-pull-docker-config.sh" \
  --material-directory "$pull_material" --promoted-pull-host images.example.com >/dev/null
[[ "$(sha256sum "$pull_material/registry/pull/dockerconfig.json" | awk '{print $1}')" == "$pull_sha256" ]] ||
  fail 'pull Docker config reconciliation is not idempotent'
for target in \
  "$pull_material/material/kodex/image-registry/pull/dockerconfigjson" \
  "$pull_material/projections/kodex-image-registry-pull/pull-dockerconfigjson" \
  "$pull_material/projections/kodex-image-registry-pull/probe-dockerconfig.json"; do
  [[ "$(sha256sum "$target" | awk '{print $1}')" == "$pull_sha256" ]] ||
    fail 'pull Docker config copies disagree after reconciliation'
done
if rg -Fq 'select(.kind != "PodMonitor" and .kind != "ServiceMonitor" and .kind != "PrometheusRule")' \
  "$repository_root/tools/release/render-web-only.sh"; then
  fail 'external exporter disablement removes Prometheus discovery resources'
fi
for monitoring_kind in PodMonitor ServiceMonitor PrometheusRule; do
  MONITORING_KIND="$monitoring_kind" yq -e \
    'select(.kind == strenv(MONITORING_KIND))' \
    < <(kubectl kustomize "$repository_root/deploy/k8s/profiles/web-only") >/dev/null ||
    fail "web-only profile does not contain $monitoring_kind resources"
done
(
  runtime_directory="$temporary_directory/render-filter-runtime"
  render_file="$runtime_directory/release.yaml"
  temporary_directory="$runtime_directory/output"
  mkdir -p "$temporary_directory"
  printf '%s\n' 'apiVersion: v1' 'kind: Namespace' >"$render_file"
  yq() {
    command cat -- "$2"
  }
  # Execute the production helper under set -u instead of checking syntax only.
  source <(sed -n '/^render_filter() {$/,/^}$/p' \
    "$repository_root/tools/install/deploy-platform.sh")
  render_filter_output=$(render_filter known '.')
  [[ "$render_filter_output" == "$temporary_directory/known.yaml" ]] ||
    fail 'release render helper returned an unexpected path'
  cmp -s "$render_file" "$render_filter_output" ||
    fail 'release render helper did not materialize the filtered manifest'
)

for firewall_contract in \
  'systemctl disable --now nftables' \
  'nft delete table inet kodex_fw' \
  'ufw --force reset' \
  'ufw default deny routed' \
  'ufw allow in on cni0 proto tcp from "$pod_cidr" to "$api_address" port 6443' \
  'ufw allow in on cni0 proto tcp from "$pod_cidr" to "$server_public_ip" port 10250' \
  'ufw allow in on cni0 proto tcp from "$pod_cidr" to "$host_service_address" port 3080' \
  'ufw allow in on cni0 proto tcp from "$pod_cidr" to "$host_service_address" port 18080' \
  'ufw route allow proto tcp from any to "$pod_cidr" port 80' \
  'ufw route allow proto tcp from any to "$pod_cidr" port 443' \
  'ufw show added' \
  'host firewall rules differ from the exact supported policy'; do
  rg -Fq "$firewall_contract" "$repository_root/tools/install/prepare-host.sh" ||
    fail "bare-metal firewall contract is absent: $firewall_contract"
done
for ipv6_bridge_contract in \
  '--server-public-ipv6-address "${KODEX_SERVER_PUBLIC_IPV6_ADDRESS:-}"' \
  'ipv6_ingress_bridge_script="$script_directory/configure-ipv6-ingress-bridge.sh"' \
  '"$ipv6_ingress_bridge_script" --mode preflight' \
  '"$ipv6_ingress_bridge_script" --mode apply' \
  '"$ipv6_ingress_bridge_script" --mode readback'; do
  rg -Fq -- "$ipv6_bridge_contract" \
    "$repository_root/install.sh" "$repository_root/tools/install/prepare-host.sh" ||
    fail "bare-metal IPv6 ingress bridge contract is absent: $ipv6_bridge_contract"
done
rg -Fq 'KODEX_SERVER_PUBLIC_IPV6_ADDRESS' \
  "$repository_root/tools/install/write-env-file.sh" "$repository_root/.kodex-env.example" ||
  fail 'public IPv6 address is absent from the env contract'
rg -Fq '"$script_directory/configure-ipv6-ingress-bridge.sh" --mode apply' \
  "$repository_root/tools/install/reset-host.sh" ||
  fail 'host reset does not retire the IPv6 ingress bridge'
rg -Fq 'legacy kodex_fw nftables policy remains active' \
  "$repository_root/tools/install/reset-host.sh" ||
  fail 'host reset does not reject the legacy nftables policy'
rg -Fq 'node_ready=true' "$repository_root/tools/install/prepare-host.sh" ||
  fail 'bare-metal installer does not wait for a ready Kubernetes node'
rg -Fq 'no ready Kubernetes node became available' \
  "$repository_root/tools/install/prepare-host.sh" ||
  fail 'bare-metal installer does not report a node readiness timeout'
rg -Fq 'dnsutils' "$repository_root/tools/install/prepare-host.sh" ||
  fail 'bare-metal installer does not install the DNS preflight client'
rg -Fq 'for command_name in certutil cosign dig docker go helm node npm kubectl nsc tsh yq' \
  "$repository_root/tools/install/prepare-host.sh" ||
  fail 'bare-metal host readback does not require the development toolchain'
for host_tool_contract in \
  'locked_host_packages=(containerd docker-buildx docker-compose-v2 docker.io runc)' \
  '"name": "node"' \
  '"name": "teleport-client"' \
  'tsh version --format=json' \
  'systemctl enable --now docker'; do
  rg -Fq -- "$host_tool_contract" \
    "$repository_root/tools/install/prepare-host.sh" \
    "$repository_root/tools/install/components.lock.json" ||
    fail "bare-metal development tool contract is absent: $host_tool_contract"
done
for remote_contract in \
  'KODEX_DEV_TLS_MODE=public-acme' \
  'preflight-public-hosts.sh' \
  'prepare-playwright-browser.sh' \
  'KODEX_E2E_BASE_HOST_RESOLUTION=loopback' \
  'cluster_marker=/var/lib/kodex-dev/cluster-identity.json' \
  'sudo -n cat /etc/rancher/k3s/k3s.yaml' \
  'trap cleanup EXIT' \
  '--expected-sha <40-hex-commit>' \
  'host-preflight|host-apply|host-readback|up|status|smoke|e2e|acceptance|down|teleport'; do
  rg -Fq -- "$remote_contract" \
    "$repository_root/tools/dev/remote-dev.sh" "$repository_root/dev.sh" \
    "$repository_root/.kodex-remote-env.example" ||
    fail "remote development contract is absent: $remote_contract"
done
for browser_contract in \
  'node_modules/.bin/playwright' \
  'sudo -n "$node_binary" "$playwright_cli" install-deps chromium' \
  '"$playwright_cli" install chromium' \
  'chromium.launch({ headless: true })'; do
  rg -Fq -- "$browser_contract" \
    "$repository_root/tools/dev/prepare-playwright-browser.sh" ||
    fail "remote Playwright preparation contract is absent: $browser_contract"
done
for teleport_contract in \
  'teleport-teleport-host@kubernetescrd' \
  '.kind = "ServersTransport"' \
  '.spec.serverName = strenv(HOST)' \
  '.spec.insecureSkipVerify = false' \
  '.spec.rootCAsSecrets = ["teleport-host-internal-ca"]' \
  'kodex-teleport-dev-observer' \
  'expected_role=$(render_kubernetes_role' \
  '($actual | normalize_rules) == ($expected | normalize_rules)'; do
  rg -Fq -- "$teleport_contract" "$repository_root/infra/teleport/bootstrap.sh" ||
    fail "Teleport route contract is absent: $teleport_contract"
done
for teleport_host_contract in \
  '/etc/systemd/system/teleport.service' \
  'systemctl enable teleport' \
  'kind:"role",version:"v8",metadata:{name:"kodex-dev-access"}' \
  'kubernetes_groups:[env.KUBERNETES_GROUP]' \
  '(.[0].spec | keys | sort) == ["allow","deny","options"]' \
  '.[0].spec.allow.kubernetes_groups == [$group]' \
  'jq -n --rawfile client_id "$github_client_id_file"' \
  'https://$host/v1/webapi/github/callback' \
  'SSL_CERT_FILE="$trust_bundle_file" tctl "$@"' \
  'Environment=SSL_CERT_FILE=/var/lib/teleport/certs/trust-bundle.pem' \
  'teleport_ctl --config="$config_file" get github/github --format=json --with-secrets'; do
  rg -Fq -- "$teleport_host_contract" "$repository_root/infra/teleport/bootstrap-host.sh" ||
    fail "Teleport host contract is absent: $teleport_host_contract"
done
if rg -n 'kubernetes_groups:\["system:masters"\]|kubectl -n teleport exec|teleport-cluster' \
  "$repository_root/infra/teleport/bootstrap.sh" >/dev/null; then
  fail 'retired in-cluster or owner-level Teleport access remains'
fi
for public_preflight_contract in \
  'challenge_path="/.well-known/acme-challenge/$challenge_token"' \
  '[[ "$body" == "$challenge_token" ]]' \
  'socket.create_connection((sys.argv[1], 443)' \
  'https://letsdebug.net' \
  '.result.ok == true' \
  'https://check-host.net/check-tcp' \
  'successful >= 1'; do
  rg -Fq -- "$public_preflight_contract" "$repository_root/tools/dev/preflight-public-hosts.sh" ||
    fail "public certificate preflight contract is absent: $public_preflight_contract"
done
rg -Fq '.disable = ["traefik"]' "$repository_root/tools/install/prepare-host.sh" ||
  fail 'bare-metal k3s does not disable the bundled Traefik release'
rg -Fq 'systemctl restart k3s' "$repository_root/tools/install/prepare-host.sh" ||
  fail 'bare-metal host apply does not activate changed k3s configuration'
for stable_api_contract in \
  'local_api_interface=kodex-api0' \
  'local_api_service=kodex-local-api-address.service' \
  'read_local_api_address' \
  '."advertise-address" = strenv(LOCAL_API_ADDRESS)' \
  '."tls-san" += [strenv(LOCAL_API_ADDRESS)]'; do
  rg -Fq "$stable_api_contract" "$repository_root/tools/install/prepare-host.sh" ||
    fail "bare-metal host apply does not preserve the stable API endpoint: $stable_api_contract"
done
for resolver_contract in \
  'k3s_resolver_file=/etc/rancher/k3s/resolv.conf' \
  'source_file=/run/systemd/resolve/resolv.conf' \
  'configure_k3s_resolver' \
  '."resolv-conf" = strenv(K3S_RESOLVER_FILE)' \
  'readback_k3s_resolver' \
  "\$1 == \"search\" || \$1 == \"domain\""; do
  rg -Fq "$resolver_contract" "$repository_root/tools/install/prepare-host.sh" ||
    fail "bare-metal k3s resolver contract is absent: $resolver_contract"
done
# Обе точки установки должны использовать один загрузчик с повторами.
bash -n "$repository_root/tools/install/artifact-download.sh"
rg -Fxq 'source "$script_directory/artifact-download.sh"' "$repository_root/tools/install/prepare-host.sh" ||
  fail 'bare-metal installer does not use the shared downloader'
rg -Fxq 'source "$script_directory/../install/artifact-download.sh"' "$repository_root/tools/dev/install-user-material-tools.sh" ||
  fail 'user tools installer does not use the shared downloader'
rg -Fq -- '--retry 5 --retry-all-errors --retry-delay 2 --connect-timeout 15' \
  "$repository_root/tools/install/artifact-download.sh" ||
  fail 'bare-metal artifact downloads do not tolerate transient network failures'

identity_inputs="$temporary_directory/identity-inputs"
identity_material="$temporary_directory/identity-material"
mkdir -p "$identity_inputs" "$identity_material"
printf '%s' kodex-admin >"$identity_inputs/admin-username"
printf '%s' 'test-admin-initial-password' >"$identity_inputs/admin-password"
printf '%s' kodex-owner >"$identity_inputs/owner-username"
printf '%s' owner@example.com >"$identity_inputs/owner-email"
printf '%s' 'test-owner-initial-password' >"$identity_inputs/owner-password"
"$repository_root/tools/deploy/generate-identity-material.sh" \
  --material-directory "$identity_material" \
  --admin-username-file "$identity_inputs/admin-username" \
  --admin-initial-password-file "$identity_inputs/admin-password" \
  --owner-username-file "$identity_inputs/owner-username" \
  --owner-email-file "$identity_inputs/owner-email" \
  --owner-initial-password-file "$identity_inputs/owner-password" >/dev/null
for surface in control-center grafana headlamp; do
  cookie_secret="$identity_material/management/oauth2-$surface/cookie-secret"
  [[ "$(wc -c <"$cookie_secret")" -eq 32 ]] ||
    fail "generated OAuth2 Proxy cookie Secret length is invalid: $surface"
  [[ "$(stat -c '%a' "$cookie_secret")" == 600 ]] ||
    fail "generated OAuth2 Proxy cookie Secret mode is invalid: $surface"
done

"$repository_root/scripts/tests/remote-disposable-cluster-contract-test.sh" >/dev/null

printf 'Kodex install contract tests passed\n'
