<script setup lang="ts">
import ScrollLoader from "@/shared/ui/ScrollLoader.vue";
import "@/shared/ui/settings-table.css";
import {
  Bot,
  Info,
  LockKeyhole,
  Plus,
  Search,
  ShieldCheck,
  Trash2,
  Workflow,
} from "@lucide/vue";
import { computed, nextTick, ref, shallowRef, useId, watch } from "vue";
import { useI18n } from "vue-i18n";

import {
  connectionAllows,
  allowedIntegrationApprovalPolicies,
  type IntegrationGrantPresentation,
} from "@/features/integrations/ui/model";
import {
  approvalScopeOptions,
  validApprovalScopeSelection,
} from "@/features/integrations/approval-scope-options";
import {
  connectionFieldText,
  connectionOptionText,
} from "@/features/integrations/connection-field-text";
import type {
  IntegrationConnection,
  IntegrationGrantConnectionCandidate,
  IntegrationGrantProjectCandidate,
  IntegrationGrantRecipientCandidate,
  IntegrationGrantCapabilityCandidate,
  IntegrationCapability,
} from "@/shared/api/generated/openapi/types.gen";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import KubernetesGrantScopeField from "./KubernetesGrantScopeField.vue";
import { kubernetesGrantScopeFields } from "../kubernetes-grant-scope";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { idempotencyKey } from "@/shared/api/mutation";
import { requestSignal } from "@/shared/api/client";
import {
  type AsyncEntityOption,
  type AsyncEntityOptionPage,
} from "@/shared/ui/async-entity-picker";
import {
  connectionCandidates,
  projectCandidates,
  recipientCandidates,
  capabilityCandidates,
  type IntegrationGrantSelection,
} from "@/features/integrations/grant-candidates";

const props = defineProps<{
  grants: readonly IntegrationGrantPresentation[];
  selectedConnection?: IntegrationConnection;
  connectionLoading?: boolean;
  connectionProblem?: AppProblem;
  projectRef: string;
  targetKind: "AGENT" | "WORKFLOW";
  targetRef: string;
  capabilityKey: string;
  busy: boolean;
  search?: string;
  loading?: boolean;
  cursor?: string;
  pageFailed?: boolean;
  filterConnection?: IntegrationConnection;
  filterConnectionRef: string;
  loadFilterConnections: (
    query: string,
    cursor: string | undefined,
    signal: AbortSignal,
    pageSize?: number,
  ) => Promise<AsyncEntityOptionPage>;
  wizardOpen: boolean;
  readConnection: (ref: string) => Promise<IntegrationConnection>;
  writeGrant: (
    selection: IntegrationGrantSelection,
    requestKey: string,
  ) => Promise<IntegrationConnection>;
  projectName: (
    item: IntegrationGrantPresentation,
  ) => Promise<string | undefined>;
}>();

const emit = defineEmits<{
  selectConnection: [connectionRef: string];
  "retry-connection": [];
  "manage-connection": [connection: IntegrationConnection];
  "update:projectRef": [value: string];
  "update:targetKind": [value: "AGENT" | "WORKFLOW"];
  "update:targetRef": [value: string];
  "update:capabilityKey": [value: string];
  "open-wizard": [];
  "close-wizard": [];
  "filter-connection": [connectionRef: string];
  revoke: [grant: IntegrationGrantPresentation];
  "update:search": [value: string];
  more: [];
}>();

const i18n = useI18n();
const { t, locale } = i18n;
const fieldPrefix = `integration-grants-${useId()}`;
const chosenProject = ref<AsyncEntityOption>();
const chosenTarget = ref<AsyncEntityOption>();
const chosenCapability = ref<AsyncEntityOption>();
const projectCandidate = ref<IntegrationGrantProjectCandidate>();
const recipientCandidate = ref<IntegrationGrantRecipientCandidate>();
const selectedRecipients = ref<IntegrationGrantRecipientCandidate[]>([]);
const capabilityCandidate = ref<IntegrationGrantCapabilityCandidate>();
const approvalScopePaths = ref<string[]>([]);
const kubernetesNamespace = ref("");
const kubernetesScope = computed(() =>
  kubernetesGrantScopeFields(
    props.selectedConnection,
    capabilityCandidate.value?.capability,
    kubernetesNamespace.value,
    props.targetKind,
    props.targetRef,
  ),
);
const selectedApprovalPolicy = ref<IntegrationCapability["approvalPolicy"]>();
const availableApprovalPolicies = computed(() =>
  allowedIntegrationApprovalPolicies(capabilityCandidate.value?.capability),
);
const scrollRoot = ref<HTMLElement>();
const availableApprovalScopePaths = computed(() =>
  approvalScopeOptions(capabilityCandidate.value?.capability.inputSchema),
);
const requiredApprovalScopePaths = computed(
  () => capabilityCandidate.value?.capability.approvalScope?.requiredInputPaths,
);
const currentGrant = computed(() => {
  const candidate = capabilityCandidate.value;
  if (candidate?.capability.resourceKind === "KUBERNETES_TARGET")
    return props.selectedConnection?.grants.find(
      (grant) => grant.ref === kubernetesScope.value?.kubernetesGrantRef,
    );
  return props.selectedConnection?.grants.find(
    (grant) =>
      grant.ref === candidate?.currentGrantRef &&
      grant.version === candidate.currentGrantVersion,
  );
});
const verifiedConnectionCandidate =
  shallowRef<IntegrationGrantConnectionCandidate>();
