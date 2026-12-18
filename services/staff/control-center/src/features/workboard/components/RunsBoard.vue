<script setup lang="ts">
import { ArrowRight, ChevronDown, ChevronRight } from "@lucide/vue";
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import type { LogicalWork } from "@/shared/api/generated/openapi/types.gen";
import MeasuredListPage from "@/shared/ui/MeasuredListPage.vue";
import { measuredListPages } from "@/shared/ui/cursor-list";
import ScrollLoader from "@/shared/ui/ScrollLoader.vue";
import EntityIcon from "@/shared/ui/EntityIcon.vue";
import ChatAvatar from "@/shared/ui/ChatAvatar.vue";
import { usePlatformStore } from "@/features/platform/store";
import {
  useChatSessionLabel,
  sessionNumber,
} from "@/shared/lib/chat-session-label";
import { useServerMessage } from "@/shared/ui/server-message";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { logicalWorkPath } from "../logical-works";

const props = defineProps<{
  works: readonly LogicalWork[];
  queueHints?: ReadonlyMap<string, string>;
  expanded: Readonly<Record<string, boolean>>;
  projectNames?: Readonly<Record<string, string>>;
  query?: string;
  nextPageToken?: string;
  contextKey?: string;
  loadingMore?: boolean;
}>();
const emit = defineEmits<{ more: []; expand: [ref: string, value: boolean] }>();
const { locale, t } = useI18n();
const platform = usePlatformStore();
const message = useServerMessage();
const sessionLabel = useChatSessionLabel();
function agentImage(ref?: string) {
  const agent = ref ? platform.agents[ref] : undefined;
  return agent?.avatar?.contentPath ?? agent?.avatarUrl;
}
function targetAvatar(target: LogicalWork["target"]) {
  return {
    kind:
      target.type === "WORKFLOW"
        ? ("workflow" as const)
        : target.type === "AGENT"
          ? ("agent" as const)
          : ("kodex" as const),
    entityRef: target.ref,
    name: target.displayName,
    imageUrl:
      target.type === "WORKFLOW"
        ? platform.workflows[target.ref]?.iconContentPath
        : agentImage(target.ref),
  };
}
const pages = computed(() => measuredListPages(props.works));
const formatter = computed(
  () =>
    new Intl.DateTimeFormat(locale.value, {
      dateStyle: "medium",
      timeStyle: "short",
    }),
);
function isExpanded(work: LogicalWork): boolean {
  return props.expanded[work.rootRunRef] ?? Boolean(props.query?.trim());
}
function formattedDate(value: string): string {
  const date = new Date(value);
  return Number.isNaN(date.getTime())
    ? t("common.noData")
    : formatter.value.format(date);
}
</script>

