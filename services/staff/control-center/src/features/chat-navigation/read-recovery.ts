import {
  hasInjectionContext,
  inject,
  onScopeDispose,
  provide,
  watch,
  type InjectionKey,
} from "vue";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import type { AppProblem } from "@/shared/api/problem";

type Read = () => Promise<void>;
export type ChatReadRecovery = (
  issue: AppProblem,
  signal: AbortSignal,
  read: Read,
) => void;

const key: InjectionKey<ChatReadRecovery> = Symbol("chat-read-recovery");

export function chatReadRecovery() {
  return hasInjectionContext() ? inject(key, undefined) : undefined;
}

// Одна очередь на всё дерево. Не повторяем все открытые ветки при каждом
// heartbeat. Новый сигнал разрешает только уже прерванные первичные чтения.
export function provideChatReadRecovery(connection: {
  state: string;
  lastHeartbeat?: string;
}): ChatReadRecovery {
  const waiting = new Set<Read>();
  const ready = new Set<Read>();
  let timer: ReturnType<typeof setTimeout> | undefined;
  let active = 0;
  function paused() {
    return (
      (typeof document !== "undefined" && document.hidden) ||
      (typeof navigator !== "undefined" && !navigator.onLine)
    );
  }
  function schedule() {
    if (!ready.size || timer !== undefined || active >= 2 || paused()) return;
    timer = setTimeout(
      () => {
        timer = undefined;
        const [read] = ready;
        if (!read || paused()) return;
        ready.delete(read);
        active++;
        void read().finally(() => {
          active--;
          schedule();
        });
        schedule();
      },
      400 + Math.floor(Math.random() * 1200),
    );
  }
  function confirm() {
    for (const read of waiting) ready.add(read);
    waiting.clear();
    schedule();
  }
  watch(
    [() => connection.state, () => connection.lastHeartbeat],
    ([state, heartbeat], [previous]) => {
      if (state === "live" && (previous !== "live" || heartbeat)) confirm();
    },
    { flush: "sync" },
  );
  if (typeof window !== "undefined") window.addEventListener("online", confirm);
  if (typeof document !== "undefined")
    document.addEventListener("visibilitychange", schedule);
  onScopeDispose(() => {
    clearTimeout(timer);
    waiting.clear();
    ready.clear();
    if (typeof window !== "undefined")
      window.removeEventListener("online", confirm);
    if (typeof document !== "undefined")
      document.removeEventListener("visibilitychange", schedule);
  });
  const recover: ChatReadRecovery = (issue, signal, read) => {
    if (issue.status !== 0 || !issue.retryable || issue.kind !== "unavailable")
      return;
    // Ручное чтение, смена области и закрытие ветки отменяют её старый запрос.
    const lifetime = AbortSignal.any([signal, ownerRequestSignal()]);
    if (lifetime.aborted) return;
    waiting.add(read);
    lifetime.addEventListener(
      "abort",
      () => {
        waiting.delete(read);
        ready.delete(read);
      },
      { once: true },
    );
  };
  provide(key, recover);
  return recover;
}
