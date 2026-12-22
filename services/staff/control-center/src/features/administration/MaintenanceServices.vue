<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";

import type { MaintenanceServiceObservation } from "@/shared/api/generated/openapi/types.gen";
import StatusBadge from "@/shared/ui/StatusBadge.vue";

const props = defineProps<{ services: MaintenanceServiceObservation[] }>();
const { t } = useI18n();
const targets = [
  "control-api-gateway",
  "control-plane",
  "secret-broker",
  "egress-gateway",
  "staff-control-center",
] as const;
const rows = computed(() =>
  targets.map((service) => {
    const matches = props.services.filter((item) => item.service === service);
    const row = matches.length === 1 ? matches[0] : undefined;
    if (
      !row ||
      row.status === "UNAVAILABLE" ||
      row.available === undefined ||
      row.desired === undefined ||
      row.minReadySeconds === undefined
    )
      return { service, status: "UNAVAILABLE" as const };
    return row;
  }),
);
const ready = computed(
  () => rows.value.filter((item) => item.status === "READY").length,
);
</script>
<template>
  <details class="services">
    <summary>
      {{
        t("administration.maintenance.services.title", {
          ready,
          total: targets.length,
        })
      }}
    </summary>
    <p>{{ t("administration.maintenance.services.hint") }}</p>
    <ul>
      <li v-for="row in rows" :key="row.service">
        <div>
          <strong>{{
            t("administration.maintenance.services.names." + row.service)
          }}</strong>
          <small v-if="row.status !== 'UNAVAILABLE'">{{
            t("administration.maintenance.services.counts", {
              available: row.available,
              desired: row.desired,
              seconds: row.minReadySeconds,
            })
          }}</small>
        </div>
        <StatusBadge
          :state="row.status"
          :label="t('administration.maintenance.services.states.' + row.status)"
          :tone="row.status === 'READY' ? 'success' : 'warning'"
        />
      </li>
    </ul>
  </details>
</template>
<style scoped>
.services {
  border: 1px solid var(--border);
  border-radius: 8px;
  min-width: 0;
  padding: 10px 12px;
}
summary {
  cursor: pointer;
  font-weight: 600;
}
p,
small {
  display: block;
  color: var(--muted);
  font-size: 0.875rem;
}
ul {
  list-style: none;
  padding: 0;
  margin: 0;
}
li {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px 12px;
  flex-wrap: wrap;
  border-top: 1px solid var(--border);
  padding: 10px 0;
}
li:last-child {
  padding-bottom: 0;
}
</style>
