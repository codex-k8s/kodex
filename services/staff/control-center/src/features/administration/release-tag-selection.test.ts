import { describe, expect, it } from "vitest";
import {
  isNewerRelease,
  releaseVersion,
} from "@/shared/lib/release-update-tag";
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
  it("сравнивает все стадии и выбирает beta только вручную", () => {
    const tags = [
      "v0.1.0-prealpha.11",
      "v0.1.0-beta.1",
      "v0.1.0-beta.2",
      "v0.1.0-beta.10",
      "v0.1.0-rc.1",
      "v0.1.0",
      "v0.1.1-prealpha.1",
    ];
    for (const [i, left] of tags.entries())
      for (const [j, right] of tags.entries()) {
        const a = releaseVersion(left),
          b = releaseVersion(right);
        if (!a || !b) throw Error("Ordered release expected");
        expect(isNewerRelease(a, b)).toBe(i > j);
      }
    for (const channel of ["stable", "rc"] as const)
      expect(latestTag(tags.slice(0, 4), channel)).toBeUndefined();
    expect(latestTag(tags, "rc")).toBe("v0.1.0");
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
