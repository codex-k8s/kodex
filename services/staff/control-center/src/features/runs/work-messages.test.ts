import { effectScope, ref } from "vue";
import { describe, expect, it, vi } from "vitest";
import { AppProblem } from "@/shared/api/problem";

import type { WorkMessage } from "@/shared/api/generated/openapi/types.gen";
import {
  decodeWorkMessageAttempt,
  freezeWorkMessageAttempt,
  useWorkMessages,
} from "./work-messages";

const view = vi.hoisted(() => ({
  list: vi.fn(),
  send: vi.fn(),
  cancel: vi.fn(),
  preflight: vi.fn(),
}));
vi.mock("@/shared/api/generated/openapi/sdk.gen", () => ({
  listWorkMessages: view.list,
  sendWorkMessage: view.send,
  cancelWorkMessage: view.cancel,
  preflightWorkMessageAttachments: view.preflight,
}));
vi.mock("@/shared/api/client", () => ({
  requestSignal: (signal: AbortSignal) => signal,
}));
vi.mock("@/shared/api/mutation", () => ({
  mutateWithRetry: async (
    request: (headers: {
      "Idempotency-Key": string;
      "X-CSRF-Token": string;
    }) => Promise<{ data: WorkMessage }>,
    _version: number | undefined,
    key: string,
  ) => request({ "Idempotency-Key": key, "X-CSRF-Token": "synthetic" }),
}));

function message(rootRunRef: string): WorkMessage {
  return {
    ref: "msg_example",
    rootRunRef,
    sequence: 1,
    version: 1,
    authorName: "Синтетический автор",
    mode: "STEER",
    createdAt: "2026-12-09T01:00:00Z",
    text: "Синтетическое сообщение",
    mine: true,
    recipients: [
      { sessionRef: "ses_first", title: "Исполнитель", state: "ACCEPTED" },
    ],
  };
}

describe("Адресная доставка в чате", () => {
  it("при пустом списке принимает выбор адресатов владельца и проверяет точный явный список", async () => {
    view.list.mockResolvedValue({
      data: { items: [] },
      response: new Response(null, { status: 200 }),
    });
    const preview = { recipients: message("run_first").recipients };
    view.preflight.mockReset().mockResolvedValue({ data: preview });
    const scope = effectScope();
    const chat = scope.run(() =>
      useWorkMessages(
        () => ({ owner: "owner_first", rootRunRef: "run_first" }),
        () => false,
      ),
    );
    if (!chat) throw new Error("Chat scope is unavailable");
    const signal = new AbortController().signal;
    try {
      await expect(chat.preflight("STEER", [], signal)).resolves.toEqual(
        preview,
      );
      await expect(
        chat.preflight("STEER", ["ses_other"], signal),
      ).rejects.toThrow("recipients changed");
      view.preflight.mockResolvedValueOnce({
        data: { recipients: [...preview.recipients, ...preview.recipients] },
      });
      await expect(chat.preflight("STEER", [], signal)).rejects.toThrow(
        "recipients changed",
      );
    } finally {
      scope.stop();
    }
  });

  it("при сетевом повторе сохраняет ключ и список адресатов, принятый при отправке", () => {
    const nextKey = vi
      .fn()
      .mockReturnValueOnce("key-one")
      .mockReturnValueOnce("key-two");
    const original = ["ses_first", "ses_second"];
    const first = freezeWorkMessageAttempt(
      decodeWorkMessageAttempt(undefined),
      "draft-one",
      "STEER",
      original,
      nextKey,
    );
    original.push("ses_new");
    expect(
      freezeWorkMessageAttempt(first, "draft-one", "STEER", original, nextKey),
    ).toEqual({
      key: "key-one",
      input: "draft-one",
      mode: "STEER",
      sessionRefs: ["ses_first", "ses_second"],
    });
    expect(
      freezeWorkMessageAttempt(first, "draft-two", "STEER", original, nextKey),
    ).toMatchObject({
      key: "key-two",
      sessionRefs: ["ses_first", "ses_second", "ses_new"],
    });
  });

  it("отбрасывает запоздавшую историю другой работы и владельца", async () => {
    view.list.mockReset();
    let resolveOld!: (value: {
      data: { items: WorkMessage[] };
      response: Response;
    }) => void;
    view.list.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveOld = resolve;
        }),
    );
    view.list.mockResolvedValueOnce({
      data: { items: [message("run_second")] },
      response: new Response(null, { status: 200 }),
    });
    const work = ref({ owner: "owner_first", rootRunRef: "run_first" });
    const scope = effectScope();
    const chat = scope.run(() =>
      useWorkMessages(
        () => work.value,
        () => false,
      ),
    );
    if (!chat) throw new Error("Chat scope is unavailable");
    try {
      work.value = { owner: "owner_second", rootRunRef: "run_second" };
      resolveOld({
        data: { items: [message("run_first")] },
        response: new Response(null, { status: 200 }),
      });
      await vi.waitFor(() => {
        expect(chat.items.value.map(({ rootRunRef }) => rootRunRef)).toEqual([
          "run_second",
        ]);
      });
    } finally {
      scope.stop();
    }
  });

  it("старый ответ после перехода A → B → A сохраняет блокировку новой отправки", async () => {
    view.list.mockReset();
    view.send.mockReset();
    view.list.mockResolvedValue({
      data: { items: [] },
      response: new Response(null, { status: 200 }),
    });
    const pending: ((value: { data: WorkMessage }) => void)[] = [];
    view.send.mockImplementation(
      () => new Promise((resolve) => pending.push(resolve)),
    );
    const work = ref({ owner: "owner_first", rootRunRef: "run_first" });
    const scope = effectScope();
    const chat = scope.run(() =>
      useWorkMessages(
        () => work.value,
        () => false,
      ),
    );
    if (!chat) throw new Error("Chat scope is unavailable");
    try {
      const old = chat.send("STEER", "Первый текст", ["ses_first"], "first");
      work.value = { owner: "owner_first", rootRunRef: "run_second" };
      work.value = { owner: "owner_first", rootRunRef: "run_first" };
      const latest = chat.send("STEER", "Новый текст", ["ses_first"], "second");
      pending[0]?.({ data: message("run_first") });
      expect(await old).toBeUndefined();
      expect(chat.busy.value).toBe(true);
      pending[1]?.({ data: { ...message("run_first"), ref: "msg_latest" } });
      expect(await latest).toMatchObject({ ref: "msg_latest" });
      expect(chat.busy.value).toBe(false);
    } finally {
      scope.stop();
    }
  });
});

