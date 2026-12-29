import test from "node:test";
import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { existsSync, lstatSync, readFileSync } from "node:fs";
import { dirname } from "node:path";
import { applyDefaultRunner, inspectDefaultRunner, planDefaultRunner as createDefaultRunnerPlan, requirePublishedNodeReadback, requireRuntimeBinding, verifyContractWindow } from "./default-runner-transition.mjs";
import { contractAnnotation, policyDigest } from "./runner-policy-model.mjs";
import { fingerprint } from "./scoped-release.mjs";
function publicPolicy(host="pull.kodex.works",digest=`sha256:${"b".repeat(64)}`){return{apiVersion:"v1",kind:"ConfigMap",metadata:{name:"policy-next",namespace:"kodex-system",labels:{"app.kubernetes.io/part-of":"kodex","kodex.dev/owner-intent":"true"}},immutable:true,data:{pullRegistryHost:host,promotedPullRepository:`${host}/kodex/roles`,pullCredentialGeneration:"1",trustedRoleBaseDigest:digest,nodeReadbackImage:`${host}/kodex/agent-runner@${digest}`}};}
const planDefaultRunner=(values,reference,id,policy=publicPolicy())=>createDefaultRunnerPlan(values,reference,id,policy);

const oldRef=`pull.kodex.works/kodex/agent-runner@sha256:${"a".repeat(64)}`,nextRef=`pull.kodex.works/kodex/agent-runner@sha256:${"b".repeat(64)}`;
function deployment(name){const key=name==="control-plane"?"CONTROL_PLANE_DEFAULT_ROLE_IMAGE_REFERENCE":"RUNTIME_CONTROLLER_DEFAULT_ROLE_IMAGE_REFERENCE",env=[{name:key,value:oldRef}];if(name==="control-plane")env.push({name:"CONTROL_PLANE_TRUSTED_ROLE_BASE_DIGEST",value:`sha256:${"b".repeat(64)}`});return{apiVersion:"apps/v1",kind:"Deployment",metadata:{name,namespace:"kodex-system",uid:name==="control-plane"?"11111111-1111-4111-8111-111111111111":"22222222-2222-4222-8222-222222222222",resourceVersion:"1",generation:1,labels:{"app.kubernetes.io/part-of":"kodex","kodex.dev/local-profile":"hot-reload"}},spec:{replicas:2,strategy:{type:"RollingUpdate",rollingUpdate:{maxUnavailable:0,maxSurge:1}},template:{metadata:{annotations:{kept:"yes"}},spec:{containers:[{name,env},{name:"sidecar",env:[{name:"SECRET",valueFrom:{secretKeyRef:{name:"kept",key:"value"}}}]}]}}},status:{observedGeneration:1,availableReplicas:2,updatedReplicas:2,replicas:2}};}

test("план меняет только default runner двух приложений и сохраняет sidecar",()=>{const values=[deployment("control-plane"),deployment("runtime-controller")],before=structuredClone(values),plan=planDefaultRunner(values,nextRef,"33333333-3333-4333-8333-333333333333");assert.deepEqual(values,before);assert.deepEqual(plan.operations.map(x=>x.name),["runtime-controller","control-plane"]);for(const operation of plan.operations){const spec=operation.patch.at(-1).value;assert.equal(spec.template.spec.containers.find(x=>x.name===operation.name).env.find(x=>x.name===operation.key).value,nextRef);assert.deepEqual(spec.template.spec.containers.find(x=>x.name==="sidecar"),before.find(x=>x.metadata.name===operation.name).spec.template.spec.containers[1]);if(operation.name==="control-plane"){assert.equal(operation.stabilizedAfter.template.metadata.annotations["kodex.dev/default-runner-transition-stabilized"],plan.id);assert.notEqual(operation.stabilizedAfterSpecSHA256,operation.afterSpecSHA256);}else{assert.equal(operation.stabilizedAfter,undefined);}}});

