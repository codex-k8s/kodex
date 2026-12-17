import { computed, ref } from "vue";
import type {
  Artifact,
  AttachmentSetPurpose,
} from "@/shared/api/generated/openapi/types.gen";

export const attachmentAggregateLimitBytes = 512 * 1024 * 1024;
export const attachmentUploadConcurrency = 2;

export const chatFileExtensions = [
  ".pdf",
  ".png",
  ".jpg",
  ".jpeg",
  ".doc",
  ".docx",
  ".xls",
  ".xlsx",
  ".ppt",
  ".pptx",
  ".ods",
  ".odt",
  ".txt",
  ".md",
  ".markdown",
];
export function chatFileSupported(item: { name: string; size: number }) {
  return (
    Number.isSafeInteger(item.size) &&
    item.size > 0 &&
    chatFileExtensions.some((ext) => item.name.toLowerCase().endsWith(ext))
  );
}

export function attachmentLimits(
  purpose: AttachmentSetPurpose,
  workMessage: boolean,
) {
  if (purpose === "OWNER_GATE_MESSAGE")
    return { bytes: attachmentAggregateLimitBytes, count: Infinity };
  return workMessage
    ? { bytes: 64 * 1024, count: 8 }
    : { bytes: 8 * 1024 * 1024, count: Infinity };
}

export type AttachmentUploadState =
  | "QUEUED"
  | "UPLOADING"
  | "SCANNING"
  | "UPLOADED"
  | "QUARANTINED"
  | "FAILED";

export type AttachmentUploadFailure =
  | "RETRYABLE"
  | "TERMINAL_FAILED"
  | "QUARANTINED";

export interface AttachmentUploadQueueItem {
  key: string;
  idempotencyKey: string;
  file: File;
  relativePath?: string;
  name: string;
  mediaType: string;
  size: number;
  state: AttachmentUploadState;
  failure?: AttachmentUploadFailure;
  artifactRef?: string;
  scanState?: string;
  error?: string;
  progress?: AttachmentUploadProgress;
}

export interface AttachmentUploadProgress {
  loadedBytes: number;
  totalBytes: number;
}

export interface AttachmentUploadRequest {
  idempotencyKey: string;
  signal: AbortSignal;
  onProgress: (progress: AttachmentUploadProgress) => void;
  onScanning: () => void;
}

export interface AttachmentComposerState {
  count: number;
  uploadedCount: number;
  totalBytes: number;
  busy: boolean;
  hasErrors: boolean;
  overLimit: boolean;
  ready: boolean;
  attachmentSetRef?: string;
  fileNames?: string[];
  fileRefs?: string[];
  folderMap?: string;
}

export interface AttachmentSelectionState extends AttachmentComposerState {
  references: string[];
}

export interface ExistingAttachmentSelection {
  artifact?: Artifact;
  scanState?: string;
  ref: string;
  name: string;
  mediaType: string;
  size: number;
}

export interface AttachmentComposerHandle {
  clear: () => void;
  finalize: (folderMap?: string) => Promise<string | undefined>;
}

export interface AttachmentUploadQueueOptions {
  upload: (
    file: File,
    request: AttachmentUploadRequest,
  ) => Promise<{ ref: string; scanState?: string }>;
  disabled: () => boolean;
  classifyFailure?: (error: unknown) => AttachmentUploadFailure;
  formatError: (error: unknown) => string;
  reservedBytes?: () => number;
  concurrency?: number;
}

function attachmentKey(file: File): string {
  return [file.name, file.size, file.type, file.lastModified].join(":");
}

export function stageAttachments(
  current: readonly AttachmentUploadQueueItem[],
  files: Iterable<File>,
  folder = false,
): AttachmentUploadQueueItem[] {
  const staged = new Map(current.map((item) => [item.key, item]));
  for (const file of files) {
    // У одноимённых файлов в разных каталогах могут совпадать все метаданные.
    // Совпадающие пути оставляем видимыми для явного исправления пользователем.
    const key = folder ? crypto.randomUUID() : attachmentKey(file);
    if (staged.has(key)) continue;
    staged.set(key, {
      key,
      idempotencyKey: crypto.randomUUID(),
      file,
      ...(folder ? { relativePath: file.webkitRelativePath || "" } : {}),
      name: file.name,
      mediaType: file.type || "application/octet-stream",
      size: file.size,
      state: "QUEUED",
    });
  }
  return [...staged.values()];
}

export function attachmentQueueState(
  items: readonly AttachmentUploadQueueItem[],
  reservedBytes = 0,
): AttachmentSelectionState {
  const totalBytes =
    reservedBytes + items.reduce((total, item) => total + item.size, 0);
  const refs = items.flatMap((item) =>
    item.state === "UPLOADED" && item.artifactRef ? [item.artifactRef] : [],
  );
  const busy = items.some((item) =>
    ["QUEUED", "UPLOADING", "SCANNING"].includes(item.state),
  );
  const hasErrors = items.some((item) =>
    ["FAILED", "QUARANTINED"].includes(item.state),
  );
  const overLimit = totalBytes > attachmentAggregateLimitBytes;
  return {
    references: refs,
    count: items.length,
    uploadedCount: refs.length,
    totalBytes,
    busy,
    hasErrors,
    overLimit,
    ready: !busy && !hasErrors && !overLimit,
  };
}

