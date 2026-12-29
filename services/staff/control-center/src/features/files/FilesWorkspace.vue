<script setup lang="ts">
import { sameSnapshotValue } from "@/shared/lib/snapshot-equality";
import { supportViewRef } from "@/shared/api/support-context";
import {
  readPreviewText,
  type PreviewText,
} from "@/shared/lib/preview-encoding";
import { downloadRevisionContent } from "@/shared/api/artifact-revisions";
import { downloadBlob } from "@/shared/ui/download-blob";
import {
  FolderPlus,
  Folder,
  Download,
  Eye,
  RefreshCw,
  RotateCcw,
  Search,
  Trash2,
  Upload,
  X,
} from "@lucide/vue";
import {
  computed,
  nextTick,
  onBeforeUnmount,
  onMounted,
  onServerPrefetch,
  ref,
  shallowRef,
  useId,
  watch,
} from "vue";
import { useI18n } from "vue-i18n";
import { useProblemMessage } from "@/shared/ui/problem-message";
import {
  artifactProblemKey,
  maximumUploadBytes,
} from "@/shared/api/artifact-upload";
import { tabOwnerKey, useTabValue, tabString } from "@/shared/lib/tab-state";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import { useProjectFolders } from "./project-folders";
import { projectDirectory } from "./vfs-location";
import { RouterLink } from "vue-router";

import {
  deleteArtifactItem,
  loadArtifactImpact,
  loadArtifactPage,
  mutateArtifactsSequentially,
  purgeArtifactItem,
  readArtifactPreview,
  restoreArtifactItem,
  uploadArtifactItem,
  type ArtifactBulkReceipt,
  type ArtifactListItem,
} from "@/features/files/api";
import FileLifecycleDialog from "@/features/files/FileLifecycleDialog.vue";
import FilePreviewDialog from "@/features/files/FilePreviewDialog.vue";
import {
  documentPreviewKind,
  maximumDocumentPreviewBytes,
} from "@/shared/lib/document-preview";
import FileTypeIcon from "@/features/files/FileTypeIcon.vue";
import ArtifactBindingTargets from "@/features/files/ArtifactBindingTargets.vue";
import KubernetesCaptureOrigin from "@/features/files/KubernetesCaptureOrigin.vue";
import ArtifactRevisionHistory from "@/features/files/ArtifactRevisionHistory.vue";
import { bindingTargetEditable } from "@/features/files/binding-targets";
import TrashBulkDialog from "@/features/files/TrashBulkDialog.vue";
import {
  artifactContentKey,
  canDownloadArtifact,
  artifactLifecycleState,
  artifactLifecycleAnnounced,
  artifactSourceKinds,
  artifactSourcesForTab,
  matchesArtifactFilters,
  createUploadQueueItems,
  nextUploadQueueItems,
  supportsInlinePreview,
  uploadProgressPercent,
  type ArtifactLifecycleAction,
  type ArtifactLifecycleState,
  type ArtifactTrashBulkAction,
  type FileCollectionMode,
  type FileKind,
  type FilePreviewLabels,
  type FileSource,
  type FileTab,
  type UploadQueueItem,
} from "@/features/files/model";
import {
  onSupportFilesResume,
  onSupportFilesVerified,
  readVisiblePages,
  useArtifactCatalogRevision,
} from "./artifact-catalog-revision";
import { usePlatformStore } from "@/features/platform/store";
import type {
  Artifact,
  ArtifactBindingTarget,
  ArtifactImpact,
} from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import AsyncState from "@/shared/ui/AsyncState.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import {
  type AsyncEntityLoadRequest,
  useAsyncEntityCollection,
  useCursorInfiniteScroll,
} from "@/shared/ui/async-entity-picker";
import { useAdaptiveCursorPageSize } from "@/shared/ui/cursor-list";

const supportReadOnly = Boolean(supportViewRef());
const props = defineProps<{
  projectRef: string;
  mode: FileCollectionMode;
  folder?: string;
  initialArtifactRef?: string;
  initialTab?: Exclude<FileTab, "TRASH">;
  embedded?: boolean;
}>();
const emit = defineEmits<{
  selection: [ref: string];
  folder: [path: string, deepLink?: boolean];
}>();
const maximumTextPreviewBytes = 256 << 10;
const platform = usePlatformStore();
const fieldId = useId();
const { locale, t } = useI18n();
const problemMessage = useProblemMessage();
const fileInput = ref<HTMLInputElement>();
const scrollRoot = ref<HTMLElement>();
const sentinel = ref<HTMLElement>();
const loadedItemCount = ref(0);
const pageSize = useAdaptiveCursorPageSize({
  container: scrollRoot,
  itemSelector: ".file-collection-item",
  itemCount: loadedItemCount,
  estimatedItemHeight: 72,
  minimum: 8,
  maximum: 100,
});
const saved = useTabValue(
  () =>
    props.folder
      ? tabOwnerKey(
          platform.bootstrap?.organizationRef,
          platform.bootstrap?.currentUser.ref,
        )
      : "",
  () => props.folder ?? "",
  "file-list",
  "",
  tabString,
);
const [
  lastTab,
  lastKind,
  lastState,
  lastSource,
  lastSort,
  lastQuery,
  lastOffset,
] = new URLSearchParams(saved.value).getAll("s");
const sortBy = ref(
  lastSort === "name" || lastSort === "size" ? lastSort : "date",
);
const activeTab = ref<Exclude<FileTab, "TRASH">>(
  props.initialTab ??
    (lastTab === "RESULTS" || lastTab === "KNOWLEDGE" ? lastTab : "FILES"),
);
const kind = ref<FileKind>(
  lastKind === "DOCUMENT" || lastKind === "TEXT" || lastKind === "IMAGE"
    ? lastKind
    : "ALL",
);
const scanState = ref<"ALL" | Artifact["scanState"]>("ALL");
const source = ref<FileSource>("ALL");
if (
  lastState &&
  [
    "PENDING",
    "SCANNING",
    "CLEAN",
    "QUARANTINED",
    "NOT_SCANNED",
    "FAILED",
  ].includes(lastState)
)
  scanState.value = lastState as Artifact["scanState"];
source.value =
  artifactSourcesForTab(activeTab.value).find((s) => s === lastSource) ?? "ALL";
const {
  folders,
  writable,
  failure: folderFailure,
  refresh: refreshFolders,
  creating,
  name: folderName,
  error: folderError,
  busy: folderBusy,
  open: openDirectory,
  submit: submitDirectory,
} = useProjectFolders(props, () => activeTab.value === "FILES");
const selectedRef = ref(props.initialArtifactRef ?? "");
watch(selectedRef, (value) => emit("selection", value));
const selectedRefs = ref<string[]>([]);
const uploadQueue = ref<UploadQueueItem[]>([]);
const activeUploadCount = ref(0);
const uploadControllers = new Map<string, AbortController>();
const dragDepth = ref(0);
const dragActive = computed(() => dragDepth.value > 0);
const trashMode = computed(() => props.mode === "TRASH");
const filesPath = computed(
  () => `/projects/${encodeURIComponent(props.projectRef)}/files`,
);
const trashPath = computed(() => `${filesPath.value}/trash`);
const bindingBusy = ref("");
const contentBusy = ref(false);
const operationProblem = ref<AppProblem>();
const validationMessage = ref("");
const previewOpen = ref(false);
const previewText = ref<PreviewText>();
const previewImage = ref("");
const previewDocument = shallowRef<Blob>();
const previewArtifact = shallowRef<Artifact>();
let previewRequest: AbortController | undefined;
let downloadRequest: AbortController | undefined;
const previewUnavailable = ref(false);
const lifecycleDialog = ref<{
  action: ArtifactLifecycleAction;
  artifact: Artifact;
  state: ArtifactLifecycleState;
}>();
const bulkDialog = ref<{
  action: ArtifactTrashBulkAction;
  artifacts: Artifact[];
  impacts: Record<string, ArtifactImpact>;
}>();
const bulkReceipts = ref<ArtifactBulkReceipt[]>([]);
let uploadSequence = 0;
let disposed = false;

const collectionTab = computed<FileTab>(() =>
  trashMode.value ? "TRASH" : activeTab.value,
);
const sourceOptions = computed(() =>
  artifactSourcesForTab(collectionTab.value),
);

async function readPage(request: AsyncEntityLoadRequest) {
  const cacheCompatible =
    !supportReadOnly &&
    !props.folder &&
    !trashMode.value &&
    !request.query.trim();
  const page = await loadArtifactPage(
    props.projectRef,
    request,
    cacheCompatible
      ? { lifecycleState: "ACTIVE", allSources: true }
      : {
          projectFolder: props.folder,
          lifecycleState: trashMode.value ? "DELETED" : "ACTIVE",
          ...(trashMode.value && source.value === "ALL"
            ? { allSources: true as const }
            : {
                sourceKinds: artifactSourceKinds(
                  collectionTab.value,
                  source.value,
                ),
              }),
          ...(kind.value === "ALL" ? {} : { type: kind.value }),
          ...(scanState.value === "ALL" ? {} : { scanState: scanState.value }),
        },
  );
  return cacheCompatible
    ? {
        items: page.items.filter((item) =>
          matchesArtifactFilters(item.artifact, {
            kind: kind.value,
            scanState: scanState.value,
            source: source.value,
            tab: collectionTab.value,
          }),
        ),
        nextCursor: page.nextCursor,
      }
    : page;
}
const collection = useAsyncEntityCollection(readPage, {
  debounceMs: 500,
  immediate: false,
  pageSize,
});
const {
  error: loadError,
  hasMore,
  initialLoading,
  items: catalogItems,
  loadMore,
  loadingMore,
  query,
  total: catalogTotal,
  refresh: resetCollection,
  refreshPreservingItems: refresh,
  applySnapshot,
} = collection;

// Старая запись могла сохраниться с момента, когда доступ ещё был у пользователя.
// До чтения прямой ссылки скрываем и карточку, и совпадающую строку списка.
const unverified = ref(new Set<string>());
const items = computed(() =>
  unverified.value.size
    ? catalogItems.value.filter((item) => !unverified.value.has(item.id))
    : catalogItems.value,
);
const total = computed(() =>
  items.value.length === catalogItems.value.length
    ? catalogTotal.value
    : undefined,
);

function artifactListItem(artifact: Artifact): ArtifactListItem {
  return {
    artifact,
    description: artifact.mediaType,
    id: artifact.ref,
    label: artifact.fileName,
  };
}

function applyRealtimeSnapshot(): boolean {
  if (supportReadOnly || props.folder || trashMode.value || query.value.trim())
    return false;
  const snapshot = platform.realtimeSnapshot("ARTIFACT", props.projectRef);
  if (!snapshot) return false;
  applySnapshot({
    items: Object.values(platform.artifacts)
      .filter(
        (artifact) =>
          artifact.projectRef === props.projectRef &&
          matchesArtifactFilters(artifact, {
            kind: kind.value,
            scanState: scanState.value,
            source: source.value,
            tab: collectionTab.value,
          }),
      )
      .map(artifactListItem),
    nextCursor: snapshot.nextPageToken ?? null,
  });
  return true;
}

const artifactRealtimeRevision = useArtifactCatalogRevision(
  () => props.projectRef,
);
watch(
  () => items.value.length,
  (count) => {
    loadedItemCount.value = count;
  },
  { immediate: true },
);

