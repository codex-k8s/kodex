<script
  setup
  lang="ts"
  generic="
    T extends AsyncEntityPickerItem = AsyncEntityPickerItem,
    S extends T | AsyncEntityOption = T
  "
>
import {
  Check,
  ChevronDown,
  CircleAlert,
  LoaderCircle,
  RefreshCw,
  Search,
  X,
} from "@lucide/vue";
import { computed, nextTick, onScopeDispose, ref, useId, watch } from "vue";

import {
  useAsyncEntityCollection,
  useCursorInfiniteScroll,
  virtualWindow,
  type AsyncEntityLoader,
  type AsyncEntityOption,
  type AsyncEntityOptionPage,
  type AsyncEntityPickerItem,
} from "@/shared/ui/async-entity-picker";
import { useAdaptiveCursorPageSize } from "@/shared/ui/cursor-list";
import DismissiblePopover from "@/shared/ui/DismissiblePopover.vue";

export interface AsyncEntityPickerLabels {
  label: string;
  searchPlaceholder: string;
  loading: string;
  loadingMore: string;
  empty: string;
  error: string;
  retry: string;
}

type PickerValue = string | null | readonly string[];
interface PickerEntry extends AsyncEntityPickerItem {
  source: AsyncEntityPickerItem | AsyncEntityOption;
  meta?: string;
  tooltip?: string;
  disabledReason?: string;
}

const props = withDefaults(
  defineProps<{
    modelValue?: PickerValue;
    loadItems?: AsyncEntityLoader<T>;
    labels?: AsyncEntityPickerLabels;
    multiple?: boolean;
    disabled?: boolean;
    debounceMs?: number;
    contextKey?: string;
    selected?: S;
    selectedOptions?: readonly S[];
    clearable?: boolean;
    triggerLabel?: string;
    searchText?: string;
    maxSearchLength?: number;
    loadPage?: (
      query: string,
      cursor: string | undefined,
      signal: AbortSignal,
      pageSize?: number,
    ) => Promise<AsyncEntityOptionPage>;
    placeholder?: string;
    searchPlaceholder?: string;
    virtualize?: boolean;
    virtualItemHeight?: number;
    virtualColumns?: number;
    virtualOverscan?: number;
    popoverMaxHeight?: number;
  }>(),
  { clearable: true, popoverMaxHeight: 348 },
);
const emit = defineEmits<{
  "update:modelValue": [value: PickerValue];
  select: [item: S];
  "update:searchText": [value: string];
}>();
defineSlots<{ option?(props: { item: T; selected: boolean }): unknown }>();

const inline = props.loadItems !== undefined;
// Одинаковая высота до и после включения окна исключает скачок уже
// видимых вариантов, когда приходит очередная страница.
const rowHeight = computed(() => props.virtualItemHeight ?? (inline ? 64 : 60));
const pickerId = `async-picker-${useId()}`;
const list = ref<HTMLElement>();
const trigger = ref<HTMLButtonElement>();
const searchInput = ref<HTMLInputElement>();
const sentinel = ref<HTMLElement>();
const open = ref(false);
const activeIndex = ref(-1);
const scrollTop = ref(0);
const viewportHeight = ref(360);
const loadedItemCount = ref(0);
const pageSize = useAdaptiveCursorPageSize({
  container: list,
  itemSelector: ".async-picker__option",
  itemCount: loadedItemCount,
  estimatedViewportHeight: 360,
  estimatedItemHeight: rowHeight.value,
  estimatedColumns: props.virtualColumns ?? 1,
  minimum: 6,
  maximum: 100,
});
let resizeObserver: ResizeObserver | undefined;
let popoverReady = false;
let keyboardFocusRequested = false;

