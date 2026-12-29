import type {
  OwnerGate,
  RunEvent,
  RunWorkspace,
} from "@/shared/api/generated/openapi/types.gen";

import { workflowRecoveryQuestion } from "./workflow-recovery-question";

// Оба окна решения открывают один и тот же источник. Запросы согласования
// внешних действий и восстановления используют собственные карточки.
export function hasStageResult(gate: OwnerGate): boolean {
  return (
    gate.scopeKind === "PROJECT" &&
    gate.requestedBy.ref.startsWith("agt_") &&
    !workflowRecoveryQuestion(gate) &&
    !gate.integrationIntent &&
    !gate.kubernetesChild &&
    !gate.reworkPlan &&
    gate.contextSummary.trim().length > 0
  );
}

export type StageWorkspace = RunWorkspace & {
  organizationRef: string;
  history: RunEvent[];
};

const previewLimit = 1000;

export function shortenedStagePreview(summary: string): boolean {
  return summary.endsWith("…") && Array.from(summary).length === previewLimit;
}

// Для серверного графа описание решения может быть служебной фразой.
// Проверяем именно сводку TURN_COMPLETED, ограниченную 2000 кодовыми точками.
function matchesCompletion(summary: string, text: string): boolean {
  const trimmed = text.trim();
  if (!trimmed) return false;
  const points = Array.from(trimmed);
  return (
    summary ===
    (points.length <= 2000 ? trimmed : points.slice(0, 1999).join("") + "…")
  );
}

export function stageResult(
  gate: OwnerGate,
  { organizationRef, run, graph, history }: StageWorkspace,
) {
  if (
    gate.scopeKind !== "PROJECT" ||
    !gate.projectRef ||
    gate.organizationRef !== organizationRef ||
    run.projectRef !== gate.projectRef ||
    gate.runRef !== run.ref ||
    run.rootRunRef !== run.ref ||
    graph.runRef !== run.ref ||
    history.some(
      (event) => event.runRef !== run.ref || event.run.ref !== run.ref,
    )
  )
    return;
  const decision = graph.nodes.find((node) => node.ref === gate.nodeRef);
  if (decision?.type !== "HUMAN_GATE" || !decision.parentNodeRef) return;
  const executor = graph.nodes.find(
    (node) => node.ref === decision.parentNodeRef,
  );
  if (
    executor?.type !== "AGENT_EXECUTION" ||
    executor.runRef !== decision.runRef ||
    !executor.agentRef ||
    executor.agentRef !== gate.requestedBy.ref
  )
    return;
  const edges = graph.edges.filter(
    (edge) =>
      edge.type === "WAITING_FOR" && edge.targetNodeRef === decision.ref,
  );
  const [edge] = edges;
  if (
    !edge ||
    edges.length !== 1 ||
    edge.runRef !== run.ref ||
    edge.sourceNodeRef !== executor.ref
  )
    return;
  const opening = history.find(
    (event) =>
      event.type === "OWNER_GATE_OPENED" &&
      event.gateRef === gate.ref &&
      event.runRef === run.ref &&
      event.nodeRef === decision.ref &&
      event.edgeRef === edge.ref,
  );
  if (!opening) return;
  // После REQUEST_CHANGES сервер может использовать тот же узел с новым
  // turnRef и attempt. В транзакции открытия решения первое следующее
  // событие его исполнителя фиксирует исходную завершённую попытку.
  const completion = history.find(
    (event) =>
      event.sequence > opening.sequence && event.nodeRef === executor.ref,
  );
  const pin = completion?.execution;
  const node = completion?.node;
  if (
    completion?.type !== "TURN_COMPLETED" ||
    completion.runRef !== run.ref ||
    !pin ||
    !pin.sessionRef ||
    !pin.turnRef ||
    pin.nodeRef !== executor.ref ||
    pin.runRef !== executor.runRef ||
    node?.ref !== executor.ref ||
    node.state !== "SUCCEEDED" ||
    node.runRef !== pin.runRef ||
    node.turnRef !== pin.turnRef ||
    node.attempt !== pin.attempt ||
    node.agentRef !== executor.agentRef
  )
    return;
  // При повторной выдаче задания новый исполнитель сохраняет номер
  // попытки. Начало его работы отсекает ответы прежнего исполнителя.
  const sameExecution = (event: RunEvent) =>
    event.runRef === run.ref &&
    event.nodeRef === executor.ref &&
    event.execution?.nodeRef === pin.nodeRef &&
    event.execution.turnRef === pin.turnRef &&
    event.execution.sessionRef === pin.sessionRef &&
    event.execution.turnNumber === pin.turnNumber &&
    event.execution.runRef === pin.runRef &&
    event.execution.attempt === pin.attempt;
  const start = history
    .slice()
    .reverse()
    .find(
      (event) =>
        event.sequence < opening.sequence &&
        event.type === "TURN_STARTED" &&
        event.nodeRef === executor.ref,
    );
  if (!start || !sameExecution(start)) return;
  const answers = history.filter(
    (event) =>
      event.sequence > start.sequence &&
      event.sequence < opening.sequence &&
      event.type === "TURN_PROGRESS" &&
      event.message?.phase === "FINAL" &&
      sameExecution(event),
  );
  const [answer] = answers;
  if (
    answers.length !== 1 ||
    !answer?.message ||
    !answer.execution ||
    !matchesCompletion(completion.summary, answer.message.text)
  )
    return;
  return {
    node,
    currentAttempt:
      executor.turnRef === pin.turnRef && executor.attempt === pin.attempt,
    turn: answer.execution.turnNumber,
    message: answer.message,
  };
}
