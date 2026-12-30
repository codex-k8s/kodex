<script setup lang="ts">
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import {
  File,
  FolderPlus,
  FolderOpen,
  Link2,
  Paperclip,
  RotateCcw,
  Upload,
  X,
} from "@lucide/vue";
import {
  computed,
  nextTick,
  onBeforeUnmount,
  ref,
  shallowRef,
  watch,
} from "vue";
import { useI18n } from "vue-i18n";
import { useProblemMessage } from "@/shared/ui/problem-message";

import {
  createAttachmentArtifactLoader,
  restoreAttachmentArtifact,
  type AttachmentArtifactPickerItem,
} from "@/shared/api/attachment-artifacts";
import { assertDocumentUploadAccess } from "@/shared/api/attachment-document";
import { createAttachmentSetDraftStore } from "@/shared/api/attachment-set-store";
import {
  attachmentTerminalScanState,
  isAttachmentScopeAvailable,
  uploadCleanAttachmentArtifact,
} from "@/shared/api/attachment-sets";
import type {
  Artifact,
  AttachmentSetPurpose,
} from "@/shared/api/generated/openapi/types.gen";
import { asProblem } from "@/shared/api/problem";
import { artifactProblemKey } from "@/shared/api/artifact-upload";
import { useTabValue } from "@/shared/lib/tab-state";
import AsyncEntityPicker, {
  type AsyncEntityPickerLabels,
} from "@/shared/ui/AsyncEntityPicker.vue";
import {
  attachmentLimits,
  chatFileExtensions,
  chatFileSupported,
  attachmentComposerState,
  createAttachmentUploadQueue,
  formatAttachmentSize,
  type AttachmentComposerHandle,
  type AttachmentComposerState,
  type AttachmentUploadQueueItem,
  type ExistingAttachmentSelection,
} from "@/shared/ui/attachment-composer";
import type { AsyncEntityLoader } from "@/shared/ui/async-entity-picker";
import {
  folderAttachmentMap,
  folderFileDigest,
  folderLabels,
  folderMatchesSet,
  messageWithFolder,
} from "@/shared/ui/attachment-folder";

const props = withDefaults(
  defineProps<{
    purpose: AttachmentSetPurpose;
    disabled?: boolean;
    additionsDisabled?: boolean;
    compact?: boolean;
    workMessage?: boolean;
    reservedBytes?: number;
    projectRef?: string;
    loadExisting?: AsyncEntityLoader<AttachmentArtifactPickerItem>;
    externalSelections?: readonly ExistingAttachmentSelection[];
    draftOwner?: string;
    draftContext?: string;
    draftTurn?: string;
    folderTask?: string;
  }>(),
  {
    disabled: false,
    compact: false,
    reservedBytes: 0,
    externalSelections: () => [],
  },
);
const emit = defineEmits<{
  change: [state: AttachmentComposerState];
  detachExternal: [reference: string];
}>();

const { locale, t } = useI18n();
const problemMessage = useProblemMessage();
const input = ref<HTMLInputElement>();
const folderInput = ref<HTMLInputElement>();
const folderSupported =
  typeof HTMLInputElement !== "undefined" &&
  "webkitdirectory" in HTMLInputElement.prototype;
