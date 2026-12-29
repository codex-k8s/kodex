import {readFileSync,writeFileSync} from 'node:fs';
import {createServer} from 'node:net';
import {join} from 'node:path';
import {parentPort,workerData} from 'node:worker_threads';
import transport from './routine-migration-kubectl.cjs';
import {artifactCatalogPrerequisiteTransport} from './artifact-catalog-prerequisites-synthetic.mjs';

// Только приватный каталог конкретного теста. Каждая команда видит правки
// состояния от предыдущих команд и самого сценария, включая потерю ответа.
const file=join(workerData,'state.json');
const server=createServer({allowHalfOpen:true},client=>{
 let body='';
 client.setEncoding('utf8');
 client.on('data',part=>{body+=part;});
 client.on('end',()=>{
  const state=JSON.parse(readFileSync(file));
  let response;
  try{
   const {args,input}=JSON.parse(body);
   const result=transport.run(state,args,input,(a,b)=>artifactCatalogPrerequisiteTransport(state.artifactPrerequisites,a,b));
   response=result?.lost?'LOST':'OK'+result;
  }catch(error){
   state.diagnostic=String(error.stack).slice(0,4000);
   response='ERROR';
  }
  writeFileSync(file,JSON.stringify(state));
  client.end(response);
 });
});
server.listen(join(workerData,'model'),()=>parentPort.postMessage('READY'));
