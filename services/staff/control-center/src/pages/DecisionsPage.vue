<script setup lang="ts">
import { useGateDraftRecovery } from "@/features/workboard/gate-draft-recovery";
import GateDraftRecovery from "@/features/workboard/components/GateDraftRecovery.vue";
import { supportViewRef } from "@/shared/api/support-context";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import { hasStageResult } from "@/features/workboard/stage-result";
import DecisionStageResult from "@/features/workboard/components/DecisionStageResult.vue";
import ChatTextReview from "@/features/workboard/components/ChatTextReview.vue";
import {
  reviewCommentTooLong,
  useTextReview,
} from "@/features/workboard/text-review";
import KubernetesChildGatePanel from "@/features/workboard/components/KubernetesChildGatePanel.vue";
import { validKubernetesChildGate } from "@/features/workboard/kubernetes-child-gate";
import { useServerMessage } from "@/shared/ui/server-message";
import VoiceTextarea from "@/shared/ui/VoiceTextarea.vue";
import {
  CalendarClock,
  CheckCircle2,
  ExternalLink,
  FileStack,
  FolderKanban,
  History,
  LoaderCircle,
  MessageSquareWarning,
  ShieldQuestion,
  UserRound,
} from "@lucide/vue";
import {
  computed,
  nextTick,
  onBeforeUnmount,
  onMounted,
  ref,
  useId,
  watch,
} from "vue";
import {
  gateSelection,
  readAddressedGate,
} from "@/features/workboard/gate-navigation";
import { useI18n } from "vue-i18n";
import { RouterLink, useRoute } from "vue-router";

import { usePlatformStore } from "@/features/platform/store";
import IntegrationApprovalConsentFields from "@/features/workboard/components/IntegrationApprovalConsentFields.vue";
import { validIntegrationConsent } from "@/features/workboard/integration-approval-consent";
import type { IntegrationApprovalConsentSelection } from "@/shared/api/generated/openapi/types.gen";
import IntegrationIntentPreview from "@/features/workboard/components/IntegrationIntentPreview.vue";
import {
  canApproveIntegrationPreview,
  integrationEffectPreview,
} from "@/features/workboard/integration-effect-preview";
import { useGateCatalog } from "@/features/workboard/gate-catalog";
import {
  applyReworkRestriction,
  needsManualRepair,
  sameOpenGate,
  useReworkRestrictions,
} from "@/features/workboard/gate-refresh";
import { useGateProjects } from "@/features/workboard/gate-projects";
import GateProjectFilter from "@/features/workboard/components/GateProjectFilter.vue";
import {
  canAttachGateFiles,
  gateScopeKey,
} from "@/features/workboard/gate-scope";
import { workflowRecoveryQuestion } from "@/features/workboard/workflow-recovery-question";
import WorkflowRecoveryNotice from "@/features/workboard/components/WorkflowRecoveryNotice.vue";
import { useWorkflowRecoveryText } from "@/features/workboard/use-workflow-recovery";
import {
  decisionActionLayout,
  decisionHistory,
  decisionInbox,
  groupDecisionInbox,
  requiresDecisionComment,
  type DecisionAction,
  type DecisionInboxItem,
} from "@/features/workboard/model";
import { readAttachmentSet } from "@/shared/api/attachment-sets";
import type {
  AttachmentSet,
  OwnerGate,
} from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { runPath } from "@/shared/routes";
import AsyncState from "@/shared/ui/AsyncState.vue";
import WorkflowReworkPreviewPanel from "@/features/workflows/WorkflowReworkPreviewPanel.vue";
import RepositoryBundleManifest from "@/features/workboard/RepositoryBundleManifest.vue";
import AttachmentComposer from "@/shared/ui/AttachmentComposer.vue";
import type {
  AttachmentComposerHandle,
  AttachmentComposerState,
} from "@/shared/ui/attachment-composer";
import PageFrame from "@/shared/ui/PageFrame.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { useAdaptiveCursorPageSize } from "@/shared/ui/cursor-list";
import { useCursorInfiniteScroll } from "@/shared/ui/async-entity-picker";

const supportReadOnly = Boolean(supportViewRef());
const { reviewReady, markReview } = useTextReview();
const verifiedBundleManifests = ref<Record<string, number>>({});
function requiresBundleManifest(gate: OwnerGate): boolean {
  return (
    gate.integrationIntent?.operation === "github.repository.bundle.publish"
  );
}
function bundleManifestReady(gate: OwnerGate): boolean {
  return (
    !requiresBundleManifest(gate) ||
    verifiedBundleManifests.value[gate.ref] === gate.version
  );
}
function setBundleVerified(gate: OwnerGate, verified: boolean): void {
  if (verified) verifiedBundleManifests.value[gate.ref] = gate.version;
  else Reflect.deleteProperty(verifiedBundleManifests.value, gate.ref);
}
const platform = usePlatformStore();
const route = useRoute();
const i18n = useI18n();
const { locale, t } = i18n;
const projectFilter = ref(
  typeof route.query.projectRef === "string" ? route.query.projectRef : "",
);
let preferredGateRef =
  typeof route.query.gateRef === "string" ? route.query.gateRef : "";
const view = ref<"PENDING" | "HISTORY">("PENDING");
const search = ref("");
const searchInput = ref<HTMLInputElement>();
const searchId = useId();
const hasSearch = computed(() => search.value.trim().length > 0);

function clearSearch(): void {
  search.value = "";
  searchInput.value?.focus();
}
const catalog = useGateCatalog();
const gateProjects = useGateProjects();
const decisionProjects = computed(() =>
  Object.values(gateProjects.projects.value),
);
const decisionListRoot = ref<HTMLElement>();
const decisionListSentinel = ref<HTMLElement>();
const pageSize = useAdaptiveCursorPageSize({
  container: decisionListRoot,
  itemSelector: ".decision-row",
  itemCount: () => catalog.items.value.length,
  estimatedItemHeight: 112,
});
let searchTimer: ReturnType<typeof setTimeout> | undefined;
const addressedGate = ref<OwnerGate>();
const restrictions = useReworkRestrictions();
const pageOwner = ownerRequestSignal();
watch(
  [() => platform.gateList, catalog.items, addressedGate],
  ([live, items, addressed]) => {
    if (pageOwner.aborted) return;
    live.forEach(restrictions.observe);
    items.forEach(restrictions.observe);
    if (addressed) restrictions.observe(addressed);
  },
  { immediate: true, flush: "sync" },
);
watch(
  () => [
    ...catalog.items.value.flatMap((gate) =>
      gate.projectRef ? [gate.projectRef] : [],
    ),
    addressedGate.value?.projectRef ?? "",
  ],
  (refs) => void gateProjects.ensure(refs),
  { immediate: true },
);
function loadCatalog(more = false): Promise<void> {
  if (!more && !projectFilter.value && !search.value.trim()) {
    const snapshot = platform.realtimeSnapshot("RUN");
    catalog.applySnapshot(
      {
        organizationRef: platform.bootstrap?.organizationRef,
        query: "",
        view: view.value,
        pageSize: pageSize.value,
      },
      platform.gateList,
      platform.ownerGateNextPageToken,
    );
    if (!snapshot) catalog.loading.value = true;
    return Promise.resolve();
  }
  return catalog.load(
    {
      organizationRef: platform.bootstrap?.organizationRef,
      projectRef: projectFilter.value || undefined,
      query: search.value,
      view: view.value,
      pageSize: pageSize.value,
    },
    more,
  );
}
useCursorInfiniteScroll({
  cursor: catalog.pageToken,
  root: decisionListRoot,
  sentinel: decisionListSentinel,
  enabled: () =>
    Boolean(catalog.pageToken.value) &&
    !catalog.loading.value &&
    !catalog.problem.value,
  loadMore: () => loadCatalog(true),
});
const selectedRef = ref(preferredGateRef);
const comments = ref<Record<string, string>>({});
// null означает, что нужен новый явный выбор человека.
const decisionDrafts = ref<Record<string, DecisionAction | null>>({});
const validationMessages = ref<Record<string, string>>({});
const attachmentStates = ref<Record<string, AttachmentComposerState>>({});
const selectedAttachmentComposer = ref<AttachmentComposerHandle>();
const decisionResponse = ref<HTMLElement>();
const resolutionAttachmentSets = ref<Record<string, AttachmentSet>>({});
const sourceAttachmentSets = ref<Record<string, AttachmentSet>>({});
const busyRef = ref("");
const problem = ref<AppProblem>();
const successMessage = ref("");
let decisionGeneration = 0;
let pageMounted = false;
let routingProject = false;
const unsubscribeProjectReadback = platform.$onAction(
  ({ name, args, after }) => {
    if (
      name !== "reloadPlatformState" &&
      !(
        name === "reloadPlatformKind" &&
        ["PROJECT", "MEMBERSHIP", "PLATFORM_MEMBERSHIP"].includes(args[0])
      )
    )
      return;
    gateProjects.invalidate();
    after(() => {
      if (!pageMounted) return;
      void gateProjects.ensure([
        ...catalog.items.value.flatMap((gate) =>
          gate.projectRef ? [gate.projectRef] : [],
        ),
        addressedGate.value?.projectRef ?? "",
      ]);
    });
  },
);
const addressedGateLoading = ref(false);
const addressedGateProblem = ref<AppProblem>();
let addressedGateController: AbortController | undefined;

