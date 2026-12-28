<script setup lang="ts">
import ResourceIconEditor from "@/features/chat-navigation/ResourceIconEditor.vue";
import { Settings2 } from "@lucide/vue";
import {
  computed,
  nextTick,
  reactive,
  ref,
  shallowRef,
  useId,
  watch,
} from "vue";
import { useRoute } from "vue-router";

import { usePlatformStore } from "@/features/platform/store";
import ProjectFormFields from "@/features/projects/ProjectFormFields.vue";
import { useRuntimeStore } from "@/features/runtime/store";
import { useRealtimeStore } from "@/features/realtime/store";
import ArtifactList from "@/features/workboard/components/ArtifactList.vue";
import AttentionList from "@/features/workboard/components/AttentionList.vue";
import ProjectAgentList from "@/features/workboard/components/ProjectAgentList.vue";
import ProjectResources from "@/features/workboard/components/ProjectResources.vue";
import RunWorkItem from "@/features/workboard/components/RunWorkItem.vue";
import WorkboardSection from "@/features/workboard/components/WorkboardSection.vue";
import {
  collectAttention,
  projectArtifacts,
  projectRuntimeEnvironments,
  projectSchedules,
} from "@/features/workboard/model";
import type {
  Project,
  ProjectInput,
} from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import PageFrame from "@/shared/ui/PageFrame.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";

const platform = usePlatformStore();
const runtime = useRuntimeStore();
const realtime = useRealtimeStore();
const route = useRoute();
const assistantForm = computed(() => route.query.assistantForm === "1");
const projectRef = computed(() => String(route.params.projectRef));
const project = computed(() => platform.projects[projectRef.value]);
const snapshot = (kind: Parameters<typeof platform.realtimeSnapshot>[0]) =>
  platform.realtimeSnapshot(kind, projectRef.value);
const projectReady = computed(() =>
  Boolean(snapshot("PROJECT") && project.value),
);
const canEditProject = computed(
  () => projectReady.value && project.value?.nextActions.includes("EDIT"),
);
const settingsTarget = shallowRef<Project>();
const settingsFormId = `project-settings-${useId()}`;
const settingsForm = reactive<ProjectInput>({
  name: "",
  purpose: "",
  language: "ru",
});
const settingsValid = ref(false);
const settingsBusy = ref(false);
const settingsProblem = ref<AppProblem>();
const settingsError = ref<HTMLElement>();
const canSaveSettings = computed(() => {
  const target = settingsTarget.value;
  if (!target || target.ref !== projectRef.value) return false;
  return Boolean(
    canEditProject.value &&
    settingsValid.value &&
    !settingsBusy.value &&
    settingsProblem.value?.kind !== "conflict" &&
    (settingsForm.name !== target.name ||
      settingsForm.purpose !== target.purpose ||
      settingsForm.language !== target.language),
  );
});

watch(projectRef, () => {
  settingsTarget.value = undefined;
});
function openProjectSettings(): void {
  const current = project.value;
  if (!canEditProject.value || !current || settingsBusy.value) return;
  settingsProblem.value = undefined;
  settingsValid.value = false;
  settingsForm.name = current.name;
  settingsForm.purpose = current.purpose;
  settingsForm.language = current.language;
  settingsTarget.value = { ...current };
}

async function saveProjectSettings(): Promise<void> {
  const target = settingsTarget.value;
  if (!target || !canSaveSettings.value) return;
  settingsBusy.value = true;
  settingsProblem.value = undefined;
  try {
    await platform.saveProject({ ...settingsForm }, target);
    settingsTarget.value = undefined;
  } catch (error) {
    if (settingsTarget.value !== target) return;
    settingsProblem.value = asProblem(error);
    if (settingsProblem.value.kind === "conflict") {
      void platform.loadProject(target.ref);
    }
    void nextTick(() => settingsError.value?.focus());
  } finally {
    settingsBusy.value = false;
  }
}

const overviewReady = computed(() => Boolean(snapshot("PROJECT")));
const projectUnavailable = computed(
  () =>
    !project.value &&
    (overviewReady.value ||
      (!refreshing.value &&
        realtime.platformState.state === "offline" &&
        !!realtime.platformState.problemCode)),
);
const runsReady = computed(() => Boolean(snapshot("RUN")));
const agentsReady = computed(() => Boolean(snapshot("AGENT")));
const schedulesReady = computed(() => Boolean(snapshot("SCHEDULE")));
const environmentsReady = computed(() =>
  Boolean(snapshot("RUNTIME_ENVIRONMENT")),
);
const environmentNextPageToken = computed(
  () => snapshot("RUNTIME_ENVIRONMENT")?.nextPageToken,
);

