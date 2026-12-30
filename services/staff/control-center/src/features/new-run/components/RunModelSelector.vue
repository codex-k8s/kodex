<script setup lang="ts">
import { computed } from "vue";
import type { RunModelChoice } from "@/shared/api/generated/openapi/types.gen";
const selected = defineModel<string>({ required: true });
const props = defineProps<{
  choices?: readonly RunModelChoice[];
  continuation: boolean;
  disabled: boolean;
}>();
// Нумеруем совпадающие подписи в порядке публикации до переноса текущей модели.
const options = computed(() => {
  const counts = new Map<string, number>();
  const entries = (props.choices ?? []).map(
    ({ ref, current, model, provider }) => {
      const label = `${model} · ${provider}`;
      const ordinal = (counts.get(label) ?? 0) + 1;
      counts.set(label, ordinal);
      return { ref, current, label, ordinal };
    },
  );
  return entries.map(({ ref, current, label, ordinal }) => ({
    ref,
    current,
    label: counts.get(label) === 1 ? label : `(${String(ordinal)}) ${label}`,
  }));
});
const active = computed(() => options.value.find((item) => item.current));
const alternatives = computed(() =>
  options.value.filter((item) => !item.current || item.ref === selected.value),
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
            ? `${active.label} (${$t("runs.keepModel")})`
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
        {{ choice.label }}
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
