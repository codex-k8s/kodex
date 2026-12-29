<script setup lang="ts">
import { supportViewRef } from "@/shared/api/support-context";
import { opaqueRefPattern } from "@/shared/ui/safe-summary";
import {
  integrationOperation,
  toolActivityDetails,
  userToolDetails,
  workspaceToolLabel,
} from "./tool-activity-details";
import { webReadDetails } from "./public-web-activity";
import ModelMeasurements from "./ModelMeasurements.vue";
import { failedTurnRequests, requestFailuresForItem } from "./model-failures";
import ModelCostEstimates from "./ModelCostEstimates.vue";
import ModelInputInspector from "./ModelInputInspector.vue";
import { modelInputRequestForItem } from "./model-input";
import ScrollLoader from "@/shared/ui/ScrollLoader.vue";
import {
  keptTranscriptEnd,
  scrollTranscriptToEnd,
  restoreTranscriptBookmark,
  useTranscriptScroll,
} from "./transcript-scroll";
import ToolActivityText from "./ToolActivityText.vue";
import RunFileReadPreview from "./RunFileReadPreview.vue";
import {
  configurationCatalogActivity,
  configurationCatalogKinds,
} from "./configuration-catalog-activity";
import { isServiceArtifact } from "./run-artifacts";
import { groupFailureCascades } from "./run-failure-cascade";

import {
  ArrowDown,
  Bot,
  Clock,
  CircleDot,
  FileText,
  Globe,
  Image as ImageIcon,
  MessageSquare,
  Terminal,
  UserRound,
  Wrench,
} from "@lucide/vue";
import { computed, inject, nextTick, onMounted, ref, useId, watch } from "vue";
import { useI18n } from "vue-i18n";

import {
  executionKey,
  activeTranscriptItemId,
  assistantFailureMessageKey,
  isAssistantPlanToolReceipt,
  integrationToolPresentationState,
  integrationToolAdmissionBlocked,
  isTranscriptNearBottom,
  isUnboundRunCancellation,
  ordinaryChatItem,
  workflowResultReceipt,
  distinctChatFailures,
  chatImageFailureCode,
  presentRunTranscriptItems,
  type RunActivityItem,
  type RunChatNotice,
  type RunChatReadingPosition,
  type PresentedTranscriptItem,
} from "@/features/runs/run-activity";
import {
  presentRuntimeText,
  activeProgressKey,
  runtimeProgressKey,
} from "@/features/runs/runtime-text";
import type {
  Artifact,
  WorkMessage,
  WorkMessageRecipient,
} from "@/shared/api/generated/openapi/types.gen";
import ChatReplyCopy from "@/shared/ui/ChatReplyCopy.vue";
import { groupResultFolders } from "@/features/files/result-folder";
import ResultFileCard from "@/features/files/ResultFileCard.vue";
import ChatMessageAttachments from "@/features/files/ChatMessageAttachments.vue";
import { chatAgentAvatarLookup } from "@/shared/lib/avatar";
import ChatAvatar from "@/shared/ui/ChatAvatar.vue";
import SafeMarkdown from "@/shared/ui/SafeMarkdown.vue";
import SafeStructuredData from "@/shared/ui/SafeStructuredData.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { useServerMessage } from "@/shared/ui/server-message";
import { isExecutionControl, pendingMessage } from "./work-messages";

const supportReadOnly = Boolean(supportViewRef());
const props = withDefaults(
  defineProps<{
    items: readonly RunActivityItem[];
    embedded?: boolean;
    groupTools?: boolean;
    executionStates?: ReadonlyMap<string, string>;
    activeItemId?: string | null;
    closedExecutionKeys?: readonly string[];
    chronological?: boolean;
    launchNotice?: RunChatNotice;
    conversation?: boolean;
    workflow?: boolean;
    debug?: boolean;
    readingPosition?: RunChatReadingPosition;
    initialReadingId?: string;
    earlierRoot?: string;
    historyBusy?: boolean;
    historyFailed?: boolean;
    commandBusy?: boolean;
    recipientScope?: string;
    labelRecipient?: (
      recipient: Pick<WorkMessageRecipient, "sessionRef" | "title">,
    ) => string;
    artifactProjectRef?: string;
  }>(),
  { embedded: false, groupTools: true, closedExecutionKeys: () => [] },
);
const emit = defineEmits<{
  loadEarlier: [];
  download: [artifact: Artifact];
  readingPosition: [position: RunChatReadingPosition];
  cancelMessage: [message: WorkMessage];
  editMessage: [message: WorkMessage];
  clarifyMessage: [message: WorkMessage];
}>();
const { locale, n, t } = useI18n();
const chatAvatarUrl = inject(chatAgentAvatarLookup, () => undefined);
const serverMessage = useServerMessage();
const inputInspector = ref<{ show(scope: string): void }>();
const modelInputScopes = computed(() => {
  const scopes = new Set<string>();
  if (props.debug) {
    for (const item of props.items) {
      const scope = executionKey(item.execution);
      if (scope && modelInputRequestForItem(item)) scopes.add(scope);
    }
  }
  return scopes;
});

function inputScopeForAnswer(item: RunActivityItem): string | undefined {
  if (item.kind !== "agent" || item.phase !== "FINAL") return undefined;
  const scope = executionKey(item.execution);
  return scope && modelInputScopes.value.has(scope) ? scope : undefined;
}

function openModelInput(item: RunActivityItem): void {
  const scope = inputScopeForAnswer(item);
  if (scope) inputInspector.value?.show(scope);
}

function showAuthorAvatar(item: RunActivityItem): boolean {
  return (
    props.conversation &&
    !item.toolCall &&
    (item.kind === "initiator" ||
      item.kind === "agent" ||
      item.messageKind === "FINAL_MESSAGE" ||
      Boolean(item.workMessage))
  );
}
function authorContext(item: RunActivityItem): string | undefined {
  const prefix = `${item.actor} · `;
  return item.contextLabel?.startsWith(prefix)
    ? item.contextLabel.slice(prefix.length)
    : item.contextLabel;
}
const activeItemId = computed(() =>
  props.activeItemId === undefined
    ? activeTranscriptItemId(props.items, props.closedExecutionKeys)
    : props.activeItemId,
);
// Пока открыт документ, позднее получение пути из VFS не должно превращать
// его карточку в директорию или скрывать её под первой карточкой той же папки.
const previewing = ref(new Set<string>());
function previewChange(id: string, open: boolean) {
  if (open) previewing.value.add(id);
  else previewing.value.delete(id);
}
const modelFailures = computed(() => failedTurnRequests(props.items));
const displayItems = computed(() => {
  // Оставляем самостоятельную квитанцию при частичной загрузке или фильтре другого сеанса.
  const reviewTurns = new Set(
    props.items.flatMap(({ textReview }) =>
      textReview && !textReview.receipt ? [textReview.pair] : [],
    ),
  );
  const visible = presentRunTranscriptItems(
    props.items.filter(
      (item) => !item.modelMeasurement && !item.modelRequestStatus,
    ),
    activeItemId.value,
    props.closedExecutionKeys,
  ).filter(
    (item) =>
      !props.conversation ||
      props.debug ||
      ((ordinaryChatItem(item) || item.working) &&
        !(item.textReview?.receipt && reviewTurns.has(item.textReview.pair)) &&
        (!props.workflow || !workflowResultReceipt(item)) &&
        !isServiceArtifact(item, props.artifactProjectRef)),
  );
  const entries =
    props.conversation && !props.debug
      ? distinctChatFailures(visible)
      : visible;
  const folders =
    props.conversation && !props.debug
      ? groupResultFolders(
          entries.filter((item) => !previewing.value.has(item.id)),
          props.artifactProjectRef,
        )
      : undefined;
  return entries
    .filter((item) => folders?.get(item) !== null)
    .map((item) => {
      const requestFailures = requestFailuresForItem(item, modelFailures.value);
      const folder = folders?.get(item) ?? undefined;
      const activity =
        item.toolCall &&
        toolActivityDetails(item.toolCall, locale.value, serverMessage);
      const fileRead = item.toolCall && fileReadPage(item.toolCall);
      const catalog =
        item.toolCall && configurationCatalogActivity(item.toolCall);
      const web =
        item.toolCall?.tool === "read_public_web"
          ? webReadDetails(item.toolCall, locale.value)
          : undefined;
      const metadata =
        item.toolCall && !fileRead && !catalog && !web && !activity
          ? toolMetadata(item.toolCall)
          : undefined;
      const toolResult = item.toolCall
        ? {
            web,
            searchSummary:
              integrationOperation(item.toolCall) === "search" &&
              !!activity?.output,
            details: userToolDetails(
              item.toolCall,
              locale.value,
              serverMessage,
            ),
            refreshing:
              item.toolCall.safeParameters.activityRefreshing === true,
            activity,
            fileRead,
            catalog,
            metadata:
              !props.debug && item.integrationOutcome ? undefined : metadata,
            response:
              fileRead || catalog || metadata || web || activity
                ? undefined
                : toolResponse(item.toolCall),
          }
        : undefined;
      const text = (
        value: string | undefined,
        messageKind = item.messageKind,
      ) => {
        const key = runtimeProgressKey(value);
        return key
          ? t(key)
          : presentRuntimeText(value, serverMessage, messageKind);
      };
      const summaryText = (entry: RunActivityItem) => {
        const key =
          entry.kind === "system" && !entry.phase
            ? assistantFailureMessageKey(
                entry.serviceFailureCode ?? entry.summary,
                entry.state,
              )
            : undefined;
        return key ? t(key) : text(entry.summary, entry.messageKind);
      };
      const completedServiceHistory = item.completedServiceHistory?.map(
        (step) => ({
          ...step,
          summary: summaryText(step),
          progress: text(step.progress, step.messageKind),
        }),
      );
      if (item.phase) {
        const key =
          item.phase === "FINAL"
            ? assistantFailureMessageKey(item.summary, item.state)
            : undefined;
        return {
          ...item,
          folder,
          requestFailures,
          toolResult,
          summary:
            item.textReview && !item.textReview.receipt
              ? [
                  t(`runs.textReviewDecision.${item.textReview.decision}`),
                  item.textReview.comment,
                ]
                  .filter(Boolean)
                  .join("\n\n")
              : key
                ? t(key)
                : item.summary,
          completedServiceHistory,
          compactIntegrationSuccess: false,
        };
      }
      const summary = summaryText(item);
      const progress = text(item.progress);
      const preparation =
        item.working && item.preparationKey
          ? t(item.preparationKey)
          : undefined;
      const compactIntegrationSuccess = isStandaloneIntegrationSuccess(item);
      return {
        ...item,
        folder,
        toolResult,
        summary: preparation && summary === preparation ? undefined : summary,
        progress:
          preparation && progress === preparation ? undefined : progress,
        compactIntegrationSuccess,
        requestFailures,
        serviceHistory: compactIntegrationSuccess
          ? [{ ...item, summary, progress }]
          : item.serviceHistory?.map((step) => ({
              ...step,
              summary: summaryText(step),
              progress: text(step.progress, step.messageKind),
            })),
      };
    });
});

