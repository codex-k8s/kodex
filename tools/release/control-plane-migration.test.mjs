import test from 'node:test';
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { personalIntegrationsDeliveryPrerequisite } from './personal-integrations-migration-contract.mjs';
import { validatePortableKubeconfig, portableInspection, checkInspectionError,
  unsupportedInspection } from './portable-kubernetes-transport.mjs';
import { execFileSync, spawnSync } from 'node:child_process';
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { planControlPlaneMigration, migrationReadback } from './control-plane-migration.mjs';
import { fingerprint } from './scoped-release.mjs';
const revision = 'a'.repeat(40), source = {path:'/fixture/source',revision};
function fixture(path = source.path) { return {apiVersion:'batch/v1',kind:'Job',metadata:{name:'control-plane-migrate',namespace:'kodex-system',uid:'base-uid',resourceVersion:'1',labels:{'app.kubernetes.io/name':'control-plane','app.kubernetes.io/component':'migration','app.kubernetes.io/part-of':'kodex','kodex.dev/environment':'staging','kodex.dev/local-profile':'hot-reload'}},spec:{selector:{matchLabels:{'controller-uid':'old'}},template:{metadata:{labels:{'controller-uid':'old','job-name':'control-plane-migrate'},annotations:{'kodex.dev/source-content-sha256':'old'}},spec:{serviceAccountName:'control-plane-migrator',automountServiceAccountToken:false,restartPolicy:'Never',containers:[{name:'migrate',image:`golang@sha256:${'b'.repeat(64)}`,command:['/workspace/tools/dev/run-go-command.sh'],args:['services/internal/control-plane','./cmd/cli','up'],securityContext:{readOnlyRootFilesystem:true,allowPrivilegeEscalation:false},env:[{name:'CONTROL_PLANE_POSTGRES_ADMIN_DSN_FILE',value:'/var/run/secrets/kodex/control-plane/postgres-migration/dsn'}],volumeMounts:[{name:'dev-source',mountPath:'/workspace',readOnly:true}]}],volumes:[{name:'dev-source',hostPath:{path}},{name:'postgres-migration',secret:{secretName:'control-plane-postgres-migration'}}]}}},status:{succeeded:1,conditions:[{type:'Complete',status:'True'}]}}; }
const inspect = () => ({revision});
test('migration clones exact owner boundary, replaces only source and bounded Job lifecycle', () => {
 const before=fixture(), snapshot=structuredClone(before), plan=planControlPlaneMigration(before,source,inspect,'fixture'); assert.deepEqual(before,snapshot); assert.equal(plan.job.spec.backoffLimit,0); assert.equal(plan.job.spec.selector,undefined); assert.deepEqual(plan.job.spec.template.metadata.labels,{}); assert.equal(plan.job.spec.template.metadata.annotations['kodex.dev/source-content-sha256'],undefined); assert.deepEqual(plan.job.spec.template.spec.containers[0].env,before.spec.template.spec.containers[0].env); assert.deepEqual(plan.job.spec.template.spec.volumes[1],before.spec.template.spec.volumes[1]);
});
test('foreign profile, active predecessor, command and credential changes reject', () => {
 for (const mutate of [j=>j.metadata.namespace='foreign',j=>j.metadata.labels['kodex.dev/environment']='production',j=>j.status.active=1,j=>j.spec.template.spec.serviceAccountName='admin',j=>j.spec.template.spec.containers[0].args=['down'],j=>j.spec.template.spec.containers[0].env[0].value='/foreign',j=>j.spec.template.spec.containers[0].securityContext.readOnlyRootFilesystem=false]) {const j=fixture();mutate(j);assert.throws(()=>planControlPlaneMigration(j,source,inspect));}
});
test('terminal proof needs exact Job, source and actual goose version', () => {
 const plan=planControlPlaneMigration(fixture(),source,inspect,'fixture');const job=structuredClone(plan.job);job.metadata.uid='created';job.metadata.annotations={'kodex.dev/cp-migration-plan':fingerprint(plan)};job.status={succeeded:1,conditions:[{type:'Complete',status:'True'}]};
 const pod=job.spec.template.spec;pod.dnsPolicy='ClusterFirst';pod.schedulerName='default-scheduler';pod.terminationGracePeriodSeconds=30;pod.serviceAccount=pod.serviceAccountName;for(const container of pod.containers){container.imagePullPolicy='IfNotPresent';container.terminationMessagePath='/dev/termination-log';container.terminationMessagePolicy='File';}
 assert.equal(migrationReadback(job,plan,'goose: successfully migrated database to version: 20260908000300\n').status,'PASS');assert.equal(migrationReadback(job,plan,'goose: current version: 20260908000299').status,'READBACK_UNCONFIRMED');job.spec.template.spec.containers[0].image='foreign';assert.throws(()=>migrationReadback(job,plan,''),/SPEC_CHANGED/);
});
test('migration readback normalizes only empty container mounts omitted by native API; nonempty drift still rejects',()=>{
 for(const field of ['initContainers','containers']){
  const before=fixture();if(field==='initContainers')before.spec.template.spec.initContainers=[{name:'fixture-init',image:`fixture@sha256:${'c'.repeat(64)}`,volumeMounts:[]}];
  else before.spec.template.spec.containers[0].volumeMounts.push({name:'kept',mountPath:'/var/kept',readOnly:true});
  const plan=planControlPlaneMigration(before,source,inspect,'fixture','prompt-service-v3');
  const job=structuredClone(plan.job);job.metadata.uid='created';job.metadata.annotations={'kodex.dev/cp-prompt-service-v3-migration-plan':fingerprint(plan)};job.status={succeeded:1,conditions:[{type:'Complete',status:'True'}]};
  if(field==='containers'){
   // Main migrator имеет обязательный source mount; отдельный container доказывает omitempty.
   plan.job.spec.template.spec.containers.push({name:'fixture-empty',volumeMounts:[]});
   job.spec.template.spec.containers.push({name:'fixture-empty'});
   job.metadata.annotations={'kodex.dev/cp-prompt-service-v3-migration-plan':fingerprint(plan)};
  }else delete job.spec.template.spec.initContainers[0].volumeMounts;
  const index=field==='containers'?1:0, original=structuredClone(job);
  assert.equal(migrationReadback(job,plan,'goose: current version: 20261010150000\n').status,'PASS');
  assert.deepEqual(job,original);
  for(const mounts of [[{name:'foreign',mountPath:'/foreign',readOnly:true}],null,{},'']){
   const changed=structuredClone(job);changed.spec.template.spec[field][index].volumeMounts=mounts;
   assert.throws(()=>migrationReadback(changed,plan,''),/MIGRATION_JOB_SPEC_CHANGED/);
  }
  const reverse=structuredClone(plan);delete reverse.job.spec.template.spec[field][index].volumeMounts;
  const explicit=structuredClone(job);explicit.spec.template.spec[field][index].volumeMounts=[];
  explicit.metadata.annotations={'kodex.dev/cp-prompt-service-v3-migration-plan':fingerprint(reverse)};
  assert.equal(migrationReadback(explicit,reverse,'goose: current version: 20261010150000\n').status,'PASS');
  const removedSource=structuredClone(job);removedSource.spec.template.spec.containers[0].volumeMounts=[];
  assert.throws(()=>migrationReadback(removedSource,plan,''),/MIGRATION_JOB_SPEC_CHANGED/);
 }
});
// Только созданные оснасткой публичные исходники получают доступ для runtime.
// Приватный родитель, планы, квитанции и fake kubectl сюда не входят; umask процесса сохраняется.
function makeFixtureSourceReadable(directory) {
 chmodSync(directory,0o755);
 for(const entry of readdirSync(directory,{withFileTypes:true})) {
  const path=join(directory,entry.name);
  if(entry.isDirectory())makeFixtureSourceReadable(path);
  else {assert.equal(entry.isFile(),true);chmodSync(path,0o644);}
 }
}
function cliFixture(t, profile = 'legacy', missingBase = false) {
 const dir=mkdtempSync('/tmp/cpm-');t.after(()=>rmSync(dir,{recursive:true,force:true}));const repo=join(dir,'source');mkdirSync(repo,{mode:0o755});const migration='services/internal/control-plane/cmd/cli/migrations/20260908000300_email_legacy_package_admission.sql';mkdirSync(join(repo,'services/internal/control-plane/cmd/cli/migrations'),{recursive:true});writeFileSync(join(repo,migration),'-- Синтетическая миграция CLI fixture\n');writeFileSync(join(repo,'services/internal/control-plane/cmd/cli/migrations/20260908000500_email_mailbox_observation_receipts.sql'),'-- Синтетическая additive миграция\n');
 writeFileSync(join(repo,'services/internal/control-plane/cmd/cli/migrations/20260913000100_runtime_materialization_global_identity.sql'),'-- Синтетическая materialization миграция\n');
 writeFileSync(join(repo,'services/internal/control-plane/cmd/cli/migrations/20260913000200_issue_1548_default_runner_readiness.sql'),'-- Синтетическая readiness миграция\n');
 writeFileSync(join(repo,'services/internal/control-plane/cmd/cli/migrations/20260913000300_issue_1556_artifact_retention_trigger.sql'),'-- Синтетическая retention миграция\n');
 writeFileSync(join(repo,'services/internal/control-plane/cmd/cli/migrations/20260914000100_issue_1625_runtime_profile_default.sql'),'-- Синтетическая runtime default миграция\n');
 writeFileSync(join(repo,'services/internal/control-plane/cmd/cli/migrations/20261010150000_prompt_service_v3_continuation.sql'),'-- Синтетическая additive prompt v3 миграция\n');
 writeFileSync(join(repo,'services/internal/control-plane/cmd/cli/migrations/20261014000100_provider_credential_renewal.sql'),'-- Синтетическая additive provider renewal миграция\n');
 writeFileSync(join(repo,'services/internal/control-plane/cmd/cli/migrations/20261016000100_artifact_antivirus_receipts.sql'),'-- Синтетическая additive AV receipt миграция\n');
 writeFileSync(join(repo,'services/internal/control-plane/cmd/cli/migrations/20261019000100_project_purge_recovery.sql'),'-- Синтетическая forward recovery миграция\n');
 writeFileSync(join(repo,'services/internal/control-plane/cmd/cli/migrations/20261019000200_project_purge_indexed_graph.sql'),'-- Синтетическая forward indexed graph миграция\n');
 writeFileSync(join(repo,'services/internal/control-plane/cmd/cli/migrations/20261019000300_project_purge_audit_references.sql'),'-- Синтетическая forward audit references миграция\n');
 writeFileSync(join(repo,'services/internal/control-plane/cmd/cli/migrations/20261019000400_project_purge_deferred_graph.sql'),'-- Синтетическая forward deferred graph миграция\n');
 writeFileSync(join(repo,'services/internal/control-plane/cmd/cli/migrations/20261020000200_provider_financial_catalog_floor.sql'),'-- Синтетическая forward financial миграция\n');
 makeFixtureSourceReadable(repo);
 const git=(...a)=>execFileSync('git',['-C',repo,...a],{stdio:['ignore','pipe','pipe']}).toString().trim();git('init','-q');git('remote','add','origin','https://github.com/codex-k8s/kodex.git');git('add','.');git('-c','user.name=Fixture','-c','user.email=fixture@example.invalid','commit','-qm','Оснастка');const rev=git('rev-parse','HEAD');
 const base=fixture(repo),render=join(dir,'render.json');delete base.metadata.uid;delete base.metadata.resourceVersion;delete base.status;writeFileSync(render,JSON.stringify(base),{mode:0o600});
 const state=join(dir,'state.json'), plan=join(dir,'plan.json'), evidence=join(dir,'evidence.jsonl');writeFileSync(state,JSON.stringify({...(missingBase?{}:{base:fixture(repo)}),deployment:{metadata:{uid:'deployment-uid',resourceVersion:'7'},spec:{replicas:2,template:{spec:{containers:[{name:'control-plane'}]}}}},calls:[],mode:'',profile,replicas:0,pods:[]}),{mode:0o600});const executable=join(dir,'kubectl');writeFileSync(executable,`#!/usr/bin/env node
const fs=require('fs'),path=${JSON.stringify(state)},s=JSON.parse(fs.readFileSync(path)),a=process.argv.slice(2);s.calls.push(a);const save=()=>fs.writeFileSync(path,JSON.stringify(s));const out=x=>{save();process.stdout.write(JSON.stringify(x));};
if(a.includes('view')){save();process.stdout.write(fs.readFileSync(a[1]));}
else if(a.includes('namespace'))out({metadata:{uid:'cluster'}});
else if(a.includes('patch')){const p=JSON.parse(a[a.indexOf('-p')+1]);if(s.mode==='cas'){save();process.exit(1);}if(p[0].value!==s.base.metadata.uid||p[1].value!==s.base.metadata.resourceVersion)process.exit(2);
 if(p[2].op!=='add')process.exit(3);
 if(p[2].path==='/metadata/annotations')s.base.metadata.annotations=p[2].value;
 else {
  const tokens=p[2].path.split('/');
  if(tokens.length!==4||tokens[1]!=='metadata'||tokens[2]!=='annotations'||!s.base.metadata.annotations)process.exit(4);
  s.base.metadata.annotations[tokens[3].replaceAll('~1','/').replaceAll('~0','~')]=p[2].value;
 }
 s.base.metadata.resourceVersion='2';if(s.mode==='reservation-lost-ack'){save();process.exit(1);}out(s.base);}
else if(a.includes('create')){s.job=JSON.parse(fs.readFileSync(0,'utf8'));s.job.metadata.uid='created';s.job.status={succeeded:1,conditions:[{type:'Complete',status:'True'}]};save();if(s.mode==='lost-ack')process.exit(1);out(s.job);}
else if(a.includes('logs')){const versions={'mailbox-observation':'20260908000500','materialization-global':'20260913000100','default-runner-readiness':'20260913000200','artifact-retention-trigger':'20260913000300','runtime-profile-default':'20260914000100','prompt-service-v3':'20261010150000','provider-managed-renewal':'20261014000100','artifact-antivirus-admission':'20261016000100','project-purge-recovery':'20261019000100','project-purge-indexed-graph':'20261019000200','project-purge-audit-references':'20261019000300','project-purge-deferred-graph':'20261019000400'};save();process.stdout.write('goose: successfully migrated database to version: '+(s.logVersion??versions[s.profile]??'20260908000300')+'\\n');}
else if(a.includes('deployment'))out({...s.deployment,spec:{...s.deployment.spec,replicas:s.replicas}});
else if(a.includes('pods'))out({items:s.pods});
else if(a.includes('jobs'))out({items:[...(s.base?[s.base]:[]),...(s.job?[s.job]:[])]});
else if(a.includes('control-plane-migrate')){if(s.base){out(s.base);}else{save();if(!a.includes('--ignore-not-found=true'))process.exit(1);}}
else if(s.job)out(s.job);else{save();if(!a.includes('--ignore-not-found=true'))process.exit(1);}
`,{mode:0o700});chmodSync(executable,0o700);
 const run=(phase,extra=[])=>spawnSync(process.execPath,[new URL('./control-plane-migration.mjs',import.meta.url).pathname,phase,'--context','staging','--plan',plan,...(profile==='legacy'?[]:['--profile',profile]),...(phase==='plan'?['--source',repo,'--revision',rev,...(missingBase?['--base-render',render]:[])]:['--evidence',evidence]),...(phase==='apply'?['--confirm','APPLY-STAGING-CP-MIGRATION']:[]),...extra],{env:{...process.env,PATH:`${dir}:${process.env.PATH}`},encoding:'utf8',timeout:15000});
 return {run,dir,plan,read:()=>JSON.parse(readFileSync(state)),edit:(fn)=>{const s=JSON.parse(readFileSync(state));fn(s);writeFileSync(state,JSON.stringify(s));},evidence};
}
test('public CLI plan → CAS reserve → create → inspect; repeated apply never creates again',t=>{const f=cliFixture(t);for(const phase of ['plan','apply','inspect','apply']){const r=f.run(phase);assert.equal(r.status,0,r.stderr);assert.equal(JSON.parse(r.stdout).status,phase==='plan'?'PLANNED':'PASS');}assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);assert.equal(f.read().calls.filter(a=>a.includes('patch')).length,1);});
test('public CLI lost create ACK recovers only readback, no second Job',t=>{const f=cliFixture(t);assert.equal(f.run('plan').status,0);f.edit(s=>s.mode='lost-ack');assert.notEqual(f.run('apply').status,0);assert.equal(f.run('inspect').status,0);assert.equal(f.run('apply').status,0);assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);assert.match(readFileSync(f.evidence,'utf8'),/UNKNOWN/);});
test('public CLI CAS failure and malformed flags never create',t=>{const f=cliFixture(t);assert.equal(f.run('plan').status,0);f.edit(s=>s.mode='cas');assert.notEqual(f.run('apply').status,0);assert.notEqual(f.run('apply').status,0);assert.equal(f.read().calls.filter(a=>a.includes('create')).length,0);assert.notEqual(f.run('inspect',['--confirm','APPLY-STAGING-CP-MIGRATION']).status,0);});

