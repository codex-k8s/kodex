import { describe, expect, it } from "vitest";
import { legacyExcelPage } from "./legacy-excel";
import { readPreviewText } from "@/shared/lib/preview-encoding";
import * as cp from "xlsx/dist/cpexcel.full.mjs";

const paragraph =
  "Таблица отгрузок, номер заказа, дата отправки, артикул и наименование товара, цена за штуку, количество и сумма. ";
function fixture(page?: number) {
  const label = Array.from(cp.utils.encode(1251, paragraph) as Uint8Array);
  const header = [9, 8, 4, 0, 0, 5, 5, 0];
  if (page) header.push(66, 0, 2, 0, page & 255, page >> 8);
  for (let i = 0; i < 22; i++)
    header.push(
      4,
      2,
      label.length + 8,
      0,
      i,
      0,
      0,
      0,
      0,
      0,
      label.length,
      0,
      ...label,
    );
  return Uint8Array.from(header);
}
describe("Кодировка содержимого", () => {
  it("определяет кириллицу в LABEL без CODEPAGE", () => {
    expect(legacyExcelPage(fixture())).toBe(1251);
  });
  it("учитывает CODEPAGE и заменяет неверную только в копии", () => {
    const original = fixture(1252);
    const copy = original.slice();
    expect(legacyExcelPage(copy)).toBe(1252);
    expect(legacyExcelPage(copy, "windows-1251")).toBe(1251);
    expect(legacyExcelPage(copy)).toBe(1251);
    expect(legacyExcelPage(original)).toBe(1252);
  });
  it("не перекодирует Unicode BIFF8", () => {
    const bytes = fixture(1252);
    bytes[5] = 6;
    expect(legacyExcelPage(bytes, "windows-1251")).toBeUndefined();
    expect(bytes[12]).toBe(228);
  });
  it.each([
    [1251, paragraph],
    [1252, "La deuxième pièce est déjà livrée. "],
    [932, "日本語の文章と価格一覧です。"],
    [866, paragraph],
  ] as const)("использует объявленную кодировку %s", async (page, text) => {
    const label =
      page === 932
        ? "shift_jis"
        : page === 866
          ? "ibm866"
          : "windows-" + String(page);
    const input = new Blob(
      [Uint8Array.from(cp.utils.encode(page, text) as Uint8Array)],
      { type: "text/plain;charset=" + label },
    );
    const result = await readPreviewText(input);
    expect(new TextDecoder(result.encoding).decode(result.bytes)).toBe(text);
  });
  it("определяет UTF-16 с BOM и обычный UTF-8", async () => {
    expect(
      (
        await readPreviewText(
          new Blob([new Uint8Array([0xfe, 0xff, 0x04, 0x10])]),
        )
      ).encoding,
    ).toBe("utf-16be");
    expect((await readPreviewText(new Blob([paragraph]))).encoding).toBe(
      "utf-8",
    );
  });
  it("различает совпадающие последовательности по объявлению и BOM", async () => {
    const type = "text/plain;charset=windows-1252";
    const ambiguous = new Uint8Array([0xc3, 0xa9]);
    expect(
      (await readPreviewText(new Blob([ambiguous], { type }))).encoding,
    ).toBe("windows-1252");
    const bom = new Uint8Array([0xef, 0xbb, 0xbf]);
    expect(
      (await readPreviewText(new Blob([bom, ambiguous], { type }))).encoding,
    ).toBe("utf-8");
  });
});
