<script setup lang="ts">
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import { useDiscoverySelections } from "./model-discovery-picker";
import ScrollLoader from "@/shared/ui/ScrollLoader.vue";
import MeasuredListPage from "@/shared/ui/MeasuredListPage.vue";
import { measuredListPages } from "@/shared/ui/cursor-list";
import { computed, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import type { ModelDiscoveryModel } from "@/shared/api/generated/openapi/types.gen";
import { useModelDiscovery } from "./model-discovery";
import ModelOfferPricing from "./ModelOfferPricing.vue";

defineProps<{
  connectEnabled?: boolean;
  connectPending?: boolean;
  connectMissing?: boolean;
  prepareEnabled?: boolean;
}>();
const emit = defineEmits<{
  connect: [key: string];
  prepare: [model: ModelDiscoveryModel];
}>();
const { t } = useI18n();
const {
  ownerGeneration,
  query,
  filters,
  groups,
  items,
  source,
  total,
  nextPageToken,
  loading,
  failed,
  loaded,
  cancelSearch,
  search,
} = useModelDiscovery();

const expanded = ref(false);
const { fields, options, choose, clear, typeSearch } = useDiscoverySelections(
  filters,
  query,
  (kind) => t("modelDiscovery." + kind),
);
watch(
  [expanded, query, () => ({ ...filters })],
  ([open], [wasOpen], onCleanup) => {
    if (!open || !wasOpen) return;
    cancelSearch();
    loaded.value = false;
    const timer = setTimeout(() => void search(), 300);
    onCleanup(() => clearTimeout(timer));
  },
);

const sections = computed(() =>
  groups.value.map(({ id, label, items: rows }) => ({
    id,
    label,
    pages: measuredListPages(rows, items.value.length),
  })),
);
function opened(event: Event): void {
  expanded.value = (event.currentTarget as HTMLDetailsElement).open;
  if (!expanded.value) cancelSearch();
  else if (!loaded.value && !failed.value && !loading.value) void search();
}
</script>

<template>
  <details class="model-discovery" @toggle="opened">
    <summary>{{ t("modelDiscovery.title") }}</summary>
    <p>{{ t("modelDiscovery.notice") }}</p>
    <form class="model-discovery__search" @submit.prevent>
      <div :key="ownerGeneration" class="model-discovery__pickers">
        <div
          v-for="{ kind, load } in fields"
          :key="kind"
          class="model-discovery__picker"
        >
          <span>{{ t("modelDiscovery." + kind) }}</span>
          <AsyncEntityPicker
            :key="kind === 'model' ? filters.providerId : kind"
            :model-value="options[kind]?.ref"
            :selected="options[kind]"
            :load-page="load"
            :trigger-label="t('modelDiscovery.' + kind)"
            :placeholder="t('modelDiscovery.searchHint')"
            :search-placeholder="t('modelDiscovery.' + kind)"
            :search-text="kind === 'search' ? query : undefined"
            :max-search-length="200"
            :debounce-ms="300"
            @update:search-text="kind === 'search' && typeSearch($event)"
            @update:model-value="$event === null && clear(kind)"
            @select="choose(kind, $event)"
          />
        </div>
      </div>
      <fieldset class="model-discovery__filters">
        <label
          ><span>{{ t("modelDiscovery.family") }}</span
          ><input v-model="filters.family" maxlength="128"
        /></label>
        <label
          ><span>{{ t("modelDiscovery.minimumContext") }}</span
          ><input
            v-model.number="filters.minimumContextTokens"
            required
            type="number"
            min="0"
            max="1000000000000"
            step="1"
        /></label>
        <label
          ><span>{{ t("modelDiscovery.inputModality") }}</span
          ><input
            v-model="filters.inputModality"
            maxlength="128"
            placeholder="text, image, image/png"
        /></label>
        <label
          ><span>{{ t("modelDiscovery.outputModality") }}</span
          ><input
            v-model="filters.outputModality"
            maxlength="128"
            placeholder="text, image, audio"
        /></label>
        <label
          v-for="dimension in ['tools', 'reasoning'] as const"
          :key="dimension"
          ><span>{{ t(`modelDiscovery.${dimension}`) }}</span
          ><select v-model="filters[dimension]">
            <option value="">{{ t("modelDiscovery.any") }}</option>
            <option
              v-for="state in ['SUPPORTED', 'UNSUPPORTED', 'UNKNOWN']"
              :key="state"
              :value="state"
            >
              {{ t(`modelDiscovery.capabilityStates.${state}`) }}
            </option>
          </select></label
        >
        <label
          ><span>{{ t("modelDiscovery.cache") }}</span
          ><select v-model="filters.cache">
            <option value="">{{ t("modelDiscovery.any") }}</option>
            <option
              v-for="kind in [
                'NONE',
                'IMPLICIT',
                'EXPLICIT',
                'BOTH',
                'UNKNOWN',
              ]"
              :key="kind"
              :value="kind"
            >
              {{ t(`modelDiscovery.cacheKinds.${kind}`) }}
            </option>
          </select></label
        >
        <label
          ><span>{{ t("modelDiscovery.groupBy") }}</span
          ><select v-model="filters.groupBy">
            <option value="PROVIDER">
              {{ t("modelDiscovery.providerGroup") }}
            </option>
            <option value="FAMILY">
              {{ t("modelDiscovery.familyGroup") }}
            </option>
          </select></label
        >
      </fieldset>
    </form>
    <p v-if="failed" role="alert">
      {{ t("modelDiscovery.failed") }}
      <button
        v-if="!nextPageToken"
        type="button"
        class="button"
        @click="search()"
      >
        {{ t("common.retry") }}
      </button>
    </p>
    <p v-if="connectMissing" role="status">
      {{ t("modelDiscovery.connectionUnavailable") }}
    </p>
    <p v-if="loading" role="status">{{ t("modelDiscovery.loading") }}</p>
    <p v-if="loaded && !items.length && !loading">
      {{ t("modelDiscovery.empty") }}
    </p>
    <template v-if="source">
      <p>{{ t("modelDiscovery.total", { count: total }) }}</p>
      <details class="model-discovery__source">
        <summary>{{ t("modelDiscovery.source") }}</summary>
        <p>models.dev · MIT · {{ source.upstreamSchema }}</p>
        <code>{{ source.sourceRevision }}</code>
        <code>{{ source.catalogSha256 }}</code>
        <p>
          {{ t("modelDiscovery.retrievedAt") }}:
          <time :datetime="source.retrievedAt">{{ source.retrievedAt }}</time>
        </p>
        <p>{{ t("modelDiscovery.projectionOnly") }}</p>
      </details>
    </template>
    <section
      v-for="group in sections"
      :key="group.id"
      class="model-discovery__group"
    >
      <h3>
        {{
          group.label === "UNKNOWN" ? t("modelDiscovery.unknown") : group.label
        }}
      </h3>
      <MeasuredListPage
        v-for="page in group.pages"
        :key="page.offset"
        :enabled="page.enabled"
        :list-size="page.items.length"
        class="model-discovery__models"
      >
        <li
          v-for="model in page.items"
          :key="`${model.providerId}/${model.modelId}`"
        >
          <h4>{{ model.name }}</h4>
          <p>
            {{ model.providerName }} · <code>{{ model.providerId }}</code> /
            <code>{{ model.modelId }}</code>
          </p>
          <p>
            {{ t("modelDiscovery.context") }}:
            {{
              model.contextKnown
                ? model.contextTokens
                : t("modelDiscovery.unknown")
            }}
            /
            {{
              model.outputKnown
                ? model.outputTokens
                : t("modelDiscovery.unknown")
            }}
          </p>
          <p>
            {{ t("modelDiscovery.family") }}:
            {{
              model.family === "UNKNOWN"
                ? t("modelDiscovery.unknown")
                : model.family
            }}
          </p>
          <p>
            {{ t("modelDiscovery.tools") }}:
            {{ t(`modelDiscovery.capabilityStates.${model.tools}`) }} ·
            {{ t("modelDiscovery.reasoning") }}:
            {{ t(`modelDiscovery.capabilityStates.${model.reasoning}`) }}
          </p>
          <p>
            {{ t("modelDiscovery.cache") }}:
            {{ t(`modelDiscovery.cacheKinds.${model.cache}`) }}
          </p>
          <p>
            {{ t("modelDiscovery.modalities") }}:
            {{
              model.inputModalities.join(", ") || t("modelDiscovery.unknown")
            }}
            /
            {{
              model.outputModalities.join(", ") || t("modelDiscovery.unknown")
            }}
          </p>
          <p>
            {{
              t(
                model.routeConfigured
                  ? "modelDiscovery.route"
                  : "modelDiscovery.noRoute",
              )
            }}
          </p>
          <button
            v-if="connectEnabled && model.configuredDefinitionKey"
            class="button"
            type="button"
            :disabled="connectPending"
            @click="emit('connect', model.configuredDefinitionKey)"
          >
            {{
              t("modelDiscovery.connect", {
                profile: model.configuredDefinitionKey,
              })
            }}
          </button>
          <button
            v-if="
              prepareEnabled &&
              !model.routeConfigured &&
              model.type === 'chat' &&
              model.adapter === 'BUNDLED' &&
              model.known !== 'REMOVED'
            "
            class="button button--secondary"
            type="button"
            :aria-label="
              t('modelDiscovery.prepareProviderFor', {
                provider: model.providerName,
                model: model.name,
              })
            "
            @click="emit('prepare', model)"
          >
            {{ t("modelDiscovery.prepareProvider") }}
          </button>
          <dl>
            <template
              v-for="dimension in [
                'known',
                'adapter',
                'account',
                'allowed',
                'tested',
              ] as const"
              :key="dimension"
            >
              <dt>{{ t(`modelDiscovery.${dimension}`) }}</dt>
              <dd>{{ t(`modelDiscovery.statuses.${model[dimension]}`) }}</dd>
            </template>
          </dl>
          <details v-if="model.details" class="model-discovery__source">
            <summary>{{ t("modelDiscovery.details") }}</summary>
            <dl>
              <dt>{{ t("modelDiscovery.canonicalId") }}</dt>
              <dd>
                <code>{{
                  model.details.canonicalId || t("modelDiscovery.unknown")
                }}</code>
              </dd>
              <dt>{{ t("modelDiscovery.updated") }}</dt>
              <dd>
                {{ model.details.lastUpdated || t("modelDiscovery.unknown") }}
              </dd>
              <dt>{{ t("modelDiscovery.protocol") }}</dt>
              <dd>
                <code>{{
                  model.details.recommendedApi || t("modelDiscovery.unknown")
                }}</code>
              </dd>
              <dt>{{ t("modelDiscovery.inputTokens") }}</dt>
              <dd>
                {{ model.details.inputTokens ?? t("modelDiscovery.unknown") }}
              </dd>
              <dt>{{ t("modelDiscovery.structuredOutput") }}</dt>
              <dd>
                {{
                  t(
                    `modelDiscovery.capabilityStates.${model.details.structuredOutput}`,
                  )
                }}
              </dd>
              <dt>{{ t("modelDiscovery.streamUsage") }}</dt>
              <dd>
                {{
                  t(
                    `modelDiscovery.capabilityStates.${model.details.streamUsage}`,
                  )
                }}
              </dd>
              <dt v-if="model.reasoningEfforts.length">
                {{ t("modelDiscovery.reasoning") }}
              </dt>
              <dd v-if="model.reasoningEfforts.length">
                {{ model.reasoningEfforts.join(", ") }}
              </dd>
              <dt>{{ t("modelDiscovery.reasoningBudget") }}</dt>
              <dd>
                {{ model.details.reasoningBudgetMin ?? "—" }} /
                {{ model.details.reasoningBudgetMax ?? "—" }}
              </dd>
              <dt>{{ t("modelDiscovery.generation") }}</dt>
              <dd>
                <ul>
                  <li
                    v-for="key in ['temperature', 'topP', 'topK'] as const"
                    :key="key"
                  >
                    <code>{{ key }}</code> ·
                    {{
                      t(`modelDiscovery.capabilityStates.${model.details[key]}`)
                    }}
                  </li>
                </ul>
              </dd>
            </dl>
            <ModelOfferPricing
              :pricing-kind="model.details.pricingKind"
              :currency="model.details.currency"
              :tariffs="model.details.tariffs"
            />
          </details>
        </li>
      </MeasuredListPage>
    </section>
    <ScrollLoader
      v-if="expanded"
      :cursor="nextPageToken"
      :busy="loading"
      :failed="failed"
      @load="search(true)"
    />
  </details>
