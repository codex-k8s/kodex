<script setup lang="ts">
import { computed } from "vue";
import type { OwnerGate } from "@/shared/api/generated/openapi/types.gen";
import SafeMarkdown from "@/shared/ui/SafeMarkdown.vue";
import {
  workflowRecoveryAnalysisUnavailable,
  workflowRecoveryQuestion,
} from "../workflow-recovery-question";
import { useWorkflowRecoveryText } from "../use-workflow-recovery";

const props = defineProps<{ gate: OwnerGate }>();
const recoveryText = useWorkflowRecoveryText();
const question = computed(() => workflowRecoveryQuestion(props.gate));
</script>

<template>
  <p>{{ recoveryText(gate) }}</p>
  <SafeMarkdown v-if="question?.labels" :content="question.labels" />
  <template v-if="question?.analysis.trim()">
    <h4>{{ $t("decisions.workflowRecovery.analysis") }}</h4>
    <SafeMarkdown
      :content="
        question.analysis === workflowRecoveryAnalysisUnavailable
          ? $t('decisions.workflowRecovery.analysisUnavailable')
          : question.analysis
      "
    />
  </template>
</template>
