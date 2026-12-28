import {fixture,materializePublication} from './fixtures/component-publication-synthetic.mjs';
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {mkdtempSync,writeFileSync,readFileSync,rmSync,existsSync} from 'node:fs';
import {join} from 'node:path';
import {tmpdir} from 'node:os';
import {fileURLToPath} from 'node:url';
import {fingerprint} from './stable-inventory.mjs';
import {componentMigrationPublication,componentImageLockBudget,componentImageLockMaxBytes,componentImageLockMaxBase64,componentPublicationMaxBytes} from './portable-component-migration.mjs';
import {createComponentImageLock,validateComponentPublicationConfiguration} from './component-publication.mjs';
import {promotedServicePullRegistry} from './component-node-qualification.mjs';
const sha=x=>createHash('sha256').update(x).digest('hex'),revision='a'.repeat(40),uid=n=>`10000000-0000-4000-8000-${String(n).padStart(12,'0')}`;
const cli=fileURLToPath(new URL('./component-publication.mjs',import.meta.url));
test('component locks bind actual publisher journal source target and full code manifest',()=>{
  for(const profile of ['workspace-unbound-stop','github-repository-scope','github-repository-scope-backup','sentry-observability','sentry-observability-backup','telegram-notifications','telegram-notifications-backup']){
    const f=fixture(profile),component=f.config.components[0],e=f.evidence(component),source={receipt:e.publicationPlan.receipt,
      receiptSHA256:'1'.repeat(64),dockerfileSHA256:'2'.repeat(64),productionSHA256:'3'.repeat(64),contextSHA256:sha('synthetic archive'),
      changedFiles:[component.anchor]};
    const lock=createComponentImageLock(f.config,component,e,source);
    assert.equal(lock.qualification,'PUBLISHED_NOT_NODE_QUALIFIED_NOT_DEPLOYED');assert.equal(lock.source_sha,revision);
    for(const alter of [x=>x.publicationEvidence.pop(),x=>x.publicationEvidence[1].nodePull='PASS',x=>x.publicationEvidence[0].planSHA256='0'.repeat(64),
      x=>x.publicationPlan.image.digest='sha256:'+'1'.repeat(64),x=>x.publicationPlan.namespaceUID=uid(99),
      x=>x.publicationPlan.receipt.sourceSHA='9'.repeat(40)]){
      const bad=structuredClone(e);alter(bad);assert.throws(()=>createComponentImageLock(f.config,component,bad,source));
    }
    for(const patch of [{changedFiles:['../../foreign']},{changedFiles:[]},{receiptSHA256:'bad'},{contextSHA256:'0'.repeat(64)}])
      assert.throws(()=>createComponentImageLock(f.config,component,e,{...source,...patch}));
  }
});
test('configuration rejects broader component target node and schema sets',()=>{
  const f=fixture();assert.equal(validateComponentPublicationConfiguration(f.config).components.length,5);
  for(const change of [c=>c.components.reverse(),c=>c.components.push(c.components[0]),c=>c.nodes.push(c.nodes[0]),
    c=>c.nodes[0].name='--foreign',c=>c.schemaHeadsAfter['control-plane']++,c=>c.baseSchemaHeads['email-bridge']++,
    c=>c.components[0].anchor='services/internal/control-plane/../foreign',c=>c.components[0].expectedImageRef='foreign/other:latest',
    c=>c.sourceCheckout='relative',c=>c.unexpected=true]){
    const bad=structuredClone(f.config);change(bad);assert.throws(()=>validateComponentPublicationConfiguration(bad));
  }
});

