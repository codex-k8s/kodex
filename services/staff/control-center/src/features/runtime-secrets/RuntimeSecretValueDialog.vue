<script setup lang="ts">
import { Eye, EyeOff, KeyRound, RotateCw } from "@lucide/vue";
import { computed, onBeforeUnmount, ref, useId, watch } from "vue";
import { useI18n } from "vue-i18n";
import CodeEditor from "@/shared/ui/CodeEditor.vue";
import VoiceTextarea from "@/shared/ui/VoiceTextarea.vue";
import { jsonSyntaxIssue } from "@/shared/ui/json-diagnostic";
import { useUnsavedChanges } from "@/shared/ui/unsaved-changes";
import { requestConfirmation } from "@/shared/ui/confirmation";

import type { AppProblem } from "@/shared/api/problem";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";

import type {
  RuntimeSecret,
  RuntimeSecretCreateInput,
  RuntimeSecretDraftSuggestion,
  RuntimeSecretRotateInput,
  RuntimeSecretValueType,
} from "./model";
import { validateSecretValue } from "./model";

const props = defineProps<{
  busy?: boolean;
  locked?: boolean;
  submitLabel?: string;
  problem?: AppProblem;
  secret?: RuntimeSecret;
  suggestion?: RuntimeSecretDraftSuggestion;
  allowSshCompose?: boolean;
}>();
const emit = defineEmits<{
  close: [];
  create: [input: RuntimeSecretCreateInput];
  rotate: [input: RuntimeSecretRotateInput];
  safeDraft: [suggestion: RuntimeSecretDraftSuggestion];
}>();

const name = ref("");
const { t } = useI18n();
const fieldPrefix = `runtime-secret-${useId()}`;
const description = ref("");
const valueType = ref<RuntimeSecretValueType>("STRING");
const purpose = ref<"APPLICATION" | "SSH_COMPOSE">("APPLICATION");
const value = ref("");
const showValue = ref(false);
const submitted = ref(false);
useUnsavedChanges(
  computed(() => !props.busy && !props.locked && Boolean(value.value)),
  () => t("runtimeSecrets.draft.unsavedValue"),
);
let revealTimer: ReturnType<typeof setTimeout> | undefined;
const rotating = computed(() => Boolean(props.secret));
const validation = computed(() =>
  validateSecretValue(valueType.value, value.value),
);
const jsonIssue = computed(() =>
  valueType.value === "JSON" && value.value
    ? jsonSyntaxIssue(value.value)
    : undefined,
);
const decodedSize = computed(() =>
  valueType.value === "BINARY" && !validation.value
    ? atob(value.value).length
    : undefined,
);

function clearPlaintext(): void {
  if (revealTimer) clearTimeout(revealTimer);
  value.value = "";
  showValue.value = false;
}

function close(): void {
  if (props.busy) return;
  emit("close");
}

function submit(): void {
  if (props.busy) return;
  submitted.value = true;
  if (validation.value || (!rotating.value && !name.value.trim())) return;
  if (rotating.value) {
    emit("rotate", { valueType: valueType.value, value: value.value });
    return;
  }
  emit("create", {
    ...(purpose.value === "SSH_COMPOSE"
      ? { purpose: "SSH_COMPOSE" as const }
      : {}),
    name: name.value.trim(),
    description: description.value.trim(),
    valueType: valueType.value,
    value: value.value,
  });
}

async function changeType(event: Event): Promise<void> {
  const target = event.target as HTMLSelectElement;
  if (
    value.value &&
    !(await requestConfirmation(t("runtimeSecrets.confirmClear")))
  ) {
    target.value = valueType.value;
    return;
  }
  clearPlaintext();
  valueType.value = target.value as RuntimeSecretValueType;
}
function formatJSON(): void {
  if (props.busy || validation.value) return;
  value.value = JSON.stringify(JSON.parse(value.value), null, 2);
}
watch(showValue, (visible) => {
  if (revealTimer) clearTimeout(revealTimer);
  if (visible)
    revealTimer = setTimeout(() => {
      showValue.value = false;
    }, 30_000);
});
watch(
  () => props.problem?.code,
  (code) => {
    if (code === "FRESH_AUTHENTICATION_REQUIRED") clearPlaintext();
  },
);

