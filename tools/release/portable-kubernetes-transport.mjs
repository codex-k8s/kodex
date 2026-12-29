// Закреплённое в плане имя не должно повторно открываться для сетевых
// вызовов. Мастер передаёт свой частный снимок и хеш из подтверждения.
// Обычный CLI по-прежнему использует только явный --kubeconfig.
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {closeSync,constants,fchmodSync,fstatSync,lstatSync,mkdtempSync,openSync,readSync,realpathSync,
 rmdirSync,unlinkSync,writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {dirname} from 'node:path';

const rejected='PORTABLE_KUBERNETES_CONNECTION_REJECTED';
const requireValue=ok=>{if(!ok)throw Error(rejected);};
const limit=8<<20;
const nonempty=value=>typeof value==='string'&&value.length>0;

// Только статические данные после kubectl config view --minify --flatten.
// Не передаём наружу ни сырой вывод, ни текст ошибок JSON и URL.
export function validatePortableKubeconfig(raw,context){
 try{
  requireValue(Buffer.isBuffer(raw)&&raw.length>0&&raw.length<=limit);
  const config=JSON.parse(raw),entry=config.contexts[0],cluster=config.clusters[0],identity=config.users[0];
  const server=new URL(cluster.cluster.server),auth=identity.user;
  requireValue(nonempty(context)&&config['current-context']===context&&config.contexts.length===1&&entry.name===context&&
   config.clusters.length===1&&nonempty(cluster.name)&&entry.context.cluster===cluster.name&&
   config.users.length===1&&nonempty(identity.name)&&entry.context.user===identity.name&&
   server.protocol==='https:'&&server.hostname&&!server.username&&!server.password&&!cluster.cluster['insecure-skip-tls-verify']&&
   !Object.hasOwn(cluster.cluster,'proxy-url')&&!Object.hasOwn(cluster.cluster,'certificate-authority')&&
   Object.keys(auth).every(k=>['client-certificate-data','client-key-data','token'].includes(k)&&nonempty(auth[k]))&&
   (nonempty(auth.token)||(nonempty(auth['client-certificate-data'])&&nonempty(auth['client-key-data']))));
 }catch{throw Error(rejected);}
}

function checkPrivateFile(path,consume){
 const fd=openSync(path,constants.O_RDONLY|constants.O_NOFOLLOW|constants.O_NONBLOCK);
 try{
  const file=fstatSync(fd);
  requireValue(file.isFile()&&file.nlink===1&&file.uid===process.getuid()&&!(file.mode&0o077)&&file.size>0&&file.size<=limit);
  if(!consume)return file;
  requireValue((file.mode&0o7777)===0o600);
  const raw=Buffer.alloc(file.size+1);
  try{
   requireValue(readSync(fd,raw,0,raw.length,0)===file.size);
   consume(raw.subarray(0,file.size));
  }finally{raw.fill(0);}
 }finally{closeSync(fd);}
}

function localView(original,context){
 return execFileSync('kubectl',['--kubeconfig',original,'--context',context,'--request-timeout=12s',
  'config','view','--minify','--flatten','--raw','-o','json'],
  {timeout:16000,killSignal:'SIGKILL',maxBuffer:limit,stdio:['ignore','pipe','ignore']});
}

// Служба systemd использует один снимок на проход. Удаляем имя
// до записи данных. Дескриптор Linux живёт до завершения операции или процесса.
export async function withOperatorSnapshot(original,context,operation){
 let fd;
 try{
  try{
   requireValue(realpathSync(original)===original);
   const before=checkPrivateFile(original);
   const raw=localView(original,context);
   try{
    const after=checkPrivateFile(original);
    requireValue(after.dev===before.dev&&after.ino===before.ino&&after.ctimeMs===before.ctimeMs);
    validatePortableKubeconfig(raw,context);
    const dir=mkdtempSync(tmpdir()+'/kodex-api-'),path=dir+'/config';
    try{
     fd=openSync(path,'wx+',0o600);
     unlinkSync(path);
    }finally{rmdirSync(dir);}
    writeFileSync(fd,raw);
    fchmodSync(fd,0o400);
   }finally{raw.fill(0);}
  }catch{throw Error(rejected);}
  return await operation(`/proc/${process.pid}/fd/${fd}`);
 }finally{if(fd!==undefined)closeSync(fd);}
}

export function portableKubeconfig(original,context){
 const expected=process.env.KODEX_PORTABLE_CONNECTION_SHA256;
 if(expected===undefined)return original;
 try{
  const path=process.env.KUBECONFIG;
  requireValue(/^[0-9a-f]{64}$/.test(expected)&&path!==original&&realpathSync(path)===path&&realpathSync(original)===original);
  const directory=lstatSync(dirname(path));
  requireValue(directory.isDirectory()&&directory.uid===process.getuid()&&(directory.mode&0o7777)===0o700);
  checkPrivateFile(original);
  checkPrivateFile(path,raw=>{
   requireValue(createHash('sha256').update(raw).digest('hex')===expected);
   validatePortableKubeconfig(raw,context);
   // Единственное обращение kubectl к исходной привязке локальное. Проверяем
   // также содержимое внешних файлов сертификатов после раскрытия ссылок.
   const actual=localView(original,context);
   try{requireValue(actual.equals(raw));}finally{actual.fill(0);}
  });
  return path;
 }catch{throw Error(rejected);}
}

// Историческая ревизия inspect может ещё не знать о снимках. Передаём ей
// только закрытый файл. Имя из плана не заменяем и не передаём отдельным
// аргументом. Новая ревизия сверит хеш имени со своим исходным планом.
const bindingDigest=path=>createHash('sha256').update(path).digest('hex');
export const unsupportedInspection='PORTABLE_INSPECTOR_KUBECONFIG_BINDING_UNSUPPORTED';

export function portableInspection(args,env,plan){
 const expected=process.env.KODEX_PORTABLE_CONNECTION_SHA256;
 if(expected===undefined)return {args,env};
 const index=args.indexOf('--kubeconfig'),context=args.indexOf('--context');
 requireValue(args[1]==='inspect'&&index>1&&context>1);
 const original=args[index+1],snapshot=portableKubeconfig(original,args[context+1]);
 const child=[...args],variables={...env,KUBECONFIG:snapshot};
 child[index+1]=snapshot;
 delete variables.KODEX_PORTABLE_CONNECTION_SHA256;
 delete variables.KODEX_PORTABLE_INSPECTION_SHA256;
 if(plan.kubeconfig!==undefined){
  requireValue(plan.kubeconfig===original);
  variables.KODEX_PORTABLE_CONNECTION_SHA256=expected;
  variables.KODEX_PORTABLE_INSPECTION_SHA256=bindingDigest(original);
 }
 return {args:child,env:variables};
}

export function inspectionOrigin(phase,options,readPlan){
 const digest=process.env.KODEX_PORTABLE_INSPECTION_SHA256;
 if(digest===undefined)return options['--kubeconfig'];
 requireValue(phase==='inspect'&&process.env.KODEX_PORTABLE_CONNECTION_SHA256&&
  options['--kubeconfig']===process.env.KUBECONFIG);
 const original=readPlan(options['--plan']).kubeconfig;
 requireValue(nonempty(original)&&bindingDigest(original)===digest);
 return original;
}

// Никакой диагностики дочерней программы наружу. Различаем только
// подтверждённый отказ старого исполнителя по имени файла подключения.
export function checkInspectionError(error,env){
 if(!env.KODEX_PORTABLE_INSPECTION_SHA256||error?.status!==1)return;
 let response;
 try{response=JSON.parse(String(error.stderr));}catch{return;}
 if(response?.status==='FAIL'&&response.code==='MIGRATION_KUBECONFIG_CHANGED')throw Error(unsupportedInspection);
}