const project = computed(() => platform.projects[props.projectRef]);
const canUpload = computed(
  () =>
    !supportReadOnly &&
    project.value?.nextActions.includes("UPLOAD_ARTIFACT") &&
    (!props.folder || writable.value),
);
const loadedArtifacts = computed(() =>
  items.value.map((item) => item.artifact),
);
const visibleFolders = computed(() =>
  kind.value === "ALL" && source.value === "ALL" && scanState.value === "ALL"
    ? folders.value.filter((item) =>
        item.name
          .toLocaleLowerCase()
          .includes(query.value.trim().toLocaleLowerCase()),
      )
    : [],
);
const filteredArtifacts = computed(() => {
  if (sortBy.value === "date") return loadedArtifacts.value;
  return [...loadedArtifacts.value].sort((a, b) =>
    sortBy.value === "name"
      ? a.fileName.localeCompare(b.fileName, locale.value, { numeric: true })
      : b.sizeBytes - a.sizeBytes,
  );
});
if (lastQuery) query.value = lastQuery;
let restoringOffset = Number(lastOffset) || 0;
watch(
  [
    scrollRoot,
    initialLoading,
    loadingMore,
    items,
    visibleFolders,
    sortBy,
    hasMore,
  ],
  async () => {
    await nextTick();
    if (
      disposed ||
      initialLoading.value ||
      loadingMore.value ||
      !scrollRoot.value ||
      loadError.value
    )
      return;
    if (restoringOffset) {
      const el = scrollRoot.value;
      el.scrollTop = restoringOffset;
      if (el.scrollTop >= restoringOffset - 1 || !hasMore.value)
        restoringOffset = 0;
    }
    if (hasMore.value && (restoringOffset || sortBy.value !== "date"))
      void loadMore();
  },
  { flush: "post" },
);
function persistList() {
  const params = new URLSearchParams();
  for (const s of [
    activeTab.value,
    kind.value,
    scanState.value,
    source.value,
    sortBy.value,
    query.value,
    String(scrollRoot.value?.scrollTop ?? 0),
  ])
    params.append("s", s);
  saved.value = params.toString();
}

const verifiedFile = shallowRef<Artifact>();
const selectedArtifact = computed(() => {
  if (unverified.value.has(selectedRef.value)) return undefined;
  const artifact =
    (supportReadOnly
      ? verifiedFile.value
      : platform.artifacts[selectedRef.value]) ??
    loadedArtifacts.value.find((item) => item.ref === selectedRef.value);
  return artifact?.projectRef === props.projectRef &&
    artifact.lifecycleState === (trashMode.value ? "DELETED" : "ACTIVE")
    ? artifact
    : undefined;
});
let exactRead: Promise<void> | undefined;
const supportResume = ref(0);
let supportCatalogRequest: AbortController | undefined;
let supportFileRequest: AbortController | undefined;
function cancelSupportFileRead() {
  supportFileRequest?.abort();
  supportFileRequest = undefined;
  verifiedFile.value = undefined;
}

async function verifySupportFile() {
  const value = selectedRef.value;
  if (!value || supportFileRequest || unverified.value.has(value)) return;
  const request = new AbortController();
  supportFileRequest = request;
  try {
    const artifact = await platform.readArtifact(
      value,
      request.signal,
      props.projectRef,
    );
    if (request.signal.aborted) return;
    checkFile(artifact, value);
    // Сохраняем ссылку, чтобы история версий не вернулась к первой странице.
    verifiedFile.value = sameSnapshotValue(selectedArtifact.value, artifact)
      ? selectedArtifact.value
      : artifact;
    if (
      previewArtifact.value?.ref === value &&
      artifactContentKey(artifact) !== artifactContentKey(previewArtifact.value)
    )
      closePreview();
  } catch (error) {
    if (request.signal.aborted) return;
    // Отказ точного чтения важнее даже запоздавшего ответа списка.
    unverified.value.add(value);
    if (previewArtifact.value?.ref === value) closePreview();
    selectedRef.value = "";
    operationProblem.value = asProblem(error);
  } finally {
    if (supportFileRequest === request) supportFileRequest = undefined;
  }
}

async function verifySupportCatalog() {
  if (
    supportCatalogRequest ||
    initialLoading.value ||
    loadingMore.value ||
    !catalogItems.value.length
  )
    return;
  const request = new AbortController();
  supportCatalogRequest = request;
  try {
    const page = await readVisiblePages(
      catalogItems.value.length,
      request.signal,
      (cursor, size) =>
        readPage({
          query: query.value,
          cursor,
          pageSize: size,
          signal: request.signal,
        }),
    );
    if (request.signal.aborted) return;
    if (
      catalogTotal.value !== page.total ||
      collection.nextCursor.value !== (page.nextCursor ?? null) ||
      !sameSnapshotValue(catalogItems.value, page.items)
    )
      applySnapshot(page);
  } catch (error) {
    if (request.signal.aborted) return;
    collection.cancel(true);
    loadError.value = error;
  } finally {
    if (supportCatalogRequest === request) supportCatalogRequest = undefined;
  }
}

