import { readFileSync } from "node:fs";
import { renderToString } from "@vue/server-renderer";
import { createSSRApp, h } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { describe, expect, it, vi } from "vitest";

import { i18n } from "@/app/i18n";
import RunTranscript from "@/features/runs/RunTranscript.vue";
import type {
  Artifact,
  RunEvent,
  RunNode,
} from "@/shared/api/generated/openapi/types.gen";
import {
  runActivityFixture,
  runActivityNodeFixture,
} from "@/test-utils/run-activity-fixture";
import { chatAgentAvatarLookup } from "@/shared/lib/avatar";
import {
  buildRunTranscriptItems,
  executionKey,
  type RunActivityItem,
} from "@/features/runs/run-activity";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

async function render(
  tool: string,
  safeParameters: Record<string, unknown> = {},
  locale: "ru" | "en" = "ru",
  safeResult = "",
  state: NonNullable<RunActivityItem["toolCall"]>["state"] = "SUCCEEDED",
  working = false,
  capabilityRef?: string,
): Promise<string> {
  const item: RunActivityItem = {
    id: "tool-example",
    kind: "tool",
    historical: false,
    actor: "Помощник",
    occurredAt: "2026-10-04T10:00:00Z",
    toolCall: Object.assign(
      {
        ref: "call_example",
        tool,
        safeParameters,
        capabilityRef,
        state,
        revision: 1,
        durationMs: 10,
        safeResult,
        auditRef: "audit_example",
      },
      {
        arguments: "RAW_COMMAND_SENTINEL",
        output: "RAW_OUTPUT_SENTINEL",
        reasoning: "HIDDEN_REASONING_SENTINEL",
      },
    ),
  };
  const previous = i18n.global.locale.value;
  i18n.global.locale.value = locale;
  try {
    const app = createSSRApp({
      render: () =>
        h(RunTranscript, {
          items: [item],
          embedded: true,
          activeItemId: working ? item.id : undefined,
        }),
    });
    app.use(i18n);
    return await renderToString(app);
  } finally {
    i18n.global.locale.value = previous;
  }
}

function title(html: string): string {
  return (
    /class="run-activity-item__content"[^]*?<header[^>]*>\s*<div class="chat-message-heading__identity"[^>]*>\s*<strong[^>]*>([^]*?)<\/strong>/.exec(
      html,
    )?.[1] ?? ""
  );
}

it("показывает запрос согласования текста без преждевременного решения", async () => {
  for (const locale of ["ru", "en"] as const) {
    const html = await render(
      "request_text_review",
      {
        purpose: "Согласовать срок",
        source: "CURRENT_FINAL",
        userActivity: { response: "PENDING_FINAL" },
      },
      locale,
      "PENDING_FINAL",
    );
    expect(title(html)).toContain(
      locale === "ru" ? "Запрос согласования текста" : "Text review request",
    );
    expect(html).toContain(
      locale === "ru"
        ? "После завершения ответа"
        : "when the reply is complete",
    );
    expect(html).toContain(
      locale === "ru" ? "отдельное разрешение" : "separate permission",
    );
    expect(html).not.toContain("PENDING_FINAL");
    expect(html.replace(/<details\b[^]*?<\/details>/g, "")).not.toContain(
      "request_text_review",
    );
  }
  expect(
    await render("request_text_review", {}, "ru", "PENDING_FINAL", "FAILED"),
  ).not.toContain("Запрос принят");
  expect(await render("other_tool", {}, "ru", "PENDING_FINAL")).not.toContain(
    "Запрос принят",
  );
});

it("считает все вызовы и ошибки группы при подгрузке её внутренней истории", async () => {
  const items = Array.from(
    { length: 80 },
    (_, index): RunActivityItem => ({
      id: "tool_" + String(index),
      kind: "tool",
      historical: false,
      actor: "Помощник",
      sequence: index + 1,
      occurredAt: "2026-10-04T10:00:00Z",
      execution: {
        runRef: "run_group",
        nodeRef: "nod_group",
        sessionRef: "ses_group",
        turnRef: "trn_group",
        turnNumber: 1,
        attempt: 1,
      },
      toolCall: {
        ref: "tcl_group_" + String(index),
        tool: "catalog.lookup",
        safeParameters: {},
        state: index === 0 ? "FAILED" : "SUCCEEDED",
        revision: 1,
        durationMs: 10,
        safeResult: "Ответ " + String(index),
        auditRef: "audit_group",
      },
    }),
  );
  const html = await renderToString(
    createSSRApp({
      render: () => h(RunTranscript, { items, chronological: true }),
    }).use(i18n),
  );
  expect(html).toContain("Вызовы инструментов: 80");
  expect(html).not.toContain("Ошибок: 1");
  expect(html).toContain('class="scroll-loader"');
  expect(html.match(/class="run-activity-item /g)).toHaveLength(50);
  expect(html).toContain("Ответ 79");
  expect(html).not.toContain("Ответ 12");
});

it("показывает в ленте точный аватар сотрудника и инициалы пользователя", async () => {
  const items: RunActivityItem[] = [
    {
      id: "user-message",
      actor: "Анна Петрова",
      kind: "initiator",
      phase: "USER",
      occurredAt: "2026-10-04T10:00:00Z",
      historical: false,
      summary: "Проверь результат",
    },
    {
      id: "agent-message",
      actor: "Помощник проекта",
      avatarAgentRef: "agent_example",
      kind: "agent",
      phase: "FINAL",
      occurredAt: "2026-10-04T10:00:01Z",
      historical: false,
      summary: "Результат проверен",
    },
  ];
  const image = "/api/v1/artifacts/avatar_fixture/content?purpose=PREVIEW";
  const app = createSSRApp({
    render: () =>
      h(RunTranscript, { items, conversation: true, embedded: true }),
  }).use(i18n);
  app.provide(chatAgentAvatarLookup, (ref) =>
    ref === "agent_example" ? image : undefined,
  );
  const html = await renderToString(app);
  expect(html.match(/class="chat-avatar"/g)).toHaveLength(2);
  expect(html).toContain(">АП</span>");
  expect(html.match(/aria-label="Скопировать ответ в Markdown"/g)).toHaveLength(
    1,
  );
  expect(html.lastIndexOf('class="chat-reply-copy"')).toBeGreaterThan(
    html.lastIndexOf("</header>"),
  );
  expect(html).toContain(`src="${image}"`);
  expect(html).not.toContain("run-transcript__phase");
});

it("показывает вход модели в отладке только у ответа с измерением точной попытки", async () => {
  const execution = {
    runRef: "run_fixture",
    nodeRef: "nod_fixture",
    sessionRef: "ses_fixture",
    turnRef: "trn_fixture",
    turnNumber: 1,
    attempt: 1,
  };
  const answer: RunActivityItem = {
    id: "answer-observed",
    kind: "agent",
    actor: "Помощник",
    phase: "FINAL",
    messageKind: "FINAL_MESSAGE",
    occurredAt: "2026-12-10T00:00:02Z",
    historical: false,
    summary: "Проверенный ответ",
    execution,
  };
  const items: RunActivityItem[] = [
    {
      id: "request-event",
      kind: "system",
      actor: "Kodex",
      occurredAt: "2026-12-10T00:00:01Z",
      historical: false,
      execution,
      modelMeasurement: {
        ref: `request_${"a".repeat(48)}`,
        source: "HTTP_REQUEST",
        phase: "NORMAL",
        outcome: "COMPLETED",
        completeness: "UNKNOWN",
      },
    },
    answer,
    {
      ...answer,
      id: "answer-unobserved-attempt",
      execution: { ...execution, attempt: 2 },
      occurredAt: "2026-12-10T00:00:03Z",
      summary: "Ответ другой попытки",
    },
  ];
  const transcript = async (debug: boolean) => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: "/", component: { render: () => null } }],
    });
    await router.push("/");
    return renderToString(
      createSSRApp({
        render: () => h(RunTranscript, { items, conversation: true, debug }),
      })
        .use(router)
        .use(i18n),
    );
  };

  const debug = await transcript(true);
  expect(debug.match(/run-transcript__model-input/g)).toHaveLength(1);
  expect(debug).toMatch(/run-transcript__model-input[^]*?Проверенный ответ/);
  expect(await transcript(false)).not.toContain("run-transcript__model-input");
});

it("generic root completion остаётся в закрытых details exact failed этапа, не отдельной карточкой", async () => {
  const execution = {
    runRef: "run_fixture",
    nodeRef: "nod_agent",
    sessionRef: "ses_fixture",
    turnRef: "trn_fixture",
    turnNumber: 1,
    attempt: 1,
  };
  const failure: RunActivityItem = {
    id: "failure",
    kind: "system",
    historical: false,
    actor: "ProjectManager",
    occurredAt: "2026-10-04T10:00:00Z",
    execution,
    executionNodeType: "AGENT_EXECUTION",
    eventType: "TURN_COMPLETED",
    messageKind: "FINAL_MESSAGE",
    state: "FAILED",
    summary: "Провайдер временно недоступен",
  };
  const root: RunActivityItem = {
    ...failure,
    id: "root",
    actor: "Kodex",
    execution: { ...execution, nodeRef: "nod_root" },
    executionNodeType: "ROOT_PROCESS",
    serviceCompletionCode: "ROOT_PROCESS_COMPLETED",
    eventType: "NODE_STATE_CHANGED",
    messageKind: "STATE",
    summary: "Корневой процесс завершён",
  };
  const app = createSSRApp({
    render: () => h(RunTranscript, { items: [failure, root], embedded: true }),
  }).use(i18n);
  const html = await renderToString(app);
  expect(html.match(/class="run-activity-item__content"/g)).toHaveLength(1);
  expect(html).toContain("Провайдер временно недоступен");
  expect(html).toMatch(
    /<details[^]*?Корневой процесс завершён[^]*?<\/details>/,
  );
  expect(html).not.toMatch(/<details[^>]*\sopen/);
});

describe("RunTranscript: результат интеграции, а не успех обёртки", () => {
  it("оставляет malformed результат видимым, не переопределяя статус обёртки", async () => {
    const malformed = JSON.stringify({
      version: 1,
      invocationRef: "inv_fixture123",
      state: "FAILED",
      inputSHA256: "a".repeat(64),
      extra: "Данные",
    });
    const html = await render("invoke_integration", {}, "ru", malformed);
    const visibleHeader = (
      html.match(/<header[^>]*>[^]*?<\/header>/)?.[0] ?? ""
    ).split("<details")[0];
    expect(visibleHeader).toContain('data-state="SUCCEEDED"');
    expect(html).toContain("run-transcript__preview");
  });
  it("показывает ошибку вложенной интеграции в свёрнутой группе инструментов", async () => {
    const items: RunActivityItem[] = [
      "SUCCEEDED",
      "FAILED",
      "SUCCEEDED",
      "SUCCEEDED",
    ].map((state, index) => ({
      id: `tool_${String(index)}`,
      kind: "tool",
      historical: false,
      actor: "Сотрудник",
      occurredAt: "2026-10-04T10:00:00Z",
      execution: {
        runRef: "run_fixture",
        nodeRef: "nod_fixture",
        sessionRef: "ses_fixture",
        turnRef: "trn_fixture",
        turnNumber: 1,
        attempt: 1,
      },
      toolCall: {
        ref: `tcl_${String(index)}`,
        tool: "invoke_integration",
        state: "SUCCEEDED",
        durationMs: 10,
        safeParameters: {},
        auditRef: "aud_fixture",
        safeResult: JSON.stringify({
          version: 1,
          invocationRef: `inv_fixture000${String(index)}`,
          state,
          inputSHA256: "a".repeat(64),
        }),
      },
    }));
    const html = await renderToString(
      createSSRApp({
        render: () =>
          h(RunTranscript, { items, embedded: true, activeItemId: null }),
      }).use(i18n),
    );
    const summary =
      html.match(
        /class="run-transcript__tool-group"[^]*?<summary[^>]*>[^]*?<\/summary>/,
      )?.[0] ?? "";
    expect(summary).not.toContain("data-state=");
    expect(summary).not.toContain("Ошибок:");
    expect(html.slice(html.indexOf("</summary>"))).toContain(
      "status-badge--danger",
    );
    expect(items.every((item) => item.toolCall?.state === "SUCCEEDED")).toBe(
      true,
    );
  });
  it.each(["ru", "en"] as const)(
    "отделяет прошлую ошибку от завершённой или активной группы (%s)",
    async (locale) => {
      const previous = i18n.global.locale.value;
      i18n.global.locale.value = locale;
      try {
        const items: RunActivityItem[] = Array.from(
          { length: 12 },
          (_, index) => ({
            id: `group_${String(index)}`,
            kind: "tool",
            historical: false,
            actor: "Помощник",
            occurredAt: "2026-10-04T10:00:00Z",
            execution: {
              runRef: "run_group",
              nodeRef: "nod_group",
              sessionRef: "ses_group",
              turnRef: "trn_group",
              turnNumber: 1,
              attempt: 1,
            },
            toolCall: Object.assign(
              {
                ref: `tcl_group_${String(index)}`,
                tool: "get_configuration_catalog",
                state:
                  index === 0 ? ("FAILED" as const) : ("SUCCEEDED" as const),
                durationMs: 10,
                safeParameters: {},
                safeResult: "",
                auditRef: "aud_group",
              },
              {
                arguments: "RAW_COMMAND_SENTINEL",
                output: "RAW_OUTPUT_SENTINEL",
              },
            ),
          }),
        );
        const renderGroup = async (
          activeItemId: string | null,
          closedExecutionKeys: string[] = [],
        ) =>
          renderToString(
            createSSRApp({
              render: () =>
                h(RunTranscript, {
                  items,
                  embedded: true,
                  activeItemId,
                  closedExecutionKeys,
                }),
            }).use(i18n),
          );
        const groupSummary = (html: string) =>
          html.match(
            /class="run-transcript__tool-group"[^]*?<summary[^>]*>[^]*?<\/summary>/,
          )?.[0] ?? "";
        const html = await renderGroup(null);
        expect(groupSummary(html)).toContain(
          locale === "ru" ? "Вызовы инструментов: 12" : "Tool calls: 12",
        );
        expect(groupSummary(html)).not.toContain("data-state=");
        expect(groupSummary(html)).not.toContain("status-badge--danger");
        expect(html).toContain("status-badge--danger");
        expect(html).not.toContain("RAW_COMMAND_SENTINEL");
        expect(html).not.toContain("RAW_OUTPUT_SENTINEL");
        expect(groupSummary(await renderGroup("group_11"))).not.toContain(
          'data-state="COMPLETED"',
        );
        const last = items.at(-1);
        const execution = last?.execution;
        const scope = executionKey(execution);
        if (!last?.toolCall || !execution || !scope)
          throw new Error("Invalid tool group fixture");
        for (const state of [
          "SUCCEEDED",
          "FAILED",
          "WAITING_HUMAN",
          "CANCELLED",
          "RUNNING",
        ]) {
          const content = await renderToString(
            createSSRApp({
              render: () =>
                h(RunTranscript, {
                  items,
                  executionStates: new Map([[scope, state]]),
                }),
            }).use(i18n),
          );
          const header = groupSummary(content);
          if (state === "RUNNING") expect(header).toContain('role="status"');
          else
            expect(header).toContain(
              'data-state="' +
                (state === "SUCCEEDED" ? "COMPLETED" : state) +
                '"',
            );
        }
        last.toolCall.state = "RUNNING";
        const active = groupSummary(await renderGroup("group_11"));
        expect(active).toContain('role="status"');
        expect(active).not.toContain(
          locale === "ru" ? "Ошибок: 1" : "Errors: 1",
        );
        expect(active).not.toContain('data-state="COMPLETED"');
        expect(groupSummary(await renderGroup(null))).not.toContain(
          'role="status"',
        );
        expect(
          groupSummary(await renderGroup("group_11", [scope])),
        ).not.toContain('role="status"');
        last.execution = { ...execution, attempt: 2 };
        expect(groupSummary(await renderGroup("group_11"))).not.toContain(
          'data-state="COMPLETED"',
        );
        expect(
          items.filter((item) => item.toolCall?.state === "FAILED"),
        ).toHaveLength(1);
      } finally {
        i18n.global.locale.value = previous;
      }
    },
  );
  it.each(["ru", "en"] as const)(
    "показывает FAILED/REJECTED exact квитанции, не скрывая детали (%s)",
    async (locale) => {
      for (const tool of [
        "invoke_integration",
        "context7_resolve_library_id",
        "context7_query_docs",
      ]) {
        for (const state of ["FAILED", "REJECTED"] as const) {
          const receipt = JSON.stringify({
            version: 1,
            invocationRef: "inv_fixture123",
            state,
            inputSHA256: "a".repeat(64),
          });
          const html = await render(tool, {}, locale, receipt);
          const header =
            (html.match(/<header[^>]*>[^]*?<\/header>/)?.[0] ?? "").split(
              "<details",
            )[0] ?? "";
          expect(header).toContain(`data-state="${state}"`);
          expect(header).toContain("status-badge--danger");
          expect(header).not.toContain('data-state="SUCCEEDED"');
          expect(html).not.toContain("run-transcript__preview");
          expect(html).toContain(
            locale === "ru" ? "Идентификатор вызова" : "Invocation ID",
          );
          expect(html).toContain(
            locale === "ru" ? "SHA-256 входных данных" : "Input SHA-256",
          );
          expect(html).not.toMatch(/<details[^>]*\bopen\b/);
          expect(html).not.toMatch(
            /RAW_COMMAND_SENTINEL|RAW_OUTPUT_SENTINEL|HIDDEN_REASONING_SENTINEL/,
          );
        }
      }
    },
  );
});

