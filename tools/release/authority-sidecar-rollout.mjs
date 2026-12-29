#!/usr/bin/env node
import {readAuthorityExecutable} from './authority-executable-readback.mjs';
import { execFileSync } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { readFileSync, writeFileSync, openSync, writeSync, fsyncSync, closeSync } from 'node:fs';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { fingerprint, withPrivatePatchFile } from './scoped-release.mjs';
import {workloadPods} from '../dev/component-manifest.mjs';
import { inspectSource } from './application-source.mjs';

const namespace='kodex-system';
export const authorityDeploymentRoles={
 'control-plane':['issuer','verifier'],'secret-broker':['issuer','verifier'],'stt-tts-service':['issuer','verifier'],
 'control-api-gateway':['issuer'],'email-bridge':['issuer'],'runtime-controller':['issuer'],
 'integration-gateway':['issuer'],'interaction-gateway':['issuer'],'automation-scheduler':['issuer'],
 'session-archive':['issuer'],'role-image-builder':['issuer'],
};
function requireValue(ok,code){if(!ok)throw new Error(code);}
export function planSidecars(deployment,target,inspect=inspectSource) {
 return buildSidecarPlan(deployment,target,inspect,true);
}
// Восстановление разрешает только проверенные readers конкретного инцидента.
// Оно не продлевает PREVIOUS и не предоставляет обычному rollout обход health.
export const readerRecoveryRevision='e11a306ce4184becace76502346c9f89459495f1';
export const readerRecoveryImage='registry.local.kodex/kodex/internal-rpc-authority@sha256:d645561e5ae7cc223bbb0bf1f523eb8bf4c245a249ba3a5807e609867a4185f9';
export const readerRecoveryBinaries={issuer:'021e248d27858a5ac53eee9343cca444606ced2cc199cb5aed33e4f40fa44491',verifier:'8b9f50a492e74a5a666bc7e69a6b7ff0e57ee9cbf9900b44ae1e331f8fecd65a'};
export const readerRecoveryImageBinaries={issuer:'921e7241fbec18ea0df69f5bde25b17de676215840347538d2ec0726dd41fa1e',verifier:'1513167edec7fd468e57d1d8fbdd667ff336ad8e698e5ce7e02707fa60472610'};
export function validateReaderRecovery(rotation,publisher,registry,capability) {
 requireValue(rotation?.version===3&&rotation.action==='rotate'&&rotation.intentID==='ac1954d0-24c6-49bf-adb1-621b8ec8f548'&&rotation.ownerOperationID==='ae8d8192-e49b-57d7-8844-6639850359db'&&
  publisher?.metadata?.namespace===namespace&&publisher.metadata.name==='internal-rpc-authority-publisher'&&publisher.metadata.uid===rotation.publisher?.uid&&fingerprint(publisher.spec)===rotation.publisher.desiredSpecSHA256&&
  registry?.metadata?.namespace===namespace&&registry.metadata.name==='internal-rpc-authority-publisher-target-registry'&&registry.metadata.uid===rotation.registry?.uid&&fingerprint(registry.data)===rotation.registry.desiredDataSHA256,'READER_RECOVERY_ROTATION_BOUNDARY_CHANGED');
 requireValue(capability?.version===1&&capability.protocol===2&&capability.revision===readerRecoveryRevision&&capability.imageVersion===readerRecoveryRevision&&
  fingerprint(capability.binaries)===fingerprint(readerRecoveryBinaries)&&fingerprint(capability.imageBinaries)===fingerprint(readerRecoveryImageBinaries),'READER_RECOVERY_CAPABILITY_REJECTED');
}
export function planRecoverySidecars(deployment,target,rotation,publisher,registry,capability,inspect=inspectSource) {
 validateReaderRecovery(rotation,publisher,registry,capability);
 requireValue(target.profile==='source'?target.source?.revision===readerRecoveryRevision:target.profile==='image'&&target.image===readerRecoveryImage,'READER_RECOVERY_TARGET_REJECTED');
 return {...buildSidecarPlan(deployment,target,inspect,false),recoveryOnly:true};
}
function buildSidecarPlan(deployment,target,inspect,healthy) {
 const {metadata:m,spec:s,status:t}=deployment;
 requireValue(deployment.kind==='Deployment'&&m.namespace===namespace&&Object.hasOwn(authorityDeploymentRoles,m.name)&&m.name===target.name&&
  m.labels?.['app.kubernetes.io/part-of']==='kodex'&&!m.deletionTimestamp&&s.replicas>0&&!s.paused&&t?.observedGeneration>=m.generation&&
  (!healthy||['replicas','updatedReplicas','readyReplicas','availableReplicas'].every(k=>t[k]===s.replicas)),'EXACT_HEALTHY_AUTHORITY_WORKLOAD_REQUIRED');
 requireValue(['source','image'].includes(target.profile)&&target.roles?.length>0&&new Set(target.roles).size===target.roles.length&&
  target.roles.every(role=>authorityDeploymentRoles[m.name].includes(role)),'CLOSED_AUTHORITY_ROLES_REQUIRED');
 const next=structuredClone(s),rollback={name:m.name,profile:target.profile,roles:target.roles,previous:[]};
 for(const role of target.roles) {
  const entries=[...(next.template.spec.containers??[]),...(next.template.spec.initContainers??[])].filter(c=>c.name===`internal-rpc-authority-${role}`);
  requireValue(entries.length===1,'EXACT_AUTHORITY_CONTAINER_REQUIRED');const c=entries[0];
  const hot=c.command?.includes('/workspace/tools/dev/run-go-hot-reload.sh')&&c.args?.[0]==='services/internal/internal-rpc-authority'&&c.args?.[1]===`./cmd/internal-rpc-authority-${role}`;
  if(target.profile==='image') {
   requireValue(!hot&&c.command?.includes(`/usr/local/bin/internal-rpc-authority-${role}`)&&/^[a-z0-9][a-z0-9./:_-]*@sha256:[a-f0-9]{64}$/.test(target.image??''),'EXACT_IMMUTABLE_AUTHORITY_IMAGE_REQUIRED');
   rollback.previous.push({role,image:c.image});c.image=target.image;
  } else {
   requireValue(hot&&m.labels?.['kodex.dev/local-profile']==='hot-reload'&&inspect(target.source.path).revision===target.source.revision,'EXACT_AUTHORITY_SOURCE_REQUIRED');
   const mounts=c.volumeMounts.filter(m=>m.mountPath==='/workspace');requireValue(mounts.length===1&&mounts[0].readOnly===true&&!mounts[0].subPath&&!mounts[0].subPathExpr,'READONLY_AUTHORITY_SOURCE_REQUIRED');
   const mount=mounts[0],original=next.template.spec.volumes.find(v=>v.name===mount.name);requireValue(original?.hostPath?.type==='Directory','HOST_SOURCE_REQUIRED');
   rollback.previous.push({role,source:{path:original.hostPath.path,revision:inspect(original.hostPath.path).revision}});
   const name=`dev-authority-${role}-source`,existing=next.template.spec.volumes.find(v=>v.name===name);
   const others=[...(next.template.spec.containers??[]),...(next.template.spec.initContainers??[])].filter(item=>item!==c);
   requireValue(!others.some(item=>item.volumeMounts?.some(m=>m.name===name)),'AUTHORITY_SOURCE_SHARED');
   if(existing){requireValue(mount.name===name&&existing.hostPath,'AUTHORITY_SOURCE_OWNER_MISMATCH');existing.hostPath.path=target.source.path;}
   else{next.template.spec.volumes.push({name,hostPath:{path:target.source.path,type:'Directory'}});mount.name=name;}
  }
 }
 requireValue(fingerprint(s)!==fingerprint(next),'AUTHORITY_ROLLOUT_UNCHANGED');
 return {name:m.name,uid:m.uid,resourceVersion:m.resourceVersion,before:s,after:next,rollback};
}
export function rollbackSidecars(current,saved) {
 requireValue(!saved.recoveryOnly,'READER_RECOVERY_FORWARD_ONLY');
 requireValue(current.metadata.uid===saved.uid&&fingerprint(current.spec)===fingerprint(saved.after),'AUTHORITY_ROLLBACK_DRIFT');
 return [{op:'test',path:'/metadata/uid',value:saved.uid},{op:'test',path:'/metadata/resourceVersion',value:current.metadata.resourceVersion},{op:'test',path:'/spec',value:saved.after},{op:'replace',path:'/spec',value:saved.before}];
}
export function validateFreshnessWatch(job,lines,now=Date.now(),capability,inspect=inspectSource) {
 const p=job.spec?.template?.spec,c=p?.containers?.[0];
 requireValue(job.metadata?.namespace===namespace&&job.metadata.name?.startsWith('authority-freshness-')&&p.serviceAccountName==='internal-rpc-authority-migrator'&&
  c?.name==='migrate'&&fingerprint(c.command)===fingerprint(['/workspace/tools/dev/run-go-command.sh'])&&
  ['freshness-status','freshness-watch'].includes(c.args?.[2])&&c.args?.[0]==='services/internal/internal-rpc-authority'&&c.args?.[1]==='./cmd/cli','EXACT_FRESHNESS_READBACK_JOB_REQUIRED');
 const mount=c.volumeMounts?.find(m=>m.mountPath==='/workspace');
 const source=p.volumes?.find(v=>v.name===mount?.name)?.hostPath;
 requireValue(c.image==='docker.io/library/golang:1.26.12-alpine3.24@sha256:331a6c8bb44067c328e5bf9b1dece056b1583432ece8f14fd160166c12fc98ef'&&p.containers.length===1&&p.automountServiceAccountToken===false&&mount?.readOnly===true&&!mount.subPath&&!mount.subPathExpr&&source?.type==='Directory'&&capability?.protocol===2&&inspect(source.path).revision===capability.revision,'EXACT_FRESHNESS_READBACK_SOURCE_REQUIRED');
 const rows=lines.trim().split('\n').filter(line=>line.startsWith('{')).map(line=>JSON.parse(line));const last=rows.at(-1);
 requireValue(last&&[1,2].includes(last.version)&&Number.isFinite(Date.parse(last.observedAt))&&now-Date.parse(last.observedAt)>=0&&now-Date.parse(last.observedAt)<=5000,'FRESH_POLICY_READBACK_REQUIRED');
 return last.version;
}

