import type { Run, RunNode } from "@/shared/api/generated/openapi/types.gen";
import { requireRuntimeOrganizationRef } from "@/features/runtime/resource-scope";
import { usageCompleteness } from "./token-usage";

const refPattern = /^[A-Za-z0-9_-]{8,128}$/;
function validRef(ref: unknown): ref is string {
  return typeof ref === "string" && refPattern.test(ref);
}

export function assertRunOwner(
  run: Run,
  organizationRef: string | undefined,
): void {
  usageCompleteness(run.usage);
  const assistantSource = run.source === "SYSTEM_ASSISTANT";
  const assistantTarget = run.target.type === "SYSTEM_ASSISTANT";
  if (!assistantTarget) {
    if (run.assistantPin !== undefined || !validRef(run.projectRef))
      throw new Error("Regular run owner identity is invalid");
    return;
  }
  if (!assistantSource)
    throw new Error("Assistant run source identity is invalid");
  const pin = run.assistantPin;
  const owner = requireRuntimeOrganizationRef(organizationRef);
  if (
    !pin ||
    Object.keys(pin).some(
      (key) =>
        ![
          "scope",
          "organizationRef",
          "conversationRef",
          "assistantRef",
          "projectRef",
          "profileRef",
        ].includes(key),
    ) ||
    pin.organizationRef !== owner ||
    !validRef(pin.conversationRef) ||
    !validRef(pin.assistantRef) ||
    pin.assistantRef !== run.target.ref ||
    (pin.projectRef !== undefined && !validRef(pin.projectRef)) ||
    pin.projectRef !== run.projectRef
  )
    throw new Error("Assistant run owner pin is invalid");
  const scope: unknown = pin.scope;
  if (scope === "SYSTEM") {
    if (pin.profileRef !== undefined)
      throw new Error("System assistant run profile is forbidden");
  } else if (scope === "PROJECT") {
    if (!validRef(pin.projectRef) || !validRef(pin.profileRef))
      throw new Error("Project assistant run profile is invalid");
  } else throw new Error("Assistant run scope is invalid");
}

export const workspaceSnapshotFailedReason = "WORKSPACE_SNAPSHOT_FAILED";

export function runWorkspaceSnapshotFailed(
  run: Run | undefined,
  organizationRef: string | undefined,
): boolean {
  if (
    !run ||
    !validRef(run.sessionRef) ||
    run.sessionReadiness?.sessionRef !== run.sessionRef ||
    run.sessionReadiness.reason !== workspaceSnapshotFailedReason
  )
    return false;
  try {
    assertRunOwner(run, organizationRef);
    return true;
  } catch {
    return false;
  }
}

// Повтор или новый ход не должны опираться на устаревшие подсказки действий.
export function runSessionRecoveryBlocked(run: Run | undefined): boolean {
  const readiness = run?.sessionReadiness;
  return Boolean(
    readiness &&
    readiness.sessionRef === run.sessionRef &&
    (readiness.reason === "SESSION_EFFECT_PENDING" ||
      readiness.reason === "WORKSPACE_WRITER_UNCONFIRMED" ||
      readiness.reason === "DEFAULT_ROLE_IMAGE_STALE" ||
      readiness.reason === "ROLE_RUNTIME_CONTRACT_STALE" ||
      readiness.reason === workspaceSnapshotFailedReason),
  );
}

// Для уже закрытого запуска возможность открыть отдельный чат сохраняется,
// даже если сервер снял RETRY. Обычная инициализация нового хода сюда не попадает.
export function runRetryStorageUnavailable(run: Run | undefined): boolean {
  if (
    !run ||
    (run.state !== "FAILED" && run.state !== "CANCELLED") ||
    (run.target.type !== "AGENT" && run.target.type !== "WORKFLOW") ||
    !validRef(run.sessionRef) ||
    run.sessionReadiness?.sessionRef !== run.sessionRef
  )
    return false;
  return (
    run.sessionReadiness.reason === "WORKSPACE_WRITER_UNCONFIRMED" ||
    (run.sessionReadiness.reason === "STORAGE_NOT_LIVE" &&
      (run.sessionReadiness.storageState === "INITIALIZING" ||
        run.nextActions.includes("RETRY")))
  );
}