const folderAllowed = computed(
  () =>
    props.folderTask !== undefined &&
    props.purpose === "RUN_INPUT" &&
    !props.workMessage &&
    !!props.projectRef,
);
const folderText = computed(
  () => folderLabels[locale.value === "en" ? "en" : "ru"],
);
const folderApproved = ref(false);
const folderMissing = ref(false);
const folderError = ref("");
const folderPins = new WeakMap<File, Artifact>();
const addFilesButton = ref<HTMLButtonElement>();
const existingFilesButton = ref<HTMLButtonElement>();
const queueRoot = ref<HTMLElement>();
const dragDepth = ref(0);
const existingPickerOpen = ref(false);
const existingRefs = ref<string[]>([]);
const storeRevision = ref(0);
const knownExisting = shallowRef(
  new Map<string, AttachmentArtifactPickerItem>(),
);
const scopeAvailable = computed(() =>
  isAttachmentScopeAvailable(props.projectRef, props.purpose),
);
const effectivelyDisabled = computed(
  () => props.disabled || !scopeAvailable.value,
);
const cannotAdd = computed(
  () => effectivelyDisabled.value || props.additionsDisabled,
);
const attachmentSetStore = createAttachmentSetDraftStore({
  projectRef: () => props.projectRef,
  purpose: () => props.purpose,
  changed: () => {
    storeRevision.value += 1;
  },
});
const chat = computed(() => props.purpose !== "OWNER_GATE_MESSAGE");
const limits = computed(() =>
  attachmentLimits(props.purpose, props.workMessage),
);
const hint = computed(() =>
  chat.value
    ? t(props.workMessage ? "attachments.activeHint" : "attachments.chatHint", {
        formats: t("attachments.formats"),
      })
    : undefined,
);
class UploadAccessError extends Error {}
function queueDisabled(): boolean {
  return (
    cannotAdd.value ||
    restoring.value ||
    blocked.value ||
    (hasFolder.value && (!folderApproved.value || !!folderProblem.value))
  );
}
const queue = createAttachmentUploadQueue({
  upload: async (file, request) => {
    const projectRef = props.projectRef;
    const purpose = props.purpose;
    if (chat.value) {
      try {
        await assertDocumentUploadAccess(projectRef, request.signal);
      } catch {
        throw new UploadAccessError(
          "Unable to confirm artifact upload permission",
        );
      }
      if (
        queueDisabled() ||
        props.projectRef !== projectRef ||
        props.purpose !== purpose
      )
        throw new Error("Attachment scope unavailable");
    }
    const folder = hasFolder.value;
    const digest = folder ? await folderFileDigest(file) : undefined;
    if (request.signal.aborted || (folder && queueDisabled()))
      throw new Error("Attachment scope unavailable");
    const artifact = await uploadCleanAttachmentArtifact(
      projectRef,
      purpose,
      file,
      request,
    );
    if (folder) {
      request.signal.throwIfAborted();
      if (
        artifact.digest !== digest ||
        artifact.fileName !== file.name ||
        artifact.sizeBytes !== file.size ||
        artifact.projectRef !== projectRef
      )
        throw new Error(folderText.value.changed);
      folderPins.set(file, artifact);
    }
    return artifact;
  },
  disabled: queueDisabled,
  reservedBytes: () => props.reservedBytes,
  classifyFailure: (error) => {
    const scanState = attachmentTerminalScanState(error);
    if (scanState === "FAILED") return "TERMINAL_FAILED";
    if (scanState === "QUARANTINED") return "QUARANTINED";
    return "RETRYABLE";
  },
  formatError: (error) => {
    if (error instanceof UploadAccessError)
      return t("attachments.uploadAccess");
    const scanState = attachmentTerminalScanState(error);
    if (scanState === "FAILED") return t("attachments.scanFailed");
    if (scanState === "QUARANTINED") return t("attachments.quarantinedReplace");
    const problem = asProblem(error);
    const key = artifactProblemKey(problem);
    return key
      ? t(key)
      : problemMessage(problem.code, "attachments.uploadFailed");
  },
});
const { items, state: uploadState } = queue;
const restored = ref(false);
const restoring = ref(false);
let draftRead: AbortController | undefined;
const reattach = ref(false);
const restoreIncomplete = ref(false);
const draft = useTabValue<{
  refs: string[];
  incomplete: boolean;
  folder: boolean;
  finalizedRef?: string;
  finalizedTurn?: string;
}>(
  () => (props.draftContext ? (props.draftOwner ?? "") : ""),
  () => JSON.stringify([props.projectRef, props.purpose, props.draftContext]),
  "attachment-draft",
  { refs: [] as string[], incomplete: false, folder: false },
  (value) => {
    if (
      !value ||
      typeof value !== "object" ||
      !("refs" in value) ||
      !Array.isArray(value.refs)
    )
      return { refs: [], incomplete: false, folder: false };
    if ("folder" in value && value.folder === true)
      return { refs: [], incomplete: false, folder: true };
    const refs = value.refs.filter(
      (ref): ref is string =>
        typeof ref === "string" && /^[A-Za-z0-9_-]{1,128}$/.test(ref),
    );
    return {
      refs: [...new Set(refs)],
      ...("finalizedRef" in value &&
      typeof value.finalizedRef === "string" &&
      /^[A-Za-z0-9_-]{1,128}$/.test(value.finalizedRef)
        ? { finalizedRef: value.finalizedRef }
        : {}),
      ...("finalizedTurn" in value && typeof value.finalizedTurn === "string"
        ? { finalizedTurn: value.finalizedTurn }
        : {}),
      incomplete: "incomplete" in value && value.incomplete === true,
      folder: false,
    };
  },
);
function savedSetRef(references: readonly string[]): string | undefined {
  const saved = draft.value;
  return saved.refs.length === references.length &&
    saved.refs.every((ref, index) => ref === references[index])
    ? saved.finalizedRef
    : undefined;
}

const dragActive = computed(() => dragDepth.value > 0);
const existingLoader = computed(() => {
  if (props.loadExisting) return props.loadExisting;
  return scopeAvailable.value
    ? createAttachmentArtifactLoader(props.projectRef)
    : undefined;
});
// Путь доступен только при наличии права на запуск. При его отсутствии
// отличаем одноимённые вложения по версии и времени, сохраняя исходное имя.
function attachmentContext(artifact: Artifact): string {
  return (
    artifact.folderPath ||
    [
      t("common.version", { version: artifact.revision }),
      new Date(artifact.createdAt).toLocaleString(locale.value),
    ].join(" · ")
  );
}

function closeExistingPicker(event: KeyboardEvent): void {
  if (!existingPickerOpen.value || event.isComposing) return;
  event.preventDefault();
  event.stopPropagation();
  existingPickerOpen.value = false;
  existingFilesButton.value?.focus();
}

