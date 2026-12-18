<script setup lang="ts">
import { computed, ref, watch } from "vue";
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
const requested = new Set<string>();
const current = ref("");
watch(
  [() => props.contextKey, () => !!props.cursor],
  () => {
    requested.clear();
    current.value = "";
  },
  { flush: "sync" },
);
function load(retry = false) {
  const key = props.cursor;
  if (!key || props.busy || (!retry && (props.failed || requested.has(key))))
    return;
  requested.add(key);
  current.value = key;
  emit("load");
}
useCursorInfiniteScroll({
  root: computed(() => props.root),
  sentinel: marker,
  enabled: () =>
    !!props.cursor &&
    !props.busy &&
    !props.failed &&
    props.cursor !== current.value,
  contextKey: () => JSON.stringify([props.contextKey, props.cursor]),
  rootMargin: "160px 0px",
  loadMore: () => load(),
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
    <button v-else-if="failed" class="button" type="button" @click="load(true)">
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