async function loadAddressedGate(): Promise<void> {
  addressedGateController?.abort();
  if (!preferredGateRef) return;
  const reference = preferredGateRef;
  const owner = ownerRequestSignal();
  const previous = platform.gates[reference];
  const couldResolve = previous?.nextActions.includes("RESOLVE_GATE");
  const controller = new AbortController();
  addressedGateController = controller;
  addressedGateLoading.value = true;
  addressedGateProblem.value = undefined;
  try {
    const response = await readAddressedGate(
      reference,
      projectFilter.value || undefined,
      controller.signal,
      platform.bootstrap?.organizationRef,
    );
    if (
      controller.signal.aborted ||
      owner.aborted ||
      !pageMounted ||
      reference !== preferredGateRef
    )
      return;
    const current = platform.gates[reference];
    // Удаление и отзыв во время запроса имеют приоритет над прежним ответом.
    if (
      (previous && !current) ||
      (current &&
        (current.version > response.version ||
          ((couldResolve || current !== previous) &&
            !current.nextActions.includes("RESOLVE_GATE") &&
            response.nextActions.includes("RESOLVE_GATE"))))
    )
      throw new Error("Owner gate readback is outdated");
    const gate = addressedProjection(response);
    view.value = gate.state === "OPEN" ? "PENDING" : "HISTORY";
    platform.gates[gate.ref] = gate;
    addressedGate.value = gate;
    selectedRef.value = gate.ref;
    preferredGateRef = "";
  } catch (error) {
    if (!controller.signal.aborted && !owner.aborted && pageMounted) {
      addressedGateProblem.value = asProblem(error);
      selectedRef.value = "";
      addressedGate.value = undefined;
      if ([403, 404].includes(addressedGateProblem.value.status))
        Reflect.deleteProperty(platform.gates, reference);
    }
  } finally {
    if (addressedGateController === controller)
      addressedGateLoading.value = false;
  }
}
function selectGate(reference: string): void {
  addressedGateController?.abort();
  addressedGateLoading.value = false;
  addressedGateProblem.value = undefined;
  preferredGateRef = "";
  addressedGate.value = undefined;
  selectedRef.value = reference;
}
function selectView(value: "PENDING" | "HISTORY"): void {
  addressedGateController?.abort();
  addressedGate.value = undefined;
  addressedGateProblem.value = undefined;
  addressedGateLoading.value = false;
  preferredGateRef = "";
  selectedRef.value =
    value === view.value ? (visibleItems.value[0]?.gate.ref ?? "") : "";
  view.value = value;
}

function addressedProjection(gate: OwnerGate): OwnerGate {
  return restrictions.restrict(
    applyReworkRestriction(
      applyReworkRestriction(gate, platform.gates[gate.ref]),
      catalog.items.value.find((item) => item.ref === gate.ref),
    ),
  );
}
const inbox = computed(() =>
  decisionInbox(
    catalog.items.value.map((gate) =>
      restrictions.restrict(
        applyReworkRestriction(gate, platform.gates[gate.ref]),
      ),
    ),
    decisionProjects.value,
    projectFilter.value || undefined,
    new Date(),
    platform.runList,
  ),
);
const history = computed(() =>
  decisionHistory(
    catalog.items.value,
    decisionProjects.value,
    projectFilter.value || undefined,
    platform.runList,
  ),
);
const visibleItems = computed(() => {
  const byRef = new Map(
    (view.value === "PENDING" ? inbox.value : history.value).map((item) => [
      item.gate.ref,
      item,
    ]),
  );
  return catalog.items.value.flatMap((gate) => {
    const item = byRef.get(gate.ref);
    return item ? [item] : [];
  });
});
// Объединяем только соседние группы, сохраняя порядок серверных страниц.
const groups = computed(() => {
  const result: ReturnType<typeof groupDecisionInbox> = [];
  for (const item of visibleItems.value) {
    const previous = result.at(-1);
    if (
      previous?.urgency === item.urgency &&
      previous.items[0] &&
      gateScopeKey(previous.items[0].gate) === gateScopeKey(item.gate)
    )
      previous.items.push(item);
    else
      result.push(
        ...groupDecisionInbox([item]).map((group) => ({
          ...group,
          key: item.gate.ref,
        })),
      );
  }
  return result;
});
const selected = computed(() => {
  if (addressedGate.value && addressedGate.value.ref === selectedRef.value) {
    const gate = addressedProjection(addressedGate.value);
    return gate.state === "OPEN"
      ? decisionInbox(
          [gate],
          decisionProjects.value,
          undefined,
          new Date(),
          platform.runList,
        )[0]
      : decisionHistory(
          [gate],
          decisionProjects.value,
          undefined,
          platform.runList,
        )[0];
  }
  return visibleItems.value.find((item) => item.gate.ref === selectedRef.value);
});
const canAttachFiles = computed(
  () =>
    !supportReadOnly &&
    !!selected.value?.canResolve &&
    canAttachGateFiles(selected.value.gate, gateProjects.projects.value),
);
const recoveryText = useWorkflowRecoveryText();
const selectedRecovery = computed(() =>
  selected.value?.hasQuestion
    ? workflowRecoveryQuestion(selected.value.gate)
    : undefined,
);
const selectedIntegrationEffect = computed(() => {
  const intent = selected.value?.gate.integrationIntent;
  return intent ? integrationEffectPreview(intent) : undefined;
});
const selectedApprovalAllowed = computed(() =>
  canApproveIntegrationPreview(selected.value?.gate.integrationIntent),
);
const selectedDecision = computed(() => {
  const gate = selected.value?.gate;
  if (!gate) return undefined;
  const decision = decisionDrafts.value[gate.ref];
  return decision && gate.allowedDecisions.includes(decision)
    ? decision
    : undefined;
});
const selectedAuditEvents = computed(() => {
  if (!selected.value) return [];
  return platform.auditEvents
    .filter((event) => event.resourceRef === selected.value?.gate.ref)
    .sort((left, right) => right.occurredAt.localeCompare(left.occurredAt));
});

watch(
  visibleItems,
  (items) => {
    if (addressedGate.value?.ref === selectedRef.value) return;
    selectedRef.value = gateSelection(
      items.map((item) => item.gate.ref),
      selectedRef.value,
      preferredGateRef,
    );
  },
  { immediate: true },
);