watch(
  [
    () => props.secret,
    () => props.suggestion,
    () => props.allowSshCompose,
  ] as const,
  ([secret, suggestion, allowSshCompose]) => {
    clearPlaintext();
    submitted.value = false;
    name.value = secret?.name ?? suggestion?.name ?? "";
    description.value = secret?.description ?? suggestion?.description ?? "";
    valueType.value = secret?.valueType ?? suggestion?.valueType ?? "STRING";
    purpose.value =
      secret?.purpose ??
      (allowSshCompose ? suggestion?.purpose : undefined) ??
      "APPLICATION";
  },
  { immediate: true },
);
watch(
  [name, description, valueType, purpose] as const,
  ([nextName, nextDescription, nextValueType, nextPurpose]) =>
    emit("safeDraft", {
      ...(nextPurpose === "SSH_COMPOSE"
        ? { purpose: "SSH_COMPOSE" as const }
        : {}),
      name: nextName,
      description: nextDescription,
      valueType: nextValueType,
      sourceHelp: props.suggestion?.sourceHelp ?? "",
    }),
  { immediate: true },
);
onBeforeUnmount(clearPlaintext);
</script>

<template>
  <ModalDialog
    :title="
      rotating
        ? $t('runtimeSecrets.rotateTitle')
        : $t('runtimeSecrets.createTitle')
    "
    :busy="busy"
    size="lg"
    @close="close"
  >
    <div class="secret-form">
      <ProblemNotice v-if="problem" :problem="problem" compact />
      <slot />
      <div v-if="secret" class="secret-form__target" role="note">
        <RotateCw :size="20" aria-hidden="true" />
        <div>
          <strong>{{ secret.name }}</strong>
          <p>{{ $t("runtimeSecrets.rotateHelp") }}</p>
        </div>
      </div>

      <label v-if="!rotating" class="field">
        <span>{{ $t("common.name") }}</span>
        <input
          :id="`${fieldPrefix}-name`"
          :name="`${fieldPrefix}-name`"
          v-model="name"
          :disabled="busy || locked"
          :data-dialog-initial-focus="!busy && !locked ? true : undefined"
          maxlength="120"
          autocomplete="off"
          :aria-invalid="submitted && !name.trim()"
        />
        <small v-if="submitted && !name.trim()" class="field-error">
          {{ $t("runtimeSecrets.errors.nameRequired") }}
        </small>
      </label>

      <label v-if="!rotating" class="field">
        <span>{{ $t("common.description") }}</span>
        <VoiceTextarea
          v-model="description"
          :disabled="busy || locked"
          maxlength="1000"
          rows="3"
        />
      </label>

      <label v-if="!rotating && allowSshCompose" class="field">
        <span>{{ $t("runtimeSecrets.purpose") }}</span>
        <select
          v-model="purpose"
          :disabled="busy || locked"
          :id="`${fieldPrefix}-purpose`"
        >
          <option value="APPLICATION">
            {{ $t("runtimeSecrets.purposeApplication") }}
          </option>
          <option value="SSH_COMPOSE">
            {{ $t("runtimeSecrets.purposeSSH") }}
          </option>
        </select>
        <small v-if="purpose === 'SSH_COMPOSE'">{{
          $t("runtimeSecrets.purposeSSHHelp")
        }}</small>
      </label>

      <label v-if="!rotating" class="field">
        <span>{{ $t("runtimeSecrets.valueType") }}</span>
        <select
          :id="`${fieldPrefix}-value-type`"
          :name="`${fieldPrefix}-value-type`"
          :value="valueType"
          :aria-label="$t('runtimeSecrets.valueType')"
          :disabled="busy || locked"
          @change="changeType"
        >
          <option value="STRING">
            {{ $t("runtimeSecrets.types.STRING") }}
          </option>
          <option value="JSON">{{ $t("runtimeSecrets.types.JSON") }}</option>
          <option value="BINARY">
            {{ $t("runtimeSecrets.types.BINARY") }}
          </option>
        </select>
      </label>

      <div class="field">
        <span>{{ $t("runtimeSecrets.value") }}</span>
        <div class="secret-form__value">
          <CodeEditor
            v-if="valueType === 'JSON' && showValue"
            v-model="value"
            language="json"
            :label="$t('runtimeSecrets.value')"
            :disabled="busy || locked"
            sensitive
          />
          <textarea
            v-else
            :id="`${fieldPrefix}-value`"
            :name="`${fieldPrefix}-value`"
            v-model="value"
            :class="{ 'secret-form__masked': !showValue }"
            :aria-label="$t('runtimeSecrets.value')"
            :disabled="busy || locked"
            :data-dialog-initial-focus="
              rotating && !busy && !locked ? true : undefined
            "
            rows="8"
            maxlength="699052"
            autocomplete="new-password"
            autocapitalize="off"
            spellcheck="false"
            :aria-invalid="submitted && Boolean(validation)"
          />
          <button
            class="icon-button"
            type="button"
            :aria-label="
              showValue
                ? $t('runtimeSecrets.hideEnteredValue')
                : $t('runtimeSecrets.showEnteredValue')
            "
            :disabled="busy"
            @click="showValue = !showValue"
          >
            <EyeOff v-if="showValue" :size="18" aria-hidden="true" />
            <Eye v-else :size="18" aria-hidden="true" />
          </button>
        </div>
        <button
          v-if="valueType === 'JSON' && showValue"
          class="button"
          type="button"
          :disabled="busy || locked || Boolean(validation)"
          @click="formatJSON"
        >
          {{ $t("runtimeSecrets.formatJSON") }}
        </button>
        <small class="field-hint">{{ $t("runtimeSecrets.valueHelp") }}</small>
        <small v-if="submitted && validation" class="field-error">
          {{ $t(`runtimeSecrets.errors.${validation}`) }}
        </small>
        <small v-if="submitted && jsonIssue" class="field-error">{{
          $t("common.invalidJsonAt", jsonIssue)
        }}</small>
        <small v-if="decodedSize !== undefined">{{
          $t("runtimeSecrets.decodedSize", { size: decodedSize })
        }}</small>
      </div>
    </div>
    <template #actions>
      <button class="button" type="button" :disabled="busy" @click="close">
        {{ $t("common.cancel") }}
      </button>
      <button
        class="button button--primary"
        type="button"
        :disabled="busy"
        @click="submit"
      >
        <RotateCw v-if="rotating" :size="16" aria-hidden="true" />
        <KeyRound v-else :size="16" aria-hidden="true" />
        {{
          submitLabel ??
          (rotating ? $t("runtimeSecrets.rotate") : $t("runtimeSecrets.create"))
        }}
      </button>
    </template>
  </ModalDialog>
</template>

<style scoped>
.secret-form {
  display: grid;
  gap: 18px;
}
.secret-form__target {
  display: grid;
  grid-template-columns: 24px minmax(0, 1fr);
  gap: 12px;
  padding: 14px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--panel);
}
.secret-form__target p {
  margin: 4px 0 0;
  color: var(--text-secondary);
}
.secret-form__value {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 42px;
  gap: 8px;
}
.secret-form__value textarea {
  min-width: 0;
  font-family: var(--font-mono);
}
.secret-form__masked {
  -webkit-text-security: disc;
}
@supports not (-webkit-text-security: disc) {
  .secret-form__masked {
    color: transparent;
    caret-color: var(--text);
  }
}
.field-hint {
  color: var(--text-secondary);
}
</style>
