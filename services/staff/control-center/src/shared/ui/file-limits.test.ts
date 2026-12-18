import { describe, expect, it, vi } from "vitest";
import { createSSRApp, h } from "vue";
import { renderToString } from "vue/server-renderer";
import { i18n } from "@/app/i18n";
import { sameProfileDraft } from "@/features/agents/detail/model";
import FileLimitFields from "./FileLimitFields.vue";
import { validFileLimit } from "./file-limits";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

describe("Пределы входящих файлов", () => {
  it("допускает пропуск только при наследовании и проверяет границы", () => {
    for (const limit of [8, 512]) {
      expect(validFileLimit("", limit)).toBe(false);
      expect(validFileLimit("", limit, true)).toBe(true);
      for (const value of [0, -1, 1.5, NaN, limit + 1])
        expect(validFileLimit(value, limit, true)).toBe(false);
      expect(validFileLimit(limit, limit)).toBe(true);
    }
  });
  it("учитывает оба поля при синхронизации черновика", () => {
    const draft = { name: "a", purpose: "b", roleDescription: "c" };
    expect(sameProfileDraft(draft, { ...draft, fileSizeLimitMib: "" })).toBe(
      true,
    );
    expect(sameProfileDraft(draft, { ...draft, fileSizeLimitMib: 17 })).toBe(
      false,
    );
    expect(sameProfileDraft(draft, { ...draft, deliverySizeLimitMib: 3 })).toBe(
      false,
    );
  });
  it.each(["ru", "en"] as const)(
    "локализует общую форму, профиль и отказ в доставке (%s)",
    async (locale) => {
      const previous = i18n.global.locale.value;
      try {
        i18n.global.locale.value = locale;
        for (const inherit of [true, false]) {
          const app = createSSRApp({
            render: () =>
              h(FileLimitFields, { inherit, file: 32, delivery: 5 }),
          });
          app.use(i18n);
          const html = await renderToString(app);
          expect(html).toContain(
            locale === "ru" ? "Лимиты файлов" : "File limits",
          );
          expect(html).toContain('value="32"');
          expect(html).toContain('value="5"');
          expect(html.includes("required")).toBe(!inherit);
        }
        expect(
          i18n.global.t("runs.delivery.reasons.FILE_SIZE_LIMIT_EXCEEDED"),
        ).toContain(locale === "ru" ? "администратора" : "administrator");
      } finally {
        i18n.global.locale.value = previous;
      }
    },
  );
});
