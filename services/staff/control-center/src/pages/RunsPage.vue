<script setup lang="ts">
import { computed, onBeforeUnmount, ref, useId, watch } from "vue";
import { Search, RefreshCw, Plus } from "@lucide/vue";
import { useRoute } from "vue-router";
import { usePlatformStore } from "@/features/platform/store";
import { useRealtimeStore } from "@/features/realtime/store";
import RunsBoard from "@/features/workboard/components/RunsBoard.vue";
import WorkboardSection from "@/features/workboard/components/WorkboardSection.vue";
import { type RunFilter } from "@/features/workboard/model";
import { useLogicalWorks } from "@/features/workboard/logical-works";
import { logicalWorkQueueMessages } from "@/shared/ui/runtime-queue";
import PageFrame from "@/shared/ui/PageFrame.vue";
import { projectPath } from "@/shared/routes";
import {
  tabBooleanRecord,
  tabOwnerKey,
  tabString,
  useTabValue,
} from "@/shared/lib/tab-state";

const platform = usePlatformStore();
const realtime = useRealtimeStore();
const route = useRoute();
const searchId = useId();
const projectRef = computed(() =>
  typeof route.params.projectRef === "string"
    ? route.params.projectRef
    : undefined,
);
const project = computed(() =>
  projectRef.value ? platform.projects[projectRef.value] : undefined,
);
const owner = () =>
  tabOwnerKey(
    platform.bootstrap?.organizationRef,
    platform.bootstrap?.currentUser.ref,
  );
const context = () => projectRef.value ?? "";
const filter = useTabValue<RunFilter>(
  owner,
  context,
  "works.status",
  "ALL",
  (value) => (value === "ACTIVE" || value === "TERMINAL" ? value : "ALL"),
);
const mine = useTabValue(
  owner,
  context,
  "works.mine",
  false,
  (value) => value === true,
);
const search = useTabValue(owner, context, "works.query", "", tabString);
const expanded = useTabValue(
  owner,
  context,
  "works.expanded",
  {},
  tabBooleanRecord,
);
const debouncedQuery = ref(search.value.trim());
let timer: ReturnType<typeof setTimeout> | undefined;
watch(
  [owner, context, search],
  ([currentOwner, project, value], [previousOwner, previousProject]) => {
    clearTimeout(timer);
    if (currentOwner !== previousOwner || project !== previousProject) {
      debouncedQuery.value = value.trim();
      return;
    }
    timer = setTimeout(() => {
      debouncedQuery.value = value.trim();
    }, 350);
  },
);
onBeforeUnmount(() => clearTimeout(timer));

const {
  items,
  total,
  nextPageToken,
  loading,
  loadingMore,
  problem,
  ready,
  reload,
  loadMore,
  invalidate,
} = useLogicalWorks(
  owner,
  () => ({
    projectRef: projectRef.value,
    filter: filter.value,
    mineOnly: mine.value,
    query: debouncedQuery.value,
  }),
  () => 30,
  undefined,
  platform.runReadDenials,
  platform.recheckDeniedRun,
);
const queueHints = computed(() =>
  realtime.platformState.state === "live"
    ? logicalWorkQueueMessages(
        items.value,
        platform.realtimeRuns(projectRef.value),
      )
    : undefined,
);
const projectNames = computed(() =>
  projectRef.value
    ? undefined
    : Object.fromEntries(
        Object.values(platform.projects).map((item) => [item.ref, item.name]),
      ),
);
watch(
  [
    () => realtime.platformState.state,
    () => platform.realtimeSnapshot("RUN", projectRef.value),
    () =>
      platform
        .realtimeRuns(projectRef.value)
        .map((run) => `${run.ref}:${run.state}`)
        .sort()
        .join("|"),
  ],
  () => invalidate(),
);
function toggle(ref: string, value: boolean): void {
  expanded.value = { ...expanded.value, [ref]: value };
}
</script>

<template>
  <PageFrame
    :title="$t('runs.title')"
    :subtitle="project?.name"
    :eyebrow="project ? $t('app.project') : undefined"
  >
    <template #actions>
      <RouterLink
        v-if="projectRef && project?.nextActions.includes('CREATE_RUN')"
        class="button button--primary"
        :to="`${projectPath(projectRef)}/runs/new`"
      >
        <Plus :size="18" aria-hidden="true" />{{ $t("runs.new") }}
      </RouterLink>
    </template>
    <div class="runs-controls">
      <label class="runs-search" :for="searchId">
        <Search :size="18" aria-hidden="true" />
        <input
          :id="searchId"
          v-model="search"
          type="search"
          :name="searchId"
          :aria-label="$t('runs.search')"
          :placeholder="$t('runs.search')"
        />
      </label>
      <div
        class="segmented-control"
        role="group"
        :aria-label="$t('workboard.initiator')"
      >
        <button type="button" :aria-pressed="mine" @click="mine = true">
          {{ $t("chatNavigation.mine") }}
        </button>
        <button type="button" :aria-pressed="!mine" @click="mine = false">
          {{ $t("workboard.filters.ALL") }}
        </button>
      </div>
      <div
        class="segmented-control"
        role="group"
        :aria-label="$t('common.status')"
      >
        <button
          v-for="value in ['ALL', 'ACTIVE', 'TERMINAL'] as const"
          :key="value"
          type="button"
          :aria-pressed="filter === value"
          @click="filter = value"
        >
          {{ $t(`workboard.filters.${value}`) }}
        </button>
      </div>
      <button
        class="icon-button"
        type="button"
        :disabled="loading"
        :title="$t('common.refresh')"
        :aria-label="$t('common.refresh')"
        @click="reload"
      >
        <RefreshCw :size="18" aria-hidden="true" />
      </button>
    </div>
    <WorkboardSection
      :title="project ? $t('workboard.projectRuns') : $t('runs.title')"
      :count="total"
      :loading="loading"
      :refreshing="ready && loading"
      :ready="ready"
      :problem="problem"
      :empty="items.length === 0"
      :empty-text="
        $t(debouncedQuery ? 'workboard.noMatchingRuns' : 'workboard.noRuns')
      "
      @retry="nextPageToken ? loadMore() : reload()"
    >
      <RunsBoard
        :works="items"
        :queue-hints="queueHints"
        :expanded="expanded"
        :project-names="projectNames"
        :query="debouncedQuery"
        :next-page-token="problem ? undefined : nextPageToken"
        :context-key="
          JSON.stringify([owner(), projectRef, filter, mine, debouncedQuery])
        "
        :loading-more="loadingMore || loading"
        @expand="toggle"
        @more="loadMore"
      />
    </WorkboardSection>
  </PageFrame>
</template>

<style scoped>
.runs-controls {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-bottom: 16px;
}
.runs-search {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 1 1 360px;
  min-width: min(100%, 220px);
  max-width: 720px;
}
.runs-search input {
  width: 100%;
  min-width: 0;
}
</style>
