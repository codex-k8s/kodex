import test from "node:test";
import assert from "node:assert/strict";
import { scannerReleasePlan, scannerReleaseReadback, reconcileScannerRelease } from "./artifact-scanner-release.mjs";

const data={"clamd.conf":"owned new config","healthcheck.sh":"owned health check"};
function fixture() {
 const config={apiVersion:"v1",kind:"ConfigMap",metadata:{name:"old-scanner",namespace:"kodex-system",uid:"config-uid",labels:{"app.kubernetes.io/part-of":"kodex"}},data:{"clamd.conf":"old"}};
 const deployment={kind:"Deployment",metadata:{name:"control-plane",namespace:"kodex-system",uid:"cp-uid",resourceVersion:"7",generation:2,labels:{"app.kubernetes.io/part-of":"kodex"}},
  status:{availableReplicas:2,readyReplicas:2,updatedReplicas:2,replicas:2,observedGeneration:2},spec:{replicas:2,strategy:{type:"RollingUpdate",rollingUpdate:{maxUnavailable:0,maxSurge:1}},
   template:{metadata:{labels:{"kodex.dev/security-profile":"trusted-cluster"},annotations:{"preserve":"source"}},spec:{serviceAccountName:"control-plane",containers:[
    {name:"control-plane",image:"application",env:[{name:"SECRET_FILE",value:"reference-only"}]},
    {name:"skill-scanner",image:"scanner",command:["/usr/sbin/clamd"],args:["--config-file=/etc/kodex-skill-scanner/clamd.conf"],
     volumeMounts:[{name:"skill-scanner-config",mountPath:"/etc/kodex-skill-scanner",readOnly:true}]}],volumes:[
     {name:"skill-scanner-config",configMap:{name:config.metadata.name}}, {name:"skill-scanner-tmp",emptyDir:{sizeLimit:"128Mi"}},
     {name:"persistent",persistentVolumeClaim:{claimName:"owned-pvc"}}]}}}};
 return {config,deployment};
}

test("scanner release changes only exact scanner config and bounded tmp",()=>{
 const {deployment,config}=fixture(),before=structuredClone(deployment),plan=scannerReleasePlan(deployment,config,data);
 assert.deepEqual(deployment,before);
 const restored=structuredClone(plan.afterSpec);
 restored.template.spec.volumes[0].configMap.name=config.metadata.name;
 restored.template.spec.volumes[1].emptyDir.sizeLimit="128Mi";
 delete restored.template.metadata.annotations["kodex.dev/artifact-scanner-configuration"];
 assert.deepEqual(restored,deployment.spec);
 const actual={...deployment,spec:plan.afterSpec};
 const map={...plan.configMap,metadata:{...plan.configMap.metadata,uid:"new-config"}};
 assert.equal(scannerReleaseReadback(actual,map,plan).status,"PASS");
 actual.status={...actual.status,readyReplicas:1};assert.equal(scannerReleaseReadback(actual,map,plan).status,"RUNNING");
 map.data={...map.data,"clamd.conf":"foreign"};assert.throws(()=>scannerReleaseReadback(actual,map,plan),/CONFIGMAP_DRIFT/);
});

test("scanner release rejects foreign identities and unsafe rollout",()=>{
 for(const mutate of [
  d=>d.metadata.name="other",d=>d.metadata.namespace="other",d=>delete d.metadata.uid,
  d=>d.spec.replicas=1,d=>d.status.readyReplicas=1,d=>d.status.replicas=3,
  d=>d.spec.strategy.rollingUpdate.maxUnavailable=1,d=>d.spec.template.metadata.labels["kodex.dev/security-profile"]="other",
  d=>d.spec.template.spec.volumes[1].emptyDir.sizeLimit="32Gi",d=>d.spec.template.spec.containers[1].command=["foreign"],
  d=>d.spec.template.spec.containers[1].volumeMounts[0].readOnly=false,
 ]) {
  const {deployment,config}=fixture();mutate(deployment);
  assert.throws(()=>scannerReleasePlan(deployment,config,data));
 }
 const {deployment,config}=fixture();config.metadata.uid="";assert.throws(()=>scannerReleasePlan(deployment,config,data));
});