const changedDuringReadback='AUTHORITY_CHANGED_DURING_READBACK';
function ready(deployment) {
 const {metadata,spec,status}=deployment;
 return !metadata.deletionTimestamp&&status?.observedGeneration>=metadata.generation&&
  ['replicas','updatedReplicas','readyReplicas','availableReplicas'].every(k=>status[k]===spec.replicas);
}

function sidecar(spec,role) {
 const matches=[...(spec.containers??[]),...(spec.initContainers??[])].filter(c=>c.name===`internal-rpc-authority-${role}`);
 requireValue(matches.length===1,'EXACT_AUTHORITY_CONTAINER_REQUIRED');
 return matches[0];
}

function workspaceSource(spec,container) {
 const mounts=(container.volumeMounts??[]).filter(m=>m.mountPath==='/workspace');
 const mount=mounts[0],source=spec.volumes?.find(v=>v.name===mount?.name)?.hostPath;
 requireValue(mounts.length===1&&mount.readOnly===true&&!mount.subPath&&!mount.subPathExpr&&
  source?.type==='Directory'&&source.path,'READONLY_AUTHORITY_SOURCE_REQUIRED');
 return {name:mount.name,path:source.path};
}

// Список может отстать от первого GET либо уже отражать следующую раскатку.
// Оба снимка привязываем к плану до подтверждения исполняемых файлов.
function sidecarSnapshot(target,resources) {
 const deployment=resources.find(item=>item.kind==='Deployment'&&item.metadata.uid===target.uid);
 requireValue(deployment?.metadata.name===target.name&&deployment.metadata.namespace===namespace&&
  fingerprint(deployment.spec)===fingerprint(target.after)&&ready(deployment),changedDuringReadback);
 const pods=workloadPods(deployment,resources);
 requireValue(pods.length===deployment.spec.replicas&&pods.length>0&&pods.every(p=>p.status?.phase==='Running'&&
  p.status.conditions?.some(c=>c.type==='Ready'&&c.status==='True')),'ALL_AUTHORITY_PODS_REQUIRED');
 return {generation:deployment.metadata.generation,pods:pods.map(({metadata,spec,status})=>({
  metadata:{name:metadata.name,uid:metadata.uid,namespace:metadata.namespace},spec,status}))};
}

