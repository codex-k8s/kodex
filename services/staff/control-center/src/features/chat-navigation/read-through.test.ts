import { effectScope, nextTick, ref, shallowRef } from "vue";
import { expect, it, vi } from "vitest";
import type { LogicalChatSnapshot } from "@/features/runs/logical-chat";
import { chatNodeKey } from "./model";
import { trackReadMessages } from "./read-through";

function snapshot(timestamp: number) {
  const events = ["first", "second", "unknown"].map((sessionRef) => ({
    actor: { kind: "AGENT" },
    message: { phase: "FINAL", text: "Ответ" },
    execution: { sessionRef },
    occurredAt: new Date(timestamp).toISOString(),
  }));
  return {
    work: {
      rootRunRef: "root",
      sessions: ["first", "second"].map((sessionRef) => ({
        sessionRef,
        lastMessageAt: new Date(timestamp + 5000).toISOString(),
      })),
    },
    executions: [
      {
        events: [
          ...events,
          {
            ...events[0],
            actor: { kind: "USER" },
            occurredAt: new Date(timestamp + 1000).toISOString(),
          },
        ],
      },
    ],
  } as unknown as LogicalChatSnapshot;
}

it("при чтении истории не гасит новые ответы, пока не виден конец нужной сессии", async () => {
  const tab = Object.assign(new EventTarget(), { visibilityState: "visible" });
  vi.stubGlobal("document", tab);
  const scope = effectScope();
  const chat = shallowRef(snapshot(100));
  const selected = ref<string | undefined>("first");
  const following = ref(false);
  const read = shallowRef<Record<string, number>>({});
  const first = chatNodeKey("SESSION", "first", "root");
  const second = chatNodeKey("SESSION", "second", "root");
  try {
    scope.run(() =>
      trackReadMessages(
        read,
        () => chat.value,
        () => selected.value,
        () => following.value,
      ),
    );
    chat.value = snapshot(200);
    await nextTick();
    expect(read.value).toEqual({});
    following.value = true;
    await nextTick();
    expect(read.value).toEqual({ [first]: 200 });
    tab.visibilityState = "hidden";
    tab.dispatchEvent(new Event("visibilitychange"));
    selected.value = undefined;
    chat.value = snapshot(300);
    await nextTick();
    expect(read.value).toEqual({ [first]: 200 });
    tab.visibilityState = "visible";
    tab.dispatchEvent(new Event("visibilitychange"));
    await nextTick();
    expect(read.value).toEqual({ [first]: 300, [second]: 300 });
    chat.value = snapshot(100);
    await nextTick();
    expect(read.value).toEqual({ [first]: 300, [second]: 300 });
  } finally {
    scope.stop();
    vi.unstubAllGlobals();
  }
});
