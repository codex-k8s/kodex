import { CFB, read, utils, type WorkBook } from "xlsx";
import { paginateWordText, readBinaryWordText } from "./document-preview";

export type OfficePreviewRequest =
  | { kind: "doc" | "spreadsheet"; bytes: ArrayBuffer }
  | { kind: "sheet"; name: string; part: number };
export type OfficePreviewResult =
  | { kind: "doc"; pages: string[] }
  | { kind: "spreadsheet"; names: string[] }
  | {
      kind: "sheet";
      name: string;
      part: number;
      columns: string[];
      rows: string[][];
      firstRow: number;
      totalParts: number;
    }
  | { kind: "error" };

let workbook: WorkBook | undefined;
let visibleSheets: string[] = [];
const rowsPerPart = 80;
const columnsPerPart = 40;

function preview(request: OfficePreviewRequest): OfficePreviewResult {
  if (request.kind === "doc") {
    const container = CFB.read(new Uint8Array(request.bytes), {
      type: "array",
    });
    return {
      kind: "doc",
      pages: paginateWordText(readBinaryWordText(container)),
    };
  }
  if (request.kind === "spreadsheet") {
    workbook = read(new Uint8Array(request.bytes), {
      type: "array",
      cellFormula: false,
      cellHTML: false,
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
  if (request.kind !== "sheet" || !visibleSheets.includes(request.name))
    return { kind: "error" };
  const sheet = workbook?.Sheets[request.name];
  const rows: string[][] = [];
  const columns: string[] = [];
  if (!sheet?.["!ref"])
    return {
      kind: "sheet",
      name: request.name,
      part: 0,
      columns,
      rows,
      firstRow: 1,
      totalParts: 1,
    };
  const range = utils.decode_range(sheet["!ref"]);
  const rowParts = Math.ceil((range.e.r - range.s.r + 1) / rowsPerPart);
  const columnParts = Math.ceil((range.e.c - range.s.c + 1) / columnsPerPart);
  const totalParts = rowParts * columnParts;
  if (
    !Number.isSafeInteger(request.part) ||
    request.part < 0 ||
    request.part >= totalParts
  )
    return { kind: "error" };
  const firstRow =
    range.s.r + Math.floor(request.part / columnParts) * rowsPerPart;
  const firstColumn = range.s.c + (request.part % columnParts) * columnsPerPart;
  for (
    let column = firstColumn;
    column <= Math.min(range.e.c, firstColumn + columnsPerPart - 1);
    column++
  )
    columns.push(utils.encode_col(column));
  const dense = sheet["!data"] as
    | Array<Array<{ v?: unknown; w?: string }>>
    | undefined;
  for (
    let row = firstRow;
    row <= Math.min(range.e.r, firstRow + rowsPerPart - 1);
    row++
  ) {
    rows.push(
      columns.map((column, offset) => {
        const cell =
          dense?.[row]?.[firstColumn + offset] ?? sheet[`${column}${row + 1}`];
        return (cell?.w ?? String(cell?.v ?? "")).slice(0, 1000);
      }),
    );
  }
  return {
    kind: "sheet",
    name: request.name,
    part: request.part,
    columns,
    rows,
    firstRow: firstRow + 1,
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
