<script setup lang="ts">
import ScrollLoader from "@/shared/ui/ScrollLoader.vue";
import "@/shared/ui/settings-table.css";
import { RefreshCw, ShieldCheck, Trash2 } from "@lucide/vue";
import { nextTick, onBeforeUnmount, onMounted, ref, useId } from "vue";
import { useI18n } from "vue-i18n";
import { usePersonalApprovalConsents } from "../personal-approval-consents";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import SafeStructuredData from "@/shared/ui/SafeStructuredData.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import type { IntegrationApprovalConsent } from "@/shared/api/generated/openapi/types.gen";
const model = usePersonalApprovalConsents();
const { items, nextPageToken, loading, busyRef, problem } = model;
const { t } = useI18n();
const id = useId();
const table = ref<HTMLTableElement>();
onMounted(() => {
  window.addEventListener("pagehide", model.suspend);
  void model.load();
});
onBeforeUnmount(() => window.removeEventListener("pagehide", model.suspend));
function values(raw: string): unknown {
  return JSON.parse(raw);
}

async function revoke(item: IntegrationApprovalConsent, event: MouseEvent) {
  const control = event.currentTarget;
  const wasFocused = control === document.activeElement;
  await model.revoke(item);
  if (
    !wasFocused ||
    !items.value.some((row) => row.ref === item.ref && row.state === "REVOKED")
  )
    return;

  await nextTick();
  if (
    document.activeElement !== document.body &&
    document.activeElement !== control
  )
    return;
  table.value
    ?.querySelector<HTMLElement>(
      `[data-consent-ref="${item.ref}"] [data-consent-status]`,
    )
    ?.focus();
}
</script>
<template>
  <section class="personal-consents" :aria-labelledby="`${id}-title`">
    <header class="personal-consents__header">
      <div>
        <h2 :id="`${id}-title`">{{ t("integrationConsents.title") }}</h2>
        <p>{{ t("integrationConsents.description") }}</p>
      </div>
      <button
        class="icon-button"
        type="button"
        :disabled="loading || !!busyRef"
        :aria-label="t('integrationConsents.refresh')"
        :title="t('integrationConsents.refresh')"
        @click="model.load()"
      >
        <RefreshCw :size="17" aria-hidden="true" />
      </button>
    </header>
    <ProblemNotice
      v-if="problem"
      :problem="problem"
      :on-retry="nextPageToken ? undefined : () => model.load()"
    />
    <div
      v-if="items.length"
      class="personal-consents__table-wrap"
      data-settings-list="actions"
      role="region"
      tabindex="0"
      :aria-labelledby="`${id}-title`"
      :aria-busy="loading"
    >
      <table
        ref="table"
        class="personal-consents__table"
        :aria-labelledby="`${id}-title`"
      >
        <thead>
          <tr>
            <th scope="col">{{ t("integrationConsents.connection") }}</th>
            <th scope="col">{{ t("integrationConsents.operation") }}</th>
            <th scope="col">
              {{ t("integrationsRedesign.grantColumns.resource") }}
            </th>
            <th scope="col">{{ t("integrationsRedesign.table.state") }}</th>
            <th scope="col">{{ t("integrationConsents.callCount") }}</th>
            <th scope="col">{{ t("common.actions") }}</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="item in items"
            :key="item.ref"
            :data-consent-ref="item.ref"
          >
            <td>
              <strong>{{ item.connectionName }}</strong>
            </td>
            <td :data-label="t('integrationConsents.operation')">
              <code>{{ item.capabilityKey }}</code>
            </td>
            <td :data-label="t('integrationsRedesign.grantColumns.resource')">
              <details>
                <summary>
                  {{ t(`integrationConsents.lifetimes.${item.lifetime}`) }}
                </summary>
                <SafeStructuredData
                  :value="values(item.scopeValuesJSON)"
                  literal
                />
              </details>
            </td>
            <td
              :data-label="t('integrationsRedesign.table.state')"
              data-consent-status
              tabindex="-1"
            >
              <StatusBadge
                :state="item.state"
                :tone="item.state === 'EXHAUSTED' ? 'warning' : undefined"
                :label="t(`integrationConsents.states.${item.state}`)"
              />
              <time :datetime="item.expiresAt">{{
                t("integrationConsents.expires", {
                  at: new Date(item.expiresAt).toLocaleString(),
                })
              }}</time>
            </td>
            <td :data-label="t('integrationConsents.callCount')">
              {{
                t("integrationConsents.remaining", {
                  used: item.reservedEffects,
                  total: item.maxEffects,
                })
              }}
            </td>
            <td>
              <button
                v-if="item.state !== 'REVOKED'"
                class="icon-button personal-consents__revoke"
                type="button"
                :aria-disabled="loading || !!busyRef || !!problem"
                :title="t('integrationConsents.revoke')"
                :aria-label="t('integrationConsents.revoke')"
                @click="revoke(item, $event)"
              >
                <Trash2 :size="17" aria-hidden="true" />
              </button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-else-if="loading" role="status">{{ t("common.loading") }}</p>
    <div v-else-if="!problem" class="empty-state">
      <span class="empty-state__icon"
        ><ShieldCheck :size="21" aria-hidden="true"
      /></span>
      <h3>{{ t("integrationConsents.empty") }}</h3>
    </div>
    <ScrollLoader
      :cursor="nextPageToken"
      :busy="loading || !!busyRef"
      :failed="!!problem"
      @load="model.load(true)"
    />
  </section>
</template>

<style scoped>
.personal-consents {
  display: grid;
  min-width: 0;
  gap: 12px;
  margin-bottom: 20px;
}
.personal-consents__header {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 12px;
}
.personal-consents__header h2,
.personal-consents__header p,
.empty-state h3 {
  margin: 0;
}
.personal-consents__header p,
.personal-consents__table time {
  color: var(--muted);
}
.personal-consents__header p {
  margin-top: 4px;
}
.personal-consents__table-wrap {
  overflow: auto;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
}
.personal-consents__table {
  width: 100%;
  min-width: 880px;
  border-collapse: collapse;
}
.personal-consents__table th,
.personal-consents__table td {
  padding: 9px 10px;
  text-align: left;
  vertical-align: middle;
}
.personal-consents__table th {
  color: var(--muted);
  background: var(--panel);
  font-size: 0.75rem;
}
.personal-consents__table th:nth-child(2),
.personal-consents__table th:nth-child(3) {
  min-width: 144px;
}
.personal-consents__table td {
  border-top: 1px solid var(--border);
  overflow-wrap: anywhere;
}
.personal-consents__table th:last-child,
.personal-consents__table td:last-child {
  text-align: right;
}
.personal-consents__revoke {
  color: var(--danger);
}
.personal-consents__revoke[aria-disabled="true"] {
  cursor: not-allowed;
  opacity: 0.45;
}
.personal-consents__table time {
  display: block;
  margin-top: 4px;
  font-size: 0.75rem;
}
.personal-consents__table summary {
  cursor: pointer;
}
.personal-consents > .button {
  justify-self: end;
}
</style>