export function verifySidecarExecutables(targets,capability,io) {
 const observe=()=>{
  const resources=JSON.parse(io.kube('get','deployments,replicasets,pods','-n',namespace,'-o','json')).items;
  return targets.map(target=>sidecarSnapshot(target,resources));
 };
 const before=observe();
 for(const [index,target] of targets.entries()) {
  const {roles,profile}=target.rollback;
  requireValue(roles.length>0&&['image','source'].includes(profile),'CLOSED_AUTHORITY_ROLES_REQUIRED');
  for(const pod of before[index].pods)for(const role of roles) {
   const expected=sidecar(target.after.template.spec,role),actual=sidecar(pod.spec,role);
   requireValue(actual.image===expected.image,'AUTHORITY_IMAGE_MISMATCH');
   requireValue(fingerprint(actual.command)===fingerprint(expected.command)&&
    fingerprint(actual.args??[])===fingerprint(expected.args??[]),'AUTHORITY_COMMAND_MISMATCH');
   if(profile==='source')requireValue(fingerprint(workspaceSource(pod.spec,actual))===
    fingerprint(workspaceSource(target.after.template.spec,expected)),'AUTHORITY_SOURCE_MISMATCH');
   requireValue(readAuthorityExecutable(pod,actual,io)===(profile==='image'?capability.imageBinaries:capability.binaries)[role],
    'AUTHORITY_BINARY_READBACK_MISMATCH');
  }
 }
 requireValue(fingerprint(observe())===fingerprint(before),changedDuringReadback);
}

