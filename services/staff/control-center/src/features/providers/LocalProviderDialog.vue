<script setup lang="ts">
import { computed, onScopeDispose, ref, useId, watch } from "vue";
import type { AppProblem } from "@/shared/api/problem";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import {
  localRegistrationUrl,
  localHttpRegistration,
  providerRegistrationApis,
  type ProviderRegistration,
} from "./registration";

const props = defineProps<{ busy: boolean; problem?: AppProblem }>();
const emit = defineEmits<{
  close: [];
  submit: [registration: ProviderRegistration, review: true];
}>();
const formId = useId();
const baseUrl = ref("");
const endpoint = computed(() => localRegistrationUrl(baseUrl.value));
const api = ref("");
const confirmed = ref(false);
const invalidUrl = ref(false);
const preparing = ref(false);
const failed = ref(false);
const busy = computed(() => props.busy || preparing.value);
let disposed = false;
onScopeDispose(() => {
  disposed = true;
});
watch(
  [baseUrl, api],
  () => {
    confirmed.value = false;
    invalidUrl.value = false;
  },
  { flush: "sync" },
);

async function submit() {
  if (busy.value || !confirmed.value || !api.value) return;
  invalidUrl.value = !endpoint.value;
  if (invalidUrl.value) return;
  preparing.value = true;
  failed.value = false;
  try {
    const registration = await localHttpRegistration(baseUrl.value, api.value);
    if (
      !disposed &&
      registration.base_url === endpoint.value &&
      registration.api === api.value
    )
      emit("submit", registration, true);
  } catch {
    failed.value = true;
  } finally {
    preparing.value = false;
  }
}
</script>

<template>
  <ModalDialog
    :title="$t('routeReview.local.add')"
    :busy="busy"
    @close="emit('close')"
  >
    <form :id="formId" class="local-provider" @submit.prevent="submit">
      <ProblemNotice v-if="problem" :problem="problem" />
      <p v-if="failed" role="alert">{{ $t("routeReview.local.failed") }}</p>
      <p>{{ $t("routeReview.local.steps") }}</p>
      <label class="field">
        <span>{{ $t("routeReview.local.url") }}</span>
        <input
          v-model="baseUrl"
          name="local-provider-base-url"
          type="url"
          required
          :disabled="busy"
          maxlength="512"
          placeholder="http://192.168.10.50:8080/api/v1"
          :aria-describedby="formId + '-url-hint'"
          data-dialog-initial-focus
          autocomplete="off"
          spellcheck="false"
          :aria-invalid="invalidUrl || undefined"
        />
        <small :id="formId + '-url-hint'">{{
          $t("routeReview.local.urlHint")
        }}</small>
        <small v-if="endpoint && endpoint !== baseUrl.trim()">{{
          $t("routeReview.local.normalized", { url: endpoint })
        }}</small>
        <small v-if="invalidUrl" class="field-error" role="alert">{{
          $t("routeReview.local.invalid")
        }}</small>
      </label>
      <label class="field">
        <span>{{ $t("routeReview.local.api") }}</span>
        <select
          v-model="api"
          name="local-provider-api"
          required
          :disabled="busy"
        >
          <option value="" disabled>
            {{ $t("providers.registration.chooseApi") }}
          </option>
          <option
            v-for="protocol in providerRegistrationApis"
            :key="protocol"
            :value="protocol"
          >
            {{ $t(`providers.registration.apis.${protocol}`) }}
          </option>
        </select>
      </label>
      <p class="safe-warning">{{ $t("routeReview.local.warning") }}</p>
      <label>
        <input v-model="confirmed" type="checkbox" required :disabled="busy" />
        {{ $t("routeReview.local.consent") }}
      </label>
    </form>
    <template #actions>
      <button
        class="button button--secondary"
        type="button"
        :disabled="busy"
        @click="emit('close')"
      >
        {{ $t("common.cancel") }}
      </button>
      <button
        class="button button--primary"
        :form="formId"
        type="submit"
        :disabled="busy || !confirmed || !baseUrl || !api"
      >
        {{ $t("routeReview.local.review") }}
      </button>
    </template>
  </ModalDialog>
</template>

<style scoped>
.local-provider {
  display: grid;
  gap: 16px;
  min-width: 0;
}
.local-provider p {
  margin: 0;
}
.safe-warning {
  padding: 10px;
  border: 1px solid var(--warning);
  border-radius: 6px;
  color: var(--warning);
}
.local-provider small {
  overflow-wrap: anywhere;
}
</style>
