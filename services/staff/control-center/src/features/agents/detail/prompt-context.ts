import {
  queryPromptTemplateVariables,
  previewPromptTemplate,
  validatePromptTemplate,
} from "@/shared/api/generated/openapi/sdk.gen";
import type {
  PromptVariableCatalogInput,
  PromptContextPin,
  PromptTemplatePreview,
  PromptTemplateValidation,
  TemplateVariableSourceQuery,
} from "@/shared/api/generated/openapi/types.gen";
import { csrfToken } from "@/shared/api/mutation";
import { requestSignal } from "@/shared/api/client";
import { unwrap } from "@/shared/api/problem";
import type { TemplateVariableLoader } from "./api";
import { toTemplateVariablePickerItem } from "./model";

export type PromptTarget = Pick<
  PromptVariableCatalogInput,
  "projectRef" | "targetKind" | "targetRef" | "context"
>;
export function checkedPromptPin(
  pin: PromptContextPin | undefined,
  target: PromptTarget,
): PromptContextPin {
  if (!pin || !/^[a-f0-9]{64}$/.test(pin.digest) || !target.targetRef)
    throw new Error("Prompt context pin is unavailable");
  if (target.targetKind === "AGENT" && pin.agentRef !== target.targetRef)
    throw new Error("Prompt agent context mismatch");
  if (
    target.targetKind === "WORKFLOW_STAGE" &&
    (pin.workflowRef !== target.targetRef ||
      !pin.workflowRevisionRef ||
      pin.workflowStageKey !== target.context?.workflowStageKey)
  )
    throw new Error("Prompt workflow context mismatch");
  if (
    target.targetKind === "SESSION_CONTINUATION" &&
    !pin.previousRuntimeRevisionRef
  )
    throw new Error("Prompt continuation context mismatch");
  const context = target.context;
  if (
    (context?.agentRef && pin.agentRef !== context.agentRef) ||
    (context?.expectedAgentVersion !== undefined &&
      pin.agentVersion !== context.expectedAgentVersion) ||
    (context?.expectedWorkflowVersion !== undefined &&
      pin.workflowVersion !== context.expectedWorkflowVersion) ||
    (context?.workflowRevisionRef &&
      pin.workflowRevisionRef !== context.workflowRevisionRef) ||
    (context?.attachmentSetRef &&
      pin.attachmentSetRef !== context.attachmentSetRef)
  )
    throw new Error("Prompt selected context changed");
  return pin;
}
export async function readPromptVariables(
  target: PromptTarget,
  query: string,
  pageToken: string | undefined,
  expectedContextDigest: string | undefined,
  signal: AbortSignal,
  pageSize = 50,
  source?: TemplateVariableSourceQuery,
) {
  const page = (
    await unwrap(
      queryPromptTemplateVariables({
        body: {
          ...target,
          query,
          pageSize,
          pageToken,
          expectedContextDigest,
          source,
        },
        headers: { "X-CSRF-Token": csrfToken() },
        signal: requestSignal(signal),
        cache: "no-store",
      }),
    )
  ).data;
  const pin = checkedPromptPin(page.contextPin, target);
  if (
    (expectedContextDigest && pin.digest !== expectedContextDigest) ||
    !Number.isSafeInteger(page.total) ||
    page.total < page.items.length ||
    (page.nextPageToken && page.nextPageToken === pageToken)
  )
    throw new Error("Invalid prompt variable snapshot");
  return { ...page, contextPin: pin };
}
export function createPromptVariableLoader(
  target: PromptTarget,
  onPin?: (pin: PromptContextPin) => void,
): TemplateVariableLoader {
  let snapshot:
    | {
        digest: string;
        query: string;
        source?: TemplateVariableSourceQuery;
        cursor?: string;
      }
    | undefined;
  return async ({ query, cursor, signal, pageSize = 50, source }) => {
    if (
      cursor &&
      (!snapshot ||
        snapshot.query !== query ||
        snapshot.source !== source ||
        snapshot.cursor !== cursor)
    )
      throw new Error(
        "Prompt variable cursor does not match the selected snapshot",
      );
    const page = await readPromptVariables(
      target,
      query,
      cursor,
      cursor ? snapshot?.digest : undefined,
      signal,
      pageSize,
      source,
    );
    signal.throwIfAborted();
    snapshot = {
      digest: page.contextPin.digest,
      query,
      source,
      cursor: page.nextPageToken,
    };
    onPin?.(page.contextPin);
    return {
      items: page.items.map(toTemplateVariablePickerItem),
      total: page.total,
      nextCursor: page.nextPageToken,
    };
  };
}
// Редактор получает примеры от сервера. Для полного просмотра текст
// примера передаётся явно и входит в отдельный хеш контекста.
function editorTarget(target: PromptTarget): PromptTarget {
  const expectedAgentVersion = target.context?.expectedAgentVersion;
  if (target.targetKind !== "AGENT" || !expectedAgentVersion)
    throw new Error("Missing editor agent version");
  return { ...target, context: { expectedAgentVersion } };
}

