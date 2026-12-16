import { unzipSync, zipSync } from "fflate";
import { CFB, read, utils, type CellObject } from "xlsx";
import {
  maximumDocumentPreviewBytes,
  readBinaryWordText,
} from "./document-preview";
import type { DocumentPart } from "./document-import";

export type OfficeImportResult =
  | { kind: "sheets"; parts: DocumentPart[] }
  | { kind: "doc"; text: string }
  | { kind: "docx" | "odt"; xml: string }
  | { kind: "pptx"; slides: { name: string; xml: string }[] }
  | { kind: "error"; reason: "large" | "invalid" };

class SizeLimit extends Error {}
const slidePattern = /^ppt\/slides\/slide([1-9]\d{0,5})\.xml$/;
const maxCells = 250_000;
const maxCharacters = 2 * 1024 * 1024;

function spreadsheet(bytes: Uint8Array): OfficeImportResult {
  const workbook = read(bytes, {
    type: "array",
    cellFormula: false,
    cellHTML: false,
    cellStyles: true,
    bookVBA: false,
    bookDeps: false,
    dense: true,
    nodim: true,
  });
  const parts: DocumentPart[] = [];
  let cells = maxCells;
  let characters = maxCharacters;
  for (const [index, name] of workbook.SheetNames.entries()) {
    if (workbook.Workbook?.Sheets?.[index]?.Hidden) continue;
    if (name.length > 255) throw new SizeLimit();
    const sheet = workbook.Sheets[name];
    if (!sheet?.["!ref"]) continue;
    const { s, e } = utils.decode_range(sheet["!ref"]);
    cells -= (e.r - s.r + 1) * (e.c - s.c + 1);
    if (cells < 0 || e.r > 100_000 || e.c > 16_383) throw new SizeLimit();
    const lines: string[] = [];
    for (let r = s.r; r <= e.r; r++) {
      if (sheet["!rows"]?.[r]?.hidden) continue;
      const row: string[] = [];
      for (let c = s.c; c <= e.c; c++) {
        if (sheet["!cols"]?.[c]?.hidden) continue;
        const cell =
          sheet["!data"]?.[r]?.[c] ??
          (sheet[utils.encode_cell({ r, c })] as CellObject | undefined);
        const value = cell?.w ?? String(cell?.v ?? "");
        characters -= value.length + 1;
        if (characters < 0) throw new SizeLimit();
        row.push(value.replace(/[\t\r\n]/g, " "));
      }
      if (row.some(Boolean)) lines.push(`${String(r + 1)}\t${row.join("\t")}`);
    }
    if (lines.length)
      parts.push({ kind: "sheet", name, text: lines.join("\n") });
  }
  return { kind: "sheets", parts };
}

