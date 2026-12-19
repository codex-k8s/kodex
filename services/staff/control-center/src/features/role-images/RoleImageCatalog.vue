<script setup lang="ts">
import "@/shared/ui/settings-table.css";
import { Box, ChevronRight, Plus, Search } from "@lucide/vue";
import { computed, onBeforeUnmount, onMounted, ref, useId, watch } from "vue";
import { useI18n } from "vue-i18n";

import { useRoleImagesStore } from "@/features/role-images/store";
import { usePlatformStore } from "@/features/platform/store";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { useServerMessage } from "@/shared/ui/server-message";
import { useCursorInfiniteScroll } from "@/shared/ui/async-entity-picker";
import MeasuredListPage from "@/shared/ui/MeasuredListPage.vue";
import {
  measuredListPages,
  useAdaptiveCursorPageSize,
} from "@/shared/ui/cursor-list";
import EntityIcon from "@/shared/ui/EntityIcon.vue";
import RoleImageLineage from "./RoleImageLineage.vue";
import {
  roleImageScopeKey,
  roleImageCatalogPath,
  type RoleImageResourceScope,
} from "./resource-scope";

const props = defineProps<{
  projectRef?: string;
  organizationScope?: Extract<RoleImageResourceScope, object>;
}>();
const resourceScope = computed<RoleImageResourceScope>(() => {
  if (props.organizationScope) return props.organizationScope;
  if (!props.projectRef)
    throw new Error("Role image catalog project scope is unavailable");
  return props.projectRef;
});
const scopeKey = computed(() => roleImageScopeKey(resourceScope.value));
const catalogPath = computed(() => roleImageCatalogPath(resourceScope.value));
const { t } = useI18n();
const localizeServerMessage = useServerMessage();
const fieldId = useId();
const store = useRoleImagesStore();
const platform = usePlatformStore();
const query = ref("");
const state = ref<"ALL" | "ACTIVE" | "ARCHIVED">("ALL");
const items = computed(() => store.catalog(resourceScope.value));
const rowGroups = computed(() => measuredListPages(items.value));
const catalogSnapshot = computed(() =>
  props.organizationScope
    ? platform.organizationRoleImagePage
    : platform.realtimeSnapshot("ROLE_IMAGE_RECIPE", props.projectRef),
);
const loading = computed(() => !catalogSnapshot.value || store.loadingCatalog);
const settled = computed(
  () => !loading.value && !store.loadingMore && !store.problem,
);
const showEmpty = computed(
  () =>
    settled.value &&
    !items.value.length &&
    !store.projectNextPageToken[scopeKey.value],
);
const scrollRoot = ref<HTMLElement>();
const sentinel = ref<HTMLElement>();
const pageSize = useAdaptiveCursorPageSize({
  container: scrollRoot,
  itemSelector: ".role-image-catalog__row",
  itemCount: () => items.value.length,
  estimatedItemHeight: 72,
  estimatedColumns: 1,
});
const canLoadMore = computed(
  () => settled.value && Boolean(store.projectNextPageToken[scopeKey.value]),
);
useCursorInfiniteScroll({
  cursor: () => store.projectNextPageToken[scopeKey.value],
  contextKey: scopeKey,
  sentinel,
  enabled: canLoadMore,
  loadMore: () =>
    store.loadCatalog(resourceScope.value, false, undefined, pageSize.value),
});
function applyRealtimeCatalog(): boolean {
  const snapshot = catalogSnapshot.value;
  if (!snapshot) {
    store.applyCatalogSnapshot(resourceScope.value, []);
    if (props.organizationScope) store.createAllowed[scopeKey.value] = false;
    return true;
  }
  if (query.value.trim() || state.value !== "ALL") return false;
  store.applyCatalogSnapshot(
    resourceScope.value,
    props.organizationScope
      ? Object.values(platform.organizationRoleImageRecipes)
      : Object.values(platform.roleImageRecipes).filter(
          (recipe) => recipe.projectRef === props.projectRef,
        ),
    snapshot.nextPageToken,
    snapshot.total,
  );
  return true;
}
function loadFiltered() {
  if (applyRealtimeCatalog()) return Promise.resolve();
  return store.loadCatalog(
    resourceScope.value,
    true,
    {
      ...(query.value.trim() ? { query: query.value.trim() } : {}),
      ...(state.value === "ALL" ? {} : { state: state.value }),
    },
    pageSize.value,
  );
}

