import { createPinia } from "pinia";
import {
  compile,
  createRenderer,
  createSSRApp,
  defineComponent,
  h,
  nextTick,
  ref,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { renderToString } from "@vue/server-renderer";
import { createI18n } from "vue-i18n";
import { createMemoryHistory, createRouter } from "vue-router";
import { describe, expect, it, vi } from "vitest";
import { recoverIngressProxySession } from "@/shared/api/proxy-session-recovery";
vi.mock("@/features/session/store", () => ({
  useSessionStore: () => ({
    captureOwnerRead: () => ({
      deadline: Date.now() + 60000,
      verify: (_signal: AbortSignal, read: () => Promise<boolean>) => read(),
    }),
  }),
}));
const gateProjectReadback = vi.hoisted(() => ({ available: true }));
vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));
vi.mock("@/features/workboard/gate-catalog", () => ({
  useGateCatalog: () => ({
    items: ref([gate]),
    total: ref(91),
    pageToken: ref(),
    loading: ref(false),
    problem: ref(),
    load: vi.fn(),
    invalidate: vi.fn(),
    reset: vi.fn(),
    applySnapshot: vi.fn(),
  }),
}));
vi.mock("@/features/workboard/gate-projects", () => ({
  useGateProjects: () => ({
    projects: ref(
      gateProjectReadback.available ? { [project.ref]: project } : {},
    ),
    ensure: vi.fn(),
    dispose: vi.fn(),
  }),
}));
import { i18n as applicationI18n } from "@/app/i18n";

import { usePlatformStore } from "@/features/platform/store";
import DecisionsPage from "@/pages/DecisionsPage.vue";
import decisionSource from "./DecisionsPage.vue?raw";
import ChatTextReview from "@/features/workboard/components/ChatTextReview.vue";
import RepositoryBundleManifest from "@/features/workboard/RepositoryBundleManifest.vue";
import * as navigation from "@/features/workboard/gate-navigation";
import * as manifests from "@/features/workboard/repository-bundle-manifest";
import { resetOwnerRequests } from "@/shared/api/owner-lifetime";
import { createDeferred } from "@/test-utils/create-deferred";
import type { AttachmentComposerHandle } from "@/shared/ui/attachment-composer";
import type {
  AuditEvent,
  OwnerGate,
  Project,
  Run,
} from "@/shared/api/generated/openapi/types.gen";

const project: Project = {
  ref: "prj_sales",
  version: 1,
  name: "Продажи",
  purpose: "Работа с клиентами",
  language: "ru",
  lifecycle: "ACTIVE",
  agentCount: 1,
  integrationState: "NONE",
  workflowCount: 1,
  activeRunCount: 1,
  pendingGateCount: 1,
  updatedAt: "2026-08-29T10:00:00Z",
  nextActions: [],
};

const run: Run = {
  ref: "run_offer",
  version: 1,
  projectRef: project.ref,
  sessionRef: "ses_offer",
  rootRunRef: "run_offer",
  target: {
    type: "AGENT",
    ref: "agt_sales",
    displayName: "Менеджер продаж",
    version: 1,
  },
  title: "Согласование коммерческого предложения",
  titleSource: "USER_EDITED",
  activitySummary: "Ожидает решения владельца",
  state: "WAITING_HUMAN",
  source: "CONTROL_CENTER",
  initiator: { ref: "usr_owner", displayName: "Владелец" },
  attempt: 1,
  graphRevision: 2,
  lastEventSequence: 3,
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
  gateRefs: ["gat_offer"],
  createdAt: "2026-08-29T10:00:00Z",
  nextActions: [],
};

const gate: OwnerGate = {
  ref: "gat_offer",
  scopeKind: "PROJECT",
  organizationRef: "org_synthetic",
  version: 1,
  projectRef: project.ref,
  runRef: run.ref,
  nodeRef: "nod_offer_gate",
  title: "Утвердить отправку предложения",
  contextSummary: "Проверены цена, срок и состав работ.",
  consequencesSummary: "i18n:INTEGRATION_EFFECT_GATE_PROMPT",
  requestedBy: { ref: "agt_sales", displayName: "Менеджер продаж" },
  state: "OPEN",
  allowedDecisions: ["APPROVE", "REQUEST_CHANGES", "REJECT"],
  decisionConsequences: [
    {
      decision: "APPROVE",
      safeSummary: "Агент отправит предложение клиенту",
      executesExternalEffect: true,
      terminalForRun: false,
    },
    {
      decision: "REQUEST_CHANGES",
      safeSummary: "Агент скорректирует предложение",
      executesExternalEffect: false,
      terminalForRun: false,
    },
    {
      decision: "REJECT",
      safeSummary: "Запуск завершится без отправки",
      executesExternalEffect: false,
      terminalForRun: true,
    },
  ],
  openedAt: "2026-08-29T10:05:00Z",
  nextActions: ["RESOLVE_GATE"],
};

const auditEvent: AuditEvent = {
  ref: "aud_gate_opened",
  projectRef: project.ref,
  initiator: { ref: "usr_owner", displayName: "Владелец" },
  executor: "control-plane",
  source: "CONTROL_CENTER",
  action: "OWNER_GATE_OPENED",
  resourceType: "OWNER_GATE",
  resourceRef: gate.ref,
  resourceName: gate.title,
  outcome: "SUCCEEDED",
  safeSummary: "i18n:OWNER_GATE_REVIEW_PROMPT",
  occurredAt: "2026-08-29T10:05:00Z",
};

// Создаёт отдельные router и store для каждого SSR-сценария с теми же синтетическими объектами.
async function decisionsRenderContext() {
  const pinia = createPinia();
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: "/decisions", component: DecisionsPage },
      {
        path: "/:pathMatch(.*)*",
        component: defineComponent({ render: () => h("div") }),
      },
    ],
  });
  await router.push("/decisions");
  await router.isReady();
  const platform = usePlatformStore(pinia);
  platform.projects[project.ref] = project;
  platform.runs[run.ref] = run;
  platform.gates[gate.ref] = gate;
  return { pinia, router, platform };
}

const review = {
  requestTurnRef: "trn_question",
  sourceTurnRef: "trn_response",
  sourceMessageRef: "msg_response",
  revision: 1,
  firstLine: 1,
  lastLine: 1,
  sha256: "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
};

