// Общая модель источника, публикации и CRI для сравнений мастера и командной строки.
import {telegramIntroductionFixture} from './telegram-introduction-synthetic.mjs';
import {createHash} from 'node:crypto';
import {mkdirSync,writeFileSync,readFileSync} from 'node:fs';
import {join} from 'node:path';
import {fingerprint} from '../stable-inventory.mjs';
import {componentMigrationConfiguration} from '../portable-component-migration.mjs';
import {validateStableReceipt} from '../stable-image-publication.mjs';
const sha=x=>createHash('sha256').update(x).digest('hex'),revision='a'.repeat(40),uid=n=>`10000000-0000-4000-8000-${String(n).padStart(12,'0')}`;
export function fixture(profile='github-repository-scope'){
  const cfg=componentMigrationConfiguration(profile),baseHeads={'control-plane':20261112000100,'internal-rpc-authority':profile.startsWith('personal-integrations')?20261115000200:2,'email-bridge':3};
  const config={schema:'kodex.component-publication-config/v1',profile,sourceSHA:revision,sourceCheckout:'/private/source',context:'k3d-fixture',
    clusterUID:uid(1),namespaceUID:uid(2),baseSourceSHA:'b'.repeat(40),baseReleaseLockSHA256:'c'.repeat(64),baseReleaseLock:'/private/base.json',
    baseSchemaHeads:baseHeads,schemaHeadsBefore:{...baseHeads,'control-plane':cfg.before},schemaHeadsAfter:{...baseHeads,'control-plane':cfg.after},
    nodes:[{name:'k3d-fixture-agent-0',uid:uid(3)}],components:cfg.components.map(name=>({name,
      expectedImageRef:`registry.local.kodex/kodex/${name}@sha256:${'f'.repeat(64)}`,anchor:cfg.sources[name]+'internal/synthetic.go',
      buildReceipt:`/private/${name}/build.json`,publicationPlan:`/private/${name}/plan.json`,publicationEvidence:`/private/${name}/journal.jsonl`}))};
  if(cfg.introduced){const component=config.components.find(c=>c.name===cfg.introduced);component.expectedImageRef=`registry.local.kodex/kodex/${component.name}@sha256:${'e'.repeat(64)}`;
   config.introducedReceiver=telegramIntroductionFixture({sourceSHA:revision,imageRef:component.expectedImageRef});}
  const evidence=component=>{
    const receipt={schema:'kodex.stable-local-build/v1',component:component.name,sourceSHA:revision,contextSHA256:sha('synthetic archive'),
      archiveSHA256:'d'.repeat(64),imageDigest:'sha256:'+'e'.repeat(64),dockerfile:cfg.sources[component.name]+'Dockerfile',target:'',
      admission:'NOT_RUN',publication:'NOT_RUN',nodePull:'NOT_RUN'};
    const plan={schema:'kodex.stable-image-publication/v2',artifactProfile:'built',context:config.context,clusterUID:config.clusterUID,
      namespaceUID:config.namespaceUID,source:revision,receipt,image:validateStableReceipt(receipt),archiveSHA256:receipt.archiveSHA256};
    return {publicationPlan:plan,publicationEvidence:[{schema:'kodex.stable-image-publication-attempt/v1',status:'INTENT',mode:'apply',
      planSHA256:fingerprint(plan),component:component.name,digest:plan.image.digest},{status:'PASS',phase:'REGISTRY_PUBLICATION_ONLY',nodePull:'NOT_RUN'}]};
  };
  return {config,evidence};
}

