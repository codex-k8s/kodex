import { createPinia, setActivePinia, type Pinia } from "pinia";
import {
  defineComponent,
  nextTick,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { afterEach, expect, it, vi } from "vitest";
import { createI18n } from "vue-i18n";
import { i18n as applicationI18n } from "@/app/i18n";
import { usePlatformStore } from "@/features/platform/store";
import { useRealtimeStore } from "@/features/realtime/store";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { createDeferred } from "@/test-utils/create-deferred";
import { memoryStorage } from "@/test-utils/memory-storage";
import type {
  LogicalWorkSession,
  OwnerGate,
  Run,
  WorkMessageMode,
} from "@/shared/api/generated/openapi/types.gen";
import {
  AppProblem,
  setUnauthorizedHandler,
  unwrap,
} from "@/shared/api/problem";
import { resetOwnerRequests } from "@/shared/api/owner-lifetime";
import { setSupportContext } from "@/shared/api/support-context";
import RunPage from "./RunPage.vue";
import DecisionsPage from "./DecisionsPage.vue";

const {
  readSubscription,
  readMattermostSubscription,
  loadAssignedAgent,
  loadAttachmentEligibility,
  readLogicalChat,
  readChatRecipient,
  preflightWorkMessages,
  sendWorkMessage,
} = vi.hoisted(() => ({
  readSubscription: vi.fn().mockResolvedValue({ canManage: false }),
  readMattermostSubscription: vi.fn().mockResolvedValue({ canManage: false }),
  loadAssignedAgent: vi.fn(),
  loadAttachmentEligibility: vi.fn(),
  readLogicalChat: vi.fn(),
  readChatRecipient: vi.fn(),
  preflightWorkMessages: vi.fn(),
  sendWorkMessage: vi.fn(),
}));
vi.mock("@/shared/locale", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/shared/locale")>()),
  currentLocale: () => "ru",
}));
vi.mock("@/features/telegram-notifications/api", () => ({ readSubscription }));
vi.mock("@/features/telegram-notifications/mattermost-api", () => ({
  readMattermostSubscription,
}));
vi.mock("@/features/projects/api", () => ({
  loadProject: vi.fn((ref: string) =>
    Promise.resolve({
      ref,
      nextActions: ["CREATE_RUN"],
    }),
  ),
}));
vi.mock("@/features/agents/catalog/api", () => ({ loadAssignedAgent }));
vi.mock("@/features/new-run/attachment-eligibility", () => ({
  loadAttachmentEligibility,
}));
vi.mock("@/features/runs/logical-chat", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/features/runs/logical-chat")>()),
  readLogicalChat,
  readChatRecipient,
}));
vi.mock("@/features/runs/work-messages", async (importOriginal) => {
  const actual =
    await importOriginal<typeof import("@/features/runs/work-messages")>();
  const { ref } = await import("vue");
  return {
    ...actual,
    useWorkMessages: () => ({
      items: ref([]),
      busy: ref(false),
      problem: ref(),
      preflight: preflightWorkMessages,
      send: sendWorkMessage,
      refresh: vi.fn(),
      cancel: vi.fn(),
    }),
  };
});

const recovery = vi.hoisted(() => ({
  verifyOwnerRead: vi.fn(),
  read: vi.fn(),
}));
vi.mock("@/features/session/store", () => ({
  useSessionStore: () => ({
    captureOwnerRead: () => ({
      deadline: Date.now() + 60000,
      verify: recovery.verifyOwnerRead,
    }),
  }),
}));
vi.mock("@/features/workboard/gate-projects", async () => {
  const { ref } = await import("vue");
  return {
    useGateProjects: () => ({
      projects: ref({}),
      ensure: vi.fn(),
      dispose: vi.fn(),
    }),
  };
});
vi.mock("@/features/workboard/gate-navigation", async (original) => ({
  ...(await original<typeof import("@/features/workboard/gate-navigation")>()),
  readAddressedGate: recovery.read,
}));

const disposers: Array<() => void> = [];
afterEach(() => {
  for (const dispose of disposers.splice(0)) dispose();
  setSupportContext("");
  vi.unstubAllGlobals();
});
async function page(
  runState: Run["state"] = "SUCCEEDED",
  options: {
    pinia?: Pinia;
    fullChat?: boolean;
    prepare?: (run: Run) => void;
  } = {},
) {
  preflightWorkMessages.mockReset().mockResolvedValue({ recipients: [] });
  sendWorkMessage.mockReset().mockResolvedValue(undefined);
  const events = new EventTarget();
  vi.stubGlobal("window", {
    addEventListener: events.addEventListener.bind(events),
    removeEventListener: events.removeEventListener.bind(events),
    dispatchEvent: events.dispatchEvent.bind(events),
    setTimeout,
    clearTimeout,
  });
  const pinia = options.pinia ?? createPinia();
  setActivePinia(pinia);
  const platform = usePlatformStore();
  platform.bootstrap = {
    organizationRef: "org_synthetic",
    currentUser: { ref: "usr_synthetic", displayName: "Owner" },
  } as NonNullable<typeof platform.bootstrap>;
  const run: Run = {
    ref: "run_one",
    rootRunRef: "run_one",
    projectRef: "project_one",
    sessionRef: "session_one",
    version: 1,
    artifactRefs: [],
    target: {
      type: "AGENT",
      ref: "agent_one",
      displayName: "Agent",
      version: 1,
    },
    title: "Приёмка",
    titleSource: "USER_EDITED",
    activitySummary: "",
    source: "CONTROL_CENTER",
    initiator: { ref: "usr_synthetic", displayName: "Owner" },
    attempt: 1,
    graphRevision: 1,
    lastEventSequence: 0,
    gateRefs: [],
    createdAt: "2026-10-06T00:00:00Z",
    usage: {
      totalTokens: 0,
      inputTokens: 0,
      cachedInputTokens: 0,
      cacheWriteInputTokens: 0,
      outputTokens: 0,
      reasoningOutputTokens: 0,
      modelContextWindow: 0,
    },
    state: runState,
    nextActions: ["ADD_TURN"],
  };
  platform.projects.project_one = {
    ref: "project_one",
    nextActions: ["OPEN", "CREATE_RUN"],
  } as (typeof platform.projects)[string];
  platform.agents.agent_one = {
    ref: "agent_one",
    projectRef: "project_one",
    nextActions: ["OPEN", "LAUNCH"],
  } as (typeof platform.agents)[string];
  platform.runs[run.ref] = run;
  // Для действий нужен снимок точного маршрута, одной строки каталога недостаточно.
  platform.graphs[run.ref] = {
    runRef: run.ref,
    revision: 1,
    sequence: 0,
    nodes: [],
    edges: [],
  };
  readLogicalChat.mockReset().mockResolvedValue({
    work: {
      rootRunRef: run.ref,
      projectRef: run.projectRef,
      executionRootRefs: [run.ref],
      sessions: [
        { sessionRef: run.sessionRef, runRef: run.ref, state: run.state },
      ],
    },
    executions: [],
  });
  readChatRecipient.mockReset().mockResolvedValue(run);
  options.prepare?.(run);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: "/runs/:runRef", component: RunPage },
      { path: "/projects/:projectRef/runs/:runRef", component: RunPage },
    ],
  });
  await router.push(
    options.fullChat ? "/runs/run_one?chat=1" : "/runs/run_one",
  );
  const send = vi.spyOn(platform, "continueSession").mockResolvedValue(run);
  const loadRun = vi.spyOn(platform, "loadRun").mockResolvedValue();
  loadAttachmentEligibility
    .mockReset()
    .mockResolvedValue({ eligible: true, runVersion: 1 });
  vi.spyOn(platform, "loadGates").mockResolvedValue();
  vi.spyOn(platform, "loadArtifacts").mockResolvedValue();
  interface SetupState {
    turn: Ref<string>;
    modelChoice: Ref<string>;
    choiceStale: Ref<boolean>;
    debugMode: Ref<boolean>;
    chatDebug: Ref<boolean>;
    canChooseRecipients: Ref<boolean>;
    mentionCandidates: Ref<LogicalWorkSession[]>;
    recipientLabel(
      session: Pick<LogicalWorkSession, "sessionRef" | "title">,
    ): string;
    setRecipients(refs: string[]): void;
    busy: Ref<boolean>;
    canAttachToTurn: Ref<boolean>;
    historyOnly: Ref<boolean>;
    canRetryTurnAttachments: Ref<boolean>;
    retryAttachmentAccess: Ref<number>;
    selectedContinuationNotificationRefs: Ref<string[]>;
    canAttachDuringWork: Ref<boolean>;
    canDeliverWorkMessage: Ref<boolean>;
    broadcastSessionLimitExceeded: Ref<boolean>;
    addressedRecipients: Ref<LogicalWorkSession[]>;
    blockedReason: Ref<string | undefined>;
    workspaceFailures: Ref<ReadonlyMap<string, string>>;
    draftDestination: Ref<string>;
    continuationNotice: Ref<{ message: string; action: string } | undefined>;
    startAgain: Ref<{ path: object; label: string } | undefined>;
    staleEnvironmentLink: Ref<object | undefined>;
    refreshContinuationTarget(): Promise<void>;
    showContinuationSessions(): void;
    turnAttachmentComposer: Ref<
      { finalize(): Promise<string>; clear(): void } | undefined
    >;
    command(action: "CANCEL" | "RETRY"): Promise<void>;
    actionRun: Ref<Run | undefined>;
    chatReviewRoute: Ref<
      | { path: string; query: { gateRef: string; projectRef: string } }
      | undefined
    >;
    retryAlternative: Ref<{ path: object } | undefined>;
    continueRun(): Promise<void>;
    submitChat(mode?: WorkMessageMode): Promise<void>;
    addRecipient(sessionRef: string): Promise<void>;
    comments: Ref<Record<string, string>>;
    openGateList: Ref<OwnerGate[]>;
    gateRecovery: { state: Ref<string>; check(): Promise<void> };
    reviewValidation: Ref<Record<string, string>>;
    gateCommentInputs: Map<string, { focus(): void }>;
    gateAttachmentStates: Ref<Record<string, { ready: boolean }>>;
    markReview(gate: OwnerGate, ready: boolean): void;
    gateAttachmentComposers: Map<
      string,
      { finalize(): Promise<string>; clear(): void }
    >;
    decide(
      gate: OwnerGate,
      decision: OwnerGate["allowedDecisions"][number],
    ): Promise<void>;
    openActivity(nodeRef?: string): void;
  }
  let state!: SetupState;
  const page = RunPage as unknown as {
    setup(props: object, context: SetupContext): SetupState;
  };
  const application = createNoopRenderer().createApp(
    defineComponent({
      setup(props, context) {
        state = page.setup(props, context);
        return () => null;
      },
    }),
  );
  const realtime = useRealtimeStore(pinia);
  vi.spyOn(realtime, "openRun").mockImplementation(() => {});
  application.provide(ssrContextKey, { modules: new Set<string>() });
  application
    .use(pinia)
    .use(router)
    .use(
      createI18n({
        legacy: false,
        locale: "ru",
        messages: {
          ru: {
            runs: { delivery: { sessionLabel: "{name} · сессия {index}" } },
          },
        },
        missingWarn: false,
        fallbackWarn: false,
      }),
    );
  application.mount({});
  function unmount() {
    application.unmount();
    disposers.splice(disposers.indexOf(unmount), 1);
  }
  disposers.push(unmount);
  return {
    pinia,
    unmount,
    state,
    router,
    send,
    loadRun,
    platform,
    realtime,
  };
}