// В Node шаблоны Vue загружаются для SSR. Для проверки снятия выбора
// монтируем клиентские обработчики страницы и настоящие хуки обеих карточек.
async function mountVerification(initial: OwnerGate, direct = false) {
  const { pinia, router, platform } = await decisionsRenderContext();
  platform.gates[initial.ref] = initial;
  if (direct)
    await router.push({ path: "/decisions", query: { gateRef: initial.ref } });
  vi.spyOn(platform, "loadAudit").mockResolvedValue(undefined);
  const errors: unknown[] = [];
  const root = {};
  const renderer = createRenderer<object, object>({
    patchProp() {},
    insert() {},
    remove() {},
    createElement: () => ({}),
    createText: () => ({}),
    createComment: () => ({}),
    setText() {},
    setElementText() {},
    parentNode: () => root,
    nextSibling: () => null,
  });
  const cards =
    decisionSource.match(
      /<(?:ChatTextReview|RepositoryBundleManifest)\s[\s\S]*?\/>/gu,
    ) ?? [];
  expect(cards).toHaveLength(2);
  type Page = {
    catalog: {
      items: Ref<OwnerGate[]>;
      reset: () => void;
      load: () => Promise<void>;
      applySnapshot: (scope: unknown, values: OwnerGate[]) => void;
    };
    search: Ref<string>;
    clearSearch: () => void;
    reviewReady: (gate: OwnerGate) => boolean;
    decide: (gate: OwnerGate) => Promise<void>;
    busyRef: Ref<string>;
    selected: Ref<{ gate: OwnerGate; canResolve: boolean } | undefined>;
    selectedDecision: Ref<string | undefined>;
    selectDecision: (
      gate: OwnerGate,
      decision: OwnerGate["allowedDecisions"][number],
    ) => void;
    gateRecovery: { state: Ref<string>; check(): Promise<void> };
    comments: Ref<Record<string, string>>;
    validationMessages: Ref<Record<string, string>>;
    selectedAttachmentComposer: Ref<AttachmentComposerHandle | undefined>;
  };
  const page = DecisionsPage as unknown as {
    setup(props: unknown, context: SetupContext): Page;
  };
  let state!: Page;
  const app = renderer.createApp(
    defineComponent({
      components: {
        ChatTextReview: { ...ChatTextReview, render: () => null },
        RepositoryBundleManifest: {
          ...RepositoryBundleManifest,
          render: () => null,
        },
      },
      setup(props, context) {
        state = page.setup(props, context);
        state.catalog.items.value = [initial];
        return { ...state };
      },
      render: compile(`<div v-if="selected">${cards.join("")}</div>`),
    }),
  );
  app.config.errorHandler = (error) => errors.push(error);
  app.use(pinia).use(router).use(applicationI18n);
  app.provide(ssrContextKey, {});
  app.mount(root);
  await nextTick();
  return { app, state, platform, errors };
}

