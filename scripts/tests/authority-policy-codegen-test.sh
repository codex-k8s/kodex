#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf 'Authority policy codegen test failed: %s\n' "$*" >&2
  exit 1
}

repository_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
temporary_directory=$(mktemp -d)
trap 'rm -rf -- "$temporary_directory"' EXIT
generated="$temporary_directory/authority-policy-110.json"
canonical="$repository_root/deploy/k8s/base/internal-rpc-authority-publisher/authority-policy.json"
predecessor="$repository_root/tools/release/fixtures/authority-policy-revision110.json"
candidate="$temporary_directory/authority-policy-111.json"

(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen \
    --output "$generated" --policy-revision 110 \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' \
    --oidc-audience kodex-control-api
)

cmp -s "$generated" "$predecessor" || fail 'generated revision 110 differs from the frozen predecessor'
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen \
    --output "$candidate" --policy-revision 111 \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$generated" '
  "platform.integrations.kubernetes.file.cleanup.repair" as $operation |
  .policy_revision == 111 and
  ([.policy.operation_bindings[] | select(.operation_id == $operation)] |
    length == 1 and all(.[];
      .full_method == "/controlplane.v1.ManagedKubernetesFileService/RepairManagedKubernetesFileCleanup" and
      .caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
      .authority_proof_producer_id == "control-plane.oidc" and .permission == $operation and
      .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and .project_required == false and
      .request_profile == {mode:"UNARY_PROTO_SHA256",resource:"FORBIDDEN",version:"FORBIDDEN",attempt:"FORBIDDEN",idempotency:"FORBIDDEN"})) and
  ([.policy.authority_proof_producers[] | select(.allowed_operation_ids | index($operation)) |
    .producer_id] == ["control-plane.oidc"]) and
  ((.policy_revision = 110 |
     .policy.operation_bindings |= map(select(.operation_id != $operation)) |
     .policy.authority_proof_producers[] |=
       if .producer_id == "control-plane.oidc"
       then .allowed_operation_ids |= map(select(. != $operation))
       else .
       end) == $predecessor[0])
