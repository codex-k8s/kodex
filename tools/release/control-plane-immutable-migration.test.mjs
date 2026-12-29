import { createHash } from 'node:crypto';
import { componentMigrationPublication, componentMigrationTarget, planComponentMigrationHandoff, componentServingInventory, readComponentServingInventory, readComponentServingInventories, readCombinedComponentServingScope } from './portable-component-migration.mjs';
import { activeDeploymentPods } from './stable-archive-transition.mjs';
import { planImmutableControlPlaneMigration, validWorkflowFileProvenanceBackupMigrationPrecondition,
  validWorkflowFileProvenanceBackupMigrationPostcondition } from './control-plane-immutable-migration.mjs';
import { validWorkspaceUnboundStopMigrationPrecondition, validWorkspaceUnboundStopMigrationPostcondition } from './control-plane-immutable-migration.mjs';
import { validIntegrationResourcePoliciesMigrationPrecondition } from './control-plane-immutable-migration.mjs';
import { validOpenCodeNativeMigrationPrecondition, validOpenCodeNativeMigrationPostcondition } from './control-plane-immutable-migration.mjs';
import { validWorkspaceArchiveABIMigrationPrecondition, validWorkspaceArchiveABIMigrationPostcondition } from './control-plane-immutable-migration.mjs';
import test from 'node:test';
import assert from 'node:assert/strict';

test('043 требует точный predecessor, drain, immutable receipt и сохранённый ABI5 guard', () => {
 const profile=immutableMigrationProfile('workspace-unbound-stop');
 assert.equal(profile.version,'20261113000100');assert.equal(profile.previousVersion,20261112000100);
 const before={profile:'WORKSPACE_UNBOUND_STOP_PREDECESSOR_V1',database:'control_plane',readOnly:'on',gooseVersion:20261112000100,unboundStopAbsent:true,workspaceGuardPredecessor:true,activeRuntimeLeases:0,activeArchiveTasks:0};
 assert.equal(validWorkspaceUnboundStopMigrationPrecondition(before),true);
 for(const change of [{unboundStopAbsent:false},{workspaceGuardPredecessor:false},{activeRuntimeLeases:1},{activeArchiveTasks:1},{gooseVersion:20261111000200},{readOnly:'off'},{database:'foreign'}]) assert.equal(validWorkspaceUnboundStopMigrationPrecondition({...before,...change}),false);
 const after={profile:'WORKSPACE_UNBOUND_STOP_V1',database:'control_plane',readOnly:'on',gooseVersion:20261113000100,workspaceGuardReady:true,receiptGuardReady:true,receiptTableReady:true,receiptTriggerReady:true,archiveGuardPreserved:true};
 assert.equal(validImmutableMigrationPostcondition('workspace-unbound-stop',after),true);
 assert.equal(validWorkspaceArchiveABIMigrationPostcondition(after),false);
 for(const field of ['workspaceGuardReady','receiptGuardReady','receiptTableReady','receiptTriggerReady','archiveGuardPreserved']) {
  assert.equal(validWorkspaceUnboundStopMigrationPostcondition({...after,[field]:false}),false);
  const missing={...after};delete missing[field];assert.equal(validWorkspaceUnboundStopMigrationPostcondition(missing),false);
 }
 for(const change of [{readOnly:'off'},{database:'foreign'},{gooseVersion:20261112000100}]) assert.equal(validWorkspaceUnboundStopMigrationPostcondition({...after,...change}),false);
});

test('archive ABI5 проверяет точный predecessor, drain и действующий trigger', () => {
  const before={profile:'WORKSPACE_ARCHIVE_ABI5_PREDECESSOR_V1',database:'control_plane',readOnly:'on',gooseVersion:20261111000200,archiveGuardPredecessor:true,activeRuntimeLeases:0,activeArchiveTasks:0};
  assert.equal(validWorkspaceArchiveABIMigrationPrecondition(before),true);
  for(const change of [{archiveGuardPredecessor:false},{activeRuntimeLeases:1},{activeArchiveTasks:1},{gooseVersion:20261111000100},{readOnly:'off'},{database:'foreign'}])
    assert.equal(validWorkspaceArchiveABIMigrationPrecondition({...before,...change}),false);
  const after={profile:'WORKSPACE_ARCHIVE_ABI5_V1',database:'control_plane',readOnly:'on',gooseVersion:20261112000100,archiveGuardReady:true,archiveTriggerReady:true};
  assert.equal(validWorkspaceArchiveABIMigrationPostcondition(after),true);
  assert.equal(validImmutableMigrationPostcondition('workspace-archive-abi',after),true);
  assert.equal(validOpenCodeNativeMigrationPostcondition(after),false);
  for(const change of [{archiveGuardReady:false},{archiveTriggerReady:false},{gooseVersion:20261111000200},{readOnly:'off'}])
    assert.equal(validWorkspaceArchiveABIMigrationPostcondition({...after,...change}),false);
});

test('native cutover требует пустые session data и точный новый schema proof', () => {
  const before={profile:'OPENCODE_NATIVE_PREDECESSOR_V1',database:'control_plane',readOnly:'on',gooseVersion:20261111000100,sessionDataEmpty:true,nativeColumnsAbsent:true,activeRuntimeLeases:0};
  assert.equal(validOpenCodeNativeMigrationPrecondition(before),true);
  for (const change of [{sessionDataEmpty:false},{activeRuntimeLeases:1},{nativeColumnsAbsent:false},{gooseVersion:20261110000200},{readOnly:'off'},{database:'foreign'}])
    assert.equal(validOpenCodeNativeMigrationPrecondition({...before,...change}),false);
  const after={profile:'OPENCODE_NATIVE_V1',database:'control_plane',readOnly:'on',gooseVersion:20261111000200,nativeColumnsReady:true,legacyIdentityAbsent:true,nativeShapeReady:true,nativeIdentityGuardReady:true,nativeConstraintsReady:true,nativeWriterForeignKeysReady:true,nativePurgeGraphReady:true,nativePurgeGuardReady:true,runtimeFileVisibilityReady:true};
  assert.equal(validOpenCodeNativeMigrationPostcondition(after),true);
  assert.equal(validImmutableMigrationPostcondition('opencode-native-sessions',after),true);
  assert.equal(validImmutableMigrationPostcondition('workflow-workspace',after),false);
  for (const key of ['nativeColumnsReady','legacyIdentityAbsent','nativeShapeReady','nativeIdentityGuardReady','nativeConstraintsReady','nativeWriterForeignKeysReady','nativePurgeGraphReady','nativePurgeGuardReady','runtimeFileVisibilityReady']) {
    assert.equal(validOpenCodeNativeMigrationPostcondition({...after,[key]:false}),false);
    const missing={...after};delete missing[key];
    assert.equal(validOpenCodeNativeMigrationPostcondition(missing),false);
  }
});
import { execFileSync, spawnSync } from 'node:child_process';
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, unlinkSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { planControlPlaneMigration, migrationReadback } from './control-plane-migration.mjs';
import { fingerprint } from './scoped-release.mjs';
import { validateStableReceipt } from './stable-image-publication.mjs';
import { validGitHubPRMigrationPostcondition, validGitHubPRMigrationPrecondition, validGitHubPRBackupMigrationPostcondition, validGitHubAutonomousMigrationPostcondition, validGitHubAutonomousBackupMigrationPostcondition, validGitHubAutonomousMigrationPrecondition } from './control-plane-immutable-migration.mjs';
import { validWorkflowPDLCMigrationPrecondition } from './control-plane-immutable-migration.mjs';
import { workflowPDLCCatalogDigest } from './workflow-pdlc-catalog.gen.mjs';
import { workflowContentPageCatalogDigest } from './workflow-content-page-catalog.gen.mjs';
import { platformOIDCIdentityCatalogDigest, platformOIDCIdentityBackupCatalogDigest } from './platform-oidc-identity-catalog.gen.mjs';
import { personalCredentialsCatalogDigest, personalCredentialsBackupCatalogDigest, personalCredentialsPurgeGraph } from './personal-credentials-catalog.gen.mjs';
import { validPersonalCredentialsMigrationPrecondition } from './control-plane-immutable-migration.mjs';
import { validJiraCreateFieldsMigrationPrecondition, validJiraCreateFieldsMigrationPostcondition, validJiraCreateFieldsBackupMigrationPostcondition } from './control-plane-immutable-migration.mjs';
import { jiraCreateFieldsCatalog } from './jira-create-fields-catalog.gen.mjs';
import { authorityProofCounterCatalog } from './authority-proof-counter-catalog.gen.mjs';
import { validAuthorityProofCounterMigrationPrecondition } from './control-plane-immutable-migration.mjs';
import { validPlatformOIDCIdentityMigrationPostcondition, validPlatformOIDCIdentityMigrationPrecondition } from './control-plane-immutable-migration.mjs';
import { validWorkflowContentPageMigrationPrecondition } from './control-plane-immutable-migration.mjs';
import { waitMigrationMaintenance, immutableMigrationProfile, isImmutableMigrationProfile, validImmutableMigrationPostcondition, validProjectPurgeAuthorityMigrationPostcondition, validOwnerGateExpiryMigrationPostcondition, validRepositoryBundleMigrationPostcondition, validServerWorkflowMigrationPostcondition, validLegacyWorkflowReworkMigrationPostcondition, validWorkflowExceptionContextMigrationPrecondition, validWorkflowExceptionContextMigrationPostcondition, validWorkflowUpstreamReworkMigrationPrecondition, validWorkflowUpstreamReworkMigrationPostcondition, validWorkflowReviewQAEvidenceMigrationPostcondition, validSessionWorkspaceMigrationPostcondition, validWorkspaceCheckpointMigrationPostcondition, validSSHComposeMigrationPostcondition } from './control-plane-immutable-migration.mjs';

const revision = 'a'.repeat(40), digest = `sha256:${'b'.repeat(64)}`;
const source = {path:'/fixture/source',revision};
const version = '20261025000100', annotation = 'kodex.dev/cp-outbox-index-migration-plan';
const sqlFile = `${version}_outbox_unpublished_predecessor_index.sql`;
const read = path => JSON.parse(readFileSync(path,'utf8'));
const write = (path,value) => writeFileSync(path,JSON.stringify(value),{mode:0o600});

test('Personal034 закрепляет actual graph и разделяет normal/backup без расширения033',()=>{
 for(const backup of [false,true]) {
  const name='personal-credentials'+(backup?'-backup':''),config=immutableMigrationProfile(name);
  assert.equal(config.previousVersion,20261105000100);assert.equal(config.version,'20261106000100');
  const before=personalCredentialsProof(backup,true),after=personalCredentialsProof(backup,false);
  assert.equal(validPersonalCredentialsMigrationPrecondition(before,backup),true);
  assert.equal(validPersonalCredentialsMigrationPrecondition(before,!backup),false);
  assert.equal(validImmutableMigrationPostcondition(name,after),true);
  assert.equal(validImmutableMigrationPostcondition('platform-oidc-identity',after),false);
  for(const patch of [{personalCredentialsAbsent:false},{activeIntegrationInvocations:1},
   {activeIntegrationConnectionTests:1},{database:undefined},{database:'foreign'},{readOnly:'off'},{gooseVersion:20261106000100},{platformOIDCCatalog:false}])
   assert.equal(validPersonalCredentialsMigrationPrecondition({...before,...patch},backup),false);
  for(const patch of [{personalCredentialsCatalog:false},{personalCredentialsCatalogDigest:'0'.repeat(64)},
   {personalCredentialsCatalogDigest:backup?personalCredentialsCatalogDigest:personalCredentialsBackupCatalogDigest},
   {purgeNodes:109},{purgeEdges:303},{purgeNodeFingerprint:'0'.repeat(32)},{purgeEdgeFingerprint:'0'.repeat(32)},
   {gooseVersion:20261105000100},{readOnly:'off'},{platformOIDCCatalog:false}])
   assert.equal(validImmutableMigrationPostcondition(name,{...after,...patch}),false);
 }
});

test('Personal034 CLI закрывает pending effect и после потерянного результата не создаёт вторую Job',t=>{
 const f=cli(t,'personal-credentials-backup');
 f.edit(s=>s.precondition={activeIntegrationInvocations:1});assert.notEqual(f.run('plan').status,0);
 assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
 f.edit(s=>delete s.precondition);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 f.edit(s=>s.postcondition={personalCredentialsCatalog:false});assert.notEqual(f.run('apply').status,0);
 f.edit(s=>delete s.postcondition);pass(f,'inspect');pass(f,'resume','RESUMED');
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
});

test('Platform OIDC033 требует собственный exact catalog и сохраняет frozen032',()=>{
 const previous=workflowContentPageProof(),proof={...previous,profile:'PLATFORM_OIDC_IDENTITY_V1',
  gooseVersion:20261105000100,platformOIDCCatalog:true,platformOIDCCatalogDigest:platformOIDCIdentityCatalogDigest};
 assert.equal(validPlatformOIDCIdentityMigrationPostcondition(proof),true);
 assert.equal(validPlatformOIDCIdentityMigrationPostcondition(previous),false);
 assert.equal(validImmutableMigrationPostcondition('workflow-content-page',proof),false);
 for(const patch of [{platformOIDCCatalog:false},{platformOIDCCatalogDigest:'0'.repeat(64)},
  {platformOIDCCatalogDigest:workflowContentPageCatalogDigest},{gooseVersion:20261030000100},
  {profile:'WORKFLOW_CONTENT_PAGE_V1'},{workflowContentPageCatalog:false},
  {workflowPDLCCatalogDigest:'0'.repeat(64)},{readOnly:'off'},{restoreCatalog:false}])
  assert.equal(validPlatformOIDCIdentityMigrationPostcondition({...proof,...patch}),false);
});

test('OIDC033 разделяет plain/backup admission и не принимает partial032 либо ACL другого профиля',()=>{
 for(const backup of [false,true]) {
  const name='platform-oidc-identity'+(backup?'-backup':''),config=immutableMigrationProfile(name);
  assert.equal(config.previousVersion,20261030000100);
  assert.equal(config.version,'20261105000100');
  const before=platformOIDCProof(backup,true),after=platformOIDCProof(backup,false);
  assert.equal(validPlatformOIDCIdentityMigrationPrecondition(before,backup),true);
  assert.equal(validPlatformOIDCIdentityMigrationPrecondition(before,!backup),false);
  assert.equal(validImmutableMigrationPostcondition(name,after),true);
  assert.equal(validImmutableMigrationPostcondition('workflow-content-page',after),false);
  for(const patch of [{platformOIDCAbsent:false},{workflowContentPageCatalog:false},
    {gooseVersion:20261105000100},{workflowPDLCCatalogDigest:workflowPDLCCatalogDigest}])
   assert.equal(validPlatformOIDCIdentityMigrationPrecondition({...before,...patch},backup),false);
  for(const patch of [{platformOIDCCatalog:false},{platformOIDCCatalogDigest:'0'.repeat(64)},
    {platformOIDCCatalogDigest:backup?platformOIDCIdentityCatalogDigest:platformOIDCIdentityBackupCatalogDigest},
    {gooseVersion:20261030000100},{workflowContentPageCatalog:false},{readOnly:'off'}])
   assert.equal(validImmutableMigrationPostcondition(name,{...after,...patch}),false);
  if(backup) assert.equal(validImmutableMigrationPostcondition(name,{...after,backupReaderCatalog:false}),false);
 }
});

test('OIDC033 CLI проверяет idle fence и после неизвестного результата только сверяет созданную Job',t=>{
 const f=cli(t,'platform-oidc-identity-backup');
 f.edit(s=>s.precondition={activeRuntimeRuns:1});
 assert.notEqual(f.run('plan').status,0);
 assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
 f.edit(s=>delete s.precondition);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 f.edit(s=>s.postcondition={platformOIDCCatalog:false});
 assert.notEqual(f.run('apply').status,0);
 f.edit(s=>delete s.postcondition);pass(f,'inspect');pass(f,'resume','RESUMED');
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
});

test('Content page032 требует exact031 до применения и отдельный новый catalog после',()=>{
 for(const backup of [false,true]) {
  const name='workflow-content-page'+(backup?'-backup':''),config=immutableMigrationProfile(name);
  assert.equal(config.previousVersion,20261029000300);
  assert.equal(config.version,'20261030000100');
  const before=workflowContentPageProof(backup,true),after=workflowContentPageProof(backup,false);
  assert.equal(validWorkflowContentPageMigrationPrecondition(before,backup),true);
  assert.equal(validWorkflowContentPageMigrationPrecondition(before,!backup),false);
  assert.equal(validImmutableMigrationPostcondition(name,after),true);
  assert.equal(validImmutableMigrationPostcondition('workflow-pdlc',after),false);
  assert.equal(validImmutableMigrationPostcondition(name,workflowPDLCProof(backup,false)),false);
  for(const patch of [{workflowContentPagePredecessor:false},{workflowPDLCCatalog:false},
    {gooseVersion:20261030000100},{workflowPDLCCatalogDigest:workflowContentPageCatalogDigest}])
   assert.equal(validWorkflowContentPageMigrationPrecondition({...before,...patch},backup),false);
  for(const patch of [{workflowContentPageCatalog:false},{workflowPDLCCatalog:false},{workflowPDLCFunctions:13},
    {workflowPDLCCatalogDigest:workflowPDLCCatalogDigest},{gooseVersion:20261029000300},{restoreCatalog:false},{readOnly:'off'}])
   assert.equal(validImmutableMigrationPostcondition(name,{...after,...patch}),false);
  if(backup) assert.equal(validImmutableMigrationPostcondition(name,{...after,backupReaderCatalog:false}),false);
 }
});

test('Content page CLI блокирует активный runtime и не повторяет уже созданную миграцию',t=>{
 const f=cli(t,'workflow-content-page-backup');
 f.edit(s=>s.precondition={activeRuntimeRuns:1});
 assert.notEqual(f.run('plan').status,0);
 assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
 f.edit(s=>delete s.precondition);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 f.edit(s=>s.postcondition={workflowContentPageCatalog:false});
 assert.notEqual(f.run('apply').status,0);
 f.edit(s=>delete s.postcondition);pass(f,'inspect');pass(f,'resume','RESUMED');
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
});

test('PDLC031 требует собственный exact catalog и не расширяет frozen030 validators',()=>{
 for(const backup of [false,true]) {
  const name=backup?'workflow-pdlc-backup':'workflow-pdlc',config=immutableMigrationProfile(name);
  assert.equal(config.previousVersion,20261029000200);
  assert.equal(config.version,'20261029000300');
  const before=workflowPDLCProof(backup,true),after=workflowPDLCProof(backup,false);
  assert.equal(validWorkflowPDLCMigrationPrecondition(before,backup),true);
  assert.equal(validWorkflowPDLCMigrationPrecondition(before,!backup),false);
  assert.equal(validImmutableMigrationPostcondition(name,after),true);
  assert.equal(validGitHubPRMigrationPostcondition(after),false);
  for(const patch of [{workflowPDLCAbsent:false},{githubPRCatalog:false},{gooseVersion:20261029000300},{restoreCatalog:false}])
   assert.equal(validWorkflowPDLCMigrationPrecondition({...before,...patch},backup),false);
  for(const patch of [{workflowPDLCCatalog:false},{workflowPDLCFunctions:13},{workflowPDLCFunctions:15},
   {workflowPDLCCatalogDigest:'0'.repeat(64)},{gooseVersion:20261029000200},{restoreCatalog:false},{readOnly:'off'}])
   assert.equal(validImmutableMigrationPostcondition(name,{...after,...patch}),false);
  if(backup) assert.equal(validImmutableMigrationPostcondition(name,{...after,backupReaderCatalog:false}),false);
 }
});

test('PDLC CLI сохраняет backup fence и не повторяет миграцию после неизвестной проверки',t=>{
 const f=cli(t,'workflow-pdlc-backup');
 f.edit(s=>s.precondition={workflowPDLCAbsent:false});
 assert.notEqual(f.run('plan').status,0);
 assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
 f.edit(s=>delete s.precondition);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 f.edit(s=>s.postcondition={workflowPDLCCatalog:false});
 assert.notEqual(f.run('apply').status,0);
 f.edit(s=>delete s.postcondition);pass(f,'inspect');pass(f,'resume','RESUMED');
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
});

test('GitHub PR имеет отдельные exact030 и frozen029 proof без расширения старых validators',()=>{
 for(const backup of [false,true]) {
  const name=backup?'github-pr-backup':'github-pr',config=immutableMigrationProfile(name);
  assert.equal(config.previousVersion,20261029000100);
  assert.equal(config.version,'20261029000200');
  const before=githubPRProof(backup,true),after=githubPRProof(backup,false);
  assert.equal(validGitHubPRMigrationPrecondition(before,backup),true);
  assert.equal(validGitHubPRMigrationPrecondition(before,!backup),false);
  assert.equal(validImmutableMigrationPostcondition(name,after),true);
  assert.equal(validGitHubAutonomousMigrationPostcondition(after),false);
  for(const patch of [{githubPRWritePredecessor:false},{githubHistoricalCatalog:false},{gooseVersion:20261029000200},{restoreCatalog:false}])
   assert.equal(validGitHubPRMigrationPrecondition({...before,...patch},backup),false);
  for(const patch of [{githubAutonomousWrites:false},{githubPRCatalog:false},{gooseVersion:20261029000100},{restoreCatalog:false},{readOnly:'off'}])
   assert.equal(validImmutableMigrationPostcondition(name,{...after,...patch}),false);
  if(backup) assert.equal(validGitHubPRBackupMigrationPostcondition({...after,backupReaderCatalog:false}),false);
 }
});

test('GitHub PR CLI сохраняет backup SELECT и не повторяет DDL после неизвестного proof',t=>{
 const f=cli(t,'github-pr-backup');
 f.edit(s=>s.precondition={githubHistoricalCatalog:false});
 assert.notEqual(f.run('plan').status,0);
 assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
 f.edit(s=>delete s.precondition);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 f.edit(s=>s.postcondition={githubPRCatalog:false});
 assert.notEqual(f.run('apply').status,0);
 f.edit(s=>delete s.postcondition);pass(f,'inspect');pass(f,'resume','RESUMED');
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
});

test('каталог GitHub требует собственный exact proof и не расширяет исторические проверки',()=>{
 const proof={...workspaceVolumeSSHProof(),profile:'GITHUB_AUTONOMOUS_PDLC_V1',
  gooseVersion:20261029000100,restoreCatalog:true,githubHistoricalCatalog:true};
 assert.equal(validGitHubAutonomousMigrationPostcondition(proof),true);
 for(const patch of [{profile:'WORKSPACE_RESTORE_V2'},{gooseVersion:20261028000100},
  {gooseVersion:20261029000200},{githubHistoricalCatalog:false},{readOnly:'off'},
  {restoreCatalog:false},{workspaceCatalog:false},{purgeEdges:304}])
  assert.equal(validGitHubAutonomousMigrationPostcondition({...proof,...patch}),false);
 const missing={...proof};delete missing.githubHistoricalCatalog;
 assert.equal(validGitHubAutonomousMigrationPostcondition(missing),false);
 assert.equal(validImmutableMigrationPostcondition('workspace-restore',proof),false);
});

test('миграция GitHub различает bare и backup profiles до и после DDL',()=>{
 for(const backup of [false,true]) {
  const name=backup?'github-autonomous-backup':'github-autonomous',config=immutableMigrationProfile(name);
  assert.equal(config.previousVersion,20261028000100);
  assert.equal(config.version,'20261029000100');
  assert.deepEqual(config.requiredMigrations,['20261029000100_github_historical_grant_admission.sql']);
  const before=githubAutonomousProof(backup,true),after=githubAutonomousProof(backup,false);
  assert.equal(validGitHubAutonomousMigrationPrecondition(before,backup),true);
  assert.equal(validGitHubAutonomousMigrationPrecondition(before,!backup),false);
  assert.equal(validImmutableMigrationPostcondition(name,after),true);
  for(const patch of [{githubHistoricalAbsent:false},{gooseVersion:20261029000100},{restoreCatalog:false}])
   assert.equal(validGitHubAutonomousMigrationPrecondition({...before,...patch},backup),false);
  assert.equal(validImmutableMigrationPostcondition(name,{...after,githubHistoricalCatalog:false}),false);
  if(backup) {
   assert.equal(validGitHubAutonomousMigrationPrecondition({...before,backupReaderCatalog:false},true),false);
   assert.equal(validGitHubAutonomousBackupMigrationPostcondition({...after,backupReaderCatalog:false}),false);
   assert.equal(validGitHubAutonomousMigrationPostcondition(after),false);
  }
 }
});

test('миграция GitHub сохраняет backup SELECT и восстанавливает старый CP без второго DDL после отказа proof',t=>{
 const f=cli(t,'github-autonomous-backup');
 f.edit(s=>s.precondition={backupReaderCatalog:false});
 assert.notEqual(f.run('plan').status,0);
 assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
 f.edit(s=>delete s.precondition);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 f.edit(s=>s.postcondition={githubHistoricalCatalog:false});
 assert.notEqual(f.run('apply').status,0);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
 f.edit(s=>delete s.postcondition);pass(f,'inspect');pass(f,'resume','RESUMED');
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
});

test('restore owner profile requires the complete new catalog and does not broaden historical validators',()=>{
 const config=immutableMigrationProfile('workspace-restore');
 assert.equal(config.version,'20261028000100');
 assert.equal(config.previousVersion,20261026001000);
 assert.equal(config.requiredMigrations.length,9);
 assert.equal(config.requiredMigrations.at(-1),'20261028000100_workspace_restore_owner.sql');
 assert.throws(()=>config.requiredMigrations.push('foreign.sql'));
 const proof={...workspaceVolumeSSHProof(),profile:'WORKSPACE_RESTORE_V2',gooseVersion:20261028000100,restoreCatalog:true};
 assert.equal(validImmutableMigrationPostcondition('workspace-restore',proof),true);
 assert.equal(validImmutableMigrationPostcondition('workspace-volume-ssh',proof),false);
 assert.equal(validImmutableMigrationPostcondition('workspace-restore',workspaceVolumeSSHProof()),false);
 for(const key of Object.keys(proof)) {
  const missing={...proof};delete missing[key];
  assert.equal(validImmutableMigrationPostcondition('workspace-restore',missing),false,key);
 }
 for(const patch of [{restoreCatalog:false},{checkpointCatalog:false},{gooseVersion:20261027000100},
  {readOnly:'off'},{purgeEdges:304},{volumeCatalog:false},{profile:'WORKSPACE_VOLUME_SSH_V1'}])
  assert.equal(validImmutableMigrationPostcondition('workspace-restore',{...proof,...patch}),false);
});

test('backup maintenance использует отдельные имена Job и единственную закрытую команду',()=>{
 const config=immutableMigrationProfile('workspace-backup');
 assert.equal(config.previousVersion,20261026001500);
 assert.equal(config.requiredMigrations.length,4);
 const plan=planControlPlaneMigration(base(),source,()=>({revision}),'fixture','workspace-backup',publication());
 assert.equal(plan.job.metadata.name,'control-plane-migrate-20261028000100-backup');
 assert.match(plan.checkJob.metadata.name,/^control-plane-migration-check-20261028000100-[a-f0-9]{12}$/);
 assert.deepEqual(plan.job.spec.template.spec.containers[0].args,['up-workspace-backup-compatible']);
 assert.deepEqual(plan.checkJob.spec.template.spec.containers[0].args,['check']);
 assert.equal(plan.job.spec.template.spec.serviceAccountName,'control-plane-migrator');
 assert.equal(plan.job.spec.template.spec.automountServiceAccountToken,false);
});

test('backup proof сохраняет отдельные actual ACL и полный исторический restore proof',()=>{
 const proof={...workspaceVolumeSSHProof(),profile:'WORKSPACE_RESTORE_BACKUP_V1',gooseVersion:20261028000100,
  restoreCatalog:true,backupReaderCatalog:true};
 assert.equal(validImmutableMigrationPostcondition('workspace-backup',proof),true);
 assert.equal(validImmutableMigrationPostcondition('workspace-restore',proof),false);
 for(const key of Object.keys(proof)) {
  const missing={...proof};delete missing[key];
  assert.equal(validImmutableMigrationPostcondition('workspace-backup',missing),false,key);
 }
 assert.equal(validImmutableMigrationPostcondition('workspace-backup',{...proof,backupReaderCatalog:false}),false);
 assert.equal(validImmutableMigrationPostcondition('workspace-backup',{...proof,restoreCatalog:false}),false);
});

