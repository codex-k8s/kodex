import { validWorkspacePackages } from "@/features/runtime/workspace-packages";
import { validWorkspacePermissions } from "@/features/runtime/workspace-permissions";
import type {
  RuntimeEnvironmentInput,
  RuntimeEnvironmentPolicy,
  RuntimeEnvironmentPolicyInput,
  RuntimeResourcePolicy,
  RuntimeResourcePolicyInput,
  RuntimeNetworkDestination,
  RuntimeSecretBinding,
  RuntimeSecretDescriptor,
  RuntimeVolumeInput,
  RuntimeWebAccessMode,
  RuntimeWebAccessRule,
  RuntimeWorkspaceCommands,
  RuntimeWorkspaceLimits,
} from "@/shared/api/generated/openapi/types.gen";

import { isRecord } from "@/shared/lib/exact-object";

export function toolDescriptionProblem(description: string) {
  const trimmed = description.trim();
  if (!trimmed || trimmed !== description)
    return "runtime.errors.toolDescriptionRequired";
  return description.length > 500
    ? "runtime.errors.toolDescriptionTooLong"
    : undefined;
}

const variableName = /^[A-Z_][A-Z0-9_]{0,126}$/;
const toolCommand = /^[A-Za-z0-9][A-Za-z0-9._+-]{0,159}$/;
const volumeName = /^[a-z](?:[a-z0-9-]{0,30}[a-z0-9])?$/;
const sha256 = /^[a-f0-9]{64}$/;
const reservedVolumeNames = new Set([
  "callback-ca",
  "callback-client",
  "kube-api-access",
  "provider-auth",
  "provider-socket",
  "workspace-executor-socket",
  "workspace-executor-tmp",
  "provider-tmp",
  "runtime-input",
  "session",
  "tmp",
]);
const reservedVariablePrefixes = [
  "KODEX_",
  "CODEX_",
  "OPENAI_",
  "OTEL_",
  "AWS_",
  "AZURE_",
  "GOOGLE_",
  "KUBERNETES_",
];
const reservedVariableNames = new Set([
  "HOME",
  "PATH",
  "PWD",
  "SHELL",
  "USER",
  "LOGNAME",
  "TMPDIR",
  "HTTP_PROXY",
  "HTTPS_PROXY",
  "NO_PROXY",
  "SSL_CERT_FILE",
  "SSL_CERT_DIR",
]);

export const mandatoryRuntimeNetworkDestinations = [
  "DNS",
  "PROVIDER_PROXY",
  "RUNTIME_CALLBACK",
] as const satisfies readonly RuntimeNetworkDestination[];

export const runtimeTimeoutFields = [
  "imagePreparationSeconds",
  "podStartupSeconds",
  "imagePullSeconds",
  "workspaceInitSeconds",
  "turnSeconds",
  "modelRequestSeconds",
  "modelFirstDeltaSeconds",
  "modelIdleSeconds",
  "toolSeconds",
  "commandSeconds",
  "resultTransferSeconds",
  "stopSeconds",
  "checkpointSeconds",
  "terminalReportSeconds",
] as const;
export const runtimeResourceBounds = {
  imagePreparationSeconds: { min: 30, max: 604800 },
  podStartupSeconds: { min: 10, max: 300 },
  imagePullSeconds: { min: 5, max: 300 },
  workspaceInitSeconds: { min: 5, max: 300 },
  turnSeconds: { min: 60, max: 604800 },
  modelRequestSeconds: { min: 5, max: 604800 },
  modelFirstDeltaSeconds: { min: 1, max: 604800 },
  modelIdleSeconds: { min: 1, max: 604800 },
  toolSeconds: { min: 2, max: 60 },
  commandSeconds: { min: 1, max: 45 },
  resultTransferSeconds: { min: 5, max: 120 },
  stopSeconds: { min: 1, max: 10 },
  checkpointSeconds: { min: 3, max: 20 },
  terminalReportSeconds: { min: 10, max: 120 },
  cpuRequestMilli: { min: 100, max: 8000 },
  cpuLimitMilli: { min: 100, max: 16000 },
  memoryRequestMib: { min: 128, max: 32768 },
  memoryLimitMib: { min: 128, max: 65536 },
  ephemeralStorageRequestMib: { min: 256, max: 20480 },
  ephemeralStorageLimitMib: { min: 256, max: 102400 },
} as const;

