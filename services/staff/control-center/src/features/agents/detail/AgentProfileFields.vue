<script setup lang="ts">
import FileLimitFields from "@/shared/ui/FileLimitFields.vue";
import { validFileLimit } from "@/shared/ui/file-limits";
import { computed, useId, watch } from "vue";

import type { AgentProfileDraft } from "./model";
import VoiceTextarea from "@/shared/ui/VoiceTextarea.vue";

const props = defineProps<{
  modelValue: AgentProfileDraft;
  disabled?: boolean;
  withLimits?: boolean;
}>();
const emit = defineEmits<{
  "update:modelValue": [value: AgentProfileDraft];
  valid: [value: boolean];
}>();
const nameId = useId();
const purposeId = useId();
const roleDescriptionId = useId();

const valid = computed(() =>
  Boolean(
    validFileLimit(props.modelValue.fileSizeLimitMib, 512, true) &&
    validFileLimit(props.modelValue.deliverySizeLimitMib, 8, true) &&
    props.modelValue.name.trim() &&
    props.modelValue.name.length <= 120 &&
    props.modelValue.purpose.trim() &&
    props.modelValue.purpose.length <= 1000 &&
    props.modelValue.roleDescription.trim() &&
    props.modelValue.roleDescription.length <= 1000,
  ),
);
watch(valid, (value) => emit("valid", value), { immediate: true });

function update(
  key: keyof AgentProfileDraft,
  value: string | number | undefined,
): void {
  if (props.disabled) return;
  emit("update:modelValue", { ...props.modelValue, [key]: value });
}
</script>

<template>
  <label class="field" :for="nameId">
    <span>{{ $t("common.name") }}</span>
    <input
      :id="nameId"
      :name="nameId"
      :value="modelValue.name"
      required
      maxlength="120"
      :disabled="disabled"
      @input="update('name', ($event.target as HTMLInputElement).value)"
    />
  </label>
  <label class="field" :for="purposeId">
    <span>{{ $t("common.purpose") }}</span>
    <input
      :id="purposeId"
      :name="purposeId"
      :value="modelValue.purpose"
      required
      maxlength="1000"
      :disabled="disabled"
      @input="update('purpose', ($event.target as HTMLInputElement).value)"
    />
  </label>
  <label class="field field--wide" :for="roleDescriptionId">
    <span>{{ $t("agents.role") }}</span>
    <VoiceTextarea
      :id="roleDescriptionId"
      :name="roleDescriptionId"
      :model-value="modelValue.roleDescription"
      required
      maxlength="1000"
      :disabled="disabled"
      @update:model-value="update('roleDescription', $event)"
    />
  </label>
  <FileLimitFields
    v-if="withLimits"
    inherit
    :disabled="disabled"
    :file="modelValue.fileSizeLimitMib"
    :delivery="modelValue.deliverySizeLimitMib"
    @update:file="update('fileSizeLimitMib', $event)"
    @update:delivery="update('deliverySizeLimitMib', $event)"
  />
</template>

<style scoped>
.field--wide {
  grid-column: 1 / -1;
}
</style>
