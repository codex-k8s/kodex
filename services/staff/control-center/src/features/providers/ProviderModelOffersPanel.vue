<script setup lang="ts">
import ScrollLoader from "@/shared/ui/ScrollLoader.vue";
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import type {
  ModelCapability,
  ModelCapabilityPage,
  ModelDiscoveryModel,
  ModelDiscoveryPage,
  ProviderAccountVerification,
  ProviderModelCatalogStatus,
  ProviderModelOffer,
  ProviderModelOfferPage,
  ProviderModelOfferSpec,
} from "@/shared/api/generated/openapi/types.gen";
import {
  addProviderModelOffer,
  loadProviderModelOffers,
  reviseProviderModelOffer,
} from "./api";
import {
  accountCatalogCurrent,
  accountModelAvailable,
  loadModelCatalog,
  resolveAccountModel,
  type AccountModelSnapshot,
} from "./model-catalog";
import { loadModelDiscovery } from "./model-discovery-api";
import { defaultModelDiscoveryFilters } from "./model-discovery-filters";
import { importedOfferSpec, newOfferSpec } from "./model-offer";
import ModelOfferPricing from "./ModelOfferPricing.vue";
import ProviderModelOfferForm from "./ProviderModelOfferForm.vue";

const props = defineProps<{
  accountRef: string;
  definitionKey: string;
  initialModelId?: string;
  canVerifyAccount: boolean;
  modelProbeAvailable: boolean;
  verification?: ProviderAccountVerification;
}>();
const emit = defineEmits<{
  "verify-account": [];
  "probe-model": [modelId: string];
}>();
const probeAvailable = computed(
  () => props.canVerifyAccount && props.modelProbeAvailable,
);
const lifetime = new AbortController();
onBeforeUnmount(() => lifetime.abort());

const offerPage = ref<ProviderModelOfferPage>();
const observedPage = ref<ModelCapabilityPage>();
const offerProblem = ref<AppProblem>();
const observationProblem = ref<AppProblem>();
const exactModel = ref<{ id: string; snapshot: AccountModelSnapshot }>();
const checkingModel = ref("");
const exactProblem = ref<{ id: string; problem: AppProblem }>();
const probeTarget = ref("");
const catalogTime = ref(Date.now());
const editProblem = ref<AppProblem>();
const discoveryProblem = ref<AppProblem>();
const discoveryPage = ref<ModelDiscoveryPage>();
const loading = ref(false);
const observing = ref(false);
const discovering = ref(false);
const saving = ref(false);
const catalogSearch = ref(props.initialModelId ?? "");
const showImport = ref(false);
const changes = ref<{
  modelId: string;
  plan: string;
  spec: ProviderModelOfferSpec;
  offer?: ProviderModelOffer;
  catalogProviderId?: string;
  catalogDigest?: string;
}>();
const editorKey = ref(0);
const providerId = computed(() =>
  props.definitionKey.startsWith("opencode-")
    ? props.definitionKey.slice("opencode-".length)
    : "",
);
const items = computed(() =>
  [...(offerPage.value?.items ?? [])].sort(
    (a, b) =>
      Number(a.archived) - Number(b.archived) ||
      a.modelId.localeCompare(b.modelId) ||
      a.plan.localeCompare(b.plan),
  ),
);
let lastMutation: { identity: string; key: string } | undefined;
let appliedCatalogSearch = "";

async function load(): Promise<void> {
  loading.value = true;
  offerProblem.value = undefined;
  try {
    offerPage.value = await loadProviderModelOffers(
      props.accountRef,
      lifetime.signal,
    );
  } catch (error) {
    if (!lifetime.signal.aborted) offerProblem.value = asProblem(error);
  } finally {
    loading.value = false;
  }
}