watch(
  projectFilter,
  () => {
    if (!pageMounted || routingProject) return;
    addressedGateController?.abort();
    addressedGateLoading.value = false;
    addressedGateProblem.value = undefined;
    preferredGateRef = "";
    selectedRef.value = "";
    addressedGate.value = undefined;
    void loadCatalog();
  },
  { flush: "sync" },
);
watch(
  () => [route.query.gateRef, route.query.projectRef],
  ([gateRef, projectRef]) => {
    addressedGateController?.abort();
    addressedGateLoading.value = false;
    addressedGateProblem.value = undefined;
    const project = typeof projectRef === "string" ? projectRef : "";
    addressedGate.value = undefined;
    const changedProject = project !== projectFilter.value;
    routingProject = true;
    projectFilter.value = project;
    routingProject = false;
    preferredGateRef = typeof gateRef === "string" ? gateRef : "";
    selectedRef.value = "";
    if (!pageMounted) return;
    if (changedProject)
      void loadCatalog().then(() => {
        if (pageMounted) return loadAddressedGate();
      });
    else if (preferredGateRef) void loadAddressedGate();
    else selectedRef.value = visibleItems.value[0]?.gate.ref ?? "";
  },
);
onBeforeUnmount(() => {
  pageMounted = false;
  pageOwner.removeEventListener("abort", restrictions.clear);
  restrictions.clear();
  decisionGeneration += 1;
  addressedGateController?.abort();
  clearTimeout(searchTimer);
  catalog.reset();
  unsubscribeProjectReadback();
  gateProjects.dispose();
  attachmentLoadGeneration += 1;
});
// При смене полномочий адресная карточка и редактор могут пережить
// замену списка. Привязываем введённые данные к конкретной версии решения.
function forgetDecision(reference: string): void {
  for (const cache of [
    comments,
    decisionDrafts,
    validationMessages,
    attachmentStates,
    sourceAttachmentSets,
    resolutionAttachmentSets,
    integrationConsents,
    verifiedBundleManifests,
  ])
    Reflect.deleteProperty(cache.value, reference);
  if (selectedRef.value === reference) {
    attachmentLoadGeneration += 1;
    selectedAttachmentComposer.value?.clear();
    problem.value = undefined;
  }
  if (addressedGate.value?.ref === reference) selectGate("");
}
watch(
  () => platform.gateList,
  (current, previous) => {
    const known = new Map(current.map((gate) => [gate.ref, gate]));
    for (const gate of previous) {
      const updated = known.get(gate.ref);
      if (!updated) {
        successMessage.value = "";
        if (busyRef.value === gate.ref) decisionGeneration += 1;
      }
      if (
        !updated ||
        updated.version !== gate.version ||
        (gate.nextActions.includes("RESOLVE_GATE") &&
          !updated.nextActions.includes("RESOLVE_GATE"))
      ) {
        if (updated && !sameOpenGate(gate, updated)) restrictions.forget(gate);
        forgetDecision(gate.ref);
      }
    }
  },
);
watch(view, () => {
  if (pageMounted) void loadCatalog();
});
watch(
  () =>
    [
      Boolean(platform.realtimeSnapshot("RUN")),
      platform.gateCatalogRevision,
      ...platform.gateList
        .map((gate) => `${gate.ref}:${String(gate.version)}`)
        .sort(),
    ].join("|"),
  () => {
    if (!projectFilter.value && !search.value.trim()) void loadCatalog();
    else
      catalog.invalidate({
        organizationRef: platform.bootstrap?.organizationRef,
        projectRef: projectFilter.value || undefined,
        query: search.value,
        view: view.value,
        pageSize: pageSize.value,
      });
  },
);
watch(search, () => {
  clearTimeout(searchTimer);
  addressedGate.value = undefined;
  catalog.reset();
  catalog.loading.value = true;
  searchTimer = setTimeout(() => {
    if (pageMounted) void loadCatalog();
  }, 250);
});

function formatDate(value?: string): string {
  if (!value) return "";
  return new Intl.DateTimeFormat(locale.value, {
    dateStyle: "medium",
    timeStyle: "short",
  }).format(new Date(value));
}

function integrationRisk(gate: OwnerGate): string {
  const risk = gate.integrationIntent?.effectPreview.risk;
  return risk === "READ" ||
    risk === "WRITE" ||
    risk === "SENSITIVE" ||
    risk === "DESTRUCTIVE"
    ? risk
    : "UNKNOWN";
}

function decisionTitle(gate: OwnerGate): string {
  if (gate.kubernetesChild) return t("kubernetesChildGate.title");
  if (!gate.integrationIntent) return serverMessage(gate.title);
  const risk = integrationRisk(gate);
  const key =
    risk === "READ"
      ? "decisions.integrationReadTitle"
      : risk === "WRITE"
        ? "decisions.integrationWriteTitle"
        : "decisions.integrationActionTitle";
  return t(key, { connection: gate.integrationIntent.connectionName });
}

function decisionQuestion(item: DecisionInboxItem): string {
  if (item.gate.kubernetesChild) return t("kubernetesChildGate.question");
  if (item.gate.integrationIntent)
    return t("decisions.integrationQuestion", {
      connection: item.gate.integrationIntent.connectionName,
      risk: t(`decisions.integrationRisk.${integrationRisk(item.gate)}`),
    });
  if (!item.hasQuestion) return t("decisions.questionUnavailable");
  return recoveryText(item.gate) ?? serverMessage(item.gate.contextSummary);
}

function projectPath(item: DecisionInboxItem): string | undefined {
  return item.gate.scopeKind === "PROJECT" && item.gate.projectRef
    ? `/projects/${encodeURIComponent(item.gate.projectRef)}`
    : undefined;
}

function runNodePath(item: DecisionInboxItem) {
  return {
    path: runPath(item.gate.runRef, item.gate.projectRef),
    query: { nodeRef: item.gate.nodeRef },
  };
}

let attachmentLoadGeneration = 0;
async function loadDecisionAttachments(gate?: OwnerGate): Promise<void> {
  const generation = ++attachmentLoadGeneration;
  if (!gate) return;
  try {
    const [sourceAttachmentSet, resolutionAttachmentSet] = await Promise.all([
      gate.sourceAttachmentSetRef
        ? readAttachmentSet(gate.sourceAttachmentSetRef)
        : undefined,
      gate.resolutionAttachmentSetRef
        ? readAttachmentSet(gate.resolutionAttachmentSetRef)
        : undefined,
    ]);
    if (generation !== attachmentLoadGeneration) return;
    if (sourceAttachmentSet)
      sourceAttachmentSets.value[gate.ref] = sourceAttachmentSet;
    if (resolutionAttachmentSet)
      resolutionAttachmentSets.value[gate.ref] = resolutionAttachmentSet;
  } catch (error) {
    if (generation === attachmentLoadGeneration)
      problem.value = asProblem(error);
  }
}

async function loadGateAudit(gate?: OwnerGate): Promise<void> {
  if (!gate) return;
  await platform.loadAudit(gate.projectRef, "", 20, gate.ref);
}

function decisionOutcomeState(decision: DecisionAction): OwnerGate["state"] {
  if (decision === "APPROVE") return "APPROVED";
  if (decision === "REQUEST_CHANGES") return "CHANGES_REQUESTED";
  if (decision === "REJECT") return "REJECTED";
  return "CANCELLED";
}

function decisionConsequence(
  gate: OwnerGate,
  decision: DecisionAction,
): string {
  const exact = gate.decisionConsequences.find(
    (consequence) => consequence.decision === decision,
  );
  if (exact?.safeSummary.trim()) return serverMessage(exact.safeSummary);
  if (decision === "APPROVE")
    return (
      (gate.consequencesSummary.trim() &&
        serverMessage(gate.consequencesSummary)) ||
      t("decisions.consequencesUnavailable")
    );
  if (decision === "REQUEST_CHANGES") return t("decisions.changesConsequence");
  if (decision === "REJECT") return t("decisions.rejectConsequence");
  return t("decisions.cancelConsequence");
}

function decisionCommentLabel(decision?: DecisionAction): string {
  if (!decision) return t("decisions.comment");
  if (decision === "REQUEST_CHANGES") return t("decisions.changesComment");
  if (decision === "REJECT") return t("decisions.rejectComment");
  if (decision === "CANCEL") return t("decisions.cancelComment");
  return t("decisions.approveComment");
}