const canCreateRun = computed(() =>
  project.value?.nextActions.includes("CREATE_RUN"),
);
const projectRuns = computed(() =>
  platform.runList
    .filter((run) => run.projectRef === projectRef.value)
    .sort((left, right) => right.createdAt.localeCompare(left.createdAt)),
);
const activeRuns = computed(() =>
  projectRuns.value.filter((run) =>
    ["QUEUED", "RUNNING", "WAITING_HUMAN", "CANCELLING"].includes(run.state),
  ),
);
const projectAgents = computed(() =>
  Object.values(platform.agents)
    .filter(
      (agent) =>
        agent.projectRef === projectRef.value &&
        !agent.system &&
        agent.state !== "ARCHIVED",
    )
    .sort(
      (left, right) =>
        Number(right.enabled) - Number(left.enabled) ||
        left.name.localeCompare(right.name),
    ),
);
const pendingGates = computed(() =>
  (platform.overview?.pendingGates ?? []).filter(
    (gate) => gate.projectRef === projectRef.value,
  ),
);
const attention = computed(() =>
  collectAttention(projectRuns.value, pendingGates.value),
);
const recentArtifacts = computed(() =>
  projectArtifacts(platform.overview?.recentArtifacts ?? [], projectRef.value),
);
const schedules = computed(() =>
  projectSchedules(Object.values(platform.schedules), projectRef.value),
);
const environments = computed(() =>
  projectRuntimeEnvironments(
    Object.values(runtime.environments),
    projectRef.value,
  ),
);
const refreshing = computed(
  () =>
    ["connecting", "recovering"].includes(realtime.platformState.state) &&
    [
      projectReady.value,
      overviewReady.value,
      runsReady.value,
      agentsReady.value,
      schedulesReady.value,
      environmentsReady.value,
    ].some(Boolean),
);
function refresh(): void {
  realtime.refreshSession();
}
</script>