test("scanner readback rejects a replaced workload or changed application",()=>{
 const {deployment,config}=fixture(),plan=scannerReleasePlan(deployment,config,data);
 const actual={...deployment,spec:structuredClone(plan.afterSpec)};
 actual.spec.template.spec.containers[0].image="foreign";
 assert.throws(()=>scannerReleaseReadback(actual,plan.configMap,plan),/DEPLOYMENT_DRIFT/);
 actual.spec=plan.afterSpec;actual.metadata={...actual.metadata,uid:"replacement"};
 assert.throws(()=>scannerReleaseReadback(actual,plan.configMap,plan),/DEPLOYMENT_DRIFT/);
});

function portable(count = 3) {
  const { deployment, config } = fixture();
  const labels = {
    "app.kubernetes.io/part-of":"kodex", "app.kubernetes.io/name":"control-plane",
    "app.kubernetes.io/component":"internal-service", "kodex.dev/profile":"web-only",
    "kodex.dev/environment":"production",
  };
  deployment.metadata.labels = {...labels};
  deployment.spec.template.metadata.labels = {...labels};
  deployment.spec.selector = {matchLabels:{"app.kubernetes.io/name":"control-plane"}};
  deployment.spec.replicas = count;
  deployment.spec.template.spec.automountServiceAccountToken = false;
  deployment.spec.strategy.rollingUpdate.maxSurge = 2;
  deployment.status = {observedGeneration:2, readyReplicas:count, updatedReplicas:count, replicas:count, availableReplicas:count};
  return {deployment, config};
}

test("scanner preserves the actual web-only replica count and waits for availability", () => {
  for (const count of [2,3,16]) {
    const {deployment, config} = portable(count);
    const plan = scannerReleasePlan(deployment, config, data);
    assert.equal(plan.afterSpec.replicas, count);
    assert.deepEqual(plan.afterSpec.strategy, deployment.spec.strategy);
    const target = {...plan.configMap, metadata:{...plan.configMap.metadata, uid:"created"}};
    const current = {...deployment, spec:plan.afterSpec};
    assert.equal(scannerReleaseReadback(current, target, plan).status, "PASS");
    for (const delta of [{availableReplicas:count-1}, {observedGeneration:1}, {replicas:count+1},
                         {terminatingReplicas:1}, {unavailableReplicas:1}]) {
      const status = {...deployment.status, ...delta};
      assert.equal(scannerReleaseReadback({...current, status}, target, plan).status, "RUNNING");
      assert.throws(() => scannerReleasePlan({...deployment, status}, config, data));
    }
  }
});

test("scanner refuses unsafe strategy, incomplete web-only identity and interrupted deployment", () => {
  for (const mutate of [
    d => d.spec.template.spec.serviceAccountName = "other", d => d.spec.selector.matchLabels = {},
    d => d.metadata.labels["kodex.dev/environment"] = "staging", d => delete d.metadata.labels["kodex.dev/profile"],
    d => d.spec.template.metadata.labels["kodex.dev/security-profile"] = "unknown",
    d => d.spec.template.metadata.labels["app.kubernetes.io/name"] = "other",
    d => d.spec.strategy.rollingUpdate.maxSurge = "25%", d => d.spec.strategy.rollingUpdate.maxSurge = 0,
    d => d.spec.paused = true, d => d.metadata.deletionTimestamp = "2026-01-01",
    d => d.status.conditions = [{type:"Progressing", status:"False", reason:"ProgressDeadlineExceeded"}],
  ]) {
    const {deployment, config} = portable();
    mutate(deployment);
    assert.throws(() => scannerReleasePlan(deployment, config, data));
  }
  const {deployment, config} = portable(17);
  assert.throws(() => scannerReleasePlan(deployment, config, data));
});

test("two ready pods do not prove availability or ConfigMap identity", () => {
  const {deployment, config} = fixture();
  const plan = scannerReleasePlan(deployment, config, data);
  const target = {...plan.configMap, metadata:{...plan.configMap.metadata, uid:"created"}};
  const current = {...deployment, spec:plan.afterSpec};
  current.status.availableReplicas = 1;
  assert.equal(scannerReleaseReadback(current, target, plan).status, "RUNNING");
  for (const mutate of [
    c => delete c.metadata.uid, c => c.metadata.deletionTimestamp = "2026-01-01",
    c => c.kind = "Secret", c => c.binaryData = {extra:"YQ=="}, c => c.immutable = false,
    c => delete c.metadata.labels["app.kubernetes.io/part-of"],
  ]) {
    const copy = structuredClone(target);
    mutate(copy);
    assert.throws(() => scannerReleaseReadback(current, copy, plan), /CONFIGMAP_DRIFT/);
  }
});

