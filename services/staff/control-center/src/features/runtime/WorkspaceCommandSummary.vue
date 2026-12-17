<script setup lang="ts">
import type { RuntimeEnvironmentPolicy } from "@/shared/api/generated/openapi/types.gen";
defineProps<{ policy: RuntimeEnvironmentPolicy }>();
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
    </dd>
    <dd v-else>{{ $t("runtime.managedWorkspaceOff") }}</dd>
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
