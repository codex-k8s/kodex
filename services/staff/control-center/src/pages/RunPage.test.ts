import { problemMessages } from "@/app/i18n/problem-messages";
import { createPinia } from "pinia";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import { createSSRApp } from "vue";
import { createI18n } from "vue-i18n";
import { createMemoryHistory, createRouter } from "vue-router";
import { renderToString } from "@vue/server-renderer";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";

import { usePlatformStore } from "@/features/platform/store";
import { useRealtimeStore } from "@/features/realtime/store";
import RunPage from "@/pages/RunPage.vue";
import type { Run } from "@/shared/api/generated/openapi/types.gen";
import { asProblem } from "@/shared/api/problem";
import { serverTokenTranslations } from "@/shared/ui/server-message-catalog";
import {
  runActivityFixture,
  runActivityNodeFixture,
} from "@/test-utils/run-activity-fixture";

beforeAll(() => {
  vi.stubGlobal("window", {
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    clearTimeout,
    setTimeout,
  });
});

afterAll(() => vi.unstubAllGlobals());

it.each([
  "RUNTIME_IMAGE_PREPARATION_IMAGE_REJECTED",
  "RUNTIME_RECIPE_REFRESH_FAILED",
  "RUNTIME_PREPARING_IMAGES",
  "RUNTIME_SAVING_WORKSPACE",
  "RUNTIME_RESTORING_WORKSPACE",
  "RUNTIME_WAITING_CAPACITY",
] as const)("показывает %s в чате до загрузки истории", async (code) => {
  const pinia = createPinia();
  const run = runActivityFixture({
    activitySummary: "",
    lastEventSequence: 3,
  });
  const platform = usePlatformStore(pinia);
  const queueReasons = {
    RUNTIME_PREPARING_IMAGES: "PREPARING_IMAGES",
    RUNTIME_SAVING_WORKSPACE: "SAVING_WORKSPACE",
    RUNTIME_RESTORING_WORKSPACE: "RESTORING_WORKSPACE",
    RUNTIME_WAITING_CAPACITY: "WAITING_RESOURCES",
  } as const;
  platform.runs[run.ref] = Object.hasOwn(queueReasons, code)
    ? {
        ...run,
        state: "QUEUED",
        queueReason: queueReasons[code as keyof typeof queueReasons],
      }
    : { ...run, state: "FAILED", safeErrorCode: code };
  platform.graphs[run.ref] = {
    runRef: run.ref,
    revision: run.graphRevision,
    sequence: run.lastEventSequence,
    nodes: [],
    edges: [],
  };
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/runs/:runRef", component: RunPage }],
  });
  await router.push(`/runs/${run.ref}?chat=1`);
  const app = createSSRApp(RunPage);
  app
    .use(pinia)
    .use(router)
    .use(
      createI18n({
        legacy: false,
        locale: "ru",
        messages: { ru: messages() },
      }),
    );
  const html = await renderToString(app);
  const text = serverTokenTranslations[code][0];
  expect(html.split(text)).toHaveLength(2);
  expect(html.slice(html.indexOf("run-activity-drawer__body"))).toContain(text);
});

it("убирает обещание автоматического старта из графа после ошибки сборки", async () => {
  const pinia = createPinia();
  const platform = usePlatformStore(pinia);
  const run = runActivityFixture({ activitySummary: "", lastEventSequence: 3 });
  const node = runActivityNodeFixture(run.ref);
  const failure = {
    state: "FAILED",
    safeErrorCode: "RUNTIME_RECIPE_REFRESH_FAILED",
  } as const;
  const waiting = "i18n:RUNTIME_PREPARING_IMAGES";
  platform.runs[run.ref] = { ...run, ...failure, currentActivity: waiting };
  platform.graphs[run.ref] = {
    runRef: run.ref,
    revision: run.graphRevision,
    sequence: run.lastEventSequence,
    nodes: [{ ...node, ...failure, progressSummary: waiting }],
    edges: [],
  };
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/runs/:runRef", component: RunPage }],
  });
  await router.push(`/runs/${run.ref}?nodeRef=${node.ref}`);
  const app = createSSRApp(RunPage);
  app
    .use(pinia)
    .use(router)
    .use(
      createI18n({ legacy: false, locale: "ru", messages: { ru: messages() } }),
    );
  const html = await renderToString(app);
  expect(html).toContain(
    serverTokenTranslations.RUNTIME_RECIPE_REFRESH_FAILED[0],
  );
  expect(html).not.toContain(
    serverTokenTranslations.RUNTIME_PREPARING_IMAGES[0],
  );
});

