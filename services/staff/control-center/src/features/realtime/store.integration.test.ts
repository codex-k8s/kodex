import { createPinia, setActivePinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type {
  Run,
  RunEvent,
  RunGraph,
} from "@/shared/api/generated/openapi/types.gen";
import { AppProblem } from "@/shared/api/problem";

vi.mock("@/shared/config/runtime", () => ({
  runtimeConfig: () => ({ realtimeUrl: "wss://kodex.example/api/v1" }),
}));
vi.mock("@/shared/api/mutation", () => ({
  csrfToken: () => "csrf-test-value-with-sufficient-length-000000000000",
}));
vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

const ticketApi = vi.hoisted(() => ({
  requestRealtimeTicket: vi.fn<() => Promise<string>>(),
}));
vi.mock("./ticket", () => ticketApi);

import { usePlatformStore } from "@/features/platform/store";
import { useAccessStore } from "@/features/access/store";
import { useProvidersStore } from "@/features/providers/store";
import { workflowRetrySnapshot } from "@/test/workflow-retry-snapshot";
import {
  gatewayRecoveryIntervalMs,
  useRealtimeStore,
  webSocketHandshakeTimeoutMs,
  sessionResumeTimeoutMs,
} from "@/features/realtime/store";

type SocketListener = (event: {
  data?: string;
  code?: number;
  reason?: string;
}) => void;

class FakeWebSocket {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSED = 3;
  static instances: FakeWebSocket[] = [];

  readonly listeners = new Map<string, SocketListener[]>();
  readonly sent: string[] = [];
  readonly url: string;
  readonly protocols: string[];
  readyState = FakeWebSocket.CONNECTING;
  closeCode?: number;
  closeReason?: string;

  constructor(url: string, protocols: string[]) {
    this.url = url;
    this.protocols = protocols;
    FakeWebSocket.instances.push(this);
  }

  addEventListener(type: string, listener: SocketListener): void {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), listener]);
  }

  removeEventListener(type: string, listener: SocketListener): void {
    this.listeners.set(
      type,
      (this.listeners.get(type) ?? []).filter((value) => value !== listener),
    );
  }

  send(value: string): void {
    this.sent.push(value);
  }

  close(code = 1000, reason = ""): void {
    if (code !== 1000 && (code < 3000 || code > 4999))
      throw new DOMException("Недопустимый код закрытия", "InvalidAccessError");
    this.receiveClose(code, reason);
  }

  receiveClose(code: number, reason: string): void {
    this.closeCode = code;
    this.closeReason = reason;
    this.readyState = FakeWebSocket.CLOSED;
    for (const listener of this.listeners.get("close") ?? [])
      listener({ code, reason });
  }

  emit(type: string, data?: string): void {
    for (const listener of this.listeners.get(type) ?? []) listener({ data });
  }

  open(): void {
    this.readyState = FakeWebSocket.OPEN;
    this.emit("open");
  }

  message(value: unknown): void {
    this.emit("message", JSON.stringify(value));
  }
}

const scheduled = new Map<number, { callback: () => void; delay: number }>();
let nextTimerID = 0;
const windowEvents = new Map<string, () => void>();
const authoritativeRunSequences = new Map<string, number>();

async function flushProcessing(): Promise<void> {
  for (let index = 0; index < 50; index += 1) await Promise.resolve();
}

function runScheduled(delay?: number): void {
  const entry = [...scheduled.entries()].find(
    ([, timer]) => delay === undefined || timer.delay === delay,
  );
  if (!entry) throw new Error("Expected scheduled callback is absent");
  scheduled.delete(entry[0]);
  entry[1].callback();
}

function sent(socket: FakeWebSocket, index: number): Record<string, unknown> {
  return JSON.parse(socket.sent[index] ?? "{}") as Record<string, unknown>;
}

function socketAt(index: number): FakeWebSocket {
  const socket = FakeWebSocket.instances[index];
  if (!socket) throw new Error(`WebSocket ${String(index)} was not created`);
  return socket;
}

function providerSnapshot(
  socket: FakeWebSocket,
  overrides: Record<string, unknown> = {},
) {
  return {
    type: "PLATFORM_SNAPSHOT",
    requestRef: requestRef(socket),
    streamKind: "PLATFORM",
    streamRef: "PLATFORM",
    cursor: 3,
    mode: "BOOTSTRAP",
    kind: "PROVIDER_ACCOUNT",
    snapshot: {
      catalog: {
        accounts: [{ ref: "pacc_primary", version: 1 }],
        page: {},
        nextActions: [],
        providerDefinitions: [],
        providerDefinitionsPage: {},
        runtimes: [],
        ...overrides,
      },
    },
  };
}

function graph(runRef: string, sequence = 1): RunGraph {
  return { runRef, revision: sequence, sequence, nodes: [], edges: [] };
}

function event(runRef: string, sequence: number): RunEvent {
  return {
    ref: `event_${runRef}_${String(sequence)}`,
    runRef,
    sequence,
    graphRevision: sequence,
    type: "RUN_STATE_CHANGED",
    summary: "Выполнение продолжается",
    occurredAt: "2026-08-23T00:00:03Z",
    run: {
      ref: runRef,
      version: sequence,
      state: "RUNNING",
      graphRevision: sequence,
      lastEventSequence: sequence,
      usage: {
        totalTokens: 0,
        inputTokens: 0,
        cachedInputTokens: 0,
        cacheWriteInputTokens: 0,
        outputTokens: 0,
        reasoningOutputTokens: 0,
        modelContextWindow: 0,
      },
      artifactRefs: [],
      gateRefs: [],
      nextActions: ["OPEN", "CANCEL"],
    },
  };
}

function hydrateRun(
  platform: ReturnType<typeof usePlatformStore>,
  runRef: string,
  sequence: number,
): void {
  platform.graphs[runRef] = graph(runRef, sequence);
  platform.events[runRef] = Object.fromEntries(
    Array.from({ length: sequence }, (_, index) => {
      const next = index + 1;
      return [next, event(runRef, next)];
    }),
  );
}

function resumeRequest(socket: FakeWebSocket): Record<string, unknown> {
  return sent(socket, 0);
}

function requestRef(socket: FakeWebSocket): string {
  return String(resumeRequest(socket).requestRef);
}

function runEnvelope(
  socket: FakeWebSocket,
  runRef: string,
  value: Record<string, unknown>,
): Record<string, unknown> {
  return {
    requestRef: requestRef(socket),
    streamKind: "RUN",
    streamRef: runRef,
    ...value,
  };
}

function runSnapshot(
  socket: FakeWebSocket,
  runRef: string,
  sequence = 1,
): Record<string, unknown> {
  authoritativeRunSequences.set(runRef, sequence);
  return runEnvelope(socket, runRef, {
    type: "RUN_GRAPH_SNAPSHOT",
    cursor: sequence,
    snapshot: graph(runRef, sequence),
    runs: [fullRun(runRef, sequence)],
  });
}

function fullRun(ref: string, sequence: number): Run {
  return {
    ...event(ref, sequence).run,
    ref,
    version: sequence,
    rootRunRef: ref,
    graphRevision: sequence,
    lastEventSequence: sequence,
    projectRef: "project_realtime01",
    sessionRef: "session_realtime01",
    sessionReadiness: {
      sessionRef: "session_realtime01",
      storageState: "LIVE",
      reason: "NO_SESSION_BLOCKER",
    },
    source: "CONTROL_CENTER",
    target: {
      type: "AGENT",
      ref: "agent_realtime01",
      displayName: "Сотрудник",
      version: 1,
    },
    title: "Синтетический запуск",
    titleSource: "SERVER_DEFAULT",
    activitySummary: "",
    initiator: { ref: "actor_realtime01", displayName: "Владелец" },
    attempt: 1,
    createdAt: "2026-08-23T00:00:03Z",
    artifactRefs: [],
    gateRefs: [],
    nextActions: [],
    state: "RUNNING",
    usage: event(ref, sequence).run.usage,
  };
}

async function readyRelease(socket: FakeWebSocket, capable: boolean) {
  socket.open();
  socket.message({
    type: "PLATFORM_READY",
    requestRef: requestRef(socket),
    streamKind: "PLATFORM",
    streamRef: "PLATFORM",
    cursor: 0,
    availableKinds: [],
  });
  socket.message({
    type: "SESSION_READY",
    requestRef: requestRef(socket),
    ...(capable ? { releaseUpdateWatch: true } : {}),
    streams: [{ streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 }],
  });
  await flushProcessing();
}

async function unavailablePlatform(socket: FakeWebSocket) {
  socket.message({
    type: "STREAM_PROBLEM",
    requestRef: requestRef(socket),
    streamKind: "PLATFORM",
    streamRef: "PLATFORM",
    cursor: 0,
    status: 503,
    code: "PLATFORM_UNAVAILABLE",
    title: "Недоступно",
    retryable: true,
  });
  await flushProcessing();
}