it.each([true, false])(
  "после повтора сохраняет режим просмотра запуска, чат %s",
  async (fullChat) => {
    const { state, platform, router } = await page("FAILED", {
      fullChat,
      prepare(run) {
        run.nextActions = ["RETRY"];
        readLogicalChat.mockResolvedValue({
          work: {
            rootRunRef: run.ref,
            latestRunRef: run.ref,
            state: run.state,
            projectRef: run.projectRef,
            executionRootRefs: [run.ref],
            sessions: [],
          },
          executions: [
            { run, graph: { runRef: run.ref, nodes: [] }, events: [] },
          ],
        });
      },
    });
    await vi.waitFor(() => expect(state.actionRun.value?.ref).toBe("run_one"));
    const change = vi.spyOn(platform, "changeRun").mockResolvedValue({
      ...platform.runs.run_one,
      ref: "run_next",
      rootRunRef: "run_next",
    } as Run);
    await state.command("RETRY");
    expect(change).toHaveBeenCalledOnce();
    expect(router.currentRoute.value.fullPath).toBe(
      "/projects/project_one/runs/run_next" + (fullChat ? "?chat=1" : ""),
    );
  },
);

it.each([true, false])(
  "при недоступной рабочей области не запускает повтор, RETRY от сервера %s",
  async (legacyRetry) => {
    const { state, platform } = await page("FAILED", {
      prepare(run) {
        run.nextActions = legacyRetry ? ["RETRY"] : ["OPEN"];
        run.sessionReadiness = {
          sessionRef: "session_one",
          reason: "STORAGE_NOT_LIVE",
          storageState: "INITIALIZING",
        };
      },
    });
    const command = vi.spyOn(platform, "changeRun");
    await state.command("RETRY");
    expect(command).not.toHaveBeenCalled();
    expect(state.retryAlternative.value?.path).toEqual({
      name: "new-run",
      params: { projectRef: "project_one" },
      query: { chat: "1", targetType: "AGENT", targetRef: "agent_one" },
    });
  },
);

it.each([
  "WORKSPACE_WRITER_UNCONFIRMED",
  "SESSION_EFFECT_PENDING",
  "DEFAULT_ROLE_IMAGE_STALE",
  "ROLE_RUNTIME_CONTRACT_STALE",
] as const)(
  "отклоняет старые подсказки повтора и нового хода при %s",
  async (reason) => {
    const { state, platform, send } = await page("FAILED", {
      prepare(run) {
        run.nextActions = ["RETRY", "ADD_TURN"];
        run.sessionReadiness = {
          sessionRef: "session_one",
          reason,
          storageState: "LIVE",
        };
      },
    });
    const change = vi.spyOn(platform, "changeRun");
    state.openActivity();
    await vi.waitFor(() =>
      expect(state.continuationNotice.value?.message).toBe(
        reason === "DEFAULT_ROLE_IMAGE_STALE"
          ? "runtime.environmentDefaultImageStale"
          : `serverMessages.${reason}`,
      ),
    );
    state.turn.value = "Сохранённый черновик";
    await state.command("RETRY");
    await state.continueRun();
    expect(state.turn.value).toBe("Сохранённый черновик");
    expect(change).not.toHaveBeenCalled();
    expect(send).not.toHaveBeenCalled();
    expect(sendWorkMessage).not.toHaveBeenCalled();
  },
);

it("после потери первого снимка показывает причину и новый чат без пересылки запроса", async () => {
  const { state, platform } = await page("FAILED", {
    prepare(run) {
      run.safeErrorCode = "RUNTIME_CHECKPOINT_MISSING";
      run.nextActions = ["OPEN"];
      run.sessionReadiness = {
        sessionRef: "session_one",
        reason: "STORAGE_NOT_LIVE",
        storageState: "INITIALIZING",
      };
    },
  });
  const change = vi.spyOn(platform, "changeRun");
  state.openActivity();
  await vi.waitFor(() =>
    expect(state.continuationNotice.value).toEqual({
      message: "serverMessages.RUNTIME_CHECKPOINT_MISSING",
      action: "START_NEW",
    }),
  );
  expect(state.startAgain.value?.path).toEqual(
    state.retryAlternative.value?.path,
  );
  expect(change).not.toHaveBeenCalled();
  expect(sendWorkMessage).not.toHaveBeenCalled();
});

it("после подключения повторяет чтение решений с Retry-After, без повторной отправки команды", async () => {
  vi.useFakeTimers();
  try {
    const { platform, realtime, send } = await page("SUCCEEDED", {
      fullChat: true,
    });
    await vi.advanceTimersByTimeAsync(1);
    const gates = vi.mocked(platform.loadGates);
    gates.mockClear();
    platform.problems.gates = new AppProblem({
      kind: "unavailable",
      status: 429,
      code: "RATE_LIMITED",
      retryable: true,
      retryAfterSeconds: 3,
    });
    realtime.platformState.state = "live";
    await vi.advanceTimersByTimeAsync(2999);
    expect(gates).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(gates).toHaveBeenCalledExactlyOnceWith("project_one", "run_one");
    realtime.platformState.state = "recovering";
    await vi.advanceTimersByTimeAsync(1);
    platform.problems.gates = new AppProblem({
      kind: "forbidden",
      status: 403,
      code: "FORBIDDEN",
      retryable: false,
    });
    realtime.platformState.state = "live";
    await vi.advanceTimersByTimeAsync(5000);
    expect(gates).toHaveBeenCalledTimes(1);
    expect(send).not.toHaveBeenCalled();
    expect(sendWorkMessage).not.toHaveBeenCalled();
  } finally {
    vi.useRealTimers();
  }
});

it("обновляет авторитетные nextActions при открытии хода работы", async () => {
  const { state, loadRun } = await page();

  state.openActivity();

  await vi.waitFor(() => expect(loadRun).toHaveBeenCalledWith("run_one"));
});

it.each([
  ["FAILED", "WORKFLOW", "ATTACHMENT_ACCESS_DENIED", true],
  ["CANCELLED", "AGENT", "ATTACHMENT_SESSION_UNAVAILABLE", true],
  ["FAILED", "WORKFLOW", "ACCESS_REVOKED", false],
  ["RUNNING", "WORKFLOW", "ACCESS_REVOKED", false],
  ["QUEUED", "AGENT", "ACCESS_REVOKED", false],
  ["FAILED", "WORKFLOW", "WORKSPACE_SNAPSHOT_FAILED", false],
] as const)(
  "проверяет точное текстовое продолжение %s/%s при отказе %s",
  async (runState, targetType, reason, allowed) => {
    const { state, platform, send } = await page(runState, {
      fullChat: true,
      prepare(run) {
        if (reason === "ACCESS_REVOKED") {
          readLogicalChat.mockResolvedValue({
            work: {
              rootRunRef: run.ref,
              projectRef: run.projectRef,
              executionRootRefs: [run.ref],
              sessions: [
                {
                  sessionRef: run.sessionRef,
                  runRef: run.ref,
                  state: "RUNNING",
                },
              ],
            },
            executions: [],
          });
        }
        readChatRecipient.mockResolvedValue({
          ...run,
          target: { ...run.target, type: targetType },
          nextActions: ["OPEN"],
          sessionReadiness: {
            sessionRef: run.sessionRef,
            storageState: "LIVE",
            reason: "NO_SESSION_BLOCKER",
          },
        });
        preflightWorkMessages.mockResolvedValue({
          recipients: [
            {
              sessionRef: run.sessionRef,
              title: "Исполнитель",
              state: "FAILED",
              reason,
            },
          ],
        });
      },
    });
    const run = platform.runs.run_one;
    if (!run?.sessionRef) throw new Error("Synthetic session is missing");
    await vi.waitFor(() =>
      expect(preflightWorkMessages).toHaveBeenCalledWith(
        "STEER",
        [run.sessionRef],
        expect.any(AbortSignal),
      ),
    );
    await vi.waitFor(() => {
      expect(state.continuationNotice.value?.message).toBe(
        allowed
          ? undefined
          : reason === "WORKSPACE_SNAPSHOT_FAILED"
            ? "serverMessages.WORKSPACE_SNAPSHOT_FAILED"
            : `runs.delivery.reasons.${reason}`,
      );
      expect(state.canDeliverWorkMessage.value).toBe(allowed);
      expect(state.historyOnly.value).toBe(
        reason === "WORKSPACE_SNAPSHOT_FAILED" || reason === "ACCESS_REVOKED",
      );
    });
    expect(state.canAttachDuringWork.value).toBe(false);
    state.turn.value = "Продолжи эту сессию";
    expect(state.historyOnly.value).toBe(reason === "ACCESS_REVOKED");
    await state.submitChat();
    expect(send).not.toHaveBeenCalled();
    if (allowed) {
      expect(sendWorkMessage).toHaveBeenCalledWith(
        "STEER",
        "Продолжи эту сессию",
        [run.sessionRef],
        expect.any(String),
        undefined,
      );
    } else {
      expect(sendWorkMessage).not.toHaveBeenCalled();
    }
  },
);

it("проверяет право отмены отдельно от отправки текста и очереди", async () => {
  const { state } = await page("RUNNING", { fullChat: true });
  await vi.waitFor(() => expect(state.canDeliverWorkMessage.value).toBe(true));
  state.turn.value = "Дополнение";
  await state.submitChat("INTERRUPT");
  await state.submitChat("STOP");
  expect(sendWorkMessage).not.toHaveBeenCalled();
  await state.submitChat("QUEUE");
  expect(sendWorkMessage).toHaveBeenCalledExactlyOnceWith(
    "QUEUE",
    "Дополнение",
    ["session_one"],
    expect.any(String),
    undefined,
  );
});

