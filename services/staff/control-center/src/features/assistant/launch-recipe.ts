import { readAttachmentSet } from "@/shared/api/attachment-sets";
import { requestSignal } from "@/shared/api/client";
import { getAgent, getProject } from "@/shared/api/generated/openapi/sdk.gen";
import type {
  AttachmentSetItem,
  Workflow,
} from "@/shared/api/generated/openapi/types.gen";
import { unwrap } from "@/shared/api/problem";

interface LaunchRecipeScope {
  projectRef: string;
  targetType: "WORKFLOW" | "AGENT";
  coordinatorRef?: string;
  attachmentSetRef?: string;
}

export function launchWorkflowPublication(
  workflow:
    | Pick<
        Workflow,
        "publishedRevisionRef" | "revisionRef" | "coordinatorAgentRef"
      >
    | undefined,
  revisionRef: string,
  coordinatorRef: string,
): "PENDING" | "UNPINNED" | "STALE" | "CURRENT" {
  if (!workflow) return "PENDING";
  if (!revisionRef || !coordinatorRef) return "UNPINNED";
  return workflow.publishedRevisionRef === revisionRef &&
    workflow.revisionRef === revisionRef &&
    workflow.coordinatorAgentRef === coordinatorRef
    ? "CURRENT"
    : "STALE";
}

async function readProjectName(projectRef: string, signal: AbortSignal) {
  const { data } = await unwrap(
    getProject({ path: { projectRef }, signal: requestSignal(signal) }),
  );
  if (data.ref !== projectRef)
    throw new Error("Launch recipe project mismatch");
  return data.name;
}

async function readCoordinatorName(
  projectRef: string,
  agentRef: string,
  signal: AbortSignal,
) {
  const { data } = await unwrap(
    getAgent({ path: { agentRef }, signal: requestSignal(signal) }),
  );
  if (data.ref !== agentRef || data.projectRef !== projectRef)
    throw new Error("Launch recipe coordinator mismatch");
  return data.name;
}

async function readRecipeFiles(
  scope: LaunchRecipeScope,
  signal: AbortSignal,
): Promise<AttachmentSetItem[]> {
  if (!scope.attachmentSetRef) return [];
  const set = await readAttachmentSet(scope.attachmentSetRef, signal);
  if (
    set.ref !== scope.attachmentSetRef ||
    set.projectRef !== scope.projectRef ||
    set.purpose !==
      (scope.targetType === "WORKFLOW" ? "WORKFLOW_INPUT" : "RUN_INPUT") ||
    set.state !== "FINALIZED" ||
    set.itemCount !== set.items.length
  )
    throw new Error("Launch recipe attachment manifest mismatch");
  return [...set.items].sort(
    (first, second) => first.position - second.position,
  );
}

export async function readLaunchRecipeDetails(
  scope: LaunchRecipeScope,
  signal: AbortSignal,
) {
  const [project, coordinator, files] = await Promise.allSettled([
    readProjectName(scope.projectRef, signal),
    scope.coordinatorRef
      ? readCoordinatorName(scope.projectRef, scope.coordinatorRef, signal)
      : undefined,
    readRecipeFiles(scope, signal),
  ]);
  signal.throwIfAborted();
  return {
    projectName: project.status === "fulfilled" ? project.value : undefined,
    coordinatorName:
      coordinator.status === "fulfilled" ? coordinator.value : undefined,
    files: files.status === "fulfilled" ? files.value : undefined,
  };
}
