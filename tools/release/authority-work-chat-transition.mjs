import {createHash} from 'node:crypto';
import {readFileSync} from 'node:fs';
import {authorityReadbackContract} from './authority-readback-targets.mjs';
import {renderAuthorityPolicyEnvironment} from './authority-policy-environment.mjs';

export const workChatAuthorityTransition = 'WORK_CHAT_110_121';

const sources = {
  predecessor: {
    revision:110,
    sha256:'08417f7f073c6fdaf2f0a0d1d2d803fa3997acaec39dae84746251fa467681fb',
    path:'./fixtures/authority-policy-revision110.json',
  },
  desired: {
    revision:121,
    sha256:'d28dd8f5a13fcf52d86550a8f0e33217469115d43ff234c007e52fe1719bd1e1',
    path:'../../deploy/k8s/base/internal-rpc-authority-publisher/authority-policy.json',
  },
};
const registrySHA256 = 'bd9e0e20e729e68839dfa540f9f71f73a70fddfce84cffe6e25ebc8d99549a00';
const registryPath = '../../deploy/k8s/base/internal-rpc-authority-publisher/key-delivery-targets.yaml';
const digest = value => createHash('sha256').update(value).digest('hex');
const requireValue = (ok, code) => {if (!ok) throw Error(code);};

// Допустимы только опубликованный предшественник и исходник целевого render.
export function workChatPolicySource(role) {
  const source = Object.hasOwn(sources, role) ? sources[role] : undefined;
  requireValue(source, 'WORK_CHAT_POLICY_ROLE_REJECTED');
  const raw = readFileSync(new URL(source.path, import.meta.url), 'utf8');
  requireValue(digest(raw) === source.sha256 && JSON.parse(raw).policy_revision === source.revision,
    'WORK_CHAT_POLICY_SOURCE_CHANGED');
  return {raw, revision:source.revision, sourceSHA256:source.sha256};
}

export function validateWorkChatPolicy(raw, role, environment) {
  const source = workChatPolicySource(role);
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
