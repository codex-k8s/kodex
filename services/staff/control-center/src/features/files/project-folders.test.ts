import { describe, expect, it } from "vitest";
import { buildBreadcrumbs, type BreadcrumbLabels } from "@/app/breadcrumbs";
import { projectDirectory, validDirectoryName } from "./vfs-location";
describe("Каталоги файлов проекта", () => {
  const root = "/projects/prj_1010/files";
  it("разрешает только компоненты внутри корня", () => {
    for (const value of [
      "",
      " ",
      "..",
      ".",
      "a/b",
      "a\\b",
      "a:b",
      "a?",
      " a",
      "a ",
      "a\n",
      "ы".repeat(121),
    ])
      expect(validDirectoryName(value)).toBe(false);
    for (const path of [root, root + "/dir:Договоры/dir:2026 № 5"])
      expect(projectDirectory("prj_1010", path)).toBe(true);
    for (const path of [
      root + "/file",
      root + "/dir:..",
      root + "/dir:",
      root + "2",
      root + "/../files",
    ])
      expect(projectDirectory("prj_1010", path)).toBe(false);
    expect(projectDirectory("prj_2020", root)).toBe(false);
  });
  it("сохраняет переход в исходную структуру и кодирует родителя", () => {
    const rows = buildBreadcrumbs(
      {
        routeName: "files",
        project: { ref: "prj_1010", name: "Проект" },
        fileFolder: root + "/dir:А & Б/dir:Счета",
        fileReturn: "/files?view=vfs",
      },
      { projects: "Проекты", files: "Файлы" } as BreadcrumbLabels,
    );
    expect(rows.map((r) => r.label)).toEqual([
      "Проекты",
      "Проект",
      "Файлы",
      "А & Б",
      "Счета",
    ]);
    const url = new URL(rows[3]?.path ?? "", "https://kodex.invalid");
    expect(url.searchParams.get("folder")).toBe(root + "/dir:А & Б");
    expect(url.searchParams.get("vfsReturn")).toBe("/files?view=vfs");
    expect(rows[4]?.path).toBeUndefined();
  });
});
