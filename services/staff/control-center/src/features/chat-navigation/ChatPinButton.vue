<script setup lang="ts">
import { Pin, PinOff } from "@lucide/vue";

defineProps<{ title: string; pinned: boolean; disabled?: boolean }>();
const emit = defineEmits<{ toggle: [] }>();
</script>

<template>
  <button
    class="icon-button chat-pin-button"
    :class="{ 'chat-pin-button--available': !pinned }"
    type="button"
    :disabled="disabled"
    :aria-label="
      $t(pinned ? 'chatNavigation.unpin' : 'chatNavigation.pin', {
        name: title,
      })
    "
    :title="
      $t(pinned ? 'chatNavigation.unpin' : 'chatNavigation.pin', {
        name: title,
      })
    "
    @click="emit('toggle')"
  >
    <PinOff v-if="pinned" :size="14" aria-hidden="true" />
    <Pin v-else :size="14" aria-hidden="true" />
  </button>
</template>

<style scoped>
.chat-pin-button {
  flex: 0 0 23px;
  width: 23px;
  min-height: 28px;
  padding: 0;
}
.chat-pin-button--available {
  opacity: 0;
  pointer-events: none;
}
:global(.chat-pin-reveal:hover .chat-pin-button--available),
:global(.chat-pin-reveal:focus-within .chat-pin-button--available) {
  opacity: 1;
  pointer-events: auto;
}
</style>
