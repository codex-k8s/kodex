import {
  computed,
  onScopeDispose,
  ref,
  shallowRef,
  toValue,
  watch,
  type MaybeRefOrGetter,
  type Ref,
} from "vue";
import { AppProblem } from "@/shared/api/problem";

export interface AsyncEntityPickerItem {
  id: string;
  label: string;
  description?: string;
  disabled?: boolean;
}

export interface AsyncEntityLoadRequest {
  query: string;
  cursor?: string;
  pageSize?: number;
  signal: AbortSignal;
}

export interface AsyncEntityPage<T extends AsyncEntityPickerItem> {
  items: readonly T[];
  nextCursor?: string | null;
  total?: number;
}

export type AsyncEntityLoader<T extends AsyncEntityPickerItem> = (
  request: AsyncEntityLoadRequest,
) => Promise<AsyncEntityPage<T>>;

export type AsyncEntityPickerPhase =
  | "initial-loading"
  | "ready"
  | "empty"
  | "error";

export interface AsyncEntityCollectionOptions {
  debounceMs?: number;
  immediate?: boolean;
  pageSize?: MaybeRefOrGetter<number>;
}

export interface VirtualWindow {
  startIndex: number;
  endIndex: number;
  paddingBefore: number;
  paddingAfter: number;
}

export function virtualWindow(options: {
  itemCount: number;
  columns?: number;
  itemHeight: number;
  scrollTop: number;
  viewportHeight: number;
  overscan?: number;
}): VirtualWindow {
  const itemCount = Math.max(0, Math.floor(options.itemCount));
  const columns = Math.max(1, Math.floor(options.columns ?? 1));
  const itemHeight = Math.max(1, options.itemHeight);
  const rowCount = Math.ceil(itemCount / columns);
  const overscan = Math.max(0, Math.floor(options.overscan ?? 2));
  const firstVisibleRow = Math.min(
    Math.max(0, rowCount - 1),
    Math.floor(Math.max(0, options.scrollTop) / itemHeight),
  );
  const visibleRowCount = Math.max(
    1,
    Math.ceil(Math.max(0, options.viewportHeight) / itemHeight),
  );
  const startRow = Math.max(0, firstVisibleRow - overscan);
  const endRow = Math.min(
    rowCount,
    firstVisibleRow + visibleRowCount + overscan,
  );

  return {
    startIndex: Math.min(itemCount, startRow * columns),
    endIndex: Math.min(itemCount, endRow * columns),
    paddingBefore: startRow * itemHeight,
    paddingAfter: Math.max(0, (rowCount - endRow) * itemHeight),
  };
}

function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === "AbortError";
}
function isObject(value: unknown): boolean {
  return value !== null && typeof value === "object";
}

function mergePage<T extends AsyncEntityPickerItem>(
  current: readonly T[],
  incoming: readonly T[],
): T[] {
  const result = [...current];
  const ids = new Set(result.map((item) => item.id));
  for (const item of incoming) {
    if (
      !isObject(item) ||
      typeof item.id !== "string" ||
      !item.id ||
      ids.has(item.id) ||
      typeof item.label !== "string"
    )
      throw new Error("Invalid or duplicate catalog item");
    ids.add(item.id);
    result.push(item);
  }
  return result;
}

