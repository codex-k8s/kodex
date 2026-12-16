<script setup lang="ts">
import {
  computed,
  onBeforeUnmount,
  onMounted,
  ref,
  shallowRef,
  watch,
} from "vue";
import { useI18n } from "vue-i18n";
import {
  assertDocumentAccess,
  assertDocumentUploadAccess,
  readAttachmentDocument,
} from "@/shared/api/attachment-document";
import type { Artifact } from "@/shared/api/generated/openapi/types.gen";

import {
  DocumentImportError,
  documentFormat,
  isUnsupportedArchive,
  importDocument,
  type DocumentPart,
} from "@/shared/lib/document-import";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import { formatAttachmentSize } from "./attachment-composer";

const props = defineProps<{
  source: File | Artifact;
  projectRef?: string;
  availableBytes: number;
  workMessage: boolean;
}>();
const emit = defineEmits<{ close: []; attach: [file: File] }>();
const { t, locale } = useI18n();
const stored = computed(() =>
  "ref" in props.source ? props.source : undefined,
);
const file = computed(() =>
  "ref" in props.source
    ? {
        name: props.source.fileName,
        type: props.source.mediaType,
        size: props.source.sizeBytes,
      }
    : props.source,
);
const verifying = ref(false);
let controller = new AbortController();
const loading = ref(false);
const error = ref(isUnsupportedArchive(file.value) ? "unsupported" : "");
const parts = shallowRef<DocumentPart[]>([]);
const selected = ref(-1);
const start = ref(1);
const end = ref(1);
const preview = ref<HTMLTextAreaElement>();
const fragment = ref<{ first: number; last: number }>();
const emptyCount = computed(
  () => parts.value.filter((part) => !part.text.trim()).length,
);

function label(part: DocumentPart) {
  return t(`documentImport.${part.kind}`, { name: part.name });
}

const part = computed(() => parts.value[selected.value]);
const lines = computed(() => {
  const text =
    part.value?.text ??
    parts.value.map((item) => `[${label(item)}]\n${item.text}`).join("\n\n");
  return text.split("\n");
});
const range = computed(() => {
  if (
    !Number.isInteger(start.value) ||
    !Number.isInteger(end.value) ||
    start.value < 1 ||
    end.value < start.value ||
    end.value > lines.value.length
  )
    return undefined;
  return lines.value.slice(start.value - 1, end.value).join("\n");
});
const body = computed(() =>
  fragment.value
    ? (range.value?.slice(fragment.value.first, fragment.value.last) ?? "")
    : (range.value ?? ""),
);
const heading = computed(() =>
  [
    t("documentImport.source", {
      name: file.value.name.replace(/[\p{Cc}]/gu, " "),
    }),
    part.value ? label(part.value) : t("documentImport.all"),
    t("documentImport.lines", {
      start: start.value,
      end: end.value,
      count: lines.value.length,
    }),
    fragment.value
      ? t("documentImport.fragment", {
          first: fragment.value.first + 1,
          last: fragment.value.last,
        })
      : "",
  ]
    .filter(Boolean)
    .join(" · "),
);
const payload = computed(() => `${heading.value}\n\n${body.value}`);
const size = computed(() => new TextEncoder().encode(payload.value).length);
const ready = computed(
  () => Boolean(body.value.trim()) && size.value <= props.availableBytes,
);

watch(lines, () => {
  start.value = 1;
  end.value = lines.value.length;
  fragment.value = undefined;
});
watch([start, end], () => {
  fragment.value = undefined;
});
onBeforeUnmount(() => controller.abort());
onMounted(() => {
  if (stored.value) void extract();
});
function close() {
  controller.abort();
  emit("close");
}

async function extract() {
  if (loading.value) return;
  controller = new AbortController();
  loading.value = true;
  error.value = "";
  try {
    const input =
      "ref" in props.source
        ? await readAttachmentDocument(
            props.source,
            props.projectRef,
            controller.signal,
          ).catch(() => {
            throw new DocumentImportError("access");
          })
        : props.source;
    controller.signal.throwIfAborted();
    const data = await importDocument(input, controller);
    parts.value = data;
    if (data.length === 1) selected.value = 0;
  } catch (reason) {
    error.value =
      reason instanceof DocumentImportError ? reason.reason : "invalid";
  } finally {
    loading.value = false;
  }
}

function takeSelection() {
  const element = preview.value;
  if (element && element.selectionEnd > element.selectionStart)
    fragment.value = {
      first: element.selectionStart,
      last: element.selectionEnd,
    };
}

