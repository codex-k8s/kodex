#!/usr/bin/env node

import { portableKubeconfig } from "./portable-kubernetes-transport.mjs";
import { execFileSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import { closeSync, fsyncSync, lstatSync, openSync, readFileSync, realpathSync, writeFileSync, writeSync } from "node:fs";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { portableRunnerTarget } from "./portable-runner-target.mjs";
import { fingerprint, withPrivatePatchFile } from "./scoped-release.mjs";
import { runnerPullReference, policyEnvironmentValue, contractAnnotation, pinRuntimeContract, policyDigest, requireStaging } from "./runner-policy-model.mjs";

const namespace = "kodex-system";
const annotation = "kodex.dev/default-runner-transition";
const stabilizedAnnotation = "kodex.dev/default-runner-transition-stabilized";
const uuidPattern = /^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/;
const requireValue = (condition, code) => { if (!condition) throw new Error(code); };

function application(deployment, target) {
  const metadata = deployment?.metadata, spec = deployment?.spec;
  requireValue(deployment?.apiVersion === "apps/v1" && deployment.kind === "Deployment" &&
    ["control-plane", "runtime-controller"].includes(metadata?.name) && metadata.namespace === namespace &&
    uuidPattern.test(metadata.uid ?? "") && typeof metadata.resourceVersion === "string" &&
    metadata.labels?.["app.kubernetes.io/part-of"] === "kodex" &&
    (target ? target.allows(deployment) : metadata.labels?.["kodex.dev/local-profile"] === "hot-reload" || metadata.labels?.["kodex.dev/environment"] === "staging"),
  "STAGING_DEPLOYMENT_REQUIRED");
  const trustedHotRecreate = metadata.labels?.["kodex.dev/local-profile"] === "hot-reload" &&
    metadata.labels?.["kodex.dev/environment"] === "staging" &&
    spec.template?.metadata?.labels?.["kodex.dev/local-profile"] === "hot-reload" &&
    spec.template?.metadata?.labels?.["kodex.dev/security-profile"] === "trusted-cluster" &&
    spec.replicas === 1 && spec.strategy?.type === "Recreate" &&
    fingerprint(spec.strategy) === fingerprint({type:"Recreate"});
  // Существующая canonical trusted strategy сохраняется; production/staging не мигрируем.
  const rollingUpdate = spec.strategy?.type === "RollingUpdate" && spec.strategy.rollingUpdate?.maxUnavailable === 0;
  requireValue((trustedHotRecreate || rollingUpdate) &&
    Number.isSafeInteger(spec.replicas) && spec.replicas > 0 && deployment.status?.observedGeneration >= metadata.generation &&
    deployment.status.availableReplicas === spec.replicas && deployment.status.updatedReplicas === spec.replicas &&
    deployment.status.replicas === spec.replicas, "HEALTHY_ROLLOUT_REQUIRED");
  const containers = spec.template.spec.containers.filter((item) => item.name === metadata.name);
  requireValue(containers.length === 1, "APPLICATION_CONTAINER_REQUIRED");
  return containers[0];
}

function literal(container, name) {
  const entries = (container.env ?? []).filter((item) => item.name === name);
  requireValue(entries.length === 1 && typeof entries[0].value === "string" && !entries[0].valueFrom,
    "EXACT_LITERAL_CONFIG_REQUIRED");
  return entries[0];
}

export function planDefaultRunner(deployments, nextReference, operationID = randomUUID(), policy, target, sourcePolicies = [], runtimeSandboxAligned = false, contractWindow) {
  requirePublishedNodeReadback(policy, nextReference);
  requireValue(uuidPattern.test(operationID) && deployments.length === 2,
    "DEFAULT_RUNNER_INPUT_INVALID");
  const byName = new Map(deployments.map((item) => [item.metadata?.name, item]));
  requireValue(byName.size === 2, "DEFAULT_RUNNER_TARGETS_INVALID");
  const digest = nextReference.slice(nextReference.indexOf("@") + 1);
  const configs = [["runtime-controller", "RUNTIME_CONTROLLER_DEFAULT_ROLE_IMAGE_REFERENCE"], ["control-plane", "CONTROL_PLANE_DEFAULT_ROLE_IMAGE_REFERENCE"]];
  const operations = configs.map(([name, key]) => {
    const deployment = byName.get(name), container = application(deployment, target), sourcePolicy = sourcePolicies.find(item => item.metadata.name === container.env?.find(entry => entry.name === key)?.valueFrom?.configMapKeyRef?.name), current = policyEnvironmentValue(container, key, sourcePolicy);
    const currentDigest = /@(sha256:[a-f0-9]{64})$/.exec(current)?.[1];
    requireValue(currentDigest && current === runnerPullReference(policy.data, currentDigest), "CURRENT_DEFAULT_RUNNER_INVALID");
    if (name === "control-plane") requireValue(policyEnvironmentValue(container, "CONTROL_PLANE_TRUSTED_ROLE_BASE_DIGEST", policy) === digest, "RUNNER_NOT_TRUSTED_BY_CONTROL_PLANE");
    const after = structuredClone(deployment.spec), nextContainer = after.template.spec.containers.find((item) => item.name === name);
    const entry = nextContainer.env.find(item => item.name === key);
    if (entry.valueFrom) entry.valueFrom.configMapKeyRef.name = policy.metadata.name; else entry.value = nextReference;
    after.template.metadata.annotations = { ...(after.template.metadata.annotations ?? {}), [annotation]: operationID };
    let stabilizedAfter, stabilizedAfterSpecSHA256;
    if (name === "control-plane") {
      stabilizedAfter = structuredClone(after);
      stabilizedAfter.template.metadata.annotations[stabilizedAnnotation] = operationID;
      stabilizedAfterSpecSHA256 = fingerprint(stabilizedAfter);
    }
    return { name, key, uid: deployment.metadata.uid, resourceVersion: deployment.metadata.resourceVersion,
      beforeReference: current, afterReference: nextReference, ...(sourcePolicy ? {sourcePolicySHA256:fingerprint(sourcePolicy.data)} : {}), beforeSpecSHA256: fingerprint(deployment.spec), afterSpecSHA256: fingerprint(after), changed: current !== nextReference,
      patch: [{op:"test",path:"/metadata/uid",value:deployment.metadata.uid},{op:"test",path:"/metadata/resourceVersion",value:deployment.metadata.resourceVersion},{op:"replace",path:"/spec",value:after}],
      ...(stabilizedAfter ? { stabilizedAfter, stabilizedAfterSpecSHA256 } : {}) };
  });
  const [runtime, controlPlane] = operations;
  if (contractWindow || policy.metadata.annotations?.[contractAnnotation] !== undefined) {
    requireValue(/^[a-f0-9]{64}$/.test(contractWindow ?? "") && runtimeSandboxAligned === true &&
      policy.metadata.annotations?.[contractAnnotation] === policy.data.roleRuntimeContractSHA256 &&
      operations.every(item => !item.changed), "EXACT_DEFAULT_CONTRACT_PAIR_REQUIRED");
    const observed = operations.map(({patch, stabilizedAfter, stabilizedAfterSpecSHA256, ...item}) =>
      ({...item, afterSpecSHA256:item.beforeSpecSHA256, patch:[]}));
    return { version:1, kind:"DEFAULT_RUNNER_CONTRACT_READBACK", id:operationID, contractWindow, nextReference, operations:observed };
  }
  const samePredecessor = runtime.beforeReference === controlPlane.beforeReference;
  const runtimeAlreadyAligned = runtimeSandboxAligned === true && !runtime.changed && controlPlane.changed;
  requireValue((samePredecessor || runtimeAlreadyAligned) && operations.some((item) => item.changed), "DEFAULT_RUNNER_PREDECESSOR_MISMATCH");
  return { version:1, kind:"DEFAULT_RUNNER_TRANSITION", id:operationID, nextReference, operations };
}

export function requirePublishedNodeReadback(policy, nextReference) {
  requireValue(policy?.apiVersion === "v1" && policy.kind === "ConfigMap" && policy.metadata?.namespace === namespace &&
    policy.immutable === true && policy.metadata.labels?.["app.kubernetes.io/part-of"] === "kodex" &&
    policy.metadata.labels?.["kodex.dev/owner-intent"] === "true" && policy.data?.nodeReadbackImage === nextReference &&
    nextReference === runnerPullReference(policy.data, policy.data.trustedRoleBaseDigest),
  "RUNNER_NODE_READBACK_NOT_PUBLISHED");
}

export function requireRuntimeBinding(policy, binding, nextReference, resources) {
  requireValue(policy?.data?.nodeReadbackImage === nextReference &&
    nextReference === runnerPullReference(policy.data, policy.data.trustedRoleBaseDigest) &&
    binding?.apiVersion === "admissionregistration.k8s.io/v1" && binding.kind === "ValidatingAdmissionPolicyBinding" &&
    binding.metadata?.name === "runtime-role-pod-exact-secret-projection" &&
    binding.spec?.policyName === binding.metadata.name && binding.spec?.paramRef?.namespace === namespace &&
    (binding.spec?.paramRef?.name === policy.metadata?.name || resources && binding.spec?.paramRef?.name?.startsWith("kodex-provider-sandbox-")) && binding.spec?.paramRef?.parameterNotFoundAction === "Deny" &&
    fingerprint(binding.spec?.validationActions) === fingerprint(["Deny"]), "RUNTIME_BINDING_NOT_TRANSITIONED");
  // Тот же renderer проверяет source digest, проекцию, controller и закрытый binding.
  if (resources) {
    requireValue(resources.includes(policy) && resources.includes(binding), "RUNTIME_BINDING_NOT_TRANSITIONED");
    try {
      execFileSync("python3", [fileURLToPath(new URL("../install/provider_sandbox_profile.py", import.meta.url)), "--check-live"],
        { input: JSON.stringify(resources), encoding: "utf8", timeout: 10000, maxBuffer: 65536, stdio: ["pipe", "pipe", "pipe"] });
    } catch { throw new Error("RUNTIME_BINDING_NOT_TRANSITIONED"); }
  }
  return Boolean(resources && binding.spec.paramRef.name.startsWith("kodex-provider-sandbox-"));
}

function privateJSON(path) { const stat=lstatSync(path);requireValue(stat.isFile()&&stat.nlink===1&&(stat.mode&0o077)===0&&stat.size<8<<20,"PRIVATE_INPUT_REQUIRED");return JSON.parse(readFileSync(path,"utf8")); }

// Подтверждаем только то же закрытое окно, в котором CP уже получил пару
// образа и контракта, а RC принял её при переходе sandbox. Откат не лечим записью.
export function verifyContractWindow(bundle, policy, gateway, get, target) {
  requireStaging(gateway, target);
  const marker = JSON.parse(gateway.metadata.annotations?.["kodex.dev/runner-policy-maintenance"] ?? "null");
  const hash = fingerprint(bundle);
  requireValue(gateway.kind === "Deployment" && gateway.metadata.name === "control-api-gateway" &&
    gateway.spec.replicas === 0 && (gateway.status?.replicas ?? 0) === 0 && marker?.bundleSHA256 === hash &&
    bundle.previous.roleRuntimeContractSHA256 && bundle.previous.publications &&
    bundle.resources[0].metadata.name === policy.metadata.name &&
    fingerprint(bundle.resources[0].data) === fingerprint(policy.data) && policyDigest(policy.data) === policy.data.policySHA256 &&
    policy.metadata.annotations?.[contractAnnotation] === policy.data.roleRuntimeContractSHA256,
  "DEFAULT_CONTRACT_WINDOW_REQUIRED");
  pinRuntimeContract(structuredClone(bundle), get, target, bundle.previous.roleRuntimeContractSources, "open");
  return hash;
}

// Совпадение ссылки на образ не подтверждает UID, остальную спецификацию или завершающий проход Control Plane.
export function inspectDefaultRunner(saved, deployments, sourcePolicies = [], target) {
  requireValue(saved.kind === "DEFAULT_RUNNER_TRANSITION" && saved.operations.length === 2 &&
    deployments.length === 2 && new Set(deployments.map(item => item.metadata.name)).size === 2, "DEFAULT_RUNNER_TARGETS_INVALID");
  return deployments.map(deployment => {
    const expected = saved.operations.find(item => item.name === deployment.metadata.name);
    requireValue(expected && expected.afterReference === saved.nextReference, "DEFAULT_RUNNER_TARGETS_INVALID");
    const app = application(deployment, target);
    const reference = app.env?.find(entry => entry.name === expected.key)?.valueFrom?.configMapKeyRef;
    const source = sourcePolicies.find(item => item.metadata.name === reference?.name);
    const current = policyEnvironmentValue(app, expected.key, source);
    const name = expected.name, uid = deployment.metadata.uid, specSHA256 = fingerprint(deployment.spec);
    const final = !expected.changed ? expected.beforeSpecSHA256 :
      name === "control-plane" ? expected.stabilizedAfterSpecSHA256 : expected.afterSpecSHA256;
    let status = "DRIFT";
    if (uid === expected.uid) {
      if (specSHA256 === final && current === expected.afterReference) status = "NEW";
      else if (expected.changed && specSHA256 === expected.beforeSpecSHA256 && current === expected.beforeReference &&
        (!reference || expected.sourcePolicySHA256 === fingerprint(source.data))) status = "OLD";
    }
    return { name, uid, specSHA256, status };
  });
}

function main(args) {
  const command=args.shift(),options={};requireValue(["plan","apply","inspect"].includes(command),"INVALID_COMMAND");
  while(args.length){const key=args.shift();requireValue(/^--[a-z-]+$/.test(key??"")&&args.length&&!Object.hasOwn(options,key),"INVALID_ARGUMENTS");options[key]=args.shift();}
  const kubeconfig=options["--kubeconfig"];
  requireValue(typeof kubeconfig==="string"&&kubeconfig.startsWith("/")&&!/[\r\n\0]/.test(kubeconfig)&&
    lstatSync(kubeconfig).isFile()&&!lstatSync(kubeconfig).isSymbolicLink()&&realpathSync(kubeconfig)===kubeconfig,"EXACT_KUBECONFIG_REQUIRED");
  const context=options["--context"];requireValue(/^[A-Za-z0-9_.:@/-]{1,160}$/.test(context??"")&&!/prod/i.test(context),"STAGING_CONTEXT_REQUIRED");
  const transport=portableKubeconfig(kubeconfig,context);
  const kube=(argv,input)=>execFileSync("kubectl",["--kubeconfig",transport,"--context",context,"--request-timeout=30s",...argv],{input,encoding:"utf8",timeout:335000,maxBuffer:8<<20,stdio:[input?"pipe":"ignore","pipe","pipe"]});
  const get=(name)=>JSON.parse(kube(["-n",namespace,"get","deployment",name,"-o","json"]));
  const admissionController=get("image-admission-controller"), admissionApp=admissionController.spec.template.spec.containers.filter((item)=>item.name==="image-admission-controller");
  const policyEntries=admissionApp[0]?.env?.filter((item)=>item.name==="IMAGE_ADMISSION_CONTROLLER_POLICY_CONFIG_MAP")??[];
  requireValue(admissionApp.length===1&&policyEntries.length===1&&typeof policyEntries[0].value==="string"&&!policyEntries[0].valueFrom,"ACTIVE_RUNNER_POLICY_REQUIRED");
  const activePolicy=JSON.parse(kube(["-n",namespace,"get","configmap",policyEntries[0].value,"-o","json"]));
  const runtimeBinding=JSON.parse(kube(["get","validatingadmissionpolicybinding","runtime-role-pod-exact-secret-projection","-o","json"]));
  const runtimeResources = () => {
    const values = [activePolicy, runtimeBinding, admissionController, get("runtime-controller")];
    const reference = runtimeBinding.spec?.paramRef;
    requireValue(reference?.namespace === namespace && typeof reference.name === "string", "RUNTIME_BINDING_NOT_TRANSITIONED");
    if (reference.name !== activePolicy.metadata.name) values.push(JSON.parse(kube(["-n",namespace,"get","configmap",reference.name,"-o","json"])));
    return values;
  };
  const clusterUID=JSON.parse(kube(["get","namespace","kube-system","-o","json"])).metadata.uid, deployments=()=>[get("control-plane"),get("runtime-controller")];
  const portableTarget = options["--portable-target"] ? portableRunnerTarget(privateJSON(options["--portable-target"]), {
    context, clusterUID,
    namespaceUID: JSON.parse(kube(["get","namespace",namespace,"-o","json"])).metadata.uid,
    installation: JSON.parse(kube(["-n",namespace,"get","configmap","kodex-installation-profile","-o","json"])),
  }) : undefined;
  const sourcePolicies = () => {
    const names = new Set(deployments().flatMap(deployment => {
      const key = deployment.metadata.name === "control-plane" ? "CONTROL_PLANE_DEFAULT_ROLE_IMAGE_REFERENCE" : "RUNTIME_CONTROLLER_DEFAULT_ROLE_IMAGE_REFERENCE";
      return deployment.spec.template.spec.containers.filter(item=>item.name===deployment.metadata.name).flatMap(item=>(item.env??[]).filter(entry=>entry.name===key&&entry.valueFrom?.configMapKeyRef).map(entry=>entry.valueFrom.configMapKeyRef.name));
    }));
    return [...names].map(name=>JSON.parse(kube(["-n",namespace,"get","configmap",name,"-o","json"])));
  };
  const contractBundle = options["--contract-bundle"] ? privateJSON(options["--contract-bundle"]) : undefined;
  const extra = (portableTarget ? 1 : 0) + (contractBundle ? 1 : 0);
  const contractWindow = () => {
    if (!contractBundle && activePolicy.metadata.annotations?.[contractAnnotation] === undefined) return undefined;
    requireValue(contractBundle?.clusterUID === clusterUID && contractBundle.kubeconfig === kubeconfig &&
      contractBundle.portableTargetSHA256 === portableTarget?.digest &&
      contractBundle.namespaceUID === JSON.parse(kube(["get","namespace",namespace,"-o","json"])).metadata.uid,
    "DEFAULT_CONTRACT_WINDOW_REQUIRED");
    return verifyContractWindow(contractBundle, activePolicy, get("control-api-gateway"),
      (kind,name) => JSON.parse(kube(["-n",namespace,"get",kind,name,"-o","json"])), portableTarget);
  };
  if(command==="plan"){
    requireValue(options["--runner-reference"]&&options["--output"]&&Object.keys(options).length===4+extra,"PLAN_ARGUMENTS_INVALID");
    requirePublishedNodeReadback(activePolicy,options["--runner-reference"]);
    const runtimeSandboxAligned=requireRuntimeBinding(activePolicy,runtimeBinding,options["--runner-reference"],runtimeResources());
    const plan={...planDefaultRunner(deployments(),options["--runner-reference"],randomUUID(),activePolicy,portableTarget,sourcePolicies(),runtimeSandboxAligned,contractWindow()),context,kubeconfig,clusterUID,...(portableTarget?{portableTargetSHA256:portableTarget.digest}:{})};writeFileSync(options["--output"],`${JSON.stringify(plan)}\n`,{flag:"wx",mode:0o600});process.stdout.write(`${JSON.stringify({status:"PLANNED",id:plan.id,targets:plan.operations.filter(operation=>operation.changed).length})}\n`);return;
  }
  requireValue(options["--plan"]&&options["--evidence"]&&(command!=="apply"||options["--confirm"]===(portableTarget?"APPLY-PORTABLE-DEFAULT-RUNNER":"APPLY-STAGING-DEFAULT-RUNNER")),"OPERATION_ARGUMENTS_INVALID");
  const saved=privateJSON(options["--plan"]);requireValue(saved.context===context&&saved.kubeconfig===kubeconfig&&saved.clusterUID===clusterUID&&saved.portableTargetSHA256===portableTarget?.digest,"PLAN_SCOPE_CHANGED");
  requirePublishedNodeReadback(activePolicy,saved.nextReference);
  const runtimeSandboxAligned=requireRuntimeBinding(activePolicy,runtimeBinding,saved.nextReference,runtimeResources());
  if (contractBundle || saved.contractWindow || activePolicy.metadata.annotations?.[contractAnnotation] !== undefined) {
    const observed = planDefaultRunner(deployments(), saved.nextReference, saved.id, activePolicy, portableTarget,
      sourcePolicies(), runtimeSandboxAligned, contractWindow());
    requireValue(saved.kind === "DEFAULT_RUNNER_CONTRACT_READBACK" && observed.kind === saved.kind &&
      observed.contractWindow === saved.contractWindow && fingerprint(observed.operations) === fingerprint(saved.operations) &&
      Object.keys(options).length === (command === "inspect" ? 4 : 5) + extra &&
      (command !== "inspect" || !options["--confirm"]), "DEFAULT_CONTRACT_READBACK_CHANGED");
    const states = observed.operations.map(item => ({ name:item.name, uid:item.uid, specSHA256:item.beforeSpecSHA256, status:"NEW" }));
    const status = command === "inspect" ? "INSPECTED" : "PASS";
    const evidence = { at:new Date().toISOString(), id:observed.id, status, contractWindow:observed.contractWindow,
      nextReference:observed.nextReference, writes:0, states };
    const fd = openSync(options["--evidence"], "wx", 0o600);
    try { writeSync(fd, JSON.stringify(evidence) + "\n"); fsyncSync(fd); } finally { closeSync(fd); }
    process.stdout.write(JSON.stringify({status,id:observed.id,states,writes:0}) + "\n");
    return;
  }
  if(command==="inspect"){
    requireValue(!options["--confirm"]&&Object.keys(options).length===4+extra,"INSPECT_ARGUMENTS_INVALID");
    const states = inspectDefaultRunner(saved, deployments(), sourcePolicies(), portableTarget);
    writeFileSync(options["--evidence"],`${JSON.stringify({at:new Date().toISOString(),status:"INSPECTED",id:saved.id,states})}\n`,{flag:"wx",mode:0o600});process.stdout.write(`${JSON.stringify({status:"INSPECTED",id:saved.id,states})}\n`);return;
  }
  requireValue(Object.keys(options).length===5+extra,"APPLY_ARGUMENTS_INVALID");const current=planDefaultRunner(deployments(),saved.nextReference,saved.id,activePolicy,portableTarget,sourcePolicies(),runtimeSandboxAligned);requireValue(fingerprint(current.operations)===fingerprint(saved.operations),"PLAN_PRECONDITION_CHANGED");
  const fd=openSync(options["--evidence"],"wx",0o600),journal=(value)=>{writeSync(fd,`${JSON.stringify({at:new Date().toISOString(),id:saved.id,...value})}\n`);fsyncSync(fd);};
  try {
    applyDefaultRunner(saved, kube, get, journal);
    process.stdout.write(`${JSON.stringify({status:"PASS",id:saved.id})}\n`);
  } finally { closeSync(fd); }
}

export function applyDefaultRunner(saved, kube, get, journal) {
  const patch = (name, operations) => withPrivatePatchFile(operations,
    path => kube(["-n",namespace,"patch","deployment",name,"--type=json","--patch-file",path]));
  const wait = name => kube(["-n",namespace,"rollout","status",`deployment/${name}`,"--timeout=300s"]);
  try {
    for (const operation of saved.operations.filter(item => item.changed)) {
      const { name, uid } = operation;
      journal({status:"INTENT",target:name});
      patch(name,operation.patch);
      wait(name);
      const after = get(name);
      requireValue(after.metadata.uid === uid && fingerprint(after.spec) === operation.afterSpecSHA256,
        "TARGET_READBACK_MISMATCH");
      journal({status:"APPLIED",target:name});
      if (name === "control-plane") {
        journal({status:"STABILIZATION_INTENT",target:name});
        patch(name, [
          {op:"test",path:"/metadata/uid",value:uid},
          {op:"test",path:"/metadata/resourceVersion",value:after.metadata.resourceVersion},
          {op:"replace",path:"/spec",value:operation.stabilizedAfter},
        ]);
        wait(name);
        const stable = get(name);
        requireValue(stable.metadata.uid === uid && fingerprint(stable.spec) === operation.stabilizedAfterSpecSHA256,
          "STABILIZATION_READBACK_MISMATCH");
        journal({status:"STABILIZED",target:name});
      }
    }
    journal({status:"PASS",nextReference:saved.nextReference});
  } catch {
    journal({status:"UNKNOWN",code:"DEFAULT_RUNNER_TRANSITION_FAILED"});
    throw new Error("DEFAULT_RUNNER_TRANSITION_FAILED");
  }
}

if(process.argv[1]&&resolve(process.argv[1])===fileURLToPath(import.meta.url)){try{main(process.argv.slice(2));}catch(error){process.stderr.write(`${/^[A-Z_]+$/.test(error.message)?error.message:"DEFAULT_RUNNER_TRANSITION_FAILED"}\n`);process.exitCode=1;}}
