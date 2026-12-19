import {
  instructionSize,
  taskPosition,
} from "@/features/managed-configurations/task-message";
import type { RuntimeSelection } from "@/shared/api/generated/openapi/types.gen";

export interface AgentDraft {
  readonly name: string;
  readonly purpose: string;
  readonly roleDescription: string;
  readonly initialInstructions: string;
  readonly runtimeRef: string;
}

export function initialInstructionStatus(source: string, inPlan = false) {
  const marker = taskPosition(source);
  const size = instructionSize(source, inPlan ? "plan" : "agent");
  return {
    bytes: size.bytes,
    marker,
    valid: size.valid && marker.valid,
  };
}

export function isAgentDraftComplete(
  input: AgentDraft,
  inPlan = false,
): boolean {
  return (
    input.name.trim().length > 0 &&
    input.name.length <= 120 &&
    input.purpose.trim().length > 0 &&
    input.purpose.length <= 1000 &&
    input.roleDescription.trim().length > 0 &&
    input.roleDescription.length <= 1000 &&
    input.initialInstructions.trim().length >= 20 &&
    initialInstructionStatus(input.initialInstructions, inPlan).valid &&
    input.runtimeRef.trim().length > 0
  );
}

export function resolveAgentRuntimeRef(
  current: string,
  available: readonly string[],
): string {
  if (available.includes(current)) return current;
  return available[0] ?? "";
}

export function agentRuntimeOptions(runtimes: readonly RuntimeSelection[]) {
  const options = runtimes
    .filter((runtime) => runtime.ready)
    .map(({ ref, model, provider, name, revision }) => ({
      ref,
      revision,
      label: [...new Set([model, provider, name].map((part) => part.trim()))]
        .filter(Boolean)
        .join(" · "),
    }));
  const counts = new Map<string, number>();
  for (const { label } of options)
    counts.set(label, (counts.get(label) ?? 0) + 1);
  return options.map(({ ref, label, revision }) => {
    if (counts.get(label) === 1) return { ref, label };
    const pinnedRevision = revision || ref;
    const suffix = pinnedRevision.slice(-8);
    const suffixIsUnique = !options.some(
      (option) =>
        option.ref !== ref &&
        option.label === label &&
        (option.revision || option.ref).endsWith(suffix),
    );
    const shownRevision =
      suffixIsUnique && /[a-f0-9]{16,}$/u.test(pinnedRevision)
        ? `…${suffix}`
        : pinnedRevision;
    return { ref, label: `${label} · ${shownRevision}` };
  });
}