test("план закрыто отклоняет чужой профиль, разные predecessor и недоверенный digest",()=>{for(const mutate of [v=>delete v[0].metadata.labels["kodex.dev/local-profile"],v=>v[0].status.availableReplicas=1,v=>v[1].spec.template.spec.containers[0].env[0].value=nextRef,v=>v[0].spec.template.spec.containers[0].env.find(x=>x.name==="CONTROL_PLANE_TRUSTED_ROLE_BASE_DIGEST").value=`sha256:${"c".repeat(64)}`]){const values=[deployment("control-plane"),deployment("runtime-controller")];mutate(values);assert.throws(()=>planDefaultRunner(values,nextRef,"33333333-3333-4333-8333-333333333333"));}});

test("переход требует опубликованный exact node readback runner",()=>{const policy=publicPolicy();assert.doesNotThrow(()=>requirePublishedNodeReadback(policy,nextRef));policy.data.nodeReadbackImage=oldRef;assert.throws(()=>requirePublishedNodeReadback(policy,nextRef),/NOT_PUBLISHED/);});

test("подтверждение уже согласованного default без записи требует закрытого окна и точных потребителей", () => {
  const policy = publicPolicy(), contract = "c".repeat(64);
  policy.data.policyRevision = "26";
  policy.data.roleRuntimeContractSHA256 = contract;
  policy.data.roleRuntimeContractRevision = "5";
  policy.data.policySHA256 = policyDigest(policy.data);
  policy.metadata.annotations = {[contractAnnotation]:contract};
  const names = ["control-plane", "role-image-builder", "runtime-controller"];
  const values = names.map(name => {
    const value = deployment(name);
    value.status.readyReplicas = 2;
    const app = value.spec.template.spec.containers[0];
    if (name !== "runtime-controller") {
      value.spec.template.metadata.annotations["kodex.dev/runtime-admission-policy-sha256"] = policy.data.policySHA256;
      value.spec.template.spec.volumes = [{name:"role-environments",configMap:{name:"catalog"}}];
    }
    if (name === "control-plane") {
      app.env.push({name:"CONTROL_PLANE_IMAGE_POLICY_REVISION",value:"26"},
        {name:"CONTROL_PLANE_IMAGE_POLICY_SHA256",value:policy.data.policySHA256});
    } else if (name === "role-image-builder") {
      value.spec.template.metadata.annotations["kodex.dev/trusted-role-base-digest"] = policy.data.trustedRoleBaseDigest;
    }
    if (name === "role-image-builder") app.env = [];
    else app.env[0].value = nextRef;
    const prefix = name.toUpperCase().replaceAll("-", "_") + "_ROLE_RUNTIME_CONTRACT_";
    app.env.push({name:prefix+"REVISION",value:"5"},{name:prefix+"SHA256",value:contract});
    return value;
  });
  const bundle = {previous:{publications:{},roleRuntimeContractSHA256:"d".repeat(64),nodeReadbackImage:oldRef,
    roleRuntimeContractSources:values.map(item => ({name:item.metadata.name,uid:item.metadata.uid}))},
    resources:[policy,null,{metadata:{name:"catalog"}}]};
  const gateway = deployment("control-api-gateway");
  gateway.spec.replicas = gateway.status.replicas = 0;
  gateway.metadata.annotations = {"kodex.dev/runner-policy-maintenance":JSON.stringify({bundleSHA256:fingerprint(bundle),replicas:1})};
  const get = (_,name) => values.find(item => item.metadata.name === name);
  const verify = () => verifyContractWindow(bundle, policy, gateway, get);
  const plan = (hash, aligned=true) => createDefaultRunnerPlan([values[0],values[2]],nextRef,undefined,
    policy,undefined,[],aligned,hash);
  const hash = verify(), result = plan(hash);
  assert.equal(result.kind, "DEFAULT_RUNNER_CONTRACT_READBACK");
  assert.equal(result.contractWindow,fingerprint(bundle));
  assert.equal(result.operations.length,2);
  for (const operation of result.operations) {
    assert.equal(operation.changed,false);
    assert.deepEqual(operation.patch,[]);
    assert.equal(operation.beforeSpecSHA256,operation.afterSpecSHA256);
  }
  assert.throws(()=>plan(),/EXACT_DEFAULT_CONTRACT_PAIR_REQUIRED/);
  assert.throws(()=>plan(hash,false),/EXACT_DEFAULT_CONTRACT_PAIR_REQUIRED/);
  for (const value of values) {
    const env = value.spec.template.spec.containers[0].env;
    env.at(-1).value = "d".repeat(64);
    assert.throws(verify,/RUNNER_CONTRACT_ENV_DRIFT/);
    env.at(-1).value = contract;
    if (value.metadata.name !== "role-image-builder") {
      env[0].value = oldRef;
      assert.throws(verify,/RUNNER_DEFAULT_CONTRACT_MISMATCH/);
      assert.throws(()=>plan(hash),/EXACT_DEFAULT_CONTRACT_PAIR_REQUIRED/);
      env[0].value = nextRef;
    }
  }
  values[0].spec.template.spec.volumes[0].configMap.name = "old";
  assert.throws(verify,/RUNNER_POLICY_CONSUMER_DRIFT/);
  values[0].spec.template.spec.volumes[0].configMap.name = "catalog";
  gateway.spec.replicas = 1;
  assert.throws(verify,/DEFAULT_CONTRACT_WINDOW_REQUIRED/);
});

