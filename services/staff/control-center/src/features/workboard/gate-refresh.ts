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
  function update(gate: OwnerGate, confirmed?: ReworkLimit): void {
    if (gate.state !== "OPEN" || !gate.reworkPlan) return;
    const known = limits.value.get(gate.ref);
    const previous = known && matches(gate, known.identity) ? known : undefined;
    if (!previous && !needsManualRepair(gate)) return;
    // Только штатное чтение, начатое после последнего ограничения,
    // подтверждает новую выдачу. Сводка и событие лишь сужают набор.
    const rechecked =
      confirmed && confirmed === previous && needsManualRepair(gate);
    const allowed = gate.nextActions.includes("RESOLVE_GATE")
      ? gate.allowedDecisions.filter(
          (d) =>
            (d === "REJECT" || d === "CANCEL") &&
            (!previous || rechecked || previous.allowed.includes(d)),
        )
      : [];
    if (
      previous &&
      previous.allowed.length === allowed.length &&
      allowed.every((d) => previous.allowed.includes(d))
    )
      return;
    limits.value.set(gate.ref, { identity: gateIdentity(gate), allowed });
  }
  function observe(gate: OwnerGate) {
    update(gate);
  }
  // При загрузке нескольких решений соседняя запись не подтверждает
  // прежний отказ, пока её собственное обновление ещё не применено.
  function observeChanges(items: OwnerGate[], previous?: OwnerGate[]) {
    const unchanged = new Set(previous);
    for (const gate of items) if (!unchanged.has(gate)) observe(gate);
  }
  function beginRead() {
    const before = new Map(limits.value);
    return (gate: OwnerGate) => update(gate, before.get(gate.ref));
  }
  function restrict(gate: OwnerGate): OwnerGate {
    const limit = limits.value.get(gate.ref);
    if (
      !limit ||
      gate.state !== "OPEN" ||
      !gate.reworkPlan ||
      !matches(gate, limit.identity)
    )
      return gate;
    const canResolve = gate.nextActions.includes("RESOLVE_GATE");
    const allowed = canResolve
      ? gate.allowedDecisions.filter((d) => limit.allowed.includes(d))
      : [];
    if (
      needsManualRepair(gate) &&
      allowed.length === gate.allowedDecisions.length &&
      canResolve === Boolean(allowed.length)
    )
      return gate;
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
    observeChanges,
    beginRead,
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
