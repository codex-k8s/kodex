// Общая изолированная установка для проверок командной строки и мастера.
// Наблюдаемые данные синтетические. Проверки планов и журналов штатные.
import assert from 'node:assert/strict';
import {writeFileSync} from 'node:fs';
import {join} from 'node:path';
import {readPairedTokenReleaseOwner} from '../paired-token-release-plan.mjs';
import {pairedTokenReleaseFixtureSource as source,pairedTokenReleaseFixtureDigest as digest}
  from './paired-token-release-synthetic.mjs';

export function pairedTokenInput(f,directory){
 const json=(name,value)=>{const p=join(directory,name);writeFileSync(p,JSON.stringify(value)+'\n',{mode:0o600});return p;};
 const journal=(name,events)=>{const p=join(directory,name);writeFileSync(p,events.map(e=>JSON.stringify(e)+'\n').join(''),{mode:0o600});return p;};
 const config={schema:'kodex.paired-token-release-input/v1',manifest:f.manifest,source:{path:'/synthetic/source',revision:source},
  authority:{planPath:json('authority-plan.json',{}),evidencePath:journal('authority.jsonl',[{status:'SYNTHETIC_PORT_FIXTURE_ONLY'}])},
  admission:{planPath:json('closed.json',f.api.closed.plan),evidencePath:journal('closed.jsonl',f.api.closed.events),
   trafficPlanPath:json('traffic.json',f.api.traffic.plan),trafficEvidencePath:journal('traffic.jsonl',f.api.traffic.events)},
  nodes:f.nodeReadback.binding};
 const input=json('input.json',config);
 return {input,config,json};
}

export function pairedTokenPorts(f,config,kubeconfig){
 const trace=[],io={
  inspectSource:path=>{trace.push({operation:'source',path});return {revision:path===config.source.path?source:'e'.repeat(40)};},
  requireAncestor:(_source,before,after)=>{trace.push({operation:'ancestor',before,after});assert.equal(after,source);},
  sourceArchiveHash:async(revision,path)=>{assert.equal(revision,source);assert.equal(path,config.source.path);return digest;},
  readServing:(_kube,name)=>{trace.push({operation:'serving',name});return structuredClone(name==='control-api-gateway'?f.api.resources:f.observed.serving[name]);},
  readOwner:manifest=>{trace.push({operation:'owner'});return readPairedTokenReleaseOwner(manifest,f.ports);},
  readNodes:async options=>{trace.push({operation:'node',mode:options.mode});assert.equal(options.mode,'readback');
   assert.equal(options.kubeconfig,kubeconfig);assert.deepEqual(options.images,f.nodeReadback.images.map(i=>i.imageRef));
   return structuredClone(f.nodeReadback);},
  kube:args=>{
   trace.push({operation:'kube',args});assert.ok(args.includes('get'));assert.ok(!args.some(v=>['create','patch','replace','delete','apply','exec'].includes(v)));
   const i=args.indexOf('get'),kind=args[i+1],name=args[i+2];
   if(kind==='namespace')return JSON.stringify({metadata:{uid:name==='kube-system'?config.manifest.target.clusterUID:config.manifest.target.namespaceUID}});
   if(kind==='nodes')return JSON.stringify({items:f.observed.nodes});
   if(kind==='configmap')return JSON.stringify(f.observed.installation);
   if(kind==='deployment')return JSON.stringify(f.observed.deployments.find(d=>d.metadata.name===name));
   if(kind==='service')return JSON.stringify(f.api.service);
   if(kind==='endpointslices')return JSON.stringify(f.api.slices);
   if(kind==='pods')return JSON.stringify(f.api.pods);
   throw Error('UNEXPECTED_SYNTHETIC_READ');
  },
 };
 return {trace,io};
}
