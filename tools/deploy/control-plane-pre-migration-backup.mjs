#!/usr/bin/env node
// Read-only снимок перед локальной forward migration. Не является restore drill
// всей платформы: S3 и другие домены этим инструментом не копируются.
import { spawn, execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { constants } from "node:fs";
import { open, lstat, realpath, mkdtemp, statfs } from "node:fs/promises";
import { join, resolve } from "node:path";
import { withOperatorSnapshot } from "../release/portable-kubernetes-transport.mjs";
import { pathToFileURL } from "node:url";

const ensure=(ok,code)=>{if(!ok)throw Error(code);};
const namespace="kodex-system";
export function sourceDatabasePod(stateful,pods) {
 ensure(stateful?.kind==="StatefulSet" && stateful.metadata?.name==="kodex-postgresql" &&
  stateful.metadata.namespace===namespace && stateful.metadata.uid && !stateful.metadata.deletionTimestamp &&
  stateful.spec?.replicas===1 && stateful.status?.readyReplicas===1,"BACKUP_DATABASE_SCOPE_INVALID");
 const selected=pods.filter(pod=>!pod.metadata.deletionTimestamp && pod.metadata.ownerReferences?.some(owner=>
  owner.controller===true && owner.kind==="StatefulSet" && owner.uid===stateful.metadata.uid));
 ensure(selected.length===1 && selected[0].status?.phase==="Running","BACKUP_DATABASE_POD_INVALID");
 const pod=selected[0],container=pod.status.containerStatuses?.find(item=>item.name==="postgresql");
 ensure(pod.metadata.uid && container?.ready && container.containerID && container.imageID,"BACKUP_DATABASE_NOT_READY");
 return {podName:pod.metadata.name,podUID:pod.metadata.uid,containerID:container.containerID,imageID:container.imageID,restarts:container.restartCount};
}

export function backupOptions(args) {
 const keys=["--context","--kubeconfig","--cluster-uid","--namespace-uid","--output-directory"],options={};
 ensure(args.length===keys.length*2,"BACKUP_ARGUMENT_INVALID");
 for(let i=0;i<args.length;i+=2){ensure(keys.includes(args[i])&&!Object.hasOwn(options,args[i]),"BACKUP_ARGUMENT_INVALID");options[args[i]]=args[i+1];}
 const uid=/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
 ensure(options["--context"]==="k3d-kodex" && uid.test(options["--cluster-uid"]) && uid.test(options["--namespace-uid"]) &&
  typeof options["--kubeconfig"]==="string" && options["--kubeconfig"].startsWith("/") && !/[\r\n\0]/.test(options["--kubeconfig"]),"BACKUP_TARGET_REQUIRED");
 return {context:options["--context"],kubeconfig:options["--kubeconfig"],clusterUID:options["--cluster-uid"],namespaceUID:options["--namespace-uid"],parent:options["--output-directory"]};
}

async function backup({context,kubeconfig,clusterUID,namespaceUID,parent}) {
 ensure(context==="k3d-kodex" && resolve(parent)===parent && await realpath(parent)===parent,"BACKUP_LOCAL_CONTEXT_REQUIRED");
 const stat=await lstat(parent);
 ensure(stat.isDirectory() && stat.uid===process.getuid() && (stat.mode&0o077)===0,"BACKUP_PRIVATE_DIRECTORY_REQUIRED");
 const space=await statfs(parent);
 ensure(space.bavail*space.bsize>=4*1024**3,"BACKUP_INSUFFICIENT_DISK_SPACE");
 const kubeArgs=["--kubeconfig",kubeconfig,"--context",context];
 const kube=(args,maxBuffer=4<<20)=>{try{return execFileSync("kubectl",[...kubeArgs,"--request-timeout=30s","-n",namespace,...args],
  {encoding:"utf8",timeout:35000,maxBuffer,stdio:["ignore","pipe","pipe"]});}catch{throw Error("BACKUP_KUBERNETES_READ_FAILED");}};
 // Полный namespace inventory нужен для проверки owner UID даже при drift labels.
 // Для него действует отдельный bounded бюджет, как у release inventory.
 const pods=()=>JSON.parse(kube(["get","pods","-o","json"],32<<20)).items;
 const verifyTarget=()=>{
  for(const [name,uid] of [["kube-system",clusterUID],[namespace,namespaceUID]]){
   const item=JSON.parse(kube(["get","namespace",name,"-o","json"]));
   ensure(item.kind==="Namespace" && item.metadata?.name===name && item.metadata.uid===uid && !item.metadata.deletionTimestamp,"BACKUP_TARGET_CHANGED");
  }
 };
 verifyTarget();
 const workload=JSON.parse(kube(["get","statefulset","kodex-postgresql","-o","json"]));
 const before=sourceDatabasePod(workload,pods());
 // PGHOST/PGSERVICE и .psqlrc не выбирают источник: только локальный socket
 // канонического PostgreSQL-контейнера, без унаследованного окружения процесса.
 const databaseArgs=["--host=/var/run/postgresql","--port=5432","--username=postgres","--dbname=control_plane","--no-password"];
 const commandArgs=["exec",before.podName,"-c","postgresql","--","env","-i","PATH=/usr/local/bin:/usr/bin:/bin"];
 const databaseIdentity=()=>{
  const value=JSON.parse(kube([...commandArgs,"psql",...databaseArgs,"-X","-A","-t","-v","ON_ERROR_STOP=1","-c",
   "SELECT pg_catalog.json_build_object('systemIdentifier',system_identifier::pg_catalog.text,'databaseOID',oid::pg_catalog.text,'database',pg_catalog.current_database(),'port',pg_catalog.current_setting('port'),'serverAddress',pg_catalog.inet_server_addr(),'serverPort',pg_catalog.inet_server_port()) FROM pg_catalog.pg_control_system(),pg_catalog.pg_database WHERE datname=pg_catalog.current_database()"]));
  ensure(value && typeof value.systemIdentifier==="string" && /^[0-9]{1,20}$/.test(value.systemIdentifier) &&
   typeof value.databaseOID==="string" && /^[0-9]{1,10}$/.test(value.databaseOID) &&
   value.database==="control_plane" && value.port==="5432" && value.serverAddress===null && value.serverPort===null,"BACKUP_DATABASE_IDENTITY_INVALID");
  return value;
 };
 const backendBefore=databaseIdentity();
 const directory=await mkdtemp(join(parent,"cp-pre-migration-"));
 const path=join(directory,"control-plane.dump");
 const file=await open(path,constants.O_WRONLY|constants.O_CREAT|constants.O_EXCL|constants.O_NOFOLLOW,0o600);
 const digest=createHash("sha256");let size=0;
 const child=spawn("kubectl",[...kubeArgs,"--request-timeout=600s","-n",namespace,...commandArgs,
  "pg_dump",...databaseArgs,"--format=custom"],{stdio:["ignore","pipe","pipe"],timeout:600000});
 child.stderr.resume();
 const finished=new Promise(resolve=>{child.once("error",()=>resolve(false));child.once("close",(code,signal)=>resolve(code===0 && !signal));});
 let success=false;
 try{
  for await(const chunk of child.stdout){
   size+=chunk.length;ensure(size<=2*1024**3,"BACKUP_SIZE_BUDGET_EXCEEDED");digest.update(chunk);
   // FileHandle.write может быть частичным даже для обычного файла.
   for(let offset=0;offset<chunk.length;){const result=await file.write(chunk,offset,chunk.length-offset);ensure(result.bytesWritten>0,"BACKUP_WRITE_FAILED");offset+=result.bytesWritten;}
  }
  ensure(await finished,"BACKUP_DUMP_FAILED");await file.sync();success=true;
 }finally{if(!success)child.kill("SIGKILL");await finished;await file.close();}
 verifyTarget();
 const afterWorkload=JSON.parse(kube(["get","statefulset","kodex-postgresql","-o","json"]));
 const after=sourceDatabasePod(afterWorkload,pods());
 ensure(afterWorkload.metadata.uid===workload.metadata.uid && JSON.stringify(before)===JSON.stringify(after),"BACKUP_SOURCE_INSTANCE_CHANGED");
 ensure(JSON.stringify(databaseIdentity())===JSON.stringify(backendBefore),"BACKUP_DATABASE_INSTANCE_CHANGED");
 let toc;
 try{toc=execFileSync("pg_restore",["--list",path],{encoding:"utf8",timeout:30000,maxBuffer:16<<20,stdio:["ignore","pipe","pipe"]});}
 catch{throw Error("BACKUP_ARCHIVE_READBACK_FAILED");}
 ensure(size>5 && /TABLE DATA control_plane runs /.test(toc) && /TABLE DATA control_plane artifact_heads /.test(toc),"BACKUP_REQUIRED_TABLES_ABSENT");
 const evidence={status:"PASS",scope:"control-plane-custom-dump-and-toc-only",restore:"NOT RUN",at:new Date().toISOString(),
  context,clusterUID,namespaceUID,...before,backend:backendBefore,statefulSetUID:workload.metadata.uid,bytes:size,sha256:digest.digest("hex"),path};
 const receipt=await open(join(directory,"receipt.json"),"wx",0o600);
 try{await receipt.writeFile(`${JSON.stringify(evidence)}\n`);await receipt.sync();}finally{await receipt.close();}
 const directoryHandle=await open(directory,constants.O_RDONLY|constants.O_DIRECTORY|constants.O_NOFOLLOW);
 try{await directoryHandle.sync();}finally{await directoryHandle.close();}
 const parentHandle=await open(parent,constants.O_RDONLY|constants.O_DIRECTORY|constants.O_NOFOLLOW);
 try{await parentHandle.sync();}finally{await parentHandle.close();}
 return evidence;
}

if(process.argv[1] && pathToFileURL(process.argv[1]).href===import.meta.url){
 const args=process.argv.slice(2);
 try{
  const target=backupOptions(args);
  // Идентификация, поток pg_dump и повторная сверка работают на одном
  // подключении, даже если исходный файл изменился во время выгрузки.
  const result=await withOperatorSnapshot(target.kubeconfig,target.context,
   kubeconfig=>backup({...target,kubeconfig}));
  process.stdout.write(`${JSON.stringify(result)}\n`);
 }catch(error){process.stderr.write(`Control-plane backup failed: ${/^[A-Z_]+$/.test(error.message)?error.message:"BACKUP_FAILED"}\n`);process.exitCode=1;}
}