test('public CLI lost reservation ACK: inspect and same-plan resume do not PATCH again',t=>{
 const f=cliFixture(t), key='kubectl.kubernetes.io/last-applied-configuration';
 f.edit(s=>{s.base.metadata.annotations={[key]:'private-configuration'};});
 assert.equal(f.run('plan').status,0);f.edit(s=>s.mode='reservation-lost-ack');
 assert.notEqual(f.run('apply').status,0);let result=f.run('inspect');assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).status,'RESERVED_NOT_CREATED');
 assert.equal(f.read().base.metadata.annotations[key],'private-configuration');
 assert.doesNotMatch(JSON.stringify(f.read().calls)+readFileSync(f.evidence,'utf8'),/private-configuration/);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,0);result=f.run('apply');assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).status,'PASS');assert.equal(f.read().calls.filter(a=>a.includes('patch')).length,1);assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);assert.match(readFileSync(f.evidence,'utf8'),/UNKNOWN/);});
test('public CLI reservation not applied is observable; foreign marker cannot resume',t=>{const f=cliFixture(t);assert.equal(f.run('plan').status,0);f.edit(s=>s.mode='cas');assert.notEqual(f.run('apply').status,0);const result=f.run('inspect');assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).status,'RESERVATION_NOT_APPLIED');assert.notEqual(f.run('apply').status,0);f.edit(s=>s.base.metadata.annotations={'kodex.dev/cp-migration-plan':'foreign'});assert.notEqual(f.run('inspect').status,0);assert.notEqual(f.run('apply').status,0);assert.equal(f.read().calls.filter(a=>a.includes('patch')).length,1);assert.equal(f.read().calls.filter(a=>a.includes('create')).length,0);});

