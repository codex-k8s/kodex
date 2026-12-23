import { describe, expect, it } from "vitest";
import { archiveKey, archiveRecords } from "./archive";

describe("Личный архив дерева", () => {
  it("разделяет владельцев, проекты и сотрудников", () => {
    expect(archiveKey("u1", "p1")).not.toBe(archiveKey("u2", "p1"));
    expect(archiveKey("u1", "p1")).not.toBe(archiveKey("u1", "p2"));
    expect(archiveKey("", "p1")).toBe("");
  });
  it("сверяет последнее исполнение, повреждённая настройка не скрывает историю", () => {
    const entries = archiveRecords(
      '[["run_a","run_latest"],["run_b"],[false,12]]',
    );
    expect([...entries]).toEqual([["run_a", "run_latest"]]);
    expect(entries.get("run_a")).not.toBe("run_next");
    expect(archiveRecords("{").size).toBe(0);
  });
});
