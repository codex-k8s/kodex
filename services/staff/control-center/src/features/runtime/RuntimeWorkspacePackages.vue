<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import type {
  RuntimeEnvironmentPolicyInput,
  RuntimeWorkspacePackages,
} from "@/shared/api/generated/openapi/types.gen";
import { validWorkspacePackages } from "./workspace-packages";
const props = defineProps<{
  policy: RuntimeEnvironmentPolicyInput;
  disabled: boolean;
}>();
const emit = defineEmits<{
  "update:policy": [policy: RuntimeEnvironmentPolicyInput];
}>();
const settings = computed(() => props.policy.resources.workspacePackages);
const mode = computed(() => settings.value?.mode ?? "NONE");
const { t } = useI18n();
function change(key: keyof RuntimeWorkspacePackages, event: Event) {
  const target = event.target;
  if (
    props.disabled ||
    !props.policy.managedWorkspace ||
    !(target instanceof HTMLInputElement || target instanceof HTMLSelectElement)
  )
    return;
  const value = target.value.trim();
  let next: RuntimeWorkspacePackages = { mode: mode.value, ...settings.value };
  switch (key) {
    case "mode":
      if (value !== "NONE" && value !== "MIRRORS" && value !== "PUBLIC") return;
      next = value === "NONE" ? { mode: "NONE" } : { ...next, mode: value };
      if (value === "PUBLIC") delete next.artifactDomains;
      break;
    case "artifactDomains":
      if (value)
        next.artifactDomains = value.split(",").map((host) => host.trim());
      else delete next.artifactDomains;
      break;
    case "pythonIndexUrl":
      if (value) next.pythonIndexUrl = value;
      else delete next.pythonIndexUrl;
      break;
    case "nodeRegistryUrl":
      if (value) next.nodeRegistryUrl = value;
      else delete next.nodeRegistryUrl;
  }
  emit("update:policy", {
    ...props.policy,
    resources: { ...props.policy.resources, workspacePackages: next },
  });
}
</script>
<template>
  <fieldset
    v-if="policy.managedWorkspace"
    class="workspace-packages"
    :disabled="disabled"
  >
    <label
      >{{ t("runtime.installPackages.title")
      }}<select :value="mode" @change="change('mode', $event)">
        <option
          v-for="name in ['NONE', 'MIRRORS', 'PUBLIC']"
          :key="name"
          :value="name"
        >
          {{ t("runtime.installPackages." + name) }}
        </option>
      </select></label
    >
    <p v-if="mode === 'NONE'">{{ t("runtime.installPackages.off") }}</p>
    <template v-else>
      <p>{{ t("runtime.installPackages.on") }}</p>
      <p>
        {{
          t(
            mode === "MIRRORS"
              ? "runtime.installPackages.mirrors"
              : "runtime.installPackages.public",
          )
        }}
      </p>
      <div class="workspace-package-indexes">
        <label
          >{{ t("runtime.installPackages.python")
          }}<input
            type="url"
            autocomplete="off"
            maxlength="512"
            :value="settings?.pythonIndexUrl"
            :placeholder="
              mode === 'PUBLIC'
                ? 'https://pypi.org/simple/'
                : 'https://mirror.example.org/simple/'
            "
            @input="change('pythonIndexUrl', $event)"
        /></label>
        <label
          >{{ t("runtime.installPackages.node")
          }}<input
            type="url"
            autocomplete="off"
            maxlength="512"
            :value="settings?.nodeRegistryUrl"
            :placeholder="
              mode === 'PUBLIC'
                ? 'https://registry.npmjs.org/'
                : 'https://mirror.example.org/npm/'
            "
            @input="change('nodeRegistryUrl', $event)"
        /></label>
      </div>
      <label v-if="mode === 'MIRRORS'"
        >{{ t("runtime.installPackages.hosts")
        }}<input
          type="text"
          autocomplete="off"
          :value="settings?.artifactDomains?.join(', ')"
          placeholder="files.example.org, cdn.example.org"
          @change="change('artifactDomains', $event)"
      /></label>
      <p v-if="!validWorkspacePackages(settings)" role="alert">
        {{ t("runtime.installPackages.invalid") }}
      </p>
    </template>
  </fieldset>
</template>
<style scoped>
.workspace-packages {
  display: grid;
  grid-column: 1/-1;
  gap: 8px;
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
  overflow-wrap: anywhere;
}
.workspace-package-indexes {
  display: grid;
  gap: 12px;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 260px), 1fr));
}
.workspace-packages label {
  display: grid;
  gap: 5px;
  min-width: 0;
}
.workspace-packages input,
.workspace-packages select {
  width: 100%;
  min-width: 0;
}
.workspace-packages p {
  margin: 0;
  color: var(--text-secondary);
}
.workspace-packages p[role="alert"] {
  color: var(--danger);
}
</style>
