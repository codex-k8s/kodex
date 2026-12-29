// Узкое обслуживание SQL claim: очередь сохраняется, controller выключен до
// FF и exact serving readback. Этот путь не заменяет idle gate runner/policy.
import { readFileSync, realpathSync, openSync, writeFileSync, fsyncSync, closeSync } from 'node:fs';
import { createHash } from 'node:crypto';
import { execFileSync } from 'node:child_process';
import { pathToFileURL } from 'node:url';
import { homedir } from 'node:os';
import { fingerprint } from '../release/scoped-release.mjs';
import { exactActiveWorkerPods } from '../release/worker-grant-transition.mjs';
import { trustedSourceRoots } from './source-git-trust.mjs';

const hash = bytes => createHash('sha256').update(bytes).digest('hex');
const check = (condition, code) => { if (!condition) throw Error(code); };
export function verifyIdleTurns(state, now = Date.now()) {
  check(Number.isFinite(Date.parse(state?.at)) && Math.abs(now-Date.parse(state.at)) < 30000 &&
    ['runningNodes','claimedLeases','openBuilds','pendingAdmissions','pendingPromotions'].every(k=>state[k]===0) &&
    /^[a-f0-9]{64}$/.test(state.pins??''), 'IDLE_TURNS_REQUIRED');
}
export function verifyDelta(paths) {
  const allowed = new Set([
    'services/internal/control-plane/internal/repository/postgres/platform/sql/runtime_files_capture_entries.sql',
    'services/internal/control-plane/internal/repository/postgres/platform/runtime_files_capture_plan_test.go',
    'services/internal/control-plane/internal/repository/postgres/platform/provider_renewal_component_test.go',
    'services/internal/control-plane/internal/maintenance/providermodelcatalog/renewal_worker_test.go',
    'services/internal/runtime-controller/internal/app/runtime.go',
    'services/internal/runtime-controller/internal/app/runtime_test.go',
    'tools/dev/runtime-queue-state-readback.sql', 'tools/dev/queued-runtime-source-update.sql',
    'tools/dev/queued-runtime-source-update.mjs', 'tools/dev/queued-runtime-source-update.test.mjs',
    'docs/operations/self-development-handoff.md', 'docs/operations/self-development-dogfooding.md',
    'docs/qa/bootstrap-1797-evidence-ledger.md',
  ]);
  check(paths.length>0 && paths.every(p=>allowed.has(p)), 'SQL_ONLY_DELTA_REQUIRED');
}

export function queueIdentity(state) {
  verifyIdleTurns(state);
  check(Number.isSafeInteger(state.queuedNodes) && state.queuedNodes>=0 && /^[a-f0-9]{64}$/.test(state.queueSHA256),
    'QUEUE_IDENTITY_REQUIRED');
  return { pins:state.pins, queuedNodes:state.queuedNodes, queueSHA256:state.queueSHA256 };
}

export function unchangedQueue(before, after) {
  check(fingerprint(queueIdentity(before))===fingerprint(queueIdentity(after)), 'QUEUED_RUNTIME_CHANGED');
}