' "$candidate" >/dev/null || fail 'candidate policy must add exactly the owner FILE cleanup operation'
jq -e '
  def provider_operations: [
    "platform.provider-accounts.credential.renew",
    "platform.provider-accounts.credential.renewal.observe",
    "platform.provider-accounts.model-catalog.observe",
    "platform.provider-credentials.api-key.materialize",
    "platform.provider-credentials.cleanup",
    "platform.provider-credentials.device-authorize.get",
    "platform.provider-credentials.device-authorize.start",
    "platform.provider-credentials.materialization.discard",
    "platform.provider-credentials.readiness.check"
  ];
  .v == 1 and .policy.default_decision == "DENY" and
  .policy_revision == 133 and .policy.authority_abi_version == 2 and
  ([
    .policy.operation_bindings[] |
    select(.full_method | startswith("/controlplane.v1.PersonalEmailMailboxService/"))
   ] as $email |
   ([$email[].operation_id] | sort) == [
    "platform.email-mailboxes.mine.create", "platform.email-mailboxes.mine.list",
    "platform.email-mailboxes.ownership.configure", "platform.email-mailboxes.ownership.read",
    "platform.email-mailboxes.ownership.revoke", "platform.email-mailboxes.receipts.read"
   ] and all($email[];
     .caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
     .authority_proof_producer_id == "control-plane.oidc" and .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and
     .project_required == false and .permission == .operation_id and
     .request_profile.mode == "UNARY_PROTO_SHA256" and .request_profile.attempt == "FORBIDDEN")) and
  ([.policy.operation_bindings[] | select(.full_method | test("\\.ManagedSSH"))] as $ssh |
   ($ssh | length) == 15 and
   ([$ssh[] | select(.operation_id | startswith("platform.integrations.ssh.setup.")) |
     select(.caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
       .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"])] | length) == 3 and
   ([$ssh[] | select(.operation_id | test("^platform\\.runtime\\.ssh\\.(setup|health|execution)\\.")) |
     select(.caller_workload_id == "secret-broker" and .target_workload_id == "control-plane" and
       .authority_sources == ["DOMAIN_STATE"])] | length) == 8 and
   ([$ssh[] | select(.operation_id == "platform.runtime.ssh.invocation.read") |
     select(.caller_workload_id == "runtime-controller" and .target_workload_id == "control-plane" and
       .authority_sources == ["DOMAIN_STATE"])] | length) == 1 and
   ([$ssh[] | select(.operation_id | IN("ssh.health.probe", "ssh.execute", "ssh.reconcile")) |
     select(.caller_workload_id == "integration-gateway" and .target_workload_id == "secret-broker" and
       .authority_proof_producer_id == "secret-broker.managed-ssh" and
       .authority_sources == ["DOMAIN_STATE"])] | length) == 3 and
   all($ssh[]; .permission == .operation_id and .continuation == null and
     .project_required == false and .request_profile ==
       {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"})) and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.command.telegram-subscription.configure") |
    select(.caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
      .authority_proof_producer_id == "control-plane.oidc" and .project_required == true and
      .permission == .operation_id and .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and
      .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"REQUIRED"})] | length) == 1 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.query.telegram-subscription.get" or .operation_id == "platform.query.interaction-deliveries.list") |
    select(.caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
      .authority_proof_producer_id == "control-plane.oidc" and .project_required == true and
      .permission == .operation_id and .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and
      .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"})] | length) == 2 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.interactions.deliveries.begin") |
    select(.caller_workload_id == "interaction-gateway" and .target_workload_id == "control-plane" and
      .authority_proof_producer_id == "control-plane.interaction-gateway" and .project_required == false and
      .permission == .operation_id and .authority_sources == ["DOMAIN_STATE"] and
      .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"})] | length) == 1 and
	([.policy.operation_bindings[] | select(.operation_id == "platform.oidc.session.resolve" or
	  .operation_id == "platform.oidc.session.closure.get" or .operation_id == "platform.oidc.session.revoke") |
	  select(.caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
	    .authority_proof_producer_id == "control-plane.oidc" and .project_required == false and .permission == .operation_id and
	    .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"})] | length) == 3 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.provider-accounts.credential.renewal.work.check" or
      .operation_id == "platform.provider-accounts.credential.renewal.authorize" or .operation_id == "platform.provider-accounts.credential.renewal.validate") |
    select(.caller_workload_id == "secret-broker" and .target_workload_id == "control-plane" and
      .authority_proof_producer_id == "control-plane.secret-broker" and .project_required == false and
      .permission == .operation_id and .authority_sources == ["DOMAIN_STATE"] and
      .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"})] | length) == 3 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.query.artifact-revisions.list" or .operation_id == "platform.query.artifact-revisions.get") |
    select(.caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and .project_required == false and
      .authority_proof_producer_id == "control-plane.oidc" and .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and
      .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"REQUIRED","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"})] | length) == 2 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.command.artifact-revisions.download") |
    select(.caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and .project_required == false and
      .authority_proof_producer_id == "control-plane.oidc" and .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and
      .request_profile == {"mode":"STREAM_SESSION","resource":"FORBIDDEN","version":"REQUIRED","attempt":"FORBIDDEN","idempotency":"REQUIRED"})] | length) == 1 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.query.organization.role-images.vulnerability-report.get" or .operation_id == "platform.query.role-images.vulnerability-report.get") |
    select(.caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and .project_required == false and
      .authority_proof_producer_id == "control-plane.oidc" and .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and
      .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"REQUIRED","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"})] | length) == 2 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.command.organization.role-images.risk.decide" or .operation_id == "platform.command.role-images.risk.decide") |
    select(.caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and .project_required == false and
      .authority_proof_producer_id == "control-plane.oidc" and .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and
      .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"REQUIRED","version":"REQUIRED","attempt":"FORBIDDEN","idempotency":"REQUIRED"})] | length) == 2 and
  all(.policy.operation_bindings[] | select(.operation_id | contains("role-images.risk.decide") or contains("vulnerability-report.get"));
    .caller_workload_id == "control-api-gateway" and .permission == .operation_id) and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.role-images.admission.fail" or .operation_id == "platform.role-images.admission.expire") |
    select(.caller_workload_id == "image-admission" and .target_workload_id == "control-plane" and .project_required == false and
      .authority_proof_producer_id == "control-plane.image-admission" and
      .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"})] | length) == 2 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.command.system-assistant.integration-grants.change") |
    select(.caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and .project_required == false and
      .authority_proof_producer_id == "control-plane.oidc" and
      .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"REQUIRED","attempt":"FORBIDDEN","idempotency":"REQUIRED"})] | length) == 1 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.query.system-assistant.integration-grant-candidates.get") |
    select(.caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and .project_required == false and
      .authority_proof_producer_id == "control-plane.oidc" and
      .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"})] | length) == 1 and
  ([.policy.operation_bindings[] | select(.operation_id | contains("organization.runtime") or contains("organization.role-images")) |
    select(.caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
      .authority_proof_producer_id == "control-plane.oidc" and .project_required == false and
      .request_profile.mode == "UNARY_PROTO_SHA256" and .request_profile.attempt == "FORBIDDEN")] | length) == 10 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.command.organization.runtime-secret-drafts.create" or
      .operation_id == "platform.command.organization.runtime-environment-drafts.create" or
      .operation_id == "platform.organization.role-images.recipes.manage") |
    select(.request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"REQUIRED"})] | length) == 3 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.command.organization.role-images.promote") |
    select(.request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"REQUIRED","version":"REQUIRED","attempt":"FORBIDDEN","idempotency":"REQUIRED"})] | length) == 1 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.organization.role-images.recipes.get" or
      .operation_id == "platform.organization.role-images.recipe-revisions.list") |
    select(.request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"REQUIRED","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"})] | length) == 2 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.organization.role-images.recipes.list" or
      .operation_id == "platform.query.organization.runtime-secrets.list") |
    select(.request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"})] | length) == 2 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.command.role-images.copy" or .operation_id == "platform.command.integration-definitions.copy" or .operation_id == "platform.command.role-images.archive-configuration" or .operation_id == "platform.command.integration-definitions.archive") |
    select(.caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and .project_required == false and
      .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"REQUIRED","version":"REQUIRED","attempt":"FORBIDDEN","idempotency":"REQUIRED"})] | length) == 4 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.command.prompt-templates.create-draft" or .operation_id == "platform.command.role-image-revisions.create-draft") |
    select(.caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and .project_required == true)] | length) == 2 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.command.integration-definitions.create-draft") |
    select(.caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and .project_required == false)] | length) == 1 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.query.provider-accounts.blockers.list") |
    select(.caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
      .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"REQUIRED","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"})] | length) == 1 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.command.provider-accounts.queued-work.cancel" or .operation_id == "platform.command.provider-accounts.concurrency.set") |
    select(.caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
      .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"REQUIRED","version":"REQUIRED","attempt":"FORBIDDEN","idempotency":"REQUIRED"})] | length) == 2 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.runtime.execution.artifact.stream") |
    select(.caller_workload_id == "runtime-controller" and .target_workload_id == "control-plane" and .project_required == false and
      .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"})] | length) == 1 and
  ([.policy.operation_bindings[] | select(.operation_id | startswith("platform.runtime.files.")) |
    select(.caller_workload_id == "runtime-controller" and .target_workload_id == "control-plane" and .project_required == false and
      .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"})] | length) == 4 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.query.artifact-binding-targets.list" or .operation_id == "platform.query.run-attachment-eligibility.get") |
    select(.caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
      .authority_proof_producer_id == "control-plane.oidc" and .project_required == false and
      .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"REQUIRED","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"})] | length) == 2 and
  ([.policy.operation_bindings[] | select(.operation_id | startswith("platform.configuration-writebacks.work.")) |
    select(.caller_workload_id == "integration-gateway" and .target_workload_id == "control-plane" and .project_required == false and
      .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"})] | length) == 5 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.query.configuration-writebacks.get" or .operation_id == "platform.query.configuration-writebacks.list") |
    select(.request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"REQUIRED","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"} and .project_required == false)] | length) == 2 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.command.role-image-writebacks.prepare" or .operation_id == "platform.command.integration-definition-writebacks.prepare" or .operation_id == "platform.command.configuration-writebacks.approve" or .operation_id == "platform.command.configuration-writebacks.reject" or .operation_id == "platform.command.configuration-writebacks.cancel") |
    select(.request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"REQUIRED","version":"REQUIRED","attempt":"FORBIDDEN","idempotency":"REQUIRED"} and .project_required == false)] | length) == 5 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.query.agent-effective-capabilities.get" and
    .full_method == "/controlplane.v1.PlatformQueryService/GetAgentEffectiveCapabilities" and
    .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"REQUIRED","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"} and .project_required == false)] | length) == 1 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.query.config-overlays.revisions.list" or .operation_id == "platform.query.config-overlays.revisions.get") |
    select(.request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"REQUIRED","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"} and .project_required == false)] | length) == 2 and
	(.policy.authority_proof_producers | length) == 19 and
  ([.policy.operation_bindings[] | select(.caller_workload_id == "integration-gateway" and .target_workload_id == "secret-broker") | .operation_id]) ==
    ["kubernetes.cancel", "kubernetes.execute", "kubernetes.readiness", "kubernetes.stream.exchange", "platform.ssh-compose.credential.project", "ssh.execute", "ssh.health.probe", "ssh.reconcile"] and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.ssh-compose.credential.project" and
    .full_method == "/secretbroker.v1.RuntimeCredentialProjectionService/ProjectSSHComposeCredential" and
    .authority_proof_producer_id == "secret-broker.ssh-compose-projection" and
    .permission == "platform.ssh-compose.credential.project" and .project_required == false and
    .authority_sources == ["DOMAIN_STATE"])] | length) == 1 and
  ([.policy.authority_proof_producers[] | select(.producer_id == "secret-broker.ssh-compose-projection" and
    .caller_workload_id == "integration-gateway" and .owner_workload_id == "control-plane" and
    .application_credential == "PLATFORM_WORKER_GRANT" and
    .allowed_operation_ids == ["platform.ssh-compose.credential.project"])] | length) == 1 and
  ([.policy.authority_proof_producers[] | select(.caller_workload_id == "image-admission-controller")] | length) == 0 and
  ([.policy.operation_bindings[] | select(.caller_workload_id == "image-admission-controller")] | length) == 0 and
  ([.policy.operation_bindings[] | select(.caller_workload_id == "email-bridge") | .operation_id] | sort) ==
    ["platform.email.authorization.resolve", "platform.email.configuration.report", "platform.email.effect-receipts.report", "platform.email.reconciliation.resolve"] and
  all(.policy.operation_bindings[] | select(.caller_workload_id == "email-bridge");
    .authority_proof_producer_id == "control-plane.email-bridge" and
    .target_workload_id == "control-plane" and .project_required == false and
    .authority_sources == ["DOMAIN_STATE"] and
    .caller_spiffe_id == "spiffe://kodex.local/ns/kodex-system/sa/email-bridge") and
  ([.policy.authority_proof_producers[] | select(.producer_id == "control-plane.email-bridge" and
    .caller_workload_id == "email-bridge" and .owner_workload_id == "control-plane" and
    .application_credential == "PLATFORM_WORKER_GRANT" and
    .application_credential_audience == "urn:kodex:platform-worker:email-bridge" and
    .application_credential_trust_bundle_id == "email-bridge-platform-worker-grants-g1" and
    .allowed_operation_ids == ["platform.email.authorization.resolve", "platform.email.configuration.report", "platform.email.effect-receipts.report", "platform.email.reconciliation.resolve"])] | length) == 1 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.email.effect-receipts.report" and
    .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"REQUIRED"})] | length) == 1 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.email.configuration.report" and
    .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"})] | length) == 1 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.command.email-mailbox.drafts.create" and
    .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"REQUIRED"})] | length) == 1 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.command.email-mailbox.configurations.bind" and
    .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"REQUIRED","version":"REQUIRED","attempt":"FORBIDDEN","idempotency":"REQUIRED"})] | length) == 1 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.command.email-effects.reconcile" and
    .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"REQUIRED","version":"REQUIRED","attempt":"FORBIDDEN","idempotency":"REQUIRED"})] | length) == 1 and
  ((.policy.operation_bindings | map(.operation_id) | unique | length) ==
   (.policy.operation_bindings | length)) and
  all(.policy.operation_bindings[];
    .permission != "" and .full_method != "" and
    ((has("continuation") and (has("authority_proof_producer_id") | not)) or
      ((has("continuation") | not) and .authority_proof_producer_id != "")) and
    (.request_profile.mode == "UNARY_PROTO_SHA256" or .request_profile.mode == "STREAM_SESSION")) and
  ([.policy.operation_bindings[] |
		select(.authority_proof_producer_id == "secret-broker.provider-credential-materializer") | .operation_id] | sort) == provider_operations and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.provider-accounts.model-catalog.observe" and
    .permission == "platform.provider-accounts.model-catalog.observe" and
    .full_method == "/controlplane.v1.ProviderCredentialMaterializerService/ObserveProviderModelCatalog" and
    .project_required == false and .authority_sources == ["DOMAIN_STATE"] and
    .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"})] | length) == 1 and
	all(.policy.operation_bindings[] | select(.authority_proof_producer_id == "secret-broker.provider-credential-materializer");
		.caller_workload_id == "control-plane" and
		.caller_spiffe_id == "spiffe://kodex.local/ns/kodex-system/sa/control-plane" and
    .target_spiffe_id == "spiffe://kodex.local/ns/kodex-system/sa/secret-broker" and
    .audience == "urn:kodex:internal-rpc:secret-broker" and
    .target_tls_server_name == "secret-broker.kodex-system.svc.cluster.local") and
  ([.policy.operation_bindings[] | select(.caller_workload_id == "runtime-controller" and .target_workload_id == "secret-broker") | .operation_id] | sort) ==
    ["platform.runtime.credentials.materialize", "platform.runtime.credentials.readiness.check", "platform.runtime.credentials.system-assistant.materialize"] and
  all(.policy.operation_bindings[] | select(.caller_workload_id == "runtime-controller" and .target_workload_id == "secret-broker");
    .project_required == (.operation_id == "platform.runtime.credentials.materialize") and .authority_sources == ["DOMAIN_STATE", "OIDC_SESSION", "RUNTIME_EXECUTION"]) and
  ([.policy.operation_bindings[] | select(.caller_workload_id == "stt-tts-service" and .target_workload_id == "secret-broker") | .operation_id]) ==
    ["platform.stt.credential.project"] and
  all(.policy.operation_bindings[] | select(.caller_workload_id == "stt-tts-service" and .target_workload_id == "secret-broker");
    .project_required == false and .authority_sources == ["DOMAIN_STATE", "OIDC_SESSION", "RUNTIME_EXECUTION"]) and
  ([.policy.operation_bindings[] |
    select(.operation_id == "platform.provider-credentials.cleanup" and
      .permission == "platform.provider-credentials.cleanup" and
      .full_method == "/controlplane.v1.ProviderCredentialMaterializerService/CleanupProviderCredential" and
      .caller_workload_id == "control-plane" and
      .target_workload_id == "secret-broker" and
      .authority_proof_producer_id == "secret-broker.provider-credential-materializer" and
      .authority_sources == ["DOMAIN_STATE"] and
      .project_required == false)] | length) == 1 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.stt.model-catalog.get" and
      .caller_workload_id == "control-api-gateway" and .target_workload_id == "stt-tts-service" and
      .authority_proof_producer_id == "control-plane.oidc-stt" and
      .full_method == "/stt.v1.SpeechToTextService/GetModelCatalog" and .project_required == false and .permission == "system.configuration.manage" and
      .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"})] | length) == 1 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.stt.transcribe" and
      .caller_workload_id == "control-api-gateway" and .target_workload_id == "stt-tts-service" and
      .full_method == "/stt.v1.SpeechToTextService/Transcribe" and .project_required == false and .permission == "platform.stt.transcribe" and
      .request_profile == {"mode":"STREAM_SESSION","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"REQUIRED"})] | length) == 1 and
	all(.policy.operation_bindings[] | select(.operation_id == "platform.stt.policy.resolve" or .operation_id == "platform.stt.credential.project");
		.caller_workload_id == "stt-tts-service" and .project_required == false and
		.authority_sources == ["DOMAIN_STATE", "OIDC_SESSION", "RUNTIME_EXECUTION"] and
    (has("authority_proof_producer_id") | not) and
    .continuation.parent_operation_id == "platform.stt.transcribe" and
    .continuation.parent_full_method == "/stt.v1.SpeechToTextService/Transcribe" and
    .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"REQUIRED","version":"REQUIRED","attempt":"FORBIDDEN","idempotency":"REQUIRED"}) and
  all(.policy.operation_bindings[] | select(.operation_id ==
      "platform.command.provider-accounts.device-authorize" or .operation_id ==
      "platform.command.provider-accounts.device-verify" or .operation_id ==
      "platform.command.provider-accounts.device-reauthorize");
    .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"REQUIRED","version":"REQUIRED","attempt":"FORBIDDEN","idempotency":"REQUIRED"}) and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.provider-credentials.device-authorize.start" and
    .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"REQUIRED","version":"FORBIDDEN","attempt":"REQUIRED","idempotency":"REQUIRED"})] | length) == 1 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.provider-credentials.device-authorize.get" and
    .request_profile == {"mode":"UNARY_PROTO_SHA256","resource":"REQUIRED","version":"FORBIDDEN","attempt":"REQUIRED","idempotency":"FORBIDDEN"})] | length) == 1 and
  all(.policy.operation_bindings[] | select(.target_workload_id != "secret-broker" and .target_workload_id != "stt-tts-service");
    .target_workload_id == "control-plane") and
  ([.policy.authority_proof_producers[] |
    select(.producer_id == "secret-broker.provider-credential-materializer")] | length) == 1 and
  all(.policy.authority_proof_producers[] |
    select(.producer_id == "secret-broker.provider-credential-materializer");
    .caller_workload_id == "control-plane" and
    .owner_workload_id == "control-plane" and
    .application_credential == "PLATFORM_WORKER_GRANT" and
    .application_credential_issuer == "https://control-plane.kodex-system.svc.cluster.local/authority/platform-worker/control-plane" and
    .application_credential_audience == "urn:kodex:platform-worker:control-plane" and
    .application_credential_trust_bundle_id == "control-plane-platform-worker-grants-g1" and
    .authority_sources == ["DOMAIN_STATE"] and
    (.allowed_operation_ids | sort) == provider_operations) and
  ([.policy.authority_proof_producers[] | select(.producer_id == "secret-broker.runtime-credential-projection" and
    .caller_workload_id == "runtime-controller" and .allowed_operation_ids ==
      ["platform.runtime.credentials.materialize", "platform.runtime.credentials.readiness.check", "platform.runtime.credentials.system-assistant.materialize"])] | length) == 1 and
	([.policy.authority_proof_producers[] | select(.caller_workload_id == "stt-tts-service")] | length) == 0