// Реальный repo-owned immutable Job проверяется без копии его credential boundary в оснастке.
function base() {
  const job = JSON.parse(execFileSync('yq',['-o=json','.',new URL('../../deploy/k8s/base/control-plane/migration-job.yaml',import.meta.url).pathname],{encoding:'utf8'}));
  Object.assign(job.metadata,{uid:'anchor',resourceVersion:'7',namespace:'kodex-system'});
  Object.assign(job.metadata.labels,{'app.kubernetes.io/part-of':'kodex','kodex.dev/environment':'staging','kodex.dev/local-profile':'stable'});
  return job;
}
function publication(sha = revision) {
  const receipt = {schema:'kodex.stable-local-build/v1',component:'control-plane',sourceSHA:sha,
    contextSHA256:'c'.repeat(64),archiveSHA256:'d'.repeat(64),imageDigest:digest,publication:'NOT_RUN',admission:'NOT_RUN',nodePull:'NOT_RUN'};
  const publicationPlan = {schema:'kodex.stable-image-publication/v2',artifactProfile:'built',context:'k3d-kodex',
    clusterUID:'cluster',namespaceUID:'namespace',receipt,image:validateStableReceipt(receipt),archiveSHA256:receipt.archiveSHA256};
  return {publicationPlan,publicationEvidence:[{schema:'kodex.stable-image-publication-attempt/v1',status:'INTENT',
    mode:'apply',planSHA256:fingerprint(publicationPlan),component:'control-plane',digest},
  {status:'PASS',phase:'REGISTRY_PUBLICATION_ONLY',nodePull:'NOT_RUN'}]};
}
function makePlan(evidence = publication(), before = base()) {
  return planControlPlaneMigration(before,source,()=>({revision}),'fixture','outbox-index',evidence);
}
function execution(plan) {
  const job = structuredClone(plan.job);
  job.metadata.uid = 'created'; job.metadata.annotations = {[annotation]:fingerprint(plan)};
  job.status = {succeeded:1,conditions:[{type:'Complete',status:'True'}]};
  const pod = {metadata:{uid:'pod',namespace:'kodex-system',ownerReferences:[{kind:'Job',uid:'created',controller:true}]},
    spec:structuredClone(job.spec.template.spec),status:{phase:'Succeeded',initContainerStatuses:[{name:'wait-for-postgresql',restartCount:0,state:{terminated:{exitCode:0}}}],containerStatuses:[{
      name:'migrate',restartCount:0,imageID:`registry.local.kodex/kodex/control-plane@${digest}`,state:{terminated:{exitCode:0}}}]}};
  return {job,pod};
}
test('immutable builder uses canonical least-privilege boundary and exact published image without host source',()=>{
  const before = base(), snapshot = structuredClone(before), plan = makePlan(publication(),before), pod = plan.job.spec.template.spec;
  assert.deepEqual(before,snapshot);
  assert.equal(plan.job.metadata.name,`control-plane-migrate-${version}`);
  assert.equal(plan.job.spec.backoffLimit,0); assert.equal(plan.job.spec.activeDeadlineSeconds,300);
  assert.deepEqual(pod.initContainers,before.spec.template.spec.initContainers);assert.equal(pod.initContainers[0].volumeMounts,undefined); assert.equal(pod.automountServiceAccountToken,false);
  assert.equal(pod.containers[0].image,`registry.local.kodex/kodex/control-plane@${digest}`);
  assert.deepEqual(pod.containers[0].command,['/usr/local/bin/control-plane-cli']);
  assert.deepEqual(pod.containers[0].args,['up']);
  const expectedVolumes=structuredClone(before.spec.template.spec.volumes);expectedVolumes[1].configMap.defaultMode=288;
  assert.deepEqual(pod.volumes,expectedVolumes);
  assert.deepEqual(pod.containers[0].env,before.spec.template.spec.containers[0].env);
  assert.equal(JSON.stringify(plan.job).includes('hostPath'),false);
  assert.equal(JSON.stringify(plan.job).includes('/workspace'),false);
});
test('builder rejects altered credentials, authority, command, source and unconfirmed image publication',()=>{
  for (const mutate of [j=>j.metadata.namespace='foreign',j=>j.metadata.labels['app.kubernetes.io/part-of']='foreign',j=>j.spec.template.spec.serviceAccountName='default',
    j=>j.spec.template.spec.automountServiceAccountToken=true,j=>j.spec.template.spec.volumes[0].secret.secretName='foreign',
    j=>j.spec.template.spec.volumes.push({name:'source',hostPath:{path:'/tmp'}}),
    j=>j.spec.template.spec.containers[0].envFrom=[{secretRef:{name:'foreign'}}],
    j=>j.spec.template.spec.containers[0].args=['down'],j=>j.spec.template.spec.containers[0].volumeMounts[0].readOnly=false]) {
    const before=base(); mutate(before); assert.throws(()=>makePlan(publication(),before));
  }
  for (const mutate of [e=>e.publicationEvidence.pop(),e=>e.publicationEvidence[0].planSHA256='e'.repeat(64),
    e=>e.publicationEvidence[1].status='FAIL',e=>e.publicationEvidence[0].component='api-gateway',
    e=>e.publicationPlan.receipt.sourceSHA='e'.repeat(40),e=>e.publicationPlan.image.digest=`sha256:${'e'.repeat(64)}`,
    e=>e.publicationPlan.artifactProfile='retained']) {
    const evidence=publication(); mutate(evidence); assert.throws(()=>makePlan(evidence));
  }
  assert.throws(()=>planControlPlaneMigration(base(),source,()=>({revision:'e'.repeat(40)}),'fixture','outbox-index',publication()),/SOURCE_REVISION_MISMATCH/);
});
test('native repo-owned staging kustomize render is accepted without invented application labels',()=>{
  const rendered=execFileSync('kubectl',['kustomize',new URL('../../deploy/k8s/overlays/staging/control-plane',import.meta.url).pathname],
    {encoding:'utf8',timeout:15000,maxBuffer:4<<20,env:{...process.env,KUBECONFIG:'/dev/null'},stdio:['ignore','pipe','pipe']});
  const native=JSON.parse(execFileSync('yq',['-o=json','select(.kind == "Job" and .metadata.name == "control-plane-migrate")','-'],
    {input:rendered,encoding:'utf8',timeout:5000,maxBuffer:4<<20,stdio:['pipe','pipe','pipe']}));
  assert.equal(native.metadata.labels['app.kubernetes.io/part-of'],undefined);
  Object.assign(native.metadata,{uid:'anchor',resourceVersion:'7'});
  const plan=makePlan(publication(),native);assert.equal(plan.job.metadata.labels['app.kubernetes.io/part-of'],'kodex');
  assert.equal(plan.job.metadata.namespace,'kodex-system');assert.equal(plan.job.metadata.labels['kodex.dev/environment'],'staging');
});
test('PASS needs exact goose version and one exact Job-owned non-restarted execution with real imageID',()=>{
  const plan=makePlan(),{job,pod}=execution(plan), logs=`goose: successfully migrated database to version: ${version}\n`;
  assert.equal(migrationReadback(job,plan,logs,[pod]).status,'PASS');
  assert.equal(migrationReadback(job,plan,logs,[]).status,'READBACK_UNCONFIRMED');
  assert.equal(migrationReadback(job,plan,'goose: current version: 20261025000099\n',[pod]).status,'READBACK_UNCONFIRMED');
  const other=structuredClone(pod);other.status.containerStatuses[0].imageID=`sha256:${'e'.repeat(64)}`;
  assert.equal(migrationReadback(job,plan,logs,[other]).status,'READBACK_UNCONFIRMED');
  for(const mutate of [p=>p.metadata.ownerReferences[0].uid='foreign',p=>p.spec.containers[0].envFrom=[{secretRef:{name:'foreign'}}],
    p=>p.spec.volumes[0].secret.secretName='foreign',p=>p.status.containerStatuses[0].restartCount=1]) {
    const changed=structuredClone(pod);mutate(changed);assert.throws(()=>migrationReadback(job,plan,logs,[changed]));
  }
  assert.throws(()=>migrationReadback(job,plan,logs,[pod,pod]),/EXECUTION_SCOPE_CHANGED/);
  const changed=structuredClone(job);changed.spec.backoffLimit=1;
  assert.throws(()=>migrationReadback(changed,plan,logs,[pod]),/LIFECYCLE_CHANGED/);
});

test('registered backup readback requires exact canonical cleanup receipt and exact execution, never a goose line alone',()=>{
 for(const profile of ['github-repository-scope-backup','sentry-observability-backup']){
  const config=immutableMigrationProfile(profile),plan=makePlan();
  // Изолированная readback fixture не заменяет полный builder/maintenance/SQL consumer suite.
  plan.profile=profile;plan.migrationVersion=config.version;
  plan.checkJob.metadata.name=`control-plane-migration-check-${config.version}-${fingerprint({purpose:'readonly-check/v1',profile,id:plan.id}).slice(0,12)}`;
  plan.job.metadata.name=`control-plane-migrate-${config.version}`;
  plan.job.spec.template.spec.containers[0].args=[config.executionCommand];
  const {job,pod}=execution(plan);job.metadata.annotations={[config.annotation]:fingerprint(plan)};
  const receipt=(profile==='sentry-observability-backup'?'Sentry observability':'GitHub repository scope')+
   ` backup migration completed at version ${config.version}`;
  assert.equal(migrationReadback(job,plan,receipt+'\n',[pod]).status,'PASS');
  for(const logs of ['',`goose: current version: ${config.version}`,receipt.replace(config.version,'20261114150000'),receipt+' extra'])
   assert.equal(migrationReadback(job,plan,logs,[pod]).status,'READBACK_UNCONFIRMED');
  assert.equal(migrationReadback(job,plan,receipt,[]).status,'READBACK_UNCONFIRMED');
  const changed=structuredClone(pod);changed.status.containerStatuses[0].imageID='sha256:'+'e'.repeat(64);
  assert.equal(migrationReadback(job,plan,receipt,[changed]).status,'READBACK_UNCONFIRMED');
 }
});

// Runtime получает только явно readable synthetic source subtree; private outer directory остаётся0700 при любом inherited umask.
// Chmod ограничен свежесозданным source subtree ДОgit init: real worktree/credentials не затрагиваются.
function readableSourceFixture(directory) {
  chmodSync(directory,0o755);
  for(const item of readdirSync(directory,{withFileTypes:true})) {
    const path=join(directory,item.name);
    if(item.isDirectory())readableSourceFixture(path);
    else {assert.equal(item.isFile(),true,'fixture must not contain links');chmodSync(path,0o644);}
  }
}


// Fixture — metadata-only ответ fake PostgreSQL; native proof отдельно исполняет настоящий SQL.
function serverWorkflowProof() {
 return {readOnly:'on',database:'control_plane',gooseVersion:20261026001000,tables:2,runtimeRoles:2,runtimeLogins:1,
 tableOwners:true,runtimeRolesUnprivileged:true,runtimeRead:true,runtimeMutationDenied:true,runtimeColumnMutationDenied:true,
 runtimeGrantOptionDenied:true,publicPrivilegesRevoked:true,ownerWrite:true,authorizationFunction:true,contextsEmpty:true,
 bundleTableOwner:'control_plane_owner',bundleNoBodyColumns:true,bundleForeignKeys:13,bundleDeferredForeignKeys:13,bundleGuard:true,
 serverWorkflowProfile:'SERVER_DAG_V1',schemaOwner:true,columns:true,constraints:true,indexes:true,triggers:true,
 functionSources:true,functionMetadata:true,functionACL:true,visibilitySource:true,retentionSource:true,runtimeColumnAccess:true,purgeGraphGuard:true,
 workflowColumns:9,workflowConstraints:6,workflowGuards:6,workflowHelpers:4,purgeNodes:105,purgeEdges:284,purgeBaselineEdges:283,
 purgeNodeFingerprint:'f51a0de25bd942a250997775617eeaee',purgeBaselineEdgeFingerprint:'be6e23d9e894687a69a19e9b5777ab09',purgeEdgeFingerprint:'6bf6ad76d8c7ae66e07f75ecf719fdd6'};
}

// Metadata-only fake доказывает CLI lifecycle; реальный SQL проверяется отдельной disposable native suite.
function legacyReworkProof() {
 return {...serverWorkflowProof(),gooseVersion:20261026001100,legacyReworkProfile:'LEGACY_OWNER_REWORK_V1',
  legacyPurgeSource:true,legacyColumns:true,legacyForeignKeys:true,legacyConstraint:true,legacyIndexes:true,legacyTriggers:true,legacyFunctions:true,legacyColumnAccess:true,
  purgeEdges:286,purgeEdgeFingerprint:'c'.repeat(32),serverPurgeEdges:284,serverPurgeFingerprint:'6bf6ad76d8c7ae66e07f75ecf719fdd6'};
}

// Отдельная012 fake проверяет CLI lifecycle; actual schema исполняется в disposable PG.
function workflowExceptionSchemaProof(version) { return {...legacyReworkProof(),gooseVersion:version}; }
function workflowExceptionContextProof() {
 return {...workflowExceptionSchemaProof(20261026001200),workflowExceptionContextProfile:'SERVER_EXCEPTION_CONTEXT_V1',
  workflowContextFunctions:true,workflowContextExactFunctions:true};
}

// Полный013 fake нужен для CLI; реальные source/ACL/graph проверяются отдельной PostgreSQL suite.
function workflowUpstreamReworkProof() {
 return {...workflowExceptionContextProof(),gooseVersion:20261026001300,purgeEdges:287,
  workflowUpstreamReworkProfile:'OWNER_APPROVED_UPSTREAM_V1',upstreamFunctions:true,upstreamExactFunctions:true,
  upstreamColumns:true,upstreamForeignKey:true,upstreamConstraint:true,upstreamIndex:true,upstreamTriggers:true,upstreamColumnAccess:true};
}

// Metadata-only fixture проверяет orchestration; реальная SQL schema проверяется native клонами.
function reviewQAEvidenceProof() {
 return {...workflowUpstreamReworkProof(),readOnly:'on',database:'control_plane',gooseVersion:20261026001400,reviewQAEvidenceProfile:'GITHUB_REVIEW_QA_V1',
  reviewQAEvidenceSchemaOwner:true,reviewQAEvidenceExactFunctions:true,reviewQAEvidenceFunctionCount:8,reviewQAEvidenceFunctionSources:true,reviewQAEvidenceFunctionMetadata:true,reviewQAEvidenceFunctionACL:true,reviewQAEvidenceRuntimeRolesUnprivileged:true,
  reviewQAEvidenceTriggers:true,reviewQAEvidencePurgeGuard:true,purgeNodes:105,purgeEdges:287,purgeNodeFingerprint:'f51a0de25bd942a250997775617eeaee',purgeEdgeFingerprint:'d'.repeat(32)};
}

// Ответ metadata-only fake transport, а не доказательство исполнения PostgreSQL DDL.
function sshComposeProof() {
 return {...serverWorkflowProof(),gooseVersion:20261027000100,sshComposeProfile:'SSH_COMPOSE_V1',
  sshColumns:true,sshConstraints:true,sshFunctions:true,sshTriggers:true,sshRuntimeColumns:true};
}

// Combined fixture проверяет только orchestration; реальные metadata исполняются native PostgreSQL suite.
function workspaceVolumeSSHProof() {
 return {profile:'WORKSPACE_VOLUME_SSH_V1',readOnly:'on',gooseVersion:20261027000100,
  workspaceCatalog:true,checkpointCatalog:true,volumeCatalog:true,workspacePurgeGuard:true,
  purgeNodes:109,purgeEdges:303,purgeNodeFingerprint:'a'.repeat(32),purgeEdgeFingerprint:'b'.repeat(32),
  sshComposeProfile:'SSH_COMPOSE_V1',sshColumns:true,sshConstraints:true,sshFunctions:true,sshTriggers:true,sshRuntimeColumns:true,
  predecessorProjection:reviewQAEvidenceProof()};
}

// Настоящий CLI с отдельным kubectl subprocess доказывает порядок intent/CAS/create и запрет повторов.
// Оснастка повторяет только безопасные schema metadata; бизнесовые credentials не используются.
function githubAutonomousProof(backup=false,precondition=false) {
 return {...workspaceVolumeSSHProof(),profile:'GITHUB_AUTONOMOUS_PDLC_'+(backup?'BACKUP_':'')+(precondition?'PREDECESSOR_V1':'V1'),
  gooseVersion:precondition?20261028000100:20261029000100,restoreCatalog:true,
  ...(backup?{backupReaderCatalog:true}:{}),...(precondition?{githubHistoricalAbsent:true,database:'control_plane',oldClaimSessions:0,
  ...Object.fromEntries(['activeRuntimeRuns','activeRunNodes','activeSessionTurns','claimedRuntimeLeases','openBuilds','pendingAdmissions','pendingPromotions','activeArchiveTasks','activeModelCatalogTasks','activeRenewalTasks'].map(k=>[k,0]))}:{githubHistoricalCatalog:true})};
}

function workflowPDLCProof(backup=false,precondition=false) {
 return {...githubPRProof(backup,false),profile:'GITHUB_PDLC_'+(backup?'BACKUP_':'')+(precondition?'PREDECESSOR_V1':'V1'),
  gooseVersion:precondition?20261029000200:20261029000300,
  ...(precondition?{workflowPDLCAbsent:true,database:'control_plane',oldClaimSessions:0,
   ...Object.fromEntries(['activeRuntimeRuns','activeRunNodes','activeSessionTurns','claimedRuntimeLeases','openBuilds','pendingAdmissions','pendingPromotions','activeArchiveTasks','activeModelCatalogTasks','activeRenewalTasks'].map(key=>[key,0]))}
   :{workflowPDLCCatalog:true,workflowPDLCFunctions:14,workflowPDLCCatalogDigest})};
}

function workflowContentPageProof(backup=false,precondition=false) {
 return {...workflowPDLCProof(backup,false),
  profile:'WORKFLOW_CONTENT_PAGE_'+(backup?'BACKUP_':'')+(precondition?'PREDECESSOR_V1':'V1'),
  gooseVersion:precondition?20261029000300:20261030000100,
  ...(precondition?{workflowContentPagePredecessor:true,database:'control_plane',oldClaimSessions:0,
   ...Object.fromEntries(['activeRuntimeRuns','activeRunNodes','activeSessionTurns','claimedRuntimeLeases','openBuilds','pendingAdmissions','pendingPromotions','activeArchiveTasks','activeModelCatalogTasks','activeRenewalTasks'].map(key=>[key,0]))}
   :{workflowContentPageCatalog:true,workflowPDLCCatalogDigest:workflowContentPageCatalogDigest})};
}

function personalCredentialsProof(backup=false,precondition=false) {
 const graph=personalCredentialsPurgeGraph;
 return {...platformOIDCProof(backup,false),
  profile:'PERSONAL_INTEGRATION_CREDENTIALS_'+(backup?'BACKUP_':'')+(precondition?'PREDECESSOR_V1':'V1'),
  gooseVersion:precondition?20261105000100:20261106000100,
  ...(precondition?{database:'control_plane',personalCredentialsAbsent:true,activeIntegrationInvocations:0,activeIntegrationConnectionTests:0,
   oldClaimSessions:0,...Object.fromEntries(['activeRuntimeRuns','activeRunNodes','activeSessionTurns','claimedRuntimeLeases','openBuilds','pendingAdmissions','pendingPromotions','activeArchiveTasks','activeModelCatalogTasks','activeRenewalTasks'].map(key=>[key,0]))}
   :{personalCredentialsCatalog:true,personalCredentialsCatalogDigest:backup?personalCredentialsBackupCatalogDigest:personalCredentialsCatalogDigest,
    purgeNodes:graph.nodeCount,purgeEdges:graph.edgeCount,purgeNodeFingerprint:graph.nodeFingerprint,purgeEdgeFingerprint:graph.edgeFingerprint})};
}

// Synthetic037 описывает только поля текущей проверки, без цепочки прежних catalogs.
function integrationResourcePoliciesProof(backup=false, precondition=false) {
 const base={readOnly:'on',database:'control_plane',migrationTablesReady:true,authorityProofCounterReady:true,
  backupReaderSafe:true,backupReaderConfigured:backup};
 return {...base,profile:'INTEGRATION_RESOURCE_POLICIES_'+(backup?'BACKUP_':'')+(precondition?'PREDECESSOR_V2':'V2'),
  gooseVersion:precondition?20261108000100:20261109000100,
  ...(precondition?{integrationResourcePoliciesAbsent:true,...Object.fromEntries(['activeRuntimeRuns','activeRunNodes',
   'activeSessionTurns','claimedRuntimeLeases','openBuilds','pendingAdmissions','pendingPromotions','activeArchiveTasks',
   'activeModelCatalogTasks','activeRenewalTasks','oldClaimSessions','activeIntegrationInvocations',
   'activeIntegrationConnectionTests','activePersonalCredentialTests'].map(key=>[key,0]))}
   :{integrationPolicyColumns:true,integrationPolicyConstraints:true,integrationPolicyFunctions:true,
     integrationPolicyGuards:true,integrationPolicyPrivileges:true,workspaceGuards:true,backupReaderReady:backup})};
}

function authorityProofCounterProof(backup=false,precondition=false) {
 const previous={...personalCredentialsProof(backup,false),gooseVersion:20261107000100,
  personalCredentialsCatalogDigest:jiraCreateFieldsCatalog[backup?'backup':'normal']};
 return {...previous,profile:'AUTHORITY_PROOF_COUNTER_'+(backup?'BACKUP_':'')+(precondition?'PREDECESSOR_V1':'V1'),
  gooseVersion:precondition?20261107000100:20261108000100,
  ...(precondition?{authorityProofCounterAbsent:true,database:'control_plane',...Object.fromEntries(['activeRuntimeRuns','activeRunNodes',
   'activeSessionTurns','claimedRuntimeLeases','openBuilds','pendingAdmissions','pendingPromotions','activeArchiveTasks',
   'activeModelCatalogTasks','activeRenewalTasks','oldClaimSessions','activeIntegrationInvocations',
   'activeIntegrationConnectionTests','activePersonalCredentialTests'].map(key=>[key,0]))}
   :{authorityProofCounterCatalog:true,authorityProofCounterCatalogDigest:authorityProofCounterCatalog[backup?'backup':'normal']})};
}

function platformOIDCProof(backup=false,precondition=false) {
 return {...workflowContentPageProof(backup,false),
  profile:'PLATFORM_OIDC_IDENTITY_'+(backup?'BACKUP_':'')+(precondition?'PREDECESSOR_V1':'V1'),
  gooseVersion:precondition?20261030000100:20261105000100,
  ...(precondition?{platformOIDCAbsent:true,database:'control_plane',oldClaimSessions:0,
   ...Object.fromEntries(['activeRuntimeRuns','activeRunNodes','activeSessionTurns','claimedRuntimeLeases','openBuilds','pendingAdmissions','pendingPromotions','activeArchiveTasks','activeModelCatalogTasks','activeRenewalTasks'].map(key=>[key,0]))}
   :{platformOIDCCatalog:true,platformOIDCCatalogDigest:backup?platformOIDCIdentityBackupCatalogDigest:platformOIDCIdentityCatalogDigest})};
}

