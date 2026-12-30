import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { buildServicePolicy, bindingDigest } from "./service-identity-policy.mjs";

const source = JSON.parse(readFileSync(new URL("../../deploy/k8s/base/internal-rpc-authority-publisher/authority-policy.json",import.meta.url),"utf8"));
const classification = JSON.parse(readFileSync(new URL("../../services/internal/control-plane/internal/app/service-identity-classification.json",import.meta.url),"utf8"));
test("очередь физических томов доступна только session-archive с точными RPC и replay profile", () => {
  const policy = buildServicePolicy(source, classification);
  const methods = {claim: "ClaimWorkspaceVolumeTasks", renew: "RenewWorkspaceVolumeTask", complete: "CompleteWorkspaceVolumeTask", fail: "FailWorkspaceVolumeTask"};
  const originals = source.policy.operation_bindings.filter(binding => binding.operation_id.startsWith("platform.workspace-volumes."));
  assert.equal(originals.length, 4);
  for (const [action, method] of Object.entries(methods)) {
    const operation = "platform.workspace-volumes.tasks." + action;
    const binding = originals.find(value => value.operation_id === operation);
    assert.equal(binding.authority_proof_producer_id, "control-plane.session-archive");
    assert.deepEqual(binding.authority_sources, ["DOMAIN_STATE"]);
    assert.deepEqual(binding.request_profile, {mode: "UNARY_PROTO_SHA256", resource: "FORBIDDEN", version: "FORBIDDEN", attempt: "FORBIDDEN", idempotency: action === "renew" ? "FORBIDDEN" : "REQUIRED"});
    assert.deepEqual(policy.bindings.filter(value => value.operation_id === operation), [{
      caller_spiffe_id: "spiffe://kodex.local/ns/kodex-system/sa/session-archive",
      full_method: "/controlplane.v1.WorkspaceVolumeWorkService/" + method,
      operation_id: operation, permission: operation, actor_mode: "SERVICE_OWNER_RESOLVED", project_required: false,
    }]);
    for (const mutate of [
      value => { value.caller_spiffe_id = "spiffe://kodex.local/ns/kodex-system/sa/agent-runner"; },
      value => { value.request_profile.idempotency = action === "renew" ? "REQUIRED" : "FORBIDDEN"; },
      value => { value.permission = "platform.session-archive.tasks.claim"; },
    ]) {
      const changed = structuredClone(source);
      mutate(changed.policy.operation_bindings.find(value => value.operation_id === operation));
      assert.throws(() => buildServicePolicy(changed, classification), /service operation classification drift/);
    }
  }
});
test("workflow catalog preserves leased source binding in local service registry",() => {
  const operation="platform.runtime.execution.workflow.catalog";
  const originals=source.policy.operation_bindings.filter(binding=>binding.operation_id===operation);
  assert.equal(originals.length,1);
  const original=originals[0];
  assert.equal(original.full_method,"/controlplane.v1.RuntimeWorkService/GetExecutionWorkflowCatalog");
  assert.equal(original.permission,operation);
  assert.deepEqual(original.authority_sources,["DOMAIN_STATE"]);
  const records=classification.operations.filter(record=>record.operation_id===operation);
  assert.equal(records.length,1);
  assert.equal(records[0].actor_mode,"SERVICE_OWNER_RESOLVED");
  assert.equal(records[0].source_binding_sha256,bindingDigest(original));
  const local=buildServicePolicy(source,classification).bindings.filter(binding=>binding.operation_id===operation);
  assert.deepEqual(local,[{
    caller_spiffe_id:"spiffe://kodex.local/ns/kodex-system/sa/runtime-controller",
    full_method:original.full_method,operation_id:operation,permission:operation,
    actor_mode:"SERVICE_OWNER_RESOLVED",project_required:false,
  }]);
  const generated=JSON.parse(readFileSync(new URL("../../services/internal/control-plane/internal/app/service-identity-policy.json",import.meta.url),"utf8"));
  assert.deepEqual(generated.bindings.filter(binding=>binding.operation_id===operation),local);
  const missing=structuredClone(classification);
  missing.operations=missing.operations.filter(record=>record.operation_id!==operation);
  assert.throws(()=>buildServicePolicy(source,missing),/service operation classification drift/);
  const changed=structuredClone(source);
  changed.policy.operation_bindings.find(binding=>binding.operation_id===operation).request_profile.version="REQUIRED";
  assert.throws(()=>buildServicePolicy(changed,classification),/service operation classification drift/);
});
test("Работа с Kubernetes FILE сохраняет разные полномочия чтения и подготовки",() => {
  const policy = buildServicePolicy(source,classification);
  const file = [
    ["platform.integrations.kubernetes.file.list", "/controlplane.v1.ManagedKubernetesFileService/ListManagedKubernetesFileInputs", "control-api-gateway", "USER_CREDENTIAL_REQUIRED"],
    ["platform.integrations.kubernetes.file.get", "/controlplane.v1.ManagedKubernetesFileService/GetManagedKubernetesFileInput", "control-api-gateway", "USER_CREDENTIAL_REQUIRED"],
    ["platform.runtime.kubernetes.file.prepare", "/controlplane.v1.ManagedKubernetesOwnerService/PrepareManagedKubernetesFileInput", "secret-broker", "SERVICE_OWNER_RESOLVED"],
  ];
  for(const [operation, method, caller, actor] of file) {
    assert.deepEqual(policy.bindings.filter(binding=>binding.operation_id===operation), [{
      operation_id:operation,permission:operation,full_method:method,
      caller_spiffe_id:"spiffe://kodex.local/ns/kodex-system/sa/"+caller,
      actor_mode:actor,project_required:false,
    }]);
  }
});
test("Допуск к настройке личной почты требует пользовательскую авторизацию",() => {
  const policy=buildServicePolicy(source,classification);
  const methods=[
    ["mine.create","CreatePersonalEmailMailboxConnection"],
    ["mine.list","ListMyEmailMailboxes"],
    ["ownership.configure","ConfigureEmailMailboxOwnership"],
    ["ownership.read","GetEmailMailboxOwnership"],
    ["ownership.revoke","RevokeEmailMailboxOwnership"],
    ["receipts.read","GetPersonalEmailMailboxMutationReceipt"],
  ];
  for (const [suffix, method] of methods) {
    const operation="platform.email-mailboxes."+suffix;
    assert.deepEqual(policy.bindings.filter(binding=>binding.operation_id===operation), [{
      operation_id:operation,permission:operation,
      full_method:"/controlplane.v1.PersonalEmailMailboxService/"+method,
      caller_spiffe_id:"spiffe://kodex.local/ns/kodex-system/sa/control-api-gateway",
      actor_mode:"USER_CREDENTIAL_REQUIRED",project_required:false,
    }]);
  }
});
test("control-plane policy preserves exact bindings and excludes STT continuation",() => {
  const policy=buildServicePolicy(source,classification);
  assert.equal(source.policy_revision,132);
  assert.equal(policy.bindings.length,618);
  for (const [operation, method, caller] of [
    ["platform.interactions.automations.receive", "/controlplane.v1.InteractionWorkService/ReceiveAutomationEvent", "interaction-gateway"],
    ["platform.interactions.automations.download", "/controlplane.v1.InteractionWorkService/DownloadAutomationFile", "interaction-gateway"],
    ["platform.workspace-git.push.stage", "/controlplane.v1.RuntimeWorkService/StageWorkspaceGitPush", "runtime-controller"],
    ["platform.workspace-git.push.read", "/controlplane.v1.RuntimeWorkService/ReadWorkspaceGitPush", "integration-gateway"],
    ["platform.workspace-git.fetch.stage", "/controlplane.v1.RuntimeWorkService/StageWorkspaceGitFetch", "integration-gateway"],
    ["platform.workspace-git.fetch.read", "/controlplane.v1.RuntimeWorkService/ReadWorkspaceGitFetch", "runtime-controller"],
    ["platform.application-releases.source.register", "/controlplane.v1.ApplicationReleaseService/RegisterApplicationSource", "integration-gateway"],
    ["platform.application-releases.receipt.read", "/controlplane.v1.ApplicationReleaseService/ReadApplicationRelease", "integration-gateway"],
    ["platform.application-releases.build.claim", "/controlplane.v1.ApplicationReleaseService/ClaimApplicationBuild", "role-image-builder"],
    ["platform.application-releases.build.renew", "/controlplane.v1.ApplicationReleaseService/RenewApplicationBuild", "role-image-builder"],
    ["platform.application-releases.build.complete", "/controlplane.v1.ApplicationReleaseService/CompleteApplicationBuild", "role-image-builder"],
    ["platform.application-releases.admission.claim", "/controlplane.v1.ApplicationReleaseService/ClaimApplicationAdmission", "image-admission"],
    ["platform.application-releases.admission.renew", "/controlplane.v1.ApplicationReleaseService/RenewApplicationAdmission", "image-admission"],
    ["platform.application-releases.admission.complete", "/controlplane.v1.ApplicationReleaseService/CompleteApplicationAdmission", "image-admission"],
    ["platform.application-releases.promotion.claim", "/controlplane.v1.ApplicationReleaseService/ClaimApplicationPromotion", "image-promotion"],
    ["platform.application-releases.promotion.authorize", "/controlplane.v1.ApplicationReleaseService/AuthorizeApplicationPromotion", "image-promotion"],
    ["platform.application-releases.promotion.complete", "/controlplane.v1.ApplicationReleaseService/CompleteApplicationPromotion", "image-promotion"],
    ["platform.workflow-deliveries.work.claim", "/controlplane.v1.WorkflowDeliveryService/ClaimWorkflowDeliveries", "integration-gateway"],
    ["platform.workflow-deliveries.work.begin", "/controlplane.v1.WorkflowDeliveryService/BeginWorkflowDelivery", "integration-gateway"],
    ["platform.workflow-deliveries.work.complete", "/controlplane.v1.WorkflowDeliveryService/CompleteWorkflowDelivery", "integration-gateway"],
    ["platform.runtime.ssh-compose.claim", "/controlplane.v1.RuntimeWorkService/ClaimSSHComposeInvocations", "integration-gateway"],
    ["platform.runtime.ssh-compose.renew", "/controlplane.v1.RuntimeWorkService/RenewSSHComposeInvocation", "integration-gateway"],
    ["platform.runtime.web-read.authorize", "/controlplane.v1.RuntimeWorkService/AuthorizeRuntimeWebRead", "runtime-controller"],
    ["platform.credential-projections.ssh-compose.resolve", "/controlplane.v1.RuntimeSecretWorkService/ResolveSSHComposeCredentialProjection", "secret-broker"],
  ]) {
    assert.deepEqual(policy.bindings.filter(binding=>binding.operation_id===operation), [{
      caller_spiffe_id:"spiffe://kodex.local/ns/kodex-system/sa/"+caller,full_method:method,
      operation_id:operation,permission:operation,actor_mode:"SERVICE_OWNER_RESOLVED",project_required:false,
    }]);
  }
  for (const operation of ["platform.role-images.admission.recovery-terminal.get", "platform.role-images.supply-work.get"]) {
    const bindings=policy.bindings.filter(value=>value.operation_id===operation);
    assert.equal(bindings.length,1);assert.equal(bindings[0].caller_spiffe_id,"spiffe://kodex.local/ns/kodex-system/sa/image-admission-controller");
    assert.equal(bindings[0].actor_mode,"SERVICE_OWNER_RESOLVED");assert.equal(bindings[0].project_required,false);
  }
  for (const operation of ["platform.role-images.admission.fail","platform.role-images.admission.expire","platform.role-images.admission.terminal.get"]) {
    const bindings = policy.bindings.filter((value) => value.operation_id === operation);
    assert.equal(bindings.length,1);
    assert.equal(bindings[0].caller_spiffe_id,"spiffe://kodex.local/ns/kodex-system/sa/image-admission");
    assert.equal(bindings[0].actor_mode,"SERVICE_OWNER_RESOLVED");
    assert.equal(bindings[0].project_required,false);
  }
  assert.equal(policy.bindings.filter(b=>b.actor_mode==="USER_CREDENTIAL_REQUIRED").length,440);
  assert.equal(policy.bindings.filter(b=>b.actor_mode==="SERVICE_OWNER_RESOLVED").length,178);
  for (const binding of policy.bindings.filter(b=>b.full_method.includes(".ManagedSSH"))) {
    assert.match(binding.operation_id,/^platform\.(integrations|runtime)\.ssh\./);
    assert.equal(binding.actor_mode,binding.operation_id.startsWith("platform.integrations.")?"USER_CREDENTIAL_REQUIRED":"SERVICE_OWNER_RESOLVED");
  }
  assert.equal(policy.bindings.filter(b=>b.full_method.includes(".ManagedSSH")).length,12);
  for (const operation of [
    "platform.organization.role-images.recipes.list",
    "platform.organization.role-images.recipes.get",
    "platform.organization.role-images.recipe-revisions.list",
    "platform.organization.role-images.recipes.manage",
    "platform.command.organization.role-images.promote",
    "platform.query.organization.runtime-secrets.list",
    "platform.command.organization.runtime-secret-drafts.create",
    "platform.command.organization.runtime-environment-drafts.create",
    "platform.query.organization.role-images.vulnerability-report.get",
    "platform.query.role-images.vulnerability-report.get",
    "platform.command.organization.role-images.risk.decide",
    "platform.command.role-images.risk.decide",
  ]) {
    const bindings=policy.bindings.filter(binding=>binding.operation_id===operation);
    assert.equal(bindings.length,1);
    assert.equal(bindings[0].actor_mode,"USER_CREDENTIAL_REQUIRED");
    assert.equal(bindings[0].project_required,false);
  }
  for (const operation of ["platform.assistant.turns.add", "platform.assistant.turns.cancel"]) {
    assert.equal(policy.bindings.filter(binding=>binding.operation_id===operation&&binding.actor_mode==="USER_CREDENTIAL_REQUIRED").length,1);
  }
  for (const operation of ["platform.command.projects.trash", "platform.command.projects.restore", "platform.command.projects.purge", "platform.query.projects.trash.list"]) {
    assert.equal(policy.bindings.filter(binding=>binding.operation_id===operation&&binding.actor_mode==="USER_CREDENTIAL_REQUIRED").length,1);
  }
  assert.equal(policy.bindings.find(binding=>binding.operation_id==="platform.command.projects.trash").project_required,true);
  for (const operation of ["platform.command.projects.restore", "platform.command.projects.purge"]) {
    assert.equal(policy.bindings.find(binding=>binding.operation_id===operation).project_required,false);
  }
  assert.equal(policy.bindings.some(b=>b.operation_id==="platform.stt.policy.resolve"),false);
  for(const binding of policy.bindings) {
    const original=source.policy.operation_bindings.find(b=>b.operation_id===binding.operation_id) ?? classification.operations.find(r=>r.operation_id===binding.operation_id).trusted_binding;
    for(const key of ["caller_spiffe_id","full_method","permission","project_required"]) assert.deepEqual(binding[key],original[key]);
  }
});
test("permission changes and new methods require explicit classification",()=>{
  for(const mutate of [
    s=>{s.policy.operation_bindings.find(b=>b.target_workload_id==="control-plane").permission="expanded.permission";},
    s=>{const added=structuredClone(s.policy.operation_bindings.find(b=>b.target_workload_id==="control-plane"));added.operation_id="new.operation";s.policy.operation_bindings.push(added);},
    s=>{s.policy.operation_bindings=s.policy.operation_bindings.filter(b=>b.operation_id!==classification.operations[0].operation_id);},
  ]){const copy=structuredClone(source);mutate(copy);assert.throws(()=>buildServicePolicy(copy,classification));}
});
test("delegation cannot be downgraded even with updated source digest",()=>{
  const copy=structuredClone(classification);
  const record=copy.operations.find(r=>r.actor_mode==="PRESERVE_DELEGATION");
  record.actor_mode="SERVICE_OWNER_RESOLVED";
  record.source_binding_sha256=bindingDigest(source.policy.operation_bindings.find(b=>b.operation_id===record.operation_id));
  assert.throws(()=>buildServicePolicy(source,copy));
});
test("trusted controller READ pair cannot expand methods, caller or protected authority",()=>{
 for (const mutate of [
   b=>b.full_method="/controlplane.v1.RoleImageService/CompleteImageAdmission",
   b=>b.caller_spiffe_id="spiffe://kodex.local/ns/kodex-system/sa/control-api-gateway",
   b=>b.project_required=true,
   b=>b.permission="expanded.permission",
   b=>b.actor_mode="USER_CREDENTIAL_REQUIRED",
   b=>b.extra="unknown",
 ]) {
   const copy=structuredClone(classification), record=copy.operations.find(r=>r.trusted_binding && r.actor_mode==="SERVICE_OWNER_RESOLVED");
   mutate(record.trusted_binding); record.trusted_binding_sha256=bindingDigest(record.trusted_binding);
   assert.throws(()=>buildServicePolicy(source,copy),/trusted operation classification rejected/);
 }
 const changed=structuredClone(source), record=classification.operations.find(r=>r.trusted_binding && r.actor_mode==="SERVICE_OWNER_RESOLVED");
 changed.policy.operation_bindings.push({...record.trusted_binding,target_spiffe_id:source.policy.operation_bindings.find(b=>b.target_workload_id==="control-plane").target_spiffe_id});
 assert.throws(()=>buildServicePolicy(changed,classification),/protected authority/);
});

