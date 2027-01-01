import { createPinia } from "pinia";
import { renderToString } from "@vue/server-renderer";
import { createSSRApp, type Component, type Ref, type SetupContext } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { createI18n } from "vue-i18n";
import { afterEach, expect, it, vi } from "vitest";
import { i18n as applicationI18n } from "@/app/i18n";
import { usePlatformStore } from "@/features/platform/store";
import type { OwnerGate, Run } from "@/shared/api/generated/openapi/types.gen";
import RunPage from "./RunPage.vue";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

afterEach(() => vi.unstubAllGlobals());

// Открываем только локальное состояние модалки, оставляя настоящий setup и
// template страницы: проверка не заменяет production-разметку тестовым HTML.
async function renderGate(
  intent?: OwnerGate["integrationIntent"],
  contextSummary = "Обычный вопрос",
  textReview?: OwnerGate["textReview"],
  chat = false,
  options: {
    decisions?: OwnerGate["allowedDecisions"];
    readOnly?: boolean;
    locale?: "ru" | "en";
    cancelSummary?: string;
    validation?: string;
    statistics?: boolean;
  } = {},
): Promise<string> {
  vi.stubGlobal("window", {
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    setTimeout,
    clearTimeout,
  });
  const pinia = createPinia();
  const platform = usePlatformStore(pinia);
  platform.bootstrap = {
    organizationRef: "org_synthetic",
    currentUser: { ref: "usr_owner" },
  } as NonNullable<typeof platform.bootstrap>;
  const run: Run = {
    ref: "run_preview",
    rootRunRef: "run_preview",
    sessionRef: "ses_preview",
    projectRef: "prj_preview",
    version: 1,
    title: "Техническая проверка",
    titleSource: "USER_EDITED",
    source: "CONTROL_CENTER",
    target: {
      type: "AGENT",
      ref: "agt_preview",
      displayName: "QA",
      version: 1,
    },
    state: "WAITING_HUMAN",
    activitySummary: "Ожидает решения",
    initiator: { ref: "usr_owner", displayName: "Владелец" },
    attempt: 1,
    graphRevision: 1,
    lastEventSequence: 0,
    artifactRefs: [],
    gateRefs: ["gat_preview"],
    nextActions: [],
    createdAt: "2026-10-25T00:00:00Z",
    usage: {
      totalTokens: options.statistics ? 731 : 0,
      inputTokens: options.statistics ? 731 : 0,
      outputTokens: 0,
      cachedInputTokens: 0,
      cacheWriteInputTokens: 0,
      reasoningOutputTokens: 0,
      modelContextWindow: 0,
    },
  };
  platform.runs[run.ref] = run;
  platform.graphs[run.ref] = {
    runRef: run.ref,
    revision: 1,
    sequence: 1,
    edges: [],
    nodes: [
      {
        ref: "nod_preview",
        runRef: run.ref,
        type: "HUMAN_GATE",
        state: "WAITING",
        displayName: "Решение",
        role: "Решение владельца",
        attempt: 1,
        artifactRefs: [],
        childRunRefs: [],
        nextActions: [],
        createdAt: run.createdAt,
      },
    ],
  };
  platform.gates.gat_preview = {
    ref: "gat_preview",
    scopeKind: "PROJECT",
    organizationRef: "org_synthetic",
    projectRef: run.projectRef,
    version: 1,
    runRef: run.ref,
    nodeRef: "nod_preview",
    title: "Проверить действие",
    contextSummary,
    consequencesSummary: "Будет выполнено согласованное действие",
    requestedBy: { ref: "agt_preview", displayName: "QA" },
    state: "OPEN",
    allowedDecisions: options.decisions ?? ["APPROVE", "REJECT"],
    decisionConsequences: [
      {
        decision: "CANCEL",
        safeSummary:
          options.cancelSummary ?? "i18n:GATE_CONSEQUENCE_CANCEL_RUN",
        executesExternalEffect: false,
        terminalForRun: !options.cancelSummary,
      },
    ],
    openedAt: "2026-10-25T00:00:00Z",
    nextActions: options.readOnly ? [] : ["RESOLVE_GATE"],
    integrationIntent: intent,
    textReview,
  };
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: "/runs/:runRef", component: RunPage },
      { path: "/projects/:projectRef/runs/:runRef", component: RunPage },
      { path: "/decisions", component: RunPage },
    ],
  });
  await router.push(`/runs/${run.ref}${chat ? "?chat=1" : ""}`);
  type Page = Component & {
    setup(props: unknown, context: SetupContext): Record<string, unknown>;
  };
  const original = RunPage as Page;
  const opened = {
    ...RunPage,
    setup(props: unknown, context: SetupContext) {
      const state = original.setup(props, context);
      if (options.statistics) {
        (state.statisticsOpen as Ref<boolean>).value = true;
      }
      if (chat) {
        (state.logicalChat as Ref<unknown>).value = {
          work: {
            rootRunRef: run.ref,
            latestRunRef: run.ref,
            executionRootRefs: [run.ref],
            target: run.target,
            projectRef: run.projectRef,
            state: run.state,
            sessions: [],
          },
          executions: [{ run, graph: platform.graphs[run.ref], events: [] }],
        };
        return state;
      }
      if (options.statistics) return state;
      (state.gateDialogOpen as Ref<boolean>).value = true;
      const gate = platform.gates.gat_preview;
      if (options.validation) {
        (
          state.reviewValidation as Ref<Record<string, string>>
        ).value.gat_preview = options.validation;
      }
      if (gate?.textReview) {
        const markReview = state.markReview as (
          gate: OwnerGate,
          verified: boolean,
        ) => void;
        markReview(gate, true);
      }
      return state;
    },
  };
  const app = createSSRApp(opened)
    .use(pinia)
    .use(router)
    .use(
      createI18n({
        legacy: false,
        locale: options.locale ?? "ru",
        messages: {
          ru: applicationI18n.global.getLocaleMessage("ru"),
          en: applicationI18n.global.getLocaleMessage("en"),
        },
      }),
    );
  return renderToString(app);
}

