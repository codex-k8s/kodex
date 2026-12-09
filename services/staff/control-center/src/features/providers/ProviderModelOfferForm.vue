<script setup lang="ts">
import { ref } from "vue";
import type { ProviderModelOfferSpec } from "@/shared/api/generated/openapi/types.gen";
import {
  isPriced,
  normalizeModelOfferSpec,
  parseOfferValues,
  priceKinds,
  tariffDirections,
  tariffModalities,
  tariffUnits,
} from "./model-offer";

const props = defineProps<{
  modelId: string;
  plan: string;
  initial: ProviderModelOfferSpec;
  updating: boolean;
  busy: boolean;
}>();
const emit = defineEmits<{
  save: [
    value: { modelId: string; plan: string; spec: ProviderModelOfferSpec },
  ];
  cancel: [];
}>();

const id = ref(props.modelId);
const planKey = ref(props.plan);
const spec = ref<ProviderModelOfferSpec>({
  ...props.initial,
  tariffs: props.initial.tariffs.map((rate) => ({
    ...rate,
    cache: rate.cache === "DEFAULT" ? "" : rate.cache,
  })),
});
const input = ref(props.initial.inputModalities.join(", "));
const output = ref(props.initial.outputModalities.join(", "));
const efforts = ref(props.initial.reasoningEfforts.join(", "));
const invalid = ref(false);

const limits = [
  "contextTokens",
  "inputTokens",
  "outputTokens",
  "reasoningBudgetMin",
  "reasoningBudgetMax",
] as const;
const limitLabels = {
  contextTokens: "contextTokens",
  inputTokens: "inputTokens",
  outputTokens: "outputTokens",
  reasoningBudgetMin: "reasoningMinimum",
  reasoningBudgetMax: "reasoningMaximum",
} as const;
const supportFields = ["tools", "structuredOutput", "streaming"] as const;
const supportStates = ["UNKNOWN", "SUPPORTED", "UNSUPPORTED"] as const;

function save(): void {
  const normalized = normalizeModelOfferSpec({
    ...spec.value,
    inputModalities: parseOfferValues(input.value),
    outputModalities: parseOfferValues(output.value),
    reasoningEfforts: parseOfferValues(efforts.value),
  });
  invalid.value =
    !normalized.title ||
    !id.value.trim() ||
    (isPriced(normalized.pricingKind) && !normalized.tariffs.length);
  if (!invalid.value)
    emit("save", {
      modelId: id.value.trim(),
      plan: planKey.value.trim(),
      spec: normalized,
    });
}
</script>

