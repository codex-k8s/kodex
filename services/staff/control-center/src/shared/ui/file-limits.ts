export function validFileLimit(
  value: number | "" | undefined,
  maximum: number,
  inherit = false,
) {
  if (value === undefined || value === "") return inherit;
  return Number.isInteger(value) && value >= 1 && value <= maximum;
}