it.each([
  ["ru", "Статистика токенов", "Полнота расхода неизвестна"],
  ["en", "Token statistics", "Usage completeness is unknown"],
] as const)(
  "открывает статистику отдельно от ожидающего решения (%s)",
  async (locale, title, quality) => {
    const html = await renderGate(undefined, undefined, undefined, false, {
      locale,
      statistics: true,
    });
    const button = html.match(
      /<button[^>]*run-workspace-statistics[^>]*>/,
    )?.[0];
    expect(button).toContain(`aria-label="${title}"`);
    expect(button).toContain('aria-haspopup="dialog"');
    expect(button).toContain('aria-expanded="true"');
    expect(html).toMatch(/class="run-toolbar-count"[^>]*>1<\/span>/);
    expect(html.match(/role="dialog"/g)).toHaveLength(1);
    const dialog = html.split('role="dialog"')[1];
    expect(dialog).toContain(`>${title}</h2>`);
    expect(dialog).toContain(quality);
    expect(dialog).toContain(">731</dd>");
    expect(html).not.toContain('class="gate-dialog"');
  },
);

it("не переносит статистику графа в полноэкранный чат", async () => {
  const html = await renderGate(undefined, undefined, undefined, true, {
    statistics: true,
  });
  expect(html).not.toContain("run-workspace-statistics");
  expect(html).not.toContain("Статистика токенов");
});

it("ведёт из чата к конкретной открытой редакции в Решениях", async () => {
  const html = await renderGate(
    undefined,
    "Согласование текста",
    {
      requestTurnRef: "turn_preview",
      sourceTurnRef: "turn_source",
      sourceMessageRef: "message_source",
      revision: 1,
      firstLine: 1,
      lastLine: 2,
      sha256: "a".repeat(64),
    },
    true,
  );
  expect(html).toContain("Ждёт решения");
  expect(
    html.includes(
      'href="/decisions?gateRef=gat_preview&amp;projectRef=prj_preview"',
    ),
  ).toBe(true);
  expect(html).toContain("Открыть текст для согласования");
  expect(html).not.toContain("gate-dialog");
});

it("до согласования показывает точные поля и journal в настоящей модалке запуска", async () => {
  const html = await renderGate({
    connectionRef: "int_preview",
    connectionName: "Техническая QA оснастка",
    definitionKey: "synthetic",
    capabilityKey: "synthetic.journal.write",
    operation: "synthetic.journal.write",
    effectKey: "effect_preview",
    resourceScope: {
      kind: "SYNTHETIC_JOURNAL",
      values: { journal: "qa1830-exact-journal" },
      digest: "a".repeat(64),
    },
    effectPreview: {
      risk: "WRITE",
      approvalPolicy: "HUMAN_EACH_EFFECT",
      contentComplete: true,
      fields: [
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
      ],
    },
  });
  expect(html).toContain('role="dialog"');
  expect(html).not.toContain("Показать полный результат");
  for (const value of [
    "CREATE",
    "Точное содержимое QA",
    "RETRYABLE_ONCE",
    "qa1830-exact-journal",
  ])
    expect(html).toContain(value);
  const primary = html.replace(/<details\b[^]*?<\/details>/g, "");
  expect(primary).toContain("qa1830-exact-journal");
  expect(primary.indexOf("Точное содержимое QA")).toBeLessThan(
    primary.indexOf('class="gate-actions"'),
  );
});

