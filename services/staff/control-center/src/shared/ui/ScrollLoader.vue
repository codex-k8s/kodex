<script setup lang="ts">
import { computed, ref } from "vue";
import { useCursorInfiniteScroll } from "./async-entity-picker";

const props = defineProps<{
  cursor?: string | null;
  busy?: boolean;
  failed?: boolean;
  contextKey?: string;
  root?: HTMLElement | null;
}>();
const emit = defineEmits<{ load: [] }>();
const marker = ref<HTMLElement>();
function retry() {
  if (props.cursor && props.failed && !props.busy) emit("load");
}
useCursorInfiniteScroll({
  root: computed(() => props.root),
  sentinel: marker,
  cursor: () => props.cursor,
  enabled: () => !props.busy && !props.failed,
  contextKey: () => props.contextKey ?? "",
  rootMargin: "160px 0px",
  loadMore: () => emit("load"),
});
</script>
<template>
  <div
    v-if="cursor || busy"
    ref="marker"
    class="scroll-loader"
    role="status"
    aria-live="polite"
  >
    <span v-if="busy">{{ $t("common.loading") }}</span>
    <button v-else-if="failed" class="button" type="button" @click="retry">
      {{ $t("common.retry") }}
    </button>
  </div>
</template>
<style scoped>
.scroll-loader {
  flex: none;
  min-height: 1px;
  grid-column: 1/-1;
  text-align: center;
  color: var(--muted);
}
</style>