it("при возврате доступа повторно проверяет активную сессию без отправки черновика", async () => {
  const { state } = await page("RUNNING", {
    fullChat: true,
    prepare(run) {
      run.nextActions = ["OPEN"];
      const target = { sessionRef: run.sessionRef, title: "Исполнитель" };
      preflightWorkMessages
        .mockResolvedValueOnce({
          recipients: [
            { ...target, state: "FAILED", reason: "ACCESS_REVOKED" },
          ],
        })
        .mockResolvedValue({ recipients: [{ ...target, state: "ACCEPTED" }] });
    },
  });
  await vi.waitFor(() => expect(state.historyOnly.value).toBe(true));
  state.turn.value = "Непереданный текст";
  await state.submitChat("QUEUE");
  await state.refreshContinuationTarget();
  await vi.waitFor(() => expect(state.canDeliverWorkMessage.value).toBe(true));
  expect(state.historyOnly.value).toBe(false);
  expect(state.turn.value).toBe("Непереданный текст");
  expect(sendWorkMessage).not.toHaveBeenCalled();
});

it("фиксирует по одному адресату на сотрудника и сохраняет явную старую сессию", async () => {
  const { state, router } = await page("RUNNING");
  const session = (
    sessionRef: string,
    agentRef: string,
    second: string,
  ): LogicalWorkSession => ({
    sessionRef,
    agentRef,
    runRef: `run_${sessionRef}`,
    title: "Сотрудник",
    state: "RUNNING",
    lastUsedAt: `2026-12-09T12:00:${second}Z`,
  });
  const recent = { ...session("ses_recent", "agt_one", "30"), titleOrdinal: 3 };
  const old = { ...session("ses_older", "agt_one", "10"), titleOrdinal: 2 };
  const other = { ...session("ses_other", "agt_two", "20"), titleOrdinal: 1 };
  readLogicalChat.mockResolvedValue({
    work: {
      rootRunRef: "run_one",
      executionRootRefs: ["run_one"],
      sessions: [recent, other, old],
    },
    executions: [],
  });
  preflightWorkMessages.mockResolvedValue({
    recipients: [recent, other].map(({ sessionRef, title }) => ({
      sessionRef,
      title,
      state: "ACCEPTED",
    })),
  });
  await router.replace({ query: { chat: "1" } });
  await vi.waitFor(() =>
    expect(
      state.addressedRecipients.value.map((entry) => entry.sessionRef),
    ).toEqual([recent.sessionRef, other.sessionRef]),
  );
  expect(preflightWorkMessages).toHaveBeenCalledExactlyOnceWith(
    "STEER",
    [],
    expect.any(AbortSignal),
  );
  expect(
    state.recipientLabel({ sessionRef: old.sessionRef, title: old.title }),
  ).toBe("Сотрудник · сессия 2");
  expect(state.recipientLabel(recent)).toBe("Сотрудник · сессия 3");
  state.turn.value = "Общий текст";
  await state.submitChat();
  expect(sendWorkMessage).toHaveBeenCalledWith(
    "STEER",
    "Общий текст",
    [recent.sessionRef, other.sessionRef],
    expect.any(String),
    undefined,
  );

  expect(state.canChooseRecipients.value).toBe(true);
  state.setRecipients([recent.sessionRef]);
  state.turn.value = "Дополнить @";
  expect(
    state.mentionCandidates.value.map(({ sessionRef }) => sessionRef),
  ).toEqual([other.sessionRef, old.sessionRef]);
  await state.addRecipient(old.sessionRef);
  expect(state.turn.value).toBe("Дополнить ");
  await state.addRecipient(other.sessionRef);
  expect(
    state.addressedRecipients.value.map((entry) => entry.sessionRef),
  ).toEqual([old.sessionRef, other.sessionRef]);
  await router.replace({ query: { chat: "1", sessionRef: old.sessionRef } });
  await vi.waitFor(() =>
    expect(state.addressedRecipients.value).toEqual([old]),
  );
  expect(state.canChooseRecipients.value).toBe(false);
  state.turn.value = "@";
  expect(state.mentionCandidates.value).toEqual([]);
  expect(readChatRecipient).toHaveBeenCalledWith(
    expect.any(Object),
    old.sessionRef,
    "org_synthetic",
    expect.any(AbortSignal),
  );
});

it.each(["ru", "en"] as const)(
  "выводит лимит и подсказку @ в локали %s",
  (locale) => {
    const hint = applicationI18n.global.t(
      "runs.delivery.broadcastSessionLimit",
      { limit: 50, mention: "@" },
      { locale },
    );

    expect(hint).toContain("50");
    expect(hint).toContain("@");
  },
);

it.each([true, false])(
  "при 51 сессии блокирует только общую отправку, повторяющиеся сотрудники: %s",
  async (repeatedEmployee) => {
    const { state, router, send, platform } = await page("RUNNING");
    const sessions: LogicalWorkSession[] = Array.from(
      { length: 51 },
      (_, index) => ({
        sessionRef: `session_${String(index)}`,
        agentRef: repeatedEmployee ? "agent_one" : `agent_${String(index)}`,
        runRef: `run_${String(index)}`,
        title: `Сессия ${String(index)}`,
        state: "RUNNING",
        lastUsedAt: "2026-12-09T12:00:00Z",
      }),
    );
    readLogicalChat.mockResolvedValue({
      work: { rootRunRef: "run_one", executionRootRefs: ["run_one"], sessions },
      executions: [],
    });

    await router.replace({ query: { chat: "1" } });
    await vi.waitFor(() =>
      expect(state.broadcastSessionLimitExceeded.value).toBe(true),
    );
    state.turn.value = "Черновик для выбранной сессии";
    await state.submitChat();
    expect(state.addressedRecipients.value).toEqual([]);
    expect(preflightWorkMessages).not.toHaveBeenCalled();
    expect(sendWorkMessage).not.toHaveBeenCalled();
    expect(send).not.toHaveBeenCalled();

    readChatRecipient.mockResolvedValue({
      ...platform.runs.run_one,
      ref: "run_50",
      sessionRef: "session_50",
    });
    await state.addRecipient("session_50");
    expect(state.broadcastSessionLimitExceeded.value).toBe(false);
    expect(
      state.addressedRecipients.value.map((entry) => entry.sessionRef),
    ).toEqual(["session_50"]);
    await vi.waitFor(() =>
      expect(state.canDeliverWorkMessage.value).toBe(true),
    );
    await state.submitChat();
    expect(sendWorkMessage).toHaveBeenCalledExactlyOnceWith(
      "STEER",
      "Черновик для выбранной сессии",
      ["session_50"],
      expect.any(String),
      undefined,
    );
    expect(preflightWorkMessages).not.toHaveBeenCalled();
  },
);

it.each(["RUNNING", "QUEUED", "WAITING_HUMAN", "CANCELLING"] as const)(
  "при потере связи с исполнителем %s предлагает сверить состояние без повторного запуска",
  async (runState) => {
    const canCancel = runState === "QUEUED";
    const { state, platform } = await page(runState, {
      prepare(current) {
        current.nextActions = canCancel ? ["OPEN", "CANCEL"] : ["OPEN"];
      },
    });
    const run = platform.runs.run_one;
    if (!run) throw new Error("Synthetic run is missing");
    readChatRecipient.mockResolvedValueOnce({
      ...run,
      nextActions: run.nextActions,
      sessionReadiness: {
        sessionRef: run.sessionRef,
        storageState: "INITIALIZING",
        reason: "WORKSPACE_WRITER_UNCONFIRMED",
      },
    });
    state.openActivity();
    await vi.waitFor(() =>
      expect(state.continuationNotice.value).toEqual({
        message: "serverMessages.WORKSPACE_WRITER_UNCONFIRMED",
        action: "REFRESH",
      }),
    );
    expect(state.draftDestination.value).toBe("");
    expect(state.blockedReason.value).toBe(
      canCancel
        ? "runs.waitingWriter runs.cancelWaitingWriter"
        : "runs.waitingWriter",
    );
  },
);

it.each([
  [
    "WORKSPACE_WRITER_UNCONFIRMED",
    "LIVE",
    "serverMessages.WORKSPACE_WRITER_UNCONFIRMED",
    "START_NEW",
  ],
  [
    "SESSION_EFFECT_PENDING",
    "LIVE",
    "serverMessages.SESSION_EFFECT_PENDING",
    "REFRESH",
  ],
  ["STORAGE_NOT_LIVE", "ARCHIVED", "runs.chatStorageArchived", "REFRESH"],
  ["STORAGE_NOT_LIVE", "PURGED", "runs.chatStoragePurged", "START_NEW"],
  [
    "SESSION_ACCOUNT_UNAVAILABLE",
    "LIVE",
    "runs.chatAccountUnavailable",
    "REFRESH",
  ],
  ["EARLIER_EXECUTION", "LIVE", "runs.chatEarlierExecution", "REFRESH"],
  ["UNSUPPORTED_NATIVE_VERSION", "LIVE", "runs.chatPriorVersion", "START_NEW"],
  ["NO_SESSION_BLOCKER", "LIVE", "runs.chatNoContinuation", "START_NEW"],
] as const)(
  "показывает точную причину и действие продолжения для %s/%s",
  async (reason, storageState, message, action) => {
    const { state, platform } = await page(
      reason === "EARLIER_EXECUTION" ? "QUEUED" : "SUCCEEDED",
    );
    const run = platform.runs.run_one;
    if (!run) throw new Error("Synthetic run is missing");
    if (reason === "WORKSPACE_WRITER_UNCONFIRMED")
      loadAssignedAgent.mockResolvedValueOnce(platform.agents.agent_one);
    readChatRecipient.mockResolvedValueOnce({
      ...run,
      nextActions: ["OPEN"],
      sessionReadiness: { sessionRef: run.sessionRef, storageState, reason },
    });
    state.openActivity();

    await vi.waitFor(() =>
      expect(state.continuationNotice.value).toEqual({ message, action }),
    );
    if (reason === "WORKSPACE_WRITER_UNCONFIRMED")
      expect(state.blockedReason.value).toBe("runs.closedWriter");
    if (message === "runs.chatNoContinuation")
      expect(state.historyOnly.value).toBe(true);
    if (action === "START_NEW") {
      await vi.waitFor(() => expect(state.startAgain.value).toBeDefined());
      expect(state.startAgain.value).toEqual({
        path: {
          name: "new-run",
          params: { projectRef: "project_one" },
          query: { chat: "1", targetType: "AGENT", targetRef: "agent_one" },
        },
        label: "runs.new",
      });
      return;
    }

    await state.refreshContinuationTarget();
    await vi.waitFor(() => {
      expect(readChatRecipient).toHaveBeenCalledTimes(2);
      expect(state.continuationNotice.value).toBeUndefined();
    });
  },
);