const connectionCandidateLoading = ref(false);
const connectionCandidate = computed(() => {
  const selected = props.selectedConnection;
  const candidate = verifiedConnectionCandidate.value;
  return selected &&
    candidate?.connectionRef === selected.ref &&
    candidate.pins.connectionVersion === selected.version &&
    candidate.definitionKey === selected.definitionKey &&
    candidate.pins.definitionVersion === selected.definitionVersion &&
    candidate.pins.definitionDigest === selected.definitionDigest
    ? candidate
    : undefined;
});
function credentialLabel(
  candidate: IntegrationGrantConnectionCandidate,
): string {
  return candidate.credentialKind
    ? t(`credentialPolicy.kinds.${candidate.credentialKind}`)
    : "";
}
function scopeLabel(candidate: IntegrationGrantConnectionCandidate): string {
  return scopeSummary(candidate.resourceScope);
}
function scopeSummary(values: Record<string, string>): string {
  const { owner, repository, repositories, scope_kind: kind } = values;
  if (owner && repository)
    return repository.startsWith(`${owner}/`)
      ? repository
      : `${owner}/${repository}`;
  if (repositories) {
    try {
      const entries: unknown = JSON.parse(repositories);
      if (Array.isArray(entries)) {
        const names = entries.flatMap((entry: unknown) =>
          entry &&
          typeof entry === "object" &&
          "full_name" in entry &&
          typeof entry.full_name === "string"
            ? [entry.full_name]
            : [],
        );
        if (names.length === entries.length) return names.join(" · ");
      }
    } catch {
      // Preserve a legacy literal locator if it is not a structured list.
    }
  }
  return Object.entries(values)
    .map(([key, value]) =>
      key === "scope_kind" && kind
        ? connectionOptionText(kind, locale.value, undefined, undefined)
        : value,
    )
    .filter(Boolean)
    .join(" · ");
}
function grantScope(item: IntegrationGrantPresentation): string {
  return scopeSummary(item.grant.resourceScope.values);
}
function scopeFieldLabel(
  key: string,
  connection: IntegrationConnection,
): string {
  if (key === "namespace") return t("kubernetesGrants.namespaceLabel");
  const field = connection.configurationFields?.find(
    (item) => item.key === key,
  );
  return field
    ? connectionFieldText(field, locale.value, undefined).label
    : connectionOptionText(key, locale.value, undefined, undefined);
}
function approvalPolicyLabel(value: string): string {
  const key = `integrations.approvalPolicies.${value}`;
  return t(key);
}
function resourceKindLabel(value: string): string {
  const key = `integrations.integrationResourceKinds.${value}`;
  return t(key);
}
function approvalPathLabel(path: string): string {
  return path
    .split("/")
    .filter(Boolean)
    .map((part) => part.replaceAll("~1", "/").replaceAll("~0", "~"))
    .join(".");
}
const projectRows = new Map<string, IntegrationGrantProjectCandidate>();
const recipientRows = new Map<string, IntegrationGrantRecipientCandidate>();
const capabilityRows = new Map<string, IntegrationGrantCapabilityCandidate>();
let projectGeneration = 0;
let recipientGeneration = 0;
let capabilityGeneration = 0;
const connectionLoader = connectionCandidates({ purpose: "GRANT" });
const selectedConnectionLoader = connectionCandidates({ purpose: "GRANT" });
watch(
  [
    () => props.selectedConnection?.ref,
    () => props.selectedConnection?.version,
  ],
  (_identity, _previous, onCleanup) => {
    const selected = props.selectedConnection;
    verifiedConnectionCandidate.value = undefined;
    connectionCandidateLoading.value = false;
    if (!selected) return;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    connectionCandidateLoading.value = true;
    void selectedConnectionLoader(selected.ref, undefined, controller.signal)
      .then((page) => {
        if (controller.signal.aborted) return;
        verifiedConnectionCandidate.value = page.items.find(
          (item) => item.connectionRef === selected.ref,
        );
      })
      .catch(() => {
        // Селектор остаётся явным способом повторить авторитетное чтение.
      })
      .finally(() => {
        if (!controller.signal.aborted)
          connectionCandidateLoading.value = false;
      });
  },
  { immediate: true },
);
const projectLoader = computed(() =>
  projectCandidates({ connectionRef: props.selectedConnection?.ref ?? "" }),
);
const recipientLoader = computed(() =>
  recipientCandidates(
    {
      connectionRef: props.selectedConnection?.ref ?? "",
      projectRef: props.projectRef,
      recipientKind: props.targetKind,
    },
    projectCandidate.value?.pins,
  ),
);
const capabilityLoader = computed(() =>
  capabilityCandidates(
    {
      connectionRef: props.selectedConnection?.ref ?? "",
      projectRef: props.projectRef,
      recipientKind: props.targetKind,
      recipientRef: props.targetRef,
    },
    recipientCandidate.value?.pins,
  ),
);
const recipientContextKey = computed(() =>
  JSON.stringify([
    props.selectedConnection?.ref,
    props.selectedConnection?.version,
    props.projectRef,
    props.targetKind,
    projectCandidate.value?.pins,
  ]),
);
const capabilityContextKey = computed(() =>
  JSON.stringify([
    recipientContextKey.value,
    props.targetRef,
    recipientCandidate.value?.pins,
  ]),
);
const selection = computed<IntegrationGrantSelection | undefined>(() => {
  const connection = props.selectedConnection,
    project = projectCandidate.value,
    recipient = recipientCandidate.value,
    capability = capabilityCandidate.value;
  if (
    !connection ||
    !project?.grantable ||
    !recipient?.grantable ||
    !capability?.grantable ||
    !Object.keys(capability.resourceScope ?? {}).length ||
    project.projectRef !== props.projectRef ||
    recipient.recipientRef !== props.targetRef ||
    recipient.recipientKind !== props.targetKind ||
    capability.capability.key !== props.capabilityKey ||
    capability.pins.connectionVersion !== connection.version ||
    !selectedApprovalPolicy.value ||
    !availableApprovalPolicies.value.includes(selectedApprovalPolicy.value)
  )
    return undefined;
  if (
    selectedApprovalPolicy.value === "HUMAN_SCOPED" &&
    !validApprovalScopeSelection(
      approvalScopePaths.value,
      availableApprovalScopePaths.value,
      requiredApprovalScopePaths.value,
    )
  )
    return undefined;
  if (!kubernetesScope.value) return undefined;
  return {
    connectionRef: connection.ref,
    connectionVersion: connection.version,
    projectRef: project.projectRef,
    recipientKind: recipient.recipientKind,
    recipientRef: recipient.recipientRef,
    capabilityKey: capability.capability.key,
    approvalPolicy: selectedApprovalPolicy.value,
    ...kubernetesScope.value,
    ...(selectedApprovalPolicy.value === "HUMAN_SCOPED"
      ? { approvalScopePaths: [...approvalScopePaths.value].sort() }
      : {}),
  };
});
function toggleApprovalScopePath(path: string, checked: boolean): void {
  if (!availableApprovalScopePaths.value.includes(path)) return;
  if (!checked && requiredApprovalScopePaths.value?.includes(path)) return;
  approvalScopePaths.value = checked
    ? [...new Set([...approvalScopePaths.value, path])].sort()
    : approvalScopePaths.value.filter((candidate) => candidate !== path);
}
function changeApprovalPolicy(value: string): void {
  selectedApprovalPolicy.value = availableApprovalPolicies.value.find(
    (policy) => policy === value,
  );
  approvalScopePaths.value =
    selectedApprovalPolicy.value === "HUMAN_SCOPED"
      ? [...(requiredApprovalScopePaths.value ?? [])].sort()
      : [];
}
function clearCapability(): void {
  kubernetesNamespace.value = "";
  approvalScopePaths.value = [];
  selectedApprovalPolicy.value = undefined;
  capabilityGeneration += 1;
  capabilityCandidate.value = undefined;
  chosenCapability.value = undefined;
  capabilityRows.clear();
  emit("update:capabilityKey", "");
}
function clearRecipient(): void {
  recipientGeneration += 1;
  recipientCandidate.value = undefined;
  chosenTarget.value = undefined;
  selectedRecipients.value = [];
  recipientRows.clear();
  clearCapability();
  emit("update:targetRef", "");
}
function clearProject(): void {
  projectGeneration += 1;
  projectCandidate.value = undefined;
  chosenProject.value = undefined;
  projectRows.clear();
  clearRecipient();
  emit("update:projectRef", "");
}
function changeConnection(value: string | readonly string[] | null): void {
  clearProject();
  emit("selectConnection", typeof value === "string" ? value : "");
}
function chooseProject(option: AsyncEntityOption): void {
  const candidate = projectRows.get(option.ref);
  if (!candidate?.grantable) return;
  // Тот же ref может обозначать новую ревизию; props watcher её не замечает.
  clearRecipient();
  projectCandidate.value = candidate;
  chosenProject.value = option;
  emit("update:projectRef", option.ref);
}
function chooseRecipient(option: AsyncEntityOption): void {
  const candidate = recipientRows.get(option.ref);
  if (!candidate?.grantable) return;
  clearCapability();
  recipientCandidate.value = candidate;
  chosenTarget.value = option;
  selectedRecipients.value = [candidate];
  emit("update:targetRef", option.ref);
}
function changeRecipients(value: string | readonly string[] | null): void {
  if (!Array.isArray(value)) return;
  const picked = new Map(
    selectedRecipients.value.map((item) => [item.recipientRef, item]),
  );
  const next = value
    .map((ref: string) => picked.get(ref) ?? recipientRows.get(ref))
    .filter(
      (item): item is IntegrationGrantRecipientCandidate => !!item?.grantable,
    );
  const primary = next[0];
  if (primary?.recipientRef !== recipientCandidate.value?.recipientRef)
    clearCapability();
  selectedRecipients.value = next;
  recipientCandidate.value = primary;
  emit("update:targetRef", primary?.recipientRef ?? "");
}
function recipientOption(
  item: IntegrationGrantRecipientCandidate,
): AsyncEntityOption {
  return {
    ref: item.recipientRef,
    title: item.name,
    description: t(`integrationsRedesign.targetKind.${item.recipientKind}`),
  };
}
function chooseCapability(option: AsyncEntityOption): void {
  const candidate = capabilityRows.get(option.ref);
  if (!candidate?.grantable) return;
  approvalScopePaths.value = [];
  kubernetesNamespace.value = "";
  capabilityCandidate.value = candidate;
  const existing = props.selectedConnection?.grants.find(
    (grant) =>
      grant.ref === candidate.currentGrantRef &&
      grant.version === candidate.currentGrantVersion,
  );
  const preferred =
    existing?.approvalPolicy ?? candidate.capability.approvalPolicy;
  selectedApprovalPolicy.value = availableApprovalPolicies.value.includes(
    preferred,
  )
    ? preferred
    : undefined;
  if (selectedApprovalPolicy.value === "HUMAN_SCOPED")
    approvalScopePaths.value = [
      ...(requiredApprovalScopePaths.value ?? []),
    ].sort();
  if (
    selectedApprovalPolicy.value === "HUMAN_SCOPED" &&
    existing?.approvalPolicy === "HUMAN_SCOPED"
  ) {
    const previous = existing.approvalScopePaths ?? [];
    const merged = [
      ...new Set([...previous, ...(requiredApprovalScopePaths.value ?? [])]),
    ].sort();
    if (
      validApprovalScopeSelection(
        merged,
        availableApprovalScopePaths.value,
        requiredApprovalScopePaths.value,
      )
    )
      approvalScopePaths.value = merged;
    else {
      selectedApprovalPolicy.value = undefined;
      approvalScopePaths.value = [];
    }
  }
  chosenCapability.value = option;
  emit("update:capabilityKey", option.ref);
}
const projectOption = computed(() =>
  chosenProject.value?.ref === props.projectRef
    ? chosenProject.value
    : undefined,
);
const targetOption = computed(() =>
  chosenTarget.value?.ref === props.targetRef ? chosenTarget.value : undefined,
);
const connectionOption = computed(() =>
  props.selectedConnection
    ? {
        ref: props.selectedConnection.ref,
        title: props.selectedConnection.name,
        description: connectionCandidate.value
          ? [
              connectionCandidate.value.providerName,
              credentialLabel(connectionCandidate.value),
            ]
              .filter(Boolean)
              .join(" · ")
          : props.selectedConnection.credentialsHint,
        meta: [
          t(`states.${props.selectedConnection.state}`),
          connectionCandidate.value && scopeLabel(connectionCandidate.value),
        ]
          .filter(Boolean)
          .join(" · "),
      }
    : undefined,
);
async function loadProjects(
  query: string,
  cursor: string | undefined,
  signal: AbortSignal,
  pageSize = 40,
): Promise<AsyncEntityOptionPage> {
  if (!props.selectedConnection) return { items: [] };
  const generation = projectGeneration;
  const page = await projectLoader.value(query, cursor, signal, pageSize);
  if (signal.aborted || generation !== projectGeneration) return { items: [] };
  if (page.pins.connectionVersion !== props.selectedConnection.version)
    throw new Error("Integration connection version changed");
  if (!cursor) projectRows.clear();
  page.items.forEach((item) => projectRows.set(item.projectRef, item));
  return {
    items: page.items.map((item) => ({
      ref: item.projectRef,
      title: item.name,
      meta: t(`integrationCandidates.${item.reason}`),
      disabled: !item.grantable,
      disabledReason: item.grantable
        ? undefined
        : t(`integrationCandidates.${item.reason}`),
    })),
    nextPageToken: page.nextPageToken,
    total: page.total,
  };
}
async function loadRecipients(
  query: string,
  cursor: string | undefined,
  signal: AbortSignal,
  pageSize = 40,
): Promise<AsyncEntityOptionPage> {
  if (!props.projectRef || !props.selectedConnection) return { items: [] };
  const generation = recipientGeneration;
  const page = await recipientLoader.value(query, cursor, signal, pageSize);
  if (signal.aborted || generation !== recipientGeneration)
    return { items: [] };
  if (!cursor) recipientRows.clear();
  page.items.forEach((item) => recipientRows.set(item.recipientRef, item));
  return {
    items: page.items.map((item) => ({
      ...recipientOption(item),
      meta: t(`integrationCandidates.${item.reason}`),
      disabled: !item.grantable,
      disabledReason: item.grantable
        ? undefined
        : t(`integrationCandidates.${item.reason}`),
    })),
    nextPageToken: page.nextPageToken,
    total: page.total,
  };
}
async function loadConnections(
  query: string,
  cursor: string | undefined,
  signal: AbortSignal,
  pageSize = 40,
): Promise<AsyncEntityOptionPage> {
  const page = await connectionLoader(query, cursor, signal, pageSize);
  if (signal.aborted) return { items: [] };
  return {
    items: page.items.map((item) => ({
      ref: item.connectionRef,
      title: item.name,
      description: [
        item.providerName,
        credentialLabel(item),
        item.projectRef,
        scopeLabel(item),
      ]
        .filter(Boolean)
        .join(" · "),
      meta: t(`integrationCandidates.${item.reason}`),
      disabled: !item.grantable,
      disabledReason: item.grantable
        ? undefined
        : t(`integrationCandidates.${item.reason}`),
    })),
    nextPageToken: page.nextPageToken,
    total: page.total,
  };
}
async function loadCapabilities(
  query: string,
  cursor: string | undefined,
  signal: AbortSignal,
  pageSize = 40,
): Promise<AsyncEntityOptionPage> {
  if (!recipientCandidate.value || !props.selectedConnection)
    return { items: [] };
  const generation = capabilityGeneration;
  const page = await capabilityLoader.value(query, cursor, signal, pageSize);
  if (signal.aborted || generation !== capabilityGeneration)
    return { items: [] };
  if (!cursor) capabilityRows.clear();
  page.items.forEach((item) => capabilityRows.set(item.capability.key, item));
  return {
    items: page.items.map((item) => ({
      ref: item.capability.key,
      title: item.capability.name,
      description: item.capability.description,
      meta: [
        t(`integrations.risk.${item.capability.risk}`),
        resourceKindLabel(item.capability.resourceKind),
        approvalPolicyLabel(item.capability.approvalPolicy),
      ].join(" · "),
      disabled: !item.grantable,
      disabledReason: item.grantable
        ? undefined
        : t(`integrationCandidates.${item.reason}`),
    })),
    total: page.total,
    nextPageToken: page.nextPageToken,
  };
}
watch(
  [
    () => props.selectedConnection?.ref,
    () => props.selectedConnection?.version,
  ],
  ([connectionRef], [previousRef]) => {
    if (review.value && connectionRef === previousRef) return;
    clearProject();
  },
  { flush: "sync" },
);
watch(
  [
    () => props.projectRef,
    () => props.targetKind,
    () => props.selectedConnection?.ref,
  ],
  () => {
    clearRecipient();
  },
  { flush: "sync" },
);
watch(
  [
    () => props.selectedConnection?.version,
    () => props.projectRef,
    () => props.targetKind,
    () => props.targetRef,
  ],
  (
    [, project, kind, target],
    [, previousProject, previousKind, previousTarget],
  ) => {
    if (
      review.value &&
      project === previousProject &&
      kind === previousKind &&
      target === previousTarget
    )
      return;
    clearCapability();
  },
  { flush: "sync" },
);
const selectedCapability = computed(
  () => capabilityCandidate.value?.capability,
);
const canManageSelected = computed(
  () =>
    !!props.selectedConnection &&
    !props.connectionLoading &&
    !props.connectionProblem &&
    connectionAllows(props.selectedConnection, "MANAGE_GRANTS"),
);
const canAdvanceFromConnection = computed(
  () =>
    canManageSelected.value &&
    !connectionCandidateLoading.value &&
    connectionCandidate.value?.grantable === true,
);