function cancelSupportCatalogRead() {
  supportCatalogRequest?.abort();
  supportCatalogRequest = undefined;
}
if (supportReadOnly) {
  watch(
    [
      initialLoading,
      loadingMore,
      catalogItems,
      () => props.projectRef,
      () => props.folder,
    ],
    cancelSupportCatalogRead,
    { flush: "sync" },
  );
  watch(
    [selectedRef, () => props.projectRef, () => props.mode, supportResume],
    () => {
      cancelSupportFileRead();
      if (
        previewArtifact.value &&
        previewArtifact.value.ref !== selectedRef.value
      )
        closePreview();
    },
    { flush: "sync" },
  );
  onSupportFilesVerified(() => {
    void verifySupportFile();
    void verifySupportCatalog();
    refreshFolders(true);
  });
  onSupportFilesResume(() => {
    closePreview();
    resetCollection();
    supportResume.value++;
    refreshFolders();
  });
  onBeforeUnmount(() => {
    cancelSupportFileRead();
    cancelSupportCatalogRead();
  });
}
function checkFile(artifact: Artifact, value: string) {
  if (
    artifact.ref !== value ||
    artifact.projectRef !== props.projectRef ||
    artifact.lifecycleState !== (trashMode.value ? "DELETED" : "ACTIVE")
  )
    throw new Error("Artifact deep-link eligibility mismatch");
}
onServerPrefetch(async () => {
  await exactRead;
});
watch(
  [() => props.initialArtifactRef, supportResume],
  ([value], _previous, onCleanup) => {
    selectedRef.value = value ?? "";
    if (!value) return;
    unverified.value.add(value);
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    exactRead = (async () => {
      try {
        const artifact = await platform.readArtifact(
          value,
          controller.signal,
          props.projectRef,
        );
        if (controller.signal.aborted || selectedRef.value !== value) return;
        checkFile(artifact, value);
        if (supportReadOnly) verifiedFile.value = artifact;
        unverified.value.delete(value);
        if (props.folder) {
          const path = projectDirectory(props.projectRef, artifact.folderPath)
            ? artifact.folderPath
            : filesPath.value;
          if (path !== props.folder) emit("folder", path, true);
        }
      } catch (error) {
        if (controller.signal.aborted || selectedRef.value !== value) return;
        if (previewArtifact.value?.ref === value) closePreview();
        selectedRef.value = "";
        operationProblem.value = asProblem(error);
      }
    })();
  },
  { immediate: true, flush: "sync" },
);
// Переход из структуры проекта должен приводить к карточке даже за длинным
// списком. Обновления из realtime не перехватывают фокус повторно.
const fileDetails = ref<HTMLElement>();
let initialDetails = props.embedded ? props.initialArtifactRef : undefined;
function showDetails(element: HTMLElement) {
  element.focus({ preventScroll: true });
  element.scrollIntoView({ block: "nearest" });
}
watch(
  fileDetails,
  (element) => {
    if (!element || !initialDetails) return;
    const target = initialDetails;
    initialDetails = undefined;
    if (
      selectedRef.value !== target ||
      element.ownerDocument.activeElement?.closest(
        "input,textarea,select,[contenteditable=true]",
      )
    )
      return;
    showDetails(element);
  },
  { flush: "post" },
);
async function selectRow(reference: string) {
  initialDetails = undefined;
  selectedRef.value = reference;
  await nextTick();
  if (
    fileDetails.value &&
    selectedRef.value === reference &&
    window.matchMedia("(max-width: 760px)").matches
  )
    showDetails(fileDetails.value);
}
const selectedArtifacts = computed(() => {
  const refs = new Set(selectedRefs.value);
  return loadedArtifacts.value.filter((artifact) => refs.has(artifact.ref));
});
const selectableArtifacts = computed(() =>
  filteredArtifacts.value.filter((artifact) =>
    artifactLifecycleAnnounced(
      artifact,
      trashMode.value ? "RESTORE" : "DELETE",
    ),
  ),
);
const allVisibleSelected = computed(
  () =>
    selectableArtifacts.value.length > 0 &&
    selectableArtifacts.value.every((artifact) =>
      selectedRefs.value.includes(artifact.ref),
    ),
);
const canEmptyTrash = computed(
  () =>
    trashMode.value &&
    loadedArtifacts.value.some((artifact) =>
      artifactLifecycleAnnounced(artifact, "PURGE"),
    ),
);
const listProblem = computed(() =>
  loadError.value === undefined ? undefined : asProblem(loadError.value),
);
const previewLabels = computed<FilePreviewLabels>(() => ({
  added: locale.value.startsWith("en") ? "Added" : "Добавлен",
  close: t("common.close"),
  download: t("common.download"),
  find: locale.value.startsWith("en") ? "Find in file" : "Найти в файле",
  loading: t("common.loading"),
  protectedPreview: locale.value.startsWith("en")
    ? "Protected preview"
    : "Защищённый предпросмотр",
  size: t("files.size"),
  source: t("files.artifactSource"),
  unavailable: t("files.previewUnavailable"),
  version: t("files.revision"),
  zoom: locale.value.startsWith("en") ? "Zoom" : "Масштаб",
}));
const custom = computed(() =>
  locale.value.startsWith("en")
    ? {
        actionUnavailable:
          "This action is unavailable for the file. No file was changed.",
        activeRunsTitle: "Affected active runs",
        activeRunsUnavailable:
          "The affected active runs cannot be checked right now, so destructive actions are disabled. Already materialized input is not silently revoked.",
        activeSelection: "Selected files",
        allFiles: "Files",
        bulkDeleteContract:
          "Selected active files will be moved to trash and remain recoverable for 30 days.",
        bulkFailed: "Failed",
        bulkResultTitle: "Operation results",
        bulkSucceeded: "Completed",
        cancel: "Cancel",
        cancelUpload: "Cancel upload",
        clearSearch: "Clear search",
        confirmationHint:
          "Type the confirmation phrase exactly. This operation cannot be undone.",
        confirmationPhrase: "DELETE PERMANENTLY",
        delete: "Move to trash",
        deleteDescription:
          "The file will stop being available to new runs and can be restored for 30 days.",
        dropFiles: props.folder
          ? "Drop files to share with the project"
          : "Drop files to upload privately",
        emptyTrash: "Empty trash",
        failed: "Upload failed",
        grid: "Grid",
        impactUnavailable:
          "Already materialized inputs remain available to an active session; new turns no longer receive this file.",
        impactBlocked:
          "Resolve the listed dependencies or cancel the affected runs before retrying.",
        impactPreflight:
          "Dependencies and active runs are checked immediately before a destructive action.",
        impact: {
          activeRuns: "Active runs",
          activeRunsTruncated: "Only the first affected runs are shown.",
          attachments: "Immutable attachments",
          bindings: "Employee bindings",
          openRun: "Open and cancel",
          summary: "Deletion impact",
        },
        loaded: "Loaded",
        loadingMore: "Loading more…",
        knowledgeSources: "Knowledge sources",
        purge: "Delete permanently",
        purgeDescription:
          "The exact object version will be removed from storage without recovery.",
        preview: previewLabels.value,
        queued: "Queued",
        removeFromQueue: "Remove from upload queue",
        restore: "Restore",
        restoreDescription:
          "The file will return to the Project with its previous revision and bindings.",
        retry: "Retry",
        trash: "Trash",
        trashContract:
          "Files remain recoverable for 30 days. Permanent deletion removes the exact object version from storage.",
        trashEmpty: "No deleted files are available in this response.",
        purgeAt: "Permanent deletion",
        selectAll: "Select all loaded files",
        selected: "Selected",
        sequentialHint:
          "Files are processed one by one. A failure does not roll back successful operations and is reported separately.",
        uploadMore: props.folder ? "Upload to project" : "Upload privately",
        uploading: "Uploading",
        uploadQueue: "Upload queue",
        viewFilter: "Collection",
        view: "File view",
        lifecycle: {
          confirm: {
            DELETE: "Move to trash",
            PURGE: "Delete permanently",
            RESTORE: "Restore",
          },
          description: {
            DELETE:
              "The file will be hidden from future work and retained for 30 days.",
            PURGE:
              "The exact object version will be permanently removed from storage.",
            RESTORE: "The file will return to its previous Project scope.",
          },
          reason: {
            ACTION_NOT_ALLOWED:
              "This action is unavailable for the file in its current state.",
            IMPACT_BLOCKED:
              "The file is still used by active or immutable resources.",
            IMPACT_UNAVAILABLE:
              "The impact on active runs could not be checked, so the action is disabled.",
          },
          title: {
            DELETE: "Move file to trash?",
            PURGE: "Delete file permanently?",
            RESTORE: "Restore file?",
          },
        },
        bulk: {
          confirm: {
            DELETE: "Move to trash",
            EMPTY: "Empty trash",
            PURGE: "Delete permanently",
            RESTORE: "Restore selected",
          },
          description: {
            DELETE: "selected files will be moved to trash.",
            EMPTY: "files in the trash will be permanently deleted.",
            PURGE: "selected files will be permanently deleted.",
            RESTORE: "selected files will be restored to the Project.",
          },
          title: {
            DELETE: "Move selected files to trash?",
            EMPTY: "Empty the entire trash?",
            PURGE: "Delete selected files permanently?",
            RESTORE: "Restore selected files?",
          },
        },
      }
    : {
        actionUnavailable:
          "Это действие сейчас недоступно для файла. Файл не был изменён.",
        activeRunsTitle: "Затронутые активные запуски",
        activeRunsUnavailable:
          "Сейчас нельзя проверить затронутые активные запуски, поэтому необратимые действия отключены. Уже материализованный вход не отзывается скрыто.",
        activeSelection: "Выбранные файлы",
        allFiles: "Файлы",
        bulkDeleteContract:
          "Выбранные активные файлы будут перемещены в корзину и останутся доступными для восстановления 30 дней.",
        bulkFailed: "Ошибка",
        bulkResultTitle: "Результаты операции",
        bulkSucceeded: "Выполнено",
        cancel: "Отмена",
        cancelUpload: "Отменить загрузку",
        clearSearch: "Очистить поиск",
        confirmationHint:
          "Введите фразу подтверждения без изменений. Операцию нельзя отменить.",
        confirmationPhrase: "УДАЛИТЬ НАВСЕГДА",
        delete: "В корзину",
        deleteDescription:
          "Файл перестанет выдаваться новым запускам, но его можно будет восстановить в течение 30 дней.",
        dropFiles: props.folder
          ? "Перетащите файлы в общую папку проекта"
          : "Перетащите файлы для личной загрузки",
        emptyTrash: "Очистить корзину",
        failed: "Не удалось загрузить",
        grid: "Сетка",
        impactUnavailable:
          "Уже материализованный вход останется у активной сессии; новые ходы этот файл больше не получат.",
        impactBlocked:
          "Устраните указанные зависимости или отмените затронутые запуски и повторите действие.",
        impactPreflight:
          "Зависимости и активные запуски проверяются непосредственно перед необратимым действием.",
        impact: {
          activeRuns: "Активные запуски",
          activeRunsTruncated: "Показаны только первые затронутые запуски.",
          attachments: "Неизменяемые вложения",
          bindings: "Привязки к сотрудникам",
          openRun: "Открыть и отменить",
          summary: "Влияние удаления",
        },
        loaded: "Загружено",
        loadingMore: "Загружаем ещё…",
        knowledgeSources: "Источники знаний",
        purge: "Удалить навсегда",
        purgeDescription:
          "Точная версия объекта будет удалена из хранилища без возможности восстановления.",
        preview: previewLabels.value,
        queued: "В очереди",
        removeFromQueue: "Убрать из очереди загрузки",
        restore: "Восстановить",
        restoreDescription:
          "Файл вернётся в Проект с прежней ревизией и привязками.",
        retry: "Повторить",
        trash: "Корзина",
        trashContract:
          "Файлы можно восстановить в течение 30 дней. Необратимое удаление стирает точную версию объекта из хранилища.",
        trashEmpty: "В текущем ответе нет удалённых файлов.",
        purgeAt: "Необратимое удаление",
        selectAll: "Выбрать все загруженные файлы",
        selected: "Выбрано",
        sequentialHint:
          "Файлы обрабатываются последовательно. Ошибка одного файла не отменяет успешные операции и показывается отдельно.",
        uploadMore: props.folder ? "Загрузить в проект" : "Загрузить для себя",
        uploading: "Загружается",
        uploadQueue: "Очередь загрузки",
        viewFilter: "Раздел",
        view: "Вид файлов",
        lifecycle: {
          confirm: {
            DELETE: "Переместить в корзину",
            PURGE: "Удалить навсегда",
            RESTORE: "Восстановить",
          },
          description: {
            DELETE: "Файл будет скрыт от будущей работы и сохранён на 30 дней.",
            PURGE:
              "Точная версия объекта будет необратимо удалена из хранилища.",
            RESTORE: "Файл вернётся в прежнюю область Проекта.",
          },
          reason: {
            ACTION_NOT_ALLOWED:
              "Действие недоступно для файла в его текущем состоянии.",
            IMPACT_BLOCKED:
              "Файл используется активными или неизменяемыми ресурсами.",
            IMPACT_UNAVAILABLE:
              "Не удалось проверить влияние на активные запуски, поэтому действие отключено.",
          },
          title: {
            DELETE: "Переместить файл в корзину?",
            PURGE: "Удалить файл навсегда?",
            RESTORE: "Восстановить файл?",
          },
        },
        bulk: {
          confirm: {
            DELETE: "Переместить в корзину",
            EMPTY: "Очистить корзину",
            PURGE: "Удалить навсегда",
            RESTORE: "Восстановить выбранные",
          },
          description: {
            DELETE: "выбранных файлов будут перемещены в корзину.",
            EMPTY: "файлов в корзине будут необратимо удалены.",
            PURGE: "выбранных файлов будут необратимо удалены.",
            RESTORE: "выбранных файлов будут восстановлены в Проекте.",
          },
          title: {
            DELETE: "Переместить выбранные файлы в корзину?",
            EMPTY: "Очистить всю корзину?",
            PURGE: "Удалить выбранные файлы навсегда?",
            RESTORE: "Восстановить выбранные файлы?",
          },
        },
      },
);

watch(
  filteredArtifacts,
  (artifacts) => {
    if (
      selectedRef.value &&
      (selectedRef.value === props.initialArtifactRef ||
        (supportReadOnly && selectedRef.value === previewArtifact.value?.ref))
    )
      return;
    if (initialLoading.value && artifacts.length === 0) return;
    if (!artifacts.some((artifact) => artifact.ref === selectedRef.value))
      selectedRef.value = "";
  },
  { immediate: true },
);
watch(activeTab, () => {
  source.value = "ALL";
});
watch([activeTab, kind, scanState, source], () => {
  selectedRef.value = "";
  selectedRefs.value = [];
  if (!applyRealtimeSnapshot()) resetCollection();
});
watch(query, (value) => {
  if (!value.trim()) applyRealtimeSnapshot();
});
watch(artifactRealtimeRevision, () => {
  if (supportReadOnly) return;
  // Результаты поиска и папки имеют собственную выдачу. Старые строки
  // и предпросмотр нужно убрать до повторного чтения с текущими правами.
  if (!applyRealtimeSnapshot()) resetCollection();
});
watch(
  () => props.mode,
  () => {
    selectedRef.value = "";
    selectedRefs.value = [];
    if (!applyRealtimeSnapshot()) resetCollection();
  },
);

const infiniteScrollContext = computed(() =>
  JSON.stringify([
    props.projectRef,
    collectionTab.value,
    kind.value,
    scanState.value,
    source.value,
    query.value,
    supportReadOnly ? "" : artifactRealtimeRevision.value,
  ]),
);
useCursorInfiniteScroll({
  cursor: collection.nextCursor,
  root: scrollRoot,
  sentinel,
  enabled: () =>
    hasMore.value &&
    !initialLoading.value &&
    !loadingMore.value &&
    !listProblem.value,
  contextKey: infiniteScrollContext,
  loadMore,
});

function formatBytes(value: number): string {
  const units = ["BYTE", "KILOBYTE", "MEGABYTE", "GIGABYTE"] as const;
  let size = value;
  let unit = 0;
  while (size >= 1024 && unit < units.length - 1) {
    size /= 1024;
    unit += 1;
  }
  const formatted = new Intl.NumberFormat(locale.value, {
    maximumFractionDigits: unit === 0 ? 0 : 1,
  }).format(size);
  return t(`files.unit.${units[unit] ?? "BYTE"}`, { value: formatted });
}

function formatDate(value: string): string {
  return new Intl.DateTimeFormat(locale.value, {
    dateStyle: "medium",
    timeStyle: "short",
  }).format(new Date(value));
}

function sourceLabel(value: Artifact["source"]): string {
  return t(`files.source.${value}`);
}

function uploadPreviewArtifact(
  item: UploadQueueItem,
): Pick<Artifact, "fileName" | "mediaType"> {
  return {
    fileName: item.file.name,
    mediaType: item.file.type || "application/octet-stream",
  };
}

function replaceArtifact(artifact: Artifact): void {
  const existing = items.value.some((item) => item.id === artifact.ref);
  const visible = matchesArtifactFilters(artifact, {
    kind: kind.value,
    scanState: scanState.value,
    source: source.value,
    tab: collectionTab.value,
  });
  if (visible && (!query.value.trim() || existing))
    collection.upsert(artifactListItem(artifact));
  else if (existing) collection.remove(artifact.ref);
}