export const runtimeVolumeBounds = {
  minSizeMib: 16,
  maxSizeMib: 10240,
  maxItems: 16,
} as const;

export const runtimeEnvironmentCollectionLimit = 128;
export const runtimeWebAccessModes = [
  "NONE",
  "ALLOWLIST_READ_ONLY",
  "ALLOWLIST_FULL",
  "PUBLIC_READ_ONLY",
  "FULL_PUBLIC",
] as const satisfies readonly RuntimeWebAccessMode[];
export const runtimeWebReadMethods = ["GET", "HEAD", "OPTIONS"] as const;
export const runtimeWebWriteMethods = [
  "POST",
  "PUT",
  "PATCH",
  "DELETE",
] as const;

export function runtimeWebMethodsForMode(
  mode: RuntimeWebAccessMode,
): RuntimeWebAccessRule["httpMethods"] {
  if (mode === "ALLOWLIST_READ_ONLY") return [...runtimeWebReadMethods];
  if (mode === "ALLOWLIST_FULL")
    return [...runtimeWebReadMethods, ...runtimeWebWriteMethods];
  return [];
}

export const runtimeDefaultResources = {
  cpuRequestMilli: 2000,
  cpuLimitMilli: 2000,
  memoryRequestMib: 4096,
  memoryLimitMib: 4096,
  ephemeralStorageRequestMib: 1024,
  ephemeralStorageLimitMib: 4096,
} as const satisfies RuntimeResourcePolicy;

export function effectiveRuntimeResources(
  input: RuntimeResourcePolicyInput,
): RuntimeResourcePolicy {
  return {
    ...input,
    cpuRequestMilli:
      input.cpuRequestMilli ?? runtimeDefaultResources.cpuRequestMilli,
    cpuLimitMilli: input.cpuLimitMilli ?? runtimeDefaultResources.cpuLimitMilli,
    memoryRequestMib:
      input.memoryRequestMib ?? runtimeDefaultResources.memoryRequestMib,
    memoryLimitMib:
      input.memoryLimitMib ?? runtimeDefaultResources.memoryLimitMib,
    ephemeralStorageRequestMib:
      input.ephemeralStorageRequestMib ??
      runtimeDefaultResources.ephemeralStorageRequestMib,
    ephemeralStorageLimitMib:
      input.ephemeralStorageLimitMib ??
      runtimeDefaultResources.ephemeralStorageLimitMib,
  };
}

export function defaultRuntimeEnvironmentPolicy(): RuntimeEnvironmentPolicyInput & {
  resources: RuntimeResourcePolicy;
} {
  return {
    resources: { ...runtimeDefaultResources },
    volumes: [],
    networkDestinations: [...mandatoryRuntimeNetworkDestinations],
    webAccess: { mode: "NONE", rules: [] },
    kubernetesAccess: "NONE",
  };
}

export function editableRuntimeEnvironmentPolicy(
  policy: RuntimeEnvironmentPolicy,
): RuntimeEnvironmentPolicyInput {
  return {
    ...(policy.managedWorkspace !== undefined
      ? { managedWorkspace: policy.managedWorkspace }
      : {}),
    resources: { ...policy.resources },
    volumes: policy.volumes.map(({ name, kind, sizeMib }) => ({
      name,
      kind,
      sizeMib,
    })),
    networkDestinations: runtimeNetworkDestinations(),
    webAccess: {
      mode: policy.network.webAccess.mode,
      ...(policy.network.webAccess.excludedDomains?.length
        ? { excludedDomains: [...policy.network.webAccess.excludedDomains] }
        : {}),
      rules: policy.network.webAccess.rules.map((rule) => ({
        ...rule,
        httpMethods: [...rule.httpMethods],
      })),
    },
    kubernetesAccess: "NONE",
  };
}

