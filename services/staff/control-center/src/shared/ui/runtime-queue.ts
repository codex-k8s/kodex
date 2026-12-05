import type { Run } from "@/shared/api/generated/openapi/types.gen";

// Только server-owned queueReason управляет сообщением, текст модели не меняет статус.
export function runtimeQueueMessage(
  run?: Pick<Run, "state" | "queueReason">,
): string | undefined {
  if (!run || run.state !== "QUEUED") return undefined;
  switch (run.queueReason) {
    case "WAITING_RESOURCES":
      return "i18n:RUNTIME_WAITING_CAPACITY";
    case "REQUEST_EXCEEDS_CAPACITY":
      return "i18n:RUNTIME_REQUEST_EXCEEDS_CAPACITY";
    case "PREPARING_IMAGES":
      return "i18n:RUNTIME_PREPARING_IMAGES";
    default:
      return undefined;
  }
}
