<script setup lang="ts">
import { Download, Plus, Trash2 } from "@lucide/vue";
import { computed, nextTick, reactive, ref, useId } from "vue";
import { useI18n } from "vue-i18n";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import {
  buildProviderRegistration,
  maximumRegistrationModels,
  maximumRegistrationTokens,
  providerRegistrationApis,
  providerRegistrationRouteKinds,
  type ProviderRegistration,
  type ProviderRegistrationModelDraft,
} from "./registration";

const emit = defineEmits<{
  close: [];
  export: [registration: ProviderRegistration];
}>();
const { t } = useI18n();
const formId = useId();
const issueId = useId();
const formElement = ref<HTMLFormElement>();
const submitted = ref(false);
let nextModelKey = 0;
function emptyModel(): ProviderRegistrationModelDraft & { key: number } {
  return { key: ++nextModelKey, id: "", contextTokens: "", outputTokens: "" };
}

const input = reactive({
  providerId: "",
  baseUrl: "",
  api: "CHAT_COMPLETIONS",
  routeKind: "DIRECT",
  routeVersion: "",
  models: [emptyModel()],
});
const validation = computed(() => buildProviderRegistration(input));
const issue = computed(() =>
  submitted.value ? validation.value.issue : undefined,
);
const issueMessage = computed(() => {
  const current = issue.value;
  if (!current) return "";
  const key =
    "duplicate" in current && current.duplicate ? "duplicate" : current.field;
  return t(`providers.registration.errors.${key}`, {
    number: "modelIndex" in current ? current.modelIndex + 1 : 0,
    limit: maximumRegistrationTokens,
  });
});

function invalid(
  field: NonNullable<typeof issue.value>["field"],
  modelIndex?: number,
): true | undefined {
  const current = issue.value;
  if (
    current?.field === field &&
    ("modelIndex" in current
      ? current.modelIndex === modelIndex
      : modelIndex === undefined)
  )
    return true;
  return undefined;
}

async function focusModel(index: number): Promise<void> {
  await nextTick();
  const modelIds = formElement.value?.querySelectorAll<HTMLInputElement>(
    '[name="provider-model-id"]',
  );
  modelIds?.[index]?.focus();
}

function addModel(): void {
  if (input.models.length >= maximumRegistrationModels) return;
  input.models.push(emptyModel());
  void focusModel(input.models.length - 1);
}

function removeModel(index: number): void {
  if (input.models.length <= 1) return;
  input.models.splice(index, 1);
  void focusModel(Math.min(index, input.models.length - 1));
}

async function submit(): Promise<void> {
  submitted.value = true;
  const { registration } = validation.value;
  if (registration) {
    emit("export", registration);
    return;
  }
  await nextTick();
  formElement.value
    ?.querySelector<HTMLElement>('[aria-invalid="true"]')
    ?.focus();
}
</script>

