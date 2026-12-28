// Только изолированная модель источника и внешних ответов для тестов CLI и мастера.
import {mkdir,writeFile} from 'node:fs/promises';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';
import {telegramPublisherRuntimeObservability} from '../telegram-runtime-observability.mjs';
import {telegramCreateSourceFixture} from './telegram-introduction-synthetic.mjs';
import {fingerprint} from '../scoped-release.mjs';

export const uid=n=>`00000000-0000-4000-8000-${String(n).padStart(12,'0')}`;
export const metadata=name=>({name,namespace:'kodex-system',labels:{'app.kubernetes.io/part-of':'kodex','kodex.dev/environment':'production','kodex.dev/profile':'web-only'}});
export function telegramTarget(pullRegistry){
 const installation={apiVersion:'v1',kind:'ConfigMap',metadata:{...metadata('kodex-installation-profile'),uid:uid(3),labels:{...metadata('').labels,'app.kubernetes.io/managed-by':'kodex-install'}},data:{'source.sha':'a'.repeat(40)}};
 const target={schema:'kodex.telegram-resource-create-target/v2',sourceSHA:'b'.repeat(40),context:'k3d-kodex',clusterUID:uid(1),namespaceUID:uid(2),installationUID:uid(3),installationSHA256:fingerprint(installation.data),publisherUID:uid(4),authorityImage:'registry.local.kodex/kodex/internal-rpc-authority@sha256:'+'c'.repeat(64)};
 if(pullRegistry){
  target.pullRegistry=pullRegistry;
  target.authorityImage='source.synthetic-infra.svc.cluster.local/releases/internal-rpc-authority@sha256:'+'c'.repeat(64);
 }
 const publisher={apiVersion:'apps/v1',kind:'Deployment',metadata:{...metadata('internal-rpc-authority-publisher'),uid:uid(4)},spec:{template:{spec:{containers:[{name:'publisher',image:target.authorityImage}]}}}};
 target.runtimeObservability=telegramPublisherRuntimeObservability(publisher,'ENABLED',pullRegistry);
 const observed={context:target.context,clusterUID:target.clusterUID,namespaceUID:target.namespaceUID,namespace:{kind:'Namespace',metadata:{name:'kodex-system',uid:target.namespaceUID},status:{phase:'Active'}},installation,publisher};
 const resources=telegramCreateSourceFixture();
 return {target,observed,resources};
}

const backend=String.raw`#!${process.execPath}
const fs=require('node:fs'),path=require('node:path'),args=process.argv.slice(2),base=path.join(__dirname,'..');
const producerMetadata=require(${JSON.stringify(fileURLToPath(new URL('./telegram-producer-metadata.cjs',import.meta.url)))});
const statePath=path.join(base,'state.json'),state=JSON.parse(fs.readFileSync(statePath,'utf8'));
const save=()=>fs.writeFileSync(statePath,JSON.stringify(state));
const output=value=>process.stdout.write(JSON.stringify(value)+'\n');
if(path.basename(process.argv[1])==='git'){
 if(args.join(' ')==='rev-parse HEAD'){console.log((state.checkout&&process.cwd()!==state.checkout?'a':'b').repeat(40));process.exit(0);}
 if(args.join(' ')==='rev-parse --show-toplevel'&&process.cwd()===state.checkout){console.log(state.checkout);process.exit(0);}
 if(args.join(' ')==='merge-base --is-ancestor '+'b'.repeat(40)+' HEAD'&&process.cwd()!==state.checkout)process.exit(state.unrelated?1:0);
 if(args.join(' ')==='status --porcelain --untracked-files=normal'){if(state.dirty)console.log(' M changed');process.exit(0);}
 throw Error('unexpected git call');
}
if(args[0]!=='--kubeconfig'||args[1]!==path.join(base,'kubeconfig')||args[2]!=='--context'||args[3]!=='k3d-kodex')throw Error('implicit target');
const command=args.slice(5);
if(command[0]==='kustomize'){
 const expected=state.checkout?path.join(state.checkout,'deploy/k8s/profiles/web-only'):'deploy/k8s/profiles/web-only';
 if(command[1]!==expected)throw Error('foreign source');
 console.log(state.resources.map(r=>JSON.stringify(r)).join('\n---\n'));process.exit(0);
}
if(command[0]==='get'&&command[1]==='namespace'){
 output({apiVersion:'v1',kind:'Namespace',metadata:{name:command[2],uid:command[2]==='kube-system'?state.target.clusterUID:state.target.namespaceUID},status:{phase:'Active'}});process.exit(0);
}
if(command[0]!=='-n'||command[1]!=='kodex-system')throw Error('foreign namespace');
const call=command.slice(2);
if(call[0]==='get'){
 if(call[1]==='deployments,statefulsets,daemonsets,replicasets,replicationcontrollers,jobs,cronjobs,pods'){process.stdout.write(producerMetadata([...Object.values(state.stored),...state.extra],call[1]));process.exit(0);}
 if(call[1]==='configmap'&&call[2]==='kodex-installation-profile'){const value=state.observed.installation;if(state.targetDrift)value.metadata.uid='00000000-0000-4000-8000-000000009999';output(value);process.exit(0);}
 if(call[1]==='deployment'&&call[2]==='internal-rpc-authority-publisher'){output(state.observed.publisher);process.exit(0);}
 const resource=state.stored[call[1]+'/'+call[2]];if(resource)output(resource);else if(!call.includes('--ignore-not-found'))process.exit(1);process.exit(0);
}
if(call[0]==='create'){
 if(!call.includes('--validate=strict'))throw Error('missing strict validation');
 const request=JSON.parse(fs.readFileSync(call[call.indexOf('-f')+1],'utf8')),key=request.kind.toLowerCase()+'/'+request.metadata.name;
 if(state.stored[key])throw Error('duplicate create');
 const value=structuredClone(request);Object.assign(value.metadata,{uid:'00000000-0000-4000-8000-'+String(100+state.effects).padStart(12,'0'),resourceVersion:'1',creationTimestamp:'2026-11-14T00:00:00Z'});
 if(value.kind==='Service')Object.assign(value.spec,{clusterIP:'10.43.1.2',clusterIPs:['10.43.1.2'],ipFamilies:['IPv4'],ipFamilyPolicy:'SingleStack'});
 if(value.kind==='Deployment'){value.metadata.generation=1;value.status={observedGeneration:1,replicas:0};}
 if(!call.includes('--dry-run=server')){state.stored[key]=value;state.effects++;save();if(state.lostACK){process.stderr.write('PRIVATE_PROVIDER_OR_URL_MUST_NOT_ESCAPE');process.exit(1);}}
 output(value);process.exit(0);
}
throw Error('unrecognized operation');
`;

