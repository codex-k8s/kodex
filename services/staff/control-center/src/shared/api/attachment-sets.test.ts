import { beforeEach, describe, expect, it, vi } from "vitest";

import type {
  Artifact,
  AttachmentSet,
} from "@/shared/api/generated/openapi/types.gen";

interface OrganizationUploadOptions {
  body: Blob | File;
  headers: Record<string, string>;
  signal?: AbortSignal;
}

interface AttachmentMutationOptions {
  headers: Record<string, string>;
}

const createProjectDraftMock = vi.hoisted(() => vi.fn());
const createOrganizationDraftMock = vi.hoisted(() => vi.fn());
const uploadProjectArtifactMock = vi.hoisted(() =>
  vi.fn<(options: OrganizationUploadOptions) => Promise<{ data: Artifact }>>(),
);
const uploadOrganizationArtifactMock = vi.hoisted(() =>
  vi.fn<(options: OrganizationUploadOptions) => Promise<{ data: Artifact }>>(),
);
const mutationMock = vi.hoisted(() => vi.fn());
const retryingMutationMock = vi.hoisted(() => vi.fn());
const addItemsMock = vi.hoisted(() =>
  vi.fn<
    (options: AttachmentMutationOptions) => Promise<{ data: AttachmentSet }>
  >(),
);
const removeItemsMock = vi.hoisted(() => vi.fn());
const finalizeDraftMock = vi.hoisted(() => vi.fn());
const getSetMock = vi.hoisted(() => vi.fn());

vi.mock("@/shared/api/generated/openapi/sdk.gen", () => ({
  addAttachmentSetItems: addItemsMock,
  createAttachmentSetDraft: createProjectDraftMock,
  createOrganizationAttachmentSetDraft: createOrganizationDraftMock,
  finalizeAttachmentSet: finalizeDraftMock,
  getArtifact: vi.fn(),
  getAttachmentSet: getSetMock,
  removeAttachmentSetItems: removeItemsMock,
  uploadArtifact: uploadProjectArtifactMock,
  uploadOrganizationArtifact: uploadOrganizationArtifactMock,
}));
vi.mock("@/shared/api/client", () => ({
  requestSignal: (signal?: AbortSignal) =>
    signal ?? new AbortController().signal,
}));
vi.mock("@/shared/api/mutation", () => ({
  mutate: mutationMock,
  mutateWithRetry: retryingMutationMock,
}));

async function invokeMutation(
  request: (headers: Record<string, string>) => Promise<{ data: unknown }>,
  _version?: number,
  idempotencyKey = "idem_test",
): Promise<{ data: unknown }> {
  return request({
    "Idempotency-Key": idempotencyKey,
    "X-CSRF-Token": "csrf_test",
    "If-Match": '"1"',
  });
}

import {
  AttachmentTerminalScanError,
  addAttachmentItems,
  createAttachmentDraft,
  finalizeAttachmentDraft,
  readAttachmentSet,
  removeAttachmentItems,
  uploadCleanAttachmentArtifact,
  waitForCleanAttachmentArtifact,
} from "@/shared/api/attachment-sets";

function attachmentSet(purpose: AttachmentSet["purpose"]): AttachmentSet {
  return {
    ref: "aset_revision_1",
    familyRef: "aset_family_1",
    revision: 1,
    version: 1,
    state: "DRAFT",
    purpose,
    source: "CONTROL_CENTER",
    itemCount: 0,
    totalSizeBytes: 0,
    items: [],
    createdAt: "2026-08-30T07:00:00Z",
    superseded: false,
  };
}

function artifact(): Artifact {
  return {
    ref: "artifact_organization",
    currentRevisionRef: "arv_fixture_organization",
    version: 1,
    fileName: "context.txt",
    mediaType: "text/plain",
    sizeBytes: 7,
    digest: "sha256:test",
    scanState: "CLEAN",
    lifecycleState: "ACTIVE",
    source: "CONTROL_CENTER",
    revision: 1,
    agentBindings: [],
    previewAvailable: true,
    createdAt: "2026-08-30T07:00:00Z",
    nextActions: ["DOWNLOAD"],
  };
}

