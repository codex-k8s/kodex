<script setup lang="ts">
import { computed, ref, useId } from "vue";
import { useI18n } from "vue-i18n";
import type {
  AutomationReceiver,
  AutomationRule,
  TestAutomationReceiverInput,
} from "@/shared/api/generated/openapi/types.gen";
import type { AppProblem } from "@/shared/api/problem";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import { samplePaths, exampleEvent } from "./form";
const props = defineProps<{
  receiver: AutomationReceiver;
  rule: AutomationRule;
  branch: string;
  busy: boolean;
  problem?: AppProblem;
}>();
const emit = defineEmits<{
  close: [];
  submit: [input: TestAutomationReceiverInput];
}>();
const { t } = useI18n();
const prefix = "event-test-" + useId();
const sample = ref(
  exampleEvent(props.rule.currentRevision?.rule.source.kind ?? "RUN_FINISHED"),
);
const ready = computed(() => !!samplePaths(sample.value));
function submit() {
  if (!props.busy && ready.value)
    emit("submit", {
      ruleRef: props.rule.ref,
      branchKey: props.branch,
      sampleJson: sample.value,
    });
}
</script>
<template>
  <ModalDialog
    :title="t('eventRules.testDelivery')"
    :busy="busy"
    @close="$emit('close')"
  >
    <form
      :id="prefix"
      autocomplete="off"
      :inert="busy"
      @submit.prevent="submit"
    >
      <strong>{{ receiver.name }} · v{{ receiver.version }}</strong>
      <p>
        <code>{{ receiver.origin }}{{ receiver.path }}</code>
      </p>
      <p>{{ rule.name }} · {{ branch }}</p>
      <p>{{ t("eventRules.testHelp") }}</p>
      <label class="field"
        ><span>{{ t("eventRules.sample") }}</span
        ><textarea
          v-model="sample"
          required
          rows="7"
          spellcheck="false"
          data-dialog-initial-focus
        ></textarea>
      </label>
      <p v-if="!ready" class="field-error" role="alert">
        {{ t("eventRules.previewRequired") }}
      </p>
      <ProblemNotice v-if="problem" :problem="problem" compact />
    </form>
    <template #actions>
      <button
        class="button"
        type="button"
        :disabled="busy"
        @click="$emit('close')"
      >
        {{ t("common.cancel") }}
      </button>
      <button
        class="button button--primary"
        :form="prefix"
        type="submit"
        :disabled="busy || !ready"
      >
        {{ t("eventRules.testDelivery") }}
      </button>
    </template>
  </ModalDialog>
</template>
<style scoped>
form {
  display: grid;
  min-width: 0;
  gap: 12px;
  overflow-wrap: anywhere;
}
p {
  margin: 0;
}
textarea {
  font-family: monospace;
}
</style>