const loader: AsyncEntityLoader<PickerEntry> = async (request) => {
  if (props.loadItems) {
    const page = await props.loadItems(request);
    return {
      items: page.items.map((item) => ({
        ...item,
        id: item.id,
        label: item.label,
        source: item,
      })),
      nextCursor: page.nextCursor,
      total: page.total,
    };
  }
  if (!props.loadPage) throw new Error("Async entity loader is required");
  const page = await props.loadPage(
    request.query.trim(),
    request.cursor,
    request.signal,
    request.pageSize,
  );
  return {
    items: page.items.map((item) => ({
      id: item.ref,
      label: item.title,
      description: item.description,
      disabled: item.disabled,
      disabledReason: item.disabledReason,
      meta: item.meta,
      tooltip: item.tooltip,
      source: item,
    })),
    nextCursor: page.nextPageToken,
    total: page.total,
  };
};

const {
  hasMore,
  nextCursor,
  initialLoading,
  items,
  total,
  loadMore,
  loadMoreError,
  loadingMore,
  phase,
  query,
  refresh,
  cancel,
} = useAsyncEntityCollection(loader, {
  debounceMs: props.debounceMs ?? 500,
  immediate: inline && !props.disabled,
  pageSize,
});
watch(
  () => items.value.length,
  (count) => {
    loadedItemCount.value = count;
  },
  { immediate: true },
);

const copy = computed<AsyncEntityPickerLabels>(
  () =>
    props.labels ?? {
      label: props.placeholder ?? "",
      searchPlaceholder: props.searchPlaceholder ?? "",
      loading: "",
      loadingMore: "",
      empty: "",
      error: "",
      retry: "",
    },
);
const popoverLabel = computed(
  () => props.triggerLabel ?? props.placeholder ?? copy.value.label,
);
const popoverSearchPrompt = computed(
  () =>
    props.searchPlaceholder ||
    copy.value.searchPlaceholder ||
    popoverLabel.value,
);
const selectedIds = computed<readonly string[]>(() => {
  if (Array.isArray(props.modelValue))
    return props.modelValue.filter(
      (id): id is string => typeof id === "string",
    );
  return typeof props.modelValue === "string" && props.modelValue
    ? [props.modelValue]
    : [];
});
const selectedOption = computed(() => {
  if (typeof props.modelValue !== "string" || !props.modelValue)
    return undefined;
  const entry = items.value.find((item) => item.id === props.modelValue);
  if (entry && isOption(entry.source)) return entry.source;
  return props.selected &&
    isOption(props.selected) &&
    props.selected.ref === props.modelValue
    ? props.selected
    : undefined;
});
const selectionNames = ref<Record<string, string>>({});
const multipleSelectionLabel = computed(() =>
  selectedIds.value
    .map((id) => {
      const supplied = props.selectedOptions?.find(
        (item) => isOption(item) && item.ref === id,
      );
      return (
        items.value.find((item) => item.id === id)?.label ??
        (supplied && isOption(supplied)
          ? supplied.title
          : selectionNames.value[id])
      );
    })
    .filter(Boolean)
    .slice(0, 2)
    .join(", "),
);
const activeDescendant = computed(() => {
  if (
    virtualized.value &&
    (activeIndex.value < virtualRange.value.startIndex ||
      activeIndex.value >= virtualRange.value.endIndex)
  )
    return undefined;
  const item = items.value[activeIndex.value];
  return item ? `${pickerId}-option-${item.id}` : undefined;
});
const infiniteScrollEnabled = computed(
  () =>
    (inline || open.value) &&
    !props.disabled &&
    !initialLoading.value &&
    !loadingMore.value &&
    !loadMoreError.value &&
    hasMore.value,
);
const virtualized = computed(() =>
  inline ? props.virtualize : items.value.length > 50,
);
const virtualRange = computed(() =>
  virtualWindow({
    itemCount: items.value.length,
    columns: props.virtualColumns ?? 1,
    itemHeight: rowHeight.value,
    scrollTop: scrollTop.value,
    viewportHeight: viewportHeight.value,
    overscan: props.virtualOverscan ?? 3,
  }),
);
const renderedItems = computed(() => {
  const range = virtualized.value
    ? virtualRange.value
    : {
        startIndex: 0,
        endIndex: items.value.length,
        paddingBefore: 0,
        paddingAfter: 0,
      };
  return items.value
    .slice(range.startIndex, range.endIndex)
    .map((item, offset) => ({ item, index: range.startIndex + offset }));
});