test("настройки сканера требуют подписанный запрос пользователя от точного шлюза", () => {
  const operation = "platform.command.artifact-scanning.set";
  const expected = {
    operation_id: operation,
    permission: operation,
    full_method: "/controlplane.v1.PlatformCommandService/SetArtifactScanning",
    caller_spiffe_id: "spiffe://kodex.local/ns/kodex-system/sa/control-api-gateway",
    actor_mode: "USER_CREDENTIAL_REQUIRED",
    project_required: false,
  };
  assert.deepEqual(buildServicePolicy(source, classification).bindings.filter(binding => binding.operation_id === operation), [expected]);
  const binding = source.policy.operation_bindings.find(item => item.operation_id === operation);
  assert.equal(binding.authority_proof_producer_id, "control-plane.oidc");
  assert.deepEqual(binding.authority_sources, ["OIDC_SESSION", "DOMAIN_STATE"]);
  const changed = structuredClone(source);
  changed.policy.operation_bindings.find(item => item.operation_id === operation).authority_sources = ["DOMAIN_STATE"];
  assert.throws(() => buildServicePolicy(changed, classification), /classification drift/);
  const local = structuredClone(classification);
  const record = local.operations.find(item => item.operation_id === operation);
  delete record.source_binding_sha256;
  record.trusted_binding = expected;
  record.trusted_binding_sha256 = bindingDigest(expected);
  assert.throws(() => buildServicePolicy(source, local), /trusted operation classification rejected/);
});

