<script setup lang="ts">
import { Send } from "@lucide/vue";
import { ref } from "vue";

import VoiceTextarea from "./VoiceTextarea.vue";

const props = defineProps<{
  modelValue: string;
  name: string;
  label: string;
  placeholder?: string;
  maxlength: number;
  disabled?: boolean;
  suggestionListId?: string;
  sendLabel?: string;
  sendBlockReason?: string;
  descriptionId?: string;
  sendDisabled?: boolean;
  sendType?: "button" | "submit";
}>();
const emit = defineEmits<{
  "update:modelValue": [value: string];
  keydown: [event: KeyboardEvent];
  caret: [offset: number];
  send: [];
}>();
const field = ref<{ focus(): void; focusAt(position: number): void }>();
const sendButton = ref<HTMLButtonElement>();
function onKeydown(event: KeyboardEvent) {
  emit("keydown", event);
  if (
    event.defaultPrevented ||
    event.key !== "Enter" ||
    event.isComposing ||
    event.code === "Process" ||
    !event.ctrlKey ||
    event.shiftKey ||
    event.altKey ||
    event.metaKey
  )
    return;
  event.preventDefault();
  if (
    event.repeat ||
    props.suggestionListId ||
    props.disabled ||
    props.sendDisabled
  )
    return;
  sendButton.value?.click();
}
function updateCaret(event: Event): void {
  if (event.target instanceof HTMLTextAreaElement)
    emit("caret", event.target.selectionStart);
}
defineExpose({
  focus: () => field.value?.focus(),
  focusAt: (position: number) => field.value?.focusAt(position),
});
</script>

<template>
  <div class="chat-composer">
    <slot name="context" />
    <div class="chat-composer__input">
      <slot name="suggestions" />
      <VoiceTextarea
        ref="field"
        :model-value="props.modelValue"
        :name="name"
        :aria-label="label"
        :aria-controls="suggestionListId"
        :aria-describedby="descriptionId"
        :aria-autocomplete="suggestionListId ? 'list' : undefined"
        :placeholder="placeholder ?? label"
        :maxlength="maxlength"
        :disabled="disabled"
        chat
        rows="2"
        @update:model-value="emit('update:modelValue', $event)"
        @keydown="onKeydown"
        @keyup="updateCaret"
        @input="updateCaret"
        @click="updateCaret"
        @select="updateCaret"
      >
        <template v-if="sendLabel" #actions>
          <button
            ref="sendButton"
            class="button button--primary chat-composer__send"
            :type="sendType ?? 'button'"
            :disabled="disabled || sendDisabled"
            :aria-label="sendLabel"
            :aria-describedby="descriptionId"
            :title="
              sendBlockReason || $t('runs.sendShortcut', { action: sendLabel })
            "
            aria-keyshortcuts="Control+Enter"
            @click="sendType !== 'submit' && emit('send')"
          >
            <Send :size="18" aria-hidden="true" />
          </button>
        </template>
      </VoiceTextarea>
    </div>
    <div
      v-if="$slots.actions || $slots.attachments || $slots.meta"
      class="chat-composer__footer"
    >
      <div v-if="$slots.actions" class="chat-composer__actions">
        <slot name="actions" />
      </div>
      <div v-if="$slots.attachments" class="chat-composer__attachments">
        <slot name="attachments" />
      </div>
      <div v-if="$slots.meta" class="chat-composer__meta">
        <slot name="meta" />
      </div>
    </div>
  </div>
</template>

<style scoped>
.chat-composer {
  display: grid;
  min-width: 0;
  gap: 6px;
}
.chat-composer__input {
  min-width: 0;
}
.chat-composer__input :deep(textarea) {
  field-sizing: content;
  min-height: 56px;
  max-height: clamp(72px, 20dvh, 180px);
  resize: vertical;
}
.chat-composer__send {
  display: grid;
  width: 40px;
  height: 40px;
  min-height: 0;
  flex: 0 0 40px;
  padding: 0;
  place-items: center;
  border-radius: 50%;
}
.chat-composer__footer,
.chat-composer__meta {
  display: flex;
  flex: 0 1 auto;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}
/* Все действия переносятся по отдельности. Справа остаётся место для переключателя. */
.chat-composer__actions {
  display: contents;
}
.chat-composer__meta {
  justify-content: flex-end;
  margin-inline-start: auto;
}
.chat-composer__attachments {
  display: grid;
  min-width: 0;
  flex: 1 1 100%;
  gap: 6px;
}
/* В одну строку помещаем только кнопки. Очередь и выбор файлов получают всю ширину. */
.chat-composer__attachments:has(
    > :deep(
      .attachment-composer--compact:only-child
        > .attachment-composer__controls:last-child
    )
  ):not(:has(:deep(.attachment-composer__restore))) {
  flex: 0 1 auto;
}
.chat-composer__footer > :empty,
.chat-composer__footer:not(:has(> :not(:empty))) {
  display: none;
}
@media (max-width: 760px) {
  .chat-composer__input :deep(textarea) {
    font-size: 16px;
  }
}
</style>
