import { renderToString } from "@vue/server-renderer";
import { createSSRApp, defineComponent, ssrContextKey } from "vue";
import { expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import { client } from "@/shared/api/generated/openapi/client.gen";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { initializeRuntimeOwnerFixture } from "@/test-utils/runtime-owner-fixture";
import {
  vulnerabilityImageSnapshotFixture,
  vulnerabilityReportFixture,
} from "@/test-utils/vulnerability-report-fixture";
import RoleImageVulnerabilityReport from "./RoleImageVulnerabilityReport.vue";
import RoleImageEditor from "./RoleImageEditor.vue";
import { useRoleImagesStore } from "./store";
import { loadImageVulnerabilityReport } from "./vulnerability-api";
import { assertCurrentVulnerabilityReport } from "./vulnerability-report";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));
vi.mock("@/shared/api/client", () => ({
  requestSignal: (signal?: AbortSignal) =>
    signal ?? new AbortController().signal,
}));
vi.mock("vue-router", () => ({
  useRoute: () => ({ query: {}, hash: "" }),
  useRouter: () => ({ push: vi.fn() }),
}));

// Моделируется только транспорт API и вспомогательные каталоги. Нажатие,
// ключ повтора, запрос команды, перечитывание и проверка отчёта штатные.
async function requestAndObserve() {
  const report = vulnerabilityReportFixture();
  if (process.env.KODEX_TEST_ADMISSION_PAIR)
    report.report.vulnerabilityEvidenceSha256 =
      process.env.KODEX_TEST_ADMISSION_PAIR;
  const { scope, recipe, build, artifact } =
    vulnerabilityImageSnapshotFixture(report);
  artifact.admissionAttempt = {
    ref: "imgadm_synthetic",
    version: 2,
    number: 1,
    state: "REJECTED",
    artifactRef: artifact.ref,
    decisionRef: "",
    fence: 1,
    admissionReceiptSha256: report.report.priorAdmissionReceiptSha256,
    evidenceManifestDigest: report.report.priorEvidenceManifestDigest,
  };
  initializeRuntimeOwnerFixture(recipe.organizationRef);
  const store = useRoleImagesStore();
  vi.spyOn(store, "loadSupportingCatalogs").mockResolvedValue(undefined);
  const before = {
    ...recipe,
    version: recipe.version - 1,
    nextActions: ["OPEN", "REQUEST_BUILD"],
  };
  const queued = { ...build, version: 1, stage: "QUEUED", progressPercent: 0 };
  const url = "/api/v1/organization/role-image-recipes/" + recipe.ref;
  const requests: string[] = [];
  let state: "initial" | "queued" | "completed" = "initial";
  let foreign = false;
  const old = client.getConfig();
  const csrf = "t".repeat(48);
  vi.stubGlobal("document", { cookie: "__Host-kodex-csrf=" + csrf });
  client.setConfig({
    baseUrl: "https://control.invalid",
    fetch: async (input) => {
      const request = new Request(input);
      const path = new URL(request.url).pathname;
      requests.push(request.method + " " + path);
      if (request.method === "POST" && path === url + "/commands") {
        expect(state).toBe("initial");
        expect(await request.json()).toEqual({ action: "REQUEST_BUILD" });
        expect(request.headers.get("If-Match")).toBe(
          '"' + String(before.version) + '"',
        );
        expect(request.headers.get("X-CSRF-Token")).toBe(csrf);
        expect(request.headers.get("Idempotency-Key")).toBeTruthy();
        state = "queued";
        return Response.json({ recipe, imageBuild: queued, reused: false });
      }
      if (request.method !== "GET") throw new Error("Unexpected command");
      if (path === url + "/revisions") return Response.json({ items: [] });
      if (path === url) {
        if (state === "initial")
          return Response.json({ recipe: before, builds: [] });
        if (state === "queued")
          return Response.json({ recipe, builds: [queued] });
        return Response.json({
          recipe,
          builds: [build],
          promotionCandidate: artifact,
        });
      }
      if (
        path ===
        url + "/artifacts/" + artifact.ref + "/vulnerability-report"
      ) {
        return Response.json(
          foreign
            ? {
                ...report,
                report: { ...report.report, buildRef: "imgbld_other" },
              }
            : report,
        );
      }
      throw new Error("Unexpected read");
    },
  });
  let commands!: { requestBuild: () => Promise<void> };
  const app = createNoopRenderer()
    .createApp(
      defineComponent({
        setup(_, context) {
          commands = (
            RoleImageEditor as unknown as {
              setup: (props: object, ctx: typeof context) => typeof commands;
            }
          ).setup({ organizationScope: scope, recipeRef: recipe.ref }, context);
          return () => null;
        },
      }),
    )
    .use(i18n);
  app.provide(ssrContextKey, {});
  try {
    app.mount({});
    await vi.waitFor(() => expect(store.loadingDetail).toBe(false));
    expect(store.problem).toBeUndefined();
    expect(store.recipes[recipe.ref]).toEqual(before);
    await commands.requestBuild();
    expect(store.problem).toBeUndefined();
    expect(store.builds[recipe.ref]).toEqual([queued]);
    await commands.requestBuild();
    state = "completed";
    await store.loadDetail(scope, recipe.ref);
    expect(store.problem).toBeUndefined();
    expect(store.builds[recipe.ref]).toEqual([build]);
    expect(store.artifacts[recipe.ref]).toEqual(artifact);
    expect(requests.filter((item) => item.startsWith("POST"))).toEqual([
      "POST " + url + "/commands",
    ]);
    const actualRecipe = store.recipes[recipe.ref];
    const actualBuild = store.builds[recipe.ref]?.[0];
    const actualArtifact = store.artifacts[recipe.ref];
    if (!actualRecipe || !actualBuild || !actualArtifact)
      throw new Error("Missing admission readback");
    const snapshot = {
      scope,
      recipe: actualRecipe,
      build: actualBuild,
      artifact: actualArtifact,
    };
    const load = () =>
      loadImageVulnerabilityReport(snapshot, {}, new AbortController().signal);
    foreign = true;
    await expect(load()).rejects.toThrow();
    foreign = false;
    return { snapshot, response: await load() };
  } finally {
    app.unmount();
    client.setConfig(old);
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  }
}

it("показывает счётчики отказа допуска для точной сборки и её отчёта", async () => {
  const {
    snapshot: { recipe, build, artifact },
    response,
  } = await requestAndObserve();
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
  if (process.env.KODEX_TEST_ADMISSION_PAIR) {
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
          admissionAttemptRef: artifact.admissionAttempt?.ref,
          admissionAttempt: artifact.admissionAttempt?.number,
          matchCount: response.report.matchCount,
          uniqueAdvisoryCount: response.report.uniqueAdvisoryCount,
          suppressedMatchCount: response.report.suppressedMatchCount,
          blockingMatchCount,
          unresolvedNoFixMatchCount,
        }),
    );
  }
});