type ReviewStatus = "pending" | "existing" | "issued" | "failed" | "unknown";
type ReviewedRecipient = {
  candidate: IntegrationGrantRecipientCandidate;
  status: ReviewStatus;
  message?: string;
  attempt?: { input: IntegrationGrantSelection; key: string };
};
type GrantReview = {
  connection: IntegrationConnection;
  projectName: string;
  operation: IntegrationCapability;
  scope: Record<string, string>;
  input: IntegrationGrantSelection;
  recipients: ReviewedRecipient[];
  confirmed: boolean;
};
const steps = ["connection", "recipients", "scope", "review"] as const;
const wizardStep = ref(0);
const wizardStepContent = ref<HTMLElement>();
const review = ref<GrantReview>();
const reviewing = ref(false);
const issuing = ref(false);
const wizardProblem = ref("");
const wizardBusy = computed(
  () => props.busy || reviewing.value || issuing.value,
);
const grantDetails = shallowRef<IntegrationGrantPresentation>();
const detailProject = ref<string>();
const detailProjectLoading = ref(false);
const wizardLabel = (label: string) =>
  t(`integrationsRedesign.grantWizard.${label}`);
const mayConfirm = computed(
  () =>
    review.value?.recipients.some((row) => row.status === "pending") &&
    review.value.recipients.every((row) => row.status !== "failed"),
);
const mayRetry = computed(
  () =>
    review.value?.confirmed &&
    review.value.recipients.some(
      (row) => row.status === "failed" || row.status === "unknown",
    ),
);
watch(
  () => props.wizardOpen,
  () => {
    wizardStep.value = 0;
    review.value = undefined;
    wizardProblem.value = "";
  },
);
watch(wizardStep, async () => {
  await nextTick();
  wizardStepContent.value?.focus();
});
watch(issuing, async (active) => {
  if (active) return;
  await nextTick();
  wizardStepContent.value?.focus();
});