export function runtimeNetworkDestinations(): RuntimeEnvironmentPolicyInput["networkDestinations"] {
  return [...mandatoryRuntimeNetworkDestinations];
}

export function emptyRuntimeVolume(): RuntimeVolumeInput {
  return { name: "", kind: "EPHEMERAL_DISK", sizeMib: 1024 };
}

export interface EnvironmentFormProblem {
  field: string;
  message: string;
}

export function validateEnvironmentInput(
  input: RuntimeEnvironmentInput,
): EnvironmentFormProblem[] {
  const problems: EnvironmentFormProblem[] = [];
  if (!input.name.trim())
    problems.push({ field: "name", message: "runtime.errors.nameRequired" });
  if (!input.imageArtifactRef.trim())
    problems.push({
      field: "imageArtifactRef",
      message: "runtime.errors.imageRequired",
    });
  if (input.name.length > 120)
    problems.push({
      field: "name",
      message: "runtime.errors.nameTooLong",
    });
  if (input.description.length > 1000)
    problems.push({
      field: "description",
      message: "runtime.errors.descriptionTooLong",
    });
  validateCollectionLimit(input.values, "values", problems);
  validateCollectionLimit(input.secretBindings, "secretBindings", problems);
  validateCollectionLimit(input.tools, "tools", problems);
  const names = new Set<string>();
  for (const [index, item] of input.values.entries()) {
    if (!variableName.test(item.name))
      problems.push({
        field: `values.${String(index)}.name`,
        message: "runtime.errors.variableName",
      });
    else if (isReservedVariableName(item.name))
      problems.push({
        field: `values.${String(index)}.name`,
        message: "runtime.errors.reservedVariableName",
      });
    if (names.has(item.name))
      problems.push({
        field: `values.${String(index)}.name`,
        message: "runtime.errors.duplicateVariable",
      });
    names.add(item.name);
  }
  for (const [index, item] of input.secretBindings.entries()) {
    validateSecret(item, index, names, problems);
    names.add(item.name);
  }
  const toolCommands = new Set<string>();
  for (const [index, item] of input.tools.entries()) {
    if (!item.name.trim() || item.name.trim() !== item.name)
      problems.push({
        field: `tools.${String(index)}.name`,
        message: "runtime.errors.toolNameRequired",
      });
    else if (item.name.length > 160)
      problems.push({
        field: `tools.${String(index)}.name`,
        message: "runtime.errors.toolNameTooLong",
      });
    if (!toolCommand.test(item.command))
      problems.push({
        field: `tools.${String(index)}.command`,
        message: "runtime.errors.toolCommand",
      });
    const descriptionProblem = toolDescriptionProblem(item.description);
    if (descriptionProblem)
      problems.push({
        field: `tools.${String(index)}.description`,
        message: descriptionProblem,
      });
    if (item.usageHint.length > 500)
      problems.push({
        field: `tools.${String(index)}.usageHint`,
        message: "runtime.errors.toolUsageHintTooLong",
      });
    if (toolCommands.has(item.command))
      problems.push({
        field: `tools.${String(index)}.command`,
        message: "runtime.errors.duplicateTool",
      });
    toolCommands.add(item.command);
  }
  validateRuntimePolicy(input.policy, problems);
  return problems;
}

