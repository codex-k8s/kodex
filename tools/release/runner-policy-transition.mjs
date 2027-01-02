#!/usr/bin/env node
import { portableKubeconfig } from "./portable-kubernetes-transport.mjs";
import { execFileSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import { openSync, closeSync, writeSync, fsyncSync, readFileSync, lstatSync, realpathSync } from "node:fs";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { migrationOwnerDatabase, validateMigrationDatabaseIdentity } from "./migration-owner-database.mjs";
import { portableRunnerTarget } from "./portable-runner-target.mjs";
import { fingerprint, withPrivatePatchFile } from "./scoped-release.mjs";
import { bootstrapDigests, contractAnnotation, publishedState, verifyPublishedState } from "./runner-policy-model.mjs";
import { namespace, applyIssuerAdmissionTransition, preparePolicy, pinRuntimeContract, requireIdle, requireStaging, buildKitDeploymentName, builderRuntimeConfigName, planBuildKitSpec, prepareBuildKitUpgrade, requireBuildKitDeployment, planDeployment, planBinding, planGatewayMaintenance, policyEnvironmentValue, toolsDigestAnnotation } from "./runner-policy-model.mjs";

const requireValue = (value, code) => { if (!value) throw new Error(code); };
const phases = ["maintenance", "reader", "schema", "admission", "resources", "binding", "control-plane", "role-image-builder", "controller", "resume", "open"];
function privateRead(path) {
  const stat = lstatSync(path);
  requireValue(stat.isFile() && (stat.mode & 0o077) === 0 && stat.size < 8 << 20, "PRIVATE_INPUT_REQUIRED");
  return JSON.parse(readFileSync(path, "utf8"));
}
function privateRows(path) {
  const stat = lstatSync(path);
  requireValue(stat.isFile() && (stat.mode & 0o077) === 0 && stat.size > 0 && stat.size < 8 << 20, "PRIVATE_INPUT_REQUIRED");
  return readFileSync(path, "utf8").trim().split("\n").map((line) => JSON.parse(line));
}
function record(path, value) {
  const fd = openSync(path, "wx", 0o600);
  try { writeSync(fd, `${JSON.stringify(value)}\n`); fsyncSync(fd); } finally { closeSync(fd); }
}
function env(deployment, key) {
  const apps = deployment.spec.template.spec.containers.filter((item) => item.name === deployment.metadata.name);
  const entries = apps[0]?.env?.filter((item) => item.name === key) ?? [];
  requireValue(apps.length === 1 && entries.length === 1 && typeof entries[0].value === "string" && !entries[0].valueFrom, "EXACT_LITERAL_CONFIG_REQUIRED");
  return entries[0].value;
}
function content(resource) {
  return resource.kind === "ConfigMap" ? { data: resource.data, immutable: resource.immutable === true,
    toolsDigest: resource.metadata.annotations?.[toolsDigestAnnotation],
    ...(resource.metadata.annotations?.[contractAnnotation] !== undefined ?
      {contract:resource.metadata.annotations[contractAnnotation]} : {}) } : resource.kind === "Role" ? resource.rules : resource.spec;
}

export function samePlan(saved, current) {
  requireValue(saved.version === 1 && ["context", "kubeconfig", "clusterUID", "namespaceUID", "bundleSHA256", "phase", "readerImage", "portableTargetSHA256"]
    .every((key) => saved[key] === current[key]) && fingerprint(saved.operations) === fingerprint(current.operations) &&
    fingerprint(saved.guards) === fingerprint(current.guards), "PLAN_PRECONDITION_CHANGED");
}

// Для сверки потерянного ответа читаем только ресурсы проверенного комплекта и закрытого набора фазы.
// Имена из сохранённого плана не попадают в аргументы kubectl.
export function inspectPolicyPhase(saved, scope, bundle, guards, resources, get) {
  const mismatch = "RUNNER_POLICY_PHASE_READBACK_MISMATCH";
  requireValue(saved.version === 1 && phases.includes(saved.phase) && /^[a-f0-9-]{36}$/.test(saved.id) &&
    ["context", "kubeconfig", "clusterUID", "namespaceUID", "portableTargetSHA256"].every(key => saved[key] === scope[key]) &&
    saved.bundleSHA256 === fingerprint(bundle) && Array.isArray(saved.operations) && saved.operations.length <= 8, mismatch);
  const fields = {
    maintenance: ["gateway"], reader: ["controller"], schema: ["crd"], admission: ["admission"], resources: [],
    binding: ["role", "binding"], "control-plane": ["cp"], "role-image-builder": ["buildkit", "builder"],
    controller: ["controller"], resume: ["role", "controller"], open: ["gateway"],
  };
  const expected = structuredClone(saved.guards);
  if (saved.phase === "resources") {
    for (const resource of bundle.resources) {
      const current = get(resource.kind, resource.metadata.name);
      requireValue(!current.metadata.deletionTimestamp && current.metadata.labels?.["kodex.dev/owner-intent"] === "true" &&
        fingerprint(content(current)) === fingerprint(content(resource)), mismatch);
    }
  }
  const seen = new Set();
  for (const operation of saved.operations) {
    if (operation.type === "create") {
      requireValue(saved.phase === "resources" && bundle.resources.some(item => fingerprint(item) === fingerprint(operation.resource)),
        mismatch);
      continue;
    }
    const key = fields[saved.phase].find(name => resources[name]?.metadata.name === operation.name &&
      resources[name].kind === operation.kind);
    const item = resources[key];
    requireValue(operation.type === "patch" && key && !seen.has(key) && item.metadata.uid === operation.uid &&
      !item.metadata.deletionTimestamp && operation.field === (key === "role" ? "rules" : "spec") &&
      fingerprint(item[operation.field]) === operation.afterSHA256, mismatch);
    seen.add(key);
    if (key !== "crd") expected[key][operation.field] = operation.afterSHA256;
    if (key === "gateway") {
      const marker = "kodex.dev/runner-policy-maintenance";
      const annotations = operation.patch.find(entry => entry.path === "/metadata/annotations")?.value;
      requireValue(annotations && annotations[marker] === item.metadata.annotations?.[marker], mismatch);
      // Deployment сам обновляет служебную аннотацию ревизии в ходе раскатки.
      const stable = value => Object.fromEntries(Object.entries(value ?? {}).filter(([k]) => k !== "deployment.kubernetes.io/revision"));
      requireValue(fingerprint(stable(annotations)) === fingerprint(stable(item.metadata.annotations)), mismatch);
      expected.gateway.annotations = guards.gateway.annotations;
    }
    if (item.kind === "Deployment") {
      const count = item.spec.replicas;
      requireValue(Number.isSafeInteger(count) && count >= 0 && item.status?.observedGeneration >= item.metadata.generation &&
        ["replicas", "updatedReplicas", "availableReplicas", "readyReplicas"].every(field => (item.status[field] ?? 0) === count) &&
        !(item.status.terminatingReplicas ?? 0), mismatch);
    }
  }
  if (saved.phase === "control-plane" && bundle.previous.publications) {
    // Фактические публикации проверяются отдельно через verifyPublishedState на сохранённой исходной линии.
    for (const key of ["promotedArtifactCount", "promotedPinsSHA256", "promotedRecordsSHA256", "publicationSHA256"])
      expected[key] = guards[key];
  }
  requireValue(fingerprint(expected) === fingerprint(guards), mismatch);
  return { id: saved.id, phase: saved.phase, operations: saved.operations.length, planSHA256: fingerprint(saved) };
}

export function requireDrainedInventory(phase, activeJobs, workspaces) {
  if (["maintenance", "reader", "open"].includes(phase)) return;
  requireValue(activeJobs === 0 && workspaces === 0, "PAUSED_COMPATIBLE_IDLE_READER_REQUIRED");
}

export function requireCompatibleReaderBeforeMaintenance(controller, readerImage) {
  const applications = controller?.spec?.template?.spec?.containers?.filter((item) => item.name === "image-admission-controller") ?? [];
  requireValue(applications.length === 1 && applications[0].image === readerImage &&
    controller.status?.observedGeneration >= controller.metadata?.generation &&
    ["replicas", "updatedReplicas", "readyReplicas", "availableReplicas"].every((key) => controller.status?.[key] === controller.spec?.replicas),
  "CURRENT_READY_READER_IMAGE_REQUIRED");
}

export function planReaderRecovery(controller, failedPlan, evidence, recoveryImage, incident) {
  requireValue(/^https:\/\/github\.com\/codex-k8s\/kodex\/issues\/[1-9][0-9]*$/.test(incident ?? "") &&
    /^registry\.local\.kodex\/kodex\/image-admission(?:-controller)?@sha256:[a-f0-9]{64}$/.test(recoveryImage ?? "") &&
    failedPlan?.version === 1 && failedPlan.phase === "reader" && Array.isArray(failedPlan.operations) && failedPlan.operations.length === 1,
  "READER_RECOVERY_INPUT_REJECTED");
  const operation = failedPlan.operations[0], last = evidence.at(-1);
  requireValue(operation.type === "patch" && operation.kind === "Deployment" && operation.name === "image-admission-controller" &&
    operation.field === "spec" && operation.uid === controller.metadata?.uid && fingerprint(controller.spec) === operation.afterSHA256 &&
    evidence.some((row) => row.id === failedPlan.id && row.phase === "reader" && row.status === "INTENT" && row.name === operation.name) &&
    last?.id === failedPlan.id && last.phase === "reader" && last.status === "UNKNOWN",
  "READER_RECOVERY_UNKNOWN_REQUIRED");
  const before = structuredClone(controller.spec), after = structuredClone(before);
  const applications = after.template?.spec?.containers?.filter((item) => item.name === "image-admission-controller") ?? [];
  requireValue(applications.length === 1 && applications[0].image === failedPlan.readerImage &&
    env(controller, "IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS") === "true" &&
    (controller.status?.availableReplicas ?? 0) < controller.spec.replicas,
  "READER_RECOVERY_STATE_REJECTED");
  applications[0].image = recoveryImage;
  return { version: 1, kind: "RUNNER_POLICY_READER_RECOVERY", incident, context: failedPlan.context, kubeconfig: failedPlan.kubeconfig,
    clusterUID: failedPlan.clusterUID, namespaceUID: failedPlan.namespaceUID, failedPlanID: failedPlan.id,
    bundleSHA256: failedPlan.bundleSHA256, readerImage: recoveryImage, uid: controller.metadata.uid,
    resourceVersion: controller.metadata.resourceVersion, before, after };
}

// Проверка нового базового слоя выполняется на каждой реплике BuildKit.
// Срок ожидания CLI не меняет лимиты готовности и допуска в самом кластере.
export function rolloutBudget(name, value) {
  const seconds = value === undefined ? (name === buildKitDeploymentName ? 900 : 300) : Number(value);
  requireValue((value === undefined || (typeof value === "string" && /^[1-9][0-9]{1,3}$/.test(value))) &&
    seconds >= 30 && seconds <= 3600, "INVALID_ROLLOUT_TIMEOUT");
  return { flag: `--timeout=${seconds}s`, processMs: (seconds + 10) * 1000 };
}

// Меняться разрешено только статусу и его служебной записи. Поколение, аннотации,
// владелец, метки и прочие метаданные сервиса сборки должны остаться прежними.
function builderIdentity(deployment) {
  const { resourceVersion, managedFields, ...metadata } = deployment.metadata;
  return fingerprint({ ...metadata, managedFields: managedFields?.filter(field => field.subresource !== "status") ?? [] });
}

// Первая запись уже подтверждена. Построенный заново остаток обязан совпасть
// с исходным планом после единственного перехода BuildKit и уточнения версии CAS.
export function confirmBuilderContinuation(saved, initial, fresh, latest) {
  const mismatch = "BUILDER_CONTINUATION_CHANGED";
  const expected = structuredClone(saved);
  const daemon = expected.operations.shift();
  const [worker] = expected.operations;
  requireValue(expected.phase === "role-image-builder" && expected.operations.length === 1 &&
    daemon.name === buildKitDeploymentName && worker.name === "role-image-builder" &&
    [daemon, worker].every(op => op.kind === "Deployment" && op.type === "patch" && op.field === "spec") &&
    worker.patch[1].op === "test" && worker.patch[1].path === "/metadata/resourceVersion" &&
    fingerprint(initial.policyUIDs) === fingerprint(fresh.policyUIDs) &&
    [fresh.builder, latest].every(item => item.kind === worker.kind && item.apiVersion === initial.builder.apiVersion &&
      item.metadata.uid === worker.uid && item.metadata.name === worker.name &&
      builderIdentity(item) === builderIdentity(initial.builder) &&
      fingerprint(item.spec) === expected.guards.builder.spec), mismatch);
  const deployments = [fresh.buildkit, fresh.builder, latest, fresh.cp, fresh.controller];
  if (fresh.runtime) deployments.push(fresh.runtime);
  for (const deployment of deployments) {
    const { metadata, spec, status } = deployment;
    requireValue(!metadata.deletionTimestamp && !spec.paused && Number.isSafeInteger(spec.replicas) && spec.replicas > 0 &&
      Number.isSafeInteger(metadata.generation) && status?.observedGeneration === metadata.generation &&
      ["replicas", "updatedReplicas", "readyReplicas", "availableReplicas"].every(key => status[key] === spec.replicas) &&
      !(status.terminatingReplicas ?? 0) && !(status.unavailableReplicas ?? 0), mismatch);
  }
  expected.guards.buildkit.spec = daemon.afterSHA256;
  const plannedResourceVersion = worker.patch[1].value;
  worker.patch[1].value = fresh.builder.metadata.resourceVersion;
  samePlan(expected, fresh.current);
  // Последнее чтение выполнено после запросов к БД и проверки остальных объектов.
  // Между ним и отправкой CAS возможна новая гонка. Повторять patch нельзя.
  const casResourceVersion = latest.metadata.resourceVersion;
  requireValue(typeof casResourceVersion === "string" && /^\d+$/.test(casResourceVersion), mismatch);
  worker.patch[1].value = casResourceVersion;
  return { patch: worker.patch, proof: { planSHA256: fingerprint(saved), uid: worker.uid,
    plannedResourceVersion, casResourceVersion, beforeSHA256: expected.guards.builder.spec,
    afterSHA256: worker.afterSHA256, remainingSHA256: fingerprint({ ...fresh.current, operations: [worker] }) } };
}

function main(args) {
  const command = args.shift(), options = {};
  requireValue(["prepare", "inspect", "plan", "apply", "recovery-plan", "recovery-apply"].includes(command), "INVALID_COMMAND");
  while (args.length) {
    const key = args.shift();
    if (["--k3s-sudo", "--runner-contract-from-source"].includes(key)) { requireValue(!options[key], "INVALID_ARGUMENTS"); options[key] = true; continue; }
    requireValue(["--rollout-timeout-seconds", "--portable-target", "--kubeconfig", "--context", "--authority-issuer-image", "--node-readback-image", "--runner-digest", "--runner-source-pin", "--reader-image", "--admission-job-image", "--admission-tools-image", "--buildkit-image", "--role-image-builder-image", "--bundle", "--phase", "--output", "--plan", "--evidence", "--confirm", "--failed-plan", "--failed-evidence", "--incident"].includes(key) && !Object.hasOwn(options, key) && args.length, "INVALID_ARGUMENTS");
    options[key] = args.shift();
  }
  requireValue(command === "prepare" || (!Object.hasOwn(options, "--admission-job-image") &&
    !Object.hasOwn(options, "--admission-tools-image")), "ADMISSION_IMAGES_REQUIRE_PREPARE");
  const withContract = options["--runner-contract-from-source"];
  requireValue(!withContract || options["--runner-source-pin"] && !command.startsWith("recovery-"), "RUNNER_SOURCE_PIN_REQUIRED");
  // Сверяем локальную квитанцию при каждом чтении. Сам bundle не подтверждает происхождение исходника.
  const runnerSource = digest => {
    const pin = options["--runner-source-pin"];
    if (pin === undefined) return [];
    requireValue(pin.startsWith("/") && /^sha256:[0-9a-f]{64}$/.test(digest), "INVALID_RUNNER_SOURCE_PIN");
    const recipe = JSON.parse(execFileSync("python3", ["-B", fileURLToPath(new URL("./role-base-source.py", import.meta.url)),
      "--source-root", fileURLToPath(new URL("../../", import.meta.url)), "--local-pin", pin,
      "--image-digest", digest, ...(withContract ? ["--runner-contract-from-source"] : [])], { encoding: "utf8", timeout: 15000 }));
    requireValue(recipe.baseDockerfile?.imageDigest === digest, "INVALID_RUNNER_SOURCE_PIN");
    requireValue(!withContract || recipe.roleRuntimeContractSHA256, "RUNNER_CONTRACT_SOURCE_REQUIRED");
    return [recipe.baseDockerfile, withContract ? recipe.roleRuntimeContractSHA256 : undefined];
  };
  const buildKitImage = options["--buildkit-image"], roleBuilderImage = options["--role-image-builder-image"];
  requireValue((buildKitImage === undefined && roleBuilderImage === undefined) ||
    (command === "prepare" && buildKitImage && roleBuilderImage), "BUILDKIT_IMAGES_REQUIRE_PREPARE");
  const kubeconfig = options["--kubeconfig"];
  requireValue(typeof kubeconfig === "string" && kubeconfig.startsWith("/") && !/[\r\n\0]/.test(kubeconfig) &&
    lstatSync(kubeconfig).isFile() && !lstatSync(kubeconfig).isSymbolicLink() && realpathSync(kubeconfig) === kubeconfig,
  "EXACT_KUBECONFIG_REQUIRED");
  const context = options["--context"];
  requireValue(typeof context === "string" && context.length > 0 && !/prod/i.test(context), "STAGING_CONTEXT_REQUIRED");
  const rolloutTimeout = options["--rollout-timeout-seconds"];
  if (rolloutTimeout !== undefined) {
    requireValue(["apply", "recovery-apply"].includes(command), "ROLLOUT_TIMEOUT_REQUIRES_APPLY");
    rolloutBudget(buildKitDeploymentName, rolloutTimeout);
  }
  const transport = portableKubeconfig(kubeconfig, context);
  const kubectl = (args, input, timeout = 310_000) => execFileSync(options["--k3s-sudo"] ? "sudo" : "kubectl", [...(options["--k3s-sudo"] ? ["-n", "k3s", "kubectl"] : []), "--kubeconfig", transport, "--context", context, "--namespace", namespace, ...args],
    { encoding: "utf8", input, timeout, maxBuffer: 16 << 20, stdio: [input ? "pipe" : "ignore", "pipe", "pipe"] });
  const patchResource = (kind, name, operations) => withPrivatePatchFile(operations,
    path => kubectl(["patch", kind, name, "--type=json", "--patch-file", path]));
  const waitForDeployment = name => {
    const budget = rolloutBudget(name, rolloutTimeout);
    kubectl(["rollout", "status", `deployment/${name}`, budget.flag], undefined, budget.processMs);
  };
  const get = (kind, name) => JSON.parse(kubectl(["get", kind, name, "-o", "json"]));
  const postgresIdentity = () => {
    const pod = get("pod", "kodex-postgresql-0"), owners = pod.metadata?.ownerReferences?.filter(owner => owner.controller === true) ?? [];
    requireValue(pod.kind === "Pod" && pod.metadata?.name === "kodex-postgresql-0" && pod.metadata.namespace === namespace &&
      /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(pod.metadata.uid ?? "") && !pod.metadata.deletionTimestamp && pod.status?.phase === "Running" &&
      pod.metadata.labels?.["app.kubernetes.io/name"] === "kodex-postgresql" && owners.length === 1 &&
      owners[0].kind === "StatefulSet" && owners[0].name === "kodex-postgresql" && /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(owners[0].uid ?? ""),
    "RUNNER_POLICY_POSTGRES_IDENTITY_INVALID");
    return { pod: pod.metadata.name, uid: pod.metadata.uid, ownerUID: owners[0].uid };
  };
  const ownerDatabase = migrationOwnerDatabase(kubectl, postgresIdentity);
  const ownerState = (pod, backend) => ownerDatabase.read(
    readFileSync(new URL("./runner-policy-readback.sql", import.meta.url), "utf8"), pod, backend);
  const readerImage = options["--reader-image"];
  const readScope = () => {
    const clusterUID = get("namespace", "kube-system").metadata.uid;
    const namespaceUID = get("namespace", namespace).metadata.uid;
    const controller = get("deployment", "image-admission-controller");
    const portableTarget = options["--portable-target"] ? portableRunnerTarget(privateRead(options["--portable-target"]),
      { context, clusterUID, namespaceUID, installation: get("configmap", "kodex-installation-profile") }) : undefined;
    requireValue(!portableTarget || !command.startsWith("recovery-"), "PORTABLE_RECOVERY_NOT_SUPPORTED");
    const targetPin = portableTarget ? { portableTargetSHA256: portableTarget.digest } : {};
    return { clusterUID, namespaceUID, controller, portableTarget, targetPin };
  };
  const scope = readScope();
  const { clusterUID, namespaceUID, controller, portableTarget, targetPin } = scope;

  if (command === "recovery-plan") {
    requireValue(options["--output"] && !options["--confirm"], "READ_ONLY_RECOVERY_PLAN_REQUIRED");
    const plan = planReaderRecovery(controller, privateRead(options["--failed-plan"]), privateRows(options["--failed-evidence"]), readerImage, options["--incident"]);
    record(options["--output"], plan);
    process.stdout.write(`${JSON.stringify({ status: "PLANNED", kind: plan.kind })}\n`);
    return;
  }
  if (command === "recovery-apply") {
    requireValue(options["--confirm"] === "RECOVER-STAGING-RUNNER-POLICY-READER" && options["--evidence"], "RECOVERY_CONFIRMATION_REQUIRED");
    const saved = privateRead(options["--plan"]);
    requireValue(saved.kind === "RUNNER_POLICY_READER_RECOVERY" && saved.context === context && saved.kubeconfig === kubeconfig && saved.clusterUID === clusterUID &&
      saved.namespaceUID === namespaceUID && saved.incident === options["--incident"] && saved.readerImage === readerImage &&
      saved.uid === controller.metadata.uid && saved.resourceVersion === controller.metadata.resourceVersion &&
      fingerprint(saved.before) === fingerprint(controller.spec), "READER_RECOVERY_PLAN_DRIFT");
    const fd = openSync(options["--evidence"], "wx", 0o600);
    const journal = (entry) => { writeSync(fd, `${JSON.stringify({ at: new Date().toISOString(), failedPlanID: saved.failedPlanID, ...entry })}\n`); fsyncSync(fd); };
    try {
      journal({ status: "INTENT", name: "image-admission-controller", incident: saved.incident });
      patchResource("Deployment", "image-admission-controller", [
        { op: "test", path: "/metadata/uid", value: saved.uid }, { op: "test", path: "/metadata/resourceVersion", value: saved.resourceVersion },
        { op: "test", path: "/spec", value: saved.before }, { op: "replace", path: "/spec", value: saved.after },
      ]);
      const readback = get("deployment", "image-admission-controller");
      requireValue(readback.metadata.uid === saved.uid && fingerprint(readback.spec) === fingerprint(saved.after), "READER_RECOVERY_PATCH_UNCONFIRMED");
      waitForDeployment("image-admission-controller");
      const ready = get("deployment", "image-admission-controller");
      requireCompatibleReaderBeforeMaintenance(ready, readerImage);
      journal({ status: "PASS", name: "image-admission-controller" });
      process.stdout.write(`${JSON.stringify({ status: "PASS", kind: saved.kind })}\n`);
    } catch (error) {
      journal({ status: "UNKNOWN", code: "READER_RECOVERY_FAILED" });
      throw error;
    } finally { closeSync(fd); }
    return;
  }
  if (command === "prepare") {
    requireValue(!options["--confirm"] && options["--output"], "READ_ONLY_PREPARATION_REQUIRED");
    const oldName = env(controller, "IMAGE_ADMISSION_CONTROLLER_POLICY_CONFIG_MAP");
    const cp = get("deployment", "control-plane");
    const catalogs = cp.spec.template.spec.volumes.filter((item) => item.name === "role-environments");
    requireValue(catalogs.length === 1, "EXACT_CATALOG_REQUIRED");
    const previousPolicy = get("configmap", oldName);
    const bundle = preparePolicy(previousPolicy, get("imageadmissionpolicyparameters", oldName), get("configmap", catalogs[0].configMap.name),
      options["--runner-digest"], options["--authority-issuer-image"], options["--node-readback-image"], portableTarget, {
        toolsImage: options["--admission-tools-image"], admissionImage: options["--admission-job-image"],
      }, buildKitImage, ...runnerSource(options["--runner-digest"]));
    pinRuntimeContract(bundle, get, portableTarget, undefined, "prepare");
    if (buildKitImage) {
      bundle.buildKit = prepareBuildKitUpgrade(previousPolicy, bundle, get("deployment", buildKitDeploymentName),
        get("deployment", "role-image-builder"), buildKitImage, roleBuilderImage, get("configmap", builderRuntimeConfigName), portableTarget);
    }
    const postgres = postgresIdentity(), postgresBackend = ownerDatabase.identity(postgres);
    if (withContract) {
      const state = ownerState(postgres, postgresBackend);
      requireIdle(state);
      bundle.previous.publications = publishedState(state);
      const old = bootstrapDigests(previousPolicy.data);
      if (state.assistantBootstrap) {
        requireValue(state.assistantBootstrap.image === old.image && state.assistantBootstrap.contract === old.contract,
          "SYSTEM_ASSISTANT_PREDECESSOR_MISMATCH");
      }
      for (const project of state.projectBootstrap) {
        requireValue(Object.entries(old).every(([key, value]) => project[key] === value),
          "PROJECT_IMAGE_PREDECESSOR_MISMATCH");
      }
    }
    record(options["--output"], { ...bundle, kubeconfig, postgres, postgresBackend, clusterUID, namespaceUID, ...targetPin });
    process.stdout.write(`${JSON.stringify({ status: "PREPARED", policy: bundle.resources[0].metadata.name, digest: bundle.resources[0].data.policySHA256 })}\n`);
    return;
  }
  const bundle = privateRead(options["--bundle"]);
  const phase = command === "apply" ? privateRead(options["--plan"]).phase : options["--phase"];
  const observe = selected => observePhase({ command, options, phase, context, kubeconfig, bundle, readerImage,
    runnerSource, withContract, ownerState, get, kubectl, ...selected });
  const initial = observe(scope);
  if (command === "inspect") return;
  const { current, readDB, initialPublications, nextPolicy, afterControlPlane, recomputed,
    confirmContract, confirmLegacyBuilderConfig, confirmedBuildKit, confirmedRoleBuilder, needsSwitchedBuilders } = initial;
  const { guards, operations } = current;
  if (command === "plan") {
    requireValue(options["--output"] && !options["--confirm"], "READ_ONLY_PLAN_REQUIRED");
    record(options["--output"], { ...current, id: randomUUID(), at: new Date().toISOString() });
    process.stdout.write(`${JSON.stringify({ status: "PLANNED", phase, operations: operations.length })}\n`); return;
  }
  requireValue(options["--confirm"] === (portableTarget ? "APPLY-PORTABLE-RUNNER-POLICY" : "APPLY-STAGING-RUNNER-POLICY") && options["--evidence"], "EXPLICIT_CONFIRMATION_REQUIRED");
  const saved = privateRead(options["--plan"]); samePlan(saved, current);
  const fd = openSync(options["--evidence"], "wx", 0o600);
  const journal = (entry) => { writeSync(fd, `${JSON.stringify({ at: new Date().toISOString(), id: saved.id, phase, ...entry })}\n`); fsyncSync(fd); };
  let attempted = false;
  try {
    journal({ status: "STARTED", bundleSHA256: current.bundleSHA256, guards });
    for (const [index, operation] of operations.entries()) {
      const before = readDB();
      requireIdle(before);
      verifyPublishedState(before, initialPublications, nextPolicy, false);
      confirmContract();
      confirmLegacyBuilderConfig();
      if (needsSwitchedBuilders || operation.name === "role-image-builder") {
        confirmedBuildKit(get("deployment", buildKitDeploymentName));
      }
      if (needsSwitchedBuilders) confirmedRoleBuilder(get("deployment", "role-image-builder"));
      let continuation;
      if (phase === "role-image-builder" && index === 1) {
        const fresh = observe(readScope());
        requireValue(fingerprint(privateRead(options["--plan"])) === fingerprint(saved) &&
          fingerprint(privateRead(options["--bundle"])) === current.bundleSHA256, "PLAN_PRECONDITION_CHANGED");
        continuation = confirmBuilderContinuation(saved, initial, fresh, get("deployment", "role-image-builder"));
      }
      journal({ status: "INTENT", kind: operation.kind ?? operation.resource.kind,
        name: operation.name ?? operation.resource.metadata.name, ...continuation?.proof });
      attempted = true;
      if (operation.type === "create") {
        kubectl(["create", "-f", "-"], JSON.stringify(operation.resource));
        requireValue(fingerprint(content(get(operation.resource.kind, operation.resource.metadata.name))) === fingerprint(content(operation.resource)), "CREATE_READBACK_MISMATCH");
      } else {
        patchResource(operation.kind, operation.name, continuation?.patch ?? operation.patch);
        const readback = get(operation.kind, operation.name);
        requireValue(readback.metadata.uid === operation.uid && fingerprint(readback[operation.field]) === operation.afterSHA256, "PATCH_READBACK_MISMATCH");
        if (operation.kind === "Deployment") waitForDeployment(operation.name);
      }
      journal({ status: "APPLIED", kind: operation.kind ?? operation.resource.kind, name: operation.name ?? operation.resource.metadata.name });
      attempted = false;
    }
    if (phase === "role-image-builder" || needsSwitchedBuilders) {
      confirmedBuildKit(get("deployment", buildKitDeploymentName));
      confirmedRoleBuilder(get("deployment", "role-image-builder"));
    }
    const finalDB = readDB();
    requireIdle(finalDB);
    const switched = withContract && phase === "control-plane";
    if (switched) pinRuntimeContract(recomputed, get, portableTarget, bundle.previous.roleRuntimeContractSources, "role-image-builder");
    verifyPublishedState(finalDB, initialPublications, nextPolicy, switched);
    if (withContract) verifyPublishedState(finalDB, bundle.previous.publications, nextPolicy, afterControlPlane || switched);
    journal({ status: "PASS", promotedPinsSHA256: finalDB.promotedPinsSHA256,
      promotedRecordsSHA256: finalDB.promotedRecordsSHA256, promotedArtifactCount: finalDB.promotedArtifactCount,
      publicationSHA256: fingerprint(publishedState(finalDB)) });
    process.stdout.write(`${JSON.stringify({ status: "PASS", phase, id: saved.id })}\n`);
  } catch (error) {
    journal({ status: attempted ? "UNKNOWN" : "FAIL", code: "RUNNER_POLICY_TRANSITION_FAILED" }); throw error;
  } finally { closeSync(fd); }
}

// Один и тот же расчёт для исходного плана, apply и остатка после долгого rollout.
// У повторного чтения нет пути к patch, create или открытию окна обслуживания.
function observePhase({ command, options, phase, context, kubeconfig, bundle, readerImage, runnerSource,
  withContract, ownerState, get, kubectl, clusterUID, namespaceUID, controller, portableTarget, targetPin }) {
  requireValue(bundle.kubeconfig === kubeconfig && bundle.clusterUID === clusterUID && bundle.namespaceUID === namespaceUID && bundle.portableTargetSHA256 === portableTarget?.digest, "CLUSTER_IDENTITY_CHANGED");
  validateMigrationDatabaseIdentity(bundle.postgresBackend);
  const previousPolicy = get("configmap", bundle.previous.policyName), nextPolicy = bundle.resources[0].data;
  const admissionImages = previousPolicy.data.toolsImage !== nextPolicy.toolsImage ||
    previousPolicy.data.admissionImage !== nextPolicy.admissionImage
    ? { toolsImage: nextPolicy.toolsImage, admissionImage: nextPolicy.admissionImage }
    : undefined;
  const recomputed = preparePolicy(previousPolicy, get("imageadmissionpolicyparameters", bundle.previous.policyName),
    get("configmap", bundle.previous.catalogName), bundle.resources[0].data.trustedRoleBaseDigest,
    nextPolicy.authorityIssuerImage !== previousPolicy.data.authorityIssuerImage ? nextPolicy.authorityIssuerImage : undefined,
    nextPolicy.nodeReadbackImage !== previousPolicy.data.nodeReadbackImage ? nextPolicy.nodeReadbackImage : undefined,
    portableTarget, admissionImages, bundle.buildKit?.daemon?.image, ...runnerSource(nextPolicy.trustedRoleBaseDigest));
  const cp = get("deployment", "control-plane"), builder = get("deployment", "role-image-builder"), gateway = get("deployment", "control-api-gateway");
  const runtime = withContract ? get("deployment", "runtime-controller") : undefined;
  const currentResource = (kind, name) => kind === "deployment" ?
    [cp, builder, runtime].find(item => item?.metadata.name === name) : get(kind, name);
  pinRuntimeContract(recomputed, currentResource, portableTarget, bundle.previous.roleRuntimeContractSources,
    command === "inspect" ? "inspect" : phase);
  if (withContract) {
    requireValue(bundle.previous.publications, "CONTRACT_PUBLICATION_BASELINE_REQUIRED");
    recomputed.previous.publications = bundle.previous.publications;
  }
  if (bundle.buildKit) {
    requireValue(bundle.buildKit.previousBuilderSHA256 === previousPolicy.data.builderSHA256, "BUILDKIT_PREDECESSOR_POLICY_CHANGED");
    recomputed.buildKit = bundle.buildKit;
  }
  requireValue(fingerprint({ ...recomputed, kubeconfig, postgres:bundle.postgres, postgresBackend:bundle.postgresBackend, clusterUID, namespaceUID, ...targetPin }) === fingerprint(bundle), "BUNDLE_OR_PREDECESSOR_CHANGED");
  const readDB = () => ownerState(bundle.postgres, bundle.postgresBackend);
  const database = readDB();
  const initialPublications = publishedState(database);
  const afterControlPlane = ["role-image-builder", "controller", "resume", "open"].includes(phase);
  if (withContract && command !== "inspect") {
    verifyPublishedState(database, bundle.previous.publications, nextPolicy, afterControlPlane);
  }
  const buildkit = get("deployment", buildKitDeploymentName);
  const confirmLegacyBuilderConfig = () => {
    const pin = bundle.buildKit?.legacyConfig;
    if (!pin) return;
    const current = get("configmap", builderRuntimeConfigName);
    requireStaging(current, portableTarget);
    requireValue(current.kind === "ConfigMap" && current.metadata.name === builderRuntimeConfigName &&
      current.metadata.uid === pin.uid && fingerprint(current.data) === pin.dataSHA256, "BUILDER_RUNTIME_CONFIG_CHANGED");
  };
  if (bundle.buildKit) {
    confirmLegacyBuilderConfig();
    requireBuildKitDeployment(buildkit, bundle.buildKit.daemon, phase === "maintenance" ? "previous" : "either");
    requireBuildKitDeployment(builder, bundle.buildKit.worker, phase === "maintenance" ? "previous" : "either");
  }
  const confirmedBuildKit = (current) => {
    requireValue(current.metadata.uid === buildkit.metadata.uid, "BUILDKIT_DEPLOYMENT_CHANGED");
    const policy = bundle.resources[0];
    if (bundle.buildKit) requireBuildKitDeployment(current, bundle.buildKit.daemon, "next");
    planBuildKitSpec(current, policy, policy, portableTarget);
  };
  const confirmedRoleBuilder = (current) => {
    if (bundle.buildKit) requireBuildKitDeployment(current, bundle.buildKit.worker, "next");
    requireValue(current.metadata.uid === builder.metadata.uid &&
      fingerprint(planDeployment(current, bundle, "role-image-builder", readerImage, portableTarget).next) ===
        fingerprint(current.spec), "ALL_BUILDERS_MUST_SWITCH_FIRST");
  };
  const binding = get("validatingadmissionpolicybinding", "kodex-image-admission-controller-jobs");
  const admission = get("validatingadmissionpolicy", "kodex-image-admission-controller-jobs");
  requireValue(admission.spec?.failurePolicy === "Fail", "CLOSED_ADMISSION_POLICY_REQUIRED");
  const role = get("role", "image-admission-controller");
  const jobs = JSON.parse(kubectl(["get", "jobs", "-l", "kodex.dev/image-admission-orchestrated=true", "-o", "json"])).items;
  const pvcs = JSON.parse(kubectl(["get", "persistentvolumeclaims", "-l", "kodex.dev/image-admission-orchestrated=true", "-o", "json"])).items;
  const activeJobs = jobs.filter((job) => !job.status?.conditions?.some((item) => ["Complete", "Failed"].includes(item.type) && item.status === "True"));
  const guards = { cp: { uid: cp.metadata.uid, spec: fingerprint(cp.spec) }, builder: { uid: builder.metadata.uid, spec: fingerprint(builder.spec) },
    ...(runtime ? { runtime: { uid: runtime.metadata.uid, spec: fingerprint(runtime.spec) } } : {}),
    buildkit: { uid: buildkit.metadata.uid, spec: fingerprint(buildkit.spec) },
    controller: { uid: controller.metadata.uid, spec: fingerprint(controller.spec) }, binding: { uid: binding.metadata.uid, spec: fingerprint(binding.spec) },
    role: { uid: role.metadata.uid, rules: fingerprint(role.rules) }, admission: { uid: admission.metadata.uid, spec: fingerprint(admission.spec) },
    gateway: { uid: gateway.metadata.uid, spec: fingerprint(gateway.spec), annotations: fingerprint(gateway.metadata.annotations ?? {}) },
    promotedArtifactCount: database.promotedArtifactCount, promotedPinsSHA256: database.promotedPinsSHA256,
    promotedRecordsSHA256: database.promotedRecordsSHA256, publicationSHA256: fingerprint(initialPublications) };
  if (command === "inspect") {
    requireValue(options["--output"] && !options["--confirm"], "INSPECTION_OUTPUT_REQUIRED");
    let verified;
    if (options["--plan"]) {
      const saved = privateRead(options["--plan"]);
      const targets = { cp, builder, buildkit, controller, binding, role, admission, gateway };
      if (saved.phase === "schema") targets.crd = get("customresourcedefinition", "imageadmissionpolicyparameters.supplychain.kodex.dev");
      requireIdle(database);
      if (withContract) verifyPublishedState(database, bundle.previous.publications, nextPolicy,
        ["control-plane", "role-image-builder", "controller", "resume", "open"].includes(saved.phase));
      verified = inspectPolicyPhase(saved, { context, kubeconfig, clusterUID, namespaceUID, ...targetPin },
        bundle, guards, targets, get);
    }
    record(options["--output"], { at: new Date().toISOString(), clusterUID, namespaceUID, guards, database, verified,
      activeAdmissionJobs: activeJobs.length, admissionWorkspaces: pvcs.length, policyName: env(controller, "IMAGE_ADMISSION_CONTROLLER_POLICY_CONFIG_MAP") });
    process.stdout.write(`${JSON.stringify({ status: "INSPECTED", activeAdmissionJobs: activeJobs.length, admissionWorkspaces: pvcs.length })}\n`);
    return;
  }
  requireValue(phases.includes(phase), "INVALID_PHASE");
  requireIdle(database);
  if (phase === "maintenance") {
    requireCompatibleReaderBeforeMaintenance(controller, readerImage);
    planBuildKitSpec(buildkit, previousPolicy, bundle.resources[0], portableTarget, bundle.buildKit?.daemon.image);
  }
  const needsSwitchedBuilders = ["controller", "resume", "open"].includes(phase);
  if (needsSwitchedBuilders) {
    confirmedBuildKit(buildkit);
    confirmedRoleBuilder(builder);
  }
  if (phase !== "maintenance") {
    const maintenance = JSON.parse(gateway.metadata.annotations?.["kodex.dev/runner-policy-maintenance"] ?? "null");
    requireValue(gateway.spec.replicas === 0 && (gateway.status?.replicas ?? 0) === 0 && maintenance?.bundleSHA256 === fingerprint(bundle), "APPLICATION_MAINTENANCE_REQUIRED");
  }
  if (!["maintenance", "reader", "open"].includes(phase)) {
    requireDrainedInventory(phase, activeJobs.length, pvcs.length);
    requireValue(env(controller, "IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS") === "true" &&
      controller.spec.template.spec.containers.find((item) => item.name === controller.metadata.name)?.image === readerImage,
    "PAUSED_COMPATIBLE_IDLE_READER_REQUIRED");
  }
  const operations = [], policyUIDs = [];
  const confirmContract = () => {
    if (!withContract || phase !== "open") return;
    for (const resource of bundle.resources) {
      requireValue(fingerprint(content(get(resource.kind, resource.metadata.name))) === fingerprint(content(resource)),
        "PREPARED_RESOURCES_REQUIRED");
    }
    pinRuntimeContract(recomputed, get, portableTarget, bundle.previous.roleRuntimeContractSources, phase);
  };
  confirmContract();
  const patch = (resource, field, next) => {
    if (fingerprint(resource[field]) === fingerprint(next)) return;
    operations.push({ type: "patch", kind: resource.kind, name: resource.metadata.name, uid: resource.metadata.uid,
      patch: [{ op: "test", path: "/metadata/uid", value: resource.metadata.uid }, { op: "test", path: "/metadata/resourceVersion", value: resource.metadata.resourceVersion },
        { op: "replace", path: `/${field}`, value: next }], afterSHA256: fingerprint(next), field });
  };
  if (phase === "maintenance" || phase === "open") {
    if (phase === "open") requireValue(env(controller, "IMAGE_ADMISSION_CONTROLLER_POLICY_CONFIG_MAP") === bundle.resources[0].metadata.name &&
      env(controller, "IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS") === "false" &&
      [cp, builder, controller].every((item) => item.status?.availableReplicas === item.spec.replicas), "RESUMED_CONSUMERS_REQUIRED");
    const change = planGatewayMaintenance(gateway, fingerprint(bundle), phase === "open", portableTarget);
    operations.push({ type: "patch", kind: gateway.kind, name: gateway.metadata.name, uid: gateway.metadata.uid, field: "spec", afterSHA256: fingerprint(change.spec),
      patch: [{ op: "test", path: "/metadata/uid", value: gateway.metadata.uid }, { op: "test", path: "/metadata/resourceVersion", value: gateway.metadata.resourceVersion },
        { op: "add", path: "/metadata/annotations", value: change.annotations }, { op: "replace", path: "/spec", value: change.spec }] });
  } else if (phase === "schema" || phase === "admission") {
    requireValue(bundle.resources[0].data.authorityIssuerImage && env(controller,"IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS") === "true" &&
      controller.spec.template.spec.containers.find(c=>c.name==="image-admission-controller").image === readerImage, "COMPATIBLE_PAUSED_ISSUER_READER_REQUIRED");
    if (phase === "schema") {
      const crd=get("customresourcedefinition","imageadmissionpolicyparameters.supplychain.kodex.dev"),spec=structuredClone(crd.spec);
      const property={type:"string",pattern:"^[a-z0-9][a-z0-9./:_-]*@sha256:[a-f0-9]{64}$"};
      requireValue(spec.versions?.length===1 && spec.versions[0].schema?.openAPIV3Schema?.properties?.spec?.properties?.authorityImage,"EXACT_PARAMETERS_SCHEMA_REQUIRED");
      const fields=spec.versions[0].schema.openAPIV3Schema.properties.spec.properties;
      requireValue(!fields.authorityIssuerImage || fingerprint(fields.authorityIssuerImage)===fingerprint(property),"ISSUER_SCHEMA_DRIFT");fields.authorityIssuerImage=property;patch(crd,"spec",spec);
    } else {
      const admission=get("validatingadmissionpolicy","kodex-image-admission-controller-jobs");
      patch(admission,"spec",applyIssuerAdmissionTransition(admission.spec));
    }
  } else if (phase === "resources") {
    if (bundle.resources[0].data.authorityIssuerImage) {
      const crd=get("customresourcedefinition","imageadmissionpolicyparameters.supplychain.kodex.dev");
      const property=crd.spec.versions?.[0]?.schema?.openAPIV3Schema?.properties?.spec?.properties?.authorityIssuerImage;
      const admission=get("validatingadmissionpolicy","kodex-image-admission-controller-jobs");
      requireValue(property?.type==="string" && property.pattern==="^[a-z0-9][a-z0-9./:_-]*@sha256:[a-f0-9]{64}$" &&
        admission.spec.validations.filter(rule=>rule.expression.includes("variables.pod.initContainers[1].image == (has(params.spec.authorityIssuerImage) ? params.spec.authorityIssuerImage : params.spec.authorityImage)")).length===1,
        "ADDITIVE_ISSUER_SCHEMA_AND_ADMISSION_REQUIRED");
    }
    for (const resource of bundle.resources) {
      const current = JSON.parse(kubectl(["get", resource.kind, resource.metadata.name, "--ignore-not-found", "-o", "json"]) || "null");
      if (current) requireValue(fingerprint(content(current)) === fingerprint(content(resource)) && current.metadata.labels?.["kodex.dev/owner-intent"] === "true", "EXISTING_REVISION_CONFLICT");
      else operations.push({ type: "create", resource });
    }
  } else {
    if (phase !== "reader") for (const resource of bundle.resources) {
      const live = get(resource.kind, resource.metadata.name);
      requireValue(fingerprint(content(live)) === fingerprint(content(resource)), "PREPARED_RESOURCES_REQUIRED");
      if (phase === "role-image-builder") {
        requireValue(live.metadata.uid && !live.metadata.deletionTimestamp, "PREPARED_RESOURCES_REQUIRED");
        policyUIDs.push(live.metadata.uid);
      }
    }
    if (phase === "binding") {
      const change = planBinding(binding, role, bundle, portableTarget);
      patch(role, "rules", change.rules); patch(binding, "spec", change.spec);
    } else {
      if (!["reader"].includes(phase)) requireValue(binding.spec.paramRef.name === bundle.resources[0].metadata.name &&
        binding.spec.paramRef.parameterNotFoundAction === "Deny", "NEW_CLOSED_BINDING_REQUIRED");
      if (["controller", "resume"].includes(phase)) {
        requireValue(policyEnvironmentValue(cp.spec.template.spec.containers.find(item => item.name === "control-plane"), "CONTROL_PLANE_IMAGE_POLICY_SHA256", bundle.resources[0]) === bundle.resources[0].data.policySHA256 &&
          cp.spec.template.spec.volumes.find((item) => item.name === "role-environments")?.configMap?.name === bundle.resources[2].metadata.name,
          "ALL_CONSUMERS_MUST_SWITCH_FIRST");
      }
      if (phase === "role-image-builder") {
        patch(buildkit, "spec", planBuildKitSpec(buildkit, previousPolicy, bundle.resources[0], portableTarget, bundle.buildKit?.daemon.image));
      }
      const target = phase === "control-plane" ? cp : phase === "role-image-builder" ? builder : controller;
      if (phase === "resume") {
        const rules = planBinding(binding, role, bundle, portableTarget).rules;
        for (const rule of rules) if (rule.resources?.some((resource) => ["configmaps", "imageadmissionpolicyparameters"].includes(resource))) {
          rule.resourceNames = [bundle.resources[0].metadata.name];
        }
        patch(role, "rules", rules);
      }
      patch(target, "spec", planDeployment(target, bundle, phase, readerImage, portableTarget).next);
    }
  }
  const current = { version: 1, context, kubeconfig, clusterUID, namespaceUID, ...targetPin, phase, readerImage, bundleSHA256: fingerprint(bundle), guards, operations };
  return { current, readDB, initialPublications, nextPolicy, afterControlPlane, recomputed, policyUIDs,
    builder, buildkit, cp, runtime, controller, confirmContract, confirmLegacyBuilderConfig,
    confirmedBuildKit, confirmedRoleBuilder, needsSwitchedBuilders };
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try { main(process.argv.slice(2)); } catch (error) {
    // Только закрытый диагностический код; вывод дочернего kubectl может содержать приватные данные.
    const code = /^[A-Z][A-Z_]{1,100}$/.test(error?.message ?? "") ? error.message : "RUNNER_POLICY_TRANSITION_FAILED";
    process.stderr.write(`${code}: inspect authoritative state before another operation\n`); process.exitCode = 1;
  }
}