test('public CLI mailbox observation profile requires stopped CP/publisher and exact new migration',t=>{const f=cliFixture(t,'mailbox-observation');assert.equal(f.run('plan').status,0);f.edit(s=>s.replicas=2);assert.notEqual(f.run('apply').status,0);f.edit(s=>{s.replicas=0;s.pods=[{status:{phase:'Running'}}];});assert.notEqual(f.run('apply').status,0);assert.equal(f.read().calls.filter(a=>a.includes('create')).length,0);f.edit(s=>s.pods=[]);const result=f.run('apply');assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).status,'PASS');assert.equal(f.read().job.metadata.name,'control-plane-migrate-20260908000500');});
test('public CLI materialization profile applies exact additive migration without CP maintenance',t=>{const f=cliFixture(t,'materialization-global');assert.equal(f.run('plan').status,0);f.edit(s=>s.replicas=2);const result=f.run('apply');assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).status,'PASS');assert.equal(f.read().job.metadata.name,'control-plane-migrate-20260913000100');assert.equal(f.read().calls.filter(a=>a.includes('deployment')).length,0);});
test('public CLI default runner readiness profile applies exact additive migration without CP maintenance',t=>{const f=cliFixture(t,'default-runner-readiness');assert.equal(f.run('plan').status,0);f.edit(s=>s.replicas=2);const result=f.run('apply');assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).status,'PASS');assert.equal(f.read().job.metadata.name,'control-plane-migrate-20260913000200');assert.equal(f.read().calls.filter(a=>a.includes('deployment')).length,0);});
test('public CLI artifact retention trigger profile applies exact additive migration without CP maintenance',t=>{const f=cliFixture(t,'artifact-retention-trigger');assert.equal(f.run('plan').status,0);f.edit(s=>s.replicas=2);const result=f.run('apply');assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).status,'PASS');assert.equal(f.read().job.metadata.name,'control-plane-migrate-20260913000300');assert.equal(f.read().calls.filter(a=>a.includes('deployment')).length,0);});
test('public CLI runtime profile default applies exact migration without CP maintenance',t=>{const f=cliFixture(t,'runtime-profile-default');assert.equal(f.run('plan').status,0);f.edit(s=>s.replicas=2);const result=f.run('apply');assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).status,'PASS');assert.equal(f.read().job.metadata.name,'control-plane-migrate-20260914000100');assert.equal(f.read().calls.filter(a=>a.includes('deployment')).length,0);});
test('public CLI prompt v3 profile preserves owner boundary and replays exact additive migration without a second Job',t=>{
 const f=cliFixture(t,'prompt-service-v3');assert.equal(f.run('plan').status,0);f.edit(s=>s.replicas=2);
 for(const phase of ['apply','inspect','apply']){const result=f.run(phase);assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).migrationVersion,'20261010150000');}
 const state=f.read();assert.equal(state.job.metadata.name,'control-plane-migrate-20261010150000');assert.deepEqual(Object.keys(state.job.metadata.annotations),['kodex.dev/cp-prompt-service-v3-migration-plan']);
 const actualPod=structuredClone(state.job.spec.template.spec),expectedPod=structuredClone(state.base.spec.template.spec);assert.deepEqual(actualPod.volumes.at(-1),{name:'dev-application-source',hostPath:{path:expectedPod.volumes[0].hostPath.path,type:'Directory'}});actualPod.volumes.pop();assert.equal(actualPod.containers[0].volumeMounts[0].name,'dev-application-source');actualPod.containers[0].volumeMounts[0].name='dev-source';assert.deepEqual(actualPod,expectedPod);
 assert.equal(state.calls.filter(a=>a.includes('deployment')).length,0);assert.equal(state.calls.filter(a=>a.includes('create')).length,1);assert.equal(state.calls.filter(a=>a.includes('patch')).length,1);
});
test('public CLI prompt v3 rejects stale or future goose proof without repeating the mutation',t=>{
 const f=cliFixture(t,'prompt-service-v3');assert.equal(f.run('plan').status,0);f.edit(s=>s.logVersion='20260904000639');
 let result=f.run('apply');assert.notEqual(result.status,0);assert.equal(JSON.parse(result.stdout).status,'READBACK_UNCONFIRMED');
 f.edit(s=>s.logVersion='20261010150001');result=f.run('inspect');assert.notEqual(result.status,0);assert.equal(JSON.parse(result.stdout).status,'READBACK_UNCONFIRMED');
 f.edit(s=>delete s.logVersion);result=f.run('inspect');assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).status,'PASS');assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);
});
test('prompt v3 keeps a closed profile catalog and rejects a foreign annotation or source',()=>{
 assert.throws(()=>planControlPlaneMigration(fixture(),source,inspect,'fixture','prompt-service-v4'),/MIGRATION_PROFILE_INVALID/);
 const plan=planControlPlaneMigration(fixture(),source,inspect,'fixture','prompt-service-v3'),job=structuredClone(plan.job);job.metadata.uid='created';job.metadata.annotations={'kodex.dev/cp-migration-plan':fingerprint(plan)};job.status={conditions:[{type:'Complete',status:'True'}]};
 assert.throws(()=>migrationReadback(job,plan,''),/MIGRATION_JOB_SCOPE_MISMATCH/);job.metadata.annotations={'kodex.dev/cp-prompt-service-v3-migration-plan':fingerprint(plan)};job.spec.template.spec.volumes[0].hostPath.path='/foreign';assert.throws(()=>migrationReadback(job,plan,''),/MIGRATION_JOB_SPEC_CHANGED/);
});
test('expired base Job uses private render and live Deployment CAS without duplicate effects',t=>{const f=cliFixture(t,'materialization-global',true);let result=f.run('plan');assert.equal(result.status,0,result.stderr);result=f.run('apply');assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).status,'PASS');assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);result=f.run('inspect');assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).status,'PASS');result=f.run('apply');assert.equal(result.status,0,result.stderr);assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);});
test('expired base Job fallback rejects Deployment CAS drift before create',t=>{const f=cliFixture(t,'materialization-global',true);assert.equal(f.run('plan').status,0);f.edit(s=>s.deployment.metadata.resourceVersion='8');const result=f.run('apply');assert.notEqual(result.status,0);assert.equal(f.read().calls.filter(a=>a.includes('create')).length,0);});
test('managed renewal migration pins exact version and never repeats Job creation',t=>{
 const f=cliFixture(t,'provider-managed-renewal');assert.equal(f.run('plan').status,0);
 let result=f.run('apply');assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).migrationVersion,'20261014000100');
 f.edit(s=>s.logVersion='20261014000101');result=f.run('inspect');assert.notEqual(result.status,0);assert.equal(JSON.parse(result.stdout).status,'READBACK_UNCONFIRMED');
 f.edit(s=>delete s.logVersion);result=f.run('inspect');assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).status,'PASS');
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);
});