' "$canonical" >/dev/null || fail 'canonical policy invariants are invalid'

jq -e '
  def nested_unary: {"mode":"UNARY_PROTO_SHA256","resource":"FORBIDDEN","version":"FORBIDDEN","attempt":"FORBIDDEN","idempotency":"FORBIDDEN"};
  ([.policy.operation_bindings[] | select(.full_method | contains(".ManagedKubernetes"))] | length) == 57 and
  ([.policy.operation_bindings[] |
    select(.operation_id | IN("platform.integrations.kubernetes.file.list", "platform.integrations.kubernetes.file.get")) |
    select(.caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
      .authority_proof_producer_id == "control-plane.oidc" and .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and
      (.full_method | startswith("/controlplane.v1.ManagedKubernetesFileService/")))] | length) == 2 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.runtime.kubernetes.file.prepare") |
    select(.caller_workload_id == "secret-broker" and .target_workload_id == "control-plane" and
      .authority_proof_producer_id == "control-plane.secret-broker" and .authority_sources == ["DOMAIN_STATE"] and
      .full_method == "/controlplane.v1.ManagedKubernetesOwnerService/PrepareManagedKubernetesFileInput")] | length) == 1 and
  all(.policy.operation_bindings[] | select(.full_method | contains(".ManagedKubernetes"));
    .request_profile == nested_unary and .project_required == false and .permission == .operation_id) and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.integrations.kubernetes.capture.get" or .operation_id == "platform.integrations.kubernetes.capture.repair" or .operation_id == "platform.integrations.kubernetes.capture.list" or .operation_id == "platform.integrations.kubernetes.capture.cleanup.repair") | select(.caller_workload_id == "control-api-gateway" and .authority_proof_producer_id == "control-plane.oidc" and .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and (.full_method | startswith("/controlplane.v1.ManagedKubernetesCaptureService/")))] | length) == 4 and
  ([.policy.operation_bindings[] | select(.operation_id | startswith("platform.integrations.kubernetes.port-forward.")) | .operation_id] | sort) ==
    ["platform.integrations.kubernetes.port-forward.close", "platform.integrations.kubernetes.port-forward.get",
     "platform.integrations.kubernetes.port-forward.list", "platform.integrations.kubernetes.port-forward.open"] and
  all(.policy.operation_bindings[] | select(.operation_id | startswith("platform.integrations.kubernetes.port-forward."));
    .caller_workload_id == "control-api-gateway" and .authority_proof_producer_id == "control-plane.oidc" and
    .target_workload_id == "control-plane" and .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and
    (.full_method | startswith("/controlplane.v1.ManagedKubernetesPortForwardConnectionService/"))) and
  ([.policy.operation_bindings[] | select(.operation_id | startswith("platform.artifacts.kubernetes-capture.")) | .operation_id] | sort) ==
    ["platform.artifacts.kubernetes-capture.finalize", "platform.artifacts.kubernetes-capture.get",
     "platform.artifacts.kubernetes-capture.readiness", "platform.artifacts.kubernetes-capture.renew"] and
  all(.policy.operation_bindings[] | select(.operation_id | startswith("platform.artifacts.kubernetes-capture."));
    .caller_workload_id == "artifact-retention" and .authority_proof_producer_id == "control-plane.artifact-retention" and
    .target_workload_id == "control-plane" and .authority_sources == ["DOMAIN_STATE"] and
    .target_spiffe_id == "spiffe://kodex.local/ns/kodex-system/sa/control-plane" and
    .target_tls_server_name == "control-plane.kodex-system.svc.cluster.local" and
    .target_trust_bundle_id == "kodex-internal-ca-g1") and
  ([.policy.authority_proof_producers[] | select(.producer_id == "control-plane.artifact-retention" and
    .caller_workload_id == "artifact-retention" and .owner_workload_id == "control-plane" and
    .application_credential == "PLATFORM_WORKER_GRANT" and
    .application_credential_issuer == "https://control-plane.kodex-system.svc.cluster.local/authority/platform-worker/artifact-retention" and
    .application_credential_audience == "urn:kodex:platform-worker:artifact-retention" and
    .application_credential_trust_bundle_id == "artifact-retention-platform-worker-grants-g1" and
    .allowed_operation_ids == ["platform.artifacts.kubernetes-capture.finalize", "platform.artifacts.kubernetes-capture.get",
      "platform.artifacts.kubernetes-capture.readiness", "platform.artifacts.kubernetes-capture.renew"])] | length) == 1 and
  ([.policy.operation_bindings[] | select(.authority_proof_producer_id == "secret-broker.managed-kubernetes") |
    select(.caller_workload_id == "integration-gateway" and
      .caller_spiffe_id == "spiffe://kodex.local/ns/kodex-system/sa/integration-gateway" and
      .target_workload_id == "secret-broker" and
      .target_spiffe_id == "spiffe://kodex.local/ns/kodex-system/sa/secret-broker" and
      .target_tls_server_name == "secret-broker.kodex-system.svc.cluster.local" and
      .target_trust_bundle_id == "kodex-internal-ca-g1" and .authority_sources == ["DOMAIN_STATE"]) | .operation_id]) ==
    ["kubernetes.cancel", "kubernetes.execute", "kubernetes.readiness", "kubernetes.stream.exchange"] and
  ([.policy.authority_proof_producers[] | select(.producer_id == "secret-broker.managed-kubernetes" and
    .caller_workload_id == "integration-gateway" and .owner_workload_id == "control-plane" and
    .application_credential == "PLATFORM_WORKER_GRANT" and
    .application_credential_trust_bundle_id == "integration-gateway-platform-worker-grants-g1" and
    .allowed_operation_ids == ["kubernetes.cancel", "kubernetes.execute", "kubernetes.readiness", "kubernetes.stream.exchange"])] | length) == 1 and
  ([.policy.operation_bindings[] | select(.operation_id == "platform.runtime.kubernetes.invocation.read" and
    .caller_workload_id == "runtime-controller" and .authority_proof_producer_id == "control-plane.runtime-controller" and
    .full_method == "/controlplane.v1.ManagedKubernetesOwnerService/ReadManagedKubernetesInvocation")] | length) == 1
