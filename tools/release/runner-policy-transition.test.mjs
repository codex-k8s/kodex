import { createHash } from "node:crypto";
import { test } from "node:test";
import assert from "node:assert/strict";
import { fingerprint } from "./scoped-release.mjs";
import { policyBase, policyDigest, preparePolicy, requireIdle, planBuildKitSpec, prepareBuildKitUpgrade, requireBuildKitDeployment, planDeployment, planBinding, planGatewayMaintenance, policyEnvironmentValue } from "./runner-policy-model.mjs";
import { planToolsMetadata } from "./policy-tools-metadata.mjs";
import { bootstrapDigests } from "./runner-policy-model.mjs";
import { confirmBuilderContinuation, inspectPolicyPhase, rolloutBudget, planReaderRecovery, requireCompatibleReaderBeforeMaintenance, requireDrainedInventory, samePlan } from "./runner-policy-transition.mjs";
import { mkdtempSync, writeFileSync, readFileSync, mkdirSync, rmSync, copyFileSync, symlinkSync, readdirSync } from "node:fs";
import { execFileSync, spawnSync } from "node:child_process";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const oldDigest = `sha256:${"1".repeat(64)}`, newDigest = `sha256:${"2".repeat(64)}`;
const readerImage = `registry.local.kodex/kodex/image-admission@sha256:${"3".repeat(64)}`;
const nextAdmissionImages = {
  toolsImage: `registry.example.test/kodex/tools@sha256:${"4".repeat(64)}`,
  admissionImage: `registry.example.test/kodex/admission@sha256:${"5".repeat(64)}`,
};
function metadata(name) { return { name, namespace: "kodex-system", uid: "11111111-1111-4111-8111-111111111111", resourceVersion: "19", generation: 2,
  labels: { "app.kubernetes.io/part-of": "kodex", "kodex.dev/local-profile": "hot-reload", "kodex.dev/owner-intent": "true" } }; }
test("compiled staging deployments retain exact policy transition while production remains denied", () => {
  const cp = deployment("control-plane");
  cp.metadata.labels["kodex.dev/local-profile"] = "stable";
  cp.metadata.labels["kodex.dev/environment"] = "staging";
  assert.equal(planDeployment(cp, prepared(), "control-plane").next.replicas, cp.spec.replicas);
  for (const environment of [undefined, "production"]) {
    const invalid = structuredClone(cp);
    invalid.metadata.labels["kodex.dev/environment"] = environment;
    assert.throws(() => planDeployment(invalid, prepared(), "control-plane"), /EXACT_STAGING_RESOURCE_REQUIRED/);
  }
  const controller = deployment("image-admission-controller");
  const stableReader = readerImage.replace("image-admission@", "image-admission-controller@");
  const next = planDeployment(controller, prepared(), "reader", stableReader).next;
  assert.equal(next.template.spec.containers.find(c => c.name === "image-admission-controller").image, stableReader);
  assert.throws(() => planDeployment(controller, prepared(), "reader", stableReader.replace("image-admission-controller@", "foreign@")), /EXACT_READER_IMAGE_REQUIRED/);
});

function fixtures() {
  const data = { toolsImage: `registry.example.test/kodex/tools@sha256:${"e".repeat(64)}`, policyRevision: "4", trustedRoleBaseDigest: oldDigest, trustedRoleBaseRepository: "registry/kodex/agent-runner",
    orchestrationRevision: "a".repeat(40), nodeReadbackImage: `pull.kodex.works/kodex/agent-runner@${oldDigest}`,pullRegistryHost:"pull.kodex.works",pullCredentialGeneration:"1", roleRuntimeContractRevision: "2", roleRuntimeContractSHA256: "e".repeat(64) };
  Object.assign(data, {
    frontendSHA256: "f".repeat(64),
    builderSHA256: "b".repeat(64),
    admissionImage: `registry.example.test/kodex/admission@sha256:${"a".repeat(64)}`,
    authorityImage: `registry.example.test/kodex/authority@sha256:${"b".repeat(64)}`,
    promotionRepository: "kodex-image-registry-promotion.kodex-system.svc.cluster.local:5003/kodex/roles",
    promotionEvidenceRepository: "kodex-image-registry-promotion.kodex-system.svc.cluster.local:5003/kodex/evidence",
    evidenceRepository: "kodex-image-registry-evidence.kodex-system.svc.cluster.local:5007/evidence/role-image-admission",
    promotedPullRepository: "pull.kodex.works/kodex/roles",
    requiredTools: "base64,cmp,cosign,grype,image-admission-bridge,image-tool-inventory-validator,image-vulnerability-report-validator,jq,regctl,sha256sum,syft,tr,wc",
    builderIdentity: "spiffe://kodex.local/ns/kodex-system/sa/role-image-builder",
    buildType: "https://github.com/moby/buildkit/blob/master/docs/attestations/slsa-definitions.md",
  });
  data.policySHA256 = policyDigest(data);
  const policy = { apiVersion: "v1", kind: "ConfigMap", metadata: { ...metadata(policyBase), annotations: { "kodex.dev/admission-tools-sha256": `sha256:${"e".repeat(64)}` } }, immutable: true, data };
  const parameters = { apiVersion: "supplychain.kodex.dev/v1alpha1", kind: "ImageAdmissionPolicyParameters", metadata: metadata(policyBase), spec: structuredClone(data) };
  const catalog = { apiVersion: "v1", kind: "ConfigMap", metadata: metadata("kodex-role-environments"), immutable:true, data: { "catalog.json": JSON.stringify({ schemaVersion: 1,
    context: { contextRef: "unchanged-exact-context" }, environments: [
      { key: "standard", available: true, baseImageReference: data.trustedRoleBaseRepository, baseImageDigest: oldDigest, publicBaseImage: `ghcr.io/codex-k8s/kodex/agent-runner@${oldDigest}`, baseDockerfile: { imageDigest: oldDigest } },
      { key: "documents", available: false, baseImageDigest: `sha256:${"0".repeat(64)}` },
    ] }) } };
  return { policy, parameters, catalog };
}
function prepared() { const f = fixtures(); return preparePolicy(f.policy, f.parameters, f.catalog, newDigest, undefined,
  `pull.kodex.works/kodex/agent-runner@${newDigest}`); }
function deployment(name) {
  const f = fixtures();
  if (name === "kodex-buildkit") {
    const buildkit = deployment("role-image-builder");
    buildkit.metadata = metadata(name);
    buildkit.spec.template.spec.serviceAccountName = name;
    buildkit.spec.template.spec.hostUsers = false;
    buildkit.spec.template.spec.containers = [{
      name: "buildkitd", image: `moby/buildkit:v0.30.0@sha256:${f.policy.data.builderSHA256}`,
      env: [["BASE_REPOSITORY", "trusted-role-base-repository"], ["BASE_DIGEST", "trusted-role-base-digest"],
        ["FRONTEND_SHA256", "frontend-sha256"]].map(([key, annotation]) => ({
        name: `KODEX_BUILDKIT_READINESS_${key}`,
        valueFrom: { fieldRef: { apiVersion: "v1", fieldPath: `metadata.annotations['kodex.dev/${annotation}']` } },
      })),
    }];
    return buildkit;
  }
  const env = name === "control-plane" ? [
    { name: "CONTROL_PLANE_IMAGE_POLICY_REVISION", value: "4" }, { name: "CONTROL_PLANE_IMAGE_POLICY_SHA256", value: f.policy.data.policySHA256 },
    { name: "CONTROL_PLANE_TRUSTED_ROLE_BASE_DIGEST", value: oldDigest }, { name: "CONTROL_PLANE_DEFAULT_ROLE_IMAGE_REFERENCE", value: f.policy.data.nodeReadbackImage },
  ] : name === "image-admission-controller" ? [{ name: "IMAGE_ADMISSION_CONTROLLER_POLICY_CONFIG_MAP", value: policyBase }] :
    name === "role-image-builder" ? ["REPOSITORY", "DIGEST"].map((suffix) => ({ name: `ROLE_IMAGE_BUILDER_TRUSTED_ROLE_BASE_${suffix}`,
      valueFrom: { fieldRef: { fieldPath: `metadata.annotations['kodex.dev/trusted-role-base-${suffix.toLowerCase()}']` } } })) : [];
  return { apiVersion: "apps/v1", kind: "Deployment", metadata: metadata(name), spec: { replicas: 1, strategy: { type: "Recreate" }, template: {
    metadata: { annotations: { "kodex.dev/trusted-role-base-repository": f.policy.data.trustedRoleBaseRepository,
      "kodex.dev/trusted-role-base-digest": oldDigest, "kodex.dev/frontend-sha256": f.policy.data.frontendSHA256 } },
    spec: { containers: [{ name, image: name === "image-admission-controller" ? readerImage : "old-exact-image", env }], initContainers: [{ name: "native-grant-agent", image: "old-security-image" }],
      volumes: [{ name: "role-environments", configMap: { name: "kodex-role-environments" } }, { name: "private", secret: { secretName: "unchanged" } }] },
  } }, status: { observedGeneration: 2, replicas: 1, updatedReplicas: 1, readyReplicas: 1, availableReplicas: 1 } };
}

test("new immutable policy preserves helper, contract, other catalog entries and predecessor", () => {
  const f = fixtures(), before = structuredClone(f), nextImage = `pull.kodex.works/kodex/agent-runner@${newDigest}`;
  const bundle = preparePolicy(f.policy, f.parameters, f.catalog, newDigest, undefined, nextImage);
  assert.deepEqual(f, before);
  assert.equal(bundle.resources[0].data.policyRevision, "5");
  assert.equal(bundle.resources[0].metadata.name, `${policyBase}-${bundle.resources[0].data.policySHA256.slice(0, 32)}`);
  assert.equal(policyDigest(bundle.resources[0].data), bundle.resources[0].data.policySHA256);
  assert.deepEqual(bundle.resources[1].spec, bundle.resources[0].data);
  assert.equal(bundle.resources[0].data.nodeReadbackImage, nextImage);
  for (const key of ["roleRuntimeContractRevision", "roleRuntimeContractSHA256", "orchestrationRevision"]) assert.equal(bundle.resources[0].data[key], f.policy.data[key]);
  const catalog = JSON.parse(bundle.resources[2].data["catalog.json"]), old = JSON.parse(f.catalog.data["catalog.json"]);
  assert.deepEqual(catalog.context, old.context); assert.deepEqual(catalog.environments[1], old.environments[1]);
  assert.equal(catalog.environments[0].baseDockerfile, undefined);
  assert.equal(catalog.environments[0].publicBaseImage, undefined);
  assert.equal(catalog.environments[0].baseImageDigest, newDigest); assert.equal(bundle.resources[2].immutable, true);
});

