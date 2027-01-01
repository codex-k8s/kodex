<script setup lang="ts">
import {
  sameOpenGate,
  useReworkRestrictions,
} from "@/features/workboard/gate-refresh";
import { useGateDraftRecovery } from "@/features/workboard/gate-draft-recovery";
import GateDraftRecovery from "@/features/workboard/components/GateDraftRecovery.vue";
import { onSupportFilesVerified } from "@/features/files/artifact-catalog-revision";
import { supportViewRef } from "@/shared/api/support-context";
import {
  chatReadThrough,
  trackReadMessages,
} from "@/features/chat-navigation/read-through";
import ChatShareButton from "@/features/chat-navigation/ChatShareButton.vue";
import SessionArchiveStatus from "@/features/runs/SessionArchiveStatus.vue";
import { useChatDebug } from "@/features/runs/chat-debug";
import KubernetesChildGatePanel from "@/features/workboard/components/KubernetesChildGatePanel.vue";
import { validKubernetesChildGate } from "@/features/workboard/kubernetes-child-gate";
import { downloadBlob } from "@/shared/ui/download-blob";
import { useServerMessage } from "@/shared/ui/server-message";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import VoiceTextarea from "@/shared/ui/VoiceTextarea.vue";
import {
  Files,
  Bot,
  ChartColumn,
  ListChecks,
  Sparkles,
  Workflow,
  UsersRound,
  Maximize2,
  RotateCw,
  Square,
  Plus,
} from "@lucide/vue";
import {
  type ComponentPublicInstance,
  computed,
  inject,
  nextTick,
  onBeforeUnmount,
  onMounted,
  reactive,
  ref,
  shallowRef,
  useId,
  watch,
} from "vue";
import { useI18n } from "vue-i18n";
import { useProblemMessage } from "@/shared/ui/problem-message";
import { useRoute, useRouter } from "vue-router";
import {
  authoritativeRunRefreshKey,
  createRunRefreshScheduler,
} from "@/features/platform/run-refresh";
import { usePlatformStore } from "@/features/platform/store";
import { useRealtimeStore } from "@/features/realtime/store";
import { loadProject as readLaunchProject } from "@/features/projects/api";
import { loadAssignedAgent } from "@/features/agents/catalog/api";
import { waitForRead } from "@/shared/api/read-retry";
import { loadAttachmentEligibility } from "@/features/new-run/attachment-eligibility";
import NewRunNotificationChannels from "@/features/new-run/components/NewRunNotificationChannels.vue";
import {
  decodeNotificationRefs,
  notificationSelectionAtSend,
} from "@/features/new-run/notification-preferences";
import { useRunNotificationChannels } from "@/features/telegram-notifications/run-selection";
import {
  openAssistantWorkspace,
  requestAssistantRunDebug,
} from "@/features/assistant/events";
import {
  isTerminalRun,
  requiresDecisionComment,
  runDefaultTaskTitleKey,
} from "@/features/workboard/model";
import {
  canAttachGateFiles,
  hasValidGateScope,
} from "@/features/workboard/gate-scope";
import IntegrationApprovalConsentFields from "@/features/workboard/components/IntegrationApprovalConsentFields.vue";
import { validIntegrationConsent } from "@/features/workboard/integration-approval-consent";
import type { IntegrationApprovalConsentSelection } from "@/shared/api/generated/openapi/types.gen";
import IntegrationIntentPreview from "@/features/workboard/components/IntegrationIntentPreview.vue";
import { canApproveIntegrationPreview } from "@/features/workboard/integration-effect-preview";
import RunChatSessions from "@/features/runs/RunChatSessions.vue";
import { useChatSessionLabel } from "@/shared/lib/chat-session-label";
import RunActivityDrawer from "@/features/runs/RunActivityDrawer.vue";
import CoordinatorRetry from "@/features/runs/CoordinatorRetry.vue";
import { failedContinuation } from "@/features/runs/coordinator-retry";
import RunGraphCanvas from "@/features/runs/RunGraphCanvas.vue";
import {
  executionFileHistoryKey,
  hasUnknownAction,
} from "@/features/runs/run-progress";
import RunProgress from "@/features/runs/RunProgress.vue";
import RunTokenUsage from "@/features/runs/RunTokenUsage.vue";
import {
  hydrateRunArtifacts,
  runArtifactReferences,
} from "@/features/runs/run-artifacts";
import type { PresentedRunEvent } from "@/features/runs/run-activity";
import {
  runNodeExecutionLabels,
  runRetryStorageUnavailable,
  runSessionRecoveryBlocked,
  runSessionStorageBlocker,
  runWorkspaceSnapshotFailed,
  workspaceSnapshotFailedReason,
} from "@/features/runs/run-owner";
import {
  invalidWorkflowResultNodes,
  presentRuntimeText,
  runNodeSummary,
  runtimeProgressKey,
  workflowReviewLabels,
} from "@/features/runs/runtime-text";
import {
  indexVisibleRunSessionOwnership,
  projectRunSessionGraph,
  resolveRunSessionSelection,
} from "@/features/runs/run-session-graph";
import type {
  Artifact,
  OwnerGate,
  Run,
  RunEvent,
  RunGraph,
  RunNode,
  WorkMessage,
  WorkMessageAttachmentPreflight,
  WorkMessageMode,
} from "@/shared/api/generated/openapi/types.gen";
import { AppProblem, asProblem } from "@/shared/api/problem";
import { runPath } from "@/shared/routes";
import { chatAgentAvatarLookup, resourceIconPath } from "@/shared/lib/avatar";
import { runListSummary } from "@/shared/ui/run-summary";
import { idempotencyKey } from "@/shared/api/mutation";
import {
  chatInputSummary,
  decodeRunChatReadingPosition,
  missingReadingRoot,
  isImageFailureCode,
  type RunChatNotice,
  type RunChatReadingPosition,
} from "@/features/runs/run-activity";
import { tabOwnerKey, tabString, useTabValue } from "@/shared/lib/tab-state";
import {
  chatHeaderContext,
  readChatRecipient,
} from "@/features/runs/logical-chat";
import { useLogicalRunChat } from "@/features/runs/logical-chat-state";
import {
  chatRecipientIdentity,
  hasRepeatedChatRecipients,
  selectChatRecipients,
} from "@/features/runs/chat-recipients";
import {
  useWorkMessages,
  decodeWorkMessageAttempt,
  freezeWorkMessageAttempt,
  isExecutionControl,
  workMessageTextAllowed,
} from "@/features/runs/work-messages";
import ChatChoiceDropdown from "@/shared/ui/ChatChoiceDropdown.vue";
import RunModelHistory from "@/features/runs/RunModelHistory.vue";
import RunModelSelector from "@/features/new-run/components/RunModelSelector.vue";
import ChatComposer from "@/shared/ui/ChatComposer.vue";
import ChatDebugButton from "@/shared/ui/ChatDebugButton.vue";
import ChatAvatar from "@/shared/ui/ChatAvatar.vue";
import AsyncState from "@/shared/ui/AsyncState.vue";
import WorkflowReworkPreviewPanel from "@/features/workflows/WorkflowReworkPreviewPanel.vue";
import RepositoryBundleManifest from "@/features/workboard/RepositoryBundleManifest.vue";
import AttachmentComposer from "@/shared/ui/AttachmentComposer.vue";
import type {
  AttachmentComposerHandle,
  AttachmentComposerState,
} from "@/shared/ui/attachment-composer";
import PageFrame from "@/shared/ui/PageFrame.vue";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import { hasStageResult } from "@/features/workboard/stage-result";
import { workflowRecoveryQuestion } from "@/features/workboard/workflow-recovery-question";
import WorkflowRecoveryNotice from "@/features/workboard/components/WorkflowRecoveryNotice.vue";
import DecisionStageResult from "@/features/workboard/components/DecisionStageResult.vue";
import ChatTextReview from "@/features/workboard/components/ChatTextReview.vue";
import {
  reviewCommentTooLong,
  useTextReview,
} from "@/features/workboard/text-review";
import SafeMarkdown from "@/shared/ui/SafeMarkdown.vue";
import {
  runtimeQueueMessage,
  runtimeStartupMessage,
} from "@/shared/ui/runtime-queue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
const observedView = supportViewRef();
const supportReadOnly = Boolean(observedView);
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
const realtime = useRealtimeStore();
const route = useRoute();
const router = useRouter();
const translator = useI18n();
const problemMessage = useProblemMessage();
const serverMessage = useServerMessage();
const runRef = computed(() => String(route.params.runRef));
const fullChat = computed(() => route.query.chat === "1");
const requestedSessionRef = computed(() =>
  typeof route.query.sessionRef === "string"
    ? route.query.sessionRef
    : undefined,
);
const requestedNodeRef = computed(() =>
  typeof route.query.nodeRef === "string" ? route.query.nodeRef : undefined,
);
const routeProjectRef = computed(() =>
  typeof route.params.projectRef === "string"
    ? route.params.projectRef
    : undefined,
);
// При переподключении общий каталог очищается до проверки точного маршрута.
// Сохраняем разметку открытого чата только на время повторного чтения. Этот
// снимок не подтверждает доступ и не участвует в проверке готовности маршрута.
const rejoiningChat = shallowRef<Run>();
// После отказа точного чтения поздний снимок общего каталога не должен
// возвращать заголовок, действия и историю закрытого запуска.
const runDenied = computed(() => platform.runReadDenials.has(runRef.value));
const catalogRun = computed(
  () => platform.runs[runRef.value] ?? rejoiningChat.value,
);
const graph = computed(() => {
  if (runDenied.value) return undefined;
  return (
    platform.graphs[catalogRun.value?.rootRunRef ?? runRef.value] ??
    platform.graphs[runRef.value]
  );
});
const run = computed(() => (graph.value ? catalogRun.value : undefined));
const runDisplayTitle = computed(() => {
  const current = run.value;
  if (!current) return translator.t("runs.title");
  const key = runDefaultTaskTitleKey(current);
  return key ? translator.t(key) : current.title;
});
const streamState = computed(
  () => realtime.state[graph.value?.runRef ?? runRef.value],
);
const streamStatusKey = computed(() => {
  if (
    run.value &&
    ["SUCCEEDED", "FAILED", "CANCELLED"].includes(run.value.state)
  )
    return "runs.historyComplete";
  switch (streamState.value?.state) {
    case "live":
      return "runs.live";
    case "recovering":
      return "runs.streamRecovering";
    case "offline":
      return "runs.streamOffline";
    default:
      return "runs.streamConnecting";
  }
});
function safeRuntimeText(
  value?: string,
  messageKind?: RunEvent["messageKind"],
): string | undefined {
  const progressKey = runtimeProgressKey(value);
  if (progressKey) return translator.t(progressKey);
  return presentRuntimeText(value, serverMessage, messageKind);
}

const queueMessage = computed(() =>
  runtimeQueueMessage(run.value, graph.value?.nodes),
);
const runSubtitle = computed(
  () =>
    safeRuntimeText(queueMessage.value) ??
    (run.value?.state === "FAILED"
      ? undefined
      : safeRuntimeText(run.value?.currentActivity)) ??
    run.value?.target.displayName,
);
function graphSummary(value?: string) {
  return runNodeSummary(value, safeRuntimeText, () =>
    translator.t("workflowResults.activityDetails"),
  );
}

const invalidResultNodes = computed(() =>
  run.value?.target.type === "WORKFLOW"
    ? invalidWorkflowResultNodes(graph.value?.nodes ?? [])
    : undefined,
);
const presentedGraph = computed(() =>
  graph.value
    ? {
        ...graph.value,
        nodes: graph.value.nodes.map((node) => ({
          ...node,
          role:
            safeRuntimeText(node.role) ??
            translator.t(`runs.nodeTypes.${node.type}`),
          inputSummary: graphSummary(
            run.value?.target.type === "WORKFLOW" &&
              node.type === "AGENT_EXECUTION"
              ? workflowReviewLabels(node.inputSummary, (key) =>
                  translator.t(key),
                )
              : node.inputSummary,
          ),
          progressSummary:
            node.state === "FAILED" && isImageFailureCode(node.safeErrorCode)
              ? serverMessage(`i18n:${node.safeErrorCode}`)
              : invalidResultNodes.value?.has(node.ref)
                ? translator.t("workflowResults.invalidResponse")
                : graphSummary(node.progressSummary),
        })),
        edges: graph.value.edges.map((edge) => ({
          ...edge,
          label: safeRuntimeText(edge.label) ?? "",
        })),
      }
    : undefined,
);
const sessionGraph = computed(() =>
  presentedGraph.value
    ? projectRunSessionGraph(presentedGraph.value)
    : undefined,
);
const allRunNodes = computed(() => presentedGraph.value?.nodes ?? []);
const nodeExecutionLabels = computed(() =>
  runNodeExecutionLabels(
    allRunNodes.value,
    platform.runs,
    platform.bootstrap?.organizationRef,
  ),
);
const sessionOwnership = computed(() =>
  indexVisibleRunSessionOwnership(allRunNodes.value),
);

function stateLabel(state?: string): string | undefined {
  return state && translator.te(`states.${state}`)
    ? translator.t(`states.${state}`)
    : undefined;
}

function eventFallback(event: RunEvent): string {
  switch (event.type) {
    case "RUN_CREATED":
    case "TURN_QUEUED":
      return translator.t("runs.queued");
    case "RUN_STATE_CHANGED":
      return stateLabel(event.runState) ?? translator.t("runs.activity");
    case "NODE_ADDED":
      return event.node?.displayName ?? translator.t("runs.context");
    case "NODE_STATE_CHANGED":
      return (
        stateLabel(event.nodeState) ??
        event.node?.displayName ??
        translator.t("runs.activity")
      );
    case "EDGE_ADDED":
      return (
        safeRuntimeText(event.edge?.label) ?? translator.t("runs.connections")
      );
    case "TURN_STARTED":
    case "TURN_PROGRESS":
      return translator.t("states.RUNNING");
    case "TURN_COMPLETED":
      return (
        stateLabel(event.nodeState) ??
        stateLabel(event.runState) ??
        translator.t("runs.activity")
      );
    case "DELEGATION_CREATED":
      return translator.t("runs.source.AGENT_DELEGATION");
    case "CALLBACK_DELIVERED":
      return translator.t("runs.callback");
    case "OWNER_GATE_OPENED":
      return translator.t("states.WAITING_HUMAN");
    case "OWNER_GATE_RESOLVED":
      return stateLabel(event.gate?.state) ?? translator.t("runs.activity");
    case "ARTIFACT_AVAILABLE":
      return translator.t("runs.artifacts");
    case "INCIDENT_LINKED":
      return translator.t("runs.incidents");
    default:
      return translator.t("runs.activity");
  }
}

function presentEvents(events: RunEvent[]): PresentedRunEvent[] {
  return events
    .sort((a, b) => a.sequence - b.sequence)
    .map((event) => ({
      ...event,
      displaySummary:
        safeRuntimeText(event.summary, event.messageKind) ??
        eventFallback(event),
      displayProgress: safeRuntimeText(event.progress, event.messageKind),
    }));
}
const runGates = computed(() =>
  Object.values(platform.gates).filter(
    (g) => g.runRef === runRef.value || g.runRef === run.value?.rootRunRef,
  ),
);
const gateRestrictions = useReworkRestrictions();
const gateOwner = ownerRequestSignal();
watch(
  runGates,
  (items) => {
    if (!gateOwner.aborted) items.forEach(gateRestrictions.observe);
  },
  { immediate: true, flush: "sync" },
);
const gateList = computed(() => runGates.value.map(gateRestrictions.restrict));
const progressGates = computed(() => {
  const org = platform.bootstrap?.organizationRef;
  return org && !platform.problems.gates
    ? gateList.value.filter((gate) => hasValidGateScope(gate, org))
    : [];
});
const openGateList = computed(() =>
  gateList.value.filter(
    (gate) =>
      gate.state === "OPEN" &&
      hasValidGateScope(gate, platform.bootstrap?.organizationRef),
  ),
);
const hydratedArtifacts = reactive(new WeakSet<Artifact>());
const artifactList = computed(() =>
  Object.values(platform.artifacts).filter(
    (artifact) =>
      artifactRefs.value.has(artifact.ref) &&
      (!supportReadOnly || hydratedArtifacts.has(artifact)),
  ),
);
const progressArtifacts = computed(() =>
  artifactProblem.value ||
  platform.problems.artifacts ||
  platform.runProblems[runRef.value]
    ? []
    : artifactList.value.filter((artifact) => hydratedArtifacts.has(artifact)),
);
const artifactRefs = computed(
  () =>
    new Set(
      run.value && graph.value
        ? visibleArtifactRefs(run.value, graph.value)
        : [],
    ),
);
let supportRecheckPending = false;
let artifactController: AbortController | undefined;
let artifactHydrationKey: string | undefined;
let artifactHydrationPromise: Promise<void> | undefined;
const incidentList = computed(() => run.value?.incidents ?? []);
const selectedRef = ref<string>();
const openedStreamRef = ref<string>();
const selectedNode = computed(() =>
  sessionGraph.value?.nodes.find((node) => node.ref === selectedRef.value),
);
const futureNodeRefs = computed(() =>
  (sessionGraph.value?.nodes ?? [])
    .filter(
      (node) =>
        (node.state === "QUEUED" || node.state === "WAITING") &&
        !node.startedAt,
    )
    .map((node) => node.ref),
);
const activeNodeRefs = computed(() =>
  (sessionGraph.value?.nodes ?? [])
    .filter((node) => node.state === "RUNNING")
    .map((node) => node.ref),
);
const lifecycleState = computed(() => run.value?.state);

// Ответ координатора может быть успешным при неполном наборе заключений.
// Для каждой цепочки повторов учитываем последнюю попытку с обратной связью.
const missingDelegateResult = computed(() => {
  const snapshot = graph.value;
  if (run.value?.target.type !== "AGENT" || !snapshot) return false;
  const reports = new Set(
    snapshot.edges
      .filter((edge) => edge.type === "CALLBACK_TO")
      .map((edge) => edge.sourceNodeRef),
  );
  const superseded = new Set(
    snapshot.edges
      .filter(
        (edge) => edge.type === "RETRY_OF" && reports.has(edge.targetNodeRef),
      )
      .map((edge) => edge.sourceNodeRef),
  );
  return snapshot.nodes.some(
    (node) =>
      node.type === "AGENT_EXECUTION" &&
      reports.has(node.ref) &&
      !superseded.has(node.ref) &&
      (node.state === "FAILED" || node.state === "CANCELLED"),
  );
});

const unknownAction = computed(() => {
  const current = platform.runs[runRef.value];
  const snapshot = graph.value;
  return (
    !!current &&
    !!snapshot &&
    !supportReadOnly &&
    hasUnknownAction(current, snapshot, platform.events[snapshot.runRef] ?? {})
  );
});
const reconcileLabel = computed(() =>
  unknownAction.value &&
  run.value?.state === "WAITING_HUMAN" &&
  !openGateList.value.length
    ? translator.t("workflowResults.reconcile")
    : undefined,
);
const resultOutcomeState = computed(() => {
  if (!run.value) return undefined;
  if (unknownAction.value) return "OUTCOME_NEEDS_ATTENTION";
  if (run.value.state === "FAILED") return "OUTCOME_FAILED";
  if (run.value.state === "CANCELLED") return "OUTCOME_CANCELLED";
  if (
    run.value.safeErrorCode ||
    (run.value.state === "SUCCEEDED" && missingDelegateResult.value) ||
    incidentList.value.some((incident) => incident.coreAffected)
  )
    return "OUTCOME_NEEDS_ATTENTION";
  return run.value.state === "SUCCEEDED" ? "OUTCOME_SUCCEEDED" : undefined;
});

const integrationConsents = ref<
  Record<string, IntegrationApprovalConsentSelection>