' "$canonical" >/dev/null || fail 'Kubernetes authority boundaries are invalid'

node "$repository_root/tools/release/service-identity-policy.mjs" check \
  "$canonical" \
  "$repository_root/services/internal/control-plane/internal/app/service-identity-classification.json" \
  "$repository_root/services/internal/control-plane/internal/app/service-identity-policy.json" >/dev/null ||
  fail 'target-owned service identity policy is incomplete'

branding_candidate="$temporary_directory/authority-policy-112.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen \
    --output "$branding_candidate" --policy-revision 112 \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$candidate" '
  ["platform.command.branding.update", "platform.query.branding.get"] as $operations |
  .policy_revision == 112 and
  ([.policy.operation_bindings[] | select(.operation_id as $id | $operations | index($id))] |
    length == 2 and all(.[];
      .caller_workload_id == "control-api-gateway" and
      .target_workload_id == "control-plane" and
      .authority_proof_producer_id == "control-plane.oidc" and
      .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and
      .permission == .operation_id and
      .project_required == false and
      .request_profile == {mode:"UNARY_PROTO_SHA256",resource:"FORBIDDEN",attempt:"FORBIDDEN",
        version:(if .operation_id == $operations[0] then "REQUIRED" else "FORBIDDEN" end),
        idempotency:(if .operation_id == $operations[0] then "REQUIRED" else "FORBIDDEN" end)})) and
  ((.policy_revision = 111 |
     .policy.operation_bindings |= map(select(.operation_id as $id | $operations | index($id) | not)) |
     .policy.authority_proof_producers[].allowed_operation_ids |= map(select(. as $id | $operations | index($id) | not)))
      == $predecessor[0])
' "$branding_candidate" >/dev/null || fail 'branding policy changes a predecessor binding'

personal_telegram_candidate="$temporary_directory/authority-policy-113.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen \
    --output "$personal_telegram_candidate" --policy-revision 113 \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$branding_candidate" '
  ["platform.query.telegram-personal-destination.get",
   "platform.command.telegram-personal-destination.configure",
   "platform.command.telegram-personal-destination.revoke"] as $operations |
  .policy_revision == 113 and
  ([.policy.operation_bindings[] | select(.operation_id as $id | $operations | index($id))] |
    length == 3 and all(.[];
      .caller_workload_id == "control-api-gateway" and
      .target_workload_id == "control-plane" and
      .authority_proof_producer_id == "control-plane.oidc" and
      .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and
      .permission == .operation_id and
      .project_required == true and
      .request_profile == {mode:"UNARY_PROTO_SHA256",resource:"FORBIDDEN",attempt:"FORBIDDEN",version:"FORBIDDEN",
        idempotency:(if .operation_id == $operations[0] then "FORBIDDEN" else "REQUIRED" end)})) and
  ((.policy_revision = 112 |
     .policy.operation_bindings |= map(select(.operation_id as $id | $operations | index($id) | not)) |
     .policy.authority_proof_producers[].allowed_operation_ids |= map(select(. as $id | $operations | index($id) | not)))
      == $predecessor[0])
' "$personal_telegram_candidate" >/dev/null || fail 'personal Telegram policy changes a predecessor binding'