describe("browser-session realtime multiplexer", () => {
  it("обновляет защищённую карточку релиза в текущем сокете, закрывает просроченный снимок и пересоединяет наблюдение", async () => {
    const store = useRealtimeStore();
    const changed = vi.fn();
    store.openPlatform();
    const stop = store.watchReleaseUpdate(changed);

    await flushProcessing();
    const legacy = socketAt(0);
    await readyRelease(legacy, false);
    expect(legacy.sent).toHaveLength(1);
    expect(changed).not.toHaveBeenCalled();

    store.refreshSession();
    await flushProcessing();
    const socket = socketAt(1);
    await readyRelease(socket, true);
    const current = sent(socket, 1);
    expect(current).toEqual({
      type: "WATCH_RELEASE_UPDATE",
      requestRef: current.requestRef,
    });
    socket.message({
      type: "RELEASE_UPDATE_WATCH_STATUS",
      requestRef: "request_old_release_fixture",
      outcome: "READY",
      report: { status: "NOT_CHECKED" },
    });
    await flushProcessing();
    expect(changed).not.toHaveBeenCalled();

    const report = {
      status: "NO_RELEASE_TAGS",
      channel: "stable",
      checkedAt: "2026-12-06T16:50:00.000Z",
    };
    const started = Date.now();
    const now = vi.spyOn(Date, "now").mockReturnValue(started);
    try {
      socket.message({
        type: "RELEASE_UPDATE_WATCH_STATUS",
        requestRef: current.requestRef,
        outcome: "READY",
        report,
        validUntil: new Date(started + 1234).toISOString(),
      });
      await flushProcessing();
      expect(changed).toHaveBeenLastCalledWith(report);
      const expiry = [...scheduled.values()].find(
        (timer) => timer.delay === 1234,
      );
      expect(expiry).toBeDefined();
      now.mockReturnValue(started + 1234);
      expiry?.callback();
      expect(changed).toHaveBeenLastCalledWith(null);
    } finally {
      now.mockRestore();
    }
    socket.message({
      type: "RELEASE_UPDATE_WATCH_STATUS",
      requestRef: current.requestRef,
      outcome: "READY",
      report: { ...report, channel: "rc" },
    });
    await flushProcessing();
    expect(changed).toHaveBeenLastCalledWith({ ...report, channel: "rc" });
    store.refreshSession();
    expect(changed).toHaveBeenLastCalledWith(null, "INTERRUPTED");
    await flushProcessing();
    const rejoined = socketAt(2);
    await readyRelease(rejoined, true);
    const latest = sent(rejoined, 1);
    expect(latest.requestRef).not.toBe(current.requestRef);
    rejoined.message({
      type: "RELEASE_UPDATE_WATCH_STATUS",
      requestRef: latest.requestRef,
      outcome: "READY",
      report: { status: "NOT_CHECKED" },
    });
    await flushProcessing();
    expect(changed).toHaveBeenLastCalledWith({ status: "NOT_CHECKED" });
    rejoined.message({
      type: "RELEASE_UPDATE_WATCH_STATUS",
      requestRef: latest.requestRef,
      outcome: "FORBIDDEN",
    });
    await flushProcessing();
    expect(changed).toHaveBeenLastCalledWith(null);
    stop();
    expect(sent(rejoined, 2)).toEqual({
      type: "UNWATCH_RELEASE_UPDATE",
      requestRef: latest.requestRef,
    });
    rejoined.message({
      type: "RELEASE_UPDATE_WATCH_STATUS",
      requestRef: latest.requestRef,
      outcome: "READY",
      report,
    });
    await flushProcessing();
    expect(changed).toHaveBeenLastCalledWith(null);
    expect(rejoined.readyState).toBe(FakeWebSocket.OPEN);
    store.closeAll();
  });

  it("ограничивает паузу в наблюдении релиза исходным допуском и не продлевает её повторами", async () => {
    const store = useRealtimeStore();
    const changed = vi.fn();
    store.openPlatform();
    store.watchReleaseUpdate(changed);
    await flushProcessing();
    const socket = socketAt(0);
    await readyRelease(socket, true);
    const envelope = {
      type: "RELEASE_UPDATE_WATCH_STATUS",
      requestRef: sent(socket, 1).requestRef,
    };
    const report = { status: "NOT_CHECKED" };
    const start = Date.now();
    const now = vi.spyOn(Date, "now").mockReturnValue(start);
    try {
      socket.message({
        ...envelope,
        outcome: "READY",
        report,
        validUntil: new Date(start + 1337).toISOString(),
      });
      await flushProcessing();
      socket.message({ ...envelope, outcome: "UNAVAILABLE" });
      await flushProcessing();
      expect(changed).toHaveBeenLastCalledWith(null, "INTERRUPTED");
      const original = [...scheduled.values()].find(
        (timer) => timer.delay === 1337,
      );
      expect(original).toBeDefined();
      now.mockReturnValue(start + 1000);
      socket.message({ ...envelope, outcome: "UNAVAILABLE" });
      await flushProcessing();
      expect(changed).toHaveBeenCalledTimes(2);
      now.mockReturnValue(start + 1337);
      original?.callback();
      expect(changed).toHaveBeenLastCalledWith(null);
      socket.message({ ...envelope, outcome: "READY", report });
      await flushProcessing();
      socket.message({ ...envelope, outcome: "UNAVAILABLE" });
      await flushProcessing();
      const pause = [...scheduled.values()].find(
        (timer) => timer.delay === 30000,
      );
      expect(pause).toBeDefined();
      // Приостанавливаем таймер, как в фоновой вкладке. Поздний READY
      // всё равно должен сначала удалить прежнюю форму.
      now.mockReturnValue(start + 40000);
      socket.message({ ...envelope, outcome: "READY", report });
      await flushProcessing();
      expect(changed.mock.calls.slice(-2)).toEqual([[null], [report]]);
      pause?.callback();
      expect(changed).toHaveBeenLastCalledWith(report);
      socket.message({ ...envelope, outcome: "UNAVAILABLE" });
      socket.message({ ...envelope, outcome: "FORBIDDEN" });
      await flushProcessing();
      expect(changed.mock.calls.slice(-2)).toEqual([
        [null, "INTERRUPTED"],
        [null],
      ]);
    } finally {
      now.mockRestore();
      store.closeAll();
    }
  });

  it.each([
    { code: 1000, reason: "", paused: true },
    { code: 1000, reason: "SESSION_TERMINAL", paused: false },
    { code: 1008, reason: "", paused: false },
    { code: 4002, reason: "INVALID_SESSION_READY", paused: false },
  ])(
    "при закрытии $code «$reason» удерживает форму только на время восстановления",
    async ({ code, reason, paused }) => {
      const store = useRealtimeStore();
      const changed = vi.fn();
      store.openPlatform();
      store.watchReleaseUpdate(changed);
      await flushProcessing();
      const socket = socketAt(0);
      await readyRelease(socket, true);
      socket.message({
        type: "RELEASE_UPDATE_WATCH_STATUS",
        requestRef: sent(socket, 1).requestRef,
        outcome: "READY",
        report: { status: "NOT_CHECKED" },
      });
      await flushProcessing();
      socket.receiveClose(code, reason);
      expect(changed.mock.calls.at(-1)).toEqual(
        paused ? [null, "INTERRUPTED"] : [null],
      );
      store.closeAll();
      expect(changed).toHaveBeenLastCalledWith(null);
      expect(scheduled.size).toBe(0);
    },
  );

  it("скрывает карточку после разрыва и удаляет отложенную форму при смене области до переподключения", async () => {
    const store = useRealtimeStore();
    const changed = vi.fn();
    store.openPlatform();
    store.watchReleaseUpdate(changed);
    await flushProcessing();
    const socket = socketAt(0);
    await readyRelease(socket, true);
    socket.message({
      type: "RELEASE_UPDATE_WATCH_STATUS",
      requestRef: sent(socket, 1).requestRef,
      outcome: "READY",
      report: { status: "NOT_CHECKED" },
    });
    await flushProcessing();
    socket.receiveClose(1012, "SERVER_RESTART");
    expect(changed).toHaveBeenLastCalledWith(null, "INTERRUPTED");
    store.changeProjectScope();
    expect(changed).toHaveBeenLastCalledWith(null);
    store.closeAll();
  });

  it("наблюдает только открытую область Telegram, восстанавливает её и игнорирует запоздалый кадр", async () => {
    const store = useRealtimeStore();
    const shared = vi.fn();
    const personal = vi.fn();
    const projectRef = "prj_fixture01";
    store.openPlatform();
    const stopShared = store.watchTelegramChannel(
      projectRef,
      "PROJECT",
      shared,
    );
    async function ready(socket: FakeWebSocket, capable: boolean) {
      socket.open();
      socket.message({
        type: "PLATFORM_READY",
        requestRef: requestRef(socket),
        streamKind: "PLATFORM",
        streamRef: "PLATFORM",
        cursor: 0,
        availableKinds: [],
      });
      socket.message({
        type: "SESSION_READY",
        requestRef: requestRef(socket),
        ...(capable ? { telegramChannelWatch: true } : {}),
        streams: [{ streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 }],
      });
      await flushProcessing();
    }
    await flushProcessing();
    const legacy = socketAt(0);
    await ready(legacy, false);
    expect(legacy.sent).toHaveLength(1);
    store.refreshSession();
    await flushProcessing();
    const socket = socketAt(1);
    await ready(socket, true);
    const initial = sent(socket, 1);
    expect(initial).toMatchObject({
      type: "WATCH_TELEGRAM_CHANNEL",
      projectRef,
      audience: "PROJECT",
    });
    const stopPersonal = store.watchTelegramChannel(
      projectRef,
      "PERSONAL",
      personal,
    );
    const selected = sent(socket, 2);
    expect(selected).toMatchObject({
      type: "WATCH_TELEGRAM_CHANNEL",
      projectRef,
      audience: "PERSONAL",
    });
    stopShared();
    expect(socket.sent).toHaveLength(3);
    socket.message({
      ...initial,
      type: "TELEGRAM_CHANNEL_STATUS",
      status: "CHANGED",
    });
    socket.message({
      ...selected,
      type: "TELEGRAM_CHANNEL_STATUS",
      status: "FORBIDDEN",
    });
    await flushProcessing();
    expect(shared).not.toHaveBeenCalled();
    expect(personal).toHaveBeenCalledExactlyOnceWith("FORBIDDEN");
    store.refreshSession();
    await flushProcessing();
    const recovered = socketAt(2);
    await ready(recovered, true);
    const rejoined = sent(recovered, 1);
    expect(rejoined).toMatchObject({
      type: "WATCH_TELEGRAM_CHANNEL",
      projectRef,
      audience: "PERSONAL",
    });
    recovered.message({
      ...rejoined,
      type: "TELEGRAM_CHANNEL_STATUS",
      status: "READY",
    });
    await flushProcessing();
    expect(personal).toHaveBeenLastCalledWith("READY");
    stopPersonal();
    expect(sent(recovered, 2)).toEqual({
      type: "UNWATCH_TELEGRAM_CHANNEL",
      requestRef: rejoined.requestRef,
    });
    recovered.message({
      ...rejoined,
      type: "TELEGRAM_CHANNEL_STATUS",
      status: "CHANGED",
    });
    await flushProcessing();
    expect(personal).toHaveBeenCalledTimes(2);
    store.closeAll();
  });
  it("SERVER retry получает RUN_READY и восстанавливается на новом socket без HTTP resync", async () => {
    const store = useRealtimeStore(),
      platform = usePlatformStore();
    const runRef = "run_realtime01";
    store.openRun(runRef);
    await flushProcessing();
    const sendSnapshot = async (socket: FakeWebSocket) => {
      const value = workflowRetrySnapshot(fullRun(runRef, 7), 3, true);
      socket.open();
      socket.message(
        runEnvelope(socket, runRef, {
          type: "RUN_GRAPH_SNAPSHOT",
          cursor: 7,
          snapshot: value.graph,
          runs: value.runs,
        }),
      );
      socket.message(
        runEnvelope(socket, runRef, { type: "RUN_READY", cursor: 7 }),
      );
      socket.message({
        type: "SESSION_READY",
        requestRef: requestRef(socket),
        streams: [
          { streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 },
          { streamKind: "RUN", streamRef: runRef, cursor: 7 },
        ],
      });
      await flushProcessing();
      expect(store.state[runRef]?.state).toBe("live");
      expect(platform.hasRunReadinessSnapshot(runRef, 7)).toBe(true);
      expect(platform.loadRun).not.toHaveBeenCalled();
    };
    await sendSnapshot(socketAt(0));
    store.refreshSession();
    await flushProcessing();
    await sendSnapshot(socketAt(1));
    store.closeAll();
  });
  it("сохраняет PARTIAL snapshot и COMPLETE0 delta, отвергая неизвестное качество", async () => {
    const store = useRealtimeStore(),
      platform = usePlatformStore();
    store.openRun("run_realtime01");
    store.openRun("run_realtime02");
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    const initial = runSnapshot(socket, "run_realtime01");
    const run = (initial.runs as Run[]).find(
      (value) => value.ref === "run_realtime01",
    );
    if (!run) throw new Error("Synthetic run snapshot is missing");
    run.usage = {
      ...run.usage,
      completeness: "PARTIAL",
      totalTokens: 100,
      inputTokens: 100,
    };
    socket.message(initial);
    await flushProcessing();
    expect(platform.runs.run_realtime01?.usage).toMatchObject({
      completeness: "PARTIAL",
      totalTokens: 100,
    });
    socket.message(runSnapshot(socket, "run_realtime02"));
    await flushProcessing();
    const completed = event("run_realtime02", 2);
    completed.run.usage.completeness = "COMPLETE";
    socket.message(
      runEnvelope(socket, "run_realtime02", {
        type: "RUN_EVENT",
        cursor: 2,
        event: completed,
      }),
    );
    await flushProcessing();
    expect(platform.runs.run_realtime02?.usage).toMatchObject({
      completeness: "COMPLETE",
      totalTokens: 0,
    });
    const malformed = event("run_realtime02", 3);
    Object.assign(malformed.run.usage, { completeness: "INVALID" });
    socket.message(
      runEnvelope(socket, "run_realtime02", {
        type: "RUN_EVENT",
        cursor: 3,
        event: malformed,
      }),
    );
    await flushProcessing();
    expect(platform.runs.run_realtime02?.usage).toMatchObject({
      completeness: "COMPLETE",
      totalTokens: 0,
    });
    expect(platform.graphs.run_realtime02?.sequence).toBe(2);
    expect(platform.events.run_realtime02?.[3]).toBeUndefined();
    store.closeAll();
  });

  it("отзыв организации закрывает проект, не пытаясь снова войти после отказа", async () => {
    const { memoryStorage } = await import("@/test-utils/memory-storage");
    const { setUnauthorizedHandler } = await import("@/shared/api/problem");
    const { ownerInvalidationSignal } =
      await import("@/shared/api/owner-lifetime");
    const { useSessionStore } = await import("@/features/session/store");
    const { disposePinia } = await import("pinia");
    const use = vi.fn<(plugin: ReturnType<typeof createPinia>) => void>();
    vi.stubGlobal(
      "document",
      Object.assign(new EventTarget(), {
        visibilityState: "visible",
        hidden: false,
        documentElement: { dataset: {} },
      }),
    );
    vi.stubGlobal(
      "window",
      Object.assign(new EventTarget(), {
        setTimeout: window.setTimeout,
        clearTimeout: window.clearTimeout,
        localStorage: memoryStorage(),
        sessionStorage: memoryStorage(),
      }),
    );
    vi.stubGlobal("BroadcastChannel", undefined);
    const fetch = vi.fn();
    vi.stubGlobal("fetch", fetch);
    // Настоящий main.ts связывает сигнал потери сеанса с очисткой хранилищ.
    // Вместо отрисовки и внешних запросов оставляем только регистрацию Pinia.
    const mount = vi.fn();
    vi.doMock("vue", async () => ({
      ...(await vi.importActual<typeof import("vue")>("vue")),
      createApp: () => ({ use, mount }),
    }));
    vi.doMock("@/app/i18n", () => ({ i18n: {} }));
    vi.doMock("@/app/router", () => ({ router: { beforeEach: vi.fn() } }));
    vi.doMock("@/App.vue", () => ({ default: {} }));
    vi.doMock("@/shared/api/client", () => ({ configureApiClient: vi.fn() }));
    vi.doMock("@/shared/config/runtime", () => ({
      loadRuntimeConfig: vi.fn(),
    }));
    setUnauthorizedHandler(null);
    try {
      await import("@/main");
      await flushProcessing();
      expect(mount).toHaveBeenCalledOnce();
      const pinia = use.mock.calls[0]?.[0];
      expect(pinia).toBeDefined();
      const session = useSessionStore(pinia);
      const platform = usePlatformStore(pinia);
      const store = useRealtimeStore(pinia);
      session.phase = "authenticated";
      const scope = ownerInvalidationSignal();
      ticketApi.requestRealtimeTicket.mockClear();
      store.openPlatform();
      await flushProcessing();
      const first = socketAt(0);
      await readyRelease(first, false);
      platform.applyPlatformSnapshot("PROJECT", undefined, {
        catalog: {
          projects: [{ ref: "project_open", version: 1 }],
          nextActions: [],
        },
      });
      hydrateRun(platform, "run_realtime01", 1);
      expect(platform.projects.project_open).toBeDefined();
      expect(platform.graphs.run_realtime01).toBeDefined();
      await unavailablePlatform(first);
      expect(session.phase).toBe("authenticated");
      expect(platform.projects.project_open).toBeDefined();
      expect(platform.graphs.run_realtime01).toBeDefined();
      expect(scope.aborted).toBe(false);
      runScheduled(1000);
      await flushProcessing();
      const second = socketAt(1);
      second.open();
      second.message({
        type: "SESSION_PROBLEM",
        requestRef: requestRef(second),
        status: 401,
        code: "SESSION_EXPIRED",
        title: "Session expired",
        retryable: false,
      });
      await flushProcessing();
      expect(session.phase).toBe("unauthenticated");
      expect(platform.graphs.run_realtime01).toBeUndefined();
      expect(scope.aborted).toBe(true);
      expect(platform.projects.project_open).toBeUndefined();
      window.dispatchEvent(new Event("online"));
      window.dispatchEvent(new Event("focus"));
      await flushProcessing();
      expect(ticketApi.requestRealtimeTicket).toHaveBeenCalledTimes(2);
      expect(fetch).not.toHaveBeenCalled();
      expect(scheduled.size).toBe(0);
    } finally {
      setUnauthorizedHandler(null);
      const pinia = use.mock.calls[0]?.[0];
      if (pinia) disposePinia(pinia);
      for (const id of [
        "vue",
        "@/app/i18n",
        "@/app/router",
        "@/App.vue",
        "@/shared/api/client",
        "@/shared/config/runtime",
      ])
        vi.doUnmock(id);
    }
  });
  it("terminal SESSION_PROBLEM останавливает reconnect", async () => {
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    socket.message({
      type: "SESSION_PROBLEM",
      status: 401,
      code: "SESSION_EXPIRED",
      title: "Session expired",
      retryable: false,
    });
    await flushProcessing();
    windowEvents.get("online")?.();
    await flushProcessing();
    expect(FakeWebSocket.instances).toHaveLength(1);
    expect(scheduled.size).toBe(0);
    expect(socket.closeReason).toBe("SESSION_TERMINAL");
    store.closeAll();
  });
  it("поздний ticket не открывает socket после закрытия store", async () => {
    let complete!: (ticket: string) => void;
    ticketApi.requestRealtimeTicket.mockReturnValueOnce(
      new Promise((resolve) => {
        complete = resolve;
      }),
    );
    const store = useRealtimeStore();
    store.openPlatform();
    store.closeAll();
    complete("t".repeat(43));
    await flushProcessing();
    expect(FakeWebSocket.instances).toHaveLength(0);
  });

  it("retired CONNECTING socket не отправляет resume и закрывается после open", async () => {
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const socket = socketAt(0);
    store.closeAll();
    expect(socket.closeReason).toBeUndefined();
    socket.open();
    expect(socket.sent).toEqual([]);
    expect(socket.closeReason).toBe("STORE_CLOSED");
    expect(FakeWebSocket.instances).toHaveLength(1);
  });
  beforeEach(() => {
    setActivePinia(createPinia());
    ticketApi.requestRealtimeTicket.mockResolvedValue("t".repeat(43));
    FakeWebSocket.instances = [];
    scheduled.clear();
    nextTimerID = 0;
    windowEvents.clear();
    authoritativeRunSequences.clear();
    const platform = usePlatformStore();
    vi.spyOn(platform, "loadRun").mockImplementation((runRef) => {
      const sequence = authoritativeRunSequences.get(runRef);
      if (sequence !== undefined) hydrateRun(platform, runRef, sequence);
      return Promise.resolve();
    });
    vi.spyOn(Math, "random").mockReturnValue(0);
    vi.stubGlobal("WebSocket", FakeWebSocket);
    vi.stubGlobal("navigator", { onLine: true });
    let identifier = 0;
    vi.stubGlobal("crypto", {
      randomUUID: () =>
        "00000000-0000-4000-8000-" + String(++identifier).padStart(12, "0"),
    });
    vi.stubGlobal("window", {
      setTimeout: (callback: () => void, delay = 0) => {
        nextTimerID += 1;
        scheduled.set(nextTimerID, { callback, delay });
        return nextTimerID;
      },
      clearTimeout: (timer: number) => scheduled.delete(timer),
      addEventListener: (type: string, listener: () => void) => {
        windowEvents.set(type, listener);
      },
      removeEventListener: (type: string) => {
        windowEvents.delete(type);
      },
    });
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it("закрытие одного чата сохраняет подписку соседнего экрана", async () => {
    const store = useRealtimeStore();
    store.openRun("run_realtime01");
    const releaseFirst = store.acquireRun("run_realtime01");
    const releaseSecond = store.acquireRun("run_realtime01");
    await flushProcessing();
    expect(FakeWebSocket.instances).toHaveLength(1);
    releaseFirst();
    releaseFirst();
    store.closeRun("run_realtime01");
    expect(store.state.run_realtime01).toBeDefined();
    expect(socketAt(0).readyState).toBe(FakeWebSocket.CONNECTING);
    releaseSecond();
    expect(store.state.run_realtime01).toBeUndefined();
    // CONNECTING закрывается штатным lifecycle после open, без browser warning.
    socketAt(0).open();
    expect(socketAt(0).readyState).toBe(FakeWebSocket.CLOSED);
  });

  it("поздний release прежней сессии не закрывает новую подписку", async () => {
    const store = useRealtimeStore();
    const releaseOld = store.acquireRun("run_realtime01");
    await flushProcessing();
    store.closeAll();
    const releaseNew = store.acquireRun("run_realtime01");
    await flushProcessing();
    releaseOld();
    expect(store.state.run_realtime01).toBeDefined();
    releaseNew();
    expect(store.state.run_realtime01).toBeUndefined();
  });

  it("открывает один session socket и возобновляет platform с двумя run", async () => {
    const store = useRealtimeStore();
    store.openPlatform();
    store.openRun("run_realtime01");
    store.openRun("run_realtime02");

    await flushProcessing();
    expect(FakeWebSocket.instances).toHaveLength(1);
    const socket = socketAt(0);
    expect(socket.url).toBe(
      "wss://kodex.example/api/v1/session/stream?locale=ru",
    );
    expect(socket.protocols).toEqual([
      "kodex.session.v2",
      "csrf.csrf-test-value-with-sufficient-length-000000000000",
      `ticket.${"t".repeat(43)}`,
    ]);

    socket.open();
    expect(resumeRequest(socket)).toEqual({
      type: "SESSION_RESUME",
      requestRef: "00000000000040008000000000000001",
      platformAfterSequence: 0,
      platformSnapshotRequired: true,
      runs: [
        { runRef: "run_realtime01", afterSequence: 0 },
        { runRef: "run_realtime02", afterSequence: 0 },
      ],
    });
    store.closeAll();
  });

  it("повторяет соединение, если открытый socket не подтвердил SESSION_RESUME", async () => {
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const first = socketAt(0);
    first.open();

    expect(store.platformState.state).toBe("recovering");
    runScheduled(sessionResumeTimeoutMs);
    expect(first.closeReason).toBe("SESSION_RESUME_TIMEOUT");
    expect(store.platformState.state).toBe("offline");
    runScheduled(1_000);
    await flushProcessing();
    expect(FakeWebSocket.instances).toHaveLength(2);
    store.closeAll();
  });

  it("повторяет соединение, если SESSION_READY не завершилось готовностью платформы", async () => {
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    socket.message({
      type: "SESSION_READY",
      requestRef: requestRef(socket),
      streams: [{ streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 }],
    });
    await flushProcessing();

    expect(store.platformState.state).toBe("recovering");
    runScheduled(sessionResumeTimeoutMs);
    expect(socket.closeReason).toBe("SESSION_RESUME_TIMEOUT");
    expect(store.platformState.state).toBe("offline");
    store.closeAll();
  });

  it("продолжает начальную загрузку при проверенных снимках, но не ждёт дольше минуты", async () => {
    const store = useRealtimeStore();
    const clock = vi.spyOn(performance, "now").mockReturnValue(0);
    try {
      store.openPlatform();
      await flushProcessing();
      const socket = socketAt(0);
      socket.open();
      const initial = [...scheduled.values()][0];
      clock.mockReturnValue(25_000);
      socket.message(providerSnapshot(socket));
      await flushProcessing();
      initial?.callback();
      expect(socket.readyState).toBe(FakeWebSocket.OPEN);
      expect(store.platformState.state).toBe("recovering");
      clock.mockReturnValue(49_000);
      socket.message({
        ...providerSnapshot(socket),
        kind: "WORKFLOW",
        snapshot: { catalog: { workflows: [] } },
      });
      await flushProcessing();
      expect([...scheduled.values()].map(({ delay }) => delay)).toEqual([
        11_000,
      ]);
      runScheduled(11_000);
      expect(socket.closeReason).toBe("SESSION_RESUME_TIMEOUT");
      runScheduled(1_000);
      await flushProcessing();
      const next = socketAt(1);
      next.open();
      expect(resumeRequest(next).platformSnapshotRequired).toBe(true);
    } finally {
      clock.mockRestore();
      store.closeAll();
    }
  });

  it("потеря heartbeat после готовности восстанавливает чат с подтверждённого курсора", async () => {
    const store = useRealtimeStore();
    store.openPlatform();
    store.openRun("run_realtime01");
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    socket.message({
      type: "PLATFORM_READY",
      requestRef: requestRef(socket),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 7,
      availableKinds: ["RUN"],
    });
    socket.message(runSnapshot(socket, "run_realtime01", 2));
    socket.message(
      runEnvelope(socket, "run_realtime01", { type: "RUN_READY", cursor: 2 }),
    );
    socket.message({
      type: "SESSION_READY",
      requestRef: requestRef(socket),
      streams: [
        { streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 7 },
        { streamKind: "RUN", streamRef: "run_realtime01", cursor: 2 },
      ],
    });
    await flushProcessing();
    const stale = [...scheduled.values()][0];
    socket.message({
      type: "STREAM_HEARTBEAT",
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 7,
      serverTime: "2026-08-23T00:00:04Z",
    });
    await flushProcessing();
    expect(stale?.delay).toBe(60_000);
    stale?.callback();
    expect(store.platformState.state).toBe("live");
    expect(store.state.run_realtime01?.state).toBe("live");
    runScheduled(60_000);
    expect(socket.closeReason).toBe("SESSION_HEARTBEAT_TIMEOUT");
    expect(store.platformState.state).toBe("offline");
    expect(store.state.run_realtime01?.state).toBe("offline");
    // Повтор с курсором тоже может потребовать чтения полных каталогов.
    const request = vi.fn(
      (_name: string, _options: LockOptions, start: () => Promise<void>) =>
        start(),
    );
    vi.stubGlobal("navigator", { onLine: true, locks: { request } });
    runScheduled(1_000);
    await flushProcessing();
    expect(request).toHaveBeenCalledTimes(1);
    runScheduled(1500);
    const next = socketAt(1);
    next.open();
    expect(resumeRequest(next)).toMatchObject({
      platformAfterSequence: 7,
      platformSnapshotRequired: false,
      runs: [{ runRef: "run_realtime01", afterSequence: 2 }],
    });
    store.closeAll();
    expect(scheduled.size).toBe(0);
  });

  it("снимает таймаут после подтверждения SESSION_READY и PLATFORM_READY", async () => {
    const access = useAccessStore();
    access.realtimeScopeKey = "prj_old";
    access.subjects = [{ ref: "usr_old" } as (typeof access.subjects)[number]];
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    socket.message({
      type: "SESSION_READY",
      requestRef: requestRef(socket),
      streams: [{ streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 }],
    });
    socket.message({
      type: "PLATFORM_READY",
      requestRef: requestRef(socket),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 0,
      availableKinds: [],
    });
    await flushProcessing();

    expect(access.realtimeScopeKey).toBeUndefined();
    expect(access.subjects).toEqual([]);
    expect(socket.readyState).toBe(FakeWebSocket.OPEN);
    expect(
      [...scheduled.values()].some(
        (timer) => timer.delay === sessionResumeTimeoutMs,
      ),
    ).toBe(false);
    store.closeAll();
  });

  it.each(["platform-first", "session-first"])(
    "успешный полный resume сбрасывает бюджет для восьми resync подряд: %s",
    async (order) => {
      const store = useRealtimeStore();
      store.openPlatform();
      store.openRun("run_realtime01");
      await flushProcessing();

      for (let index = 0; index < 8; index += 1) {
        const socket = socketAt(index);
        socket.open();
        socket.message(runSnapshot(socket, "run_realtime01"));
        socket.message(
          runEnvelope(socket, "run_realtime01", {
            type: "RUN_READY",
            cursor: 1,
          }),
        );
        const platformReady = {
          type: "PLATFORM_READY",
          requestRef: requestRef(socket),
          streamKind: "PLATFORM",
          streamRef: "PLATFORM",
          cursor: 0,
          availableKinds: ["RUN"],
        };
        const sessionReady = {
          type: "SESSION_READY",
          requestRef: requestRef(socket),
          streams: [
            { streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 },
            { streamKind: "RUN", streamRef: "run_realtime01", cursor: 1 },
          ],
        };
        socket.message(
          order === "platform-first" ? platformReady : sessionReady,
        );
        socket.message(
          order === "platform-first" ? sessionReady : platformReady,
        );
        await flushProcessing();
        expect(store.platformState.state).toBe("live");
        expect(store.state.run_realtime01?.state).toBe("live");

        socket.message({
          type: "PLATFORM_RESYNC_REQUIRED",
          requestRef: requestRef(socket),
          streamKind: "PLATFORM",
          streamRef: "PLATFORM",
          cursor: 0,
          reason: "AUTHORITATIVE_READ_REQUIRED",
        });
        await flushProcessing();
        expect(socket.closeReason).toBe("PLATFORM_RESYNC_REQUIRED");
        expect(store.platformState.attempt).toBe(1);
        runScheduled(1_000);
        await flushProcessing();
        expect(FakeWebSocket.instances).toHaveLength(index + 2);
      }
      store.closeAll();
    },
  );

  it.each(["initial", "unconfirmed", "live-valid", "live-invalid"])(
    "сохраняет LIVE лишь для проверенного snapshot подтверждённой сессии: %s",
    async (mode) => {
      const store = useRealtimeStore();
      const platform = usePlatformStore();
      store.openPlatform();
      store.openRun("run_realtime01");
      await flushProcessing();
      const socket = socketAt(0);
      socket.open();
      socket.message({
        type: "PLATFORM_READY",
        requestRef: requestRef(socket),
        streamKind: "PLATFORM",
        streamRef: "PLATFORM",
        cursor: 0,
        availableKinds: ["RUN"],
      });
      socket.message(runSnapshot(socket, "run_realtime01"));
      if (mode !== "initial") {
        socket.message(
          runEnvelope(socket, "run_realtime01", {
            type: "RUN_READY",
            cursor: 1,
          }),
        );
      }
      if (mode.startsWith("live-")) {
        socket.message({
          type: "SESSION_READY",
          requestRef: requestRef(socket),
          streams: [
            { streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 },
            { streamKind: "RUN", streamRef: "run_realtime01", cursor: 1 },
          ],
        });
        socket.message(
          runEnvelope(socket, "run_realtime01", {
            type: "STREAM_HEARTBEAT",
            cursor: 1,
            serverTime: "2026-08-23T00:00:04Z",
          }),
        );
      }
      await flushProcessing();
      const next = runSnapshot(socket, "run_realtime01", 2);
      socket.message(mode === "live-invalid" ? { ...next, runs: [] } : next);
      await flushProcessing();

      if (mode === "live-invalid") {
        expect(socket.closeCode).toBe(4002);
        expect(socket.closeReason).toBe("INVALID_SESSION_ENVELOPE");
        expect(store.state.run_realtime01?.state).not.toBe("live");
        expect(platform.graphs.run_realtime01?.sequence).toBe(1);
        expect(platform.runs.run_realtime01?.version).toBe(1);
      } else {
        expect(socket.readyState).toBe(FakeWebSocket.OPEN);
        expect(platform.graphs.run_realtime01?.sequence).toBe(2);
        expect(platform.runs.run_realtime01?.version).toBe(2);
        expect(store.state.run_realtime01?.state).toBe(
          mode === "live-valid" ? "live" : "recovering",
        );
        if (mode === "live-valid")
          expect(store.state.run_realtime01?.lastHeartbeat).toBe(
            "2026-08-23T00:00:04Z",
          );
      }
      expect(platform.loadRun).not.toHaveBeenCalled();
      store.closeAll();
    },
  );

  it.each([1006, 1011, 1012, 1013])(
    "переходит на редкое восстановление после разрыва %i без повторной отправки действий",
    async (code) => {
      const store = useRealtimeStore();
      store.openPlatform();
      await flushProcessing();
      for (let index = 0; index <= 6; index++) {
        const socket = socketAt(index);
        socket.open();
        socket.receiveClose(code, "CONNECTION_LOST");
        if (index < 6) {
          runScheduled(Math.min(10_000, 1000 * 2 ** index));
          await flushProcessing();
        }
      }
      expect([...scheduled.values()].map(({ delay }) => delay)).toEqual([
        gatewayRecoveryIntervalMs,
      ]);
      runScheduled(gatewayRecoveryIntervalMs);
      await flushProcessing();
      const recovered = socketAt(7);
      recovered.open();
      expect(recovered.sent).toHaveLength(1);
      expect(resumeRequest(recovered)).toMatchObject({
        type: "SESSION_RESUME",
        platformSnapshotRequired: true,
      });
      store.closeAll();
      expect(scheduled.size).toBe(0);
    },
  );

  it("разносит начало полных синхронизаций вкладок, не ожидая окончания работы первого сокета", async () => {
    let tail = Promise.resolve();
    const locks = {
      request: vi.fn(
        (_name: string, _options: LockOptions, start: () => Promise<void>) =>
          (tail = tail.then(start)),
      ),
    };
    vi.stubGlobal("navigator", { onLine: true, locks });
    const first = useRealtimeStore();
    first.openPlatform();
    await flushProcessing();
    expect(FakeWebSocket.instances).toHaveLength(1);
    first.refreshSession();
    await flushProcessing();
    expect(locks.request).toHaveBeenCalledTimes(2);
    expect(ticketApi.requestRealtimeTicket).toHaveBeenCalledTimes(1);
    runScheduled(700);
    await flushProcessing();
    expect(ticketApi.requestRealtimeTicket).toHaveBeenCalledTimes(2);
    runScheduled(700);
    first.closeAll();
  });

  it.each([true, false])(
    "при зависании другой вкладки учитывает отмену подписки (%s)",
    async (cancel) => {
      let waiting: AbortSignal | undefined;
      vi.stubGlobal("navigator", {
        onLine: true,
        locks: {
          request: (_name: string, options: LockOptions) => {
            waiting = options.signal;
            return new Promise<void>(() => {});
          },
        },
      });
      const store = useRealtimeStore();
      store.openPlatform();
      await flushProcessing();
      expect(ticketApi.requestRealtimeTicket).not.toHaveBeenCalled();
      if (cancel) store.closeAll();
      else runScheduled(7500);
      await flushProcessing();
      expect(waiting?.aborted).toBe(true);
      expect(ticketApi.requestRealtimeTicket).toHaveBeenCalledTimes(
        cancel ? 0 : 1,
      );
      store.closeAll();
    },
  );

  it("при запрете Web Locks выдача билета проходит обычным путём один раз", async () => {
    vi.stubGlobal("navigator", {
      onLine: true,
      locks: { request: () => Promise.reject(new Error("denied")) },
    });
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    expect(ticketApi.requestRealtimeTicket).toHaveBeenCalledTimes(1);
    store.closeAll();
  });

  it("выдерживает Retry-After билета при подписке и восстанавливается после серии ограничений", async () => {
    const store = useRealtimeStore();
    const limited = new AppProblem({
      status: 429,
      code: "RATE_LIMITED",
      kind: "unavailable",
      retryable: true,
      retryAfterSeconds: 7,
    });
    ticketApi.requestRealtimeTicket.mockRejectedValue(limited);
    store.openPlatform();
    await flushProcessing();
    store.openRun("run_realtime01");
    windowEvents.get("online")?.();
    await flushProcessing();
    expect(ticketApi.requestRealtimeTicket).toHaveBeenCalledTimes(1);
    for (const delay of [7000, 7000, 7000, 8000, 10000, 10000]) {
      runScheduled(delay);
      await flushProcessing();
    }
    ticketApi.requestRealtimeTicket.mockResolvedValue("t".repeat(43));
    runScheduled(gatewayRecoveryIntervalMs);
    await flushProcessing();
    expect(FakeWebSocket.instances).toHaveLength(1);
    const restored = socketAt(0);
    restored.open();
    expect(resumeRequest(restored)).toMatchObject({ type: "SESSION_RESUME" });
    store.closeAll();
    expect(scheduled.size).toBe(0);
  });

  it("смена проекта, обновление сеанса и возврат документа не обходят Retry-After", async () => {
    const store = useRealtimeStore();
    const clock = vi.spyOn(Date, "now").mockReturnValue(100_000);
    try {
      ticketApi.requestRealtimeTicket.mockRejectedValueOnce(
        new AppProblem({
          status: 429,
          code: "RATE_LIMITED",
          kind: "unavailable",
          retryable: true,
          retryAfterSeconds: 7,
        }),
      );
      store.openPlatform();
      await flushProcessing();
      const stale = [...scheduled.values()][0];
      clock.mockReturnValue(102_000);
      store.changeProjectScope();
      store.refreshSession(true);
      windowEvents.get("kodex:document-requests-suspended")?.();
      windowEvents.get("kodex:document-requests-resumed")?.();
      store.openRun("run_realtime01");
      windowEvents.get("online")?.();
      stale?.callback();
      await flushProcessing();
      expect(ticketApi.requestRealtimeTicket).toHaveBeenCalledTimes(1);
      expect([...scheduled.values()].map(({ delay }) => delay)).toEqual([
        5_000,
      ]);
      clock.mockReturnValue(107_000);
      runScheduled(5_000);
      await flushProcessing();
      expect(ticketApi.requestRealtimeTicket).toHaveBeenCalledTimes(2);
      const socket = socketAt(0);
      socket.open();
      expect(resumeRequest(socket).runs).toEqual([
        { runRef: "run_realtime01", afterSequence: 0 },
      ]);
    } finally {
      clock.mockRestore();
      store.closeAll();
    }
  });
  it("новая подписка не ускоряет повтор билета после обрыва handshake", async () => {
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    socketAt(0).receiveClose(1006, "UPGRADE_FAILED");
    store.openRun("run_realtime01");
    await flushProcessing();
    expect(ticketApi.requestRealtimeTicket).toHaveBeenCalledTimes(1);
    runScheduled(1_000);
    await flushProcessing();
    expect(ticketApi.requestRealtimeTicket).toHaveBeenCalledTimes(2);
    store.closeAll();
  });
  it("возвращается после долгого отсутствия сети по событию online", async () => {
    vi.stubGlobal("navigator", { onLine: false });
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    for (let i = 0; i < 7 && scheduled.size; i++) {
      runScheduled();
      await flushProcessing();
    }
    expect(FakeWebSocket.instances).toHaveLength(0);
    vi.stubGlobal("navigator", { onLine: true });
    windowEvents.get("online")?.();
    await flushProcessing();
    expect(FakeWebSocket.instances).toHaveLength(1);
    const restored = socketAt(0);
    restored.open();
    expect(resumeRequest(restored)).toMatchObject({ type: "SESSION_RESUME" });
    store.closeAll();
    expect(scheduled.size).toBe(0);
  });

  it.each(["socket-open", "platform-only", "session-only", "invalid-session"])(
    "не сбрасывает шесть последовательных retry при неполном resume: %s",
    async (partial) => {
      const store = useRealtimeStore();
      store.openPlatform();
      store.openRun("run_realtime01");
      await flushProcessing();

      // Прежний предел: начальное соединение и шесть повторных попыток.
      for (let index = 0; index <= 6; index += 1) {
        const socket = socketAt(index);
        socket.open();
        if (partial === "platform-only" || partial === "invalid-session") {
          socket.message({
            type: "PLATFORM_READY",
            requestRef: requestRef(socket),
            streamKind: "PLATFORM",
            streamRef: "PLATFORM",
            cursor: 0,
            availableKinds: [],
          });
        }
        if (partial === "session-only") {
          socket.message(runSnapshot(socket, "run_realtime01"));
          socket.message({
            type: "SESSION_READY",
            requestRef: requestRef(socket),
            streams: [
              { streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 },
              { streamKind: "RUN", streamRef: "run_realtime01", cursor: 1 },
            ],
          });
        }
        if (partial === "invalid-session") {
          socket.message({
            type: "SESSION_READY",
            requestRef: requestRef(socket),
            streams: [
              { streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 },
              { streamKind: "RUN", streamRef: "run_foreign01", cursor: 1 },
            ],
          });
        }
        await flushProcessing();
        if (partial === "invalid-session") {
          expect(socket.closeReason).toBe("INVALID_SESSION_READY");
          expect(socket.closeCode).toBe(4002);
        } else {
          runScheduled(sessionResumeTimeoutMs);
          expect(socket.closeReason).toBe("SESSION_RESUME_TIMEOUT");
        }
        if (index < 6) {
          expect(store.platformState.attempt).toBe(index + 1);
          runScheduled(Math.min(10_000, 500 * 2 ** Math.min(index + 1, 5)));
          await flushProcessing();
          expect(FakeWebSocket.instances).toHaveLength(index + 2);
        } else {
          expect(store.state.run_realtime01?.attempt).toBe(6);
          expect(scheduled.size).toBe(0);
          expect(FakeWebSocket.instances).toHaveLength(7);
        }
      }
      store.closeAll();
    },
  );

  it.each([
    {
      scenario: "обычный reconnect",
      gatewayOutage: false,
      unauthorized: false,
    },
    {
      scenario: "длительная недоступность шлюза",
      gatewayOutage: true,
      unauthorized: false,
    },
    {
      scenario: "отзыв сессии после простоя",
      gatewayOutage: true,
      unauthorized: true,
    },
  ])(
    "восстанавливает текущую подписку только при действующей сессии: $scenario",
    async ({ gatewayOutage, unauthorized }) => {
      const store = useRealtimeStore();
      const providers = useProvidersStore();
      store.openPlatform();
      await flushProcessing();
      const first = socketAt(0);
      first.open();
      first.message({
        type: "PLATFORM_SNAPSHOT",
        requestRef: requestRef(first),
        streamKind: "PLATFORM",
        streamRef: "PLATFORM",
        cursor: 3,
        mode: "BOOTSTRAP",
        kind: "PROVIDER_ACCOUNT",
        snapshot: {
          catalog: {
            accounts: [{ ref: "pacc_primary", version: 1 }],
            page: {},
            nextActions: [],
            providerDefinitions: [],
            providerDefinitionsPage: {},
            runtimes: [],
          },
        },
      });
      first.message({
        type: "PLATFORM_READY",
        requestRef: requestRef(first),
        streamKind: "PLATFORM",
        streamRef: "PLATFORM",
        cursor: 3,
        availableKinds: ["PROVIDER_ACCOUNT"],
      });
      await flushProcessing();

      first.receiveClose(1006, "CONNECTION_LOST");
      if (gatewayOutage) {
        ticketApi.requestRealtimeTicket.mockRejectedValue(
          new AppProblem({
            status: 502,
            code: "GATEWAY_UNAVAILABLE",
            retryable: true,
            kind: "unavailable",
          }),
        );
        for (const delay of [1000, 2000, 4000, 8000, 10_000, 10_000]) {
          runScheduled(delay);
          await flushProcessing();
        }
        expect(FakeWebSocket.instances).toHaveLength(1);
        expect(store.platformState).toMatchObject({
          state: "offline",
          attempt: 6,
        });
        expect([...scheduled.values()].map(({ delay }) => delay)).toEqual([
          gatewayRecoveryIntervalMs,
        ]);
        if (unauthorized) {
          ticketApi.requestRealtimeTicket.mockRejectedValue(
            new AppProblem({
              status: 401,
              code: "AUTHENTICATION_REQUIRED",
              retryable: false,
              kind: "unauthorized",
            }),
          );
        } else
          ticketApi.requestRealtimeTicket.mockResolvedValue("r".repeat(43));
      }
      runScheduled();
      await flushProcessing();
      if (unauthorized) {
        expect(FakeWebSocket.instances).toHaveLength(1);
        expect(store.platformState.state).toBe("offline");
        expect(scheduled.size).toBe(0);
        store.closeAll();
        return;
      }
      const second = socketAt(1);
      second.open();
      expect(resumeRequest(second)).toMatchObject({
        platformAfterSequence: 3,
        platformSnapshotRequired: false,
      });
      second.message({
        type: "PLATFORM_READY",
        requestRef: requestRef(second),
        streamKind: "PLATFORM",
        streamRef: "PLATFORM",
        cursor: 3,
      });
      await flushProcessing();

      expect(second.readyState).toBe(FakeWebSocket.OPEN);
      expect(store.platformState.state).toBe("live");
      expect(providers.accounts.map((item) => item.ref)).toEqual([
        "pacc_primary",
      ]);
      store.closeAll();
    },
  );

  it("закрывает initial session при PLATFORM_READY без полного bootstrap", async () => {
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    socket.message({
      type: "PLATFORM_READY",
      requestRef: requestRef(socket),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 0,
    });
    await flushProcessing();

    expect(socket.closeCode).toBe(4002);
    expect(socket.closeReason).toBe("INVALID_SESSION_ENVELOPE");
    store.closeAll();
  });

  it("принимает пустой полный bootstrap на ненулевом cursor", async () => {
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    socket.message({
      type: "PLATFORM_READY",
      requestRef: requestRef(socket),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 9,
      availableKinds: [],
    });
    await flushProcessing();

    expect(socket.readyState).toBe(FakeWebSocket.OPEN);
    expect(store.platformSequence).toBe(9);
    expect(store.platformState.state).toBe("live");
    store.closeAll();
  });

  it("принимает PLATFORM heartbeat без requestRef и применяет продление и отзыв речи", async () => {
    const store = useRealtimeStore();
    const platform = usePlatformStore();
    const speech = vi.spyOn(platform, "applySpeechAvailability");
    store.openPlatform();
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    socket.message({
      type: "PLATFORM_READY",
      requestRef: requestRef(socket),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 9,
      availableKinds: [],
    });
    await flushProcessing();
    const heartbeat = {
      type: "STREAM_HEARTBEAT",
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 9,
      serverTime: "2026-10-26T10:00:00Z",
    };
    const renewal = {
      available: true,
      reason: "READY",
      validUntil: "2026-10-26T10:00:30Z",
    };
    socket.message({ ...heartbeat, speechTranscription: renewal });
    await flushProcessing();
    expect(speech).toHaveBeenLastCalledWith(renewal);
    expect(store.platformState.lastHeartbeat).toBe(heartbeat.serverTime);
    const denied = { available: false, reason: "STT_PERMISSION_DENIED" };
    socket.message({ ...heartbeat, speechTranscription: denied });
    await flushProcessing();
    expect(speech).toHaveBeenLastCalledWith(denied);
    expect(speech).toHaveBeenCalledTimes(2);
    expect(socket.readyState).toBe(FakeWebSocket.OPEN);
    store.closeAll();
    socket.message({ ...heartbeat, speechTranscription: renewal });
    await flushProcessing();
    expect(speech).toHaveBeenCalledTimes(2);
  });

  it.each([
    ["cursor", { cursor: 8 }],
    ["stream", { streamRef: "PLATFORM_OTHER" }],
    ["speech", { speechTranscription: { available: "true", reason: "READY" } }],
    ["bootstrap", {}],
  ])(
    "закрывает недопустимый PLATFORM heartbeat: %s",
    async (reason, overrides) => {
      const store = useRealtimeStore();
      const platform = usePlatformStore();
      const speech = vi.spyOn(platform, "applySpeechAvailability");
      store.openPlatform();
      await flushProcessing();
      const socket = socketAt(0);
      socket.open();
      if (reason !== "bootstrap") {
        socket.message({
          type: "PLATFORM_READY",
          requestRef: requestRef(socket),
          streamKind: "PLATFORM",
          streamRef: "PLATFORM",
          cursor: 9,
          availableKinds: [],
        });
        await flushProcessing();
      }
      socket.message({
        type: "STREAM_HEARTBEAT",
        streamKind: "PLATFORM",
        streamRef: "PLATFORM",
        cursor: reason === "bootstrap" ? 0 : 9,
        serverTime: "2026-10-26T10:00:00Z",
        speechTranscription: {
          available: true,
          reason: "READY",
          validUntil: "2026-10-26T10:00:30Z",
        },
        ...overrides,
      });
      await flushProcessing();
      expect(speech).not.toHaveBeenCalled();
      expect(socket.closeCode).toBe(4002);
      expect(socket.closeReason).toBe("INVALID_SESSION_ENVELOPE");
      store.closeAll();
    },
  );

  it("после обрыва частичного bootstrap запрашивает полный snapshot", async () => {
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const first = socketAt(0);
    first.open();
    first.message({
      type: "PLATFORM_SNAPSHOT",
      requestRef: requestRef(first),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 4,
      mode: "BOOTSTRAP",
      kind: "PROJECT",
      snapshot: { catalog: { projects: [], page: {} } },
    });
    await flushProcessing();
    first.receiveClose(1006, "CONNECTION_LOST");
    runScheduled();
    await flushProcessing();
    const second = socketAt(1);
    second.open();

    expect(resumeRequest(second)).toMatchObject({
      platformAfterSequence: 4,
      platformSnapshotRequired: true,
    });
    store.closeAll();
  });

  it("после временного отказа платформы запрашивает полный снимок без ожидания ошибочного heartbeat", async () => {
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const first = socketAt(0);
    first.open();
    const platform = {
      requestRef: requestRef(first),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 0,
    };
    first.message({ ...platform, type: "PLATFORM_READY", availableKinds: [] });
    first.message({
      type: "SESSION_READY",
      requestRef: requestRef(first),
      streams: [{ streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 }],
    });
    await flushProcessing();
    expect(store.platformState.state).toBe("live");
    await unavailablePlatform(first);
    expect(first.closeReason).toBe("PLATFORM_UNAVAILABLE");
    expect(store.platformState.problemCode).toBe("PLATFORM_UNAVAILABLE");
    expect([...scheduled.values()].map(({ delay }) => delay)).toEqual([1_000]);
    runScheduled(1_000);
    await flushProcessing();
    const second = socketAt(1);
    second.open();
    expect(resumeRequest(second).platformSnapshotRequired).toBe(true);
    store.closeAll();
  });

  it("закрывает старые соединения сразу, а снимки после общего продления запрашивает вразброс", async () => {
    const tabs = Array.from({ length: 9 }, () =>
      useRealtimeStore(createPinia()),
    );
    for (const tab of tabs) tab.openPlatform();
    await flushProcessing();
    const previous = [...FakeWebSocket.instances];
    for (const socket of previous) await readyRelease(socket, false);
    for (const [index, tab] of tabs.entries()) {
      if (index) vi.mocked(Math.random).mockReturnValueOnce(index / 10);
      tab.refreshSession(index > 0);
      expect(tab.platformState.state).toBe("connecting");
    }
    expect(
      previous.every((socket) => socket.closeReason === "SESSION_RENEWED"),
    ).toBe(true);
    await flushProcessing();
    expect(FakeWebSocket.instances).toHaveLength(10);
    expect([...scheduled.values()].map(({ delay }) => delay)).toEqual([
      300,
      600,
      900,
      1200,
      1500,
      1800,
      2100,
      2400,
      webSocketHandshakeTimeoutMs,
    ]);
    runScheduled(300);
    await flushProcessing();
    await readyRelease(socketAt(9), false);
    const firstObserver = socketAt(10);
    firstObserver.open();
    expect(resumeRequest(firstObserver).platformSnapshotRequired).toBe(true);
    const stale = [...scheduled.values()][0];
    for (const tab of tabs) tab.closeAll();
    stale?.callback();
    await flushProcessing();
    expect(FakeWebSocket.instances).toHaveLength(11);
    expect(scheduled.size).toBe(0);
  });

  it.each([false, true])(
    "разносит переподключения девяти вкладок после общего отказа платформы (скрыты %s)",
    async (hidden) => {
      vi.stubGlobal(
        "document",
        Object.assign(new EventTarget(), {
          hidden,
          visibilityState: hidden ? "hidden" : "visible",
        }),
      );
      const tabs = Array.from({ length: 9 }, () =>
        useRealtimeStore(createPinia()),
      );
      for (const tab of tabs) tab.openPlatform();
      await flushProcessing();
      expect(FakeWebSocket.instances).toHaveLength(tabs.length);
      for (const socket of FakeWebSocket.instances)
        await readyRelease(socket, false);
      const timers = () => [...scheduled.values()].map(({ delay }) => delay);
      expect(timers().filter((delay) => delay === 45_000)).toHaveLength(
        hidden ? tabs.length : 0,
      );
      expect(timers().filter((delay) => delay !== 45_000)).toEqual(
        tabs.map(() => 60_000),
      );
      for (const [index, socket] of FakeWebSocket.instances.entries()) {
        vi.mocked(Math.random).mockReturnValueOnce(index / 10);
        await unavailablePlatform(socket);
      }
      const waits = timers().filter((delay) => delay !== 45_000);
      expect(waits).toHaveLength(tabs.length);
      expect(new Set(waits).size).toBe(tabs.length);
      expect(Math.min(...waits)).toBe(1_000);
      expect(Math.max(...waits)).toBeLessThan(hidden ? 4_000 : 2_000);
      if (hidden)
        expect(new Set(waits.map((ms) => Math.floor(ms / 1000))).size).toBe(3);
      for (const tab of tabs) tab.closeAll();
      expect(scheduled.size).toBe(0);
    },
  );

  it("увеличивает паузу после коротких успехов до устойчивого heartbeat без отказа в новых подписках", async () => {
    const now = vi.spyOn(performance, "now").mockReturnValue(0);
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const delays = [1000, 2000, 4000, 8000, 10000, 10000, 10000, 1000];
    for (const [index, delay] of delays.entries()) {
      const start = index * 60_000;
      now.mockReturnValue(start);
      const socket = socketAt(index);
      await readyRelease(socket, false);
      expect(store.platformState.state).toBe("live");
      now.mockReturnValue(
        start + (index === delays.length - 1 ? 30_000 : 15_000),
      );
      socket.message({
        type: "STREAM_HEARTBEAT",
        streamKind: "PLATFORM",
        streamRef: "PLATFORM",
        cursor: 0,
        serverTime: new Date(performance.now()).toISOString(),
      });
      await flushProcessing();
      if (index === 1) socket.receiveClose(1013, "BACKPRESSURE_EXCEEDED");
      else if (index === 2) socket.receiveClose(1006, "CONNECTION_LOST");
      else await unavailablePlatform(socket);
      expect(store.platformState.state).toBe("offline");
      expect([...scheduled.values()].map(({ delay }) => delay)).toEqual([
        delay,
      ]);
      runScheduled(delay);
      await flushProcessing();
      expect(FakeWebSocket.instances).toHaveLength(index + 2);
    }
    await readyRelease(socketAt(delays.length), false);
    store.closeAll();
    expect(scheduled.size).toBe(0);
  });

  it("после SESSION_PROBLEM требует новый полный platform snapshot", async () => {
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const first = socketAt(0);
    first.open();
    first.message({
      type: "PLATFORM_READY",
      requestRef: requestRef(first),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 0,
      availableKinds: [],
    });
    first.message({
      type: "SESSION_PROBLEM",
      status: 503,
      code: "SESSION_UNAVAILABLE",
      title: "Session unavailable",
      retryable: true,
    });
    await flushProcessing();
    first.receiveClose(1006, "CONNECTION_LOST");
    runScheduled();
    await flushProcessing();
    const second = socketAt(1);
    second.open();

    expect(resumeRequest(second)).toMatchObject({
      platformAfterSequence: 0,
      platformSnapshotRequired: true,
    });
    store.closeAll();
  });

  it("загружает аккаунты, определения провайдеров и runtime одним снимком", async () => {
    const store = useRealtimeStore();
    const platform = usePlatformStore();
    const providers = useProvidersStore();
    store.openPlatform();
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    socket.message({
      type: "PLATFORM_SNAPSHOT",
      requestRef: requestRef(socket),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 0,
      mode: "BOOTSTRAP",
      kind: "PROVIDER_ACCOUNT",
      snapshot: {
        catalog: {
          accounts: [{ ref: "pacc_primary", version: 1 }],
          page: {},
          nextActions: [],
          providerDefinitions: [{ key: "openai-codex" }],
          providerDefinitionsPage: {},
          runtimes: [{ ref: "runtime_primary", ready: true }],
        },
      },
    });
    await flushProcessing();

    expect(providers.accounts.map((item) => item.ref)).toEqual([
      "pacc_primary",
    ]);
    expect(providers.definitions.map((item) => item.key)).toEqual([
      "openai-codex",
    ]);
    expect(Object.keys(platform.runtimes)).toEqual(["runtime_primary"]);
    store.closeAll();
  });

  it("не применяет старый снимок аккаунтов после обновления сессии", async () => {
    const store = useRealtimeStore();
    const providers = useProvidersStore();
    store.openPlatform();
    await flushProcessing();
    const old = socketAt(0);
    old.open();
    old.message(providerSnapshot(old));
    old.message({
      type: "PLATFORM_READY",
      requestRef: requestRef(old),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 3,
      availableKinds: ["PROVIDER_ACCOUNT"],
    });
    await flushProcessing();
    expect(providers.accounts[0]?.version).toBe(1);
    store.refreshSession();
    await flushProcessing();
    const current = socketAt(1);
    current.open();
    expect(resumeRequest(current)).toMatchObject({
      platformSnapshotRequired: true,
    });
    old.message(
      providerSnapshot(old, {
        accounts: [{ ref: "pacc_primary", version: 99 }],
      }),
    );
    await flushProcessing();
    expect(providers.accounts[0]?.version).toBe(1);
    current.message(
      providerSnapshot(current, {
        accounts: [{ ref: "pacc_primary", version: 2 }],
      }),
    );
    await flushProcessing();
    expect(providers.accounts[0]?.version).toBe(2);
    store.closeAll();
  });

  it("не применяет часть повреждённого снимка каталога аккаунтов", async () => {
    const store = useRealtimeStore();
    const providers = useProvidersStore();
    store.openPlatform();
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    socket.message(providerSnapshot(socket, { runtimes: null }));
    await flushProcessing();
    expect(socket.readyState).toBe(FakeWebSocket.CLOSED);
    expect(providers.accounts).toEqual([]);
    store.closeAll();
  });

  it("загружает управляемые конфигурации и курсоры только из realtime-снимка", async () => {
    const store = useRealtimeStore();
    const platform = usePlatformStore();
    store.openPlatform();
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    socket.message({
      type: "PLATFORM_SNAPSHOT",
      requestRef: requestRef(socket),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 0,
      mode: "BOOTSTRAP",
      kind: "MANAGED_CONFIGURATION",
      snapshot: {
        catalog: {
          managedConfigurations: [
            {
              ref: "cfg_system_stt",
              version: 1,
              kind: "SYSTEM_STT",
              name: "Распознавание речи",
              managedBy: "UI",
              source: "ui",
              sourceRevision: "revision-1",
              updatedAt: "2026-10-01T00:00:00Z",
              archived: false,
              nextActions: [],
            },
          ],
          managedConfigurationPages: [
            {
              kind: "SYSTEM_STT",
              total: 51,
              nextPageToken: "cursor-2",
            },
          ],
        },
      },
    });
    await flushProcessing();

    expect(Object.keys(platform.managedConfigurations)).toEqual([
      "cfg_system_stt",
    ]);
    expect(platform.managedConfigurationPages.SYSTEM_STT).toEqual({
      total: 51,
      nextPageToken: "cursor-2",
    });
    expect(platform.managedConfigurationRealtimeRevision).toBe(1);
    store.closeAll();
  });

  it.each([
    [1006, false],
    [1012, false],
    [1006, true],
    [1012, true],
  ] as const)(
    "после разрыва %s восемь скрытых вкладок ждут показа, девятая восстанавливается (продление %s)",
    async (code, renew) => {
      const doc = Object.assign(new EventTarget(), {
        visibilityState: "visible",
        hidden: false,
      });
      vi.stubGlobal("document", doc);
      const tabs = Array.from({ length: 8 }, () =>
        useRealtimeStore(createPinia()),
      );
      for (const tab of tabs) tab.openPlatform();
      await flushProcessing();
      for (const socket of FakeWebSocket.instances)
        await readyRelease(socket, false);
      doc.visibilityState = "hidden";
      doc.hidden = true;
      doc.dispatchEvent(new Event("visibilitychange"));
      for (const socket of FakeWebSocket.instances)
        socket.receiveClose(code, "");
      if (renew) {
        const previous = [...scheduled.values()];
        for (const tab of tabs) {
          tab.refreshSession(true);
          if (code === 1006) continue;
          tab.changeProjectScope();
          tab.refreshSession(false);
        }
        for (const timer of previous) timer.callback();
      } else {
        for (let index = 0; index < tabs.length; index++) runScheduled(1000);
      }
      await flushProcessing();
      expect(ticketApi.requestRealtimeTicket).toHaveBeenCalledTimes(8);
      expect(FakeWebSocket.instances).toHaveLength(8);
      expect(scheduled.size).toBe(0);
      const visible = Object.assign(new EventTarget(), {
        visibilityState: "visible",
        hidden: false,
      });
      vi.stubGlobal("document", visible);
      const foreground = useRealtimeStore(createPinia());
      foreground.openPlatform();
      await flushProcessing();
      await readyRelease(socketAt(8), false);
      socketAt(8).receiveClose(code, "");
      runScheduled(1000);
      await flushProcessing();
      expect(FakeWebSocket.instances).toHaveLength(10);
      foreground.$dispose();
      vi.stubGlobal("document", doc);
      for (const tab of tabs.slice(1)) tab.$dispose();
      doc.hidden = false;
      doc.visibilityState = "visible";
      doc.dispatchEvent(new Event("visibilitychange"));
      await flushProcessing();
      expect(FakeWebSocket.instances).toHaveLength(11);
      socketAt(10).open();
      expect(resumeRequest(socketAt(10)).platformSnapshotRequired).toBe(true);
      tabs[0]?.$dispose();
    },
  );

  it("закрывает поток долгой скрытой вкладки и запрашивает свежий снимок при возврате", async () => {
    const doc = new EventTarget() as EventTarget & { visibilityState: string };
    doc.visibilityState = "visible";
    vi.stubGlobal("document", doc);
    const store = useRealtimeStore();
    hydrateRun(usePlatformStore(), "run_realtime01", 2);
    store.openPlatform();
    store.openRun("run_realtime01");
    await flushProcessing();
    const old = socketAt(0);
    old.open();
    store.platformSequence = 7;
    const visibility = (value: string) => {
      doc.visibilityState = value;
      doc.dispatchEvent(new Event("visibilitychange"));
    };
    visibility("hidden");
    const pause = () =>
      [...scheduled.values()].find((item) => item.delay === 45000);
    expect(pause()).toBeDefined();
    const stale = pause();
    visibility("visible");
    expect(pause()).toBeUndefined();
    visibility("hidden");
    stale?.callback();
    expect(old.closeReason).toBeUndefined();
    pause()?.callback();
    expect(old.closeReason).toBe("DOCUMENT_HIDDEN");
    windowEvents.get("online")?.();
    await flushProcessing();
    expect(FakeWebSocket.instances).toHaveLength(1);
    visibility("visible");
    visibility("visible");
    await flushProcessing();
    expect(FakeWebSocket.instances).toHaveLength(2);
    const resumed = socketAt(1);
    resumed.open();
    expect(resumeRequest(resumed)).toMatchObject({
      platformAfterSequence: 7,
      platformSnapshotRequired: true,
      runs: [{ runRef: "run_realtime01", afterSequence: 2 }],
    });
    store.$dispose();
    visibility("hidden");
    visibility("visible");
    await flushProcessing();
    expect(FakeWebSocket.instances).toHaveLength(2);
  });

  it("возврат скрытой вкладки не оживляет закрытый сеанс", async () => {
    const doc = Object.assign(new EventTarget(), { visibilityState: "hidden" });
    vi.stubGlobal("document", doc);
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const pause = [...scheduled.values()].find((item) => item.delay === 45000);
    expect(pause).toBeDefined();
    pause?.callback();
    store.closeAll();
    doc.visibilityState = "visible";
    doc.dispatchEvent(new Event("visibilitychange"));
    await flushProcessing();
    expect(ticketApi.requestRealtimeTicket).toHaveBeenCalledTimes(1);
    store.$dispose();
  });

  it("уход документа закрывает socket, resume сохраняет platform/run cursors и не дублирует соединение", async () => {
    const store = useRealtimeStore();
    const platform = usePlatformStore();
    hydrateRun(platform, "run_realtime01", 2);
    store.openPlatform();
    store.openRun("run_realtime01");
    await flushProcessing();
    const old = socketAt(0);
    old.open();
    store.platformSequence = 7;
    windowEvents.get("kodex:document-requests-suspended")?.();
    expect(old.closeReason).toBe("DOCUMENT_SUSPENDED");
    expect(store.platformSequence).toBe(7);
    await flushProcessing();
    expect(FakeWebSocket.instances).toHaveLength(1);
    windowEvents.get("kodex:document-requests-resumed")?.();
    windowEvents.get("kodex:document-requests-resumed")?.();
    await flushProcessing();
    expect(FakeWebSocket.instances).toHaveLength(2);
    const resumed = socketAt(1);
    resumed.open();
    expect(resumeRequest(resumed)).toMatchObject({
      platformAfterSequence: 7,
      runs: [{ runRef: "run_realtime01", afterSequence: 2 }],
    });
    store.closeAll();
  });

  it("подписывает и отписывает run на том же socket", async () => {
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();

    store.openRun("run_realtime01");
    expect(FakeWebSocket.instances).toHaveLength(1);
    expect(sent(socket, 1)).toEqual({
      type: "SUBSCRIBE_RUN",
      requestRef: "00000000000040008000000000000002",
      runRef: "run_realtime01",
      afterSequence: 0,
    });

    store.closeRun("run_realtime01");
    expect(sent(socket, 2)).toEqual({
      type: "UNSUBSCRIBE_RUN",
      requestRef: "00000000000040008000000000000003",
      runRef: "run_realtime01",
    });
    expect(socket.readyState).toBe(FakeWebSocket.OPEN);
    store.closeAll();
  });

  it("не смешивает dynamic subscribe с immutable initial resume", async () => {
    const store = useRealtimeStore();
    store.openRun("run_realtime01");
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    store.openRun("run_realtime02");
    socket.message(runSnapshot(socket, "run_realtime01"));
    socket.message({
      type: "SESSION_READY",
      requestRef: requestRef(socket),
      streams: [
        { streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 },
        { streamKind: "RUN", streamRef: "run_realtime01", cursor: 1 },
      ],
    });
    await flushProcessing();

    expect(socket.readyState).toBe(FakeWebSocket.OPEN);
    expect(sent(socket, 1)).toMatchObject({
      type: "SUBSCRIBE_RUN",
      runRef: "run_realtime02",
    });
    store.closeAll();
  });

  it.each(["ready", "unavailable"])(
    "отделяет повторное открытие того же чата от старой подписки до SESSION_READY (%s)",
    async (outcome) => {
      const store = useRealtimeStore();
      const ref = "run_realtime01";
      store.openPlatform();
      store.openRun(ref);
      await flushProcessing();
      const socket = socketAt(0);
      socket.open();
      store.closeRun(ref);
      store.openRun(ref);
      const current = sent(socket, 2).requestRef;
      expect(current).not.toBe(requestRef(socket));
      socket.message({
        type: "PLATFORM_READY",
        requestRef: requestRef(socket),
        streamKind: "PLATFORM",
        streamRef: "PLATFORM",
        cursor: 0,
        availableKinds: [],
      });
      if (outcome === "ready") {
        socket.message(runSnapshot(socket, ref, 1));
        socket.message(
          runEnvelope(socket, ref, { type: "RUN_READY", cursor: 1 }),
        );
      } else {
        socket.message(
          runEnvelope(socket, ref, {
            type: "STREAM_PROBLEM",
            code: "RUN_UNAVAILABLE",
            title: "Снимок недоступен",
            retryable: true,
            cursor: 0,
          }),
        );
      }
      socket.message({
        type: "SESSION_READY",
        requestRef: requestRef(socket),
        streams: [
          { streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 },
          ...(outcome === "ready"
            ? [{ streamKind: "RUN", streamRef: ref, cursor: 1 }]
            : []),
        ],
      });
      await flushProcessing();
      expect(socket.readyState).toBe(FakeWebSocket.OPEN);
      expect(store.state[ref]?.state).toBe("recovering");
      socket.message({ ...runSnapshot(socket, ref, 2), requestRef: current });
      socket.message(
        runEnvelope(socket, ref, {
          type: "RUN_READY",
          requestRef: current,
          cursor: 2,
        }),
      );
      await flushProcessing();
      expect(store.state[ref]?.state).toBe("live");
      store.closeAll();
    },
  );

  it("восстанавливает platform cursor и все активные run cursors", async () => {
    const store = useRealtimeStore();
    store.openPlatform();
    store.openRun("run_realtime01");
    store.openRun("run_realtime02");
    await flushProcessing();
    const first = socketAt(0);
    first.open();

    first.message({
      type: "PLATFORM_READY",
      requestRef: requestRef(first),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 0,
      availableKinds: [],
    });

    first.message({
      type: "PLATFORM_SNAPSHOT",
      requestRef: requestRef(first),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 1,
      mode: "DELTA",
      eventName: "RUN_CHANGED",
      kind: "RUN",
      snapshot: {
        catalog: {
          runs: [],
          page: {},
          total: 0,
          gates: [],
          gatesPage: {},
        },
      },
    });
    first.message(runSnapshot(first, "run_realtime01", 2));
    first.message(runSnapshot(first, "run_realtime02", 4));
    await flushProcessing();

    first.receiveClose(1006, "CONNECTION_LOST");
    expect(scheduled.size).toBe(1);
    runScheduled();
    await flushProcessing();
    const second = socketAt(1);
    second.open();
    expect(resumeRequest(second)).toMatchObject({
      type: "SESSION_RESUME",
      platformAfterSequence: 1,
      platformSnapshotRequired: false,
      runs: [
        { runRef: "run_realtime01", afterSequence: 2 },
        { runRef: "run_realtime02", afterSequence: 4 },
      ],
    });
    ticketApi.requestRealtimeTicket.mockResolvedValueOnce("n".repeat(43));
    store.refreshSession();
    await flushProcessing();
    const renewed = socketAt(2);
    expect(renewed.protocols).toContain(`ticket.${"n".repeat(43)}`);
    renewed.open();
    // Курсоры сохраняются, а после смены сессии заново проверяем доступ к каталогам.
    expect(resumeRequest(renewed)).toMatchObject({
      type: "SESSION_RESUME",
      platformAfterSequence: 1,
      platformSnapshotRequired: true,
      runs: [
        { runRef: "run_realtime01", afterSequence: 2 },
        { runRef: "run_realtime02", afterSequence: 4 },
      ],
    });
    store.closeAll();
  });

  it("обновляет разрешения за пределами первой страницы один раз на новую дельту", async () => {
    const platform = usePlatformStore();
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    const stream = {
      requestRef: requestRef(socket),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
    };
    const snapshot = {
      definitions: { definitions: [], page: {} },
      connections: { connections: [], page: { nextPageToken: "next" } },
    };
    socket.message({
      ...stream,
      type: "PLATFORM_SNAPSHOT",
      cursor: 7,
      mode: "BOOTSTRAP",
      kind: "INTEGRATION_CONNECTION",
      snapshot,
    });
    socket.message({
      ...stream,
      type: "PLATFORM_READY",
      cursor: 7,
      availableKinds: ["INTEGRATION_CONNECTION"],
    });
    await flushProcessing();
    const before = platform.integrationRealtimeRevision;
    for (const cursor of [8, 8]) {
      socket.message({
        ...stream,
        type: "PLATFORM_SNAPSHOT",
        mode: "DELTA",
        kind: "INTEGRATION_GRANT",
        eventName: "INTEGRATION_GRANT_CHANGED",
        cursor,
        snapshot,
      });
    }
    await flushProcessing();
    expect(store.platformSequence).toBe(8);
    expect(platform.integrationRealtimeRevision).toBe(before + 1);
    expect(socket.readyState).toBe(FakeWebSocket.OPEN);
    store.closeAll();
  });

  it("после разрыва перечитывает выдачи вне первой страницы один раз на новую позицию", async () => {
    const platform = usePlatformStore();
    const store = useRealtimeStore();
    store.openPlatform();
    const bootstrap = async (
      index: number,
      cursor: number,
      version: number,
    ) => {
      if (index) store.refreshSession();
      await flushProcessing();
      const socket = socketAt(index);
      socket.open();
      expect(resumeRequest(socket).platformSnapshotRequired).toBe(true);
      const stream = {
        requestRef: requestRef(socket),
        streamKind: "PLATFORM",
        streamRef: "PLATFORM",
        cursor,
      };
      socket.message({
        ...stream,
        type: "PLATFORM_SNAPSHOT",
        mode: "BOOTSTRAP",
        kind: "WORKFLOW",
        snapshot: { catalog: { workflows: [], page: {} } },
      });
      socket.message({
        ...stream,
        type: "PLATFORM_SNAPSHOT",
        mode: "BOOTSTRAP",
        kind: "INTEGRATION_CONNECTION",
        snapshot: {
          definitions: { definitions: [], page: {} },
          connections: {
            connections: [{ ref: "first", version }],
            page: { nextPageToken: "next" },
          },
        },
      });
      socket.message({
        ...stream,
        type: "PLATFORM_READY",
        availableKinds: ["WORKFLOW", "INTEGRATION_CONNECTION"],
      });
      await flushProcessing();
      expect(store.platformSequence).toBe(cursor);
      expect(socket.readyState).toBe(FakeWebSocket.OPEN);
    };
    await bootstrap(0, 7, 1);
    const before = platform.integrationRealtimeRevision;
    await bootstrap(1, 8, 1);
    expect(platform.integrationRealtimeRevision).toBe(before + 1);
    await bootstrap(2, 8, 1);
    expect(platform.integrationRealtimeRevision).toBe(before + 1);
    await bootstrap(3, 9, 2);
    expect(platform.integrationRealtimeRevision).toBe(before + 2);
    store.closeAll();
  });

  it("принимает дельту черновика инструкций без перезагрузки каталогов", async () => {
    const platform = usePlatformStore();
    const reload = vi.spyOn(platform, "reloadPlatformState");
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    const stream = {
      requestRef: requestRef(socket),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
    };
    socket.message({
      ...stream,
      type: "PLATFORM_READY",
      cursor: 7,
      availableKinds: ["AGENT"],
    });
    for (const cursor of [8, 8, 9]) {
      socket.message({
        ...stream,
        type: "PLATFORM_SNAPSHOT",
        mode: "DELTA",
        kind: "AGENT",
        eventName: "AGENT_INSTRUCTIONS_DRAFT_CHANGED",
        cursor,
        snapshot: {
          catalog: {
            agents: [{ ref: "agt_realtime01", version: cursor }],
            page: {},
          },
          overview: {
            overview: {
              activeRuns: [],
              pendingGates: [],
              recentArtifacts: [],
              pendingGateCount: 0,
            },
          },
        },
      });
    }
    await flushProcessing();
    expect(store.platformSequence).toBe(9);
    expect(Object.values(platform.agents)).toMatchObject([
      { ref: "agt_realtime01", version: 9 },
    ]);
    expect(socket.readyState).toBe(FakeWebSocket.OPEN);
    expect(FakeWebSocket.instances).toHaveLength(1);
    expect(reload).not.toHaveBeenCalled();
    store.closeAll();
  });

  it("продвигает platform cursor для события вне выбранного проекта без HTTP readback", async () => {
    const platform = usePlatformStore();
    const reload = vi.spyOn(platform, "reloadPlatformState");
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    socket.message({
      type: "PLATFORM_READY",
      requestRef: requestRef(socket),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 0,
      availableKinds: [],
    });
    socket.message({
      type: "PLATFORM_CURSOR",
      requestRef: requestRef(socket),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 1,
      eventName: "RUNTIME_SECRET_CHANGED",
      kind: "RUNTIME_SECRET",
      projectRef: "prj_other0001",
    });
    await flushProcessing();

    expect(store.platformSequence).toBe(1);
    expect(reload).not.toHaveBeenCalled();
    store.closeAll();
  });

  it("обновляет сигнал обслуживания один раз на курсор организации", async () => {
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    const stream = {
      requestRef: requestRef(socket),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
    };
    socket.message({
      ...stream,
      type: "PLATFORM_READY",
      cursor: 0,
      availableKinds: [],
    });
    const wake = {
      ...stream,
      type: "PLATFORM_CURSOR",
      cursor: 1,
      eventName: "INSTALLATION_MAINTENANCE_CHANGED",
      kind: "RUN",
    };
    socket.message(wake);
    socket.message(wake);
    socket.message({ ...wake, cursor: 2, eventName: "RUN_CHANGED" });
    await flushProcessing();
    expect(store.platformSequence).toBe(2);
    expect(store.maintenanceChangeSequence).toBe(1);
    expect(socket.readyState).toBe(FakeWebSocket.OPEN);

    socket.message({ ...wake, cursor: 3, projectRef: "prj_other0001" });
    await flushProcessing();
    expect(store.maintenanceChangeSequence).toBe(1);
    expect(socket.readyState).toBe(FakeWebSocket.CLOSED);
    store.closeAll();
    expect(store.maintenanceChangeSequence).toBe(0);
  });

  it("после platform resync запрашивает полный WebSocket snapshot без HTTP readback", async () => {
    const platform = usePlatformStore();
    const reload = vi.spyOn(platform, "reloadPlatformState");
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const first = socketAt(0);
    first.open();
    first.message({
      type: "PLATFORM_SNAPSHOT",
      requestRef: requestRef(first),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 1,
      mode: "BOOTSTRAP",
      kind: "RUN",
      snapshot: {
        catalog: {
          runs: [],
          page: {},
          total: 0,
          gates: [],
          gatesPage: {},
        },
        overview: {
          overview: {
            activeRuns: [],
            pendingGates: [],
            recentArtifacts: [],
            pendingGateCount: 0,
          },
        },
      },
    });
    await flushProcessing();
    first.message({
      type: "PLATFORM_RESYNC_REQUIRED",
      requestRef: requestRef(first),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 2,
      reason: "AUTHORITATIVE_READ_REQUIRED",
    });
    await flushProcessing();

    expect(reload).not.toHaveBeenCalled();
    expect(first.closeReason).toBe("PLATFORM_RESYNC_REQUIRED");
    runScheduled();
    await flushProcessing();
    const second = socketAt(1);
    second.open();
    expect(resumeRequest(second)).toMatchObject({
      platformAfterSequence: 1,
      platformSnapshotRequired: true,
    });
    store.closeAll();
  });

  it("гидратирует access-каталоги из MEMBERSHIP snapshot", async () => {
    const access = useAccessStore();
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    socket.message({
      type: "PLATFORM_SNAPSHOT",
      requestRef: requestRef(socket),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 1,
      mode: "BOOTSTRAP",
      kind: "MEMBERSHIP",
      snapshot: {
        catalog: {
          accessSubjectsPage: {},
          oidcGroupsPage: {},
          accessRolesPage: {},
          accessBindingsPage: {},
          page: {},
        },
      },
    });
    await flushProcessing();

    expect(access.realtimeScopeKey).toBe("");
    expect(access.permissions).toEqual([]);
    expect(store.platformSequence).toBe(1);
    store.closeAll();
  });

  it.each(["refresh", "socket-close", "document-suspend", "project-change"])(
    "не переносит повтор чтения запуска в новое соединение: %s",
    async (transition) => {
      const store = useRealtimeStore();
      store.openRun("run_realtime01");
      await flushProcessing();
      const first = socketAt(0);
      first.open();
      first.message(runSnapshot(first, "run_realtime01"));
      first.message({
        type: "SESSION_READY",
        requestRef: requestRef(first),
        streams: [
          { streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 },
          { streamKind: "RUN", streamRef: "run_realtime01", cursor: 1 },
        ],
      });
      await flushProcessing();
      first.message(
        runEnvelope(first, "run_realtime01", {
          type: "STREAM_PROBLEM",
          code: "RUN_UNAVAILABLE",
          title: "Недоступно",
          retryable: true,
        }),
      );
      await flushProcessing();
      const previous = [...scheduled.values()].find(
        (timer) => timer.delay === 1_000,
      );
      expect(previous).toBeDefined();

      if (transition === "socket-close") {
        first.receiveClose(1006, "CONNECTION_LOST");
        runScheduled(1_000);
      } else if (transition === "document-suspend") {
        windowEvents.get("kodex:document-requests-suspended")?.();
        windowEvents.get("kodex:document-requests-resumed")?.();
      } else if (transition === "project-change") store.changeProjectScope();
      else store.refreshSession();
      await flushProcessing();
      const second = socketAt(1);
      second.open();
      expect(
        [...scheduled.values()].filter((timer) => timer.delay === 1_000),
      ).toHaveLength(0);
      // Даже уже извлечённый callback не получает новое соединение и requestRef.
      previous?.callback();
      expect(second.sent).toHaveLength(1);
      second.message(runSnapshot(second, "run_realtime01", 2));
      second.message(
        runEnvelope(second, "run_realtime01", { type: "RUN_READY", cursor: 2 }),
      );
      second.message({
        type: "SESSION_READY",
        requestRef: requestRef(second),
        streams: [
          { streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 },
          { streamKind: "RUN", streamRef: "run_realtime01", cursor: 2 },
        ],
      });
      await flushProcessing();
      expect(second.readyState).toBe(FakeWebSocket.OPEN);
      expect(store.state.run_realtime01?.state).toBe("live");
      store.closeAll();
    },
  );

  it("откладывает повтор недоступного запуска до завершения SESSION_RESUME", async () => {
    const store = useRealtimeStore();
    store.openRun("run_realtime01");
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    socket.message(
      runEnvelope(socket, "run_realtime01", {
        type: "STREAM_PROBLEM",
        code: "RUN_UNAVAILABLE",
        title: "Недоступно",
        retryable: true,
      }),
    );
    await flushProcessing();
    expect(
      [...scheduled.values()].filter((timer) => timer.delay === 1_000),
    ).toHaveLength(0);
    expect(socket.sent).toHaveLength(1);
    socket.message({
      type: "SESSION_READY",
      requestRef: requestRef(socket),
      streams: [{ streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 }],
    });
    await flushProcessing();
    runScheduled(1_000);
    expect(sent(socket, 1)).toMatchObject({
      type: "SUBSCRIBE_RUN",
      runRef: "run_realtime01",
    });
    store.closeAll();
  });

  it.each(["close-platform", "platform-heartbeat"])(
    "возобновляет отложенный повтор при смене готовности платформы: %s",
    async (transition) => {
      const store = useRealtimeStore();
      if (transition === "close-platform") store.openPlatform();
      store.openRun("run_realtime01");
      await flushProcessing();
      const socket = socketAt(0);
      socket.open();
      if (transition === "platform-heartbeat") {
        socket.message({
          type: "PLATFORM_READY",
          requestRef: requestRef(socket),
          streamKind: "PLATFORM",
          streamRef: "PLATFORM",
          cursor: 0,
          availableKinds: [],
        });
        socket.message(runSnapshot(socket, "run_realtime01"));
        socket.message({
          type: "SESSION_READY",
          requestRef: requestRef(socket),
          streams: [
            { streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 },
            { streamKind: "RUN", streamRef: "run_realtime01", cursor: 1 },
          ],
        });
        await flushProcessing();
        store.openPlatform();
      }
      socket.message(
        runEnvelope(socket, "run_realtime01", {
          type: "STREAM_PROBLEM",
          code: "RUN_UNAVAILABLE",
          title: "Недоступно",
          retryable: true,
        }),
      );
      if (transition === "close-platform")
        socket.message({
          type: "SESSION_READY",
          requestRef: requestRef(socket),
          streams: [
            { streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 },
          ],
        });
      await flushProcessing();
      expect(
        [...scheduled.values()].filter((timer) => timer.delay === 1_000),
      ).toHaveLength(0);
      if (transition === "close-platform") store.closePlatform();
      else
        socket.message({
          type: "STREAM_HEARTBEAT",
          streamKind: "PLATFORM",
          streamRef: "PLATFORM",
          cursor: 0,
          serverTime: "2026-10-26T10:00:00Z",
        });
      await flushProcessing();
      runScheduled(1_000);
      expect(sent(socket, 1)).toMatchObject({
        type: "SUBSCRIBE_RUN",
        runRef: "run_realtime01",
      });
      expect(socket.readyState).toBe(FakeWebSocket.OPEN);
      store.closeAll();
    },
  );

  it("после серии отказов чтения графа ограничивает частоту и не создаёт новые подключения", async () => {
    const store = useRealtimeStore();
    const ref = "run_realtime01";
    store.openRun(ref);
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    socket.message(runSnapshot(socket, ref));
    socket.message({
      type: "SESSION_READY",
      requestRef: requestRef(socket),
      streams: [
        { streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 },
        { streamKind: "RUN", streamRef: ref, cursor: 1 },
      ],
    });
    await flushProcessing();

    let current = requestRef(socket);
    for (const delay of [1_000, 2_000, 4_000, 8_000, 10_000, 10_000, 10_000]) {
      socket.message(
        runEnvelope(socket, ref, {
          requestRef: current,
          type: "STREAM_PROBLEM",
          code: "RUN_UNAVAILABLE",
          title: "Недоступно",
          retryable: true,
        }),
      );
      await flushProcessing();
      const before = socket.sent.length;
      runScheduled(delay);
      expect(socket.sent).toHaveLength(before + 1);
      const next = sent(socket, before);
      expect(next).toMatchObject({
        type: "SUBSCRIBE_RUN",
        runRef: ref,
        // Недоступный снимок перечитывается целиком.
        afterSequence: 0,
      });
      expect(next.requestRef).not.toBe(current);
      current = String(next.requestRef);
    }

    socket.message({ ...runSnapshot(socket, ref, 2), requestRef: current });
    socket.message(
      runEnvelope(socket, ref, {
        requestRef: current,
        type: "RUN_READY",
        cursor: 2,
      }),
    );
    await flushProcessing();
    expect(store.state[ref]).toMatchObject({ state: "live", attempt: 0 });
    expect(socket.readyState).toBe(FakeWebSocket.OPEN);
    expect(ticketApi.requestRealtimeTicket).toHaveBeenCalledTimes(1);
    store.closeAll();
  });

  it("успешный RUN_READY отменяет ранее назначенный повтор", async () => {
    const store = useRealtimeStore();
    store.openRun("run_realtime01");
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    socket.message(runSnapshot(socket, "run_realtime01"));
    socket.message({
      type: "SESSION_READY",
      requestRef: requestRef(socket),
      streams: [
        { streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 },
        { streamKind: "RUN", streamRef: "run_realtime01", cursor: 1 },
      ],
    });
    await flushProcessing();
    socket.message(
      runEnvelope(socket, "run_realtime01", {
        type: "STREAM_PROBLEM",
        code: "RUN_UNAVAILABLE",
        title: "Недоступно",
        retryable: true,
      }),
    );
    await flushProcessing();
    const previous = [...scheduled.values()].find(
      (timer) => timer.delay === 1_000,
    );
    expect(previous).toBeDefined();
    socket.message(runSnapshot(socket, "run_realtime01", 2));
    socket.message(
      runEnvelope(socket, "run_realtime01", { type: "RUN_READY", cursor: 2 }),
    );
    await flushProcessing();
    expect(
      [...scheduled.values()].filter((timer) => timer.delay === 1_000),
    ).toHaveLength(0);
    previous?.callback();
    expect(socket.sent).toHaveLength(1);
    expect(store.state.run_realtime01?.state).toBe("live");
    store.closeAll();
  });

  it("восстанавливает gap одного run без разрыва остальных потоков", async () => {
    const store = useRealtimeStore();
    store.openPlatform();
    store.openRun("run_realtime01");
    store.openRun("run_realtime02");
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    socket.message({
      type: "PLATFORM_READY",
      requestRef: requestRef(socket),
      streamKind: "PLATFORM",
      streamRef: "PLATFORM",
      cursor: 0,
      availableKinds: [],
    });
    socket.message(runSnapshot(socket, "run_realtime01"));
    socket.message(runSnapshot(socket, "run_realtime02"));
    socket.message({
      type: "SESSION_READY",
      requestRef: requestRef(socket),
      streams: [
        { streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 },
        { streamKind: "RUN", streamRef: "run_realtime01", cursor: 1 },
        { streamKind: "RUN", streamRef: "run_realtime02", cursor: 1 },
      ],
    });
    await flushProcessing();
    socket.message(
      runEnvelope(socket, "run_realtime01", {
        type: "RUN_EVENT",
        cursor: 3,
        event: event("run_realtime01", 3),
      }),
    );
    await flushProcessing();

    expect(socket.readyState).toBe(FakeWebSocket.OPEN);
    expect(store.state.run_realtime01).toMatchObject({
      state: "recovering",
      attempt: 1,
    });
    expect(store.state.run_realtime02?.state).not.toBe("offline");
    expect(
      [...scheduled.values()].filter((timer) => timer.delay === 1_000),
    ).toHaveLength(1);

    runScheduled(1_000);
    expect(sent(socket, 1)).toMatchObject({
      type: "SUBSCRIBE_RUN",
      runRef: "run_realtime01",
      afterSequence: 1,
    });
    expect(FakeWebSocket.instances).toHaveLength(1);
    store.closeAll();
  });

  it("отклоняет неполный snapshot без обязательного runs без HTTP fallback", async () => {
    const store = useRealtimeStore();
    store.openRun("run_realtime01");
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();

    socket.message(
      runEnvelope(socket, "run_realtime01", {
        type: "RUN_GRAPH_SNAPSHOT",
        cursor: 2,
        snapshot: graph("run_realtime01", 2),
      }),
    );
    await flushProcessing();

    expect(socket.closeCode).toBe(4002);
    expect(socket.closeReason).toBe("INVALID_SESSION_ENVELOPE");
    expect(usePlatformStore().loadRun).not.toHaveBeenCalled();
    store.closeAll();
  });

  it("ограничивает зависший handshake и открывает новый socket", async () => {
    const store = useRealtimeStore();
    store.openPlatform();
    await flushProcessing();
    const first = socketAt(0);

    expect(scheduled.size).toBe(1);
    runScheduled(webSocketHandshakeTimeoutMs);
    expect(store.platformState).toMatchObject({ state: "offline", attempt: 1 });
    runScheduled(1_000);
    await flushProcessing();

    expect(FakeWebSocket.instances).toHaveLength(2);
    const second = socketAt(1);
    second.open();
    expect(second.sent).toHaveLength(1);
    expect(first.sent).toHaveLength(0);
    store.closeAll();
  });

  it("принимает готовность точного набора потоков и отклоняет подмену", async () => {
    const store = useRealtimeStore();
    store.openRun("run_realtime01");
    await flushProcessing();
    const socket = socketAt(0);
    socket.open();
    socket.message(runSnapshot(socket, "run_realtime01"));
    await flushProcessing();
    socket.message({
      type: "SESSION_READY",
      requestRef: requestRef(socket),
      streams: [
        { streamKind: "PLATFORM", streamRef: "PLATFORM", cursor: 0 },
        { streamKind: "RUN", streamRef: "run_foreign01", cursor: 1 },
      ],
    });
    await flushProcessing();

    expect(socket.closeCode).toBe(4002);
    expect(socket.closeReason).toBe("INVALID_SESSION_READY");
    store.closeAll();
  });
});
