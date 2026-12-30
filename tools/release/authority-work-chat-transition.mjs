import {createHash} from 'node:crypto';
import {readFileSync} from 'node:fs';
import {authorityReadbackContract} from './authority-readback-targets.mjs';
import {renderAuthorityPolicyEnvironment} from './authority-policy-environment.mjs';

export const workChatAuthorityTransition = 'WORK_CHAT_110_121';

export const runtimeInspectionAuthorityTransition = 'RUNTIME_INSPECTION_121_123';

export const runtimeWebReadAuthorityTransition = 'RUNTIME_WEB_READ_123_124';

export const providerRouteRegistrationAuthorityTransition = 'PROVIDER_ROUTE_REGISTRATION_124_125';

export const searchServicesAuthorityTransition = 'SEARCH_SERVICES_125_126';
export const searchAndRouteAuthorityTransition = 'SEARCH_AND_ROUTE_DECISIONS_125_127';
export const routeDecisionAuthorityTransition = 'PROVIDER_ROUTE_DECISION_126_127';
export const nodeRetryAuthorityTransition = 'NODE_RETRY_132_133';
const nodeRetryOperations = new Set(['platform.command.runs.node.retry', 'platform.query.runs.node-retry.get']);
export const workflowAuthorityTransition = 'WORKFLOWS_131_132';
const workflowOperations = new Set([
  'platform.command.automations.actions.retry',
  'platform.command.automations.calendar.publish',
  'platform.command.automations.calendar.restore',
  'platform.command.automations.calendar.save',
  'platform.command.automations.events.cancel',
  'platform.command.automations.events.reprocess',
  'platform.command.automations.receivers.create',
  'platform.command.automations.receivers.enable',
  'platform.command.automations.receivers.test',
  'platform.command.automations.receivers.update',
  'platform.command.automations.rules.archive',
  'platform.command.automations.rules.create',
  'platform.command.automations.rules.pause',
  'platform.command.automations.rules.publish',
  'platform.command.automations.rules.restore',
  'platform.command.automations.rules.resume',
  'platform.command.automations.rules.rotate',
  'platform.command.automations.rules.save',
  'platform.interactions.automations.download',
  'platform.interactions.automations.receive',
  'platform.query.automations.events.list',
  'platform.query.automations.receivers.list',
  'platform.query.automations.revisions.list',
  'platform.query.automations.rules.get',
  'platform.query.automations.rules.list',
  'platform.query.automations.rules.preview',
  'platform.workspace-git.push.stage',
  'platform.workspace-git.push.read',
  'platform.workspace-git.fetch.stage',
  'platform.workspace-git.fetch.read',
  'platform.application-releases.source.register',
  'platform.application-releases.receipt.read',
  'platform.application-releases.build.claim',
  'platform.application-releases.build.renew',
  'platform.application-releases.build.complete',
  'platform.application-releases.admission.claim',
  'platform.application-releases.admission.renew',
  'platform.application-releases.admission.complete',
  'platform.application-releases.promotion.claim',
  'platform.application-releases.promotion.authorize',
  'platform.application-releases.promotion.complete',
  'platform.workflow-deliveries.work.claim',
  'platform.workflow-deliveries.work.begin',
  'platform.workflow-deliveries.work.complete',
]);
export const roomsAuthorityTransition = 'CHAT_ROOMS_130_131';
export const sharingAuthorityTransition = 'CHAT_SHARING_129_130';
export const availabilityAuthorityTransition = 'INSTALLATION_AVAILABILITY_128_129';
export const backupAuthorityTransition = 'INSTALLATION_BACKUP_127_128';
export const routeBackupAuthorityTransition = 'ROUTES_AND_BACKUP_126_128';
const decisionOperations = new Set(['platform.command.provider-route-registrations.approve', 'platform.command.provider-route-registrations.decline']);
const searchOperations = new Set(['platform.command.search-services.set', 'platform.query.search-services.list']);

