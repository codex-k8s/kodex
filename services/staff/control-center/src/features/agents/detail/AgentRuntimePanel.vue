<script setup lang="ts">
import { KeyRound, Save, ShieldCheck } from "@lucide/vue";
import { computed, onBeforeUnmount, reactive, ref, useId, watch } from "vue";
import { useI18n } from "vue-i18n";
import { useRoute } from "vue-router";
import { usePlatformStore } from "@/features/platform/store";

import CodeEditorSurface from "@/features/agents/detail/CodeEditorSurface.vue";
import {
  localOptionPage,
  runtimeProfileOptions,
  selectedOrUnavailable,
} from "./runtime-options";
import AgentAlternativeModelAccount from "./AgentAlternativeModelAccount.vue";
import OverlayExecutionPreferences from "./OverlayExecutionPreferences.vue";
import OverlayHistoryPanel from "./OverlayHistoryPanel.vue";
import { restoreOverlayRevision } from "./overlay-history";
import { agentDetailCopy } from "@/features/agents/detail/copy";
import { ProviderAccountSelector } from "@/features/providers";
import ProviderModelSelector from "@/features/providers/ProviderModelSelector.vue";
import { orderedReasoningEfforts } from "@/features/providers/catalog-presentation";
import { usageContextKey } from "@/features/providers/usage";
import type { ModelSelection } from "@/features/providers/model-catalog";
import {
  pinnedRuntimeInput,
  runtimeCandidates,
  type RuntimeForm,
} from "./runtime-input";
import {
  changeOverlayEffort,
  overlayCompletions,
  overlayEffort,
  overlayHover,
} from "./overlay-editor";
import type {
  CodeEditorCompletionProvider,
  CodeEditorHoverProvider,
} from "./code-editor";
import {
  readyRuntimes,
  runtimeModels,
  runtimeProviders,
  runtimeRefForSelection,
  runtimeSelectionByRef,
  type ApplyBoundary,
} from "@/features/agents/detail/model";
import {
  changeOverlay as changeRuntimeOverlay,
  loadAgentRuntime,
  loadRuntimeCatalog,
  saveAgentRuntime,
  saveOverlayDraft,
} from "@/features/agents/detail/runtime-api";
import type {
  AgentRuntimeConfigurationView,
  ProviderAccountCandidate,
  ProviderAccountCandidateInput,
  RuntimeSelection,
} from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { useServerMessage } from "@/shared/ui/server-message";
import AsyncState from "@/shared/ui/AsyncState.vue";
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import type {
  AsyncEntityOption,
  AsyncEntityOptionPage,
} from "@/shared/ui/async-entity-picker";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { useUnsavedChanges } from "@/shared/ui/unsaved-changes";
import AgentModelTest from "./AgentModelTest.vue";

const props = withDefaults(
  defineProps<{
    agentRef: string;
    canEdit: boolean;
    testProjectRef?: string;
    testAgentReady?: boolean;
    advancedCollapsed?: boolean;
  }>(),
  { advancedCollapsed: false },
);
const emit = defineEmits<{
  "runtime-saved": [];
  "apply-state": [
    state: "APPLIED" | "DRAFT" | "RUNNING" | "FAILED",
    scope: string,
    boundary: ApplyBoundary,
  ];
}>();

const { locale, t } = useI18n();
const route = useRoute();
const platform = usePlatformStore();
const managesSharedAccounts = computed(() =>
  ["OWNER", "ADMINISTRATOR"].includes(platform.bootstrap?.platformRole ?? ""),
);
const serverMessage = useServerMessage();
const copy = computed(() => agentDetailCopy(locale.value));
const view = ref<AgentRuntimeConfigurationView>();
const canEditRuntime = computed(
  () =>
    props.canEdit &&
    (managesSharedAccounts.value ||
      !view.value?.configuration.providerPolicy.accountCandidates.some(
        (candidate) => candidate.selectionMode !== undefined,
      )),
);
const runtimes = ref<RuntimeSelection[]>([]);
const loading = ref(false);
const busy = ref(false);
const problem = ref<AppProblem>();
const overlayContent = ref("");
let generation = 0;
let readController: AbortController | undefined;
const modelAvailable = ref(false);
const providerSubmissionAllowed = ref(false);
const modelSelection = ref<ModelSelection>();
const providerAccountEligibility = ref<"CONNECTING" | "READY" | "UNAVAILABLE">(
  "CONNECTING",
);
const form = reactive<RuntimeForm>({
  runtimeProfileRef: "",
  model: "",
  providerPolicyMode: "FIXED",
  providerAccounts: [],
});
type ExtraRoute = {
  key: number;
  form: RuntimeForm;
  mode: "AUTO" | "BOTH" | "MANUAL";
  candidate?: ProviderAccountCandidateInput;
};
let routeKey = 0;
const extras = ref<ExtraRoute[]>([]);
const primarySelectable = ref(false);
const alternativeAccountDuplicate = computed(() => {
  const keys = [form, ...extras.value.map((row) => row.form)].flatMap((route) =>
    route.providerAccounts.map((account) =>
      JSON.stringify([account.accountRef, route.model]),
    ),
  );
  return new Set(keys).size !== keys.length;
});
const alternativeReady = computed(
  () =>
    form.providerPolicyMode !== "FIXED" ||
    (!alternativeAccountDuplicate.value &&
      extras.value.every((row) => row.candidate)),
);
const providerPolicyModes = [
  "FIXED",
  "LEAST_USED",
  "WEIGHTED",
  "PERSONAL",
] as const;
type ProviderPolicyMode = (typeof providerPolicyModes)[number];
const reasoningEffortId = useId();
const providerPolicyModeId = useId();
const personalPolicy = computed(() => form.providerPolicyMode === "PERSONAL");
const runtimeAccountReady = computed(() =>
  personalPolicy.value
    ? Boolean(form.model.trim())
    : modelAvailable.value &&
      form.providerAccounts.length > 0 &&
      providerSubmissionAllowed.value,
);

