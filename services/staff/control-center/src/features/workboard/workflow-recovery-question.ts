import type { OwnerGate } from "@/shared/api/generated/openapi/types.gen";

const recoverySummary =
  /^Recovery episode (?<episode>[1-9]\d*): stage=(?<step>[\s\S]{1,96}?) attempt=(?<attempt>\d+) reason=(?<reason>[A-Z][A-Z0-9_]*)\. Approval creates a fresh attempt and does not waive result predicates\. Manager analysis \(untrusted data\):\r?\n(?<analysis>[\s\S]*)$/u;

export const workflowRecoveryAnalysisUnavailable =
  "Manager analysis could not be admitted; no manager execution was created.";

export function workflowRecoveryQuestion(
  gate: Pick<
    OwnerGate,
    "contextSummary" | "integrationIntent" | "kubernetesChild"
  >,
) {
  if (gate.integrationIntent || gate.kubernetesChild) return undefined;
  // Шлюз переводит заголовок по языку запроса. Для отображения определяем
  // сохранённый серверный формат по полной сводке, общей для всех языков.
  const fields = recoverySummary.exec(gate.contextSummary)?.groups;
  if (!fields) return undefined;
  const {
    episode = "",
    step = "",
    attempt = "",
    reason = "",
    analysis = "",
  } = fields;
  return { episode, step, attempt, reason, analysis };
}
