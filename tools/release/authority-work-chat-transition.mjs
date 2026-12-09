import {createHash} from 'node:crypto';
import {readFileSync} from 'node:fs';
import {authorityReadbackContract} from './authority-readback-targets.mjs';
import {renderAuthorityPolicyEnvironment} from './authority-policy-environment.mjs';

export const workChatAuthorityTransition = 'WORK_CHAT_110_121';

export const runtimeInspectionAuthorityTransition = 'RUNTIME_INSPECTION_121_123';

const catalogPath = '../../deploy/k8s/base/internal-rpc-authority-publisher/authority-policy.json';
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
  123: {sha256:'5a4153a0aa1dbb454f96210314a3935bc7c85b31a038843059c7eaad9bc47a94', path:catalogPath},
};
const transitions = {
  [workChatAuthorityTransition]: {predecessor:110, desired:121},
  [runtimeInspectionAuthorityTransition]: {predecessor:121, desired:123},
};

export function usesImmutableCatalogProjection(profile) {
  return Object.hasOwn(transitions, profile);
}

const registrySHA256 = 'bd9e0e20e729e68839dfa540f9f71f73a70fddfce84cffe6e25ebc8d99549a00';
const registryPath = '../../deploy/k8s/base/internal-rpc-authority-publisher/key-delivery-targets.yaml';
const digest = value => createHash('sha256').update(value).digest('hex');
const requireValue = (ok, code) => {if (!ok) throw Error(code);};

// Для 121 удаляются ровно новые bindings. Побайтная сверка с опубликованным
// отпечатком не позволяет пересобрать предшественник из изменённого контракта.
function workChatPredecessor() {
  const {raw} = workChatPolicySource('desired', runtimeInspectionAuthorityTransition);
  const policy = JSON.parse(raw);
  policy.policy_revision = 121;
  policy.policy.operation_bindings = policy.policy.operation_bindings.filter(
    binding => !runtimeInspectionOperations.has(binding.operation_id),
  );
  for (const producer of policy.policy.authority_proof_producers) {
    producer.allowed_operation_ids = producer.allowed_operation_ids.filter(id => !runtimeInspectionOperations.has(id));
  }
  return JSON.stringify(policy, null, 2) + '\n';
}

// Допустимы только неизменяемые опубликованные предшественники и исходник целевого render.
export function workChatPolicySource(role, profile = workChatAuthorityTransition) {
  const transition = Object.hasOwn(transitions, profile) ? transitions[profile] : {};
  const revision = Object.hasOwn(transition, role) ? transition[role] : undefined;
  const source = catalogSources[revision];
  requireValue(source, 'WORK_CHAT_POLICY_ROLE_REJECTED');
  const raw = source.path === undefined ? workChatPredecessor() : readFileSync(new URL(source.path, import.meta.url), 'utf8');
  requireValue(digest(raw) === source.sha256 && JSON.parse(raw).policy_revision === revision,
    'WORK_CHAT_POLICY_SOURCE_CHANGED');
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
