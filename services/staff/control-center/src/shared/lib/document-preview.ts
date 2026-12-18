import { canonicalEncoding, unicodeEncoding } from "./preview-encoding";
import { unzipSync } from "fflate";

export const maximumDocumentPreviewBytes = 16 * 1024 * 1024;
const wordNamespace =
  "http://schemas.openxmlformats.org/wordprocessingml/2006/main";
export const documentPreviewKinds = new Map([
  ["application/pdf", "pdf"],
  ["application/msword", "doc"],
  ["application/vnd.oasis.opendocument.text", "odt"],
  ["application/vnd.oasis.opendocument.spreadsheet", "spreadsheet"],
  ["application/vnd.ms-powerpoint", "ppt"],
  [
    "application/vnd.openxmlformats-officedocument.presentationml.presentation",
    "pptx",
  ],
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
export type OfficePdfKind = "doc" | "docx" | "ppt" | "pptx";
export type DocumentPreviewKind = "pdf" | "odt" | OfficePdfKind | "spreadsheet";
export function documentPreviewKind(
  mediaType: string,
): DocumentPreviewKind | undefined {
  return (documentPreviewKinds as ReadonlyMap<string, DocumentPreviewKind>).get(
    mediaType,
  );
}

// Без сохранённой разметки приблизительно делим текст на страницы.
const pageSize = 52 * 90;
export function paginateWordText(text: string): string[] {
  const savedPages = text
    .split("\f")
    .map((page) => page.trim())
    .filter(Boolean);
  if (savedPages.length > 1) return savedPages;
  const pages: string[] = [];
  let remainder = savedPages[0] ?? "";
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

export interface WordSpan {
  text: string;
  bold?: boolean;
  italic?: boolean;
  underline?: boolean;
}
export type WordBlock =
  | { kind: "paragraph"; spans: WordSpan[] }
  | { kind: "table"; rows: WordSpan[][][] };

export function readDocxPages(bytes: Uint8Array): WordBlock[][] {
  return docxPagesFromXml(readOfficeXml(bytes, "word/document.xml"));
}

function readOfficeXml(bytes: Uint8Array, name: string): XMLDocument {
  const entry = unzipSync(bytes, {
    filter: (file) =>
      file.name === name && file.originalSize <= maximumDocumentPreviewBytes,
  })[name];
  if (!entry) throw new Error("Document body unavailable");
  const declaration = new TextDecoder("ascii").decode(entry.subarray(0, 200));
  const declared = canonicalEncoding(
    /^<\?xml[^>]+encoding=["']([^"']+)/i.exec(declaration)?.[1],
  );
  const encoding =
    unicodeEncoding(entry) ??
    declared ??
    (entry[0] === 0 && entry[1] === 60
      ? "utf-16be"
      : entry[0] === 60 && entry[1] === 0
        ? "utf-16le"
        : "utf-8");
  return parseDocumentXml(
    new TextDecoder(encoding, { fatal: true }).decode(entry),
  );
}

export function parseDocumentXml(text: string): XMLDocument {
  if (/<!DOCTYPE|<!ENTITY/i.test(text))
    throw new Error("Unsupported document declaration");
  const document = new DOMParser().parseFromString(text, "application/xml");
  if (document.doctype || document.querySelector("parsererror"))
    throw new Error("Invalid document XML");
  return document;
}

function wordPropertyEnabled(element: Element): boolean {
  return !["0", "false", "off", "none"].includes(
    element.getAttributeNS(wordNamespace, "val") ?? "",
  );
}

// Переносим только текст и явно разрешённые признаки оформления. Отношения
// документа, ссылки, макросы и произвольная разметка в DOM не попадают.
function paragraphSpans(paragraph: Element): WordSpan[] {
  const spans: WordSpan[] = [];
  let format: Omit<WordSpan, "text"> = {};
  for (const element of paragraph.getElementsByTagNameNS(wordNamespace, "*")) {
    switch (element.localName) {
      case "r":
        format = {};
        break;
      case "b":
        format.bold = wordPropertyEnabled(element);
        break;
      case "i":
        format.italic = wordPropertyEnabled(element);
        break;
      case "u":
        format.underline = wordPropertyEnabled(element);
        break;
      case "t":
        if (element.childElementCount)
          throw new Error("Unexpected Word text element");
        spans.push({ ...format, text: element.textContent });
        break;
      case "tab":
        spans.push({ text: "\t" });
        break;
      case "lastRenderedPageBreak":
      case "pageBreakBefore":
        if (wordPropertyEnabled(element)) spans.push({ text: "\f" });
        break;
      case "br":
        spans.push({
          text:
            element.getAttributeNS(wordNamespace, "type") === "page"
              ? "\f"
              : "\n",
        });
        break;
    }
  }
  return spans;
}

function wordAncestor(element: Element, name: string): Element | undefined {
  for (
    let parent = element.parentElement;
    parent;
    parent = parent.parentElement
  ) {
    if (parent.namespaceURI === wordNamespace && parent.localName === name)
      return parent;
  }
}

export function docxPagesFromXml(document: XMLDocument): WordBlock[][] {
  const body = document.getElementsByTagNameNS(wordNamespace, "body")[0];
  if (!body) throw new Error("Invalid document body");
  const pages: WordBlock[][] = [];
  let page: WordBlock[] = [];
  let rows: WordSpan[][][] = [];
  let row: WordSpan[][] = [];
  let cell: WordSpan[] = [];
  let currentTable: Element | undefined;
  let currentRow: Element | undefined;
  let currentCell: Element | undefined;
  const next = () => {
    if (page.length) pages.push(page);
    page = [];
    currentTable = currentRow = currentCell = undefined;
  };
  for (const paragraph of body.getElementsByTagNameNS(wordNamespace, "p")) {
    if (wordAncestor(paragraph, "p")) continue;
    const table = wordAncestor(paragraph, "tbl");
    const tr = wordAncestor(paragraph, "tr");
    const tc = wordAncestor(paragraph, "tc");
    let spans: WordSpan[] | undefined;
    const content = paragraphSpans(paragraph);
    if (!content.length && tc) content.push({ text: "" });
    for (const span of content) {
      if (span.text === "\f") {
        next();
        spans = undefined;
        continue;
      }
      if (!spans && table && tr && tc) {
        if (currentTable !== table) {
          currentTable = table;
          rows = [];
          page.push({ kind: "table", rows });
        }
        if (currentRow !== tr) {
          currentRow = tr;
          row = [];
          rows.push(row);
        }
        if (currentCell !== tc) {
          currentCell = tc;
          cell = [];
          row.push(cell);
        } else if (cell.length) cell.push({ text: "\n" });
        spans = cell;
      }
      if (!spans) {
        spans = [];
        page.push({ kind: "paragraph", spans });
      }
      spans.push(span);
    }
  }
  next();
  return splitLongDocument(pages);
}

function splitLongDocument(pages: WordBlock[][]): WordBlock[][] {
  if (pages.length !== 1 || !pages[0]) return pages;
  // Если Word не сохранил разрывы, переносим целые абзацы и таблицы.
  const chunks: WordBlock[][] = [];
  let length = 0;
  let chunk: WordBlock[] = [];
  for (const block of pages[0]) {
    const spans = block.kind === "table" ? block.rows.flat(2) : block.spans;
    const size = spans.reduce((total, span) => total + span.text.length, 1);
    if (chunk.length && length + size > pageSize) {
      chunks.push(chunk);
      chunk = [];
      length = 0;
    }
    length += size;
    chunk.push(block);
  }
  return [...chunks, chunk];
}

// Для OpenDocument читаем только текстовую часть архива. Внешние ссылки,
// объекты, обработчики и стили документа в DOM приложения не попадают.
export function readOdtPages(bytes: Uint8Array): WordBlock[][] {
  const office = "urn:oasis:names:tc:opendocument:xmlns:office:1.0";
  const text = "urn:oasis:names:tc:opendocument:xmlns:text:1.0";
  const tables = "urn:oasis:names:tc:opendocument:xmlns:table:1.0";
  const document = readOfficeXml(bytes, "content.xml");
  const body = document.getElementsByTagNameNS(office, "body")[0];
  const root = body?.getElementsByTagNameNS(office, "text")[0];
  if (!root) throw new Error("Missing OpenDocument text");
  const page: WordBlock[] = [];
  let budget = maximumDocumentPreviewBytes;
  let rows: WordSpan[][][] | undefined;
  let row: WordSpan[][] | undefined;
  let cell: WordSpan[] | undefined;
  let paragraph: WordSpan[] | undefined;
  function visit(node: Node, depth: number) {
    if (depth > 128) throw new Error("Document nesting limit exceeded");
    if (node.nodeType === 3 || node.nodeType === 4) {
      if (paragraph && node.nodeValue) paragraph.push({ text: node.nodeValue });
      return;
    }
    if (node.nodeType !== 1) return;
    const element = node as Element;
    const tag = element.localName;
    const ns = element.namespaceURI;
    if (ns === office && tag !== "text") return;
    const outer = { rows, row, cell, paragraph };
    if (ns === tables) {
      if (tag === "table") {
        rows = [];
        row = cell = paragraph = undefined;
        page.push({ kind: "table", rows });
      } else if (tag === "table-row" && rows) {
        row = [];
        rows.push(row);
      } else if (tag === "table-cell" && row) {
        cell = [];
        row.push(cell);
      }
    } else if (ns === text) {
      if (tag === "h" || tag === "p") {
        if (cell) {
          if (cell.length) cell.push({ text: "\n" });
          paragraph = cell;
        } else {
          paragraph = [];
          page.push({ kind: "paragraph", spans: paragraph });
        }
      } else if (tag === "s" && paragraph) {
        const spaces = Number(element.getAttributeNS(text, "c") ?? 1);
        if (!Number.isSafeInteger(spaces) || spaces <= 0 || spaces > budget)
          throw new Error("Invalid OpenDocument space count");
        budget -= spaces;
        paragraph.push({ text: " ".repeat(spaces) });
      } else if (tag === "line-break" || tag === "tab")
        paragraph?.push({ text: tag === "tab" ? "\t" : "\n" });
    }
    for (const child of element.childNodes) visit(child, depth + 1);
    ({ rows, row, cell, paragraph } = outer);
  }
  visit(root, 0);
  return splitLongDocument(page.length ? [page] : []);
}

interface CompoundFile {
  FullPaths: string[];
  FileIndex: Array<{ content?: Uint8Array }>;
}

interface WordTextPiece {
  start: number;
  offset: number;
  characterBytes: number;
}

interface WordTextRange {
  from: number;
  to: number;
}

const wordFormattingPageBytes = 512;
const wordParagraphDescriptorBytes = 13;
const paragraphOperandBytes = [1, 1, 2, 4, 2, 2, 0, 3];

// MS-DOC 2.9.175. Читаем только прямой разрыв перед абзацем.
function paragraphHasPageBreak(
  word: DataView,
  offset: number,
  pageEnd: number,
): boolean {
  if (offset >= pageEnd) return false;
  const count = word.getUint8(offset);
  const start = offset + (count ? 1 : 2);
  if (start >= pageEnd) return false;
  const size = count ? 2 * count - 1 : 2 * word.getUint8(offset + 1);
  const end = start + size;
  if (size < 2 || end > pageEnd) return false;

  let pageBreak = false;
  // Первые два байта GrpPrlAndIstd содержат индекс стиля.
  for (let cursor = start + 2; cursor < end; ) {
    if (cursor + 3 > end) return false;
    const modifier = word.getUint16(cursor, true);
    cursor += 2;
    const operand = word.getUint8(cursor);
    const encoding = modifier >>> 13;
    // У этих переменных операндов отдельный формат. Сохраняем текст страницы.
    if (modifier === 0xd608 || modifier === 0xc615) return false;
    const bytes =
      encoding === 6 ? operand + 1 : paragraphOperandBytes[encoding];
    if (bytes === undefined || cursor + bytes > end) return false;
    if (modifier === 0x2407) pageBreak = operand === 1;
    cursor += bytes;
  }
  return pageBreak;
}

// MS-DOC 2.8.6 и 2.9.174. Упорядоченные диапазоны относятся к последнему
// символу абзаца в WordDocument, включая абзацы, пересекающие границу Pcd.
function wordParagraphBreakRanges(
  word: DataView,
  table: DataView,
): WordTextRange[] {
  const offset = word.getUint32(0x102, true);
  const size = word.getUint32(0x106, true);
  const entries = (size - 4) / 8;
  if (
    offset === 0 ||
    !Number.isInteger(entries) ||
    entries < 1 ||
    offset + size > table.byteLength ||
    entries * wordFormattingPageBytes > word.byteLength
  )
    return [];

  const ranges: WordTextRange[] = [];
  const pages = new Set<number>();
  const pageNumbers = offset + (entries + 1) * 4;
  for (let index = 0; index < entries; index++) {
    const lower = table.getUint32(offset + index * 4, true);
    const upper = table.getUint32(offset + (index + 1) * 4, true);
    const page =
      (table.getUint32(pageNumbers + index * 4, true) & 0x3fffff) *
      wordFormattingPageBytes;
    const pageEnd = page + wordFormattingPageBytes - 1;
    if (lower >= upper || pageEnd >= word.byteLength || pages.has(page))
      return [];
    pages.add(page);

    const paragraphs = word.getUint8(pageEnd);
    const descriptors = page + (paragraphs + 1) * 4;
    const properties = descriptors + paragraphs * wordParagraphDescriptorBytes;
    if (properties > pageEnd) return [];
    for (let paragraph = 0; paragraph < paragraphs; paragraph++) {
      const from = word.getUint32(page + paragraph * 4, true);
      const to = word.getUint32(page + (paragraph + 1) * 4, true);
      if (from >= to || from < lower || to > upper || to > word.byteLength)
        return [];
      const property =
        page +
        2 *
          word.getUint8(descriptors + paragraph * wordParagraphDescriptorBytes);
      if (
        property >= properties &&
        paragraphHasPageBreak(word, property, pageEnd)
      )
        ranges.push({ from, to });
    }
  }
  return ranges;
}

function hasWordParagraphBreak(
  ranges: WordTextRange[],
  offset: number,
): boolean {
  let low = 0;
  let high = ranges.length;
  while (low < high) {
    const middle = Math.floor((low + high) / 2);
    const range = ranges[middle];
    if (!range) return false;
    if (offset < range.from) high = middle;
    else if (offset >= range.to) low = middle + 1;
    else return true;
  }
  return false;
}

function insertWordParagraphBreaks(
  text: string,
  pieces: WordTextPiece[],
  ranges: WordTextRange[],
): string {
  const pages: string[] = [];
  let pieceIndex = 0;
  let paragraphStart = 0;
  let pageStart = 0;
  for (
    let end = text.indexOf("\r");
    end >= 0;
    end = text.indexOf("\r", end + 1)
  ) {
    for (let next = pieces[pieceIndex + 1]; next && next.start <= end; ) {
      pieceIndex++;
      next = pieces[pieceIndex + 1];
    }
    const piece = pieces[pieceIndex];
    if (!piece) return text;
    const offset = piece.offset + (end - piece.start) * piece.characterBytes;
    if (paragraphStart > pageStart && hasWordParagraphBreak(ranges, offset)) {
      pages.push(text.slice(pageStart, paragraphStart));
      pageStart = paragraphStart;
    }
    paragraphStart = end + 1;
  }
  pages.push(text.slice(pageStart));
  return pages.join("\f");
}

// Read only the main story from the Word 97+ text piece table (MS-DOC 2.4.1).
// The preview never opens hyperlinks, fields, embedded objects or VBA streams.
export function readBinaryWordText(
  container: CompoundFile,
  encoding?: string,
): string {
  const root = container.FullPaths[0];
  if (root === undefined) throw new Error("Word stream missing");
  const getStream = (name: string) => {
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
  const pieces: WordTextPiece[] = [];
  const unicode = new TextDecoder("utf-16le");
  const language = word.getUint16(6, true) & 0x3ff;
  const cyrillic = [2, 25, 34, 35, 47, 63, 64, 68].includes(language);
  const singleByte = new TextDecoder(
    encoding || (cyrillic ? "windows-1251" : "windows-1252"),
  );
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
    pieces.push({
      start: from,
      offset: fileOffset,
      characterBytes: single ? 1 : 2,
    });
    last = to;
  }
  if (last !== mainLength) throw new Error("Incomplete Word text");
  const body = text.join("");
  const ranges = wordParagraphBreakRanges(word, table);
  const content =
    ranges.length && body.length === mainLength
      ? insertWordParagraphBreaks(body, pieces, ranges)
      : body;
  // Field instructions are hidden, while the saved field result remains text.
  /* eslint-disable no-control-regex -- управляющие символы описаны в MS-DOC. */
  return content
    .replace(/\x13[^\x14\x15]*\x14/g, "")
    .replace(/\x13[^\x15]*\x15/g, "")
    .replace(/\r|\x0b/g, "\n")
    .replace(/[\x00-\x08\x0e-\x1f]/g, "");
  /* eslint-enable no-control-regex */
}
