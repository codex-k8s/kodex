import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import {
  defineComponent,
  nextTick,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { createI18n } from "vue-i18n";
import { unzipSync, zipSync, strFromU8, strToU8 } from "fflate";
import { read, utils, write } from "xlsx";
import * as codepages from "xlsx/dist/cpexcel.full.mjs";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import DocumentPreview from "./DocumentPreview.vue";
import type {
  OfficePreviewRequest,
  OfficePreviewResult,
} from "./office-preview.worker";

vi.mock("xlsx", async (importOriginal) => {
  const xlsx = await importOriginal<typeof import("xlsx")>();
  return { ...xlsx, read: vi.fn(xlsx.read) };
});

type SheetPage = Extract<OfficePreviewResult, { kind: "sheet" }>;
interface Preview {
  pdf: Ref<{ numPages: number } | undefined>;
  sheet: Ref<string>;
  names: Ref<string[]>;
  print: Ref<boolean>;
  table: Ref<SheetPage | undefined>;
  page: Ref<number>;
  pageStride: Ref<number>;
  visiblePages: Ref<number[]>;
  count: Ref<number>;
  height: Ref<number>;
  busy: Ref<boolean>;
  failed: Ref<boolean>;
  printPages: Ref<Map<number, SheetPage>>;
  scroll: Ref<HTMLElement>;
  selectSheet(name: string): void;
  jump(index: number): void;
  onScroll(): void;
  measurePrintPages(): void;
  pageAt(y: number): number;
  pageTop(index: number): number;
}

// Используем обычный разбор XLSX. Тест управляет только порядком доставки
// сообщений и размерами окна, не подставляет готовые страницы.
const book = utils.book_new();
utils.book_append_sheet(
  book,
  utils.aoa_to_sheet(
    Array.from({ length: 198 }, (_, index) => [
      index + 1,
      `Запись ${String(index + 1)}`,
    ]),
  ),
  "Заказы",
);
utils.book_append_sheet(book, utils.aoa_to_sheet([["Итого", 198]]), "Итоги");
const body = new Blob([
  write(book, { bookType: "xlsx", type: "array" }) as ArrayBuffer,
]);

const processor = {
  onmessage: vi.fn<(event: MessageEvent<OfficePreviewRequest>) => void>(),
  postMessage: (data: OfficePreviewResult) => deliver(data),
};
let deliver: (data: OfficePreviewResult) => void;
beforeAll(async () => {
  vi.stubGlobal("self", processor);
  await import("./office-preview.worker");
});
const disposers: Array<() => void> = [];
afterEach(() => {
  disposers.splice(0).forEach((dispose) => dispose());
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

async function mount(source: Blob = body) {
  const queue: OfficePreviewRequest[] = [];
  const terminate = vi.fn();
  vi.stubGlobal("self", processor);
  vi.stubGlobal(
    "Worker",
    class {
      onmessage?: (event: MessageEvent<OfficePreviewResult>) => void;
      terminate = terminate;
      constructor() {
        deliver = (data) =>
          this.onmessage?.(new MessageEvent("message", { data }));
      }
      postMessage(request: OfficePreviewRequest) {
        queue.push(request);
      }
    },
  );
  const component = DocumentPreview as unknown as {
    setup(props: object, context: SetupContext): Preview;
  };
  let preview: Preview | undefined;
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup(_, ctx) {
        preview = component.setup({ kind: "spreadsheet", body: source }, ctx);
        return () => null;
      },
    }),
  );
  app.use(createI18n({ legacy: false, locale: "ru" }));
  app.provide(ssrContextKey, {});
  app.mount({});
  let mounted = true;
  const close = () => {
    if (mounted) app.unmount();
    mounted = false;
  };
  disposers.push(close);
  if (!preview) throw new Error("Missing preview state");
  const state = preview;
  const area = {
    scrollTop: 0,
    scrollHeight: 0,
    clientHeight: 600,
    scrollTo(_x: number, y: number) {
      this.scrollTop = y;
    },
  };
  state.scroll.value = area as HTMLElement;
  async function respond(error = false) {
    expect(queue).toHaveLength(1);
    const data = queue.shift();
    if (!data) throw new Error("Missing spreadsheet request");
    if (error) deliver({ kind: "error" });
    else processor.onmessage(new MessageEvent("message", { data }));
    await nextTick();
  }
  async function print() {
    state.page.value = 0;
    state.print.value = true;
    await nextTick();
    await respond();
    area.scrollHeight = state.count.value * state.pageStride.value + 32;
  }
  await vi.waitFor(() => expect(queue).toHaveLength(1));
  await respond();
  await respond();
  return { state, area, queue, respond, print, terminate, close };
}

