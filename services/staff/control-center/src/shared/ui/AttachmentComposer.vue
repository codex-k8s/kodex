<script setup lang="ts">
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import {
  File,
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

import {
  createAttachmentArtifactLoader,
  restoreAttachmentArtifact,
  type AttachmentArtifactPickerItem,
} from "@/shared/api/attachment-artifacts";
import {
  documentAccessProblem,
  assertDocumentAccess,
} from "@/shared/api/attachment-document";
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
import {
  documentFormat,
  isUnsupportedArchive,
  documentImportLimit,
} from "@/shared/lib/document-import";
import DocumentImportDialog from "@/shared/ui/DocumentImportDialog.vue";
import { useTabValue } from "@/shared/lib/tab-state";
import AsyncEntityPicker, {
  type AsyncEntityPickerLabels,
} from "@/shared/ui/AsyncEntityPicker.vue";
import {
  attachmentAggregateLimitBytes,
  attachmentComposerState,
  createAttachmentUploadQueue,
  formatAttachmentSize,
  type AttachmentComposerHandle,
  type AttachmentComposerState,
  type ExistingAttachmentSelection,
} from "@/shared/ui/attachment-composer";
import type { AsyncEntityLoader } from "@/shared/ui/async-entity-picker";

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
const input = ref<HTMLInputElement>();
const addFilesButton = ref<HTMLButtonElement>();
const existingFilesButton = ref<HTMLButtonElement>();
const queueRoot = ref<HTMLElement>();
const dragDepth = ref(0);
const documents = shallowRef<(File | Artifact)[]>([]);
const derivedFiles = new WeakMap<File, Artifact>();
const documentIndex = ref(0);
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
const queue = createAttachmentUploadQueue({
  upload: async (file, request) => {
    const source = derivedFiles.get(file);
    const projectRef = props.projectRef;
    const purpose = props.purpose;
    if (source) {
      await assertDocumentAccess(source, projectRef, request.signal);
      if (
        cannotAdd.value ||
        props.projectRef !== projectRef ||
        props.purpose !== purpose
      )
        throw new Error("Attachment scope unavailable");
    }
    return uploadCleanAttachmentArtifact(projectRef, purpose, file, request);
  },
  disabled: () => cannotAdd.value,
  reservedBytes: () => props.reservedBytes,
  classifyFailure: (error) => {
    const scanState = attachmentTerminalScanState(error);
    if (scanState === "FAILED") return "TERMINAL_FAILED";
    if (scanState === "QUARANTINED") return "QUARANTINED";
    return "RETRYABLE";
  },
  formatError: (error) => {
    const scanState = attachmentTerminalScanState(error);
    if (scanState === "FAILED") return t("attachments.scanFailed");
    if (scanState === "QUARANTINED") return t("attachments.quarantinedReplace");
    return asProblem(error).detail || t("attachments.uploadFailed");
  },
});
const { items, state: uploadState } = queue;
const restored = ref(false);
const restoring = ref(false);
const reattach = ref(false);
const draft = useTabValue(
  () => (props.draftContext ? (props.draftOwner ?? "") : ""),
  () => JSON.stringify([props.projectRef, props.purpose, props.draftContext]),
  "attachment-draft",
  { refs: [] as string[], incomplete: false },
  (value) => {
    if (
      !value ||
      typeof value !== "object" ||
      !("refs" in value) ||
      !Array.isArray(value.refs)
    )
      return { refs: [], incomplete: false };
    const refs = value.refs.filter(
      (ref): ref is string =>
        typeof ref === "string" && /^[A-Za-z0-9_-]{1,128}$/.test(ref),
    );
    return {
      refs: [...new Set(refs)],
      incomplete: "incomplete" in value && value.incomplete === true,
    };
  },
);
const dragActive = computed(() => dragDepth.value > 0);
const existingLoader = computed(() => {
  if (props.loadExisting) return props.loadExisting;
  return scopeAvailable.value
    ? createAttachmentArtifactLoader(props.projectRef)
    : undefined;
});
const existingSelections = computed<ExistingAttachmentSelection[]>(() => {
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
  const merged = new Map(
    [...props.externalSelections, ...selected].map((item) => [item.ref, item]),
  );
  return [...merged.values()];
});
const selectionState = computed(() =>
  attachmentComposerState(uploadState.value, existingSelections.value),
);
function needsText(item: ExistingAttachmentSelection) {
  const file = { name: item.name, type: item.mediaType };
  return (
    props.compact && Boolean(documentFormat(file) || isUnsupportedArchive(file))
  );
}
const pendingDocuments = computed(() =>
  existingSelections.value.filter(needsText),
);
// Лимиты отправки относятся к выбранным фрагментам. Исходники до
// извлечения храним в черновике, но их байты сотруднику не передаём.
const deliverySelection = computed(() =>
  attachmentComposerState(
    uploadState.value,
    existingSelections.value.filter((item) => !needsText(item)),
  ),
);
const sendReferences = computed(() => deliverySelection.value.references);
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
  count: selectionState.value.count,
  uploadedCount: selectionState.value.uploadedCount,
  totalBytes: selectionState.value.totalBytes,
  ...(props.draftContext
    ? {
        fileNames: [
          ...existingSelections.value.map((item) => item.name),
          ...items.value.map((item) => item.name),
        ],
        fileRefs: sendReferences.value,
      }
    : {}),
  busy: restoring.value || selectionState.value.busy || draftState.value.busy,
  hasErrors:
    pendingDocuments.value.length > 0 ||
    selectionState.value.hasErrors ||
    Boolean(draftState.value.error),
  overLimit: selectionState.value.overLimit,
  ready:
    pendingDocuments.value.length === 0 &&
    selectionState.value.ready &&
    !restoring.value &&
    !draftState.value.busy &&
    !draftState.value.error &&
    synchronized.value,
  ...(draftState.value.attachmentSet?.state === "FINALIZED"
    ? { attachmentSetRef: draftState.value.attachmentSet.ref }
    : {}),
}));
const syncError = computed(() =>
  draftState.value.error
    ? asProblem(draftState.value.error).detail || t("attachments.syncFailed")
    : "",
);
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
watch(
  sendReferences,
  (references) => {
    void attachmentSetStore.reconcile(references);
  },
  { immediate: true },
);
watch(cannotAdd, (disabled) => {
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
    void attachmentSetStore.reconcile(sendReferences.value);
  },
);
watch(
  () => props.reservedBytes,
  () => queue.process(),
);
watch(
  () =>
    [
      props.draftOwner,
      props.draftContext,
      props.projectRef,
      props.purpose,
    ] as const,
  async ([owner, context, project], _, onCleanup) => {
    if (!owner || !context) return;
    const saved = draft.value;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    restored.value = false;
    restoring.value = true;
    reattach.value = saved.incomplete;
    clearLocal();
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
    knownExisting.value = selections;
    existingRefs.value = [...selections.keys()];
    restoring.value = false;
    restored.value = true;
  },
  { immediate: true },
);
const stopDraftTracking = watch(
  [() => selectionState.value.references, items, reattach, restored],
  ([references, queued, needsReattach, loaded]) => {
    if (!(props.draftOwner && props.draftContext && loaded)) return;
    draft.value = {
      refs: references.filter(
        (ref) => !props.externalSelections.some((item) => item.ref === ref),
      ),
      incomplete:
        needsReattach || queued.some((item) => item.state !== "UPLOADED"),
    };
  },
);

