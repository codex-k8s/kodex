import {createHash} from 'node:crypto';
import {telegramPublisherRuntimeObservability} from './telegram-runtime-observability.mjs';
import {authorityOwnerPostgresObjects} from './fixtures/authority-owner-postgres-synthetic.mjs';
import {catalogAuthorityBaselineSQL} from './catalog-authority-baseline.mjs';
import producerMetadata from './fixtures/telegram-producer-metadata.cjs';
import {telegramIntroductionResources} from './telegram-introduction-inventory.mjs';
import assert from 'node:assert/strict';
import test from 'node:test';
import {existsSync,chmodSync,mkdtempSync,writeFileSync,readFileSync,rmSync,mkdirSync,copyFileSync} from 'node:fs';
import {execFileSync,spawnSync} from 'node:child_process';
import {tmpdir} from 'node:os';
import {join,dirname} from 'node:path';
import {fileURLToPath} from 'node:url';
import {advanceWorkChatAuthorityRegistry,main as rotationMain,readCatalogAuthorityTerminal,readTelegramAuthorityTerminal,readTelegramAuthorityDelivered,verifyCatalogAuthorityJobPod} from './authority-rotation-transition.mjs';
import {main as projectionMain} from './control-plane-policy-projection.mjs';
import {fingerprint} from './scoped-release.mjs';
import {telegramCreateSourceFixture} from './fixtures/telegram-introduction-synthetic.mjs';
import {planTelegramResourceCreate,telegramResourceCreateStep,telegramResourceCreateHeader} from './telegram-resource-create.mjs';
import {telegramPolicyTransition,telegramPolicySource,telegramRegistrySource} from './authority-telegram-transition.mjs';
import {searchAndRouteAuthorityTransition,routeDecisionAuthorityTransition,nodeRetryAuthorityTransition,workflowAuthorityTransition,roomsAuthorityTransition,sharingAuthorityTransition,availabilityAuthorityTransition,backupAuthorityTransition,routeBackupAuthorityTransition,searchServicesAuthorityTransition,providerRouteRegistrationAuthorityTransition,runtimeInspectionAuthorityTransition,runtimeWebReadAuthorityTransition,usesImmutableCatalogProjection,workChatAuthorityTransition,workChatPolicySource,workChatRegistrySource} from './authority-work-chat-transition.mjs';
import {renderAuthorityPolicyEnvironment} from './authority-policy-environment.mjs';
import {catalogPolicyTransition,readCatalogTarget,authorityPolicyReadbackContract} from './authority-catalog-transition.mjs';
import {fixture,uid,prepareAdmission} from './fixtures/authority-catalog-synthetic.mjs';

function prerequisites(){
  const labels={'app.kubernetes.io/name':'internal-rpc-authority','app.kubernetes.io/component':'migrator'};
  const sa={kind:'ServiceAccount',metadata:{name:'internal-rpc-authority-migrator',labels},automountServiceAccountToken:false};
  const egress={kind:'NetworkPolicy',metadata:{name:'internal-rpc-authority-migrator'},spec:{podSelector:{matchLabels:labels},policyTypes:['Ingress','Egress'],ingress:[],egress:[
    {to:[{namespaceSelector:{matchLabels:{'kubernetes.io/metadata.name':'kube-system'}},podSelector:{matchLabels:{'k8s-app':'kube-dns'}}}],ports:[{port:53,protocol:'UDP'},{port:53,protocol:'TCP'}]},
    {to:[{podSelector:{matchLabels:{'app.kubernetes.io/name':'kodex-postgresql'}}}],ports:[{port:5432,protocol:'TCP'}]},
  ]}};
  const ingress={kind:'NetworkPolicy',metadata:{name:'internal-rpc-authority-postgresql-from-migrator'},spec:{podSelector:{matchLabels:{'app.kubernetes.io/name':'kodex-postgresql'}},policyTypes:['Ingress'],ingress:[{from:[{podSelector:{matchLabels:labels}}],ports:[{port:5432,protocol:'TCP'}]}]}};
  return {sa,egress,ingress};
}

function addImmutablePredecessor(f){
  const name=`control-plane-policy-projection-${f.previous.renderedSHA256.slice(0,16)}`;
  const projection={apiVersion:'v1',kind:'ConfigMap',metadata:{name,namespace:'kodex-system',uid:uid(60),resourceVersion:'1',labels:{'app.kubernetes.io/part-of':'kodex'}},
    immutable:true,data:{'policy.json':f.previous.raw}};
  f.resources.set('configmap/'+name,projection);
  const app=f.deployment.spec.template.spec.containers[0];
  app.env.push({name:'CONTROL_PLANE_AUTHORITY_POLICY_FILE',value:'/var/run/config/kodex/control-plane/environment-policy/policy.json'});
  app.volumeMounts.push({name:'control-plane-environment-policy',mountPath:'/var/run/config/kodex/control-plane/environment-policy',readOnly:true});
  f.deployment.spec.template.spec.volumes.push({name:'control-plane-environment-policy',configMap:{name,defaultMode:292}});
  return projection;
}