it.each([true, false])(
  "сохраняет черновик и закрывает продолжение при точном отказе снимка, полный чат: %s",
  async (fullChat) => {
    const { state, platform, send } = await page("RUNNING", {
      fullChat,
      prepare(run) {
        run.nextActions.push("CANCEL");
      },
    });
    if (!fullChat) state.openActivity();
    await vi.waitFor(() =>
      expect(state.canDeliverWorkMessage.value).toBe(true),
    );
    state.turn.value = "Черновик после ошибки";
    const run = platform.runs.run_one;
    if (!run?.sessionRef) throw new Error("Synthetic session is missing");

    // Прежняя версия запуска и логическая сессия сохраняются в run.changed.
    platform.runs[run.ref] = {
      ...run,
      sessionReadiness: {
        sessionRef: run.sessionRef,
        storageState: "LIVE",
        reason: "WORKSPACE_SNAPSHOT_FAILED",
      },
    };
    await vi.waitFor(() =>
      expect(state.continuationNotice.value).toEqual({
        message: "serverMessages.WORKSPACE_SNAPSHOT_FAILED",
        action: "START_NEW",
      }),
    );
    expect(state.startAgain.value?.path).toMatchObject({
      name: "new-run",
      query: { chat: "1", targetRef: "agent_one" },
    });
    expect(state.canAttachToTurn.value).toBe(false);
    expect(state.historyOnly.value).toBe(false);
    expect(readChatRecipient).toHaveBeenCalledTimes(1);
    await state.continueRun();
    for (const mode of ["STEER", "QUEUE", "INTERRUPT", "RESUME"] as const)
      await state.submitChat(mode);
    expect(send).not.toHaveBeenCalled();
    expect(sendWorkMessage).not.toHaveBeenCalled();
    expect(state.turn.value).toBe("Черновик после ошибки");

    await state.submitChat("STOP");
    expect(sendWorkMessage).toHaveBeenCalledExactlyOnceWith(
      "STOP",
      "",
      [run.sessionRef],
      expect.any(String),
      undefined,
    );
    expect(state.turn.value).toBe("Черновик после ошибки");
  },
);

it("сохраняет черновик после точного HTTP 409 и не повторяет прямое продолжение", async () => {
  const { state, send } = await page("SUCCEEDED", { fullChat: true });
  await vi.waitFor(() => expect(readChatRecipient).toHaveBeenCalledOnce());
  state.turn.value = "Черновик из завершённой сессии";
  send.mockRejectedValueOnce(
    new AppProblem({
      status: 409,
      code: "WORKSPACE_SNAPSHOT_FAILED",
      kind: "conflict",
      retryable: false,
    }),
  );

  await state.submitChat();
  expect(state.continuationNotice.value).toEqual({
    message: "serverMessages.WORKSPACE_SNAPSHOT_FAILED",
    action: "START_NEW",
  });
  await state.submitChat();
  expect(send).toHaveBeenCalledOnce();
  expect(sendWorkMessage).not.toHaveBeenCalled();
  expect(state.turn.value).toBe("Черновик из завершённой сессии");
});

it("показывает запрет записи из нового снимка с той же версией завершённого запуска", async () => {
  const { state, platform, send } = await page("FAILED", { fullChat: true });
  await vi.waitFor(() => expect(readChatRecipient).toHaveBeenCalledOnce());
  const run = platform.runs.run_one;
  if (!run?.sessionRef) throw new Error("Synthetic session is missing");
  state.turn.value = "Проверьте результат";
  platform.runs[run.ref] = {
    ...run,
    sessionReadiness: {
      sessionRef: run.sessionRef,
      storageState: "LIVE",
      reason: "WORKSPACE_WRITER_UNCONFIRMED",
    },
  };
  await vi.waitFor(() =>
    expect(state.blockedReason.value).toBe(
      "runs.closedWriter runs.unsentDraft",
    ),
  );
  expect(state.continuationNotice.value?.action).toBe("START_NEW");
  await state.continueRun();
  await state.submitChat();
  expect(state.turn.value).toBe("Проверьте результат");
  expect(send).not.toHaveBeenCalled();
  expect(sendWorkMessage).not.toHaveBeenCalled();
});

it("различает неподтверждённую запись сессии и ошибку снимка у разных получателей", async () => {
  const { state, send } = await page("RUNNING", {
    fullChat: true,
    prepare(run) {
      run.sessionReadiness = {
        sessionRef: run.sessionRef,
        storageState: "LIVE",
        reason: "WORKSPACE_WRITER_UNCONFIRMED",
      };
      readLogicalChat.mockResolvedValue({
        work: {
          rootRunRef: run.ref,
          projectRef: run.projectRef,
          executionRootRefs: [run.ref],
          sessions: [
            { sessionRef: run.sessionRef, runRef: run.ref, state: "RUNNING" },
            { sessionRef: "session_two", runRef: "run_two", state: "RUNNING" },
          ],
        },
        executions: [],
      });
      preflightWorkMessages.mockResolvedValue({
        recipients: [
          { sessionRef: run.sessionRef, state: "ACCEPTED" },
          {
            sessionRef: "session_two",
            state: "FAILED",
            reason: "WORKSPACE_SNAPSHOT_FAILED",
          },
        ],
      });
    },
  });
  await vi.waitFor(() =>
    expect(state.continuationNotice.value?.message).toBe(
      "runs.recipientsNotReady",
    ),
  );
  expect(state.workspaceFailures.value.get("session_one")).toBe(
    "serverMessages.WORKSPACE_WRITER_UNCONFIRMED",
  );
  expect(state.workspaceFailures.value.get("session_two")).toBe(
    "serverMessages.WORKSPACE_SNAPSHOT_FAILED",
  );
  expect(state.draftDestination.value).toBe("");
  state.turn.value = "Черновик";
  await state.submitChat();
  expect(state.turn.value).toBe("Черновик");
  expect(send).not.toHaveBeenCalled();
  expect(sendWorkMessage).not.toHaveBeenCalled();
});

it("даёт рассылку доступному адресату, сохраняя exact recipient для серверной квитанции отказа", async () => {
  const { state, send } = await page("RUNNING", {
    fullChat: true,
    prepare(run) {
      const first = {
        sessionRef: run.sessionRef,
        runRef: run.ref,
        state: "RUNNING",
        title: "Снимок",
      };
      const second = {
        sessionRef: "session_two",
        runRef: "run_two",
        state: "RUNNING",
        title: "Доступен",
      };
      readLogicalChat.mockResolvedValue({
        work: {
          rootRunRef: run.ref,
          projectRef: run.projectRef,
          executionRootRefs: [run.ref],
          sessions: [first, second],
        },
        executions: [],
      });
      preflightWorkMessages.mockResolvedValue({
        recipients: [
          {
            sessionRef: first.sessionRef,
            title: first.title,
            state: "FAILED",
            reason: "WORKSPACE_SNAPSHOT_FAILED",
          },
          {
            sessionRef: second.sessionRef,
            title: second.title,
            state: "ACCEPTED",
          },
        ],
      });
    },
  });
  await vi.waitFor(() => expect(state.canAttachDuringWork.value).toBe(true));
  expect(state.continuationNotice.value).toBeUndefined();
  state.turn.value = "Продолжите задачу";
  await state.submitChat();
  expect(send).not.toHaveBeenCalled();
  expect(sendWorkMessage).toHaveBeenCalledExactlyOnceWith(
    "STEER",
    "Продолжите задачу",
    ["session_one", "session_two"],
    expect.any(String),
    undefined,
  );
});

it.each([true, false])(
  "показывает переход к точному окружению только при доступе к сотруднику: %s",
  async (canViewAgent) => {
    const { state, platform, send } = await page();
    const run = platform.runs.run_one;
    if (!run) throw new Error("Synthetic run is missing");
    readChatRecipient.mockResolvedValueOnce({
      ...run,
      nextActions: ["OPEN"],
      sessionReadiness: {
        sessionRef: run.sessionRef,
        storageState: "LIVE",
        reason: "DEFAULT_ROLE_IMAGE_STALE",
      },
    });
    loadAssignedAgent.mockReset();
    if (canViewAgent) loadAssignedAgent.mockResolvedValue({});
    else loadAssignedAgent.mockRejectedValue(new Error("Agent access denied"));
    state.openActivity();
    await vi.waitFor(() => {
      expect(loadAssignedAgent).toHaveBeenCalledExactlyOnceWith(
        "project_one",
        "agent_one",
        expect.any(AbortSignal),
      );
      expect(state.continuationNotice.value).toEqual({
        message: "runtime.environmentDefaultImageStale",
        action: canViewAgent ? "ENVIRONMENT" : "REFRESH",
      });
    });
    expect(state.staleEnvironmentLink.value).toEqual(
      canViewAgent
        ? {
            name: "agent",
            params: { projectRef: "project_one", agentRef: "agent_one" },
            query: { tab: "environment" },
          }
        : undefined,
    );
    state.turn.value = "Сохранённый черновик";
    await state.continueRun();
    expect(send).not.toHaveBeenCalled();
    expect(state.turn.value).toBe("Сохранённый черновик");
  },
);

it("предлагает новый запуск при сбое проверки доступа точной сессии даже с ADD_TURN", async () => {
  const { state, platform } = await page("FAILED");
  const run = platform.runs.run_one;
  if (!run) throw new Error("Synthetic run is missing");
  const failed = { ...run, safeErrorCode: "RUNTIME_DELIVERY_ACCESS_DENIED" };
  platform.runs[run.ref] = failed;
  readChatRecipient.mockResolvedValueOnce(failed);
  state.openActivity();

  await vi.waitFor(() =>
    expect(state.continuationNotice.value).toEqual({
      message: "serverMessages.RUNTIME_DELIVERY_ACCESS_DENIED",
      action: "START_NEW",
    }),
  );
  expect(state.startAgain.value).toMatchObject({
    path: {
      name: "new-run",
      params: { projectRef: "project_one" },
      query: { chat: "1", targetType: "AGENT", targetRef: "agent_one" },
    },
    label: "runs.new",
  });
  state.turn.value = "Черновик выбранной сессии";

  await state.refreshContinuationTarget();
  await vi.waitFor(() => {
    expect(readChatRecipient).toHaveBeenCalledTimes(2);
    expect(state.canAttachToTurn.value).toBe(true);
    expect(state.continuationNotice.value).toBeUndefined();
  });
  expect(state.turn.value).toBe("Черновик выбранной сессии");
});

it("позволяет заново выбрать сессию из недоступного маршрута без отправки", async () => {
  const { state, router, send } = await page();
  await router.replace({ query: { chat: "1", sessionRef: "missing_session" } });

  await vi.waitFor(() =>
    expect(state.continuationNotice.value).toEqual({
      message: "runs.chatSessionUnavailable",
      action: "SESSIONS",
    }),
  );
  expect(readChatRecipient).not.toHaveBeenCalled();
  expect(state.startAgain.value).toBeUndefined();
  state.showContinuationSessions();

  await vi.waitFor(() => expect(readChatRecipient).toHaveBeenCalledOnce());
  expect(router.currentRoute.value.query).toEqual({ chat: "1" });
  expect(send).not.toHaveBeenCalled();
});

