import { canDownloadArtifact } from "@/features/files/model";
import type {
  Artifact,
  WorkflowAcceptedResult,
  Run,
  RunEvent,
  RunGraph,
} from "@/shared/api/generated/openapi/types.gen";
import { isRunnerServiceArtifact } from "@/shared/api/artifact-admission";
import { buildRunTranscriptItems, executionKey } from "./run-activity";

// Состояние берём из той же пары квитанции и события, что и в журнале.
// Сообщение сотрудника или одобрение сами по себе не подтверждают запись.
export function hasUnknownAction(
  run: Run,
  graph: RunGraph,
  events: Record<number, RunEvent>,
): boolean {
  if (graph.runRef !== run.rootRunRef) return false;
  const relevant = Object.values(events).filter(
    (event) =>
      event.runRef === graph.runRef &&
      event.sequence <= graph.sequence &&
      (run.ref === graph.runRef || event.execution?.runRef === run.ref) &&
      (event.integrationInvocationRef ||
        event.toolCall?.tool === "invoke_integration"),
  );
  if (!relevant.length) return false;
  return buildRunTranscriptItems(relevant, {
    nodes: graph.nodes,
    graphRootRunRef: graph.runRef,
  }).some((item) => item.integrationOutcome === "NEEDS_ATTENTION");
}

export function elapsedRunTime(
  run: Pick<Run, "createdAt" | "finishedAt">,
): string | undefined {
  if (!run.finishedAt) return;
  const elapsed = Date.parse(run.finishedAt) - Date.parse(run.createdAt);
  if (!Number.isFinite(elapsed) || elapsed < 0) return;
  const total = Math.floor(elapsed / 1000);
  return [Math.floor(total / 3600), Math.floor(total / 60) % 60, total % 60]
    .map((value) => String(value).padStart(2, "0"))
    .join(":");
}

// Учитываем только подтверждённую текущую попытку. Исторический PASS
// остаётся видимым в деталях своего этапа и не переносится на новый SHA.
export function currentStageProgress(graph: RunGraph) {
  const incoming = new Map<string, string[]>();
  const stageAttempts = new Map<string, number>();
  const active: string[] = [];
  let accepted = 0;
  let published = false;
  let rework = false;
  const sessions = new Map(graph.nodes.map((node) => [node.ref, node]));
  for (const edge of graph.edges) {
    if (edge.type !== "WAITING_FOR" && edge.type !== "RETRY_OF") continue;
    const source = sessions.get(edge.sourceNodeRef);
    if (
      !source ||
      source.ref === edge.targetNodeRef ||
      !sessions.has(edge.targetNodeRef)
    )
      continue;
    // Сервер начинает новый запуск с технической попытки 1. Для повтора
    // этапа используем номер из проверенной связи, а не имя сотрудника.
    if (edge.type === "RETRY_OF" && edge.serverWorkflowRetry) {
      stageAttempts.set(
        edge.targetNodeRef,
        edge.serverWorkflowRetry.businessAttempt,
      );
      continue;
    }
    const names = incoming.get(edge.targetNodeRef) ?? [];
    if (!names.includes(source.displayName)) names.push(source.displayName);
    incoming.set(edge.targetNodeRef, names);
  }
  for (const node of graph.nodes) {
    if (node.state === "RUNNING") active.push(node.displayName);
    if (node.workflowResults?.some((result) => result.effectiveState))
      published = true;
    const current = (node.workflowResults ?? []).filter(
      (attempt) => attempt.effectiveState === "CURRENT",
    );
    if (current.length === 1 && current[0]?.accepted) accepted++;
    if (
      node.workflowResults?.some(
        (attempt) => attempt.effectiveState === "REWORK_PENDING",
      )
    )
      rework = true;
  }
  return { incoming, stageAttempts, active, accepted, rework, published };
}

