<script setup lang="ts">
import {
  computed,
  onMounted,
  onUpdated,
  nextTick,
  onBeforeUnmount,
  ref,
  shallowRef,
  watch,
} from "vue";
import { useI18n } from "vue-i18n";
import type { PDFDocumentLoadingTask, PDFDocumentProxy } from "pdfjs-dist";
import {
  readDocxPages,
  readOdtPages,
  type WordBlock,
  type DocumentPreviewKind,
} from "@/shared/lib/document-preview";
import SheetWindow from "./SheetWindow.vue";
import WordSpans from "./WordSpans.vue";
import PdfPreviewCanvas from "./PdfPreviewCanvas.vue";
import type {
  OfficePreviewRequest,
  OfficePreviewResult,
} from "./office-preview.worker";

const props = defineProps<{
  kind: Exclude<DocumentPreviewKind, "ppt" | "pptx">;
  body: Blob;
  encoding?: string;
}>();
const { t } = useI18n();
const busy = ref(true);
const failed = ref(false);
const page = ref(0);
const pages = shallowRef<WordBlock[][]>([]);
const names = ref<string[]>([]);
const sheet = ref("");
type SheetPage = Extract<OfficePreviewResult, { kind: "sheet" }>;
const table = shallowRef<SheetPage>();
const printPages = shallowRef(new Map<number, SheetPage>());
const pdf = shallowRef<PDFDocumentProxy>();
const zoom = ref(100);
const search = ref("");
const searching = ref(false);
const matched = ref<number>();
const print = ref(false);
const firstRatio = ref(1.41);
const width = ref(720);
const height = ref(600);
const pageWidth = computed(
  () =>
    ((print.value ? 780 : Math.max(160, Math.min(780, width.value - 32))) *
      zoom.value) /
    100,
);
const pageStride = computed(
  () =>
    Math.ceil(
      print.value
        ? (pageWidth.value * 297) / 210
        : pageWidth.value * firstRatio.value,
    ) + 16,
);
const visiblePages = computed(() => {
  const capacity = Math.ceil(height.value / pageStride.value);
  const start = Math.max(0, Math.min(page.value - 1, count.value - capacity));
  const end = Math.min(count.value, page.value + 1 + capacity);
  return Array.from({ length: end - start }, (_, i) => i + start);
});
let observer: ResizeObserver | undefined;
let layoutFrame: number | undefined;
let querySequence = 0;
const scroll = ref<HTMLElement>();
let worker: Worker | undefined;
let pdfLoad: PDFDocumentLoadingTask | undefined;
let annotationMode = 0;
const lifetime = new AbortController();
let pending: ReturnType<typeof setTimeout> | undefined;
let activeRequest: OfficePreviewRequest | undefined;

const count = computed(
  () => pdf.value?.numPages ?? table.value?.totalParts ?? pages.value.length,
);
const pageLabel = computed(() =>
  t("files.resultCard.pageOf", { current: page.value + 1, total: count.value }),
);
const rowHeight = 31;
const offsets = shallowRef<number[]>([]);
const rowOffset = ref(0);
const columnOffset = ref(0);
function currentWindow(item: {
  rowOffset?: number;
  columnOffset?: number;
}): boolean {
  return (
    (item.rowOffset ?? 0) === rowOffset.value &&
    (item.columnOffset ?? 0) === columnOffset.value
  );
}
function fail(): void {
  if (lifetime.signal.aborted || failed.value) return;
  clearTimeout(pending);
  worker?.terminate();
  activeRequest = undefined;
  table.value = undefined;
  printPages.value = new Map();
  failed.value = true;
  busy.value = false;
}
function requestOffice(
  request: OfficePreviewRequest,
  background = false,
): void {
  if (!worker || activeRequest) return;
  activeRequest = request;
  if (!background) busy.value = true;
  pending = setTimeout(fail, 12_000);
  worker.postMessage(request, "bytes" in request ? [request.bytes] : []);
}
// Ответ с ошибкой не содержит координат. Оставляем одно чтение в работе
// даже при смене листа. После ответа выбираем уже актуальную область.
function requestVisibleSheet(): void {
  const name = sheet.value;
  if (!name || failed.value || lifetime.signal.aborted) return;
  const asPrint = print.value;
  const current = table.value;
  if (!current || current.name !== name || current.print !== asPrint) {
    table.value = undefined;
    rowOffset.value = columnOffset.value = 0;
    offsets.value = [];
    printPages.value = new Map();
    busy.value = true;
    scroll.value?.scrollTo(0, 0);
  } else if (!asPrint && currentWindow(current)) return;
  else if (printPages.value.size > 0) {
    const visible = new Set(visiblePages.value);
    const cache = new Map(printPages.value);
    for (const index of cache.keys())
      if (!visible.has(index)) cache.delete(index);
    if (cache.size !== printPages.value.size) printPages.value = cache;
  }
  if (activeRequest) return;
  const part =
    asPrint && table.value
      ? [page.value, ...visiblePages.value].find(
          (index) => !printPages.value.has(index),
        )
      : page.value;
  if (part === undefined) return;
  requestOffice(
    {
      kind: "sheet",
      name,
      part,
      print: asPrint,
      rowOffset: rowOffset.value,
      columnOffset: columnOffset.value,
    },
    !!table.value,
  );
}
watch(
  [sheet, page, print, visiblePages, rowOffset, columnOffset],
  requestVisibleSheet,
);