async function openGrantDetails(
  item: IntegrationGrantPresentation,
): Promise<void> {
  grantDetails.value = item;
  detailProject.value = undefined;
  detailProjectLoading.value = true;
  try {
    const name = await props.projectName(item);
    if (grantDetails.value === item) detailProject.value = name;
  } catch {
    if (grantDetails.value === item) detailProject.value = undefined;
  } finally {
    if (grantDetails.value === item) detailProjectLoading.value = false;
  }
}

function changeFilterConnection(
  value: string | readonly string[] | null,
): void {
  emit("filter-connection", typeof value === "string" ? value : "");
}

function canonicalEntries(values: Record<string, unknown>): string {
  return JSON.stringify(
    Object.entries(values).sort(([left], [right]) => left.localeCompare(right)),
  );
}

function sameReviewedConnection(
  current: IntegrationConnection,
  reviewed: IntegrationConnection,
): boolean {
  return (
    current.ref === reviewed.ref &&
    current.definitionKey === reviewed.definitionKey &&
    current.definitionVersion === reviewed.definitionVersion &&
    current.definitionDigest === reviewed.definitionDigest &&
    current.credentialPolicy === reviewed.credentialPolicy &&
    canonicalEntries(current.publicConfiguration) ===
      canonicalEntries(reviewed.publicConfiguration) &&
    connectionAllows(current, "MANAGE_GRANTS")
  );
}

class GrantReviewError extends Error {}

async function readReviewedConnection(
  batch: GrantReview,
): Promise<IntegrationConnection> {
  const connection = await props.readConnection(batch.connection.ref);
  if (!sameReviewedConnection(connection, batch.connection))
    throw new GrantReviewError(wizardLabel("connectionChanged"));
  return connection;
}

function selectedScope(
  candidate: IntegrationGrantCapabilityCandidate | undefined,
  namespace: string | undefined,
): Record<string, string> | undefined {
  if (!candidate?.resourceScope) return undefined;
  return {
    ...candidate.resourceScope,
    ...(namespace ? { namespace } : {}),
  };
}

async function candidateFor(
  batch: GrantReview,
  row: ReviewedRecipient,
  connection: IntegrationConnection,
): Promise<IntegrationGrantCapabilityCandidate> {
  const { projectRef, recipientKind, capabilityKey } = batch.input;
  const load = capabilityCandidates(
    {
      connectionRef: connection.ref,
      projectRef,
      recipientKind,
      recipientRef: row.candidate.recipientRef,
    },
    { ...row.candidate.pins, connectionVersion: connection.version },
  );
  const signal = requestSignal();
  const seen = new Set<string>();
  let cursor: string | undefined;
  do {
    const page = await load(capabilityKey, cursor, signal, 40);
    const item = page.items.find(
      ({ capability }) => capability.key === capabilityKey,
    );
    if (item) {
      if (!item.grantable)
        throw new GrantReviewError(t(`integrationCandidates.${item.reason}`));
      const { capability } = item;
      if (
        capability.operation !== batch.operation.operation ||
        capability.resourceKind !== batch.operation.resourceKind ||
        canonicalEntries(
          selectedScope(item, batch.input.kubernetesNamespace) ?? {},
        ) !== canonicalEntries(batch.scope) ||
        !allowedIntegrationApprovalPolicies(capability).includes(
          batch.input.approvalPolicy,
        ) ||
        (batch.input.approvalPolicy === "HUMAN_SCOPED" &&
          !validApprovalScopeSelection(
            batch.input.approvalScopePaths ?? [],
            approvalScopeOptions(capability.inputSchema),
            capability.approvalScope?.requiredInputPaths,
          ))
      )
        break;
      return item;
    }
    cursor = page.nextPageToken || undefined;
    if (cursor && seen.has(cursor)) break;
    if (cursor) seen.add(cursor);
  } while (cursor);
  throw new GrantReviewError(wizardLabel("checkFailed"));
}

function checkedSelection(
  batch: GrantReview,
  row: ReviewedRecipient,
  connection: IntegrationConnection,
  candidate: IntegrationGrantCapabilityCandidate,
): IntegrationGrantSelection {
  const scope = kubernetesGrantScopeFields(
    connection,
    candidate.capability,
    batch.input.kubernetesNamespace ?? "",
    batch.input.recipientKind,
    row.candidate.recipientRef,
  );
  if (!scope) throw new GrantReviewError(wizardLabel("checkFailed"));
  return {
    ...batch.input,
    connectionVersion: connection.version,
    recipientRef: row.candidate.recipientRef,
    kubernetesGrantRef: undefined,
    ...scope,
  };
}

function grantMatches(
  connection: IntegrationConnection,
  input: IntegrationGrantSelection,
  batch: GrantReview,
  expectedRef?: string,
  expectedVersion?: number,
): boolean {
  if (connection.ref !== input.connectionRef) return false;
  const matches = connection.grants.filter(
    (grant) =>
      grant.enabled &&
      grant.capabilityKey === input.capabilityKey &&
      grant.approvalPolicy === input.approvalPolicy &&
      grant.resourceScope.kind === batch.operation.resourceKind &&
      canonicalEntries(grant.resourceScope.values) ===
        canonicalEntries(batch.scope) &&
      (input.recipientKind === "AGENT"
        ? grant.agentRef === input.recipientRef && !grant.workflowRef
        : grant.workflowRef === input.recipientRef && !grant.agentRef) &&
      (!expectedRef || grant.ref === expectedRef) &&
      (!expectedVersion || grant.version === expectedVersion) &&
      JSON.stringify([...(grant.approvalScopePaths ?? [])].sort()) ===
        JSON.stringify([...(input.approvalScopePaths ?? [])].sort()),
  );
  return matches.length === 1;
}

function alreadyGranted(
  connection: IntegrationConnection,
  input: IntegrationGrantSelection,
  candidate: IntegrationGrantCapabilityCandidate,
  batch: GrantReview,
): boolean {
  const ref =
    candidate.capability.resourceKind === "KUBERNETES_TARGET"
      ? input.kubernetesGrantRef
      : candidate.currentGrantRef;
  return (
    !!ref &&
    grantMatches(
      connection,
      input,
      batch,
      ref,
      candidate.capability.resourceKind === "KUBERNETES_TARGET"
        ? undefined
        : candidate.currentGrantVersion,
    )
  );
}

function errorText(error: unknown): string {
  if (error instanceof GrantReviewError) return error.message;
  const key = `serverMessages.${asProblem(error).code}`;
  return i18n.te(key) ? t(key) : wizardLabel("checkFailed");
}

