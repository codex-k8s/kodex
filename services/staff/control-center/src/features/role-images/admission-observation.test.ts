import { renderToString } from "@vue/server-renderer";
import { createSSRApp } from "vue";
import { expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import {
  vulnerabilityImageSnapshotFixture,
  vulnerabilityReportFixture,
} from "@/test-utils/vulnerability-report-fixture";
import RoleImageVulnerabilityReport from "./RoleImageVulnerabilityReport.vue";
import { assertCurrentVulnerabilityReport } from "./vulnerability-report";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

it("показывает счётчики отказа допуска для точной сборки и её отчёта", async () => {
  const response = vulnerabilityReportFixture();
  const { recipe, build, artifact } =
    vulnerabilityImageSnapshotFixture(response);
  assertCurrentVulnerabilityReport(response, recipe, build, artifact);
  const app = createSSRApp(RoleImageVulnerabilityReport, {
    response,
    query: {},
    loading: false,
    loadingMore: false,
    submitting: false,
    compact: true,
  });
  app.use(i18n);
  const html = await renderToString(app);
  const counters = new Map(
    Array.from(
      html.matchAll(
        /<dt\b[^>]*>([^<]+)<\/dt>\s*<dd\b[^>]*>\s*(\d+)\s*<\/dd>/gu,
      ),
      ([, label, value]) => [label, Number(value)] as const,
    ),
  );
  const blockingMatchCount = counters.get(
    i18n.global.t("imageVulnerabilities.blocking"),
  );
  const unresolvedNoFixMatchCount = counters.get(
    i18n.global.t("imageVulnerabilities.highRiskNoFix"),
  );
  expect(blockingMatchCount).toBe(2);
  expect(unresolvedNoFixMatchCount).toBe(1);
  // Парный тест получает только общие поля синтетического отчёта.
  // Данные предварительного наблюдения в интерфейс не передаются.
  if (process.env.KODEX_TEST_ADMISSION_PAIR === "1") {
    console.info(
      "ADMISSION_PAIR " +
        JSON.stringify({
          recipeRef: recipe.ref,
          recipeGeneration: recipe.generation,
          buildRef: build.ref,
          artifactRef: artifact.ref,
          imageDigest: artifact.manifestDigest,
          vulnerabilityEvidenceSha256: artifact.vulnerabilityEvidenceSha256,
          verdict: artifact.admissionVerdict,
          blockingMatchCount,
          unresolvedNoFixMatchCount,
        }),
    );
  }
});
