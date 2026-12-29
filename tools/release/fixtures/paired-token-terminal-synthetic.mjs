import assert from 'node:assert/strict';
import {join} from 'node:path';
import {writeFileSync} from 'node:fs';
import {privateJournal} from '../../dev/role-image-acceptance.mjs';
import {fingerprint} from '../scoped-release.mjs';
import {planComponentAPIMaintenance,componentAPIMaintenanceStep} from '../component-api-maintenance.mjs';
import {requireClosedAPIAdmission} from '../component-api-traffic.mjs';
import {pairedTokenReleaseCLI} from '../paired-token-release-cli.mjs';
import {setup,finish} from './paired-token-receiver-synthetic.mjs';
import {pairedTokenReleaseFixtureUID as uid} from './paired-token-release-synthetic.mjs';

// Forward receipt и OPEN создаются штатными state machines. Все Kubernetes/DB
// ports здесь synthetic; это не положительный installed/native proof.
export async function terminalSetup(t,{lostACK=false,recordBinding}={}){
 const s=setup(t,recordBinding);
 if(lostACK){s.state.loseAfter=true;await assert.rejects(s.receiver.advance(),/CAS_UNKNOWN/);await s.receiver.status();}
 await finish(s);
 const f=s.f,d=s.deployments['control-api-gateway'];
 const plan=planComponentAPIMaintenance(d,f.api.closed.plan.target,{...f.observed,resources:f.api.resources},
  s.record.executorSHA,'open',f.api.closed,{...f.api.traffic,service:f.api.service,slices:f.api.slices,pods:f.api.pods});
 const openJournal=privateJournal(join(s.directory,'api-open.jsonl'),{schema:'kodex.component-api-maintenance-evidence/v1',
  planSHA256:fingerprint(plan),maintenanceID:plan.maintenanceID},{createOnly:true});
 componentAPIMaintenanceStep({phase:'apply',plan,journal:openJournal,get:()=>d,resources:()=>f.api.resources,
  gate:()=>requireClosedAPIAdmission(d,f.api.resources,f.api.closed,{...f.api.traffic,
   service:f.api.service,slices:f.api.slices,pods:f.api.pods}),
  patch:(ops,dry)=>{
   if(dry)return;
   for(const op of ops){if(op.path==='/spec'&&op.op==='replace')d.spec=structuredClone(op.value);
    if(op.path==='/metadata/annotations'&&op.op==='add')d.metadata.annotations=structuredClone(op.value);}
   d.metadata.resourceVersion=String(Number(d.metadata.resourceVersion)+1);d.metadata.generation++;
   d.status={observedGeneration:d.metadata.generation,replicas:1,updatedReplicas:1,readyReplicas:1,availableReplicas:1};
   const rs={kind:'ReplicaSet',metadata:{uid:uid(850),ownerReferences:[{kind:'Deployment',uid:d.metadata.uid,controller:true}]}};
   const pod={kind:'Pod',metadata:{uid:uid(851),name:'control-api-gateway-synthetic',namespace:'kodex-system',labels:{'app.kubernetes.io/name':'control-api-gateway'},
    ownerReferences:[{kind:'ReplicaSet',uid:rs.metadata.uid,controller:true}]},spec:structuredClone(d.spec.template.spec),
    status:{phase:'Running',podIPs:[{ip:'192.0.2.15'}],conditions:[{type:'Ready',status:'True'}],containerStatuses:d.spec.template.spec.containers.map(c=>
     ({name:c.name,ready:true,state:{running:{}},imageID:c.image}))}};
   f.api.resources.items.push(rs,pod);
  }});
 f.api.opened={plan,events:openJournal.events};openJournal.close();
 const input={manifest:f.manifest,record:s.record,journal:s.journal};
 const ports={readSource:s.ports.readSource,readOwner:s.ports.readOwner,recheckOwnerEpoch:(_manifest,owner)=>owner,readComponent:s.ports.readComponent,
  readAPI:()=>({...f.api,observed:f.observed,deployment:d})};
 ports.readObservation=async()=>({components:Object.fromEntries(['control-plane','integration-gateway'].map(name=>[name,ports.readComponent(name)])),
  api:await ports.readAPI()});
 ports.readFinalObservation=(_owner,budget)=>ports.readObservation(budget);
 return {...s,input,terminalPorts:ports,openJournal};
}
export async function terminalCLISetup(t){
 let config,files;
 const recordBinding=(f,directory)=>{
  const write=(name,data)=>{const path=join(directory,name);writeFileSync(path,data,{mode:0o600});return path;};
  const json=(name,value)=>write(name,JSON.stringify(value)+'\n');
  const journal=(name,items)=>write(name,items.map(x=>JSON.stringify(x)).join('\n')+'\n');
  const refs={authority:{plan:{},events:[{status:'SYNTHETIC_ONLY'}]},closed:f.api.closed,traffic:f.api.traffic};
  config={schema:'kodex.paired-token-release-input/v1',manifest:f.manifest,source:{path:'/synthetic/source',revision:f.manifest.sourceSHA},
   authority:{planPath:json('authority.json',refs.authority.plan),evidencePath:journal('authority.jsonl',refs.authority.events)},
   admission:{planPath:json('closed.json',refs.closed.plan),evidencePath:journal('closed.jsonl',refs.closed.events),
    trafficPlanPath:json('traffic.json',refs.traffic.plan),trafficEvidencePath:journal('traffic.jsonl',refs.traffic.events)},
   nodes:f.nodeReadback.binding.map(({name,uid})=>({name,uid}))};
  files={input:json('input.json',config),kubeconfig:write('kubeconfig','synthetic fixture only\n'),json,write};
  return {configSHA256:fingerprint(config),referencesSHA256:fingerprint(refs)};
 };
 const s=await terminalSetup(t,{recordBinding}),f=s.f;
 const plan=files.json('pair.json',s.record),openPlan=files.json('open-plan.json',f.api.opened.plan),output=join(s.directory,'terminal.json');
 const observed={context:config.manifest.target.context,clusterUID:config.manifest.target.clusterUID,
  namespaceUID:config.manifest.target.namespaceUID,installation:f.observed.installation};
 const items=[...Object.values(s.resources).flatMap(x=>x.items),...f.api.resources.items].map(original=>{
  const item=structuredClone(original),m=item.metadata;
  m.name=m.name??'fixture-'+m.uid;m.namespace='kodex-system';m.resourceVersion='351';
  for(const owner of m.ownerReferences??[]){owner.name='fixture-'+owner.uid;owner.apiVersion='apps/v1';}
  return item;
 });
 const publisher=structuredClone(s.deployments['control-api-gateway']);
 const publisherName='internal-rpc-authority-publisher',publisherUID=uid(940);
 Object.assign(publisher.metadata,{name:publisherName,uid:publisherUID});
 const publisherTarget=structuredClone(config.manifest.target);
 publisherTarget.resources.push({apiVersion:'apps/v1',kind:'Deployment',name:publisherName,uid:publisherUID});
 const publisherSet={apiVersion:'apps/v1',kind:'ReplicaSet',metadata:{name:'publisher-rs',uid:uid(941),
  namespace:'kodex-system',resourceVersion:'351',ownerReferences:[{apiVersion:'apps/v1',kind:'Deployment',name:publisherName,
   uid:publisherUID,controller:true}]}};
 const publisherPod={apiVersion:'v1',kind:'Pod',metadata:{name:'publisher-pod',uid:uid(942),namespace:'kodex-system',resourceVersion:'351',
  labels:{'app.kubernetes.io/name':publisherName},ownerReferences:[{apiVersion:'apps/v1',kind:'ReplicaSet',name:'publisher-rs',
   uid:publisherSet.metadata.uid,controller:true}]},spec:structuredClone(publisher.spec.template.spec),
  status:{phase:'Running',conditions:[{type:'Ready',status:'True'}],containerStatuses:publisher.spec.template.spec.containers.map(c=>
   ({name:c.name,ready:true,state:{running:{}},imageID:c.image}))}};
 items.push(publisherSet,publisherPod);
 const trace=[],budgets=[];
 function traceRead(name,budget){
  assert.ok(Number.isFinite(budget.deadline));budgets.push(budget.deadline);trace.push(name);
 }
 const client={
  readDeploymentBoundary:(name,budget)=>{traceRead(name,budget);return {observed,deployment:structuredClone(s.deployments[name])};},
  readAuthorityPublisherBoundary:budget=>{traceRead('publisher',budget);return {observed,deployment:structuredClone(publisher)};},
  readControlAPIServiceBoundary:budget=>{traceRead('service',budget);return {observed,service:structuredClone(f.api.service),
   slices:{apiVersion:'discovery.k8s.io/v1',kind:'EndpointSliceList',metadata:{resourceVersion:String(trace.length)},items:[]}};},
  readIsolationPods:(nonce,budget)=>{traceRead('isolated-pods',budget);
   assert.equal(nonce,f.api.traffic.plan.afterSpec.selector['kodex.dev/component-traffic-isolation']);
   return {apiVersion:'v1',kind:'PodList',metadata:{resourceVersion:'372'},items:[]};},
  readMetadata:(kind,budget)=>{traceRead(kind,budget);return {apiVersion:'meta.k8s.io/v1',kind:'PartialObjectMetadataList',
   metadata:{resourceVersion:'373'},items:items.filter(x=>x.kind===kind).map(({metadata})=>({apiVersion:'meta.k8s.io/v1',kind:'PartialObjectMetadata',metadata}))};},
  readObject:(kind,name,budget)=>{traceRead('full-'+kind,budget);return items.find(x=>x.kind===kind&&x.metadata.name===name);},
 };
 const io={createReadClient:(context,kubeconfig)=>{assert.equal(context,'k3d-fixture');assert.equal(kubeconfig,files.kubeconfig);return client;},
  inspectSource:path=>({revision:path===config.source.path?s.f.manifest.sourceSHA:s.record.executorSHA}),
  readOwner:manifest=>{trace.push('owner');return s.terminalPorts.readOwner(manifest);},
  publisherPin:()=>({target:publisherTarget,deploymentSHA256:fingerprint(publisher)}),
  recheckOwnerEpoch:(_manifest,owner)=>{trace.push('epoch');return owner;}};
 const run=()=>pairedTokenReleaseCLI(['terminal-status','--input',files.input,'--plan',plan,'--output',output,'--kubeconfig',files.kubeconfig,
  '--effect-journal',s.path,'--open-plan',openPlan,'--open-evidence',join(s.directory,'api-open.jsonl')],io);
 return {...s,config,run,output,client,trace,budgets,io,plan,publisherPod};
}