const existingSelections = computed(() => {
  const selected = existingRefs.value.flatMap((reference) => {
    const item = knownExisting.value.get(reference);
    return item
      ? [
          {
            artifact: item.artifact,
            mediaType: item.artifact.mediaType,
            name: item.artifact.fileName,
            ref: item.artifact.ref,
            scanState: item.artifact.scanState,
            size: item.artifact.sizeBytes,
          },
        ]
      : [];
  });
  const merged = new Map<string, ExistingAttachmentSelection>(
    [...props.externalSelections, ...selected].map((item) => [item.ref, item]),
  );
  return [...merged.values()].map((item) => {
    const context = item.artifact ? attachmentContext(item.artifact) : "";
    return {
      ...item,
      context,
      displayName: context ? `${item.name} · ${context}` : item.name,
    };
  });
});
const selectionState = computed(() =>
  attachmentComposerState(
    uploadState.value,
    existingSelections.value,
    limits.value,
  ),
);
const invalidFile = computed(() =>
  chat.value
    ? [...existingSelections.value, ...items.value].find(
        (item) => !chatFileSupported(item),
      )
    : undefined,
);
const blocked = computed(
  () => selectionState.value.overLimit || Boolean(invalidFile.value),
);
const hasFolder = computed(() =>
  items.value.some((item) => item.relativePath !== undefined),
);
const folderMap = computed(() =>
  hasFolder.value
    ? folderAttachmentMap(items.value, folderText.value.title)
    : undefined,
);
const folderProblem = computed(() => {
  if (!hasFolder.value) return "";
  if (
    !folderAllowed.value ||
    existingSelections.value.length ||
    !folderMap.value
  )
    return folderText.value.invalid;
  const uploaded = uploadState.value.references;
  if (new Set(uploaded).size !== uploaded.length)
    return folderText.value.changed;
  if (
    Array.from(messageWithFolder(props.folderTask ?? "", folderMap.value))
      .length > 32768
  )
    return folderText.value.tooLong;
  return "";
});
const sendReferences = computed(() => selectionState.value.references);
const draftState = computed(() => {
  void storeRevision.value;
  return attachmentSetStore.state();
});
const synchronized = computed(() => {
  const current = draftState.value.references;
  const desired = sendReferences.value;
  return (
    current.length === desired.length &&
    current.every((reference, index) => reference === desired[index])
  );
});
const state = computed<AttachmentComposerState>(() => ({
  ...(folderMap.value ? { folderMap: folderMap.value } : {}),
  count: selectionState.value.count,
  uploadedCount: selectionState.value.uploadedCount,
  totalBytes: selectionState.value.totalBytes,
  ...(props.draftContext
    ? {
        fileNames: [
          ...existingSelections.value.map((item) => item.displayName),
          ...items.value.map((item) => item.relativePath || item.name),
        ],
        fileRefs: sendReferences.value,
      }
    : {}),
  busy: restoring.value || selectionState.value.busy || draftState.value.busy,
  hasErrors:
    Boolean(folderProblem.value || folderError.value) ||
    Boolean(invalidFile.value) ||
    selectionState.value.hasErrors ||
    Boolean(draftState.value.error),
  overLimit: selectionState.value.overLimit,
  ready:
    !restoreIncomplete.value &&
    !folderMissing.value &&
    !folderError.value &&
    (!hasFolder.value || (folderApproved.value && !folderProblem.value)) &&
    !invalidFile.value &&
    selectionState.value.ready &&
    !restoring.value &&
    !draftState.value.busy &&
    !draftState.value.error &&
    synchronized.value,
  ...(draftState.value.attachmentSet?.state === "FINALIZED"
    ? { attachmentSetRef: draftState.value.attachmentSet.ref }
    : {}),
}));
const syncError = computed(() => {
  if (!draftState.value.error) return "";
  const problem = asProblem(draftState.value.error);
  const key = artifactProblemKey(problem);
  return key ? t(key) : problemMessage(problem.code, "attachments.syncFailed");
});
const existingPickerLabels = computed<AsyncEntityPickerLabels>(() => ({
  label: t("attachments.existing.label"),
  searchPlaceholder: t("attachments.existing.search"),
  loading: t("attachments.existing.loading"),
  loadingMore: t("attachments.existing.loadingMore"),
  empty: t("attachments.existing.empty"),
  error: t("attachments.existing.error"),
  retry: t("common.retry"),
}));

