<script setup lang="ts">
import { validWorkspacePackages } from "@/features/runtime/workspace-packages";
import { validWorkspacePermissions } from "@/features/runtime/workspace-permissions";
import { computed, watch } from "vue";

import {
  operationParameter,
  type EditablePlanOperation,
} from "@/features/assistant/model";
import {
  defaultRuntimeEnvironmentPolicy,
  runtimeTimeoutFields,
  validateEnvironmentInput,
  workspaceCommandDraft,
  workspaceLimitsDraft,
} from "@/features/runtime/environment-form";
import RuntimeEnvironmentPolicyFields from "@/features/runtime/RuntimeEnvironmentPolicyFields.vue";
import type {
  RuntimeEnvironmentPolicyInput,
  RuntimeVolumeInput,
  RuntimeWebAccess,
} from "@/shared/api/generated/openapi/types.gen";

const props = defineProps<{
  operation: EditablePlanOperation;
  disabled: boolean;
}>();
const emit = defineEmits<{
  valid: [value: boolean];
  dirty: [];
  parameter: [key: string, value: unknown];
}>();

function record(value: unknown): Record<string, unknown> | undefined {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : undefined;
}

function exactKeys(
  value: Record<string, unknown>,
  keys: readonly string[],
): boolean {
  return (
    Object.keys(value).length === keys.length &&
    keys.every((key) => key in value)
  );
}

function parsePolicy(raw: unknown): RuntimeEnvironmentPolicyInput | undefined {
  const value = record(raw);
  if (
    !value ||
    !exactKeys(value, [
      "resources",
      "volumes",
      "networkDestinations",
      "webAccess",
      "kubernetesAccess",
      ...("managedWorkspace" in value ? ["managedWorkspace"] : []),
    ])
  )
    return undefined;
  if (
    "managedWorkspace" in value &&
    typeof value.managedWorkspace !== "boolean"
  )
    return undefined;
  const resources = record(value.resources);
  const resourceKeys = [
    "cpuRequestMilli",
    "cpuLimitMilli",
    "memoryRequestMib",
    "memoryLimitMib",
    "ephemeralStorageRequestMib",
    "ephemeralStorageLimitMib",
  ] as const;
  if (
    !resources ||
    !exactKeys(resources, [
      ...resourceKeys,
      ...runtimeTimeoutFields.filter((key) => key in resources),
      ...("workspaceLimits" in resources ? ["workspaceLimits"] : []),
      ...("workspacePackages" in resources ? ["workspacePackages"] : []),
      ...("workspacePermissions" in resources ? ["workspacePermissions"] : []),
      ...("workspaceCommands" in resources ? ["workspaceCommands"] : []),
    ]) ||
    ("workspaceLimits" in resources &&
      !workspaceLimitsDraft(resources.workspaceLimits)) ||
    ("workspacePackages" in resources &&
      !validWorkspacePackages(resources.workspacePackages)) ||
    ("workspacePermissions" in resources &&
      !validWorkspacePermissions(resources.workspacePermissions)) ||
    ("workspaceCommands" in resources &&
      !workspaceCommandDraft(resources.workspaceCommands)) ||
    runtimeTimeoutFields.some(
      (key) => key in resources && typeof resources[key] !== "number",
    ) ||
    resourceKeys.some((key) => typeof resources[key] !== "number")
  )
    return undefined;
  if (!Array.isArray(value.volumes) || value.volumes.length > 16)
    return undefined;
  const volumes: RuntimeVolumeInput[] = [];
  for (const rawVolume of value.volumes) {
    const volume = record(rawVolume);
    if (
      !volume ||
      !exactKeys(volume, ["name", "kind", "sizeMib"]) ||
      typeof volume.name !== "string" ||
      (volume.kind !== "EPHEMERAL_DISK" &&
        volume.kind !== "EPHEMERAL_MEMORY") ||
      typeof volume.sizeMib !== "number"
    )
      return undefined;
    volumes.push({
      name: volume.name,
      kind: volume.kind,
      sizeMib: volume.sizeMib,
    });
  }
  const allowed = ["DNS", "PROVIDER_PROXY", "RUNTIME_CALLBACK"];
  if (
    !Array.isArray(value.networkDestinations) ||
    value.networkDestinations.length !== 3 ||
    value.networkDestinations.some(
      (item) => typeof item !== "string" || !allowed.includes(item),
    ) ||
    value.kubernetesAccess !== "NONE"
  )
    return undefined;
  const webAccess = value.webAccess;
  if (!record(webAccess)) return undefined;
  const typedWebAccess = webAccess as RuntimeWebAccess;
  if (
    ![
      "NONE",
      "ALLOWLIST_READ_ONLY",
      "ALLOWLIST_FULL",
      "FULL_PUBLIC",
      "PUBLIC_READ_ONLY",
    ].includes(typedWebAccess.mode) ||
    !Array.isArray(typedWebAccess.rules) ||
    (typedWebAccess.excludedDomains !== undefined &&
      (!Array.isArray(typedWebAccess.excludedDomains) ||
        !typedWebAccess.excludedDomains.every(
          (name) => typeof name === "string",
        )))
  )
    return undefined;
  return {
    ...("managedWorkspace" in value
      ? { managedWorkspace: value.managedWorkspace as boolean }
      : {}),
    resources: {
      ...(workspaceLimitsDraft(resources.workspaceLimits)
        ? { workspaceLimits: resources.workspaceLimits }
        : {}),
      ...(validWorkspacePackages(resources.workspacePackages)
        ? { workspacePackages: resources.workspacePackages }
        : {}),
      ...(validWorkspacePermissions(resources.workspacePermissions)
        ? { workspacePermissions: resources.workspacePermissions }
        : {}),
      ...(workspaceCommandDraft(resources.workspaceCommands)
        ? { workspaceCommands: resources.workspaceCommands }
        : {}),
      ...Object.fromEntries(
        runtimeTimeoutFields
          .filter((key) => key in resources)
          .map((key) => [key, resources[key] as number]),
      ),
      cpuRequestMilli: resources.cpuRequestMilli as number,
      cpuLimitMilli: resources.cpuLimitMilli as number,
      memoryRequestMib: resources.memoryRequestMib as number,
      memoryLimitMib: resources.memoryLimitMib as number,
      ephemeralStorageRequestMib:
        resources.ephemeralStorageRequestMib as number,
      ephemeralStorageLimitMib: resources.ephemeralStorageLimitMib as number,
    },
    volumes,
    networkDestinations:
      value.networkDestinations as RuntimeEnvironmentPolicyInput["networkDestinations"],
    webAccess: {
      mode: typedWebAccess.mode,
      ...(typedWebAccess.excludedDomains?.length
        ? { excludedDomains: [...typedWebAccess.excludedDomains] }
        : {}),
      rules: typedWebAccess.rules.map((rule) => ({
        ...rule,
        httpMethods: [...rule.httpMethods],
      })),
    },
    kubernetesAccess: value.kubernetesAccess,
  };
}

