import { createHash } from "node:crypto";
import { describe, expect, it, vi } from "vitest";
import { unzipSync } from "fflate";
import type {
  Artifact,
  VfsNode,
} from "@/shared/api/generated/openapi/types.gen";
import { groupResultFolders, resultFolder } from "./result-folder";
import { chatFileFolders } from "./chat-file-location";
import { resultArchive } from "./result-archive";
import { loadVfsPage } from "./vfs";
import { downloadArtifactRevision } from "@/shared/api/generated/openapi/sdk.gen";

vi.mock("./vfs", () => ({ loadVfsPage: vi.fn() }));
vi.mock("@/shared/api/generated/openapi/sdk.gen", () => ({
  downloadArtifactRevision: vi.fn(),
}));
vi.mock("@/shared/api/problem", () => ({ unwrap: (v: unknown) => v }));
vi.mock("@/shared/api/client", () => ({
  requestSignal: (s: AbortSignal) => s,
}));

const source = {
  projectRef: "prj_12345",
  runRef: "run_12345",
  source: "AGENT_RESULT",
  folderPath: "Ответ #1/Листы",
  scanState: "CLEAN",
  lifecycleState: "ACTIVE",
} as Artifact;
const root = resultFolder(source);
if (!root) throw new Error("Missing test folder");
const folder = root;
const page = vi.mocked(loadVfsPage);
const download = vi.mocked(downloadArtifactRevision);
function node(parentPath: string, name: string, directory = false): VfsNode {
  const first = parentPath.endsWith("Листы");
  const entityRef = first ? "art_12345" : "art_12346";
  const digest =
    "sha256:" +
    createHash("sha256")
      .update(first ? new Uint8Array([0, 255]) : "42")
      .digest("hex");
  return {
    parentPath,
    name,
    projectRef: folder.projectRef,
    runRef: folder.runRef,
    directory,
    path: parentPath + "/" + (directory ? "dir:" + name : entityRef),
    kind: directory ? "DIRECTORY" : "RESULT",
    resourceKind: directory ? "" : "ARTIFACT",
    entityRef,
    digest,
    revisionRef: parentPath.endsWith("Листы") ? "arv_1" : "arv_2",
    scanState: "CLEAN",
    nextActions: ["DOWNLOAD"],
    sizeBytes: 2,
    lifecycleState: "ACTIVE",
  } as VfsNode;
}
describe("Выдача каталога из чата", () => {
  it("объединяет только результаты одной работы, сохраняет ошибки, исходные имена и путь", () => {
    const items = [
      source,
      { ...source, folderPath: "Ответ #1/Документы" },
      { ...source, runRef: "run_12346" },
      { ...source, scanState: "QUARANTINED" },
      { ...source, folderPath: "../Листы" },
    ].map((artifact) => ({ artifact: artifact as Artifact }));
    const groups = groupResultFolders(items);
    expect([...groups.values()].map((v) => v?.runRef ?? null)).toEqual([
      "run_12345",
      null,
      "run_12346",
    ]);
    expect(chatFileFolders(source, "Проект", "Работа").at(-1)).toEqual({
      path: folder.path + "/dir:Листы",
      name: "Листы",
    });
  });
  it("обходит страницы и включает обе версии одноимённых файлов без перекодирования", async () => {
    page.mockReset().mockImplementation(({ path, pageToken }) =>
      Promise.resolve(
        path === folder.path
          ? {
              items: [node(path, pageToken ? "Документы" : "Листы", true)],
              nextPageToken: pageToken ? "" : "next",
              total: 2,
            }
          : { items: [node(path, "result.md")], nextPageToken: "", total: 1 },
      ),
    );
    download
      .mockReset()
      .mockResolvedValueOnce({
        data: new Blob([new Uint8Array([0, 255])]),
      } as never)
      .mockResolvedValueOnce({ data: new Blob(["42"]) } as never);
    const { body, verify } = await resultArchive(
      folder,
      new AbortController().signal,
    );
    await verify(new AbortController().signal);
    expect(download.mock.calls.map(([r]) => r.path.revisionRef)).toEqual([
      "arv_1",
      "arv_2",
    ]);
    expect(unzipSync(new Uint8Array(await body.arrayBuffer()))).toEqual({
      "Ответ #1/Листы/result.md": new Uint8Array([0, 255]),
      "Ответ #1/Документы/result.md": new Uint8Array([52, 50]),
    });
  });
  it.each([
    { revisionRef: "arv_changed" },
    { name: "changed.txt" },
    { digest: "sha256:" + "f".repeat(64) },
    { scanState: "QUARANTINED" as const },
    { nextActions: [] },
  ])(
    "не отдаёт готовый архив при изменении доступа или версии %j",
    async (change) => {
      const file = node(folder.path, "Отчёт.txt");
      page
        .mockReset()
        .mockResolvedValue({ items: [file], total: 1, nextPageToken: "" });
      download
        .mockReset()
        .mockResolvedValueOnce({ data: new Blob(["42"]) } as never);
      const signal = new AbortController().signal;
      const archive = await resultArchive(folder, signal);
      page.mockResolvedValue({
        items: [{ ...file, ...change }],
        total: 1,
        nextPageToken: "",
      });
      await expect(archive.verify(signal)).rejects.toThrow();
      expect(download).toHaveBeenCalledTimes(1);
    },
  );
  it.each([
    { name: ".." },
    { name: "../файл" },
    { name: "C:файл" },
    { scanState: "QUARANTINED" },
    { nextActions: [] },
    { projectRef: "другой" },
    { runRef: "другой" },
    { ...node(folder.path, "Отчёты", true), runRef: "другой" },
    { parentPath: "/" },
    { path: folder.path + "/art_other" },
    { entityRef: ".." },
    { revisionRef: "../other" },
    { digest: "" },
  ])("отказывает без скачивания при %o", async (patch) => {
    download.mockReset();
    page.mockReset().mockResolvedValue({
      items: [{ ...node(folder.path, "итог"), ...patch } as VfsNode],
      total: 1,
      nextPageToken: "",
    });
    await expect(
      resultArchive(folder, new AbortController().signal),
    ).rejects.toThrow();
    expect(download).not.toHaveBeenCalled();
  });

  it.each(["43", "4"])(
    "отклоняет подмену содержимого или размера %s",
    async (bytes) => {
      page.mockReset().mockResolvedValue({
        items: [node(folder.path, "итог")],
        total: 1,
        nextPageToken: "",
      });
      download
        .mockReset()
        .mockResolvedValue({ data: new Blob([bytes]) } as never);
      await expect(
        resultArchive(folder, new AbortController().signal),
      ).rejects.toThrow(/revision (digest|size)/);
    },
  );
  it.each(["removed", "renamed", "revoked", "cancelled", "failed", "cursor"])(
    "не отдаёт частичный ZIP при изменении следующей страницы %s",
    async (mode) => {
      const controller = new AbortController();
      const first = node(folder.path, "итог.md");
      const second = {
        ...first,
        name: "второй.md",
        entityRef: "art_12347",
        path: folder.path + "/art_12347",
        revisionRef: "arv_3",
      };
      page
        .mockReset()
        .mockResolvedValueOnce({
          items: [first],
          total: 2,
          nextPageToken: "next",
        })
        .mockResolvedValueOnce({
          items:
            mode === "removed"
              ? []
              : [
                  mode === "renamed"
                    ? { ...first, name: "новый.md" }
                    : mode === "revoked"
                      ? { ...second, nextActions: [] }
                      : second,
                ],
          total: mode === "removed" ? 1 : 2,
          nextPageToken: mode === "cursor" ? "next" : "",
        });
      download
        .mockReset()
        .mockResolvedValueOnce({ data: new Blob(["42"]) } as never)
        .mockImplementationOnce(() => {
          if (mode === "cancelled") controller.abort();
          if (mode === "failed") throw new Error("Download failed");
          return Promise.resolve({ data: new Blob(["42"]) } as never);
        });
      await expect(resultArchive(folder, controller.signal)).rejects.toThrow(
        mode === "cursor" ? "Repeated result cursor" : undefined,
      );
      expect(download).toHaveBeenCalledTimes(
        ["cancelled", "failed", "cursor"].includes(mode) ? 2 : 1,
      );
    },
  );
});
