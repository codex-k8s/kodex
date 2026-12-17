import type { Run, RunNode } from "@/shared/api/generated/openapi/types.gen";

const resourceReasons = new Set([
  "i18n:RUNTIME_WAITING_NODES",
  "i18n:RUNTIME_WAITING_CPU",
  "i18n:RUNTIME_WAITING_MEMORY",
  "i18n:RUNTIME_WAITING_DISK",
  "i18n:RUNTIME_WAITING_SLOTS",
]);

// Только server-owned queueReason управляет сообщением, текст модели не меняет статус.
export function runtimeQueueMessage(
  run?: Pick<Run, "state" | "queueReason">,
  nodes?: readonly Pick<RunNode, "type" | "state" | "progressSummary">[],
): string | undefined {
  if (!run || run.state !== "QUEUED") return undefined;
  switch (run.queueReason) {
    case "WAITING_RESOURCES":
      for (const node of nodes ?? []) {
        if (
          node.type === "AGENT_EXECUTION" &&
          node.state === "QUEUED" &&
          node.progressSummary &&
          resourceReasons.has(node.progressSummary)
        )
          return node.progressSummary;
      }
      return "i18n:RUNTIME_WAITING_CAPACITY";
    case "REQUEST_EXCEEDS_CAPACITY":
      return "i18n:RUNTIME_REQUEST_EXCEEDS_CAPACITY";
    case "PREPARING_IMAGES":
      return "i18n:RUNTIME_PREPARING_IMAGES";
    default:
      return undefined;
  }
}
