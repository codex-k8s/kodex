// Fetch и XMLHttpRequest принимают ByteString. Шлюз читает имя как UTF-8.
export function utf8HeaderValue(value: string): string {
  for (const character of value) {
    const codePoint = character.codePointAt(0) ?? 0;
    if (codePoint <= 31 || codePoint === 127)
      throw new Error("Artifact file name contains unsupported characters");
  }
  return Array.from(new TextEncoder().encode(value), (byte) =>
    String.fromCharCode(byte),
  ).join("");
}