test('financial observations require exact forward version and preserve additive replay',t=>{
 const f=cliFixture(t,'provider-financial-observations');
 assert.equal(f.run('plan').status,0);
 f.edit(s=>{s.replicas=2;s.logVersion='20261020000100';});
 let result=f.run('apply');assert.notEqual(result.status,0);
 assert.equal(JSON.parse(result.stdout).status,'READBACK_UNCONFIRMED');
 f.edit(s=>s.logVersion='20261020000200');
 for(const phase of ['inspect','apply']){result=f.run(phase);assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).migrationVersion,'20261020000200');}
 assert.equal(f.read().job.metadata.name,'control-plane-migrate-20261020000200');
 assert.deepEqual(Object.keys(f.read().job.metadata.annotations),['kodex.dev/cp-provider-financial-migration-plan']);
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);
 assert.equal(f.read().calls.filter(a=>a.includes('deployment')).length,0);
});

test('AV admission migration pins exact forward version and preserves replay', t => {
 const f=cliFixture(t,'artifact-antivirus-admission');assert.equal(f.run('plan').status,0);
 for(const phase of ['apply','inspect','apply']){const result=f.run(phase);assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).migrationVersion,'20261016000100');}
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);
 f.edit(s=>s.logVersion='20261014000100');const result=f.run('inspect');assert.notEqual(result.status,0);assert.equal(JSON.parse(result.stdout).status,'READBACK_UNCONFIRMED');
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);
});

