import { createHash } from "node:crypto";
import { fingerprint } from "./scoped-release.mjs";

export const policyBase = "kodex-image-admission-policy";
export const namespace = "kodex-system";
export const toolsDigestAnnotation = "kodex.dev/admission-tools-sha256";
export const contractAnnotation = "kodex.dev/runner-contract-upgrade-sha256";
export const buildKitDeploymentName = "kodex-buildkit";
export const builderRuntimeConfigName = "role-image-builder-runtime";
const builderDigestKey = "ROLE_IMAGE_BUILDER_EXPECTED_BUILDER_SHA256";
const digestPattern = /^sha256:[a-f0-9]{64}$/;
const imagePattern = /^[a-z0-9][a-z0-9./:_-]*@sha256:[a-f0-9]{64}$/;
const buildKitImagePattern = /^moby\/buildkit:v[0-9]+\.[0-9]+\.[0-9]+@sha256:([a-f0-9]{64})$/;
const roleBuilderImagePattern = /^[a-z0-9][a-z0-9.:-]*\/kodex\/role-image-builder@sha256:[a-f0-9]{64}$/;
const requireValue = (value, code) => { if (!value) throw new Error(code); };

// Один и тот же exact переход используется при записи policy и проверке её происхождения.
export function applyIssuerAdmissionTransition(spec) {
  const result = structuredClone(spec);
  const before = "variables.pod.initContainers[1].image == params.spec.authorityImage";
  const after = "variables.pod.initContainers[1].image == (has(params.spec.authorityIssuerImage) ? params.spec.authorityIssuerImage : params.spec.authorityImage)";
  const matches = result.validations.filter(rule => rule.expression.includes(before) || rule.expression.includes(after));
  requireValue(matches.length === 1, "EXACT_ISSUER_ADMISSION_RULE_REQUIRED");
  matches[0].expression = matches[0].expression.replace(before, after);
  return result;
}

export function policyToolsDigest(policy) {
  const image = policy?.data?.toolsImage;
  requireValue(typeof image === "string" && imagePattern.test(image), "EXACT_TOOLS_IMAGE_REQUIRED");
  return image.split("@")[1];
}

export function policyDigest(data) {
  const entries = Object.entries(data).filter(([key]) => !["orchestrationRevision", "policySHA256"].includes(key));
  requireValue(entries.every(([key, value]) => /^[A-Za-z][A-Za-z0-9]*$/.test(key) && typeof value === "string" && /^[\x20-\x7e]*$/.test(value)), "POLICY_STRING_MAP_REQUIRED");
  entries.sort(([a], [b]) => a < b ? -1 : a > b ? 1 : 0);
  return createHash("sha256").update(`${JSON.stringify(Object.fromEntries(entries))}\n`).digest("hex");
}

