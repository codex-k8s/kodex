import { CFB, read, utils, type CellObject, type WorkBook } from "xlsx";
import {
  paginateWordText,
  readBinaryWordText,
} from "@/shared/lib/document-preview";

export type OfficePreviewRequest =
  | { kind: "doc"; bytes: ArrayBuffer }
  | { kind: "spreadsheet"; bytes: ArrayBuffer }
  | { kind: "sheet"; name: string; part: number; print: boolean };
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
      firstRow: number;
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

function preview(request: OfficePreviewRequest): OfficePreviewResult {
  if (request.kind === "doc") {
    const container = compoundFile.read(new Uint8Array(request.bytes), {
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
  if (!visibleSheets.includes(request.name)) return { kind: "error" };
  const rowsPerPart = request.print ? 36 : 80;
  const columnsPerPart = request.print ? 6 : 40;
  const sheet = workbook?.Sheets[request.name];
  const rows: string[][] = [];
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
  const dense = sheet["!data"];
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
