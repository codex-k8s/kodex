<script setup lang="ts">
import { vSectionTabs } from "@/shared/ui/section-tabs";
import ScrollLoader from "@/shared/ui/ScrollLoader.vue";
import "@/shared/ui/settings-table.css";
import {
  Check,
  CircleAlert,
  Copy,
  Info,
  KeyRound,
  LoaderCircle,
  Layers,
  Plus,
  Power,
  PowerOff,
  RefreshCw,
  Search,
  ShieldOff,
  Smartphone,
  SlidersHorizontal,
  Trash2,
  Maximize2,
} from "@lucide/vue";
import { storeToRefs } from "pinia";
import { useI18n } from "vue-i18n";
import {
  computed,
  nextTick,
  onBeforeUnmount,
  onMounted,
  reactive,
  ref,
  shallowRef,
  toRaw,
  useId,
  watch,
} from "vue";

import { asProblem, type AppProblem } from "@/shared/api/problem";
import { idempotencyKey } from "@/shared/api/mutation";
import type { ModelDiscoveryModel } from "@/shared/api/generated/openapi/types.gen";
import { usePlatformStore } from "@/features/platform/store";
import AsyncState from "@/shared/ui/AsyncState.vue";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import { downloadBlob } from "@/shared/ui/download-blob";
import { tabOwnerKey, useTabValue } from "@/shared/lib/tab-state";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import type {
  AsyncEntityOption,
  AsyncEntityOptionPage,
} from "@/shared/ui/async-entity-picker";
import { useAdaptiveCursorPageSize } from "@/shared/ui/cursor-list";
import {
  loadExactProviderDefinition,
  loadProviderAccount,
  loadProviderDefinitions,
} from "./api";
import ProviderUsageDetails from "./ProviderUsageDetails.vue";
import ProviderAccountConcurrencySettings from "./ProviderAccountConcurrencySettings.vue";
import ProviderAccountLifecyclePanel from "./ProviderAccountLifecyclePanel.vue";
import ProviderLifecycleRecovery from "./ProviderLifecycleRecovery.vue";
import ProviderModelOffersPanel from "./ProviderModelOffersPanel.vue";
import LocalProviderDialog from "./LocalProviderDialog.vue";
import LocalProviderModels from "./LocalProviderModels.vue";
import ProviderRegistrationDialog from "./ProviderRegistrationDialog.vue";
import ProviderRouteDecisionDialog from "./ProviderRouteDecisionDialog.vue";
import ProviderRouteRegistrationsPanel from "./ProviderRouteRegistrationsPanel.vue";
import type { ProviderRouteRegistration } from "./route-registration";
import { submitProviderRouteRegistration } from "./route-registration-api";
import { useProviderRouteRegistrations } from "./useProviderRouteRegistrations";
import {
  decodeProviderRegistrationReference,
  providerRegistrationDefinitionKey,
  providerRegistrationFile,
  providerRegistrationPublication,
  providerRegistrationReference,
  type ProviderRegistration,
  type ProviderRegistrationPublication,
  type ProviderRegistrationReference,
} from "./registration";
import type { ProviderLifecycleResult } from "./lifecycle";

import {
  accountAllows,
  hasPendingDeviceAuthorization,
  isPendingDeviceAuthorization,
  pageAllowsAccountCreation,
  readableProviderBlocker,
  safeVerificationUri,
  upsertProviderAccount,
  type ProviderAccount,
  type ProviderAuthorizationMethod,
  type ProviderDefinition,
} from "./model";
import { usePersonalProviderAccountsStore, useProvidersStore } from "./store";

const props = defineProps<{
  personal?: boolean;
  modelAccount?: string;
  modelId?: string;
}>();
const emit = defineEmits<{ "close-model-account": [] }>();
const store = props.personal
  ? usePersonalProviderAccountsStore()
  : useProvidersStore();
const platform = usePlatformStore();
const { t } = useI18n();
const {
  accounts,
  accountsNextPageToken,
  busyRefs,
  definitions,
  definitionsLoadingMore,
  definitionsNextPageToken,
  loading,
  loadingMore,
  pageNextActions,
  pollingRefs,
  problem,
  snapshotReady,
  snapshotNextActions,
} = storeToRefs(store);
const search = ref("");
const searchId = useId();
const expandedSearchId = useId();
const createNameId = useId();
const apiKeyId = useId();
const expanded = ref(false);
const createOpen = ref(false);
type ProviderDefinitionOption = AsyncEntityOption & {
  definition: ProviderDefinition;
};
const chosenDefinition = ref<ProviderDefinitionOption>();
const authorizationAccount = ref<ProviderAccount>();
const revokeAccount = ref<ProviderAccount>();
const impactAccount = ref<ProviderAccount>();
const settingsAccount = ref<ProviderAccount>();
const offersAccount = ref<ProviderAccount>();
const currentOffersAccount = computed(() => {
  const selected = offersAccount.value;
  return selected
    ? (accounts.value.find((account) => account.ref === selected.ref) ??
        selected)
    : undefined;
});
const offersDefinitionKey = computed(
  () => currentOffersAccount.value?.definitionKey,
);
const listedOffersDefinition = computed(() =>
  definitions.value.find((item) => item.key === offersDefinitionKey.value),
);
const fetchedOffersDefinition = ref<ProviderDefinition>();
const currentOffersDefinition = computed(
  () => listedOffersDefinition.value ?? fetchedOffersDefinition.value,
);
watch(
  [offersDefinitionKey, listedOffersDefinition],
  async ([key, listed], _previous, onCleanup) => {
    fetchedOffersDefinition.value = undefined;
    if (!key || listed) return;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    try {
      const definition = await loadExactProviderDefinition(
        key,
        controller.signal,
      );
      if (!controller.signal.aborted)
        fetchedOffersDefinition.value = definition;
    } catch {
      // При недоступном определении действие остаётся скрытым.
    }
  },
  { immediate: true, flush: "sync" },
);
const authorizationRecoveryPending = ref(false);
const authorizationMethod = ref<ProviderAuthorizationMethod>("DEVICE_CODE");
const apiKey = ref("");
const replacingApiKey = ref(false);
const localProblem = ref<AppProblem>();
const configuredDefinitionLoading = ref(false);
const configuredDefinitionMissing = ref(false);
let configuredDefinitionRequest: AbortController | undefined;
const createForm = reactive({
  name: "",
  definitionKey: "",
});
let searchTimer: ReturnType<typeof setTimeout> | undefined;
const definitionsRoot = ref<HTMLElement>();
const definitionsPageSize = useAdaptiveCursorPageSize({
  container: definitionsRoot,
  itemSelector: ".provider-readiness__row",
  itemCount: () => definitions.value.length,
  estimatedItemHeight: 64,
  estimatedColumns: 1,
});
const accountsRoot = ref<HTMLElement>();
const accountsPageSize = useAdaptiveCursorPageSize({
  container: accountsRoot,
  itemSelector: ".provider-account-row",
  itemCount: () => accounts.value.length,
  estimatedItemHeight: 72,
  estimatedColumns: 1,
});

watch(
  () => props.modelAccount,
  async (ref, previous, onCleanup) => {
    if (!ref) {
      if (previous && offersAccount.value?.ref === previous)
        offersAccount.value = undefined;
      return;
    }
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    try {
      const account =
        accounts.value.find((item) => item.ref === ref) ??
        (await loadProviderAccount(ref, controller.signal));
      if (controller.signal.aborted) return;
      if (account.ref !== ref || (account.personal ?? false) !== props.personal)
        throw new Error("Provider account scope mismatch");
      offersAccount.value = account;
    } catch (error) {
      if (!controller.signal.aborted) localProblem.value = asProblem(error);
    }
  },
  { immediate: true },
);

function closeOffers(): void {
  if (offersAccount.value?.ref === props.modelAccount)
    emit("close-model-account");
  offersAccount.value = undefined;
}

