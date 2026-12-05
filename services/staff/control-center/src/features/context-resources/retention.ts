import type {
  MemoryRecordRevision,
  MemoryRecordSpecification,
} from "@/shared/api/generated/openapi/types.gen";

const maximumRetention = 366 * 24 * 60 * 60 * 1000;
const maximumTitleLength = 160;
const maximumSummaryBytes = 64 * 1024;

export function validMemorySpecification(
  specification: MemoryRecordSpecification,
  now: number,
): boolean {
  const { title, summary, retentionUntil } = specification;
  const expiry = Date.parse(retentionUntil);
  return (
    !!title.trim() &&
    Array.from(title).length <= maximumTitleLength &&
    !title.includes("\0") &&
    !!summary.trim() &&
    summary.length <= maximumSummaryBytes &&
    new TextEncoder().encode(summary).length <= maximumSummaryBytes &&
    !summary.includes("\0") &&
    expiry > now &&
    expiry <= now + maximumRetention
  );
}

export function memoryContentAvailable(
  revision: Pick<MemoryRecordRevision, "redacted" | "retentionUntil">,
  now: number,
): boolean {
  const expiry = Date.parse(revision.retentionUntil);
  return !revision.redacted && Number.isFinite(expiry) && expiry > now;
}
