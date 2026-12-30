import { beforeEach, afterEach, describe, it, expect, vi } from "vitest";
import type { AutomationRule } from "@/shared/api/generated/openapi/types.gen";
import { newBranch, newRule } from "./form";
import { definition } from "./definition";
const sdk = vi.hoisted(() => ({
  getAutomationRule: vi.fn(),
  publishAutomationRule: vi.fn(),
  saveAutomationDraft: vi.fn(),
  previewAutomationRule: vi.fn(),
  archiveAutomationRule: vi.fn(),
  resumeAutomationRule: vi.fn(),
  pauseAutomationRule: vi.fn(),
  listAutomationReceivers: vi.fn(),
}));
vi.mock("@/shared/api/generated/openapi/sdk.gen", () => sdk);
vi.mock("@/shared/api/client", () => ({
  requestSignal: () => new AbortController().signal,
}));
import { commandRule, previewRule, saveRule, listReceivers } from "./api";
function response(data: unknown) {
  return { data, response: new Response(null, { status: 200 }) };
}
function ruleForm() {
  const form = newRule();
  const branch = newBranch("main");
  branch.automationText = "Собрать отчёт";
  branch.target = {
    type: "AGENT",
    ref: "agent_test",
    version: 5,
    name: "Поддержка",
  };
  form.name = "Внешняя заявка";
  form.eventTypes = "created";
  form.branches = [branch];
  return form;
}
function current(): AutomationRule {
  return {
    ref: "rule_report",
    projectRef: "project_report",
    version: 5,
    updatedAt: "2026-01-01T10:00:00Z",
    name: "Внешняя заявка",
    state: "PAUSED",
    nextActions: ["EDIT", "PUBLISH"],
    draft: definition(ruleForm()),
  };
}
describe("Команды правил", () => {
  beforeEach(() => {
    vi.resetAllMocks();
    vi.stubGlobal("document", {
      cookie: "__Host-kodex-csrf=" + "a".repeat(43),
    });
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });
  it("сохраняет отдельный черновик с версией и сверяет текущую выдачу", async () => {
    const rule = current();
    const updated = { ...rule, version: 6 };
    sdk.saveAutomationDraft.mockResolvedValue(response(updated));
    sdk.getAutomationRule.mockResolvedValue(response(updated));
    await expect(saveRule(rule.projectRef, ruleForm(), rule)).resolves.toEqual(
      updated,
    );
    expect(sdk.saveAutomationDraft.mock.calls[0]?.[0]).toMatchObject({
      path: { projectRef: rule.projectRef, ruleRef: rule.ref },
      headers: { "If-Match": '"5"' },
      body: definition(ruleForm()),
    });
    expect(sdk.publishAutomationRule).not.toHaveBeenCalled();
    sdk.getAutomationRule.mockResolvedValue(
      response({ ...updated, version: 7 }),
    );
    await expect(
      saveRule(rule.projectRef, ruleForm(), rule),
    ).rejects.toMatchObject({ code: "AUTOMATION_READBACK_MISMATCH" });
  });
  it("не отправляет черновик в другой проект", async () => {
    await expect(
      saveRule("project_other", ruleForm(), current()),
    ).rejects.toMatchObject({ code: "AUTOMATION_READBACK_MISMATCH" });
    expect(sdk.saveAutomationDraft).not.toHaveBeenCalled();
  });
  it("оставляет приостановленное правило на паузе при публикации", async () => {
    const rule = current();
    const updated = {
      ...rule,
      version: 6,
      draft: undefined,
      currentRevision: {
        rule: rule.draft,
        digest: "b".repeat(64),
        revision: 3,
      },
    };
    sdk.publishAutomationRule.mockResolvedValue(response(updated));
    sdk.getAutomationRule.mockResolvedValue(response(updated));
    await expect(commandRule(rule, "PUBLISH")).resolves.toEqual(updated);
    const active = { ...updated, state: "ACTIVE" };
    sdk.publishAutomationRule.mockResolvedValue(response(active));
    sdk.getAutomationRule.mockResolvedValue(response(active));
    await expect(commandRule(rule, "PUBLISH")).rejects.toMatchObject({
      code: "AUTOMATION_READBACK_MISMATCH",
    });
  });
  it("показывает потерю точности, сохраняя исходные байты примера", async () => {
    const sample = '{"amount":9007199254740993}';
    const issue = { key: "main", reason: "NUMBER_PRECISION" };
    sdk.previewAutomationRule.mockResolvedValue(
      response({ decisions: [issue] }),
    );
    const [decision] = await previewRule(
      "project_report",
      ruleForm(),
      sample,
      new AbortController().signal,
    );
    expect(decision).toMatchObject(issue);
    expect(decision?.inputJson).toBeUndefined();
    expect(sdk.previewAutomationRule.mock.lastCall?.[0]).toMatchObject({
      body: { sampleJson: sample },
    });
  });
  it("игнорирует подмену ветки при предварительном просмотре", async () => {
    sdk.previewAutomationRule.mockResolvedValue(
      response({ decisions: [{ key: "other", reason: "SELECTED" }] }),
    );
    await expect(
      previewRule(
        "project_report",
        ruleForm(),
        "{}",
        new AbortController().signal,
      ),
    ).rejects.toMatchObject({ code: "AUTOMATION_READBACK_MISMATCH" });
    expect(sdk.saveAutomationDraft).not.toHaveBeenCalled();
  });
  it("не выводит секретные поля из списка получателей", async () => {
    const malformed = { ...current(), signingKey: "" };
    sdk.listAutomationReceivers.mockResolvedValue(
      response({ items: [malformed] }),
    );
    await expect(
      listReceivers("project_report", "", new AbortController().signal),
    ).rejects.toMatchObject({ code: "AUTOMATION_READBACK_MISMATCH" });
  });
});