test('выбранный in-cluster Service закрепляется в receipt и проверяется CRI на тех же узлах',()=>{
  const f=setup('github-repository-scope-backup');
  try{
    f.config.pullRegistry=promotedServicePullRegistry;
    for(const component of f.config.components)
      component.expectedImageRef=`source.example.invalid/retained/${component.name}@sha256:${'f'.repeat(64)}`;
    assert.throws(()=>validateComponentPublicationConfiguration({...f.config,pullRegistry:'foreign.example.invalid'}));
    assert.throws(()=>validateComponentPublicationConfiguration({...f.config,pullRegistry:undefined}));
    f.store(join(f.directory,'config.json'),f.config);
    const prepared=f.run('prepare','prepared.json');assert.equal(prepared.code,0,prepared.out);
    const qualification=f.run('qualify','publication.json',['--approved-plan-sha',fingerprint(f.prepared())]);
    assert.equal(qualification.code,0,qualification.out);
    const publication=JSON.parse(readFileSync(join(f.directory,'publication.json')));
    assert.equal(publication.registry,promotedServicePullRegistry);
    const cohort=componentMigrationPublication(publication,{revision},f.config.profile);
    assert.ok(cohort.components.every(v=>v.imageRef.startsWith(promotedServicePullRegistry+'/kodex/')&&
      v.expectedImageRef.startsWith('source.example.invalid/retained/')));
    assert.deepEqual(f.state().images,cohort.components.map(v=>v.imageRef));
    assert.equal(f.run('readback','readback.json').code,0);
    assert.equal(f.state().pulls,cohort.components.length);
  }finally{rmSync(f.directory,{recursive:true,force:true});}
});

