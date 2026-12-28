import { serverTokenTranslations } from "@/shared/ui/server-message-catalog";
import type {
  RunEvent,
  RunNode,
} from "@/shared/api/generated/openapi/types.gen";

export function runNodeProgressFallbackKey(state: RunNode["state"]): string {
  switch (state) {
    case "PLANNED":
    case "QUEUED":
      return "runs.waitingForActivity";
    case "RUNNING":
    case "WAITING":
    case "SUCCEEDED":
    case "FAILED":
    case "CANCELLED":
    case "SKIPPED":
      return `states.${state}`;
    default:
      return "common.unknownStatus";
  }
}

const opaqueRefPattern =
  /`?(?:agt|art|bld|cap|cnv|con|edg|evt|gat|inc|int|job|mbr|msg|nod|pln|prj|rev|rol|rti|run|sch|ses|trn|usr|wfl)_[A-Za-z0-9_-]{8,}`?/g;
const technicalTokenPattern = /`?\b[A-Z][A-Z\d]*(?:_[A-Z\d]+)+\b`?/g;
const parenthesizedTechnicalCodePattern = /\s*\([A-Z][A-Z\d_]{7,}\)/g;
const conversationalMessageKinds = new Set<RunEvent["messageKind"]>([
  "USER_MESSAGE",
  "ASSISTANT_MESSAGE",
  "INTERMEDIATE_MESSAGE",
  "FINAL_MESSAGE",
]);

const preparationCodes = [
  "RUNTIME_WAITING_SCHEDULER",
  "WORKLOAD_WAITING_SCHEDULER",
  "WORKLOAD_WAITING_REGISTRY",
  "WORKLOAD_PREPARING_WORKSPACE",
  "RUNTIME_WAITING_NODES",
  "RUNTIME_WAITING_CPU",
  "RUNTIME_WAITING_MEMORY",
  "RUNTIME_WAITING_DISK",
  "RUNTIME_WAITING_SLOTS",
  "RUNTIME_WAITING_CAPACITY",
  "RUNTIME_REQUEST_EXCEEDS_CAPACITY",
  "RUNTIME_PREPARING_IMAGES",
  "RUNTIME_SAVING_WORKSPACE",
  "RUNTIME_RESTORING_WORKSPACE",
  "WORKLOAD_STARTING",
] as const satisfies readonly (keyof typeof serverTokenTranslations)[];

export function preparationProgressKey(value?: string): string | undefined {
  const code = value?.trim().replace(/^i18n:/, "");
  if (!code) return undefined;
  // Шлюз может локализовать служебное событие до выдачи истории.
  // Сопоставляем только точный перевод из закрытого каталога этапов.
  const key = preparationCodes.find(
    (item) =>
      item === code ||
      serverTokenTranslations[item].some((label) => label === code),
  );
  return key ? `serverMessages.${key}` : undefined;
}

export function activeProgressKey(item: {
  eventType?: string;
  state?: string;
  preparationKey?: string;
  serviceProgressCode?: string;
}): string {
  return (
    item.preparationKey ??
    runtimeProgressKey(item.serviceProgressCode) ??
    (item.state === "QUEUED" || item.state === "CLAIMED"
      ? `states.${item.state}`
      : item.eventType === "RUN_CREATED"
        ? "runs.waitingForActivity"
        : "runs.workIndicator")
  );
}

export function runtimeProgressKey(
  value: string | undefined,
): string | undefined {
  switch (value?.trim().replace(/^i18n:/, "")) {
    case "WORKLOAD_SCHEDULED":
      return "runs.runtimeProgress.workloadScheduled";
    case "MODEL_REQUEST_RUNNING":
      return "runs.runtimeProgress.modelRequestRunning";
    case "MODEL_CONTEXT_COMPACTING":
      return "runs.runtimeProgress.modelContextCompacting";
    case "NATIVE_SESSION_RECOVERING":
      return "runs.runtimeProgress.nativeSessionRecovering";
    case "RUNTIME_INTERRUPTED":
      return "serverMessages.RUNTIME_INTERRUPTED";
    case "RUNTIME_PROVIDER_UNAVAILABLE":
      return "runs.runtimeProgress.providerUnavailable";
    default:
      return undefined;
  }
}

export function presentRuntimeText(
  value: string | undefined,
  serverMessage: (value: string) => string,
  messageKind?: RunEvent["messageKind"],
): string | undefined {
  const source = value?.trim();
  if (!source) return undefined;
  const conversational = conversationalMessageKinds.has(messageKind);
  if (!conversational && (source.startsWith("{") || source.startsWith("["))) {
    try {
      JSON.parse(source);
      return undefined;
    } catch {
      // Пользовательское предложение может начинаться со скобки.
    }
  }
  const translated = serverMessage(source);
  let visible = translated
    .replace(/`?i18n:[A-Z\d_]+`?/g, "")
    .replace(opaqueRefPattern, "");
  if (conversational) {
    visible = visible.replace(technicalTokenPattern, (token) =>
      token.startsWith("`") && token.endsWith("`") ? token : `\`${token}\``,
    );
  } else {
    visible = visible
      .replace(parenthesizedTechnicalCodePattern, "")
      .replace(technicalTokenPattern, "");
    if (visible !== translated)
      visible = visible
        .replace(/(^|[ \t]+)\([ \t]*[,;]?[ \t]*\)/g, "")
        .replace(/\(\s*[,;]\s*/g, "(")
        .replace(/[,;]\s*\)/g, ")");
  }
  visible = visible
    .replace(/\s+([,.;:!?])/g, "$1")
    .replace(/([,.;:])\s*([,.;:])/g, "$1")
    .replace(/^\s*[-–—:;,]+\s*|\s*[-–—:;,]+\s*$/g, "")
    .replace(/\s{2,}/g, " ")
    .trim();
  return /[\p{L}\p{N}]/u.test(visible) ? visible : undefined;
}