function cliFixture(t,{revision='a'.repeat(40),syntheticSource=false,authorityTransition=catalogPolicyTransition}={}){
  const f=fixture(),directory=mkdtempSync(join(tmpdir(),'catalog-authority-cli-'));
  t.after(()=>rmSync(directory,{recursive:true,force:true}));
  const telegram=authorityTransition===telegramPolicyTransition,workChat=usesImmutableCatalogProjection(authorityTransition);
  if(telegram){
    f.publisher.spec.template.spec.containers[0].image='registry.local.kodex/kodex/internal-rpc-authority@sha256:'+'a'.repeat(64);
    f.resources.set('namespace/kodex-system',{apiVersion:'v1',kind:'Namespace',metadata:{name:'kodex-system',uid:f.profile.namespaceUID},status:{phase:'Active'}});
    f.target=readCatalogTarget(f.profile,f.profile.context,f.get,authorityTransition);
    f.previous=renderAuthorityPolicyEnvironment(telegramPolicySource('predecessor').raw,f.target.transition.environment);
    f.desired=renderAuthorityPolicyEnvironment(telegramPolicySource('desired').raw,f.target.transition.environment);
    f.registry.data['authority-policy.json']=f.previous.raw;
    f.registry.data['key-delivery-targets.yaml']=telegramRegistrySource('predecessor').raw.replace('source_revision: 7','source_revision: 2');
  }
  if(workChat){
    const name='kodex-platform-endpoints';
    const cfg={...f.oidc,metadata:{...f.oidc.metadata,name},data:{oidcIssuer:f.oidc.data.issuer}};
    f.resources.set('configmap/'+name,cfg);
    f.profile.resources.push({apiVersion:cfg.apiVersion,kind:cfg.kind,name,uid:cfg.metadata.uid});
    f.deployment.spec.template.spec.containers[0].env[0].valueFrom.configMapKeyRef={name,key:'oidcIssuer'};
    f.target=readCatalogTarget(f.profile,f.profile.context,f.get,authorityTransition);
    f.previous=renderAuthorityPolicyEnvironment(workChatPolicySource('predecessor',authorityTransition).raw,f.target.transition.environment);
    f.desired=renderAuthorityPolicyEnvironment(workChatPolicySource('desired',authorityTransition).raw,f.target.transition.environment);
    f.registry.data['authority-policy.json']=f.previous.raw;
    f.registry.data['key-delivery-targets.yaml']=workChatRegistrySource();
    f.predecessorProjection=addImmutablePredecessor(f);
  }
  const kubeconfig=join(directory,'kubeconfig'),profile=join(directory,'target.json'),output=join(directory,'plan.json');
  writeFileSync(kubeconfig,'synthetic-unused-private-fixture',{mode:0o600});
  writeFileSync(profile,JSON.stringify(f.profile),{mode:0o600});
  const calls=[],{sa,egress,ingress}=prerequisites(),jobs=new Map(),jobPods=new Map(),jobLogs=new Map(),losses=new Set(),effects=[];
  let jobSequence=30;
  const state={slices:{items:[]},isolationPods:{items:[]},completeStatus:false};
 const postgres=authorityOwnerPostgresObjects();f.resources.set('pod/kodex-postgresql-0',postgres.pod);f.resources.set('statefulset/kodex-postgresql',postgres.set);state.ownerBackend=postgres.backend;
  const expectedPrefix=['--kubeconfig',kubeconfig,'--context',f.profile.context,'--request-timeout=30s'];
  const run=(command,args,input)=>{
    if(command==='python3'){assert.equal(args[0],'-I');return execFileSync(command,args,{input,encoding:'utf8',timeout:10000});}
    assert.equal(command,'kubectl');assert.deepEqual(args.slice(0,expectedPrefix.length),expectedPrefix);
    const tail=args.slice(expectedPrefix.length),argv=[];
    for(let i=0;i<tail.length;i++){if(tail[i]==='-n'){assert.equal(tail[++i],'kodex-system');}else argv.push(tail[i]);}
    calls.push(argv);
    if(argv[0]==='exec'){
      assert.ok((typeof input==='string'||Buffer.isBuffer(input))&&input.length>0,'fixed SQL stdin required');assert.ok(argv.includes('--dbname=internal_rpc_authority'));
      if(input.includes('pg_catalog.pg_control_system()'))return JSON.stringify(state.ownerBackend);
      assert.ok(Buffer.from(input).equals(catalogAuthorityBaselineSQL()));
      return JSON.stringify({...state.ownerStatus,observedAt:new Date().toISOString(),...state.ownerCurrentOverride});
    }
    if(argv[0]==='kustomize'){assert.equal(argv[1],join(source,'deploy/k8s/profiles/web-only'));assert.ok(state.introduction);return state.introduction.resources.map(r=>JSON.stringify(r)).join('\n---\n');}
    if(argv[0]==='config')return f.profile.context;
    if(argv[0]==='auth')return 'yes';
    if(argv[0]==='get'){
      const [,kind,name]=argv;
      if(kind==='replicasets,pods,jobs')return '';
      if(kind===telegramIntroductionResources)return producerMetadata([...f.resources.values(),...(state.introduction?.inventory??[])],kind);
      if(kind==='replicasets,pods')return JSON.stringify({items:state.introduction?.inventory??[]});
      if(kind==='endpointslices')return JSON.stringify(state.slices);
      if(kind==='pods'){
        const selector=argv[argv.indexOf('-l')+1];
        if(selector.startsWith('batch.kubernetes.io/job-name='))return JSON.stringify(jobPods.get(selector.split('=')[1])??{items:[]});
        return JSON.stringify(state.isolationPods);
      }
      if(kind==='job')return jobs.has(name)?JSON.stringify(jobs.get(name)):'';
      if(kind==='serviceaccount'&&name==='internal-rpc-authority-migrator')return JSON.stringify(sa);
      if(kind==='networkpolicy'&&['internal-rpc-authority-migrator','internal-rpc-authority-postgresql-from-migrator'].includes(name))return JSON.stringify(name==='internal-rpc-authority-migrator'?egress:ingress);
      if(kind==='secret'||name==='internal-rpc-authority-postgresql-ca')return kind+'/'+name;
      const value=f.get(kind,name);if(!value&&argv.includes('--ignore-not-found'))return '';
      assert.ok(value,'unexpected synthetic GET');return JSON.stringify(value);
    }
    if(argv[0]==='create'&&argv.includes('--dry-run=server'))return input;
    if(argv[0]==='replace'&&argv.includes('--dry-run=server')){
      assert.deepEqual(argv,['replace','--dry-run=server','-f','-','-o','json']);
      const desired=JSON.parse(input);
      assert.equal(desired.kind,'ConfigMap');
      assert.equal(desired.metadata.uid,f.registry.metadata.uid);
      assert.equal(desired.metadata.resourceVersion,f.registry.metadata.resourceVersion);
      if(state.preview)return state.preview(desired);
      return input;
    }
    if(argv[0]==='replace'){
      const desired=JSON.parse(input),key=(desired.kind==='ConfigMap'?'configmap':'deployment')+'/'+desired.metadata.name;
      const current=f.resources.get(key);assert.ok(current);
      assert.equal(current.metadata.uid,desired.metadata.uid);assert.equal(current.metadata.resourceVersion,desired.metadata.resourceVersion);
      effects.push(key);Object.assign(current,desired);current.metadata.resourceVersion=String(Number(current.metadata.resourceVersion)+1);
      const operation=desired.kind==='ConfigMap'?'registry':'publisher';
      if(losses.delete(operation))throw Error('SYNTHETIC_LOST_ACK');return JSON.stringify(current);
    }
    if(argv[0]==='create'){
      const desired=JSON.parse(input);
      if(desired.kind==='ConfigMap'){
        const key='configmap/'+desired.metadata.name;assert.equal(f.resources.has(key),false);
        desired.metadata.uid=uid(40);desired.metadata.resourceVersion='1';f.resources.set(key,desired);effects.push(key);
        if(losses.delete('projection'))throw Error('SYNTHETIC_LOST_ACK');return JSON.stringify(desired);
      }
      assert.equal(desired.kind,'Job');assert.equal(jobs.has(desired.metadata.name),false);
      desired.metadata.uid=uid(++jobSequence);desired.metadata.resourceVersion='1';
      const command=desired.spec.template.spec.containers[0].args[0];
      desired.status=command==='rotation-status'&&state.completeStatus?{succeeded:1}:{active:1};
      jobs.set(desired.metadata.name,desired);effects.push('job/'+desired.metadata.name);
      if(state.ownerStatus)jobLogs.set(desired.metadata.name,JSON.stringify(state.ownerStatus)+'\n');
      if(desired.status.succeeded===1)jobPods.set(desired.metadata.name,{items:[completedJobPod(desired)]});
      if(losses.delete('job'))throw Error('SYNTHETIC_LOST_ACK');return JSON.stringify(desired);
    }
    if(argv[0]==='patch'){
      assert.equal(argv[1],'deployment');assert.equal(argv[2],'control-plane');
      const operations=JSON.parse(readFileSync(argv[argv.indexOf('--patch-file')+1],'utf8'));
      for(const operation of operations){
        const keys=operation.path.slice(1).split('/');let parent=f.deployment;for(const key of keys.slice(0,-1))parent=parent[key];
        if(operation.op==='test')assert.deepEqual(parent[keys.at(-1)],operation.value);else parent[keys.at(-1)]=operation.value;
      }
      f.deployment.metadata.resourceVersion=String(Number(f.deployment.metadata.resourceVersion)+1);
      effects.push('patch/control-plane');if(losses.delete('pointer'))throw Error('SYNTHETIC_LOST_ACK');return 'patched';
    }
    if(argv[0]==='logs')return jobLogs.get(argv[1].replace('job/',''))??'';
    throw new Error('UNEXPECTED_SYNTHETIC_EFFECT');
  };
  // Frozen106 fixture не читает current107 source: старый closed consumer
  // воспроизводится на собственных точных policy/registry/template bytes.
  const source=join(directory,workChat?'source133':telegram?'source107':'source106');
  for(const relative of ['deploy/k8s/base/internal-rpc-authority-data','deploy/k8s/base/internal-rpc-authority-publisher'])mkdirSync(join(source,relative),{recursive:true});
  copyFileSync(new URL('../../deploy/k8s/base/internal-rpc-authority-data/migration-job.yaml',import.meta.url),join(source,'deploy/k8s/base/internal-rpc-authority-data/migration-job.yaml'));
  const publisherSource='deploy/k8s/base/internal-rpc-authority-publisher';
  const policyPath=join(source,publisherSource,'authority-policy.json');
  if(workChat)copyFileSync(new URL(`../../${publisherSource}/authority-policy.json`,import.meta.url),policyPath);
  else copyFileSync(new URL(telegram?'./fixtures/authority-policy-revision107.json':'./fixtures/authority-policy-revision106.json',import.meta.url),policyPath);
  copyFileSync(new URL(workChat?`../../${publisherSource}/key-delivery-targets.yaml`:telegram?'./fixtures/authority107-key-delivery-targets.yaml':'./fixtures/authority106-key-delivery-targets.yaml',import.meta.url),join(source,publisherSource,'key-delivery-targets.yaml'));
  if(syntheticSource){
    // Отдельный process использует настоящий clean Git checkout fixture с теми
    // же tracked executor bytes. Никакого blanket fake git clean/HEAD нет.
    const repository=fileURLToPath(new URL('../../',import.meta.url));
    const tracked=execFileSync('git',['-C',repository,'ls-files','-z','--','tools','infra/public-ingress'],{encoding:'utf8'}).split('\0').filter(Boolean);
    for(const relative of tracked){mkdirSync(dirname(join(source,relative)),{recursive:true});copyFileSync(join(repository,relative),join(source,relative));}
    execFileSync('git',['init','--quiet',source]);
    execFileSync('git',['-C',source,'remote','add','origin','https://github.com/codex-k8s/kodex.git']);
    execFileSync('git',['-C',source,'add','.']);
    // Публичные файлы в тестовой копии получают права чистой выгрузки Git,
    // даже если у локального автора закрытая маска. Исходники и журналы не трогаем.
    const entries=execFileSync('git',['-C',source,'ls-files','--stage','-z'],{encoding:'utf8'});
    const directories=new Set([source]);
    for(const entry of entries.split('\0').filter(Boolean)){
      const [,mode,relative]=/^(100644|100755) [a-f0-9]{40} 0\t(.+)$/.exec(entry);
      const file=join(source,relative);
      chmodSync(file,mode==='100755'?0o755:0o644);
      for(let dir=dirname(file);!directories.has(dir);dir=dirname(dir))directories.add(dir);
    }
    for(const dir of directories)chmodSync(dir,0o755);
    execFileSync('git',['-C',source,'-c','user.name=Synthetic fixture','-c','user.email=fixture@example.invalid','commit','--quiet','-m','Изолированная fixture106']);
    revision=execFileSync('git',['-C',source,'rev-parse','HEAD'],{encoding:'utf8'}).trim();
  }
  const args=()=>['plan','--policy-transition',authorityTransition,'--context',f.profile.context,
    '--kubeconfig',kubeconfig,'--portable-target',profile,'--source',source,'--revision',revision,'--action','status','--output',output];
  const kube=(argv,input)=>run('kubectl',[...expectedPrefix,...argv],input);
  const syntheticExecFileSync=(program,argv,options)=>run(program,argv,options?.input);
  return {...f,directory,kubeconfig,authorityTransition,profilePath:profile,output,calls,args,source,revision,jobs,jobPods,jobLogs,losses,effects,state,kube,
    io:{run,execFileSync:syntheticExecFileSync,inspectSource:()=>({revision})}};
}