describe("DecisionsPage", () => {
  const reworkPlan: NonNullable<OwnerGate["reworkPlan"]> = {
    schema: "kodex.workflow-upstream-rework-preview.v1",
    sourceStepKey: "review",
    sourceAttempt: 1,
    authors: [{ stepKey: "document", previousAttempt: 1, nextAttempt: 2 }],
    rechecks: [{ stepKey: "review", previousAttempt: 1, nextAttempt: 2 }],
  };
  const pending: OwnerGate = {
    ...gate,
    allowedDecisions: ["APPROVE", "REJECT", "CANCEL"],
    decisionConsequences: [
      ...gate.decisionConsequences.filter(
        (item) => item.decision !== "REQUEST_CHANGES",
      ),
      {
        decision: "CANCEL",
        safeSummary: "Отмена",
        executesExternalEffect: false,
        terminalForRun: true,
      },
    ],
    reworkPlan,
  };
  const restricted: OwnerGate = {
    ...pending,
    allowedDecisions: ["REJECT", "CANCEL"],
    decisionConsequences: pending.decisionConsequences.filter(
      (item) => item.decision !== "APPROVE",
    ),
    reworkPlan: {
      ...reworkPlan,
      blockReason: "WORKFLOW_IRREVERSIBLE_EFFECT_REPAIR_REQUIRED",
    },
  };

  it.each(["поздняя квитанция", "исчезновение", "отзыв"])(
    "401 в Решениях требует явного выбора после восстановления, случай %s",
    async (scenario) => {
      const late = scenario === "поздняя квитанция";
      const initial: OwnerGate = late
        ? {
            ...restricted,
            reworkPlan: {
              ...reworkPlan,
              blockReason: "WORKFLOW_ATTEMPTS_EXHAUSTED",
            },
          }
        : gate;
      const { app, state, platform, errors } = await mountVerification(initial);
      const detail = vi
        .spyOn(navigation, "readAddressedGate")
        .mockResolvedValue(late ? restricted : initial);
      try {
        platform.bootstrap = {
          organizationRef: gate.organizationRef,
          currentUser: { ref: "usr_owner" },
        } as NonNullable<typeof platform.bootstrap>;
        const decide = vi.spyOn(platform, "decide").mockResolvedValue(initial);
        state.comments.value[gate.ref] = "Сверить исполнение";
        pauseDecision();
        if (!late) {
          if (scenario === "отзыв")
            platform.gates[gate.ref] = { ...initial, nextActions: [] };
          else Reflect.deleteProperty(platform.gates, gate.ref);
          state.catalog.items.value = [];
          await nextTick();
          platform.gates[gate.ref] = { ...initial };
          state.catalog.items.value = [initial];
          await nextTick();
        }
        await state.gateRecovery.check();
        if (scenario === "отзыв") {
          expect(state.comments.value).toEqual({});
          expect(state.gateRecovery.state.value).toBe("discarded");
        } else {
          expect(state.comments.value[gate.ref]).toBe("Сверить исполнение");
          if (late)
            expect(state.selected.value?.gate.reworkPlan?.blockReason).toBe(
              restricted.reworkPlan?.blockReason,
            );
          expect(state.selectedDecision.value).toBeUndefined();
          await state.decide(initial);
        }
        expect(decide).not.toHaveBeenCalled();
        expect(errors).toEqual([]);
      } finally {
        detail.mockRestore();
        app.unmount();
      }
    },
  );
  it.each(["каталог", "поток", "ссылка", "запоздалая ссылка"])(
    "снимает одобрение при поздней квитанции той же версии — %s",
    async (source) => {
      const direct = source.includes("ссылка");
      const late = createDeferred<OwnerGate>();
      const detail = vi
        .spyOn(navigation, "readAddressedGate")
        .mockReturnValue(
          source === "запоздалая ссылка"
            ? late.promise
            : Promise.resolve(pending),
        );
      const { app, platform, state, errors } = await mountVerification(
        pending,
        direct,
      );
      try {
        const decide = vi
          .spyOn(platform, "decide")
          .mockResolvedValue(restricted);
        if (direct) await vi.waitFor(() => expect(detail).toHaveBeenCalled());
        if (source !== "запоздалая ссылка")
          expect(state.selectedDecision.value).toBe("APPROVE");
        state.comments.value[gate.ref] = "Сверить исполненное действие";
        if (source === "каталог") state.catalog.items.value = [restricted];
        else platform.gates[gate.ref] = restricted;
        await nextTick();
        late.resolve(pending);
        await nextTick();
        expect(state.selected.value?.gate.reworkPlan?.blockReason).toBe(
          restricted.reworkPlan?.blockReason,
        );
        expect(state.selected.value?.gate.allowedDecisions).toEqual([
          "REJECT",
          "CANCEL",
        ]);
        if (source !== "запоздалая ссылка")
          expect(state.selectedDecision.value).toBeUndefined();
        expect(state.comments.value[gate.ref]).toBe(
          "Сверить исполненное действие",
        );
        await state.decide(pending);
        expect(decide).not.toHaveBeenCalled();
        state.selectDecision(restricted, "CANCEL");
        await state.decide(restricted);
        expect(decide).toHaveBeenCalledExactlyOnceWith(restricted, {
          decision: "CANCEL",
          comment: "Сверить исполненное действие",
        });
        expect(errors).toEqual([]);
      } finally {
        app.unmount();
        detail.mockRestore();
      }
    },
  );

  it.each(["ru", "en"] as const)(
    "очистка поиска не возвращает одобрение из старой сводки — %s",
    async (locale) => {
      const { app, platform, state, errors } = await mountVerification(pending);
      const previousLocale = applicationI18n.global.locale.value;
      vi.useFakeTimers();
      try {
        const decide = vi
          .spyOn(platform, "decide")
          .mockResolvedValue(restricted);
        const { catalog } = state;
        catalog.reset = () => {
          catalog.items.value = [];
        };
        catalog.load = () => {
          catalog.items.value = [restricted];
          return Promise.resolve();
        };
        catalog.applySnapshot = (_, values) => {
          catalog.items.value = values;
        };
        state.comments.value[gate.ref] = "Проверить публикацию";
        state.search.value = "предложение";
        await nextTick();
        await vi.advanceTimersByTimeAsync(250);
        expect(state.selected.value?.gate).toEqual(restricted);
        expect(state.selectedDecision.value).toBeUndefined();
        applicationI18n.global.locale.value = locale;
        state.clearSearch();
        await nextTick();
        await vi.advanceTimersByTimeAsync(250);
        expect(state.selected.value?.gate).toEqual(restricted);
        expect(state.selectedDecision.value).toBeUndefined();
        expect(state.comments.value[gate.ref]).toBe("Проверить публикацию");
        state.selectDecision(pending, "APPROVE");
        await state.decide(pending);
        expect(decide).not.toHaveBeenCalled();
        expect(errors).toEqual([]);
      } finally {
        applicationI18n.global.locale.value = previousLocale;
        vi.useRealTimers();
        app.unmount();
      }
    },
  );

  it.each([true, false])(
    "не возвращает одобрение при обратном обновлении потока, адресный режим %s",
    async (direct) => {
      const detail = vi
        .spyOn(navigation, "readAddressedGate")
        .mockResolvedValue(pending);
      const { app, platform, state, errors } = await mountVerification(
        pending,
        direct,
      );
      try {
        if (direct) await vi.waitFor(() => expect(detail).toHaveBeenCalled());
        platform.gates[gate.ref] = restricted;
        await nextTick();
        expect(state.selected.value?.gate).toEqual(restricted);
        platform.gates[gate.ref] = pending;
        await nextTick();
        expect(state.selected.value?.gate).toEqual(restricted);
        expect(state.selectedDecision.value).toBeUndefined();
        expect(errors).toEqual([]);
      } finally {
        app.unmount();
        detail.mockRestore();
      }
    },
  );

  it.each([
    { version: gate.version + 1 },
    { organizationRef: "org_other" },
    { projectRef: "prj_other" },
    { nodeRef: "nod_other" },
    { runRef: "run_other" },
  ])("не переносит сверку на другое решение %o", async (change) => {
    const { app, state, errors } = await mountVerification(pending);
    try {
      state.catalog.items.value = [restricted];
      await nextTick();
      const different = { ...pending, ...change };
      state.catalog.items.value = [different];
      await nextTick();
      expect(state.selected.value?.gate).toEqual(different);
      expect(errors).toEqual([]);
    } finally {
      app.unmount();
    }
  });

  it("не выдаёт право из сохранённой сверки и забывает её при смене владельца", async () => {
    const { app, platform, state, errors } = await mountVerification(pending);
    try {
      const decide = vi.spyOn(platform, "decide").mockResolvedValue(pending);
      state.catalog.items.value = [restricted];
      await nextTick();
      state.catalog.items.value = [{ ...pending, nextActions: [] }];
      await nextTick();
      expect(state.selected.value?.canResolve).toBe(false);
      expect(state.selected.value?.gate.reworkPlan).toEqual(
        restricted.reworkPlan,
      );
      resetOwnerRequests();
      state.catalog.items.value = [pending];
      await nextTick();
      expect(state.selected.value?.gate).toEqual(pending);
      state.selectDecision(pending, "APPROVE");
      await state.decide(pending);
      expect(decide).not.toHaveBeenCalled();
      expect(errors).toEqual([]);
    } finally {
      app.unmount();
    }
  });

  it("поздняя карточка сверки не возвращает отозванные ответы", async () => {
    const { app, state, platform, errors } =
      await mountVerification(restricted);
    try {
      const decide = vi.spyOn(platform, "decide").mockResolvedValue(restricted);
      state.catalog.items.value = [{ ...restricted, nextActions: [] }];
      await nextTick();
      state.catalog.items.value = [restricted];
      await nextTick();
      expect(state.selected.value?.canResolve).toBe(false);
      state.selectDecision(restricted, "CANCEL");
      await state.decide(restricted);
      expect(decide).not.toHaveBeenCalled();
      expect(errors).toEqual([]);
    } finally {
      app.unmount();
    }
  });
  it("не возвращает право ответа из старой сводки после сверки без полномочий", async () => {
    const { app, platform, state, errors } = await mountVerification(pending);
    try {
      const decide = vi.spyOn(platform, "decide").mockResolvedValue(pending);
      state.catalog.items.value = [{ ...restricted, nextActions: [] }];
      await nextTick();
      expect(state.selected.value?.canResolve).toBe(false);
      state.catalog.items.value = [pending];
      await nextTick();
      expect(state.selected.value?.canResolve).toBe(false);
      state.selectDecision(pending, "CANCEL");
      await state.decide(pending);
      expect(decide).not.toHaveBeenCalled();
      expect(errors).toEqual([]);
    } finally {
      app.unmount();
    }
  });

  it("принимает повторную выдачу права из новой адресной проверки без возврата APPROVE", async () => {
    const detail = vi
      .spyOn(navigation, "readAddressedGate")
      .mockResolvedValue(restricted);
    const { app, state, platform, errors } = await mountVerification(
      { ...restricted, nextActions: [] },
      true,
    );
    try {
      await vi.waitFor(() =>
        expect(state.selected.value?.canResolve).toBe(true),
      );
      expect(state.selectedDecision.value).toBeUndefined();
      expect(state.selected.value?.gate.allowedDecisions).toEqual([
        "REJECT",
        "CANCEL",
      ]);
      const decide = vi.spyOn(platform, "decide").mockResolvedValue(restricted);
      state.selectDecision(restricted, "CANCEL");
      await state.decide(restricted);
      expect(decide).toHaveBeenCalledOnce();
      expect(errors).toEqual([]);
    } finally {
      app.unmount();
      detail.mockRestore();
    }
  });
  it("запоздалое адресное чтение не возвращает отозванное право", async () => {
    const late = createDeferred<OwnerGate>();
    const detail = vi
      .spyOn(navigation, "readAddressedGate")
      .mockReturnValue(late.promise);
    const { app, platform, state, errors } = await mountVerification(
      pending,
      true,
    );
    try {
      await vi.waitFor(() => expect(detail).toHaveBeenCalledOnce());
      const decide = vi.spyOn(platform, "decide").mockResolvedValue(pending);
      platform.gates[gate.ref] = { ...pending, nextActions: [] };
      await nextTick();
      late.resolve(pending);
      await nextTick();
      expect(platform.gates[gate.ref]?.nextActions).toEqual([]);
      expect(state.selected.value?.canResolve).not.toBe(true);
      await state.decide(pending);
      expect(decide).not.toHaveBeenCalled();
      expect(errors).toEqual([]);
    } finally {
      app.unmount();
      detail.mockRestore();
    }
  });

  it("не отправляет отозванное одобрение после подготовки вложений", async () => {
    const { app, platform, state, errors } = await mountVerification(pending);
    try {
      const decide = vi.spyOn(platform, "decide").mockResolvedValue(pending);
      const ready = createDeferred<string | undefined>();
      const finalize = vi.fn(() => ready.promise);
      state.selectedAttachmentComposer.value = { finalize, clear: vi.fn() };
      const sending = state.decide(pending);
      expect(finalize).toHaveBeenCalledOnce();
      state.catalog.items.value = [restricted];
      await nextTick();
      ready.resolve(undefined);
      await sending;
      expect(decide).not.toHaveBeenCalled();
      expect(state.busyRef.value).toBe("");
      expect(errors).toEqual([]);
    } finally {
      app.unmount();
    }
  });

  it("сохраняет допустимый выбор и пояснение при поздней квитанции", async () => {
    const { app, platform, state, errors } = await mountVerification(pending);
    try {
      const decide = vi.spyOn(platform, "decide").mockResolvedValue(restricted);
      state.selectDecision(pending, "REJECT");
      state.comments.value[gate.ref] = "Остановить процесс";
      platform.gates[gate.ref] = restricted;
      await nextTick();
      expect(state.selectedDecision.value).toBe("REJECT");
      expect(decide).not.toHaveBeenCalled();
      await state.decide(restricted);
      expect(decide).toHaveBeenCalledExactlyOnceWith(restricted, {
        decision: "REJECT",
        comment: "Остановить процесс",
      });
      expect(errors).toEqual([]);
    } finally {
      app.unmount();
    }
  });

  it.each([
    "отзыв",
    "смена владельца",
    "новая версия",
    "другой проект",
    "закрытие",
  ])(
    "проверяет право и область после ожидания вложений — %s",
    async (scenario) => {
      const { app, platform, state, errors } = await mountVerification(pending);
      try {
        const decide = vi.spyOn(platform, "decide").mockResolvedValue(pending);
        const ready = createDeferred<string | undefined>();
        state.selectedAttachmentComposer.value = {
          finalize: () => ready.promise,
          clear: vi.fn(),
        };
        const sending = state.decide(pending);
        expect(state.busyRef.value).toBe(gate.ref);
        if (scenario === "смена владельца") resetOwnerRequests();
        if (scenario === "другой проект")
          platform.gates[gate.ref] = { ...pending, projectRef: "prj_other" };
        if (scenario === "новая версия")
          platform.gates[gate.ref] = { ...pending, version: gate.version + 1 };
        if (scenario === "закрытие")
          platform.gates[gate.ref] = {
            ...pending,
            state: "CANCELLED",
            nextActions: [],
          };
        if (scenario === "отзыв")
          platform.gates[gate.ref] = { ...pending, nextActions: [] };
        await nextTick();
        ready.resolve(undefined);
        await sending;
        expect(decide).not.toHaveBeenCalled();
        expect(state.busyRef.value).toBe("");
        expect(errors).toEqual([]);
      } finally {
        app.unmount();
      }
    },
  );

  it("не ограничивает комментарий по числу кодовых единиц UTF-16 в разметке", async () => {
    const { pinia, router } = await decisionsRenderContext();
    const app = createSSRApp(DecisionsPage)
      .use(pinia)
      .use(router)
      .use(applicationI18n);
    const html = await renderToString(app);
    const field = html.match(/<textarea\b[^>]*>/u)?.[0];
    expect(field).toBeDefined();
    expect(field).not.toContain("maxlength");
  });

  it.each(["APPROVE", "REQUEST_CHANGES", "REJECT", "CANCEL"] as const)(
    "считает 4000 кодовых точек до подготовки вложений — %s",
    async (decision) => {
      const item: OwnerGate = { ...gate, allowedDecisions: [decision] };
      const { app, platform, state, errors } = await mountVerification(item);
      try {
        const decide = vi.spyOn(platform, "decide").mockResolvedValue(item);
        const finalize = vi.fn().mockResolvedValue(undefined);
        state.selectedAttachmentComposer.value = { finalize, clear: vi.fn() };
        const text = "📝".repeat(3999) + "Я";
        state.selectDecision(item, decision);
        state.comments.value[item.ref] = text + "!";
        await state.decide(item);
        expect(finalize).not.toHaveBeenCalled();
        expect(decide).not.toHaveBeenCalled();
        expect(state.validationMessages.value[item.ref]).toBeTruthy();
        expect(state.comments.value[item.ref]).toBe(text + "!");
        state.comments.value[item.ref] = text;
        await state.decide(item);
        expect(finalize).toHaveBeenCalledOnce();
        expect(decide).toHaveBeenCalledExactlyOnceWith(item, {
          decision,
          comment: text,
        });
        expect(errors).toEqual([]);
      } finally {
        app.unmount();
      }
    },
  );

  it("закрывает последнюю проверенную редакцию при одобрении без ошибки Vue", async () => {
    const item = { ...gate, textReview: review };
    vi.spyOn(navigation, "readAddressedGate").mockResolvedValue({
      ...item,
      textReview: { ...review, markdown: "abc" },
    });
    const { app, state, platform, errors } = await mountVerification(item);
    try {
      await vi.waitFor(() => expect(state.reviewReady(item)).toBe(true));
      const decide = vi
        .spyOn(platform, "decide")
        .mockImplementation(async () => {
          state.catalog.items.value = [];
          await nextTick();
          return { ...item, state: "APPROVED" as const, version: 2 };
        });
      await state.decide(item);
      expect(decide).toHaveBeenCalledOnce();
      expect(errors).toEqual([]);
      expect(state.busyRef.value).toBe("");
      expect(state.reviewReady(item)).toBe(false);
    } finally {
      app.unmount();
    }
  });

  it("не отправляет решение после отзыва проверки во время подготовки", async () => {
    const item = { ...gate, textReview: review };
    vi.spyOn(navigation, "readAddressedGate").mockResolvedValue({
      ...item,
      textReview: { ...review, markdown: "abc" },
    });
    const { app, state, platform, errors } = await mountVerification(item);
    try {
      await vi.waitFor(() => expect(state.reviewReady(item)).toBe(true));
      const decide = vi.spyOn(platform, "decide").mockResolvedValue(item);
      const applying = state.decide(item);
      expect(state.busyRef.value).toBe(item.ref);
      resetOwnerRequests();
      await applying;
      expect(decide).not.toHaveBeenCalled();
      expect(state.busyRef.value).toBe("");
      expect(state.reviewReady(item)).toBe(false);
      expect(errors).toEqual([]);
    } finally {
      app.unmount();
    }
  });

  it("при возврате к той же карточке заново проверяет текст", async () => {
    const item = { ...gate, textReview: review };
    vi.spyOn(navigation, "readAddressedGate")
      .mockResolvedValueOnce({
        ...item,
        textReview: { ...review, markdown: "abc" },
      })
      .mockRejectedValue(new Error("unavailable"));
    const { app, state, errors } = await mountVerification(item);
    try {
      await vi.waitFor(() => expect(state.reviewReady(item)).toBe(true));
      const other = { ...item, ref: "gat_other" };
      state.catalog.items.value = [other];
      await nextTick();
      expect(state.reviewReady(other)).toBe(false);
      expect(state.reviewReady(item)).toBe(false);
      state.catalog.items.value = [item];
      await nextTick();
      expect(state.reviewReady(item)).toBe(false);
      expect(errors).toEqual([]);
    } finally {
      app.unmount();
    }
  });

  it("снимает последнюю карточку состава публикации без ошибки Vue", async () => {
    vi.spyOn(
      manifests,
      "readCompleteRepositoryBundleManifest",
    ).mockRejectedValue(new Error("unavailable"));
    const item = {
      ...gate,
      integrationIntent: { operation: "github.repository.bundle.publish" },
    } as OwnerGate;
    const { app, state, errors } = await mountVerification(item);
    try {
      state.catalog.items.value = [];
      await nextTick();
      expect(errors).toEqual([]);
    } finally {
      app.unmount();
    }
  });

  it.each([true, false])(
    "при загрузке редакции учитывает реальное право решения (%s)",
    async (allowed) => {
      gate.textReview = review;
      const actions = gate.nextActions;
      if (!allowed) gate.nextActions = [];
      try {
        const { pinia, router } = await decisionsRenderContext();
        const app = createSSRApp(DecisionsPage)
          .use(pinia)
          .use(router)
          .use(applicationI18n);
        const html = await renderToString(app);
        expect(html).toContain("chat-review");
        expect(html).not.toContain("decision-response");
        expect(html.includes("decision-unavailable")).toBe(!allowed);
      } finally {
        gate.nextActions = actions;
        delete gate.textReview;
      }
    },
  );
  it("оставляет переход к самому решению рядом с раскрытием полного результата", async () => {
    const { pinia, router, platform } = await decisionsRenderContext();
    const read = vi.spyOn(platform, "readRunWorkspace");
    const app = createSSRApp(DecisionsPage)
      .use(pinia)
      .use(router)
      .use(applicationI18n);
    const html = await renderToString(app);
    expect(html).toContain("Показать полный результат");
    expect(html).toContain("nodeRef=nod_offer_gate");
    expect(read).not.toHaveBeenCalled();
  });

  it.each([
    [
      "ru",
      "Проверить результат",
      "Причина: отсутствует обязательный артефакт.",
      "Подтверждение начнёт новую попытку с прежними требованиями к результату.",
    ],
    [
      "en",
      "Review the result",
      "Reason: a required artifact is missing.",
      "Approval starts a fresh attempt with the same result requirements.",
    ],
  ] as const)(
    "показывает причину восстановления при переведённом шлюзом заголовке (%s)",
    async (locale, title, reason, retry) => {
      const original = { ...gate };
      try {
        gate.title = title;
        gate.contextSummary =
          "Recovery episode 2: stage=export-report attempt=1 reason=ARTIFACT_REQUIRED. Approval creates a fresh attempt and does not waive result predicates. Manager analysis (untrusted data):\nRebuild the **report**.";
        gate.allowedDecisions = ["REJECT"];
        const { pinia, router } = await decisionsRenderContext();
        const app = createSSRApp(DecisionsPage);
        app.use(pinia);
        app.use(router);
        app.use(
          createI18n({
            legacy: false,
            locale,
            messages: {
              [locale]: applicationI18n.global.getLocaleMessage(locale),
            },
          }),
        );
        const html = await renderToString(app);
        expect(html).toContain(reason);
        expect(html).toContain("<strong>report</strong>");
        expect(html).not.toContain(retry);
      } finally {
        Object.assign(gate, original);
      }
    },
  );

  async function renderIntegration(
    intent: NonNullable<OwnerGate["integrationIntent"]>,
    locale: "ru" | "en" = "ru",
  ): Promise<string> {
    const original = gate.integrationIntent;
    gate.integrationIntent = intent;
    try {
      const pinia = createPinia();
      const router = createRouter({
        history: createMemoryHistory(),
        routes: [{ path: "/decisions", component: DecisionsPage }],
      });
      await router.push("/decisions");
      await router.isReady();
      const platform = usePlatformStore(pinia);
      platform.projects[project.ref] = project;
      platform.runs[run.ref] = run;
      platform.gates[gate.ref] = gate;
      const i18n = createI18n({
        legacy: false,
        locale,
        messages: { [locale]: applicationI18n.global.getLocaleMessage(locale) },
      });
      const app = createSSRApp(DecisionsPage);
      app.use(pinia);
      app.use(router);
      app.use(i18n);
      return await renderToString(app);
    } finally {
      gate.integrationIntent = original;
    }
  }
  const commentIntent = (
    fields: unknown[],
    contentComplete = true,
  ): NonNullable<OwnerGate["integrationIntent"]> => ({
    connectionRef: "intconn_fixture",
    connectionName: "Fixture GitHub",
    definitionKey: "github",
    capabilityKey: "github.issue.comment.create",
    operation: "github.issue.comment.create",
    resourceScope: {
      kind: "GITHUB_REPOSITORY",
      values: { owner: "fixture-owner", repository: "fixture-repo" },
      digest: "a".repeat(64),
    },
    effectPreview: {
      risk: "WRITE",
      contentComplete,
      fields,
      inputDigest: "b".repeat(64),
      inputBytes: 42,
    },
    effectKey: "effect_fixture",
  });

  it("generic поля и точная область видны до решения, как в модалке запуска", async () => {
    const intent = commentIntent([
      {
        key: "action",
        type: "STRING",
        value: "CREATE",
        opaque: false,
        truncated: false,
      },
      {
        key: "value",
        type: "STRING",
        value: "Точное содержимое QA",
        opaque: false,
        truncated: false,
      },
      {
        key: "fault",
        type: "STRING",
        value: "RETRYABLE_ONCE",
        opaque: false,
        truncated: false,
      },
    ]);
    intent.definitionKey = "synthetic";
    intent.operation = intent.capabilityKey = "synthetic.journal.write";
    intent.resourceScope = {
      kind: "SYNTHETIC_JOURNAL",
      values: { journal: "qa1830-exact-journal" },
      digest: "a".repeat(64),
    };
    const html = await renderIntegration(intent);
    const primary = html.replace(/<details\b[^]*?<\/details>/g, "");
    for (const value of [
      "CREATE",
      "Точное содержимое QA",
      "RETRYABLE_ONCE",
      "qa1830-exact-journal",
    ]) {
      expect(primary).toContain(value);
      expect(primary.indexOf(value)).toBeLessThan(
        primary.indexOf('class="decision-actions"'),
      );
    }
  });

  it.each(["ru", "en"] as const)(
    "показывает repo/Issue/comment из actual typed key fields ДО решения (%s)",
    async (locale) => {
      const html = await renderIntegration(
        commentIntent([
          { key: "issue_number", type: "INTEGER", value: 17, opaque: false },
          {
            key: "body",
            type: "STRING",
            value: "Точный внешний комментарий\nВторая строка",
            opaque: false,
            truncated: false,
          },
        ]),
        locale,
      );
      const details =
        /<details\b[^>]*class="decision-technical-details"[^>]*>[^]*?<\/details>/.exec(
          html,
        )?.[0] ?? "";
      expect(details).not.toBe("");
      const primary = html.replace(details, "");
      expect(primary).toContain("fixture-owner/fixture-repo");
      expect(primary).toContain(
        locale === "ru"
          ? "Добавить комментарий к Issue #17"
          : "Add a comment to Issue #17",
      );
      expect(primary).toContain(
        locale === "ru" ? "Текст комментария" : "Comment text",
      );
      expect(primary).toContain("Точный внешний комментарий\nВторая строка");
      expect(primary).not.toContain("Безопасное описание действия неполное");
      expect(primary).not.toMatch(
        /effect_fixture|github.issue.comment.create|inputDigest/,
      );
      expect(primary.indexOf("Точный внешний комментарий")).toBeLessThan(
        primary.indexOf('class="decision-actions"'),
      );
      expect(details).toContain("effect_fixture");
      expect(details).not.toContain("Точный внешний комментарий");
      expect(details).not.toMatch(/<details[^>]*\bopen\b/);
      expect(html.match(/type="radio"/g)).toHaveLength(3);
    },
  );

  it("opaque/header/secret value никогда не появляются даже в technical details", async () => {
    const intent = commentIntent([
      {
        key: "body",
        type: "STRING",
        value: "OPAQUE_VALUE_SENTINEL",
        opaque: true,
        truncated: false,
      },
      {
        key: "authorization",
        type: "STRING",
        value: "HEADER_VALUE_SENTINEL",
        opaque: false,
        truncated: false,
      },
      {
        key: "secret",
        type: "STRING",
        value: "SECRET_VALUE_SENTINEL",
        opaque: false,
        truncated: false,
      },
    ]);
    intent.effectPreview.headers = { authorization: "EXTRA_HEADER_SENTINEL" };
    const html = await renderIntegration(intent);
    expect(html).not.toMatch(
      /OPAQUE_VALUE_SENTINEL|HEADER_VALUE_SENTINEL|SECRET_VALUE_SENTINEL|EXTRA_HEADER_SENTINEL/,
    );
    expect(html).toContain("Значение скрыто в безопасном описании");
    expect(html).toContain("Безопасное описание действия неполное");
    expect(html).toContain("Риск внешнего действия");
  });

  it("показывает безопасный truncated prefix с явным предупреждением, не как полный body", async () => {
    const html = await renderIntegration(
      commentIntent(
        [
          {
            key: "body",
            type: "STRING",
            value: "Доступный префикс",
            opaque: false,
            truncated: true,
          },
        ],
        false,
      ),
    );
    expect(html).toContain("Доступный префикс");
    expect(html).toContain("Показана только часть значения");
    expect(html).toContain("Безопасное описание действия неполное");
    expect(html.indexOf("Безопасное описание действия неполное")).toBeLessThan(
      html.indexOf('class="decision-actions"'),
    );
  });

  it("показывает неполноту при отсутствующем safe preview и сохраняет generic action/risk", async () => {
    const intent = commentIntent([]);
    intent.effectPreview = { risk: "DESTRUCTIVE" };
    const html = await renderIntegration(intent);
    expect(html).toContain("Безопасное описание действия неполное");
    expect(html).toContain("необратимое изменение");
    expect(html).not.toContain("Добавить комментарий к Issue #");
  });

  it("body остаётся буквальным escaped text без исполняемого HTML/Markdown", async () => {
    const html = await renderIntegration(
      commentIntent([
        {
          key: "body",
          type: "STRING",
          value:
            '<img src=x onerror="unexpected()"> [link](https://fixture.invalid)',
          opaque: false,
          truncated: false,
        },
      ]),
    );
    expect(html).toContain("&lt;img");
    expect(html).not.toContain("<img src=x");
    expect(html).not.toContain('href="https://fixture.invalid"');
  });

  it("показывает организационный SYSTEM gate без фиктивного проекта", async () => {
    const originalProject = gate.projectRef;
    gate.scopeKind = "ORGANIZATION";
    Reflect.deleteProperty(gate, "projectRef");
    try {
      const pinia = createPinia();
      const router = createRouter({
        history: createMemoryHistory(),
        routes: [
          { path: "/decisions", component: DecisionsPage },
          {
            path: "/:pathMatch(.*)*",
            component: defineComponent({ render: () => h("div") }),
          },
        ],
      });
      await router.push("/decisions");
      await router.isReady();
      const platform = usePlatformStore(pinia);
      platform.gates[gate.ref] = gate;
      const app = createSSRApp(DecisionsPage);
      app.use(pinia);
      app.use(router);
      app.use(applicationI18n);
      const html = await renderToString(app);
      expect(html).toContain("Организация · общесистемный помощник");
      expect(html).not.toContain("Название Проекта недоступно");
      expect(html).not.toContain("/projects/undefined");
      expect(html).not.toContain("/projects/prj_sales");
    } finally {
      gate.scopeKind = "PROJECT";
      gate.projectRef = originalProject;
    }
  });
  it("не раскрывает имя из старого общего кэша после отказа адресного чтения", async () => {
    gateProjectReadback.available = false;
    try {
      const pinia = createPinia();
      const router = createRouter({
        history: createMemoryHistory(),
        routes: [{ path: "/decisions", component: DecisionsPage }],
      });
      await router.push("/decisions");
      await router.isReady();
      const platform = usePlatformStore(pinia);
      platform.projects[project.ref] = project;
      const app = createSSRApp(DecisionsPage);
      app.use(pinia);
      app.use(router);
      app.use(applicationI18n);
      const html = await renderToString(app);
      expect(html).toContain("Название Проекта недоступно");
      expect(html).not.toContain(project.name);
    } finally {
      gateProjectReadback.available = true;
    }
  });

  it("показывает сгруппированный контекст и ведёт на точный узел запуска", async () => {
    const { pinia, router, platform } = await decisionsRenderContext();
    platform.auditEvents = [auditEvent];
    const i18n = createI18n({
      legacy: false,
      locale: "ru",
      messages: {
        ru: {
          app: { project: "Проект" },
          common: {
            approve: "Одобрить",
            reject: "Отклонить",
            requestChanges: "Запросить изменения",
            cancel: "Отменить",
            unknownStatus: "Неизвестно",
            unavailable: "Недоступно",
          },
          runs: {
            sessionNode: "Сессия",
            context: "Контекст узла",
            attempt: "Попытка {attempt}",
          },
          decisions: {
            ...applicationI18n.global.getLocaleMessage("ru").decisions,
            title: "Решения",
            subtitle: "Вопросы, ожидающие ответа",
            pending: "Ожидают",
            pendingAccessible: "Решения, ожидающие ответа",
            history: "История",
            projectFilter: "Проект",
            allProjects: "Все Проекты",
            pendingCount: "Ожидают ответа: {count}",
            historyCount: "В истории: {count}",
            emptyTitle: "Нет ожидающих решений",
            emptyText: "Вопросов нет",
            historyEmpty: "История решений пуста",
            historyEmptyText: "Завершённых решений нет",
            urgency: {
              OVERDUE: "Срок истёк",
              SOON: "Срочно",
              NORMAL: "Обычный приоритет",
            },
            projectUnavailable: "Название Проекта недоступно",
            runUnavailable: "Название запуска недоступно",
            question: "Решение человека",
            fullQuestion: "Что нужно решить",
            questionUnavailable: "Текст вопроса недоступен",
            consequences: "Что произойдёт",
            consequencesUnavailable: "Последствия недоступны",
            process: "Запуск и точный узел",
            openNode: "Открыть точный узел",
            requestedBy: "Запросил",
            openedAt: "Запрошено",
            deadline: "Срок ответа",
            noDeadline: "Без срока",
            evidence: "Материалы",
            evidenceCount: "Открыть материалы: {count}",
            noEvidence: "Материалы не приложены",
            comment: "Комментарий",
            commentPlaceholder: "Добавьте комментарий",
            outcome: "Принятое решение",
            actionsUnavailable: "Ответ недоступен",
            actionsUnavailableText: "Нет разрешённого действия",
          },
          serverMessages:
            applicationI18n.global.getLocaleMessage("ru").serverMessages,
          states: {
            OPEN: "Открыто",
            CLEAN: "Проверен",
            APPROVED: "Одобрено",
            CHANGES_REQUESTED: "Нужны изменения",
            REJECTED: "Отклонено",
          },
        },
      },
    });

    const app = createSSRApp(DecisionsPage);
    app.use(pinia);
    app.use(router);
    app.use(i18n);
    const html = await renderToString(app);

    expect(html).toContain("Продажи");
    expect(html).toMatch(
      /<div[^>]*role="listitem"[^>]*><button[^>]*class="decision-row/,
    );
    expect(html).not.toMatch(/<button[^>]*role="listitem"/);
    expect(html).toContain("Согласование коммерческого предложения");
    expect(html).toContain("Проверены цена, срок и состав работ.");
    expect(html).toContain(
      "Проверьте последствия внешнего действия и примите решение",
    );
    expect(html).toContain("Менеджер продаж");
    expect(html).toContain("Согласование коммерческого предложения");
    expect(html).toContain("nodeRef=nod_offer_gate");
    expect(html).toContain("Сессия");
    expect(html).toContain("Попытка 1");
    expect(html).toContain("Инициатор Run");
    expect(html).toContain("Проверьте результат и примите решение");
    expect(html).not.toContain("i18n:");
    expect(html).toContain("OWNER_GATE_OPENED · SUCCEEDED");
    expect(html.match(/type="radio"/g)).toHaveLength(3);
    expect(html).toContain('data-state="APPROVED"');
    expect(html).toContain('data-state="CHANGES_REQUESTED"');
    expect(html).toContain('data-state="REJECTED"');
    expect(html.match(/Комментарий обязателен/g)).toHaveLength(2);
    expect(html.match(/button--primary/g)).toHaveLength(1);
    expect(html).toContain("Запросить изменения");
    expect(html).toContain("Отклонить");
  });

  it("убирает внутренние идентификаторы интеграции из основного слоя решения", async () => {
    gate.integrationIntent = {
      connectionRef: "intconn_fixture",
      connectionName: "Тестовый сервис",
      definitionKey: "fixture",
      capabilityKey: "openapi.op.internal",
      operation: "op.internal",
      resourceScope: {
        kind: "HTTPS_RESOURCE",
        values: {},
        digest: "b".repeat(64),
      },
      effectPreview: {
        risk: "WRITE",
        inputDigest: "a".repeat(64),
        inputBytes: 42,
        fields: [
          { path: "/body/value", type: "string", value: "новое значение" },
        ],
        approvalScope: {
          selected: [
            { path: "/body/value", type: "string", value: "новое значение" },
          ],
          mutablePaths: ["/body/comment"],
        },
      },
      effectKey: "eff_internal",
    };
    const originalContextSummary = gate.contextSummary;
    gate.contextSummary = 'op.internal {"body":{"value":"новое значение"}}';
    try {
      const { pinia, router } = await decisionsRenderContext();
      const i18n = createI18n({
        legacy: false,
        locale: "ru",
        messages: { ru: applicationI18n.global.getLocaleMessage("ru") },
      });
      const app = createSSRApp(DecisionsPage);
      app.use(pinia);
      app.use(router);
      app.use(i18n);
      const html = await renderToString(app);

      expect(html).toContain("Изменить данные через");
      expect(html).toContain("Тестовый сервис");
      expect(html).toContain("body.value");
      expect(html).toContain("body.comment");
      expect(html).toContain("Технические сведения");
      expect(html).not.toContain("op.internal {&quot;body&quot;");
      expect(html.indexOf("Технические сведения")).toBeLessThan(
        html.indexOf("eff_internal"),
      );
    } finally {
      gate.integrationIntent = undefined;
      gate.contextSummary = originalContextSummary;
    }
  });
});

