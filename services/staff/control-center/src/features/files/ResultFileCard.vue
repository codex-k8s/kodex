<script setup lang="ts">
import { supportViewURL } from "@/shared/api/support-context";
import {
  readPreviewText,
  type PreviewText,
} from "@/shared/lib/preview-encoding";
import { Check, CircleAlert, Copy, Download, FolderOpen, X } from "@lucide/vue";
import {
  computed,
  defineAsyncComponent,
  onBeforeUnmount,
  ref,
  shallowRef,
  useId,
  watch,
} from "vue";
import { useI18n } from "vue-i18n";

import type { ResultFolder } from "./result-folder";
import {
  downloadRevisionContent,
  readProjectArtifact,
  readArtifactRevision,
} from "@/shared/api/artifact-revisions";
import type { Artifact } from "@/shared/api/generated/openapi/types.gen";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import { asProblem, AppProblem } from "@/shared/api/problem";
import { formatFileSize } from "@/shared/lib/file-size";
import { downloadBlob } from "@/shared/ui/download-blob";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { readArtifactPreview } from "./api";
import { documentPreviewKind } from "@/shared/lib/document-preview";
import FilePreviewDialog from "./FilePreviewDialog.vue";
import FileTypeIcon from "./FileTypeIcon.vue";
import {
  artifactContentKey,
  canDownloadArtifact,
  supportsInlinePreview,
  type FilePreviewLabels,
} from "./model";

