<script setup lang="ts">
import { Download, Plus, Trash2 } from "@lucide/vue";
import { computed, nextTick, reactive, ref, useId, watch } from "vue";
import { useI18n } from "vue-i18n";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import type { AppProblem } from "@/shared/api/problem";
import type { ModelDiscoveryModel } from "@/shared/api/generated/openapi/types.gen";
import {
  buildProviderRegistration,
  maximumRegistrationModels,
  maximumRegistrationTokens,
  minimumRegistrationThinkingBudget,
  providerRegistrationApis,
  providerRegistrationRouteKinds,
  registrationEffortsForApi,
  registrationSeed,
  registrationThinkingBudgetMaximum,
  type ProviderRegistration,
  type ProviderRegistrationModelDraft,
} from "./registration";

const props = defineProps<{
  initialModel?: ModelDiscoveryModel;
  exportBusy?: boolean;
  exportFailed?: boolean;
  canDecide?: boolean;
  submitBusy?: boolean;
  submitProblem?: AppProblem;
}>();
const emit = defineEmits<{
  close: [];
  export: [registration: ProviderRegistration];
  submit: [registration: ProviderRegistration, review?: boolean];
}>();
const { t, locale } = useI18n();
const formId = useId();
const issueId = useId();
const formElement = ref<HTMLFormElement>();
const submitted = ref(false);
let nextModelKey = 0;
function emptyModel(initial?: ProviderRegistrationModelDraft) {
  return {
    key: ++nextModelKey,
    id: initial?.id ?? "",
    contextTokens: initial?.contextTokens ?? "",
    outputTokens: initial?.outputTokens ?? "",
    imageInput: false,
    reasoningEfforts: [] as string[],
    defaultReasoningEffort: "",
    thinkingBudgetTokens: "" as number | string,
  };
}

const seed = registrationSeed(props.initialModel);
const input = reactive({ ...seed, models: seed.models.map(emptyModel) });
watch(
  () => [input.api, input.routeKind],
  () => {
    if (input.probeMode !== "DISABLED") input.probeMode = "";
  },
);
const availableEfforts = computed(() => registrationEffortsForApi(input.api));

function clearUnavailableDefault(model: ReturnType<typeof emptyModel>): void {
  if (!model.reasoningEfforts.includes(model.defaultReasoningEffort))
    model.defaultReasoningEffort = "";
}

watch(
  () => input.api,
  (api) => {
    for (const model of input.models) {
      model.reasoningEfforts = availableEfforts.value.filter((effort) =>
        model.reasoningEfforts.includes(effort),
      );
      clearUnavailableDefault(model);
      if (api !== "MESSAGES") model.thinkingBudgetTokens = "";
    }
  },
  { flush: "sync" },
);

function changeEffort(
  model: ReturnType<typeof emptyModel>,
  effort: string,
  event: Event,
): void {
  if (!(event.currentTarget instanceof HTMLInputElement)) return;
  model.reasoningEfforts = event.currentTarget.checked
    ? [...model.reasoningEfforts, effort]
    : model.reasoningEfforts.filter((chosen) => chosen !== effort);
  clearUnavailableDefault(model);
}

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

const busy = computed(() => props.exportBusy || props.submitBusy);

