<script setup lang="ts">
import { ChevronDown, X } from "@lucide/vue";
import { computed, onBeforeUnmount, ref, shallowRef, useId, watch } from "vue";
import type { ProviderAccountUsageContext } from "@/shared/api/generated/openapi/types.gen";
import { hasCurrentUsage, usageContextKey } from "./usage";
import { asProblem } from "@/shared/api/problem";
import ProviderUsageDetails from "./ProviderUsageDetails.vue";
import { useI18n } from "vue-i18n";
import { useRoute } from "vue-router";
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import type {
  AsyncEntityLoadRequest,
  AsyncEntityPickerItem,
  AsyncEntityPage,
} from "@/shared/ui/async-entity-picker";
import DismissiblePopover from "@/shared/ui/DismissiblePopover.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { loadProviderAccount, loadProviderAccounts } from "./api";
import {
  normalizeProviderAccountCandidates,
  type ProviderAccount,
  type ProviderAccountCandidate,
  type ProviderPolicyMode,
} from "./model";

interface AccountOption extends AsyncEntityPickerItem {
  account: ProviderAccount;
}
const props = defineProps<{
  modelValue: ProviderAccountCandidate[];
  definitionKey: string;
  policyMode: ProviderPolicyMode;
  usageContext: ProviderAccountUsageContext;
  disabled?: boolean;
}>();
const fieldPrefix = `provider-selector-${useId()}`;
type ProviderAccountEligibilityState = "CONNECTING" | "READY" | "UNAVAILABLE";
const emit = defineEmits<{
  "update:modelValue": [value: ProviderAccountCandidate[]];
  "eligibility-state-change": [state: ProviderAccountEligibilityState];
  "submission-allowed-change": [allowed: boolean];
}>();
const { t } = useI18n();
const route = useRoute();
const open = ref(false);
const resolved = ref<Record<string, ProviderAccount>>({});
const resolvingSelection = ref(false);
const choiceMessage = ref<string>();
let choiceRequest: AbortController | undefined;
const failedSelection = ref(new Set<string>());
const freshness = ref(Date.now());
const refreshRequest = ref({ background: false });
function refreshSelection(background = false): void {
  refreshRequest.value = { background };
}
const contextKey = computed(() => usageContextKey(props.usageContext));
function current(account: ProviderAccount): boolean {
  return hasCurrentUsage(account, props.usageContext, freshness.value);
}
const definitionKey = computed(() =>
  /^[a-z][a-z0-9-]{0,95}$/.test(props.definitionKey) &&
  props.usageContext.runtimeProfileRef
    ? props.definitionKey
    : undefined,
);
const selectedRefs = computed(() =>
  props.modelValue.map((item) => item.accountRef),
);
const selectedAccounts = computed(() =>
  props.modelValue.map((candidate) => ({
    candidate,
    account: resolved.value[candidate.accountRef],
  })),
);
const selectedLabel = computed(
  () =>
    selectedAccounts.value
      .map(({ account }) => account?.name)
      .filter(Boolean)
      .join(", ") || t("providers.selectorLabel"),
);
const selectionEligible = computed(
  () =>
    props.modelValue.length > 0 &&
    selectedAccounts.value.every(
      ({ account, candidate }) =>
        !failedSelection.value.has(candidate.accountRef) &&
        account !== undefined &&
        account.definitionKey === definitionKey.value &&
        current(account) &&
        account.usage?.eligibleForSelection === true,
    ),
);
const submissionAllowed = computed(
  () =>
    !resolvingSelection.value &&
    selectionEligible.value &&
    selectedAccounts.value.every(
      ({ account }) => account?.usage?.allowedToSubmit === true,
    ),
);
const eligibilityState = computed<ProviderAccountEligibilityState>(() => {
  if (selectionEligible.value) return "READY";
  return resolvingSelection.value ? "CONNECTING" : "UNAVAILABLE";
});
const labels = computed(() => ({
  label: t("providers.selectorLabel"),
  searchPlaceholder: t("providers.searchPlaceholder"),
  loading: t("common.loading"),
  loadingMore: t("common.loading"),
  empty: t("providers.noEligibleAccounts"),
  error: t("errors.default"),
  retry: t("common.retry"),
}));
async function loadAccounts(
  request: AsyncEntityLoadRequest,
): Promise<AsyncEntityPage<AccountOption>> {
  const key = definitionKey.value;
  const expectedContext = contextKey.value;
  if (!key) return { items: [], nextCursor: null };
  const page = await loadProviderAccounts(
    request.query,
    request.cursor,
    request.signal,
    key,
    props.usageContext,
    request.pageSize,
  );
  if (
    request.signal.aborted ||
    expectedContext !== contextKey.value ||
    key !== definitionKey.value
  )
    return { items: [], nextCursor: null };
  if (page.items.some((account) => !Object.is(account.definitionKey, key)))
    throw new Error("Provider account catalog scope mismatch");
  if (
    page.items.some((account) => !hasCurrentUsage(account, props.usageContext))
  )
    throw new Error("Provider account usage context is stale");
  for (const account of page.items) resolved.value[account.ref] = account;
  return {
    items: page.items.map((account) => ({
      id: account.ref,
      label: account.name,
      description: account.externalAccountMasked,
      disabled: account.usage?.eligibleForSelection !== true,
      account,
    })),
    nextCursor: page.nextPageToken || null,
  };
}
const optionsLoader = shallowRef(loadAccounts);
function reloadOptions(): void {
  optionsLoader.value = (request) => loadAccounts(request);
}