test("смена пары образов допуска закрепляет ревизию и сохраняет базовый runner", () => {
  const f = fixtures(), before = structuredClone(f);
  const prepare = images => preparePolicy(f.policy, f.parameters, f.catalog, oldDigest,
    undefined, undefined, undefined, images);
  const bundle = prepare(nextAdmissionImages);
  assert.deepEqual(f, before);
  const [policy, parameters, catalog] = bundle.resources;
  assert.deepEqual(parameters.spec, policy.data);
  assert.equal(policy.metadata.annotations["kodex.dev/admission-tools-sha256"], nextAdmissionImages.toolsImage.split("@")[1]);
  assert.equal(policy.data.policySHA256, policyDigest(policy.data));
  assert.deepEqual(Object.keys(f.policy.data).filter(key => policy.data[key] !== f.policy.data[key]).sort(),
    ["admissionImage", "policyRevision", "policySHA256", "toolsImage"]);
  assert.equal(catalog.metadata.name, f.catalog.metadata.name);
  assert.deepEqual(catalog.data, f.catalog.data);
  const scan = spawnSync("bash", [fileURLToPath(new URL("../render-image-admission-job.sh", import.meta.url)),
    "staging", `v20260908000000-${policy.data.orchestrationRevision}`, "scan"], {
    env: { PATH: process.env.PATH, IMAGE_ADMISSION_POLICY_JSON: JSON.stringify(policy) }, encoding: "utf8", timeout: 10000,
  });
  assert.equal(scan.status, 0, scan.stderr);
  assert.ok(scan.stdout.includes(`image: ${nextAdmissionImages.admissionImage}`));
  assert.ok(scan.stdout.includes(`ADMISSION_TOOLS_IMAGE, value: "${nextAdmissionImages.toolsImage}"`));
  for (const invalid of [
    { toolsImage: nextAdmissionImages.toolsImage },
    { admissionImage: nextAdmissionImages.admissionImage },
    { ...nextAdmissionImages, toolsImage: "registry.example.test/kodex/tools:latest" },
    { ...nextAdmissionImages, admissionImage: nextAdmissionImages.admissionImage.replace("kodex/admission", "foreign/admission") },
    { toolsImage: f.policy.data.toolsImage, admissionImage: f.policy.data.admissionImage },
  ]) assert.throws(() => prepare(invalid), /NEW_EXACT_ADMISSION_IMAGE_PAIR_REQUIRED/);
});

test("published runner can become the exact node readback image in a new policy revision", () => {
  const f = fixtures(), image = `pull.kodex.works/kodex/agent-runner@${newDigest}`;
  const bundle = preparePolicy(f.policy, f.parameters, f.catalog, newDigest, undefined, image);
  assert.equal(bundle.resources[0].data.nodeReadbackImage, image);
  assert.equal(bundle.resources[0].data.trustedRoleBaseDigest, newDigest);
  assert.deepEqual(bundle.resources[1].spec, bundle.resources[0].data);
  assert.throws(() => preparePolicy(f.policy, f.parameters, f.catalog, newDigest, undefined,
    `pull.kodex.works/kodex/agent-runner@${oldDigest}`), /NODE_READBACK/);
  assert.throws(() => preparePolicy(f.policy, f.parameters, f.catalog, newDigest), /NODE_READBACK/);
  assert.throws(() => preparePolicy(f.policy, f.parameters, f.catalog, newDigest, undefined,
    `registry.local.kodex/kodex/agent-runner@${newDigest}`), /NODE_READBACK/);
});
test("same-digest forward policy corrects only node public repository from actual pull host and preserves catalog/security pins",()=>{
 const f=fixtures(),host="pull.kodex.127.0.0.2.nip.io";
 Object.assign(f.policy.data,{pullRegistryHost:host,promotedPullRepository:`${host}/kodex/roles`});
 f.policy.data.policySHA256=policyDigest(f.policy.data);f.parameters.spec=structuredClone(f.policy.data);
 const before=structuredClone(f),target=`${host}/kodex/agent-runner@${oldDigest}`;
 const bundle=preparePolicy(f.policy,f.parameters,f.catalog,oldDigest,undefined,target);
 assert.deepEqual(f,before);assert.deepEqual(bundle.resources[2].data,f.catalog.data);
 assert.equal(bundle.resources[2].metadata.name,f.catalog.metadata.name);
 assert.equal(bundle.resources[0].data.trustedRoleBaseDigest,oldDigest);
 assert.equal(bundle.resources[0].data.policyRevision,"5");assert.equal(bundle.resources[0].data.nodeReadbackImage,target);
 const changed=Object.keys(f.policy.data).filter(key=>bundle.resources[0].data[key]!==f.policy.data[key]).sort();
 assert.deepEqual(changed,["nodeReadbackImage","policyRevision","policySHA256"]);
 for(const invalid of [`pull.kodex.works/kodex/agent-runner@${oldDigest}`,`foreign.example.invalid/kodex/agent-runner@${oldDigest}`,
  `kodex-image-registry.kodex-system.svc.cluster.local:5000/kodex/agent-runner@${oldDigest}`,
  `${host}/kodex/roles@${oldDigest}`,`${host}/kodex/agent-runner@${newDigest}`]){
  assert.throws(()=>preparePolicy(f.policy,f.parameters,f.catalog,oldDigest,undefined,invalid),/NEW_EXACT_NODE_READBACK_IMAGE_REQUIRED/);
 }
});
test("policy-derived pull repository rejects missing, malformed, credentials-bearing host and inconsistent published repository",()=>{
 for(const change of [
  data=>delete data.pullRegistryHost,
  data=>data.pullRegistryHost="https://pull.kodex.works",
  data=>data.pullRegistryHost="user:password@pull.kodex.works",
  data=>data.pullRegistryHost="*.kodex.works",
  data=>data.pullRegistryHost="pull.kodex.works:5000",
  data=>data.promotedPullRepository="foreign.invalid/kodex/roles",
  data=>data.pullCredentialGeneration="0",
 ]){
  const f=fixtures();change(f.policy.data);f.policy.data.policySHA256=policyDigest(f.policy.data);f.parameters.spec=structuredClone(f.policy.data);
  assert.throws(()=>preparePolicy(f.policy,f.parameters,f.catalog,newDigest,undefined,`pull.kodex.works/kodex/agent-runner@${newDigest}`),/POLICY_RUNNER_PULL_REPOSITORY_INVALID/);
 }
});

test("policy corruption, unexpected owner, same base and parameter drift fail closed", () => {
  for (const mutate of [
    (f) => { f.policy.immutable = false; }, (f) => { f.policy.metadata.namespace = "foreign"; },
    (f) => { f.policy.metadata.labels["kodex.dev/owner-intent"] = "false"; },
    (f) => { f.parameters.spec.policyRevision = "7"; }, (f) => { f.policy.data.trustedRoleBaseDigest = newDigest; },
    (f) => { f.catalog.data["extra"] = "unexpected"; },
  ]) { const f = fixtures(); mutate(f); assert.throws(() => preparePolicy(f.policy, f.parameters, f.catalog, newDigest, undefined,
    `pull.kodex.works/kodex/agent-runner@${newDigest}`)); }
  const f = fixtures(); assert.throws(() => preparePolicy(f.policy, f.parameters, f.catalog, oldDigest));
  assert.throws(() => policyDigest({ foreign: "non-ascii: Я" }));
});

test("consumer updates preserve old default, sidecars, references and exact CAS", () => {
  const bundle = prepared();
  for (const name of ["control-plane", "role-image-builder"]) {
    const d = deployment(name), original = structuredClone(d), change = planDeployment(d, bundle, name, readerImage);
    assert.deepEqual(d, original); assert.deepEqual(change.next.template.spec.initContainers, d.spec.template.spec.initContainers);
    assert.deepEqual(change.next.template.spec.volumes[1], d.spec.template.spec.volumes[1]);
    assert.equal(change.next.template.spec.containers[0].image, d.spec.template.spec.containers[0].image);
    assert.deepEqual(change.patch.slice(0, 2).map((entry) => entry.path), ["/metadata/uid", "/metadata/resourceVersion"]);
    if (name === "control-plane") assert.equal(change.next.template.spec.containers[0].env.find((entry) => entry.name === "CONTROL_PLANE_DEFAULT_ROLE_IMAGE_REFERENCE").value, fixtures().policy.data.nodeReadbackImage);
  }
  const bad = deployment("control-plane"); bad.status.readyReplicas = 0;
  assert.throws(() => planDeployment(bad, bundle, "control-plane", readerImage), /HEALTHY/);
  const builder = deployment("role-image-builder");
  builder.spec.template.metadata.annotations["kodex.dev/frontend-sha256"] = "0".repeat(64);
  assert.throws(() => planDeployment(builder, bundle, "role-image-builder", readerImage), /BUILDER_FRONTEND_MISMATCH/);
});

test("BuildKit переключает только закрепление базового образа и повторно принимает подтверждённое состояние", () => {
  const prior = fixtures().policy, next = prepared().resources[0];
  const deploymentBefore = deployment("kodex-buildkit");
  const expected = structuredClone(deploymentBefore);
  expected.spec.template.metadata.annotations["kodex.dev/trusted-role-base-digest"] = newDigest;
  assert.deepEqual(planBuildKitSpec(deploymentBefore, prior, next), expected.spec);
  assert.notDeepEqual(deploymentBefore.spec, expected.spec);
  assert.deepEqual(planBuildKitSpec(expected, prior, next), expected.spec);
  assert.deepEqual(planBuildKitSpec(deploymentBefore, prior, prior), deploymentBefore.spec);
});

test("BuildKit отклоняет несовпадающий pin, проекцию и неготовый rollout", () => {
  const prior = fixtures().policy, next = prepared().resources[0];
  for (const [tamper, code] of [
    [d => { d.spec.template.metadata.annotations["kodex.dev/trusted-role-base-digest"] = "sha256:" + "9".repeat(64); }, /BASE_PROJECTION/],
    [d => { d.spec.template.metadata.annotations["kodex.dev/trusted-role-base-repository"] = "foreign.example.invalid/kodex/agent-runner"; }, /BASE_PROJECTION/],
    [d => { d.spec.template.metadata.annotations["kodex.dev/frontend-sha256"] = "0".repeat(64); }, /BASE_PROJECTION/],
    [d => { delete d.spec.template.spec.containers[0].env[1].valueFrom; }, /DOWNWARD_CONFIG/],
    [d => { d.spec.template.spec.containers[0].image = d.spec.template.spec.containers[0].image.replace(/b{64}$/, "9".repeat(64)); }, /EXACT_BUILDKIT/],
    [d => { d.status.availableReplicas = 0; }, /HEALTHY_ROLLOUT/],
    [d => { d.spec.template.spec.hostUsers = true; }, /EXACT_BUILDKIT/],
  ]) {
    const d = deployment("kodex-buildkit");
    tamper(d);
    assert.throws(() => planBuildKitSpec(d, prior, next), code);
  }
  assert.throws(() => planBuildKitSpec(deployment("kodex-buildkit"), next, next), /BASE_PROJECTION/);
});