>({});
const comments = ref<Record<string, string>>({});
const reviewValidation = ref<Record<string, string>>({});
const gateCommentInputs = new Map<string, { focus(): void }>();
const gateDialogId = useId();
const turnAttachmentComposer = ref<AttachmentComposerHandle>();
const emptyTurnAttachments: AttachmentComposerState = {
  count: 0,
  uploadedCount: 0,
  totalBytes: 0,
  busy: false,
  hasErrors: false,
  overLimit: false,
  ready: true,
};
const turnAttachmentState = ref(emptyTurnAttachments);
const gateAttachmentStates = ref<Record<string, AttachmentComposerState>>({});
const gateAttachmentComposers = new Map<string, AttachmentComposerHandle>();
const busy = ref(false);
let mutationGeneration = 0;
function mutationCurrent(generation: number, ref: string): boolean {
  return generation === mutationGeneration && runRef.value === ref;
}
const downloadBusyRef = ref("");
const problem = ref<AppProblem>();
const artifactProblem = ref<AppProblem>();
const filesOpen = ref(false);
const filesTrigger = ref<HTMLButtonElement>();
function closeFiles() {
  filesOpen.value = false;
  void nextTick(() => filesTrigger.value?.focus());
}
const activityOpen = ref(false);
const activityVisible = computed(() => activityOpen.value || fullChat.value);
const activityNodeRef = ref<string>();
const activitySelection = ref<string>();
const runTabOwner = () => {
  const bootstrap = platform.bootstrap;
  const user = bootstrap?.currentUser;
  return tabOwnerKey(bootstrap?.organizationRef, user?.ref);
};
const progressReturnGate = useTabValue(
  runTabOwner,
  () => runRef.value,
  "run-progress-return",
  "",
  tabString,
);
const progressExpanded = useTabValue(
  runTabOwner,
  () => runRef.value,
  "run-progress-expanded",
  false,
  (value) => value === true,
);
const { canDebug, debugMode, chatDebug } = useChatDebug(runTabOwner);
watch(
  () => platform.runCatalogInvalidation,
  (scope) => {
    const current = platform.runs[runRef.value];
    if (
      scope &&
      current &&
      activityVisible.value &&
      graph.value &&
      runTabOwner() &&
      !platform.runProblems[current.ref] &&
      (!scope.projectRef || scope.projectRef === current.projectRef) &&
      (!routeProjectRef.value || routeProjectRef.value === current.projectRef)
    )
      rejoiningChat.value = current;
  },
  { flush: "sync" },
);
watch(
  [
    runRef,
    routeProjectRef,
    runTabOwner,
    activityVisible,
    chatDebug,
    () => platform.bootstrap?.platformRole,
  ],
  () => {
    rejoiningChat.value = undefined;
  },
  { flush: "sync" },
);
watch(
  [
    () => platform.runProblems[runRef.value],
    () => platform.runs[runRef.value],
    () => graph.value?.runRef,
  ],
  ([error, current, root]) => {
    if (error || current || !root) rejoiningChat.value = undefined;
  },
  { flush: "sync" },
);
const exactChatRecipient = ref<Run>();
const recipientAtRead = ref<Run>();
const {
  snapshot: logicalChat,
  problem: logicalChatProblem,
  loading: logicalChatLoading,
  key: logicalChatKey,
  earlierRoot,
  loadEarlier,
  refreshAfterContinuation,
  refresh: refreshLogicalChat,
} = useLogicalRunChat(() => {
  const anchor = run.value;
  const organizationRef = platform.bootstrap?.organizationRef;
  const ownerKey = runTabOwner();
  if (
    !activityVisible.value ||
    !anchor ||
    !organizationRef ||
    !ownerKey ||
    (routeProjectRef.value && routeProjectRef.value !== anchor.projectRef)
  )
    return undefined;
  return { anchor, organizationRef, ownerKey, debug: chatDebug.value };
});
const chatTarget = computed(
  () => logicalChat.value?.work.target ?? run.value?.target,
);
const relatedExecutions = computed(
  () =>
    logicalChat.value?.executions.map((execution) => ({
      run: execution.run,
      nodes: execution.graph.nodes,
      events: presentEvents([...execution.events]),
      initiatorSummary: execution.run.inputAttachmentSetRef
        ? chatInputSummary(execution.run, safeRuntimeText)
        : undefined,
    })) ?? [],
);
const mainChatExecution = computed(
  () =>
    relatedExecutions.value.find(
      (execution) => execution.run.ref === run.value?.rootRunRef,
    ) ?? relatedExecutions.value[0],
);
const otherChatExecutions = computed(() =>
  relatedExecutions.value.filter(
    (execution) => execution !== mainChatExecution.value,
  ),
);
const activityRuns = computed(() => Object.values(platform.runs));
const activityEvents = computed(() => mainChatExecution.value?.events ?? []);
const activityNodes = computed(() => mainChatExecution.value?.nodes ?? []);
const chatRecipients = useTabValue(
  runTabOwner,
  () => logicalChat.value?.work.rootRunRef ?? runRef.value,
  "run-chat-recipients",
  [] as string[],
  (value) =>
    Array.isArray(value)
      ? value.filter((entry): entry is string => typeof entry === "string")
      : [],
);
const modalGraphSession = ref<{ nodeRef: string; sessionRef: string }>();
const selectedChatSessionRef = computed(() =>
  fullChat.value
    ? requestedSessionRef.value
    : activityNodeRef.value === modalGraphSession.value?.nodeRef
      ? (activitySelection.value ?? modalGraphSession.value?.sessionRef)
      : activitySelection.value,
);
const graphChatNodeRef = computed(() =>
  fullChat.value
    ? requestedSessionRef.value
      ? undefined
      : requestedNodeRef.value
    : activityOpen.value && !activitySelection.value
      ? activityNodeRef.value
      : undefined,
);
const unresolvedGraphTarget = computed(() =>
  Boolean(graphChatNodeRef.value && !selectedChatSessionRef.value),
);
const graphTargetProblem = ref<AppProblem>();
const graphTargetRetry = ref(0);
const recipientRetry = ref(0);
const graphTargetLoading = ref(false);
const targetReadLoading = ref(false);
const participants = computed(() => logicalChat.value?.work.sessions ?? []);
const broadcastSessionLimit = 50;
const broadcastSessionLimitExceeded = computed(
  () =>
    activityVisible.value &&
    !unresolvedGraphTarget.value &&
    !selectedChatSessionRef.value &&
    !chatRecipients.value.length &&
    participants.value.length > broadcastSessionLimit,
);
const defaultRecipientScope = computed(() => {
  if (supportReadOnly) return "";
  if (
    !activityVisible.value ||
    unresolvedGraphTarget.value ||
    selectedChatSessionRef.value ||
    chatRecipients.value.length ||
    broadcastSessionLimitExceeded.value ||
    !hasRepeatedChatRecipients(participants.value)
  )
    return "";
  return JSON.stringify([
    runTabOwner(),
    logicalChat.value?.work.rootRunRef,
    participants.value.map((session) => [
      session.sessionRef,
      session.runRef,
      session.state,
      session.paused,
    ]),
  ]);
});
const defaultRecipientProof = ref<{
  scope: string;
  refs: string[];
  preview: WorkMessageAttachmentPreflight;
}>();
const defaultRecipientProblem = ref<AppProblem>();
const resolvingDefaultRecipients = computed(
  () =>
    Boolean(defaultRecipientScope.value) &&
    defaultRecipientProof.value?.scope !== defaultRecipientScope.value,
);
const addressedRecipients = computed(() => {
  if (unresolvedGraphTarget.value || broadcastSessionLimitExceeded.value)
    return [];
  if (selectedChatSessionRef.value)
    return selectChatRecipients(participants.value, [
      selectedChatSessionRef.value,
    ]);
  if (chatRecipients.value.length)
    return selectChatRecipients(participants.value, chatRecipients.value);
  if (!defaultRecipientScope.value) return participants.value;
  const proof = defaultRecipientProof.value;
  return proof?.scope === defaultRecipientScope.value
    ? selectChatRecipients(participants.value, proof.refs)
    : [];
});
const targetedChatSession = computed(() => {
  if (!activityVisible.value || unresolvedGraphTarget.value) return undefined;
  const sessions = addressedRecipients.value;
  return sessions.length === 1 ? sessions[0] : undefined;
});
const targetedChatScope = computed(() => {
  const session = targetedChatSession.value;
  return session
    ? JSON.stringify([
        logicalChatKey.value,
        session.sessionRef,
        session.runRef,
        session.state,
      ])
    : "";
});
const addressedNodeRef = ref<string>();
const activityNode = computed(() =>
  sessionGraph.value?.nodes.find(
    (node) =>
      node.ref === sessionOwnership.value.get(activityNodeRef.value ?? ""),
  ),
);
const unresolvedSession = computed(() =>
  Boolean(
    logicalChat.value &&
    selectedChatSessionRef.value &&
    !targetedChatSession.value,
  ),
);
const activityTarget = computed(() => {
  const expected = targetedChatSession.value;
  const recipient = exactChatRecipient.value;
  if (
    !expected ||
    recipient?.ref !== expected.runRef ||
    recipient.sessionRef !== expected.sessionRef
  )
    return undefined;
  // Готовность хранилища может измениться без новой версии запуска.
  // Учитываем отказ, пришедший после начала чтения. Права и действия
  // по-прежнему берём только из адресного ответа для выбранной сессии.
  const current = platform.runs[recipient.ref];
  if (
    current &&
    (current !== recipientAtRead.value ||
      current.version > recipient.version) &&
    current.version >= recipient.version &&
    current.ref === recipient.ref &&
    current.projectRef === recipient.projectRef &&
    current.rootRunRef === recipient.rootRunRef &&
    current.sessionRef === recipient.sessionRef &&
    (runSessionStorageBlocker(current, platform.bootstrap?.organizationRef) ||
      (current.sessionReadiness?.sessionRef === expected.sessionRef &&
        current.sessionReadiness.reason === "WORKSPACE_WRITER_UNCONFIRMED"))
  )
    return { ...recipient, sessionReadiness: current.sessionReadiness };
  return recipient;
});
const chatHeader = computed(() =>
  fullChat.value && logicalChat.value && !unresolvedGraphTarget.value
    ? chatHeaderContext(
        logicalChat.value,
        selectedChatSessionRef.value,
        activityTarget.value,
      )
    : undefined,
);
const deliveryNotices = computed(() => {
  const current = run.value;
  if (
    !current ||
    (fullChat.value && chatHeader.value?.execution?.run.ref !== current.ref)
  )
    return [];
  return incidentList.value.filter(
    (item) =>
      item.category === "OPTIONAL_INTERACTION_DELIVERY" &&
      item.runRef === current.rootRunRef &&
      (item.state === "OPEN" || item.state === "RECOVERING"),
  );
});
const actionRun = computed(() =>
  fullChat.value
    ? logicalChatProblem.value
      ? undefined
      : chatHeader.value?.commandRun
    : run.value,
);
const retryStorageUnavailable = computed(() =>
  runRetryStorageUnavailable(actionRun.value),
);
const retryBlocked = computed(
  () =>
    retryStorageUnavailable.value || runSessionRecoveryBlocked(actionRun.value),
);
const coordinatorRetry = computed(() => {
  const root = run.value,
    snapshot = graph.value;
  if (
    supportReadOnly ||
    !root ||
    !snapshot ||
    !activityVisible.value ||
    !logicalChat.value ||
    logicalChatProblem.value ||
    refreshProblem.value ||
    targetReadProblem.value ||
    unresolvedSession.value ||
    unresolvedGraphTarget.value ||
    activityTarget.value?.ref !== root.ref ||
    activityTarget.value.sessionRef !== root.sessionRef ||
    retryBlocked.value
  )
    return;
  return failedContinuation(root, snapshot, graphChatNodeRef.value);
});
async function coordinatorQueued(nodeRef: string) {
  const anchor = runRef.value;
  const generation = mutationGeneration;
  await load(anchor);
  if (mutationCurrent(generation, anchor)) {
    selectedRef.value = nodeRef;
    if (!fullChat.value) openActivity(nodeRef);
  }
}
const retryLabel = computed(() =>
  translator.t(
    actionRun.value?.target.type === "WORKFLOW"
      ? "runs.retryWorkflow"
      : "runs.retry",
  ),
);
const retryExplanation = computed(() =>
  !supportReadOnly &&
  actionRun.value?.nextActions.includes("RETRY") &&
  !retryBlocked.value &&
  (actionRun.value.target.type === "AGENT" ||
    actionRun.value.target.type === "WORKFLOW")
    ? translator.t("workflowResults.retryScope")
    : undefined,
);
const chatSnapshotFailure = computed(() => {
  const current = actionRun.value;
  return (
    current &&
    (current.state === "RUNNING" || current.state === "QUEUED") &&
    (runWorkspaceSnapshotFailed(current, platform.bootstrap?.organizationRef) ||
      workspaceReadinessFailures.value.has(current.sessionRef))
  );
});
const chatState = computed(() => {
  if (chatSnapshotFailure.value) return "OUTCOME_NEEDS_ATTENTION";
  const state = chatHeader.value?.state;
  const current = actionRun.value;
  return state === "SUCCEEDED" &&
    (current?.safeErrorCode ||
      current?.incidents?.some((incident) => incident.coreAffected))
    ? "OUTCOME_NEEDS_ATTENTION"
    : state;
});
const actionNodes = computed(() =>
  fullChat.value
    ? chatHeader.value?.execution?.graph.nodes
    : graph.value?.nodes,
);
const chatQueueMessage = computed(() =>
  chatSnapshotFailure.value
    ? undefined
    : safeRuntimeText(runtimeQueueMessage(actionRun.value, actionNodes.value)),
);
const imageFailureNotice = computed<RunChatNotice | undefined>(() => {
  const current = run.value;
  if (
    !fullChat.value ||
    chatDebug.value ||
    current?.state !== "FAILED" ||
    !isImageFailureCode(current.safeErrorCode) ||
    (chatHeader.value?.execution?.run.ref !== current.ref &&
      (logicalChat.value ||
        selectedChatSessionRef.value ||
        graphChatNodeRef.value))
  )
    return;
  return {
    runRef: current.ref,
    text: serverMessage(`i18n:${current.safeErrorCode}`),
    imageFailure: {
      code: current.safeErrorCode,
      version: current.version,
      attempt: current.attempt,
    },
  };
});
const launchNotice = computed(() => {
  if (imageFailureNotice.value) return imageFailureNotice.value;
  const current = actionRun.value;
  if (!fullChat.value) return;
  // До загрузки истории показываем очередь только для открытого запуска.
  // Доступность команд по-прежнему определяется снимком всей работы.
  if (!current) {
    const anchor = run.value;
    if (
      !anchor ||
      logicalChat.value ||
      logicalChatProblem.value ||
      selectedChatSessionRef.value ||
      graphChatNodeRef.value ||
      !queueMessage.value
    )
      return;
    const text = safeRuntimeText(queueMessage.value);
    return text ? { runRef: anchor.ref, text } : undefined;
  }
  const text =
    chatQueueMessage.value ??
    safeRuntimeText(runtimeStartupMessage(current, actionNodes.value));
  return text ? { runRef: current.ref, text } : undefined;
});
const failedDiagnosticNodes = computed(() =>
  (actionNodes.value ?? []).filter((node) => node.state === "FAILED"),
);
function delegateDiagnostics(): void {
  if (!actionRun.value || failedDiagnosticNodes.value.length === 0) return;
  requestAssistantRunDebug(actionRun.value, failedDiagnosticNodes.value);
}

// Читаем защищённый снимок физического корня даже для уже завершённой ветки.
// run.changed обновляет его при неизменных версии запуска и курсоре графа.
watch(
  () => {
    const rootRef = activityTarget.value?.rootRunRef;
    return rootRef && rootRef !== openedStreamRef.value ? rootRef : undefined;
  },
  (rootRef, _, onCleanup) => {
    if (rootRef) onCleanup(realtime.acquireRun(rootRef));
  },
);
const workspaceWriterMessage = "serverMessages.WORKSPACE_WRITER_UNCONFIRMED";
const workspaceSnapshotMessage =
  `serverMessages.${workspaceSnapshotFailedReason}` as const;
const workspaceConflict = ref<{ key: string; refs: readonly string[] }>();
const workspaceRecipientKey = computed(() =>
  JSON.stringify([
    logicalChatKey.value,
    addressedRecipients.value
      .map(({ sessionRef, runRef }) => `${sessionRef}:${runRef}`)
      .sort(),
  ]),
);
function recordWorkspaceFailures(key: string, refs: readonly string[]): void {
  if (key !== workspaceRecipientKey.value || !refs.length) return;
  const previous = workspaceConflict.value;
  workspaceConflict.value = {
    key,
    refs: [
      ...new Set([...(previous?.key === key ? previous.refs : []), ...refs]),
    ],
  };
}
function recordWorkspaceConflict(
  error: AppProblem | undefined,
  key: string,
  refs: readonly string[],
): void {
  if (error?.status === 409 && error.code === workspaceSnapshotFailedReason)
    recordWorkspaceFailures(key, refs);
}
const workspaceReadinessFailures = computed(() => {
  const snapshot = logicalChat.value;
  const exact = activityTarget.value;
  const organizationRef = platform.bootstrap?.organizationRef;
  // Запрет записи не доказывает ошибку снимка. Сохраняем причину по сессии
  // даже при рассылке, когда нет единственного выбранного запуска.
  const failures = new Map<
    string,
    typeof workspaceSnapshotMessage | typeof workspaceWriterMessage
  >();
  if (workspaceConflict.value?.key === workspaceRecipientKey.value)
    for (const ref of workspaceConflict.value.refs)
      failures.set(ref, workspaceSnapshotMessage);
  for (const { runRef, sessionRef } of addressedRecipients.value) {
    const cached = platform.runs[runRef];
    const current =
      cached?.sessionRef === sessionRef &&
      cached.projectRef === snapshot?.work.projectRef &&
      snapshot?.work.executionRootRefs.includes(cached.rootRunRef)
        ? cached
        : undefined;
    const previous = snapshot?.executions.find(
      ({ run }) => run.ref === runRef && run.sessionRef === sessionRef,
    )?.run;
    const latest = [
      exact?.ref === runRef ? exact : undefined,
      current,
      previous,
    ]
      .filter((r): r is Run =>
        Boolean(r && r.sessionReadiness?.sessionRef === sessionRef),
      )
      .sort((a, b) => b.version - a.version)[0];
    if (runWorkspaceSnapshotFailed(latest, organizationRef))
      failures.set(sessionRef, workspaceSnapshotMessage);
    else if (
      latest?.sessionReadiness?.reason === "WORKSPACE_WRITER_UNCONFIRMED"
    )
      failures.set(sessionRef, workspaceWriterMessage);
  }
  return failures;
});
const staleEnvironmentTarget = computed(() => {
  const target = activityTarget.value;
  if (
    target?.target.type !== "AGENT" ||
    !target.projectRef ||
    target.sessionReadiness?.sessionRef !== target.sessionRef ||
    (target.sessionReadiness.reason !== "DEFAULT_ROLE_IMAGE_STALE" &&
      target.sessionReadiness.reason !== "ROLE_RUNTIME_CONTRACT_STALE")
  )
    return undefined;
  return { projectRef: target.projectRef, agentRef: target.target.ref };
});
const staleEnvironmentAccess = ref("");
const staleEnvironmentScope = () => {
  const target = staleEnvironmentTarget.value;
  const owner = runTabOwner();
  return target && owner
    ? JSON.stringify([owner, target.projectRef, target.agentRef])
    : "";
};
watch(
  [staleEnvironmentScope, recipientRetry],
  async ([scope], _, onCleanup) => {
    staleEnvironmentAccess.value = "";
    const target = staleEnvironmentTarget.value;
    if (!scope || !target) return;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    const signal = AbortSignal.any([controller.signal, ownerRequestSignal()]);
    try {
      await loadAssignedAgent(target.projectRef, target.agentRef, signal);
      if (!signal.aborted && staleEnvironmentScope() === scope)
        staleEnvironmentAccess.value = scope;
    } catch {
      // У чтения настроек есть собственная проверка доступа.
    }
  },
);
const staleEnvironmentLink = computed(() => {
  const target = staleEnvironmentTarget.value;
  const scope = staleEnvironmentScope();
  return target && scope && staleEnvironmentAccess.value === scope
    ? {
        name: "agent",
        params: { projectRef: target.projectRef, agentRef: target.agentRef },
        query: { tab: "environment" },
      }
    : undefined;
});
// При прямом входе в чат каталог может не загружаться. Проверяем права
// на новый запуск отдельно от чтения истории заблокированной сессии.
const launchScope = () => {
  const target = activityTarget.value;
  return target?.target.type === "AGENT" &&
    target.projectRef &&
    runTabOwner() &&
    target.sessionReadiness?.sessionRef === target.sessionRef &&
    target.sessionReadiness.reason === "WORKSPACE_WRITER_UNCONFIRMED"
    ? JSON.stringify([
        runTabOwner(),
        target.ref,
        target.sessionRef,
        target.projectRef,
        target.target.ref,
      ])
    : "";
};
const verifiedLaunch = ref("");
watch(
  [launchScope, recipientRetry, () => platform.runCatalogInvalidation],
  async ([scope], _, onCleanup) => {
    verifiedLaunch.value = "";
    const target = activityTarget.value;
    if (!scope || !target?.projectRef) return;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    const signal = AbortSignal.any([controller.signal, ownerRequestSignal()]);
    try {
      const [project, agent] = await Promise.all([
        readLaunchProject(target.projectRef, signal),
        loadAssignedAgent(target.projectRef, target.target.ref, signal),
      ]);
      if (
        !signal.aborted &&
        launchScope() === scope &&
        project.ref === target.projectRef &&
        project.nextActions.includes("CREATE_RUN") &&
        agent.nextActions.includes("LAUNCH")
      )
        verifiedLaunch.value = scope;
    } catch {
      // Доступ к истории сохраняется даже при недоступности нового запуска.
    }
  },
  { immediate: true, flush: "sync" },
);
function freshChat(target?: Run) {
  if (!target) return undefined;
  if (target.target.type === "SYSTEM_ASSISTANT") {
    if (target.assistantPin?.scope === "PROJECT" && target.projectRef)
      return {
        path: {
          name: "chat-project-assistant",
          params: { projectRef: target.projectRef },
        },
        label: "assistant.open",
      };
    if (target.assistantPin?.scope === "SYSTEM")
      return { path: { name: "chat-kodex" }, label: "assistant.open" };
    return undefined;
  }
  if (!target.projectRef || !["AGENT", "WORKFLOW"].includes(target.target.type))
    return undefined;
  const project = platform.projects[target.projectRef];
  const entity =
    target.target.type === "AGENT"
      ? platform.agents[target.target.ref]
      : platform.workflows[target.target.ref];
  if (
    launchScope() && target.ref === activityTarget.value?.ref
      ? verifiedLaunch.value !== launchScope()
      : !project?.nextActions.includes("CREATE_RUN") ||
        entity?.projectRef !== target.projectRef ||
        !entity.nextActions.includes("LAUNCH")
  )
    return undefined;
  return {
    path: {
      name: "new-run",
      params: { projectRef: target.projectRef },
      query: {
        chat: "1",
        targetType: target.target.type,
        targetRef: target.target.ref,
      },
    },
    label: "runs.new",
  };
}
const startAgain = computed(() =>
  freshChat(
    activityTarget.value ??
      (workspaceSendBlocked.value ? run.value : undefined),
  ),
);
const retryAlternative = computed(() =>
  retryStorageUnavailable.value ? freshChat(actionRun.value) : undefined,
);
const sessionStorageBlocker = computed(() =>
  runSessionStorageBlocker(
    activityTarget.value,
    platform.bootstrap?.organizationRef,
  ),
);
const canContinueDirectly = computed(() => {
  const target = activityTarget.value;
  return (
    target?.target.type !== "WORKFLOW" &&
    Boolean(target?.nextActions.includes("ADD_TURN")) &&
    !sessionStorageBlocker.value &&
    !runSessionRecoveryBlocked(target) &&
    !workspaceReadinessFailures.value.has(target?.sessionRef ?? "")
  );
});
const canSendCoordinatorFollowUp = computed(() => {
  const target = activityTarget.value;
  const readiness = target?.sessionReadiness;
  return (
    target?.target.type === "WORKFLOW" &&
    target.ref === target.rootRunRef &&
    target.state === "SUCCEEDED" &&
    target.nextActions.includes("ADD_TURN") &&
    readiness?.sessionRef === target.sessionRef &&
    readiness.storageState === "LIVE" &&
    readiness.reason === "NO_SESSION_BLOCKER"
  );
});
const terminalFollowUpTarget = computed(() => {
  const target = activityTarget.value;
  const session = targetedChatSession.value;
  const readiness = target?.sessionReadiness;
  if (
    !target ||
    !session ||
    target.ref !== session.runRef ||
    readiness?.sessionRef !== session.sessionRef ||
    readiness.storageState !== "LIVE" ||
    readiness.reason !== "NO_SESSION_BLOCKER" ||
    (target.state !== "FAILED" && target.state !== "CANCELLED") ||
    target.safeErrorCode === "RUNTIME_DELIVERY_ACCESS_DENIED" ||
    canContinueDirectly.value ||
    (target.target.type !== "AGENT" &&
      !(target.target.type === "WORKFLOW" && target.ref === target.rootRunRef))
  )
    return undefined;
  return target;
});
const graphStorageBlocker = computed(() =>
  runSessionStorageBlocker(run.value, platform.bootstrap?.organizationRef),
);
const activityDraftContext = () =>
  JSON.stringify([
    logicalChat.value?.work.rootRunRef ?? run.value?.rootRunRef ?? runRef.value,
    selectedChatSessionRef.value,
    unresolvedGraphTarget.value ? graphChatNodeRef.value : undefined,
  ]);
