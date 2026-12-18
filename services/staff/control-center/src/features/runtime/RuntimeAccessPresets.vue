<script setup lang="ts">
import { ref } from "vue";
import { useI18n } from "vue-i18n";
import type { RuntimeEnvironmentPolicyInput } from "@/shared/api/generated/openapi/types.gen";
import {
  accessPresets,
  type AccessPreset,
  applyAccessPreset,
} from "./access-presets";
const props = defineProps<{
  policy: RuntimeEnvironmentPolicyInput;
  disabled: boolean;
}>();
const emit = defineEmits<{
  "update:policy": [policy: RuntimeEnvironmentPolicyInput];
}>();
const selected = ref<AccessPreset | "">("");
const { t } = useI18n();
const applied = ref(false);
function apply() {
  if (!selected.value || props.disabled) return;
  emit("update:policy", applyAccessPreset(props.policy, selected.value));
  selected.value = "";
  applied.value = true;
}
</script>
<template>
  <details class="presets">
    <summary>{{ t("runtime.accessPresets.title") }}</summary>
    <div>
      <select
        :aria-label="t('runtime.accessPresets.prompt')"
        v-model="selected"
        :disabled="disabled"
        @change="applied = false"
      >
        <option value="">{{ t("runtime.accessPresets.prompt") }}</option>
        <option v-for="name in accessPresets" :key="name" :value="name">
          {{ t("runtime.accessPresets." + name) }}
        </option>
      </select>
      <template v-if="selected">
        <strong>{{ t("runtime.accessPresets.detail." + selected) }}</strong>
        <p>{{ t("runtime.accessPresets.replace") }}</p>
        <button
          type="button"
          class="button"
          :disabled="disabled"
          @click="apply"
        >
          {{ t("runtime.accessPresets.apply") }}
        </button>
      </template>
      <span v-if="applied" role="status">{{
        t("runtime.accessPresets.done")
      }}</span>
    </div>
  </details>
</template>
<style scoped>
.presets {
  min-width: 0;
  border-bottom: 1px solid var(--hairline);
  padding-bottom: 12px;
}
summary {
  font-weight: 600;
  cursor: pointer;
}
.presets div {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 8px;
  margin-top: 10px;
}
select {
  max-width: 100%;
  width: fit-content;
}
button {
  justify-self: start;
  white-space: normal;
}
p {
  margin: 0;
  color: var(--text-secondary);
}
</style>