describe("RunTranscript: компактные файлы результата", () => {
  const artifact: Artifact = {
    ref: "art_fixture_result",
    currentRevisionRef: "arv_fixture_result",
    version: 2,
    revision: 3,
    projectRef: "prj_fixture",
    runRef: "run_fixture",
    sessionRef: "ses_fixture",
    fileName: "result-fixture.md",
    mediaType: "text/markdown",
    sizeBytes: 1234,
    digest: `sha256:${"a".repeat(64)}`,
    scanState: "CLEAN",
    lifecycleState: "ACTIVE",
    source: "AGENT_RESULT",
    agentBindings: [],
    previewAvailable: true,
    createdAt: "2026-10-04T10:00:00Z",
    nextActions: ["DOWNLOAD"],
  };
  const execution = {
    runRef: "run_fixture",
    nodeRef: "node_fixture",
    sessionRef: "ses_fixture",
    turnRef: "turn_fixture",
    turnNumber: 2,
    attempt: 1,
  };
  async function fileHtml(
    nextArtifact: Artifact | undefined,
    locale: "ru" | "en" = "ru",
    embedded = true,
    historical = false,
    overrides: Partial<RunActivityItem> = {},
    conversation = false,
    debug = false,
  ): Promise<string> {
    const item: RunActivityItem = {
      id: "artifact-fixture",
      kind: "system",
      historical,
      actor: "Платформа",
      state: "SUCCEEDED",
      summary: "i18n:FILE_RESULT_AVAILABLE",
      progress: "DUPLICATE_ARTIFACT_PROGRESS",
      messageKind: "ARTIFACT",
      occurredAt: artifact.createdAt,
      eventType: "ARTIFACT_AVAILABLE",
      artifactRef: nextArtifact?.ref,
      artifact: nextArtifact,
      execution,
      ...overrides,
    };
    const previous = i18n.global.locale.value;
    i18n.global.locale.value = locale;
    try {
      const app = createSSRApp({
        render: () =>
          h(RunTranscript, { items: [item], embedded, conversation, debug }),
      });
      app.use(i18n);
      return await renderToString(app);
    } finally {
      i18n.global.locale.value = previous;
    }
  }

  it.each(["ru", "en"] as const)(
    "показывает имя, размер, scan status и доступное скачивание без повторов (%s)",
    async (locale) => {
      const before = structuredClone(artifact);
      const html = await fileHtml(artifact, locale);
      const details =
        /<details\b[^>]*class="run-file-event__details"[^>]*>([^]*?)<\/details>/.exec(
          html,
        );
      expect(details).not.toBeNull();
      const visible = html.replace(details?.[0] ?? "", "");
      expect(visible).toContain("result-fixture.md");
      expect(visible).toContain('class="result-file__text"');
      expect(visible).toContain(locale === "ru" ? "Проверен" : "Clean");
      expect(visible).toMatch(/1[,.]2/);
      expect(visible).toContain(
        `aria-label="${locale === "ru" ? "Скачать" : "Download"}: result-fixture.md"`,
      );
      expect(visible).not.toMatch(
        /<header|data-state="SUCCEEDED"|run-activity-item__icon|run-activity-item__message/,
      );
      expect(html).not.toMatch(
        /Файл результата доступен|FILE_RESULT_AVAILABLE|DUPLICATE_ARTIFACT_PROGRESS/,
      );
      expect(details?.[1]).toContain("text/markdown");
      expect(details?.[1]).toContain("v3");
      expect(details?.[1]).toContain(
        locale === "ru" ? "Ход 2 · попытка 1" : "Turn 2 · attempt 1",
      );
      expect(details?.[0]).not.toMatch(/<details[^>]*\bopen\b/);
      expect(html.match(/data-state="CLEAN"/g)).toHaveLength(1);
      expect(artifact).toEqual(before);
    },
  );

  it.each(["ru", "en"] as const)(
    "сворачивает exact служебную квитанцию, сохраняя download, metadata и tuple (%s)",
    async (locale) => {
      const receipt = {
        ...artifact,
        fileName: "workspace-write-result.json",
        mediaType: "application/json",
      };
      const before = structuredClone(receipt);
      const html = await fileHtml(receipt, locale);
      expect(html).toMatch(
        /<details[^>]*class="run-file-receipt"[^>]*><summary/,
      );
      expect(html).not.toMatch(/<details[^>]*\bopen\b/);
      expect(html).toContain(
        locale === "ru" ? "Служебная квитанция" : "Service receipt",
      );
      expect(html).toContain(
        `aria-label="${locale === "ru" ? "Скачать" : "Download"}: workspace-write-result.json"`,
      );
      expect(html).toContain("application/json");
      expect(html).toContain("v3");
      expect(html).toContain('data-turn-ref="turn_fixture"');
      expect(html).toContain('data-attempt="1"');
      const visible = html.replace(/<details[^>]*>[^]*?<\/details>/g, "");
      expect(visible).not.toContain("workspace-write-result.json");
      expect(receipt).toEqual(before);
    },
  );

  it.each([
    { scanState: "QUARANTINED" },
    { scanState: "FAILED" },
    { scanState: "PENDING" },
    { lifecycleState: "DELETED" },
    { nextActions: [] },
  ] satisfies Partial<Artifact>[])(
    "показывает имя недоступной версии без действия скачивания %o",
    async (patch) => {
      const file = { ...artifact, fileName: "result.md", ...patch };
      // В сообщении может быть старая версия со статусом проверки, отличным от текущего.
      const html = await fileHtml(file, "ru", true, false, {}, true, true);
      expect(html).toContain(file.fileName);
      expect(html).not.toContain('aria-label="Скачать: result.md"');
    },
  );

  it("открывает каталог вместо служебной сводки и сохраняет файл в отладке", async () => {
    const member = {
      ...artifact,
      folderPath: "Папка 1/Материалы",
      fileName: "result.md",
    };
    const html = await fileHtml(member, "ru", true, false, {}, true);
    expect(html).toContain("Скачать папку «Папка 1» в ZIP");
    expect(html).not.toContain("result.md");
    expect(await fileHtml(member, "ru", true, false, {}, true, true)).toContain(
      "result.md",
    );
    const denied = await fileHtml(
      { ...member, scanState: "QUARANTINED" },
      "ru",
      true,
      false,
      {},
      true,
    );
    expect(denied).toContain("result.md");
    expect(denied).not.toContain("Скачать папку");
  });

  it.each([
    ["workspace-write-result.json", "application/json"],
    ["result.md", "text/markdown"],
  ])(
    "в чате показывает служебный файл %s только в отладке",
    async (fileName, mediaType) => {
      const result = { ...artifact, fileName, mediaType };
      const chat = (overrides: Partial<RunActivityItem> = {}, debug = false) =>
        fileHtml(result, "ru", true, false, overrides, true, debug);
      expect(await chat()).not.toContain(fileName);
      expect(await chat({}, true)).toContain(fileName);
      for (const overrides of [
        { artifactRef: "art_other" },
        { artifactRef: undefined },
        { execution: undefined },
        { eventType: "TURN_COMPLETED" as const },
        { state: "FAILED" as const },
        { artifact: { ...result, source: "CONTROL_CENTER" as const } },
        { artifact: { ...result, scanState: "QUARANTINED" as const } },
        { artifact: { ...result, scanState: "FAILED" as const } },
        { artifact: { ...result, mediaType: "text/plain" } },
        { artifact: { ...result, sessionRef: "ses_other" } },
        { artifact: { ...result, runRef: "run_other" } },
      ])
        expect(await chat(overrides)).toContain(fileName);
    },
  );

  it.each([
    { source: "CONTROL_CENTER" },
    { source: "INTEGRATION_RESULT" },
    { fileName: "other-workspace-write-result.json" },
    { mediaType: "text/plain" },
    { scanState: "PENDING" },
    { scanState: "SCANNING" },
    { scanState: "QUARANTINED" },
    { scanState: "FAILED" },
    { runRef: "run_other" },
    { sessionRef: "ses_other" },
    { runRef: undefined },
    { sessionRef: undefined },
  ] satisfies Partial<Artifact>[])(
    "оставляет unmatched или небезопасную квитанцию видимой: %j",
    async (patch) => {
      const receipt = {
        ...artifact,
        fileName: "workspace-write-result.json",
        mediaType: "application/json",
        ...patch,
      };
      const html = await fileHtml(receipt);
      expect(html).not.toContain('class="run-file-receipt"');
      expect(html).toContain(receipt.fileName);
      expect(html).toContain(`data-state="${receipt.scanState}"`);
    },
  );

  it("не сворачивает квитанцию без exact execution", async () => {
    const html = await fileHtml(
      {
        ...artifact,
        fileName: "workspace-write-result.json",
        mediaType: "application/json",
      },
      "ru",
      true,
      false,
      { execution: undefined },
    );
    expect(html).not.toContain('class="run-file-receipt"');
    expect(html).toContain("workspace-write-result.json");
  });

  it.each([
    [true, false],
    [false, false],
    [true, true],
    [false, true],
  ])(
    "применяет общую строку в embedded=%s, historical=%s без потери execution tuple",
    async (embedded, historical) => {
      const html = await fileHtml(artifact, "ru", embedded, historical);
      expect(html).toContain("run-activity-item--file");
      expect(html).toContain('data-turn-ref="turn_fixture"');
      expect(html).toContain('data-attempt="1"');
      expect(html).toContain('class="icon-button result-file__download');
      expect(html).not.toContain("Файл результата доступен");
    },
  );

  it.each(["PENDING", "QUARANTINED", "FAILED"] as const)(
    "сохраняет серверный scan state %s и не выдаёт download без nextAction",
    async (scanState) => {
      const html = await fileHtml({ ...artifact, scanState, nextActions: [] });
      expect(html).toContain(`data-state="${scanState}"`);
      expect(html).not.toContain('data-state="CLEAN"');
      expect(html).not.toContain('class="icon-button result-file__download');
    },
  );

  it("сохраняет unavailable fallback без выдуманной file metadata", async () => {
    const html = await fileHtml(undefined);
    expect(html).toContain(i18n.global.t("runs.artifactUnavailable"));
    expect(html).not.toContain('class="run-file-event"');
    expect(html).not.toContain("result-fixture.md");
  });

  it("оставляет недоверенное имя текстом, а не active HTML", async () => {
    const html = await fileHtml({
      ...artifact,
      fileName: '<img src=x onerror="unexpected()">.md',
    });
    expect(html).toContain("&lt;img");
    expect(html).not.toContain("<img src=x");
    expect(html).toContain('class="result-file__name"');
  });
});