test("Оформление, готовность служб и копия базы требуют полномочий пользователя и точного метода шлюза", () => {
  const local = buildServicePolicy(source, classification);
  for (const [operation, method] of [
    ["platform.query.branding.get", "/controlplane.v1.PlatformQueryService/GetBranding"],
    ["platform.command.branding.update", "/controlplane.v1.PlatformCommandService/UpdateBranding"],
    ["platform.command.chat-room.members.replace", "/controlplane.v1.PlatformCommandService/ReplaceChatRoomMembers"],
    ["platform.command.chat-room.message.send", "/controlplane.v1.PlatformCommandService/SendChatRoomMessage"],
    ["platform.command.chat-rooms.create", "/controlplane.v1.PlatformCommandService/CreateChatRoom"],
    ["platform.command.support-view.start", "/controlplane.v1.PlatformCommandService/StartSupportView"],
    ["platform.command.support-view.stop", "/controlplane.v1.PlatformCommandService/StopSupportView"],
    ["platform.query.chat-room.read", "/controlplane.v1.PlatformQueryService/ReadChatRoom"],
    ["platform.query.chat-rooms.list", "/controlplane.v1.PlatformQueryService/ListChatRooms"],
    ["platform.query.support-view.get", "/controlplane.v1.PlatformQueryService/GetSupportView"],
    ["platform.query.shared-chats.list", "/controlplane.v1.PlatformQueryService/ListSharedChats"],
    ["platform.query.shared-chat.read", "/controlplane.v1.PlatformQueryService/ReadSharedChat"],
    ["platform.query.chat-share.get", "/controlplane.v1.PlatformQueryService/GetChatShare"],
    ["platform.command.chat-share.replace", "/controlplane.v1.PlatformCommandService/ReplaceChatShare"],
    ["platform.command.maintenance.availability", "/controlplane.v1.PlatformCommandService/RequestInstallationAvailability"],
    ["platform.command.maintenance.backup", "/controlplane.v1.PlatformCommandService/RequestInstallationBackup"],
  ]) {
    assert.deepEqual(local.bindings.filter(binding => binding.operation_id === operation), [{
      operation_id: operation,
      permission: operation,
      full_method: method,
      caller_spiffe_id: "spiffe://kodex.local/ns/kodex-system/sa/control-api-gateway",
      actor_mode: "USER_CREDENTIAL_REQUIRED",
      project_required: false,
    }]);
    const changed = structuredClone(classification);
    const record = changed.operations.find(item => item.operation_id === operation);
    record.actor_mode = "SERVICE_OWNER_RESOLVED";
    assert.throws(() => buildServicePolicy(source, changed), /actor classification rejected/);
  }
});

