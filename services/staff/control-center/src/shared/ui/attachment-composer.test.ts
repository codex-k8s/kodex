import { createDeferred } from "@/test-utils/create-deferred";
import { nextTick } from "vue";
import { describe, expect, it, vi } from "vitest";

import {
  attachmentAggregateLimitBytes,
  attachmentLimits,
  chatFileSupported,
  attachmentComposerState,
  attachmentQueueState,
  createAttachmentUploadQueue,
  formatAttachmentSize,
  stageAttachments,
  type AttachmentUploadRequest,
  type AttachmentUploadQueueItem,
} from "@/shared/ui/attachment-composer";

function file(
  name: string,
  size: number,
  type = "text/plain",
  lastModified = 1,
): File {
  return { name, size, type, lastModified } as File;
}

function deferred<T>() {
  const { promise, resolve, reject } = createDeferred<T>();
  return { promise, reject, resolve };
}

function required<T>(value: T | undefined): T {
  if (value === undefined) throw new Error("Expected test fixture value");
  return value;
}

async function flushQueue(): Promise<void> {
  await Promise.resolve();
  await nextTick();
}

describe("attachment composer model", () => {
  it.each(["ru", "en"])(
    "различает превышение даже на один байт (%s)",
    (locale) => {
      const limits = attachmentLimits("SESSION_TURN", false);
      const selection = attachmentComposerState(
        attachmentQueueState(
          stageAttachments([], [file("single.xls", limits.bytes + 1)]),
        ),
        [],
        limits,
      );
      expect(selection.overLimit).toBe(true);
      expect(selection.ready).toBe(false);
      expect(
        formatAttachmentSize(selection.totalBytes - limits.bytes, locale),
      ).toMatch(/^1\D/);
    },
  );
  it("принимает оригиналы документов и изображений, отклоняет пустые файлы и неподдерживаемые форматы", () => {
    for (const extension of [
      "PDF",
      "PNG",
      "JPEG",
      "JPG",
      "DOC",
      "DOCX",
      "XLS",
      "XLSX",
      "PPT",
      "PPTX",
      "ODS",
      "ODT",
      "TXT",
      "MD",
      "markdown",
    ]) {
      expect(chatFileSupported(file(`Документ 1.${extension}`, 37))).toBe(true);
    }
    for (const invalid of [
      file("empty.pdf", 0),
      file("invalid.txt", -1),
      file("script.png.exe", 1),
      file("book.xlsm", 15),
      file("archive.zip", 100),
    ]) {
      expect(chatFileSupported(invalid)).toBe(false);
    }
  });

  it.each([
    "RUN_INPUT",
    "WORKFLOW_INPUT",
    "SESSION_TURN",
    "ASSISTANT_MESSAGE",
  ] as const)(
    "для %s допускает 512 МиБ с учётом ранее загруженных файлов",
    (purpose) => {
      const limits = attachmentLimits(purpose, false);
      const uploaded = attachmentQueueState(
        stageAttachments([], [file("data.pdf", 512 * 1024 * 1024 - 25)]),
      );
      const existing = {
        name: "plan.docx",
        ref: "art_1",
        mediaType: "application/octet-stream",
        size: 25,
      };
      expect(
        attachmentComposerState(uploaded, [existing], limits).overLimit,
      ).toBe(false);
      expect(
        attachmentComposerState(uploaded, [{ ...existing, size: 26 }], limits),
      ).toMatchObject({ overLimit: true, ready: false });
    },
  );

  it("для активного хода и первого сообщения применяет один предел размера и отдельно проверяет число файлов", () => {
    const working = attachmentLimits("SESSION_TURN", true);
    expect(working.bytes).toBe(attachmentAggregateLimitBytes);
    const existing = Array.from({ length: 8 }, (_, index) => ({
      name: `notes-${String(index)}.md`,
      ref: `file_${String(index)}`,
      size: attachmentAggregateLimitBytes / 8,
      mediaType: "text/markdown",
    }));
    const queue = attachmentQueueState([]);
    expect(attachmentComposerState(queue, existing, working).ready).toBe(true);
    required(existing[0]).size++;
    expect(attachmentComposerState(queue, existing, working).overLimit).toBe(
      true,
    );
    const small = existing.map((item) => ({ ...item, size: 1 }));
    const added = attachmentQueueState(
      stageAttachments([], [file("another.txt", 1)]),
    );
    expect(attachmentComposerState(added, small, working).overLimit).toBe(true);
    expect(
      attachmentComposerState(
        added,
        small,
        attachmentLimits("SESSION_TURN", false),
      ).overLimit,
    ).toBe(false);
    expect(attachmentLimits("OWNER_GATE_MESSAGE", false).bytes).toBe(
      attachmentAggregateLimitBytes,
    );
  });
  it("объединяет загруженные и выбранные Project-файлы без count-limit", () => {
    const uploaded = attachmentQueueState([
      {
        ...required(stageAttachments([], [file("upload.txt", 5)])[0]),
        artifactRef: "artifact_upload",
        state: "UPLOADED",
      },
    ]);
    const existing = Array.from({ length: 300 }, (_, index) => ({
      ref: `artifact_${String(index)}`,
      name: `existing-${String(index)}.txt`,
      mediaType: "text/plain",
      size: 1,
    }));

    const state = attachmentComposerState(uploaded, existing);

    expect(state.count).toBe(301);
    expect(state.uploadedCount).toBe(301);
    expect(state.references).toHaveLength(301);
    expect(state.ready).toBe(true);
  });

  it("detach сохранённого файла меняет только draft state", () => {
    const base = attachmentQueueState([]);
    const artifact = {
      ref: "artifact_existing",
      name: "existing.txt",
      mediaType: "text/plain",
      size: 10,
    };

    expect(attachmentComposerState(base, [artifact]).references).toEqual([
      "artifact_existing",
    ]);
    expect(attachmentComposerState(base, []).references).toEqual([]);
  });

  it("добавляет произвольное число файлов без count-limit и дедуплицирует browser descriptor", () => {
    const files = Array.from({ length: 256 }, (_, index) =>
      file(`input-${String(index)}.txt`, index + 1, "text/plain", index),
    );

    const staged = stageAttachments([], [...files, files[0] as File]);

    expect(staged).toHaveLength(256);
  });

  it("блокирует очередь только по aggregate 512 MiB", () => {
    const staged = stageAttachments(
      [],
      [
        file("part-a.bin", attachmentAggregateLimitBytes),
        file("part-b.bin", 1),
      ],
    );

    expect(attachmentQueueState(staged)).toMatchObject({
      count: 2,
      overLimit: true,
      ready: false,
    });
  });

  it("учитывает размер уже выбранных сохранённых файлов", () => {
    const staged = stageAttachments([], [file("new.bin", 2)]);

    expect(
      attachmentQueueState(staged, attachmentAggregateLimitBytes - 1),
    ).toMatchObject({ overLimit: true, ready: false });
  });

  it("сохраняет порядок готовых refs и отличает ошибку от загрузки", () => {
    const uploaded = required(stageAttachments([], [file("a.txt", 1)])[0]);
    const failed = required(
      stageAttachments([], [file("b.txt", 2, "text/plain", 2)])[0],
    );
    const items: AttachmentUploadQueueItem[] = [
      {
        ...uploaded,
        state: "UPLOADED",
        artifactRef: "art_a",
      },
      {
        ...failed,
        state: "FAILED",
        error: "upload failed",
      },
    ];

    expect(attachmentQueueState(items)).toMatchObject({
      references: ["art_a"],
      uploadedCount: 1,
      busy: false,
      hasErrors: true,
      ready: false,
    });
  });
});