watch(items, (nextItems, previousItems) => {
  const previousActiveId = previousItems[activeIndex.value]?.id;
  const preservedIndex = previousActiveId
    ? nextItems.findIndex((item) => item.id === previousActiveId)
    : -1;
  activeIndex.value =
    preservedIndex >= 0
      ? preservedIndex
      : nextItems.findIndex((item) => !item.disabled);
});
watch(
  () => props.searchText,
  (value) => {
    if (value === undefined || value === query.value) return;
    query.value = value;
    if (!inline && !open.value) cancel();
  },
  { immediate: true },
);
function searchChanged(event: Event) {
  emit("update:searchText", (event.currentTarget as HTMLInputElement).value);
}
watch(query, () => {
  scrollTop.value = 0;
  if (list.value) list.value.scrollTop = 0;
});
watch(
  list,
  (element) => {
    resizeObserver?.disconnect();
    resizeObserver = undefined;
    if (!element) return;
    viewportHeight.value = element.clientHeight || viewportHeight.value;
    if (typeof ResizeObserver === "undefined") return;
    resizeObserver = new ResizeObserver(([entry]) => {
      if (entry) viewportHeight.value = entry.contentRect.height;
    });
    resizeObserver.observe(element);
  },
  { flush: "post" },
);
onScopeDispose(() => resizeObserver?.disconnect());
useCursorInfiniteScroll({
  cursor: nextCursor,
  root: list,
  sentinel,
  enabled: infiniteScrollEnabled,
  loadMore,
});

