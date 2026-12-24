import { validStageEvent } from "@/features/runs/run-stage-timing";
import {
  validModelMeasurement,
  validModelRequestStatus,
} from "@/shared/api/model-measurement";
import type {
  Artifact,
  OwnerGate,
  Run,
  RunEvent,
  RunEventServiceCode,
  RunGraph,
  RunNode,
} from "@/shared/api/generated/openapi/types.gen";
import {
  validWorkflowAttemptEvidence,
  assertWorkflowGraphEvidence,
} from "./workflow-evidence";
import { usageCompleteness } from "@/features/runs/token-usage";
import { isRedactedRunHistoryEvent } from "@/features/runs/run-history-event";

export type RunEventOutcome = "applied" | "duplicate" | "gap" | "invalid";

export interface RunProjection {
  runs: Record<string, Run>;
  graphs: Record<string, RunGraph>;
  events: Record<string, Record<number, RunEvent>>;
  gates: Record<string, OwnerGate>;
  artifacts: Record<string, Artifact>;
}

const nodeStateRank: Record<RunNode["state"], number> = {
  PLANNED: 0,
  QUEUED: 1,
  RUNNING: 2,
  WAITING: 3,
  SUCCEEDED: 4,
  FAILED: 4,
  CANCELLED: 4,
  SKIPPED: 4,
};

function replaceOrAppend<T extends { ref: string }>(
  items: T[],
  value: T,
): void {
  const index = items.findIndex((item) => item.ref === value.ref);
  if (index === -1) items.push(value);
  else items[index] = value;
}

function mergeByRef<T extends { ref: string }>(
  current: T[],
  incoming: T[],
  select: (current: T, incoming: T) => T,
): T[] {
  const merged = new Map(current.map((item) => [item.ref, item]));
  for (const item of incoming) {
    const previous = merged.get(item.ref);
    merged.set(item.ref, previous ? select(previous, item) : item);
  }
  return [...merged.values()];
}

// Run graph topology is append-only within one root run. A reconnect snapshot
// may race a committed event batch, so an equal/newer cursor must not erase a
// node or roll a terminal node back to an in-progress state.
export function mergeRunGraph(
  current: RunGraph | undefined,
  incoming: RunGraph,
): RunGraph {
  assertWorkflowGraphEvidence(incoming);
  if (!current || incoming.sequence < current.sequence)
    return current ?? incoming;
  return {
    ...incoming,
    nodes: mergeByRef(current.nodes, incoming.nodes, (previous, next) =>
      nodeStateRank[previous.state] > nodeStateRank[next.state]
        ? previous
        : next,
    ),
    edges: mergeByRef(current.edges, incoming.edges, (_previous, next) => next),
  };
}

// Добавление кода в контракт требует явно учесть его и при восстановлении потока.
const serviceCodes: Record<RunEventServiceCode, true> = {
  RUN_CANCELLED: true,
  RUN_NODE_CANCELLED: true,
  ASSISTANT_TURN_CANCELLED: true,
  ROOT_PROCESS_COMPLETED: true,
  CHILD_AGENT_FAILED_RETRYABLE: true,
  CHILD_AGENT_FAILED_REVIEW: true,
};

function isConsistent(event: RunEvent): boolean {
  if (event.node && !validWorkflowAttemptEvidence(event.node)) return false;
  try {
    usageCompleteness(event.run.usage);
  } catch {
    return false;
  }
  if (
    event.serviceCode !== undefined &&
    (typeof event.serviceCode !== "string" ||
      !Object.hasOwn(serviceCodes, event.serviceCode))
  )
    return false;
  if (
    event.run.ref !== event.runRef ||
    event.run.lastEventSequence !== event.sequence ||
    event.run.graphRevision !== event.graphRevision
  )
    return false;
  if (!validStageEvent(event)) return false;
  if (event.runState && event.runState !== event.run.state) return false;
  if (event.nodeRef && (!event.node || event.node.ref !== event.nodeRef))
    return false;
  if (event.nodeState && (!event.node || event.nodeState !== event.node.state))
    return false;
  if (event.edgeRef && (!event.edge || event.edge.ref !== event.edgeRef))
    return false;
  if (event.gateRef && (!event.gate || event.gate.ref !== event.gateRef))
    return false;
  if (event.type === "INCIDENT_LINKED" && !event.incident) return false;
  return !(
    event.artifactRef &&
    (!event.artifact || event.artifact.ref !== event.artifactRef)
  );
}

export function reduceRunEvent(
  projection: RunProjection,
  event: RunEvent,
): RunEventOutcome {
  const graph = projection.graphs[event.runRef];
  const currentSequence = graph?.sequence ?? 0;
  if (event.sequence <= currentSequence) return "duplicate";
  if (!graph || event.sequence !== currentSequence + 1) return "gap";
  if (
    (event.modelMeasurement !== undefined ||
      event.modelRequestStatus !== undefined) &&
    (!event.execution ||
      event.type !== "TURN_PROGRESS" ||
      event.message ||
      event.toolCall ||
      (event.modelMeasurement !== undefined
        ? event.modelRequestStatus !== undefined ||
          !validModelMeasurement(event.modelMeasurement)
        : !validModelRequestStatus(event.modelRequestStatus)))
  )
    return "invalid";
  if (!isConsistent(event) || event.graphRevision <= graph.revision)
    return "invalid";

  if (isRedactedRunHistoryEvent(event)) {
    graph.revision = event.graphRevision;
    graph.sequence = event.sequence;
    return "applied";
  }

  if (event.edge) {
    const nodeRefs = new Set(graph.nodes.map((node) => node.ref));
    if (event.node) nodeRefs.add(event.node.ref);
    if (
      !nodeRefs.has(event.edge.sourceNodeRef) ||
      !nodeRefs.has(event.edge.targetNodeRef)
    )
      return "invalid";
  }

  if (event.node) replaceOrAppend(graph.nodes, event.node);
  if (event.edge) {
    replaceOrAppend(graph.edges, event.edge);
  }
  if (event.gate) projection.gates[event.gate.ref] = event.gate;
  if (event.artifact) projection.artifacts[event.artifact.ref] = event.artifact;

  const run = projection.runs[event.runRef];
  if (run) {
    run.version = event.run.version;
    run.state = event.run.state;
    Object.assign(run, { queueReason: event.run.queueReason });
    run.graphRevision = event.run.graphRevision;
    run.lastEventSequence = event.run.lastEventSequence;
    run.resultSummary = event.run.resultSummary;
    run.safeErrorCode = event.run.safeErrorCode;
    run.safeErrorMessage = event.run.safeErrorMessage;
    run.usage = event.run.usage;
    run.startedAt = event.run.startedAt;
    run.finishedAt = event.run.finishedAt;
    run.nextActions = event.run.nextActions;
    if (event.incident) {
      const incidents = run.incidents ?? [];
      replaceOrAppend(incidents, event.incident);
      run.incidents = incidents;
    }
  }

  graph.revision = event.graphRevision;
  graph.sequence = event.sequence;
  const bucket = projection.events[event.runRef] ?? {};
  bucket[event.sequence] = event;
  projection.events[event.runRef] = bucket;
  return "applied";
}
