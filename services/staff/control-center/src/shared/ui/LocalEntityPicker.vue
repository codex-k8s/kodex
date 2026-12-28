<script setup lang="ts">
import { computed } from "vue";
import AsyncEntityPicker from "./AsyncEntityPicker.vue";
import type {
  AsyncEntityOption,
  AsyncEntityOptionPage,
} from "./async-entity-picker";

const props = defineProps<{
  label: string;
  placeholder?: string;
  modelValue?: string;
  options: readonly AsyncEntityOption[];
  disabled?: boolean;
  clearable?: boolean;
  selectedTitle?: string;
}>();
const emit = defineEmits<{ "update:modelValue": [value: string] }>();

const selected = computed(() => {
  if (!props.modelValue) return;
  return (
    props.options.find((item) => item.ref === props.modelValue) ??
    (props.selectedTitle
      ? { ref: props.modelValue, title: props.selectedTitle }
      : undefined)
  );
});
// Новый объект с тем же каталогом при фоновом чтении не сбрасывает поиск и фокус.
const contextKey = computed(() => JSON.stringify(props.options));
function loadPage(query: string): Promise<AsyncEntityOptionPage> {
  const match = query.trim().toLocaleLowerCase();
  const items = props.options.filter((item) =>
    item.title.toLocaleLowerCase().includes(match),
  );
  return Promise.resolve({ items, total: items.length });
}
function select(value: unknown): void {
  if (props.disabled) return;
  if (value === null && props.clearable) emit("update:modelValue", "");
  else if (
    typeof value === "string" &&
    props.options.some((item) => item.ref === value && !item.disabled)
  )
    emit("update:modelValue", value);
}
</script>

<template>
  <AsyncEntityPicker
    :model-value="modelValue"
    :context-key="contextKey"
    :selected="selected"
    :load-page="loadPage"
    :trigger-label="label"
    :placeholder="placeholder ?? label"
    :disabled="disabled"
    :clearable="clearable"
    @update:model-value="select"
  />
</template>