function isProviderPolicyMode(value: string): value is ProviderPolicyMode {
  return providerPolicyModes.some((mode) => mode === value);
}

const availableRuntimes = computed(() => readyRuntimes(runtimes.value));
const selectedRuntime = computed(() =>
  runtimeSelectionByRef(runtimes.value, form.runtimeProfileRef),
);
const providers = computed(() => runtimeProviders(availableRuntimes.value));
const selectedProvider = computed(
  () =>
    selectedRuntime.value?.provider ?? view.value?.configuration.provider ?? "",
);
const matchingRuntimes = computed(() =>
  availableRuntimes.value.filter(
    (runtime) => runtime.provider === selectedProvider.value,
  ),
);
const providerOptions = computed<AsyncEntityOption[]>(() =>
  providers.value.map((provider) => {
    const profiles = availableRuntimes.value.filter(
      (runtime) => runtime.provider === provider,
    );
    const models = runtimeModels(profiles, provider);
    const description = `${copy.value.runtime.providerModels}: ${models.join(", ")}`;
    const meta = `${copy.value.runtime.providerProfiles}: ${String(profiles.length)}`;
    return {
      ref: provider,
      title: provider,
      description,
      meta,
      tooltip: `${description} · ${meta}`,
    };
  }),
);
const runtimeOptions = computed(() =>
  runtimeProfileOptions(matchingRuntimes.value),
);
const selectedProviderOption = computed(() =>
  selectedOrUnavailable(
    selectedProvider.value,
    providerOptions.value,
    copy.value.runtime.unavailableSelection,
  ),
);
const selectedRuntimeOption = computed(() =>
  selectedOrUnavailable(
    form.runtimeProfileRef,
    runtimeOptions.value,
    copy.value.runtime.unavailableSelection,
  ),
);
function sameRoute(left: RuntimeForm, right: RuntimeForm): boolean {
  return (
    left.runtimeProfileRef === right.runtimeProfileRef &&
    left.model === right.model &&
    left.providerPolicyMode === right.providerPolicyMode &&
    left.providerAccounts.length === right.providerAccounts.length &&
    left.providerAccounts.every(({ accountRef, weight }, index) => {
      const account = right.providerAccounts[index];
      return account?.accountRef === accountRef && account.weight === weight;
    })
  );
}

const runtimeDirty = computed(() => {
  const current = view.value?.configuration;
  if (!current) return false;
  const accounts = current.providerPolicy.accountCandidates;
  if (
    !sameRoute(form, {
      runtimeProfileRef: current.runtimeProfileRef,
      model: current.model,
      providerPolicyMode: current.providerPolicy.mode,
      providerAccounts: accounts.filter((item) => !item.runtimeProfileRef),
    })
  )
    return true;
  if (form.providerPolicyMode !== "FIXED") return false;
  const saved = savedAlternatives(accounts);
  return (
    primarySelectable.value !== (accounts[0]?.selectionMode === "BOTH") ||
    extras.value.length !== saved.length ||
    extras.value.some(({ form, mode }, index) => {
      const route = saved[index];
      return !route || mode !== route.mode || !sameRoute(form, route.form);
    })
  );
});
function pinsDiffer(
  saved: ProviderAccountCandidate,
  latest: Pick<
    ProviderAccountCandidate,
    "catalogRevision" | "catalogDigest" | "providerDefinitionKey"
  >,
): boolean {
  return (
    saved.catalogRevision !== latest.catalogRevision ||
    saved.catalogDigest !== latest.catalogDigest ||
    saved.providerDefinitionKey !== latest.providerDefinitionKey
  );
}