function githubPRProof(backup=false,precondition=false) {
 return {...githubAutonomousProof(backup,false),
  profile:'GITHUB_PR_COLLABORATION_'+(backup?'BACKUP_':'')+(precondition?'PREDECESSOR_V1':'V1'),
  gooseVersion:precondition?20261029000100:20261029000200,
  ...(precondition?{githubPRWritePredecessor:true,database:'control_plane',oldClaimSessions:0,
   ...Object.fromEntries(['activeRuntimeRuns','activeRunNodes','activeSessionTurns','claimedRuntimeLeases','openBuilds','pendingAdmissions','pendingPromotions','activeArchiveTasks','activeModelCatalogTasks','activeRenewalTasks'].map(key=>[key,0]))}:{githubPRCatalog:true,githubAutonomousWrites:true})};
}
function cli(t, profile = 'outbox-index', sourceCase = '', componentCase = false) {
  const config=immutableMigrationProfile(profile),version=config.version,sqlFile=config.file,annotation=config.annotation;
  const dir=mkdtempSync('/tmp/cp-immutable-migration-');chmodSync(dir,0o700);t.after(()=>rmSync(dir,{recursive:true,force:true}));
  const repo=join(dir,'source'), migrations=join(repo,'services/internal/control-plane/cmd/cli/migrations');
  mkdirSync(migrations,{recursive:true,mode:0o755});chmodSync(repo,0o755);
  for(const name of config.requiredMigrations??[sqlFile]) if(sourceCase!=='missing-chain'||name!==config.requiredMigrations[0]) writeFileSync(join(migrations,name),'-- Синтетический source-only migration fixture\n',{mode:0o644});
  if(sourceCase==='future') writeFileSync(join(migrations,['ssh-compose','workspace-volume-ssh'].includes(profile)?'20261027000200_future_ssh.sql':'20261027000000_future_workflow.sql'),'-- Будущий неподтверждённый профиль\n',{mode:0o644});
  const bundleDirectory=join(repo,'deploy/k8s/base/platform-state');mkdirSync(bundleDirectory,{recursive:true,mode:0o755});
  writeFileSync(join(bundleDirectory,'ca-bundles.yaml'),readFileSync(new URL('../../deploy/k8s/base/platform-state/ca-bundles.yaml',import.meta.url)),{mode:0o644});
  const release=join(repo,'tools/release');mkdirSync(release,{recursive:true,mode:0o755});
  for(const file of [config.preconditionFile,...(config.postconditionFile?[config.postconditionFile]:[])]) writeFileSync(join(release,file),readFileSync(new URL('./'+file,import.meta.url)),{mode:0o644});
  readableSourceFixture(repo);
  const git=(...args)=>execFileSync('git',['-C',repo,...args],{stdio:['ignore','pipe','pipe']}).toString().trim();
  git('init','-q');git('remote','add','origin','https://github.com/codex-k8s/kodex.git');git('add','.');
  git('-c','user.name=Fixture','-c','user.email=fixture@example.invalid','commit','-qm','Оснастка');
  const revision=git('rev-parse','HEAD'), render=join(dir,'render.json');let plan=join(dir,'plan.json'), evidence=join(dir,'evidence.jsonl');
  const image=publication(revision), publicationPlan=join(dir,'publication-plan.json'), publicationEvidence=join(dir,'publication-evidence.jsonl');
  write(render,base());write(publicationPlan,image.publicationPlan);
  writeFileSync(publicationEvidence,image.publicationEvidence.map(row=>JSON.stringify(row)).join('\n')+'\n',{mode:0o600});
  const deployment={apiVersion:'apps/v1',kind:'Deployment',metadata:{uid:'anchor',resourceVersion:'7',generation:1,name:'control-plane',namespace:'kodex-system',
    labels:{'app.kubernetes.io/name':'control-plane','app.kubernetes.io/part-of':'kodex','kodex.dev/environment':'staging','kodex.dev/local-profile':'stable'}},
    spec:{replicas:2,template:{spec:{containers:[{name:'control-plane',image:`registry.local.kodex/kodex/control-plane@${digest}`}]}}},
    status:{observedGeneration:1,replicas:2,updatedReplicas:2,readyReplicas:2,availableReplicas:2}};
  if(['workspace-archive-abi','workspace-unbound-stop'].includes(profile)){
    delete deployment.metadata.labels['kodex.dev/local-profile'];
    deployment.metadata.labels['kodex.dev/environment']='production';deployment.metadata.labels['kodex.dev/profile']='web-only';
    const portableBase=base();Object.assign(portableBase.metadata.labels,{'kodex.dev/environment':'production','kodex.dev/profile':'web-only','app.kubernetes.io/part-of':'kodex'});
    delete portableBase.metadata.labels['kodex.dev/local-profile'];
    portableBase.spec.template.spec.containers[0].env.push({name:'OTEL_SDK_DISABLED',value:'true'});write(render,portableBase);
    deployment.spec.replicas=3;for(const key of ['replicas','updatedReplicas','readyReplicas','availableReplicas'])deployment.status[key]=3;
  }
  const pair=componentCase?componentPublicationFixture(revision):undefined;
  const componentFile=join(dir,'component.json'),targetFile=join(dir,'target.json');
  if(pair){write(componentFile,pair.value);write(targetFile,pair.target);Object.assign(deployment,pair.deployments[0]);}
  const state=join(dir,'state.json');write(state,{deployment,calls:[],mode:'',dependencyVersion:'1',namespaceUID:pair?.value.namespaceUID??'namespace',
    ...(pair?{pair:true,controller:pair.deployments[1],gateway:pair.deployments[2],installation:pair.installation,nodes:pair.nodes,clusterUID:pair.value.clusterUID}:{})});
  const executable=join(dir,'kubectl');
  writeFileSync(executable,`#!/usr/bin/env node
const fs=require('fs'),path=${JSON.stringify(state)},journalDirectory=${JSON.stringify(dir)},s=JSON.parse(fs.readFileSync(path)),a=process.argv.slice(2);
const journal=journalDirectory+'/'+(s.retry?'retry-evidence.jsonl':'evidence.jsonl');
s.calls.push(a);const save=()=>fs.writeFileSync(path,JSON.stringify(s));const out=x=>{save();process.stdout.write(JSON.stringify(x));};
const fail=()=>{save();process.exit(1);};
const inventory=()=>{
 const items=[];
 for(const app of [s.deployment,s.controller,s.gateway].filter(Boolean)){
  const name=app.metadata.name,rs='rs-'+name;
  items.push({kind:'ReplicaSet',metadata:{name:rs,namespace:'kodex-system',uid:rs,ownerReferences:[{kind:'Deployment',uid:app.metadata.uid,controller:true}]}});
  for(let i=0;i<app.spec.replicas;i++)items.push({kind:'Pod',metadata:{name:name+'-'+i,namespace:'kodex-system',uid:name+'-'+i,labels:{'app.kubernetes.io/name':name},ownerReferences:[{kind:'ReplicaSet',uid:rs,controller:true}]},spec:app.spec.template.spec,
   status:{phase:'Running',conditions:[{type:'Ready',status:'True'}],containerStatuses:app.spec.template.spec.containers.map(c=>({name:c.name,ready:true,imageID:c.image}))}});
 }
 for(const job of [s.bootstrapJob,s.checkJob,s.previousCheckJob,s.previousJob,s.job].filter(Boolean))items.push({kind:'Job',...job});
 for(const pod of [s.bootstrapPod,s.checkPod,s.previousCheckPod,s.previousPod,s.pod].filter(Boolean))items.push({kind:'Pod',...pod,metadata:{name:pod.metadata.uid,...pod.metadata}});
 items.push(...(s.extraServingInventory??[]));return items;
};
if(a.includes('patch')&&a.some(v=>v.startsWith('--patch-file='))){
 const path=a.find(v=>v.startsWith('--patch-file=')).slice(13);
 if(path==='/dev/stdin'||!fs.lstatSync(path).isFile()||(fs.statSync(path).mode&0o777)!==0o600||(fs.statSync(require('path').dirname(path)).mode&0o777)!==0o700)fail();
 s.patchPaths??=[];s.patchPaths.push(path);
 const name=a[a.indexOf('deployment')+1],app=name==='control-plane'?s.deployment:s.controller;
 const p=JSON.parse(fs.readFileSync(path,'utf8'));
 if(s.realKubectl){
  const local=journalDirectory+'/pair-before.json';fs.writeFileSync(local,JSON.stringify({apiVersion:'apps/v1',kind:'Deployment',...app}),{mode:0o600});
  try {const checked=JSON.parse(require('child_process').execFileSync(s.realKubectl,['patch','--local','-f',local,'--type=json','--patch-file='+path,'-o','json'],{stdio:['ignore','pipe','pipe']}));require('assert').deepStrictEqual(checked.spec,p[3].value);}
  catch(error){s.realPatchError=String(error.stderr??error.message);save();throw error;}
  finally {fs.unlinkSync(local);}
 }
 if(p[0].value!==app.metadata.uid||p[1].value!==app.metadata.resourceVersion||JSON.stringify(p[2].value)!==JSON.stringify(app.spec))fail();
 if(a.includes('--dry-run=server')){if(s.mode==='pair-dry-run-fail')fail();out(app);}
 else {
  const events=fs.readFileSync(journal,'utf8').trim().split('\\n').map(JSON.parse);if(!['PAIR_STOP_INTENT','PAIR_HANDOFF_INTENT','RESUME_INTENT','PAIR_RESUME_INTENT'].includes(events.at(-1).type))fail();
  if(s.mode==='pair-actual-fail'||(s.mode==='pair-before-effect'&&events.at(-1).type==='PAIR_HANDOFF_INTENT'))fail();
  app.spec=p[3].value;app.metadata.resourceVersion=String(Number(app.metadata.resourceVersion)+1);app.metadata.generation++;
  app.status={observedGeneration:app.metadata.generation,...Object.fromEntries(['replicas','updatedReplicas','readyReplicas','availableReplicas'].map(key=>[key,app.spec.replicas]))};
  if(s.mode==='pair-lost-ack'&&name==='control-plane'&&app.spec.replicas===0&&!s.lost){s.lost=true;fail();}out(app);
 }
}else if(a.includes('patch')){
 const events=fs.readFileSync(journal,'utf8').trim().split('\\n').map(JSON.parse);if(!['STOP_INTENT','RESUME_INTENT'].includes(events.at(-1).type))fail();
 const p=JSON.parse(a[a.indexOf('-p')+1]);if(s.mode==='cas'||p[0].value!==s.deployment.metadata.uid||p[1].value!==s.deployment.metadata.resourceVersion)fail();
 if(p[2].value!==s.deployment.spec.replicas)fail();s.deployment.spec.replicas=p[3].value;
 if(p[4].op!=='add')fail();
 if(p[4].path==='/metadata/annotations')s.deployment.metadata.annotations=p[4].value;
 else {
  const tokens=p[4].path.split('/');
  if(tokens.length!==4||tokens[1]!=='metadata'||tokens[2]!=='annotations'||!s.deployment.metadata.annotations)fail();
  s.deployment.metadata.annotations[tokens[3].replaceAll('~1','/').replaceAll('~0','~')]=p[4].value;
 }
 s.deployment.metadata.resourceVersion=String(Number(s.deployment.metadata.resourceVersion)+1);s.deployment.metadata.generation++;
 s.deployment.status={observedGeneration:s.deployment.metadata.generation,...Object.fromEntries(['replicas','updatedReplicas','readyReplicas','availableReplicas'].map(key=>[key,p[3].value]))};
 if(s.mode==='stop-crash'&&p[3].value===0){save();process.kill(process.ppid,'SIGKILL');process.exit(1);}
 if((s.mode==='stop-lost-ack'&&p[3].value===0)||(s.mode==='resume-lost-ack'&&p[3].value===2))fail();out(s.deployment);
}else if(a.includes('create')){
 const events=fs.readFileSync(journal,'utf8').trim().split('\\n').map(JSON.parse);
 const job=JSON.parse(fs.readFileSync(0,'utf8')),check=job.spec.template.spec.containers[0].args[0]==='check';
 if(events.at(-1).type!==(check?'CHECK_CREATE_INTENT':'CREATE_INTENT'))fail();
 job.metadata.uid=check?'check-created'+(s.retry?'-2':''):s.retry?'created-attempt2':'created';
 job.status={succeeded:1,completionTime:new Date().toISOString(),conditions:[{type:'Complete',status:'True'}]};
 const pod={metadata:{uid:'pod-'+job.metadata.uid,namespace:'kodex-system',labels:job.spec.template.metadata.labels,ownerReferences:[{kind:'Job',name:job.metadata.name,uid:job.metadata.uid,controller:true}]},spec:job.spec.template.spec,
 status:{phase:'Succeeded',initContainerStatuses:[{name:'wait-for-postgresql',restartCount:0,state:{terminated:{exitCode:0}}}],
 containerStatuses:[{name:'migrate',restartCount:0,imageID:job.spec.template.spec.containers[0].image,state:{terminated:{exitCode:0}}}]}};
 if(s.mode===(check?'check-fail':'main-fail')){job.status={failed:1,conditions:[{type:'Failed',status:'True'}]};pod.status.phase='Failed';pod.status.containerStatuses[0].state.terminated.exitCode=1;}
 if(check&&s.mode==='check-running'){job.status={active:1};pod.status.phase='Pending';pod.status.initContainerStatuses=[];pod.status.containerStatuses[0].state={waiting:{}};}
 if(check){s.checkJob=job;s.checkPod=pod;}else{s.job=job;s.pod=pod;if(s.pair&&job.status.succeeded===1)s.schemaMigrated=true;}
 if(s.mode===(check?'check-lost-ack':'lost-ack'))fail();out(job);
}else if(a.includes('namespace')){
 save();if(a.includes('kube-system'))process.stdout.write(JSON.stringify({metadata:{uid:s.clusterUID??'cluster'}}));else process.stdout.write(s.namespaceUID);
}else if(a.includes('bundles.trust.cert-manager.io')){save();process.stdout.write('bundle-uid|1|'+JSON.stringify(s.bundleSpec??{sources:[{secret:{name:'kodex-installation-ca',key:'tls.crt'}}],target:{namespaceSelector:{matchLabels:{'kubernetes.io/metadata.name':'kodex-system'}},configMap:{key:'ca.pem'}}}));
}else if(a.includes('nodes'))out({items:s.nodes});
else if(a.includes('replicasets,pods,jobs')&&a.some(v=>v.startsWith('jsonpath='))){
 const rows=inventory().map(r=>[r.kind,r.metadata.name,r.metadata.uid,r.metadata.labels?.['app.kubernetes.io/name']??'',r.metadata.namespace,JSON.stringify(r.metadata.ownerReferences??[])].join('\\t'));
 save();process.stdout.write(rows.join('\\n')+'\\n');
}else if(a.includes('pod')&&a.some(v=>v==='jsonpath={@}')){
 const name=a[a.indexOf('pod')+1],pod=inventory().find(r=>r.kind==='Pod'&&r.metadata.name===name);if(pod)out(pod);else{save();process.stdout.write('');}
}else if(a.includes('job')&&a.some(v=>v==='jsonpath={@}')){
 const name=a[a.indexOf('job')+1],job=inventory().find(r=>r.kind==='Job'&&r.metadata.name===name);if(job)out(job);else{save();process.stdout.write('');}
}
else if(a.includes('configmap')&&a.includes('kodex-installation-profile'))out(s.installation);
else if(a.includes('configmap')){save();process.stdout.write('ca-uid|'+s.dependencyVersion+'|'+(s.caLabel??'control-plane-postgresql-ca')+'|'+JSON.stringify([{apiVersion:'trust.cert-manager.io/v1alpha1',kind:'Bundle',name:'control-plane-postgresql-ca',controller:true,uid:s.caOwner??'bundle-uid'}]));
}else if(a.includes('exec')){const sql=fs.readFileSync(0,'utf8');if(!a.includes('env')||!a.includes('--host=/var/run/postgresql')||!a.includes('--port=5432')||!a.includes('--no-password')||a[a.indexOf('-c')+1]!=='postgresql'||a[a.indexOf('env')+1]!=='-i')fail();if(sql.includes('pg_catalog.pg_control_system()')){s.backendReads=(s.backendReads??0)+1;out({systemIdentifier:'18446744073709551615',databaseOID:s.backendChangeAt&&s.backendReads>=s.backendChangeAt?'2':'1',database:'control_plane',port:'5432',serverAddress:null,serverPort:null,...s.backend});return;}if(!sql.includes('BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;')||!sql.includes('ROLLBACK;'))fail();if(sql.includes('WORKSPACE_UNBOUND_STOP_PREDECESSOR_V1')){out({profile:'WORKSPACE_UNBOUND_STOP_PREDECESSOR_V1',database:'control_plane',readOnly:'on',gooseVersion:s.schemaMigrated?20261113000100:20261112000100,unboundStopAbsent:!s.schemaMigrated,workspaceGuardPredecessor:!s.schemaMigrated,activeRuntimeLeases:0,oldClaimSessions:s.deployment.spec.replicas===0?0:3,...Object.fromEntries(['activeRuntimeRuns','activeRunNodes','activeSessionTurns','claimedRuntimeLeases','openBuilds','pendingAdmissions','pendingPromotions','activeArchiveTasks','activeModelCatalogTasks','activeRenewalTasks'].map(key=>[key,0])),...s.precondition});}else if(sql.includes('WORKSPACE_UNBOUND_STOP_V1')){out({profile:'WORKSPACE_UNBOUND_STOP_V1',database:'control_plane',readOnly:'on',gooseVersion:20261113000100,workspaceGuardReady:true,receiptGuardReady:true,receiptTableReady:true,receiptTriggerReady:true,archiveGuardPreserved:true,...s.postcondition});}else if(sql.includes('WORKSPACE_ARCHIVE_ABI5_PREDECESSOR_V1')){out({profile:'WORKSPACE_ARCHIVE_ABI5_PREDECESSOR_V1',database:'control_plane',readOnly:'on',gooseVersion:20261111000200,archiveGuardPredecessor:true,activeRuntimeLeases:0,oldClaimSessions:s.deployment.spec.replicas===0?0:3,...Object.fromEntries(['activeRuntimeRuns','activeRunNodes','activeSessionTurns','claimedRuntimeLeases','openBuilds','pendingAdmissions','pendingPromotions','activeArchiveTasks','activeModelCatalogTasks','activeRenewalTasks'].map(key=>[key,0])),...s.precondition});}else if(sql.includes('WORKSPACE_ARCHIVE_ABI5_V1')){out({profile:'WORKSPACE_ARCHIVE_ABI5_V1',database:'control_plane',readOnly:'on',gooseVersion:20261112000100,archiveGuardReady:true,archiveTriggerReady:true,...s.postcondition});}else if(sql.includes('ARTIFACT_OPTIONAL_ANTIVIRUS_PREDECESSOR_V1')){out({profile:'ARTIFACT_OPTIONAL_ANTIVIRUS_PREDECESSOR_V1',readOnly:'on',database:'control_plane',gooseVersion:20261109000100,artifactOptionalAntivirusAbsent:true,receiptConstraintsReady:true,oldClaimSessions:s.deployment.spec.replicas===0?0:2,...Object.fromEntries(['activeRuntimeRuns','activeRunNodes','activeSessionTurns','claimedRuntimeLeases','openBuilds','pendingAdmissions','pendingPromotions','activeArchiveTasks','activeModelCatalogTasks','activeRenewalTasks','activeIntegrationInvocations','activeIntegrationConnectionTests','activePersonalCredentialTests'].map(key=>[key,0])),...s.precondition});}else if(sql.includes('ARTIFACT_OPTIONAL_ANTIVIRUS_V1')){out({profile:'ARTIFACT_OPTIONAL_ANTIVIRUS_V1',readOnly:'on',database:'control_plane',gooseVersion:20261110000100,constraintsValidated:true,explicitNoScanReceipt:true,noForgedClean:true,realScanReceipt:true,noAbsentReceipt:true,...s.postcondition});}else if(sql.includes('INTEGRATION_RESOURCE_POLICIES_')){out({...${JSON.stringify(integrationResourcePoliciesProof(profile==='integration-resource-policies-backup',true))},...(sql.includes('INTEGRATION_RESOURCE_POLICIES_BACKUP_PREDECESSOR_V2')||sql.includes('INTEGRATION_RESOURCE_POLICIES_PREDECESSOR_V2')?{oldClaimSessions:s.deployment.spec.replicas===0?0:2,...s.precondition}:${JSON.stringify(integrationResourcePoliciesProof(profile==='integration-resource-policies-backup'))}),...s.postcondition});}else if(sql.includes('AUTHORITY_PROOF_COUNTER_')){out({...${JSON.stringify(authorityProofCounterProof(profile==='authority-proof-counter-backup',true))},...(sql.includes('AUTHORITY_PROOF_COUNTER_BACKUP_PREDECESSOR_V1')||sql.includes('AUTHORITY_PROOF_COUNTER_PREDECESSOR_V1')?{oldClaimSessions:s.deployment.spec.replicas===0?0:2,...s.precondition}:${JSON.stringify(authorityProofCounterProof(profile==='authority-proof-counter-backup',false))}),...s.postcondition});}else if(sql.includes('PERSONAL_INTEGRATION_CREDENTIALS_')){out({...${JSON.stringify(personalCredentialsProof(profile==='personal-credentials-backup',true))},...(sql.includes('PERSONAL_INTEGRATION_CREDENTIALS_BACKUP_PREDECESSOR_V1')||sql.includes('PERSONAL_INTEGRATION_CREDENTIALS_PREDECESSOR_V1')?{oldClaimSessions:s.deployment.spec.replicas===0?0:2,...s.precondition}:${JSON.stringify(personalCredentialsProof(profile==='personal-credentials-backup',false))}),...s.postcondition});}else if(sql.includes('PLATFORM_OIDC_IDENTITY_')){out({...${JSON.stringify(platformOIDCProof(profile==='platform-oidc-identity-backup',true))},...(sql.includes('PLATFORM_OIDC_IDENTITY_BACKUP_PREDECESSOR_V1')||sql.includes('PLATFORM_OIDC_IDENTITY_PREDECESSOR_V1')?{oldClaimSessions:s.deployment.spec.replicas===0?0:2,...s.precondition}:${JSON.stringify(platformOIDCProof(profile==='platform-oidc-identity-backup',false))}),...s.postcondition});}else if(sql.includes('WORKFLOW_CONTENT_PAGE_')){out({...${JSON.stringify(workflowContentPageProof(profile==='workflow-content-page-backup',true))},...(sql.includes('WORKFLOW_CONTENT_PAGE_BACKUP_PREDECESSOR_V1')||sql.includes('WORKFLOW_CONTENT_PAGE_PREDECESSOR_V1')?{oldClaimSessions:s.deployment.spec.replicas===0?0:2,...s.precondition}:${JSON.stringify(workflowContentPageProof(profile==='workflow-content-page-backup',false))}),...s.postcondition});}else if(sql.includes('GITHUB_PDLC_')){out({...${JSON.stringify(workflowPDLCProof(profile==='workflow-pdlc-backup',true))},...(sql.includes('PREDECESSOR_V1')?{oldClaimSessions:s.deployment.spec.replicas===0?0:2,...s.precondition}:${JSON.stringify(workflowPDLCProof(profile==='workflow-pdlc-backup',false))}),...s.postcondition});}else if(sql.includes('GITHUB_PR_COLLABORATION_')){out({...${JSON.stringify(githubPRProof(profile==='github-pr-backup',true))},...(sql.includes('PREDECESSOR_V1')?{oldClaimSessions:s.deployment.spec.replicas===0?0:2,...s.precondition}:${JSON.stringify(githubPRProof(profile==='github-pr-backup',false))}),...(!sql.includes('PREDECESSOR_V1')?s.postcondition:{})});}else if(sql.includes('GITHUB_AUTONOMOUS_PDLC_')){out({...${JSON.stringify(githubAutonomousProof(profile==='github-autonomous-backup',true))},...(sql.includes('PREDECESSOR_V1')?{oldClaimSessions:s.deployment.spec.replicas===0?0:2,...s.precondition}:${JSON.stringify(githubAutonomousProof(profile==='github-autonomous-backup',false))}),...(!sql.includes('PREDECESSOR_V1')?s.postcondition:{})});}else if(sql.includes('workspaceVolumeSSHAbsent')){out({...${JSON.stringify(serverWorkflowProof())},workspaceVolumeSSHAbsent:true,sshComposeAbsent:true,oldClaimSessions:s.deployment.spec.replicas===0?0:2,...Object.fromEntries(['activeRuntimeRuns','activeRunNodes','activeSessionTurns','claimedRuntimeLeases','openBuilds','pendingAdmissions','pendingPromotions','activeArchiveTasks','activeModelCatalogTasks','activeRenewalTasks'].map(key=>[key,0])),...s.precondition});}else if(sql.includes('WORKSPACE_VOLUME_SSH_V1')){out({...${JSON.stringify(workspaceVolumeSSHProof())},...s.postcondition});}else if(sql.includes('sshComposeAbsent')){out({...${JSON.stringify(serverWorkflowProof())},sshComposeAbsent:true,oldClaimSessions:s.deployment.spec.replicas===0?0:2,activeRuntimeRuns:0,activeRunNodes:0,activeSessionTurns:0,claimedRuntimeLeases:0,openBuilds:0,pendingAdmissions:0,pendingPromotions:0,activeArchiveTasks:0,activeModelCatalogTasks:0,activeRenewalTasks:0,...s.precondition});}else if(sql.includes('sshComposeProfile')){out({...${JSON.stringify(sshComposeProof())},...s.postcondition});}else if(sql.includes("'reviewQAEvidenceAbsent'")){out({...${JSON.stringify(reviewQAEvidenceProof())},gooseVersion:20261026001300,reviewQAEvidenceFunctionCount:4,reviewQAEvidenceAbsent:true,oldClaimSessions:s.deployment.spec.replicas===0?0:2,...Object.fromEntries(['activeRuntimeRuns','activeRunNodes','activeSessionTurns','claimedRuntimeLeases','openBuilds','pendingAdmissions','pendingPromotions','activeArchiveTasks','activeModelCatalogTasks','activeRenewalTasks'].map(key=>[key,0])),...s.precondition});}else if(sql.includes("'reviewQAEvidenceProfile'")){out({...${JSON.stringify(reviewQAEvidenceProof())},...s.postcondition});}else if(sql.includes('workflowUpstreamReworkAbsent')){out({...${JSON.stringify(workflowExceptionContextProof())},workflowUpstreamReworkAbsent:true,oldClaimSessions:s.deployment.spec.replicas===0?0:2,...Object.fromEntries(['activeRuntimeRuns','activeRunNodes','activeSessionTurns','claimedRuntimeLeases','openBuilds','pendingAdmissions','pendingPromotions','activeArchiveTasks','activeModelCatalogTasks','activeRenewalTasks'].map(key=>[key,0])),...s.precondition});}else if(sql.includes('workflowUpstreamReworkProfile')){out({...${JSON.stringify(workflowUpstreamReworkProof())},...s.postcondition});}else if(sql.includes('workflowExceptionContextAbsent')){out({...${JSON.stringify(workflowExceptionSchemaProof(20261026001100))},workflowExceptionContextAbsent:true,oldClaimSessions:s.deployment.spec.replicas===0?0:2,activeRuntimeRuns:0,activeRunNodes:0,activeSessionTurns:0,claimedRuntimeLeases:0,openBuilds:0,pendingAdmissions:0,pendingPromotions:0,activeArchiveTasks:0,activeModelCatalogTasks:0,activeRenewalTasks:0,...s.precondition});}else if(sql.includes('workflowExceptionContextProfile')){out({...${JSON.stringify(workflowExceptionContextProof())},...s.postcondition});}else if(sql.includes("'legacyReworkProfile'")){out({...${JSON.stringify(legacyReworkProof())},...s.postcondition});}else if(sql.includes("'legacyReworkAbsent'")){out({...${JSON.stringify(serverWorkflowProof())},legacyPurgeSource:true,legacyReworkAbsent:true,oldClaimSessions:s.deployment.spec.replicas===0?0:2,...Object.fromEntries(['activeRuntimeRuns','activeRunNodes','activeSessionTurns','claimedRuntimeLeases','openBuilds','pendingAdmissions','pendingPromotions','activeArchiveTasks','activeModelCatalogTasks','activeRenewalTasks'].map(key=>[key,0])),...s.precondition});}else if(sql.includes('serverWorkflowProfile')){out({...${JSON.stringify(serverWorkflowProof())},...s.postcondition});}else if(sql.includes('runtimeColumnMutationDenied')&&!sql.includes('activeRuntimeRuns')){out({readOnly:'on',database:'control_plane',gooseVersion:20261026000200,tables:2,runtimeRoles:2,runtimeLogins:1,tableOwners:true,runtimeRolesUnprivileged:true,runtimeRead:true,runtimeMutationDenied:true,runtimeColumnMutationDenied:true,runtimeGrantOptionDenied:true,publicPrivilegesRevoked:true,ownerWrite:true,authorizationFunction:true,contextsEmpty:true,...s.postcondition});}else if(sql.includes('expiryColumn')){out({readOnly:'on',database:'control_plane',gooseVersion:20261026000100,tableOwner:'control_plane_owner',expiryColumn:true,stateConstraint:true,resolutionConstraint:true,expiryConstraint:true,dueIndex:true,immutableGuard:true,runtimeExecute:true,publicExecuteRevoked:true,...s.postcondition});}else if(sql.includes('noBodyColumns')){out({readOnly:'on',database:'control_plane',gooseVersion:20261025000200,tableOwner:'control_plane_owner',noBodyColumns:true,foreignKeys:13,deferredForeignKeys:13,guardEnabled:true,retentionConsumer:true,purgeGraphGuard:true,purgeNodes:105,purgeEdges:283,purgeNodeFingerprint:'f51a0de25bd942a250997775617eeaee',purgeEdgeFingerprint:'be6e23d9e894687a69a19e9b5777ab09',...s.postcondition});}else out({readOnly:'on',database:'control_plane',gooseVersion:${config.previousVersion},${config.emptyField}:true,oldClaimSessions:s.deployment.spec.replicas===0?0:2,activeRuntimeRuns:0,activeRunNodes:0,activeSessionTurns:0,claimedRuntimeLeases:0,openBuilds:0,pendingAdmissions:0,pendingPromotions:0,activeArchiveTasks:0,activeModelCatalogTasks:0,activeRenewalTasks:0,...s.precondition});
}else if(a.includes('kodex-postgresql-0')){save();process.stdout.write((s.pgUID??'pg-uid')+'|StatefulSet|kodex-postgresql|sts-uid|kodex-postgresql|Running|');
}else if(a.some(x=>x.startsWith('jsonpath='))){save();process.stdout.write('dependency-'+a[a.indexOf('get')+1]+'|'+s.dependencyVersion+'|'+(s.applicationOwner??'kodex'));
}else if(a.includes('deployment'))out(a[a.indexOf('deployment')+1]==='runtime-controller'?s.controller:a[a.indexOf('deployment')+1]==='control-api-gateway'?s.gateway:s.deployment);
else if(a.includes('replicasets,pods,jobs')){
 const items=[];
 for(const app of [s.deployment,s.controller,s.gateway].filter(Boolean)){
  const name=app.metadata.name,rs='rs-'+name;
  items.push({kind:'ReplicaSet',metadata:{uid:rs,ownerReferences:[{kind:'Deployment',uid:app.metadata.uid,controller:true}]}});
  for(let i=0;i<app.spec.replicas;i++)items.push({kind:'Pod',metadata:{uid:name+'-'+i,labels:{'app.kubernetes.io/name':name},ownerReferences:[{kind:'ReplicaSet',uid:rs,controller:true}]},spec:app.spec.template.spec,
   status:{phase:'Running',conditions:[{type:'Ready',status:'True'}],containerStatuses:app.spec.template.spec.containers.map(c=>({name:c.name,ready:true,imageID:c.image}))}});
 }
 for(const job of [s.bootstrapJob,s.checkJob,s.previousCheckJob,s.previousJob,s.job].filter(Boolean))items.push({kind:'Job',...job});
 for(const pod of [s.bootstrapPod,s.checkPod,s.previousCheckPod,s.previousPod,s.pod].filter(Boolean))items.push({kind:'Pod',...pod});
 items.push(...(s.extraServingInventory??[]));out({items});
}else if(a.includes('replicasets,pods')&&s.pair){
 const selector=a[a.indexOf('-l')+1],name=selector.split('=')[1].split(',')[0],app=name==='control-plane'?s.deployment:name==='runtime-controller'?s.controller:s.gateway;
 const rs='rs-'+name,items=[{kind:'ReplicaSet',metadata:{uid:rs,ownerReferences:[{kind:'Deployment',uid:app.metadata.uid,controller:true}]}}];
 for(let i=0;i<app.spec.replicas;i++)items.push({kind:'Pod',metadata:{uid:name+'-'+i,ownerReferences:[{kind:'ReplicaSet',uid:rs,controller:true}]},spec:app.spec.template.spec,
 status:{phase:'Running',conditions:[{type:'Ready',status:'True'}],containerStatuses:app.spec.template.spec.containers.map(c=>({name:c.name,ready:true,imageID:c.image}))}});
 if(!selector.includes('app.kubernetes.io/component='))for(const pod of [s.bootstrapPod,s.checkPod,s.previousCheckPod,s.pod,...(s.extraServingInventory??[]).filter(r=>r.kind==='Pod')].filter(Boolean))
  if(pod.metadata.labels?.['app.kubernetes.io/name']===name)items.push({kind:'Pod',...pod});
 out({items});
}else if(a.includes('replicasets,pods')){
 const items=[{kind:'ReplicaSet',metadata:{uid:'rs',ownerReferences:[{kind:'Deployment',uid:'anchor',controller:true}]}}];
 for(let i=0;i<s.deployment.spec.replicas;i++)items.push({kind:'Pod',metadata:{uid:'cp-'+i,ownerReferences:[{kind:'ReplicaSet',uid:'rs',controller:true}]},
 spec:s.deployment.spec.template.spec,status:{phase:'Running',conditions:[{type:'Ready',status:'True'}],containerStatuses:[{name:'control-plane',ready:true,imageID:s.deployment.spec.template.spec.containers[0].image}]}});
 out({items});
}
else if(a.includes('pods')){const selector=a[a.indexOf('-l')+1],name=selector.split('=')[1];
 const pod=name==='control-plane-migrate'?s.bootstrapPod:name===s.checkJob?.metadata.name?s.checkPod:name===s.previousCheckJob?.metadata.name?s.previousCheckPod:name===s.previousJob?.metadata.name?s.previousPod:s.pod;out({items:pod?[pod]:[]});}
else if(a.includes('jobs'))out({items:[s.checkJob,s.previousCheckJob,s.previousJob,s.job,...(s.otherJobs??[])].filter(Boolean)});
else if(a.includes('logs')){save();const check=a.some(x=>x.startsWith('job/control-plane-migration-check-'));process.stdout.write(check?(s.checkLog??'PostgreSQL connection check completed')+'\\n':'goose: current version: '+(s.logVersion??'${version}')+'\\n');}
else if(a.includes('job')){const name=a[a.indexOf('job')+1];
 const job=name==='control-plane-migrate'?s.bootstrapJob:name===s.checkJob?.metadata.name?s.checkJob:name===s.previousCheckJob?.metadata.name?s.previousCheckJob:name===s.previousJob?.metadata.name?s.previousJob:name===s.job?.metadata.name?s.job:(s.extraServingInventory??[]).find(r=>r.kind==='Job'&&r.metadata.name===name);
 if(job)out(job);else{save();if(!a.includes('--ignore-not-found=true'))process.exit(1);}}
else{save();process.exit(1);}
`,{mode:0o700});
  const run=(phase,extra=[])=>spawnSync(process.execPath,[new URL('./control-plane-migration.mjs',import.meta.url).pathname,phase,
    '--context',pair?.value.context??'k3d-kodex','--profile',profile,'--plan',plan,...(phase==='plan'?['--source',repo,'--revision',revision,'--base-render',render,
      ...(pair?['--component-publication',componentFile,'--portable-target',targetFile]:['--publication-plan',publicationPlan,'--publication-evidence',publicationEvidence])]:['--evidence',evidence]),
    ...(['apply','stop','resume','check','handoff'].includes(phase)?['--confirm','APPLY-STAGING-CP-MIGRATION']:[]),...extra],{encoding:'utf8',timeout:15000,env:{...process.env,PATH:`${dir}:${process.env.PATH}`}});
  return {run,componentFile,targetFile,pair,get plan(){return plan;},get evidence(){return evidence;},retry(){const previous={plan,evidence};plan=join(dir,'retry-plan.json');evidence=join(dir,'retry-evidence.jsonl');const value=read(state);value.retry=true;value.previousJob=value.job;value.previousPod=value.pod;value.previousCheckJob=value.checkJob;value.previousCheckPod=value.checkPod;delete value.job;delete value.pod;delete value.checkJob;delete value.checkPod;write(state,value);return ['--predecessor-plan',previous.plan,'--predecessor-evidence',previous.evidence];},publicationPlan,publicationEvidence,repo,read:()=>read(state),edit:fn=>{const value=read(state);fn(value);write(state,value);}};
}
const pass = (f,phase,status='PASS',extra=[]) => {const result=f.run(phase,extra);assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).status,status);return result;};
const failed = (f,phase) => {const result=f.run(phase);assert.notEqual(result.status,0);assert.equal(JSON.parse(result.stdout).status,'FAIL');return result;};
test('public immutable CLI stop → exact migration → resume preserves old image and never repeats effects',t=>{
  const f=cli(t);f.edit(s=>s.deployment.spec.template.spec.containers[0].image=`registry.local.kodex/kodex/control-plane@sha256:${'e'.repeat(64)}`);
  pass(f,'plan','PLANNED');pass(f,'inspect','CREATE_NOT_ATTEMPTED');pass(f,'check');pass(f,'stop','STOPPED');
  for(const phase of ['apply','inspect','apply'])pass(f,phase);
  pass(f,'resume','RESUMED');pass(f,'resume','RESUMED');pass(f,'inspect');
  const state=f.read();assert.equal(state.calls.filter(a=>a.includes('create')).length,2);assert.equal(state.calls.filter(a=>a.includes('patch')).length,2);
  assert.equal(state.deployment.spec.replicas,2);assert.equal(state.deployment.spec.template.spec.containers[0].image,read(f.plan).anchor.previousImage);
  assert.notEqual(state.deployment.spec.template.spec.containers[0].image,state.job.spec.template.spec.containers[0].image);
  assert.notEqual(f.run('stop').status,0);
  for(const args of state.calls.filter(a=>a.includes('secret')))assert.match(args.at(-1),/^jsonpath=\{\.metadata\.uid\}/);
  assert.equal(JSON.stringify(read(f.plan)).includes('stringData'),false);
});
test('public immutable CLI lost create ACK recovers readback without a second Job',t=>{
  const f=cli(t);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');f.edit(s=>s.mode='lost-ack');assert.notEqual(f.run('apply').status,0);
  pass(f,'inspect');pass(f,'apply');pass(f,'resume','RESUMED');
  assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);assert.match(readFileSync(f.evidence,'utf8'),/UNKNOWN/);
});
for(const step of ['stop','resume'])test(`public immutable CLI lost ${step} ACK is recovered without repeating PATCH`,t=>{
  const f=cli(t), key='kubectl.kubernetes.io/last-applied-configuration';
  f.edit(s=>{s.deployment.metadata.annotations={...s.deployment.metadata.annotations,[key]:'private-configuration'};});
  pass(f,'plan','PLANNED');pass(f,'check');
  if(step==='resume'){pass(f,'stop','STOPPED');pass(f,'apply');}
  f.edit(s=>s.mode=step+'-lost-ack');assert.notEqual(f.run(step).status,0);
  pass(f,'inspect');
  pass(f,step,step==='stop'?'STOPPED':'RESUMED');
  if(step==='stop'){pass(f,'apply');pass(f,'resume','RESUMED');}
  const state=f.read();
  assert.equal(state.calls.filter(a=>a.includes('patch')).length,2);
  assert.equal(state.deployment.metadata.annotations[key],'private-configuration');
  assert.doesNotMatch(JSON.stringify(state.calls)+readFileSync(f.evidence,'utf8'),/private-configuration/);
});
test('CAS rejection requires inspect before same-plan retry; foreign reservation cannot resume',t=>{
  const f=cli(t);pass(f,'plan','PLANNED');pass(f,'check');f.edit(s=>s.mode='cas');assert.notEqual(f.run('stop').status,0);
  assert.notEqual(f.run('resume').status,0);
  assert.notEqual(f.run('stop').status,0);assert.equal(f.read().calls.filter(a=>a.includes('patch')).length,1);
  pass(f,'inspect');f.edit(s=>s.mode='');pass(f,'stop','STOPPED');
  f.edit(s=>s.deployment.metadata.annotations={[annotation]:'foreign'});assert.notEqual(f.run('resume').status,0);
  assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);
});
test('foreign Job UID, wrong imageID and wrong goose proof are never PASS or create retries',t=>{
  const f=cli(t);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');pass(f,'apply');
  f.edit(s=>s.job.metadata.uid='foreign');assert.notEqual(f.run('inspect').status,0);
  f.edit(s=>{s.job.metadata.uid='created';s.pod.status.containerStatuses[0].imageID=`sha256:${'e'.repeat(64)}`;});
  let result=f.run('apply');assert.notEqual(result.status,0);assert.equal(JSON.parse(result.stdout).status,'READBACK_UNCONFIRMED');
  f.edit(s=>{s.pod.status.containerStatuses[0].imageID=s.job.spec.template.spec.containers[0].image;s.logVersion='20261025000101';});
  result=f.run('inspect');assert.notEqual(result.status,0);assert.equal(JSON.parse(result.stdout).status,'READBACK_UNCONFIRMED');
  assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);pass(f,'resume','RESUMED');
});
for(const mutate of [s=>s.deployment.metadata.uid='replacement',s=>s.deployment.metadata.resourceVersion='9',
  s=>s.dependencyVersion='2',s=>s.namespaceUID='replacement',s=>s.otherJobs=[{status:{active:1}}]]) {
  test('immutable stop rejects metadata/namespace/dependency/active Job drift before any write',t=>{
    const f=cli(t);pass(f,'plan','PLANNED');f.edit(mutate);assert.notEqual(f.run('stop').status,0);
    assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
  });
}
test('publication wrong scope rejects planning before reservation',t=>{
  const f=cli(t), p=read(f.publicationPlan);p.namespaceUID='foreign';write(f.publicationPlan,p);
  assert.notEqual(f.run('plan').status,0);assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
});
test('CA accepts actual trust-manager ownership without an application label and pins the Bundle source',t=>{
  const f=cli(t);pass(f,'plan','PLANNED');
  const ca=read(f.plan).dependencies.find(item=>item.kind==='configmap');assert.equal(ca.bundle.uid,'bundle-uid');
  for(const mutate of [s=>s.caOwner='foreign',s=>s.caLabel='foreign',s=>s.applicationOwner='foreign',
    s=>s.bundleSpec={sources:[{secret:{name:'foreign',key:'tls.crt'}}],target:{configMap:{key:'ca.pem'}}}]) {
    f.edit(mutate);assert.notEqual(f.run('stop').status,0);
    f.edit(s=>{delete s.caOwner;delete s.caLabel;delete s.applicationOwner;delete s.bundleSpec;});
  }
  assert.equal(f.read().calls.filter(a=>a.includes('patch')||a.includes('create')).length,0);
});
test('migration plan refuses an incomplete or non-stable CP rollout before any write',t=>{
  const f=cli(t);f.edit(s=>s.deployment.status.updatedReplicas=1);assert.notEqual(f.run('plan').status,0);
  f.edit(s=>{s.deployment.status.updatedReplicas=2;s.deployment.metadata.labels['kodex.dev/local-profile']='hot-reload';});
  assert.notEqual(f.run('plan').status,0);assert.equal(f.read().calls.filter(a=>a.includes('patch')||a.includes('create')).length,0);
});
test('source drift after stop denies create but does not prevent restoring the exact old application',t=>{
  const f=cli(t);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
  writeFileSync(join(f.repo,'services/internal/control-plane/cmd/cli/migrations',sqlFile),'-- changed\n');
  assert.notEqual(f.run('apply').status,0);assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);
  pass(f,'resume','RESUMED');assert.notEqual(f.run('apply').status,0);
});
test('lost create ACK pins the first observed Job UID and refuses later replacements',t=>{
  const f=cli(t);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');f.edit(s=>s.mode='lost-ack');assert.notEqual(f.run('apply').status,0);
  pass(f,'inspect');f.edit(s=>{s.job.metadata.uid='replacement';s.pod.metadata.ownerReferences[0].uid='replacement';});
  const result=f.run('inspect');assert.notEqual(result.status,0);assert.match(result.stderr,/MIGRATION_JOB_REPLACED/);
  assert.notEqual(f.run('resume').status,0);assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
});
test('resume denies active or unjoined migrator; failed terminal migration still permits old-image restore',t=>{
  const f=cli(t);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');pass(f,'apply');
  f.edit(s=>{s.job.status={active:1};s.pod.status.phase='Running';s.pod.status.containerStatuses[0].state={running:{}};});
  assert.notEqual(f.run('resume').status,0);assert.equal(f.read().deployment.spec.replicas,0);
  f.edit(s=>s.job.status={failed:1,conditions:[{type:'Failed',status:'True'}]});
  assert.notEqual(f.run('resume').status,0);assert.equal(f.read().deployment.spec.replicas,0);
  f.edit(s=>{s.pod.status.phase='Failed';s.pod.status.containerStatuses[0].state={terminated:{exitCode:1}};});
  pass(f,'resume','RESUMED');assert.equal(f.read().calls.filter(a=>a.includes('patch')).length,2);
});

