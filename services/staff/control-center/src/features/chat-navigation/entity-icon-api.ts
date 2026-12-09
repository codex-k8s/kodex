import { requestSignal } from "@/shared/api/client";
import {
  setProjectIcon,
  setWorkflowIcon,
} from "@/shared/api/generated/openapi/sdk.gen";
import type {
  Project,
  Workflow,
} from "@/shared/api/generated/openapi/types.gen";
import { mutateWithRetry } from "@/shared/api/mutation";
import { versionedMutationHeaders } from "@/shared/api/versioned-mutation-headers";

export function resourceIconPath(value?: string): string | undefined {
  return value &&
    /^\/api\/v1\/artifacts\/[A-Za-z0-9_-]{8,96}\/revisions\/[A-Za-z0-9_-]{8,96}\/content\?purpose=PREVIEW$/.test(
      value,
    )
    ? value
    : undefined;
}

export async function saveProjectIcon(
  project: Project,
  artifactRef: string | undefined,
  signal: AbortSignal,
): Promise<Project> {
  const response = await mutateWithRetry(
    (headers) =>
      setProjectIcon({
        path: { projectRef: project.ref },
        body: { artifactRef },
        headers: versionedMutationHeaders(headers),
        signal: requestSignal(signal),
      }),
    project.version,
  );
  return response.data;
}

export async function saveWorkflowIcon(
  workflow: Workflow,
  artifactRef: string | undefined,
  signal: AbortSignal,
): Promise<Workflow> {
  const response = await mutateWithRetry(
    (headers) =>
      setWorkflowIcon({
        path: { projectRef: workflow.projectRef, workflowRef: workflow.ref },
        body: { artifactRef },
        headers: versionedMutationHeaders(headers),
        signal: requestSignal(signal),
      }),
    workflow.version,
  );
  return response.data;
}
