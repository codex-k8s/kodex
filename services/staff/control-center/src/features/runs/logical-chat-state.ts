import { computed, onScopeDispose, ref, shallowRef, watch } from "vue";

import { usePlatformStore } from "@/features/platform/store";
import { useRealtimeStore } from "@/features/realtime/store";
import type { Run } from "@/shared/api/generated/openapi/types.gen";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { readLogicalChat, type LogicalChatSnapshot } from "./logical-chat";
import { advanceChatProgress, workCatalogKey } from "./logical-chat-progress";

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
  let refreshTimer: ReturnType<typeof setTimeout> | undefined;
  let refreshPending = false;
  let disposed = false;
  const readers = new Map<string, () => void>();

  async function refresh(): Promise<void> {
    const active = context.value;
    const expectedKey = key.value;
    if (disposed || !active || !expectedKey) return;
    clearTimeout(refreshTimer);
    refreshTimer = undefined;
    if (request) {
      refreshPending = true;
      return;
    }
    const controller = new AbortController();
    request = controller;
    const signal = AbortSignal.any([controller.signal, ownerRequestSignal()]);
    const current = () => !signal.aborted && key.value === expectedKey;
    loading.value = !snapshot.value;
    problem.value = undefined;
    try {
      const readback = await readLogicalChat(
        active.anchor,
        active.organizationRef,
        active.debug,
        signal,
        snapshot.value,
      );
      if (current()) snapshot.value = readback;
    } catch (error) {
      if (!current()) return;
      const failure = asProblem(error);
      if ([401, 403, 404].includes(failure.status)) snapshot.value = undefined;
      problem.value = failure;
    } finally {
      if (request === controller) request = undefined;
      if (current()) {
        loading.value = false;
        if (refreshPending) {
          refreshPending = false;
          scheduleRefresh();
        }
      }
    }
  }

  function scheduleRefresh(): void {
    if (disposed || !key.value || refreshTimer) return;
    refreshTimer = setTimeout(() => {
      refreshTimer = undefined;
      void refresh();
    }, 600);
  }

  function cancelReads(): void {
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
      snapshot.value = undefined;
      problem.value = undefined;
      loading.value = false;
      void refresh();
    },
    { immediate: true, flush: "sync" },
  );
  watch(
    () => {
      const active = context.value;
      if (!active) return "";
      const project = active.anchor.projectRef;
      return workCatalogKey(project, [
        ...platform.realtimeRuns(),
        ...(project ? platform.realtimeRuns(project) : []),
      ]);
    },
    (next, previous) => {
      if (previous && next && snapshot.value) scheduleRefresh();
    },
  );
  watch(
    () => realtime.platformState.state,
    (state) => {
      if (state === "live") scheduleRefresh();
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
        const progress =
          !context.value?.debug &&
          advanceChatProgress(execution, through, platform.events[ref]);
        if (!progress) {
          scheduleRefresh();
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
    if (
      typeof document === "undefined" ||
      document.visibilityState !== "hidden"
    )
      scheduleRefresh();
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
  return { snapshot, problem, loading, key, refresh };
}