export function runSessionStorageBlocker(
  run: Run | undefined,
  organizationRef: string | undefined,
): "ERROR" | "PURGED" | undefined {
  if (!run) return undefined;
  try {
    assertRunOwner(run, organizationRef);
  } catch {
    return undefined;
  }
  const readiness = run.sessionReadiness;
  if (
    !validRef(run.sessionRef) ||
    readiness?.sessionRef !== run.sessionRef ||
    readiness.reason !== "STORAGE_NOT_LIVE"
  )
    return undefined;
  return readiness.storageState === "ERROR" ||
    readiness.storageState === "PURGED"
    ? readiness.storageState
    : undefined;
}

export function sameAssistantRunPin(previous: Run, next: Run): boolean {
  const pin = previous.assistantPin,
    returned = next.assistantPin;
  if (!pin || !returned) return pin === returned;
  return [
    "scope",
    "organizationRef",
    "conversationRef",
    "assistantRef",
    "projectRef",
    "profileRef",
  ].every(
    (key) =>
      pin[key as keyof typeof pin] === returned[key as keyof typeof returned],
  );
}

export function assertAssistantRetryIdentity(previous: Run, next: Run): void {
  const pin = previous.assistantPin,
    returned = next.assistantPin;
  if (previous.target.type !== "SYSTEM_ASSISTANT") return;
  if (
    !pin ||
    !returned ||
    next.target.type !== "SYSTEM_ASSISTANT" ||
    next.sessionRef !== previous.sessionRef ||
    next.ref === previous.ref ||
    next.attempt !== previous.attempt + 1 ||
    next.retryOfRunRef !== previous.ref ||
    !sameAssistantRunPin(previous, next)
  )
    throw new Error("Assistant retry owner pin mismatch");
}

export function assistantRunNodeRefs(
  nodes: readonly RunNode[],
  runs: Readonly<Record<string, Run>>,
  organizationRef: string | undefined,
): Set<string> {
  const refs = new Set<string>();
  for (const node of nodes) {
    const run = runs[node.runRef];
    if (
      node.type !== "AGENT_EXECUTION" ||
      !run ||
      run.ref !== node.runRef ||
      run.target.type !== "SYSTEM_ASSISTANT" ||
      (node.agentRef !== undefined &&
        node.agentRef !== run.assistantPin?.assistantRef)
    )
      continue;
    try {
      assertRunOwner(run, organizationRef);
      refs.add(node.ref);
    } catch {
      // Недоказанный owner pin не меняет подпись обычного сотрудника.
    }
  }
  return refs;
}

export function runNodeExecutionLabels(
  nodes: readonly RunNode[],
  runs: Readonly<Record<string, Run>>,
  organizationRef: string | undefined,
): Record<string, "ASSISTANT" | "EMPLOYEE" | "SESSION"> {
  const assistants = assistantRunNodeRefs(nodes, runs, organizationRef);
  const labels: Record<string, "ASSISTANT" | "EMPLOYEE" | "SESSION"> = {};
  for (const node of nodes) {
    if (node.type !== "AGENT_EXECUTION") continue;
    labels[node.ref] = "SESSION";
    if (assistants.has(node.ref)) {
      labels[node.ref] = "ASSISTANT";
      continue;
    }
    const run = runs[node.runRef];
    if (
      !run ||
      run.ref !== node.runRef ||
      run.target.type !== "AGENT" ||
      (node.agentRef !== undefined && node.agentRef !== run.target.ref)
    )
      continue;
    try {
      assertRunOwner(run, organizationRef);
      labels[node.ref] = "EMPLOYEE";
    } catch {
      // Неизвестная принадлежность не подтверждает личность исполнителя.
    }
  }
  return labels;
}

export function runNodePresentationKey(
  label: "ASSISTANT" | "EMPLOYEE" | "SESSION" | undefined,
  type: RunNode["type"],
): string {
  return type === "AGENT_EXECUTION" && label === "ASSISTANT"
    ? "runs.assistantNode"
    : `runs.nodeTypes.${type}`;
}
