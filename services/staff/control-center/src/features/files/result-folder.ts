import type { Artifact } from "@/shared/api/generated/openapi/types.gen";
import { artifactContentAdmitted } from "@/shared/api/artifact-admission";

export interface ResultFolder {
  projectRef: string;
  runRef: string;
  name: string;
  path: string;
}

export function validSegment(name: string): boolean {
  return !!name && !/[\p{Cc}\\/]/u.test(name) && name !== "." && name !== "..";
}

export function resultFolder(artifact?: Artifact): ResultFolder | undefined {
  if (
    !artifact ||
    artifact.source !== "AGENT_RESULT" ||
    !artifact.folderPath ||
    artifact.lifecycleState !== "ACTIVE" ||
    !artifactContentAdmitted(artifact.scanState)
  )
    return;
  const { projectRef, runRef, folderPath } = artifact;
  if (
    !projectRef ||
    !runRef ||
    ![projectRef, runRef].every((id) => /^[A-Za-z0-9_-]{8,96}$/.test(id))
  )
    return;
  const parts = folderPath.split("/");
  if (parts.length > 16 || !parts.every(validSegment)) return;
  const [name] = parts;
  if (!name) return;
  return {
    projectRef,
    runRef,
    name,
    path: `/projects/${projectRef}/runs/${runRef}/workspace/results/dir:${name}`,
  };
}

// События остаются в истории. Объединение применяется только к успешным
// результатам одного запуска. Заблокированные документы видны отдельно.
export function groupResultFolders<
  T extends { artifact?: Artifact; state?: string },
>(items: readonly T[], projectRef?: string) {
  const seen = new Set<string>();
  const groups = new Map<T, ResultFolder | null>();
  for (const item of items) {
    if (item.state === "FAILED" || item.state === "CANCELLED") continue;
    const folder = resultFolder(item.artifact);
    if (!folder || (projectRef && folder.projectRef !== projectRef)) continue;
    groups.set(item, seen.has(folder.path) ? null : folder);
    seen.add(folder.path);
  }
  return groups;
}