function setup(profile='workspace-unbound-stop'){
  const directory=mkdtempSync(join(tmpdir(),'kodex-component-publication-')),f=materializePublication(directory,profile);
  const {state,change,store}=f;
  const run=(mode,out,extra=[])=>{
    const args=mode==='prepare'?['--configuration',join(directory,'config.json')]:['--prepared',join(directory,'prepared.json'),
      '--context',f.config.context,'--kubeconfig',join(directory,'explicit kubeconfig')];
    try{return {code:0,out:execFileSync(process.execPath,[cli,mode,...args,'--output',join(directory,out),...extra],
      {env:{PATH:join(directory,'bin')+':/usr/bin:/bin'},encoding:'utf8',timeout:30000,stdio:['ignore','pipe','pipe']})};}
    catch(e){return {code:e.status,out:String(e.stdout??'')+String(e.stderr??'')};}
  };
  return {directory,config:f.config,run,state,change,store,prepared:()=>JSON.parse(readFileSync(join(directory,'prepared.json')))};
}
for(const profile of ['workspace-unbound-stop','github-repository-scope','github-repository-scope-backup','sentry-observability'])test(`real CLI prepares locks then proves actual CRI and readback does not pull: ${profile}`,()=>{
  const f=setup(profile);
  try{
    const p=f.run('prepare','prepared.json');assert.equal(p.code,0,p.out);
    let trace=readFileSync(join(f.directory,'trace'),'utf8').trim().split('\n').map(JSON.parse);
    assert.ok(trace.every(x=>x.program==='git'&&x.cwd===f.config.sourceCheckout));
    assert.equal(f.prepared().publication.components[0].nodeProof,undefined);
    const approved=['--approved-plan-sha',fingerprint(f.prepared())];
    const rejected=f.run('qualify','unapproved.json');assert.notEqual(rejected.code,0);assert.equal(f.state().pulls,0);
    const q=f.run('qualify','publication.json',approved);assert.equal(q.code,0,q.out);
    const publication=JSON.parse(readFileSync(join(f.directory,'publication.json')));
    assert.equal(componentMigrationPublication(publication,{revision},profile).components.length,f.config.components.length);
    const pulls=f.state().pulls,readback=f.run('readback','readback.json');assert.equal(readback.code,0,readback.out);
    assert.equal(f.state().pulls,pulls);assert.deepEqual(JSON.parse(readFileSync(join(f.directory,'readback.json'))),publication);
    trace=readFileSync(join(f.directory,'trace'),'utf8').trim().split('\n').map(JSON.parse);
    assert.ok(trace.filter(x=>x.program==='docker'&&x.args[0]==='exec').every(x=>x.args[1]==='2'.repeat(64)));
  }finally{rmSync(f.directory,{recursive:true,force:true});}
});
test('large cohort keeps the full manifest within 64KiB using canonical compact encoding',()=>{
  const f=setup('github-repository-scope');
  try{
    const sample=fixture('github-repository-scope'),component=sample.config.components[0],e=sample.evidence(component);
    let manifest;
    for(let count=100;count<250;count++){
      const changedFiles=[component.anchor,...Array.from({length:count},(_,i)=>
        'services/internal/control-plane/internal/production/'+String(i).padStart(4,'0')+'_'+'x'.repeat(20)+'.go')].sort();
      const lock=createComponentImageLock(sample.config,component,e,{receipt:e.publicationPlan.receipt,receiptSHA256:'1'.repeat(64),
        dockerfileSHA256:'2'.repeat(64),productionSHA256:'3'.repeat(64),contextSHA256:sha('synthetic archive'),changedFiles});
      if(Buffer.byteLength(JSON.stringify(lock,null,2)+'\n')>65536 && Buffer.byteLength(JSON.stringify(lock)+'\n')<65536){manifest=changedFiles;break;}
    }
    assert.ok(manifest,'fixture crosses the pretty encoding budget');
    f.change({manifests:{'services/internal/control-plane/':manifest}});
    const p=f.run('prepare','prepared.json');assert.equal(p.code,0,p.out);
    const part=f.prepared().publication.components[0],raw=Buffer.from(part.componentLockRawBase64,'base64'),lock=JSON.parse(raw);
    assert.ok(raw.length<=65536);assert.ok(Buffer.byteLength(JSON.stringify(lock,null,2)+'\n')>65536);
    assert.deepEqual(lock.compatibility.changed_files,manifest);assert.deepEqual(lock.compatibility.production_files,manifest);
    assert.deepEqual(lock.compatibility.verified_cohort.changed_files,manifest);assert.deepEqual(lock.compatibility.verified_cohort.production_files,manifest);
    const q=f.run('qualify','publication.json',['--approved-plan-sha',fingerprint(f.prepared())]);assert.equal(q.code,0,q.out);
    const publication=JSON.parse(readFileSync(join(f.directory,'publication.json')));
    assert.equal(componentMigrationPublication(publication,{revision},'github-repository-scope').components.length,5);
    const duplicate=Buffer.from(raw.toString().replace('{','{"component":"control-plane",'));
    publication.components[0].componentLockRawBase64=duplicate.toString('base64');publication.components[0].componentLockSHA256=sha(duplicate);
    assert.throws(()=>componentMigrationPublication(publication,{revision},'github-repository-scope'),/LOCK_ENCODING_INVALID/);
  }finally{rmSync(f.directory,{recursive:true,force:true});}
});
test('full manifest above64KiB survives publisher, exact CRI proof and consumer with bounded128KiB lock',()=>{
  const f=setup('github-repository-scope');
  try{
    const component=f.config.components[0];
    const manifest=[component.anchor,...Array.from({length:300},(_,i)=>
      'services/internal/control-plane/internal/production/'+String(i).padStart(4,'0')+'_'+'x'.repeat(20)+'.go')].sort();
    f.change({manifests:{'services/internal/control-plane/':manifest}});
    const prepared=f.run('prepare','prepared.json');assert.equal(prepared.code,0,prepared.out);
    const raw=Buffer.from(f.prepared().publication.components[0].componentLockRawBase64,'base64');
    assert.ok(raw.length>65536);assert.ok(raw.length<=componentImageLockMaxBytes);
    const qualified=f.run('qualify','publication.json',['--approved-plan-sha',fingerprint(f.prepared())]);assert.equal(qualified.code,0,qualified.out);
    const publication=JSON.parse(readFileSync(join(f.directory,'publication.json')));
    const accepted=componentMigrationPublication(publication,{revision},'github-repository-scope');
    assert.deepEqual(accepted.components[0].lock.compatibility.changed_files,manifest);
    assert.deepEqual(accepted.components[0].lock.compatibility.verified_cohort.production_files,manifest);
    const pulls=f.state().pulls;assert.equal(f.run('readback','readback.json').code,0);assert.equal(f.state().pulls,pulls);
    for(const length of [componentImageLockMaxBytes+1,componentImageLockMaxBytes+3]){
      const altered=structuredClone(publication),part=altered.components[0],oversized=Buffer.alloc(length,32);
      part.componentLockRawBase64=oversized.toString('base64');part.componentLockSHA256=sha(oversized);
      assert.throws(()=>componentMigrationPublication(altered,{revision},'github-repository-scope'),/LOCK_(?:HASH_)?INVALID/);
    }
    assert.equal(componentImageLockMaxBase64,4*Math.ceil(componentImageLockMaxBytes/3));
  }finally{rmSync(f.directory,{recursive:true,force:true});}
});
test('prepared aggregate budget is finite and rejected before any node operation',()=>{
  const f=setup('github-repository-scope');
  try{
    assert.equal(f.run('prepare','prepared.json').code,0);
    const prepared=f.prepared();prepared.untrusted='x'.repeat(componentPublicationMaxBytes);
    f.store(join(f.directory,'prepared.json'),prepared);
    const rejected=f.run('qualify','rejected.json',['--approved-plan-sha',fingerprint(prepared)]);
    assert.notEqual(rejected.code,0);assert.match(rejected.out,/PRIVATE_FILE_REQUIRED/);assert.equal(f.state().pulls,0);
    assert.throws(()=>componentMigrationPublication({untrusted:prepared.untrusted},{revision},'github-repository-scope'),/PUBLICATION_TOO_LARGE/);
  }finally{rmSync(f.directory,{recursive:true,force:true});}
});
test('publisher rejects oversize full manifest before publication without silently truncating files',()=>{
  const f=setup('github-repository-scope');
  try{
    const manifest=[f.config.components[0].anchor,...Array.from({length:500},(_,i)=>
      'services/internal/control-plane/internal/production/'+String(i).padStart(4,'0')+'_'+'x'.repeat(20)+'.go')].sort();
    f.change({manifests:{'services/internal/control-plane/':manifest}});
    const result=f.run('prepare','prepared.json');assert.notEqual(result.code,0);assert.match(result.out,/LOCK_TOO_LARGE/);
    assert.equal(existsSync(join(f.directory,'prepared.json')),false);assert.equal(f.state().pulls,0);
  }finally{rmSync(f.directory,{recursive:true,force:true});}
});
test('lost final pull response is UNKNOWN, readback proves resident digests without replay',()=>{
  const f=setup();try{
    assert.equal(f.run('prepare','prepared.json').code,0);f.change({lost:true});
    const r=f.run('qualify','failed.json',['--approved-plan-sha',fingerprint(f.prepared())]);
    assert.notEqual(r.code,0);assert.match(r.out,/FAILED_OR_UNKNOWN/);assert.equal(existsSync(join(f.directory,'failed.json')),false);
    const before=f.state().pulls,readback=f.run('readback','recovered.json');assert.equal(readback.code,0,readback.out);assert.equal(f.state().pulls,before);
  }finally{rmSync(f.directory,{recursive:true,force:true});}
});
test('target/source drift wrong digest and duplicate JSON cannot yield qualified publication',()=>{
  for(const patch of [{sourceDrift:true},{dirty:true},{nodeDrift:true},{foreignNode:true},{diskPressure:true},{wrongDigest:true}]){
    const f=setup();try{
      assert.equal(f.run('prepare','prepared.json').code,0);f.change(patch);
      const q=f.run('qualify','rejected.json',['--approved-plan-sha',fingerprint(f.prepared())]);
      assert.notEqual(q.code,0,q.out);assert.equal(existsSync(join(f.directory,'rejected.json')),false);
      if(!patch.wrongDigest)assert.equal(f.state().pulls,0);
    }finally{rmSync(f.directory,{recursive:true,force:true});}
  }
  const f=setup();try{
    const path=join(f.directory,'config.json'),raw=readFileSync(path,'utf8');
    writeFileSync(path,raw.replace('{','{"sourceSHA":"f",'));
    const result=f.run('prepare','rejected.json');assert.notEqual(result.code,0);assert.match(result.out,/NONCANONICAL/);
    assert.equal(existsSync(join(f.directory,'trace')),false);
  }finally{rmSync(f.directory,{recursive:true,force:true});}
});

