import { createHash } from "node:crypto";
import { renderToString } from "@vue/server-renderer";
import { createSSRApp } from "vue";
import { describe, expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import WorkspaceCatalogEditor from "./WorkspaceCatalogEditor.vue";
import {
  catalogDownload,
  workspaceCatalog,
  type PackageLine,
} from "./workspace-catalog";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));
const pip: PackageLine = {
  manager: "pip",
  name: "Test_Wheel-1.0.0-py3-none-any.whl",
  version: "",
  sha256: "a".repeat(64),
};
const npm: PackageLine = {
  manager: "npm",
  name: "@team/demo",
  version: "1.2.3",
  sha256: "b".repeat(64),
};

describe("Каталог пакетов для изолированной сборки", () => {
  it("закрепляет точные байты загрузки, без полей формы и профиля", async () => {
    const source = { ...pip, id: 1 };
    const result = workspaceCatalog([npm, source]);
    if (!result.text) throw new Error("Missing catalog");
    expect(JSON.parse(result.text)).toEqual({
      pip: [{ wheel: pip.name, sha256: pip.sha256 }],
      npm: [{ name: npm.name, version: npm.version, sha256: npm.sha256 }],
    });
    const { hash, file } = await catalogDownload(result.text);
    const bytes = await file.text();
    expect(bytes).toBe(result.text);
    expect(hash).toBe(createHash("sha256").update(bytes).digest("hex"));
    const changed = workspaceCatalog([pip]);
    if (!changed.text) throw new Error("Missing modified catalog");
    expect(changed.text).not.toContain(npm.name);
    expect((await catalogDownload(changed.text)).hash).not.toBe(hash);
  });
  it.each([
    [[], "size"],
    [Array.from({ length: 513 }, () => pip), "size"],
    [[pip, { ...pip, name: "test.wheel-2.0.0-py3-none-any.whl" }], "duplicate"],
    [[npm, { ...npm, sha256: pip.sha256, version: "2.0.0" }], "duplicate"],
    [[npm, { ...npm, name: "other" }], "archive"],
    [[{ ...pip, name: "../test-1.0.0-py3-none-any.whl" }], "wheel"],
    [[{ ...npm, version: "^1.0.0" }], "npm"],
    [[{ ...npm, name: "https://example.invalid" }], "npm"],
    [[{ ...pip, sha256: "f".repeat(63) }], "hash"],
    [[{ ...npm, sha256: "A".repeat(64) }], "hash"],
  ] as const)("отказывает при неверном составе %#", (lines, reason) => {
    const result = workspaceCatalog(lines);
    expect(result.error).toBe(reason);
    expect(result.text).toBeUndefined();
  });
  it("объясняет внешний допуск и исключает ввод профиля зеркала", async () => {
    const app = createSSRApp(WorkspaceCatalogEditor);
    app.use(i18n);
    const html = await renderToString(app);
    for (const text of [
      "Добавить wheel для pip",
      "Скачать catalog.json",
      "tools/dev/workspace_packages.py",
      "context.tar",
      "pins.json",
      "0600",
      "0700",
    ]) {
      expect(html).toContain(text);
    }
    expect(html).not.toContain("<input");
    expect(html).not.toContain("href=");
  });
});
