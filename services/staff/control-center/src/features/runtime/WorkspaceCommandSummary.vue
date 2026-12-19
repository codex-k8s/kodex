<script setup lang="ts">
import {
  commandsBlockedByFiles,
  copyRights,
  publishRights,
} from "./workspace-permissions";
import { computed } from "vue";
import WorkspaceResultSummary from "./WorkspaceResultSummary.vue";
import WorkspacePackageHelp from "./WorkspacePackageHelp.vue";
import type { RuntimeEnvironmentSet } from "@/shared/api/generated/openapi/types.gen";
const props = defineProps<{
  version: RuntimeEnvironmentSet["currentVersion"];
  commandsOnly?: boolean;
}>();
const policy = computed(() => props.version.policy);
const permissions = computed(() => policy.value.resources.workspacePermissions);
const packages = computed(() => policy.value.resources.workspacePackages);
const blocked = computed(() => commandsBlockedByFiles(permissions.value));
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
      <p v-if="blocked" role="note">
        {{ $t("runtime.filePermissions.limited") }}
      </p>
      <p v-else-if="noPrograms" role="note">
        <strong>{{ $t("runtime.noDirectCommands") }}</strong>
        {{ $t("runtime.directCommandsSetup") }}
      </p>
      <template v-else>
        <p>
          {{ $t(`runtime.packages.mode.${packages?.mode ?? "NONE"}`) }}
        </p>
        <ul v-if="packages && packages.mode !== 'NONE'" class="rights">
          <li>
            {{ $t("runtime.installPackages.python") }} ·
            {{
              packages.pythonIndexUrl ||
              (packages.mode === "PUBLIC"
                ? "PyPI"
                : $t("runtime.installPackages.NONE"))
            }}
          </li>
          <li>
            {{ $t("runtime.installPackages.node") }} ·
            {{
              packages.nodeRegistryUrl ||
              (packages.mode === "PUBLIC"
                ? "npm"
                : $t("runtime.installPackages.NONE"))
            }}
          </li>
          <li v-if="packages.artifactDomains?.length">
            {{ $t("runtime.packages.domains") }} ·
            {{ packages.artifactDomains.join(", ") }}
          </li>
        </ul>
        <WorkspacePackageHelp />
      </template>
    </dd>
    <dd v-else>{{ $t("runtime.managedWorkspaceOff") }}</dd>
  </div>
  <div v-if="policy.managedWorkspace">
    <dt>{{ $t("runtime.filePermissions.copy") }}</dt>
    <dd v-if="permissions">
      <ul class="rights">
        <li v-for="key in [...copyRights, ...publishRights]" :key="key">
          {{ $t("runtime.filePermissions." + key) }} ·
          <strong>{{
            $t(permissions[key] ? "common.yes" : "common.no")
          }}</strong>
        </li>
      </ul>
    </dd>
    <dd v-else>{{ $t("runtime.filePermissions.standard") }}</dd>
  </div>
  <div v-if="!commandsOnly">
    <dt>{{ $t("runtime.resultLimits.title") }}</dt>
    <dd>
      <WorkspaceResultSummary :limits="policy.resources.workspaceLimits" />
    </dd>
  </div>
</template>
<style scoped>
.rights {
  padding: 0;
  margin: 0;
  list-style: none;
}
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