async function prepareReview(): Promise<void> {
  const input = selection.value;
  const connection = props.selectedConnection;
  const operation = selectedCapability.value;
  const scope = selectedScope(
    capabilityCandidate.value,
    input?.kubernetesNamespace,
  );
  const project = projectCandidate.value;
  if (
    !input ||
    !connection ||
    !operation ||
    !scope ||
    !project ||
    !canAdvanceFromConnection.value ||
    wizardBusy.value
  )
    return;
  const batch: GrantReview = {
    connection,
    projectName: project.name,
    operation,
    scope,
    input,
    recipients: selectedRecipients.value.map((candidate) => ({
      candidate,
      status: "pending",
    })),
    confirmed: false,
  };
  if (!batch.recipients.length) return;
  reviewing.value = true;
  wizardProblem.value = "";
  review.value = batch;
  try {
    const current = await readReviewedConnection(batch);
    for (const row of batch.recipients) {
      try {
        const candidate = await candidateFor(batch, row, current);
        const selection = checkedSelection(batch, row, current, candidate);
        if (alreadyGranted(current, selection, candidate, batch))
          row.status = "existing";
      } catch (error) {
        row.status = "failed";
        row.message = errorText(error);
      }
    }
    wizardStep.value = 3;
  } catch (error) {
    review.value = undefined;
    wizardProblem.value = errorText(error);
  } finally {
    reviewing.value = false;
  }
}

async function issueGrants(): Promise<void> {
  const batch = review.value;
  if (!batch || wizardBusy.value || (!mayConfirm.value && !mayRetry.value))
    return;
  const retrying = batch.confirmed;
  batch.confirmed = true;
  issuing.value = true;
  try {
    for (const row of batch.recipients) {
      if (row.status === "issued" || (retrying && row.status === "existing"))
        continue;
      row.message = undefined;
      try {
        await issueRecipient(batch, row);
      } catch (error) {
        row.status = row.attempt ? "unknown" : "failed";
        row.message = errorText(error);
      }
    }
  } finally {
    issuing.value = false;
  }
}

async function issueRecipient(
  batch: GrantReview,
  row: ReviewedRecipient,
): Promise<void> {
  const current = await readReviewedConnection(batch);
  const candidate = await candidateFor(batch, row, current);
  const input = checkedSelection(batch, row, current, candidate);
  if (alreadyGranted(current, input, candidate, batch)) {
    row.status = row.attempt ? "issued" : "existing";
    row.attempt = undefined;
    return;
  }
  const replaying = !!row.attempt;
  const attempt = row.attempt ?? { input, key: idempotencyKey() };
  row.attempt = attempt;
  let receipt: IntegrationConnection;
  try {
    receipt = await props.writeGrant(attempt.input, attempt.key);
  } catch (error) {
    const { status } = asProblem(error);
    if (status >= 400 && status < 500 && status !== 408 && status !== 429)
      row.attempt = undefined;
    // A definitive OCC rejection of an exact replay proves that attempt never committed.
    if (!replaying || status !== 412) throw error;
    return issueRecipient(batch, row);
  }
  if (
    !sameReviewedConnection(receipt, batch.connection) ||
    !grantMatches(
      receipt,
      attempt.input,
      batch,
      attempt.input.kubernetesGrantRef,
    )
  )
    throw new Error("Grant receipt did not confirm the reviewed selection");
  row.status = "issued";
  row.attempt = undefined;
}

function goBack(): void {
  review.value = undefined;
  wizardProblem.value = "";
  wizardStep.value -= 1;
}
</script>

