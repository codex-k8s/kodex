import { describe, expect, it } from "vitest";

import { workflowRecoveryQuestion } from "./workflow-recovery-question";

describe("Сохранённый вопрос восстановления этапа", () => {
  const analysis = "Проверить **готовность**.\n\n- Повторить шаг";
  const contextSummary =
    "Recovery episode 2: stage=step-1 attempt=0 reason=ARTIFACT_REQUIRED. Approval creates a fresh attempt and does not waive result predicates. Manager analysis (untrusted data):\n" +
    analysis;

  it("читает данные старой записи и сохраняет разбор без преобразований", () => {
    expect(workflowRecoveryQuestion({ contextSummary })).toEqual({
      episode: "2",
      step: "step-1",
      attempt: "0",
      reason: "ARTIFACT_REQUIRED",
      analysis,
    });
  });

  it("читает допустимый ключ этапа с пробелами и кириллицей", () => {
    expect(
      workflowRecoveryQuestion({
        contextSummary: contextSummary.replace("step-1", "Этап проверки"),
      })?.step,
    ).toBe("Этап проверки");
  });

  it("пропускает обычные вопросы и сводки в неизвестном формате", () => {
    expect(
      workflowRecoveryQuestion({ contextSummary: "Проверить результат" }),
    ).toBeUndefined();
    expect(
      workflowRecoveryQuestion({
        contextSummary: contextSummary.replace("Manager analysis", "Analysis"),
      }),
    ).toBeUndefined();
  });
});