it.each(["LIVE", "ARCHIVED"] as const)(
  "маршрутизирует уточнение координатору по готовности точной сессии %s",
  async (storageState) => {
    const { state, platform, send } = await page();
    const run = platform.runs.run_one;
    if (!run) throw new Error("Synthetic run is missing");
    readChatRecipient.mockResolvedValue({
      ...run,
      target: { ...run.target, type: "WORKFLOW" },
      sessionReadiness: {
        sessionRef: run.sessionRef,
        storageState,
        reason:
          storageState === "LIVE" ? "NO_SESSION_BLOCKER" : "STORAGE_NOT_LIVE",
      },
    });
    sendWorkMessage.mockResolvedValue(true);
    state.openActivity();
    await vi.waitFor(() => {
      expect(readChatRecipient).toHaveBeenCalledOnce();
      expect(state.continuationNotice.value?.message).toBe(
        storageState === "LIVE" ? undefined : "runs.chatStorageArchived",
      );
    });
    state.turn.value = "Уточнение координатору";
    await state.submitChat();

    expect(send).not.toHaveBeenCalled();
    if (storageState === "LIVE") {
      expect(sendWorkMessage).toHaveBeenCalledExactlyOnceWith(
        "STEER",
        "Уточнение координатору",
        [run.sessionRef],
        expect.any(String),
        undefined,
      );
      expect(state.turn.value).toBe("");
    } else {
      expect(sendWorkMessage).not.toHaveBeenCalled();
      expect(state.turn.value).toBe("Уточнение координатору");
    }
  },
);

it("фиксирует текст до ожидания вложений и отклоняет повторный submit", async () => {
  const { state, send } = await page();
  state.openActivity();
  await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(true));
  let finish!: (value: string) => void;
  state.turnAttachmentComposer.value = {
    finalize: () =>
      new Promise((resolve) => {
        finish = resolve;
      }),
    clear: vi.fn(),
  };
  state.turn.value = "Первый текст";
  const saving = state.submitChat();
  state.turn.value = "Поздний текст";
  await state.submitChat();
  finish("attachments_one");
  await saving;
  expect(send).toHaveBeenCalledOnce();
  expect(send).toHaveBeenCalledWith(
    "session_one",
    {
      runRef: "run_one",
      task: "Первый текст",
      attachmentSetRef: "attachments_one",
    },
    expect.any(String),
  );
});

it("при отзыве каналов во время подготовки вложений не отправляет старые ссылки и не добавляет новые", async () => {
  readSubscription.mockResolvedValueOnce({
    launchChannels: [{ ref: "tgs_fixture", kind: "TELEGRAM" }],
    personalLaunchSelectionSupported: true,
  });
  readMattermostSubscription.mockResolvedValueOnce({
    channel: { ref: "mms_fixture", kind: "MATTERMOST" },
  });
  const { state, send } = await page();
  state.openActivity();
  await vi.waitFor(() => {
    expect(state.canAttachToTurn.value).toBe(true);
    expect(state.selectedContinuationNotificationRefs.value).toEqual([
      "tgs_fixture",
      "mms_fixture",
    ]);
  });
  let finish!: (value: string) => void;
  state.turnAttachmentComposer.value = {
    finalize: () =>
      new Promise((resolve) => {
        finish = resolve;
      }),
    clear: vi.fn(),
  };
  state.turn.value = "Первый текст";
  const saving = state.continueRun();
  readSubscription.mockRejectedValueOnce({ status: 403 });
  readMattermostSubscription.mockResolvedValueOnce({
    channel: { ref: "mms_new", kind: "MATTERMOST" },
  });
  window.dispatchEvent(new Event("focus"));
  await vi.waitFor(() =>
    expect(state.selectedContinuationNotificationRefs.value).toEqual([
      "mms_new",
    ]),
  );
  finish("attachments_one");
  await saving;
  expect(send).toHaveBeenCalledExactlyOnceWith(
    "session_one",
    {
      runRef: "run_one",
      task: "Первый текст",
      attachmentSetRef: "attachments_one",
      notificationSelection: { channelRefs: [], explicitPersonal: true },
    },
    expect.any(String),
  );
});

it.each([
  ["ERROR", false],
  ["PURGED", false],
  ["ERROR", true],
  ["PURGED", true],
  ["WORKSPACE_SNAPSHOT_FAILED", true],
] as const)(
  "блокирует продолжение при %s без потери черновика, отказ во время загрузки: %s",
  async (reason, late) => {
    const { state, platform, send } = await page();
    state.openActivity();
    await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(true));
    const run = platform.runs.run_one;
    if (!run?.sessionRef) throw new Error("Missing session fixture");
    const sessionRef = run.sessionRef;
    const block = () => {
      platform.runs.run_one = {
        ...run,
        sessionReadiness: {
          sessionRef,
          storageState:
            reason === "WORKSPACE_SNAPSHOT_FAILED" ? "LIVE" : reason,
          reason:
            reason === "WORKSPACE_SNAPSHOT_FAILED"
              ? reason
              : "STORAGE_NOT_LIVE",
        },
      };
    };
    const clear = vi.fn();
    const prepared = createDeferred<string>();
    const finalize = vi.fn(() => prepared.promise);
    state.turnAttachmentComposer.value = { finalize, clear };
    state.turn.value = "Сохранённый ввод";
    if (!late) block();
    const pending = state.continueRun();
    if (late) block();
    prepared.resolve("attachments_one");
    await pending;
    expect(finalize).toHaveBeenCalledTimes(late ? 1 : 0);
    expect(send).not.toHaveBeenCalled();
    expect(clear).not.toHaveBeenCalled();
    expect(state.turn.value).toBe("Сохранённый ввод");
    expect(state.busy.value).toBe(false);
  },
);

it("сохраняет ввод до повторной проверки хранилища и не отправляет его автоматически", async () => {
  const { state, platform, send } = await page();
  state.openActivity();
  await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(true));
  const run = platform.runs.run_one;
  if (!run?.sessionRef) throw new Error("Missing session fixture");
  state.turn.value = "Отправлю после восстановления";
  platform.runs.run_one = {
    ...run,
    sessionReadiness: {
      sessionRef: run.sessionRef,
      storageState: "ERROR",
      reason: "STORAGE_NOT_LIVE",
    },
  };
  expect(state.continuationNotice.value?.message).toBe(
    "common.sessionStorageUnavailable",
  );
  await state.continueRun();
  await state.refreshContinuationTarget();
  await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(true));
  expect(send).not.toHaveBeenCalled();
  expect(state.turn.value).toBe("Отправлю после восстановления");
  await state.continueRun();
  expect(send).toHaveBeenCalledTimes(1);
});

it.each(["sessionRef", "rootRunRef", "projectRef", "version"] as const)(
  "игнорирует ошибку хранилища для чужого или старого запуска (%s)",
  async (field) => {
    const { state, platform, send } = await page();
    state.openActivity();
    await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(true));
    const run = platform.runs.run_one;
    if (!run?.sessionRef) throw new Error("Missing session fixture");
    platform.runs.run_one = {
      ...run,
      [field]: field === "version" ? 0 : "other_scope",
      sessionReadiness: {
        sessionRef: field === "sessionRef" ? "other_scope" : run.sessionRef,
        storageState: "ERROR",
        reason: "STORAGE_NOT_LIVE",
      },
    };
    state.turn.value = "Исходная сессия";
    await state.continueRun();
    expect(send).toHaveBeenCalledTimes(1);
  },
);

it("при отзыве ADD_TURN во время подготовки вложений оставляет черновик", async () => {
  const { state, send, platform } = await page();
  state.openActivity();
  await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(true));
  const clear = vi.fn();
  state.turnAttachmentComposer.value = {
    finalize: () => {
      const current = platform.runs.run_one;
      if (!current) throw new Error("Missing run fixture");
      current.nextActions = [];
      return Promise.resolve("attachments_one");
    },
    clear,
  };
  state.turn.value = "Оставить черновик";
  await state.continueRun();
  expect(send).not.toHaveBeenCalled();
  expect(clear).not.toHaveBeenCalled();
  expect(state.turn.value).toBe("Оставить черновик");
});

it("не отправляет continuation после смены Run во время finalize", async () => {
  const { state, router, send } = await page();
  state.openActivity();
  await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(true));
  let finish!: (value: string) => void;
  state.turnAttachmentComposer.value = {
    finalize: () =>
      new Promise((resolve) => {
        finish = resolve;
      }),
    clear: vi.fn(),
  };
  state.turn.value = "Первый текст";
  const saving = state.continueRun();
  await router.push("/runs/run_other");
  state.turn.value = "Новый контекст";
  finish("attachments_one");
  await saving;
  expect(send).not.toHaveBeenCalled();
  expect(state.turn.value).toBe("Новый контекст");
});

it("не заменяет отозванную модель автоматически и связывает новый выбор со следующим ходом", async () => {
  const { state, send, realtime } = await page();
  state.openActivity();
  await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(true));
  state.turn.value = "Проверь таблицу";
  state.modelChoice.value = "choice_" + "a".repeat(64);
  await state.continueRun();
  expect(send).not.toHaveBeenCalled();
  const ref = "choice_" + "b".repeat(64);
  loadAttachmentEligibility.mockResolvedValue({
    eligible: false,
    runVersion: 1,
    modelChoices: [
      { ref, model: "next-model", provider: "published", current: false },
    ],
  });
  realtime.platformSequence++;
  await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(false));
  expect(state.choiceStale.value).toBe(true);
  expect(state.turn.value).toBe("Проверь таблицу");
  state.modelChoice.value = ref;
  await state.continueRun();
  expect(send).toHaveBeenCalledOnce();
  expect(send.mock.calls[0]?.[1]).toMatchObject({
    modelChoiceRef: ref,
    task: "Проверь таблицу",
  });
});

it("после 429 позволяет повторить проверку файлов без отправки черновика", async () => {
  const { state, send, realtime } = await page();
  state.openActivity();
  await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(true));
  state.turn.value = "Сохранить текст";
  loadAttachmentEligibility.mockRejectedValueOnce(
    new AppProblem({
      code: "RATE_LIMITED",
      retryable: true,
      status: 429,
      kind: "unavailable",
    }),
  );
  realtime.platformSequence++;
  await vi.waitFor(() =>
    expect(state.canRetryTurnAttachments.value).toBe(true),
  );
  expect(state.canAttachToTurn.value).toBe(false);
  const count = loadAttachmentEligibility.mock.calls.length;
  state.retryAttachmentAccess.value++;
  await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(true));
  expect(state.canRetryTurnAttachments.value).toBe(false);
  expect(loadAttachmentEligibility).toHaveBeenCalledTimes(count + 1);
  expect(state.turn.value).toBe("Сохранить текст");
  expect(send).not.toHaveBeenCalled();
});

