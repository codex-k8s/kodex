<script setup lang="ts">
import { computed, ref, shallowRef, watch } from "vue";
import { useI18n } from "vue-i18n";
import {
  maximumDocumentPreviewBytes,
  type OfficePdfKind,
} from "@/shared/lib/document-preview";
import DocumentPreview from "./DocumentPreview.vue";

const props = defineProps<{
  kind: OfficePdfKind;
  body: Blob;
  encoding?: string;
}>();
const { locale, t } = useI18n();
const textView = ref(false);
const pdf = shallowRef<Blob>();
const failed = ref(false);
const wordKind = computed(() =>
  props.kind === "doc" || props.kind === "docx" ? props.kind : undefined,
);
const labels = computed(() =>
  locale.value.startsWith("ru")
    ? {
        text: "Текст",
        loading: "Подготавливаем PDF на устройстве…",
        note: "В предпросмотре возможны замены шрифтов и отличия в разметке.",
      }
    : {
        text: "Text",
        loading: "Preparing PDF on this device…",
        note: "Some fonts and layout may differ in the preview.",
      },
);

// Файл получен для конкретной допущенной версии. PDF остаётся в памяти
// только до закрытия, смены версии или отзыва права на чтение.
watch(
  () => [props.body, props.kind] as const,
  async ([body, kind], _, cleanup) => {
    textView.value = !!props.encoding;
    pdf.value = undefined;
    failed.value = false;
    const session = new AbortController();
    let worker: Worker | undefined;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const stop = () => {
      session.abort();
      clearTimeout(timer);
      worker?.terminate();
      worker = undefined;
    };
    const fail = () => {
      if (session.signal.aborted) return;
      stop();
      failed.value = true;
    };
    cleanup(stop);
    if (!body.size || body.size > maximumDocumentPreviewBytes) return fail();
    try {
      const bytes = await body.arrayBuffer();
      if (session.signal.aborted) return;
      worker = new Worker(new URL("./office-pdf.worker.ts", import.meta.url), {
        type: "module",
      });
      timer = setTimeout(fail, 20_000);
      worker.onmessage = ({ data }: MessageEvent<unknown>) => {
        if (session.signal.aborted) return;
        if (!(data instanceof ArrayBuffer) || !data.byteLength) return fail();
        stop();
        pdf.value = new Blob([data], { type: "application/pdf" });
      };
      worker.onerror = fail;
      worker.onmessageerror = fail;
      worker.postMessage({ kind, bytes }, [bytes]);
    } catch {
      fail();
    }
  },
  { immediate: true },
);
</script>

<template>
  <div class="office-pdf">
    <div class="office-pdf__modes">
      <template v-if="wordKind">
        <button
          type="button"
          class="button"
          :aria-pressed="!textView"
          @click="textView = false"
        >
          PDF
        </button>
        <button
          type="button"
          class="button"
          :aria-pressed="textView"
          @click="textView = true"
        >
          {{ labels.text }}
        </button>
      </template>
      <span v-if="!textView && pdf">{{ labels.note }}</span>
    </div>
    <DocumentPreview
      v-if="textView && wordKind"
      :kind="wordKind"
      :encoding="encoding"
      :body="body"
    />
    <DocumentPreview v-else-if="pdf" kind="pdf" :body="pdf" />
    <p v-else role="status">
      {{ failed ? t("files.previewUnavailable") : labels.loading }}
    </p>
  </div>
</template>

<style scoped>
.office-pdf {
  display: flex;
  flex: 1;
  min-height: 0;
  min-width: 0;
  flex-direction: column;
}
.office-pdf__modes {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 8px;
  padding: 6px 12px;
  font-size: 0.85rem;
  color: var(--muted);
}
.office-pdf__modes span {
  flex: 1 1 12rem;
}
.office-pdf__modes button {
  white-space: nowrap;
}
.office-pdf__modes button[aria-pressed="true"] {
  color: var(--accent);
  background: var(--accent-soft);
  border-color: var(--accent);
}
.office-pdf p {
  margin: auto;
  padding: 1rem;
}
</style>