// В общем чате и отдельной сессии может совпадать адресат, но у них разные
// черновики. Переход туда и обратно также завершает подготовку прежнего хода.
watch(
  [runTabOwner, activityDraftContext],
  () => {
    filesOpen.value = false;
  },
  { flush: "sync" },
);
let continuationGeneration = 0;
watch(
  [runTabOwner, activityDraftContext],
  () => {
    continuationGeneration++;
  },
  { flush: "sync" },
);
const turn = useTabValue(
  runTabOwner,
  activityDraftContext,
  "run-chat-draft",
  "",
  tabString,
);
const readingPosition = useTabValue(
  runTabOwner,
  activityDraftContext,
  "run-chat-reading",
  decodeRunChatReadingPosition(undefined),
  decodeRunChatReadingPosition,
);
function saveChatPosition(position: RunChatReadingPosition) {
  const historyStartRef = logicalChat.value?.executions[0]?.run.ref;
  readingPosition.value =
    position.bookmark && !position.following && historyStartRef
      ? { ...position, historyStartRef }
      : position;
}
const restoringHistory = computed(() => {
  const chat = logicalChat.value;
  return Boolean(
    chat &&
    earlierRoot.value &&
    missingReadingRoot(
      readingPosition.value,
      chat.work.executionRootRefs,
      chat.executions.length,
    ),
  );
});
// Не применяем смещение к последней странице, пока строка для восстановления
// ещё не загружена. Каждая порция заново проверяет состав доступной работы.
watch(
  [restoringHistory, earlierRoot, logicalChatLoading, logicalChatProblem],
  ([restore, cursor, loading, problem]) => {
    if (restore && cursor && !loading && !problem) void loadEarlier();
  },
  { flush: "post" },
);
const readThrough = inject(chatReadThrough, undefined);
if (readThrough)
  trackReadMessages(
    readThrough,
    () =>
      fullChat.value && !unresolvedGraphTarget.value && !unresolvedSession.value
        ? logicalChat.value
        : undefined,
    () => selectedChatSessionRef.value,
    () => readingPosition.value.following,
  );
const pendingContinuation = useTabValue(
  runTabOwner,
  activityDraftContext,
  "run-chat-continuation",
  { input: "", key: "" },
  (value) => {
    if (
      value &&
      typeof value === "object" &&
      "input" in value &&
      "key" in value &&
      typeof value.input === "string" &&
      typeof value.key === "string"
    )
      return { input: value.input, key: value.key };
    return { input: "", key: "" };
  },
);
function activeDeliveryState(state: string): boolean {
  return ["QUEUED", "RUNNING", "WAITING_HUMAN"].includes(state);
}
const hasActiveDeliveryTarget = computed(() => {
  const exact = activityTarget.value;
  if (targetedChatSession.value)
    return Boolean(exact && activeDeliveryState(exact.state));
  return addressedRecipients.value.some((session) =>
    activeDeliveryState(session.state),
  );
});
const canDeliverWithoutTerminalPreflight = computed(
  () =>
    activityVisible.value &&
    (hasActiveDeliveryTarget.value ||
      addressedRecipients.value.length > 1 ||
      canSendCoordinatorFollowUp.value),
);
const attachmentTargetKey = computed(() => {
  if (supportReadOnly) return "";
  const work = logicalChat.value?.work;
  const terminal = terminalFollowUpTarget.value;
  return (canDeliverWithoutTerminalPreflight.value || terminal) &&
    work?.projectRef
    ? JSON.stringify([
        runTabOwner(),
        work.rootRunRef,
        work.projectRef,
        addressedRecipients.value.map((session) => session.sessionRef).sort(),
        terminal && [terminal.ref, terminal.version, terminal.state],
      ])
    : "";
});
const attachmentAccessResult = ref<{
  key: string;
  preview: WorkMessageAttachmentPreflight;
}>();
const attachmentAccess = computed(() =>
  attachmentAccessResult.value?.key === attachmentTargetKey.value
    ? attachmentAccessResult.value.preview
    : undefined,
);
const workspaceFailures = computed(() => {
  const failures = new Map(workspaceReadinessFailures.value);
  for (const recipient of attachmentAccess.value?.recipients ?? []) {
    if (
      recipient.state === "FAILED" &&
      recipient.reason === workspaceSnapshotFailedReason &&
      !failures.has(recipient.sessionRef)
    )
      failures.set(recipient.sessionRef, workspaceSnapshotMessage);
  }
  return failures;
});
const workspaceSendBlocked = computed(
  () =>
    addressedRecipients.value.length > 0 &&
    addressedRecipients.value.every(({ sessionRef }) =>
      workspaceFailures.value.has(sessionRef),
    ),
);
const terminalFollowUpRecipient = computed(() => {
  const target = terminalFollowUpTarget.value;
  const preview = attachmentAccess.value;
  return target && preview && !preview.reason
    ? preview.recipients.find(
        (recipient) => recipient.sessionRef === target.sessionRef,
      )
    : undefined;
});
const attachmentPreflightProblem = ref<AppProblem>();
const retryAttachmentAccess = ref(0);
// Отказ на текст относится к конкретным адресатам. Отказ только на файл
// сохраняет переписку, а остановка требует независимого права отмены.
const deliveryAccessRevoked = computed(() => {
  const preview = attachmentAccess.value;
  return Boolean(
    preview &&
    addressedRecipients.value.length &&
    addressedRecipients.value.every(({ sessionRef }) =>
      preview.recipients.some(
        (recipient) =>
          recipient.sessionRef === sessionRef &&
          recipient.reason === "ACCESS_REVOKED",
      ),
    ),
  );
});
const canStopDelivery = computed(() =>
  Boolean(
    (activityTarget.value ?? actionRun.value)?.nextActions.includes("CANCEL"),
  ),
);
const canDeliverWorkMessage = computed(
  () =>
    !workspaceSendBlocked.value &&
    !sessionStorageBlocker.value &&
    !deliveryAccessRevoked.value &&
    (canDeliverWithoutTerminalPreflight.value ||
      Boolean(
        terminalFollowUpRecipient.value &&
        workMessageTextAllowed(terminalFollowUpRecipient.value),
      )),
);
const continuationNotificationProject = computed(() => {
  if (supportReadOnly) return undefined;
  const target = activityTarget.value;
  return activityVisible.value &&
    !canDeliverWorkMessage.value &&
    canContinueDirectly.value &&
    target?.target.type === "AGENT"
    ? target.projectRef
    : undefined;
});
const {
  notificationChannels: continuationNotificationChannels,
  explicitPersonalSelection,
  notificationBase,
  notificationBaseOnly,
} = useRunNotificationChannels(
  runTabOwner,
  () => continuationNotificationProject.value,
);
const continuationNotificationRefs = useTabValue<string[] | undefined>(
  runTabOwner,
  activityDraftContext,
  "run-chat-notification-refs",
  undefined,
  decodeNotificationRefs,
);
const selectedContinuationNotificationRefs = computed(() => {
  const saved = continuationNotificationRefs.value;
  return (continuationNotificationChannels.value ?? [])
    .filter(({ ref }) => saved === undefined || saved.includes(ref))
    .map(({ ref }) => ref);
});
const continuationNotificationSelection = computed(() => {
  if (!continuationNotificationProject.value) return undefined;
  if (!continuationNotificationChannels.value)
    return continuationNotificationRefs.value === undefined
      ? undefined
      : { channelRefs: [], explicitPersonal: true };
  return {
    channelRefs: selectedContinuationNotificationRefs.value,
    ...(explicitPersonalSelection.value ? { explicitPersonal: true } : {}),
  };
});
const pausedRecipients = computed(() =>
  addressedRecipients.value.filter((session) => session.paused),
);
const continuationNotice = computed<
  | {
      message: string;
      action: "REFRESH" | "SESSIONS" | "START_NEW" | "ENVIRONMENT";
    }
  | undefined
>(() => {
  if (
    !logicalChat.value ||
    logicalChatLoading.value ||
    graphTargetLoading.value ||
    targetReadLoading.value ||
    resolvingDefaultRecipients.value
  )
    return undefined;
  if (unresolvedGraphTarget.value || unresolvedSession.value)
    return {
      message: unresolvedGraphTarget.value
        ? "runs.chatGraphSessionUnavailable"
        : "runs.chatSessionUnavailable",
      action: participants.value.length ? "SESSIONS" : "REFRESH",
    };
  if (deliveryAccessRevoked.value)
    return {
      message: "runs.delivery.reasons.ACCESS_REVOKED",
      action: "REFRESH",
    };
  if (
    activityTarget.value?.sessionReadiness?.sessionRef ===
      activityTarget.value?.sessionRef &&
    activityTarget.value?.sessionReadiness?.reason ===
      "WORKSPACE_WRITER_UNCONFIRMED"
  )
    return {
      message: workspaceWriterMessage,
      action: isTerminalRun(activityTarget.value) ? "START_NEW" : "REFRESH",
    };
  if (workspaceSendBlocked.value)
    return {
      message: addressedRecipients.value.some(
        ({ sessionRef }) =>
          workspaceFailures.value.get(sessionRef) === workspaceWriterMessage,
      )
        ? "runs.recipientsNotReady"
        : workspaceSnapshotMessage,
      action: "START_NEW",
    };
  const target = activityTarget.value;
  if (!target) {
    if (canDeliverWorkMessage.value) return undefined;
    if (targetedChatSession.value)
      return { message: "runs.chatRecipientUnconfirmed", action: "REFRESH" };
    return participants.value.length
      ? { message: "runs.chatSessionUnavailable", action: "SESSIONS" }
      : { message: "runs.chatNoSessions", action: "REFRESH" };
  }
  if (
    target.state === "FAILED" &&
    target.safeErrorCode === "RUNTIME_DELIVERY_ACCESS_DENIED"
  )
    return {
      message: "serverMessages.RUNTIME_DELIVERY_ACCESS_DENIED",
      action: "START_NEW",
    };
  const canSend = canDeliverWorkMessage.value || canContinueDirectly.value;
  const readiness = target.sessionReadiness;
  if (readiness?.sessionRef === target.sessionRef) {
    switch (readiness.reason) {
      case "UNSUPPORTED_NATIVE_VERSION":
        return { message: "runs.chatPriorVersion", action: "START_NEW" };
      case "SESSION_EFFECT_PENDING":
        return {
          message: "serverMessages.SESSION_EFFECT_PENDING",
          action: "REFRESH",
        };
      case "STORAGE_NOT_LIVE":
        if (
          readiness.storageState === "INITIALIZING" &&
          runRetryStorageUnavailable(target)
        )
          return {
            message:
              target.safeErrorCode === "RUNTIME_CHECKPOINT_MISSING"
                ? "serverMessages.RUNTIME_CHECKPOINT_MISSING"
                : "runs.retryStorageUnavailable",
            action: "START_NEW",
          };
        if (readiness.storageState === "PURGED")
          return { message: "runs.chatStoragePurged", action: "START_NEW" };
        if (readiness.storageState === "ERROR")
          return {
            message: "common.sessionStorageUnavailable",
            action: "START_NEW",
          };
        if (canSend) return undefined;
        if (readiness.storageState === "ARCHIVED")
          return { message: "runs.chatStorageArchived", action: "REFRESH" };
        return { message: "runs.chatStorageNotReady", action: "REFRESH" };
      case "SESSION_ACCOUNT_UNAVAILABLE":
        return { message: "runs.chatAccountUnavailable", action: "REFRESH" };
      case "EARLIER_EXECUTION":
        return { message: "runs.chatEarlierExecution", action: "REFRESH" };
      case "DEFAULT_ROLE_IMAGE_STALE":
      case "ROLE_RUNTIME_CONTRACT_STALE":
        if (canSend) return undefined;
        return {
          message:
            readiness.reason === "DEFAULT_ROLE_IMAGE_STALE"
              ? "runtime.environmentDefaultImageStale"
              : "serverMessages.ROLE_RUNTIME_CONTRACT_STALE",
          action: staleEnvironmentLink.value ? "ENVIRONMENT" : "REFRESH",
        };
    }
  }
  if (canSend || pausedRecipients.value.length) return undefined;
  if (terminalFollowUpTarget.value) {
    if (attachmentPreflightProblem.value || attachmentAccess.value?.reason)
      return { message: "runs.chatRecipientUnconfirmed", action: "REFRESH" };
    const recipient = terminalFollowUpRecipient.value;
    return {
      message: recipient
        ? `runs.delivery.reasons.${recipient.reason ?? "UNKNOWN"}`
        : "runs.chatCheckingContinuation",
      action: "REFRESH",
    };
  }
  if (activeDeliveryState(target.state))
    return { message: "runs.chatDeliveryNotReady", action: "REFRESH" };
  return target.state === "CANCELLING"
    ? { message: "runs.chatSessionStopping", action: "REFRESH" }
    : { message: "runs.chatNoContinuation", action: "START_NEW" };
});
const stoppableRecipients = computed(() =>
  !canStopDelivery.value
    ? []
    : addressedRecipients.value.filter(
        (session) => !session.paused && activeDeliveryState(session.state),
      ),
);
const workMessages = useWorkMessages(
  () => {
    const owner = runTabOwner();
    const rootRunRef = logicalChat.value?.work.rootRunRef;
    return activityVisible.value && owner && rootRunRef
      ? { owner, rootRunRef }
      : undefined;
  },
  () =>
    participants.value.some((session) => activeDeliveryState(session.state)),
);
watch(
  [defaultRecipientScope, recipientRetry],
  async ([scope], _, onCleanup) => {
    defaultRecipientProof.value = undefined;
    defaultRecipientProblem.value = undefined;
    if (!scope) return;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    const signal = AbortSignal.any([controller.signal, ownerRequestSignal()]);
    try {
      const preview = await workMessages.preflight("STEER", [], signal);
      if (signal.aborted || defaultRecipientScope.value !== scope) return;
      const refs = preview.recipients.map((recipient) => recipient.sessionRef);
      if (
        preview.reason ||
        !refs.length ||
        selectChatRecipients(participants.value, refs).length !== refs.length
      )
        throw new Error("Work message recipient selection is unavailable");
      defaultRecipientProof.value = { scope, refs, preview };
    } catch (error) {
      if (!signal.aborted && defaultRecipientScope.value === scope)
        defaultRecipientProblem.value = asProblem(error);
    }
  },
  { immediate: true },
);
const checkingAttachments = ref(false);
let attachmentCheckController: AbortController | undefined;
const attachmentSelectionKey = computed(() =>
  JSON.stringify([
    attachmentTargetKey.value,
    turnAttachmentState.value.fileRefs ?? [],
  ]),
);
const attachmentProof = ref<{
  key: string;
  mode: WorkMessageMode;
  attachmentSetRef: string;
  result: WorkMessageAttachmentPreflight;
}>();
const activeAttachmentProof = computed(() =>
  attachmentProof.value?.key === attachmentSelectionKey.value
    ? attachmentProof.value
    : undefined,
);
function cancelAttachmentCheck(): void {
  attachmentCheckController?.abort();
  attachmentCheckController = undefined;
  checkingAttachments.value = false;
}
watch(
  attachmentSelectionKey,
  () => {
    cancelAttachmentCheck();
    attachmentProof.value = undefined;
  },
  { flush: "sync" },
);
const canAttachDuringWork = computed(() =>
  Boolean(
    attachmentTargetKey.value &&
    attachmentAccess.value?.recipients.some(
      (recipient) =>
        recipient.state === "ACCEPTED" &&
        !workspaceReadinessFailures.value.has(recipient.sessionRef),
    ),
  ),
);
function waitingForAttachmentSession(
  preview?: WorkMessageAttachmentPreflight,
): boolean {
  return Boolean(
    preview?.recipients.some(
      (recipient) =>
        recipient.state === "FAILED" &&
        recipient.reason === "ATTACHMENT_SESSION_UNAVAILABLE",
    ),
  );
}
const activeAttachmentProject = computed(() =>
  canDeliverWorkMessage.value || workspaceSendBlocked.value
    ? logicalChat.value?.work.projectRef
    : undefined,
);
const nativeInputReady = computed(
  () =>
    turnAttachmentState.value.ready &&
    (turnAttachmentState.value.count > 0
      ? canAttachDuringWork.value
      : Boolean(turn.value.trim())),
);
watch(
  [attachmentTargetKey, retryAttachmentAccess],
  async ([key], [previousKey], onCleanup) => {
    if (key !== previousKey) {
      attachmentAccessResult.value = undefined;
      attachmentProof.value = undefined;
    }
    attachmentPreflightProblem.value = undefined;
    if (!key) return;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    const signal = AbortSignal.any([controller.signal, ownerRequestSignal()]);
    const recipients = addressedRecipients.value.map(
      (session) => session.sessionRef,
    );
    const isCurrent = () =>
      !signal.aborted && attachmentTargetKey.value === key;
    try {
      const defaults = defaultRecipientProof.value;
      let access =
        key !== previousKey && defaults?.scope === defaultRecipientScope.value
          ? defaults.preview
          : undefined;
      access ??= await workMessages.preflight("STEER", recipients, signal);
      for (const delay of [750, 2500, 6000]) {
        if (!isCurrent()) return;
        attachmentAccessResult.value = { key, preview: access };
        if (!waitingForAttachmentSession(access)) return;
        // Пока исполнитель получает аренду записи, сервер может ненадолго
        // отклонить вложение. Повторяем только этот временный результат.
        await new Promise<void>((resolve) => {
          AbortSignal.any([
            signal,
            AbortSignal.timeout(delay),
          ]).addEventListener("abort", () => resolve(), { once: true });
        });
        if (!isCurrent()) return;
        access = await workMessages.preflight("STEER", recipients, signal);
      }
      if (isCurrent()) attachmentAccessResult.value = { key, preview: access };
    } catch (error) {
      if (isCurrent()) attachmentPreflightProblem.value = asProblem(error);
    }
  },
  { immediate: true },
);
function attachmentModeAvailable(mode: WorkMessageMode): boolean {
  const preview = activeAttachmentProof.value;
  return (
    attachmentNeedsCheck(mode) || attachmentProofAllowsSending(preview?.result)
  );
}
function attachmentProofAllowsSending(
  preview?: WorkMessageAttachmentPreflight,
): boolean {
  return Boolean(
    preview &&
    !preview.reason &&
    preview.recipients.some((recipient) => recipient.state === "ACCEPTED"),
  );
}
function attachmentNeedsCheck(mode: WorkMessageMode): boolean {
  const preview = activeAttachmentProof.value;
  return (
    preview?.mode !== mode ||
    (!preview.result.reason &&
      !attachmentProofAllowsSending(preview.result) &&
      waitingForAttachmentSession(preview.result))
  );
}
async function checkAttachmentDelivery(
  mode: WorkMessageMode,
  sessionRefs: string[],
): Promise<void> {
  const composer = turnAttachmentComposer.value;
  if (!composer || checkingAttachments.value) return;
  const selection = attachmentSelectionKey.value;
  const recipientKey = workspaceRecipientKey.value;
  const controller = new AbortController();
  attachmentCheckController = controller;
  const signal = AbortSignal.any([controller.signal, ownerRequestSignal()]);
  const isCurrent = () =>
    !signal.aborted && selection === attachmentSelectionKey.value;
  attachmentPreflightProblem.value = undefined;
  checkingAttachments.value = true;
  try {
    const attachmentSetRef = await composer.finalize();
    if (!attachmentSetRef || !isCurrent()) return;
    const result = await workMessages.preflight(
      mode,
      sessionRefs,
      signal,
      attachmentSetRef,
    );
    if (isCurrent()) {
      attachmentProof.value = {
        key: selection,
        mode,
        attachmentSetRef,
        result,
      };
      recordWorkspaceFailures(
        recipientKey,
        result.recipients
          .filter(
            ({ state, reason }) =>
              state === "FAILED" && reason === workspaceSnapshotFailedReason,
          )
          .map(({ sessionRef }) => sessionRef),
      );
    }
  } catch (error) {
    if (isCurrent()) {
      const problem = asProblem(error);
      attachmentPreflightProblem.value = problem;
      recordWorkspaceConflict(problem, recipientKey, sessionRefs);
    }
  } finally {
    if (attachmentCheckController === controller) {
      attachmentCheckController = undefined;
      checkingAttachments.value = false;
    }
  }
}
const pendingWorkMessage = useTabValue(
  runTabOwner,
  activityDraftContext,
  "run-chat-delivery",
  decodeWorkMessageAttempt(undefined),
  decodeWorkMessageAttempt,
);
const workMessageFingerprint = (mode: WorkMessageMode, text: string) =>
  JSON.stringify([
    logicalChat.value?.work.rootRunRef,
    selectedChatSessionRef.value ?? [...chatRecipients.value].sort(),
    mode,
    text,
    isExecutionControl(mode) ? [] : (turnAttachmentState.value.fileRefs ?? []),
  ]);