describe("RunTranscript: названия native инструментов", () => {
  it.each(["ru", "en"] as const)(
    "компактно локализует safe shell поля, оставляя provenance и lifecycle в закрытой диагностике (%s)",
    async (locale) => {
      const parameters = {
        action_count: 1,
        action_kinds: ["UNKNOWN"],
        cwd_scope: "WORKSPACE",
        exit_code: "ZERO",
        source: "UNIFIED_EXEC_STARTUP",
        codex_item_id: "item_fixture",
      };
      const before = structuredClone(parameters);
      const html = await render("CODEX_SHELL", parameters, locale, "COMPLETED");
      const diagnostic =
        /<details\b[^>]*class="run-native-tool__diagnostics"[^>]*>([^]*?)<\/details>/.exec(
          html,
        );
      expect(diagnostic).not.toBeNull();
      const useful = html.replace(diagnostic?.[0] ?? "", "");
      for (const text of locale === "ru"
        ? [
            "Количество действий",
            "Действия",
            "Не определено",
            "Рабочая папка",
            "Внутри рабочей папки",
            "Код завершения",
            "0 (успешно)",
            "Завершён",
          ]
        : [
            "Action count",
            "Actions",
            "Unspecified",
            "Working directory",
            "Inside workspace",
            "Exit code",
            "0 (successful)",
            "Succeeded",
          ])
        expect(useful).toContain(text);
      expect(diagnostic?.[1]).toContain(
        locale === "ru" ? "Технические сведения" : "Technical details",
      );
      expect(diagnostic?.[1]).toContain(
        locale === "ru" ? "Идентификатор Codex" : "Codex item identifier",
      );
      expect(diagnostic?.[1]).toContain(
        locale === "ru" ? "Источник" : "Source",
      );
      expect(diagnostic?.[1]).toContain("item_fixture");
      expect(diagnostic?.[1]).toContain("UNIFIED_EXEC_STARTUP");
      expect(diagnostic?.[1]).toContain("COMPLETED");
      expect(useful).not.toMatch(
        /CODEX_SHELL|item_fixture|UNIFIED_EXEC_STARTUP|COMPLETED|WORKSPACE|ZERO|UNKNOWN/,
      );
      expect(html).not.toMatch(/<details[^>]*\bopen\b/);
      expect(html).not.toMatch(
        /RAW_COMMAND_SENTINEL|RAW_OUTPUT_SENTINEL|HIDDEN_REASONING_SENTINEL/,
      );
      expect(parameters).toEqual(before);
    },
  );

  it("не скрывает ошибку и не выдумывает числовой ненулевой exit code", async () => {
    const html = await render(
      "CODEX_SHELL",
      {
        action_count: 2,
        action_kinds: ["READ", "SEARCH"],
        cwd_scope: "OUTSIDE_WORKSPACE",
        exit_code: "NONZERO",
        source: "AGENT",
      },
      "ru",
      "FAILED",
      "FAILED",
    );
    expect(html).toContain("чтение файлов");
    expect(html).toContain("поиск");
    expect(html).toContain("Вне рабочей папки");
    expect(html).toContain("Ненулевой (ошибка)");
    expect(html).toContain("Не удалось выполнить действие");
    expect(html).toContain('data-state="FAILED"');
  });

  it("сохраняет неизвестные безопасные поля и содержательный результат прежними viewers", async () => {
    const html = await render(
      "CODEX_SHELL",
      {
        cwd_scope: "FUTURE_SCOPE",
        action_kinds: ["FUTURE_ACTION"],
        future: {
          count: 3,
          note: "Безопасный результат",
          ref: "agt_fixture12345678",
        },
      },
      "ru",
      "Проверены 3 файла",
    );
    expect(html).toContain("FUTURE_SCOPE");
    expect(html).toContain("FUTURE_ACTION");
    expect(html).toContain("&quot;future&quot;");
    expect(html).toContain("Безопасный результат");
    expect(html).toContain("Проверены 3 файла");
    expect(html).toContain("run-transcript__preview");
    expect(html).not.toContain("agt_fixture12345678");
  });

  it("не снимает границу глубины redaction при выделении native параметра", async () => {
    const html = await render("CODEX_SHELL", {
      action_count: {
        one: { two: { three: { four: { five: "DEPTH_SENTINEL" } } } },
      },
      codex_item_id: "agt_fixture12345678",
    });
    expect(html).not.toMatch(/DEPTH_SENTINEL|agt_fixture12345678/);
  });

  it.each(["ru", "en"] as const)(
    "не дублирует native COMPLETED под локализованным статусом (%s)",
    async (locale) => {
      const html = await render("CODEX_SHELL", {}, locale, "COMPLETED");
      expect(title(html)).toBe(
        locale === "ru" ? "Работа в терминале" : "Terminal action",
      );
      expect(html).toContain('data-state="SUCCEEDED"');
      expect(html).toContain(locale === "ru" ? "Завершён" : "Succeeded");
      expect(html).not.toContain("run-transcript__preview");
      expect(html).toMatch(/<details[^>]*>[^]*?COMPLETED[^]*?<\/details>/);
      expect(html).not.toMatch(/<details[^>]*\bopen\b/);
      expect(html.replace(/<details[^>]*>[^]*?<\/details>/g, "")).not.toContain(
        "COMPLETED",
      );
      expect(html).not.toMatch(
        /RAW_COMMAND_SENTINEL|RAW_OUTPUT_SENTINEL|HIDDEN_REASONING_SENTINEL/,
      );
    },
  );

  it.each(["ru", "en"] as const)(
    "показывает завершённый web-вызов нейтрально, сохраняя machine state и details (%s)",
    async (locale) => {
      const html = await render(
        "CODEX_WEB_SEARCH",
        { action: "OPEN_PAGE", query_count: 1 },
        locale,
        "COMPLETED",
      );
      expect(html).toMatch(
        /class="status-badge status-badge--neutral" data-state="SUCCEEDED"/,
      );
      expect(html).toContain(locale === "ru" ? "Завершён" : "Completed");
      expect(html).not.toContain("status-badge--success");
      expect(html).not.toContain("Succeeded");
      expect(html).toContain("lucide-globe");
      expect(html).toContain("OPEN_PAGE");
      expect(html).toMatch(/<details[^>]*>[^]*?COMPLETED[^]*?<\/details>/);
      expect(html).not.toContain("run-transcript__preview");
      expect(html).not.toMatch(
        /RAW_COMMAND_SENTINEL|RAW_OUTPUT_SENTINEL|HIDDEN_REASONING_SENTINEL/,
      );
    },
  );

  it.each([
    ["CODEX_WEB_SEARCH", "FAILED", "FAILED", "danger"],
    ["CODEX_WEB_SEARCH", "RUNNING", "RUNNING", undefined],
    ["CODEX_SHELL", "COMPLETED", "SUCCEEDED", "success"],
    ["CODEX_WEB_SEARCH", "Содержательный результат", "SUCCEEDED", "success"],
  ] as const)(
    "не меняет другие статусы и результаты %s/%s/%s",
    async (tool, result, state, tone) => {
      const html = await render(tool, {}, "en", result, state);
      if (tone) expect(html).toContain(`status-badge--${tone}`);
      else expect(html).not.toContain('data-state="RUNNING"');
      expect(html).not.toMatch(
        /class="status-badge status-badge--neutral" data-state="SUCCEEDED"/,
      );
      expect(html).toContain(result);
      if (state === "RUNNING")
        expect(html).toContain("run-transcript__preview");
    },
  );

  it.each(["ru", "en"] as const)(
    "не повторяет native RUNNING только при видимом индикаторе работы (%s)",
    async (locale) => {
      const active = await render(
        "CODEX_SHELL",
        {},
        locale,
        "RUNNING",
        "RUNNING",
        true,
      );
      expect(active).toContain("run-transcript__work");
      expect(active).not.toContain("run-transcript__preview");
      expect(active).toMatch(/<details[^>]*>[^]*?RUNNING[^]*?<\/details>/);
      const inactive = await render(
        "CODEX_SHELL",
        {},
        locale,
        "RUNNING",
        "RUNNING",
      );
      expect(inactive).toContain("run-transcript__preview");
    },
  );

  it.each([
    ["CODEX_SHELL", "COMPLETED", "RUNNING"],
    ["CODEX_SHELL", "RUNNING", "SUCCEEDED"],
    ["CODEX_SHELL", "COMPLETED: найдено 4 файла", "SUCCEEDED"],
    ["CODEX_SHELL", "Изменений нет", "SUCCEEDED"],
    ["project_files.search", "COMPLETED", "SUCCEEDED"],
  ] as const)(
    "сохраняет содержательный/несовпадающий/не-native результат %s: %s",
    async (tool, result, state) => {
      const html = await render(tool, {}, "ru", result, state);
      expect(html).toContain("run-transcript__preview");
      expect(html).toContain(result);
    },
  );

  it.each([
    ["CODEX_SHELL", "Работа в терминале", "Terminal action"],
    ["CODEX_FILE_CHANGE", "Изменение файлов", "File changes"],
    ["CODEX_WEB_SEARCH", "Поиск в интернете", "Web search"],
    ["CODEX_DYNAMIC_TOOL", "Вызов инструмента", "Tool call"],
    ["CODEX_IMAGE_VIEW", "Просмотр изображения", "View image"],
    ["CODEX_IMAGE_GENERATION", "Создание изображения", "Generate image"],
    ["CODEX_SLEEP", "Ожидание", "Waiting"],
  ])(
    "локализует %s, сохраняя exact id только в деталях",
    async (tool, ru, en) => {
      for (const [locale, label] of [
        ["ru", ru],
        ["en", en],
      ] as const) {
        const html = await render(tool, {}, locale);
        expect(title(html)).toBe(label);
        expect(html).toMatch(new RegExp(`<code[^>]*>${tool}</code>`));
        expect(html).toMatch(/<details[^>]*><summary[^>]*>[^]*?<code[^>]*>/);
        expect(html).not.toMatch(
          /RAW_COMMAND_SENTINEL|RAW_OUTPUT_SENTINEL|HIDDEN_REASONING_SENTINEL/,
        );
      }
    },
  );

  it("показывает только закрытые безопасные shell actions без повторений", async () => {
    const params = {
      action_kinds: ["SEARCH", "READ", "LIST_FILES", "READ", "UNKNOWN"],
    };
    expect(title(await render("CODEX_SHELL", params))).toBe(
      "Работа в терминале · чтение файлов, список файлов, поиск",
    );
    expect(title(await render("CODEX_SHELL", params, "en"))).toBe(
      "Terminal action · read files, list files, search",
    );
    expect(title(await render("CODEX_SHELL", { action_kinds: "READ" }))).toBe(
      "Работа в терминале",
    );
  });

  it("показывает actual dynamic tool только из safe namespace/tool", async () => {
    expect(
      title(
        await render("CODEX_DYNAMIC_TOOL", {
          namespace: "workspace.tools",
          tool: "inspect",
        }),
      ),
    ).toBe("Вызов инструмента · workspace.tools.inspect");
    expect(
      title(await render("CODEX_DYNAMIC_TOOL", { tool: "inspect" }, "en")),
    ).toBe("Tool call · inspect");
    expect(
      title(
        await render("CODEX_DYNAMIC_TOOL", { namespace: "workspace.tools" }),
      ),
    ).toBe("Вызов инструмента");
    expect(
      title(
        await render("CODEX_DYNAMIC_TOOL", { tool: "inspect\nnot-a-label" }),
      ),
    ).toBe("Вызов инструмента");
  });

  it("не локализует неизвестные ids и обычные MCP names как native", async () => {
    expect(title(await render("project_files.search"))).toBe(
      "project_files.search",
    );
    expect(title(await render("CODEX_FUTURE_TOOL"))).toBe("CODEX_FUTURE_TOOL");
  });

  it.each([
    ["CODEX_SHELL", "lucide-terminal"],
    ["CODEX_FILE_CHANGE", "lucide-file-text"],
    ["CODEX_WEB_SEARCH", "lucide-globe"],
    ["CODEX_IMAGE_VIEW", "lucide-image"],
    ["CODEX_SLEEP", "lucide-clock"],
  ])(
    "показывает отдельный значок и компактные закрытые детали для %s",
    async (tool, icon) => {
      const html = await render(tool);
      expect(html).toContain(icon);
      expect(html).toContain("run-activity-item--compact");
      expect(html).not.toMatch(/<details[^>]*\bopen\b/);
      expect(html.match(/data-state="SUCCEEDED"/g)).toHaveLength(1);
    },
  );
});

