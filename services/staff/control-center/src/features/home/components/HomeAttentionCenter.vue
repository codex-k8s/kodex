<script setup lang="ts">
import { useServerMessage } from "@/shared/ui/server-message";
import {
  AlertTriangle,
  CalendarClock,
  Check,
  KeyRound,
  ShieldQuestion,
} from "@lucide/vue";
import { computed, nextTick, ref, useId, watch } from "vue";
import { useI18n } from "vue-i18n";

import {
  gateAttentionId,
  homeAttentionStoragePrefix,
  providerAttentionId,
  runAttentionId,
  useHomeAttentionReadState,
  type HomeAttentionScope,
} from "@/features/home/attention-read";
import type {
  OwnerGate,
  Project,
  ProviderAccount,
  Run,
} from "@/shared/api/generated/openapi/types.gen";
import type { AppProblem } from "@/shared/api/problem";
import { runPath } from "@/shared/routes";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import { useWorkflowRecoveryText } from "@/features/workboard/use-workflow-recovery";
import SafeSummary from "@/shared/ui/SafeSummary.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { runListSummary } from "@/shared/ui/run-summary";
import { useCursorInfiniteScroll } from "@/shared/ui/async-entity-picker";
import { useAdaptiveCursorPageSize } from "@/shared/ui/cursor-list";

const props = defineProps<{
  readScope?: HomeAttentionScope;
  gates: OwnerGate[];
  gatesCount?: number;
  failedRuns: Run[];
  providerAccounts: ProviderAccount[];
  providerNextPageToken?: string;
  failedRunsCount?: number;
  projects: Project[];
  gatesReady: boolean;
  runsReady: boolean;
  providerReady: boolean;
  gatesLoading?: boolean;
  runsLoading?: boolean;
  providerLoading?: boolean;
  providerLoadingMore?: boolean;
  gatesProblem?: AppProblem;
  runsProblem?: AppProblem;
  providerProblem?: AppProblem;
  providerMoreProblem?: AppProblem;
  connectionProblem?: AppProblem;
  refreshing?: boolean;
}>();
const emit = defineEmits<{
  retryGates: [];
  retryRuns: [];
  retryProviders: [];
  moreProviders: [pageSize: number];
  retryMoreProviders: [pageSize: number];
  retryConnection: [];
}>();
const { locale, t } = useI18n();
const { isRead, markRead } = useHomeAttentionReadState(() => props.readScope);
const tabs = [
  { id: "unread", label: "home.attentionUnread" },
  { id: "read", label: "home.attentionRead" },
] as const;
type AttentionTab = (typeof tabs)[number]["id"];
const selectedTab = ref<AttentionTab>("unread");
const tabList = ref<HTMLElement>();
const tabsId = `home-attention-${useId()}`;
const readSaveFailed = ref(false);

function separateByReadStatus<T>(items: T[], id: (item: T) => string) {
  const grouped: Record<AttentionTab, T[]> = { unread: [], read: [] };
  for (const item of items)
    grouped[isRead(id(item)) ? "read" : "unread"].push(item);
  return grouped;
}

const groupedGates = computed(() =>
  separateByReadStatus(props.gates, gateAttentionId),
);
const groupedRuns = computed(() =>
  separateByReadStatus(props.failedRuns, runAttentionId),
);
const groupedProviders = computed(() =>
  separateByReadStatus(props.providerAccounts, providerAttentionId),
);
const tabGates = computed(() => groupedGates.value[selectedTab.value]);
const tabRuns = computed(() => groupedRuns.value[selectedTab.value]);
const tabProviders = computed(() => groupedProviders.value[selectedTab.value]);
const unreadCount = computed(
  () =>
    groupedGates.value.unread.length +
    groupedRuns.value.unread.length +
    groupedProviders.value.unread.length,
);
const tabTotal = computed(
  () =>
    tabGates.value.length + tabRuns.value.length + tabProviders.value.length,
);

