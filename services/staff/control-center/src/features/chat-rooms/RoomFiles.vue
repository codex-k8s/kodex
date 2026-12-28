<script setup lang="ts">
import { computed, ref, watch } from "vue";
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

const props = defineProps<{ refs: string[]; projectRef: string }>();
const labels = useRoomLabels();
type Item = { file?: Artifact; preview?: string; missing?: boolean };
const items = ref<Item[]>([]);
const images = computed(() => items.value.filter((item) => item.preview));
const active = ref("");
const position = computed(() =>
  images.value.findIndex((item) => item.preview === active.value),
);
const current = computed(() => images.value[position.value]);
let signal: AbortSignal;
watch(
  () => JSON.stringify([props.projectRef, props.refs]),
  async (_, __, onCleanup) => {
    const task = new AbortController();
    signal = task.signal;
    const urls: string[] = [];
    items.value = props.refs.map(() => ({}));
    onCleanup(() => {
      task.abort();
      active.value = "";
      for (const url of urls) URL.revokeObjectURL(url);
    });
    let index = 0;
    const cancelled = () => task.signal.aborted;
    const queue = async () => {
      while (index < props.refs.length) {
        if (cancelled()) return;
        const n = index++;
        const item = items.value[n];
        const ref = props.refs[n];
        if (!item || !ref) continue;
        try {
          const file = await readProjectArtifact(
            props.projectRef,
            ref,
            task.signal,
          );
          task.signal.throwIfAborted();
          item.file = file;
          if (
            file.previewAvailable &&
            /^image\/(?:png|jpeg|webp|gif|avif)$/iu.test(file.mediaType)
          ) {
            const image = await readArtifactPreview(file, task.signal);
            task.signal.throwIfAborted();
            item.preview = URL.createObjectURL(image);
            urls.push(item.preview);
          }
        } catch (error) {
          if (cancelled()) return;
          if (
            !item.file ||
            ["forbidden", "unauthorized", "not-found"].includes(
              asProblem(error).kind,
            )
          ) {
            item.file = undefined;
            item.missing = true;
          }
        }
      }
    };
    await Promise.all([queue(), queue()]);
  },
  { immediate: true },
);
function step(direction: number) {
  const index =
    (position.value + direction + images.value.length) % images.value.length;
  active.value = images.value[index]?.preview ?? "";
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
  try {
    const revision = await readArtifactRevision(
      file.ref,
      file.currentRevisionRef,
      owner,
    );
    const bytes = await downloadRevisionContent(revision, "DOWNLOAD", owner);
    if (!owner.aborted) downloadBlob(bytes, file.fileName);
  } catch {
    if (owner.aborted) return;
    if (item.preview === active.value) active.value = "";
    if (item.preview) URL.revokeObjectURL(item.preview);
    item.preview = undefined;
    item.file = undefined;
    item.missing = true;
  }
}
</script>
<template>
  <div class="room-files">
    <div class="thumbnails" v-if="images.length">
      <button
        v-for="image in images"
        :key="image.preview"
        type="button"
        :aria-label="labels.original + ' · ' + image.file?.fileName"
        @click="active = image.preview ?? ''"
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
      <span v-else-if="!item.file" class="muted">{{
        item.missing ? labels.noFile : $t("common.loading")
      }}</span>
    </template>
    <Teleport to="body">
      <ModalDialog
        v-if="current?.file"
        :title="current.file.fileName"
        size="xl"
        @close="active = ''"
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
  background: transparent;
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
  object-fit: cover;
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