const canCreate = computed(() =>
  pageAllowsAccountCreation(pageNextActions.value),
);
const registrationOpen = ref(false);
const localRegistrationOpen = ref(false);
const registrationModel = shallowRef<ModelDiscoveryModel>();
const registrationOwner = computed(() =>
  tabOwnerKey(
    platform.bootstrap?.organizationRef,
    platform.bootstrap?.currentUser.ref,
  ),
);
const canPrepareRegistration = computed(
  () =>
    !props.personal &&
    Boolean(registrationOwner.value) &&
    snapshotReady.value &&
    canCreate.value &&
    pageAllowsAccountCreation(snapshotNextActions.value),
);
const savedRegistration = useTabValue<ProviderRegistrationReference | null>(
  () => (props.personal ? "" : registrationOwner.value),
  () => "organization-provider-accounts",
  "registration",
  null,
  decodeProviderRegistrationReference,
);
const routeRegistrations = useProviderRouteRegistrations(
  () => registrationOwner.value,
  () => canPrepareRegistration.value,
  () => void store.refreshPublishedDefinitions(definitionsPageSize.value),
);
const {
  canDecide: canDecideRoutes,
  items: submittedRegistrations,
  loading: registrationListLoading,
  problem: registrationListProblem,
  cancellingRef: cancellingRegistrationRef,
  cancelProblem: registrationCancelProblem,
} = routeRegistrations;
const canAddLocal = computed(
  () => canPrepareRegistration.value && canDecideRoutes.value,
);
const pendingLocal = shallowRef<ProviderRouteRegistration>();
const localPublication = computed(() => {
  const request = pendingLocal.value;
  return request && canAddLocal.value
    ? submittedRegistrations.value.find(
        (item) =>
          item.ref === request.ref &&
          item.definitionKey === request.definitionKey &&
          item.registrationSha256 === request.registrationSha256 &&
          item.version >= request.version,
      )
    : undefined;
});
watch(localPublication, (item) => {
  if (!item || !["APPROVED", "APPLYING"].includes(item.state)) {
    pendingLocal.value = undefined;
    if (item?.state === "PUBLISHED") verifySubmittedRegistration(item);
  }
});
watch(
  canAddLocal,
  (allowed) => {
    if (allowed) return;
    if (localRegistrationOpen.value) closeRegistration();
    pendingLocal.value = undefined;
    if (selectedDefinition.value?.definition.localHttp) closeCreate();
    if (authorizationDefinition.value?.localHttp) closeAuthorization();
  },
  { flush: "sync" },
);
const decisionTarget = shallowRef<{ ref: string; decline: boolean }>();
const decisionItem = computed(() =>
  canDecideRoutes.value && canPrepareRegistration.value
    ? submittedRegistrations.value.find(
        (item) =>
          item.ref === decisionTarget.value?.ref && item.state === "SUBMITTED",
      )
    : undefined,
);
watch(decisionItem, (item) => {
  if (!item) decisionTarget.value = undefined;
});
function reviewRegistration(item: ProviderRouteRegistration, decline: boolean) {
  if (canDecideRoutes.value && item.state === "SUBMITTED")
    decisionTarget.value = { ref: item.ref, decline };
}
function acceptDecision(item: ProviderRouteRegistration) {
  if (
    item.state === "APPROVED" &&
    decisionItem.value?.review?.baseUrl?.startsWith("http://") &&
    canAddLocal.value
  )
    pendingLocal.value = item;
  decisionTarget.value = undefined;
  routeRegistrations.accept(item);
  void routeRegistrations.refresh();
}
const selectedRouteRegistration = shallowRef<{
  ref: string;
  version: number;
  reference: ProviderRegistrationReference;
}>();
const publicationReference = computed(() => {
  const selected = selectedRouteRegistration.value;
  return selected &&
    submittedRegistrations.value.some(
      (item) =>
        item.ref === selected.ref &&
        item.version === selected.version &&
        item.state === "PUBLISHED" &&
        item.registrationSha256 === selected.reference.sha256,
    )
    ? selected.reference
    : savedRegistration.value;
});
const registrationStatus = shallowRef<ProviderRegistrationPublication>();
const registrationCheckButton = ref<HTMLButtonElement>();
const registrationChecking = ref(false);
const registrationExporting = ref(false);
const registrationExportFailed = ref(false);
const registrationSubmitting = ref(false);
const registrationSubmitProblem = shallowRef<AppProblem>();
const lockedRegistration = shallowRef<{
  reference: ProviderRegistrationReference;
  definition: ProviderDefinition;
}>();
let registrationRead: AbortController | undefined;
let registrationExport: AbortController | undefined;
let registrationSubmit: AbortController | undefined;
let registrationSubmitAttempt: { sha256: string; key: string } | undefined;
let createGeneration = 0;
let registrationCreateAttempt: { input: string; key: string } | undefined;
watch(
  [registrationOwner, canPrepareRegistration],
  () => {
    closeRegistration();
    decisionTarget.value = undefined;
    selectedRouteRegistration.value = undefined;
    resetRegistrationPublication();
  },
  { flush: "sync" },
);
watch(publicationReference, resetRegistrationPublication, { flush: "sync" });

function openRegistration(model?: ModelDiscoveryModel): void {
  if (!canPrepareRegistration.value) return;
  registrationModel.value = model;
  registrationOpen.value = true;
}

function closeRegistration(): void {
  registrationExport?.abort();
  registrationExport = undefined;
  registrationExporting.value = false;
  registrationExportFailed.value = false;
  registrationSubmit?.abort();
  registrationSubmit = undefined;
  registrationSubmitAttempt = undefined;
  registrationSubmitting.value = false;
  registrationSubmitProblem.value = undefined;
  registrationOpen.value = false;
  localRegistrationOpen.value = false;
  registrationModel.value = undefined;
}

function resetRegistrationPublication(): void {
  registrationRead?.abort();
  registrationRead = undefined;
  registrationChecking.value = false;
  registrationStatus.value = undefined;
  if (lockedRegistration.value) closeCreate();
}

async function exportRegistration(
  registration: ProviderRegistration,
): Promise<void> {
  if (!registrationOpen.value || !canPrepareRegistration.value) return;
  if (registrationExporting.value) return;
  const controller = new AbortController();
  const owner = registrationOwner.value;
  const isCurrent = () =>
    !controller.signal.aborted &&
    registrationExport === controller &&
    registrationOpen.value &&
    canPrepareRegistration.value &&
    registrationOwner.value === owner;
  registrationExport = controller;
  registrationExporting.value = true;
  registrationExportFailed.value = false;
  try {
    const reference = await providerRegistrationReference(registration);
    if (!isCurrent()) return;
    const { body, name } = providerRegistrationFile(registration);
    downloadBlob(body, name);
    selectedRouteRegistration.value = undefined;
    savedRegistration.value = reference;
  } catch {
    if (isCurrent()) registrationExportFailed.value = true;
  } finally {
    if (registrationExport === controller) {
      registrationExport = undefined;
      registrationExporting.value = false;
    }
  }
}

async function submitRegistration(
  registration: ProviderRegistration,
  review = false,
): Promise<void> {
  if (
    !(
      registrationOpen.value ||
      (localRegistrationOpen.value && canAddLocal.value)
    ) ||
    !canPrepareRegistration.value ||
    registrationSubmitting.value ||
    registrationExporting.value
  )
    return;
  const controller = new AbortController();
  const owner = registrationOwner.value;
  const isCurrent = () =>
    registrationSubmit === controller &&
    canPrepareRegistration.value &&
    registrationOwner.value === owner;
  registrationSubmit = controller;
  registrationSubmitting.value = true;
  registrationSubmitProblem.value = undefined;
  try {
    const reference = await providerRegistrationReference(registration);
    if (!isCurrent()) return;
    if (registrationSubmitAttempt?.sha256 !== reference.sha256)
      registrationSubmitAttempt = {
        sha256: reference.sha256,
        key: idempotencyKey(),
      };
    const item = await submitProviderRouteRegistration(
      registration,
      registrationSubmitAttempt.key,
      controller.signal,
    );
    if (!isCurrent()) return;
    if (
      item.providerId !== reference.providerId ||
      item.registrationSha256 !== reference.sha256
    )
      throw new Error("Provider route submission receipt mismatch");
    routeRegistrations.accept(item);
    void routeRegistrations.refresh();
    closeRegistration();
    if (review) {
      await nextTick();
      if (owner === registrationOwner.value) reviewRegistration(item, false);
    }
  } catch (error) {
    if (isCurrent()) registrationSubmitProblem.value = asProblem(error);
  } finally {
    if (registrationSubmit === controller) {
      registrationSubmit = undefined;
      registrationSubmitting.value = false;
    }
  }
}

function verifySubmittedRegistration(item: ProviderRouteRegistration): void {
  if (
    !canPrepareRegistration.value ||
    item.state !== "PUBLISHED" ||
    !submittedRegistrations.value.includes(item)
  )
    return;
  selectedRouteRegistration.value = {
    ref: item.ref,
    version: item.version,
    reference: { providerId: item.providerId, sha256: item.registrationSha256 },
  };
  void checkRegistrationPublication(true);
}

async function checkRegistrationPublication(connect = false): Promise<void> {
  const generation = createGeneration;
  const reference = publicationReference.value;
  if (!reference || !canPrepareRegistration.value || registrationChecking.value)
    return;
  const controller = new AbortController();
  const owner = registrationOwner.value;
  const isCurrent = () =>
    !controller.signal.aborted &&
    registrationRead === controller &&
    canPrepareRegistration.value &&
    registrationOwner.value === owner &&
    publicationReference.value === reference;
  registrationRead = controller;
  registrationChecking.value = true;
  registrationStatus.value = undefined;
  try {
    const definition = await loadExactProviderDefinition(
      providerRegistrationDefinitionKey(reference),
      controller.signal,
    );
    if (!isCurrent()) return;
    registrationStatus.value = providerRegistrationPublication(
      reference,
      definition,
    );
    if (connect && generation === createGeneration && !createOpen.value)
      openPublishedRegistration();
  } catch {
    if (isCurrent()) registrationStatus.value = { state: "READ_FAILED" };
  } finally {
    if (registrationRead === controller) {
      registrationRead = undefined;
      registrationChecking.value = false;
    }
  }
}

function openPublishedRegistration(): void {
  const reference = publicationReference.value;
  const published = registrationStatus.value;
  if (
    !reference ||
    published?.state !== "PUBLISHED" ||
    !canPrepareRegistration.value
  )
    return;
  openCreate(published.definition, reference);
}