const proposed = computed(() => {
  try {
    return operationParameter(props.operation, "policy");
  } catch {
    return undefined;
  }
});
const policy = computed(() =>
  proposed.value === undefined
    ? props.operation.value.type === "PREPARE_RUNTIME_ENVIRONMENT_REVISION"
      ? parsePolicy(props.operation.value.before.policyInput)
      : defaultRuntimeEnvironmentPolicy()
    : parsePolicy(proposed.value),
);
const problems = computed(() => {
  if (!policy.value) return ["assistant.planEditor.environmentPolicyInvalid"];
  return [
    ...new Set(
      validateEnvironmentInput({
        name: "Assistant draft",
        description: "",
        imageArtifactRef: "imgart_example",
        tools: [],
        values: [],
        secretBindings: [],
        policy: policy.value,
      })
        .filter((problem) => problem.field.startsWith("policy"))
        .map((problem) => problem.message),
    ),
  ];
});
const compact = computed(() => {
  if (
    props.operation.value.type !== "PREPARE_RUNTIME_ENVIRONMENT_REVISION" ||
    problems.value.length > 0 ||
    !policy.value ||
    !["NONE", "ALLOWLIST_READ_ONLY"].includes(policy.value.webAccess.mode)
  )
    return false;
  const before = parsePolicy(props.operation.value.before.policyInput);
  return Boolean(
    before && JSON.stringify(policy.value) === JSON.stringify(before),
  );
});
watch(
  () => problems.value.length === 0,
  (valid) => emit("valid", valid),
  { immediate: true },
);

function update(value: RuntimeEnvironmentPolicyInput): void {
  emit("parameter", "policy", value);
  emit("dirty");
}
</script>

<template>
  <div class="assistant-environment-policy">
    <component
      :is="compact ? 'details' : 'div'"
      class="assistant-environment-policy__advanced"
    >
      <summary v-if="compact">
        {{ $t("common.advanced") }}
        <small>{{ $t("assistant.settings.environmentAdvanced") }}</small>
        <small v-if="policy">{{
          $t("assistant.planEditor.environmentPolicySummary", {
            cpuRequest: policy.resources.cpuRequestMilli,
            cpuLimit: policy.resources.cpuLimitMilli,
            memoryRequest: policy.resources.memoryRequestMib,
            memoryLimit: policy.resources.memoryLimitMib,
            volumes: policy.volumes.length,
            webMode: $t(`runtime.webAccessModeLabel.${policy.webAccess.mode}`),
            webRules: policy.webAccess.rules.length,
          })
        }}</small>
      </summary>
      <p
        v-else-if="
          operation.value.type === 'PREPARE_RUNTIME_ENVIRONMENT_REVISION'
        "
        class="secondary-text"
        role="status"
      >
        {{ $t("assistant.planEditor.environmentPolicyReview") }}
      </p>
      <RuntimeEnvironmentPolicyFields
        :policy="policy ?? defaultRuntimeEnvironmentPolicy()"
        :disabled="disabled || !policy"
        :resource-defaults-available="false"
        :managed-workspace-available="
          !operation.value.before.systemAssistantRef
        "
        @update:policy="update"
      />
    </component>
    <p
      v-for="problem in problems"
      :key="problem"
      class="field-error"
      role="alert"
    >
      {{ $t(problem) }}
    </p>
  </div>
</template>

<style scoped>
.assistant-environment-policy {
  display: grid;
  gap: 12px;
  min-width: 0;
}
.field-error {
  color: var(--color-danger, #b42318);
}
div.assistant-environment-policy__advanced {
  display: grid;
  gap: 12px;
}
.assistant-environment-policy__advanced > .runtime-policy-fields {
  margin-top: 12px;
}
.assistant-environment-policy__advanced > summary {
  cursor: pointer;
}
.assistant-environment-policy__advanced > summary > small {
  display: block;
  margin-top: 4px;
  color: var(--color-text-secondary);
}
</style>