const realtimeVersion = computed(() => {
  const snapshot = catalogSnapshot.value;
  return JSON.stringify([
    snapshot?.nextPageToken,
    snapshot?.total,
    props.organizationScope
      ? platform.organizationRoleImageRealtimeRevision
      : platform.roleImageRealtimeRevision,
    (props.organizationScope
      ? Object.values(platform.organizationRoleImageRecipes)
      : Object.values(platform.roleImageRecipes).filter(
          (recipe) => recipe.projectRef === props.projectRef,
        )
    ).map((recipe) => [recipe.ref, recipe.version]),
  ]);
});

const supportingCatalogVersion = computed(() =>
  JSON.stringify([
    props.projectRef,
    Object.values(platform.agents)
      .filter((agent) => agent.projectRef === props.projectRef)
      .map((agent) => [
        agent.ref,
        agent.version,
        agent.roleDefinitionRef,
        agent.roleDefinitionName,
      ]),
    Object.values(platform.roleEnvironments).map((environment) => [
      environment.key,
      environment.nameMessageKey,
      environment.available,
    ]),
  ]),
);

function applyRealtimeSupportingCatalogs(): void {
  store.applySupportingCatalogSnapshot(
    Object.values(platform.agents).filter(
      (agent) => agent.projectRef === props.projectRef,
    ),
    Object.values(platform.roleEnvironments),
  );
}

async function load(): Promise<void> {
  await Promise.all([
    loadFiltered(),
    store.loadSupportingCatalogs(
      resourceScope.value,
      props.organizationScope
        ? undefined
        : {
            agents: Object.values(platform.agents).filter(
              (agent) => agent.projectRef === props.projectRef,
            ),
            environments: Object.values(platform.roleEnvironments),
          },
    ),
  ]);
}

watch(scopeKey, () => void load());
watch([query, state], () => void loadFiltered());
watch(realtimeVersion, applyRealtimeCatalog);
watch(
  supportingCatalogVersion,
  () => {
    if (!props.organizationScope) applyRealtimeSupportingCatalogs();
  },
  {
    immediate: true,
  },
);
onMounted(() => void load());
onBeforeUnmount(() => store.dispose());
</script>