test('046 closed5 publisher сохраняет introduced0 proof и actual same published interaction image',()=>{
 for(const [profile,registry] of [['telegram-notifications'],['telegram-notifications-backup'],['telegram-notifications-backup',promotedServicePullRegistry]]){
  const f=setup(profile);
  try{
   if(registry){
    f.config.pullRegistry=registry;
    assert.throws(()=>validateComponentPublicationConfiguration(f.config),/PULL_REGISTRY_INVALID/);
    const introduced=f.config.components.at(-1);
    introduced.expectedImageRef=introduced.expectedImageRef.replace('registry.local.kodex',registry);
    f.config.introducedReceiver.imageRef=introduced.expectedImageRef;
    f.store(join(f.directory,'config.json'),f.config);
   }
   assert.equal(f.run('prepare','prepared.json').code,0);
   const prepared=f.prepared();assert.deepEqual(prepared.publication.components.map(c=>c.component),['control-plane','control-api-gateway','staff-control-center','egress-gateway','interaction-gateway']);
   assert.deepEqual(prepared.publication.introducedReceiver,f.config.introducedReceiver);
   assert.equal(f.run('qualify','publication.json',['--approved-plan-sha',fingerprint(prepared)]).code,0);
   const publication=JSON.parse(readFileSync(join(f.directory,'publication.json'))),accepted=componentMigrationPublication(publication,{revision},profile);
   const introduced=accepted.components.at(-1);assert.equal(introduced.imageRef,introduced.expectedImageRef);assert.equal(f.state().pulls,5);
   for(const mutate of [p=>delete p.introducedReceiver,p=>p.introducedReceiver.intendedReplicas=0,p=>p.introducedReceiver.resources.pop(),
    p=>p.introducedReceiver.sourceSHA='f'.repeat(40),p=>p.components.at(-1).expectedImageRef='registry.local.kodex/kodex/interaction-gateway@sha256:'+'f'.repeat(64)]){
    const altered=structuredClone(publication);mutate(altered);assert.throws(()=>componentMigrationPublication(altered,{revision},profile));
   }
   assert.throws(()=>componentMigrationPublication(publication,{revision},'github-repository-scope'));
  }finally{rmSync(f.directory,{recursive:true,force:true});}
 }
});