export async function previewContextPrompt(
  target: PromptTarget,
  template: string,
  signal: AbortSignal,
  full = false,
  editor = false,
  editorDigest?: string,
): Promise<PromptTemplatePreview> {
  if (editor) target = editorTarget(target);
  const catalog = await readPromptVariables(
    target,
    "",
    undefined,
    undefined,
    signal,
  );
  const preview = (
    await unwrap(
      previewPromptTemplate({
        body: {
          template,
          targetKind: target.targetKind,
          targetRef: target.targetRef,
          context: target.context,
          expectedContextDigest: catalog.contextPin.digest,
          includeFullMaterialization: full,
          ...(editor ? { editorMode: true } : {}),
        },
        headers: { "X-CSRF-Token": csrfToken() },
        signal: requestSignal(signal),
        cache: "no-store",
      }),
    )
  ).data;
  if (
    checkedPromptPin(preview.contextPin, target).digest !==
    catalog.contextPin.digest
  )
    throw new Error("Prompt preview context changed");
  if (!full && preview.fullMaterializedPrompt !== undefined)
    throw new Error("Unexpected full prompt disclosure");
  if (editor !== (typeof preview.editorPreview === "string"))
    throw new Error("Unexpected instruction preview projection");
  if (editorDigest) {
    // Убедиться, что контекст открытого редактора не сменился, пока
    // сервер проверял право на полный пример с явным заданием.
    await readPromptVariables(
      editorTarget(target),
      "",
      undefined,
      editorDigest,
      signal,
    );
  }
  if (
    target.targetKind === "SESSION_CONTINUATION" &&
    (preview.runtimeDiff?.sessionRef !== target.targetRef ||
      preview.runtimeDiff.previousRevisionRef !==
        catalog.contextPin.previousRuntimeRevisionRef)
  )
    throw new Error("Prompt continuation runtime identity mismatch");
  return preview;
}
export async function validateContextPrompt(
  target: PromptTarget,
  template: string,
  signal: AbortSignal,
): Promise<PromptTemplateValidation> {
  const catalog = await readPromptVariables(
    target,
    "",
    undefined,
    undefined,
    signal,
  );
  const validation = (
    await unwrap(
      validatePromptTemplate({
        body: {
          template,
          targetKind: target.targetKind,
          targetRef: target.targetRef,
          context: target.context,
          expectedContextDigest: catalog.contextPin.digest,
        },
        headers: { "X-CSRF-Token": csrfToken() },
        signal: requestSignal(signal),
      }),
    )
  ).data;
  if (
    checkedPromptPin(validation.contextPin, target).digest !==
    catalog.contextPin.digest
  )
    throw new Error("Prompt validation context changed");
  return validation;
}