test("переход требует заранее переключённый закрытый runtime binding",()=>{const policy=publicPolicy(),binding={apiVersion:"admissionregistration.k8s.io/v1",kind:"ValidatingAdmissionPolicyBinding",metadata:{name:"runtime-role-pod-exact-secret-projection"},spec:{policyName:"runtime-role-pod-exact-secret-projection",validationActions:["Deny"],paramRef:{name:"policy-next",namespace:"kodex-system",parameterNotFoundAction:"Deny"}}};assert.doesNotThrow(()=>requireRuntimeBinding(policy,binding,nextRef));binding.spec.paramRef.name="policy-old";assert.throws(()=>requireRuntimeBinding(policy,binding,nextRef),/NOT_TRANSITIONED/);});

test("обе службы и стабилизация получают спецификацию через закрытый файл даже при потере ответа", () => {
  for (const lost of [false, true]) {
    const values = [deployment("control-plane"), deployment("runtime-controller")];
    const plan = planDefaultRunner(values, nextRef, "33333333-3333-4333-8333-333333333333");
    const get = name => values.find(item => item.metadata.name === name);
    const calls = [], events = [];
    const kube = args => {
      if (args[2] === "rollout") return;
      const path = args.at(-1), target = get(args[4]);
      const operations = JSON.parse(readFileSync(path));
      calls.push({args, path, operations, file:lstatSync(path), directory:lstatSync(dirname(path))});
      target.metadata.resourceVersion = String(Number(target.metadata.resourceVersion) + 1);
      target.spec = operations.at(-1).value;
      if (lost && calls.length === 3) throw new Error("private-kubectl-diagnostic");
    };
    const run = () => applyDefaultRunner(plan, kube, get, event => events.push(event));
    if (lost) assert.throws(run, {message:"DEFAULT_RUNNER_TRANSITION_FAILED"});
    else run();
    assert.equal(events.at(-1).status, lost ? "UNKNOWN" : "PASS");
    assert.doesNotMatch(JSON.stringify(events), /private-kubectl-diagnostic|secretKeyRef/);
    assert.equal(calls.length, 3);
    for (const [index, call] of calls.entries()) {
      const operation = plan.operations[Math.min(index, 1)];
      assert.deepEqual(call.args, ["-n","kodex-system","patch","deployment",operation.name,"--type=json","--patch-file",call.path]);
      assert.ok(call.file.isFile() && call.file.nlink === 1 && (call.file.mode & 0o777) === 0o600);
      assert.ok(call.directory.isDirectory() && (call.directory.mode & 0o777) === 0o700);
      assert.equal(existsSync(dirname(call.path)), false);
      assert.deepEqual(call.operations, index < 2 ? operation.patch : [
        {op:"test",path:"/metadata/uid",value:operation.uid},
        {op:"test",path:"/metadata/resourceVersion",value:"2"},
        {op:"replace",path:"/spec",value:operation.stabilizedAfter},
      ]);
    }
  }
});

