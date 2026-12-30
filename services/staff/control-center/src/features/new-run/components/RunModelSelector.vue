<script setup lang="ts">
import { computed } from "vue";
import type { RunModelChoice } from "@/shared/api/generated/openapi/types.gen";
const selected = defineModel<string>({ required: true });
const props = defineProps<{
  choices?: readonly RunModelChoice[];
  continuation: boolean;
  disabled: boolean;
}>();
const active = computed(() => props.choices?.find((item) => item.current));
const alternatives = computed(() =>
  props.choices?.filter((item) => !item.current || item.ref === selected.value),
);
const stale = computed(
  () =>
    selected.value &&
    !props.choices?.some((item) => item.ref === selected.value),
);
</script>
<template>
  <label v-if="choices?.length || selected" class="model-choice">
    <span>{{
      $t(continuation ? "runs.nextTurnModel" : "runs.launchModel")
    }}</span>
    <select v-model="selected" :disabled="disabled" :aria-invalid="!!stale">
      <option value="">
        {{
          active
            ? active.model +
              " · " +
              active.provider +
              " (" +
              $t("runs.keepModel") +
              ")"
            : $t(continuation ? "runs.keepModel" : "runs.autoModel")
        }}
      </option>
      <option v-if="stale" :value="selected" disabled>
        {{ $t("runs.choiceUnavailable") }}
      </option>
      <option
        v-for="choice in alternatives"
        :key="choice.ref"
        :value="choice.ref"
      >
        {{ choice.model }} · {{ choice.provider }}
      </option>
    </select>
    <small v-if="stale" role="alert">{{ $t("runs.chooseAgain") }}</small>
  </label>
</template>
<style scoped>
.model-choice {
  display: flex;
  align-items: center;
  gap: 0.45rem;
  flex-wrap: wrap;
  min-width: 0;
  max-width: 100%;
  font-size: 0.875rem;
}
.model-choice select {
  width: auto;
  max-width: 100%;
  min-width: 0;
  text-overflow: ellipsis;
}
</style>
