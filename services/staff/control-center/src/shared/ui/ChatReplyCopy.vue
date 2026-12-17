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
  <span
    v-if="markdown.trim()"
    class="chat-reply-copy"
    :class="{ 'chat-reply-copy--error': status === 'replyCopyFailed' }"
  >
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
/* У коротких ответов нет отдельной строки действий. Место кнопки не перекрывает текст и ссылки. */
:global(
  article:is(
      .run-activity-item__content,
      .assistant-message:not(.assistant-message--with-plan)
    ):has(> .chat-reply-copy)
) {
  position: relative;
  --reply-copy-space: 38px;
  padding-inline-end: var(--reply-copy-space);
}
:global(
  article:is(
      .run-activity-item__content,
      .assistant-message:not(.assistant-message--with-plan)
    )
    > .chat-reply-copy:not(.chat-reply-copy--error)
) {
  position: absolute;
  inset-inline-end: 2px;
  inset-block-end: 2px;
}
.chat-reply-copy {
  display: flex;
  justify-content: flex-end;
  align-items: center;
  gap: 4px;
  color: var(--muted);
  font-size: 0.8rem;
}
.chat-reply-copy .icon-button {
  flex: none;
  background: transparent;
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
@media (max-width: 900px), (any-pointer: coarse) {
  :global(
    article:is(
        .run-activity-item__content,
        .assistant-message:not(.assistant-message--with-plan)
      ):has(> .chat-reply-copy)
  ) {
    --reply-copy-space: 48px;
    padding-bottom: 14px;
  }
  .chat-reply-copy .icon-button {
    width: 44px;
    height: 44px;
  }
}
</style>
