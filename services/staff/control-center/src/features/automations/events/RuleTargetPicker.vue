<script setup lang="ts">
import { computed } from "vue";
import {
  createExecutionTargetPickerLoader,
  type ExecutionTargetPickerLoader,
} from "@/shared/api/execution-target-picker";
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import type { AsyncEntityOption } from "@/shared/ui/async-entity-picker";
import { usePlatformStore } from "@/features/platform/store";
import {
  ruleOption,
  rulePickerRef,
  ruleTargetStatus,
  ruleTargetView,
  type RuleOption,
} from "./ruleTargets";
import { newTarget, type SourceTarget } from "./form";

const props = defineProps<{ projectRef: string; label: string }>();
const target = defineModel<SourceTarget>({ required: true });
const platform = usePlatformStore();
const load = computed<ExecutionTargetPickerLoader>(() => {
  const project = props.projectRef;
  const type = target.value.type;
  const loader = createExecutionTargetPickerLoader(project, type);
  return async (...args) => {
    const page = await loader(...args);
    return {
      ...page,
      items: page.items
        .map((option) => ruleOption(project, type, option))
        .filter((option) => option !== undefined),
    };
  };
});
const status = computed(() =>
  ruleTargetStatus(platform, props.projectRef, target.value),
);
const selected = computed(() => {
  const pin = target.value;
  if (!pin.ref) return;
  const view = status.value?.view;
  return {
    ref: view ? rulePickerRef(view) : pin.ref,
    title: view?.name || pin.ref,
    meta: "v" + String(pin.version),
  };
});

function choose(option: RuleOption | AsyncEntityOption) {
  if (!("pin" in option) || option.pin.type !== target.value.type) return;
  const view = ruleTargetView(platform, props.projectRef, option.pin);
  if (view) target.value = view;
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
      :model-value="selected?.ref"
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
    <small v-if="status?.newerVersion" class="rule-version-hint">
      {{ $t("eventRules.newerTarget", { version: status.newerVersion }) }}
    </small>
  </div>
</template>