async function main(args) {
 const command=args.shift(),options={};requireValue(['plan','apply','rollback','observe'].includes(command),'INVALID_COMMAND');
 while(args.length){const key=args.shift();requireValue(['--context','--manifest','--output','--plan','--evidence','--confirm','--status-job','--k3s-sudo'].includes(key)&&!options[key],'INVALID_ARGUMENT');options[key]=key==='--k3s-sudo'?true:args.shift();}
 requireValue(options['--context']&&!/prod/i.test(options['--context']),'EXACT_STAGING_CONTEXT_REQUIRED');
 const kube=(...args)=>execFileSync(options['--k3s-sudo']?'sudo':'kubectl',options['--k3s-sudo']?['-n','k3s','kubectl','--context',options['--context'],...args]:['--context',options['--context'],...args],{encoding:'utf8',stdio:'pipe',timeout:30_000,maxBuffer:16<<20}).trim();
 const get=(kind,name)=>JSON.parse(kube('get',kind,name,'-n',namespace,'-o','json'));
 requireValue(kube('config','current-context')===options['--context'],'CONTEXT_MISMATCH');
 const ns=get('namespace',namespace);requireValue(ns.metadata.labels?.['kodex.dev/environment']==='staging','STAGING_NAMESPACE_REQUIRED');
 if(command==='plan') {
  const manifest=JSON.parse(readFileSync(options['--manifest'],'utf8'));requireValue(manifest.version===1&&manifest.targets?.length>0&&manifest.targets.length<=2&&new Set(manifest.targets.map(t=>t.name)).size===manifest.targets.length,'BOUNDED_SIDECAR_MANIFEST_REQUIRED');
  const targets=manifest.targets.map(target=>planSidecars(get('deployment',target.name),target));
  const capability=JSON.parse(readFileSync(manifest.capability,'utf8'));
  requireValue(capability.version===1&&capability.protocol===2&&/^[a-f0-9]{40}$/.test(capability.revision)&&['issuer','verifier'].every(role=>/^[a-f0-9]{64}$/.test(capability.binaries?.[role])&&/^[a-f0-9]{64}$/.test(capability.imageBinaries?.[role]))&&capability.imageVersion===capability.revision,'EXACT_FRESHNESS_CAPABILITY_REQUIRED');
  for(const target of manifest.targets)if(target.profile==='source')requireValue(target.source.revision===capability.revision,'SOURCE_CAPABILITY_MISMATCH');
  const plan={version:1,capability,intent:randomUUID(),context:options['--context'],namespaceUID:ns.metadata.uid,targets};
  writeFileSync(options['--output'],JSON.stringify(plan,null,2)+'\n',{flag:'wx',mode:0o600});process.stdout.write(`Authority sidecar plan: ${fingerprint(plan)}\n`);return;
 }
 const plan=JSON.parse(readFileSync(options['--plan'],'utf8'));requireValue(plan.version===1&&plan.context===options['--context']&&plan.namespaceUID===ns.metadata.uid&&plan.targets.length>0&&plan.targets.length<=2,'SIDECAR_PLAN_MISMATCH');
 const observe=()=>plan.targets.map(target=>{const current=get('deployment',target.name);requireValue(current.metadata.uid===target.uid,'WORKLOAD_REPLACED');return {name:target.name,spec:fingerprint(current.spec)===fingerprint(target.after)?'AFTER':fingerprint(current.spec)===fingerprint(target.before)?'BEFORE':'DRIFT',ready:ready(current)};});
 if(command==='observe'){
  const result=observe();
  if(result.every(target=>target.ready&&target.spec==='AFTER')) {
    verifySidecarExecutables(plan.targets,plan.capability,{kube,k3sSudo:options['--k3s-sudo']});
  }
  process.stdout.write(JSON.stringify({intent:plan.intent,targets:result})+'\n');return;
 }
 requireValue(options['--confirm']===(command==='rollback'?'ROLLBACK-STAGING-AUTHORITY-SIDECARS':'APPLY-STAGING-AUTHORITY-SIDECARS'),'STAGING_CONFIRMATION_REQUIRED');
 const fd=openSync(options['--evidence'],'wx',0o600);const evidence=record=>{writeSync(fd,JSON.stringify({at:new Date().toISOString(),intent:plan.intent,...record})+'\n');fsyncSync(fd);};
 try {
  for(const target of plan.targets) {
   const policy=validateFreshnessWatch(get('job',options['--status-job']),kube('logs',`job/${options['--status-job']}`,'-n',namespace,'-c','migrate'),Date.now(),plan.capability);
   requireValue(policy===1||command==='apply'&&plan.capability?.protocol===2,'POST_ACTIVATION_REQUIRES_FORWARD_COMPATIBLE_PLAN');
   const current=get('deployment',target.name);
   const patch=command==='rollback'?rollbackSidecars(current,target):[{op:'test',path:'/metadata/uid',value:target.uid},{op:'test',path:'/metadata/resourceVersion',value:target.resourceVersion},{op:'test',path:'/spec',value:target.before},{op:'replace',path:'/spec',value:target.after}];
   if(command==='apply')requireValue(current.metadata.uid===target.uid&&current.metadata.resourceVersion===target.resourceVersion&&fingerprint(current.spec)===fingerprint(target.before),'SIDECAR_PLAN_DRIFT');
   evidence({status:'INTENT',operation:command,target:target.name});
   try{withPrivatePatchFile(patch,path=>kube('patch','deployment',target.name,'-n',namespace,'--type=json','--patch-file',path));}catch{evidence({status:'UNKNOWN',operation:command,target:target.name});}
   const changed=get('deployment',target.name),expected=command==='rollback'?target.before:target.after;
   requireValue(changed.metadata.uid===target.uid&&fingerprint(changed.spec)===fingerprint(expected),'SIDECAR_PATCH_READBACK_FAILED');evidence({status:'APPLIED',target:target.name});
  }
  process.stdout.write(JSON.stringify({intent:plan.intent,status:'APPLIED',targets:observe()})+'\n');
 }finally{closeSync(fd);}
}
if(process.argv[1]&&resolve(process.argv[1])===fileURLToPath(import.meta.url))main(process.argv.slice(2)).catch(error=>{process.stderr.write(`Authority sidecar rollout failed: ${/^[A-Z0-9_]+$/.test(error.message)?error.message:'OPERATION_FAILED'}\n`);process.exitCode=1;});