it.each(["missing", "successful", "failed"] as const)(
  "отличает итог координатора от заключений поручений, повтор %s",
  async (retry) => {
    const pinia = createPinia();
    const platform = usePlatformStore(pinia);
    const run = runActivityFixture({
      activitySummary: "",
      lastEventSequence: 6,
    });
    platform.runs[run.ref] = { ...run, state: "SUCCEEDED" };
    const parent = {
      ...runActivityNodeFixture(run.ref),
      state: "SUCCEEDED" as const,
    };
    const child = {
      ...parent,
      parentNodeRef: parent.ref,
      ref: "nod_failed",
      state: "FAILED" as const,
    };
    const next = {
      ...child,
      ref: "nod_retry",
      attempt: 2,
      state:
        retry === "successful" ? ("SUCCEEDED" as const) : ("FAILED" as const),
    };
    const graph = {
      runRef: run.ref,
      revision: run.graphRevision,
      sequence: run.lastEventSequence,
    };
    const edge = (
      sourceNodeRef: string,
      targetNodeRef: string,
      type: "CALLBACK_TO" | "RETRY_OF",
    ) => ({
      sourceNodeRef,
      targetNodeRef,
      runRef: run.ref,
      ref: sourceNodeRef + targetNodeRef,
      type,
      label: "",
    });
    platform.graphs[run.ref] = {
      ...graph,
      nodes: [parent, child, ...(retry === "missing" ? [] : [next])],
      edges: [
        edge(child.ref, parent.ref, "CALLBACK_TO"),
        ...(retry === "missing"
          ? []
          : [
              edge(child.ref, next.ref, "RETRY_OF"),
              edge(next.ref, parent.ref, "CALLBACK_TO"),
            ]),
      ],
    };
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: "/runs/:runRef", component: RunPage }],
    });
    await router.push(`/runs/${run.ref}`);
    const app = createSSRApp(RunPage);
    app
      .use(pinia)
      .use(router)
      .use(
        createI18n({
          legacy: false,
          locale: "ru",
          messages: { ru: messages() },
        }),
      );
    const html = await renderToString(app);
    expect(html).toContain(
      retry === "successful" ? "Успешно" : "Требует внимания",
    );
    expect(html).not.toContain(
      retry === "successful" ? "Требует внимания" : "Успешно",
    );
  },
);

