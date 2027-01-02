import { computed, onScopeDispose, ref, shallowRef, watch } from "vue";
import { listRuns } from "@/shared/api/generated/openapi/sdk.gen";
import type { LogicalWork } from "@/shared/api/generated/openapi/types.gen";
import { requestSignal } from "@/shared/api/client";
import { AppProblem, asProblem, unwrap } from "@/shared/api/problem";
import { waitForRead } from "@/shared/api/read-retry";
import { runPath } from "@/shared/routes";
import { runFilterStates, type RunFilter } from "./model";

export interface LogicalWorkScope {
  projectRef?: string;
  mineOnly?: boolean;
  query?: string;
  filter?: RunFilter;
}

export interface LogicalWorkPage {
  items: LogicalWork[];
  total: number;
  nextPageToken?: string;
}

export function logicalWorkPath(
  work: Pick<LogicalWork, "rootRunRef" | "projectRef">,
  sessionRef?: string,
  chat = false,
): string {
  const path = runPath(work.rootRunRef, work.projectRef);
  if (sessionRef)
    return `${path}?chat=1&sessionRef=${encodeURIComponent(sessionRef)}`;
  return chat ? `${path}?chat=1` : path;
}

// В каталоге отображаются только авторитетные работы, сгруппированные до поиска и пагинации.
export async function loadLogicalWorkPage(
  scope: LogicalWorkScope,
  pageSize: number,
  pageToken: string | undefined,
  signal: AbortSignal,
): Promise<LogicalWorkPage> {
  const states = runFilterStates(scope.filter ?? "ALL");
  const response = await unwrap(
    listRuns({
      query: {
        projectRef: scope.projectRef,
        query: scope.query || undefined,
        states,
        logicalWorksOnly: true,
        mineOnly: scope.mineOnly || undefined,
        pageSize,
        pageToken,
      },
      signal: requestSignal(signal),
    }),
  );
  const { works, total, nextPageToken } = response.data;
  if (
    !Array.isArray(works) ||
    !Number.isSafeInteger(total) ||
    total < works.length ||
    new Set(works.map((work) => work.rootRunRef)).size !== works.length ||
    (scope.projectRef &&
      works.some((work) => work.projectRef !== scope.projectRef)) ||
    works.some(
      (work) =>
        !Array.isArray(work.sessions) ||
        new Set(work.sessions.map((session) => session.sessionRef)).size !==
          work.sessions.length,
    )
  )
    throw invalidLogicalWorkPage();
  return { items: works, total, nextPageToken };
}

function invalidLogicalWorkPage(): AppProblem {
  return new AppProblem({
    status: 502,
    code: "INVALID_LOGICAL_WORK_PAGE",
    retryable: true,
    kind: "unavailable",
  });
}

function workRunRefs(work: LogicalWork): string[] {
  return [
    work.rootRunRef,
    ...work.executionRootRefs,
    ...work.sessions.map((session) => session.runRef),
  ];
}

