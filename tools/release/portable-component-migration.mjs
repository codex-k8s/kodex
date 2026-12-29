import {workflowFileProvenanceMigration,isWorkflowFileProvenanceMigrationProfile} from './workflow-file-provenance-migration-contract.mjs';
import {artifactGrantCatalogRequired,artifactGrantCatalogReceipt,artifactGrantSchemaCommand,artifactGrantSchemaJobName} from './artifact-retention-grant-catalog.mjs';
import {personalArtifactGrantRepairSpec} from './personal-integrations-artifact-grant-repair.mjs';
import {personalArtifactSocketRepairSpec} from './personal-integrations-artifact-socket-repair.mjs';
import {personalIntegrationsArtifactSpecMatches} from './personal-integrations-artifact-spec.mjs';
import {legacyPersonalStagedInputsSchema,personalStagedInputsSchema,stageArtifactRetentionIssuerSpec,stagePersonalIntegrationsControlPlaneSpec} from './artifact-retention-issuer-inputs.mjs';
import {isPersonalIntegrationsMigrationProfile,requirePersonalIntegrationsDeliveryPrerequisite,validPersonalIntegrationsAuthoritySchemaHeads} from './personal-integrations-migration-contract.mjs';
import {telegramStagedPolicyProtocol} from './telegram-cp-policy.mjs';
import {telegramDeploymentInputs} from './telegram-runtime-inputs.mjs';
import {telegramAuthorityReadbackContract} from './authority-telegram-transition.mjs';
import {personalIntegrationsAuthorityReadbackContract} from './authority-personal-integrations-source.mjs';
import {stagePersonalIntegrationsCPPolicy,ensurePersonalIntegrationsPolicyProjection,readPersonalIntegrationsPolicyProjection} from './personal-integrations-cp-policy.mjs';
import {validateTelegramIntroducedReceiverProof} from './telegram-introduction-contract.mjs';
import { createHash } from 'node:crypto';
import { fingerprint, withPrivatePatchFile } from './scoped-release.mjs';
import { portableRunnerTarget } from './portable-runner-target.mjs';
import { isProvenStoppedPod } from './stable-archive-transition.mjs';

const requireValue = (ok, code) => { if (!ok) throw new Error(code); };
const fields = (value, keys) => value && typeof value === 'object' && !Array.isArray(value) &&
  Object.keys(value).sort().join(',') === [...keys].sort().join(',');
const sha = value => typeof value === 'string' && /^[a-f0-9]{64}$/.test(value);
const revision = value => typeof value === 'string' && /^[a-f0-9]{40}$/.test(value) && value !== '0'.repeat(40);
const uid = value => typeof value === 'string' && /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(value);
const image = value => typeof value === 'string' && /^[a-z0-9][a-z0-9.-]*(?::[1-9][0-9]{0,4})?\/[a-z0-9][a-z0-9._/-]*@sha256:[a-f0-9]{64}$/.test(value) && !value.includes('/../');
const integrationGatewayShutdownGraceSeconds = 60;
// Ограниченный полный manifest: единый byte budget publisher и consumer.
export const componentImageLockMaxBytes = 128 << 10;
export const componentImageLockMaxBase64 = 4 * Math.ceil(componentImageLockMaxBytes / 3);
const extendedComponentImageLockMaxBytes = 640 << 10;
export const componentPublicationMaxBytes = 2 << 20;
export const componentMigrationSchema = 'kodex.portable-component-migration/v1';
export const componentMigrationCohortSchema = 'kodex.portable-component-migration/v2';
const profiles = Object.freeze({
  [workflowFileProvenanceMigration.profile]: Object.freeze({schema:componentMigrationCohortSchema,
    before:workflowFileProvenanceMigration.before,after:workflowFileProvenanceMigration.after,contract:'WORKFLOW_FILE_PROVENANCE_UPGRADE',
    components:Object.freeze(['control-plane']),maintenanceOnly:Object.freeze(['control-api-gateway'])}),
  'personal-integrations': Object.freeze({schema:componentMigrationCohortSchema,before:20261114140000,after:20261114170000,
    contract:'PERSONAL_INTEGRATIONS_UPGRADE',components:Object.freeze(['control-plane','runtime-controller','integration-gateway','control-api-gateway','staff-control-center','secret-broker','email-bridge','egress-gateway','artifact-retention'])}),
  'personal-integrations-backup': Object.freeze({schema:componentMigrationCohortSchema,before:20261114140000,after:20261114170000,
    contract:'PERSONAL_INTEGRATIONS_UPGRADE',components:Object.freeze(['control-plane','runtime-controller','integration-gateway','control-api-gateway','staff-control-center','secret-broker','email-bridge','egress-gateway','artifact-retention'])}),
  'telegram-notifications': Object.freeze({schema:componentMigrationCohortSchema,before:20261114130000,after:20261114140000,
    contract:'TELEGRAM_NOTIFICATIONS_UPGRADE',introduced:'interaction-gateway',components:Object.freeze(['control-plane','control-api-gateway','staff-control-center','egress-gateway','interaction-gateway'])}),
  'telegram-notifications-backup': Object.freeze({schema:componentMigrationCohortSchema,before:20261114130000,after:20261114140000,
    contract:'TELEGRAM_NOTIFICATIONS_UPGRADE',introduced:'interaction-gateway',components:Object.freeze(['control-plane','control-api-gateway','staff-control-center','egress-gateway','interaction-gateway'])}),
  'sentry-observability': Object.freeze({schema:componentMigrationCohortSchema,before:20261114120000,after:20261114130000,
    contract:'SENTRY_OBSERVABILITY_UPGRADE',components:Object.freeze(['control-plane','runtime-controller','integration-gateway','control-api-gateway','staff-control-center'])}),
  'sentry-observability-backup': Object.freeze({schema:componentMigrationCohortSchema,before:20261114120000,after:20261114130000,
    contract:'SENTRY_OBSERVABILITY_UPGRADE',components:Object.freeze(['control-plane','runtime-controller','integration-gateway','control-api-gateway','staff-control-center'])}),
  'workspace-unbound-stop': Object.freeze({schema:componentMigrationSchema,before:20261112000100,after:20261113000100,
    contract:'WORKSPACE_UNBOUND_STOP_UPGRADE',components:Object.freeze(['control-plane','runtime-controller'])}),
  'github-repository-scope': Object.freeze({schema:componentMigrationCohortSchema,before:20261113000100,after:20261114120000,
    contract:'GITHUB_REPOSITORY_SCOPE_UPGRADE',components:Object.freeze(['control-plane','runtime-controller','integration-gateway','control-api-gateway','staff-control-center'])}),
  'github-repository-scope-backup': Object.freeze({schema:componentMigrationCohortSchema,before:20261113000100,after:20261114120000,
    contract:'GITHUB_REPOSITORY_SCOPE_UPGRADE',components:Object.freeze(['control-plane','runtime-controller','integration-gateway','control-api-gateway','staff-control-center'])}),
});
const componentSources = Object.freeze({'artifact-retention':'services/jobs/artifact-retention/','secret-broker':'services/internal/secret-broker/','email-bridge':'services/internal/email-bridge/','control-plane':'services/internal/control-plane/',
  'egress-gateway':'services/external/egress-gateway/','interaction-gateway':'services/external/interaction-gateway/',
  'runtime-controller':'services/internal/runtime-controller/','integration-gateway':'services/external/integration-gateway/',
  'control-api-gateway':'services/external/control-api-gateway/','staff-control-center':'services/staff/control-center/'});
const names = Object.keys(componentSources);

// Реестр закрыт: имя schema или произвольный массив компонентов не добавляют профиль.
export const isComponentMigrationProfile = profile => Object.hasOwn(profiles,profile);
const supportsRoutineAPIRestoration=profile=>isWorkflowFileProvenanceMigrationProfile(profile)||
  ['sentry-observability','sentry-observability-backup'].includes(profile);
export const isComponentMigrationPublication = value => value?.schema === componentMigrationSchema || value?.schema === componentMigrationCohortSchema;
// Personal cohort и 051 сохраняют полный Git manifest от исходного release lock.
// Aggregate budget и прежние профили сохраняют свои отдельные пределы.
export function componentImageLockBudget(profile) {
  requireValue(isComponentMigrationProfile(profile),'COMPONENT_MIGRATION_PROFILE_INVALID');
  const extended=isPersonalIntegrationsMigrationProfile(profile)||isWorkflowFileProvenanceMigrationProfile(profile);
  const bytes=extended?extendedComponentImageLockMaxBytes:componentImageLockMaxBytes;
  return {bytes,base64:4*Math.ceil(bytes/3)};
}
export function componentMigrationNames(profile) {
  requireValue(isComponentMigrationProfile(profile),'COMPONENT_MIGRATION_PROFILE_INVALID');
  return [...profiles[profile].components];
}
// Сервис, который только останавливается, участвует в handoff без новой публикации образа.
export function componentMigrationHandoffNames(profile) {
  return [...componentMigrationNames(profile),...(profiles[profile].maintenanceOnly??[])];
}

// Producer использует тот же закрытый профиль и корни исходников, что consumer.
export function componentMigrationConfiguration(profile) {
  requireValue(isComponentMigrationProfile(profile),'COMPONENT_MIGRATION_PROFILE_INVALID');
  return {...structuredClone(profiles[profile]),sources:{...componentSources}};
}
export function componentMigrationTargetNames(profile) {
  return [...new Set([...componentMigrationHandoffNames(profile),'control-api-gateway'])];
}

// Только installation profile: его producer deployment_profile.py использует
// sort_keys=True, separators=(",", ":"), ensure_ascii=True. Ключи допустимого
// stock profile фиксированы в ASCII; значения URL могут содержать Unicode.
function installationProfileFingerprint(profile) {
  const wire=JSON.stringify(profile,(_key,value) => value && typeof value === 'object' && !Array.isArray(value)
    ? Object.fromEntries(Object.keys(value).sort().map(key => [key,value[key]])) : value)
    .replace(/[\u007f-\uffff]/g,character => `\\u${character.charCodeAt(0).toString(16).padStart(4,'0')}`);
  return createHash('sha256').update(wire).digest('hex');
}

