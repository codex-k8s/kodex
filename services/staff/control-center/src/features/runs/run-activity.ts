import { preparationProgressKey } from "./runtime-text";
import {
  failureTransition,
  type AffectedNode,
  type FailureTransition,
} from "./run-failure-cascade";
import {
  validModelMeasurement,
  validModelRequestStatus,
} from "@/shared/api/model-measurement";
import type {
  Artifact,
  AttachmentSetPurpose,
  AssistantConversation,
  AssistantTurn,
  Run,
  RunEvent,
  RunNode,
  RunToolCall,
  WorkMessage,
} from "@/shared/api/generated/openapi/types.gen";
import { assertRunOwner } from "@/features/runs/run-owner";
import { isRedactedRunHistoryEvent } from "@/features/runs/run-history-event";
import { serverMessageKey } from "@/shared/ui/server-message";
import { serverTokenTranslations } from "@/shared/ui/server-message-catalog";

export type PresentedRunEvent = RunEvent & {
  displaySummary: string;
  displayProgress?: string;
};

export interface RunActivityItem {
  failureTransition?: FailureTransition;
  affectedNodes?: readonly AffectedNode[];
  graphFailure?: { runRef: string; version: number; code?: string };
  modelRequestStatus?: RunEvent["modelRequestStatus"];
  modelMeasurement?: RunEvent["modelMeasurement"];
  modelCostEstimate?: RunEvent["modelCostEstimate"];
  modelCostOccurredAt?: string;
  id: string;
  kind: "initiator" | "agent" | "tool" | "system";
  actor: string;
  avatarAgentRef?: string;
  avatarKind?: "kodex" | "agent";
  summary?: string;
  progress?: string;
  nodeRef?: string;
  contextLabel?: string;
  occurredAt: string;
  sequence?: number;
  state?: RunEvent["nodeState"] | RunEvent["runState"];
  messageKind?: RunEvent["messageKind"];
  toolCall?: RunEvent["toolCall"];
  fileReadSource?: { runRef: string; eventRef: string };
  artifactRef?: string;
  artifact?: Artifact;
  execution?: RunEvent["execution"];
  phase?: NonNullable<RunEvent["message"]>["phase"];
  messageOrigin?: NonNullable<RunEvent["message"]>["source"]["origin"];
  textReview?: {
    pair: string;
    decision: "APPROVE" | "REJECT" | "REQUEST_CHANGES";
    receipt: boolean;
    comment?: string;
  };
  revision?: number;
  historical: boolean;
  eventType?: RunEvent["type"];
  childInstruction?: boolean;
  preparationKey?: string;
  serviceProgressCode?:
    | "WORKLOAD_SCHEDULED"
    | "MODEL_REQUEST_RUNNING"
    | "MODEL_CONTEXT_COMPACTING"
    | "NATIVE_SESSION_RECOVERING";
  serviceCancellationCode?: RunEvent["serviceCode"];
  serviceFailureCode?: string;
  failedDelegation?: boolean;
  serviceCompletionCode?: "ROOT_PROCESS_COMPLETED";
  executionNodeType?: RunNode["type"];
  executionSafeErrorCode?: RunNode["safeErrorCode"];
  integrationInvocationRef?: string;
  integrationOutcome?: "SUCCEEDED" | "FAILED" | "NEEDS_ATTENTION";
  genericIntegrationFailure?: boolean;
  workMessage?: WorkMessage;
  inputSessionRef?: string;
  inputFiles?: {
    attachmentSetRef: string;
    purpose: AttachmentSetPurpose | readonly AttachmentSetPurpose[];
    sessionRef?: string;
  };
}

export interface TranscriptBookmark {
  id: string;
  top: number;
  details: boolean;
}

export interface RunChatReadingPosition {
  offset: number;
  limit: number;
  following: boolean;
  bookmark?: TranscriptBookmark;
  historyStartRef?: string;
}

// Сохранённая позиция никогда не определяет адрес запроса. Для чтения
// предыдущей части используем только актуальный состав работы с сервера.
export function missingReadingRoot(
  position: RunChatReadingPosition,
  roots: readonly string[],
  loaded: number,
): string | undefined {
  const ref = position.historyStartRef;
  if (!ref || position.following || !position.bookmark) return;
  const index = roots.indexOf(ref);
  if (index >= 0 && index < roots.length - loaded) return ref;
}

function decodeBookmark(value: unknown): TranscriptBookmark | undefined {
  if (!value || typeof value !== "object") return;
  const { id, top, details } = value as Partial<TranscriptBookmark>;
  if (
    typeof id === "string" &&
    id.length > 0 &&
    id.length <= 2048 &&
    typeof top === "number" &&
    Number.isFinite(top) &&
    typeof details === "boolean"
  )
    return { id, top, details };
}

export function decodeRunChatReadingPosition(
  value: unknown,
): RunChatReadingPosition {
  if (
    value &&
    typeof value === "object" &&
    "offset" in value &&
    "limit" in value &&
    "following" in value &&
    typeof value.offset === "number" &&
    Number.isFinite(value.offset) &&
    value.offset >= 0 &&
    typeof value.limit === "number" &&
    Number.isSafeInteger(value.limit) &&
    value.limit >= 50 &&
    typeof value.following === "boolean"
  ) {
    const bookmark =
      !value.following && "bookmark" in value && decodeBookmark(value.bookmark);
    const historyStartRef =
      bookmark &&
      "historyStartRef" in value &&
      typeof value.historyStartRef === "string" &&
      value.historyStartRef.length <= 256 &&
      value.historyStartRef;
    return {
      offset: value.offset,
      limit: value.limit,
      following: value.following,
      ...(bookmark ? { bookmark } : {}),
      ...(historyStartRef ? { historyStartRef } : {}),
    };
  }
  return { offset: 0, limit: 50, following: true };
}

const chatServiceTools = new Set([
  "propose_run_metadata",
  "delegate_agent",
  "get_execution_snapshot",
  "get_workspace_policy",
]);

export interface RunChatNotice {
  runRef: string;
  text: string;
  imageFailure?: Pick<Run, "version" | "attempt"> & { code: ImageFailureCode };
}

const imageFailureCodes = [
  "RUNTIME_IMAGE_PREPARATION_IMAGE_REJECTED",
  "RUNTIME_IMAGE_PREPARATION_NODE_CHANGED",
  "RUNTIME_RECIPE_REFRESH_FAILED",
] as const;
type ImageFailureCode = (typeof imageFailureCodes)[number];

export function isImageFailureCode(code?: string): code is ImageFailureCode {
  return imageFailureCodes.some((candidate) => candidate === code);
}

// HTTP уже может содержать перевод шлюза, тогда как поток передаёт ключ.
// Меняем только точную служебную сводку. Текст сотрудника остаётся авторским.
const imageFailureSummaries = new Map<string, ImageFailureCode>([
  [
    "Нода для запуска стала недоступна во время подготовки образа.",
    "RUNTIME_IMAGE_PREPARATION_NODE_CHANGED",
  ],
  [
    "The assigned node became unavailable while preparing the image.",
    "RUNTIME_IMAGE_PREPARATION_NODE_CHANGED",
  ],
  [
    "Образ не прошёл проверку перед запуском. Проверьте допуск образа в настройках окружения.",
    "RUNTIME_IMAGE_PREPARATION_IMAGE_REJECTED",
  ],
  [
    "The image failed its pre-execution check. Check the image admission status in the environment settings.",
    "RUNTIME_IMAGE_PREPARATION_IMAGE_REJECTED",
  ],
]);
for (const code of imageFailureCodes) {
  imageFailureSummaries.set(code, code);
  imageFailureSummaries.set(`i18n:${code}`, code);
  for (const text of serverTokenTranslations[code])
    imageFailureSummaries.set(text, code);
}

export function chatImageFailureCode(
  item: RunActivityItem,
): ImageFailureCode | undefined {
  const failure = item.graphFailure;
  if (!failure || !item.summary) return;
  const code = imageFailureSummaries.get(item.summary);
  if (
    (failure.code === undefined || failure.code === code) &&
    (item.executionSafeErrorCode === undefined ||
      item.executionSafeErrorCode === code)
  )
    return code;
}

