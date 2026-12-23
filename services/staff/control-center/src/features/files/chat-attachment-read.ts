import type {
  Artifact,
  AttachmentSetItem,
  AttachmentSetPurpose,
} from "@/shared/api/generated/openapi/types.gen";
import { readAttachmentSet } from "@/shared/api/attachment-sets";
import {
  loadArtifactRevisionPage,
  readProjectArtifact,
} from "@/shared/api/artifact-revisions";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";

interface AttachmentScope {
  attachmentSetRef: string;
  projectRef?: string;
  purpose: AttachmentSetPurpose | readonly AttachmentSetPurpose[];
}

export async function findVersion(
  item: Pick<AttachmentSetItem, "artifactRef" | "artifactRevision" | "digest">,
  projectRef: string | undefined,
  signal: AbortSignal,
): Promise<Artifact> {
  const artifact = await readProjectArtifact(
    projectRef,
    item.artifactRef,
    signal,
  );
  if (
    artifact.revision === item.artifactRevision &&
    artifact.digest === item.digest
  )
    return artifact;
  const visited = new Set<string>();
  let token: string | undefined;
  do {
    const page = await loadArtifactRevisionPage(artifact.ref, token, signal);
    const matching = page.items.find(
      (entry) =>
        entry.revision === item.artifactRevision &&
        entry.digest === item.digest,
    );
    if (matching)
      return {
        ...artifact,
        fileName: matching.fileName,
        mediaType: matching.mediaType,
        sizeBytes: matching.sizeBytes,
        digest: matching.digest,
        scanState: matching.scanState,
        source: matching.source,
        revision: matching.revision,
        currentRevisionRef: matching.ref,
        previewAvailable: matching.previewAvailable,
        captureOrigin: matching.captureOrigin,
      };
    token = page.nextPageToken;
    if (token && visited.has(token)) break;
    if (token) visited.add(token);
  } while (token);
  throw new Error("Work attachment version is unavailable");
}

async function readFiles(
  { attachmentSetRef, projectRef, purpose }: AttachmentScope,
  signal: AbortSignal,
) {
  const set = await readAttachmentSet(attachmentSetRef, signal);
  signal.throwIfAborted();
  if (
    set.ref !== attachmentSetRef ||
    set.projectRef !== projectRef ||
    (typeof purpose === "string"
      ? set.purpose !== purpose
      : !purpose.includes(set.purpose)) ||
    set.state !== "FINALIZED" ||
    set.items.length !== set.itemCount
  )
    throw new Error("Work attachment set scope is invalid");
  const resolved = await Promise.allSettled(
    set.items.map((item) => findVersion(item, projectRef, signal)),
  );
  signal.throwIfAborted();

  return { set, resolved };
}

interface PendingRead {
  controller: AbortController;
  signal: AbortSignal;
  readers: number;
  result: ReturnType<typeof readFiles>;
}

// Повтор запуска может ссылаться на тот же исходный набор. Объединяем только
// пересекающиеся чтения. После ответа следующее открытие заново проверит права.
const pending = new Map<string, PendingRead>();

export async function readChatFiles(
  scope: AttachmentScope,
  reader: AbortSignal,
) {
  reader.throwIfAborted();
  const key = JSON.stringify([
    scope.projectRef,
    scope.attachmentSetRef,
    scope.purpose,
  ]);
  let active = pending.get(key);
  if (!active || active.signal.aborted) {
    const controller = new AbortController();
    const signal = AbortSignal.any([controller.signal, ownerRequestSignal()]);
    const result = readFiles(scope, signal).finally(() => {
      if (pending.get(key)?.controller === controller) pending.delete(key);
    });
    active = { controller, signal, readers: 0, result };
    pending.set(key, active);
  }
  const entry = active;
  entry.readers++;
  let released = false;
  const release = () => {
    if (released) return;
    released = true;
    if (--entry.readers === 0) entry.controller.abort();
  };
  reader.addEventListener("abort", release, { once: true });
  try {
    const value = await entry.result;
    reader.throwIfAborted();
    entry.signal.throwIfAborted();
    return value;
  } finally {
    reader.removeEventListener("abort", release);
    release();
  }
}