function canAttach() {
  return ready.value && !controller.signal.aborted && !verifying.value;
}
async function attach() {
  if (!canAttach()) return;
  verifying.value = true;
  let checkingSource = Boolean(stored.value);
  try {
    if (stored.value)
      await assertDocumentAccess(
        stored.value,
        props.projectRef,
        controller.signal,
      );
    checkingSource = false;
    await assertDocumentUploadAccess(props.projectRef, controller.signal);
  } catch {
    parts.value = [];
    error.value = checkingSource ? "access" : "uploadAccess";
    return;
  } finally {
    verifying.value = false;
  }
  if (!canAttach()) return;
  const stem = file.value.name
    .replace(/\.[^.]*$/, "")
    .replace(/[^\p{L}\p{N}_-]+/gu, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 48);
  emit(
    "attach",
    new File(
      [payload.value],
      `${stem || "document"}-${documentFormat(file.value) ?? "text"}-${crypto.randomUUID().slice(0, 8)}.txt`,
      { type: "text/plain" },
    ),
  );
}
</script>

<template>
  <ModalDialog :title="t('documentImport.title')" @close="close">
    <div class="document-import" :inert="verifying">
      <strong
        >{{ file.name }} · {{ formatAttachmentSize(file.size, locale) }}</strong
      >
      <p>{{ t("documentImport.disclosure") }}</p>
      <p v-if="workMessage">{{ t("documentImport.working") }}</p>
      <p v-if="stored">{{ t("documentImport.stored") }}</p>
      <p v-if="verifying" role="status">{{ t("documentImport.verifying") }}</p>
      <p v-if="loading" role="status">{{ t("documentImport.loading") }}</p>
      <p v-else-if="error" role="alert">{{ t(`documentImport.${error}`) }}</p>
      <template v-else-if="parts.length">
        <p v-if="emptyCount" role="status">
          {{ t("documentImport.missing", { count: emptyCount }) }}
        </p>
        <div class="document-import__range">
          <label v-if="parts.length > 1">
            {{ t("documentImport.part") }}
            <select v-model="selected">
              <option :value="-1">{{ t("documentImport.all") }}</option>
              <option
                v-for="(item, index) in parts"
                :key="index"
                :value="index"
                :disabled="!item.text.trim()"
              >
                {{ label(item) }}
              </option>
            </select>
          </label>
          <label
            >{{ t("documentImport.from")
            }}<input
              v-model.number="start"
              type="number"
              min="1"
              :max="lines.length"
          /></label>
          <label
            >{{ t("documentImport.to")
            }}<input
              v-model.number="end"
              type="number"
              min="1"
              :max="lines.length"
          /></label>
        </div>
        <p v-if="range === undefined" role="alert">
          {{ t("documentImport.rangeError", { count: lines.length }) }}
        </p>
        <label>
          <strong>{{ t("documentImport.preview") }}</strong>
          <span>{{ heading }}</span>
          <textarea
            ref="preview"
            :value="body"
            readonly
            spellcheck="false"
            :aria-label="t('documentImport.preview')"
          />
        </label>
        <div class="document-import__selection">
          <button
            v-if="fragment"
            type="button"
            class="button"
            @click="fragment = undefined"
          >
            {{ t("documentImport.reset") }}
          </button>
          <button
            v-else
            type="button"
            class="button"
            @mousedown.prevent
            @click="takeSelection"
          >
            {{ t("documentImport.take") }}
          </button>
          <strong role="status">{{
            t("documentImport.bytes", { size, limit: availableBytes })
          }}</strong>
        </div>
        <p v-if="!availableBytes" role="alert">
          {{ t("documentImport.noRoom") }}
        </p>
        <p v-else-if="size > availableBytes" role="alert">
          {{ t("documentImport.excess") }}
        </p>
      </template>
    </div>
    <template #actions>
      <button type="button" class="button" @click="close">
        {{ t("common.cancel") }}
      </button>
      <button
        v-if="!parts.length && ((!stored && !error) || error === 'timeout')"
        type="button"
        class="button button--primary"
        :disabled="loading"
        @click="extract"
      >
        {{ t("documentImport.extract") }}
      </button>
      <button
        v-if="parts.length"
        type="button"
        class="button button--primary"
        :disabled="!ready || verifying"
        @click="attach"
      >
        {{ t("documentImport.attach") }}
      </button>
    </template>
  </ModalDialog>
</template>

<style scoped>
.document-import,
.document-import label {
  display: grid;
  min-width: 0;
  gap: 6px;
  overflow-wrap: anywhere;
}
.document-import p {
  margin: 0;
  color: var(--muted);
}
.document-import p[role="alert"] {
  color: var(--danger);
}
.document-import__range,
.document-import__selection {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
  margin: 4px 0;
}
.document-import__range label {
  flex: 1 1 100px;
}
.document-import__range label:has(select) {
  flex: 2 1 180px;
}
.document-import :is(textarea, select, input) {
  width: 100%;
  min-width: 0;
  padding: 6px;
  color: var(--text);
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 6px;
}
.document-import textarea {
  height: clamp(120px, 30dvh, 360px);
  resize: vertical;
  font: 0.875rem/1.45 monospace;
}
</style>