export function normalizeRuntimeEnvironmentInput(
  input: RuntimeEnvironmentInput,
): RuntimeEnvironmentInput {
  return {
    name: input.name.trim(),
    description: input.description.trim(),
    imageArtifactRef: input.imageArtifactRef,
    tools: input.tools.map((item) => ({
      name: item.name.trim(),
      command: item.command,
      description: item.description.trim(),
      usageHint: item.usageHint.trim(),
    })),
    values: input.values.map((item) => ({
      name: item.name.trim(),
      value: item.value,
    })),
    secretBindings: input.secretBindings.map((item) => ({
      name: item.name.trim(),
      secretRef: item.secretRef,
      ...(item.revision !== undefined ? { revision: item.revision } : {}),
    })),
    policy: {
      ...(input.policy.managedWorkspace !== undefined
        ? { managedWorkspace: input.policy.managedWorkspace }
        : {}),
      resources: { ...input.policy.resources },
      volumes: input.policy.volumes.map((item) => ({
        name: item.name.trim(),
        kind: item.kind,
        sizeMib: item.sizeMib,
      })),
      networkDestinations: [...input.policy.networkDestinations],
      webAccess: {
        mode: input.policy.webAccess.mode,
        ...(input.policy.webAccess.excludedDomains?.length
          ? {
              excludedDomains: input.policy.webAccess.excludedDomains
                .map((domain) => domain.trim().toLowerCase())
                .sort(),
            }
          : {}),
        rules: input.policy.webAccess.rules.map((item) => ({
          domainPattern: item.domainPattern.trim().toLowerCase(),
          protocol: item.protocol,
          port: item.port,
          httpMethods: [...item.httpMethods].sort(),
        })),
      },
      kubernetesAccess: input.policy.kubernetesAccess,
    },
  };
}

function validateCollectionLimit(
  items: readonly unknown[],
  field: "values" | "secretBindings" | "tools",
  problems: EnvironmentFormProblem[],
): void {
  if (items.length > runtimeEnvironmentCollectionLimit)
    problems.push({ field, message: "runtime.errors.collectionLimit" });
}

export function runtimeResourceProblems(
  input: RuntimeResourcePolicyInput,
): EnvironmentFormProblem[] {
  const resources = effectiveRuntimeResources(input);
  const problems: EnvironmentFormProblem[] = [];
  for (const key of runtimeTimeoutFields) {
    const seconds = resources[key];
    if (seconds !== undefined)
      validateIntegerRange(
        seconds,
        runtimeResourceBounds[key],
        `policy.resources.${key}`,
        "runtime.timeoutRangeError",
        problems,
      );
  }
  validateIntegerRange(
    resources.cpuRequestMilli,
    runtimeResourceBounds.cpuRequestMilli,
    "policy.resources.cpuRequestMilli",
    "runtime.errors.cpuRequestRange",
    problems,
  );
  validateIntegerRange(
    resources.cpuLimitMilli,
    runtimeResourceBounds.cpuLimitMilli,
    "policy.resources.cpuLimitMilli",
    "runtime.errors.cpuLimitRange",
    problems,
  );
  validateIntegerRange(
    resources.memoryRequestMib,
    runtimeResourceBounds.memoryRequestMib,
    "policy.resources.memoryRequestMib",
    "runtime.errors.memoryRequestRange",
    problems,
  );
  validateIntegerRange(
    resources.memoryLimitMib,
    runtimeResourceBounds.memoryLimitMib,
    "policy.resources.memoryLimitMib",
    "runtime.errors.memoryLimitRange",
    problems,
  );
  validateIntegerRange(
    resources.ephemeralStorageRequestMib,
    runtimeResourceBounds.ephemeralStorageRequestMib,
    "policy.resources.ephemeralStorageRequestMib",
    "runtime.errors.ephemeralStorageRequestRange",
    problems,
  );
  validateIntegerRange(
    resources.ephemeralStorageLimitMib,
    runtimeResourceBounds.ephemeralStorageLimitMib,
    "policy.resources.ephemeralStorageLimitMib",
    "runtime.errors.ephemeralStorageLimitRange",
    problems,
  );
  if (resources.cpuLimitMilli < resources.cpuRequestMilli)
    problems.push({
      field: "policy.resources.cpuLimitMilli",
      message: "runtime.errors.cpuLimitBelowRequest",
    });
  if (resources.memoryLimitMib < resources.memoryRequestMib)
    problems.push({
      field: "policy.resources.memoryLimitMib",
      message: "runtime.errors.memoryLimitBelowRequest",
    });
  if (resources.ephemeralStorageLimitMib < resources.ephemeralStorageRequestMib)
    problems.push({
      field: "policy.resources.ephemeralStorageLimitMib",
      message: "runtime.errors.ephemeralStorageLimitBelowRequest",
    });
  return problems;
}

