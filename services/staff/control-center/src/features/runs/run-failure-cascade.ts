import type {
  RunEvent,
  RunNode,
} from "@/shared/api/generated/openapi/types.gen";

export type AffectedNode = Pick<
  RunNode,
  "ref" | "type" | "displayName" | "state"
>;

export interface FailureTransition {
  outcome: string;
  graphRevision: number;
  node?: AffectedNode;
}

// Сопоставляем исходные события, пока перевод ещё не скрыл различие причин.
// Время события может отличаться у участников одного завершения запуска.
export function failureTransition(
  event: RunEvent,
): FailureTransition | undefined {
  const { run, node } = event;
  if (
    event.messageKind !== "STATE" ||
    (event.type !== "NODE_STATE_CHANGED" &&
      event.type !== "RUN_STATE_CHANGED") ||
    event.runState !== "FAILED" ||
    run.state !== "FAILED" ||
    !event.runRef ||
    run.ref !== event.runRef ||
    !run.safeErrorCode ||
    !event.summary.trim() ||
    !run.finishedAt ||
    !Number.isFinite(Date.parse(run.finishedAt)) ||
    ![run.version, event.sequence, event.graphRevision].every(
      (n) => Number.isSafeInteger(n) && n > 0,
    ) ||
    event.serviceCode ||
    event.progress ||
    event.message ||
    event.toolCall ||
    event.artifactRef ||
    event.artifact ||
    event.gateRef ||
    event.gate ||
    event.edgeRef ||
    event.edge ||
    event.incident ||
    event.integrationInvocationRef ||
    event.modelMeasurement ||
    event.modelRequestStatus ||
    event.modelCostEstimate
  )
    return;
  const transition = {
    outcome: JSON.stringify([
      run.ref,
      run.version,
      run.finishedAt,
      run.safeErrorCode,
      event.summary,
    ]),
    graphRevision: event.graphRevision,
  };
  if (event.type === "RUN_STATE_CHANGED") {
    if (!node && !event.nodeRef && !event.nodeState && !event.execution)
      return transition;
    return;
  }
  if (
    !node?.ref ||
    event.nodeRef !== node.ref ||
    (node.state !== "FAILED" && node.state !== "CANCELLED") ||
    event.nodeState !== node.state ||
    node.safeErrorCode !== run.safeErrorCode ||
    (event.execution &&
      (event.execution.nodeRef !== node.ref ||
        event.execution.runRef !== node.runRef))
  )
    return;
  const { ref, type, displayName, state } = node;
  return { ...transition, node: { ref, type, displayName, state } };
}

// Сводим только соседние закрытия одного графа. Без итога запуска и его
// корневого узла либо при нескольких сбоях исполнителей оставляем каждую строку.
export function groupFailureCascades<
  T extends {
    failureTransition?: FailureTransition;
    state?: string;
    sequence?: number;
    summary?: string;
    requestFailures?: readonly unknown[];
  },
>(entries: T[]): T[] {
  const result: T[] = [];
  let batch: T[] = [];
  function flush() {
    const first = batch[0];
    if (!first) return;
    const nodes = batch.flatMap((item) => item.failureTransition?.node ?? []);
    if (
      first.state === "FAILED" &&
      nodes.length < batch.length &&
      nodes.filter(
        (node) => node.type === "ROOT_PROCESS" && node.state === "FAILED",
      ).length === 1 &&
      nodes.filter(
        (node) => node.type !== "ROOT_PROCESS" && node.state === "FAILED",
      ).length <= 1 &&
      new Set(nodes.map((node) => node.ref)).size === nodes.length
    )
      result.push({ ...first, affectedNodes: nodes });
    else result.push(...batch);
    batch = [];
  }
  for (const entry of entries) {
    const current = entry.failureTransition;
    if (!current || !entry.summary || entry.requestFailures?.length) {
      flush();
      result.push(entry);
      continue;
    }
    const previous = batch.at(-1);
    if (
      previous &&
      (previous.failureTransition?.outcome !== current.outcome ||
        previous.summary !== entry.summary ||
        previous.sequence === undefined ||
        entry.sequence !== previous.sequence + 1 ||
        current.graphRevision !==
          previous.failureTransition.graphRevision + 1 ||
        (current.node && !previous.failureTransition.node))
    )
      flush();
    batch.push(entry);
  }
  flush();
  return result;
}
