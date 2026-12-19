import type {
  LogicalWork,
  Run,
  RunNode,
} from "@/shared/api/generated/openapi/types.gen";

import { serverTokenTranslations } from "./server-message-catalog";

// HTTP возвращает перевод, а событие может содержать исходный ключ.
function stageMessages(
  keys: readonly (keyof typeof serverTokenTranslations)[],
) {
  const codes = new Map<string, string>();
  for (const key of keys) {
    const code = "i18n:" + key;
    codes.set(code, code);
    for (const text of serverTokenTranslations[key]) codes.set(text, code);
  }
  return codes;
}
const resourceReasons = stageMessages([
  "RUNTIME_WAITING_NODES",
  "RUNTIME_WAITING_CPU",
  "RUNTIME_WAITING_MEMORY",
  "RUNTIME_WAITING_DISK",
  "RUNTIME_WAITING_SLOTS",
  "RUNTIME_WAITING_SCHEDULER",
]);
const startupPhases = stageMessages([
  "WORKLOAD_WAITING_SCHEDULER",
  "WORKLOAD_WAITING_REGISTRY",
  "WORKLOAD_PREPARING_WORKSPACE",
]);
type PhaseNode = Pick<RunNode, "type" | "state" | "progressSummary">;
function currentPhase(
  nodes: readonly PhaseNode[] | undefined,
  state: RunNode["state"],
  messages: ReadonlyMap<string, string>,
) {
  for (const node of nodes ?? []) {
    if (
      node.type !== "AGENT_EXECUTION" ||
      node.state !== state ||
      !node.progressSummary
    )
      continue;
    const phase = messages.get(node.progressSummary);
    if (phase) return phase;
  }
  return undefined;
}

export function runtimeStartupMessage(
  run?: Pick<Run, "state">,
  nodes?: readonly PhaseNode[],
): string | undefined {
  return run?.state === "RUNNING"
    ? currentPhase(nodes, "RUNNING", startupPhases)
    : undefined;
}

// После исчерпания попыток прежняя причина ожидания может ещё находиться в кэше.
// Проверяем состояние именно этой сессии, текст модели не меняет статус.
export function runtimeQueueMessage(
  run?: Pick<Run, "state" | "queueReason"> &
    Partial<Pick<Run, "sessionRef" | "sessionReadiness">>,
  nodes?: readonly PhaseNode[],
): string | undefined {
  // При прямом запуске корень уже активен, пока исполнитель ждёт папку.
  if (!run || (run.state !== "QUEUED" && run.state !== "RUNNING"))
    return undefined;
  if (run.queueReason === "SAVING_WORKSPACE")
    return run.sessionReadiness?.reason === "WORKSPACE_SNAPSHOT_FAILED" &&
      run.sessionReadiness.sessionRef === run.sessionRef
      ? undefined
      : "i18n:RUNTIME_SAVING_WORKSPACE";
  if (run.queueReason === "RESTORING_WORKSPACE")
    return "i18n:RUNTIME_RESTORING_WORKSPACE";
  if (run.state !== "QUEUED") return undefined;
  switch (run.queueReason) {
    case "WAITING_RESOURCES":
      return (
        currentPhase(nodes, "QUEUED", resourceReasons) ??
        "i18n:RUNTIME_WAITING_CAPACITY"
      );
    case "REQUEST_EXCEEDS_CAPACITY":
      return "i18n:RUNTIME_REQUEST_EXCEEDS_CAPACITY";
    case "PREPARING_IMAGES":
      return "i18n:RUNTIME_PREPARING_IMAGES";
    default:
      return undefined;
  }
}

type QueueWork = Pick<
  LogicalWork,
  "projectRef" | "rootRunRef" | "latestRunRef" | "executionRootRefs" | "state"
>;

// Логическая работа объединяет несколько запусков. Не переносим причину
// ожидания отдельной ветки на всю работу или на другую область видимости.
export function logicalWorkQueueMessages(
  works: readonly QueueWork[],
  liveRuns: readonly Run[],
): Map<string, string> {
  const hints = new Map<string, string>();
  const byRef = new Map(liveRuns.map((run) => [run.ref, run]));
  for (const work of works) {
    const run = byRef.get(work.rootRunRef);
    if (
      !run ||
      work.state !== "QUEUED" ||
      run.projectRef !== work.projectRef ||
      run.parentRunRef ||
      run.rootRunRef !== run.ref ||
      run.ref !== work.latestRunRef ||
      work.executionRootRefs.length !== 1 ||
      work.executionRootRefs[0] !== run.ref
    )
      continue;
    const message = runtimeQueueMessage(run);
    if (message) hints.set(work.rootRunRef, message);
  }
  return hints;
}
