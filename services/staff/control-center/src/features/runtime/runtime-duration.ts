export const durationUnits = [1, 60, 3600, 86400] as const;
export type DurationUnit = (typeof durationUnits)[number];

export function durationUnit(seconds?: number): DurationUnit {
  if (!seconds || seconds < 0) return 1;
  return [...durationUnits].reverse().find((unit) => seconds % unit === 0) ?? 1;
}

export function unitLabel(unit: DurationUnit, locale: string) {
  const labels = locale.startsWith("ru")
    ? ["сек", "мин", "ч", "сут"]
    : ["sec", "min", "hr", "day"];
  return labels[durationUnits.indexOf(unit)];
}

export function durationDays(seconds: number, locale: string) {
  if (seconds < 86400 || seconds % 86400 !== 0) return "";
  return (
    " (" +
    String(seconds / 86400) +
    (locale.startsWith("ru") ? " сут." : " d") +
    ")"
  );
}