test('inspect waits for exact registered running Job before serving inventory and preserves terminal foreign guard',t=>{
 const f=cli(t,'workspace-unbound-stop','',true);
 pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');pass(f,'apply');
 f.edit(s=>{
  s.job.status={active:1};s.pod.status.phase='Running';s.pod.status.containerStatuses[0].state={running:{}};
  const foreign=retainedCLIJobFixture();
  foreign.job.spec.template.spec.containers[0].args=foreign.pod.spec.containers[0].args=['unregistered-command'];
  s.extraServingInventory=[foreign.job,foreign.pod];
 });
 const before=f.read().calls.filter(a=>a.includes('patch')||a.includes('create')).length;
 const result=JSON.parse(pass(f,'inspect','RUNNING').stdout);
 assert.equal(result.cohortObservation,'WAITING_REGISTERED_JOB_TERMINAL');
 assert.equal(result.cpReady,undefined);assert.equal(result.pairReady,undefined);
 assert.equal(f.read().calls.filter(a=>a.includes('patch')||a.includes('create')).length,before);
 f.edit(s=>{s.job.metadata.uid='replacement';s.pod.metadata.ownerReferences[0].uid='replacement';});
 assert.match(f.run('inspect').stderr,/MIGRATION_JOB_REPLACED/);
 f.edit(s=>{
  s.job.metadata.uid='created';s.pod.metadata.ownerReferences[0].uid='created';
  s.job.status={succeeded:1,conditions:[{type:'Complete',status:'True'}]};s.pod.status.phase='Succeeded';
  s.pod.status.containerStatuses[0].state={terminated:{exitCode:0}};
 });
 assert.match(f.run('inspect').stderr,/STABLE_FOREIGN_SERVING_POD/);
});
test('bounded maintenance timeout leaves no implied success and readback recovery repeats no effect',async()=>{
  let ticks=0,calls=0;
  const clock={now:()=>ticks,sleep:async ms=>{ticks+=ms;},budget:500};
  await assert.rejects(waitMigrationMaintenance(()=>{calls++;return false;},v=>v,'MIGRATION_CP_STOP_TIMEOUT',clock),/STOP_TIMEOUT/);
  assert.equal(calls,3);assert.equal(ticks,500);
  assert.equal(await waitMigrationMaintenance(()=>true,v=>v,'MIGRATION_CP_STOP_TIMEOUT',clock),true);
});
test('maintenance retries only a bounded fresh POD discovery snapshot race and never foreign scope or mutations',async()=>{
 const race=()=>Error('COMPONENT_MIGRATION_POD_DISCOVERY_CHANGED');
 let ticks=0,calls=0,readyCalls=0;
 const clock={now:()=>ticks,sleep:async ms=>{ticks+=ms;},budget:2000};
 const actual=await waitMigrationMaintenance(()=>{if(++calls<=2)throw race();return {joined:true};},value=>{readyCalls++;return value.joined;},'MIGRATION_CP_STOP_TIMEOUT',clock);
 assert.equal(actual.joined,true);assert.equal(calls,3);assert.equal(readyCalls,1);assert.equal(ticks,500);
 calls=0;ticks=0;
 await assert.rejects(waitMigrationMaintenance(()=>{calls++;throw race();},()=>{throw Error('STALE_READ_ACCEPTED');},'MIGRATION_CP_STOP_TIMEOUT',clock),/POD_DISCOVERY_CHANGED/);
 assert.equal(calls,4);assert.equal(ticks,750);
 calls=0;ticks=0;
 await assert.rejects(waitMigrationMaintenance(()=>{calls++;throw race();},()=>true,'MIGRATION_CP_STOP_TIMEOUT',{...clock,budget:250}),/STOP_TIMEOUT/);
 assert.equal(calls,1);assert.equal(ticks,250);
 for(const message of ['COMPONENT_MIGRATION_POD_SCOPE_CHANGED','COMPONENT_MIGRATION_POD_INVALID','MIGRATION_PATCH_OUTCOME_UNKNOWN','COMPONENT_MIGRATION_POD_DISCOVERY_CHANGED extra']){
  calls=0;ticks=0;
  await assert.rejects(waitMigrationMaintenance(()=>{calls++;throw Error(message);},()=>true,'MIGRATION_CP_STOP_TIMEOUT',clock),error=>error.message===message);
  assert.equal(calls,1);assert.equal(ticks,0);
 }
});
test('SIGKILL after stop permits read-only inspect; mutations remain fenced by the original journal lock',t=>{
  const f=cli(t);pass(f,'plan','PLANNED');pass(f,'check');f.edit(s=>s.mode='stop-crash');
  const crashed=f.run('stop');assert.equal(crashed.signal,'SIGKILL');assert.equal(existsSync(`${f.evidence}.lock`),true);
  const observed=pass(f,'inspect');assert.equal(JSON.parse(observed.stdout).evidenceReadOnly,true);
  assert.notEqual(f.run('apply').status,0);assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);
  const pid=Number(readFileSync(`${f.evidence}.lock`,'utf8').trim());assert.throws(()=>process.kill(pid,0),{code:'ESRCH'});
  // Только локальная оснастка имитирует явное operator recovery после доказанного завершения writer.
  unlinkSync(`${f.evidence}.lock`);pass(f,'inspect');pass(f,'apply');pass(f,'resume','RESUMED');
  assert.equal(f.read().calls.filter(a=>a.includes('patch')).length,2);
});
test('check is a separately fenced read-only execution before any CP stop',t=>{
  const f=cli(t);pass(f,'plan','PLANNED');assert.notEqual(f.run('stop').status,0);
  assert.equal(f.read().calls.filter(a=>a.includes('patch')||a.includes('create')).length,0);
  pass(f,'check');pass(f,'check');const s=f.read();
  assert.equal(s.calls.filter(a=>a.includes('create')).length,1);assert.equal(s.calls.filter(a=>a.includes('patch')).length,0);
  assert.deepEqual(s.checkJob.spec.template.spec.containers[0].args,['check']);assert.equal(s.checkJob.spec.ttlSecondsAfterFinished,undefined);
  assert.equal(s.checkJob.spec.template.spec.initContainers[0].volumeMounts,undefined);
  assert.match(readFileSync(f.evidence,'utf8'),/CHECK_READBACK/);
});
test('readonly CHECK identity следует plan.id/profile, не меняя DDL name/spec/attempt budget',()=>{
 const first=planImmutableControlPlaneMigration(base(),source,()=>({revision}),'plan-one',publication());
 const same=planImmutableControlPlaneMigration(base(),source,()=>({revision}),'plan-one',publication());
 const other=planImmutableControlPlaneMigration(base(),source,()=>({revision}),'plan-two',publication());
 const legacy=planImmutableControlPlaneMigration(base(),source,()=>({revision}),'plan-one',publication(),1,'outbox-index',null);
 assert.equal(first.checkIdentity,'plan-id-v1');assert.deepEqual(first,same);
 assert.notEqual(first.checkJob.metadata.name,other.checkJob.metadata.name);assert.ok(first.checkJob.metadata.name.length<=57);
 assert.deepEqual(first.job,other.job);assert.deepEqual(first.job,legacy.job);assert.deepEqual(first.checkJob.spec,legacy.checkJob.spec);
 assert.equal(Object.hasOwn(legacy,'checkIdentity'),false);assert.equal(legacy.checkJob.metadata.name,'control-plane-migration-check-'+version);
 assert.throws(()=>planImmutableControlPlaneMigration(base(),source,()=>({revision}),'plan-one',publication(),3),/ATTEMPT_INVALID/);
});

test('новый независимый pre-STOP plan сохраняет старый PASS и создаёт только свой readonly CHECK',t=>{
 const f=cli(t,'workspace-unbound-stop','',true);pass(f,'plan','PLANNED');pass(f,'check');
 const original=read(f.plan),oldUID=f.read().checkJob.metadata.uid;
 f.edit(s=>s.checkJob.status.completionTime=new Date(Date.now()-600000).toISOString());
 assert.notEqual(f.run('stop').status,0);
 const previous=f.retry(),oldJournal=readFileSync(previous[3],'utf8');
 pass(f,'plan','PLANNED');const fresh=read(f.plan);
 assert.equal(fresh.predecessor,undefined);assert.equal(fresh.attempt,1);assert.equal(fresh.checkIdentity,'plan-id-v1');
 assert.notEqual(fresh.id,original.id);assert.notEqual(fresh.checkJob.metadata.name,original.checkJob.metadata.name);
 assert.equal(fresh.job.metadata.name,original.job.metadata.name);assert.equal(f.read().previousCheckJob.metadata.uid,oldUID);
 f.edit(s=>s.mode='check-lost-ack');assert.notEqual(f.run('check').status,0);
 const creates=f.read().calls.filter(a=>a.includes('create')).length;assert.equal(creates,2);
 pass(f,'check');pass(f,'inspect');assert.equal(f.read().calls.filter(a=>a.includes('create')).length,creates);
 f.edit(s=>s.mode='');pass(f,'stop','STOPPED');pass(f,'apply');pass(f,'handoff','STAGED');pass(f,'resume','RESUMED');
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,3);assert.equal(f.read().calls.some(a=>a.includes('delete')),false);
 assert.equal(readFileSync(previous[3],'utf8'),oldJournal);assert.equal(f.read().previousCheckJob.metadata.uid,oldUID);
});

test('fresh CHECK identity не обходит существующую DDL Job либо STOP marker',t=>{
 const completed=failedParent(t);completed.retry();const count=completed.read().calls.filter(a=>a.includes('create')).length;
 const ddl=completed.run('plan');assert.notEqual(ddl.status,0);assert.match(ddl.stderr,/MIGRATION_JOB_ALREADY_EXISTS/);
 assert.equal(completed.read().calls.filter(a=>a.includes('create')).length,count);
 const stopped=cli(t);pass(stopped,'plan','PLANNED');pass(stopped,'check');pass(stopped,'stop','STOPPED');pass(stopped,'resume','RESUMED');
 stopped.retry();const reserved=stopped.run('plan');assert.notEqual(reserved.status,0);assert.match(reserved.stderr,/MIGRATION_ANCHOR_ALREADY_RESERVED/);
 assert.equal(stopped.read().calls.filter(a=>a.includes('create')).length,1);
});

test('retained operational plan без checkIdentity читается без переписывания legacy CHECK',t=>{
 const f=cli(t);pass(f,'plan','PLANNED');const legacy=read(f.plan);
 // Офлайн fixture старого v2 плана создаётся до Job/journal, не меняя operational history.
 delete legacy.checkIdentity;legacy.checkJob.metadata.name='control-plane-migration-check-'+version;write(f.plan,legacy);
 const initial=readFileSync(f.plan,'utf8');pass(f,'check');pass(f,'inspect');pass(f,'check');
 assert.equal(readFileSync(f.plan,'utf8'),initial);assert.equal(f.read().checkJob.metadata.name,legacy.checkJob.metadata.name);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);
});

test('unknown или изменённая CHECK identity закрывается до create и не наследует legacy default',t=>{
 const f=cli(t);pass(f,'plan','PLANNED');const original=read(f.plan);
 for(const identity of [null,'','legacy','plan-id-v2',0,{},[]]){
  write(f.plan,{...original,checkIdentity:identity});assert.notEqual(f.run('check').status,0);
 }
 write(f.plan,{...original,id:'changed-plan'});assert.notEqual(f.run('check').status,0);
 const changed=structuredClone(original);changed.checkJob.metadata.name='control-plane-migration-check-'+version;
 write(f.plan,changed);assert.notEqual(f.run('check').status,0);
 assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
});
for(const mode of ['check-fail','check-running','check-lost-ack'])test(`check ${mode} never stops CP or recreates an unknown Job`,t=>{
  const f=cli(t);pass(f,'plan','PLANNED');f.edit(s=>s.mode=mode);
  const r=f.run('check');if(mode==='check-running')assert.equal(JSON.parse(r.stdout).status,'RUNNING');else assert.notEqual(r.status,0);
  if(mode==='check-lost-ack')pass(f,'inspect');
  else assert.notEqual(f.run('stop').status,0);
  f.run('check');assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);
  assert.equal(f.read().calls.filter(a=>a.includes('patch')).length,0);
});
test('historical check PASS cannot bypass replaced UID, changed image/message/init, expiry or owner activity',t=>{
  const f=cli(t);pass(f,'plan','PLANNED');pass(f,'check');
  for(const mutate of [s=>s.checkJob.metadata.uid='foreign',s=>s.checkPod.status.containerStatuses[0].imageID='sha256:foreign',
    s=>s.checkLog='goose: current version: 20261025000100',s=>s.checkPod.status.initContainerStatuses[0].state={waiting:{}},
    s=>s.checkJob.status.completionTime=new Date(Date.now()-301000).toISOString(),s=>s.precondition={activeRuntimeRuns:1},
    s=>s.precondition={indexAbsent:false},s=>s.precondition={gooseVersion:20261025000100}]) {
    const before=f.read();f.edit(mutate);assert.notEqual(f.run('stop').status,0);assert.equal(f.read().calls.filter(a=>a.includes('patch')).length,0);
    f.edit(s=>{for(const key of Object.keys(s))delete s[key];Object.assign(s,before);});
  }
});
test('after-stop readonly residual claim prevents DDL create while exact old CP can still resume',t=>{
  const f=cli(t);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');f.edit(s=>s.precondition={oldClaimSessions:1});
  assert.notEqual(f.run('apply').status,0);assert.equal(f.read().job,undefined);pass(f,'resume','RESUMED');
});
function failedParent(t) {
  const f=cli(t);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');f.edit(s=>s.mode='main-fail');
  failed(f,'apply');pass(f,'resume','RESUMED');f.edit(s=>s.mode='');return f;
}
test('explicit attempt2 requires exact failed/resumed predecessor and preserves both original Jobs and receipts',t=>{
  const f=failedParent(t), oldPlan=read(f.plan), oldJournal=readFileSync(f.evidence,'utf8'), previous=f.retry();
  const r=f.run('plan',previous);assert.equal(r.status,0,r.stderr);
  const plan=read(f.plan);assert.equal(plan.attempt,2);assert.equal(plan.predecessor.planSHA256,fingerprint(oldPlan));
  assert.equal(plan.job.metadata.name,`control-plane-migrate-${version}-attempt2`);
  pass(f,'check');pass(f,'stop','STOPPED');pass(f,'apply');pass(f,'resume','RESUMED');
  const s=f.read();assert.equal(s.previousJob.metadata.uid,'created');assert.equal(s.previousJob.status.failed,1);
  assert.equal(s.job.metadata.uid,'created-attempt2');assert.equal(readFileSync(previous[3],'utf8'),oldJournal);
  assert.equal(s.calls.some(a=>a.includes('delete')),false);
  const third=f.retry();const denied=f.run('plan',third);assert.notEqual(denied.status,0);assert.match(denied.stderr,/PREDECESSOR_SCOPE_CHANGED/);
});
test('attempt2 rejects foreign, missing, active or unjoined predecessor and changed durable receipt',t=>{
  const f=failedParent(t), previous=f.retry(), baseline=f.read();
  for(const mutate of [s=>s.previousJob.metadata.uid='foreign',s=>{delete s.previousJob;},s=>s.previousJob.status={active:1},
    s=>s.previousPod.status.containerStatuses[0].state={running:{}}]) {
    f.edit(mutate);assert.notEqual(f.run('plan',previous).status,0);f.edit(s=>Object.assign(s,baseline));
  }
  const r=f.run('plan',previous);assert.equal(r.status,0,r.stderr);
  writeFileSync(previous[3],oldJournalWithNote(readFileSync(previous[3],'utf8')));
  assert.notEqual(f.run('check').status,0);assert.equal(f.read().checkJob,undefined);
});
function oldJournalWithNote(raw) {return raw+JSON.stringify({type:'INSPECT',at:new Date().toISOString()})+'\n';}
test('failed check permits only one explicit successor before any STOP or DDL effect',t=>{
  for(const profile of ['outbox-index','project-purge-authority']) {
    const f=cli(t,profile);pass(f,'plan','PLANNED');f.edit(s=>s.mode='check-fail');failed(f,'check');
    assert.equal(f.read().deployment.spec.replicas,2);assert.equal(f.read().job,undefined);
    const oldPlan=read(f.plan),oldJournal=readFileSync(f.evidence,'utf8');f.edit(s=>s.mode='');const previous=f.retry();
    const planned=f.run('plan',previous);assert.equal(planned.status,0,planned.stderr);
    const plan=read(f.plan);assert.equal(plan.attempt,2);assert.equal(plan.predecessor.stage,'CHECK');
    assert.equal(plan.predecessor.jobUID,'check-created');assert.equal(plan.predecessor.planSHA256,fingerprint(oldPlan));
    pass(f,'check');pass(f,'stop','STOPPED');pass(f,'apply');pass(f,'resume','RESUMED');
    assert.equal(f.read().previousCheckJob.metadata.uid,'check-created');assert.equal(f.read().previousCheckJob.status.failed,1);
    assert.equal(readFileSync(previous[3],'utf8'),oldJournal);assert.equal(f.read().calls.filter(a=>a.includes('create')).length,3);
    assert.equal(f.read().calls.some(a=>a.includes('delete')),false);
    assert.notEqual(f.run('plan',f.retry()).status,0);
  }
});
test('failed check successor rejects UID, spec, marker, active processes and unexpected DDL',t=>{
  const f=cli(t);pass(f,'plan','PLANNED');f.edit(s=>s.mode='check-fail');failed(f,'check');f.edit(s=>s.mode='');
  const previous=f.retry(),baseline=f.read();
  for(const mutate of [s=>s.previousCheckJob.metadata.uid='foreign',s=>{delete s.previousCheckJob;},
    s=>s.previousCheckJob.status={active:1},s=>s.previousCheckJob.spec.template.spec.containers[0].args=['up'],
    s=>s.previousCheckPod.status.containerStatuses[0].state={running:{}},
    s=>s.previousCheckPod.metadata.ownerReferences[0].uid='foreign',
    s=>s.deployment.metadata.annotations={[immutableMigrationProfile('outbox-index').annotation]:'foreign'},
    s=>s.job={metadata:{name:read(previous[1]).job.metadata.name,uid:'unexpected-ddl'}}]) {
    f.edit(s=>{for(const key of Object.keys(s))delete s[key];Object.assign(s,structuredClone(baseline));mutate(s);});
    assert.notEqual(f.run('plan',previous).status,0);
  }
});
test('failed check with STOP intent cannot be reclassified as a harmless connection probe',t=>{
  const f=cli(t);pass(f,'plan','PLANNED');f.edit(s=>s.mode='check-fail');failed(f,'check');
  writeFileSync(f.evidence,readFileSync(f.evidence,'utf8')+JSON.stringify({type:'STOP_INTENT'})+'\n');
  assert.notEqual(f.run('plan',f.retry()).status,0);
});
test('failed check successor pins parent journal and rejects an unconfirmed failure',t=>{
  const f=cli(t);pass(f,'plan','PLANNED');f.edit(s=>s.mode='check-fail');failed(f,'check');f.edit(s=>s.mode='');
  const old=readFileSync(f.evidence,'utf8'),previous=f.retry();
  writeFileSync(previous[3],old.split('\n').filter(line=>!line.includes('CHECK_READBACK')).join('\n'));
  assert.notEqual(f.run('plan',previous).status,0);writeFileSync(previous[3],old);
  const planned=f.run('plan',previous);assert.equal(planned.status,0,planned.stderr);
  writeFileSync(previous[3],oldJournalWithNote(old));assert.notEqual(f.run('check').status,0);
  assert.equal(f.read().checkJob,undefined);
});
test('new readback supports historical v1 attempt without weakening the native init check of v2',()=>{
  const plan=makePlan();plan.version=1;delete plan.checkIdentity;delete plan.attempt;delete plan.checkJob;delete plan.job.spec.template.spec.initContainers;
  const {job,pod}=execution(plan);delete pod.spec.initContainers;pod.status.initContainerStatuses=[];
  assert.equal(migrationReadback(job,plan,`goose: current version: ${version}`,[pod]).status,'PASS');
  const modern=makePlan(),exec=execution(modern);exec.pod.spec.initContainers[0].terminationMessagePath='/dev/termination-log';
  exec.pod.spec.initContainers[0].terminationMessagePolicy='File';exec.pod.spec.initContainers[0].imagePullPolicy='IfNotPresent';
  assert.equal(migrationReadback(exec.job,modern,`goose: current version: ${version}`,[exec.pod]).status,'PASS');
});