test("default runner проверяет фактическую sandbox-проекцию общим renderer", () => {
 const source = `import json
from test_provider_sandbox_profile import fixture
import provider_sandbox_profile as p
v=fixture()[:3]
d=v[0]['data']
d.update(pullRegistryHost='images.example.invalid',promotedPullRepository='images.example.invalid/kodex/roles',pullCredentialGeneration='1',trustedRoleBaseDigest='sha256:'+'a'*64,nodeReadbackImage='images.example.invalid/kodex/agent-runner@sha256:'+'a'*64)
d['policySHA256']=p.digest({k:x for k,x in d.items() if k not in ('policySHA256','orchestrationRevision')})
print(json.dumps([p.transform(v, ''),p.transform(v,p.PROFILE)]))`;
 const fixtures = JSON.parse(execFileSync('python3', ['-c', source], {cwd:fileURLToPath(new URL('../install',import.meta.url)),encoding:'utf8'}));
 for (const values of fixtures) {
  const check = v => requireRuntimeBinding(v[0], v[2], v[0].data.nodeReadbackImage, v);
  assert.doesNotThrow(() => check(values));
  for (const mutate of [v=>v[3].data.roleRuntimeContractRevision='99',v=>v[3].data.extra='rejected',v=>v[2].spec.validationActions=['Warn'],v=>v[1].spec.template.metadata.annotations['kodex.dev/provider-sandbox-profile-sha256']='f'.repeat(64),v=>v[0].data.requiredTools='tampered',v=>v[1].spec.template.spec.containers[0].env[0].valueFrom.configMapKeyRef.name='foreign']) {
   const bad=structuredClone(values);mutate(bad);assert.throws(()=>check(bad),/NOT_TRANSITIONED/);
  }
  const missing=values.slice(0,3);assert.throws(()=>check(missing),/NOT_TRANSITIONED/);
 }
});

