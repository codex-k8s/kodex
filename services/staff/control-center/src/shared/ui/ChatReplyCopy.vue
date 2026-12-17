<script setup lang="ts">
import { Check, Copy } from "@lucide/vue";
import { onBeforeUnmount, ref, watch } from "vue";

const props = defineProps<{ markdown: string }>();
const status = ref<"replyCopied" | "replyCopyFailed">();
let sequence = 0;
let timeout: ReturnType<typeof setTimeout> | undefined;
function reset(): void {
  sequence++;
  clearTimeout(timeout);
  status.value = undefined;
}
async function copy(): Promise<void> {
  reset();
  const current = sequence;
  try {
    await navigator.clipboard.writeText(props.markdown);
    if (current !== sequence) return;
    status.value = "replyCopied";
  } catch {
    if (current !== sequence) return;
    status.value = "replyCopyFailed";
  }
  timeout = setTimeout(reset, 3500);
}
watch(() => props.markdown, reset, { flush: "sync" });
onBeforeUnmount(reset);
</script>

<template>
  <span v-if="markdown.trim()" class="chat-reply-copy">
    <button
      type="button"
      class="icon-button"
      :aria-label="$t('runs.copyReply')"
      :title="$t('runs.copyReply')"
      @click="copy"
    >
      <Check v-if="status === 'replyCopied'" :size="16" aria-hidden="true" />
      <Copy v-else :size="16" aria-hidden="true" />
    </button>
    <span
      aria-live="polite"
      :class="{ 'sr-only': status !== 'replyCopyFailed' }"
      >{{ status ? $t("runs." + status) : "" }}</span
    >
  </span>
</template>

<style scoped>
.chat-reply-copy {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--muted);
  font-size: 0.8rem;
}
.chat-reply-copy .icon-button {
  flex: none;
  width: 32px;
  height: 32px;
  min-height: 32px;
}
@media (hover: hover) and (pointer: fine) and (not (any-pointer: coarse)) {
  :global(
    :is(.run-activity-item, .assistant-message):not(:hover):not(:focus-within)
      .chat-reply-copy
      .icon-button
  ) {
    opacity: 0;
  }
}
@media (any-pointer: coarse) {
  .chat-reply-copy .icon-button {
    width: 44px;
    height: 44px;
  }
}
</style>
