import { describe, expect, it } from "vitest";
import {
  addBranch,
  byteLength,
  eventTypes,
  exampleEvent,
  literal,
  maxBranches,
  maxDocumentSize,
  newBranch,
  newField,
  newRule,
  newTest,
  samplePaths,
  validateBranches,
  validateRule,
  validPointer,
  validRuleKey,
} from "./form";

function agentBranch(key = "triage") {
  const branch = newBranch(key);
  branch.target = {
    type: "AGENT",
    name: "Специалист",
    ref: "agt_example",
    version: 8,
  };
  branch.automationText = "Определи тип обращения";
  return branch;
}
describe("Редактор событий", () => {
  it("подсказывает пути списка и вложенных ключей без помещения значений в варианты", () => {
    const json = JSON.stringify({
      "a/b": {
        "x~y": [
          { amount: 0, flag: false, value: null, body: "Текст обращения" },
        ],
      },
    });
    const paths = samplePaths(json);
    expect(paths).toContain("/a~1b/x~0y/0/flag");
    expect(paths).toContain("/a~1b/x~0y/0/value");
    expect(paths).toContain("/a~1b/x~0y/0/amount");
    expect(paths?.join(" ")).not.toContain("Текст обращения");
    expect(samplePaths(exampleEvent("WEBHOOK"))).toContain("/request/amount");
    expect(samplePaths(exampleEvent("RUN_FINISHED"))).toContain(
      "/result/summary",
    );
  });
  it.each(["", "null", "[]", "5", "{", "{a:1}"])(
    "не принимает пример вне объекта JSON (%s)",
    (value) => {
      expect(samplePaths(value)).toBeUndefined();
    },
  );
  it("ограничивает размер в байтах UTF-8 и число подсказок", () => {
    const json = JSON.stringify({ name: "я".repeat(maxDocumentSize / 2) });
    expect(byteLength(json)).toBeGreaterThan(maxDocumentSize);
    expect(samplePaths(json)).toBeUndefined();
    expect(
      samplePaths(
        JSON.stringify({ items: Array.from({ length: 300 }, (_, i) => i) }),
      ),
    ).toHaveLength(256);
  });
  it("отправляет исходные числа без потери точности и различает строку, ноль, ложь, null", () => {
    for (const n of [
      "-10.333000001",
      "90071992547409931234",
      "1e-100",
      "0",
      "-0",
    ])
      expect(literal("NUMBER", n)).toBe(n);
    for (const n of [
      "1,2",
      "+1",
      "1.2.3",
      "1e129",
      "01",
      "Infinity",
      "NaN",
      "",
    ])
      expect(literal("NUMBER", n)).toBeUndefined();
    expect(literal("STRING", "false")).toBe('"false"');
    expect(literal("STRING", "")).toBe('""');
    expect(literal("BOOLEAN", "false")).toBe("false");
    expect(literal("BOOLEAN", "0")).toBeUndefined();
    expect(literal("NULL", "")).toBe("null");
    expect(literal("LIST", "[1,2]")).toBe("[1,2]");
    expect(literal("LIST", "{}")).toBeUndefined();
    expect(literal("OBJECT", '{"ref":9007199254740995}')).toBe(
      '{"ref":9007199254740995}',
    );
    expect(literal("OBJECT", "[]")).toBeUndefined();
    expect(literal("OBJECT", "null")).toBeUndefined();
    expect(literal("STRING", "а".repeat(4096))).toBeUndefined();
  });
  it("принимает только точные указатели и допустимые ключи", () => {
    expect(validPointer("/a~0b/~1/0")).toBe(true);
    for (const path of [
      "",
      "request/path",
      "/~",
      "/~2",
      "/a".repeat(17),
      "/" + "я".repeat(256),
    ])
      expect(validPointer(path)).toBe(false);
    expect(validRuleKey("step_1-2")).toBe(true);
    for (const key of [
      "",
      "step 1",
      "constructor",
      "prototype",
      "a".repeat(65),
    ])
      expect(validRuleKey(key)).toBe(false);
  });
  it("сохраняет запасную ветку в конце и проверяет уникальность ключей", () => {
    const branches = [
      agentBranch(),
      { ...agentBranch("fallback"), default: true },
    ];
    expect(validateBranches(branches)).toBeUndefined();
    addBranch(branches);
    expect(branches.at(-1)?.default).toBe(true);
    expect(validateBranches(branches)).toBe("target");
    expect(validateBranches([agentBranch(), agentBranch()])).toBe("branch");
    expect(validateBranches([{ ...agentBranch(), default: true }])).toBe(
      "default",
    );
    for (let i = 0; i < 20; i++) addBranch(branches);
    expect(branches).toHaveLength(maxBranches);
    expect(new Set(branches.map((b) => b.key)).size).toBe(maxBranches);
  });
  it("проверяет сравнение типов, глубину и общий бюджет условий на все ветки", () => {
    const branch = agentBranch();
    branch.when = { ...newTest("GT"), path: "/amount", value: "1e2" };
    expect(validateBranches([branch])).toBeUndefined();
    branch.when.kind = "STRING";
    expect(validateBranches([branch])).toBe("condition");
    const term = { ...newTest("EXISTS"), path: "/amount" };
    branch.when = term;
    for (let i = 0; i < 4; i++)
      branch.when = { ...newTest("AND"), terms: [branch.when] };
    expect(validateBranches([branch])).toBeUndefined();
    branch.when = { ...newTest("OR"), terms: [branch.when] };
    expect(validateBranches([branch])).toBe("condition");
    const group = {
      ...newTest("AND"),
      terms: Array.from({ length: 65 }, () => term),
    };
    expect(
      validateBranches([
        { ...agentBranch(), when: group },
        { ...agentBranch("other"), when: group },
      ]),
    ).toBe("condition");
  });
  it("различает отсутствие значения, ошибочный тип и явную передачу всего объекта", () => {
    const branch = agentBranch();
    const field = {
      ...newField(),
      key: "flag",
      path: "/flag",
      kind: "BOOLEAN" as const,
    };
    branch.fields = [field];
    expect(validateBranches([branch])).toBeUndefined();
    field.useFallback = true;
    expect(validateBranches([branch])).toBe("fallback");
    field.fallback = "false";
    expect(validateBranches([branch])).toBeUndefined();
    branch.fields.push(field);
    expect(validateBranches([branch])).toBe("mapping");
    branch.fields = [{ ...field, entire: true }];
    expect(validateBranches([branch])).toBe("path");
    branch.fields = [
      { ...newField(), key: "source", kind: "OBJECT", entire: true },
    ];
    expect(validateBranches([branch])).toBeUndefined();
  });
  it("проверяет тип события в корне и исключает пересылку входящего запроса", () => {
    expect(samplePaths(exampleEvent("WEBHOOK"), ["ticket.created"])).toContain(
      "/eventType",
    );
    expect(
      samplePaths(exampleEvent("WEBHOOK", "ticket.changed"), [
        "ticket.created",
      ]),
    ).toBeUndefined();
    expect(
      samplePaths('{"data":{"eventType":"ticket.created"}}', [
        "ticket.created",
      ]),
    ).toBeUndefined();
    const form = newRule();
    form.name = "Поддержка";
    form.eventTypes = "ticket.created";
    form.branches = [
      {
        ...agentBranch(),
        kind: "WEBHOOK",
        connectionRef: "receiver",
        connectionVersion: 3,
      },
    ];
    expect(validateRule(form)).toBe("webhookDestination");
    form.branches = [
      {
        ...agentBranch(),
        files: [{ path: "a.csv", mode: "LINK", required: true }],
      },
    ];
    expect(validateRule(form)).toBe("webhookDestination");
  });
  it("требует версии цели, конечного состояния, лимитов и отдельных получателей", () => {
    const rule = {
      ...newRule(),
      name: "Поддержка",
      eventTypes: "request.created, request.updated",
      branches: [agentBranch()],
    };
    expect(eventTypes(rule.eventTypes)).toEqual([
      "request.created",
      "request.updated",
    ]);
    expect(validateRule(rule)).toBeUndefined();
    expect(validateRule({ ...rule, eventTypes: "a, a" })).toBe("events");
    expect(validateRule({ ...rule, maxConcurrent: 0 })).toBe("limits");
    expect(validateRule({ ...rule, maxAttempts: 1.5 })).toBe("limits");
    expect(validateRule({ ...rule, source: "RUN_FINISHED" })).toBe("source");
    expect(
      validateRule({
        ...rule,
        source: "RUN_FINISHED",
        sourceTarget: agentBranch().target,
        outcomes: [],
      }),
    ).toBe("source");
    expect(validateBranches([{ ...agentBranch(), kind: "WEBHOOK" }])).toBe(
      "recipient",
    );
    expect(validateBranches([{ ...agentBranch(), kind: "WORKFLOW" }])).toBe(
      "target",
    );
    expect(
      validateBranches([
        {
          ...agentBranch(),
          files: [{ path: "../summary", mode: "INLINE", required: true }],
        },
      ]),
    ).toBe("files");
  });
});
