import type { ChatExecutionHistory } from "./logical-chat";
import { isRunnerServiceArtifact } from "@/shared/api/artifact-admission";
import { executionKey, type RunActivityItem } from "./run-activity";
import { readWithRetry } from "@/shared/api/read-retry";
import type { Run, RunGraph } from "@/shared/api/generated/openapi/types.gen";

// Имена отчётов зарезервированы только в корне выдачи исполнителя.
// При неполной привязке, ошибке или карантине оставляем карточку в чате.
export function isServiceArtifact(
  item: Pick<
    RunActivityItem,
    | "eventType"
    | "messageKind"
    | "state"
    | "artifact"
    | "artifactRef"
    | "execution"
  >,
  projectRef?: string,
): boolean {
  const artifact = item.artifact;
  return Boolean(
    item.eventType === "ARTIFACT_AVAILABLE" &&
    item.messageKind === "ARTIFACT" &&
    item.state !== "FAILED" &&
    item.state !== "CANCELLED" &&
    artifact &&
    isRunnerServiceArtifact(artifact) &&
    item.artifactRef &&
    item.artifactRef === artifact.ref &&
    executionKey(item.execution) &&
    artifact.runRef === item.execution?.runRef &&
    artifact.sessionRef === item.execution?.sessionRef &&
    (!projectRef || artifact.projectRef === projectRef),
  );
}

export function runArtifactReferences(
  run: Run,
  graph: RunGraph,
  executions: readonly ChatExecutionHistory[] = [],
  debug = false,
): string[] {
  if (graph.runRef !== run.rootRunRef && graph.runRef !== run.ref)
    throw new Error("Run artifact graph identity mismatch");
  const service = new Set<string>();
  const required = new Set<string>();
  const refs = [
    ...run.artifactRefs,
    ...graph.nodes.flatMap((node) => node.artifactRefs),
  ];
  // Продолжение может быть другим техническим корнем той же работы.
  // Список выполнений уже проверен при чтении логического чата.
  if (
    executions.some(
      (entry) => entry.run.ref === run.ref || entry.run.ref === run.rootRunRef,
    )
  ) {
    for (const entry of executions) {
      if (entry.run.projectRef !== run.projectRef) continue;
      refs.push(...runArtifactReferences(entry.run, entry.graph));
      for (const event of entry.events) {
        if (!event.artifactRef || event.type !== "ARTIFACT_AVAILABLE") continue;
        refs.push(event.artifactRef);
        // В журнал уже включены путь папки, проверка версии и допуск.
        // Если версия сменилась, у снимка нет доступного скачивания.
        if (
          !debug &&
          entry.run.state === "SUCCEEDED" &&
          event.artifact?.nextActions.includes("DOWNLOAD") &&
          isServiceArtifact(
            {
              ...event,
              eventType: event.type,
              state: event.nodeState ?? event.runState,
            },
            run.projectRef,
          )
        )
          service.add(event.artifactRef);
        else required.add(event.artifactRef);
      }
    }
  }
  if (refs.some((ref) => !/^[A-Za-z0-9_-]{8,128}$/.test(ref)))
    throw new Error("Run artifact reference is invalid");
  return [...new Set(refs)].filter(
    (ref) => !service.has(ref) || required.has(ref),
  );
}

// Ограничивается число одновременных чтений, но не теряются ссылки снимка.
export async function hydrateRunArtifacts(
  refs: readonly string[],
  read: (ref: string) => Promise<unknown>,
  signal: AbortSignal,
): Promise<void> {
  let cursor = 0;
  async function worker(): Promise<void> {
    while (cursor < refs.length) {
      signal.throwIfAborted();
      const ref = refs[cursor++];
      if (ref) await readWithRetry(() => read(ref), [0, 1000, 2000], signal);
      signal.throwIfAborted();
    }
  }
  await Promise.all(Array.from({ length: Math.min(4, refs.length) }, worker));
}