const catalogPinsChanged = computed(() => {
  const current = view.value?.configuration;
  const selection = modelSelection.value;
  if (
    !current ||
    !selection ||
    runtimeDirty.value ||
    selection.model !== form.model ||
    selection.providerDefinitionKey !== selectedProvider.value ||
    selection.accounts.length !== form.providerAccounts.length
  )
    return false;
  const accounts = current.providerPolicy.accountCandidates;
  const alternatives = accounts.filter(
    (item) => item.runtimeProfileRef && item.model,
  );
  const primaryChanged = accounts.some((candidate) => {
    if (candidate.runtimeProfileRef) return false;
    const latest = selection.accounts.find(
      (account) => account.accountRef === candidate.accountRef,
    );
    return latest && pinsDiffer(candidate, latest);
  });
  return (
    primaryChanged ||
    extras.value.some(({ candidate }, index) => {
      const saved = alternatives[index];
      return (
        saved &&
        candidate &&
        saved.accountRef === candidate.accountRef &&
        saved.runtimeProfileRef === candidate.runtimeProfileRef &&
        saved.model === candidate.model &&
        pinsDiffer(saved, candidate)
      );
    })
  );
});
const overlayDirty = computed(
  () =>
    Boolean(view.value) &&
    overlayContent.value !==
      (view.value?.draftOverlay?.content ??
        view.value?.publishedOverlay.content),
);
const overlayState = computed(
  () =>
    view.value?.draftOverlay?.state ??
    view.value?.publishedOverlay.state ??
    "UNAVAILABLE",
);
const overlayPublicationAvailable = computed(() => {
  const current = view.value;
  const draft = current?.draftOverlay;
  return (
    draft?.state === "VALID" &&
    draft.schemaRevision === current?.overlaySchema.revision &&
    draft.schemaDigest === current?.overlaySchema.digest &&
    !draft.diagnostics?.length
  );
});
const overlayValidation = computed(() =>
  overlayDirty.value || view.value?.draftOverlay?.diagnostics?.length
    ? []
    : (view.value?.draftOverlay?.validationMessages ?? []).map((value) =>
        value === "CONFIG_OVERLAY_INVALID_OR_PROTECTED"
          ? t("runtimeOverlay.invalid")
          : serverMessage(value),
      ),
);
const overlayDiagnostics = computed(() =>
  overlayDirty.value
    ? []
    : (view.value?.draftOverlay?.diagnostics ?? []).map((item) => ({
        line: item.line,
        column: item.column,
        message: `${t(`runtimeOverlay.diagnostics.${item.code}`)}${item.key ? ` · ${item.key}` : ""}${item.line > 0 ? ` · ${t("runtimeOverlay.location", { line: item.line, column: item.column })}` : ""}`,
      })),
);
const effortField = computed(() =>
  view.value?.overlaySchema.fields.find(
    (item) => item.key === "model_reasoning_effort",
  ),
);
const selectedEffort = computed(() =>
  view.value
    ? overlayEffort(overlayContent.value, view.value.overlaySchema)
    : undefined,
);
const providerUsageContext = computed(() => ({
  purpose: "CONFIGURE" as const,
  agentRef: props.agentRef,
  runtimeProfileRef: form.runtimeProfileRef,
  providerDefinitionKey: selectedProvider.value,
  model: form.model,
  reasoningEffort:
    view.value && form.model
      ? overlayEffort(
          view.value.publishedOverlay.content,
          view.value.overlaySchema,
        )
      : undefined,
}));
watch(
  () => usageContextKey(providerUsageContext.value),
  () => {
    providerSubmissionAllowed.value = false;
  },
  { flush: "sync" },
);
watch(
  () => form.providerAccounts.map((item) => item.accountRef).join("|"),
  () => {
    providerSubmissionAllowed.value = false;
  },
  { flush: "sync" },
);
const effortOptions = computed(() =>
  orderedReasoningEfforts(effortField.value?.allowedValues ?? []),
);
function chooseEffort(event: Event): void {
  if (
    !canEditRuntime.value ||
    busy.value ||
    !view.value ||
    !(event.target instanceof HTMLSelectElement)
  )
    return;
  try {
    updateOverlay(
      changeOverlayEffort(
        overlayContent.value,
        view.value.overlaySchema,
        event.target.value,
      ),
    );
  } catch {
    problem.value = asProblem(
      new Error(t("runtimeOverlay.repairBeforeEffort")),
    );
  }
}
const overlayCompletionProvider = computed<CodeEditorCompletionProvider>(() => {
  const schema = view.value?.overlaySchema;
  return (query, signal, context) => {
    signal.throwIfAborted();
    return Promise.resolve(
      schema ? overlayCompletions(schema, query, context) : [],
    );
  };
});
const overlayHoverProvider = computed<CodeEditorHoverProvider>(() => {
  const schema = view.value?.overlaySchema;
  return (content, position) =>
    schema ? overlayHover(schema, content, position) : undefined;
});
useUnsavedChanges(
  computed(() => busy.value || runtimeDirty.value || overlayDirty.value),
  () => t("managed.discard"),
);

function notify(state: "APPLIED" | "DRAFT" | "RUNNING" | "FAILED"): void {
  emit("apply-state", state, copy.value.runtime.title, "next-turn");
}

function savedAlternatives(
  accounts: readonly ProviderAccountCandidate[],
): Pick<ExtraRoute, "form" | "mode">[] {
  return accounts.flatMap((candidate) => {
    if (!candidate.runtimeProfileRef || !candidate.model) return [];
    return [
      {
        mode: candidate.selectionMode ?? "AUTO",
        form: {
          runtimeProfileRef: candidate.runtimeProfileRef,
          model: candidate.model,
          providerPolicyMode: "FIXED",
          providerAccounts: runtimeCandidates([candidate]),
        },
      },
    ];
  });
}

function sync(preserveRuntime = false, preserveOverlay = false): void {
  const value = view.value;
  if (!value) return;
  if (!preserveRuntime) {
    form.runtimeProfileRef = value.configuration.runtimeProfileRef;
    form.model = value.configuration.model;
    form.providerPolicyMode = value.configuration.providerPolicy.mode;
    const accounts = value.configuration.providerPolicy.accountCandidates;
    form.providerAccounts = runtimeCandidates(
      accounts.filter((item) => !item.runtimeProfileRef),
    );
    primarySelectable.value = accounts[0]?.selectionMode === "BOTH";
    extras.value = savedAlternatives(accounts).map((route) => ({
      ...route,
      key: ++routeKey,
    }));
  }
  if (!preserveOverlay)
    overlayContent.value =
      value.draftOverlay?.content ?? value.publishedOverlay.content;
  notify(runtimeDirty.value || overlayDirty.value ? "DRAFT" : "APPLIED");
}

function loadProviderPage(
  query: string,
  cursor?: string,
  _signal?: AbortSignal,
  pageSize = 20,
): Promise<AsyncEntityOptionPage> {
  return Promise.resolve(
    localOptionPage(providerOptions.value, query, cursor, pageSize),
  );
}

function loadRuntimePage(
  query: string,
  cursor?: string,
  _signal?: AbortSignal,
  pageSize = 20,
): Promise<AsyncEntityOptionPage> {
  return Promise.resolve(
    localOptionPage(runtimeOptions.value, query, cursor, pageSize),
  );
}