maintenance_candidate="$temporary_directory/authority-policy-maintenance.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --output "$maintenance_candidate" --policy-revision 114 \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$personal_telegram_candidate" '
  "platform.command.maintenance.set" as $operation |
  .policy_revision == 114 and
  ([.policy.operation_bindings[] | select(.operation_id == $operation)] |
    length == 1 and all(.[];
      .caller_workload_id == "control-api-gateway" and
      .target_workload_id == "control-plane" and
      .full_method == "/controlplane.v1.PlatformCommandService/SetMaintenanceMode" and
      .authority_proof_producer_id == "control-plane.oidc" and
      .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and
      .permission == $operation and
      .project_required == false and
      .request_profile == {mode:"UNARY_PROTO_SHA256",resource:"FORBIDDEN",attempt:"FORBIDDEN",
        version:"REQUIRED",idempotency:"REQUIRED"})) and
  ((.policy_revision = 113 |
     .policy.operation_bindings |= map(select(.operation_id != $operation)) |
     .policy.authority_proof_producers[].allowed_operation_ids |= map(select(. != $operation)))
      == $predecessor[0])
' "$maintenance_candidate" >/dev/null || fail 'maintenance policy changes a predecessor binding'

operation_approval_candidate="$temporary_directory/authority-policy-operation-approval.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --output "$operation_approval_candidate" --policy-revision 115 \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$maintenance_candidate" '
  "platform.integrations.operation-approvals.set" as $operation |
  .policy_revision == 115 and
  ([.policy.operation_bindings[] | select(.operation_id == $operation)] |
    length == 1 and all(.[]; .caller_workload_id == "control-api-gateway" and
      .target_workload_id == "control-plane" and
      .full_method == "/controlplane.v1.PlatformCommandService/SetIntegrationOperationApprovals" and
      .authority_proof_producer_id == "control-plane.oidc" and
      .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and
      .permission == $operation and .project_required == false and
      .request_profile == {mode:"UNARY_PROTO_SHA256",resource:"REQUIRED",attempt:"FORBIDDEN",
        version:"REQUIRED",idempotency:"REQUIRED"})) and
  ((.policy_revision = 114 |
     .policy.operation_bindings |= map(select(.operation_id != $operation)) |
     .policy.authority_proof_producers[].allowed_operation_ids |= map(select(. != $operation))) == $predecessor[0])
' "$operation_approval_candidate" >/dev/null || fail 'operation approval policy changes a predecessor binding'

integration_git_preview_candidate="$temporary_directory/authority-policy-integration-git-preview.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --output "$integration_git_preview_candidate" --policy-revision 116 \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$operation_approval_candidate" '
  "platform.command.integration-definition-sources.preview.apply" as $operation |
  .policy_revision == 116 and
  ([.policy.operation_bindings[] | select(.operation_id == $operation)] |
    length == 1 and all(.[]; .caller_workload_id == "control-api-gateway" and
      .target_workload_id == "control-plane" and
      .full_method == "/controlplane.v1.PlatformCommandService/ApplyIntegrationDefinitionGitSourcePreview" and
      .authority_proof_producer_id == "control-plane.oidc" and
      .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and
      .permission == $operation and .project_required == false and
      .request_profile == {mode:"UNARY_PROTO_SHA256",resource:"REQUIRED",attempt:"FORBIDDEN",
        version:"REQUIRED",idempotency:"REQUIRED"})) and
  ((.policy_revision = 115 |
     .policy.operation_bindings |= map(select(.operation_id != $operation)) |
     .policy.authority_proof_producers[].allowed_operation_ids |= map(select(. != $operation))) == $predecessor[0])
' "$integration_git_preview_candidate" >/dev/null || fail 'integration Git preview policy changes a predecessor binding'

run_file_read_preview_candidate="$temporary_directory/authority-policy-run-file-read-preview.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --output "$run_file_read_preview_candidate" --policy-revision 117 \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$integration_git_preview_candidate" '
  "platform.query.run-file-reads.get" as $operation |
  .policy_revision == 117 and
  ([.policy.operation_bindings[] | select(.operation_id == $operation)] |
    length == 1 and all(.[]; .caller_workload_id == "control-api-gateway" and
      .target_workload_id == "control-plane" and
      .full_method == "/controlplane.v1.PlatformQueryService/PreviewRunFileRead" and
      .authority_proof_producer_id == "control-plane.oidc" and
      .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and
      .permission == $operation and .project_required == false and
      .request_profile == {mode:"UNARY_PROTO_SHA256",resource:"REQUIRED",attempt:"FORBIDDEN",
        version:"FORBIDDEN",idempotency:"FORBIDDEN"})) and
  ((.policy_revision = 116 |
     .policy.operation_bindings |= map(select(.operation_id != $operation)) |
     .policy.authority_proof_producers[].allowed_operation_ids |= map(select(. != $operation))) == $predecessor[0])
' "$run_file_read_preview_candidate" >/dev/null || fail 'run file read preview policy changes a predecessor binding'

chat_pins_candidate="$temporary_directory/authority-policy-118.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --output "$chat_pins_candidate" --policy-revision 118 \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$run_file_read_preview_candidate" '
  ["platform.query.chat-pins.list", "platform.command.chat-pins.replace"] as $operations |
  .policy_revision == 118 and
  ([.policy.operation_bindings[] | select(.operation_id as $op | $operations | index($op))] |
    length == 2 and all(.[]; .caller_workload_id == "control-api-gateway" and
      .target_workload_id == "control-plane" and
      .authority_proof_producer_id == "control-plane.oidc" and
      .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and
      .permission == .operation_id and .project_required == false and
      .request_profile.mode == "UNARY_PROTO_SHA256" and
      .request_profile.resource == "FORBIDDEN" and .request_profile.attempt == "FORBIDDEN" and
      (if .operation_id == "platform.query.chat-pins.list" then
        .full_method == "/controlplane.v1.PlatformQueryService/ListChatPins" and
        .request_profile.version == "FORBIDDEN" and .request_profile.idempotency == "FORBIDDEN"
      else
        .full_method == "/controlplane.v1.PlatformCommandService/ReplaceChatPins" and
        .request_profile.version == "REQUIRED" and .request_profile.idempotency == "REQUIRED"
      end))) and
  ((.policy_revision = 117 |
      .policy.operation_bindings |= map(select(.operation_id as $op | ($operations | index($op)) == null)) |
      .policy.authority_proof_producers[].allowed_operation_ids |= map(select(. as $op | ($operations | index($op)) == null))) == $predecessor[0])
' "$chat_pins_candidate" >/dev/null || fail 'chat pin policy changes a predecessor binding'

chat_icons_candidate="$temporary_directory/authority-policy-119.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --output "$chat_icons_candidate" --policy-revision 119 \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$chat_pins_candidate" '
  {"platform.command.projects.icon.set": "/controlplane.v1.PlatformCommandService/SetProjectIcon",
   "platform.command.workflows.icon.set": "/controlplane.v1.PlatformCommandService/SetWorkflowIcon"} as $methods |
  .policy_revision == 119 and
  ([.policy.operation_bindings[] | select($methods[.operation_id] != null)] |
    length == 2 and all(.[]; .caller_workload_id == "control-api-gateway" and
      .target_workload_id == "control-plane" and
      .authority_proof_producer_id == "control-plane.oidc" and
      .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and
      .full_method == $methods[.operation_id] and .permission == .operation_id and
      .project_required == true and
      .request_profile == {mode:"UNARY_PROTO_SHA256",resource:"REQUIRED",version:"REQUIRED",
        attempt:"FORBIDDEN",idempotency:"REQUIRED"})) and
  ((.policy_revision = 118 |
      .policy.operation_bindings |= map(select($methods[.operation_id] == null)) |
      .policy.authority_proof_producers[].allowed_operation_ids |= map(select($methods[.] == null))) == $predecessor[0])
' "$chat_icons_candidate" >/dev/null || fail 'chat icon policy changes a predecessor binding'

