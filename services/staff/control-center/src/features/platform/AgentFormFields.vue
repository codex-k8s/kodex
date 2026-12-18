<script setup lang="ts">
import { computed, useId, watch } from "vue";
import { useI18n } from "vue-i18n";
import EmployeeTemplateButton from "@/features/agents/detail/EmployeeTemplateButton.vue";
import TaskMessageHelp from "@/features/managed-configurations/TaskMessageHelp.vue";

import {
  agentRuntimeOptions,
  initialInstructionStatus,
  isAgentDraftComplete,
} from "@/features/platform/agent-form";
import type { RuntimeSelection } from "@/shared/api/generated/openapi/types.gen";
import type { AppProblem } from "@/shared/api/problem";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import VoiceTextarea from "@/shared/ui/VoiceTextarea.vue";

const props = withDefaults(
  defineProps<{
    name: string;
    purpose: string;
    roleDescription: string;
    initialInstructions: string;
    runtimeRef: string;
    runtimes: readonly RuntimeSelection[];
    runtimeProblem?: AppProblem;
    disabled?: boolean;
    runtimeExpanded?: boolean;
    allowDefaultRuntime?: boolean;
    focusName?: boolean;
  }>(),
  {
    disabled: false,
    runtimeExpanded: false,
    allowDefaultRuntime: false,
    focusName: false,
  },
);
const emit = defineEmits<{
  "update:name": [value: string];
  "update:purpose": [value: string];
  "update:roleDescription": [value: string];
  "update:initialInstructions": [value: string];
  "update:runtimeRef": [value: string];
  valid: [value: boolean];
}>();
const nameId = useId();
const purposeId = useId();
const roleDescriptionId = useId();
const instructionsId = useId();
const { locale } = useI18n();
const ru = computed(() => locale.value.startsWith("ru"));
const status = computed(() =>
  initialInstructionStatus(props.initialInstructions),
);
const runtimeId = useId();
const runtimeHelpId = useId();
const runtimeOptions = computed(() => agentRuntimeOptions(props.runtimes));
const valid = computed(
  () =>
    isAgentDraftComplete({
      ...props,
      runtimeRef:
        props.runtimeRef || (props.allowDefaultRuntime ? "DEFAULT" : ""),
    }) &&
    (props.runtimeRef
      ? props.runtimes.some(
          (runtime) => runtime.ready && runtime.ref === props.runtimeRef,
        )
      : props.allowDefaultRuntime &&
        props.runtimes.some((runtime) => runtime.ready)),
);
watch(valid, (value) => emit("valid", value), { immediate: true });
</script>

<template>
  <div class="agent-form-fields">
    <label class="field" :for="nameId">
      <span>{{ $t("common.name") }}</span>
      <input
        :id="nameId"
        :name="nameId"
        :value="name"
        :disabled="disabled"
        :data-dialog-initial-focus="focusName || undefined"
        required
        maxlength="120"
        @input="
          emit('update:name', ($event.target as HTMLInputElement).value.trim())
        "
      />
    </label>
    <label class="field" :for="purposeId">
      <span>{{ $t("common.purpose") }}</span>
      <input
        :id="purposeId"
        :name="purposeId"
        :value="purpose"
        :disabled="disabled"
        required
        maxlength="1000"
        @input="
          emit(
            'update:purpose',
            ($event.target as HTMLInputElement).value.trim(),
          )
        "
      />
    </label>
    <label class="field field--wide" :for="roleDescriptionId">
      <span>{{ $t("agents.role") }}</span>
      <VoiceTextarea
        :id="roleDescriptionId"
        :name="roleDescriptionId"
        :model-value="roleDescription"
        :disabled="disabled"
        required
        maxlength="1000"
        @update:model-value="emit('update:roleDescription', $event.trim())"
      />
    </label>
    <label class="field field--wide" :for="instructionsId">
      <span>{{ $t("agents.instructions") }}</span>
      <VoiceTextarea
        :id="instructionsId"
        :name="instructionsId"
        :model-value="initialInstructions"
        :disabled="disabled"
        required
        minlength="20"
        maxlength="65536"
        @update:model-value="emit('update:initialInstructions', $event)"
      />
    </label>
    <TaskMessageHelp
      class="field--wide"
      agent-draft
      :disabled="disabled"
      :source="initialInstructions"
      @insert="emit('update:initialInstructions', $event)"
    />
    <small
      v-if="status.bytes > 100000 || initialInstructions.trim().length < 20"
      class="field--wide"
      role="alert"
    >
      <template v-if="status.bytes > 100000">{{
        ru
          ? "Сократите шаблон до 100 000 байт с учётом маркера задания."
          : "Reduce the template to 100,000 bytes including the task marker."
      }}</template>
      <template v-else>{{
        ru
          ? "В инструкциях должно быть не менее 20 символов."
          : "Enter at least 20 characters in the instructions."
      }}</template>
    </small>
    <EmployeeTemplateButton
      class="field--wide"
      :disabled="disabled"
      :current="initialInstructions"
      @apply="emit('update:initialInstructions', $event)"
    />
    <details class="field--wide advanced-settings" :open="runtimeExpanded">
      <summary>{{ $t("common.advanced") }}</summary>
      <div class="field">
        <label :for="runtimeId">{{ $t("agents.runtime") }}</label>
        <select
          :id="runtimeId"
          :name="runtimeId"
          :value="runtimeRef"
          :disabled="disabled"
          :required="!allowDefaultRuntime"
          :aria-describedby="runtimeHelpId"
          @change="
            emit(
              'update:runtimeRef',
              ($event.target as HTMLSelectElement).value,
            )
          "
        >
          <option value="" :disabled="!allowDefaultRuntime">
            {{
              allowDefaultRuntime
                ? $t("agents.runtimeDefault")
                : $t("agents.runtime")
            }}
          </option>
          <option
            v-for="runtime in runtimeOptions"
            :key="runtime.ref"
            :value="runtime.ref"
          >
            {{ runtime.label }}
          </option>
        </select>
        <small :id="runtimeHelpId">{{ $t("agents.runtimeHelp") }}</small>
      </div>
      <ProblemNotice v-if="runtimeProblem" :problem="runtimeProblem" compact />
    </details>
  </div>
</template>

<style scoped>
.agent-form-fields {
  display: contents;
}
.field {
  display: grid;
  gap: 5px;
  min-width: 0;
}
.field--wide {
  grid-column: 1 / -1;
}
.advanced-settings {
  display: grid;
  gap: 12px;
}
.advanced-settings summary {
  cursor: pointer;
}
.advanced-settings .field {
  margin-top: 12px;
}
</style>