describe("Постраничное чтение набора вложений", () => {
  beforeEach(() => {
    getSetMock.mockReset();
  });
  function page(
    start: number,
    end: number,
    nextPageToken?: string,
    overrides: Partial<AttachmentSet> = {},
  ) {
    return {
      response: new Response(),
      data: {
        nextPageToken,
        attachmentSet: {
          ...attachmentSet("RUN_INPUT"),
          state: "FINALIZED",
          projectRef: "project_1",
          manifestDigest: "a".repeat(64),
          itemCount: 205,
          totalSizeBytes: 205,
          items: Array.from({ length: end - start + 1 }, (_, i) => ({
            artifactRef: "file_" + String(start + i),
            position: start + i,
            sizeBytes: 1,
          })),
          ...overrides,
        },
      },
    };
  }
  it("читает все страницы одного набора без перенумерации и передачи нового сигнала", async () => {
    const controller = new AbortController();
    getSetMock
      .mockResolvedValueOnce(page(1, 100, "second"))
      .mockResolvedValueOnce(page(101, 200, "third"))
      .mockResolvedValueOnce(page(201, 205));
    const result = await readAttachmentSet(
      "aset_revision_1",
      controller.signal,
    );
    expect(result.items.map((item) => item.position)).toEqual(
      Array.from({ length: 205 }, (_, i) => i + 1),
    );
    expect(getSetMock).toHaveBeenCalledTimes(3);
    expect(getSetMock).toHaveBeenNthCalledWith(3, {
      path: { attachmentSetRef: "aset_revision_1" },
      query: { pageSize: 100, pageToken: "third" },
      signal: controller.signal,
    });
  });
  it.each([
    ["преждевременный конец", page(101, 200)],
    ["пропуск", page(102, 201, "third")],
    ["повтор позиции", page(100, 199, "third")],
    ["повтор курсора", page(101, 200, "second")],
    ["чужая область", page(101, 200, "third", { projectRef: "other" })],
    ["другая версия", page(101, 200, "third", { version: 2 })],
    ["другой набор", page(101, 200, "third", { ref: "other" })],
    [
      "подмена состава",
      page(101, 200, "third", { manifestDigest: "b".repeat(64) }),
    ],
  ] as const)("отклоняет весь набор при ошибке «%s»", async (_, invalid) => {
    getSetMock
      .mockResolvedValueOnce(page(1, 100, "second"))
      .mockResolvedValueOnce(invalid);
    await expect(readAttachmentSet("aset_revision_1")).rejects.toThrow();
    expect(getSetMock).toHaveBeenCalledTimes(2);
  });
  it("отмена первой страницы не запускает вторую", async () => {
    const controller = new AbortController();
    getSetMock.mockResolvedValueOnce(page(1, 100, "second"));
    const pending = readAttachmentSet("aset_revision_1", controller.signal);
    controller.abort();
    await expect(pending).rejects.toThrow();
    expect(getSetMock).toHaveBeenCalledOnce();
  });
});

