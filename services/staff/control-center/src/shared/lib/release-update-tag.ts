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