function decisionCommentPlaceholder(decision?: DecisionAction): string {
  if (decision === "REQUEST_CHANGES") return t("decisions.changesPlaceholder");
  if (decision === "REJECT") return t("decisions.rejectPlaceholder");
  return t("decisions.commentPlaceholder");
}

function selectDecision(gate: OwnerGate, decision: DecisionAction): void {
  decisionDrafts.value[gate.ref] = decision;
  Reflect.deleteProperty(validationMessages.value, gate.ref);
}

function clearValidation(gateRef: string): void {
  Reflect.deleteProperty(validationMessages.value, gateRef);
}

const integrationConsents = ref<
  Record<string, IntegrationApprovalConsentSelection>
>({});
async function chooseIntegrationDecision(
  gate: OwnerGate,
  decision: "APPROVE" | "REJECT",
): Promise<void> {
  selectDecision(gate, decision);
  if (
    decision === "APPROVE" &&
    bundleManifestReady(gate) &&
    validIntegrationConsent(
      gate.integrationIntent,
      integrationConsents.value[gate.ref],
    )
  ) {
    await decide(gate);
    return;
  }
  await nextTick();
  decisionResponse.value?.scrollIntoView({ block: "start" });
  if (decision === "REJECT")
    decisionResponse.value?.querySelector("textarea")?.focus();
}
function currentDecision(gate: OwnerGate, decision: DecisionAction): boolean {
  const current = selected.value;
  if (
    pageOwner.aborted ||
    supportReadOnly ||
    supportViewRef() ||
    platform.bootstrap?.supportViewRef ||
    !current?.canResolve ||
    !sameOpenGate(gate, current.gate) ||
    selectedDecision.value !== decision ||
    !reviewReady(current.gate) ||
    !current.gate.allowedDecisions.includes(decision)
  )
    return false;
  const live = platform.gates[gate.ref];
  return (
    !live ||
    (sameOpenGate(gate, live) &&
      live.nextActions.includes("RESOLVE_GATE") &&
      live.allowedDecisions.includes(decision))
  );
}
const gateRecovery = useGateDraftRecovery(
  comments,
  () => platform.bootstrap,
  () => {
    if (supportReadOnly) return [];
    const items = visibleItems.value
      .filter((item) => item.canResolve)
      .map((item) => item.gate);
    const current = selected.value;
    if (current?.canResolve)
      return [
        current.gate,
        ...items.filter((gate) => gate.ref !== current.gate.ref),
      ];
    return items;
  },
  () => route.fullPath,
  () => {
    decisionGeneration++;
    integrationConsents.value = {};
    verifiedBundleManifests.value = {};
    attachmentStates.value = {};
    for (const key of Object.keys(decisionDrafts.value))
      decisionDrafts.value[key] = null;
    if (selected.value) markReview(selected.value.gate, false);
    problem.value = undefined;
    successMessage.value = "";
  },
  {
    sources: () => [
      ...platform.gateList,
      ...catalog.items.value,
      ...(addressedGate.value ? [addressedGate.value] : []),
    ],
    observe: restrictions.observe,
    restored: (reference) => {
      decisionDrafts.value[reference] = null;
    },
  },
);
async function decide(gate: OwnerGate): Promise<void> {
  if (gateRecovery.blocked.value) return;
  gateRecovery.dismiss();
  const decision = selectedDecision.value;
  if (
    !decision ||
    !currentDecision(gate, decision) ||
    !validKubernetesChildGate(gate) ||
    !reviewReady(gate) ||
    !gate.nextActions.includes("RESOLVE_GATE") ||
    !gate.allowedDecisions.includes(decision)
  )
    return;
  if (
    decision === "APPROVE" &&
    (!bundleManifestReady(gate) ||
      !canApproveIntegrationPreview(gate.integrationIntent))
  )
    return;
  if (
    decision === "APPROVE" &&
    !validIntegrationConsent(
      gate.integrationIntent,
      integrationConsents.value[gate.ref],
    )
  )
    return;
  const selectedIntegrationConsent = gate.kubernetesChild
    ? undefined
    : integrationConsents.value[gate.ref];
  const integrationApproval =
    decision === "APPROVE" && selectedIntegrationConsent
      ? { ...selectedIntegrationConsent }
      : undefined;
  const draft = comments.value[gate.ref] ?? "";
  if (reviewCommentTooLong(draft)) {
    validationMessages.value[gate.ref] = t("decisions.commentTooLong");
    return;
  }
  const comment = gate.textReview ? draft : draft.trim();
  if (requiresDecisionComment(decision) && !comment.trim()) {
    validationMessages.value[gate.ref] =
      decision === "REQUEST_CHANGES"
        ? t("decisions.changesRequired")
        : t("decisions.rejectionRequired");
    return;
  }
  if (!attachmentsReady(gate.ref)) {
    validationMessages.value[gate.ref] = t("decisions.attachmentsPending");
    return;
  }
  if (busyRef.value) return;
  const generation = ++decisionGeneration;
  const owner = ownerRequestSignal();
  const active = () => generation === decisionGeneration && !owner.aborted;
  if (!active()) return;
  const composer = selectedAttachmentComposer.value;
  const submitted = { ...gate };
  busyRef.value = gate.ref;
  problem.value = undefined;
  successMessage.value = "";
  Reflect.deleteProperty(validationMessages.value, gate.ref);
  try {
    const attachmentSetRef = await composer?.finalize();
    if (
      !active() ||
      !currentDecision(submitted, decision) ||
      !attachmentsReady(submitted.ref) ||
      (decision === "APPROVE" && !bundleManifestReady(submitted)) ||
      (attachmentSetRef && !canAttachFiles.value)
    )
      return;
    await platform.decide(submitted, {
      decision,
      ...(comment ? { comment } : {}),
      ...(attachmentSetRef ? { attachmentSetRef } : {}),
      ...(integrationApproval ? { integrationApproval } : {}),
    });
    if (!active()) return;
    composer?.clear();
    successMessage.value = t("decisions.applied", {
      decision: decisionLabel(decision),
      title: decisionTitle(gate),
    });
    Reflect.deleteProperty(comments.value, gate.ref);
    Reflect.deleteProperty(decisionDrafts.value, gate.ref);
    Reflect.deleteProperty(validationMessages.value, gate.ref);
    Reflect.deleteProperty(attachmentStates.value, gate.ref);
    addressedGate.value = undefined;
    await loadCatalog();
  } catch (error) {
    if (!active()) return;
    problem.value = asProblem(error);
    if (problem.value.kind === "conflict") await loadCatalog();
  } finally {
    busyRef.value = "";
  }
}

function attachmentsReady(gateRef: string): boolean {
  return (
    !canAttachFiles.value || (attachmentStates.value[gateRef]?.ready ?? true)
  );
}

watch(
  () => selected.value?.gate,
  (gate) => {
    if (gate) {
      const chosen = decisionDrafts.value[gate.ref];
      if (chosen === undefined)
        decisionDrafts.value[gate.ref] =
          gateRecovery.blocked.value || needsManualRepair(gate)
            ? null
            : (decisionActionLayout(gate).primary ?? null);
      else if (chosen && !gate.allowedDecisions.includes(chosen)) {
        decisionDrafts.value[gate.ref] = null;
        clearValidation(gate.ref);
      }
    }
    void loadDecisionAttachments(gate);
    if (pageMounted) void loadGateAudit(gate);
  },
  { immediate: true },
);

function decisionLabel(decision: DecisionAction): string {
  if (decision === "APPROVE") return t("common.approve");
  if (decision === "REQUEST_CHANGES") return t("common.requestChanges");
  if (decision === "REJECT") return t("common.reject");
  return t("common.cancel");
}

function submitActionClass(decision?: DecisionAction): string[] {
  return [
    "button",
    decision === "REJECT" || decision === "CANCEL"
      ? "button--danger"
      : "button--primary",
  ];
}

