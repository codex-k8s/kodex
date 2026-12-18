import { createSSRApp } from "vue";
import { renderToString } from "@vue/server-renderer";
import { describe, it, expect, vi } from "vitest";
import { i18n } from "@/app/i18n";
import {
  defaultRuntimeEnvironmentPolicy,
  validWorkspaceLimits,
} from "./environment-form";
import RuntimeEnvironmentPolicyFields from "./RuntimeEnvironmentPolicyFields.vue";
import WorkspaceResultSummary from "./WorkspaceResultSummary.vue";
import {
  quotaUnits,
  quotaFieldValue,
  quotaWarnings,
  quotaBytes,
} from "./workspace-quotas";
vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));
const limits = { maxBytes: 1073741824, maxFiles: 10000 };
describe("Настройка квот результатов", () => {
  it("сохраняет байты при смене единиц и не превращает пустое поле в нулевую квоту", () => {
    for (const unit of ["B", "KiB", "MiB"] as const) {
      expect(quotaFieldValue(undefined, unit)).toBe("");
      for (const size of [1, 2049, 3000000, 1073741824]) {
        const displayed = quotaFieldValue(size, unit);
        expect(Number(displayed) * quotaUnits[unit]).toBe(size);
      }
    }
    expect(quotaBytes(3 * 1024 * 1024, "ru")).toContain("3 MiB");
    expect(
      validWorkspaceLimits({
        ...limits,
        resultFileBytes: 0.1 * quotaUnits.KiB,
      }),
    ).toBe(false);
  });
  it("различает фактический предел одного ответа и независимые квоты", () => {
    expect(quotaWarnings()).toEqual([]);
    expect(
      quotaWarnings({
        ...limits,
        resultCount: 9998,
        resultFileBytes: 512 << 20,
        resultTotalBytes: 1 << 30,
      }),
    ).toEqual([]);
    expect(
      quotaWarnings({
        ...limits,
        resultCount: 9999,
        resultFileBytes: 4096,
        resultTotalBytes: 2048,
      }),
    ).toEqual(["aboveTransport", "aboveTotal"]);
    expect(
      quotaWarnings({ ...limits, resultFileBytes: (512 << 20) + 1 }),
    ).toEqual(["aboveTransport"]);
    expect(
      quotaWarnings({ ...limits, resultTotalBytes: (1 << 30) + 1 }),
    ).toEqual(["aboveTransport"]);
  });
  it("показывает пользователю и настроенные, и отсутствующие квоты", async () => {
    const app = createSSRApp(WorkspaceResultSummary, {
      limits: {
        ...limits,
        resultFileBytes: 3 * 1024 * 1024,
        resultExtensions: "pdf,xlsx",
      },
    });
    app.use(i18n);
    const html = await renderToString(app);
    for (const label of [
      "3 MiB",
      "pdf,xlsx",
      "Без квоты",
      "9 998 файлов",
      "512 МиБ",
      "1 ГиБ",
    ])
      expect(html).toContain(label);
  });
  it("оставляет доступ к подсказкам при закрытом редактировании", async () => {
    const policy = defaultRuntimeEnvironmentPolicy();
    policy.managedWorkspace = true;
    policy.resources.workspaceLimits = { ...limits, resultCount: 11000 };
    const app = createSSRApp(RuntimeEnvironmentPolicyFields, {
      policy,
      disabled: true,
    });
    app.use(i18n);
    const html = await renderToString(app);
    for (const label of [
      "Квота выше предела одного ответа",
      "Размер одного файла",
      "Суммарный размер",
      "Пакеты Python и Node.js",
      "/opt/workspace-cache",
      "KiB",
      "MiB",
    ])
      expect(html).toContain(label);
    expect(html).toMatch(/name="resultFileBytes"[^>]*disabled/);
  });
});
