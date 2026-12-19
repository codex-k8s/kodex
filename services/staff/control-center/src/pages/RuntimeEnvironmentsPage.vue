<script setup lang="ts">
import RuntimeTimeoutOverview from "@/features/runtime/RuntimeTimeoutOverview.vue";
import WorkspaceCommandSummary from "@/features/runtime/WorkspaceCommandSummary.vue";
import {
  Layers3,
  Plus,
  Power,
  PowerOff,
  Search,
  ShieldCheck,
  Trash2,
  Maximize2,
  ExternalLink,
} from "@lucide/vue";
import { computed, onBeforeUnmount, onMounted, ref, useId, watch } from "vue";
import { useI18n } from "vue-i18n";
import { matchesTimeoutSnapshot } from "@/features/runtime/timeout-overview";
import { runtimeTimeoutFields } from "@/features/runtime/environment-form";
import { environmentReadinessMessage } from "@/features/runtime/environment-readiness-message";
import { useRoute, useRouter } from "vue-router";

import { useRuntimeStore } from "@/features/runtime/store";
import { usePlatformStore } from "@/features/platform/store";
import {
  compactIdentifier,
  hasEnvironmentAction,
} from "@/features/runtime/environment-capabilities";
import type { RuntimeEnvironmentSet } from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { invalidSearchResult } from "@/shared/api/search-result";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import PageFrame from "@/shared/ui/PageFrame.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import "@/shared/ui/settings-table.css";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { useCursorInfiniteScroll } from "@/shared/ui/async-entity-picker";
import MeasuredListPage from "@/shared/ui/MeasuredListPage.vue";
import {
  measuredListPages,
  useAdaptiveCursorPageSize,
} from "@/shared/ui/cursor-list";
import EntityIcon from "@/shared/ui/EntityIcon.vue";

const route = useRoute();
const router = useRouter();
const registry = ref<HTMLElement>();
const scrollRoot = ref<HTMLElement>();
const sentinel = ref<HTMLElement>();
const { t } = useI18n();
const runtime = useRuntimeStore();
const platform = usePlatformStore();
const searchId = useId();
const projectRef = computed(() => String(route.params.projectRef));
const canManage = computed(() =>
  platform.projects[projectRef.value]?.nextActions.includes("EDIT"),
);
const query = ref("");
const items = ref<RuntimeEnvironmentSet[]>([]);
const rowGroups = computed(() => measuredListPages(items.value));
const cursor = ref<string>();
const loading = ref(true);
const loadingMore = ref(false);
const expanded = ref(false);
const problem = ref<AppProblem>();
const selectedRef = ref("");
const selected = computed(() =>
  items.value.find((item) => item.ref === selectedRef.value),
);
const selectedReadiness = computed(() =>
  selected.value ? runtime.environmentReadiness[selected.value.ref] : undefined,
);
const platformLeases = [
  "imageBuildLeaseSeconds",
  "imageAdmissionLeaseSeconds",
  "imagePromotionLeaseSeconds",
  "imageReportLeaseSeconds",
] as const;
const currentReadiness = computed(() => {
  const snapshot = selectedReadiness.value;
  return selected.value && matchesTimeoutSnapshot(selected.value, snapshot)
    ? snapshot
    : undefined;
});
const selectedAgents = computed(() =>
  selected.value ? (runtime.environmentAgents[selected.value.ref] ?? []) : [],
);
const agentList = ref<HTMLElement>();
const agentSentinel = ref<HTMLElement>();
const agentPageSize = useAdaptiveCursorPageSize({
  container: agentList,
  itemSelector: ".chip-list > span:not(.cursor-sentinel)",
  itemCount: () => selectedAgents.value.length,
  estimatedViewportHeight: 240,
  estimatedItemHeight: 36,
  minimum: 6,
  maximum: 100,
});
const actionRef = ref("");
const deleteTarget = ref<RuntimeEnvironmentSet>();
let generation = 0;
let listController: AbortController | undefined;
let inspectorController: AbortController | undefined;
const visitedCursors = new Set<string>();
let debounceTimer: ReturnType<typeof setTimeout> | undefined;
const pageSize = useAdaptiveCursorPageSize({
  container: registry,
  itemSelector: ".environment-table tbody tr",
  itemCount: () => items.value.length,
  estimatedItemHeight: 64,
});