watch(
  [
    definitionKey,
    () => selectedRefs.value.join("|"),
    contextKey,
    refreshRequest,
  ],
  async ([key, selection, context, request], previous, cleanup) => {
    const refs = [...selectedRefs.value];
    const controller = new AbortController();
    cleanup(() => controller.abort());
    if (key !== previous[0] || context !== previous[2]) {
      resolved.value = {};
      failedSelection.value = new Set();
    }
    freshness.value = Date.now();
    const renewingCurrentSelection =
      request.background &&
      key === previous[0] &&
      selection === previous[1] &&
      context === previous[2] &&
      selectionEligible.value;
    if (!renewingCurrentSelection) emit("submission-allowed-change", false);
    if (!key || !refs.length) {
      resolvingSelection.value = false;
      return;
    }
    resolvingSelection.value = !renewingCurrentSelection;
    const results = await Promise.allSettled(
      refs.map(async (ref) => {
        const account = await loadProviderAccount(
          ref,
          controller.signal,
          props.usageContext,
        );
        if (
          account.ref !== ref ||
          !hasCurrentUsage(account, props.usageContext)
        )
          throw new Error("Provider account usage context is stale");
        return account;
      }),
    );
    if (controller.signal.aborted || context !== contextKey.value) return;
    const additions = { ...resolved.value };
    const failed = new Set<string>();
    for (const [index, result] of results.entries()) {
      if (
        result.status === "fulfilled" &&
        Object.is(result.value.definitionKey, key)
      ) {
        additions[result.value.ref] = result.value;
      } else {
        const ref = refs[index];
        if (!ref) continue;
        failed.add(ref);
        if (result.status === "rejected") {
          const problem = asProblem(result.reason);
          if (["unauthorized", "forbidden", "not-found"].includes(problem.kind))
            Reflect.deleteProperty(additions, ref);
        }
      }
    }
    resolved.value = additions;
    failedSelection.value = failed;
    freshness.value = Date.now();
    resolvingSelection.value = false;
  },
  { immediate: true },
);
watch(
  () => props.policyMode,
  (mode) => {
    if (props.disabled) return;
    const normalized = normalizeProviderAccountCandidates(
      props.modelValue,
      mode,
    );
    if (JSON.stringify(normalized) !== JSON.stringify(props.modelValue))
      emit("update:modelValue", normalized);
  },
);
watch(eligibilityState, (state) => emit("eligibility-state-change", state), {
  immediate: true,
});
watch(
  submissionAllowed,
  (allowed) => emit("submission-allowed-change", allowed),
  { immediate: true, flush: "sync" },
);
watch(selectedAccounts, (accounts, _previous, cleanup) => {
  const expiry = Math.min(
    ...accounts.map(({ account }) =>
      Date.parse(account?.usage?.expiresAt ?? ""),
    ),
  );
  if (!Number.isFinite(expiry)) return;
  const remaining = expiry - Date.now();
  if (remaining <= 0) {
    freshness.value = Date.now();
    return;
  }
  // Срок текущего подтверждения действует, даже если его продление задержалось.
  const expiryTimer = setTimeout(
    () => {
      freshness.value = Date.now();
    },
    Math.min(2_147_483_647, remaining),
  );
  const renewalTimer =
    remaining > 2_500
      ? setTimeout(
          () => refreshSelection(true),
          Math.min(2_147_483_647, remaining - 2_000),
        )
      : undefined;
  cleanup(() => {
    clearTimeout(expiryTimer);
    clearTimeout(renewalTimer);
  });
});
watch(
  () => [props.definitionKey, props.disabled, route.fullPath],
  () => {
    open.value = false;
  },
);
function setOpen(value: boolean): void {
  open.value = value && !props.disabled && !!definitionKey.value;
}
function cancelChoice(): void {
  choiceRequest?.abort();
  choiceRequest = undefined;
  choiceMessage.value = undefined;
}