// Самостоятельная квитанция сохраняет свои pins: с соседним tool не объединяется.
function isStandaloneIntegrationSuccess(
  item: PresentedTranscriptItem,
): boolean {
  return Boolean(
    !item.historical &&
    !item.working &&
    executionKey(item.execution) &&
    item.integrationInvocationRef &&
    /^inv_[A-Za-z0-9_-]{8,124}$/.test(item.integrationInvocationRef) &&
    item.kind === "system" &&
    item.eventType === "TURN_PROGRESS" &&
    item.messageKind === "INTERMEDIATE_MESSAGE" &&
    !item.phase &&
    !item.progress?.trim() &&
    !item.toolCall &&
    !item.artifact &&
    !item.artifactRef &&
    !["FAILED", "CANCELLED"].includes(item.state ?? "") &&
    (item.summary === "i18n:INTEGRATION_ACTION_SUCCEEDED" ||
      item.summary === t("serverMessages.INTEGRATION_ACTION_SUCCEEDED")),
  );
}

function isWorkspaceReceipt(item: RunActivityItem): boolean {
  return (
    item.artifact?.fileName === "workspace-write-result.json" &&
    isServiceArtifact(item, props.artifactProjectRef)
  );
}

function toolIcon(item: RunActivityItem) {
  if (
    item.toolCall?.tool === "CODEX_DYNAMIC_TOOL" &&
    item.toolCall.safeParameters.namespace === "workspace"
  )
    return item.toolCall.safeParameters.tool === "run_workspace_tool"
      ? Terminal
      : FileText;
  if (item.toolCall && integrationOperation(item.toolCall)) return Globe;
  switch (item.toolCall?.tool) {
    case "CODEX_SHELL":
      return Terminal;
    case "CODEX_FILE_CHANGE":
      return FileText;
    case "read_public_web":
    case "CODEX_WEB_SEARCH":
      return Globe;
    case "CODEX_IMAGE_VIEW":
    case "CODEX_IMAGE_GENERATION":
      return ImageIcon;
    case "CODEX_SLEEP":
      return Clock;
    default:
      return Wrench;
  }
}
function visibleState(state: string | undefined, working: boolean): boolean {
  return Boolean(
    state &&
    (working ||
      !["CREATED", "QUEUED", "PENDING", "READY", "CLAIMED", "RUNNING"].includes(
        state,
      )),
  );
}
function toolState(item: RunActivityItem): string {
  if (!props.debug && item.integrationOutcome) return item.integrationOutcome;
  const tool = item.toolCall;
  return tool ? (integrationToolPresentationState(tool) ?? tool.state) : "";
}
function missingToolResult(item: RunActivityItem): string {
  const state = toolState(item);
  if (!props.debug && item.integrationOutcome) return t(`states.${state}`);
  if (state === "WAITING_HUMAN" || state === "NEEDS_ATTENTION")
    return t(`states.${state}`);
  return t(
    state === "RUNNING"
      ? "runs.toolResultPending"
      : "runs.toolResultUnavailable",
  );
}
// Завершение web-обёртки не подтверждает успешное получение содержимого страницы.
function completedWebTool(
  tool: NonNullable<RunActivityItem["toolCall"]>,
): boolean {
  return (
    tool.tool === "CODEX_WEB_SEARCH" &&
    tool.state === "SUCCEEDED" &&
    tool.safeResult === "COMPLETED"
  );
}
// Итог принадлежит ходу. Неудачная попытка инструмента остаётся в деталях.
const outcomes = computed(() => {
  const values = new Map<string, string>();
  for (const item of props.items) {
    const key = executionKey(item.execution);
    if (
      !key ||
      item.toolCall ||
      item.modelMeasurement ||
      item.modelRequestStatus ||
      item.artifact ||
      item.workMessage ||
      item.kind === "initiator"
    )
      continue;
    const state = item.state || (item.phase === "FINAL" ? "SUCCEEDED" : "");
    if (
      state &&
      !["FAILED", "CANCELLED", "SUCCEEDED", "COMPLETED"].includes(
        values.get(key) ?? "",
      )
    )
      values.set(key, state);
  }
  return values;
});
function groupToolState(items: readonly PresentedTranscriptItem[]): string {
  const first = items[0];
  const key = executionKey(first?.execution);
  if (!key) return "";
  const eventState = outcomes.value.get(key);
  const state = ["FAILED", "CANCELLED", "SUCCEEDED", "COMPLETED"].includes(
    eventState ?? "",
  )
    ? eventState
    : (props.executionStates?.get(key) ?? eventState);
  if (state === "SUCCEEDED" || state === "COMPLETED") return "COMPLETED";
  if (state === "FAILED" || state === "CANCELLED" || state === "SKIPPED")
    return state;
  if (state === "WAITING_HUMAN" || state === "NEEDS_ATTENTION") return state;
  if (props.closedExecutionKeys.includes(key) || first?.historical) return "";
  const last = items.at(-1);
  const waiting = last && toolState(last);
  if (waiting === "NEEDS_ATTENTION" || waiting === "WAITING_HUMAN")
    return waiting;
  if (state === "RUNNING" || items.some((item) => item.working))
    return "RUNNING";
  return "";
}
function showMessageSummary(
  item: (typeof displayItems.value)[number],
): boolean {
  return Boolean(
    item.summary &&
    !item.artifact &&
    !compactServiceRow(item) &&
    (!item.serviceHistory ||
      ["FAILED", "CANCELLED"].includes(item.state ?? "")),
  );
}
function expandableMessage(item: (typeof displayItems.value)[number]): boolean {
  return Boolean(
    item.summary &&
    showMessageSummary(item) &&
    item.summary.length > (item.phase === "COMMENTARY" ? 240 : 1200),
  );
}
function collapsedMessage(item: (typeof displayItems.value)[number]): boolean {
  return expandableMessage(item) && !expanded.value[item.id];
}
const nativeTools = new Set([
  "CODEX_SHELL",
  "CODEX_FILE_CHANGE",
  "CODEX_WEB_SEARCH",
  "CODEX_DYNAMIC_TOOL",
  "CODEX_IMAGE_VIEW",
  "CODEX_IMAGE_GENERATION",
  "CODEX_SLEEP",
]);
const managedTools = new Set([
  "read_public_web",
  "get_configuration_catalog",
  "read_task_session",
  "request_text_review",
  "get_workflow_catalog",
  "propose_configuration_plan",
  "get_integration_catalog",
  "get_workspace_policy",
  "find_platform_resources",
  "propose_assistant_metadata",
  "propose_run_metadata",
  "delegate_agent",
  "invoke_integration",
  "search_files",
  "read_file",
  "get_file_metadata",
  "preview_file",
  "get_file_manifest",
  "context7_resolve_library_id",
  "context7_query_docs",
]);
const nativeShellFields = new Set([
  "action_count",
  "action_kinds",
  "cwd_scope",
  "exit_code",
]);
const nativeDiagnosticFields = new Set(["codex_item_id", "source"]);

function nativeParameters(
  toolCall: NonNullable<RunActivityItem["toolCall"]>,
  diagnostic: boolean,
): [string, unknown][] {
  return Object.entries(toolCall.safeParameters).filter(([key]) =>
    diagnostic
      ? nativeDiagnosticFields.has(key)
      : toolCall.tool === "CODEX_SHELL" && nativeShellFields.has(key),
  );
}
function nativeOtherParameters(
  toolCall: NonNullable<RunActivityItem["toolCall"]>,
): Record<string, unknown> {
  return Object.fromEntries(
    Object.entries(toolCall.safeParameters).filter(
      ([key]) =>
        !nativeDiagnosticFields.has(key) &&
        !(toolCall.tool === "CODEX_SHELL" && nativeShellFields.has(key)),
    ),
  );
}
function nativeParameterValue(key: string, value: unknown): unknown {
  if (
    key === "action_kinds" &&
    Array.isArray(value) &&
    value.every(
      (kind) =>
        typeof kind === "string" &&
        ["READ", "LIST_FILES", "SEARCH", "UNKNOWN"].includes(kind),
    )
  )
    return value.map((kind: string) =>
      kind === "UNKNOWN"
        ? t("runs.nativeShellValues.UNKNOWN")
        : t(`runs.nativeShellActions.${kind}`),
    );
  const allowed =
    key === "cwd_scope"
      ? ["WORKSPACE", "OUTSIDE_WORKSPACE"]
      : key === "exit_code"
        ? ["ZERO", "NONZERO", "UNAVAILABLE"]
        : [];
  return typeof value === "string" && allowed.includes(value)
    ? t(`runs.nativeShellValues.${value}`)
    : value;
}
// Квитанция подтверждает выбор текста. Само решение появится только после завершения хода.
function pendingTextReview(tool: NonNullable<RunActivityItem["toolCall"]>) {
  return (
    tool.tool === "request_text_review" &&
    tool.state === "SUCCEEDED" &&
    tool.safeResult === "PENDING_FINAL"
  );
}