// Один отказ до начала исполнения закрывает узел, корень и запуск.
// Приоритет у карточки сотрудника. До её загрузки сохраняем сводку корня.
export function distinctChatFailures<T extends RunActivityItem>(
  entries: T[],
): T[] {
  const items = entries.map((item) => {
    const code = chatImageFailureCode(item);
    return code ? { ...item, summary: `i18n:${code}` } : item;
  });
  const runs = new Set<string>();
  const attempts = new Set<string>();
  const runKey = (item: T) =>
    JSON.stringify([
      item.graphFailure?.runRef,
      item.graphFailure?.version,
      item.graphFailure?.code,
      item.summary,
    ]);
  const attemptKey = (item: T) =>
    JSON.stringify([
      runKey(item),
      item.execution?.sessionRef,
      item.execution?.turnRef,
      item.execution?.attempt,
      item.executionSafeErrorCode,
    ]);
  for (const item of items) {
    if (
      !item.graphFailure ||
      !item.summary ||
      !item.execution ||
      item.execution.runRef !== item.graphFailure.runRef
    )
      continue;
    const imageFailure =
      isImageFailureCode(item.executionSafeErrorCode) &&
      item.summary === `i18n:${item.executionSafeErrorCode}`;
    if (
      item.executionNodeType === "AGENT_EXECUTION" &&
      (item.executionSafeErrorCode === "RUNTIME_INPUT_INVALID" || imageFailure)
    ) {
      runs.add(runKey(item));
      attempts.add(attemptKey(item));
    } else if (item.executionNodeType === "ROOT_PROCESS" && imageFailure)
      runs.add(runKey(item));
  }
  if (!runs.size) return items;
  return items.filter((item) => {
    if (!item.graphFailure) return true;
    if (item.eventType === "RUN_STATE_CHANGED") return !runs.has(runKey(item));
    return (
      item.executionNodeType !== "ROOT_PROCESS" ||
      item.execution?.runRef !== item.graphFailure.runRef ||
      !attempts.has(attemptKey(item))
    );
  });
}

export function workflowResultReceipt(item: RunActivityItem): boolean {
  if (
    item.kind !== "agent" ||
    item.phase !== "FINAL" ||
    item.messageKind !== "FINAL_MESSAGE" ||
    !item.summary?.trimStart().startsWith("{") ||
    item.artifact ||
    item.artifactRef ||
    item.toolCall ||
    item.state === "FAILED" ||
    item.state === "CANCELLED"
  )
    return false;
  try {
    const value: unknown = JSON.parse(item.summary);
    return (
      !!value &&
      typeof value === "object" &&
      Object.keys(value).length === 2 &&
      "schema" in value &&
      value.schema === "kodex.workflow-result.v1" &&
      "results" in value &&
      Array.isArray(value.results) &&
      value.results.length > 0 &&
      value.results.every(
        (entry: unknown) =>
          !!entry &&
          typeof entry === "object" &&
          "key" in entry &&
          typeof entry.key === "string" &&
          "source" in entry &&
          !!entry.source &&
          typeof entry.source === "object" &&
          "kind" in entry.source &&
          typeof entry.source.kind === "string",
      )
    );
  } catch {
    return false;
  }
}

export function ordinaryChatItem(item: RunActivityItem): boolean {
  if (item.modelMeasurement || item.modelRequestStatus || item.childInstruction)
    return false;
  if (item.eventType === "CALLBACK_DELIVERED" || item.failedDelegation)
    return true;
  if (
    (item.eventType === "DELEGATION_CREATED" &&
      item.messageKind === "USER_MESSAGE") ||
    (item.eventType === "TOOL_CALL_RECORDED" &&
      !item.phase &&
      item.toolCall?.state === "SUCCEEDED" &&
      !item.toolCall.safeParameters.userActivity &&
      item.toolCall.safeParameters.activityRefreshing !== true &&
      chatServiceTools.has(item.toolCall.tool))
  )
    return false;
  if (
    item.phase ||
    item.artifactRef ||
    item.artifact ||
    item.toolCall ||
    item.kind === "initiator" ||
    item.kind === "agent"
  )
    return true;
  return (
    item.state === "FAILED" ||
    item.state === "CANCELLED" ||
    item.state === "WAITING_HUMAN" ||
    item.messageKind === "INCIDENT" ||
    item.messageKind === "OWNER_GATE"
  );
}

// Только exact машинная квитанция успешной подготовки плана, не его описание.
export function isAssistantPlanToolReceipt(
  tool: NonNullable<RunActivityItem["toolCall"]>,
): boolean {
  return (
    tool.state === "SUCCEEDED" &&
    tool.tool === "propose_configuration_plan" &&
    /^propose_configuration_plan:pln_[A-Za-z0-9_-]{8,124}$/.test(
      tool.safeResult,
    )
  );
}

// Только каноническая безопасная квитанция; произвольный результат не скрывается.
export function isSuccessfulIntegrationToolReceipt(
  tool: NonNullable<RunActivityItem["toolCall"]>,
): boolean {
  return Boolean(successfulIntegrationInvocationRef(tool));
}

function successfulIntegrationInvocationRef(
  tool: NonNullable<RunActivityItem["toolCall"]>,
): string | undefined {
  const receipt = integrationToolReceipt(tool);
  return receipt?.state === "SUCCEEDED" ? receipt.invocationRef : undefined;
}

function failedIntegrationInvocationRef(
  tool: NonNullable<RunActivityItem["toolCall"]>,
): string | undefined {
  const receipt = integrationToolReceipt(tool);
  return receipt?.state === "FAILED" ? receipt.invocationRef : undefined;
}

function genericIntegrationFailureSummary(value: string | undefined): boolean {
  return (
    value === "i18n:INTEGRATION_ACTION_FAILED" ||
    serverTokenTranslations.INTEGRATION_ACTION_FAILED.some(
      (translation) => translation === value,
    )
  );
}

// Привязка к вызову уже проверена. Сводка определяет только вид результата.
function integrationOutcome(
  summary: string,
): RunActivityItem["integrationOutcome"] {
  for (const [code, state] of [
    ["INTEGRATION_ACTION_SUCCEEDED", "SUCCEEDED"],
    ["INTEGRATION_ACTION_FAILED", "FAILED"],
    ["INTEGRATION_NOT_STARTED", "FAILED"],
    ["INTEGRATION_ACTION_OUTCOME_UNKNOWN", "NEEDS_ATTENTION"],
  ] as const) {
    if (
      summary === `i18n:${code}` ||
      serverTokenTranslations[code].some((text) => text === summary)
    )
      return state;
  }
}

type IntegrationReceiptState =
  | "SUCCEEDED"
  | "FAILED"
  | "REJECTED"
  | "CANCELLED"
  | "WAITING_APPROVAL"
  | "UNKNOWN_OUTCOME"
  | "READY";

// Состояние отображения не заменяет исходное состояние вызова в аудите.
export function integrationToolPresentationState(
  tool: NonNullable<RunActivityItem["toolCall"]>,
):
  | "SUCCEEDED"
  | "FAILED"
  | "REJECTED"
  | "CANCELLED"
  | "WAITING_HUMAN"
  | "NEEDS_ATTENTION"
  | undefined {
  const receipt = integrationToolReceipt(tool);
  if (
    receipt?.admissionBlocked &&
    ["READY", "UNKNOWN_OUTCOME"].includes(receipt.state)
  )
    return "NEEDS_ATTENTION";
  if (receipt?.state === "READY") return undefined;
  if (receipt?.state === "WAITING_APPROVAL") return "WAITING_HUMAN";
  if (receipt?.state === "UNKNOWN_OUTCOME") return "NEEDS_ATTENTION";
  return receipt?.state;
}

// Причина берётся только из exact owner receipt, не из произвольного текста модели.
export function integrationToolAdmissionBlocked(
  tool: NonNullable<RunActivityItem["toolCall"]>,
): boolean {
  return integrationToolReceipt(tool)?.admissionBlocked === true;
}

function integrationToolReceipt(
  tool: NonNullable<RunActivityItem["toolCall"]>,
):
  | {
      invocationRef: string;
      state: IntegrationReceiptState;
      admissionBlocked: boolean;
    }
  | undefined {
  if (
    tool.state !== "SUCCEEDED" ||
    tool.safeResult.length > 512 ||
    ![
      "invoke_integration",
      "context7_resolve_library_id",
      "context7_query_docs",
    ].includes(tool.tool)
  )
    return undefined;
  try {
    const value: unknown = JSON.parse(tool.safeResult);
    if (!value || typeof value !== "object" || Array.isArray(value))
      return undefined;
    const receipt = value as Record<string, unknown>;
    const blocked = receipt.admissionBlocked === true;
    const validMarker = blocked
      ? receipt.admissionBlockReason === "CURRENT_ADMISSION_DENIED" &&
        ["READY", "UNKNOWN_OUTCOME", "FAILED", "CANCELLED"].includes(
          String(receipt.state),
        )
      : !Object.hasOwn(receipt, "admissionBlocked") &&
        !Object.hasOwn(receipt, "admissionBlockReason");
    const valid =
      validMarker &&
      receipt.version === 1 &&
      typeof receipt.state === "string" &&
      [
        "SUCCEEDED",
        "FAILED",
        "REJECTED",
        "CANCELLED",
        "WAITING_APPROVAL",
        "UNKNOWN_OUTCOME",
        "READY",
      ].includes(receipt.state) &&
      (receipt.state !== "READY" || blocked) &&
      typeof receipt.invocationRef === "string" &&
      /^inv_[A-Za-z0-9_-]{8,124}$/.test(receipt.invocationRef) &&
      typeof receipt.inputSHA256 === "string" &&
      /^[a-f0-9]{64}$/.test(receipt.inputSHA256) &&
      tool.safeResult ===
        JSON.stringify({
          version: 1,
          invocationRef: receipt.invocationRef,
          state: receipt.state,
          inputSHA256: receipt.inputSHA256,
          ...(blocked
            ? {
                admissionBlocked: true,
                admissionBlockReason: "CURRENT_ADMISSION_DENIED",
              }
            : {}),
        });
    return valid
      ? {
          invocationRef: String(receipt.invocationRef),
          state: receipt.state as IntegrationReceiptState,
          admissionBlocked: blocked,
        }
      : undefined;
  } catch {
    return undefined;
  }
}

