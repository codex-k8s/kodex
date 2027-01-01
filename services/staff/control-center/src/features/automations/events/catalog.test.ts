import { afterEach, it, expect, vi } from "vitest";
import { defineComponent, reactive, ref } from "vue";
import { createDeferred } from "@/test-utils/create-deferred";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { receiverCatalog, useEventCatalog } from "./catalog";
const api = vi.hoisted(() => ({
  listReceivers: vi.fn(),
  events: vi.fn(),
  listRules: vi.fn(),
  readRule: vi.fn(),
  revisions: vi.fn(),
}));
vi.mock("./api", () => api);
const project = reactive({ ref: "project", nextActions: ["CREATE_SCHEDULE"] });
vi.mock("@/features/platform/store", () => ({
  usePlatformStore: () => ({
    projects: { project },
    problems: {},
    bootstrap: { currentUser: { ref: "operator" }, organizationRef: "company" },
  }),
}));
afterEach(() => {
  vi.useRealTimers();
  project.nextActions = ["CREATE_SCHEDULE"];
  vi.unstubAllGlobals();
  vi.resetAllMocks();
});
it("не требует прав на подключения для журнала и очищает адреса при отзыве", async () => {
  vi.stubGlobal("window", new EventTarget());
  vi.stubGlobal("document", new EventTarget());
  const page = { items: [], nextPageToken: "" };
  api.listReceivers.mockResolvedValue({
    ...page,
    items: [{ ref: "receiver" }],
  });
  api.events.mockResolvedValue({ ...page, items: [{ ref: "event" }] });
  api.listRules.mockResolvedValue(page);
  let catalog!: ReturnType<typeof useEventCatalog>;
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup() {
        catalog = useEventCatalog(
          () => project.ref,
          () => "",
          () => "",
        );
        return () => null;
      },
    }),
  );
  app.mount({});
  try {
    await catalog.refresh();
    expect(api.listReceivers).not.toHaveBeenCalled();
    expect(catalog.history.value.items[0]?.ref).toBe("event");
    project.nextActions = ["CREATE_SCHEDULE", "MANAGE_INTEGRATIONS"];
    await catalog.refresh();
    expect(catalog.receivers.value).toHaveLength(1);
    project.nextActions = ["CREATE_SCHEDULE"];
    expect(catalog.receivers.value).toEqual([]);
    await catalog.refresh();
    expect(catalog.history.value.items).toHaveLength(1);
    project.nextActions = ["MANAGE_INTEGRATIONS"];
    expect(catalog.history.value.items).toEqual([]);
    expect(catalog.owner.value).toBe("");
  } finally {
    app.unmount();
  }
});
it("проверяет все страницы каталога получателей, отклоняет повтор курсора", async () => {
  const signal = new AbortController().signal;
  api.listReceivers
    .mockResolvedValueOnce({ items: [{ ref: "a" }], nextPageToken: "next" })
    .mockResolvedValueOnce({ items: [{ ref: "b" }], nextPageToken: "" });
  await expect(receiverCatalog("project", signal)).resolves.toEqual([
    { ref: "a" },
    { ref: "b" },
  ]);
  api.listReceivers.mockResolvedValue({ items: [], nextPageToken: "again" });
  await expect(receiverCatalog("project", signal)).rejects.toThrow(
    "Repeated automation receiver cursor",
  );
});

function historyPage(state: string, eventRef = "test", nextPageToken = "") {
  return {
    items: [
      { ref: eventRef, state: "ROUTED", actions: [{ ref: "outgoing", state }] },
    ],
    nextPageToken,
  };
}

function openHistory(rule = "") {
  vi.useFakeTimers();
  vi.stubGlobal("window", new EventTarget());
  const tab = Object.assign(new EventTarget(), { visibilityState: "visible" });
  vi.stubGlobal("document", tab);
  const showing = ref(!rule);
  const blocked = ref(false);
  api.readRule.mockResolvedValue({ ref: rule });
  api.revisions.mockResolvedValue({ items: [], nextPageToken: "" });
  const run = ref("");
  api.listRules.mockResolvedValue({ items: [], nextPageToken: "" });
  api.events.mockResolvedValue(
    rule ? { items: [], nextPageToken: "" } : historyPage("QUEUED"),
  );
  let catalog!: ReturnType<typeof useEventCatalog>;
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup() {
        catalog = useEventCatalog(
          () => project.ref,
          () => rule,
          () => run.value,
          () => showing.value,
          () => blocked.value,
        );
        return () => null;
      },
    }),
  );
  app.mount({});
  return { catalog, showing, blocked, run, tab, app };
}

