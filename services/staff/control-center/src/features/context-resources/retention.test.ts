import { describe, expect, it } from "vitest";
import { memoryContentAvailable, validMemorySpecification } from "./retention";
describe("Memory retention", () => {
  it("закрывает содержимое точно на границе, при redaction и неизвестном сроке", () => {
    const revision = {
      redacted: false,
      retentionUntil: "2026-09-05T01:00:00Z",
    };
    const expiry = Date.parse(revision.retentionUntil);
    expect(memoryContentAvailable(revision, expiry - 1)).toBe(true);
    expect(memoryContentAvailable(revision, expiry)).toBe(false);
    expect(
      memoryContentAvailable({ ...revision, redacted: true }, expiry - 1),
    ).toBe(false);
    expect(
      memoryContentAvailable(
        { ...revision, retentionUntil: "invalid" },
        expiry - 1,
      ),
    ).toBe(false);
  });

  it("допускает только заполненную запись с будущим сроком хранения", () => {
    const now = Date.parse("2026-12-01T10:00:00Z");
    const specification = {
      title: "Заметка",
      summary: "Содержание",
      retentionUntil: "2026-12-02T10:00:00Z",
    };
    expect(validMemorySpecification(specification, now)).toBe(true);
    expect(validMemorySpecification({ ...specification, title: "" }, now)).toBe(
      false,
    );
    expect(
      validMemorySpecification({ ...specification, summary: " " }, now),
    ).toBe(false);
    expect(
      validMemorySpecification(
        { ...specification, retentionUntil: "2026-12-01T10:00:00Z" },
        now,
      ),
    ).toBe(false);
    expect(
      validMemorySpecification(
        { ...specification, retentionUntil: "2027-12-03T10:00:00Z" },
        now,
      ),
    ).toBe(false);
  });

  it("сверяет длину названия в символах и объём содержания в байтах UTF-8", () => {
    const now = Date.parse("2026-12-01T10:00:00Z");
    const specification = {
      title: "🙂".repeat(160),
      summary: "я".repeat(32768),
      retentionUntil: "2026-12-02T10:00:00Z",
    };
    expect(validMemorySpecification(specification, now)).toBe(true);
    expect(
      validMemorySpecification(
        { ...specification, title: specification.title + "я" },
        now,
      ),
    ).toBe(false);
    expect(
      validMemorySpecification(
        { ...specification, summary: specification.summary + "я" },
        now,
      ),
    ).toBe(false);
  });
});