interface ActivityContext {
  initiator?: string;
  target?: string;
  platform?: string;
  nodes?: readonly RunNode[];
  graphRootRunRef?: string;
}

export function isTranscriptNearBottom(position: {
  scrollHeight: number;
  clientHeight: number;
  scrollTop: number;
}): boolean {
  return (
    position.scrollHeight - position.clientHeight - position.scrollTop <= 96
  );
}

// Привязка берётся только из опубликованного события, не из текущего графа.
export function executionKey(
  execution: RunEvent["execution"],
): string | undefined {
  if (
    !execution ||
    !execution.runRef ||
    !execution.nodeRef ||
    !execution.sessionRef ||
    !execution.turnRef ||
    !Number.isSafeInteger(execution.turnNumber) ||
    execution.turnNumber < 1 ||
    !Number.isSafeInteger(execution.attempt) ||
    execution.attempt < 1
  )
    return undefined;
  return JSON.stringify([
    execution.runRef,
    execution.nodeRef,
    execution.sessionRef,
    execution.turnRef,
    execution.turnNumber,
    execution.attempt,
  ]);
}

// Root stream связывает child execution только через авторитетный owner graph.
export function isGraphChildExecutionBound(
  event: RunEvent,
  context: ActivityContext,
): boolean {
  const candidates = context.nodes?.filter(
    (node) => node.ref === event.execution?.nodeRef,
  );
  const node = candidates?.[0];
  return Boolean(
    executionKey(event.execution) &&
    context.graphRootRunRef &&
    event.runRef === context.graphRootRunRef &&
    event.execution?.runRef !== context.graphRootRunRef &&
    candidates?.length === 1 &&
    node?.type === "AGENT_EXECUTION" &&
    node.runRef === event.execution?.runRef &&
    node.turnRef === event.execution.turnRef &&
    node.attempt === event.execution.attempt &&
    context.nodes?.some((parent) => parent.childRunRefs.includes(node.runRef)),
  );
}

// Незавершённый вызов может прийти до публикации результата и параметров.
function transcriptToolCall(
  tool: Omit<RunToolCall, "safeResult" | "safeParameters"> & {
    safeResult?: string;
    safeParameters?: Record<string, unknown>;
  },
): RunToolCall {
  return {
    ...tool,
    safeResult: tool.safeResult ?? "",
    safeParameters: tool.safeParameters ?? {},
  };
}

// Для возврата решения в чат сервис создаёт отдельный пользовательский ход.
// Обычный текст, даже дословно повторяющий служебное сообщение, не доказывает эту связь.
function textReviewPresentation(
  event: RunEvent,
): RunActivityItem["textReview"] {
  const { gate, execution, node, message } = event;
  const decision = gate?.decision;
  if (
    !gate?.ref ||
    event.gateRef !== gate.ref ||
    gate.runRef !== event.runRef ||
    event.run.ref !== event.runRef ||
    !Number.isSafeInteger(gate.version) ||
    gate.version < 1 ||
    !(
      (decision === "APPROVE" && gate.state === "APPROVED") ||
      (decision === "REJECT" && gate.state === "REJECTED") ||
      (decision === "REQUEST_CHANGES" && gate.state === "CHANGES_REQUESTED")
    )
  )
    return;
  const pair = JSON.stringify([event.runRef, gate.ref, gate.version, decision]);
  if (
    event.type === "OWNER_GATE_RESOLVED" &&
    event.messageKind === "OWNER_GATE" &&
    !message
  )
    return { pair, decision, receipt: true };
  if (
    event.type !== "TURN_QUEUED" ||
    !gate.textReview ||
    event.actor?.kind !== "USER" ||
    event.messageKind !== "USER_MESSAGE" ||
    message?.phase !== "USER" ||
    message.source.origin !== "ORDINARY" ||
    !executionKey(execution) ||
    !execution ||
    execution.runRef !== event.runRef ||
    node?.type !== "AGENT_EXECUTION" ||
    node.ref !== event.nodeRef ||
    node.ref !== execution.nodeRef ||
    node.runRef !== execution.runRef ||
    node.turnRef !== execution.turnRef ||
    message.ref !== execution.turnRef
  )
    return;
  return { pair, decision, receipt: false, comment: gate.decisionComment };
}

// После ответа модели сервер ещё может отклонить публикацию или отменить ход.
function collapsibleFinal(event: RunEvent) {
  return (
    event.type !== "CALLBACK_DELIVERED" &&
    !event.message &&
    event.messageKind === "FINAL_MESSAGE" &&
    ![event.nodeState, event.runState].some(
      (state) => state === "FAILED" || state === "CANCELLED",
    )
  );
}