const ChatFileManager = defineAsyncComponent(
  () => import("./ChatFileManager.vue"),
);
const props = defineProps<{
  artifact: Artifact;
  chat?: boolean;
  attachmentPosition?: number;
  folder?: ResultFolder;
}>();
const displayName = computed(
  () =>
    props.folder?.name ??
    (props.attachmentPosition
      ? `${String(props.attachmentPosition)}. ${props.artifact.fileName}`
      : props.artifact.fileName),
);
const manager = ref<"file" | "folder">();
const { locale, t } = useI18n();
const emit = defineEmits<{ previewChange: [open: boolean] }>();
const open = ref(false);
watch(open, (value) => emit("previewChange", value), { flush: "sync" });
const loading = ref(false);
const downloading = ref(false);
const copied = ref(false);
const unavailable = ref(false);
const previewText = ref<PreviewText>();
const previewImage = ref<string>();
const previewDocument = ref<Blob>();
const problem = ref<AppProblem>();
const scanHintId = `artifact-scan-${useId()}`;
let pending: AbortController | undefined;
let downloadRequest: AbortController | undefined;
const downloadAllowed = computed(() => canDownloadArtifact(props.artifact));
const location = computed(() =>
  props.artifact.projectRef
    ? `/projects/${encodeURIComponent(props.artifact.projectRef)}/files?artifactRef=${encodeURIComponent(props.artifact.ref)}`
    : `/api/v1/artifacts/${encodeURIComponent(props.artifact.ref)}`,
);
const locationLabel = computed(() =>
  t(
    props.artifact.projectRef
      ? "files.resultCard.projectFiles"
      : "files.resultCard.organizationFiles",
  ),
);
const labels = computed<FilePreviewLabels>(() => ({
  added: t("files.resultCard.added"),
  close: t("common.close"),
  download: t("common.download"),
  find: t("files.resultCard.find"),
  loading: t("common.loading"),
  protectedPreview: t("files.resultCard.protectedPreview"),
  size: t("files.size"),
  source: t("files.artifactSource"),
  unavailable: t("files.previewUnavailable"),
  version: t("files.revision"),
  zoom: t("files.resultCard.zoom"),
}));
function size(value: number): string {
  return formatFileSize(value, locale.value);
}
function date(value: string): string {
  return new Date(value).toLocaleString(locale.value);
}
// После долгой сборки ZIP браузер может отклонить автоматическое скачивание.
// Сохраняем только в памяти карточки до явного клика, отмены или смены прав.
const prepared = shallowRef<{
  body: Blob;
  name: string;
  signal: AbortSignal;
  verify?: (signal: AbortSignal) => Promise<void>;
}>();
// Если жест истёк во время сетевой проверки, сохранение требует нового
// клика. После паузы или смены вкладки проверяем доступ заново.
const verifiedUntil = ref(0);
let saveTimer: ReturnType<typeof setTimeout> | undefined;
function forgetCheck(): void {
  clearTimeout(saveTimer);
  verifiedUntil.value = 0;
  if (typeof document !== "undefined")
    document.removeEventListener("visibilitychange", forgetCheck);
}
function clearPrepared(): void {
  forgetCheck();
  prepared.value?.signal.removeEventListener("abort", clearPrepared);
  prepared.value = undefined;
}
function offerDownload(
  body: Blob,
  name: string,
  signal: AbortSignal,
  verify?: (signal: AbortSignal) => Promise<void>,
): void {
  signal.throwIfAborted();
  // Архив собираем асинхронно после обхода вложенных каталогов. Даже
  // при isActive браузер может не принять отложенное скачивание ZIP.
  if (
    !props.folder &&
    (typeof navigator === "undefined" ||
      !("userActivation" in navigator) ||
      navigator.userActivation.isActive)
  ) {
    downloadBlob(body, name);
    return;
  }
  prepared.value = { body, name, signal, verify };
  signal.addEventListener("abort", clearPrepared, { once: true });
}
async function savePrepared(): Promise<void> {
  const file = prepared.value;
  if (!file || downloading.value) return;
  if (file.signal.aborted || !downloadAllowed.value) return clearPrepared();
  if (verifiedUntil.value > performance.now()) {
    clearPrepared();
    downloadBlob(file.body, file.name);
    return;
  }
  forgetCheck();
  const request = new AbortController();
  const signal = AbortSignal.any([request.signal, file.signal]);
  downloadRequest = request;
  downloading.value = true;
  try {
    if (file.verify) await file.verify(signal);
    else {
      const artifact = props.artifact;
      const [current, revision] = await Promise.all([
        readProjectArtifact(artifact.projectRef, artifact.ref, signal),
        readArtifactRevision(artifact.ref, artifact.currentRevisionRef, signal),
      ]);
      if (
        !canDownloadArtifact({ ...current, scanState: revision.scanState }) ||
        revision.digest !== artifact.digest ||
        revision.sizeBytes !== file.body.size ||
        revision.fileName !== file.name
      )
        throw new Error("Download changed");
    }
    if (signal.aborted || prepared.value !== file) return;
    if (!canDownloadArtifact(props.artifact)) return clearPrepared();
    if ("userActivation" in navigator && !navigator.userActivation.isActive) {
      if (typeof document !== "undefined") {
        if (document.hidden) return;
        document.addEventListener("visibilitychange", forgetCheck);
      }
      verifiedUntil.value = performance.now() + 5000;
      saveTimer = setTimeout(forgetCheck, 5000);
      return;
    }
    clearPrepared();
    downloadBlob(file.body, file.name);
  } catch (error) {
    if (signal.aborted) return;
    resetCard();
    problem.value =
      error instanceof AppProblem
        ? error
        : new AppProblem({
            status: 409,
            kind: "conflict",
            code: "CONFLICT",
            retryable: false,
          });
  } finally {
    if (downloadRequest === request) {
      downloadRequest = undefined;
      downloading.value = false;
    }
  }
}
function cancelDownload(): void {
  clearPrepared();
  downloadRequest?.abort();
  downloadRequest = undefined;
  downloading.value = false;
}
function resetCard(): void {
  cancelDownload();
  close();
}
function close(): void {
  pending?.abort();
  pending = undefined;
  if (previewImage.value) URL.revokeObjectURL(previewImage.value);
  manager.value = undefined;
  open.value = false;
  loading.value = false;
  copied.value = false;
  unavailable.value = false;
  previewText.value = undefined;
  previewImage.value = undefined;
  previewDocument.value = undefined;
  problem.value = undefined;
}
async function preview(): Promise<void> {
  close();
  if (props.folder) {
    manager.value = "folder";
    return;
  }
  const artifact = props.artifact;
  const request = new AbortController();
  pending = request;
  open.value = true;
  if (!supportsInlinePreview(artifact)) {
    unavailable.value = true;
    return;
  }
  loading.value = true;
  try {
    const body = await readArtifactPreview(artifact, request.signal);
    request.signal.throwIfAborted();
    if (
      artifact.mediaType.startsWith("text/") ||
      artifact.mediaType === "application/json"
    ) {
      if (body.size > 256 << 10) unavailable.value = true;
      else {
        const content = await readPreviewText(body);
        request.signal.throwIfAborted();
        previewText.value = content;
      }
    } else if (artifact.mediaType.startsWith("image/")) {
      previewImage.value = URL.createObjectURL(body);
    } else if (
      documentPreviewKind(artifact.mediaType) &&
      body.size <= 20 << 20
    ) {
      previewDocument.value = body;
    } else unavailable.value = true;
  } catch (error) {
    if (request.signal.aborted) return;
    problem.value = asProblem(error);
    unavailable.value = true;
  } finally {
    if (pending === request) loading.value = false;
  }
}
async function download(): Promise<void> {
  if (!downloadAllowed.value || downloading.value || prepared.value) return;
  const artifact = props.artifact;
  const request = new AbortController();
  // Область пользователя фиксируется до импорта ZIP и действует до сохранения файла.
  const signal = AbortSignal.any([request.signal, ownerRequestSignal()]);
  downloadRequest = request;
  downloading.value = true;
  problem.value = undefined;
  try {
    if (props.folder) {
      const folder = props.folder;
      const { resultArchive } = await import("./result-archive");
      signal.throwIfAborted();
      const archive = await resultArchive(folder, signal);
      offerDownload(archive.body, folder.name + ".zip", signal, archive.verify);
      return;
    }
    const data = await downloadRevisionContent(
      {
        ...artifact,
        artifactRef: artifact.ref,
        ref: artifact.currentRevisionRef,
      },
      "DOWNLOAD",
      signal,
    );
    offerDownload(data, artifact.fileName, signal);
  } catch (error) {
    if (signal.aborted) return;
    const failure = asProblem(error);
    if ([401, 403, 404].includes(failure.status)) resetCard();
    problem.value = failure;
  } finally {
    if (downloadRequest === request) {
      downloadRequest = undefined;
      downloading.value = false;
    }
  }
}
async function copyLocation(): Promise<void> {
  const current = pending;
  const path = supportViewURL(location.value);
  copied.value = false;
  problem.value = undefined;
  try {
    await navigator.clipboard.writeText(path);
    if (open.value && current === pending) copied.value = true;
  } catch (error) {
    if (open.value && current === pending) problem.value = asProblem(error);
  }
}
watch(
  [
    () => artifactContentKey(props.artifact),
    () => props.folder?.projectRef,
    () => props.folder?.runRef,
    () => props.folder?.path,
  ],
  resetCard,
  { flush: "sync" },
);
onBeforeUnmount(resetCard);
</script>