it("после отзыва права сбрасывает вложения и оставляет отправку текста", async () => {
  const { state, send, realtime } = await page();
  state.openActivity();
  await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(true));
  const clear = vi.fn();
  const finalize = vi.fn();
  state.turnAttachmentComposer.value = { clear, finalize };
  state.turn.value = "Текст после отзыва";
  loadAttachmentEligibility.mockResolvedValue({
    eligible: false,
    runVersion: 1,
  });
  realtime.platformSequence++;
  await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(false));
  expect(clear).not.toHaveBeenCalled();
  await state.continueRun();
  expect(finalize).not.toHaveBeenCalled();
  expect(send).toHaveBeenCalledWith(
    "session_one",
    {
      runRef: "run_one",
      task: "Текст после отзыва",
    },
    expect.any(String),
  );
});

function textReviewGate(): OwnerGate {
  return {
    ref: "gate_text",
    runRef: "run_one",
    projectRef: "project_one",
    organizationRef: "org_synthetic",
    scopeKind: "PROJECT",
    version: 2,
    state: "OPEN",
    textReview: { sha256: "a".repeat(64) },
    nextActions: ["RESOLVE_GATE"],
    allowedDecisions: ["APPROVE", "REQUEST_CHANGES", "REJECT"],
  } as OwnerGate;
}

it("связывает решение с текущим запуском чата и скрывает ссылку при смене контекста", async () => {
  const gate = {
    ...textReviewGate(),
    ref: "gate_current",
    runRef: "run_current",
  };
  const { state, platform, router } = await page("SUCCEEDED", {
    fullChat: true,
    prepare(anchor) {
      anchor.gateRefs = ["gate_text"];
      const current: Run = {
        ...anchor,
        ref: gate.runRef,
        rootRunRef: gate.runRef,
        state: "WAITING_HUMAN",
        gateRefs: [gate.ref],
      };
      readLogicalChat.mockResolvedValue({
        work: {
          rootRunRef: anchor.ref,
          latestRunRef: current.ref,
          state: current.state,
          projectRef: current.projectRef,
          executionRootRefs: [anchor.ref, current.ref],
          sessions: [],
        },
        executions: [anchor, current].map((run) => ({
          run,
          graph: { runRef: run.ref, nodes: [] },
          events: [],
        })),
      });
    },
  });
  platform.gates.gate_text = textReviewGate();
  await vi.waitFor(() => expect(state.actionRun.value?.ref).toBe(gate.runRef));
  expect(state.chatReviewRoute.value).toBeUndefined();
  platform.gates[gate.ref] = gate;
  expect(state.chatReviewRoute.value).toEqual({
    path: "/decisions",
    query: { gateRef: gate.ref, projectRef: gate.projectRef },
  });
  for (const change of [
    { state: "APPROVED" },
    { nextActions: [] },
    { allowedDecisions: [] },
    { textReview: undefined },
    { projectRef: "project_other" },
    { runRef: "run_one" },
    { organizationRef: "org_other" },
  ] satisfies Partial<OwnerGate>[]) {
    platform.gates[gate.ref] = { ...gate, ...change };
    expect(state.chatReviewRoute.value).toBeUndefined();
  }
  platform.gates[gate.ref] = gate;
  if (!platform.bootstrap) throw new Error("Missing test owner");
  platform.bootstrap.supportViewRef = "support_view";
  expect(state.chatReviewRoute.value).toBeUndefined();
  delete platform.bootstrap.supportViewRef;
  expect(state.chatReviewRoute.value?.query.gateRef).toBe(gate.ref);
  await router.replace({ query: { chat: "1", sessionRef: "session_other" } });
  expect(state.chatReviewRoute.value).toBeUndefined();
});

async function graphReview() {
  const { state, platform } = await page("WAITING_HUMAN");
  const gate = textReviewGate();
  platform.gates[gate.ref] = gate;
  state.markReview(gate, true);
  const decide = vi.spyOn(platform, "decide").mockResolvedValue(gate);
  return { state, platform, gate, decide };
}

it("в графе сохраняет полный комментарий из 4000 символов, включая пробелы, эмодзи и переводы строк", async () => {
  const { state, gate, decide } = await graphReview();
  const comment = "  " + "📝".repeat(3996) + "ж\n";
  state.comments.value[gate.ref] = comment + "?";
  await state.decide(gate, "REQUEST_CHANGES");
  expect(decide).not.toHaveBeenCalled();
  expect(state.comments.value[gate.ref]).toBe(comment + "?");
  expect(state.reviewValidation.value[gate.ref]).toBe(
    "decisions.commentTooLong",
  );
  state.comments.value[gate.ref] = comment;
  await state.decide(gate, "REQUEST_CHANGES");
  expect(decide).toHaveBeenCalledExactlyOnceWith(gate, {
    decision: "REQUEST_CHANGES",
    comment,
  });
  expect(state.reviewValidation.value[gate.ref]).toBeUndefined();
  expect(state.comments.value[gate.ref]).toBeUndefined();
});

it.each(["REQUEST_CHANGES", "REJECT"] as const)(
  "в графе отклоняет пустой комментарий к тексту для %s",
  async (decision) => {
    const { state, gate, decide } = await graphReview();
    state.comments.value[gate.ref] = "   \n";
    await state.decide(gate, decision);
    expect(decide).not.toHaveBeenCalled();
    expect(state.reviewValidation.value[gate.ref]).toBe(
      decision === "REJECT"
        ? "decisions.rejectionRequired"
        : "decisions.changesRequired",
    );
  },
);

it.each([
  "support",
  "supportStart",
  "supportBootstrap",
  "rights",
  "version",
  "verification",
  "closed",
  "decision",
] as const)(
  "не отправляет решение из графа при смене условий %s",
  async (change) => {
    if (change === "support") setSupportContext("support_fixture");
    const { state, platform, gate, decide } = await graphReview();
    const saving = state.decide(gate, "APPROVE");
    if (change === "supportStart") setSupportContext("support_fixture");
    if (change === "supportBootstrap" && platform.bootstrap)
      platform.bootstrap.supportViewRef = "support_fixture";
    if (change === "closed")
      platform.gates[gate.ref] = { ...gate, state: "APPROVED" };
    if (change === "decision")
      platform.gates[gate.ref] = { ...gate, allowedDecisions: ["REJECT"] };
    if (change === "rights")
      platform.gates[gate.ref] = { ...gate, nextActions: [] };
    if (change === "version")
      platform.gates[gate.ref] = { ...gate, version: 3 };
    if (change === "verification") state.markReview(gate, false);
    await saving;
    expect(decide).not.toHaveBeenCalled();
  },
);

it("сохраняет исходные version/comment решения при ожидании вложений", async () => {
  const { state, gate: current, decide } = await ordinaryGate();
  // Меняется локальная копия, открытое решение в хранилище по-прежнему той же версии.
  const gate = { ...current };
  let finish!: (value: string) => void;
  state.gateAttachmentComposers.set(gate.ref, {
    finalize: () =>
      new Promise((resolve) => {
        finish = resolve;
      }),
    clear: vi.fn(),
  });
  state.comments.value[gate.ref] = "Первый комментарий";
  const saving = state.decide(gate, "APPROVE");
  gate.version = 3;
  state.comments.value[gate.ref] = "Поздний комментарий";
  finish("attachments_one");
  await saving;
  expect(decide).toHaveBeenCalledWith(
    expect.objectContaining({ ref: gate.ref, version: 2 }),
    {
      decision: "APPROVE",
      comment: "Первый комментарий",
      attachmentSetRef: "attachments_one",
    },
  );
});

it.each(["session", "owner"] as const)(
  "смена контекста %s во время подготовки прерывает продолжение до мутации",
  async (change) => {
    const { state, router, send, platform } = await page("SUCCEEDED", {
      fullChat: true,
    });
    Object.assign(window, { sessionStorage: memoryStorage() });
    await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(true));
    const prepared = createDeferred<string>();
    state.turnAttachmentComposer.value = {
      finalize: () => prepared.promise,
      clear: vi.fn(),
    };
    state.turn.value = "Черновик общего чата";
    const pending = state.continueRun();
    if (change === "session")
      await router.replace({ query: { chat: "1", sessionRef: "session_one" } });
    else if (platform.bootstrap)
      platform.bootstrap.currentUser.ref = "usr_other";
    await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(true));
    expect(state.turn.value).toBe("");
    state.turn.value = "Отдельный черновик";
    prepared.resolve("");
    await pending;
    expect(send).not.toHaveBeenCalled();
    expect(state.turn.value).toBe("Отдельный черновик");
    if (change === "session") await router.replace({ query: { chat: "1" } });
    else if (platform.bootstrap)
      platform.bootstrap.currentUser.ref = "usr_synthetic";
    expect(state.turn.value).toBe("Черновик общего чата");
  },
);

it("поздняя квитанция не очищает такой же текст в отдельной сессии того же запуска", async () => {
  const { state, router, send, platform } = await page("SUCCEEDED", {
    fullChat: true,
  });
  Object.assign(window, { sessionStorage: memoryStorage() });
  await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(true));
  const run = platform.runs.run_one;
  if (!run) throw new Error("Missing test run");
  const receipt = createDeferred<Run>();
  send.mockImplementationOnce(() => receipt.promise);
  state.turn.value = "Продолжай";
  const pending = state.continueRun();
  await vi.waitFor(() => expect(send).toHaveBeenCalledOnce());
  await router.replace({ query: { chat: "1", sessionRef: run.sessionRef } });
  expect(state.turn.value).toBe("");
  state.turn.value = "Продолжай";
  receipt.resolve(run);
  await pending;
  expect(state.turn.value).toBe("Продолжай");
  expect(send).toHaveBeenCalledOnce();
});

it("отзыв роли немедленно снимает режим отладки, повторное назначение само его не включает", async () => {
  const { state, platform } = await page("SUCCEEDED", { fullChat: true });
  const bootstrap = platform.bootstrap;
  if (!bootstrap) throw new Error("Missing bootstrap");
  bootstrap.platformRole = "OWNER";
  state.debugMode.value = true;
  expect(state.chatDebug.value).toBe(true);
  bootstrap.platformRole = "MEMBER";
  expect(state.chatDebug.value).toBe(false);
  bootstrap.platformRole = "ADMINISTRATOR";
  expect(state.chatDebug.value).toBe(false);
});

