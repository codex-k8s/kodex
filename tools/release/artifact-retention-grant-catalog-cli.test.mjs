import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {chmodSync,copyFileSync,mkdirSync,mkdtempSync,readFileSync,realpathSync,rmSync,writeFileSync} from 'node:fs';
import {once} from 'node:events';
import {Worker} from 'node:worker_threads';
import {tmpdir} from 'node:os';
import {dirname,join,resolve} from 'node:path';
import {fileURLToPath,pathToFileURL} from 'node:url';
import {routineMigrationAPIFixture} from './fixtures/routine-migration-api-synthetic.mjs';

// ART050 относится к исходному ряду миграций по 051. Более поздние SQL
// закрывают этот путь даже с правильной Job. Собираем отдельный чистый
// тестовый Git с текущим исполнителем и разрешённым составом миграций.
async function stage(t,prerequisites=false) {
 const root=resolve(fileURLToPath(new URL('../../',import.meta.url)));
 const directory=mkdtempSync(join(tmpdir(),'kodex-art050-'));
 t.after(()=>rmSync(directory,{recursive:true,force:true}));
 const source=join(directory,'source'),migrations='services/internal/control-plane/cmd/cli/migrations/';
 const git=(path,...args)=>execFileSync('git',['-C',path,...args],{encoding:'utf8',timeout:15000,stdio:'pipe'});
 const names=git(root,'ls-files','-z','--',migrations,'services/internal/internal-rpc-authority/cmd/cli/migrations',
  'services/internal/internal-rpc-authority/cmd/cli/sql','deploy/k8s','tools/release','tools/dev','tools/deploy',
  'tools/install/secret-projections.json','infra/public-ingress').split('\0').filter(Boolean);
 const mask=process.umask(0o022);
 try{
  for(const name of names){
   if(name.startsWith(migrations)&&name.slice(migrations.length,migrations.length+14)>'20261121000200')continue;
   if(!name.startsWith('deploy/k8s/')&&!/\.(?:mjs|cjs|sql|yaml|json)$/.test(name))continue;
   const from=join(root,name),to=join(source,name);
   assert.equal(realpathSync(from),from);
   mkdirSync(dirname(to),{recursive:true});
   copyFileSync(from,to);
   chmodSync(to,0o644);
  }
 }finally{process.umask(mask);}
 git(source,'init','-q');
 git(source,'remote','add','origin','https://github.com/codex-k8s/kodex.git');
 git(source,'add','.');
 git(source,'-c','user.name=Fixture','-c','user.email=fixture@example.invalid','commit','-qm','Макет миграции ART050');
 // Полномочия владельца 107 закрепляют также путь и ревизию исполнителя.
 const {prepareArtifactCatalogPrerequisites}=await import(pathToFileURL(join(source,'tools/release/fixtures/artifact-catalog-authority-synthetic.mjs')));
 const fixture=await routineMigrationAPIFixture(t,{profile:'personal-integrations-backup',stagedArtifactCatalog:true,isolatedStage:true,
  applicationSource:{path:source,revision:git(source,'rev-parse','HEAD').trim()},executorSource:source,
  prepareStagedArtifactCatalog:prerequisites?context=>prepareArtifactCatalogPrerequisites(t,context):undefined});
 if(prerequisites){
  // Сотни отдельных kubectl работают с одним симулятором. Его модули
  // загружаются один раз, а CLI и журнал остаются отдельными процессами.
  const worker=new Worker(new URL('./fixtures/artifact-catalog-peer-synthetic.mjs',import.meta.url),{workerData:fixture.directory});
  t.after(()=>worker.terminate());
  assert.deepEqual(await once(worker,'message'),['READY']);
  writeFileSync(join(fixture.directory,'bin','kubectl'),`#!${process.execPath}
const args=process.argv.slice(2);
const input=args.includes('exec')||args.includes('create')?require('node:fs').readFileSync(0,'utf8'):'';
const client=require('node:net').connect(require('node:path').join(__dirname,'..','model'));
client.setTimeout(8000,()=>client.destroy(Error('Fixture timeout')));
let reply='';
client.setEncoding('utf8');
client.on('data',part=>{reply+=part;});
client.on('end',()=>{
 if(reply.startsWith('OK'))process.stdout.write(reply.slice(2));
 else process.exitCode=reply==='LOST'?9:7;
});
client.end(JSON.stringify({args,input}));
`);
 }
 return fixture;
}