<template>
  <Teleport to="#assistant-form-slot" :disabled="!assistantForm" defer>
    <PageFrame
      class="project-workboard-page"
      :title="project?.name ?? $t('app.project')"
      :subtitle="project?.purpose ?? $t('project.subtitle')"
      :eyebrow="$t('app.project')"
    >
      <template v-if="project" #actions>
        <ResourceIconEditor
          v-if="projectReady && !assistantForm"
          :target="project"
        />
        <button
          v-if="canEditProject && !assistantForm"
          class="button"
          type="button"
          @click="openProjectSettings"
        >
          <Settings2 :size="16" aria-hidden="true" />
          {{ $t("projects.settings") }}
        </button>
        <RouterLink
          v-if="canEditProject"
          class="button"
          :to="{
            name: 'integrations',
            query: { section: 'communications', projectRef },
          }"
        >
          {{ $t("integrationsRedesign.tabs.COMMUNICATIONS") }}
        </RouterLink>
        <RouterLink
          v-if="canCreateRun"
          class="button button--primary"
          :to="`/projects/${projectRef}/runs/new`"
        >
          {{ $t("runs.new") }}
        </RouterLink>
      </template>

      <section
        v-if="projectUnavailable"
        class="project-unavailable"
        role="alert"
      >
        <p>
          {{ $t(overviewReady ? "errors.NOT_FOUND" : "project.unavailable") }}
        </p>
        <RouterLink class="button" to="/projects">{{
          $t("nav.projects")
        }}</RouterLink>
        <button v-if="!overviewReady" class="button" @click="refresh">
          {{ $t("common.retry") }}
        </button>
      </section>
      <p v-else-if="!project" role="status">{{ $t("common.loading") }}</p>
      <div v-else class="project-workboard">
        <div class="project-workboard__main">
          <WorkboardSection
            :title="$t('workboard.attention')"
            :count="attention.length"
            :loading="!overviewReady && !runsReady"
            :refreshing="refreshing"
            :ready="overviewReady || runsReady"
            :empty="attention.length === 0"
            :empty-text="$t('workboard.noAttention')"
            @retry="refresh"
          >
            <template #action>
              <RouterLink
                :to="`/decisions?projectRef=${encodeURIComponent(projectRef)}`"
                >{{ $t("common.all") }}</RouterLink
              >
            </template>
            <AttentionList :items="attention" preserve-project />
          </WorkboardSection>

          <WorkboardSection
            :title="$t('workboard.runningNow')"
            :count="activeRuns.length"
            :loading="!runsReady"
            :refreshing="refreshing"
            :ready="runsReady"
            :empty="activeRuns.length === 0"
            :empty-text="$t('workboard.noActiveRuns')"
            @retry="refresh"
          >
            <template #action>
              <RouterLink :to="`/projects/${projectRef}/runs`">{{
                $t("workboard.allProjectRuns")
              }}</RouterLink>
            </template>
            <RunWorkItem
              v-for="run in activeRuns.slice(0, 8)"
              :key="run.ref"
              :run="run"
              preserve-project
            />
          </WorkboardSection>

          <WorkboardSection
            :title="$t('workboard.recentResults')"
            :count="recentArtifacts.length"
            :loading="!overviewReady"
            :refreshing="refreshing"
            :ready="overviewReady"
            :empty="recentArtifacts.length === 0"
            :empty-text="$t('workboard.noRecentResults')"
            @retry="refresh"
          >
            <template #action>
              <RouterLink :to="`/projects/${projectRef}/files`">{{
                $t("workboard.allProjectFiles")
              }}</RouterLink>
            </template>
            <ArtifactList :artifacts="recentArtifacts" />
          </WorkboardSection>

          <WorkboardSection
            :title="$t('agents.title')"
            :count="projectAgents.length"
            :loading="!agentsReady"
            :refreshing="refreshing"
            :ready="agentsReady"
            :empty="projectAgents.length === 0"
            :empty-text="$t('agents.emptyTitle')"
            @retry="refresh"
          >
            <template #action>
              <RouterLink :to="`/projects/${projectRef}/agents`">{{
                $t("common.all")
              }}</RouterLink>
            </template>
            <ProjectAgentList :agents="projectAgents.slice(0, 8)" />
          </WorkboardSection>
        </div>

        <aside
          v-if="project"
          class="project-workboard__resources"
          :aria-label="$t('workboard.resources')"
        >
          <ProjectResources
            :project="project"
            :schedules="schedules"
            :environments="environments"
            :schedules-ready="schedulesReady"
            :environments-ready="environmentsReady"
            :schedules-loading="!schedulesReady"
            :environments-loading="!environmentsReady"
            :schedules-unavailable="false"
            :environments-unavailable="false"
            :environments-truncated="Boolean(environmentNextPageToken)"
            @retry-schedules="refresh"
            @retry-environments="refresh"
          />
        </aside>
      </div>
      <ModalDialog
        v-if="settingsTarget"
        :title="$t('projects.settings')"
        :busy="settingsBusy"
        @close="settingsTarget = undefined"
      >
        <form
          :id="settingsFormId"
          class="form-grid"
          @submit.prevent="saveProjectSettings"
        >
          <ProjectFormFields
            v-model:name="settingsForm.name"
            v-model:purpose="settingsForm.purpose"
            v-model:language="settingsForm.language"
            :disabled="settingsBusy"
            initial-focus
            @valid="settingsValid = $event"
          />
          <div
            v-if="settingsProblem"
            ref="settingsError"
            class="field--wide"
            tabindex="-1"
          >
            <ProblemNotice
              v-if="settingsProblem.kind !== 'conflict'"
              :problem="settingsProblem"
              compact
            />
            <p v-else role="alert">{{ $t("projects.settingsConflict") }}</p>
          </div>
        </form>
        <template #actions>
          <button
            class="button"
            type="button"
            :disabled="settingsBusy"
            @click="settingsTarget = undefined"
          >
            {{ $t("common.cancel") }}
          </button>
          <button
            class="button button--primary"
            type="submit"
            :form="settingsFormId"
            :disabled="!canSaveSettings"
          >
            {{ $t("common.save") }}
          </button>
        </template>
      </ModalDialog>
    </PageFrame>
  </Teleport>
</template>

<style scoped>
.project-unavailable {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
.project-unavailable p {
  flex-basis: 100%;
}
.project-workboard-page {
  container: project-workboard / inline-size;
}
.project-workboard {
  display: grid;
  grid-template-columns: minmax(0, 2.15fr) minmax(300px, 0.85fr);
  align-items: start;
  gap: 16px;
  margin-top: 16px;
}
.project-workboard__main {
  display: grid;
  gap: 16px;
}
@container project-workboard (width < 900px) {
  .project-workboard {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