<template>
  <section class="role-image-catalog">
    <header class="role-image-catalog__toolbar">
      <label class="catalog-search" :for="`${fieldId}-search`">
        <Search :size="16" aria-hidden="true" />
        <span class="sr-only">{{ t("roleImages.search") }}</span>
        <input
          :id="`${fieldId}-search`"
          v-model="query"
          :name="`${fieldId}-search`"
          type="search"
          maxlength="128"
          :placeholder="t('roleImages.search')"
        />
      </label>
      <label class="catalog-filter" :for="`${fieldId}-state`">
        <span>{{ t("common.status") }}</span>
        <select
          :id="`${fieldId}-state`"
          v-model="state"
          :name="`${fieldId}-state`"
        >
          <option value="ALL">{{ t("common.all") }}</option>
          <option value="ACTIVE">{{ t("common.active") }}</option>
          <option value="ARCHIVED">{{ t("roleImages.archived") }}</option>
        </select>
      </label>
      <span
        v-if="store.projectTotal[scopeKey] !== undefined"
        class="catalog-count"
      >
        {{ t("roleImages.total", { count: store.projectTotal[scopeKey] }) }}
      </span>
      <RouterLink
        v-if="store.createAllowed[scopeKey]"
        class="button button--primary"
        :to="`${catalogPath}/new`"
      >
        <Plus :size="16" aria-hidden="true" />
        {{ t("roleImages.new") }}
      </RouterLink>
    </header>

    <ProblemNotice
      v-if="store.problem"
      :problem="store.problem"
      @retry="load"
    />

    <div
      ref="scrollRoot"
      class="role-image-catalog__scroll"
      :aria-busy="loading || store.loadingMore"
    >
      <div
        v-if="loading && !items.length && !store.problem"
        class="catalog-state"
        role="status"
      >
        {{ t("common.loading") }}
      </div>
      <div v-else-if="showEmpty" class="catalog-state">
        <Box :size="32" aria-hidden="true" />
        <strong>{{ t("roleImages.empty") }}</strong>
        <p>{{ t("roleImages.emptyHelp") }}</p>
      </div>
      <div
        v-else-if="items.length"
        class="role-image-catalog__table-wrap"
        data-settings-list="facts"
      >
        <table class="role-image-catalog__table">
          <thead>
            <tr>
              <th scope="col">{{ t("catalog.table.name") }}</th>
              <th scope="col">{{ t("roleImages.buildBase") }}</th>
              <th scope="col">{{ t("common.status") }}</th>
              <th scope="col">{{ t("roleImages.promotion") }}</th>
              <th scope="col">{{ t("roleImages.generation") }}</th>
              <th scope="col">{{ t("roleImages.updatedAt") }}</th>
              <th scope="col" class="role-image-catalog__open">
                {{ t("common.open") }}
              </th>
            </tr>
          </thead>
          <MeasuredListPage
            v-for="group in rowGroups"
            :key="group.offset"
            :enabled="group.enabled"
            :columns="7"
          >
            <tr
              v-for="(recipe, rowIndex) in group.items"
              :aria-rowindex="group.offset + rowIndex + 2"
              :key="recipe.ref"
              class="role-image-catalog__row"
            >
              <td>
                <div class="role-image-catalog__identity">
                  <EntityIcon kind="ROLE_IMAGE" />
                  <div>
                    <RouterLink
                      :to="`${catalogPath}/${encodeURIComponent(recipe.ref)}`"
                      :title="localizeServerMessage(recipe.name)"
                      >{{ localizeServerMessage(recipe.name) }}</RouterLink
                    >
                    <small>{{
                      organizationScope
                        ? t("assistant.settings.systemScope")
                        : recipe.roleDefinitionRef
                          ? (store.roleDefinitionByRef.get(
                              recipe.roleDefinitionRef,
                            )?.label ?? t("roleImages.unknownRole"))
                          : t("roleImages.reusableImage")
                    }}</small>
                  </div>
                </div>
              </td>
              <td :data-label="t('roleImages.buildBase')">
                <span>{{
                  store.environmentByKey.get(recipe.environment.environmentKey)
                    ? t(
                        store.environmentByKey.get(
                          recipe.environment.environmentKey,
                        )!.nameMessageKey,
                      )
                    : recipe.environment.environmentKey
                }}</span>
                <RoleImageLineage
                  :lineage="recipe.managedLineage"
                  collapsible
                />
              </td>
              <td :data-label="t('common.status')">
                <StatusBadge :state="recipe.state" />
              </td>
              <td :data-label="t('roleImages.promotion')">
                <StatusBadge
                  :state="recipe.promotedImageReady ? 'PROMOTED' : 'PENDING'"
                  :label="
                    recipe.promotedImageReady
                      ? t('roleImages.promoted')
                      : t('roleImages.notPromoted')
                  "
                />
              </td>
              <td :data-label="t('roleImages.generation')">
                {{ recipe.generation }}
              </td>
              <td :data-label="t('roleImages.updatedAt')">
                <time :datetime="recipe.updatedAt">{{
                  new Date(recipe.updatedAt).toLocaleString()
                }}</time>
              </td>
              <td class="role-image-catalog__open">
                <RouterLink
                  class="icon-button"
                  :to="`${catalogPath}/${encodeURIComponent(recipe.ref)}`"
                  :aria-label="t('common.open')"
                  :title="t('common.open')"
                  ><ChevronRight :size="18" aria-hidden="true"
                /></RouterLink>
              </td>
            </tr>
          </MeasuredListPage>
        </table>
      </div>
      <p v-if="store.loadingMore" class="catalog-loading" role="status">
        {{ t("common.loading") }}
      </p>
      <div
        v-if="store.projectNextPageToken[scopeKey]"
        ref="sentinel"
        class="cursor-sentinel"
      />
    </div>
  </section>
</template>

