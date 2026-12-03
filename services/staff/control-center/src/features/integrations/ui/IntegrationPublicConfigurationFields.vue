<script setup lang="ts">
import IntegrationIntegerBounds from "@/features/integrations/ui/IntegrationIntegerBounds.vue";
import type { IntegrationConfigurationField } from "@/shared/api/generated/openapi/types.gen";
import {
  connectionFieldText,
  connectionOptionText,
  connectionSelectPlaceholder,
} from "@/features/integrations/connection-field-text";
import { computed, useId } from "vue";
import { useI18n } from "vue-i18n";

const props = withDefaults(
  defineProps<{
    fields: readonly IntegrationConfigurationField[];
    values: Readonly<Record<string, string>>;
    problems?: Readonly<Record<string, string>>;
    submitted?: boolean;
    disabled?: boolean;
    definitionName?: string;
  }>(),
  { problems: () => ({}), submitted: false, disabled: false },
);
const emit = defineEmits<{ change: [key: string, value: string] }>();
const fieldPrefix = `integration-configuration-${useId()}`;
const { locale } = useI18n();
const presentedFields = computed(() =>
  props.fields.map((field) => ({
    field,
    text: connectionFieldText(field, locale.value, props.definitionName),
    options: field.allowedValues?.length
      ? field.allowedValues
      : field.valueType === "BOOLEAN"
        ? ["true", "false"]
        : [],
  })),
);
</script>

<template>
  <label
    v-for="{ field, text, options } in presentedFields"
    :key="field.key"
    class="field field--wide"
  >
    <span class="integration-field__heading">
      <span>{{ text.label }}</span>
      <code class="integration-field__key" aria-hidden="true">{{
        field.key
      }}</code>
    </span>
    <select
      v-if="options.length"
      :id="`${fieldPrefix}-${field.key}`"
      :name="`${fieldPrefix}-${field.key}`"
      :value="values[field.key] ?? ''"
      :required="field.required"
      :disabled="disabled"
      :aria-invalid="submitted && Boolean(problems[field.key])"
      :aria-describedby="`${fieldPrefix}-${field.key}-help`"
      @change="
        emit('change', field.key, ($event.target as HTMLSelectElement).value)
      "
    >
      <option :disabled="field.required" value="">
        {{ connectionSelectPlaceholder(field.key, locale) }}
      </option>
      <option v-for="value in options" :key="value" :value="value">
        {{
          connectionOptionText(value, locale, definitionName, text.optionLabels)
        }}
      </option>
    </select>
    <input
      v-else
      :id="`${fieldPrefix}-${field.key}`"
      :name="`${fieldPrefix}-${field.key}`"
      :value="values[field.key] ?? ''"
      :type="field.valueType === 'URL' ? 'url' : 'text'"
      :inputmode="field.valueType === 'INTEGER' ? 'numeric' : undefined"
      :required="field.required"
      :placeholder="text.placeholder"
      :maxlength="
        field.maximumLength ?? (field.valueType === 'URL' ? 2048 : 500)
      "
      :disabled="disabled"
      :aria-invalid="submitted && Boolean(problems[field.key])"
      :aria-describedby="`${fieldPrefix}-${field.key}-help`"
      autocomplete="off"
      @input="
        emit('change', field.key, ($event.target as HTMLInputElement).value)
      "
    />
    <small :id="`${fieldPrefix}-${field.key}-help`">
      {{ text.help }}
      <IntegrationIntegerBounds :field="field" />
      <template v-if="field.valueType === 'STRING_LIST'">
        {{ $t("assistant.planEditor.connectionListHint") }}
      </template>
    </small>
    <small v-if="submitted && problems[field.key]" class="field-error">
      {{ problems[field.key] }}
    </small>
  </label>
</template>

<style scoped>
.integration-field__heading {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 8px;
}
.integration-field__key {
  color: var(--text-secondary);
  font-family: var(--font-mono);
  font-size: 0.78rem;
  font-weight: 400;
  overflow-wrap: anywhere;
}
</style>