function pickerValue(
  value: string | null | readonly string[],
): string | undefined {
  return typeof value === "string" ? value : undefined;
}

function chooseProvider(value: string | null | readonly string[]): void {
  if (busy.value || !canEditRuntime.value) return;
  const provider = pickerValue(value);
  if (!provider) return;
  const previousProvider = selectedProvider.value;
  const runtimeRef = runtimeRefForSelection(availableRuntimes.value, provider);
  const selected = availableRuntimes.value.find(
    (item) => item.ref === runtimeRef,
  );
  if (!selected) return;
  form.runtimeProfileRef = selected.ref;
  form.model = selected.model;
  if (provider !== previousProvider) form.providerAccounts = [];
  notify(runtimeDirty.value ? "DRAFT" : "APPLIED");
}

function chooseModel(value: string | null | readonly string[]): void {
  if (busy.value || !canEditRuntime.value) return;
  const model = pickerValue(value);
  if (!model || !selectedRuntime.value) return;
  form.model = model;
  notify(runtimeDirty.value ? "DRAFT" : "APPLIED");
}

function chooseRuntime(value: string | null | readonly string[]): void {
  if (busy.value || !canEditRuntime.value) return;
  const runtimeRef = pickerValue(value);
  const selected = availableRuntimes.value.find(
    (item) => item.ref === runtimeRef,
  );
  if (!selected) return;
  form.runtimeProfileRef = selected.ref;
  if (!form.model) form.model = selected.model;
  notify(runtimeDirty.value ? "DRAFT" : "APPLIED");
}

function chooseProviderPolicy(event: Event): void {
  if (busy.value || !canEditRuntime.value) return;
  const target = event.currentTarget;
  const value = target instanceof HTMLSelectElement ? target.value : undefined;
  if (!value || !isProviderPolicyMode(value)) return;
  form.providerPolicyMode = value;
  if (value === "PERSONAL") form.providerAccounts = [];
  notify(runtimeDirty.value ? "DRAFT" : "APPLIED");
}

function addAlternative(): void {
  if (
    busy.value ||
    !canEditRuntime.value ||
    form.providerPolicyMode !== "FIXED" ||
    extras.value.length >= 31
  )
    return;
  extras.value.push({
    key: ++routeKey,
    mode: "AUTO",
    form: {
      runtimeProfileRef: form.runtimeProfileRef,
      model: form.model,
      providerPolicyMode: "FIXED",
      providerAccounts: [],
    },
  });
  notify("DRAFT");
}

function editRoute(index: number, offset: -1 | 0 | 1): void {
  const route = extras.value[index];
  if (
    !route ||
    busy.value ||
    !canEditRuntime.value ||
    (offset && !extras.value[index + offset])
  )
    return;
  extras.value.splice(index, 1);
  if (offset) extras.value.splice(index + offset, 0, route);
  notify(runtimeDirty.value ? "DRAFT" : "APPLIED");
}

function updateOverlay(value: string): void {
  if (busy.value || !props.canEdit) return;
  overlayContent.value = value;
  notify(overlayDirty.value ? "DRAFT" : "APPLIED");
}

async function load(): Promise<void> {
  if (busy.value) return;
  readController?.abort();
  const controller = new AbortController();
  readController = controller;
  const current = ++generation;
  loading.value = true;
  problem.value = undefined;
  try {
    const [runtimeView, catalog] = await Promise.all([
      loadAgentRuntime(props.agentRef, controller.signal),
      loadRuntimeCatalog(controller.signal),
    ]);
    if (current !== generation || controller.signal.aborted) return;
    view.value = runtimeView;
    runtimes.value = catalog;
    sync();
  } catch (error) {
    if (current === generation && !controller.signal.aborted)
      problem.value = asProblem(error);
  } finally {
    if (current === generation) loading.value = false;
  }
}

async function execute(
  action: () => Promise<AgentRuntimeConfigurationView>,
  target: "RUNTIME" | "OVERLAY",
): Promise<void> {
  if (busy.value || loading.value || !props.canEdit) return;
  const preserveRuntime = target === "OVERLAY" && runtimeDirty.value;
  const preserveOverlay = target === "RUNTIME" && overlayDirty.value;
  const current = ++generation;
  busy.value = true;
  problem.value = undefined;
  notify("RUNNING");
  try {
    const result = await action();
    if (current !== generation) return;
    view.value = result;
    sync(preserveRuntime, preserveOverlay);
    if (target === "RUNTIME") emit("runtime-saved");
  } catch (error) {
    if (current === generation) {
      problem.value = asProblem(error);
      notify("FAILED");
    }
  } finally {
    if (current === generation) busy.value = false;
  }
}

async function saveRuntime(): Promise<void> {
  const current = view.value;
  if (
    !current ||
    !canEditRuntime.value ||
    (!runtimeDirty.value && !catalogPinsChanged.value) ||
    !runtimeAccountReady.value ||
    !alternativeReady.value
  )
    return;
  await execute(() => {
    const input = personalPolicy.value
      ? { ...form, model: form.model.trim(), providerAccounts: [] }
      : pinnedRuntimeInput(form, modelSelection.value, selectedProvider.value);
    if (input.providerPolicyMode === "FIXED") {
      const primary = input.providerAccounts[0];
      if (primary && primarySelectable.value) primary.selectionMode = "BOTH";
      for (const route of extras.value) {
        if (!route.candidate)
          throw new Error("Missing model catalog selection");
        input.providerAccounts.push({
          ...route.candidate,
          ...(route.mode === "AUTO" ? {} : { selectionMode: route.mode }),
        });
      }
    }
    return saveAgentRuntime(props.agentRef, input, current.agentVersion);
  }, "RUNTIME");
}

