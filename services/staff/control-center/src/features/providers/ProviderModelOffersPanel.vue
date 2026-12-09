<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import type {
  ModelCapabilityPage,
  ModelDiscoveryModel,
  ModelDiscoveryPage,
  ProviderModelOffer,
  ProviderModelOfferPage,
  ProviderModelOfferSpec,
} from "@/shared/api/generated/openapi/types.gen";
import {
  addProviderModelOffer,
  loadProviderModelOffers,
  reviseProviderModelOffer,
} from "./api";
import { loadModelCatalog } from "./model-catalog";
import { loadModelDiscovery } from "./model-discovery-api";
import { defaultModelDiscoveryFilters } from "./model-discovery-filters";
import { importedOfferSpec, newOfferSpec } from "./model-offer";
import ModelOfferPricing from "./ModelOfferPricing.vue";
import ProviderModelOfferForm from "./ProviderModelOfferForm.vue";

const props = defineProps<{
  accountRef: string;
  definitionKey: string;
  initialModelId?: string;
}>();
const lifetime = new AbortController();
onBeforeUnmount(() => lifetime.abort());

const offerPage = ref<ProviderModelOfferPage>();
const observedPage = ref<ModelCapabilityPage>();
const offerProblem = ref<AppProblem>();
const observationProblem = ref<AppProblem>();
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
  if (observing.value) return;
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
    observedPage.value = previous
      ? { ...page, items: [...previous.items, ...page.items] }
      : page;
  } catch (error) {
    if (!lifetime.signal.aborted) observationProblem.value = asProblem(error);
  } finally {
    observing.value = false;
  }
}

onMounted(() => {
  void load();
  void observe();
});

async function findImportedOffers(more = false): Promise<void> {
  if (!providerId.value || discovering.value) return;
  discovering.value = true;
  discoveryProblem.value = undefined;
  if (!more) appliedCatalogSearch = catalogSearch.value;
  try {
    const previous = more ? discoveryPage.value : undefined;
    const page = await loadModelDiscovery(
      appliedCatalogSearch,
      previous?.nextPageToken ?? "",
      lifetime.signal,
      {
        ...defaultModelDiscoveryFilters(),
        providerId: providerId.value,
      },
    );
    discoveryPage.value = previous
      ? { ...page, items: [...previous.items, ...page.items] }
      : page;
  } catch (error) {
    if (!lifetime.signal.aborted) discoveryProblem.value = asProblem(error);
  } finally {
    discovering.value = false;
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
    if (lifetime.signal.aborted || !offerPage.value) return;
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
          <time
            v-if="observedPage.catalogStatus.observedAt"
            :datetime="observedPage.catalogStatus.observedAt"
            >{{ observedPage.catalogStatus.observedAt }}</time
          >
        </p>
        <ul>
          <li v-for="model in observedPage.items" :key="model.id">
            <code>{{ model.id }}</code> ·
            {{
              $t(
                model.available
                  ? "providerUsage.allowed"
                  : "providerUsage.denied",
              )
            }}
          </li>
        </ul>
        <button
          v-if="observedPage.nextPageToken"
          type="button"
          class="button"
          :disabled="observing"
          @click="observe(true)"
        >
          {{ $t("modelDiscovery.more") }}
        </button>
      </template>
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
      <button
        v-if="discoveryPage?.nextPageToken"
        type="button"
        class="button"
        :disabled="discovering"
        @click="findImportedOffers(true)"
      >
        {{ $t("modelDiscovery.more") }}
      </button>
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
          <p>
            {{
              $t(
                offer.catalogDigest
                  ? "modelDiscovery.offer.imported"
                  : "modelDiscovery.offer.manual",
              )
            }}
            ·
            {{
              $t("modelDiscovery.offer.history", { version: offer.version })
            }}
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