it("редко опрашивает пустой чат, быстро сверяет доставку и перечитывает при возвращении", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("window", new EventTarget());
  const tab = Object.assign(new EventTarget(), { visibilityState: "visible" });
  vi.stubGlobal("document", tab);
  const scope = effectScope();
  const active = ref(true);
  const rootRunRef = "run_first";
  const history: WorkMessage[] = [];
  view.list.mockReset().mockImplementation(() => ({
    data: { items: [...history] },
    response: new Response(null, { status: 200 }),
  }));
  try {
    scope.run(() =>
      useWorkMessages(
        () => ({ owner: "owner_first", rootRunRef }),
        () => active.value,
      ),
    );
    await vi.advanceTimersByTimeAsync(240000);
    expect(view.list).toHaveBeenCalledTimes(9);
    tab.visibilityState = "hidden";
    tab.dispatchEvent(new Event("visibilitychange"));
    await vi.advanceTimersByTimeAsync(60000);
    expect(view.list).toHaveBeenCalledTimes(9);
    history.push(message(rootRunRef));
    tab.visibilityState = "visible";
    tab.dispatchEvent(new Event("visibilitychange"));
    window.dispatchEvent(new Event("focus"));
    await vi.advanceTimersByTimeAsync(50);
    expect(view.list).toHaveBeenCalledTimes(10);
    await vi.advanceTimersByTimeAsync(4000);
    expect(view.list).toHaveBeenCalledTimes(11);
    history.length = 0;
    active.value = false;
    await vi.advanceTimersByTimeAsync(60000);
    expect(view.list).toHaveBeenCalledTimes(12);
    scope.stop();
    window.dispatchEvent(new Event("focus"));
    await vi.advanceTimersByTimeAsync(60000);
    expect(view.list).toHaveBeenCalledTimes(12);
  } finally {
    scope.stop();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  }
});
it("снижает частоту одинаковых квитанций и быстро замечает смену версии", async () => {
  vi.useFakeTimers();
  const scope = effectScope();
  let item = message("run_first");
  view.list.mockReset().mockImplementation(() => ({
    data: { items: [item] },
    response: new Response(null, { status: 200 }),
  }));
  try {
    scope.run(() =>
      useWorkMessages(
        () => ({ owner: "owner_first", rootRunRef: "run_first" }),
        () => false,
      ),
    );
    await vi.advanceTimersByTimeAsync(12000);
    expect(view.list).toHaveBeenCalledTimes(4);
    await vi.advanceTimersByTimeAsync(7999);
    expect(view.list).toHaveBeenCalledTimes(4);
    item = { ...item, version: 2 };
    await vi.advanceTimersByTimeAsync(4001);
    expect(view.list).toHaveBeenCalledTimes(6);
    await vi.advanceTimersByTimeAsync(300000);
    expect(view.list.mock.calls.length).toBeLessThan(25);
  } finally {
    scope.stop();
    vi.useRealTimers();
  }
});

it("при ответе 429 фокус и ручная проверка не сокращают паузу, даже для остановленной работы", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("window", new EventTarget());
  const scope = effectScope();
  view.list
    .mockReset()
    .mockRejectedValueOnce(
      new AppProblem({
        status: 429,
        code: "RATE_LIMITED",
        kind: "unavailable",
        retryable: true,
        retryAfterSeconds: 63,
      }),
    )
    .mockResolvedValue({
      data: { items: [] },
      response: new Response(null, { status: 200 }),
    });
  try {
    const chat = scope.run(() =>
      useWorkMessages(
        () => ({ owner: "owner_first", rootRunRef: "run_first" }),
        () => false,
      ),
    );
    await vi.advanceTimersByTimeAsync(12000);
    window.dispatchEvent(new Event("focus"));
    await chat?.refresh();
    await vi.advanceTimersByTimeAsync(50999);
    expect(view.list).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(view.list).toHaveBeenCalledTimes(2);
    expect(chat?.problem.value).toBeUndefined();
    await vi.advanceTimersByTimeAsync(120000);
    expect(view.list).toHaveBeenCalledTimes(2);
  } finally {
    scope.stop();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  }
});