it("при каждом входе со сводки перечитывает пустой и завершённый журнал ровно один раз", async () => {
  const { catalog, showing, blocked, app } = openHistory("rule");
  try {
    await vi.advanceTimersByTimeAsync(0);
    expect(api.events).toHaveBeenCalledOnce();
    expect(catalog.history.value.items).toEqual([]);
    api.events.mockResolvedValue(historyPage("SUCCEEDED", "incoming"));
    showing.value = true;
    await vi.advanceTimersByTimeAsync(0);
    expect(api.events).toHaveBeenCalledTimes(2);
    expect(api.events.mock.lastCall?.slice(0, 4)).toEqual([
      "project",
      "rule",
      "",
      "",
    ]);
    expect(catalog.history.value.items[0]?.ref).toBe("incoming");
    showing.value = false;
    api.events.mockResolvedValue(historyPage("SUCCEEDED", "new"));
    showing.value = true;
    await vi.advanceTimersByTimeAsync(60000);
    expect(catalog.history.value.items[0]?.ref).toBe("new");
    expect(api.events).toHaveBeenCalledTimes(3);
    blocked.value = true;
    await catalog.refresh();
    blocked.value = false;
    await vi.advanceTimersByTimeAsync(60000);
    expect(api.events).toHaveBeenCalledTimes(4);
    showing.value = false;
    showing.value = true;
    await vi.advanceTimersByTimeAsync(0);
    expect(vi.getTimerCount()).toBe(0);
    expect(api.events).toHaveBeenCalledTimes(5);
    expect(api.listRules).toHaveBeenCalledTimes(2);
  } finally {
    app.unmount();
  }
});

it("отменяет чтение при выходе из журнала и не дублирует запрос после тестовой отправки", async () => {
  const { catalog, showing, blocked, app } = openHistory("rule");
  try {
    await vi.advanceTimersByTimeAsync(0);
    const old = createDeferred<ReturnType<typeof historyPage>>();
    api.events.mockReturnValueOnce(old.promise);
    showing.value = true;
    await vi.advanceTimersByTimeAsync(0);
    expect(api.events).toHaveBeenCalledTimes(2);
    const signal = api.events.mock.lastCall?.[4] as AbortSignal;
    showing.value = false;
    expect(signal.aborted).toBe(true);
    blocked.value = true;
    showing.value = true;
    api.events.mockResolvedValue(historyPage("SUCCEEDED", "test"));
    await catalog.refresh();
    blocked.value = false;
    old.resolve(historyPage("QUEUED", "old"));
    await vi.advanceTimersByTimeAsync(60000);
    expect(api.events).toHaveBeenCalledTimes(3);
    expect(catalog.history.value.items[0]?.ref).toBe("test");
  } finally {
    app.unmount();
  }
});

it("обновляет незавершённую отправку без блокировки формы и прекращает чтение после квитанции", async () => {
  const { catalog, app } = openHistory();
  try {
    await vi.advanceTimersByTimeAsync(0);
    const page = catalog.history.value;
    await vi.advanceTimersByTimeAsync(2500);
    expect(catalog.history.value).toBe(page);
    const pending = createDeferred<ReturnType<typeof historyPage>>();
    api.events.mockReturnValueOnce(pending.promise);
    await vi.advanceTimersByTimeAsync(10000);
    expect(api.events).toHaveBeenCalledTimes(3);
    expect(catalog.loading.value).toBe(false);
    expect(api.listRules).toHaveBeenCalledOnce();
    pending.resolve(historyPage("SUCCEEDED"));
    await vi.advanceTimersByTimeAsync(60000);
    expect(catalog.history.value.items[0]?.actions[0]?.state).toBe("SUCCEEDED");
    expect(api.events).toHaveBeenCalledTimes(3);
  } finally {
    app.unmount();
  }
});