// Реальный cohort содержит1514 CP paths; manifest сохраняется во всех четырёх
// полях и не превращается в один неподтверждённый caller digest.
test('personal046→049 сохраняет1514 paths с finite640KiB; старые профили остаются128KiB',()=>{
 for(const profile of ['personal-integrations','personal-integrations-backup']){
  const f=setup(profile);
  try{
   const component=f.config.components[0],manifest=[component.anchor,...Array.from({length:1513},(_,i)=>
    'services/internal/control-plane/internal/production/'+String(i).padStart(4,'0')+'_'+'x'.repeat(34)+'.go')].sort();
   f.change({manifests:{'services/internal/control-plane/':manifest}});
   const prepared=f.run('prepare','prepared.json');assert.equal(prepared.code,0,prepared.out);
   const part=f.prepared().publication.components[0],raw=Buffer.from(part.componentLockRawBase64,'base64'),lock=JSON.parse(raw);
   assert.ok(raw.length>568574);assert.ok(raw.length<=640<<10);
   for(const paths of [lock.compatibility.changed_files,lock.compatibility.production_files,lock.compatibility.verified_cohort.changed_files,lock.compatibility.verified_cohort.production_files])assert.deepEqual(paths,manifest);
   assert.equal(f.run('qualify','publication.json',['--approved-plan-sha',fingerprint(f.prepared())]).code,0);
   const publication=JSON.parse(readFileSync(join(f.directory,'publication.json')));
   assert.equal(componentMigrationPublication(publication,{revision},profile).components.length,9);
   assert.throws(()=>componentMigrationPublication(publication,{revision:'f'.repeat(40)},profile),/PROVENANCE_INVALID/);
   for(const length of [componentImageLockBudget(profile).bytes+1,componentImageLockBudget(profile).bytes+3]){
    const bad=structuredClone(publication),bytes=Buffer.alloc(length,32);bad.components[0].componentLockRawBase64=bytes.toString('base64');bad.components[0].componentLockSHA256=sha(bytes);
    assert.throws(()=>componentMigrationPublication(bad,{revision},profile),/LOCK_(?:HASH_)?INVALID/);
   }
   const pulls=f.state().pulls;assert.equal(f.run('readback','readback.json').code,0);assert.equal(f.state().pulls,pulls);
   f.change({manifests:{'services/internal/control-plane/':[component.anchor,...Array.from({length:2000},(_,i)=>'services/internal/control-plane/internal/production/'+String(i).padStart(4,'0')+'_'+'x'.repeat(34)+'.go')].sort()}});
   const rejected=f.run('prepare','oversize.json');assert.notEqual(rejected.code,0);assert.match(rejected.out,/LOCK_TOO_LARGE/);assert.equal(existsSync(join(f.directory,'oversize.json')),false);
  }finally{rmSync(f.directory,{recursive:true,force:true});}
 }
 for(const profile of ['workspace-unbound-stop','github-repository-scope','telegram-notifications','sentry-observability'])assert.deepEqual(componentImageLockBudget(profile),{bytes:128<<10,base64:4*Math.ceil((128<<10)/3)});
 assert.throws(()=>componentImageLockBudget('personal-integrations-foreign'),/PROFILE_INVALID/);
 assert.equal(componentPublicationMaxBytes,2<<20);
});