const total = computed(
  () =>
    props.gates.length +
    props.failedRuns.length +
    props.providerAccounts.length,
);
const ready = computed(
  () => props.gatesReady && props.runsReady && props.providerReady,
);
const initialLoading = computed(
  () =>
    total.value === 0 &&
    !props.connectionProblem &&
    ((props.gatesLoading && !props.gatesReady) ||
      (props.runsLoading && !props.runsReady) ||
      (props.providerLoading && !props.providerReady)),
);
const projectNames = computed(
  () => new Map(props.projects.map((project) => [project.ref, project.name])),
);

function projectName(projectRef: string | undefined): string {
  if (!projectRef) return t("assistant.settings.systemScope");
  return projectNames.value.get(projectRef) ?? t("common.unavailable");
}

function formatDate(value?: string): string {
  if (!value) return "";
  return new Intl.DateTimeFormat(locale.value, {
    dateStyle: "medium",
    timeStyle: "short",
  }).format(new Date(value));
}
const serverMessage = useServerMessage();
const providerRoot = ref<HTMLElement>();
const providerSentinel = ref<HTMLElement>();
const visibleLimit = ref(5);
const visibleGates = computed(() =>
  tabGates.value.slice(0, visibleLimit.value),
);
const visibleFailedRuns = computed(() =>
  tabRuns.value.slice(
    0,
    Math.max(0, visibleLimit.value - tabGates.value.length),
  ),
);
const visibleProviderAccounts = computed(() =>
  tabProviders.value.slice(
    0,
    Math.max(
      0,
      visibleLimit.value - tabGates.value.length - tabRuns.value.length,
    ),
  ),
);
watch(selectedTab, () => {
  visibleLimit.value = 5;
  if (providerRoot.value) providerRoot.value.scrollTop = 0;
});
watch(
  () => homeAttentionStoragePrefix(props.readScope),
  () => {
    readSaveFailed.value = false;
    selectedTab.value = "unread";
    visibleLimit.value = 5;
  },
);

function focusTab(tab: AttentionTab): void {
  tabList.value
    ?.querySelector<HTMLButtonElement>(`[data-tab="${tab}"]`)
    ?.focus();
}

function handleTabKey(event: KeyboardEvent): void {
  if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) return;
  event.preventDefault();
  const next =
    event.key === "Home" ||
    (event.key !== "End" && selectedTab.value === "read")
      ? "unread"
      : "read";
  selectedTab.value = next;
  focusTab(next);
}

async function markNotificationRead(
  id: string,
  event: MouseEvent,
): Promise<void> {
  const button = event.currentTarget;
  const buttons = Array.from(
    providerRoot.value?.querySelectorAll<HTMLButtonElement>(
      ".home-attention__mark",
    ) ?? [],
  );
  const activeIndex =
    document.activeElement === button && button instanceof HTMLButtonElement
      ? buttons.indexOf(button)
      : -1;
  readSaveFailed.value = !markRead(id);
  if (readSaveFailed.value || activeIndex < 0) return;
  await nextTick();
  const remaining = providerRoot.value?.querySelectorAll<HTMLButtonElement>(
    ".home-attention__mark",
  );
  const next = remaining?.[activeIndex] ?? remaining?.[activeIndex - 1];
  if (next) next.focus();
  else focusTab(selectedTab.value);
}
const providerPageSize = useAdaptiveCursorPageSize({
  container: providerRoot,
  itemSelector: ".home-attention__provider-item",
  itemCount: () => tabProviders.value.length,
  estimatedViewportHeight: 420,
  estimatedItemHeight: 84,
  minimum: 5,
  maximum: 50,
});
useCursorInfiniteScroll({
  cursor: () =>
    visibleLimit.value < tabTotal.value
      ? "limit-" + String(visibleLimit.value)
      : props.providerNextPageToken,
  contextKey: selectedTab,
  root: providerRoot,
  sentinel: providerSentinel,
  enabled: () =>
    (visibleLimit.value < tabTotal.value ||
      Boolean(props.providerNextPageToken)) &&
    !props.providerLoadingMore &&
    !props.providerMoreProblem,
  loadMore: () => {
    if (visibleLimit.value < tabTotal.value) visibleLimit.value += 5;
    else emit("moreProviders", providerPageSize.value);
  },
  rootMargin: "0px 0px 40px",
});
const recoveryText = useWorkflowRecoveryText();
</script>