test('purge recovery migration pins exact forward version without duplicate mutation', t => {
 const f=cliFixture(t,'project-purge-recovery');assert.equal(f.run('plan').status,0);
 for(const phase of ['apply','inspect','apply']){const result=f.run(phase);assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).migrationVersion,'20261019000100');}
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);
 f.edit(s=>s.logVersion='20261016000100');const result=f.run('inspect');assert.notEqual(result.status,0);assert.equal(JSON.parse(result.stdout).status,'READBACK_UNCONFIRMED');
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);
});

test('indexed purge graph migration pins exact forward version and rejects predecessor readback', t => {
 const f=cliFixture(t,'project-purge-indexed-graph');assert.equal(f.run('plan').status,0);
 for(const phase of ['apply','inspect','apply']){const result=f.run(phase);assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).migrationVersion,'20261019000200');}
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);
 f.edit(s=>s.logVersion='20261019000100');const result=f.run('inspect');assert.notEqual(result.status,0);assert.equal(JSON.parse(result.stdout).status,'READBACK_UNCONFIRMED');
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);
});

test('purge audit references migration pins exact forward version without duplicate job', t => {
 const f=cliFixture(t,'project-purge-audit-references');assert.equal(f.run('plan').status,0);
 for(const phase of ['apply','inspect','apply']){const result=f.run(phase);assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).migrationVersion,'20261019000300');}
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);
 f.edit(s=>s.logVersion='20261019000200');const result=f.run('inspect');assert.notEqual(result.status,0);assert.equal(JSON.parse(result.stdout).status,'READBACK_UNCONFIRMED');
});