function nativeResultLabel(
  toolCall: NonNullable<RunActivityItem["toolCall"]>,
): string | undefined {
  if (pendingTextReview(toolCall)) return t("runs.textReviewPending");
  if (!nativeTools.has(toolCall.tool)) return undefined;
  if (completedWebTool(toolCall)) return t("runs.nativeToolResults.COMPLETED");
  if (toolCall.safeResult === "COMPLETED" && toolCall.state === "SUCCEEDED")
    return t("states.SUCCEEDED");
  if (toolCall.safeResult === "RUNNING" && toolCall.state === "RUNNING")
    return t("states.RUNNING");
  if (toolCall.safeResult === "CANCELLED" && toolCall.state === "CANCELLED")
    return t("states.CANCELLED");
  if (
    toolCall.state === "FAILED" &&
    ["FAILED", "DECLINED"].includes(toolCall.safeResult)
  )
    return t(`runs.nativeToolResults.${toolCall.safeResult}`);
  return undefined;
}
function structuredToolResult(result: string): boolean {
  const candidate = result.trim();
  if (!candidate.startsWith("{") && !candidate.startsWith("[")) return false;
  try {
    const value: unknown = JSON.parse(candidate);
    return typeof value === "object" && value !== null;
  } catch {
    return false;
  }
}
const protectedToolField =
  /credential|authorization|password|token|secret|cookie|private[_-]?key|base64|raw|payload|workspaceActivity|searchActivity|userActivity|activityRestricted|^input$/i;
function sanitizeToolValue(value: unknown, depth = 0): unknown {
  if (typeof value === "string") return value.replace(opaqueRefPattern, "—");
  if (typeof value !== "object" || value === null) return value;
  if (depth >= 5) return "—";
  if (Array.isArray(value))
    return value.map((entry) => sanitizeToolValue(entry, depth + 1));
  return Object.fromEntries(
    Object.entries(value)
      .filter(([key]) => !protectedToolField.test(key))
      .map(([key, field]) => {
        // Только это имя инструмента рабочей области совпадает с маской run_*.
        if (
          depth === 0 &&
          key === "tool" &&
          field === "run_workspace_tool" &&
          "namespace" in value &&
          value.namespace === "workspace"
        )
          return [key, field];
        return [key, sanitizeToolValue(field, depth + 1)];
      }),
  );
}
function formatToolCode(value: unknown): string {
  if (value === undefined) return "";
  return JSON.stringify(sanitizeToolValue(value), null, 2);
}
function fileReadPage(tool: NonNullable<RunActivityItem["toolCall"]>) {
  if (
    tool.tool !== "read_file" ||
    tool.state !== "SUCCEEDED" ||
    tool.safeResult.length > 2000
  )
    return undefined;
  let value: unknown;
  try {
    value = JSON.parse(tool.safeResult);
  } catch {
    return undefined;
  }
  if (!value || typeof value !== "object" || Array.isArray(value))
    return undefined;
  const {
    kind,
    version,
    size_bytes: size,
    offset_bytes: offset,
    next_offset_bytes: next,
    eof,
  } = value as Record<string, unknown>;
  if (
    kind !== "read_file_page" ||
    version !== 1 ||
    typeof size !== "number" ||
    typeof offset !== "number" ||
    typeof next !== "number" ||
    ![size, offset, next].every(Number.isSafeInteger) ||
    size > 512 * 1024 * 1024 ||
    offset < 0 ||
    next < offset ||
    next > size ||
    next - offset > 16 * 1024 ||
    eof !== (next === size) ||
    (!eof && next === offset)
  )
    return undefined;
  return {
    size,
    offset,
    bytes: next - offset,
    eof,
    details: formatToolCode(value),
  };
}
function workflowCatalogFailure(
  tool: NonNullable<RunActivityItem["toolCall"]>,
) {
  if (tool.tool !== "get_workflow_catalog" || tool.state !== "FAILED")
    return undefined;
  switch (tool.safeResult) {
    case "WORKFLOW_CATALOG_ACCESS_UNAVAILABLE":
    case "WORKFLOW_CATALOG_PIN_CONFLICT":
    case "WORKFLOW_CATALOG_INPUT_INVALID":
    case "WORKFLOW_CATALOG_REQUEST_REJECTED":
    case "WORKFLOW_CATALOG_READ_UNAVAILABLE":
    case "TOOL_UNAVAILABLE":
      return [
        t(`runs.workflowCatalogFailure.${tool.safeResult}`),
        tool.safeParameters.catalogBlocked === true
          ? t("runs.workflowCatalogFailure.blocked")
          : "",
      ]
        .filter(Boolean)
        .join(" ");
  }
}
function toolMetadata(tool: NonNullable<RunActivityItem["toolCall"]>) {
  const result = tool.safeResult.trim();
  if (
    isAssistantPlanToolReceipt(tool) ||
    integrationToolPresentationState(tool) ||
    (["read_file", "read_task_session", "get_workflow_catalog"].includes(
      tool.tool,
    ) &&
      structuredToolResult(result)) ||
    ([
      "propose_run_metadata",
      "propose_assistant_metadata",
      "delegate_agent",
    ].includes(tool.tool) &&
      new RegExp(`^${tool.tool}:(?:run|cnv)_[a-zA-Z0-9_-]{8,96}$`).test(
        result,
      )) ||
    (managedTools.has(tool.tool) && result === `${tool.tool}:completed`) ||
    (tool.state === "FAILED" && /^[A-Z][A-Z0-9_]{0,127}$/.test(result))
  )
    return structuredToolResult(result)
      ? JSON.stringify(sanitizeToolValue(JSON.parse(result)))
      : result.replace(opaqueRefPattern, "—");
  return undefined;
}
function toolResponse(tool: NonNullable<RunActivityItem["toolCall"]>) {
  const result = tool.safeResult.trim();
  if (
    !result ||
    nativeResultLabel(tool) ||
    ["COMPLETED", "RUNNING", "TOOL_UNAVAILABLE"].includes(result) ||
    result.startsWith("i18n:") ||
    result === `${tool.tool}:completed`
  )
    return undefined;
  const code = structuredToolResult(result)
    ? formatToolCode(JSON.parse(result))
    : result.replace(opaqueRefPattern, "—");
  const limit = 1800;
  if (code.length > limit) {
    const segments = new Intl.Segmenter(undefined, { granularity: "grapheme" });
    const boundary = segments.segment(code).containing(limit);
    if (boundary)
      return { code: code.slice(0, boundary.index), truncated: true };
  }
  return { code, truncated: false };
}
function toolPreview(
  toolCall: NonNullable<RunActivityItem["toolCall"]>,
  working: boolean,
): string | undefined {
  if (pendingTextReview(toolCall)) return t("runs.textReviewAfterReply");
  if (
    nativeTools.has(toolCall.tool) &&
    ((toolCall.state === "SUCCEEDED" && toolCall.safeResult === "COMPLETED") ||
      (toolCall.state === "RUNNING" &&
        working &&
        toolCall.safeResult === "RUNNING"))
  )
    return undefined;
  if (
    toolCall.state === "FAILED" &&
    /^[A-Z][A-Z0-9_]{0,127}$/.test(
      toolCall.safeResult.trim().replace(/^i18n:/, ""),
    )
  )
    return undefined;
  const result = toolCall.safeResult.trim();
  return (toolCall.state === "SUCCEEDED" &&
    managedTools.has(toolCall.tool) &&
    (toolCall.safeResult === `${toolCall.tool}:completed` ||
      toolCall.safeResult === "COMPLETED" ||
      (![
        "invoke_integration",
        "context7_resolve_library_id",
        "context7_query_docs",
      ].includes(toolCall.tool) &&
        structuredToolResult(toolCall.safeResult)))) ||
    isAssistantPlanToolReceipt(toolCall) ||
    Boolean(integrationToolPresentationState(toolCall))
    ? undefined
    : structuredToolResult(result)
      ? JSON.stringify(sanitizeToolValue(JSON.parse(result)))
      : result || undefined;
}

function compactServiceRow(item: (typeof displayItems.value)[number]): boolean {
  if (item.compactIntegrationSuccess) return true;
  if (isUnboundRunCancellation(item)) return Boolean(item.serviceHistory);
  const scope = executionKey(item.execution);
  return Boolean(
    scope &&
    item.serviceHistory &&
    !item.working &&
    !["FAILED", "CANCELLED"].includes(item.state ?? "") &&
    (props.closedExecutionKeys.includes(scope) ||
      displayItems.value.some(
        (entry) =>
          !entry.historical &&
          executionKey(entry.execution) === scope &&
          (Boolean(entry.toolCall) ||
            ((entry.phase === "COMMENTARY" || entry.phase === "FINAL") &&
              Boolean(entry.summary?.trim()))),
      )),
  );
}

