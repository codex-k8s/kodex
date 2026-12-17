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
  return {
    parentPath,
    name,
    projectRef: folder.projectRef,
    runRef: folder.runRef,
    directory,
    path: parentPath + "/" + (directory ? "dir:" + name : "art_12345"),
    kind: directory ? "DIRECTORY" : "RESULT",
    resourceKind: directory ? "" : "ARTIFACT",
    entityRef: "art_12345",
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
    const body = await resultArchive(folder, new AbortController().signal);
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
    { name: ".." },
    { name: "../файл" },
    { name: "C:файл" },
    { scanState: "QUARANTINED" },
    { nextActions: [] },
    { projectRef: "другой" },
    { runRef: "другой" },
    { parentPath: "/" },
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
});