const retryWorkMode = computed(() => {
  const saved = pendingWorkMessage.value;
  if (
    !saved.mode ||
    !saved.key ||
    !activityVisible.value ||
    unresolvedGraphTarget.value ||
    unresolvedSession.value
  )
    return undefined;
  const text = isExecutionControl(saved.mode) ? "" : turn.value.trim();
  return saved.input === workMessageFingerprint(saved.mode, text)
    ? saved.mode
    : undefined;
});
const canChooseRecipients = computed(
  () =>
    !selectedChatSessionRef.value &&
    !unresolvedGraphTarget.value &&
    (participants.value.length > broadcastSessionLimit ||
      new Set(participants.value.map(chatRecipientIdentity)).size > 1),
);
// Оставляем историю и действия заголовка, если сессия заведомо закрыта.
// Черновик, файлы и выбор другого исполнителя должны остаться доступны.
const awaitingRecipientAccess = computed(
  () =>
    (!activityTarget.value &&
      (targetReadLoading.value || graphTargetLoading.value)) ||
    (resolvingDefaultRecipients.value && !defaultRecipientProblem.value) ||
    Boolean(
      attachmentTargetKey.value &&
      !attachmentAccess.value &&
      !attachmentPreflightProblem.value,
    ),
);
const awaitingInitialAccess = computed(
  () =>
    !turn.value &&
    !turnAttachmentState.value.count &&
    ((!logicalChat.value && logicalChatLoading.value) ||
      awaitingRecipientAccess.value),
);
// При выборе из списка или через @ не размонтируем редактор и меню с
// клавиатурным фокусом. До окончания проверок доступен только набор текста.
const editingRecipients = ref(false);
const checkingRecipientSelection = computed(
  () =>
    editingRecipients.value &&
    canChooseRecipients.value &&
    !!logicalChat.value &&
    !turnAttachmentState.value.count &&
    awaitingRecipientAccess.value,
);
watch(
  [logicalChatKey, selectedChatSessionRef],
  () => {
    editingRecipients.value = false;
  },
  { flush: "sync" },
);
watch(
  [editingRecipients, awaitingRecipientAccess],
  ([, pending]) => {
    if (!pending) editingRecipients.value = false;
  },
  { flush: "post" },
);
const blockedDescription = useId();
const writerBlocked = computed(
  () => continuationNotice.value?.message === workspaceWriterMessage,
);
const blockedReason = computed(() => {
  if (!writerBlocked.value) return undefined;
  const closed = continuationNotice.value?.action === "START_NEW";
  const current = actionRun.value;
  const canCancel =
    !closed &&
    !supportReadOnly &&
    current?.ref === activityTarget.value?.ref &&
    current?.sessionRef === activityTarget.value?.sessionRef &&
    current?.nextActions.includes("CANCEL");
  return [
    translator.t(closed ? "runs.closedWriter" : "runs.waitingWriter"),
    canCancel ? translator.t("runs.cancelWaitingWriter") : "",
    turn.value.trim() ? translator.t("runs.unsentDraft") : "",
  ]
    .filter(Boolean)
    .join(" ");
});
const draftDialog = ref(false);
const copyResult = ref("");
const draftDestination = computed(() => {
  const target = activityTarget.value;
  if (
    !writerBlocked.value ||
    continuationNotice.value?.action !== "START_NEW" ||
    !target?.projectRef ||
    target.target.type !== "AGENT" ||
    !startAgain.value ||
    deliveryAccessRevoked.value ||
    !runTabOwner()
  )
    return "";
  return JSON.stringify([
    target.projectRef,
    target.target.type,
    target.target.ref,
    true,
  ]);
});
const newChatDraft = useTabValue(
  () => (draftDestination.value ? runTabOwner() : ""),
  () => draftDestination.value,
  "launch-task",
  "",
  tabString,
);
watch(
  [draftDestination, activityDraftContext, runTabOwner],
  () => {
    draftDialog.value = false;
    copyResult.value = "";
  },
  { flush: "sync" },
);
function startNewChat(transfer = false) {
  const next = startAgain.value;
  if (!draftDestination.value || !next) return;
  if (turn.value.trim() && !transfer) {
    draftDialog.value = true;
    return;
  }
  if (
    transfer &&
    turn.value.trim() &&
    newChatDraft.value !== turn.value &&
    !newChatDraft.value.endsWith("\n\n" + turn.value)
  )
    newChatDraft.value = [newChatDraft.value, turn.value]
      .filter(Boolean)
      .join("\n\n");
  draftDialog.value = false;
  void router.push(next.path);
}
async function copyBlockedDraft() {
  try {
    await navigator.clipboard.writeText(turn.value);
    copyResult.value = "runs.copiedDraft";
  } catch {
    copyResult.value = "runs.copyManually";
  }
}
const historyOnly = computed(() => {
  if (supportReadOnly) return true;
  const reason = continuationNotice.value?.message;
  if (
    !canChooseRecipients.value &&
    (reason === "runs.chatNoContinuation" ||
      reason === "runs.delivery.reasons.ACCESS_REVOKED" ||
      reason === "serverMessages.RUNTIME_DELIVERY_ACCESS_DENIED")
  )
    return true;
  const state = activityTarget.value?.state;
  return (
    fullChat.value &&
    (state === "FAILED" || state === "CANCELLED" || state === "SUCCEEDED") &&
    (reason === workspaceSnapshotMessage ||
      reason === "runs.recipientsNotReady") &&
    !canChooseRecipients.value &&
    !stoppableRecipients.value.length &&
    !turn.value &&
    !turnAttachmentState.value.count &&
    !checkingAttachments.value
  );
});
const recipientOptions = computed(() =>
  participants.value.map((session) => ({
    ref: session.sessionRef,
    label: recipientLabel(session),
    session,
  })),
);
const recipientSummary = computed(() => {
  const count = addressedRecipients.value.length;
  if (!count) return translator.t("runs.delivery.chooseRecipient");
  if (!chatRecipients.value.length)
    return translator.t("runs.delivery.everyone", { count });
  return addressedRecipients.value.map(recipientLabel).join(", ");
});
function setRecipients(refs: string[]): void {
  if (!canChooseRecipients.value) return;
  const recipients = selectChatRecipients(participants.value, refs);
  if (!recipients.length) return;
  editingRecipients.value = true;
  chatRecipients.value = recipients.map((session) => session.sessionRef);
}
function selectAllRecipients(): void {
  if (
    !canChooseRecipients.value ||
    participants.value.length > broadcastSessionLimit
  )
    return;
  editingRecipients.value = true;
  chatRecipients.value = [];
}

const mentionCaret = ref<number>();
const mentionDismissed = ref(false);
const mentionList = ref<HTMLElement>();
const mentionMenuId = `chat-mentions-${useId()}`;
watch([turn, mentionCaret, selectedChatSessionRef, activityVisible], () => {
  mentionDismissed.value = false;
});
const mention = computed(() => {
  if (
    !activityVisible.value ||
    !canChooseRecipients.value ||
    mentionDismissed.value
  )
    return null;
  const end = mentionCaret.value ?? turn.value.length;
  const pattern = /(?:^|\s)@([\p{L}\p{N}_.-]*)$/u.exec(
    turn.value.slice(0, end),
  );
  if (!pattern) return null;
  return {
    query: pattern[1] ?? "",
    start: end - pattern[0].trimStart().length,
    end,
  };
});
const mentionCandidates = computed(() => {
  const pattern = mention.value;
  if (!pattern) return [];
  const query = pattern.query.toLocaleLowerCase();
  return participants.value.filter(
    (session) =>
      !chatRecipients.value.includes(session.sessionRef) &&
      recipientLabel(session).toLocaleLowerCase().includes(query),
  );
});
const sessionLabel = useChatSessionLabel();
function recipientLabel(session: {
  sessionRef: string;
  title: string;
}): string {
  return sessionLabel(session, participants.value);
}
const chatAvatarUrl = inject(chatAgentAvatarLookup, () => undefined);
function recipientAvatar(agentRef?: string): string | undefined {
  return agentRef ? chatAvatarUrl(agentRef) : undefined;
}
async function addRecipient(sessionRef: string): Promise<void> {
  if (!participants.value.some((session) => session.sessionRef === sessionRef))
    return;
  const pattern = mention.value;
  if (!chatRecipients.value.includes(sessionRef))
    setRecipients([...chatRecipients.value, sessionRef]);
  if (!pattern) return;
  turn.value =
    turn.value.slice(0, pattern.start) + turn.value.slice(pattern.end);
  mentionCaret.value = pattern.start;
  await nextTick();
  chatComposer.value?.focusAt(pattern.start);
}
function mentionKey(event: KeyboardEvent): void {
  if (!mentionCandidates.value.length || event.isComposing) return;
  if (event.key === "Escape") {
    event.stopPropagation();
    mentionDismissed.value = true;
    return;
  }
  if (
    (event.key === "ArrowDown" || event.key === "ArrowUp") &&
    !event.altKey &&
    !event.shiftKey
  ) {
    event.preventDefault();
    const options =
      mentionList.value?.querySelectorAll<HTMLButtonElement>("button");
    if (options?.length)
      options.item(event.key === "ArrowUp" ? options.length - 1 : 0).focus();
  }
}
function mentionListKey(event: KeyboardEvent): void {
  const options = [
    ...(mentionList.value?.querySelectorAll<HTMLButtonElement>("button") ?? []),
  ];
  const index = options.findIndex((option) => option === event.target);
  if (event.key === "Escape") {
    event.stopPropagation();
    mentionDismissed.value = true;
    chatComposer.value?.focus();
  } else if (event.key === "Home" || event.key === "End") {
    event.preventDefault();
    (event.key === "Home" ? options[0] : options.at(-1))?.focus();
  } else if (event.key === "ArrowUp" || event.key === "ArrowDown") {
    event.preventDefault();
    if (event.key === "ArrowUp" && index <= 0) chatComposer.value?.focus();
    else options[index + (event.key === "ArrowUp" ? -1 : 1)]?.focus();
  }
}
function editCancelledMessage(message: WorkMessage): void {
  if (
    !message.mine ||
    !message.text ||
    !message.recipients.every((recipient) => recipient.state === "CANCELLED") ||
    turn.value.trim()
  )
    return;
  if (!selectedChatSessionRef.value)
    chatRecipients.value = message.recipients.map(
      (recipient) => recipient.sessionRef,
    );
  turn.value = message.text;
  chatComposer.value?.focus();
}
const chatComposer = ref<{ focus(): void; focusAt(position: number): void }>();
function clarifyMessage(message: WorkMessage): void {
  const delivered = message.recipients.filter(
    (recipient) => recipient.state === "DELIVERED",
  );
  if (selectedChatSessionRef.value) {
    if (
      !delivered.some(
        (recipient) => recipient.sessionRef === selectedChatSessionRef.value,
      )
    )
      return;
  } else
    chatRecipients.value = delivered.map((recipient) => recipient.sessionRef);
  chatComposer.value?.focus();
}
async function submitChat(mode: WorkMessageMode = "STEER"): Promise<void> {
  if (
    supportReadOnly ||
    checkingRecipientSelection.value ||
    !activityVisible.value ||
    unresolvedGraphTarget.value ||
    unresolvedSession.value
  )
    return;
  if (mode !== "STOP" && deliveryAccessRevoked.value) return;
  if ((mode === "STOP" || mode === "INTERRUPT") && !canStopDelivery.value)
    return;
  const retrying = retryWorkMode.value === mode;
  if (
    !retrying &&
    (broadcastSessionLimitExceeded.value || resolvingDefaultRecipients.value)
  )
    return;
  const control = isExecutionControl(mode);
  const recipients =
    mode === "RESUME"
      ? pausedRecipients.value
      : mode === "STOP"
        ? stoppableRecipients.value
        : addressedRecipients.value;
  if (
    mode !== "STOP" &&
    (workspaceSendBlocked.value ||
      (recipients.length > 0 &&
        recipients.every(({ sessionRef }) =>
          workspaceFailures.value.has(sessionRef),
        )))
  )
    return;
  const available = control
    ? recipients.length > 0
    : mode === "STEER"
      ? canDeliverWorkMessage.value
      : hasActiveDeliveryTarget.value;
  if (!available && !retrying) {
    if (mode === "STEER" && !retryWorkMode.value) await continueRun();
    return;
  }
  if (busy.value || workMessages.busy.value || checkingAttachments.value)
    return;
  const text = control ? "" : turn.value.trim();
  const hasFiles = !control && turnAttachmentState.value.count > 0;
  if (!control && !retrying && !nativeInputReady.value) return;
  const sessionRefs = recipients.map((session) => session.sessionRef);
  if (!sessionRefs.length && !retrying) return;
  const context = activityDraftContext();
  const recipientKey = workspaceRecipientKey.value;
  const selection = attachmentSelectionKey.value;
  const composer = turnAttachmentComposer.value;
  let attachmentSetRef = retrying
    ? pendingWorkMessage.value.attachmentSetRef
    : undefined;
  if (hasFiles && !retrying) {
    const proof = activeAttachmentProof.value;
    if (!proof || attachmentNeedsCheck(mode)) {
      await checkAttachmentDelivery(mode, sessionRefs);
      return;
    }
    if (!attachmentModeAvailable(mode)) return;
    attachmentSetRef = proof.attachmentSetRef;
  }
  const attempt = freezeWorkMessageAttempt(
    pendingWorkMessage.value,
    workMessageFingerprint(mode, text),
    mode,
    sessionRefs,
    idempotencyKey,
    attachmentSetRef,
  );
  pendingWorkMessage.value = attempt;
  const sent = await workMessages.send(
    mode,
    text,
    attempt.sessionRefs,
    attempt.key,
    attempt.attachmentSetRef,
  );
  if (!sent && mode !== "STOP")
    recordWorkspaceConflict(
      workMessages.problem.value,
      recipientKey,
      attempt.sessionRefs,
    );
  if (
    sent &&
    context === activityDraftContext() &&
    pendingWorkMessage.value.key === attempt.key
  ) {
    pendingWorkMessage.value = decodeWorkMessageAttempt(undefined);
    if (!control && turn.value.trim() === text) turn.value = "";
    if (attempt.attachmentSetRef && selection === attachmentSelectionKey.value)
      composer?.clear();
  }
}
watch(
  () =>
    workMessages.items.value
      .flatMap((message) =>
        isExecutionControl(message.mode)
          ? message.recipients.map(
              (recipient) =>
                `${message.ref}:${recipient.sessionRef}:${recipient.state}`,
            )
          : [],
      )
      .join("\n"),
  (next) => {
    // В первой странице могут быть квитанции остановки из старых ходов.
    // Перечитываем адресатов и текущие графы как после обычной досылки.
    if (next) void refreshAfterContinuation();
  },
);
watch(
  [() => realtime.platformState.state, runRef],
  ([state, ref], previous, onCleanup) => {
    if (state !== "live" || ref !== previous[1]) return;
    void workMessages.refresh();
    // Поток может восстановиться после исчерпания попыток чтения решений.
    // Проверяем только неудавшееся чтение и сохраняем паузу сервера.
    const failure = platform.problems.gates;
    if (!failure?.retryable || !run.value || !runTabOwner()) return;
    const ownerScope = ownerRequestSignal();
    const timer = window.setTimeout(
      () => {
        const current = run.value;
        if (
          ownerScope.aborted ||
          runRef.value !== ref ||
          !current ||
          platform.problems.gates !== failure ||
          platform.loading.gates
        )
          return;
        void platform.loadGates(current.projectRef, current.rootRunRef);
      },
      (failure.retryAfterSeconds ?? 0) * 1000,
    );
    onCleanup(() => window.clearTimeout(timer));
  },
);
const targetReadProblem = ref<AppProblem>();
watch([targetedChatScope, recipientRetry], async ([scope], _, onCleanup) => {
  exactChatRecipient.value = undefined;
  recipientAtRead.value = undefined;
  targetReadProblem.value = undefined;
  targetReadLoading.value = false;
  const snapshot = logicalChat.value;
  const target = targetedChatSession.value;
  const organizationRef = platform.bootstrap?.organizationRef;
  if (!scope || !snapshot || !target || !organizationRef) return;
  const controller = new AbortController();
  onCleanup(() => controller.abort());
  const signal = AbortSignal.any([controller.signal, ownerRequestSignal()]);
  targetReadLoading.value = true;
  try {
    recipientAtRead.value = platform.runs[target.runRef];
    const details = await readChatRecipient(
      snapshot,
      target.sessionRef,
      organizationRef,
      signal,
    );
    if (!signal.aborted && targetedChatScope.value === scope)
      exactChatRecipient.value = details;
  } catch (error) {
    if (!signal.aborted) targetReadProblem.value = asProblem(error);
  } finally {
    if (!signal.aborted && targetedChatScope.value === scope)
      targetReadLoading.value = false;
  }
});
const modelChoice = useTabValue(
  runTabOwner,
  () =>
    JSON.stringify([
      activityDraftContext(),
      activityTarget.value?.sessionRef,
      activityTarget.value?.ref,
    ]),
  "run-chat-model-choice",
  "",
  tabString,
);
const modelChoices =
  ref<Awaited<ReturnType<typeof loadAttachmentEligibility>>["modelChoices"]>();
