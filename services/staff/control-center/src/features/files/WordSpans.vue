<script setup lang="ts">
import type { WordSpan } from "@/shared/lib/document-preview";
defineProps<{ spans: WordSpan[] }>();
</script>

<template>
  <span
    v-for="(span, index) in spans"
    :key="index"
    :class="{ bold: span.bold, italic: span.italic, underline: span.underline }"
    >{{ span.text }}</span
  >
</template>

<style scoped>
.bold {
  font-weight: 700;
}
.italic {
  font-style: italic;
}
.underline {
  text-decoration: underline;
}
</style>
