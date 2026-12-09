<script setup lang="ts">
import { ArrowRight, ChevronDown, ChevronRight } from "@lucide/vue";
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import type { LogicalWork } from "@/shared/api/generated/openapi/types.gen";
import EntityIcon from "@/shared/ui/EntityIcon.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { logicalWorkPath } from "../logical-works";

const props = defineProps<{
  works: readonly LogicalWork[];
  expanded: Readonly<Record<string, boolean>>;
  projectNames?: Readonly<Record<string, string>>;
  query?: string;
  hasMore?: boolean;
  loadingMore?: boolean;
}>();
const emit = defineEmits<{ more: []; expand: [ref: string, value: boolean] }>();
const { locale, t } = useI18n();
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
      <tbody v-for="work in works" :key="work.rootRunRef">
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
              <EntityIcon kind="RUN" :size="16" />
              <div class="runs-board__text">
                <RouterLink :to="logicalWorkPath(work)" :title="work.title">{{
                  work.title
                }}</RouterLink>
                <small
                  v-if="work.projectRef && projectNames?.[work.projectRef]"
                  >{{ projectNames[work.projectRef] }}</small
                >
              </div>
            </div>
          </th>
          <td>
            <div class="runs-board__target" :title="work.target.displayName">
              <EntityIcon
                :kind="work.target.type === 'WORKFLOW' ? 'WORKFLOW' : 'AGENT'"
                :size="14"
              />
              <span>{{ work.target.displayName }}</span>
            </div>
          </td>
          <td>
            <div class="runs-board__text">
              <span>{{ work.initiatorName }}</span>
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
                <EntityIcon kind="AGENT" :size="14" />
                <RouterLink
                  :to="logicalWorkPath(work, child.sessionRef)"
                  :title="child.title"
                  >{{ child.title }}</RouterLink
                >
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
                :aria-label="`${t('common.open')}: ${child.title}`"
                :title="t('common.open')"
                ><ArrowRight :size="17" aria-hidden="true"
              /></RouterLink>
            </td>
          </tr>
        </template>
      </tbody>
    </table>
    <div v-if="hasMore || loadingMore" class="runs-board__pagination">
      <button
        class="button"
        type="button"
        :disabled="loadingMore"
        @click="emit('more')"
      >
        {{ loadingMore ? t("common.loading") : t("chatNavigation.loadMore") }}
      </button>
    </div>
  </div>
</template>

<style scoped>
.runs-board {
  position: relative;
  overflow-x: auto;
}
.runs-board__table {
  width: 100%;
  border-collapse: collapse;
  text-align: left;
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
  white-space: nowrap;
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
  overflow-wrap: anywhere;
}
.runs-board__identity a {
  color: inherit;
}
.runs-board__toggle {
  flex: 0 0 30px;
  width: 30px;
  height: 30px;
}
.runs-board__text {
  display: grid;
  gap: 2px;
  min-width: 110px;
}
.runs-board__text small {
  color: var(--muted);
}
.runs-board__target :deep(.entity-icon),
.runs-board__child :deep(.entity-icon) {
  width: 25px;
  height: 25px;
}
.runs-board__child .runs-board__identity {
  margin-inline-start: 39px;
  padding-inline-start: 16px;
  border-inline-start: 1px solid var(--border);
}
.runs-board__child a {
  font-weight: 500;
}
.runs-board__action {
  min-width: 32px;
}
.runs-board__pagination {
  display: flex;
  justify-content: center;
  padding: 10px;
}
</style>