const settled = computed(
  () => !loading.value && !loadingMore.value && !problem.value,
);
const showEmpty = computed(
  () => settled.value && !items.value.length && !cursor.value,
);
const canLoadMore = computed(() => settled.value && Boolean(cursor.value));
useCursorInfiniteScroll({
  cursor: cursor,
  root: scrollRoot,
  sentinel,
  enabled: canLoadMore,
  loadMore: () => load(false),
});
useCursorInfiniteScroll({
  cursor: () =>
    selected.value && runtime.environmentAgentCursors[selected.value.ref],
  contextKey: () => selected.value?.ref ?? "",
  root: agentList,
  sentinel: agentSentinel,
  enabled: () =>
    !runtime.problems[`environment-agents:${selected.value?.ref ?? ""}`] &&
    Boolean(
      selected.value && runtime.environmentAgentCursors[selected.value.ref],
    ) &&
    !runtime.loading[`environment-agents:${selected.value?.ref ?? ""}`],
  loadMore: () =>
    selected.value &&
    runtime.loadEnvironmentAgents(
      selected.value.ref,
      false,
      inspectorController?.signal,
      agentPageSize.value,
    ),
});

async function load(reset = true): Promise<void> {
  if (!reset && (!cursor.value || loadingMore.value)) return;
  const current = ++generation;
  listController?.abort();
  const controller = new AbortController();
  listController = controller;
  const requestedCursor = reset ? undefined : cursor.value;
  if (reset) {
    visitedCursors.clear();
    selectedRef.value = "";
    loading.value = true;
    cursor.value = undefined;
  } else {
    loadingMore.value = true;
  }
  problem.value = undefined;
  try {
    const page = await runtime.searchEnvironmentPage(
      projectRef.value,
      query.value,
      requestedCursor,
      controller.signal,
      pageSize.value,
    );
    if (generation !== current || controller.signal.aborted) return;
    if (
      !Array.isArray(page.items) ||
      page.items.some((item) => item.projectRef !== projectRef.value) ||
      new Set(page.items.map((item) => item.ref)).size !== page.items.length ||
      (page.nextPageToken &&
        (page.nextPageToken === requestedCursor ||
          visitedCursors.has(page.nextPageToken))) ||
      (!reset &&
        page.items.some((item) =>
          items.value.some((existing) => existing.ref === item.ref),
        ))
    )
      throw invalidSearchResult();
    if (requestedCursor) visitedCursors.add(requestedCursor);
    if (reset) items.value = page.items;
    else {
      const merged = new Map(items.value.map((item) => [item.ref, item]));
      for (const item of page.items) merged.set(item.ref, item);
      items.value = [...merged.values()];
    }
    cursor.value = page.nextPageToken;
    if (
      !selectedRef.value ||
      !items.value.some((item) => item.ref === selectedRef.value)
    )
      selectedRef.value = "";
  } catch (error) {
    if (generation === current && !controller.signal.aborted)
      problem.value = asProblem(error);
  } finally {
    if (generation === current) {
      loading.value = false;
      loadingMore.value = false;
    }
  }
}

function applyRealtime(): boolean {
  const snapshot = platform.realtimeSnapshot(
    "RUNTIME_ENVIRONMENT",
    projectRef.value,
  );
  if (!snapshot) {
    loading.value = true;
    return true;
  }
  listController?.abort();
  generation += 1;
  const values = Object.values(runtime.environments).filter(
    (item) => item.projectRef === projectRef.value,
  );
  if (new Set(values.map((item) => item.ref)).size !== values.length)
    throw invalidSearchResult();
  visitedCursors.clear();
  items.value = values;
  cursor.value = snapshot.nextPageToken;
  loading.value = false;
  loadingMore.value = false;
  problem.value = undefined;
  if (
    selectedRef.value &&
    !items.value.some((item) => item.ref === selectedRef.value)
  )
    selectedRef.value = "";
  return true;
}

const realtimeVersion = computed(() => {
  const snapshot = platform.realtimeSnapshot(
    "RUNTIME_ENVIRONMENT",
    projectRef.value,
  );
  return JSON.stringify([
    projectRef.value,
    snapshot?.scopeKey,
    snapshot?.nextPageToken,
    Object.values(runtime.environments)
      .filter((item) => item.projectRef === projectRef.value)
      .map((item) => [item.ref, item.version]),
  ]);
});