export function useLogicalWorks(
  owner: () => string,
  scope: () => LogicalWorkScope,
  pageSize: () => number,
  read = loadLogicalWorkPage,
  denied?: ReadonlySet<string>,
  recheck?: (ref: string, signal: AbortSignal) => void,
  recoverInitial?: (
    issue: AppProblem,
    signal: AbortSignal,
    read: () => Promise<void>,
  ) => void,
) {
  const items = shallowRef<LogicalWork[]>([]);
  const total = ref<number>();
  const nextPageToken = ref<string>();
  const loading = ref(false);
  const loadingMore = ref(false);
  const problem = shallowRef<AppProblem>();
  const ready = ref(false);
  let currentRequest: AbortController | undefined;
  // Сверка запуска относится к владельцу и фильтрам каталога.
  // Смена курсора и фоновое обновление списка не прерывают чтение графа.
  let checks: AbortController | undefined;
  let refreshTimer: ReturnType<typeof setTimeout> | undefined;
  let deferred = false;
  let deferredWindow = 0;
  let cursorPageSize: number | undefined;

  function clear(): void {
    deferred = false;
    deferredWindow = 0;
    currentRequest?.abort();
    checks?.abort();
    checks = undefined;
    clearTimeout(refreshTimer);
    refreshTimer = undefined;
    items.value = [];
    total.value = undefined;
    nextPageToken.value = undefined;
    cursorPageSize = undefined;
    ready.value = false;
    problem.value = undefined;
    loading.value = false;
    loadingMore.value = false;
  }

  // В фоне поиск по прямой ссылке и прокрутка могут запросить ещё страницу.
  // Запоминаем только размер окна. При показе проверяем доступ с первой
  // страницы, не продолжаем старый курсор и не дублируем обновление от сокета.
  function deferWindow(minimum = items.value.length + pageSize()): void {
    deferredWindow = Math.max(deferredWindow, minimum);
    invalidate();
  }

  async function load(
    more: boolean,
    keepWindow = false,
    explicit = false,
  ): Promise<void> {
    const requestOwner = owner();
    if (
      !requestOwner ||
      (more &&
        (deferredWindow > 0 ||
          loading.value ||
          loadingMore.value ||
          !nextPageToken.value))
    )
      return;
    if (more && hidden()) {
      deferWindow();
      return;
    }
    currentRequest?.abort();
    const request = new AbortController();
    currentRequest = request;
    // Только список, запрошенный после отказа, может стать поводом для
    // сверки. Фоновые обновления одной и той же строки её не повторяют.
    const candidates = new Set(denied);
    if (candidates.size && !explicit) {
      for (const work of items.value) {
        for (const ref of workRunRefs(work)) candidates.delete(ref);
      }
    }
    const selection = scope();
    const token = more ? nextPageToken.value : undefined;
    const selectionKey = JSON.stringify(selection);
    const active = () =>
      !request.signal.aborted &&
      owner() === requestOwner &&
      JSON.stringify(scope()) === selectionKey;
    loading.value = !more;
    loadingMore.value = more;
    problem.value = undefined;
    try {
      const minimum = keepWindow
        ? Math.max(items.value.length, deferredWindow)
        : 0;
      deferredWindow = 0;
      const merged = [...(more ? items.value : [])];
      const seen = new Set(merged.map((work) => work.rootRunRef));
      const cursors = new Set<string>();
      // При изменении запуска обновляем уже открытое окно за минимальное
      // число запросов. Продолжаем курсор с тем же размером, а новый поиск
      // начинает с исходной порции. Верхняя граница задана в OpenAPI PageSize.
      const size = more
        ? (cursorPageSize ?? pageSize())
        : Math.min(100, Math.max(pageSize(), minimum));
      let canRetry = true;
      let cursor = token;
      let expectedTotal: number | undefined;
      do {
        if (cursor && hidden()) {
          deferWindow(minimum);
          return;
        }
        if (cursor) cursors.add(cursor);
        let page: LogicalWorkPage;
        try {
          page = await read(selection, size, cursor, request.signal);
        } catch (error) {
          const issue = asProblem(error);
          if (
            !canRetry ||
            !active() ||
            issue.status !== 429 ||
            issue.code !== "RATE_LIMITED" ||
            !issue.retryable ||
            !issue.retryAfterSeconds ||
            issue.retryAfterSeconds > 10
          )
            throw error;
          // При переподключении нескольких вкладок могут временно
          // закончиться слоты чтения. Один повтор на всё окно каталога.
          canRetry = false;
          await waitForRead(
            issue.retryAfterSeconds * 1000 + Math.floor(Math.random() * 400),
            request.signal,
          );
          if (!active()) return;
          if (hidden()) {
            deferWindow(more ? items.value.length + size : minimum);
            return;
          }
          page = await read(selection, size, cursor, request.signal);
        }
        if (!active()) return;
        if (
          (page.nextPageToken &&
            (cursors.has(page.nextPageToken) || page.items.length === 0)) ||
          merged.length + page.items.length > page.total ||
          (expectedTotal !== undefined && expectedTotal !== page.total)
        )
          throw invalidLogicalWorkPage();
        for (const work of page.items) {
          if (seen.has(work.rootRunRef)) throw invalidLogicalWorkPage();
          seen.add(work.rootRunRef);
          merged.push(work);
        }
        expectedTotal = page.total;
        cursor = page.nextPageToken;
      } while (cursor && merged.length < minimum);
      items.value = merged;
      total.value = expectedTotal;
      cursorPageSize = cursor ? size : undefined;
      nextPageToken.value = cursor;
      ready.value = true;
      if (candidates.size && recheck) {
        for (const work of merged) {
          for (const ref of workRunRefs(work)) {
            if (candidates.delete(ref) && denied?.has(ref)) {
              checks ??= new AbortController();
              recheck(ref, checks.signal);
            }
          }
        }
      }
    } catch (error) {
      if (!active()) return;
      const issue = asProblem(error);
      if (more && issue.status === 412) {
        if (hidden()) deferWindow();
        else await load(false);
        return;
      }
      if (
        issue.kind === "forbidden" ||
        issue.kind === "not-found" ||
        issue.kind === "unauthorized"
      )
        clear();
      problem.value = issue;
      if (!ready.value && !more && !keepWindow)
        recoverInitial?.(issue, request.signal, async () => {
          // Отложенное обновление по событию уже перечитает первую страницу.
          if (active() && refreshTimer === undefined && !deferred)
            await load(false, true);
        });
    } finally {
      if (active()) {
        loading.value = false;
        loadingMore.value = false;
      }
    }
  }

  watch(
    () => JSON.stringify([owner(), scope()]),
    () => {
      clear();
      void load(false);
    },
    { immediate: true },
  );
  function invalidate(delay = 400): void {
    // Не отодвигаем чтение при каждом событии. Иначе непрерывный поток
    // одного проекта может оставить дерево без обновлений до конца работы.
    deferred = hidden();
    if (deferred || refreshTimer !== undefined) return;
    refreshTimer = setTimeout(() => {
      refreshTimer = undefined;
      if (loading.value || loadingMore.value || hidden()) {
        invalidate();
        return;
      }
      void load(false, true);
    }, delay);
  }
  function hidden(): boolean {
    return (
      typeof document !== "undefined" && document.visibilityState === "hidden"
    );
  }
  function resume(): void {
    if (deferred) invalidate();
  }
  if (typeof document !== "undefined")
    document.addEventListener("visibilitychange", resume);
  function restoreConnection(): void {
    if (recoverInitial && !ready.value) return;
    if (problem.value?.status === 0 && problem.value.retryable)
      invalidate(400 + Math.floor(Math.random() * 1200));
  }
  if (typeof window !== "undefined")
    window.addEventListener("online", restoreConnection);
  onScopeDispose(() => {
    if (typeof window !== "undefined")
      window.removeEventListener("online", restoreConnection);
    if (typeof document !== "undefined")
      document.removeEventListener("visibilitychange", resume);
    currentRequest?.abort();
    checks?.abort();
    checks = undefined;
    clearTimeout(refreshTimer);
  });
  // Отказ точного чтения перекрывает уже выданную страницу. Размер исходной
  // страницы и курсор сохраняются, чтобы фильтрация не ломала пагинацию.
  const visible = computed(() =>
    denied?.size
      ? items.value.filter(
          (work) => !workRunRefs(work).some((ref) => denied.has(ref)),
        )
      : items.value,
  );
  return {
    // Скрытая работа уже найдена. Повторный поиск по курсору не даст ей новых прав.
    hasLoadedExecution: (ref: string) =>
      items.value.some((work) => work.executionRootRefs.includes(ref)),
    items: visible,
    total: computed(() =>
      total.value === undefined
        ? undefined
        : total.value - (items.value.length - visible.value.length),
    ),
    nextPageToken,
    loading,
    loadingMore,
    problem,
    ready,
    reload: () => load(false, true, true),
    loadMore: () => load(true),
    invalidate,
  };
}