describe("AttachmentSet endpoint routing", () => {
  beforeEach(() => {
    createProjectDraftMock.mockReset();
    createOrganizationDraftMock.mockReset();
    uploadProjectArtifactMock.mockReset();
    uploadOrganizationArtifactMock.mockReset();
    mutationMock.mockReset().mockImplementation(invokeMutation);
    retryingMutationMock.mockReset().mockImplementation(invokeMutation);
    addItemsMock.mockReset();
    removeItemsMock.mockReset();
    finalizeDraftMock.mockReset();
  });

  it("создаёт organization draft только для глобального assistant", async () => {
    createOrganizationDraftMock.mockResolvedValue({
      data: attachmentSet("ASSISTANT_MESSAGE"),
    });

    await expect(
      createAttachmentDraft(undefined, "ASSISTANT_MESSAGE"),
    ).resolves.toMatchObject({ purpose: "ASSISTANT_MESSAGE" });

    expect(createOrganizationDraftMock).toHaveBeenCalledWith(
      expect.objectContaining({
        body: { purpose: "ASSISTANT_MESSAGE" },
      }),
    );
    expect(createProjectDraftMock).not.toHaveBeenCalled();
  });

  it("сохраняет project endpoint и закрыто отклоняет другой purpose без Project", async () => {
    createProjectDraftMock.mockResolvedValue({
      data: attachmentSet("RUN_INPUT"),
    });

    await createAttachmentDraft("project_1", "RUN_INPUT");

    expect(createProjectDraftMock).toHaveBeenCalledWith(
      expect.objectContaining({
        path: { projectRef: "project_1" },
        body: { purpose: "RUN_INPUT" },
      }),
    );
    await expect(createAttachmentDraft(undefined, "RUN_INPUT")).rejects.toThrow(
      "AttachmentSet purpose requires a Project context",
    );
    expect(createOrganizationDraftMock).not.toHaveBeenCalled();
    expect(retryingMutationMock).toHaveBeenCalledTimes(1);
    expect(mutationMock).not.toHaveBeenCalled();
  });

  it("загружает файл глобального assistant через organization endpoint", async () => {
    uploadOrganizationArtifactMock.mockResolvedValue({ data: artifact() });
    const file = new File(["context"], "context.txt", {
      type: "text/plain",
    });
    const onProgress = vi.fn();
    const onScanning = vi.fn();

    await expect(
      uploadCleanAttachmentArtifact(undefined, "ASSISTANT_MESSAGE", file, {
        idempotencyKey: "stable-upload-key",
        signal: new AbortController().signal,
        onProgress,
        onScanning,
      }),
    ).resolves.toMatchObject({ ref: "artifact_organization" });

    const uploadOptions = uploadOrganizationArtifactMock.mock.calls[0]?.[0];
    expect(uploadOptions?.body).toBe(file);
    expect(uploadOptions?.headers["Idempotency-Key"]).toBe("stable-upload-key");
    expect(uploadOptions?.headers["X-File-Name"]).toBe("context.txt");
    expect(uploadOptions?.headers["Content-Type"]).toBe("text/plain");
    expect(uploadProjectArtifactMock).not.toHaveBeenCalled();
    expect(mutationMock).toHaveBeenCalledTimes(1);
    expect(retryingMutationMock).not.toHaveBeenCalled();
    expect(onProgress).toHaveBeenCalledWith({
      loadedBytes: 7,
      totalBytes: 7,
    });
    expect(onScanning).not.toHaveBeenCalled();
  });

  it.each([
    [413, "PAYLOAD_TOO_LARGE", "FILE_SIZE_LIMIT_EXCEEDED"],
    [413, "FILE_SIZE_LIMIT_EXCEEDED", "FILE_SIZE_LIMIT_EXCEEDED"],
    [504, "UNKNOWN", "ARTIFACT_UPLOAD_TIMEOUT"],
  ] as const)(
    "преобразует ошибку загрузки %s %s без повтора",
    async (status, code, expected) => {
      uploadProjectArtifactMock.mockRejectedValue({ status, code });
      await expect(
        uploadCleanAttachmentArtifact(
          "project_1",
          "RUN_INPUT",
          new File(["pdf"], "plan.pdf"),
          {
            idempotencyKey: "stable-upload-key",
            signal: new AbortController().signal,
            onProgress: vi.fn(),
            onScanning: vi.fn(),
          },
        ),
      ).rejects.toMatchObject({
        status,
        code: expected,
        retryable: status !== 413,
      });
      expect(uploadProjectArtifactMock).toHaveBeenCalledOnce();
    },
  );

  it.each([
    ["Скан.png", "image/png"],
    ["Скан.jpg", "image/jpeg"],
    ["Скан.pdf", "application/pdf"],
    ["План.doc", "application/msword"],
    [
      "План.docx",
      "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
    ],
    ["Цены.xls", "application/vnd.ms-excel"],
    [
      "Цены.xlsx",
      "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
    ],
    ["Отчёт.ppt", "application/vnd.ms-powerpoint"],
    [
      "Отчёт.pptx",
      "application/vnd.openxmlformats-officedocument.presentationml.presentation",
    ],
    ["Расчёт.ods", "application/vnd.oasis.opendocument.spreadsheet"],
    ["Письмо.odt", "application/vnd.oasis.opendocument.text"],
    ["Текст.txt", "text/plain"],
    ["План.md", "text/markdown"],
    ["Без MIME.pdf", ""],
  ])(
    "передаёт оригинал %s без преобразования имени, тела и MIME",
    async (name, type) => {
      uploadProjectArtifactMock.mockResolvedValue({ data: artifact() });
      const file = new File([new Uint8Array([0, 240, 255, 1])], name, { type });
      await uploadCleanAttachmentArtifact("project_1", "RUN_INPUT", file, {
        idempotencyKey: "upload",
        signal: new AbortController().signal,
        onProgress: vi.fn(),
        onScanning: vi.fn(),
      });
      const request = uploadProjectArtifactMock.mock.calls[0]?.[0];
      expect(request?.body).toBe(file);
      expect(request?.headers["Content-Type"]).toBe(
        type || "application/octet-stream",
      );
      const header = request?.headers["X-File-Name"] ?? "";
      expect(
        new TextDecoder().decode(
          Uint8Array.from(header, (byte: string) => byte.charCodeAt(0)),
        ),
      ).toBe(name);
    },
  );
  it("передаёт кириллицу в заголовке без потери байтов и отклоняет перенос строки", async () => {
    uploadProjectArtifactMock.mockResolvedValue({ data: artifact() });
    const request = {
      idempotencyKey: "upload-ru",
      signal: new AbortController().signal,
      onProgress: vi.fn(),
      onScanning: vi.fn(),
    };
    const file = new File(["test"], "Сводка-декабрь.txt");
    await uploadCleanAttachmentArtifact(
      "project_1",
      "RUN_INPUT",
      file,
      request,
    );
    const header =
      uploadProjectArtifactMock.mock.calls[0]?.[0].headers["X-File-Name"] ?? "";
    expect(new Headers({ "X-File-Name": header }).get("X-File-Name")).toBe(
      header,
    );
    expect(
      new TextDecoder().decode(
        Uint8Array.from(header, (c: string) => c.charCodeAt(0)),
      ),
    ).toBe(file.name);
    await expect(
      uploadCleanAttachmentArtifact(
        "project_1",
        "RUN_INPUT",
        new File([], "bad\nname.txt"),
        request,
      ),
    ).rejects.toThrow("unsupported characters");
    expect(uploadProjectArtifactMock).toHaveBeenCalledTimes(1);
  });

  it("выполняет create/add/remove/finalize через bounded retry primitive", async () => {
    const draft = attachmentSet("RUN_INPUT");
    createProjectDraftMock.mockResolvedValue({ data: draft });
    addItemsMock.mockResolvedValue({ data: { ...draft, version: 2 } });
    removeItemsMock.mockResolvedValue({ data: { ...draft, version: 2 } });
    finalizeDraftMock.mockResolvedValue({
      data: { ...draft, version: 2, state: "FINALIZED" },
    });

    await createAttachmentDraft("project_1", "RUN_INPUT");
    await addAttachmentItems(draft, ["artifact_1"], 0);
    await removeAttachmentItems(draft, ["artifact_1"]);
    await finalizeAttachmentDraft(draft);

    expect(retryingMutationMock).toHaveBeenCalledTimes(4);
    expect(mutationMock).not.toHaveBeenCalled();
    const addOptions = addItemsMock.mock.calls[0]?.[0];
    expect(addOptions?.headers["Idempotency-Key"]).toBe("idem_test");
    expect(addOptions?.headers["If-Match"]).toBe('"1"');
  });

  it.each(["FAILED", "QUARANTINED"] as const)(
    "возвращает типизированный конечный результат сканирования %s",
    async (scanState) => {
      const terminal = { ...artifact(), scanState };

      await expect(
        waitForCleanAttachmentArtifact(terminal, new AbortController().signal),
      ).rejects.toEqual(
        expect.objectContaining<Partial<AttachmentTerminalScanError>>({
          name: "AttachmentTerminalScanError",
          scanState,
        }),
      );
    },
  );
});