function updateUploadQueueItem(
  id: string,
  update: Partial<
    Pick<UploadQueueItem, "problem" | "progress" | "state" | "scanState">
  >,
): void {
  uploadQueue.value = uploadQueue.value.map((item) =>
    item.id === id ? { ...item, ...update } : item,
  );
}

function enqueueFiles(files: readonly File[]): void {
  if (!canUpload.value || files.length === 0) return;
  if (!trashMode.value) activeTab.value = "FILES";
  operationProblem.value = undefined;
  validationMessage.value = "";
  const queued = createUploadQueueItems(files, () => {
    uploadSequence += 1;
    return `upload-${String(uploadSequence)}`;
  }).map((item) =>
    item.file.size > maximumUploadBytes
      ? {
          ...item,
          problem: t("serverMessages.FILE_SIZE_LIMIT_EXCEEDED"),
          state: "FAILED" as const,
        }
      : item,
  );
  uploadQueue.value = [...uploadQueue.value, ...queued];
  processUploadQueue();
}

async function uploadQueueItem(item: UploadQueueItem): Promise<void> {
  const current = uploadQueue.value.find(
    (candidate) => candidate.id === item.id,
  );
  if (!current || current.state !== "QUEUED") return;
  const controller = new AbortController();
  uploadControllers.set(item.id, controller);
  activeUploadCount.value += 1;
  updateUploadQueueItem(item.id, {
    problem: undefined,
    progress: { loadedBytes: 0, totalBytes: item.file.size },
    state: "UPLOADING",
  });
  try {
    const artifact = await uploadArtifactItem(props.projectRef, item.file, {
      ...(props.folder ? { folderPath: props.folder } : {}),
      signal: controller.signal,
      onProgress: (progress) => {
        const queued = uploadQueue.value.find(
          (candidate) => candidate.id === item.id,
        );
        if (queued?.state === "UPLOADING")
          updateUploadQueueItem(item.id, { progress });
      },
    });
    if (!uploadQueue.value.some((candidate) => candidate.id === item.id))
      return;
    selectedRef.value = artifact.ref;
    replaceArtifact(artifact);
    updateUploadQueueItem(item.id, {
      progress: { loadedBytes: item.file.size, totalBytes: item.file.size },
      state: "SUCCEEDED",
      scanState: artifact.scanState,
    });
  } catch (error) {
    if (
      !controller.signal.aborted &&
      uploadQueue.value.some((candidate) => candidate.id === item.id)
    ) {
      const problem = asProblem(error);
      const fileError = artifactProblemKey(problem);
      updateUploadQueueItem(item.id, {
        problem: fileError
          ? t(fileError)
          : problemMessage(problem.code, "attachments.uploadFailed"),
        progress: undefined,
        state: "FAILED",
      });
    }
  } finally {
    if (uploadControllers.get(item.id) === controller)
      uploadControllers.delete(item.id);
    activeUploadCount.value = Math.max(0, activeUploadCount.value - 1);
    processUploadQueue();
  }
}

function processUploadQueue(): void {
  if (disposed) return;
  for (const item of nextUploadQueueItems(uploadQueue.value))
    void uploadQueueItem(item);
}

function upload(event: Event): void {
  const input = event.target as HTMLInputElement;
  const files = Array.from(input.files ?? []);
  input.value = "";
  enqueueFiles(files);
}

function handleDragEnter(event: DragEvent): void {
  if (!canUpload.value || !event.dataTransfer?.types.includes("Files")) return;
  event.preventDefault();
  dragDepth.value += 1;
}

function handleDragOver(event: DragEvent): void {
  if (!canUpload.value || !event.dataTransfer?.types.includes("Files")) return;
  event.preventDefault();
  event.dataTransfer.dropEffect = "copy";
}

function handleDragLeave(event: DragEvent): void {
  if (!canUpload.value || !event.dataTransfer?.types.includes("Files")) return;
  event.preventDefault();
  dragDepth.value = Math.max(0, dragDepth.value - 1);
}

function handleDrop(event: DragEvent): void {
  if (!canUpload.value) return;
  event.preventDefault();
  dragDepth.value = 0;
  enqueueFiles(Array.from(event.dataTransfer?.files ?? []));
}

function retryUpload(id: string): void {
  updateUploadQueueItem(id, {
    problem: undefined,
    progress: undefined,
    state: "QUEUED",
  });
  processUploadQueue();
}

function removeUpload(id: string): void {
  uploadQueue.value = uploadQueue.value.filter((item) => item.id !== id);
  uploadControllers.get(id)?.abort();
  processUploadQueue();
}

function clearFinishedUploads(): void {
  uploadQueue.value = uploadQueue.value.filter(
    (item) => item.state === "UPLOADING" || item.state === "QUEUED",
  );
}

// Для уже отправленной команды решение принимает сервер. При смене видимости
// отменяем подготовку и скрываем имена, в том числе в запоздалых квитанциях.
let lifecycleRead: AbortController | undefined;
let visibilityGeneration = 0;
function clearLifecycle() {
  visibilityGeneration++;
  lifecycleRead?.abort();
  lifecycleDialog.value = undefined;
  bulkDialog.value = undefined;
  bulkReceipts.value = [];
}
watch(
  [
    artifactRealtimeRevision,
    () => props.projectRef,
    () => props.mode,
    () => props.folder,
    query,
    collectionTab,
    kind,
    scanState,
    source,
  ],
  clearLifecycle,
  { flush: "sync" },
);
// При ручном обновлении страницы списка может не быть события.
watch(
  items,
  (current, previous) => {
    if (
      !lifecycleRead &&
      !lifecycleDialog.value &&
      !bulkDialog.value &&
      !bulkReceipts.value.length
    )
      return;
    const versions = new Map(
      current.map(({ artifact }) => [artifact.ref, artifact.version]),
    );
    if (
      previous.some(
        ({ artifact }) => versions.get(artifact.ref) !== artifact.version,
      )
    )
      clearLifecycle();
  },
  { flush: "sync" },
);

function hideDeniedFile(artifact: Artifact, problem: AppProblem): boolean {
  if (![401, 403, 404].includes(problem.status)) return false;
  clearLifecycle();
  unverified.value.add(artifact.ref);
  if (previewArtifact.value?.ref === artifact.ref) closePreview();
  operationProblem.value = problem;
  return true;
}

async function prepareLifecycle(
  prepare: (signal: AbortSignal) => Promise<void>,
) {
  if (disposed || supportReadOnly || contentBusy.value) return;
  const request = new AbortController();
  lifecycleRead = request;
  contentBusy.value = true;
  operationProblem.value = undefined;
  validationMessage.value = "";
  try {
    await prepare(request.signal);
  } catch (error) {
    if (!request.signal.aborted) operationProblem.value = asProblem(error);
  } finally {
    lifecycleRead = undefined;
    contentBusy.value = false;
  }
}
async function resolveLifecycleState(
  artifact: Artifact,
  action: ArtifactLifecycleAction,
  signal: AbortSignal,
): Promise<ArtifactLifecycleState> {
  if (action === "RESTORE") return artifactLifecycleState(artifact, action);
  try {
    return artifactLifecycleState(
      artifact,
      action,
      await loadArtifactImpact(artifact, action, signal),
    );
  } catch (error) {
    signal.throwIfAborted();
    const problem = asProblem(error);
    if (hideDeniedFile(artifact, problem)) throw problem;
    return artifactLifecycleState(artifact, action);
  }
}

async function openLifecycleDialog(
  artifact: Artifact,
  action: ArtifactLifecycleAction,
): Promise<void> {
  if (!artifactLifecycleAnnounced(artifact, action)) {
    validationMessage.value = custom.value.actionUnavailable;
    return;
  }
  await prepareLifecycle(async (signal) => {
    const state = await resolveLifecycleState(artifact, action, signal);
    signal.throwIfAborted();
    lifecycleDialog.value = { action, artifact, state };
  });
}

function lifecycleBlockLabel(
  artifact: Artifact,
  action: ArtifactLifecycleAction,
): string | undefined {
  return artifactLifecycleAnnounced(artifact, action)
    ? undefined
    : custom.value.lifecycle.reason.ACTION_NOT_ALLOWED;
}

function toggleSelection(artifactRef: string, selected: boolean): void {
  const refs = new Set(selectedRefs.value);
  if (selected) refs.add(artifactRef);
  else refs.delete(artifactRef);
  selectedRefs.value = [...refs];
}

function toggleAllVisible(): void {
  const refs = new Set(selectedRefs.value);
  if (allVisibleSelected.value) {
    for (const artifact of selectableArtifacts.value) refs.delete(artifact.ref);
  } else {
    for (const artifact of selectableArtifacts.value) refs.add(artifact.ref);
  }
  selectedRefs.value = [...refs];
}

async function prepareBulk(
  artifacts: readonly Artifact[],
  action: ArtifactTrashBulkAction,
  signal: AbortSignal,
): Promise<void> {
  const command = action === "EMPTY" ? "PURGE" : action;
  const impacts: Record<string, ArtifactImpact> = {};
  for (const artifact of artifacts) {
    const state = await resolveLifecycleState(artifact, command, signal);
    signal.throwIfAborted();
    if (!state.available) {
      lifecycleDialog.value = { action: command, artifact, state };
      return;
    }
    if (state.impact) impacts[artifact.ref] = state.impact;
  }
  bulkReceipts.value = [];
  bulkDialog.value = { action, artifacts: [...artifacts], impacts };
}

async function openSelectedBulk(
  action: Extract<ArtifactTrashBulkAction, "DELETE" | "RESTORE" | "PURGE">,
): Promise<void> {
  const artifacts = selectedArtifacts.value.filter((artifact) =>
    artifactLifecycleAnnounced(artifact, action),
  );
  if (artifacts.length === 0) return;
  await prepareLifecycle((signal) => prepareBulk(artifacts, action, signal));
}

async function loadEntireTrash(signal: AbortSignal): Promise<Artifact[]> {
  const artifacts: Artifact[] = [];
  const seenCursors = new Set<string>();
  let cursor: string | undefined;
  do {
    if (cursor && seenCursors.has(cursor))
      throw new Error("Artifact trash cursor did not advance");
    if (cursor) seenCursors.add(cursor);
    const page = await loadArtifactPage(
      props.projectRef,
      { cursor, query: "", signal },
      {
        allSources: true,
        lifecycleState: "DELETED",
      },
    );
    signal.throwIfAborted();
    artifacts.push(...page.items.map((item) => item.artifact));
    cursor = page.nextCursor ?? undefined;
  } while (cursor);
  return artifacts;
}

async function openEmptyTrash(): Promise<void> {
  await prepareLifecycle(async (signal) => {
    const trash = await loadEntireTrash(signal);
    signal.throwIfAborted();
    const artifacts = trash.filter((artifact) =>
      artifactLifecycleAnnounced(artifact, "PURGE"),
    );
    if (artifacts.length) await prepareBulk(artifacts, "EMPTY", signal);
    else validationMessage.value = custom.value.actionUnavailable;
  });
}

