import { ref } from "vue";
import type { OwnerGate } from "@/shared/api/generated/openapi/types.gen";

const repairRequired = "WORKFLOW_IRREVERSIBLE_EFFECT_REPAIR_REQUIRED";

// Версия решения не меняется при появлении квитанции соседнего этапа.
function gateIdentity(gate: OwnerGate) {
  return [
    gate.organizationRef,
    gate.scopeKind,
    gate.projectRef,
    gate.runRef,
    gate.nodeRef,
    gate.ref,
    gate.version,
    gate.textReview?.sha256,
  ] as const;
}

type GateIdentity = ReturnType<typeof gateIdentity>;

function matches(gate: OwnerGate, identity: GateIdentity): boolean {
  return gateIdentity(gate).every((part, index) => part === identity[index]);
}

export function sameOpenGate(left: OwnerGate, right: OwnerGate): boolean {
  return (
    left.state === "OPEN" &&
    right.state === "OPEN" &&
    matches(left, gateIdentity(right))
  );
}

export function needsManualRepair(gate: OwnerGate): boolean {
  return gate.reworkPlan?.blockReason === repairRequired;
}

// Поиск и поток обновляются независимо. Даже когда обе выборки снова старые,
// сохраняем только привязку и предел ответов, без содержимого решения и прав.
interface ReworkLimit {
  identity: GateIdentity;
  allowed: OwnerGate["allowedDecisions"];
}

export function useReworkRestrictions() {
  const limits = ref(new Map<string, ReworkLimit>());
  function observe(gate: OwnerGate): void {
    if (gate.state !== "OPEN" || !needsManualRepair(gate)) return;
    const previous = limits.value.get(gate.ref);
    const allowed = gate.nextActions.includes("RESOLVE_GATE")
      ? gate.allowedDecisions.filter((d) => d === "REJECT" || d === "CANCEL")
      : [];
    if (
      previous &&
      matches(gate, previous.identity) &&
      previous.allowed.length === allowed.length &&
      allowed.every((d) => previous.allowed.includes(d))
    )
      return;
    limits.value.set(gate.ref, { identity: gateIdentity(gate), allowed });
  }
  function restrict(gate: OwnerGate): OwnerGate {
    const limit = limits.value.get(gate.ref);
    if (
      !limit ||
      gate.state !== "OPEN" ||
      !gate.reworkPlan ||
      needsManualRepair(gate) ||
      !matches(gate, limit.identity)
    )
      return gate;
    const allowed = gate.allowedDecisions.filter((d) =>
      limit.allowed.includes(d),
    );
    return {
      ...gate,
      reworkPlan: { ...gate.reworkPlan, blockReason: repairRequired },
      allowedDecisions: allowed,
      nextActions: allowed.length
        ? gate.nextActions
        : gate.nextActions.filter((action) => action !== "RESOLVE_GATE"),
      decisionConsequences: gate.decisionConsequences.filter((c) =>
        allowed.includes(c.decision),
      ),
    };
  }
  return {
    observe,
    restrict,
    forget(gate: OwnerGate) {
      const previous = limits.value.get(gate.ref);
      if (previous && matches(gate, previous.identity))
        limits.value.delete(gate.ref);
    },
    clear: () => limits.value.clear(),
  };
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