describe("RunTranscript: managed инструменты", () => {
  it.each([
    ["op.4561657f86a58366", "Поиск в интернете", "Web search"],
    ["op.52f7ff1b17fb2b34", "Чтение веб-страницы", "Read web page"],
  ] as const)(
    "называет действие старой квитанции %s без догадок о поставщике",
    async (capability, ru, en) => {
      const receipt = JSON.stringify({
        version: 1,
        invocationRef: "inv_fixture123",
        state: "SUCCEEDED",
        inputSHA256: "a".repeat(64),
      });
      for (const locale of ["ru", "en"] as const) {
        for (const params of [{ capability_key: capability }, {}]) {
          const html = await render(
            "invoke_integration",
            params,
            locale,
            receipt,
            "SUCCEEDED",
            false,
            capability,
          );
          const label = locale === "ru" ? ru : en;
          expect(title(html)).toBe(label);
          expect(html).toContain(
            `aria-label="${locale === "ru" ? "Подробности" : "Details"}: ${label}"`,
          );
          expect(html).toContain(capability);
          expect(html).toContain("inv_fixture123");
          expect(html).toContain("a".repeat(64));
          expect(html).toContain(locale === "ru" ? "Версия" : "Version");
          expect(html).not.toMatch(
            /SearXNG|Crawl4AI|Bing|GET https|Результаты ·|Markdown ·/,
          );
          if (locale === "ru")
            expect(html).not.toMatch(/Version|Invocation Ref|Input SHA256/);
        }
      }
    },
  );

  it.each([
    ["op.4561657f86a58366", { capability_key: "op.52f7ff1b17fb2b34" }],
    ["op.4561657f86a58366", { operation: "openapi.op.52f7ff1b17fb2b34" }],
    ["op.4561657f86a58366.post", {}],
    [undefined, { capability_key: "op.4561657f86a58366" }],
  ] as const)(
    "не определяет операцию по частичному или противоречивому ключу %s",
    async (capability, params) => {
      const html = await render(
        "invoke_integration",
        params,
        "ru",
        "",
        "RUNNING",
        true,
        capability,
      );
      expect(title(html)).toMatch(/^Вызов интеграции/);
    },
  );

  it.each([
    ["run_workspace_tool", "Работа в терминале", "Terminal action"],
    ["read_workspace_file", "Чтение файла", "Read file"],
    ["write_workspace_file", "Запись файла", "Write file"],
    ["list_workspace_files", "Список файлов", "File list"],
    ["checkout_repository", "Получение репозитория", "Repository checkout"],
  ])(
    "подписывает прежнее действие рабочей области %s и сохраняет технические поля",
    async (tool, ru, en) => {
      for (const locale of ["ru", "en"] as const) {
        const params = {
          namespace: "workspace",
          tool,
          argument_count: 3,
          argument_shape: "OBJECT",
        };
        const html = await render(
          "CODEX_DYNAMIC_TOOL",
          params,
          locale,
          "COMPLETED",
        );
        expect(title(html)).toBe(locale === "ru" ? ru : en);
        expect(html).toContain(tool);
        expect(html).toContain("argument_count");
        expect(html).toContain("OBJECT");
        expect(html).not.toMatch(
          /Код завершения|Подготовлено к публикации|Exit code|Staged for publication/,
        );
        const other = await render(
          "CODEX_DYNAMIC_TOOL",
          { ...params, namespace: "other" },
          locale,
          "COMPLETED",
        );
        expect(title(other)).toContain("other." + tool);
      }
    },
  );

  it("оставляет исключение из маски run_* только имени инструмента рабочей области", async () => {
    const html = await render(
      "CODEX_DYNAMIC_TOOL",
      {
        namespace: "workspace",
        tool: "run_workspace_tool",
        reference: "run_workspace_tool",
        another: "run_workspace_tool_other",
      },
      "ru",
      "COMPLETED",
    );
    expect(html.match(/run_workspace_tool/g)).toHaveLength(1);
    expect(html).not.toContain("run_workspace_tool_other");
  });

  it.each(["ru", "en"] as const)(
    "называет действие интеграции по опубликованной capability, без input (%s)",
    async (locale) => {
      const capability = "github.repository.pull_requests.list";
      const html = await render(
        "invoke_integration",
        {
          capability_key: capability,
          connection_ref: "icn_fixture123",
          input: { command: "RAW_INPUT_SENTINEL" },
          displayName: "UNTRUSTED_NAME_SENTINEL",
        },
        locale,
        "",
        "RUNNING",
        true,
        capability,
      );
      const expected = `${locale === "ru" ? "Вызов интеграции" : "Integration call"} · ${capability}`;
      expect(title(html)).toBe(expected);
      expect(html).toContain(
        `aria-label="${locale === "ru" ? "Подробности" : "Details"}: ${expected}"`,
      );
      const compactHeader = (
        html.match(/<header[^>]*>[^]*?<\/header>/)?.[0] ?? ""
      ).split("<details")[0];
      expect(compactHeader).not.toMatch(
        /RAW_INPUT_SENTINEL|UNTRUSTED_NAME_SENTINEL|icn_fixture123/,
      );
      expect(html).not.toMatch(/<details[^>]*\bopen\b/);
    },
  );
  it.each([
    undefined,
    "",
    "github.read\nunsafe",
    "<script>unsafe</script>",
    "https://example.invalid/?token=sentinel",
    "a".repeat(161),
  ])(
    "не берёт название из input при невалидной capability %s",
    async (capabilityRef) => {
      const html = await render(
        "invoke_integration",
        {
          capability_key: "github.repository.read",
          operation: "UNTRUSTED_OPERATION",
        },
        "ru",
        "",
        "SUCCEEDED",
        false,
        capabilityRef,
      );
      expect(title(html)).toBe("Вызов интеграции");
    },
  );
  it.each(["ru", "en"] as const)(
    "сворачивает служебные сведения в одно доступное раскрытие внутри header (%s)",
    async (locale) => {
      const html = await render(
        "get_configuration_catalog",
        { catalogKind: "ROLE_ENVIRONMENTS" },
        locale,
        "get_configuration_catalog:completed",
      );
      const header = /<header[^>]*>([^]*?)<\/header>/.exec(html)?.[1] ?? "";
      const details =
        /<details[^>]*>([^]*?)<\/details>/.exec(header)?.[1] ?? "";
      expect(html.match(/<details\b/g)).toHaveLength(1);
      expect(html.match(/<summary\b/g)).toHaveLength(1);
      expect(header).toContain('data-state="SUCCEEDED"');
      expect(header).toContain("<time");
      expect(header).toContain("run-tool-event__details");
      expect(details).toContain(
        locale === "ru"
          ? 'aria-label="Подробности: Каталог окружений"'
          : 'aria-label="Details: Environment catalog"',
      );
      expect(details).toContain(
        locale === "ru" ? "Параметры вызова" : "Call parameters",
      );
      expect(details).toContain(
        locale === "ru" ? "Результат вызова" : "Call result",
      );
      const duration =
        locale === "ru" ? "Длительность: 10 мс" : "Duration: 10 ms";
      expect(details).toContain(duration);
      expect(
        header.replace(/<details[^>]*>[^]*?<\/details>/, ""),
      ).not.toContain(duration);
      expect(html).not.toMatch(/<details[^>]*\bopen\b/);
      expect(html).not.toContain("run-transcript__preview");
      expect(html).not.toMatch(
        /RAW_COMMAND_SENTINEL|RAW_OUTPUT_SENTINEL|HIDDEN_REASONING_SENTINEL/,
      );
    },
  );
  it("показывает отдельно выбранные и возвращённые схемы каталога", async () => {
    const receipt = {
      kind: "assistant_configuration_catalog",
      version: 1,
      availableOperationCount: 3,
      returnedOperationTypes: ["CREATE_WORKFLOW"],
    };
    const html = await render(
      "get_configuration_catalog",
      {
        catalogMode: "OPERATION_SCHEMAS",
        operationTypes: ["CREATE_WORKFLOW", "CREATE_AGENT"],
        rawPayload: "PRIVATE_CANARY",
      },
      "ru",
      JSON.stringify(receipt),
    );
    expect(html).toContain("Запрошенные схемы");
    expect(html).toContain("Полученные схемы");
    expect(html).toContain("CREATE_AGENT");
    expect(html).not.toContain("PRIVATE_CANARY");
    expect(html.match(/CREATE_WORKFLOW/g)).toHaveLength(2);
    expect(html).not.toContain("run-transcript__preview");

    const empty = await render(
      "get_configuration_catalog",
      { catalogMode: "OPERATION_SCHEMAS", operationTypes: ["CREATE_WORKFLOW"] },
      "ru",
      JSON.stringify({ ...receipt, returnedOperationTypes: [] }),
    );
    expect(empty).toContain("Список схем пуст");
    expect(empty).not.toContain("Полученные схемы");

    const unknown = await render(
      "get_configuration_catalog",
      { catalogMode: "INDEX" },
      "ru",
      JSON.stringify({
        ...receipt,
        returnedOperationTypes: ["PRIVATE_CANARY"],
      }),
    );
    expect(unknown).toContain("Индекс операций");
    expect(unknown).toContain("Сведения о результате недоступны");
    expect(unknown).not.toContain("PRIVATE_CANARY");

    const index = await render(
      "get_configuration_catalog",
      { catalogMode: "INDEX" },
      "en",
      JSON.stringify({ ...receipt, returnedOperationTypes: [] }),
    );
    expect(index).toContain("Operation index");
    expect(index).toMatch(/Available operations<\/dt><dd[^>]*>3<\/dd>/);
    expect(index).not.toContain("No schemas returned");

    const unsupported = await render(
      "get_configuration_catalog",
      { catalogMode: "FUTURE_MODE", rawPayload: "PRIVATE_CANARY" },
      "en",
      JSON.stringify({ ...receipt, rawPayload: "PRIVATE_CANARY" }),
    );
    expect(unsupported).toContain("Request type unavailable");
    expect(unsupported).toContain("Result details unavailable");
    expect(unsupported).not.toContain("PRIVATE_CANARY");

    const failed = await render(
      "get_configuration_catalog",
      { catalogMode: "OPERATION_SCHEMAS" },
      "ru",
      "TOOL_UNAVAILABLE",
      "FAILED",
    );
    expect(failed).toContain("Не удалось получить ответ каталога");
  });

  it("не добавляет длительность работающему инструменту и сохраняет содержательный preview вне деталей", async () => {
    const running = await render(
      "get_configuration_catalog",
      {},
      "ru",
      "",
      "RUNNING",
    );
    expect(running).not.toContain("Длительность:");
    expect(title(running)).toBe("Каталог настроек");
    const meaningful = await render(
      "get_configuration_catalog",
      {},
      "ru",
      "Доступны две модели",
    );
    expect(meaningful).toMatch(
      /<\/header>[^]*?run-transcript__preview[^]*?Доступны две модели/,
    );
  });
  it.each([
    "invoke_integration",
    "context7_resolve_library_id",
    "context7_query_docs",
  ])(
    "оставляет успешную машинную квитанцию %s только в закрытых деталях",
    async (tool) => {
      const receipt = JSON.stringify({
        version: 1,
        invocationRef: "inv_fixture123",
        state: "SUCCEEDED",
        inputSHA256: "a".repeat(64),
      });
      const html = await render(tool, {}, "ru", receipt);
      expect(html).not.toContain("run-transcript__preview");
      expect(html).toContain("Идентификатор вызова");
      expect(html).toContain("SHA-256 входных данных");
      expect(html).not.toMatch(/<details[^>]*\bopen\b/);
      expect(html).toMatch(
        /<details[^>]*><summary[^>]*>Подробности[^]*?Результат вызова[^]*?Идентификатор вызова/,
      );
    },
  );

  it("оставляет exact successful plan ref в деталях без дублирующего машинного preview", async () => {
    const html = await render(
      "propose_configuration_plan",
      {},
      "ru",
      "propose_configuration_plan:pln_fixtureplan123",
    );
    expect(title(html)).toBe("Настройки помощника");
    expect(html).not.toContain("run-transcript__preview");
    expect(html).toContain("propose_configuration_plan:—");
    expect(html).toContain("<details");
  });
  it.each([
    "propose_configuration_plan:pln_short",
    "propose_configuration_plan:run_fixtureplan123",
    "propose_configuration_plan:pln_fixtureplan123\nПроверьте настройки",
    "propose_configuration_plan:pln_fixtureplan123:Ошибка",
  ])(
    "сохраняет информативное или неподтверждённое описание %s",
    async (result) => {
      const html = await render("propose_configuration_plan", {}, "ru", result);
      expect(html).toContain("run-transcript__preview");
    },
  );
  it.each([
    ["get_configuration_catalog", "Каталог настроек", "Configuration catalog"],
    ["read_task_session", "Чтение истории сессии", "Session history"],
    ["get_workflow_catalog", "Каталог процессов", "Workflow catalog"],
    ["propose_configuration_plan", "Настройки помощника", "Assistant settings"],
    ["get_integration_catalog", "Каталог интеграций", "Integration catalog"],
    ["find_platform_resources", "Поиск ресурсов", "Resource search"],
    ["propose_assistant_metadata", "Название диалога", "Conversation title"],
    ["propose_run_metadata", "Описание запуска", "Run description"],
    ["delegate_agent", "Передача задания", "Task delegation"],
    ["invoke_integration", "Вызов интеграции", "Integration call"],
    [
      "get_workspace_policy",
      "Проверка правил рабочей области",
      "Workspace policy check",
    ],
    ["search_files", "Поиск файлов", "File search"],
    ["read_file", "Чтение файла", "File reading"],
    ["get_file_metadata", "Сведения о файле", "File information"],
    ["preview_file", "Просмотр файла", "File preview"],
    ["get_file_manifest", "Список файлов", "File list"],
    ["context7_resolve_library_id", "Поиск библиотеки", "Library search"],
    ["context7_query_docs", "Документация библиотеки", "Library documentation"],
  ])(
    "%s имеет понятное exact название и не повторяет completed в preview",
    async (tool, ru, en) => {
      for (const [locale, expected] of [
        ["ru", ru],
        ["en", en],
      ] as const) {
        const html = await render(tool, {}, locale, `${tool}:completed`);
        expect(title(html)).toBe(expected);
        expect(html).not.toContain(
          'class="safe-markdown run-transcript__preview"',
        );
        expect(html).toContain(`${tool}:completed`);
        expect(html).toMatch(new RegExp(`<code[^>]*>${tool}</code>`));
      }
    },
  );
  it.each([
    [
      "WORKFLOW_CATALOG_INPUT_INVALID",
      "исправьте запрос",
      "correct the request",
    ],
    ["WORKFLOW_CATALOG_PIN_CONFLICT", "исходный запуск", "original run"],
    [
      "WORKFLOW_CATALOG_ACCESS_UNAVAILABLE",
      "Проверьте права",
      "Check agent permissions",
    ],
    ["WORKFLOW_CATALOG_REQUEST_REJECTED", "указатель страницы", "page cursor"],
    [
      "WORKFLOW_CATALOG_READ_UNAVAILABLE",
      "доступность сервиса",
      "service availability",
    ],
    [
      "TOOL_UNAVAILABLE",
      "не запускайте процесс повторно",
      "avoid launching it again",
    ],
  ])("объясняет отказ каталога %s в истории", async (code, ru, en) => {
    for (const [locale, text] of [
      ["ru", ru],
      ["en", en],
    ] as const) {
      const html = await render(
        "get_workflow_catalog",
        {},
        locale,
        code,
        "FAILED",
      );
      expect(html).toContain(text);
      expect(html).toContain(code);
      expect(
        await render("read_file", {}, locale, code, "FAILED"),
      ).not.toContain(text);
    }
  });
  it("показывает исчерпание попыток только по подтверждённому признаку", async () => {
    for (const catalogBlocked of [true, false, "true"]) {
      const html = await render(
        "get_workflow_catalog",
        { catalogBlocked },
        "ru",
        "WORKFLOW_CATALOG_READ_UNAVAILABLE",
        "FAILED",
      );
      expect(html.includes("Повтор этого запроса остановлен")).toBe(
        catalogBlocked === true,
      );
    }
  });
  it.each(["read_file", "read_task_session", "get_workflow_catalog"])(
    "%s оставляет завершённую metadata-квитанцию только в закрытых деталях",
    async (tool) => {
      const receipt = JSON.stringify({
        version: 1,
        kind: "read_file_page",
        catalog_ref: "vfc_fixture123",
        catalog_digest: "a".repeat(64),
        source_digest: "sha256:" + "b".repeat(64),
        projection_sha256: "c".repeat(64),
        size_bytes: 149159,
        offset_bytes: 0,
        next_offset_bytes: 16384,
        eof: false,
      });
      for (const locale of ["ru", "en"] as const) {
        const html = await render(tool, {}, locale, receipt);
        expect(html).not.toContain("run-transcript__preview");
        expect(html).not.toMatch(/<details[^>]*\bopen\b/);
        const details = html.match(/<details[^>]*>[^]*?<\/details>/)?.[0];
        expect(details).toContain("vfc_fixture123");
        expect(details).toContain("a".repeat(64));
        expect(details).toContain("b".repeat(64));
        expect(details).toContain("c".repeat(64));
        expect(details).toContain("149159");
        expect(details).toContain("16384");
        if (tool === "read_file") {
          expect(details).toContain(
            locale === "ru" ? "В файле остались данные." : "More data remains",
          );
          expect(details).toContain(
            locale === "ru"
              ? "Технические сведения о чтении"
              : "Technical read details",
          );
        } else {
          expect(details).toContain(locale === "ru" ? "Нет" : "No");
        }
        expect(details).toMatch(new RegExp(`<code[^>]*>${tool}</code>`));
      }
      for (const state of ["RUNNING", "FAILED"] as const) {
        const html = await render(tool, {}, "ru", receipt, state, true);
        expect(html).toContain("run-transcript__preview");
        expect(html).toContain("vfc_fixture123");
      }
      expect(await render(tool, {}, "ru", "COMPLETED")).not.toContain(
        "run-transcript__preview",
      );
    },
  );
  it("различает конец, пустой файл и неподтверждённое чтение", async () => {
    const receipt = {
      kind: "read_file_page",
      version: 1,
      size_bytes: 803,
      offset_bytes: 793,
      next_offset_bytes: 803,
      eof: true,
    };
    const lastPage = await render(
      "read_file",
      {},
      "ru",
      JSON.stringify(receipt),
    );
    expect(lastPage).toContain("Прочитано 10 Б со смещения 793 Б.");
    expect(lastPage).toContain("Достигнут конец файла.");
    expect(lastPage).not.toContain("Ответ инструмента не сохранён.");
    const empty = await render(
      "read_file",
      {},
      "en",
      JSON.stringify({
        ...receipt,
        size_bytes: 0,
        offset_bytes: 0,
        next_offset_bytes: 0,
      }),
    );
    expect(empty).toContain("Read an empty file.");
    for (const candidate of [
      { ...receipt, version: 2 },
      { ...receipt, next_offset_bytes: 804 },
      { ...receipt, eof: false },
    ]) {
      const html = await render(
        "read_file",
        {},
        "ru",
        JSON.stringify(candidate),
      );
      expect(html).not.toContain("Достигнут конец файла.");
    }
    const rejected = await render(
      "read_file",
      {},
      "ru",
      "TOOL_UNAVAILABLE",
      "FAILED",
    );
    expect(rejected).toContain("TOOL_UNAVAILABLE");
    expect(rejected).not.toContain("Достигнут конец файла.");
  });
  it("сохраняет содержательный результат и unknown completed", async () => {
    const meaningful = await render(
      "get_configuration_catalog",
      {},
      "ru",
      "Доступны две модели",
    );
    expect(meaningful).toContain("run-transcript__preview");
    expect(meaningful).toContain("Доступны две модели");
    expect(
      await render("custom_lookup", {}, "ru", "custom_lookup:completed"),
    ).toContain("run-transcript__preview");
    expect(await render("custom_lookup", {}, "ru", '{"version":1}')).toContain(
      "run-transcript__preview",
    );
    expect(await render("read_file", {}, "ru", '{"broken":')).toContain(
      "run-transcript__preview",
    );
    expect(title(await render("tool\nunsafe"))).toBe("Вызов инструмента");
  });
  it.each([
    [
      "INTEGRATION_DEFINITIONS",
      "Каталог определений интеграций",
      "Integration definition catalog",
    ],
    ["ASSISTANTS", "Каталог помощников", "Assistant catalog"],
    [
      "RUNTIME_PROFILES",
      "Каталог профилей выполнения",
      "Runtime profile catalog",
    ],
    [
      "PROVIDER_ACCOUNTS",
      "Каталог учётных записей провайдера",
      "Provider account catalog",
    ],
    ["MODELS", "Каталог моделей", "Model catalog"],
    ["ROLE_IMAGE_RECIPES", "Каталог рецептов образов", "Image recipe catalog"],
    ["IMAGE_ARTIFACTS", "Каталог образов", "Image catalog"],
    ["ROLE_ENVIRONMENTS", "Каталог окружений", "Environment catalog"],
    ["CURRENT_CONFIGURATION", "Текущие настройки", "Current settings"],
  ])(
    "показывает закрытый вид каталога %s в компактной строке",
    async (catalogKind, ru, en) => {
      for (const [locale, expected] of [
        ["ru", ru],
        ["en", en],
      ] as const) {
        const html = await render(
          "get_configuration_catalog",
          { catalogKind },
          locale,
          "get_configuration_catalog:completed",
        );
        expect(title(html)).toBe(expected);
        expect(html).not.toContain("RAW_COMMAND_SENTINEL");
        expect(html).not.toContain("RAW_OUTPUT_SENTINEL");
        expect(html).not.toContain("HIDDEN_REASONING_SENTINEL");
        expect(html).not.toContain(
          'class="safe-markdown run-transcript__preview"',
        );
      }
    },
  );
  it.each([
    undefined,
    null,
    1,
    ["ROLE_ENVIRONMENTS"],
    {},
    "UNKNOWN_KIND",
    "role_environments",
    "ROLE_ENVIRONMENTS\nPRIVATE_SENTINEL",
    "__proto__",
  ])(
    "сохраняет общий заголовок для неизвестного вида каталога %j",
    async (catalogKind) => {
      expect(
        title(await render("get_configuration_catalog", { catalogKind })),
      ).toBe("Каталог настроек");
      expect(
        title(await render("get_configuration_catalog", { catalogKind }, "en")),
      ).toBe("Configuration catalog");
    },
  );
  it("не использует вид каталога в подписи другого инструмента", async () => {
    expect(
      title(
        await render("propose_configuration_plan", {
          catalogKind: "ROLE_ENVIRONMENTS",
        }),
      ),
    ).toBe("Настройки помощника");
    expect(
      title(
        await render("get_configuration_catalog", {
          assistant_configuration_catalog: { kind: "ROLE_ENVIRONMENTS" },
        }),
      ),
    ).toBe("Каталог настроек");
  });
});