export function useAsyncEntityCollection<T extends AsyncEntityPickerItem>(
  loader: AsyncEntityLoader<T>,
  options: AsyncEntityCollectionOptions = {},
) {
  const query = ref("");
  const items = shallowRef<T[]>([]);
  const total = ref<number>();
  const nextCursor = ref<string | null>(null);
  const initialLoading = ref(false);
  const loadingMore = ref(false);
  const error = shallowRef<unknown>();
  const hasLoaded = ref(false);
  const debounceMs = Math.max(0, options.debounceMs ?? 500);
  const cursors = new Set<string>();

  let generation = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let controller: AbortController | undefined;
  let disposed = false;

  const phase = computed<AsyncEntityPickerPhase>(() => {
    if (initialLoading.value) return "initial-loading";
    if (error.value !== undefined && items.value.length === 0) return "error";
    if (hasLoaded.value && items.value.length === 0) return "empty";
    return "ready";
  });
  const hasMore = computed(() => nextCursor.value !== null);
  const loadMoreError = computed(
    () => error.value !== undefined && items.value.length > 0,
  );

  function cancelPending(): void {
    if (timer) clearTimeout(timer);
    timer = undefined;
    controller?.abort();
    controller = undefined;
  }

  async function loadPage(
    append: boolean,
    expectedGeneration: number,
    preserveItems = false,
  ) {
    if (disposed || expectedGeneration !== generation) return;
    if (append) loadingMore.value = true;
    else initialLoading.value = true;
    error.value = undefined;
    const requestController = new AbortController();
    controller = requestController;

    try {
      const page = await loader({
        query: query.value,
        cursor: append ? (nextCursor.value ?? undefined) : undefined,
        ...(options.pageSize
          ? { pageSize: Math.max(1, Math.floor(toValue(options.pageSize))) }
          : {}),
        signal: requestController.signal,
      });
      if (requestController.signal.aborted || expectedGeneration !== generation)
        return;
      if (!isObject(page) || !Array.isArray(page.items))
        throw new Error("Invalid catalog page");
      if (
        page.total !== undefined &&
        (typeof page.total !== "number" ||
          !Number.isSafeInteger(page.total) ||
          page.total < page.items.length)
      )
        throw new Error("Invalid catalog total");
      const cursor = page.nextCursor === "" ? null : (page.nextCursor ?? null);
      if (
        cursor !== null &&
        (typeof cursor !== "string" || cursors.has(cursor))
      )
        throw new Error("Repeated or invalid catalog cursor");
      const merged = mergePage<T>(
        append ? items.value : [],
        page.items as readonly T[],
      );
      if (page.total !== undefined && page.total < merged.length)
        throw new AppProblem({
          status: 412,
          code: "VERSION_MISMATCH",
          kind: "conflict",
          retryable: true,
        });
      if (cursor) cursors.add(cursor);
      items.value = merged;
      total.value = page.total;
      nextCursor.value = cursor;
      hasLoaded.value = true;
    } catch (loadError) {
      if (
        requestController.signal.aborted ||
        expectedGeneration !== generation ||
        isAbortError(loadError)
      )
        return;
      if (
        append &&
        loadError instanceof AppProblem &&
        loadError.status === 412
      ) {
        schedule(0);
        return;
      }
      error.value = loadError;
      if (
        preserveItems &&
        loadError instanceof AppProblem &&
        ["unauthorized", "forbidden", "not-found"].includes(loadError.kind)
      ) {
        items.value = [];
        total.value = undefined;
        nextCursor.value = null;
      }
      hasLoaded.value = true;
    } finally {
      if (expectedGeneration === generation) {
        initialLoading.value = false;
        loadingMore.value = false;
      }
      if (controller === requestController) controller = undefined;
    }
  }

  function schedule(delay = debounceMs, preserveItems = false): void {
    cancelPending();
    generation += 1;
    cursors.clear();
    const expectedGeneration = generation;
    if (!preserveItems) {
      items.value = [];
      total.value = undefined;
    }
    nextCursor.value = null;
    error.value = undefined;
    hasLoaded.value = false;
    initialLoading.value = true;
    timer = setTimeout(() => {
      timer = undefined;
      void loadPage(false, expectedGeneration, preserveItems);
    }, delay);
  }

  function refresh(): void {
    schedule(0);
  }

  function refreshPreservingItems(): void {
    schedule(0, true);
  }

  function applySnapshot(page: AsyncEntityPage<T>): void {
    if (disposed || !isObject(page) || !Array.isArray(page.items)) return;
    cancelPending();
    generation += 1;
    cursors.clear();
    const snapshotItems = mergePage<T>([], page.items);
    if (
      page.total !== undefined &&
      (!Number.isSafeInteger(page.total) || page.total < snapshotItems.length)
    )
      throw new Error("Invalid catalog snapshot total");
    const cursor = page.nextCursor === "" ? null : (page.nextCursor ?? null);
    if (cursor !== null && typeof cursor !== "string")
      throw new Error("Invalid catalog snapshot cursor");
    if (cursor) cursors.add(cursor);
    items.value = snapshotItems;
    total.value = page.total;
    nextCursor.value = cursor;
    error.value = undefined;
    initialLoading.value = false;
    loadingMore.value = false;
    hasLoaded.value = true;
  }

  function upsert(value: T): void {
    if (!isObject(value) || typeof value.id !== "string" || !value.id)
      throw new Error("Invalid catalog item");
    const index = items.value.findIndex((item) => item.id === value.id);
    items.value =
      index < 0
        ? [...items.value, value]
        : items.value.map((item, itemIndex) =>
            itemIndex === index ? value : item,
          );
  }

  function remove(id: string): void {
    items.value = items.value.filter((item) => item.id !== id);
  }

  function cancel(clearSnapshot = false): void {
    generation += 1;
    cancelPending();
    initialLoading.value = false;
    loadingMore.value = false;
    nextCursor.value = null;
    cursors.clear();
    error.value = undefined;
    if (clearSnapshot) {
      items.value = [];
      total.value = undefined;
      hasLoaded.value = false;
    }
  }

  async function loadMore(): Promise<void> {
    if (
      disposed ||
      initialLoading.value ||
      loadingMore.value ||
      nextCursor.value === null
    )
      return;
    await loadPage(true, generation);
  }

  const stopQueryWatch = watch(query, () => schedule(), {
    flush: "sync",
    immediate: options.immediate ?? true,
  });

  function dispose(): void {
    disposed = true;
    generation += 1;
    stopQueryWatch();
    cancelPending();
  }

  onScopeDispose(dispose);

  return {
    error,
    hasMore,
    initialLoading,
    items,
    total,
    loadMore,
    loadMoreError,
    loadingMore,
    nextCursor,
    phase,
    query,
    refresh,
    refreshPreservingItems,
    applySnapshot,
    upsert,
    remove,
    cancel,
  };
}