function isOption(
  value: AsyncEntityPickerItem | AsyncEntityOption,
): value is AsyncEntityOption {
  return "ref" in value && "title" in value;
}
function isSelected(item: PickerEntry): boolean {
  return selectedIds.value.includes(item.id);
}
function secondaryText(item: PickerEntry): string {
  // На узком экране конец подписи сокращается, а подсказка по наведению недоступна.
  return [...new Set([item.disabledReason, item.description, item.meta])]
    .filter((value): value is string => Boolean(value))
    .join(" · ");
}
function chooseInline(item: PickerEntry): void {
  if (props.disabled || item.disabled) return;
  if (props.multiple) {
    selectionNames.value[item.id] = item.label;
    const selection = new Set(selectedIds.value);
    if (selection.has(item.id)) selection.delete(item.id);
    else selection.add(item.id);
    emit("update:modelValue", [...selection]);
  } else emit("update:modelValue", isSelected(item) ? null : item.id);
  emit("select", item.source as S);
}
function chooseDropdown(item: PickerEntry): void {
  if (props.disabled || item.disabled) return;
  if (props.multiple) {
    chooseInline(item);
    return;
  }
  emit("update:modelValue", item.id);
  emit("select", item.source as S);
  close();
  void nextTick(() => trigger.value?.focus({ preventScroll: true }));
}
function moveActive(direction: 1 | -1): void {
  if (!items.value.length) return;
  const activeIsRendered =
    !virtualized.value ||
    (activeIndex.value >= virtualRange.value.startIndex &&
      activeIndex.value < virtualRange.value.endIndex);
  let index = activeIsRendered
    ? activeIndex.value
    : direction > 0
      ? virtualRange.value.startIndex - 1
      : Math.min(items.value.length, virtualRange.value.endIndex);
  for (let attempts = 0; attempts < items.value.length; attempts += 1) {
    index = (index + direction + items.value.length) % items.value.length;
    if (!items.value[index]?.disabled) {
      activeIndex.value = index;
      ensureIndexVisible(index);
      return;
    }
  }
}
function ensureIndexVisible(index: number): void {
  if (!virtualized.value || !list.value) {
    document
      .getElementById(activeDescendant.value ?? "")
      ?.scrollIntoView({ block: "nearest" });
    return;
  }
  const columns = Math.max(1, props.virtualColumns ?? 1);
  const itemHeight = Math.max(1, rowHeight.value);
  const row = Math.floor(index / columns);
  const itemTop = row * itemHeight;
  const itemBottom = itemTop + itemHeight;
  const viewportBottom = list.value.scrollTop + list.value.clientHeight;
  if (itemTop < list.value.scrollTop) list.value.scrollTop = itemTop;
  else if (itemBottom > viewportBottom)
    list.value.scrollTop = itemBottom - list.value.clientHeight;
  scrollTop.value = list.value.scrollTop;
  void nextTick(() =>
    document
      .getElementById(activeDescendant.value ?? "")
      ?.scrollIntoView({ block: "nearest" }),
  );
}
function handleListKeydown(event: KeyboardEvent, dropdown: boolean): void {
  if (props.disabled || event.isComposing) return;
  if (
    !(event.target instanceof HTMLInputElement) &&
    !(
      event.target instanceof HTMLElement &&
      event.target.getAttribute("role") === "option"
    )
  )
    return;
  if (event.key === "ArrowDown" || event.key === "ArrowUp") {
    event.preventDefault();
    moveActive(event.key === "ArrowDown" ? 1 : -1);
    if (!(event.target instanceof HTMLInputElement)) {
      void nextTick(() =>
        document
          .getElementById(activeDescendant.value ?? "")
          ?.focus({ preventScroll: true }),
      );
    }
    return;
  }
  if (event.key !== "Enter" || !activeDescendant.value) return;
  const item = items.value[activeIndex.value];
  if (!item) return;
  event.preventDefault();
  if (dropdown) chooseDropdown(item);
  else chooseInline(item);
}
function handleScroll(event: Event): void {
  const target = event.currentTarget;
  if (!(target instanceof HTMLElement)) return;
  scrollTop.value = target.scrollTop;
  viewportHeight.value = target.clientHeight || viewportHeight.value;
}
function close(): void {
  popoverReady = false;
  keyboardFocusRequested = false;
  open.value = false;
  scrollTop.value = 0;
  activeIndex.value = -1;
  cancel();
}
function clear(): void {
  if (props.disabled) return;
  emit("update:modelValue", props.multiple ? [] : null);
  void nextTick(() => (inline ? searchInput.value : trigger.value)?.focus());
}
function handlePopoverOpen(value: boolean): void {
  if (props.disabled) {
    close();
    return;
  }
  if (value === open.value) return;
  popoverReady = false;
  open.value = value;
  if (value) {
    refresh();
  } else {
    close();
  }
}
function handleTriggerArrowDown(): void {
  handlePopoverOpen(true);
  if (!open.value || props.disabled) return;
  if (popoverReady) searchInput.value?.focus();
  else keyboardFocusRequested = true;
}
function handlePopoverReady(): void {
  if (!open.value || props.disabled) return;
  popoverReady = true;
  if (!keyboardFocusRequested) return;
  keyboardFocusRequested = false;
  searchInput.value?.focus();
}
watch(
  () => props.disabled,
  (disabled) => {
    if (disabled) close();
    else if (inline) refresh();
  },
);
watch(
  () => [props.contextKey, props.loadPage, props.loadItems] as const,
  (current, previous) => {
    const changedContext = current[0] !== previous[0];
    cancel(true);
    activeIndex.value = -1;
    scrollTop.value = 0;
    if (list.value) list.value.scrollTop = 0;
    if (changedContext) {
      selectionNames.value = {};
      query.value = "";
      emit("update:modelValue", props.multiple ? [] : null);
    }
    if ((inline || open.value) && !props.disabled) refresh();
    else cancel();
  },
  { flush: "sync" },
);
</script>