export function buildRunTranscriptItems(
  events: readonly RunEvent[],
  context: ActivityContext = {},
): RunActivityItem[] {
  const nodes = new Map(context.nodes?.map((node) => [node.ref, node]));
  const items: RunActivityItem[] = [];
  const revisions = new Map<string, number>();
  const positionByKey = new Map<string, number>();
  const pending = new Map<
    string,
    { item: RunActivityItem; sequence: number } | null
  >();
  // Полный ответ и оценка приходят разными событиями одного выполнения.
  // При свёртке итога сохраняем цену и время расчёта отдельно от времени ответа.
  const finalScopes = new Set<string>();
  const completedCosts = new Map<string, RunEvent>();
  for (const event of events) {
    if (event.message?.phase !== "FINAL" && !event.modelCostEstimate) continue;
    const scope = executionKey(event.execution);
    if (!scope || isRedactedRunHistoryEvent(event)) continue;
    if (publishedRunMessage(event)?.phase === "FINAL") finalScopes.add(scope);
    if (
      event.type === "TURN_COMPLETED" &&
      event.modelCostEstimate &&
      event.runRef === event.run.ref &&
      event.nodeRef === event.execution?.nodeRef &&
      collapsibleFinal(event)
    )
      completedCosts.set(scope, event);
  }
  for (const event of [...events].sort(
    (left, right) =>
      left.sequence - right.sequence || left.ref.localeCompare(right.ref),
  )) {
    if (isRedactedRunHistoryEvent(event)) continue;
    const failureCode = event.serviceCode;
    const failedDelegation =
      event.type === "CALLBACK_DELIVERED" &&
      event.messageKind === "FINAL_MESSAGE" &&
      !event.message &&
      !event.toolCall &&
      (failureCode === "CHILD_AGENT_FAILED_RETRYABLE" ||
        failureCode === "CHILD_AGENT_FAILED_REVIEW");
    const scope = executionKey(event.execution);
    if (
      scope &&
      !failedDelegation &&
      collapsibleFinal(event) &&
      finalScopes.has(scope)
    )
      continue;
    const message = publishedRunMessage(event);
    let costReceipt =
      scope && event.type === "TURN_COMPLETED" ? event : undefined;
    if (scope && message?.phase === "FINAL") {
      const completed = completedCosts.get(scope);
      if (
        completed &&
        completed.runRef === event.runRef &&
        completed.nodeRef === event.nodeRef &&
        event.run.ref === event.runRef
      )
        costReceipt = completed;
    }
    const callback = message?.source.origin === "CALLBACK_CONTINUATION";
    const tool =
      scope &&
      event.toolCall &&
      event.toolCall.ref &&
      typeof event.toolCall.revision === "number" &&
      Number.isSafeInteger(event.toolCall.revision) &&
      event.toolCall.revision >= 1
        ? transcriptToolCall(event.toolCall)
        : undefined;
    // USER обозначает входное задание, а сторону сообщения задаёт его автор.
    const kind: RunActivityItem["kind"] = tool
      ? "tool"
      : callback
        ? "agent"
        : message?.phase === "USER" && event.actor?.kind === "USER"
          ? "initiator"
          : message &&
              (message.phase !== "USER" ||
                event.actor?.kind === "AGENT" ||
                event.actor?.kind === "SYSTEM_ASSISTANT")
            ? "agent"
            : "system";
    const revision = tool?.revision ?? message?.revision;
    const key =
      scope && revision !== undefined
        ? JSON.stringify([
            scope,
            tool ? "tool" : "message",
            tool?.ref ?? message?.ref,
          ])
        : undefined;
    const previousPosition = key ? positionByKey.get(key) : undefined;
    if (key && revision !== undefined && revision <= (revisions.get(key) ?? 0))
      continue;
    const previous =
      previousPosition !== undefined ? items[previousPosition] : undefined;
    const presented = event as Partial<PresentedRunEvent>;
    // Квитанция относится к доставке. Её узел — получатель, чей прежний ход
    // мог быть отменён при возврате исполнителю на доработку.
    const state =
      event.type === "CALLBACK_DELIVERED"
        ? undefined
        : (event.nodeState ?? event.runState);
    // Привязка повторного подтверждения не выводится из текста или aggregateRef.
    const graphExecutionNodes = context.nodes?.filter(
      (node) => node.ref === event.execution?.nodeRef,
    );
    const graphExecutionNode = graphExecutionNodes?.[0];
    // Root stream хранит события дочернего run: lineage берётся из owner graph.
    const graphChildBound = isGraphChildExecutionBound(event, context);
    const integrationBound = Boolean(
      scope &&
      event.execution &&
      (event.runRef === event.execution.runRef || graphChildBound) &&
      event.nodeRef === event.execution.nodeRef &&
      event.run.ref === event.runRef &&
      Number.isSafeInteger(event.run.version) &&
      event.run.version >= 1,
    );
    const executionNode = event.node ?? graphExecutionNode;
    const executionNodeBound = Boolean(
      scope &&
      event.execution &&
      (event.runRef === event.execution.runRef || graphChildBound) &&
      event.nodeRef === event.execution.nodeRef &&
      event.run.ref === event.runRef &&
      Number.isSafeInteger(event.run.version) &&
      event.run.version >= 1 &&
      executionNode?.ref === event.execution.nodeRef &&
      executionNode.runRef === event.execution.runRef &&
      executionNode.turnRef === event.execution.turnRef &&
      executionNode.attempt === event.execution.attempt,
    );
    const receipt =
      integrationBound && tool ? integrationToolReceipt(tool) : undefined;
    const completion =
      integrationBound &&
      event.type === "TURN_PROGRESS" &&
      event.messageKind === "INTERMEDIATE_MESSAGE" &&
      !event.message &&
      !event.progress?.trim() &&
      !event.toolCall &&
      !event.artifact &&
      !event.artifactRef &&
      !event.gate &&
      !event.gateRef &&
      !event.edge &&
      !event.edgeRef &&
      !event.incident;
    const item: RunActivityItem = {
      id: previous?.id ?? key ?? event.ref,
      kind,
      avatarKind:
        event.actor?.kind === "SYSTEM_ASSISTANT" ? "kodex" : undefined,
      avatarAgentRef:
        event.actor?.kind === "AGENT" ||
        event.actor?.kind === "SYSTEM_ASSISTANT"
          ? event.actor.ref
          : undefined,
      actor:
        event.actor?.name ??
        (kind === "initiator"
          ? context.initiator
          : scope
            ? (nodes.get(event.execution?.nodeRef ?? "")?.displayName ??
              context.target)
            : undefined) ??
        context.platform ??
        "",
      failedDelegation: failedDelegation || undefined,
      summary: failedDelegation
        ? `i18n:${failureCode}`
        : callback
          ? "i18n:CALLBACK_CONTINUATION_PUBLIC"
          : event.message
            ? message?.text
            : (presented.displaySummary ?? event.summary),
      progress: message
        ? undefined
        : event.message
          ? undefined
          : (presented.displayProgress ?? event.progress),
      nodeRef:
        scope && event.messageKind !== "OWNER_GATE"
          ? event.execution?.nodeRef
          : undefined,
      occurredAt: previous?.occurredAt ?? event.occurredAt,
      sequence: previous?.sequence ?? event.sequence,
      state,
      messageKind: callback ? "INTERMEDIATE_MESSAGE" : event.messageKind,
      toolCall: tool,
      fileReadSource:
        tool?.tool === "read_file" &&
        tool.state === "SUCCEEDED" &&
        event.type === "TOOL_CALL_RECORDED"
          ? { runRef: event.runRef, eventRef: event.ref }
          : undefined,
      modelRequestStatus:
        scope &&
        event.type === "TURN_PROGRESS" &&
        !event.message &&
        !event.toolCall &&
        !event.modelMeasurement &&
        validModelRequestStatus(event.modelRequestStatus)
          ? event.modelRequestStatus
          : undefined,
      modelMeasurement:
        scope &&
        event.modelMeasurement &&
        validModelMeasurement(event.modelMeasurement)
          ? event.modelMeasurement
          : undefined,
      modelCostEstimate: costReceipt?.modelCostEstimate,
      modelCostOccurredAt: costReceipt?.modelCostEstimate
        ? costReceipt.occurredAt
        : undefined,
      artifactRef: event.artifactRef,
      artifact: event.artifact,
      execution: scope ? event.execution : undefined,
      phase: callback ? undefined : message?.phase,
      messageOrigin: message?.source.origin,
      textReview:
        !event.message || message ? textReviewPresentation(event) : undefined,
      revision,
      historical: !scope,
      eventType: event.type,
      failureTransition: failureTransition(event),
      childInstruction:
        event.actor?.kind === "AGENT" &&
        event.messageKind === "USER_MESSAGE" &&
        message?.phase === "USER" &&
        !!event.execution &&
        event.execution.runRef !== event.runRef,
      graphFailure:
        event.runState === "FAILED" &&
        event.messageKind === "STATE" &&
        event.run.ref === event.runRef &&
        Number.isSafeInteger(event.run.version) &&
        event.run.version >= 1 &&
        !event.message &&
        !event.toolCall &&
        !event.gateRef &&
        !event.artifactRef &&
        !event.artifact &&
        !event.gate &&
        !event.progress &&
        ((event.type === "RUN_STATE_CHANGED" &&
          !event.nodeRef &&
          !event.execution) ||
          (event.type === "NODE_STATE_CHANGED" &&
            event.nodeState === "FAILED" &&
            executionNodeBound))
          ? {
              runRef: event.runRef,
              version: event.run.version,
              code: event.run.safeErrorCode,
            }
          : undefined,
      preparationKey:
        !event.message &&
        !tool &&
        !event.artifact &&
        serviceProgressEvents.has(event.type)
          ? (preparationProgressKey(event.summary) ??
            preparationProgressKey(event.progress))
          : undefined,
      serviceProgressCode:
        transcriptServiceProgressCode(event.summary) ??
        transcriptServiceProgressCode(event.progress),
      serviceCancellationCode: transcriptServiceCancellationCode(
        event.serviceCode,
      ),
      // В displaySummary код уже может быть обёрнут как Markdown или заменён
      // названием состояния. Берём точный код только из служебного итога.
      serviceFailureCode:
        !event.message &&
        !event.toolCall &&
        serviceTerminalEvents.has(event.type) &&
        (event.messageKind === "STATE" || event.messageKind === "FINAL_MESSAGE")
          ? failureSummaryCode(event.summary, state)
          : undefined,
      executionNodeType: executionNodeBound ? executionNode?.type : undefined,
      executionSafeErrorCode: executionNodeBound
        ? executionNode?.safeErrorCode
        : undefined,
      serviceCompletionCode:
        executionNodeBound &&
        executionNode?.type === "ROOT_PROCESS" &&
        event.type === "NODE_STATE_CHANGED" &&
        event.messageKind === "STATE" &&
        event.serviceCode === "ROOT_PROCESS_COMPLETED" &&
        event.nodeState === executionNode.state &&
        ["SUCCEEDED", "FAILED", "CANCELLED"].includes(event.nodeState ?? "") &&
        !event.message &&
        !event.toolCall &&
        !event.artifact &&
        !event.artifactRef &&
        !event.gate &&
        !event.gateRef &&
        !event.edge &&
        !event.edgeRef &&
        !event.incident &&
        !event.progress?.trim()
          ? "ROOT_PROCESS_COMPLETED"
          : undefined,
      integrationInvocationRef: integrationBound
        ? tool
          ? receipt?.state === "SUCCEEDED" || receipt?.state === "FAILED"
            ? receipt.invocationRef
            : undefined
          : !event.message && !event.progress?.trim()
            ? event.integrationInvocationRef
            : undefined
        : undefined,
      genericIntegrationFailure:
        completion &&
        event.runState === "RUNNING" &&
        event.nodeState === "RUNNING" &&
        genericIntegrationFailureSummary(event.summary),
    };
    // Уведомление о результате может прийти уже после остановки Pod.
    // Обновляем только представление, сохраняя первоначальную квитанцию и событие.
    if (
      (receipt?.state === "WAITING_APPROVAL" ||
        receipt?.state === "UNKNOWN_OUTCOME" ||
        completion) &&
      Number.isSafeInteger(event.sequence) &&
      event.sequence > 0
    ) {
      const id = JSON.stringify([
        event.runRef,
        scope,
        receipt?.invocationRef ?? event.integrationInvocationRef,
      ]);
      if (
        receipt &&
        tool &&
        event.type === "TOOL_CALL_RECORDED" &&
        event.messageKind === "TOOL_CALL" &&
        (tool.revision ?? 0) >= 2 &&
        !event.message
      ) {
        if (receipt.state === "UNKNOWN_OUTCOME")
          item.integrationOutcome = "NEEDS_ATTENTION";
        pending.set(
          id,
          pending.has(id) ? null : { item, sequence: event.sequence },
        );
      } else if (completion && item.integrationInvocationRef) {
        const waiting = pending.get(id);
        if (waiting && waiting.sequence < event.sequence) {
          const state = integrationOutcome(event.summary);
          if (state) {
            const previousOutcome = waiting.item.integrationOutcome;
            if (
              previousOutcome &&
              previousOutcome !== "NEEDS_ATTENTION" &&
              previousOutcome !== state
            ) {
              delete waiting.item.integrationOutcome;
              pending.set(id, null);
            } else waiting.item.integrationOutcome = state;
          }
        }
      }
    }
    if (previousPosition !== undefined) items[previousPosition] = item;
    else {
      if (key) positionByKey.set(key, items.length);
      items.push(item);
    }
    if (key && revision !== undefined) revisions.set(key, revision);
  }
  return items.sort(
    (left, right) =>
      Number(left.historical) - Number(right.historical) ||
      // Номера ходов и sequence разных сессий не задают общую хронологию.
      Date.parse(left.occurredAt) - Date.parse(right.occurredAt) ||
      (left.sequence ?? 0) - (right.sequence ?? 0) ||
      left.id.localeCompare(right.id),
  );
}