function toolLabel(toolCall: NonNullable<RunActivityItem["toolCall"]>): string {
  const operation = integrationOperation(toolCall);
  if (operation === "search") return t("runs.nativeToolNames.CODEX_WEB_SEARCH");
  if (operation === "read" || toolCall.tool === "read_public_web")
    return locale.value.startsWith("ru")
      ? "Чтение веб-страницы"
      : "Read web page";
  if (toolCall.tool === "invoke_integration") {
    const label = t("runs.managedToolNames.invoke_integration");
    const capability = toolCall.capabilityRef;
    return typeof capability === "string" &&
      /^[A-Za-z0-9][A-Za-z0-9_.-]{0,159}$/.test(capability)
      ? `${label} · ${capability}`
      : label;
  }
  if (toolCall.tool === "get_configuration_catalog") {
    const kind = toolCall.safeParameters.catalogKind;
    if (typeof kind === "string" && configurationCatalogKinds.has(kind))
      return t(`runs.configurationCatalogNames.${kind}`);
  }
  if (managedTools.has(toolCall.tool))
    return t(`runs.managedToolNames.${toolCall.tool}`);
  if (!nativeTools.has(toolCall.tool))
    return /^[A-Za-z0-9_.:/-]{1,128}$/.test(toolCall.tool)
      ? toolCall.tool
      : t("runs.nativeToolNames.CODEX_DYNAMIC_TOOL");
  const label = t(`runs.nativeToolNames.${toolCall.tool}`);
  if (toolCall.tool === "CODEX_DYNAMIC_TOOL") {
    const workspaceLabel = workspaceToolLabel(toolCall, locale.value);
    if (workspaceLabel) return workspaceLabel;
    const { namespace, tool } = toolCall.safeParameters;
    const safeName = (value: unknown): value is string =>
      typeof value === "string" && /^[A-Za-z0-9_.:/-]{1,128}$/.test(value);
    if (safeName(tool))
      return `${label} · ${safeName(namespace) ? `${namespace}.` : ""}${tool}`;
  }
  if (toolCall.tool === "CODEX_SHELL") {
    const kinds = toolCall.safeParameters.action_kinds;
    if (Array.isArray(kinds)) {
      const labels = ["READ", "LIST_FILES", "SEARCH"]
        .filter((kind) => kinds.includes(kind))
        .map((kind) => t(`runs.nativeShellActions.${kind}`));
      if (labels.length) return `${label} · ${labels.join(", ")}`;
    }
  }
  return label;
}
const log = ref<HTMLElement>();
const expanded = ref<Record<string, boolean>>({});
const messageIdPrefix = `run-transcript-message-${useId()}`;

function messageBodyId(section: number, group: number, item: number): string {
  return [messageIdPrefix, section, group, item].join("-");
}

const following = ref(props.readingPosition?.following ?? true);
const historicalLimit = ref(props.readingPosition?.limit ?? 50);
let restoreOffset = following.value ? undefined : props.readingPosition?.offset;
const initialBookmark = following.value
  ? undefined
  : props.readingPosition?.bookmark;
const initialReadingId = props.initialReadingId ?? initialBookmark?.id;

const sections = computed(() =>
  (props.chronological ? [false] : [false, true]).map((historical) => {
    const groups: {
      id: string;
      items: (typeof displayItems.value)[number][];
      tools: boolean;
    }[] = [];
    const ordered = props.chronological
      ? [...displayItems.value].sort(
          (left, right) =>
            Date.parse(left.occurredAt) - Date.parse(right.occurredAt) ||
            (left.sequence ?? 0) - (right.sequence ?? 0) ||
            left.id.localeCompare(right.id),
        )
      : displayItems.value.filter((entry) => entry.historical === historical);
    const entries =
      props.conversation && !props.debug
        ? groupFailureCascades(ordered)
        : ordered;
    for (const item of entries) {
      const last = groups.at(-1);
      if (
        props.groupTools &&
        item.toolCall &&
        last?.items[0]?.toolCall &&
        executionKey(item.execution) &&
        executionKey(item.execution) === executionKey(last.items[0].execution)
      ) {
        last.items.push(item);
      } else groups.push({ id: item.id, items: [item], tools: false });
    }
    let remaining =
      historical || props.chronological
        ? Math.max(0, entries.length - historicalLimit.value)
        : 0;
    if (initialReadingId && remaining) {
      const index = entries.findIndex(
        (item) =>
          item.id === initialReadingId ||
          "group:" + item.id === initialReadingId,
      );
      if (index >= 0) remaining = Math.min(remaining, index);
    }
    let hidden = 0;
    const visibleGroups = groups.flatMap((group) => {
      if (remaining >= group.items.length) {
        remaining -= group.items.length;
        hidden += group.items.length;
        return [];
      }
      // Вложенная лента сама ограничивает число строк. В сводке группы
      // учитываем все вызовы, даже если на границе страницы есть только часть.
      remaining = 0;
      return [
        {
          ...group,
          summarized: group.items.length >= 4,
          tools: Boolean(
            props.groupTools &&
            group.items[0]?.toolCall &&
            executionKey(group.items[0].execution),
          ),
        },
      ];
    });
    return { historical, groups: visibleGroups, total: entries.length, hidden };
  }),
);

// Во время чтения истории сохраняем закреплённый статус. Внизу ленты
// его заменяет только индикатор той же подготовки в том же запуске.
const showLaunchNotice = computed(() => {
  const notice = props.launchNotice;
  if (!notice) return false;
  // Сводку отказа заменяет только реально показанная запись этой попытки.
  // Смена фильтра или неполная страница не должна скрывать причину.
  const failure = notice.imageFailure;
  if (failure)
    return !sections.value.some((section) =>
      section.groups.some((group) =>
        group.items.some(
          (item) =>
            item.graphFailure?.runRef === notice.runRef &&
            item.graphFailure.version === failure.version &&
            chatImageFailureCode(item) === failure.code &&
            (!item.execution || item.execution.attempt === failure.attempt) &&
            item.summary === notice.text,
        ),
      ),
    );
  const last = sections.value[0]?.groups.at(-1)?.items.at(-1);
  return !(
    following.value &&
    last?.working &&
    last.preparationKey &&
    last.execution?.runRef === notice.runRef &&
    t(last.preparationKey) === notice.text
  );
});

const scroll = useTranscriptScroll(
  log,
  following,
  latest,
  () => !props.embedded,
);
const scrollRoot = computed(() =>
  props.embedded ? log.value?.closest<HTMLElement>('[role="log"]') : log.value,
);
async function showEarlier(): Promise<void> {
  if (!props.embedded) scroll.remember();
  historicalLimit.value += 50;
  await nextTick();
  if (!props.embedded) {
    scroll.adjust();
    saveReadingPosition();
  }
}

function saveReadingPosition(): void {
  const previous = props.readingPosition;
  const element = log.value;
  if (!previous || !element || restoreOffset !== undefined) return;
  const next = {
    offset: element.scrollTop,
    limit: historicalLimit.value,
    following: following.value,
    bookmark: following.value ? undefined : scroll.bookmark(),
  };
  if (
    next.offset === previous.offset &&
    next.limit === previous.limit &&
    next.following === previous.following &&
    next.bookmark?.id === previous.bookmark?.id &&
    next.bookmark?.top === previous.bookmark?.top &&
    next.bookmark?.details === previous.bookmark?.details
  )
    return;
  emit("readingPosition", next);
}
function onDisclosure(event: Event) {
  if (
    props.embedded ||
    following.value ||
    !(event.target instanceof HTMLDetailsElement)
  )
    return;
  if (event.target.querySelector(":scope > summary") !== document.activeElement)
    return;
  scroll.remember();
  saveReadingPosition();
}
function onScroll(): void {
  const element = log.value;
  if (!element) return;
  // Событие после программной прокрутки может опередить ResizeObserver.
  // Пока смещение не менял читатель, учитываем новый размер строк сверху.
  if (!following.value && !props.embedded) scroll.reconcileScroll(element);
  const unchanged = keptTranscriptEnd(element);
  following.value =
    (following.value && unchanged) || isTranscriptNearBottom(element);
  scroll.remember();
  saveReadingPosition();
}
function latest(): void {
  restoreOffset = undefined;
  following.value = true;
  if (log.value) scrollTranscriptToEnd(log.value);
  saveReadingPosition();
}
function restoreReadingPosition(): boolean {
  const element = log.value;
  if (
    restoreOffset === undefined ||
    !element ||
    displayItems.value.length === 0
  )
    return false;
  if (!initialBookmark || !restoreTranscriptBookmark(element, initialBookmark))
    element.scrollTop = restoreOffset;
  restoreOffset = undefined;
  return true;
}
watch(
  () =>
    displayItems.value.map((item) =>
      JSON.stringify([
        item.id,
        item.revision,
        item.summary,
        item.state,
        item.toolCall?.state,
      ]),
    ),
  async (next, previous) => {
    if (
      next.length === previous.length &&
      next.every((value, i) => value === previous[i])
    )
      return;
    if (previous.length && (!following.value || props.embedded)) {
      // Новое событие не должно вытолкнуть первую видимую запись из окна.
      historicalLimit.value += Math.max(0, next.length - previous.length);
    }
    if (props.embedded) return;
    await nextTick();
    if (restoreReadingPosition()) {
      scroll.remember();
    } else scroll.adjust();
  },
);
onMounted(() => {
  if (props.embedded) return;
  if (!restoreReadingPosition() && following.value) latest();
  else scroll.remember();
});

// Не держим в DOM прежние параметры при проверке прав. Сохраняем высоту
// раскрытого блока до ответа, чтобы не сдвигать читаемые сообщения.
const vToolHeight = {
  beforeUpdate(
    el: HTMLDetailsElement,
    {
      value,
      oldValue,
    }: { value: boolean | undefined; oldValue: boolean | undefined | null },
  ) {
    if (value && !oldValue && el.open)
      el.style.minHeight = String(el.getBoundingClientRect().height) + "px";
    if (!value) el.style.removeProperty("min-height");
  },
};
function clearClosedHeight(event: Event) {
  const el = event.currentTarget as HTMLDetailsElement;
  if (!el.open) el.style.removeProperty("min-height");
}

// С самого первого вызова у группы один экземпляр вложенной ленты.
// При появлении сводки не закрываем раскрытую строку и не теряем фокус.
const vToolGroup = {
  mounted(el: HTMLDetailsElement, { value }: { value: boolean }) {
    el.open = !value;
  },
  beforeUpdate(
    el: HTMLDetailsElement,
    { value, oldValue }: { value: boolean; oldValue: boolean | null },
  ) {
    if (!value) el.open = true;
    else if (
      !oldValue &&
      !el.querySelector("details[open]") &&
      !el.contains(document.activeElement)
    )
      el.open = false;
  },
};