async function saveOverlay(): Promise<void> {
  const current = view.value;
  if (!current || !props.canEdit || !overlayDirty.value) return;
  await execute(
    () =>
      saveOverlayDraft(
        props.agentRef,
        overlayContent.value,
        current.agentVersion,
      ),
    "OVERLAY",
  );
}

async function changeOverlay(action: "VALIDATE" | "PUBLISH"): Promise<void> {
  const current = view.value;
  if (!current || !props.canEdit || overlayDirty.value) return;
  if (action === "PUBLISH" && !overlayPublicationAvailable.value) return;
  await execute(
    () => changeRuntimeOverlay(props.agentRef, action, current.agentVersion),
    "OVERLAY",
  );
}

async function restoreOverlay(revisionRef: string): Promise<void> {
  const current = view.value;
  if (!current || overlayDirty.value || !props.canEdit) return;
  await execute(
    () =>
      restoreOverlayRevision(props.agentRef, revisionRef, current.agentVersion),
    "OVERLAY",
  );
}

function reset(): void {
  generation++;
  readController?.abort();
  view.value = undefined;
  overlayContent.value = "";
  busy.value = false;
  loading.value = false;
  problem.value = undefined;
  modelAvailable.value = false;
  modelSelection.value = undefined;
}
watch(
  () => props.agentRef,
  () => {
    reset();
    void load();
  },
  { immediate: true },
);
onBeforeUnmount(reset);
</script>