export function publishedRunMessage(event: RunEvent): RunEvent["message"] {
  const message = event.message;
  if (!message) return undefined;
  const byteLength = new TextEncoder().encode(message.text).length;
  const withinBudget =
    message.phase === "USER"
      ? Array.from(message.text).length <= 100000 && byteLength <= 400000
      : byteLength <= 65536;
  return executionKey(event.execution) &&
    message.ref &&
    Number.isSafeInteger(message.revision) &&
    message.revision >= 1 &&
    ["USER", "COMMENTARY", "FINAL"].includes(message.phase) &&
    ["ORDINARY", "CALLBACK_CONTINUATION"].includes(message.source.origin) &&
    (message.source.origin !== "CALLBACK_CONTINUATION" ||
      (message.phase === "USER" &&
        event.actor?.kind === "AGENT" &&
        message.ref === event.execution?.turnRef)) &&
    withinBudget
    ? message
    : undefined;
}

const activeTranscriptStates = new Set([
  "CREATED",
  "QUEUED",
  "PENDING",
  "READY",
  "CLAIMED",
  "RUNNING",
]);
const terminalTranscriptStates = new Set([
  "SUCCEEDED",
  "FAILED",
  "CANCELLED",
  "SKIPPED",
]);
const serviceStartEvents = new Set([
  "RUN_CREATED",
  "TURN_QUEUED",
  "TURN_STARTED",
]);
const serviceProgressEvents = new Set([
  "TURN_PROGRESS",
  "RUN_STATE_CHANGED",
  "NODE_STATE_CHANGED",
]);
const serviceTerminalEvents = new Set([
  "TURN_COMPLETED",
  "RUN_STATE_CHANGED",
  "NODE_STATE_CHANGED",
]);
const serviceProgressCodes = new Set([
  "WORKLOAD_SCHEDULED",
  "MODEL_REQUEST_RUNNING",
  "MODEL_CONTEXT_COMPACTING",
  "NATIVE_SESSION_RECOVERING",
]);
function failureSummaryCode(
  value: string | undefined,
  state: string | undefined,
): string | undefined {
  if (state !== "FAILED") return undefined;
  const code = value?.trim().replace(/^i18n:/, "");
  if (!code || !/^[A-Z][A-Z0-9_]*$/.test(code)) return undefined;
  return code;
}

export function assistantFailureMessageKey(
  value: string | undefined,
  state: string | undefined,
): string | undefined {
  const code = failureSummaryCode(value, state);
  if (!code) return undefined;
  return serverMessageKey(`i18n:${code}`) ?? "workboard.runFailedSummary";
}

function transcriptServiceProgressCode(
  value: string | undefined,
): RunActivityItem["serviceProgressCode"] {
  const code = value?.trim().replace(/^i18n:/, "");
  return code === "WORKLOAD_SCHEDULED" ||
    code === "MODEL_REQUEST_RUNNING" ||
    code === "MODEL_CONTEXT_COMPACTING" ||
    code === "NATIVE_SESSION_RECOVERING"
    ? code
    : undefined;
}

function transcriptServiceCancellationCode(
  value: string | undefined,
): RunActivityItem["serviceCancellationCode"] {
  return value === "RUN_CANCELLED" ||
    value === "RUN_NODE_CANCELLED" ||
    value === "ASSISTANT_TURN_CANCELLED"
    ? value
    : undefined;
}

export interface PresentedTranscriptItem extends RunActivityItem {
  working: boolean;
  serviceHistory?: readonly RunActivityItem[];
  completedServiceHistory?: readonly RunActivityItem[];
}

function isTranscriptService(item: RunActivityItem): boolean {
  const cancelledProgress = Boolean(
    item.eventType === "TURN_PROGRESS" &&
    item.messageKind === "INTERMEDIATE_MESSAGE" &&
    item.state === "CANCELLED" &&
    !item.progress?.trim() &&
    !item.integrationInvocationRef &&
    transcriptServiceCancellationCode(item.serviceCancellationCode),
  );
  return Boolean(
    !item.historical &&
    executionKey(item.execution) &&
    item.kind === "system" &&
    !item.failedDelegation &&
    !item.phase &&
    !item.toolCall &&
    !item.artifact &&
    !item.artifactRef &&
    (!item.messageKind ||
      ["STATE", "FINAL_MESSAGE"].includes(item.messageKind) ||
      cancelledProgress ||
      (item.eventType === "TURN_PROGRESS" &&
        item.messageKind === "INTERMEDIATE_MESSAGE" &&
        Boolean(
          item.serviceProgressCode ??
          transcriptServiceProgressCode(item.summary),
        ))) &&
    (serviceStartEvents.has(item.eventType ?? "") ||
      cancelledProgress ||
      (serviceProgressEvents.has(item.eventType ?? "") &&
        activeTranscriptStates.has(item.state ?? "")) ||
      serviceProgressCodes.has(
        item.serviceProgressCode ??
          transcriptServiceProgressCode(item.summary) ??
          "",
      ) ||
      (terminalTranscriptStates.has(item.state ?? "") &&
        (serviceTerminalEvents.has(item.eventType ?? "") ||
          item.messageKind === "FINAL_MESSAGE"))),
  );
}

// Это только представление: исходные события, revisions и их порядок не меняются.
// Работающий статус принадлежит последней записи текущего exact хода/попытки.
export function activeTranscriptItemId(
  items: readonly RunActivityItem[],
  closedExecutionKeys: readonly string[] = [],
): string | null {
  const current = new Map<string, NonNullable<RunActivityItem["execution"]>>();
  const closed = new Set<string>(closedExecutionKeys);
  const states = new Map<string, string>();
  const sessionKey = (execution: NonNullable<RunActivityItem["execution"]>) =>
    JSON.stringify([execution.runRef, execution.nodeRef, execution.sessionRef]);
  for (const item of items) {
    const scope = executionKey(item.execution);
    if (
      !scope ||
      !item.execution ||
      item.historical ||
      item.modelMeasurement ||
      item.modelRequestStatus
    )
      continue;
    const key = sessionKey(item.execution);
    const previous = current.get(key);
    if (
      !previous ||
      item.execution.turnNumber > previous.turnNumber ||
      (item.execution.turnNumber === previous.turnNumber &&
        item.execution.attempt > previous.attempt)
    )
      current.set(key, item.execution);
    if (!item.toolCall && !item.artifact) {
      if (
        item.phase === "FINAL" ||
        terminalTranscriptStates.has(item.state ?? "")
      )
        closed.add(scope);
      if (item.state) states.set(scope, item.state);
    }
  }
  const candidates = items.filter((item) => {
    const scope = executionKey(item.execution);
    return (
      scope &&
      item.execution &&
      !item.historical &&
      !item.modelMeasurement &&
      !item.modelRequestStatus &&
      item.kind !== "initiator" &&
      !(
        item.phase === "USER" && item.messageOrigin !== "CALLBACK_CONTINUATION"
      ) &&
      !closed.has(scope) &&
      executionKey(current.get(sessionKey(item.execution))) === scope &&
      (activeTranscriptStates.has(states.get(scope) ?? "") ||
        item.toolCall?.state === "RUNNING")
    );
  });
  const latest = candidates.at(-1);
  return latest?.toolCall && latest.toolCall.state !== "RUNNING"
    ? null
    : (latest?.id ?? null);
}

