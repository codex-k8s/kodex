<script setup lang="ts">
import RuntimeTimeoutOverview from "@/features/runtime/RuntimeTimeoutOverview.vue";
import "@/shared/ui/settings-table.css";
import ReleaseUpdatePanelReconnect from "@/features/administration/ReleaseUpdatePanelReconnect.vue";
import ReleaseUpdatePanel from "@/features/administration/ReleaseUpdatePanel.vue";
import ArtifactScanningPanel from "@/features/administration/ArtifactScanningPanel.vue";
import FileLimitsPanel from "@/features/administration/FileLimitsPanel.vue";
import MaintenancePanel from "@/features/administration/MaintenancePanel.vue";
import BrandingPanel from "@/features/branding/BrandingPanel.vue";
import VoiceTextarea from "@/shared/ui/VoiceTextarea.vue";
import OwnerInstructionBudget from "@/features/assistant/components/OwnerInstructionBudget.vue";
import { useOwnerInstructions } from "@/features/assistant/owner-instructions";
import { computed, ref, watch } from "vue";

import {
  assistantEffectiveRuntimeState,
  latestAssistantSnapshot,
} from "@/features/assistant/model";
import { usePlatformStore } from "@/features/platform/store";
import { useRealtimeStore } from "@/features/realtime/store";
import type { ReleaseUpdateStatus } from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import AsyncState from "@/shared/ui/AsyncState.vue";
import PageFrame from "@/shared/ui/PageFrame.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { useServerMessage } from "@/shared/ui/server-message";

const serverMessage = useServerMessage();
const platform = usePlatformStore();
const realtime = useRealtimeStore();
const observedReleaseUpdate = ref<ReleaseUpdateStatus | null>();
const releaseInterrupted = ref(false);
const retainManualRelease = ref(false);
const releaseRevision = ref(0);
const canManage = computed(() =>
  platform.bootstrap?.nextActions.includes("EDIT"),
);
const {
  text: ownerInstructions,
  bytes,
  valid,
  source,
  reset,
} = useOwnerInstructions();
const busy = ref(false);
const problem = ref<AppProblem>();
const state = computed(() =>
  canManage.value ? platform.administration : undefined,
);
const releaseUpdate = computed(() =>
  observedReleaseUpdate.value === undefined
    ? state.value?.releaseUpdate
    : observedReleaseUpdate.value,
);
// При сбое канала убираем карточку из DOM. Возвращать можно только ручной
// ввод в форме без тегов из отчёта. Отказ, истечение допуска и смена владельца
// уничтожают и этот экземпляр, даже при следующем READY в том же цикле Vue.
function receiveReleaseUpdate(
  report: ReleaseUpdateStatus | null,
  reason?: "INTERRUPTED",
) {
  const previous = releaseUpdate.value;
  releaseInterrupted.value = reason === "INTERRUPTED" && !!previous;
  retainManualRelease.value =
    releaseInterrupted.value &&
    previous?.currentTag === undefined &&
    previous?.candidateTag === undefined;
  if (!report && !retainManualRelease.value) releaseRevision.value++;
  observedReleaseUpdate.value = report;
}

const currentAssistant = computed(() =>
  state.value
    ? latestAssistantSnapshot(state.value.assistant, platform.assistant)
    : undefined,
);
async function load(): Promise<void> {
  await platform.loadAdministration();
  reset(currentAssistant.value);
}

async function save(): Promise<void> {
  if (
    busy.value ||
    !source.value ||
    !valid.value ||
    !currentAssistant.value?.nextActions.includes("EDIT")
  )
    return;
  busy.value = true;
  problem.value = undefined;
  try {
    reset(
      await platform.updateAssistantInstructions(
        ownerInstructions.value,
        source.value,
      ),
    );
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    busy.value = false;
  }
}

watch(
  [
    canManage,
    () => platform.bootstrap?.organizationRef,
    () => platform.bootstrap?.currentUser.ref,
  ],
  ([allowed], _, onCleanup) => {
    receiveReleaseUpdate(null);
    observedReleaseUpdate.value = undefined;
    if (!allowed) {
      reset(undefined);
      return;
    }
    onCleanup(realtime.watchReleaseUpdate(receiveReleaseUpdate));
    void load();
  },
  { immediate: true },
);
</script>

