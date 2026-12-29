const phases = ["prealpha", "beta", "rc", "stable"];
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
// Стадии сравниваются в порядке выпуска, затем по номеру сборки.
export function releaseVersion(tag: string | null) {
  if (!isUpdateTag(tag)) return;
  const match =
    /^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-(prealpha|beta|rc)\.([1-9][0-9]*))?$/u.exec(
      tag,
    );
  if (!match) return;
  const phase = match[4] ?? "stable";
  return {
    phase,
    numbers: [
      ...match.slice(1, 4).map(BigInt),
      BigInt(phases.indexOf(phase)),
      BigInt(match[5] ?? "0"),
    ],
  };
}

export type ReleaseVersion = NonNullable<ReturnType<typeof releaseVersion>>;

export function automaticReleaseVersion(tag: string, channel: "stable" | "rc") {
  const version = releaseVersion(tag);
  if (
    version?.phase === "stable" ||
    (channel === "rc" && version?.phase === "rc")
  )
    return version;
}

export function isNewerRelease(left: ReleaseVersion, right: ReleaseVersion) {
  const index = left.numbers.findIndex(
    (value, i) => value !== right.numbers[i],
  );
  return (
    index >= 0 && (left.numbers[index] ?? 0n) > (right.numbers[index] ?? 0n)
  );
}
