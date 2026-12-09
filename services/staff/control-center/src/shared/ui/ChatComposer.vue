<script setup lang="ts">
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
}>();
const emit = defineEmits<{
  "update:modelValue": [value: string];
  keydown: [event: KeyboardEvent];
  caret: [offset: number];
}>();
const field = ref<{ focus(): void; focusAt(position: number): void }>();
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
      <VoiceTextarea
        ref="field"
        :model-value="props.modelValue"
        :name="name"
        :aria-label="label"
        :aria-controls="suggestionListId"
        :aria-autocomplete="suggestionListId ? 'list' : undefined"
        :placeholder="placeholder ?? label"
        :maxlength="maxlength"
        :disabled="disabled"
        rows="2"
        @update:model-value="emit('update:modelValue', $event)"
        @keydown="emit('keydown', $event)"
        @keyup="updateCaret"
        @input="updateCaret"
        @click="updateCaret"
        @select="updateCaret"
      />
      <div v-if="$slots.actions" class="chat-composer__actions">
        <slot name="actions" />
      </div>
    </div>
    <slot name="attachments" />
  </div>
</template>

<style scoped>
.chat-composer {
  display: grid;
  min-width: 0;
  gap: 8px;
}
.chat-composer__input {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: 8px;
}
.chat-composer__input > :first-child {
  flex: 1 1 18rem;
}
.chat-composer__input :deep(textarea) {
  field-sizing: content;
  min-height: 52px;
  max-height: 180px;
  resize: vertical;
}
.chat-composer__input
  :deep(.voice-textarea:has(.voice-input > button) textarea) {
  padding-right: 57px;
  padding-bottom: 10px;
}
.chat-composer__input :deep(.voice-textarea__action) {
  right: 9px;
}
.chat-composer__actions {
  display: flex;
  flex: 0 1 auto;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-inline-start: auto;
}
</style>