it("обычный Gate сохраняет исходный вопрос без integration preview", async () => {
  const html = await renderGate();
  expect(html).toContain("Обычный вопрос");
  expect(html).not.toContain("decision-integration-intent");
  expect(html).not.toMatch(/<textarea[^>]*maxlength=/);
});

it("не ограничивает поле проверенной редакции из графа длиной в кодовых единицах UTF-16", async () => {
  const html = await renderGate(undefined, "Согласование текста", {
    requestTurnRef: "turn_preview",
    sourceTurnRef: "turn_source",
    sourceMessageRef: "message_source",
    revision: 1,
    firstLine: 1,
    lastLine: 2,
    sha256: "a".repeat(64),
  });
  const response = html.match(
    /class="gate-response"[^>]*>.*?(<textarea[^>]*>)/s,
  )?.[1];
  expect(response).toBeDefined();
  expect(response).not.toContain("maxlength");
});

it("предлагает раскрыть обрезанный результат также в окне решения на графе запуска", async () => {
  const html = await renderGate(undefined, "я".repeat(999) + "…");
  expect(html).toContain(
    "Предпросмотр до 1 000 символов. Текст может быть сокращён.",
  );
  expect(html).toContain("Показать полный результат");
});

it("объясняет решение о доработке, сохраняет имена и отделяет слова координатора", async () => {
  const html = await renderGate(
    undefined,
    "- `step-1` · `Сводка` · `Инженер`\n- `step-2` · `Проверка` · `Аналитик`\n\n" +
      "Recovery episode 1: stage=step-2 attempt=1 reason=CHANGES_REQUIRED. Approval creates a fresh attempt and does not waive result predicates. Manager analysis (untrusted data):\nТребуется **пояснение**.",
  );
  expect(html).toContain("по итогам проверки нужны изменения");
  expect(html).toContain("Подтверждение начнёт новую попытку");
  expect(html).toContain("Инженер");
  expect(html).toContain("Аналитик");
  expect(html).toContain("Разбор менеджера");
  expect(html).toContain("<strong>пояснение</strong>");
  expect(html).not.toContain("Recovery episode");
  expect(html).not.toContain("CHANGES_REQUIRED");
});

it.each([
  ["ru", "Отменить согласование", "Отменить запуск."],
  ["en", "Cancel approval request", "Cancel the run."],
] as const)(
  "показывает разрешённую отмену и её последствия на языке %s",
  async (locale, label, consequence) => {
    const html = await renderGate(undefined, undefined, undefined, false, {
      decisions: ["REJECT", "CANCEL"],
      locale,
    });
    const actions = html.split('class="gate-actions"')[1] ?? "";
    expect(actions).toContain(label);
    expect(actions).toContain(consequence);
    expect(actions.match(/<button\b/g)).toHaveLength(2);
    const target = actions.match(/aria-describedby="([^"]+)"/)?.[1];
    if (!target) throw new Error("Missing cancellation description");
    expect(actions).toContain('id="' + target + '"');
  },
);

it("отличает отмену внешнего действия от завершения запуска и учитывает право", async () => {
  const options = {
    decisions: [
      "APPROVE",
      "REQUEST_CHANGES",
      "REJECT",
      "CANCEL",
    ] as OwnerGate["allowedDecisions"],
    cancelSummary: "i18n:GATE_CONSEQUENCE_CANCEL_EFFECT",
  };
  const full = await renderGate(
    undefined,
    undefined,
    undefined,
    false,
    options,
  );
  const actions = full.split('class="gate-actions"')[1] ?? "";
  expect(actions.match(/<button\b/g)).toHaveLength(4);
  expect(actions).toContain(
    "Отменить только внешнее действие. Запуск не завершается.",
  );
  expect(await renderGate()).not.toContain("Отменить согласование");
  expect(
    await renderGate(undefined, undefined, undefined, false, {
      ...options,
      readOnly: true,
    }),
  ).not.toContain("Отменить согласование");
});

it("связывает причину отказа с полем комментария в текущем диалоге", async () => {
  const html = await renderGate(undefined, undefined, undefined, false, {
    decisions: ["REQUEST_CHANGES"],
    validation: "decisions.changesRequired",
  });
  const textarea = html.match(/<textarea[^>]*aria-invalid="true"[^>]*>/)?.[0];
  const target = textarea?.match(/aria-describedby="([^"]+)"/)?.[1];
  if (!target) throw new Error("Missing comment validation target");
  expect(html).toContain('id="' + target + '"');
  expect(html).toContain('role="alert"');
  expect(html).toContain("Опишите необходимые изменения.");
});
