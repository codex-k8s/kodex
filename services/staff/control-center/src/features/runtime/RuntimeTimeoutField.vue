<script setup lang="ts">
import { computed, ref } from "vue";
import { useI18n } from "vue-i18n";
import {
  durationUnit,
  durationUnits,
  unitLabel,
  type DurationUnit,
} from "./runtime-duration";
import {
  runtimeResourceBounds,
  type runtimeTimeoutFields,
} from "./environment-form";

const props = defineProps<{
  field: (typeof runtimeTimeoutFields)[number];
  prefix: string;
  seconds?: number;
  disabled: boolean;
  invalid: boolean;
}>();
const emit = defineEmits<{ change: [value: number | undefined] }>();
const { t, locale } = useI18n();
const bounds = computed(() => runtimeResourceBounds[props.field]);
const multiple = computed(() => bounds.value.max >= 86400);
const id = computed(() => props.prefix + "-" + props.field);
const selected = ref<DurationUnit>();
const unit = computed(() =>
  multiple.value ? (selected.value ?? durationUnit(props.seconds)) : 1,
);

function changeUnit(event: Event) {
  const target = event.currentTarget;
  if (props.disabled || !(target instanceof HTMLSelectElement)) return;
  const next = durationUnits.find((value) => String(value) === target.value);
  if (!next) return;
  const previous = unit.value;
  selected.value = next;
  if (props.seconds !== undefined)
    emit("change", (props.seconds / previous) * next);
}

function changeValue(event: Event) {
  const input = event.currentTarget;
  if (props.disabled || !(input instanceof HTMLInputElement)) return;
  // При наборе 60 секунд нельзя менять единицу под курсором на минуты.
  selected.value = unit.value;
  emit(
    "change",
    input.value === "" && !input.validity.badInput
      ? undefined
      : input.valueAsNumber * unit.value,
  );
}
</script>
<template>
  <div class="field">
    <label :for="id">{{ t("runtime." + field) }}</label>
    <div class="timeout-entry">
      <input
        :id="id"
        type="number"
        :step="unit === 1 ? 1 : 'any'"
        :name="'runtime-timeout-' + field"
        :min="bounds.min / unit"
        :max="bounds.max / unit"
        :value="seconds === undefined ? '' : seconds / unit"
        :placeholder="
          t(multiple ? 'runtime.platformSource' : 'runtime.defaultDuration')
        "
        :disabled="disabled"
        :aria-invalid="invalid"
        :aria-describedby="
          id +
          '-help' +
          (field === 'podStartupSeconds'
            ? ' ' + prefix + '-startup-window'
            : '')
        "
        @input="changeValue"
      />
      <select
        v-if="multiple"
        :disabled="disabled"
        :aria-label="
          t('runtime.durationUnit', { field: t('runtime.' + field) })
        "
        :value="unit"
        @change="changeUnit"
      >
        <option v-for="value in durationUnits" :key="value" :value="value">
          {{ unitLabel(value, locale) }}
        </option>
      </select>
    </div>
    <small :id="id + '-help'" :class="{ 'resource-problem': invalid }">
      <template v-if="multiple"
        >{{ bounds.min }} {{ t("runtime.secondUnit") }} –
        {{ bounds.max / 86400 }} {{ unitLabel(86400, locale) }}</template
      >
      <template v-else
        >{{ bounds.min }}–{{ bounds.max }}
        {{ t("runtime.secondUnit") }}</template
      >
      <span v-if="invalid" role="alert">
        ·
        {{
          t(
            unit === 1
              ? "runtime.timeoutRangeError"
              : "runtime.durationRangeError",
          )
        }}</span
      >
      <span v-else-if="seconds !== undefined">
        · {{ t("runtime.environmentSource") }}</span
      >
    </small>
  </div>
</template>
<style scoped>
.field {
  min-width: 0;
}
label {
  overflow-wrap: anywhere;
}
.timeout-entry {
  display: flex;
  gap: 6px;
}
.timeout-entry input {
  min-width: 0;
  flex: 1;
}
.timeout-entry select {
  width: 5.25rem;
  flex: none;
}
small {
  color: var(--text-secondary);
}
.resource-problem {
  color: #722020;
}
</style>