<template>
  <div class="result-file" :class="{ 'result-file--chat': chat }">
    <button
      class="result-file__open button button--ghost"
      type="button"
      @click="preview"
    >
      <FolderOpen
        v-if="folder"
        class="result-file__folder"
        :size="28"
        aria-hidden="true"
      />
      <FileTypeIcon v-else :artifact="artifact" />
      <span class="result-file__text">
        <strong class="result-file__name" :title="displayName">{{
          displayName
        }}</strong>
        <small v-if="folder"
          >{{ $t("files.resultCard.folder") }} · {{ locationLabel }}</small
        >
        <small v-else
          >{{ size(artifact.sizeBytes) }} · {{ locationLabel }}</small
        >
      </span>
    </button>
    <button
      v-if="downloadAllowed"
      type="button"
      class="icon-button result-file__download"
      :aria-label="
        downloading
          ? $t('files.resultCard.cancelDownload', { name: displayName })
          : folder
            ? $t('files.resultCard.archive', { name: folder.name })
            : `${labels.download}: ${displayName}`
      "
      :title="
        downloading
          ? $t('files.resultCard.cancelDownload', { name: displayName })
          : folder
            ? $t('files.resultCard.archive', { name: folder.name })
            : labels.download
      "
      @click="downloading ? cancelDownload() : download()"
    >
      <X v-if="downloading" :size="17" aria-hidden="true" />
      <Download v-else :size="17" aria-hidden="true" />
    </button>
    <span
      v-if="!folder && artifact.scanState === 'NOT_SCANNED'"
      class="result-file__scan"
    >
      <span tabindex="0" :aria-describedby="scanHintId">
        <CircleAlert :size="16" aria-hidden="true" />
      </span>
      <span :id="scanHintId" role="tooltip">{{
        $t("states.NOT_SCANNED")
      }}</span>
    </span>
    <StatusBadge v-else-if="!folder" :state="artifact.scanState" />
    <ProblemNotice v-if="problem && !open" :problem="problem" compact />
  </div>
  <Teleport v-if="open" to="body">
    <FilePreviewDialog
      :artifact="artifact"
      :labels="labels"
      :format-bytes="size"
      :format-date="date"
      :source-label="(source) => $t(`files.source.${source}`)"
      :loading="loading"
      :preview-text="previewText"
      :image-url="previewImage"
      :document-body="previewDocument"
      :unavailable="unavailable"
      :lifecycle-available="false"
      :delete-label="$t('common.delete')"
      :action-unavailable-label="$t('files.previewUnavailable')"
      no-lifecycle
      @close="close"
      @download="download"
    >
      <template #location>
        <dt>{{ $t("files.resultCard.location") }}</dt>
        <dd class="result-file__location">
          <template v-if="artifact.projectRef && chat">
            <button
              type="button"
              class="result-file__link"
              @click="manager = 'file'"
            >
              {{ locationLabel }}
            </button>
            <button
              class="icon-button"
              type="button"
              :aria-label="$t('vfs.structure')"
              :title="$t('vfs.structure')"
              @click="manager = 'folder'"
            >
              <FolderOpen :size="17" aria-hidden="true" />
            </button>
          </template>
          <RouterLink v-else-if="artifact.projectRef" :to="location">{{
            locationLabel
          }}</RouterLink>
          <span v-else>{{ locationLabel }}</span>
          <button
            class="icon-button"
            type="button"
            :aria-label="$t('files.resultCard.copyLocation')"
            :title="$t('files.resultCard.copyLocation')"
            @click="copyLocation"
          >
            <Check v-if="copied" :size="16" aria-hidden="true" />
            <Copy v-else :size="16" aria-hidden="true" />
          </button>
          <span class="sr-only" aria-live="polite">{{
            copied ? $t("files.resultCard.copied") : ""
          }}</span>
        </dd>
        <ProblemNotice v-if="problem" :problem="problem" compact />
      </template>
    </FilePreviewDialog>
  </Teleport>
  <ChatFileManager
    v-if="manager && artifact.projectRef"
    :project-ref="artifact.projectRef"
    :artifact="folder ? { ...artifact, folderPath: folder.name } : artifact"
    :initial-view="manager"
    @close="manager = undefined"
  />
  <Teleport v-if="prepared" to="body">
    <ModalDialog
      size="sm"
      :title="$t('files.resultCard.readyDownload')"
      @close="cancelDownload"
    >
      <p class="result-file__prepared">
        {{ prepared.name }} · {{ size(prepared.body.size) }}
      </p>
      <template #actions>
        <button type="button" class="button" @click="cancelDownload">
          {{ $t("common.cancel") }}
        </button>
        <button
          type="button"
          class="button button--primary"
          data-dialog-initial-focus
          :disabled="downloading"
          @click="savePrepared"
        >
          <Download :size="17" aria-hidden="true" />
          {{
            downloading
              ? labels.loading
              : verifiedUntil
                ? $t("files.resultCard.saveNow")
                : labels.download
          }}
        </button>
      </template>
    </ModalDialog>
  </Teleport>