test('repository bundle closed profile uses the same canonical immutable transport and distinct source/schema pins',()=>{
 const config=immutableMigrationProfile('repository-bundle');
 const plan=planControlPlaneMigration(base(),source,()=>({revision}),'bundle-fixture','repository-bundle',publication());
 assert.equal(plan.profile,'repository-bundle');assert.equal(plan.migrationVersion,'20261025000200');
 assert.equal(plan.job.metadata.name,'control-plane-migrate-20261025000200');
 assert.match(plan.checkJob.metadata.name,/^control-plane-migration-check-20261025000200-[a-f0-9]{12}$/);
 assert.deepEqual(plan.job.spec.template.spec.containers,makePlan().job.spec.template.spec.containers);
 assert.deepEqual(plan.job.spec.template.spec.volumes,makePlan().job.spec.template.spec.volumes);
 assert.equal(config.previousVersion,20261025000100);
 assert.throws(()=>immutableMigrationProfile('repository-bundle-v2'),/PROFILE_INVALID/);
 const {job,pod}=execution(plan);job.metadata.annotations={[config.annotation]:fingerprint(plan)};
 assert.equal(migrationReadback(job,plan,'goose: current version: 20261025000200',[pod]).status,'PASS');
 assert.equal(migrationReadback(job,plan,'goose: current version: 20261025000100',[pod]).status,'READBACK_UNCONFIRMED');
});
test('repository bundle schema proof is closed on missing/foreign ownership, bytes, retention and purge guards',()=>{
 const proof={readOnly:'on',database:'control_plane',gooseVersion:20261025000200,tableOwner:'control_plane_owner',noBodyColumns:true,foreignKeys:13,deferredForeignKeys:13,guardEnabled:true,retentionConsumer:true,purgeGraphGuard:true,purgeNodes:105,purgeEdges:283,purgeNodeFingerprint:'f51a0de25bd942a250997775617eeaee',purgeEdgeFingerprint:'be6e23d9e894687a69a19e9b5777ab09'};
 assert.equal(validRepositoryBundleMigrationPostcondition(proof),true);
 assert.equal(validRepositoryBundleMigrationPostcondition({...proof,gooseVersion:20261026000100}),false);
 assert.equal(validRepositoryBundleMigrationPostcondition({...proof,gooseVersion:20261026000100},20261026000100),true);
 assert.equal(validRepositoryBundleMigrationPostcondition({...proof,gooseVersion:20261027000100},20261027000100),false);
 for(const key of Object.keys(proof)){const missing={...proof};delete missing[key];assert.equal(validRepositoryBundleMigrationPostcondition(missing),false,key);}
 for(const [key,value] of Object.entries({gooseVersion:20261025000100,tableOwner:'postgres',noBodyColumns:false,foreignKeys:12,deferredForeignKeys:12,guardEnabled:false,retentionConsumer:false,purgeGraphGuard:false,purgeNodes:104,purgeEdges:289,purgeNodeFingerprint:'0'.repeat(32),purgeEdgeFingerprint:'0'.repeat(32)}))assert.equal(validRepositoryBundleMigrationPostcondition({...proof,[key]:value}),false,key);
});
test('repository bundle actual CLI requires schema proof and resumes old CP after known terminal failed proof',t=>{
 const f=cli(t,'repository-bundle');pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 f.edit(s=>s.postcondition={retentionConsumer:false});const bad=f.run('apply');assert.notEqual(bad.status,0);assert.match(bad.stderr,/POSTCONDITION_FAILED/);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
 f.edit(s=>delete s.postcondition);const good=pass(f,'inspect');assert.equal(JSON.parse(good.stdout).schemaPostcondition,'PASS');
 pass(f,'resume','RESUMED');assert.equal(f.read().deployment.spec.replicas,2);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
});

test('corrected postcondition revalidation is read-only and binds resumed execution, source and historical journal',t=>{
 const f=cli(t,'repository-bundle');pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 f.edit(s=>s.postcondition={purgeGraphGuard:false});assert.notEqual(f.run('apply').status,0);
 const git=(...args)=>execFileSync('git',['-C',f.repo,...args],{encoding:'utf8',stdio:['ignore','pipe','pipe']}).trim();
 const oldRevision=git('rev-parse','HEAD');
 assert.notEqual(f.run('inspect',['--revalidate-postcondition-revision',oldRevision]).status,0);
 pass(f,'resume','RESUMED');
 const sql=join(f.repo,'tools/release/repository-bundle-migration-postcondition.sql');
 writeFileSync(sql,readFileSync(sql,'utf8')+'\n-- Исправленная проверка в отдельной ревизии.\n',{mode:0o644});
 git('add','.');git('-c','user.name=Fixture','-c','user.email=fixture@example.invalid','commit','-qm','Исправить checker');
 const revision=git('rev-parse','HEAD'),args=['--revalidate-postcondition-revision',revision];
 const original=f.run('inspect');assert.notEqual(original.status,0);assert.match(original.stderr,/POSTCONDITION_SOURCE_CHANGED/);
 const journal=readFileSync(f.evidence),planBytes=readFileSync(f.plan);
 assert.notEqual(f.run('inspect',['--revalidate-postcondition-revision',oldRevision]).status,0);
 assert.notEqual(f.run('apply',args).status,0);
 assert.notEqual(f.run('inspect',args).status,0); // Исправленный текст не отменяет FAIL фактического proof.
 f.edit(s=>delete s.postcondition);
 const result=f.run('inspect',args);assert.equal(result.status,0,result.stderr);const proof=JSON.parse(result.stdout);
 assert.equal(proof.status,'PASS');assert.equal(proof.evidenceReadOnly,true);assert.equal(proof.schemaPostcondition,'PASS');
 assert.equal(proof.revalidation.sourceRevision,revision);assert.equal(proof.revalidation.originalPlanSHA256,fingerprint(read(f.plan)));
 assert.equal(proof.revalidation.originalSQLSHA256,read(f.plan).postconditionSQLSHA256);
 assert.notEqual(proof.revalidation.sqlSHA256,proof.revalidation.originalSQLSHA256);
 assert.equal(proof.revalidation.proof.purgeEdges,283);assert.equal(proof.revalidation.execution[0].podUID,'pod-created');
 f.edit(s=>s.deployment.status.readyReplicas=1);assert.notEqual(f.run('inspect',args).status,0);
 f.edit(s=>s.deployment.status.readyReplicas=2);
 f.edit(s=>s.pod.status.containerStatuses[0].imageID=`sha256:${'f'.repeat(64)}`);assert.notEqual(f.run('inspect',args).status,0);
 assert.deepEqual(readFileSync(f.evidence),journal);assert.deepEqual(readFileSync(f.plan),planBytes);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
 assert.equal(f.read().calls.filter(a=>a.includes('patch')).length,2);
 const migration=join(f.repo,'services/internal/control-plane/cmd/cli/migrations/20261025000200_repository_bundle_publications.sql');
 writeFileSync(migration,'-- Изменённый applied SQL запрещён.\n',{mode:0o644});git('add','.');
 git('-c','user.name=Fixture','-c','user.email=fixture@example.invalid','commit','-qm','Недопустимый applied SQL');
 const changed=f.run('inspect',['--revalidate-postcondition-revision',git('rev-parse','HEAD')]);
 assert.notEqual(changed.status,0);assert.match(changed.stderr,/REVALIDATION_SOURCE_INVALID/);
 assert.deepEqual(readFileSync(f.evidence),journal);
});


test('owner gate expiry profile binds exact successor schema and immutable migrator execution',()=>{
 const config=immutableMigrationProfile('owner-gate-expiry');
 const plan=planControlPlaneMigration(base(),source,()=>({revision}),'expiry-fixture','owner-gate-expiry',publication());
 assert.equal(plan.profile,'owner-gate-expiry');assert.equal(plan.migrationVersion,'20261026000100');
 assert.equal(plan.job.metadata.name,'control-plane-migrate-20261026000100');
 assert.match(plan.checkJob.metadata.name,/^control-plane-migration-check-20261026000100-[a-f0-9]{12}$/);
 assert.deepEqual(plan.job.spec.template.spec.containers,makePlan().job.spec.template.spec.containers);
 assert.deepEqual(plan.job.spec.template.spec.volumes,makePlan().job.spec.template.spec.volumes);
 assert.equal(config.previousVersion,20261025000200);
 const {job,pod}=execution(plan);job.metadata.annotations={[config.annotation]:fingerprint(plan)};
 assert.equal(migrationReadback(job,plan,'goose: current version: 20261026000100',[pod]).status,'PASS');
 assert.equal(migrationReadback(job,plan,'goose: current version: 20261025000200',[pod]).status,'READBACK_UNCONFIRMED');
});
test('owner gate expiry schema proof rejects omitted or invalid deadline guards',()=>{
 const proof={readOnly:'on',database:'control_plane',gooseVersion:20261026000100,tableOwner:'control_plane_owner',expiryColumn:true,stateConstraint:true,resolutionConstraint:true,expiryConstraint:true,dueIndex:true,immutableGuard:true,runtimeExecute:true,publicExecuteRevoked:true};
 assert.equal(validOwnerGateExpiryMigrationPostcondition(proof),true);
 for(const key of Object.keys(proof)){
   const missing={...proof};delete missing[key];assert.equal(validOwnerGateExpiryMigrationPostcondition(missing),false,key);
   assert.equal(validOwnerGateExpiryMigrationPostcondition({...proof,[key]:false}),false,key);
 }
});
test('owner gate expiry CLI requires schema proof and never repeats completed DDL after failed readback',t=>{
 const f=cli(t,'owner-gate-expiry');pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 f.edit(s=>s.postcondition={immutableGuard:false});const bad=f.run('apply');assert.notEqual(bad.status,0);assert.match(bad.stderr,/POSTCONDITION_FAILED/);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
 f.edit(s=>delete s.postcondition);const good=pass(f,'inspect');assert.equal(JSON.parse(good.stdout).schemaPostcondition,'PASS');
 pass(f,'resume','RESUMED');assert.equal(f.read().deployment.spec.replicas,2);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
});

// Для ACL-профиля схема Job и guard неизвестного create остаются теми же.
test('purge authority profile pins exact migration and retains the immutable job boundary',()=>{
 const config=immutableMigrationProfile('project-purge-authority');
 const plan=planControlPlaneMigration(base(),source,()=>({revision}),'purge-acl-fixture','project-purge-authority',publication());
 assert.equal(config.previousVersion,20261026000100);assert.equal(plan.migrationVersion,'20261026000200');
 assert.equal(plan.job.metadata.name,'control-plane-migrate-20261026000200');
 assert.match(plan.checkJob.metadata.name,/^control-plane-migration-check-20261026000200-[a-f0-9]{12}$/);
 assert.deepEqual(plan.job.spec.template.spec,makePlan().job.spec.template.spec);
 const {job,pod}=execution(plan);job.metadata.annotations={[config.annotation]:fingerprint(plan)};
 assert.equal(migrationReadback(job,plan,'goose: current version: 20261026000200',[pod]).status,'PASS');
 assert.equal(migrationReadback(job,plan,'goose: current version: 20261026000100',[pod]).status,'READBACK_UNCONFIRMED');
});
test('purge authority proof rejects missing effective ACL, column grants, privileged members and a relaxed authorizer',()=>{
 const proof={readOnly:'on',database:'control_plane',gooseVersion:20261026000200,tables:2,runtimeRoles:2,runtimeLogins:1,
   tableOwners:true,runtimeRolesUnprivileged:true,runtimeRead:true,runtimeMutationDenied:true,runtimeColumnMutationDenied:true,
   runtimeGrantOptionDenied:true,publicPrivilegesRevoked:true,ownerWrite:true,authorizationFunction:true,contextsEmpty:true};
 assert.equal(validProjectPurgeAuthorityMigrationPostcondition(proof),true);
 assert.equal(validImmutableMigrationPostcondition('project-purge-authority',proof),true);
 assert.equal(validImmutableMigrationPostcondition('unknown',proof),false);
 for(const key of Object.keys(proof)){
   const missing={...proof};delete missing[key];assert.equal(validProjectPurgeAuthorityMigrationPostcondition(missing),false,key);
   assert.equal(validProjectPurgeAuthorityMigrationPostcondition({...proof,[key]:false}),false,key);
 }
 for(const value of [0,1,1.5,Infinity]) assert.equal(validProjectPurgeAuthorityMigrationPostcondition({...proof,runtimeRoles:value}),false);
 for(const value of [0,2,1.5,Infinity]) assert.equal(validProjectPurgeAuthorityMigrationPostcondition({...proof,runtimeLogins:value}),false);
});
test('purge authority CLI keeps failed postcondition closed and resumes without repeating DDL',t=>{
 const f=cli(t,'project-purge-authority');pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 f.edit(s=>s.postcondition={runtimeColumnMutationDenied:false});const bad=f.run('apply');
 assert.notEqual(bad.status,0);assert.match(bad.stderr,/POSTCONDITION_FAILED/);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
 f.edit(s=>delete s.postcondition);const good=pass(f,'inspect');assert.equal(JSON.parse(good.stdout).schemaPostcondition,'PASS');
 pass(f,'resume','RESUMED');assert.equal(f.read().deployment.spec.replicas,2);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
});
test('expiry schema verification accepts only explicit approved successor versions',()=>{
 const proof={readOnly:'on',database:'control_plane',gooseVersion:20261026000200,tableOwner:'control_plane_owner',expiryColumn:true,
   stateConstraint:true,resolutionConstraint:true,expiryConstraint:true,dueIndex:true,immutableGuard:true,runtimeExecute:true,publicExecuteRevoked:true};
 assert.equal(validOwnerGateExpiryMigrationPostcondition(proof),false);
 assert.equal(validOwnerGateExpiryMigrationPostcondition(proof,20261026000200),true);
 assert.equal(validOwnerGateExpiryMigrationPostcondition({...proof,gooseVersion:20261026000300},20261026000300),false);
 assert.equal(validOwnerGateExpiryMigrationPostcondition({...proof,immutableGuard:false},20261026000200),false);
});

// Проверяются реальные public planner/readback и неизменная credential boundary, а не новая копия Job.
test('server workflow profile pins complete source range and retains canonical maintenance jobs',()=>{
 const config=immutableMigrationProfile('server-workflow');
 const plan=planControlPlaneMigration(base(),source,()=>({revision}),'workflow-fixture','server-workflow',publication());
 assert.equal(config.previousVersion,20261026000200);assert.equal(config.requiredMigrations.length,8);
 assert.throws(()=>config.requiredMigrations.push('foreign.sql'));
 assert.equal(plan.migrationVersion,'20261026001000');
 assert.equal(plan.job.metadata.name,'control-plane-migrate-20261026001000');
 assert.match(plan.checkJob.metadata.name,/^control-plane-migration-check-20261026001000-[a-f0-9]{12}$/);
 assert.deepEqual(plan.job.spec.template.spec,makePlan().job.spec.template.spec);
 const {job,pod}=execution(plan);job.metadata.annotations={[config.annotation]:fingerprint(plan)};
 assert.equal(migrationReadback(job,plan,'goose: current version: 20261026001000',[pod]).status,'PASS');
 assert.equal(migrationReadback(job,plan,'goose: current version: 20261026000200',[pod]).status,'READBACK_UNCONFIRMED');
});
test('server workflow proof requires schema authority every guard and exact purge graph; old profiles remain closed',()=>{
 const proof=serverWorkflowProof();assert.equal(validServerWorkflowMigrationPostcondition(proof),true);
 assert.equal(validImmutableMigrationPostcondition('server-workflow',proof),true);
 assert.equal(validProjectPurgeAuthorityMigrationPostcondition(proof),false);
 assert.equal(validRepositoryBundleMigrationPostcondition(proof,20261026001000),false);
 assert.equal(validOwnerGateExpiryMigrationPostcondition(proof,20261026001000),false);
 for(const key of Object.keys(proof)){
  const missing={...proof};delete missing[key];assert.equal(validServerWorkflowMigrationPostcondition(missing),false,key);
  assert.equal(validServerWorkflowMigrationPostcondition({...proof,[key]:false}),false,key);
 }
 for(const [key,value] of Object.entries({gooseVersion:20261026001100,workflowColumns:8,workflowGuards:4,workflowConstraints:4,
  bundleTableOwner:'postgres',bundleForeignKeys:12,bundleDeferredForeignKeys:12,workflowHelpers:3,purgeEdges:283,purgeBaselineEdges:284,purgeEdgeFingerprint:'a'.repeat(32),runtimeLogins:2})){
  assert.equal(validServerWorkflowMigrationPostcondition({...proof,[key]:value}),false,key);
 }
});
test('server workflow CLI stops checks restores exact CP and never replays DDL after a failed schema proof',t=>{
 const f=cli(t,'server-workflow');pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 f.edit(s=>s.postcondition={functionSources:false});const bad=f.run('apply');
 assert.notEqual(bad.status,0);assert.match(bad.stderr,/POSTCONDITION_FAILED/);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
 f.edit(s=>delete s.postcondition);pass(f,'inspect');pass(f,'resume','RESUMED');
 assert.equal(f.read().deployment.spec.replicas,2);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
});
test('server workflow CLI rejects partial applied schema and unbounded future or missing source before effects',t=>{
 const f=cli(t,'server-workflow');f.edit(s=>s.precondition={serverWorkflowAbsent:false});
 assert.notEqual(f.run('plan').status,0);assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
 for(const sourceCase of ['future','missing-chain']){
  const candidate=cli(t,'server-workflow',sourceCase);const result=candidate.run('plan');
  assert.notEqual(result.status,0);assert.match(result.stderr,sourceCase==='future'?/MIGRATION_NOT_SOURCE_HEAD/:/MIGRATION_SOURCE_CHAIN_INVALID/);
  assert.equal(candidate.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
 }
});

// Старый verifier010 остаётся закрытым;011 доказывает и новый профиль, и все сохранённые SERVER/ACL границы.
test('legacy rework011 requires every inherited and private schema proof without widening010',()=>{
 const proof=legacyReworkProof();assert.equal(validLegacyWorkflowReworkMigrationPostcondition(proof),true);
 assert.equal(validImmutableMigrationPostcondition('legacy-workflow-rework',proof),true);
 assert.equal(validServerWorkflowMigrationPostcondition(proof),false);
 assert.equal(validLegacyWorkflowReworkMigrationPostcondition(serverWorkflowProof()),false);
 for(const key of Object.keys(proof)){
  const absent={...proof};delete absent[key];assert.equal(validLegacyWorkflowReworkMigrationPostcondition(absent),false,key);
  assert.equal(validLegacyWorkflowReworkMigrationPostcondition({...proof,[key]:false}),false,key);
 }
 for(const [key,value] of Object.entries({gooseVersion:20261026001200,purgeEdges:285,serverPurgeEdges:283,
  serverPurgeFingerprint:'a'.repeat(32),legacyReworkProfile:'SERVER_DAG_V1',purgeEdgeFingerprint:'unknown'}))
  assert.equal(validLegacyWorkflowReworkMigrationPostcondition({...proof,[key]:value}),false,key);
});
test('legacy rework011 CLI proves predecessor010 and preserves once-only maintenance after failed postcondition',t=>{
 const f=cli(t,'legacy-workflow-rework');pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 f.edit(s=>s.postcondition={legacyTriggers:false});const failed=f.run('apply');assert.notEqual(failed.status,0);
 assert.match(failed.stderr,/POSTCONDITION_FAILED/);assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
 f.edit(s=>delete s.postcondition);pass(f,'inspect');pass(f,'resume','RESUMED');
 assert.equal(f.read().deployment.spec.replicas,2);assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
});
test('legacy rework011 refuses altered010 authority or partial011 before STOP or DDL',t=>{
 for(const field of ['legacyReworkAbsent','legacyPurgeSource','functionSources','runtimeRolesUnprivileged','purgeGraphGuard']) {
  const f=cli(t,'legacy-workflow-rework');f.edit(s=>s.precondition={[field]:false});const result=f.run('plan');
  assert.notEqual(result.status,0);assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
 }
 for(const sourceCase of ['future','missing-chain']) {
  const f=cli(t,'legacy-workflow-rework',sourceCase);assert.notEqual(f.run('plan').status,0);
  assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
 }
});


test('immutable registry owns CLI dispatch for every registered profile without caller coercion',()=>{
 for(const name of ['outbox-index','repository-bundle','owner-gate-expiry','project-purge-authority','server-workflow','legacy-workflow-rework','workflow-exception-context','workflow-upstream-rework']){
  const profile=immutableMigrationProfile(name);
  assert.equal(isImmutableMigrationProfile(name),true);
  const plan=planControlPlaneMigration(base(),source,()=>({revision}),'registry-fixture',name,publication());
  assert.equal(plan.version,2);assert.equal(plan.profile,name);assert.equal(plan.migrationVersion,profile.version);
  assert.equal(plan.job.metadata.name,'control-plane-migrate-'+profile.version);
 }
 for(const invalid of ['legacy','constructor','__proto__','future-profile',null,[],['workflow-exception-context'],{}])
  assert.equal(isImmutableMigrationProfile(invalid),false);
 assert.throws(()=>planControlPlaneMigration(base(),source,()=>({revision}),'registry-fixture','future-profile',publication()),/MIGRATION_PROFILE_INVALID/);
});

test('012 profile pins exact011 predecessor and keeps earlier schema validators closed',()=>{
 const config=immutableMigrationProfile('workflow-exception-context');
 assert.equal(config.version,'20261026001200');assert.equal(config.previousVersion,20261026001100);
 assert.equal(config.requiredMigrations.length,10);
 assert.equal(config.requiredMigrations.at(-2),'20261026001100_legacy_workflow_rework.sql');
 const proof=workflowExceptionContextProof();
 assert.equal(validWorkflowExceptionContextMigrationPostcondition(proof),true);
 assert.equal(validImmutableMigrationPostcondition('workflow-exception-context',proof),true);
 assert.equal(validServerWorkflowMigrationPostcondition(proof),false);
 assert.equal(validLegacyWorkflowReworkMigrationPostcondition(proof),false);
 assert.equal(validProjectPurgeAuthorityMigrationPostcondition(proof),false);
 for(const key of Object.keys(proof)){
  const missing={...proof};delete missing[key];
  assert.equal(validWorkflowExceptionContextMigrationPostcondition(missing),false,key);
  assert.equal(validWorkflowExceptionContextMigrationPostcondition({...proof,[key]:false}),false,key);
 }
 const before={...workflowExceptionSchemaProof(20261026001100),workflowExceptionContextAbsent:true};
 assert.equal(validWorkflowExceptionContextMigrationPrecondition(before),true);
 for(const key of Object.keys(before)){
  const missing={...before};delete missing[key];
  assert.equal(validWorkflowExceptionContextMigrationPrecondition(missing),false,key);
 }
 assert.equal(validWorkflowExceptionContextMigrationPrecondition({...before,gooseVersion:20261026001000}),false);
 assert.equal(validWorkflowExceptionContextMigrationPrecondition({...before,gooseVersion:20261026001200}),false);
 assert.equal(validWorkflowExceptionContextMigrationPostcondition({...proof,gooseVersion:20261026001100}),false);
});

test('012 actual immutable CLI requires full011 and exact helpers, then resumes without repeating DDL',t=>{
 const f=cli(t,'workflow-exception-context');
 f.edit(s=>s.precondition={legacyFunctions:false});
 assert.notEqual(f.run('plan').status,0);
 assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
 f.edit(s=>delete s.precondition);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 f.edit(s=>s.postcondition={workflowContextFunctions:false});
 assert.notEqual(f.run('apply').status,0);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
 f.edit(s=>delete s.postcondition);pass(f,'inspect');pass(f,'resume','RESUMED');
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
 assert.equal(f.read().deployment.spec.replicas,2);
});


test('013 requires full012 predecessor and exact upstream schema without reopening older validators',()=>{
 const config=immutableMigrationProfile('workflow-upstream-rework');
 assert.equal(config.version,'20261026001300');assert.equal(config.previousVersion,20261026001200);
 assert.equal(config.requiredMigrations.at(-2),'20261026001200_workflow_exception_context.sql');
 const before={...workflowExceptionContextProof(),workflowUpstreamReworkAbsent:true};
 assert.equal(validWorkflowUpstreamReworkMigrationPrecondition(before),true);
 for(const key of Object.keys(before)){
  const missing={...before};delete missing[key];
  assert.equal(validWorkflowUpstreamReworkMigrationPrecondition(missing),false,key);
 }
 const proof=workflowUpstreamReworkProof();
 assert.equal(validWorkflowUpstreamReworkMigrationPostcondition(proof),true);
 assert.equal(validImmutableMigrationPostcondition('workflow-upstream-rework',proof),true);
 for(const verify of [validServerWorkflowMigrationPostcondition,validLegacyWorkflowReworkMigrationPostcondition,validWorkflowExceptionContextMigrationPostcondition])
  assert.equal(verify(proof),false);
 for(const key of Object.keys(proof)){
  const missing={...proof};delete missing[key];
  assert.equal(validWorkflowUpstreamReworkMigrationPostcondition(missing),false,key);
  assert.equal(validWorkflowUpstreamReworkMigrationPostcondition({...proof,[key]:false}),false,key);
 }
 for(const version of [20261026001100,20261026001200,20261026001400])
  assert.equal(validWorkflowUpstreamReworkMigrationPostcondition({...proof,gooseVersion:version}),false);
});

test('013 actual CLI rejects inherited012 drift before effects and never repeats uncertain DDL',t=>{
 const f=cli(t,'workflow-upstream-rework');
 f.edit(s=>s.precondition={workflowContextFunctions:false});
 assert.notEqual(f.run('plan').status,0);
 assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
 f.edit(s=>delete s.precondition);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 f.edit(s=>s.postcondition={upstreamForeignKey:false});
 assert.notEqual(f.run('apply').status,0);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
 f.edit(s=>delete s.postcondition);pass(f,'inspect');pass(f,'resume','RESUMED');
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
 assert.equal(f.read().deployment.spec.replicas,2);
});

// Новый registry даёт014 тот же once-only maintenance lifecycle; никакой старый verifier не расширяется.
test('review QA014 is closed and all predecessor metadata are required before maintenance',t=>{
 const proof=reviewQAEvidenceProof();assert.equal(validWorkflowReviewQAEvidenceMigrationPostcondition(proof),true);
 assert.equal(validImmutableMigrationPostcondition('workflow-review-qa-evidence',proof),true);
 assert.equal(validLegacyWorkflowReworkMigrationPostcondition(proof),false);
 assert.equal(validServerWorkflowMigrationPostcondition(proof),false);
 for(const key of Object.keys(proof)) {
  const missing={...proof};delete missing[key];assert.equal(validWorkflowReviewQAEvidenceMigrationPostcondition(missing),false,key);
  assert.equal(validWorkflowReviewQAEvidenceMigrationPostcondition({...proof,[key]:false}),false,key);
 }
 for(const [key,value] of Object.entries({gooseVersion:20261026001300,reviewQAEvidenceFunctionCount:3,purgeEdges:286,purgeEdgeFingerprint:'unknown'}))
  assert.equal(validWorkflowReviewQAEvidenceMigrationPostcondition({...proof,[key]:value}),false,key);
 const config=immutableMigrationProfile('workflow-review-qa-evidence');
 assert.equal(config.previousVersion,20261026001300);assert.equal(config.requiredMigrations.length,12);
 assert.equal(isImmutableMigrationProfile('workflow-review-qa-evidence'),true);assert.equal(isImmutableMigrationProfile('unknown'),false);
 const f=cli(t,'workflow-review-qa-evidence');pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 f.edit(s=>s.postcondition={functionSources:false});assert.notEqual(f.run('apply').status,0);
 f.edit(s=>delete s.postcondition);pass(f,'inspect');pass(f,'resume','RESUMED');
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
});
test('review QA014 refuses missing012013, changed013 and partial014 without mutations',t=>{
 for(const field of ['reviewQAEvidenceAbsent','reviewQAEvidenceExactFunctions','reviewQAEvidenceFunctionSources','reviewQAEvidenceFunctionMetadata','reviewQAEvidenceFunctionACL','reviewQAEvidenceTriggers','reviewQAEvidencePurgeGuard',...Object.keys(workflowUpstreamReworkProof()).filter(key=>key!=='gooseVersion')]) {
  const f=cli(t,'workflow-review-qa-evidence');f.edit(s=>s.precondition={[field]:false});
  assert.notEqual(f.run('plan').status,0);assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
 }
 for(const sourceCase of ['future','missing-chain']) {
  const f=cli(t,'workflow-review-qa-evidence',sourceCase);assert.notEqual(f.run('plan').status,0);
  assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
 }
});


// Actual015 и обратная014 проекция проверяются вместе; одна зелёная половина не даёт допуска.
test('workspace015 requires exact catalog, full graph and complete predecessor',()=>{
 const proof={profile:'SESSION_WORKSPACE_V2',readOnly:'on',gooseVersion:20261026001500,
  workspaceCatalog:true,workspacePurgeGuard:true,purgeNodes:106,purgeEdges:294,
  purgeNodeFingerprint:'a'.repeat(32),purgeEdgeFingerprint:'b'.repeat(32),
  predecessorProjection:reviewQAEvidenceProof()};
 assert.equal(validSessionWorkspaceMigrationPostcondition(proof),true);
 for(const key of Object.keys(proof)){
  const changed={...proof};delete changed[key];
  assert.equal(validSessionWorkspaceMigrationPostcondition(changed),false,key);
 }
 for(const patch of [{gooseVersion:20261026001400},{readOnly:'off'},{purgeNodes:105},
   {purgeEdges:287},{workspaceCatalog:false},{workspacePurgeGuard:false},
   {purgeNodeFingerprint:'unknown'},{purgeEdgeFingerprint:'unknown'},
   {predecessorProjection:{...proof.predecessorProjection,reviewQAEvidenceFunctionACL:false}},
   {predecessorProjection:{...proof.predecessorProjection,legacyPurgeSource:false}}]){
  assert.equal(validSessionWorkspaceMigrationPostcondition({...proof,...patch}),false);
 }
 assert.equal(validWorkflowReviewQAEvidenceMigrationPostcondition(proof),false);
});

// Ни старый профиль, ни неполный каталог не разрешают016.
test('checkpoint016 requires full catalog and closed schema profile',()=>{
 const proof={profile:'WORKSPACE_CHECKPOINT_V2',readOnly:'on',gooseVersion:20261026001600,
  workspaceCatalog:true,checkpointCatalog:true,workspacePurgeGuard:true,purgeNodes:106,purgeEdges:296,
  purgeNodeFingerprint:'a'.repeat(32),purgeEdgeFingerprint:'b'.repeat(32),predecessorProjection:reviewQAEvidenceProof()};
 assert.equal(validWorkspaceCheckpointMigrationPostcondition(proof),true);
 assert.equal(validSessionWorkspaceMigrationPostcondition(proof),false);
 for(const key of Object.keys(proof)){
  const changed={...proof};delete changed[key];
  assert.equal(validWorkspaceCheckpointMigrationPostcondition(changed),false,key);
 }
 for(const patch of [{profile:'SESSION_WORKSPACE_V2'},{gooseVersion:20261026001500},{purgeEdges:294},
  {readOnly:'off'},{checkpointCatalog:false},{workspaceCatalog:false},{workspacePurgeGuard:false},
  {predecessorProjection:{...proof.predecessorProjection,reviewQAEvidenceFunctionSources:false}}]){
  assert.equal(validWorkspaceCheckpointMigrationPostcondition({...proof,...patch}),false);
 }
});

// Публичный planner не даёт выбирать произвольный schema target или обходить immutable boundary.
test('SSH profile pins 010 predecessor and one additive migration without widening server010',()=>{
 const config=immutableMigrationProfile('ssh-compose');assert.equal(config.previousVersion,20261026001000);
 assert.deepEqual(config.requiredMigrations,['20261027000100_ssh_compose_runtime.sql']);assert.throws(()=>config.requiredMigrations.push('foreign.sql'));
 const plan=planControlPlaneMigration(base(),source,()=>({revision}),'ssh-fixture','ssh-compose',publication());
 assert.equal(plan.migrationVersion,'20261027000100');assert.equal(plan.job.metadata.name,'control-plane-migrate-20261027000100');
 assert.deepEqual(plan.job.spec.template.spec,makePlan().job.spec.template.spec);
 const {job,pod}=execution(plan);job.metadata.annotations={[config.annotation]:fingerprint(plan)};
 assert.equal(migrationReadback(job,plan,'goose: current version: 20261027000100',[pod]).status,'PASS');
 assert.equal(migrationReadback(job,plan,'goose: current version: 20261026001000',[pod]).status,'READBACK_UNCONFIRMED');
 assert.equal(validServerWorkflowMigrationPostcondition(sshComposeProof()),false);
});
test('SSH schema proof requires every additive field and all inherited ACL bundle and purge invariants',()=>{
 const proof=sshComposeProof();assert.equal(validSSHComposeMigrationPostcondition(proof),true);
 assert.equal(validImmutableMigrationPostcondition('ssh-compose',proof),true);
 for(const key of Object.keys(proof)) { const missing={...proof};delete missing[key];assert.equal(validSSHComposeMigrationPostcondition(missing),false,key);assert.equal(validSSHComposeMigrationPostcondition({...proof,[key]:false}),false,key); }
 assert.equal(validSSHComposeMigrationPostcondition({...proof,gooseVersion:20261026001000}),false);
 assert.equal(validSSHComposeMigrationPostcondition({...proof,gooseVersion:20261027000200}),false);
 assert.equal(validSSHComposeMigrationPostcondition({...proof,bundleForeignKeys:12}),false);
});
test('SSH CLI preserves check stop one-DDL readback and exact resume on schema failure',t=>{
 const f=cli(t,'ssh-compose');pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 f.edit(s=>s.postcondition={sshTriggers:false});const failed=f.run('apply');assert.notEqual(failed.status,0);assert.match(failed.stderr,/POSTCONDITION_FAILED/);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
 f.edit(s=>delete s.postcondition);pass(f,'inspect');pass(f,'resume','RESUMED');
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);assert.equal(f.read().deployment.spec.replicas,2);
});
test('SSH CLI rejects drifted 010 or partial SSH schema before all effects',t=>{
 for(const proof of [{sshComposeAbsent:false},{gooseVersion:20261027000100},{functionSources:false},{bundleGuard:false}]) {
  const f=cli(t,'ssh-compose');f.edit(s=>s.precondition=proof);const result=f.run('plan');assert.notEqual(result.status,0);assert.match(result.stderr,/PRECONDITION_FAILED/);
  assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
 }
 for(const sourceCase of ['future','missing-chain']) { const f=cli(t,'ssh-compose',sourceCase);const result=f.run('plan');assert.notEqual(result.status,0);assert.match(result.stderr,/MIGRATION_NOT_SOURCE_HEAD/);assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0); }
});