<template>
  <section
    v-if="inline"
    class="async-picker async-picker--inline"
    :aria-label="copy.label"
    :aria-busy="initialLoading || loadingMore"
  >
    <label class="async-picker__search"
      ><Search :size="16" aria-hidden="true" /><span class="sr-only">{{
        copy.label
      }}</span
      ><input
        ref="searchInput"
        v-model="query"
        :maxlength="maxSearchLength"
        @input="searchChanged"
        :id="`${pickerId}-search`"
        :name="`${pickerId}-search`"
        type="search"
        :placeholder="copy.searchPlaceholder"
        :disabled="disabled"
        role="combobox"
        :aria-controls="`${pickerId}-listbox`"
        :aria-activedescendant="activeDescendant"
        aria-expanded="true"
        aria-haspopup="listbox"
        aria-autocomplete="list"
        @keydown="handleListKeydown($event, false)" /><button
        v-if="clearable !== false && selectedIds.length"
        class="icon-button"
        type="button"
        :disabled="disabled"
        :title="$t('common.clearSelection')"
        :aria-label="$t('common.clearSelection')"
        @click="clear"
      >
        <X :size="16" /></button
    ></label>
    <div
      :id="`${pickerId}-listbox`"
      ref="list"
      class="async-picker__options"
      role="listbox"
      :aria-multiselectable="multiple || undefined"
      @scroll.passive="handleScroll"
      @keydown="handleListKeydown($event, false)"
    >
      <div
        v-if="phase === 'initial-loading'"
        class="async-picker__state"
        role="status"
      >
        <LoaderCircle
          class="async-picker__spin"
          :size="20"
          aria-hidden="true"
        />{{ copy.loading }}
      </div>
      <div
        v-else-if="phase === 'error'"
        class="async-picker__state async-picker__state--error"
        role="alert"
      >
        <CircleAlert :size="20" aria-hidden="true" /><span>{{
          copy.error
        }}</span
        ><button type="button" class="async-picker__retry" @click="refresh">
          <RefreshCw :size="15" aria-hidden="true" />{{ copy.retry }}
        </button>
      </div>
      <div
        v-else-if="phase === 'empty'"
        class="async-picker__state"
        role="status"
      >
        <Search :size="20" aria-hidden="true" />{{ copy.empty }}
      </div>
      <template v-else>
        <div
          v-if="virtualized && virtualRange.paddingBefore > 0"
          class="async-picker__virtual-spacer"
          :style="{ height: `${virtualRange.paddingBefore}px` }"
          aria-hidden="true"
        />
        <div class="async-picker__virtual-items">
          <button
            v-for="entry in renderedItems"
            :id="`${pickerId}-option-${entry.item.id}`"
            :key="entry.item.id"
            type="button"
            class="async-picker__option"
            :class="{
              'async-picker__option--active': entry.index === activeIndex,
              'async-picker__option--selected': isSelected(entry.item),
            }"
            role="option"
            tabindex="-1"
            :aria-posinset="entry.index + 1"
            :aria-setsize="total ?? (hasMore ? -1 : items.length)"
            :aria-selected="isSelected(entry.item)"
            :disabled="disabled || entry.item.disabled"
            @mouseenter="activeIndex = entry.index"
            @focus="activeIndex = entry.index"
            @click="chooseInline(entry.item)"
          >
            <slot
              name="option"
              :item="entry.item.source as T"
              :selected="isSelected(entry.item)"
              ><span
                class="async-picker__option-copy"
                :class="{
                  'async-picker__option-copy--single': !secondaryText(
                    entry.item,
                  ),
                }"
                ><strong>{{ entry.item.label }}</strong
                ><small v-if="secondaryText(entry.item)">{{
                  secondaryText(entry.item)
                }}</small></span
              ></slot
            ><Check
              v-if="isSelected(entry.item)"
              :size="17"
              aria-hidden="true"
            />
          </button>
        </div>
        <div
          v-if="virtualized && virtualRange.paddingAfter > 0"
          class="async-picker__virtual-spacer"
          :style="{ height: `${virtualRange.paddingAfter}px` }"
          aria-hidden="true"
        />
        <div ref="sentinel" class="async-picker__sentinel" aria-hidden="true" />
        <div
          v-if="loadingMore"
          class="async-picker__state async-picker__state--more"
          role="status"
        >
          <LoaderCircle
            class="async-picker__spin"
            :size="16"
            aria-hidden="true"
          />{{ copy.loadingMore }}
        </div>
        <div
          v-else-if="loadMoreError"
          class="async-picker__more async-picker__more--error"
          role="alert"
        >
          <CircleAlert :size="16" aria-hidden="true" />
          <span>{{ copy.error }}</span>
          <button type="button" class="async-picker__retry" @click="loadMore">
            <RefreshCw :size="15" aria-hidden="true" />
            {{ copy.retry }}
          </button>
        </div>
      </template>
    </div>
  </section>
  <div v-else class="async-picker">
    <DismissiblePopover
      :open="open"
      :ariaLabel="popoverLabel"
      role="dialog"
      placement="bottom-start"
      width="lg"
      block
      contained
      :max-height="popoverMaxHeight"
      @update:open="handlePopoverOpen"
      @ready="handlePopoverReady"
    >
      <template #trigger="{ toggle, attrs }">
        <div class="async-picker__trigger-row">
          <button
            ref="trigger"
            v-bind="attrs"
            class="async-picker__trigger"
            type="button"
            :aria-label="popoverLabel"
            :aria-describedby="
              (multiple && selectedIds.length) || selectedOption
                ? `${pickerId}-selection`
                : undefined
            "
            :disabled="disabled"
            @click="toggle"
            @keydown.down.prevent="handleTriggerArrowDown"
          >
            <span
              v-if="multiple && selectedIds.length"
              :id="`${pickerId}-selection`"
              class="async-picker__selection"
              :title="multipleSelectionLabel"
              ><strong>{{
                $t("common.selectedCount", { count: selectedIds.length })
              }}</strong></span
            >
            <span
              v-else-if="selectedOption"
              :id="`${pickerId}-selection`"
              class="async-picker__selection"
              :title="selectedOption.title"
              ><strong>{{ selectedOption.title }}</strong></span
            ><span v-else class="async-picker__placeholder">{{
              placeholder ?? triggerLabel
            }}</span
            ><ChevronDown :size="17" aria-hidden="true" />
          </button>
          <button
            v-if="clearable !== false && selectedIds.length"
            class="icon-button"
            type="button"
            :disabled="disabled"
            :title="$t('common.clearSelection')"
            :aria-label="$t('common.clearSelection')"
            @click="clear"
          >
            <X :size="16" />
          </button>
        </div>
      </template>
      <section
        class="async-picker__popover"
        @keydown="handleListKeydown($event, true)"
      >
        <label class="async-picker__search"
          ><Search :size="16" aria-hidden="true" /><span class="sr-only">{{
            popoverSearchPrompt
          }}</span
          ><input
            ref="searchInput"
            v-model="query"
            :maxlength="maxSearchLength"
            @input="searchChanged"
            :id="`${pickerId}-search`"
            :name="`${pickerId}-search`"
            type="search"
            :placeholder="popoverSearchPrompt"
            role="combobox"
            :aria-controls="`${pickerId}-listbox`"
            :aria-activedescendant="activeDescendant"
            aria-autocomplete="list"
            aria-expanded="true"
            aria-haspopup="listbox"
        /></label>
        <div
          :id="`${pickerId}-listbox`"
          ref="list"
          class="async-picker__options"
          role="listbox"
          :aria-multiselectable="multiple || undefined"
          :aria-busy="initialLoading || loadingMore"
          @scroll.passive="handleScroll"
        >
          <div
            v-if="phase === 'initial-loading'"
            class="async-picker__state"
            role="status"
          >
            <LoaderCircle
              class="async-picker__spin"
              :size="18"
              aria-hidden="true"
            />{{ copy.loading || $t("common.loading") }}
          </div>
          <div
            v-else-if="phase === 'error'"
            class="async-picker__state async-picker__state--error"
            role="alert"
          >
            <span>{{ copy.error || $t("errors.default") }}</span
            ><button class="button" type="button" @click="refresh">
              {{ copy.retry || $t("common.retry") }}
            </button>
          </div>
          <div
            v-else-if="phase === 'empty'"
            class="async-picker__state"
            role="status"
          >
            {{ copy.empty || $t("common.empty") }}
          </div>
          <template v-else>
            <div
              v-if="virtualized && virtualRange.paddingBefore"
              class="async-picker__virtual-spacer"
              aria-hidden="true"
              :style="{ height: `${virtualRange.paddingBefore}px` }"
            />
            <button
              v-for="{ item, index } in renderedItems"
              :style="{ height: `${rowHeight}px` }"
              :aria-posinset="index + 1"
              :aria-setsize="total ?? (hasMore ? -1 : items.length)"
              :id="`${pickerId}-option-${item.id}`"
              :key="item.id"
              class="async-picker__option"
              :class="{
                'async-picker__option--active': index === activeIndex,
                'async-picker__option--selected': isSelected(item),
              }"
              type="button"
              role="option"
              tabindex="-1"
              :aria-selected="isSelected(item)"
              :disabled="disabled || item.disabled"
              :title="item.disabledReason || item.tooltip"
              @mouseenter="activeIndex = index"
              @focus="activeIndex = index"
              @click="chooseDropdown(item)"
            >
              <span
                class="async-picker__option-copy"
                :class="{
                  'async-picker__option-copy--single': !secondaryText(item),
                }"
                ><strong>{{ item.label }}</strong
                ><small v-if="secondaryText(item)">{{
                  secondaryText(item)
                }}</small></span
              >
              <Check v-if="isSelected(item)" :size="17" aria-hidden="true" />
            </button>
            <div
              v-if="virtualized && virtualRange.paddingAfter"
              class="async-picker__virtual-spacer"
              aria-hidden="true"
              :style="{ height: `${virtualRange.paddingAfter}px` }"
            />
            <div
              ref="sentinel"
              class="async-picker__sentinel"
              aria-hidden="true"
            />
            <div
              v-if="loadingMore"
              class="async-picker__state async-picker__state--more"
              role="status"
            >
              <LoaderCircle
                class="async-picker__spin"
                :size="17"
                aria-hidden="true"
              />{{ $t("common.loading") }}
            </div>
            <div
              v-else-if="loadMoreError"
              class="async-picker__more async-picker__more--error"
              role="alert"
            >
              <CircleAlert :size="16" aria-hidden="true" />
              <span>{{ $t("common.error") }}</span>
              <button
                type="button"
                class="async-picker__retry"
                @click="loadMore"
              >
                <RefreshCw :size="15" aria-hidden="true" />
                {{ $t("common.retry") }}
              </button>
            </div>
          </template>
        </div>
        <footer class="async-picker__footer">
          {{
            total === undefined
              ? $t("runtime.pickerShown", { count: items.length })
              : $t("runtime.pickerTotal", { count: items.length, total })
          }}
        </footer>
      </section>
    </DismissiblePopover>
  </div>