const mock=`#!${process.execPath}
const fs=require('node:fs'),path=require('node:path'),base=path.join(__dirname,'..'),a=process.argv.slice(2),program=path.basename(process.argv[1]);
const p=path.join(base,'state.json'),s=JSON.parse(fs.readFileSync(p)),c=JSON.parse(fs.readFileSync(path.join(base,'config.json')));
fs.appendFileSync(path.join(base,'trace'),JSON.stringify({program,args:a,cwd:process.cwd()})+'\\n');
const save=()=>fs.writeFileSync(p,JSON.stringify(s));
if(program==='git'){
 if(a[0]==='rev-parse')console.log(s.sourceDrift?'f'.repeat(40):c.sourceSHA);
 else if(a[0]==='status'){if(s.dirty)console.log(' M synthetic');}
 else if(a[0]==='archive')process.stdout.write('synthetic archive');
 else if(a[0]==='show')process.stdout.write('FROM scratch\\n');
 else if(a[0]==='diff'){
  if(a.includes('--name-only'))process.stdout.write((s.manifests?.[a.at(-1)]??[a.at(-1)+'internal/synthetic.go']).join('\\0')+'\\0');
  else process.stdout.write('synthetic binary diff');
 }else if(!['merge-base','cat-file'].includes(a[0]))process.exit(2);
}else if(program==='kubectl'){
 if(a[a.indexOf('--context')+1]!==c.context||a[a.indexOf('--kubeconfig')+1]!==path.join(base,'explicit kubeconfig'))process.exit(3);
 const i=a.indexOf('get');
 if(a[i+1]==='namespace')console.log(JSON.stringify({metadata:{uid:a[i+2]==='kube-system'?c.clusterUID:c.namespaceUID}}));
 else if(a[i+1]==='nodes')console.log(JSON.stringify({items:c.nodes.map(n=>({metadata:{name:n.name,uid:s.nodeDrift?'foreign':n.uid},
  status:{conditions:[{type:'Ready',status:'True'},{type:'DiskPressure',status:s.diskPressure?'True':'False'}]}}))}));else process.exit(4);
}else if(program==='docker'){
 if(a[0]==='inspect')console.log(JSON.stringify([{Name:'/k3d-fixture-agent-0',Image:'sha256:'+'1'.repeat(64),Id:'2'.repeat(64),
  State:{Running:true},Config:{Cmd:[],Entrypoint:[],Env:[],Labels:{'k3d.cluster':s.foreignNode?'other':'fixture','k3d.role':'agent'}}}]));
 else if(a[0]==='exec'){
  if(a[1]!=='2'.repeat(64)||a[2]!=='crictl'||a[4]!=='unix:///run/k3s/containerd/containerd.sock'||a[6]!==a[4])process.exit(5);
  const image=a.at(-1);
  if(a[7]==='pull'){s.pulls++;s.images.push(image);save();if(s.lost&&s.pulls===c.components.length)process.exit(9);}
  else if(a[7]==='inspecti'){
   if(!s.images.includes(image))process.exit(6);
   console.log(JSON.stringify({status:{id:'sha256:'+'3'.repeat(64),repoDigests:[s.wrongDigest?'foreign@sha256:'+'4'.repeat(64):image]}}));
  }else process.exit(7);
 }else process.exit(8);
}else process.exit(10);
`;
export function materializePublication(directory,profile){
  const f=fixture(profile);
  mkdirSync(join(directory,'bin'));mkdirSync(join(directory,'source'));
  for(const name of ['git','docker','kubectl'])writeFileSync(join(directory,'bin',name),mock,{mode:0o700});
  const store=(path,value,lines=false)=>writeFileSync(path,lines?value.map(v=>JSON.stringify(v)+'\n').join(''):JSON.stringify(value,null,2)+'\n',{mode:0o600});
  f.config.sourceCheckout=join(directory,'source');f.config.baseReleaseLock=join(directory,'base.json');
  store(f.config.baseReleaseLock,{source_sha:f.config.baseSourceSHA});f.config.baseReleaseLockSHA256=sha(readFileSync(f.config.baseReleaseLock));
  for(const component of f.config.components){
    for(const [field,suffix] of [['buildReceipt','build.json'],['publicationPlan','plan.json'],['publicationEvidence','journal.jsonl']])
      component[field]=join(directory,component.name+'-'+suffix);
    const e=f.evidence(component);store(component.buildReceipt,e.publicationPlan.receipt);store(component.publicationPlan,e.publicationPlan);
    store(component.publicationEvidence,e.publicationEvidence,true);
  }
  store(join(directory,'config.json'),f.config);store(join(directory,'state.json'),{pulls:0,images:[]});
  const state=()=>JSON.parse(readFileSync(join(directory,'state.json'))),change=patch=>store(join(directory,'state.json'),{...state(),...patch});
  return {config:f.config,state,change,store};
}