test('combined017 SSH pins complete chain and keeps historical validators closed',()=>{
 const config=immutableMigrationProfile('workspace-volume-ssh');
 assert.equal(config.previousVersion,20261026001000);assert.equal(config.requiredMigrations.length,8);
 assert.equal(config.requiredMigrations.at(-2),'20261026001700_workspace_volume_custody.sql');
 assert.throws(()=>config.requiredMigrations.push('foreign.sql'));
 const proof=workspaceVolumeSSHProof();assert.equal(validImmutableMigrationPostcondition('workspace-volume-ssh',proof),true);
 for(const verify of [validSSHComposeMigrationPostcondition,validWorkspaceCheckpointMigrationPostcondition,
  validSessionWorkspaceMigrationPostcondition,validWorkflowReviewQAEvidenceMigrationPostcondition]) assert.equal(verify(proof),false);
 for(const key of Object.keys(proof)) {
  const missing={...proof};delete missing[key];
  assert.equal(validImmutableMigrationPostcondition('workspace-volume-ssh',missing),false,key);
 }
 for(const patch of [{purgeNodes:106},{purgeEdges:304},{gooseVersion:20261026001700},
  {volumeCatalog:false},{sshFunctions:false},{readOnly:'off'},
  {predecessorProjection:{...proof.predecessorProjection,reviewQAEvidenceFunctionSources:false}},
  {predecessorProjection:{...proof.predecessorProjection,legacyFunctions:false}}])
  assert.equal(validImmutableMigrationPostcondition('workspace-volume-ssh',{...proof,...patch}),false);
});

test('combined017 SSH CLI keeps one DDL create across failed readback and explicit resume',t=>{
 const f=cli(t,'workspace-volume-ssh');pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 f.edit(s=>s.postcondition={volumeCatalog:false});const failed=f.run('apply');
 assert.notEqual(failed.status,0);assert.match(failed.stderr,/POSTCONDITION_FAILED/);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
 f.edit(s=>delete s.postcondition);pass(f,'inspect');pass(f,'resume','RESUMED');
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);assert.equal(f.read().deployment.spec.replicas,2);
});

test('combined017 SSH CLI rejects partial schema active work and incomplete source before effects',t=>{
 for(const proof of [{workspaceVolumeSSHAbsent:false},{sshComposeAbsent:false},{functionACL:false},
  {bundleGuard:false},{activeRuntimeRuns:1},{activeSessionTurns:1},{claimedRuntimeLeases:1}]) {
  const f=cli(t,'workspace-volume-ssh');f.edit(s=>s.precondition=proof);const result=f.run('plan');
  assert.notEqual(result.status,0);assert.match(result.stderr,/PRECONDITION_FAILED|PREDECESSOR_SCHEMA_INVALID/);
  assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
 }
 for(const sourceCase of ['future','missing-chain']) {
  const f=cli(t,'workspace-volume-ssh',sourceCase);const result=f.run('plan');
  assert.notEqual(result.status,0);assert.match(result.stderr,sourceCase==='future'?/MIGRATION_NOT_SOURCE_HEAD/:/MIGRATION_SOURCE_CHAIN_INVALID/);
  assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
 }
});

// Новые exact035 proofs не расширяют frozen034 и не принимают занятый predecessor.
test('Jira create fields exact035 requires the complete normal or backup catalog',()=>{
 for(const backup of [false,true]){
  const previous=personalCredentialsProof(backup);
  const proof={...previous,profile:'JIRA_CREATE_FIELDS_'+(backup?'BACKUP_':'')+'V1',gooseVersion:20261107000100,
   personalCredentialsCatalogDigest:jiraCreateFieldsCatalog[backup?'backup':'normal']};
  const valid=backup?validJiraCreateFieldsBackupMigrationPostcondition:validJiraCreateFieldsMigrationPostcondition;
  assert.equal(valid(proof),true);
  assert.equal(valid({...proof,personalCredentialsCatalogDigest:previous.personalCredentialsCatalogDigest}),false);
  assert.equal(valid({...proof,gooseVersion:20261106000100}),false);
  assert.equal(valid({...proof,purgeNodes:proof.purgeNodes+1}),false);
  assert.equal(valid({...proof,personalCredentialsCatalog:false}),false);
  assert.equal(valid({...proof,profile:backup?'JIRA_CREATE_FIELDS_V1':'JIRA_CREATE_FIELDS_BACKUP_V1'}),false);
  const idle=Object.fromEntries(['activeRuntimeRuns','activeRunNodes','activeSessionTurns','claimedRuntimeLeases','openBuilds','pendingAdmissions',
   'pendingPromotions','activeArchiveTasks','activeModelCatalogTasks','activeRenewalTasks','oldClaimSessions',
   'activeIntegrationInvocations','activeIntegrationConnectionTests','activePersonalCredentialTests'].map(key=>[key,0]));
  const pre={...previous,...idle,profile:'JIRA_CREATE_FIELDS_'+(backup?'BACKUP_':'')+'PREDECESSOR_V1'};
  assert.equal(validJiraCreateFieldsMigrationPrecondition(pre,backup),true);
  for(const key of Object.keys(idle)){
   assert.equal(validJiraCreateFieldsMigrationPrecondition({...pre,[key]:1},backup),false,key);
   const missing={...pre};delete missing[key];assert.equal(validJiraCreateFieldsMigrationPrecondition(missing,backup),false,key);
  }
 }
});

// Actual036 не проходит035 verifier, а неполный036 не нормализуется в исторический PASS.
test('Authority counter036 separates complete catalogs and all idle predecessor boundaries',()=>{
 for(const backup of [false,true]) {
  const name='authority-proof-counter'+(backup?'-backup':''),config=immutableMigrationProfile(name);
  assert.equal(config.previousVersion,20261107000100);assert.equal(config.version,'20261108000100');
  const proof=authorityProofCounterProof(backup),pre=authorityProofCounterProof(backup,true);
  assert.equal(validImmutableMigrationPostcondition(name,proof),true);
  assert.equal(validImmutableMigrationPostcondition('jira-create-fields'+(backup?'-backup':''),proof),false);
  assert.equal(validAuthorityProofCounterMigrationPrecondition(pre,backup),true);
  assert.equal(validAuthorityProofCounterMigrationPrecondition(pre,!backup),false);
  for(const key of ['authorityProofCounterCatalog','authorityProofCounterCatalogDigest','gooseVersion',
   'personalCredentialsCatalog','personalCredentialsCatalogDigest','predecessorProjection']) {
   const absent={...proof};delete absent[key];assert.equal(validImmutableMigrationPostcondition(name,absent),false,key);
  }
  for(const patch of [{authorityProofCounterCatalog:false},{authorityProofCounterCatalogDigest:'0'.repeat(64)},
   {authorityProofCounterCatalogDigest:authorityProofCounterCatalog[backup?'normal':'backup']},
   {gooseVersion:20261107000100},{readOnly:'off'},{personalCredentialsCatalog:false}])
   assert.equal(validImmutableMigrationPostcondition(name,{...proof,...patch}),false);
  for(const key of ['activeRuntimeRuns','activeRunNodes','activeSessionTurns','claimedRuntimeLeases','openBuilds',
   'pendingAdmissions','pendingPromotions','activeArchiveTasks','activeModelCatalogTasks','activeRenewalTasks',
   'oldClaimSessions','activeIntegrationInvocations','activeIntegrationConnectionTests','activePersonalCredentialTests']) {
   assert.equal(validAuthorityProofCounterMigrationPrecondition({...pre,[key]:1},backup),false,key);
   const absent={...pre};delete absent[key];assert.equal(validAuthorityProofCounterMigrationPrecondition(absent,backup),false,key);
  }
  assert.equal(validAuthorityProofCounterMigrationPrecondition({...pre,authorityProofCounterAbsent:false},backup),false);
 }
});

test('Authority counter036 CLI closes pending work and reconciles unknown readback without another create',t=>{
 for(const backup of [false,true]) {
  const f=cli(t,'authority-proof-counter'+(backup?'-backup':''));
  f.edit(s=>s.precondition={activePersonalCredentialTests:1});assert.notEqual(f.run('plan').status,0);
  assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
  f.edit(s=>delete s.precondition);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
  f.edit(s=>s.postcondition={authorityProofCounterCatalog:false});assert.notEqual(f.run('apply').status,0);
  f.edit(s=>delete s.postcondition);pass(f,'inspect');pass(f,'resume','RESUMED');
  assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
 }
});

//037 проверяет свои schema objects и все idle boundaries без исторических проекций.
test('Resource policies037 validates its objects and all predecessor work',()=>{
 for(const backup of [false,true]) {
  const name='integration-resource-policies'+(backup?'-backup':''),config=immutableMigrationProfile(name);
  assert.equal(config.previousVersion,20261108000100);assert.equal(config.version,'20261109000100');
  const proof=integrationResourcePoliciesProof(backup),pre=integrationResourcePoliciesProof(backup,true);
  assert.equal(validImmutableMigrationPostcondition(name,proof),true);
  assert.equal(validImmutableMigrationPostcondition('authority-proof-counter'+(backup?'-backup':''),proof),false);
  assert.equal(validIntegrationResourcePoliciesMigrationPrecondition(pre,backup),true);
  assert.equal(validIntegrationResourcePoliciesMigrationPrecondition(pre,!backup),false);
  for (const key of ['migrationTablesReady', 'integrationResourcePoliciesAbsent', 'authorityProofCounterReady', 'backupReaderSafe']) {
   assert.equal(validIntegrationResourcePoliciesMigrationPrecondition({...pre, [key]:false},backup),false,key);
   const missing={...pre};delete missing[key];assert.equal(validIntegrationResourcePoliciesMigrationPrecondition(missing,backup),false,key);
  }
  assert.equal(validIntegrationResourcePoliciesMigrationPrecondition({...pre,gooseVersion:20261109000100},backup),false);
  assert.equal(validIntegrationResourcePoliciesMigrationPrecondition({...pre,readOnly:'off'},backup),false);
  assert.equal(validIntegrationResourcePoliciesMigrationPrecondition({...pre,database:'foreign'},backup),false);
  if(backup) assert.equal(validIntegrationResourcePoliciesMigrationPrecondition({...pre,backupReaderConfigured:false},backup),false);

  for(const key of ['migrationTablesReady','integrationPolicyColumns','integrationPolicyConstraints','integrationPolicyFunctions',
   'integrationPolicyGuards','integrationPolicyPrivileges','authorityProofCounterReady','workspaceGuards','backupReaderSafe','gooseVersion']) {
   const missing={...proof};delete missing[key];assert.equal(validImmutableMigrationPostcondition(name,missing),false,key);
   assert.equal(validImmutableMigrationPostcondition(name,{...proof,[key]:false}),false,key);
  }
  for(const patch of [{gooseVersion:20261108000100},{readOnly:'off'},{database:'foreign'},
   {profile:'INTEGRATION_RESOURCE_POLICIES_'+(backup?'BACKUP_':'')+'V1'}])
   assert.equal(validImmutableMigrationPostcondition(name,{...proof,...patch}),false);
  if(backup) for(const key of ['backupReaderReady','backupReaderConfigured'])
   assert.equal(validImmutableMigrationPostcondition(name,{...proof,[key]:false}),false,key);
  for(const key of ['activeRuntimeRuns','activeRunNodes','activeSessionTurns','claimedRuntimeLeases','openBuilds',
   'pendingAdmissions','pendingPromotions','activeArchiveTasks','activeModelCatalogTasks','activeRenewalTasks',
   'oldClaimSessions','activeIntegrationInvocations','activeIntegrationConnectionTests','activePersonalCredentialTests']) {
   assert.equal(validIntegrationResourcePoliciesMigrationPrecondition({...pre,[key]:1},backup),false,key);
   const absent={...pre};delete absent[key];assert.equal(validIntegrationResourcePoliciesMigrationPrecondition(absent,backup),false,key);
  }
 }
});
test('Resource policies037 CLI reconciles unknown migration without repeating create',t=>{
 for(const backup of [false,true]) {
  const f=cli(t,'integration-resource-policies'+(backup?'-backup':''));
  f.edit(s=>s.precondition={activeIntegrationInvocations:1});assert.notEqual(f.run('plan').status,0);
  assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
  f.edit(s=>delete s.precondition);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
  f.edit(s=>s.postcondition={integrationPolicyGuards:false});assert.notEqual(f.run('apply').status,0);
  f.edit(s=>delete s.postcondition);pass(f,'inspect');pass(f,'resume','RESUMED');
  assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
 }
});


test('038: обычный NOT_SCANNED имеет отдельный закрытый postcondition', () => {
  const profile = immutableMigrationProfile('artifact-optional-antivirus');
  assert.equal(profile.version,'20261110000100');
  assert.equal(profile.previousVersion,20261109000100);
  const proof = {profile:'ARTIFACT_OPTIONAL_ANTIVIRUS_V1',database:'control_plane',readOnly:'on',gooseVersion:20261110000100,
    constraintsValidated:true,explicitNoScanReceipt:true,noForgedClean:true,realScanReceipt:true,noAbsentReceipt:true};
  assert.equal(validImmutableMigrationPostcondition('artifact-optional-antivirus',proof),true);
  for (const key of ['constraintsValidated','explicitNoScanReceipt','noForgedClean','realScanReceipt','noAbsentReceipt'])
    assert.equal(validImmutableMigrationPostcondition('artifact-optional-antivirus',{...proof,[key]:false}),false);
  assert.equal(validImmutableMigrationPostcondition('artifact-optional-antivirus',{...proof,gooseVersion:20261109000100}),false);
  assert.equal(validImmutableMigrationPostcondition('integration-resource-policies',proof),false);
});


test('038 CLI закрывает активные effects и сверяет потерянный ответ без повторной миграции', t => {
  const f=cli(t,'artifact-optional-antivirus');
  f.edit(s=>s.precondition={activeRuntimeRuns:1});assert.notEqual(f.run('plan').status,0);
  assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
  f.edit(s=>delete s.precondition);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
  f.edit(s=>s.postcondition={noForgedClean:false});assert.notEqual(f.run('apply').status,0);
  f.edit(s=>delete s.postcondition);pass(f,'inspect');pass(f,'resume','RESUMED');
  assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
});

test('039: managed workspace остаётся опциональным без backup/ACL профиля', async () => {
  const {validManagedWorkspaceMigrationPrecondition} = await import('./control-plane-immutable-migration.mjs');
  const profile=immutableMigrationProfile('managed-workspace');
  assert.equal(profile.version,'20261110000200');assert.equal(profile.previousVersion,20261110000100);
  const before={profile:'MANAGED_WORKSPACE_PREDECESSOR_V1',database:'control_plane',readOnly:'on',gooseVersion:20261110000100,environmentVersionsReady:true,managedWorkspaceAbsent:true};
  assert.equal(validManagedWorkspaceMigrationPrecondition(before),true);
  for(const key of ['environmentVersionsReady','managedWorkspaceAbsent']) assert.equal(validManagedWorkspaceMigrationPrecondition({...before,[key]:false}),false);
  const after={profile:'MANAGED_WORKSPACE_V1',database:'control_plane',readOnly:'on',gooseVersion:20261110000200,managedWorkspaceColumnReady:true};
  assert.equal(validImmutableMigrationPostcondition('managed-workspace',after),true);
  assert.equal(validImmutableMigrationPostcondition('managed-workspace',{...after,managedWorkspaceColumnReady:false}),false);
  assert.equal(validImmutableMigrationPostcondition('managed-workspace',{...after,gooseVersion:20261110000100}),false);
  assert.equal(validImmutableMigrationPostcondition('artifact-optional-antivirus',after),false);
});

test('040: workspace workflow требует точный version pin и завершённые исполнения', async () => {
  const {validWorkflowWorkspaceMigrationPrecondition} = await import('./control-plane-immutable-migration.mjs');
  const profile=immutableMigrationProfile('workflow-workspace');
  assert.equal(profile.version,'20261111000100');assert.equal(profile.previousVersion,20261110000200);
  const before={profile:'WORKFLOW_WORKSPACE_PREDECESSOR_V1',database:'control_plane',readOnly:'on',gooseVersion:20261110000200,
    workflowWorkspaceAbsent:true,workspaceGuardReady:true,archiveTaskGuardReady:true,activeRuntimeRuns:0,activeRunNodes:0,activeSessionTurns:0,
    claimedRuntimeLeases:0,activeWorkspaceVolumeTasks:0,activeWorkspaceArchiveTasks:0};
  assert.equal(validWorkflowWorkspaceMigrationPrecondition(before),true);
  for(const patch of [{workflowWorkspaceAbsent:false},{workspaceGuardReady:false},{archiveTaskGuardReady:false},{activeRuntimeRuns:1},{activeRuntimeRuns:undefined}])
    assert.equal(validWorkflowWorkspaceMigrationPrecondition({...before,...patch}),false);
  for(const key of ['activeRunNodes','activeSessionTurns','claimedRuntimeLeases','activeWorkspaceVolumeTasks','activeWorkspaceArchiveTasks'])
    assert.equal(validWorkflowWorkspaceMigrationPrecondition({...before,[key]:1}),false);
  const after={profile:'WORKFLOW_WORKSPACE_V1',database:'control_plane',readOnly:'on',gooseVersion:20261111000100,
    workflowVersionColumnReady:true,rootVersionReferenceReady:true,scopeFunctionReady:true,workspaceGuardReady:true,archiveTaskGuardReady:true};
  assert.equal(validImmutableMigrationPostcondition('workflow-workspace',after),true);
  for(const key of ['workflowVersionColumnReady','rootVersionReferenceReady','scopeFunctionReady','workspaceGuardReady','archiveTaskGuardReady'])
    assert.equal(validImmutableMigrationPostcondition('workflow-workspace',{...after,[key]:false}),false);
  assert.equal(validImmutableMigrationPostcondition('managed-workspace',after),false);
  assert.equal(validImmutableMigrationPostcondition('workflow-workspace',{...after,gooseVersion:20261110000200}),false);
});

// Проверяется реальный CLI plan/check/stop/apply/resume с journal и CAS, а не helper числа replica.
test('042 portable CLI сохраняет три replica и прежний digest при drain/resume', t => {
 const f=cli(t,'workspace-archive-abi');
 for(const [key,value] of [['kodex.dev/environment','staging'],['kodex.dev/profile','foreign'],['kodex.dev/local-profile','stable']]){
  const original=f.read().deployment.metadata.labels[key];f.edit(s=>s.deployment.metadata.labels[key]=value);
  assert.notEqual(f.run('plan').status,0);
  f.edit(s=>{if(original===undefined)delete s.deployment.metadata.labels[key];else s.deployment.metadata.labels[key]=original;});
 }
 f.edit(s=>s.deployment.spec.replicas=2);assert.notEqual(f.run('plan').status,0);
 assert.equal(f.read().calls.filter(a=>a.includes('patch')||a.includes('create')).length,0);
 f.edit(s=>s.deployment.spec.replicas=3);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 assert.equal(f.read().deployment.spec.replicas,0);pass(f,'apply');pass(f,'inspect');pass(f,'resume','RESUMED');
 assert.equal(f.read().deployment.spec.replicas,3);
 assert.equal(f.read().deployment.spec.template.spec.containers[0].image,`registry.local.kodex/kodex/control-plane@${digest}`);
 assert.equal(f.read().calls.filter(a=>a.includes('patch')).length,2);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
});

test('042 portable повторяет failed check через отдельную попытку без DDL первой попытки', t => {
 const f=cli(t,'workspace-archive-abi');pass(f,'plan','PLANNED');
 f.edit(s=>s.mode='check-fail');assert.notEqual(f.run('check').status,0);
 const previous=f.retry();f.edit(s=>s.mode='');const planned=f.run('plan',previous);assert.equal(planned.status,0,planned.stderr);
 pass(f,'check');pass(f,'stop','STOPPED');pass(f,'apply');pass(f,'inspect');pass(f,'resume','RESUMED');
 assert.equal(f.read().deployment.spec.replicas,3);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,3);
});