function trustedHotDeployment(name){
 const value=deployment(name);value.metadata.labels["kodex.dev/environment"]="staging";
 value.spec.template.metadata.labels={"kodex.dev/local-profile":"hot-reload","kodex.dev/security-profile":"trusted-cluster"};
 value.spec.replicas=1;value.spec.strategy={type:"Recreate"};
 value.status={observedGeneration:1,availableReplicas:1,updatedReplicas:1,replicas:1};return value;
}
test("точный trusted hot Recreate сохраняется в обоих CAS и CP stabilization без изменения стратегии",()=>{
 const values=["control-plane","runtime-controller"].map(trustedHotDeployment),before=structuredClone(values);
 const plan=planDefaultRunner(values,nextRef,"33333333-3333-4333-8333-333333333333");
 assert.deepEqual(values,before);
 for(const operation of plan.operations){
  const predecessor=before.find(value=>value.metadata.name===operation.name);
  assert.deepEqual(operation.patch.at(-1).value.strategy,predecessor.spec.strategy);
  assert.equal(operation.patch[0].value,predecessor.metadata.uid);assert.equal(operation.patch[1].value,predecessor.metadata.resourceVersion);
  if(operation.stabilizedAfter)assert.deepEqual(operation.stabilizedAfter.strategy,predecessor.spec.strategy);
 }
});
test("Recreate закрыто требует все точные trusted hot labels, одну здоровую реплику и отсутствие иных strategy keys",()=>{
 for(const mutate of [
  v=>delete v.metadata.labels["kodex.dev/local-profile"],
  v=>delete v.metadata.labels["kodex.dev/environment"],
  v=>v.metadata.labels["kodex.dev/environment"]="production",
  v=>delete v.spec.template.metadata.labels["kodex.dev/local-profile"],
  v=>v.spec.template.metadata.labels["kodex.dev/security-profile"]="protected",
  v=>{v.spec.replicas=2;v.status.availableReplicas=2;v.status.updatedReplicas=2;v.status.replicas=2;},
  v=>v.spec.strategy.rollingUpdate={},
  v=>v.spec.strategy.extra="unknown",
  v=>v.spec.strategy.type="UNKNOWN",
  v=>v.spec.strategy=undefined,
  v=>v.status.observedGeneration=0,
  v=>v.status.availableReplicas=0,
  v=>v.status.updatedReplicas=0,
  v=>v.status.replicas=2,
 ]){
  const values=["control-plane","runtime-controller"].map(trustedHotDeployment);mutate(values[0]);
  assert.throws(()=>planDefaultRunner(values,nextRef,"33333333-3333-4333-8333-333333333333"));
 }
});
test("после co-switch sandbox меняется только default control-plane",()=>{
 const values=["control-plane","runtime-controller"].map(deployment);
 const runtime=values[1].spec.template.spec.containers[0];
 runtime.env.find(entry=>entry.name==="RUNTIME_CONTROLLER_DEFAULT_ROLE_IMAGE_REFERENCE").value=nextRef;
 const operationID="33333333-3333-4333-8333-333333333333";
 assert.throws(()=>planDefaultRunner(values,nextRef,operationID),/DEFAULT_RUNNER_PREDECESSOR_MISMATCH/);
 const plan=createDefaultRunnerPlan(values,nextRef,operationID,publicPolicy(),undefined,[],true);
 assert.deepEqual(plan.operations.map(({name,changed})=>[name,changed]),[
  ["runtime-controller",false],["control-plane",true],
 ]);
 const reversed=["control-plane","runtime-controller"].map(deployment);
 reversed[0].spec.template.spec.containers[0].env.find(entry=>entry.name==="CONTROL_PLANE_DEFAULT_ROLE_IMAGE_REFERENCE").value=nextRef;
 assert.throws(()=>planDefaultRunner(reversed,nextRef,"33333333-3333-4333-8333-333333333333"),/DEFAULT_RUNNER_PREDECESSOR_MISMATCH/);
});

test("обычный staging сохраняет RollingUpdate/maxUnavailable0 и не получает Recreate исключение",()=>{
 const values=["control-plane","runtime-controller"].map(name=>{
  const value=deployment(name);delete value.metadata.labels["kodex.dev/local-profile"];value.metadata.labels["kodex.dev/environment"]="staging";return value;
 });
 const plan=planDefaultRunner(values,nextRef,"33333333-3333-4333-8333-333333333333");
 for(const operation of plan.operations)assert.deepEqual(operation.patch.at(-1).value.strategy,values.find(value=>value.metadata.name===operation.name).spec.strategy);
 for(const strategy of [{type:"Recreate"},{type:"RollingUpdate",rollingUpdate:{maxUnavailable:1,maxSurge:1}}]){
  const changed=structuredClone(values);changed[0].spec.strategy=strategy;
  assert.throws(()=>planDefaultRunner(changed,nextRef,"33333333-3333-4333-8333-333333333333"),/HEALTHY_ROLLOUT_REQUIRED/);
 }
});
test("actual public policy repository связывает old/new defaults; unknown alias и missing policy закрыто отклоняются",()=>{
 const host="pull.kodex.127.0.0.2.nip.io",policy=publicPolicy(host),values=["control-plane","runtime-controller"].map(trustedHotDeployment);
 for(const value of values)value.spec.template.spec.containers[0].env[0].value=`${host}/kodex/agent-runner@sha256:${"a".repeat(64)}`;
 const plan=planDefaultRunner(values,policy.data.nodeReadbackImage,"33333333-3333-4333-8333-333333333333",policy);
 assert.ok(plan.operations.every(op=>op.afterReference===policy.data.nodeReadbackImage));
 const changed=structuredClone(values);changed[0].spec.template.spec.containers[0].env[0].value=oldRef;
 assert.throws(()=>planDefaultRunner(changed,policy.data.nodeReadbackImage,"33333333-3333-4333-8333-333333333333",policy),/CURRENT_DEFAULT_RUNNER_INVALID/);
 assert.throws(()=>planDefaultRunner(values,nextRef,"33333333-3333-4333-8333-333333333333",policy),/NOT_PUBLISHED/);
 assert.throws(()=>createDefaultRunnerPlan(values,policy.data.nodeReadbackImage,"33333333-3333-4333-8333-333333333333"),/NOT_PUBLISHED/);
});