<template>
  <form class="model-offer-form" @submit.prevent="save">
    <fieldset :disabled="busy" class="model-offer-form__fields">
      <label>
        {{ $t("modelDiscovery.offer.modelId") }}
        <input
          v-model="id"
          type="text"
          maxlength="256"
          required
          :readonly="updating || !!modelId"
        />
      </label>
      <label>
        {{ $t("modelDiscovery.offer.plan") }}
        <input
          v-model="planKey"
          type="text"
          maxlength="64"
          pattern="[a-z][a-z0-9_.\-]{0,63}"
          required
          :readonly="updating"
        />
      </label>
      <label>
        {{ $t("modelDiscovery.offer.name") }}
        <input
          v-model="spec.title"
          type="text"
          maxlength="160"
          required
          data-dialog-initial-focus
        />
      </label>
      <label>
        {{ $t("modelDiscovery.family") }}
        <input v-model="spec.family" type="text" maxlength="128" />
      </label>
      <label v-for="field in limits" :key="field">
        {{ $t(`modelDiscovery.${limitLabels[field]}`) }}
        <input
          v-model="spec[field]"
          type="text"
          inputmode="numeric"
          maxlength="13"
          pattern="[0-9]{1,13}"
          :placeholder="$t('modelDiscovery.unknown')"
        />
      </label>
      <label>
        {{ $t("modelDiscovery.inputModality") }}
        <input v-model="input" type="text" maxlength="1040" />
      </label>
      <label>
        {{ $t("modelDiscovery.outputModality") }}
        <input v-model="output" type="text" maxlength="1040" />
      </label>
      <label>
        {{ $t("modelDiscovery.reasoningEfforts") }}
        <input v-model="efforts" type="text" maxlength="520" />
      </label>
      <label v-for="field in supportFields" :key="field">
        {{ $t(`modelDiscovery.${field}`) }}
        <select v-model="spec[field]">
          <option v-for="state in supportStates" :key="state" :value="state">
            {{ $t(`modelDiscovery.capabilityStates.${state}`) }}
          </option>
        </select>
      </label>
      <label>
        {{ $t("modelDiscovery.pricing") }}
        <select v-model="spec.pricingKind">
          <option v-for="kind in priceKinds" :key="kind" :value="kind">
            {{ $t(`modelDiscovery.pricingKinds.${kind}`) }}
          </option>
        </select>
      </label>
      <template v-if="isPriced(spec.pricingKind)">
        <label>
          {{ $t("modelDiscovery.offer.currency") }}
          <input
            v-model="spec.currency"
            type="text"
            maxlength="3"
            pattern="[a-zA-Z]{3}"
            required
            placeholder="USD"
          />
        </label>
        <fieldset
          v-for="(rate, index) in spec.tariffs"
          :key="index"
          class="model-offer-form__rate"
        >
          <legend>
            {{ $t("modelDiscovery.offer.rate", { number: index + 1 }) }}
          </legend>
          <label>
            {{ $t("modelDiscovery.offer.direction") }}
            <select v-model="rate.direction">
              <option
                v-for="kind in tariffDirections"
                :key="kind"
                :value="kind"
              >
                {{ $t(`modelDiscovery.directions.${kind}`) }}
              </option>
            </select>
          </label>
          <label>
            {{ $t("modelDiscovery.offer.modality") }}
            <select v-model="rate.modality">
              <option
                v-for="kind in tariffModalities"
                :key="kind"
                :value="kind"
              >
                {{ kind }}
              </option>
            </select>
          </label>
          <label>
            {{ $t("modelDiscovery.offer.unit") }}
            <select v-model="rate.unit">
              <option v-for="unit in tariffUnits" :key="unit" :value="unit">
                {{ $t(`modelDiscovery.units.${unit}`) }}
              </option>
            </select>
          </label>
          <label>
            {{ $t("modelDiscovery.offer.amount") }}
            <input
              v-model="rate.amount"
              inputmode="decimal"
              maxlength="30"
              pattern="(0|[1-9][0-9]{0,13})(\.[0-9]{1,15})?"
              required
            />
          </label>
          <label v-if="rate.direction.startsWith('CACHE_')">
            {{ $t("modelDiscovery.offer.cacheKind") }}
            <select v-model="rate.cache">
              <option value="">
                {{ $t("modelDiscovery.offer.cacheDefault") }}
              </option>
              <option value="EXPLICIT">
                {{ $t("modelDiscovery.cacheExplicit") }}
              </option>
            </select>
          </label>
          <label v-if="rate.direction === 'CACHE_WRITE'">
            {{ $t("modelDiscovery.offer.ttl") }}
            <input
              v-model="rate.ttl"
              maxlength="9"
              pattern="[1-9][0-9]{0,7}[smhd]"
              placeholder="5m"
            />
          </label>
          <button
            type="button"
            class="button"
            @click="spec.tariffs.splice(index, 1)"
          >
            {{ $t("modelDiscovery.offer.removeRate", { number: index + 1 }) }}
          </button>
        </fieldset>
        <button
          v-if="spec.tariffs.length < 64"
          type="button"
          class="button"
          @click="
            spec.tariffs.push({
              direction: 'INPUT',
              modality: 'text',
              unit: 'MILLION_TOKENS',
              amount: '',
              cache: '',
              ttl: '',
            })
          "
        >
          {{ $t("modelDiscovery.offer.addRate") }}
        </button>
      </template>
    </fieldset>
    <p v-if="invalid" role="alert">
      {{ $t("modelDiscovery.offer.validation") }}
    </p>
    <div class="model-offer-form__actions">
      <button
        type="button"
        class="button"
        :disabled="busy"
        @click="emit('cancel')"
      >
        {{ $t("common.cancel") }}
      </button>
      <button type="submit" class="button button--primary" :disabled="busy">
        {{ $t("common.save") }}
      </button>
    </div>
  </form>
</template>

<style scoped>
.model-offer-form__fields,
.model-offer-form__rate {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 12rem), 1fr));
  gap: 0.75rem;
  min-width: 0;
}
.model-offer-form__fields {
  padding: 0;
  border: 0;
}
.model-offer-form__rate {
  grid-column: 1 / -1;
}
.model-offer-form__fields label {
  display: grid;
  gap: 0.25rem;
}
.model-offer-form__actions {
  display: flex;
  justify-content: flex-end;
  gap: 0.5rem;
  margin-block-start: 1rem;
}
</style>