watch(
  [
    open,
    contextKey,
    definitionKey,
    () => props.disabled,
    () => props.policyMode,
    () => JSON.stringify(props.modelValue),
    () => route.fullPath,
  ],
  cancelChoice,
  { flush: "sync" },
);
onBeforeUnmount(cancelChoice);

function accountDenial(account: ProviderAccount): string {
  const usage = account.usage;
  const reason =
    usage &&
    [
      usage.lifecycle,
      usage.credential,
      usage.actorEligibility,
      usage.modelCompatibility,
      usage.providerHealth,
    ].find((dimension) => dimension.state === "BLOCKED")?.reason;
  return reason
    ? `providerUsage.reasons.${reason}`
    : "providerUsage.selectionUnavailable";
}

async function choose(value: string | null | readonly string[]): Promise<void> {
  const key = definitionKey.value;
  if (props.disabled || !key) return;
  cancelChoice();
  const context = { ...props.usageContext };
  const refs = typeof value === "string" ? [value] : (value ?? []);
  const candidates = refs.map(
    (ref) =>
      props.modelValue.find((item) => item.accountRef === ref) ?? {
        accountRef: ref,
        weight: 1,
      },
  );
  const staleRefs: string[] = [];
  for (const { accountRef } of candidates) {
    const account = resolved.value[accountRef];
    if (
      !account ||
      account.definitionKey !== key ||
      usageContextKey(account.usage?.context) !== contextKey.value
    ) {
      choiceMessage.value = "providerUsage.refreshFailed";
      return;
    }
    if (
      !hasCurrentUsage(account, context) ||
      failedSelection.value.has(accountRef)
    )
      staleRefs.push(accountRef);
  }
  if (staleRefs.length) {
    const request = new AbortController();
    choiceRequest = request;
    choiceMessage.value = "providerUsage.refreshingSelection";
    try {
      const refreshed = await Promise.all(
        staleRefs.map(async (ref) => {
          const account = await loadProviderAccount(
            ref,
            request.signal,
            context,
          );
          if (
            account.ref !== ref ||
            account.definitionKey !== key ||
            !hasCurrentUsage(account, context)
          )
            throw new Error("Provider account usage context is stale");
          return account;
        }),
      );
      if (choiceRequest !== request) return;
      for (const account of refreshed) {
        resolved.value[account.ref] = account;
        failedSelection.value.delete(account.ref);
      }
      if (
        refreshed.some(
          (account) => account.usage?.eligibleForSelection !== true,
        )
      )
        reloadOptions();
    } catch (error) {
      if (choiceRequest !== request) return;
      request.abort();
      const problem = asProblem(error);
      const inaccessible =
        problem.kind === "forbidden" || problem.kind === "not-found";
      choiceMessage.value = inaccessible
        ? "providerUsage.selectionUnavailable"
        : "providerUsage.refreshFailed";
      if (inaccessible) reloadOptions();
      return;
    } finally {
      if (choiceRequest === request) choiceRequest = undefined;
    }
  }
  for (const { accountRef } of candidates) {
    const account = resolved.value[accountRef];
    if (
      !account ||
      !hasCurrentUsage(account, context) ||
      failedSelection.value.has(accountRef)
    ) {
      choiceMessage.value = "providerUsage.refreshFailed";
      return;
    }
    if (account.usage?.eligibleForSelection !== true) {
      choiceMessage.value = accountDenial(account);
      return;
    }
  }
  choiceMessage.value = undefined;
  freshness.value = Date.now();
  emit(
    "update:modelValue",
    normalizeProviderAccountCandidates(candidates, props.policyMode),
  );
  if (props.policyMode === "FIXED") open.value = false;
}