export const publicationFields = [
  "resultCount",
  "resultFileBytes",
  "resultTotalBytes",
  "resultExtensions",
] as const;

export function workspaceLimitsDraft(
  value: unknown,
): value is RuntimeWorkspaceLimits {
  return (
    isRecord(value) &&
    Object.keys(value).every((key) =>
      ["maxBytes", "maxFiles", ...publicationFields].includes(key),
    ) &&
    typeof value.maxBytes === "number" &&
    typeof value.maxFiles === "number" &&
    publicationFields.every(
      (key) =>
        !(key in value) ||
        typeof value[key] ===
          (key === "resultExtensions" ? "string" : "number"),
    )
  );
}

export function validWorkspaceLimits(
  value: unknown,
): value is RuntimeWorkspaceLimits {
  if (!workspaceLimitsDraft(value)) return false;
  const positive = (n: number, cap: number) =>
    Number.isSafeInteger(n) && n >= 1 && n <= cap;
  return (
    positive(value.maxBytes, 1_073_741_824) &&
    positive(value.maxFiles, 100_000) &&
    publicationFields.every((key) => {
      const v = value[key];
      if (v === undefined) return true;
      if (typeof v === "string")
        return v.length <= 512 && /^[a-z0-9]{1,16}(,[a-z0-9]{1,16})*$/.test(v);
      return positive(v, key === "resultCount" ? 100_000 : 1_073_741_824);
    })
  );
}

export function workspaceCommandDraft(
  value: unknown,
): value is RuntimeWorkspaceCommands {
  return (
    isRecord(value) &&
    Object.keys(value).every(
      (key) => key === "mode" || key === "deniedCommands",
    ) &&
    (value.mode === "CORPORATE" ||
      value.mode === "YOLO" ||
      value.mode === "DENYLIST") &&
    (!("deniedCommands" in value) ||
      (Array.isArray(value.deniedCommands) &&
        value.deniedCommands.every(
          (item: unknown) => typeof item === "string",
        )))
  );
}

export function validWorkspaceCommands(
  value: unknown,
): value is RuntimeWorkspaceCommands {
  if (!workspaceCommandDraft(value)) return false;
  const names = value.deniedCommands ?? [];
  if (value.mode !== "DENYLIST") return names.length === 0;
  return (
    names.length > 0 &&
    names.length <= 128 &&
    names.every((name) => toolCommand.test(name)) &&
    new Set(names).size === names.length
  );
}

