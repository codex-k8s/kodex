import { describe, expect, it } from "vitest";
import { latestTag } from "./release-tag-selection";

describe("Выбор тега выпуска по правилам check-update select", () => {
  it("сверяет числа без округления и предпочитает финальный выпуск тому же RC", () => {
    const tags = ["v1.0.1", "v2.0.0-rc.10", "v2.0.0-rc.2", "v0.1.0-prealpha.7"];
    expect(latestTag(tags, "stable")).toBe("v1.0.1");
    expect(latestTag(tags, "rc")).toBe("v2.0.0-rc.10");
    expect(latestTag([...tags, "v2.0.0"], "rc")).toBe("v2.0.0");
    expect(
      latestTag(["v1.0.9007199254740992", "v1.0.9007199254740993"], "stable"),
    ).toBe("v1.0.9007199254740993");
  });
  it("отклоняет повторы только среди подходящих тегов и ограничивает размер", () => {
    const tags = ["v2.0.0-rc.2", "v2.0.0-rc.2"];
    expect(latestTag(tags, "stable")).toBeUndefined();
    expect(() => latestTag(tags, "rc")).toThrow("UPDATE_TAG_LIST_REPEATED");
    for (const invalid of [
      {},
      [false],
      ["a".repeat(1025)],
      Array(10001).fill("tag"),
    ])
      expect(() => latestTag(invalid, "stable")).toThrow(
        "UPDATE_TAG_LIST_REJECTED",
      );
  });
});
