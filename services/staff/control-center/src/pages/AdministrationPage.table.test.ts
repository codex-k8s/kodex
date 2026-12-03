import { readFileSync } from "node:fs";

import { describe, expect, it } from "vitest";

const source = readFileSync(
  new URL("./AdministrationPage.vue", import.meta.url),
  "utf8",
);

describe("Административные реестры", () => {
  it("показывает диагностику таблицей и оставляет оформление в администрировании", () => {
    expect(source).not.toContain("administration-table--environments");
    expect(source).toContain("administration-table--incidents");
    expect(source).toContain("<BrandingPanel />");
    expect(source).not.toContain("administration.profile");
    expect(source).not.toContain("INTEGRATION_DEFINITION");
    expect(source).toContain('class="metric-grid"');
    expect(source).not.toContain('class="entity-list"');
  });
});
