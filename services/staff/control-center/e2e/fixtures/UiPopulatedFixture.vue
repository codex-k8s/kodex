<script setup lang="ts">
import { computed, ref } from "vue";
import { useRoute } from "vue-router";
import CodeEditor from "../../src/shared/ui/CodeEditor.vue";
import VfsBrowser from "../../src/features/files/VfsBrowser.vue";
import RunsPage from "../../src/pages/RunsPage.vue";
import AssistantWorkspace from "../../src/features/assistant/components/AssistantWorkspace.vue";
import AutomationsWorkspace from "../../src/features/automations/AutomationsWorkspace.vue";
import { usePlatformStore } from "../../src/features/platform/store";
import type {
  BootstrapState,
  Schedule,
} from "../../src/shared/api/generated/openapi/types.gen";
import { selectProjectRef } from "../../src/shared/project-context";
const route = useRoute();
const source = ref("FROM scratch\n");
const projectRef = computed(() =>
  typeof route.params.projectRef === "string"
    ? route.params.projectRef
    : undefined,
);
const runsProject = projectRef.value;
if (runsProject && route.path.endsWith("/runs")) {
  selectProjectRef(runsProject);
  usePlatformStore().bootstrap = {
    organizationRef: "org_fixture",
    platformRole: "OWNER",
    currentUser: { ref: "user_fixture", displayName: "Fixture" },
    speechTranscription: { available: false, reason: "STT_NOT_CONFIGURED" },
  } as BootstrapState;
}
const automationProject = projectRef.value;
const automationItems = (
  window as Window & { fixtureAutomationSchedules?: Schedule[] }
).fixtureAutomationSchedules;
if (
  automationProject &&
  automationItems &&
  route.path.endsWith("/automations")
) {
  selectProjectRef(automationProject);
  usePlatformStore().applyPlatformSnapshot("SCHEDULE", automationProject, {
    catalog: { schedules: automationItems, page: {} },
  });
}
const context = computed(() => ({
  route: route.path,
  entityKind: projectRef.value ? "PROJECT" : "HOME",
  entityRef: projectRef.value ?? "",
  entityName: "Fixture",
  allowedOperations: [],
}));
</script>
<template>
  <div class="app-shell">
    <header class="topbar">Fixture</header>
    <div class="page-header"><h1>Readonly fixture</h1></div>
    <section
      v-if="route.path.includes('/configurations/')"
      class="configuration-editor"
    >
      <CodeEditor
        v-model="source"
        language="dockerfile"
        label="Source"
        sensitive
      />
    </section>
    <VfsBrowser
      v-else-if="route.path.includes('/files')"
      :project-ref="projectRef"
    />
    <RunsPage v-else-if="route.path.endsWith('/runs')" />
    <div
      v-else-if="projectRef && route.path.endsWith('/automations')"
      class="automation-layout-fixture"
    >
      <AutomationsWorkspace :project-ref="projectRef" />
    </div>
    <AssistantWorkspace v-else :context="context" :project-ref="projectRef" />
  </div>
</template>
<style scoped>
.topbar {
  height: 58px;
  min-height: 58px;
}
.app-shell {
  display: block;
  min-width: 0;
}
.page-header {
  padding: 8px;
}
.automation-layout-fixture {
  margin-inline: 280px 40px;
}
</style>