// Честный alternate receipt: stock component-lock bytes и выполненный CRI proof,
// а не синтезированная stable-publication INTENT/PASS история другого publisher.
export function componentMigrationPublication(value, source, profile = 'workspace-unbound-stop') {
  requireValue(Buffer.byteLength(JSON.stringify(value)??'') <= componentPublicationMaxBytes, 'COMPONENT_MIGRATION_PUBLICATION_TOO_LARGE');
  requireValue(isComponentMigrationProfile(profile),'COMPONENT_MIGRATION_PROFILE_INVALID');
  const configuration=profiles[profile], componentsNames=configuration.components,lockBudget=componentImageLockBudget(profile);
  const extended=configuration.schema === componentMigrationCohortSchema;
  requireValue(fields(value, ['schema','profile','context','clusterUID','namespaceUID','baseSourceSHA','baseReleaseLockSHA256',
    'schemaHeadsBefore','schemaHeadsAfter','runtimeABI','runnerInput','registry','repositoryPrefix','nodeUIDs','components',...(extended?['baseSchemaHeads']:[]),...(configuration.introduced?['introducedReceiver']:[])]) &&
    value.schema === configuration.schema && value.profile === profile &&
    typeof value.context === 'string' && /^[A-Za-z0-9_.:@/-]{1,160}$/.test(value.context) && uid(value.clusterUID) && uid(value.namespaceUID) &&
    revision(source?.revision) && revision(value.baseSourceSHA) && sha(value.baseReleaseLockSHA256) &&
    value.runtimeABI === 5 && value.runnerInput === 'v10' &&
    typeof value.registry === 'string' && /^[a-z0-9][a-z0-9.-]*(?::[1-9][0-9]{0,4})?$/.test(value.registry) &&
    typeof value.repositoryPrefix === 'string' && /^[a-z0-9][a-z0-9._/-]*$/.test(value.repositoryPrefix) && !value.repositoryPrefix.includes('..'), 'COMPONENT_MIGRATION_PUBLICATION_INVALID');
  if(configuration.introduced)validateTelegramIntroducedReceiverProof(value.introducedReceiver,source.revision);
  const schemaKeys = ['control-plane','internal-rpc-authority','email-bridge'];
  requireValue(fields(value.schemaHeadsBefore,schemaKeys) && fields(value.schemaHeadsAfter,schemaKeys) &&
    schemaKeys.every(k => Number.isSafeInteger(value.schemaHeadsBefore[k]) && value.schemaHeadsBefore[k] > 0) &&
    value.schemaHeadsBefore['control-plane'] === configuration.before && value.schemaHeadsAfter['control-plane'] === configuration.after &&
    schemaKeys.filter(k => k !== 'control-plane').every(k => value.schemaHeadsAfter[k] === value.schemaHeadsBefore[k]), 'COMPONENT_MIGRATION_SCHEMA_INVALID');
  // Seal описывает исходную полную установку. Текущий predecessor проверяется
  // отдельно полным PG catalog; после043 исходный seal042 не переписывается.
  if (extended) requireValue(fields(value.baseSchemaHeads,schemaKeys) &&
    (isPersonalIntegrationsMigrationProfile(profile)?[20261112000100,20261113000100,20261114140000]:[20261112000100,20261113000100]).includes(value.baseSchemaHeads['control-plane']) &&
    ((isPersonalIntegrationsMigrationProfile(profile)||isWorkflowFileProvenanceMigrationProfile(profile))?validPersonalIntegrationsAuthoritySchemaHeads(value.baseSchemaHeads,value.schemaHeadsBefore,value.schemaHeadsAfter):schemaKeys.filter(k=>k!=='control-plane').every(k=>value.baseSchemaHeads[k]===value.schemaHeadsBefore[k])),'COMPONENT_MIGRATION_BASE_SCHEMA_INVALID');
  requireValue(Array.isArray(value.nodeUIDs) && value.nodeUIDs.length > 0 && value.nodeUIDs.length <= 64 &&
    value.nodeUIDs.every(uid) && new Set(value.nodeUIDs).size === value.nodeUIDs.length &&
    Array.isArray(value.components) && value.components.length === componentsNames.length &&
    value.components.map(c => c.component).join(',') === componentsNames.join(','), 'COMPONENT_MIGRATION_PAIR_INVALID');
  const components = value.components.map(part => {
    requireValue(fields(part,['component','expectedImageRef','componentLockRawBase64','componentLockSHA256','nodeProof']) &&
      image(part.expectedImageRef) && sha(part.componentLockSHA256) && typeof part.componentLockRawBase64 === 'string' &&
      part.componentLockRawBase64.length <= lockBudget.base64, 'COMPONENT_MIGRATION_LOCK_INVALID');
    const raw = Buffer.from(part.componentLockRawBase64,'base64');
    requireValue(raw.length > 0 && raw.length <= lockBudget.bytes && raw.toString('base64') === part.componentLockRawBase64 &&
      createHash('sha256').update(raw).digest('hex') === part.componentLockSHA256, 'COMPONENT_MIGRATION_LOCK_HASH_INVALID');
    let lock;
    try { lock = JSON.parse(raw.toString('utf8')); } catch { throw Error('COMPONENT_MIGRATION_LOCK_INVALID'); }
    // Compact и прежний pretty publisher сохраняют ровно один LF. Roundtrip
    // отвергает duplicate keys и произвольное оформление при общем ограниченном byte budget.
    requireValue(raw.equals(Buffer.from(JSON.stringify(lock)+'\n')) ||
      raw.equals(Buffer.from(JSON.stringify(lock,null,2)+'\n')), 'COMPONENT_MIGRATION_LOCK_ENCODING_INVALID');
    requireValue(fields(lock,['schema','component','source_sha','base_application_source_sha','base_release_lock_sha256','image_ref','digest',
      'production_file_sha256','schema_heads','compatibility','build','qualification']) && lock.schema === 'kodex.component-image/v1' &&
      lock.component === part.component && lock.source_sha === source.revision && lock.base_application_source_sha === value.baseSourceSHA &&
      lock.base_release_lock_sha256 === value.baseReleaseLockSHA256 && fingerprint(lock.schema_heads) === fingerprint(value.schemaHeadsAfter) &&
      typeof lock.digest === 'string' && /^sha256:[a-f0-9]{64}$/.test(lock.digest) && lock.digest !== 'sha256:'+'0'.repeat(64) &&
      lock.image_ref === `${value.registry}/${value.repositoryPrefix}/${part.component}@${lock.digest}` && image(lock.image_ref) &&
      (configuration.introduced===part.component ? lock.image_ref===part.expectedImageRef&&lock.image_ref===value.introducedReceiver.imageRef : lock.image_ref !== part.expectedImageRef) && lock.qualification === 'PUBLISHED_NOT_NODE_QUALIFIED_NOT_DEPLOYED' &&
      sha(lock.production_file_sha256) && fields(lock.build,['dockerfile_sha256','metadata_sha256','private_source_sha','platform']) &&
      sha(lock.build?.dockerfile_sha256) && sha(lock.build?.metadata_sha256) &&
      revision(lock.build?.private_source_sha) && lock.build.platform === 'linux/amd64', 'COMPONENT_MIGRATION_LOCK_PROVENANCE_INVALID');
    const compatibility = lock.compatibility;
    const manifest = values => Array.isArray(values) && values.length > 0 && values.length <= 4096 &&
      values.every(v => typeof v === 'string' && /^[A-Za-z0-9_./-]{1,512}$/.test(v) && !v.split('/').includes('..') &&
        ['contracts/','libs/go/',componentSources[part.component]].some(prefix => v.startsWith(prefix))) &&
      fingerprint(values) === fingerprint([...new Set(values)].sort());
    const cohort=compatibility?.verified_cohort;
    requireValue(fields(compatibility,['changed_files','production_files','shared_libs_contracts_unchanged','verified_cohort']) &&
      fields(cohort,['components','changed_files','production_files','anchor','contract_change','schema_change','runner_input_abi']) &&
      manifest(compatibility.changed_files) && manifest(compatibility.production_files) &&
      fingerprint(compatibility.changed_files) === fingerprint(cohort.changed_files) &&
      fingerprint(compatibility.production_files) === fingerprint(cohort.production_files) &&
      compatibility.production_files.every(v => compatibility.changed_files.includes(v)) &&
      compatibility.production_files.includes(cohort.anchor) && cohort.anchor.startsWith(componentSources[part.component]) &&
      compatibility?.shared_libs_contracts_unchanged === false &&
      compatibility.verified_cohort?.contract_change === configuration.contract &&
      compatibility.verified_cohort.schema_change === true && compatibility.verified_cohort.runner_input_abi === 'UNCHANGED' &&
      fingerprint(compatibility.verified_cohort.components) === fingerprint(componentsNames), 'COMPONENT_MIGRATION_COMPATIBILITY_INVALID');
    const proof = part.nodeProof;
    requireValue(fields(proof,['schema','component','sourceSHA','componentLockSHA256','imageRef','clusterUID','namespaceUID','nodes']) &&
      proof.schema === 'kodex.component-node-proof/v1' && proof.component === part.component && proof.sourceSHA === source.revision &&
      proof.componentLockSHA256 === part.componentLockSHA256 && proof.imageRef === lock.image_ref &&
      proof.clusterUID === value.clusterUID && proof.namespaceUID === value.namespaceUID && Array.isArray(proof.nodes) &&
      proof.nodes.length === value.nodeUIDs.length &&
      fingerprint(proof.nodes.map(n => n.uid).sort()) === fingerprint([...value.nodeUIDs].sort()) &&
      proof.nodes.every(n => fields(n,['name','uid','imageRef','repoDigestVerified']) &&
        typeof n.name === 'string' && /^[a-z0-9][a-z0-9.-]{0,252}$/.test(n.name) && n.imageRef === lock.image_ref && n.repoDigestVerified === true) &&
      new Set(proof.nodes.map(n => n.name)).size === proof.nodes.length, 'COMPONENT_MIGRATION_NODE_PROOF_INVALID');
    return {component:part.component,imageRef:lock.image_ref,digest:lock.digest,sourceSHA:lock.source_sha,
      expectedImageRef:part.expectedImageRef,lock,componentLockSHA256:part.componentLockSHA256};
  });
  return {digest:fingerprint(value),components,context:value.context,clusterUID:value.clusterUID,namespaceUID:value.namespaceUID};
}

// UID/installation seal разрешают переносимость context и registry, не подмену
// чужого Deployment и не расширение закрытого двухкомпонентного schema unit.
export function componentMigrationTarget(target, publication, observed) {
  const validated = componentMigrationPublication(publication,{revision:observed.sourceRevision},publication.profile);
  requireValue(validated.context === observed.context && validated.clusterUID === observed.clusterUID &&
    validated.namespaceUID === observed.namespaceUID, 'COMPONENT_MIGRATION_TARGET_MISMATCH');
  const scope = portableRunnerTarget(target,observed);
  const pins=observed.installation.data;
  requireValue(fields(pins,['profile.json','profile.sha256','source.sha','release-lock.sha256','schema-heads.json']) &&
    Object.values(pins).every(v => typeof v === 'string') && pins['source.sha'] === publication.baseSourceSHA &&
    pins['release-lock.sha256'] === publication.baseReleaseLockSHA256, 'COMPONENT_MIGRATION_INSTALLATION_PINS_MISMATCH');
  let heads,profile;
  try {heads=JSON.parse(pins['schema-heads.json']);profile=JSON.parse(pins['profile.json']);}
  catch {throw Error('COMPONENT_MIGRATION_INSTALLATION_PINS_MISMATCH');}
  requireValue(fingerprint(heads) === fingerprint(publication.baseSchemaHeads ?? publication.schemaHeadsBefore) &&
    fields(profile,['version','identity','public_tls']) && profile.version === 1 &&
    installationProfileFingerprint(profile) === pins['profile.sha256'], 'COMPONENT_MIGRATION_INSTALLATION_PINS_MISMATCH');
  const targetNames=componentMigrationTargetNames(publication.profile);
  requireValue(target.resources.length === targetNames.length && targetNames.every(name =>
    target.resources.some(r => r.apiVersion === 'apps/v1' && r.kind === 'Deployment' && r.name === name)) &&
    observed.deployments.length === targetNames.length && new Set(observed.deployments.map(d=>d.metadata?.name)).size === targetNames.length &&
    observed.deployments.every(d => targetNames.includes(d.metadata?.name) && scope.allows(d)) &&
    fingerprint(observed.nodes.map(n => n.metadata.uid).sort()) === fingerprint([...publication.nodeUIDs].sort()) &&
    publication.components.every(c => c.nodeProof.nodes.every(n => observed.nodes.some(actual => actual.metadata.uid === n.uid && actual.metadata.name === n.name &&
      !actual.metadata.deletionTimestamp && actual.status?.conditions?.some(v => v.type === 'Ready' && v.status === 'True')))), 'COMPONENT_MIGRATION_TARGET_MISMATCH');
  const gateway = observed.deployments.find(d => d.metadata.name === 'control-api-gateway');
  const readers=observed.maintenanceReaders,opened=observed.apiRestoration;
  if(opened)requireValue(supportsRoutineAPIRestoration(publication.profile)&&!readers&&
    opened.uid===gateway.metadata.uid&&opened.proof?.deploymentUID===gateway.metadata.uid&&
    opened.proof.specSHA256===fingerprint(gateway.spec)&&fingerprint(opened.spec)===fingerprint(gateway.spec)&&
    opened.replicas===gateway.spec.replicas&&opened.replicas===opened.proof.replicas&&Number.isSafeInteger(opened.replicas)&&opened.replicas>=1&&opened.replicas<=8,
    'COMPONENT_MIGRATION_API_RESTORATION_INVALID');
  else requireValue(gateway.spec.replicas===0 ||
    (isPersonalIntegrationsMigrationProfile(publication.profile)?['ISOLATED_READERS_STARTING','ISOLATED_READERS_READY'].includes(readers?.state):
      profiles[publication.profile].introduced&&['ISOLATED_READERS_STARTING','ISOLATED_READERS_READY','RESTORED_READERS_READY'].includes(readers?.state))&&
    readers.sourceSHA===observed.sourceRevision&&readers.deploymentUID===gateway.metadata.uid&&
    fingerprint(readers.spec)===fingerprint(gateway.spec),'COMPONENT_MIGRATION_MAINTENANCE_REQUIRED');
  return {...validated,targetSHA256:scope.digest};
}