it("сохраняет страницы при смене статуса и не запрашивает закрытый журнал", async () => {
  const { catalog, showing, tab, app } = openHistory();
  try {
    const first = historyPage("SUCCEEDED", "first", "older");
    api.events
      .mockResolvedValueOnce(first)
      .mockResolvedValueOnce(historyPage("SENDING", "second"));
    await catalog.refresh();
    await catalog.load("history");
    showing.value = false;
    await vi.advanceTimersByTimeAsync(8000);
    expect(api.events).toHaveBeenCalledTimes(3);
    api.events
      .mockResolvedValueOnce(first)
      .mockResolvedValueOnce(historyPage("SUCCEEDED", "second"));
    showing.value = true;
    await vi.advanceTimersByTimeAsync(0);
    expect(api.events).toHaveBeenCalledTimes(5);
    expect(api.events.mock.lastCall?.[3]).toBe("older");
    expect(catalog.history.value.items.map((row) => row.ref)).toEqual([
      "first",
      "second",
    ]);
    expect(catalog.history.value.items[1]?.actions[0]?.state).toBe("SUCCEEDED");
    await catalog.refresh();
    tab.visibilityState = "hidden";
    tab.dispatchEvent(new Event("visibilitychange"));
    const count = api.events.mock.calls.length;
    await vi.advanceTimersByTimeAsync(10000);
    expect(api.events).toHaveBeenCalledTimes(count);
    tab.visibilityState = "visible";
    tab.dispatchEvent(new Event("visibilitychange"));
    await vi.advanceTimersByTimeAsync(0);
    expect(api.events).toHaveBeenCalledTimes(count + 1);
  } finally {
    app.unmount();
  }
  const count = api.events.mock.calls.length;
  await vi.advanceTimersByTimeAsync(10000);
  expect(api.events).toHaveBeenCalledTimes(count);
});

it.each(["filter", "revoke", "manual"] as const)(
  "отбрасывает запоздалый ответ фонового чтения при %s",
  async (change) => {
    const { catalog, run, app } = openHistory();
    try {
      await vi.advanceTimersByTimeAsync(0);
      const old = createDeferred<ReturnType<typeof historyPage>>();
      api.events.mockReturnValueOnce(old.promise);
      await vi.advanceTimersByTimeAsync(3000);
      expect(api.events).toHaveBeenCalledTimes(2);
      const signal = api.events.mock.lastCall?.[4] as AbortSignal;
      api.events.mockResolvedValue(historyPage("SUCCEEDED", "fresh"));
      if (change === "filter") run.value = "run_new";
      if (change === "revoke") project.nextActions = [];
      if (change === "manual") await catalog.refresh();
      await vi.advanceTimersByTimeAsync(0);
      expect(signal.aborted).toBe(true);
      old.resolve(historyPage("SENDING", "stale"));
      await vi.advanceTimersByTimeAsync(3000);
      expect(catalog.history.value.items.map((row) => row.ref)).toEqual(
        change === "revoke" ? [] : ["fresh"],
      );
      if (change === "filter")
        expect(api.events.mock.lastCall?.[2]).toBe("run_new");
    } finally {
      app.unmount();
    }
  },
);

it("после отказа фонового чтения очищает историю и останавливает опрос", async () => {
  const { catalog, app } = openHistory();
  try {
    await vi.advanceTimersByTimeAsync(0);
    api.events.mockRejectedValueOnce({ status: 403 });
    await vi.advanceTimersByTimeAsync(30000);
    expect(catalog.history.value.items).toEqual([]);
    expect(catalog.problem.value).toBeDefined();
    expect(api.events).toHaveBeenCalledTimes(2);
  } finally {
    app.unmount();
  }
});

it("реже проверяет начатый запуск и отложенный повтор, не повторяет неопределённую доставку", async () => {
  const { catalog, app } = openHistory();
  try {
    api.events
      .mockResolvedValueOnce(historyPage("STARTED"))
      .mockResolvedValueOnce(historyPage("RETRY_WAIT"))
      .mockResolvedValueOnce(historyPage("UNKNOWN"));
    await catalog.refresh();
    await vi.advanceTimersByTimeAsync(9999);
    expect(api.events).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(10000);
    expect(catalog.history.value.items[0]?.actions[0]?.state).toBe(
      "RETRY_WAIT",
    );
    await vi.advanceTimersByTimeAsync(60000);
    expect(catalog.history.value.items[0]?.actions[0]?.state).toBe("UNKNOWN");
    expect(api.events).toHaveBeenCalledTimes(4);
  } finally {
    app.unmount();
  }
});