describe("RunTranscript: безопасный runtime text", () => {
  it("показывает статус ошибки без служебного preview, а closed code только в закрытых деталях", async () => {
    for (const locale of ["ru", "en"] as const) {
      for (const code of ["TOOL_UNAVAILABLE", "FUTURE_TOOL_ERROR"]) {
        const html = await render(
          "get_configuration_catalog",
          {},
          locale,
          code,
          "FAILED",
        );
        expect(html).not.toContain("run-transcript__preview");
        expect(html).toMatch(
          new RegExp(`<details[^>]*><summary[^>]*>[^]*?${code}`),
        );
        expect(html).not.toMatch(/<details[^>]*\bopen\b/);
        expect(html.match(/data-state="FAILED"/g)).toHaveLength(1);
      }
    }
    const normal = await render(
      "get_configuration_catalog",
      {},
      "ru",
      "Не удалось прочитать выбранный файл",
      "FAILED",
    );
    expect(normal).toContain("Не удалось прочитать выбранный файл");
  });

  it("служебные этапы не создают пустую author/time шапку рядом с exact commentary или tool", async () => {
    const execution = {
      runRef: "run_exact",
      nodeRef: "nod_exact",
      sessionRef: "ses_exact",
      turnRef: "trn_exact",
      turnNumber: 1,
      attempt: 1,
    };
    const service: RunActivityItem = {
      id: "service",
      kind: "system",
      actor: "Системный помощник",
      occurredAt: "2026-10-04T10:00:00Z",
      historical: false,
      execution,
      eventType: "TURN_PROGRESS",
      messageKind: "STATE",
      state: "RUNNING",
      summary: "MODEL_REQUEST_RUNNING",
    };
    const comment: RunActivityItem = {
      ...service,
      id: "comment",
      kind: "agent",
      phase: "COMMENTARY",
      summary: "Проверяю настройки",
    };
    const tool: RunActivityItem = {
      ...service,
      id: "tool",
      kind: "tool",
      toolCall: {
        ref: "call_example",
        tool: "get_configuration_catalog",
        safeParameters: {},
        state: "SUCCEEDED",
        revision: 1,
        durationMs: 10,
        safeResult: "get_configuration_catalog:completed",
        auditRef: "aud_example",
      },
    };
    const renderItems = async (items: RunActivityItem[]) => {
      const app = createSSRApp({
        render: () =>
          h(RunTranscript, {
            items,
            embedded: true,
            activeItemId: items.at(-1)?.id ?? null,
          }),
      });
      app.use(i18n);
      return renderToString(app);
    };
    for (const semantic of [comment, tool]) {
      const html = await renderItems([service, semantic]);
      const serviceHtml =
        /<li[^>]*run-activity-item--service[^>]*>([^]*?)<\/article>/.exec(
          html,
        )?.[1];
      expect(serviceHtml).toBeDefined();
      expect(serviceHtml).not.toMatch(/<header\b|run-activity-item__icon/);
      expect(serviceHtml).toContain("run-transcript__service-history");
      expect(serviceHtml).toContain("Этапы выполнения: 1");
      expect(html.match(/<header\b/g)).toHaveLength(1);
    }
    const foreign = { ...comment, execution: { ...execution, attempt: 2 } };
    expect(
      (await renderItems([service, foreign])).match(/<header\b/g),
    ).toHaveLength(2);
    expect(
      (await renderItems([{ ...service, state: "FAILED" }, comment])).match(
        /<header\b/g,
      ),
    ).toHaveLength(2);
    expect(await renderItems([service])).toContain('role="status"');
    const source = readFileSync(
      new URL("./RunTranscript.vue", import.meta.url),
      "utf8",
    );
    expect(source).toMatch(
      /\.run-activity-item--service > article\s*\{\s*grid-column: 2;/,
    );
  });

  it.each(["ru", "en"] as const)(
    "локализует raw progress/failure в %s без второго fallback",
    async (locale) => {
      const items: RunActivityItem[] = [
        "WORKLOAD_SCHEDULED",
        "MODEL_REQUEST_RUNNING",
        "RUNTIME_PROVIDER_UNAVAILABLE",
      ].map((summary, index) => ({
        id: `evt_${String(index)}`,
        kind: "system",
        actor: "Помощник",
        summary,
        historical: false,
        occurredAt: "2026-10-04T10:00:00Z",
        messageKind: "STATE",
        state: index === 2 ? "FAILED" : "RUNNING",
        execution: {
          runRef: "run_exact",
          nodeRef: "nod_exact",
          sessionRef: "ses_exact",
          turnRef: "trn_exact",
          turnNumber: 1,
          attempt: 1,
        },
      }));
      const previous = i18n.global.locale.value;
      i18n.global.locale.value = locale;
      try {
        const app = createSSRApp({
          render: () => h(RunTranscript, { items, embedded: true }),
        });
        app.use(i18n);
        const html = await renderToString(app);
        expect(html).not.toMatch(
          /WORKLOAD_SCHEDULED|MODEL_REQUEST_RUNNING|RUNTIME_PROVIDER_UNAVAILABLE|runs\.runtimeProgress|unscopedHistory/,
        );
        expect(html).toContain(
          locale === "ru"
            ? "Подготовка и выполнение запроса к модели"
            : "Preparing and executing the model request",
        );
        expect(html).toContain(
          locale === "ru"
            ? "Не удалось завершить обмен с моделью"
            : "Communication with the model did not complete",
        );
        expect(html.match(/data-state="FAILED"/g)).toHaveLength(1);
      } finally {
        i18n.global.locale.value = previous;
      }
    },
  );
});

describe("RunTranscript: стороны сообщений", () => {
  const source = readFileSync(
    new URL("./RunTranscript.vue", import.meta.url),
    "utf8",
  );
  const styles = source.slice(source.indexOf("<style scoped>"));
  const rule = (selector: string) =>
    styles.slice(styles.indexOf(`\n${selector} {`) + 1).split("}")[0];

  it("показывает USER справа, COMMENTARY/FINAL, инструменты и статусы слева без изменения порядка", async () => {
    const items: RunActivityItem[] = [
      { id: "owner", kind: "initiator", phase: "USER", summary: "Мой запрос" },
      { id: "comment", kind: "agent", phase: "COMMENTARY", summary: "Работаю" },
      { id: "final", kind: "agent", phase: "FINAL", summary: "Готово" },
      { id: "tool", kind: "tool", summary: "Действие инструмента" },
      { id: "status", kind: "system", summary: "Статус" },
    ].map((item) => ({
      ...item,
      actor: "Автор",
      historical: false,
      occurredAt: "2026-10-04T10:00:00Z",
    })) as RunActivityItem[];
    const app = createSSRApp({
      render: () => h(RunTranscript, { items, embedded: true }),
    });
    app.use(i18n);
    const html = await renderToString(app);
    expect(
      [
        ...html.matchAll(
          /class="run-activity-item run-activity-item--([a-z]+)(?: [^"]*)?"/g,
        ),
      ].map((match) => match[1]),
    ).toEqual(["initiator", "agent", "agent", "tool", "system"]);
    expect(rule(".run-activity-item")).toContain("justify-self: start");
    expect(rule(".run-activity-item--initiator")).toContain(
      "justify-self: end",
    );
    expect(
      rule(".run-activity-item--initiator > .run-activity-item__icon"),
    ).toContain("grid-column: 2");
    expect(
      rule(".run-activity-item--initiator > .run-activity-item__content"),
    ).toContain("grid-column: 1");
  });

  it("ограничивает ширину реплик и групп инструментов и переносит длинный текст на узком экране", () => {
    expect(rule(".run-activity-item")).toContain("width: min(86%, 760px)");
    expect(rule(".run-activity-item")).toContain("min-width: 0");
    expect(rule(".run-activity-item__content")).toContain(
      "overflow-wrap: anywhere",
    );
    expect(styles).toMatch(
      /\.run-transcript__tool-group\s*\{[^}]*width: min\(96%, 1180px\)[^}]*justify-self: start/,
    );
    expect(styles.slice(styles.indexOf("@media (max-width: 720px)"))).toMatch(
      /\.run-activity-item\s*\{\s*width: 94%/,
    );
  });
});

