import {
  listArtifacts,
  listProjects,
  listRuns,
  getRun,
} from "@/shared/api/generated/openapi/sdk.gen";
import { requestSignal } from "@/shared/api/client";
import { unwrap } from "@/shared/api/problem";
import type {
  Artifact,
  ProjectPage,
  Run,
  RunPage,
} from "@/shared/api/generated/openapi/types.gen";
export async function projects(
  query: string,
  pageToken: string | undefined,
  signal: AbortSignal,
  pageSize = 40,
): Promise<ProjectPage> {
  return (
    await unwrap(
      listProjects({
        query: { query, pageToken, pageSize },
        signal: requestSignal(signal),
      }),
    )
  ).data;
}
export async function artifacts(
  projectRef: string,
  query: string,
  pageToken: string | undefined,
  signal: AbortSignal,
  pageSize = 40,
): Promise<{ items: Artifact[]; nextPageToken?: string }> {
  const page = (
    await unwrap(
      listArtifacts({
        path: { projectRef },
        query: { query, pageToken, pageSize, lifecycleState: "ACTIVE" },
        signal: requestSignal(signal),
      }),
    )
  ).data;
  if (
    page.items.some(
      (item) =>
        item.projectRef !== projectRef ||
        item.lifecycleState !== "ACTIVE" ||
        !Number.isSafeInteger(item.revision) ||
        item.revision < 1,
    )
  )
    throw new Error("Invalid Skill artifact selection");
  return page;
}

export async function runs(
  projectRef: string,
  query: string,
  pageToken: string | undefined,
  signal: AbortSignal,
  pageSize = 40,
): Promise<RunPage> {
  const page = (
    await unwrap(
      listRuns({
        query: { projectRef, query, pageToken, pageSize },
        signal: requestSignal(signal),
      }),
    )
  ).data;
  if (page.items.some((item) => item.projectRef !== projectRef))
    throw new Error("Invalid memory source run scope");
  return page;
}
export async function sourceRun(
  projectRef: string,
  runRef: string,
  signal: AbortSignal,
): Promise<Run> {
  const item = (
    await unwrap(getRun({ path: { runRef }, signal: requestSignal(signal) }))
  ).data;
  if (item.projectRef !== projectRef || item.ref !== runRef)
    throw new Error("Invalid memory source run scope");
  return item;
}
