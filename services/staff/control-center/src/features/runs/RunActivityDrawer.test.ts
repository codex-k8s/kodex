import { setSupportContext } from "@/shared/api/support-context";
import {
  runActivityFixture,
  runActivityNodeFixture,
} from "@/test-utils/run-activity-fixture";
import { renderToString } from "@vue/server-renderer";
import { createSSRApp, h } from "vue";
import { createI18n } from "vue-i18n";
import { describe, expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";

import RunActivityDrawer from "@/features/runs/RunActivityDrawer.vue";
import { presentRuntimeText } from "@/features/runs/runtime-text";
import { serverTokenTranslations } from "@/shared/ui/server-message-catalog";
import {
  buildRunActivityItems,
  chatInputSummary,
  ordinaryChatItem,
  type PresentedRunEvent,
} from "@/features/runs/run-activity";
import type {
  Artifact,
  Run,
  RunNode,
  WorkMessage,
} from "@/shared/api/generated/openapi/types.gen";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

const run = runActivityFixture({
  activitySummary: "Аналитик собирает данные для отчёта",
  lastEventSequence: 1,
  inputSummary: "Проверь квартальный отчёт",
});
const node = runActivityNodeFixture(run.ref);
const toolNode: RunNode = {
  ref: "nod_tool",
  runRef: run.ref,
  parentNodeRef: node.ref,
  type: "EXTERNAL_ACTION",
  state: "SUCCEEDED",
  displayName: "Поиск по файлам",
  role: "Файлы Проекта",
  attempt: 1,
  progressSummary: "Найдено 4 фрагмента",
  artifactRefs: [],
  childRunRefs: [],
  createdAt: "2026-08-28T08:00:01Z",
  nextActions: [],
};

const event: PresentedRunEvent = {
  ref: "evt_progress",
  execution: {
    runRef: run.ref,
    nodeRef: node.ref,
    sessionRef: run.sessionRef,
    turnRef: "trn_example",
    turnNumber: 1,
    attempt: 1,
  },
  message: {
    source: { origin: "ORDINARY" as const },
    ref: "msg_commentary",
    phase: "COMMENTARY",
    revision: 1,
    text: "Собираю данные",
  },
  runRef: run.ref,
  sequence: 1,
  type: "TURN_PROGRESS",
  messageKind: "INTERMEDIATE_MESSAGE",
  nodeRef: node.ref,
  summary: "Собираю данные",
  displaySummary: "Собираю данные",
  nodeState: "RUNNING",
  occurredAt: "2026-08-28T08:00:02Z",
  graphRevision: 1,
  run: {
    ref: run.ref,
    version: 1,
    state: "RUNNING",
    graphRevision: 1,
    lastEventSequence: 1,
    usage: run.usage,
    artifactRefs: [],
    gateRefs: [],
    nextActions: [],
  },
};

function required<T>(value: T | undefined): T {
  if (value === undefined) throw new Error("Required test fixture is missing");
  return value;
}

async function render(
  nodes: RunNode[] = [node],
  events: PresentedRunEvent[] = [event],
  artifacts: Artifact[] = [],
  initialNodeRef?: string,
  initiatorSummary = run.inputSummary ?? "",
  currentRun: Run = run,
  activityRuns: Run[] = [],
  otherExecutions: {
    run: Run;
    nodes: RunNode[];
    events: PresentedRunEvent[];
  }[] = [],
  workMessages: WorkMessage[] = [],
): Promise<string> {
  const app = createSSRApp({
    render: () =>
      h(RunActivityDrawer, {
        open: true,
        run: currentRun,
        activityRuns,
        otherExecutions,
        workMessages,
        nodes,
        events,
        artifacts,
        initiatorSummary,
        initialNodeRef,
      }),
  });
  app.use(
    createI18n({
      legacy: false,
      locale: "ru",
      messages: {
        ru: {
          common: {
            all: "Все",
            close: "Закрыть",
            download: "Скачать",
            details: "Подробнее",
            unavailable: "Функция временно недоступна",
            noData: "Нет данных",
          },
          runs: {
            inputFiles: "Входные файлы",
            delivery: {
              recipients: "Получателей: {count}",
              states: { DELIVERED: "Доставлено" },
            },
            activity: "Ход работы",
            context: "Контекст узла",
            sessionFilter: "Сессия",
            allSessions: "Все сессии",
            activityItemCount: "Записей: {count}",
            noNodeActivity: "Сообщений пока нет",
            toolParameters: "Безопасные параметры",
            toolDetails: "Подробности",
            toolResult: "Безопасный результат",
            artifactUnavailable: "Описание файла недоступно",
            toolDuration: "Длительность: {duration} мс",
            expandMessage: "Показать полностью",
            collapseMessage: "Свернуть",
            earlierServiceHistory: "Показать предыдущие служебные записи",
            toolGroup: "Вызовы инструментов: {count}",
            nodeTypes: { EXTERNAL_ACTION: "Внешнее действие" },
          },
          states: { RUNNING: "Выполняется", SUCCEEDED: "Завершено" },
        },
      },
    }),
  );
  return renderToString(app);
}

describe("RunActivityDrawer", () => {
  const pinnedNode = { ...node, turnRef: "trn_example" };
  const root: RunNode = {
    ...pinnedNode,
    ref: "nod_root",
    type: "ROOT_PROCESS",
  };
  it.each([
    ["ru", "RUNTIME_ARTIFACT_INVALID"],
    ["en", "RUNTIME_ARTIFACT_INVALID"],
    ["ru", "RESULT_ARCHIVE_FILE_LIMIT"],
    ["en", "RESULT_ARCHIVE_FILE_LIMIT"],
    ["ru", "RESULT_PUBLICATION_BLOCKED"],
    ["en", "RESULT_PUBLICATION_BLOCKED"],
  ] as const)(
    "показывает причину отказа из итоговой сводки в %s и код %s только в отладке",
    async (locale, code) => {
      const text = serverTokenTranslations[code][locale === "ru" ? 0 : 1];
      const failure = { state: "FAILED", safeErrorCode: code } as const;
      const agent = { ...pinnedNode, ...failure };
      const outcome: PresentedRunEvent = {
        ...event,
        type: "TURN_COMPLETED",
        messageKind: "FINAL_MESSAGE",
        message: undefined,
        run: { ...event.run, ...failure },
        node: agent,
        runState: "FAILED",
        nodeState: "FAILED",
        summary: code.startsWith("RESULT_") ? `i18n:${code}` : code,
        displaySummary: required(
          presentRuntimeText(code, (value) => value, "FINAL_MESSAGE"),
        ),
      };
      async function chat(entry: PresentedRunEvent, debug = false) {
        const app = createSSRApp({
          render: () =>
            h(RunActivityDrawer, {
              open: true,
              debug,
              run: { ...run, ...failure },
              nodes: [agent],
              events: [entry],
              artifacts: [],
            }),
        });
        return renderToString(app.use(i18n));
      }
      const previous = i18n.global.locale.value;
      i18n.global.locale.value = locale;
      try {
        const html = await chat(outcome);
        expect(html).toContain(text);
        expect(html).not.toContain(code);
        const debug = await chat(outcome, true);
        expect(debug).toContain(text);
        expect(debug).toContain(code);
        const comment = await chat({
          ...event,
          summary: code,
          message: { ...required(event.message), text: code },
        });
        expect(comment).toContain(code);
        expect(comment).not.toContain(text);
      } finally {
        i18n.global.locale.value = previous;
      }
    },
  );
  it.each([
    ["PREPARING_IMAGES", "RUNTIME_PREPARING_IMAGES"],
    ["SAVING_WORKSPACE", "RUNTIME_SAVING_WORKSPACE"],
    ["RESTORING_WORKSPACE", "RUNTIME_RESTORING_WORKSPACE"],
    ["WAITING_RESOURCES", "RUNTIME_WAITING_CAPACITY"],
  ] as const)(
    "показывает %s только для выбранного запуска",
    async (queueReason, code) => {
      const text = serverTokenTranslations[code][0];
      const queued = {
        ...run,
        state: "QUEUED",
        queueReason,
      } as const;
      async function renderQueue(runRef: string) {
        const app = createSSRApp({
          render: () =>
            h(RunActivityDrawer, {
              run: queued,
              nodes: [{ ...pinnedNode, state: "QUEUED" }],
              initialNodeRef: pinnedNode.ref,
              events: [],
              open: true,
              artifacts: [],
              launchNotice: { runRef, text },
            }),
        });
        return renderToString(app.use(i18n));
      }
      expect(await renderQueue(run.ref)).toContain(text);
      expect(await renderQueue("run_other")).not.toContain(text);
    },
  );
  it.each([
    "RUNTIME_IMAGE_PREPARATION_IMAGE_REJECTED",
    "RUNTIME_IMAGE_PREPARATION_NODE_CHANGED",
    "RUNTIME_RECIPE_REFRESH_FAILED",
  ] as const)("в чате один отказ %s, в отладке три события", async (code) => {
    const text = serverTokenTranslations[code][0];
    const fromGateway =
      code === "RUNTIME_IMAGE_PREPARATION_NODE_CHANGED"
        ? "Нода для запуска стала недоступна во время подготовки образа."
        : code === "RUNTIME_RECIPE_REFRESH_FAILED"
          ? serverTokenTranslations[code][1]
          : "Образ не прошёл проверку перед запуском. Проверьте допуск образа в настройках окружения.";
    const failure = {
      state: "FAILED",
      safeErrorCode: code,
    } as const;
    const failedRun = {
      ...run,
      ...failure,
      version: 4,
      lastEventSequence: 3,
    };
    const failedRoot = { ...root, ...failure };
    const failedAgent = { ...pinnedNode, ...failure };
    function receipt(sequence: number, entry?: RunNode): PresentedRunEvent {
      return {
        ...event,
        ref: `evt_failed_${String(sequence)}`,
        sequence,
        run: { ...event.run, ...failure, version: 4, lastEventSequence: 3 },
        runState: "FAILED",
        messageKind: "STATE",
        message: undefined,
        type: entry ? "NODE_STATE_CHANGED" : "RUN_STATE_CHANGED",
        nodeState: entry?.state,
        nodeRef: entry?.ref,
        node: entry,
        execution: entry
          ? {
              ...required(event.execution),
              nodeRef: entry.ref,
              attempt: entry.attempt,
            }
          : undefined,
        summary: fromGateway,
        displaySummary: fromGateway,
      };
    }
    const agent = receipt(2, failedAgent);
    const outcome = receipt(3);
    const items = [receipt(1, failedRoot), agent, outcome];
    async function chat(
      events: PresentedRunEvent[],
      hideHistory = false,
      debug = false,
    ) {
      const app = createSSRApp({
        render: () =>
          h(RunActivityDrawer, {
            run: failedRun,
            open: true,
            events,
            hideHistory,
            debug,
            nodes: [failedRoot, failedAgent],
            artifacts: [],
            launchNotice: debug
              ? undefined
              : {
                  runRef: run.ref,
                  imageFailure: { code, version: 4, attempt: 1 },
                  text,
                },
          }),
      });
      return renderToString(app.use(i18n));
    }
    if (code === "RUNTIME_RECIPE_REFRESH_FAILED") {
      expect(text).toContain("Запуск остановлен");
      expect(text).toContain("проверить сборку и допуск образа");
      expect(text).not.toContain("Повторите запуск");
    } else {
      expect(text).toContain("Повторите запуск");
      expect(text).toContain("обратитесь к администратору");
    }
    expect((await chat(items, true)).split(text)).toHaveLength(2);
    expect((await chat([])).split(text)).toHaveLength(2);
    expect(
      (await chat([receipt(1, failedRoot), outcome])).split(text),
    ).toHaveLength(2);
    expect(
      (
        await chat([agent, { ...outcome, displaySummary: `i18n:${code}` }])
      ).split(text),
    ).toHaveLength(2);
    const html = await chat(items);
    expect(html.split(text)).toHaveLength(2);
    expect(html).toContain(failedAgent.displayName);
    expect(html).not.toContain("run-transcript__launch-notice");
    expect(html).not.toContain(fromGateway);
    const debug = await chat(items, false, true);
    expect(
      debug.split("</article>").filter((block) => block.includes(fromGateway)),
    ).toHaveLength(3);
    expect(
      (await chat([agent, receipt(4, { ...failedRoot, attempt: 2 })])).split(
        text,
      ),
    ).toHaveLength(3);
    expect(
      await chat([
        agent,
        {
          ...outcome,
          summary: "Другая ошибка",
          displaySummary: "Другая ошибка",
        },
      ]),
    ).toContain("Другая ошибка");
    expect(
      await chat([{ ...agent, run: { ...agent.run, version: 3 } }]),
    ).toContain("run-transcript__launch-notice");
    const otherFailure = receipt(4, {
      ...failedRoot,
      safeErrorCode: "RUNTIME_INPUT_INVALID",
    });
    expect(await chat([agent, otherFailure])).toContain(fromGateway);
  });
  const request: PresentedRunEvent = {
    ...event,
    type: "TURN_STARTED",
    messageKind: "USER_MESSAGE",
    actor: {
      kind: "USER",
      ref: run.initiator.ref,
      name: run.initiator.displayName,
    },
    message: {
      ...required(event.message),
      ref: required(root.turnRef),
      phase: "USER",
      text: "Сверь три документа",
    },
  };
  it.each(["ru", "en"] as const)(
    "отличает решение по тексту от обычной реплики и объединяет квитанцию в чате %s",
    async (locale) => {
      const gate: NonNullable<PresentedRunEvent["gate"]> = {
        ref: "gat_123456789",
        version: 2,
        scopeKind: "PROJECT",
        organizationRef: "org_example",
        projectRef: run.projectRef,
        runRef: run.ref,
        nodeRef: "nod_approval",
        title: "Согласование текста",
        contextSummary: "Проверка",
        consequencesSummary: "Действие",
        requestedBy: run.initiator,
        state: "APPROVED",
        decision: "APPROVE",
        allowedDecisions: [],
        decisionConsequences: [],
        nextActions: [],
        openedAt: event.occurredAt,
        decisionComment: "Сохранить код СИРЕНЬ-47.",
        textReview: {
          requestTurnRef: "trn_request",
          sourceTurnRef: "trn_request",
          sourceMessageRef: "msg_12345678",
          revision: 1,
          firstLine: 1,
          lastLine: 1,
          sha256: "a".repeat(64),
        },
      };
      const service =
        "Решение по тексту gat_123456789: APPROVE. Ответ msg_12345678, редакция 1.";
      const resumed: PresentedRunEvent = {
        ...request,
        type: "TURN_QUEUED",
        sequence: 18,
        gate,
        gateRef: gate.ref,
        node: pinnedNode,
        summary: "i18n:CHAT_TEXT_REVIEW_RESUMED",
        message: { ...required(request.message), text: service },
      };
      const receipt: PresentedRunEvent = {
        ...event,
        type: "OWNER_GATE_RESOLVED",
        sequence: 17,
        gate,
        gateRef: gate.ref,
        messageKind: "OWNER_GATE",
        message: undefined,
        summary: "Служебная квитанция",
        displaySummary: "Служебная квитанция",
      };
      async function chat(
        events: PresentedRunEvent[],
        inputSummary = run.inputSummary,
      ) {
        const app = createSSRApp({
          render: () =>
            h(RunActivityDrawer, {
              open: true,
              run: { ...run, inputSummary },
              initiatorSummary: chatInputSummary(
                { ...run, inputSummary },
                (text) => presentRuntimeText(text, (s) => s),
              ),
              events,
              nodes: [root, pinnedNode],
              artifacts: [],
            }),
        });
        return renderToString(app.use(i18n));
      }
      const previous = i18n.global.locale.value;
      i18n.global.locale.value = locale;
      try {
        const answer = locale === "ru" ? "Текст согласован" : "Text approved";
        const html = await chat([receipt, resumed]);
        expect(html).toContain(answer);
        expect(html).toContain("Сохранить код СИРЕНЬ-47.");
        expect(html).not.toMatch(
          /APPROVE|gat_123456789|msg_12345678|Служебная квитанция/,
        );
        expect(await chat([receipt])).toContain("Служебная квитанция");
        for (const [decision, state, label] of [
          [
            "REJECT",
            "REJECTED",
            locale === "ru" ? "Текст отклонён" : "Text rejected",
          ],
          [
            "REQUEST_CHANGES",
            "CHANGES_REQUESTED",
            locale === "ru"
              ? "Нужно доработать текст"
              : "The text needs changes",
          ],
        ] as const) {
          const response = await chat([
            { ...resumed, gate: { ...gate, decision, state } },
          ]);
          expect(response).toContain(label);
          expect(response).not.toContain(answer);
        }
        for (const other of [
          { ...resumed, gate: undefined },
          { ...resumed, gateRef: "gat_foreign" },
          {
            ...resumed,
            message: { ...required(resumed.message), ref: "trn_foreign" },
          },
          { ...resumed, type: "TURN_STARTED" as const },
        ]) {
          const normal = await chat([other]);
          expect(normal).toContain("APPROVE");
          expect(normal).not.toMatch(/gat_123456789|msg_12345678/);
          expect(normal).not.toContain(answer);
        }
        const user =
          "Один раз вызови request_text_review с purpose «Согласовать срок поставки» и source CURRENT_FINAL, затем закончи ход.";
        for (const events of [
          [],
          [
            {
              ...request,
              message: { ...required(request.message), text: user },
            },
          ],
        ]) {
          const original = await chat(events, user);
          expect(original).toContain("CURRENT_FINAL");
          expect(original).toContain("request_text_review");
        }
      } finally {
        i18n.global.locale.value = previous;
      }
    },
  );

  const attached: Run = { ...run, inputAttachmentSetRef: "aset_files" };
  const automated = {
    ...attached,
    source: "INTEGRATION",
    target: { ...attached.target, type: "AGENT" },
  } satisfies Run;

  it.each([
    ["AGENT", "RUN_INPUT"],
    ["WORKFLOW", "WORKFLOW_INPUT"],
  ] as const)(
    "показывает один входной набор автоматизации для %s до старта и при обновлении исходного хода",
    async (type, purpose) => {
      const current: Run = {
        ...automated,
        target: { ...automated.target, type },
      };
      const revision = {
        ...request,
        ref: "evt_revision",
        sequence: 2,
        message: { ...required(request.message), revision: 2 },
      };
      for (const events of [[], [request], [request, revision]]) {
        const items = buildRunActivityItems(
          current,
          [root, pinnedNode],
          events,
        );
        expect(items.filter(ordinaryChatItem)).toMatchObject([
          {
            kind: "initiator",
            inputFiles: {
              attachmentSetRef: "aset_files",
              purpose,
              sessionRef: run.sessionRef,
            },
          },
        ]);
        if (!events.length) expect(items[0]?.summary).toBeUndefined();
        else expect(items[0]?.revision).toBe(events.length);
        const html = await render(
          [root, pinnedNode],
          events,
          [],
          undefined,
          "",
          current,
        );
        expect(html.match(/class="work-message-files" open/g)).toHaveLength(1);
      }
    },
  );

  it("не раскрывает служебную сводку и не наследует вложения вне корневого проектного запуска автоматизации", () => {
    expect(chatInputSummary(automated, () => undefined)).toBeUndefined();
    const others: Run[] = [
      { ...automated, rootRunRef: "run_other" },
      { ...automated, projectRef: undefined },
      { ...automated, inputAttachmentSetRef: undefined },
      { ...automated, source: "AGENT_DELEGATION" },
      { ...automated, source: "SCHEDULE" },
      {
        ...automated,
        source: "SYSTEM_ASSISTANT",
        target: { ...automated.target, type: "SYSTEM_ASSISTANT" },
      },
    ];
    for (const other of others) {
      expect(buildRunActivityItems(other, [root], [])).toEqual([]);
      expect(
        buildRunActivityItems(other, [root], [request])[0]?.inputFiles,
      ).toBeUndefined();
    }
  });

  it.each(["DELEGATION_CREATED", "TURN_QUEUED"] as const)(
    "оставляет входную таблицу на обращении, если пришло дочернее задание %s",
    (type) => {
      const job: PresentedRunEvent = {
        ...request,
        type,
        actor: { kind: "AGENT", ref: "agt_worker", name: "Сотрудник" },
        execution: { ...required(request.execution), runRef: "run_child" },
        message: { ...required(request.message), text: "Служебное задание" },
      };
      const workflow: Run = {
        ...attached,
        target: { ...attached.target, type: "WORKFLOW" },
      };
      const all = buildRunActivityItems(workflow, [root], [job]);
      expect(all.some((item) => item.summary === "Служебное задание")).toBe(
        true,
      );
      expect(all.filter(ordinaryChatItem)).toMatchObject([
        {
          kind: "initiator",
          summary: run.inputSummary,
          inputFiles: {
            attachmentSetRef: "aset_files",
            purpose: ["WORKFLOW_INPUT", "SESSION_TURN"],
          },
        },
      ]);
    },
  );

  it.each([run, attached])(
    "не сдвигает время отправки на момент старта исполнителя после очереди",
    (source) => {
      const queued = { ...source, createdAt: "2026-08-28T07:59:16Z" };
      const started = { ...request, occurredAt: "2026-08-28T08:00:00Z" };
      for (const events of [[], [started]]) {
        const [item] = buildRunActivityItems(queued, [root], events);
        expect(item?.occurredAt).toBe(queued.createdAt);
      }
      const other = {
        ...started,
        execution: { ...required(started.execution), turnRef: "trn_review" },
        message: { ...required(started.message), ref: "trn_review" },
      };
      expect(
        buildRunActivityItems(queued, [root], [other])[0]?.occurredAt,
      ).toBe(started.occurredAt);
    },
  );

  it("закрепляет файлы за исходным ходом и не повторяет их после согласования или в дочерней сессии", () => {
    const execution = required(request.execution);
    const message = required(request.message);
    const variants: PresentedRunEvent[] = [
      {
        ...request,
        execution: { ...execution, turnRef: "trn_review", turnNumber: 2 },
        message: { ...message, ref: "trn_review" },
      },
      { ...request, execution: { ...execution, runRef: "run_child" } },
      { ...request, execution: { ...execution, sessionRef: "ses_child" } },
      { ...request, message: { ...message, ref: "msg_unknown" } },
      {
        ...request,
        actor: { kind: "AGENT", ref: "agt_other", name: "Сотрудник" },
      },
    ];
    for (const variant of variants) {
      for (const current of [attached, automated]) {
        expect(
          buildRunActivityItems(current, [root], [variant])[0]?.inputFiles,
        ).toBeUndefined();
      }
    }
    const items = buildRunActivityItems(
      attached,
      [root, pinnedNode],
      [
        request,
        {
          ...request,
          ref: "evt_revision",
          sequence: 2,
          message: { ...message, revision: 2 },
        },
        { ...required(variants[0]), ref: "evt_review", sequence: 3 },
      ],
      run.inputSummary,
    );
    expect(items.filter((item) => item.inputFiles)).toMatchObject([
      {
        revision: 2,
        inputFiles: {
          attachmentSetRef: "aset_files",
          purpose: ["RUN_INPUT", "SESSION_TURN"],
        },
      },
    ]);
    expect(
      buildRunActivityItems(run, [root], [request])[0]?.inputFiles,
    ).toBeUndefined();
    expect(
      buildRunActivityItems(attached, [root], [], run.inputSummary)[0]
        ?.inputFiles?.attachmentSetRef,
    ).toBe("aset_files");
  });

  it("показывает принятое продолжение без вложений до старта исполнителя и заменяет его событием хода", () => {
    const accepted = {
      ...run,
      inputSummary: "Сравни две суммы",
      target: { ...run.target, type: "AGENT" as const },
      state: "QUEUED" as const,
    };
    const pending = buildRunActivityItems(accepted, [root], []);
    expect(pending).toMatchObject([
      {
        kind: "initiator",
        summary: "Сравни две суммы",
        inputSessionRef: run.sessionRef,
      },
    ]);
    expect(pending[0]?.inputFiles).toBeUndefined();
    const started = buildRunActivityItems(
      { ...accepted, state: "RUNNING" },
      [root],
      [request],
    );
    expect(started.filter((item) => item.kind === "initiator")).toMatchObject([
      { summary: "Сверь три документа" },
    ]);
    expect(
      buildRunActivityItems(
        { ...accepted, source: "AGENT_DELEGATION" },
        [root],
        [],
      ),
    ).toEqual([]);
    expect(
      buildRunActivityItems(
        { ...accepted, rootRunRef: "run_another" },
        [root],
        [],
      ),
    ).toEqual([]);
    expect(
      buildRunActivityItems({ ...accepted, inputSummary: "" }, [root], []),
    ).toEqual([]);
  });

  it("открывает файлы запуска и сообщения без текста и не наследует их в продолжении", async () => {
    const followup = {
      ...run,
      ref: "run_followup",
      rootRunRef: "run_followup",
    };
    const followupRoot = {
      ...root,
      runRef: followup.ref,
      turnRef: "trn_followup",
    };
    const continuation: PresentedRunEvent = {
      ...request,
      ref: "evt_followup",
      runRef: followup.ref,
      run: { ...event.run, ref: followup.ref },
      execution: {
        ...required(event.execution),
        runRef: followup.ref,
        turnRef: followupRoot.turnRef,
        turnNumber: 2,
      },
      message: {
        ...required(request.message),
        ref: followupRoot.turnRef,
        text: "Продолжай",
      },
    };
    const workMessage: WorkMessage = {
      ref: "msg_files",
      rootRunRef: run.ref,
      sequence: 1,
      version: 1,
      mine: true,
      mode: "STEER",
      authorName: run.initiator.displayName,
      createdAt: run.createdAt,
      recipients: [
        { sessionRef: run.sessionRef, title: run.title, state: "DELIVERED" },
      ],
      attachmentSetRef: "aset_work",
    };
    const html = await render(
      [root, pinnedNode],
      [request],
      [],
      undefined,
      run.inputSummary,
      attached,
      [],
      [{ run: followup, nodes: [followupRoot], events: [continuation] }],
      [workMessage, workMessage],
    );
    expect(html.match(/class="work-message-files" open/g)).toHaveLength(2);
    expect(html).toContain("Продолжай");
    expect(
      buildRunActivityItems(
        { ...followup, inputAttachmentSetRef: "aset_next" },
        [followupRoot],
        [continuation],
      )[0]?.inputFiles?.attachmentSetRef,
    ).toBe("aset_next");
  });

  const completedTool: PresentedRunEvent = {
    ...event,
    ref: "evt_tool_completed",
    sequence: 2,
    message: undefined,
    type: "TOOL_CALL_RECORDED",
    messageKind: "TOOL_CALL",
    toolCall: {
      ref: "call_completed",
      tool: "files.lookup",
      revision: 2,
      state: "SUCCEEDED",
      safeParameters: {},
      safeResult: "Найдены материалы",
      durationMs: 10,
      auditRef: "audit_completed",
    },
  };

  function childActivity(ref: string, sequence: number) {
    const child: Run = {
      ...run,
      ref: `run_${ref}`,
      sessionRef: `ses_${ref}`,
      parentRunRef: run.ref,
      source: "AGENT_DELEGATION",
      target: { ...run.target, type: "AGENT" },
    };
    const childNode: RunNode = {
      ...pinnedNode,
      ref: `nod_${ref}`,
      runRef: child.ref,
      turnRef: `trn_${ref}`,
    };
    const events = [event, completedTool].map((entry, index) => ({
      ...entry,
      ref: `evt_${ref}_${String(index)}`,
      sequence: sequence + index,
      nodeRef: childNode.ref,
      execution: {
        ...required(entry.execution),
        runRef: child.ref,
        sessionRef: child.sessionRef,
        nodeRef: childNode.ref,
        turnRef: required(childNode.turnRef),
      },
      message: entry.message
        ? { ...entry.message, ref: `msg_${ref}`, text: `Комментарий ${ref}` }
        : undefined,
      toolCall: entry.toolCall
        ? { ...entry.toolCall, ref: `call_${ref}` }
        : undefined,
    }));
    return { child, childNode, events };
  }

  it("в общей ленте показывает последний активный child после terminal coordinator", async () => {
    const child = childActivity("manager", 3);
    const html = await render(
      [{ ...pinnedNode, state: "SUCCEEDED" }, child.childNode],
      [event, completedTool, ...child.events],
      [],
      undefined,
      "",
      run,
      [child.child],
    );
    expect(html.match(/class="run-transcript__work"/g)).toHaveLength(1);
    expect(html.indexOf('class="run-transcript__work"')).toBeGreaterThan(
      html.indexOf("Собираю данные"),
    );
    expect(html.indexOf('class="run-transcript__work"')).toBeLessThan(
      html.indexOf("Комментарий manager"),
    );
    expect(html).toContain('data-state="SUCCEEDED"');
  });

  it("из parallel children выбирает последний exact candidate, а выбранная сессия остаётся строгой", async () => {
    const first = childActivity("first", 3);
    const last = childActivity("last", 5);
    const nodes = [
      { ...pinnedNode, state: "SUCCEEDED" as const },
      first.childNode,
      last.childNode,
    ];
    const events = [...last.events, ...first.events];
    const snapshots = [last.child, first.child];
    const html = await render(nodes, events, [], undefined, "", run, snapshots);
    expect(html.match(/class="run-transcript__work"/g)).toHaveLength(1);
    expect(html.indexOf('class="run-transcript__work"')).toBeGreaterThan(
      html.indexOf("Комментарий first"),
    );
    expect(html.indexOf('class="run-transcript__work"')).toBeLessThan(
      html.indexOf("Комментарий last"),
    );
    const selected = await render(
      nodes,
      events,
      [],
      first.childNode.ref,
      "",
      run,
      snapshots,
    );
    expect(selected.match(/class="run-transcript__work"/g)).toHaveLength(1);
    expect(selected).toContain("Комментарий first");
    expect(selected).not.toContain("Комментарий last");
  });

  it("переносит индикатор на RUNNING tool последнего child, но не на COMPLETED tool", async () => {
    const child = childActivity("tool", 3);
    const nextTool: PresentedRunEvent = {
      ...required(child.events[1]),
      ref: "evt_next_child_tool",
      sequence: 5,
      toolCall: {
        ...required(completedTool.toolCall),
        ref: "call_next_child",
        state: "RUNNING",
        revision: 1,
      },
    };
    const html = await render(
      [child.childNode],
      [...child.events, nextTool],
      [],
      undefined,
      "",
      run,
      [child.child],
    );
    expect(html.match(/class="run-transcript__work"/g)).toHaveLength(1);
    expect(html.indexOf('class="run-transcript__work"')).toBeGreaterThan(
      html.indexOf("Комментарий tool"),
    );
    expect(html).toContain('data-state="SUCCEEDED"');
  });

  it("сравнивает активный root и child в одной хронологии, не по порядку snapshots", async () => {
    const child = childActivity("earlier", 1);
    const rootEvent = { ...event, sequence: 5 };
    const html = await render(
      [pinnedNode, child.childNode],
      [...child.events, rootEvent],
      [],
      undefined,
      "",
      run,
      [child.child],
    );
    expect(html.match(/class="run-transcript__work"/g)).toHaveLength(1);
    expect(html.indexOf('class="run-transcript__work"')).toBeGreaterThan(
      html.indexOf("Комментарий earlier"),
    );
    expect(html.indexOf('class="run-transcript__work"')).toBeLessThan(
      html.indexOf("Собираю данные"),
    );
  });

  it.each([
    "missing",
    "terminal-child",
    "terminal-root",
    "foreign-root",
    "foreign-project",
    "foreign-session",
    "foreign-node",
    "old-attempt",
    "old-turn",
    "historical",
    "final",
  ])(
    "общая лента закрывает неизвестный/terminal/чужой scope: %s",
    async (change) => {
      const child = childActivity("closed", 3);
      let snapshots: Run[] = [child.child];
      let currentRun = run;
      if (change === "missing") snapshots = [];
      if (change === "terminal-child")
        snapshots = [{ ...child.child, state: "SUCCEEDED" }];
      if (change === "terminal-root") currentRun = { ...run, state: "FAILED" };
      if (change === "foreign-root")
        snapshots = [{ ...child.child, rootRunRef: "run_foreign" }];
      if (change === "foreign-project")
        snapshots = [{ ...child.child, projectRef: "prj_foreign" }];
      const events = child.events.map((entry) => ({
        ...entry,
        execution:
          change === "historical"
            ? undefined
            : {
                ...required(entry.execution),
                ...(change === "foreign-session"
                  ? { sessionRef: "ses_foreign" }
                  : {}),
                ...(change === "foreign-node"
                  ? { nodeRef: "nod_foreign" }
                  : {}),
                ...(change === "old-attempt" ? { attempt: 2 } : {}),
                ...(change === "old-turn" ? { turnRef: "trn_old" } : {}),
              },
      }));
      if (change === "final")
        events.push({
          ...required(events[0]),
          ref: "evt_child_final",
          sequence: 5,
          message: {
            ...required(event.message),
            ref: "msg_child_final",
            phase: "FINAL",
          },
        });
      const html = await render(
        [{ ...pinnedNode, state: "SUCCEEDED" }, child.childNode],
        events,
        [],
        undefined,
        "",
        currentRun,
        snapshots,
      );
      expect(html).not.toContain('class="run-transcript__work"');
    },
  );

  it.each([1, 2, 3, 4, 5])(
    "сохраняет один индикатор при %i вызовах и появлении сводки",
    async (count) => {
      const calls = Array.from({ length: count }, (_, index) => ({
        ...completedTool,
        ref: "evt_call_" + String(index),
        sequence: 2 + index,
        toolCall: {
          ...required(completedTool.toolCall),
          ref: "call_" + String(index),
          ...(index === count - 1
            ? { state: "RUNNING" as const, revision: 1 }
            : {}),
        },
      }));
      const html = await render([pinnedNode], [event, ...calls]);
      expect(html.match(/class="run-transcript__work"/g)).toHaveLength(1);
      const summary = html.match(
        /<summary[^>]*>[^<]*Вызовы инструментов[\s\S]*?<\/summary>/,
      )?.[0];
      if (count < 4) expect(summary).toBeUndefined();
      else expect(summary).toContain('class="run-transcript__work"');
    },
  );

  it("между инструментами показывает один индикатор на ответе, сохраняя завершённый tool", async () => {
    const html = await render([pinnedNode], [event, completedTool]);
    expect(html.match(/class="run-transcript__work"/g)).toHaveLength(1);
    expect(html.indexOf('class="run-transcript__work"')).toBeLessThan(
      html.indexOf("files.lookup"),
    );
    expect(html).toContain("Найдены материалы");
    expect(html).toContain('data-state="SUCCEEDED"');
    const nextTool = {
      ...completedTool,
      ref: "evt_next_tool",
      sequence: 3,
      toolCall: {
        ...required(completedTool.toolCall),
        ref: "call_next",
        state: "RUNNING" as const,
        revision: 1,
      },
    };
    const running = await render(
      [pinnedNode],
      [event, completedTool, nextTool],
    );
    expect(running.match(/class="run-transcript__work"/g)).toHaveLength(1);
    expect(running.indexOf('class="run-transcript__work"')).toBeGreaterThan(
      running.indexOf("Собираю данные"),
    );
  });

  it("показывает только текущий callback attempt узла независимо от retry attempt run", async () => {
    const callbackNode: RunNode = {
      ...pinnedNode,
      ref: "nod_callback",
      turnRef: "trn_callback",
      attempt: 2,
    };
    const previousFinal: PresentedRunEvent = {
      ...event,
      ref: "evt_previous_final",
      sequence: 2,
      nodeState: "SUCCEEDED",
      message: {
        ...required(event.message),
        ref: "msg_previous_final",
        phase: "FINAL",
        text: "Старый ход завершён",
      },
    };
    const callbackEvents: PresentedRunEvent[] = [event, completedTool].map(
      (entry, index) => ({
        ...entry,
        ref: `evt_callback_${String(index)}`,
        sequence: 3 + index,
        nodeRef: callbackNode.ref,
        execution: {
          ...required(entry.execution),
          nodeRef: callbackNode.ref,
          turnRef: required(callbackNode.turnRef),
          turnNumber: 2,
          attempt: callbackNode.attempt,
        },
        message: entry.message
          ? {
              ...entry.message,
              ref: "msg_callback_commentary",
              text: "Продолжаю после callback",
            }
          : undefined,
      }),
    );
    const html = await render(
      [{ ...pinnedNode, state: "SUCCEEDED" }, callbackNode],
      [event, previousFinal, ...callbackEvents],
    );
    expect(run.attempt).toBe(1);
    expect(html.match(/class="run-transcript__work"/g)).toHaveLength(1);
    const indicator = html.indexOf('class="run-transcript__work"');
    expect(indicator).toBeGreaterThan(html.indexOf("Старый ход завершён"));
    expect(indicator).toBeLessThan(html.indexOf("Продолжаю после callback"));
    expect(indicator).toBeLessThan(html.indexOf("files.lookup"));
    expect(html).toContain('data-state="SUCCEEDED"');
  });

  it("между инструментами сохраняет компактный индикатор без commentary", async () => {
    const started: PresentedRunEvent = {
      ...event,
      message: undefined,
      type: "TURN_STARTED",
      messageKind: "STATE",
      summary: "i18n:MODEL_REQUEST_RUNNING",
      displaySummary: "i18n:MODEL_REQUEST_RUNNING",
    };
    const html = await render([pinnedNode], [started, completedTool]);
    expect(html.match(/class="run-transcript__work"/g)).toHaveLength(1);
    expect(html).toContain('data-state="SUCCEEDED"');
  });

  it("сохраняет прежний предикат индикатора системного помощника", async () => {
    const html = await render(
      [pinnedNode],
      [event, completedTool],
      [],
      undefined,
      "",
      { ...run, source: "SYSTEM_ASSISTANT" },
    );
    expect(html).not.toContain('class="run-transcript__work"');
    expect(html).toContain('data-state="SUCCEEDED"');
  });

  it.each([
    "SUCCEEDED",
    "FAILED",
    "CANCELLED",
    "WAITING_HUMAN",
    "CANCELLING",
  ] as const)("убирает индикатор при состоянии run %s", async (state) => {
    const html = await render(
      [pinnedNode],
      [event, completedTool],
      [],
      undefined,
      "",
      { ...run, state },
    );
    expect(html).not.toContain('class="run-transcript__work"');
  });

  it.each([
    { state: "SUCCEEDED" as const },
    { state: "FAILED" as const },
    { state: "CANCELLED" as const },
    { turnRef: "trn_other" },
    { attempt: 2 },
    { runRef: "run_child" },
    { turnRef: undefined },
  ])(
    "не выводит индикатор для terminal/другого выбранного узла %j",
    async (change) => {
      const html = await render(
        [{ ...pinnedNode, ...change }],
        [event, completedTool],
        [],
        pinnedNode.ref,
      );
      expect(html).not.toContain('class="run-transcript__work"');
    },
  );

  it.each([
    { sessionRef: "ses_other" },
    { attempt: 2 },
    { turnRef: "trn_other" },
    { runRef: "run_other" },
  ])("не переносит индикатор из другого execution %j", async (change) => {
    const foreign = [event, completedTool].map((entry) => ({
      ...entry,
      execution: { ...required(entry.execution), ...change },
    }));
    const html = await render([pinnedNode], foreign);
    expect(html).not.toContain('class="run-transcript__work"');
  });

  it("FINAL закрывает индикатор даже до обновления RUNNING snapshot", async () => {
    const final = {
      ...event,
      ref: "evt_final",
      sequence: 3,
      message: {
        ...required(event.message),
        ref: "msg_final",
        phase: "FINAL" as const,
      },
    };
    const html = await render([pinnedNode], [event, completedTool, final]);
    expect(html).not.toContain('class="run-transcript__work"');
  });

  it("использует exact child snapshot и не наследует состояние root", async () => {
    const child: Run = {
      ...run,
      ref: "run_child",
      sessionRef: "ses_child",
      parentRunRef: run.ref,
    };
    const childNode = { ...pinnedNode, runRef: child.ref };
    const childEvents = [event, completedTool].map((entry) => ({
      ...entry,
      execution: {
        ...required(entry.execution),
        runRef: child.ref,
        sessionRef: child.sessionRef,
      },
    }));
    const html = await render(
      [childNode],
      childEvents,
      [],
      childNode.ref,
      "",
      run,
      [child],
    );
    expect(html.match(/class="run-transcript__work"/g)).toHaveLength(1);
    for (const snapshots of [[], [{ ...child, state: "SUCCEEDED" as const }]]) {
      const closed = await render(
        [childNode],
        childEvents,
        [],
        childNode.ref,
        "",
        run,
        snapshots,
      );
      expect(closed).not.toContain('class="run-transcript__work"');
    }
  });

  it("terminal event закрывает fallback, даже если это не компактная служебная запись", async () => {
    const terminal = {
      ...event,
      ref: "evt_terminal",
      sequence: 3,
      message: undefined,
      nodeState: "FAILED" as const,
      type: "TURN_PROGRESS" as const,
      summary: "Сбой",
      displaySummary: "Сбой",
    };
    const html = await render([pinnedNode], [event, completedTool, terminal]);
    expect(html).not.toContain('class="run-transcript__work"');
  });

  it("отображает commentary, вызов с итоговым revision и final в общей хронологии", async () => {
    const started: PresentedRunEvent = {
      ...event,
      ref: "evt_tool_started",
      sequence: 2,
      message: undefined,
      toolCall: {
        ref: "call_progress",
        tool: "files.lookup",
        revision: 1,
        state: "RUNNING",
        safeParameters: {},
        safeResult: "",
        durationMs: 0,
        auditRef: "audit_progress",
      },
    };
    const completed: PresentedRunEvent = {
      ...started,
      ref: "evt_tool_done",
      sequence: 4,
      toolCall: {
        ...required(started.toolCall),
        revision: 2,
        state: "SUCCEEDED",
        safeResult: "Найдены материалы",
      },
    };
    const final: PresentedRunEvent = {
      ...event,
      ref: "evt_final",
      sequence: 5,
      message: {
        source: { origin: "ORDINARY" as const },
        ref: "msg_final",
        phase: "FINAL",
        revision: 1,
        text: "Итоговый полный ответ",
      },
    };
    const html = await render([node], [final, completed, started, event]);
    expect(html.indexOf("Собираю данные")).toBeLessThan(
      html.indexOf("files.lookup"),
    );
    expect(html.indexOf("files.lookup")).toBeLessThan(
      html.indexOf("Итоговый полный ответ"),
    );
    expect(html.match(/files.lookup/g)).toHaveLength(1);
    expect(html).toContain("Найдены материалы");
    expect(html).not.toContain('data-turn-ref="trn_example"');
  });

  it("выводит только безопасные поля вызова, не raw args/output или hidden reasoning", async () => {
    const toolCall = Object.assign(
      {
        ref: "call_safe",
        tool: "files.read",
        revision: 1,
        state: "SUCCEEDED" as const,
        safeParameters: { file: "report.md" },
        safeResult: "Безопасный результат",
        durationMs: 20,
        auditRef: "audit_safe",
      },
      {
        arguments: "RAW_ARGUMENT_SENTINEL",
        output: "RAW_OUTPUT_SENTINEL",
        reasoning: "HIDDEN_REASONING_SENTINEL",
        headers: "HEADER_SENTINEL",
      },
    );
    const html = await render(
      [node],
      [{ ...event, message: undefined, toolCall }],
    );
    expect(html).toContain("report.md");
    for (const forbidden of [
      "RAW_ARGUMENT_SENTINEL",
      "RAW_OUTPUT_SENTINEL",
      "HIDDEN_REASONING_SENTINEL",
      "HEADER_SENTINEL",
    ])
      expect(html).not.toContain(forbidden);
  });

  it("выделяет старую историю без execution вместо приписывания текущему ходу", async () => {
    const html = await render(
      [node],
      [{ ...event, execution: undefined, message: undefined }],
    );
    expect(html).not.toContain("Показать предыдущие служебные записи");
    expect(html).not.toContain('data-turn-ref="trn_example"');
    expect(html).not.toContain('data-phase="COMMENTARY"');
  });

  it("сворачивает длинную серию tools, сохраняя названия и раскрываемые безопасные результаты", async () => {
    const toolEvents: PresentedRunEvent[] = Array.from(
      { length: 5 },
      (_, index) => ({
        ...event,
        ref: `evt_tool_${String(index)}`,
        sequence: index + 2,
        message: undefined,
        toolCall: {
          ref: `call_${String(index)}`,
          tool: `files.operation_${String(index)}`,
          revision: 1,
          state: "SUCCEEDED",
          safeParameters: {},
          safeResult: `Результат ${String(index)}`,
          durationMs: 10,
          auditRef: `audit_${String(index)}`,
        },
      }),
    );
    const html = await render([node], toolEvents, [], undefined, "");
    expect(html).toContain("Вызовы инструментов: 5");
    expect(html).toContain('class="run-transcript__tool-group"');
    expect(html).toContain("files.operation_4");
    expect(html).toContain("Результат 4");
    expect(html).not.toContain("<details open");
  });

  it("разделяет сообщения инициатора и агента без выдуманного tool-call", async () => {
    const html = await render();

    expect(html).not.toContain("run-activity-drawer__session-filter");
    expect(html).not.toContain("run-session-strip");
    expect(html).toContain("Аналитик продаж");
    expect(html).toContain("Владелец");
    expect(html).toContain("Проверь квартальный отчёт");
    expect(html).toContain("Аналитик продаж");
    expect(html).toContain("Собираю данные");
    expect(html).not.toContain("run-tool-event");
  });

  it("не выдумывает tool-call блок из одного EXTERNAL_ACTION node", async () => {
    const html = await render([node, toolNode]);

    expect(html).not.toContain("Поиск по файлам");
    expect(html).not.toContain("Найдено 4 фрагмента");
    expect(html).not.toContain("run-tool-event");
  });

  it("показывает параметры и результат записанного tool call", async () => {
    const toolEvent: PresentedRunEvent = {
      ...event,
      ref: "evt_tool",
      type: "TOOL_CALL_RECORDED",
      nodeRef: toolNode.ref,
      messageKind: "TOOL_CALL",
      actor: {
        kind: "AGENT",
        ref: "agt_example",
        name: "Аналитик продаж",
      },
      toolCall: {
        ref: "trn_tool",
        tool: "project_files.search",
        safeParameters: { query: "квартальный отчёт" },
        state: "SUCCEEDED",
        revision: 1,
        durationMs: 240,
        safeResult: "Найдено 4 фрагмента",
        auditRef: "evt_audit",
      },
    };

    const html = await render([node, toolNode], [toolEvent], [], node.ref);

    expect(html).toContain("run-activity-item--tool");
    expect(html).toContain("project_files.search");
    expect(html).toContain("квартальный отчёт");
    expect(html).toContain("Найдено 4 фрагмента");
    expect(html).toContain("Безопасный результат");
    expect(html).toContain("Длительность: 240 мс");
  });

  it("не выводит пустую длительность неуспешного вызова инструмента", async () => {
    const failedTool: PresentedRunEvent = {
      ...event,
      ref: "evt_failed_tool",
      type: "TOOL_CALL_RECORDED",
      toolCall: {
        ref: "trn_failed_tool",
        tool: "integration.read",
        safeParameters: {},
        state: "FAILED",
        revision: 1,
        safeResult: "",
        auditRef: "evt_failed_audit",
        durationMs: 0,
      },
    };
    if (!failedTool.toolCall) throw new Error("Test tool call is missing");
    Reflect.deleteProperty(failedTool.toolCall, "durationMs");

    const html = await render([node], [failedTool]);

    expect(html).toContain("integration.read");
    expect(html).not.toContain("Длительность:");
  });

  it("сворачивает длинное сообщение инициатора, сохраняя раскрытие", async () => {
    const html = await render();
    expect(html).not.toContain("Показать полностью");
    expect(html).not.toContain("Нет данных");

    const longHtml = await render(
      [node],
      [event],
      [],
      undefined,
      "Проверить отчёт. ".repeat(100),
    );
    expect(longHtml).toContain("run-activity-item__message--collapsed");
    expect(longHtml).toContain("Показать полностью");
  });

  it("показывает безопасное описание файла из события", async () => {
    const artifact: Artifact = {
      ref: "art_report",
      currentRevisionRef: "arv_fixture_report",
      version: 2,
      projectRef: run.projectRef,
      runRef: run.ref,
      fileName: "report.md",
      mediaType: "text/markdown",
      sizeBytes: 2048,
      digest: "sha256:example",
      scanState: "CLEAN",
      source: "AGENT_RESULT",
      revision: 2,
      lifecycleState: "ACTIVE",
      agentBindings: [],
      previewAvailable: true,
      createdAt: "2026-08-28T08:00:03Z",
      nextActions: ["DOWNLOAD"],
    };
    const artifactEvent: PresentedRunEvent = {
      ...event,
      ref: "evt_artifact",
      type: "ARTIFACT_AVAILABLE",
      messageKind: "ARTIFACT",
      artifactRef: artifact.ref,
      displaySummary: "Агент подготовил файл",
    };

    const html = await render([node], [artifactEvent], [artifact]);

    expect(html).toContain("report.md");
    expect(html).toContain("result-file__open");
    expect(html).toContain("2 кБ");
    expect(html).toContain("Скачать");
    // Уведомление о выдаче приходит раньше полного чтения с путём VFS.
    const delta = { ...artifactEvent, artifact };
    expect(await render([node], [delta])).toContain("report.md");
    setSupportContext("view_fixture");
    try {
      expect(await render([node], [delta])).not.toContain("report.md");
      expect(await render([node], [delta], [artifact])).toContain("report.md");
    } finally {
      setSupportContext("");
    }
    const exact = { ...artifact, folderPath: "Источники/Поиск" };
    const directory = await render([node], [delta], [exact]);
    expect(directory).toContain("Источники");
    expect(directory).not.toContain("report.md");
    for (const mismatch of [
      { digest: "sha256:other" },
      { runRef: "run_other" },
      { projectRef: "prj_other" },
      { currentRevisionRef: "arv_other", scanState: "NOT_SCANNED" as const },
      { scanState: "QUARANTINED" as const, nextActions: [] },
    ]) {
      const updated = await render(
        [node],
        [delta],
        [{ ...exact, ...mismatch }],
      );
      expect(updated).not.toContain("Источники");
      expect(updated).toContain("report.md");
    }
  });
});