</template>

<style scoped>
.async-picker {
  width: 100%;
  min-width: 0;
  max-width: 100%;
}
.async-picker--inline {
  display: flex;
  min-height: 220px;
  flex-direction: column;
  overflow: hidden;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
}
.async-picker__trigger {
  display: flex;
  width: 100%;
  height: var(--control-height, 32px);
  min-height: var(--control-height, 32px);
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 6px 9px;
  border: 1px solid var(--border-strong);
  border-radius: 7px;
  background: var(--surface);
  color: var(--text);
  text-align: left;
  cursor: pointer;
}
.async-picker__trigger-row {
  display: flex;
  width: 100%;
  align-items: center;
  gap: 4px;
  min-width: 0;
}
.async-picker__trigger-row > .async-picker__trigger {
  min-width: 0;
  flex: 1;
}
.async-picker__selection,
.async-picker__option-copy {
  display: grid;
  min-width: 0;
  flex: 1;
  gap: 3px;
}
.async-picker__selection strong,
.async-picker__placeholder {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.async-picker__placeholder,
.async-picker__footer,
.async-picker__option small {
  color: var(--text-secondary);
}
.async-picker__trigger > svg {
  flex: 0 0 auto;
}
.async-picker__popover {
  display: flex;
  width: 100%;
  min-height: 0;
  max-height: inherit;
  flex-direction: column;
  overflow: hidden;
}
.async-picker__search {
  display: flex;
  min-height: 42px;
  align-items: center;
  gap: 8px;
  padding: 0 12px;
  border-bottom: 1px solid var(--border);
  color: var(--muted);
}
.async-picker__search input {
  width: 100%;
  min-width: 0;
  border: 0;
  outline: 0;
  background: transparent;
  color: var(--text);
}
.async-picker__options {
  min-height: 0;
  flex: 1;
  overflow-y: auto;
  overscroll-behavior: contain;
}
.async-picker--inline .async-picker__options {
  min-height: 170px;
}
.async-picker__option {
  display: flex;
  width: 100%;
  min-height: 54px;
  align-items: center;
  gap: 10px;
  padding: 9px 12px;
  border: 0;
  border-bottom: 1px solid var(--hairline);
  background: transparent;
  color: var(--text);
  text-align: left;
  cursor: pointer;
  overflow: hidden;
}
.async-picker__virtual-items {
  min-width: 0;
}
.async-picker__virtual-spacer {
  width: 100%;
  pointer-events: none;
}
.async-picker__option:hover,
.async-picker__option--active {
  background: var(--panel);
}
.async-picker__option--selected {
  box-shadow: inset 3px 0 var(--accent);
  background: var(--accent-soft);
}
.async-picker__option:disabled {
  cursor: not-allowed;
  color: var(--text-secondary);
  opacity: 1;
}
.async-picker__option-copy strong {
  display: -webkit-box;
  overflow: hidden;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 1;
  overflow-wrap: anywhere;
}
.async-picker__option-copy small {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.async-picker__option-copy--single strong {
  -webkit-line-clamp: 2;
}
.async-picker__state {
  display: flex;
  min-height: 110px;
  align-items: center;
  justify-content: center;
  flex-direction: column;
  gap: 10px;
  padding: 16px;
  color: var(--text-secondary);
  text-align: center;
}
.async-picker__state--more {
  min-height: 40px;
  flex-direction: row;
}
.async-picker__state--error {
  color: var(--danger);
}
.async-picker__retry {
  display: inline-flex;
  min-height: 32px;
  align-items: center;
  gap: 6px;
  padding: 0 10px;
  border: 1px solid var(--border-strong);
  border-radius: 6px;
  background: var(--surface);
  color: var(--text);
  cursor: pointer;
}
.async-picker__footer {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  padding: 8px 12px;
  border-top: 1px solid var(--border);
  font-size: 0.8rem;
}
.async-picker__sentinel {
  height: 1px;
}
.async-picker__more {
  display: flex;
  min-height: 40px;
  align-items: center;
  justify-content: center;
  gap: 8px;
  color: var(--text-secondary);
  font-size: 12px;
}
.async-picker__more--error {
  flex-wrap: wrap;
  padding: 6px 12px;
  color: var(--danger);
}
.async-picker__spin {
  animation: async-picker-spin 0.9s linear infinite;
}
@keyframes async-picker-spin {
  to {
    transform: rotate(360deg);
  }
}
@media (prefers-reduced-motion: reduce) {
  .async-picker__spin {
    animation: none;
  }
}
</style>