function receiveOffice({ data }: MessageEvent<OfficePreviewResult>): void {
  if (failed.value || lifetime.signal.aborted) return;
  const active = activeRequest;
  if (!active || (data.kind !== "error" && data.kind !== active.kind)) return;
  if (
    data.kind === "sheet" &&
    (active.kind !== "sheet" ||
      active.name !== data.name ||
      active.part !== data.part ||
      active.print !== data.print)
  )
    return;
  activeRequest = undefined;
  clearTimeout(pending);
  if (
    active.kind === "sheet" &&
    (active.name !== sheet.value ||
      active.print !== print.value ||
      (!active.print && !currentWindow(active)) ||
      (active.print && table.value
        ? !visiblePages.value.includes(active.part)
        : active.part !== page.value))
  ) {
    requestVisibleSheet();
    return;
  }
  if (data.kind === "error") {
    fail();
    return;
  }
  if (data.kind === "spreadsheet") {
    names.value = data.names;
    sheet.value = data.names[0] ?? "";
    return;
  }
  if (data.kind === "doc")
    pages.value = data.pages.map((text) => [
      { kind: "paragraph", spans: [{ text }] },
    ]);
  if (data.kind === "sheet") {
    if (data.print) {
      // Строки хранятся только в окне видимых страниц.
      table.value ??= { ...data, rows: [] };
      printPages.value = new Map(printPages.value).set(data.part, data);
      requestVisibleSheet();
    } else {
      if (data.offsets) offsets.value = data.offsets;
      table.value = data;
    }
  }
  busy.value = false;
}

onMounted(async () => {
  try {
    const bytes = await props.body.arrayBuffer();
    lifetime.signal.throwIfAborted();
    if (props.kind === "pdf") {
      const [
        { AnnotationMode, GlobalWorkerOptions, getDocument },
        { default: workerUrl },
      ] = await Promise.all([
        import("pdfjs-dist"),
        import("pdfjs-dist/build/pdf.worker.min.mjs?url"),
      ]);
      lifetime.signal.throwIfAborted();
      annotationMode = AnnotationMode.DISABLE;
      GlobalWorkerOptions.workerSrc = workerUrl;
      pdfLoad = getDocument({
        data: bytes,
        enableXfa: false,
        useWasm: false,
        useWorkerFetch: false,
        maxImageSize: 8_000_000,
        canvasMaxAreaInBytes: 32_000_000,
        verbosity: 0,
      });
      const loaded = await pdfLoad.promise;
      lifetime.signal.throwIfAborted();
      const first = await loaded.getPage(1);
      const natural = first.getViewport({ scale: 1 });
      lifetime.signal.throwIfAborted();
      firstRatio.value = Math.max(
        0.5,
        Math.min(3, natural.height / natural.width),
      );
      pdf.value = loaded;
      busy.value = false;
      return;
    }
    if (props.kind === "docx" || props.kind === "odt") {
      pages.value = (props.kind === "odt" ? readOdtPages : readDocxPages)(
        new Uint8Array(bytes),
      );
      busy.value = false;
      return;
    }
    worker = new Worker(
      new URL("./office-preview.worker.ts", import.meta.url),
      { type: "module" },
    );
    worker.onmessage = receiveOffice;
    worker.onerror = fail;
    requestOffice({ kind: props.kind, bytes, encoding: props.encoding });
  } catch {
    if (!lifetime.signal.aborted) fail();
  }
});

