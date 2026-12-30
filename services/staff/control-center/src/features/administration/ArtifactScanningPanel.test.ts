import { renderToString } from "@vue/server-renderer";
import { createSSRApp, h } from "vue";
import { expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import type { ArtifactScanningSettings } from "@/shared/api/generated/openapi/types.gen";
import { artifactProblemKey } from "@/shared/api/artifact-upload";
import { AppProblem } from "@/shared/api/problem";
import ArtifactScanningPanel from "./ArtifactScanningPanel.vue";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

async function render(settings: ArtifactScanningSettings) {
  const app = createSSRApp({
    render: () => h(ArtifactScanningPanel, { settings }),
  });
  app.use(i18n);
  return renderToString(app);
}

it("различает свежую загрузку и просроченную базу процесса", async () => {
  const html = await render({
    artifactMode: "required",
    scannerStatus: "STALE",
    updaterStatus: "UPDATED",
    signatureVersion: "28126",
    signatureTime: "2026-01-01T10:01:02Z",
    downloadedVersion: "28226",
  });
  for (const part of [
    "старше семи суток",
    "приостановлены",
    "28126",
    "28226",
    "Дождитесь применения",
  ])
    expect(html).toContain(part);
});

it("показывает отказ CDN и предупреждение до блокировки", async () => {
  const html = await render({
    artifactMode: "required",
    scannerStatus: "EXPIRING",
    updaterStatus: "CDN_BLOCKED",
    updateNext: "2026-12-30T12:15:00Z",
  });
  expect(html).toContain("устареет в течение суток");
  expect(html).toContain("CDN ограничила");
  expect(html).toContain("Повтор не раньше");
  expect(html).not.toContain("приостановлены");
});

it("сохраняет причину недоступности при загрузке", () => {
  const problem = new AppProblem({
    code: "ARTIFACT_SCANNER_UNAVAILABLE",
    status: 503,
    kind: "unavailable",
    retryable: false,
  });
  expect(artifactProblemKey(problem)).toBe(
    "serverMessages.ARTIFACT_SCANNER_UNAVAILABLE",
  );
});
