<script setup lang="ts">
import { computed, useId } from "vue";
import { useI18n } from "vue-i18n";
import { connectionCredentialText } from "@/features/integrations/connection-field-text";
import type { IntegrationLocalizedFieldText } from "@/shared/api/generated/openapi/types.gen";

const props = defineProps<{
  modelValue: string;
  optional?: boolean;
  credentialSecretKey?: string;
  definitionName?: string;
  localized?: IntegrationLocalizedFieldText;
  authenticationScheme?: unknown;
  invalid?: boolean;
  disabled?: boolean;
  multiline?: boolean;
}>();
const emit = defineEmits<{ "update:modelValue": [value: string] }>();
const fieldPrefix = `integration-credential-${useId()}`;
const helpId = `${fieldPrefix}-help`;
const errorId = `${fieldPrefix}-error`;
const describedBy = computed(() =>
  props.invalid ? `${helpId} ${errorId}` : helpId,
);
const { t, locale } = useI18n();
const presented = computed(() =>
  connectionCredentialText(
    props.credentialSecretKey,
    locale.value,
    props.definitionName,
    props.localized,
    typeof props.authenticationScheme === "string"
      ? props.authenticationScheme
      : undefined,
  ),
);
const label = computed(
  () =>
    presented.value.label ??
    t(
      props.multiline
        ? "integrations.sshPrivateKeyValue"
        : "integrations.credentialValue",
    ),
);
const help = computed(
  () =>
    presented.value.help ??
    t(
      props.multiline
        ? "integrations.sshPrivateKeyHelp"
        : "integrations.credentialValueHelp",
    ),
);
</script>

<template>
  <div class="field field--wide card credential-boundary">
    <label :for="fieldPrefix" class="credential-field__heading">
      <strong>{{ label }}</strong>
      <code v-if="credentialSecretKey" aria-hidden="true">{{
        credentialSecretKey
      }}</code>
    </label>
    <textarea
      v-if="multiline"
      class="ssh-credential-input"
      :id="fieldPrefix"
      :name="fieldPrefix"
      :value="modelValue"
      :placeholder="presented.placeholder"
      rows="7"
      :required="!optional"
      maxlength="16384"
      autocomplete="off"
      autocapitalize="none"
      spellcheck="false"
      :disabled="disabled"
      :aria-invalid="invalid || undefined"
      :aria-describedby="describedBy"
      @input="
        emit('update:modelValue', ($event.target as HTMLTextAreaElement).value)
      "
    />
    <input
      v-else
      :id="fieldPrefix"
      :name="fieldPrefix"
      :value="modelValue"
      :placeholder="presented.placeholder"
      type="password"
      :required="!optional"
      maxlength="16384"
      autocomplete="new-password"
      autocapitalize="none"
      spellcheck="false"
      :disabled="disabled"
      :aria-invalid="invalid || undefined"
      :aria-describedby="describedBy"
      @input="
        emit('update:modelValue', ($event.target as HTMLInputElement).value)
      "
    />
    <small :id="helpId">{{ help }}</small>
    <small v-if="invalid" :id="errorId" class="field-error">
      {{ $t("integrations.credentialRequired") }}
    </small>
  </div>
</template>

<style scoped>
.credential-boundary {
  display: grid;
  gap: 6px;
  margin: 0;
  border-radius: 8px;
  background: var(--panel);
}
.credential-field__heading {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 8px;
}
.credential-field__heading code {
  color: var(--text-secondary);
  font-family: var(--font-mono);
  font-size: 0.78rem;
  overflow-wrap: anywhere;
}
</style>