watch(state, (value) => emit("change", { ...value }), {
  immediate: true,
});
// До окончания загрузки или при отказе первого файла временный список мог
// начинаться со второго документа и вынуждал снимать его и добавлять снова.
const deferDraftSync = computed(
  () =>
    restoring.value ||
    restoreIncomplete.value ||
    blocked.value ||
    selectionState.value.busy ||
    selectionState.value.hasErrors ||
    !!folderProblem.value,
);
watch(
  [sendReferences, deferDraftSync],
  ([references, deferred]) => {
    if (deferred) return;
    const ref = savedSetRef(references);
    void attachmentSetStore.reconcile(
      references,
      ref
        ? {
            ref,
            artifacts: references.flatMap(
              (id) => knownExisting.value.get(id)?.artifact ?? [],
            ),
          }
        : undefined,
    );
  },
  { immediate: true },
);
watch(queueDisabled, (disabled) => {
  if (!disabled) queue.process();
});
watch(
  () => props.projectRef,
  (next, previous) => {
    if (next === previous) return;
    existingPickerOpen.value = false;
    existingRefs.value = [];
    knownExisting.value = new Map();
    queue.clear();
    attachmentSetStore.reset();
  },
);
watch(
  () => props.purpose,
  () => {
    attachmentSetStore.reset();
    if (!deferDraftSync.value)
      void attachmentSetStore.reconcile(sendReferences.value);
  },
);
watch(
  () => props.reservedBytes,
  () => queue.process(),
);
// Текст относится к чату целиком. Уже отправленный комплект файлов
// допустим для повтора только в исходном запуске и сессии.
watch(
  () => props.draftTurn,
  (turn) => {
    if (draft.value.finalizedRef && draft.value.finalizedTurn !== turn) clear();
  },
);
watch(
  () =>
    [
      props.draftOwner,
      props.draftContext,
      props.projectRef,
      props.purpose,
    ] as const,
  async ([owner, context, project], previous, onCleanup) => {
    if (!owner || !context) {
      if (previous?.[0] && previous[1]) {
        restored.value = false;
        restoring.value = false;
        clearLocal();
      }
      return;
    }
    const saved = draft.value;
    if (saved.finalizedRef && saved.finalizedTurn !== props.draftTurn) {
      clear();
      return;
    }
    const controller = new AbortController();
    draftRead = controller;
    onCleanup(() => controller.abort());
    restored.value = false;
    restoring.value = true;
    reattach.value = saved.incomplete;
    clearLocal();
    folderMissing.value = saved.folder;
    const selections = new Map<string, AttachmentArtifactPickerItem>();
    for (const reference of saved.refs) {
      try {
        const item = await restoreAttachmentArtifact(
          reference,
          project,
          controller.signal,
        );
        selections.set(item.artifact.ref, item);
      } catch {
        if (controller.signal.aborted) return;
        reattach.value = true;
      }
    }
    if (controller.signal.aborted) return;
    draftRead = undefined;
    knownExisting.value = selections;
    existingRefs.value = [...selections.keys()];
    restoreIncomplete.value =
      !!saved.finalizedRef && selections.size !== saved.refs.length;
    restoring.value = false;
    restored.value = true;
  },
  { immediate: true },
);
const stopDraftTracking = watch(
  [
    () => selectionState.value.references,
    items,
    reattach,
    restored,
    folderMissing,
  ],
  ([references, queued, needsReattach, loaded, missing]) => {
    if (
      !(props.draftOwner && props.draftContext && loaded) ||
      restoreIncomplete.value
    )
      return;
    // Восстановление только ссылок сделало бы отправку папки без карты возможной.
    if (hasFolder.value || missing) {
      draft.value = { refs: [], incomplete: false, folder: true };
      return;
    }
    const finalizedRef = savedSetRef(references);
    draft.value = {
      ...(finalizedRef ? { finalizedRef, finalizedTurn: props.draftTurn } : {}),
      folder: false,
      refs: references.filter(
        (ref) => !props.externalSelections.some((item) => item.ref === ref),
      ),
      incomplete:
        needsReattach || queued.some((item) => item.state !== "UPLOADED"),
    };
  },
);

function enqueue(files: Iterable<File>): void {
  if (
    !cannotAdd.value &&
    !hasFolder.value &&
    !folderMissing.value &&
    !folderError.value
  )
    queue.enqueue(files);
}

function handleFolder(event: Event): void {
  const field = event.target as HTMLInputElement;
  const files = field.files;
  if (
    folderAllowed.value &&
    !cannotAdd.value &&
    !restoring.value &&
    !selectionState.value.count &&
    files?.length
  ) {
    folderError.value = "";
    existingPickerOpen.value = false;
    folderApproved.value = false;
    // Даже кратчайший элемент карты не поместится в сообщение при таком количестве.
    if (files.length * "1. a/b\n".length > 32768) {
      folderError.value = folderText.value.tooLong;
    } else {
      folderMissing.value = false;
      queue.enqueue(files, true);
    }
  }
  field.value = "";
}

function approveFolder(): void {
  if (
    !hasFolder.value ||
    cannotAdd.value ||
    folderProblem.value ||
    blocked.value
  )
    return;
  folderApproved.value = true;
  queue.process();
}

function handleInput(event: Event): void {
  const target = event.target as HTMLInputElement;
  if (target.files) enqueue(target.files);
  target.value = "";
}

function handleDragEnter(): void {
  if (!cannotAdd.value) dragDepth.value += 1;
}

function handleDragLeave(): void {
  dragDepth.value = Math.max(0, dragDepth.value - 1);
}

function handleDrop(event: DragEvent): void {
  dragDepth.value = 0;
  if (!cannotAdd.value && event.dataTransfer?.files)
    enqueue(event.dataTransfer.files);
}