export function attachmentComposerState(
  uploadState: AttachmentSelectionState,
  existing: readonly ExistingAttachmentSelection[],
  limits = { bytes: attachmentAggregateLimitBytes, count: Infinity },
): AttachmentSelectionState {
  const selected = new Map(existing.map((item) => [item.ref, item]));
  const references = [
    ...selected.keys(),
    ...uploadState.references.filter((reference) => !selected.has(reference)),
  ];
  const totalBytes =
    uploadState.totalBytes +
    [...selected.values()].reduce((total, item) => total + item.size, 0);
  const count = uploadState.count + selected.size;
  const overLimit = totalBytes > limits.bytes || count > limits.count;
  return {
    references,
    count,
    uploadedCount: uploadState.uploadedCount + selected.size,
    totalBytes,
    busy: uploadState.busy,
    hasErrors: uploadState.hasErrors,
    overLimit,
    ready: !uploadState.busy && !uploadState.hasErrors && !overLimit,
  };
}

export function formatAttachmentSize(value: number, locale: string): string {
  const units: Array<[Intl.NumberFormatOptions["unit"], number]> = [
    ["gigabyte", 1024 ** 3],
    ["megabyte", 1024 ** 2],
    ["kilobyte", 1024],
  ];
  const [unit, divisor] = units.find(([, threshold]) => value >= threshold) ?? [
    "byte",
    1,
  ];
  return new Intl.NumberFormat(locale, {
    maximumFractionDigits: divisor === 1 ? 0 : 1,
    style: "unit",
    unit,
    unitDisplay: "short",
  }).format(value / divisor);
}

export function createAttachmentUploadQueue(
  options: AttachmentUploadQueueOptions,
) {
  const items = ref<AttachmentUploadQueueItem[]>([]);
  const activeUploads = ref(0);
  const controllers = new Map<string, AbortController>();
  const state = computed(() =>
    attachmentQueueState(items.value, options.reservedBytes?.() ?? 0),
  );
  const concurrency = options.concurrency ?? attachmentUploadConcurrency;

  function enqueue(files: Iterable<File>, folder = false): void {
    items.value = stageAttachments(items.value, files, folder);
    process();
  }

  function remove(key: string): void {
    controllers.get(key)?.abort();
    items.value = items.value.filter((item) => item.key !== key);
    process();
  }

  function retry(key: string): void {
    const item = items.value.find((candidate) => candidate.key === key);
    if (!item || item.state !== "FAILED") return;
    if (item.failure === "TERMINAL_FAILED") {
      item.idempotencyKey = crypto.randomUUID();
    }
    item.state = "QUEUED";
    item.failure = undefined;
    item.error = undefined;
    item.progress = undefined;
    process();
  }

  function clear(): void {
    for (const controller of controllers.values()) controller.abort();
    items.value = [];
  }

  async function uploadItem(key: string): Promise<void> {
    const item = items.value.find((candidate) => candidate.key === key);
    if (!item || item.state !== "QUEUED") return;
    const controller = new AbortController();
    controllers.set(key, controller);
    item.state = "UPLOADING";
    item.progress = undefined;
    activeUploads.value += 1;
    try {
      const artifact = await options.upload(item.file, {
        idempotencyKey: item.idempotencyKey,
        signal: controller.signal,
        onProgress: (progress) => {
          const current = items.value.find(
            (candidate) => candidate.key === key,
          );
          if (
            current !== item ||
            current.state !== "UPLOADING" ||
            !Number.isSafeInteger(progress.loadedBytes) ||
            !Number.isSafeInteger(progress.totalBytes) ||
            progress.loadedBytes < 0 ||
            progress.totalBytes !== current.size ||
            progress.loadedBytes > progress.totalBytes
          )
            return;
          current.progress = {
            loadedBytes: progress.loadedBytes,
            totalBytes: progress.totalBytes,
          };
        },
        onScanning: () => {
          const current = items.value.find(
            (candidate) => candidate.key === key,
          );
          if (current === item && current.state === "UPLOADING") {
            current.state = "SCANNING";
            current.progress = undefined;
          }
        },
      });
      const current = items.value.find((candidate) => candidate.key === key);
      if (current !== item) return;
      current.state = "UPLOADED";
      current.failure = undefined;
      current.artifactRef = artifact.ref;
      current.scanState = artifact.scanState;
      current.error = undefined;
      current.progress = undefined;
    } catch (error) {
      const current = items.value.find((candidate) => candidate.key === key);
      if (current !== item) return;
      current.failure = options.classifyFailure?.(error) ?? "RETRYABLE";
      current.state =
        current.failure === "QUARANTINED" ? "QUARANTINED" : "FAILED";
      current.error = options.formatError(error);
      current.progress = undefined;
    } finally {
      if (controllers.get(key) === controller) controllers.delete(key);
      activeUploads.value = Math.max(0, activeUploads.value - 1);
      process();
    }
  }

  function process(): void {
    if (options.disabled() || state.value.overLimit) return;
    while (activeUploads.value < concurrency) {
      const next = items.value.find((item) => item.state === "QUEUED");
      if (!next) return;
      void uploadItem(next.key);
    }
  }

  return { clear, enqueue, items, process, remove, retry, state };
}
