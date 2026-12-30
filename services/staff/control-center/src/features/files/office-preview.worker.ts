import { unzipSync } from "fflate";
import { legacyExcelPage } from "./legacy-excel";
import * as codepages from "xlsx/dist/cpexcel.full.mjs";
import {
  CFB,
  read,
  set_cptable,
  utils,
  type CellObject,
  type WorkBook,
} from "xlsx";
import {
  paginateWordText,
  readBinaryWordText,
} from "@/shared/lib/document-preview";

set_cptable(codepages);

export type OfficePreviewRequest =
  | { kind: "doc"; bytes: ArrayBuffer; encoding?: string }
  | { kind: "spreadsheet"; bytes: ArrayBuffer; encoding?: string }
  | {
      kind: "sheet";
      name: string;
      part: number;
      print: boolean;
      rowOffset?: number;
      columnOffset?: number;
    };
type CellFill = { backgroundColor: string; color: string };
type SheetFills = Record<number, Record<number, CellFill>>;

// Из оформления книги переносим только цвет сплошной заливки.
// Контрастный текст остаётся читаемым независимо от темы интерфейса.
function solidFill(style: unknown): CellFill | undefined {
  const pattern = style as
    | { patternType?: unknown; fgColor?: { rgb?: unknown } }
    | undefined;
  const rgb = pattern?.fgColor?.rgb;
  if (
    pattern?.patternType !== "solid" ||
    typeof rgb !== "string" ||
    !/^[0-9a-f]{6}$/i.test(rgb)
  )
    return;
  const linear = (index: number) => {
    const channel = parseInt(rgb.slice(index, index + 2), 16) / 255;
    return channel <= 0.04045
      ? channel / 12.92
      : ((channel + 0.055) / 1.055) ** 2.4;
  };
  const luminance =
    0.2126 * linear(0) + 0.7152 * linear(2) + 0.0722 * linear(4);
  return {
    backgroundColor: `#${rgb}`,
    color: luminance > 0.179 ? "#000" : "#fff",
  };
}

export type OfficePreviewResult =
  | { kind: "doc"; pages: string[] }
  | { kind: "spreadsheet"; names: string[] }
  | {
      kind: "sheet";
      name: string;
      part: number;
      print: boolean;
      columns: string[];
      rows: string[][];
      fills?: SheetFills;
      firstRow: number;
      rowCount: number;
      rowOffset: number;
      columnOffset: number;
      offsets?: number[];
      totalParts: number;
    }
  | { kind: "error" };

let workbook: WorkBook | undefined;
let visibleSheets: string[] = [];

const compoundFile = CFB as {
  read(
    bytes: Uint8Array,
    options: { type: "array" },
  ): Parameters<typeof readBinaryWordText>[0];
};

// SheetJS при cellStyles принудительно включает sheetStubs. В ODS это
// разворачивает повторяющиеся пустые диапазоны, в XLS создаёт пустые ячейки.
// Проверяем только каталог ZIP без распаковки. Маркеры OpenDocument имеют
// приоритет так же, как при выборе обработчика книги в SheetJS.
function isXmlWorkbook(bytes: Uint8Array): boolean {
  if (
    bytes[0] !== 0x50 ||
    bytes[1] !== 0x4b ||
    bytes[2] !== 3 ||
    bytes[3] !== 4
  )
    return false;
  const markers = { workbook: false, types: false, other: false };
  unzipSync(bytes, {
    filter: ({ name }) => {
      const key = name.toLowerCase().replaceAll("\\", "/");
      if (key === "xl/workbook.xml") markers.workbook = true;
      if (key === "[content_types].xml") markers.types = true;
      if (
        key === "meta-inf/manifest.xml" ||
        key === "objectdata.xml" ||
        key === "index/document.iwa" ||
        key === "xl/workbook.bin"
      )
        markers.other = true;
      return false;
    },
  });
  return markers.types && markers.workbook && !markers.other;
}