const catalogPath = '../../deploy/k8s/base/internal-rpc-authority-publisher/authority-policy.json';
const providerRouteRegistrationOperations = new Set([
  'platform.command.provider-route-registrations.cancel',
  'platform.command.provider-route-registrations.submit',
  'platform.query.provider-route-registrations.list',
]);
const runtimeWebReadOperation = 'platform.runtime.web-read.authorize';
const runtimeInspectionOperations = new Set([
  'platform.command.artifact-scanning.set',
  'platform.command.mattermost-subscription.configure',
  'platform.command.provider-model-offers.create',
  'platform.command.provider-model-offers.update',
  'platform.query.mattermost-subscription.get',
  'platform.query.provider-model-offers.list',
  'platform.query.run-model-inputs.get',
]);
const catalogSources = {
  110: {sha256:'08417f7f073c6fdaf2f0a0d1d2d803fa3997acaec39dae84746251fa467681fb', path:'./fixtures/authority-policy-revision110.json'},
  121: {sha256:'d28dd8f5a13fcf52d86550a8f0e33217469115d43ff234c007e52fe1719bd1e1'},
  123: {sha256:'5a4153a0aa1dbb454f96210314a3935bc7c85b31a038843059c7eaad9bc47a94'},
  124: {sha256:'3e68d1a02d254a55399664953250b7f4dcb186126e5b1988a6929f406df8e590', path:'./fixtures/authority-policy-revision124.json'},
  125: {sha256:'a421805ceb4840757f8275be4e3f429ee8dde827100943bb4816f2e4267c57d8'},
  126: {sha256:'1399c11ce1b07bbefcdf0942807792d276b51a0542cd785f199d551dcc001520'},
  127: {sha256:'cdb16845d3da14d4f3535ff76d258554cad399ad760641089fb704b86ceecc15'},
  128: {sha256:'45884aacb8c020ae6555738077c11222dcceeea0fd033b7bb3b02541ec24be02'},
  129: {sha256:'a7677b38aaca37e3b90e9fbf00c58140c8ec36b7088098b63d09980fe208e7f3'},
  130: {sha256:'c88725cc506ae4ee285eee041130faf3c0fb6c79bb5716eccccb0774a1225d59'},
  131: {sha256:'f48b922a64597a5530852d00c046922317077c773bf18ae953a25afb1fb58b3b'},
  132: {sha256:'fca3fcb0fc8dc8d5b5df65262a3e4d4af8448dcde76f207a42d5bbdd5cadecf5'},
  133: {sha256:'25fe41e24446106f4b4c56ebd51055c44bcb3d3a99e5d9ce5cd2552750f777c0', path:catalogPath},
};
const transitions = {
  [nodeRetryAuthorityTransition]: {predecessor:132, desired:133},
  [workflowAuthorityTransition]: {predecessor:131, desired:132},
  [roomsAuthorityTransition]: {predecessor:130, desired:131},
  [sharingAuthorityTransition]: {predecessor:129, desired:130},
  [availabilityAuthorityTransition]: {predecessor:128, desired:129},
  [backupAuthorityTransition]: {predecessor:127, desired:128},
  [routeBackupAuthorityTransition]: {predecessor:126, desired:128},
  [workChatAuthorityTransition]: {predecessor:110, desired:121},
  [runtimeInspectionAuthorityTransition]: {predecessor:121, desired:123},
  [runtimeWebReadAuthorityTransition]: {predecessor:123, desired:124},
  [providerRouteRegistrationAuthorityTransition]: {predecessor:124, desired:125},
  [searchAndRouteAuthorityTransition]: {predecessor:125, desired:127},
  [routeDecisionAuthorityTransition]: {predecessor:126, desired:127},
  [searchServicesAuthorityTransition]: {predecessor:125, desired:126},
};

export function usesImmutableCatalogProjection(profile) {
  return Object.hasOwn(transitions, profile);
}

const registrySHA256 = 'bd9e0e20e729e68839dfa540f9f71f73a70fddfce84cffe6e25ebc8d99549a00';
const registryPath = '../../deploy/k8s/base/internal-rpc-authority-publisher/key-delivery-targets.yaml';
const digest = value => createHash('sha256').update(value).digest('hex');
const requireValue = (ok, code) => {if (!ok) throw Error(code);};

// Для предшественника удаляются ровно новые bindings. Побайтная сверка с опубликованным
// отпечатком не позволяет пересобрать предшественник из изменённого контракта.
function stripPolicyOperations(raw, revision, operations) {
  const policy = JSON.parse(raw);
  policy.policy_revision = revision;
  policy.policy.operation_bindings = policy.policy.operation_bindings.filter(
    binding => !operations.has(binding.operation_id),
  );
  for (const producer of policy.policy.authority_proof_producers) {
    producer.allowed_operation_ids = producer.allowed_operation_ids.filter(id => !operations.has(id));
  }
  return JSON.stringify(policy, null, 2) + '\n';
}