function completedJobPod(job){
  const spec=structuredClone(job.spec.template.spec),statuses=containers=>containers.map(container=>({name:container.name,imageID:container.image,restartCount:0,state:{terminated:{exitCode:0}}}));
  return {apiVersion:'v1',kind:'Pod',metadata:{name:job.metadata.name+'-pod',uid:uid(100),namespace:'kodex-system',
    ownerReferences:[{kind:'Job',controller:true,name:job.metadata.name,uid:job.metadata.uid}]},spec,
    status:{phase:'Succeeded',containerStatuses:statuses(spec.containers),initContainerStatuses:statuses(spec.initContainers??[]),ephemeralContainerStatuses:statuses(spec.ephemeralContainers??[])}};
}

test('public portable status planner pins context/kubeconfig and uses only bounded reads plus server dry-run',async t=>{
  const f=cliFixture(t);
  await rotationMain(f.args(),f.io);
  const plan=JSON.parse(readFileSync(f.output,'utf8'));
  assert.equal(plan.kubeconfig,f.kubeconfig);
  assert.equal(plan.policyTransition.targetSHA256,f.target.transition.targetSHA256);
  assert.equal(plan.cliImage,f.publisher.spec.template.spec.containers[0].image);
  assert.equal(f.calls.filter(args=>args[0]==='create'&&args.includes('--dry-run=server')).length,1);
  assert.equal(f.calls.filter(args=>['patch','replace','delete'].includes(args[0])).length,0);
  assert.equal(f.calls.filter(args=>args[0]==='config').length,0);
});

test('Смена исходного подключения не перенаправляет ротацию и блокирует следующий шаг проекции',async t=>{
  const f=cliFixture(t,{authorityTransition:searchAndRouteAuthorityTransition}),context=f.profile.context;
  const snapshot=join(f.directory,'snapshot');
  const raw=JSON.stringify({'current-context':context,contexts:[{name:context,context:{cluster:'c',user:'u'}}],
    clusters:[{name:'c',cluster:{server:'https://synthetic.invalid'}}],users:[{name:'u',user:{token:'fixture'}}]});
  for(const path of [snapshot,f.kubeconfig])writeFileSync(path,raw,{mode:0o600});
  writeFileSync(join(f.directory,'kubectl'),`#!/bin/sh
[ "$1" = --kubeconfig ] && [ "$6" = config ] && [ "$7" = view ] || exit 1
/bin/cat "$2"
`,{mode:0o700});
  const env={PATH:f.directory+':'+process.env.PATH,KUBECONFIG:snapshot,
    KODEX_PORTABLE_CONNECTION_SHA256:createHash('sha256').update(raw).digest('hex')};
  const previous=Object.fromEntries(Object.keys(env).map(key=>[key,process.env[key]]));
  t.after(()=>{
    for(const [key,value] of Object.entries(previous)){
      if(value===undefined)delete process.env[key];else process.env[key]=value;
    }
  });
  Object.assign(process.env,env);
  let count=0;
  const run=(command,args,input)=>{
    if(command!=='kubectl')return f.io.run(command,args,input);
    assert.deepEqual(args.slice(0,2),['--kubeconfig',snapshot]);
    if(!count++)writeFileSync(f.kubeconfig,'changed');
    assert.equal(readFileSync(snapshot,'utf8'),raw);
    return f.io.run(command,['--kubeconfig',f.kubeconfig,...args.slice(2)],input);
  };
  const io={...f.io,run,execFileSync:(program,args,options)=>run(program,args,options?.input)};
  await rotationMain(f.args(),io);
  const plan=readFileSync(f.output,'utf8');
  assert.equal(JSON.parse(plan).kubeconfig,f.kubeconfig);
  assert.ok(!plan.includes(snapshot)&&count>1);
  const before=count;
  const args=['plan','--policy-transition',f.authorityTransition,'--context',context,'--kubeconfig',f.kubeconfig,
    '--portable-target',f.profilePath,'--output',join(f.directory,'project.json')];
  assert.throws(()=>projectionMain(args,io),/PORTABLE_KUBERNETES_CONNECTION_REJECTED/);
  await assert.rejects(rotationMain(f.args(),io),/PORTABLE_KUBERNETES_CONNECTION_REJECTED/);
  assert.equal(count,before);
  assert.deepEqual(f.effects,[]);
});

test('default Kubernetes rotation transport trims scalar prerequisites and preserves API isolation',async t=>{
  const f=cliFixture(t),admission=prepareAdmission(f),args=f.args();args[args.indexOf('--action')+1]='rotate';args.push(...admission.flags);
  const io={inspectSource:f.io.inspectSource,execFileSync:(program,argv,options)=>{
    const value=f.io.execFileSync(program,argv,options);
    // kubectl завершает результаты scalar prerequisites переводом строки.
    return value?value+'\n':value;
  }};
  await rotationMain(args,io);const plan=JSON.parse(readFileSync(f.output,'utf8'));
  assert.equal(plan.action,'rotate');assert.deepEqual(plan.maintenance.proof,admission.proof);assert.equal(f.effects.length,0);
  await rotationMain(['apply','--kubeconfig',f.kubeconfig,'--context',f.profile.context,'--plan',f.output,
    '--evidence',join(f.directory,'raw-authority.jsonl'),'--confirm','APPLY-PORTABLE-CATALOG-AUTHORITY'],io);
  assert.equal(f.effects.filter(key=>key.startsWith('configmap/')).length,1);
  assert.equal(f.effects.filter(key=>key.startsWith('deployment/')).length,1);
  assert.equal(f.effects.filter(key=>key.startsWith('job/')).length,1);
  assert.equal(f.calls.some(argv=>argv.includes('replicasets,pods,jobs')),false);
});

test('public portable planner rejects changed installation/CP before dry-run and never falls back to ambient kubeconfig',async t=>{
  for(const mutate of [f=>{f.installation.data['profile.json']='foreign';},f=>{f.deployment.metadata.uid='00000000-0000-4000-8000-000000000099';},
    f=>{rmSync(f.kubeconfig);}]) {
    const f=cliFixture(t);mutate(f);
    await assert.rejects(rotationMain(f.args(),f.io));
    assert.equal(f.calls.filter(args=>['create','replace','patch','delete'].includes(args[0])).length,0);
  }
});

test('catalog portable scope cannot silently enable legacy77 on production labels',async t=>{
  const f=cliFixture(t),args=f.args();
  args.splice(args.indexOf('--policy-transition'),2);
  await assert.rejects(rotationMain(args,f.io),/EXACT_STAGING_CONTEXT_REQUIRED/);
  assert.equal(f.calls.length,0);
});

test('work chat planner reads only its pinned OIDC dependency and rejects a replaced predecessor before rotation',async t=>{
  const f=cliFixture(t,{authorityTransition:workChatAuthorityTransition}),app=f.deployment.spec.template.spec.containers[0];
  const reference=app.env[0].valueFrom.configMapKeyRef;
  reference.name='foreign-config';
  await assert.rejects(rotationMain(f.args(),f.io),/WORK_CHAT_AUTHORITY_OIDC_DEPENDENCY_REJECTED/);
  assert.ok(!f.calls.some(args=>args[0]==='get'&&args.includes('foreign-config')));
  reference.name='kodex-platform-endpoints';
  const admission=prepareAdmission(f),args=f.args();
  args[args.indexOf('--action')+1]='rotate';
  await rotationMain([...args,...admission.flags],f.io);
  f.predecessorProjection.metadata.uid=uid(61);
  await assert.rejects(rotationMain(['apply','--kubeconfig',f.kubeconfig,'--context',f.profile.context,'--plan',f.output,
    '--evidence',join(f.directory,'predecessor-drift.jsonl'),'--confirm','APPLY-WORK-CHAT-AUTHORITY'],f.io),/WORK_CHAT_PREDECESSOR_PROJECTION_CHANGED/);
  assert.equal(f.effects.length,0);
});