// Сохранённый bootstrap не удаляется и не повторяется; активный либо чужой Pod закрывает DDL.
test('042 portable сохраняет завершённый bootstrap и требует positive join', t => {
 const f=cli(t,'workspace-archive-abi');pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 f.edit(s=>{s.bootstrapJob=structuredClone(s.checkJob);s.bootstrapJob.metadata.name='control-plane-migrate';s.bootstrapJob.metadata.uid='bootstrap';s.bootstrapJob.spec.template.spec.containers[0].args=['up'];
 s.bootstrapPod=structuredClone(s.checkPod);s.bootstrapPod.metadata.uid='bootstrap-pod';s.bootstrapPod.metadata.ownerReferences=[{kind:'Job',name:'control-plane-migrate',controller:true,uid:'bootstrap'}];s.bootstrapPod.spec=structuredClone(s.bootstrapJob.spec.template.spec);s.bootstrapPod.status.phase='Running';s.bootstrapPod.status.containerStatuses[0].state={running:{}};});
 assert.notEqual(f.run('apply').status,0);assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);
 f.edit(s=>{s.bootstrapPod.status=structuredClone(s.checkPod.status);s.bootstrapPod.metadata.ownerReferences[0].uid='foreign';});
 assert.notEqual(f.run('apply').status,0);
 f.edit(s=>s.bootstrapPod.metadata.ownerReferences[0].uid='bootstrap');pass(f,'apply');pass(f,'inspect');pass(f,'resume','RESUMED');
 assert.equal(f.read().bootstrapJob.metadata.uid,'bootstrap');assert.equal(f.read().calls.some(a=>a.includes('delete')),false);
});

// Целый публичный CLI043 не возобновляет CP по неподтверждённому schema receipt.
test('043 portable CLI сохраняет drain и повторяет только readback после отказа postcondition',t=>{
 const f=cli(t,'workspace-unbound-stop');
 f.edit(s=>s.precondition={workspaceGuardPredecessor:false});assert.notEqual(f.run('plan').status,0);
 assert.equal(f.read().calls.filter(a=>a.includes('create')||a.includes('patch')).length,0);
 f.edit(s=>delete s.precondition);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 f.edit(s=>s.postcondition={receiptGuardReady:false});assert.notEqual(f.run('apply').status,0);
 assert.equal(f.read().deployment.spec.replicas,0);
 const creates=f.read().calls.filter(a=>a.includes('create')).length;
 assert.equal(creates,2);f.edit(s=>delete s.postcondition);pass(f,'inspect');pass(f,'resume','RESUMED');
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,creates);
 assert.equal(f.read().deployment.spec.replicas,3);
 assert.equal(f.read().deployment.spec.template.spec.containers[0].image,`registry.local.kodex/kodex/control-plane@${digest}`);
});

// Публичная оснастка использует только синтетические идентичности и example.invalid.
function componentPublicationFixture(sourceSHA = revision) {
 const UUID=n=>`10000000-0000-4000-8000-${String(n).padStart(12,'0')}`;
 const value={schema:'kodex.portable-component-migration/v1',profile:'workspace-unbound-stop',context:'portable-fixture',clusterUID:UUID(1),namespaceUID:UUID(2),
  baseSourceSHA:'b'.repeat(40),baseReleaseLockSHA256:'c'.repeat(64),schemaHeadsBefore:{'control-plane':20261112000100,'internal-rpc-authority':2,'email-bridge':3},
  schemaHeadsAfter:{'control-plane':20261113000100,'internal-rpc-authority':2,'email-bridge':3},runtimeABI:5,runnerInput:'v10',registry:'registry.example.invalid',
  repositoryPrefix:'synthetic/upgrade',nodeUIDs:[UUID(3),UUID(4)],components:[]};
 for(const [index,component] of ['control-plane','runtime-controller'].entries()) {
  const anchor=`services/internal/${component}/internal/synthetic.go`,changed=[anchor,anchor.replace('.go','_test.go')];
  const lock={schema:'kodex.component-image/v1',component,source_sha:sourceSHA,base_application_source_sha:value.baseSourceSHA,
   base_release_lock_sha256:value.baseReleaseLockSHA256,digest:'sha256:'+(index?'e':'d').repeat(64),production_file_sha256:'1'.repeat(64),schema_heads:value.schemaHeadsAfter,
   compatibility:{changed_files:changed,production_files:[anchor],shared_libs_contracts_unchanged:false,
    verified_cohort:{components:['control-plane','runtime-controller'],changed_files:changed,production_files:[anchor],anchor,
     contract_change:'WORKSPACE_UNBOUND_STOP_UPGRADE',schema_change:true,runner_input_abi:'UNCHANGED'}},
   build:{dockerfile_sha256:'2'.repeat(64),metadata_sha256:'3'.repeat(64),private_source_sha:'4'.repeat(40),platform:'linux/amd64'},qualification:'PUBLISHED_NOT_NODE_QUALIFIED_NOT_DEPLOYED'};
  lock.image_ref=`${value.registry}/${value.repositoryPrefix}/${component}@${lock.digest}`;
  const raw=Buffer.from(JSON.stringify(lock,null,2)+'\n'),hash=createHash('sha256').update(raw).digest('hex');
  value.components.push({component,expectedImageRef:`registry.example.invalid/baseline/${component}@sha256:${'f'.repeat(64)}`,
   componentLockRawBase64:raw.toString('base64'),componentLockSHA256:hash,nodeProof:{schema:'kodex.component-node-proof/v1',component,sourceSHA,componentLockSHA256:hash,
   imageRef:lock.image_ref,clusterUID:value.clusterUID,namespaceUID:value.namespaceUID,nodes:value.nodeUIDs.map((uid,n)=>({name:`node-${n}`,uid,imageRef:lock.image_ref,repoDigestVerified:true}))}});
 }
 const deployments=['control-plane','runtime-controller','control-api-gateway'].map((name,index)=>({apiVersion:'apps/v1',kind:'Deployment',metadata:{name,namespace:'kodex-system',uid:UUID(10+index),resourceVersion:'1',generation:1,
  labels:{'app.kubernetes.io/name':name,'app.kubernetes.io/part-of':'kodex','kodex.dev/profile':'web-only','kodex.dev/environment':'production'}},
  spec:{replicas:index===0?3:index===1?2:0,template:{metadata:{annotations:{'fixture':'preserved'}},spec:{containers:[{name,image:index<2?value.components[index].expectedImageRef:'registry.example.invalid/gateway@sha256:'+'9'.repeat(64),env:[{name:'SYNTHETIC','value':'unchanged'}]}]}}},
  status:{observedGeneration:1,...Object.fromEntries(['replicas','updatedReplicas','readyReplicas','availableReplicas'].map(k=>[k,index===0?3:index===1?2:0]))}}));
 const profile={version:1,identity:{mode:'bundled'},public_tls:{mode:'managed'}};
 const installation={apiVersion:'v1',kind:'ConfigMap',metadata:{name:'kodex-installation-profile',namespace:'kodex-system',uid:UUID(20),
  labels:{'app.kubernetes.io/part-of':'kodex','app.kubernetes.io/managed-by':'kodex-install'}},data:{'profile.json':JSON.stringify(profile),
   'profile.sha256':fingerprint(profile),'source.sha':value.baseSourceSHA,'release-lock.sha256':value.baseReleaseLockSHA256,
   'schema-heads.json':JSON.stringify(value.schemaHeadsBefore)}};
 const target={schema:'kodex.portable-runner-target/v1',context:value.context,clusterUID:value.clusterUID,namespaceUID:value.namespaceUID,
  installationUID:installation.metadata.uid,installationSHA256:fingerprint(installation.data),resources:deployments.map(d=>({apiVersion:d.apiVersion,kind:d.kind,name:d.metadata.name,uid:d.metadata.uid}))};
 const nodes=value.nodeUIDs.map((uid,n)=>({metadata:{uid,name:`node-${n}`},status:{conditions:[{type:'Ready',status:'True'}]}}));
 return {value,target,deployments,installation,nodes};
}

test('portable component publication проверяет raw locks, same source, обе schema и все узлы без stable receipt fabrication',()=>{
 const f=componentPublicationFixture(),valid=componentMigrationPublication(f.value,source);
 assert.equal(valid.components.length,2);assert.equal(valid.components[0].imageRef,JSON.parse(Buffer.from(f.value.components[0].componentLockRawBase64,'base64')).image_ref);
 for(const change of [v=>v.extra=true,v=>v.components.pop(),v=>v.components.reverse(),v=>v.runtimeABI=4,v=>v.runnerInput='v9',
  v=>v.schemaHeadsAfter['control-plane']=20261112000100,v=>v.schemaHeadsAfter['email-bridge']++,v=>v.components[0].componentLockSHA256='0'.repeat(64),
  v=>v.components[0].nodeProof.sourceSHA='0'.repeat(40),v=>v.components[0].nodeProof.clusterUID=v.namespaceUID,
  v=>v.components[0].nodeProof.nodes[0].repoDigestVerified=false,v=>v.components[0].nodeProof.nodes.pop(),
  v=>v.components[0].nodeProof.nodes[1].uid=v.components[0].nodeProof.nodes[0].uid,v=>v.registry='https://secret@registry.example.invalid',
  v=>v.registry=[v.registry],v=>v.repositoryPrefix=[v.repositoryPrefix],v=>v.baseSourceSHA=[v.baseSourceSHA],
  v=>v.nodeUIDs[0]=[v.nodeUIDs[0]],v=>v.components[0].nodeProof.nodes[0].name=['node-0']]) {
  const wrong=structuredClone(f.value);change(wrong);assert.throws(()=>componentMigrationPublication(wrong,source));
 }
 const wrong=structuredClone(f.value),part=wrong.components[1],lock=JSON.parse(Buffer.from(part.componentLockRawBase64,'base64'));
 lock.source_sha='b'.repeat(40);const raw=Buffer.from(JSON.stringify(lock));part.componentLockRawBase64=raw.toString('base64');part.componentLockSHA256=createHash('sha256').update(raw).digest('hex');
 assert.throws(()=>componentMigrationPublication(wrong,source));
 assert.throws(()=>componentMigrationPublication(f.value,source,'outbox-index'));
 for(const change of [l=>l.build.extra=true,l=>l.compatibility.extra=true,l=>l.compatibility.verified_cohort.provider_source_sha='7'.repeat(40),
  l=>l.compatibility.verified_cohort.runtime_reference_source_sha='7'.repeat(40),l=>l.build.private_source_sha='0'.repeat(40),
  l=>l.compatibility.verified_cohort.anchor='services/internal/foreign/foreign.go',l=>l.compatibility.production_files.push('contracts/foreign.proto')]) {
  const bad=structuredClone(f.value),part=bad.components[0],parsed=JSON.parse(Buffer.from(part.componentLockRawBase64,'base64'));change(parsed);
  const raw=Buffer.from(JSON.stringify(parsed,null,2)+'\n');part.componentLockRawBase64=raw.toString('base64');
  part.componentLockSHA256=createHash('sha256').update(raw).digest('hex');part.nodeProof.componentLockSHA256=part.componentLockSHA256;
  assert.throws(()=>componentMigrationPublication(bad,source));
 }
 const duplicate=structuredClone(f.value),dupPart=duplicate.components[0];
 const dupRaw=Buffer.from(Buffer.from(dupPart.componentLockRawBase64,'base64').toString().replace('"component": "control-plane",','"component": "foreign",\n  "component": "control-plane",'));
 dupPart.componentLockRawBase64=dupRaw.toString('base64');dupPart.componentLockSHA256=createHash('sha256').update(dupRaw).digest('hex');
 dupPart.nodeProof.componentLockSHA256=dupPart.componentLockSHA256;
 assert.throws(()=>componentMigrationPublication(duplicate,source));
});

test('portable target требует exact installation, три Deployment UID, ready nodes и maintenance gateway',()=>{
 const f=componentPublicationFixture();
 const observed={sourceRevision:revision,context:f.value.context,clusterUID:f.value.clusterUID,namespaceUID:f.value.namespaceUID,
  installation:f.installation,deployments:f.deployments,nodes:f.nodes};
 assert.ok(componentMigrationTarget(f.target,f.value,observed));
 for(const change of [o=>o.context='foreign',o=>o.installation.data.extra='drift',o=>o.deployments[0].metadata.uid=f.nodes[0].metadata.uid,
  o=>o.nodes.pop(),o=>o.nodes[0].status.conditions[0].status='Unknown',o=>o.deployments[2].spec.replicas=1]) {
  const wrong=structuredClone(observed);change(wrong);assert.throws(()=>componentMigrationTarget(f.target,f.value,wrong));
 }
 // Даже заново закреплённый seal не превращает другую baseline в допустимую.
 for(const change of [p=>p['source.sha']='7'.repeat(40),p=>p['release-lock.sha256']='8'.repeat(64),
  p=>p['schema-heads.json']=JSON.stringify({...f.value.schemaHeadsBefore,'email-bridge':99}),p=>delete p['source.sha'],
  p=>p['profile.sha256']='9'.repeat(64),p=>p.extra='foreign']) {
  const wrong=structuredClone(observed),target=structuredClone(f.target);change(wrong.installation.data);
  target.installationSHA256=fingerprint(wrong.installation.data);
  assert.throws(()=>componentMigrationTarget(target,f.value,wrong));
 }
});

test('portable installation profile hash совпадает с настоящим stock Python producer для ASCII и Unicode URL',()=>{
 const producer=new URL('../install/deployment_profile.py',import.meta.url).pathname;
 const python=`import importlib.util,json,sys
spec=importlib.util.spec_from_file_location('deployment_profile',sys.argv[1]);module=importlib.util.module_from_spec(spec);spec.loader.exec_module(module)
profile=module.validate(json.load(sys.stdin));print(module.fingerprint(profile))`;
 for(const suffix of ['ascii','пример','astral-😀','escaped-"-\u007f','combined-é-а']) {
  const f=componentPublicationFixture(),issuer=`https://sso.example.invalid/realm/${suffix}`;
  const profile={version:1,identity:{mode:'external',issuer,jwks_url:issuer+'/jwks',authorization_url:issuer+'/authorize',token_url:issuer+'/token',
   connect_host:'sso.example.invalid',endpoint_cidrs:['192.0.2.7/32'],client_id:'synthetic-client',audience:'kodex-control-api',scope:'openid profile'},public_tls:{mode:'managed'}};
  const hash=execFileSync('python3',['-c',python,producer],{input:JSON.stringify(profile),encoding:'utf8'}).trim();
  f.installation.data['profile.json']=JSON.stringify(profile);f.installation.data['profile.sha256']=hash;
  f.target.installationSHA256=fingerprint(f.installation.data);
  const observed={sourceRevision:revision,context:f.value.context,clusterUID:f.value.clusterUID,namespaceUID:f.value.namespaceUID,
   installation:f.installation,deployments:f.deployments,nodes:f.nodes};
  assert.ok(componentMigrationTarget(f.target,f.value,observed));
  if(suffix==='ascii')assert.equal(hash,fingerprint(profile));else assert.notEqual(hash,fingerprint(profile));
  f.installation.data['profile.sha256']='0'.repeat(64);f.target.installationSHA256=fingerprint(f.installation.data);
  assert.throws(()=>componentMigrationTarget(f.target,f.value,observed));
 }
 for(const suffix of ['space-\u2028','backslash-\\u0430']) {
  const issuer=`https://sso.example.invalid/realm/${suffix}`;
  const profile={version:1,identity:{mode:'external',issuer,jwks_url:issuer+'/jwks',authorization_url:issuer+'/authorize',token_url:issuer+'/token',
   connect_host:'sso.example.invalid',endpoint_cidrs:['192.0.2.7/32'],client_id:'synthetic-client',audience:'kodex-control-api',scope:'openid profile'},public_tls:{mode:'managed'}};
  const result=spawnSync('python3',['-c',python,producer],{input:JSON.stringify(profile),encoding:'utf8'});
  assert.notEqual(result.status,0);assert.match(result.stderr,/OIDC_URL_REJECTED/);
 }
});

test('pure portable handoff сохраняет env/volumes/replicas и связывает обе новые image одним source',()=>{
 const f=componentPublicationFixture();
 for(const d of f.deployments.slice(0,2)) {
  d.spec.template.spec.volumes=[{name:'synthetic',emptyDir:{sizeLimit:'1Mi'}}];
  d.spec.template.spec.containers.push({name:'synthetic-sidecar',image:'registry.example.invalid/sidecar@sha256:'+'8'.repeat(64)});
 }
 const before=structuredClone(f.deployments);
 const plan=planComponentMigrationHandoff(f.value,f.deployments,source);
 assert.deepEqual(f.deployments,before);assert.deepEqual(plan.components.map(c=>c.name),['control-plane','runtime-controller']);
 for(const c of plan.components) {
  assert.equal(c.stoppedSpec.replicas,0);assert.equal(c.stagedSpec.replicas,0);assert.equal(c.resumedSpec.replicas,c.replicas);
  assert.deepEqual(c.beforeSpec.template.spec.containers[0].env,c.stagedSpec.template.spec.containers[0].env);
  assert.deepEqual(c.beforeSpec.template.spec.volumes,c.stagedSpec.template.spec.volumes);
  assert.deepEqual(c.beforeSpec.template.spec.containers[1],c.stagedSpec.template.spec.containers[1]);
  assert.equal(c.stagedSpec.template.metadata.annotations['fixture'],'preserved');
  assert.equal(c.stagedSpec.template.metadata.annotations['kodex.dev/component-source-sha'],revision);
 }
 const wrong=structuredClone(f.deployments);wrong[1].spec.template.spec.containers[0].image='registry.example.invalid/foreign@sha256:'+'a'.repeat(64);
 assert.throws(()=>planComponentMigrationHandoff(f.value,wrong,source));
});

function retainedCLIJobFixture(bootstrap=false,canonicalBackup=false) {
 const labels={'app.kubernetes.io/name':'control-plane','app.kubernetes.io/component':bootstrap?'broker-bootstrap':'migration','app.kubernetes.io/part-of':'kodex'};
 const name=bootstrap?'control-plane-broker-bootstrap':canonicalBackup?'control-plane-migrate-20261114120000':'control-plane-migration-check-20261113000100';
 const main={name:bootstrap?'bootstrap':'migrate',image:'registry.example.invalid/synthetic/control-plane@sha256:'+'a'.repeat(64),
  command:['/usr/local/bin/control-plane-cli'],args:bootstrap?['broker','bootstrap']:canonicalBackup?['up-github-repository-scope-backup-compatible']:['check']};
 const spec={serviceAccountName:bootstrap?'control-plane-broker-bootstrap':'control-plane-migrator',automountServiceAccountToken:false,restartPolicy:'Never',containers:[main]};
 const job={apiVersion:'batch/v1',kind:'Job',metadata:{name,namespace:'kodex-system',uid:'retained-job',labels},
  spec:{template:{metadata:{labels},spec}},status:{succeeded:1,conditions:[{type:'Complete',status:'True'}]}};
 const pod={kind:'Pod',metadata:{name:'retained-pod',uid:'retained-pod',namespace:'kodex-system',labels,ownerReferences:[{kind:'Job',controller:true,name,uid:'retained-job'}]},spec:structuredClone(spec),
  status:{phase:'Succeeded',containerStatuses:[{name:main.name,state:{terminated:{exitCode:0}}}]}};
 return {job,pod};
}

function servingMetadata(items,withVersions=false) {
 return items.filter(r=>['Pod','ReplicaSet','Job'].includes(r.kind)).map(r=>[r.kind,r.metadata.name,r.metadata.uid,
  r.metadata.labels?.['app.kubernetes.io/name']??'',r.metadata.namespace,JSON.stringify(r.metadata.ownerReferences??[]),
  ...(withVersions?[r.metadata.resourceVersion]:[])].join('\t')).join('\n')+'\n';
}

test('metadata-first serving read не читает многомегабайтные specs/annotations соседних workloads',()=>{
 const retained=retainedCLIJobFixture(true),large='x'.repeat(9<<20),calls=[];
 const sets={kind:'ReplicaSet',metadata:{name:'owned-rs',namespace:'kodex-system',uid:'owned-rs',ownerReferences:[{kind:'Deployment',controller:true,uid:'deployment'}]}};
 const pod={kind:'Pod',metadata:{name:'owned-pod',namespace:'kodex-system',uid:'owned-pod',labels:{'app.kubernetes.io/name':'mutated'},ownerReferences:[{kind:'ReplicaSet',controller:true,uid:'owned-rs'}]},spec:{containers:[{name:'control-plane'}]},status:{phase:'Running'}};
 const irrelevant={kind:'Pod',metadata:{name:'neighbor',namespace:'kodex-system',uid:'neighbor',annotations:{large}},spec:{large}};
 const items=[sets,pod,retained.job,retained.pod,irrelevant];assert.ok(Buffer.byteLength(JSON.stringify({items}))>8<<20);
 const kube=args=>{
  calls.push(args);
  if(args.includes('replicasets,pods,jobs'))return servingMetadata(items);
  const name=args[args.indexOf('get')+2],kind=args.includes('pod')?'Pod':'Job';
  assert.notEqual(name,'neighbor');assert.ok(args.includes('jsonpath={@}'));
  return JSON.stringify(items.find(r=>r.kind===kind&&r.metadata.name===name));
 };
 const observed=readComponentServingInventory(kube,'control-plane','deployment');
 assert.deepEqual(activeDeploymentPods(observed,'deployment').map(p=>p.metadata.uid),['owned-pod']);
 assert.equal(calls.filter(a=>a.includes('replicasets,pods,jobs')).length,2);
 assert.equal(calls.filter(a=>a.includes('pod')).length,2);assert.equal(calls.filter(a=>a.includes('job')).length,1);
 assert.equal(calls.some(a=>a.includes('-l')||a.at(-1)==='json'),false);
});

test('metadata/full-object races и bounds не скрывают UID, lineage, foreign Pod и новый writer',()=>{
 const retained=retainedCLIJobFixture(),original=[retained.job,retained.pod];
 for(const scenario of ['pod-replaced','owner-changed','job-replaced','job-replaced-after-read','new-writer','metadata-overflow','object-overflow','foreign-job']){
  const items=structuredClone(original);let reads=0;
  const kube=args=>{
   if(args.includes('replicasets,pods,jobs')){
    if(scenario==='metadata-overflow')return 'x'.repeat(1<<20);
    ++reads;
    if(reads===2&&scenario==='new-writer')items.push({kind:'Pod',metadata:{name:'new-writer',uid:'new-writer',namespace:'kodex-system',labels:{'app.kubernetes.io/name':'control-plane'}}});
    if(reads===2&&scenario==='job-replaced-after-read')items[0].metadata.uid='replaced';
    return servingMetadata(items);
   }
   const kind=args.includes('pod')?'Pod':'Job',object=structuredClone(items.find(r=>r.kind===kind));
   if(scenario==='object-overflow')return 'x'.repeat(1<<20);
   if(kind==='Pod'&&scenario==='pod-replaced')object.metadata.uid='replaced';
   if(kind==='Pod'&&scenario==='owner-changed')object.metadata.ownerReferences[0].uid='replaced';
   if(kind==='Job'&&scenario==='job-replaced')object.metadata.uid='replaced';
   if(kind==='Job'&&scenario==='foreign-job')return '';
   return JSON.stringify(object);
  };
  assert.throws(()=>activeDeploymentPods(readComponentServingInventory(kube,'control-plane','deployment'),'deployment'),/COMPONENT_MIGRATION_.*(?:CHANGED|BOUND_EXCEEDED)|STABLE_FOREIGN_SERVING_POD/,scenario);
 }
});

test('Work Chat читает только закреплённые Pod/Job в ограниченных пакетах и повторяет discovery',()=>{
 const retained=retainedCLIJobFixture(),owner={kind:'ReplicaSet',metadata:{name:'owned-rs',uid:'owned-rs',namespace:'kodex-system',
  ownerReferences:[{kind:'Deployment',controller:true,uid:'deployment'}]}};
 const owned=Array.from({length:6},(_,index)=>({kind:'Pod',metadata:{name:`owned-pod-${index}`,uid:`owned-pod-${index}`,namespace:'kodex-system',
  labels:{'app.kubernetes.io/name':'mutated'},ownerReferences:[{kind:'ReplicaSet',controller:true,uid:'owned-rs'}]},status:{phase:'Running'}}));
 const neighbor={kind:'Pod',metadata:{name:'neighbor',uid:'neighbor',namespace:'kodex-system'}};
 const cluster=[owner,...owned,retained.job,retained.pod,neighbor],calls=[];
 const fixture=scenario=>{
  let metadataReads=0;
  return args=>{
   if(args.includes('replicasets,pods,jobs')) {
    metadataReads++;
    if(scenario==='metadata-drift'&&metadataReads===2) {
     const changed=structuredClone(cluster);changed.find(r=>r.kind==='Job').metadata.uid='replacement';return servingMetadata(changed);
    }
    return servingMetadata(cluster);
   }
   const names=args.slice(args.indexOf('get')+1,args.indexOf('--ignore-not-found=true'));
   calls.push(names);assert.ok(names.length<=6);
   assert.ok(names.every(name=>name.startsWith('pod/owned-pod-')||name===`job/${retained.job.metadata.name}`||name==='pod/retained-pod'));
   let items=structuredClone(cluster.filter(value=>names.includes(`${value.kind.toLowerCase()}/${value.metadata.name}`)));
   if(scenario==='unexpected')items.push(neighbor);
   const pod=items.find(r=>r.metadata.name==='owned-pod-0'),job=items.find(r=>r.kind==='Job');
   if(scenario==='wrong-uid'&&pod)pod.metadata.uid='replacement';
   if(scenario==='wrong-job-uid'&&job)job.metadata.uid='replacement';
   if(scenario==='unknown'&&pod)pod.status.phase='Unknown';
   if(scenario==='oversized'&&pod)pod.spec={synthetic:'x'.repeat(1<<20)};
   if(scenario==='missing'&&pod)items=items.filter(r=>r!==pod);
   if(scenario==='duplicate'&&pod)items.push(pod);
   return JSON.stringify({apiVersion:'v1',kind:'List',items});
  };
 };
 const inventory=readComponentServingInventory(fixture(),'control-plane','deployment',{workChatAuthorityRollout:true});
 assert.deepEqual(activeDeploymentPods(inventory,'deployment').map(p=>p.metadata.uid).sort(),owned.map(p=>p.metadata.uid));
 assert.deepEqual(calls.map(names=>names.length),[6,2]);
 for(const [scenario,error] of Object.entries({unexpected:/METADATA_INVALID/,duplicate:/METADATA_INVALID/,
  'wrong-uid':/POD_DISCOVERY_CHANGED/,'wrong-job-uid':/JOB_DISCOVERY_CHANGED/,unknown:/POD_STATE_UNKNOWN/,
  oversized:/OBJECT_BOUND_EXCEEDED/,missing:/POD_DISCOVERY_CHANGED/,'metadata-drift':/POD_DISCOVERY_CHANGED/})){
  assert.throws(()=>readComponentServingInventory(fixture(scenario),'control-plane','deployment',{workChatAuthorityRollout:true}),error,scenario);
 }
});

test('Work Chat подтверждает CP и API одним pre/post discovery без повторного чтения Pod/Job',()=>{
 const retained=retainedCLIJobFixture();
 const scopes=[{name:'control-plane',deploymentUID:'cp',workChatAuthorityRollout:true},{name:'control-api-gateway',deploymentUID:'api'}];
 const readers=scopes.flatMap(scope=>{
  const set={kind:'ReplicaSet',metadata:{name:`${scope.deploymentUID}-rs`,namespace:'kodex-system',uid:`${scope.deploymentUID}-rs`,
   ownerReferences:[{kind:'Deployment',controller:true,uid:scope.deploymentUID}]}};
  const pod={kind:'Pod',metadata:{name:`${scope.deploymentUID}-pod`,namespace:'kodex-system',uid:`${scope.deploymentUID}-pod`,
   labels:{'app.kubernetes.io/name':scope.name},ownerReferences:[{kind:'ReplicaSet',controller:true,uid:set.metadata.uid}]},status:{phase:'Running'}};
  return [set,pod];
 });
 const cluster=[...readers,retained.job,retained.pod];
 for(const drift of [false,true]){
  let metadataReads=0;const batches=[];
  const kube=args=>{
   if(args.includes('replicasets,pods,jobs')) {
    metadataReads++;
    if(drift&&metadataReads===2) {
     const changed=structuredClone(cluster);changed.find(r=>r.metadata.name==='api-pod').metadata.uid='replaced';return servingMetadata(changed);
    }
    return servingMetadata(cluster);
   }
   const names=args.slice(args.indexOf('get')+1,args.indexOf('--ignore-not-found=true'));
   batches.push(names);
   return JSON.stringify({apiVersion:'v1',kind:'List',items:cluster.filter(item=>names.includes(`${item.kind.toLowerCase()}/${item.metadata.name}`))});
  };
  if(drift)assert.throws(()=>readComponentServingInventories(kube,scopes),/POD_DISCOVERY_CHANGED/);
  else assert.deepEqual(readComponentServingInventories(kube,scopes).map(({name,deploymentUID,inventory})=>
   [name,...activeDeploymentPods(inventory,deploymentUID).map(p=>p.metadata.uid)]),[['control-plane','cp-pod'],['control-api-gateway','api-pod']]);
  assert.equal(metadataReads,2);
  assert.deepEqual(batches.flat().sort(),[`job/${retained.job.metadata.name}`,'pod/api-pod','pod/cp-pod','pod/retained-pod']);
 }

 // Изменение версии Pod при той же идентичности фиксируется до CAS, включая
 // обновления после ожидания owner receipt. Соседние workload вне областей.
 cluster.forEach((item,index)=>{item.metadata.resourceVersion=String(index+10);});
 let metadataReads=0,batches=0,bumpFull=false;
 const withVersions=args=>{
  if(args.includes('replicasets,pods,jobs')) {
   metadataReads++;
   assert.ok(args.some(arg=>arg.includes('.metadata.resourceVersion')));
   return servingMetadata(cluster,true);
  }
  batches++;
  const names=args.slice(args.indexOf('get')+1,args.indexOf('--ignore-not-found=true'));
  const selected=structuredClone(cluster.filter(item=>names.includes(`${item.kind.toLowerCase()}/${item.metadata.name}`)));
  if(bumpFull)selected.find(item=>item.metadata.name==='api-pod').metadata.resourceVersion='999';
  return JSON.stringify({apiVersion:'v1',kind:'List',items:selected});
 };
 const bound=readComponentServingInventories(withVersions,scopes,{scopeProof:true})
  .map(({name,deploymentUID,scopeSHA256})=>({name,deploymentUID,scopeSHA256}));
 assert.deepEqual(readCombinedComponentServingScope(withVersions,scopes),bound);
 assert.equal(metadataReads,3); assert.equal(batches,1);
 cluster.push({kind:'Pod',metadata:{name:'unrelated',namespace:'kodex-system',uid:'unrelated',resourceVersion:'200'}});
 assert.deepEqual(readCombinedComponentServingScope(withVersions,scopes),bound);
 cluster.find(item=>item.metadata.name==='api-pod').metadata.resourceVersion='201';
 const changed=readCombinedComponentServingScope(withVersions,scopes);
 assert.equal(changed[0].scopeSHA256,bound[0].scopeSHA256);
 assert.notEqual(changed[1].scopeSHA256,bound[1].scopeSHA256);
 assert.equal(metadataReads,5); assert.equal(batches,1);
 bumpFull=true;
 assert.throws(()=>readComponentServingInventories(withVersions,scopes,{scopeProof:true}),/POD_DISCOVERY_CHANGED/);
});