<template>
  <section class="grants-panel grant-panel" aria-labelledby="grants-title">
    <header class="panel-heading">
      <div>
        <h2 id="grants-title">{{ t("integrationsRedesign.grantsTitle") }}</h2>
        <p>{{ t("integrationsRedesign.grantsDescription") }}</p>
      </div>
      <div class="grant-heading-actions">
        <span
          v-if="grants.length || (!loading && !pageFailed && !cursor)"
          class="result-count"
          >{{
            t("integrationsRedesign.grantCount", {
              count: cursor ? grants.length.toString() + "+" : grants.length,
            })
          }}</span
        >
        <button
          class="button button--primary"
          type="button"
          @click="emit('open-wizard')"
        >
          <Plus :size="16" aria-hidden="true" />
          {{ wizardLabel("open") }}
        </button>
      </div>
    </header>

    <div class="grant-workspace">
      <div ref="scrollRoot" class="grant-list-column">
        <div class="grant-list-toolbar">
          <label class="grant-search">
            <Search :size="16" aria-hidden="true" />
            <span class="sr-only">{{
              t("integrationsRedesign.searchGrantConnections")
            }}</span>
            <input
              type="search"
              :value="search ?? ''"
              :placeholder="t('integrationsRedesign.searchGrantConnections')"
              @input="
                emit('update:search', ($event.target as HTMLInputElement).value)
              "
            />
          </label>
          <label class="connection-picker">
            <span>{{ t("integrationsRedesign.connectionPicker") }}</span>
            <AsyncEntityPicker
              :model-value="filterConnectionRef"
              :selected="
                filterConnection
                  ? { ref: filterConnection.ref, title: filterConnection.name }
                  : undefined
              "
              :load-page="loadFilterConnections"
              :trigger-label="t('integrationsRedesign.connectionPicker')"
              :placeholder="t('integrationsRedesign.allConnections')"
              @update:model-value="changeFilterConnection"
            />
          </label>
        </div>

        <div
          v-if="grants.length"
          class="grant-table-scroll"
          data-settings-list="actions"
        >
          <table class="grant-table">
            <thead>
              <tr>
                <th scope="col">
                  {{ t("integrationsRedesign.grantColumns.target") }}
                </th>
                <th scope="col">
                  {{ t("integrations.operation") }}
                </th>
                <th scope="col">
                  {{ t("integrationsRedesign.grantColumns.resource") }}
                </th>
                <th scope="col">
                  {{ t("integrationsRedesign.grantColumns.state") }}
                </th>
                <th scope="col" class="grant-actions-heading">
                  {{ t("integrationsRedesign.grantColumns.actions") }}
                </th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="item in grants" :key="item.ref" class="grant-row">
                <td>
                  <div class="grant-target">
                    <span class="grant-icon" aria-hidden="true">
                      <Workflow
                        v-if="item.targetKind === 'WORKFLOW'"
                        :size="16"
                      />
                      <Bot v-else :size="16" />
                    </span>
                    <div class="grant-target-text">
                      <strong :title="item.targetName">{{
                        item.targetName
                      }}</strong>
                      <span>
                        {{
                          t(
                            `integrationsRedesign.targetKind.${item.targetKind}`,
                          )
                        }}
                      </span>
                    </div>
                  </div>
                </td>
                <td :data-label="t('integrations.operation')">
                  <div class="grant-capability">
                    <strong
                      :title="
                        item.capabilityAvailable
                          ? item.capabilityName
                          : t('integrationsRedesign.capabilityUnavailable')
                      "
                      >{{
                        item.capabilityAvailable
                          ? item.capabilityName
                          : t("integrationsRedesign.capabilityUnavailable")
                      }}</strong
                    >
                  </div>
                </td>
                <td
                  :data-label="t('integrationsRedesign.grantColumns.resource')"
                >
                  <div class="grant-resource">
                    <span>{{ resourceKindLabel(item.resourceKind) }}</span>
                    <span
                      v-if="grantScope(item)"
                      class="grant-resource-preview"
                    >
                      {{ grantScope(item) }}
                    </span>
                  </div>
                </td>
                <td :data-label="t('integrationsRedesign.grantColumns.state')">
                  <StatusBadge :state="item.enabled ? 'ENABLED' : 'REVOKED'" />
                </td>
                <td class="grant-actions">
                  <div class="grant-action-buttons" data-row-actions>
                    <button
                      class="icon-button grant-details-button"
                      type="button"
                      :title="t('common.details')"
                      :aria-label="t('common.details')"
                      @click="openGrantDetails(item)"
                    >
                      <Info :size="17" aria-hidden="true" />
                    </button>
                    <button
                      v-if="
                        item.enabled &&
                        connectionAllows(item.connection, 'MANAGE_GRANTS')
                      "
                      class="icon-button grant-revoke"
                      type="button"
                      :disabled="busy"
                      :title="t('integrations.revoke')"
                      :aria-label="t('integrations.revoke')"
                      @click="emit('revoke', item)"
                    >
                      <Trash2 :size="17" aria-hidden="true" />
                    </button>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-else-if="!loading && !pageFailed && !cursor" class="grant-empty">
          <ShieldCheck :size="26" aria-hidden="true" />
          <h3>{{ t("integrations.noGrants") }}</h3>
          <p>{{ t("integrationsRedesign.noGrantsHint") }}</p>
        </div>
        <ScrollLoader
          :root="scrollRoot"
          :cursor="cursor"
          :context-key="search"
          :busy="loading"
          :failed="pageFailed"
          @load="emit('more')"
        />
      </div>
    </div>

    <ModalDialog
      v-if="grantDetails"
      :title="wizardLabel('details')"
      size="lg"
      @close="grantDetails = undefined"
    >
      <dl class="grant-summary">
        <dt>{{ t("integrations.project") }}</dt>
        <dd>
          {{
            detailProjectLoading
              ? t("common.loading")
              : detailProject || t("common.unavailable")
          }}
        </dd>
        <dt>{{ t("integrations.target") }}</dt>
        <dd>
          {{ grantDetails.targetName }} ·
          {{ t(`integrationsRedesign.targetKind.${grantDetails.targetKind}`) }}
        </dd>
        <dt>{{ wizardLabel("connection") }}</dt>
        <dd>{{ grantDetails.connectionName }}</dd>
        <dt>{{ t("integrations.operation") }}</dt>
        <dd>
          {{
            grantDetails.capabilityAvailable
              ? grantDetails.capabilityName
              : t("integrationsRedesign.capabilityUnavailable")
          }}
        </dd>
        <dt>{{ t("integrations.resourceScope") }}</dt>
        <dd>
          {{ resourceKindLabel(grantDetails.resourceKind) }}
          <strong v-if="grantScope(grantDetails)">{{
            grantScope(grantDetails)
          }}</strong>
        </dd>
        <dt>{{ t("integrations.approvalPolicy") }}</dt>
        <dd>
          {{ approvalPolicyLabel(grantDetails.grant.approvalPolicy) }}
          <ul
            v-if="grantDetails.grant.approvalScopePaths?.length"
            class="grant-summary-paths"
          >
            <li
              v-for="path in grantDetails.grant.approvalScopePaths"
              :key="path"
            >
              {{ approvalPathLabel(path) }}
            </li>
          </ul>
        </dd>
        <dt>{{ t("integrationsRedesign.grantColumns.state") }}</dt>
        <dd>
          <StatusBadge :state="grantDetails.enabled ? 'ENABLED' : 'REVOKED'" />
        </dd>
      </dl>
      <details class="grant-technical-details">
        <summary>{{ t("integrations.technicalDetails") }}</summary>
        <dl class="grant-summary">
          <dt>{{ t("integrations.operation") }}</dt>
          <dd>
            <code>{{ grantDetails.capabilityKey }}</code>
          </dd>
          <dt>{{ t("integrations.resourceKind") }}</dt>
          <dd>
            <code>{{ grantDetails.resourceKind }}</code>
          </dd>
          <dt>{{ t("integrations.approvalPolicy") }}</dt>
          <dd>
            <code>{{ grantDetails.grant.approvalPolicy }}</code>
          </dd>
          <template
            v-for="entry in grantDetails.resourceValues"
            :key="entry.key"
          >
            <dt>{{ scopeFieldLabel(entry.key, grantDetails.connection) }}</dt>
            <dd>
              <code>{{ entry.key }}={{ entry.value }}</code>
            </dd>
          </template>
        </dl>
      </details>
      <template #actions>
        <button class="button" type="button" @click="grantDetails = undefined">
          {{ t("common.close") }}
        </button>
      </template>
    </ModalDialog>

    <ModalDialog
      v-if="wizardOpen"
      :title="wizardLabel('open')"
      :busy="wizardBusy"
      size="lg"
      @close="emit('close-wizard')"
    >
      <ol class="grant-steps">
        <li
          v-for="(step, index) in steps"
          :id="`${fieldPrefix}-${step}`"
          :key="step"
          :aria-current="index === wizardStep ? 'step' : undefined"
        >
          {{ wizardLabel(step) }}
        </li>
      </ol>
      <div
        ref="wizardStepContent"
        class="grant-step-content"
        role="region"
        :aria-labelledby="`${fieldPrefix}-${steps[wizardStep]}`"
        tabindex="-1"
      >
        <div v-if="wizardStep === 0" class="grant-form">
          <label class="field">
            <span>{{ wizardLabel("connection") }}</span>
            <AsyncEntityPicker
              :model-value="selectedConnection?.ref"
              :selected="connectionOption"
              :load-page="loadConnections"
              :trigger-label="wizardLabel('connection')"
              :placeholder="t('integrationsRedesign.connectionPicker')"
              @update:model-value="changeConnection"
            />
          </label>
          <p
            v-if="connectionLoading || connectionCandidateLoading"
            role="status"
          >
            {{ t("common.loading") }}
          </p>
          <ProblemNotice
            v-else-if="connectionProblem"
            :problem="connectionProblem"
            @retry="emit('retry-connection')"
          />
          <template v-else-if="selectedConnection && !connectionCandidate">
            <p role="status">{{ wizardLabel("connectionRecheck") }}</p>
            <button
              type="button"
              class="button"
              @click="emit('retry-connection')"
            >
              {{ t("common.retry") }}
            </button>
          </template>
          <template
            v-else-if="
              selectedConnection &&
              (!canManageSelected || !connectionCandidate?.grantable)
            "
          >
            <p role="status">
              {{
                !canManageSelected
                  ? wizardLabel("connectionGrantUnavailable")
                  : t(
                      `integrationCandidates.${connectionCandidate?.reason ?? "CONNECTION_UNAVAILABLE"}`,
                    )
              }}
            </p>
            <button
              v-if="connectionAllows(selectedConnection, 'EDIT')"
              type="button"
              class="button"
              @click="emit('manage-connection', selectedConnection)"
            >
              {{ wizardLabel("openConnection") }}
            </button>
            <p v-else>{{ wizardLabel("chooseAnotherConnection") }}</p>
          </template>
          <p v-else-if="!selectedConnection">
            {{ t("integrationsRedesign.chooseConnectionHint") }}
          </p>
        </div>
        <div v-else-if="wizardStep === 1" class="grant-form">
          <label class="field">
            <span>{{ t("integrations.project") }}</span>
            <AsyncEntityPicker
              :key="`${selectedConnection?.ref}:${selectedConnection?.version}`"
              :model-value="projectRef"
              :selected="projectOption"
              :load-page="loadProjects"
              :disabled="!canManageSelected"
              :trigger-label="t('integrations.project')"
              :placeholder="t('integrations.chooseProject')"
              @select="chooseProject"
              @update:model-value="$event === null && clearProject()"
            />
          </label>
          <label class="field">
            <span>{{ t("integrations.targetType") }}</span>
            <select
              :id="`${fieldPrefix}-target-kind`"
              :name="`${fieldPrefix}-target-kind`"
              :value="targetKind"
              :disabled="!canManageSelected"
              @change="
                emit(
                  'update:targetKind',
                  ($event.target as HTMLSelectElement).value as
                    | 'AGENT'
                    | 'WORKFLOW',
                );
                emit('update:targetRef', '');
              "
            >
              <option value="AGENT">{{ t("integrations.agent") }}</option>
              <option value="WORKFLOW">{{ t("integrations.workflow") }}</option>
            </select>
          </label>
          <label class="field">
            <span>{{
              targetKind === "AGENT"
                ? wizardLabel("employees")
                : t("integrations.target")
            }}</span>
            <AsyncEntityPicker
              v-if="targetKind === 'AGENT'"
              :key="`${recipientContextKey}:agents`"
              :model-value="selectedRecipients.map((item) => item.recipientRef)"
              :selected-options="selectedRecipients.map(recipientOption)"
              :load-page="loadRecipients"
              :disabled="!canManageSelected || busy || !projectCandidate"
              :trigger-label="wizardLabel('employees')"
              :placeholder="wizardLabel('chooseEmployees')"
              multiple
              @update:model-value="changeRecipients"
            />
            <AsyncEntityPicker
              v-else
              :key="`${recipientContextKey}:workflow`"
              :model-value="targetRef"
              :selected="targetOption"
              :load-page="loadRecipients"
              :disabled="!canManageSelected || busy || !projectCandidate"
              :trigger-label="t('integrations.target')"
              :placeholder="t('integrations.chooseTarget')"
              @select="chooseRecipient"
              @update:model-value="$event === null && clearRecipient()"
            />
          </label>
        </div>
        <div v-else-if="wizardStep === 2" class="grant-form">
          <label class="field">
            <span>{{ t("integrations.operation") }}</span>
            <AsyncEntityPicker
              :key="capabilityContextKey"
              :model-value="capabilityKey"
              :selected="chosenCapability"
              :load-page="loadCapabilities"
              :disabled="!canManageSelected || !recipientCandidate || busy"
              :trigger-label="t('integrations.operation')"
              :placeholder="wizardLabel('chooseOperation')"
              @select="chooseCapability"
              @update:model-value="$event === null && clearCapability()"
            />
          </label>

          <section
            v-if="selectedCapability"
            class="capability-boundary"
            aria-live="polite"
          >
            <header>
              <strong>{{ selectedCapability.name }}</strong>
              <span>{{
                t("integrations.risk." + selectedCapability.risk)
              }}</span>
            </header>
            <p>{{ selectedCapability.description }}</p>
            <dl>
              <div>
                <dt>{{ t("integrations.resourceKind") }}</dt>
                <dd>
                  {{ resourceKindLabel(selectedCapability.resourceKind) }}
                </dd>
              </div>
            </dl>
            <details class="grant-technical-details">
              <summary>{{ t("integrations.technicalDetails") }}</summary>
              <code>{{ selectedCapability.operation }}</code>
            </details>
          </section>

          <KubernetesGrantScopeField
            v-if="selectedCapability?.resourceKind === 'KUBERNETES_TARGET'"
            v-model="kubernetesNamespace"
            :disabled="busy || !canManageSelected"
          />

          <label v-if="selectedCapability" class="field">
            <span>{{ t("integrations.approvalPolicy") }}</span>
            <select
              :id="`${fieldPrefix}-approval-policy`"
              :name="`${fieldPrefix}-approval-policy`"
              :value="selectedApprovalPolicy ?? ''"
              :disabled="
                busy || !canManageSelected || !availableApprovalPolicies.length
              "
              @change="
                changeApprovalPolicy(($event.target as HTMLSelectElement).value)
              "
            >
              <option value="" disabled>
                {{ t("integrations.chooseApprovalPolicy") }}
              </option>
              <option
                v-for="policy in availableApprovalPolicies"
                :key="policy"
                :value="policy"
              >
                {{ approvalPolicyLabel(policy) }}
              </option>
            </select>
            <small>{{ t("integrations.approvalPolicySelectionHelp") }}</small>
          </label>

          <fieldset
            v-if="selectedApprovalPolicy === 'HUMAN_SCOPED'"
            class="capability-boundary"
          >
            <legend>{{ t("integrations.approvalScopeTitle") }}</legend>
            <p>{{ t("integrations.approvalScopeHelp") }}</p>
            <p
              v-if="
                !availableApprovalScopePaths.length &&
                requiredApprovalScopePaths === undefined
              "
            >
              {{ t("integrations.approvalScopeUnavailable") }}
            </p>
            <p v-else-if="!availableApprovalScopePaths.length">
              {{ t("integrations.approvalScopeConnectionOnly") }}
            </p>
            <label
              v-for="path in availableApprovalScopePaths"
              :key="path"
              class="approval-scope-option"
            >
              <input
                type="checkbox"
                :name="`${fieldPrefix}-approval-scope`"
                :value="path"
                :checked="approvalScopePaths.includes(path)"
                :disabled="
                  busy ||
                  !canManageSelected ||
                  requiredApprovalScopePaths?.includes(path) ||
                  (!approvalScopePaths.includes(path) &&
                    approvalScopePaths.length >= 16)
                "
                @change="
                  toggleApprovalScopePath(
                    path,
                    ($event.target as HTMLInputElement).checked,
                  )
                "
              />
              <code>{{ approvalPathLabel(path) }}</code>
            </label>
          </fieldset>

          <dl v-if="capabilityCandidate?.resourceScope" class="grant-summary">
            <dt>{{ t("integrations.resourceScope") }}</dt>
            <dd>{{ scopeSummary(capabilityCandidate.resourceScope) }}</dd>
          </dl>
          <div v-else-if="selectedCapability" class="missing-boundary">
            <LockKeyhole :size="17" aria-hidden="true" />
            <span>{{ t("integrationsRedesign.resourceScopeMissing") }}</span>
          </div>
          <p v-if="!currentGrant?.enabled" class="grant-boundary">
            {{ t("integrations.grantBoundary") }}
          </p>
          <p v-if="currentGrant?.enabled" class="grant-existing-note">
            {{ t("integrationsRedesign.existingGrantHint") }}
          </p>
        </div>
        <div v-else-if="review" class="grant-form">
          <dl class="grant-summary">
            <dt>{{ t("integrations.project") }}</dt>
            <dd>{{ review.projectName }}</dd>
            <dt>{{ wizardLabel("connection") }}</dt>
            <dd>{{ review.connection.name }}</dd>
            <dt>{{ t("integrations.operation") }}</dt>
            <dd>{{ review.operation.name }}</dd>
            <dt>{{ t("integrations.resourceScope") }}</dt>
            <dd>
              {{ resourceKindLabel(review.operation.resourceKind) }}
              <strong>{{ scopeSummary(review.scope) }}</strong>
            </dd>
            <dt>{{ t("integrations.approvalPolicy") }}</dt>
            <dd>
              {{ approvalPolicyLabel(review.input.approvalPolicy) }}
              <ul
                v-if="review.input.approvalScopePaths?.length"
                class="grant-summary-paths"
              >
                <li v-for="path in review.input.approvalScopePaths" :key="path">
                  {{ approvalPathLabel(path) }}
                </li>
              </ul>
            </dd>
          </dl>
          <h3 class="grant-subheading">
            {{ wizardLabel(review.confirmed ? "results" : "recipients") }}
          </h3>
          <ul class="grant-review-results" aria-live="polite">
            <li
              v-for="row in review.recipients"
              :key="row.candidate.recipientRef"
            >
              <span>
                <strong>{{ row.candidate.name }}</strong>
                <small>{{
                  t(
                    `integrationsRedesign.targetKind.${row.candidate.recipientKind}`,
                  )
                }}</small>
              </span>
              <span>
                <span>{{ wizardLabel(row.status) }}</span>
                <small v-if="row.message">{{ row.message }}</small>
              </span>
            </li>
          </ul>
        </div>
        <p v-if="wizardProblem" role="alert">{{ wizardProblem }}</p>
        <p
          v-else-if="
            wizardStep > 0 &&
            !connectionCandidateLoading &&
            !canAdvanceFromConnection
          "
          role="alert"
        >
          {{ wizardLabel("connectionGrantUnavailable") }}
        </p>
      </div>
      <template #actions>
        <button
          v-if="wizardStep > 0 && !review?.confirmed"
          class="button"
          type="button"
          :disabled="wizardBusy"
          @click="goBack"
        >
          {{ wizardLabel("back") }}
        </button>
        <button
          v-if="wizardStep < 2"
          class="button button--primary"
          type="button"
          :disabled="
            wizardBusy ||
            !canAdvanceFromConnection ||
            (wizardStep === 1 &&
              (!projectCandidate?.grantable || !selectedRecipients.length))
          "
          @click="wizardStep += 1"
        >
          {{ t("common.next") }}
        </button>
        <button
          v-else-if="wizardStep === 2"
          class="button button--primary"
          type="button"
          :disabled="wizardBusy || !canAdvanceFromConnection || !selection"
          @click="prepareReview"
        >
          {{ reviewing ? t("common.loading") : t("common.next") }}
        </button>
        <button
          v-else-if="mayConfirm || mayRetry"
          class="button button--primary"
          type="button"
          :disabled="wizardBusy"
          @click="issueGrants"
        >
          {{
            issuing
              ? t("common.loading")
              : mayRetry
                ? wizardLabel("retry")
                : t("common.confirm")
          }}
        </button>
        <button
          v-else
          class="button"
          type="button"
          :disabled="wizardBusy"
          @click="emit('close-wizard')"
        >
          {{ t("common.close") }}
        </button>
      </template>
    </ModalDialog>
  </section>