test("обновление BuildKit закрепляет точные образы и все поддержанные источники настройки клиента", () => {
  const { policy, parameters, catalog } = fixtures();
  const nextDigest = "d".repeat(64);
  const daemonImage = `moby/buildkit:v0.35.1@sha256:${nextDigest}`;
  const workerRepository = "registry.local.kodex/kodex/role-image-builder";
  const workerImage = `${workerRepository}@sha256:${"5".repeat(64)}`;
  const builderKey = "ROLE_IMAGE_BUILDER_EXPECTED_BUILDER_SHA256";
  for (const source of ["envFrom", "literal", "policy"]) {
    const daemon = deployment("kodex-buildkit"), worker = deployment("role-image-builder");
    worker.metadata.uid = "22222222-2222-4222-8222-222222222222";
    const app = worker.spec.template.spec.containers[0];
    app.image = `${workerRepository}@sha256:${"6".repeat(64)}`;
    app.envFrom = [{configMapRef:{name:"role-image-builder-runtime"}}];
    const runtimeConfig = { kind:"ConfigMap", metadata:metadata("role-image-builder-runtime"),
      data:{[builderKey]:policy.data.builderSHA256} };
    if (source === "literal") app.env.push({ name:builderKey, value:policy.data.builderSHA256 });
    if (source === "policy") app.env.push({ name:builderKey,
      valueFrom:{configMapKeyRef:{name:policyBase,key:"builderSHA256"}} });
    const bundle = preparePolicy(policy, parameters, catalog, oldDigest, undefined, undefined, undefined, {}, daemonImage);
    bundle.buildKit = prepareBuildKitUpgrade(policy, bundle, daemon, worker, daemonImage, workerImage, runtimeConfig);
    const { daemon:daemonPin, worker:workerPin } = bundle.buildKit;
    const newPolicy = bundle.resources[0];
    assert.equal(newPolicy.data.builderSHA256, nextDigest);
    assert.equal(newPolicy.data.trustedRoleBaseDigest, oldDigest);
    assert.equal(Boolean(bundle.buildKit.legacyConfig), source === "envFrom");

    requireBuildKitDeployment(daemon, daemonPin, "previous");
    requireBuildKitDeployment(worker, workerPin, "previous");
    daemon.spec = planBuildKitSpec(daemon, policy, newPolicy, undefined, daemonImage);
    requireBuildKitDeployment(daemon, daemonPin, "next");
    assert.throws(() => requireBuildKitDeployment(worker, workerPin, "next"), /BUILDKIT_UPGRADE_DEPLOYMENT_CHANGED/);
    worker.spec = planDeployment(worker, bundle, "role-image-builder", readerImage).next;
    requireBuildKitDeployment(worker, workerPin, "next");
    const switched = worker.spec.template.spec.containers[0];
    assert.equal(switched.image, workerImage);
    assert.deepEqual(switched.envFrom, app.envFrom);
    const expected = source === "literal" ? {name:builderKey,value:nextDigest} :
      {name:builderKey,valueFrom:{configMapKeyRef:{name:newPolicy.metadata.name,key:"builderSHA256"}}};
    assert.deepEqual(switched.env.find(entry => entry.name === builderKey), expected);
    assert.deepEqual(planDeployment(worker, bundle, "role-image-builder", readerImage).next, worker.spec);
    assert.deepEqual(planBuildKitSpec(daemon, policy, newPolicy, undefined, daemonImage), daemon.spec);
    const drift = structuredClone(worker);
    drift.spec.template.spec.containers[0].env.find(entry => entry.name === builderKey).value = "0".repeat(64);
    assert.throws(() => requireBuildKitDeployment(drift, workerPin, "either"), /BUILDKIT_UPGRADE_DEPLOYMENT_CHANGED/);
    assert.throws(() => requireBuildKitDeployment({...worker,metadata:{...worker.metadata,uid:daemon.metadata.uid}},
      workerPin, "next"), /BUILDKIT_UPGRADE_DEPLOYMENT_CHANGED/);
  }
});

test("план BuildKit требует прежнюю настройку и новый образ клиента из того же репозитория", () => {
  const { policy, parameters, catalog } = fixtures();
  const daemon = deployment("kodex-buildkit"), worker = deployment("role-image-builder");
  const daemonImage = `moby/buildkit:v0.35.1@sha256:${"d".repeat(64)}`;
  const workerRepository = "registry.local.kodex/kodex/role-image-builder";
  const workerImage = `${workerRepository}@sha256:${"5".repeat(64)}`;
  worker.spec.template.spec.containers[0].image = `${workerRepository}@sha256:${"6".repeat(64)}`;
  worker.spec.template.spec.containers[0].envFrom = [{configMapRef:{name:"role-image-builder-runtime"}}];
  const config = { kind:"ConfigMap", metadata:metadata("role-image-builder-runtime"),
    data:{ROLE_IMAGE_BUILDER_EXPECTED_BUILDER_SHA256:"0".repeat(64)} };
  const bundle = preparePolicy(policy, parameters, catalog, oldDigest, undefined, undefined, undefined, {}, daemonImage);
  assert.throws(() => prepareBuildKitUpgrade(policy, bundle, daemon, worker, daemonImage, workerImage, config),
    /EXACT_BUILDER_CONFIG_SOURCE_REQUIRED/);
  assert.throws(() => prepareBuildKitUpgrade(policy, bundle, daemon, worker, daemonImage,
    workerImage.replace("registry.local.kodex", "foreign.example.invalid"), config), /EXACT_BUILDER_IMAGE_PAIR_REQUIRED/);
  assert.throws(() => preparePolicy(policy, parameters, catalog, oldDigest, undefined, undefined, undefined, {},
    daemonImage.replace("moby/buildkit", "foreign.example.invalid/buildkit")), /NEW_EXACT_BUILDKIT_IMAGE_REQUIRED/);
});

test("reader pause and policy switch cannot silently resume old binary or old configuration", () => {
  const bundle = prepared(), d = deployment("image-admission-controller");
  assert.throws(() => planDeployment(d, bundle, "controller", readerImage));
  d.spec = planDeployment(d, bundle, "reader", readerImage).next;
  const repeated = planDeployment(d, bundle, "reader", readerImage);
  assert.deepEqual(repeated.next, d.spec);
  assert.throws(() => planDeployment(d, bundle, "resume", readerImage));
  d.spec = planDeployment(d, bundle, "controller", readerImage).next;
  d.spec = planDeployment(d, bundle, "resume", readerImage).next;
  assert.equal(d.spec.template.spec.containers[0].env.find((entry) => entry.name === "IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS").value, "false");
});

test("reader принимает точный paused handoff после quiesce и закрыто отклоняет неоднозначный флаг", () => {
  const bundle = prepared(), paused = deployment("image-admission-controller");
  paused.spec.template.spec.containers[0].env.push({ name: "IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS", value: "true" });
  const change = planDeployment(paused, bundle, "reader", readerImage);
  assert.equal(change.next.template.spec.containers[0].env.find((entry) => entry.name === "IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS").value, "true");
  assert.equal(change.next.template.spec.containers[0].image, readerImage);

  const valueFrom = structuredClone(paused);
  valueFrom.spec.template.spec.containers[0].env[0] = { name: "IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS", valueFrom: { fieldRef: { fieldPath: "metadata.name" } } };
  assert.throws(() => planDeployment(valueFrom, bundle, "reader", readerImage), /READER_TRANSITION_STATE_REJECTED/);
  const duplicate = structuredClone(paused);
  duplicate.spec.template.spec.containers[0].env.push({ name: "IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS", value: "true" });
  assert.throws(() => planDeployment(duplicate, bundle, "reader", readerImage), /READER_TRANSITION_STATE_REJECTED/);
});

test("binding preserves Deny and adds only exact revision read names, including partial readback", () => {
  const bundle = prepared();
  const binding = { kind: "ValidatingAdmissionPolicyBinding", metadata: metadata("kodex-image-admission-controller-jobs"), spec: {
    policyName: "kodex-image-admission-controller-jobs", paramRef: { name: policyBase, namespace: "kodex-system", parameterNotFoundAction: "Deny" }, validationActions: ["Deny"] } };
  const role = { kind: "Role", metadata: metadata("image-admission-controller"), rules: ["configmaps", "imageadmissionpolicyparameters"].map((resource) => ({ resources: [resource], verbs: ["get"], resourceNames: [policyBase] })) };
  const result = planBinding(binding, role, bundle);
  assert.equal(result.spec.paramRef.parameterNotFoundAction, "Deny");
  assert.deepEqual(result.rules[0].resourceNames, [policyBase, bundle.resources[0].metadata.name]);
  role.rules = result.rules;
  assert.deepEqual(planBinding(binding, role, bundle), result);
  binding.spec.paramRef.parameterNotFoundAction = "Allow";
  assert.throws(() => planBinding(binding, role, bundle));
});

test("fresh idle preflight rejects pending work, stale snapshot and absent counts", () => {
  const at = "2026-09-08T10:00:00Z", now = Date.parse(at);
  const state = { at, openBuilds: 0, pendingAdmissions: 0, pendingPromotions: 0, activeRuntimeRuns: 0, claimedRuntimeLeases: 0, promotedArtifactCount: 4, promotedPinsSHA256: "a".repeat(64) };
  requireIdle(state, now);
  for (const key of ["openBuilds", "pendingAdmissions", "pendingPromotions", "activeRuntimeRuns", "claimedRuntimeLeases"]) {
    assert.throws(() => requireIdle({ ...state, [key]: 1 }, now)); assert.throws(() => requireIdle({ ...state, [key]: undefined }, now));
  }
  assert.throws(() => requireIdle(state, now + 30_001));
});

test("maintenance records exact replica count, preserves template and rejects another operation", () => {
  const d = deployment("control-api-gateway"), sha = fingerprint(prepared());
  d.spec.replicas = 2; d.status.availableReplicas = 2;
  const stopped = planGatewayMaintenance(d, sha);
  assert.equal(stopped.spec.replicas, 0); assert.deepEqual(stopped.spec.template, d.spec.template);
  d.spec = stopped.spec; d.metadata.annotations = stopped.annotations; d.status.replicas = 0;
  assert.throws(() => planGatewayMaintenance(d, sha)); assert.throws(() => planGatewayMaintenance(d, "f".repeat(64), true));
  const resumed = planGatewayMaintenance(d, sha, true); assert.equal(resumed.spec.replicas, 2); assert.deepEqual(resumed.annotations, {});
});

test("saved plan cannot survive another resourceVersion, operation, cluster or pinned history", () => {
  const plan = { version: 1, context: "default", clusterUID: "cluster", namespaceUID: "namespace", bundleSHA256: "a".repeat(64), phase: "resources", readerImage,
    operations: [{ type: "patch", resourceVersion: "7" }], guards: { promotedPinsSHA256: "b".repeat(64) } };
  samePlan(plan, structuredClone(plan));
  for (const mutate of [(p) => { p.kubeconfig = "/other/config"; }, (p) => { p.clusterUID = "other"; }, (p) => { p.operations[0].resourceVersion = "8"; }, (p) => { p.guards.promotedPinsSHA256 = "c".repeat(64); }]) {
    const changed = structuredClone(plan); mutate(changed); assert.throws(() => samePlan(plan, changed));
  }
});