function dismissRegistrationPublication(): void {
  if (publicationReference.value === savedRegistration.value)
    savedRegistration.value = null;
  selectedRouteRegistration.value = undefined;
}

const accountListLoading = computed(
  () => !accounts.value.length && loading.value,
);
const hasAuthorizedApiKeyAccount = computed(() =>
  accounts.value.some(
    (account) =>
      account.state === "AUTHORIZED" &&
      account.enabled &&
      account.authorization?.method === "API_KEY",
  ),
);
const speechConfigurationMissing = computed(
  () =>
    !props.personal &&
    hasAuthorizedApiKeyAccount.value &&
    platform.bootstrap?.speechTranscription.reason === "STT_NOT_CONFIGURED",
);
function canUseDefinition(item: ProviderDefinition): boolean {
  if (item.localHttp)
    return (
      canAddLocal.value &&
      /^[a-f0-9]{64}$/u.test(item.registrationSha256 ?? "") &&
      item.authorizationMethods.includes("API_KEY")
    );
  return !props.personal || item.authorizationMethods.includes("API_KEY");
}
const availableDefinitions = computed(() =>
  definitions.value.filter((item) => item.available && canUseDefinition(item)),
);
function definitionTitle(key: string, name?: string): string {
  return name && name !== key ? `${name} · ${key}` : key;
}
function definitionModels(definition: ProviderDefinition): string | undefined {
  if (definition.defaultModelId)
    return t("providers.defaultRouteModel", {
      model: definition.defaultModelId,
    });
  const models = definition.modelIds.slice(0, 2).join(", ");
  if (!models) return undefined;
  const count = definition.modelIds.length - 2;
  return count > 0
    ? t("providers.routeModelsMore", { models, count })
    : t("providers.routeModels", { models });
}
function definitionOption(
  definition: ProviderDefinition,
): ProviderDefinitionOption {
  return {
    ref: definition.key,
    title: definitionTitle(definition.key, definition.name),
    description:
      definition.description === definition.name ||
      definition.description === definition.key
        ? undefined
        : definition.description,
    meta: definitionModels(definition),
    disabled: !definition.available,
    disabledReason: definition.available
      ? undefined
      : definition.readinessBlockers
          .map((code) => t(blockerLabel(code)))
          .join("; ") || t("common.unavailable"),
    definition,
  };
}
const selectedDefinition = computed(() => {
  if (chosenDefinition.value?.ref === createForm.definitionKey)
    return chosenDefinition.value;
  const definition = definitions.value.find(
    (item) => item.key === createForm.definitionKey,
  );
  if (definition) return definitionOption(definition);
  return undefined;
});
async function searchDefinitions(
  query: string,
  cursor: string | undefined,
  signal: AbortSignal,
  pageSize = 20,
): Promise<AsyncEntityOptionPage & { items: ProviderDefinitionOption[] }> {
  const page = await loadProviderDefinitions(query, cursor, signal, pageSize);
  if (!Array.isArray(page.items) || typeof page.nextPageToken !== "string")
    throw new Error("Invalid provider definition catalog");
  return {
    items: page.items.filter(canUseDefinition).map(definitionOption),
    nextPageToken: page.nextPageToken || undefined,
  };
}
function chooseDefinition(value: unknown): void {
  if (lockedRegistration.value) return;
  createForm.definitionKey =
    typeof value === "string" && /^[a-z][a-z0-9-]{0,95}$/.test(value)
      ? value
      : "";
}
const localCreate = computed(
  () => selectedDefinition.value?.definition.localHttp === true,
);
const localEndpoint = computed(() => {
  const definition = selectedDefinition.value?.definition;
  if (!definition?.localHttp) return;
  return submittedRegistrations.value.find(
    (item) =>
      item.state === "PUBLISHED" &&
      item.definitionKey === definition.key &&
      item.registrationSha256 === definition.registrationSha256,
  )?.review?.baseUrl;
});
watch(
  () => createForm.definitionKey,
  () => {
    apiKey.value = "";
  },
  { flush: "sync" },
);
const fetchedAuthorizationDefinition = shallowRef<ProviderDefinition>();
const authorizationDefinition = computed(
  () =>
    definitions.value.find(
      (item) => item.key === authorizationAccount.value?.definitionKey,
    ) ??
    (chosenDefinition.value?.ref === authorizationAccount.value?.definitionKey
      ? chosenDefinition.value?.definition
      : undefined) ??
    (fetchedAuthorizationDefinition.value?.key ===
    authorizationAccount.value?.definitionKey
      ? fetchedAuthorizationDefinition.value
      : undefined),
);
watch(
  () => authorizationAccount.value?.definitionKey,
  async (key, _, onCleanup) => {
    fetchedAuthorizationDefinition.value = undefined;
    if (!key || authorizationDefinition.value) return;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    try {
      const item = await loadExactProviderDefinition(key, controller.signal);
      if (!controller.signal.aborted)
        fetchedAuthorizationDefinition.value = item;
    } catch (error) {
      if (!controller.signal.aborted) localProblem.value = asProblem(error);
    }
  },
);
const localAuthorization = computed(
  () => authorizationDefinition.value?.localHttp === true,
);
const canEnterKey = computed(
  () =>
    !!authorizationDefinition.value &&
    (!localAuthorization.value || canAddLocal.value) &&
    !!authorizationAccount.value &&
    accountAllows(authorizationAccount.value, "CONFIGURE_CREDENTIAL"),
);
watch(
  [localCreate, canEnterKey],
  () => {
    apiKey.value = "";
  },
  { flush: "sync" },
);
const authorizationMethods = computed(() =>
  props.personal
    ? ["API_KEY" as const]
    : (authorizationDefinition.value?.authorizationMethods ?? []),
);

function providerName(definitionKey: string): string {
  const definition = definitions.value.find(
    (item) => item.key === definitionKey,
  );
  return definitionTitle(definitionKey, definition?.name);
}

function needsModel(definition: ProviderDefinition): boolean {
  return (
    definition.available &&
    !definition.ready &&
    definition.readinessBlockers.length === 1 &&
    readableProviderBlocker(definition.readinessBlockers[0] ?? "") ===
      "MODEL_MISSING"
  );
}

function blockerLabel(code: string): string {
  return `providers.blockers.${readableProviderBlocker(code)}`;
}

function scheduleSearch(): void {
  if (searchTimer) clearTimeout(searchTimer);
  searchTimer = setTimeout(
    () =>
      void store.load(
        search.value,
        accountsPageSize.value,
        definitionsPageSize.value,
      ),
    500,
  );
}

function reload(): Promise<void> {
  return store.load(
    search.value,
    accountsPageSize.value,
    definitionsPageSize.value,
  );
}

function openCreate(
  definition?: ProviderDefinition,
  registration?: ProviderRegistrationReference,
): void {
  if (!canCreate.value || (definition && !canUseDefinition(definition))) return;
  if (
    registration &&
    (!definition ||
      !canPrepareRegistration.value ||
      publicationReference.value !== registration)
  )
    return;
  createGeneration++;
  registrationCreateAttempt = undefined;
  lockedRegistration.value =
    registration && definition
      ? { reference: registration, definition }
      : undefined;
  configuredDefinitionRequest?.abort();
  configuredDefinitionLoading.value = false;
  configuredDefinitionMissing.value = false;
  createForm.name = "";
  chosenDefinition.value = definition
    ? definitionOption(definition)
    : undefined;
  createForm.definitionKey =
    definition?.key ??
    (availableDefinitions.value.length === 1 && !definitionsNextPageToken.value
      ? (availableDefinitions.value[0]?.key ?? "")
      : "");
  createOpen.value = true;
  localProblem.value = undefined;
}

function closeCreate(): void {
  createGeneration++;
  registrationCreateAttempt = undefined;
  apiKey.value = "";
  createOpen.value = false;
  lockedRegistration.value = undefined;
}

async function openConfiguredDefinition(key: string): Promise<void> {
  if (!canCreate.value || configuredDefinitionLoading.value || createOpen.value)
    return;
  const controller = new AbortController();
  configuredDefinitionRequest = controller;
  configuredDefinitionLoading.value = true;
  configuredDefinitionMissing.value = false;
  localProblem.value = undefined;
  try {
    const definition = await loadExactProviderDefinition(
      key,
      controller.signal,
    );
    if (
      controller.signal.aborted ||
      !pageAllowsAccountCreation(pageNextActions.value)
    )
      return;
    if (definition?.available) {
      openCreate(definition);
      return;
    }
    configuredDefinitionMissing.value = true;
  } catch (error) {
    if (!controller.signal.aborted) localProblem.value = asProblem(error);
  } finally {
    if (configuredDefinitionRequest === controller) {
      configuredDefinitionRequest = undefined;
      configuredDefinitionLoading.value = false;
    }
  }
}