</template>

<style scoped>
.model-discovery {
  min-width: 0;
  overflow-wrap: anywhere;
  container: model-catalog / inline-size;
  margin-block: 1rem;
  padding: 1rem;
  border: 1px solid var(--border-color, #d9dce4);
  border-radius: 0.75rem;
}
.model-discovery__search {
  display: flex;
  align-items: end;
  gap: 0.75rem;
  flex-wrap: wrap;
}
.model-discovery__pickers {
  display: grid;
  width: 100%;
  min-width: 0;
  grid-template-columns: repeat(auto-fit, minmax(min(16rem, 100%), 1fr));
  gap: 0.75rem;
}
.model-discovery__picker,
.model-discovery__search label {
  min-width: 0;
  display: grid;
  gap: 0.4rem;
}
.model-discovery__filters {
  display: grid;
  width: 100%;
  min-width: 0;
  margin: 0;
  grid-template-columns: repeat(auto-fit, minmax(min(12rem, 100%), 1fr));
  gap: 0.75rem;
  border: 0;
  padding: 0;
}
.model-discovery__models {
  list-style: none;
  padding: 0;
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 1rem;
}
.model-discovery__models > li {
  border-block-start: 1px solid var(--border-color, #d9dce4);
  padding-block-start: 1rem;
}
.model-discovery__models h4 {
  margin: 0 0 0.4rem;
  font-size: 1rem;
}
.model-discovery__models > li > p {
  margin: 0.45rem 0;
}
.model-discovery__models .button {
  max-width: 100%;
  white-space: normal;
  margin-block: 0.25rem 0.75rem;
}
.model-discovery__models summary {
  cursor: pointer;
  padding-block: 0.5rem;
}
dl {
  display: grid;
  grid-template-columns: minmax(8rem, 1fr) minmax(0, 2fr);
  gap: 0.4rem 1rem;
}
dd {
  margin: 0;
}
code {
  overflow-wrap: anywhere;
}
.model-discovery__source code {
  display: block;
}
@container model-catalog (width < 480px) {
  dl {
    grid-template-columns: minmax(0, 1fr);
    gap: 0.125rem;
  }
  dt {
    color: var(--muted);
  }
  dd {
    margin-bottom: 8px;
  }
  .model-discovery__search label {
    min-width: 0;
    width: 100%;
  }
  .model-discovery__search :is(input, select) {
    min-width: 0;
    max-width: 100%;
  }
}
</style>