<template>
  <div class="runs-board" tabindex="0" :aria-label="t('runs.title')">
    <table class="runs-board__table">
      <thead>
        <tr>
          <th scope="col">{{ t("common.name") }}</th>
          <th scope="col">{{ t("common.target") }}</th>
          <th scope="col">{{ t("workboard.initiator") }}</th>
          <th scope="col">{{ t("common.status") }}</th>
          <th scope="col">{{ t("chatNavigation.lastUsed") }}</th>
          <th scope="col">
            <span class="sr-only">{{ t("common.actions") }}</span>
          </th>
        </tr>
      </thead>
      <MeasuredListPage
        v-for="page in pages"
        :key="page.offset"
        :enabled="page.enabled"
        :columns="6"
      >
        <template v-for="work in page.items" :key="work.rootRunRef">
          <tr class="run-table__row">
            <th scope="row">
              <div class="runs-board__identity">
                <button
                  v-if="work.sessions.length"
                  class="icon-button runs-board__toggle"
                  type="button"
                  :aria-expanded="isExpanded(work)"
                  :aria-label="
                    t(
                      isExpanded(work)
                        ? 'chatNavigation.collapse'
                        : 'chatNavigation.expand',
                      { name: work.title },
                    )
                  "
                  @click="emit('expand', work.rootRunRef, !isExpanded(work))"
                >
                  <ChevronDown
                    v-if="isExpanded(work)"
                    :size="17"
                    aria-hidden="true"
                  />
                  <ChevronRight v-else :size="17" aria-hidden="true" />
                </button>
                <span v-else class="runs-board__toggle" aria-hidden="true" />
                <ChatAvatar v-bind="targetAvatar(work.target)" />
                <div class="runs-board__text">
                  <RouterLink :to="logicalWorkPath(work)" :title="work.title">{{
                    work.title
                  }}</RouterLink>
                  <small
                    v-if="work.projectRef && projectNames?.[work.projectRef]"
                    >{{ projectNames[work.projectRef] }}</small
                  >
                  <small
                    class="runs-board__queue"
                    v-if="queueHints?.has(work.rootRunRef)"
                  >
                    {{ message(queueHints.get(work.rootRunRef) ?? "") }}
                  </small>
                </div>
              </div>
            </th>
            <td>
              <div
                class="runs-board__target"
                :title="work.target.displayName"
                tabindex="0"
              >
                <EntityIcon
                  :kind="work.target.type === 'WORKFLOW' ? 'WORKFLOW' : 'AGENT'"
                  :size="14"
                />
                <span>{{ work.target.displayName }}</span>
              </div>
            </td>
            <td>
              <div class="runs-board__text">
                <span :title="work.initiatorName">{{
                  work.initiatorName
                }}</span>
                <small>{{ t(`runs.source.${work.source}`) }}</small>
              </div>
            </td>
            <td><StatusBadge :state="work.state" /></td>
            <td>
              <time :datetime="work.lastUsedAt">{{
                formattedDate(work.lastUsedAt)
              }}</time>
            </td>
            <td>
              <RouterLink
                :to="logicalWorkPath(work, undefined, true)"
                class="button button--ghost runs-board__action"
                :aria-label="
                  t('chatNavigation.openWorkChat', { name: work.title })
                "
                :title="t('chatNavigation.openWorkChat', { name: work.title })"
                ><ArrowRight :size="17" aria-hidden="true"
              /></RouterLink>
            </td>
          </tr>
          <template v-if="isExpanded(work)">
            <tr
              v-for="child in work.sessions"
              :key="child.sessionRef"
              class="run-table__row run-table__row--session"
            >
              <th scope="row" class="runs-board__child">
                <div class="runs-board__identity">
                  <ChatAvatar
                    kind="agent"
                    :entity-ref="child.agentRef"
                    :name="child.title"
                    :image-url="agentImage(child.agentRef)"
                  />
                  <div class="runs-board__text">
                    <RouterLink
                      :to="logicalWorkPath(work, child.sessionRef)"
                      :title="sessionLabel(child, work.sessions)"
                      :aria-label="sessionLabel(child, work.sessions)"
                      >{{ child.title }}</RouterLink
                    >
                    <small v-if="sessionNumber(child, work.sessions)">{{
                      t("chatNavigation.sessionNumber", {
                        index: sessionNumber(child, work.sessions),
                      })
                    }}</small>
                  </div>
                </div>
              </th>
              <td colspan="2" />
              <td><StatusBadge :state="child.state" /></td>
              <td>
                <time :datetime="child.lastUsedAt">{{
                  formattedDate(child.lastUsedAt)
                }}</time>
              </td>
              <td>
                <RouterLink
                  :to="logicalWorkPath(work, child.sessionRef)"
                  class="button button--ghost runs-board__action"
                  :aria-label="`${t('common.open')}: ${sessionLabel(child, work.sessions)}`"
                  :title="t('common.open')"
                  ><ArrowRight :size="17" aria-hidden="true"
                /></RouterLink>
              </td>
            </tr>
          </template>
        </template>
      </MeasuredListPage>
    </table>
    <ScrollLoader
      :cursor="nextPageToken"
      :busy="loadingMore"
      :context-key="contextKey"
      @load="emit('more')"
    />
  </div>
</template>