it("не предлагает новый запуск при просмотре без права запуска точной цели", async () => {
  const { state, platform } = await page("SUCCEEDED", { fullChat: true });
  await vi.waitFor(() => expect(state.startAgain.value).toBeDefined());
  const agent = platform.agents.agent_one;
  const project = platform.projects.project_one;
  if (!agent || !project) throw new Error("Missing synthetic target");
  agent.nextActions = ["OPEN"];
  expect(state.startAgain.value).toBeUndefined();
  agent.nextActions = ["OPEN", "LAUNCH"];
  expect(state.startAgain.value).toBeDefined();
  project.nextActions = ["OPEN"];
  expect(state.startAgain.value).toBeUndefined();
});
it("объединяет частые сигналы для одного запуска, игнорирует запоздалый допуск и сразу проверяет явный повтор", async () => {
  const { state, realtime } = await page();
  state.openActivity();
  await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(true));
  const pending = createDeferred<{ eligible: boolean; runVersion: number }>();
  loadAttachmentEligibility
    .mockClear()
    .mockReturnValueOnce(pending.promise)
    .mockResolvedValueOnce({ eligible: false, runVersion: 1 });
  vi.useFakeTimers();
  try {
    for (let i = 0; i < 8; i++) {
      realtime.platformSequence++;
      await vi.advanceTimersByTimeAsync(50);
    }
    expect(loadAttachmentEligibility).toHaveBeenCalledTimes(2);
    expect(state.canAttachToTurn.value).toBe(false);
    pending.resolve({ eligible: true, runVersion: 1 });
    await vi.advanceTimersByTimeAsync(1);
    expect(state.canAttachToTurn.value).toBe(false);
    realtime.platformSequence++;
    await nextTick();
    state.retryAttachmentAccess.value++;
    await vi.advanceTimersByTimeAsync(1);
    expect(loadAttachmentEligibility).toHaveBeenCalledTimes(3);
    expect(state.canAttachToTurn.value).toBe(true);
    await vi.advanceTimersByTimeAsync(1000);
    expect(loadAttachmentEligibility).toHaveBeenCalledTimes(3);
  } finally {
    vi.useRealTimers();
  }
});

it("проверяет право на вложения при восстановлении потока один раз, включая отзыв", async () => {
  const { state, realtime, send } = await page();
  state.openActivity();
  await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(true));
  state.turn.value = "Текст после обрыва";
  loadAttachmentEligibility.mockClear().mockResolvedValue({
    eligible: false,
    runVersion: 1,
  });
  for (const phase of [
    "connecting",
    "recovering",
    "offline",
    "connecting",
  ] as const) {
    realtime.platformState.state = phase;
    await nextTick();
  }
  expect(loadAttachmentEligibility).not.toHaveBeenCalled();
  realtime.platformState.state = "live";
  realtime.platformSequence++;
  await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(false));
  expect(loadAttachmentEligibility).toHaveBeenCalledTimes(1);
  expect(state.turn.value).toBe("Текст после обрыва");
  expect(send).not.toHaveBeenCalled();
});

it.each([false, true])(
  "во время Retry-After объединяет события и отменяет устаревшие проверки вложений, переход %s",
  async (leave) => {
    const { state, realtime, send, router } = await page();
    state.openActivity();
    await vi.waitFor(() => expect(state.canAttachToTurn.value).toBe(true));
    loadAttachmentEligibility.mockClear().mockRejectedValueOnce(
      new AppProblem({
        code: "RATE_LIMITED",
        retryable: true,
        status: 429,
        kind: "unavailable",
        retryAfterSeconds: 3,
      }),
    );
    vi.useFakeTimers();
    try {
      realtime.platformSequence++;
      await vi.advanceTimersByTimeAsync(1);
      expect(state.canAttachToTurn.value).toBe(false);
      realtime.platformState.state = "live";
      await vi.advanceTimersByTimeAsync(1000);
      state.retryAttachmentAccess.value++;
      await vi.advanceTimersByTimeAsync(1000);
      realtime.platformSequence++;
      await vi.advanceTimersByTimeAsync(998);
      expect(loadAttachmentEligibility).toHaveBeenCalledTimes(1);
      if (leave) await router.push("/runs/run_other");
      await vi.advanceTimersByTimeAsync(5000);
      expect(loadAttachmentEligibility).toHaveBeenCalledTimes(leave ? 1 : 2);
      expect(state.canAttachToTurn.value).toBe(!leave);
      expect(send).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
    }
  },
);

async function ordinaryGate() {
  const { state, platform } = await page("WAITING_HUMAN");
  const gate: OwnerGate = {
    ...textReviewGate(),
    textReview: undefined,
    allowedDecisions: ["APPROVE", "REQUEST_CHANGES", "REJECT", "CANCEL"],
  };
  platform.gates[gate.ref] = gate;
  const decide = vi.spyOn(platform, "decide").mockResolvedValue(gate);
  return { state, platform, gate, decide };
}

it.each(["REQUEST_CHANGES", "REJECT"] as const)(
  "проверяет комментарий до вложений и возвращает фокус для обычного решения %s",
  async (decision) => {
    const { state, gate, decide } = await ordinaryGate();
    const finalize = vi.fn().mockResolvedValue("files");
    const focus = vi.fn();
    state.gateAttachmentComposers.set(gate.ref, { finalize, clear: vi.fn() });
    state.comments.value[gate.ref] = "   \n";
    state.gateCommentInputs.set(gate.ref, { focus });
    await state.decide(gate, decision);
    expect(finalize).not.toHaveBeenCalled();
    expect(decide).not.toHaveBeenCalled();
    expect(state.reviewValidation.value[gate.ref]).toBe(
      decision === "REJECT"
        ? "decisions.rejectionRequired"
        : "decisions.changesRequired",
    );
    expect(focus).toHaveBeenCalledOnce();
    state.comments.value[gate.ref] = "  Уточните итог  ";
    await state.decide(gate, decision);
    expect(decide).toHaveBeenCalledExactlyOnceWith(gate, {
      decision,
      comment: "Уточните итог",
      attachmentSetRef: "files",
    });
    expect(state.reviewValidation.value[gate.ref]).toBeUndefined();
  },
);

it("отменяет только открытое согласование один раз без обязательной причины", async () => {
  const { state, gate, decide } = await ordinaryGate();
  await Promise.all([
    state.decide(gate, "CANCEL"),
    state.decide(gate, "CANCEL"),
  ]);
  expect(decide).toHaveBeenCalledExactlyOnceWith(gate, {
    decision: "CANCEL",
    comment: undefined,
  });
});

it.each([
  "rights",
  "closed",
  "removed",
  "changed",
  "version",
  "support",
] as const)(
  "перед отменой повторно проверяет решение после загрузки вложения при изменении %s",
  async (change) => {
    const { state, platform, gate, decide } = await ordinaryGate();
    state.comments.value[gate.ref] = "Сохранить обе версии";
    const pending = createDeferred<string>();
    const finalize = vi.fn(() => pending.promise);
    state.gateAttachmentComposers.set(gate.ref, { finalize, clear: vi.fn() });
    const saving = state.decide(gate, "CANCEL");
    expect(finalize).toHaveBeenCalledOnce();
    if (change === "support") setSupportContext("support_fixture");
    if (change === "rights")
      platform.gates[gate.ref] = { ...gate, nextActions: [] };
    if (change === "closed")
      platform.gates[gate.ref] = { ...gate, state: "REJECTED" };
    if (change === "removed") Reflect.deleteProperty(platform.gates, gate.ref);
    if (change === "changed")
      platform.gates[gate.ref] = { ...gate, allowedDecisions: ["REJECT"] };
    if (change === "version")
      platform.gates[gate.ref] = { ...gate, version: gate.version + 1 };
    pending.resolve("files");
    await saving;
    expect(decide).not.toHaveBeenCalled();
    expect(state.comments.value[gate.ref]).toBe("Сохранить обе версии");
  },
);

it("ждёт готовности вложений при отмене и сохраняет добровольную причину", async () => {
  const { state, gate, decide } = await ordinaryGate();
  state.comments.value[gate.ref] = "  Сохранить обе версии  ";
  state.gateAttachmentStates.value[gate.ref] = { ready: false };
  await state.decide(gate, "CANCEL");
  expect(decide).not.toHaveBeenCalled();
  state.gateAttachmentStates.value[gate.ref] = { ready: true };
  await state.decide(gate, "CANCEL");
  expect(decide).toHaveBeenCalledExactlyOnceWith(gate, {
    decision: "CANCEL",
    comment: "Сохранить обе версии",
  });
});

it("проверяет 4000 символов обычного решения до передачи файлов", async () => {
  const { state, gate, decide } = await ordinaryGate();
  const finalize = vi.fn().mockResolvedValue("files");
  state.gateAttachmentComposers.set(gate.ref, { finalize, clear: vi.fn() });
  const comment = "я".repeat(3999) + "🧭";
  state.comments.value[gate.ref] = comment + "я";
  await state.decide(gate, "REQUEST_CHANGES");
  expect(finalize).not.toHaveBeenCalled();
  expect(decide).not.toHaveBeenCalled();
  expect(state.reviewValidation.value[gate.ref]).toBe(
    "decisions.commentTooLong",
  );
  expect(state.comments.value[gate.ref]).toBe(comment + "я");
  state.comments.value[gate.ref] = comment;
  await state.decide(gate, "REQUEST_CHANGES");
  expect(finalize).toHaveBeenCalledTimes(1);
  expect(decide).toHaveBeenCalledWith(gate, {
    decision: "REQUEST_CHANGES",
    comment,
    attachmentSetRef: "files",
  });
});

function mockSignIn() {
  const replace = vi.fn();
  const setItem = vi.fn();
  Object.assign(window, {
    location: {
      origin: "https://control.fixture",
      pathname: "/runs/run_one",
      search: "",
      replace,
    },
    sessionStorage: { getItem: () => null, setItem },
  });
  return { replace, setItem };
}
async function proxyUnauthorized(): Promise<OwnerGate> {
  const response = new Response(null, {
    status: 401,
    headers: { "Content-Type": "text/plain; charset=utf-8" },
  });
  Object.defineProperty(response, "url", {
    value: "https://control.fixture/api/v1/owner-gates/gate_text/resolution",
  });
  return (
    await unwrap<OwnerGate>(
      Promise.resolve({ response, error: "Unauthorized\n" }),
    )
  ).data;
}

