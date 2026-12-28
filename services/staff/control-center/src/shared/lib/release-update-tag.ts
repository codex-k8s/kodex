const stableTag = /^v(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)$/u;

export function isUpdateTag(value: unknown): value is string {
  return (
    typeof value === "string" &&
    value.length > 0 &&
    new TextEncoder().encode(value).length <= 1024 &&
    Array.from(value).every((character) => {
      const codePoint = character.codePointAt(0) ?? 0;
      return (
        codePoint > 0x20 &&
        codePoint !== 0x7f &&
        (codePoint < 0xd800 || codePoint > 0xdfff) &&
        !"~^:?*[\\".includes(character)
      );
    }) &&
    !value.includes("@{") &&
    !value.includes("..") &&
    !value.endsWith(".") &&
    value
      .split("/")
      .every(
        (part) =>
          part.length > 0 && !part.startsWith(".") && !part.endsWith(".lock"),
      )
  );
}

export function isStableUpdateTag(tag: string): boolean {
  return stableTag.exec(tag)?.[0] === tag;
}

// Как в update-manifest.mjs, компоненты номера не ограничены точностью Number.
// Финальная версия старше любого RC того же номера.
export function releaseVersion(tag: string | null) {
  if (!tag) return;
  const match =
    /^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-rc\.([1-9][0-9]*))?$/u.exec(
      tag,
    );
  if (!match) return;
  return [
    ...match.slice(1, 4).map(BigInt),
    match[4] ? 0n : 1n,
    BigInt(match[4] ?? "0"),
  ];
}

export function isNewerRelease(left: bigint[], right: bigint[]) {
  const index = left.findIndex((value, i) => value !== right[i]);
  return index >= 0 && (left[index] ?? 0n) > (right[index] ?? 0n);
}
