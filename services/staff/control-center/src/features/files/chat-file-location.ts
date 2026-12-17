import { validSegment } from "./result-folder";
import type { Artifact } from "@/shared/api/generated/openapi/types.gen";
import type { VfsFolderLocation } from "./vfs-location";
import { artifactSourcesForTab, type FileTab } from "./model";

export function artifactTab(
  source: Artifact["source"],
): Exclude<FileTab, "TRASH"> {
  if (artifactSourcesForTab("RESULTS").includes(source)) return "RESULTS";
  if (artifactSourcesForTab("KNOWLEDGE").includes(source)) return "KNOWLEDGE";
  return "FILES";
}

// Путь — только начальная позиция. Список и разрешённые действия читает VfsBrowser.
export function chatFileFolders(
  artifact: Pick<Artifact, "projectRef" | "source" | "runRef" | "folderPath">,
  projectLabel: string,
  runLabel: string,
): VfsFolderLocation[] {
  const { projectRef, runRef, source } = artifact;
  const valid = /^[A-Za-z0-9_-]{8,96}$/;
  if (!projectRef || !valid.test(projectRef)) return [];
  const root = `/projects/${projectRef}`;
  const folders = [{ path: root, name: projectLabel }];
  if (!runRef) return [...folders, { path: root + "/files", name: "files" }];
  if (!valid.test(runRef) || artifactTab(source) !== "RESULTS") return folders;
  const run = `${root}/runs/${runRef}`;
  const trail = [
    ...folders,
    { path: root + "/runs", name: "runs" },
    { path: run, name: runLabel },
    { path: run + "/workspace", name: "workspace" },
    { path: run + "/workspace/results", name: "results" },
  ];
  const parts = artifact.folderPath?.split("/") ?? [];
  if (parts.length <= 16 && parts.every(validSegment)) {
    let path = run + "/workspace/results";
    for (const name of parts) {
      path += "/dir:" + name;
      trail.push({ path, name });
    }
  }
  return trail;
}