test('purge deferred graph migration pins exact forward version without duplicate job', t => {
 const f=cliFixture(t,'project-purge-deferred-graph');assert.equal(f.run('plan').status,0);
 for(const phase of ['apply','inspect','apply']){const result=f.run(phase);assert.equal(result.status,0,result.stderr);assert.equal(JSON.parse(result.stdout).migrationVersion,'20261019000400');}
 assert.equal(f.read().calls.filter(a=>a.includes('create')).length,1);
 f.edit(s=>s.logVersion='20261019000300');const result=f.run('inspect');assert.notEqual(result.status,0);assert.equal(JSON.parse(result.stdout).status,'READBACK_UNCONFIRMED');
});

function syntheticConnection(){
 return {'current-context':'k3d-fixture',contexts:[{name:'k3d-fixture',context:{cluster:'c',user:'u'}}],
  clusters:[{name:'c',cluster:{server:'https://fixture.invalid'}}],users:[{name:'u',user:{token:'hidden-fixture'}}]};
}

test('Снимок мастера принимает встроенные ключи и отклоняет внешнюю авторизацию и прокси',()=>{
 const validate=value=>validatePortableKubeconfig(Buffer.from(JSON.stringify(value)),'k3d-fixture');
 const certificate=syntheticConnection();
 certificate.users[0].user={'client-certificate-data':'fixture','client-key-data':'fixture'};
 validate(certificate);
 for(const key of ['proxy-url','certificate-authority','insecure-skip-tls-verify']){
  const value=syntheticConnection();value.clusters[0].cluster[key]='fixture';
  assert.throws(()=>validate(value),/PORTABLE_KUBERNETES_CONNECTION_REJECTED/);
 }
 for(const key of ['as','tokenFile','client-key','client-certificate','exec','auth-provider']){
  const value=syntheticConnection();value.users[0].user[key]='fixture';
  assert.throws(()=>validate(value),/PORTABLE_KUBERNETES_CONNECTION_REJECTED/);
 }
});