// Обычный drawer сохраняет индикатор между инструментами на последнем ответе
// или компактной служебной записи. Завершённый инструмент не становится busy.
export function ordinaryRunActiveTranscriptItemId(
  run: Run,
  nodes: readonly RunNode[],
  items: readonly RunActivityItem[],
): string | null {
  if (run.state !== "RUNNING") return null;
  const bound = items.filter((item) => {
    const execution = item.execution;
    return Boolean(
      executionKey(execution) &&
      execution &&
      !item.historical &&
      execution.runRef === run.ref &&
      execution.sessionRef === run.sessionRef &&
      nodes.some(
        (node) =>
          node.ref === execution.nodeRef &&
          node.runRef === run.ref &&
          node.type === "AGENT_EXECUTION" &&
          node.state === "RUNNING" &&
          node.turnRef === execution.turnRef &&
          node.attempt === execution.attempt,
      ),
    );
  });
  const active = activeTranscriptItemId(bound);
  if (active) return active;
  const closed = bound.flatMap((item) => {
    const scope = executionKey(item.execution);
    return scope &&
      !item.toolCall &&
      !item.artifact &&
      (item.phase === "FINAL" || terminalTranscriptStates.has(item.state ?? ""))
      ? [scope]
      : [];
  });
  // FINAL и terminal остаются в наборе: общий предикат закрывает exact scope.
  return activeTranscriptItemId(
    bound.filter(
      (item) =>
        !item.toolCall &&
        !item.artifact &&
        !item.artifactRef &&
        (Boolean(item.phase) || isTranscriptService(item)),
    ),
    closed,
  );
}

// Terminal receipt может прийти раньше terminal RunEvent. Привязка проверяется
// по owner snapshot и persisted USER/node, а не по текущему экрану или receipt ref.
export function assistantTerminalTranscriptScopes(
  conversation: AssistantConversation | undefined,
  organizationRef: string | undefined,
  run: Run | undefined,
  nodes: readonly RunNode[],
  events: readonly RunEvent[],
): string[] {
  if (
    !conversation ||
    !organizationRef ||
    !run ||
    run.source !== "SYSTEM_ASSISTANT" ||
    run.target.type !== "SYSTEM_ASSISTANT"
  )
    return [];
  try {
    assertRunOwner(run, organizationRef);
  } catch {
    return [];
  }
  const pin = run.assistantPin;
  if (
    !pin ||
    pin.conversationRef !== conversation.ref ||
    pin.scope !== conversation.assistantScope ||
    pin.assistantRef !== conversation.assistantRef ||
    pin.projectRef !== conversation.projectRef ||
    pin.profileRef !== conversation.assistantProfileRef
  )
    return [];
  const terminalReceipt = conversation.turns.some(
    (turn) =>
      turn.role === "ASSISTANT" &&
      turn.runRef === run.ref &&
      ["COMPLETED", "FAILED", "CANCELLED"].includes(turn.state) &&
      Number.isSafeInteger(turn.runVersion) &&
      (turn.runVersion ?? 0) >= run.version,
  );
  const anchors = conversation.turns.filter(
    (turn) => turn.role === "USER" && turn.runRef === run.ref,
  );
  const anchor = anchors.length === 1 ? anchors[0] : undefined;
  if (!anchor) return [];
  const keys = events.flatMap((event) => {
    const scope = executionKey(event.execution);
    const execution = event.execution;
    if (
      !scope ||
      !execution ||
      event.runRef !== run.ref ||
      execution.runRef !== run.ref ||
      execution.sessionRef !== run.sessionRef ||
      execution.turnRef !== anchor.ref ||
      execution.turnNumber !== anchor.sequence ||
      execution.attempt !== run.attempt
    )
      return [];
    const node = nodes.find(
      (candidate) =>
        candidate.ref === execution.nodeRef && candidate.runRef === run.ref,
    );
    if (
      !node ||
      node.type !== "AGENT_EXECUTION" ||
      node.turnRef !== anchor.ref ||
      node.attempt !== run.attempt ||
      (node.agentRef !== undefined && node.agentRef !== pin.assistantRef)
    )
      return [];
    if (
      !terminalReceipt &&
      !terminalTranscriptStates.has(run.state) &&
      !terminalTranscriptStates.has(node.state)
    )
      return [];
    return [scope];
  });
  return [...new Set(keys)];
}

// Fallback нужен лишь до первого exact рабочего события последнего хода.
// Событие другого параллельного run или UNSCOPED история его не заменяет.
export function assistantTranscriptReplacesWorkingFallback(
  conversation: AssistantConversation | undefined,
  organizationRef: string | undefined,
  run: Run | undefined,
  nodes: readonly RunNode[],
  events: readonly RunEvent[],
): boolean {
  const anchors = conversation?.turns.filter(
    (turn) => turn.role === "USER" && turn.runRef === run?.ref,
  );
  const anchor = anchors?.length === 1 ? anchors[0] : undefined;
  if (
    !conversation ||
    conversation.state !== "ACTIVE" ||
    !organizationRef ||
    !run ||
    !anchor ||
    !Number.isSafeInteger(anchor.runVersion) ||
    (anchor.runVersion ?? 0) < run.version ||
    run.source !== "SYSTEM_ASSISTANT" ||
    run.target.type !== "SYSTEM_ASSISTANT"
  )
    return false;
  try {
    assertRunOwner(run, organizationRef);
  } catch {
    return false;
  }
  const pin = run.assistantPin;
  if (
    !pin ||
    pin.conversationRef !== conversation.ref ||
    pin.scope !== conversation.assistantScope ||
    pin.assistantRef !== conversation.assistantRef ||
    pin.projectRef !== conversation.projectRef ||
    pin.profileRef !== conversation.assistantProfileRef
  )
    return false;
  const bound = events.filter((event) => {
    const execution = event.execution;
    if (
      !executionKey(execution) ||
      !execution ||
      event.runRef !== run.ref ||
      execution.runRef !== run.ref ||
      execution.sessionRef !== run.sessionRef ||
      execution.turnRef !== anchor.ref ||
      execution.turnNumber !== anchor.sequence ||
      execution.attempt !== run.attempt
    )
      return false;
    return nodes.some(
      (node) =>
        node.ref === execution.nodeRef &&
        node.runRef === run.ref &&
        node.type === "AGENT_EXECUTION" &&
        node.turnRef === anchor.ref &&
        node.attempt === run.attempt &&
        (node.agentRef === undefined || node.agentRef === pin.assistantRef),
    );
  });
  const closed = assistantTerminalTranscriptScopes(
    conversation,
    organizationRef,
    run,
    nodes,
    bound,
  );
  const items = buildRunTranscriptItems(bound);
  return (
    closed.length > 0 ||
    activeTranscriptItemId(items, closed) !== null ||
    items.some((item) => item.phase === "FINAL")
  );
}

