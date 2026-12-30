<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import ModelExecutionPolicyNotice from "./ModelExecutionPolicyNotice.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import { providerBlockerMessage } from "./usage";
import { catalogDate, orderedReasoningEfforts } from "./catalog-presentation";
import type {
  AsyncEntityOption,
  AsyncEntityOptionPage,
} from "@/shared/ui/async-entity-picker";
import {
  accountCatalogCurrent,
  accountSnapshotAvailable,
  loadModelCatalog,
  resolveAccountModel,
  type ModelCatalogSnapshot,
  type AccountModelSnapshot,
  type ModelSelection,
} from "./model-catalog";

const props = defineProps<{
  modelValue: string;
  definitionKey: string;
  accountRefs: readonly string[];
  disabled?: boolean;
  returnTo?: string;
}>();
const emit = defineEmits<{
  "update:modelValue": [value: string];
  "availability-change": [available: boolean];
  "selection-change": [selection: ModelSelection | undefined];
}>();
const { t, locale } = useI18n();
const catalogLabels = computed(() => ({
  PENDING: t("providers.catalogPending"),
  READY: t("providers.catalogReady"),
  FAILED: t("providers.catalogFailed"),
  EXPIRED: t("providers.catalogExpired"),
  REMOTE_API: t("providers.catalogRemoteApi"),
  UNAVAILABLE: t("providers.catalogUnavailable"),
  UNVERIFIED_SOURCE: t("providers.catalogUnverified"),
  AUTHORIZATION_REJECTED: t("providers.catalogAuthorizationRejected"),
}));
const models = ref<AccountModelSnapshot[]>([]);
const catalogCaption = computed(() => {
  const dates = models.value
    .map((item) => item.catalogStatus.observedAt)
    .filter((value): value is string => Boolean(value))
    .sort();
  const date = catalogDate(dates[0], locale.value);
  return date ? t("providers.catalogAsOf", { date }) : "";
});
const checkedAt = ref(Date.now());
const refreshVersion = ref(0);
const renewal = ref(0);
function catalogState(snapshot: AccountModelSnapshot) {
  const status = snapshot.catalogStatus;
  return status.state === "READY" &&
    !accountCatalogCurrent(status, checkedAt.value)
    ? "EXPIRED"
    : status.state;
}
const resolving = ref(false);
const problem = ref<AppProblem>();
const accounts = computed(() => [...new Set(props.accountRefs)].sort());
const scopeKey = computed(() =>
  JSON.stringify([props.definitionKey, accounts.value, refreshVersion.value]),
);
const canRefresh = computed(() =>
  Boolean(props.modelValue && props.definitionKey && accounts.value.length),
);
function refreshModel(): void {
  if (canRefresh.value && !props.disabled && !resolving.value)
    refreshVersion.value++;
}
const available = computed(
  () =>
    accounts.value.length > 0 &&
    models.value.length === accounts.value.length &&
    models.value.every(
      (model, index) =>
        model.accountRef === accounts.value[index] &&
        model.providerDefinitionKey === props.definitionKey &&
        model.model?.id === props.modelValue &&
        accountSnapshotAvailable(model, checkedAt.value),
    ),
);
const selected = computed<AsyncEntityOption | undefined>(() =>
  props.modelValue
    ? {
        ref: props.modelValue,
        title: props.modelValue,
        description: resolving.value
          ? t("common.loading")
          : available.value
            ? orderedReasoningEfforts(
                models.value[0]?.model?.reasoningEfforts ?? [],
              ).join(" · ")
            : t("providers.modelUnavailable"),
        disabled: !available.value,
      }
    : undefined,
);
watch(
  [scopeKey, () => props.modelValue, renewal],
  async ([scope, id], previous, cleanup) => {
    // Новому выбору и явной проверке положено одно продление. Ответ продления
    // не запускает следующий запрос, даже если его срок совсем короткий.
    const mayRenew = scope !== previous[0] || id !== previous[1];
    const controller = new AbortController();
    let expiryTimer: ReturnType<typeof setTimeout> | undefined;
    cleanup(() => {
      controller.abort();
      clearTimeout(expiryTimer);
    });
    models.value = [];
    problem.value = undefined;
    emit("availability-change", false);
    emit("selection-change", undefined);
    if (!canRefresh.value) {
      resolving.value = false;
      return;
    }
    resolving.value = true;
    const key = props.definitionKey;
    const refs = accounts.value;
    try {
      const values = await Promise.all(
        refs.map((account) =>
          resolveAccountModel(key, account, id, controller.signal),
        ),
      );
      if (controller.signal.aborted) return;
      checkedAt.value = Date.now();
      models.value = values;
      emit("availability-change", available.value);
      emit(
        "selection-change",
        available.value
          ? { model: id, providerDefinitionKey: key, accounts: values }
          : undefined,
      );
      if (available.value) {
        const deadline = Math.min(
          ...values.map((value) =>
            Date.parse(value.catalogStatus.expiresAt ?? ""),
          ),
        );
        function expire(): void {
          if (controller.signal.aborted) return;
          const now = Date.now();
          if (deadline > now) {
            expiryTimer = setTimeout(
              expire,
              Math.min(2_147_483_647, deadline - now),
            );
            return;
          }
          if (mayRenew && !props.disabled) {
            renewal.value++;
            return;
          }
          checkedAt.value = now;
          emit("availability-change", false);
          emit("selection-change", undefined);
        }
        expire();
      }
    } catch (error) {
      if (!controller.signal.aborted) problem.value = asProblem(error);
    } finally {
      if (!controller.signal.aborted) resolving.value = false;
    }
  },
  { immediate: true, flush: "sync" },
);