async function createAccount(): Promise<void> {
  const published = lockedRegistration.value;
  const definitionKey = published?.definition.key ?? createForm.definitionKey;
  const definition = selectedDefinition.value?.definition;
  const local = localCreate.value;
  const name = local
    ? (localEndpoint.value ?? definition?.name ?? definitionKey).slice(0, 160)
    : createForm.name.trim();
  if (
    !definition ||
    !canUseDefinition(definition) ||
    (local && !apiKey.value.trim()) ||
    !definitionKey ||
    !name ||
    !canCreate.value ||
    busyRefs.value.includes("create")
  )
    return;
  if (
    published &&
    (!canPrepareRegistration.value ||
      published.reference !== publicationReference.value)
  )
    return;
  const generation = createGeneration;
  const owner = registrationOwner.value;
  const isCurrent = () =>
    createOpen.value &&
    generation === createGeneration &&
    registrationOwner.value === owner;
  localProblem.value = undefined;
  try {
    const expectedRegistrationSha256 =
      published?.reference.sha256 ??
      (local ? definition.registrationSha256 : undefined);
    const attempt = JSON.stringify([
      name,
      definitionKey,
      expectedRegistrationSha256,
    ]);
    if (
      expectedRegistrationSha256 &&
      registrationCreateAttempt?.input !== attempt
    )
      registrationCreateAttempt = { input: attempt, key: idempotencyKey() };
    const account = await store.create(
      {
        definitionKey,
        name,
        ...(expectedRegistrationSha256 ? { expectedRegistrationSha256 } : {}),
      },
      expectedRegistrationSha256 ? registrationCreateAttempt?.key : undefined,
    );
    if (!isCurrent()) return;
    if (
      account.definitionKey !== definitionKey ||
      (account.personal ?? false) !== props.personal
    )
      throw new Error("Provider registration account scope changed");
    const credential = local && canAddLocal.value ? apiKey.value : "";
    if (published) dismissRegistrationPublication();
    closeCreate();
    openAuthorization(account);
    if (credential && localAuthorization.value && canEnterKey.value)
      await authorizeKey(account, credential);
  } catch (error) {
    if (!isCurrent()) return;
    const failure = asProblem(error);
    if (
      published &&
      failure.status === 412 &&
      failure.code === "VERSION_OR_STATE_CONFLICT"
    ) {
      closeCreate();
      if (toRaw(store.problem) === toRaw(failure)) store.problem = undefined;
      registrationStatus.value = { state: "CHANGED" };
      await nextTick();
      registrationCheckButton.value?.focus();
      return;
    }
    localProblem.value = failure;
  }
}

function openAuthorization(account: ProviderAccount): void {
  authorizationAccount.value = account;
  authorizationMethod.value =
    account.authorization?.method ??
    (authorizationMethods.value.includes("DEVICE_CODE")
      ? "DEVICE_CODE"
      : "API_KEY");
  apiKey.value = "";
  replacingApiKey.value = false;
  localProblem.value = undefined;
}

function checkAuthorization(account: ProviderAccount): void {
  if (
    !accountAllows(account, "REFRESH_AUTHORIZATION") ||
    busyRefs.value.includes(account.ref)
  )
    return;
  openAuthorization(account);
  void refreshAuthorization();
}

function probeModel(account: ProviderAccount, modelId: string): void {
  const definition = currentOffersDefinition.value;
  if (
    definition?.key !== account.definitionKey ||
    definition.modelProbeAvailable !== true ||
    !accountAllows(account, "REFRESH_AUTHORIZATION") ||
    account.verification?.state === "PENDING" ||
    busyRefs.value.includes(account.ref)
  )
    return;
  openAuthorization(account);
  void runAuthorizationAction((current) => store.verifyModel(current, modelId));
}

function canVerifyLocalAccount(): boolean {
  const account = authorizationAccount.value;
  return (
    !!account &&
    account.state === "AUTHORIZED" &&
    canAddLocal.value &&
    localAuthorization.value &&
    !replacingApiKey.value &&
    accountAllows(account, "REFRESH_AUTHORIZATION") &&
    account.verification?.state !== "PENDING" &&
    !authorizationRecoveryPending.value &&
    !busyRefs.value.includes(account.ref)
  );
}

function refreshLocalModels(): void {
  if (canVerifyLocalAccount()) void refreshAuthorization();
}

function verifyLocalModel(modelId: string): void {
  if (
    !canVerifyLocalAccount() ||
    !authorizationDefinition.value?.modelProbeAvailable
  )
    return;
  void runAuthorizationAction((current) => store.verifyModel(current, modelId));
}

function closeAuthorization(): void {
  apiKey.value = "";
  authorizationAccount.value = undefined;
  localProblem.value = undefined;
}

function syncAuthorizationAccount(account: ProviderAccount): void {
  if (authorizationAccount.value?.ref === account.ref)
    authorizationAccount.value = account;
}

// Применяет результат только к выбранному аккаунту и сохраняет ошибки его операции.
async function runAuthorizationAction(
  action: (account: ProviderAccount) => Promise<ProviderAccount>,
): Promise<void> {
  const account = authorizationAccount.value;
  if (!account || authorizationRecoveryPending.value) return;
  localProblem.value = undefined;
  try {
    syncAuthorizationAccount(await action(account));
  } catch (error) {
    if (authorizationAccount.value?.ref === account.ref)
      localProblem.value = asProblem(error);
  }
}

function startDevice(): Promise<void> {
  return runAuthorizationAction((account) => store.startDevice(account));
}

function reauthorize(): Promise<void> {
  return runAuthorizationAction((account) => store.startDevice(account, true));
}

function refreshAuthorization(): Promise<void> {
  return runAuthorizationAction((account) =>
    store.refreshAuthorization(account),
  );
}

async function submitApiKey(): Promise<void> {
  const account = authorizationAccount.value;
  if (!account || !apiKey.value || !canEnterKey.value) return;
  const credential = apiKey.value;
  apiKey.value = "";
  await authorizeKey(account, credential);
}

async function authorizeKey(account: ProviderAccount, credential: string) {
  localProblem.value = undefined;
  try {
    const updated = await store.authorizeApiKey(account, credential);
    if (
      authorizationAccount.value?.ref !== account.ref ||
      updated.ref !== account.ref ||
      updated.definitionKey !== account.definitionKey
    )
      return;
    syncAuthorizationAccount(updated);
    replacingApiKey.value = false;
    if (
      localAuthorization.value &&
      canAddLocal.value &&
      updated.state === "AUTHORIZED" &&
      accountAllows(updated, "REFRESH_AUTHORIZATION") &&
      updated.verification?.state !== "PENDING"
    )
      await refreshAuthorization();
  } catch (error) {
    if (authorizationAccount.value?.ref === account.ref)
      localProblem.value = asProblem(error);
  }
}

async function changeEnabled(account: ProviderAccount): Promise<void> {
  try {
    await store.setEnabled(account, !account.enabled);
  } catch (error) {
    localProblem.value = asProblem(error);
  }
}

async function revoke(account: ProviderAccount): Promise<boolean> {
  try {
    const updated = await store.revoke(account);
    if (authorizationAccount.value?.ref === updated.ref)
      authorizationAccount.value = updated;
    return true;
  } catch (error) {
    localProblem.value = asProblem(error);
    return false;
  }
}

function requestRevoke(account: ProviderAccount): void {
  if (!accountAllows(account, "REVOKE")) return;
  revokeAccount.value = account;
  localProblem.value = undefined;
}

function requestDelete(account: ProviderAccount): void {
  if (!accountAllows(account, "DELETE")) return;
  closeAuthorization();
  impactAccount.value = account;
  localProblem.value = undefined;
}

async function confirmRevoke(): Promise<void> {
  const account = revokeAccount.value;
  if (!account) return;
  if (!(await revoke(account))) return;
  revokeAccount.value = undefined;
}

function receiveLifecycleAccount(account: ProviderAccount): void {
  const current = store.accounts.find((item) => item.ref === account.ref);
  if (current && current.version > account.version) return;
  store.accounts = upsertProviderAccount(store.accounts, account);
  if (authorizationAccount.value?.ref === account.ref) {
    if (account.state === "DELETED") closeAuthorization();
    else authorizationAccount.value = account;
  }
}
function recovered(result: ProviderLifecycleResult): void {
  localProblem.value = undefined;
  store.problem = undefined;
  receiveLifecycleAccount(result.account);
  if (
    authorizationAccount.value?.ref === result.account.ref &&
    hasPendingDeviceAuthorization(result.account)
  )
    store.schedulePoll(result.account.ref);
}

async function copyUserCode(): Promise<void> {
  const code = authorizationAccount.value?.authorization?.userCode;
  if (!code) return;
  try {
    await navigator.clipboard.writeText(code);
  } catch (error) {
    localProblem.value = asProblem(error);
  }
}

onMounted(() => {
  void store.openCatalog(accountsPageSize.value, definitionsPageSize.value);
});
watch(accounts, (items) => {
  if (settingsAccount.value) {
    const updated = items.find(
      (item) => item.ref === settingsAccount.value?.ref,
    );
    settingsAccount.value =
      updated && accountAllows(updated, "EDIT") ? updated : undefined;
  }
  const currentRef = authorizationAccount.value?.ref;
  if (!currentRef) return;
  const updated = items.find((item) => item.ref === currentRef);
  if (updated) authorizationAccount.value = updated;
  else closeAuthorization();
});
watch(authorizationMethod, () => {
  apiKey.value = "";
  replacingApiKey.value = false;
});
onBeforeUnmount(() => {
  if (searchTimer) clearTimeout(searchTimer);
  configuredDefinitionRequest?.abort();
  closeRegistration();
  resetRegistrationPublication();
  closeCreate();
  store.cancelPages();
  store.stopAllPolling();
  if (props.personal) store.$reset();
  apiKey.value = "";
});
</script>