const catalogTransitionProfiles=[catalogPolicyTransition,telegramPolicyTransition,workChatAuthorityTransition,runtimeInspectionAuthorityTransition,runtimeWebReadAuthorityTransition,providerRouteRegistrationAuthorityTransition,searchServicesAuthorityTransition,routeDecisionAuthorityTransition,searchAndRouteAuthorityTransition,nodeRetryAuthorityTransition,workflowAuthorityTransition,roomsAuthorityTransition,sharingAuthorityTransition,availabilityAuthorityTransition,backupAuthorityTransition,routeBackupAuthorityTransition];
for(const authorityTransition of catalogTransitionProfiles)test(`public rotation ${authorityTransition} keeps registry/publisher/Job single across three lost ACKs and allows readers behind isolation`,async t=>{
  const f=cliFixture(t,{authorityTransition}),telegram=authorityTransition===telegramPolicyTransition,workChat=usesImmutableCatalogProjection(authorityTransition),
    introductionFlags=telegram?await prepareTelegramIntroduction(f):[],admission=prepareAdmission(f),args=f.args();args[args.indexOf('--action')+1]='rotate';args.push(...admission.flags,...introductionFlags);
  await rotationMain(args,f.io);
  const plan=JSON.parse(readFileSync(f.output,'utf8')),evidence=join(f.directory,'authority.jsonl');
  f.losses.add('registry');f.losses.add('publisher');f.losses.add('job');
  const confirmation=authorityTransition===searchAndRouteAuthorityTransition?'APPLY-SEARCH-AND-ROUTES-AUTHORITY'
      :authorityTransition===nodeRetryAuthorityTransition?'APPLY-NODE-RETRY-AUTHORITY'
      :authorityTransition===workflowAuthorityTransition?'APPLY-WORKFLOWS-AUTHORITY'
      :authorityTransition===roomsAuthorityTransition?'APPLY-ROOMS-AUTHORITY'
      :authorityTransition===sharingAuthorityTransition?'APPLY-SHARING-AUTHORITY'
      :authorityTransition===availabilityAuthorityTransition?'APPLY-AVAILABILITY-AUTHORITY'
      :authorityTransition===backupAuthorityTransition?'APPLY-BACKUP-AUTHORITY'
      :authorityTransition===routeBackupAuthorityTransition?'APPLY-ROUTES-AND-BACKUP-AUTHORITY'
      :authorityTransition===routeDecisionAuthorityTransition?'APPLY-ROUTE-DECISION-AUTHORITY'
      :authorityTransition===searchServicesAuthorityTransition?'APPLY-SEARCH-SERVICES-AUTHORITY'
      :authorityTransition===providerRouteRegistrationAuthorityTransition?'APPLY-PROVIDER-ROUTE-REGISTRATION-AUTHORITY'
    :authorityTransition===runtimeWebReadAuthorityTransition?'APPLY-RUNTIME-WEB-READ-AUTHORITY'
    :authorityTransition===runtimeInspectionAuthorityTransition?'APPLY-RUNTIME-INSPECTION-AUTHORITY'
    :workChat?'APPLY-WORK-CHAT-AUTHORITY':telegram?'APPLY-PORTABLE-TELEGRAM-AUTHORITY':'APPLY-PORTABLE-CATALOG-AUTHORITY';
  const apply=['apply','--kubeconfig',f.kubeconfig,'--context',f.profile.context,'--plan',f.output,'--evidence',evidence,'--confirm',confirmation];
  await rotationMain(apply,f.io);
  assert.equal(JSON.parse(f.registry.data['authority-policy.json']).policy_revision,
    authorityTransition===nodeRetryAuthorityTransition?133
    :authorityTransition===workflowAuthorityTransition?132
    :authorityTransition===roomsAuthorityTransition?131
    :authorityTransition===sharingAuthorityTransition?130
    :authorityTransition===availabilityAuthorityTransition?129
    :[backupAuthorityTransition,routeBackupAuthorityTransition].includes(authorityTransition)?128
    :[routeDecisionAuthorityTransition,searchAndRouteAuthorityTransition].includes(authorityTransition)?127
      :authorityTransition===searchServicesAuthorityTransition?126
      :authorityTransition===providerRouteRegistrationAuthorityTransition?125
      :authorityTransition===runtimeWebReadAuthorityTransition?124:authorityTransition===runtimeInspectionAuthorityTransition?123:workChat?121:telegram?107:106);
  assert.equal(f.effects.filter(key=>key.startsWith('configmap/')).length,1);
  assert.equal(f.effects.filter(key=>key.startsWith('deployment/')).length,1);
  assert.equal(f.effects.filter(key=>key.startsWith('job/')).length,1);
  assert.equal(readFileSync(evidence,'utf8').split('\n').filter(Boolean).map(JSON.parse).filter(row=>row.status==='UNKNOWN').length,3);
  f.api.spec.replicas=3;f.api.status.replicas=3;
  await rotationMain(['resume',...apply.slice(1,-2)],f.io);
  assert.equal(f.effects.length,3);
  assert.equal(plan.maintenance.proof.trafficPlanSHA256,admission.proof.trafficPlanSHA256);
});

for(const authorityTransition of catalogTransitionProfiles)test(`public CP projection ${authorityTransition} recovers both lost ACKs without a second create or pointer patch`,async t=>{
  const f=cliFixture(t,{authorityTransition}),telegram=authorityTransition===telegramPolicyTransition,workChat=usesImmutableCatalogProjection(authorityTransition),
    admission=prepareAdmission(f);f.registry.data['authority-policy.json']=f.desired.raw;
  const oldProjection=telegram?addImmutablePredecessor(f):f.predecessorProjection;
  const oldBytes=JSON.stringify(oldProjection);
  const output=join(f.directory,'projection-plan.json'),evidence=join(f.directory,'projection.jsonl');
  await projectionMain(['plan','--policy-transition',authorityTransition,'--context',f.profile.context,'--kubeconfig',f.kubeconfig,
    '--portable-target',f.profilePath,...admission.flags,'--output',output],f.io);
  f.losses.add('projection');f.losses.add('pointer');
  const flags=['--kubeconfig',f.kubeconfig,'--context',f.profile.context,'--plan',output,'--evidence',evidence];
  const confirmation=authorityTransition===searchAndRouteAuthorityTransition?'APPLY-SEARCH-AND-ROUTES-PROJECTION'
      :authorityTransition===nodeRetryAuthorityTransition?'APPLY-NODE-RETRY-PROJECTION'
      :authorityTransition===workflowAuthorityTransition?'APPLY-WORKFLOWS-PROJECTION'
      :authorityTransition===roomsAuthorityTransition?'APPLY-ROOMS-PROJECTION'
      :authorityTransition===sharingAuthorityTransition?'APPLY-SHARING-PROJECTION'
      :authorityTransition===availabilityAuthorityTransition?'APPLY-AVAILABILITY-PROJECTION'
      :authorityTransition===backupAuthorityTransition?'APPLY-BACKUP-PROJECTION'
      :authorityTransition===routeBackupAuthorityTransition?'APPLY-ROUTES-AND-BACKUP-PROJECTION'
      :authorityTransition===routeDecisionAuthorityTransition?'APPLY-ROUTE-DECISION-PROJECTION'
      :authorityTransition===searchServicesAuthorityTransition?'APPLY-SEARCH-SERVICES-PROJECTION'
      :authorityTransition===providerRouteRegistrationAuthorityTransition?'APPLY-PROVIDER-ROUTE-REGISTRATION-PROJECTION'
    :authorityTransition===runtimeWebReadAuthorityTransition?'APPLY-RUNTIME-WEB-READ-PROJECTION'
    :authorityTransition===runtimeInspectionAuthorityTransition?'APPLY-RUNTIME-INSPECTION-PROJECTION'
    :workChat?'APPLY-WORK-CHAT-PROJECTION':telegram?'APPLY-PORTABLE-TELEGRAM-PROJECTION':'APPLY-PORTABLE-CATALOG-PROJECTION';
  await projectionMain(['apply',...flags,'--confirm',confirmation],f.io);
  await projectionMain(['resume',...flags],f.io);
  await projectionMain(['observe',...flags],f.io);
  assert.equal(f.effects.filter(key=>key.startsWith('configmap/control-plane-policy-projection-')).length,1);
  assert.equal(f.effects.filter(key=>key==='patch/control-plane').length,1);
  assert.equal(readFileSync(evidence,'utf8').split('\n').filter(Boolean).map(JSON.parse).filter(row=>row.status==='UNKNOWN').length,2);
  if(oldProjection){
    assert.equal(JSON.stringify(oldProjection),oldBytes);
    const plan=JSON.parse(readFileSync(output));
    assert.equal(plan.predecessor.uid,oldProjection.metadata.uid);
    assert.equal(plan.projection.metadata.labels['kodex.dev/policy-projection-issue'],
      authorityTransition===searchAndRouteAuthorityTransition?'2532'
      :authorityTransition===nodeRetryAuthorityTransition?'1016'
      :authorityTransition===workflowAuthorityTransition?'2593'
      :authorityTransition===roomsAuthorityTransition?'2576'
      :authorityTransition===sharingAuthorityTransition?'2544'
      :[availabilityAuthorityTransition,backupAuthorityTransition,routeBackupAuthorityTransition].includes(authorityTransition)?'2531'
      :authorityTransition===routeDecisionAuthorityTransition?'2530'
      :authorityTransition===searchServicesAuthorityTransition?'2519'
      :authorityTransition===providerRouteRegistrationAuthorityTransition?'2512'
        :authorityTransition===runtimeWebReadAuthorityTransition?'2514':authorityTransition===runtimeInspectionAuthorityTransition?'2510':workChat?'2487':'2143');
  }
});

