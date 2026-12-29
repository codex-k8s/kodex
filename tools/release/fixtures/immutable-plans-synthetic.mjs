import {componentCohortFixture,replaceComponentLock} from './component-cohort-synthetic.mjs';
import {reviewQAEvidenceProof,workspaceVolumeSSHProof} from './immutable-workspace-synthetic.mjs';
import {migrationOwnerDatabaseArgs} from '../migration-owner-database.mjs';
import {sentryObservabilityCatalog} from '../sentry-observability-catalog.gen.mjs';
import {validateStableReceipt} from '../stable-image-publication.mjs';
import {fingerprint} from '../scoped-release.mjs';

// Симулируется только внешнее состояние Kubernetes и ответы владельца БД.
// Миграционный план, Job и журнал строят штатные программы.
export function migrationModel(profile,sourceSHA,context) {
 const f=componentCohortFixture('sentry-observability');
 const apps=Object.fromEntries(f.deployments.map(d=>[d.metadata.name,d]));
 const {clusterUID,namespaceUID}=f.target;
 const common={command:migrationOwnerDatabaseArgs,namespaceUID,jobs:{},events:[],
   backend:{systemIdentifier:'9007199254740993',databaseOID:'16384',database:'control_plane',port:'5432',
     serverAddress:null,serverPort:null}};
 const idle={readOnly:'on',database:'control_plane',oldClaimSessions:0,activeRuntimeRuns:0,activeRunNodes:0,
   activeSessionTurns:0,claimedRuntimeLeases:0,openBuilds:0,pendingAdmissions:0,pendingPromotions:0,
   activeArchiveTasks:0,activeModelCatalogTasks:0,activeRenewalTasks:0};
 if(profile==='sentry-observability'){
  f.value.context=f.target.context=context;
  for(const part of f.value.components){
   const lock=JSON.parse(Buffer.from(part.componentLockRawBase64,'base64'));
   lock.source_sha=part.nodeProof.sourceSHA=sourceSHA;
   replaceComponentLock(part,lock);
  }
  const sentry={readOnly:'on',database:'control_plane',publicSequenceSafe:true,backupQualification:'NONE'};
  return {...common,apps,installation:f.observed.installation,nodes:f.observed.nodes,
    inputs:{'component-publication':f.value,'portable-target':f.target},
    before:{...idle,...sentry,profile:'SENTRY_OBSERVABILITY_PREDECESSOR_V1',gooseVersion:20261114120000,
      schemaCatalog:sentryObservabilityCatalog.normal.before,sentryObservabilityAbsent:true,workspaceOwnerIdle:true,
      activeBackupSessions:0,activeRuntimeLeases:0,activeIntegrationInvocations:0,activeIntegrationConnectionTests:0,
      activePersonalCredentialTests:0,activeRepositoryBundles:0,activeConfigurationSources:0,activeConfigurationWritebacks:0},
    after:{...sentry,profile:'SENTRY_OBSERVABILITY_V1',gooseVersion:20261114130000,schemaCatalog:sentryObservabilityCatalog.normal.after}};
 }
 if(profile!=='workspace-backup')throw Error('Unexpected migration profile');
 const component='control-plane',cp=apps[component],digest='sha256:'+'b'.repeat(64);
 cp.spec.replicas=2;
 cp.spec.template.spec.containers[0].image='registry.local.kodex/kodex/control-plane@sha256:'+'f'.repeat(64);
 cp.metadata.labels={'app.kubernetes.io/name':component,'app.kubernetes.io/part-of':'kodex',
  'kodex.dev/environment':'staging','kodex.dev/local-profile':'stable'};
 for(const key of ['replicas','updatedReplicas','readyReplicas','availableReplicas'])cp.status[key]=2;
 const receipt={schema:'kodex.stable-local-build/v1',component,sourceSHA,contextSHA256:'c'.repeat(64),
  archiveSHA256:'d'.repeat(64),imageDigest:digest,publication:'NOT_RUN',admission:'NOT_RUN',nodePull:'NOT_RUN'};
 const plan={schema:'kodex.stable-image-publication/v2',artifactProfile:'built',context,clusterUID,namespaceUID,
  receipt,image:validateStableReceipt(receipt),archiveSHA256:receipt.archiveSHA256};
 return {...common,apps:{[component]:cp},inputs:{'publication-plan':plan,'publication-evidence':[
  {schema:'kodex.stable-image-publication-attempt/v1',status:'INTENT',mode:'apply',planSHA256:fingerprint(plan),component,digest},
  {status:'PASS',phase:'REGISTRY_PUBLICATION_ONLY',nodePull:'NOT_RUN'}]},
  before:{...idle,profile:'WORKSPACE_BACKUP_PREDECESSOR_V1',gooseVersion:20261026001500,backupReaderCatalog:true,
   workspaceBackupSafeToMigrate:true,workspaceCatalog:true,workspacePurgeGuard:true,purgeNodes:106,purgeEdges:294,
   purgeNodeFingerprint:'a'.repeat(32),purgeEdgeFingerprint:'b'.repeat(32),predecessorProjection:reviewQAEvidenceProof()},
  after:{...workspaceVolumeSSHProof(),profile:'WORKSPACE_RESTORE_BACKUP_V1',gooseVersion:20261028000100,
   restoreCatalog:true,backupReaderCatalog:true}};
}