</template>

<style scoped>
.result-file {
  position: relative;
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
  min-width: 0;
  padding: 4px 8px 8px;
  border: 1px solid var(--border);
  border-radius: 8px;
}
.result-file__open {
  display: flex;
  justify-content: flex-start;
  gap: 8px;
  min-width: 0;
  flex: 1 1 140px;
  text-align: left;
}
.result-file--chat .result-file__open {
  flex-basis: min(216px, calc(100% - 48px));
  padding-inline: 4px;
  gap: 6px;
}
.result-file--chat .result-file__name {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow-wrap: anywhere;
  white-space: normal;
}
.result-file--chat > .status-badge {
  margin-inline-start: auto;
}
.result-file__prepared {
  overflow-wrap: anywhere;
}
.result-file__folder {
  flex-shrink: 0;
  color: var(--accent);
}
.result-file__text {
  display: grid;
  min-width: 0;
}
.result-file__text > * {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.result-file__text small {
  color: var(--muted);
}
.result-file__scan {
  position: absolute;
  bottom: 3px;
  right: 3px;
  color: var(--muted);
}
.result-file__scan [role="tooltip"] {
  display: none;
  position: absolute;
  z-index: 3;
  right: 0;
  bottom: 100%;
  width: max-content;
  max-width: 180px;
  padding: 4px 8px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--surface);
}
.result-file__scan:hover [role="tooltip"],
.result-file__scan:focus-within [role="tooltip"] {
  display: block;
}
.result-file__location {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
  margin: 0;
}
.result-file__link {
  padding: 0;
  color: var(--accent);
  border: 0;
  background: none;
  cursor: pointer;
  text-decoration: underline;
  text-underline-offset: 3px;
  text-align: start;
}
</style>
