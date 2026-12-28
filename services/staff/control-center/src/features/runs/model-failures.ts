import {
  validModelMeasurement,
  validModelRequestStatus,
} from "@/shared/api/model-measurement";
import { executionKey, type RunActivityItem } from "./run-activity";

type Request = NonNullable<RunActivityItem["modelRequestStatus"]>;

function requestStatus(item: RunActivityItem): Request | undefined {
  if (validModelRequestStatus(item.modelRequestStatus))
    return item.modelRequestStatus;
  const value = item.modelMeasurement;
  if (!validModelMeasurement(value) || value.source !== "HTTP_REQUEST") return;
  return {
    phase: value.phase,
    outcome: value.outcome,
    failure: value.failure,
    started: value.ttftMs !== undefined,
  };
}

// Первая ошибка объясняет обрыв ответа. При нескольких запросах той же фазы
// дополнительно показываем последнюю отличающуюся причину без списка повторов.
export function failedTurnRequests(items: readonly RunActivityItem[]) {
  const latest = new Map<string, Map<Request["phase"], Request[]>>();
  const result = new Map<string, Request[]>();
  for (const item of items) {
    const key = executionKey(item.execution);
    if (!key) continue;
    if (item.modelRequestStatus || item.modelMeasurement) {
      const value = requestStatus(item);
      if (!value) continue;
      const phases = latest.get(key) ?? new Map<Request["phase"], Request[]>();
      const first = phases.get(value.phase)?.[0];
      if (value.outcome === "FAILED") {
        phases.set(
          value.phase,
          first &&
            (first.failure !== value.failure || first.started !== value.started)
            ? [first, value]
            : [value],
        );
      } else phases.delete(value.phase);
      latest.set(key, phases);
      continue;
    }
    if (item.toolCall || item.artifact || item.kind === "initiator") continue;
    const failures = latest.get(key);
    if (item.state === "FAILED" && failures?.size)
      result.set(item.id, [...failures.values()].flat());
    if (item.state === "CANCELLED" || item.state === "SUCCEEDED")
      latest.delete(key);
  }
  return result;
}

// Сводная карточка хранит id первого события. Причина привязана к последнему
// отказу внутри той же попытки, даже если итог агрегата присоединён к группе.
export function requestFailuresForItem(
  item: RunActivityItem & { serviceHistory?: readonly RunActivityItem[] },
  failures: ReadonlyMap<string, Request[]>,
) {
  if (item.state !== "FAILED") return;
  const key = executionKey(item.execution);
  const terminal = item.serviceHistory
    ?.slice()
    .reverse()
    .find(
      (step) => executionKey(step.execution) === key && failures.has(step.id),
    );
  return failures.get(terminal?.id ?? item.id);
}
