import { renderToString } from "@vue/server-renderer";
import { createSSRApp, h } from "vue";
import { describe, expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import type { PromptTemplatePreview } from "@/shared/api/generated/openapi/types.gen";
import TaskMessageHelp from "./TaskMessageHelp.vue";
import {
  contextEstimate,
  insertTask,
  taskMarker,
  taskPosition,
} from "./task-message";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

describe("Первое сообщение в инструкциях", () => {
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
    expect(insertTask(taskMarker)).toBe(taskMarker);
    expect(insertTask(taskMarker + taskMarker)).toBe(taskMarker + taskMarker);
    expect(contextEstimate("я🙂!")).toEqual({ bytes: 7, tokens: 3 });
  });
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