function time(value: string): string {
  return new Date(value).toLocaleTimeString(locale.value, {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
}
</script>

<template>
  <section
    ref="log"
    class="run-transcript"
    :class="{
      'run-transcript--embedded': embedded,
      'run-transcript--conversation': conversation,
    }"
    :role="embedded ? undefined : 'log'"
    :aria-live="embedded ? undefined : 'polite'"
    tabindex="-1"
    @scroll.passive="onScroll"
    @toggle.capture="onDisclosure"
    @click.capture="scroll.inspect"
  >
    <div
      v-if="showLaunchNotice"
      class="run-transcript__launch-notice"
      role="status"
    >
      {{ launchNotice?.text }}
    </div>
    <ModelMeasurements v-if="!conversation || debug" :items="props.items" />
    <ModelCostEstimates :items="props.items" />
    <ModelInputInspector
      v-if="debug"
      ref="inputInspector"
      :items="props.items"
    />
    <ScrollLoader
      v-if="earlierRoot && !sections[0]?.hidden"
      :cursor="earlierRoot"
      :root="scrollRoot"
      :busy="historyBusy"
      :failed="historyFailed"
      @load="emit('loadEarlier')"
    />
    <template
      v-for="(section, sectionIndex) in sections"
      :key="String(section.historical)"
    >
      <component
        :is="section.historical ? 'details' : 'section'"
        v-if="section.groups.length"
        :class="{ 'run-transcript__historical': section.historical }"
      >
        <summary v-if="section.historical" class="run-transcript__notice">
          {{ $t("runs.earlierServiceHistory") }}
          · {{ section.total }}
        </summary>
        <ScrollLoader
          :cursor="section.hidden ? String(section.hidden) : undefined"
          :root="scrollRoot"
          @load="showEarlier"
        />
        <ol class="run-activity-list">
          <template
            v-for="(group, groupIndex) in section.groups"
            :key="group.id"
          >
            <li
              v-if="group.tools"
              :class="
                group.summarized
                  ? 'run-transcript__tool-group'
                  : 'run-transcript__tool-sequence'
              "
            >
              <details v-tool-group="group.summarized">
                <summary
                  v-if="group.summarized"
                  :data-reading-id="'group:' + group.id"
                >
                  {{ group.items[0]?.actor || $t("runs.platformActor") }} ·
                  {{ $t("runs.toolGroup", { count: group.items.length }) }}
                  <span
                    v-if="groupToolState(group.items) === 'RUNNING'"
                    class="run-transcript__work"
                    role="status"
                  >
                    <span class="sr-only">{{ $t("runs.workIndicator") }}</span
                    ><span class="run-transcript__dots" aria-hidden="true"
                      ><i /><i /><i
                    /></span>
                  </span>
                  <StatusBadge
                    v-else-if="visibleState(groupToolState(group.items), false)"
                    :state="groupToolState(group.items)"
                    :label="
                      groupToolState(group.items) === 'COMPLETED'
                        ? $t('runs.toolGroupCompleted')
                        : undefined
                    "
                  />
                </summary>
                <summary v-else hidden></summary>
                <RunTranscript
                  :items="group.items"
                  :initial-reading-id="initialReadingId"
                  embedded
                  :group-tools="false"
                  chronological
                  :active-item-id="group.summarized ? null : activeItemId"
                  :closed-execution-keys="closedExecutionKeys"
                  :conversation="conversation"
                  :debug="debug"
                  @download="emit('download', $event)"
                />
              </details>
            </li>
            <template v-else>
              <li
                v-for="(item, itemIndex) in group.items"
                :key="item.id"
                class="run-activity-item"
                :data-reading-id="item.id"
                :class="[
                  `run-activity-item--${item.kind}`,
                  {
                    'run-activity-item--compact':
                      item.phase === 'COMMENTARY' ||
                      Boolean(item.artifact) ||
                      Boolean(item.toolCall) ||
                      Boolean(item.serviceHistory),
                    'run-activity-item--file': Boolean(item.artifact),
                    'run-activity-item--service': Boolean(item.serviceHistory),
                  },
                ]"
                :data-message-kind="item.messageKind"
                :data-phase="item.phase"
                :data-turn-ref="
                  !conversation || debug ? item.execution?.turnRef : undefined
                "
                :data-attempt="
                  !conversation || debug ? item.execution?.attempt : undefined
                "
              >
                <span
                  v-if="!item.artifact && !compactServiceRow(item)"
                  class="run-activity-item__icon"
                  :class="{
                    'run-activity-item__icon--avatar': showAuthorAvatar(item),
                  }"
                  aria-hidden="true"
                >
                  <ChatAvatar
                    v-if="showAuthorAvatar(item)"
                    :kind="
                      item.kind === 'initiator'
                        ? 'user'
                        : (item.avatarKind ?? 'agent')
                    "
                    :entity-ref="item.avatarAgentRef"
                    :name="item.actor || $t('runs.platformActor')"
                    :image-url="
                      item.avatarAgentRef
                        ? chatAvatarUrl(item.avatarAgentRef)
                        : undefined
                    "
                  />
                  <component
                    :is="toolIcon(item)"
                    v-else-if="item.toolCall"
                    :size="17"
                  />
                  <UserRound
                    v-else-if="item.kind === 'initiator' || item.workMessage"
                    :size="17"
                  />
                  <MessageSquare
                    v-else-if="item.phase === 'COMMENTARY'"
                    :size="17"
                  />
                  <Bot v-else-if="item.kind === 'agent'" :size="17" />
                  <FileText v-else-if="item.artifact" :size="17" />
                  <CircleDot v-else :size="16" />
                </span>
                <article class="run-activity-item__content">
                  <header
                    v-if="!item.artifact && !compactServiceRow(item)"
                    class="chat-message-heading"
                  >
                    <div class="chat-message-heading__identity">
                      <strong>{{
                        item.toolCall
                          ? (item.toolResult?.activity?.label ??
                            toolLabel(item.toolCall))
                          : item.actor || $t("runs.platformActor")
                      }}</strong>
                      <span v-if="item.toolCall && item.actor">{{
                        item.actor
                      }}</span>
                      <span
                        v-if="
                          item.contextLabel && item.contextLabel !== item.actor
                        "
                        >{{ authorContext(item) }}</span
                      >
                      <span
                        v-if="item.phase && (!conversation || debug)"
                        class="run-transcript__phase"
                        >{{ $t(`runs.messagePhases.${item.phase}`) }}</span
                      >
                      <span
                        v-if="item.working"
                        class="run-transcript__work"
                        role="status"
                      >
                        {{ $t(activeProgressKey(item))
                        }}<span class="run-transcript__dots" aria-hidden="true"
                          ><i /><i /><i
                        /></span>
                      </span>
                      <StatusBadge
                        v-if="
                          visibleState(item.state, item.working) &&
                          !item.phase &&
                          !item.toolCall &&
                          !item.working
                        "
                        :state="item.state ?? ''"
                      />
                      <StatusBadge
                        v-if="
                          item.toolCall && visibleState(toolState(item), false)
                        "
                        :state="toolState(item)"
                        :tone="
                          completedWebTool(item.toolCall)
                            ? 'neutral'
                            : undefined
                        "
                        :label="
                          completedWebTool(item.toolCall)
                            ? $t('runs.nativeToolResults.COMPLETED')
                            : undefined
                        "
                      />
                    </div>
                    <time :datetime="item.occurredAt">{{
                      time(item.occurredAt)
                    }}</time>
                    <button
                      v-if="inputScopeForAnswer(item)"
                      class="button button--ghost run-transcript__model-input"
                      type="button"
                      @click="openModelInput(item)"
                    >
                      {{ $t("modelMeasurements.inputInspector.title") }}
                    </button>
                    <details
                      v-if="item.toolCall"
                      v-tool-height="item.toolResult?.refreshing"
                      @toggle="clearClosedHeight"
                      class="run-tool-event__details"
                    >
                      <summary
                        :aria-label="
                          $t('runs.toolDetailsFor', {
                            tool:
                              item.toolResult?.activity?.label ??
                              toolLabel(item.toolCall),
                          })
                        "
                      >
                        {{ $t("runs.toolDetails") }}
                      </summary>
                      <p v-if="item.toolResult?.refreshing" role="status">
                        {{ $t("runs.checkingToolDetails") }}
                      </p>
                      <div v-else class="run-tool-event__body">
                        <p v-if="managedTools.has(item.toolCall.tool)">
                          {{ $t("runs.toolTechnicalId") }}:
                          <code>{{ item.toolCall.tool }}</code>
                          <template
                            v-if="
                              integrationOperation(item.toolCall) &&
                              !item.toolCall.safeParameters.capability_key
                            "
                          >
                            · <code>{{ item.toolCall.capabilityRef }}</code>
                          </template>
                        </p>
                        <section>
                          <strong>{{ $t("runs.toolParameters") }}</strong>
                          <template v-if="nativeTools.has(item.toolCall.tool)">
                            <dl class="run-native-tool__fields">
                              <template
                                v-for="[key, value] in nativeParameters(
                                  item.toolCall,
                                  false,
                                )"
                                :key="key"
                              >
                                <dt>
                                  {{ $t(`runs.nativeToolFields.${key}`) }}
                                </dt>
                                <dd>
                                  <SafeStructuredData
                                    :depth="1"
                                    :value="nativeParameterValue(key, value)"
                                  />
                                </dd>
                              </template>
                            </dl>
                          </template>
                          <ToolActivityText
                            v-if="item.toolResult?.details?.request"
                            :value="item.toolResult.details.request"
                          />
                          <pre
                            v-else-if="item.toolResult?.activity"
                            class="run-tool-code"
                            tabindex="0"
                          ><code>{{ item.toolResult.activity.input || "—" }}</code></pre>
                          <pre
                            v-else-if="item.toolResult?.web"
                            class="run-tool-code"
                            tabindex="0"
                          ><code>{{item.toolResult.web.input||"—"}}</code></pre>
                          <dl
                            v-else-if="item.toolResult?.catalog"
                            class="run-native-tool__fields run-catalog__fields"
                          >
                            <dt>
                              {{
                                $t("runs.configurationCatalogActivity.request")
                              }}
                            </dt>
                            <dd>
                              {{
                                $t(
                                  `runs.configurationCatalogActivity.modes.${item.toolResult.catalog.request.mode}`,
                                )
                              }}
                            </dd>
                            <template
                              v-if="
                                item.toolResult.catalog.request.requested.length
                              "
                            >
                              <dt class="run-catalog__code-field">
                                {{
                                  $t(
                                    "runs.configurationCatalogActivity.requested",
                                  )
                                }}
                              </dt>
                              <dd class="run-catalog__code-field">
                                <pre
                                  class="run-tool-code"
                                  tabindex="0"
                                ><code>{{ item.toolResult.catalog.request.requested.join("\n") }}</code></pre>
                              </dd>
                            </template>
                            <template
                              v-if="
                                Object.keys(
                                  item.toolResult.catalog.request.details,
                                ).length
                              "
                            >
                              <dt class="run-catalog__code-field">
                                {{
                                  $t(
                                    "runs.configurationCatalogActivity.details",
                                  )
                                }}
                              </dt>
                              <dd class="run-catalog__code-field">
                                <pre
                                  class="run-tool-code"
                                  tabindex="0"
                                ><code>{{ formatToolCode(item.toolResult.catalog.request.details) }}</code></pre>
                              </dd>
                            </template>
                          </dl>
                          <pre
                            v-else
                            class="run-tool-code"
                            tabindex="0"
                          ><code>{{ formatToolCode(nativeTools.has(item.toolCall.tool) ? nativeOtherParameters(item.toolCall) : item.toolCall.safeParameters) }}</code></pre>
                        </section>
                        <section>
                          <strong>{{ $t("runs.toolResult") }}</strong>
                          <p v-if="nativeResultLabel(item.toolCall)">
                            {{ nativeResultLabel(item.toolCall) }}
                          </p>
                          <ToolActivityText
                            v-if="
                              item.toolResult?.searchSummary &&
                              item.toolResult.activity?.output
                            "
                            :value="item.toolResult.activity.output"
                            :copy-label="$t('runs.copySearchSummary')"
                          />
                          <details
                            v-if="
                              item.toolResult?.searchSummary &&
                              item.toolResult.details?.truncated &&
                              item.toolResult.details.output
                            "
                            class="run-native-tool__diagnostics"
                          >
                            <summary>
                              {{ $t("runs.toolResultFragment") }}
                            </summary>
                            <ToolActivityText
                              :value="item.toolResult.details.output"
                            />
                          </details>
                          <ToolActivityText
                            v-else-if="
                              item.toolResult?.details?.output &&
                              !pendingTextReview(item.toolCall)
                            "
                            :value="item.toolResult.details.output"
                          />
                          <small v-if="item.toolResult?.details?.size">{{
                            item.toolResult.details.size
                          }}</small>
                          <small v-if="item.toolResult?.details?.truncated">{{
                            $t("runs.toolResultTruncated")
                          }}</small>
                          <p
                            v-if="
                              item.toolCall.safeParameters
                                .activityRestricted === true
                            "
                          >
                            {{ $t("runs.toolDetailsRestricted") }}
                          </p>
                          <template v-else-if="item.toolResult?.activity">
                            <pre
                              v-if="
                                item.toolResult.activity.output &&
                                !item.toolResult.searchSummary
                              "
                              class="run-tool-code"
                              tabindex="0"
                            ><code>{{ item.toolResult.activity.output }}</code></pre>
                            <p
                              v-else-if="
                                !item.toolResult.activity.output &&
                                !nativeResultLabel(item.toolCall) &&
                                !item.toolResult.details?.output
                              "
                            >
                              {{ missingToolResult(item) }}
                            </p>
                          </template>
                          <p v-else-if="item.toolResult?.web?.output">
                            {{ item.toolResult.web.output }}
                          </p>
                          <template v-else-if="item.toolResult?.fileRead">
                            <p v-if="item.toolResult.fileRead.size === 0">
                              {{ $t("runs.fileReadEmpty") }}
                            </p>
                            <template v-else>
                              <p>
                                {{
                                  $t("runs.fileReadPage", {
                                    bytes: n(item.toolResult.fileRead.bytes),
                                    offset: n(item.toolResult.fileRead.offset),
                                  })
                                }}
                              </p>
                              <p>
                                {{
                                  $t(
                                    item.toolResult.fileRead.eof
                                      ? "runs.fileReadEnd"
                                      : "runs.fileReadMore",
                                  )
                                }}
                              </p>
                            </template>
                            <RunFileReadPreview
                              v-if="item.fileReadSource"
                              :key="item.fileReadSource.eventRef"
                              :run-ref="item.fileReadSource.runRef"
                              :event-ref="item.fileReadSource.eventRef"
                            />
                            <details class="run-native-tool__diagnostics">
                              <summary>
                                {{ $t("runs.fileReadReceipt") }}
                              </summary>
                              <pre
                                class="run-tool-code"
                                tabindex="0"
                              ><code>{{ item.toolResult.fileRead.details }}</code></pre>
                            </details>
                          </template>
                          <template v-else-if="item.toolResult?.catalog">
                            <p v-if="item.toolResult.catalog.status">
                              {{
                                $t(
                                  `runs.configurationCatalogActivity.states.${item.toolResult.catalog.status}`,
                                )
                              }}
                            </p>
                            <dl
                              v-if="item.toolResult.catalog.receipt"
                              class="run-native-tool__fields run-catalog__fields"
                            >
                              <dt>
                                {{
                                  $t(
                                    "runs.configurationCatalogActivity.available",
                                  )
                                }}
                              </dt>
                              <dd>
                                {{
                                  n(item.toolResult.catalog.receipt.available)
                                }}
                              </dd>
                              <template
                                v-if="
                                  item.toolResult.catalog.receipt.returned
                                    .length
                                "
                              >
                                <dt class="run-catalog__code-field">
                                  {{
                                    $t(
                                      "runs.configurationCatalogActivity.returned",
                                    )
                                  }}
                                </dt>
                                <dd class="run-catalog__code-field">
                                  <pre
                                    class="run-tool-code"
                                    tabindex="0"
                                  ><code>{{ item.toolResult.catalog.receipt.returned.join("\n") }}</code></pre>
                                </dd>
                              </template>
                            </dl>
                          </template>
                          <template v-else-if="item.toolResult?.response">
                            <pre
                              class="run-tool-code"
                              tabindex="0"
                            ><code>{{ item.toolResult.response.code }}</code></pre>
                            <small v-if="item.toolResult.response.truncated">{{
                              $t("runs.toolResultTruncated")
                            }}</small>
                          </template>
                          <SafeMarkdown
                            v-else-if="
                              item.toolResult?.metadata &&
                              !item.toolResult.details?.output
                            "
                            :content="item.toolResult.metadata"
                          />
                          <p
                            v-else-if="
                              !nativeResultLabel(item.toolCall) &&
                              !item.toolResult?.details?.output
                            "
                          >
                            {{ missingToolResult(item) }}
                          </p>
                          <small v-if="item.toolResult?.details?.masked">{{
                            $t("runs.toolValueMasked")
                          }}</small>
                          <small
                            v-else-if="
                              !item.toolResult?.details &&
                              item.toolCall.safeParameters
                                .activityRestricted !== true &&
                              item.toolCall.state === 'SUCCEEDED' &&
                              (item.toolResult?.web?.output ||
                                item.toolResult?.activity?.output)
                            "
                          >
                            {{ $t("runs.toolSummaryOnly") }}
                          </small>
                        </section>
                        <details
                          v-if="nativeTools.has(item.toolCall.tool)"
                          class="run-native-tool__diagnostics"
                        >
                          <summary>
                            {{ $t("runs.nativeToolDiagnostics") }}
                          </summary>
                          <dl class="run-native-tool__fields">
                            <dt>{{ $t("runs.toolTechnicalId") }}</dt>
                            <dd>
                              <code>{{ item.toolCall.tool }}</code>
                            </dd>
                            <template
                              v-for="[key, value] in nativeParameters(
                                item.toolCall,
                                true,
                              )"
                              :key="key"
                            >
                              <dt>{{ $t(`runs.nativeToolFields.${key}`) }}</dt>
                              <dd>
                                <SafeStructuredData :value="value" :depth="1" />
                              </dd>
                            </template>
                            <template v-if="nativeResultLabel(item.toolCall)">
                              <dt>{{ $t("runs.nativeToolResultCode") }}</dt>
                              <dd>
                                <code>{{ item.toolCall.safeResult }}</code>
                              </dd>
                            </template>
                          </dl>
                        </details>
                        <small
                          v-if="
                            item.toolCall.durationMs !== undefined &&
                            item.toolCall.state !== 'RUNNING'
                          "
                          >{{
                            $t("runs.toolDuration", {
                              duration: item.toolCall.durationMs,
                            })
                          }}</small
                        >
                      </div>
                    </details>
                  </header>
                  <small
                    v-if="
                      (!conversation || debug) &&
                      item.execution &&
                      !item.artifact &&
                      !item.phase &&
                      !item.toolCall &&
                      !item.serviceHistory
                    "
                    class="run-transcript__execution"
                    >{{
                      $t("runs.transcriptTurn", {
                        turn: item.execution.turnNumber,
                        attempt: item.execution.attempt,
                      })
                    }}</small
                  >
                  <component
                    :is="
                      !conversation && isWorkspaceReceipt(item)
                        ? 'details'
                        : 'div'
                    "
                    v-if="item.artifact"
                    :class="{ 'run-file-receipt': isWorkspaceReceipt(item) }"
                  >
                    <summary v-if="!conversation && isWorkspaceReceipt(item)">
                      {{ $t("runs.workspaceReceipt") }}
                    </summary>
                    <ResultFileCard
                      :artifact="item.artifact"
                      :folder="item.folder"
                      @preview-change="previewChange(item.id, $event)"
                      :chat="conversation"
                    />
                    <details
                      v-if="item.artifact && (!conversation || debug)"
                      class="run-file-event__details"
                    >
                      <summary>{{ $t("runs.toolDetails") }}</summary>
                      <p>
                        {{ item.actor || $t("runs.platformActor") }} ·
                        <time :datetime="item.occurredAt">{{
                          time(item.occurredAt)
                        }}</time>
                        · {{ item.artifact.mediaType }} · v{{
                          item.artifact.revision
                        }}
                      </p>
                      <small
                        v-if="item.execution && (!conversation || debug)"
                        >{{
                          $t("runs.transcriptTurn", {
                            turn: item.execution.turnNumber,
                            attempt: item.execution.attempt,
                          })
                        }}</small
                      >
                    </details>
                  </component>
                  <details v-if="item.workMessage" class="run-message-delivery">
                    <summary>
                      {{
                        $t("runs.delivery.recipients", {
                          count: item.workMessage.recipients.length,
                        })
                      }}
                      <span v-if="item.workMessage.recipients.length === 1">
                        ·
                        {{
                          $t(
                            `runs.delivery.states.${item.workMessage.recipients[0]?.state}`,
                          )
                        }}
                      </span>
                    </summary>
                    <ul>
                      <li
                        v-for="recipient in item.workMessage.recipients"
                        :key="recipient.sessionRef"
                      >
                        {{ labelRecipient?.(recipient) ?? recipient.title }} ·
                        {{ $t(`runs.delivery.states.${recipient.state}`) }}
                        <small
                          v-if="
                            recipient.reason && recipient.state === 'FAILED'
                          "
                        >
                          {{
                            $t(
                              `runs.delivery.reasons.${recipient.reason}`,
                              $t("runs.delivery.reasons.UNKNOWN"),
                            )
                          }}
                        </small>
                      </li>
                    </ul>
                    <button
                      v-if="
                        !supportReadOnly &&
                        item.workMessage.mine &&
                        !isExecutionControl(item.workMessage.mode) &&
                        pendingMessage(item.workMessage)
                      "
                      type="button"
                      class="button button--ghost"
                      :disabled="commandBusy"
                      @click="emit('cancelMessage', item.workMessage)"
                    >
                      {{ $t("runs.delivery.cancel") }}
                    </button>
                    <button
                      v-if="
                        !supportReadOnly &&
                        item.workMessage.mine &&
                        item.workMessage.text &&
                        item.workMessage.recipients.every(
                          (recipient) => recipient.state === 'CANCELLED',
                        )
                      "
                      type="button"
                      class="button button--ghost"
                      :disabled="commandBusy"
                      @click="emit('editMessage', item.workMessage)"
                    >
                      {{ $t("runs.delivery.edit") }}
                    </button>
                    <button
                      v-if="
                        !supportReadOnly &&
                        item.workMessage.mine &&
                        item.workMessage.recipients.some(
                          (recipient) =>
                            recipient.state === 'DELIVERED' &&
                            (!recipientScope ||
                              recipient.sessionRef === recipientScope),
                        )
                      "
                      type="button"
                      class="button button--ghost"
                      :disabled="commandBusy"
                      @click="emit('clarifyMessage', item.workMessage)"
                    >
                      {{ $t("runs.delivery.clarify") }}
                    </button>
                  </details>
                  <template v-if="item.toolCall">
                    <p
                      v-if="integrationToolAdmissionBlocked(item.toolCall)"
                      class="run-transcript__admission-blocked"
                    >
                      {{ $t("serverMessages.INTEGRATION_ADMISSION_BLOCKED") }}
                    </p>
                    <p
                      v-if="item.toolResult?.refreshing"
                      class="run-transcript__web"
                      aria-hidden="true"
                    >
                      &nbsp;
                    </p>
                    <p
                      v-else-if="workflowCatalogFailure(item.toolCall)"
                      class="run-transcript__web"
                    >
                      {{ workflowCatalogFailure(item.toolCall) }}
                    </p>
                    <p
                      v-else-if="item.toolResult?.activity?.summary"
                      class="run-transcript__web run-transcript__action"
                    >
                      {{ item.toolResult.activity.summary }}
                    </p>
                    <p
                      v-else-if="item.toolResult?.web"
                      class="run-transcript__web"
                    >
                      <span v-if="item.toolResult.web.input">{{
                        item.toolResult.web.input
                      }}</span>
                      <span v-if="item.toolResult.web.output">{{
                        item.toolResult.web.output
                      }}</span>
                    </p>
                    <SafeMarkdown
                      v-else-if="
                        !item.toolResult?.activity &&
                        !item.toolResult?.catalog &&
                        !item.toolResult?.response?.truncated &&
                        toolPreview(item.toolCall, item.working)
                      "
                      :content="toolPreview(item.toolCall, item.working) ?? ''"
                      class="run-transcript__preview"
                      preview
                    />
                  </template>
                  <template v-else>
                    <SafeMarkdown
                      v-if="collapsedMessage(item)"
                      :id="messageBodyId(sectionIndex, groupIndex, itemIndex)"
                      :content="item.summary ?? ''"
                      class="run-activity-item__message run-activity-item__message--collapsed"
                      preview
                      :class="{
                        'run-activity-item__message--commentary':
                          item.phase === 'COMMENTARY',
                      }"
                    />
                    <button
                      v-if="expandableMessage(item)"
                      type="button"
                      class="run-activity-item__expand"
                      :aria-controls="
                        messageBodyId(sectionIndex, groupIndex, itemIndex)
                      "
                      :aria-expanded="Boolean(expanded[item.id])"
                      @click="expanded[item.id] = !expanded[item.id]"
                    >
                      {{
                        $t(
                          expanded[item.id]
                            ? "runs.collapseMessage"
                            : "runs.expandMessage",
                        )
                      }}
                    </button>
                    <SafeMarkdown
                      v-if="showMessageSummary(item) && !collapsedMessage(item)"
                      :id="messageBodyId(sectionIndex, groupIndex, itemIndex)"
                      :content="item.summary ?? ''"
                      class="run-activity-item__message"
                    />
                    <details
                      v-if="item.affectedNodes"
                      class="run-transcript__failure-nodes"
                    >
                      <summary>
                        {{
                          $t("runs.affectedNodes", {
                            count: item.affectedNodes.length,
                          })
                        }}
                      </summary>
                      <ol>
                        <li v-for="node in item.affectedNodes" :key="node.ref">
                          {{
                            node.displayName ||
                            $t(`runs.nodeTypes.${node.type}`)
                          }}
                          <StatusBadge :state="node.state" />
                        </li>
                      </ol>
                    </details>
                    <div
                      v-if="item.requestFailures?.length"
                      class="model-request-failure"
                    >
                      <p
                        v-for="(request, index) in item.requestFailures"
                        :key="index"
                      >
                        <strong
                          >{{ t("modelMeasurements.failureTitle") }} ·
                          {{ t(`modelMeasurements.${request.phase}`) }}</strong
                        >
                        {{
                          t(
                            `modelMeasurements.failure.${request.failure ?? "UNKNOWN"}`,
                          )
                        }}
                        {{
                          request.started ? t("modelMeasurements.started") : ""
                        }}
                      </p>
                      <p>{{ t("modelMeasurements.reviewActions") }}</p>
                    </div>
                    <ChatMessageAttachments
                      v-if="item.inputFiles && artifactProjectRef"
                      :attachment-set-ref="item.inputFiles.attachmentSetRef"
                      :project-ref="artifactProjectRef"
                      :purpose="item.inputFiles.purpose"
                      expanded
                    />
                    <code v-if="debug && item.serviceFailureCode">{{
                      item.serviceFailureCode
                    }}</code>
                    <SafeMarkdown
                      v-if="
                        item.progress && !item.artifact && !item.serviceHistory
                      "
                      :content="item.progress"
                    />
                    <details
                      v-if="
                        (!conversation || debug) &&
                        (item.serviceHistory || item.completedServiceHistory)
                      "
                      class="run-transcript__service-history"
                    >
                      <summary>
                        {{
                          $t("runs.serviceProgress", {
                            count:
                              (
                                item.serviceHistory ??
                                item.completedServiceHistory
                              )?.length ?? 0,
                          })
                        }}
                      </summary>
                      <ol>
                        <li
                          v-for="step in item.serviceHistory ??
                          item.completedServiceHistory"
                          :key="step.id"
                        >
                          <time :datetime="step.occurredAt"
                            >{{ time(step.occurredAt)
                            }}<template v-if="step.sequence">
                              · #{{ step.sequence }}</template
                            ></time
                          >
                          <SafeMarkdown
                            v-if="step.summary"
                            :content="step.summary"
                          />
                          <SafeMarkdown
                            v-if="step.progress"
                            :content="step.progress"
                          />
                        </li>
                      </ol>
                      <small v-if="item.execution">{{
                        $t("runs.transcriptTurn", {
                          turn: item.execution.turnNumber,
                          attempt: item.execution.attempt,
                        })
                      }}</small>
                    </details>
                    <p v-if="item.messageKind === 'ARTIFACT' && !item.artifact">
                      {{ $t("runs.artifactUnavailable") }}
                    </p>
                  </template>
                  <ChatReplyCopy
                    v-if="
                      showMessageSummary(item) &&
                      !item.toolCall &&
                      (item.phase === 'FINAL' ||
                        item.phase === 'COMMENTARY' ||
                        item.messageKind === 'FINAL_MESSAGE' ||
                        item.messageKind === 'ASSISTANT_MESSAGE')
                    "
                    :markdown="item.summary ?? ''"
                  />
                </article>
              </li>
            </template>
          </template>
        </ol>
      </component>
    </template>
    <p
      v-if="!displayItems.length && !launchNotice"
      class="run-transcript__empty"
    >
      {{ $t("runs.noNodeActivity") }}
    </p>
    <button
      v-if="!following && !embedded"
      class="icon-button run-transcript__latest"
      :aria-label="$t('runs.jumpToLatestMessage')"
      :title="$t('runs.jumpToLatestMessage')"
      type="button"
      @click="latest"
    >
      <ArrowDown :size="18" aria-hidden="true" />
    </button>
  </section>