export async function materializeTelegram(directory,mode,pullRegistry,monitoringResources,sourceSHA='b'.repeat(40)){
 const f=telegramTarget(pullRegistry);
 f.target.sourceSHA=sourceSHA;
 if(monitoringResources)f.target.monitoringResources=monitoringResources;
 if(mode==='DISABLED')f.observed.publisher.spec.template.spec.containers[0].env=[{name:'OTEL_SDK_DISABLED',value:'true'}];
 f.target.runtimeObservability=telegramPublisherRuntimeObservability(f.observed.publisher,mode,pullRegistry);
 const bin=join(directory,'bin');await mkdir(bin,{mode:0o700});
 for(const name of ['git','kubectl'])await writeFile(join(bin,name),backend,{mode:0o700});
 const state={target:f.target,observed:f.observed,resources:f.resources,stored:{},extra:[],effects:0};
 const statePath=join(directory,'state.json'),targetPath=join(directory,'target.json'),publicationPath=join(directory,'publication.json'),planPath=join(directory,'plan.json'),evidencePath=join(directory,'evidence.jsonl');
 const save=()=>writeFile(statePath,JSON.stringify(state),{mode:0o600});await save();
 await writeFile(targetPath,JSON.stringify(f.target)+'\n',{mode:0o600});await writeFile(join(directory,'kubeconfig'),'synthetic-not-a-real-credential',{mode:0o600});
 const receipt={schema:'kodex.stable-local-build/v1',component:'interaction-gateway',sourceSHA,contextSHA256:'a'.repeat(64),archiveSHA256:'b'.repeat(64),imageDigest:'sha256:'+'d'.repeat(64),publication:'NOT_RUN',admission:'NOT_RUN',nodePull:'NOT_RUN'};
 const image={component:receipt.component,sourceSHA:receipt.sourceSHA,digest:receipt.imageDigest,tag:'stable-'+receipt.sourceSHA+'-'+'d'.repeat(12)};
 const publicationPlan={schema:'kodex.stable-image-publication/v2',artifactProfile:'built',receipt,image,archiveSHA256:receipt.archiveSHA256,context:f.target.context,clusterUID:f.target.clusterUID,namespaceUID:f.target.namespaceUID};
 const publication={publicationPlan,publicationEvidence:[{schema:'kodex.stable-image-publication-attempt/v1',status:'INTENT',mode:'apply',planSHA256:fingerprint(publicationPlan),component:receipt.component,digest:receipt.imageDigest},{status:'PASS',phase:'REGISTRY_PUBLICATION_ONLY',nodePull:'NOT_RUN'}]};
 await writeFile(publicationPath,JSON.stringify(publication)+'\n',{mode:0o600});
 return {bin,state,save,targetPath,planPath,evidencePath,publicationPath,statePath};
}