const choiceStale = computed(() =>
  Boolean(
    modelChoice.value &&
    !modelChoices.value?.some((item) => item.ref === modelChoice.value),
  ),
);
const turnAttachmentScope = computed(() => {
  const current = activityTarget.value;
  if (
    !activityVisible.value ||
    !current?.projectRef ||
    !canContinueDirectly.value ||
    current.target.type !== "AGENT"
  )
    return undefined;
  return {
    actor: platform.bootstrap?.currentUser.ref,
    organization: platform.bootstrap?.organizationRef,
    projectRef: current.projectRef,
    runRef: current.ref,
    runVersion: current.version,
    targetRef: current.target.ref,
    targetType: current.target.type,
    targetVersion: current.target.version,
  };
});
const turnAttachmentScopeKey = computed(() =>
  turnAttachmentScope.value ? JSON.stringify(turnAttachmentScope.value) : "",
);
const eligibleTurnAttachmentScope = ref("");
const canRetryTurnAttachments = ref(false);
const canAttachToTurn = computed(() =>
  canDeliverWorkMessage.value
    ? canAttachDuringWork.value
    : Boolean(turnAttachmentScopeKey.value) &&
      eligibleTurnAttachmentScope.value === turnAttachmentScopeKey.value,
);
const attachmentStatusKey = computed(() => {
  if (canAttachToTurn.value) return;
  if (!canDeliverWorkMessage.value) {
    return activityTarget.value?.projectRef && canContinueDirectly.value
      ? "runs.chatFilesUnavailable"
      : undefined;
  }
  if (!attachmentAccess.value) return;
  return waitingForAttachmentSession(attachmentAccess.value)
    ? "runs.delivery.attachmentSessionPreparing"
    : "runs.delivery.activeFilesUnavailable";
});
// Переходы между попытками подключения не меняют права. Сверяем
// восстановление потока вместе с курсором, в том же цикле обновления.
const turnAttachmentReconnected = ref(0);
let turnAttachmentRetryAt = 0;
let nextAttachmentCursorCheck = 0;
watch(
  () => realtime.platformState.state,
  (state) => {
    if (state === "live") turnAttachmentReconnected.value++;
  },
  { flush: "sync" },
);
watch(
  [
    turnAttachmentScopeKey,
    retryAttachmentAccess,
    () => realtime.platformSequence,
    turnAttachmentReconnected,
  ],
  async ([scopeKey, retry, , reconnected], previous, onCleanup) => {
    const cursorOnly =
      scopeKey === previous[0] &&
      retry === previous[1] &&
      reconnected === previous[3];
    if (!cursorOnly) nextAttachmentCursorCheck = 0;
    canRetryTurnAttachments.value = false;
    if (scopeKey !== previous[0]) {
      eligibleTurnAttachmentScope.value = "";
      modelChoices.value = undefined;
    }
    const scope = turnAttachmentScope.value;
    if (!scope?.actor || !scope.organization || !scopeKey) return;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    const signal = AbortSignal.any([controller.signal, ownerRequestSignal()]);
    let eligible = false;
    try {
      // Первое событие проверяем сразу. Новые курсоры отменяют прежний
      // ответ, но не сдвигают срок следующей сверки. Смена цели, ручной
      // повтор и возврат связи ждут только серверный Retry-After.
      const remaining =
        Math.max(turnAttachmentRetryAt, nextAttachmentCursorCheck) - Date.now();
      if (remaining > 0) await waitForRead(remaining, signal);
      signal.throwIfAborted();
      if (cursorOnly) nextAttachmentCursorCheck = Date.now() + 400;
      const { projectRef, runRef, targetRef, targetType } = scope;
      const result = await loadAttachmentEligibility(
        { projectRef, runRef, targetRef, targetType },
        signal,
      );
      if (signal.aborted) return;
      modelChoices.value =
        result.runVersion === scope.runVersion
          ? result.modelChoices
          : undefined;
      eligible = result.eligible && result.runVersion === scope.runVersion;
    } catch (error) {
      // Повторяем только проверку доступа. Текст остаётся в черновике,
      // а явный отказ сервера не предлагает бессмысленную повторную проверку.
      if (signal.aborted) return;
      modelChoices.value = undefined;
      const failure = asProblem(error);
      if (failure.status === 429 && failure.retryAfterSeconds)
        turnAttachmentRetryAt = Date.now() + failure.retryAfterSeconds * 1000;
      canRetryTurnAttachments.value = failure.retryable;
    }
    eligibleTurnAttachmentScope.value = eligible ? scopeKey : "";
  },
  { immediate: true },
);
watch(
  canAttachToTurn,
  (allowed) => {
    if (allowed || activeAttachmentProject.value) return;
    turnAttachmentState.value = emptyTurnAttachments;
  },
  { flush: "sync" },
);
function retryActivityRead(): void {
  if (logicalChatProblem.value) void refreshLogicalChat();
  else if (targetReadProblem.value || defaultRecipientProblem.value)
    recipientRetry.value++;
  else if (graphTargetProblem.value) graphTargetRetry.value++;
}
async function refreshContinuationTarget(): Promise<void> {
  const chat = logicalChatKey.value;
  const target = targetedChatScope.value;
  const node = graphChatNodeRef.value;
  const accessKey = attachmentTargetKey.value;
  await refreshLogicalChat();
  if (!chat || logicalChatKey.value !== chat) return;
  if (accessKey && attachmentTargetKey.value === accessKey)
    retryAttachmentAccess.value++;
  if (node && graphChatNodeRef.value === node) graphTargetRetry.value++;
  else if (
    (target && targetedChatScope.value === target) ||
    defaultRecipientScope.value
  )
    recipientRetry.value++;
}
const gateDialogOpen = ref(false);
const statisticsOpen = ref(false);
watch([runRef, fullChat], () => {
  statisticsOpen.value = false;
});
const hasAuthoritativeSnapshot = computed(() =>
  Boolean(platform.runs[runRef.value] && graph.value),
);
const fatalLoadProblem = computed(() =>
  hasAuthoritativeSnapshot.value
    ? undefined
    : platform.runProblems[runRef.value],
);
const refreshProblem = computed(() =>
  hasAuthoritativeSnapshot.value
    ? (artifactProblem.value ??
      platform.runProblems[runRef.value] ??
      platform.problems.gates ??
      platform.problems.artifacts)
    : undefined,
);
// Адрес чата может указывать на первый запуск. Ссылку даёт только открытая
// редакция из текущего исполнения с действующим правом ответа в этой сессии.
const chatReviewRoute = computed(() => {
  const current = actionRun.value;
  const owner = platform.bootstrap;
  if (
    !fullChat.value ||
    supportReadOnly ||
    supportViewRef() ||
    owner?.supportViewRef ||
    !owner?.organizationRef ||
    !current?.projectRef ||
    current.projectRef !== logicalChat.value?.work.projectRef ||
    current.ref !== current.rootRunRef ||
    current.target.type !== "AGENT" ||
    current.source !== "CONTROL_CENTER" ||
    !owner.currentUser.ref ||
    current.initiator.ref !== owner.currentUser.ref ||
    current.state !== "WAITING_HUMAN" ||
    (selectedChatSessionRef.value &&
      selectedChatSessionRef.value !== current.sessionRef) ||
    unresolvedSession.value ||
    targetReadProblem.value ||
    platform.runReadDenials.has(current.ref) ||
    platform.runProblems[current.ref] ||
    platform.problems.gates
  )
    return undefined;
  const known = platform.runs[current.ref];
  if (
    known &&
    known.version >= current.version &&
    known.state !== current.state
  )
    return undefined;
  const reviews = current.gateRefs.filter((ref) => {
    const gate = platform.gates[ref];
    return (
      gate?.ref === ref &&
      gate.textReview &&
      gate.runRef === current.ref &&
      gate.projectRef === current.projectRef &&
      hasValidGateScope(gate, owner.organizationRef) &&
      gate.state === "OPEN" &&
      gate.nextActions.includes("RESOLVE_GATE") &&
      gate.allowedDecisions.length > 0
    );
  });
  const [gateRef] = reviews;
  if (reviews.length === 1 && gateRef) {
    return {
      path: "/decisions",
      query: { gateRef, projectRef: current.projectRef },
    };
  }
  return undefined;
});
const refreshKey = computed(() => {
  const rootRef = graph.value?.runRef ?? run.value?.rootRunRef ?? runRef.value;
  return authoritativeRunRefreshKey(run.value, platform.events[rootRef] ?? {});
});

function visibleArtifactRefs(snapshot: Run, snapshotGraph: RunGraph) {
  const history = logicalChat.value;
  const first = history?.executions[0];
  if (
    first &&
    history.work.projectRef === snapshot.projectRef &&
    history.work.executionRootRefs.includes(snapshot.rootRunRef)
  )
    return runArtifactReferences(
      first.run,
      first.graph,
      history.executions,
      chatDebug.value,
    );
  return runArtifactReferences(snapshot, snapshotGraph);
}

async function hydrateSnapshotArtifacts(
  snapshot: Run,
  snapshotGraph: RunGraph,
  missingOnly = false,
): Promise<void> {
  const refs = visibleArtifactRefs(snapshot, snapshotGraph).filter((ref) => {
    const cached = platform.artifacts[ref];
    return !missingOnly || !cached || !hydratedArtifacts.has(cached);
  });
  if (!refs.length) return;
  const key = `${snapshot.ref}:${refs.join(",")}`;
  if (artifactHydrationKey === key && artifactHydrationPromise)
    return artifactHydrationPromise;
  artifactController?.abort();
  const controller = new AbortController();
  artifactController = controller;
  artifactHydrationKey = key;
  artifactProblem.value = undefined;
  const reading = hydrateRunArtifacts(
    refs,
    async (artifactRef) => {
      let artifact: Artifact;
      try {
        artifact = await platform.readArtifact(
          artifactRef,
          controller.signal,
          snapshot.projectRef,
        );
      } catch (error) {
        if (!supportReadOnly || controller.signal.aborted) throw error;
        // Отказ для одного результата не отменяет проверку остальных.
        const cached = platform.artifacts[artifactRef];
        if (cached) hydratedArtifacts.delete(cached);
        const failure = asProblem(error);
        if (![403, 404].includes(failure.status))
          artifactProblem.value = failure;
        return;
      }
      const stored = platform.artifacts[artifactRef];
      if (
        stored?.version === artifact.version &&
        stored.currentRevisionRef === artifact.currentRevisionRef &&
        stored.digest === artifact.digest
      )
        hydratedArtifacts.add(stored);
    },
    controller.signal,
  );
  artifactHydrationPromise = reading;
  try {
    await reading;
  } catch (error) {
    if (runRef.value === snapshot.ref && !controller.signal.aborted)
      artifactProblem.value = asProblem(error);
    controller.abort();
    throw error;
  } finally {
    if (artifactHydrationPromise === reading) {
      artifactHydrationPromise = undefined;
      artifactHydrationKey = undefined;
      if (supportRecheckPending) {
        supportRecheckPending = false;
        if (!controller.signal.aborted) recheckSupportFiles();
      }
    }
  }
}

// При долгой передаче сохраняем максимум одну следующую проверку.
// Изменение доступа к файлу не обязано менять версию запуска.
function recheckSupportFiles(): void {
  if (
    !run.value ||
    !graph.value ||
    document.hidden ||
    observedView !== supportViewRef() ||
    observedView !== platform.bootstrap?.supportViewRef
  )
    return;
  if (artifactHydrationPromise) {
    supportRecheckPending = true;
    return;
  }
  void hydrateSnapshotArtifacts(run.value, graph.value).catch(() => {
    // Ошибка уже показана в карточке запуска.
  });
}
onSupportFilesVerified(recheckSupportFiles);

async function refreshAuthoritativeState(ref: string): Promise<void> {
  if (!platform.bootstrap) await platform.loadBootstrap();
  if (runRef.value !== ref) return;
  await platform.loadRun(ref);
  if (runRef.value !== ref) return;
  if (platform.runProblems[ref]) throw platform.runProblems[ref];
  const snapshot = platform.runs[ref];
  if (!snapshot) return;
  const snapshotGraph =
    platform.graphs[snapshot.rootRunRef] ?? platform.graphs[ref];
  if (!snapshotGraph) throw new Error("Run artifact graph is unavailable");
  await Promise.all([
    platform.loadGates(snapshot.projectRef, snapshot.rootRunRef),
    hydrateSnapshotArtifacts(snapshot, snapshotGraph),
  ]);
  if (runRef.value !== ref) return;
  const relatedProblem = platform.problems.gates;
  if (relatedProblem) throw relatedProblem;
}
const refreshScheduler = createRunRefreshScheduler(refreshAuthoritativeState, {
  shouldRetry: (error) => error instanceof AppProblem && error.retryable,
});
let lastRefreshKey: string | undefined;

