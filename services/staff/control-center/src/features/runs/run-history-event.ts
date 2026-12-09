import type { RunEvent } from "@/shared/api/generated/openapi/types.gen";

// Ссылка зарезервирована сервером для позиции истории без доступных данных.
export function isRedactedRunHistoryEvent(
  event: Pick<RunEvent, "ref" | "type">,
): boolean {
  return (
    event.type === "RUN_METADATA_UPDATED" &&
    /^evt_redacted_[a-f0-9]{64}$/.test(event.ref)
  );
}
