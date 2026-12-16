<script setup lang="ts">
import {
  computed,
  onMounted,
  onBeforeUnmount,
  ref,
  shallowRef,
  watch,
} from "vue";
import { useI18n } from "vue-i18n";
import type {
  PDFDocumentLoadingTask,
  PDFDocumentProxy,
  RenderTask,
} from "pdfjs-dist";
import {
  readDocxPages,
  type DocumentPreviewKind,
} from "@/shared/lib/document-preview";
import type {
  OfficePreviewRequest,
  OfficePreviewResult,
} from "./office-preview.worker";

const props = defineProps<{ kind: DocumentPreviewKind; body: Blob }>();
const { locale, t } = useI18n();
const russian = computed(() => locale.value.toLowerCase().startsWith("ru"));
const busy = ref(true);
const failed = ref(false);
const page = ref(0);
const pages = ref<string[]>([]);
const names = ref<string[]>([]);
const sheet = ref("");
const table = shallowRef<Extract<OfficePreviewResult, { kind: "sheet" }>>();
const pdf = shallowRef<PDFDocumentProxy>();
const canvas = ref<HTMLCanvasElement>();
const scroll = ref<HTMLElement>();
let worker: Worker | undefined;
let pdfLoad: PDFDocumentLoadingTask | undefined;
let rendering: RenderTask | undefined;
let annotationMode = 0;
const lifetime = new AbortController();
let pending: ReturnType<typeof setTimeout> | undefined;

const count = computed(
  () => pdf.value?.numPages ?? table.value?.totalParts ?? pages.value.length,
);
const pageLabel = computed(() => {
  const current = String(page.value + 1);
  const total = String(count.value);
  if (props.kind === "spreadsheet")
    return russian.value
      ? `Часть ${current} из ${total}`
      : `Part ${current} of ${total}`;
  return russian.value
    ? `Страница ${current} из ${total}`
    : `Page ${current} of ${total}`;
});
function fail(): void {
  clearTimeout(pending);
  worker?.terminate();
  failed.value = true;
  busy.value = false;
}
function requestOffice(request: OfficePreviewRequest): void {
  if (!worker) return;
  clearTimeout(pending);
  busy.value = true;
  pending = setTimeout(fail, 12_000);
  worker.postMessage(request, "bytes" in request ? [request.bytes] : []);
}
function receiveOffice({ data }: MessageEvent<OfficePreviewResult>): void {
  clearTimeout(pending);
  if (data.kind === "error") {
    fail();
    return;
  }
  if (data.kind === "spreadsheet") {
    names.value = data.names;
    sheet.value = data.names[0] ?? "";
    return;
  }
  if (data.kind === "doc") pages.value = data.pages;
  if (data.kind === "sheet") {
    if (sheet.value !== data.name || page.value !== data.part) return;
    table.value = data;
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
      pdf.value = loaded;
      return;
    }
    if (props.kind === "docx") {
      pages.value = readDocxPages(new Uint8Array(bytes));
      busy.value = false;
      return;
    }
    worker = new Worker(
      new URL("./office-preview.worker.ts", import.meta.url),
      { type: "module" },
    );
    worker.onmessage = receiveOffice;
    worker.onerror = fail;
    requestOffice({ kind: props.kind, bytes });
  } catch {
    if (!lifetime.signal.aborted) fail();
  }
});
watch([pdf, page, canvas], async ([document, index, target], _, onCleanup) => {
  if (!document || !target) return;
  const request = new AbortController();
  onCleanup(() => {
    request.abort();
    rendering?.cancel();
  });
  busy.value = true;
  try {
    const source = await document.getPage(index + 1);
    lifetime.signal.throwIfAborted();
    request.signal.throwIfAborted();
    const natural = source.getViewport({ scale: 1 });
    const scale = Math.min(
      1.7,
      1200 / Math.max(natural.width, 1),
      1500 / Math.max(natural.height, 1),
    );
    const viewport = source.getViewport({ scale });
    target.width = Math.ceil(viewport.width);
    target.height = Math.ceil(viewport.height);
    rendering = source.render({ canvas: target, viewport, annotationMode });
    await rendering.promise;
    lifetime.signal.throwIfAborted();
    request.signal.throwIfAborted();
    busy.value = false;
  } catch {
    if (!lifetime.signal.aborted && !request.signal.aborted) fail();
  }
});
watch([sheet, page], ([name, part]) => {
  if (name) requestOffice({ kind: "sheet", name, part });
  scroll.value?.scrollTo(0, 0);
});
onBeforeUnmount(() => {
  lifetime.abort();
  clearTimeout(pending);
  worker?.terminate();
  rendering?.cancel();
  void pdfLoad?.destroy().catch(() => undefined);
});
</script>

<template>
  <div class="document-preview">
    <div v-if="count || names.length" class="document-preview__tools">
      <label v-if="names.length">
        <span>{{ russian ? "Лист" : "Sheet" }}</span>
        <select
          :value="sheet"
          :disabled="busy"
          @change="
            sheet = ($event.target as HTMLSelectElement).value;
            page = 0;
          "
        >
          <option v-for="name in names" :key="name" :value="name">
            {{ name }}
          </option>
        </select>
      </label>
      <template v-if="count">
        <button
          class="button"
          type="button"
          :disabled="busy || page === 0"
          @click="page--"
        >
          {{ russian ? "Назад" : "Previous" }}
        </button>
        <output aria-live="polite">{{ pageLabel }}</output>
        <button
          class="button"
          type="button"
          :disabled="busy || page + 1 >= count"
          @click="page++"
        >
          {{ russian ? "Далее" : "Next" }}
        </button>
      </template>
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
      tabindex="0"
    >
      <canvas
        v-if="kind === 'pdf'"
        ref="canvas"
        :role="'img'"
        :aria-label="pageLabel"
      />
      <pre v-else-if="pages.length" class="document-preview__page">{{
        pages[page]
      }}</pre>
      <table v-else-if="table?.columns.length" class="document-preview__sheet">
        <thead>
          <tr>
            <th scope="col"></th>
            <th v-for="column in table.columns" :key="column" scope="col">
              {{ column }}
            </th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(row, index) in table.rows" :key="table.firstRow + index">
            <th scope="row">{{ table.firstRow + index }}</th>
            <td v-for="(value, column) in row" :key="column">{{ value }}</td>
          </tr>
        </tbody>
      </table>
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
}
.document-preview__tools select {
  max-width: 220px;
}
.document-preview__tools output {
  min-width: 100px;
  text-align: center;
}
.document-preview__scroll {
  flex: 1;
  min-height: 0;
  min-width: 0;
  overflow: auto;
  padding: 16px;
}
.document-preview__scroll canvas {
  display: block;
  max-width: 100%;
  height: auto;
  margin: auto;
  background: white;
}
.document-preview__page {
  width: min(720px, 100%);
  box-sizing: border-box;
  margin: auto;
  padding: 24px;
  background: var(--surface);
  border: 1px solid var(--border);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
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
.document-preview__status {
  padding: 16px;
  color: var(--muted);
}
</style>