test("personal Telegram requires browser credentials and an exact project", () => {
  const local = buildServicePolicy(source, classification);
  for (const [operation, method] of [
    ["platform.query.telegram-personal-destination.get", "/controlplane.v1.PlatformQueryService/GetPersonalTelegramDestination"],
    ["platform.command.telegram-personal-destination.configure", "/controlplane.v1.PlatformCommandService/ConfigurePersonalTelegramDestination"],
    ["platform.command.telegram-personal-destination.revoke", "/controlplane.v1.PlatformCommandService/RevokePersonalTelegramDestination"],
  ]) {
    assert.deepEqual(local.bindings.filter(binding => binding.operation_id === operation), [{
      operation_id: operation,
      permission: operation,
      full_method: method,
      caller_spiffe_id: "spiffe://kodex.local/ns/kodex-system/sa/control-api-gateway",
      actor_mode: "USER_CREDENTIAL_REQUIRED",
      project_required: true,
    }]);
    const changed = structuredClone(source);
    changed.policy.operation_bindings.find(item => item.operation_id === operation).project_required = false;
    assert.throws(() => buildServicePolicy(changed, classification), /classification drift/);
  }
});

// Новый storage observer сохраняет один exact service-owner путь, без полномочий обычного пользователя.
test("workspace observation remains an exact controller-only owner binding", () => {
  const operation = "platform.runtime.workspace.observe";
  const originals = source.policy.operation_bindings.filter(binding => binding.operation_id === operation);
  assert.equal(originals.length, 1);
  const original = originals[0];
  assert.equal(original.full_method, "/controlplane.v1.RuntimeWorkService/ObserveWorkspace");
  assert.equal(original.caller_workload_id, "runtime-controller");
  assert.equal(original.permission, operation);
  assert.equal(original.authority_proof_producer_id, "control-plane.runtime-controller");
  assert.deepEqual(original.authority_sources, ["DOMAIN_STATE"]);
  const records = classification.operations.filter(record => record.operation_id === operation);
  assert.equal(records.length, 1);
  assert.equal(records[0].actor_mode, "SERVICE_OWNER_RESOLVED");
  assert.equal(records[0].source_binding_sha256, bindingDigest(original));
  const local = buildServicePolicy(source, classification).bindings.filter(binding => binding.operation_id === operation);
  assert.deepEqual(local, [{caller_spiffe_id: original.caller_spiffe_id,
    full_method: original.full_method, operation_id: operation, permission: operation,
    actor_mode: "SERVICE_OWNER_RESOLVED", project_required: false}]);
  const changed = structuredClone(source);
  changed.policy.operation_bindings.find(binding => binding.operation_id === operation).caller_workload_id = "control-api-gateway";
  assert.throws(() => buildServicePolicy(changed, classification), /service operation classification drift/);
});