// Предыдущие env/volumes/sidecars остаются точными; только source/image пары
// изменяются между stopped template и возобновлением исходного числа реплик.
export function planComponentMigrationHandoff(publication, deployments, source, runtimeInputs, personalInputs) {
  const validated = componentMigrationPublication(publication,source,publication.profile);
  requireValue(!runtimeInputs||profiles[publication.profile].introduced&&runtimeInputs.sourceSHA===source.revision&&
    ['kodex.telegram-runtime-inputs/v1','kodex.telegram-runtime-inputs/v2'].includes(runtimeInputs.schema),'TELEGRAM_RUNTIME_INPUT_SCOPE_INVALID');
  requireValue(!personalInputs||isPersonalIntegrationsMigrationProfile(publication.profile)&&
    [legacyPersonalStagedInputsSchema,personalStagedInputsSchema].includes(personalInputs.schema)&&personalInputs.sourceSHA===source.revision&&
    personalInputs.issuerInputs?.sourceSHA===source.revision&&personalInputs.authority?.schema==='kodex.personal-integrations-authority-image/v1'&&
    personalInputs.authority.sourceSHA===source.revision&&sha(personalInputs.authority.publicationSHA256)&&sha(personalInputs.authority.nodeProofSHA256),
    'PERSONAL_INTEGRATIONS_STAGED_INPUTS_REJECTED');
  return {schema:'kodex.component-migration-handoff/v1',publicationSHA256:validated.digest,
    ...(personalInputs?{personalInputsSHA256:fingerprint(personalInputs)}:{}),
    ...(profiles[publication.profile].introduced?{introducedReadiness:telegramStagedPolicyProtocol}:{}),
    ...(runtimeInputs?{runtimeInputsSHA256:fingerprint(runtimeInputs)}:{}),
    components:componentMigrationHandoffNames(publication.profile).map(name => {
      const part=validated.components.find(entry=>entry.component===name);
      if(!part){
        const matches=deployments.filter(d=>d.kind==='Deployment'&&d.metadata.name===name&&d.metadata.namespace==='kodex-system');
        requireValue(matches.length===1,'COMPONENT_MIGRATION_HANDOFF_SCOPE_INVALID');
        const before=matches[0], spec=before.spec;
        const mains=spec?.template?.spec?.containers?.filter(c=>c.name===name);
        requireValue(uid(before.metadata.uid)&&/^\d+$/.test(before.metadata.resourceVersion??'')&&
          spec?.replicas===0&&!spec.paused&&before.status?.observedGeneration>=before.metadata.generation&&
          ['replicas','updatedReplicas','readyReplicas','availableReplicas'].every(k=>(before.status[k]??0)===0)&&
          mains?.length===1&&image(mains[0].image),'COMPONENT_MIGRATION_HANDOFF_HEALTH_REQUIRED');
        return {name,uid:before.metadata.uid,replicas:0,maintenance:true,maintenanceOnly:true,
          beforeSpec:structuredClone(spec),stoppedSpec:structuredClone(spec),stagedSpec:structuredClone(spec),resumedSpec:structuredClone(spec)};
      }
      const matches = deployments.filter(d => d.kind === 'Deployment' && d.metadata.name === part.component && d.metadata.namespace === 'kodex-system');
      requireValue(matches.length === 1,'COMPONENT_MIGRATION_HANDOFF_SCOPE_INVALID');
      const before = matches[0], count = before.spec?.replicas;
      const maintenance=publication.schema === componentMigrationCohortSchema && part.component === 'control-api-gateway';
      const introduced=profiles[publication.profile].introduced===part.component, proof=publication.introducedReceiver;
      requireValue(uid(before.metadata.uid) && /^\d+$/.test(before.metadata.resourceVersion ?? '') &&
        Number.isSafeInteger(count) && (maintenance||introduced ? count === 0 : count > 0 && count <= 8) && (part.component !== 'control-plane' || count === 3) && !before.spec.paused &&
        before.status?.observedGeneration >= before.metadata.generation &&
        ['replicas','updatedReplicas','readyReplicas','availableReplicas'].every(k => (before.status[k] ?? (maintenance||introduced?0:undefined)) === count), 'COMPONENT_MIGRATION_HANDOFF_HEALTH_REQUIRED');
      if(introduced)requireValue(before.metadata.uid===proof.deploymentUID&&fingerprint(before.spec)===proof.specSHA256,'TELEGRAM_INTRODUCTION_HANDOFF_CHANGED');
      const stopped = structuredClone(before.spec);stopped.replicas=0;
      let staged = structuredClone(stopped);
      const mains = staged.template.spec.containers.filter(c => c.name === part.component);
      requireValue(mains.length === 1 && mains[0].image === part.expectedImageRef,'COMPONENT_MIGRATION_HANDOFF_PREDECESSOR_INVALID');
      mains[0].image=part.imageRef;
      if(personalInputs&&part.component==='artifact-retention')staged=stageArtifactRetentionIssuerSpec(stopped,personalInputs.issuerInputs,part.imageRef,personalInputs.authority.imageRef,personalInputs.schema);
      if(personalInputs&&part.component==='control-plane'){
        requireValue(personalInputs.cpPolicy?.deploymentUID===before.metadata.uid,'PERSONAL_INTEGRATIONS_CP_POLICY_SCOPE_CHANGED');
        staged=stagePersonalIntegrationsCPPolicy(stagePersonalIntegrationsControlPlaneSpec(staged),personalInputs.cpPolicy);
      }
      if(personalInputs&&part.component==='integration-gateway'){
        const pod=staged.template.spec,grace=pod.terminationGracePeriodSeconds??30;
        requireValue(Number.isSafeInteger(grace)&&grace>=0,'PERSONAL_INTEGRATIONS_GATEWAY_SHUTDOWN_GRACE_INVALID');
        // Повторяет минимальный бюджет canonical lifecycle patch и сохраняет
        // больший ранее настроенный срок для положительного process join.
        pod.terminationGracePeriodSeconds=Math.max(grace,integrationGatewayShutdownGraceSeconds);
      }
      const annotations = introduced ? {} : (staged.template.metadata ??= {});
      const values = annotations.annotations ??= {};
      if(!introduced)delete values['kodex.dev/component-image-profile-sha256'];
      if(!introduced)Object.assign(values,{'kodex.dev/component-source-sha':source.revision,'kodex.dev/component-base-lock-sha256':publication.baseReleaseLockSHA256,
        'kodex.dev/component-upgrade-sha256':validated.digest});
      if(runtimeInputs&&['control-plane','egress-gateway'].includes(part.component))Object.assign(staged,telegramDeploymentInputs(staged,part.component,runtimeInputs.projection));
      const resumed=structuredClone(staged);resumed.replicas=introduced?proof.intendedReplicas:count;
      return {name:part.component,uid:before.metadata.uid,replicas:introduced?proof.intendedReplicas:count,...(maintenance?{maintenance:true}:{}),...(introduced?{introduced:true}:{}),beforeSpec:structuredClone(before.spec),stoppedSpec:stopped,stagedSpec:staged,resumedSpec:resumed};
    })};
}

// Общий namespace inventory сохраняет Deployment descendants даже при дрейфе labels.
// Чужой Pod из serving selector исключается только как подтверждённая завершённая
// repo-owned CLI Job; labels, terminal phase или имя Job по отдельности недостаточны.
export function componentServingInventory(list, name, deploymentUID, {workChatAuthorityRollout=false}={}) {
  requireValue(Array.isArray(list?.items) && [...names,'internal-rpc-authority-publisher','backup-controller'].includes(name), 'COMPONENT_MIGRATION_POD_INVENTORY_INVALID');
  const sets=list.items.filter(r => r.kind === 'ReplicaSet');
  const owners=new Set(sets.filter(r => r.metadata?.ownerReferences?.some(o =>
    o.kind === 'Deployment' && o.controller === true && o.uid === deploymentUID)).map(r => r.metadata.uid));
  const jobs=list.items.filter(r => r.kind === 'Job');
  const retainedJobPod = pod => {
    if (name !== 'control-plane' || !pod.metadata?.uid || pod.metadata.namespace !== 'kodex-system' ||
      !isProvenStoppedPod(pod) || ['NodeLost','Unknown'].includes(pod.status.reason) ||
      pod.status.conditions?.some(c => c.status === 'Unknown')) return false;
    const refs=(pod.metadata.ownerReferences ?? []).filter(o => o.controller === true);
    if (refs.length !== 1 || refs[0].kind !== 'Job' || !refs[0].uid) return false;
    const matches=jobs.filter(j => j.apiVersion === 'batch/v1' && j.metadata?.namespace === pod.metadata.namespace &&
      j.metadata.uid === refs[0].uid && j.metadata.name === refs[0].name);
    if (matches.length !== 1) return false;
    const job=matches[0], labels=job.metadata.labels ?? {}, spec=job.spec?.template?.spec, main=spec?.containers?.[0];
    const workChatMigration=workChatAuthorityRollout&&
      /^control-plane-(?:migrate-|migration-check-|check-notifications-)[a-z0-9]+(?:-[a-z0-9]+)*$/.test(job.metadata.name)&&
      ['up','check'].includes(main?.args?.[0]);
    const migration=labels['app.kubernetes.io/component'] === 'migration' &&
      (workChatMigration || job.metadata.name === 'control-plane-migrate' || /^control-plane-(?:migrate-|migration-check-)[0-9]{14}(?:-[a-z0-9-]+)?$/.test(job.metadata.name)) &&
      spec?.serviceAccountName === 'control-plane-migrator' && main?.name === 'migrate' &&
      main.args?.length === 1 && (['up','check'].includes(main.args[0]) ||
        main.args[0] === 'up-workspace-backup-compatible' && labels['kodex.dev/environment']==='staging' &&
        ['control-plane-migrate-20261028000100-backup','control-plane-migrate-20261028000100-backup-attempt2'].includes(job.metadata.name) &&
        sha(job.metadata.annotations?.['kodex.dev/cp-workspace-backup-migration-plan']) &&
        revision(job.spec.template.metadata?.annotations?.['kodex.dev/source-revision']) ||
        main.args[0] === 'up-github-repository-scope-backup-compatible' &&
        ['control-plane-migrate-20261114120000','control-plane-migrate-20261114120000-attempt2'].includes(job.metadata.name) ||
        ['up-sentry-observability','up-sentry-observability-backup-maintenance'].includes(main.args[0]) &&
        ['control-plane-migrate-20261114130000','control-plane-migrate-20261114130000-attempt2'].includes(job.metadata.name) ||
        ['up-telegram-notifications','up-telegram-notifications-backup-maintenance'].includes(main.args[0]) &&
        ['control-plane-migrate-20261114140000','control-plane-migrate-20261114140000-attempt2'].includes(job.metadata.name) ||
        ['up-personal-integrations','up-personal-integrations-backup-maintenance'].includes(main.args[0]) &&
        ['control-plane-migrate-20261114170000','control-plane-migrate-20261114170000-attempt2'].includes(job.metadata.name) ||
        main.args[0]===artifactGrantSchemaCommand&&job.metadata.name===artifactGrantSchemaJobName&&
        sha(job.metadata.annotations?.['kodex.dev/artifact-grant-schema-release']) ||
        main.args[0]===workflowFileProvenanceMigration.command&&job.metadata.name==='control-plane-migrate-'+workflowFileProvenanceMigration.after);
    const bootstrap=labels['app.kubernetes.io/component'] === 'broker-bootstrap' && job.metadata.name === 'control-plane-broker-bootstrap' &&
      spec?.serviceAccountName === 'control-plane-broker-bootstrap' && main?.name === 'bootstrap' &&
      Array.isArray(main.args) && main.args.length === 2 && main.args[0] === 'broker' && main.args[1] === 'bootstrap';
    return labels['app.kubernetes.io/name'] === name && labels['app.kubernetes.io/part-of'] === 'kodex' && (migration || bootstrap) &&
      pod.metadata.labels?.['app.kubernetes.io/name'] === name && pod.metadata.labels?.['app.kubernetes.io/component'] === labels['app.kubernetes.io/component'] &&
      !job.status?.active && !job.status?.terminating && job.status?.conditions?.filter(c => ['Complete','Failed'].includes(c.type) && c.status === 'True').length === 1 &&
      !job.status.conditions.some(c => c.status === 'Unknown') && spec.containers.length === 1 && image(main.image) &&
      main.command?.length === 1 && main.command[0] === '/usr/local/bin/control-plane-cli' && spec.restartPolicy === 'Never' && spec.automountServiceAccountToken === false &&
      pod.spec.serviceAccountName === spec.serviceAccountName && pod.spec.restartPolicy === spec.restartPolicy && pod.spec.automountServiceAccountToken === false &&
      !pod.spec.hostNetwork && !pod.spec.hostPID && !pod.spec.hostIPC &&
      ['containers','initContainers','ephemeralContainers'].every(field => {
        const expected=spec[field] ?? [], actual=pod.spec[field] ?? [];
        return actual.length === expected.length && expected.every((container,index) => actual[index] &&
          Object.keys(container).every(key => Object.hasOwn(actual[index],key) && fingerprint(actual[index][key]) === fingerprint(container[key])));
      });
  };
  const pods=list.items.filter(r => r.kind === 'Pod' && (r.metadata?.labels?.['app.kubernetes.io/name'] === name ||
    r.metadata?.ownerReferences?.some(o => o.kind === 'ReplicaSet' && o.controller === true && owners.has(o.uid))));
  requireValue(pods.every(p => !['NodeLost','Unknown'].includes(p.status?.reason) && p.status?.phase !== 'Unknown' &&
    !p.status?.conditions?.some(c => c.status === 'Unknown')), 'COMPONENT_MIGRATION_POD_STATE_UNKNOWN');
  return {items:[...sets,...pods.filter(p => !retainedJobPod(p))]};
}

// Spec и annotations соседних workloads не входят в namespace discovery.
// Полные Pod/Job читаются отдельно и связываются с UID/lineage первого snapshot.
const validName=value => typeof value === 'string' && /^[a-z0-9][a-z0-9.-]{0,252}$/.test(value);
const namespaceMetadataProjection='{range .items[*]}{.kind}{"\\t"}{.metadata.name}{"\\t"}{.metadata.uid}{"\\t"}' +
    '{.metadata.labels.app\\.kubernetes\\.io/name}{"\\t"}{.metadata.namespace}{"\\t"}{.metadata.ownerReferences}';
function readComponentNamespaceMetadata(kube,withVersion=false){
  const projection=namespaceMetadataProjection+(withVersion?'{"\\t"}{.metadata.resourceVersion}':'')+'{"\\n"}{end}';
  const text=kube(['-n','kodex-system','get','replicasets,pods,jobs','-o','jsonpath='+projection]);
  requireValue(Buffer.byteLength(text) < 1 << 20, 'COMPONENT_MIGRATION_METADATA_BOUND_EXCEEDED');
  const lines=text.split('\n').filter(line => line !== '');
  requireValue(lines.length <= 4096, 'COMPONENT_MIGRATION_METADATA_BOUND_EXCEEDED');
  const items=lines.map(line => {
    const fields=line.split('\t'), [kind,resourceName,resourceUID,app,namespace,owners,resourceVersion]=fields;
    requireValue(fields.length === (withVersion ? 7 : 6) && ['Pod','ReplicaSet','Job'].includes(kind) && namespace === 'kodex-system' &&
      (!withVersion || typeof resourceVersion === 'string' && /^[0-9]+$/.test(resourceVersion)) && validName(resourceName) && resourceUID && !/\s/.test(resourceUID), 'COMPONENT_MIGRATION_METADATA_INVALID');
    const ownerReferences=owners ? JSON.parse(owners) : [];
    requireValue(Array.isArray(ownerReferences), 'COMPONENT_MIGRATION_METADATA_INVALID');
    return {kind,metadata:{name:resourceName,uid:resourceUID,namespace,labels:{'app.kubernetes.io/name':app},ownerReferences,...(withVersion?{resourceVersion}:{})}};
  });
  requireValue(new Set(items.map(r => r.kind+'/'+r.metadata.name)).size === items.length, 'COMPONENT_MIGRATION_METADATA_INVALID');
  return items;
}

