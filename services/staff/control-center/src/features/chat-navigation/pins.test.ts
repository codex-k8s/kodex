import { effectScope, ref } from "vue";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  listChatPins,
  replaceChatPins,
} from "@/shared/api/generated/openapi/sdk.gen";
import type {
  ChatPin,
  ChatPinPage,
} from "@/shared/api/generated/openapi/types.gen";
import { pinnedConversation, useChatPins } from "./pins";

vi.mock("@/shared/api/client", () => ({
  requestSignal: (signal?: AbortSignal) =>
    signal ?? new AbortController().signal,
}));
vi.mock("@/shared/api/generated/openapi/sdk.gen", () => ({
  listChatPins: vi.fn(),
  replaceChatPins: vi.fn(),
}));
vi.mock("@/shared/api/mutation", () => ({
  mutateWithRetry: (
    send: (headers: {
      "If-Match": string;
      "Idempotency-Key": string;
      "X-CSRF-Token": string;
    }) => unknown,
    version: number,
  ) =>
    send({
      "If-Match": `"${String(version)}"`,
      "Idempotency-Key": "fixture",
      "X-CSRF-Token": "fixture",
    }),
}));

const work: ChatPin = {
  kind: "WORK",
  ref: "run_fixture",
  projectRef: "project_fixture",
  title: "Проверка результата",
};
const branch: ChatPin = {
  kind: "PROJECT_AGENTS",
  ref: "project_fixture",
  title: "Проект",
};
function result(data: ChatPinPage) {
  return {
    data,
    response: new Response(),
    request: new Request("https://kodex.test/api/v1/chat/pins"),
  };
}
afterEach(() => {
  vi.resetAllMocks();
  vi.unstubAllGlobals();
});

describe("закрепления в навигации", () => {
  it("сохраняет тему личного чата только для единственной сессии той же работы", () => {
    const pin: ChatPin = {
      kind: "SESSION",
      ref: "session",
      projectRef: work.projectRef,
      workRef: work.ref,
      title: "Сотрудник",
    };
    const session = {
      sessionRef: pin.ref,
      runRef: work.ref,
      title: pin.title,
      lastUsedAt: "2026-12-19T00:00:00Z",
      state: "SUCCEEDED" as const,
    };
    const target = {
      type: "AGENT" as const,
      ref: "agent",
      version: 1,
      displayName: pin.title,
    };
    const chat = {
      projectRef: work.projectRef,
      rootRunRef: work.ref,
      title: work.title,
      target,
      sessions: [session],
    };
    expect(pinnedConversation(pin, chat)).toEqual({
      title: work.title,
      subject: pin.title,
    });
    expect(pinnedConversation(pin)).toBeUndefined();
    for (const other of [
      { ...chat, projectRef: "other" },
      { ...chat, rootRunRef: "other" },
      { ...chat, sessions: [{ ...session, sessionRef: "other" }] },
      { ...chat, sessions: [session, { ...session, sessionRef: "other" }] },
      { ...chat, target: { ...target, type: "WORKFLOW" as const } },
    ])
      expect(pinnedConversation(pin, other)).toBeUndefined();
  });

  it("переставляет всю ветку с версией сервера и дожидается подтверждения", async () => {
    vi.stubGlobal("BroadcastChannel", undefined);
    vi.mocked(listChatPins).mockResolvedValue(
      result({ version: 3, items: [work, branch] }),
    );
    let complete!: (value: ReturnType<typeof result>) => void;
    vi.mocked(replaceChatPins).mockReturnValue(
      new Promise<ReturnType<typeof result>>((resolve) => {
        complete = resolve;
      }),
    );
    const scope = effectScope();
    try {
      const pins = scope.run(() => useChatPins(() => "owner_fixture"));
      if (!pins) throw new Error("Missing pin scope");
      await vi.waitFor(() => expect(pins.page.value?.version).toBe(3));
      const moving = pins.move(branch, -1);
      expect(pins.page.value?.items).toEqual([work, branch]);
      expect(replaceChatPins).toHaveBeenCalledWith(
        expect.objectContaining({
          body: {
            items: [
              {
                kind: "PROJECT_AGENTS",
                ref: branch.ref,
                projectRef: undefined,
                workRef: undefined,
              },
              {
                kind: "WORK",
                ref: work.ref,
                projectRef: work.projectRef,
                workRef: undefined,
              },
            ],
          },
          headers: {
            "If-Match": '"3"',
            "Idempotency-Key": "fixture",
            "X-CSRF-Token": "fixture",
          },
        }),
      );
      complete(result({ version: 4, items: [branch, work] }));
      await moving;
      await vi.waitFor(() => expect(pins.page.value?.version).toBe(4));
      expect(pins.page.value?.items).toEqual([branch, work]);
    } finally {
      scope.stop();
    }
  });

  it("не принимает ответ старого владельца после смены сеанса", async () => {
    vi.stubGlobal("BroadcastChannel", undefined);
    let complete!: (value: ReturnType<typeof result>) => void;
    vi.mocked(listChatPins)
      .mockReturnValueOnce(
        new Promise<ReturnType<typeof result>>((resolve) => {
          complete = resolve;
        }),
      )
      .mockResolvedValueOnce(result({ version: 1, items: [] }));
    const scope = effectScope();
    try {
      const owner = ref("first_owner");
      const pins = scope.run(() => useChatPins(() => owner.value));
      if (!pins) throw new Error("Missing pin scope");
      owner.value = "second_owner";
      await vi.waitFor(() => expect(pins.page.value?.version).toBe(1));
      complete(result({ version: 2, items: [work] }));
      await Promise.resolve();
      expect(pins.page.value?.items).toEqual([]);
    } finally {
      scope.stop();
    }
  });
});
