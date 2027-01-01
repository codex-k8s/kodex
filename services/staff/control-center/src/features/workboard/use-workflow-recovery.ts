import { useI18n } from "vue-i18n";
import type { OwnerGate } from "@/shared/api/generated/openapi/types.gen";
import { workflowRecoveryQuestion } from "./workflow-recovery-question";

export function useWorkflowRecoveryText() {
  const i18n = useI18n();
  const { t } = i18n;
  return (gate: OwnerGate) => {
    const recovery = workflowRecoveryQuestion(gate);
    if (!recovery) return undefined;
    const reasonKey = `decisions.workflowRecovery.reasons.${recovery.reason}`;
    const context = t("decisions.workflowRecovery.context", {
      episode: recovery.episode,
      step: recovery.step,
      attempt:
        recovery.attempt === "0"
          ? t("decisions.workflowRecovery.notStarted")
          : t("decisions.workflowRecovery.attempt", {
              number: recovery.attempt,
            }),
      reason: i18n.te(reasonKey)
        ? t(reasonKey)
        : t("decisions.workflowRecovery.unknownReason"),
    });
    return gate.allowedDecisions.includes("APPROVE")
      ? `${context} ${t("decisions.workflowRecovery.retry")}`
      : context;
  };
}