test('portable default runner сохраняет strategy и требует exact UID обоих consumers',async()=>{
 const {portableRunnerTarget}=await import('./portable-runner-target.mjs');
 const {fingerprint}=await import('./scoped-release.mjs');
 const values=['control-plane','runtime-controller'].map(deployment);
 for(const value of values){delete value.metadata.labels['kodex.dev/local-profile'];value.metadata.labels['kodex.dev/environment']='production';value.metadata.labels['kodex.dev/profile']='web-only';}
 const uid='55555555-5555-4555-8555-555555555555';
 const installation={apiVersion:'v1',kind:'ConfigMap',metadata:{name:'kodex-installation-profile',namespace:'kodex-system',uid,labels:{'app.kubernetes.io/part-of':'kodex','app.kubernetes.io/managed-by':'kodex-install'}},data:{'profile.json':'synthetic'}};
 const profile={schema:'kodex.portable-runner-target/v1',context:'synthetic',clusterUID:uid,namespaceUID:uid,installationUID:uid,installationSHA256:fingerprint(installation.data),resources:values.map(v=>({apiVersion:v.apiVersion,kind:v.kind,name:v.metadata.name,uid:v.metadata.uid}))};
 const target=portableRunnerTarget(profile,{context:'synthetic',clusterUID:uid,namespaceUID:uid,installation});
 const plan=createDefaultRunnerPlan(values,nextRef,'33333333-3333-4333-8333-333333333333',publicPolicy(),target);
 for(const operation of plan.operations)assert.deepEqual(operation.patch.at(-1).value.strategy,values.find(v=>v.metadata.name===operation.name).spec.strategy);
 values[1].metadata.uid=uid;assert.throws(()=>createDefaultRunnerPlan(values,nextRef,'33333333-3333-4333-8333-333333333333',publicPolicy(),target));
});

test('canonical ConfigMap defaults сохраняют ссылочную конфигурацию и закрыто проверяют источник',()=>{
 const policy=publicPolicy(),old=publicPolicy('pull.kodex.works',`sha256:${'a'.repeat(64)}`);old.metadata.name='policy-old';
 const values=['control-plane','runtime-controller'].map(deployment);
 for(const value of values){
  const app=value.spec.template.spec.containers[0];
  for(const entry of app.env){
   const field=entry.name.endsWith('DEFAULT_ROLE_IMAGE_REFERENCE')?'nodeReadbackImage':entry.name==='CONTROL_PLANE_TRUSTED_ROLE_BASE_DIGEST'?'trustedRoleBaseDigest':null;
   if(field){delete entry.value;entry.valueFrom={configMapKeyRef:{name:field==='nodeReadbackImage'?old.metadata.name:policy.metadata.name,key:field}};}
  }
 }
 const plan=createDefaultRunnerPlan(values,nextRef,'33333333-3333-4333-8333-333333333333',policy,undefined,[old]);
 for(const op of plan.operations){const entry=op.patch.at(-1).value.template.spec.containers[0].env.find(e=>e.name===op.key);assert.equal(entry.value,undefined);assert.deepEqual(entry.valueFrom,{configMapKeyRef:{name:policy.metadata.name,key:'nodeReadbackImage'}});assert.equal(op.beforeReference,oldRef);}
 for(const mutate of [
  app=>app.env[0].valueFrom.configMapKeyRef.optional=true,
  app=>app.env[0].valueFrom.configMapKeyRef.key='foreign',
  app=>app.env[0].valueFrom.configMapKeyRef.name='foreign',
  app=>app.env[0].value='injected',
  app=>app.env.push(structuredClone(app.env[0])),
 ]){const changed=structuredClone(values);mutate(changed[0].spec.template.spec.containers[0]);assert.throws(()=>createDefaultRunnerPlan(changed,nextRef,'33333333-3333-4333-8333-333333333333',policy,undefined,[old]),/EXACT_POLICY_CONFIG_REQUIRED/);}
 const mutable=structuredClone(old);mutable.immutable=false;assert.throws(()=>createDefaultRunnerPlan(values,nextRef,'33333333-3333-4333-8333-333333333333',policy,undefined,[mutable]),/EXACT_POLICY_CONFIG_REQUIRED/);
});