async function removeAttachment(
  event: MouseEvent,
  update: () => void,
  fallback: HTMLButtonElement | undefined,
): Promise<void> {
  if (effectivelyDisabled.value) return;

  const control = event.currentTarget;
  const wasFocused = control === document.activeElement;
  const selector = ".attachment-composer__remove";
  const controls = queueRoot.value
    ? Array.from(queueRoot.value.querySelectorAll<HTMLButtonElement>(selector))
    : [];
  const index = controls.findIndex((button) => button === control);
  update();

  if (!wasFocused || index < 0) return;
  await nextTick();
  if (document.activeElement !== document.body) return;

  const remaining =
    queueRoot.value?.querySelectorAll<HTMLButtonElement>(selector);
  const neighbor = remaining?.item(Math.min(index, remaining.length - 1));
  const focusTarget = neighbor ?? fallback ?? addFilesButton.value;
  if (focusTarget && !focusTarget.disabled)
    focusTarget.focus({ preventScroll: true });
}

function retry(key: string): void {
  if (!cannotAdd.value) queue.retry(key);
}

function selectionLabel(
  item: { name: string; size: number },
  state?: AttachmentUploadQueueItem["state"],
): string {
  if (chat.value && !chatFileSupported(item))
    return t(item.size === 0 ? "attachments.empty" : "attachments.unsupported");
  if (!state) return t("attachments.existing.attached");
  if (state === "QUEUED" && blocked.value) return t("attachments.limitBlocked");
  return t(`attachments.states.${state}`);
}

function removalLabel(item: AttachmentUploadQueueItem): string {
  const name = item.relativePath || item.name;
  return item.state === "UPLOADED"
    ? t("attachments.remove", { name })
    : folderText.value.remove(name);
}

function updateExistingRefs(value: string | null | readonly string[]): void {
  if (
    hasFolder.value ||
    folderMissing.value ||
    value === null ||
    typeof value === "string"
  )
    return;
  existingRefs.value = [...value];
}

function rememberExisting(item: AttachmentArtifactPickerItem): void {
  if (hasFolder.value || folderMissing.value) return;
  const next = new Map(knownExisting.value);
  next.set(item.artifact.ref, item);
  knownExisting.value = next;
}

function detachExisting(reference: string): void {
  existingRefs.value = existingRefs.value.filter(
    (candidate) => candidate !== reference,
  );
  if (props.externalSelections.some((item) => item.ref === reference))
    emit("detachExternal", reference);
}

function clearLocal(): void {
  restoreIncomplete.value = false;
  folderMissing.value = false;
  folderApproved.value = false;
  folderError.value = "";
  queue.clear();
  dragDepth.value = 0;
  existingPickerOpen.value = false;
  existingRefs.value = [];
  knownExisting.value = new Map();
  attachmentSetStore.reset();
}

function clear(): void {
  // Позднее восстановление прежнего набора не должно отменять новый выбор.
  draftRead?.abort();
  draftRead = undefined;
  restoring.value = false;
  restored.value = true;
  clearLocal();
  reattach.value = false;
  if (props.draftOwner && props.draftContext) {
    draft.value = { refs: [], incomplete: false, folder: false };
  }
}

async function finalize(expectedMap?: string): Promise<string | undefined> {
  if (!state.value.ready)
    throw new Error("AttachmentSet is not ready for finalization");
  if (expectedMap !== folderMap.value)
    throw new Error(folderText.value.changed);
  const reference = await attachmentSetStore.finalize();
  if (
    expectedMap &&
    (expectedMap !== folderMap.value ||
      folderProblem.value ||
      !folderMatchesSet(
        items.value,
        folderPins,
        attachmentSetStore.state().attachmentSet,
        props.projectRef,
        reference,
      ))
  ) {
    folderError.value = folderText.value.changed;
    throw new Error(folderError.value);
  }
  if (
    reference &&
    props.draftOwner &&
    props.draftContext &&
    !expectedMap &&
    !props.workMessage &&
    !props.externalSelections.length &&
    (props.purpose === "RUN_INPUT" ||
      props.purpose === "WORKFLOW_INPUT" ||
      props.purpose === "SESSION_TURN")
  ) {
    draft.value = {
      ...draft.value,
      refs: [...sendReferences.value],
      finalizedRef: reference,
      finalizedTurn: props.draftTurn,
    };
  }
  return reference;
}

function retrySync(): void {
  if (!effectivelyDisabled.value) void attachmentSetStore.retry();
}

onBeforeUnmount(() => {
  stopDraftTracking();
  clearLocal();
});

defineExpose<AttachmentComposerHandle>({ clear, finalize });
</script>