function remove(accountRef: string): void {
  if (!props.disabled)
    emit(
      "update:modelValue",
      props.modelValue.filter((item) => item.accountRef !== accountRef),
    );
}
function changeWeight(accountRef: string, event: Event): void {
  if (props.disabled || !(event.currentTarget instanceof HTMLInputElement))
    return;
  const weight = Number(event.currentTarget.value);
  if (!Number.isSafeInteger(weight) || weight < 1 || weight > 10000) return;
  emit(
    "update:modelValue",
    props.modelValue.map((item) =>
      item.accountRef === accountRef ? { ...item, weight } : item,
    ),
  );
}
</script>
<template>
  <div class="provider-selector">
    <DismissiblePopover
      :open="open"
      :ariaLabel="$t('providers.selectorLabel')"
      placement="bottom-start"
      width="lg"
      block
      contained
      @update:open="setOpen"
    >
      <template #trigger="{ toggle, attrs }">
        <button
          v-bind="attrs"
          class="provider-selector__trigger"
          type="button"
          :disabled="disabled || !definitionKey"
          @click="toggle"
        >
          <span :title="selectedLabel"
            ><strong>{{ selectedLabel }}</strong></span
          ><ChevronDown :size="17" aria-hidden="true" />
        </button>
      </template>
      <section class="provider-selector__popover">
        <p
          v-if="choiceMessage"
          class="provider-selector__observation"
          role="status"
        >
          {{ $t(choiceMessage) }}
        </p>
        <AsyncEntityPicker
          :key="contextKey"
          :load-items="optionsLoader"
          :labels="labels"
          :model-value="selectedRefs"
          :multiple="policyMode !== 'FIXED'"
          :disabled="disabled"
          @update:model-value="choose"
        >
          <template #option="{ item }">
            <span class="provider-selector__option-copy"
              ><strong>{{ item.label }}</strong
              ><small>{{
                item.description || $t("providers.externalAccountPending")
              }}</small
              ><small
                >{{ item.account.definitionKey }} ·
                {{
                  item.account.authorization
                    ? $t(
                        `providers.methods.${item.account.authorization.method}`,
                      )
                    : $t("common.noData")
                }}</small
              ><small v-if="item.account.safeStatusReason">{{
                $t(`providers.reasons.${item.account.safeStatusReason}`)
              }}</small
              ><small v-else-if="!item.account.enabled">{{
                $t("states.DISABLED")
              }}</small></span
            >
            <StatusBadge :state="item.account.state" />
          </template>
        </AsyncEntityPicker>
        <RouterLink
          class="provider-selector__manage"
          :to="{
            path: '/administration/providers',
            query: { returnTo: route.fullPath },
          }"
          >{{ $t("providers.manageAccounts") }}</RouterLink
        >
      </section>
    </DismissiblePopover>
    <button
      type="button"
      class="button button--ghost"
      :disabled="resolvingSelection || disabled"
      @click="refreshSelection()"
    >
      {{ $t("providerUsage.refresh") }}
    </button>
    <p
      v-if="selectedAccounts.length"
      class="provider-selector__observation"
      role="status"
    >
      <span v-if="resolvingSelection && !selectionEligible">{{
        $t("providerUsage.refreshingSelection")
      }}</span>
      <span v-else-if="failedSelection.size">{{
        $t("providerUsage.refreshFailed")
      }}</span>
      <span
        v-else-if="
          selectedAccounts.some(({ account }) => account && !current(account))
        "
      >
        {{ $t("providerUsage.stale") }}
      </span>
    </p>
    <div v-if="selectedAccounts.length" class="provider-selector__selected">
      <article
        v-for="(item, index) in selectedAccounts"
        :key="item.candidate.accountRef"
        class="provider-selector__selected-row"
      >
        <span
          ><strong>{{
            item.account?.name ?? $t("providers.accountUnavailable")
          }}</strong
          ><small v-if="item.account?.externalAccountMasked || !item.account">{{
            item.account?.externalAccountMasked ||
            $t("providers.accountUnavailableHelp")
          }}</small></span
        >
        <label v-if="policyMode === 'WEIGHTED'"
          ><span>{{ $t("runtime.weight") }}</span
          ><input
            type="number"
            :id="`${fieldPrefix}-weight-${index}`"
            :name="`${fieldPrefix}-weight-${index}`"
            min="1"
            max="10000"
            :value="item.candidate.weight"
            :disabled="disabled"
            @change="changeWeight(item.candidate.accountRef, $event)"
        /></label>
        <button
          class="icon-button icon-button--danger"
          type="button"
          :disabled="disabled"
          :title="
            $t('providers.removeSelection', { name: item.account?.name ?? '' })
          "
          :aria-label="
            $t('providers.removeSelection', { name: item.account?.name ?? '' })
          "
          @click="remove(item.candidate.accountRef)"
        >
          <X :size="16" />
        </button>
        <ProviderUsageDetails :usage="item.account?.usage" />
      </article>
    </div>
  </div>