</template>

<style scoped>
.grants-panel {
  display: grid;
  gap: 14px;
}
.grants-panel :deep(.async-picker__trigger-row) {
  width: 100%;
}
.panel-heading,
.grant-target,
.grant-heading-actions,
.missing-boundary {
  display: flex;
  align-items: center;
  gap: 10px;
}
.capability-boundary {
  display: grid;
  gap: 8px;
  padding: 10px;
  border: 1px solid var(--border);
  border-radius: 7px;
  background: var(--panel);
}
.capability-boundary > header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.capability-boundary > header span {
  color: var(--muted);
  font-size: 0.76rem;
}
.capability-boundary p {
  margin: 0;
  color: var(--muted);
  font-size: 0.8rem;
}
.capability-boundary dl {
  display: grid;
  gap: 5px;
  margin: 0;
}
.capability-boundary dl > div {
  display: grid;
  grid-template-columns: 110px minmax(0, 1fr);
  gap: 8px;
}
.capability-boundary dt {
  color: var(--muted);
  font-size: 0.72rem;
}
.capability-boundary dd {
  overflow-wrap: anywhere;
  margin: 0;
  font-size: 0.72rem;
}
.approval-scope-option {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  min-width: 0;
  font-size: 0.8rem;
}
.approval-scope-option code {
  overflow-wrap: anywhere;
}
.grant-technical-details {
  color: var(--muted);
  font-size: 0.72rem;
}
.grant-technical-details summary {
  cursor: pointer;
}
.grant-technical-details code {
  display: block;
  margin-top: 4px;
  overflow-wrap: anywhere;
}
.panel-heading {
  justify-content: space-between;
  align-items: flex-start;
}
.panel-heading h2,
.panel-heading p,
.grant-empty h3,
.grant-empty p,
.grant-boundary {
  margin-bottom: 0;
}
.panel-heading p,
.grant-empty p,
.result-count,
.grant-boundary {
  color: var(--muted);
}
.grant-workspace,
.grant-list-column {
  min-width: 0;
}
.grant-list-column {
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
}
.grant-list-column {
  max-height: calc(100vh - 250px);
  overflow: auto;
}
.grant-list-toolbar {
  position: sticky;
  z-index: 1;
  top: 0;
  display: grid;
  grid-template-columns: minmax(220px, 1fr) minmax(300px, auto);
  align-items: end;
  gap: 10px;
  padding: 12px 13px;
  border-bottom: 1px solid var(--border);
  background: var(--surface);
}
.grant-search {
  position: relative;
  min-width: 0;
}
.grant-search > svg {
  position: absolute;
  top: 50%;
  left: 10px;
  color: var(--subtle);
  transform: translateY(-50%);
}
.grant-search input {
  padding-left: 34px;
}
.connection-picker {
  display: grid;
  grid-template-columns: auto minmax(180px, 320px);
  align-items: center;
  gap: 10px;
}
.connection-picker > span {
  color: var(--muted);
  font-size: 0.8rem;
}
.grant-table-scroll {
  min-width: 0;
  overflow-x: auto;
}
.grant-table {
  width: 100%;
  min-width: 880px;
  border-collapse: collapse;
  table-layout: fixed;
}
.grant-table th,
.grant-table td {
  padding: 10px 12px;
  border-bottom: 1px solid var(--hairline);
  text-align: left;
  vertical-align: middle;
}
.grant-table th {
  color: var(--muted);
  background: var(--panel);
  font-size: 0.72rem;
  font-weight: 600;
}
.grant-table th:nth-child(1) {
  width: calc((100% - 96px) * 0.36);
}
.grant-table th:nth-child(2) {
  width: calc((100% - 96px) * 0.28);
}
.grant-table th:nth-child(3) {
  width: calc((100% - 96px) * 0.22);
}
.grant-table th:nth-child(4) {
  width: calc((100% - 96px) * 0.14);
}
.grant-table th:nth-child(5) {
  width: 96px;
}
.grant-row {
  height: 68px;
}
.grant-row:hover {
  background: var(--panel);
}
.grant-actions-heading,
.grant-actions {
  text-align: right !important;
}
.grant-action-buttons {
  display: flex;
  justify-content: flex-end;
  gap: 2px;
}
.grant-revoke {
  color: var(--danger);
}
.grant-target {
  min-width: 0;
}
.grant-target-text,
.grant-capability,
.grant-resource {
  display: grid;
  min-width: 0;
  gap: 2px;
}
.grant-target-text > *,
.grant-capability > * {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.grant-target-text > span,
.grant-resource > span {
  color: var(--muted);
  font-size: 0.72rem;
}
.grant-resource-preview {
  overflow-wrap: anywhere;
}
.grant-icon {
  display: inline-grid;
  place-items: center;
  width: 32px;
  height: 32px;
  flex: 0 0 32px;
  border-radius: 7px;
  color: var(--accent-strong);
  background: var(--accent-soft);
}
.grant-form {
  display: grid;
  gap: 14px;
}
.grant-form > p {
  margin: 0;
}
.grant-steps {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 8px;
  padding: 0;
  margin: 0 0 20px;
  list-style: none;
}
.grant-steps li {
  padding: 8px 0;
  border-bottom: 2px solid var(--border);
  color: var(--muted);
}
.grant-steps li[aria-current="step"] {
  border-color: var(--accent-strong);
  color: var(--accent-strong);
  font-weight: 600;
}
.grant-summary {
  display: grid;
  grid-template-columns: minmax(112px, 30%) minmax(0, 1fr);
  gap: 10px 16px;
  margin: 0 0 14px;
}
.grant-summary dt {
  color: var(--muted);
}
.grant-summary dd {
  margin: 0;
  overflow-wrap: anywhere;
}
.grant-summary dd > strong {
  display: block;
}
.grant-summary-paths {
  padding-inline-start: 18px;
  margin: 4px 0 0;
}
.grant-subheading {
  margin: 0;
}
.grant-review-results {
  display: grid;
  gap: 8px;
  padding: 0;
  margin: 0;
  list-style: none;
}
.grant-review-results li {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
  padding: 10px;
  border: 1px solid var(--border);
  border-radius: 7px;
}
.grant-review-results small {
  display: block;
  color: var(--muted);
}
.missing-boundary {
  align-items: flex-start;
  padding: 10px;
  border: 1px solid var(--border);
  border-radius: 7px;
  color: var(--muted);
  background: var(--panel);
  font-size: 0.8rem;
}
.missing-boundary svg {
  flex: 0 0 auto;
}
.grant-empty {
  display: grid;
  justify-items: center;
  gap: 7px;
  padding: 42px 18px;
  text-align: center;
}
.grant-existing-note {
  margin: 0;
  color: var(--muted);
  font-size: 0.78rem;
}
@media (max-width: 1060px) {
  .grant-list-column {
    max-height: none;
  }
}
@media (max-width: 720px) {
  .panel-heading,
  .grant-list-toolbar,
  .connection-picker {
    align-items: stretch;
  }
  .panel-heading {
    flex-direction: column;
  }
  .connection-picker,
  .grant-list-toolbar {
    grid-template-columns: 1fr;
  }
}
@container settings-list (width < 1120px) {
  .grant-target-text > *,
  .grant-capability > * {
    white-space: normal;
    overflow-wrap: anywhere;
  }
}
</style>
