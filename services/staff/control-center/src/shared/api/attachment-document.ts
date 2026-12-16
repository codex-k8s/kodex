import { artifactContentAdmitted } from "./artifact-admission";
import {
  downloadRevisionContent,
  readArtifactRevision,
  readProjectArtifact,
} from "./artifact-revisions";
import { queryEffectiveAccess } from "./generated/openapi/sdk.gen";
import { csrfToken } from "./mutation";
import { requestSignal } from "./client";
import { unwrap } from "./problem";
import type { Artifact, ArtifactRevision } from "./generated/openapi/types.gen";
import { maximumDocumentPreviewBytes } from "@/shared/lib/document-preview";
import {
  documentFormat,
  isUnsupportedArchive,
} from "@/shared/lib/document-import";

export function documentAccessProblem(
  selected: Artifact | undefined,
  projectRef?: string,
): "large" | "access" | "unsupported" | undefined {
  if (
    selected &&
    typeof selected.fileName === "string" &&
    typeof selected.mediaType === "string" &&
    isUnsupportedArchive({ name: selected.fileName, type: selected.mediaType })
  )
    return "unsupported";
  if (selected && selected.sizeBytes > maximumDocumentPreviewBytes)
    return "large";
  if (
    !selected ||
    selected.projectRef !== projectRef ||
    typeof selected.ref !== "string" ||
    typeof selected.currentRevisionRef !== "string" ||
    typeof selected.fileName !== "string" ||
    !selected.fileName ||
    typeof selected.mediaType !== "string" ||
    !selected.mediaType ||
    !/^[A-Za-z0-9_-]{1,128}$/.test(selected.ref) ||
    !/^[A-Za-z0-9_-]{1,128}$/.test(selected.currentRevisionRef) ||
    !Number.isSafeInteger(selected.version) ||
    selected.version < 1 ||
    !Number.isSafeInteger(selected.revision) ||
    selected.revision < 1 ||
    !Number.isSafeInteger(selected.sizeBytes) ||
    selected.sizeBytes < 1 ||
    !/^sha256:[a-f0-9]{64}$/.test(selected.digest) ||
    selected.lifecycleState !== "ACTIVE" ||
    !artifactContentAdmitted(selected.scanState) ||
    !Array.isArray(selected.nextActions) ||
    !selected.nextActions.includes("DOWNLOAD") ||
    !documentFormat({ name: selected.fileName, type: selected.mediaType })
  )
    return "access";
}

function matches(selected: Artifact, revision: Artifact | ArtifactRevision) {
  return (
    selected.fileName === revision.fileName &&
    selected.mediaType === revision.mediaType &&
    selected.sizeBytes === revision.sizeBytes &&
    selected.digest === revision.digest &&
    selected.revision === revision.revision &&
    selected.source === revision.source &&
    selected.scanState === revision.scanState
  );
}

export async function assertDocumentAccess(
  selected: Artifact,
  projectRef: string | undefined,
  signal: AbortSignal,
) {
  signal.throwIfAborted();
  if (documentAccessProblem(selected, projectRef))
    throw new Error("Document access denied");
  const artifact = await readProjectArtifact(projectRef, selected.ref, signal);
  signal.throwIfAborted();
  if (
    documentAccessProblem(artifact, projectRef) ||
    artifact.currentRevisionRef !== selected.currentRevisionRef ||
    artifact.version !== selected.version ||
    !matches(selected, artifact)
  )
    throw new Error("Document selection is stale");
}

export async function readAttachmentDocument(
  selected: Artifact,
  projectRef: string | undefined,
  signal: AbortSignal,
): Promise<File> {
  await assertDocumentAccess(selected, projectRef, signal);
  const revision = await readArtifactRevision(
    selected.ref,
    selected.currentRevisionRef,
    signal,
  );
  signal.throwIfAborted();
  if (!matches(selected, revision))
    throw new Error("Document revision mismatch");
  const content = await downloadRevisionContent(revision, "DOWNLOAD", signal);
  signal.throwIfAborted();
  const hash = await crypto.subtle.digest(
    "SHA-256",
    await content.arrayBuffer(),
  );
  signal.throwIfAborted();
  const digest = Array.from(new Uint8Array(hash), (byte) =>
    byte.toString(16).padStart(2, "0"),
  ).join("");
  if (`sha256:${digest}` !== selected.digest)
    throw new Error("Document digest mismatch");
  return new File([content], selected.fileName, { type: selected.mediaType });
}

// Решение для текущего участника запрашивается до отправки байтов.
// При фактической загрузке право повторно проверяет владелец артефакта.
export async function assertDocumentUploadAccess(
  projectRef: string | undefined,
  signal: AbortSignal,
) {
  signal.throwIfAborted();
  const permissionKey = "artifact.upload";
  const { data } = await unwrap(
    queryEffectiveAccess({
      body: {
        target: projectRef
          ? { kind: "PROJECT", projectRef }
          : { kind: "ORGANIZATION" },
        permissionKeys: [permissionKey],
      },
      headers: { "X-CSRF-Token": csrfToken() },
      signal: requestSignal(signal),
    }),
  );
  signal.throwIfAborted();
  const [decision] = data.items;
  if (
    data.items.length !== 1 ||
    decision?.permissionKey !== permissionKey ||
    decision.decision !== "ALLOWED" ||
    decision.target.kind !== (projectRef ? "PROJECT" : "ORGANIZATION") ||
    decision.target.projectRef !== projectRef ||
    decision.target.resourceKind ||
    decision.target.resourceRef
  )
    throw new Error("Document upload access denied");
}