export function nearScrollEnd(
  element: Pick<HTMLElement, "clientHeight" | "scrollHeight" | "scrollTop">,
  threshold = 96,
): boolean {
  return (
    element.scrollHeight - element.scrollTop - element.clientHeight <= threshold
  );
}

export function createCursorIntersectionHandler(
  enabled: () => boolean,
  loadMore: () => void | Promise<void>,
): IntersectionObserverCallback {
  return (entries) => {
    if (!enabled() || !entries.some((entry) => entry.isIntersecting)) return;
    void loadMore();
  };
}

export interface CursorInfiniteScrollOptions {
  root?: Ref<HTMLElement | null | undefined>;
  sentinel: Ref<Element | null | undefined>;
  enabled: MaybeRefOrGetter<boolean>;
  contextKey?: MaybeRefOrGetter<string>;
  cursor?: MaybeRefOrGetter<string | null | undefined>;
  loadMore: () => void | Promise<void>;
  rootMargin?: string;
}

// На узком экране таблица может растянуться на всю высоту, а прокрутка
// переходит к диалогу. Корень с overflow:visible видит сразу все страницы.
function cursorScrollRoot(
  sentinel: Element,
  root?: Element | null,
): Element | null {
  // Без явной привязки начинаем от маркера. У корня viewport отступ
  // подгрузки не охватывает область, обрезанную вложенной прокруткой.
  if (root && !root.contains(sentinel)) return null;
  const start = root ?? sentinel.parentElement;
  if (!start) return null;
  const view = sentinel.ownerDocument.defaultView;
  if (!view) return root ?? null;
  for (
    let node: Element | null = start;
    node && node !== sentinel.ownerDocument.body;
    node = node.parentElement
  ) {
    if (
      ["auto", "scroll", "overlay"].includes(
        view.getComputedStyle(node).overflowY,
      )
    )
      return node;
  }
  return null;
}

export function useCursorInfiniteScroll(
  options: CursorInfiniteScrollOptions,
): void {
  let observer: IntersectionObserver | undefined;
  let observerEpoch = 0;
  let observedView: Window | null = null;
  function onResize(): void {
    const target = options.sentinel.value;
    if (
      target &&
      observer &&
      cursorScrollRoot(target, options.root?.value) !== observer.root
    )
      reconnect();
  }
  // После отказа повторяет запрос только явное действие пользователя.
  // Смена busy/enabled не должна заново открывать использованную страницу.
  const requested = new Set<string>();
  const stopReset = watch(
    [() => toValue(options.contextKey), () => !!toValue(options.cursor)],
    () => {
      requested.clear();
      disconnect();
    },
    { flush: "sync" },
  );

  function disconnect(): void {
    observerEpoch += 1;
    observedView?.removeEventListener("resize", onResize);
    observedView = null;
    observer?.disconnect();
    observer = undefined;
  }

  function reconnect(): void {
    disconnect();
    const sentinel = options.sentinel.value;
    const cursor = toValue(options.cursor);
    if (options.cursor !== undefined && (!cursor || requested.has(cursor)))
      return;
    if (
      typeof IntersectionObserver === "undefined" ||
      !sentinel ||
      !toValue(options.enabled)
    )
      return;
    const observerRoot = cursorScrollRoot(sentinel, options.root?.value);
    if (options.root?.value || sentinel.parentElement) {
      observedView = sentinel.ownerDocument.defaultView;
      observedView?.addEventListener("resize", onResize);
    }
    const epoch = observerEpoch;
    const onIntersection = createCursorIntersectionHandler(
      () =>
        toValue(options.enabled) &&
        cursor === toValue(options.cursor) &&
        (!cursor || !requested.has(cursor)),
      () => {
        if (cursor) requested.add(cursor);
        return options.loadMore();
      },
    );
    observer = new IntersectionObserver(
      (entries, currentObserver) => {
        if (epoch === observerEpoch) onIntersection(entries, currentObserver);
      },
      {
        root: observerRoot,
        rootMargin: options.rootMargin ?? "0px 0px 120px",
      },
    );
    observer.observe(sentinel);
  }

  const stopWatch = watch(
    () => [
      options.root?.value,
      options.sentinel.value,
      toValue(options.enabled),
      toValue(options.contextKey),
      toValue(options.cursor),
    ],
    reconnect,
    { flush: "post", immediate: true },
  );

  onScopeDispose(() => {
    stopWatch();
    stopReset();
    disconnect();
  });
}

export interface AsyncEntityOption {
  ref: string;
  title: string;
  description?: string;
  meta?: string;
  tooltip?: string;
  disabled?: boolean;
  disabledReason?: string;
}

export interface AsyncEntityOptionPage {
  items: AsyncEntityOption[];
  nextPageToken?: string;
  total?: number;
}