async function prepareTelegramIntroduction(f){
 const resources=telegramCreateSourceFixture(),planPath=join(f.directory,'introduced.json'),evidencePath=join(f.directory,'introduced.jsonl'),publicationPath=join(f.directory,'introduced-publication.json');
 const target={schema:'kodex.telegram-resource-create-target/v2',sourceSHA:f.revision,context:f.profile.context,clusterUID:f.profile.clusterUID,namespaceUID:f.profile.namespaceUID,
  installationUID:f.installation.metadata.uid,installationSHA256:fingerprint(f.installation.data),publisherUID:f.publisher.metadata.uid,authorityImage:f.publisher.spec.template.spec.containers[0].image,runtimeObservability:telegramPublisherRuntimeObservability(f.publisher,'ENABLED')};
 const observe=()=>({context:f.profile.context,clusterUID:f.profile.clusterUID,namespaceUID:f.profile.namespaceUID,namespace:f.get('namespace','kodex-system'),installation:f.installation,publisher:f.publisher});
 const get=request=>f.get(request.kind.toLowerCase(),request.metadata.name)??null;
 const dryRun=request=>{const r=structuredClone(request);Object.assign(r.metadata,{uid:uid(200),resourceVersion:'1',generation:1});if(r.kind==='Service')Object.assign(r.spec,{clusterIP:'10.43.1.2',clusterIPs:['10.43.1.2'],ipFamilies:['IPv4'],ipFamilyPolicy:'SingleStack'});if(r.kind==='Deployment')r.status={observedGeneration:1,replicas:0};return r;};
 const interactionImage='registry.local.kodex/kodex/interaction-gateway@sha256:'+'d'.repeat(64);
 const plan=planTelegramResourceCreate({target,observed:observe(),resources,interactionImage,get,dryRun,inventory:()=>({items:[]}),planPath,evidencePath,createID:uid(190)});
 const journal={events:[{type:'HEADER',...telegramResourceCreateHeader(plan)}],append(e){this.events.push(e);}};
 let nextUID=200;await telegramResourceCreateStep({phase:'apply',plan,journal,observe,inventory:()=>({items:[]}),get,dryRun,create:request=>{const value=dryRun(request);value.metadata.uid=uid(++nextUID);f.resources.set(request.kind.toLowerCase()+'/'+request.metadata.name,value);return value;}});
 const receipt={schema:'kodex.stable-local-build/v1',component:'interaction-gateway',sourceSHA:f.revision,contextSHA256:'a'.repeat(64),archiveSHA256:'b'.repeat(64),imageDigest:'sha256:'+'d'.repeat(64),publication:'NOT_RUN',admission:'NOT_RUN',nodePull:'NOT_RUN'};
 const image={component:receipt.component,sourceSHA:receipt.sourceSHA,digest:receipt.imageDigest,tag:'stable-'+receipt.sourceSHA+'-'+'d'.repeat(12)};
 const publicationPlan={schema:'kodex.stable-image-publication/v2',artifactProfile:'built',receipt,image,archiveSHA256:receipt.archiveSHA256,context:target.context,clusterUID:target.clusterUID,namespaceUID:target.namespaceUID};
 const publication={publicationPlan,publicationEvidence:[{schema:'kodex.stable-image-publication-attempt/v1',status:'INTENT',mode:'apply',planSHA256:fingerprint(publicationPlan),component:receipt.component,digest:receipt.imageDigest},{status:'PASS',phase:'REGISTRY_PUBLICATION_ONLY',nodePull:'NOT_RUN'}]};
 for(const [path,value] of [[planPath,plan],[publicationPath,publication]])writeFileSync(path,JSON.stringify(value)+'\n',{mode:0o600});
 writeFileSync(evidencePath,journal.events.map(row=>JSON.stringify(row)+'\n').join(''),{mode:0o600});f.state.introduction={resources,inventory:[]};
 return ['--introduced-plan',planPath,'--introduced-evidence',evidencePath,'--introduced-publication',publicationPath];
}

async function terminalFixture(t,options){
  const f=cliFixture(t,options),telegram=f.authorityTransition===telegramPolicyTransition,introductionFlags=telegram?await prepareTelegramIntroduction(f):[],admission=prepareAdmission(f),args=f.args();args[args.indexOf('--action')+1]='rotate';args.push(...admission.flags,...introductionFlags);
  const confirmation=telegram?'APPLY-PORTABLE-TELEGRAM-AUTHORITY':'APPLY-PORTABLE-CATALOG-AUTHORITY';
  await rotationMain(args,f.io);
  const evidence=join(f.directory,'authority.jsonl');
  await rotationMain(['apply','--kubeconfig',f.kubeconfig,'--context',f.profile.context,'--plan',f.output,'--evidence',evidence,'--confirm',confirmation],f.io);
  const plan=JSON.parse(readFileSync(f.output,'utf8')),now=Date.now();
  const ownerStatus={observedAt:new Date(now).toISOString(),operationId:plan.ownerOperationID,status:'RETIRED',operationStatus:'RETIRED',phase:'RETIRE',
    registryRevision:plan.registry.sourceRevision,registrySourceDigestSHA256:plan.registry.sourceDigestSHA256,baseRevision:telegram?4:1,baseDigestSHA256:'c'.repeat(64),
    sourceRevision:telegram?7:4,sourceDigestSHA256:'d'.repeat(64),intentId:uid(90),protocolVersion:2,expectedReadbackCount:authorityPolicyReadbackContract(f.authorityTransition).expectedReadbackCount,actualReadbackCount:telegram?17:16,
    switchNotBefore:new Date(now-90000).toISOString(),previousNotAfter:new Date(now-5000).toISOString(),completedAt:new Date(now-1000).toISOString()};
  f.state.ownerStatus=ownerStatus;f.state.completeStatus=true;
  const freshOutput=join(f.directory,'fresh-plan.json'),freshEvidence=join(f.directory,'fresh.jsonl'),freshArgs=f.args();freshArgs[freshArgs.indexOf('--output')+1]=freshOutput;
  await rotationMain(freshArgs,f.io);
  await rotationMain(['apply','--kubeconfig',f.kubeconfig,'--context',f.profile.context,'--plan',freshOutput,'--evidence',freshEvidence,'--confirm',confirmation],f.io);
  const freshPlan=JSON.parse(readFileSync(freshOutput,'utf8')),freshJob=[...f.jobs.values()].find(job=>job.spec.template.spec.containers[0].args[0]==='rotation-status');
  const input={plan,freshPlan,events:readFileSync(evidence,'utf8').trim().split('\n').map(JSON.parse),
    freshEvents:readFileSync(freshEvidence,'utf8').trim().split('\n').map(JSON.parse),admissionProof:admission.proof,now};
  const read=()=>telegram?readTelegramAuthorityTerminal(input,f.kube,f.io):readCatalogAuthorityTerminal(input,f.kube,f.io);
  return {...f,input,read,ownerStatus,freshJob,admission,evidence,freshOutput,freshEvidence};
}

test('fresh terminal getter reads exact canonical status Job and owner RETIRED without effects',async t=>{
  const f=await terminalFixture(t),before=f.effects.length,proof=await f.read();
  assert.equal(proof.policyRevision,106);assert.equal(proof.operationID,f.input.plan.ownerOperationID);
  assert.equal(proof.expectedReadbackCount,authorityPolicyReadbackContract(catalogPolicyTransition).expectedReadbackCount);assert.equal(proof.actualReadbackCount,16);
  assert.equal(proof.registryRevision,2);assert.equal(proof.snapshotRevision,4);
  assert.equal(proof.trafficPlanSHA256,f.admission.proof.trafficPlanSHA256);
  assert.equal(f.effects.length,before);assert.equal(Object.isFrozen(proof),true);
});

test('timeout watcher не отменяет owner: fresh RETIRED той же операции допускается без нового rotate',async t=>{
  const f=await terminalFixture(t),before=f.effects.length;
  const watcher=[...f.jobs.values()].find(job=>job.spec.template.spec.containers[0].args[0]==='rotation-watch');
  watcher.status={failed:1,conditions:[{type:'Failed',status:'True',reason:'DeadlineExceeded'}]};
  f.input.events.push({...f.input.events.at(-1),status:'FAILED'});
  const proof=await f.read();
  assert.equal(proof.operationID,f.input.plan.ownerOperationID);
  assert.equal(proof.expectedReadbackCount,authorityPolicyReadbackContract(catalogPolicyTransition).expectedReadbackCount);
  assert.equal(f.effects.length,before);
  f.ownerStatus.operationId=uid(98);
  f.jobLogs.set(f.freshJob.metadata.name,JSON.stringify(f.ownerStatus)+'\n');
  await assert.rejects(f.read(),/TERMINAL_OWNER_REJECTED/);
  assert.equal(f.effects.length,before);
});

test('fresh terminal owner rejects stale/foreign/incomplete operation and duplicate log fields',async t=>{
  const f=await terminalFixture(t),name=f.freshJob.metadata.name,before=f.effects.length;
  for(const mutate of [value=>value.observedAt=new Date(f.input.now-30001).toISOString(),value=>value.operationId=uid(99),
    value=>value.status=value.operationStatus='WAITING_RETIRE',value=>value.expectedReadbackCount=15,value=>value.actualReadbackCount=authorityPolicyReadbackContract(catalogPolicyTransition).expectedReadbackCount-1,
    value=>value.registryRevision=106,value=>value.registrySourceDigestSHA256='f'.repeat(64),value=>value.sourceRevision=2,
    value=>value.extra='forbidden']){
    const changed=structuredClone(f.ownerStatus);mutate(changed);f.jobLogs.set(name,JSON.stringify(changed)+'\n');
    await assert.rejects(f.read());
  }
  f.jobLogs.set(name,JSON.stringify(f.ownerStatus).replace('"status":"RETIRED"','"status":"WAITING_RETIRE","status":"RETIRED"')+'\n');
  await assert.rejects(f.read(),/PRIVATE_JSON_REJECTED/);
  assert.equal(f.effects.length,before);
});

