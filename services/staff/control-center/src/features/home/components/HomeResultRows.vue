<script setup lang="ts">
import { computed, ref } from "vue";
import type { HomeResultItem } from "../result-catalog";
import ResultFileCard from "@/features/files/ResultFileCard.vue";
import SafeSummary from "@/shared/ui/SafeSummary.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { useServerMessage } from "@/shared/ui/server-message";
import { useCursorInfiniteScroll } from "@/shared/ui/async-entity-picker";
import { useAdaptiveCursorPageSize } from "@/shared/ui/cursor-list";
import { presentRuntimeText } from "@/features/runs/runtime-text";
const props = defineProps<{
  items: HomeResultItem[];
  more?: string;
  loading: boolean;
  dashboard?: boolean;
}>();
const emit = defineEmits<{
  more: [pageSize: number];
}>();
const serverMessage = useServerMessage();
function visibleDescription(item: HomeResultItem): string | undefined {
  return presentRuntimeText(item.description, serverMessage);
}
const root = ref<HTMLElement>();
const sentinel = ref<HTMLElement>();
const visibleLimit = ref(5);
const visibleItems = computed(() =>
  props.dashboard ? props.items.slice(0, visibleLimit.value) : props.items,
);
const hasMore = computed(() =>
  props.dashboard
    ? visibleLimit.value < props.items.length
    : Boolean(props.more),
);
const pageSize = useAdaptiveCursorPageSize({
  container: root,
  itemSelector: ".home-result-row",
  itemCount: () => props.items.length,
  estimatedViewportHeight: 552,
  estimatedItemHeight: 92,
  minimum: 6,
  maximum: 100,
});
useCursorInfiniteScroll({
  cursor: () => (props.dashboard ? String(visibleLimit.value) : props.more),
  root,
  sentinel,
  enabled: () => hasMore.value && !props.loading,
  loadMore: () => {
    if (props.dashboard) visibleLimit.value += 5;
    else emit("more", pageSize.value);
  },
  rootMargin: props.dashboard ? "0px 0px 40px" : undefined,
});
</script>
<template>
  <div
    ref="root"
    class="home-result-rows"
    :class="{ 'home-result-rows--dashboard': dashboard }"
    :tabindex="dashboard ? 0 : undefined"
  >
    <div
      v-for="item in visibleItems"
      :key="item.ref"
      class="home-result-row"
      :class="{ 'home-result-row--file': item.artifact }"
    >
      <ResultFileCard v-if="item.artifact" :artifact="item.artifact" />
      <template v-else>
        <RouterLink v-if="item.to" :to="item.to">{{
          serverMessage(item.title)
        }}</RouterLink>
        <strong v-else>{{ serverMessage(item.title) }}</strong>
        <small
          ><SafeSummary
            :content="visibleDescription(item)"
            :maximum-length="140"
        /></small>
        <StatusBadge :state="item.state" />
      </template>
    </div>
    <div
      v-if="hasMore"
      ref="sentinel"
      class="home-result-rows__sentinel"
      role="status"
    >
      <span v-if="loading">{{ $t("common.loading") }}</span>
    </div>
  </div>
</template>
<style scoped>
.home-result-rows {
  max-height: 552px;
  overflow: auto;
}
.home-result-row {
  height: 92px;
  box-sizing: border-box;
  padding: 10px 16px;
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 6px;
  border-bottom: 1px solid var(--hairline);
}
.home-result-row > :first-child {
  grid-column: 1 / -1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: inherit;
  text-align: left;
  font-weight: 600;
  justify-content: flex-start;
}
.home-result-row small {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.home-result-row__source {
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
}
.home-result-row__source > :first-child,
.home-result-row__source time {
  overflow: hidden;
  text-overflow: ellipsis;
}
.home-result-rows__sentinel {
  min-height: 1px;
}
.home-result-rows--dashboard {
  max-height: min(460px, 55vh);
  overflow-y: auto;
  overscroll-behavior: contain;
  scrollbar-gutter: stable;
}
.home-result-rows--dashboard .home-result-row {
  height: 92px;
  align-items: start;
  row-gap: 5px;
  padding: 10px 16px;
}
.home-result-rows--dashboard .home-result-row > :first-child {
  grid-column: 1;
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  white-space: normal;
  overflow-wrap: anywhere;
  line-height: 1.35;
}
.home-result-rows--dashboard .home-result-row small {
  grid-column: 1;
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 1;
  white-space: normal;
  overflow-wrap: anywhere;
  line-height: 1.4;
}
.home-result-rows--dashboard .home-result-row :deep(.status-badge) {
  grid-column: 2;
  grid-row: 1 / 3;
  align-self: center;
}
.home-result-row.home-result-row--file > :first-child {
  grid-column: 1 / -1;
  display: flex;
  white-space: normal;
  overflow: visible;
}
</style>
