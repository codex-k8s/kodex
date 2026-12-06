import { isRecord } from "@/shared/lib/exact-object";
import type { ReleaseUpdateStatus } from "@/shared/api/generated/openapi/types.gen";

const reportFields = new Set([
  "status",
  "channel",
  "checkedAt",
  "currentTag",
  "candidateTag",
]);
const reportStatuses = new Set<ReleaseUpdateStatus["status"]>([
  "NOT_CHECKED",
  "REPORT_UNAVAILABLE",
  "CHECK_FAILED",
  "STALE_CHECK",
  "NO_RELEASE_TAGS",
  "NO_NEWER_RELEASE",
  "INSTALLED_VERSION_UNKNOWN",
  "PROFILE_MISMATCH",
  "SCHEMA_CHANGE_REQUIRES_PLAN",
  "SAME_SCHEMA_CANDIDATE",
]);
const envelopeFields = new Set([
  "type",
  "requestRef",
  "outcome",
  "report",
  "validUntil",
]);

export type ReleaseUpdateObservation =
  | { outcome: "READY"; report: ReleaseUpdateStatus; validUntil?: number }
  | { outcome: "FORBIDDEN" | "UNAVAILABLE" | "UNSUPPORTED" };

function utcTime(value: unknown): number {
  return typeof value === "string" &&
    /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z$/u.test(value)
    ? Date.parse(value)
    : Number.NaN;
}

function validOptionalTag(value: unknown): boolean {
  return (
    value === undefined ||
    (typeof value === "string" &&
      value.length <= 42 &&
      /^v\d+\.\d+\.\d+(?:-rc\.\d+)?$/u.test(value))
  );
}

function isReleaseReport(value: unknown): value is ReleaseUpdateStatus {
  return (
    isRecord(value) &&
    Object.keys(value).every((key) => reportFields.has(key)) &&
    reportStatuses.has(value.status as ReleaseUpdateStatus["status"]) &&
    (value.channel === undefined ||
      value.channel === "stable" ||
      value.channel === "rc") &&
    (value.checkedAt === undefined ||
      Number.isFinite(utcTime(value.checkedAt))) &&
    validOptionalTag(value.currentTag) &&
    validOptionalTag(value.candidateTag)
  );
}

export function decodeReleaseUpdateObservation(
  envelope: Record<string, unknown>,
): ReleaseUpdateObservation | undefined {
  if (!Object.keys(envelope).every((key) => envelopeFields.has(key))) return;
  const { outcome, report, validUntil } = envelope;
  if (outcome === "READY") {
    if (!isReleaseReport(report)) return;
    if (validUntil === undefined) return { outcome, report };
    const deadline = utcTime(validUntil);
    if (Number.isFinite(deadline))
      return { outcome, report, validUntil: deadline };
    return;
  }
  if (report !== undefined || validUntil !== undefined) return;
  if (
    outcome === "FORBIDDEN" ||
    outcome === "UNAVAILABLE" ||
    outcome === "UNSUPPORTED"
  )
    return { outcome };
}
