import { renderToString } from "@vue/server-renderer";
import { createSSRApp, h } from "vue";
import { describe, expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import type { PromptTemplatePreview } from "@/shared/api/generated/openapi/types.gen";
import TaskMessageHelp from "./TaskMessageHelp.vue";
import {
  contextEstimate,
  instructionSize,
  insertTask,
  taskMarker,
  taskPosition,
} from "./task-message";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

describe("Первое сообщение в инструкциях", () => {
  it("различает предел подстановки, команды помощника и число символов поля", () => {
    const text = "Я".repeat(32768);
    expect(instructionSize(text, "plan").valid).toBe(true);
    expect(instructionSize(text + "!", "plan")).toMatchObject({
      valid: false,
      bytes: 65537,
      byteLimit: 65536,
    });
    expect(instructionSize(text + "!", "agent").valid).toBe(true);
    expect(instructionSize("a".repeat(65537), "agent").valid).toBe(false);
    expect(instructionSize("a".repeat(65537), "template").valid).toBe(true);
    expect(instructionSize("🙂".repeat(25000), "agent").valid).toBe(true);
    expect(instructionSize("🙂".repeat(25000) + "!", "template").valid).toBe(
      false,
    );
  });
  it("объясняет превышение объёма плана до отправки", async () => {
    const app = createSSRApp({
      render: () =>
        h(TaskMessageHelp, {
          source: "Я".repeat(32768) + taskMarker,
          disabled: false,
          limitKind: "plan",
        }),
    });
    app.use(i18n);
    const html = (await renderToString(app)).replace(/\s/g, " ");
    expect(html).toContain("65 552");
    expect(html).toContain("65 536");
    expect(html).toContain("Сократите");
    expect(html).toContain('role="alert"');
  });
  it.each([
    "{{task_message}}",
    "{{- task_message -}}",
    "{{/* {{task_message}} */}}{{task_message}}",
    '{{printf "}} task_message"}} {{task_message}}',
    "{{if .project}}A{{end}} {{task_message}}",
  ])("одна безусловная вставка %s", (source) => {
    expect(taskPosition("Заголовок\n" + source)).toMatchObject({
      valid: true,
      line: 2,
    });
  });
  it.each([
    "",
    "{{/* {{task_message}} */}}",
    "{{if .project}}{{task_message}}{{end}}",
    "{{range .list}}{{task_message}}{{end}}",
    "{{task_message}}{{task_message}}",
    "{{task_message | printf}}",
    "{{$x := task_message}}",
    "{{task_message}} {{.task}}",
    '{{slot "PURPOSE"}} {{task_message}}',
    "{{task_message}} {{.task.id}}",
  ])("исключает %s", (source) => {
    expect(taskPosition(source).valid).toBe(false);
  });
  it("добавляет или заменяет только один маркер", () => {
    expect(insertTask("Инструкция")).toBe("Инструкция\n\n" + taskMarker);
    expect(insertTask('до {{slot "PURPOSE"}} после')).toBe(
      "до " + taskMarker + " после",
    );
    expect(insertTask("{{.task}}")).toBe(taskMarker);
    expect(insertTask('до {{-  slot "PURPOSE"  -}} после')).toBe(
      "до {{-  task_message  -}} после",
    );
    expect(insertTask(taskMarker)).toBe(taskMarker);
    expect(insertTask(taskMarker + taskMarker)).toBe(taskMarker + taskMarker);
    expect(contextEstimate("я🙂!")).toEqual({ bytes: 7, tokens: 3 });
  });
  it.each([
    ["Указание {{.task}}", false, true],
    ["Указание без позиции", false, true],
    ["Указание {{.task}}", true, false],
    ["{{if .project}}{{.task}}{{end}}", false, false],
    [taskMarker, false, false],
  ] as const)(
    "перенос опубликованной версии %s, запрет %s",
    async (source, disabled, allowed) => {
      const app = createSSRApp({
        render: () =>
          h(TaskMessageHelp, { source, disabled, publishedSource: true }),
      });
      app.use(i18n);
      const html = await renderToString(app);
      expect(html.includes("Подготовить новую версию")).toBe(allowed);
      expect(html.includes("Исходная версия останется в истории")).toBe(
        allowed,
      );
    },
  );
  it("показывает поля из проекции сервера без раскрытия содержимого", async () => {
    const preview = {
      serviceTemplateRevision: "revision-example",
      exampleVariables: ["exampleField"],
      dependencies: [{ path: "liveField", stability: "TURN_LIVE" }],
      sections: [
        { slot: "PURPOSE", source: "PLATFORM", content: "PRIVATE_PROMPT" },
      ],
    } as unknown as PromptTemplatePreview;
    const app = createSSRApp({
      render: () =>
        h(TaskMessageHelp, { source: taskMarker, disabled: false, preview }),
    });
    app.use(i18n);
    const html = await renderToString(app);
    for (const text of [
      "exampleField",
      "liveField",
      "revision-example",
      taskMarker,
    ])
      expect(html).toContain(text);
    expect(html).not.toContain("PRIVATE_PROMPT");
  });
});