async function applyLifecycle(
  artifact: Artifact,
  action: ArtifactTrashBulkAction,
  impact: ArtifactImpact | undefined,
  generation: number,
) {
  let updated: Artifact | undefined;
  if (action === "RESTORE") updated = await restoreArtifactItem(artifact);
  else {
    if (!impact) throw new Error("Artifact impact is unavailable");
    if (action === "DELETE")
      updated = await deleteArtifactItem(artifact, impact);
    else await purgeArtifactItem(artifact, impact);
  }
  if (generation !== visibilityGeneration) return;
  if (updated) replaceArtifact(updated);
  else collection.remove(artifact.ref);
}

async function confirmBulkOperation(): Promise<void> {
  const operation = bulkDialog.value;
  if (!operation || contentBusy.value) return;
  const generation = visibilityGeneration;
  const owner = ownerRequestSignal();
  const project = props.projectRef;
  bulkDialog.value = undefined;
  contentBusy.value = true;
  operationProblem.value = undefined;
  try {
    const receipts = await mutateArtifactsSequentially(
      operation.artifacts,
      async (artifact) => {
        // Каждая команда отправляется отдельно. Следующая не наследует
        // сеанс пользователя, вошедшего во время предыдущего запроса.
        owner.throwIfAborted();
        if (disposed || project !== props.projectRef)
          throw new Error("Artifact operation scope changed");
        await applyLifecycle(
          artifact,
          operation.action,
          operation.impacts[artifact.ref],
          generation,
        );
      },
    );
    if (generation !== visibilityGeneration || owner.aborted) return;
    for (const receipt of receipts)
      if (receipt.problem) hideDeniedFile(receipt.artifact, receipt.problem);
    if (generation !== visibilityGeneration) return;
    bulkReceipts.value = receipts;
    selectedRefs.value = receipts
      .filter((receipt) => receipt.status === "FAILED")
      .map((receipt) => receipt.artifact.ref);
    selectedRef.value = "";
  } finally {
    contentBusy.value = false;
  }
}

async function confirmLifecycleOperation(): Promise<void> {
  const operation = lifecycleDialog.value;
  if (contentBusy.value || !operation) return;
  if (!operation.state.available) {
    validationMessage.value = custom.value.actionUnavailable;
    lifecycleDialog.value = undefined;
    return;
  }
  const generation = visibilityGeneration;
  contentBusy.value = true;
  operationProblem.value = undefined;
  validationMessage.value = "";
  try {
    await applyLifecycle(
      operation.artifact,
      operation.action,
      operation.state.impact,
      generation,
    );
    selectedRef.value = "";
    lifecycleDialog.value = undefined;
  } catch (error) {
    if (generation !== visibilityGeneration) return;
    const problem = asProblem(error);
    if (!hideDeniedFile(operation.artifact, problem))
      operationProblem.value = problem;
  } finally {
    contentBusy.value = false;
  }
}

async function changeBinding(
  artifact: Artifact,
  target: ArtifactBindingTarget,
  artifactVersion: number,
): Promise<void> {
  if (
    bindingBusy.value ||
    artifact.version !== artifactVersion ||
    !bindingTargetEditable(target)
  )
    return;
  bindingBusy.value = `${artifact.ref}:${target.agentRef}`;
  operationProblem.value = undefined;
  try {
    replaceArtifact(
      await platform.changeArtifactAgentBinding(
        artifact,
        target.agentRef,
        !target.bound,
      ),
    );
  } catch (error) {
    operationProblem.value = asProblem(error);
  } finally {
    bindingBusy.value = "";
  }
}

watch(
  () => {
    const file = previewArtifact.value;
    if (!file) return;
    return JSON.stringify([
      props.projectRef,
      props.mode,
      artifactContentKey(file),
      artifactContentKey(
        supportReadOnly ? undefined : platform.artifacts[file.ref],
      ),
      artifactContentKey(
        // Новая строка могла сдвинуть файл за край страницы. В режиме
        // просмотра его доступность отдельно подтверждает точное чтение.
        catalogItems.value.find((item) => item.id === file.ref)?.artifact ??
          (supportReadOnly ? file : undefined),
      ),
    ]);
  },
  (current, previous) => {
    if (previous && current) closePreview();
  },
  { flush: "sync" },
);

function clearPreview(): void {
  previewArtifact.value = undefined;
  downloadRequest?.abort();
  downloadRequest = undefined;
  contentBusy.value = false;
  previewRequest?.abort();
  previewRequest = undefined;
  previewText.value = undefined;
  previewDocument.value = undefined;
  previewUnavailable.value = false;
  if (previewImage.value) URL.revokeObjectURL(previewImage.value);
  previewImage.value = "";
}

async function openPreview(artifact: Artifact): Promise<void> {
  selectedRef.value = artifact.ref;
  clearPreview();
  previewArtifact.value = artifact;
  previewOpen.value = true;
  operationProblem.value = undefined;
  if (!supportsInlinePreview(artifact)) {
    previewUnavailable.value = true;
    return;
  }
  const request = new AbortController();
  previewRequest = request;
  contentBusy.value = true;
  try {
    const body = await readArtifactPreview(artifact, request.signal);
    if (request.signal.aborted) return;
    if (
      artifact.mediaType.startsWith("text/") ||
      artifact.mediaType === "application/json"
    ) {
      if (body.size > maximumTextPreviewBytes) previewUnavailable.value = true;
      else {
        const text = await readPreviewText(body);
        request.signal.throwIfAborted();
        previewText.value = text;
      }
    } else if (artifact.mediaType.startsWith("image/")) {
      previewImage.value = URL.createObjectURL(body);
    } else if (
      documentPreviewKind(artifact.mediaType) &&
      body.size <= maximumDocumentPreviewBytes
    ) {
      previewDocument.value = body;
    } else previewUnavailable.value = true;
  } catch (error) {
    if (request.signal.aborted) return;
    operationProblem.value = asProblem(error);
    if ([401, 403, 404].includes(operationProblem.value.status)) closePreview();
    else previewUnavailable.value = true;
  } finally {
    if (previewRequest === request) contentBusy.value = false;
  }
}

async function download(artifact: Artifact): Promise<void> {
  if (contentBusy.value || !canDownloadArtifact(artifact)) return;
  const request = new AbortController();
  downloadRequest = request;
  contentBusy.value = true;
  operationProblem.value = undefined;
  try {
    const body = await downloadRevisionContent(
      {
        ...artifact,
        artifactRef: artifact.ref,
        ref: artifact.currentRevisionRef,
      },
      "DOWNLOAD",
      request.signal,
    );
    request.signal.throwIfAborted();
    downloadBlob(body, artifact.fileName);
  } catch (error) {
    if (request.signal.aborted) return;
    const failure = asProblem(error);
    if ([401, 403, 404].includes(failure.status)) closePreview();
    operationProblem.value = failure;
  } finally {
    if (downloadRequest === request) {
      downloadRequest = undefined;
      contentBusy.value = false;
    }
  }
}

function closePreview(): void {
  previewOpen.value = false;
  clearPreview();
}

onMounted(() => {
  if (!applyRealtimeSnapshot()) refresh();
});
onBeforeUnmount(() => {
  clearLifecycle();
  if (props.folder) persistList();
  disposed = true;
  for (const controller of uploadControllers.values()) controller.abort();
  uploadControllers.clear();
  clearPreview();
});
</script>

