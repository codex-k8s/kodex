import { describe, it, expect } from "vitest";
import { variableLabel, searchVariables } from "./variable-labels";
import type { TemplateVariableLoader } from "./api";
import type { TemplateVariablePickerItem } from "./model";
describe("Подсказки переменных", () => {
  it("находит локализованное описание на следующей странице в выбранной области", async () => {
    const calls: string[] = [];
    const loader: TemplateVariableLoader = ({ source, query, cursor }) => {
      calls.push([source, query, cursor].join("/"));
      return Promise.resolve({
        items: [
          {
            variable: {
              name: cursor
                ? "runtime.environment.image.digest"
                : "runtime.policy",
            },
          } as TemplateVariablePickerItem,
        ],
        nextCursor: cursor ? null : "more",
      });
    };
    const query = {
      query: " ХЕШ ОБРАЗА ",
      source: "RUNTIME" as const,
      signal: new AbortController().signal,
    };
    const result = await searchVariables(
      loader,
      query,
      (v) => variableLabel(v.name, "ru") ?? "",
    );
    expect(result.items.map((x) => x.variable.name)).toEqual([
      "runtime.environment.image.digest",
    ]);
    expect(calls).toEqual(["RUNTIME//", "RUNTIME//more"]);
    await expect(
      searchVariables(
        loader,
        { ...query, cursor: "more", query: "unknown" },
        () => "",
      ),
    ).resolves.toMatchObject({ items: [] });
    await expect(
      searchVariables(
        () => Promise.resolve({ items: [], nextCursor: "loop" }),
        query,
        () => "",
      ),
    ).rejects.toThrow("cursor");
  });
  it("оставляет машинные имена в примерах, пояснения выбирает по языку", () => {
    expect(variableLabel("agent.name", "ru")).toBe(
      "Имя текущего ИИ-сотрудника",
    );
    expect(variableLabel("agent.name", "en-US")).toBe(
      "Current AI employee’s name",
    );
    expect(variableLabel("workflow.files_count", "ru")).toMatch(
      /Количество.*процесс/,
    );
    expect(variableLabel("input.files_dir", "en")).toMatch(/directory/i);
    expect(variableLabel("runtime.environment.image.digest", "ru")).toMatch(
      /Хеш/,
    );
    expect(variableLabel("step.expected_result", "en")).toMatch(/result/i);
  });
  it("оставляет серверу новые переменные и специальные сообщения", () => {
    expect(variableLabel("automation.name", "ru")).toBeUndefined();
    expect(variableLabel("toString", "ru")).toBeUndefined();
    expect(variableLabel("other.files_count", "ru")).toBeUndefined();
  });
});