let catalogSnapshot: ModelCatalogSnapshot | undefined;
let catalogScope = "";
async function loadPage(
  query: string,
  cursor: string | undefined,
  signal: AbortSignal,
  pageSize = 40,
): Promise<AsyncEntityOptionPage> {
  const scope = JSON.stringify([scopeKey.value, query.trim()]);
  if (cursor && catalogScope !== scope)
    throw new Error("Model catalog cursor scope mismatch");
  const page = await loadModelCatalog(
    props.definitionKey,
    accounts.value[0],
    query,
    cursor,
    signal,
    cursor ? catalogSnapshot : undefined,
    pageSize,
  );
  signal.throwIfAborted();
  if (scope !== JSON.stringify([scopeKey.value, query.trim()]))
    throw new Error("Model catalog scope changed");
  catalogSnapshot = page;
  catalogScope = scope;
  return {
    items: page.items.map((model) => {
      const blocker = model.readinessBlockers
        .map((code) => t(providerBlockerMessage(code)))
        .join(" · ");
      const disabled =
        !page.catalogStatus ||
        !accountSnapshotAvailable({
          accountRef: accounts.value[0] ?? "",
          providerDefinitionKey: props.definitionKey,
          model,
          catalogStatus: page.catalogStatus,
          catalogRevision: page.catalogRevision,
          catalogDigest: page.catalogDigest,
        });
      return {
        ref: model.id,
        title: model.id,
        description: orderedReasoningEfforts(model.reasoningEfforts).join(
          " · ",
        ),
        meta: blocker,
        disabled,
        disabledReason: disabled
          ? blocker || t("providers.modelUnavailable")
          : undefined,
      };
    }),
    nextPageToken: page.nextPageToken || undefined,
  };
}
function choose(value: string | null | readonly string[]): void {
  if (props.disabled || typeof value !== "string") return;
  if (value === props.modelValue) refreshModel();
  else emit("update:modelValue", value);
}
</script>
<template>
  <div class="provider-model-selector">
    <AsyncEntityPicker
      :key="scopeKey"
      :model-value="modelValue"
      :selected="selected"
      :load-page="loadPage"
      :placeholder="$t('agents.model')"
      :search-placeholder="$t('common.search')"
      :disabled="disabled || !definitionKey || !accountRefs.length"
      :clearable="false"
      @update:model-value="choose"
    />
    <ModelExecutionPolicyNotice
      :definition-key="definitionKey"
      :model="modelValue"
    />
    <RouterLink
      v-if="definitionKey"
      :to="{
        name: 'provider-accounts',
        query: {
          modelAccount: accounts.length === 1 ? accounts[0] : undefined,
          model: modelValue || undefined,
          returnTo,
        },
      }"
      >{{ $t("modelDiscovery.offer.openAccounts") }}</RouterLink
    >
    <ProblemNotice v-if="problem" :problem="problem" />
    <small v-if="catalogCaption">{{ catalogCaption }}</small>
    <small
      v-for="snapshot in models.filter(
        (item) => catalogState(item) !== 'READY',
      )"
      :key="snapshot.accountRef"
    >
      {{ catalogLabels[catalogState(snapshot)] }}
      <span
        v-if="
          snapshot.catalogStatus.failure &&
          snapshot.catalogStatus.failure !== 'NONE'
        "
      >
        · {{ catalogLabels[snapshot.catalogStatus.failure] }}</span
      >
    </small>
    <small v-if="!problem && modelValue && !resolving && !available">{{
      $t("providers.modelUnavailable")
    }}</small>
    <button
      v-if="canRefresh && !available && !disabled"
      type="button"
      class="button button--ghost"
      :disabled="resolving"
      @click="refreshModel"
    >
      {{
        resolving
          ? $t("common.loading")
          : $t("modelDiscovery.offer.refreshAdmission")
      }}
    </button>
  </div>
</template>
<style scoped>
.provider-model-selector {
  display: grid;
  min-width: 0;
  gap: 6px;
}
.provider-model-selector small {
  color: var(--muted);
  overflow-wrap: anywhere;
}
</style>