<style scoped>
.role-image-catalog {
  min-width: 0;
  container: role-images / inline-size;
}
.role-image-catalog__toolbar {
  display: flex;
  flex-wrap: wrap;
  min-height: 60px;
  align-items: end;
  gap: 12px;
  padding: 10px 14px;
  border-bottom: 1px solid var(--border);
}
.catalog-search {
  display: flex;
  width: min(520px, 100%);
  align-items: center;
  gap: 8px;
}
.catalog-search input {
  width: 100%;
  min-width: 0;
}
.catalog-filter {
  display: grid;
  min-width: 160px;
  gap: 4px;
}
.catalog-filter span {
  color: var(--text-secondary);
  font-size: 0.75rem;
}
.catalog-count {
  margin-left: auto;
  color: var(--text-secondary);
  white-space: nowrap;
}
.catalog-limit {
  padding: 8px 14px;
  margin: 0;
  border-bottom: 1px solid var(--border);
  color: var(--text-secondary);
  font-size: 0.78rem;
}
.role-image-catalog__scroll {
  min-width: 0;
  padding: 14px;
}
.role-image-catalog__table-wrap {
  overflow-x: auto;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
}
.role-image-catalog__table {
  width: 100%;
  min-width: 980px;
  table-layout: fixed;
  border-collapse: collapse;
}
.role-image-catalog__table th,
.role-image-catalog__table td {
  padding: 10px 12px;
  text-align: left;
  vertical-align: middle;
}
.role-image-catalog__table th {
  color: var(--muted);
  font-size: 0.72rem;
  font-weight: 600;
}
.role-image-catalog__table th:nth-child(1) {
  width: 28%;
}
.role-image-catalog__table th:nth-child(2) {
  width: 18%;
}
.role-image-catalog__table th:nth-child(3) {
  width: 12%;
}
.role-image-catalog__table th:nth-child(4) {
  width: 15%;
}
.role-image-catalog__table th:nth-child(5) {
  width: 8%;
}
.role-image-catalog__table th:nth-child(6) {
  width: 12%;
}
.role-image-catalog__table th:nth-child(7) {
  width: 7%;
}
.role-image-catalog__row {
  min-height: 72px;
  border-top: 1px solid var(--border);
}
.role-image-catalog__row:hover {
  background: var(--panel);
}
.role-image-catalog__identity {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: 10px;
}
.role-image-catalog__identity > div {
  min-width: 0;
}
.role-image-catalog__identity a,
.role-image-catalog__identity small {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.role-image-catalog__identity a {
  color: var(--text);
  font-weight: 600;
  text-decoration: none;
}
.role-image-catalog__identity a:hover {
  color: var(--accent-strong);
  text-decoration: underline;
}
.role-image-catalog__identity small,
.role-image-catalog__table time {
  color: var(--muted);
  font-size: 0.75rem;
}
.role-image-catalog__table td:nth-child(2) > span {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.role-image-catalog__table :deep(.role-image-lineage summary) {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.role-image-catalog__table :deep(.role-image-lineage summary span) {
  display: none;
}
.role-image-catalog__open {
  text-align: center !important;
}
.catalog-state {
  display: grid;
  min-height: 380px;
  place-items: center;
  align-content: center;
  gap: 8px;
  color: var(--text-secondary);
  text-align: center;
}
.catalog-state p {
  max-width: 420px;
  margin: 0;
}
.catalog-loading {
  margin: 16px auto 0;
}
@container settings-list (width < 1120px) {
  .role-image-catalog__row > td:first-child {
    grid-area: 1 / 1 / 2 / -1;
    align-self: center;
    margin-inline-end: 52px;
  }
  .role-image-catalog__open {
    grid-area: 1 / -2 / 2 / -1;
    justify-self: end;
    align-self: center;
  }
  .role-image-catalog__open .icon-button {
    width: 44px;
    height: 44px;
  }
  .role-image-catalog__identity a,
  .role-image-catalog__identity small,
  .role-image-catalog__table td:nth-child(2) > span,
  .role-image-catalog__table :deep(.role-image-lineage summary) {
    white-space: normal;
    overflow-wrap: anywhere;
  }
}
@container role-images (width < 820px) {
  .role-image-catalog__toolbar {
    align-items: stretch;
  }
  .catalog-search {
    flex: 1 1 100%;
  }
  .catalog-count {
    margin-left: 0;
  }
}
</style>