// Выполняется настоящий CLI; stub проверяет transport до первого чтения.
test("default runner требует exact kubeconfig до Kubernetes и передаёт его явно", async()=>{
 const {mkdtempSync,writeFileSync,rmSync,existsSync,symlinkSync}=await import("node:fs");
 const {tmpdir}=await import("node:os"),{join}=await import("node:path");
 const directory=mkdtempSync(join(tmpdir(),"kodex-default-kubeconfig-"));
 try {
  const config=join(directory,"config"),linked=join(directory,"linked"),called=join(directory,"called");
  writeFileSync(config,"synthetic",{mode:0o600});symlinkSync(config,linked);
  writeFileSync(join(directory,"kubectl"),`#!/usr/bin/env node
const fs=require('node:fs'),args=process.argv.slice(2);
if(JSON.stringify(args.slice(0,5))!==JSON.stringify(['--kubeconfig',process.env.EXPECTED_CONFIG,'--context','synthetic','--request-timeout=30s']))process.exit(91);
fs.writeFileSync(process.env.CALLED,'read');process.stdout.write(JSON.stringify({spec:{template:{spec:{containers:[]}}}}));
`,{mode:0o700});
  const run=args=>spawnSync(process.execPath,[fileURLToPath(new URL("./default-runner-transition.mjs",import.meta.url)),"plan","--context","synthetic",...args],
    {encoding:"utf8",env:{...process.env,PATH:`${directory}:${process.env.PATH}`,EXPECTED_CONFIG:config,CALLED:called}});
  for(const args of [[],["--kubeconfig","relative"],["--kubeconfig",linked]]){
   const result=run(args);assert.equal(result.status,1);assert.match(result.stderr,/EXACT_KUBECONFIG_REQUIRED/);assert.equal(existsSync(called),false);
  }
  const result=run(["--kubeconfig",config]);assert.equal(result.status,1);assert.match(result.stderr,/ACTIVE_RUNNER_POLICY_REQUIRED/);assert.equal(existsSync(called),true);
 } finally {rmSync(directory,{recursive:true,force:true});}
});

test("сверка перехода проверяет UID, полную спецификацию и стабилизацию Control Plane", () => {
  const values = [deployment("control-plane"), deployment("runtime-controller")];
  const plan = planDefaultRunner(values, nextRef, "33333333-3333-4333-8333-333333333333");
  const states = () => inspectDefaultRunner(plan, values).map(item => item.status);
  assert.deepEqual(states(), ["OLD", "OLD"]);
  const [runtime, control] = plan.operations;
  values[0].spec = structuredClone(control.patch.at(-1).value);
  values[1].spec = structuredClone(runtime.patch.at(-1).value);
  assert.deepEqual(states(), ["DRIFT", "NEW"]);
  values[0].spec = structuredClone(control.stabilizedAfter);
  assert.deepEqual(states(), ["NEW", "NEW"]);
  values[0].metadata.uid = "44444444-4444-4444-8444-444444444444";
  values[1].spec.template.spec.containers[1].name = "replaced";
  assert.deepEqual(states(), ["DRIFT", "DRIFT"]);
});