function selectSheet(name: string): void {
  if (busy.value || !names.value.includes(name)) return;
  sheet.value = name;
  page.value = 0;
  scroll.value?.scrollTo(0, 0);
}

// Разметка таблицы сохраняет ширину печатного листа. Для длинных ячеек
// запоминаем только превышение расчётной высоты, без вложенного скролла.
const extraHeights = shallowRef(new Map<number, number>());
watch([sheet, print, zoom], () => {
  extraHeights.value = new Map();
});
function pageTop(index: number): number {
  let top = index * pageStride.value;
  for (const [part, extra] of extraHeights.value)
    if (part < index) top += extra;
  return top;
}
function pageAt(y: number): number {
  let start = 0,
    end = Math.max(0, count.value - 1);
  while (start < end) {
    const mid = Math.ceil((start + end) / 2);
    if (pageTop(mid) <= y) start = mid;
    else end = mid - 1;
  }
  return start;
}
onUpdated(measurePrintPages);
function measurePrintPages(): void {
  const area = scroll.value;
  if (!print.value || !area || busy.value) return;
  const heights = new Map(extraHeights.value);
  let delta = 0,
    changed = false;
  for (const item of area.querySelectorAll<HTMLElement>("[data-print-page]")) {
    const part = Number(item.dataset.printPage);
    if (!printPages.value.has(part)) continue;
    const extra = Math.max(
      0,
      Math.ceil(item.getBoundingClientRect().height) - (pageStride.value - 16),
    );
    const previous = heights.get(part) ?? 0;
    if (previous === extra) continue;
    changed = true;
    if (extra) heights.set(part, extra);
    else heights.delete(part);
    if (part < page.value) delta += extra - previous;
  }
  if (!changed) return;
  extraHeights.value = heights;
  if (delta)
    void nextTick(() => {
      if (scroll.value === area && extraHeights.value === heights)
        area.scrollTop += delta;
    });
}

function onScroll(): void {
  const area = scroll.value;
  if (!area || busy.value) return;
  if (sheet.value && !print.value) {
    const sheetData = table.value;
    if (!sheetData) return;
    const top = Math.max(0, Math.floor(area.scrollTop / rowHeight));
    rowOffset.value = Math.max(
      0,
      Math.min(sheetData.rowCount - 80, Math.floor(top / 16) * 16 - 16),
    );
    const col = offsets.value.findIndex((x) => x > area.scrollLeft) - 1;
    columnOffset.value = Math.max(
      0,
      Math.min(offsets.value.length - 41, Math.floor(col / 8) * 8 - 8),
    );
    return;
  }
  if (pdf.value || print.value) {
    // При изменении ширины браузер ограничивает смещение ещё до ResizeObserver.
    // Держим выбранную страницу, пока не пересчитается высота слайда.
    if (
      layoutFrame !== undefined ||
      (area.clientWidth && area.clientWidth !== width.value)
    )
      return;
    if (area.scrollHeight <= area.clientHeight) return;
    if (area.scrollTop + area.clientHeight >= area.scrollHeight - 1) {
      page.value = Math.max(0, count.value - 1);
      return;
    }
    page.value = pageAt(
      area.scrollTop + Math.min(area.clientHeight / 2, pageStride.value / 2),
    );
    return;
  }
  if (area.scrollHeight <= area.clientHeight) return;
  if (area.scrollTop <= 1) {
    page.value = 0;
    return;
  }
  if (area.scrollTop + area.clientHeight >= area.scrollHeight - 1) {
    page.value = area.children.length - 1;
    return;
  }
  const center = area.getBoundingClientRect().top + area.clientHeight / 2;
  for (let index = 0; index < area.children.length; index++) {
    const entry = area.children.item(index);
    if (entry && entry.getBoundingClientRect().bottom >= center) {
      page.value = index;
      return;
    }
  }
}