test("проверка API-подключения сохраняет USER/OCC/idempotency без device alias", () => {
  const policy = buildServicePolicy(source, classification);
  const operation = "platform.command.provider-accounts.authorization.verify";
  const sourceBindings = source.policy.operation_bindings.filter(value => value.operation_id === operation);
  assert.equal(sourceBindings.length, 1);
  // Owner разрешает opaque account ref из подписанного RPC внутри организации;
  // отдельный caller-supplied resource locator не назначает полномочия.
  assert.deepEqual(sourceBindings[0].request_profile, {mode:"UNARY_PROTO_SHA256",resource:"FORBIDDEN",version:"REQUIRED",attempt:"FORBIDDEN",idempotency:"REQUIRED"});
  assert.deepEqual(sourceBindings[0].authority_sources, ["OIDC_SESSION","DOMAIN_STATE"]);
  assert.deepEqual(policy.bindings.filter(value => value.operation_id === operation), [{caller_spiffe_id:"spiffe://kodex.local/ns/kodex-system/sa/control-api-gateway",full_method:"/controlplane.v1.PlatformCommandService/VerifyProviderAccountAuthorization",operation_id:operation,permission:operation,actor_mode:"USER_CREDENTIAL_REQUIRED",project_required:false}]);
  assert.ok(!source.policy.operation_bindings.some(value => value.operation_id === "platform.command.provider-accounts.device-verify" || value.full_method === "/controlplane.v1.PlatformCommandService/VerifyProviderAccountDeviceAuthorization"));
  for (const mutate of [value => {value.request_profile.version="FORBIDDEN";}, value => {value.authority_sources=["DOMAIN_STATE"];}, value => {value.caller_workload_id="agent-runner";}]) {
    const changed=structuredClone(source);
    mutate(changed.policy.operation_bindings.find(value=>value.operation_id===operation));
    assert.throws(()=>buildServicePolicy(changed,classification),/classification drift/);
  }
});

