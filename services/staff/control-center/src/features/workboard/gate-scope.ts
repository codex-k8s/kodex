import { validKubernetesChildGate } from "./kubernetes-child-gate";
import type {
  OwnerGate,
  Project,
} from "@/shared/api/generated/openapi/types.gen";

const invalidGateScope = "Invalid owner gate scope";

// Область назначает владелец состояния: пустой projectRef не определяет её.
export function hasValidGateScope(
  gate: OwnerGate,
  organizationRef?: string,
): boolean {
  if (
    !validKubernetesChildGate(gate) ||
    typeof gate.organizationRef !== "string" ||
    !gate.organizationRef.trim() ||
    (organizationRef !== undefined && gate.organizationRef !== organizationRef)
  )
    return false;
  const knownScopes: readonly string[] = ["PROJECT", "ORGANIZATION"];
  if (!knownScopes.includes(gate.scopeKind)) return false;
  if (gate.scopeKind === "PROJECT")
    return typeof gate.projectRef === "string" && !!gate.projectRef.trim();
  return gate.projectRef === undefined;
}

export function assertGateScope(
  gate: OwnerGate,
  organizationRef?: string,
): void {
  if (!hasValidGateScope(gate, organizationRef))
    throw new Error(invalidGateScope);
}

export function gateScopeKey(gate: OwnerGate): string {
  assertGateScope(gate);
  return JSON.stringify([
    gate.scopeKind,
    gate.organizationRef,
    gate.projectRef ?? "",
  ]);
}

// Право ответить на вопрос само по себе не даёт права загружать файлы.
export function canAttachGateFiles(
  gate: OwnerGate,
  projects: Readonly<Record<string, Pick<Project, "ref" | "nextActions">>>,
): boolean {
  if (
    !hasValidGateScope(gate) ||
    !gate.projectRef ||
    gate.state !== "OPEN" ||
    !gate.nextActions.includes("RESOLVE_GATE")
  )
    return false;
  const project = projects[gate.projectRef];
  return (
    project?.ref === gate.projectRef &&
    project.nextActions.includes("UPLOAD_ARTIFACT")
  );
}
