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
  props.fields.map((field) => {
    const id = `${fieldPrefix}-${field.key}`;
    const error = props.submitted ? props.problems[field.key] : undefined;
    return {
      field,
      id,
      error,
      describedBy: error ? `${id}-help ${id}-error` : `${id}-help`,
      text: connectionFieldText(field, locale.value, props.definitionName),
      options: field.allowedValues?.length
        ? field.allowedValues
        : field.valueType === "BOOLEAN"
          ? ["true", "false"]
          : [],
    };
  }),
);
</script>

<template>
  <div
    v-for="{ field, id, text, options, error, describedBy } in presentedFields"
    :key="field.key"
    class="field field--wide"
  >
    <label :for="id" class="integration-field__heading">
      <span>{{ text.label }}</span>
      <code class="integration-field__key" aria-hidden="true">{{
        field.key
      }}</code>
    </label>
    <select
      v-if="options.length"
      :id="id"
      :name="id"
      :value="values[field.key] ?? ''"
      :required="field.required"
      :disabled="disabled"
      :aria-invalid="Boolean(error)"
      :aria-describedby="describedBy"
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
      :id="id"
      :name="id"
      :value="values[field.key] ?? ''"
      :type="field.valueType === 'URL' ? 'url' : 'text'"
      :inputmode="field.valueType === 'INTEGER' ? 'numeric' : undefined"
      :required="field.required"
      :placeholder="text.placeholder"
      :maxlength="
        field.maximumLength ?? (field.valueType === 'URL' ? 2048 : 500)
      "
      :disabled="disabled"
      :aria-invalid="Boolean(error)"
      :aria-describedby="describedBy"
      autocomplete="off"
      @input="
        emit('change', field.key, ($event.target as HTMLInputElement).value)
      "
    />
    <small :id="`${id}-help`">
      {{ text.help }}
      <IntegrationIntegerBounds :field="field" />
      <template v-if="field.valueType === 'STRING_LIST'">
        {{ $t("assistant.planEditor.connectionListHint") }}
      </template>
    </small>
    <small v-if="error" :id="`${id}-error`" class="field-error">
      {{ error }}
    </small>
  </div>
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