function validateRuntimePolicy(
  policy: RuntimeEnvironmentPolicyInput,
  problems: EnvironmentFormProblem[],
): void {
  problems.push(...runtimeResourceProblems(policy.resources));
  if (
    policy.resources.workspaceLimits !== undefined &&
    !validWorkspaceLimits(policy.resources.workspaceLimits)
  ) {
    problems.push({
      field: "policy.resources.workspaceLimits",
      message: "runtime.errors.resultLimits",
    });
  }
  if (
    policy.resources.workspacePackages !== undefined &&
    (!policy.managedWorkspace ||
      !validWorkspacePackages(policy.resources.workspacePackages))
  ) {
    problems.push({
      field: "policy.resources.workspacePackages",
      message: "runtime.errors.workspacePackages",
    });
  }
  if (
    policy.resources.workspacePermissions !== undefined &&
    (!policy.managedWorkspace ||
      !validWorkspacePermissions(policy.resources.workspacePermissions))
  ) {
    problems.push({
      field: "policy.resources.workspacePermissions",
      message: "runtime.errors.workspacePermissions",
    });
  }
  if (
    policy.resources.workspaceCommands !== undefined &&
    (!policy.managedWorkspace ||
      !validWorkspaceCommands(policy.resources.workspaceCommands))
  ) {
    problems.push({
      field: "policy.resources.workspaceCommands",
      message: "runtime.errors.workspaceCommands",
    });
  }
  if (policy.volumes.length > runtimeVolumeBounds.maxItems)
    problems.push({
      field: "policy.volumes",
      message: "runtime.errors.volumeLimit",
    });
  const volumeNames = new Set<string>();
  for (const [index, volume] of policy.volumes.entries()) {
    if (!volumeName.test(volume.name))
      problems.push({
        field: `policy.volumes.${String(index)}.name`,
        message: "runtime.errors.volumeName",
      });
    else if (reservedVolumeNames.has(volume.name))
      problems.push({
        field: `policy.volumes.${String(index)}.name`,
        message: "runtime.errors.reservedVolumeName",
      });
    if (volumeNames.has(volume.name))
      problems.push({
        field: `policy.volumes.${String(index)}.name`,
        message: "runtime.errors.duplicateVolume",
      });
    volumeNames.add(volume.name);
    validateIntegerRange(
      volume.sizeMib,
      {
        min: runtimeVolumeBounds.minSizeMib,
        max: runtimeVolumeBounds.maxSizeMib,
      },
      `policy.volumes.${String(index)}.sizeMib`,
      "runtime.errors.volumeSizeRange",
      problems,
    );
  }

  const requestedAccess: string = policy.kubernetesAccess;
  if (requestedAccess !== "NONE")
    problems.push({
      field: "policy.kubernetesAccess",
      message: "runtime.errors.kubernetesAccess",
    });
  const expectedDestinations = runtimeNetworkDestinations();
  if (
    (policy.networkDestinations as readonly string[]).length !==
      expectedDestinations.length ||
    expectedDestinations.some(
      (destination) =>
        policy.networkDestinations.filter((item) => item === destination)
          .length !== 1,
    )
  )
    problems.push({
      field: "policy.networkDestinations",
      message: "runtime.errors.networkDestinations",
    });

  validateRuntimeWebAccess(
    policy.webAccess.mode,
    policy.webAccess.rules,
    policy.webAccess.excludedDomains ?? [],
    problems,
  );
}

