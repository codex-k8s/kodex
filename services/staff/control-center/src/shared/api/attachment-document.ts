import { queryEffectiveAccess } from "./generated/openapi/sdk.gen";
import { csrfToken } from "./mutation";
import { requestSignal } from "./client";
import { unwrap } from "./problem";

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