describe("RunTranscript: компактная работа", () => {
  const execution = {
    runRef: "run_exact",
    nodeRef: "nod_exact",
    sessionRef: "ses_exact",
    turnRef: "trn_exact",
    turnNumber: 1,
    attempt: 1,
  };
  const timeout = "Истекло время выполнения запуска";
  function timeoutEvents(): RunEvent[] {
    const finishedAt = "2026-12-29T19:28:37.334291Z";
    const run = {
      ...runActivityFixture({
        activitySummary: timeout,
        lastEventSequence: 18,
      }),
      version: 4,
      state: "FAILED" as const,
      safeErrorCode: "RUNTIME_TIMEOUT",
      finishedAt,
    };
    const nodes = [
      ["AGENT_EXECUTION", "Подготовить черновик", "FAILED"],
      ["ROOT_PROCESS", "Учебный процесс", "FAILED"],
      ["AGENT_EXECUTION", "Выдать отчёт", "CANCELLED"],
    ] as const;
    return [14, 15, 16, 17, 18].map((sequence, index) => {
      const step = nodes[index];
      const node: RunNode | undefined = step && {
        ...runActivityNodeFixture(index === 0 ? "run_child" : run.ref),
        ref: "nod_" + String(sequence),
        type: step[0],
        displayName: step[1],
        state: step[2],
        safeErrorCode: run.safeErrorCode,
        finishedAt,
      };
      return {
        ref: "evt_" + String(sequence),
        runRef: run.ref,
        sequence,
        graphRevision: sequence + 3,
        run: {
          ...run,
          graphRevision: sequence + 3,
          lastEventSequence: sequence,
        },
        summary: timeout,
        messageKind: "STATE",
        runState: "FAILED",
        type: node ? "NODE_STATE_CHANGED" : "RUN_STATE_CHANGED",
        nodeRef: node?.ref,
        nodeState: node?.state,
        node,
        execution:
          node?.state === "FAILED"
            ? { ...execution, nodeRef: node.ref, runRef: node.runRef }
            : undefined,
        occurredAt: new Date(
          Date.parse(finishedAt) + 100 * index,
        ).toISOString(),
      };
    });
  }
  async function renderChat(
    events: RunEvent[],
    debug = false,
    workflow = true,
  ) {
    const items = buildRunTranscriptItems(events, { platform: "Kodex" });
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: "/", component: { render: () => null } }],
    });
    await router.push("/");
    return renderToString(
      createSSRApp({
        render: () =>
          h(RunTranscript, {
            items,
            conversation: true,
            workflow,
            chronological: true,
            debug,
          }),
      })
        .use(router)
        .use(i18n),
    );
  }
  it("после решения показывает результат точного вызова и сохраняет исходное ожидание в отладке", async () => {
    const invocationRef = "inv_fixture123";
    const call: RunEvent = {
      ref: "evt_tool_pending",
      type: "TOOL_CALL_RECORDED",
      messageKind: "TOOL_CALL",
      runRef: execution.runRef,
      nodeRef: execution.nodeRef,
      execution,
      run: {
        ...runActivityFixture({ activitySummary: "", lastEventSequence: 23 }),
        ref: execution.runRef,
      },
      summary: "",
      sequence: 20,
      graphRevision: 7,
      occurredAt: "2026-12-29T15:00:00Z",
      toolCall: {
        ref: "tcl_fixture123",
        tool: "invoke_integration",
        state: "SUCCEEDED",
        revision: 2,
        durationMs: 20,
        safeParameters: {},
        safeResult: JSON.stringify({
          version: 1,
          invocationRef,
          state: "WAITING_APPROVAL",
          inputSHA256: "a".repeat(64),
        }),
      },
    };
    const outcome: RunEvent = {
      ...call,
      ref: "evt_outcome",
      sequence: 23,
      graphRevision: 10,
      occurredAt: "2026-12-30T15:00:00Z",
      type: "TURN_PROGRESS",
      messageKind: "INTERMEDIATE_MESSAGE",
      toolCall: undefined,
      summary: "i18n:INTEGRATION_ACTION_SUCCEEDED",
      integrationInvocationRef: invocationRef,
    };
    const initial = JSON.stringify(call);
    const waiting = i18n.global.t("states.WAITING_HUMAN");
    expect(await renderChat([call], false, false)).toContain(waiting);
    for (const [summary, state] of [
      [outcome.summary, "SUCCEEDED"],
      ["i18n:INTEGRATION_ACTION_FAILED", "FAILED"],
      ["i18n:INTEGRATION_NOT_STARTED", "FAILED"],
      ["i18n:INTEGRATION_ACTION_OUTCOME_UNKNOWN", "NEEDS_ATTENTION"],
    ] as const) {
      const html = await renderChat(
        [{ ...outcome, summary }, call],
        false,
        false,
      );
      expect(html).not.toContain(waiting);
      expect(html).not.toContain("WAITING_APPROVAL");
      expect(html).toContain(i18n.global.t(`states.${state}`));
    }
    const debug = await renderChat([call, outcome], true, false);
    expect(debug).toContain(waiting);
    expect(
      buildRunTranscriptItems([call, outcome])[0]?.toolCall?.safeResult,
    ).toBe(call.toolCall?.safeResult);
    const uncertain = {
      ...outcome,
      ref: "evt_unknown",
      sequence: 22,
      summary: "i18n:INTEGRATION_ACTION_OUTCOME_UNKNOWN",
    };
    expect(
      await renderChat([call, uncertain, outcome], false, false),
    ).toContain(i18n.global.t("states.SUCCEEDED"));
    expect(
      await renderChat(
        [
          call,
          { ...uncertain, summary: "i18n:INTEGRATION_ACTION_FAILED" },
          outcome,
        ],
        false,
        false,
      ),
    ).toContain(waiting);
    expect(JSON.stringify(call)).toBe(initial);
    for (const mismatch of [
      { integrationInvocationRef: "inv_other123" },
      { integrationInvocationRef: undefined },
      { sequence: 19 },
      { execution: { ...execution, attempt: 2 } },
      { execution: { ...execution, turnRef: "trn_other" } },
      { runRef: "run_other" },
      { nodeRef: "nod_other" },
      { summary: "Сообщение пользователя" },
      { progress: "Дополнительная запись" },
    ]) {
      expect(
        await renderChat([call, { ...outcome, ...mismatch }], false, false),
      ).toContain(waiting);
    }
  });
  it("оставляет одну причину тайм-аута и раскрывает статусы трёх узлов, включая отменённый без исполнителя", async () => {
    const events = timeoutEvents();
    const html = await renderChat(events);
    expect(html.split(timeout).length - 1).toBe(1);
    const details = html.match(
      /<details class="run-transcript__failure-nodes"[^>]*>([\s\S]*?)<\/details>/u,
    )?.[1];
    expect(details).toContain("Затронутые узлы (3)");
    expect(details).toMatch(/Подготовить черновик.*Ошибка/u);
    expect(details).toMatch(/Учебный процесс.*Ошибка/u);
    expect(details).toMatch(/Выдать отчёт.*Отменён/u);
    const debug = await renderChat(events, true);
    expect(debug).not.toContain("run-transcript__failure-nodes");
    expect(debug.match(/class="run-activity-item__content"/gu)).toHaveLength(5);
  });
  it("не объединяет разные причины, редакции, независимые отказы или разрыв истории", async () => {
    const events = timeoutEvents();
    const [, root, dependent] = events;
    if (!root?.node || !dependent?.node) throw new Error("Missing test nodes");
    for (const change of [
      { summary: "Иная причина" },
      { runRef: "run_other", run: { ...root.run, ref: "run_other" } },
      { run: { ...root.run, version: 5 } },
      {
        run: {
          ...root.run,
          finishedAt: "2026-12-29T19:28:37.334292Z",
        },
      },
      {
        run: {
          ...root.run,
          safeErrorCode: "PROVIDER_UNAVAILABLE",
        },
      },
      {
        node: {
          ...root.node,
          safeErrorCode: "PROVIDER_UNAVAILABLE",
        },
      },
      { messageKind: "FINAL_MESSAGE" },
      { progress: "Отдельное пояснение" },
      { sequence: 34 },
      { graphRevision: 34 },
    ] satisfies Partial<RunEvent>[]) {
      const html = await renderChat(
        events.map((event) =>
          event === root ? { ...event, ...change } : event,
        ),
      );
      expect(html).not.toContain("run-transcript__failure-nodes");
      expect(html.match(/class="run-activity-item__content"/gu)).toHaveLength(
        5,
      );
    }
    const secondFailure: RunEvent = {
      ...dependent,
      nodeState: "FAILED",
      node: { ...dependent.node, state: "FAILED" },
    };
    const html = await renderChat(
      events.map((event) => (event === dependent ? secondFailure : event)),
    );
    expect(html.split(timeout).length - 1).toBe(5);
  });
  function progress(
    id: string,
    changes: Partial<RunActivityItem> = {},
  ): RunActivityItem {
    return {
      id,
      kind: "system",
      actor: "Kodex",
      summary: "MODEL_REQUEST_RUNNING",
      eventType: "TURN_PROGRESS",
      state: "RUNNING",
      historical: false,
      occurredAt: "2026-10-04T10:00:00Z",
      execution: { ...execution },
      sequence: 1,
      ...changes,
    };
  }
  async function transcript(
    items: RunActivityItem[],
    closedExecutionKeys: readonly string[] = [],
  ): Promise<string> {
    const app = createSSRApp({
      render: () =>
        h(RunTranscript, { items, embedded: true, closedExecutionKeys }),
    });
    app.use(i18n);
    return renderToString(app);
  }

  it("один отказ допуска для сотрудника, корня и запуска виден один раз в чате и целиком в отладке", async () => {
    const summary = "Изменились необходимые разрешения";
    const failure: Partial<RunActivityItem> = {
      summary,
      state: "FAILED",
      messageKind: "STATE",
      eventType: "NODE_STATE_CHANGED",
      graphFailure: { runRef: execution.runRef, version: 4 },
      executionSafeErrorCode: "RUNTIME_INPUT_INVALID",
    };
    const root = progress("root", {
      ...failure,
      execution: { ...execution, nodeRef: "nod_root" },
      executionNodeType: "ROOT_PROCESS",
    });
    const agent = progress("agent", {
      ...failure,
      executionNodeType: "AGENT_EXECUTION",
      actor: "Сотрудник",
    });
    const run = progress("run", {
      ...failure,
      eventType: "RUN_STATE_CHANGED",
      historical: true,
      execution: undefined,
      executionSafeErrorCode: undefined,
    });
    const render = async (items: RunActivityItem[], debug = false) =>
      renderToString(
        createSSRApp({
          render: () =>
            h(RunTranscript, {
              items,
              conversation: true,
              debug,
              chronological: true,
            }),
        }).use(i18n),
      );
    const items = [root, agent, run];
    const html = await render(items);
    expect(html.split(summary)).toHaveLength(2);
    expect(html).toContain("Сотрудник");
    expect(
      (await render(items, true)).match(/class="run-activity-item__content"/g),
    ).toHaveLength(3);
    expect((await render([agent, root])).split(summary)).toHaveLength(2);
    expect((await render([run])).split(summary)).toHaveLength(2);
    for (const other of [
      { ...run, graphFailure: { runRef: "run_other", version: 4 } },
      { ...run, graphFailure: { runRef: execution.runRef, version: 5 } },
      { ...root, execution: { ...execution, attempt: 2 } },
      { ...root, executionSafeErrorCode: undefined },
      {
        ...agent,
        id: "another",
        execution: { ...execution, nodeRef: "nod_another" },
      },
    ])
      expect((await render([agent, other])).split(summary)).toHaveLength(3);
    expect(
      await render([agent, { ...run, summary: "Сбой соединения" }]),
    ).toContain("Сбой соединения");
  });

  it("убирает верхнюю подсказку только при видимом индикаторе того же запуска", async () => {
    const text = "Исполнитель готовит рабочую область.";
    const item = progress("workspace", {
      messageKind: "INTERMEDIATE_MESSAGE",
      summary: text,
      preparationKey: "serverMessages.WORKLOAD_PREPARING_WORKSPACE",
    });
    async function renderNotice(runRef: string, following = true) {
      const app = createSSRApp({
        render: () =>
          h(RunTranscript, {
            items: [item],
            conversation: true,
            chronological: true,
            launchNotice: { runRef, text },
            readingPosition: { following, limit: 50, offset: 0 },
          }),
      }).use(i18n);
      return renderToString(app);
    }
    const current = await renderNotice(execution.runRef);
    expect(current.split(text)).toHaveLength(2);
    expect(current).not.toContain("run-transcript__launch-notice");
    expect(await renderNotice("run_other")).toContain(
      "run-transcript__launch-notice",
    );
    expect(await renderNotice(execution.runRef, false)).toContain(
      "run-transcript__launch-notice",
    );
  });

  it("показывает локализованную подготовку один раз, сохраняя дополнительные сведения", async () => {
    const label = "Исполнитель готовит рабочую область.";
    const html = await transcript([
      progress("workspace", {
        messageKind: "INTERMEDIATE_MESSAGE",
        summary: label,
        progress: "Проверка доступности диска",
        preparationKey: "serverMessages.WORKLOAD_PREPARING_WORKSPACE",
      }),
    ]);
    expect(html.split(label)).toHaveLength(2);
    expect(html).toContain("Проверка доступности диска");
  });

  it("показывает один доступный индикатор с тремя точками, этапы закрыты по умолчанию", async () => {
    const html = await transcript([
      progress("start", { eventType: "TURN_STARTED" }),
      progress("schedule", { summary: "WORKLOAD_SCHEDULED" }),
      progress("model"),
    ]);
    expect(html.match(/class="run-activity-item /g)).toHaveLength(1);
    expect(html.match(/role="status"/g)).toHaveLength(1);
    expect(html.match(/<i[^>]*>/g)).toHaveLength(3);
    expect(html).toContain('aria-hidden="true"');
    expect(html).toContain('class="run-transcript__service-history"');
    expect(html).not.toMatch(/<details[^>]*\bopen\b/);
    expect(html).not.toContain('data-state="RUNNING"');
    const header = html.match(/<header[^>]*>([^]*?)<\/header>/)?.[1] ?? "";
    expect(header).not.toMatch(/#1|Ход 1|попытка 1/);
  });

  it.each(["ru", "en"] as const)(
    "сохраняет самостоятельный успешный результат интеграции в компактных details (%s)",
    async (locale) => {
      const previous = i18n.global.locale.value;
      i18n.global.locale.value = locale;
      try {
        for (const summary of [
          "i18n:INTEGRATION_ACTION_SUCCEEDED",
          i18n.global.t("serverMessages.INTEGRATION_ACTION_SUCCEEDED"),
        ]) {
          const item = progress("integration-success", {
            messageKind: "INTERMEDIATE_MESSAGE",
            summary,
            integrationInvocationRef: "inv_fixture123",
          });
          const key = executionKey(item.execution);
          if (!key) throw new Error("Missing synthetic execution key");
          const html = await transcript([item], [key]);
          expect(html.match(/class="run-activity-item /g)).toHaveLength(1);
          expect(html).toContain("run-activity-item--service");
          expect(html).toContain("run-transcript__service-history");
          expect(html).toContain(
            i18n.global.t("serverMessages.INTEGRATION_ACTION_SUCCEEDED"),
          );
          expect(html).toContain('data-turn-ref="trn_exact"');
          expect(html).toContain('data-attempt="1"');
          expect(html).not.toContain("<header");
          expect(html).not.toContain('class="run-transcript__execution"');
          expect(html).not.toContain('class="run-activity-item__message"');
          expect(html).not.toMatch(/<details[^>]*\bopen\b/);
          expect(item.summary).toBe(summary);
        }
      } finally {
        i18n.global.locale.value = previous;
      }
    },
  );

  it("не сворачивает неизвестный/failed исход, полезный текст, сообщения и записи без exact pins", async () => {
    const success = progress("integration-result", {
      messageKind: "INTERMEDIATE_MESSAGE",
      summary: "i18n:INTEGRATION_ACTION_SUCCEEDED",
      integrationInvocationRef: "inv_fixture123",
    });
    const key = executionKey(success.execution);
    if (!key) throw new Error("Missing synthetic execution key");
    for (const changes of [
      { summary: "i18n:INTEGRATION_ACTION_FAILED" },
      { summary: "i18n:INTEGRATION_ACTION_OUTCOME_UNKNOWN" },
      { summary: "i18n:INTEGRATION_ADMISSION_BLOCKED" },
      { summary: "i18n:INTEGRATION_NOT_STARTED" },
      { summary: "Действие интеграции выполнено успешно. Важный результат" },
      { state: "FAILED" as const },
      { state: "CANCELLED" as const },
      { execution: undefined, historical: true },
      { execution: { ...execution, attempt: 0 } },
      { integrationInvocationRef: undefined },
      { integrationInvocationRef: "inv_short" },
      { progress: "Важный результат" },
      { phase: "COMMENTARY" as const, kind: "agent" as const },
      { eventType: "TOOL_CALL_RECORDED" as const },
      { messageKind: "TOOL_CALL" as const },
      { artifactRef: "art_fixture123" },
    ]) {
      const html = await transcript([{ ...success, ...changes }], [key]);
      expect(html).toContain("<header");
      expect(html).not.toContain("run-transcript__service-history");
    }
  });

  it("не объединяет compact success с соседним tool без совпадающего invocation pin", async () => {
    const success = progress("integration-success", {
      messageKind: "INTERMEDIATE_MESSAGE",
      summary: "Действие интеграции выполнено успешно",
      integrationInvocationRef: "inv_fixture123",
    });
    const tool = progress("integration-tool", {
      kind: "tool",
      eventType: "TOOL_CALL_RECORDED",
      messageKind: "TOOL_CALL",
      summary: undefined,
      toolCall: {
        ref: "tcl_fixture123",
        tool: "invoke_integration",
        state: "SUCCEEDED",
        revision: 2,
        durationMs: 10,
        safeParameters: {},
        safeResult: JSON.stringify({
          version: 1,
          invocationRef: "inv_fixture123",
          state: "SUCCEEDED",
          inputSHA256: "a".repeat(64),
        }),
        auditRef: "aud_fixture123",
      },
    });
    const html = await transcript([success, tool]);
    expect(html.match(/class="run-activity-item /g)).toHaveLength(2);
    expect(html.match(/<header\b/g)).toHaveLength(1);
    expect(html).toContain("run-transcript__service-history");
    expect(html).toContain("Вызов интеграции");
    expect(html).not.toContain('class="run-transcript__execution"');
    expect(html).not.toContain('role="status"');
    expect(success).not.toHaveProperty("serviceHistory");
    expect(tool.integrationInvocationRef).toBeUndefined();
  });

  it("переносит работу на последнюю COMMENTARY, сохраняя полный FINAL и единственную terminal ошибку", async () => {
    const comment = progress("comment", {
      kind: "agent",
      phase: "COMMENTARY",
      summary: "Проверяю " + "длинный текст ".repeat(30),
    });
    const items = [progress("start"), comment];
    const html = await transcript(items);
    expect(html.match(/role="status"/g)).toHaveLength(1);
    expect(html).toMatch(/data-phase="COMMENTARY"[^]*?role="status"/);
    expect(html).toContain("run-activity-item__message--commentary");
    expect(html).toContain('aria-expanded="false"');
    const failed = await transcript([
      ...items,
      progress("failure", {
        eventType: "TURN_COMPLETED",
        messageKind: "FINAL_MESSAGE",
        state: "FAILED",
        summary: "RUNTIME_PROVIDER_UNAVAILABLE",
      }),
      progress("state", {
        eventType: "RUN_STATE_CHANGED",
        state: "FAILED",
        summary: "RUNTIME_PROVIDER_UNAVAILABLE",
      }),
    ]);
    expect(failed).not.toContain('role="status"');
    expect(failed.match(/data-state="FAILED"/g)).toHaveLength(1);
    const complete = await transcript([
      ...items,
      progress("final", {
        kind: "agent",
        phase: "FINAL",
        state: "SUCCEEDED",
        summary: "Итог " + "полный текст ".repeat(30),
      }),
    ]);
    expect(complete).not.toContain('role="status"');
    expect(complete).not.toMatch(
      /data-phase="FINAL"[^]*?run-activity-item__message--collapsed/,
    );
  });

  it("старую историю оставляет отдельной без технического баннера", async () => {
    const html = await transcript([
      progress("old", { execution: undefined, historical: true }),
    ]);
    expect(html).not.toContain('role="status"');
    expect(html).not.toMatch(
      /Служебная история без точной|Эти записи не объединяются|runs\.unscopedHistory/,
    );
    expect(html).toContain("run-transcript__historical");
  });

  it("actual INTERMEDIATE этапы с локализованным summary не возвращают отдельные progress cards", async () => {
    const items = [
      progress("start", {
        eventType: "TURN_STARTED",
        messageKind: "STATE",
        summary: "Выполняется",
      }),
      progress("schedule", {
        messageKind: "INTERMEDIATE_MESSAGE",
        summary: "Запуск передан исполнителю",
        serviceProgressCode: "WORKLOAD_SCHEDULED",
      }),
      progress("model", {
        messageKind: "INTERMEDIATE_MESSAGE",
        summary: "Подготовка и выполнение запроса к модели",
        serviceProgressCode: "MODEL_REQUEST_RUNNING",
      }),
    ];
    const html = await transcript(items);
    expect(html.match(/class="run-activity-item /g)).toHaveLength(1);
    expect(html.match(/role="status"/g)).toHaveLength(1);
    expect(html).not.toContain('class="run-transcript__execution"');
    expect(html).toContain("Этапы выполнения: 3");
  });

  it("closed exact receipt убирает dots до terminal event, не подавляя соседний running ход", async () => {
    const current = progress("current");
    const key = executionKey(current.execution);
    if (!key) throw new Error("Missing synthetic execution key");
    const html = await transcript([current], [key]);
    expect(html).not.toContain('role="status"');
    expect(html).toContain("run-transcript__service-history");
    const other = progress("other", {
      execution: {
        ...execution,
        runRef: "run_parallel",
        turnRef: "trn_parallel",
        turnNumber: 2,
      },
    });
    const parallel = await transcript([current, other], [key]);
    expect(parallel.match(/role="status"/g)).toHaveLength(1);
    expect(parallel).toContain('data-turn-ref="trn_parallel"');
  });

  it("завершённый tool не показывает Working рядом с badge и не зажигает старые service dots", async () => {
    const html = await transcript([
      progress("service"),
      progress("tool", {
        kind: "tool",
        toolCall: {
          ref: "call_exact",
          tool: "get_configuration_catalog",
          safeParameters: {},
          state: "SUCCEEDED",
          revision: 2,
          durationMs: 10,
          safeResult: "get_configuration_catalog:completed",
          auditRef: "audit_exact",
        },
      }),
    ]);
    expect(html).not.toContain('role="status"');
    expect(html.match(/data-state="SUCCEEDED"/g)).toHaveLength(1);
    expect(html).toContain("Каталог настроек");
    expect(html).not.toContain("run-transcript__preview");
  });

  it.each(["ru", "en"] as const)(
    "FAILED FINAL локализует exact machinecode в %s, не переписывая published user/commentary/success",
    async (locale) => {
      const previous = i18n.global.locale.value;
      i18n.global.locale.value = locale;
      try {
        for (const code of [
          "PROVIDER_RESULT_UNVERIFIABLE",
          "PROVIDER_RESULT_UNKNOWN",
          "PROVIDER_AUTHENTICATION_REQUIRED",
          "PROVIDER_USAGE_LIMIT_EXCEEDED",
          "PROVIDER_OVERLOADED",
          "PROVIDER_POLICY_DENIED",
          "RUNTIME_CONFIGURATION_STALE",
          "RUNTIME_PROVIDER_UNAVAILABLE",
        ]) {
          const html = await transcript([
            progress("failed", {
              kind: "agent",
              phase: "FINAL",
              state: "FAILED",
              summary: `i18n:${code}`,
            }),
          ]);
          expect(html).toContain(i18n.global.t(`serverMessages.${code}`));
          expect(html).not.toContain(code);
          expect(html).not.toContain('role="status"');
        }
        const code = "PROVIDER_RESULT_UNVERIFIABLE";
        for (const item of [
          progress("user", { kind: "initiator", phase: "USER", summary: code }),
          progress("comment", {
            kind: "agent",
            phase: "COMMENTARY",
            summary: code,
          }),
          progress("success", {
            kind: "agent",
            phase: "FINAL",
            state: "SUCCEEDED",
            summary: code,
          }),
          progress("prose", {
            kind: "agent",
            phase: "FINAL",
            state: "FAILED",
            summary: `Модель объяснила код ${code}`,
          }),
        ]) {
          expect(await transcript([item])).toContain(item.summary);
        }
      } finally {
        i18n.global.locale.value = previous;
      }
    },
  );

  it("пустой completed progress не создаёт отдельную строку: этапы остаются details полного FINAL", async () => {
    const html = await transcript([
      progress("start"),
      progress("model"),
      progress("final", {
        kind: "agent",
        phase: "FINAL",
        state: "SUCCEEDED",
        summary: "Готово\n\nПолный результат",
      }),
    ]);
    expect(html.match(/class="run-activity-item /g)).toHaveLength(1);
    expect(html).toContain('data-phase="FINAL"');
    expect(html).toContain("Полный результат");
    expect(html).toContain("Этапы выполнения: 2");
    expect(html).not.toContain("run-activity-item--compact");
    expect(html).not.toContain("run-activity-item--service");
    expect(html).not.toMatch(/<details[^>]*\bopen\b/);
    expect(html).not.toContain('role="status"');
  });

  it("закрытые служебные этапы без semantic сообщения не получают пустую author/time шапку", async () => {
    const scope = executionKey(execution);
    if (!scope) throw new Error("Synthetic execution scope is missing");
    const html = await transcript(
      [progress("start"), progress("model")],
      [scope],
    );
    expect(html).not.toMatch(/<header\b|run-activity-item__icon/);
    expect(html).toContain("Этапы выполнения: 2");
    expect(html).not.toContain('role="status"');
  });

  it("показывает одну primary отмену exact node/intermediate, сохраняя commentary и unbound историю", async () => {
    const html = await transcript([
      progress("start"),
      progress("comment", {
        kind: "agent",
        phase: "COMMENTARY",
        summary: "Проверяю настройки",
      }),
      progress("cancel-node", {
        eventType: "NODE_STATE_CHANGED",
        messageKind: "STATE",
        state: "CANCELLED",
        summary: "Шаг выполнения отменён",
        serviceCancellationCode: "RUN_NODE_CANCELLED",
      }),
      progress("cancel-intermediate", {
        eventType: "TURN_PROGRESS",
        messageKind: "INTERMEDIATE_MESSAGE",
        state: "CANCELLED",
        summary: "Запуск отменён",
        serviceCancellationCode: "RUN_CANCELLED",
      }),
      progress("unbound-run-cancel", {
        historical: true,
        execution: undefined,
        eventType: "RUN_STATE_CHANGED",
        messageKind: "STATE",
        state: "CANCELLED",
        summary: "Запуск отменён",
        serviceCancellationCode: "RUN_CANCELLED",
      }),
    ]);
    const primary = html.replace(/<details\b[^]*?<\/details>/g, "");
    expect(primary.match(/Запуск отменён/g)).toHaveLength(1);
    expect(primary).not.toContain("Шаг выполнения отменён");
    expect(primary).toContain("Проверяю настройки");
    expect(html).toContain("Шаг выполнения отменён");
    expect(html).toContain("Этапы выполнения: 3");
    expect(html).toContain("Этапы выполнения: 1");
    expect(html.match(/Запуск отменён/g)).toHaveLength(3);
    expect(html).not.toMatch(/<details[^>]*\bopen\b/);
  });
  it.each(["ru", "en"] as const)(
    "actual no-message SYSTEM TURN_COMPLETED failed summary локализуется в %s",
    async (locale) => {
      const previous = i18n.global.locale.value;
      i18n.global.locale.value = locale;
      try {
        const html = await transcript([
          progress("failed", {
            eventType: "TURN_COMPLETED",
            messageKind: "FINAL_MESSAGE",
            state: "FAILED",
            summary: "PROVIDER_RESULT_UNVERIFIABLE",
          }),
        ]);
        expect(html).toContain(
          i18n.global.t("serverMessages.PROVIDER_RESULT_UNVERIFIABLE"),
        );
        expect(html).not.toContain("PROVIDER_RESULT_UNVERIFIABLE");
        expect(html.match(/data-state="FAILED"/g)).toHaveLength(1);
        expect(html).not.toContain('role="status"');
      } finally {
        i18n.global.locale.value = previous;
      }
    },
  );

  it("навигация к последнему сообщению не утверждает наличие новых сообщений", () => {
    const source = readFileSync(
      new URL("./RunTranscript.vue", import.meta.url),
      "utf8",
    );
    const button = source.match(
      /<button\s+v-if="!following && !embedded"[^]*?<\/button>/,
    )?.[0];
    expect(button).toContain(`:aria-label="$t('runs.jumpToLatestMessage')"`);
    expect(button).toContain(`:title="$t('runs.jumpToLatestMessage')"`);
    expect(button).toContain("<ArrowDown");
    expect(button).not.toContain("runs.newMessages");
    expect(button).toContain('@click="latest"');
    expect(button).toContain('v-if="!following && !embedded"');
    const messages = i18n.global.messages.value;
    expect(messages.ru.runs.jumpToLatestMessage).toBe("К последнему сообщению");
    expect(messages.en.runs.jumpToLatestMessage).toBe("Jump to latest message");
  });

  it("сохраняет анимацию и отключает её при reduced motion, tool preview ограничен", () => {
    const source = readFileSync(
      new URL("./RunTranscript.vue", import.meta.url),
      "utf8",
    );
    expect(source).toContain("@keyframes transcript-working");
    expect(source).toMatch(
      /@media \(prefers-reduced-motion: reduce\)[^]*?animation: none/,
    );
    expect(source).toMatch(
      /\.run-transcript__preview\s*\{[^}]*-webkit-line-clamp: 2/,
    );
    expect(source).toMatch(
      /\.run-activity-item--compact > article\s*\{[^}]*padding: 6px 10px/,
    );
  });
});

it.each(["READY", "UNKNOWN_OUTCOME"])(
  "читабельно показывает owner admission block для %s",
  async (state) => {
    const receipt = JSON.stringify({
      version: 1,
      invocationRef: "inv_fixture123",
      state,
      inputSHA256: "a".repeat(64),
      admissionBlocked: true,
      admissionBlockReason: "CURRENT_ADMISSION_DENIED",
    });
    for (const locale of ["ru", "en"] as const) {
      const html = await render("invoke_integration", {}, locale, receipt);
      const previous = i18n.global.locale.value;
      i18n.global.locale.value = locale;
      try {
        expect(html).toContain(
          i18n.global.t("serverMessages.INTEGRATION_ADMISSION_BLOCKED"),
        );
        expect(html).toContain(i18n.global.t("states.NEEDS_ATTENTION"));
      } finally {
        i18n.global.locale.value = previous;
      }
      expect(html).not.toContain("RAW_OUTPUT_SENTINEL");
      expect(html).not.toContain("HIDDEN_REASONING_SENTINEL");
    }
  },
);

it.each(["read_public_web", "list_files", "get_integration_catalog"])(
  "%s отличает ожидание результата от отсутствия записи в истории",
  async (tool) => {
    for (const [locale, pending, missing] of [
      ["ru", "Ожидаем ответ инструмента.", "Ответ инструмента не сохранён."],
      ["en", "Waiting for the tool response.", "No tool response was saved."],
    ] as const) {
      const active = await render(tool, {}, locale, "", "RUNNING", true);
      expect(active).not.toContain(missing);
      expect(active).toContain(pending);
      const completed = await render(tool, {}, locale);
      expect(completed).not.toContain(pending);
      expect(completed).toContain(missing);
    }
  },
);

it("показывает веб-адрес, отдельный поиск, формат и размер без раскрытия технических полей", async () => {
  const html = await render(
    "read_public_web",
    {
      method: "GET",
      url: "https://example.org/find",
      search: "сводка расходов",
      extra: "HIDDEN_DETAILS",
    },
    "ru",
    "text/html · 125 B",
  );
  const visible = html.replace(/<details[^>]*>[^]*?<\/details>/g, "");
  expect(title(html)).toContain("Чтение веб-страницы");
  expect(visible).toContain("GET https://example.org/find");
  expect(visible).toContain("Поиск · сводка расходов");
  expect(visible).toContain("text/html · 125 байт");
  expect(html).toContain("В истории доступна только сводка");
  expect(html).not.toContain("HIDDEN_DETAILS");
  expect(html).not.toContain('href="https://example.org');
});
it("показывает фактическую схему HTTP и текст страницы без активной разметки", async () => {
  const html = await render(
    "read_public_web",
    {
      method: "GET",
      url: "http://example.org/doc",
      userActivity: {
        response: "Данные <i>только текст</i>",
        originalBytes: 39,
      },
    },
    "ru",
    "text/html · 88 B",
  );
  expect(html).toContain("GET http://example.org/doc");
  expect(html).not.toContain("В истории доступна только сводка");
  expect(html).toContain("Данные &lt;i&gt;только текст&lt;/i&gt;");
  expect(html).not.toContain('href="http://example.org');
});

it("скрывает недопустимые параметры и произвольный ответ для веб-чтения", async () => {
  const html = await render(
    "read_public_web",
    {
      method: "GET",
      url: "https://example.org/find?token=NOT_FOR_OUTPUT",
      search: "NOT_FOR_OUTPUT",
    },
    "en",
    "PUBLIC_WEB_DENIED",
    "FAILED",
  );
  expect(html).toContain("Access policy denied this request.");
  for (const locale of ["ru", "en"] as const) {
    const code = "PUBLIC_WEB_TEXT_TOO_LARGE";
    const oversized = await render(
      "read_public_web",
      { method: "GET", userActivity: { error: code } },
      locale,
      code,
      "FAILED",
    );
    expect(oversized).toContain(locale === "ru" ? "32 КиБ" : "32 KiB");
    expect(oversized).not.toContain(code);
  }
  expect(html).not.toContain("NOT_FOR_OUTPUT");
  const malformed = await render(
    "read_public_web",
    { method: "GET", url: "https://example.org/" },
    "ru",
    "NOT_FOR_OUTPUT",
  );
  expect(malformed).not.toContain("NOT_FOR_OUTPUT");
});

describe("Проверенные действия сотрудника в обычной переписке", () => {
  const execution = {
    runRef: "run_activity",
    nodeRef: "nod_activity",
    turnRef: "trn_activity",
    sessionRef: "ses_activity",
    turnNumber: 1,
    attempt: 1,
  };
  function activity(
    id: string,
    tool: string,
    safeParameters: Record<string, unknown>,
    capabilityRef?: string,
  ): RunActivityItem {
    return {
      id,
      kind: "tool",
      actor: "Сотрудник",
      historical: false,
      eventType: "TOOL_CALL_RECORDED",
      messageKind: "TOOL_CALL",
      occurredAt: "2026-12-17T12:05:00Z",
      execution,
      toolCall: {
        ref: id,
        tool,
        revision: 2,
        state: "SUCCEEDED",
        durationMs: 345,
        safeParameters,
        capabilityRef,
        safeResult: capabilityRef
          ? JSON.stringify({
              version: 1,
              invocationRef: "inv_fixture123",
              state: "SUCCEEDED",
              inputSHA256: "b".repeat(64),
            })
          : "COMPLETED",
      },
    };
  }
  function search(key: string, fields: Record<string, unknown>) {
    return activity(
      "tcl_" + key,
      "invoke_integration",
      {
        capability_key: key,
        connection_ref: "icn_fixture123",
        searchActivity: {
          grantVersion: "1",
          connectionVersion: "2",
          ...fields,
        },
      },
      key,
    );
  }
  function workspace(tool: string, fields: Record<string, unknown>) {
    return activity("tcl_" + tool, "CODEX_DYNAMIC_TOOL", {
      namespace: "workspace",
      tool,
      argument_count: 4,
      argument_shape: "OBJECT",
      workspaceActivity: fields,
    });
  }
  async function chat(items: RunActivityItem[]) {
    return renderToString(
      createSSRApp({
        render: () =>
          h(RunTranscript, {
            items,
            conversation: true,
            debug: false,
            activeItemId: null,
          }),
      }).use(i18n),
    );
  }
  it("не меняет размер группы и не показывает технические поля до подтверждения доступа", async () => {
    const calls = [
      "delegate_agent",
      "get_workspace_policy",
      "get_execution_snapshot",
      "propose_run_metadata",
    ].map((tool) =>
      activity("tcl_" + tool, tool, {
        activityRefreshing: true,
        previous: "NEVER",
      }),
    );
    const html = await chat(calls);
    expect(html).toContain("Вызовы инструментов: 4");
    expect(html).toContain("Подробности скрыты до подтверждения доступа");
    expect(html).not.toMatch(/NEVER|activityRefreshing/);
  });
  it("объясняет ошибки интеграции и терминала без кодов производителя", async () => {
    const html = await chat([
      activity("tcl_search", "invoke_integration", {
        userActivity: { error: "INTEGRATION_RESPONSE_INVALID" },
      }),
      activity("tcl_shell", "CODEX_DYNAMIC_TOOL", {
        userActivity: { error: "managed workspace command is unavailable" },
      }),
      activity("tcl_archive", "CODEX_DYNAMIC_TOOL", {
        userActivity: {
          error:
            "Installation failed. Some archive URLs were blocked. Check the additional archive domains and web permissions.",
        },
      }),
      activity("tcl_package", "CODEX_DYNAMIC_TOOL", {
        userActivity: {
          error:
            "Installation failed. Check the package version, registry access and dependencies.",
        },
      }),
    ]);
    expect(html).toContain("Интеграция вернула некорректный ответ");
    expect(html).toContain("Команда недоступна");
    expect(html).toContain("дополнительные домены архивов");
    expect(html).toContain("версию пакета, доступ к реестру");
    expect(html).not.toMatch(
      /INTEGRATION_RESPONSE_INVALID|managed workspace command|Installation failed/,
    );
  });
  it("показывает вывод, ошибки и полученный текст как текст без отладки", async () => {
    const command = workspace("run_workspace_tool", { exitCode: 7 });
    if (!command.toolCall) throw new Error("Missing synthetic call");
    command.toolCall.safeParameters.userActivity = {
      request: "python3 -c print(42) · work/docs",
      stdout: "42",
      stderr: "warning on line 3",
      truncated: true,
    };
    const html = await chat([
      command,
      activity("tcl_read", "read_public_web", {
        method: "GET",
        url: "https://example.org/news",
        userActivity: { response: "<script>blocked()</script>" },
      }),
      activity("tcl_delegate", "delegate_agent", {
        userActivity: {
          request: "Подготовить отчёт",
          response: "Передано",
          error: "Bearer NEVER",
        },
      }),
    ]);
    for (const text of [
      "python3 -c print(42)",
      "stdout",
      "stderr",
      "warning on line 3",
      "Показана только часть ответа",
      "&lt;script&gt;blocked()",
      "Подготовить отчёт",
      "Передано",
    ])
      expect(html).toContain(text);
    expect(html).toContain("Часть данных скрыта");
    expect(html).not.toMatch(/<script>|NEVER|userActivity/);
  });
  it("отличает скрытое при сохранении значение от пустого и не предлагает копировать одну маску", async () => {
    const masked = await chat([
      activity("tcl_read", "read_public_web", {
        method: "GET",
        url: "https://example.org/news",
        userActivity: { response: "•••", originalBytes: 3500 },
      }),
    ]);
    expect(masked).toContain("Содержимое скрыто при сохранении истории");
    expect(masked).not.toContain("Копировать");
    expect(masked).not.toContain("Ответ инструмента не сохранён");
    const mixed = await chat([
      activity("tcl_cmd", "CODEX_DYNAMIC_TOOL", {
        userActivity: { stdout: "start\n•••\nend", stderr: "" },
      }),
    ]);
    expect(mixed).toContain("Часть данных скрыта");
    expect(mixed).toContain("start\n•••\nend");
    expect(mixed).toContain("Копировать");
    expect(mixed).toContain("stderr\nПусто");
  });
  it("показывает доступные источники до обрезанного JSON и позволяет скопировать их отдельно", async () => {
    const item = search("op.4561657f86a58366", {
      search: "Протокол HTTP",
      resultCount: 2,
      sources: [{ url: "https://example.org/article", engine: "yandex" }],
    });
    if (!item.toolCall) throw new Error("Missing synthetic call");
    item.toolCall.safeParameters.userActivity = {
      request: '{"q":"HTTP"}',
      response: '[{"title":"fragment',
      truncated: true,
      originalBytes: 5080,
    };
    const html = await chat([item]);
    expect(html).toContain("Доступно ссылок: 1 из 2");
    expect(html).toContain("Скопировать сводку поиска");
    expect(html).toContain("Сохранённый фрагмент ответа");
    expect(html).toContain("fragment");
    expect(html.indexOf("https://example.org/article")).toBeLessThan(
      html.indexOf("fragment"),
    );
    expect(html).not.toContain('href="https://example.org');
    item.toolCall.safeParameters.activityRestricted = true;
    const restricted = await chat([item]);
    expect(restricted).not.toMatch(
      /fragment|example\.org|Протокол HTTP|Скопировать сводку поиска/,
    );
  });
  it("оставляет действия и параметры внутри раскрытия даже при группировке", async () => {
    const html = await chat([
      search("op.4561657f86a58366", {
        search: "Что такое орбита",
        engines: "bing",
        language: "ru-RU",
        page: 1,
        format: "json",
        resultCount: 12,
        unresponsiveCount: 1,
        sources: [
          {
            url: "https://example.org/article",
            engine: "bing",
            snippet: "NEVER",
          },
          { url: "https://example.org/?token=NEVER" },
          ...Array.from({ length: 6 }, (_, index) => ({
            url: `https://example.org/item-${String(index)}`,
          })),
        ],
      }),
      search("op.52f7ff1b17fb2b34", {
        url: "https://example.org/article",
        format: "raw",
        bytes: 711,
        markdown: "NEVER",
      }),
      workspace("run_workspace_tool", {
        command: "python3",
        argv: ["convert.py", "image.png", "…"],
        directory: "work/docs",
        timeoutSeconds: 40,
        exitCode: 0,
        outputBytes: 516,
        truncated: true,
        output: "NEVER",
      }),
      workspace("write_workspace_file", {
        sourcePath: "work/table.csv",
        path: "outbox/table.csv",
        status: "STAGED",
        text: "NEVER",
      }),
      workspace("read_workspace_file", {
        path: "work/test.txt",
        offsetBytes: 5,
        bytes: 46,
        more: true,
      }),
      workspace("list_workspace_files", {
        path: "work/test",
        files: 2,
        more: false,
      }),
    ]);
    expect(html).toContain("run-transcript__tool-group");
    for (const expected of [
      "Что такое орбита",
      "Bing · ru-RU · Страница 1 · JSON",
      "Результаты · 12",
      "Не ответили поисковые системы · 1",
      "Bing · https://example.org/article",
      "https://example.org/item-5",
      "Доступно ссылок: 7 из 12",
      "Чтение страницы через Crawl4AI",
      "GET https://example.org/article",
      "Markdown · 711 байт",
      "python3 convert.py image.png …",
      "Рабочая папка · work/docs",
      "Лимит времени · 40 с",
      "Код завершения · 0",
      "Вывод · 516 байт · сокращён",
      "work/table.csv → outbox/table.csv",
      "Подготовлено к публикации",
      "Смещение · 5 байт",
      "46 байт",
      "Есть продолжение",
      "Записи · 2",
      "345",
    ])
      expect(html).toContain(expected);
    expect(html).not.toMatch(
      /NEVER|href="https:\/\/example.org|inputSHA256|searchActivity|workspaceActivity|<details\b[^>]*\bopen\b/,
    );
  });
  it("не выводит контекст другого инструмента, старые параметры, секреты и ложное завершение", async () => {
    const current = workspace("run_workspace_tool", {
      command: "bash",
      argv: ["-lc", "--token=NEVER"],
      directory: "work/.env",
      exitCode: 0,
      outputBytes: 50,
    });
    if (!current.toolCall) throw new Error("Missing synthetic tool");
    Object.assign(current.toolCall, {
      revision: 1,
      state: "RUNNING",
      safeResult: "",
    });
    const html = await chat([
      current,
      search("op.52f7ff1b17fb2b34", {
        url: "https://example.org/?token=NEVER",
        secret: "NEVER",
      }),
      search("unknown", { search: "NEVER" }),
      activity("old", "CODEX_DYNAMIC_TOOL", {
        namespace: "workspace",
        tool: "write_workspace_file",
        argument_count: 3,
        argument_shape: "OBJECT",
      }),
    ]);
    expect(html).toContain("bash -lc …");
    expect(html).not.toMatch(
      /NEVER|Код завершения|Вывод ·|\.env|Подготовлено к публикации/,
    );
  });
  it("различает ошибку интеграции, таймаут команды и локальную запись", async () => {
    const call = search("op.4561657f86a58366", {
      search: "Погода",
      error: "INTEGRATION_RATE_LIMITED",
      resultCount: 13,
    });
    const timedOut = workspace("run_workspace_tool", {
      command: "bash",
      argv: [],
      status: "TIMED_OUT",
      exitCode: -1,
    });
    if (!call.toolCall || !timedOut.toolCall)
      throw new Error("Missing synthetic call");
    call.toolCall.safeResult = call.toolCall.safeResult.replace(
      "SUCCEEDED",
      "FAILED",
    );
    Object.assign(timedOut.toolCall, { state: "FAILED", safeResult: "FAILED" });
    const html = await chat([
      call,
      timedOut,
      workspace("write_workspace_file", { path: "work/notes.txt" }),
    ]);
    expect(html).toContain(
      i18n.global.t("serverMessages.INTEGRATION_RATE_LIMITED"),
    );
    expect(html).toContain("Истёк лимит времени");
    expect(html).toContain("work/notes.txt");
    expect(html).not.toMatch(
      /Результаты · 13|Код завершения · -1|Подготовлено к публикации/,
    );
  });
});
