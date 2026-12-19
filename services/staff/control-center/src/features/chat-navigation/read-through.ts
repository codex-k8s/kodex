import {
  onScopeDispose,
  ref,
  watch,
  type InjectionKey,
  type ShallowRef,
} from "vue";
import type { LogicalChatSnapshot } from "@/features/runs/logical-chat";
import type { RunEvent } from "@/shared/api/generated/openapi/types.gen";
import { chatNodeKey } from "./model";

type ReadThrough = ShallowRef<Record<string, number>>;
export const chatReadThrough: InjectionKey<ReadThrough> =
  Symbol("chatReadThrough");

export function isAssistantMessage(event: RunEvent): boolean {
  return Boolean(
    event.actor &&
    ["AGENT", "SYSTEM_ASSISTANT"].includes(event.actor.kind) &&
    event.message?.text.trim() &&
    (event.message.phase === "COMMENTARY" || event.message.phase === "FINAL"),
  );
}

// Каталог может опережать историю. Учитываем только уже полученные
// сообщения открытой работы после обновления видимой ленты.
export function trackReadMessages(
  read: ReadThrough,
  snapshot: () => LogicalChatSnapshot | undefined,
  session: () => string | undefined,
  following: () => boolean,
): void {
  const isVisible = () =>
    typeof document !== "undefined" && document.visibilityState !== "hidden";
  const visible = ref(isVisible());
  const changed = () => {
    visible.value = isVisible();
  };
  if (typeof document !== "undefined") {
    document.addEventListener("visibilitychange", changed);
    onScopeDispose(() =>
      document.removeEventListener("visibilitychange", changed),
    );
  }
  watch(
    [visible, following, session, snapshot],
    ([shown, atBottom, selected, chat]) => {
      if (!shown || !atBottom || !chat || !isVisible()) return;
      const { work, executions } = chat;
      const sessions = new Set(work.sessions.map((item) => item.sessionRef));
      const updates: Record<string, number> = {};
      for (const { events } of executions) {
        for (const event of events) {
          const ref = event.execution?.sessionRef;
          if (
            !ref ||
            (selected && selected !== ref) ||
            !sessions.has(ref) ||
            !isAssistantMessage(event)
          )
            continue;
          const timestamp = Date.parse(event.occurredAt);
          const key = chatNodeKey("SESSION", ref, work.rootRunRef);
          if (timestamp > (updates[key] ?? read.value[key] ?? 0))
            updates[key] = timestamp;
        }
      }
      if (Object.keys(updates).length)
        read.value = { ...read.value, ...updates };
    },
    { flush: "post", immediate: true },
  );
}
