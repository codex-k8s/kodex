<script setup lang="ts">
import {
  readPreviewText,
  type PreviewText,
} from "../../src/shared/lib/preview-encoding";
import { computed, onMounted, ref, shallowRef } from "vue";
import { readArtifactPreview } from "../../src/features/files/api";
import FilePreviewDialog from "../../src/features/files/FilePreviewDialog.vue";
import VfsBrowser from "../../src/features/files/VfsBrowser.vue";
import AttachmentComposer from "../../src/shared/ui/AttachmentComposer.vue";
import ConfirmDialogHost from "../../src/shared/ui/ConfirmDialogHost.vue";
import type { Artifact } from "../../src/shared/api/generated/openapi/types.gen";

const options = new URLSearchParams(location.search);
const mediaTypes = {
  txt: "text/plain",
  pdf: "application/pdf",
  doc: "application/msword",
  docx: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
  xls: "application/vnd.ms-excel",
  xlsx: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
} as const;
const kind = (options.get("type") ?? "txt") as keyof typeof mediaTypes;
const artifact: Artifact = {
  ref: "art_fixture123456",
  currentRevisionRef: "arev_fixture123456",
  projectRef: "prj_fixture123456",
  fileName: `Синтетический файл.${kind}`,
  mediaType: mediaTypes[kind],
  sizeBytes: 1,
  digest: `sha256:${"a".repeat(64)}`,
  source: "CONTROL_CENTER",
  scanState: "CLEAN",
  previewAvailable: true,
  revision: 1,
  version: 1,
  agentBindings: [],
  createdAt: "2026-10-04T00:00:00Z",
  lifecycleState: "ACTIVE",
  nextActions: ["DOWNLOAD"],
};
const open = ref(true);
const canAdd = ref(true);
const ready = ref(false);
const external = shallowRef(
  options.has("external")
    ? [
        {
          artifact: {
            ...artifact,
            digest: options.get("digest") ?? "",
            sizeBytes: Number(options.get("size")),
          },
          ref: artifact.ref,
          name: artifact.fileName,
          mediaType: artifact.mediaType,
          size: Number(options.get("size")),
        },
      ]
    : [],
);
const body = shallowRef<Blob>();
const text = ref<PreviewText>();
const loading = ref(true);
const unavailable = ref(false);
const isVfs = computed(() => options.has("vfs"));
const labels = {
  find: "Найти",
  loading: "Загрузка",
  protectedPreview: "Безопасный предпросмотр",
  zoom: "Масштаб",
  unavailable: "Предпросмотр недоступен",
  size: "Размер",
  version: "Версия",
  source: "Источник",
  added: "Добавлен",
  close: "Закрыть",
  download: "Скачать",
};
onMounted(async () => {
  if (isVfs.value || options.has("import")) return;
  try {
    const bytes = await readArtifactPreview(
      artifact,
      new AbortController().signal,
    );
    if (kind === "txt") text.value = await readPreviewText(bytes);
    else body.value = bytes;
  } catch {
    unavailable.value = true;
  } finally {
    loading.value = false;
  }
});
</script>

<template>
  <main>
    <VfsBrowser v-if="isVfs" project-ref="prj_fixture123456" />
    <AttachmentComposer
      v-else-if="options.has('import')"
      :project-ref="options.has('assistant') ? undefined : 'prj_fixture123456'"
      :purpose="options.has('assistant') ? 'ASSISTANT_MESSAGE' : 'SESSION_TURN'"
      :additions-disabled="!canAdd"
      :work-message="options.has('active')"
      :compact="!options.has('professional')"
      :external-selections="external"
      draft-owner="fixture"
      draft-context="example"
      @change="ready = $event.ready"
      @detach-external="external = []"
    />
    <FilePreviewDialog
      v-else-if="open"
      :artifact="artifact"
      :preview-text="text"
      :document-body="body"
      :labels="labels"
      :loading="loading"
      :unavailable="unavailable"
      :format-bytes="String"
      :format-date="String"
      :source-label="String"
      delete-label="Удалить"
      action-unavailable-label="Недоступно"
      :lifecycle-available="false"
      @close="open = false"
    />
    <button v-if="options.has('import')" type="button" :disabled="!ready">
      Отправить
    </button>
    <button v-if="external.length" type="button" @click="external = []">
      Заменить выбор
    </button>
    <button v-if="options.has('import')" type="button" @click="canAdd = false">
      Отозвать доступ
    </button>
    <ConfirmDialogHost />
  </main>
</template>