test("После BuildKit меняется только версия CAS неизменного готового сервиса сборки", () => {
  const builder = deployment("role-image-builder"), buildkit = deployment("kodex-buildkit");
  const guard = resource => ({ uid: resource.metadata.uid, spec: fingerprint(resource.spec) });
  const operation = resource => {
    const next = { ...resource.spec, minReadySeconds: 30 };
    return { type: "patch", kind: "Deployment", field: "spec", name: resource.metadata.name, uid: resource.metadata.uid,
      afterSHA256: fingerprint(next), patch: [
        {op:"test", path:"/metadata/uid", value:resource.metadata.uid},
        {op:"test", path:"/metadata/resourceVersion", value:resource.metadata.resourceVersion},
        {op:"replace", path:"/spec", value:next},
      ] };
  };
  const saved = { version: 1, phase: "role-image-builder", context: "default", clusterUID: "cluster", namespaceUID: "namespace",
    portableTargetSHA256: "a".repeat(64), bundleSHA256: "b".repeat(64), readerImage,
    guards: { buildkit: guard(buildkit), builder: guard(builder), binding: {spec: "closed"}, publicationSHA256: "c".repeat(64) },
    operations: [operation(buildkit), operation(builder)] };
  const original = fingerprint(saved), initial = { builder, policyUIDs: ["policy", "parameters", "catalog"] };
  const current = structuredClone(saved);
  current.guards.buildkit.spec = current.operations.shift().afterSHA256;
  current.operations[0].patch[1].value = "20";
  const fresh = { current, cp: deployment("control-plane"), controller: deployment("image-admission-controller"),
    buildkit, builder: structuredClone(builder), policyUIDs: initial.policyUIDs };
  fresh.builder.metadata.resourceVersion = "20";
  const latest = structuredClone(fresh.builder);
  latest.metadata.resourceVersion = "21";
  latest.metadata.managedFields = [{subresource:"status", manager:"controller"}];
  const result = confirmBuilderContinuation(saved, initial, fresh, latest);
  assert.equal(result.patch[1].value, "21");
  assert.equal(result.proof.casResourceVersion, "21");
  assert.equal(result.proof.planSHA256, original);
  assert.equal(fingerprint(saved), original);
  assert.equal(current.operations[0].patch[1].value, "20");
  for (const change of [
    state => state.current.context = "other", state => state.current.clusterUID = "other",
    state => state.current.namespaceUID = "other", state => state.current.bundleSHA256 = "other",
    state => state.current.portableTargetSHA256 = "other", state => state.current.guards.publicationSHA256 = "other",
    state => state.current.guards.binding.spec = "other", state => state.current.guards.buildkit.spec = "other",
    state => state.current.operations[0].patch[2].value.minReadySeconds++,
    state => state.current.operations[0].patch[0].value = "other", state => state.current.operations.push(operation(builder)),
    state => state.current.operations.pop(), state => state.policyUIDs[0] = "other",
    state => state.buildkit.status.availableReplicas = 0, state => state.builder.status.readyReplicas = 0,
    state => state.controller.status.terminatingReplicas = 1, state => state.cp.status.observedGeneration--,
  ]) {
    const changed = structuredClone(fresh);
    change(changed);
    assert.throws(() => confirmBuilderContinuation(saved, initial, changed, latest),
      /BUILDER_CONTINUATION_CHANGED|PLAN_PRECONDITION_CHANGED/);
  }
  for (const change of [
    worker => worker.metadata.uid = "other", worker => worker.metadata.generation++,
    worker => worker.metadata.deletionTimestamp = "2026-01-01T00:00:00Z",
    worker => worker.metadata.annotations = { other: "change" },
    worker => worker.metadata.managedFields[0].subresource = "scale",
    worker => worker.metadata.resourceVersion = "", worker => worker.spec.strategy.type = "RollingUpdate",
    worker => worker.status.observedGeneration--, worker => worker.status.unavailableReplicas = 1,
  ]) {
    const changed = structuredClone(latest);
    change(changed);
    assert.throws(() => confirmBuilderContinuation(saved, initial, fresh, changed), /BUILDER_CONTINUATION_CHANGED/);
  }
});

test("reader сначала закрывает новые циклы, а resources ждёт полного drain", () => {
  assert.doesNotThrow(() => requireDrainedInventory("reader", 2, 1));
  assert.throws(() => requireDrainedInventory("resources", 1, 0), /PAUSED_COMPATIBLE_IDLE_READER_REQUIRED/);
  assert.throws(() => requireDrainedInventory("resources", 0, 1), /PAUSED_COMPATIBLE_IDLE_READER_REQUIRED/);
  assert.doesNotThrow(() => requireDrainedInventory("resources", 0, 0));
});

test("maintenance принимает только уже Ready reader, а UNKNOWN имеет точный CAS recovery", () => {
  const current = deployment("image-admission-controller");
  current.spec.template.spec.containers[0].image = readerImage;
  requireCompatibleReaderBeforeMaintenance(current, readerImage);
  assert.throws(() => requireCompatibleReaderBeforeMaintenance(current, `registry.local.kodex/kodex/image-admission@sha256:${"4".repeat(64)}`),
    /CURRENT_READY_READER_IMAGE_REQUIRED/);
  const unavailable = structuredClone(current); unavailable.status.availableReplicas = 0;
  assert.throws(() => requireCompatibleReaderBeforeMaintenance(unavailable, readerImage), /CURRENT_READY_READER_IMAGE_REQUIRED/);

  current.spec.template.spec.containers[0].env.push({ name: "IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS", value: "true" });
  current.status.availableReplicas = 0;
  const failed = { version: 1, id: "attempt-1", context: "default", clusterUID: "cluster", namespaceUID: "namespace",
    phase: "reader", bundleSHA256: "a".repeat(64), readerImage, operations: [{ type: "patch", kind: "Deployment",
      name: "image-admission-controller", field: "spec", uid: current.metadata.uid, afterSHA256: fingerprint(current.spec) }] };
  const evidence = [{ id: failed.id, phase: "reader", status: "INTENT", name: "image-admission-controller" },
    { id: failed.id, phase: "reader", status: "UNKNOWN" }];
  const recoveryImage = `registry.local.kodex/kodex/image-admission@sha256:${"5".repeat(64)}`;
  const recovery = planReaderRecovery(current, failed, evidence, recoveryImage, "https://github.com/codex-k8s/kodex/issues/1648");
  assert.equal(recovery.before.template.spec.containers[0].image, readerImage);
  assert.equal(recovery.after.template.spec.containers[0].image, recoveryImage);
  assert.equal(recovery.after.template.spec.containers[0].env.find((entry) => entry.name === "IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS").value, "true");
  assert.throws(() => planReaderRecovery(current, failed, evidence.slice(0, 1), recoveryImage,
    "https://github.com/codex-k8s/kodex/issues/1648"), /READER_RECOVERY_UNKNOWN_REQUIRED/);
});

// Изолированный Git без рабочего дерева и ссылок. Схема берётся только из
// зафиксированного объекта, а не из файлов проекта или произвольного пути.
function contractFixture(directory, objects, f) {
  const release = join(directory, "tools/release");
  mkdirSync(release, { recursive: true });
  const cli = join(release, "runner-policy-transition.mjs");
  copyFileSync(new URL("./runner-policy-transition.mjs", import.meta.url), cli);
  for (const name of ["migration-owner-database.mjs", "portable-runner-target.mjs", "scoped-release.mjs", "portable-kubernetes-transport.mjs",
    "runner-policy-model.mjs", "role-base-source.py", "runner-policy-readback.sql"]) {
    symlinkSync(new URL("./" + name, import.meta.url), join(release, name));
  }
  const git = (args, input) => execFileSync("git", args, { cwd: directory, input, encoding: "utf8",
    env: { PATH: process.env.PATH, HOME: directory, GIT_CONFIG_NOSYSTEM: "1" } }).trim();
  git(["init", "--bare", "--quiet", "."]);
  const dockerfile = "FROM scratch AS full-runtime\n";
  const schema = { properties: { schema: { const: "kodex.agent-runner-input.v10" } },
    $id: "urn:kodex:contract:runtime:agent-runner-input:v10" };
  for (const [path, content] of [["services/jobs/agent-runner/Dockerfile", dockerfile],
    ["contracts/runtime-controller/v10/agent-runner-input.schema.json", JSON.stringify(schema, null, 2)]]) {
    const blob = git(["hash-object", "-w", "--stdin"], content);
    git(["update-index", "--add", "--cacheinfo", "100644", blob, path]);
  }
  const tree = git(["write-tree"]);
  const person = "Fixture <fixture@example.invalid> 1700000000 +0000";
  const sourceRevision = git(["hash-object", "-t", "commit", "-w", "--stdin"],
    "tree " + tree + "\nauthor " + person + "\ncommitter " + person + "\n\nfixture\n");
  const pin = join(directory, "source.json");
  writeFileSync(pin, JSON.stringify({ imageDigest: newDigest, sourceRevision, target: "full-runtime",
    dockerfileSha256: createHash("sha256").update(dockerfile).digest("hex") }), {mode:0o600});
  const digest = createHash("sha256").update(JSON.stringify({ $id: schema.$id, properties: schema.properties })+"\n").digest("hex");
  const data = f.policy.data;
  data.policyRevision = "25";
  data.roleRuntimeContractRevision = "5";
  data.policySHA256 = policyDigest(data);
  f.parameters.spec = structuredClone(data);
  const historical = structuredClone(f.policy);
  historical.data.policyRevision = "1";
  historical.data.policySHA256 = policyDigest(historical.data);
  const installed = policyBase + "-" + data.policySHA256.slice(0,32);
  f.policy.metadata.name = f.parameters.metadata.name = installed;
  objects.find(o => o.kind === "ValidatingAdmissionPolicyBinding").spec.paramRef.name = installed;
  objects.find(o => o.kind === "Deployment" && o.metadata.name === "image-admission-controller")
    .spec.template.spec.containers[0].env[0].value = installed;
  objects.find(o => o.kind === "Role").rules.forEach(rule => {rule.resourceNames = [installed];});
  objects.push(historical, deployment("runtime-controller"));
  for (const name of ["control-plane", "role-image-builder", "runtime-controller"]) {
    const app = objects.find(o => o.metadata.name === name).spec.template.spec.containers[0];
    if (name === "control-plane") app.env = app.env.filter(entry => entry.name !== "CONTROL_PLANE_DEFAULT_ROLE_IMAGE_REFERENCE");
    if (name !== "role-image-builder") app.env.push({
      name:name.toUpperCase().replaceAll("-", "_") + "_DEFAULT_ROLE_IMAGE_REFERENCE",
      valueFrom:{configMapKeyRef:{key:"nodeReadbackImage",name:installed}}});
    for (const [suffix, key] of [["REVISION", "roleRuntimeContractRevision"], ["SHA256", "roleRuntimeContractSHA256"]]) {
      const env = name.toUpperCase().replaceAll("-", "_") + "_ROLE_RUNTIME_CONTRACT_" + suffix;
      app.env.push({name:env, valueFrom:{configMapKeyRef:{key,name:historical.metadata.name}}});
    }
  }
  return {cli, pin, digest};
}