function interrupted() {
  const {deployment, config} = portable();
  const plan = {...scannerReleasePlan(deployment, config, data), context:"k3d-kodex",
    source:{revision:"a".repeat(40)}, clusterUID:"cluster"};
  const state = {writes:[], deployment, plan};
  const kube = ([action, kind, name, ...options], payload) => {
    if (action === "get") {
      if (kind === "deployment") return JSON.stringify(state.deployment);
      if (kind === "configmap" && name === config.metadata.name) return JSON.stringify(config);
      assert.equal(name, plan.configMap.metadata.name);
      if (!state.target && options.includes("--ignore-not-found=true")) return "";
      return JSON.stringify(state.target);
    }
    state.writes.push(action);
    if (action === "create") {
      assert.equal(state.target, undefined);
      state.target = JSON.parse(payload);
      state.target.metadata.uid = "prepared";
      if (state.stop === "create") throw Error("ACK_LOST");
      return JSON.stringify(state.target);
    }
    assert.equal(action, "patch");
    assert.deepEqual(JSON.parse(payload), [
      {op:"test",path:"/metadata/uid",value:deployment.metadata.uid},
      {op:"test",path:"/metadata/resourceVersion",value:"7"},
      {op:"test",path:"/spec",value:plan.beforeSpec},
      {op:"replace",path:"/spec",value:plan.afterSpec},
    ]);
    state.deployment = {...deployment, spec:plan.afterSpec, metadata:{...deployment.metadata, generation:3}};
    if (state.stop === "replace") state.target.metadata.uid = "replaced";
    if (state.stop === "patch") throw Error("ACK_LOST");
  };
  state.run = (mode, uid) => reconcileScannerRelease(mode, plan, state.deployment, kube, uid);
  return state;
}

test("readback distinguishes both lost acknowledgements without replaying writes", () => {
  const state = interrupted();
  const first = state.run("readback");
  assert.equal(first.status, "NOT_STARTED");
  assert.equal(first.configMapUID, undefined);
  assert.throws(() => state.run("apply", "missing"), /CONFIGMAP_DRIFT/);
  assert.deepEqual(state.writes, []);
  state.stop = "create";
  assert.throws(() => state.run("apply"), /ACK_LOST/);
  const prepared = state.run("readback");
  assert.deepEqual(prepared, {...first, status:"PREPARED", configMapUID:"prepared"});
  assert.throws(() => state.run("apply", "replaced"), /CONFIGMAP_DRIFT/);
  assert.deepEqual(state.writes, ["create"]);
  state.stop = "patch";
  assert.throws(() => state.run("apply", prepared.configMapUID), /ACK_LOST/);
  assert.deepEqual(state.run("readback", "prepared"), {...prepared, status:"RUNNING"});
  state.deployment.status.observedGeneration = 3;
  assert.deepEqual(state.run("apply", "prepared"), {...prepared, status:"PASS"});
  assert.throws(() => state.run("readback", "replaced"), /CONFIGMAP_DRIFT/);
  assert.deepEqual(state.writes, ["create","patch"]);
});

test("readback fails closed when the predecessor or target changes", () => {
  const state = interrupted();
  state.deployment.metadata.resourceVersion = "8";
  for (const phase of ["apply","readback"]) assert.throws(() => state.run(phase), /PREDECESSOR_CHANGED/);
  assert.deepEqual(state.writes, []);
  state.deployment.metadata.resourceVersion = "7";
  state.stop = "replace";
  assert.throws(() => state.run("apply"), /CONFIGMAP_DRIFT/);
  assert.deepEqual(state.writes, ["create","patch"]);
});

test("Обновление конфигурации сохраняет контроль дочернего clamd и не возвращает probes", () => {
  const { deployment, config } = fixture();
  const scanner = deployment.spec.template.spec.containers[1];
  scanner.command = ["sh", "/etc/kodex-skill-scanner/healthcheck.sh"];
  scanner.args = ["supervise"];
  const plan = scannerReleasePlan(deployment, config, data);
  assert.deepEqual(plan.afterSpec.template.spec.containers[1], scanner);
  for (const key of ["readinessProbe", "startupProbe", "livenessProbe"]) {
    scanner[key] = { exec: { command: ["false"] } };
    assert.throws(() => scannerReleasePlan(deployment, config, data), /SCANNER_CONFIGURATION_BOUNDARY/);
    delete scanner[key];
  }
  scanner.args = [];
  assert.throws(() => scannerReleasePlan(deployment, config, data), /SCANNER_CONFIGURATION_BOUNDARY/);
});