<template>
  <section
    class="attachment-composer"
    :class="{
      'attachment-composer--compact': compact,
      'attachment-composer--dragging': dragActive,
      'attachment-composer--invalid': state.overLimit,
    }"
    @dragenter.prevent="handleDragEnter"
    @dragover.prevent
    @dragleave.prevent="handleDragLeave"
    @drop.prevent="handleDrop"
    @keydown.esc="closeExistingPicker"
  >
    <p v-if="reattach" class="attachment-composer__restore" role="status">
      {{ $t("attachments.reattachDraft") }}
      <button
        class="button button--ghost"
        type="button"
        @click="
          reattach = false;
          restoreIncomplete = false;
        "
      >
        {{ $t("common.close") }}
      </button>
    </p>
    <input
      ref="input"
      class="sr-only"
      name="attachments"
      :accept="chat ? chatFileExtensions.join(',') : undefined"
      type="file"
      multiple
      :aria-label="t('attachments.add')"
      :disabled="cannotAdd || hasFolder || folderMissing || !!folderError"
      @change="handleInput"
    />
    <input
      v-if="folderAllowed && folderSupported"
      ref="folderInput"
      hidden
      type="file"
      webkitdirectory
      :disabled="cannotAdd || restoring || state.count > 0"
      @change="handleFolder"
    />

    <div
      v-if="(!compact || !additionsDisabled) && !hasFolder"
      class="attachment-composer__controls"
    >
      <button
        v-if="!folderMissing && !folderError"
        ref="addFilesButton"
        :title="hint"
        class="attachment-composer__picker"
        type="button"
        :disabled="cannotAdd"
        @click="input?.click()"
      >
        <Paperclip :size="17" aria-hidden="true" />
        <span>{{ t("attachments.add") }}</span>
        <small :class="{ 'sr-only': compact }">{{
          t("attachments.dropHint")
        }}</small>
      </button>
      <button
        v-if="existingLoader && !folderMissing && !folderError"
        ref="existingFilesButton"
        class="attachment-composer__existing-toggle"
        :title="t('attachments.existing.choose')"
        type="button"
        :disabled="cannotAdd"
        :aria-expanded="existingPickerOpen"
        @click="existingPickerOpen = !existingPickerOpen"
      >
        <FolderOpen :size="17" aria-hidden="true" />
        <span>{{ t("attachments.existing.choose") }}</span>
      </button>
      <button
        v-if="folderAllowed && folderSupported && !state.count"
        class="attachment-composer__existing-toggle"
        :title="folderText.choose"
        type="button"
        :disabled="cannotAdd || restoring"
        @click="folderInput?.click()"
      >
        <FolderPlus :size="17" aria-hidden="true" />
        <span>{{ folderText.choose }}</span>
      </button>
    </div>
    <div
      v-if="hasFolder || folderMissing || folderError"
      class="attachment-composer__folder"
    >
      <p v-if="folderMissing" role="status">{{ folderText.missing }}</p>
      <p
        v-if="folderProblem || folderError"
        class="attachment-composer__limit"
        role="alert"
      >
        {{ folderProblem || folderError }}
      </p>
      <template v-if="hasFolder">
        <p>{{ folderText.hint }}</p>
        <pre v-if="folderMap" dir="ltr" tabindex="0">{{ folderMap }}</pre>
        <button
          v-if="!folderApproved"
          class="button"
          type="button"
          :disabled="cannotAdd || blocked || !!folderProblem || !!folderError"
          @click="approveFolder"
        >
          {{ folderText.confirm }}
        </button>
      </template>
      <button
        class="button button--ghost"
        type="button"
        :disabled="effectivelyDisabled"
        @click="clear"
      >
        {{ folderMissing ? folderText.skip : folderText.cancel }}
      </button>
    </div>

    <div
      v-if="
        existingPickerOpen && existingLoader && (!compact || !additionsDisabled)
      "
      class="attachment-composer__existing-picker"
    >
      <header>
        <strong>{{ t("attachments.existing.title") }}</strong>
        <span>{{ t("attachments.existing.hint") }}</span>
      </header>
      <AsyncEntityPicker
        :model-value="existingRefs"
        :load-items="existingLoader"
        :labels="existingPickerLabels"
        :disabled="cannotAdd"
        virtualize
        :virtual-item-height="104"
        multiple
        @update:model-value="updateExistingRefs"
        @select="rememberExisting"
      >
        <template #option="{ item }">
          <File :size="17" aria-hidden="true" />
          <span class="attachment-composer__existing-copy">
            <strong :title="item.artifact.fileName">{{
              item.artifact.fileName
            }}</strong>
            <small :title="attachmentContext(item.artifact)">{{
              attachmentContext(item.artifact)
            }}</small>
            <StatusBadge
              v-if="item.artifact.scanState === 'NOT_SCANNED'"
              state="NOT_SCANNED"
            />
            <small>
              {{ formatAttachmentSize(item.artifact.sizeBytes, locale) }} ·
              {{ t(`files.source.${item.artifact.source}`) }} ·
              {{ item.artifact.mediaType }}
            </small>
          </span>
        </template>
      </AsyncEntityPicker>
    </div>

    <div
      v-if="existingSelections.length || items.length"
      ref="queueRoot"
      class="attachment-composer__queue"
    >
      <article
        v-for="item in existingSelections"
        :key="`existing:${item.ref}`"
        class="attachment-composer__item attachment-composer__item--existing"
      >
        <Link2 :size="17" aria-hidden="true" />
        <span class="attachment-composer__copy">
          <strong :title="item.displayName">{{ item.name }}</strong>
          <small v-if="item.context">{{ item.context }}</small>
          <StatusBadge
            v-if="item.scanState === 'NOT_SCANNED'"
            state="NOT_SCANNED"
          />
          <small>
            {{ formatAttachmentSize(item.size, locale) }} ·
            {{ selectionLabel(item) }}
          </small>
        </span>
        <span class="attachment-composer__detach-hint">
          {{ t("attachments.existing.detachHint") }}
        </span>
        <button
          class="icon-button attachment-composer__remove"
          type="button"
          :disabled="effectivelyDisabled"
          :aria-label="t('attachments.detach', { name: item.displayName })"
          :title="t('attachments.detach', { name: item.displayName })"
          @click="
            removeAttachment(
              $event,
              () => detachExisting(item.ref),
              existingFilesButton,
            )
          "
        >
          <X :size="15" aria-hidden="true" />
        </button>
      </article>
      <article
        v-for="item in items"
        :key="item.key"
        class="attachment-composer__item"
        :class="`attachment-composer__item--${item.state.toLowerCase()}`"
        :data-artifact-ref="item.artifactRef || undefined"
      >
        <File :size="17" aria-hidden="true" />
        <span class="attachment-composer__copy">
          <strong :title="item.relativePath || item.name">{{
            item.relativePath || item.name
          }}</strong>
          <StatusBadge
            v-if="item.scanState === 'NOT_SCANNED'"
            state="NOT_SCANNED"
          />
          <small>
            {{ formatAttachmentSize(item.size, locale) }} ·
            {{ selectionLabel(item, item.state) }}
          </small>
          <span v-if="item.error" class="attachment-composer__error">
            {{ item.error }}
          </span>
        </span>
        <progress
          v-if="item.state === 'UPLOADING'"
          class="attachment-composer__progress"
          :value="item.progress?.loadedBytes"
          :max="item.progress?.totalBytes"
          :aria-label="t('attachments.uploading', { name: item.name })"
        />
        <Upload
          v-else-if="item.state === 'UPLOADED'"
          :size="16"
          class="attachment-composer__ready"
          aria-hidden="true"
        />
        <button
          v-if="item.state === 'FAILED'"
          class="icon-button"
          type="button"
          :disabled="effectivelyDisabled"
          :aria-label="
            t('attachments.retry', { name: item.relativePath || item.name })
          "
          :title="
            t('attachments.retry', { name: item.relativePath || item.name })
          "
          @click="retry(item.key)"
        >
          <RotateCcw :size="15" aria-hidden="true" />
        </button>
        <button
          class="icon-button attachment-composer__remove"
          type="button"
          :disabled="effectivelyDisabled"
          :aria-label="removalLabel(item)"
          :title="removalLabel(item)"
          @click="
            removeAttachment(
              $event,
              () => queue.remove(item.key),
              addFilesButton,
            )
          "
        >
          <X :size="15" aria-hidden="true" />
        </button>
      </article>
    </div>

    <footer v-if="state.count" class="attachment-composer__summary">
      <span>
        {{
          t("attachments.progress", {
            uploaded: state.uploadedCount,
            count: state.count,
          })
        }}
      </span>
      <span v-if="state.totalBytes > limits.bytes">
        {{
          t("attachments.excess", {
            size: formatAttachmentSize(state.totalBytes - limits.bytes, locale),
          })
        }}
      </span>
      <span v-else>
        {{ formatAttachmentSize(state.totalBytes, locale) }} /
        {{ formatAttachmentSize(limits.bytes, locale) }}
      </span>
    </footer>
    <p v-if="state.overLimit" class="attachment-composer__limit" role="alert">
      {{
        t(
          workMessage
            ? "attachments.activeLimit"
            : "attachments.aggregateLimit",
        )
      }}
    </p>
    <p v-if="invalidFile" class="attachment-composer__limit" role="alert">
      {{
        t(
          invalidFile.size === 0
            ? "attachments.emptyFile"
            : "attachments.invalidFile",
          {
            name: invalidFile.name,
            formats: t("attachments.formats"),
          },
        )
      }}
    </p>
    <p v-if="!scopeAvailable" class="attachment-composer__limit" role="status">
      {{ t("attachments.projectRequired") }}
    </p>
    <div v-if="syncError" class="attachment-composer__sync-error" role="alert">
      <span>{{ syncError }}</span>
      <button
        class="button"
        type="button"
        :disabled="effectivelyDisabled"
        @click="retrySync"
      >
        {{ t("common.retry") }}
      </button>
    </div>
    <div v-if="dragActive" class="attachment-composer__drop">
      <Upload :size="24" aria-hidden="true" />
      <strong>{{ t("attachments.drop") }}</strong>
    </div>
  </section>