export function scopeComponentNamespaceMetadata(items,name,deploymentUID){
  const sets=items.filter(r => r.kind === 'ReplicaSet' && r.metadata.ownerReferences.some(o =>
    o.kind === 'Deployment' && o.controller === true && o.uid === deploymentUID));
  const owners=new Set(sets.map(r => r.metadata.uid));
  const pods=items.filter(r => r.kind === 'Pod' && (r.metadata.labels['app.kubernetes.io/name'] === name ||
    r.metadata.ownerReferences.some(o => o.kind === 'ReplicaSet' && o.controller === true && owners.has(o.uid))));
  const jobs=new Set(pods.flatMap(p => p.metadata.ownerReferences.filter(o => o.kind === 'Job' && o.controller === true).map(o => o.name)));
  return [...sets,...pods,...items.filter(r => r.kind === 'Job' && jobs.has(r.metadata.name))]
    .sort((a,b) => (a.kind+'/'+a.metadata.name).localeCompare(b.kind+'/'+b.metadata.name));
}

// Общая exact discovery проверка для прежнего kubectl reader и отдельного
// metadata-only adapter. Наличие metadata не заменяет полный Pod/Job read.
export function verifyComponentServingPodDiscovery(pin,pod,{scopeProof=false}={}){
  requireValue(pod?.kind === 'Pod' && pod.metadata?.namespace === pin.metadata.namespace && pod.metadata.name === pin.metadata.name &&
    pod.metadata.uid === pin.metadata.uid && (pod.metadata.labels?.['app.kubernetes.io/name'] ?? '') === pin.metadata.labels['app.kubernetes.io/name'] &&
    (!scopeProof || pod.metadata.resourceVersion === pin.metadata.resourceVersion) &&
    fingerprint(pod.metadata.ownerReferences ?? []) === fingerprint(pin.metadata.ownerReferences), 'COMPONENT_MIGRATION_POD_DISCOVERY_CHANGED');
  return pod;
}

export function verifyComponentServingJobDiscovery(pin,owner,job,{scopeProof=false}={}){
  requireValue(pin.metadata.uid === owner.uid, 'COMPONENT_MIGRATION_JOB_DISCOVERY_CHANGED');
  if(job)requireValue(job.kind === 'Job' && job.metadata?.name === owner.name && job.metadata.namespace === 'kodex-system' &&
    job.metadata.uid === owner.uid && (!scopeProof || job.metadata.resourceVersion === pin.metadata.resourceVersion), 'COMPONENT_MIGRATION_JOB_DISCOVERY_CHANGED');
  return job;
}

// Пакет читает только имена из подтверждённой области первого discovery.
// Шесть объектов с прежним лимитом 1 МиБ помещаются в буфер клиента 8 МиБ.
function readScopedComponentObjects(kube,pins) {
  const batchSize=6, objectLimit=1<<20, objects=new Map();
  for(let offset=0;offset<pins.length;offset+=batchSize) {
    const batch=pins.slice(offset,offset+batchSize);
    requireValue(batch.every(pin=>['Pod','Job'].includes(pin.kind)&&validName(pin.metadata.name)), 'COMPONENT_MIGRATION_METADATA_INVALID');
    const names=batch.map(pin=>`${pin.kind.toLowerCase()}/${pin.metadata.name}`);
    const expected=new Set(names);
    const text=kube(['-n','kodex-system','get',...names,'--ignore-not-found=true','-o','jsonpath={@}']);
    requireValue(Buffer.byteLength(text)<(batch.length+1)*objectLimit, 'COMPONENT_MIGRATION_OBJECT_BOUND_EXCEEDED');
    if(!text.trim())continue;
    const value=JSON.parse(text);
    const list=value?.apiVersion==='v1'&&value.kind==='List';
    requireValue(list?Array.isArray(value.items)&&!value.metadata?.continue&&!value.metadata?.remainingItemCount:batch.length===1,
      'COMPONENT_MIGRATION_METADATA_INVALID');
    for(const object of list?value.items:[value]) {
      requireValue(['Pod','Job'].includes(object?.kind)&&validName(object.metadata?.name), 'COMPONENT_MIGRATION_METADATA_INVALID');
      const key=`${object.kind.toLowerCase()}/${object.metadata.name}`;
      requireValue(expected.delete(key), 'COMPONENT_MIGRATION_METADATA_INVALID');
      requireValue(Buffer.byteLength(JSON.stringify(object))<objectLimit, 'COMPONENT_MIGRATION_OBJECT_BOUND_EXCEEDED');
      objects.set(key,object);
    }
  }
  return objects;
}

// Привязывает полные объекты к первому discovery и восстанавливает только нужных владельцев Job.
function verifiedComponentObjects(first,full,scopeProof) {
  const items=first.filter(r=>r.kind==='ReplicaSet'),jobs=new Map();
  for (const pin of first.filter(r => r.kind === 'Pod')) {
    const pod=full('pod',pin.metadata.name);
    verifyComponentServingPodDiscovery(pin,pod,{scopeProof});
    items.push(pod);
    for (const owner of pod.metadata.ownerReferences ?? []) if (owner.controller === true && owner.kind === 'Job' && !jobs.has(owner.name)) {
      const pin=first.find(r => r.kind === 'Job' && r.metadata.name === owner.name);
      if (!pin) {jobs.set(owner.name,undefined);continue;}
      verifyComponentServingJobDiscovery(pin,owner,undefined,{scopeProof});
      const job=full('job',owner.name);
      verifyComponentServingJobDiscovery(pin,owner,job,{scopeProof});
      jobs.set(owner.name,job);
    }
  }
  return [...items,...[...jobs.values()].filter(Boolean)];
}

export function readComponentServingInventory(kube,name,deploymentUID,{scopeProof=false,workChatAuthorityRollout=false,batchScopedReads=workChatAuthorityRollout}={}) {
  const metadata=()=>scopeComponentNamespaceMetadata(readComponentNamespaceMetadata(kube,scopeProof),name,deploymentUID);
  const first=metadata();
  const scopedObjects=batchScopedReads?readScopedComponentObjects(kube,first.filter(r=>r.kind==='Pod'||r.kind==='Job')):undefined;
  const full=(kind,resourceName) => {
    requireValue(['pod','job'].includes(kind) && validName(resourceName), 'COMPONENT_MIGRATION_METADATA_INVALID');
    if(scopedObjects)return scopedObjects.get(`${kind}/${resourceName}`);
    const text=kube(['-n','kodex-system','get',kind,resourceName,'--ignore-not-found=true','-o','jsonpath={@}']);
    requireValue(Buffer.byteLength(text) < 1 << 20, 'COMPONENT_MIGRATION_OBJECT_BOUND_EXCEEDED');
    return text.trim() ? JSON.parse(text) : undefined;
  };
  const items=verifiedComponentObjects(first,full,scopeProof);
  requireValue(fingerprint(metadata()) === fingerprint(first), 'COMPONENT_MIGRATION_POD_DISCOVERY_CHANGED');
  const inventory=componentServingInventory({items},name,deploymentUID,{workChatAuthorityRollout});
  return scopeProof?{...inventory,scopeSHA256:fingerprint(first)}:inventory;
}

// Оба чтения восстановления Work Chat используют одну и ту же закрытую пару областей.
function verifyCombinedComponentServingScopes(scopes) {
  requireValue(Array.isArray(scopes)&&scopes.length===2&&new Set(scopes.map(scope=>scope?.name)).size===2&&
    scopes.every(scope=>scope&&['control-plane','control-api-gateway'].includes(scope.name)&&typeof scope.deploymentUID==='string'&&scope.deploymentUID&&
      (scope.workChatAuthorityRollout===undefined||scope.name==='control-plane'&&scope.workChatAuthorityRollout===true))&&
    scopes[0].deploymentUID!==scopes[1].deploymentUID, 'COMPONENT_MIGRATION_POD_INVENTORY_INVALID');
}

function readCombinedComponentServingMetadata(kube,scopes,scopeProof) {
  const items=readComponentNamespaceMetadata(kube,scopeProof);
  return scopes.map(scope=>scopeComponentNamespaceMetadata(items,scope.name,scope.deploymentUID));
}

// Восстановление Work Chat сверяет две области одним pre/post discovery.
// Полные объекты читаются только по дедуплицированному набору имён обеих областей.
export function readComponentServingInventories(kube,scopes,{scopeProof=false}={}) {
  verifyCombinedComponentServingScopes(scopes);
  requireValue(typeof scopeProof==='boolean', 'COMPONENT_MIGRATION_POD_INVENTORY_INVALID');
  const scoped=readCombinedComponentServingMetadata(kube,scopes,scopeProof);
  const pins=new Map(scoped.flat().filter(pin=>pin.kind==='Pod'||pin.kind==='Job').map(pin=>[`${pin.kind}/${pin.metadata.name}`,pin]));
  const objects=readScopedComponentObjects(kube,[...pins.values()]);
  const results=scoped.map(pins=>verifiedComponentObjects(pins,(kind,resourceName)=>objects.get(`${kind}/${resourceName}`),scopeProof));
  const second=readCombinedComponentServingMetadata(kube,scopes,scopeProof);
  return scopes.map((scope,index)=>{
    const {name,deploymentUID,workChatAuthorityRollout}=scope;
    const scopeSHA256=fingerprint(scoped[index]);
    requireValue(fingerprint(second[index])===scopeSHA256, 'COMPONENT_MIGRATION_POD_DISCOVERY_CHANGED');
    return {name,deploymentUID,inventory:componentServingInventory({items:results[index]},name,deploymentUID,{workChatAuthorityRollout}),
      ...(scopeProof?{scopeSHA256}:{})};
  });
}

// После ожидания owner receipt проверяет версии и область объектов, закреплённых полным inventory.
export function readCombinedComponentServingScope(kube,scopes) {
  verifyCombinedComponentServingScopes(scopes);
  const scoped=readCombinedComponentServingMetadata(kube,scopes,true);
  return scopes.map(({name,deploymentUID},index)=>({name,deploymentUID,scopeSHA256:fingerprint(scoped[index])}));
}

// Pending reader не получает READY, но его наблюдаемый Pod проверяется
// по тому же exact template, что и serving path.
export function componentPodMatchesTemplate(actual,p) {
  return Object.entries(actual.spec.template.spec).every(([key,value])=>Object.hasOwn(p.spec??{},key)&&fingerprint(p.spec[key])===fingerprint(value))&&
        // Kubernetes defaulting добавляет enableServiceLinks=true именно Pod,
        // а не PodTemplate. Явное значение template сравнивается выше без исключений.
        Object.keys(p.spec??{}).every(key=>Object.hasOwn(actual.spec.template.spec,key)||['nodeName','preemptionPolicy','priority','tolerations'].includes(key)||
          key==='enableServiceLinks'&&p.spec[key]===true);
}

// Проверяет полный состав запущенных readers/writers; counters Deployment
// недостаточны для допуска после обновления или открытия внешнего API.
export function componentServingReady(actual,pods,expectedReplicas) {
  return actual.status?.observedGeneration >= actual.metadata.generation && actual.spec.replicas === expectedReplicas &&
      ['replicas','updatedReplicas','readyReplicas','availableReplicas'].every(k => actual.status[k] === expectedReplicas) && Array.isArray(pods) && expectedReplicas > 0 && pods.length === expectedReplicas &&
      pods.every(p => !p.metadata.deletionTimestamp && p.status?.conditions?.some(c => c.type === 'Ready' && c.status === 'True') &&
        componentPodMatchesTemplate(actual,p)&&
        ['containers','initContainers','ephemeralContainers'].every(field => {
          const expected=actual.spec.template.spec[field] ?? [], observed=p.spec?.[field] ?? [];
          const statusField={containers:'containerStatuses',initContainers:'initContainerStatuses',ephemeralContainers:'ephemeralContainerStatuses'}[field];
          const statuses=p.status[statusField] ?? [];
          // Deployment template — полный согласованный состав. Admission/debug
          // не вправе незаметно добавить writer, заменить command/env или создать
          // второй status с тем же именем. Ephemeral writers не входят в профиль.
          return Array.isArray(expected) && Array.isArray(observed) && Array.isArray(statuses) &&
            (field !== 'ephemeralContainers' || expected.length === 0) &&
            fingerprint(observed) === fingerprint(expected) && statuses.length === expected.length &&
            expected.every(c => {
              const matches=statuses.filter(v => v.name === c.name), status=matches[0], digest=c.image?.split('@').at(-1);
              return image(c.image) && matches.length === 1 && typeof status.imageID === 'string' &&
                (status.imageID === digest || status.imageID === 'containerd://'+digest || status.imageID.endsWith('@'+digest)) &&
                (field === 'containers' || c.restartPolicy === 'Always' ? status.ready === true : status.state?.terminated?.exitCode === 0);
            });
        }));
}