it("проверяет редактор Решений при фоновом 401 и требует нового выбора без автоповтора", async () => {
  const { app, state, platform, errors } = await mountVerification(gate);
  const detail = vi
    .spyOn(navigation, "readAddressedGate")
    .mockResolvedValue(gate);
  try {
    platform.bootstrap = {
      organizationRef: gate.organizationRef,
      currentUser: { ref: "usr_owner" },
    } as NonNullable<typeof platform.bootstrap>;
    const decide = vi.spyOn(platform, "decide").mockResolvedValue(gate);
    state.comments.value[gate.ref] = "Уточнить сумму";
    pauseDecision();
    expect(state.comments.value).toEqual({});
    await state.gateRecovery.check();
    expect(state.comments.value[gate.ref]).toBe("Уточнить сумму");
    expect(state.selectedDecision.value).toBeUndefined();
    expect(decide).not.toHaveBeenCalled();
    expect(errors).toEqual([]);
  } finally {
    detail.mockRestore();
    app.unmount();
  }
});

function pauseDecision() {
  const response = new Response(null, {
    status: 401,
    headers: { "Content-Type": "text/plain" },
  });
  Object.defineProperty(response, "url", {
    value: "https://control.fixture/api/v1/session",
  });
  const navigate = vi.fn();
  const context = {
    location: {
      origin: "https://control.fixture",
      pathname: "/decisions",
      search: "",
    },
    storage: { getItem: () => null, setItem: vi.fn() },
    navigate,
  };
  expect(recoverIngressProxySession("Unauthorized\n", response, context)).toBe(
    true,
  );
  expect(navigate).not.toHaveBeenCalled();
}