async function observe(more = false): Promise<void> {
  if (
    observing.value ||
    checkingModel.value ||
    (more && !observedPage.value?.nextPageToken)
  )
    return;
  if (!more) {
    observedPage.value = undefined;
    exactModel.value = undefined;
    exactProblem.value = undefined;
  }
  observing.value = true;
  observationProblem.value = undefined;
  try {
    const previous = more ? observedPage.value : undefined;
    const page = await loadModelCatalog(
      props.definitionKey,
      props.accountRef,
      "",
      previous?.nextPageToken,
      lifetime.signal,
      previous,
    );
    if (lifetime.signal.aborted) return;
    const combined = previous ? [...previous.items, ...page.items] : page.items;
    if (
      (previous && previous.nextPageToken === page.nextPageToken) ||
      new Set(combined.map((item) => item.id)).size !== combined.length
    )
      throw new Error("Repeated model catalog page");
    observedPage.value = { ...page, items: combined };
  } catch (error) {
    if (
      ["forbidden", "unauthorized", "not-found"].includes(asProblem(error).kind)
    )
      observedPage.value = undefined;
    if (!lifetime.signal.aborted) observationProblem.value = asProblem(error);
  } finally {
    observing.value = false;
  }
}

onMounted(() => {
  void load();
  void observe();
});

watch(
  () => [
    observedPage.value?.catalogStatus?.expiresAt,
    exactModel.value?.snapshot.catalogStatus.expiresAt,
  ],
  (expiries, _previous, onCleanup) => {
    const deadlines = expiries.map((value) => Date.parse(value ?? ""));
    let timer: ReturnType<typeof setTimeout> | undefined;
    function updateCatalogTime(): void {
      const now = Date.now();
      catalogTime.value = now;
      const deadline = Math.min(...deadlines.filter((time) => time > now));
      if (Number.isFinite(deadline))
        timer = setTimeout(
          updateCatalogTime,
          Math.min(2_147_483_647, deadline - now),
        );
    }
    updateCatalogTime();
    onCleanup(() => clearTimeout(timer));
  },
);

function admissionLabel(
  status: ProviderModelCatalogStatus | undefined,
  model: ModelCapability | undefined,
  exact: boolean,
): string {
  if (!accountCatalogCurrent(status, catalogTime.value) || (!model && !exact))
    return "modelDiscovery.offer.admissionUnknown";
  return accountModelAvailable(model, props.accountRef)
    ? "modelDiscovery.offer.admissionAllowed"
    : "modelDiscovery.offer.admissionDenied";
}

function offerAdmissionLabel(modelId: string): string {
  if (exactProblem.value?.id === modelId)
    return "modelDiscovery.offer.admissionUnknown";
  if (exactModel.value?.id === modelId)
    return admissionLabel(
      exactModel.value.snapshot.catalogStatus,
      exactModel.value.snapshot.model,
      true,
    );
  const page = observedPage.value;
  return admissionLabel(
    page?.catalogStatus,
    page?.items.find((item) => item.id === modelId),
    !!page && !page.nextPageToken,
  );
}

async function checkModel(modelId: string): Promise<void> {
  if (checkingModel.value || observing.value) return;
  checkingModel.value = modelId;
  exactModel.value = undefined;
  exactProblem.value = undefined;
  try {
    const snapshot = await resolveAccountModel(
      props.definitionKey,
      props.accountRef,
      modelId,
      lifetime.signal,
    );
    if (!lifetime.signal.aborted) exactModel.value = { id: modelId, snapshot };
  } catch (error) {
    if (!lifetime.signal.aborted)
      exactProblem.value = { id: modelId, problem: asProblem(error) };
  } finally {
    checkingModel.value = "";
  }
}

let discoveryRequest: AbortController | undefined;
watch(showImport, (open) => {
  if (open) return;
  discoveryRequest?.abort();
  discoveryRequest = undefined;
  discovering.value = false;
});
async function findImportedOffers(more = false): Promise<void> {
  if (
    !providerId.value ||
    discovering.value ||
    (more && !discoveryPage.value?.nextPageToken)
  )
    return;
  const controller = new AbortController();
  discoveryRequest = controller;
  const signal = AbortSignal.any([controller.signal, lifetime.signal]);
  discovering.value = true;
  discoveryProblem.value = undefined;
  if (!more) {
    appliedCatalogSearch = catalogSearch.value;
    discoveryPage.value = undefined;
  }
  try {
    const previous = more ? discoveryPage.value : undefined;
    const page = await loadModelDiscovery(
      appliedCatalogSearch,
      previous?.nextPageToken ?? "",
      signal,
      {
        ...defaultModelDiscoveryFilters(),
        providerId: providerId.value,
      },
    );
    if (signal.aborted) return;
    const combined = previous ? [...previous.items, ...page.items] : page.items;
    if (
      (previous &&
        (previous.nextPageToken === page.nextPageToken ||
          previous.source.catalogSha256 !== page.source.catalogSha256)) ||
      combined.some((item) => item.providerId !== providerId.value) ||
      new Set(combined.map((item) => item.modelId)).size !== combined.length
    )
      throw new Error("Inconsistent discovery page");
    discoveryPage.value = { ...page, items: combined };
  } catch (error) {
    if (!signal.aborted) discoveryProblem.value = asProblem(error);
  } finally {
    if (discoveryRequest === controller) {
      discoveryRequest = undefined;
      discovering.value = false;
    }
  }
}