<template>
  <section class="home-attention panel" aria-labelledby="home-attention-title">
    <header class="home-attention__header">
      <div class="home-attention__heading">
        <h2 id="home-attention-title">
          {{ $t("workboard.attention") }}
          <span
            v-if="ready || total > 0"
            class="home-attention__count"
            aria-live="polite"
            aria-atomic="true"
            >{{ unreadCount }}</span
          >
        </h2>
      </div>
      <span
        v-if="refreshing && (ready || total > 0)"
        class="home-attention__refresh"
        role="status"
      >
        <span aria-hidden="true" />{{ $t("workboard.refreshing") }}
      </span>
      <RouterLink
        v-if="gates.length"
        to="/decisions"
        class="home-attention__all"
      >
        {{ $t("home.allDecisions") }}
      </RouterLink>
    </header>

    <div
      ref="tabList"
      class="home-attention__tabs"
      role="tablist"
      :aria-label="$t('home.attentionTabs')"
      @keydown="handleTabKey"
    >
      <button
        v-for="tab in tabs"
        :id="`${tabsId}-${tab.id}`"
        :key="tab.id"
        :data-tab="tab.id"
        type="button"
        role="tab"
        :aria-selected="selectedTab === tab.id"
        :aria-controls="`${tabsId}-panel`"
        :tabindex="selectedTab === tab.id ? 0 : -1"
        @click="selectedTab = tab.id"
      >
        {{ $t(tab.label) }}
      </button>
    </div>

    <div
      v-if="initialLoading"
      :id="`${tabsId}-panel`"
      role="tabpanel"
      :aria-labelledby="`${tabsId}-${selectedTab}`"
    >
      <div
        class="home-attention__skeleton"
        role="status"
        :aria-label="$t('common.loading')"
      >
        <span /><span /><span />
      </div>
    </div>
    <div
      v-else
      :id="`${tabsId}-panel`"
      ref="providerRoot"
      class="home-attention__body"
      role="tabpanel"
      :aria-labelledby="`${tabsId}-${selectedTab}`"
      tabindex="0"
      :class="{
        'home-attention__body--single':
          !(gatesCount ?? gates.length) ||
          !(failedRunsCount ?? failedRuns.length),
      }"
    >
      <p
        v-if="readSaveFailed"
        class="home-attention__read-problem"
        role="alert"
      >
        {{ $t("home.attentionReadSaveFailed") }}
      </p>
      <ProblemNotice
        v-if="connectionProblem"
        :problem="connectionProblem"
        @retry="emit('retryConnection')"
      />
      <ProblemNotice
        v-if="gatesProblem"
        :problem="gatesProblem"
        @retry="emit('retryGates')"
      />
      <ProblemNotice
        v-if="runsProblem"
        :problem="runsProblem"
        @retry="emit('retryRuns')"
      />
      <ProblemNotice
        v-if="providerProblem"
        :problem="providerProblem"
        @retry="emit('retryProviders')"
      />

      <slot name="gates">
        <div v-if="visibleGates.length" class="home-attention__group">
          <div class="home-attention__group-head">
            <ShieldQuestion :size="18" aria-hidden="true" />
            <h3>{{ $t("home.pending") }}</h3>
            <span v-if="gatesCount !== undefined">{{ gatesCount }}</span>
            <RouterLink to="/decisions">{{ $t("common.all") }}</RouterLink>
          </div>
          <div
            v-for="gate in visibleGates"
            :key="gateAttentionId(gate)"
            class="home-attention__row"
          >
            <RouterLink
              :to="{
                path: runPath(gate.runRef, gate.projectRef),
                query: { nodeRef: gate.nodeRef },
              }"
              class="home-attention__item"
            >
              <span class="home-attention__lead home-attention__lead--gate">
                <ShieldQuestion :size="17" aria-hidden="true" />
              </span>
              <div class="home-attention__copy">
                <h4>{{ serverMessage(gate.title) }}</h4>
                <SafeSummary
                  :content="recoveryText(gate) ?? gate.contextSummary"
                />
                <p>
                  <span>{{
                    gate.scopeKind === "ORGANIZATION"
                      ? $t("decisions.organizationScope")
                      : projectName(gate.projectRef)
                  }}</span>
                  <span
                    >{{ $t("workboard.initiator") }}:
                    {{ gate.requestedBy.displayName }}</span
                  >
                </p>
              </div>
              <div class="home-attention__aside">
                <StatusBadge :state="gate.state" tone="warning" />
                <time v-if="gate.expiresAt" :datetime="gate.expiresAt">
                  <CalendarClock :size="13" aria-hidden="true" />{{
                    formatDate(gate.expiresAt)
                  }}
                </time>
              </div>
              <span class="home-attention__action">{{
                $t("home.reviewDecision")
              }}</span>
            </RouterLink>
            <button
              v-if="readScope && selectedTab === 'unread'"
              class="icon-button home-attention__mark"
              type="button"
              :aria-label="$t('home.attentionMarkRead')"
              :title="$t('home.attentionMarkRead')"
              @click="markNotificationRead(gateAttentionId(gate), $event)"
            >
              <Check :size="17" aria-hidden="true" />
            </button>
          </div>
        </div>
      </slot>
      <slot name="failed">
        <div v-if="visibleFailedRuns.length" class="home-attention__group">
          <div
            class="home-attention__group-head home-attention__group-head--danger"
          >
            <AlertTriangle :size="18" aria-hidden="true" />
            <h3>{{ $t("runs.title") }} · {{ $t("workboard.attention") }}</h3>
            <RouterLink to="/runs">{{ $t("common.all") }}</RouterLink>
          </div>
          <div
            v-for="run in visibleFailedRuns"
            :key="runAttentionId(run)"
            class="home-attention__row"
          >
            <RouterLink
              :to="runPath(run.ref, run.projectRef)"
              class="home-attention__item"
            >
              <span class="home-attention__lead home-attention__lead--failure">
                <AlertTriangle :size="17" aria-hidden="true" />
              </span>
              <div class="home-attention__copy">
                <h4>{{ run.title }}</h4>
                <SafeSummary
                  :content="runListSummary(run)"
                  :fallback="run.activitySummary"
                />
                <p>
                  <span>{{ projectName(run.projectRef) }}</span>
                  <span>{{ run.target.displayName }}</span>
                </p>
              </div>
              <div class="home-attention__aside">
                <StatusBadge :state="run.state" tone="danger" />
                <time :datetime="run.finishedAt ?? run.createdAt">
                  {{ formatDate(run.finishedAt ?? run.createdAt) }}
                </time>
              </div>
              <span class="home-attention__action">{{
                $t("home.openRun")
              }}</span>
            </RouterLink>
            <button
              v-if="readScope && selectedTab === 'unread'"
              class="icon-button home-attention__mark"
              type="button"
              :aria-label="$t('home.attentionMarkRead')"
              :title="$t('home.attentionMarkRead')"
              @click="markNotificationRead(runAttentionId(run), $event)"
            >
              <Check :size="17" aria-hidden="true" />
            </button>
          </div>
        </div>
      </slot>
      <div
        v-if="visibleProviderAccounts.length"
        class="home-attention__group home-attention__provider-group"
      >
        <div
          v-for="account in visibleProviderAccounts"
          :key="providerAttentionId(account)"
          class="home-attention__row"
        >
          <RouterLink
            to="/administration/providers"
            class="home-attention__item home-attention__provider-item"
          >
            <span class="home-attention__lead home-attention__lead--gate">
              <KeyRound :size="17" aria-hidden="true" />
            </span>
            <div class="home-attention__copy">
              <h4>{{ $t("home.providerAuthorizationLost") }}</h4>
              <p>{{ account.name }}</p>
            </div>
            <div class="home-attention__aside">
              <StatusBadge :state="account.state" tone="warning" />
            </div>
            <span class="home-attention__action">{{
              $t("home.renewAuthorization")
            }}</span>
          </RouterLink>
          <button
            v-if="readScope && selectedTab === 'unread'"
            class="icon-button home-attention__mark"
            type="button"
            :aria-label="$t('home.attentionMarkRead')"
            :title="$t('home.attentionMarkRead')"
            @click="markNotificationRead(providerAttentionId(account), $event)"
          >
            <Check :size="17" aria-hidden="true" />
          </button>
        </div>
      </div>
      <div
        v-if="
          visibleLimit < tabTotal ||
          providerNextPageToken ||
          providerLoadingMore ||
          providerMoreProblem
        "
        ref="providerSentinel"
        class="home-attention__provider-sentinel"
        role="status"
      >
        <span v-if="providerLoadingMore">{{ $t("common.loading") }}</span>
        <button
          v-else-if="providerMoreProblem"
          class="button"
          type="button"
          @click="emit('retryMoreProviders', providerPageSize)"
        >
          {{ $t("common.retry") }}
        </button>
      </div>
      <p
        v-if="
          !$slots.gates &&
          ready &&
          !gatesProblem &&
          !runsProblem &&
          !providerProblem &&
          !connectionProblem &&
          !providerNextPageToken &&
          !providerLoadingMore &&
          !providerMoreProblem &&
          tabTotal === 0
        "
        class="home-attention__empty"
      >
        {{
          $t(
            selectedTab === "read"
              ? "home.attentionEmptyRead"
              : "workboard.noAttention",
          )
        }}
      </p>
    </div>
  </section>