function replaceItem(value: RuntimeEnvironmentSet): void {
  const index = items.value.findIndex((item) => item.ref === value.ref);
  if (index >= 0) items.value[index] = value;
  else items.value.push(value);
}

async function loadOperationalState(
  environmentRef: string,
  signal: AbortSignal,
): Promise<void> {
  await Promise.all([
    runtime.loadEnvironmentReadiness(environmentRef, signal),
    runtime.loadEnvironmentAgents(
      environmentRef,
      true,
      signal,
      agentPageSize.value,
    ),
  ]);
}

async function setEnabled(
  environment: RuntimeEnvironmentSet,
  enabled: boolean,
): Promise<void> {
  const action = enabled ? "ENABLE" : "DISABLE";
  if (!hasEnvironmentAction(environment, action)) return;
  actionRef.value = environment.ref;
  problem.value = undefined;
  try {
    const saved = await runtime.setEnvironmentEnabled(environment, enabled);
    replaceItem(saved);
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    actionRef.value = "";
  }
}

async function remove(environment: RuntimeEnvironmentSet): Promise<void> {
  if (!hasEnvironmentAction(environment, "DELETE")) return;
  actionRef.value = environment.ref;
  problem.value = undefined;
  try {
    const saved = await runtime.removeEnvironment(environment);
    replaceItem(saved);
    selectedRef.value = "";
    deleteTarget.value = undefined;
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    actionRef.value = "";
  }
}

watch(query, () => {
  generation += 1;
  listController?.abort();
  selectedRef.value = "";
  if (debounceTimer) clearTimeout(debounceTimer);
  if (!query.value.trim()) {
    applyRealtime();
    return;
  }
  debounceTimer = setTimeout(() => void load(), 500);
});
watch(projectRef, () => {
  if (debounceTimer) clearTimeout(debounceTimer);
  if (!query.value.trim()) applyRealtime();
  else void load();
});
watch(realtimeVersion, () => {
  if (!query.value.trim()) applyRealtime();
});
watch(
  () =>
    selected.value &&
    [
      runtime.problems[`environment-readiness:${selected.value.ref}`],
      runtime.problems[`environment-agents:${selected.value.ref}`],
    ].find((value) => value?.status === 404 && value.code === "NOT_FOUND"),
  async (missing) => {
    if (!missing || !selectedRef.value) return;
    const missingRef = selectedRef.value;
    selectedRef.value = "";
    items.value = items.value.filter((item) => item.ref !== missingRef);
    const expectedGeneration = generation + 1;
    await load();
    if (generation === expectedGeneration && !problem.value)
      problem.value = missing;
  },
  { flush: "sync" },
);
watch(
  () => selected.value?.ref,
  (value, _previous, onCleanup) => {
    const controller = new AbortController();
    inspectorController = controller;
    onCleanup(() => controller.abort());
    if (value) void loadOperationalState(value, controller.signal);
  },
  { immediate: true, flush: "sync" },
);
function dismissInspectorWithKeyboard(event: KeyboardEvent): void {
  if (event.key === "Escape" && !event.defaultPrevented) selectedRef.value = "";
}
function dismissInspector(event: PointerEvent): void {
  if (event.target instanceof Node && !registry.value?.contains(event.target))
    selectedRef.value = "";
}
function toggleInspector(environmentRef: string): void {
  selectedRef.value =
    selectedRef.value === environmentRef ? "" : environmentRef;
}
function clickRow(
  event: MouseEvent,
  environmentRef: string,
  open = false,
): void {
  if (
    event.target instanceof Element &&
    event.target.closest("a, button, input, select, textarea")
  )
    return;
  if (open) openEditor(environmentRef);
  else toggleInspector(environmentRef);
}
function openEditor(environmentRef: string): void {
  if (!canManage.value) return;
  void router.push(
    `/projects/${encodeURIComponent(projectRef.value)}/environments/${encodeURIComponent(environmentRef)}`,
  );
}
onMounted(() => {
  if (!query.value.trim()) applyRealtime();
  else void load();
  document.addEventListener("pointerdown", dismissInspector);
  document.addEventListener("keydown", dismissInspectorWithKeyboard);
});
onBeforeUnmount(() => {
  document.removeEventListener("pointerdown", dismissInspector);
  document.removeEventListener("keydown", dismissInspectorWithKeyboard);
  generation += 1;
  listController?.abort();
  inspectorController?.abort();
  if (debounceTimer) clearTimeout(debounceTimer);
});
</script>