function showEditor(value: NonNullable<typeof changes.value>): void {
  changes.value = value;
  showImport.value = false;
  editProblem.value = undefined;
  editorKey.value++;
}

function edit(offer: ProviderModelOffer): void {
  showEditor({
    modelId: offer.modelId,
    plan: offer.plan,
    spec: offer.spec,
    offer,
  });
}

function importOffer(model: ModelDiscoveryModel): void {
  if (!discoveryPage.value || model.known !== "KNOWN") return;
  showEditor({
    modelId: model.modelId,
    plan:
      model.details?.pricingKind === "SUBSCRIPTION"
        ? "subscription"
        : "standard",
    spec: importedOfferSpec(model),
    catalogProviderId: model.providerId,
    catalogDigest: discoveryPage.value.source.catalogSha256,
  });
}

async function persist(
  value: { modelId: string; plan: string; spec: ProviderModelOfferSpec },
  current: typeof changes.value,
  archived = false,
): Promise<void> {
  if (!current || saving.value || !offerPage.value?.canEdit) return;
  saving.value = true;
  editProblem.value = undefined;
  const identity = JSON.stringify([
    props.accountRef,
    current.offer?.ref,
    current.offer?.version,
    value,
    archived,
    current.catalogDigest,
  ]);
  if (lastMutation?.identity !== identity)
    lastMutation = { identity, key: crypto.randomUUID() };
  try {
    const result = await (current.offer
      ? reviseProviderModelOffer(
          props.accountRef,
          current.offer,
          { spec: value.spec, archived },
          lastMutation.key,
          lifetime.signal,
        )
      : addProviderModelOffer(
          props.accountRef,
          {
            ...value,
            catalogProviderId: current.catalogProviderId,
            catalogDigest: current.catalogDigest,
          },
          lastMutation.key,
          lifetime.signal,
        ));
    if (lifetime.signal.aborted) return;
    offerPage.value = {
      ...offerPage.value,
      items: [
        ...offerPage.value.items.filter((item) => item.ref !== result.ref),
        result,
      ],
    };
    changes.value = undefined;
    lastMutation = undefined;
  } catch (error) {
    if (!lifetime.signal.aborted) editProblem.value = asProblem(error);
  } finally {
    saving.value = false;
  }
}

function archive(offer: ProviderModelOffer): void {
  const value = { modelId: offer.modelId, plan: offer.plan, spec: offer.spec };
  void persist(value, { ...value, offer }, !offer.archived);
}
</script>

