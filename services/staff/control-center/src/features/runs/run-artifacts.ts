import type { ChatExecutionHistory } from "./logical-chat";
import { readWithRetry } from "@/shared/api/read-retry";
import type { Run, RunGraph } from "@/shared/api/generated/openapi/types.gen";

export function runArtifactReferences(
  run: Run,
  graph: RunGraph,
  executions: readonly ChatExecutionHistory[] = [],
): string[] {
  if (graph.runRef !== run.rootRunRef && graph.runRef !== run.ref)
    throw new Error("Run artifact graph identity mismatch");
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
        if (event.artifactRef && event.type === "ARTIFACT_AVAILABLE")
          refs.push(event.artifactRef);
      }
    }
  }
  if (refs.some((ref) => !/^[A-Za-z0-9_-]{8,128}$/.test(ref)))
    throw new Error("Run artifact reference is invalid");
  return [...new Set(refs)];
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
