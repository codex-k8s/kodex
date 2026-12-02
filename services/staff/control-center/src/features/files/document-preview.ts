import { unzipSync } from "fflate";

export const maximumDocumentPreviewBytes = 16 * 1024 * 1024;
const wordNamespace =
  "http://schemas.openxmlformats.org/wordprocessingml/2006/main";
export const documentPreviewKinds = new Map([
  ["application/pdf", "pdf"],
  ["application/msword", "doc"],
  [
    "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
    "docx",
  ],
  ["application/vnd.ms-excel", "spreadsheet"],
  [
    "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
    "spreadsheet",
  ],
] as const);
export type DocumentPreviewKind = "pdf" | "doc" | "docx" | "spreadsheet";
export function documentPreviewKind(
  mediaType: string,
): DocumentPreviewKind | undefined {
  return (documentPreviewKinds as ReadonlyMap<string, DocumentPreviewKind>).get(
    mediaType,
  );
}

// Preview text uses saved page breaks where available. Pages that have no saved
// layout are divided by a fixed text budget rather than loading fonts or links.
export function paginateWordText(text: string): string[] {
  const savedPages = text
    .split("\f")
    .map((page) => page.trim())
    .filter(Boolean);
  if (savedPages.length > 1) return savedPages;
  const pages: string[] = [];
  let remainder = savedPages[0] ?? "";
  const pageSize = 52 * 90;
  while (remainder.length > pageSize) {
    const threshold = pageSize / 2;
    const paragraph = remainder.lastIndexOf("\n", pageSize);
    const space = remainder.lastIndexOf(" ", pageSize);
    const boundary =
      paragraph >= threshold
        ? paragraph
        : space >= threshold
          ? space
          : pageSize;
    pages.push(remainder.slice(0, boundary));
    remainder = remainder.slice(boundary).trimStart();
  }
  return [...pages, remainder];
}

export function readDocxPages(bytes: Uint8Array): string[] {
  const name = "word/document.xml";
  const entry = unzipSync(bytes, {
    filter: (file) =>
      file.name === name && file.originalSize <= maximumDocumentPreviewBytes,
  })[name];
  if (!entry) throw new Error("Document body unavailable");
  const text = new TextDecoder().decode(entry);
  if (/<!DOCTYPE|<!ENTITY/i.test(text))
    throw new Error("Unsupported document declaration");
  const document = new DOMParser().parseFromString(text, "application/xml");
  const body = document.getElementsByTagNameNS(wordNamespace, "body")[0];
  if (document.doctype || !body) throw new Error("Invalid document body");
  let content = "";
  for (const element of body.getElementsByTagNameNS(wordNamespace, "*")) {
    switch (element.localName) {
      case "p":
        content += "\n";
        break;
      case "t":
        content += element.textContent;
        break;
      case "tab":
        content += "\t";
        break;
      case "lastRenderedPageBreak":
        content += "\f";
        break;
      case "pageBreakBefore":
        if (
          !["0", "false", "off"].includes(
            element.getAttributeNS(wordNamespace, "val") ?? "",
          )
        )
          content += "\f";
        break;
      case "br":
        content +=
          element.getAttributeNS(wordNamespace, "type") === "page"
            ? "\f"
            : "\n";
        break;
    }
  }
  return paginateWordText(content);
}

interface CompoundFile {
  FullPaths: string[];
  FileIndex: Array<{ content?: Uint8Array }>;
}

// Read only the main story from the Word 97+ text piece table (MS-DOC 2.4.1).
// The preview never opens hyperlinks, fields, embedded objects or VBA streams.
export function readBinaryWordText(container: CompoundFile): string {
  const getStream = (name: string) => {
    const root = container.FullPaths[0];
    const index = container.FullPaths.indexOf(`${root}${name}`);
    const data = container.FileIndex[index]?.content;
    if (!data) throw new Error("Word stream missing");
    return new DataView(data.buffer, data.byteOffset, data.byteLength);
  };
  const word = getStream("WordDocument");
  const flags = word.getUint16(10, true);
  if (
    word.getUint16(0, true) !== 0xa5ec ||
    word.getUint16(2, true) < 0xc1 ||
    flags & 0x8100
  )
    throw new Error("Unsupported Word document");
  const table = getStream(flags & 0x0200 ? "1Table" : "0Table");
  const mainLength = word.getUint32(0x4c, true);
  if (mainLength > maximumDocumentPreviewBytes)
    throw new Error("Word text too large");
  const offset = word.getUint32(0x1a2, true);
  const end = offset + word.getUint32(0x1a6, true);
  if (end > table.byteLength) throw new Error("Invalid Word text range");
  let position = offset;
  while (position + 3 <= end && table.getUint8(position) === 1)
    position += 3 + table.getUint16(position + 1, true);
  if (position + 5 > end || table.getUint8(position) !== 2)
    throw new Error("Invalid Word text table");
  const size = table.getUint32(position + 1, true);
  const start = position + 5;
  const numPieces = (size - 4) / 12;
  if (!Number.isInteger(numPieces) || numPieces < 1 || start + size > end)
    throw new Error("Invalid Word piece count");

  const text: string[] = [];
  const unicode = new TextDecoder("utf-16le");
  const singleByte = new TextDecoder("windows-1252");
  const pieceData = start + (numPieces + 1) * 4;
  let last = 0;
  for (let piece = 0; piece < numPieces && last < mainLength; piece++) {
    const from = table.getUint32(start + piece * 4, true);
    const to = Math.min(
      mainLength,
      table.getUint32(start + (piece + 1) * 4, true),
    );
    const loc = table.getUint32(pieceData + piece * 8 + 2, true);
    const single = Boolean(loc & 0x40000000);
    const fileOffset = (loc & 0x3fffffff) / (single ? 2 : 1);
    const len = (to - from) * (single ? 1 : 2);
    if (
      from !== last ||
      to <= from ||
      !Number.isInteger(fileOffset) ||
      fileOffset + len > word.byteLength
    )
      throw new Error("Invalid Word piece range");
    const data = new Uint8Array(word.buffer, word.byteOffset + fileOffset, len);
    text.push((single ? singleByte : unicode).decode(data));
    last = to;
  }
  if (last !== mainLength) throw new Error("Incomplete Word text");
  // Field instructions are hidden, while the saved field result remains text.
  return text
    .join("")
    .replace(/\x13[^\x14\x15]*\x14/g, "")
    .replace(/\x13[^\x15]*\x15/g, "")
    .replace(/\r|\x0b/g, "\n")
    .replace(/[\x00-\x08\x0e-\x1f]/g, "");
}