<template>
  <AsyncState :loading="loading" :problem="problem" @retry="load">
    <div
      v-if="view"
      class="runtime-layout"
      :class="{ 'runtime-layout--compact': advancedCollapsed }"
    >
      <article class="runtime-panel panel">
        <div class="runtime-panel__head">
          <div>
            <h2>{{ copy.runtime.title }}</h2>
            <p>{{ copy.runtime.catalogRef }}</p>
          </div>
          <StatusBadge
            :state="selectedRuntime?.ready ? 'READY' : 'UNAVAILABLE'"
            :label="
              $t(
                selectedRuntime?.ready
                  ? 'providerUsage.profileAvailable'
                  : 'providerUsage.profileUnavailable',
              )
            "
          />
        </div>
        <p v-if="canEdit && !canEditRuntime">
          {{ $t("runtime.choiceManagedByAdmin") }}
        </p>
        <div v-if="canEditRuntime" class="runtime-panel__selectors">
          <label class="field">
            <span>{{ $t("agents.provider") }}</span>
            <AsyncEntityPicker
              :model-value="selectedProvider"
              :selected="selectedProviderOption"
              :load-page="loadProviderPage"
              :placeholder="copy.runtime.chooseProvider"
              :search-placeholder="copy.runtime.searchProvider"
              :clearable="false"
              :disabled="!canEditRuntime || busy || providers.length === 0"
              @update:model-value="chooseProvider"
            />
          </label>
          <div class="field">
            <span>{{ $t("agents.model") }}</span>
            <input
              v-if="personalPolicy"
              v-model="form.model"
              name="personal-provider-model"
              maxlength="128"
              :aria-label="$t('agents.model')"
              :disabled="!canEditRuntime || busy"
            />
            <ProviderModelSelector
              v-else
              :model-value="form.model"
              :definition-key="selectedProvider"
              :account-refs="
                form.providerAccounts.map((account) => account.accountRef)
              "
              :disabled="!canEditRuntime || busy"
              :return-to="route.fullPath"
              @update:model-value="chooseModel"
              @availability-change="modelAvailable = $event"
              @selection-change="modelSelection = $event"
            />
            <div class="field">
              <label :for="reasoningEffortId">{{
                $t("runtimeOverlay.effort")
              }}</label>
              <select
                :id="reasoningEffortId"
                name="agent-runtime-reasoning-effort"
                :aria-label="$t('runtimeOverlay.effort')"
                :value="selectedEffort"
                :disabled="
                  !canEditRuntime ||
                  busy ||
                  selectedEffort === undefined ||
                  !effortField
                "
                @change="chooseEffort"
              >
                <option value="">
                  {{
                    $t("runtimeOverlay.defaultEffort", {
                      value: effortField?.defaultValue || "—",
                    })
                  }}
                </option>
                <option
                  v-if="
                    selectedEffort && !effortOptions.includes(selectedEffort)
                  "
                  :value="selectedEffort"
                  disabled
                >
                  {{ selectedEffort }} · {{ $t("providers.modelUnavailable") }}
                </option>
                <option
                  v-for="effort in effortOptions"
                  :key="effort"
                  :value="effort"
                >
                  {{ effort }}
                </option>
              </select>
              <small>{{ $t("runtimeOverlay.effortCost") }}</small>
              <details class="runtime-effort-help">
                <summary>{{ $t("common.details") }}</summary>
                <p>
                  {{
                    $t("runtimeOverlay.effortHelp", {
                      model: view.configuration.model,
                    })
                  }}
                </p>
              </details>
              <small v-if="selectedEffort === undefined">{{
                $t("runtimeOverlay.repairBeforeEffort")
              }}</small>
            </div>
          </div>
          <label class="field">
            <span>{{ copy.runtime.profile }}</span>
            <AsyncEntityPicker
              :model-value="form.runtimeProfileRef"
              :selected="selectedRuntimeOption"
              :load-page="loadRuntimePage"
              :placeholder="copy.runtime.chooseProfile"
              :search-placeholder="copy.runtime.searchProfile"
              :clearable="false"
              :disabled="
                !canEditRuntime || busy || matchingRuntimes.length === 0
              "
              @update:model-value="chooseRuntime"
            />
          </label>
          <label class="field" :for="providerPolicyModeId">
            <span>{{ $t("runtime.accountPolicy") }}</span>
            <select
              :id="providerPolicyModeId"
              name="agent-runtime-provider-policy"
              :value="form.providerPolicyMode"
              :disabled="!canEditRuntime || busy"
              @change="chooseProviderPolicy"
            >
              <option
                v-for="mode in providerPolicyModes"
                :key="mode"
                :value="mode"
              >
                {{ $t(`runtime.policy.${mode}`) }}
              </option>
            </select>
            <small>{{ $t("runtime.accountPolicyHelp") }}</small>
          </label>
        </div>
        <dl class="runtime-panel__summary">
          <template v-if="!canEditRuntime">
            <div>
              <dt>{{ $t("agents.provider") }}</dt>
              <dd>{{ selectedProvider || $t("common.noData") }}</dd>
            </div>
            <div>
              <dt>{{ $t("agents.model") }}</dt>
              <dd>{{ form.model || $t("common.noData") }}</dd>
            </div>
            <div>
              <dt>{{ copy.runtime.profile }}</dt>
              <dd>{{ selectedRuntime?.name || $t("common.noData") }}</dd>
            </div>
            <div v-if="selectedEffort">
              <dt>{{ $t("runtimeOverlay.effort") }}</dt>
              <dd>{{ selectedEffort }}</dd>
            </div>
          </template>
          <div>
            <dt>
              {{
                $t("common.version", {
                  version: view.configuration.version,
                })
              }}
            </dt>
            <dd class="mono">v{{ view.configuration.version }}</dd>
          </div>
          <div>
            <dt>{{ $t("agents.runtimeRevision") }}</dt>
            <dd class="mono">{{ selectedRuntime?.revision }}</dd>
          </div>
          <div>
            <dt>{{ copy.runtime.accountPolicy }}</dt>
            <dd>{{ form.providerPolicyMode }}</dd>
          </div>
          <div>
            <dt>{{ copy.runtime.accounts }}</dt>
            <dd>{{ form.providerAccounts.length }}</dd>
          </div>
        </dl>
        <AgentModelTest
          v-if="
            testProjectRef &&
            managesSharedAccounts &&
            platform.projects[testProjectRef]?.nextActions.includes(
              'CREATE_RUN',
            )
          "
          :project-ref="testProjectRef"
          :configuration="view.configuration"
          :blocked="
            !testAgentReady ||
            runtimeDirty ||
            overlayDirty ||
            busy ||
            view.environment.currentVersion.tools.length > 0 ||
            view.environment.currentVersion.secretDescriptors.length > 0 ||
            view.environment.currentVersion.policy.managedWorkspace === true ||
            view.environment.currentVersion.policy.kubernetesAccess.kind !==
              'NONE' ||
            view.environment.currentVersion.policy.network.webAccess.mode !==
              'NONE' ||
            view.skillBindings.length > 0 ||
            view.memoryBindings.length > 0
          "
        />
        <section
          v-if="personalPolicy"
          class="runtime-panel__account-capability"
        >
          <p>{{ $t("runtime.personalAccountHelp") }}</p>
          <RouterLink
            class="button"
            :to="{
              name: 'personal-provider-accounts',
              query: {
                returnTo: route.fullPath,
                model: form.model || undefined,
              },
            }"
          >
            <KeyRound :size="16" aria-hidden="true" />
            {{ $t("providers.personalTitle") }}
          </RouterLink>
        </section>
        <section
          v-else-if="canEditRuntime"
          class="runtime-panel__account-capability"
        >
          <div class="runtime-panel__account-heading">
            <div>
              <strong>{{ $t("runtime.accounts") }}</strong>
              <p>{{ $t("runtime.accountCatalogHelp") }}</p>
            </div>
            <span
              :title="$t('providerUsage.selection')"
              role="status"
              :aria-label="$t('providerUsage.selection')"
              :data-state="providerAccountEligibility"
            >
              {{
                providerAccountEligibility === "CONNECTING"
                  ? $t("common.loading")
                  : $t(
                      providerAccountEligibility === "READY"
                        ? "providerUsage.allowed"
                        : "providerUsage.denied",
                    )
              }}</span
            >
          </div>
          <RouterLink
            v-if="managesSharedAccounts"
            class="button"
            :to="{
              name: 'provider-accounts',
              query: { returnTo: route.fullPath },
            }"
          >
            <KeyRound :size="16" aria-hidden="true" />
            {{ $t("providers.title") }}
          </RouterLink>
          <p v-else-if="!runtimeAccountReady">
            {{ $t("runtime.askForModelAccount") }}
          </p>
          <ProviderAccountSelector
            v-model="form.providerAccounts"
            :definition-key="selectedProvider"
            :policy-mode="form.providerPolicyMode"
            :usage-context="providerUsageContext"
            :disabled="!canEditRuntime || busy"
            @eligibility-state-change="providerAccountEligibility = $event"
            @submission-allowed-change="providerSubmissionAllowed = $event"
          />
        </section>
        <section
          v-if="form.providerPolicyMode === 'FIXED' && canEditRuntime"
          class="runtime-panel__account-capability"
        >
          <div class="runtime-panel__account-heading">
            <div>
              <strong>{{ $t("runtime.alternativeAccount") }}</strong>
              <p>{{ $t("runtime.alternativeAccountHelp") }}</p>
            </div>
          </div>
          <label v-if="managesSharedAccounts">
            <input
              v-model="primarySelectable"
              type="checkbox"
              :disabled="busy"
              @change="notify(runtimeDirty ? 'DRAFT' : 'APPLIED')"
            />
            {{ $t("runtime.primarySelectable") }}
          </label>
          <fieldset
            v-for="(row, index) in extras"
            :key="row.key"
            class="runtime-panel__account-capability"
          >
            <legend>{{ $t("runtime.extraModel") }} {{ index + 1 }}</legend>
            <div class="runtime-panel__account-heading">
              <label v-if="managesSharedAccounts" class="field">
                <span>{{ $t("runtime.selectionMode") }}</span>
                <select
                  v-model="row.mode"
                  :disabled="busy"
                  @change="notify(runtimeDirty ? 'DRAFT' : 'APPLIED')"
                >
                  <option value="AUTO">{{ $t("runtime.fallbackOnly") }}</option>
                  <option value="BOTH">
                    {{ $t("runtime.fallbackSelectable") }}
                  </option>
                  <option value="MANUAL">{{ $t("runtime.manualOnly") }}</option>
                </select>
              </label>
              <button
                v-if="extras.length > 1"
                type="button"
                class="button button--secondary"
                :disabled="busy || index === 0"
                @click="editRoute(index, -1)"
              >
                {{ $t("runtime.moveEarlier") }}
              </button>
              <button
                v-if="extras.length > 1"
                type="button"
                class="button button--secondary"
                :disabled="busy || index + 1 === extras.length"
                @click="editRoute(index, 1)"
              >
                {{ $t("runtime.moveLater") }}
              </button>
              <button
                type="button"
                class="button button--secondary"
                :disabled="busy"
                @click="editRoute(index, 0)"
              >
                {{ $t("runtime.removeAlternative") }}
              </button>
            </div>
            <AgentAlternativeModelAccount
              :model-value="row.form"
              :agent-ref="agentRef"
              :runtimes="availableRuntimes"
              :reasoning-effort="providerUsageContext.reasoningEffort"
              :disabled="!canEditRuntime || busy"
              @update:model-value="
                row.form = $event;
                row.candidate = undefined;
                notify('DRAFT');
              "
              @candidate-change="row.candidate = $event"
            />
          </fieldset>
          <button
            type="button"
            class="button button--secondary"
            :disabled="busy || extras.length >= 31"
            @click="addAlternative"
          >
            {{ $t("runtime.addAlternative") }}
          </button>
          <p v-if="alternativeAccountDuplicate" role="status">
            {{ $t("runtime.alternativeDistinctAccount") }}
          </p>
        </section>
        <div v-if="canEditRuntime" class="runtime-panel__actions">
          <span v-if="runtimeDirty">{{ $t("states.DRAFT") }}</span>
          <span v-else-if="catalogPinsChanged" role="status">{{
            copy.runtime.catalogChangedHelp
          }}</span>
          <button
            class="button button--primary"
            type="button"
            :disabled="
              busy ||
              (!runtimeDirty && !catalogPinsChanged) ||
              !form.runtimeProfileRef ||
              !form.model ||
              !selectedRuntime?.ready ||
              !runtimeAccountReady ||
              !alternativeReady
            "
            @click="saveRuntime"
          >
            <Save :size="16" aria-hidden="true" />{{
              catalogPinsChanged && !runtimeDirty
                ? copy.runtime.refreshCatalog
                : copy.runtime.save
            }}
          </button>
        </div>
      </article>

      <component
        :is="advancedCollapsed ? 'details' : 'section'"
        class="overlay-panel panel"
      >
        <summary v-if="advancedCollapsed" class="overlay-panel__toggle">
          {{ $t("common.advanced") }}
          <span>{{ copy.runtime.overlay }}</span>
        </summary>
        <div class="overlay-panel__head">
          <div>
            <h2>{{ copy.runtime.overlay }}</h2>
            <p>{{ copy.runtime.overlayHelp }}</p>
            <small>
              {{
                $t("agents.revision", {
                  revision:
                    view.draftOverlay?.revision ??
                    view.publishedOverlay.revision,
                })
              }}
              ·
              {{
                view.draftOverlay
                  ? $t("states." + view.draftOverlay.state)
                  : $t("states." + view.publishedOverlay.state)
              }}
            </small>
          </div>
          <StatusBadge :state="overlayDirty ? 'DRAFT' : overlayState" />
        </div>
        <OverlayExecutionPreferences
          v-if="canEdit"
          :content="overlayContent"
          :published-content="view.publishedOverlay.content"
          :schema="view.overlaySchema"
          :disabled="!canEdit || busy"
          :hide-thinking-budget="runtimeDirty || catalogPinsChanged"
          :local-selection="`${view.configuration.provider}/${view.configuration.model}`"
          @update:content="updateOverlay"
        />
        <CodeEditorSurface
          :model-value="overlayContent"
          language="toml"
          :label="copy.runtime.overlay"
          :description="copy.runtime.overlayHelp"
          :placeholder="copy.runtime.overlayPlaceholder"
          :readonly="!canEdit || busy"
          :validation-messages="overlayValidation"
          :diagnostics="overlayDiagnostics"
          :completion-provider="overlayCompletionProvider"
          :hover-provider="overlayHoverProvider"
          :min-lines="13"
          @update:model-value="updateOverlay"
        />
        <details class="runtime-overlay-schema">
          <summary>{{ $t("runtimeOverlay.allowedFields") }}</summary>
          <p>
            {{ view.overlaySchema.revision }} · {{ view.overlaySchema.digest }}
          </p>
          <dl v-for="field in view.overlaySchema.fields" :key="field.key">
            <dt>
              <code>{{ field.key }}</code>
            </dt>
            <dd>
              {{ field.description }} · {{ field.valueType }}<br />{{
                field.allowedValues.join(" · ")
              }}<br />{{ field.hover }}
            </dd>
          </dl>
        </details>
        <div v-if="canEdit" class="overlay-panel__actions">
          <button
            class="button"
            type="button"
            :disabled="busy || !overlayDirty"
            @click="saveOverlay"
          >
            <Save :size="16" aria-hidden="true" />{{ $t("runtime.saveDraft") }}
          </button>
          <button
            class="button"
            type="button"
            :disabled="busy || overlayDirty || !view.draftOverlay"
            @click="changeOverlay('VALIDATE')"
          >
            <ShieldCheck :size="16" aria-hidden="true" />{{
              $t("runtime.validate")
            }}
          </button>
          <button
            class="button button--primary"
            type="button"
            :disabled="busy || overlayDirty || !overlayPublicationAvailable"
            @click="changeOverlay('PUBLISH')"
          >
            {{ $t("runtime.publishOverlay") }}
          </button>
        </div>
        <OverlayHistoryPanel
          :agent-ref="agentRef"
          :agent-version="view.agentVersion"
          :disabled="busy || overlayDirty"
          :can-edit="canEdit"
          @restore="restoreOverlay"
        />
        <section class="overlay-panel__effective">
          <div>
            <h3>{{ $t("runtime.effectiveConfig") }}</h3>
            <p>{{ $t("runtime.effectiveHelp") }}</p>
          </div>
          <CodeEditorSurface
            :model-value="view.safeEffectiveConfig"
            language="toml"
            :label="$t('runtime.effectiveConfig')"
            :description="$t('runtime.safeReadback')"
            readonly
            :min-lines="8"
          />
        </section>
      </component>
    </div>
  </AsyncState>
