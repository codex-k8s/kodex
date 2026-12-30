<script setup lang="ts">
import { computed } from "vue";
import { executionKey, type RunActivityItem } from "./run-activity";

const props = defineProps<{ items: readonly RunActivityItem[] }>();
const costs = computed(() => {
  const seen = new Set<string>();
  return props.items.flatMap((item) => {
    const cost = item.modelCostEstimate;
    const scope = executionKey(item.execution);
    if (
      !scope ||
      !cost ||
      !/^usage_[A-Za-z0-9_-]{8,80}$/.test(cost.measurementRef)
    )
      return [];
    if (
      cost.state === "ESTIMATED" &&
      (!/^(0|[1-9][0-9]{0,20})(\.[0-9]{1,21})?$/.test(cost.amount ?? "") ||
        !/^[A-Z]{3}$/.test(cost.currency ?? ""))
    )
      return [];
    const key = JSON.stringify([scope, cost.measurementRef]);
    if (seen.has(key)) return [];
    seen.add(key);
    return [{ cost, key, time: item.modelCostOccurredAt ?? item.occurredAt }];
  });
});
</script>

<template>
  <details v-if="costs.length" class="model-cost-estimates">
    <summary>{{ $t("modelDiscovery.usageEstimate") }}</summary>
    <p>{{ $t("modelDiscovery.usageEstimateScope") }}</p>
    <dl>
      <template v-for="entry in costs" :key="entry.key">
        <dt>
          <time :datetime="entry.time">{{
            $d(new Date(entry.time), { dateStyle: "short", timeStyle: "short" })
          }}</time>
        </dt>
        <dd v-if="entry.cost.state === 'ESTIMATED'">
          {{ entry.cost.amount }} {{ entry.cost.currency }}
        </dd>
        <dd v-else>{{ $t("modelDiscovery.usageEstimateUnknown") }}</dd>
      </template>
    </dl>
  </details>
</template>

<style scoped>
.model-cost-estimates {
  margin-block: 0.75rem;
}
.model-cost-estimates dl {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: 0.4rem 1rem;
}
.model-cost-estimates dd {
  margin: 0;
}
</style>