describe("attachment upload queue", () => {
  it("загружает не более двух файлов одновременно и запускает следующий после завершения", async () => {
    const firstUpload = deferred<{ ref: string }>();
    const secondUpload = deferred<{ ref: string }>();
    const upload = vi
      .fn<
        (
          source: File,
          request: AttachmentUploadRequest,
        ) => Promise<{ ref: string }>
      >()
      .mockReturnValueOnce(firstUpload.promise)
      .mockReturnValueOnce(secondUpload.promise)
      .mockResolvedValueOnce({ ref: "art_c" });
    const queue = createAttachmentUploadQueue({
      upload,
      disabled: () => false,
      formatError: () => "upload failed",
    });

    queue.enqueue([
      file("a.txt", 1),
      file("b.txt", 2, "text/plain", 2),
      file("c.txt", 3, "text/plain", 3),
    ]);
    expect(upload).toHaveBeenCalledTimes(2);

    firstUpload.resolve({ ref: "art_a" });
    await flushQueue();
    expect(upload).toHaveBeenCalledTimes(3);

    secondUpload.resolve({ ref: "art_b" });
    await flushQueue();
    await flushQueue();
    expect(queue.state.value.references).toEqual(["art_a", "art_b", "art_c"]);
    expect(queue.state.value.ready).toBe(true);
  });

  it("для транспортной ошибки повторяет ту же попытку с прежним idempotency key", async () => {
    const upload = vi
      .fn<
        (
          source: File,
          request: AttachmentUploadRequest,
        ) => Promise<{ ref: string }>
      >()
      .mockRejectedValueOnce(new Error("temporary"))
      .mockResolvedValueOnce({ ref: "art_retry" });
    const queue = createAttachmentUploadQueue({
      upload,
      disabled: () => false,
      formatError: () => "Безопасная ошибка загрузки",
    });

    queue.enqueue([file("retry.txt", 10)]);
    await flushQueue();
    expect(queue.items.value[0]).toMatchObject({
      state: "FAILED",
      error: "Безопасная ошибка загрузки",
    });

    const item = required(queue.items.value[0]);
    queue.retry(item.key);
    await flushQueue();
    expect(queue.state.value.references).toEqual(["art_retry"]);
    expect(upload.mock.calls[0]?.[1].idempotencyKey).toBe(
      upload.mock.calls[1]?.[1].idempotencyKey,
    );

    queue.remove(required(queue.items.value[0]).key);
    expect(queue.state.value.references).toEqual([]);
    expect(queue.state.value.ready).toBe(true);
  });

  it("после конечного FAILED создаёт новую попытку загрузки с новым idempotency key", async () => {
    const upload = vi
      .fn<
        (
          source: File,
          request: AttachmentUploadRequest,
        ) => Promise<{ ref: string }>
      >()
      .mockRejectedValueOnce(new Error("terminal scan failure"))
      .mockResolvedValueOnce({ ref: "art_retry" });
    const queue = createAttachmentUploadQueue({
      upload,
      disabled: () => false,
      classifyFailure: () => "TERMINAL_FAILED",
      formatError: () => "Проверка файла завершилась ошибкой",
    });

    queue.enqueue([file("retry.txt", 10)]);
    await flushQueue();
    const firstKey = upload.mock.calls[0]?.[1].idempotencyKey;

    queue.retry(required(queue.items.value[0]).key);
    await flushQueue();

    expect(upload).toHaveBeenCalledTimes(2);
    expect(upload.mock.calls[1]?.[1].idempotencyKey).not.toBe(firstKey);
    expect(queue.state.value.references).toEqual(["art_retry"]);
  });

  it("не позволяет retry для QUARANTINED и требует убрать файл", async () => {
    const upload = vi.fn().mockRejectedValue(new Error("quarantined"));
    const queue = createAttachmentUploadQueue({
      upload,
      disabled: () => false,
      classifyFailure: () => "QUARANTINED",
      formatError: () =>
        "Файл изолирован проверкой безопасности. Удалите его и выберите другой файл.",
    });

    queue.enqueue([file("unsafe.txt", 10)]);
    await flushQueue();
    const item = required(queue.items.value[0]);

    expect(item).toMatchObject({
      state: "QUARANTINED",
      failure: "QUARANTINED",
      error:
        "Файл изолирован проверкой безопасности. Удалите его и выберите другой файл.",
    });
    queue.retry(item.key);
    await flushQueue();
    expect(upload).toHaveBeenCalledTimes(1);
    expect(queue.state.value).toMatchObject({ hasErrors: true, ready: false });

    queue.remove(item.key);
    expect(queue.state.value).toMatchObject({ hasErrors: false, ready: true });
  });

  it("не начинает upload, пока aggregate превышает лимит", () => {
    const upload =
      vi.fn<
        (
          source: File,
          request: AttachmentUploadRequest,
        ) => Promise<{ ref: string }>
      >();
    const queue = createAttachmentUploadQueue({
      upload,
      disabled: () => false,
      formatError: () => "upload failed",
    });

    queue.enqueue([file("too-large.bin", attachmentAggregateLimitBytes + 1)]);

    expect(upload).not.toHaveBeenCalled();
    expect(queue.state.value.overLimit).toBe(true);
  });

  it("прерывает активный upload при remove и игнорирует его позднее завершение", async () => {
    const upload = deferred<{ ref: string }>();
    let request: AttachmentUploadRequest | undefined;
    const queue = createAttachmentUploadQueue({
      upload: (_file, current) => {
        request = current;
        return upload.promise;
      },
      disabled: () => false,
      formatError: () => "upload failed",
    });

    queue.enqueue([file("cancel.txt", 10)]);
    const item = required(queue.items.value[0]);
    expect(request?.signal.aborted).toBe(false);

    queue.remove(item.key);
    expect(request?.signal.aborted).toBe(true);
    expect(queue.items.value).toEqual([]);

    upload.resolve({ ref: "artifact_hidden" });
    await flushQueue();
    expect(queue.state.value.references).toEqual([]);
    expect(queue.state.value.ready).toBe(true);
  });

  it("показывает determinate progress только после реального byte callback", async () => {
    const upload = deferred<{ ref: string }>();
    let request: AttachmentUploadRequest | undefined;
    const queue = createAttachmentUploadQueue({
      upload: (_file, current) => {
        request = current;
        return upload.promise;
      },
      disabled: () => false,
      formatError: () => "upload failed",
    });

    queue.enqueue([file("progress.txt", 10)]);
    expect(queue.items.value[0]?.progress).toBeUndefined();

    request?.onProgress({ loadedBytes: 4, totalBytes: 10 });
    expect(queue.items.value[0]?.progress).toEqual({
      loadedBytes: 4,
      totalBytes: 10,
    });

    upload.resolve({ ref: "artifact_progress" });
    await flushQueue();
    expect(queue.items.value[0]?.progress).toBeUndefined();
  });

  it("не применяет поздний abort старой попытки к повторно добавленному файлу", async () => {
    const firstUpload = deferred<{ ref: string }>();
    const secondUpload = deferred<{ ref: string }>();
    const upload = vi
      .fn<
        (
          source: File,
          request: AttachmentUploadRequest,
        ) => Promise<{ ref: string }>
      >()
      .mockReturnValueOnce(firstUpload.promise)
      .mockReturnValueOnce(secondUpload.promise);
    const queue = createAttachmentUploadQueue({
      upload,
      disabled: () => false,
      formatError: () => "upload failed",
    });
    const source = file("same.txt", 10);

    queue.enqueue([source]);
    queue.remove(required(queue.items.value[0]).key);
    queue.enqueue([source]);
    firstUpload.reject(new DOMException("Aborted", "AbortError"));
    await flushQueue();

    expect(queue.items.value[0]).toMatchObject({ state: "UPLOADING" });
    secondUpload.resolve({ ref: "artifact_replacement" });
    await flushQueue();
    expect(queue.state.value.references).toEqual(["artifact_replacement"]);
  });
});