test('Вложенный inspect Telegram обращается к кластеру только с проверенным снимком',t=>{
 const dir=mkdtempSync('/tmp/kodex-transport-');
 t.after(()=>rmSync(dir,{recursive:true,force:true}));
 const original=join(dir,'input'),snapshot=join(dir,'snapshot'),log=join(dir,'reads');
 const raw=JSON.stringify(syntheticConnection()),sha=createHash('sha256').update(raw).digest('hex');
 const save=(path,data)=>writeFileSync(path,data,{mode:0o600});
 save(original,raw);save(snapshot,raw);
 writeFileSync(join(dir,'kubectl'),`#!${process.execPath}
const fs=require('node:fs'),args=process.argv.slice(2);
if(args.includes('view')){
 if(args[1]!==__dirname+'/input')process.exit(1);
 process.stdout.write(fs.readFileSync(args[1]));process.exit(0);
}
fs.appendFileSync(__dirname+'/reads',args[1]+'\\n');
process.exit(1);
`,{mode:0o700});
 function inspect(digest){
  const env={PATH:dir,HOME:dir,KUBECONFIG:snapshot};
  if(digest!==undefined)env.KODEX_PORTABLE_CONNECTION_SHA256=digest;
  // Первая попытка чтения UID завершается отказом в модели kubectl.
  const result=spawnSync(process.execPath,[new URL('./control-plane-migration.mjs',import.meta.url).pathname,
   'inspect','--context','k3d-fixture','--kubeconfig',original,'--profile','telegram-notifications',
   '--plan',join(dir,'plan'),'--evidence',join(dir,'journal')],{timeout:5000,env,encoding:'utf8'});
  assert.equal(result.status,1);
  assert.doesNotMatch(result.stdout+result.stderr,/hidden-fixture/);
 }
 inspect();assert.equal(readFileSync(log,'utf8'),original+'\n');
 save(log,'');
 inspect(sha);assert.equal(readFileSync(log,'utf8'),snapshot+'\n');
 save(log,'');
 inspect('0'.repeat(64));
 save(original,'changed');inspect(sha);
 save(original,raw);rmSync(snapshot);execFileSync('mkfifo',[snapshot]);inspect(sha);
 assert.equal(readFileSync(log,'utf8'),'');
});