</template>

<style scoped>
.attachment-composer {
  position: relative;
  display: grid;
  min-width: 0;
  gap: 8px;
  padding: 10px;
  border: 1px dashed var(--border);
  border-radius: 7px;
  background: var(--surface);
}
.attachment-composer--compact {
  gap: 5px;
  padding: 0;
  border-color: transparent;
  background: transparent;
}
.attachment-composer__folder {
  display: grid;
  min-width: 0;
  gap: 6px;
  font-size: 13px;
}
.attachment-composer__folder p,
.attachment-composer__folder pre {
  margin: 0;
}
.attachment-composer__folder pre {
  max-height: 9rem;
  overflow: auto;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  padding: 8px;
  background: var(--panel);
}
.attachment-composer__folder button {
  white-space: normal;
}
.attachment-composer__controls {
  display: grid;
  gap: 8px;
}
.attachment-composer--compact .attachment-composer__controls {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}
.attachment-composer--compact .attachment-composer__picker {
  min-height: 34px;
  padding: 6px 9px;
}
.attachment-composer--dragging {
  border-color: var(--accent);
}
.attachment-composer--invalid {
  border-color: var(--danger);
}
.attachment-composer__picker {
  display: flex;
  min-height: 38px;
  align-items: center;
  gap: 7px;
  padding: 7px 10px;
  border: 0;
  border-radius: 6px;
  background: var(--panel);
  color: var(--text);
  cursor: pointer;
}
.attachment-composer__existing-toggle {
  display: inline-flex;
  min-height: 34px;
  width: fit-content;
  align-items: center;
  gap: 7px;
  padding: 6px 9px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--surface);
  color: var(--text);
  cursor: pointer;
}
.attachment-composer__existing-toggle:disabled {
  cursor: not-allowed;
  opacity: 0.6;
}
@media (max-width: 520px) {
  .attachment-composer--compact .attachment-composer__controls > button {
    justify-content: center;
    width: 44px;
    min-height: 44px;
    padding: 0;
    border-radius: 50%;
  }
  .attachment-composer--compact .attachment-composer__controls > button > span {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
}
.attachment-composer__existing-picker {
  display: grid;
  min-width: 0;
  grid-template-columns: minmax(0, 1fr);
  min-height: 0;
  gap: 8px;
  padding: 9px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--panel);
}
.attachment-composer__existing-picker :deep(.async-picker--inline) {
  height: clamp(220px, 30dvh, 360px);
}
.attachment-composer__existing-picker :deep(.async-picker__option) {
  height: 104px;
}
.attachment-composer__existing-copy > strong,
.attachment-composer__existing-copy > small {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.attachment-composer__existing-copy,
.attachment-composer__item--existing .attachment-composer__copy {
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
.attachment-composer__item--existing .attachment-composer__copy strong {
  white-space: pre-wrap;
}
.attachment-composer__existing-picker > header,
.attachment-composer__existing-copy {
  display: grid;
  min-width: 0;
  gap: 2px;
}
.attachment-composer__existing-picker > header span,
.attachment-composer__existing-copy small,
.attachment-composer__detach-hint {
  color: var(--text-secondary);
  font-size: 12px;
}
.attachment-composer__picker small {
  margin-left: auto;
  color: var(--text-secondary);
}
.attachment-composer__queue {
  display: grid;
  max-height: 220px;
  gap: 6px;
  overflow: auto;
}
.attachment-composer__item {
  display: grid;
  min-width: 0;
  grid-template-columns: auto minmax(0, 1fr) auto auto;
  align-items: center;
  gap: 7px;
  padding: 7px 8px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--panel);
}
.attachment-composer__item--failed {
  border-color: var(--danger);
}
.attachment-composer__item--existing {
  grid-template-columns: auto minmax(0, 1fr) minmax(0, auto) auto;
}
.attachment-composer__copy {
  display: grid;
  min-width: 0;
  gap: 2px;
}
.attachment-composer__copy strong {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.attachment-composer__copy small,
.attachment-composer__summary {
  color: var(--text-secondary);
  font-size: 12px;
}
.attachment-composer__error,
.attachment-composer__limit {
  color: var(--danger);
  font-size: 12px;
}
.attachment-composer__sync-error {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  color: var(--danger);
  font-size: 12px;
}
.attachment-composer__progress {
  width: 64px;
}
.attachment-composer__ready {
  color: var(--success);
}
.attachment-composer__summary {
  display: flex;
  justify-content: space-between;
  gap: 12px;
}
.attachment-composer__limit {
  margin: 0;
}
.attachment-composer__drop {
  position: absolute;
  z-index: 2;
  inset: 0;
  display: grid;
  place-content: center;
  justify-items: center;
  gap: 6px;
  border-radius: inherit;
  background: color-mix(in srgb, var(--accent-soft) 92%, transparent);
  color: var(--accent);
  pointer-events: none;
}
@media (max-width: 720px) {
  .attachment-composer__picker small {
    display: none;
  }
  .attachment-composer__progress {
    width: 42px;
  }
  .attachment-composer__detach-hint {
    display: none;
  }
}
</style>