function enqueue(files: Iterable<File>): void {
  if (cannotAdd.value) return;
  const ordinary: File[] = [];
  const pending: File[] = [];
  for (const file of files) {
    if (props.compact && (documentFormat(file) || isUnsupportedArchive(file)))
      pending.push(file);
    else ordinary.push(file);
  }
  if (ordinary.length) queue.enqueue(ordinary);
  documents.value = documents.value.concat(pending);
}

const activeDocument = computed(() => documents.value[0]);
const availableDocumentBytes = computed(() => {
  const { count, totalBytes } = deliverySelection.value;
  if (props.workMessage && count >= 8) return 0;
  const remaining =
    (props.workMessage ? documentImportLimit : 8 * 1024 * 1024) - totalBytes;
  return Math.max(0, Math.min(documentImportLimit, remaining));
});

watch(
  [
    cannotAdd,
    () => props.projectRef,
    () => props.purpose,
    () => props.draftOwner,
    () => props.draftContext,
    () => props.workMessage,
    () => props.compact,
  ],
  () => {
    documents.value = [];
  },
  { flush: "sync" },
);

watch(
  existingSelections,
  () => {
    if (activeDocument.value && "ref" in activeDocument.value)
      documents.value = [];
  },
  { deep: true, flush: "sync" },
);

function startDocument(item: ExistingAttachmentSelection) {
  const artifact = item.artifact;
  if (
    !artifact ||
    cannotAdd.value ||
    activeDocument.value ||
    !needsText(item) ||
    documentAccessProblem(artifact, props.projectRef)
  )
    return;
  documents.value = [{ ...artifact, nextActions: [...artifact.nextActions] }];
}