test('fresh authority Job proof rejects extra containers, altered credentials/command and incomplete CRI status',async t=>{
  const f=await terminalFixture(t),job=f.freshJob,original=f.jobPods.get(job.metadata.name);
  for(const mutate of [pod=>pod.spec.containers.push({name:'debug',image:job.spec.template.spec.containers[0].image}),
    pod=>pod.spec.initContainers.push({name:'debug',image:job.spec.template.spec.containers[0].image}),
    pod=>pod.spec.ephemeralContainers=[{name:'debug'}],pod=>pod.spec.containers[0].command=['/bin/sh'],
    pod=>pod.spec.volumes[0].secret={secretName:'foreign'},pod=>pod.spec.serviceAccountName='foreign',pod=>pod.spec.hostPID=true,
    pod=>pod.spec.runtimeClassName='foreign',pod=>pod.status.containerStatuses.push(pod.status.containerStatuses[0]),
    pod=>pod.status.containerStatuses[0].imageID='sha256:'+'f'.repeat(64),pod=>pod.status.containerStatuses[0].state={running:{}},
    pod=>pod.metadata.ownerReferences[0].uid=uid(99)]){
    const list=structuredClone(original);mutate(list.items[0]);
    assert.throws(()=>verifyCatalogAuthorityJobPod(job,list),/JOB_POD_REJECTED/);
  }
});

test('default Kubernetes transport preserves trailing empty TSV owner during restore after fresh106 terminal and rejoin',async t=>{
  const f=await terminalFixture(t,{syntheticSource:true}),bin=join(f.directory,'bin'),statePath=join(f.directory,'synthetic-api.json');mkdirSync(bin,{mode:0o700});
  f.api.spec.replicas=3;f.api.status={observedGeneration:1,replicas:3,updatedReplicas:3,readyReplicas:3,availableReplicas:3};
  const state={resources:Object.fromEntries(f.resources),jobs:Object.fromEntries(f.jobs),jobPods:Object.fromEntries(f.jobPods),logs:Object.fromEntries(f.jobLogs),
    kubeconfig:f.kubeconfig,context:f.profile.context,calls:[],effects:0,lostACK:true,malformedOwnerColumn:true};
  writeFileSync(statePath,JSON.stringify(state),{mode:0o600});
  const mock=`#!${process.execPath}
const fs=require('node:fs'),path=require('node:path'),assert=require('node:assert/strict');
const statePath=path.join(__dirname,'../synthetic-api.json'),s=JSON.parse(fs.readFileSync(statePath)),args=process.argv.slice(2);
const save=()=>fs.writeFileSync(statePath,JSON.stringify(s)),out=value=>{save();process.stdout.write(JSON.stringify(value));};
assert.equal(args[args.indexOf('--kubeconfig')+1],s.kubeconfig);assert.equal(args[args.indexOf('--context')+1],s.context);
assert.ok(args.includes('--request-timeout=25s'));s.calls.push(args);
const d=s.resources['deployment/control-api-gateway'];
const apiInventory=()=>{
 const rs={apiVersion:'apps/v1',kind:'ReplicaSet',metadata:{name:'api-rs',uid:'00000000-0000-4000-8000-000000000250',namespace:'kodex-system',ownerReferences:[{kind:'Deployment',name:d.metadata.name,uid:d.metadata.uid,controller:true}]}};
 return [rs,...Array.from({length:d.spec.replicas},(_,index)=>({apiVersion:'v1',kind:'Pod',metadata:{name:'api-reader-'+index,uid:'00000000-0000-4000-8000-00000000025'+(index+1),namespace:'kodex-system',
  labels:{'app.kubernetes.io/name':'control-api-gateway'},ownerReferences:[{kind:'ReplicaSet',name:rs.metadata.name,uid:rs.metadata.uid,controller:true}]},spec:d.spec.template.spec,
  status:{phase:'Running',conditions:[{type:'Ready',status:'True'}],containerStatuses:d.spec.template.spec.containers.map(c=>({name:c.name,ready:true,imageID:c.image}))}}))];
};
const at=args.indexOf('get'),patch=args.indexOf('patch'),logs=args.indexOf('logs');
if(at>=0){
 const kind=args[at+1],name=args[at+2];
 if(kind==='replicasets,pods,jobs'){
  const rows=apiInventory().map(r=>[r.kind,r.metadata.name,r.metadata.uid,r.metadata.labels?.['app.kubernetes.io/name']??'',r.metadata.namespace,JSON.stringify(r.metadata.ownerReferences)].join('\\t'));
  const unrelated=['Job','synthetic-retained-job','${uid(900)}','unrelated','kodex-system'];
  if(!s.malformedOwnerColumn)unrelated.push('');
  rows.push(unrelated.join('\\t'));
  save();process.stdout.write(rows.join('\\n')+'\\n');
 }
 else if(kind==='pod')out(apiInventory().find(r=>r.kind==='Pod'&&r.metadata.name===name));
 else if(kind==='endpointslices')out({items:[]});
 else if(kind==='pods'){const selector=args[args.indexOf('-l')+1];out(selector.startsWith('batch.kubernetes.io/job-name=')?s.jobPods[selector.split('=')[1]]:{items:[]});}
 else if(kind==='job')out(s.jobs[name]);else out(s.resources[kind+'/'+name]);
}else if(logs>=0){save();process.stdout.write(s.logs[args[logs+1].replace('job/','')]);}
else if(patch>=0){
 assert.equal(args[patch+1],'service');assert.equal(args[patch+2],'control-api-gateway');
 const value=s.resources['service/control-api-gateway'],operations=JSON.parse(fs.readFileSync(args[args.indexOf('--patch-file')+1]));
 for(const op of operations.filter(op=>op.op==='test')){let current=value;for(const key of op.path.slice(1).split('/'))current=current[key];assert.deepEqual(current,op.value);}
 if(args.includes('--dry-run=server')){save();process.stdout.write('dry-run');process.exit(0);}
 for(const op of operations.filter(op=>op.op==='add'||op.op==='replace')){const keys=op.path.slice(1).split('/');let parent=value;for(const key of keys.slice(0,-1))parent=parent[key];parent[keys.at(-1)]=op.value;}
 value.metadata.resourceVersion=String(Number(value.metadata.resourceVersion)+1);s.effects++;save();if(s.lostACK)process.exit(9);process.stdout.write('patched');
}else process.exit(10);
`;
  writeFileSync(join(bin,'kubectl'),mock,{mode:0o700});
  const restorePlan=join(f.directory,'restore-plan.json'),restoreEvidence=join(f.directory,'restore.jsonl');
  const flags=['--kubeconfig',f.kubeconfig,'--context',f.profile.context,'--closed-plan',f.admission.paths.planPath,'--closed-evidence',f.admission.paths.evidencePath,
    '--isolation-plan',f.admission.paths.trafficPlanPath,'--isolation-evidence',f.admission.paths.trafficEvidencePath,
    '--authority-plan',f.output,'--authority-evidence',f.evidence,'--authority-status-plan',f.freshOutput,'--authority-status-evidence',f.freshEvidence];
  const run=args=>spawnSync(process.execPath,[join(f.source,'tools/release/component-api-traffic.mjs'),...args],{encoding:'utf8',timeout:30000,
    env:{...process.env,PATH:bin+':'+process.env.PATH}});
  const planArgs=['plan',...flags,'--target',f.profilePath,'--action','restore','--plan',restorePlan];
  let result=run(planArgs);
  assert.notEqual(result.status,0);
  assert.match(result.stderr,/COMPONENT_MIGRATION_METADATA_INVALID/);
  assert.throws(()=>readFileSync(restorePlan),{code:'ENOENT'});
  const malformed=JSON.parse(readFileSync(statePath,'utf8'));
  assert.ok(malformed.calls.some(argv=>argv.includes('replicasets,pods,jobs')&&argv.some(value=>value.startsWith('jsonpath='))));
  assert.equal(malformed.effects,0);
  writeFileSync(statePath,JSON.stringify({...malformed,malformedOwnerColumn:false,calls:[]}));

  result=run(planArgs);
  assert.equal(result.status,0,result.stderr);
  const valid=JSON.parse(readFileSync(statePath,'utf8'));
  assert.ok(valid.calls.some(argv=>argv.includes('replicasets,pods,jobs')));
  assert.equal(valid.calls.some(argv=>argv.includes('job')&&argv.includes('synthetic-retained-job')),false);
  const plan=JSON.parse(readFileSync(restorePlan,'utf8'));
  // Новый status Job подтверждает тот же outcome, исходный plan остаётся прежним.
  const nextStatus=join(f.directory,'next-status-plan.json'),nextEvidence=join(f.directory,'next-status.jsonl');
  const statusArgs=f.args();statusArgs[statusArgs.indexOf('--output')+1]=nextStatus;
  f.state.ownerStatus.observedAt=new Date().toISOString();
  await rotationMain(statusArgs,f.io);
  await rotationMain(['apply','--kubeconfig',f.kubeconfig,'--context',f.profile.context,'--plan',nextStatus,
    '--evidence',nextEvidence,'--confirm','APPLY-PORTABLE-CATALOG-AUTHORITY'],f.io);
  flags[flags.indexOf('--authority-status-plan')+1]=nextStatus;flags[flags.indexOf('--authority-status-evidence')+1]=nextEvidence;
  const refreshed=JSON.parse(readFileSync(statePath,'utf8'));
  refreshed.jobs=Object.fromEntries(f.jobs);refreshed.jobPods=Object.fromEntries(f.jobPods);refreshed.logs=Object.fromEntries(f.jobLogs);
  writeFileSync(statePath,JSON.stringify(refreshed));
  result=run(['apply',...flags,'--plan',restorePlan,'--evidence',restoreEvidence,'--approved-plan-sha',fingerprint(plan)]);
  assert.notEqual(result.status,0,'synthetic lost ACK must remain UNKNOWN');
  const confirmation=readFileSync(restoreEvidence,'utf8').trim().split('\n').map(JSON.parse).find(row=>row.type==='AUTHORITY_CONFIRMED');
  assert.equal(confirmation.plannedTerminalSHA256,plan.authority.terminalSHA256);
  assert.notEqual(confirmation.authority.jobUID,plan.authority.jobUID);
  assert.notEqual(confirmation.authority.freshPlanSHA256,plan.authority.freshPlanSHA256);
  let observed=JSON.parse(readFileSync(statePath,'utf8'));assert.equal(observed.effects,1);
  assert.deepEqual(observed.resources['service/control-api-gateway'].spec,f.admission.trafficPlan.beforeSpec);
  const priorLogs=observed.calls.filter(args=>args.includes('logs')).length;
  // Исторический RESTORED read path не требует нового owner query или повторного patch.
  result=run(['status',...flags,'--plan',restorePlan,'--evidence',restoreEvidence]);assert.equal(result.status,0,result.stderr);
  result=run(['apply',...flags,'--plan',restorePlan,'--evidence',restoreEvidence,'--approved-plan-sha',fingerprint(plan)]);assert.equal(result.status,0,result.stderr);
  observed=JSON.parse(readFileSync(statePath,'utf8'));assert.equal(observed.effects,1);assert.equal(observed.calls.filter(args=>args.includes('logs')).length,priorLogs);
});

