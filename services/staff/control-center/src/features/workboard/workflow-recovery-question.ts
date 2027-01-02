import type { OwnerGate } from "@/shared/api/generated/openapi/types.gen";

// Сервис управления выдаёт по строке на этап, затем пустую строку.
// При неизвестном префиксе сохраняем весь исходный вопрос.
const stepLabel = /^- `[^`\r\n]{0,96}` · `[^`\r\n]{0,60}` · `[^`\r\n]{0,60}`$/u;
const recoverySummary =
  /^Recovery episode (?<episode>[1-9]\d*): stage=(?<step>[\s\S]{1,96}?) attempt=(?<attempt>\d+) reason=(?<reason>[A-Z][A-Z0-9_]*)\. Approval creates a fresh attempt and does not waive result predicates\. Manager analysis \(untrusted data\):\r?\n(?<analysis>[\s\S]*)$/u;

export const workflowRecoveryAnalysisUnavailable =
  "Manager analysis could not be admitted; no manager execution was created.";

export function workflowRecoveryQuestion(
  gate: Pick<
    OwnerGate,
    "contextSummary" | "integrationIntent" | "kubernetesChild" | "textReview"
  >,
) {
  if (gate.integrationIntent || gate.kubernetesChild || gate.textReview)
    return undefined;
  // Шлюз переводит заголовок по языку запроса. Для отображения определяем
  // сохранённый серверный формат по полной сводке, общей для всех языков.
  let summary = gate.contextSummary;
  let labels: string | undefined;
  if (summary.startsWith("- `")) {
    const boundary = /\r?\n\r?\n/u.exec(summary);
    if (!boundary) return undefined;
    labels = summary.slice(0, boundary.index);
    if (!labels.split(/\r?\n/u).every((line) => stepLabel.test(line)))
      return undefined;
    summary = summary.slice(boundary.index + boundary[0].length);
  }
  const fields = recoverySummary.exec(summary)?.groups;
  if (!fields) return undefined;
  const {
    episode = "",
    step = "",
    attempt = "",
    reason = "",
    analysis = "",
  } = fields;
  return { episode, step, attempt, reason, analysis, labels };
}