test('serving inventory исключает только exact завершённую CLI Job, сохраняя foreign guard',()=>{
 for(const [bootstrap,canonicalBackup] of [[false,false],[true,false],[false,true]]) {
  const {job,pod}=retainedCLIJobFixture(bootstrap,canonicalBackup),list={items:[job,pod]};
  assert.deepEqual(activeDeploymentPods(componentServingInventory(list,'control-plane','deployment'),'deployment'),[]);
  const mutations=[
   p=>{p.job.metadata.uid='replaced';},p=>{p.pod.metadata.ownerReferences[0].name='foreign';},p=>{delete p.pod.metadata.ownerReferences[0].uid;},
   p=>{p.job.metadata.name=p.pod.metadata.ownerReferences[0].name='unknown-job';},p=>{p.job.spec.template.spec.serviceAccountName='foreign';},
   p=>{p.job.spec.template.spec.containers[0].args=p.pod.spec.containers[0].args=['unregistered-command'];},
   p=>{p.job.spec.template.spec.containers[0].args.push('--foreign');p.pod.spec.containers[0].args.push('--foreign');},
   p=>{p.pod.spec.containers[0].command=['/usr/local/bin/control-plane'];},p=>{p.pod.spec.containers[0].image='registry.example.invalid/foreign@sha256:'+'b'.repeat(64);},
   p=>{p.job.spec.template.spec.containers[0].command=['/usr/local/bin/control-plane'];},p=>{p.job.status={active:1};},
   p=>{p.pod.status.phase='Running';p.pod.status.containerStatuses[0].state={running:{}};},
   p=>{p.pod.spec.initContainers=[{name:'writer'}];p.pod.status.initContainerStatuses=[{name:'writer',state:{running:{}}}];},
   p=>{p.pod.spec.ephemeralContainers=[{name:'debug'}];p.pod.status.ephemeralContainerStatuses=[{name:'debug',state:{running:{}}}];},
   p=>{p.pod.status.reason='NodeLost';},p=>{p.pod.status.phase='Unknown';},p=>{p.pod.status.conditions=[{type:'Ready',status:'Unknown'}];},
   p=>{delete p.pod.status.containerStatuses;},p=>{p.pod.metadata.ownerReferences=[{kind:'ReplicaSet',controller:true,uid:'foreign'}];}
  ];
  for(const mutate of mutations) {
   const changed=structuredClone({job,pod});mutate(changed);
   assert.throws(()=>activeDeploymentPods(componentServingInventory({items:[changed.job,changed.pod]},'control-plane','deployment'),'deployment'),/STABLE_FOREIGN_SERVING_POD|COMPONENT_MIGRATION_POD_STATE_UNKNOWN/);
  }
 }
});

test('authority rollout чата исключает доказанно завершённый штатный Job предыдущей миграции',()=>{
 const original=retainedCLIJobFixture(), name='control-plane-migrate-work-chat-4c0d95';
 original.job.metadata.name=original.pod.metadata.ownerReferences[0].name=name;
 const serving=({job,pod},workChatAuthorityRollout=true)=>activeDeploymentPods(
  componentServingInventory({items:[job,pod]},'control-plane','deployment',{workChatAuthorityRollout}),'deployment');
 assert.deepEqual(serving(original),[]);
 assert.throws(()=>serving(original,false),/STABLE_FOREIGN_SERVING_POD/);
 for(const change of [
  x=>{x.job.metadata.uid='foreign';},x=>{x.job.status.active=1;},
  x=>{x.pod.status.containerStatuses[0].state= {running:{}};},
  x=>{x.pod.status.reason='NodeLost';},
  x=>{x.job.spec.template.spec.containers[0].args=x.pod.spec.containers[0].args=['shell'];},
  x=>{x.job.spec.template.spec.serviceAccountName='foreign';},
 ]){
  const changed=structuredClone(original);
  change(changed);
  assert.throws(()=>serving(changed),/STABLE_FOREIGN_SERVING_POD|COMPONENT_MIGRATION_POD_STATE_UNKNOWN/);
 }
});

test('canonical backup terminal command связывается только с exact migration044 Job',()=>{
 const original=retainedCLIJobFixture(false,true);
 for(const name of ['control-plane-migrate-20261113000100','control-plane-migration-check-20261114120000','control-plane-migrate-20261114120000-retry']) {
  const {job,pod}=structuredClone(original);job.metadata.name=name;pod.metadata.ownerReferences[0].name=name;
  assert.throws(()=>activeDeploymentPods(componentServingInventory({items:[job,pod]},'control-plane','deployment'),'deployment'),/STABLE_FOREIGN_SERVING_POD/);
 }
 const items=[original.job,original.pod];
 const kube=args=>args.includes('replicasets,pods,jobs')?servingMetadata(items):JSON.stringify(items.find(r=>r.kind===(args.includes('pod')?'Pod':'Job')));
 assert.deepEqual(activeDeploymentPods(readComponentServingInventory(kube,'control-plane','deployment'),'deployment'),[]);
});

test('registered044/045/046 terminal commands accept only their exact factory versions and bounded attempt2',()=>{
 for(const [version,commands] of [['20261114120000',['up-github-repository-scope-backup-compatible']],
  ['20261114130000',['up-sentry-observability','up-sentry-observability-backup-maintenance']],
  ['20261114140000',['up-telegram-notifications','up-telegram-notifications-backup-maintenance']]]){
  for(const command of commands)for(const suffix of ['', '-attempt2']){
   const original=retainedCLIJobFixture(false,true);
   const name=`control-plane-migrate-${version}${suffix}`;
   original.job.metadata.name=original.pod.metadata.ownerReferences[0].name=name;
   original.job.spec.template.spec.containers[0].args=original.pod.spec.containers[0].args=[command];
   const items=[original.job,original.pod];
   const kube=args=>args.includes('replicasets,pods,jobs')?servingMetadata(items):JSON.stringify(items.find(r=>r.kind===(args.includes('pod')?'Pod':'Job')));
   assert.deepEqual(activeDeploymentPods(readComponentServingInventory(kube,'control-plane','deployment'),'deployment'),[]);
   for(const foreignName of [`control-plane-migration-check-${version}`,`control-plane-migrate-${version}-retry`,
    `control-plane-migrate-${version}-attempt3`,`control-plane-migrate-${version==='20261114120000'?'20261114130000':'20261114120000'}`]){
    const {job,pod}=structuredClone(original);job.metadata.name=pod.metadata.ownerReferences[0].name=foreignName;
    assert.throws(()=>activeDeploymentPods(componentServingInventory({items:[job,pod]},'control-plane','deployment'),'deployment'),/STABLE_FOREIGN_SERVING_POD/);
   }
  }
 }
});

test('ART 050 допускает сохранённый terminal Pod только для штатной migration Job',()=>{
 const retained=retainedCLIJobFixture();
 const name='control-plane-migrate-20261121000100';
 retained.job.metadata.name=retained.pod.metadata.ownerReferences[0].name=name;
 retained.job.spec.template.spec.containers[0].args=retained.pod.spec.containers[0].args=['up-artifact-retention-grant-catalog'];
 const marker='kodex.dev/artifact-grant-schema-release';
 retained.job.metadata.annotations={...retained.job.metadata.annotations,[marker]:'a'.repeat(64)};
 const serving=({job,pod})=>activeDeploymentPods(componentServingInventory({items:[job,pod]},'control-plane','deployment'),'deployment');
 assert.deepEqual(serving(retained),[]);
 const items=[retained.job,retained.pod];
 const kube=args=>args.includes('replicasets,pods,jobs')?servingMetadata(items):JSON.stringify(items.find(r=>r.kind===(args.includes('pod')?'Pod':'Job')));
 assert.deepEqual(activeDeploymentPods(readComponentServingInventory(kube,'control-plane','deployment'),'deployment'),[]);
 for(const change of [
  r=>{delete r.job.metadata.annotations[marker];},r=>{r.job.metadata.annotations[marker]='invalid';},
  r=>{r.job.metadata.name=r.pod.metadata.ownerReferences[0].name=name+'-attempt2';},
  r=>{r.job.metadata.name=r.pod.metadata.ownerReferences[0].name='control-plane-migrate-20261121000200';},
  r=>{r.job.status={active:1};},r=>{r.pod.metadata.ownerReferences[0].uid='foreign';},
  r=>{r.pod.spec.containers[0].args=['up-workflow-file-provenance'];},
  r=>{r.pod.status.containerStatuses[0].state={waiting:{}};},
 ]){
  const copy=structuredClone(retained);change(copy);assert.throws(()=>serving(copy),/STABLE_FOREIGN_SERVING_POD/);
 }
});

test('namespace inventory не прячет Deployment descendants при дрейфе serving labels',()=>{
 const rs={kind:'ReplicaSet',metadata:{uid:'owned-rs',ownerReferences:[{kind:'Deployment',controller:true,uid:'deployment'}]}};
 const pod={kind:'Pod',metadata:{uid:'owned-pod',labels:{'app.kubernetes.io/name':'mutated','app.kubernetes.io/component':'migration'},ownerReferences:[{kind:'ReplicaSet',controller:true,uid:'owned-rs'}]},
  spec:{containers:[{name:'control-plane'}]},status:{phase:'Running',containerStatuses:[{name:'control-plane',state:{running:{}}}]}};
 assert.equal(activeDeploymentPods(componentServingInventory({items:[rs,pod]},'control-plane','deployment'),'deployment').length,1);
 const foreign=structuredClone(pod);foreign.metadata.labels['app.kubernetes.io/name']='control-plane';foreign.metadata.ownerReferences[0].uid='foreign-rs';
 assert.throws(()=>activeDeploymentPods(componentServingInventory({items:[rs,foreign]},'control-plane','deployment'),'deployment'),/STABLE_FOREIGN_SERVING_POD/);
 pod.status={phase:'Failed',reason:'NodeLost',containerStatuses:[{name:'control-plane',state:{terminated:{exitCode:1}}}]};
 assert.throws(()=>componentServingInventory({items:[rs,pod]},'control-plane','deployment'),/COMPONENT_MIGRATION_POD_STATE_UNKNOWN/);
});

test('public portable CLI check→stop/join→043→paired handoff→resume использует реальные refs и не повторяет DDL',t=>{
 const f=cli(t,'workspace-unbound-stop','',true);
 const retained=retainedCLIJobFixture(true);f.edit(s=>{s.extraServingInventory=[retained.job,retained.pod];});
 pass(f,'plan','PLANNED');const plan=read(f.plan);
 assert.equal(plan.job.spec.template.spec.containers[0].image,JSON.parse(Buffer.from(f.pair.value.components[0].componentLockRawBase64,'base64')).image_ref);
 assert.equal(plan.imageEvidence.publicationPlan,undefined);
 pass(f,'check');pass(f,'stop','STOPPED');assert.equal(f.read().controller.spec.replicas,0);
 pass(f,'apply');pass(f,'inspect');
 pass(f,'handoff','STAGED');assert.equal(f.read().deployment.spec.replicas,0);assert.equal(f.read().controller.spec.replicas,0);
 const result=JSON.parse(pass(f,'resume','RESUMED').stdout);assert.equal(result.pairReady,true);assert.equal(result.forwardOnly,true);
 const inspected=JSON.parse(pass(f,'inspect').stdout);assert.equal(inspected.pairReady,true);assert.equal(inspected.cpStage,'UPGRADED');
 assert.equal(f.read().gateway.spec.replicas,0);
 const creates=f.read().calls.filter(a=>a.includes('create')).length,patches=f.read().calls.filter(a=>a.includes('patch')&&!a.includes('--dry-run=server')).length;
 pass(f,'resume','RESUMED');pass(f,'apply');
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,creates);
 assert.equal(f.read().calls.filter(a=>a.includes('patch')&&!a.includes('--dry-run=server')).length,patches);
 assert.ok(f.read().calls.some(a=>a.includes('replicasets,pods,jobs')&&!a.includes('-l')&&a.some(v=>v.startsWith('jsonpath='))));
 assert.equal(f.read().calls.some(a=>a.includes('replicasets,pods,jobs')&&a.at(-1)==='json'),false);
 const paths=f.read().patchPaths;assert.ok(paths.length>=10);
 assert.ok(paths.every(path=>path!=='/dev/stdin'&&!existsSync(path)&&!existsSync(dirname(path))));
 for(let i=0;i<paths.length;i+=2)assert.equal(paths[i],paths[i+1]);
});

test('portable owner DB pin: очищенный local socket и отказ при смене backend внутри plan',t=>{
 const f=cli(t,'workspace-unbound-stop','',true);
 f.edit(s=>{s.backendChangeAt=3;});
 const result=f.run('plan');
 assert.notEqual(result.status,0);
 assert.match(result.stderr,/MIGRATION_DATABASE_INSTANCE_CHANGED/);
 assert.equal(f.read().calls.filter(args=>args.includes('patch')||args.includes('create')).length,0);
});

test('portable owner DB pin: сохранённый plan отвергает другой backend до остановки CP',t=>{
 const f=cli(t,'workspace-unbound-stop','',true);
 pass(f,'plan','PLANNED');
 assert.equal(read(f.plan).postgresBackend.systemIdentifier,'18446744073709551615');
 pass(f,'check');
 f.edit(s=>{s.backend={databaseOID:'99'};});
 const result=f.run('stop');
 assert.notEqual(result.status,0);
 assert.match(result.stderr,/MIGRATION_DATABASE_INSTANCE_CHANGED/);
 assert.equal(f.read().calls.filter(args=>args.includes('patch')).length,0);
});

test('pre-DDL API gate отвергает desired replicas>0 при устаревшем нулевом status',t=>{
 const f=cli(t,'workspace-unbound-stop','',true);
 f.edit(s=>{s.gateway.spec.replicas=1;s.gateway.status.replicas=0;});
 const result=f.run('plan');
 assert.notEqual(result.status,0,'desired API replica was hidden by zero status');
 assert.match(result.stderr,/COMPONENT_MIGRATION_MAINTENANCE_(?:JOIN_)?REQUIRED/);
 assert.equal(f.read().calls.filter(args=>args.includes('create')&&!args.includes('--dry-run=server')).length,0);
});

test('pre-DDL API gate сохраняет label-drift descendants через namespace inventory',t=>{
 const f=cli(t,'workspace-unbound-stop','',true);
 f.edit(s=>{s.extraServingInventory=[
  {kind:'ReplicaSet',metadata:{name:'api-drift-rs',uid:'api-drift-rs',namespace:'kodex-system',ownerReferences:[{kind:'Deployment',uid:s.gateway.metadata.uid,controller:true}]}},
  {apiVersion:'v1',kind:'Pod',metadata:{name:'api-drift-pod',uid:'api-drift-pod',namespace:'kodex-system',labels:{'app.kubernetes.io/name':'changed'},
    ownerReferences:[{kind:'ReplicaSet',name:'api-drift-rs',uid:'api-drift-rs',controller:true}]},spec:{containers:[{name:'api'}]},
    status:{phase:'Running',containerStatuses:[{name:'api',state:{running:{}}}]}}
 ];});
 const result=f.run('plan');
 assert.notEqual(result.status,0,'label drift hid a live API descendant');
 assert.match(result.stderr,/COMPONENT_MIGRATION_MAINTENANCE_JOIN_REQUIRED/);
 assert.equal(f.read().calls.filter(args=>args.includes('create')&&!args.includes('--dry-run=server')).length,0);
});

test('portable pair: real kubectl --local принимает regular file во всех пяти CAS переходах',t=>{
 const binary=execFileSync('which',['kubectl'],{encoding:'utf8'}).trim();
 const f=cli(t,'workspace-unbound-stop','',true);f.edit(s=>{s.realKubectl=binary;});
 pass(f,'plan','PLANNED');pass(f,'check');
 const stopped=f.run('stop');assert.equal(stopped.status,0,f.read().realPatchError??stopped.stderr);
 pass(f,'apply');pass(f,'handoff','STAGED');pass(f,'resume','RESUMED');
 const paths=f.read().patchPaths;assert.equal(paths.length,10);
 assert.ok(paths.every(path=>!existsSync(path)&&!existsSync(dirname(path))));
 assert.equal(f.read().controller.spec.replicas,2);assert.equal(f.read().deployment.spec.replicas,3);
});

test('public portable CLI запрещает handoff без DDL/postcondition и после незавершённого controller join',t=>{
 const f=cli(t,'workspace-unbound-stop','',true);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');
 assert.notEqual(f.run('handoff').status,0);
 assert.notEqual(f.run('resume').status,0);
 f.edit(s=>{s.controller.spec.replicas=2;s.controller.status.replicas=2;});
 assert.notEqual(f.run('apply').status,0);assert.equal(f.read().job,undefined);
 f.edit(s=>{s.controller.spec.replicas=0;s.controller.status.replicas=0;});pass(f,'apply');
 f.edit(s=>{s.postcondition={receiptGuardReady:false};});assert.notEqual(f.run('handoff').status,0);
 assert.equal(f.read().deployment.spec.template.spec.containers[0].image,f.pair.value.components[0].expectedImageRef);
});

test('portable pair освобождает patch-file после dry-run/actual error и продолжает только прежний план после inspect',t=>{
 for(const mode of ['pair-dry-run-fail','pair-actual-fail']){
  const f=cli(t,'workspace-unbound-stop','',true);pass(f,'plan','PLANNED');pass(f,'check');
  const bytes=readFileSync(f.plan);f.edit(s=>{s.mode=mode;});assert.notEqual(f.run('stop').status,0);
  const failed=f.read();assert.equal(failed.controller.spec.replicas,2);assert.equal(failed.job,undefined);
  assert.ok(failed.patchPaths.every(path=>!existsSync(path)&&!existsSync(dirname(path))));
  const events=readFileSync(f.evidence,'utf8').trim().split('\n').map(JSON.parse);
  assert.equal(events.some(e=>e.type==='PAIR_STOP_INTENT'),mode==='pair-actual-fail');
  f.edit(s=>{s.mode='';});
  if(mode==='pair-actual-fail'){
   const count=f.read().patchPaths.length;assert.notEqual(f.run('stop').status,0);assert.equal(f.read().patchPaths.length,count);
  }
  pass(f,'inspect');pass(f,'stop','STOPPED');pass(f,'apply');pass(f,'handoff','STAGED');pass(f,'resume','RESUMED');
  assert.deepEqual(readFileSync(f.plan),bytes);
  assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
  assert.ok(f.read().patchPaths.every(path=>!existsSync(path)&&!existsSync(dirname(path))));
 }
});

test('public portable CLI lost handoff ACK восстанавливает observed пару без второго image patch',t=>{
 const f=cli(t,'workspace-unbound-stop','',true);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');pass(f,'apply');
 f.edit(s=>{s.mode='pair-lost-ack';});assert.notEqual(f.run('handoff').status,0);
 const mutations=f.read().calls.filter(a=>a.includes('patch')&&!a.includes('--dry-run=server')).length;
 pass(f,'inspect');pass(f,'handoff','STAGED');
 assert.equal(f.read().calls.filter(a=>a.includes('patch')&&!a.includes('--dry-run=server')).length,mutations);
 pass(f,'resume','RESUMED');
});

test('public portable CLI unknown до pair effect требует fresh inspect перед повторным CAS',t=>{
 const f=cli(t,'workspace-unbound-stop','',true);pass(f,'plan','PLANNED');pass(f,'check');pass(f,'stop','STOPPED');pass(f,'apply');
 f.edit(s=>{s.mode='pair-before-effect';});assert.notEqual(f.run('handoff').status,0);
 const attempts=f.read().calls.filter(a=>a.includes('patch')&&!a.includes('--dry-run=server')).length;
 f.edit(s=>{s.mode='';});assert.notEqual(f.run('handoff').status,0);
 assert.equal(f.read().calls.filter(a=>a.includes('patch')&&!a.includes('--dry-run=server')).length,attempts);
 pass(f,'inspect');pass(f,'handoff','STAGED');pass(f,'resume','RESUMED');
 f.edit(s=>{s.controller.spec.template.spec.containers[0].env.push({name:'FOREIGN',value:'drift'});});
 assert.notEqual(f.run('resume').status,0);
 assert.equal(f.read().controller.spec.template.spec.containers[0].env.at(-1).name,'FOREIGN');
});

test('portable просроченный PASS check разрешает лишь fresh attempt2 до STOP/DDL, сохраняя первый receipt',t=>{
 const f=cli(t,'workspace-unbound-stop','',true);pass(f,'plan','PLANNED');pass(f,'check');
 f.edit(s=>s.checkJob.status.completionTime=new Date(Date.now()-600000).toISOString());
 const expired=f.run('stop');assert.notEqual(expired.status,0);assert.match(expired.stderr+expired.stdout,/MIGRATION_CHECK_PASS_REQUIRED/);
 assert.equal(f.read().deployment.spec.replicas,3);assert.equal(f.read().controller.spec.replicas,2);
 pass(f,'inspect');const original=f.read().checkJob.metadata.uid,previous=f.retry();pass(f,'plan','PLANNED',previous);
 const plan=read(f.plan);assert.equal(plan.attempt,2);assert.equal(plan.predecessor.stage,'CHECK');
 assert.equal(plan.predecessor.jobUID,original);assert.equal(plan.checkIdentity,'plan-id-v1');assert.match(plan.checkJob.metadata.name,/-[a-f0-9]{12}$/);
 pass(f,'check');assert.equal(f.read().previousCheckJob.metadata.uid,original);assert.notEqual(f.read().checkJob.metadata.uid,original);
 assert.equal(f.read().job,undefined);assert.equal(f.read().calls.filter(a=>a.includes('create')).length,2);
 pass(f,'stop','STOPPED');pass(f,'apply');pass(f,'handoff','STAGED');pass(f,'resume','RESUMED');
 const creates=f.read().calls.filter(a=>a.includes('create')).length,third=f.retry();assert.notEqual(f.run('plan',third).status,0);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,creates);assert.equal(f.read().calls.some(a=>a.includes('delete')),false);
});

test('PASS check predecessor не принимает UNKNOWN, изменённый execution, fake receipt и pair effects',t=>{
 for(const scenario of ['missing-readback','wrong-log','replaced','active','terminating','running-init','NodeLost','pair-stop','pair-handoff','ddl-job']){
  const f=cli(t,'workspace-unbound-stop','',true);pass(f,'plan','PLANNED');pass(f,'check');
  if(scenario==='missing-readback')writeFileSync(f.evidence,readFileSync(f.evidence,'utf8').split('\n').filter(line=>!line||JSON.parse(line).type!=='CHECK_READBACK').join('\n'),{mode:0o600});
  else if(scenario.startsWith('pair-'))writeFileSync(f.evidence,readFileSync(f.evidence,'utf8')+JSON.stringify({type:scenario==='pair-stop'?'PAIR_STOP_INTENT':'PAIR_HANDOFF_INTENT',name:'runtime-controller'})+'\n',{mode:0o600});
  else f.edit(s=>{
   if(scenario==='wrong-log')s.checkLog='unconfirmed';
   if(scenario==='replaced')s.checkJob.metadata.uid='replacement';
   if(scenario==='active')s.checkJob.status.active=1;
   if(scenario==='terminating')s.checkJob.status.terminating=1;
   if(scenario==='running-init')s.checkPod.status.initContainerStatuses[0].state={running:{}};
   if(scenario==='NodeLost')s.checkPod.status.reason='NodeLost';
   if(scenario==='ddl-job'){s.job=structuredClone(s.checkJob);s.job.metadata.name=read(f.plan).job.metadata.name;}
  });
  const previous=f.retry(),creates=f.read().calls.filter(a=>a.includes('create')).length;
  assert.notEqual(f.run('plan',previous).status,0,scenario);
  assert.equal(f.read().calls.filter(a=>a.includes('create')).length,creates,scenario);
 }
});

test('ART 050→051 требует исходный каталог, отсутствие работ и подтверждённый join для apply', () => {
  const before = {
    profile:'WORKFLOW_FILE_PROVENANCE_BACKUP_051', database:'control_plane', readOnly:'on',
    gooseVersion:20261121000100, serverVersionNum:180003, backupQualification:'CANONICAL_BACKUP',
    artifactPredecessorApplied:true, publicSequenceSafe:true, historyMatches:true, schemaMatches:true,
    schemaCatalog:{catalogDigest:'58532c2f03d49c8499e9113ce9e6d5a687c92d41581641885bf98396d4ec6ab2'},
    activeRuntimeLeases:0, activeArchiveTasks:0, activeRuntimeRuns:0, activeRunNodes:0, activeSessionTurns:0,
    claimedRuntimeLeases:0, openBuilds:0, pendingAdmissions:0, pendingPromotions:0, activeModelCatalogTasks:0,
    activeRenewalTasks:0, activeIntegrationInvocations:0, activeIntegrationConnectionTests:0,
    activePersonalCredentialTests:0, activeRepositoryBundles:0, activeConfigurationSources:0,
    activeConfigurationWritebacks:0, activeInteractionDeliveries:0, workspaceVolumeIdle:true, oldClaimSessions:0,
  };
  assert.equal(validWorkflowFileProvenanceBackupMigrationPrecondition(before,true),true);
  const runningClaimOwner={...before,oldClaimSessions:6};
  assert.equal(validWorkflowFileProvenanceBackupMigrationPrecondition(runningClaimOwner),true);
  assert.equal(validWorkflowFileProvenanceBackupMigrationPrecondition(runningClaimOwner,true),false);
  for(const [field,value] of Object.entries(before)) {
    if(value===0 && field!=='oldClaimSessions'){
      assert.equal(validWorkflowFileProvenanceBackupMigrationPrecondition({...before,[field]:1},true),false,field);
      assert.equal(validWorkflowFileProvenanceBackupMigrationPrecondition({...before,[field]:undefined},true),false,field);
    }
  }
  for(const change of [{workspaceVolumeIdle:false},{artifactPredecessorApplied:false},{oldClaimSessions:-1},
    {oldClaimSessions:0.5},{historyMatches:false},{publicSequenceSafe:false},{backupQualification:'NONE'}]) {
    assert.equal(validWorkflowFileProvenanceBackupMigrationPrecondition({...before,...change}),false);
  }
  const after={...before,gooseVersion:20261121000200,
    schemaCatalog:{catalogDigest:'31d4205868c2e96b508f8c1ce3572a55477407580486053a23c16044227d80ad'}};
  assert.equal(validWorkflowFileProvenanceBackupMigrationPostcondition(after),true);
  assert.equal(validWorkflowFileProvenanceBackupMigrationPrecondition(after,true),false);
  assert.equal(validWorkflowFileProvenanceBackupMigrationPostcondition({...after,artifactPredecessorApplied:false}),false);
  assert.equal(validWorkflowFileProvenanceBackupMigrationPostcondition({...after,artifactPredecessorApplied:undefined}),false);
});