// Journal принадлежит исходному migration protocol. Пара не получает ни собственного
// DDL/retry loop, ни права оживить прежний бинарник после успешного forward043.
// Сверяем весь уже обследованный cohort после финального owner readback
// двумя bounded списками. Identity, точный spec и readiness каждого активного
// Pod проверяются ещё раз, без повторного чтения terminal history по одному.
export function verifyPersonalReaderSnapshots(kube,snapshots){
  const load=(kind,expected)=>{
    const output=kube(['-n','kodex-system','get',kind,...expected.map(item=>item.metadata.name),'-o','json']);
    requireValue(Buffer.byteLength(output) < 8 << 20, 'COMPONENT_MIGRATION_OBJECT_BOUND_EXCEEDED');
    const list=JSON.parse(output);
    const items=list.items??[list];
    requireValue(items.length===expected.length&&new Set(items.map(item=>item.metadata?.name)).size===items.length,
      'PERSONAL_INTEGRATIONS_COHORT_READERS_CHANGED');
    return new Map(items.map(item=>[item.metadata.name,item]));
  };
  const deployments=load('deployments',snapshots.map(state=>state.actual));
  const pods=load('pods',snapshots.flatMap(state=>state.pods));
  const namespaceMetadata=readComponentNamespaceMetadata(kube,true);
  for(const state of snapshots){
    const name=state.actual.metadata.name, d=deployments.get(name);
    requireValue(state.scopeSHA256===fingerprint(scopeComponentNamespaceMetadata(namespaceMetadata,name,state.actual.metadata.uid)),
      'PERSONAL_INTEGRATIONS_COHORT_READERS_CHANGED');
    requireValue(d?.kind==='Deployment'&&d.metadata?.uid===state.actual.metadata.uid&&d.metadata.namespace==='kodex-system'&&!d.metadata.deletionTimestamp&&
      fingerprint(d.metadata.annotations??{})===fingerprint(state.actual.metadata.annotations??{})&&
      fingerprint(d.metadata.labels??{})===fingerprint(state.actual.metadata.labels??{})&&
      fingerprint(d.spec)===fingerprint(state.actual.spec)&&d.status?.replicas===state.actual.status?.replicas&&
      d.status?.updatedReplicas===state.actual.status?.updatedReplicas&&d.metadata.generation===state.actual.metadata.generation,
      'PERSONAL_INTEGRATIONS_COHORT_READERS_CHANGED');
    const current=state.pods.map(before=>{
      const pod=pods.get(before.metadata.name);
      requireValue(pod?.kind==='Pod'&&pod.metadata?.uid===before.metadata.uid&&pod.metadata.namespace==='kodex-system'&&
        pod.metadata.resourceVersion===before.metadata.resourceVersion&&
        fingerprint(pod.metadata.ownerReferences)===fingerprint(before.metadata.ownerReferences)&&
        fingerprint(pod.metadata.labels)===fingerprint(before.metadata.labels),'PERSONAL_INTEGRATIONS_COHORT_READERS_CHANGED');
      return pod;
    });
    requireValue(componentServingReady(d,current,state.actual.spec.replicas),'PERSONAL_INTEGRATIONS_COHORT_READERS_NOT_READY');
  }
}