<style scoped>
.runs-board {
  position: relative;
  container-type: inline-size;
  --chat-avatar-size: 32px;
  min-width: 0;
}
.runs-board__table {
  width: 100%;
  border-collapse: collapse;
  table-layout: fixed;
  text-align: left;
}
.runs-board__table thead th:nth-child(2) {
  width: 23%;
}
.runs-board__table thead th:nth-child(3) {
  width: 16%;
}
.runs-board__table thead th:nth-child(4) {
  width: 145px;
}
.runs-board__table thead th:nth-child(5) {
  width: 165px;
}
.runs-board__table thead th:nth-child(6) {
  width: 56px;
}
.run-table__row:hover,
.run-table__row:focus-within {
  background: var(--panel);
}
.runs-board__table thead {
  background: var(--hairline);
}
.runs-board__table th,
.runs-board__table td {
  padding: 8px 12px;
  border-bottom: 1px solid var(--hairline);
}
.runs-board__table thead th {
  font-size: 0.78rem;
  color: var(--muted);
}
.runs-board__table td {
  font-size: 0.85rem;
}
.runs-board__table time {
  font-variant-numeric: tabular-nums;
  color: var(--muted);
}
.runs-board__identity,
.runs-board__target {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.runs-board__identity a,
.runs-board__target > span:last-child,
.runs-board__text > span,
.runs-board__text small {
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  overflow: hidden;
  overflow-wrap: anywhere;
  min-width: 0;
  line-height: 1.35;
}
.runs-board__identity a:focus-visible,
.runs-board__target:focus-visible > span:last-child {
  -webkit-line-clamp: unset;
}
.runs-board__identity a:hover,
.runs-board__identity a:focus-visible {
  color: var(--accent-strong);
  text-decoration: underline;
}
.runs-board__identity a {
  color: inherit;
  text-decoration: none;
  font-size: 0.9rem;
}
.runs-board__toggle {
  flex: 0 0 30px;
  width: 30px;
  height: 30px;
}
.runs-board__text {
  display: grid;
  gap: 2px;
  min-width: 0;
  flex: 1;
}
.runs-board__text small {
  color: var(--muted);
}
.runs-board__text small.runs-board__queue {
  display: block;
  overflow: visible;
  font-weight: normal;
}
.runs-board__target {
  padding: 4px 7px;
  border-radius: 7px;
  border: 1px solid var(--border);
  width: fit-content;
  max-width: 100%;
  gap: 6px;
}
.runs-board__target :deep(.entity-icon) {
  flex: none;
  border: none;
  background: none;
  width: 25px;
  height: 25px;
}
.runs-board__child .runs-board__identity {
  position: relative;
  margin-inline-start: 15px;
  padding-inline-start: 22px;
  --chat-avatar-size: 28px;
}
.runs-board__child .runs-board__identity::before {
  content: "";
  position: absolute;
  inset-inline-start: 0;
  top: -20px;
  bottom: 50%;
  width: 15px;
  border-inline-start: 1px solid var(--border-strong);
  border-block-end: 1px solid var(--border-strong);
  border-end-start-radius: 6px;
}
.run-table__row--session:has(+ .run-table__row--session)
  .runs-board__identity::after {
  content: "";
  position: absolute;
  inset-inline-start: 0;
  top: 50%;
  bottom: -22px;
  border-inline-start: 1px solid var(--border-strong);
}
.runs-board__child a {
  font-weight: 500;
}
.runs-board__action {
  min-width: 32px;
}
.runs-board__action {
  padding: 4px;
  min-height: 32px;
}
@container (max-width: 990px) {
  .runs-board__table,
  .runs-board__table tbody {
    display: block;
  }
  .runs-board__table thead {
    position: absolute;
    clip-path: inset(50%);
    width: 1px;
    height: 1px;
    overflow: hidden;
  }
  .run-table__row {
    display: grid;
    grid-template-columns:
      minmax(0, 1.35fr) minmax(0, 1fr) minmax(120px, auto)
      38px;
    align-items: center;
    gap: 5px 12px;
    padding: 10px 12px;
    border-bottom: 1px solid var(--hairline);
    grid-template-areas: "name target state open" "name author time open";
  }
  .runs-board__table tbody :is(th, td) {
    border: 0;
    min-width: 0;
    padding: 0;
  }
  .run-table__row > th {
    grid-area: name;
  }
  .run-table__row > td:nth-of-type(1) {
    grid-area: target;
  }
  .run-table__row > td:nth-of-type(2) {
    grid-area: author;
  }
  .run-table__row > td:nth-last-child(3) {
    grid-area: state;
  }
  .run-table__row > td:nth-last-child(2) {
    grid-area: time;
    font-size: 0.76rem;
  }
  .run-table__row > td:last-child {
    grid-area: open;
  }
  .run-table__row--session {
    grid-template-areas: "name name state open" "name name time open";
  }
  .run-table__row--session > td[colspan] {
    display: none;
  }
  .runs-board__target {
    padding: 0;
    border: none;
  }
  .runs-board__text small,
  .run-table__row > td:nth-of-type(2) {
    font-size: 0.77rem;
    color: var(--muted);
  }
}
@container (max-width: 730px) {
  .run-table__row {
    grid-template-columns: minmax(0, 1fr) minmax(114px, auto) 32px;
    grid-template-areas: "name state open" "target time open" "author author open";
  }
  .run-table__row--session {
    grid-template-areas: "name state open" "name time open";
  }
  .run-table__row:not(.run-table__row--session) > td:nth-of-type(-n + 2) {
    margin-inline-start: 38px;
  }
  .run-table__row > td:nth-of-type(2) .runs-board__text {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .runs-board__target :deep(.entity-icon) {
    width: 18px;
    height: 18px;
  }
  .runs-board__target {
    color: var(--muted);
    font-size: 0.8rem;
  }
}
@container (max-width: 500px) {
  .run-table__row {
    grid-template-columns: minmax(0, 1fr) auto 32px;
    gap: 6px;
    grid-template-areas: "name name open" "target target target" "author author author" "state time time";
  }
  .run-table__row--session:has(+ .run-table__row--session)
    .runs-board__identity::after {
    bottom: -55px;
  }
  .run-table__row--session {
    grid-template-areas: "name name open" "state time time";
  }
  .run-table__row > td:nth-last-child(3) {
    margin-inline-start: 38px;
  }
  .runs-board__action {
    min-width: 32px;
    min-height: 36px;
  }
  .runs-board__toggle {
    min-width: 30px;
  }
}
</style>