work_message_candidate="$temporary_directory/authority-policy-120.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --output "$work_message_candidate" --policy-revision 120 \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$chat_icons_candidate" '
  {"platform.query.work-messages.list": ["/controlplane.v1.PlatformQueryService/ListWorkMessages", "FORBIDDEN", "FORBIDDEN"],
   "platform.command.work-messages.send": ["/controlplane.v1.PlatformCommandService/SendWorkMessage", "FORBIDDEN", "REQUIRED"],
   "platform.command.work-messages.cancel": ["/controlplane.v1.PlatformCommandService/CancelWorkMessage", "REQUIRED", "REQUIRED"]} as $user |
  {"platform.runtime.session-deliveries.claim": "/controlplane.v1.RuntimeWorkService/ClaimSessionDelivery",
   "platform.runtime.session-deliveries.record": "/controlplane.v1.RuntimeWorkService/RecordSessionDelivery"} as $runtime |
  .policy_revision == 120 and
  ([.policy.operation_bindings[] | select($user[.operation_id] != null)] |
    length == 3 and all(.[]; .caller_workload_id == "control-api-gateway" and
      .target_workload_id == "control-plane" and .authority_proof_producer_id == "control-plane.oidc" and
      .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and
      .full_method == $user[.operation_id][0] and .permission == .operation_id and
      .request_profile == {mode:"UNARY_PROTO_SHA256",resource:"REQUIRED",version:$user[.operation_id][1],
        attempt:"FORBIDDEN",idempotency:$user[.operation_id][2]})) and
  ([.policy.operation_bindings[] | select($runtime[.operation_id] != null)] |
    length == 2 and all(.[]; .caller_workload_id == "runtime-controller" and
      .target_workload_id == "control-plane" and .authority_proof_producer_id == "control-plane.runtime-controller" and
      .authority_sources == ["DOMAIN_STATE"] and .full_method == $runtime[.operation_id] and
      .permission == .operation_id and
      .request_profile == {mode:"UNARY_PROTO_SHA256",resource:"REQUIRED",version:"FORBIDDEN",
        attempt:"FORBIDDEN",idempotency:"FORBIDDEN"})) and
  ((.policy_revision = 119 |
      .policy.operation_bindings |= map(select($user[.operation_id] == null and $runtime[.operation_id] == null)) |
      .policy.authority_proof_producers[].allowed_operation_ids |= map(select($user[.] == null and $runtime[.] == null))) == $predecessor[0])
' "$work_message_candidate" >/dev/null || fail 'work message policy changes a predecessor binding'

native_access_candidate="$temporary_directory/authority-policy-121.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --output "$native_access_candidate" --policy-revision 121 \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$work_message_candidate" '
  "platform.runtime.session-deliveries.authorize" as $operation |
  .policy_revision == 121 and
  ([.policy.operation_bindings[] | select(.operation_id == $operation)] |
    length == 1 and all(.[]; .caller_workload_id == "runtime-controller" and
      .target_workload_id == "control-plane" and .authority_proof_producer_id == "control-plane.runtime-controller" and
      .authority_sources == ["DOMAIN_STATE"] and .full_method == "/controlplane.v1.RuntimeWorkService/AuthorizeSessionDeliveries" and
      .permission == $operation and
      .request_profile == {mode:"UNARY_PROTO_SHA256",resource:"REQUIRED",version:"FORBIDDEN",
        attempt:"FORBIDDEN",idempotency:"FORBIDDEN"})) and
  ((.policy_revision = 120 |
      .policy.operation_bindings |= map(select(.operation_id != $operation)) |
      .policy.authority_proof_producers[].allowed_operation_ids |= map(select(. != $operation))) == $predecessor[0])
' "$native_access_candidate" >/dev/null || fail 'native access policy changes a predecessor binding'

# Ревизия 122 добавляет подписанный вызов настроек сканера.
artifact_scanning_candidate="$temporary_directory/authority-policy-122.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --output "$artifact_scanning_candidate" --policy-revision 122 \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile published "$native_access_candidate" '
  "platform.command.artifact-scanning.set" as $operation |
  .policy_revision == 122 and
  ([.policy.operation_bindings[] | select(.operation_id == $operation)] ==
    [$published[0].policy.operation_bindings[] | select(.operation_id == "platform.command.maintenance.set") |
      .operation_id = $operation | .permission = $operation |
      .full_method = "/controlplane.v1.PlatformCommandService/SetArtifactScanning"]) and
  ([.policy.authority_proof_producers[] | .producer_id as $producer |
    .allowed_operation_ids[] | select(. == $operation) | $producer] == ["control-plane.oidc"]) and
  ((.policy_revision = 121 |
      .policy.operation_bindings |= map(select(.operation_id != $operation)) |
      .policy.authority_proof_producers[].allowed_operation_ids |= map(select(. != $operation))) == $published[0])
' "$artifact_scanning_candidate" >/dev/null || fail 'artifact scanning candidate changes the published policy beyond its exact binding'

runtime_inspection_candidate="$temporary_directory/authority-policy-123.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --output "$runtime_inspection_candidate" \
    --policy-revision 123 --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$artifact_scanning_candidate" '
  {
    "platform.command.mattermost-subscription.configure": [true, "FORBIDDEN", "FORBIDDEN", "REQUIRED"],
    "platform.command.provider-model-offers.create": [false, "REQUIRED", "FORBIDDEN", "REQUIRED"],
    "platform.command.provider-model-offers.update": [false, "REQUIRED", "REQUIRED", "REQUIRED"],
    "platform.query.mattermost-subscription.get": [true, "FORBIDDEN", "FORBIDDEN", "FORBIDDEN"],
    "platform.query.provider-model-offers.list": [false, "REQUIRED", "FORBIDDEN", "FORBIDDEN"],
    "platform.query.run-model-inputs.get": [false, "REQUIRED", "FORBIDDEN", "FORBIDDEN"]
  } as $operations |
  .policy_revision == 123 and
  ([.policy.operation_bindings[] | select($operations[.operation_id] != null)] |
    length == ($operations | length) and
    all(.[]; .operation_id as $id |
      .caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
      .authority_proof_producer_id == "control-plane.oidc" and .permission == $id and
      .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and
      .request_profile.mode == "UNARY_PROTO_SHA256" and .request_profile.attempt == "FORBIDDEN" and
      [.project_required, .request_profile.resource, .request_profile.version, .request_profile.idempotency] == $operations[$id])) and
  ((.policy_revision = 122 |
    .policy.operation_bindings |= map(select($operations[.operation_id] == null)) |
    .policy.authority_proof_producers[].allowed_operation_ids |= map(select($operations[.] == null))) == $predecessor[0])
' "$runtime_inspection_candidate" >/dev/null || fail 'runtime inspection policy changes a predecessor binding'

runtime_web_read_candidate="$temporary_directory/authority-policy-124.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --output "$runtime_web_read_candidate" \
    --policy-revision 124 --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$runtime_inspection_candidate" '
  "platform.runtime.web-read.authorize" as $operation |
  .policy_revision == 124 and
  ([.policy.operation_bindings[] | select(.operation_id == $operation)] |
    length == 1 and
    all(.[]; .caller_workload_id == "runtime-controller" and .target_workload_id == "control-plane" and
      .authority_proof_producer_id == "control-plane.runtime-controller" and .permission == $operation and
      .authority_sources == ["DOMAIN_STATE"] and .project_required == false and
      .full_method == "/controlplane.v1.RuntimeWorkService/AuthorizeRuntimeWebRead" and
      .request_profile == {mode:"UNARY_PROTO_SHA256",resource:"REQUIRED",version:"FORBIDDEN",attempt:"FORBIDDEN",idempotency:"FORBIDDEN"})) and
  ([.policy.authority_proof_producers[] | .producer_id as $producer |
    .allowed_operation_ids[] | select(. == $operation) | $producer] == ["control-plane.runtime-controller"]) and
  ((.policy_revision = 123 |
    .policy.operation_bindings |= map(select(.operation_id != $operation)) |
    .policy.authority_proof_producers[].allowed_operation_ids |= map(select(. != $operation))) == $predecessor[0])
