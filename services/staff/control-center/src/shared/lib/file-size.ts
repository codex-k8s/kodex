export function formatFileSize(sizeBytes: number, locale: string): string {
  const units: Array<[Intl.NumberFormatOptions["unit"], number]> = [
    ["gigabyte", 1024 ** 3],
    ["megabyte", 1024 ** 2],
    ["kilobyte", 1024],
  ];
  const [unit, divisor] = units.find(
    ([, threshold]) => sizeBytes >= threshold,
  ) ?? ["byte", 1];
  return new Intl.NumberFormat(locale, {
    maximumFractionDigits: divisor === 1 ? 0 : 1,
    style: "unit",
    unit,
    unitDisplay: "short",
  }).format(sizeBytes / divisor);
}
