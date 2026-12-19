<script setup lang="ts">
import { Pin, PinOff, ListTree } from "@lucide/vue";

defineProps<{
  title: string;
  branch?: boolean;
  pinned: boolean;
  disabled?: boolean;
}>();
const emit = defineEmits<{ toggle: [] }>();
</script>

<template>
  <button
    class="icon-button chat-pin-button"
    :class="{ 'chat-pin-button--available': !pinned }"
    type="button"
    :aria-disabled="disabled"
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
    @click="!disabled && emit('toggle')"
  >
    <ListTree v-if="branch" :size="16" aria-hidden="true" :class="{ pinned }" />
    <PinOff v-else-if="pinned" :size="14" aria-hidden="true" />
    <Pin v-else :size="14" aria-hidden="true" />
  </button>
</template>

<style scoped>
.chat-pin-button {
  flex: 0 0 23px;
  width: 23px;
  min-height: 28px;
  padding: 0;
  min-width: 0;
  color: var(--muted);
}
.chat-pin-button--available {
  opacity: 0;
  pointer-events: none;
}
.chat-pin-button[aria-disabled="true"] {
  cursor: wait;
}
:global(.chat-pin-reveal:hover .chat-pin-button--available),
:global(.chat-pin-reveal:focus-within .chat-pin-button--available) {
  opacity: 1;
  pointer-events: auto;
}
.pinned {
  color: var(--accent-strong);
}
@media (hover: none) and (max-width: 900px) {
  .chat-pin-button--available {
    opacity: 1;
    pointer-events: auto;
  }
  .chat-pin-button {
    flex-basis: 32px;
  }
}
</style>