// Новый issuer не может появиться одним registry CAS без собственной dormant
// create lineage. Ошибка возникает до server dry-run и любых mutation.
test('107 public rotation требует introduced create/publication proof до registry CAS',async t=>{
 const f=cliFixture(t),args=f.args();args[args.indexOf('--policy-transition')+1]=telegramPolicyTransition;
 args[args.indexOf('--action')+1]='rotate';const admission=prepareAdmission(f);args.push(...admission.flags);
 await assert.rejects(rotationMain(args,f.io),/TELEGRAM_INTRODUCTION_REQUIRED/);
 assert.equal(f.effects.length,0);assert.equal(f.calls.some(argv=>['replace','patch'].includes(argv[0])),false);
});

test('107 positive CLI binds introduced UID, live registry2→3/snapshot4→7 и exact source required-set terminal',async t=>{
 const f=await terminalFixture(t,{authorityTransition:telegramPolicyTransition}),proof=await f.read();
 assert.equal(proof.policyRevision,107);assert.equal(proof.registryRevision,3);assert.equal(proof.snapshotRevision,7);assert.equal(proof.registeredReadbackCount,17);assert.equal(proof.expectedReadbackCount,authorityPolicyReadbackContract(telegramPolicyTransition).expectedReadbackCount);
 assert.equal(f.input.plan.introducedReceiver.deploymentUID,f.get('deployment','interaction-gateway').metadata.uid);
 assert.equal(f.get('deployment','interaction-gateway').spec.replicas,0);
 assert.equal(f.effects.filter(key=>key==='configmap/internal-rpc-authority-publisher-target-registry').length,1);
 const before=f.effects.length;f.ownerStatus.expectedReadbackCount=16;f.jobLogs.set(f.freshJob.metadata.name,JSON.stringify(f.ownerStatus)+'\n');
 await assert.rejects(f.read(),/TERMINAL_OWNER_REJECTED/);assert.equal(f.effects.length,before);
});

test('107 fresh DELIVER owner read is intermediate, stale/foreign/106 state cannot start issuer',async t=>{
 const f=await terminalFixture(t,{authorityTransition:telegramPolicyTransition}),now=f.input.now;
 const status={...f.ownerStatus,status:'DISTRIBUTING',operationStatus:'DISTRIBUTING',phase:'DISTRIBUTE',sourceRevision:5,actualReadbackCount:16,
  deliveryStartedAt:new Date(now-10000).toISOString(),deliveredAt:new Date(now-5000).toISOString()};
 for(const key of ['switchNotBefore','previousNotAfter','completedAt'])delete status[key];
 f.state.ownerStatus=status;f.input.freshEvents.at(-1).rotationStatus='DISTRIBUTING';f.jobLogs.set(f.freshJob.metadata.name,JSON.stringify(status)+'\n');
 const read=()=>readTelegramAuthorityDelivered(f.input,f.kube,f.io),proof=await read();
 assert.equal(proof.state,'PENDING_AUTHORITY');assert.equal(proof.snapshotRevision,5);assert.equal(proof.actualReadbackCount,16);assert.equal(Object.hasOwn(proof,'terminalSHA256'),false);
 assert.equal(proof.introducedReceiverSHA256,fingerprint(f.input.plan.introducedReceiver));
 await assert.rejects(f.read());
 const oldLog=JSON.stringify({...status,observedAt:new Date(now-120000).toISOString()})+'\n';f.jobLogs.set(f.freshJob.metadata.name,oldLog);await read();assert.equal(f.jobLogs.get(f.freshJob.metadata.name),oldLog);
 for(const mutate of [s=>delete s.deliveredAt,s=>s.expectedReadbackCount=16,s=>s.operationId=uid(999),s=>s.registryRevision=2,s=>s.sourceRevision=7]){const altered=structuredClone(status);mutate(altered);f.jobLogs.set(f.freshJob.metadata.name,JSON.stringify(altered)+'\n');await assert.rejects(read());}
});

test('107 registry CAS fresh-check закрывает replaced UID, ранний start, Service drift и orphan до effects',async t=>{
 for(const [mutate,expected] of [
  [f=>f.resources.get('deployment/interaction-gateway').metadata.uid=uid(999),/UID_OR_ALLOCATION_CHANGED/],
  [f=>f.resources.get('deployment/interaction-gateway').spec.replicas=1,/FOREIGN_OR_DRIFTED_RESOURCE/],
  [f=>f.resources.get('service/interaction-gateway').spec.clusterIP='10.43.1.3',/ALLOCATION_INVALID/],
  [f=>f.state.introduction.inventory.push({kind:'Pod',metadata:{name:'interaction-gateway-debug',uid:uid(900),namespace:'kodex-system'},spec:{serviceAccountName:'interaction-gateway'}}),/ORPHAN_WORKLOAD_PRESENT/],
 ]){
  const f=cliFixture(t,{authorityTransition:telegramPolicyTransition}),flags=await prepareTelegramIntroduction(f),admission=prepareAdmission(f),args=f.args();
  args[args.indexOf('--action')+1]='rotate';args.push(...admission.flags,...flags);await rotationMain(args,f.io);const before=fingerprint(f.registry.data);mutate(f);
  await assert.rejects(rotationMain(['apply','--kubeconfig',f.kubeconfig,'--context',f.profile.context,'--plan',f.output,'--evidence',join(f.directory,'denied.jsonl'),'--confirm','APPLY-PORTABLE-TELEGRAM-AUTHORITY'],f.io),expected);
  assert.equal(f.effects.length,0);assert.equal(fingerprint(f.registry.data),before);
 }
});

test('CP policy projection API ACK UID запрещает replacement между ACK и первым GET',async t=>{
 const f=cliFixture(t),admission=prepareAdmission(f);f.registry.data['authority-policy.json']=f.desired.raw;
 const output=join(f.directory,'ack-projection-plan.json'),evidence=join(f.directory,'ack-projection.jsonl');
 await projectionMain(['plan','--policy-transition',catalogPolicyTransition,'--context',f.profile.context,'--kubeconfig',f.kubeconfig,
  '--portable-target',f.profilePath,...admission.flags,'--output',output],f.io);
 let acknowledgementUID;
 const io={...f.io,execFileSync:(command,args,options)=>{
  const result=f.io.execFileSync(command,args,options);
  if(args.includes('create')){const request=JSON.parse(options.input);if(request.kind==='ConfigMap'){
   acknowledgementUID=JSON.parse(result).metadata.uid;f.resources.get('configmap/'+request.metadata.name).metadata.uid=uid(990);
  }}return result;
 }};
 const flags=['--kubeconfig',f.kubeconfig,'--context',f.profile.context,'--plan',output,'--evidence',evidence];
 await assert.rejects(()=>projectionMain(['apply',...flags,'--confirm','APPLY-PORTABLE-CATALOG-PROJECTION'],io),/CONFIGMAP_REPLACED/);
 assert.equal(f.effects.filter(key=>key==='patch/control-plane').length,0);
 const rows=readFileSync(evidence,'utf8').trim().split('\n').map(JSON.parse);
 assert.equal(rows.find(row=>row.status==='ACK'&&row.operation==='CREATE_PROJECTION_ACK').uid,acknowledgementUID);
 await assert.rejects(()=>projectionMain(['resume',...flags],f.io),/CONFIGMAP_REPLACED/);
 assert.equal(f.effects.length,1);
});