<template>
  <ModalDialog
    :title="t('providers.registration.title')"
    size="lg"
    @close="emit('close')"
  >
    <form
      :id="formId"
      ref="formElement"
      class="provider-registration"
      novalidate
      @submit.prevent="submit"
    >
      <p>{{ t("providers.registration.handoff") }}</p>
      <p v-if="issueMessage" :id="issueId" class="field-error" role="alert">
        {{ issueMessage }}
      </p>
      <div class="form-grid">
        <label class="field">
          <span>{{ t("providers.registration.providerId") }}</span>
          <input
            v-model="input.providerId"
            name="provider-id"
            maxlength="63"
            autocomplete="off"
            spellcheck="false"
            required
            data-dialog-initial-focus
            :aria-invalid="invalid('providerId')"
            :aria-describedby="invalid('providerId') ? issueId : undefined"
          />
          <small>{{ t("providers.registration.providerIdHint") }}</small>
        </label>
        <label class="field">
          <span>{{ t("providers.registration.baseUrl") }}</span>
          <input
            v-model="input.baseUrl"
            name="provider-base-url"
            type="url"
            maxlength="512"
            placeholder="https://api.example.com/v1"
            autocomplete="off"
            spellcheck="false"
            required
            :aria-invalid="invalid('baseUrl')"
            :aria-describedby="invalid('baseUrl') ? issueId : undefined"
          />
        </label>
        <label class="field">
          <span>{{ t("providers.registration.api") }}</span>
          <select
            v-model="input.api"
            name="provider-api"
            required
            :aria-invalid="invalid('api')"
            :aria-describedby="invalid('api') ? issueId : undefined"
          >
            <option
              v-for="api in providerRegistrationApis"
              :key="api"
              :value="api"
            >
              {{ t(`providers.registration.apis.${api}`) }}
            </option>
          </select>
        </label>
        <label class="field">
          <span>{{ t("providers.registration.routeKind") }}</span>
          <select
            v-model="input.routeKind"
            name="provider-route-kind"
            required
            :aria-invalid="invalid('routeKind')"
            :aria-describedby="invalid('routeKind') ? issueId : undefined"
          >
            <option
              v-for="kind in providerRegistrationRouteKinds"
              :key="kind"
              :value="kind"
            >
              {{ t(`providers.registration.routes.${kind}`) }}
            </option>
          </select>
        </label>
        <label v-if="input.routeKind !== 'DIRECT'" class="field">
          <span>{{ t("providers.registration.routeVersion") }}</span>
          <input
            v-model="input.routeVersion"
            name="provider-route-version"
            maxlength="64"
            autocomplete="off"
            spellcheck="false"
            required
            :aria-invalid="invalid('routeVersion')"
            :aria-describedby="invalid('routeVersion') ? issueId : undefined"
          />
        </label>
      </div>
      <fieldset
        v-for="(model, index) in input.models"
        :key="model.key"
        class="provider-registration__model"
      >
        <legend>
          {{ t("providers.registration.modelTitle", { number: index + 1 }) }}
        </legend>
        <div class="form-grid">
          <label class="field field--wide">
            <span>{{ t("providers.registration.modelId") }}</span>
            <input
              v-model="model.id"
              name="provider-model-id"
              maxlength="128"
              autocomplete="off"
              spellcheck="false"
              required
              :aria-invalid="invalid('id', index)"
              :aria-describedby="invalid('id', index) ? issueId : undefined"
            />
          </label>
          <label class="field">
            <span>{{ t("providers.registration.contextTokens") }}</span>
            <input
              v-model="model.contextTokens"
              name="provider-model-context"
              type="number"
              min="1"
              :max="maximumRegistrationTokens"
              step="1"
              required
              :aria-invalid="invalid('contextTokens', index)"
              :aria-describedby="
                invalid('contextTokens', index) ? issueId : undefined
              "
            />
          </label>
          <label class="field">
            <span>{{ t("providers.registration.outputTokens") }}</span>
            <input
              v-model="model.outputTokens"
              name="provider-model-output"
              type="number"
              min="1"
              :max="maximumRegistrationTokens"
              step="1"
              required
              :aria-invalid="invalid('outputTokens', index)"
              :aria-describedby="
                invalid('outputTokens', index) ? issueId : undefined
              "
            />
          </label>
        </div>
        <button
          v-if="input.models.length > 1"
          class="button button--ghost"
          type="button"
          :aria-label="
            t('providers.registration.removeModelNumber', { number: index + 1 })
          "
          @click="removeModel(index)"
        >
          <Trash2 :size="16" aria-hidden="true" />{{
            t("providers.registration.removeModel")
          }}
        </button>
      </fieldset>
      <button
        class="button button--secondary"
        type="button"
        :disabled="input.models.length >= maximumRegistrationModels"
        @click="addModel"
      >
        <Plus :size="16" aria-hidden="true" />{{
          t("providers.registration.addModel")
        }}
      </button>
    </form>
    <template #actions>
      <button
        class="button button--secondary"
        type="button"
        @click="emit('close')"
      >
        {{ t("common.cancel") }}
      </button>
      <button class="button button--primary" :form="formId" type="submit">
        <Download :size="16" aria-hidden="true" />{{
          t("providers.registration.download")
        }}
      </button>
    </template>
  </ModalDialog>
</template>

<style scoped>
.provider-registration {
  display: grid;
  gap: 16px;
  min-width: 0;
}
.provider-registration p {
  margin: 0;
}
.provider-registration > button,
.provider-registration__model > button {
  justify-self: start;
}
.provider-registration__model {
  display: grid;
  gap: 12px;
  min-inline-size: 0;
  margin: 0;
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: 10px;
}
@media (max-width: 560px) {
  .provider-registration .form-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