function messages() {
  return {
    workboard: { projectAssistantCommand: "Команда помощнику проекта" },
    assistant: { open: "Открыть Kodex" },
    errors: problemMessages.ru,
    serverMessages: {
      INTERACTION_DELIVERY_FAILED:
        serverTokenTranslations.INTERACTION_DELIVERY_FAILED[0],
      INTERACTION_DELIVERY_RETRYING:
        serverTokenTranslations.INTERACTION_DELIVERY_RETRYING[0],
      INTERACTION_DELIVERY_OUTCOME_UNKNOWN:
        serverTokenTranslations.INTERACTION_DELIVERY_OUTCOME_UNKNOWN[0],
      INTERACTION_DELIVERY_RECONCILIATION_REQUIRED:
        serverTokenTranslations.INTERACTION_DELIVERY_RECONCILIATION_REQUIRED[0],
      RUNTIME_SAVING_WORKSPACE:
        serverTokenTranslations.RUNTIME_SAVING_WORKSPACE[0],
      RUNTIME_RESTORING_WORKSPACE:
        serverTokenTranslations.RUNTIME_RESTORING_WORKSPACE[0],
      RUNTIME_WAITING_CAPACITY:
        serverTokenTranslations.RUNTIME_WAITING_CAPACITY[0],
      RUNTIME_RECIPE_REFRESH_FAILED:
        serverTokenTranslations.RUNTIME_RECIPE_REFRESH_FAILED[0],
      RUNTIME_PREPARING_IMAGES:
        serverTokenTranslations.RUNTIME_PREPARING_IMAGES[0],
      RUNTIME_IMAGE_PREPARATION_IMAGE_REJECTED:
        serverTokenTranslations.RUNTIME_IMAGE_PREPARATION_IMAGE_REJECTED[0],
      RUN_COORDINATION_ROLE: "Координатор запуска",
      REQUIRED_WORKFLOW_FAILED:
        serverTokenTranslations.REQUIRED_WORKFLOW_FAILED[0],
    },
    common: {
      status: "Состояние",
      result: "Результат",
      error: "Ошибка",
      empty: "Здесь пока ничего нет",
      continue: "Продолжить",
      send: "Отправить",
      retry: "Повторить",
      details: "Подробнее",
      close: "Закрыть",
      unavailable: "Недоступно",
      unknownStatus: "Неизвестное состояние",
      yes: "Да",
      no: "Нет",
      sessionStorageUnavailable:
        "Хранилище этого диалога недоступно. Продолжение сейчас невозможно.",
    },
    runs: {
      title: "Запуски",
      queued: "Задача поставлена в очередь",
      graph: "Граф выполнения",
      graphNodes: "Узлы: {count}",
      graphEdges: "Связи: {count}",
      runtimeProgress: {
        workloadScheduled: "Задание передано исполнителю",
      },
      activityAll: "Ход работы",
      activityForNode: "Ход работы · {name}",
      tokenStatistics: "Статистика токенов",
      activity: "Ход работы",
      context: "Контекст узла",
      workspaceTools: "Инструменты запуска",
      connections: "Связи графа",
      nodeList: "Список узлов",
      focusCurrentWork: "Текущая работа",
      artifacts: "Результаты и файлы",
      incidents: "Диагностика",
      coreUnaffected: "Запуск завершён успешно.",
      noIncidents: "Активных инцидентов нет",
      cancel: "Отменить",
      retry: "Повторить",
      attempt: "Попытка {attempt}",
      previousAttempt: "Предыдущая попытка",
      continueTask: "Дополнительное задание",
      live: "Данные поступают в реальном времени",
      historyComplete: "История запуска завершена",
      streamConnecting: "Подключаем обновления…",
      streamRecovering: "Восстанавливаем обновления…",
      streamOffline: "Обновления недоступны · показаны последние данные",
      noEvents: "Событий пока нет",
      callback: "Ответ дочернего запуска",
      childRuns: "Дочерние запуски",
      openChildRun: "Открыть дочерний запуск",
      startedAt: "Начало",
      finishedAt: "Завершение",
      nodeConversation: "Работа ИИ-сотрудника",
      noNodeActivity: "Сообщений пока нет",
      usage: {
        title: "Использование токенов",
        total: "Всего",
        input: "Вход",
        cached: "Из кэша",
        output: "Выход",
        reasoning: "Рассуждение",
        contextWindow: "Контекст",
      },
      graphControls: "Управление графом",
      zoom: "Масштаб",
      zoomIn: "Увеличить",
      zoomOut: "Уменьшить",
      fitGraph: "Вместить",
      minimap: "Мини-карта графа",
      waitingForActivity: "Ожидает начала работы",
      sessionNode: "Сессия",
      controlNode: "Контрольный этап",
      toolResult: "Безопасный результат",
      artifactUnavailable: "Описание файла недоступно",
      source: {
        CONTROL_CENTER: "Control Center",
        AGENT_DELEGATION: "Делегирование",
      },
      nodeTypes: {
        ROOT_PROCESS: "Основной процесс",
        AGENT_EXECUTION: "ИИ-сотрудник",
        HUMAN_GATE: "Решение человека",
        EXTERNAL_ACTION: "Внешнее действие",
      },
    },
    states: {
      COMPLETED: "Готово",
      RUNNING: "Выполняется",
      WAITING: "Ожидает",
      SUCCEEDED: "Завершён",
      FAILED: "Ошибка",
      NEEDS_ATTENTION: "Требует внимания",
      OUTCOME_NEEDS_ATTENTION: "Требует внимания",
      OUTCOME_SUCCEEDED: "Успешно",
      CLEAN: "Проверен",
    },
  };
}

