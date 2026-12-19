// В списке XLS — только кодовые страницы, для которых есть таблица SheetJS.
export const excelEncodings = new Map<string, number>([
  ["windows-1251", 1251],
  ["windows-1252", 1252],
  ["ibm866", 866],
  ["x-mac-cyrillic", 10007],
  ["macintosh", 10000],
  ["windows-1250", 1250],
  ["windows-1253", 1253],
  ["windows-1254", 1254],
  ["windows-1255", 1255],
  ["windows-1256", 1256],
  ["windows-1257", 1257],
  ["windows-1258", 1258],
  ["windows-874", 874],
  ["shift_jis", 932],
  ["gbk", 936],
  ["euc-kr", 949],
  ["big5", 950],
  ["utf-8", 65001],
]);
export const textEncodings = [
  ...excelEncodings.keys(),
  "koi8-r",
  "koi8-u",
  "iso-8859-5",
  "utf-16le",
  "utf-16be",
  "gb18030",
  "euc-jp",
  "iso-2022-jp",
  "iso-8859-2",
  "iso-8859-3",
  "iso-8859-4",
  "iso-8859-6",
  "iso-8859-7",
  "iso-8859-8",
  "iso-8859-8-i",
  "iso-8859-10",
  "iso-8859-13",
  "iso-8859-14",
  "iso-8859-15",
  "iso-8859-16",
].filter((label) => !!canonicalEncoding(label));

export function canonicalEncoding(label?: string | null): string | undefined {
  if (!label) return;
  try {
    return new TextDecoder(label).encoding;
  } catch {
    return;
  }
}

export function unicodeEncoding(
  bytes: Uint8Array,
  declared?: string,
): string | undefined {
  if (bytes[0] === 0xff && bytes[1] === 0xfe) return "utf-16le";
  if (bytes[0] === 0xfe && bytes[1] === 0xff) return "utf-16be";
  if (bytes[0] === 0xef && bytes[1] === 0xbb && bytes[2] === 0xbf)
    return "utf-8";
  // Пара байтов одной кодовой страницы может оказаться допустимой буквой
  // UTF-8. Явная метка приоритетнее эвристики, но уступает сигнатуре BOM.
  if (declared && declared !== "utf-8") return declared;
  try {
    if (!bytes.includes(0)) {
      new TextDecoder("utf-8", { fatal: true }).decode(bytes);
      return "utf-8";
    }
  } catch {
    /* Для старых файлов проверяем кодовую страницу. */
  }
}

export interface PreviewText {
  bytes: Uint8Array;
  encoding: string;
}
export async function readPreviewText(blob: Blob): Promise<PreviewText> {
  const bytes = new Uint8Array(await blob.arrayBuffer());
  const explicit = canonicalEncoding(
    /charset\s*=\s*["']?([\w-]+)/i.exec(blob.type)?.[1],
  );
  let encoding = unicodeEncoding(bytes, explicit);
  if (!encoding) {
    const { detect } = await import("jschardet");
    encoding =
      canonicalEncoding(detect(bytes.subarray(0, 65536)).encoding) ?? "utf-8";
  }
  return { bytes, encoding };
}