for (const [issuerOnly, portable, builderAndAdmission, contract] of [[false,false,false],[true,false,false],[false,true,false],[false,true,true],[false,true,false,true]]) test("публичный CLI: упорядоченный переход, predecessor и UNKNOWN: "+(contract?"контракт runner":builderAndAdmission?"BuildKit и образы допуска":portable?"portable":issuerOnly?"issuer":"runner"), () => {
  const directory = mkdtempSync(join(tmpdir(), "kodex-policy-cli-"));
  try {
    const bin = join(directory, "bin"); mkdirSync(bin);
    const statePath = join(directory, "state.json"), callsPath = join(directory, "calls.jsonl");
    const f = fixtures(), objects = [f.policy, f.parameters, f.catalog,
      ...["control-plane", "role-image-builder", "kodex-buildkit", "image-admission-controller", "control-api-gateway"].map(deployment),
      {kind:"Pod",metadata:{...metadata("kodex-postgresql-0"),labels:{"app.kubernetes.io/name":"kodex-postgresql"},ownerReferences:[{kind:"StatefulSet",name:"kodex-postgresql",uid:"33333333-3333-4333-8333-333333333333",controller:true}]},status:{phase:"Running"}},
      ...["kube-system", "kodex-system"].map((name) => ({ kind: "Namespace", metadata: metadata(name) })),
      { kind: "ValidatingAdmissionPolicy", metadata: metadata("kodex-image-admission-controller-jobs"), spec: { failurePolicy: "Fail", validations:[{expression:"variables.pod.initContainers[1].image == params.spec.authorityImage"}] } },
      {kind:"CustomResourceDefinition",metadata:metadata("imageadmissionpolicyparameters.supplychain.kodex.dev"),spec:{versions:[{schema:{openAPIV3Schema:{properties:{spec:{properties:{authorityImage:{type:"string",minLength:1}}}}}}}]}},
      { kind: "ValidatingAdmissionPolicyBinding", metadata: metadata("kodex-image-admission-controller-jobs"), spec: {
        policyName: "kodex-image-admission-controller-jobs", paramRef: { name: policyBase, namespace: "kodex-system", parameterNotFoundAction: "Deny" }, validationActions: ["Deny"] } },
      { kind: "Role", metadata: metadata("image-admission-controller"), rules: ["configmaps", "imageadmissionpolicyparameters"].map((resource) => ({ resources: [resource], verbs: ["get"], resourceNames: [policyBase] })) },
    ];
    const daemonImage = `moby/buildkit:v0.35.1@sha256:${"d".repeat(64)}`;
    const builderRepository = "registry.local.kodex/kodex/role-image-builder";
    const builderImage = `${builderRepository}@sha256:${"5".repeat(64)}`;
    const builderKey = "ROLE_IMAGE_BUILDER_EXPECTED_BUILDER_SHA256";
    if (builderAndAdmission) {
      const builder = objects.find(value => value.kind === "Deployment" && value.metadata.name === "role-image-builder");
      builder.spec.template.spec.containers[0].image = `${builderRepository}@sha256:${"6".repeat(64)}`;
      builder.spec.template.spec.containers[0].envFrom = [{configMapRef:{name:"role-image-builder-runtime"}}];
      objects.push({ apiVersion:"v1", kind:"ConfigMap", metadata:metadata("role-image-builder-runtime"),
        data:{[builderKey]:f.policy.data.builderSHA256} });
    }
    const portableArgs = [], confirmation = portable ? "APPLY-PORTABLE-RUNNER-POLICY" : "APPLY-STAGING-RUNNER-POLICY";
    const fixture = contract ? contractFixture(directory, objects, f) : undefined;
    if (contract) portableArgs.push("--runner-source-pin", fixture.pin, "--runner-contract-from-source");
    if (portable) {
      const app = objects.find(value=>value.kind==="Deployment"&&value.metadata.name==="control-plane").spec.template.spec.containers[0];
      for(const [name,key] of [["CONTROL_PLANE_IMAGE_POLICY_REVISION","policyRevision"],["CONTROL_PLANE_IMAGE_POLICY_SHA256","policySHA256"],["CONTROL_PLANE_TRUSTED_ROLE_BASE_DIGEST","trustedRoleBaseDigest"]]) {
        const entry=app.env.find(item=>item.name===name);delete entry.value;entry.valueFrom={configMapKeyRef:{name:f.policy.metadata.name,key}};
      }
      for (const value of objects) {
        delete value.metadata.labels["kodex.dev/local-profile"];
        value.metadata.labels["kodex.dev/environment"] = "production";
        value.metadata.labels["kodex.dev/profile"] = "web-only";
        if (value.kind === "Role") value.apiVersion = "rbac.authorization.k8s.io/v1";
      }
      const installation = { apiVersion:"v1", kind:"ConfigMap", metadata:metadata("kodex-installation-profile"), data:{"profile.json":"synthetic"} };
      installation.metadata.labels["app.kubernetes.io/managed-by"] = "kodex-install";
      const path = join(directory,"portable-target.json");
      writeFileSync(path, JSON.stringify({schema:"kodex.portable-runner-target/v1",context:"default",
        clusterUID:metadata("kube-system").uid,namespaceUID:metadata("kodex-system").uid,
        installationUID:installation.metadata.uid,installationSHA256:fingerprint(installation.data),
        resources:objects.filter(x=>["Deployment","ConfigMap","Role","ImageAdmissionPolicyParameters"].includes(x.kind)).map(x=>({apiVersion:x.apiVersion,kind:x.kind,name:x.metadata.name,uid:x.metadata.uid})),
      }),{mode:0o600});
      objects.push(installation); portableArgs.push("--portable-target",path);
    }
    writeFileSync(statePath, JSON.stringify(objects));
    writeFileSync(join(bin, "kubectl"), `#!/usr/bin/env node
const fs=require('node:fs');
const args=process.argv.slice(2);
if(args[0]!=='--kubeconfig'||args[1]!==process.env.FIXTURE_KUBECONFIG||args[2]!=='--context'||args[3]!=='default'||args[4]!=='--namespace'||args[5]!=='kodex-system')process.exit(90);
args.splice(0,6);if(args[0]==='-n'){if(args[1]!=='kodex-system')process.exit(91);args.splice(0,2);}
const state=JSON.parse(fs.readFileSync(process.env.FIXTURE_STATE));
const key=(x)=>x.toLowerCase();
const find=(kind,name)=>state.find(x=>key(x.kind)===key(kind)&&x.metadata.name===name);
const output=x=>process.stdout.write(JSON.stringify(x));
if(args[0]==='get') {
  if(['jobs','persistentvolumeclaims'].includes(args[1])) {
    if(args[args.indexOf('-l')+1]!=='kodex.dev/image-admission-orchestrated=true') process.exit(12);
    output({items:[]});
  } else { const value=find(args[1],args[2]); if(value)output(value); else if(!args.includes('--ignore-not-found'))process.exit(3); }
} else if(args[0]==='exec') {
  const sql=fs.readFileSync(0,'utf8');
  const expected=['exec','-i','kodex-postgresql-0','-c','postgresql','--','env','-i','PATH=/usr/local/bin:/usr/bin:/bin','psql','-XqAt','--host=/var/run/postgresql','--port=5432','--username=postgres','--dbname=control_plane','--no-password','-v','ON_ERROR_STOP=1'];
  if(JSON.stringify(args)!==JSON.stringify(expected))process.exit(92);
  if(sql.includes('pg_catalog.pg_control_system()'))output({systemIdentifier:'18446744073709551615',databaseOID:process.env.FIXTURE_DATABASE_MISMATCH==='true'?'999':'16384',database:'control_plane',port:'5432',serverAddress:null,serverPort:null});
  else {
    const observed={at:new Date().toISOString(),openBuilds:0,pendingAdmissions:0,pendingPromotions:0,activeRuntimeRuns:0,claimedRuntimeLeases:0,promotedArtifactCount:4,promotedPinsSHA256:'a'.repeat(64),promotedRecordsSHA256:'b'.repeat(64),assistantBootstrap:null,projectBootstrap:[]};
    if(process.env.FIXTURE_BOOTSTRAP) {
      const {before,after,successor,priorProjects,projects}=JSON.parse(fs.readFileSync(process.env.FIXTURE_BOOTSTRAP));
      const env=find('deployment','control-plane').spec.template.spec.containers[0].env;
      const current=key=>env.find(item=>item.name==='CONTROL_PLANE_'+key).valueFrom.configMapKeyRef.name;
      if(successor && current('ROLE_RUNTIME_CONTRACT_SHA256')===successor) {
        if(current('DEFAULT_ROLE_IMAGE_REFERENCE')!==successor)process.exit(93);
        Object.assign(observed,{promotedArtifactCount:5+projects.length,projectBootstrap:projects,priorPinsSHA256:observed.promotedPinsSHA256,
          priorRecordsSHA256:observed.promotedRecordsSHA256,promotedPinsSHA256:'c'.repeat(64),
          promotedRecordsSHA256:'d'.repeat(64),assistantBootstrap:after});
      } else Object.assign(observed,{assistantBootstrap:before,projectBootstrap:priorProjects});
    }
    output(observed);
  }
} else if(args[0]==='create') {
  const value=JSON.parse(fs.readFileSync(0)); if(find(value.kind,value.metadata.name))process.exit(4);
  value.metadata.uid='22222222-2222-4222-8222-222222222222';value.metadata.resourceVersion='1';state.push(value);
  fs.writeFileSync(process.env.FIXTURE_STATE,JSON.stringify(state));
} else if(args[0]==='patch') {
  const value=find(args[1],args[2]); if(!value)process.exit(5);
  if(args[2]==='role-image-builder' && process.env.FIXTURE_BUILDER_DRIFT==='race') {
    fs.appendFileSync(process.env.FIXTURE_CALLS,'worker-attempt\\n');
    value.metadata.resourceVersion='999';
    fs.writeFileSync(process.env.FIXTURE_STATE,JSON.stringify(state));
  }
  if(args.at(-2)!=='--patch-file'||args.includes('-p'))process.exit(94);
  const path=args.at(-1),file=fs.lstatSync(path),dir=fs.lstatSync(require('node:path').dirname(path));
  if(!file.isFile()||file.nlink!==1||(file.mode&0o777)!==0o600||!dir.isDirectory()||(dir.mode&0o777)!==0o700)process.exit(95);
  for(const op of JSON.parse(fs.readFileSync(path))) {
    const parts=op.path.split('/').slice(1), last=parts.pop();let target=value;
    for(const p of parts)target=target[p];
    if(op.op==='test'){if(JSON.stringify(target[last])!==JSON.stringify(op.value))process.exit(6);}else target[last]=op.value;
  }
  value.metadata.resourceVersion=String(Number(value.metadata.resourceVersion)+1);
  if(value.kind==='Deployment'){value.metadata.generation++;value.status={observedGeneration:value.metadata.generation,replicas:value.spec.replicas,updatedReplicas:value.spec.replicas,readyReplicas:value.spec.replicas,availableReplicas:value.spec.replicas};}
  fs.writeFileSync(process.env.FIXTURE_STATE,JSON.stringify(state));
  fs.appendFileSync(process.env.FIXTURE_CALLS,JSON.stringify({kind:value.kind,name:value.metadata.name})+'\\n');
  if(process.env.FIXTURE_LOST_ACK==='true'){process.stderr.write('private-kubectl-diagnostic');process.exit(7);}
} else if(args[0]==='rollout' && args[2]==='deployment/kodex-buildkit' && process.env.FIXTURE_BUILDER_DRIFT) {
  const builder=find('deployment','role-image-builder');
  builder.metadata.resourceVersion='81234567890123456789';
  builder.status.conditions=[{type:'Available',status:'True',reason:'MinimumReplicasAvailable'}];
  if(process.env.FIXTURE_BUILDER_DRIFT==='guard')find('deployment','control-plane').spec.replicas++;
  if(process.env.FIXTURE_BUILDER_DRIFT==='not-ready')builder.status.readyReplicas=0;
  if(process.env.FIXTURE_BUILDER_DRIFT==='plan') {
    const path=process.env.FIXTURE_BUILDER_PLAN;
    fs.writeFileSync(path,JSON.stringify({...JSON.parse(fs.readFileSync(path)),id:'changed'}));
  }
  fs.writeFileSync(process.env.FIXTURE_STATE,JSON.stringify(state));
} else if(args[0]!=='rollout')process.exit(8);
`, { mode: 0o700 });
    writeFileSync(join(bin, "sudo"), `#!/usr/bin/env node
const cp=require('node:child_process'),path=require('node:path'),a=process.argv.slice(2);
if(JSON.stringify(a.slice(0,3))!==JSON.stringify(['-n','k3s','kubectl']))process.exit(98);
const r=cp.spawnSync(path.join(path.dirname(process.argv[1]),'kubectl'),a.slice(3),{stdio:'inherit'});process.exit(r.status??99);
`,{mode:0o755});
    const cli = fixture?.cli ?? fileURLToPath(new URL("./runner-policy-transition.mjs", import.meta.url));
    const kubeconfig=join(directory,"kubeconfig");writeFileSync(kubeconfig,"synthetic config",{mode:0o600});
    const environment = { ...process.env, TMPDIR: directory, PATH: `${bin}:${process.env.PATH}`, FIXTURE_STATE: statePath, FIXTURE_CALLS: callsPath, FIXTURE_KUBECONFIG:kubeconfig };
    const bootstrapBefore = { ...bootstrapDigests(f.policy.data), owner:"9".repeat(64), generation:4, recipeVersion:8,
      version:12, created:true,transaction:"5".repeat(64) };
    const priorProjects = [{...bootstrapDigests(f.policy.data),owner:"1".repeat(64),project:"2".repeat(64),generation:2,
      recipeVersion:4,created:true,transaction:bootstrapBefore.transaction,targets:"a".repeat(64),parents:"b".repeat(64),
      versions:3,environments:2}];
    if (contract) {
      environment.FIXTURE_BOOTSTRAP = join(directory,"bootstrap.json");
      writeFileSync(environment.FIXTURE_BOOTSTRAP, JSON.stringify({before:bootstrapBefore,priorProjects}));
    }
    const run = (args) => execFileSync(process.execPath, [cli, ...args, "--kubeconfig",kubeconfig, ...portableArgs, ...(issuerOnly?["--k3s-sudo"]:[])], { env: environment, stdio: "pipe" });
    const bundle = join(directory, "bundle.json");
    const change = builderAndAdmission
      ? ["--admission-job-image", nextAdmissionImages.admissionImage, "--admission-tools-image", nextAdmissionImages.toolsImage,
        "--buildkit-image", daemonImage, "--role-image-builder-image", builderImage]
      : issuerOnly
        ? ["--authority-issuer-image", `registry.example.test/kodex/authority@sha256:${"c".repeat(64)}`]
        : ["--node-readback-image", `pull.kodex.works/kodex/agent-runner@${newDigest}`];
    run(["prepare", "--context", "default", "--runner-digest", issuerOnly || builderAndAdmission ? oldDigest : newDigest,
      ...change, "--output", bundle]);
    const common = ["--context", "default", "--bundle", bundle, "--reader-image", readerImage];
    if (contract) {
      const prepared = JSON.parse(readFileSync(bundle));
      const successor = prepared.resources[0].metadata.name;
      const digests = bootstrapDigests(prepared.resources[0].data);
      const after = {...bootstrapBefore,...digests,generation:5,recipeVersion:10,version:13,transaction:"6".repeat(64)};
      const projects = priorProjects.map(old => ({...old,...digests,generation:3,recipeVersion:6,parents:old.targets,
        targets:"f".repeat(64),transaction:after.transaction}));
      writeFileSync(environment.FIXTURE_BOOTSTRAP, JSON.stringify({before:bootstrapBefore,after,successor,priorProjects,projects}));
      assert.equal(prepared.previous.roleRuntimeContractSHA256, f.policy.data.roleRuntimeContractSHA256);
      assert.deepEqual(prepared.previous.roleRuntimeContractSources.map(pin => pin.name),
        ["control-plane", "role-image-builder", "runtime-controller"]);
      assert.deepEqual(prepared.previous.roleRuntimeContractSources.map(pin => pin.policyName),
        [policyBase, policyBase, policyBase]);
      assert.equal(prepared.resources[0].data.policyRevision, "26");
      assert.equal(prepared.resources[0].data.roleRuntimeContractSHA256, fixture.digest);
      assert.deepEqual(prepared.resources[0].data, prepared.resources[1].spec);
      const pin = readFileSync(fixture.pin);
      writeFileSync(fixture.pin, JSON.stringify({...JSON.parse(pin), sourceRevision:"0".repeat(40)}));
      assert.throws(() => run(["inspect", ...common, "--output", join(directory, "bad-source")]), /INVALID_RUNNER_SOURCE_PIN/);
      writeFileSync(fixture.pin, pin);
      const snapshot = readFileSync(statePath), altered = JSON.parse(snapshot);
      const entry = altered.find(item => item.metadata.name === "runtime-controller").spec.template.spec.containers[0].env.at(-1);
      entry.valueFrom.configMapKeyRef.optional = true;
      writeFileSync(statePath, JSON.stringify(altered));
      assert.throws(() => run(["inspect", ...common, "--output", join(directory, "drift")]), /RUNNER_CONTRACT_ENV_DRIFT/);
      writeFileSync(statePath, snapshot);
    }
    const phases = ["maintenance", "reader", ...(issuerOnly?["schema","admission"]:[]), "resources", "binding", "control-plane", "role-image-builder", "controller", "resume", "open"];
    for (const phase of phases) {
      const plan = join(directory, `${phase}.json`), evidence = join(directory, `${phase}.jsonl`);
      if (contract && phase === "open") {
        assert.throws(() => run(["plan", ...common, "--phase", phase, "--output", plan]), /RUNNER_CONTRACT_ENV_DRIFT/);
        const after = JSON.parse(readFileSync(statePath));
        const policy = JSON.parse(readFileSync(bundle)).resources[0];
        const env = name => after.find(d => d.metadata.name === name).spec.template.spec.containers[0].env.slice(-2);
        assert.deepEqual(env("control-plane").map(e => e.valueFrom.configMapKeyRef.name),
          [policy.metadata.name, policy.metadata.name]);
        assert.deepEqual(env("role-image-builder").map(e => e.valueFrom.configMapKeyRef.name),
          [policy.metadata.name, policy.metadata.name]);
        const defaults = name => after.find(d => d.metadata.name === name).spec.template.spec.containers[0].env
          .find(item => item.name.endsWith("_DEFAULT_ROLE_IMAGE_REFERENCE")).valueFrom.configMapKeyRef;
        assert.equal(defaults("control-plane").name, policy.metadata.name);
        // Отдельная штатная фаза sandbox уже проверена в тестах Python.
        for (const entry of env("runtime-controller")) entry.valueFrom.configMapKeyRef.name = policy.metadata.name;
        writeFileSync(statePath, JSON.stringify(after));
        assert.throws(() => run(["plan", ...common, "--phase", phase, "--output", plan]), /RUNNER_DEFAULT_CONTRACT_MISMATCH/);
        defaults("runtime-controller").name = policy.metadata.name;
        writeFileSync(statePath, JSON.stringify(after));
      }
      if (!issuerOnly && !builderAndAdmission && !portable && phase === "controller") {
        const snapshot = readFileSync(statePath, "utf8"), changed = JSON.parse(snapshot);
        const buildkit = changed.find(item => item.kind === "Deployment" && item.metadata.name === "kodex-buildkit");
        buildkit.spec.template.metadata.annotations["kodex.dev/trusted-role-base-digest"] = oldDigest;
        writeFileSync(statePath, JSON.stringify(changed));
        assert.throws(() => run(["plan", ...common, "--phase", phase, "--output", join(directory, "drift.json")]),
          /BUILDKIT_BASE_PROJECTION_MISMATCH/);
        writeFileSync(statePath, snapshot);
      }
      if (builderAndAdmission && phase === "binding") {
        const snapshot = readFileSync(statePath, "utf8"), changed = JSON.parse(snapshot);
        const policyName = JSON.parse(readFileSync(bundle)).resources[0].metadata.name;
        const policy = changed.find(item => item.kind === "ConfigMap" && item.metadata.name === policyName);
        policy.metadata.annotations["kodex.dev/admission-tools-sha256"] = oldDigest;
        writeFileSync(statePath, JSON.stringify(changed));
        const invalid = spawnSync(process.execPath, [cli, "plan", ...common, "--phase", phase,
          "--output", join(directory, "invalid-tools-annotation.json"), "--kubeconfig", kubeconfig, ...portableArgs],
        { env: environment, encoding: "utf8" });
        assert.equal(invalid.status, 1);
        assert.match(invalid.stderr, /PREPARED_RESOURCES_REQUIRED/);
        writeFileSync(statePath, snapshot);
      }
      if (builderAndAdmission && phase === "role-image-builder") {
        const snapshot = readFileSync(statePath, "utf8"), changed = JSON.parse(snapshot);
        changed.find(item => item.kind === "ConfigMap" && item.metadata.name === "role-image-builder-runtime").data[builderKey] = "0".repeat(64);
        writeFileSync(statePath, JSON.stringify(changed));
        assert.throws(() => run(["plan", ...common, "--phase", phase, "--output", join(directory, "drift-builder-config.json")]),
          /BUILDER_RUNTIME_CONFIG_CHANGED/);
        writeFileSync(statePath, snapshot);
      }
      run(["plan", ...common, "--phase", phase, "--output", plan]);
      if (phase === "role-image-builder") {
        const operations = JSON.parse(readFileSync(plan, "utf8")).operations;
        assert.deepEqual(operations.map(operation => operation.name),
          issuerOnly ? ["role-image-builder"] : ["kodex-buildkit", "role-image-builder"]);

        if (portable && !builderAndAdmission && !contract) {
          const snapshot = readFileSync(statePath), original = readFileSync(plan);
          for (const drift of ["guard", "plan", "not-ready", "race"]) {
            const failure = join(directory, "builder-" + drift + ".jsonl");
            const before = readFileSync(callsPath, "utf8");
            const result = spawnSync(process.execPath, [cli, "apply", ...common, "--kubeconfig", kubeconfig,
              "--plan", plan, "--evidence", failure, "--confirm", confirmation, ...portableArgs],
            { env: { ...environment, FIXTURE_BUILDER_DRIFT: drift, FIXTURE_BUILDER_PLAN: plan }, encoding: "utf8" });
            assert.equal(result.status, 1, drift);
            const rows = readFileSync(failure, "utf8").trim().split("\n").map(line => JSON.parse(line));
            const calls = readFileSync(callsPath, "utf8").slice(before.length).trim().split("\n");
            assert.equal(JSON.parse(calls[0]).name, "kodex-buildkit");
            if (drift === "race") {
              assert.deepEqual(rows.map(row => row.status), ["STARTED", "INTENT", "APPLIED", "INTENT", "UNKNOWN"]);
              assert.equal(rows[3].casResourceVersion, "81234567890123456789");
              assert.deepEqual(calls.slice(1), ["worker-attempt"]);
            } else {
              assert.deepEqual(rows.map(row => row.status), ["STARTED", "INTENT", "APPLIED", "FAIL"], drift);
              assert.equal(calls.length, 1, drift);
            }
            writeFileSync(statePath, snapshot);
            writeFileSync(plan, original);
          }
        }
        if (!issuerOnly && (!portable || builderAndAdmission)) {
          const lostEvidence = join(directory, "lost-buildkit.jsonl");
          const lost = spawnSync(process.execPath, [cli, "apply", ...common,
            "--kubeconfig", kubeconfig, "--plan", plan, "--evidence", lostEvidence, "--confirm", confirmation, ...portableArgs],
          { env: { ...environment, FIXTURE_LOST_ACK: "true" }, encoding: "utf8" });
          assert.equal(lost.status, 1);
          const journal = readFileSync(lostEvidence, "utf8").trim().split("\n").map(line => JSON.parse(line));
          assert.deepEqual(journal.filter(row => row.status === "INTENT").map(row => row.name), ["kodex-buildkit"]);
          assert.equal(journal.at(-1).status, "UNKNOWN");
          const resumed = join(directory, "resume-buildkit.json");
          run(["plan", ...common, "--phase", phase, "--output", resumed]);
          const pending = JSON.parse(readFileSync(resumed, "utf8")).operations;
          assert.deepEqual(pending.map(operation => operation.name), ["role-image-builder"]);
          run(["apply", ...common, "--plan", resumed, "--evidence", evidence, "--confirm", confirmation]);
          assert.equal(JSON.parse(readFileSync(evidence, "utf8").trim().split("\n").at(-1)).status, "PASS");
          continue;
        }
      }
      if(phase==="maintenance") {
        const changed=spawnSync(process.execPath,[cli,"apply",...common,"--kubeconfig",kubeconfig,"--plan",plan,"--evidence",evidence,"--confirm",confirmation,...portableArgs],
          {env:{...environment,FIXTURE_DATABASE_MISMATCH:"true"},encoding:"utf8"});
        assert.equal(changed.status,1);assert.match(changed.stderr,/MIGRATION_DATABASE_INSTANCE_CHANGED/);
        const alternate=join(directory,"alternate-kubeconfig");writeFileSync(alternate,"other synthetic",{mode:0o600});
        const other=spawnSync(process.execPath,[cli,"inspect",...common,"--kubeconfig",alternate,"--output",join(directory,"foreign.json"),...portableArgs],
          {env:{...environment,FIXTURE_KUBECONFIG:alternate},encoding:"utf8"});
        assert.equal(other.status,1);assert.match(other.stderr,/CLUSTER_IDENTITY_CHANGED/);
      }
      const refresh = phase === "role-image-builder" && !issuerOnly;
      if (refresh) environment.FIXTURE_BUILDER_DRIFT = "ready";
      run(["apply", ...common, "--plan", plan, "--evidence", evidence, "--confirm", confirmation]);
      delete environment.FIXTURE_BUILDER_DRIFT;
      const rows = readFileSync(evidence, "utf8").trim().split("\n").map(line => JSON.parse(line));
      assert.equal(rows.at(-1).status, "PASS");
      if (refresh) {
        const original = JSON.parse(readFileSync(plan));
        assert.deepEqual(rows.map(row => row.status), ["STARTED", "INTENT", "APPLIED", "INTENT", "APPLIED", "PASS"]);
        assert.equal(rows[3].name, "role-image-builder");
        assert.equal(rows[3].plannedResourceVersion, "19");
        assert.equal(rows[3].casResourceVersion, "81234567890123456789");
        assert.equal(rows[3].planSHA256, fingerprint(original));
        assert.equal(rows[3].beforeSHA256, original.guards.builder.spec);
        assert.equal(rows[3].afterSHA256, original.operations[1].afterSHA256);
        assert.equal(original.operations[1].patch[1].value, "19");
      }
    }
    const final = JSON.parse(readFileSync(statePath));
    const bundlePolicy = JSON.parse(readFileSync(bundle)).resources[0];
    const buildkit = final.find(item => item.kind === "Deployment" && item.metadata.name === "kodex-buildkit");
    assert.equal(buildkit.spec.template.metadata.annotations["kodex.dev/trusted-role-base-digest"], bundlePolicy.data.trustedRoleBaseDigest);
    assert.deepEqual(final.find((item) => item.kind === "ConfigMap" && item.metadata.name === f.policy.metadata.name), f.policy);
    assert.equal(final.find((item) => item.kind === "Deployment" && item.metadata.name === "control-api-gateway").spec.replicas, 1);
    assert.deepEqual(final.find((item) => item.kind === "Role").rules[0].resourceNames, [bundlePolicy.metadata.name]);
    if (builderAndAdmission) {
      const live = final.find(item => item.kind === "ConfigMap" && item.metadata.name === bundlePolicy.metadata.name);
      assert.equal(live.data.trustedRoleBaseDigest, oldDigest);
      assert.equal(live.data.toolsImage, nextAdmissionImages.toolsImage);
      assert.equal(live.data.admissionImage, nextAdmissionImages.admissionImage);
      assert.deepEqual(live.metadata.annotations, bundlePolicy.metadata.annotations);
      assert.equal(buildkit.spec.template.spec.containers[0].image, daemonImage);
      const app = final.find(item => item.kind === "Deployment" && item.metadata.name === "role-image-builder").spec.template.spec.containers[0];
      assert.equal(app.image, builderImage);
      assert.deepEqual(app.env.find(entry => entry.name === builderKey),
        {name:builderKey,valueFrom:{configMapKeyRef:{name:bundlePolicy.metadata.name,key:"builderSHA256"}}});
    }
    // Новый независимый fixture моделирует принятую сервером запись с потерянным ACK.
    writeFileSync(statePath, JSON.stringify(objects));
    const plan = join(directory, "lost.json"), evidence = join(directory, "lost.jsonl");
    run(["plan", ...common, "--phase", "maintenance", "--output", plan]);
    const before = readFileSync(callsPath, "utf8").trim().split("\n").length;
    const result = spawnSync(process.execPath, [cli, "apply", ...common,"--kubeconfig",kubeconfig, "--plan", plan, "--evidence", evidence, "--confirm", confirmation, ...portableArgs, ...(issuerOnly?["--k3s-sudo"]:[])], { env: { ...environment, FIXTURE_LOST_ACK: "true" }, encoding: "utf8" });
    assert.equal(result.status, 1);
    assert.equal(JSON.parse(readFileSync(evidence, "utf8").trim().split("\n").at(-1)).status, "UNKNOWN");
    assert.doesNotMatch(result.stdout + result.stderr + readFileSync(evidence, "utf8"), /private-kubectl-diagnostic/);
    assert.deepEqual(readdirSync(directory).filter(name => name.startsWith("kodex-cp-mailbox-patch-")), []);
    const observed = join(directory, "lost-observed.json");
    run(["inspect", ...common, "--plan", plan, "--output", observed]);
    assert.equal(JSON.parse(readFileSync(observed)).verified.id, JSON.parse(readFileSync(plan)).id);
    assert.equal(readFileSync(callsPath, "utf8").trim().split("\n").length, before + 1);
  } finally { rmSync(directory, { recursive: true, force: true }); }
});