onMounted(() => {
  pageOwner.addEventListener("abort", restrictions.clear, { once: true });
  pageMounted = true;
  void loadCatalog().then(async () => {
    if (!pageMounted) return;
    await loadAddressedGate();
    // eslint-disable-next-line @typescript-eslint/no-unnecessary-condition -- onBeforeUnmount меняет флаг во время await.
    if (pageMounted) await loadGateAudit(selected.value?.gate);
  });
});
const serverMessage = useServerMessage();
</script>

<template>
  <GateDraftRecovery
    v-if="gateRecovery.blocked.value"
    :recovery="gateRecovery"
  />
  <PageFrame
    v-else
    :title="$t('decisions.title')"
    :subtitle="$t('decisions.subtitle')"
  >
    <div class="decision-toolbar">
      <div class="decision-toolbar__filters">
        <div class="decision-view-switch" role="group">
          <button
            class="button"
            type="button"
            :aria-pressed="view === 'PENDING'"
            :aria-label="$t('decisions.pendingAccessible')"
            :title="$t('decisions.pendingAccessible')"
            :disabled="addressedGateLoading"
            @click="selectView('PENDING')"
          >
            {{ $t("decisions.pending") }}
          </button>
          <button
            class="button"
            type="button"
            :aria-pressed="view === 'HISTORY'"
            :disabled="addressedGateLoading"
            @click="selectView('HISTORY')"
          >
            {{ $t("decisions.history") }}
          </button>
        </div>
        <GateProjectFilter v-model="projectFilter" />
      </div>
      <label :for="searchId"
        ><span>{{ $t("decisions.search") }}</span
        ><input
          :id="searchId"
          ref="searchInput"
          v-model="search"
          name="decision-search"
          type="search"
          :placeholder="$t('decisions.searchPlaceholder')"
          maxlength="200"
      /></label>
      <span
        v-if="catalog.total.value !== undefined"
        class="decision-toolbar__count"
      >
        {{
          $t(
            view === "PENDING"
              ? "decisions.pendingCount"
              : "decisions.historyCount",
            { count: catalog.total.value },
          )
        }}
      </span>
    </div>

    <ProblemNotice v-if="problem" :problem="problem" compact />
    <ProblemNotice
      v-if="addressedGateProblem"
      :problem="addressedGateProblem"
      compact
      @retry="loadAddressedGate"
    />
    <p v-if="gateRecovery.state.value === 'restored'" role="status">
      {{ $t("decisions.draftRestored") }}
    </p>
    <div v-if="successMessage" class="decision-success" role="status">
      <CheckCircle2 :size="18" aria-hidden="true" />
      <span>{{ successMessage }}</span>
    </div>
    <AsyncState
      :loading="
        (catalog.loading.value && !catalog.items.value.length && !selected) ||
        platform.loading.runs
      "
      :problem="catalog.problem.value"
      :empty="visibleItems.length === 0 && !selected"
      :empty-title="
        $t(
          hasSearch
            ? 'decisions.searchEmpty'
            : view === 'PENDING'
              ? 'decisions.emptyTitle'
              : 'decisions.historyEmpty',
        )
      "
      :empty-text="
        $t(
          hasSearch
            ? 'decisions.searchEmptyText'
            : view === 'PENDING'
              ? projectFilter
                ? 'decisions.emptyText'
                : 'decisions.emptyTextAll'
              : projectFilter
                ? 'decisions.historyEmptyText'
                : 'decisions.historyEmptyTextAll',
        )
      "
      @retry="loadCatalog()"
    >
      <template v-if="hasSearch" #empty-action>
        <button class="button" type="button" @click="clearSearch">
          {{ $t("decisions.clearSearch") }}
        </button>
      </template>
      <div class="decision-inbox">
        <div ref="decisionListRoot" class="decision-list">
          <section v-for="group in groups" :key="group.key">
            <header class="decision-group-header">
              <span
                v-if="view === 'PENDING'"
                class="decision-urgency"
                :class="`decision-urgency--${group.urgency.toLowerCase()}`"
              >
                {{ $t(`decisions.urgency.${group.urgency}`) }}
              </span>
              <strong>
                {{
                  group.items[0]?.gate.scopeKind === "ORGANIZATION"
                    ? $t("decisions.organizationScope")
                    : (group.project?.name ??
                      $t("decisions.projectUnavailable"))
                }}
              </strong>
              <span class="decision-group-header__count">
                {{ group.items.length }}
              </span>
            </header>
            <div role="list">
              <div
                v-for="item in group.items"
                :key="item.gate.ref"
                role="listitem"
              >
                <button
                  class="decision-row"
                  :class="{
                    'decision-row--selected': selectedRef === item.gate.ref,
                  }"
                  type="button"
                  :aria-current="
                    selectedRef === item.gate.ref ? 'true' : undefined
                  "
                  @click="selectGate(item.gate.ref)"
                >
                  <span class="decision-row__icon">
                    <ShieldQuestion :size="18" aria-hidden="true" />
                  </span>
                  <span class="decision-row__copy">
                    <strong>{{ decisionTitle(item.gate) }}</strong>
                    <span>{{ decisionQuestion(item) }}</span>
                    <small
                      v-if="item.hasConsequences"
                      class="decision-row__impact"
                    >
                      {{
                        $t("decisions.consequenceSummary", {
                          summary: serverMessage(item.gate.consequencesSummary),
                        })
                      }}
                    </small>
                    <small>
                      {{ item.gate.requestedBy.displayName }} ·
                      {{ formatDate(item.gate.openedAt) }}
                      <template v-if="item.gate.expiresAt">
                        ·
                        {{
                          $t("decisions.dueAt", {
                            date: formatDate(item.gate.expiresAt),
                          })
                        }}
                      </template>
                    </small>
                    <small class="decision-row__route">
                      <template v-if="item.run">
                        {{ item.run.target.displayName }} ·
                        {{ item.run.title || $t("decisions.openRun") }}
                      </template>
                      <template v-else>{{ $t("decisions.openRun") }}</template>
                    </small>
                  </span>
                  <span class="decision-row__status">
                    <StatusBadge :state="item.gate.state" />
                  </span>
                </button>
              </div>
            </div>
          </section>
          <div
            v-if="catalog.pageToken.value"
            ref="decisionListSentinel"
            class="decision-list__sentinel"
            role="status"
          >
            <span v-if="catalog.loading.value">{{ $t("common.loading") }}</span>
          </div>
        </div>

        <aside v-if="selected" class="decision-detail">
          <header class="decision-detail__header">
            <div>
              <p class="eyebrow">{{ $t("decisions.question") }}</p>
              <h2>{{ decisionTitle(selected.gate) }}</h2>
            </div>
            <StatusBadge :state="selected.gate.state" />
          </header>

          <dl class="decision-meta">
            <div>
              <dt>
                <FolderKanban :size="15" aria-hidden="true" />{{
                  $t(
                    selected.gate.scopeKind === "ORGANIZATION"
                      ? "decisions.scope"
                      : "app.project",
                  )
                }}
              </dt>
              <dd>
                <RouterLink
                  v-if="projectPath(selected)"
                  :to="projectPath(selected)!"
                >
                  {{
                    selected.project?.name ?? $t("decisions.projectUnavailable")
                  }}
                </RouterLink>
                <span v-else>{{ $t("decisions.organizationScope") }}</span>
              </dd>
            </div>
            <div>
              <dt>
                <ExternalLink :size="15" aria-hidden="true" />{{
                  $t("decisions.run")
                }}
              </dt>
              <dd>
                <span v-if="selected.run" class="decision-target">
                  {{ selected.run.target.displayName }}
                </span>
                <RouterLink :to="runNodePath(selected)">
                  {{ selected.run?.title ?? $t("decisions.openRun") }}
                </RouterLink>
              </dd>
            </div>
            <div>
              <dt>
                <UserRound :size="15" aria-hidden="true" />{{
                  $t("decisions.requestedBy")
                }}
              </dt>
              <dd>{{ selected.gate.requestedBy.displayName }}</dd>
            </div>
            <div v-if="selectedIntegrationEffect">
              <dt>{{ $t("decisions.integrationOperation") }}</dt>
              <dd>
                {{
                  selectedIntegrationEffect.operationLabel ??
                  (selectedIntegrationEffect.commentIssue
                    ? $t("decisions.integrationIssueComment", {
                        issue: selectedIntegrationEffect.commentIssue,
                      })
                    : $t("integrationsRedesign.effectPreview"))
                }}
              </dd>
            </div>
            <div v-if="selectedIntegrationEffect">
              <dt>{{ $t("decisions.integrationTarget") }}</dt>
              <dd>
                {{
                  selectedIntegrationEffect.targetLabel ??
                  $t("common.unavailable")
                }}
              </dd>
            </div>
          </dl>

          <section
            v-if="selectedIntegrationEffect"
            class="decision-integration-summary"
          >
            <p>
              {{
                selectedIntegrationEffect.summary ??
                serverMessage(selected.gate.consequencesSummary)
              }}
            </p>
            <div
              v-if="!supportReadOnly && selected.canResolve"
              class="decision-actions decision-actions--quick"
            >
              <button
                v-if="selected.gate.allowedDecisions.includes('APPROVE')"
                class="button button--primary"
                type="button"
                :disabled="
                  busyRef === selected.gate.ref || !selectedApprovalAllowed
                "
                @click="chooseIntegrationDecision(selected.gate, 'APPROVE')"
              >
                {{ $t("common.approve") }}
              </button>
              <button
                v-if="selected.gate.allowedDecisions.includes('REJECT')"
                class="button button--danger"
                type="button"
                :disabled="busyRef === selected.gate.ref"
                @click="chooseIntegrationDecision(selected.gate, 'REJECT')"
              >
                {{ $t("common.reject") }}
              </button>
            </div>
            <p
              v-if="
                !supportReadOnly &&
                selected.canResolve &&
                !selectedApprovalAllowed
              "
              class="decision-validation"
              role="status"
            >
              {{ $t("decisions.integrationPreviewApprovalBlocked") }}
            </p>
          </section>

          <IntegrationIntentPreview
            v-if="selected.gate.integrationIntent"
            :intent="selected.gate.integrationIntent"
            details-only
          />

          <dl class="decision-meta">
            <div>
              <dt>{{ $t("runs.sessionNode") }}</dt>
              <dd>
                <span v-if="selected.run">
                  {{ selected.run.target.displayName }} ·
                  {{ $t("runs.attempt", { attempt: selected.run.attempt }) }}
                </span>
                <span v-else>{{ $t("common.unavailable") }}</span>
              </dd>
            </div>
            <div>
              <dt>{{ $t("runs.context") }}</dt>
              <dd>
                <RouterLink :to="runNodePath(selected)">
                  {{ $t("decisions.openNode") }}
                </RouterLink>
              </dd>
            </div>
            <div>
              <dt>
                <UserRound :size="15" aria-hidden="true" />{{
                  $t("decisions.runInitiator")
                }}
              </dt>
              <dd>
                {{
                  selected.run?.initiator.displayName ??
                  $t("decisions.notProvided")
                }}
              </dd>
            </div>
            <div>
              <dt>
                <CalendarClock :size="15" aria-hidden="true" />{{
                  $t("decisions.openedAt")
                }}
              </dt>
              <dd>{{ formatDate(selected.gate.openedAt) }}</dd>
            </div>
            <div>
              <dt>
                <CalendarClock :size="15" aria-hidden="true" />{{
                  $t("decisions.deadline")
                }}
              </dt>
              <dd>
                <span>
                  {{
                    selected.gate.expiresAt
                      ? formatDate(selected.gate.expiresAt)
                      : $t("decisions.noDeadline")
                  }}
                </span>
                <span
                  v-if="view === 'PENDING'"
                  class="decision-deadline-urgency"
                  :class="`decision-urgency--${selected.urgency.toLowerCase()}`"
                >
                  {{ $t(`decisions.urgency.${selected.urgency}`) }}
                </span>
              </dd>
            </div>
            <div>
              <dt>
                <FileStack :size="15" aria-hidden="true" />{{
                  view === "HISTORY"
                    ? $t("decisions.resolutionAttachments")
                    : $t("decisions.requestAttachments")
                }}
              </dt>
              <dd>
                <span
                  v-if="
                    view === 'HISTORY'
                      ? resolutionAttachmentSets[selected.gate.ref]
                      : sourceAttachmentSets[selected.gate.ref]
                  "
                  class="decision-attachment-summary"
                >
                  {{
                    $t("decisions.evidenceCount", {
                      count:
                        (view === "HISTORY"
                          ? resolutionAttachmentSets[selected.gate.ref]
                          : sourceAttachmentSets[selected.gate.ref]
                        )?.itemCount ?? 0,
                    })
                  }}
                </span>
                <span v-else-if="view === 'HISTORY'">{{
                  $t("decisions.noEvidence")
                }}</span>
                <span v-else>{{ $t("decisions.noEvidence") }}</span>
              </dd>
            </div>
          </dl>

          <section class="decision-copy">
            <h3>{{ $t("decisions.fullQuestion") }}</h3>
            <!-- При закрытии обе проверки отзывают допуск своей карточки.
                 К этому моменту выбор уже мог измениться или исчезнуть. -->
            <ChatTextReview
              v-if="selected.gate.textReview"
              :key="
                [
                  selected.gate.ref,
                  selected.gate.version,
                  selected.gate.textReview.sha256,
                ].join(':')
              "
              :gate="selected.gate"
              :onVerified="markReview.bind(null, selected.gate)"
            />
            <DecisionStageResult
              v-else-if="hasStageResult(selected.gate)"
              :key="`${selected.gate.ref}:${selected.gate.version}`"
              :gate="selected.gate"
              :read="platform.readRunWorkspace"
            />
            <WorkflowRecoveryNotice
              v-else-if="selectedRecovery"
              :gate="selected.gate"
            />
            <p v-else>
              {{ decisionQuestion(selected) }}
            </p>
          </section>
          <section class="decision-copy decision-copy--consequences">
            <h3>{{ $t("decisions.consequences") }}</h3>
            <p>
              {{
                selected.hasConsequences
                  ? serverMessage(selected.gate.consequencesSummary)
                  : $t("decisions.consequencesUnavailable")
              }}
            </p>
          </section>

          <WorkflowReworkPreviewPanel :gate="selected.gate" />
          <RepositoryBundleManifest
            v-if="requiresBundleManifest(selected.gate)"
            :key="`${selected.gate.ref}:${selected.gate.version}`"
            :gate-ref="selected.gate.ref"
            :gate-version="selected.gate.version"
            :onVerified="setBundleVerified.bind(null, selected.gate)"
          />
          <KubernetesChildGatePanel :gate="selected.gate" />
          <section
            class="decision-audit"
            aria-labelledby="decision-audit-title"
          >
            <header>
              <h3 id="decision-audit-title">
                <History :size="16" aria-hidden="true" />
                {{ $t("decisions.auditTitle") }}
              </h3>
              <span v-if="platform.loading.audit">{{
                $t("common.loading")
              }}</span>
              <span v-else>{{ selectedAuditEvents.length }}</span>
            </header>
            <ProblemNotice
              v-if="platform.problems.audit"
              :problem="platform.problems.audit"
              compact
            />
            <ol v-else-if="selectedAuditEvents.length">
              <li v-for="event in selectedAuditEvents" :key="event.ref">
                <time :datetime="event.occurredAt">{{
                  formatDate(event.occurredAt)
                }}</time>
                <strong>{{ event.initiator.displayName }}</strong>
                <span>{{ serverMessage(event.safeSummary) }}</span>
                <code>{{ event.action }} · {{ event.outcome }}</code>
              </li>
            </ol>
            <p v-else-if="!platform.loading.audit" class="audit-unavailable">
              {{ $t("decisions.auditEmpty") }}
            </p>
          </section>

          <section v-if="view === 'HISTORY'" class="decision-copy">
            <h3>{{ $t("decisions.outcome") }}</h3>
            <p>
              <StatusBadge :state="selected.gate.state" />
              <template v-if="selected.gate.decidedBy">
                · {{ selected.gate.decidedBy.displayName }}
              </template>
              <template v-if="selected.gate.decidedAt">
                · {{ formatDate(selected.gate.decidedAt) }}
              </template>
            </p>
            <p
              v-if="selected.gate.decisionComment"
              :class="{ 'review-feedback': selected.gate.textReview }"
            >
              {{
                selected.gate.textReview
                  ? selected.gate.decisionComment
                  : serverMessage(selected.gate.decisionComment)
              }}
            </p>
          </section>

          <div
            v-if="
              !supportReadOnly &&
              selected.canResolve &&
              reviewReady(selected.gate)
            "
            ref="decisionResponse"
            class="decision-response"
          >
            <IntegrationApprovalConsentFields
              v-if="selected.gate.integrationIntent"
              :key="`${selected.gate.ref}:${selected.gate.version}`"
              v-model="integrationConsents[selected.gate.ref]"
              :intent="selected.gate.integrationIntent"
              :disabled="busyRef === selected.gate.ref"
            />
            <fieldset
              class="decision-options"
              :disabled="busyRef === selected.gate.ref"
            >
              <legend>{{ $t("decisions.allowedOptions") }}</legend>
              <label
                v-for="decision in selected.gate.allowedDecisions"
                :key="decision"
                class="decision-option"
                :class="{
                  'decision-option--selected': selectedDecision === decision,
                  'decision-option--danger':
                    decision === 'REJECT' || decision === 'CANCEL',
                }"
              >
                <input
                  type="radio"
                  :name="`decision-${selected.gate.ref}`"
                  :value="decision"
                  :checked="selectedDecision === decision"
                  :disabled="decision === 'APPROVE' && !selectedApprovalAllowed"
                  @change="selectDecision(selected.gate, decision)"
                />
                <span class="decision-option__copy">
                  <strong>{{ decisionLabel(decision) }}</strong>
                  <span>{{
                    decisionConsequence(selected.gate, decision)
                  }}</span>
                  <small v-if="requiresDecisionComment(decision)">
                    {{ $t("decisions.commentRequired") }}
                  </small>
                </span>
                <StatusBadge :state="decisionOutcomeState(decision)" />
              </label>
            </fieldset>
            <label class="field decision-comment">
              <span>
                {{ decisionCommentLabel(selectedDecision) }}
                <strong v-if="requiresDecisionComment(selectedDecision)">
                  {{ $t("common.required") }}
                </strong>
              </span>
              <VoiceTextarea
                v-model="comments[selected.gate.ref]"
                :required="requiresDecisionComment(selectedDecision)"
                :disabled="busyRef === selected.gate.ref"
                :aria-invalid="Boolean(validationMessages[selected.gate.ref])"
                :placeholder="decisionCommentPlaceholder(selectedDecision)"
                @input="clearValidation(selected.gate.ref)"
              />
            </label>
            <AttachmentComposer
              v-if="canAttachFiles"
              :key="selected.gate.ref"
              ref="selectedAttachmentComposer"
              purpose="OWNER_GATE_MESSAGE"
              :project-ref="selected.gate.projectRef"
              :disabled="busyRef === selected.gate.ref"
              @change="attachmentStates[selected.gate.ref] = $event"
            />
            <div
              v-if="validationMessages[selected.gate.ref]"
              class="decision-validation"
              role="alert"
            >
              <MessageSquareWarning :size="17" aria-hidden="true" />
              {{ validationMessages[selected.gate.ref] }}
            </div>
            <div class="decision-actions">
              <button
                v-if="selectedDecision"
                :class="submitActionClass(selectedDecision)"
                type="button"
                :disabled="
                  busyRef === selected.gate.ref ||
                  !attachmentsReady(selected.gate.ref) ||
                  (selectedDecision === 'APPROVE' &&
                    (!selectedApprovalAllowed ||
                      !bundleManifestReady(selected.gate) ||
                      !validIntegrationConsent(
                        selected.gate.integrationIntent,
                        integrationConsents[selected.gate.ref],
                      )))
                "
                :aria-busy="busyRef === selected.gate.ref"
                @click="decide(selected.gate)"
              >
                <LoaderCircle
                  v-if="busyRef === selected.gate.ref"
                  class="decision-spin"
                  :size="16"
                  aria-hidden="true"
                />
                {{
                  busyRef === selected.gate.ref
                    ? $t("decisions.applying")
                    : decisionLabel(selectedDecision)
                }}
              </button>
              <span>
                {{
                  $t("decisions.versionNotice", {
                    version: selected.gate.version,
                  })
                }}
              </span>
            </div>
          </div>
          <div
            v-else-if="
              view === 'PENDING' && !supportReadOnly && !selected.canResolve
            "
            class="decision-unavailable"
            role="status"
          >
            <strong>{{ $t("decisions.actionsUnavailable") }}</strong>
            <p>{{ $t("decisions.actionsUnavailableText") }}</p>
          </div>
        </aside>
      </div>
    </AsyncState>
  </PageFrame>
