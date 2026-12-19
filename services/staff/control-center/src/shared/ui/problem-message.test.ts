import { createSSRApp, h } from "vue";
import { renderToString } from "vue/server-renderer";
import { describe, expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import { problemMessages } from "@/app/i18n/problem-messages";
import { useProblemMessage } from "./problem-message";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

describe("Локализация ошибок", () => {
  it("каждому сообщению соответствует перевод на обоих языках", () => {
    expect(Object.keys(problemMessages.ru).sort()).toEqual(
      Object.keys(problemMessages.en).sort(),
    );
    for (const code of Object.keys(problemMessages.ru)) {
      const key = `errors.${code}`;
      for (const locale of ["ru", "en"] as const) {
        expect(i18n.global.te(key, locale), key).toBe(true);
        const text = i18n.global.t(key, {}, { locale });
        expect(text.trim(), key).not.toBe("");
        expect(text, key).not.toContain(code);
        expect(/[а-яё]/iu.test(text), key).toBe(locale === "ru");
      }
    }
  });

  it.each([
    [
      "ru",
      "Источник временно недоступен",
      "Сервис временно недоступен",
      "Проверьте рецепт",
      "Добавьте более подробные инструкции",
    ],
    [
      "en",
      "The source is temporarily unavailable",
      "The service is temporarily unavailable",
      "Check the recipe",
      "Provide more detailed instructions",
    ],
  ] as const)(
    "использует словарь экрана, сообщения API и безопасный перевод неизвестного кода в %s",
    async (locale, git, api, build, instructions) => {
      const previous = i18n.global.locale.value;
      i18n.global.locale.value = locale;
      try {
        const app = createSSRApp({
          setup() {
            const message = useProblemMessage();
            return () =>
              h("main", [
                h(
                  "p",
                  message(
                    "UNAVAILABLE",
                    "errors.syncFailed",
                    "gitSource.previewFailure",
                  ),
                ),
                h("p", message("UNAVAILABLE")),
                h("p", message("SOLVE_FAILED")),
                h("p", message("i18n:INSTRUCTIONS_TOO_SHORT")),
                h("p", message("FUTURE_FAIL", "errors.buildFailed")),
                h("p", message("not.a.key", "errors.operationUnsupported")),
              ]);
          },
        });
        const html = await renderToString(app.use(i18n));
        for (const value of [
          git,
          api,
          build,
          instructions,
          problemMessages[locale].buildFailed,
          problemMessages[locale].operationUnsupported,
        ]) {
          expect(html).toContain(value);
        }
        expect(html).not.toMatch(
          /UNAVAILABLE|SOLVE_FAILED|i18n:|FUTURE_FAIL|not\.a\.key|errors\.|serverMessages\./,
        );
      } finally {
        i18n.global.locale.value = previous;
      }
    },
  );
});