async function main() {
  const [source,hot,previous,target,binary,mode,reviewed,evidence] = process.argv.slice(2);
  let paused=false, deployment, originalTemplate, stage='preflight';
  const run=(cmd,args,options={})=>execFileSync(cmd,args,{encoding:'utf8',timeout:20000,maxBuffer:2<<20,stdio:['pipe','pipe','pipe'],...options}).trim();
  const git=(root,...args)=>run('git',['-C',root,...args]);
  const kube=(...args)=>run('kubectl',['--context=k3d-kodex','--request-timeout=15s','-n','kodex-system',...args]);
  const state=()=>JSON.parse(run('kubectl',['--context=k3d-kodex','--request-timeout=15s','-n','kodex-system','exec','-i','kodex-postgresql-0','--','psql','-X','-qAt','-v','ON_ERROR_STOP=1','-U','postgres','-d','control_plane'],{input:readFileSync(new URL('./queued-runtime-source-update.sql',import.meta.url))}));
  const readDeployment=()=>JSON.parse(kube('get','deployment/runtime-controller','-o','json'));
  const restore=()=>{
    const fresh=readDeployment();
    check(fresh.metadata.uid===deployment.metadata.uid && hash(JSON.stringify(fresh.spec.template))===originalTemplate && fresh.spec.replicas===0,'CONTROLLER_RESTORE_CONFLICT');
    kube('scale','deployment/runtime-controller','--replicas=1','--current-replicas=0','--resource-version='+fresh.metadata.resourceVersion);
    paused=false;
  };
  const servingELF=()=>{
    const pods=JSON.parse(kube('get','pods','-l','app.kubernetes.io/name=control-plane','-o','json')).items
      .filter(p=>p.status.phase==='Running' && !p.metadata.deletionTimestamp && p.status.containerStatuses?.some(c=>c.name==='control-plane'&&c.ready));
    if(pods.length!==1 || mode && pods[0].metadata.annotations?.['kodex.dev/source-root']!==hot)return '';
    const raw=kube('exec',pods[0].metadata.name,'-c','control-plane','--','sh','-c',"for pid in $(ps -o pid,comm | awk '$2==\"main\" {print $1}'); do sha256sum /proc/$pid/exe; done");
    return /^([a-f0-9]{64}) +\/proc\/\d+\/exe$/.exec(raw)?.[1]??'';
  };
  try {
    const readback=mode==='--readback';
    const applying=mode==='--reviewed-plan-sha256';
    check((process.argv.length===7 || process.argv.length===8 && (readback || mode==='--inspect') ||
      process.argv.length===10 && applying && /^[a-f0-9]{64}$/.test(reviewed) && evidence?.startsWith('/')) &&
      realpathSync(source)===source && realpathSync(hot)===hot && source!==hot &&
      /^[a-f0-9]{40}$/.test(previous??'') && /^[a-f0-9]{40}$/.test(target??'') && previous!==target,'EXACT_SOURCE_REQUIRED');
    if(mode){
      check(source.startsWith(hot+'/.agents/') || source.startsWith(homedir()+'/worktrees/'), 'EXACT_SOURCE_REQUIRED');
      trustedSourceRoots(source,target);
      trustedSourceRoots(hot,readback?target:previous);
      check(git(source,'rev-parse','--path-format=absolute','--git-common-dir')===
        git(hot,'rev-parse','--path-format=absolute','--git-common-dir'),'EXACT_SOURCE_REQUIRED');
    }else check(source.startsWith(hot+'/.agents/'),'EXACT_SOURCE_REQUIRED');
    check(git(source,'rev-parse','HEAD')===target && git(hot,'rev-parse','HEAD')===(readback?target:previous) &&
      git(source,'status','--porcelain')==='' && git(hot,'status','--porcelain')==='' &&
      git(hot,'branch','--show-current')==='kodex-agent/issue-1797-full21-v7','SOURCE_PRECONDITION_FAILED');
    git(hot,'merge-base','--is-ancestor',previous,target);
    verifyDelta(git(source,'diff','--name-only',previous,target).split('\n'));
    const runtimePath='services/internal/runtime-controller/internal/app/runtime.go';
    const oldRuntime=git(hot,'show',previous+':'+runtimePath);
    const newRuntime=git(source,'show',target+':'+runtimePath);
    const claimPatch='\t// Каталог и authority каждого задания фиксируются отдельной bounded\n\t// транзакцией. Это не ограничивает число одновременно работающих tracker.\n\tif limit > 1 {\n\t\tlimit = 1\n\t}';
    check(newRuntime===oldRuntime || newRuntime===oldRuntime.replace('\tif limit > 8 {\n\t\tlimit = 8\n\t}',claimPatch),'CLAIM_BATCH_DELTA_REQUIRED');
    const expectedELF=hash(readFileSync(binary));

    deployment=readDeployment(); originalTemplate=hash(JSON.stringify(deployment.spec.template));
    check(deployment.spec.replicas===1 && deployment.spec.template.metadata.labels?.['kodex.dev/security-profile']==='trusted-cluster' &&
      deployment.spec.template.metadata.labels?.['kodex.dev/local-profile']==='hot-reload','TRUSTED_CONTROLLER_REQUIRED');
    const instance={previous,target,servingELF:expectedELF,uid:deployment.metadata.uid,template:originalTemplate};
    if(mode){
      const onSource=workload=>workload.spec.template.metadata.annotations?.['kodex.dev/source-root']===hot;
      check(onSource(deployment) && onSource(JSON.parse(kube('get','deployment/control-plane','-o','json'))),
        'MOUNTED_SOURCE_REQUIRED');
      const inventory=kind=>JSON.parse(kube('get',kind,'-o','json')).items;
      exactActiveWorkerPods(deployment,inventory('replicasets'),inventory('pods'));
      for(const name of ['kube-system','kodex-system']){
        const ns=JSON.parse(kube('get','namespace',name,'-o','json'));
        check(name==='kube-system' || ns.metadata.labels?.['kodex.dev/environment']==='staging','STAGING_REQUIRED');
        instance[name==='kube-system'?'clusterUID':'namespaceUID']=ns.metadata.uid;
      }
    }
    if(readback){
      check(servingELF()===expectedELF,'SERVING_ELF_MISMATCH');
      console.log(JSON.stringify({status:'OBSERVED',...instance}));return;
    }
    const before=state();
    const plan={...instance,...queueIdentity(before)};
    const planSHA256=fingerprint(plan);
    if(mode==='--inspect'){
      console.log(JSON.stringify({status:'PLANNED',...plan,planSHA256}));return;
    }
    if(applying)check(planSHA256===reviewed,'QUEUE_PLAN_CHANGED');
    stage='quiesce';
    kube('scale','deployment/runtime-controller','--replicas=0','--current-replicas=1','--resource-version='+deployment.metadata.resourceVersion);paused=true;
    const until=Date.now()+90000;
    while(true){
      const pods=JSON.parse(kube('get','pods','-l','app.kubernetes.io/name=runtime-controller','-o','json')).items;
      if(!pods.some(p=>!['Succeeded','Failed'].includes(p.status.phase)))break;
      check(Date.now()<until,'CONTROLLER_DRAIN_TIMEOUT'); await new Promise(r=>setTimeout(r,1000));
    }
    unchangedQueue(before,state());
    stage='source-ff';
    const stopped=readDeployment();
    check(stopped.metadata.uid===deployment.metadata.uid && fingerprint(stopped.spec)===fingerprint({...deployment.spec,replicas:0}),
      'CONTROLLER_DRAIN_CHANGED');
    check(git(hot,'rev-parse','HEAD')===previous && git(hot,'status','--porcelain')==='' &&
      git(hot,'branch','--show-current')==='kodex-agent/issue-1797-full21-v7','HOT_CHANGED');
    git(hot,'merge','--ff-only',target);
    check(git(hot,'rev-parse','HEAD')===target && git(hot,'status','--porcelain')==='','SOURCE_READBACK_FAILED');
    stage='serving';const deadline=Date.now()+180000;
    while(true){
      let actual='';try{actual=servingELF();}catch{}
      if(actual===expectedELF)break;
      check(Date.now()<deadline,'SERVING_ELF_MISMATCH');await new Promise(r=>setTimeout(r,1000));
    }
    const final=state();unchangedQueue(before,final);
    if(applying){
      const fd=openSync(evidence,'wx',0o600);
      try{writeFileSync(fd,JSON.stringify({status:'DRAINED',planSHA256,...plan}));fsyncSync(fd);}finally{closeSync(fd);}
    }
    restore();
    if(applying){
      stage='restore';
      const untilReady=Date.now()+150000;
      while(true){
        const fresh=readDeployment();
        check(fresh.metadata.uid===deployment.metadata.uid && fingerprint(fresh.spec)===fingerprint(deployment.spec),
          'CONTROLLER_RESTORE_CONFLICT');
        if(fresh.status?.observedGeneration>=fresh.metadata.generation && fresh.status.readyReplicas===1 &&
          fresh.status.updatedReplicas===1 && fresh.status.availableReplicas===1)break;
        check(Date.now()<untilReady,'CONTROLLER_RESTORE_TIMEOUT');
        await new Promise(r=>setTimeout(r,1000));
      }
    }
    console.log(JSON.stringify({status:'PASS',at:new Date().toISOString(),target,servingELF:expectedELF,controllerRestored:true,publishedPins:final.pins}));
  } catch(error) {
    let restored=!paused;if(paused)try{restore();restored=true;}catch{}
    console.log(JSON.stringify({status:'FAIL',stage,code:/^[A-Z_]+$/.test(error.message)?error.message:'OPERATION_FAILED',controllerRestored:restored,sourceReadbackRequired:true}));process.exitCode=1;
  }
}
if(process.argv[1] && import.meta.url===pathToFileURL(process.argv[1]).href)await main();