function jump(index: number): void {
  if (index < 0 || index >= count.value) return;
  page.value = index;
  const area = scroll.value;
  if (!area || (sheet.value && !print.value)) return;
  if (pdf.value || print.value) area.scrollTop = pageTop(index);
  else {
    const target = area.children.item(index);
    if (target)
      area.scrollTop +=
        target.getBoundingClientRect().top -
        area.getBoundingClientRect().top -
        16;
  }
}

onMounted(() => {
  const area = scroll.value;
  if (!area) return;
  observer = new ResizeObserver(() => {
    if (!area.clientWidth) return;
    width.value = area.clientWidth;
    height.value = area.clientHeight;
  });
  observer.observe(area);
});
watch(
  [pageStride, height],
  () => {
    if (!pdf.value && !print.value) return;
    const index = page.value;
    const name = sheet.value;
    const restore = () => {
      if (
        !busy.value &&
        !lifetime.signal.aborted &&
        index === page.value &&
        name === sheet.value
      )
        jump(index);
    };
    if (layoutFrame !== undefined) cancelAnimationFrame(layoutFrame);
    if (observer)
      layoutFrame = requestAnimationFrame(() => {
        layoutFrame = undefined;
        restore();
      });
    restore();
  },
  { flush: "post" },
);

watch(search, () => {
  querySequence++;
  matched.value = undefined;
  searching.value = false;
});
async function find(): Promise<void> {
  const document = pdf.value;
  const pattern = search.value.trim().toLocaleLowerCase();
  if (!document || !pattern || searching.value) return;
  const sequence = ++querySequence;
  searching.value = true;
  const start = matched.value === undefined ? page.value : matched.value + 1;
  try {
    for (let offset = 0; offset < document.numPages; offset++) {
      const index = (start + offset) % document.numPages;
      const source = await document.getPage(index + 1);
      if (sequence !== querySequence) return;
      const text = await source.getTextContent();
      source.cleanup();
      if (sequence !== querySequence) return;
      const content = text.items
        .map((item) =>
          "str" in item ? item.str + (item.hasEOL ? " " : "") : "",
        )
        .join("")
        .toLocaleLowerCase();
      if (content.includes(pattern)) {
        matched.value = index;
        jump(index);
        return;
      }
    }
    matched.value = -1;
  } catch {
    if (sequence === querySequence) fail();
  } finally {
    if (sequence === querySequence) searching.value = false;
  }
}
onBeforeUnmount(() => {
  lifetime.abort();
  activeRequest = undefined;
  clearTimeout(pending);
  worker?.terminate();
  observer?.disconnect();
  if (layoutFrame !== undefined) cancelAnimationFrame(layoutFrame);
  querySequence++;
  void pdfLoad?.destroy().catch(() => undefined);
});
</script>

