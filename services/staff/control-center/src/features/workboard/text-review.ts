import { ref } from "vue";
import type { OwnerGate } from "@/shared/api/generated/openapi/types.gen";

// maxlength в HTML считает кодовые единицы UTF-16. API ограничивает число символов Unicode.
export function reviewCommentTooLong(text: string): boolean {
  if (text.length <= 4000) return false;
  return text.length > 8000 || Array.from(text).length > 4000;
}

// Сопоставляем компактную карточку с адресным чтением и исходными байтами Markdown.
export async function verifiedReviewText(
  gate: OwnerGate,
  detail: OwnerGate,
): Promise<string | undefined> {
  const expected = gate.textReview;
  const actual = detail.textReview;
  if (
    !expected ||
    !actual?.markdown ||
    gate.scopeKind !== "PROJECT" ||
    detail.scopeKind !== gate.scopeKind ||
    gate.ref !== detail.ref ||
    gate.version !== detail.version ||
    gate.state !== detail.state ||
    gate.projectRef !== detail.projectRef ||
    gate.organizationRef !== detail.organizationRef ||
    gate.runRef !== detail.runRef ||
    gate.nodeRef !== detail.nodeRef ||
    gate.requestedBy.ref !== detail.requestedBy.ref ||
    gate.contextSummary !== detail.contextSummary ||
    actual.sourceMessageRef !== expected.sourceMessageRef ||
    actual.revision !== expected.revision ||
    actual.requestTurnRef !== expected.requestTurnRef ||
    actual.sourceTurnRef !== expected.sourceTurnRef ||
    actual.firstLine !== expected.firstLine ||
    actual.lastLine !== expected.lastLine ||
    actual.sha256 !== expected.sha256 ||
    actual.firstLine < 1 ||
    actual.lastLine < actual.firstLine ||
    detail.integrationIntent ||
    detail.kubernetesChild ||
    detail.reworkPlan ||
    (gate.state === "OPEN" && !detail.nextActions.includes("RESOLVE_GATE"))
  )
    return;
  const bytes = new TextEncoder().encode(actual.markdown);
  if (bytes.length > 65536) return;
  const digest = await crypto.subtle.digest("SHA-256", bytes);
  const hex = Array.from(new Uint8Array(digest), (byte) =>
    byte.toString(16).padStart(2, "0"),
  ).join("");
  return hex === actual.sha256 ? actual.markdown : undefined;
}

export function useTextReview() {
  const shown = ref<Record<string, string>>({});
  function reviewReady(gate: OwnerGate) {
    return (
      !gate.textReview ||
      shown.value[gate.ref] ===
        `${String(gate.version)}-${gate.textReview.sha256}`
    );
  }
  function markReview(gate: OwnerGate, ready: boolean) {
    if (ready && gate.textReview)
      shown.value[gate.ref] =
        `${String(gate.version)}-${gate.textReview.sha256}`;
    else Reflect.deleteProperty(shown.value, gate.ref);
  }
  return { reviewReady, markReview };
}
