import { describe, expect, it } from "vitest";

import {
  agentRuntimeOptions,
  isAgentDraftComplete,
  resolveAgentRuntimeRef,
} from "@/features/platform/agent-form";

describe("agent form", () => {
  const complete = {
    name: "Аналитик продаж",
    purpose: "Квалифицировать входящие обращения",
    roleDescription: "Проверяет факты и отмечает допущения",
    initialInstructions:
      "Отвечай по-русски и не выдумывай данные\n{{task_message}}",
    runtimeRef: "runtime_standard",
  };

  it("разрешает отправку полностью заполненной формы", () => {
    expect(isAgentDraftComplete(complete)).toBe(true);
  });

  it("предупреждает о превышении объёма команды до сохранения плана", () => {
    const draft = {
      ...complete,
      initialInstructions: "Я".repeat(32768) + "{{task_message}}",
    };
    expect(isAgentDraftComplete(draft)).toBe(true);
    expect(isAgentDraftComplete(draft, true)).toBe(false);
  });

  it.each(Object.keys(complete) as Array<keyof typeof complete>)(
    "не отправляет форму без поля %s",
    (field) => {
      expect(isAgentDraftComplete({ ...complete, [field]: "   " })).toBe(false);
    },
  );

  it("соблюдает границы штатной формы и серверной инструкции", () => {
    expect(isAgentDraftComplete({ ...complete, name: "n".repeat(121) })).toBe(
      false,
    );
    expect(
      isAgentDraftComplete({ ...complete, purpose: "p".repeat(1001) }),
    ).toBe(false);
    expect(
      isAgentDraftComplete({ ...complete, roleDescription: "r".repeat(1001) }),
    ).toBe(false);
    expect(
      isAgentDraftComplete({ ...complete, initialInstructions: "short" }),
    ).toBe(false);
  });

  it.each([
    "Текст без явного места для задания",
    "{{task_message}}{{task_message}}",
    "{{if .agent.name}}{{task_message}}{{end}}",
    "я".repeat(50000) + "{{task_message}}",
  ])(
    "отклоняет некорректный шаблон или превышение лимита UTF-8",
    (initialInstructions) => {
      expect(isAgentDraftComplete({ ...complete, initialInstructions })).toBe(
        false,
      );
    },
  );

  it("выбирает первый runtime после поздней загрузки каталога", () => {
    expect(resolveAgentRuntimeRef("", [])).toBe("");
    expect(resolveAgentRuntimeRef("", ["runtime_standard"])).toBe(
      "runtime_standard",
    );
  });

  it("сохраняет доступный выбор и заменяет недоступный", () => {
    expect(
      resolveAgentRuntimeRef("runtime_custom", [
        "runtime_standard",
        "runtime_custom",
      ]),
    ).toBe("runtime_custom");
    expect(
      resolveAgentRuntimeRef("runtime_removed", ["runtime_standard"]),
    ).toBe("runtime_standard");
  });

  it("различает одноимённые модели и показываемые ревизии без замены ref", () => {
    const runtime = {
      name: "OpenCode (managed MCP)",
      provider: "opencode-gateway",
      model: "model-a",
      revision: "revision-aa11bbae11cceeff",
      ref: "runtime_a",
      ready: true,
    };
    expect(
      agentRuntimeOptions([
        runtime,
        { ...runtime, ref: "runtime_b", model: "model-b" },
        { ...runtime, ref: "runtime_c", revision: "revision-abcdefed0000000f" },
        { ...runtime, ref: "runtime_inactive", ready: false },
      ]),
    ).toEqual([
      {
        ref: "runtime_a",
        label:
          "model-a · opencode-gateway · OpenCode (managed MCP) · …11cceeff",
      },
      {
        ref: "runtime_b",
        label: "model-b · opencode-gateway · OpenCode (managed MCP)",
      },
      {
        ref: "runtime_c",
        label:
          "model-a · opencode-gateway · OpenCode (managed MCP) · …0000000f",
      },
    ]);
  });
});