<template>
  <section class="providers-workspace">
    <header class="providers-toolbar">
      <label class="providers-toolbar__search" :for="searchId">
        <Search :size="17" aria-hidden="true" />
        <span class="sr-only">{{ $t("providers.search") }}</span>
        <input
          :id="searchId"
          v-model="search"
          name="provider-account-search"
          type="search"
          :placeholder="$t('providers.searchPlaceholder')"
          @input="scheduleSearch"
        />
      </label>
      <button
        v-if="personal || search.trim()"
        class="icon-button"
        type="button"
        :aria-label="$t('providers.refreshAccounts')"
        :title="$t('providers.refreshAccounts')"
        :disabled="loading"
        @click="reload"
      >
        <RefreshCw :size="17" aria-hidden="true" />
      </button>
      <button
        class="button button--primary"
        type="button"
        :disabled="!canCreate"
        @click="openCreate()"
      >
        <Plus :size="17" aria-hidden="true" />{{ $t("providers.create") }}
      </button>
      <button
        v-if="canAddLocal"
        class="button button--secondary"
        type="button"
        @click="localRegistrationOpen = true"
      >
        {{ $t("routeReview.local.add") }}
      </button>
      <button
        v-if="canPrepareRegistration"
        class="button button--secondary"
        type="button"
        @click="openRegistration()"
      >
        {{ $t("providers.registration.action") }}
      </button>
      <button
        v-if="accounts.length > 6 || accountsNextPageToken"
        class="icon-button"
        :aria-label="$t('catalog.expand')"
        :title="$t('catalog.expand')"
        @click="expanded = true"
      >
        <Maximize2 :size="17" />
      </button>
    </header>

    <ProviderRouteRegistrationsPanel
      v-if="canPrepareRegistration"
      :can-decide="canDecideRoutes"
      @decide="reviewRegistration"
      :items="submittedRegistrations"
      :loading="registrationListLoading"
      :problem="registrationListProblem"
      :cancel-problem="registrationCancelProblem"
      :cancelling-ref="cancellingRegistrationRef"
      @refresh="routeRegistrations.refresh"
      @cancel="routeRegistrations.cancel"
      @verify="verifySubmittedRegistration"
    />

    <aside
      v-if="canPrepareRegistration && publicationReference"
      class="provider-speech-setup"
    >
      <div>
        <strong>{{
          $t("providers.registration.saved", {
            id: publicationReference.providerId,
          })
        }}</strong>
        <p role="status">
          {{
            $t(
              registrationChecking
                ? "providers.registration.publication.CHECKING"
                : `providers.registration.publication.${registrationStatus?.state ?? "PENDING"}`,
            )
          }}
        </p>
      </div>
      <div class="providers-toolbar">
        <button
          ref="registrationCheckButton"
          class="button button--secondary"
          type="button"
          :disabled="registrationChecking"
          @click="checkRegistrationPublication()"
        >
          {{ $t("providers.registration.checkPublication") }}
        </button>
        <button
          v-if="registrationStatus?.state === 'PUBLISHED'"
          class="button button--primary"
          type="button"
          @click="openPublishedRegistration"
        >
          {{ $t("providers.registration.connectPublished") }}
        </button>
        <button
          class="button button--ghost"
          type="button"
          @click="dismissRegistrationPublication"
        >
          {{
            $t(
              publicationReference === savedRegistration
                ? "providers.registration.dismiss"
                : "common.close",
            )
          }}
        </button>
      </div>
    </aside>

    <aside
      v-if="speechConfigurationMissing"
      class="provider-speech-setup"
      role="status"
    >
      <p>{{ $t("providers.speechSetupRequired") }}</p>
      <RouterLink class="button" to="/configurations/SYSTEM_STT">
        {{ $t("providers.configureSpeech") }}
      </RouterLink>
    </aside>

    <section
      ref="definitionsRoot"
      class="provider-readiness"
      data-settings-list="facts"
      :aria-label="$t('providers.definitions')"
    >
      <table v-if="definitions.length" class="provider-readiness__table">
        <thead>
          <tr>
            <th scope="col">{{ $t("providers.definition") }}</th>
            <th scope="col">{{ $t("common.status") }}</th>
            <th scope="col">{{ $t("common.details") }}</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="definition in definitions"
            :key="definition.key"
            class="provider-readiness__row"
          >
            <td :data-label="$t('providers.definition')">
              <strong>{{ definition.name }}</strong>
              <small v-if="definition.key !== definition.name">
                <code>{{ definition.key }}</code>
              </small>
              <small
                v-if="
                  definition.description &&
                  definition.description !== definition.name &&
                  definition.description !== definition.key
                "
                >{{ definition.description }}</small
              >
              <small
                v-if="definition.defaultModelId || definition.modelIds.length"
                >{{ definitionModels(definition) }}</small
              >
            </td>
            <td :data-label="$t('common.status')">
              <StatusBadge
                v-if="needsModel(definition)"
                state="PENDING"
                tone="warning"
                :label="$t('providers.noEligibleModel')"
              />
              <StatusBadge
                v-else
                :state="definition.ready ? 'READY' : 'UNAVAILABLE'"
              />
            </td>
            <td :data-label="$t('common.details')">
              <span
                v-if="
                  needsModel(definition) &&
                  canCreate &&
                  availableDefinitions.includes(definition)
                "
              >
                {{ $t("providers.connectForModels") }}
              </span>
              <span v-else-if="!definition.readinessBlockers.length">{{
                $t("providers.noReadinessBlockers")
              }}</span>
              <ul v-else>
                <li
                  v-for="blocker in definition.readinessBlockers"
                  :key="blocker"
                >
                  {{ $t(blockerLabel(blocker)) }}
                </li>
              </ul>
            </td>
          </tr>
        </tbody>
      </table>
      <ScrollLoader
        :cursor="definitionsNextPageToken"
        :busy="definitionsLoadingMore || loading"
        :failed="store.definitionsPageFailed"
        @load="store.loadMoreDefinitions(definitionsPageSize)"
      />
    </section>

    <AsyncState
      :loading="accountListLoading"
      :problem="accounts.length ? undefined : problem"
      @retry="reload"
    >
      <component
        :is="expanded ? ModalDialog : 'div'"
        :title="expanded ? $t('providers.title') : undefined"
        size="full"
        @close="expanded = false"
      >
        <label
          v-if="expanded"
          class="providers-toolbar__search"
          :for="expandedSearchId"
        >
          <Search :size="17" /><span class="sr-only">{{
            $t("providers.search")
          }}</span>
          <input
            :id="expandedSearchId"
            v-model="search"
            name="provider-account-expanded-search"
            type="search"
            :placeholder="$t('providers.searchPlaceholder')"
            @input="scheduleSearch"
          />
        </label>
        <ProblemNotice
          v-if="
            problem &&
            accounts.length &&
            !authorizationAccount &&
            !revokeAccount
          "
          :problem="problem"
        />
        <div
          v-if="accounts.length"
          ref="accountsRoot"
          class="provider-account-list"
          data-settings-list="actions"
          :class="{ 'provider-account-list--expanded': expanded }"
        >
          <table class="provider-account-list__table">
            <thead>
              <tr>
                <th scope="col">{{ $t("providers.tableAccount") }}</th>
                <th scope="col">{{ $t("common.status") }}</th>
                <th scope="col">{{ $t("providers.tableAvailability") }}</th>
                <th scope="col">{{ $t("providers.tableExternalAccount") }}</th>
                <th scope="col">{{ $t("providers.tableUsage") }}</th>
                <th scope="col">{{ $t("common.actions") }}</th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="account in accounts"
                :key="account.ref"
                class="provider-account-row"
              >
                <td>
                  <div class="provider-account-row__identity">
                    <span class="provider-account-row__icon"
                      ><KeyRound :size="18" aria-hidden="true"
                    /></span>
                    <div>
                      <strong :title="account.name">{{ account.name }}</strong>
                      <small>{{ providerName(account.definitionKey) }}</small>
                    </div>
                  </div>
                </td>
                <td :data-label="$t('common.status')">
                  <StatusBadge :state="account.state" />
                </td>
                <td :data-label="$t('providers.tableAvailability')">
                  <span v-if="account.authorization?.method">{{
                    $t(`providers.methods.${account.authorization.method}`)
                  }}</span>
                  <span v-else>{{ $t("common.noData") }}</span>
                  <small
                    v-if="
                      account.safeStatusReason &&
                      account.safeStatusReason !== 'AUTHORIZED'
                    "
                    >{{
                      $t(`providers.reasons.${account.safeStatusReason}`)
                    }}</small
                  >
                </td>
                <td :data-label="$t('providers.tableExternalAccount')">
                  {{
                    account.externalAccountMasked ||
                    $t("providers.externalAccountPending")
                  }}
                </td>
                <td :data-label="$t('providers.tableUsage')">
                  <ProviderUsageDetails :usage="account.usage" />
                </td>
                <td>
                  <nav
                    class="provider-account-row__actions"
                    data-row-actions
                    :aria-label="account.name"
                  >
                    <button
                      v-if="
                        account.state !== 'DELETED' &&
                        account.state !== 'DELETING'
                      "
                      type="button"
                      class="icon-button"
                      :title="$t('modelDiscovery.offer.title')"
                      :aria-label="
                        $t('modelDiscovery.offer.exactTitle', {
                          name: account.name,
                        })
                      "
                      @click="offersAccount = account"
                    >
                      <Layers :size="18" aria-hidden="true" />
                    </button>
                    <button
                      type="button"
                      class="icon-button"
                      :title="$t('providerLifecycle.title')"
                      :aria-label="$t('providerLifecycle.title')"
                      :disabled="busyRefs.includes(account.ref)"
                      @click="impactAccount = account"
                    >
                      <Info :size="18" aria-hidden="true" />
                    </button>
                    <button
                      v-if="accountAllows(account, 'REFRESH_AUTHORIZATION')"
                      type="button"
                      class="icon-button"
                      :title="$t('providers.checkAuthorization')"
                      :aria-label="$t('providers.checkAuthorization')"
                      :disabled="busyRefs.includes(account.ref)"
                      @click="checkAuthorization(account)"
                    >
                      <RefreshCw :size="18" aria-hidden="true" />
                    </button>
                    <button
                      v-if="accountAllows(account, 'EDIT')"
                      type="button"
                      class="icon-button"
                      :title="$t('providers.accountSettings')"
                      :aria-label="$t('providers.accountSettings')"
                      :disabled="busyRefs.includes(account.ref)"
                      @click="settingsAccount = account"
                    >
                      <SlidersHorizontal :size="18" aria-hidden="true" />
                    </button>
                    <button
                      v-if="accountAllows(account, 'CONFIGURE_CREDENTIAL')"
                      type="button"
                      class="icon-button"
                      :title="
                        $t(
                          account.state === 'AUTHORIZED'
                            ? 'providers.reauthorize'
                            : 'providers.authorize',
                        )
                      "
                      :aria-label="
                        $t(
                          account.state === 'AUTHORIZED'
                            ? 'providers.reauthorize'
                            : 'providers.authorize',
                        )
                      "
                      :disabled="busyRefs.includes(account.ref)"
                      @click="openAuthorization(account)"
                    >
                      <KeyRound :size="18" aria-hidden="true" />
                    </button>
                    <button
                      v-if="
                        accountAllows(
                          account,
                          account.enabled ? 'DISABLE' : 'ENABLE',
                        )
                      "
                      type="button"
                      class="icon-button"
                      :title="
                        $t(account.enabled ? 'common.disable' : 'common.enable')
                      "
                      :aria-label="
                        $t(account.enabled ? 'common.disable' : 'common.enable')
                      "
                      :disabled="busyRefs.includes(account.ref)"
                      @click="changeEnabled(account)"
                    >
                      <PowerOff
                        v-if="account.enabled"
                        :size="18"
                        aria-hidden="true"
                      /><Power v-else :size="18" aria-hidden="true" />
                    </button>
                    <button
                      v-if="accountAllows(account, 'REVOKE')"
                      type="button"
                      class="icon-button icon-button--danger"
                      :title="$t('providers.revoke')"
                      :aria-label="$t('providers.revoke')"
                      :disabled="busyRefs.includes(account.ref)"
                      @click="requestRevoke(account)"
                    >
                      <ShieldOff :size="18" aria-hidden="true" />
                    </button>
                    <button
                      v-if="accountAllows(account, 'DELETE')"
                      type="button"
                      class="icon-button icon-button--danger"
                      :title="$t('common.delete')"
                      :aria-label="$t('common.delete')"
                      :disabled="busyRefs.includes(account.ref)"
                      @click="requestDelete(account)"
                    >
                      <Trash2 :size="18" aria-hidden="true" />
                    </button>
                  </nav>
                </td>
              </tr>
            </tbody>
          </table>
          <ScrollLoader
            :root="accountsRoot"
            :cursor="accountsNextPageToken"
            :busy="loadingMore || loading || search.trim() !== store.query"
            :failed="store.accountsPageFailed"
            :context-key="store.query"
            @load="store.loadMore(accountsPageSize)"
          />
        </div>
        <section v-else class="empty-state">
          <KeyRound :size="28" aria-hidden="true" />
          <h2>
            {{
              $t(
                store.catalogUnavailable
                  ? "common.unavailable"
                  : search.trim()
                    ? "providers.searchEmptyTitle"
                    : "providers.emptyTitle",
              )
            }}
          </h2>
          <p>
            {{
              $t(
                store.catalogUnavailable
                  ? "providers.catalogUnavailableText"
                  : search.trim()
                    ? "providers.searchEmptyText"
                    : "providers.emptyText",
              )
            }}
          </p>
        </section>
      </component>
    </AsyncState>

    <slot
      name="model-catalog"
      :enabled="canCreate"
      :pending="configuredDefinitionLoading"
      :missing="configuredDefinitionMissing"
      :connect="openConfiguredDefinition"
      :prepare-enabled="canPrepareRegistration"
      :prepare="openRegistration"
    />

    <ProblemNotice
      v-if="
        localProblem && !createOpen && !authorizationAccount && !revokeAccount
      "
      :problem="localProblem"
    />

    <ProviderRouteDecisionDialog
      v-if="decisionItem && decisionTarget"
      :item="decisionItem"
      :decline="decisionTarget.decline"
      :loading="registrationListLoading"
      @close="decisionTarget = undefined"
      @refresh="routeRegistrations.refresh"
      @decided="acceptDecision"
    />
    <LocalProviderDialog
      v-if="localRegistrationOpen && canAddLocal"
      :busy="registrationSubmitting"
      :problem="registrationSubmitProblem"
      @submit="submitRegistration"
      @close="closeRegistration"
    />
    <ModalDialog
      v-if="localPublication"
      :title="$t('routeReview.local.add')"
      @close="pendingLocal = undefined"
    >
      <p role="status">
        {{
          $t(`providers.registration.requests.states.${localPublication.state}`)
        }}
      </p>
      <p>{{ $t("routeReview.local.waiting") }}</p>
      <template #actions>
        <button type="button" class="button" @click="pendingLocal = undefined">
          {{ $t("common.close") }}
        </button>
        <button
          type="button"
          class="button button--secondary"
          :disabled="registrationListLoading"
          @click="routeRegistrations.refresh"
        >
          {{ $t("providers.registration.requests.refresh") }}
        </button>
      </template>
    </ModalDialog>
    <ProviderRegistrationDialog
      :can-decide="canDecideRoutes"
      v-if="registrationOpen && canPrepareRegistration"
      :initial-model="registrationModel"
      :export-busy="registrationExporting"
      :export-failed="registrationExportFailed"
      :submit-busy="registrationSubmitting"
      :submit-problem="registrationSubmitProblem"
      @close="closeRegistration"
      @export="exportRegistration"
      @submit="submitRegistration"
    />

    <ModalDialog
      v-if="currentOffersAccount && !authorizationAccount"
      :title="
        $t('modelDiscovery.offer.exactTitle', {
          name: currentOffersAccount.name,
        })
      "
      size="lg"
      @close="closeOffers"
    >
      <ProviderModelOffersPanel
        :key="currentOffersAccount.ref"
        :account-ref="currentOffersAccount.ref"
        :definition-key="currentOffersAccount.definitionKey"
        :initial-model-id="modelId"
        :can-verify-account="
          accountAllows(currentOffersAccount, 'REFRESH_AUTHORIZATION')
        "
        :model-probe-available="
          currentOffersDefinition?.modelProbeAvailable === true
        "
        :verification="currentOffersAccount.verification"
        @verify-account="checkAuthorization(currentOffersAccount)"
        @probe-model="probeModel(currentOffersAccount, $event)"
      />
    </ModalDialog>

    <ModalDialog
      v-if="settingsAccount"
      :title="
        $t('providers.accountSettingsTitle', { name: settingsAccount.name })
      "
      size="md"
      @close="settingsAccount = undefined"
    >
      <ProviderAccountConcurrencySettings
        :account="settingsAccount"
        @saved="receiveLifecycleAccount"
      />
    </ModalDialog>

    <ModalDialog
      v-if="createOpen"
      :title="$t(localCreate ? 'routeReview.local.add' : 'providers.create')"
      :busy="busyRefs.includes('create')"
      size="md"
      @close="closeCreate"
    >
      <ProblemNotice v-if="localProblem" :problem="localProblem" />
      <div class="provider-form">
        <label v-if="!localCreate" class="field">
          <span>{{ $t("common.name") }}</span>
          <input
            :id="createNameId"
            v-model="createForm.name"
            name="provider-account-name"
            :disabled="
              Boolean(lockedRegistration) && busyRefs.includes('create')
            "
            data-dialog-initial-focus
            maxlength="160"
            autocomplete="off"
          />
        </label>
        <div class="field">
          <span>{{ $t("providers.definition") }}</span>
          <template v-if="lockedRegistration">
            <strong>{{ lockedRegistration.definition.name }}</strong>
            <small class="muted provider-registration-key">{{
              lockedRegistration.definition.key
            }}</small>
          </template>
          <AsyncEntityPicker
            v-else
            :model-value="createForm.definitionKey || null"
            :selected="selectedDefinition"
            :load-page="searchDefinitions"
            :trigger-label="$t('providers.definition')"
            :search-placeholder="$t('providers.findDefinition')"
            :disabled="busyRefs.includes('create')"
            @select="chosenDefinition = $event"
            @update:model-value="chooseDefinition"
          />
        </div>
        <template v-if="localCreate && canAddLocal">
          <p v-if="localEndpoint" class="provider-registration-key">
            {{ localEndpoint }}
          </p>
          <p class="safe-warning" role="alert">
            {{ $t("routeReview.local.warning") }}
          </p>
          <label class="field">
            <span>{{ $t("routeReview.local.apiKey") }}</span>
            <input
              v-model="apiKey"
              type="password"
              maxlength="16384"
              autocomplete="off"
              spellcheck="false"
              name="local-provider-key"
              data-dialog-initial-focus
              :disabled="busyRefs.includes('create')"
              @keydown.enter.prevent="createAccount"
            />
            <small>{{ $t("routeReview.local.safety") }}</small>
          </label>
        </template>
      </div>
      <template #actions>
        <button
          class="button"
          type="button"
          :disabled="busyRefs.includes('create')"
          @click="closeCreate"
        >
          {{ $t("common.cancel") }}
        </button>
        <button
          class="button button--primary"
          type="button"
          :disabled="
            (localCreate
              ? !apiKey.trim() || !canAddLocal
              : !createForm.name.trim()) ||
            !createForm.definitionKey ||
            busyRefs.includes('create')
          "
          @click="createAccount"
        >
          {{ $t(localCreate ? "routeReview.local.connect" : "common.create") }}
        </button>
      </template>
    </ModalDialog>

    <ModalDialog
      v-if="authorizationAccount"
      :title="
        $t('providers.authorizationTitle', { name: authorizationAccount.name })
      "
      :busy="busyRefs.includes(authorizationAccount.ref)"
      size="lg"
      @close="closeAuthorization"
    >
      <ProblemNotice
        v-if="localProblem || problem"
        :problem="localProblem ?? problem"
      />
      <ProviderLifecycleRecovery
        :account="authorizationAccount"
        :command-pending="busyRefs.includes(authorizationAccount.ref)"
        @pending="authorizationRecoveryPending = $event"
        @recovered="recovered"
      />
      <section
        v-if="authorizationAccount.verification"
        class="provider-verification"
        role="status"
      >
        <strong>{{ $t("providerLifecycle.verification") }}</strong>
        <p>
          {{
            $t(
              `providerLifecycle.reasons.${authorizationAccount.verification.safeReason}`,
            )
          }}
        </p>
        <p v-if="authorizationAccount.verification.modelId">
          {{
            $t("providerLifecycle.modelProbeScope", {
              model: authorizationAccount.verification.modelId,
            })
          }}
        </p>
        <p v-else>{{ $t("providerLifecycle.verificationScope") }}</p>
        <span
          >{{ $t("providerLifecycle.requested") }}:
          <time :datetime="authorizationAccount.verification.requestedAt">{{
            authorizationAccount.verification.requestedAt
          }}</time></span
        >
        <span v-if="authorizationAccount.verification.completedAt"
          >{{ $t("providerLifecycle.completed") }}:
          <time :datetime="authorizationAccount.verification.completedAt">{{
            authorizationAccount.verification.completedAt
          }}</time></span
        >
      </section>
      <fieldset
        class="authorization-boundary"
        :disabled="
          authorizationRecoveryPending ||
          busyRefs.includes(authorizationAccount.ref)
        "
      >
        <div class="authorization-dialog">
          <div
            class="authorization-methods"
            v-section-tabs="authorizationMethod"
            role="tablist"
            :aria-label="$t('providers.authorizationMethod')"
          >
            <button
              v-for="method in authorizationMethods"
              :key="method"
              class="button"
              :class="{ 'button--primary': authorizationMethod === method }"
              type="button"
              role="tab"
              :aria-selected="authorizationMethod === method"
              :disabled="busyRefs.includes(authorizationAccount.ref)"
              @click="authorizationMethod = method"
            >
              <Smartphone
                v-if="method === 'DEVICE_CODE'"
                :size="16"
                aria-hidden="true"
              />
              <KeyRound v-else :size="16" aria-hidden="true" />
              {{ $t(`providers.methods.${method}`) }}
            </button>
          </div>

          <section
            v-if="authorizationMethod === 'DEVICE_CODE'"
            class="authorization-panel"
          >
            <template v-if="isPendingDeviceAuthorization(authorizationAccount)">
              <a
                v-if="
                  safeVerificationUri(
                    authorizationAccount.authorization?.verificationUri,
                  )
                "
                class="button button--primary"
                :href="
                  safeVerificationUri(
                    authorizationAccount.authorization?.verificationUri,
                  ) ?? undefined
                "
                target="_blank"
                rel="noopener noreferrer"
                >{{ $t("providers.openVerification") }}</a
              >
              <div class="device-code">
                <span>{{ $t("providers.userCode") }}</span>
                <code>{{ authorizationAccount.authorization?.userCode }}</code>
                <button
                  class="icon-button"
                  type="button"
                  :aria-label="$t('providers.copyCode')"
                  @click="copyUserCode"
                >
                  <Copy :size="17" aria-hidden="true" />
                </button>
              </div>
              <p
                v-if="authorizationAccount.authorization?.expiresAt"
                class="muted"
              >
                {{
                  $t("providers.expiresAt", {
                    value: new Date(
                      authorizationAccount.authorization.expiresAt,
                    ).toLocaleString(),
                  })
                }}
              </p>
              <p
                v-if="pollingRefs.includes(authorizationAccount.ref)"
                role="status"
                class="polling-state"
              >
                <LoaderCircle class="spin" :size="17" aria-hidden="true" />{{
                  $t("providers.waitingAuthorization")
                }}
              </p>
              <button
                v-if="
                  accountAllows(authorizationAccount, 'REFRESH_AUTHORIZATION')
                "
                class="button"
                type="button"
                :disabled="busyRefs.includes(authorizationAccount.ref)"
                @click="refreshAuthorization"
              >
                {{ $t("providers.checkAuthorization") }}
              </button>
            </template>
            <template
              v-else-if="
                authorizationAccount.authorization?.state === 'AUTHORIZED'
              "
            >
              <Check :size="24" aria-hidden="true" />
              <strong>{{ $t("providers.authorized") }}</strong>
              <button
                v-if="
                  accountAllows(authorizationAccount, 'REFRESH_AUTHORIZATION')
                "
                class="button"
                :disabled="busyRefs.includes(authorizationAccount.ref)"
                @click="refreshAuthorization"
              >
                <RefreshCw :size="16" />{{ $t("providers.checkAuthorization") }}
              </button>
              <button
                v-if="
                  accountAllows(authorizationAccount, 'CONFIGURE_CREDENTIAL')
                "
                class="button"
                :disabled="busyRefs.includes(authorizationAccount.ref)"
                @click="reauthorize"
              >
                {{ $t("providers.reauthorize") }}
              </button>
            </template>
            <template v-else>
              <button
                v-if="
                  accountAllows(authorizationAccount, 'REFRESH_AUTHORIZATION')
                "
                class="button"
                :disabled="busyRefs.includes(authorizationAccount.ref)"
                @click="refreshAuthorization"
              >
                <RefreshCw :size="16" />{{ $t("providers.checkAuthorization") }}
              </button>
              <button
                class="button button--primary"
                type="button"
                :disabled="
                  busyRefs.includes(authorizationAccount.ref) ||
                  !accountAllows(authorizationAccount, 'CONFIGURE_CREDENTIAL')
                "
                @click="startDevice"
              >
                {{ $t("providers.startDevice") }}
              </button>
            </template>
          </section>

          <section v-else class="authorization-panel">
            <button
              v-if="
                !localAuthorization &&
                accountAllows(authorizationAccount, 'REFRESH_AUTHORIZATION')
              "
              class="button"
              type="button"
              :disabled="
                busyRefs.includes(authorizationAccount.ref) ||
                authorizationRecoveryPending
              "
              @click="refreshAuthorization"
            >
              <RefreshCw :size="16" />{{ $t("providers.checkAuthorization") }}
            </button>
            <template
              v-if="
                authorizationAccount.state === 'AUTHORIZED' && !replacingApiKey
              "
            >
              <Check :size="24" aria-hidden="true" />
              <strong>{{
                $t(
                  localAuthorization
                    ? "routeReview.local.saved"
                    : "providers.authorized",
                )
              }}</strong>
              <button
                v-if="
                  accountAllows(authorizationAccount, 'CONFIGURE_CREDENTIAL')
                "
                class="button"
                :disabled="busyRefs.includes(authorizationAccount.ref)"
                @click="replacingApiKey = true"
              >
                <KeyRound :size="16" />{{ $t("providers.reauthorize") }}
              </button>
            </template>
            <form v-else class="provider-form" @submit.prevent="submitApiKey">
              <p v-if="localAuthorization" role="alert" class="safe-warning">
                {{ $t("routeReview.local.warning") }}
              </p>
              <label v-if="canEnterKey" class="field">
                <span>{{
                  $t(
                    localAuthorization
                      ? "routeReview.local.apiKey"
                      : "providers.apiKey",
                  )
                }}</span>
                <input
                  :id="apiKeyId"
                  v-model="apiKey"
                  name="provider-account-api-key"
                  type="password"
                  maxlength="16384"
                  autocomplete="off"
                  spellcheck="false"
                  :placeholder="$t('providers.apiKeyPlaceholder')"
                />
                <small>{{
                  $t(
                    localAuthorization
                      ? "routeReview.local.safety"
                      : "providers.apiKeySafety",
                  )
                }}</small>
              </label>
              <button
                class="button button--primary"
                type="submit"
                :disabled="
                  !apiKey ||
                  !canEnterKey ||
                  busyRefs.includes(authorizationAccount.ref)
                "
              >
                {{
                  $t(
                    localAuthorization
                      ? "routeReview.local.connect"
                      : "providers.authorizeApiKey",
                  )
                }}
              </button>
            </form>
            <LocalProviderModels
              v-if="
                localAuthorization &&
                canAddLocal &&
                authorizationAccount.state === 'AUTHORIZED' &&
                !replacingApiKey
              "
              :key="authorizationAccount.ref"
              :account="authorizationAccount"
              :checking="
                authorizationRecoveryPending ||
                busyRefs.includes(authorizationAccount.ref)
              "
              :can-probe="authorizationDefinition?.modelProbeAvailable === true"
              @refresh="refreshLocalModels"
              @probe="verifyLocalModel"
            />
          </section>
          <div
            v-if="authorizationAccount.authorization?.state === 'FAILED'"
            class="safe-warning"
            role="alert"
          >
            <CircleAlert :size="18" aria-hidden="true" />{{
              $t("providers.authorizationFailed")
            }}
          </div>
        </div>
      </fieldset>
      <template #actions>
        <button
          class="button"
          type="button"
          :disabled="busyRefs.includes(authorizationAccount.ref)"
          @click="closeAuthorization"
        >
          {{ $t("common.close") }}
        </button>
        <button
          v-if="accountAllows(authorizationAccount, 'DELETE')"
          class="button button--danger"
          :disabled="busyRefs.includes(authorizationAccount.ref)"
          @click="requestDelete(authorizationAccount)"
        >
          <Trash2 :size="16" />{{ $t("common.delete") }}
        </button>
      </template>
    </ModalDialog>

    <ModalDialog
      v-if="impactAccount"
      :title="$t('providerLifecycle.title')"
      size="lg"
      @close="impactAccount = undefined"
    >
      <ProviderAccountLifecyclePanel
        :account="impactAccount"
        @updated="receiveLifecycleAccount"
        @unavailable="
          store.accounts = store.accounts.filter((item) => item.ref !== $event)
        "
      />
    </ModalDialog>

    <ModalDialog
      v-if="revokeAccount"
      :title="$t('providers.revokeTitle')"
      :busy="busyRefs.includes(revokeAccount.ref)"
      size="sm"
      @close="revokeAccount = undefined"
    >
      <ProblemNotice v-if="localProblem" :problem="localProblem" />
      <p>
        {{ $t("providers.revokeConfirmation", { name: revokeAccount.name }) }}
      </p>
      <template #actions>
        <button
          class="button"
          type="button"
          :disabled="busyRefs.includes(revokeAccount.ref)"
          @click="revokeAccount = undefined"
        >
          {{ $t("common.cancel") }}
        </button>
        <button
          class="button button--danger"
          type="button"
          :disabled="busyRefs.includes(revokeAccount.ref)"
          @click="confirmRevoke"
        >
          <ShieldOff :size="16" aria-hidden="true" />{{
            $t("providers.revoke")
          }}
        </button>
      </template>
    </ModalDialog>
  </section>