// Файл результата может быть замещён новой редакцией. Карточка открывает
// только совпавшую версию с тем же дайджестом и действующим правом чтения.
export function stageFile(
  result: WorkflowAcceptedResult,
  artifacts: Artifact[],
  projectRef?: string,
) {
  if (
    !projectRef ||
    !result.artifactRef ||
    !result.artifactRevision ||
    !/^[0-9a-f]{64}$/.test(result.digest)
  )
    return;
  return artifacts.find(
    (item) =>
      item.projectRef === projectRef &&
      item.ref === result.artifactRef &&
      item.currentRevisionRef === result.artifactRevision &&
      item.digest.replace(/^sha256:/, "") === result.digest &&
      canDownloadArtifact(item),
  );
}

// У отдельных сотрудников нет журнала обязательных результатов. Связываем
// опубликованную редакцию с тем ходом, где сотрудник передал файл.
export function executionFiles(
  graph: RunGraph,
  events: Record<number, RunEvent>,
  artifacts: Artifact[],
  projectRef?: string,
) {
  const files = new Map<string, Artifact[]>();
  if (!projectRef || !artifacts.length) return files;
  const nodes = new Map(graph.nodes.map((node) => [node.ref, node]));
  const available = new Map(artifacts.map((file) => [file.ref, file]));
  for (const event of Object.values(events)) {
    const { execution, artifact } = event;
    if (
      !artifact ||
      !execution ||
      !executionKey(execution) ||
      event.type !== "ARTIFACT_AVAILABLE" ||
      event.messageKind !== "ARTIFACT" ||
      event.runRef !== graph.runRef ||
      event.run.ref !== event.runRef ||
      event.sequence > graph.sequence ||
      event.nodeRef !== execution.nodeRef ||
      event.artifactRef !== artifact.ref ||
      artifact.projectRef !== projectRef ||
      artifact.runRef !== execution.runRef ||
      artifact.sessionRef !== execution.sessionRef ||
      isRunnerServiceArtifact(artifact)
    )
      continue;
    const node = nodes.get(execution.nodeRef);
    if (
      !node ||
      node.workflowResults?.length ||
      node.runRef !== execution.runRef ||
      node.turnRef !== execution.turnRef ||
      node.attempt !== execution.attempt ||
      !node.artifactRefs.includes(artifact.ref)
    )
      continue;
    const current = available.get(artifact.ref);
    if (
      !current ||
      current.projectRef !== projectRef ||
      current.runRef !== artifact.runRef ||
      current.sessionRef !== artifact.sessionRef ||
      current.currentRevisionRef !== artifact.currentRevisionRef ||
      current.digest !== artifact.digest ||
      isRunnerServiceArtifact(current) ||
      !canDownloadArtifact(current)
    )
      continue;
    const items = files.get(node.ref) ?? [];
    if (!items.includes(current)) items.push(current);
    files.set(node.ref, items);
  }
  return files;
}

// Снимок WebSocket может заменить граф, опередив историю. Читаем журнал
// только для доступных файлов, которым для показа нужна привязка к ходу.
// Изменение счётчика графа без новой выдачи не должно запускать опрос.
export function executionFileHistoryKey(
  graph: RunGraph,
  artifacts: Artifact[],
  projectRef?: string,
) {
  if (!projectRef || !artifacts.length) return;
  const files = new Map(artifacts.map((file) => [file.ref, file]));
  const keys: string[][] = [];
  for (const node of graph.nodes) {
    if (node.type !== "AGENT_EXECUTION" || node.workflowResults?.length)
      continue;
    for (const ref of node.artifactRefs) {
      const file = files.get(ref);
      if (
        !file ||
        file.projectRef !== projectRef ||
        file.runRef !== node.runRef ||
        !file.sessionRef ||
        isRunnerServiceArtifact(file) ||
        !canDownloadArtifact(file)
      )
        continue;
      keys.push([node.ref, ref, file.currentRevisionRef]);
    }
  }
  return keys.length ? JSON.stringify([graph.runRef, keys]) : undefined;
}
