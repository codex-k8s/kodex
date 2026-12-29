<script setup lang="ts">
import { computed, onUpdated, ref, watch } from "vue";
import { ChevronLeft, ChevronRight, Download, FileText } from "@lucide/vue";
import {
  readProjectArtifact,
  readArtifactRevision,
  downloadRevisionContent,
} from "@/shared/api/artifact-revisions";
import type { Artifact } from "@/shared/api/generated/openapi/types.gen";
import { asProblem } from "@/shared/api/problem";
import { readArtifactPreview } from "@/shared/api/artifact-preview";
import { downloadBlob } from "@/shared/ui/download-blob";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import { useRoomLabels } from "@/shared/ui/chat-room-labels";
import { type createRoomGallery, roomImageLimit } from "./model";

const props = defineProps<{
  refs: string[];
  revisions?: Record<string, string> | undefined;
  projectRef: string;
  gallery: ReturnType<typeof createRoomGallery>;
}>();
const labels = useRoomLabels();
const emit = defineEmits<{ layout: [] }>();
// При переходе от одной миниатюры к сетке браузер может ограничить
// scrollTop ещё до ResizeObserver. Восстанавливаем позицию после правки DOM.
onUpdated(() => emit("layout"));
type Item = {
  file?: Artifact;
  preview?: string;
  missing?: boolean;
  retryRevision?: string;
  loadingPreview?: boolean;
};
const items = ref<Item[]>([]);
const images = computed(() => items.value.filter((item) => item.preview));
const active = ref("");
const position = computed(() =>
  images.value.findIndex((item) => item.preview === active.value),
);
const current = computed(() => images.value[position.value]);
let signal: AbortSignal;
let selection = 0;
function close() {
  props.gallery.release(close);
  selection++;
  active.value = "";
}
function accessDenied(error: unknown) {
  const { kind, status } = asProblem(error);
  return (
    status === 401 || ["forbidden", "unauthorized", "not-found"].includes(kind)
  );
}
function retryRevision(error: unknown, revision: string | undefined) {
  return !accessDenied(error) && asProblem(error).kind === "unavailable"
    ? revision
    : undefined;
}
function discard(item: Item, retry?: string) {
  item.retryRevision = retry;
  if (item.preview === active.value) close();
  if (item.preview) URL.revokeObjectURL(item.preview);
  item.preview = undefined;
  item.file = undefined;
  item.missing = true;
}
async function loadItem(
  item: Item,
  ref: string,
  owner: AbortSignal,
  expected: string | undefined,
  withImages: boolean,
) {
  let file: Artifact;
  try {
    file = await readProjectArtifact(props.projectRef, ref, owner);
    owner.throwIfAborted();
    // Не подменяем вложение новой версией даже при правах на обе.
    if (
      !file.nextActions.includes("DOWNLOAD") ||
      ((props.revisions !== undefined || expected !== undefined) &&
        (!expected || expected !== file.currentRevisionRef))
    ) {
      discard(item);
      return;
    }
  } catch (error) {
    if (!owner.aborted) discard(item, retryRevision(error, expected));
    return;
  }
  // Ручная проверка может идти параллельно с первой загрузкой сообщения.
  if (
    withImages &&
    file.previewAvailable &&
    /^image\/(?:png|jpeg|webp|gif|avif)$/iu.test(file.mediaType) &&
    items.value.filter((entry) => entry.preview || entry.loadingPreview)
      .length < roomImageLimit
  ) {
    item.loadingPreview = true;
    try {
      const image = await readArtifactPreview(file, owner);
      owner.throwIfAborted();
      item.preview = URL.createObjectURL(image);
    } catch (error) {
      if (owner.aborted) return;
      if (accessDenied(error)) {
        discard(item);
        return;
      }
      // При временном сбое просмотра остаётся отдельное скачивание с проверкой прав.
      item.retryRevision = retryRevision(error, file.currentRevisionRef);
    } finally {
      item.loadingPreview = false;
    }
  }
  // Вставляем карточку один раз. Временная кнопка с длинным именем
  // меняла высоту ленты между получением метаданных и миниатюры.
  item.file = file;
}
async function retry(item: Item, index: number) {
  const ref = props.refs[index];
  const expected = item.retryRevision;
  if (
    !ref ||
    !expected ||
    signal.aborted ||
    items.value[index] !== item ||
    (props.revisions !== undefined && props.revisions[ref] !== expected)
  )
    return;
  // Повторяем только чтение карточки и миниатюры. Для открытия оригинала
  // или сохранения файла пользователь отдельно выбирает это действие.
  discard(item);
  item.missing = false;
  await loadItem(item, ref, signal, expected, true);
}
watch(
  () =>
    JSON.stringify([
      props.projectRef,
      props.refs.map((ref) => [ref, props.revisions?.[ref]]),
    ]),
  async (_, __, onCleanup) => {
    const task = new AbortController();
    signal = task.signal;
    items.value = props.refs.map(() => ({}));
    const entries = items.value;
    onCleanup(() => {
      task.abort();
      close();
      for (const entry of entries)
        if (entry.preview) URL.revokeObjectURL(entry.preview);
    });
    let index = 0;
    const cancelled = () => task.signal.aborted;
    const queue = async (end: number, withImages: boolean) => {
      while (index < end) {
        if (cancelled()) return;
        const n = index++;
        const item = items.value[n];
        const ref = props.refs[n];
        if (!item || !ref) continue;
        await loadItem(
          item,
          ref,
          task.signal,
          props.revisions?.[ref],
          withImages,
        );
      }
    };
    // В ответе сотрудника могут быть сотни файлов. Не запрашиваем
    // изображения сверх лимита. Документы и отказы оставляют место
    // следующему снимку в порядке сообщения, независимо от скорости сети.
    while (index < entries.length && !cancelled()) {
      const remaining = roomImageLimit - images.value.length;
      const end =
        remaining > 0
          ? Math.min(index + remaining, entries.length)
          : entries.length;
      await Promise.all([queue(end, remaining > 0), queue(end, remaining > 0)]);
    }
  },
  { immediate: true },
);
// Права на содержимое могли измениться после получения миниатюры.
// Каждое открытие проверяет ту же ревизию заново, в том числе при переходе стрелками.
async function openImage(item: Item) {
  const file = item.file;
  const preview = item.preview;
  if (!file || !preview) return;
  const owner = signal;
  props.gallery.select(close);
  const attempt = ++selection;
  try {
    const image = await readArtifactPreview(file, owner);
    if (owner.aborted || attempt !== selection || item.file !== file) return;
    URL.revokeObjectURL(preview);
    item.preview = URL.createObjectURL(image);
    active.value = item.preview;
  } catch (error) {
    // Отказ относится к конкретной миниатюре даже после перехода к соседней.
    // Повторно разрешённое изображение уже имеет другой адрес.
    if (owner.aborted || item.file !== file || item.preview !== preview) return;
    if (attempt === selection) close();
    else if (!accessDenied(error)) return;
    discard(item, retryRevision(error, file.currentRevisionRef));
  }
}
function step(direction: number) {
  const index =
    (position.value + direction + images.value.length) % images.value.length;
  const image = images.value[index];
  if (image) void openImage(image);
}
function key(event: KeyboardEvent) {
  if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
  event.preventDefault();
  step(event.key === "ArrowLeft" ? -1 : 1);
}
watch(active, (value, _, onCleanup) => {
  if (!value) return;
  document.addEventListener("keydown", key);
  onCleanup(() => document.removeEventListener("keydown", key));
});
async function download(item: Item) {
  if (!item.file) return;
  const owner = signal;
  const file = item.file;
  const isCurrent = () => !owner.aborted && item.file === file;
  try {
    const revision = await readArtifactRevision(
      file.ref,
      file.currentRevisionRef,
      owner,
    );
    if (!isCurrent()) return;
    const bytes = await downloadRevisionContent(revision, "DOWNLOAD", owner);
    if (isCurrent()) downloadBlob(bytes, file.fileName);
  } catch (error) {
    if (!isCurrent()) return;
    discard(item, retryRevision(error, file.currentRevisionRef));
  }
}
</script>
<template>
  <div class="room-files">
    <div class="thumbnails" v-if="images.length">
      <button
        v-for="image in images"
        :key="image.file?.ref"
        type="button"
        :aria-label="labels.original + ' · ' + image.file?.fileName"
        @click="openImage(image)"
      >
        <img :src="image.preview" :alt="image.file?.fileName" loading="lazy" />
      </button>
    </div>
    <template v-for="(item, index) in items" :key="refs[index]">
      <button
        v-if="item.file && !item.preview"
        type="button"
        class="button attachment"
        @click="download(item)"
      >
        <FileText :size="16" />{{ item.file.fileName }}<Download :size="16" />
      </button>
      <button
        v-if="item.retryRevision"
        type="button"
        class="button attachment"
        @click="retry(item, index)"
      >
        {{ labels.retryFile
        }}<template v-if="items.length > 1"> · {{ index + 1 }}</template>
      </button>
      <span v-else-if="!item.file" class="muted">{{
        item.missing ? labels.noFile : $t("common.loading")
      }}</span>
    </template>
    <Teleport to="body">
      <ModalDialog
        v-if="current?.file"
        :title="current.file.fileName"
        size="xl"
        @close="close"
      >
        <img
          class="original"
          :src="current.preview"
          :alt="current.file.fileName"
        />
        <template #actions>
          <button
            v-if="images.length > 1"
            type="button"
            class="button"
            :aria-label="labels.previous"
            @click="step(-1)"
          >
            <ChevronLeft :size="18" />
          </button>
          <span aria-live="polite"
            >{{ position + 1 }} / {{ images.length }}</span
          >
          <button
            v-if="images.length > 1"
            type="button"
            class="button"
            :aria-label="labels.next"
            @click="step(1)"
          >
            <ChevronRight :size="18" />
          </button>
          <button type="button" class="button" @click="download(current)">
            <Download :size="16" />{{ labels.download }}
          </button>
        </template>
      </ModalDialog>
    </Teleport>
  </div>
</template>
<style scoped>
.room-files {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 6px;
}
.thumbnails {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(88px, 100%), 1fr));
  gap: 4px;
  max-width: 510px;
}
.thumbnails button {
  background: var(--surface);
  padding: 0;
  border: 0;
  cursor: zoom-in;
  border-radius: 8px;
  overflow: hidden;
}
.thumbnails img {
  width: 100%;
  height: 100%;
  aspect-ratio: 1;
  display: block;
  object-fit: contain;
  max-height: 200px;
}
.attachment {
  white-space: normal;
  overflow-wrap: anywhere;
  justify-content: flex-start;
  text-align: start;
}
.attachment svg {
  flex: none;
}
.original {
  display: block;
  max-height: 65dvh;
  max-width: 100%;
  margin: auto;
  object-fit: contain;
}
</style>
