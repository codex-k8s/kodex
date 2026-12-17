import { captureSetupState } from "@/test-utils/setup-harness";
import { describe, expect, it, vi } from "vitest";
import { createSSRApp, h, type ComputedRef, type Ref } from "vue";
import { renderToString } from "@vue/server-renderer";
import { createI18n } from "vue-i18n";
import Preview from "./GitSourcePreview.vue";
import Panel from "./GitSourcePanel.vue";

const preview = {
  ref: "mcswork_candidate",
  commitSha: "a".repeat(40),
  rawContentSha256: "b".repeat(64),
  canonicalContentSha256: "c".repeat(64),
  packageKey: "openapi-mcp",
  packageVersion: "1.0.0",
  requiredConfigurationFields: ["base_url"],
  operations: [
    {
      key: "op.test",
      risk: "WRITE",
      resourceScope: "HTTPS_RESOURCE",
      approvalPolicy: "HUMAN_EACH_EFFECT" as const,
    },
  ],
};
const options = { preview, disabled: false, stale: false };
function translations() {
  return createI18n({
    legacy: false,
    locale: "ru",
    missingWarn: false,
    fallbackWarn: false,
  });
}
describe("проверка внешнего пакета до публикации", () => {
  it("показывает коммит, обе суммы и согласование операции", async () => {
    const app = createSSRApp({ render: () => h(Preview, options) });
    app.use(translations());
    const html = await renderToString(app);
    for (const text of [
      preview.commitSha,
      preview.rawContentSha256,
      preview.canonicalContentSha256,
      "HUMAN_EACH_EFFECT",
      "op.test",
      "base_url",
    ])
      expect(html).toContain(text);
  });
  it("сверяет независимую сумму с файлом, не с канонической редакцией", async () => {
    const state = (await captureSetupState(
      Preview,
      (app) => app.use(translations()),
      options,
    )) as {
      expectedFileDigest: Ref<string>;
      digestMismatch: ComputedRef<boolean>;
    };
    expect(state.digestMismatch.value).toBe(false);
    state.expectedFileDigest.value = preview.canonicalContentSha256;
    expect(state.digestMismatch.value).toBe(true);
    state.expectedFileDigest.value = preview.rawContentSha256.toUpperCase();
    expect(state.digestMismatch.value).toBe(false);
  });
  it("выбирает разные файлы и сбрасывает предыдущий SHA без запроса публикации", async () => {
    vi.stubGlobal("sessionStorage", { getItem: () => null });
    try {
      const state = (await captureSetupState(
        Panel,
        (app) => app.use(translations()),
        {
          configuration: {
            ref: "cfg",
            kind: "INTEGRATION_DEFINITION",
            managedBy: "UI",
          },
        },
      )) as {
        selectPackage: (path: string) => void;
        repository: Ref<string>;
        refName: Ref<string>;
        path: Ref<string>;
        format: Ref<string>;
        selectedGitHubPackage: ComputedRef<boolean>;
        packagePaths: { path: string }[];
      };
      expect(state.packagePaths.map((item) => item.path)).toEqual([
        "searxng/package.json",
        "crawl4ai/package.json",
      ]);
      for (const item of state.packagePaths) {
        state.refName.value = preview.commitSha;
        state.selectPackage(item.path);
        expect(state.repository.value).toBe("codex-k8s/kodex-integrations");
        expect(state.format.value).toBe("JSON");
        expect(state.path.value).toBe(item.path);
        expect(state.refName.value).toBe("");
        expect(state.selectedGitHubPackage.value).toBe(true);
      }
    } finally {
      vi.unstubAllGlobals();
    }
  });
});