<template>
  <section
    class="files-workspace"
    :class="{ 'files-workspace--drag-active': dragActive }"
    :aria-label="t('files.title')"
    @dragenter="handleDragEnter"
    @dragover="handleDragOver"
    @dragleave="handleDragLeave"
    @drop="handleDrop"
  >
    <input
      :id="`${fieldId}-upload`"
      ref="fileInput"
      :name="`${fieldId}-upload`"
      class="sr-only"
      type="file"
      multiple
      :disabled="!canUpload || trashMode"
      accept=".txt,.md,.markdown,.csv,.json,.pdf,.png,.jpg,.jpeg,.gif,.webp,.doc,.docx,.odt,.xls,.xlsx,.ods,.ppt,.pptx"
      :aria-label="$t('common.upload')"
      @change="upload"
    />
    <div v-if="dragActive" class="files-workspace__drop-overlay">
      <Upload :size="32" aria-hidden="true" />
      <strong>{{ custom.dropFiles }}</strong>
    </div>
    <div class="files-workspace__toolbar">
      <label class="files-workspace__search" :for="`${fieldId}-search`">
        <Search :size="16" aria-hidden="true" />
        <span class="sr-only">{{ $t("files.search") }}</span>
        <input
          :id="`${fieldId}-search`"
          v-model="query"
          :name="`${fieldId}-search`"
          type="search"
          :placeholder="$t('files.search')"
        />
        <button
          v-if="query"
          type="button"
          :title="custom.clearSearch"
          :aria-label="custom.clearSearch"
          @click="query = ''"
        >
          <X :size="15" aria-hidden="true" />
        </button>
      </label>
      <label v-if="!trashMode" :for="`${fieldId}-tab`">
        <span class="sr-only">{{ custom.viewFilter }}</span>
        <select
          :id="`${fieldId}-tab`"
          v-model="activeTab"
          :name="`${fieldId}-tab`"
          :aria-label="custom.viewFilter"
        >
          <option value="FILES">{{ $t("files.tab.FILES") }}</option>
          <option value="KNOWLEDGE">{{ custom.knowledgeSources }}</option>
          <option value="RESULTS">{{ $t("files.tab.RESULTS") }}</option>
        </select>
      </label>
      <RouterLink
        v-if="!embedded"
        class="button button--small"
        :to="trashMode ? filesPath : trashPath"
      >
        <RotateCcw v-if="trashMode" :size="16" aria-hidden="true" />
        <Trash2 v-else :size="16" aria-hidden="true" />
        {{ trashMode ? custom.allFiles : custom.trash }}
      </RouterLink>
      <label :for="`${fieldId}-kind`">
        <span class="sr-only">{{ $t("files.typeFilter") }}</span>
        <select
          :id="`${fieldId}-kind`"
          v-model="kind"
          :name="`${fieldId}-kind`"
          :aria-label="$t('files.typeFilter')"
        >
          <option value="ALL">{{ $t("files.kind.ALL") }}</option>
          <option value="TEXT">{{ $t("files.kind.TEXT") }}</option>
          <option value="DOCUMENT">{{ $t("files.kind.DOCUMENT") }}</option>
          <option value="IMAGE">{{ $t("files.kind.IMAGE") }}</option>
        </select>
      </label>
      <label :for="`${fieldId}-state`">
        <span class="sr-only">{{ $t("files.stateFilter") }}</span>
        <select
          :id="`${fieldId}-state`"
          v-model="scanState"
          :name="`${fieldId}-state`"
          :aria-label="$t('files.stateFilter')"
        >
          <option value="ALL">{{ $t("files.allStates") }}</option>
          <option value="PENDING">{{ $t("states.PENDING") }}</option>
          <option value="SCANNING">{{ $t("states.SCANNING") }}</option>
          <option value="CLEAN">{{ $t("states.CLEAN") }}</option>
          <option value="NOT_SCANNED">{{ $t("states.NOT_SCANNED") }}</option>
          <option value="QUARANTINED">{{ $t("states.QUARANTINED") }}</option>
          <option value="FAILED">{{ $t("states.FAILED") }}</option>
        </select>
      </label>
      <label class="desktop-only" :for="`${fieldId}-source`">
        <span class="sr-only">{{ $t("files.sourceFilter") }}</span>
        <select
          :id="`${fieldId}-source`"
          v-model="source"
          :name="`${fieldId}-source`"
          :aria-label="$t('files.sourceFilter')"
        >
          <option value="ALL">{{ $t("files.allSources") }}</option>
          <option
            v-for="sourceOption in sourceOptions"
            :key="sourceOption"
            :value="sourceOption"
          >
            {{ $t(`files.source.${sourceOption}`) }}
          </option>
        </select>
      </label>
      <select v-if="folder" v-model="sortBy" :aria-label="$t('files.sortBy')">
        <option value="date">{{ $t("files.sortDate") }}</option>
        <option value="name">{{ $t("files.sortName") }}</option>
        <option value="size">{{ $t("files.sortSize") }}</option>
      </select>
      <span class="files-workspace__count mono">
        {{
          total === undefined
            ? `${custom.loaded} ${String(items.length)}`
            : $t("files.loadedOfTotal", { loaded: items.length, total })
        }}
      </span>
      <button
        v-if="canUpload && folder"
        class="button"
        type="button"
        @click="openDirectory"
      >
        <FolderPlus :size="16" />{{ $t("files.createDirectory") }}
      </button>
      <button
        v-if="canUpload && !trashMode"
        class="button button--primary"
        type="button"
        @click="fileInput?.click()"
      >
        <Upload :size="16" aria-hidden="true" />
        {{ custom.uploadMore }}
      </button>
    </div>

    <ProblemNotice
      v-if="folderFailure"
      :problem="folderFailure"
      @retry="refreshFolders()"
    />
    <Teleport to="body"
      ><ModalDialog
        v-if="creating"
        :title="$t('files.createDirectory')"
        :busy="folderBusy"
        size="sm"
        @close="creating = false"
      >
        <form class="directory-form" @submit.prevent="submitDirectory">
          <label
            >{{ $t("files.directoryName")
            }}<input
              v-model="folderName"
              autofocus
              :disabled="folderBusy"
              @input="folderError = ''"
          /></label>
          <p v-if="folderError" role="alert" class="field-error">
            {{ folderError }}
          </p>
          <footer>
            <button
              type="button"
              class="button"
              :disabled="folderBusy"
              @click="creating = false"
            >
              {{ $t("common.cancel") }}
            </button>
            <button class="button button--primary" :disabled="folderBusy">
              {{ $t("files.createDirectory") }}
            </button>
          </footer>
        </form>
      </ModalDialog></Teleport
    >
    <section v-if="uploadQueue.length > 0" class="upload-queue">
      <header>
        <div>
          <strong>{{ custom.uploadQueue }}</strong>
          <span class="mono">{{ uploadQueue.length }}</span>
        </div>
        <button
          class="button button--small"
          type="button"
          :disabled="uploadQueue.every((item) => item.state === 'UPLOADING')"
          @click="clearFinishedUploads"
        >
          {{ $t("common.close") }}
        </button>
      </header>
      <ul>
        <li v-for="item in uploadQueue" :key="item.id">
          <FileTypeIcon :artifact="uploadPreviewArtifact(item)" />
          <span>
            <strong>{{ item.file.name }}</strong>
            <small>
              {{ formatBytes(item.file.size) }} ·
              {{
                item.state === "UPLOADING"
                  ? `${custom.uploading}${
                      uploadProgressPercent(item.progress) === undefined
                        ? ""
                        : ` ${uploadProgressPercent(item.progress)}%`
                    }`
                  : item.state === "QUEUED"
                    ? custom.queued
                    : item.state === "FAILED"
                      ? item.problem || custom.failed
                      : item.scanState
                        ? $t(`states.${item.scanState}`)
                        : $t("files.uploaded")
              }}
            </small>
            <progress
              v-if="item.state === 'UPLOADING'"
              :value="item.progress?.loadedBytes"
              :max="Math.max(1, item.file.size)"
            ></progress>
          </span>
          <button
            v-if="item.state === 'FAILED'"
            class="icon-button"
            type="button"
            :title="custom.retry"
            :aria-label="`${custom.retry}: ${item.file.name}`"
            @click="retryUpload(item.id)"
          >
            <RefreshCw :size="16" aria-hidden="true" />
          </button>
          <button
            v-else
            class="icon-button"
            type="button"
            :title="
              item.state === 'UPLOADING'
                ? custom.cancelUpload
                : custom.removeFromQueue
            "
            :aria-label="`${
              item.state === 'UPLOADING'
                ? custom.cancelUpload
                : custom.removeFromQueue
            }: ${item.file.name}`"
            @click="removeUpload(item.id)"
          >
            <X :size="16" aria-hidden="true" />
          </button>
        </li>
      </ul>
    </section>

    <section
      v-if="!supportReadOnly && (trashMode || selectedArtifacts.length > 0)"
      :class="trashMode ? 'trash-toolbar' : 'selection-toolbar'"
    >
      <div>
        <strong>{{ trashMode ? custom.trash : custom.activeSelection }}</strong>
        <p>
          {{ trashMode ? custom.trashContract : custom.bulkDeleteContract }}
        </p>
      </div>
      <div class="trash-toolbar__actions">
        <label class="trash-toolbar__select-all">
          <input
            type="checkbox"
            :name="`${fieldId}-select-all`"
            :checked="allVisibleSelected"
            :disabled="selectableArtifacts.length === 0 || contentBusy"
            @change="toggleAllVisible"
          />
          <span>{{ custom.selectAll }}</span>
        </label>
        <span v-if="selectedArtifacts.length > 0" class="mono">
          {{ custom.selected }} {{ selectedArtifacts.length }}
        </span>
        <button
          v-if="!trashMode && selectedArtifacts.length > 0"
          class="button button--small button--danger"
          type="button"
          :disabled="contentBusy"
          @click="openSelectedBulk('DELETE')"
        >
          <Trash2 :size="16" aria-hidden="true" />
          {{ custom.bulk.confirm.DELETE }}
        </button>
        <button
          v-if="trashMode && selectedArtifacts.length > 0"
          class="button button--small"
          type="button"
          :disabled="contentBusy"
          @click="openSelectedBulk('RESTORE')"
        >
          <RotateCcw :size="16" aria-hidden="true" />
          {{ custom.bulk.confirm.RESTORE }}
        </button>
        <button
          v-if="trashMode && selectedArtifacts.length > 0"
          class="button button--small button--danger"
          type="button"
          :disabled="contentBusy"
          @click="openSelectedBulk('PURGE')"
        >
          <Trash2 :size="16" aria-hidden="true" />
          {{ custom.bulk.confirm.PURGE }}
        </button>
        <button
          v-if="trashMode"
          class="button button--danger"
          type="button"
          :disabled="contentBusy || !canEmptyTrash"
          :title="canEmptyTrash ? undefined : custom.actionUnavailable"
          @click="openEmptyTrash"
        >
          <Trash2 :size="16" aria-hidden="true" />
          {{ custom.emptyTrash }}
        </button>
      </div>
    </section>

    <section
      v-if="bulkReceipts.length > 0"
      class="bulk-operation-receipts"
      aria-live="polite"
    >
      <header>
        <strong>{{ custom.bulkResultTitle }}</strong>
        <button
          class="icon-button"
          type="button"
          :aria-label="$t('common.close')"
          :title="$t('common.close')"
          @click="bulkReceipts = []"
        >
          <X :size="15" aria-hidden="true" />
        </button>
      </header>
      <ul>
        <li v-for="receipt in bulkReceipts" :key="receipt.artifact.ref">
          <strong>{{ receipt.artifact.fileName }}</strong>
          <span
            :class="
              receipt.status === 'SUCCEEDED'
                ? 'bulk-operation-receipts__success'
                : 'bulk-operation-receipts__failure'
            "
          >
            {{
              receipt.status === "SUCCEEDED"
                ? custom.bulkSucceeded
                : custom.bulkFailed
            }}
          </span>
          <small v-if="receipt.problem">
            {{ problemMessage(receipt.problem.code) }}
          </small>
        </li>
      </ul>
    </section>

    <ProblemNotice
      v-if="operationProblem"
      :problem="operationProblem"
      compact
    />
    <p v-if="validationMessage" class="field-error" role="alert">
      {{ validationMessage }}
    </p>
    <ProblemNotice
      v-if="listProblem && items.length > 0"
      :problem="listProblem"
      @retry="refresh"
    />

    <AsyncState
      :loading="initialLoading && items.length === 0"
      :problem="items.length === 0 ? listProblem : undefined"
      :empty="
        items.length === 0 &&
        !visibleFolders.length &&
        !hasMore &&
        !query.trim() &&
        !selectedArtifact
      "
      :empty-title="$t('files.emptyTitle')"
      :empty-text="$t('files.emptyText')"
      @retry="refresh"
    >
      <div
        class="files-workspace__layout"
        :class="{
          'files-workspace__layout--details': Boolean(selectedArtifact),
          'files-workspace__layout--embedded': embedded,
        }"
      >
        <div ref="scrollRoot" class="files-workspace__scroll">
          <button
            v-for="child in visibleFolders"
            :key="child.path"
            type="button"
            class="directory-row"
            @click="emit('folder', child.path)"
          >
            <Folder :size="22" />{{ child.name }}
          </button>
          <section
            v-if="!visibleFolders.length && filteredArtifacts.length === 0"
            class="empty-state files-workspace__filtered-empty"
          >
            <h2>
              {{ trashMode ? custom.trashEmpty : $t("files.noMatches") }}
            </h2>
            <p>
              {{ trashMode ? custom.trashContract : $t("files.noMatchesText") }}
            </p>
          </section>

          <div v-if="filteredArtifacts.length" class="files-list" role="list">
            <div class="files-list__head desktop-only" aria-hidden="true">
              <span>{{ $t("files.file") }}</span>
              <span class="files-list__binding">{{ $t("files.usedBy") }}</span>
              <span>{{ $t("files.revision") }}</span>
              <span>{{ $t("common.status") }}</span>
              <span>{{ $t("files.addedAt") }}</span>
            </div>
            <div
              v-for="artifact in filteredArtifacts"
              :key="artifact.ref"
              class="file-collection-item"
              :class="{
                'file-collection-item--selectable': !supportReadOnly,
              }"
              role="listitem"
              :data-artifact-ref="artifact.ref"
            >
              <label
                v-if="!supportReadOnly"
                class="file-collection-item__select"
                :aria-label="`${custom.selected}: ${artifact.fileName}`"
              >
                <input
                  type="checkbox"
                  :name="`${fieldId}-artifact`"
                  :value="artifact.ref"
                  :checked="selectedRefs.includes(artifact.ref)"
                  :disabled="
                    contentBusy ||
                    !artifactLifecycleAnnounced(
                      artifact,
                      trashMode ? 'RESTORE' : 'DELETE',
                    )
                  "
                  @change="
                    toggleSelection(
                      artifact.ref,
                      ($event.target as HTMLInputElement).checked,
                    )
                  "
                />
              </label>
              <button
                class="file-list-row"
                :class="{
                  'file-list-row--selected': selectedRef === artifact.ref,
                }"
                type="button"
                @click="selectRow(artifact.ref)"
                @dblclick="openPreview(artifact)"
              >
                <span class="file-list-row__identity">
                  <FileTypeIcon :artifact="artifact" />
                  <span>
                    <strong :title="artifact.fileName">{{
                      artifact.fileName
                    }}</strong>
                    <small>
                      {{ formatBytes(artifact.sizeBytes) }} ·
                      {{ sourceLabel(artifact.source) }}
                    </small>
                  </span>
                </span>
                <span class="file-list-row__binding">
                  {{
                    artifact.agentBindings.length
                      ? $t("files.bindingCount", {
                          count: artifact.agentBindings.length,
                        })
                      : $t("files.notBound")
                  }}
                </span>
                <span class="mono">v{{ artifact.revision }}</span>
                <StatusBadge :state="artifact.scanState" />
                <span
                  class="file-list-row__date"
                  :title="formatDate(artifact.createdAt)"
                  >{{ formatDate(artifact.createdAt) }}</span
                >
              </button>
              <div class="file-collection-item__actions">
                <StatusBadge
                  class="file-collection-item__mobile-status"
                  :state="artifact.scanState"
                />
                <button
                  class="icon-button"
                  type="button"
                  :title="$t('files.openPreview')"
                  :aria-label="`${$t('files.openPreview')}: ${artifact.fileName}`"
                  @click="openPreview(artifact)"
                >
                  <Eye :size="16" aria-hidden="true" />
                </button>
                <button
                  class="icon-button"
                  type="button"
                  :disabled="
                    contentBusy || !artifact.nextActions.includes('DOWNLOAD')
                  "
                  :title="
                    artifact.nextActions.includes('DOWNLOAD')
                      ? $t('common.download')
                      : custom.actionUnavailable
                  "
                  :aria-label="`${$t('common.download')}: ${artifact.fileName}`"
                  @click="download(artifact)"
                >
                  <Download :size="16" aria-hidden="true" />
                </button>
                <button
                  v-if="!supportReadOnly"
                  class="icon-button"
                  :class="{
                    'file-collection-item__lifecycle--danger': !trashMode,
                  }"
                  type="button"
                  :disabled="
                    contentBusy ||
                    Boolean(
                      lifecycleBlockLabel(
                        artifact,
                        trashMode ? 'RESTORE' : 'DELETE',
                      ),
                    )
                  "
                  :title="
                    lifecycleBlockLabel(
                      artifact,
                      trashMode ? 'RESTORE' : 'DELETE',
                    ) || (trashMode ? custom.restore : custom.delete)
                  "
                  :aria-label="`${
                    trashMode ? custom.restore : custom.delete
                  }: ${artifact.fileName}`"
                  @click="
                    openLifecycleDialog(
                      artifact,
                      trashMode ? 'RESTORE' : 'DELETE',
                    )
                  "
                >
                  <RotateCcw v-if="trashMode" :size="16" aria-hidden="true" />
                  <Trash2 v-else :size="16" aria-hidden="true" />
                </button>
                <button
                  v-if="!supportReadOnly && trashMode"
                  class="icon-button file-collection-item__lifecycle--danger"
                  type="button"
                  :disabled="
                    contentBusy ||
                    Boolean(lifecycleBlockLabel(artifact, 'PURGE'))
                  "
                  :title="
                    lifecycleBlockLabel(artifact, 'PURGE') || custom.purge
                  "
                  :aria-label="`${custom.purge}: ${artifact.fileName}`"
                  @click="openLifecycleDialog(artifact, 'PURGE')"
                >
                  <Trash2 :size="16" aria-hidden="true" />
                </button>
              </div>
            </div>
          </div>

          <div
            v-if="hasMore"
            ref="sentinel"
            class="files-workspace__sentinel"
            role="status"
          >
            <span v-if="loadingMore">{{ custom.loadingMore }}</span>
          </div>
        </div>

        <aside
          v-if="selectedArtifact"
          ref="fileDetails"
          :tabindex="embedded ? 0 : -1"
          class="file-details"
          :aria-label="$t('files.details')"
        >
          <header>
            <FileTypeIcon :artifact="selectedArtifact" large />
            <div>
              <h2>{{ selectedArtifact.fileName }}</h2>
              <StatusBadge :state="selectedArtifact.scanState" />
            </div>
            <button
              type="button"
              class="icon-button"
              :aria-label="$t('common.close')"
              @click="selectedRef = ''"
            >
              <X :size="16" />
            </button>
          </header>
          <dl>
            <div>
              <dt>{{ $t("files.size") }}</dt>
              <dd>{{ formatBytes(selectedArtifact.sizeBytes) }}</dd>
            </div>
            <div>
              <dt>{{ $t("files.revision") }}</dt>
              <dd class="mono">v{{ selectedArtifact.revision }}</dd>
            </div>
            <div>
              <dt>{{ $t("files.artifactSource") }}</dt>
              <dd>{{ sourceLabel(selectedArtifact.source) }}</dd>
            </div>
            <div>
              <dt>{{ $t("files.addedAt") }}</dt>
              <dd>{{ formatDate(selectedArtifact.createdAt) }}</dd>
            </div>
            <div v-if="selectedArtifact.deletedAt">
              <dt>{{ custom.trash }}</dt>
              <dd>{{ formatDate(selectedArtifact.deletedAt) }}</dd>
            </div>
            <div v-if="selectedArtifact.purgeAfter">
              <dt>{{ custom.purgeAt }}</dt>
              <dd>{{ formatDate(selectedArtifact.purgeAfter) }}</dd>
            </div>
          </dl>
          <section class="file-details__preview">
            <h3>{{ $t("files.preview") }}</h3>
            <p>
              {{
                supportsInlinePreview(selectedArtifact)
                  ? $t("files.previewReady")
                  : $t("files.previewUnavailable")
              }}
            </p>
            <button
              class="button button--primary"
              type="button"
              :disabled="contentBusy"
              @click="openPreview(selectedArtifact)"
            >
              <Eye :size="16" aria-hidden="true" />
              {{ $t("files.openPreview") }}
            </button>
          </section>
          <KubernetesCaptureOrigin :origin="selectedArtifact.captureOrigin" />
          <ArtifactRevisionHistory :artifact="selectedArtifact" />
          <section class="file-details__bindings">
            <ArtifactBindingTargets
              :artifact="selectedArtifact"
              :busy="!!bindingBusy"
              @change="
                (target, version) =>
                  changeBinding(selectedArtifact!, target, version)
              "
              @refresh="applyRealtimeSnapshot()"
            />
          </section>
          <section class="file-details__impact">
            <h3>{{ custom.activeRunsTitle }}</h3>
            <p>{{ custom.impactPreflight }}</p>
          </section>
          <button
            class="button file-details__download"
            type="button"
            :disabled="
              contentBusy || !selectedArtifact.nextActions.includes('DOWNLOAD')
            "
            :title="
              selectedArtifact.nextActions.includes('DOWNLOAD')
                ? $t('common.download')
                : custom.actionUnavailable
            "
            @click="download(selectedArtifact)"
          >
            <Download :size="16" aria-hidden="true" />
            {{ $t("common.download") }}
          </button>
          <button
            v-if="!supportReadOnly"
            class="button file-details__lifecycle"
            :class="trashMode ? '' : 'button--danger'"
            type="button"
            :disabled="
              contentBusy ||
              Boolean(
                lifecycleBlockLabel(
                  selectedArtifact,
                  trashMode ? 'RESTORE' : 'DELETE',
                ),
              )
            "
            :title="
              lifecycleBlockLabel(
                selectedArtifact,
                trashMode ? 'RESTORE' : 'DELETE',
              ) || (trashMode ? custom.restore : custom.delete)
            "
            @click="
              openLifecycleDialog(
                selectedArtifact,
                trashMode ? 'RESTORE' : 'DELETE',
              )
            "
          >
            <RotateCcw v-if="trashMode" :size="16" aria-hidden="true" />
            <Trash2 v-else :size="16" aria-hidden="true" />
            {{ trashMode ? custom.restore : custom.delete }}
          </button>
          <button
            v-if="!supportReadOnly && trashMode"
            class="button button--danger file-details__lifecycle"
            type="button"
            :disabled="
              contentBusy ||
              Boolean(lifecycleBlockLabel(selectedArtifact, 'PURGE'))
            "
            :title="
              lifecycleBlockLabel(selectedArtifact, 'PURGE') || custom.purge
            "
            @click="openLifecycleDialog(selectedArtifact, 'PURGE')"
          >
            <Trash2 :size="16" aria-hidden="true" />
            {{ custom.purge }}
          </button>
        </aside>
      </div>
    </AsyncState>

    <FilePreviewDialog
      v-if="previewOpen && previewArtifact"
      :artifact="previewArtifact"
      :image-url="previewImage"
      :document-body="previewDocument"
      :labels="custom.preview"
      :delete-label="trashMode ? custom.restore : custom.delete"
      :no-lifecycle="supportReadOnly"
      :lifecycle-action="trashMode ? 'RESTORE' : 'DELETE'"
      :lifecycle-available="
        !lifecycleBlockLabel(previewArtifact, trashMode ? 'RESTORE' : 'DELETE')
      "
      :action-unavailable-label="custom.actionUnavailable"
      :loading="contentBusy"
      :preview-text="previewText"
      :unavailable="previewUnavailable"
      :format-bytes="formatBytes"
      :format-date="formatDate"
      :source-label="sourceLabel"
      @close="closePreview"
      @download="download(previewArtifact)"
      @request-delete="
        openLifecycleDialog(previewArtifact, trashMode ? 'RESTORE' : 'DELETE');
        closePreview();
      "
    />

    <FileLifecycleDialog
      v-if="lifecycleDialog"
      :action="lifecycleDialog.action"
      :artifact="lifecycleDialog.artifact"
      :busy="contentBusy"
      :labels="{
        cancel: custom.cancel,
        confirm: custom.lifecycle.confirm,
        description: custom.lifecycle.description,
        impact: custom.impact,
        impactBlocked: custom.impactBlocked,
        impactUnavailable: custom.impactUnavailable,
        reason: custom.lifecycle.reason,
        title: custom.lifecycle.title,
      }"
      :state="lifecycleDialog.state"
      @close="lifecycleDialog = undefined"
      @confirm="confirmLifecycleOperation"
    />

    <TrashBulkDialog
      v-if="bulkDialog"
      :action="bulkDialog.action"
      :busy="contentBusy"
      :count="bulkDialog.artifacts.length"
      :labels="{
        cancel: custom.cancel,
        confirm: custom.bulk.confirm,
        confirmationHint: custom.confirmationHint,
        confirmationPhrase: custom.confirmationPhrase,
        description: custom.bulk.description,
        executionHint: custom.sequentialHint,
        title: custom.bulk.title,
      }"
      @close="bulkDialog = undefined"
      @confirm="confirmBulkOperation"
    />
  </section>
</template>

<style scoped>
.directory-row {
  display: flex;
  width: 100%;
  padding: 12px 16px;
  align-items: center;
  gap: 12px;
  background: var(--surface);
  border: 0;
  border-bottom: 1px solid var(--border);
  text-align: left;
  color: inherit;
  overflow-wrap: anywhere;
  cursor: pointer;
}
.directory-row svg {
  color: var(--accent);
  flex: none;
}
.directory-row:hover {
  background: var(--panel);
}
.directory-form,
.directory-form label {
  display: grid;
  gap: 12px;
}
.directory-form footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  flex-wrap: wrap;
}
.file-details header .icon-button {
  margin-left: auto;
  flex: none;
}
.files-workspace {
  position: relative;
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  min-width: 0;
  overflow: hidden;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
}
.files-workspace--drag-active {
  outline: 2px solid var(--accent);
  outline-offset: -2px;
}
.files-workspace__drop-overlay {
  position: absolute;
  z-index: 20;
  inset: 8px;
  display: grid;
  place-items: center;
  align-content: center;
  gap: 10px;
  border: 2px dashed var(--accent);
  border-radius: 8px;
  background: color-mix(in srgb, var(--surface) 90%, transparent);
  color: var(--accent-strong);
  pointer-events: none;
}
.files-workspace__toolbar {
  display: flex;
  flex-wrap: wrap;
  flex-shrink: 0;
  min-width: 0;
  min-height: 58px;
  align-items: center;
  gap: 8px;
  padding: 10px 14px;
  border-bottom: 1px solid var(--border);
}
.files-workspace__toolbar select {
  width: 148px;
  min-height: var(--control-height);
  max-width: 168px;
}
.files-workspace__toolbar > label:not(.files-workspace__search) {
  flex: 0 0 auto;
}
</style>

<style scoped src="../../shared/ui/catalog-search.css"></style>

<style scoped>
.files-workspace__count {
  margin-left: auto;
  color: var(--muted);
  font-size: 0.78rem;
  white-space: nowrap;
}
.files-workspace > .problem-notice,
.files-workspace > .field-error {
  margin: 10px 14px 0;
}
.files-workspace > .problem-notice {
  width: auto;
}
.files-workspace__layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
}
.files-workspace__layout--details {
  grid-template-columns: minmax(0, 1fr) minmax(240px, 280px);
}
.upload-queue,
.trash-toolbar {
  border-bottom: 1px solid var(--border);
  background: var(--panel);
}
.upload-queue {
  padding: 10px 14px;
}
.upload-queue header,
.trash-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
}
.upload-queue header > div {
  display: flex;
  align-items: baseline;
  gap: 8px;
}
.upload-queue ul {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
  gap: 8px;
  padding: 0;
  margin: 10px 0 0;
  list-style: none;
}
.upload-queue li {
  display: grid;
  min-width: 0;
  grid-template-columns: auto minmax(0, 1fr) auto;
  align-items: center;
  gap: 9px;
  padding: 8px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--surface);
}
.upload-queue li > span:nth-child(2),
.upload-queue li strong,
.upload-queue li small {
  min-width: 0;
  display: block;
}
.upload-queue li strong,
.upload-queue li small {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.upload-queue li small {
  margin-top: 2px;
  color: var(--muted);
  font-size: 0.74rem;
}
.upload-queue progress {
  display: block;
  width: 100%;
  height: 4px;
  margin-top: 5px;
  accent-color: var(--accent);
}
.trash-toolbar {
  padding: 10px 14px;
}
.trash-toolbar p {
  margin: 3px 0 0;
  color: var(--muted);
  font-size: 0.8rem;
}
.trash-toolbar__actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
  flex-wrap: wrap;
}
.trash-toolbar__select-all {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  color: var(--muted);
  font-size: 0.8rem;
}
.bulk-operation-receipts {
  padding: 10px 14px;
  border-bottom: 1px solid var(--border);
  background: var(--surface);
}
.bulk-operation-receipts header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.bulk-operation-receipts ul {
  display: grid;
  gap: 6px;
  padding: 0;
  margin: 8px 0 0;
  list-style: none;
}
.bulk-operation-receipts li {
  display: grid;
  min-width: 0;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 3px 12px;
  align-items: center;
  padding: 7px 9px;
  border: 1px solid var(--border);
  border-radius: 6px;
}
.bulk-operation-receipts li strong,
.bulk-operation-receipts li small {
  min-width: 0;
  overflow-wrap: anywhere;
}
.bulk-operation-receipts li small {
  grid-column: 1 / -1;
  color: var(--danger, #b42318);
}
.bulk-operation-receipts__success {
  color: var(--success, #067647);
}
.bulk-operation-receipts__failure {
  color: var(--danger, #b42318);
}
.files-workspace__scroll {
  container: file-list / inline-size;
  min-width: 0;
  min-height: 0;
  overflow: auto;
  background: var(--canvas);
}
.files-workspace__filtered-empty {
  margin: 16px;
}
.file-collection-item {
  position: relative;
  min-width: 0;
}
.file-collection-item > .file-list-row {
  width: 100%;
}
.file-collection-item__actions {
  position: absolute;
  z-index: 1;
  top: 9px;
  right: 9px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.file-collection-item__mobile-status {
  display: none;
}
.file-collection-item__actions .icon-button {
  border: 1px solid var(--border);
  background: var(--surface);
}
.file-collection-item__select {
  position: absolute;
  z-index: 2;
  top: 12px;
  left: 12px;
  display: grid;
  width: 24px;
  height: 24px;
  place-items: center;
  border-radius: 5px;
  background: var(--surface);
  box-shadow: 0 0 0 1px var(--border);
}
.file-collection-item__select input {
  margin: 0;
}
.file-collection-item--selectable .file-list-row {
  padding-left: 48px;
}
.file-collection-item__lifecycle--danger {
  color: var(--danger, #b42318);
}
.files-list {
  min-width: 0;
  background: var(--surface);
}
.files-list__head,
.file-list-row {
  display: grid;
  grid-template-columns:
    minmax(0, 1.5fr) minmax(0, 1fr)
    48px 100px 110px;
  gap: 12px;
  align-items: center;
}
.files-list__head {
  position: sticky;
  z-index: 2;
  top: 0;
  min-height: 38px;
  padding: 0 152px 0 48px;
  border-bottom: 1px solid var(--border);
  background: var(--panel);
  color: var(--subtle);
  font-size: 0.72rem;
  font-weight: 600;
}
.file-list-row {
  width: 100%;
  min-height: 64px;
  padding: 8px 152px 8px 14px;
  border: 0;
  border-bottom: 1px solid var(--hairline);
  background: var(--surface);
  color: inherit;
  text-align: left;
  cursor: pointer;
}
.file-list-row:hover,
.file-list-row--selected {
  background: var(--accent-soft);
}
.files-list .file-collection-item__actions {
  top: 50%;
  flex-direction: row;
  transform: translateY(-50%);
}
.file-list-row__identity {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: 10px;
}
.file-list-row__identity > span:last-child,
.file-list-row__identity strong,
.file-list-row__identity small,
.file-list-row__binding {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.file-list-row__date {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.file-list-row__identity > span:last-child,
.file-list-row__identity strong,
.file-list-row__identity small {
  display: block;
}
.file-list-row__identity small,
.file-list-row__binding,
.file-list-row__date {
  color: var(--muted);
  font-size: 0.78rem;
}
.files-workspace__sentinel {
  display: grid;
  min-height: 52px;
  place-items: center;
  color: var(--muted);
  font-size: 0.8rem;
}
.file-details {
  min-width: 0;
  min-height: 0;
  overflow: auto;
  padding: 16px;
  border-left: 1px solid var(--border);
  background: var(--surface);
}
.file-details header {
  display: flex;
  align-items: flex-start;
  gap: 12px;
}
.file-details header h2 {
  margin: 0 0 8px;
  overflow-wrap: anywhere;
  font-size: 1rem;
}
.file-details dl {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
  margin: 16px 0;
}
.file-details dl div {
  min-width: 0;
  padding: 9px;
  background: var(--panel);
}
.file-details dt {
  color: var(--subtle);
  font-size: 0.72rem;
}
.file-details dd {
  margin: 3px 0 0;
  overflow-wrap: anywhere;
}
.file-details__preview,
.file-details__bindings,
.file-details__impact {
  padding: 14px 0;
  border-top: 1px solid var(--border);
}
.file-details h3 {
  margin: 0 0 6px;
  font-size: 0.86rem;
}
.file-details__preview p,
.file-details__bindings > p,
.file-details__impact p {
  color: var(--muted);
  font-size: 0.8rem;
  line-height: 1.45;
}
.file-details__bindings label {
  display: grid;
  grid-template-columns: 20px minmax(0, 1fr);
  gap: 8px;
  align-items: start;
  padding: 8px 0;
  border-top: 1px solid var(--hairline);
}
.file-details__bindings input {
  width: 18px;
  height: 18px;
  margin-top: 2px;
}
.file-details__bindings strong,
.file-details__bindings small {
  display: block;
}
.file-details__bindings small {
  margin-top: 2px;
  color: var(--muted);
}
.file-details__download {
  width: 100%;
  justify-content: center;
}
.file-details__lifecycle {
  width: 100%;
  justify-content: center;
  margin-top: 8px;
}
@media (max-width: 1500px) {
  .files-workspace__toolbar {
    flex-wrap: wrap;
  }
  .files-workspace__search {
    flex-basis: 100%;
  }
}
@media (max-width: 980px) {
  .files-workspace__layout--details {
    grid-template-columns: minmax(0, 1fr) minmax(220px, 250px);
  }
  .files-workspace__toolbar .desktop-only {
    display: none;
  }
}
@media (max-width: 760px) {
  .files-workspace {
    min-height: 0;
    overflow: visible;
    border-right: 0;
    border-left: 0;
    border-radius: 0;
  }
  .files-workspace__toolbar {
    flex-wrap: wrap;
    padding: 10px 0;
  }
  .files-workspace__search {
    width: 100%;
    flex-basis: 100%;
  }
  .files-workspace__toolbar select {
    width: auto;
    max-width: calc(50vw - 20px);
  }
  .files-workspace__count {
    flex: 1 1 auto;
    white-space: normal;
  }
  .files-workspace__toolbar .button {
    min-height: 44px;
    margin-left: auto;
  }
  .trash-toolbar {
    align-items: stretch;
    flex-direction: column;
  }
  .files-workspace__layout {
    display: block;
    min-height: 0;
  }
  .files-workspace__scroll {
    max-height: none;
    overflow: visible;
  }
  .files-workspace__layout--embedded {
    display: flex;
    flex-direction: column;
  }
  .files-workspace__layout--embedded .file-details {
    order: -1;
    border-bottom: 1px solid var(--border);
  }
  .file-details {
    max-height: none;
    padding: 16px 0;
    border-top: 1px solid var(--border);
    border-left: 0;
  }
}
/* Ширина списка меняется и без изменения окна при открытии сведений. */
@container file-list (width < 720px) {
  .files-list__head,
  .file-list-row {
    grid-template-columns: minmax(0, 1fr) 48px 100px 110px;
  }
  .files-list__binding,
  .file-list-row__binding {
    display: none;
  }
}
@container file-list (width < 640px) {
  .files-list__head {
    display: none;
  }
  .file-list-row {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    min-height: 64px;
    padding: 10px 8px 6px 48px;
    border-bottom: 0;
  }
  .files-list .file-collection-item {
    border-bottom: 1px solid var(--hairline);
  }
  .files-list .file-collection-item__mobile-status {
    display: inline-flex;
    margin-right: auto;
  }
  .file-list-row__date,
  .file-list-row > .mono {
    display: none;
  }
  .file-list-row .status-badge {
    display: none;
  }
  .files-list .file-collection-item__actions {
    position: static;
    justify-content: flex-end;
    flex-wrap: wrap;
    align-items: center;
    padding: 0 8px 8px;
    transform: none;
  }
  .file-list-row__identity strong {
    display: -webkit-box;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    white-space: normal;
    overflow-wrap: anywhere;
  }
}
</style>