export function presentRunTranscriptItems(
  items: readonly RunActivityItem[],
  activeItemId: string | null = activeTranscriptItemId(items),
  closedExecutionKeys: readonly string[] = [],
): PresentedTranscriptItem[] {
  const successfulInvocations = new Set<string>();
  const failedInvocations = new Map<string, Set<string>>();
  const repeatedCommentary = new Set<string>();
  let previous: RunActivityItem | undefined;
  for (const item of items) {
    const scope = executionKey(item.execution);
    // Поток модели может прислать ответ как комментарий до записи FINAL.
    // Убираем повтор из ленты, только если между ними нет действий или реплик.
    if (
      scope &&
      item.kind === "agent" &&
      item.phase === "FINAL" &&
      item.messageOrigin === "ORDINARY" &&
      !item.historical &&
      item.summary?.trim() &&
      previous?.kind === "agent" &&
      previous.phase === "COMMENTARY" &&
      previous.messageOrigin === "ORDINARY" &&
      !previous.historical &&
      previous.id !== item.id &&
      previous.summary === item.summary &&
      executionKey(previous.execution) === scope
    )
      repeatedCommentary.add(previous.id);
    if (
      (!item.modelMeasurement && !item.modelRequestStatus) ||
      item.phase ||
      item.toolCall ||
      item.artifact ||
      item.artifactRef
    )
      previous = item;
    if (
      scope &&
      !item.historical &&
      item.kind === "tool" &&
      !item.phase &&
      item.eventType === "TOOL_CALL_RECORDED" &&
      item.messageKind === "TOOL_CALL" &&
      item.integrationInvocationRef &&
      item.toolCall &&
      Number.isSafeInteger(item.toolCall.revision) &&
      (item.toolCall.revision ?? 0) >= 2 &&
      isSuccessfulIntegrationToolReceipt(item.toolCall)
    )
      successfulInvocations.add(
        JSON.stringify([scope, item.integrationInvocationRef]),
      );
    if (
      scope &&
      !item.historical &&
      item.kind === "tool" &&
      !item.phase &&
      item.eventType === "TOOL_CALL_RECORDED" &&
      item.messageKind === "TOOL_CALL" &&
      item.integrationInvocationRef &&
      item.toolCall &&
      /^tcl_[A-Za-z0-9_-]{8,124}$/.test(item.toolCall.ref) &&
      Number.isSafeInteger(item.toolCall.revision) &&
      (item.toolCall.revision ?? 0) >= 2 &&
      failedIntegrationInvocationRef(item.toolCall) ===
        item.integrationInvocationRef
    ) {
      const key = JSON.stringify([scope, item.integrationInvocationRef]);
      const calls = failedInvocations.get(key) ?? new Set<string>();
      calls.add(item.toolCall.ref);
      failedInvocations.set(key, calls);
    }
  }
  const services = new Map<
    string,
    { items: RunActivityItem[]; last: number }
  >();
  items.forEach((item, index) => {
    if (!isTranscriptService(item)) return;
    const key = executionKey(item.execution);
    if (!key) return;
    const group = services.get(key) ?? { items: [], last: index };
    group.items.push(item);
    group.last = index;
    services.set(key, group);
  });
  const presented: PresentedTranscriptItem[] = items.flatMap((item, index) => {
    // Общая отмена Run не доказывает turn/attempt: сохраняем отдельно в details.
    if (isUnboundRunCancellation(item))
      return [
        {
          ...item,
          working: false,
          serviceHistory: [item],
        },
      ];
    if (!isTranscriptService(item))
      return [{ ...item, working: item.id === activeItemId }];
    const key = executionKey(item.execution);
    const group = key ? services.get(key) : undefined;
    if (!group) return [{ ...item, working: item.id === activeItemId }];
    if (group.last !== index) return [];
    const terminal = group.items.filter((entry) =>
      terminalTranscriptStates.has(entry.state ?? ""),
    );
    const representative =
      [...terminal]
        .reverse()
        .find((entry) => entry.messageKind === "FINAL_MESSAGE") ??
      terminal.at(-1) ??
      item;
    return [
      {
        ...representative,
        id: group.items[0]?.id ?? item.id,
        working: group.items.some((entry) => entry.id === activeItemId),
        serviceHistory: group.items,
      },
    ];
  });
  const finals = new Map<string, PresentedTranscriptItem[]>();
  // Типизированный итог агрегата не становится вторым ответом того же хода.
  // Разные nodeRef сохраняются внутри истории, а остальные pins совпадают точно.
  const foldedRoots = new Set<string>();
  for (const root of presented) {
    const history = root.serviceHistory;
    if (
      root.working ||
      root.progress?.trim() ||
      root.executionNodeType !== "ROOT_PROCESS" ||
      root.serviceCompletionCode !== "ROOT_PROCESS_COMPLETED" ||
      !history ||
      history.some(
        (step) =>
          terminalTranscriptStates.has(step.state ?? "") &&
          step.serviceCompletionCode !== "ROOT_PROCESS_COMPLETED",
      ) ||
      !root.execution
    )
      continue;
    const targets = presented.filter(
      (entry) =>
        entry.executionNodeType === "AGENT_EXECUTION" &&
        !entry.historical &&
        !entry.working &&
        entry.state === root.state &&
        (root.executionSafeErrorCode === undefined ||
          entry.executionSafeErrorCode === root.executionSafeErrorCode) &&
        terminalTranscriptStates.has(entry.state ?? "") &&
        entry.execution &&
        entry.execution.runRef === root.execution?.runRef &&
        entry.execution.sessionRef === root.execution.sessionRef &&
        entry.execution.turnRef === root.execution.turnRef &&
        entry.execution.turnNumber === root.execution.turnNumber &&
        entry.execution.attempt === root.execution.attempt &&
        (entry.phase === "FINAL" ||
          entry.serviceHistory?.some(
            (step) =>
              step.eventType === "TURN_COMPLETED" &&
              step.messageKind === "FINAL_MESSAGE",
          )),
    );
    const target = targets.length === 1 ? targets[0] : undefined;
    if (!target) continue;
    const combined = [
      ...(target.serviceHistory ?? target.completedServiceHistory ?? []),
      ...history,
    ].sort(
      (left, right) =>
        Date.parse(left.occurredAt) - Date.parse(right.occurredAt) ||
        (left.sequence ?? 0) - (right.sequence ?? 0) ||
        left.id.localeCompare(right.id),
    );
    if (target.serviceHistory) target.serviceHistory = combined;
    else target.completedServiceHistory = combined;
    foldedRoots.add(root.id);
  }
  for (const item of presented) {
    const key = executionKey(item.execution);
    if (!key || item.historical || item.phase !== "FINAL") continue;
    finals.set(key, [...(finals.get(key) ?? []), item]);
  }
  const attached = new Map<string, readonly RunActivityItem[]>();
  const hidden = new Set<string>();
  for (const item of presented) {
    const key = executionKey(item.execution);
    const target = key ? finals.get(key) : undefined;
    if (
      !item.serviceHistory ||
      item.working ||
      item.historical ||
      ["FAILED", "CANCELLED"].includes(item.state ?? "") ||
      target?.length !== 1
    )
      continue;
    const final = target[0];
    if (!final) continue;
    attached.set(final.id, item.serviceHistory);
    hidden.add(item.id);
  }
  return presented
    .filter((item) => {
      if (foldedRoots.has(item.id)) return false;
      if (hidden.has(item.id)) return false;
      if (repeatedCommentary.has(item.id)) return false;
      const scope = executionKey(item.execution);
      // Квитанция инструмента уже показывает этот exact успешный результат.
      // Сервер назначает привязку только integration completion, не по тексту.
      // Без exact успешной квитанции ошибки и неизвестный исход не скрываются.
      if (
        scope &&
        !item.historical &&
        item.kind === "system" &&
        item.eventType === "TURN_PROGRESS" &&
        item.messageKind === "INTERMEDIATE_MESSAGE" &&
        !item.phase &&
        !item.progress?.trim() &&
        !item.toolCall &&
        !item.artifact &&
        !item.artifactRef &&
        item.integrationInvocationRef &&
        successfulInvocations.has(
          JSON.stringify([scope, item.integrationInvocationRef]),
        )
      )
        return false;
      // Только generic повтор owner outcome того же exact вызова. Квитанция
      // FAILED остаётся видимой; иная причина, terminal и ambiguity сохраняются.
      if (
        scope &&
        !item.historical &&
        item.kind === "system" &&
        item.genericIntegrationFailure === true &&
        genericIntegrationFailureSummary(item.summary) &&
        item.integrationInvocationRef &&
        failedInvocations.get(
          JSON.stringify([scope, item.integrationInvocationRef]),
        )?.size === 1
      )
        return false;
      // До FINAL пустая successful квитанция не образует отдельный пузырь.
      // История остаётся в исходных events и присоединяется к FINAL при rejoin.
      return !(
        scope &&
        closedExecutionKeys.includes(scope) &&
        item.serviceHistory &&
        !item.working &&
        item.state === "SUCCEEDED" &&
        !item.summary?.trim() &&
        !item.progress?.trim() &&
        item.serviceHistory.every((step) =>
          [step.summary, step.progress].every((value) => {
            const code = value?.trim().replace(/^i18n:/, "");
            return (
              !code ||
              serviceStartEvents.has(code) ||
              serviceProgressCodes.has(code) ||
              code === "RUN_STARTED"
            );
          }),
        )
      );
    })
    .map((item) => {
      const completedServiceHistory = attached.get(item.id);
      return completedServiceHistory
        ? { ...item, completedServiceHistory }
        : item;
    });
}

export function isUnboundRunCancellation(item: RunActivityItem): boolean {
  return Boolean(
    item.historical &&
    !item.execution &&
    item.kind === "system" &&
    item.eventType === "RUN_STATE_CHANGED" &&
    item.messageKind === "STATE" &&
    item.state === "CANCELLED" &&
    !item.phase &&
    !item.toolCall &&
    !item.artifact &&
    !item.artifactRef &&
    !item.progress?.trim() &&
    !item.integrationInvocationRef &&
    transcriptServiceCancellationCode(item.serviceCancellationCode),
  );
}