<template>
  <PageFrame :title="$t('runtime.environmentsTitle')">
    <template #actions>
      <RouterLink
        v-if="canManage"
        class="button button--primary"
        :to="`/projects/${encodeURIComponent(projectRef)}/environments/new`"
      >
        <Plus :size="16" aria-hidden="true" />
        {{ $t("runtime.newEnvironment") }}
      </RouterLink>
    </template>
    <component
      :is="expanded ? ModalDialog : 'section'"
      :class="expanded ? undefined : 'environment-registry'"
      :title="expanded ? $t('runtime.environmentsTitle') : undefined"
      size="full"
      @close="expanded = false"
    >
      <header class="environment-toolbar">
        <label :for="searchId">
          <Search :size="16" aria-hidden="true" />
          <span class="sr-only">{{ $t("runtime.searchEnvironment") }}</span>
          <input
            :id="searchId"
            v-model="query"
            :name="searchId"
            type="search"
            :placeholder="$t('runtime.searchEnvironment')"
          />
        </label>
        <span>{{ $t("runtime.pickerShown", { count: items.length }) }}</span>
        <button
          v-if="!expanded && (items.length > 6 || cursor)"
          class="icon-button"
          :title="$t('catalog.expand')"
          :aria-label="$t('catalog.expand')"
          @click="expanded = true"
        >
          <Maximize2 :size="16" />
        </button>
      </header>
      <ProblemNotice v-if="problem" :problem="problem" @retry="load()" />
      <div
        ref="registry"
        class="environment-registry__content"
        :class="{ 'environment-registry__content--selected': selected }"
      >
        <div
          ref="scrollRoot"
          class="environment-table-wrap"
          data-settings-list="actions"
          :class="{ 'environment-table-wrap--expanded': expanded }"
          :aria-busy="loading || loadingMore"
        >
          <div v-if="loading" class="environment-state" role="status">
            {{ $t("common.loading") }}
          </div>
          <div v-else-if="showEmpty" class="environment-state">
            <Layers3 :size="28" aria-hidden="true" />
            <strong>{{ $t("runtime.environmentsEmpty") }}</strong>
          </div>
          <table v-else-if="items.length" class="environment-table">
            <thead>
              <tr>
                <th>{{ $t("common.name") }}</th>
                <th>{{ $t("runtime.revision") }}</th>
                <th>{{ $t("runtime.versionDigest") }}</th>
                <th>{{ $t("runtime.exactImage") }}</th>
                <th>{{ $t("runtime.verifiedTools") }}</th>
                <th>{{ $t("runtime.variables") }}</th>
                <th>{{ $t("runtime.secretDescriptors") }}</th>
                <th>{{ $t("common.status") }}</th>
                <th>
                  <span class="sr-only">{{ $t("common.actions") }}</span>
                </th>
              </tr>
            </thead>
            <MeasuredListPage
              v-for="group in rowGroups"
              :key="group.offset"
              :enabled="group.enabled"
              :columns="9"
            >
              <tr
                v-for="(environment, rowIndex) in group.items"
                :aria-rowindex="group.offset + rowIndex + 2"
                :key="environment.ref"
                @click="clickRow($event, environment.ref)"
                @dblclick="clickRow($event, environment.ref, true)"
                :class="{
                  'environment-table__row--selected':
                    environment.ref === selected?.ref,
                }"
              >
                <td>
                  <div class="environment-identity">
                    <EntityIcon kind="ENVIRONMENT" />
                    <button
                      class="environment-name"
                      :title="environment.name"
                      type="button"
                      @click="toggleInspector(environment.ref)"
                      @dblclick="openEditor(environment.ref)"
                    >
                      <strong>{{ environment.name }}</strong>
                      <small :title="environment.description">{{
                        environment.description
                      }}</small>
                    </button>
                  </div>
                </td>
                <td :data-label="$t('runtime.revision')">
                  rev {{ environment.currentVersion.revision }}
                </td>
                <td :data-label="$t('runtime.versionDigest')">
                  <code>{{
                    compactIdentifier(environment.currentVersion.digest)
                  }}</code>
                </td>
                <td :data-label="$t('runtime.exactImage')">
                  <code>{{
                    compactIdentifier(environment.currentVersion.image.digest)
                  }}</code>
                </td>
                <td :data-label="$t('runtime.verifiedTools')">
                  {{ environment.currentVersion.tools.length }}
                </td>
                <td :data-label="$t('runtime.variables')">
                  {{ environment.currentVersion.values.length }}
                </td>
                <td :data-label="$t('runtime.secretDescriptors')">
                  {{ environment.currentVersion.secretDescriptors.length }}
                </td>
                <td :data-label="$t('common.status')">
                  <StatusBadge :state="environment.state" />
                </td>
                <td>
                  <div class="environment-row-actions" data-row-actions>
                    <RouterLink
                      v-if="canManage"
                      class="icon-button"
                      :title="$t('runtime.openEditor')"
                      :aria-label="$t('runtime.openEditor')"
                      :to="`/projects/${encodeURIComponent(projectRef)}/environments/${encodeURIComponent(environment.ref)}`"
                    >
                      <ExternalLink :size="16" />
                    </RouterLink>
                    <button
                      v-if="hasEnvironmentAction(environment, 'DISABLE')"
                      class="icon-button"
                      type="button"
                      :disabled="actionRef === environment.ref"
                      :title="$t('common.disable')"
                      :aria-label="$t('common.disable')"
                      @click="setEnabled(environment, false)"
                    >
                      <Power :size="16" aria-hidden="true" />
                    </button>
                    <button
                      v-if="hasEnvironmentAction(environment, 'ENABLE')"
                      class="icon-button"
                      type="button"
                      :disabled="actionRef === environment.ref"
                      :title="$t('common.enable')"
                      :aria-label="$t('common.enable')"
                      @click="setEnabled(environment, true)"
                    >
                      <PowerOff :size="16" aria-hidden="true" />
                    </button>
                    <button
                      v-if="hasEnvironmentAction(environment, 'DELETE')"
                      class="icon-button icon-button--danger"
                      type="button"
                      :disabled="actionRef === environment.ref"
                      :title="$t('common.delete')"
                      :aria-label="$t('common.delete')"
                      @click="deleteTarget = environment"
                    >
                      <Trash2 :size="16" aria-hidden="true" />
                    </button>
                  </div>
                </td>
              </tr>
            </MeasuredListPage>
          </table>
          <p v-if="loadingMore" class="environment-loading" role="status">
            {{ $t("common.loading") }}
          </p>
          <div v-if="cursor" ref="sentinel" class="cursor-sentinel" />
        </div>
        <aside v-if="selected" class="environment-inspector">
          <div class="section-header">
            <div>
              <h2>{{ selected.name }}</h2>
              <p>{{ selected.description }}</p>
            </div>
            <StatusBadge :state="selected.state" />
          </div>
          <dl>
            <div>
              <dt>{{ $t("runtime.revision") }}</dt>
              <dd>rev {{ selected.currentVersion.revision }}</dd>
            </div>
            <div>
              <dt>{{ $t("runtime.versionDigest") }}</dt>
              <dd>
                <code>{{
                  compactIdentifier(selected.currentVersion.digest)
                }}</code>
              </dd>
            </div>
            <div>
              <dt>{{ $t("runtime.variables") }}</dt>
              <dd>{{ selected.currentVersion.values.length }}</dd>
            </div>
            <div>
              <dt>{{ $t("runtime.secretDescriptors") }}</dt>
              <dd>{{ selected.currentVersion.secretDescriptors.length }}</dd>
            </div>
            <div>
              <dt>{{ $t("runtime.updatedAt") }}</dt>
              <dd>{{ new Date(selected.updatedAt).toLocaleString() }}</dd>
            </div>
            <div>
              <dt>{{ $t("runtime.exactImage") }}</dt>
              <dd>
                <code>{{
                  compactIdentifier(selected.currentVersion.image.digest)
                }}</code>
              </dd>
            </div>
          </dl>
          <section>
            <h3>{{ $t("runtime.verifiedTools") }}</h3>
            <div v-if="selected.currentVersion.tools.length" class="chip-list">
              <span
                v-for="tool in selected.currentVersion.tools"
                :key="tool.command"
                :title="tool.description"
              >
                {{ tool.name }} · <code>{{ tool.command }}</code>
              </span>
            </div>
            <p v-else>{{ $t("common.empty") }}</p>
          </section>
          <section>
            <h3>{{ $t("runtime.variableNames") }}</h3>
            <div v-if="selected.currentVersion.values.length" class="chip-list">
              <span
                v-for="item in selected.currentVersion.values"
                :key="item.name"
              >
                {{ item.name }}
              </span>
            </div>
            <p v-else>{{ $t("common.empty") }}</p>
          </section>
          <section class="environment-policy-readback">
            <h3>
              <ShieldCheck :size="17" aria-hidden="true" />
              {{ $t("runtime.effectivePolicyPreview") }}
            </h3>
            <dl>
              <WorkspaceCommandSummary :version="selected.currentVersion" />
              <div>
                <dt>{{ $t("runtime.resources") }}</dt>
                <dd>
                  {{
                    selected.currentVersion.policy.resources.cpuRequestMilli
                  }}/{{
                    selected.currentVersion.policy.resources.cpuLimitMilli
                  }}m CPU ·
                  {{
                    selected.currentVersion.policy.resources.memoryRequestMib
                  }}/{{
                    selected.currentVersion.policy.resources.memoryLimitMib
                  }}
                  MiB
                </dd>
              </div>
              <div>
                <dt>{{ $t("runtime.ephemeralVolumes") }}</dt>
                <dd>{{ selected.currentVersion.policy.volumes.length }}</dd>
              </div>
              <div>
                <dt>{{ $t("runtime.networkPolicy") }}</dt>
                <dd>
                  {{ selected.currentVersion.policy.network.egress.length }} ·
                  {{ $t("runtime.denyByDefault") }}
                </dd>
              </div>
            </dl>
          </section>
          <section class="environment-policy-readback">
            <h3>{{ $t("runtime.timeouts") }}</h3>
            <RuntimeTimeoutOverview
              :key="selected.ref"
              :environment="selected"
            />
            <p>{{ $t("runtime.timeoutsHelp") }}</p>
            <dl>
              <div v-for="key in runtimeTimeoutFields" :key="key">
                <dt>{{ $t("runtime." + key) }}</dt>
                <dd
                  v-if="
                    selected.currentVersion.policy.resources[key] !== undefined
                  "
                >
                  {{ selected.currentVersion.policy.resources[key] }}
                  {{ $t("runtime.secondUnit") }} ·
                  {{ $t("runtime.environmentSource") }}
                </dd>
                <dd
                  v-else-if="
                    key === 'imagePreparationSeconds' &&
                    currentReadiness?.defaultImagePreparationSeconds
                  "
                >
                  {{ currentReadiness.defaultImagePreparationSeconds }}
                  {{ $t("runtime.secondUnit") }} ·
                  {{ $t("runtime.platformSource") }}
                </dd>
                <dd v-else>{{ $t("runtime.defaultDuration") }}</dd>
              </div>
              <template v-if="currentReadiness">
                <template v-for="key in platformLeases" :key="key">
                  <div v-if="currentReadiness[key]">
                    <dt>{{ $t("runtime." + key) }}</dt>
                    <dd>
                      {{ currentReadiness[key] }}
                      {{ $t("runtime.secondUnit") }} ·
                      {{ $t("runtime.platformSource") }}
                    </dd>
                  </div>
                </template>
              </template>
            </dl>
          </section>
          <section class="environment-lifecycle">
            <h3>{{ $t("runtime.readiness") }}</h3>
            <p
              v-if="runtime.loading[`environment-readiness:${selected.ref}`]"
              role="status"
            >
              {{ $t("common.loading") }}
            </p>
            <ProblemNotice
              v-if="runtime.problems[`environment-readiness:${selected.ref}`]"
              :problem="
                runtime.problems[`environment-readiness:${selected.ref}`]
              "
              @retry="
                runtime.loadEnvironmentReadiness(
                  selected.ref,
                  inspectorController?.signal,
                )
              "
            />
            <dl>
              <div>
                <dt>{{ $t("common.status") }}</dt>
                <dd>
                  <StatusBadge
                    v-if="selectedReadiness"
                    :state="
                      selectedReadiness?.ready ? 'READY' : 'NEEDS_ATTENTION'
                    "
                  />
                  <span v-else>{{
                    $t("runtime.readinessState.UNAVAILABLE")
                  }}</span>
                </dd>
              </div>
              <div>
                <dt>{{ $t("agents.title") }}</dt>
                <dd>{{ selectedAgents.length }}</dd>
              </div>
            </dl>
            <ul
              v-if="selectedReadiness?.blockers.length"
              class="secondary-text"
            >
              <li v-for="blocker in selectedReadiness.blockers" :key="blocker">
                {{ environmentReadinessMessage(blocker, t) }}
              </li>
            </ul>
            <div
              v-if="selectedAgents.length"
              ref="agentList"
              class="chip-list chip-list--cursor"
            >
              <span v-for="agent in selectedAgents" :key="agent.ref">
                {{ agent.name }}
              </span>
              <span
                v-if="runtime.environmentAgentCursors[selected.ref]"
                ref="agentSentinel"
                class="cursor-sentinel"
                aria-hidden="true"
              />
            </div>
            <ProblemNotice
              v-if="runtime.problems[`environment-agents:${selected.ref}`]"
              :problem="runtime.problems[`environment-agents:${selected.ref}`]"
              @retry="
                runtime.loadEnvironmentAgents(
                  selected.ref,
                  true,
                  inspectorController?.signal,
                  agentPageSize,
                )
              "
            />
          </section>
          <section>
            <h3>{{ $t("runtime.secretDescriptorNames") }}</h3>
            <div
              v-if="selected.currentVersion.secretDescriptors.length"
              class="chip-list"
            >
              <span
                v-for="item in selected.currentVersion.secretDescriptors"
                :key="item.name"
              >
                {{ item.name }}
              </span>
            </div>
            <p v-else>{{ $t("common.empty") }}</p>
          </section>
          <RouterLink
            v-if="canManage"
            class="button button--primary"
            :to="`/projects/${encodeURIComponent(projectRef)}/environments/${encodeURIComponent(selected.ref)}`"
          >
            {{ $t("runtime.openEditor") }}
          </RouterLink>
        </aside>
      </div>
    </component>
  </PageFrame>
  <ModalDialog
    v-if="deleteTarget"
    :title="`${t('common.delete')} «${deleteTarget.name}»?`"
    :busy="actionRef === deleteTarget.ref"
    size="md"
    @close="deleteTarget = undefined"
  >
    <div class="environment-delete-confirmation">
      <Trash2 :size="24" aria-hidden="true" />
      <div>
        <strong>{{ deleteTarget.name }}</strong>
        <p>{{ deleteTarget.description }}</p>
        <StatusBadge :state="deleteTarget.state" />
      </div>
    </div>
    <template #actions>
      <button
        class="button"
        type="button"
        :disabled="actionRef === deleteTarget.ref"
        @click="deleteTarget = undefined"
      >
        {{ t("common.cancel") }}
      </button>
      <button
        class="button button--danger"
        type="button"
        :disabled="actionRef === deleteTarget.ref"
        @click="remove(deleteTarget)"
      >
        <Trash2 :size="16" aria-hidden="true" />
        {{ t("common.delete") }}
      </button>
    </template>
  </ModalDialog>
