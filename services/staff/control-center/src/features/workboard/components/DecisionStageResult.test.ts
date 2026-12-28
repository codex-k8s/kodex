import { renderToString } from "@vue/server-renderer";
import { createSSRApp } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { describe, expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import type {
  OwnerGate,
  RunEvent,
  RunNode,
} from "@/shared/api/generated/openapi/types.gen";
import { resetOwnerRequests } from "@/shared/api/owner-lifetime";
import { captureSetupState } from "@/test-utils/setup-harness";
import {
  runActivityFixture,
  runActivityNodeFixture,
} from "@/test-utils/run-activity-fixture";
import { stageResult, type StageWorkspace } from "../stage-result";
import DecisionStageResult from "./DecisionStageResult.vue";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

const ending =
  "\n\n| Условие | Статус |\n| --- | --- |\n| Поставка | [Подробнее](https://example.invalid/info) |\n\n- Только после сверки";
function fixture(length: number) {
  const text = "📄" + "я".repeat(length - ending.length - 1) + ending;
  const run = runActivityFixture({
    activitySummary: "Краткое описание",
    lastEventSequence: 3,
  });
  const employee: RunNode = {
    ...runActivityNodeFixture("run_child"),
    state: "SUCCEEDED",
    agentRef: "agt_example",
    turnRef: "trn_original",
    attempt: 2,
  };
  const decision: RunNode = {
    ...runActivityNodeFixture(employee.runRef),
    ref: "nod_gate",
    type: "HUMAN_GATE",
    parentNodeRef: employee.ref,
    state: "WAITING",
  };
  const gate: OwnerGate = {
    ref: "gat_fixture",
    version: 1,
    scopeKind: "PROJECT",
    organizationRef: "org_example",
    projectRef: run.projectRef,
    runRef: run.ref,
    nodeRef: decision.ref,
    title: "Проверить результат",
    contextSummary: length > 1000 ? "📄" + "я".repeat(998) + "…" : text,
    consequencesSummary: "Продолжить работу",
    requestedBy: { ref: "agt_example", displayName: employee.displayName },
    state: "OPEN",
    allowedDecisions: ["APPROVE"],
    decisionConsequences: [],
    nextActions: ["RESOLVE_GATE"],
    openedAt: employee.createdAt,
  };
  const edge = {
    ref: "edg_waiting",
    sourceNodeRef: employee.ref,
    targetNodeRef: decision.ref,
    type: "WAITING_FOR" as const,
    runRef: run.ref,
    label: "",
  };
  const answer: RunEvent = {
    ref: "evt_agent",
    runRef: run.ref,
    sequence: 1,
    graphRevision: 1,
    run,
    occurredAt: run.createdAt,
    type: "TURN_PROGRESS",
    summary: "Сообщение",
    nodeRef: employee.ref,
    execution: {
      nodeRef: employee.ref,
      runRef: employee.runRef,
      turnRef: "trn_original",
      turnNumber: 3,
      attempt: employee.attempt,
      sessionRef: "ses_example",
    },
    message: {
      phase: "FINAL",
      text,
      source: { origin: "ORDINARY" },
      ref: "msg_result",
      revision: 1,
    },
  };
  const opening: RunEvent = {
    ref: "evt_gate",
    runRef: run.ref,
    sequence: 2,
    graphRevision: 2,
    run,
    occurredAt: gate.openedAt,
    type: "OWNER_GATE_OPENED",
    summary: "Проверка",
    nodeRef: decision.ref,
    edgeRef: edge.ref,
    gateRef: gate.ref,
    gate,
  };
  if (!answer.execution || !answer.message)
    throw new Error("Missing test answer");
  const completion: RunEvent = {
    ...answer,
    ref: "evt_completed",
    sequence: 3,
    type: "TURN_COMPLETED",
    execution: { ...answer.execution },
    message: undefined,
    node: employee,
    summary: length > 2000 ? "📄" + "я".repeat(1998) + "…" : text,
  };
  const workspace: StageWorkspace = {
    organizationRef: gate.organizationRef,
    run,
    graph: {
      runRef: run.ref,
      revision: 3,
      sequence: 3,
      nodes: [{ ...employee }, decision],
      edges: [edge],
    },
    history: [
      {
        ...answer,
        ref: "evt_start",
        sequence: 0,
        type: "TURN_STARTED",
        message: undefined,
      },
      answer,
      opening,
      completion,
    ],
  };
  return { gate, workspace, answer, completion, text, employee };
}

async function view(gate: OwnerGate, read: () => Promise<StageWorkspace>) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/:pathMatch(.*)*", component: { render: () => null } }],
  });
  await router.push("/");
  const props = { gate, read };
  const state = await captureSetupState(DecisionStageResult, undefined, props);
  async function render() {
    const component = { ...DecisionStageResult, setup: () => state };
    const app = createSSRApp(component, props).use(router).use(i18n);
    return renderToString(app);
  }
  return {
    render,
    toggle: state.toggle as () => Promise<void>,
    close: state.close as () => void,
  };
}