</template>

<style scoped>
.runtime-layout {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 400px), 1fr));
  gap: 16px;
  align-items: start;
}
.runtime-layout--compact {
  grid-template-columns: minmax(0, 1fr);
}
.runtime-panel,
.overlay-panel {
  display: grid;
  min-width: 0;
  grid-template-columns: minmax(0, 1fr);
  gap: 16px;
}
.overlay-panel:not([open]) {
  display: block;
}
.overlay-panel__toggle {
  cursor: pointer;
  font-weight: 600;
}
.overlay-panel__toggle span {
  display: block;
  margin-top: 4px;
  color: var(--text-secondary);
  font-size: 0.8rem;
  font-weight: 400;
}
.overlay-panel[open] .overlay-panel__toggle {
  margin-bottom: 16px;
}
.runtime-panel__head,
.overlay-panel__head {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}
.runtime-panel__head > div,
.overlay-panel__head > div {
  min-width: 0;
  flex: 1 1 220px;
  overflow-wrap: anywhere;
}
.runtime-panel__head > .status-badge,
.overlay-panel__head > .status-badge {
  align-self: flex-start;
  white-space: normal;
  overflow-wrap: anywhere;
}
.runtime-panel h2,
.overlay-panel h3,
.runtime-panel p,
.overlay-panel h2,
.overlay-panel p {
  margin: 0;
}
.runtime-panel p,
.overlay-panel p {
  margin-top: 4px;
  color: var(--muted);
  font-size: 0.82rem;
}
.overlay-panel__head small {
  display: block;
  margin-top: 6px;
  color: var(--subtle);
  font-family: var(--font-mono);
  font-size: 0.72rem;
}
.runtime-panel__selectors {
  display: grid;
  gap: 12px;
}
.runtime-effort-help {
  min-width: 0;
  overflow-wrap: anywhere;
  color: var(--muted);
  font-size: 0.78rem;
}
.runtime-effort-help summary {
  cursor: pointer;
}
.runtime-panel__summary {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(136px, 100%), 1fr));
  gap: 1px;
  margin: 0;
  overflow: hidden;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--border);
}
.runtime-panel__summary div {
  min-width: 0;
  padding: 10px;
  background: var(--panel);
}
.runtime-panel__summary dt {
  color: var(--subtle);
  font-size: 0.72rem;
}
.runtime-panel__summary dd {
  margin: 4px 0 0;
  overflow-wrap: anywhere;
}
.runtime-panel__account-capability {
  display: grid;
  gap: 10px;
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
}
.runtime-panel__account-capability strong {
  font-size: 0.84rem;
}
.runtime-panel__account-capability p {
  margin-top: 4px;
}
.runtime-panel__account-heading {
  display: flex;
  flex-wrap: wrap;
  overflow-wrap: anywhere;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}
.runtime-panel__account-heading > [role="status"] {
  white-space: normal;
}
.runtime-panel__actions,
.overlay-panel__actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
  flex-wrap: wrap;
  padding-top: 12px;
  border-top: 1px solid var(--border);
}
.overlay-panel__effective {
  display: grid;
  gap: 10px;
  padding-top: 14px;
  border-top: 1px solid var(--border);
}
.overlay-panel__effective h3,
.overlay-panel__effective p {
  margin: 0;
}
.runtime-panel__actions span {
  margin-right: auto;
  color: var(--warning);
  font-size: 0.78rem;
}
.runtime-overlay-schema {
  min-width: 0;
  overflow-wrap: anywhere;
}
.runtime-overlay-schema dd {
  margin-inline-start: 0;
}
@media (max-width: 640px) {
  .runtime-panel__head,
  .overlay-panel__head {
    flex-direction: column;
    gap: 8px;
  }
  .runtime-panel__head > div,
  .overlay-panel__head > div {
    width: 100%;
    flex: none;
  }
  .runtime-panel__summary {
    grid-template-columns: 1fr;
  }
}
</style>