<template>
  <section class="provider-model-offers">
    <p>{{ $t("modelDiscovery.offer.hint") }}</p>
    <p v-if="canVerifyAccount && !probeAvailable">
      {{ $t("providerLifecycle.modelProbeProfileRequired") }}
    </p>
    <div v-if="verification" class="provider-model-offers__verification">
      <strong>{{ $t("providerLifecycle.verification") }}</strong>
      <p>{{ $t(`providerLifecycle.reasons.${verification.safeReason}`) }}</p>
      <p v-if="verification.modelId">
        {{
          $t("providerLifecycle.modelProbeScope", {
            model: verification.modelId,
          })
        }}
      </p>
      <p v-else>{{ $t("providerLifecycle.verificationScope") }}</p>
    </div>
    <details>
      <summary>{{ $t("modelDiscovery.account") }}</summary>
      <p v-if="observing" role="status">{{ $t("common.loading") }}</p>
      <ProblemNotice v-if="observationProblem" :problem="observationProblem" />
      <template v-if="observedPage">
        <p v-if="observedPage.catalogStatus?.state">
          {{
            $t(
              `providers.catalog${observedPage.catalogStatus.state.charAt(0)}${observedPage.catalogStatus.state.slice(1).toLowerCase()}`,
            )
          }}
          <span v-if="observedPage.catalogStatus.source === 'MODEL_PROBE'">
            · {{ $t("providerLifecycle.catalogFromProbe") }}
          </span>
          <span v-else-if="observedPage.catalogStatus.source === 'COMBINED'">
            · {{ $t("providerLifecycle.catalogFromListingAndProbes") }}
          </span>
          <time
            v-if="observedPage.catalogStatus.observedAt"
            :datetime="observedPage.catalogStatus.observedAt"
            >{{ observedPage.catalogStatus.observedAt }}</time
          >
        </p>
        <ul>
          <li v-for="model in observedPage.items" :key="model.id">
            <code>{{ model.id }}</code> ·
            {{ $t(admissionLabel(observedPage.catalogStatus, model, true)) }}
          </li>
        </ul>
        <ScrollLoader
          :cursor="observedPage.nextPageToken"
          :context-key="accountRef"
          :busy="observing || !!checkingModel"
          :failed="!!observationProblem"
          @load="observe(true)"
        />
      </template>
      <button
        type="button"
        class="button"
        :disabled="observing || !!checkingModel"
        @click="observe()"
      >
        {{ $t("modelDiscovery.offer.refreshAdmission") }}
      </button>
    </details>

    <p v-if="loading" role="status">{{ $t("common.loading") }}</p>
    <ProblemNotice v-if="offerProblem" :problem="offerProblem" />
    <ProblemNotice v-if="editProblem" :problem="editProblem" />
    <div
      v-if="offerPage?.canEdit && !changes"
      class="provider-model-offers__actions"
    >
      <button
        type="button"
        class="button"
        @click="
          showEditor({ modelId: '', plan: 'standard', spec: newOfferSpec() })
        "
      >
        {{ $t("modelDiscovery.offer.editable") }}
      </button>
      <button
        v-if="providerId"
        type="button"
        class="button"
        @click="
          showImport = !showImport;
          showImport && !discoveryPage && findImportedOffers();
        "
      >
        {{ $t("modelDiscovery.offer.import") }}
      </button>
    </div>
    <template v-if="showImport">
      <form
        class="provider-model-offers__actions"
        @submit.prevent="findImportedOffers()"
      >
        <label>
          {{ $t("modelDiscovery.search") }}
          <input v-model="catalogSearch" type="search" maxlength="200" />
        </label>
        <button class="button" type="submit" :disabled="discovering">
          {{ $t("modelDiscovery.find") }}
        </button>
      </form>
      <ProblemNotice v-if="discoveryProblem" :problem="discoveryProblem" />
      <p v-if="discovering" role="status">{{ $t("common.loading") }}</p>
      <p v-if="discoveryPage?.items.length === 0">
        {{ $t("modelDiscovery.offer.importEmpty") }}
      </p>
      <ul v-if="discoveryPage" class="provider-model-offers__sources">
        <li v-for="model in discoveryPage.items" :key="model.modelId">
          <button
            type="button"
            class="button"
            :disabled="model.known !== 'KNOWN'"
            @click="importOffer(model)"
          >
            {{ model.name }}
          </button>
          <code>{{ model.modelId }}</code>
        </li>
      </ul>
      <ScrollLoader
        :cursor="discoveryPage?.nextPageToken"
        :context-key="providerId"
        :busy="discovering"
        :failed="!!discoveryProblem"
        @load="findImportedOffers(true)"
      />
    </template>

    <ProviderModelOfferForm
      v-if="changes"
      :key="editorKey"
      :model-id="changes.modelId"
      :plan="changes.plan"
      :initial="changes.spec"
      :updating="!!changes.offer"
      :busy="saving"
      @save="persist($event, changes, changes.offer?.archived)"
      @cancel="changes = undefined"
    />

    <p v-if="offerPage && !items.length && !changes">
      {{ $t("modelDiscovery.offer.empty") }}
    </p>
    <ul class="provider-model-offers__list">
      <li v-for="offer in items" :key="offer.ref">
        <details :open="offer.modelId === initialModelId || undefined">
          <summary>
            {{ offer.spec.title }} · <code>{{ offer.modelId }}</code> ·
            {{ offer.plan }}
          </summary>
          <p role="status">
            {{
              $t(
                checkingModel === offer.modelId
                  ? "common.loading"
                  : offerAdmissionLabel(offer.modelId),
              )
            }}
          </p>
          <ProblemNotice
            v-if="exactProblem?.id === offer.modelId"
            :problem="exactProblem.problem"
          />
          <div class="provider-model-offers__actions">
            <button
              type="button"
              class="button"
              :disabled="observing || !!checkingModel"
              @click="checkModel(offer.modelId)"
            >
              {{ $t("modelDiscovery.offer.checkAdmission") }}
            </button>
            <button
              v-if="canVerifyAccount"
              type="button"
              class="button"
              :disabled="!!changes"
              @click="emit('verify-account')"
            >
              {{ $t("providers.checkAuthorization") }}
            </button>
            <button
              v-if="probeAvailable && !offer.archived && !probeTarget"
              type="button"
              class="button"
              :disabled="!!changes || verification?.state === 'PENDING'"
              @click="probeTarget = offer.ref"
            >
              {{ $t("providerLifecycle.modelProbe") }}
            </button>
          </div>
          <div v-if="probeTarget === offer.ref">
            <p>
              {{
                $t("providerLifecycle.modelProbeConfirmation", {
                  model: offer.modelId,
                })
              }}
            </p>
            <div class="provider-model-offers__actions">
              <button
                type="button"
                class="button"
                :disabled="verification?.state === 'PENDING'"
                @click="
                  probeTarget = '';
                  emit('probe-model', offer.modelId);
                "
              >
                {{ $t("providerLifecycle.modelProbeSubmit") }}
              </button>
              <button type="button" class="button" @click="probeTarget = ''">
                {{ $t("common.cancel") }}
              </button>
            </div>
          </div>
          <p>
            {{
              $t(
                offer.catalogDigest
                  ? "modelDiscovery.offer.imported"
                  : "modelDiscovery.offer.manual",
              )
            }}
            ·
            {{ $t("modelDiscovery.offer.history", { version: offer.version }) }}
            ·
            <time :datetime="offer.createdAt">{{ offer.createdAt }}</time>
            <span v-if="offer.archived">
              · {{ $t("modelDiscovery.offer.archived") }}</span
            >
          </p>
          <ModelOfferPricing
            :pricing-kind="offer.spec.pricingKind"
            :currency="offer.spec.currency"
            :tariffs="offer.spec.tariffs"
          />
          <div
            v-if="offerPage?.canEdit && !changes"
            class="provider-model-offers__actions"
          >
            <button
              type="button"
              class="button"
              :disabled="saving"
              @click="edit(offer)"
            >
              {{ $t("common.edit") }}
            </button>
            <button
              type="button"
              class="button"
              :disabled="saving"
              @click="archive(offer)"
            >
              {{
                $t(
                  offer.archived
                    ? "modelDiscovery.offer.restore"
                    : "modelDiscovery.offer.archive",
                )
              }}
            </button>
          </div>
        </details>
      </li>
    </ul>
  </section>
</template>

<style scoped>
.provider-model-offers {
  display: grid;
  gap: 0.8rem;
}
.provider-model-offers__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: end;
  gap: 0.5rem;
}
.provider-model-offers__verification p {
  margin-block: 0.25rem 0;
}
.provider-model-offers__actions label {
  display: grid;
  gap: 0.25rem;
}
.provider-model-offers__list,
.provider-model-offers__sources {
  list-style: none;
  padding: 0;
  margin: 0;
}
.provider-model-offers__list li + li,
.provider-model-offers__sources li + li {
  margin-block-start: 0.6rem;
}
.provider-model-offers__sources li {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.35rem;
}
.provider-model-offers code {
  overflow-wrap: anywhere;
}
</style>