test("каталог моделей сохраняет exact gateway mapping и обязательную пользовательскую authority", () => {
 const operation="platform.query.model-discovery.list";
 const originals=source.policy.operation_bindings.filter(binding=>binding.operation_id===operation);
 assert.equal(originals.length,1);
 const original=originals[0];
 assert.equal(original.authority_proof_producer_id,"control-plane.oidc");
 assert.deepEqual(original.authority_sources,["OIDC_SESSION","DOMAIN_STATE"]);
 assert.deepEqual(original.request_profile,{mode:"UNARY_PROTO_SHA256",resource:"FORBIDDEN",version:"FORBIDDEN",attempt:"FORBIDDEN",idempotency:"FORBIDDEN"});
 const expected={caller_spiffe_id:"spiffe://kodex.local/ns/kodex-system/sa/control-api-gateway",full_method:"/controlplane.v1.PlatformQueryService/ListModelDiscovery",operation_id:operation,permission:operation,actor_mode:"USER_CREDENTIAL_REQUIRED",project_required:false};
 const compiled=buildServicePolicy(source,classification).bindings.filter(binding=>binding.operation_id===operation);
 assert.deepEqual(compiled,[expected]);
 const generated=JSON.parse(readFileSync(new URL("../../services/internal/control-plane/internal/app/service-identity-policy.json",import.meta.url),"utf8"));
 assert.deepEqual(generated.bindings.filter(binding=>binding.operation_id===operation),compiled);
 for(const mutate of [binding=>binding.caller_spiffe_id="spiffe://kodex.local/ns/kodex-system/sa/agent-runner",binding=>binding.full_method="/controlplane.v1.PlatformQueryService/ListModels",binding=>binding.permission="organization.view",binding=>binding.request_profile.resource="REQUIRED"]) {
  const changed=structuredClone(source);mutate(changed.policy.operation_bindings.find(binding=>binding.operation_id===operation));
  assert.throws(()=>buildServicePolicy(changed,classification),/service operation classification drift/);
 }
});

test("заявки на модельные маршруты используют только подписанный пользовательский запрос", () => {
  const policy = buildServicePolicy(source, classification);
  for (const [operation, method] of [
    ["platform.query.provider-route-registrations.list", "/controlplane.v1.PlatformQueryService/ListProviderRouteRegistrations"],
    ["platform.command.provider-route-registrations.submit", "/controlplane.v1.PlatformCommandService/SubmitProviderRouteRegistration"],
    ["platform.command.provider-route-registrations.cancel", "/controlplane.v1.PlatformCommandService/CancelProviderRouteRegistration"],
  ]) {
    assert.deepEqual(policy.bindings.filter(binding => binding.operation_id === operation), [{
      caller_spiffe_id: "spiffe://kodex.local/ns/kodex-system/sa/control-api-gateway",
      full_method: method,
      operation_id: operation,
      permission: operation,
      actor_mode: "USER_CREDENTIAL_REQUIRED",
      project_required: false,
    }]);
  }
});
