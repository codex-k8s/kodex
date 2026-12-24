import { validModelMeasurement } from "@/shared/api/model-measurement";
import { executionKey, type RunActivityItem } from "./run-activity";

type Request = NonNullable<RunActivityItem["modelMeasurement"]>;

// Связываем только подтверждённые события одной попытки. Успешный повтор
// или отмена не превращают прежнюю ошибку запроса в причину завершения хода.
export function failedTurnRequests(items: readonly RunActivityItem[]) {
  const latest = new Map<string, Map<Request["phase"], Request>>();
  const result = new Map<string, Request[]>();
  for (const item of items) {
    const key = executionKey(item.execution);
    if (!key) continue;
    const value = item.modelMeasurement;
    if (value) {
      if (!validModelMeasurement(value) || value.source !== "HTTP_REQUEST")
        continue;
      const phases = latest.get(key) ?? new Map<Request["phase"], Request>();
      if (value.outcome === "FAILED") phases.set(value.phase, value);
      else phases.delete(value.phase);
      latest.set(key, phases);
      continue;
    }
    if (
      item.state !== "FAILED" ||
      item.toolCall ||
      item.artifact ||
      item.kind === "initiator"
    )
      continue;
    const failures = latest.get(key);
    if (failures?.size) result.set(item.id, [...failures.values()]);
  }
  return result;
}
