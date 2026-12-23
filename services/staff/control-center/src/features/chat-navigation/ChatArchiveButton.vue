<script setup lang="ts">
import { Archive, ArchiveRestore } from "@lucide/vue";
import { computed } from "vue";
import { useI18n } from "vue-i18n";
const props = defineProps<{ title: string; archived?: boolean }>();
defineEmits<{ toggle: [] }>();
const { t } = useI18n();
const label = computed(() =>
  t(props.archived ? "chatNavigation.unarchive" : "chatNavigation.archive", {
    name: props.title,
  }),
);
</script>
<template>
  <button
    type="button"
    class="icon-button archive-action"
    :aria-label="label"
    :title="label"
    @click.stop="$emit('toggle')"
  >
    <ArchiveRestore v-if="archived" :size="15" aria-hidden="true" /><Archive
      v-else
      :size="15"
      aria-hidden="true"
    />
  </button>
</template>
<style scoped>
.archive-action {
  width: 24px;
  min-width: 0;
  min-height: 28px;
  flex: 0 0 24px;
  padding: 0;
  color: var(--muted);
}
@media (hover: hover) and (pointer: fine) {
  .archive-action {
    opacity: 0;
    pointer-events: none;
  }
  :global(.chat-pin-reveal:hover .archive-action),
  :global(.chat-pin-reveal:focus-within .archive-action) {
    opacity: 1;
    pointer-events: auto;
  }
}
</style>
