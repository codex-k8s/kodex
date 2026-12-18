import type { RuntimeWorkspaceLimits } from "@/shared/api/generated/openapi/types.gen";

// Транспортные пределы относятся ко всему ответу, включая служебные записи.
// Ограничения из версии окружения применяются к файлам сотрудника отдельно.
// Для сводки и квитанции исполнитель оставляет два места из MaximumCompletionFiles.
export const resultTransport = {
  count: 10_000 - 2,
  fileBytes: 512 << 20,
  totalBytes: 1 << 30,
};
export const quotaUnits = { B: 1, KiB: 1024, MiB: 1024 * 1024 } as const;
export type QuotaUnit = keyof typeof quotaUnits;
export type ByteQuota = "resultFileBytes" | "resultTotalBytes";
export function isByteQuota(key: string): key is ByteQuota {
  return key === "resultFileBytes" || key === "resultTotalBytes";
}

export function quotaFieldValue(value: number | undefined, unit: QuotaUnit) {
  return value === undefined ? "" : value / quotaUnits[unit];
}

export function quotaWarnings(limits?: RuntimeWorkspaceLimits) {
  const messages: string[] = [];
  if (!limits) return messages;
  if (
    (limits.resultCount ?? 0) > resultTransport.count ||
    (limits.resultFileBytes ?? 0) > resultTransport.fileBytes ||
    (limits.resultTotalBytes ?? 0) > resultTransport.totalBytes
  )
    messages.push("aboveTransport");
  if (
    limits.resultFileBytes &&
    limits.resultTotalBytes &&
    limits.resultFileBytes > limits.resultTotalBytes
  )
    messages.push("aboveTotal");
  return messages;
}

export function quotaBytes(value: number, locale: string) {
  const format = new Intl.NumberFormat(locale);
  const bytes = format.format(value);
  for (const key of ["MiB", "KiB"] as const) {
    if (value >= quotaUnits[key] && value % quotaUnits[key] === 0) {
      return (
        format.format(value / quotaUnits[key]) +
        " " +
        key +
        " (" +
        bytes +
        " B)"
      );
    }
  }
  return bytes + " B";
}
