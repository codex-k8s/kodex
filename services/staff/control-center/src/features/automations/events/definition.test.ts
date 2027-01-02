import { describe, it, expect } from "vitest";
import { definition, editRule } from "./definition";
import { newBranch, newField, newRule, newTest } from "./form";
function fixture() {
  const form = newRule();
  form.name = "Сводка";
  form.source = "RUN_FINISHED";
  form.sourceTarget = {
    type: "WORKFLOW",
    ref: "workflow_report",
    version: 7,
    name: "Текущее имя",
  };
  const first = newBranch("main");
  first.when = {
    ...newTest("AND"),
    terms: [
      {
        ...newTest("GE"),
        path: "/result/data/amount",
        value: "9007199254740993",
      },
      {
        ...newTest(),
        path: "/input/request/id",
        kind: "STRING",
        value: "0001",
      },
    ],
  };
  first.fields = [
    { ...newField(), key: "raw", kind: "OBJECT", entire: true },
    {
      ...newField(),
      key: "flag",
      path: "/input/flag",
      kind: "BOOLEAN",
      useFallback: true,
      fallback: "false",
    },
  ];
  first.kind = "WEBHOOK";
  first.connectionRef = "receiver_report";
  first.connectionVersion = 6;
  first.files = [{ path: "report.txt", mode: "LINK", required: true }];
  first.automationText = "Задание скрытой цели";
  const other = newBranch("other");
  other.default = true;
  other.target = {
    type: "AGENT",
    ref: "agent_report",
    name: "Специалист",
    version: 4,
  };
  other.automationText = "Собрать отчёт";
  form.branches = [first, other];
  return form;
}
describe("Редактор цепочки", () => {
  it("сохраняет точные типы, версии и файлы при чтении черновика", () => {
    const rule = definition(fixture());
    expect(
      rule.routing.branches[0]?.when?.terms?.map((item) => item.valueJson),
    ).toEqual(["9007199254740993", '"0001"']);
    expect(rule.source).toEqual({
      kind: "RUN_FINISHED",
      targetType: "WORKFLOW",
      targetRef: "workflow_report",
      targetVersion: 7,
      outcomes: ["SUCCEEDED"],
    });
    expect(rule.targets[0]).toEqual({
      key: "main",
      kind: "WEBHOOK",
      connectionRef: "receiver_report",
      connectionVersion: 6,
      files: [{ path: "report.txt", mode: "LINK", required: true }],
    });
    expect(definition(editRule(rule))).toEqual(rule);
  });
  it("не принимает строку вместо логического значения", () => {
    const rule = definition(fixture());
    const field = rule.routing.branches[0]?.fields?.[1];
    if (!field) throw new Error("Missing field");
    field.fallbackJson = '"false"';
    expect(() => editRule(rule)).toThrow();
  });
  it("не подменяет получателя при неоднозначном ключе", () => {
    const rule = definition(fixture());
    const dst = rule.targets[1];
    if (!dst) throw new Error("Missing target");
    dst.key = "main";
    expect(() => editRule(rule)).toThrow();
  });
  it("отклоняет неизвестное состояние источника", () => {
    const rule = definition(fixture());
    rule.source.outcomes = ["NEW_STATE"];
    expect(() => editRule(rule)).toThrow();
  });
});