function evidence(fixture) {
 return readFileSync(join(fixture.directory,'migration.jsonl'),'utf8');
}

function successful(result,fixture) {
 assert.equal(result.status,0,result.stderr+'\n'+(fixture.state().diagnostic??''));
 return JSON.parse(result.stdout);
}

test('ART050 CLI планирует Job из переданного STAGED cohort, сохраняя журнал',async t=>{
 const f=await stage(t);
 const before=evidence(f);
 const result=successful(f.runArtifactCatalog('plan'),f);
 assert.equal(result.status,'PLAN_ONLY');
 assert.equal(result.jobName,'control-plane-migrate-20261121000100');
 assert.equal(result.imageRef,f.migration.job.spec.template.spec.containers[0].image);
 assert.match(result.planSHA256,/^[a-f0-9]{64}$/);
 assert.equal(evidence(f),before);
 const observed=f.state();
 assert.equal(observed.calls.filter(({args})=>args.includes('create')&&args.includes('--dry-run=server')).length,1);
 assert.deepEqual(observed.effects,[]);
 assert.equal(observed.artifactJob,undefined);
});

test('ART050 CLI закрывает план при активном backup producer до Job dry-run',async t=>{
 const f=await stage(t);
 const before=evidence(f);
 f.edit(state=>{state.otherBackupProducer={kind:'CronJob',metadata:{
  name:'backup-controller-unconfirmed',namespace:'kodex-system',uid:'00000000-0000-4000-8000-000000000467',
 },spec:{}};});
 const result=f.runArtifactCatalog('plan');
 assert.notEqual(result.status,0);
 assert.match(result.stderr,/BACKUP_MAINTENANCE_OTHER_PRODUCER_PRESENT/);
 assert.equal(evidence(f),before);
 assert.equal(f.state().calls.some(({args})=>args.includes('create')),false);
});

test('ART050 CLI не создаёт Job без подтверждённых deployment prerequisites',async t=>{
 const f=await stage(t);
 const plan=successful(f.runArtifactCatalog('plan'),f);
 const result=f.runArtifactCatalog('apply',['--artifact-grant-catalog-plan-sha',plan.planSHA256]);
 assert.notEqual(result.status,0);
 assert.match(result.stderr,/PERSONAL_INTEGRATIONS_RELEASE_REFERENCES_REJECTED/);
 assert.deepEqual(f.state().effects,[]);
 assert.equal(evidence(f).includes('PERSONAL_ARTIFACT_GRANT_CATALOG_CREATE_INTENT'),false);
});

test('ART050 CLI применяет точный план и восстанавливает квитанцию при потерянном ACK',async t=>{
 const f=await stage(t,true);
 const prerequisiteWrites=f.state().artifactPrerequisites.writes;
 const planned=successful(f.runArtifactCatalog('plan'),f);
 f.edit(state=>{state.artifactLostACK=true;});
 const lost=f.runArtifactCatalog('apply');
 assert.ifError(lost.error);
 assert.notEqual(lost.status,0,lost.stderr);
 assert.match(lost.stderr,/PERSONAL_ARTIFACT_GRANT_CATALOG_CREATE_UNKNOWN/,f.state().diagnostic);
 assert.deepEqual(f.state().effects,['artifact-grant-catalog']);
 const applied=successful(f.runArtifactCatalog('apply'),f);
 assert.equal(applied.status,'ARTIFACT_GRANT_CATALOG_APPLIED');
 assert.equal(applied.schemaVersion,20261121000100);
 assert.equal(applied.planSHA256,planned.planSHA256);
 assert.equal(applied.jobUID,f.state().artifactJob.metadata.uid);
 assert.deepEqual(f.state().artifactPrerequisites.writes,prerequisiteWrites);
 const inspected=successful(f.runInspect(),f);
 assert.equal(inspected.cpStage,'STAGED');
 assert.equal(inspected.schemaPostcondition,'PASS');
 assert.equal(inspected.servingSchema.jobUID,applied.jobUID);
 assert.equal(inspected.servingSchema.version,applied.schemaVersion);
 const state=f.state();
 assert.deepEqual(state.effects,['artifact-grant-catalog']);
 assert.equal(state.calls.filter(({args})=>args.includes('create')&&!args.includes('--dry-run=server')).length,1);
 assert.equal(state.apps['backup-controller'].spec.replicas,0);
 assert.equal(state.apps['control-api-gateway'].spec.replicas,0);
});