async function load(ref = runRef.value): Promise<void> {
  await refreshScheduler.request(ref);
}
async function command(action: "CANCEL" | "RETRY") {
  const current = actionRun.value;
  const anchor = runRef.value;
  if (
    busy.value ||
    !current?.nextActions.includes(action) ||
    (action === "RETRY" && retryBlocked.value)
  )
    return;
  const generation = mutationGeneration;
  const project = routeProjectRef.value ?? current.projectRef;
  busy.value = true;
  problem.value = undefined;
  try {
    const next = await platform.changeRun(current, { action });
    if (
      !mutationCurrent(generation, anchor) ||
      actionRun.value?.ref !== current.ref
    )
      return;
    if (action === "RETRY" && next.ref !== runRef.value)
      await router.replace({
        path: runPath(next.ref, project),
        query: fullChat.value ? { chat: "1" } : {},
      });
  } catch (error) {
    if (mutationCurrent(generation, anchor)) problem.value = asProblem(error);
  } finally {
    if (mutationCurrent(generation, anchor)) busy.value = false;
  }
}
async function continueRun() {
  const current = activityTarget.value;
  if (
    busy.value ||
    !current ||
    !canContinueDirectly.value ||
    choiceStale.value ||
    workspaceSendBlocked.value ||
    !turn.value.trim() ||
    !turnAttachmentState.value.ready
  )
    return;
  const generation = mutationGeneration;
  const anchor = runRef.value;
  const sessionRef = current.sessionRef;
  const draftGeneration = continuationGeneration;
  const recipientKey = workspaceRecipientKey.value;
  const modelChoiceRef = modelChoice.value;
  const stillAllowed = () =>
    canContinueDirectly.value &&
    !choiceStale.value &&
    modelChoice.value === modelChoiceRef;
  const stillSelected = () =>
    mutationCurrent(generation, anchor) &&
    draftGeneration === continuationGeneration &&
    activityTarget.value?.ref === current.ref &&
    activityTarget.value.sessionRef === sessionRef;
  const composer = canAttachToTurn.value
    ? turnAttachmentComposer.value
    : undefined;
  const attachmentScope = turnAttachmentScopeKey.value;
  const input = {
    runRef: current.ref,
    ...(modelChoiceRef ? { modelChoiceRef } : {}),
    task: turn.value.trim(),
  };
  const requestedNotifications = continuationNotificationSelection.value;
  busy.value = true;
  problem.value = undefined;
  try {
    const attachmentSetRef = await composer?.finalize();
    if (!stillSelected() || !stillAllowed()) return;
    if (
      attachmentSetRef &&
      (!canAttachToTurn.value ||
        attachmentScope !== turnAttachmentScopeKey.value)
    )
      return;
    if (
      workspaceFailures.value.has(sessionRef) ||
      runSessionStorageBlocker(
        activityTarget.value,
        platform.bootstrap?.organizationRef,
      )
    )
      return;
    const notificationSelection = notificationSelectionAtSend(
      requestedNotifications,
      selectedContinuationNotificationRefs.value,
    );
    const submission = {
      ...input,
      ...(attachmentSetRef ? { attachmentSetRef } : {}),
      ...(notificationSelection ? { notificationSelection } : {}),
    };
    const fingerprint = JSON.stringify([sessionRef, submission]);
    if (
      pendingContinuation.value.input !== fingerprint ||
      !pendingContinuation.value.key
    ) {
      pendingContinuation.value = { input: fingerprint, key: idempotencyKey() };
    }
    await platform.continueSession(
      sessionRef,
      submission,
      pendingContinuation.value.key,
    );
    if (!stillSelected()) return;
    pendingContinuation.value = { input: "", key: "" };
    if (modelChoice.value === modelChoiceRef) modelChoice.value = "";
    if (turn.value.trim() === input.task) turn.value = "";
    composer?.clear();
    void refreshAfterContinuation();
  } catch (error) {
    if (stillSelected()) {
      problem.value = asProblem(error);
      if (modelChoiceRef && problem.value.status === 409)
        retryAttachmentAccess.value++;
      if (sessionRef)
        recordWorkspaceConflict(problem.value, recipientKey, [sessionRef]);
    }
  } finally {
    if (mutationCurrent(generation, anchor)) busy.value = false;
  }
}
function setGateCommentInput(
  gateRef: string,
  component: Element | ComponentPublicInstance | null,
) {
  const input = component as { focus(): void } | null;
  if (input) gateCommentInputs.set(gateRef, input);
  else gateCommentInputs.delete(gateRef);
}
function cancelGateSummary(gate: OwnerGate): string {
  const summary = gate.decisionConsequences.find(
    (effect) => effect.decision === "CANCEL",
  )?.safeSummary;
  return summary?.trim()
    ? serverMessage(summary)
    : translator.t("decisions.consequencesUnavailable");
}
function clearReviewValidation(gateRef: string) {
  Reflect.deleteProperty(reviewValidation.value, gateRef);
}
function reviewValidationMessage(gateRef: string) {
  const key = reviewValidation.value[gateRef];
  return key ? translator.t(key) : "";
}
function canSubmitReview(
  gate: OwnerGate,
  decision: OwnerGate["allowedDecisions"][number],
) {
  if (supportReadOnly || supportViewRef() || platform.bootstrap?.supportViewRef)
    return false;
  const current = openGateList.value.find(({ ref }) => ref === gate.ref);
  return (
    !!current &&
    sameOpenGate(gate, current) &&
    gateAttachmentsReady(gate.ref) &&
    current.nextActions.includes("RESOLVE_GATE") &&
    current.allowedDecisions.includes(decision) &&
    reviewReady(current)
  );
}
const gateRecovery = useGateDraftRecovery(
  comments,
  () => platform.bootstrap,
  () => (supportReadOnly ? [] : openGateList.value),
  () => runRef.value,
  () => {
    integrationConsents.value = {};
    verifiedBundleManifests.value = {};
    gateAttachmentStates.value = {};
    for (const gate of openGateList.value) markReview(gate, false);
    problem.value = undefined;
  },
  { sources: () => runGates.value, observe: gateRestrictions.observe },
);
async function decide(
  gate: OwnerGate,
  decision: "APPROVE" | "REJECT" | "REQUEST_CHANGES" | "CANCEL",
) {
  if (
    gateRecovery.blocked.value ||
    busy.value ||
    !validKubernetesChildGate(gate) ||
    !canSubmitReview(gate, decision) ||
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
  gateRecovery.dismiss();
  const recoveryGeneration = gateRecovery.generation();
  const active = () => recoveryGeneration === gateRecovery.generation();
  const generation = mutationGeneration;
  const project = run.value?.projectRef;
  const scopeRef = runRef.value;
  const rootRun = run.value?.rootRunRef;
  const selectedIntegrationConsent = gate.kubernetesChild
    ? undefined
    : integrationConsents.value[gate.ref];
  const integrationApproval =
    decision === "APPROVE" && selectedIntegrationConsent
      ? { ...selectedIntegrationConsent }
      : undefined;
  const draft = comments.value[gate.ref] ?? "";
  if (reviewCommentTooLong(draft)) {
    reviewValidation.value[gate.ref] = "decisions.commentTooLong";
  } else if (requiresDecisionComment(decision) && !draft.trim()) {
    reviewValidation.value[gate.ref] =
      decision === "REQUEST_CHANGES"
        ? "decisions.changesRequired"
        : "decisions.rejectionRequired";
  } else {
    clearReviewValidation(gate.ref);
  }
  if (reviewValidation.value[gate.ref]) {
    await nextTick();
    gateCommentInputs.get(gate.ref)?.focus();
    return;
  }
  const comment = (gate.textReview ? draft : draft.trim()) || undefined;
  const composer = gateAttachmentComposers.get(gate.ref);
  const currentGate = { ...gate };
  busy.value = true;
  problem.value = undefined;
  try {
    const attachmentSetRef = await composer?.finalize();
    if (
      !active() ||
      !mutationCurrent(generation, scopeRef) ||
      !canSubmitReview(currentGate, decision)
    )
      return;
    await platform.decide(currentGate, {
      decision,
      comment,
      ...(attachmentSetRef ? { attachmentSetRef } : {}),
      ...(integrationApproval ? { integrationApproval } : {}),
    });
    if (!active() || !mutationCurrent(generation, scopeRef)) return;
    Reflect.deleteProperty(comments.value, gate.ref);
    Reflect.deleteProperty(gateAttachmentStates.value, gate.ref);
  } catch (error) {
    if (!active() || !mutationCurrent(generation, scopeRef)) return;
    problem.value = asProblem(error);
    await platform.loadGates(project, rootRun);
  } finally {
    if (mutationCurrent(generation, scopeRef)) busy.value = false;
  }
}
function setGateAttachmentComposer(
  gateRef: string,
  component: Element | ComponentPublicInstance | null,
): void {
  const handle = component as AttachmentComposerHandle | null;
  if (handle && typeof handle.finalize === "function")
    gateAttachmentComposers.set(gateRef, handle);
  else {
    gateAttachmentComposers.delete(gateRef);
    Reflect.deleteProperty(gateAttachmentStates.value, gateRef);
  }
}
function gateAttachmentsReady(gateRef: string): boolean {
  return gateAttachmentStates.value[gateRef]?.ready ?? true;
}
function gateNodeName(gate: OwnerGate): string {
  return (
    presentedGraph.value?.nodes.find((node) => node.ref === gate.nodeRef)
      ?.displayName ?? translator.t("decisions.openNode")
  );
}
function gateIntegrationRisk(gate: OwnerGate): string {
  const risk = gate.integrationIntent?.effectPreview.risk;
  return risk === "READ" ||
    risk === "WRITE" ||
    risk === "SENSITIVE" ||
    risk === "DESTRUCTIVE"
    ? risk
    : "UNKNOWN";
}
function gateDisplayTitle(gate: OwnerGate): string {
  if (gate.kubernetesChild) return translator.t("kubernetesChildGate.title");
  if (!gate.integrationIntent) return serverMessage(gate.title);
  const risk = gateIntegrationRisk(gate);
  const key =
    risk === "READ"
      ? "decisions.integrationReadTitle"
      : risk === "WRITE"
        ? "decisions.integrationWriteTitle"
        : "decisions.integrationActionTitle";
  return translator.t(key, {
    connection: gate.integrationIntent.connectionName,
  });
}
function gateDisplayQuestion(gate: OwnerGate): string {
  if (gate.kubernetesChild) return translator.t("kubernetesChildGate.question");
  if (!gate.integrationIntent) return serverMessage(gate.contextSummary);
  return translator.t("decisions.integrationQuestion", {
    connection: gate.integrationIntent.connectionName,
    risk: translator.t(
      `decisions.integrationRisk.${gateIntegrationRisk(gate)}`,
    ),
  });
}
function inspectGateNode(gate: OwnerGate): void {
  const sessionRef = sessionOwnership.value.get(gate.nodeRef);
  const node = sessionGraph.value?.nodes.find(
    (candidate) => candidate.ref === sessionRef,
  );
  if (!node) return;
  select(node);
  gateDialogOpen.value = false;
  openActivity(node.ref);
}
function select(node: RunNode) {
  selectedRef.value = node.ref;
}
function openNodeDetails(node: RunNode): void {
  select(node);
  openActivity(node.ref);
}
function openActivity(nodeRef?: string): void {
  activityNodeRef.value = nodeRef;
  activitySelection.value = undefined;
  modalGraphSession.value = undefined;
  activityOpen.value = true;
  // Terminal WS delta может прийти раньше авторитетного Run readback с
  // вычисленными nextActions. Общий ход обновляет возможность продолжения.
  if (!nodeRef) void refreshScheduler.request(runRef.value);
}
function selectActivitySession(ref?: string): void {
  if (fullChat.value) {
    const returnFromSingle =
      !ref && !!selectedChatSessionRef.value && participants.value.length === 1;
    const source =
      returnFromSingle && typeof document !== "undefined"
        ? document.activeElement
        : null;
    void router
      .replace({
        query: { ...route.query, nodeRef: undefined, sessionRef: ref },
      })
      .then(async (failure) => {
        if (failure || !returnFromSingle) return;
        await nextTick();
        if (
          source &&
          !source.isConnected &&
          document.activeElement === document.body &&
          !selectedChatSessionRef.value
        )
          chatComposer.value?.focus();
      });
  } else {
    activitySelection.value = ref;
    activityNodeRef.value = undefined;
    modalGraphSession.value = undefined;
  }
}
function showContinuationSessions(): void {
  chatRecipients.value = [];
  selectActivitySession();
}
function openFullChat(): void {
  const sessionRef = selectedChatSessionRef.value;
  const nodeRef = activityNodeRef.value;
  void router
    .replace({
      query: {
        chat: "1",
        ...(sessionRef ? { sessionRef } : nodeRef ? { nodeRef } : {}),
      },
    })
    .then(() => {
      activityOpen.value = false;
    });
}
async function downloadArtifact(artifact: Artifact): Promise<void> {
  if (!artifact.nextActions.includes("DOWNLOAD")) return;
  downloadBusyRef.value = artifact.ref;
  problem.value = undefined;
  try {
    const body = await platform.downloadArtifactContent(
      artifact.ref,
      "DOWNLOAD",
    );
    downloadBlob(body, artifact.fileName);
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    downloadBusyRef.value = "";
  }
}
// Каталог может вернуть право на уже открытый запуск без смены маршрута.
// Возобновляем подписку только после точного чтения графа и истории.
watch([runRef, runDenied], ([ref, denied], [previousRef]) => {
  if (ref !== previousRef) return;
  if (denied) {
    if (openedStreamRef.value) realtime.closeRun(openedStreamRef.value);
    openedStreamRef.value = undefined;
  } else if (
    hasAuthoritativeSnapshot.value &&
    platform.bootstrap?.organizationRef
  ) {
    openCurrentStream();
  }
});
function openCurrentStream(): void {
  if (runDenied.value) return;
  const ref = run.value?.rootRunRef ?? runRef.value;
  if (openedStreamRef.value === ref) return;
  if (openedStreamRef.value) realtime.closeRun(openedStreamRef.value);
  realtime.openRun(ref);
  openedStreamRef.value = ref;
}
watch(
  [
    runRef,
    () => platform.bootstrap?.organizationRef,
    hasAuthoritativeSnapshot,
    () => platform.runLoading[runRef.value],
  ],
  (
    [ref, organizationRef, hasSnapshot, loading],
    [previousRef, previousOrganizationRef, hadSnapshot, wasLoading],
  ) => {
    if (
      ref !== previousRef ||
      !organizationRef ||
      hasSnapshot ||
      (!hadSnapshot &&
        !wasLoading &&
        organizationRef === previousOrganizationRef) ||
      loading ||
      platform.runProblems[runRef.value]
    )
      return;
    // Отсутствие RUN в общем rejoin не доказывает отказ exact route.
    // Старый граф не заменяет новое авторитетное чтение и его проверку доступа.
    refreshScheduler.cancel();
    lastRefreshKey = undefined;
    const streamRef = openedStreamRef.value;
    const stream = streamRef ? realtime.state[streamRef] : undefined;
    const retryingRef =
      stream?.state === "recovering" && stream.problemCode === "RUN_UNAVAILABLE"
        ? streamRef
        : undefined;
    // У временного отказа уже есть ограниченный повтор подписки в realtime.
    // Переподписка из маршрута сбросила бы задержку и создала цикл чтений.
    if (streamRef && !retryingRef) {
      realtime.closeRun(streamRef);
      openedStreamRef.value = undefined;
    }
    const generation = mutationGeneration;
    const ownerScope = ownerRequestSignal();
    void load(ref).then(() => {
      if (ownerScope.aborted || !mutationCurrent(generation, ref)) return;
      if (retryingRef && openedStreamRef.value === retryingRef) return;
      if (hasAuthoritativeSnapshot.value) openCurrentStream();
    });
  },
);
watch(
  () => {
    const current = sessionGraph.value;
    if (
      supportReadOnly ||
      fullChat.value ||
      !hasAuthoritativeSnapshot.value ||
      !current ||
      run.value?.ref !== current.runRef
    )
      return;
    return executionFileHistoryKey(
      current,
      progressArtifacts.value,
      run.value.projectRef,
    );
  },
  (key, _, onCleanup) => {
    const current = sessionGraph.value;
    if (
      !key ||
      !current ||
      platform.runTranscriptSequence(current.runRef) >= current.sequence
    )
      return;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    void platform.loadRunTranscript(current.runRef, controller.signal);
  },
);
watch(refreshKey, (next) => {
  if (!next || next === lastRefreshKey) return;
  lastRefreshKey = next;
  void refreshScheduler.request(runRef.value);
});
watch(
  () => {
    const refs = [...artifactRefs.value];
    // Подтверждение относится к прочитанному объекту. Событие может заменить
    // один из них с той же версией, пока другой файл ещё загружается.
    const missing = new Set(
      supportReadOnly
        ? []
        : refs.filter((ref) => {
            const file = platform.artifacts[ref];
            return !file || !hydratedArtifacts.has(file);
          }),
    );
    return { scope: [run.value?.ref, ...refs].join(","), missing };
  },
  async (next, previous) => {
    if (!run.value || !graph.value) return;
    if (next.scope === previous.scope) {
      if (![...next.missing].some((ref) => !previous.missing.has(ref))) return;
      // Не прерываем остальные чтения. После них проверяем только ссылки,
      // для которых ещё нет подтверждения. Отказы сами не повторяем.
      const pending = artifactHydrationPromise;
      if (pending !== undefined) {
        const generation = mutationGeneration;
        const ref = runRef.value;
        try {
          await pending;
        } catch {
          return;
        }
        if (
          !mutationCurrent(generation, ref) ||
          artifactHydrationPromise !== undefined
        )
          return;
      }
    }
    void hydrateSnapshotArtifacts(run.value, graph.value, true).catch(() => {
      // Ошибка показана локально; следующая авторитетная ревизия может повторить чтение.
    });
  },
);
watch(
  () => openGateList.value.length,
  (count) => {
    if (count === 0) gateDialogOpen.value = false;
  },
);
watch(runRef, async (next, previous) => {
  artifactController?.abort();
  artifactProblem.value = undefined;
  mutationGeneration++;
  busy.value = false;
  problem.value = undefined;
  refreshScheduler.cancel();
  if (openedStreamRef.value) realtime.closeRun(openedStreamRef.value);
  else realtime.closeRun(previous);
  openedStreamRef.value = undefined;
  lastRefreshKey = undefined;
  activityOpen.value = false;
  activityNodeRef.value = undefined;
  activitySelection.value = undefined;
  modalGraphSession.value = undefined;
  selectedRef.value = undefined;
  addressedNodeRef.value = undefined;
  gateDialogOpen.value = false;
  turnAttachmentState.value = emptyTurnAttachments;
  gateAttachmentStates.value = {};
  comments.value = {};
  reviewValidation.value = {};
  const generation = mutationGeneration;
  await load(next);
  if (mutationCurrent(generation, next)) openCurrentStream();
});
watch(
  [sessionGraph, requestedNodeRef, fullChat],
  ([snapshot, nodeRef, isFullChat]) => {
    selectedRef.value = resolveRunSessionSelection(
      snapshot?.nodes ?? [],
      sessionOwnership.value,
      selectedRef.value,
      nodeRef,
    );
    if (!nodeRef) {
      addressedNodeRef.value = undefined;
      return;
    }
    if (snapshot && !isFullChat && addressedNodeRef.value !== nodeRef) {
      addressedNodeRef.value = nodeRef;
      openActivity(nodeRef);
    }
  },
  { immediate: true },
);
watch(
  [sessionGraph, graphChatNodeRef, runRef, fullChat, graphTargetRetry],
  async ([snapshot, nodeRef, anchorRef, isFullChat], _, onCleanup) => {
    graphTargetProblem.value = undefined;
    graphTargetLoading.value = false;
    const anchor = run.value;
    if (!anchor || !snapshot || !nodeRef) return;
    const controller = new AbortController();
    const signal = AbortSignal.any([controller.signal, ownerRequestSignal()]);
    onCleanup(() => controller.abort());
    graphTargetLoading.value = true;
    try {
      const sessionNodeRef = sessionOwnership.value.get(nodeRef);
      const node = snapshot.nodes.find((entry) => entry.ref === sessionNodeRef);
      if (!node) throw new Error("Run chat graph recipient is unavailable");
      if (!platform.runs[node.runRef]) {
        await platform.loadGraphRunMetadata(node.runRef, anchorRef, signal);
      }
      if (
        signal.aborted ||
        runRef.value !== anchorRef ||
        graphChatNodeRef.value !== nodeRef
      )
        return;
      const target = platform.runs[node.runRef];
      if (
        target?.rootRunRef !== anchor.rootRunRef ||
        target.projectRef !== anchor.projectRef
      )
        throw new Error("Run chat graph recipient is unavailable");
      if (isFullChat) {
        await router.replace({
          query: { chat: "1", sessionRef: target.sessionRef },
        });
      } else {
        modalGraphSession.value = { nodeRef, sessionRef: target.sessionRef };
      }
    } catch (error) {
      if (!signal.aborted) graphTargetProblem.value = asProblem(error);
    } finally {
      if (!signal.aborted) graphTargetLoading.value = false;
    }
  },
  { immediate: true },
);

onMounted(async () => {
  gateOwner.addEventListener("abort", gateRestrictions.clear, { once: true });
  const initialRef = runRef.value;
  const generation = mutationGeneration;
  await load(initialRef);
  if (mutationCurrent(generation, initialRef)) openCurrentStream();
});
onBeforeUnmount(() => {
  gateOwner.removeEventListener("abort", gateRestrictions.clear);
  gateRestrictions.clear();
  cancelAttachmentCheck();
  artifactController?.abort();
  mutationGeneration++;
  refreshScheduler.dispose();
  if (openedStreamRef.value) realtime.closeRun(openedStreamRef.value);
});
</script>
<template>
  <GateDraftRecovery
    v-if="gateRecovery.blocked.value"
    :recovery="gateRecovery"
  />
  <PageFrame
    v-else
    class="run-page"
    :class="{
      'run-page--chat': fullChat,
      'run-page--single':
        fullChat &&
        chatTarget &&
        chatState &&
        participants.length <= 1 &&
        !selectedChatSessionRef,
    }"
    :title="runDisplayTitle"
    :subtitle="fullChat ? undefined : runSubtitle"
  >
    <template v-if="fullChat && chatTarget" #avatar>
      <ChatAvatar
        :name="chatTarget.displayName"
        :title="chatTarget.displayName"
        :kind="
          chatTarget.type === 'WORKFLOW'
            ? 'workflow'
            : chatTarget.type === 'SYSTEM_ASSISTANT'
              ? 'kodex'
              : 'agent'
        "
        :entity-ref="chatTarget.ref"
        :image-url="
          chatTarget.type === 'WORKFLOW'
            ? resourceIconPath(
                platform.workflows[chatTarget.ref]?.iconContentPath,
              )
            : recipientAvatar(chatTarget.ref)
        "
      />
    </template>
    <template #actions>
      <template v-if="fullChat && run">
        <ChatShareButton
          v-if="
            !supportReadOnly &&
            run.source === 'CONTROL_CENTER' &&
            run.projectRef &&
            run.target.type === 'AGENT' &&
            run.ref === run.rootRunRef &&
            run.initiator?.ref === platform.bootstrap?.currentUser.ref &&
            run.sessionRef
          "
          :key="run.sessionRef"
          :session-ref="run.sessionRef"
        />
        <button
          v-if="run.projectRef"
          ref="filesTrigger"
          type="button"
          class="icon-button"
          :title="$t('runs.chatFiles')"
          :aria-label="$t('runs.chatFiles')"
          :aria-expanded="filesOpen"
          @click="filesOpen = !filesOpen"
          @keydown.esc="closeFiles"
        >
          <Files :size="18" aria-hidden="true" />
        </button>
        <StatusBadge
          v-if="chatState"
          :state="chatState"
          :label="
            chatQueueMessage
              ? $t('states.QUEUED')
              : actionRun?.ref === run.ref
                ? reconcileLabel
                : undefined
          "
          :tone="
            chatQueueMessage
              ? 'warning'
              : chatState === 'RUNNING'
                ? 'accent'
                : undefined
          "
          :title="
            chatQueueMessage ??
            (actionRun?.ref === run.ref ? reconcileLabel : undefined) ??
            $t(`states.${chatState}`)
          "
        />
        <RunChatSessions
          v-if="!unresolvedGraphTarget && !unresolvedSession"
          :sessions="participants"
          :selection="selectedChatSessionRef"
          @select="selectActivitySession"
        />
      </template>
      <div v-else-if="run" class="run-statuses">
        <span>
          <small>{{ $t("common.status") }}</small>
          <StatusBadge
            v-if="lifecycleState"
            :state="lifecycleState"
            :label="queueMessage ? $t('states.QUEUED') : reconcileLabel"
            :tone="queueMessage ? 'warning' : undefined"
          />
        </span>
        <span v-if="resultOutcomeState">
          <small>{{ $t("common.result") }}</small>
          <StatusBadge
            :state="resultOutcomeState"
            :label="
              unknownAction ? $t('workflowResults.unknownAction') : undefined
            "
          />
        </span>
      </div>
      <RouterLink
        v-if="
          !fullChat &&
          !supportReadOnly &&
          hasAuthoritativeSnapshot &&
          run?.projectRef &&
          run.ref === run.rootRunRef &&
          platform.projects[run.projectRef]?.nextActions.includes(
            'CREATE_SCHEDULE',
          )
        "
        class="button"
        :to="{
          name: 'automations',
          params: { projectRef: run.projectRef },
          query: { source: 'events', runRef: run.ref },
        }"
        >{{ $t("eventRules.runHistory") }}</RouterLink
      >
      <RouterLink
        v-if="fullChat && chatHeader?.execution"
        class="icon-button"
        :aria-label="$t('runs.openGraph')"
        :title="$t('runs.openGraph')"
        :to="
          runPath(
            chatHeader.execution.run.ref,
            chatHeader.execution.run.projectRef,
          )
        "
      >
        <Workflow :size="18" aria-hidden="true" />
      </RouterLink>
      <RouterLink
        v-if="
          fullChat &&
          !supportReadOnly &&
          !writerBlocked &&
          continuationNotice?.action === 'START_NEW' &&
          startAgain
        "
        class="icon-button"
        :aria-label="$t(startAgain.label)"
        :title="$t(startAgain.label)"
        :to="startAgain.path"
      >
        <Plus :size="18" aria-hidden="true" />
      </RouterLink>
      <span
        v-if="!supportReadOnly && run && !fullChat"
        class="run-connection"
        role="status"
        >{{ $t(streamStatusKey) }}</span
      >
      <button
        v-if="!supportReadOnly && actionRun?.nextActions.includes('CANCEL')"
        :class="
          fullChat ? 'icon-button run-chat-cancel' : 'button button--danger'
        "
        :aria-label="$t('runs.cancel')"
        :title="$t('runs.cancel')"
        type="button"
        :disabled="busy"
        @click="command('CANCEL')"
      >
        <Square v-if="fullChat" :size="16" aria-hidden="true" />
        <template v-else>{{ $t("runs.cancel") }}</template></button
      ><button
        v-if="
          !supportReadOnly &&
          actionRun?.state === 'FAILED' &&
          actionRun.target.type !== 'SYSTEM_ASSISTANT' &&
          failedDiagnosticNodes.length > 0
        "
        :class="fullChat ? 'icon-button' : 'button'"
        :aria-label="$t('runs.delegateDiagnostics')"
        :title="$t('runs.delegateDiagnostics')"
        type="button"
        :disabled="busy"
        @click="delegateDiagnostics"
      >
        <Bot :size="16" aria-hidden="true" />
        <template v-if="!fullChat">{{
          $t("runs.delegateDiagnostics")
        }}</template></button
      ><button
        v-if="
          !supportReadOnly &&
          actionRun?.nextActions.includes('RETRY') &&
          !retryBlocked
        "
        :class="fullChat ? 'icon-button' : 'button button--primary'"
        :aria-label="retryLabel"
        :title="retryExplanation || retryLabel"
        :aria-describedby="retryExplanation ? 'run-retry-scope' : undefined"
        type="button"
        :disabled="busy"
        @click="command('RETRY')"
      >
        <RotateCw v-if="fullChat" :size="16" aria-hidden="true" />
        <template v-else>{{ retryLabel }}</template>
      </button></template
    ><AsyncState
      :loading="
        platform.runLoading[runRef] &&
        !hasAuthoritativeSnapshot &&
        !rejoiningChat
      "
      :problem="fatalLoadProblem"
      @retry="load"
    >
      <p v-if="retryExplanation" id="run-retry-scope" class="run-retry-scope">
        {{ retryExplanation }}
      </p>
      <p
        v-if="run && unknownAction && (!fullChat || actionRun?.ref === run.ref)"
        role="status"
        class="offline-banner run-unknown-action"
      >
        <strong v-if="fullChat"
          >{{ $t("workflowResults.unknownAction") }}.</strong
        >
        {{ $t("workflowResults.checkAction") }}
      </p>
      <RunProgress
        v-if="
          !fullChat &&
          !supportReadOnly &&
          hasAuthoritativeSnapshot &&
          run?.projectRef &&
          sessionGraph &&
          run.ref === run.rootRunRef &&
          (sessionGraph.nodes.length || progressGates.length)
        "
        :key="run.ref"
        :run="run"
        :graph="sessionGraph"
        :gates="progressGates"
        :gate-label="gateDisplayTitle"
        v-model:return-gate="progressReturnGate"
        v-model:expanded="progressExpanded"
        :artifacts="progressArtifacts"
        :events="platform.events[sessionGraph.runRef] ?? {}"
        @activity="openNodeDetails"
      />
      <div v-if="run && sessionGraph" class="run-page-body">
        <div class="run-notices" aria-live="polite">
          <div
            v-if="deliveryNotices.length"
            class="offline-banner delivery-notices"
            role="status"
          >
            <div
              v-for="incident in deliveryNotices"
              :key="incident.ref"
              class="incident-row"
            >
              <strong>{{ serverMessage(incident.safeSummary) }}</strong>
              <span>{{ serverMessage(incident.safeNextStep) }}</span>
            </div>
            <span v-if="resultOutcomeState === 'OUTCOME_SUCCEEDED'">{{
              $t("runs.coreUnaffected")
            }}</span>
          </div>
          <div
            v-if="
              fullChat &&
              streamState?.state === 'offline' &&
              !streamState.problemCode
            "
            class="offline-banner"
            role="status"
          >
            {{ $t(streamStatusKey) }}
          </div>
          <div
            v-if="streamState?.problemCode"
            class="offline-banner"
            role="status"
          >
            {{
              problemMessage(
                streamState.problemCode,
                "errors.STREAM_UNAVAILABLE",
              )
            }}
          </div>
          <p
            v-if="
              run.state === 'FAILED' &&
              run.safeErrorCode &&
              !imageFailureNotice &&
              (!fullChat || chatHeader?.execution?.run.ref === run.ref)
            "
            class="offline-banner"
            role="status"
          >
            {{ safeRuntimeText(runListSummary(run)) || $t("errors.runFailed") }}
            <code v-if="chatDebug">{{ run.safeErrorCode }}</code>
          </p>
          <ProblemNotice
            v-if="refreshProblem"
            :problem="refreshProblem"
            compact
          />
          <ProblemNotice v-if="problem" :problem="problem" compact />
          <p
            v-if="!supportReadOnly && !fullChat && retryStorageUnavailable"
            class="offline-banner"
            role="status"
          >
            {{ $t("runs.retryStorageUnavailable") }}
            <RouterLink v-if="retryAlternative" :to="retryAlternative.path">
              {{ $t("runs.openSeparateChat") }}
            </RouterLink>
          </p>
          <p
            v-else-if="!fullChat && graphStorageBlocker"
            class="offline-banner"
            role="alert"
          >
            {{ $t("common.sessionStorageUnavailable") }}
          </p>
        </div>
        <div v-if="!fullChat" class="run-workspace">
          <nav
            class="run-workspace-toolbar"
            role="toolbar"
            :aria-label="$t('runs.workspaceTools')"
          >
            <button
              class="icon-button run-workspace-assistant"
              type="button"
              :aria-label="$t('assistant.open')"
              :title="$t('assistant.open')"
              aria-controls="assistant-workspace"
              @click="openAssistantWorkspace"
            >
              <Sparkles :size="18" aria-hidden="true" />
            </button>
            <button
              class="icon-button run-workspace-statistics"
              type="button"
              :aria-label="$t('runs.tokenStatistics')"
              :title="$t('runs.tokenStatistics')"
              aria-haspopup="dialog"
              :aria-expanded="statisticsOpen"
              @click="statisticsOpen = true"
            >
              <ChartColumn :size="18" aria-hidden="true" />
            </button>
            <button
              v-if="openGateList.length"
              class="icon-button run-toolbar-action--attention"
              type="button"
              :aria-label="$t('decisions.title')"
              :title="$t('decisions.title')"
              @click="gateDialogOpen = true"
            >
              <ListChecks :size="18" aria-hidden="true" />
              <span class="run-toolbar-count">{{ openGateList.length }}</span>
            </button>
          </nav>

          <aside class="run-canvas-summary">
            <strong>{{ $t("runs.tokenStatistics") }}</strong>
            <RunTokenUsage :usage="run.usage" compact />
          </aside>

          <section id="run-graph-panel" class="graph-panel">
            <div class="graph-panel__canvas">
              <RunGraphCanvas
                :root-ref="sessionGraph.runRef"
                :nodes="sessionGraph.nodes"
                :edges="sessionGraph.edges"
                :selected-ref="selectedNode?.ref"
                :future-node-refs="futureNodeRefs"
                :active-node-refs="activeNodeRefs"
                :execution-labels="nodeExecutionLabels"
                @select="select"
                @details="openNodeDetails"
                @activity="openActivity()"
              />
            </div>
          </section>
        </div>
        <ModalDialog
          v-if="statisticsOpen && !fullChat"
          :title="$t('runs.tokenStatistics')"
          size="sm"
          @close="statisticsOpen = false"
        >
          <RunTokenUsage :usage="run.usage" compact />
        </ModalDialog>
        <ModalDialog
          v-if="gateDialogOpen && openGateList.length"
          :title="$t('decisions.title')"
          size="lg"
          :busy="busy"
          @close="gateDialogOpen = false"
        >
          <div class="gate-dialog">
            <p v-if="gateRecovery.state.value === 'restored'" role="status">
              {{ $t("decisions.draftRestored") }}
            </p>
            <article
              v-for="gate in openGateList"
              :key="gate.ref"
              :data-gate-ref="gate.ref"
            >
              <div class="gate-question">
                <p class="eyebrow">{{ $t("decisions.question") }}</p>
                <h2>{{ gateDisplayTitle(gate) }}</h2>
                <dl>
                  <div v-if="gate.scopeKind === 'ORGANIZATION'">
                    <dt>{{ $t("decisions.scope") }}</dt>
                    <dd>{{ $t("decisions.organizationScope") }}</dd>
                  </div>
                  <div>
                    <dt>{{ $t("decisions.requestedBy") }}</dt>
                    <dd>{{ gate.requestedBy.displayName }}</dd>
                  </div>
                  <div>
                    <dt>{{ $t("decisions.process") }}</dt>
                    <dd>
                      <button
                        class="button button--ghost"
                        type="button"
                        @click="inspectGateNode(gate)"
                      >
                        {{ gateNodeName(gate) }}
                      </button>
                    </dd>
                  </div>
                </dl>
                <h3>{{ $t("decisions.fullQuestion") }}</h3>
                <p v-if="gate.integrationIntent">
                  {{ gateDisplayQuestion(gate) }}
                </p>
                <ChatTextReview
                  v-else-if="gate.textReview"
                  :key="
                    [gate.ref, gate.version, gate.textReview.sha256].join(':')
                  "
                  :gate="gate"
                  @verified="markReview(gate, $event)"
                />
                <DecisionStageResult
                  v-else-if="hasStageResult(gate)"
                  :key="[gate.ref, gate.version].join(':')"
                  :gate="gate"
                  :read="platform.readRunWorkspace"
                />
                <WorkflowRecoveryNotice
                  v-else-if="workflowRecoveryQuestion(gate)"
                  :gate="gate"
                />
                <SafeMarkdown v-else :content="gate.contextSummary" />
                <KubernetesChildGatePanel :gate="gate" />
                <IntegrationIntentPreview
                  v-if="gate.integrationIntent"
                  :intent="gate.integrationIntent"
                />
                <IntegrationApprovalConsentFields
                  v-if="
                    !supportReadOnly &&
                    gate.integrationIntent &&
                    gate.nextActions.includes('RESOLVE_GATE')
                  "
                  :key="`${gate.ref}:${gate.version}`"
                  v-model="integrationConsents[gate.ref]"
                  :intent="gate.integrationIntent"
                  :disabled="busy"
                />
                <h3>{{ $t("decisions.consequences") }}</h3>
                <SafeMarkdown :content="gate.consequencesSummary" />
              </div>
              <WorkflowReworkPreviewPanel :gate="gate" />
              <RepositoryBundleManifest
                v-if="requiresBundleManifest(gate)"
                :key="`${gate.ref}:${gate.version}`"
                :gate-ref="gate.ref"
                :gate-version="gate.version"
                @verified="setBundleVerified(gate, $event)"
              />
              <div
                v-if="
                  !supportReadOnly &&
                  reviewReady(gate) &&
                  gate.nextActions.includes('RESOLVE_GATE')
                "
                class="gate-response"
              >
                <label class="field"
                  ><span>{{ $t("decisions.comment") }}</span
                  ><VoiceTextarea
                    :ref="
                      (component) => setGateCommentInput(gate.ref, component)
                    "
                    v-model="comments[gate.ref]"
                    :aria-describedby="
                      reviewValidation[gate.ref]
                        ? gateDialogId + '-error-' + gate.ref
                        : undefined
                    "
                    :disabled="busy"
                    :aria-invalid="Boolean(reviewValidation[gate.ref])"
                    @update:model-value="clearReviewValidation(gate.ref)"
                  />
                </label>
                <p
                  v-if="reviewValidation[gate.ref]"
                  :id="gateDialogId + '-error-' + gate.ref"
                  role="alert"
                  class="field-error"
                >
                  {{ reviewValidationMessage(gate.ref) }}
                </p>
                <AttachmentComposer
                  v-if="canAttachGateFiles(gate, platform.projects)"
                  :ref="
                    (component) =>
                      setGateAttachmentComposer(gate.ref, component)
                  "
                  compact
                  purpose="OWNER_GATE_MESSAGE"
                  :project-ref="run?.projectRef"
                  :disabled="busy"
                  @change="gateAttachmentStates[gate.ref] = $event"
                />
                <div class="gate-actions">
                  <button
                    v-if="
                      gate.nextActions.includes('RESOLVE_GATE') &&
                      gate.allowedDecisions.includes('APPROVE')
                    "
                    class="button button--primary"
                    type="button"
                    :disabled="
                      busy ||
                      !gateAttachmentsReady(gate.ref) ||
                      !bundleManifestReady(gate) ||
                      !canApproveIntegrationPreview(gate.integrationIntent) ||
                      !validIntegrationConsent(
                        gate.integrationIntent,
                        integrationConsents[gate.ref],
                      )
                    "
                    @click="decide(gate, 'APPROVE')"
                  >
                    {{ $t("common.approve") }}</button
                  ><button
                    v-if="
                      gate.nextActions.includes('RESOLVE_GATE') &&
                      gate.allowedDecisions.includes('REQUEST_CHANGES')
                    "
                    class="button"
                    type="button"
                    :disabled="busy || !gateAttachmentsReady(gate.ref)"
                    @click="decide(gate, 'REQUEST_CHANGES')"
                  >
                    {{ $t("common.requestChanges") }}</button
                  ><button
                    v-if="
                      gate.nextActions.includes('RESOLVE_GATE') &&
                      gate.allowedDecisions.includes('REJECT')
                    "
                    class="button button--danger"
                    type="button"
                    :disabled="busy || !gateAttachmentsReady(gate.ref)"
                    @click="decide(gate, 'REJECT')"
                  >
                    {{ $t("common.reject") }}
                  </button>
                  <template v-if="gate.allowedDecisions.includes('CANCEL')">
                    <button
                      class="button button--danger"
                      type="button"
                      :aria-describedby="gateDialogId + '-cancel-' + gate.ref"
                      :disabled="busy || !gateAttachmentsReady(gate.ref)"
                      @click="decide(gate, 'CANCEL')"
                    >
                      {{ $t("decisions.cancelGate") }}
                    </button>
                    <p
                      :id="gateDialogId + '-cancel-' + gate.ref"
                      class="gate-cancel-summary"
                    >
                      {{ cancelGateSummary(gate) }}
                    </p>
                  </template>
                </div>
              </div>
            </article>
          </div>
        </ModalDialog>
        <component
          :is="fullChat ? 'section' : ModalDialog"
          v-if="activityVisible"
          v-bind="
            fullChat
              ? { class: 'run-page-chat', 'aria-label': $t('runs.activityAll') }
              : {
                  class: 'run-chat-modal',
                  size: 'xl',
                  title: activityNodeRef
                    ? $t('runs.activityForNode', {
                        name: activityNode?.displayName ?? '',
                      })
                    : $t('runs.activityAll'),
                }
          "
          @close="activityOpen = false"
        >
          <RunActivityDrawer
            :key="runRef"
            :open="true"
            :run="mainChatExecution?.run ?? run"
            :files-open="filesOpen"
            @close-files="closeFiles"
            @retry-files="refreshLogicalChat()"
            :activity-runs="activityRuns"
            :launch-notice="launchNotice"
            :nodes="activityNodes"
            :events="activityEvents"
            :other-executions="otherChatExecutions"
            :earlier-root="earlierRoot"
            :history-busy="logicalChatLoading"
            :history-failed="Boolean(logicalChatProblem)"
            @load-earlier="loadEarlier"
            :work-sessions="logicalChat?.work.sessions"
            :label-session="recipientLabel"
            :external-session-filter="fullChat"
            :work-messages="workMessages.items.value"
            :command-busy="workMessages.busy.value"
            @cancel-message="workMessages.cancel($event)"
            @edit-message="editCancelledMessage"
            @clarify-message="clarifyMessage"
            :debug="chatDebug"
            :reading-position="readingPosition"
            @reading-position="saveChatPosition"
            :artifacts="artifactList"
            :initiator-summary="
              mainChatExecution && mainChatExecution.run.ref !== run.rootRunRef
                ? mainChatExecution.initiatorSummary
                : chatInputSummary(
                    mainChatExecution?.run ?? run,
                    safeRuntimeText,
                  )
            "
            :selection="selectedChatSessionRef"
            :hide-history="
              !logicalChat ||
              restoringHistory ||
              unresolvedGraphTarget ||
              unresolvedSession
            "
            @download="downloadArtifact"
            @select-session="selectActivitySession"
          >
            <template #composer>
              <CoordinatorRetry
                v-if="coordinatorRetry"
                :key="coordinatorRetry.ref"
                :run="run"
                :node="coordinatorRetry"
                :busy="busy"
                @pending="busy = $event"
                @queued="coordinatorQueued"
              />
              <div v-if="chatReviewRoute" class="run-chat-actions">
                <RouterLink
                  class="button button--primary"
                  :to="chatReviewRoute"
                >
                  {{ $t("runs.openTextReview") }}
                </RouterLink>
              </div>
              <SessionArchiveStatus
                v-if="
                  !supportReadOnly &&
                  chatDebug &&
                  logicalChat &&
                  !logicalChatProblem &&
                  !refreshProblem &&
                  !targetReadProblem &&
                  !unresolvedSession &&
                  !unresolvedGraphTarget &&
                  targetedChatSession &&
                  platform.bootstrap?.organizationRef
                "
                :key="targetedChatScope"
                :chat="logicalChat"
                :session-ref="targetedChatSession.sessionRef"
                :organization="platform.bootstrap.organizationRef"
              />
              <ProblemNotice
                v-if="
                  logicalChatProblem ||
                  targetReadProblem ||
                  graphTargetProblem ||
                  defaultRecipientProblem
                "
                :problem="
                  logicalChatProblem ??
                  targetReadProblem ??
                  graphTargetProblem ??
                  defaultRecipientProblem
                "
                @retry="retryActivityRead"
              />
              <p
                v-if="
                  logicalChatLoading ||
                  (restoringHistory && !logicalChatProblem) ||
                  graphTargetLoading ||
                  targetReadLoading ||
                  (resolvingDefaultRecipients && !defaultRecipientProblem)
                "
                role="status"
              >
                {{ $t("common.loading") }}
              </p>
              <ProblemNotice
                v-if="workMessages.problem.value"
                :problem="workMessages.problem.value"
                @retry="workMessages.refresh"
              />
              <p
                v-if="!supportReadOnly && broadcastSessionLimitExceeded"
                class="run-chat-delivery-notice"
                role="status"
              >
                {{
                  $t("runs.delivery.broadcastSessionLimit", {
                    limit: broadcastSessionLimit,
                    mention: "@",
                  })
                }}
              </p>
              <div
                v-else-if="!supportReadOnly && continuationNotice"
                class="run-chat-actions run-chat-actions--notice"
                :class="{ 'run-chat-actions--history': historyOnly }"
              >
                <span :id="blockedDescription" role="status">{{
                  blockedReason || $t(continuationNotice.message)
                }}</span>
                <button
                  v-if="draftDestination"
                  type="button"
                  class="button button--ghost"
                  @click="startNewChat()"
                >
                  {{ $t("runs.newAgentChat") }}
                </button>
                <ModalDialog
                  v-if="draftDialog && draftDestination"
                  :title="$t('runs.newAgentChat')"
                  size="sm"
                  @close="draftDialog = false"
                >
                  <p>{{ $t("runs.draftWarning") }}</p>
                  <p v-if="copyResult" role="status">{{ $t(copyResult) }}</p>
                  <template #actions>
                    <button
                      class="button"
                      type="button"
                      @click="draftDialog = false"
                    >
                      {{ $t("common.cancel") }}
                    </button>
                    <button
                      class="button"
                      type="button"
                      @click="copyBlockedDraft"
                    >
                      {{ $t("runs.copyDraft") }}
                    </button>
                    <button
                      class="button button--primary"
                      type="button"
                      @click="startNewChat(true)"
                    >
                      {{ $t("runs.transferDraft") }}
                    </button>
                  </template>
                </ModalDialog>
                <RouterLink
                  v-if="
                    fullChat &&
                    retryAlternative &&
                    continuationNotice.message === 'runs.chatStorageNotReady'
                  "
                  class="button button--ghost"
                  :to="retryAlternative.path"
                >
                  {{ $t("runs.openSeparateChat") }}
                </RouterLink>
                <RouterLink
                  v-if="
                    continuationNotice.action === 'ENVIRONMENT' &&
                    staleEnvironmentLink
                  "
                  class="button button--ghost"
                  :to="staleEnvironmentLink"
                >
                  {{ $t("runtime.viewEnvironment") }}
                </RouterLink>
                <RouterLink
                  v-else-if="
                    !writerBlocked &&
                    continuationNotice.action === 'START_NEW' &&
                    startAgain &&
                    (!fullChat || runRetryStorageUnavailable(activityTarget))
                  "
                  class="button button--ghost"
                  :to="startAgain.path"
                >
                  {{ $t(startAgain.label) }}
                </RouterLink>
                <button
                  v-else-if="continuationNotice.action === 'SESSIONS'"
                  class="button button--ghost"
                  type="button"
                  @click="showContinuationSessions"
                >
                  {{ $t("runs.allSessions") }}
                </button>
                <button
                  v-else-if="
                    continuationNotice.action !== 'START_NEW' || !startAgain
                  "
                  class="button button--ghost"
                  type="button"
                  @click="refreshContinuationTarget"
                >
                  {{ $t("common.refresh") }}
                </button>
                <ChatDebugButton
                  v-if="historyOnly && canDebug"
                  v-model="debugMode"
                />
              </div>
              <form
                v-if="
                  !historyOnly &&
                  (!awaitingInitialAccess || checkingRecipientSelection)
                "
                class="run-continuation"
                @submit.prevent="submitChat()"
              >
                <ChatComposer
                  ref="chatComposer"
                  v-model="turn"
                  name="run-continuation"
                  :send-block-reason="blockedReason"
                  :description-id="
                    blockedReason ? blockedDescription : undefined
                  "
                  :suggestion-list-id="
                    mentionCandidates.length ? mentionMenuId : undefined
                  "
                  @caret="mentionCaret = $event"
                  @keydown="mentionKey"
                  :label="$t('runs.continueTask')"
                  :placeholder="
                    canChooseRecipients
                      ? $t('runs.chatPrompt', { mention: '@' })
                      : $t('runs.chatDirectPrompt')
                  "
                  :maxlength="8000"
                  send-type="submit"
                  :send-label="
                    $t(
                      canDeliverWorkMessage &&
                        turnAttachmentState.count > 0 &&
                        attachmentNeedsCheck('STEER')
                        ? 'runs.delivery.checkFiles'
                        : 'common.send',
                    )
                  "
                  :send-disabled="
                    checkingRecipientSelection ||
                    broadcastSessionLimitExceeded ||
                    resolvingDefaultRecipients ||
                    workspaceSendBlocked ||
                    (canDeliverWorkMessage
                      ? !nativeInputReady || !attachmentModeAvailable('STEER')
                      : !turn.trim() ||
                        !canContinueDirectly ||
                        choiceStale ||
                        !turnAttachmentState.ready)
                  "
                  :disabled="
                    busy ||
                    workMessages.busy.value ||
                    checkingAttachments ||
                    logicalChatLoading ||
                    unresolvedGraphTarget ||
                    unresolvedSession ||
                    deliveryAccessRevoked
                  "
                >
                  <template #context>
                    <RunModelSelector
                      v-if="canContinueDirectly && !canDeliverWorkMessage"
                      v-model="modelChoice"
                      :choices="modelChoices"
                      :disabled="busy"
                      continuation
                    />
                    <RunModelHistory
                      v-if="
                        canDebug &&
                        canContinueDirectly &&
                        !canDeliverWorkMessage &&
                        activityTarget &&
                        !supportReadOnly &&
                        !deliveryAccessRevoked
                      "
                      :key="targetedChatScope"
                      :run="activityTarget"
                    />
                    <ChatChoiceDropdown
                      v-if="canChooseRecipients"
                      :key="logicalChatKey"
                      :label="$t('runs.delivery.chooseRecipient')"
                      :summary="recipientSummary"
                      :options="recipientOptions"
                      :model-value="
                        addressedRecipients.map((session) => session.sessionRef)
                      "
                      :disabled="
                        busy ||
                        workMessages.busy.value ||
                        checkingAttachments ||
                        logicalChatLoading
                      "
                      required
                      @open="mentionDismissed = true"
                      @update:model-value="setRecipients"
                    >
                      <template #icon
                        ><UsersRound :size="16" aria-hidden="true"
                      /></template>
                      <template #hint>
                        <small v-if="hasRepeatedChatRecipients(participants)">{{
                          $t("runs.delivery.perEmployeeSession")
                        }}</small>
                      </template>
                      <template #option="{ option }">
                        <ChatAvatar
                          kind="agent"
                          :entity-ref="option.session.agentRef"
                          :name="option.session.title"
                          :image-url="recipientAvatar(option.session.agentRef)"
                        />
                        <span>
                          {{ option.label }}
                          <small v-if="option.session.paused">
                            · {{ $t("runs.delivery.paused") }}</small
                          >
                          <small
                            v-if="
                              !workspaceSendBlocked &&
                              workspaceFailures.has(option.ref)
                            "
                          >
                            ·
                            {{
                              $t(
                                workspaceFailures.get(option.ref) ??
                                  workspaceSnapshotMessage,
                              )
                            }}</small
                          >
                        </span>
                      </template>
                      <template #footer>
                        <button
                          v-if="
                            chatRecipients.length &&
                            participants.length <= broadcastSessionLimit
                          "
                          class="button button--ghost"
                          type="button"
                          @click="selectAllRecipients()"
                        >
                          {{ $t("runs.allSessions") }}
                        </button>
                      </template>
                    </ChatChoiceDropdown>
                  </template>
                  <template #suggestions>
                    <ul
                      v-if="mentionCandidates.length"
                      :id="mentionMenuId"
                      ref="mentionList"
                      class="run-chat-mentions"
                      :aria-label="$t('runs.delivery.chooseRecipient')"
                      @keydown="mentionListKey"
                    >
                      <li
                        v-for="candidate in mentionCandidates"
                        :key="candidate.sessionRef"
                      >
                        <button
                          class="run-chat-recipient"
                          @mousedown.prevent
                          type="button"
                          @click="addRecipient(candidate.sessionRef)"
                        >
                          <ChatAvatar
                            kind="agent"
                            :entity-ref="candidate.agentRef"
                            :name="candidate.title"
                            :image-url="recipientAvatar(candidate.agentRef)"
                          />
                          <span>{{ recipientLabel(candidate) }}</span>
                          <small>{{ $t(`states.${candidate.state}`) }}</small>
                        </button>
                      </li>
                    </ul>
                  </template>
                  <template v-if="!checkingRecipientSelection" #actions>
                    <button
                      v-if="
                        retryWorkMode &&
                        (retryWorkMode === 'STOP' || !deliveryAccessRevoked) &&
                        (!['STOP', 'INTERRUPT'].includes(retryWorkMode) ||
                          canStopDelivery) &&
                        workMessages.problem.value &&
                        (!workspaceSendBlocked || retryWorkMode === 'STOP')
                      "
                      class="button"
                      type="button"
                      :disabled="busy || workMessages.busy.value"
                      @click="submitChat(retryWorkMode)"
                    >
                      {{ $t("runs.delivery.retry") }}
                    </button>
                    <button
                      v-if="
                        hasActiveDeliveryTarget &&
                        !workspaceSendBlocked &&
                        !deliveryAccessRevoked
                      "
                      type="button"
                      class="button"
                      :disabled="
                        busy ||
                        workMessages.busy.value ||
                        checkingAttachments ||
                        !nativeInputReady ||
                        !attachmentModeAvailable('QUEUE')
                      "
                      @click="submitChat('QUEUE')"
                    >
                      {{
                        $t(
                          turnAttachmentState.count > 0 &&
                            attachmentNeedsCheck("QUEUE")
                            ? "runs.delivery.checkFilesQueue"
                            : "runs.delivery.queue",
                        )
                      }}
                    </button>
                    <button
                      v-if="
                        hasActiveDeliveryTarget &&
                        !workspaceSendBlocked &&
                        !deliveryAccessRevoked &&
                        canStopDelivery
                      "
                      type="button"
                      class="button"
                      :disabled="
                        busy ||
                        workMessages.busy.value ||
                        checkingAttachments ||
                        !nativeInputReady ||
                        !attachmentModeAvailable('INTERRUPT')
                      "
                      @click="submitChat('INTERRUPT')"
                    >
                      {{
                        $t(
                          turnAttachmentState.count > 0 &&
                            attachmentNeedsCheck("INTERRUPT")
                            ? "runs.delivery.checkFilesInterrupt"
                            : "runs.delivery.interrupt",
                        )
                      }}
                    </button>
                    <button
                      v-if="stoppableRecipients.length"
                      type="button"
                      class="button button--ghost"
                      :disabled="
                        busy || workMessages.busy.value || checkingAttachments
                      "
                      @click="submitChat('STOP')"
                    >
                      {{ $t("runs.delivery.stop") }}
                    </button>
                    <template
                      v-if="pausedRecipients.length && !deliveryAccessRevoked"
                    >
                      <span class="run-chat-delivery-notice" role="status">
                        {{ $t("runs.delivery.pausedNotice") }}
                      </span>
                      <button
                        type="button"
                        class="button"
                        :disabled="
                          busy ||
                          workMessages.busy.value ||
                          checkingAttachments ||
                          pausedRecipients.every(({ sessionRef }) =>
                            workspaceFailures.has(sessionRef),
                          )
                        "
                        @click="submitChat('RESUME')"
                      >
                        {{ $t("runs.delivery.resume") }}
                      </button>
                    </template>
                  </template>
                  <template
                    v-if="attachmentStatusKey || canDebug || !fullChat"
                    #meta
                  >
                    <p
                      v-if="attachmentStatusKey"
                      class="chat-composer__attachment-status"
                      role="status"
                    >
                      {{ $t(attachmentStatusKey) }}
                      <button
                        v-if="
                          attachmentStatusKey ===
                            'runs.delivery.attachmentSessionPreparing' ||
                          (!canDeliverWorkMessage && canRetryTurnAttachments)
                        "
                        type="button"
                        class="button button--ghost"
                        @click="retryAttachmentAccess++"
                      >
                        {{ $t("common.retry") }}
                      </button>
                    </p>
                    <button
                      v-if="!fullChat"
                      class="icon-button"
                      :title="$t('runs.openFullChat')"
                      :aria-label="$t('runs.openFullChat')"
                      type="button"
                      @click="openFullChat"
                    >
                      <Maximize2 :size="16" aria-hidden="true" />
                    </button>
                    <ChatDebugButton v-if="canDebug" v-model="debugMode" />
                  </template>
                  <template v-if="!checkingRecipientSelection" #attachments>
                    <NewRunNotificationChannels
                      v-if="continuationNotificationChannels?.length"
                      :key="activityDraftContext()"
                      :channels="continuationNotificationChannels"
                      :model-value="selectedContinuationNotificationRefs"
                      :base="notificationBase"
                      :base-only="notificationBaseOnly"
                      :disabled="busy"
                      chat
                      @update:model-value="
                        continuationNotificationRefs = $event
                      "
                    />
                    <AttachmentComposer
                      v-if="canAttachToTurn || activeAttachmentProject"
                      ref="turnAttachmentComposer"
                      :key="activityDraftContext()"
                      :draft-owner="runTabOwner()"
                      :draft-context="activityDraftContext()"
                      :draft-turn="
                        !canDeliverWorkMessage && targetedChatSession
                          ? JSON.stringify([
                              targetedChatSession.sessionRef,
                              targetedChatSession.runRef,
                            ])
                          : undefined
                      "
                      compact
                      purpose="SESSION_TURN"
                      :work-message="canDeliverWorkMessage"
                      :project-ref="
                        activeAttachmentProject ?? activityTarget?.projectRef
                      "
                      :additions-disabled="
                        workspaceSendBlocked ||
                        (canDeliverWorkMessage && !canAttachDuringWork)
                      "
                      :disabled="
                        busy || workMessages.busy.value || checkingAttachments
                      "
                      @change="turnAttachmentState = $event"
                    />
                    <ProblemNotice
                      v-if="attachmentPreflightProblem"
                      :problem="attachmentPreflightProblem"
                      @retry="retryAttachmentAccess++"
                    />
                    <p v-if="checkingAttachments" role="status">
                      {{ $t("runs.delivery.checkingFiles") }}
                    </p>
                    <template v-if="activeAttachmentProof">
                      <p role="status">
                        {{
                          $t(
                            attachmentProofAllowsSending(
                              activeAttachmentProof.result,
                            )
                              ? "runs.delivery.attachmentChecked"
                              : "runs.delivery.attachmentRejected",
                          )
                        }}
                      </p>
                      <ul class="run-chat-file-exclusions">
                        <li
                          v-for="recipient in activeAttachmentProof.result.recipients.filter(
                            (entry) => entry.state === 'FAILED',
                          )"
                          :key="recipient.sessionRef"
                        >
                          {{ recipientLabel(recipient) }} ·
                          {{
                            $t(
                              `runs.delivery.reasons.${recipient.reason ?? "UNKNOWN"}`,
                              $t("runs.delivery.reasons.UNKNOWN"),
                            )
                          }}
                        </li>
                      </ul>
                    </template>
                  </template>
                </ChatComposer>
              </form>
            </template>
          </RunActivityDrawer>
        </component>
      </div>
      <section v-else class="run-empty-state">
        <p>{{ $t("common.empty") }}</p>
      </section></AsyncState
    ></PageFrame
  >