test('Осмотр с закреплённым именем использует снимок, не меняет план и распознаёт отказ прежней версии',t=>{
 const f=cliFixture(t),snapshot=join(f.dir,'snapshot'),original=join(f.dir,'original');
 const raw=JSON.stringify(syntheticConnection()).replaceAll('k3d-fixture','staging');
 for(const path of [snapshot,original])writeFileSync(path,raw,{mode:0o600});
 assert.equal(f.run('plan').status,0);
 // Воспроизводим дополнительное поле исторических профилей до создания
 // журнала. После фиксации плана ни его байты, ни привязку не меняем.
 const plan={...JSON.parse(readFileSync(f.plan)),kubeconfig:original};
 writeFileSync(f.plan,JSON.stringify(plan)+'\n');
 const before=readFileSync(f.plan);
 assert.equal(f.run('apply').status,0);
 const start=f.read().calls.length;
 const env={PATH:f.dir+':'+process.env.PATH,HOME:f.dir};
 const cmd=[new URL('./control-plane-migration.mjs',import.meta.url).pathname,'inspect',
  '--context','staging','--kubeconfig',original,'--plan',f.plan,'--evidence',f.evidence];
 const extra={KUBECONFIG:snapshot,KODEX_PORTABLE_CONNECTION_SHA256:createHash('sha256').update(raw).digest('hex'),
  PATH:env.PATH};
 const previous=Object.fromEntries(Object.keys(extra).map(key=>[key,process.env[key]]));
 let child;
 try{
  Object.assign(process.env,extra);
  child=portableInspection(cmd,env,plan);
  assert.throws(()=>portableInspection(cmd,env,{...plan,kubeconfig:snapshot}),/PORTABLE_KUBERNETES_CONNECTION_REJECTED/);
 }finally{
  for(const [key,value] of Object.entries(previous)){
   if(value===undefined)delete process.env[key];else process.env[key]=value;
  }
 }
 assert.equal(child.args.includes(original),false);
 assert.equal(Object.values(child.env).includes(original),false);
 const run=variables=>spawnSync(process.execPath,child.args,{env:variables,encoding:'utf8',timeout:15000});
 const result=run(child.env);
 assert.equal(result.status,0,result.stderr);
 assert.equal(JSON.parse(result.stdout).status,'PASS');
 assert.deepEqual(readFileSync(f.plan),before);
 const reads=f.read().calls.slice(start).filter(args=>!args.includes('view'));
 assert.ok(reads.length>0&&reads.every(args=>args[0]==='--kubeconfig'&&args[1]===snapshot));
 const count=f.read().calls.length;
 assert.equal(run({...child.env,KODEX_PORTABLE_INSPECTION_SHA256:'0'.repeat(64)}).status,1);
 assert.equal(f.read().calls.length,count);
 // Моделируем прежний исполнитель, которому неизвестен протокол
 // сопоставления снимка. Сравнение пути выполняет реальный CLI профиля.
 const previousPlan=join(f.dir,'previous.json');
 writeFileSync(previousPlan,JSON.stringify({profile:'personal-integrations',apiMaintenance:{},
  deliveryPrerequisite:personalIntegrationsDeliveryPrerequisite,kubeconfig:original}),{mode:0o600});
 const historical=[...child.args,'--profile','personal-integrations'];
 historical[historical.indexOf('--plan')+1]=previousPlan;
 const mismatch=spawnSync(process.execPath,historical,{env:{...env,KUBECONFIG:snapshot},encoding:'utf8',timeout:15000});
 assert.equal(mismatch.status,1);
 assert.equal(JSON.parse(mismatch.stderr).code,'MIGRATION_KUBECONFIG_CHANGED');
 assert.throws(()=>checkInspectionError(mismatch,child.env),{message:unsupportedInspection});
 checkInspectionError(mismatch,env);
 checkInspectionError({status:1,stderr:'private-sentinel'},child.env);
});
