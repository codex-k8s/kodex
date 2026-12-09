<script setup lang="ts">
import type { ModelDiscoveryTariff } from "@/shared/api/generated/openapi/types.gen";

defineProps<{
  pricingKind: "METERED" | "CONDITIONAL" | "SUBSCRIPTION" | "UNKNOWN";
  currency: string;
  tariffs: readonly ModelDiscoveryTariff[];
}>();
</script>

<template>
  <div class="model-offer-pricing">
    <p>{{ $t(`modelDiscovery.pricingKinds.${pricingKind}`) }}</p>
    <dl v-if="tariffs.length">
      <template
        v-for="rate in tariffs"
        :key="
          [rate.direction, rate.modality, rate.unit, rate.cache, rate.ttl].join(
            '/',
          )
        "
      >
        <dt>
          {{ $t(`modelDiscovery.directions.${rate.direction}`) }}
          · <code>{{ rate.modality }}</code>
          <span v-if="rate.cache === 'EXPLICIT'">
            · {{ $t("modelDiscovery.cacheExplicit") }}</span
          >
          <span v-if="rate.ttl"> · {{ rate.ttl }}</span>
        </dt>
        <dd>
          {{ rate.amount }} {{ currency }} /
          {{ $t(`modelDiscovery.units.${rate.unit}`) }}
        </dd>
      </template>
    </dl>
  </div>
</template>

<style scoped>
.model-offer-pricing dl {
  display: grid;
  grid-template-columns: minmax(0, 3fr) minmax(0, 2fr);
  gap: 0.4rem 1rem;
}
.model-offer-pricing dd {
  margin: 0;
  overflow-wrap: anywhere;
}
</style>