export function componentMigrationLifecycle({plan,kube,journal,readJob,observeCP,preconditionSQL,drainSQL,postgresIdentity,readOwnerSQL,validateInputs,activePods,wait,clock,readAuthorityDelivery,readAuthorityTerminal,readMaintenanceReaders,readPersonalAuthority,bindPersonalExecutor=()=>{},validateHandoff=async()=>{},prepareRuntimeInputs,readCPProjection,apiRestoration,effectiveHandoff,effectiveInputs,observabilityRepair,validateObservabilityRepair,egressRevisionRepair,validateEgressRevisionRepair,verifyReaderSnapshots}) {
  const namespace='kodex-system', names=componentMigrationHandoffNames(plan.imageEvidence.profile);
  const personal=isPersonalIntegrationsMigrationProfile(plan.imageEvidence.profile);
  const workers=names.filter(name=>name!=='control-plane');
  const originals=plan.componentHandoff.components.map(c => ({kind:'Deployment',metadata:{name:c.name,namespace,uid:c.uid,resourceVersion:'1',generation:1},
    spec:c.beforeSpec,status:{observedGeneration:1,replicas:c.beforeSpec.replicas,updatedReplicas:c.beforeSpec.replicas,readyReplicas:c.beforeSpec.replicas,availableReplicas:c.beforeSpec.replicas}}));
  requireValue(fingerprint(planComponentMigrationHandoff(plan.imageEvidence,originals,plan.source,plan.telegramInputs,plan.personalIntegrationsInputs)) === fingerprint(plan.componentHandoff), 'COMPONENT_MIGRATION_HANDOFF_PLAN_DRIFT');
  if(effectiveHandoff)requireValue(effectiveInputs&&fingerprint(planComponentMigrationHandoff(plan.imageEvidence,originals,plan.source,effectiveInputs))===fingerprint(effectiveHandoff),'TELEGRAM_PORT_REPAIR_HANDOFF_INVALID');
  const repairBound='TELEGRAM_OBSERVABILITY_REPAIR_BOUND',repairComplete='TELEGRAM_OBSERVABILITY_REPAIR_COMPLETE';
  const repairEvents=()=>journal.events.filter(e=>e.type===repairBound);
  requireValue(repairEvents().length<=1&&(!repairEvents().length||observabilityRepair&&
    repairEvents()[0].repairSHA256===observabilityRepair.sha256),'TELEGRAM_OBSERVABILITY_REPAIR_PIN_REQUIRED');
  const egressBound='TELEGRAM_EGRESS_REVISION_REPAIR_BOUND',egressComplete='TELEGRAM_EGRESS_REVISION_REPAIR_COMPLETE';
  const egressEvents=()=>journal.events.filter(e=>e.type===egressBound);
  requireValue(egressEvents().length<=1&&(!egressEvents().length||egressRevisionRepair&&
    egressEvents()[0].repairSHA256===egressRevisionRepair.sha256),'TELEGRAM_EGRESS_REVISION_REPAIR_PIN_REQUIRED');
  const part = name => {
    if(name==='egress-gateway'&&egressRevisionRepair&&journal.events.some(e=>e.type===egressComplete&&e.repairSHA256===egressRevisionRepair.sha256))return egressRevisionRepair.part;
    if(name==='interaction-gateway'&&observabilityRepair&&journal.events.some(e=>e.type===repairComplete&&e.repairSHA256===observabilityRepair.sha256))return observabilityRepair.part;
    return (effectiveHandoff??plan.componentHandoff).components.find(c=>c.name===name);
  };
  const observe = name => {
    const expected=part(name), actual=JSON.parse(kube(['-n',namespace,'get','deployment',name,'-o','json']));
    requireValue(actual.metadata.uid === expected.uid,'COMPONENT_MIGRATION_HANDOFF_UID_CHANGED');
    const stages=expected.maintenance?['stoppedSpec','stagedSpec']:expected.introduced?['stoppedSpec','stagedSpec','resumedSpec']:['beforeSpec','stoppedSpec','stagedSpec','resumedSpec'];
    let stage=stages.find(k => personalIntegrationsArtifactSpecMatches({profile:plan.imageEvidence.profile,name,
      beforeSpec:expected.beforeSpec,expectedSpec:expected[k],authorityImage:plan.personalIntegrationsInputs?.authority.imageRef},actual.spec));
    if(!stage&&personal&&name==='artifact-retention'){
      const repaired=personalArtifactGrantRepairSpec(plan,journal.events,actual)??personalArtifactSocketRepairSpec(plan,journal.events,actual);
      if(repaired&&fingerprint(repaired)===fingerprint(actual.spec))stage='resumedSpec';
    }
    const opened=apiRestoration&&name==='control-api-gateway';
    if(opened){requireValue(supportsRoutineAPIRestoration(plan.imageEvidence.profile)&&expected.maintenance===true&&apiRestoration.uid===expected.uid&&
      fingerprint(apiRestoration.spec)===fingerprint({...expected.stagedSpec,replicas:apiRestoration.replicas}),'COMPONENT_MIGRATION_API_RESTORATION_INVALID');
      if(fingerprint(apiRestoration.spec)===fingerprint(actual.spec))stage='apiOpenedSpec';
    }
    let readers;
    if(!stage&&name==='control-plane'&&profiles[plan.imageEvidence.profile].introduced&&typeof readCPProjection==='function'){
      const admitted=readCPProjection();stage=['stagedSpec','resumedSpec'].find(key=>fingerprint(admitted[key])===fingerprint(actual.spec));
    }
    if(!stage&&expected.maintenance&&(personal||profiles[plan.imageEvidence.profile].introduced)&&typeof readMaintenanceReaders==='function'){
      readers=readMaintenanceReaders();
      const states=personal?['ISOLATED_READERS_STARTING','ISOLATED_READERS_READY']:['ISOLATED_READERS_STARTING','ISOLATED_READERS_READY','RESTORED_READERS_READY'];
      requireValue(states.includes(readers?.state)&&readers.sourceSHA===plan.source.revision&&readers.deploymentUID===expected.uid&&
        fingerprint(readers.spec)===fingerprint(actual.spec),personal?'PERSONAL_INTEGRATIONS_API_READERS_REQUIRED':'TELEGRAM_API_READERS_REQUIRED');
      stage=readers.state==='RESTORED_READERS_READY'?'restoredReadersSpec':'isolatedReadersSpec';
    }
    if(stage==='stoppedSpec'&&journal.events.some(e=>e.type==='PAIR_HANDOFF_INTENT'&&e.name===name&&
      (expected.introduced||expected.maintenanceOnly&&e.noEffect===true)))stage='stagedSpec';
    requireValue(stage,'COMPONENT_MIGRATION_HANDOFF_SPEC_CHANGED');
    const inventory=readComponentServingInventory(kube,name,expected.uid,{scopeProof:!!verifyReaderSnapshots});
    const pods=activePods(inventory,expected.uid);
    const joined=actual.status?.observedGeneration >= actual.metadata.generation && !(actual.status.replicas ?? 0) && pods.length === 0;
    const ready=componentServingReady(actual,pods,opened?apiRestoration.replicas:readers?actual.spec.replicas:expected.replicas);
    return {actual,stage,joined,ready,pods,scopeSHA256:inventory.scopeSHA256,...(readers?{readers}: {})};
  };
  const inspect = () => names.map(name => {
    const state=observe(name);
    journal.append({type:'PAIR_INSPECT',name,stage:state.stage,resourceVersion:state.actual.metadata.resourceVersion});
    return {name,stage:state.stage,joined:state.joined,ready:state.ready,...(part(name).maintenance?{maintenance:true}:{})};
  });
  const transition = async (name,stage,type,gate=()=>{}) => {
    requireValue(!apiRestoration,'COMPONENT_MIGRATION_API_RESTORATION_READ_ONLY');
    const state=observe(name), expected=part(name), wanted=name==='control-plane'&&profiles[plan.imageEvidence.profile].introduced&&stage==='resumedSpec'?readCPProjection().resumedSpec:expected[stage];
    const last=journal.events.findLastIndex(e => e.type === type && e.name === name);
    if (state.stage === stage) {
      requireValue(last >= 0,'COMPONENT_MIGRATION_UNOWNED_HANDOFF');return;
    }
    const previous=stage === 'stoppedSpec' ? 'beforeSpec' : stage === 'stagedSpec' ? 'stoppedSpec' : 'stagedSpec';
    requireValue(state.stage === previous,'COMPONENT_MIGRATION_HANDOFF_ORDER_INVALID');
    if (last >= 0) requireValue(journal.events.findLastIndex(e => e.type === 'PAIR_INSPECT' && e.name === name &&
      e.stage === state.stage && e.resourceVersion === state.actual.metadata.resourceVersion) > last,'COMPONENT_MIGRATION_UNKNOWN_INSPECT_REQUIRED');
    // Введённый receiver уже имеет новый exact image/spec. Его handoff —
    // durable принятие существующего dormant0; patch нарушил бы creator proof,
    // обязательный перед следующим107 CAS. Ни replicas, ни READY не меняются.
    if((expected.introduced||expected.maintenanceOnly)&&stage==='stagedSpec'&&fingerprint(wanted)===fingerprint(state.actual.spec)){
      requireValue(state.joined,'COMPONENT_MIGRATION_CONTROLLER_JOIN_REQUIRED');
      if(expected.maintenanceOnly)gate();
      journal.append({type,name,stage,resourceVersion:state.actual.metadata.resourceVersion,noEffect:true});return;
    }
    const patch=[{op:'test',path:'/metadata/uid',value:expected.uid},{op:'test',path:'/metadata/resourceVersion',value:state.actual.metadata.resourceVersion},
      {op:'test',path:'/spec',value:state.actual.spec},{op:'replace',path:'/spec',value:wanted}];
    withPrivatePatchFile(patch, path => {
      const args=['-n',namespace,'patch','deployment',name,'--type=json',`--patch-file=${path}`];
      kube([...args,'--dry-run=server']);
      gate();journal.append({type,name,stage,resourceVersion:state.actual.metadata.resourceVersion});
      try { kube(args); }
      catch(error) {journal.append({type:'UNKNOWN',step:type,name,code:error.message});throw error;}
    });
    // PATCH уже принят. Исчезновение Pod во время полного READ не повторяет
    // эффект: общий bounded wait заново читает inventory и сохраняет UID/spec guards.
    await wait(() => observe(name),s => s.stage === stage,'COMPONENT_MIGRATION_HANDOFF_UNCONFIRMED',clock);
  };
  const schemaReady = (resuming = false) => {
    readJob(true); // Полный terminal Job/Pod writer join перед schema postcondition.
    const result=readJob();
    requireValue(result.status === 'PASS' && result.schemaPostcondition === 'PASS','COMPONENT_MIGRATION_POSTCONDITION_REQUIRED');
    const extended=plan.imageEvidence.schema === componentMigrationCohortSchema;
    requireValue(!extended || typeof drainSQL === 'function' && sha(plan.componentDrainSQLSHA256),'COMPONENT_MIGRATION_DRAIN_SOURCE_REQUIRED');
    const sql=extended?drainSQL(plan.source):preconditionSQL(plan.source);
    requireValue(createHash('sha256').update(sql).digest('hex') === (extended?plan.componentDrainSQLSHA256:plan.preconditionSQLSHA256) &&
      fingerprint(postgresIdentity()) === fingerprint(plan.postgres),'MIGRATION_PRECONDITION_SOURCE_CHANGED');
    requireValue(typeof readOwnerSQL === 'function','COMPONENT_MIGRATION_DATABASE_READER_REQUIRED');
    const proof=readOwnerSQL(sql);
    requireValue(proof.database === 'control_plane' && proof.readOnly === 'on' && proof.gooseVersion === (result.servingSchema?.version??Number(plan.migrationVersion)) &&
      ['activeRuntimeRuns','activeRunNodes','activeSessionTurns','claimedRuntimeLeases','openBuilds','pendingAdmissions',
        'pendingPromotions','activeArchiveTasks','activeModelCatalogTasks','activeRenewalTasks'].every(k => proof[k] === 0), 'MIGRATION_OWNER_PRECONDITION_FAILED');
    // После подтверждённого запуска нового CP его обычный outbox loop снова
    // открывает claim sessions. Это не старый writer: exact staged image,
    // положительная readiness всех Pods и наш durable resume intent обязательны.
    // Handoff и первый resume по-прежнему требуют отсутствия любых claims.
    const resumedCP = resuming && extended ? observe('control-plane') : undefined;
    const currentClaims = resumedCP?.stage === 'resumedSpec' && resumedCP.ready &&
      journal.events.some(e => e.type === 'RESUME_INTENT' && e.name === 'control-plane');
    if(extended) requireValue(proof.profile === 'PORTABLE_COMPONENT_DRAIN_V1' &&
      Number.isSafeInteger(proof.oldClaimSessions) && proof.oldClaimSessions >= 0 &&
      (currentClaims || proof.oldClaimSessions === 0) &&
      ['activeRuntimeLeases','activeIntegrationInvocations','activeIntegrationConnectionTests','activePersonalCredentialTests',
        'activeRepositoryBundles','activeConfigurationSources','activeConfigurationWritebacks'].every(k=>proof[k]===0),'MIGRATION_OWNER_PRECONDITION_FAILED');
    if(profiles[plan.imageEvidence.profile].introduced)requireValue(proof.activeInteractionDeliveries===0,'MIGRATION_OWNER_PRECONDITION_FAILED');
    requireValue(fingerprint(postgresIdentity()) === fingerprint(plan.postgres),'MIGRATION_POSTGRES_IDENTITY_CHANGED');
    validateInputs();
  };
  const deliveryFresh=proof=>{const now=Date.now(),observed=Date.parse(proof?.observedAt);
    requireValue(Number.isFinite(observed)&&observed<=now+5000&&now-observed<=30000,'TELEGRAM_AUTHORITY_DELIVERY_REQUIRED');};
  const delivered=async()=>{
    const proof=await readAuthorityDelivery(),{deliverySHA256,...body}=proof??{};
    const observed=Date.parse(proof?.observedAt),now=Date.now(),target=plan.portableTarget;
    const readers=telegramAuthorityReadbackContract();
    requireValue(proof?.state==='PENDING_AUTHORITY'&&proof.policyRevision===107&&Object.entries(readers).every(([key,value])=>proof[key]===value)&&
      proof.sourceSHA===plan.source.revision&&proof.introducedReceiverSHA256===fingerprint(plan.imageEvidence.introducedReceiver)&&
      proof.clusterUID===target?.clusterUID&&proof.namespaceUID===target.namespaceUID&&proof.installationUID===target.installationUID&&
      proof.installationSHA256===target.installationSHA256&&sha(deliverySHA256)&&deliverySHA256===fingerprint(body)&&
      observed<=now+5000&&now-observed<=30000,'TELEGRAM_AUTHORITY_DELIVERY_REQUIRED');
    return proof;
  };
  // Поздний egress repair использует terminal reader завершённой ротации.
  // Допуск исходного DELIVER bootstrap при этом не расширяется.
  const retired=async()=>{
    requireValue(typeof readAuthorityTerminal==='function','TELEGRAM_EGRESS_TERMINAL_REQUIRED');
    const proof=await readAuthorityTerminal(),{terminalSHA256,...body}=proof??{},readers=telegramAuthorityReadbackContract();
    requireValue(proof?.policyRevision===107&&uid(proof.operationID)&&typeof plan.context==='string'&&typeof plan.kubeconfig==='string'&&Object.entries(readers).every(([key,value])=>proof[key]===value)&&
      Number.isSafeInteger(proof.actualReadbackCount)&&proof.actualReadbackCount>=readers.expectedReadbackCount&&proof.actualReadbackCount<=384&&
      Number.isSafeInteger(proof.registryRevision)&&proof.registryRevision>0&&Number.isSafeInteger(proof.snapshotRevision)&&proof.snapshotRevision>0&&
      ['policySHA256','registrySHA256','snapshotSHA256','planSHA256','freshPlanSHA256','targetSHA256'].every(key=>sha(proof[key]))&&
      proof.ownerScope?.sourceRevision===plan.source.revision&&proof.ownerScope.context===plan.context&&proof.ownerScope.kubeconfig===plan.kubeconfig&&
      proof.ownerScope.targetSHA256===(proof.authorityTargetSHA256??proof.targetSHA256)&&sha(terminalSHA256)&&terminalSHA256===fingerprint(body),
      'TELEGRAM_EGRESS_TERMINAL_REQUIRED');
    deliveryFresh(proof);return proof;
  };
  const personalReadersBound='PERSONAL_INTEGRATIONS_READERS_BOUND';
  const personalReaderVerified='PERSONAL_INTEGRATIONS_READER_AUTHORITY_VERIFIED';
  // Время добавляет durable journal. Оно не является частью owner binding.
  const personalEventBody=({at,...event})=>event;
  const personalProofFresh=proof=>{
    const observed=Date.parse(proof.observedAt),now=Date.now();
    requireValue(observed<=now+5000&&now-observed<=30000,'PERSONAL_INTEGRATIONS_AUTHORITY_READBACK_STALE');
  };
  const personalAuthority=async(purpose,api)=>{
    requireValue(typeof readPersonalAuthority==='function','PERSONAL_INTEGRATIONS_AUTHORITY_READER_REQUIRED');
    const terminal=purpose==='terminal',proof=await readPersonalAuthority(purpose,{plan,events:journal.events});
    const {deliverySHA256,terminalSHA256,...body}=proof??{},proofSHA256=terminal?terminalSHA256:deliverySHA256;
    const required=personalIntegrationsAuthorityReadbackContract(),target=plan.portableTarget;
    const after=terminal?'RETIRED':'PENDING_AUTHORITY';
    requireValue(proof?.state===after&&proof.policyRevision===110&&uid(proof.operationID)&&
      proof.sourceSHA===plan.source.revision&&proof.ownerScope?.context===plan.context&&proof.ownerScope.kubeconfig===plan.kubeconfig&&
      proof.targetSHA256===plan.personalIntegrationsPrerequisites?.owner107?.targetSHA256&&
      proof.ownerScope.targetSHA256===proof.targetSHA256&&proof.migrationTargetSHA256===fingerprint(target)&&
      proof.migrationPlanSHA256===fingerprint(plan)&&proof.apiTargetSHA256===plan.apiMaintenance?.apiTargetSHA256&&
      proof.trafficPlanSHA256===api.trafficPlanSHA256&&proof.serviceUID===api.serviceUID&&
      ['artifactRetention','controlPlane'].every((key,index)=>{
        const reader=part(['artifact-retention','control-plane'][index]);
        return proof[key]?.uid===reader.uid&&proof[key]?.stagedSpecSHA256===fingerprint(reader.stagedSpec);
      })&&Object.entries(required).every(([key,value])=>proof[key]===value)&&
      Number.isSafeInteger(proof.registryRevision)&&proof.registryRevision>0&&Number.isSafeInteger(proof.snapshotRevision)&&proof.snapshotRevision>0&&
      (!terminal||Number.isSafeInteger(proof.actualReadbackCount)&&proof.actualReadbackCount>=required.expectedReadbackCount&&proof.actualReadbackCount<=384)&&
      [proof.bindingSHA256,proof.policySHA256,proof.registrySHA256,proof.snapshotSHA256,proof.planSHA256,proof.freshPlanSHA256].every(sha)&&
      sha(proofSHA256)&&proofSHA256===fingerprint(body),'PERSONAL_INTEGRATIONS_AUTHORITY_READBACK_REJECTED');
    personalProofFresh(proof);
    const previous=journal.events.findLast(row=>row.type===personalReaderVerified);
    requireValue(!previous||proof.snapshotRevision>previous.snapshotRevision||
      proof.snapshotRevision===previous.snapshotRevision&&proof.snapshotSHA256===previous.snapshotSHA256,
      'PERSONAL_INTEGRATIONS_AUTHORITY_EPOCH_REGRESSED');
    const pins=Object.fromEntries(['bindingSHA256','operationID','policySHA256','registryRevision','registrySHA256','planSHA256',
      'targetSHA256','migrationPlanSHA256','apiTargetSHA256','trafficPlanSHA256','serviceUID'].map(key=>[key,proof[key]]));
    return {proof,proofSHA256,binding:{type:personalReadersBound,openPlanSHA256:api.openPlanSHA256,...pins}};
  };
  const personalAPI=allowPending=>{
    const api=observe('control-api-gateway');
    requireValue(api.stage==='isolatedReadersSpec'&&sha(api.readers?.openPlanSHA256)&&
      (api.readers.state==='ISOLATED_READERS_READY'&&api.ready||allowPending&&api.readers.state==='ISOLATED_READERS_STARTING'),
      'PERSONAL_INTEGRATIONS_API_READERS_REQUIRED');
    return api.readers;
  };
  const personalResumeIntent=name=>name==='control-plane'?'RESUME_INTENT':'PAIR_RESUME_INTENT';
  const personalStarted=(name,state,binding)=>state.stage==='resumedSpec'&&
    journal.events.some(e=>e.type===personalResumeIntent(name)&&e.name===name)&&
    journal.events.some(e=>e.type===personalReaderVerified&&e.name===name&&e.operationID===binding?.operationID);
  const personalHandoff=()=>{
    requireValue(journal.events.some(e=>e.type==='PAIR_HANDOFF_ACK'&&e.publicationSHA256===plan.componentHandoff.publicationSHA256),
      'COMPONENT_MIGRATION_HANDOFF_REQUIRED');
    readJob(true);
    const result=readJob();
    requireValue(result.status==='PASS'&&result.schemaPostcondition==='PASS','COMPONENT_MIGRATION_POSTCONDITION_REQUIRED');
    validateInputs();
  };
  const startPersonalReaders=async()=>{
    requireValue(typeof readPersonalAuthority==='function','PERSONAL_INTEGRATIONS_AUTHORITY_READER_REQUIRED');
    requireValue(!artifactGrantCatalogRequired(plan)||artifactGrantCatalogReceipt(plan,journal.events),
      'PERSONAL_ARTIFACT_GRANT_CATALOG_RECEIPT_REQUIRED');
    personalHandoff();
    const api=personalAPI(true),readerNames=names.filter(name=>!part(name).maintenance);
    const bindings=journal.events.filter(e=>e.type===personalReadersBound);
    requireValue(bindings.length<=1,'PERSONAL_INTEGRATIONS_AUTHORITY_BINDING_CHANGED');
    let binding=bindings.length?personalEventBody(bindings[0]):undefined;
    if(binding)requireValue(binding.openPlanSHA256===api.openPlanSHA256,'PERSONAL_INTEGRATIONS_API_READERS_SCOPE_CHANGED');
    const pending=readerNames.filter(name=>{
      const state=observe(name);
      if(personalStarted(name,state,binding))return false;
      requireValue(state.stage==='stagedSpec'&&state.joined,'COMPONENT_MIGRATION_UNOWNED_HANDOFF');
      return true;
    });
    if(!binding)schemaReady();
    for(const name of pending){
      const current=await personalAuthority('delivered',personalAPI(true));
      if(!binding){binding=current.binding;journal.append(binding);}
      requireValue(fingerprint(current.binding)===fingerprint(binding),'PERSONAL_INTEGRATIONS_AUTHORITY_BINDING_CHANGED');
      journal.append({type:personalReaderVerified,name,operationID:binding.operationID,deliverySHA256:current.proofSHA256,
        snapshotRevision:current.proof.snapshotRevision,snapshotSHA256:current.proof.snapshotSHA256});
      await transition(name,'resumedSpec',personalResumeIntent(name),()=>{
        requireValue(personalAPI(true).openPlanSHA256===binding.openPlanSHA256,'PERSONAL_INTEGRATIONS_API_READERS_SCOPE_CHANGED');
        personalProofFresh(current.proof);
        bindPersonalExecutor();
      });
    }
    personalAPI(true);
    return {status:'READERS_STARTED_PENDING_READINESS',schemaPostcondition:'PASS',pairReady:false,
      gatewayMaintenance:true,apiReadersIsolated:true,forwardOnly:true};
  };
  const joinPersonalReaders=async()=>{
    requireValue(typeof readPersonalAuthority==='function','PERSONAL_INTEGRATIONS_AUTHORITY_READER_REQUIRED');
    personalHandoff();
    const api=personalAPI(false),bindings=journal.events.filter(e=>e.type===personalReadersBound);
    requireValue(bindings.length===1,'PERSONAL_INTEGRATIONS_AUTHORITY_BINDING_CHANGED');
    const binding=personalEventBody(bindings[0]);
    const readerNames=names.filter(name=>!part(name).maintenance);
    const readyReader=name=>{
      const state=observe(name);
      requireValue(personalStarted(name,state,binding)&&state.ready,'PERSONAL_INTEGRATIONS_COHORT_READERS_NOT_READY');
      return state;
    };
    const snapshots=readerNames.map(readyReader);
    const terminal=await personalAuthority('terminal',api);
    requireValue(fingerprint(terminal.binding)===fingerprint(binding),'PERSONAL_INTEGRATIONS_AUTHORITY_BINDING_CHANGED');
    if(verifyReaderSnapshots){
      verifyReaderSnapshots(snapshots);
      // Этот reader повторно проверяет Service, exact OPEN и весь serving
      // inventory CAG. Второй обход тех же Pod через observe не требуется.
      requireValue(fingerprint(readMaintenanceReaders())===fingerprint(api),'PERSONAL_INTEGRATIONS_AUTHORITY_BINDING_CHANGED');
    }else{
      requireValue(personalAPI(false).openPlanSHA256===api.openPlanSHA256,'PERSONAL_INTEGRATIONS_AUTHORITY_BINDING_CHANGED');
      readerNames.forEach(readyReader);
    }
    personalProofFresh(terminal.proof);
    const accepted={type:'PERSONAL_INTEGRATIONS_TERMINAL_ACCEPTED',operationID:binding.operationID,bindingSHA256:binding.bindingSHA256,
      snapshotRevision:terminal.proof.snapshotRevision,snapshotSHA256:terminal.proof.snapshotSHA256};
    const previous=journal.events.filter(row=>row.type===accepted.type);
    requireValue(previous.length<=1&&(!previous.length||fingerprint(personalEventBody(previous[0]))===fingerprint(accepted)),
      'PERSONAL_INTEGRATIONS_AUTHORITY_BINDING_CHANGED');
    if(!previous.length){bindPersonalExecutor();personalProofFresh(terminal.proof);journal.append(accepted);}
    for(const name of readerNames){
      const type=name==='control-plane'?'RESUME_ACK':'PAIR_RESUME_ACK';
      if(!journal.events.some(e=>e.type===type&&e.name===name))journal.append({type,name});
    }
    return {status:'RESUMED',cpStage:'UPGRADED',schemaPostcondition:'PASS',pairReady:true,
      gatewayMaintenance:true,apiReadersIsolated:true,authorityOperationID:binding.operationID,
      authorityTerminalSHA256:terminal.proofSHA256,forwardOnly:true};
  };
  // Исправление уже принятого reader не создаёт новый install/authority intent.
  // Полный schema/owner drain и изоляция API обязательны также при повторном apply.
  const repairPreflight=(repairedName='interaction-gateway')=>{
    requireValue(profiles[plan.imageEvidence.profile].introduced==='interaction-gateway'&&!apiRestoration&&
      typeof readCPProjection==='function','TELEGRAM_OBSERVABILITY_REPAIR_SCOPE_INVALID');
    schemaReady(true);readCPProjection();
    requireValue(journal.events.some(e=>e.type==='PAIR_HANDOFF_ACK')&&journal.events.some(e=>
      e.type==='PAIR_ACTIVATE_INTENT'&&e.name==='interaction-gateway'),'COMPONENT_MIGRATION_UNOWNED_HANDOFF');
    for(const name of names.filter(n=>n!==repairedName)){
      const state=observe(name);
      requireValue(part(name).maintenance?state.stage==='isolatedReadersSpec':state.stage==='resumedSpec'&&
        journal.events.some(e=>e.type===(part(name).introduced?'PAIR_ACTIVATE_INTENT':name==='control-plane'?'RESUME_INTENT':'PAIR_RESUME_INTENT')&&e.name===name),
        'TELEGRAM_OBSERVABILITY_REPAIR_COHORT_INVALID');
    }
  };
  // Закрытые repair wrappers используют один stop/join/CAS/rejoin протокол.
  // Он не принимает caller patch и не ослабляет owner/schema/API preconditions.
  const repairComponent=async ({name,repair,validateRepair,prefix})=>{
    const bound=`${prefix}_REPAIR_BOUND`,complete=`${prefix}_REPAIR_COMPLETE`;
    requireValue(({
    'interaction-gateway':'TELEGRAM_OBSERVABILITY','egress-gateway':'TELEGRAM_EGRESS_REVISION'
    })[name]===prefix&&repair&&typeof validateRepair==='function',`${prefix}_REPAIR_PIN_REQUIRED`);
    repairPreflight(name);await validateRepair();
    if(name==='egress-gateway'){const proof=await retired();requireValue(observe('control-api-gateway').readers?.operationID===proof.operationID,'TELEGRAM_API_READERS_REQUIRED');}
    requireValue(!journal.events.some(e=>e.type===`${prefix}_PATCH_ACK_REJECTED`),`${prefix}_PATCH_ACK_REJECTED`);
    const original=(effectiveHandoff??plan.componentHandoff).components.find(c=>c.name===name),
      stages=[original.resumedSpec,{...original.resumedSpec,replicas:0},repair.part.stagedSpec,repair.part.resumedSpec],
      types=[`${prefix}_STOP_INTENT`,`${prefix}_RENDER_INTENT`,`${prefix}_RESUME_INTENT`];
    requireValue(stages.every(s=>s)&&stages[0].replicas>0&&stages[3].replicas===stages[0].replicas&&
      fingerprint(stages[1])!==fingerprint(stages[2]),`${prefix}_REPAIR_SOURCE_CHANGED`);
    const read=()=>{
      const actual=JSON.parse(kube(['-n',namespace,'get','deployment',name,'-o','json']));
      requireValue(actual.metadata?.uid===original.uid&&!actual.metadata.deletionTimestamp,'COMPONENT_MIGRATION_HANDOFF_UID_CHANGED');
      const index=stages.findIndex(spec=>fingerprint(spec)===fingerprint(actual.spec));
      requireValue(index>=0,'COMPONENT_MIGRATION_HANDOFF_SPEC_CHANGED');
      requireValue(index===0||types.slice(0,index).every(type=>journal.events.some(e=>e.type===type&&e.repairSHA256===repair.sha256)),
        'COMPONENT_MIGRATION_UNOWNED_HANDOFF');
      const pods=activePods(readComponentServingInventory(kube,name,original.uid),original.uid);
      return {actual,index,joined:actual.status?.observedGeneration>=actual.metadata.generation&&!(actual.status?.replicas??0)&&pods.length===0};
    };
    read();
    if(!journal.events.some(e=>e.type===bound))journal.append({type:bound,repairSHA256:repair.sha256,jobUID:repair.repair.jobUID,deploymentUID:original.uid});
    for(let next=1;next<stages.length;next++){
      let current=read();
      if(current.index>=next)continue;
      requireValue(current.index===next-1,`${prefix}_REPAIR_ORDER_INVALID`);
      if(next>1){current=await wait(read,s=>s.joined,`${prefix}_REPAIR_JOIN_REQUIRED`,clock);requireValue(current.index===next-1,`${prefix}_REPAIR_ORDER_INVALID`);}
      repairPreflight(name);await validateRepair();
      const type=types[next-1],patch=[{op:'test',path:'/metadata/uid',value:original.uid},
        {op:'test',path:'/metadata/resourceVersion',value:current.actual.metadata.resourceVersion},
        {op:'test',path:'/spec',value:current.actual.spec},{op:'replace',path:'/spec',value:stages[next]}];
      const args=path=>['-n',namespace,'patch','deployment',name,'--type=json',`--patch-file=${path}`,'-o','json'];
      withPrivatePatchFile(patch,path=>kube([...args(path),'--dry-run=server']));
      const proof=await (name==='egress-gateway'?retired():delivered());
      withPrivatePatchFile(patch,path=>{
        const api=observe('control-api-gateway');
        requireValue(api.stage==='isolatedReadersSpec'&&api.readers?.operationID===proof.operationID,'TELEGRAM_API_READERS_REQUIRED');
        deliveryFresh(proof);
        journal.append({type,repairSHA256:repair.sha256,resourceVersion:current.actual.metadata.resourceVersion,
          operationID:proof.operationID,...(name==='egress-gateway'?{terminalSHA256:proof.terminalSHA256}:{deliverySHA256:proof.deliverySHA256})});
        let raw,ack;
        try{raw=kube(args(path));}catch{journal.append({type:'UNKNOWN',step:type,repairSHA256:repair.sha256});throw Error(`${prefix}_PATCH_UNKNOWN`);}
        try{ack=JSON.parse(raw);}catch{ /* Успешный повреждённый ответ не становится потерянным ACK. */ }
        if(!(ack?.apiVersion==='apps/v1'&&ack.kind==='Deployment'&&ack.metadata?.name===name&&ack.metadata.namespace===namespace&&
          ack.metadata.uid===original.uid&&typeof ack.metadata.resourceVersion==='string'&&/^[1-9][0-9]*$/.test(ack.metadata.resourceVersion)&&!ack.metadata.deletionTimestamp&&
          ack.spec&&fingerprint(ack.spec)===fingerprint(stages[next]))){
          journal.append({type:`${prefix}_PATCH_ACK_REJECTED`,step:type,repairSHA256:repair.sha256});
          throw Error(`${prefix}_PATCH_ACK_REJECTED`);
        }
      });
      await wait(read,s=>s.index===next&&(next===3||s.joined),`${prefix}_REPAIR_JOIN_REQUIRED`,clock);
    }
    requireValue(read().index===3,`${prefix}_REPAIR_UNCONFIRMED`);
    if(!journal.events.some(e=>e.type===complete))journal.append({type:complete,repairSHA256:repair.sha256});
    return {status:'READERS_STARTED_PENDING_READINESS',repairSHA256:repair.sha256,pairReady:false,apiReadersIsolated:true};
  };
  return {
    inspect,
    requireStagedArtifactCatalog(checkSchema=false){
      requireValue(artifactGrantCatalogRequired(plan)&&names.every(name=>{
        const state=observe(name);
        return state.stage==='stagedSpec'&&state.joined&&!state.ready;
      }),
        'PERSONAL_ARTIFACT_GRANT_CATALOG_STAGED_JOIN_REQUIRED');
      if(checkSchema)schemaReady();
    },
    prepareObservabilityRepair(){
      repairPreflight();
      requireValue(!repairEvents().length&&!observabilityRepair,'TELEGRAM_OBSERVABILITY_REPAIR_ALREADY_BOUND');
      const state=observe('interaction-gateway');
      requireValue(state.stage==='resumedSpec','TELEGRAM_OBSERVABILITY_REPAIR_SOURCE_CHANGED');
      return state.actual;
    },
    async repairObservability(){
      return repairComponent({name:'interaction-gateway',repair:observabilityRepair,validateRepair:validateObservabilityRepair,prefix:'TELEGRAM_OBSERVABILITY'});
    },
    async prepareEgressRevisionRepair(){
      repairPreflight('egress-gateway');
      const proof=await retired(),api=observe('control-api-gateway');
      requireValue(api.stage==='isolatedReadersSpec'&&api.readers?.operationID===proof.operationID,'TELEGRAM_API_READERS_REQUIRED');
      requireValue(!egressEvents().length&&!egressRevisionRepair,'TELEGRAM_EGRESS_REVISION_REPAIR_ALREADY_BOUND');
      const state=observe('egress-gateway');
      requireValue(state.stage==='resumedSpec','TELEGRAM_EGRESS_REVISION_REPAIR_SOURCE_CHANGED');
      return state.actual;
    },
    async repairEgressRevision(){
      return repairComponent({name:'egress-gateway',repair:egressRevisionRepair,validateRepair:validateEgressRevisionRepair,prefix:'TELEGRAM_EGRESS_REVISION'});
    },
    requireStopped() {
      for(const name of workers) {
        const state=observe(name);
        requireValue(state.stage === 'stoppedSpec' && state.joined && journal.events.some(e => e.type === 'PAIR_STOP_ACK' && e.name === name),'COMPONENT_MIGRATION_CONTROLLER_JOIN_REQUIRED');
      }
    },
    async stopController() {
      requirePersonalIntegrationsDeliveryPrerequisite(plan.imageEvidence.profile,'stopController');
      for(const name of workers) {
        // Внешний API уже закрыт проверенным maintenance target. Его нулевые
        // replicas сохраняются; ACK подтверждает join, не выдуманный patch.
        if(!part(name).maintenance&&!part(name).introduced) await transition(name,'stoppedSpec','PAIR_STOP_INTENT');
        await wait(() => observe(name),s => s.stage === 'stoppedSpec' && s.joined,'COMPONENT_MIGRATION_CONTROLLER_STOP_TIMEOUT',clock);
        journal.append({type:'PAIR_STOP_ACK',name});
      }
    },
    async handoff() {
      requirePersonalIntegrationsDeliveryPrerequisite(plan.imageEvidence.profile,'handoff');
      schemaReady();
      const cp=observeCP();
      requireValue(['STOPPED','STAGED'].includes(cp.stage) && cp.joined && journal.events.some(e => e.type === 'STOP_ACK'),'MIGRATION_STOP_JOIN_REQUIRED');
      for(const name of workers)requireValue(observe(name).joined&&journal.events.some(e=>e.type==='PAIR_STOP_ACK'&&e.name===name),
        'COMPONENT_MIGRATION_CONTROLLER_JOIN_REQUIRED');
      if(personal){await validateHandoff();bindPersonalExecutor();}
      if(plan.telegramInputs){requireValue(typeof prepareRuntimeInputs==='function','TELEGRAM_RUNTIME_INPUT_PREPARATION_REQUIRED');prepareRuntimeInputs();}
      for(const name of workers){
        requireValue(observe(name).joined&&journal.events.some(e=>e.type==='PAIR_STOP_ACK'&&e.name===name),'COMPONENT_MIGRATION_CONTROLLER_JOIN_REQUIRED');
        await transition(name,'stagedSpec','PAIR_HANDOFF_INTENT');
      }
      const checkStopped=()=>{
        const state=observeCP();
        requireValue(['STOPPED','STAGED'].includes(state.stage)&&state.joined,'MIGRATION_STOP_JOIN_REQUIRED');
        validateInputs();
      };
      if(personal)ensurePersonalIntegrationsPolicyProjection(plan,journal,kube,checkStopped);
      await transition('control-plane','stagedSpec','PAIR_HANDOFF_INTENT',()=>{
        if(personal)readPersonalIntegrationsPolicyProjection(plan,journal.events,kube);
      });
      journal.append({type:'PAIR_HANDOFF_ACK',publicationSHA256:plan.componentHandoff.publicationSHA256});
      return {status:'STAGED',schemaPostcondition:'PASS',cpStage:observeCP().stage,forwardOnly:true};
    },
    // Authority promotion требует readback каждого обязательного reader. Запуск
    // всего exact cohort предшествует ожиданию readiness; Service остаётся
    // изолированным. STARTED не заменяет ACK готовности или terminal107.
    async startReaders() {
      if(personal)return startPersonalReaders();
      const introduced=profiles[plan.imageEvidence.profile].introduced;
      requireValue(introduced&&typeof readAuthorityDelivery==='function'&&typeof readCPProjection==='function',
        'TELEGRAM_AUTHORITY_DELIVERY_REQUIRED');
      schemaReady(true);readCPProjection();
      requireValue(journal.events.some(e=>e.type==='PAIR_HANDOFF_ACK'),'COMPONENT_MIGRATION_HANDOFF_REQUIRED');
      const api=observe('control-api-gateway');
      requireValue(api.stage==='isolatedReadersSpec'&&['ISOLATED_READERS_STARTING','ISOLATED_READERS_READY'].includes(api.readers?.state),
        'TELEGRAM_API_READERS_REQUIRED');
      for(const name of names.filter(name=>!part(name).maintenance)){
        const state=observe(name),type=part(name).introduced?'PAIR_ACTIVATE_INTENT':name==='control-plane'?'RESUME_INTENT':'PAIR_RESUME_INTENT';
        requireValue(state.stage==='stagedSpec'&&state.joined||state.stage==='resumedSpec'&&
          journal.events.some(e=>e.type===type&&e.name===name),'COMPONENT_MIGRATION_UNOWNED_HANDOFF');
      }
      const proof=await delivered();
      requireValue(api.readers.operationID===proof.operationID,'TELEGRAM_API_READERS_REQUIRED');
      journal.append({type:'TELEGRAM_READERS_BOOTSTRAP_VERIFIED',operationID:proof.operationID,deliverySHA256:proof.deliverySHA256});
      for(const name of names.filter(name=>!part(name).maintenance)){
        const current=observe(name),type=part(name).introduced?'PAIR_ACTIVATE_INTENT':name==='control-plane'?'RESUME_INTENT':'PAIR_RESUME_INTENT';
        requireValue(current.stage==='stagedSpec'&&current.joined||current.stage==='resumedSpec'&&
          journal.events.some(e=>e.type===type&&e.name===name),'COMPONENT_MIGRATION_UNOWNED_HANDOFF');
        if(current.stage==='resumedSpec')continue;
        // Медленный rejoin предыдущего reader не расходует допуск следующего
        // writer. Обновляется реальный owner read, а не timestamp старого proof.
        const currentProof=await delivered();
        requireValue(['operationID','registryRevision','registrySHA256','snapshotRevision','snapshotSHA256','deliveredAt'].every(
          key=>currentProof[key]===proof[key]),'TELEGRAM_API_READERS_REQUIRED');
        journal.append({type:'TELEGRAM_READER_AUTHORITY_VERIFIED',name,
          operationID:currentProof.operationID,deliverySHA256:currentProof.deliverySHA256});
        if(part(name).introduced)journal.append({type:'TELEGRAM_AUTHORITY_DELIVERY_VERIFIED',
          operationID:currentProof.operationID,deliverySHA256:currentProof.deliverySHA256,snapshotRevision:currentProof.snapshotRevision});
        if(name==='control-plane')journal.append({type:'TELEGRAM_CP_AUTHORITY_VERIFIED',
          operationID:currentProof.operationID,deliverySHA256:currentProof.deliverySHA256});
        await transition(name,'resumedSpec',type,()=>{
          const currentAPI=observe('control-api-gateway');
          requireValue(currentAPI.stage==='isolatedReadersSpec'&&currentAPI.readers?.operationID===currentProof.operationID,
            'TELEGRAM_API_READERS_REQUIRED');
          deliveryFresh(currentProof);
        });
      }
      requireValue(observe('control-api-gateway').stage==='isolatedReadersSpec','TELEGRAM_API_READERS_REQUIRED');
      return {status:'READERS_STARTED_PENDING_READINESS',schemaPostcondition:'PASS',pairReady:false,
        gatewayMaintenance:true,apiReadersIsolated:true,forwardOnly:true};
    },
    // Новый receiver запускается отдельно от schema resume. Свежий callback
    // принадлежит closed owner reader, а не caller boolean/переданному payload.
    async activateIntroduced() {
      const introduced=profiles[plan.imageEvidence.profile].introduced;
      requireValue(introduced&&typeof readAuthorityDelivery==='function','TELEGRAM_AUTHORITY_DELIVERY_REQUIRED');
      schemaReady(true);requireValue(journal.events.some(e=>e.type==='PAIR_HANDOFF_ACK'),'COMPONENT_MIGRATION_HANDOFF_REQUIRED');
      let apiReaders;
      for(const name of names.filter(name=>name!==introduced)){
        const state=observe(name);
        if(name==='control-api-gateway')apiReaders=state;
        requireValue(part(name).maintenance?state.stage==='isolatedReadersSpec'&&state.ready:state.stage==='resumedSpec'&&state.ready,
          'TELEGRAM_COHORT_READERS_REQUIRED');
      }
      const current=observe(introduced);
      if(current.stage==='stagedSpec'){
        requireValue(current.joined,'COMPONENT_MIGRATION_CONTROLLER_JOIN_REQUIRED');
        const proof=await delivered(),{deliverySHA256}=proof;
        requireValue(apiReaders.stage==='isolatedReadersSpec'&&apiReaders.ready&&apiReaders.readers.operationID===proof.operationID,'TELEGRAM_API_READERS_REQUIRED');
        journal.append({type:'TELEGRAM_AUTHORITY_DELIVERY_VERIFIED',operationID:proof.operationID,deliverySHA256,snapshotRevision:proof.snapshotRevision});
        await transition(introduced,'resumedSpec','PAIR_ACTIVATE_INTENT',()=>deliveryFresh(proof));
      }else requireValue(current.stage==='resumedSpec'&&journal.events.some(e=>e.type==='PAIR_ACTIVATE_INTENT'&&e.name===introduced)&&
        journal.events.some(e=>e.type==='TELEGRAM_AUTHORITY_DELIVERY_VERIFIED'&&e.operationID===observe('control-api-gateway').readers?.operationID),
        'COMPONENT_MIGRATION_UNOWNED_HANDOFF');
      await wait(()=>observe(introduced),s=>s.stage==='resumedSpec'&&s.ready,'COMPONENT_MIGRATION_RESUME_TIMEOUT',clock);
      journal.append({type:'PAIR_ACTIVATE_ACK',name:introduced});
      return {status:'READERS_STARTED_PENDING_RETIRE',cpStage:'UPGRADED',schemaPostcondition:'PASS',pairReady:true,gatewayMaintenance:true,apiReadersIsolated:true,forwardOnly:true};
    },
    async resume() {
      if(personal)return joinPersonalReaders();
      requirePersonalIntegrationsDeliveryPrerequisite(plan.imageEvidence.profile,'resume');
      // После terminal107 и собственного RESTORED новые writers уже обслуживают
      // пользователей. Read/rejoin не требует остановки их обычной работы и
      // не выдаёт ни одного patch; все owned spec/Pod и schema proofs сохраняются.
      if(profiles[plan.imageEvidence.profile].introduced&&observe('control-api-gateway').stage==='restoredReadersSpec'){
        requireValue(journal.events.some(e=>e.type==='PAIR_HANDOFF_ACK')&&journal.events.some(e=>e.type==='RESUME_INTENT'&&e.name==='control-plane')&&
          journal.events.some(e=>e.type==='PAIR_ACTIVATE_INTENT'&&e.name===profiles[plan.imageEvidence.profile].introduced),
          'COMPONENT_MIGRATION_UNOWNED_HANDOFF');
        requireValue(names.every(name=>{const state=observe(name);return ['resumedSpec','restoredReadersSpec'].includes(state.stage)&&state.ready;}),
          'TELEGRAM_COHORT_READERS_REQUIRED');
        readJob(true);const result=readJob();requireValue(result.status==='PASS'&&result.schemaPostcondition==='PASS','COMPONENT_MIGRATION_POSTCONDITION_REQUIRED');
        validateInputs();return {status:'RESUMED',cpStage:'UPGRADED',schemaPostcondition:'PASS',pairReady:true,gatewayMaintenance:false,serviceRestored:true,forwardOnly:true};
      }
      schemaReady(true);requireValue(journal.events.some(e => e.type === 'PAIR_HANDOFF_ACK'),'COMPONENT_MIGRATION_HANDOFF_REQUIRED');
      let cpDelivery;
      if(profiles[plan.imageEvidence.profile].introduced){
        if(typeof readCPProjection!=='function'||!readCPProjection(false)){
          requireValue(names.every(name=>observe(name).stage==='stagedSpec'&&observe(name).joined),'TELEGRAM_CP_STAGE_JOIN_REQUIRED');
          return {status:'STAGED_PENDING_AUTHORITY',cpStage:'STAGED',schemaPostcondition:'PASS',pairReady:false,forwardOnly:true,projectionRequired:true,gatewayMaintenance:true};
        }
        const cp=observe('control-plane');
        if(cp.stage==='stagedSpec'){
          requireValue(typeof readAuthorityDelivery==='function','TELEGRAM_AUTHORITY_DELIVERY_REQUIRED');
          const proof=await delivered();cpDelivery=proof;
          journal.append({type:'TELEGRAM_CP_AUTHORITY_VERIFIED',operationID:proof.operationID,deliverySHA256:proof.deliverySHA256});
        }
      }
      for (const name of names) {
        if(part(name).maintenance||part(name).introduced) {
          const state=observe(name);
          if(part(name).introduced&&state.stage==='resumedSpec'){
            requireValue(state.ready&&journal.events.some(e=>e.type==='PAIR_ACTIVATE_INTENT'&&e.name===name),'COMPONENT_MIGRATION_UNOWNED_HANDOFF');continue;
          }
          if(part(name).maintenance&&['isolatedReadersSpec','restoredReadersSpec'].includes(state.stage)&&state.ready)continue;
          requireValue(state.stage === 'stagedSpec' && state.joined,'COMPONENT_MIGRATION_MAINTENANCE_JOIN_REQUIRED');
          continue;
        }
        await transition(name,'resumedSpec',name === 'control-plane' ? 'RESUME_INTENT' : 'PAIR_RESUME_INTENT',()=>{if(name==='control-plane'&&cpDelivery)deliveryFresh(cpDelivery);});
        await wait(() => observe(name),s => s.stage === 'resumedSpec' && s.ready,'COMPONENT_MIGRATION_RESUME_TIMEOUT',clock);
        journal.append({type:name === 'control-plane' ? 'RESUME_ACK' : 'PAIR_RESUME_ACK',name});
      }
      const restored=profiles[plan.imageEvidence.profile].introduced&&observe('control-api-gateway').stage==='restoredReadersSpec';
      const pending=names.some(name=>part(name).introduced)&&!restored;
      if(restored)requireValue(names.every(name=>['resumedSpec','restoredReadersSpec'].includes(observe(name).stage)&&observe(name).ready),'TELEGRAM_COHORT_READERS_REQUIRED');
      return {status:pending?'PENDING_AUTHORITY':'RESUMED',cpStage:'UPGRADED',schemaPostcondition:'PASS',pairReady:!pending,forwardOnly:true,
        ...(names.some(name=>part(name).maintenance)?{gatewayMaintenance:!restored,...(restored?{serviceRestored:true}:{})}:{})};
    },
  };
}
