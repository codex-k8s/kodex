<script setup lang="ts">
import { computed, onScopeDispose, ref, shallowRef, watch } from "vue";
import type { ModelCapabilityPage } from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import { accountAllows, type ProviderAccount } from "./model";
import {
  loadModelCatalog,
  accountModelAvailable,
  accountCatalogCurrent,
} from "./model-catalog";
import { modelIdPattern } from "./registration";

const props = defineProps<{
  account: ProviderAccount;
  canProbe: boolean;
  checking: boolean;
}>();
const emit = defineEmits<{ refresh: []; probe: [id: string] }>();
const modelId = ref("");
const validId = computed(() => modelIdPattern.test(modelId.value.trim()));
const pending = computed(
  () => props.checking || props.account.verification?.state === "PENDING",
);
const canRefresh = computed(() =>
  accountAllows(props.account, "REFRESH_AUTHORIZATION"),
);
const canSubmit = computed(
  () => props.canProbe && canRefresh.value && validId.value && !pending.value,
);
const catalog = shallowRef<ModelCapabilityPage>();
const loading = ref(false);
const problem = shallowRef<AppProblem>();
const current = ref(false);
const retryDelays = [1000, 2000, 4000, 8000, 15000];
const polling = ref(false);
let request: AbortController | undefined;
let expiry: ReturnType<typeof setTimeout> | undefined;
let retry: ReturnType<typeof setTimeout> | undefined;
function reset() {
  request?.abort();
  request = undefined;
  clearTimeout(expiry);
  clearTimeout(retry);
  polling.value = false;
  loading.value = false;
  problem.value = undefined;
  catalog.value = undefined;
  current.value = false;
}