async function complete(action: "submit" | "export" | "review"): Promise<void> {
  if (busy.value) return;
  submitted.value = true;
  const { registration } = validation.value;
  if (registration) {
    if (action === "review" && props.canDecide)
      emit("submit", registration, true);
    else if (action === "submit") emit("submit", registration);
    else emit("export", registration);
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
    :busy="busy"
    size="lg"
    @close="emit('close')"
  >
    <form
      :id="formId"
      ref="formElement"
      class="provider-registration"
      novalidate
      @submit.prevent="complete('submit')"
    >
      <p>{{ t("providers.registration.handoff") }}</p>
      <ProblemNotice v-if="submitProblem" :problem="submitProblem" />
      <p v-if="exportFailed" class="field-error" role="alert">
        {{ t("providers.registration.fingerprintFailed") }}
      </p>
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
            <option v-if="initialModel" value="" disabled>
              {{ t("providers.registration.chooseApi") }}
            </option>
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
        <label v-if="input.routeKind === 'DIRECT'" class="field">
          <span>{{ t("providers.registration.probeMode") }}</span>
          <select v-model="input.probeMode" name="provider-probe-mode">
            <option value="">
              {{ t("providers.registration.probeAuto") }}
            </option>
            <template v-if="input.api === 'CHAT_COMPLETIONS'">
              <option value="MAX_COMPLETION_TOKENS">
                max_completion_tokens
              </option>
              <option value="MAX_TOKENS">max_tokens</option>
            </template>
            <option value="DISABLED">
              {{ t("providers.registration.probeDisabled") }}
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
        <label
          ><input v-model="model.imageInput" type="checkbox" />{{
            locale.startsWith("ru") ? "Принимает изображения" : "Accepts images"
          }}</label
        >
        <fieldset
          v-if="availableEfforts.length"
          class="provider-registration__reasoning"
        >
          <legend>{{ t("providers.registration.reasoningEfforts") }}</legend>
          <div
            class="provider-registration__efforts"
            tabindex="-1"
            :aria-invalid="invalid('reasoningEfforts', index)"
            :aria-describedby="
              invalid('reasoningEfforts', index) ? issueId : undefined
            "
          >
            <label v-for="effort in availableEfforts" :key="effort">
              <input
                type="checkbox"
                name="provider-model-reasoning-effort"
                :value="effort"
                :checked="model.reasoningEfforts.includes(effort)"
                @change="changeEffort(model, effort, $event)"
              />
              {{ effort }}
            </label>
          </div>
          <label v-if="model.reasoningEfforts.length" class="field">
            <span>{{
              t("providers.registration.defaultReasoningEffort")
            }}</span>
            <select
              v-model="model.defaultReasoningEffort"
              name="provider-model-default-reasoning-effort"
              required
              :aria-invalid="invalid('defaultReasoningEffort', index)"
              :aria-describedby="
                invalid('defaultReasoningEffort', index) ? issueId : undefined
              "
            >
              <option value="" disabled>
                {{ t("providers.registration.chooseDefaultReasoning") }}
              </option>
              <option
                v-for="effort in availableEfforts.filter((value) =>
                  model.reasoningEfforts.includes(value),
                )"
                :key="effort"
                :value="effort"
              >
                {{ effort }}
              </option>
            </select>
          </label>
        </fieldset>
        <label v-else-if="input.api === 'MESSAGES'" class="field">
          <span>{{ t("providers.registration.thinkingBudget") }}</span>
          <input
            v-model="model.thinkingBudgetTokens"
            name="provider-model-thinking-budget"
            type="number"
            :min="minimumRegistrationThinkingBudget"
            :max="registrationThinkingBudgetMaximum(model.outputTokens)"
            step="1"
            :aria-invalid="invalid('thinkingBudgetTokens', index)"
            :aria-describedby="
              invalid('thinkingBudgetTokens', index) ? issueId : undefined
            "
          />
          <small
            v-if="
              registrationThinkingBudgetMaximum(model.outputTokens) >=
              minimumRegistrationThinkingBudget
            "
          >
            {{
              t("runtimeOverlay.thinkingBudgetRange", {
                minimum: minimumRegistrationThinkingBudget,
                maximum: registrationThinkingBudgetMaximum(model.outputTokens),
              })
            }}
          </small>
          <small v-else>{{
            t("providers.registration.thinkingBudgetUnavailable", {
              minimumOutput: minimumRegistrationThinkingBudget * 2,
            })
          }}</small>
        </label>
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
        :disabled="busy"
        @click="emit('close')"
      >
        {{ t("common.cancel") }}
      </button>
      <button
        class="button button--secondary"
        type="button"
        :aria-disabled="busy || undefined"
        @click="complete('export')"
      >
        <Download :size="16" aria-hidden="true" />{{
          t("providers.registration.download")
        }}
      </button>
      <button
        v-if="canDecide"
        class="button button--primary"
        type="button"
        :disabled="busy"
        @click="complete('review')"
      >
        {{ t("routeReview.create") }}
      </button>
      <button
        :class="['button', canDecide ? 'button--secondary' : 'button--primary']"
        :form="formId"
        type="submit"
        :aria-disabled="busy || undefined"
      >
        {{ t("providers.registration.requests.submit") }}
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
.provider-registration__reasoning {
  display: grid;
  gap: 8px;
  min-inline-size: 0;
  margin: 0;
  padding: 0;
  border: 0;
}
.provider-registration__efforts {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 16px;
}
.provider-registration__efforts label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
@media (max-width: 560px) {
  .provider-registration .form-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