' "$runtime_web_read_candidate" >/dev/null || fail 'runtime web read policy changes a predecessor binding'
provider_registration_candidate="$temporary_directory/authority-policy-125.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --policy-revision 125 --output "$provider_registration_candidate" \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$runtime_web_read_candidate" '
  {
    "platform.command.provider-route-registrations.cancel": ["REQUIRED", "REQUIRED", "REQUIRED"],
    "platform.command.provider-route-registrations.submit": ["FORBIDDEN", "FORBIDDEN", "REQUIRED"],
    "platform.query.provider-route-registrations.list": ["FORBIDDEN", "FORBIDDEN", "FORBIDDEN"]
  } as $operations |
  .policy_revision == 125 and
  ([.policy.operation_bindings[] | select($operations[.operation_id] != null)] as $registrations |
    ($registrations | length) == 3 and all($registrations[]; .operation_id as $id |
      .caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
      .authority_proof_producer_id == "control-plane.oidc" and .permission == $id and
      .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and .project_required == false and
      .request_profile.mode == "UNARY_PROTO_SHA256" and .request_profile.attempt == "FORBIDDEN" and
      [.request_profile.resource, .request_profile.version, .request_profile.idempotency] == $operations[$id])) and
  ((.policy_revision = 124 |
    .policy.operation_bindings |= map(select($operations[.operation_id] == null)) |
    .policy.authority_proof_producers[].allowed_operation_ids |= map(select($operations[.] == null))) == $predecessor[0])
' "$provider_registration_candidate" >/dev/null || fail 'provider route registration policy changes a predecessor binding'
search_candidate="$temporary_directory/authority-policy-126.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --policy-revision 126 --output "$search_candidate" \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$provider_registration_candidate" '
  {
    "platform.command.search-services.set": ["PlatformCommandService/SetSearchService", "REQUIRED"],
    "platform.query.search-services.list": ["PlatformQueryService/ListSearchServices", "FORBIDDEN"]
  } as $operations |
  .policy_revision == 126 and
  ([.policy.operation_bindings[] | select($operations[.operation_id] != null)] as $search |
    ($search | length) == 2 and all($search[]; .operation_id as $id |
      .caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
      .full_method == ("/controlplane.v1." + $operations[$id][0]) and
      .authority_proof_producer_id == "control-plane.oidc" and .permission == $id and
      .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and .project_required == false and
      .request_profile == {mode:"UNARY_PROTO_SHA256",resource:"FORBIDDEN",version:$operations[$id][1],attempt:"FORBIDDEN",idempotency:$operations[$id][1]})) and
  ((.policy_revision = 125 |
    .policy.operation_bindings |= map(select($operations[.operation_id] == null)) |
    .policy.authority_proof_producers[].allowed_operation_ids |= map(select($operations[.] == null))) == $predecessor[0])
' "$search_candidate" >/dev/null || fail 'search service policy changes a predecessor binding'
decision_candidate="$temporary_directory/authority-policy-127.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --policy-revision 127 --output "$decision_candidate" \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$search_candidate" '
  {
    "platform.command.provider-route-registrations.approve": ["PlatformCommandService/ApproveProviderRouteRegistration", "REQUIRED"],
    "platform.command.provider-route-registrations.decline": ["PlatformCommandService/DeclineProviderRouteRegistration", "REQUIRED"]
  } as $operations |
  .policy_revision == 127 and
  ([.policy.operation_bindings[] | select($operations[.operation_id] != null)] as $decisions |
    ($decisions | length) == 2 and all($decisions[]; .operation_id as $id |
      .caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
      .full_method == ("/controlplane.v1." + $operations[$id][0]) and
      .authority_proof_producer_id == "control-plane.oidc" and .permission == $id and
      .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and .project_required == false and
      .request_profile == {mode:"UNARY_PROTO_SHA256",resource:"REQUIRED",version:$operations[$id][1],attempt:"FORBIDDEN",idempotency:$operations[$id][1]})) and
  ((.policy_revision = 126 |
    .policy.operation_bindings |= map(select($operations[.operation_id] == null)) |
    .policy.authority_proof_producers[].allowed_operation_ids |= map(select($operations[.] == null))) == $predecessor[0])
' "$decision_candidate" >/dev/null || fail 'provider decisions policy changes a predecessor binding'
backup_candidate="$temporary_directory/authority-policy-128.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --policy-revision 128 --output "$backup_candidate" \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$decision_candidate" '
  "platform.command.maintenance.backup" as $id |
  .policy_revision == 128 and
  ([.policy.operation_bindings[] | select(.operation_id == $id)] as $backup |
   ($backup | length) == 1 and all($backup[];
      .caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
      .full_method == "/controlplane.v1.PlatformCommandService/RequestInstallationBackup" and
      .authority_proof_producer_id == "control-plane.oidc" and .permission == $id and
      .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and .project_required == false and
      .request_profile == {mode:"UNARY_PROTO_SHA256",resource:"FORBIDDEN",version:"REQUIRED",attempt:"FORBIDDEN",idempotency:"REQUIRED"})) and
  ((.policy_revision = 127 |
    .policy.operation_bindings |= map(select(.operation_id != $id)) |
    .policy.authority_proof_producers[].allowed_operation_ids |= map(select(. != $id))) == $predecessor[0])
' "$backup_candidate" >/dev/null || fail 'backup policy changes a predecessor binding'
availability_candidate="$temporary_directory/authority-policy-129.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --policy-revision 129 --output "$availability_candidate" \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$backup_candidate" '
  "platform.command.maintenance.availability" as $id |
  .policy_revision == 129 and
  ([.policy.operation_bindings[] | select(.operation_id == $id)] as $availability |
   ($availability | length) == 1 and all($availability[];
      .caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
      .full_method == "/controlplane.v1.PlatformCommandService/RequestInstallationAvailability" and
      .authority_proof_producer_id == "control-plane.oidc" and .permission == $id and
      .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and .project_required == false and
      .request_profile == {mode:"UNARY_PROTO_SHA256",resource:"FORBIDDEN",version:"REQUIRED",attempt:"FORBIDDEN",idempotency:"REQUIRED"})) and
  ((.policy_revision = 128 |
    .policy.operation_bindings |= map(select(.operation_id != $id)) |
    .policy.authority_proof_producers[].allowed_operation_ids |= map(select(. != $id))) == $predecessor[0])
' "$availability_candidate" >/dev/null || fail 'availability policy changes a predecessor binding'
sharing_candidate="$temporary_directory/authority-policy-130.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --policy-revision 130 --output "$sharing_candidate" \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$availability_candidate" '
  ["platform.query.shared-chats.list", "platform.query.shared-chat.read", "platform.query.chat-share.get", "platform.command.chat-share.replace"] as $ids |
  .policy_revision == 130 and
  ([.policy.operation_bindings[] | select(.operation_id as $id | $ids | index($id))] as $new |
   ($new|map(.operation_id)|sort) == ($ids|sort) and all($new[];
     .caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
     .authority_proof_producer_id == "control-plane.oidc" and .permission == .operation_id and
     .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and .project_required == false)) and
  ((.policy_revision = 129 |
    .policy.operation_bindings |= map(select(.operation_id as $id | $ids | index($id) == null)) |
    .policy.authority_proof_producers[].allowed_operation_ids -= $ids) == $predecessor[0])
' "$sharing_candidate" >/dev/null || fail 'chat sharing policy changes a predecessor binding'
rooms_candidate="$temporary_directory/authority-policy-131.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --policy-revision 131 --output "$rooms_candidate" \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$sharing_candidate" '
  ["platform.query.chat-rooms.list", "platform.command.chat-rooms.create", "platform.query.chat-room.read", "platform.command.chat-room.members.replace", "platform.command.chat-room.message.send", "platform.query.support-view.get", "platform.command.support-view.start", "platform.command.support-view.stop"] as $ids |
  .policy_revision == 131 and
  ([.policy.operation_bindings[] | select(.operation_id as $id | $ids | index($id))] as $new |
   ($new|map(.operation_id)|sort) == ($ids|sort) and all($new[];
     .caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
     .authority_proof_producer_id == "control-plane.oidc" and .permission == .operation_id and
     .authority_sources == ["OIDC_SESSION", "DOMAIN_STATE"] and .project_required == false)) and
  ((.policy_revision = 130 |
    .policy.operation_bindings |= map(select(.operation_id as $id | $ids | index($id) == null)) |
    .policy.authority_proof_producers[].allowed_operation_ids -= $ids) == $predecessor[0])