function validateRuntimeWebAccess(
  mode: RuntimeWebAccessMode,
  rules: readonly RuntimeWebAccessRule[],
  excluded: readonly string[],
  problems: EnvironmentFormProblem[],
): void {
  if (!runtimeWebAccessModes.includes(mode)) {
    problems.push({
      field: "policy.webAccess.mode",
      message: "runtime.errors.webAccessMode",
    });
    return;
  }
  const domainPattern =
    /^(?:\*\*\.|\*\.)?[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$/;
  const publicMode = mode === "FULL_PUBLIC" || mode === "PUBLIC_READ_ONLY";
  if (excluded.length) {
    const denied = excluded.map((domain) => domain.trim().toLowerCase());
    if (
      !publicMode ||
      excluded.length > 64 ||
      new Set(denied).size !== denied.length ||
      denied.some(
        (domain) =>
          domain.length > 253 ||
          !domainPattern.test(domain) ||
          isIPv4Literal(domain.replace(/^\*\*?\./, "")),
      )
    )
      problems.push({
        field: "policy.webAccess.excludedDomains",
        message: "runtime.invalidExclusions",
      });
  }
  if (mode === "NONE" || publicMode) {
    if (rules.length)
      problems.push({
        field: "policy.webAccess.rules",
        message: "runtime.errors.webAccessRulesForMode",
      });
    return;
  }
  if (!rules.length || rules.length > 64) {
    problems.push({
      field: "policy.webAccess.rules",
      message: "runtime.errors.webAccessRulesRequired",
    });
    return;
  }
  const seen = new Set<string>();
  for (const [index, rule] of rules.entries()) {
    const domain = rule.domainPattern.trim().toLowerCase();
    const hostname = domain.replace(/^\*\*?\./, "");
    if (
      !domainPattern.test(domain) ||
      domain === "*" ||
      isIPv4Literal(hostname)
    )
      problems.push({
        field: `policy.webAccess.rules.${String(index)}.domainPattern`,
        message: "runtime.errors.webAccessDomain",
      });
    if (seen.has(domain))
      problems.push({
        field: `policy.webAccess.rules.${String(index)}.domainPattern`,
        message: "runtime.errors.webAccessDuplicateDomain",
      });
    seen.add(domain);
    const allowed = new Set(runtimeWebMethodsForMode(mode));
    const actual = [...rule.httpMethods].sort();
    if (
      !actual.length ||
      new Set(actual).size !== actual.length ||
      actual.some((method) => !allowed.has(method))
    )
      problems.push({
        field: `policy.webAccess.rules.${String(index)}.httpMethods`,
        message: "runtime.errors.webAccessMethods",
      });
  }
}

function isIPv4Literal(value: string): boolean {
  const parts = value.split(".");
  return (
    parts.length === 4 &&
    parts.every(
      (part) =>
        /^\d{1,3}$/.test(part) && Number(part) >= 0 && Number(part) <= 255,
    )
  );
}

export function emptyRuntimeWebAccessRule(
  mode: RuntimeWebAccessMode,
): RuntimeWebAccessRule {
  return {
    domainPattern: "",
    protocol: "HTTPS",
    port: 443,
    httpMethods: runtimeWebMethodsForMode(mode),
  };
}

function validateIntegerRange(
  value: number,
  bounds: { min: number; max: number },
  field: string,
  message: string,
  problems: EnvironmentFormProblem[],
): void {
  if (!Number.isInteger(value) || value < bounds.min || value > bounds.max)
    problems.push({ field, message });
}

function validateSecret(
  item: RuntimeSecretBinding,
  index: number,
  names: Set<string>,
  problems: EnvironmentFormProblem[],
): void {
  if (!variableName.test(item.name))
    problems.push({
      field: `secretBindings.${String(index)}.name`,
      message: "runtime.errors.variableName",
    });
  else if (isReservedVariableName(item.name))
    problems.push({
      field: `secretBindings.${String(index)}.name`,
      message: "runtime.errors.reservedVariableName",
    });
  if (names.has(item.name))
    problems.push({
      field: `secretBindings.${String(index)}.name`,
      message: "runtime.errors.duplicateVariable",
    });
  if (!item.secretRef.trim())
    problems.push({
      field: `secretBindings.${String(index)}.secretRef`,
      message: "runtime.errors.secretBindingRequired",
    });
  if (
    item.revision !== undefined &&
    (!Number.isSafeInteger(item.revision) || item.revision < 0)
  )
    problems.push({
      field: `secretBindings.${String(index)}.revision`,
      message: "runtime.errors.secretRevision",
    });
}

function isReservedVariableName(name: string): boolean {
  return (
    reservedVariableNames.has(name) ||
    reservedVariablePrefixes.some((prefix) => name.startsWith(prefix))
  );
}

export function emptySecretBinding(): RuntimeSecretBinding {
  return {
    name: "",
    secretRef: "",
  };
}

export function editableSecretBindings(
  descriptors: readonly RuntimeSecretDescriptor[],
): RuntimeSecretBinding[] {
  return descriptors.map(({ name, secretRef, revision }) => {
    if (!Number.isSafeInteger(revision) || revision < 1)
      throw new Error("Published secret revision is invalid");
    return { name, secretRef, revision };
  });
}

export function hasEffectivePolicyDigests(
  policy: RuntimeEnvironmentPolicy,
): boolean {
  return [
    policy.resourcesDigest,
    policy.volumesDigest,
    policy.networkDigest,
    policy.rbacDigest,
  ].every((value) => sha256.test(value));
}
