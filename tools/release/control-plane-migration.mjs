#!/usr/bin/env node
import {portableKubeconfig,inspectionOrigin} from './portable-kubernetes-transport.mjs';
import {isWorkflowFileProvenanceMigrationProfile} from './workflow-file-provenance-migration-contract.mjs';
import {personalMigrationRetryJob} from './personal-integrations-migration-recovery.mjs';
import {isPersonalIntegrationsMigrationProfile,requirePersonalIntegrationsDeliveryPrerequisite} from './personal-integrations-migration-contract.mjs';
import {telegramPortRepairCodes} from './telegram-port-repair.mjs';
import { isComponentMigrationProfile } from './portable-component-migration.mjs';
import { execFileSync } from 'node:child_process';
import { createHash, randomUUID } from 'node:crypto';
import { lstatSync, readFileSync, realpathSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { fingerprint } from './scoped-release.mjs';
import {backupMigrationProfile,requiresBackupMaintenance} from './backup-migration-registry.mjs';
import { inspectSource, planSourceChange } from './application-source.mjs';
import { privateJournal } from '../dev/role-image-acceptance.mjs';
import { planImmutableControlPlaneMigration, immutableMigrationExecution, runImmutableControlPlaneMigration, immutableMigrationProfile, isImmutableMigrationProfile } from './control-plane-immutable-migration.mjs';
const ensure = (ok, code) => { if (!ok) throw new Error(code); };
const namespace = 'kodex-system';
const profiles = {
  legacy: { version: '20260908000300', file: '20260908000300_email_legacy_package_admission.sql', annotation: 'kodex.dev/cp-migration-plan' },
  'mailbox-observation': { version: '20260908000500', file: '20260908000500_email_mailbox_observation_receipts.sql', annotation: 'kodex.dev/cp-mailbox-migration-plan' },
  'materialization-global': { version: '20260913000100', file: '20260913000100_runtime_materialization_global_identity.sql', annotation: 'kodex.dev/cp-materialization-migration-plan' },
  'default-runner-readiness': { version: '20260913000200', file: '20260913000200_issue_1548_default_runner_readiness.sql', annotation: 'kodex.dev/cp-default-runner-readiness-migration-plan' },
  'artifact-retention-trigger': { version: '20260913000300', file: '20260913000300_issue_1556_artifact_retention_trigger.sql', annotation: 'kodex.dev/cp-artifact-retention-trigger-migration-plan' },
  'runtime-profile-default': { version: '20260914000100', file: '20260914000100_issue_1625_runtime_profile_default.sql', annotation: 'kodex.dev/cp-runtime-profile-default-migration-plan' },
  'prompt-service-v3': { version: '20261010150000', file: '20261010150000_prompt_service_v3_continuation.sql', annotation: 'kodex.dev/cp-prompt-service-v3-migration-plan' },
  'provider-managed-renewal': { version: '20261014000100', file: '20261014000100_provider_credential_renewal.sql', annotation: 'kodex.dev/cp-provider-managed-renewal-migration-plan' },
  'provider-financial-observations': { version: '20261020000200', file: '20261020000200_provider_financial_catalog_floor.sql', annotation: 'kodex.dev/cp-provider-financial-migration-plan' },
  'artifact-antivirus-admission': { version: '20261016000100', file: '20261016000100_artifact_antivirus_receipts.sql', annotation: 'kodex.dev/cp-artifact-antivirus-migration-plan' },
  'project-purge-recovery': { version: '20261019000100', file: '20261019000100_project_purge_recovery.sql', annotation: 'kodex.dev/cp-project-purge-recovery-migration-plan' },
  'project-purge-indexed-graph': { version: '20261019000200', file: '20261019000200_project_purge_indexed_graph.sql', annotation: 'kodex.dev/cp-project-purge-indexed-graph-migration-plan' },
  'project-purge-audit-references': { version: '20261019000300', file: '20261019000300_project_purge_audit_references.sql', annotation: 'kodex.dev/cp-project-purge-audit-references-migration-plan' },
  'project-purge-deferred-graph': { version: '20261019000400', file: '20261019000400_project_purge_deferred_graph.sql', annotation: 'kodex.dev/cp-project-purge-deferred-graph-migration-plan' },
};
const profileFor = (name = 'legacy') => {
  if (isImmutableMigrationProfile(name)) return immutableMigrationProfile(name);
  ensure(Object.hasOwn(profiles,name),'MIGRATION_PROFILE_INVALID'); return profiles[name];
};
const fileDigest = (path) => createHash('sha256').update(readFileSync(path)).digest('hex');

// Узкая фаза только существующего CP migrator в disposable hot-reload профиле.
export function planControlPlaneMigration(before, source, inspect = inspectSource, id = randomUUID(), profile = 'legacy', imageEvidence) {
  const migrationVersion = profileFor(profile).version;
  if (isImmutableMigrationProfile(profile)) return planImmutableControlPlaneMigration(before, source, inspect, id, imageEvidence,1,profile);
  ensure(before?.kind === 'Job' && before.apiVersion === 'batch/v1' && before.metadata?.name === 'control-plane-migrate' && before.metadata.namespace === namespace && before.metadata.uid && before.metadata.resourceVersion && before.metadata.labels?.['app.kubernetes.io/part-of'] === 'kodex' && before.metadata.labels?.['kodex.dev/environment'] === 'staging' && before.metadata.labels?.['kodex.dev/local-profile'] === 'hot-reload', 'MIGRATOR_IDENTITY_INVALID');
  ensure(before.status?.succeeded === 1 && !before.status.active && before.status.conditions?.some((c) => c.type === 'Complete' && c.status === 'True'), 'PREVIOUS_MIGRATION_NOT_COMPLETE');
  const pod = before.spec.template.spec; const container = pod.containers?.[0];
  ensure(pod.serviceAccountName === 'control-plane-migrator' && pod.automountServiceAccountToken === false && pod.restartPolicy === 'Never' && pod.containers.length === 1 && container?.name === 'migrate' && JSON.stringify(container.command) === JSON.stringify(['/workspace/tools/dev/run-go-command.sh']) && JSON.stringify(container.args) === JSON.stringify(['services/internal/control-plane', './cmd/cli', 'up']) && container.securityContext?.readOnlyRootFilesystem === true && container.securityContext?.allowPrivilegeEscalation === false && /@sha256:[a-f0-9]{64}$/.test(container.image), 'MIGRATOR_COMMAND_INVALID');
  ensure(container.env?.find((e) => e.name === 'CONTROL_PLANE_POSTGRES_ADMIN_DSN_FILE')?.value === '/var/run/secrets/kodex/control-plane/postgres-migration/dsn' && pod.volumes?.find((v) => v.name === 'postgres-migration')?.secret?.secretName === 'control-plane-postgres-migration', 'MIGRATOR_CREDENTIAL_BOUNDARY_INVALID');
  const next = structuredClone(before.spec);
  planSourceChange(before, next, 0, source, inspect);
  delete next.selector; delete next.manualSelector;
  next.backoffLimit = 0; next.activeDeadlineSeconds = 300;
  next.ttlSecondsAfterFinished = 86400;
  next.template.metadata ??= {};
  next.template.metadata.labels = Object.fromEntries(Object.entries(next.template.metadata.labels ?? {}).filter(([key]) => !['controller-uid', 'job-name', 'batch.kubernetes.io/controller-uid', 'batch.kubernetes.io/job-name'].includes(key)));
  next.template.metadata.annotations = { ...(next.template.metadata.annotations ?? {}), 'kodex.dev/source-revision': source.revision };
  delete next.template.metadata.annotations['kodex.dev/source-content-sha256'];
  const job = { apiVersion: 'batch/v1', kind: 'Job', metadata: { name: `control-plane-migrate-${migrationVersion}`, namespace, labels: before.metadata.labels }, spec: next };
  return { version: 1, kind: 'CONTROL_PLANE_MIGRATION', id, source, ...(profile === 'legacy' ? {} : { profile }), migrationVersion, beforeUID: before.metadata.uid, beforeResourceVersion: before.metadata.resourceVersion, beforeSpecSHA256: fingerprint(before.spec), job };
}
function privateJSON(path) {
  path = resolve(path); const stat = lstatSync(path);
  ensure(realpathSync(path) === path && realpathSync(dirname(path)) === dirname(path) && (lstatSync(dirname(path)).mode & 0o077) === 0 && stat.isFile() && stat.nlink === 1 && (stat.mode & 0o077) === 0 && stat.size < (4 << 20), 'PRIVATE_INPUT_INVALID');
  return JSON.parse(readFileSync(path, 'utf8'));
}
function writePrivate(path, value) {
  path = resolve(path); ensure(realpathSync(dirname(path)) === dirname(path) && (lstatSync(dirname(path)).mode & 0o077) === 0, 'PRIVATE_DIRECTORY_REQUIRED');
  writeFileSync(path, `${JSON.stringify(value)}\n`, { flag: 'wx', mode: 0o600 });
}
function renderedBase(path) {
  path = resolve(path); const stat = lstatSync(path);
  ensure(realpathSync(path) === path && realpathSync(dirname(path)) === dirname(path) &&
    stat.isFile() && stat.nlink === 1 && (stat.mode & 0o077) === 0 && stat.size < (8 << 20),
  'PRIVATE_RENDER_INVALID');
  let raw;
  try {
    raw = execFileSync('yq', ['-o=json',
      'select(.kind == "Job" and .metadata.name == "control-plane-migrate")', path],
    { encoding:'utf8', timeout:10000, maxBuffer:4<<20, stdio:['ignore','pipe','pipe'] });
  } catch { throw new Error('PRIVATE_RENDER_INVALID'); }
  try { return JSON.parse(raw); } catch { throw new Error('PRIVATE_RENDER_INVALID'); }
}
function renderedPlanBase(job, anchor) {
  const before = structuredClone(job);
  before.metadata.uid = anchor.metadata.uid;
  before.metadata.resourceVersion = anchor.metadata.resourceVersion;
  before.status = { succeeded:1, conditions:[{type:'Complete',status:'True'}] };
  return before;
}
function normalizedMigrationPodSpec(value) {
  const pod = structuredClone(value);
  for (const container of [...(pod?.initContainers ?? []), ...(pod?.containers ?? [])]) {
    // Kubernetes omitempty: только empty array эквивалентен отсутствию mounts.
    if (Array.isArray(container.volumeMounts) && container.volumeMounts.length === 0) delete container.volumeMounts;
    if (container.terminationMessagePath === '/dev/termination-log') delete container.terminationMessagePath;
    if (container.terminationMessagePolicy === 'File') delete container.terminationMessagePolicy;
    if (container.imagePullPolicy === 'IfNotPresent') delete container.imagePullPolicy;
  }
  if (pod?.dnsPolicy === 'ClusterFirst') delete pod.dnsPolicy;
  if (pod?.schedulerName === 'default-scheduler') delete pod.schedulerName;
  if (pod?.terminationGracePeriodSeconds === 30) delete pod.terminationGracePeriodSeconds;
  if (pod?.serviceAccount === pod?.serviceAccountName) delete pod.serviceAccount;
  return pod;
}
export function migrationReadback(job, plan, logs, pods = [], operation = 'up', attempt = 1) {
  const { version: migrationVersion, annotation } = profileFor(plan.profile);
  ensure(['up','check'].includes(operation) && (operation === 'up' || (isImmutableMigrationProfile(plan.profile) && plan.version === 2)), 'MIGRATION_OPERATION_INVALID');
  ensure(attempt===1||attempt===2&&operation==='up'&&isPersonalIntegrationsMigrationProfile(plan.profile),'MIGRATION_ATTEMPT_INVALID');
  const expectedJob = operation === 'check' ? plan.checkJob : attempt===2?personalMigrationRetryJob(plan):plan.job;
  ensure(job?.metadata?.name === expectedJob.metadata.name && job.metadata.namespace === namespace && job.metadata.annotations?.[annotation] === fingerprint(plan) && job.metadata.uid, 'MIGRATION_JOB_SCOPE_MISMATCH');
  ensure(fingerprint(normalizedMigrationPodSpec(job.spec?.template?.spec)) === fingerprint(normalizedMigrationPodSpec(expectedJob.spec.template.spec)), 'MIGRATION_JOB_SPEC_CHANGED');
  const completed = job.status?.conditions?.some((c) => c.type === 'Complete' && c.status === 'True');
  const failed = job.status?.conditions?.some((c) => c.type === 'Failed' && c.status === 'True');
  ensure(!(completed && failed), 'MIGRATION_STATUS_INVALID');
  const executed = !isImmutableMigrationProfile(plan.profile) || immutableMigrationExecution(job, plan, pods, expectedJob);
  const backupReceipt=requiresBackupMaintenance(plan.profile)?backupMigrationProfile(plan.profile).receipt:undefined;
  const exact = executed && (operation === 'check' ? (logs ?? '').trim() === 'PostgreSQL connection check completed' :
    (backupReceipt ? (logs ?? '').trim().split('\n').includes(backupReceipt) : new RegExp(`(?:migrated database to version:|current version:)\\s*${migrationVersion}(?:\\s|$)`).test(logs ?? '')));
  return { status: completed ? exact ? 'PASS' : 'READBACK_UNCONFIRMED' : failed ? 'FAIL' : 'RUNNING', jobName: job.metadata.name, jobUID: job.metadata.uid, sourceRevision: plan.source.revision,
    ...(attempt===2?{attempt:2}:{}),...(operation === 'check' ? {operation} : {migrationVersion:completed && exact ? migrationVersion : undefined}) };
}
async function main() {
  const args = process.argv.slice(2); const phase = args.shift(); const options = {};
  while (args.length) { const key = args.shift(); ensure(/^--[a-z-]+$/.test(key ?? '') && args.length && !(key in options), 'ARGUMENT_INVALID'); options[key] = args.shift(); }
  const socketRepairPhases=['plan-artifact-socket-repair','apply-artifact-socket-repair'];
  const grantRepairPhases=['plan-artifact-grant-repair','apply-artifact-grant-repair'];
  const grantCatalogPhases=['plan-artifact-grant-catalog','apply-artifact-grant-catalog'];
  const artifactRepairPhases=[...socketRepairPhases,...grantRepairPhases,...grantCatalogPhases];
  const grantCatalog=grantCatalogPhases.includes(phase);
  const stagedCatalog=grantCatalog&&!options['--personal-executor-sha'];
  const grantRepair=grantRepairPhases.includes(phase);
  const artifactRepair=artifactRepairPhases.includes(phase);
  ensure([...artifactRepairPhases,'plan','apply','retry','inspect','stop','resume','abort','check','handoff','activate','start-readers','plan-observability-repair','apply-observability-repair','plan-egress-revision-repair','apply-egress-revision-repair'].includes(phase) && Object.keys(options).every((k) => ['--context','--kubeconfig','--source','--revision','--profile','--plan','--evidence','--evidence-read-only','--confirm','--base-render','--publication-plan','--publication-evidence','--predecessor-plan','--predecessor-evidence','--revalidate-postcondition-revision','--component-publication','--portable-target','--backup-maintenance-plan','--backup-maintenance-evidence','--authority-plan','--authority-evidence','--authority-status-plan','--authority-status-evidence','--api-open-plan','--api-open-evidence','--cp-projection-plan','--cp-projection-evidence','--api-restore-plan','--api-restore-evidence','--api-isolation-plan','--api-isolation-evidence','--api-close-plan','--api-close-evidence','--personal-prerequisites','--personal-executor-sha','--personal-artifact-socket-repair-sha','--personal-artifact-grant-repair-sha','--personal-artifact-grant-inputs','--artifact-grant-catalog-inputs','--artifact-grant-catalog-plan-sha','--artifact-grant-catalog-recovery-sha','--api-restoration-open-plan','--api-restoration-open-evidence','--api-restoration-source-sha','--telegram-port-repair-plan','--telegram-port-repair-executor-sha','--telegram-observability-repair-plan','--telegram-egress-revision-repair-plan','--telegram-egress-revision-candidate'].includes(k)) && options['--plan'], 'ARGUMENT_INVALID');
  const profile = options['--profile'] ?? 'legacy'; const { version: migrationVersion, annotation, file } = profileFor(profile);
  ensure(phase!=='abort'||isWorkflowFileProvenanceMigrationProfile(profile),'PHASE_ARGUMENT_INVALID');
  ensure(!options['--personal-executor-sha']||isPersonalIntegrationsMigrationProfile(profile)&&(artifactRepair||['inspect','handoff','start-readers','resume'].includes(phase))&&/^[a-f0-9]{40}$/.test(options['--personal-executor-sha']),'PHASE_ARGUMENT_INVALID');
  const approvedArtifactRepair=options['--personal-artifact-socket-repair-sha'];
  ensure(socketRepairPhases.includes(phase)?isPersonalIntegrationsMigrationProfile(profile)&&options['--personal-executor-sha']&&
    (phase==='apply-artifact-socket-repair'?/^[a-f0-9]{64}$/.test(approvedArtifactRepair??''):!approvedArtifactRepair):!approvedArtifactRepair,
    'PHASE_ARGUMENT_INVALID');
  const approvedGrantRepair=options['--personal-artifact-grant-repair-sha'];
  const grantInputs=options['--personal-artifact-grant-inputs'];
  ensure(grantRepair?isPersonalIntegrationsMigrationProfile(profile)&&options['--personal-executor-sha']&&grantInputs?.startsWith('/')&&
    (phase==='apply-artifact-grant-repair'?/^[a-f0-9]{64}$/.test(approvedGrantRepair??''):!approvedGrantRepair):
    !grantInputs&&!approvedGrantRepair,'PHASE_ARGUMENT_INVALID');
  const catalogInputs=options['--artifact-grant-catalog-inputs'];
  const approvedCatalog=options['--artifact-grant-catalog-plan-sha'];
  const recovery=options['--artifact-grant-catalog-recovery-sha'];
  ensure(recovery===undefined||phase==='apply-artifact-grant-catalog'&&/^[a-f0-9]{64}$/.test(recovery),'PHASE_ARGUMENT_INVALID');
  ensure(grantCatalog?profile==='personal-integrations-backup'&&(stagedCatalog?!catalogInputs:catalogInputs?.startsWith('/'))&&
    (phase==='apply-artifact-grant-catalog'?/^[a-f0-9]{64}$/.test(approvedCatalog??''):!approvedCatalog):
    !catalogInputs&&!approvedCatalog,'PHASE_ARGUMENT_INVALID');
  ensure(!options['--revalidate-postcondition-revision'] || (phase==='inspect' && profile==='repository-bundle' &&
    /^[a-f0-9]{40}$/.test(options['--revalidate-postcondition-revision'])), 'PHASE_ARGUMENT_INVALID');
  ensure(!['stop','resume','check'].includes(phase) || isImmutableMigrationProfile(profile), 'PHASE_ARGUMENT_INVALID');
  const migrationPath = `services/internal/control-plane/cmd/cli/migrations/${file}`;
  const context = options['--context']; ensure(/^[A-Za-z0-9_.:@/-]{1,160}$/.test(context ?? '') && (!/prod(?:uction)?/i.test(context) || isComponentMigrationProfile(profile)), 'STAGING_CONTEXT_REQUIRED');
  ensure(phase === 'plan' ? options['--source'] && options['--revision'] && !options['--confirm'] && !options['--evidence'] : !options['--source'] && !options['--revision'] && !options['--base-render'] && options['--evidence'] && options['--confirm'] === (['apply-artifact-grant-catalog','apply-artifact-grant-repair','apply-artifact-socket-repair','apply','retry','stop','resume','abort','check','handoff','activate','start-readers','apply-observability-repair','apply-egress-revision-repair'].includes(phase) ? 'APPLY-STAGING-CP-MIGRATION' : undefined), 'PHASE_ARGUMENT_INVALID');
  ensure(phase === 'plan' && isImmutableMigrationProfile(profile) ? !!options['--predecessor-plan'] === !!options['--predecessor-evidence'] :
    !options['--predecessor-plan'] && !options['--predecessor-evidence'], 'PHASE_ARGUMENT_INVALID');
  ensure(requiresBackupMaintenance(profile) && phase==='plan' ? options['--backup-maintenance-plan'] && options['--backup-maintenance-evidence'] : !options['--backup-maintenance-plan'] && !options['--backup-maintenance-evidence'],'PHASE_ARGUMENT_INVALID');
  const componentInput = options['--component-publication'] || options['--portable-target'];
  ensure(!componentInput || phase === 'plan' && isComponentMigrationProfile(profile) && options['--component-publication'] && options['--portable-target'], 'PHASE_ARGUMENT_INVALID');
  ensure(phase !== 'handoff' || isComponentMigrationProfile(profile),'PHASE_ARGUMENT_INVALID');
  ensure(!options['--api-close-plan']&&!options['--api-close-evidence']||phase==='plan'&&['personal-integrations','personal-integrations-backup'].includes(profile)&&options['--api-close-plan']&&options['--api-close-evidence'],'PHASE_ARGUMENT_INVALID');
  ensure(!options['--personal-prerequisites']||phase==='plan'&&['personal-integrations','personal-integrations-backup'].includes(profile),'PHASE_ARGUMENT_INVALID');
  ensure(phase!=='plan'||!['personal-integrations','personal-integrations-backup'].includes(profile)||options['--personal-prerequisites'],'PERSONAL_INTEGRATIONS_RELEASE_CONFIGURATION_REQUIRED');
  const telegramProfile=['telegram-notifications','telegram-notifications-backup'].includes(profile);
  const personalProfile=isPersonalIntegrationsMigrationProfile(profile);
  ensure(phase!=='retry'||personalProfile,'PHASE_ARGUMENT_INVALID');
  ensure(options['--evidence-read-only']===undefined||personalProfile&&phase==='inspect'&&options['--evidence-read-only']==='true','PHASE_ARGUMENT_INVALID');
  ensure(!options['--telegram-port-repair-plan']||telegramProfile&&['handoff','resume','inspect','activate','start-readers','plan-observability-repair','apply-observability-repair','plan-egress-revision-repair','apply-egress-revision-repair'].includes(phase),telegramPortRepairCodes.phaseRejected);
  ensure(!options['--telegram-port-repair-executor-sha']||options['--telegram-port-repair-plan']&&/^[a-f0-9]{40}$/.test(options['--telegram-port-repair-executor-sha']),'TELEGRAM_EXECUTOR_SOURCE_REJECTED');
  const observabilityRepairPhase=['plan-observability-repair','apply-observability-repair'].includes(phase);
  ensure(!observabilityRepairPhase||telegramProfile&&options['--telegram-observability-repair-plan'],'PHASE_ARGUMENT_INVALID');
  ensure(!options['--telegram-observability-repair-plan']||telegramProfile&&['plan-observability-repair','apply-observability-repair','plan-egress-revision-repair','apply-egress-revision-repair','inspect','resume','activate','start-readers'].includes(phase),'PHASE_ARGUMENT_INVALID');
  const egressRepairPhase=['plan-egress-revision-repair','apply-egress-revision-repair'].includes(phase);
  ensure(!egressRepairPhase||telegramProfile&&options['--telegram-egress-revision-repair-plan'],'PHASE_ARGUMENT_INVALID');
  ensure(!options['--telegram-egress-revision-repair-plan']||telegramProfile&&['plan-egress-revision-repair','apply-egress-revision-repair','inspect','resume','activate','start-readers'].includes(phase),'PHASE_ARGUMENT_INVALID');
  ensure(phase==='plan-egress-revision-repair'?!!options['--telegram-egress-revision-candidate']:!options['--telegram-egress-revision-candidate'],'PHASE_ARGUMENT_INVALID');
  const activationInputs=['--authority-plan','--authority-evidence','--authority-status-plan','--authority-status-evidence'];
  const activationProvided=activationInputs.some(key=>options[key]);
  const personalReaders=personalProfile&&(artifactRepair&&!stagedCatalog||['start-readers','resume'].includes(phase));
  const legacyActivation=['activate','start-readers','plan-observability-repair','apply-observability-repair','plan-egress-revision-repair','apply-egress-revision-repair'].includes(phase);
  ensure(personalReaders?activationInputs.every(key=>options[key]):
    (!legacyActivation&&!activationProvided)||telegramProfile&&['activate','inspect','resume','start-readers','plan-observability-repair','apply-observability-repair','plan-egress-revision-repair','apply-egress-revision-repair'].includes(phase)&&activationInputs.every(key=>options[key]),'PHASE_ARGUMENT_INVALID');
  for(const group of [['--api-open-plan','--api-open-evidence'],['--cp-projection-plan','--cp-projection-evidence'],['--api-restore-plan','--api-restore-evidence']]){
    const telegramInput=telegramProfile&&['activate','inspect','resume','start-readers','plan-observability-repair','apply-observability-repair','plan-egress-revision-repair','apply-egress-revision-repair'].includes(phase);
    const personalInput=personalProfile&&group[0]==='--api-open-plan'&&(artifactRepair&&!stagedCatalog||['inspect','resume','start-readers'].includes(phase));
    ensure(!group.some(key=>options[key])||(telegramInput||personalInput)&&group.every(key=>options[key]),'PHASE_ARGUMENT_INVALID');
  }
  ensure(personalReaders?options['--api-open-plan']&&options['--api-open-evidence']:
    !legacyActivation||options['--api-open-plan']&&options['--cp-projection-plan'],'PHASE_ARGUMENT_INVALID');

  ensure(isImmutableMigrationProfile(profile) && phase === 'plan'
    ? options['--base-render'] && (componentInput ? !options['--publication-plan'] && !options['--publication-evidence'] : options['--publication-plan'] && options['--publication-evidence'])
    : !options['--publication-plan'] && !options['--publication-evidence'], 'PHASE_ARGUMENT_INVALID');
  if(!artifactRepair) requirePersonalIntegrationsDeliveryPrerequisite(profile,phase);
  options['--kubeconfig'] = inspectionOrigin(phase, options, privateJSON);
  const transport = portableKubeconfig(options['--kubeconfig'], context);
  const kube = (argv, input) => { try { return execFileSync('kubectl', [...(transport ? ['--kubeconfig',transport] : []),'--context',context,'--request-timeout=30s',...argv], { input, encoding:'utf8', timeout:35000, maxBuffer:4<<20, stdio:['pipe','pipe','pipe'] }); } catch { throw new Error('KUBERNETES_OPERATION_UNKNOWN'); } };
  const get = (kind,name) => JSON.parse(kube(['-n',namespace,'get',kind,name,'-o','json']));
  const optional = (kind,name) => { const raw = kube(['-n',namespace,'get',kind,name,'--ignore-not-found=true','-o','json']); return raw.trim() ? JSON.parse(raw) : undefined; };
  const clusterUID = JSON.parse(kube(['get','namespace','kube-system','-o','json'])).metadata.uid;
  if (isImmutableMigrationProfile(profile)) return runImmutableControlPlaneMigration(phase, options, {
    kube, clusterUID, privateJSON, writePrivate, renderedBase, migrationReadback, normalizePodSpec:normalizedMigrationPodSpec,
  });
  const base = () => get('job','control-plane-migrate');
  if (phase === 'plan') {
    const liveBase = optional('job','control-plane-migrate');
    let before = liveBase, anchor;
    if (!before) {
      ensure(options['--base-render'], 'MIGRATION_BASE_RENDER_REQUIRED');
      anchor = get('deployment','control-plane');
      before = renderedPlanBase(renderedBase(options['--base-render']), anchor);
    }
    const plan = planControlPlaneMigration(before, { path: options['--source'], revision: options['--revision'] }, inspectSource, randomUUID(), profile);
    if (anchor) {
      plan.anchor = { kind:'Deployment', name:'control-plane', uid:anchor.metadata.uid,
        resourceVersion:anchor.metadata.resourceVersion, specSHA256:fingerprint(anchor.spec) };
      plan.baseRenderPath = resolve(options['--base-render']);
      plan.baseRenderSHA256 = fingerprint(renderedBase(plan.baseRenderPath));
    }
    plan.clusterUID = clusterUID; plan.context = context; plan.migrationFileSHA256 = fileDigest(`${plan.source.path}/${migrationPath}`);
    writePrivate(options['--plan'],plan); process.stdout.write(`${JSON.stringify({ status:'PLANNED', jobName:plan.job.metadata.name, sourceRevision:plan.source.revision, planSHA256:fingerprint(plan) })}\n`); return;
  }
  const plan = privateJSON(options['--plan']); ensure(plan.kind === 'CONTROL_PLANE_MIGRATION' && plan.clusterUID === clusterUID && plan.context === context && plan.migrationVersion === migrationVersion && (plan.profile ?? 'legacy') === profile, 'PLAN_SCOPE_MISMATCH');
  ensure(!plan.anchor || (plan.anchor.kind === 'Deployment' && plan.anchor.name === 'control-plane' &&
    typeof plan.anchor.uid === 'string' && plan.anchor.uid &&
    typeof plan.anchor.resourceVersion === 'string' && plan.anchor.resourceVersion &&
    /^[a-f0-9]{64}$/.test(plan.anchor.specSHA256 ?? '') &&
    typeof plan.baseRenderPath === 'string' && /^[a-f0-9]{64}$/.test(plan.baseRenderSHA256 ?? '')),
  'PLAN_SCOPE_MISMATCH');
  const journal = privateJournal(options['--evidence'], { version:1, kind:'CONTROL_PLANE_MIGRATION', planSHA256:fingerprint(plan) });
  try {
    const attempts = journal.events.filter((e) => e.type === 'CREATE_INTENT');
    const reservations = journal.events.filter((e) => e.type === 'RESERVE_INTENT');
    const optionalJob = () => optional('job',plan.job.metadata.name);
    const inspectReservation = (actual) => {
      ensure(actual.metadata.uid === plan.beforeUID && fingerprint(actual.spec) === plan.beforeSpecSHA256, 'MIGRATION_RESERVATION_SCOPE_CHANGED');
      const marker = actual.metadata.annotations?.[annotation];
      ensure(!marker || marker === fingerprint(plan), 'MIGRATION_RESERVATION_SCOPE_CHANGED');
      const existing = optionalJob();
      if (existing) migrationReadback(existing,plan,'');
      const result = {status:existing ? 'JOB_EXISTS_WITHOUT_CREATE_INTENT' : marker ? 'RESERVED_NOT_CREATED' : 'RESERVATION_NOT_APPLIED', beforeUID:actual.metadata.uid, resourceVersion:actual.metadata.resourceVersion, jobName:plan.job.metadata.name, ...(existing ? {jobUID:existing.metadata.uid} : {})};
      journal.append({type:'RESERVATION_READBACK',...result}); return result;
    };
    if (phase === 'inspect' && attempts.length === 0) {
      if (plan.anchor) { process.stdout.write(`${JSON.stringify({status:'CREATE_NOT_ATTEMPTED',jobName:plan.job.metadata.name})}\n`); return; }
      ensure(reservations.length === 1, 'MIGRATION_RESERVATION_INTENT_REQUIRED');
      process.stdout.write(`${JSON.stringify(inspectReservation(base()))}\n`); return;
    }
    if (phase === 'apply' && attempts.length === 0) {
      if (profile === 'mailbox-observation') {
        const cp = get('deployment','control-plane');
        const pods = JSON.parse(kube(['-n',namespace,'get','pods','-l','app.kubernetes.io/name=control-plane','-o','json'])).items;
        ensure(cp.spec.replicas === 0 && pods.every((p) => ['Succeeded','Failed'].includes(p.status?.phase)), 'CP_MAINTENANCE_REQUIRED');
      }
      const actual = plan.anchor ? get('deployment',plan.anchor.name) : base();
      const before = plan.anchor ? renderedPlanBase(renderedBase(plan.baseRenderPath),actual) : actual;
      const rebuilt = planControlPlaneMigration(before,plan.source,inspectSource,plan.id,profile);
      ensure(actual.metadata.uid === (plan.anchor?.uid ?? plan.beforeUID) &&
        (!plan.anchor || actual.metadata.resourceVersion === plan.anchor.resourceVersion) &&
        fingerprint(actual.spec) === (plan.anchor?.specSHA256 ?? plan.beforeSpecSHA256) &&
        (!plan.anchor || fingerprint(renderedBase(plan.baseRenderPath)) === plan.baseRenderSHA256) &&
        fingerprint(rebuilt.job) === fingerprint(plan.job) &&
        fileDigest(`${plan.source.path}/${migrationPath}`) === plan.migrationFileSHA256, 'MIGRATION_PLAN_DRIFT');
      if (reservations.length) {
        ensure(reservations.length === 1 && inspectReservation(actual).status === 'RESERVED_NOT_CREATED', 'MIGRATION_RESERVATION_NOT_RESUMABLE');
      } else if (!plan.anchor) {
        ensure(actual.metadata.resourceVersion === plan.beforeResourceVersion && !actual.metadata.annotations?.[annotation], 'MIGRATION_PLAN_DRIFT');
        ensure(!optionalJob(), 'MIGRATION_JOB_ALREADY_EXISTS');
      }
      if (plan.anchor) ensure(!optional('job','control-plane-migrate') && !optionalJob(), 'MIGRATION_JOB_ALREADY_EXISTS');
      const jobs = JSON.parse(kube(['-n',namespace,'get','jobs','-l','app.kubernetes.io/name=control-plane,app.kubernetes.io/component=migration','-o','json'])).items;
      ensure(jobs.every((j) => j.status?.conditions?.some((c) => ['Complete','Failed'].includes(c.type) && c.status === 'True')), 'MIGRATION_ALREADY_RUNNING');
      if (!reservations.length && !plan.anchor) {
        const patch = [ {op:'test',path:'/metadata/uid',value:plan.beforeUID}, {op:'test',path:'/metadata/resourceVersion',value:plan.beforeResourceVersion}, {op:'add',path:'/metadata/annotations',value:{...(actual.metadata.annotations ?? {}),[annotation]:fingerprint(plan)}} ];
        journal.append({type:'RESERVE_INTENT', beforeUID:plan.beforeUID, beforeResourceVersion:plan.beforeResourceVersion});
        try { const reserved = JSON.parse(kube(['-n',namespace,'patch','job','control-plane-migrate','--type=json','-p',JSON.stringify(patch),'-o','json'])); ensure(reserved.metadata.annotations?.[annotation] === fingerprint(plan), 'MIGRATION_RESERVATION_UNCONFIRMED'); journal.append({type:'RESERVE_ACK',resourceVersion:reserved.metadata.resourceVersion}); } catch(error) { journal.append({type:'UNKNOWN',code:error.message}); throw error; }
      }
      const job = structuredClone(plan.job); job.metadata.annotations = { [annotation]:fingerprint(plan) };
      journal.append({ type:'CREATE_INTENT', jobName:job.metadata.name });
      try { const created = JSON.parse(kube(['create','-f','-','-o','json'],JSON.stringify(job))); journal.append({type:'CREATE_ACK', jobUID:created.metadata.uid}); } catch(error) { journal.append({type:'UNKNOWN', code:error.message}); throw error; }
    }
    ensure(journal.events.some((e) => e.type === 'CREATE_INTENT'), 'MIGRATION_INTENT_REQUIRED');
    const actual = get('job',plan.job.metadata.name);
    const ack = journal.events.find((e) => e.type === 'CREATE_ACK');
    ensure(!ack || ack.jobUID === actual.metadata.uid, 'MIGRATION_JOB_REPLACED');
    let logs = ''; if (actual.status?.succeeded === 1) logs = kube(['-n',namespace,'logs',`job/${plan.job.metadata.name}`,'-c','migrate','--limit-bytes=262144']);
    const result = migrationReadback(actual,plan,logs); journal.append({type:'READBACK',...result}); process.stdout.write(`${JSON.stringify(result)}\n`);
    if (['FAIL','READBACK_UNCONFIRMED'].includes(result.status)) process.exitCode = 1;
  } finally { journal.close(); }
}
if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) main().catch((error) => { process.stderr.write(`${JSON.stringify({status:'FAIL',code:/^[A-Z_]+$/.test(error.message)?error.message:'CP_MIGRATION_FAILED'})}\n`); process.exitCode=1; });