' "$rooms_candidate" >/dev/null || fail 'chat rooms policy changes a predecessor binding'
workflow_candidate="$temporary_directory/authority-policy-132.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --policy-revision 132 --output "$workflow_candidate" \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile predecessor "$rooms_candidate" '
  {
    "platform.interactions.automations.receive":["interaction-gateway", "REQUIRED"],
    "platform.interactions.automations.download":["interaction-gateway", "FORBIDDEN"],
    "platform.workspace-git.push.stage":["runtime-controller", "REQUIRED"],
    "platform.workspace-git.push.read":["integration-gateway", "FORBIDDEN"],
    "platform.workspace-git.fetch.stage":["integration-gateway", "REQUIRED"],
    "platform.workspace-git.fetch.read":["runtime-controller", "FORBIDDEN"],
    "platform.application-releases.source.register":["integration-gateway", "REQUIRED"],
    "platform.application-releases.receipt.read":["integration-gateway", "FORBIDDEN"],
    "platform.application-releases.build.claim":["role-image-builder", "FORBIDDEN"],
    "platform.application-releases.build.renew":["role-image-builder", "FORBIDDEN"],
    "platform.application-releases.build.complete":["role-image-builder", "REQUIRED"],
    "platform.application-releases.admission.claim":["image-admission", "FORBIDDEN"],
    "platform.application-releases.admission.renew":["image-admission", "FORBIDDEN"],
    "platform.application-releases.admission.complete":["image-admission", "REQUIRED"],
    "platform.application-releases.promotion.claim":["image-promotion", "FORBIDDEN"],
    "platform.application-releases.promotion.authorize":["image-promotion", "REQUIRED"],
    "platform.application-releases.promotion.complete":["image-promotion", "REQUIRED"],
    "platform.workflow-deliveries.work.claim":["integration-gateway", "FORBIDDEN"],
    "platform.workflow-deliveries.work.begin":["integration-gateway", "FORBIDDEN"],
    "platform.workflow-deliveries.work.complete":["integration-gateway", "REQUIRED"]
  } as $expected | ($expected|keys) as $workers |
  {
    "platform.query.automations.rules.list": ["FORBIDDEN", "FORBIDDEN"],
    "platform.query.automations.rules.get": ["FORBIDDEN", "FORBIDDEN"],
    "platform.query.automations.revisions.list": ["FORBIDDEN", "FORBIDDEN"],
    "platform.query.automations.events.list": ["FORBIDDEN", "FORBIDDEN"],
    "platform.query.automations.receivers.list": ["FORBIDDEN", "FORBIDDEN"],
    "platform.query.automations.rules.preview": ["FORBIDDEN", "FORBIDDEN"],
    "platform.command.automations.rules.create": ["FORBIDDEN", "REQUIRED"],
    "platform.command.automations.rules.save": ["REQUIRED", "REQUIRED"],
    "platform.command.automations.rules.publish": ["REQUIRED", "REQUIRED"],
    "platform.command.automations.rules.rotate": ["REQUIRED", "REQUIRED"],
    "platform.command.automations.rules.pause": ["REQUIRED", "REQUIRED"],
    "platform.command.automations.rules.resume": ["REQUIRED", "REQUIRED"],
    "platform.command.automations.rules.archive": ["REQUIRED", "REQUIRED"],
    "platform.command.automations.rules.restore": ["REQUIRED", "REQUIRED"],
    "platform.command.automations.receivers.create": ["FORBIDDEN", "REQUIRED"],
    "platform.command.automations.receivers.update": ["REQUIRED", "REQUIRED"],
    "platform.command.automations.receivers.enable": ["REQUIRED", "REQUIRED"],
    "platform.command.automations.receivers.test": ["REQUIRED", "REQUIRED"],
    "platform.command.automations.actions.retry": ["REQUIRED", "REQUIRED"],
    "platform.command.automations.events.cancel": ["REQUIRED", "REQUIRED"],
    "platform.command.automations.events.reprocess": ["REQUIRED", "REQUIRED"],
    "platform.command.automations.calendar.save": ["REQUIRED", "REQUIRED"],
    "platform.command.automations.calendar.publish": ["REQUIRED", "REQUIRED"],
    "platform.command.automations.calendar.restore": ["REQUIRED", "REQUIRED"]
  } as $ui | ($ui|keys) as $userOps | ($userOps+$workers) as $ids |
  ([.policy.operation_bindings[] | select(.operation_id as $id | $userOps | index($id))] as $user |
   ($user|map(.operation_id)|sort)==$userOps and all($user[];
     .caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
     .authority_proof_producer_id == "control-plane.oidc" and .permission == .operation_id and
     .authority_sources == ["OIDC_SESSION","DOMAIN_STATE"] and .project_required == true and
     .request_profile == {mode:"UNARY_PROTO_SHA256",resource:$ui[.operation_id][0],version:$ui[.operation_id][0],
       attempt:"FORBIDDEN",idempotency:$ui[.operation_id][1]})) and
  .policy_revision == 132 and
  ([.policy.operation_bindings[] | select(.operation_id as $id | $workers | index($id))] as $new |
   ($new|map(.operation_id)|sort) == ($workers|sort) and all($new[];
     .caller_workload_id == $expected[.operation_id][0] and .target_workload_id == "control-plane" and
     .authority_proof_producer_id == ("control-plane." + .caller_workload_id) and .permission == .operation_id and
     .authority_sources == ["DOMAIN_STATE"] and .project_required == false and
     .request_profile == {mode:"UNARY_PROTO_SHA256",resource:"FORBIDDEN",version:"FORBIDDEN",attempt:"FORBIDDEN",
       idempotency:$expected[.operation_id][1]})) and
  ((.policy_revision = 131 |
    .policy.operation_bindings |= map(select(.operation_id as $id | $ids | index($id) == null)) |
    .policy.authority_proof_producers[].allowed_operation_ids -= $ids) == $predecessor[0])
' "$workflow_candidate" >/dev/null || fail 'workflow policy changes a predecessor binding'
node_retry_candidate="$temporary_directory/authority-policy-133.json"
(
  cd -- "$repository_root/libs/go/controlplaneclient"
  env -u GOFLAGS GOENV=off GOWORK=off go run ./cmd/policygen --output "$node_retry_candidate" \
    --oidc-issuer '__KODEX_OIDC_ISSUER__' --oidc-audience kodex-control-api
)
jq -e --slurpfile previous "$workflow_candidate" '
  ["platform.command.runs.node.retry","platform.query.runs.node-retry.get"] as $ids |
  .policy_revision == 133 and
  ([.policy.operation_bindings[] | select(.operation_id as $id | $ids | index($id))] as $new |
   ($new|map(.operation_id)|sort) == $ids and all($new[];
     .caller_workload_id == "control-api-gateway" and .target_workload_id == "control-plane" and
     .authority_proof_producer_id == "control-plane.oidc" and .permission == .operation_id and
     .authority_sources == ["OIDC_SESSION","DOMAIN_STATE"] and .project_required == false and
     (if .operation_id==$ids[0] then
       .full_method=="/controlplane.v1.PlatformCommandService/RetryRunNode" and
       .request_profile=={mode:"UNARY_PROTO_SHA256",resource:"FORBIDDEN",version:"REQUIRED",attempt:"FORBIDDEN",idempotency:"REQUIRED"}
      else
       .full_method=="/controlplane.v1.PlatformQueryService/GetRunNodeRetry" and
       .request_profile=={mode:"UNARY_PROTO_SHA256",resource:"REQUIRED",version:"FORBIDDEN",attempt:"FORBIDDEN",idempotency:"FORBIDDEN"}
      end))) and
  ((.policy_revision=132 | .policy.operation_bindings |= map(select(.operation_id as $id | $ids | index($id)==null)) |
    .policy.authority_proof_producers[].allowed_operation_ids -= $ids) == $previous[0])
' "$node_retry_candidate" >/dev/null || fail 'node retry policy changes a predecessor binding'
cmp -s "$node_retry_candidate" "$canonical" || fail 'generated revision 133 differs from the canonical publisher file'

printf 'Authority policy codegen tests passed\n'