</template>
<style scoped>
.provider-selector__observation {
  min-height: 1.4em;
  margin: 0;
  color: var(--muted);
  font-size: 0.875rem;
}
.provider-selector {
  display: grid;
  gap: 10px;
}
.provider-selector__trigger {
  display: flex;
  width: 100%;
  height: var(--control-height, 32px);
  min-height: var(--control-height, 32px);
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 6px 9px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--panel);
  color: var(--text);
  text-align: left;
}
.provider-selector__trigger span,
.provider-selector__option span,
.provider-selector__selected-row > span {
  display: grid;
  min-width: 0;
  gap: 3px;
}
.provider-selector small {
  color: var(--muted);
}
.provider-selector__trigger strong {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.provider-selector__trigger > svg {
  flex: 0 0 auto;
}
.provider-selector__option-copy {
  display: grid;
  flex: 1;
  gap: 3px;
  min-width: 0;
  overflow-wrap: anywhere;
}
.provider-selector__option-copy strong,
.provider-selector__option-copy small {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.provider-selector__popover {
  display: grid;
  min-width: min(430px, calc(100vw - 32px));
  gap: 8px;
}
.provider-selector__search {
  display: flex;
  align-items: center;
  gap: 8px;
}
.provider-selector__search input {
  min-width: 0;
  flex: 1;
}
.provider-selector__options {
  display: grid;
  max-height: 310px;
  gap: 4px;
  overflow-y: auto;
}
.provider-selector__options > p {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 0;
  padding: 16px 10px;
  color: var(--muted);
}
.provider-selector__option {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto auto;
  align-items: center;
  gap: 10px;
  padding: 10px;
  border: 1px solid transparent;
  border-radius: 6px;
  background: transparent;
  color: var(--text);
  text-align: left;
}
.provider-selector__option:hover:not(:disabled) {
  border-color: var(--border);
  background: var(--surface);
}
.provider-selector__manage {
  justify-self: end;
  font-size: 0.82rem;
}
.provider-selector__selected {
  display: grid;
  gap: 6px;
}
.provider-selector__selected-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto auto;
  align-items: center;
  gap: 10px;
  padding: 8px 10px;
  border: 1px solid var(--border);
  border-radius: 6px;
}
.provider-selector__selected-row label {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 0.76rem;
}
.provider-selector__selected-row > .provider-usage {
  grid-column: 1 / -1;
  width: 100%;
}
.provider-selector__selected-row input {
  width: 76px;
}
.spin {
  animation: spin 0.9s linear infinite;
}
@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}
@media (max-width: 560px) {
  .provider-selector__selected-row {
    grid-template-columns: minmax(0, 1fr) auto;
  }
  .provider-selector__selected-row label {
    grid-column: 1 / -1;
    grid-row: 2;
  }
}
</style>