// Допустимы только неизменяемые опубликованные предшественники и исходник целевого render.
export function workChatPolicySource(role, profile = workChatAuthorityTransition) {
  const transition = Object.hasOwn(transitions, profile) ? transitions[profile] : {};
  const revision = Object.hasOwn(transition, role) ? transition[role] : undefined;
  const source = catalogSources[revision];
  requireValue(source, 'WORK_CHAT_POLICY_ROLE_REJECTED');
  let raw;
  if(revision===121){
    raw=stripPolicyOperations(workChatPolicySource('desired',runtimeInspectionAuthorityTransition).raw,121,runtimeInspectionOperations);
  }else if(revision===123){
    raw=stripPolicyOperations(workChatPolicySource('desired',runtimeWebReadAuthorityTransition).raw,123,new Set([runtimeWebReadOperation]));
  }else if(revision===132){
    raw=stripPolicyOperations(workChatPolicySource('desired',nodeRetryAuthorityTransition).raw,132,nodeRetryOperations);
  }else if(revision===131){
    raw=stripPolicyOperations(workChatPolicySource('desired',workflowAuthorityTransition).raw,131,workflowOperations);
  }else if(revision===130){
    raw=stripPolicyOperations(workChatPolicySource('desired',roomsAuthorityTransition).raw,130,new Set(["platform.query.chat-rooms.list", "platform.command.chat-rooms.create", "platform.query.chat-room.read", "platform.command.chat-room.members.replace", "platform.command.chat-room.message.send", "platform.query.support-view.get", "platform.command.support-view.start", "platform.command.support-view.stop"]));
  }else if(revision===129){
    raw=stripPolicyOperations(workChatPolicySource('desired',sharingAuthorityTransition).raw,129,new Set(['platform.query.shared-chats.list', 'platform.query.shared-chat.read', 'platform.query.chat-share.get', 'platform.command.chat-share.replace']));
  }else if(revision===128){
    raw=stripPolicyOperations(workChatPolicySource('desired',availabilityAuthorityTransition).raw,128,new Set(['platform.command.maintenance.availability']));
  }else if(revision===127){
    raw=stripPolicyOperations(workChatPolicySource('desired',backupAuthorityTransition).raw,127,new Set(['platform.command.maintenance.backup']));
  }else if(revision===126){
    raw=stripPolicyOperations(workChatPolicySource('desired',routeDecisionAuthorityTransition).raw,126,decisionOperations);
  }else if(revision===125){
    raw=stripPolicyOperations(workChatPolicySource('desired',searchServicesAuthorityTransition).raw,125,searchOperations);
  }else{
    raw=readFileSync(new URL(source.path,import.meta.url),'utf8');
  }
  requireValue(digest(raw) === source.sha256 && JSON.parse(raw).policy_revision === revision,
    'WORK_CHAT_POLICY_SOURCE_CHANGED');
  if(revision===125)requireValue(digest(stripPolicyOperations(raw,124,providerRouteRegistrationOperations))===catalogSources[124].sha256,
    'PROVIDER_ROUTE_REGISTRATION_POLICY_PREDECESSOR_CHANGED');
  return {raw, revision, sourceSHA256:source.sha256};
}

export function validateWorkChatPolicy(raw, role, environment, profile = workChatAuthorityTransition) {
  const source = workChatPolicySource(role, profile);
  const rendered = renderAuthorityPolicyEnvironment(source.raw, environment);
  requireValue(raw === rendered.raw, 'WORK_CHAT_POLICY_RENDER_CHANGED');
  return {revision:source.revision, sha256:rendered.renderedSHA256, sourceSHA256:source.sourceSHA256};
}

// Новый policy catalog не добавляет получателей ключей и не меняет bindings реестра.
export function workChatRegistrySource() {
  const raw = readFileSync(new URL(registryPath, import.meta.url), 'utf8');
  requireValue(digest(raw) === registrySHA256, 'WORK_CHAT_REGISTRY_SOURCE_CHANGED');
  return raw;
}

export function workChatAuthorityReadbackContract() {
  const readers = authorityReadbackContract(workChatRegistrySource());
  requireValue(readers.registeredReadbackCount === 18 && readers.expectedReadbackCount === 16,
    'WORK_CHAT_AUTHORITY_READBACKS_REJECTED');
  return readers;
}
