import type { OwnerGate } from "@/shared/api/generated/openapi/types.gen";

// Версия решения не меняется при появлении квитанции соседнего этапа.
// Сопоставлять такие снимки можно только для того же открытого вопроса.
export function sameOpenGate(left: OwnerGate, right: OwnerGate): boolean {
  return (
    left.state === "OPEN" &&
    right.state === "OPEN" &&
    left.ref === right.ref &&
    left.version === right.version &&
    left.organizationRef === right.organizationRef &&
    left.scopeKind === right.scopeKind &&
    left.projectRef === right.projectRef &&
    left.runRef === right.runRef &&
    left.nodeRef === right.nodeRef &&
    left.textReview?.sha256 === right.textReview?.sha256
  );
}

export function needsManualRepair(gate: OwnerGate): boolean {
  return (
    gate.reworkPlan?.blockReason ===
    "WORKFLOW_IRREVERSIBLE_EFFECT_REPAIR_REQUIRED"
  );
}

// Для одной версии факт завершённого слияния или выкладки необратим.
// Поздний ответ с прежним планом не возвращает одобрение и не даёт прав.
export function applyReworkRestriction(
  gate: OwnerGate,
  other?: OwnerGate,
): OwnerGate {
  if (
    !other ||
    !gate.reworkPlan ||
    needsManualRepair(gate) ||
    !needsManualRepair(other) ||
    !sameOpenGate(gate, other)
  )
    return gate;
  return {
    ...gate,
    reworkPlan: other.reworkPlan,
    allowedDecisions: other.allowedDecisions.filter((decision) =>
      gate.allowedDecisions.includes(decision),
    ),
    decisionConsequences: other.decisionConsequences,
    nextActions: gate.nextActions.filter((action) =>
      other.nextActions.includes(action),
    ),
  };
}
