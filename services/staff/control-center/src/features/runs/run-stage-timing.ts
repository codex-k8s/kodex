import type {
  Run,
  RunEvent,
  RunNode,
  RunStageTiming,
} from "@/shared/api/generated/openapi/types.gen";

import { isRecord } from "@/shared/lib/exact-object";
import { preparationProgressKey } from "./runtime-text";
import { executionKey } from "./run-activity";

export type StageTimerValue = RunStageTiming & {
  startupStep?: "PLACEMENT" | "REGISTRY" | "WORKSPACE";
};

// Шаг уточняет подпись общего срока запуска. Смена контейнера не продлевает допуск.
function startupStep(event: RunEvent): StageTimerValue["startupStep"] {
  const key =
    preparationProgressKey(event.summary) ??
    preparationProgressKey(event.progress);
  switch (key) {
    case "serverMessages.WORKLOAD_WAITING_SCHEDULER":
      return "PLACEMENT";
    case "serverMessages.WORKLOAD_WAITING_REGISTRY":
      return "REGISTRY";
    case "serverMessages.WORKLOAD_PREPARING_WORKSPACE":
      return "WORKSPACE";
  }
}

interface StageSource {
  run: Run;
  nodes: readonly RunNode[];
  events: readonly RunEvent[];
}

export function validStageEvent(event: RunEvent): boolean {
  const { execution, node, stageTiming: timing } = event;
  if (timing === undefined) return true;
  if (
    !isRecord(timing) ||
    !execution ||
    !executionKey(execution) ||
    !node ||
    event.message ||
    event.toolCall ||
    event.modelMeasurement ||
    event.modelRequestStatus ||
    event.modelCostEstimate ||
    event.integrationInvocationRef ||
    event.nodeRef !== node.ref ||
    event.nodeState !== node.state ||
    node.type !== "AGENT_EXECUTION" ||
    execution.nodeRef !== node.ref ||
    execution.runRef !== node.runRef ||
    execution.turnRef !== node.turnRef ||
    execution.attempt !== node.attempt
  )
    return false;
  const { pausedSeconds } = timing;
  const paused = pausedSeconds !== undefined;
  if (paused) {
    if (
      timing.deadlineAt !== undefined ||
      !Number.isInteger(pausedSeconds) ||
      pausedSeconds < 1 ||
      pausedSeconds > 604800
    )
      return false;
  } else if (
    typeof timing.deadlineAt !== "string" ||
    !Number.isFinite(Date.parse(timing.deadlineAt))
  )
    return false;
  if (timing.stage === "IMAGE_PREPARATION") {
    return event.type === "NODE_STATE_CHANGED" && node.state === "QUEUED";
  }
  return (
    !paused &&
    ["POD_STARTUP", "TURN"].includes(timing.stage) &&
    event.type === "TURN_PROGRESS" &&
    node.state === "RUNNING"
  );
}

// Узел в актуальном графе определяет текущую попытку. Не наследуем время по тексту,
// по позиции в истории или от другого сотрудника той же переписки.
export function currentStageTiming(
  { run, nodes, events }: StageSource,
  selectedSession?: string,
  selectedNode?: string,
): StageTimerValue | undefined {
  if (
    (run.state !== "QUEUED" && run.state !== "RUNNING") ||
    (selectedSession && selectedSession !== run.sessionRef)
  )
    return;
  const active = nodes.filter(
    (node) =>
      node.runRef === run.ref &&
      node.type === "AGENT_EXECUTION" &&
      node.state === run.state &&
      (!selectedNode || selectedNode === node.ref),
  );
  if (active.length !== 1) return;
  const node = active[0];
  if (!node?.turnRef) return;
  let latest: RunEvent | undefined;
  for (const event of events) {
    if (event.runRef !== run.rootRunRef || event.nodeRef !== node.ref) continue;
    if (
      !event.stageTiming &&
      ![
        "NODE_STATE_CHANGED",
        "TURN_STARTED",
        "TURN_QUEUED",
        "TURN_COMPLETED",
      ].includes(event.type)
    )
      continue;
    if (!latest || event.sequence > latest.sequence) latest = event;
  }
  if (
    !latest?.stageTiming ||
    !validStageEvent(latest) ||
    latest.execution?.sessionRef !== run.sessionRef ||
    latest.execution.runRef !== run.ref ||
    latest.execution.attempt !== node.attempt ||
    latest.execution.turnRef !== node.turnRef ||
    latest.nodeState !== node.state ||
    (run.ref === run.rootRunRef && latest.sequence > run.lastEventSequence)
  )
    return;
  const timing = latest.stageTiming;
  if (timing.stage === "IMAGE_PREPARATION" && run.ref === run.rootRunRef) {
    const waiting =
      run.queueReason === "WAITING_RESOURCES" ||
      run.queueReason === "REQUEST_EXCEEDS_CAPACITY";
    if (
      timing.pausedSeconds === undefined
        ? run.queueReason !== "PREPARING_IMAGES"
        : !waiting
    )
      return;
  }
  const { stage, deadlineAt, pausedSeconds } = timing;
  if (stage === "POD_STARTUP")
    return { stage, deadlineAt, startupStep: startupStep(latest) };
  return pausedSeconds === undefined
    ? { stage, deadlineAt }
    : { stage, pausedSeconds };
}

export function remainingTime(seconds: number, locale = "ru"): string {
  const total = Math.max(0, Math.ceil(seconds));
  const parts = [Math.floor(total / 60) % 60, total % 60];
  const days = Math.floor(total / 86400);
  if (total >= 3600) parts.unshift(Math.floor(total / 3600) % 24);
  const prefix = days
    ? String(days) + (locale.startsWith("ru") ? " сут. " : " d ")
    : "";
  return (
    prefix + parts.map((value) => String(value).padStart(2, "0")).join(":")
  );
}
