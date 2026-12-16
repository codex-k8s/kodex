import { beforeEach, describe, expect, it, vi } from "vitest";

import type { Artifact, ArtifactRevision } from "./generated/openapi/types.gen";
import {
  assertDocumentUploadAccess,
  readAttachmentDocument,
} from "./attachment-document";

const sdk = vi.hoisted(() => ({
  downloadArtifactRevision: vi.fn(),
  getArtifact: vi.fn(),
  getArtifactRevision: vi.fn(),
  queryEffectiveAccess: vi.fn(),
}));
vi.mock("./generated/openapi/sdk.gen", () => sdk);
vi.mock("./mutation", () => ({ csrfToken: () => "fixture" }));
vi.mock("./client", () => ({ requestSignal: (signal: AbortSignal) => signal }));

const selected: Artifact = {
  ref: "art_fixture",
  currentRevisionRef: "arv_fixture",
  projectRef: "project_fixture",
  version: 1,
  fileName: "чертёж.pdf",
  mediaType: "application/pdf",
  revision: 2,
  sizeBytes: 3,
  digest:
    "sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
  source: "CONTROL_CENTER",
  createdAt: "2026-10-10T00:00:00Z",
  agentBindings: [],
  nextActions: ["DOWNLOAD"],
  previewAvailable: false,
  lifecycleState: "ACTIVE",
  scanState: "CLEAN",
};
const revision: ArtifactRevision = {
  ...selected,
  artifactRef: selected.ref,
  ref: selected.currentRevisionRef,
};
function response(data: unknown) {
  return { data, response: new Response() };
}

describe("Чтение выбранного документа для чата", () => {
  beforeEach(() => {
    vi.resetAllMocks();
    sdk.getArtifact.mockResolvedValue(response(selected));
    sdk.getArtifactRevision.mockResolvedValue(response(revision));
    sdk.downloadArtifactRevision.mockResolvedValue(response(new Blob(["abc"])));
  });
  const read = (
    artifact: Artifact = selected,
    signal = new AbortController().signal,
  ) => readAttachmentDocument(artifact, selected.projectRef, signal);

  it("читает доступную ревизию с DOWNLOAD и проверяет её содержимое", async () => {
    const file = await read();
    expect(file.name).toBe(selected.fileName);
    expect(await file.text()).toBe("abc");
    expect(sdk.downloadArtifactRevision).toHaveBeenCalledWith(
      expect.objectContaining({
        path: {
          artifactRef: selected.ref,
          revisionRef: selected.currentRevisionRef,
        },
        query: { purpose: "DOWNLOAD" },
      }),
    );
  });

  it.each([
    { nextActions: [] },
    { ref: "../invalid" },
    { currentRevisionRef: "../invalid" },
    { projectRef: "foreign" },
    { sizeBytes: 16 * 1024 * 1024 + 1 },
    { scanState: "QUARANTINED" },
    { lifecycleState: "DELETED" },
    { digest: "invalid" },
  ] satisfies Partial<Artifact>[])(
    "не делает запросов для недоступного выбора %j",
    async (patch) => {
      await expect(read({ ...selected, ...patch })).rejects.toThrow();
      expect(sdk.getArtifact).not.toHaveBeenCalled();
      expect(sdk.downloadArtifactRevision).not.toHaveBeenCalled();
    },
  );

  it.each([
    { nextActions: [] },
    { projectRef: "foreign" },
    { version: 2 },
    { currentRevisionRef: "other" },
    { scanState: "FAILED" },
    { sizeBytes: 16 * 1024 * 1024 + 1 },
    { fileName: "changed.pdf" },
    { digest: `sha256:${"f".repeat(64)}` },
  ] satisfies Partial<Artifact>[])(
    "не скачивает при изменении доступа или исходных данных %j",
    async (patch) => {
      sdk.getArtifact.mockResolvedValue(response({ ...selected, ...patch }));
      await expect(read()).rejects.toThrow();
      expect(sdk.getArtifactRevision).not.toHaveBeenCalled();
      expect(sdk.downloadArtifactRevision).not.toHaveBeenCalled();
    },
  );

  it.each([
    { ref: "foreign" },
    { artifactRef: "foreign" },
    { sizeBytes: 16 * 1024 * 1024 + 1 },
    { revision: 3 },
    { mediaType: "text/plain" },
    { scanState: "PENDING" },
    { digest: `sha256:${"b".repeat(64)}` },
  ])("не скачивает подменённую ревизию %j", async (patch) => {
    sdk.getArtifactRevision.mockResolvedValue(
      response({ ...revision, ...patch }),
    );
    await expect(read()).rejects.toThrow();
    expect(sdk.downloadArtifactRevision).not.toHaveBeenCalled();
  });

  it.each(["wrong-size", "bad"])(
    "отклоняет ответ с другим размером или SHA-256",
    async (content) => {
      sdk.downloadArtifactRevision.mockResolvedValue(
        response(new Blob([content])),
      );
      await expect(read()).rejects.toThrow();
    },
  );

  it("отмена во время проверки ревизии останавливает скачивание", async () => {
    const controller = new AbortController();
    sdk.getArtifactRevision.mockImplementation(() => {
      controller.abort();
      return Promise.resolve(response(revision));
    });
    await expect(read(selected, controller.signal)).rejects.toThrow();
    expect(sdk.downloadArtifactRevision).not.toHaveBeenCalled();
  });
});

describe("Подтверждение права загрузки документа", () => {
  const permissionKey = "artifact.upload";
  const target = { kind: "PROJECT", projectRef: selected.projectRef };
  it.each(
    [
      [],
      [{ permissionKey, target, decision: "DENIED" }],
      [{ permissionKey: "artifact.read", target, decision: "ALLOWED" }],
      [
        {
          permissionKey,
          target: { kind: "ORGANIZATION" },
          decision: "ALLOWED",
        },
      ],
      [
        {
          permissionKey,
          target: { ...target, projectRef: "foreign" },
          decision: "ALLOWED",
        },
      ],
      [
        {
          permissionKey,
          target: { ...target, resourceRef: "other" },
          decision: "ALLOWED",
        },
      ],
      Array(2).fill({
        permissionKey,
        target,
        decision: "ALLOWED",
      }) as unknown[],
    ].map((items) => ({ items })),
  )(
    "отклоняет чужое, неоднозначное или отрицательное решение %j",
    async (page) => {
      sdk.queryEffectiveAccess.mockResolvedValue(response(page));
      await expect(
        assertDocumentUploadAccess(
          selected.projectRef,
          new AbortController().signal,
        ),
      ).rejects.toThrow();
    },
  );
});
