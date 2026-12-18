import { createAttachmentArtifactLoader } from "@/shared/api/attachment-artifacts";
import { requestSignal } from "@/shared/api/client";
import { getAgent, getWorkflow } from "@/shared/api/generated/openapi/sdk.gen";
import { unwrap } from "@/shared/api/problem";
import type { AsyncEntityLoader } from "@/shared/ui/async-entity-picker";
import {
  toArtifactPickerItem,
  toSessionPickerItem,
  type ArtifactPickerItem,
  type NewRunTargetType,
  type SessionPickerItem,
} from "@/features/new-run/model";
import { loadSessionCatalog } from "@/features/workboard/session-catalog";

function combinedSignal(signal: AbortSignal): AbortSignal {
  return AbortSignal.any([signal, requestSignal()]);
}

export async function readNewRunTarget(
  type: NewRunTargetType,
  ref: string,
  signal: AbortSignal,
) {
  const options = {
    signal: combinedSignal(signal),
    cache: "no-store" as const,
  };
  return type === "AGENT"
    ? (await unwrap(getAgent({ path: { agentRef: ref }, ...options }))).data
    : (await unwrap(getWorkflow({ path: { workflowRef: ref }, ...options })))
        .data;
}

export function createArtifactPickerLoader(
  projectRef: string,
): AsyncEntityLoader<ArtifactPickerItem> {
  const load = createAttachmentArtifactLoader(projectRef, {
    showUnavailable: true,
  });
  return async (request) => {
    const page = await load(request);
    return {
      ...page,
      items: page.items.map(({ artifact }) => toArtifactPickerItem(artifact)),
    };
  };
}

export function createSessionPickerLoader(scope: {
  projectRef: string;
  targetRef: string;
  targetType: NewRunTargetType;
}): AsyncEntityLoader<SessionPickerItem> {
  return async ({ cursor, query, signal, pageSize = 30 }) => {
    const page = await loadSessionCatalog(
      { ...scope, query },
      cursor,
      signal,
      pageSize,
    );
    return {
      items: page.items.map(toSessionPickerItem),
      nextCursor: page.nextPageToken || null,
    };
  };
}