describe("Предпросмотр книги Excel", () => {
  it.each(["ods", "xls", "xlsb", "xlsx"] as const)(
    "включает пустые ячейки со стилями только для формата XLSX, вход %s",
    async (bookType) => {
      const data = write(book, { bookType, type: "array" }) as ArrayBuffer;
      const { state } = await mount(new Blob([data]));
      expect(state.table.value?.rows[0]).toEqual(["1", "Запись 1"]);
      expect(vi.mocked(read).mock.lastCall?.[1]?.cellStyles).toBe(
        bookType === "xlsx",
      );
    },
  );

  it("не включает стили в OpenDocument даже при наличии пути xl/workbook.xml", async () => {
    const files = unzipSync(
      new Uint8Array(
        write(book, { bookType: "ods", type: "array" }) as ArrayBuffer,
      ),
    );
    const xml = files["content.xml"];
    if (!xml) throw new Error("Missing ODS fixture");
    files["content.xml"] = strToU8(
      strFromU8(xml).replace(
        "</table:table-row>",
        '<table:covered-table-cell table:number-columns-repeated="4096"/></table:table-row>',
      ),
    );
    files["xl/workbook.xml"] = strToU8("<workbook/>");
    files["[Content_Types].xml"] = strToU8("<Types/>");
    const { state } = await mount(new Blob([new Uint8Array(zipSync(files))]));
    expect(state.table.value?.rows[0]).toEqual(["1", "Запись 1"]);
    expect(vi.mocked(read).mock.lastCall?.[1]?.cellStyles).toBe(false);
    const parsed = vi.mocked(read).mock.results.at(-1);
    expect(
      parsed?.type === "return" &&
        parsed.value.Sheets["Заказы"]?.["!data"]?.[0],
    ).toHaveLength(2);
  });

  it.each([
    ["FFFFC857", { backgroundColor: "#FFC857", color: "#000" }],
    ["FF130432", { backgroundColor: "#130432", color: "#fff" }],
    ["FFred;--", undefined],
  ] as const)(
    "переносит только цвет пустой ячейки из XLSX в оба вида (%s)",
    async (rgb, expected) => {
      // Запись XLSX в SheetJS CE не создаёт пользовательское оформление.
      const files = unzipSync(new Uint8Array(await body.arrayBuffer()));
      const styles = "xl/styles.xml";
      const sheet = "xl/worksheets/sheet1.xml";
      if (!files[styles] || !files[sheet])
        throw new Error("Missing XLSX fixture");
      files[styles] = strToU8(
        strFromU8(files[styles])
          .replace('<fills count="2">', '<fills count="3">')
          .replace(
            "</fills>",
            `<fill><patternFill patternType="solid"><fgColor rgb="${rgb}"/></patternFill></fill></fills>`,
          )
          .replace('<cellXfs count="1">', '<cellXfs count="2">')
          .replace(
            "</cellXfs>",
            '<xf numFmtId="0" fontId="0" fillId="2" borderId="0" xfId="0" applyFill="1"/></cellXfs>',
          ),
      );
      files[sheet] = strToU8(
        strFromU8(files[sheet])
          .replace('ref="A1:B198"', 'ref="A1:C198"')
          .replace('</row><row r="3">', '<c r="C2" s="1"/></row><row r="3">'),
      );
      const { state, print } = await mount(
        new Blob([new Uint8Array(zipSync(files))]),
      );
      expect(state.table.value?.rows[1]).toEqual(["2", "Запись 2", ""]);
      expect(state.table.value?.fills?.[1]?.[2]).toEqual(expected);
      expect(state.table.value?.fills?.[1]?.[1]).toBeUndefined();
      await print();
      expect(state.printPages.value.get(0)?.fills?.[1]?.[2]).toEqual(expected);
    },
  );
  it.each([
    [1251, "Счёт"],
    [866, "Объём"],
    [1252, "réglé"],
    [932, "日本語"],
    [936, "价格表"],
  ] as const)(
    "читает значение ячейки BIFF5 с CODEPAGE %i",
    async (page, text) => {
      const bytes = Array.from(
        codepages.utils.encode(page, text) as Uint8Array,
      );
      // Поток листа BIFF5 из BOF, CODEPAGE, одной записи LABEL и EOF.
      const data = Uint8Array.from([
        9,
        8,
        4,
        0,
        0,
        5,
        16,
        0,
        66,
        0,
        2,
        0,
        page & 255,
        page >> 8,
        4,
        2,
        bytes.length + 8,
        0,
        0,
        0,
        0,
        0,
        0,
        0,
        bytes.length,
        0,
        ...bytes,
        10,
        0,
        0,
        0,
      ]);
      const { state } = await mount(new Blob([data]));
      expect(state.table.value?.rows).toEqual([[text]]);
    },
  );

  it("учитывает высоту длинных строк выше выбранной страницы, сохраняя позицию", async () => {
    const { state, area, print } = await mount();
    await print();
    const stride = state.pageStride.value;
    const rect = { height: stride - 16 + 321 };
    Object.assign(area, {
      querySelectorAll: () => [
        { dataset: { printPage: "0" }, getBoundingClientRect: () => rect },
      ],
    });
    state.page.value = 1;
    area.scrollTop = stride + 17;
    state.measurePrintPages();
    await nextTick();
    expect(state.pageTop(1)).toBe(stride + 321);
    expect(state.pageAt(stride + 320)).toBe(0);
    expect(state.pageAt(stride + 321)).toBe(1);
    expect(area.scrollTop).toBe(stride + 338);
    rect.height = stride - 16;
    state.measurePrintPages();
    await nextTick();
    expect(area.scrollTop).toBe(stride + 17);
    expect(state.pageTop(2)).toBe(stride * 2);
  });
  it("листает в таблице по 80 строк и начинает печатный вид с первой страницы", async () => {
    const { state, area, queue, respond, print } = await mount();
    expect(state.names.value).toEqual(["Заказы", "Итоги"]);
    expect(state.count.value).toBe(1);
    expect(state.table.value?.rows).toHaveLength(80);
    area.scrollTop = 500;
    state.onScroll();
    expect(state.page.value).toBe(0);
    area.scrollTop = 80 * 31;
    state.onScroll();
    await nextTick();
    expect(area.scrollTop).toBe(80 * 31);
    expect(state.busy.value).toBe(false);
    await respond();
    expect(state.table.value?.firstRow).toBe(65);
    expect(state.table.value?.rows[16]?.[0]).toBe("81");
    await print();
    expect(state.count.value).toBe(6);
    expect(state.printPages.value.get(0)?.rows).toHaveLength(36);
    expect(state.busy.value).toBe(false);
    await respond();
    expect(queue).toHaveLength(0);
    expect([...state.printPages.value.keys()]).toEqual([0, 1]);
  });
  it("пропускает промежуточные страницы при быстрой прокрутке, освобождает старые строки и возвращается к началу", async () => {
    const { state, area, queue, respond, print } = await mount();
    await print();
    expect(queue[0]).toMatchObject({ part: 1 });
    for (const index of [1, 2, 4]) {
      area.scrollTop = state.pageStride.value * index;
      state.onScroll();
      await nextTick();
    }
    expect(state.page.value).toBe(4);
    await respond();
    expect(state.printPages.value.size).toBe(0);
    for (const index of [4, 3, 5]) {
      expect(queue[0]).toMatchObject({
        name: "Заказы",
        part: index,
        print: true,
      });
      await respond();
    }
    expect(queue).toHaveLength(0);
    expect(state.printPages.value.get(5)?.rows.at(-1)).toEqual([
      "198",
      "Запись 198",
    ]);
    area.scrollTop = area.scrollHeight - area.clientHeight;
    state.onScroll();
    await nextTick();
    expect(state.page.value).toBe(5);
    expect([...state.printPages.value.keys()]).toEqual([4, 5]);
    state.selectSheet("Заказы");
    await nextTick();
    expect(area.scrollTop).toBe(0);
    expect(state.page.value).toBe(0);
    expect(queue[0]).toMatchObject({ part: 0 });
  });
  it("при переходе в конец высокого окна отмечает последнюю страницу и сохраняет верхнюю часть окна", async () => {
    const { state, area, print } = await mount();
    await print();
    state.height.value = area.clientHeight = state.pageStride.value * 2 + 120;
    area.scrollTop = area.scrollHeight - area.clientHeight;
    state.onScroll();
    await nextTick();
    expect(state.page.value).toBe(5);
    expect(state.visiblePages.value).toEqual([3, 4, 5]);
  });
  it.each([false, true])(
    "переключает лист при незавершённом фоновом чтении, ошибка старой страницы %s",
    async (error) => {
      const { state, queue, respond, print } = await mount();
      await print();
      state.selectSheet("Итоги");
      await nextTick();
      expect(state.printPages.value.size).toBe(0);
      expect(state.busy.value).toBe(true);
      await respond(error);
      expect(state.failed.value).toBe(false);
      expect(queue[0]).toMatchObject({ name: "Итоги", part: 0, print: true });
      await respond();
      expect(state.count.value).toBe(1);
      expect(state.printPages.value.get(0)?.rows).toEqual([["Итого", "198"]]);
      expect(queue).toHaveLength(0);
    },
  );
  it("не принимает фоновый ответ после перехода к таблице и не возобновляет запросы после закрытия", async () => {
    const { state, queue, respond, print, close, terminate } = await mount();
    await print();
    state.print.value = false;
    await nextTick();
    await respond();
    expect(queue[0]).toMatchObject({ part: 0, print: false });
    expect(state.printPages.value.size).toBe(0);
    await respond();
    expect(state.table.value?.rows).toHaveLength(80);
    await print();
    close();
    await respond();
    expect(terminate).toHaveBeenCalledOnce();
    expect(queue).toHaveLength(0);
  });
  it("не принимает чужую страницу и отбрасывает запоздалый ответ после таймаута", async () => {
    const { state, respond, print, terminate, queue } = await mount();
    vi.useFakeTimers();
    await print();
    const page = state.printPages.value.get(0);
    if (!page) throw new Error("Missing first page");
    deliver({ ...page, part: 1, name: "Итоги" });
    expect(state.printPages.value.has(1)).toBe(false);
    expect(queue).toHaveLength(1);
    vi.advanceTimersByTime(12_000);
    expect(state.failed.value).toBe(true);
    await respond();
    expect(state.printPages.value.size).toBe(0);
    expect(terminate).toHaveBeenCalledOnce();
  });
  it("ошибка текущей страницы завершает просмотр и исключает повторное чтение", async () => {
    const { state, queue, respond, print, terminate } = await mount();
    await print();
    await respond(true);
    state.jump(2);
    await nextTick();
    expect(state.failed.value).toBe(true);
    expect(terminate).toHaveBeenCalledOnce();
    expect(queue).toHaveLength(0);
  });
});

it("показывает последний слайд PDF в конце прокрутки, даже если на экран помещаются две страницы", async () => {
  const { state, area } = await mount();
  state.sheet.value = "";
  state.pdf.value = { numPages: 6 };
  state.height.value = area.clientHeight = state.pageStride.value * 2 + 120;
  area.scrollHeight = state.count.value * state.pageStride.value + 32;
  area.scrollTop = area.scrollHeight - area.clientHeight;
  state.onScroll();
  expect(state.page.value).toBe(5);
  expect(state.visiblePages.value).toEqual([3, 4, 5]);
  area.scrollTop = 0;
  state.onScroll();
  expect(state.page.value).toBe(0);
});

it("открывает книгу OpenDocument с листами и кириллицей в общем окне таблиц", async () => {
  const data = write(book, { bookType: "ods", type: "array" }) as ArrayBuffer;
  const { state } = await mount(new Blob([data]));
  expect(state.names.value).toEqual(["Заказы", "Итоги"]);
  expect(state.table.value?.rows[0]).toEqual(["1", "Запись 1"]);
});
