import { expect, it } from "vitest";
import { formatFileSize } from "./file-size";

it("локализует размер файла", () => {
  expect(formatFileSize(1536, "en-US")).toBe("1.5 kB");
  expect(formatFileSize(2 * 1024 * 1024, "en-US")).toBe("2 MB");
  expect(formatFileSize(42552, "ru-RU").replace(/\s/gu, " ")).toBe("41,6 кБ");
});