</template>

<style scoped>
.decision-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
  margin-bottom: 14px;
}
.decision-toolbar__filters {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: 12px;
}
.decision-toolbar label {
  position: relative;
  display: block;
  min-width: 0;
  max-width: min(100%, 480px);
  flex: 1 1 340px;
  font-size: 0.78rem;
  font-weight: 600;
}
.decision-toolbar label > span {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
  white-space: nowrap;
}
.decision-toolbar label input {
  width: 100%;
}
.decision-toolbar__filters :deep(.async-picker__trigger) {
  min-height: 32px;
  height: 32px;
  padding: 5px 11px;
}
.decision-view-switch {
  display: flex;
}
.decision-view-switch .button {
  min-width: 112px;
  white-space: nowrap;
  border-radius: 0;
}
.decision-view-switch .button:first-child {
  border-radius: 7px 0 0 7px;
}
.decision-view-switch .button:last-child {
  border-radius: 0 7px 7px 0;
}
.decision-view-switch .button[aria-pressed="true"] {
  border-color: var(--accent);
  background: var(--accent-soft);
  color: var(--accent-strong);
}
.decision-toolbar select {
  min-height: var(--control-height);
}
.decision-toolbar__count {
  margin-inline-start: auto;
  color: var(--muted);
}
.decision-success {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 10px;
  padding: 10px 12px;
  border: 1px solid color-mix(in srgb, var(--success) 32%, var(--border));
  border-radius: 8px;
  color: var(--text-secondary);
  background: var(--success-soft);
}
.decision-success svg {
  flex: 0 0 auto;
  color: var(--success);
}
.decision-inbox {
  display: grid;
  min-height: min(720px, calc(100vh - 230px));
  grid-template-columns: minmax(360px, 440px) minmax(0, 1fr);
  overflow: hidden;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
}
.decision-list {
  max-height: 72vh;
  overflow: auto;
  border-right: 1px solid var(--border);
}
.decision-list__sentinel {
  min-height: 1px;
}
.decision-list > section + section {
  border-top: 1px solid var(--border-strong);
}
.decision-group-header {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto;
  align-items: center;
  gap: 5px 8px;
  padding: 11px 14px;
  border-bottom: 1px solid var(--hairline);
  background: var(--panel);
}
.decision-group-header__count {
  color: var(--muted);
  font-size: 0.78rem;
  font-variant-numeric: tabular-nums;
}
.decision-row {
  display: grid;
  width: 100%;
  grid-template-columns: auto minmax(0, 1fr) auto;
  align-items: start;
  gap: 11px;
  min-height: 112px;
  padding: 14px;
  border: 0;
  border-bottom: 1px solid var(--hairline);
  color: inherit;
  background: var(--surface);
  text-align: left;
  cursor: pointer;
}
.decision-row:hover,
.decision-row--selected {
  background: var(--accent-soft);
}
.decision-row__icon {
  display: grid;
  place-items: center;
  width: 34px;
  height: 34px;
  border-radius: 8px;
  color: var(--warning);
  background: var(--warning-soft);
}
.decision-row__copy {
  display: grid;
  min-width: 0;
  gap: 4px;
}
.decision-row__copy > span {
  display: -webkit-box;
  overflow: hidden;
  color: var(--muted);
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
}
.decision-row__copy small {
  color: var(--subtle);
}
.decision-row__copy .decision-row__impact {
  display: -webkit-box;
  overflow: hidden;
  color: var(--muted);
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
}
.decision-row__copy .decision-row__route {
  overflow: hidden;
  color: var(--muted);
  text-overflow: ellipsis;
  white-space: nowrap;
}
.decision-row__status {
  display: grid;
  justify-items: end;
  gap: 7px;
}
.decision-urgency {
  padding: 3px 7px;
  border-radius: 999px;
  color: var(--warning);
  background: var(--warning-soft);
  font-size: 0.7rem;
  font-weight: 700;
}
.decision-urgency--overdue {
  color: var(--danger);
  background: var(--danger-soft);
}
.decision-detail {
  min-width: 0;
  max-height: 72vh;
  overflow: auto;
  padding: 20px;
}
.decision-detail__header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  padding-bottom: 16px;
  border-bottom: 1px solid var(--border);
}
.decision-detail__header h2,
.decision-detail__header p {
  margin: 0;
}
.decision-detail__header h2 {
  margin-top: 4px;
  font-size: 1.2rem;
}
.decision-meta {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  margin: 0;
  border-bottom: 1px solid var(--border);
}
.decision-meta > div {
  min-width: 0;
  padding: 12px 10px 12px 0;
}
.decision-meta dt {
  display: flex;
  align-items: center;
  gap: 6px;
  color: var(--subtle);
  font-size: 0.74rem;
}
.decision-meta dd {
  display: grid;
  gap: 4px;
  margin: 5px 0 0;
  overflow-wrap: anywhere;
}
.decision-meta code {
  overflow-wrap: anywhere;
}
.decision-target {
  color: var(--muted);
  font-size: 0.82rem;
}
.decision-deadline-urgency {
  width: fit-content;
  color: var(--warning);
  font-size: 0.76rem;
  font-weight: 700;
}
.decision-copy {
  padding: 16px 0 0;
}
.decision-copy h3,
.decision-copy p {
  margin: 0;
}
.decision-copy p {
  margin-top: 7px;
  line-height: 1.5;
}
.decision-copy h4 {
  margin: 12px 0 0;
}
.decision-copy--consequences {
  margin-top: 16px;
  padding: 14px;
  border-left: 3px solid var(--warning);
  background: var(--warning-soft);
}
.decision-integration-summary {
  padding: 14px 0;
  border-bottom: 1px solid var(--border);
}
.decision-integration-summary p {
  margin: 0;
  line-height: 1.5;
}
.decision-integration-summary .decision-validation {
  margin-top: 10px;
}
.decision-response {
  scroll-margin-block: 16px;
}
.decision-audit {
  display: grid;
  gap: 9px;
  margin-top: 16px;
  padding-top: 14px;
  border-top: 1px solid var(--border);
}
.decision-audit > header,
.decision-audit h3 {
  display: flex;
  align-items: center;
  gap: 7px;
}
.decision-audit > header {
  justify-content: space-between;
}
.decision-audit h3,
.decision-audit p {
  margin: 0;
}
.decision-audit > header > span,
.audit-unavailable {
  color: var(--muted);
  font-size: 0.76rem;
}
.decision-audit ol {
  display: grid;
  gap: 7px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.decision-audit li {
  display: grid;
  grid-template-columns: minmax(120px, auto) minmax(120px, 0.4fr) minmax(0, 1fr);
  gap: 5px 10px;
  padding: 9px;
  border: 1px solid var(--border);
  border-radius: 7px;
  background: var(--panel);
  font-size: 0.78rem;
}
.decision-audit li time {
  color: var(--muted);
}
.decision-audit li code {
  grid-column: 1 / -1;
  color: var(--subtle);
  font-size: 0.7rem;
}
.decision-options {
  display: grid;
  gap: 7px;
  margin: 18px 0 0;
  padding: 0;
  border: 0;
}
.decision-options legend {
  margin-bottom: 7px;
  font-weight: 600;
}
.decision-option {
  display: grid;
  grid-template-columns: 18px minmax(0, 1fr) auto;
  align-items: start;
  gap: 9px;
  padding: 10px;
  border: 1px solid var(--border);
  border-radius: 7px;
  background: var(--surface);
  cursor: pointer;
}
.decision-option--selected {
  border-color: var(--accent);
  background: var(--accent-soft);
}
.decision-option--selected.decision-option--danger {
  border-color: var(--danger);
  background: var(--danger-soft);
}
.decision-option input {
  width: 16px;
  height: 16px;
  margin: 2px 0 0;
}
.decision-option__copy {
  display: grid;
  min-width: 0;
  gap: 3px;
}
.decision-option__copy > span {
  color: var(--muted);
  font-size: 0.78rem;
  line-height: 1.4;
}
.decision-option__copy small {
  color: var(--danger);
  font-size: 0.7rem;
}
.review-feedback {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.decision-comment {
  margin-top: 18px;
}
.decision-comment > span {
  display: flex;
  justify-content: space-between;
  gap: 8px;
}
.decision-comment > span strong {
  color: var(--danger);
  font-size: 0.72rem;
}
.decision-comment :deep(textarea) {
  min-height: 92px;
}
.decision-validation {
  display: flex;
  align-items: flex-start;
  gap: 7px;
  margin-top: 10px;
  padding: 9px 10px;
  border: 1px solid color-mix(in srgb, var(--danger) 32%, var(--border));
  border-radius: 7px;
  color: var(--danger);
  background: var(--danger-soft);
  font-size: 0.8rem;
}
.decision-validation svg {
  flex: 0 0 auto;
}
.decision-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 12px;
}
.decision-actions .button {
  min-width: 190px;
}
.decision-actions--quick .button {
  min-width: 120px;
}
.decision-actions > span {
  color: var(--muted);
  font-size: 0.76rem;
}
.decision-spin {
  animation: decision-spin 0.8s linear infinite;
}
@keyframes decision-spin {
  to {
    transform: rotate(360deg);
  }
}
.decision-unavailable {
  margin-top: 18px;
  padding: 14px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--panel);
}
.decision-unavailable p {
  margin: 5px 0 0;
  color: var(--muted);
}
@media (max-width: 900px) {
  .decision-inbox {
    grid-template-columns: 1fr;
    min-height: 0;
  }
  .decision-list {
    max-height: 360px;
    border-right: 0;
    border-bottom: 1px solid var(--border);
  }
  .decision-detail {
    max-height: none;
  }
}
@media (max-width: 620px) {
  .decision-toolbar {
    align-items: stretch;
    flex-direction: column;
  }
  .decision-toolbar__filters {
    align-items: stretch;
    flex-direction: column;
  }
  .decision-toolbar label {
    flex: none;
    width: 100%;
  }
  .decision-view-switch .button {
    flex: 1 1 50%;
  }
  .decision-row {
    grid-template-columns: auto minmax(0, 1fr);
  }
  .decision-row__status {
    grid-column: 2;
    justify-items: start;
  }
  .decision-row__copy .decision-row__route {
    white-space: normal;
  }
  .decision-detail {
    padding: 16px;
  }
  .decision-meta {
    grid-template-columns: 1fr;
  }
  .decision-audit li,
  .decision-option {
    grid-template-columns: 1fr;
  }
  .decision-option input {
    position: absolute;
    opacity: 0;
  }
  .decision-actions {
    align-items: stretch;
    flex-direction: column;
  }
  .decision-actions .button {
    width: 100%;
  }
}
</style>
