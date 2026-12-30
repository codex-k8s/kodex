<script setup lang="ts">
import { computed } from "vue";
import {
  createExecutionTargetPickerLoader,
  type ExecutionTargetPickerOption,
} from "@/shared/api/execution-target-picker";
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import type { AsyncEntityOption } from "@/shared/ui/async-entity-picker";
import { newTarget, type SourceTarget } from "./form";

const props = defineProps<{ projectRef: string; label: string }>();
const target = defineModel<SourceTarget>({ required: true });
const load = computed(() =>
  createExecutionTargetPickerLoader(props.projectRef, target.value.type),
);
const selected = computed(() =>
  target.value.ref
    ? {
        ref: target.value.ref,
        title: target.value.name || target.value.ref,
        meta: "v" + String(target.value.version),
      }
    : undefined,
);

function choose(option: ExecutionTargetPickerOption | AsyncEntityOption) {
  if (
    !("target" in option) ||
    !("targetType" in option) ||
    option.targetType !== target.value.type ||
    option.target.projectRef !== props.projectRef
  )
    return;
  const item = option.target;
  const version =
    "inputFields" in item
      ? item.publishedRevisionRef &&
        item.revisionRef === item.publishedRevisionRef
        ? item.revision
        : undefined
      : item.version;
  if (!version) return;
  target.value = {
    type: option.targetType,
    ref: item.ref,
    name: item.name,
    version,
    ...("inputFields" in item
      ? {
          inputs: item.inputFields.map((field) => ({
            key: field.key,
            label: field.label,
            type:
              field.valueType === "NUMBER"
                ? ("NUMBER" as const)
                : field.valueType === "BOOLEAN"
                  ? ("BOOLEAN" as const)
                  : ("STRING" as const),
            required: field.required,
          })),
        }
      : {}),
  };
}
function reset(ref: string | null | readonly string[]) {
  if (!ref) target.value = newTarget(target.value.type);
}
</script>
<template>
  <div class="field">
    <span>{{ label }}</span>
    <AsyncEntityPicker
      :key="projectRef + ':' + target.type"
      :model-value="target.ref"
      :selected="selected"
      :load-page="load"
      :trigger-label="label"
      :placeholder="$t('automations.chooseTarget')"
      :search-placeholder="$t('automations.chooseTarget')"
      @update:model-value="reset"
      @select="choose"
    />
    <small v-if="target.version">{{
      $t("eventRules.pin", { version: target.version })
    }}</small>
  </div>
</template>
