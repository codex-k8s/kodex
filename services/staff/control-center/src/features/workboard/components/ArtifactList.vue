<script setup lang="ts">
import ResultFileCard from "@/features/files/ResultFileCard.vue";
import type { Artifact } from "@/shared/api/generated/openapi/types.gen";

defineProps<{ artifacts: Artifact[] }>();
</script>

<template>
  <div
    class="artifact-list"
    role="region"
    :aria-label="$t('workboard.recentResults')"
    tabindex="0"
  >
    <div
      v-for="artifact in artifacts"
      :key="artifact.ref"
      class="artifact-item"
    >
      <ResultFileCard :artifact="artifact" />
    </div>
  </div>
</template>

<style scoped>
.artifact-list {
  min-width: 0;
  max-height: 300px;
  overflow-y: auto;
  overscroll-behavior-y: contain;
  scrollbar-gutter: stable;
}
.artifact-list:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: -2px;
}
.artifact-item {
  padding: 8px 12px;
}
@media (max-width: 560px) {
  .artifact-list {
    max-height: 400px;
  }
}
</style>