</template>

<style scoped>
.home-attention {
  margin-top: 16px;
  overflow: hidden;
  padding: 0;
}
.home-attention__header,
.home-attention__heading,
.home-attention__refresh,
.home-attention__group-head,
.home-attention__aside time {
  display: flex;
  align-items: center;
}
.home-attention__header {
  justify-content: space-between;
  gap: 12px;
  min-height: 54px;
  padding: 12px 16px;
  border-bottom: 1px solid var(--hairline);
}
.home-attention__heading,
.home-attention__refresh,
.home-attention__group-head,
.home-attention__aside time {
  gap: 8px;
}
.home-attention__heading h2,
.home-attention__group-head h3,
.home-attention__item h4,
.home-attention__item p {
  margin: 0;
}
.home-attention__heading h2 {
  font-size: 0.98rem;
  display: flex;
  align-items: center;
  gap: 8px;
}
.home-attention__all {
  margin-left: auto;
  color: var(--accent-strong);
  font-size: 0.8rem;
}
.home-attention__tabs {
  display: flex;
  gap: 4px;
  padding: 4px 12px 0;
  border-bottom: 1px solid var(--hairline);
}
.home-attention__tabs button {
  min-height: 38px;
  padding: 4px 12px;
  border: 0;
  border-bottom: 2px solid transparent;
  background: transparent;
  color: var(--muted);
  cursor: pointer;
}
.home-attention__tabs button[aria-selected="true"] {
  border-bottom-color: var(--accent-strong);
  color: var(--text);
  font-weight: 600;
}
.home-attention__read-problem {
  margin: 10px 16px;
  color: var(--danger);
}
.home-attention__provider-group {
  min-width: 0;
}
.home-attention__provider-sentinel {
  display: flex;
  min-height: 1px;
  align-items: center;
  justify-content: center;
  padding: 0;
}
.home-attention__count,
.home-attention__group-head > span {
  min-width: 24px;
  padding: 2px 7px;
  border-radius: 999px;
  color: var(--muted);
  background: var(--hairline);
  font-family: var(--font-mono);
  font-size: 0.72rem;
  text-align: center;
}
.home-attention__refresh {
  color: var(--muted);
  font-size: 0.75rem;
}
.home-attention__refresh > span {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--accent);
  animation: home-attention-pulse 1.2s ease-in-out infinite;
}
.home-attention__body {
  display: block;
  max-height: min(420px, 55vh);
  overflow-y: auto;
  overscroll-behavior: contain;
  scrollbar-gutter: stable;
}
.home-attention__body > :deep(.problem-notice) {
  margin: 12px 16px 0;
}
.home-attention__group {
  min-width: 0;
}
.home-attention__group-head {
  display: none;
}
.home-attention__group-head {
  position: sticky;
  top: 0;
  z-index: 1;
  background: var(--surface);
  min-height: 44px;
  padding: 9px 16px;
  border-bottom: 1px solid var(--hairline);
  color: var(--warning);
}
.home-attention__group-head--danger {
  color: var(--danger);
}
.home-attention__group-head h3 {
  color: var(--text);
  font-size: 0.84rem;
}
.home-attention__group-head a {
  margin-left: auto;
  font-size: 0.78rem;
}
.home-attention__row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: center;
  border-bottom: 1px solid var(--hairline);
}
.home-attention__row:last-child {
  border-bottom: 0;
}
.home-attention__mark {
  margin-inline-end: 16px;
}
.home-attention__item {
  display: grid;
  grid-template-columns: 32px minmax(0, 1fr) auto auto;
  align-items: center;
  gap: 14px;
  min-height: 84px;
  padding: 10px 16px;
  color: inherit;
  text-decoration: none;
}
.home-attention__lead {
  display: grid;
  place-items: center;
  width: 32px;
  height: 32px;
  border-radius: 8px;
}
.home-attention__lead--gate {
  color: var(--warning);
  background: var(--panel);
}
.home-attention__lead--failure {
  color: var(--danger);
  background: var(--panel);
}
.home-attention__action {
  padding: 7px 10px;
  border: 1px solid var(--hairline);
  border-radius: 7px;
  font-size: 0.78rem;
  font-weight: 600;
  white-space: nowrap;
}
.home-attention__item:hover {
  background: var(--panel);
  text-decoration: none;
}
.home-attention__copy {
  min-width: 0;
}
.home-attention__copy h4 {
  margin-bottom: 4px;
  overflow-wrap: anywhere;
}
.home-attention__copy :deep(.safe-summary) {
  margin: 0 0 3px;
  color: var(--muted);
}
.home-attention__copy > p {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 12px;
  color: var(--muted);
  font-size: 0.75rem;
}
.home-attention__aside {
  display: flex;
  align-items: flex-end;
  flex-direction: column;
  justify-content: center;
  gap: 3px;
}
.home-attention__aside time {
  color: var(--muted);
  font-size: 0.72rem;
  white-space: nowrap;
}
.home-attention__empty {
  grid-column: 1 / -1;
  margin: 0;
  padding: 18px 16px;
  color: var(--muted);
  text-align: center;
}
.home-attention__skeleton {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
  padding: 16px;
}
.home-attention__skeleton span {
  height: 76px;
  border-radius: 8px;
  background: var(--hairline);
}
.home-attention__skeleton span:last-child {
  grid-column: 1 / -1;
}
@keyframes home-attention-pulse {
  50% {
    opacity: 0.35;
  }
}
@media (prefers-reduced-motion: reduce) {
  .home-attention__refresh > span {
    animation: none;
  }
}
@media (max-width: 900px) {
  .home-attention__skeleton {
    grid-template-columns: minmax(0, 1fr);
  }
  .home-attention__skeleton span:last-child {
    grid-column: auto;
  }
}
@media (max-width: 620px) {
  .home-attention__header {
    align-items: flex-start;
  }
  .home-attention__item {
    grid-template-columns: 32px minmax(0, 1fr);
  }
  .home-attention__tabs button,
  .home-attention__mark {
    min-height: 44px;
  }
  .home-attention__mark {
    min-width: 44px;
    margin-inline-end: 8px;
  }
  .home-attention__aside {
    align-items: flex-start;
    flex-direction: row;
    grid-column: 2;
  }
  .home-attention__action {
    grid-column: 2;
    justify-self: start;
  }
}
</style>
