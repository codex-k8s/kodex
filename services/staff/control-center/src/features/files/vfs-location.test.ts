import { describe, expect, it } from "vitest";
import {
  parseVfsTrail,
  resultFolderLabel,
  safeVfsReturn,
} from "./vfs-location";

describe("VFS navigation location", () => {
  it("восстанавливает только ограниченный projection trail без authority", () => {
    const trail = [
      { path: "/projects/project_one", name: "Проект" },
      { path: "/projects/project_one/files", name: "Файлы" },
    ];
    expect(parseVfsTrail(JSON.stringify(trail))).toEqual(trail);
    expect(parseVfsTrail('{"path":"/projects/project_one"}')).toEqual([]);
    expect(
      parseVfsTrail(
        JSON.stringify([
          ...trail,
          { path: "/projects/../other", name: "Ошибка" },
        ]),
      ),
    ).toEqual([]);
    expect(parseVfsTrail(JSON.stringify([...trail, trail[0]]))).toEqual([]);
  });
  it("разрешает возврат только в глобальный VFS или файлы текущего проекта", () => {
    const filtered =
      "/projects/one/files?view=vfs&vfsState=DELETED&vfsKinds=SKILL,MEMORY";
    expect(safeVfsReturn(filtered, "one")).toBe(filtered);
    expect(safeVfsReturn("/files?vfsQuery=report", "one")).toBe(
      "/files?vfsQuery=report",
    );
    expect(safeVfsReturn("/projects/one/files", "one")).toBe(
      "/projects/one/files",
    );
    for (const value of [
      "https://external.invalid",
      "//external.invalid/files",
      "/projects/two/files",
      "/files?returnTo=/admin",
      "/files#other",
      "/files?vfsTrail=invalid",
      "/files?vfsState=UNKNOWN",
      "/files?vfsKinds=UNKNOWN",
      "/files?vfsState=ACTIVE&vfsState=DELETED",
      "/\\external.invalid/files",
    ])
      expect(safeVfsReturn(value, "one")).toBeUndefined();
  });
});

it("отличает одноимённые документы в выдаче и не раскрывает служебные сегменты", () => {
  const parent = "/projects/prj_a/runs/run_b/workspace/results";
  for (const name of ["Поиск", "Сайт"])
    expect(resultFolderLabel(parent + "/dir:Сводка №1/dir:" + name)).toBe(
      "Сводка №1 / " + name,
    );
  for (const suffix of ["", "/dir:", "/art_a", "/dir:Обзор/art_b"])
    expect(resultFolderLabel(parent + suffix)).toBe("");
  expect(resultFolderLabel("/projects/prj_a/files/dir:Сайт")).toBe("");
});
