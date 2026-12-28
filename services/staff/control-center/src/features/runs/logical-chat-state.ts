import { computed, onScopeDispose, ref, shallowRef, watch } from "vue";

import { usePlatformStore } from "@/features/platform/store";
import { useRealtimeStore } from "@/features/realtime/store";
import type { Run } from "@/shared/api/generated/openapi/types.gen";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import {
  chatHistoryPageSize,
  readChatEvents,
  readLogicalChat,
  type LogicalChatSnapshot,
} from "./logical-chat";
import {
  beforeFileDetails,
  fileActivity,
  withoutFileDetails,
  needsToolDetails,
  withoutToolDetails,
  advanceChatProgress,
  workCatalogKey,
} from "./logical-chat-progress";

interface ChatReadContext {
  anchor: Run;
  organizationRef: string;
  ownerKey: string;
  debug: boolean;
}

export function useLogicalRunChat(source: () => ChatReadContext | undefined) {
  const platform = usePlatformStore();
  const realtime = useRealtimeStore();
  const snapshot = shallowRef<LogicalChatSnapshot>();
  const problem = shallowRef<AppProblem>();
  const loading = ref(false);
  const context = computed(source);
  const key = computed(() => {
    const active = context.value;
    return active
      ? JSON.stringify([active.ownerKey, active.anchor.ref, active.debug])
      : "";
  });
  let request: AbortController | undefined;
  let firstConnectionTimer: ReturnType<typeof setTimeout> | undefined;
  let refreshTimer: ReturnType<typeof setTimeout> | undefined;
  let refreshPending = false;
  let fullRead = false;
  let recheckGraphs = false;
  let permissionsChanged = false;
  let checkFiles = false;
  let disposed = false;
  const readers = new Map<string, () => void>();
  let historyDepth = chatHistoryPageSize;
  const earlierRoot = computed(() => {
    const current = snapshot.value;
    if (!current) return;
    return current.work.executionRootRefs[
      current.work.executionRootRefs.length - current.executions.length - 1
    ];
  });

  function loadEarlier() {
    if (!snapshot.value || !earlierRoot.value || loading.value) return;
    historyDepth = snapshot.value.executions.length + chatHistoryPageSize;
    fullRead = true;
    return refresh(true);
  }

  async function refresh(onlyScheduled = false): Promise<void> {
    stopWaiting();
    if (!onlyScheduled) {
      fullRead = true;
      recheckGraphs = true;
    }
    const active = context.value;
    const expectedKey = key.value;
    if (disposed || !active || !expectedKey) return;
    // Восстановление окна может открыть сразу несколько длинных чатов.
    // Первый снимок читаем при показе вкладки вместе со сверкой полномочий.
    if (!snapshot.value && hidden()) {
      loading.value = true;
      return;
    }
    clearTimeout(refreshTimer);
    refreshTimer = undefined;
    if (request) {
      refreshPending = true;
      return;
    }
    const verifyFiles = checkFiles;
    checkFiles = false;
    const previous = snapshot.value;
    const renew = permissionsChanged;
    permissionsChanged = false;
    const eventsOnly = !fullRead && previous && !renew && !verifyFiles;
    const incremental = !recheckGraphs && !renew;
    recheckGraphs = false;
    fullRead = false;
    const controller = new AbortController();
    request = controller;
    const signal = AbortSignal.any([controller.signal, ownerRequestSignal()]);
    const current = () => !signal.aborted && key.value === expectedKey;
    loading.value = !snapshot.value;
    problem.value = undefined;
    try {
      if (eventsOnly) {
        const executions = [...previous.executions];
        for (const [index, entry] of previous.executions.entries()) {
          const ref = entry.run.ref;
          const through = platform.graphs[ref]?.sequence;
          if (through === undefined || through <= entry.graph.sequence)
            continue;
          const next = advanceChatProgress(
            entry,
            through,
            platform.events[ref],
          );
          if (!next) {
            scheduleRefresh();
            return;
          }
          const events = await readChatEvents(
            ref,
            through,
            active.debug,
            signal,
            entry.events,
          );
          if (events.some((event, i) => event.ref !== next.events[i]?.ref)) {
            scheduleRefresh();
            return;
          }
          executions[index] = { ...next, events };
        }
        if (current() && previous === snapshot.value)
          snapshot.value = { work: previous.work, executions };
        else if (current()) scheduleRefresh(false);
        return;
      }
      const readback = await readLogicalChat(
        active.anchor,
        active.organizationRef,
        active.debug,
        signal,
        renew
          ? undefined
          : verifyFiles && previous
            ? {
                ...previous,
                executions: previous.executions.map(beforeFileDetails),
              }
            : previous,
        incremental
          ? ({ run, graph }) => {
              const known = platform.runs[run.ref];
              return (
                (platform.graphs[run.ref]?.sequence ?? 0) <= graph.sequence &&
                (!known ||
                  (known.version <= run.version &&
                    known.graphRevision <= graph.revision &&
                    known.lastEventSequence <= graph.sequence &&
                    known.state === run.state))
              );
            }
          : undefined,
        historyDepth,
      );
      if (current()) {
        historyDepth = Math.max(historyDepth, readback.executions.length);
        snapshot.value = readback;
      }
    } catch (error) {
      if (!current()) return;
      if (renew) permissionsChanged = true;
      if (verifyFiles && snapshot.value) {
        snapshot.value = {
          ...snapshot.value,
          executions: snapshot.value.executions.map(withoutFileDetails),
        };
      }
      const failure = asProblem(error);
      if ([401, 403, 404].includes(failure.status)) snapshot.value = undefined;
      problem.value = failure;
    } finally {
      if (request === controller) request = undefined;
      if (current()) {
        loading.value = false;
        if (refreshPending) {
          refreshPending = false;
          scheduleRefresh(false);
        }
      }
    }
  }

  function scheduleRefresh(full = true): void {
    fullRead ||= full;
    // Поток и отзыв прав продолжают работать. При возврате вкладка уже
    // сверяет все графы, поэтому в фоне не запрашиваем их для каждого этапа.
    if (disposed || !key.value || refreshTimer || hidden()) return;
    refreshTimer = setTimeout(() => {
      refreshTimer = undefined;
      if (!hidden()) void refresh(true);
    }, 600);
  }

  function hidden(): boolean {
    return (
      typeof document !== "undefined" && document.visibilityState === "hidden"
    );
  }

  function revalidate(filesOnly = false): void {
    const hasDetails = snapshot.value?.executions.some((entry) =>
      entry.events.some(needsToolDetails),
    );
    // Первый ответ с подробностями мог ещё не попасть в снимок. После смены
    // прав нельзя принимать его даже при том же курсоре событий.
    if (request || hasDetails) {
      cancelReads();
      permissionsChanged = true;
    }
    if (hasDetails && snapshot.value) {
      // После возврата или переподключения не показываем ранее разрешённые поля
      // до подтверждения текущих прав на сервере.
      snapshot.value = {
        ...snapshot.value,
        executions: filesOnly
          ? snapshot.value.executions.map(withoutFileDetails)
          : snapshot.value.executions.map((entry) => ({
              ...entry,
              events: entry.events.map(withoutToolDetails),
            })),
      };
    }
    recheckGraphs = true;
    scheduleRefresh();
  }

  function stopWaiting(): void {
    clearTimeout(firstConnectionTimer);
    firstConnectionTimer = undefined;
  }

  function cancelReads(): void {
    stopWaiting();
    recheckGraphs = false;
    permissionsChanged = false;
    checkFiles = false;
    fullRead = false;
    request?.abort();
    request = undefined;
    clearTimeout(refreshTimer);
    refreshTimer = undefined;
    refreshPending = false;
  }

  watch(
    key,
    () => {
      cancelReads();
      historyDepth = chatHistoryPageSize;
      snapshot.value = undefined;
      problem.value = undefined;
      loading.value = false;
      // При открытии сохранённого окна первая синхронизация подтверждает
      // права сразу на несколько чатов. Загружаем каждый журнал один раз.
      // Если связь задержалась, читаем через HTTP и перепроверяем при возврате.
      if (
        key.value &&
        !hidden() &&
        (realtime.platformState.state === "connecting" ||
          realtime.platformState.state === "recovering") &&
        realtime.platformState.attempt === 0 &&
        !realtime.platformSequence
      ) {
        loading.value = true;
        firstConnectionTimer = setTimeout(() => void refresh(), 2200);
        return;
      }
      void refresh();
    },
    { immediate: true, flush: "sync" },
  );
  watch(
    () => {
      const active = context.value;
      if (!active) return "";
      const project = active.anchor.projectRef;
      // Подготовка папки меняет причину ожидания между событиями графа.
      // Дереву чатов для этого обновления перечитывать каталог не требуется.
      return workCatalogKey(
        project,
        [
          ...platform.realtimeRuns(),
          ...(project ? platform.realtimeRuns(project) : []),
        ],
        { trackQueue: true },
      );
    },
    (next, previous) => {
      if (previous && next && snapshot.value) scheduleRefresh();
    },
  );
  const hasFiles = () =>
    snapshot.value?.executions.some((entry) => entry.events.some(fileActivity));
  // Права на запись каталога меняются без нового события в журнале запуска.
  watch(
    [
      () => platform.realtimeSnapshot("ARTIFACT")?.artifactGeneration,
      () =>
        platform.realtimeSnapshot("ARTIFACT", context.value?.anchor.projectRef)
          ?.artifactGeneration,
    ],
    () => {
      if (request || hasFiles()) revalidate(true);
    },
    { flush: "sync" },
  );
  // Просмотр без WebSocket. Проверяем только историю с файлами и не
  // закрываем действующий предпросмотр при неизменном результате.
  watch(
    () => platform.supportVerification,
    () => {
      if (!hidden() && hasFiles()) {
        checkFiles = true;
        scheduleRefresh(false);
      }
    },
  );
  // Отзыв разрешения меняет каталог интеграций даже у завершённой работы.
  // Её курсор истории и фокус вкладки при этом могут остаться прежними.
  watch(
    () => platform.integrationRealtimeRevision,
    () => {
      if (
        request ||
        snapshot.value?.executions.some(({ events }) =>
          events.some(needsToolDetails),
        )
      )
        revalidate();
    },
    { flush: "sync" },
  );
  watch(
    () => realtime.platformState.state,
    (state) => {
      if (
        firstConnectionTimer !== undefined &&
        (state === "live" || state === "offline")
      ) {
        void refresh();
      } else if (state === "live") revalidate();
    },
  );
  watch(
    () => snapshot.value?.executions,
    (executions) => {
      const active = new Set(
        (executions ?? [])
          .filter(({ run }) =>
            ["QUEUED", "RUNNING", "WAITING_HUMAN", "CANCELLING"].includes(
              run.state,
            ),
          )
          .map(({ run }) => run.ref),
      );
      for (const [ref, release] of readers) {
        if (active.has(ref)) continue;
        release();
        readers.delete(ref);
      }
      for (const ref of active) {
        if (!readers.has(ref)) readers.set(ref, realtime.acquireRun(ref));
      }
    },
  );
  watch(
    () =>
      snapshot.value?.executions
        .map(({ run, graph }) =>
          [run.ref, graph.sequence, platform.graphs[run.ref]?.sequence].join(
            ":",
          ),
        )
        .join(","),
    () => {
      const current = snapshot.value;
      if (!current) return;
      const executions = current.executions.map((execution) => {
        const ref = execution.run.ref;
        const through = platform.graphs[ref]?.sequence;
        if (through === undefined || through <= execution.graph.sequence)
          return execution;
        const progress = advanceChatProgress(
          execution,
          through,
          platform.events[ref],
        );
        if (!progress) {
          scheduleRefresh();
          return execution;
        }
        // Отладочные поля получаем только из авторизованного журнала. Для
        // непрерывного прогресса достаточно дочитать изменившийся корень.
        if (
          context.value?.debug ||
          progress.events.slice(execution.events.length).some(needsToolDetails)
        ) {
          scheduleRefresh(false);
          return execution;
        }
        return progress;
      });
      if (
        executions.some((entry, index) => entry !== current.executions[index])
      )
        snapshot.value = { work: current.work, executions };
    },
  );

  const returned = () => {
    if (!hidden() && firstConnectionTimer === undefined) revalidate();
  };
  if (typeof window !== "undefined") window.addEventListener("focus", returned);
  if (typeof document !== "undefined")
    document.addEventListener("visibilitychange", returned);
  onScopeDispose(() => {
    disposed = true;
    if (typeof window !== "undefined")
      window.removeEventListener("focus", returned);
    if (typeof document !== "undefined")
      document.removeEventListener("visibilitychange", returned);
    cancelReads();
    for (const release of readers.values()) release();
    readers.clear();
  });
  // После принятия досылки немедленно читаем новый состав работы. Обновление
  // не отменяет полную сверку, уже назначенную при изменении прав или связи.
  function refreshAfterContinuation() {
    fullRead = true;
    return refresh(true);
  }
  return {
    snapshot,
    problem,
    loading,
    key,
    refresh,
    refreshAfterContinuation,
    earlierRoot,
    loadEarlier,
  };
}