</template>

<style scoped>
/* Перестроение результата проверки не должно смещать кнопки под указателем. */
.providers-workspace :deep(.modal__body:has(.local-models)) {
  overflow-anchor: none;
}
.provider-registration-key {
  overflow-wrap: anywhere;
}

.authorization-boundary {
  border: 0;
  padding: 0;
  min-width: 0;
}
.provider-verification {
  display: grid;
  gap: 8px;
  min-width: 0;
  overflow-wrap: anywhere;
}
.providers-workspace {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  min-width: 0;
  gap: 16px;
}
.providers-workspace > * {
  min-width: 0;
}
.providers-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.providers-toolbar__search {
  display: flex;
  min-width: 240px;
  flex: 1;
  align-items: center;
  gap: 8px;
}
.providers-toolbar__search input {
  min-width: 0;
  flex: 1;
}
.provider-readiness {
  min-width: 0;
  overflow-x: auto;
}
.provider-readiness__table,
.provider-account-list__table {
  width: 100%;
  border-collapse: collapse;
  table-layout: fixed;
  border: 1px solid var(--border);
  background: var(--surface);
}
.provider-readiness__table {
  min-width: 720px;
}
.provider-readiness__table th:first-child {
  width: 42%;
}
.provider-readiness__table th:nth-child(2) {
  width: 18%;
}
.provider-readiness__table th:last-child {
  width: 40%;
}
.provider-readiness__table th,
.provider-readiness__table td,
.provider-account-list__table th,
.provider-account-list__table td {
  padding: 10px 12px;
  text-align: left;
  vertical-align: middle;
}
.provider-readiness__table th,
.provider-account-list__table th {
  color: var(--muted);
  font-size: 0.72rem;
  font-weight: 600;
}
.provider-readiness__table tbody tr + tr,
.provider-account-list__table tbody tr + tr {
  border-top: 1px solid var(--border);
}
.provider-readiness__table td:first-child small {
  display: block;
  margin-top: 3px;
  color: var(--muted);
  overflow-wrap: anywhere;
}
.provider-readiness ul {
  margin: 0;
  padding-left: 16px;
}
.provider-account-list {
  min-width: 0;
  max-height: 1000px;
  overflow: auto;
}
.provider-account-list__table {
  min-width: 1120px;
}
.provider-account-list__table th:first-child {
  width: 20%;
}
.provider-account-list__table th:nth-child(2) {
  width: 13%;
}
.provider-account-list__table th:nth-child(3) {
  width: 14%;
}
.provider-account-list__table th:nth-child(4) {
  width: 15%;
}
.provider-account-list__table th:nth-child(5) {
  width: 25%;
}
.provider-account-list__table th:last-child {
  width: 13%;
}
.provider-speech-setup {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 12px 14px;
  border: 1px solid var(--border);
  border-radius: 7px;
  background: var(--panel);
}
.provider-speech-setup p {
  margin: 0;
}
.provider-account-list--expanded {
  max-height: max(180px, calc(100dvh - 230px));
}
.provider-account-row__identity {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: 10px;
}
.provider-account-row__identity > div {
  display: grid;
  gap: 3px;
  min-width: 0;
}
.provider-account-row__identity strong,
.provider-account-row__identity small {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.provider-account-row__identity small {
  color: var(--muted);
  font-size: 0.8rem;
}
.provider-account-row__icon {
  display: grid;
  width: 34px;
  height: 34px;
  flex: 0 0 auto;
  place-items: center;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--panel);
  color: var(--accent-strong);
}
.provider-account-row td {
  overflow-wrap: anywhere;
  font-size: 0.82rem;
}
.provider-account-row td small {
  display: block;
  margin-top: 3px;
  color: var(--muted);
}
.provider-account-row__actions {
  display: flex;
  justify-content: flex-end;
  gap: 2px;
  flex-wrap: wrap;
}
.provider-account-row__actions .icon-button--danger {
  color: var(--danger);
}
.provider-form,
.authorization-dialog,
.authorization-panel {
  display: grid;
  gap: 14px;
}
.authorization-methods {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}
.authorization-panel {
  padding: 16px;
  border: 1px solid var(--border);
  border-radius: 7px;
  background: var(--surface);
}
.authorization-panel > p {
  margin: 0;
}
.device-code {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: center;
  gap: 8px;
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--panel);
}
.device-code span {
  grid-column: 1 / -1;
  color: var(--muted);
  font-size: 0.78rem;
}
.device-code code {
  overflow-wrap: anywhere;
  font-size: 1.2rem;
  font-weight: 700;
}
.polling-state,
.safe-warning {
  display: flex;
  align-items: center;
  gap: 8px;
}
.safe-warning {
  padding: 10px;
  border: 1px solid var(--warning);
  border-radius: 6px;
  color: var(--warning);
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
  .provider-speech-setup {
    align-items: stretch;
    flex-direction: column;
  }
  .authorization-methods {
    align-items: stretch;
    flex-direction: column;
  }
  .providers-toolbar__search {
    min-width: 0;
    flex-basis: 100%;
  }
  .providers-toolbar > .button {
    min-width: 0;
    max-width: 100%;
    flex: 1 1 auto;
    white-space: normal;
  }
}
@container settings-list (width < 1120px) {
  .provider-account-row__identity strong,
  .provider-account-row__identity small {
    white-space: normal;
    overflow-wrap: anywhere;
  }
}
</style>
