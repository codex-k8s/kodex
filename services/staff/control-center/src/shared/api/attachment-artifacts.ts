import {
  artifactContentAdmitted,
  isRunnerServiceArtifact,
} from "@/shared/api/artifact-admission";
import { requestSignal } from "@/shared/api/client";
import {
  getArtifact,
  listArtifacts,
  listOrganizationArtifacts,
} from "@/shared/api/generated/openapi/sdk.gen";
import type { Artifact } from "@/shared/api/generated/openapi/types.gen";
import { unwrap } from "@/shared/api/problem";
import type {
  AsyncEntityLoader,
  AsyncEntityPage,
  AsyncEntityPickerItem,
} from "@/shared/ui/async-entity-picker";

export interface AttachmentArtifactPickerItem extends AsyncEntityPickerItem {
  artifact: Artifact;
}

function combinedSignal(signal: AbortSignal): AbortSignal {
  return AbortSignal.any([signal, requestSignal()]);
}

function optionalQuery(query: string): string | undefined {
  const value = query.trim();
  return value || undefined;
}

function isAttachable(artifact: Artifact): boolean {
  return (
    artifact.lifecycleState === "ACTIVE" &&
    artifactContentAdmitted(artifact.scanState)
  );
}

function toPickerItem(artifact: Artifact): AttachmentArtifactPickerItem {
  return {
    artifact,
    description: artifact.mediaType,
    id: artifact.ref,
    label: artifact.fileName,
  };
}

export async function restoreAttachmentArtifact(
  ref: string,
  projectRef: string | undefined,
  signal: AbortSignal,
): Promise<AttachmentArtifactPickerItem> {
  const { data } = await unwrap(
    getArtifact({
      path: { artifactRef: ref },
      signal: combinedSignal(signal),
    }),
  );
  signal.throwIfAborted();
  if (data.ref !== ref || data.projectRef !== projectRef || !isAttachable(data))
    throw new Error("Attachment is outside the current draft scope");
  return toPickerItem(data);
}

export function createAttachmentArtifactLoader(
  projectRef?: string,
  options: { showUnavailable?: boolean } = {},
): AsyncEntityLoader<AttachmentArtifactPickerItem> {
  const minimumPageSize = 40;
  return async ({ cursor, query, signal, pageSize = minimumPageSize }) => {
    const visitedPageTokens = new Set(cursor ? [cursor] : []);
    const searchQuery = optionalQuery(query);

    async function loadAttachablePage(
      pageToken?: string,
    ): Promise<AsyncEntityPage<AttachmentArtifactPickerItem>> {
      const query = {
        lifecycleState: "ACTIVE" as const,
        // В маленькой панели видны 2–3 строки. Сервер также возвращает
        // служебные файлы, поэтому берём запас метаданных до фильтрации.
        pageSize: Math.max(minimumPageSize, pageSize),
        ...(pageToken ? { pageToken } : {}),
        ...(searchQuery ? { query: searchQuery } : {}),
      };
      const response = await unwrap(
        projectRef
          ? listArtifacts({
              path: { projectRef },
              query,
              signal: combinedSignal(signal),
            })
          : listOrganizationArtifacts({
              query,
              signal: combinedSignal(signal),
            }),
      );
      signal.throwIfAborted();
      const items = response.data.items
        .filter(
          (artifact) =>
            !isRunnerServiceArtifact(artifact) &&
            (options.showUnavailable || isAttachable(artifact)),
        )
        .map(toPickerItem);
      const candidateCursor = response.data.nextPageToken || null;
      const nextCursor =
        candidateCursor && !visitedPageTokens.has(candidateCursor)
          ? candidateCursor
          : null;
      if (items.length > 0 || nextCursor === null) {
        return { items, nextCursor };
      }
      visitedPageTokens.add(nextCursor);
      return loadAttachablePage(nextCursor);
    }

    return loadAttachablePage(cursor);
  };
}
