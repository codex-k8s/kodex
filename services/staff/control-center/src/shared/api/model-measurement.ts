import type {
  ModelMeasurement,
  ModelRequestStatus,
} from "./generated/openapi/types.gen";

// Значения приходят из owner event, но неполная/неизвестная проекция не становится измеренным нулём.
export function validModelMeasurement(
  input: unknown,
): input is ModelMeasurement {
  if (!input || typeof input !== "object" || Array.isArray(input)) return false;
  const value = input as ModelMeasurement;
  const source = (input as Record<string, unknown>).source;
  if (
    Object.keys(value).some(
      (key) =>
        ![
          "ref",
          "source",
          "phase",
          "outcome",
          "failure",
          "completeness",
          "durationMs",
          "ttftMs",
          "maxGapMs",
          "cancelSource",
          "usage",
        ].includes(key),
    ) ||
    !/^(request|step)_[A-Za-z0-9_-]{8,80}$/.test(value.ref) ||
    !validRequestFields(value) ||
    !["COMPLETE", "PARTIAL", "UNKNOWN"].includes(value.completeness) ||
    (value.failure !== undefined && source !== "HTTP_REQUEST")
  )
    return false;
  for (const duration of [value.durationMs, value.ttftMs, value.maxGapMs])
    if (
      duration !== undefined &&
      (!Number.isSafeInteger(duration) || duration < 0 || duration > 604800000)
    )
      return false;
  if (
    value.ttftMs !== undefined &&
    (value.durationMs === undefined || value.ttftMs > value.durationMs)
  )
    return false;
  if (
    value.maxGapMs !== undefined &&
    (value.ttftMs === undefined ||
      value.durationMs === undefined ||
      value.maxGapMs > value.durationMs - value.ttftMs)
  )
    return false;
  if (
    value.cancelSource !== undefined &&
    (source !== "HTTP_REQUEST" ||
      value.outcome !== "CANCELLED" ||
      !["SDK", "CONSUMER"].includes(value.cancelSource))
  )
    return false;
  if (source === "HTTP_REQUEST") {
    if (!value.ref.startsWith("request_") || value.usage !== undefined)
      return false;
    if (value.completeness === "COMPLETE")
      return (
        value.durationMs !== undefined &&
        value.ttftMs !== undefined &&
        value.outcome === "COMPLETED"
      );
    return value.completeness === "UNKNOWN"
      ? value.durationMs === undefined && value.ttftMs === undefined
      : value.durationMs !== undefined;
  }
  if (
    source !== "NATIVE_STEP" ||
    !value.ref.startsWith("step_") ||
    value.ttftMs !== undefined ||
    value.completeness === "COMPLETE"
  )
    return false;
  const usage = value.usage;
  if (
    !usage ||
    usage.completeness !== value.completeness ||
    !["PARTIAL", "UNKNOWN"].includes(usage.completeness)
  )
    return false;
  const counters = [
    usage.totalTokens,
    usage.inputTokens,
    usage.outputTokens,
    usage.cachedInputTokens,
    usage.cacheWriteInputTokens,
    usage.reasoningOutputTokens,
    usage.modelContextWindow,
  ];
  return (
    counters.every(
      (count) =>
        Number.isSafeInteger(count) && count >= 0 && count <= 1000000000000,
    ) &&
    usage.totalTokens === usage.inputTokens + usage.outputTokens &&
    usage.cachedInputTokens + usage.cacheWriteInputTokens <=
      usage.inputTokens &&
    usage.reasoningOutputTokens <= usage.outputTokens &&
    (value.completeness !== "UNKNOWN" || usage.totalTokens === 0)
  );
}

function validRequestFields(
  value: Pick<ModelMeasurement, "phase" | "outcome" | "failure">,
) {
  return (
    ["NORMAL", "COMPACTION", "AUXILIARY"].includes(value.phase) &&
    ["COMPLETED", "FAILED", "CANCELLED"].includes(value.outcome) &&
    (value.failure === undefined ||
      (value.outcome === "FAILED" &&
        [
          "AUTH",
          "RATE_LIMIT",
          "SERVER",
          "REQUEST",
          "TIMEOUT",
          "FIRST_DELTA_TIMEOUT",
          "IDLE_TIMEOUT",
          "REQUEST_TIMEOUT",
          "TURN_DEADLINE",
          "TRANSPORT",
          "STREAM_CLOSED",
          "STREAM_INVALID",
          "PROVIDER_ERROR",
          "UNKNOWN",
        ].includes(value.failure)))
  );
}

export function validModelRequestStatus(
  input: unknown,
): input is ModelRequestStatus {
  if (!input || typeof input !== "object" || Array.isArray(input)) return false;
  const value = input as ModelRequestStatus;
  return (
    Object.keys(value).every((key) =>
      ["phase", "outcome", "started", "failure"].includes(key),
    ) &&
    typeof value.started === "boolean" &&
    validRequestFields(value)
  );
}
