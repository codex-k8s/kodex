import { effectScope, reactive, ref } from "vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type {
  RunEvent,
  RunGraph,
} from "@/shared/api/generated/openapi/types.gen";
import {
  runActivityFixture,
  runActivityNodeFixture,
} from "@/test-utils/run-activity-fixture";
import { createDeferred } from "@/test-utils/create-deferred";
import { AppProblem } from "@/shared/api/problem";
import { useLogicalRunChat } from "./logical-chat-state";
import { workCatalogKey } from "./logical-chat-progress";

const api = vi.hoisted(() => ({
  listRuns: vi.fn(),
  getRunGraph: vi.fn(),
  listRunEvents:
    vi.fn<
      (request: {
        query: { afterSequence: number; debug?: boolean };
      }) => unknown
    >(),
}));
const stores = vi.hoisted(() => ({ platform: vi.fn(), realtime: vi.fn() }));
vi.mock("@/shared/api/generated/openapi/sdk.gen", () => api);
vi.mock("@/shared/api/client", () => ({
  requestSignal: (signal: AbortSignal) => signal,
}));
vi.mock("@/features/platform/store", () => ({
  usePlatformStore: stores.platform,
}));
vi.mock("@/features/realtime/store", () => ({
  useRealtimeStore: stores.realtime,
}));

function openedChat(
  debug = false,
  queued = false,
  historical = false,
  opening = false,
) {
  const anchor = {
    ...runActivityFixture({
      activitySummary: "Ход работы",
      lastEventSequence: 0,
    }),
  };
  if (queued) anchor.state = "QUEUED";
  const node = runActivityNodeFixture(anchor.ref);
  const graph: RunGraph = {
    runRef: anchor.ref,
    revision: 1,
    sequence: 0,
    nodes: [node],
    edges: [],
  };
  const stream = reactive({
    platformState: { state: opening ? "recovering" : "live", attempt: 0 },
    platformSequence: opening ? 0 : 1,
    acquireRun: vi.fn(() => vi.fn()),
  });
  const page = ref([anchor]);
  const bucket = reactive<Record<number, RunEvent>>({});
  const cursor = reactive({ ...graph });
  const integrationRevision = ref(0);
  const artifactRevision = ref(0);
  const supportVerification = ref(0);
  stores.platform.mockReturnValue({
    runs: {},
    realtimeSnapshot: () => ({ artifactGeneration: artifactRevision.value }),
    get supportVerification() {
      return supportVerification.value;
    },
    get integrationRealtimeRevision() {
      return integrationRevision.value;
    },
    realtimeRuns: (project?: string) => (project ? [] : page.value),
    graphs: { [anchor.ref]: cursor },
    events: { [anchor.ref]: bucket },
  });
  stores.realtime.mockReturnValue(stream);
  const events: RunEvent[] = [];
  const response = (data: unknown) => ({
    data,
    response: new Response(null, { status: 200 }),
  });
  api.listRuns.mockImplementation(() =>
    response({
      works: [
        {
          rootRunRef: anchor.ref,
          latestRunRef: anchor.ref,
          executionRootRefs: historical
            ? ["run_historical", anchor.ref]
            : [anchor.ref],
          projectRef: anchor.projectRef,
          sessions: [],
          state: anchor.state,
        },
      ],
    }),
  );
  api.getRunGraph.mockImplementation(({ path }: { path: { runRef: string } }) =>
    response(
      path.runRef === anchor.ref
        ? {
            run: { ...anchor, lastEventSequence: cursor.sequence },
            graph: { ...cursor },
          }
        : {
            run: {
              ...anchor,
              ref: path.runRef,
              rootRunRef: path.runRef,
              state: "SUCCEEDED",
              lastEventSequence: 0,
            },
            graph: { ...graph, runRef: path.runRef, nodes: [] },
          },
    ),
  );
  api.listRunEvents.mockImplementation(
    ({ query }: { query: { afterSequence: number } }) =>
      response({ items: events.slice(query.afterSequence), complete: true }),
  );
  const active = ref(true);
  const scope = effectScope();
  const chat = scope.run(() =>
    useLogicalRunChat(() =>
      active.value
        ? { anchor, organizationRef: "org_synthetic", ownerKey: "owner", debug }
        : undefined,
    ),
  );
  if (!chat) throw new Error("Chat scope is missing");
  function append(
    type: RunEvent["type"],
    skip = false,
    toolCall?: RunEvent["toolCall"],
  ) {
    const sequence = events.length + 1;
    const event: RunEvent = {
      ref: "evt_" + String(sequence),
      runRef: anchor.ref,
      sequence,
      graphRevision: sequence + 1,
      run: {
        ref: anchor.ref,
        version: sequence + 1,
        state: "RUNNING",
        lastEventSequence: sequence,
        graphRevision: sequence + 1,
        usage: anchor.usage,
        nextActions: [],
        gateRefs: [],
        artifactRefs: [],
      },
      summary: "Текущее действие",
      type,
      toolCall,
      occurredAt: anchor.createdAt,
      node,
      nodeRef: node.ref,
      nodeState: node.state,
    };
    events.push(event);
    if (!skip)
      bucket[sequence] = toolCall
        ? {
            ...event,
            toolCall: {
              ...toolCall,
              safeParameters: { namespace: "workspace" },
            },
          }
        : event;
    cursor.sequence = sequence;
    cursor.revision = sequence + 1;
    stream.platformSequence++;
    page.value = [
      { ...anchor, version: sequence + 1, lastEventSequence: sequence },
    ];
  }
  return {
    chat,
    scope,
    stream,
    append,
    active,
    anchor,
    page,
    events,
    integrationRevision,
    artifactRevision,
    supportVerification,
  };
}