<template>
  <div class="document-preview">
    <div
      v-if="!failed && (count || names.length)"
      class="document-preview__tools"
    >
      <template v-if="names.length">
        <div
          class="document-preview__tabs"
          role="group"
          :aria-label="t('files.resultCard.sheet')"
        >
          <button
            v-for="name in names"
            :key="name"
            class="button"
            type="button"
            :disabled="busy"
            :aria-pressed="sheet === name"
            @click="selectSheet(name)"
          >
            {{ name }}
          </button>
        </div>
        <button
          class="button"
          type="button"
          :disabled="busy"
          :aria-pressed="print"
          @click="
            print = !print;
            page = 0;
          "
        >
          {{ t("files.resultCard.printView") }}
        </button>
      </template>
      <label v-if="(pdf || print) && !failed">
        <span>{{ t("files.resultCard.zoom") }}</span>
        <select v-model.number="zoom">
          <option
            v-for="factor in [50, 75, 100, 125, 150, 200, 250]"
            :key="factor"
            :value="factor"
          >
            {{ factor }}%
          </option>
        </select>
      </label>
      <template v-if="pdf && !failed">
        <input
          v-model="search"
          type="search"
          maxlength="160"
          :placeholder="t('files.resultCard.find')"
          :aria-label="t('files.resultCard.find')"
          @keydown.enter.prevent="find"
        />
        <button
          class="button"
          type="button"
          :disabled="!search.trim()"
          :aria-disabled="searching || undefined"
          :aria-busy="searching || undefined"
          @click="find"
        >
          {{ t("common.search") }}
        </button>
        <span v-if="searching" role="status">{{ t("common.loading") }}</span>
        <span v-else-if="matched === -1" role="status">{{
          t("files.resultCard.noMatches")
        }}</span>
        <span v-else-if="matched !== undefined" role="status">{{
          t("files.resultCard.matchPage", { page: matched + 1 })
        }}</span>
      </template>
      <output v-if="count > 1">{{ pageLabel }}</output>
    </div>
    <p v-if="failed" class="document-preview__status" role="status">
      {{ t("files.previewUnavailable") }}
    </p>
    <p v-else-if="busy" class="document-preview__status" role="status">
      {{ t("common.loading") }}
    </p>
    <div
      v-show="!failed && !busy"
      ref="scroll"
      class="document-preview__scroll"
      :class="{ 'document-preview__scroll--grid': sheet && !print }"
      tabindex="0"
      @scroll.passive="onScroll"
    >
      <div
        v-if="pdf && !failed"
        class="document-preview__stack"
        :style="{ width: pageWidth + 'px', height: count * pageStride + 'px' }"
      >
        <div
          v-for="index in visiblePages"
          :key="index"
          class="document-preview__pdf-page"
          :class="{ 'document-preview__pdf-page--match': matched === index }"
          :style="{
            top: index * pageStride + 'px',
            height: pageStride - 16 + 'px',
          }"
        >
          <PdfPreviewCanvas
            :key="zoom"
            :pdf="pdf"
            :number="index + 1"
            :zoom="zoom"
            :annotation-mode="annotationMode"
            :aria-label="t('files.resultCard.page', { number: index + 1 })"
            @unavailable="fail"
          />
        </div>
      </div>
      <template v-else-if="pages.length">
        <section
          v-for="(blocks, index) in pages"
          :key="index"
          class="document-preview__page"
          :aria-label="t('files.resultCard.page', { number: index + 1 })"
        >
          <template v-for="(block, i) in blocks" :key="i">
            <p v-if="block.kind === 'paragraph'">
              <WordSpans :spans="block.spans" />
            </p>
            <table v-else>
              <tbody>
                <tr v-for="(row, r) in block.rows" :key="r">
                  <td v-for="(cell, c) in row" :key="c">
                    <WordSpans :spans="cell" />
                  </td>
                </tr>
              </tbody>
            </table>
          </template>
        </section>
      </template>
      <SheetWindow
        v-else-if="!print && table?.columns.length"
        :data="table"
        :offsets="offsets"
        :row-height="rowHeight"
      />
      <div
        v-else-if="table?.columns.length"
        class="document-preview__stack"
        :style="{ width: pageWidth + 'px', height: pageTop(count) + 'px' }"
      >
        <div
          v-for="index in visiblePages"
          :key="index"
          class="document-preview__paper"
          :data-print-page="index"
          :aria-label="t('files.resultCard.page', { number: index + 1 })"
          :style="{
            top: pageTop(index) + 'px',
            minHeight: pageStride - 16 + 'px',
            fontSize: zoom / 100 + 'rem',
          }"
        >
          <template v-for="part in [printPages.get(index)]" :key="part?.part">
            <table v-if="part" class="document-preview__sheet">
              <thead>
                <tr>
                  <th scope="col"></th>
                  <th v-for="column in part.columns" :key="column" scope="col">
                    {{ column }}
                  </th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="(row, index) in part.rows"
                  :key="part.firstRow + index"
                >
                  <th scope="row">{{ part.firstRow + index }}</th>
                  <td
                    v-for="(value, column) in row"
                    :key="column"
                    :style="part.fills?.[index]?.[column]"
                  >
                    {{ value }}
                  </td>
                </tr>
              </tbody>
            </table>

            <p v-else class="document-preview__status">
              {{ t("common.loading") }}
            </p>
          </template>
        </div>
      </div>
      <p v-else class="document-preview__status">{{ t("common.empty") }}</p>
    </div>
  </div>