<template>
  <PageFrame
    :title="$t('administration.title')"
    :subtitle="$t('administration.subtitle')"
  >
    <template v-if="state" #actions
      ><RouterLink class="button" to="/administration/providers">{{
        $t("providers.title")
      }}</RouterLink
      ><RouterLink class="button" to="/administration/access">{{
        $t("access.title")
      }}</RouterLink
      ><RouterLink class="button" to="/administration/audit">{{
        $t("audit.title")
      }}</RouterLink></template
    >
    <p v-if="!canManage" role="status">{{ $t("common.forbidden") }}</p>
    <AsyncState
      v-else
      :loading="platform.loading.administration"
      :problem="platform.problems.administration"
      @retry="load"
    >
      <template v-if="state"
        ><nav class="configuration-links" :aria-label="$t('managed.title')">
          <RuntimeTimeoutOverview />
          <RouterLink
            v-for="kind in ['ROLE_IMAGE', 'SYSTEM_STT']"
            :key="kind"
            class="button"
            :to="`/configurations/${kind}`"
            >{{ $t(`managed.kinds.${kind}`) }}</RouterLink
          >
        </nav>
        <div class="metric-grid">
          <article class="metric-card">
            <span>{{ $t("administration.core") }}</span
            ><StatusBadge :state="state.coreReady ? 'READY' : 'FAILED'" />
            <p>{{ state.coreSummary }}</p>
          </article>
          <article class="metric-card">
            <span>{{ $t("administration.assistant") }}</span
            ><StatusBadge
              :state="
                currentAssistant
                  ? assistantEffectiveRuntimeState(currentAssistant)
                  : 'RECOVERING'
              "
              :label="currentAssistant?.readinessSummary"
            />
          </article>
          <article class="metric-card">
            <span>{{ $t("administration.adapters") }}</span
            ><strong>{{ state.optionalAdapters.length }}</strong>
          </article>
        </div>
        <div class="administration-grid">
          <KeepAlive
            v-if="releaseUpdate || retainManualRelease"
            :key="releaseRevision"
          >
            <ReleaseUpdatePanel
              v-if="releaseUpdate"
              class="administration-release-update"
              :update="releaseUpdate"
            />
          </KeepAlive>
          <ReleaseUpdatePanelReconnect
            v-if="releaseInterrupted"
            class="administration-release-update"
            :retained="retainManualRelease"
          />
          <MaintenancePanel
            v-if="state.maintenance"
            class="administration-release-update"
            :state="state.maintenance"
          />
          <FileLimitsPanel
            v-if="state.fileLimits"
            :settings="state.fileLimits"
            @refresh="platform.loadAdministration()"
          />
          <ArtifactScanningPanel
            v-if="state.artifactScanning"
            :settings="state.artifactScanning"
            @refresh="platform.loadAdministration()"
          />
          <BrandingPanel />
          <section class="panel">
            <h2 id="system-instruction-heading">
              {{ $t("administration.ownerInstructions") }}
            </h2>
            <p>{{ $t("administration.corePromptProtected") }}</p>
            <VoiceTextarea
              v-model="ownerInstructions"
              aria-labelledby="system-instruction-heading"
              aria-describedby="system-instruction-bytes"
              :aria-invalid="!!source && !valid"
              :readonly="!currentAssistant?.nextActions.includes('EDIT')"
              :disabled="busy || !source"
            />
            <div id="system-instruction-bytes">
              <OwnerInstructionBudget :bytes="bytes" />
            </div>
            <button
              v-if="currentAssistant?.nextActions.includes('EDIT')"
              class="button button--primary"
              type="button"
              :disabled="busy || !valid"
              @click="save"
            >
              {{ $t("common.save") }}
            </button>
            <ProblemNotice v-if="problem" :problem="problem" compact />
          </section>
          <section class="panel">
            <h2>{{ $t("administration.incidents") }}</h2>
            <div
              v-if="state.incidents.length"
              class="administration-table-wrap"
              data-settings-list="facts"
            >
              <table
                class="administration-table administration-table--incidents"
              >
                <thead>
                  <tr>
                    <th scope="col">{{ $t("common.description") }}</th>
                    <th scope="col">{{ $t("administration.nextStep") }}</th>
                    <th scope="col">{{ $t("common.status") }}</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="incident in state.incidents" :key="incident.ref">
                    <td :data-label="$t('common.description')">
                      <strong>{{ serverMessage(incident.safeSummary) }}</strong>
                    </td>
                    <td :data-label="$t('administration.nextStep')">
                      {{ serverMessage(incident.safeNextStep) }}
                    </td>
                    <td :data-label="$t('common.status')">
                      <StatusBadge :state="incident.state" />
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
            <p v-else>{{ $t("administration.noIncidents") }}</p>
          </section>
        </div></template
      >
    </AsyncState>
  </PageFrame>
</template>

<style scoped>
.configuration-links {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 16px;
}
.administration-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(370px, 100%), 1fr));
  overflow-wrap: anywhere;
  gap: 16px;
}
.administration-grid > * {
  min-width: 0;
}

.administration-release-update {
  grid-column: 1 / -1;
}
.panel :deep(textarea) {
  margin: 12px 0;
}
.administration-table-wrap {
  min-width: 0;
  overflow-x: auto;
  border: 1px solid var(--border);
  border-radius: 8px;
}
.administration-table {
  width: 100%;
  min-width: 700px;
  border-collapse: collapse;
  table-layout: fixed;
  background: var(--surface);
}
.administration-table th,
.administration-table td {
  padding: 10px 12px;
  text-align: left;
  vertical-align: middle;
}
.administration-table th {
  color: var(--muted);
  font-size: 0.72rem;
  font-weight: 600;
}
.administration-table tbody tr + tr {
  border-top: 1px solid var(--border);
}
.administration-table--incidents th:first-child {
  width: 40%;
}
.administration-table--incidents th:nth-child(2) {
  width: 42%;
}
.administration-table--incidents th:last-child {
  width: 18%;
}
</style>
