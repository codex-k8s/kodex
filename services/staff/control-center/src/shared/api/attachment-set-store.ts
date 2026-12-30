import type {
  Artifact,
  AttachmentSet,
  AttachmentSetPurpose,
} from "@/shared/api/generated/openapi/types.gen";
import {
  addAttachmentItems,
  attachmentMutationBatches,
  createAttachmentDraft,
  finalizeAttachmentDraft,
  readAttachmentSet,
  removeAttachmentItems,
} from "@/shared/api/attachment-sets";

export interface AttachmentSetDraftStoreState {
  attachmentSet?: AttachmentSet;
  references: string[];
  busy: boolean;
  error?: unknown;
}

interface FinalizedSelection {
  ref: string;
  artifacts: readonly Artifact[];
}

export interface AttachmentSetDraftStore {
  state: () => AttachmentSetDraftStoreState;
  reconcile: (
    references: readonly string[],
    previous?: FinalizedSelection,
  ) => Promise<void>;
  retry: () => Promise<void>;
  finalize: () => Promise<string | undefined>;
  reset: () => void;
}

function uniqueReferences(references: readonly string[]): string[] {
  return [...new Set(references.filter(Boolean))];
}

function operationError(cause: unknown): Error {
  return cause instanceof Error
    ? cause
    : new Error("AttachmentSet operation failed");
}

export function createAttachmentSetDraftStore(options: {
  projectRef: () => string | undefined;
  purpose: () => AttachmentSetPurpose;
  changed: () => void;
}): AttachmentSetDraftStore {
  let attachmentSet: AttachmentSet | undefined;
  let references: string[] = [];
  let desiredReferences: string[] = [];
  let previousSet: FinalizedSelection | undefined;
  let busy = false;
  let pending = 0;
  let error: unknown;
  let generation = 0;
  let controller = new AbortController();
  let queue = Promise.resolve();

  function changed(): void {
    options.changed();
  }

  function state(): AttachmentSetDraftStoreState {
    return {
      attachmentSet,
      references: [...references],
      busy,
      error,
    };
  }

  async function apply(generationAtStart: number): Promise<void> {
    if (generationAtStart !== generation) return;
    const projectRef = options.projectRef();
    const purpose = options.purpose();
    if (!projectRef && purpose !== "ASSISTANT_MESSAGE") {
      if (desiredReferences.length)
        throw new Error("AttachmentSet purpose requires a Project context");
      return;
    }
    // Пока сервер принимает одну ревизию, следующая загрузка может уже завершиться.
    const target = desiredReferences;
    // Повтор после потери ответа должен сохранить точное тело команды.
    // Ссылка из вкладки не подтверждает доступ к набору или его состав.
    if (!attachmentSet && target.length && previousSet) {
      const { ref, artifacts } = previousSet;
      const saved = await readAttachmentSet(ref, controller.signal);
      if (generationAtStart !== generation || target !== desiredReferences)
        return;
      if (
        saved.ref !== ref ||
        saved.state !== "FINALIZED" ||
        saved.superseded ||
        saved.projectRef !== projectRef ||
        saved.source !== "CONTROL_CENTER" ||
        saved.purpose !== purpose ||
        !/^[a-f0-9]{64}$/.test(saved.manifestDigest ?? "") ||
        saved.itemCount !== target.length ||
        saved.items.length !== target.length ||
        artifacts.length !== target.length ||
        saved.items.some((item, index) => {
          const file = artifacts[index];
          return (
            !file ||
            file.projectRef !== projectRef ||
            file.ref !== target[index] ||
            item.position !== index + 1 ||
            item.artifactRef !== file.ref ||
            item.artifactRevision !== file.revision ||
            item.artifactVersion !== file.version ||
            item.sizeBytes !== file.sizeBytes ||
            item.digest !== file.digest
          );
        })
      )
        throw new Error("Finalized attachment selection changed");
      attachmentSet = saved;
      references = [...target];
      return;
    }
    if (
      target.length &&
      (!attachmentSet ||
        (attachmentSet.state === "FINALIZED" &&
          (references.length !== target.length ||
            references.some((ref, i) => ref !== target[i]))))
    ) {
      const draft = await createAttachmentDraft(
        projectRef,
        purpose,
        controller.signal,
      );
      if (generationAtStart !== generation) return;
      attachmentSet = draft;
      references = [];
    }
    if (!attachmentSet || attachmentSet.state === "FINALIZED") {
      if (!target.length) {
        attachmentSet = undefined;
        references = [];
      }
      return;
    }

    // Сохраняем самый длинный префикс выбранных файлов в их исходном порядке.
    // Файл, загруженный раньше соседа, может оказаться в середине этого списка.
    let prefix = 0;
    const removals: string[] = [];
    for (const reference of references) {
      if (reference === target[prefix]) prefix++;
      else removals.push(reference);
    }
    for (const batch of attachmentMutationBatches(removals)) {
      const updated = await removeAttachmentItems(
        attachmentSet,
        batch,
        controller.signal,
      );
      if (generationAtStart !== generation) return;
      attachmentSet = updated;
      references = references.filter((reference) => !batch.includes(reference));
    }
    for (const batch of attachmentMutationBatches(target.slice(prefix))) {
      const updated = await addAttachmentItems(
        attachmentSet,
        batch,
        references.length,
        controller.signal,
      );
      if (generationAtStart !== generation) return;
      attachmentSet = updated;
      references.push(...batch);
    }
  }

  function schedule(): Promise<void> {
    const generationAtStart = generation;
    pending += 1;
    busy = true;
    error = undefined;
    changed();
    const operation = queue.then(() => apply(generationAtStart));
    queue = operation
      .catch((cause: unknown) => {
        if (generationAtStart === generation) error = cause;
      })
      .finally(() => {
        if (generationAtStart === generation) {
          pending = Math.max(0, pending - 1);
          busy = pending > 0;
          changed();
        }
      });
    return queue;
  }

  async function reconcile(
    nextReferences: readonly string[],
    previous?: FinalizedSelection,
  ): Promise<void> {
    previousSet = previous;
    desiredReferences = uniqueReferences(nextReferences);
    await schedule();
  }

  async function retry(): Promise<void> {
    await schedule();
  }

  async function finalize(): Promise<string | undefined> {
    const generationAtStart = generation;
    const signal = controller.signal;
    await schedule();
    signal.throwIfAborted();
    if (error) throw operationError(error);
    if (!desiredReferences.length) return undefined;
    if (
      !attachmentSet ||
      references.length !== desiredReferences.length ||
      references.some(
        (reference, index) => reference !== desiredReferences[index],
      )
    )
      throw new Error("AttachmentSet draft is not synchronized");
    if (attachmentSet.state === "FINALIZED") return attachmentSet.ref;
    pending += 1;
    busy = true;
    changed();
    try {
      const finalized = await finalizeAttachmentDraft(attachmentSet, signal);
      signal.throwIfAborted();
      attachmentSet = finalized;
      return attachmentSet.ref;
    } catch (cause) {
      if (generationAtStart === generation) error = cause;
      throw cause;
    } finally {
      if (generationAtStart === generation) {
        pending = Math.max(0, pending - 1);
        busy = pending > 0;
        changed();
      }
    }
  }

  function reset(): void {
    generation += 1;
    controller.abort();
    controller = new AbortController();
    queue = Promise.resolve();
    attachmentSet = undefined;
    references = [];
    desiredReferences = [];
    previousSet = undefined;
    busy = false;
    pending = 0;
    error = undefined;
    changed();
  }

  return { finalize, reconcile, reset, retry, state };
}