// Repository выводится только из выбранной immutable policy; caller alias не принимается.
export function runnerPullReference(data, digest) {
  const host = data?.pullRegistryHost;
  requireValue(typeof host === "string" && host.length <= 253 &&
    /^(?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/.test(host) &&
    data.promotedPullRepository === `${host}/kodex/roles` &&
    /^[1-9][0-9]*$/.test(data.pullCredentialGeneration ?? "") &&
    Number.isSafeInteger(Number(data.pullCredentialGeneration)) && digestPattern.test(digest),
  "POLICY_RUNNER_PULL_REPOSITORY_INVALID");
  return `${host}/kodex/agent-runner@${digest}`;
}

export function requireStaging(resource, target) {
  if (target) { requireValue(target.allows(resource), "PORTABLE_RUNNER_RESOURCE_REJECTED"); return; }
  const m = resource?.metadata;
  const stableDeployment = resource?.kind === "Deployment" && m?.labels?.["kodex.dev/local-profile"] === "stable" &&
    m.labels["kodex.dev/environment"] === "staging";
  requireValue(m?.namespace === namespace && /^[a-f0-9-]{36}$/.test(m.uid ?? "") && /^\d+$/.test(m.resourceVersion ?? "") &&
    !m.deletionTimestamp && m.labels?.["app.kubernetes.io/part-of"] === "kodex" &&
    (m.labels?.["kodex.dev/local-profile"] === "hot-reload" || stableDeployment), "EXACT_STAGING_RESOURCE_REQUIRED");
}

export function requireIdle(state, now = Date.now()) {
  requireValue(Number.isFinite(Date.parse(state?.at)) && now - Date.parse(state.at) >= -5000 && now - Date.parse(state.at) < 30_000 &&
    ["openBuilds", "pendingAdmissions", "pendingPromotions", "activeRuntimeRuns", "claimedRuntimeLeases"].every((key) => state[key] === 0) &&
    Number.isSafeInteger(state.promotedArtifactCount) && state.promotedArtifactCount >= 0 && /^[a-f0-9]{64}$/.test(state.promotedPinsSHA256 ?? ""), "FRESH_IDLE_OWNER_STATE_REQUIRED");
}

const sha = value => createHash("sha256").update(value).digest("hex");
const publicationError = "PUBLISHED_ARTIFACTS_CHANGED";

// Порядок полей соответствует json.Marshal(RoleImageRecipeInput) в CP.
// digestBytes добавляет нулевой байт после каждой части, включая последнюю.
export function bootstrapSpecification(data) {
  const image = data.nodeReadbackImage, digest = data.trustedRoleBaseDigest, contract = data.roleRuntimeContractSHA256;
  return JSON.stringify({ BaseImageReference: image.split("@")[0], BaseImageDigest: digest,
    SourceRef: "platform-owned:default-role-image", SourceRevision: digest, SourceSHA256: digest.slice(7),
    ContextRef: image, ContextSHA256: digest.slice(7), BuilderSHA256: contract, FrontendSHA256: contract,
    InstallationBlock: "", ToolchainSHA256: contract, EnvironmentKey: "system-base", PackageKeys: null, ToolKeys: null,
    Platforms: [{ OS: "linux", Architecture: "amd64", Variant: "" }], Packages: null, Tools: null, Dockerfile: "FROM " + image + "\n" });
}

export function bootstrapDigests(data) {
  const image = data.nodeReadbackImage, digest = data.trustedRoleBaseDigest, contract = data.roleRuntimeContractSHA256;
  const spec = bootstrapSpecification(data);
  return { image: sha(image), contract, policy: data.policySHA256, revision: Number(data.policyRevision),
    spec: sha(spec), build: sha(spec + "\0" + contract + "\0"), provenance: sha("platform-owned-bootstrap\0" + image + "\0"),
    evidence: sha("platform-owned-bootstrap-evidence\0" + digest + "\0") };
}

export function publishedState(database) {
  const { promotedArtifactCount: count, promotedPinsSHA256: pins, promotedRecordsSHA256: records,
    assistantBootstrap: assistant, projectBootstrap: projects } = database;
  const digest = value => /^[a-f0-9]{64}$/.test(value ?? "");
  const counter = value => Number.isSafeInteger(value) && value > 0;
  const valid = item => digest(item?.owner) && digest(item.transaction) && counter(item.generation) && counter(item.recipeVersion);
  requireValue(Number.isSafeInteger(count) && count >= 0 && digest(pins) && digest(records) &&
    (assistant === null || valid(assistant) && counter(assistant.version)) &&
    Array.isArray(projects) && projects.every(item => valid(item) && digest(item.project) &&
      digest(item.targets) && digest(item.parents) && counter(item.versions) && counter(item.environments) &&
      item.versions >= item.environments) &&
    new Set(projects.map(item => item.owner)).size === projects.length &&
    new Set(projects.map(item => item.project)).size === projects.length,
  publicationError);
  return { count, pins, records, assistant, projects };
}

// Не исключаем исторические системные записи. Убирается только текущая
// подтверждённая активация, и остаток совпадает со всем исходным множеством.
export function verifyPublishedState(database, baseline, successor, switched) {
  const current = publishedState(database);
  const added = Number(Boolean(baseline.assistant)) + baseline.projects.length;
  if (!switched || added === 0) {
    requireValue(fingerprint(current) === fingerprint(baseline), publicationError);
    return;
  }
  const transaction = (current.assistant ?? current.projects[0])?.transaction;
  const expected = old => ({ ...bootstrapDigests(successor), owner: old.owner, created: true,
    transaction, generation: old.generation + 1, recipeVersion: old.recipeVersion + 2 });
  requireValue(current.count === baseline.count + added && database.priorPinsSHA256 === baseline.pins &&
    database.priorRecordsSHA256 === baseline.records && current.projects.length === baseline.projects.length &&
    (baseline.assistant === null ? current.assistant === null : current.assistant !== null &&
      transaction !== baseline.assistant.transaction && fingerprint(current.assistant) ===
        fingerprint({...expected(baseline.assistant), version:baseline.assistant.version + 1})),
  publicationError);
  // Порядок задаётся отпечатком владельца. Одно окружение может иметь несколько
  // разных привязок, и каждая должна указывать на своего непосредственного родителя.
  for (const [index, old] of baseline.projects.entries()) {
    const { targets, ...project } = current.projects[index];
    requireValue(targets !== old.targets && transaction !== old.transaction &&
      fingerprint(project) === fingerprint({...expected(old), project:old.project,
        environments:old.environments, versions:old.versions, parents:old.targets}), publicationError);
  }
}

// Конфигурационная фаза сохраняет прежнюю policy и опубликованные привязки.
export function preparePolicy(policy, parameters, catalog, runnerDigest, authorityIssuerImage, nodeReadbackImage, target, admissionImages = {}, buildKitImage, baseDockerfile, contractSHA256) {
  [policy, parameters, catalog].forEach(resource => requireStaging(resource, target));
  requireValue(policy.kind === "ConfigMap" && policy.immutable === true && policy.metadata.labels["kodex.dev/owner-intent"] === "true" &&
    parameters.kind === "ImageAdmissionPolicyParameters" && parameters.metadata.name === policy.metadata.name &&
    fingerprint(parameters.spec) === fingerprint(policy.data) && policyDigest(policy.data) === policy.data.policySHA256 &&
    (policy.metadata.name === policyBase || policy.metadata.name === `${policyBase}-${policy.data.policySHA256.slice(0, 32)}`), "CURRENT_POLICY_BINDING_INVALID");
  const keys = ["toolsImage", "admissionImage"];
  const replaceAdmissionImages = keys.some(key => admissionImages[key] !== undefined);
  if (replaceAdmissionImages) {
    requireValue(keys.every(key => typeof admissionImages[key] === "string" &&
      imagePattern.test(admissionImages[key]) && imagePattern.test(policy.data[key]) &&
      admissionImages[key].split("@")[0] === policy.data[key].split("@")[0]) &&
      keys.some(key => admissionImages[key] !== policy.data[key]), "NEW_EXACT_ADMISSION_IMAGE_PAIR_REQUIRED");
  }
  const builderSHA256 = buildKitImagePattern.exec(buildKitImage ?? "")?.[1];
  requireValue(buildKitImage === undefined || builderSHA256 && builderSHA256 !== policy.data.builderSHA256,
    "NEW_EXACT_BUILDKIT_IMAGE_REQUIRED");
  requireValue(catalog.kind === "ConfigMap" && typeof catalog.data?.["catalog.json"] === "string" &&
    Object.keys(catalog.data).length === 1 && digestPattern.test(runnerDigest) &&
    (runnerDigest !== policy.data.trustedRoleBaseDigest || authorityIssuerImage !== undefined || nodeReadbackImage !== undefined ||
      replaceAdmissionImages || builderSHA256), "NEW_RUNNER_AND_EXACT_CATALOG_REQUIRED");
  const runnerChange = runnerDigest !== policy.data.trustedRoleBaseDigest;
  requireValue(!runnerChange || nodeReadbackImage !== undefined, "NEW_RUNNER_NODE_READBACK_IMAGE_REQUIRED");
  const issuerChange = authorityIssuerImage !== undefined;
  requireValue(!issuerChange || /^[a-z0-9][a-z0-9./:_-]*@sha256:[a-f0-9]{64}$/.test(authorityIssuerImage) && authorityIssuerImage !== (policy.data.authorityIssuerImage ?? policy.data.authorityImage), "NEW_EXACT_AUTHORITY_ISSUER_REQUIRED");
  const nodeReadbackChange = nodeReadbackImage !== undefined;
  requireValue(!nodeReadbackChange || nodeReadbackImage === runnerPullReference(policy.data, runnerDigest) &&
    nodeReadbackImage !== policy.data.nodeReadbackImage,
  "NEW_EXACT_NODE_READBACK_IMAGE_REQUIRED");
  const revision = Number(policy.data.policyRevision);
  requireValue(Number.isSafeInteger(revision) && revision > 0 && revision < Number.MAX_SAFE_INTEGER, "POLICY_REVISION_INVALID");
  if (contractSHA256 !== undefined) {
    requireValue(runnerChange && baseDockerfile && !issuerChange && !replaceAdmissionImages && !builderSHA256 &&
      policy.data.roleRuntimeContractRevision === "5" && policy.data.roleRuntimeContractSHA256 !== contractSHA256 &&
      [policy.data.roleRuntimeContractSHA256, contractSHA256].every(value =>
        typeof value === "string" && /^[a-f0-9]{64}$/.test(value) && value !== "0".repeat(64)),
    "EXACT_RUNNER_CONTRACT_TRANSITION_REQUIRED");
  }
  const data = { ...policy.data, policyRevision: String(revision + 1), trustedRoleBaseDigest: runnerDigest,
    ...(contractSHA256 ? {roleRuntimeContractSHA256: contractSHA256} : {}),
    ...(issuerChange ? {authorityIssuerImage} : {}), ...(nodeReadbackChange ? {nodeReadbackImage} : {}),
    ...(builderSHA256 ? {builderSHA256} : {}),
    ...(replaceAdmissionImages ? { toolsImage: admissionImages.toolsImage, admissionImage: admissionImages.admissionImage } : {}) };
  data.policySHA256 = policyDigest(data);
  const name = `${policyBase}-${data.policySHA256.slice(0, 32)}`;
  requireValue(policy.metadata.annotations?.[toolsDigestAnnotation] === policyToolsDigest(policy), "TOOLS_ANNOTATION_MISMATCH");
  const toolsDigest = policyToolsDigest({ data });
  const nextCatalog = JSON.parse(catalog.data["catalog.json"]);
  requireValue(nextCatalog.schemaVersion === 1 && Array.isArray(nextCatalog.environments), "CATALOG_SCHEMA_INVALID");
  const bases = nextCatalog.environments.filter((item) => item.key === "standard");
  requireValue(bases.length === 1 && bases[0].available === true && bases[0].baseImageReference === data.trustedRoleBaseRepository &&
    bases[0].baseImageDigest === policy.data.trustedRoleBaseDigest, "CATALOG_BASE_BINDING_INVALID");
  if (baseDockerfile !== undefined) {
    requireValue(runnerChange && baseDockerfile?.imageDigest === runnerDigest &&
      ["full-runtime", "local-runtime"].includes(baseDockerfile.target) &&
      /^[a-f0-9]{40}$/.test(baseDockerfile.sourceRevision) &&
      typeof baseDockerfile.dockerfile === "string" && baseDockerfile.dockerfile.length > 0 &&
      Buffer.byteLength(baseDockerfile.dockerfile) < 110000 &&
      createHash("sha256").update(baseDockerfile.dockerfile).digest("hex") === baseDockerfile.dockerfileSha256,
      "RUNNER_BASE_SOURCE_MISMATCH");
    bases[0].baseDockerfile = baseDockerfile;
  } else if (runnerChange) delete bases[0].baseDockerfile;
  // Локальная пересборка не подтверждает публикацию нового дайджеста в GHCR.
  if (runnerChange) delete bases[0].publicBaseImage;
  bases[0].baseImageDigest = runnerDigest;
  const catalogData = runnerDigest === policy.data.trustedRoleBaseDigest ? {...catalog.data} : { "catalog.json": `${JSON.stringify(nextCatalog, null, 2)}\n` };
  const catalogName = runnerDigest === policy.data.trustedRoleBaseDigest ? catalog.metadata.name : `kodex-role-environments-${fingerprint(catalogData).slice(0, 32)}`;
  const metadata = (original, nextName) => ({ name: nextName, namespace, labels: { ...original.metadata.labels, "kodex.dev/owner-intent": "true" } });
  return { version: 1, previous: { policyName: policy.metadata.name, policyUID: policy.metadata.uid, policySHA256: policy.data.policySHA256,
    ...(contractSHA256 ? {roleRuntimeContractSHA256: policy.data.roleRuntimeContractSHA256,
      nodeReadbackImage: policy.data.nodeReadbackImage} : {}),
    catalogName: catalog.metadata.name, catalogUID: catalog.metadata.uid, catalogSHA256: fingerprint(catalog.data) },
  resources: [
    { apiVersion: "v1", kind: "ConfigMap", metadata: { ...metadata(policy, name), annotations: { [toolsDigestAnnotation]: toolsDigest,
      ...(contractSHA256 ? {[contractAnnotation]: contractSHA256} : {}) } }, immutable: true, data },
    { apiVersion: parameters.apiVersion, kind: parameters.kind, metadata: metadata(parameters, name), spec: data },
    { apiVersion: "v1", kind: "ConfigMap", metadata: metadata(catalog, catalogName), immutable: true, data: catalogData },
  ] };
}

function application(deployment, target, inspection = false) {
  requireStaging(deployment, target);
  const name = deployment.metadata.name;
  requireValue(deployment.kind === "Deployment" && ["control-plane", "role-image-builder", "runtime-controller", "image-admission-controller", buildKitDeploymentName].includes(name) &&
    (inspection || !deployment.spec.paused && deployment.spec.replicas > 0), "EXACT_DEPLOYMENT_REQUIRED");
  requireValue(inspection || deployment.status?.observedGeneration >= deployment.metadata.generation &&
    ["replicas", "updatedReplicas", "readyReplicas", "availableReplicas"].every((key) => deployment.status[key] === deployment.spec.replicas), "COMPLETED_HEALTHY_ROLLOUT_REQUIRED");
  const next = structuredClone(deployment.spec);
  const containerName = name === buildKitDeploymentName ? "buildkitd" : name;
  const containers = next.template.spec.containers.filter((item) => item.name === containerName);
  requireValue(containers.length === 1, "APPLICATION_CONTAINER_REQUIRED");
  return { next, app: containers[0] };
}

// Проекция readiness повторяет exact pin действующего сборщика. Сохранённая новая основа допускает перепланирование.
export function planBuildKitSpec(deployment, previousPolicy, nextPolicy, target, buildKitImage) {
  const { next, app } = application(deployment, target);
  const policy = nextPolicy.data;
  const pod = next.template.spec;
  const annotations = next.template.metadata.annotations;
  const digestKey = "kodex.dev/trusted-role-base-digest";
  const digest = annotations?.[digestKey];
  const observedBuilderSHA256 = buildKitImagePattern.exec(app.image ?? "")?.[1];
  const targetBuilderSHA256 = buildKitImagePattern.exec(buildKitImage ?? "")?.[1];
  requireValue(deployment.metadata.name === buildKitDeploymentName &&
    pod.serviceAccountName === buildKitDeploymentName && pod.hostUsers === false &&
    observedBuilderSHA256 && (buildKitImage === undefined
      ? observedBuilderSHA256 === policy.builderSHA256
      : targetBuilderSHA256 === policy.builderSHA256 &&
        (observedBuilderSHA256 === previousPolicy.data.builderSHA256 || app.image === buildKitImage)),
    "EXACT_BUILDKIT_DEPLOYMENT_REQUIRED");
  requireValue(policy.trustedRoleBaseRepository === previousPolicy.data.trustedRoleBaseRepository &&
    annotations?.["kodex.dev/trusted-role-base-repository"] === policy.trustedRoleBaseRepository &&
    /^[a-f0-9]{64}$/.test(policy.frontendSHA256 ?? "") &&
    annotations?.["kodex.dev/frontend-sha256"] === policy.frontendSHA256 &&
    digestPattern.test(digest ?? "") &&
    [previousPolicy.data.trustedRoleBaseDigest, policy.trustedRoleBaseDigest].includes(digest),
  "BUILDKIT_BASE_PROJECTION_MISMATCH");
  for (const [suffix, annotation] of [
    ["BASE_REPOSITORY", "kodex.dev/trusted-role-base-repository"],
    ["BASE_DIGEST", digestKey],
    ["FRONTEND_SHA256", "kodex.dev/frontend-sha256"],
  ]) {
    const entries = app.env?.filter(item => item.name === `KODEX_BUILDKIT_READINESS_${suffix}`) ?? [];
    const reference = {fieldRef: {apiVersion: "v1", fieldPath: `metadata.annotations['${annotation}']`}};
    requireValue(entries.length === 1 && entries[0].value === undefined && entries[0].valueFrom &&
      fingerprint(entries[0].valueFrom) === fingerprint(reference), "BUILDKIT_DOWNWARD_CONFIG_REQUIRED");
  }
  annotations[digestKey] = policy.trustedRoleBaseDigest;
  if (buildKitImage !== undefined) app.image = buildKitImage;
  return next;
}

function setLiteral(app, key, value, expected) {
  const entries = app.env?.filter((item) => item.name === key) ?? [];
  requireValue(entries.length === 1 && entries[0].valueFrom === undefined && typeof entries[0].value === "string" &&
    (expected === undefined || entries[0].value === expected), "EXACT_LITERAL_CONFIG_REQUIRED");
  entries[0].value = value;
}

// Canonical render хранит policy inputs через exact immutable ConfigMap, local profile — литералами.
// Разрешаются только зарегистрированные ключи; optional, Secret и произвольный valueFrom отклоняются.
export function policyEnvironmentValue(app, key, policy) {
  const fields = { CONTROL_PLANE_IMAGE_POLICY_REVISION: "policyRevision", CONTROL_PLANE_IMAGE_POLICY_SHA256: "policySHA256",
    CONTROL_PLANE_TRUSTED_ROLE_BASE_DIGEST: "trustedRoleBaseDigest", CONTROL_PLANE_DEFAULT_ROLE_IMAGE_REFERENCE: "nodeReadbackImage",
    RUNTIME_CONTROLLER_DEFAULT_ROLE_IMAGE_REFERENCE: "nodeReadbackImage" };
  const field = fields[key], entries = app.env?.filter(item => item.name === key) ?? [];
  requireValue(field && entries.length === 1, "EXACT_POLICY_CONFIG_REQUIRED");
  const entry = entries[0];
  if (typeof entry.value === "string" && entry.valueFrom === undefined) return entry.value;
  requireValue(entry.value === undefined && policy?.immutable === true && policy.kind === "ConfigMap" &&
    policy.metadata?.namespace === namespace && typeof policy.data?.[field] === "string" &&
    fingerprint(entry.valueFrom) === fingerprint({configMapKeyRef:{name:policy.metadata.name,key:field}}), "EXACT_POLICY_CONFIG_REQUIRED");
  return policy.data[field];
}

function switchPolicyEnvironment(app, key, field, bundle, expected) {
  const entries = app.env?.filter(item => item.name === key) ?? [];
  requireValue(entries.length === 1, "EXACT_POLICY_CONFIG_REQUIRED");
  if (entries[0].valueFrom === undefined) { setLiteral(app,key,bundle.resources[0].data[field],expected); return; }
  requireValue(entries[0].value === undefined && fingerprint(entries[0].valueFrom) ===
    fingerprint({configMapKeyRef:{name:bundle.previous.policyName,key:field}}), "EXACT_POLICY_CONFIG_REQUIRED");
  entries[0].valueFrom.configMapKeyRef.name = bundle.resources[0].metadata.name;
}

const contractConsumers = ["control-plane", "role-image-builder", "runtime-controller"];
const contractFields = [["REVISION", "roleRuntimeContractRevision"], ["SHA256", "roleRuntimeContractSHA256"]];

function contractPair(app) {
  return contractFields.map(([suffix]) => {
    const key = app.name.toUpperCase().replaceAll("-", "_") + "_ROLE_RUNTIME_CONTRACT_" + suffix;
    const entries = app.env.filter(item => item.name === key);
    requireValue(entries.length === 1, "EXACT_RUNNER_CONTRACT_ENV_REQUIRED");
    return entries[0];
  });
}

function expectedPair(app, policyName, digest) {
  return contractFields.map(([suffix, key]) => {
    const name = app.name.toUpperCase().replaceAll("-", "_") + "_ROLE_RUNTIME_CONTRACT_" + suffix;
    return policyName === undefined ? { name, value: suffix === "REVISION" ? "5" : digest } :
      { name, valueFrom: { configMapKeyRef: { name: policyName, key } } };
  });
}

function contractState(app, previous, source, successor, expected) {
  const entries = contractPair(app);
  const before = expectedPair(app, source.policyName, previous.roleRuntimeContractSHA256);
  const after = expectedPair(app, source.policyName === undefined ? undefined : successor.metadata.name,
    successor.data.roleRuntimeContractSHA256);
  const current = fingerprint(entries);
  requireValue((expected !== "after" && current === fingerprint(before)) ||
    (expected !== "before" && current === fingerprint(after)), "RUNNER_CONTRACT_ENV_DRIFT");
  return { entries, after, switched: current === fingerprint(after) };
}

// Старая ссылка может пережить несколько смен образа. Сверяем её UID и значения
// с действующим контрактом даже после переключения конкретного Deployment.
export function pinRuntimeContract(bundle, get, target, saved, phase) {
  const previous = bundle.previous;
  if (!previous.roleRuntimeContractSHA256) return;
  requireValue(phase === "prepare" || Array.isArray(saved) && saved.length === contractConsumers.length,
    "RUNNER_CONTRACT_PINS_REQUIRED");
  previous.roleRuntimeContractSources = contractConsumers.map((name, index) => {
    const deployment = get("deployment", name);
    const { app } = application(deployment, target, phase === "inspect");
    requireValue(app.name === name, "RUNNER_CONTRACT_CONSUMER_DRIFT");
    const source = { name, uid: deployment.metadata.uid };
    const policyName = phase === "prepare" ? contractPair(app)[0].valueFrom?.configMapKeyRef?.name : saved[index].policyName;
    if (policyName !== undefined) {
      requireValue(typeof policyName === "string" && /^kodex-image-admission-policy(-[a-f0-9]{32})?$/.test(policyName),
        "RUNNER_CONTRACT_POLICY_NAME_INVALID");
      const policy = get("configmap", policyName);
      requireStaging(policy, target);
      const data = policy.data;
      requireValue(policy.kind === "ConfigMap" && policy.metadata.name === policyName && policy.immutable === true &&
        policy.metadata.labels?.["kodex.dev/owner-intent"] === "true" && data.roleRuntimeContractRevision === "5" &&
        data.roleRuntimeContractSHA256 === previous.roleRuntimeContractSHA256 && policyDigest(data) === data.policySHA256 &&
        (policyName === policyBase || policyName === policyBase + "-" + data.policySHA256.slice(0, 32)),
      "RUNNER_CONTRACT_POLICY_DRIFT");
      Object.assign(source, { policyName, policyUID: policy.metadata.uid, policySHA256: data.policySHA256 });
    }
    if (phase !== "prepare") requireValue(fingerprint(source) === fingerprint(saved[index]), "RUNNER_CONTRACT_SOURCE_DRIFT");
    let expected = "before";
    if (phase === "open" || index < 2 && ["controller", "resume"].includes(phase) ||
        index === 0 && phase === "role-image-builder") expected = "after";
    else if (phase === "inspect" || phase === name) expected = "either";
    const { switched } = contractState(app, previous, source, bundle.resources[0], expected);
    if (switched && name !== "runtime-controller") {
      const policy = bundle.resources[0], template = deployment.spec.template;
      const annotations = template.metadata.annotations;
      const catalogs = template.spec.volumes?.filter(volume => volume.name === "role-environments") ?? [];
      requireValue(annotations?.["kodex.dev/runtime-admission-policy-sha256"] === policy.data.policySHA256 &&
        catalogs.length === 1 && catalogs[0].configMap?.name === bundle.resources[2].metadata.name &&
        (name === "role-image-builder"
          ? annotations["kodex.dev/trusted-role-base-digest"] === policy.data.trustedRoleBaseDigest
          : policyEnvironmentValue(app, "CONTROL_PLANE_TRUSTED_ROLE_BASE_DIGEST", policy) === policy.data.trustedRoleBaseDigest &&
            policyEnvironmentValue(app, "CONTROL_PLANE_IMAGE_POLICY_REVISION", policy) === policy.data.policyRevision &&
            policyEnvironmentValue(app, "CONTROL_PLANE_IMAGE_POLICY_SHA256", policy) === policy.data.policySHA256),
      "RUNNER_POLICY_CONSUMER_DRIFT");
    }
    if (name !== "role-image-builder") {
      const key = name.toUpperCase().replaceAll("-", "_") + "_DEFAULT_ROLE_IMAGE_REFERENCE";
      const policyName = switched ? bundle.resources[0].metadata.name : previous.policyName;
      const image = switched ? bundle.resources[0].data.nodeReadbackImage : previous.nodeReadbackImage;
      const entries = app.env.filter(item => item.name === key);
      requireValue(entries.length === 1 && [fingerprint({name:key, value:image}),
        fingerprint({name:key, valueFrom:{configMapKeyRef:{name:policyName, key:"nodeReadbackImage"}}})]
        .includes(fingerprint(entries[0])), "RUNNER_DEFAULT_CONTRACT_MISMATCH");
    }
    return source;
  });
}

function builderDigestEnvironment(policyName) {
  return { name: builderDigestKey, valueFrom: { configMapKeyRef: { name: policyName, key: "builderSHA256" } } };
}

// Переход старого envFrom допускается после проверки его точной ConfigMap.
// После перехода значение берётся из той же immutable policy, что и у допуска.
function switchBuilderDigest(app, bundle) {
  const entries = app.env.filter(item => item.name === builderDigestKey);
  const previous = builderDigestEnvironment(bundle.previous.policyName);
  const next = builderDigestEnvironment(bundle.resources[0].metadata.name);
  const nextDigest = bundle.resources[0].data.builderSHA256;
  const previousDigest = bundle.buildKit?.previousBuilderSHA256 ?? nextDigest;
  if (!entries.length) {
    if (bundle.buildKit) {
      requireValue(bundle.buildKit.legacyConfig, "EXACT_BUILDER_CONFIG_SOURCE_REQUIRED");
      app.env.push(next);
    }
    return;
  }
  if (entries.length === 1 && typeof entries[0].value === "string") {
    requireValue([previousDigest, nextDigest].some(value =>
      fingerprint(entries[0]) === fingerprint({name:builderDigestKey,value})), "EXACT_BUILDER_CONFIG_SOURCE_REQUIRED");
    entries[0].value = nextDigest;
    return;
  }
  requireValue(entries.length === 1 && [fingerprint(previous), fingerprint(next)].includes(fingerprint(entries[0])),
    "EXACT_BUILDER_CONFIG_SOURCE_REQUIRED");
  entries[0].valueFrom.configMapKeyRef.name = next.valueFrom.configMapKeyRef.name;
}

export function planDeployment(deployment, bundle, phase, readerImage, target) {
  const { next, app } = application(deployment, target);
  const name = deployment.metadata.name;
  const policy = bundle.resources[0], catalog = bundle.resources[2];
  if (phase === "reader") {
    requireValue(name === "image-admission-controller" && /^registry\.local\.kodex\/kodex\/image-admission(?:-controller)?@sha256:[a-f0-9]{64}$/.test(readerImage), "EXACT_READER_IMAGE_REQUIRED");
    const pauses = app.env.filter((item) => item.name === "IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS");
    requireValue(pauses.length === 0 || pauses.length === 1 && ["false", "true"].includes(pauses[0].value) && !pauses[0].valueFrom,
      "READER_TRANSITION_STATE_REJECTED");
    setLiteral(app, "IMAGE_ADMISSION_CONTROLLER_POLICY_CONFIG_MAP", bundle.previous.policyName, bundle.previous.policyName);
    app.image = readerImage;
    if (pauses.length) pauses[0].value = "true"; else app.env.push({ name: "IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS", value: "true" });
  } else if (phase === "controller" || phase === "resume") {
    requireValue(name === "image-admission-controller" && app.image === readerImage, "COMPATIBLE_READER_REQUIRED");
    setLiteral(app, "IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS", phase === "resume" ? "false" : "true", "true");
    setLiteral(app, "IMAGE_ADMISSION_CONTROLLER_POLICY_CONFIG_MAP", policy.metadata.name,
      phase === "resume" ? policy.metadata.name : bundle.previous.policyName);
  } else {
    requireValue((phase === "control-plane" || phase === "role-image-builder") && name === phase, "PHASE_TARGET_MISMATCH");
    const volumes = next.template.spec.volumes.filter((item) => item.name === "role-environments");
    const annotations = next.template.metadata.annotations;
    const updatedBuilder = name === "role-image-builder" &&
      annotations?.["kodex.dev/runtime-admission-policy-sha256"] === policy.data.policySHA256 &&
      annotations?.["kodex.dev/trusted-role-base-digest"] === policy.data.trustedRoleBaseDigest;
    if (bundle.previous.roleRuntimeContractSHA256) {
      const source = bundle.previous.roleRuntimeContractSources?.find(item => item.name === name);
      requireValue(source?.uid === deployment.metadata.uid, "RUNNER_CONTRACT_CONSUMER_DRIFT");
      const { entries, after } = contractState(app, bundle.previous, source, policy, updatedBuilder ? "after" : "before");
      entries.forEach((entry, index) => Object.assign(entry, after[index]));
    }
    requireValue(volumes.length === 1 && (volumes[0].configMap?.name === bundle.previous.catalogName ||
      updatedBuilder && volumes[0].configMap?.name === catalog.metadata.name), "CURRENT_CATALOG_MISMATCH");
    volumes[0].configMap.name = catalog.metadata.name;
    next.template.metadata.annotations ??= {};
    next.template.metadata.annotations["kodex.dev/runtime-admission-policy-sha256"] = policy.data.policySHA256;
    if (phase === "control-plane") {
      switchPolicyEnvironment(app, "CONTROL_PLANE_IMAGE_POLICY_REVISION", "policyRevision", bundle, String(Number(policy.data.policyRevision) - 1));
      switchPolicyEnvironment(app, "CONTROL_PLANE_IMAGE_POLICY_SHA256", "policySHA256", bundle, bundle.previous.policySHA256);
      switchPolicyEnvironment(app, "CONTROL_PLANE_TRUSTED_ROLE_BASE_DIGEST", "trustedRoleBaseDigest", bundle);
      if (bundle.previous.roleRuntimeContractSHA256) {
        switchPolicyEnvironment(app, "CONTROL_PLANE_DEFAULT_ROLE_IMAGE_REFERENCE", "nodeReadbackImage", bundle,
          bundle.previous.nodeReadbackImage);
      }
    } else {
      requireValue(next.template.metadata.annotations["kodex.dev/trusted-role-base-repository"] === policy.data.trustedRoleBaseRepository, "BUILDER_BASE_REPOSITORY_MISMATCH");
      requireValue(annotations?.["kodex.dev/frontend-sha256"] === policy.data.frontendSHA256, "BUILDER_FRONTEND_MISMATCH");
      for (const suffix of ["REPOSITORY", "DIGEST"]) {
        const entries = app.env.filter((item) => item.name === `ROLE_IMAGE_BUILDER_TRUSTED_ROLE_BASE_${suffix}`);
        requireValue(entries.length === 1 && entries[0].value === undefined &&
          entries[0].valueFrom?.fieldRef?.fieldPath === `metadata.annotations['kodex.dev/trusted-role-base-${suffix.toLowerCase()}']`, "BUILDER_DOWNWARD_CONFIG_REQUIRED");
      }
      switchBuilderDigest(app, bundle);
      if (bundle.buildKit) app.image = bundle.buildKit.worker.image;
      next.template.metadata.annotations["kodex.dev/trusted-role-base-digest"] = policy.data.trustedRoleBaseDigest;
    }
  }
  return { next, patch: [
    { op: "test", path: "/metadata/uid", value: deployment.metadata.uid },
    { op: "test", path: "/metadata/resourceVersion", value: deployment.metadata.resourceVersion },
    { op: "replace", path: "/spec", value: next },
  ], afterSHA256: fingerprint(next) };
}

// Обе исходные и обе целевые спецификации закрепляются до первого внешнего
// действия. Изменение образа, источника переменной или UID требует нового плана.
export function prepareBuildKitUpgrade(previousPolicy, bundle, daemon, worker, daemonImage, workerImage, runtimeConfig, target) {
  const old = application(daemon, target).app;
  const app = application(worker, target).app;
  requireValue(daemon.metadata.name === buildKitDeploymentName && worker.metadata.name === "role-image-builder" &&
    buildKitImagePattern.test(old.image ?? "") && old.image.endsWith(`@sha256:${previousPolicy.data.builderSHA256}`) &&
    roleBuilderImagePattern.test(app.image ?? "") && roleBuilderImagePattern.test(workerImage ?? "") &&
    workerImage !== app.image && workerImage.split("@")[0] === app.image.split("@")[0] &&
    buildKitImagePattern.exec(daemonImage ?? "")?.[1] === bundle.resources[0].data.builderSHA256 &&
    bundle.resources[0].data.builderSHA256 !== previousPolicy.data.builderSHA256, "EXACT_BUILDER_IMAGE_PAIR_REQUIRED");
  const entries = app.env.filter(item => item.name === builderDigestKey);
  let legacyConfig;
  if (entries.length === 0) {
    requireStaging(runtimeConfig, target);
    requireValue(runtimeConfig.kind === "ConfigMap" && runtimeConfig.metadata.name === builderRuntimeConfigName &&
      fingerprint(app.envFrom ?? []) === fingerprint([{configMapRef:{name:builderRuntimeConfigName}}]) &&
      runtimeConfig.data?.[builderDigestKey] === previousPolicy.data.builderSHA256, "EXACT_BUILDER_CONFIG_SOURCE_REQUIRED");
    legacyConfig = { uid: runtimeConfig.metadata.uid, dataSHA256: fingerprint(runtimeConfig.data) };
  } else {
    const literal = { name: builderDigestKey, value: previousPolicy.data.builderSHA256 };
    requireValue(entries.length === 1 && [fingerprint(literal), fingerprint(builderDigestEnvironment(previousPolicy.metadata.name))].includes(fingerprint(entries[0])),
      "EXACT_BUILDER_CONFIG_SOURCE_REQUIRED");
  }
  const buildKit = { previousBuilderSHA256: previousPolicy.data.builderSHA256,
    worker: { uid: worker.metadata.uid, image: workerImage, previousSHA256: fingerprint(worker.spec) },
    daemon: { uid: daemon.metadata.uid, image: daemonImage, previousSHA256: fingerprint(daemon.spec) }, ...(legacyConfig ? {legacyConfig} : {}) };
  buildKit.daemon.nextSHA256 = fingerprint(planBuildKitSpec(daemon, previousPolicy, bundle.resources[0], target, daemonImage));
  buildKit.worker.nextSHA256 = fingerprint(planDeployment(worker, { ...bundle, buildKit }, "role-image-builder", undefined, target).next);
  return buildKit;
}

// Сверяет полный spec действующего ресурса с одним из закреплённых состояний.
export function requireBuildKitDeployment(deployment, pin, state) {
  const digest = fingerprint(deployment.spec);
  requireValue(["previous", "next", "either"].includes(state) && deployment.metadata.uid === pin.uid &&
    /^[a-f0-9]{64}$/.test(pin.previousSHA256 ?? "") && /^[a-f0-9]{64}$/.test(pin.nextSHA256 ?? "") &&
    pin.previousSHA256 !== pin.nextSHA256 && (state === "previous" ? digest === pin.previousSHA256 :
      state === "next" ? digest === pin.nextSHA256 : [pin.previousSHA256, pin.nextSHA256].includes(digest)),
    "BUILDKIT_UPGRADE_DEPLOYMENT_CHANGED");
}

export function planBinding(binding, role, bundle, target) {
  requireStaging(role, target);
  requireValue(binding.kind === "ValidatingAdmissionPolicyBinding" && binding.metadata.name === "kodex-image-admission-controller-jobs" &&
    /^[a-f0-9-]{36}$/.test(binding.metadata.uid ?? "") && /^\d+$/.test(binding.metadata.resourceVersion ?? "") &&
    binding.spec.policyName === binding.metadata.name && [bundle.previous.policyName, bundle.resources[0].metadata.name].includes(binding.spec.paramRef?.name) &&
    binding.spec.paramRef.namespace === namespace && binding.spec.paramRef.parameterNotFoundAction === "Deny" &&
    fingerprint(binding.spec.validationActions) === fingerprint(["Deny"]) && role.metadata.name === "image-admission-controller", "EXACT_ADMISSION_BOUNDARY_REQUIRED");
  const spec = structuredClone(binding.spec), rules = structuredClone(role.rules);
  spec.paramRef.name = bundle.resources[0].metadata.name;
  for (const resource of ["configmaps", "imageadmissionpolicyparameters"]) {
    const matches = rules.filter((item) => item.resources?.includes(resource));
    requireValue(matches.length === 1 && fingerprint(matches[0].verbs) === fingerprint(["get"]) &&
      [fingerprint([bundle.previous.policyName]), fingerprint([bundle.previous.policyName, bundle.resources[0].metadata.name])].includes(fingerprint(matches[0].resourceNames)), "EXACT_POLICY_READ_PERMISSION_REQUIRED");
    // Старое право сохраняется до завершения работающего reader; оба имени точные.
    if (!matches[0].resourceNames.includes(bundle.resources[0].metadata.name)) matches[0].resourceNames.push(bundle.resources[0].metadata.name);
  }
  return { spec, rules };
}

export function planGatewayMaintenance(deployment, bundleSHA256, restore = false, target, key = "kodex.dev/runner-policy-maintenance") {
  requireStaging(deployment, target);
  requireValue(deployment.kind === "Deployment" && deployment.metadata.name === "control-api-gateway" &&
    /^[a-f0-9]{64}$/.test(bundleSHA256), "EXACT_GATEWAY_REQUIRED");
  const annotations = { ...deployment.metadata.annotations };
  requireValue(["kodex.dev/runner-policy-maintenance", "kodex.dev/component-maintenance"].includes(key), "MAINTENANCE_KIND_INVALID");
  const spec = structuredClone(deployment.spec);
  if (restore) {
    const previous = JSON.parse(annotations[key] ?? "null");
    requireValue(previous?.bundleSHA256 === bundleSHA256 && Number.isSafeInteger(previous.replicas) && previous.replicas > 0 &&
      spec.replicas === 0 && (deployment.status?.replicas ?? 0) === 0, "EXACT_MAINTENANCE_REQUIRED");
    spec.replicas = previous.replicas;
    delete annotations[key];
  } else {
    requireValue(!annotations[key] && Number.isSafeInteger(spec.replicas) && spec.replicas > 0 &&
      deployment.status?.availableReplicas === spec.replicas && !spec.paused, "HEALTHY_GATEWAY_REQUIRED");
    annotations[key] = JSON.stringify({ bundleSHA256, replicas: spec.replicas });
    spec.replicas = 0;
  }
  return { spec, annotations };
}