async function load(more = false, attempt = 0) {
  if (loading.value || pending.value) return;
  const previous = more ? catalog.value : undefined;
  if (more && !previous?.nextPageToken) return;
  if (!more && !attempt) reset();
  const controller = new AbortController();
  request = controller;
  loading.value = true;
  problem.value = undefined;
  try {
    const page = await loadModelCatalog(
      props.account.definitionKey,
      props.account.ref,
      "",
      previous?.nextPageToken,
      controller.signal,
      previous,
    );
    if (controller.signal.aborted) return;
    const items = previous ? [...previous.items, ...page.items] : page.items;
    if (
      !page.catalogStatus ||
      (previous && previous.nextPageToken === page.nextPageToken) ||
      new Set(items.map((item) => item.id)).size !== items.length
    )
      throw new Error("Invalid local provider catalog");
    catalog.value = { ...page, items };
    current.value = accountCatalogCurrent(page.catalogStatus);
    // Каталог меняется независимо от версии аккаунта. Читаем первую страницу
    // без привязки к прежнему снимку и без повторной проверки ключа.
    const delay = retryDelays[attempt];
    if (page.catalogStatus.state === "PENDING" && delay !== undefined) {
      polling.value = true;
      retry = setTimeout(() => void load(false, attempt + 1), delay);
    } else polling.value = false;
    clearTimeout(expiry);
    if (current.value)
      expiry = setTimeout(
        () => {
          current.value = false;
        },
        Math.min(
          2147483647,
          Date.parse(page.catalogStatus.expiresAt ?? "") - Date.now(),
        ),
      );
  } catch (error) {
    if (controller.signal.aborted) return;
    polling.value = false;
    catalog.value = undefined;
    problem.value = asProblem(error);
  } finally {
    if (request === controller) loading.value = false;
  }
}
watch(
  [() => props.account.ref, () => props.account.version, pending],
  () => {
    reset();
    if (!pending.value) void load();
  },
  { immediate: true, flush: "sync" },
);
onScopeDispose(reset);
</script>
<template>
  <section class="local-models">
    <strong>{{ $t("routeReview.local.models") }}</strong>
    <p v-if="pending || (loading && !polling)" role="status">
      {{ $t("common.loading") }}
    </p>
    <ProblemNotice v-if="problem" :problem="problem" />
    <template v-if="catalog?.catalogStatus">
      <p v-if="catalog.catalogStatus.state === 'PENDING'" role="status">
        {{
          $t(
            polling
              ? "routeReview.local.polling"
              : "routeReview.local.stillPending",
          )
        }}
      </p>
      <p
        v-else-if="
          catalog.catalogStatus.failure &&
          catalog.catalogStatus.failure !== 'NONE'
        "
        role="alert"
      >
        {{ $t(`routeReview.local.failure.${catalog.catalogStatus.failure}`) }}
      </p>
      <p v-else-if="catalog.catalogStatus.state === 'FAILED'" role="alert">
        {{ $t("providers.catalogFailed") }}
      </p>
      <p v-else-if="!current" role="status">
        {{ $t("providers.catalogExpired") }}
      </p>
      <p v-else-if="!catalog.items.length" role="status">
        {{ $t("routeReview.local.empty") }}
      </p>
      <ul v-if="current && catalog.items.length">
        <li v-for="model in catalog.items" :key="model.id">
          <code>{{ model.id }}</code> ·
          {{
            $t(
              accountModelAvailable(model, account.ref)
                ? "modelDiscovery.offer.admissionAllowed"
                : "modelDiscovery.offer.admissionDenied",
            )
          }}
          <p v-if="model.contextWindowTokens || model.maximumOutputTokens">
            {{ $t("modelDiscovery.context") }} ·
            {{ model.contextWindowTokens || $t("modelDiscovery.unknown") }} /
            {{ model.maximumOutputTokens || $t("modelDiscovery.unknown") }}
          </p>
          <p
            v-if="
              model.inputModalities?.length || model.outputModalities?.length
            "
          >
            {{ $t("modelDiscovery.modalities") }} ·
            {{
              model.inputModalities?.join(", ") || $t("modelDiscovery.unknown")
            }}
            /
            {{
              model.outputModalities?.join(", ") || $t("modelDiscovery.unknown")
            }}
          </p>
        </li>
      </ul>
      <button
        v-if="current && catalog.nextPageToken"
        type="button"
        class="button"
        :disabled="loading"
        @click="load(true)"
      >
        {{ $t("routeReview.local.more") }}
      </button>
    </template>
    <button
      v-if="
        problem || (!polling && catalog?.catalogStatus?.state === 'PENDING')
      "
      class="button"
      type="button"
      :disabled="pending || loading"
      @click="load()"
    >
      {{ $t("routeReview.local.reload") }}
    </button>
    <button
      v-else-if="canRefresh && !polling"
      class="button"
      type="button"
      :disabled="pending || loading"
      @click="emit('refresh')"
    >
      {{ $t("routeReview.local.refresh") }}
    </button>
    <form
      v-if="canProbe && canRefresh"
      @submit.prevent="canSubmit && emit('probe', modelId.trim())"
    >
      <p>{{ $t("routeReview.local.manual") }}</p>
      <label class="field">
        <span>{{ $t("providers.registration.modelId") }}</span>
        <input
          v-model="modelId"
          autocomplete="off"
          spellcheck="false"
          maxlength="128"
          required
          :disabled="pending"
        />
      </label>
      <p v-if="modelId && !validId" role="alert">
        {{ $t("routeReview.local.invalidModel") }}
      </p>
      <p v-if="validId">
        {{
          $t("providerLifecycle.modelProbeConfirmation", {
            model: modelId.trim(),
          })
        }}
      </p>
      <button
        type="submit"
        class="button button--primary"
        :disabled="!canSubmit"
      >
        {{ $t("providerLifecycle.modelProbeSubmit") }}
      </button>
    </form>
  </section>
</template>
<style scoped>
.local-models,
.local-models form {
  display: grid;
  gap: 10px;
  min-width: 0;
  overflow-wrap: anywhere;
}
.local-models p,
.local-models ul {
  margin: 0;
}
.local-models .button {
  white-space: normal;
}
</style>