test("prepared policy reaches all real renderer phases and missing metadata reproduces failure", () => {
  const policy = prepared().resources[0];
  const render = (value, phase) => spawnSync("bash", [fileURLToPath(new URL("../render-image-admission-job.sh", import.meta.url)), "staging", `v20260908000000-${policy.data.orchestrationRevision}`, phase], {
    env: { PATH: process.env.PATH, IMAGE_ADMISSION_POLICY_JSON: JSON.stringify(value) }, encoding: "utf8", timeout: 10000,
  });
  for (const phase of ["claim", "scan", "sign", "admit", "promote"]) {
    const result = render(policy, phase); assert.equal(result.status, 0, result.stderr); assert.match(result.stdout, /kind: Job/);
  }
  const missing = structuredClone(policy); delete missing.metadata.annotations;
  assert.notEqual(render(missing, "claim").status, 0);
  const bad = fixtures(); bad.policy.metadata.annotations["kodex.dev/admission-tools-sha256"] = oldDigest;
  assert.throws(() => preparePolicy(bad.policy, bad.parameters, bad.catalog, newDigest, undefined,
    `pull.kodex.works/kodex/agent-runner@${newDigest}`), /ANNOTATION/);
});

test("metadata repair public CLI preserves payload, checks CAS, and retains UNKNOWN", () => {
  const dir = mkdtempSync(join(tmpdir(), "policy-meta-"));
  try {
    const bundle = prepared(), policy = bundle.resources[0], parameters = bundle.resources[1];
    for (const value of [policy, parameters]) Object.assign(value.metadata, { uid: "11111111-1111-4111-8111-111111111111", resourceVersion: "19" });
    delete policy.metadata.annotations;
    const controller = deployment("image-admission-controller");
    controller.spec.template.spec.containers[0].env[0].value = policy.metadata.name;
    const binding = { metadata: metadata("kodex-image-admission-controller-jobs"), spec: { paramRef: { name: policy.metadata.name, namespace: "kodex-system", parameterNotFoundAction: "Deny" }, validationActions: ["Deny"] } };
    const initial = { policy, parameters, controller, binding, patches: 0 };
    const database = join(dir, "state.json");
    const mock = join(dir, "kubectl");
    writeFileSync(mock, `#!/usr/bin/env node
const fs=require("node:fs"), a=process.argv.slice(2), path=process.env.METADATA_FIXTURE;
const s=JSON.parse(fs.readFileSync(path,"utf8"));
if(a.includes("get")){const i=a.indexOf("get"),kind=a[i+1];const value=kind==="namespace"?{metadata:{uid:"22222222-2222-4222-8222-222222222222",labels:{"kodex.dev/environment":"staging"}}}:kind==="configmap"?s.policy:kind==="imageadmissionpolicyparameters"?s.parameters:kind==="deployment"?s.controller:s.binding;process.stdout.write(JSON.stringify(value));}
else if(a.includes("patch")){const file=a.find(x=>x.startsWith("--patch-file="))?.slice(13);if(!file||file==="/dev/stdin"||(fs.statSync(file).mode&0o077)!==0)process.exit(5);const p=JSON.parse(fs.readFileSync(file,"utf8"));for(const x of p){if(x.op==="test"){const actual=x.path.endsWith("uid")?s.policy.metadata.uid:s.policy.metadata.resourceVersion;if(actual!==x.value)process.exit(3);}else{s.policy.metadata.annotations=x.value;}}s.patches++;s.policy.metadata.resourceVersion="20";fs.writeFileSync(path,JSON.stringify(s));if(process.env.LOST_ACK==="1")process.exit(4);process.stdout.write("patched");}else process.exit(2);
`, { mode: 0o700 });
    const run = (args, lost = false) => spawnSync(process.execPath, [fileURLToPath(new URL("./policy-tools-metadata.mjs", import.meta.url)), ...args], {
      env: { ...process.env, PATH: `${dir}:${process.env.PATH}`, METADATA_FIXTURE: database, ...(lost ? { LOST_ACK: "1" } : {}) }, encoding: "utf8", timeout: 60000,
    });
    const save = value => writeFileSync(database, JSON.stringify(value), { mode: 0o600 });
    const plan = join(dir, "plan.json"), evidence = join(dir, "evidence.jsonl"); save(initial);
    let result = run(["plan", "--context", "default", "--policy", policy.metadata.name, "--output", plan]); assert.equal(result.status, 0, result.stderr);
    const before = fingerprint(policy.data);
    const apply = ["apply", "--context", "default", "--plan", plan, "--evidence", evidence, "--confirm", "REPAIR-STAGING-POLICY-TOOLS-METADATA"];
    const drift = structuredClone(initial); drift.policy.metadata.resourceVersion = "21"; save(drift);
    assert.notEqual(run(apply).status, 0); assert.equal(JSON.parse(readFileSync(database)).patches, 0);
    save(initial); result = run(apply); assert.equal(result.status, 0, result.stderr);
    const after = JSON.parse(readFileSync(database)); assert.equal(after.patches, 1); assert.equal(fingerprint(after.policy.data), before);
    assert.equal(after.policy.metadata.annotations["kodex.dev/admission-tools-sha256"], policy.data.toolsImage.split("@")[1]);
    save(initial); result = run([ ...apply.slice(0, -3), join(dir, "unknown.jsonl"), ...apply.slice(-2) ], true);
    assert.notEqual(result.status, 0); assert.match(readFileSync(join(dir, "unknown.jsonl"), "utf8"), /UNKNOWN/); assert.equal(JSON.parse(readFileSync(database)).patches, 1);
    const bad = structuredClone(initial); bad.policy.metadata.annotations = { "kodex.dev/admission-tools-sha256": oldDigest };
    assert.throws(() => planToolsMetadata(bad.policy, bad.parameters, bad.binding, bad.controller), /CONFLICT/);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});


test("authority issuer update preserves runner, worker image, catalog and old reader run identity", () => {
 const f=fixtures(),image=`registry.example.test/kodex/authority@sha256:${"c".repeat(64)}`;
 const bundle=preparePolicy(f.policy,f.parameters,f.catalog,oldDigest,image);
 assert.equal(bundle.resources[0].data.authorityIssuerImage,image);
 assert.equal(bundle.resources[0].data.authorityImage,f.policy.data.authorityImage);
 assert.equal(bundle.resources[0].data.trustedRoleBaseDigest,oldDigest);
 assert.equal(bundle.resources[2].metadata.name,f.catalog.metadata.name);
 assert.deepEqual(bundle.resources[2].data,f.catalog.data);
 for(const phase of ["claim","admit","promote"]) {
  const rendered=execFileSync("bash",[fileURLToPath(new URL("../render-image-admission-job.sh",import.meta.url)),"staging",`v20260908160000-${"a".repeat(40)}`,phase],{encoding:"utf8",env:{...process.env,IMAGE_ADMISSION_POLICY_JSON:JSON.stringify(bundle.resources[0])}});
  assert.match(rendered,new RegExp(`name: internal-rpc-authority-issuer\\n          restartPolicy: Always\\n          image: ${image.replaceAll(".","\\.")}`));
  assert.ok(rendered.includes(`name: platform-worker-grant-agent\n          restartPolicy: Always\n          image: ${f.policy.data.authorityImage}`));
 }
 const controller=deployment("image-admission-controller");controller.spec.template.spec.containers[0].env.push({name:"IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS",value:"false"});
 assert.equal(planDeployment(controller,bundle,"reader",readerImage).next.template.spec.containers[0].env.find(e=>e.name==="IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS").value,"true");
});

test("При смене базы сохраняется только исходник новой подтверждённой сборки", () => {
  const f = fixtures(), before = structuredClone(f);
  const dockerfile = "FROM scratch AS full-runtime\n";
  const recipe = { imageDigest: newDigest, sourceRevision: "1".repeat(40), target: "full-runtime",
    dockerfile, dockerfileSha256: createHash("sha256").update(dockerfile).digest("hex") };
  const build = value => preparePolicy(f.policy, f.parameters, f.catalog, newDigest, undefined,
    `pull.kodex.works/kodex/agent-runner@${newDigest}`, undefined, {}, undefined, value);
  const next = build(recipe).resources[2];
  assert.deepEqual(JSON.parse(next.data["catalog.json"]).environments[0].baseDockerfile, recipe);
  assert.notEqual(next.metadata.name, prepared().resources[2].metadata.name);
  for (const change of [{imageDigest: oldDigest}, {dockerfile: "FROM other"}, {sourceRevision: "main"}, {target: "foreign"}]) {
    assert.throws(() => build({...recipe, ...change}), /RUNNER_BASE_SOURCE_MISMATCH/);
  }
  assert.deepEqual(f, before);
});

test("Ожидание последовательного прогрева BuildKit учитывает внешний таймаут процесса", () => {
  assert.deepEqual(rolloutBudget("kodex-buildkit"), {flag: "--timeout=900s", processMs: 910000});
  assert.deepEqual(rolloutBudget("role-image-builder"), {flag: "--timeout=300s", processMs: 310000});
  for (const seconds of [30, 1200, 3600]) {
    assert.deepEqual(rolloutBudget("kodex-buildkit", String(seconds)),
      {flag: `--timeout=${seconds}s`, processMs: (seconds + 10) * 1000});
  }
  for (const value of ["", "29", "3601", "60s", "030", "1e2", "+30", "60 ", "60.0"]) {
    assert.throws(() => rolloutBudget("kodex-buildkit", value), /INVALID_ROLLOUT_TIMEOUT/);
  }
});

test("сверка потерянного ответа проверяет состав фазы, поды и нетронутые ресурсы без новой записи", () => {
  const bundle = prepared(), controller = deployment("image-admission-controller");
  const uid = controller.metadata.uid, after = fingerprint(controller.spec);
  const scope = { context: "fixture", kubeconfig: "/fixture", clusterUID: "cluster", namespaceUID: "system" };
  const saved = { ...scope, version: 1, id: uid, phase: "reader", bundleSHA256: fingerprint(bundle),
    guards: { controller: { uid, spec: "before" }, builder: { uid, spec: "unchanged" } },
    operations: [{ type: "patch", uid, kind: controller.kind, name: controller.metadata.name, field: "spec", afterSHA256: after }] };
  const guards = structuredClone(saved.guards);
  guards.controller.spec = after;
  const inspect = (plan, live, observed) => inspectPolicyPhase(plan, scope, bundle, observed, { controller: live },
    () => assert.fail("Проверка этой фазы не требует запроса произвольного объекта"));
  assert.equal(inspect(saved, controller, guards).planSHA256, fingerprint(saved));
  for (const change of [
    p => p.clusterUID = "other", p => p.bundleSHA256 = "stale", p => p.phase = "resources",
    p => p.operations.push(p.operations[0]), p => p.operations[0].name = "foreign",
    (_, item) => item.metadata.uid = "other", (_, item) => item.status.readyReplicas = 0,
    (_, item) => item.spec.replicas++, (_, item) => item.status.terminatingReplicas = 1,
    (_, item, snapshot) => snapshot.builder.spec = "drift",
  ]) {
    const args = structuredClone([saved, controller, guards]);
    change(...args);
    assert.throws(() => inspect(...args), /RUNNER_POLICY_PHASE_READBACK_MISMATCH|Проверка этой фазы/);
  }
});

test("Переходы политики и образа исполнителя не перечитывают исходный путь между запросами", t => {
  const directory = mkdtempSync(join(tmpdir(), "runner-connection-"));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const original = join(directory, "selected"), snapshot = join(directory, "snapshot");
  const raw = JSON.stringify({ "current-context": "fixture",
    contexts: [{ name: "fixture", context: { cluster: "c", user: "u" } }],
    clusters: [{ name: "c", cluster: { server: "https://synthetic.invalid" } }],
    users: [{ name: "u", user: { token: "private-sentinel" } }] });
  writeFileSync(snapshot, raw, { mode: 0o600 });
  const calls = join(directory, "calls");
  writeFileSync(join(directory, "kubectl"), `#!/bin/sh
[ "$1" = --kubeconfig ] || exit 1
if [ "$6" = config ] && [ "$7" = view ]; then
  /bin/cat "$2"
  exit
fi
printf '%s\\n' "$2" >> "$CALLS"
if [ "$2" != "$KUBECONFIG" ] || ! /usr/bin/cmp -s "$2" "$ORIGINAL"; then exit 1; fi
printf changed > "$ORIGINAL"
printf '%s' '{"metadata":{"uid":"fixture"},"spec":{"template":{"spec":{"containers":[{"name":"image-admission-controller","env":[{"name":"IMAGE_ADMISSION_CONTROLLER_POLICY_CONFIG_MAP","value":"synthetic"}]}]}}}}'
`, { mode: 0o700 });
  const env = { PATH: directory, KUBECONFIG: snapshot, CALLS: calls, ORIGINAL: original,
    KODEX_PORTABLE_CONNECTION_SHA256: createHash("sha256").update(raw).digest("hex") };
  for (const cli of ["runner-policy-transition.mjs", "default-runner-transition.mjs"]) {
    writeFileSync(original, raw, { mode: 0o600 });
    writeFileSync(calls, "", { mode: 0o600 });
    const run = () => spawnSync(process.execPath, [fileURLToPath(new URL(cli, import.meta.url)), "inspect",
      "--context", "fixture", "--kubeconfig", original], { env, encoding: "utf8", timeout: 10000 });
    const result = run();
    assert.equal(result.status, 1);
    assert.doesNotMatch(result.stderr + result.stdout, /private-sentinel/);
    assert.deepEqual(readFileSync(calls, "utf8").trim().split("\n"), [snapshot, snapshot]);
    const rejected = run();
    assert.equal(rejected.status, 1);
    assert.match(rejected.stderr, /^PORTABLE_KUBERNETES_CONNECTION_REJECTED/);
    assert.deepEqual(readFileSync(calls, "utf8").trim().split("\n"), [snapshot, snapshot]);
  }
});
