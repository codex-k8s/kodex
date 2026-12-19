<script setup lang="ts">
import { Bug } from "@lucide/vue";

const enabled = defineModel<boolean>({ required: true });
</script>

<template>
  <button
    class="icon-button chat-debug-button"
    type="button"
    :aria-label="$t('runs.debugMode')"
    :aria-pressed="enabled"
    @click="enabled = !enabled"
  >
    <Bug :size="18" aria-hidden="true" />
    <span class="chat-debug-button__hint" aria-hidden="true">{{
      $t("runs.debugMode")
    }}</span>
  </button>
</template>

<style scoped>
.chat-debug-button {
  position: relative;
  color: var(--muted);
}
.chat-debug-button[aria-pressed="true"] {
  color: var(--accent-strong);
  background: var(--accent-soft);
  box-shadow: inset 0 0 0 1px var(--accent);
}
.chat-debug-button__hint {
  position: absolute;
  z-index: 3;
  inset-inline-end: 0;
  bottom: calc(100% + 4px);
  display: none;
  width: max-content;
  padding: 4px 8px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--surface);
  color: var(--text);
  font-size: 0.8rem;
  pointer-events: none;
}
.chat-debug-button:focus-visible .chat-debug-button__hint {
  display: block;
}
@media (hover: hover) {
  .chat-debug-button:hover .chat-debug-button__hint {
    display: block;
  }
}
</style>