function finishDocument(file?: File) {
  const current = activeDocument.value;
  if (!current || cannotAdd.value) return;
  if (file) {
    if (
      file === current ||
      file.type !== "text/plain" ||
      !file.size ||
      file.size > availableDocumentBytes.value
    )
      return;
    if ("ref" in current) {
      derivedFiles.set(file, current);
      detachExisting(current.ref);
    }
    queue.enqueue([file]);
  }
  documentIndex.value++;
  documents.value = documents.value.slice(1);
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

function updateExistingRefs(value: string | null | readonly string[]): void {
  if (value === null || typeof value === "string") return;
  existingRefs.value = [...value];
}

function rememberExisting(item: AttachmentArtifactPickerItem): void {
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
  documents.value = [];
  queue.clear();
  dragDepth.value = 0;
  existingPickerOpen.value = false;
  existingRefs.value = [];
  knownExisting.value = new Map();
  attachmentSetStore.reset();
}

function clear(): void {
  clearLocal();
  reattach.value = false;
  if (props.draftOwner && props.draftContext) {
    draft.value = { refs: [], incomplete: false };
  }
}

async function finalize(): Promise<string | undefined> {
  if (!state.value.ready)
    throw new Error("AttachmentSet is not ready for finalization");
  return attachmentSetStore.finalize();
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
  >
    <Teleport v-if="activeDocument && !cannotAdd" to="body">
      <DocumentImportDialog
        :key="documentIndex"
        :source="activeDocument"
        :project-ref="projectRef"
        :available-bytes="availableDocumentBytes"
        :work-message="workMessage"
        @attach="finishDocument"
        @close="finishDocument()"
      />
    </Teleport>
    <p v-if="reattach" class="attachment-composer__restore" role="status">
      {{ $t("attachments.reattachDraft") }}
      <button
        class="button button--ghost"
        type="button"
        @click="reattach = false"
      >
        {{ $t("common.close") }}
      </button>
    </p>
    <input
      ref="input"
      class="sr-only"
      name="attachments"
      type="file"
      multiple
      :aria-label="t('attachments.add')"
      :disabled="cannotAdd"
      @change="handleInput"
    />

    <div
      v-if="!compact || !additionsDisabled"
      class="attachment-composer__controls"
    >
      <button
        ref="addFilesButton"
        :title="compact ? t('documentImport.hint') : undefined"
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
        v-if="existingLoader"
        ref="existingFilesButton"
        class="attachment-composer__existing-toggle"
        type="button"
        :disabled="cannotAdd"
        :aria-expanded="existingPickerOpen"
        @click="existingPickerOpen = !existingPickerOpen"
      >
        <FolderOpen :size="17" aria-hidden="true" />
        <span>{{ t("attachments.existing.choose") }}</span>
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
        multiple
        @update:model-value="updateExistingRefs"
        @select="rememberExisting"
      >
        <template #option="{ item }">
          <File :size="17" aria-hidden="true" />
          <span class="attachment-composer__existing-copy">
            <strong>{{ item.artifact.fileName }}</strong>
            <StatusBadge
              v-if="item.artifact.scanState === 'NOT_SCANNED'"
              state="NOT_SCANNED"
            />
            <small>
              {{ item.artifact.mediaType }} ·
              {{ formatAttachmentSize(item.artifact.sizeBytes, locale) }}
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
          <strong :title="item.name">{{ item.name }}</strong>
          <StatusBadge
            v-if="item.scanState === 'NOT_SCANNED'"
            state="NOT_SCANNED"
          />
          <small>
            {{ formatAttachmentSize(item.size, locale) }} ·
            {{
              needsText(item)
                ? t(
                    `documentImport.${documentAccessProblem(item.artifact, projectRef) ?? "needsText"}`,
                  )
                : t("attachments.existing.attached")
            }}
          </small>
          <button
            v-if="
              needsText(item) &&
              !documentAccessProblem(item.artifact, projectRef)
            "
            type="button"
            class="button attachment-composer__extract"
            :disabled="cannotAdd"
            @click="startDocument(item)"
          >
            {{ t("documentImport.extract") }}
          </button>
        </span>
        <span class="attachment-composer__detach-hint">
          {{ t("attachments.existing.detachHint") }}
        </span>
        <button
          class="icon-button attachment-composer__remove"
          type="button"
          :disabled="effectivelyDisabled"
          :aria-label="t('attachments.detach', { name: item.name })"
          :title="t('attachments.detach', { name: item.name })"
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
          <strong :title="item.name">{{ item.name }}</strong>
          <StatusBadge
            v-if="item.scanState === 'NOT_SCANNED'"
            state="NOT_SCANNED"
          />
          <small>
            {{ formatAttachmentSize(item.size, locale) }} ·
            {{ t(`attachments.states.${item.state}`) }}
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
          :aria-label="t('attachments.retry', { name: item.name })"
          :title="t('attachments.retry', { name: item.name })"
          @click="retry(item.key)"
        >
          <RotateCcw :size="15" aria-hidden="true" />
        </button>
        <button
          class="icon-button attachment-composer__remove"
          type="button"
          :disabled="effectivelyDisabled"
          :aria-label="t('attachments.remove', { name: item.name })"
          :title="t('attachments.remove', { name: item.name })"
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
      <span>
        {{ formatAttachmentSize(state.totalBytes, locale) }} /
        {{ formatAttachmentSize(attachmentAggregateLimitBytes, locale) }}
      </span>
    </footer>
    <p v-if="state.overLimit" class="attachment-composer__limit" role="alert">
      {{ t("attachments.aggregateLimit") }}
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
.attachment-composer__existing-picker {
  display: grid;
  min-height: 0;
  gap: 8px;
  padding: 9px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--panel);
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
.attachment-composer__extract {
  justify-self: start;
  max-width: 100%;
  white-space: normal;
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