</template>

<style scoped>
.document-preview {
  display: flex;
  flex: 1;
  min-height: 0;
  min-width: 0;
  flex-direction: column;
}
.document-preview__tools {
  display: flex;
  flex: 0 0 auto;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding: 8px 12px;
  border-bottom: 1px solid var(--border);
  background: var(--surface);
}
.document-preview__tools label {
  display: flex;
  align-items: center;
  gap: 7px;
  margin-right: auto;
  white-space: nowrap;
}
.document-preview__tools select {
  width: auto;
  min-width: 5.5rem;
}
.document-preview__tools output {
  min-width: 100px;
  text-align: center;
}
.document-preview__scroll {
  overflow-anchor: none;
  flex: 1;
  min-height: 0;
  min-width: 0;
  overflow: auto;
  padding: 16px;
}
.document-preview__scroll--grid {
  padding: 0;
}
.document-preview__tools input {
  width: min(100%, 12rem);
  min-width: 0;
}
.document-preview__tabs {
  display: flex;
  gap: 4px;
  max-width: 100%;
  overflow: auto;
}
.document-preview__tabs button {
  flex: none;
  white-space: nowrap;
}
.document-preview__tools button[aria-pressed="true"] {
  color: var(--accent);
  background: var(--accent-soft);
  border-color: var(--accent);
}
.document-preview__stack {
  position: relative;
  margin: auto;
}
.document-preview__pdf-page {
  position: absolute;
  width: 100%;
  display: grid;
  place-items: center;
  grid-template: minmax(0, 1fr) / minmax(0, 1fr);
}
.document-preview__pdf-page :deep(canvas) {
  display: block;
  object-fit: contain;
  width: 100%;
  height: 100%;
}
.document-preview__pdf-page--match {
  outline: 3px solid var(--accent);
}
.document-preview__page {
  width: min(720px, 100%);
  box-sizing: border-box;
  margin: 0 auto 16px;
  aspect-ratio: 210 / 297;
  min-height: min-content;
  padding: clamp(12px, 6%, 48px);
  box-shadow: 0 2px 6px rgb(0 0 0 / 8%);
  background: var(--surface);
  border: 1px solid var(--border);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.document-preview__page table {
  width: 100%;
  border-collapse: collapse;
  table-layout: fixed;
}
.document-preview__page td {
  border: 1px solid var(--border-strong);
  padding: 6px;
}
.document-preview__sheet {
  min-width: 100%;
  border-collapse: separate;
  border-spacing: 0;
  background: var(--surface);
}
.document-preview__sheet th,
.document-preview__sheet td {
  min-width: 84px;
  padding: 6px 9px;
  border-right: 1px solid var(--border);
  border-bottom: 1px solid var(--border);
  white-space: pre;
}
.document-preview__sheet th {
  background: var(--surface-muted, var(--surface));
  text-align: left;
}
.document-preview__sheet thead th {
  position: sticky;
  top: 0;
}
.document-preview__sheet tbody th {
  position: sticky;
  left: 0;
  min-width: 45px;
}
.document-preview__paper {
  position: absolute;
  box-sizing: border-box;
  width: 100%;
  background: var(--surface);
  padding: 4%;
  border: 1px solid var(--border);
  box-shadow: 0 2px 6px rgb(0 0 0 / 8%);
}
.document-preview__paper .document-preview__sheet {
  width: 100%;
  table-layout: fixed;
  font-size: 0.78em;
}
.document-preview__paper .document-preview__sheet :is(td, th) {
  position: static;
  padding: 0.22em 0.3em;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  min-width: 0;
}
.document-preview__paper .document-preview__sheet th:first-child {
  width: 3.6em;
}
.document-preview__status {
  padding: 16px;
  color: var(--muted);
}
</style>
