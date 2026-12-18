<script setup lang="ts">
import { computed } from "vue";
import WorkspaceResultSummary from "./WorkspaceResultSummary.vue";
import WorkspacePackageHelp from "./WorkspacePackageHelp.vue";
import type { RuntimeEnvironmentSet } from "@/shared/api/generated/openapi/types.gen";
const props = defineProps<{
  version: RuntimeEnvironmentSet["currentVersion"];
  commandsOnly?: boolean;
}>();
const policy = computed(() => props.version.policy);
const noPrograms = computed(
  () =>
    (policy.value.resources.workspaceCommands?.mode ?? "CORPORATE") ===
      "CORPORATE" && props.version.tools.length === 0,
);
</script>
<template>
  <div>
    <dt>{{ $t("runtime.commandMode") }}</dt>
    <dd v-if="policy.managedWorkspace">
      {{
        $t(
          `runtime.commandModes.${policy.resources.workspaceCommands?.mode ?? "CORPORATE"}`,
        )
      }}
      <code v-if="policy.resources.workspaceCommands?.mode === 'DENYLIST'">{{
        policy.resources.workspaceCommands.deniedCommands?.join(", ")
      }}</code>
      <p v-if="noPrograms" role="note">
        <strong>{{ $t("runtime.noDirectCommands") }}</strong>
        {{ $t("runtime.directCommandsSetup") }}
      </p>
      <template v-else>
        <p>
          {{
            $t(
              `runtime.packages.mode.${policy.resources.workspacePackages?.mode ?? "NONE"}`,
            )
          }}
        </p>
        <WorkspacePackageHelp />
      </template>
    </dd>
    <dd v-else>{{ $t("runtime.managedWorkspaceOff") }}</dd>
  </div>
  <div v-if="!commandsOnly">
    <dt>{{ $t("runtime.resultLimits.title") }}</dt>
    <dd>
      <WorkspaceResultSummary :limits="policy.resources.workspaceLimits" />
    </dd>
  </div>
</template>
<style scoped>
dd,
code {
  overflow-wrap: anywhere;
}
p {
  margin: 6px 0 0;
  color: var(--text);
}
code {
  display: block;
}
</style>