beforeEach(() => {
  vi.resetAllMocks();
  vi.useFakeTimers();
  vi.stubGlobal("window", new EventTarget());
  vi.stubGlobal(
    "document",
    Object.assign(new EventTarget(), { visibilityState: "visible" }),
  );
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("Сверка истории активного чата", () => {
  it("совмещает открытие истории с первой синхронизацией, но при переподключении повторно проверяет права", async () => {
    const { chat, scope, stream } = openedChat(true, false, true, true);
    try {
      await vi.advanceTimersByTimeAsync(800);
      expect(chat.loading.value).toBe(true);
      expect(api.listRuns).not.toHaveBeenCalled();
      stream.platformState.state = "live";
      await vi.advanceTimersByTimeAsync(10);
      expect(chat.snapshot.value).toBeDefined();
      await vi.advanceTimersByTimeAsync(3000);
      expect(api.listRuns).toHaveBeenCalledTimes(1);
      stream.platformState.state = "recovering";
      await vi.advanceTimersByTimeAsync(1);
      stream.platformState.state = "live";
      await vi.advanceTimersByTimeAsync(800);
      expect(api.listRuns).toHaveBeenCalledTimes(2);
    } finally {
      scope.stop();
    }
  });

  it("показывает историю при задержке первого соединения", async () => {
    const { chat, scope } = openedChat(false, false, true, true);
    try {
      await vi.advanceTimersByTimeAsync(2600);
      expect(chat.snapshot.value).toBeDefined();
      expect(api.listRuns).toHaveBeenCalledTimes(1);
    } finally {
      scope.stop();
    }
  });

  it("отменяет отложенное чтение при закрытии вкладки", async () => {
    const { scope } = openedChat(false, false, true, true);
    scope.stop();
    await vi.advanceTimersByTimeAsync(3000);
    expect(api.listRuns).not.toHaveBeenCalled();
  });

  it("при восстановлении окна не загружает историю фоновой вкладки до показа", async () => {
    Object.assign(document, { visibilityState: "hidden" });
    const { chat, scope } = openedChat(true, true, true);
    try {
      await vi.advanceTimersByTimeAsync(1500);
      expect(api.listRuns).not.toHaveBeenCalled();
      expect(api.getRunGraph).not.toHaveBeenCalled();
      expect(chat.snapshot.value).toBeUndefined();
      Object.assign(document, { visibilityState: "visible" });
      document.dispatchEvent(new Event("visibilitychange"));
      window.dispatchEvent(new Event("focus"));
      await vi.advanceTimersByTimeAsync(1500);
      expect(api.listRuns).toHaveBeenCalledTimes(1);
      expect(chat.snapshot.value?.executions).toHaveLength(2);
    } finally {
      scope.stop();
    }
  });
  it("скрывает отозванные данные сразу, а пропуски скрытой вкладки сверяет один раз при возврате", async () => {
    const { scope, chat, append, integrationRevision, anchor, page } =
      openedChat();
    const details = () =>
      chat.snapshot.value?.executions[0]?.events[0]?.toolCall?.safeParameters
        .searchActivity;
    try {
      await vi.advanceTimersByTimeAsync(1);
      append("TOOL_CALL_RECORDED", false, {
        ref: "tcl_synthetic",
        state: "SUCCEEDED",
        durationMs: 12,
        safeResult: "",
        tool: "invoke_integration",
        safeParameters: { searchActivity: { search: "synthetic" } },
      });
      await vi.advanceTimersByTimeAsync(1000);
      expect(details()).toEqual({ search: "synthetic" });
      api.listRuns.mockClear();
      api.listRunEvents.mockClear();
      anchor.queueReason = "SAVING_WORKSPACE";
      page.value = [{ ...anchor }];
      await vi.advanceTimersByTimeAsync(100);
      Object.assign(document, { visibilityState: "hidden" });
      document.dispatchEvent(new Event("visibilitychange"));
      await vi.advanceTimersByTimeAsync(1000);
      expect(api.listRuns).not.toHaveBeenCalled();
      integrationRevision.value++;
      expect(details()).toBeUndefined();
      append("TURN_PROGRESS", true);
      await vi.advanceTimersByTimeAsync(3000);
      expect(api.listRunEvents).not.toHaveBeenCalled();
      expect(api.listRuns).not.toHaveBeenCalled();
      Object.assign(document, { visibilityState: "visible" });
      document.dispatchEvent(new Event("visibilitychange"));
      window.dispatchEvent(new Event("focus"));
      await vi.advanceTimersByTimeAsync(1500);
      expect(api.listRuns).toHaveBeenCalledTimes(1);
      expect(api.listRunEvents).toHaveBeenCalledTimes(1);
      expect(chat.snapshot.value?.executions[0]?.events).toHaveLength(2);
    } finally {
      scope.stop();
    }
  });
  it("при смене этапа перечитывает текущий граф, при возврате, завершении и ручном обновлении — все графы", async () => {
    const { anchor, chat, scope, page } = openedChat(true, true, true);
    try {
      await vi.advanceTimersByTimeAsync(1);
      expect(api.getRunGraph).toHaveBeenCalledTimes(2);
      api.getRunGraph.mockClear();
      anchor.queueReason = "RESTORING_WORKSPACE";
      page.value = [{ ...anchor }];
      await vi.advanceTimersByTimeAsync(800);
      expect(api.getRunGraph).toHaveBeenCalledTimes(1);
      expect(api.getRunGraph).toHaveBeenCalledWith(
        expect.objectContaining({ path: { runRef: anchor.ref } }),
      );
      expect(chat.snapshot.value?.executions.map((e) => e.run.ref)).toEqual([
        "run_historical",
        anchor.ref,
      ]);
      window.dispatchEvent(new Event("focus"));
      await vi.advanceTimersByTimeAsync(800);
      expect(api.getRunGraph).toHaveBeenCalledTimes(3);
      await chat.refresh();
      expect(api.getRunGraph).toHaveBeenCalledTimes(5);
      anchor.state = "SUCCEEDED";
      page.value = [{ ...anchor }];
      await vi.advanceTimersByTimeAsync(800);
      expect(api.getRunGraph).toHaveBeenCalledTimes(7);
    } finally {
      scope.stop();
    }
  });
  it("сверяет все графы при завершении один раз, не повторяя чтение истории из-за соседней работы", async () => {
    const { anchor, chat, scope, page } = openedChat(false, true, true);
    try {
      await vi.advanceTimersByTimeAsync(1);
      api.getRunGraph.mockClear();
      anchor.state = "SUCCEEDED";
      page.value = [{ ...anchor }];
      await vi.advanceTimersByTimeAsync(800);
      expect(api.getRunGraph).toHaveBeenCalledTimes(2);
      api.getRunGraph.mockClear();
      // При открытии чата пришла прежняя квитанция команды остановки.
      await chat.refreshAfterContinuation();
      expect(api.getRunGraph).toHaveBeenCalledTimes(1);
      api.getRunGraph.mockClear();
      page.value = [
        { ...anchor },
        { ...anchor, ref: "run_other", rootRunRef: "run_other" },
      ];
      await vi.advanceTimersByTimeAsync(800);
      expect(api.getRunGraph).toHaveBeenCalledTimes(1);
      expect(api.getRunGraph).toHaveBeenCalledWith(
        expect.objectContaining({ path: { runRef: anchor.ref } }),
      );
      await chat.refresh();
      expect(api.getRunGraph).toHaveBeenCalledTimes(3);
    } finally {
      scope.stop();
    }
  });
  it("при отправке продолжения сразу читает состав работы и текущий граф, сохраняя полную сверку при возврате", async () => {
    const { anchor, chat, scope } = openedChat(false, true, true);
    try {
      await vi.advanceTimersByTimeAsync(1);
      api.getRunGraph.mockClear();
      await chat.refreshAfterContinuation();
      expect(api.listRuns).toHaveBeenCalledTimes(2);
      expect(api.getRunGraph).toHaveBeenCalledTimes(1);
      expect(api.getRunGraph).toHaveBeenCalledWith(
        expect.objectContaining({ path: { runRef: anchor.ref } }),
      );
      window.dispatchEvent(new Event("focus"));
      await chat.refreshAfterContinuation();
      expect(api.getRunGraph).toHaveBeenCalledTimes(3);
    } finally {
      scope.stop();
    }
  });
  it("обновляет этап рабочей папки без изменения версии запуска и курсора графа", async () => {
    const { anchor, chat, scope, page } = openedChat(false, true);
    try {
      await vi.advanceTimersByTimeAsync(1);
      for (const reason of [
        "SAVING_WORKSPACE",
        "RESTORING_WORKSPACE",
        undefined,
      ] as const) {
        anchor.queueReason = reason;
        page.value = [{ ...anchor }];
        await vi.advanceTimersByTimeAsync(800);
        expect(chat.snapshot.value?.executions[0]?.run.queueReason).toBe(
          reason,
        );
      }
      expect(api.getRunGraph).toHaveBeenCalledTimes(4);
    } finally {
      scope.stop();
    }
  });

  it("доставляет 25 пар событий инструмента и хода без перечитывания работы и графа", async () => {
    const { scope, chat, append, stream } = openedChat();
    try {
      await vi.advanceTimersByTimeAsync(1000);
      for (let index = 0; index < 25; index++) {
        append("TOOL_CALL_RECORDED");
        await vi.advanceTimersByTimeAsync(4000);
        append("TURN_PROGRESS");
        await vi.advanceTimersByTimeAsync(4000);
      }
      stream.platformSequence += 50;
      await vi.advanceTimersByTimeAsync(2000);
      expect(chat.snapshot.value?.executions[0]?.events).toHaveLength(50);
      expect(chat.snapshot.value?.executions[0]?.graph.sequence).toBe(50);
      expect(api.listRuns).toHaveBeenCalledTimes(1);
      expect(api.getRunGraph).toHaveBeenCalledTimes(1);
      expect(api.listRunEvents).not.toHaveBeenCalled();
      expect(stream.acquireRun).toHaveBeenCalledTimes(1);
    } finally {
      scope.stop();
    }
  });
  it.each([true, false])(
    "очищает квитанцию при отзыве и повторно читает при том же курсоре, инициатор %s",
    async (initiator) => {
      const {
        scope,
        chat,
        events,
        append,
        artifactRevision,
        supportVerification,
      } = openedChat();
      const tool = () =>
        chat.snapshot.value?.executions[0]?.events[0]?.toolCall;
      try {
        await vi.advanceTimersByTimeAsync(1000);
        supportVerification.value++;
        await vi.advanceTimersByTimeAsync(1000);
        expect(api.listRunEvents).not.toHaveBeenCalled();
        append("TOOL_CALL_RECORDED", false, {
          ref: "tcl_read_file",
          tool: "read_file",
          state: "SUCCEEDED",
          durationMs: 10,
          grantRef: "vfc_original",
          safeResult: '{"artifact_ref":"art_original"}',
          safeParameters: {
            purpose: "PROJECT",
            ...(initiator ? { userActivity: { response: "file.txt" } } : {}),
          },
        });
        await vi.advanceTimersByTimeAsync(1000);
        const event = events[0];
        if (!event?.toolCall) throw new Error("Missing file event");
        expect(tool()).toEqual(event.toolCall);
        supportVerification.value++;
        await vi.advanceTimersByTimeAsync(1000);
        expect(tool()).toEqual(event.toolCall);
        const revoked = {
          ...event,
          toolCall: {
            ...event.toolCall,
            safeResult: "",
            grantRef: undefined,
            safeParameters: { activityRestricted: true },
          },
        };
        const pending = createDeferred<unknown>();
        api.listRunEvents.mockReturnValueOnce(pending.promise);
        supportVerification.value++;
        await vi.advanceTimersByTimeAsync(1000);
        expect(tool()).toEqual(event.toolCall);
        events[0] = revoked;
        artifactRevision.value++;
        expect(tool()?.safeResult).toBe("");
        expect(tool()?.grantRef).toBeUndefined();
        expect(tool()?.safeParameters).toEqual({ activityRefreshing: true });
        await vi.advanceTimersByTimeAsync(1000);
        expect(tool()).toEqual(revoked.toolCall);
        pending.resolve({
          data: { items: [event], complete: true },
          response: new Response(),
        });
        await vi.advanceTimersByTimeAsync(1000);
        expect(tool()).toEqual(revoked.toolCall);
        events[0] = event;
        artifactRevision.value++;
        await vi.advanceTimersByTimeAsync(1000);
        expect(tool()).toEqual(event.toolCall);
        events[0] = revoked;
        supportVerification.value++;
        await vi.advanceTimersByTimeAsync(1000);
        expect(tool()).toEqual(revoked.toolCall);
      } finally {
        scope.stop();
      }
    },
  );
  it("скрывает старую выдачу поиска при неполном ответе, сохраняя разрешённые вызовы", async () => {
    const {
      scope,
      chat,
      events,
      append,
      supportVerification,
      artifactRevision,
    } = openedChat();
    const tools = () =>
      chat.snapshot.value?.executions[0]?.events.map((event) => event.toolCall);
    try {
      await vi.advanceTimersByTimeAsync(1000);
      append("TOOL_CALL_RECORDED", false, {
        ref: "tcl_other",
        tool: "read_public_web",
        state: "SUCCEEDED",
        durationMs: 10,
        safeResult: "COMPLETED",
        safeParameters: { userActivity: { response: "other" } },
      });
      append("TOOL_CALL_RECORDED", false, {
        ref: "tcl_file_search",
        tool: "search_files",
        state: "SUCCEEDED",
        durationMs: 10,
        safeResult: "search_files:completed",
        safeParameters: {
          purpose: "PROJECT",
          userActivity: { response: "private.txt" },
        },
      });
      await vi.advanceTimersByTimeAsync(1000);
      expect(tools()).toEqual(events.map((event) => event.toolCall));
      api.listRunEvents.mockReturnValueOnce({
        data: { items: [], complete: true },
        response: new Response(),
      });
      supportVerification.value++;
      await vi.advanceTimersByTimeAsync(1000);
      expect(api.listRunEvents.mock.lastCall?.[0].query.afterSequence).toBe(1);
      expect(tools()?.[0]).toEqual(events[0]?.toolCall);
      expect(tools()?.[1]?.safeParameters).toEqual({
        activityRefreshing: true,
      });
      supportVerification.value++;
      await vi.advanceTimersByTimeAsync(1000);
      expect(tools()).toEqual(events.map((event) => event.toolCall));
      artifactRevision.value++;
      expect(tools()?.[0]).toEqual(events[0]?.toolCall);
      expect(tools()?.[1]?.safeParameters).toEqual({
        activityRefreshing: true,
      });
    } finally {
      scope.stop();
    }
  });
  it.each([
    "read_public_web",
    "context7_query_docs",
    "CODEX_SHELL",
    "delegate_agent",
  ])(
    "перечитывает %s с правами инициатора и удаляет ответ при отзыве",
    async (tool) => {
      const { scope, chat, append, events, integrationRevision } = openedChat();
      const details = () =>
        chat.snapshot.value?.executions[0]?.events[0]?.toolCall?.safeParameters
          .userActivity;
      try {
        await vi.advanceTimersByTimeAsync(1000);
        append("TOOL_CALL_RECORDED", false, {
          ref: "tcl_synthetic",
          state: "SUCCEEDED",
          durationMs: 12,
          safeResult: "",
          tool,
          safeParameters: { userActivity: { response: "Начало страницы" } },
        });
        await vi.advanceTimersByTimeAsync(1000);
        expect(details()).toEqual({ response: "Начало страницы" });
        const saved = events[0];
        if (!saved?.toolCall) throw new Error("Missing synthetic call");
        events[0] = {
          ...saved,
          toolCall: { ...saved.toolCall, safeParameters: {} },
        };
        integrationRevision.value++;
        expect(details()).toBeUndefined();
        const parameters = () =>
          chat.snapshot.value?.executions[0]?.events[0]?.toolCall
            ?.safeParameters;
        expect(parameters()).toEqual({ activityRefreshing: true });
        integrationRevision.value++;
        expect(parameters()).toEqual({ activityRefreshing: true });
        await vi.advanceTimersByTimeAsync(1000);
        expect(parameters()).toEqual({});
        expect(details()).toBeUndefined();
      } finally {
        scope.stop();
      }
    },
  );
  it.each([false, true])(
    "сбрасывает детали после отзыва в другой вкладке даже без фокуса и нового события чата, отладка %s",
    async (debug) => {
      const { scope, chat, append, events, integrationRevision } =
        openedChat(debug);
      const details = () =>
        chat.snapshot.value?.executions[0]?.events[0]?.toolCall?.safeParameters
          .searchActivity;
      try {
        await vi.advanceTimersByTimeAsync(1000);
        append("TOOL_CALL_RECORDED", false, {
          ref: "tcl_synthetic",
          state: "SUCCEEDED",
          durationMs: 12,
          safeResult: "",
          tool: "invoke_integration",
          safeParameters: { searchActivity: { search: "synthetic" } },
        });
        await vi.advanceTimersByTimeAsync(1000);
        expect(details()).toEqual({ search: "synthetic" });
        const saved = events[0];
        if (!saved?.toolCall) throw new Error("Missing synthetic call");
        events[0] = {
          ...saved,
          toolCall: { ...saved.toolCall, safeParameters: {} },
        };
        integrationRevision.value++;
        expect(details()).toBeUndefined();
        integrationRevision.value++;
        await vi.advanceTimersByTimeAsync(1000);
        expect(details()).toBeUndefined();
        expect(api.listRunEvents).toHaveBeenCalledTimes(2);
        expect(api.listRunEvents.mock.calls[1]?.[0].query.afterSequence).toBe(
          0,
        );
      } finally {
        scope.stop();
      }
    },
  );

  it.each(["invoke_integration", "CODEX_DYNAMIC_TOOL"])(
    "дочитывает поля %s без графа и перепроверяет их при возврате",
    async (tool) => {
      const { scope, chat, events, append } = openedChat();
      const key =
        tool === "invoke_integration" ? "searchActivity" : "workspaceActivity";
      const details = () =>
        chat.snapshot.value?.executions[0]?.events[1]?.toolCall?.safeParameters[
          key
        ];
      try {
        await vi.advanceTimersByTimeAsync(50);
        append("TURN_PROGRESS");
        await vi.advanceTimersByTimeAsync(20);
        append("TOOL_CALL_RECORDED", false, {
          ref: "tcl_synthetic",
          state: "SUCCEEDED",
          durationMs: 20,
          safeResult: "",
          tool,
          safeParameters: { namespace: "workspace", [key]: { test: true } },
        });
        append("TURN_PROGRESS");
        await vi.advanceTimersByTimeAsync(1000);
        expect(api.listRunEvents).toHaveBeenCalledTimes(1);
        expect(api.listRunEvents.mock.calls[0]?.[0].query.afterSequence).toBe(
          1,
        );
        expect(api.listRuns).toHaveBeenCalledTimes(1);
        expect(api.getRunGraph).toHaveBeenCalledTimes(1);
        expect(details()).toEqual({ test: true });
        const saved = events[1];
        if (!saved?.toolCall) throw new Error("Missing synthetic call");
        events[1] = {
          ...saved,
          toolCall: { ...saved.toolCall, safeParameters: {} },
        };
        window.dispatchEvent(new Event("focus"));
        expect(details()).toBeUndefined();
        await vi.advanceTimersByTimeAsync(1000);
        expect(api.listRunEvents).toHaveBeenCalledTimes(2);
        expect(details()).toBeUndefined();
        expect(chat.snapshot.value?.executions[0]?.events).toHaveLength(3);
      } finally {
        scope.stop();
      }
    },
  );
  it.each([false, true])(
    "при возврате отклоняет первый запоздалый ответ с отозванными подробностями, отладка %s",
    async (debug) => {
      const { scope, chat, append, events } = openedChat(debug);
      const pending = createDeferred<unknown>();
      const details = () =>
        chat.snapshot.value?.executions[0]?.events[0]?.toolCall?.safeParameters
          .workspaceActivity;
      try {
        await vi.advanceTimersByTimeAsync(50);
        api.listRunEvents.mockReturnValueOnce(pending.promise);
        append("TOOL_CALL_RECORDED", false, {
          ref: "tcl_synthetic",
          state: "SUCCEEDED",
          durationMs: 20,
          safeResult: "",
          tool: "CODEX_DYNAMIC_TOOL",
          safeParameters: {
            namespace: "workspace",
            workspaceActivity: { test: true },
          },
        });
        await vi.advanceTimersByTimeAsync(700);
        expect(api.listRunEvents).toHaveBeenCalledOnce();
        const old = events[0];
        if (!old?.toolCall) throw new Error("Missing synthetic call");
        events[0] = {
          ...old,
          toolCall: {
            ...old.toolCall,
            safeParameters: { namespace: "workspace" },
          },
        };
        window.dispatchEvent(new Event("focus"));
        pending.resolve({
          data: { items: [old], complete: true },
          response: new Response(),
        });
        await vi.advanceTimersByTimeAsync(10);
        expect(details()).toBeUndefined();
        await vi.advanceTimersByTimeAsync(1000);
        expect(api.listRunEvents).toHaveBeenCalledTimes(2);
        expect(chat.snapshot.value?.executions[0]?.events[0]?.ref).toBe(
          old.ref,
        );
        expect(details()).toBeUndefined();
      } finally {
        scope.stop();
      }
    },
  );

  it("повторяет ограниченное чтение списка после Retry-After без ручного обновления чата", async () => {
    api.listRuns.mockRejectedValueOnce(
      new AppProblem({
        status: 429,
        code: "RATE_LIMITED",
        retryable: true,
        kind: "unavailable",
        retryAfterSeconds: 1,
      }),
    );
    const { scope, chat } = openedChat();
    try {
      await vi.advanceTimersByTimeAsync(999);
      expect(api.listRuns).toHaveBeenCalledTimes(1);
      expect(chat.problem.value).toBeUndefined();
      await vi.advanceTimersByTimeAsync(5);
      expect(api.listRuns).toHaveBeenCalledTimes(2);
      expect(api.getRunGraph).toHaveBeenCalledTimes(1);
      expect(chat.snapshot.value?.executions).toHaveLength(1);
    } finally {
      scope.stop();
    }
  });
  it("дочитывает пропуск с последнего курсора и сверяет переходы", async () => {
    const { scope, chat, append } = openedChat();
    try {
      await vi.advanceTimersByTimeAsync(20);
      append("TURN_PROGRESS");
      await vi.advanceTimersByTimeAsync(20);
      append("TURN_PROGRESS", true);
      append("TOOL_CALL_RECORDED");
      await vi.advanceTimersByTimeAsync(1000);
      expect(api.listRunEvents).toHaveBeenCalledTimes(1);
      expect(api.listRunEvents.mock.calls[0]?.[0].query.afterSequence).toBe(1);
      expect(chat.snapshot.value?.executions[0]?.events).toHaveLength(3);
      append("DELEGATION_CREATED");
      await vi.advanceTimersByTimeAsync(1000);
      expect(api.listRuns).toHaveBeenCalledTimes(3);
      expect(chat.snapshot.value?.executions[0]?.events).toHaveLength(4);
    } finally {
      scope.stop();
    }
  });
  it("сверяет возврат и восстановление связи один раз, не обновляет закрытый чат", async () => {
    const { scope, stream, active, page, anchor } = openedChat();
    try {
      await vi.advanceTimersByTimeAsync(1000);
      stream.platformState.state = "recovering";
      await vi.advanceTimersByTimeAsync(10);
      stream.platformState.state = "live";
      window.dispatchEvent(new Event("focus"));
      document.dispatchEvent(new Event("visibilitychange"));
      await vi.advanceTimersByTimeAsync(1000);
      expect(api.listRuns).toHaveBeenCalledTimes(2);
      page.value = [{ ...anchor, state: "SUCCEEDED" }];
      await vi.advanceTimersByTimeAsync(1000);
      expect(api.listRuns).toHaveBeenCalledTimes(3);
      window.dispatchEvent(new Event("focus"));
      active.value = false;
      await vi.advanceTimersByTimeAsync(1000);
      expect(api.listRuns).toHaveBeenCalledTimes(3);
    } finally {
      scope.stop();
    }
  });
  it("при отладке дочитывает подробности с debug без повторной загрузки всех графов", async () => {
    const { scope, append, chat } = openedChat(true);
    try {
      await vi.advanceTimersByTimeAsync(50);
      append("TURN_PROGRESS");
      await vi.advanceTimersByTimeAsync(1000);
      expect(api.listRunEvents.mock.calls[0]?.[0].query.debug).toBe(true);
      expect(api.getRunGraph).toHaveBeenCalledTimes(1);
      expect(api.listRuns).toHaveBeenCalledTimes(1);
      expect(chat.snapshot.value?.executions[0]?.graph.sequence).toBe(1);
      append("TOOL_CALL_RECORDED");
      await vi.advanceTimersByTimeAsync(1000);
      expect(api.listRunEvents.mock.calls[1]?.[0].query).toMatchObject({
        afterSequence: 1,
        debug: true,
      });
      expect(api.getRunGraph).toHaveBeenCalledTimes(1);
      append("DELEGATION_CREATED");
      await vi.advanceTimersByTimeAsync(1000);
      expect(api.getRunGraph).toHaveBeenCalledTimes(2);
      expect(chat.snapshot.value?.executions[0]?.events).toHaveLength(3);
    } finally {
      scope.stop();
    }
  });
  it("ключ навигации не меняется от прогресса и событий соседнего проекта", () => {
    const run = runActivityFixture({
      activitySummary: "Работа",
      lastEventSequence: 0,
    });
    const initial = workCatalogKey(run.projectRef, [run]);
    expect(
      workCatalogKey(run.projectRef, [
        { ...run, version: 35, lastEventSequence: 33 },
        { ...run, projectRef: "prj_other" },
      ]),
    ).toBe(initial);
    expect(
      workCatalogKey(run.projectRef, [{ ...run, title: "Новая тема" }]),
    ).not.toBe(initial);
    expect(
      workCatalogKey(run.projectRef, [{ ...run, state: "CANCELLED" }]),
    ).not.toBe(initial);
  });
});
