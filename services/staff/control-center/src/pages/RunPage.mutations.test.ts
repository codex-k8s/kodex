import { createPinia, setActivePinia } from "pinia";
import {
  defineComponent,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { afterEach, expect, it, vi } from "vitest";
import { createI18n } from "vue-i18n";
import { usePlatformStore } from "@/features/platform/store";
import { useRealtimeStore } from "@/features/realtime/store";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import type { OwnerGate, Run } from "@/shared/api/generated/openapi/types.gen";
import RunPage from "./RunPage.vue";

const {
  loadAssignedAgent,
  loadAttachmentEligibility,
  readLogicalChat,
  readChatRecipient,
} = vi.hoisted(() => ({
  loadAssignedAgent: vi.fn(),
  loadAttachmentEligibility: vi.fn(),
  readLogicalChat: vi.fn(),
  readChatRecipient: vi.fn(),
}));
vi.mock("@/features/agents/catalog/api", () => ({ loadAssignedAgent }));
vi.mock("@/features/new-run/attachment-eligibility", () => ({
  loadAttachmentEligibility,
}));
vi.mock("@/features/runs/logical-chat", () => ({
  readLogicalChat,
  readChatRecipient,
}));

const disposers: Array<() => void> = [];
afterEach(() => {
  for (const dispose of disposers.splice(0)) dispose();
  vi.unstubAllGlobals();
});
async function page(runState: Run["state"] = "SUCCEEDED") {
  vi.stubGlobal("window", {
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    setTimeout,
    clearTimeout,
  });
  const pinia = createPinia();
  setActivePinia(pinia);
  const platform = usePlatformStore();
  platform.bootstrap = {
    organizationRef: "org_synthetic",
    currentUser: { ref: "usr_synthetic", displayName: "Owner" },
  } as NonNullable<typeof platform.bootstrap>;
  const run = {
    ref: "run_one",
    rootRunRef: "run_one",
    projectRef: "project_one",
    sessionRef: "session_one",
    version: 1,
    target: {
      type: "AGENT",
      ref: "agent_one",
      displayName: "Agent",
      version: 1,
    },
    state: runState,
    nextActions: ["ADD_TURN"],
  } as Run;
  platform.runs[run.ref] = run;
  readLogicalChat.mockReset().mockResolvedValue({
    work: {
      rootRunRef: run.ref,
      executionRootRefs: [run.ref],
      sessions: [
        { sessionRef: run.sessionRef, runRef: run.ref, state: run.state },
      ],
    },
    executions: [],
  });
  readChatRecipient.mockReset().mockResolvedValue(run);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/runs/:runRef", component: RunPage }],
  });
  await router.push("/runs/run_one");
  const send = vi.spyOn(platform, "continueSession").mockResolvedValue(run);
  const loadRun = vi.spyOn(platform, "loadRun").mockResolvedValue();
  loadAttachmentEligibility
    .mockReset()
    .mockResolvedValue({ eligible: true, runVersion: 1 });
  vi.spyOn(platform, "loadGates").mockResolvedValue();
  vi.spyOn(platform, "loadArtifacts").mockResolvedValue();
  interface SetupState {
    turn: Ref<string>;
    busy: Ref<boolean>;
    canAttachToTurn: Ref<boolean>;
    continuationNotice: Ref<{ message: string; action: string } | undefined>;
    startAgain: Ref<{ path: object; label: string } | undefined>;
    staleEnvironmentLink: Ref<object | undefined>;
    refreshContinuationTarget(): Promise<void>;
    showContinuationSessions(): void;
    turnAttachmentComposer: Ref<
      { finalize(): Promise<string>; clear(): void } | undefined
    >;
    continueRun(): Promise<void>;
    comments: Ref<Record<string, string>>;
    gateAttachmentComposers: Map<
      string,
      { finalize(): Promise<string>; clear(): void }
    >;
    decide(gate: OwnerGate, decision: "APPROVE"): Promise<void>;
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
        missingWarn: false,
        fallbackWarn: false,
      }),
    );
  application.mount({});
  disposers.push(() => application.unmount());
  return {
    state,
    router,
    send,
    loadRun,
    platform,
    realtime,
  };
}

it("обновляет авторитетные nextActions при открытии хода работы", async () => {
  const { state, loadRun } = await page();

  state.openActivity();

  await vi.waitFor(() => expect(loadRun).toHaveBeenCalledWith("run_one"));
});

it.each([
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
    readChatRecipient.mockResolvedValueOnce({
      ...run,
      nextActions: ["OPEN"],
      sessionReadiness: { sessionRef: run.sessionRef, storageState, reason },
    });
    state.openActivity();

    await vi.waitFor(() =>
      expect(state.continuationNotice.value).toEqual({ message, action }),
    );
    if (action === "START_NEW") {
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
  const saving = state.continueRun();
  state.turn.value = "Поздний текст";
  await state.continueRun();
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

it("сохраняет исходные version/comment решения при ожидании вложений", async () => {
  const { state, platform } = await page();
  const gate = {
    ref: "gate_one",
    version: 2,
    nextActions: ["RESOLVE_GATE"],
    allowedDecisions: ["APPROVE"],
  } as OwnerGate;
  const decide = vi.spyOn(platform, "decide").mockResolvedValue(gate);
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
