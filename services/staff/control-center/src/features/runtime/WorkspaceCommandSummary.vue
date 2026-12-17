<script setup lang="ts">
import WorkspaceResultSummary from "./WorkspaceResultSummary.vue";
import WorkspacePackageHelp from "./WorkspacePackageHelp.vue";
import type { RuntimeEnvironmentPolicy } from "@/shared/api/generated/openapi/types.gen";
defineProps<{ policy: RuntimeEnvironmentPolicy; commandsOnly?: boolean }>();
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
      <WorkspacePackageHelp />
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
code {
  display: block;
}
</style>
