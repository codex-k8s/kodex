import { renderToString } from "@vue/server-renderer";
import { describe, expect, it, vi } from "vitest";
import { createSSRApp, h } from "vue";
import { createI18n } from "vue-i18n";
import { i18n } from "@/app/i18n";
import type { ReleaseUpdateStatus } from "@/shared/api/generated/openapi/types.gen";
import ReleaseUpdatePanel from "./ReleaseUpdatePanel.vue";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

async function render(update: ReleaseUpdateStatus, locale: "ru" | "en" = "ru") {
  const app = createSSRApp({ render: () => h(ReleaseUpdatePanel, { update }) });
  app.use(
    createI18n({
      legacy: false,
      locale,
      messages: { [locale]: i18n.global.getLocaleMessage(locale) },
    }),
  );
  return renderToString(app);
}

describe("ReleaseUpdatePanel", () => {
  it.each<ReleaseUpdateStatus["status"]>([
    "NOT_CHECKED",
    "REPORT_UNAVAILABLE",
    "CHECK_FAILED",
    "STALE_CHECK",
  ])("открывает инструкцию из состояния %s", async (status) => {
    const html = await render({ status });

    expect(html).toContain(`data-state="${status}"`);
    expect(html).toContain("Как настроить проверку релизов");
    expect(html).toContain(
      'href="https://github.com/codex-k8s/kodex/blob/main/docs/operations/image-only-upgrade-2067.md#периодическое-обнаружение-релиза"',
    );
  });

  it("показывает английскую подпись для отсутствующего результата", async () => {
    const html = await render({ status: "NOT_CHECKED" }, "en");

    expect(html).toContain("No check result yet.");
    expect(html).toContain("How to set up release checks");
  });

  it("показывает версии в карточке проверенного кандидата", async () => {
    const html = await render({
      status: "SAME_SCHEMA_CANDIDATE",
      channel: "stable",
      currentTag: "v0.1.0",
      candidateTag: "v0.1.1",
    });

    expect(html).toContain("v0.1.0");
    expect(html).toContain("v0.1.1");
    expect(html).not.toContain("release-update-guide");
  });
});