describe("RunPage runtime presentation", () => {
  it("заголовок PROJECT-команды определяется pin, без замены SYSTEM и авторских названий", async () => {
    const value: Run = {
      ref: "run_own",
      version: 1,
      projectRef: "project_own",
      sessionRef: "session_own",
      rootRunRef: "run_own",
      title: "Команда системному помощнику",
      titleSource: "SERVER_DEFAULT",
      source: "SYSTEM_ASSISTANT",
      target: {
        type: "SYSTEM_ASSISTANT",
        ref: "assistant_own",
        displayName: "Помощник",
        version: 1,
      },
      assistantPin: {
        scope: "PROJECT",
        projectRef: "project_own",
        organizationRef: "organization_own",
        assistantRef: "assistant_own",
        profileRef: "profile_own",
        conversationRef: "conversation_own",
      },
      state: "RUNNING",
      activitySummary: "Работает",
      initiator: { ref: "user_own", displayName: "Владелец" },
      attempt: 1,
      graphRevision: 1,
      lastEventSequence: 0,
      artifactRefs: [],
      gateRefs: [],
      nextActions: [],
      createdAt: "2026-10-12T00:00:00Z",
      usage: {
        totalTokens: 0,
        inputTokens: 0,
        cachedInputTokens: 0,
        cacheWriteInputTokens: 0,
        outputTokens: 0,
        reasoningOutputTokens: 0,
        modelContextWindow: 0,
      },
    };
    const pin = value.assistantPin;
    if (!pin) throw new Error("Missing assistant fixture pin");
    for (const candidate of [
      value,
      { ...value, titleSource: "USER_EDITED" as const },
      { ...value, titleSource: "AGENT_PROPOSED" as const },
      { ...value, assistantPin: undefined },
      {
        ...value,
        assistantPin: {
          ...pin,
          scope: "SYSTEM" as const,
          profileRef: undefined,
        },
      },
      { ...value, assistantPin: { ...pin, projectRef: "project_other" } },
    ]) {
      const pinia = createPinia();
      const platform = usePlatformStore(pinia);
      platform.runs[value.ref] = candidate;
      platform.graphs[value.ref] = {
        runRef: value.ref,
        revision: candidate.graphRevision,
        sequence: candidate.lastEventSequence,
        nodes: [],
        edges: [],
      };
      const router = createRouter({
        history: createMemoryHistory(),
        routes: [{ path: "/runs/:runRef", component: RunPage }],
      });
      await router.push(`/runs/${value.ref}`);
      const app = createSSRApp(RunPage);
      app
        .use(pinia)
        .use(router)
        .use(
          createI18n({
            legacy: false,
            locale: "ru",
            messages: { ru: messages() },
          }),
        );
      const before = JSON.stringify(candidate);
      const html = await renderToString(app);
      expect(html).toMatch(
        candidate === value
          ? /<h1[^>]*>Команда помощнику проекта<\/h1>/
          : /<h1[^>]*>Команда системному помощнику<\/h1>/,
      );
      expect(JSON.stringify(platform.runs[value.ref])).toBe(before);
    }
  });
  it("разводит мобильные context, graph controls и summary по отдельным полосам", () => {
    const source = readFileSync(
      new URL("./RunPage.vue", import.meta.url),
      "utf8",
    );
    const mobile = source.slice(source.indexOf("@media (max-width: 760px)"));
    expect(mobile).toMatch(
      /\.run-workspace\s*\{[^}]*--run-graph-toolbar-top: 56px/,
    );
    expect(mobile).toMatch(/\.run-canvas-summary\s*\{[^}]*top: 136px/);
    expect(mobile).toMatch(
      /:deep\(\.graph-toolbar\)\s*\{[^}]*display: grid;[^}]*grid-template-columns: repeat\(6, minmax\(0, 1fr\)\);[^}]*grid-template-rows: 44px 16px;[^}]*gap: 4px 2px/,
    );
    expect(mobile).toMatch(
      /:deep\(\.graph-toolbar__activity\)\s*\{[^}]*grid-column: 1 \/ span 2;[^}]*grid-row: 1/,
    );
    expect(mobile).toMatch(
      /:deep\(\.graph-toolbar > \.icon-button\)\s*\{[^}]*grid-row: 1/,
    );
    expect(mobile).toMatch(
      /:deep\(\.graph-toolbar__count\)\s*\{[^}]*grid-column: 1 \/ -1;[^}]*grid-row: 2/,
    );
    expect(mobile).toMatch(
      /:deep\(\.graph-toolbar__separator\)\s*\{[^}]*display: none/,
    );
    const globalStyle = readFileSync(
      new URL("../app/styles/base.css", import.meta.url),
      "utf8",
    );
    expect(globalStyle).toMatch(
      /@media \(max-width: 900px\)[\s\S]*?\.icon-button,[^}]*width: 44px;[^}]*min-width: 44px;[^}]*height: 44px;[^}]*min-height: 44px/,
    );
    const canvas = readFileSync(
      new URL("../features/runs/RunGraphCanvas.vue", import.meta.url),
      "utf8",
    );
    expect(canvas).toMatch(/\.graph-toolbar\s*\{[^}]*border: 1px solid/);
    expect(canvas).toMatch(
      /@media \(max-width: 760px\)[\s\S]*?\.graph-toolbar\s*\{[^}]*padding: 4px/,
    );
    const toolbarHeight = 44 + 16 + 4 + 2 * 4 + 2;
    expect(56 + toolbarHeight + 6).toBe(136);
    for (const viewport of [320, 390]) {
      const cellWidth = (viewport - 16 - 2 - 8 - 5 * 2) / 6;
      expect(cellWidth).toBeGreaterThanOrEqual(44);
      expect(cellWidth * 2 + 2).toBeGreaterThanOrEqual(2 * 44 + 5);
    }
    expect(mobile).toMatch(
      /\.run-workspace-toolbar\s*\{[^}]*top: 8px;[^}]*left: 8px;[^}]*transform: none/,
    );
  });

  it.each(["ERROR", "PURGED", "late ERROR", "late workspace failure"] as const)(
    "не продолжает сессию при %s и сохраняет ввод после async подготовки",
    async (state) => {
      const source = readFileSync(
        new URL("./RunPage.vue", import.meta.url),
        "utf8",
      );
      const body = source.slice(
        source.indexOf("async function continueRun()"),
        source.indexOf("async function decide("),
      );
      const late = state === "late ERROR" || state === "late workspace failure";
      const sessionStorageBlocker = { value: late ? undefined : state };
      const workspaceFailures = { value: new Set<string>() };
      const turn = { value: "Сохранённый ввод" };
      const busy = { value: false };
      const continueSession = vi.fn();
      const finalize = vi.fn(() => {
        if (state === "late workspace failure") {
          workspaceFailures.value.add("ses_fixture");
        } else {
          sessionStorageBlocker.value = "ERROR";
        }
        return Promise.resolve("attach_fixture");
      });
      const clear = vi.fn();
      const activityTarget = {
        value: {
          ref: "run_fixture",
          sessionRef: "ses_fixture",
          projectRef: "prj_fixture",
          nextActions: ["ADD_TURN"],
        },
      };
      const context = {
        activityTarget,
        runRef: { value: "run_fixture" },
        canContinueDirectly: { value: !sessionStorageBlocker.value },
        runSessionStorageBlocker: () => sessionStorageBlocker.value,
        workspaceSendBlocked: { value: false },
        workspaceRecipientKey: { value: "fixture-recipient" },
        workspaceFailures,
        recordWorkspaceConflict: vi.fn(),
        turn,
        busy,
        turnAttachmentState: { value: { ready: true } },
        mutationGeneration: 1,
        continuationGeneration: 1,
        routeProjectRef: { value: "prj_fixture" },
        turnAttachmentComposer: { value: { finalize, clear } },
        canAttachToTurn: { value: true },
        turnAttachmentScopeKey: { value: "fixture-scope" },
        continuationNotificationSelection: { value: undefined },
        selectedNode: { value: undefined },
        problem: { value: undefined },
        mutationCurrent: () => true,
        platform: { continueSession },
        asProblem,
      };
      await runInNewContext(`${body}; continueRun()`, context);
      expect(continueSession).not.toHaveBeenCalled();
      expect(clear).not.toHaveBeenCalled();
      expect(turn.value).toBe("Сохранённый ввод");
      expect(busy.value).toBe(false);
      expect(finalize).toHaveBeenCalledTimes(late ? 1 : 0);
      expect(source).toMatch(
        /runSessionStorageBlocker\(\s*activityTarget.value,\s*platform.bootstrap\?\.organizationRef/,
      );
      expect(source).toMatch(
        /!canContinueDirectly\s*\|\|\s*!turnAttachmentState.ready/,
      );
    },
  );
  it("разделяет lifecycle и outcome и не показывает сырые runtime данные", async () => {
    const pinia = createPinia();
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: "/runs/:runRef", component: RunPage },
        {
          path: "/integrations",
          name: "integrations",
          component: { render: () => null },
        },
      ],
    });
    await router.push("/runs/run_public_example?nodeRef=nod_public_example");
    await router.isReady();

    const platform = usePlatformStore(pinia);
    const runRef = "run_public_example";
    const currentRun: Run = {
      ref: runRef,
      version: 2,
      projectRef: "prj_public_example",
      sessionRef: "ses_public_example",
      rootRunRef: runRef,
      target: {
        type: "AGENT",
        ref: "agt_public_example",
        displayName: "Аналитик",
        version: 1,
      },
      title: "Проверка отчёта",
      titleSource: "USER_EDITED",
      activitySummary: "Отчёт подготовлен",
      state: "SUCCEEDED",
      source: "CONTROL_CENTER",
      initiator: { ref: "usr_public_example", displayName: "Владелец" },
      attempt: 1,
      graphRevision: 2,
      lastEventSequence: 1,
      usage: {
        totalTokens: 1700,
        inputTokens: 1400,
        cachedInputTokens: 900,
        cacheWriteInputTokens: 100,
        outputTokens: 300,
        reasoningOutputTokens: 120,
        modelContextWindow: 200000,
      },
      currentActivity: "MODEL_REQUEST_RUNNING run_secret_header_reference",
      resultSummary: JSON.stringify({
        status: "blocked",
        report: "Доступ к файлу ограничен",
        run_ref: "run_secret_internal_reference",
      }),
      safeErrorCode: "REPORT_BLOCKED",
      artifactRefs: [],
      gateRefs: [],
      createdAt: "2026-08-27T12:00:00Z",
      finishedAt: "2026-08-27T12:01:00Z",
      nextActions: [],
      incidents: [],
    };
    const failedDelivery = {
      ref: "idl_pending",
      runRef,
      category: "OPTIONAL_INTERACTION_DELIVERY",
      severity: "WARNING",
      state: "RECOVERING",
      safeSummary: "i18n:INTERACTION_DELIVERY_FAILED",
      safeNextStep: "i18n:INTERACTION_DELIVERY_RETRYING",
      coreAffected: false,
      createdAt: currentRun.createdAt,
    } as const;
    currentRun.incidents = [
      failedDelivery,
      {
        ...failedDelivery,
        ref: "idl_recovered",
        state: "RESOLVED",
        safeNextStep: "Уже доставлено",
      },
      {
        ...failedDelivery,
        ref: "idl_other",
        runRef: "run_other",
        safeNextStep: "Другой запуск",
      },
      {
        ...failedDelivery,
        ref: "idl_uncertain",
        state: "OPEN",
        severity: "ERROR",
        safeSummary: "i18n:INTERACTION_DELIVERY_OUTCOME_UNKNOWN",
        safeNextStep: "i18n:INTERACTION_DELIVERY_RECONCILIATION_REQUIRED",
      },
    ];
    platform.runs[runRef] = currentRun;
    platform.graphs[runRef] = {
      runRef,
      revision: 2,
      sequence: 1,
      nodes: [
        {
          ref: "nod_public_example",
          runRef,
          type: "AGENT_EXECUTION",
          state: "SUCCEEDED",
          displayName: "Аналитик",
          role: "i18n:RUN_COORDINATION_ROLE",
          attempt: 1,
          progressSummary: "WORKLOAD_SCHEDULED",
          artifactRefs: [],
          childRunRefs: [],
          createdAt: "2026-08-27T12:00:00Z",
          finishedAt: "2026-08-27T12:01:00Z",
          nextActions: [],
        },
      ],
      edges: [],
    };
    platform.events[runRef] = {
      1: {
        ref: "evt_public_example",
        runRef,
        sequence: 1,
        type: "TURN_PROGRESS",
        nodeRef: "nod_public_example",
        summary: "MODEL_REQUEST_RUNNING",
        progress: "WORKLOAD_SCHEDULED run_secret_internal_reference",
        runState: "SUCCEEDED",
        nodeState: "SUCCEEDED",
        occurredAt: "2026-08-27T12:01:00Z",
        graphRevision: 2,
        run: {
          ref: runRef,
          version: 2,
          state: "SUCCEEDED",
          graphRevision: 2,
          lastEventSequence: 1,
          usage: currentRun.usage,
          resultSummary: currentRun.resultSummary,
          artifactRefs: [],
          gateRefs: [],
          finishedAt: "2026-08-27T12:01:00Z",
          nextActions: [],
        },
      },
    };
    platform.runProblems[currentRun.ref] = asProblem({
      status: 503,
      code: "RUN_EVENTS_UNAVAILABLE",
      title: "RAW_HISTORY_ERROR",
      retryable: true,
    });

    const app = createSSRApp(RunPage);
    app.use(pinia);
    app.use(router);
    app.use(
      createI18n({
        legacy: false,
        locale: "ru",
        messages: { ru: messages() },
      }),
    );
    const html = await renderToString(app);

    expect(html).toContain("Завершён");
    expect(html).toContain("status-badge--success");
    expect(html).toContain("Не удалось доставить сообщение");
    expect(html).toContain("Повторная попытка доставки");
    expect(html).toContain("Исход доставки неизвестен");
    expect(html).toContain("Требуется сверить исход доставки");
    expect(html).not.toContain("Запуск завершён успешно.");
    expect(html).not.toContain("i18n:INTERACTION_");
    expect(html).not.toContain("Уже доставлено");
    expect(html).not.toContain("Другой запуск");
    expect(html).toContain("Требует внимания");
    expect(html).toContain("Аналитик");
    expect(html).toContain("История событий временно недоступна");
    expect(html).not.toContain("RAW_HISTORY_ERROR");
    expect(html).toContain("Граф выполнения");
    expect(html).toContain("run-page-body");
    expect(html).toContain("Ход работы · Аналитик");
    expect(html).toContain("run-workspace");
    expect(html).toContain("run-canvas-summary");
    expect(html).toContain("Статистика токенов");
    expect(html).not.toContain("run-canvas-summary__toggle");
    expect(html).toContain("История запуска завершена");
    expect(html).not.toContain("· #1");
    expect(html).not.toContain("Данные поступают в реальном времени");
    expect(html).toContain("token-usage");
    expect(html).toContain(new Intl.NumberFormat("ru").format(1700));
    expect(html).toContain("graph-legend");
    expect(html).not.toContain("run-bottom");
    expect(html).not.toContain("MODEL_REQUEST_RUNNING");
    expect(html).not.toContain("WORKLOAD_SCHEDULED");
    expect(html).not.toContain("run_secret_internal_reference");
    expect(html).not.toContain("run_secret_header_reference");
    expect(html).not.toContain("i18n:RUN_COORDINATION_ROLE");
    expect(html).not.toContain("{&quot;status&quot;");

    const graphWithoutEvents = platform.graphs[runRef];
    graphWithoutEvents.sequence = 0;
    delete currentRun.safeErrorCode;
    const noEventsApp = createSSRApp(RunPage);
    noEventsApp.use(pinia);
    noEventsApp.use(router);
    noEventsApp.use(
      createI18n({
        legacy: false,
        locale: "ru",
        messages: { ru: messages() },
      }),
    );
    const noEventsHtml = await renderToString(noEventsApp);
    expect(noEventsHtml).toContain("История запуска завершена");
    expect(noEventsHtml).not.toContain("· #");
    expect(noEventsHtml).toContain("Запуск завершён успешно.");
    currentRun.incidents = [{ ...failedDelivery, state: "RESOLVED" }];

    currentRun.state = "RUNNING";
    const realtime = useRealtimeStore(pinia);
    for (const [state, label] of [
      ["connecting", "Подключаем обновления…"],
      ["recovering", "Восстанавливаем обновления…"],
      ["offline", "Обновления недоступны · показаны последние данные"],
      ["live", "Данные поступают в реальном времени"],
    ] as const) {
      realtime.state[runRef] = {
        state,
        attempt: 0,
        ...(state === "recovering"
          ? { problemCode: "RUN_UNAVAILABLE", problemTitle: "RAW_STREAM_ERROR" }
          : {}),
      };
      const streamApp = createSSRApp(RunPage);
      streamApp
        .use(pinia)
        .use(router)
        .use(
          createI18n({
            legacy: false,
            locale: "ru",
            messages: { ru: messages() },
          }),
        );
      const streamHtml = await renderToString(streamApp);
      expect(streamHtml).toContain(label);
      if (state === "recovering") {
        expect(streamHtml).toContain("Не удаётся получить обновления запуска");
        expect(streamHtml).not.toMatch(/RAW_STREAM_ERROR|RUN_UNAVAILABLE/);
      }
      expect(streamHtml).not.toContain("История запуска завершена");
      if (state !== "live")
        expect(streamHtml).not.toContain("Данные поступают в реальном времени");
    }

    currentRun.state = "FAILED";
    currentRun.safeErrorCode = "REQUIRED_WORKFLOW_FAILED";
    currentRun.safeErrorMessage = "REQUIRED_WORKFLOW_FAILED";
    const failedApp = createSSRApp(RunPage);
    failedApp.use(pinia);
    failedApp.use(router);
    failedApp.use(
      createI18n({ legacy: false, locale: "ru", messages: { ru: messages() } }),
    );
    const failedHtml = await renderToString(failedApp);
    expect(failedHtml).toMatch(
      /Запуск завершён с ошибкой: обязательный дочерний процесс не выполнен\./,
    );
    expect(failedHtml).not.toMatch(
      /<code[^>]*>REQUIRED_WORKFLOW_FAILED<\/code>/,
    );
    expect(failedHtml).not.toContain("i18n:REQUIRED_WORKFLOW_FAILED");
    currentRun.sessionReadiness = {
      sessionRef: currentRun.sessionRef,
      storageState: "ERROR",
      reason: "STORAGE_NOT_LIVE",
    };
    const storageApp = createSSRApp(RunPage);
    storageApp
      .use(pinia)
      .use(router)
      .use(
        createI18n({
          legacy: false,
          locale: "ru",
          messages: { ru: messages() },
        }),
      );
    const storageHtml = await renderToString(storageApp);
    expect(storageHtml).toContain(
      "Хранилище этого диалога недоступно. Продолжение сейчас невозможно.",
    );
    expect(storageHtml).not.toContain("Восстановить хранилище");
  });
});