test('CP projection invalid successful ACK и missing after intent не дают нового create при resume',async t=>{
 for(const mode of ['invalid-ack','lost-and-missing']){
  const f=cliFixture(t),admission=prepareAdmission(f);f.registry.data['authority-policy.json']=f.desired.raw;
  const output=join(f.directory,'invalid-ack-plan.json'),evidence=join(f.directory,'invalid-ack.jsonl');
  await projectionMain(['plan','--policy-transition',catalogPolicyTransition,'--context',f.profile.context,'--kubeconfig',f.kubeconfig,
   '--portable-target',f.profilePath,...admission.flags,'--output',output],f.io);
  const io={...f.io,execFileSync:(command,args,options)=>{
   const result=f.io.execFileSync(command,args,options);
   if(args.includes('create')){const body=JSON.parse(options.input);if(body.kind==='ConfigMap'){
    if(mode==='invalid-ack')return JSON.stringify({apiVersion:'v1',kind:'ConfigMap'});
    f.resources.delete('configmap/'+body.metadata.name);throw Error('SYNTHETIC_RESPONSE_LOST');
   }}return result;
  }};
  const flags=['--kubeconfig',f.kubeconfig,'--context',f.profile.context,'--plan',output,'--evidence',evidence];
  await assert.rejects(()=>projectionMain(['apply',...flags,'--confirm','APPLY-PORTABLE-CATALOG-PROJECTION'],io),mode==='invalid-ack'?/CREATE_ACK_INVALID/:/CONFIGMAP_READBACK_FAILED/);
  await assert.rejects(()=>projectionMain(['resume',...flags],f.io),mode==='invalid-ack'?/CREATE_ACK_INVALID/:/MISSING_AFTER_CREATE_INTENT/);
  assert.equal(f.effects.length,1);assert.equal(f.effects[0].startsWith('configmap/'),true);
 }
});

test('проверка исходной политики до остановки API отклоняет уже сменившийся реестр',async t=>{
  const f=cliFixture(t,{authorityTransition:searchAndRouteAuthorityTransition});
  const args=[...f.args(),'--check-predecessor','true'];
  await rotationMain(args,f.io);
  assert.deepEqual(f.effects,[]);
  f.registry.data['authority-policy.json']=f.desired.raw;
  await assert.rejects(rotationMain(args,f.io),/POLICY|PROJECTION/);
  assert.deepEqual(f.effects,[]);
});

function rotationArgs(f){
  const args=f.args();
  args[args.indexOf('--action')+1]='rotate';
  return [...args,...prepareAdmission(f).flags];
}

const sourcePolicy=f=>join(f.source,'deploy/k8s/base/internal-rpc-authority-publisher/authority-policy.json');
const preflightArgs=f=>[...f.args(),'--check-predecessor','true'];

test('131→132→133 использует один канонический файл и точно совпадающие промежуточные байты',async t=>{
  const first=cliFixture(t,{authorityTransition:workflowAuthorityTransition});
  const second=cliFixture(t,{authorityTransition:nodeRetryAuthorityTransition});
  const source=readFileSync(sourcePolicy(first),'utf8');
  assert.equal(JSON.parse(source).policy_revision,133);
  for(const [f,revision] of [[first,132],[second,133]]){
    const check=preflightArgs(f);
    check[check.indexOf('--source')+1]=first.source;
    check[check.indexOf('--output')+1]=join(f.directory,'preflight.json');
    await rotationMain(check,f.io);
    const args=rotationArgs(f);
    args[args.indexOf('--source')+1]=first.source;
    await rotationMain(args,f.io);
    const plan=JSON.parse(readFileSync(f.output,'utf8'));
    const raw=plan.registry.desiredData['authority-policy.json'];
    assert.equal(plan.registry.policyRevision,revision);
    assert.equal(raw,f.desired.raw);
    assert.equal(readFileSync(sourcePolicy(first),'utf8'),source);
    assert.equal(f.calls.filter(args=>args[0]==='replace'&&args.includes('--dry-run=server')).length,1);
    assert.deepEqual(f.effects,[]);
    if(revision===132){
      assert.equal(raw,second.previous.raw);
      second.registry.data=structuredClone(plan.registry.desiredData);
    }
  }
});

test('подмена исходника 133 на промежуточный каталог, иной формат или другую операцию блокирует close и rotate',async t=>{
  const f=cliFixture(t,{authorityTransition:workflowAuthorityTransition});
  const file=sourcePolicy(f),source=readFileSync(file,'utf8'),parsed=JSON.parse(source);
  const retry=parsed.policy.operation_bindings.find(binding=>binding.operation_id==='platform.command.runs.node.retry');
  retry.permission='changed';
  const rotate=rotationArgs(f);
  for(const raw of [workChatPolicySource('desired',workflowAuthorityTransition).raw,source+'\n',JSON.stringify(parsed)+'\n']){
    writeFileSync(file,raw);
    for(const args of [preflightArgs(f),rotate]){
      await assert.rejects(rotationMain(args,f.io),/CATALOG_POLICY_SOURCE_REJECTED/);
    }
  }
  assert.ok(!existsSync(f.output));
  assert.ok(!f.calls.some(args=>['create','replace'].includes(args[0])));
  assert.deepEqual(f.effects,[]);
});

test('размер замены включает все значения UTF-8 и binaryData до остановки API и перед CAS',async t=>{
  const f=cliFixture(t,{authorityTransition:workflowAuthorityTransition});
  const next=advanceWorkChatAuthorityRegistry(f.registry.data['key-delivery-targets.yaml'],workChatRegistrySource()).raw;
  const data={...f.registry.data,'authority-policy.json':f.desired.raw,'key-delivery-targets.yaml':next,extra:'ёж'};
  const remaining=(1<<20)-Object.values(data).reduce((sum,value)=>sum+Buffer.byteLength(value),0);
  assert.ok(remaining>0);
  f.registry.data.extra=data.extra;
  f.registry.binaryData={kept:Buffer.alloc(remaining+1).toString('base64')};
  const rotate=rotationArgs(f);
  for(const args of [preflightArgs(f),rotate]){
    await assert.rejects(rotationMain(args,f.io),/ROTATION_REGISTRY_CONFIGMAP_TOO_LARGE/);
    assert.ok(!existsSync(f.output));
  }
  assert.ok(!f.calls.some(args=>['create','replace'].includes(args[0])));
  f.registry.binaryData.kept=Buffer.alloc(remaining).toString('base64');
  await rotationMain(rotate,f.io);
  assert.deepEqual(f.effects,[]);
  const plan=JSON.parse(readFileSync(f.output,'utf8'));
  assert.equal(plan.registry.desiredData.extra,data.extra);
  assert.ok(f.calls.some(args=>args[0]==='replace'&&args.includes('--dry-run=server')));
});

test('отказ и изменение ответа пробного replace закрывают выдачу плана до Job и записи',async t=>{
  const f=cliFixture(t,{authorityTransition:workflowAuthorityTransition}),args=rotationArgs(f);
  f.state.preview=()=>{throw Error('SYNTHETIC_ADMISSION_REJECTION');};
  await assert.rejects(rotationMain(args,f.io),/SYNTHETIC_ADMISSION_REJECTION/);
  for(const change of [
    obj=>{obj.metadata.uid=uid(90);},
    obj=>{obj.data['authority-policy.json']=f.previous.raw;},
    obj=>{obj.binaryData={unplanned:'YQ=='};},
  ]){
    f.state.preview=obj=>{change(obj);return JSON.stringify(obj);};
    await assert.rejects(rotationMain(args,f.io),/ROTATION_REGISTRY_DRY_RUN_DRIFT/);
  }
  assert.ok(!existsSync(f.output));
  assert.ok(!f.calls.some(args=>args[0]==='create'));
  assert.deepEqual(f.effects,[]);
});

test('после планирования нельзя подменить исходные байты или подложить иную ревизию в замену',async t=>{
  const f=cliFixture(t,{authorityTransition:workflowAuthorityTransition});
  await rotationMain(rotationArgs(f),f.io);
  const plan=JSON.parse(readFileSync(f.output,'utf8')),file=sourcePolicy(f),source=readFileSync(file);
  const apply=['apply','--kubeconfig',f.kubeconfig,'--context',f.profile.context,'--plan',f.output,
    '--evidence',join(f.directory,'events'),'--confirm','APPLY-WORKFLOWS-AUTHORITY'];
  writeFileSync(file,workChatPolicySource('desired',workflowAuthorityTransition).raw);
  await assert.rejects(rotationMain(apply,f.io),/CATALOG_POLICY_SOURCE_REJECTED/);
  writeFileSync(file,source);
  plan.registry.desiredData['authority-policy.json']=f.previous.raw;
  plan.registry.desiredDataSHA256=fingerprint(plan.registry.desiredData);
  writeFileSync(f.output,JSON.stringify(plan));
  await assert.rejects(rotationMain(apply,f.io),/WORK_CHAT_POLICY_RENDER_CHANGED/);
  assert.deepEqual(f.effects,[]);
});
