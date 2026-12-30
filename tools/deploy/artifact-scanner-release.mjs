#!/usr/bin/env node
import { execFileSync } from "node:child_process";
import { open, readFile } from "node:fs/promises";
import { homedir } from "node:os";
import { resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { fingerprint } from "../release/stable-inventory.mjs";
import { inspectSource } from "../release/application-source.mjs";
import { withOperatorSnapshot } from "../release/portable-kubernetes-transport.mjs";
import { readPrivateJSON } from "../../infra/public-ingress/edge-plan.mjs";

const namespace = "kodex-system";
const annotation = "kodex.dev/artifact-scanner-configuration";
const ensure = (ok, code) => { if (!ok) throw Error(code); };
const equal = (a,b) => fingerprint(a) === fingerprint(b);

function validateWorkload(deployment) {
  const {metadata, spec} = deployment;
  const pod = spec?.template;
  const security = pod?.metadata?.labels?.["kodex.dev/security-profile"];
  const environment = metadata?.labels?.["kodex.dev/environment"];
  const portable = [undefined, "protected"].includes(security) &&
    ["production", "staging"].includes(environment) &&
    [metadata?.labels, pod?.metadata?.labels].every(labels =>
      labels?.["app.kubernetes.io/part-of"] === "kodex" &&
      labels["app.kubernetes.io/name"] === "control-plane" &&
      labels["app.kubernetes.io/component"] === "internal-service" &&
      labels["kodex.dev/profile"] === "web-only" && labels["kodex.dev/environment"] === environment) &&
    equal(spec.selector ?? {}, {matchLabels:{"app.kubernetes.io/name":"control-plane"}}) &&
    !pod.spec?.volumes?.some(volume => volume.hostPath) && !pod.spec?.hostNetwork &&
    !pod.spec?.hostPID && !pod.spec?.hostIPC && pod.spec?.automountServiceAccountToken === false;
  ensure(deployment.kind === "Deployment" && metadata?.name === "control-plane" &&
    metadata.namespace === namespace && metadata.uid && metadata.resourceVersion && !metadata.deletionTimestamp &&
    Number.isSafeInteger(metadata.generation) && metadata.generation > 0 &&
    metadata.labels?.["app.kubernetes.io/part-of"] === "kodex" && pod?.spec?.serviceAccountName === "control-plane" &&
    (security === "trusted-cluster" || portable), "SCANNER_WORKLOAD_SCOPE_INVALID");
  const rolling = spec.strategy?.rollingUpdate;
  ensure(!spec.paused && Number.isSafeInteger(spec.replicas) && spec.replicas >= 2 && spec.replicas <= 16 &&
    spec.strategy?.type === "RollingUpdate" && rolling?.maxUnavailable === 0 &&
    Number.isSafeInteger(rolling.maxSurge) && rolling.maxSurge > 0, "SCANNER_SAFE_ROLLOUT_REQUIRED");
}

function available({metadata, spec, status}) {
  if (status?.observedGeneration !== metadata.generation) return false;
  ensure(!status.conditions?.some(condition => condition.type === "Progressing" && condition.status === "False"),
    "SCANNER_ROLLOUT_STOPPED");
  return ["readyReplicas", "updatedReplicas", "availableReplicas", "replicas"].every(key => status[key] === spec.replicas) &&
    (status.unavailableReplicas ?? 0) === 0 && (status.terminatingReplicas ?? 0) === 0;
}

function validateTarget(target, plan, uid) {
  const metadata = target?.metadata;
  ensure(target?.kind === "ConfigMap" && target.apiVersion === "v1" &&
    metadata?.name === plan.configMap.metadata.name && metadata.namespace === namespace && metadata.uid &&
    (!uid || metadata.uid === uid) && !metadata.deletionTimestamp &&
    metadata.labels?.["app.kubernetes.io/part-of"] === "kodex" &&
    metadata.labels["kodex.dev/artifact-antivirus-issue"] === "1814" && target.immutable === true &&
    !Object.keys(target.binaryData ?? {}).length && equal(target.data ?? {}, plan.configMap.data), "SCANNER_CONFIGMAP_DRIFT");
}

function receipt(status, plan, target) {
  return {status, planSHA256:fingerprint(plan), deploymentUID:plan.deploymentUID,
    configurationSHA256:fingerprint(plan.configMap.data), ...(target && {configMapUID:target.metadata.uid})};
}

// Только CP-owned scanner configuration/tmp. Бинарь, source, identities, сеть,
// Secrets, PVC, replicas и стратегия приложения остаются прежними.
export function scannerReleasePlan(deployment, previous, data) {
  const meta = deployment?.metadata, spec = deployment?.spec;
  validateWorkload(deployment);
  ensure(available(deployment), "SCANNER_SAFE_ROLLOUT_REQUIRED");
  const volumes = spec.template.spec.volumes, config = volumes?.find(volume => volume.name === "skill-scanner-config");
  const temporary = volumes?.find(volume => volume.name === "skill-scanner-tmp");
  const scanner = spec.template.spec.containers?.find(container => container.name === "skill-scanner");
  ensure(config?.configMap?.name && previous?.kind === "ConfigMap" && previous.metadata?.namespace === namespace &&
    previous.metadata.name === config.configMap.name && previous.metadata.uid && !previous.metadata.deletionTimestamp &&
    previous.metadata.labels?.["app.kubernetes.io/part-of"] === "kodex" &&
    scanner?.volumeMounts?.some(mount => mount.name === config.name && mount.mountPath === "/etc/kodex-skill-scanner" && mount.readOnly === true) &&
    ((equal(scanner.command,["/usr/sbin/clamd"]) && equal(scanner.args,["--config-file=/etc/kodex-skill-scanner/clamd.conf"])) ||
      (equal(scanner.command,["sh","/etc/kodex-skill-scanner/healthcheck.sh"]) && equal(scanner.args,["supervise"]) &&
       !scanner.startupProbe && !scanner.readinessProbe && !scanner.livenessProbe)) &&
    temporary?.emptyDir && ["128Mi","2Gi"].includes(temporary.emptyDir.sizeLimit), "SCANNER_CONFIGURATION_BOUNDARY_INVALID");
  ensure(data && Object.keys(data).sort().join() === "clamd.conf,healthcheck.sh" &&
    Object.values(data).every(value => typeof value === "string" && value.length > 0 && value.length < 32768), "SCANNER_DATA_INVALID");
  const digest = fingerprint(data);
  const configMap = {apiVersion:"v1",kind:"ConfigMap",metadata:{name:`control-plane-antivirus-${digest.slice(0,16)}`,namespace,
    labels:{"app.kubernetes.io/part-of":"kodex","kodex.dev/artifact-antivirus-issue":"1814"}},immutable:true,data};
  const desired = structuredClone(spec);
  desired.template.spec.volumes.find(volume => volume.name === config.name).configMap.name = configMap.metadata.name;
  desired.template.spec.volumes.find(volume => volume.name === temporary.name).emptyDir.sizeLimit = "2Gi";
  desired.template.metadata.annotations = {...(desired.template.metadata.annotations ?? {}),[annotation]:digest};
  return {version:1,kind:"ARTIFACT_SCANNER_RELEASE",deploymentUID:meta.uid,resourceVersion:meta.resourceVersion,
    previous:{name:previous.metadata.name,uid:previous.metadata.uid,dataSHA256:fingerprint(previous.data)},
    beforeSpec:spec,afterSpec:desired,configMap};
}

export function scannerReleaseReadback(deployment, configMap, plan, uid) {
  ensure(deployment?.metadata?.uid === plan.deploymentUID && equal(deployment.spec,plan.afterSpec), "SCANNER_DEPLOYMENT_DRIFT");
  validateWorkload(deployment);
  validateTarget(configMap, plan, uid);
  return receipt(available(deployment) ? "PASS" : "RUNNING", plan, configMap);
}

// После потери ответа состояние определяют только две свежие сверки Kubernetes.
// Не создаём отсутствующую ConfigMap повторно, если её UID уже закреплён.
export function reconcileScannerRelease(phase, plan, deployment, kube, uid) {
  ensure(["apply", "readback"].includes(phase), "SCANNER_ARGUMENT_INVALID");
  const get = (kind, name) => JSON.parse(kube(["get", kind, name, "-o", "json"]));
  const name = plan.configMap.metadata.name;
  if (!equal(deployment.spec, plan.afterSpec)) {
    const {source, clusterUID, context} = plan;
    const old = get("configmap", plan.previous.name);
    const expected = scannerReleasePlan(deployment, old, plan.configMap.data);
    ensure(equal({...expected, source, clusterUID, context}, plan), "SCANNER_PREDECESSOR_CHANGED");
    const raw = kube(["get", "configmap", name, "--ignore-not-found=true", "-o", "json"]);
    if (!raw.trim()) {
      ensure(!uid, "SCANNER_CONFIGMAP_DRIFT");
      if (phase === "readback") return receipt("NOT_STARTED", plan);
      const created = JSON.parse(kube(["create", "-f", "-", "-o", "json"], JSON.stringify(plan.configMap)));
      validateTarget(created, plan);
      uid = created.metadata.uid;
    } else {
      const existing = JSON.parse(raw);
      validateTarget(existing, plan, uid);
      if (phase === "readback") return receipt("PREPARED", plan, existing);
      uid = existing.metadata.uid;
    }
    validateTarget(get("configmap", name), plan, uid);
    const patch = [
      {op:"test", path:"/metadata/uid", value:plan.deploymentUID},
      {op:"test", path:"/metadata/resourceVersion", value:plan.resourceVersion},
      {op:"test", path:"/spec", value:plan.beforeSpec},
      {op:"replace", path:"/spec", value:plan.afterSpec},
    ];
    kube(["patch", "deployment", "control-plane", "--type=json", "--patch-file=/dev/stdin"], JSON.stringify(patch));
  }
  return scannerReleaseReadback(get("deployment","control-plane"), get("configmap",name), plan, uid);
}

async function main(args) {
  const phase=args.shift(), options={};
  while(args.length) {const key=args.shift();ensure(["--context","--plan","--approved-plan-sha","--prepared-configmap-uid"].includes(key) && args.length && !Object.hasOwn(options,key),"SCANNER_ARGUMENT_INVALID");options[key]=args.shift();}
  ensure(["plan","apply","readback"].includes(phase) && options["--plan"] && options["--context"] === "k3d-kodex" &&
    (phase === "plan" ? !options["--approved-plan-sha"] : /^[a-f0-9]{64}$/.test(options["--approved-plan-sha"] ?? "")),"SCANNER_LOCAL_CONTEXT_AND_PLAN_REQUIRED");
  const preparedUID = options["--prepared-configmap-uid"];
  ensure(preparedUID === undefined || (phase !== "plan" && /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(preparedUID)),
    "SCANNER_ARGUMENT_INVALID");
  const context=options["--context"];
  const original=resolve(process.env.KUBECONFIG || resolve(homedir(), ".kube", "config"));
  return withOperatorSnapshot(original, context, snapshot =>
    execute(phase, options, context, preparedUID, snapshot));
}

async function execute(phase, options, context, preparedUID, snapshot) {
  // Одно назначение от чтения UID до сверки после PATCH. Даже при замене
  // исходного файла создание ConfigMap остаётся в проверенном кластере.
  const env = {...process.env, KUBECONFIG:snapshot};
  const kube=(args,input)=>{try{const argv=["--context",context,"--request-timeout=30s","-n",namespace,...args];
    return execFileSync(input === undefined ? "kubectl" : "/bin/sh",input === undefined ? argv : ["-c",'cat | kubectl "$@"',"kodex-scanner-pipe",...argv],
    {env,encoding:"utf8",input,timeout:35000,maxBuffer:4<<20,stdio:["pipe","pipe","pipe"]});}catch{throw Error("SCANNER_KUBERNETES_OPERATION_UNKNOWN");}};
  const get=(kind,name)=>JSON.parse(kube(["get",kind,name,"-o","json"]));
  const clusterUID=JSON.parse(kube(["get","namespace","kube-system","-o","json"])).metadata.uid;
  ensure(clusterUID, "SCANNER_CLUSTER_IDENTITY_REQUIRED");
  const sourceRoot=fileURLToPath(new URL("../../",import.meta.url)).replace(/\/$/,"");
  const source={path:sourceRoot,...inspectSource(sourceRoot)};
  const data=Object.fromEntries(await Promise.all(["clamd.conf","healthcheck.sh"].map(async name=>[name,
    await readFile(new URL(`../../deploy/k8s/base/control-plane/skill-scanner/${name}`,import.meta.url),"utf8")])));
  const deployment=get("deployment","control-plane");
  if(phase === "plan") {
    const old=get("configmap",deployment.spec.template.spec.volumes.find(volume=>volume.name === "skill-scanner-config").configMap.name);
    const plan={...scannerReleasePlan(deployment,old,data),source,clusterUID,context};
    const file=await open(options["--plan"],"wx",0o600);
    try{await file.writeFile(`${JSON.stringify(plan)}\n`);await file.sync();}finally{await file.close();}
    process.stdout.write(`${JSON.stringify({...receipt("PLANNED", plan),sourceRevision:source.revision})}\n`);return;
  }
  const plan=await readPrivateJSON(options["--plan"]);
  ensure(plan.kind === "ARTIFACT_SCANNER_RELEASE" && plan.version === 1 && plan.context === context && plan.clusterUID === clusterUID &&
    equal(plan.source,source) && equal(plan.configMap.data,data) && fingerprint(plan) === options["--approved-plan-sha"],"SCANNER_PLAN_CHANGED");
  const result = reconcileScannerRelease(phase, plan, deployment, kube, preparedUID);
  process.stdout.write(`${JSON.stringify(result)}\n`);
}

if(process.argv[1] && pathToFileURL(process.argv[1]).href === import.meta.url)
  main(process.argv.slice(2)).catch(error=>{process.stderr.write(`Artifact scanner release failed: ${/^[A-Z_]+$/.test(error.message)?error.message:"SCANNER_RELEASE_FAILED"}\n`);process.exitCode=1;});
