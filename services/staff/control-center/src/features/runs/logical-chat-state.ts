import { computed, onScopeDispose, ref, shallowRef, watch } from "vue";

import { usePlatformStore } from "@/features/platform/store";
import { useRealtimeStore } from "@/features/realtime/store";
import type { Run } from "@/shared/api/generated/openapi/types.gen";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { readLogicalChat, type LogicalChatSnapshot } from "./logical-chat";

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
  const readers = new Map<string, () => void>();

  async function refresh(): Promise<void> {
    const active = context.value;
    const expectedKey = key.value;
    if (!active || !expectedKey) return;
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
    if (!key.value || refreshTimer) return;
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
  watch(() => realtime.platformSequence, scheduleRefresh);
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
      snapshot.value?.work.executionRootRefs
        .map((ref) => platform.graphs[ref]?.sequence)
        .join(","),
    (next, previous) => {
      if (next !== previous) scheduleRefresh();
    },
  );
  onScopeDispose(() => {
    cancelReads();
    for (const release of readers.values()) release();
    readers.clear();
  });
  return { snapshot, problem, loading, key, refresh };
}