it("при истечении входа на отправке оставляет 4000 символов в памяти до проверки того же решения, без повтора", async () => {
  const { state, gate, decide } = await graphReview();
  const { replace, setItem } = mockSignIn();
  decide.mockImplementationOnce(proxyUnauthorized);
  const draft = "📝".repeat(3999) + "\n";
  state.comments.value[gate.ref] = draft + "?";
  await state.decide(gate, "REQUEST_CHANGES");
  state.comments.value[gate.ref] = draft;
  await state.decide(gate, "REQUEST_CHANGES");
  expect(decide).toHaveBeenCalledOnce();
  expect(replace).not.toHaveBeenCalled();
  expect(setItem).not.toHaveBeenCalled();
  expect(state.comments.value[gate.ref]).toBeUndefined();
  expect(state.gateRecovery.state.value).toBe("paused");
  recovery.verifyOwnerRead.mockImplementationOnce(proxyUnauthorized);
  await state.gateRecovery.check();
  expect(state.gateRecovery.state.value).toBe("login");
  expect(replace).not.toHaveBeenCalled();
  expect(state.comments.value[gate.ref]).toBeUndefined();
  recovery.read.mockResolvedValueOnce(gate);
  recovery.verifyOwnerRead.mockImplementationOnce(
    (_signal: AbortSignal, read: () => Promise<boolean>) => read(),
  );
  await state.gateRecovery.check();
  expect(state.gateRecovery.state.value).toBe("restored");
  expect(state.comments.value[gate.ref]).toBe(draft);
  expect(decide).toHaveBeenCalledOnce();
  state.markReview(gate, true);
  await state.decide(gate, "REQUEST_CHANGES");
  expect(decide).toHaveBeenCalledTimes(2);
  expect(decide).toHaveBeenLastCalledWith(gate, {
    decision: "REQUEST_CHANGES",
    comment: draft,
  });
});

it.each([
  { version: 3 },
  { state: "APPROVED" },
  { nextActions: [] },
  { allowedDecisions: ["REJECT"] },
  { textReview: { sha256: "b".repeat(64) } },
])("не возвращает ввод при изменении согласования %o", async (change) => {
  const { state, gate, decide } = await graphReview();
  const { replace } = mockSignIn();
  state.comments.value[gate.ref] = "Согласовать после исправления";
  await expect(proxyUnauthorized()).rejects.toMatchObject({ retryable: false });
  expect(replace).not.toHaveBeenCalled();
  recovery.read.mockResolvedValueOnce({ ...gate, ...change });
  recovery.verifyOwnerRead.mockImplementationOnce(
    (_signal: AbortSignal, read: () => Promise<boolean>) => read(),
  );
  await state.gateRecovery.check();
  expect(state.gateRecovery.state.value).toBe("discarded");
  expect(state.comments.value[gate.ref]).toBeUndefined();
  expect(decide).not.toHaveBeenCalled();
});

it("при пустом редакторе оставляет штатный вход", async () => {
  await ordinaryGate();
  const { replace } = mockSignIn();
  await expect(proxyUnauthorized()).rejects.toMatchObject({ retryable: false });
  expect(replace).toHaveBeenCalledExactlyOnceWith(
    "/oauth2/sign_in?rd=%2Fruns%2Frun_one",
  );
});

it("истечение срока стирает отложенный текст и исключает запоздалое восстановление", async () => {
  const { state, gate, decide } = await ordinaryGate();
  mockSignIn();
  vi.useFakeTimers();
  try {
    state.comments.value[gate.ref] = "Сверить текст";
    await expect(proxyUnauthorized()).rejects.toMatchObject({
      retryable: false,
    });
    const deferred = createDeferred<boolean>();
    recovery.verifyOwnerRead.mockReturnValueOnce(deferred.promise);
    const check = state.gateRecovery.check();
    vi.advanceTimersByTime(60000);
    deferred.resolve(true);
    await check;
    expect(state.gateRecovery.state.value).toBe("discarded");
    expect(state.comments.value[gate.ref]).toBeUndefined();
    expect(decide).not.toHaveBeenCalled();
  } finally {
    vi.useRealTimers();
  }
});

it("отзыв BFF во время проверки очищает черновик, поздний ответ его не восстанавливает", async () => {
  const { state, gate, decide } = await ordinaryGate();
  const { replace } = mockSignIn();
  state.comments.value[gate.ref] = "Сверить текст";
  await expect(proxyUnauthorized()).rejects.toMatchObject({ retryable: false });
  const read = createDeferred<boolean>();
  recovery.verifyOwnerRead.mockReturnValueOnce(read.promise);
  const check = state.gateRecovery.check();
  const invalidate = vi.fn(resetOwnerRequests);
  setUnauthorizedHandler(invalidate);
  try {
    const response = new Response(null, {
      status: 401,
      headers: { "Content-Type": "application/problem+json" },
    });
    Object.defineProperty(response, "url", {
      value: "https://control.fixture/api/v1/session",
    });
    await expect(
      unwrap(
        Promise.resolve({
          response,
          error: { status: 401, code: "UNAUTHENTICATED" },
        }),
      ),
    ).rejects.toMatchObject({ kind: "unauthorized" });
    expect(invalidate).toHaveBeenCalledOnce();
    read.resolve(true);
    await check;
    expect(state.comments.value).toEqual({});
    expect(state.gateRecovery.state.value).toBe("discarded");
    expect(replace).not.toHaveBeenCalled();
    expect(decide).not.toHaveBeenCalled();
  } finally {
    setUnauthorizedHandler(null);
  }
});

function reworkGate(
  gate: OwnerGate,
  blockReason?: NonNullable<OwnerGate["reworkPlan"]>["blockReason"],
): OwnerGate {
  return {
    ...gate,
    title: "Вернуть работу",
    contextSummary: "Исправить документ",
    consequencesSummary: "Доработка",
    openedAt: "2026-09-26T00:00:00Z",
    allowedDecisions: blockReason
      ? ["REJECT", "CANCEL"]
      : ["APPROVE", "REJECT", "CANCEL"],
    decisionConsequences: [],
    reworkPlan: {
      schema: "kodex.workflow-upstream-rework-preview.v1",
      sourceStepKey: "review",
      sourceAttempt: 1,
      authors: [{ stepKey: "author", previousAttempt: 1, nextAttempt: 2 }],
      rechecks: [{ stepKey: "review", previousAttempt: 1, nextAttempt: 2 }],
      blockReason,
    },
  };
}

it.each([true, false])(
  "квитанция в графе переживает старый ответ той же версии, один цикл %s",
  async (batch) => {
    const { state, gate, platform, decide } = await ordinaryGate();
    const previous = reworkGate(gate);
    const repair = reworkGate(
      gate,
      "WORKFLOW_IRREVERSIBLE_EFFECT_REPAIR_REQUIRED",
    );
    platform.gates[gate.ref] = repair;
    if (!batch) await nextTick();
    platform.gates[gate.ref] = previous;
    await nextTick();
    await state.decide(previous, "APPROVE");
    expect(decide).not.toHaveBeenCalled();
    expect(state.openGateList.value[0]?.allowedDecisions).toEqual([
      "REJECT",
      "CANCEL",
    ]);
    expect(state.openGateList.value[0]?.reworkPlan?.blockReason).toBe(
      repair.reworkPlan?.blockReason,
    );
    platform.gates[gate.ref] = { ...previous, version: gate.version + 1 };
    expect(state.openGateList.value[0]?.allowedDecisions).toContain("APPROVE");
  },
);

it("401 в графе возвращает текст только с подтверждённой причиной сверки", async () => {
  const { state, gate, platform, decide } = await ordinaryGate();
  const previous = reworkGate(gate, "WORKFLOW_ATTEMPTS_EXHAUSTED");
  const repair = reworkGate(
    gate,
    "WORKFLOW_IRREVERSIBLE_EFFECT_REPAIR_REQUIRED",
  );
  platform.gates[gate.ref] = previous;
  state.comments.value[gate.ref] = "Сверить исполнение";
  mockSignIn();
  await expect(proxyUnauthorized()).rejects.toMatchObject({ retryable: false });
  recovery.read.mockResolvedValueOnce(repair);
  recovery.verifyOwnerRead.mockImplementationOnce(
    (_signal: AbortSignal, read: () => Promise<boolean>) => read(),
  );
  await state.gateRecovery.check();
  expect(state.openGateList.value[0]?.reworkPlan?.blockReason).toBe(
    repair.reworkPlan?.blockReason,
  );
  expect(state.comments.value[gate.ref]).toBe("Сверить исполнение");
  expect(decide).not.toHaveBeenCalled();
});

async function mountDecisionList(pinia: Pinia) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/decisions", component: DecisionsPage }],
  });
  await router.push("/decisions");
  const platform = usePlatformStore(pinia);
  vi.spyOn(platform, "loadAudit").mockResolvedValue();
  type PageState = {
    selected: Ref<{ gate: OwnerGate } | undefined>;
    selectedDecision: Ref<string | undefined>;
    catalog: { items: Ref<OwnerGate[]> };
  };
  let state!: PageState;
  const page = DecisionsPage as unknown as {
    setup(props: object, context: SetupContext): PageState;
  };
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup(props, context) {
        state = page.setup(props, context);
        return () => null;
      },
    }),
  );
  app.provide(ssrContextKey, { modules: new Set<string>() });
  app.use(pinia).use(router).use(applicationI18n);
  app.mount({});
  await nextTick();
  return { state, app };
}

it.each(["в решения", "на граф"])(
  "переход между поверхностями сохраняет сверку — %s",
  async (target) => {
    const first = await page("WAITING_HUMAN");
    const gate = reworkGate({ ...textReviewGate(), textReview: undefined });
    const repair = reworkGate(
      gate,
      "WORKFLOW_IRREVERSIBLE_EFFECT_REPAIR_REQUIRED",
    );
    if (target === "в решения") first.platform.gates[gate.ref] = repair;
    first.platform.gates[gate.ref] = gate;
    await nextTick();
    first.unmount();
    const list = await mountDecisionList(first.pinia);
    try {
      if (target === "в решения") {
        expect(list.state.selected.value?.gate.reworkPlan?.blockReason).toBe(
          repair.reworkPlan?.blockReason,
        );
        expect(list.state.selectedDecision.value).toBeUndefined();
        return;
      }
      list.state.catalog.items.value = [repair];
      await nextTick();
      expect(list.state.selected.value?.gate.reworkPlan?.blockReason).toBe(
        repair.reworkPlan?.blockReason,
      );
    } finally {
      list.app.unmount();
    }
    const second = await page("WAITING_HUMAN", { pinia: first.pinia });
    expect(second.state.openGateList.value[0]?.allowedDecisions).toEqual([
      "REJECT",
      "CANCEL",
    ]);
  },
);

it("поздняя карточка сверки в графе не возвращает право на отмену", async () => {
  const { state, gate, platform, decide } = await ordinaryGate();
  const repair = reworkGate(
    gate,
    "WORKFLOW_IRREVERSIBLE_EFFECT_REPAIR_REQUIRED",
  );
  platform.gates[gate.ref] = { ...repair, nextActions: [] };
  await nextTick();
  platform.gates[gate.ref] = repair;
  await nextTick();
  await state.decide(repair, "CANCEL");
  expect(decide).not.toHaveBeenCalled();
  expect(state.openGateList.value[0]?.nextActions).not.toContain(
    "RESOLVE_GATE",
  );
});
