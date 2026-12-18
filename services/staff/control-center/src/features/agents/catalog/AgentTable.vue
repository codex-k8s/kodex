<script setup lang="ts">
import MeasuredListPage from "@/shared/ui/MeasuredListPage.vue";
import { measuredListPages } from "@/shared/ui/cursor-list";
import { ArrowRight } from "@lucide/vue";
import { computed } from "vue";
import { useI18n } from "vue-i18n";

import AgentAvatar from "@/features/agents/catalog/AgentAvatar.vue";
import type { AgentCatalogItem } from "@/features/agents/catalog/model";
import "@/shared/ui/settings-table.css";
import SafeSummary from "@/shared/ui/SafeSummary.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";

const props = defineProps<{ items: AgentCatalogItem[]; projectRef: string }>();
const { locale, t } = useI18n();
const formatter = computed(
  () =>
    new Intl.DateTimeFormat(locale.value, {
      dateStyle: "medium",
      timeStyle: "short",
    }),
);

function formattedDate(value: string): string {
  const date = new Date(value);
  return Number.isNaN(date.valueOf())
    ? t("common.noData")
    : formatter.value.format(date);
}
const rowGroups = computed(() => measuredListPages(props.items));
</script>

<template>
  <div class="agent-table-wrap" data-settings-list="actions">
    <table class="agent-table">
      <thead>
        <tr>
          <th>{{ t("common.name") }}</th>
          <th>{{ t("agents.role") }}</th>
          <th>{{ t("common.status") }}</th>
          <th>{{ t("agents.runtime") }}</th>
          <th>{{ t("agents.currentActivity") }}</th>
          <th>{{ t("agents.updatedAt") }}</th>
          <th>
            <span class="sr-only">{{ t("common.actions") }}</span>
          </th>
        </tr>
      </thead>
      <MeasuredListPage
        v-for="group in rowGroups"
        :key="group.offset"
        :enabled="group.enabled"
        :columns="7"
      >
        <tr
          v-for="(item, rowIndex) in group.items"
          :aria-rowindex="group.offset + rowIndex + 2"
          :key="item.ref"
        >
          <td>
            <div class="agent-table__identity">
              <AgentAvatar
                :entity-ref="item.ref"
                :source="item.avatarUrl"
                :name="item.name"
                size="compact"
              />
              <div>
                <RouterLink
                  :title="item.name"
                  :to="`/projects/${projectRef}/agents/${item.ref}`"
                >
                  {{ item.name }}
                </RouterLink>
                <span :title="item.purpose">{{ item.purpose }}</span>
              </div>
            </div>
          </td>
          <td :data-label="t('agents.role')">
            {{ item.role || t("common.noData") }}
          </td>
          <td :data-label="t('common.status')">
            <StatusBadge :state="item.state" :tone="item.statusTone" />
          </td>
          <td :data-label="t('agents.runtime')">
            <div class="agent-table__runtime">
              <strong :title="item.runtimeName">{{ item.runtimeName }}</strong>
              <span>
                {{
                  item.runtimeModel ||
                  item.runtimeProvider ||
                  t("common.noData")
                }}
                <template v-if="!item.runtimeReady">
                  · {{ t("states.UNAVAILABLE") }}
                </template>
              </span>
            </div>
          </td>
          <td :data-label="t('agents.currentActivity')">
            <SafeSummary
              :content="item.currentActivity"
              :fallback="t(`states.${item.state}`)"
            />
          </td>
          <td :data-label="t('agents.updatedAt')">
            <time :datetime="item.updatedAt">{{
              formattedDate(item.updatedAt)
            }}</time>
          </td>
          <td>
            <RouterLink
              :to="`/projects/${projectRef}/agents/${item.ref}`"
              class="button button--ghost agent-table__action"
              :aria-label="`${t('common.open')}: ${item.name}`"
              :title="t('common.open')"
            >
              <span>{{ t("common.open") }}</span>
              <ArrowRight :size="17" aria-hidden="true" />
            </RouterLink>
          </td>
        </tr>
      </MeasuredListPage>
    </table>
  </div>
</template>

<style scoped>
.agent-table-wrap {
  width: 100%;
  overflow: auto;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
}
.agent-table {
  width: 100%;
  border-collapse: collapse;
  table-layout: fixed;
}
.agent-table th,
.agent-table td {
  padding: 10px 12px;
  border-bottom: 1px solid var(--hairline);
  text-align: left;
  vertical-align: middle;
}
.agent-table th {
  position: sticky;
  z-index: 1;
  top: 0;
  color: var(--subtle);
  background: var(--panel);
  font-size: 0.72rem;
  font-weight: 600;
}
.agent-table th:nth-child(1) {
  width: 27%;
}
.agent-table th:nth-child(2) {
  width: 18%;
}
.agent-table th:nth-child(3) {
  width: 10%;
}
.agent-table th:nth-child(4) {
  width: 16%;
}
.agent-table th:nth-child(5) {
  width: 13%;
}
.agent-table th:nth-child(6) {
  width: 10%;
}
.agent-table th:last-child {
  width: 6%;
}
.agent-table tbody:last-child tr:last-child td {
  border-bottom: 0;
}
.agent-table tbody tr:hover {
  background: var(--panel);
}
.agent-table__identity {
  display: flex;
  align-items: center;
  min-width: 0;
  gap: 10px;
}
.agent-table__identity > div,
.agent-table__runtime {
  display: grid;
  min-width: 0;
  gap: 2px;
}
.agent-table__identity a,
.agent-table__identity span,
.agent-table__runtime strong,
.agent-table__runtime span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.agent-table__identity a {
  font-weight: 600;
  text-decoration: none;
}
.agent-table__identity a:hover {
  color: var(--accent-strong);
  text-decoration: underline;
}
.agent-table__identity span,
.agent-table__runtime span {
  color: var(--subtle);
  font-size: 0.74rem;
}
.agent-table__runtime strong {
  font-size: 0.8rem;
}
.agent-table__runtime span {
  font-family: var(--font-mono);
}
.agent-table time {
  color: var(--subtle);
  font-size: 0.72rem;
}
.agent-table__action {
  width: 32px;
  height: 32px;
  padding: 0;
}
.agent-table__action span {
  display: none;
}
@container settings-list (width < 1120px) {
  .agent-table-wrap .agent-table > tbody > tr {
    grid-template-columns: repeat(auto-fit, minmax(min(152px, 100%), 1fr));
  }
  .agent-table__action {
    width: auto;
    min-height: 44px;
    padding-inline: 12px;
  }
  .agent-table__action span {
    display: inline;
  }
}
</style>