</template>

<style scoped>
.model-request-failure {
  border-inline-start: 2px solid currentColor;
  padding-inline-start: 0.65rem;
  margin-block: 0.5rem;
  overflow-wrap: anywhere;
}
.model-request-failure p {
  margin-block: 0.25rem;
}
.model-request-failure strong {
  display: block;
}
.run-tool-code {
  max-height: 16rem;
  padding: 8px;
  overflow: auto;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  background: var(--surface);
}
.run-transcript {
  overflow-anchor: none;
  position: relative;
  min-height: 0;
  overflow: auto;
  padding: 16px;
}
.run-transcript__launch-notice {
  position: sticky;
  top: 0;
  z-index: 1;
  background: var(--surface);
  padding-block: 4px;
  margin-bottom: 6px;
  font-size: 0.875rem;
  line-height: 1.4;
  overflow-wrap: anywhere;
}
.run-transcript--embedded {
  overflow: visible;
  padding: 0;
}
.run-activity-list {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 12px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.run-activity-item {
  display: grid;
  grid-template-columns: 28px minmax(0, 1fr);
  gap: 8px;
  width: min(86%, 760px);
  min-width: 0;
  justify-self: start;
}
.run-activity-item--initiator {
  grid-template-columns: minmax(0, 1fr) 28px;
  justify-self: end;
}
.run-activity-item--initiator > .run-activity-item__icon {
  grid-column: 2;
  grid-row: 1;
}
.run-activity-item--initiator > .run-activity-item__content {
  grid-column: 1;
  grid-row: 1;
}
.run-activity-item__icon {
  display: grid;
  width: 28px;
  height: 28px;
  place-items: center;
  border-radius: 50%;
  background: var(--panel);
  color: var(--muted);
}
.run-transcript--conversation
  .run-activity-item:has(.run-activity-item__icon--avatar) {
  grid-template-columns: auto minmax(0, 1fr);
  width: fit-content;
  max-width: min(94%, 760px);
  gap: 10px;
}
.run-transcript--conversation
  .run-activity-item--initiator:has(.run-activity-item__icon--avatar) {
  grid-template-columns: minmax(0, 1fr) auto;
}
.run-activity-item__icon--avatar {
  --chat-avatar-size: 32px;
  align-self: start;
  width: auto;
  height: auto;
  background: transparent;
}
.run-activity-item__content {
  min-width: 0;
  padding: 10px 12px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
  overflow-wrap: anywhere;
}
.run-activity-item--initiator > article {
  border-color: var(--accent);
  background: var(--accent-soft);
}
.run-transcript--conversation .run-activity-item--initiator {
  grid-template-columns: minmax(0, 1fr) auto;
  max-width: min(86%, 760px);
  justify-self: end;
}
.run-transcript--conversation .run-activity-item--initiator > article {
  grid-row: 1;
  grid-column: 1;
  border-color: color-mix(in srgb, var(--accent) 45%, var(--border));
  border-start-end-radius: 3px;
}
.run-transcript--conversation
  .run-activity-item--initiator
  > .run-activity-item__icon {
  grid-row: 1;
  grid-column: 2;
}
.run-transcript--conversation .run-activity-item--agent {
  max-width: min(92%, 760px);
}
.run-transcript--conversation
  .run-activity-item--agent:has(.run-activity-item__message table) {
  max-width: min(94%, 1040px);
}
.run-activity-item--agent > article {
  border-left: 3px solid var(--success);
}
.run-transcript--conversation .run-activity-item__content {
  padding: 8px 12px;
  font-size: 0.9rem;
  border-radius: 12px;
  box-shadow: 0 1px 3px rgb(0 0 0 / 5%);
}
.run-transcript--conversation .run-activity-item--agent > article {
  border-left: 1px solid var(--border);
  border-start-start-radius: 3px;
}
.run-transcript--conversation .chat-message-heading {
  font-size: 0.81rem;
}
.run-transcript--conversation
  .run-activity-item__message
  > :deep(:first-child) {
  margin-block-start: 3px;
}
.run-transcript--conversation .run-activity-item__message > :deep(:last-child) {
  margin-block-end: 0;
}
.run-message-delivery {
  margin-block: 4px;
  color: var(--muted);
  font-size: 0.78rem;
}
.run-transcript--conversation .run-transcript__tool-group > details > summary {
  margin: 0 0 0 42px;
  padding: 7px 12px;
  max-width: 718px;
  border-radius: 8px;
  border: 1px solid var(--border);
  background: var(--accent-soft);
  font-size: 0.82rem;
}
.run-activity-item--compact > article {
  padding: 6px 10px;
  font-size: 0.85rem;
}
.run-activity-item--file {
  grid-template-columns: minmax(0, 1fr);
}
.run-activity-item--service > article {
  grid-column: 2;
  border: 0;
  background: transparent;
}
.run-activity-item--compact :deep(p) {
  margin-block: 4px;
}
.run-transcript__work {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--muted);
  font-size: 0.8rem;
}
.run-transcript__dots {
  display: inline-flex;
  gap: 3px;
}
.run-transcript__dots i {
  width: 4px;
  height: 4px;
  border-radius: 50%;
  background: currentColor;
  animation: transcript-working 1.2s ease-in-out infinite;
}
.run-transcript__dots i:nth-child(2) {
  animation-delay: 0.15s;
}
.run-transcript__dots i:nth-child(3) {
  animation-delay: 0.3s;
}
@keyframes transcript-working {
  0%,
  80%,
  100% {
    opacity: 0.35;
  }
  40% {
    opacity: 1;
  }
}
@media (prefers-reduced-motion: reduce) {
  .run-transcript__dots i {
    animation: none;
    opacity: 0.7;
  }
}
.run-activity-item time {
  margin-left: auto;
}
.run-transcript__model-input {
  min-height: 24px;
  padding: 2px 6px;
  font-size: 0.75rem;
}
.run-activity-item time,
.run-transcript__phase,
.run-transcript__execution,
small {
  color: var(--muted);
  font-size: 0.75rem;
}
.run-activity-item__message--collapsed {
  display: -webkit-box;
  -webkit-line-clamp: 8;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.run-activity-item__message--commentary {
  -webkit-line-clamp: 3;
}
.run-transcript__web {
  display: grid;
  gap: 4px;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  min-width: 0;
  margin: 6px 0;
  font-size: 0.875rem;
}
.run-transcript__action {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.run-transcript__preview {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  margin-top: 4px;
}
.run-activity-item__expand {
  border: 0;
  padding: 4px 0;
  background: none;
  color: var(--accent);
  cursor: pointer;
}
.run-file-event {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto;
  align-items: center;
  gap: 10px;
}
.run-file-event__icon {
  color: var(--muted);
}
.run-file-event__body {
  min-width: 0;
}
.run-file-event__name {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.run-file-event__metadata {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-top: 2px;
}
.run-file-event__download {
  width: 34px;
  height: 34px;
  min-height: 34px;
  padding: 0;
  justify-self: end;
}
.run-file-event__details {
  margin-top: 2px;
  color: var(--muted);
  font-size: 0.75rem;
}
.run-file-receipt > summary {
  color: var(--muted);
  cursor: pointer;
  font-size: 0.8rem;
}
.run-file-receipt[open] > summary {
  margin-bottom: 6px;
}
.run-file-receipt > summary:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: 2px;
}
.run-file-event__details > summary:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: 2px;
}
.run-transcript__tool-group {
  padding: 4px 8px;
  background: var(--panel);
  border-radius: 6px;
}
.run-tool-event__details {
  min-width: 0;
  font-size: 0.75rem;
  color: var(--muted);
}
.run-tool-event__details > summary:focus-visible,
.run-native-tool__diagnostics > summary:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: 2px;
}
.run-tool-event__body {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 8px;
  padding: 8px;
  margin-top: 4px;
  border-radius: 6px;
  background: var(--panel);
  color: var(--text);
}
.run-tool-event__body > section > small {
  display: block;
  margin-block: 4px;
  color: var(--muted);
}
.run-native-tool__fields {
  display: grid;
  grid-template-columns: minmax(0, 0.45fr) minmax(0, 1fr);
  gap: 4px 12px;
  margin: 6px 0 0;
}
.run-native-tool__fields dt {
  color: var(--muted);
}
.run-native-tool__fields dd {
  min-width: 0;
  margin: 0;
  overflow-wrap: anywhere;
}
.run-catalog__fields {
  grid-template-columns: minmax(0, min(9rem, 50%)) minmax(0, 1fr);
}
.run-catalog__code-field {
  grid-column: 1 / -1;
}
.run-catalog__code-field pre {
  margin: 0;
}
.run-native-tool__diagnostics > summary {
  cursor: pointer;
  line-height: 32px;
}
.run-transcript__failure-nodes {
  margin-top: 6px;
  overflow-wrap: anywhere;
}
.run-transcript__failure-nodes ol,
.run-transcript__service-history ol {
  display: grid;
  gap: 4px;
  padding-left: 18px;
}
.run-transcript__service-history {
  margin-top: 4px;
  color: var(--muted);
  font-size: 0.75rem;
}
.run-transcript__tool-group {
  box-sizing: border-box;
  width: min(96%, 1180px);
  min-width: 0;
  justify-self: start;
  overflow-wrap: anywhere;
}
summary {
  cursor: pointer;
}
.run-transcript__tool-group > details > summary {
  margin-bottom: 8px;
}
.run-transcript__historical {
  margin-top: 16px;
  padding-top: 12px;
  border-top: 1px solid var(--border);
}
.run-transcript__notice,
.run-transcript__empty {
  color: var(--muted);
  font-size: 0.8rem;
}
.run-transcript__latest {
  position: sticky;
  bottom: 8px;
  display: grid;
  margin: -32px 0 0 auto;
  border: 1px solid var(--border);
  border-radius: 50%;
  color: var(--accent-strong);
  background: var(--surface);
  box-shadow: 0 2px 6px rgba(16, 22, 30, 0.12);
}
@media (max-width: 900px) {
  .run-transcript__latest {
    margin-top: -44px;
  }
}
@media (max-width: 720px) {
  .run-transcript:not(.run-transcript--embedded) {
    padding: 10px;
  }
  .run-activity-item {
    width: 94%;
  }
}
</style>