</template>
<style scoped>
.run-connection {
  color: var(--muted);
  font-size: 0.75rem;
}
.run-page-chat {
  display: flex;
  min-width: 0;
  min-height: 0;
  flex: 1 1 auto;
}
.run-page-chat :deep(.run-activity-drawer) {
  height: 100%;
}

.run-chat-mentions {
  display: grid;
  gap: 4px;
  margin: 4px 0;
  padding: 0;
  overflow: auto;
  overscroll-behavior: contain;
  list-style: none;
}
.run-chat-recipient {
  display: inline-flex;
  min-width: 0;
  align-items: center;
  gap: 6px;
  border: 0;
  border-radius: 6px;
  padding: 3px 6px;
  background: var(--accent-soft);
  color: var(--text);
  text-align: start;
  overflow-wrap: anywhere;
}
.run-chat-mentions {
  --chat-avatar-size: 32px;
  max-height: clamp(5rem, 19dvh, 15rem);
  margin: 0 0 4px;
  padding: 4px;
  border: 1px solid var(--border);
  border-radius: 10px;
  box-shadow: 0 -4px 14px rgb(0 0 0 / 6%);
}
.run-chat-mentions li {
  min-width: 0;
}
.run-chat-mentions .run-chat-recipient {
  width: 100%;
  min-height: 44px;
  padding: 5px 8px;
  gap: 10px;
  background: var(--surface);
  cursor: pointer;
}
.run-chat-mentions .run-chat-recipient small {
  margin-inline-start: auto;
  color: var(--muted);
}
.run-chat-mentions .run-chat-recipient:hover,
.run-chat-mentions .run-chat-recipient:focus-visible {
  background: var(--accent-soft);
}
.run-continuation :deep(.chat-composer__footer .button) {
  padding: 4px 8px;
  font-size: 0.81rem;
}
.run-continuation
  :deep(.chat-composer__meta:has(.chat-composer__attachment-status)) {
  flex: 1 1 auto;
  flex-wrap: nowrap;
  min-width: 0;
}
.run-continuation :deep(.chat-composer__attachment-status) {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
  margin: 0;
  color: var(--muted);
  font-size: 0.8rem;
}
.run-chat-delivery-notice {
  margin: 0;
  color: var(--muted);
  font-size: 0.8rem;
}
.run-chat-actions {
  display: flex;
  justify-content: flex-end;
}
.run-chat-actions--notice {
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  justify-content: space-between;
}
.run-chat-actions--history {
  flex-wrap: nowrap;
}
.run-chat-actions--history [role="status"] {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}
.run-statuses,
.run-statuses > span {
  display: flex;
  align-items: center;
  gap: 8px;
}
.run-statuses {
  flex-wrap: wrap;
}
.run-statuses small {
  color: var(--subtle);
}
.run-page.run-page {
  display: flex;
  min-width: 0;
  min-height: 0;
  max-width: 100%;
  flex: 1 1 auto;
  flex-direction: column;
  overflow-x: hidden;
  overflow-y: auto;
}
.run-page :deep(.page-header) {
  flex: 0 0 auto;
}
.run-page-body {
  position: relative;
  container-type: inline-size;
  container-name: run-workspace;
  display: flex;
  min-width: 0;
  min-height: 480px;
  flex: 1 0 480px;
  margin: 0 calc(var(--page-frame-gutter) * -1);
  overflow: hidden;
}
.run-page--chat {
  container: run-chat-page / inline-size;
}
.run-page--chat :deep(.page-header),
.run-chat-modal :deep(.modal__header) {
  align-items: center;
  gap: 8px;
  margin-bottom: 0;
  border-bottom: 1px solid var(--border);
}
.run-chat-modal :deep(.modal__header) {
  padding-bottom: 10px;
}
.run-page--chat :deep(.page-header h1),
.run-chat-modal :deep(.modal__header h2) {
  display: -webkit-box;
  overflow: hidden;
  margin: 0;
  font-size: 1.14rem;
  line-height: 1.3;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
}
.run-page--chat :deep(.page-header) {
  flex-direction: row;
  padding-block: 10px;
}
.run-page--chat :deep(.page-header__copy) {
  flex: 1 1 0;
}
.run-page--chat :deep(.page-header__actions) {
  display: flex;
  width: auto;
  max-width: calc(100% - 17rem);
  flex-wrap: nowrap;
  align-items: center;
  gap: 6px;
}
.run-page--chat .run-chat-cancel {
  color: var(--danger);
}
.run-page--chat .run-page-body {
  flex: 1 1 0;
  flex-direction: column;
  min-height: 0;
}
.run-retry-scope {
  margin: 0 0 10px;
  color: var(--muted);
  font-size: 0.875rem;
}
.run-unknown-action {
  flex: 0 0 auto;
  margin: 0 0 10px;
  padding: 10px 12px;
  border-inline-start: 3px solid var(--warning);
  background: var(--warning-soft);
  color: var(--text);
  font-size: 0.875rem;
  overflow-wrap: anywhere;
}
.run-page--chat .run-notices {
  position: static;
  flex: none;
  grid-template-columns: minmax(0, 1fr);
  width: 100%;
  max-height: 22%;
  padding-inline: var(--page-frame-gutter);
  overflow-wrap: anywhere;
  overflow: auto;
  overscroll-behavior: contain;
  pointer-events: auto;
  transform: none;
}
.run-page--chat .run-notices > * {
  margin: 0;
}
.run-page--chat .run-notices > .offline-banner {
  padding-block: 8px;
}
.run-chat-modal :deep(.modal__body) {
  display: flex;
  padding: 0;
  overflow: hidden;
}
.run-chat-modal :deep(.run-activity-drawer) {
  height: auto;
  min-height: 0;
  flex: 1 1 auto;
}
.run-chat-modal :deep(.modal) {
  height: min(86dvh, 820px);
}
@container run-chat-page (max-width: 680px) {
  /* В личном чате заголовок и состояние делят высоту иконок.
     Для нескольких участников сохраняем отдельное место под выбор сессии. */
  .run-page--chat.run-page--single :deep(.page-header) {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    grid-template-rows: auto auto;
    grid-auto-flow: column;
    grid-auto-columns: max-content;
    gap: 0 6px;
  }
  .run-page--chat.run-page--single :deep(.page-header > .chat-avatar) {
    grid-area: 1 / 1 / 3 / 2;
  }
  .run-page--chat.run-page--single :deep(.page-header .page-header__copy) {
    grid-area: 1 / 2 / 2 / 3;
    align-self: end;
  }
  .run-page--chat.run-page--single :deep(.page-header h1) {
    -webkit-line-clamp: 1;
  }
  .run-page--chat.run-page--single :deep(.page-header__actions) {
    display: contents;
  }
  .run-page--chat.run-page--single
    :deep(.page-header__actions > .status-badge) {
    grid-area: 2 / 2 / 3 / 3;
    place-self: start;
    max-width: 100%;
    background: transparent;
    padding: 0;
  }
  .run-page--chat.run-page--single :deep(.page-header__actions > .icon-button) {
    grid-row: 1 / 3;
  }
  .run-page--chat :deep(.page-header) {
    flex-wrap: wrap;
    gap: 5px 8px;
    padding-block: 6px;
  }
  .run-page--chat :deep(.page-header__copy) {
    flex-basis: 9rem;
  }
  .run-page--chat :deep(.page-header__actions) {
    max-width: 100%;
    justify-content: flex-start;
    gap: 4px;
  }
  .run-page--chat :deep(.page-header__actions:has(.run-chat-sessions)) {
    flex: 1 1 21rem;
  }
  .run-page--chat :deep(.run-chat-sessions) {
    flex: 1 1 8rem;
  }
  .run-page--chat :deep(.run-chat-sessions select) {
    flex: 1;
    max-width: none;
  }
}
@container run-chat-page (max-width: 450px) {
  .run-page--chat :deep(.page-header__actions .status-badge) {
    max-width: 32cqi;
  }
  .run-page--chat :deep(.page-header__actions .status-badge__label) {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
}
@media (max-width: 520px) {
  .run-chat-modal {
    padding: 0;
  }
  .run-chat-modal :deep(.modal) {
    height: 100dvh;
    max-height: 100dvh;
    border-radius: 0;
  }
  .run-chat-modal :deep(.modal__header) {
    padding: 8px 10px;
  }
  .run-page--chat :deep(.page-header h1) {
    font-size: 1rem;
  }
}
.run-notices {
  position: absolute;
  z-index: 26;
  top: 68px;
  left: 50%;
  display: grid;
  width: min(680px, calc(100% - 32px));
  gap: 8px;
  pointer-events: none;
  transform: translateX(-50%);
}
.run-notices > * {
  pointer-events: auto;
}
.delivery-notices {
  display: grid;
  gap: 4px;
  max-height: 20dvh;
  overflow: auto;
  overflow-wrap: anywhere;
}
.incident-row {
  display: flex;
  flex-wrap: wrap;
  gap: 2px 8px;
}
.run-empty-state {
  display: grid;
  min-height: 420px;
  place-items: center;
  color: var(--muted);
}
.live-indicator {
  margin-left: auto;
  color: var(--warning);
}
.live-indicator--live {
  color: var(--success);
}
.gate-dialog {
  display: grid;
  gap: 16px;
}
.gate-dialog article {
  display: grid;
  grid-template-columns: minmax(0, 1.25fr) minmax(280px, 0.75fr);
  align-items: start;
  gap: 16px;
  padding: 16px;
  border: 1px solid #ead8ac;
  border-radius: 10px;
  background: var(--warning-soft);
}
.gate-dialog h2,
.gate-dialog p {
  margin-bottom: 4px;
}
.gate-question {
  min-width: 0;
}
.gate-question h3 {
  margin: 14px 0 5px;
  font-size: 0.82rem;
}
.gate-question :deep(p) {
  margin: 0;
}
.gate-question dl {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 20px;
  margin: 10px 0 0;
}
.gate-question dl > div {
  display: grid;
  gap: 3px;
}
.gate-question dt {
  color: var(--subtle);
  font-size: 0.72rem;
}
.gate-question dd {
  margin: 0;
}
.gate-question dd .button {
  min-height: 0;
  padding: 0;
}
.gate-response {
  min-width: 0;
  display: grid;
  gap: 10px;
}
.gate-response :deep(textarea) {
  min-height: 92px;
}
.gate-actions {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}
.gate-actions .button {
  min-height: 44px;
  max-width: 100%;
  white-space: normal;
  overflow-wrap: anywhere;
}
.gate-cancel-summary {
  flex-basis: 100%;
  overflow-wrap: anywhere;
  font-size: 0.875rem;
}
.run-workspace {
  position: relative;
  width: 100%;
  min-width: 0;
  min-height: 0;
  flex: 1 1 auto;
  border-block: 1px solid var(--border);
  background: var(--surface);
  overflow: hidden;
}
.run-workspace-toolbar {
  position: absolute;
  z-index: 20;
  top: 14px;
  left: 50%;
  display: flex;
  align-items: center;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: color-mix(in srgb, var(--surface) 94%, transparent);
  box-shadow: 0 8px 24px rgba(16, 22, 30, 0.1);
  backdrop-filter: blur(8px);
  transform: translateX(-50%);
}
.run-workspace-toolbar .icon-button {
  position: relative;
  border: 0;
  border-right: 1px solid var(--border);
  border-radius: 0;
}
.run-workspace-toolbar .icon-button:first-child {
  border-radius: 7px 0 0 7px;
}
.run-workspace-toolbar .icon-button:last-child {
  border-right: 0;
  border-radius: 0 7px 7px 0;
}
.run-workspace-toolbar .run-workspace-assistant,
.run-workspace-toolbar .run-workspace-statistics {
  display: none;
}
.run-toolbar-count {
  position: absolute;
  top: 2px;
  right: 2px;
  display: grid;
  min-width: 15px;
  height: 15px;
  padding: 0 3px;
  border-radius: 999px;
  background: var(--warning);
  color: var(--surface);
  font-family: var(--font-mono);
  font-size: 0.62rem;
  place-items: center;
}
.run-toolbar-action--attention {
  animation: attention-outline 1.6s ease-in-out infinite;
}
@keyframes attention-outline {
  0%,
  100% {
    box-shadow:
      inset 0 0 0 1px transparent,
      0 0 0 0 transparent;
  }
  50% {
    box-shadow:
      inset 0 0 0 1px var(--warning),
      0 0 0 4px color-mix(in srgb, var(--warning) 22%, transparent);
  }
}
.run-canvas-summary {
  position: absolute;
  z-index: 14;
  top: 14px;
  left: 14px;
  display: grid;
  width: min(360px, calc(100% - 190px));
  gap: 6px 10px;
  padding: 11px 12px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: color-mix(in srgb, var(--surface) 94%, transparent);
  box-shadow: 0 8px 24px rgba(16, 22, 30, 0.1);
  backdrop-filter: blur(8px);
}
.run-canvas-summary :deep(p) {
  margin: 0;
  color: var(--muted);
  font-size: 0.75rem;
}
.graph-panel {
  min-width: 0;
  min-height: 0;
}
.graph-panel {
  position: absolute;
  inset: 0;
  background: var(--canvas);
}
.graph-panel__canvas {
  width: 100%;
  height: 100%;
  min-height: 0;
}
.run-continuation {
  display: grid;
  gap: 9px;
}
.run-continuation > .button {
  justify-self: end;
}
.run-page-body :deep(.modal--full .modal__body) {
  display: flex;
  overflow: hidden;
}
@media (prefers-reduced-motion: reduce) {
  .run-toolbar-action--attention {
    animation: none;
    box-shadow: inset 0 0 0 1px var(--warning);
  }
}
/* Тот же порог ширины графа, с которого runGraphFitViewOptions
   резервирует место для постоянной сводки. */
@container run-workspace (width > 1100px) {
  .run-workspace-toolbar:not(:has(.run-toolbar-action--attention)) {
    display: none;
  }
  .run-workspace-toolbar .run-toolbar-action--attention {
    border-radius: 7px;
  }
}
@container run-workspace (max-width: 1100px) {
  .run-canvas-summary {
    display: none;
  }
  .run-workspace-toolbar {
    top: 8px;
    left: 8px;
    transform: none;
  }
  .run-workspace-toolbar .icon-button {
    width: 44px;
    height: 44px;
    justify-content: center;
  }
  .run-workspace-toolbar .run-workspace-statistics {
    display: inline-flex;
  }
}
@media (min-width: 761px) {
  .run-workspace-toolbar .run-workspace-statistics {
    border-top-left-radius: 7px;
    border-bottom-left-radius: 7px;
  }
}
@media (max-width: 760px) {
  .run-workspace-toolbar .run-workspace-assistant {
    display: inline-flex;
    width: 44px;
    height: 44px;
    min-height: 44px;
  }
  :global(
    body:has(.run-workspace-assistant:not(:disabled):not([hidden]))
      .assistant-fab
  ) {
    visibility: hidden;
    pointer-events: none;
  }
  .run-summary .live-indicator {
    margin-left: 0;
  }
  .gate-dialog article {
    grid-template-columns: 1fr;
  }
}
@container run-workspace (max-width: 760px) {
  .run-workspace {
    --run-graph-toolbar-top: 56px;
  }
  .graph-panel__canvas :deep(.graph-toolbar) {
    top: var(--run-graph-toolbar-top);
    left: 8px;
    right: 8px;
    display: grid;
    grid-template-columns: minmax(0, 1fr) repeat(4, 44px);
    grid-template-rows: 44px 16px;
    gap: 4px 2px;
    padding: 4px;
  }
  .graph-panel__canvas :deep(.graph-toolbar:has(> .icon-button[aria-pressed])) {
    grid-template-columns: minmax(0, 1fr) repeat(5, 44px);
  }
  .graph-panel__canvas :deep(.graph-toolbar__activity) {
    grid-column: 1;
    grid-row: 1;
    justify-content: center;
    height: 44px;
    padding: 0 2px;
    line-height: 1.15;
  }
  .graph-panel__canvas :deep(.graph-toolbar > .icon-button) {
    grid-row: 1;
    justify-self: center;
    width: 44px;
    height: 44px;
  }
  .graph-panel__canvas :deep(.graph-toolbar__count) {
    grid-column: 1 / -1;
    grid-row: 2;
    padding: 0;
    text-align: center;
  }
  .graph-panel__canvas :deep(.graph-toolbar__separator) {
    display: none;
  }
  .run-notices {
    top: 136px;
    width: calc(100% - 16px);
  }
}
@container run-workspace (max-width: 380px) {
  .graph-panel__canvas :deep(.graph-toolbar__activity svg) {
    display: none;
  }
}
</style>
