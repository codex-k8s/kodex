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

const { loadAttachmentEligibility } = vi.hoisted(() => ({
  loadAttachmentEligibility: vi.fn(),
}));
vi.mock("@/features/new-run/attachment-eligibility", () => ({
  loadAttachmentEligibility,
}));

const disposers: Array<() => void> = [];
afterEach(() => {
  for (const dispose of disposers.splice(0)) dispose();
  vi.unstubAllGlobals();
});
async function page() {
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
    state: "SUCCEEDED",
    nextActions: ["ADD_TURN"],
  } as Run;
  platform.runs[run.ref] = run;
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
  expect(send).toHaveBeenCalledWith("session_one", {
    runRef: "run_one",
    task: "Первый текст",
    attachmentSetRef: "attachments_one",
  });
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
  expect(clear).toHaveBeenCalledOnce();
  await state.continueRun();
  expect(finalize).not.toHaveBeenCalled();
  expect(send).toHaveBeenCalledWith("session_one", {
    runRef: "run_one",
    task: "Текст после отзыва",
  });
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