// Обрабатываем только необходимые части документа. В SheetJS передаём
// заново собранный архив без вложенных объектов и исходных ZIP-заголовков.
function unpack(bytes: Uint8Array, format: string): Record<string, Uint8Array> {
  const sizes = new Map<string, number>();
  let total = 0;
  const entries = unzipSync(bytes, {
    filter: ({ name, size, originalSize, compression }) => {
      total += originalSize;
      if (
        sizes.size >= 512 ||
        total > 2 * maximumDocumentPreviewBytes ||
        originalSize > 1024 * 1024 + size * 200
      )
        throw new SizeLimit();
      if (
        sizes.has(name) ||
        !Number.isSafeInteger(originalSize) ||
        name.length > 512 ||
        name.startsWith("/") ||
        name.includes("..") ||
        name.includes("\\") ||
        (compression === 0 && size !== originalSize)
      )
        throw new Error("Invalid archive entry");
      sizes.set(name, originalSize);
      switch (format) {
        case "docx":
          return name === "word/document.xml";
        case "pptx":
          return slidePattern.test(name);
        case "odt":
          return name === "content.xml";
        case "ods":
          return [
            "content.xml",
            "META-INF/manifest.xml",
            "styles.xml",
          ].includes(name);
        case "xlsx":
          return /^(\[Content_Types\]\.xml|_rels\/\.rels|xl\/(_rels\/workbook\.xml\.rels|(metadata|sharedStrings|styles|workbook|worksheets\/sheet\d+)\.xml))$/.test(
            name,
          );
        default:
          return false;
      }
    },
  });
  let tags = 0;
  for (const [name, entry] of Object.entries(entries)) {
    if (sizes.get(name) !== entry.length)
      throw new Error("Truncated archive member");
    if (entry.byteLength > 8 * 1024 * 1024) throw new SizeLimit();
    const xml = new TextDecoder("utf-8", { fatal: true }).decode(entry);
    if (/<!DOCTYPE|<!ENTITY/i.test(xml))
      throw new Error("Unsupported document declaration");
    for (
      let offset = xml.indexOf("<");
      offset !== -1;
      offset = xml.indexOf("<", offset + 1)
    ) {
      if (++tags > (format === "xlsx" ? 300_000 : 100_000))
        throw new SizeLimit();
    }
    if (format === "ods") {
      // Не позволяем короткой записи OpenDocument породить миллионы ячеек.
      let rowMultiplier = 1;
      let columns = tags;
      for (const repeat of xml.matchAll(
        /number-(columns|rows)-repeated\s*=\s*["']([^"']*)["']/gi,
      )) {
        const value = Number(repeat[2]);
        if (!Number.isSafeInteger(value) || value < 1 || value > 1024)
          throw new SizeLimit();
        if (repeat[1]?.toLowerCase() === "rows")
          rowMultiplier = Math.max(rowMultiplier, value);
        else columns += value;
        if (columns * rowMultiplier > maxCells) throw new SizeLimit();
      }
    }
  }
  return entries;
}

function extract(bytes: Uint8Array, format: string): OfficeImportResult {
  if (format === "xls" || format === "doc") {
    if (![208, 207, 17, 224, 161, 177, 26, 225].every((v, i) => bytes[i] === v))
      throw new Error("Invalid compound file");
    if (format === "xls") return spreadsheet(bytes);
    const container = CFB as {
      read(
        bytes: Uint8Array,
        options: { type: "array" },
      ): Parameters<typeof readBinaryWordText>[0];
    };
    const text = readBinaryWordText(container.read(bytes, { type: "array" }));
    if (text.length > maxCharacters) throw new SizeLimit();
    return { kind: "doc", text };
  }
  const entries = unpack(bytes, format);
  if (format === "xlsx" || format === "ods") {
    if (
      format === "ods" ? !entries["content.xml"] : !entries["xl/workbook.xml"]
    )
      throw new Error("Workbook missing");
    return spreadsheet(zipSync(entries, { level: 0 }));
  }
  if (format === "pptx") {
    const slides = Object.entries(entries)
      .map(([key, bytes]) => ({
        name: slidePattern.exec(key)?.[1] ?? "",
        xml: new TextDecoder().decode(bytes),
      }))
      .sort((a, b) => Number(a.name) - Number(b.name));
    if (slides.length > 500) throw new SizeLimit();
    return { kind: "pptx", slides };
  }
  const body = entries[format === "docx" ? "word/document.xml" : "content.xml"];
  if (!body) throw new Error("Document body missing");
  return {
    kind: format === "docx" ? "docx" : "odt",
    xml: new TextDecoder().decode(body),
  };
}

self.onmessage = ({
  data,
}: MessageEvent<{ format: string; bytes: ArrayBuffer }>) => {
  try {
    self.postMessage(extract(new Uint8Array(data.bytes), data.format));
  } catch (error) {
    self.postMessage({
      kind: "error",
      reason: error instanceof SizeLimit ? "large" : "invalid",
    } satisfies OfficeImportResult);
  }
};