function preview(request: OfficePreviewRequest): OfficePreviewResult {
  if (request.kind === "doc") {
    const container = compoundFile.read(new Uint8Array(request.bytes), {
      type: "array",
    });
    return {
      kind: "doc",
      pages: paginateWordText(readBinaryWordText(container, request.encoding)),
    };
  }
  if (request.kind === "spreadsheet") {
    let bytes = new Uint8Array(request.bytes);
    let codepage: number | undefined;
    if (bytes[0] === 0xd0 && bytes[1] === 0xcf) {
      const archive = compoundFile.read(bytes, { type: "array" });
      const root = archive.FullPaths[0];
      if (!root) return { kind: "error" };
      const stream =
        archive.FileIndex[
          archive.FullPaths.findIndex(
            (path) => path === root + "Book" || path === root + "Workbook",
          )
        ]?.content;
      if (stream) {
        const copy = new Uint8Array(stream);
        codepage = legacyExcelPage(copy, request.encoding);
        if (codepage) bytes = copy;
      }
    } else if (bytes[0] === 9)
      codepage = legacyExcelPage(bytes, request.encoding);
    workbook = read(bytes, {
      codepage,
      type: "array",
      cellFormula: false,
      cellHTML: false,
      cellStyles: isXmlWorkbook(bytes),
      bookVBA: false,
      bookDeps: false,
      dense: true,
      nodim: true,
    });
    visibleSheets = workbook.SheetNames.filter(
      (_, index) => !workbook?.Workbook?.Sheets?.[index]?.Hidden,
    );
    if (!visibleSheets.length) return { kind: "error" };
    return { kind: "spreadsheet", names: visibleSheets };
  }
  if (!visibleSheets.includes(request.name)) return { kind: "error" };
  const rowsPerPart = request.print ? 36 : 80;
  const columnsPerPart = request.print ? 6 : 40;
  const sheet = workbook?.Sheets[request.name];
  const rows: string[][] = [];
  const fills: SheetFills = {};
  const columns: string[] = [];
  if (!sheet?.["!ref"])
    return {
      kind: "sheet",
      name: request.name,
      part: 0,
      print: request.print,
      columns,
      rows,
      firstRow: 1,
      rowCount: 0,
      rowOffset: 0,
      columnOffset: 0,
      totalParts: 1,
    };
  const range = utils.decode_range(sheet["!ref"]);
  const rowParts = Math.ceil((range.e.r - range.s.r + 1) / rowsPerPart);
  const columnParts = Math.ceil((range.e.c - range.s.c + 1) / columnsPerPart);
  const totalParts = request.print ? rowParts * columnParts : 1;
  const rowCount = range.e.r - range.s.r + 1;
  const columnCount = range.e.c - range.s.c + 1;
  const rowOffset = request.print
    ? Math.floor(request.part / columnParts) * rowsPerPart
    : (request.rowOffset ?? 0);
  const columnOffset = request.print
    ? (request.part % columnParts) * columnsPerPart
    : (request.columnOffset ?? 0);
  if (
    rowCount > 1048576 ||
    columnCount > 16384 ||
    !Number.isSafeInteger(rowOffset) ||
    !Number.isSafeInteger(columnOffset) ||
    rowOffset < 0 ||
    columnOffset < 0 ||
    rowOffset >= rowCount ||
    columnOffset >= columnCount
  )
    return { kind: "error" };
  if (
    !Number.isSafeInteger(request.part) ||
    request.part < 0 ||
    request.part >= totalParts
  )
    return { kind: "error" };
  const firstRow = range.s.r + rowOffset;
  const firstColumn = range.s.c + columnOffset;
  const dense = sheet["!data"];
  // Ширины фиксируются по первой выборке и не меняются во время прокрутки.
  let offsets: number[] | undefined;
  if (!request.print && !rowOffset && !columnOffset) {
    offsets = [0];
    let x = 0;
    for (let i = range.s.c; i <= range.e.c; i++) {
      let width = 96;
      for (let r = range.s.r; r <= Math.min(range.e.r, range.s.r + 39); r++) {
        const cell = dense?.[r]?.[i];
        if (cell)
          width = Math.min(
            560,
            Math.max(width, 24 + 8 * String(cell.w ?? cell.v ?? "").length),
          );
      }
      x += width;
      offsets.push(x);
    }
  }
  for (
    let column = firstColumn;
    column <= Math.min(range.e.c, firstColumn + columnsPerPart - 1);
    column++
  )
    columns.push(utils.encode_col(column));
  for (
    let row = firstRow;
    row <= Math.min(range.e.r, firstRow + rowsPerPart - 1);
    row++
  ) {
    rows.push(
      columns.map((column, offset) => {
        const address = `${column}${String(row + 1)}`;
        const cell =
          dense?.[row]?.[firstColumn + offset] ??
          (sheet[address] as CellObject | undefined);
        const fill = solidFill(cell?.s);
        if (fill) (fills[row - firstRow] ??= {})[offset] = fill;
        return (cell?.w ?? String(cell?.v ?? "")).slice(0, 1000);
      }),
    );
  }
  return {
    kind: "sheet",
    name: request.name,
    part: request.part,
    print: request.print,
    columns,
    rows,
    fills,
    firstRow: firstRow + 1,
    rowOffset,
    columnOffset,
    rowCount,
    offsets,
    totalParts,
  };
}

self.onmessage = ({ data }: MessageEvent<OfficePreviewRequest>) => {
  try {
    self.postMessage(preview(data));
  } catch {
    self.postMessage({ kind: "error" } satisfies OfficePreviewResult);
  }
};