</template>

<style scoped>
.environment-registry {
  padding: 0;
  overflow: hidden;
}
.environment-delete-confirmation {
  display: grid;
  grid-template-columns: 32px minmax(0, 1fr);
  align-items: start;
  gap: 12px;
}
.environment-delete-confirmation > svg {
  color: var(--danger);
}
.environment-delete-confirmation p {
  margin: 5px 0 10px;
  color: var(--text-secondary);
}
.environment-toolbar {
  display: flex;
  min-height: 58px;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 10px 14px;
  border-bottom: 1px solid var(--border);
}
.environment-toolbar label {
  display: flex;
  width: min(460px, 100%);
  align-items: center;
  gap: 8px;
}
.environment-toolbar input {
  width: 100%;
}
.environment-toolbar > span {
  color: var(--text-secondary);
}
.environment-table-wrap {
  max-height: 526px;
  overflow: auto;
}
.environment-table-wrap--expanded {
  max-height: calc(100dvh - 220px);
}
.environment-table tbody tr {
  height: 80px;
}
.environment-registry__content {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
}
.environment-registry__content--selected {
  grid-template-columns: minmax(0, 1fr) minmax(300px, 0.38fr);
}
.environment-table {
  width: 100%;
  table-layout: fixed;
  border-collapse: collapse;
}
.environment-table th,
.environment-table td {
  padding: 12px 8px;
  border-bottom: 1px solid var(--hairline);
  text-align: left;
  vertical-align: middle;
}
.environment-table th {
  position: sticky;
  z-index: 1;
  top: 0;
  background: var(--panel);
  color: var(--text-secondary);
  font-size: 0.78rem;
  font-weight: 500;
}
.environment-table th:first-child {
  width: 23%;
}
.environment-table th:last-child {
  width: 13%;
}
.environment-table small {
  max-width: 520px;
  margin-top: 3px;
  overflow: hidden;
  color: var(--text-secondary);
  text-overflow: ellipsis;
  white-space: nowrap;
}
.environment-table code,
.environment-inspector code {
  font-family: var(--font-mono);
  font-size: 0.76rem;
}
.environment-name {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  overflow-wrap: anywhere;
  width: 100%;
  gap: 3px;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--text);
  text-align: left;
  cursor: pointer;
}
.environment-identity {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: 10px;
}
.environment-identity .environment-name {
  min-width: 0;
}
.environment-row-actions {
  display: flex;
  justify-content: flex-end;
  align-items: center;
  gap: 6px;
}
.environment-table__row--selected {
  box-shadow: inset 3px 0 var(--accent);
  background: var(--accent-soft);
}
.environment-inspector {
  display: grid;
  align-content: start;
  gap: 18px;
  padding: 16px;
  border-left: 1px solid var(--border);
  background: var(--surface);
}
.environment-inspector .section-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}
.environment-inspector .section-header p {
  margin-bottom: 0;
  color: var(--text-secondary);
}
.environment-inspector dl {
  margin: 0;
}
.environment-lifecycle h3 {
  margin-bottom: 8px;
}
.environment-lifecycle dl > div {
  align-items: center;
}
.environment-inspector dl > div {
  display: grid;
  grid-template-columns: minmax(100px, 0.55fr) minmax(0, 1fr);
  gap: 8px;
  padding: 9px 0;
  border-bottom: 1px solid var(--hairline);
}
.environment-inspector dt {
  color: var(--text-secondary);
}
.environment-inspector dd {
  margin: 0;
}
.chip-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.chip-list--cursor {
  max-height: 240px;
  overflow: auto;
}
.chip-list .cursor-sentinel {
  min-height: 1px;
  padding: 0;
  border: 0;
}
.chip-list span {
  padding: 4px 7px;
  border-radius: 5px;
  background: var(--panel);
  font-family: var(--font-mono);
  font-size: 0.76rem;
}
.environment-state {
  display: grid;
  min-height: 360px;
  place-items: center;
  align-content: center;
  gap: 8px;
  padding: 24px;
  text-align: center;
}
.environment-state p {
  max-width: 500px;
  color: var(--text-secondary);
}
.environment-loading {
  padding: 12px;
  text-align: center;
}
.environment-loading--hint {
  color: var(--text-secondary);
}
.environment-policy-readback {
  padding: 12px 0;
  border-top: 1px solid var(--hairline);
}
.environment-policy-readback h3 {
  display: flex;
  align-items: center;
  gap: 7px;
}
.environment-policy-readback h3 svg {
  color: var(--accent-strong);
}
.environment-policy-readback dd {
  max-width: 210px;
  overflow-wrap: anywhere;
  text-align: right;
}
@media (max-width: 780px) {
  .environment-toolbar {
    align-items: stretch;
    flex-direction: column;
  }
  .environment-registry__content {
    grid-template-columns: minmax(0, 1fr);
  }
  .environment-inspector {
    border-top: 1px solid var(--border);
    border-left: 0;
  }
}
@container settings-list (width < 1120px) {
  .environment-table-wrap .environment-table > tbody > tr {
    grid-template-columns: repeat(auto-fit, minmax(min(152px, 100%), 1fr));
  }
}
</style>