describe("Результат этапа в карточке решения", () => {
  it("не объявляет исходное многоточие доказательством сокращения", async () => {
    const { gate } = fixture(1000);
    gate.contextSummary = "я".repeat(999) + "…";
    const ui = await view(gate, vi.fn());
    const html = await ui.render();
    expect(html).toContain("Текст может быть сокращён");
    expect(html).toContain("Показать полный результат");
  });

  it.each([999, 1000, 1001, 5000])(
    "раскрывает %i символов без обрезки, в том числе исходный Markdown",
    async (length) => {
      const { gate, workspace, text } = fixture(length);
      const before = structuredClone(gate);
      const read = vi.fn().mockResolvedValue(workspace);
      const ui = await view(gate, read);
      const preview = await ui.render();
      expect(preview).toContain("Показать полный результат");
      expect(
        preview.includes(
          "Предпросмотр до 1 000 символов. Текст может быть сокращён.",
        ),
      ).toBe(length > 1000);
      expect(preview).not.toContain('href="https://example.invalid/info"');
      expect(read).not.toHaveBeenCalled();
      await ui.toggle();
      const html = await ui.render();
      expect(html).toContain("ход 3 · попытка 2 · редакция 1");
      expect(html).toContain("nodeRef=nod_agent");
      expect(html).toContain("<table");
      expect(html).toContain('href="https://example.invalid/info"');
      expect(html).toContain("Только после сверки");
      expect(html).toContain(text);
      expect(gate).toEqual(before);
      await ui.toggle();
      expect(read).toHaveBeenCalledTimes(1);
      expect(await ui.render()).not.toContain("Исходный текст Markdown");
    },
  );

  it("закрепляет ход и попытку, даже когда на том же узле появилась новая редакция с тем же началом", async () => {
    const { workspace, gate, answer, text, completion, employee } =
      fixture(5000);
    if (!answer.execution || !answer.message || !completion.execution)
      throw new Error("Missing test events");
    const changed = {
      ...employee,
      turnRef: "trn_after_changes",
      attempt: 3,
    };
    workspace.graph.nodes[0] = changed;
    workspace.history.push({
      ...answer,
      sequence: 4,
      execution: { ...answer.execution, attempt: 3, turnRef: changed.turnRef },
      message: { ...answer.message, text: text + " Новая редакция" },
    });
    workspace.history.unshift({
      ...answer,
      nodeRef: "nod_parallel",
      execution: { ...answer.execution, nodeRef: "nod_parallel" },
    });
    const result = stageResult(
      { ...gate, state: "CHANGES_REQUESTED" },
      workspace,
    );
    expect(result?.message.text).toBe(text);
    expect(result?.currentAttempt).toBe(false);
    expect(result?.node.attempt).toBe(2);
    const ui = await view(gate, vi.fn().mockResolvedValue(workspace));
    await ui.toggle();
    const html = await ui.render();
    expect(html).toContain(text);
    expect(html).not.toMatch(/Новая редакция|nodeRef=nod_agent/);
    ui.close();
    completion.execution.attempt = 3;
    expect(stageResult(gate, workspace)).toBeUndefined();
  });

  it.each([
    "wrong-session",
    "wrong-project",
    "wrong-gate",
    "missing-result",
    "commentary",
    "ambiguous",
    "other-text",
    "no-edge",
  ])("не подставляет чужой или сокращённый ответ (%s)", (reason) => {
    const { gate, workspace, answer } = fixture(5000);
    const message = answer.message;
    if (!answer.execution || !message) throw new Error("Missing test answer");
    if (reason === "wrong-session") answer.execution.sessionRef = "ses_other";
    if (reason === "wrong-project") gate.projectRef = "prj_other";
    if (reason === "wrong-gate") gate.ref = "gat_other";
    if (reason === "missing-result") answer.message = undefined;
    if (reason === "commentary") message.phase = "COMMENTARY";
    if (reason === "ambiguous")
      workspace.history.unshift({ ...answer, ref: "evt_duplicate" });
    if (reason === "other-text") message.text = "Другой ответ";
    if (reason === "no-edge") workspace.graph.edges = [];
    expect(stageResult(gate, workspace)).toBeUndefined();
  });

  it("после отзыва прав и отказа повторного чтения остаётся только превью", async () => {
    const { gate, workspace } = fixture(5000);
    const read = vi
      .fn()
      .mockResolvedValueOnce(workspace)
      .mockRejectedValueOnce(new Error("Forbidden"));
    const ui = await view(gate, read);
    await ui.toggle();
    resetOwnerRequests();
    expect(await ui.render()).not.toContain("Только после сверки");
    await ui.toggle();
    const html = await ui.render();
    expect(html).toContain("Полный результат недоступен");
    expect(html).not.toContain("Только после сверки");
    ui.close();
  });
});

it("показывает только результат последнего исполнителя при повторной выдаче того же хода", () => {
  const { workspace, gate, answer, text } = fixture(5000);
  const start = workspace.history.shift();
  if (!start || !answer.message) throw new Error("Missing execution");
  expect(stageResult(gate, workspace)).toBeUndefined();
  const prior: RunEvent = {
    ...answer,
    ref: "evt_old_answer",
    sequence: 2,
    message: { ...answer.message, text: text + " Старая редакция" },
  };
  for (const event of workspace.history) event.sequence += 3;
  workspace.history.unshift(
    { ...start, ref: "evt_old_start", sequence: 1 },
    prior,
    { ...start, sequence: 3 },
  );
  expect(stageResult(gate, workspace)?.message.text).toBe(text);
  workspace.history = workspace.history.filter((event) => event !== answer);
  expect(stageResult(gate, workspace)).toBeUndefined();
});