export function assistantTurnIsEmptyTerminalReceipt(
  turn: AssistantTurn,
  conversation: AssistantConversation | undefined,
  organizationRef: string | undefined,
  run: Run | undefined,
  nodes: readonly RunNode[],
  events: readonly RunEvent[],
): boolean {
  return Boolean(
    turn.role === "ASSISTANT" &&
    turn.state === "COMPLETED" &&
    !turn.plan &&
    !turn.content.trim() &&
    run &&
    turn.runRef === run.ref &&
    Number.isSafeInteger(turn.runVersion) &&
    (turn.runVersion ?? 0) >= run.version &&
    conversation?.turns.some(
      (item) =>
        item.ref === turn.ref &&
        item.runRef === turn.runRef &&
        item.runVersion === turn.runVersion &&
        item.role === turn.role &&
        item.state === turn.state &&
        item.content === turn.content &&
        !item.plan,
    ) &&
    assistantTerminalTranscriptScopes(
      conversation,
      organizationRef,
      run,
      nodes,
      events,
    ).length > 0,
  );
}

// Отказ до запуска runner уже показан exact terminal событием узла.
// Убирается только его машинная квитанция, не самостоятельный ответ агента.
export function assistantTurnIsDuplicateFailureReceipt(
  turn: AssistantTurn,
  conversation: AssistantConversation | undefined,
  organizationRef: string | undefined,
  run: Run | undefined,
  nodes: readonly RunNode[],
  events: readonly RunEvent[],
): boolean {
  if (
    !run ||
    run.state !== "FAILED" ||
    run.safeErrorCode !== "RUNTIME_INPUT_INVALID" ||
    !run.safeErrorMessage ||
    turn.role !== "ASSISTANT" ||
    turn.state !== "FAILED" ||
    turn.plan ||
    turn.runRef !== run.ref ||
    turn.content !== run.safeErrorMessage ||
    !Number.isSafeInteger(turn.runVersion) ||
    (turn.runVersion ?? 0) < run.version ||
    !conversation?.turns.some(
      (item) =>
        item.ref === turn.ref &&
        item.runRef === turn.runRef &&
        item.runVersion === turn.runVersion &&
        item.role === turn.role &&
        item.state === turn.state &&
        item.content === turn.content &&
        !item.plan,
    )
  )
    return false;
  const scopes = assistantTerminalTranscriptScopes(
    conversation,
    organizationRef,
    run,
    nodes,
    events,
  );
  return events.some((event) => {
    const scope = executionKey(event.execution);
    return Boolean(
      scope &&
      scopes.includes(scope) &&
      event.type === "NODE_STATE_CHANGED" &&
      event.runState === "FAILED" &&
      event.nodeState === "FAILED" &&
      nodes.some(
        (node) =>
          node.ref === event.execution?.nodeRef && node.state === "FAILED",
      ),
    );
  });
}

// Summary из истории заменяется только событием exact persisted USER/run/node
// binding. Receipt ASSISTANT имеет собственный ref: он не является turnRef.
export function assistantTurnHasAuthoritativeActivity(
  turn: AssistantTurn,
  turns: readonly AssistantTurn[],
  run: Run | undefined,
  nodes: readonly RunNode[],
  events: readonly RunEvent[],
): boolean {
  if (!run || turn.runRef !== run.ref || turn.role === "SYSTEM_RECEIPT")
    return false;
  const anchors = turns.filter(
    (item) => item.role === "USER" && item.runRef === run.ref,
  );
  if (anchors.length !== 1) return false;
  const anchor = anchors[0];
  if (!anchor) return false;
  if (turn.role === "USER" && turn.ref !== anchor.ref) return false;
  return events.some((event) => {
    const execution = event.execution;
    if (
      !executionKey(execution) ||
      !execution ||
      event.runRef !== run.ref ||
      execution.runRef !== run.ref ||
      execution.sessionRef !== run.sessionRef ||
      execution.turnRef !== anchor.ref ||
      execution.turnNumber !== anchor.sequence ||
      execution.attempt !== run.attempt
    )
      return false;
    const node = nodes.find(
      (item) => item.ref === execution.nodeRef && item.runRef === run.ref,
    );
    if (
      !node ||
      node.turnRef !== anchor.ref ||
      node.attempt !== execution.attempt ||
      node.type !== "AGENT_EXECUTION"
    )
      return false;
    const message = publishedRunMessage(event);
    if (turn.role === "USER") return message?.phase === "USER";
    if (message?.phase === "FINAL") return true;
    // Успешная служебная запись не заменяет ещё не полученный полный ответ.
    return (
      (turn.state === "FAILED" &&
        event.type === "TURN_COMPLETED" &&
        event.nodeState === "FAILED") ||
      (turn.state === "CANCELLED" &&
        event.nodeState === "CANCELLED" &&
        event.type === "TURN_COMPLETED")
    );
  });
}

// При продолжении в той же сессии новое исполнение получает набор SESSION_TURN.
// Назначение исходного набора известно из цели, номер хода не определяет его.
const inputPurposes = {
  AGENT: ["RUN_INPUT", "SESSION_TURN"],
  WORKFLOW: ["WORKFLOW_INPUT", "SESSION_TURN"],
} as const;

function runInputFiles(run: Run): RunActivityItem["inputFiles"] {
  if (
    !run.inputAttachmentSetRef ||
    !run.projectRef ||
    run.ref !== run.rootRunRef ||
    (run.target.type !== "AGENT" && run.target.type !== "WORKFLOW") ||
    (run.source !== "CONTROL_CENTER" && run.source !== "INTEGRATION")
  )
    return;
  // Автоматизация создаёт новый запуск. Вложения продолжения сессии
  // относятся только к сообщениям, отправленным из чата.
  const purposes = inputPurposes[run.target.type];
  return {
    attachmentSetRef: run.inputAttachmentSetRef,
    purpose: run.source === "INTEGRATION" ? purposes[0] : purposes,
    sessionRef: run.sessionRef,
  };
}

// Перед первыми событиями чата ещё нет сообщения. В принятом пользовательском задании
// слова вроде CURRENT_FINAL являются частью текста. Служебным сводкам оставляем фильтр.
export function chatInputSummary(
  run: Run,
  serviceSummary: (text?: string) => string | undefined,
): string | undefined {
  return run.source === "CONTROL_CENTER" && run.ref === run.rootRunRef
    ? run.inputSummary
    : serviceSummary(run.inputSummary);
}

export function buildRunActivityItems(
  run: Run,
  nodes: RunNode[],
  events: PresentedRunEvent[],
  initiatorSummary?: string,
): RunActivityItem[] {
  const items = buildRunTranscriptItems(events, {
    nodes,
    initiator: run.initiator.displayName,
    target: run.target.displayName,
    platform: run.title,
    graphRootRunRef: run.rootRunRef,
  });
  const inputFiles = runInputFiles(run);
  const directInput =
    run.source === "CONTROL_CENTER" && run.ref === run.rootRunRef;
  if (directInput || inputFiles) {
    // Только исходный ход этого исполнения. В общем потоке могут быть задания
    // дочерних запусков и следующие ходы той же сессии после согласования.
    const turnRef = nodes.find(
      (node) => node.runRef === run.ref && node.type === "ROOT_PROCESS",
    )?.turnRef;
    const input =
      turnRef &&
      items.find(
        (item) =>
          item.kind === "initiator" &&
          item.phase === "USER" &&
          item.messageOrigin === "ORDINARY" &&
          item.messageKind === "USER_MESSAGE" &&
          item.execution?.runRef === run.ref &&
          item.execution.sessionRef === run.sessionRef &&
          item.execution.turnRef === turnRef &&
          events.some(
            (event) =>
              event.sequence === item.sequence &&
              event.runRef === run.ref &&
              event.run.ref === run.ref &&
              event.message?.ref === turnRef,
          ),
      );
    if (input) {
      // Событие исходного хода может прийти лишь после очереди и запуска Pod.
      // В чате сохраняем серверное время приёма задания, в журнале — время события.
      input.occurredAt = run.createdAt;
      if (inputFiles) input.inputFiles = inputFiles;
    }
  }
  // До первого события хода уже есть принятое сервером задание. У технической
  // доставки оно пустое, а у делегирования относится к другому автору.
  const accepted = (
    initiatorSummary ?? (directInput ? run.inputSummary : undefined)
  )?.trim();
  // Дочернее задание, в том числе запрос восстановления, содержит служебный
  // контекст. В общем чате оно не заменяет сообщение с исходными файлами.
  if (
    (accepted || inputFiles) &&
    !items.some(
      (item) =>
        item.phase === "USER" &&
        !item.childInstruction &&
        item.eventType !== "DELEGATION_CREATED",
    )
  ) {
    items.unshift({
      id: `initiator-${run.ref}`,
      kind: "initiator",
      actor: run.initiator.displayName,
      summary: accepted,
      ...(directInput
        ? {
            inputSessionRef: run.sessionRef,
            messageKind: "USER_MESSAGE" as const,
          }
        : {}),
      inputFiles,
      occurredAt: run.createdAt,
      historical: true,
    });
  }

  return items;
}
