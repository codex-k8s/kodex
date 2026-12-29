import { readFileSync } from "node:fs";

import { createSSRApp, h, type VNode } from "vue";
import { renderToString } from "@vue/server-renderer";
import { createI18n } from "vue-i18n";
import { describe, expect, it, vi } from "vitest";

import { AppProblem } from "@/shared/api/problem";
import { i18n } from "@/app/i18n";
vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));
import AsyncState from "@/shared/ui/AsyncState.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";

const source = readFileSync(
  new URL("./ProblemNotice.vue", import.meta.url),
  "utf8",
);

function renderNotice(vnode: VNode): Promise<string> {
  const app = createSSRApp({ render: () => vnode });
  app.use(
    createI18n({
      legacy: false,
      locale: "ru",
      messages: {
        ru: {
          errors: {
            RESOURCE_IN_USE: "Сначала уберите связанные назначения",
            UNAVAILABLE: "Сервис недоступен",
          },
          serverMessages: {
            ROLE_IMAGE_REVIEW_REQUIRED: "Проверьте сборку",
          },
          common: {
            resourceInUse: "Объект используется",
            conflict: "Состояние изменилось",
            unavailable: "Временно недоступно",
            retry: "Повторить",
          },
        },
      },
    }),
  );
  return renderToString(app);
}

describe("ProblemNotice", () => {
  it.each([
    [
      "ru",
      "Проверьте доступность сотрудника и учётной записи модели",
      "актуальное решение",
    ],
    ["en", "Check the employee and model account", "Current decision"],
  ] as const)(
    "уточняет конфликт для запуска без обещания показать решение в %s",
    async (locale, help, incorrect) => {
      const previous = i18n.global.locale.value;
      i18n.global.locale.value = locale;
      try {
        const problem = new AppProblem({
          status: 412,
          code: "VERSION_OR_STATE_CONFLICT",
          kind: "conflict",
          retryable: true,
          title: "INTERNAL_TITLE",
        });
        const notice = (messageScope?: string) =>
          renderToString(
            createSSRApp({
              render: () => h(ProblemNotice, { problem, messageScope }),
            }).use(i18n),
          );
        const html = await notice("runs.launchErrors");
        expect(html).toContain(help);
        expect(html).not.toContain(incorrect);
        expect(await notice()).not.toContain(help);
      } finally {
        i18n.global.locale.value = previous;
      }
    },
  );

  it.each([
    ["ru", "Шаблон содержит ошибки"],
    ["en", "The template contains errors"],
  ] as const)(
    "отличает ошибку шаблона от ошибки загрузки в %s",
    async (locale, title) => {
      const previous = i18n.global.locale.value;
      i18n.global.locale.value = locale;
      try {
        const problem = new AppProblem({
          status: 400,
          code: "PROMPT_TEMPLATE_INVALID",
          kind: "unknown",
          retryable: false,
          title: "INTERNAL_TITLE",
        });
        const app = createSSRApp({
          render: () => h(ProblemNotice, { problem }),
        });
        const html = await renderToString(app.use(i18n));
        expect(html).toContain(title);
        expect(html).not.toContain("INTERNAL_TITLE");
      } finally {
        i18n.global.locale.value = previous;
      }
    },
  );

  it.each([
    [
      "ru",
      "Модель временно перегружена",
      "Проверьте синтаксис шаблона.",
      "Сервис временно недоступен. Проверьте результат операции перед повтором.",
      "Не удалось выполнить действие",
    ],
    [
      "en",
      "The model is temporarily overloaded",
      "Check the template syntax.",
      "The service is temporarily unavailable. Check the outcome before trying again.",
      "The action could not be completed",
    ],
  ] as const)(
    "переводит ошибки и скрывает внутреннюю диагностику в %s",
    async (locale, explanation, diagnostic, unavailable, fallback) => {
      const previous = i18n.global.locale.value;
      i18n.global.locale.value = locale;
      try {
        for (const [code, status, expected] of [
          ["PROVIDER_OVERLOADED", 500, explanation],
          ["NEW_INTERNAL_FAILURE", 500, unavailable],
          ["NEW_INTERNAL_FAILURE", 400, fallback],
        ] as const) {
          const problem = new AppProblem({
            status,
            kind: status === 500 ? "unavailable" : "unknown",
            code,
            title: "INTERNAL_TITLE",
            detail: "INTERNAL_DETAIL",
            retryable: false,
            diagnostics: [
              {
                code: "PROMPT_TEMPLATE_SYNTAX_INVALID",
                severity: "ERROR",
                message: "INTERNAL_MESSAGE",
                line: 5,
                column: 7,
              },
            ],
          });
          const app = createSSRApp({
            render: () => h(ProblemNotice, { problem }),
          });
          const html = await renderToString(app.use(i18n));
          expect(html).toContain(expected);
          expect(html).toContain(diagnostic);
          expect(html).toContain("5:7");
          expect(html).not.toMatch(
            /INTERNAL_|PROMPT_TEMPLATE|PROVIDER_OVERLOADED|serverMessages[.]|errors[.]/,
          );
        }
      } finally {
        i18n.global.locale.value = previous;
      }
    },
  );
  it.each([
    [
      "ru",
      "Файл слишком большой",
      "попросите администратора",
      "Время ожидания загрузки истекло",
    ],
    [
      "en",
      "The file is too large",
      "ask an administrator",
      "The upload timed out",
    ],
  ] as const)(
    "объясняет ошибки загрузки в %s без серверной диагностики",
    async (locale, explanation, action, timeout) => {
      const previous = i18n.global.locale.value;
      i18n.global.locale.value = locale;
      try {
        const notice = async (code: string, status: number) => {
          const problem = new AppProblem({
            status,
            code,
            retryable: false,
            kind: "unknown",
            title: "Скрыто",
          });
          const app = createSSRApp({
            render: () => h(ProblemNotice, { problem }),
          });
          const html = await renderToString(app.use(i18n));
          expect(html).not.toContain("Скрыто");
          expect(html).not.toContain(code);
          return html;
        };
        const html = await notice("FILE_SIZE_LIMIT_EXCEEDED", 413);
        expect(html).toContain(explanation);
        expect(html).toContain(action);
        expect(await notice("ARTIFACT_UPLOAD_TIMEOUT", 504)).toContain(timeout);
      } finally {
        i18n.global.locale.value = previous;
      }
    },
  );
  it("поясняет отказ запуска до проверки образа без автоматического повтора", async () => {
    const problem = new AppProblem({
      status: 409,
      code: "ROLE_IMAGE_REVIEW_REQUIRED",
      retryable: false,
      kind: "conflict",
      title: "Скрыто",
    });
    const html = await renderNotice(
      h(ProblemNotice, { problem, onRetry: vi.fn() }),
    );
    expect(html).toContain("Проверьте сборку");
    expect(html).not.toContain("Скрыто");
    expect(html).not.toContain("Повторить");
  });

  it("отличает используемый объект от конфликта версии", async () => {
    const html = await renderNotice(
      h(ProblemNotice, {
        problem: new AppProblem({
          status: 409,
          code: "RESOURCE_IN_USE",
          retryable: false,
          kind: "conflict",
          title: "RESOURCE_IN_USE",
        }),
      }),
    );

    expect(html).toContain("Объект используется");
    expect(html).toContain("Сначала уберите связанные назначения");
    expect(html).not.toContain("Состояние изменилось");
  });

  it.each([ProblemNotice, AsyncState])(
    "показывает повтор временной ошибки только при наличии обработчика",
    async (component) => {
      const problem = new AppProblem({
        status: 503,
        code: "UNAVAILABLE",
        retryable: true,
        kind: "unavailable",
        title: "UNAVAILABLE",
      });
      const noAction = await renderNotice(h(component, { problem }));
      expect(noAction).toContain("Сервис недоступен");
      expect(noAction).not.toContain("Повторить");
      const onRetry = vi.fn();
      const withAction = await renderNotice(h(component, { problem, onRetry }));
      expect(withAction).toContain("Повторить");
      expect(onRetry).not.toHaveBeenCalled();
    },
  );

  it("сохраняет компактную ошибку без кнопки повтора", async () => {
    const problem = new AppProblem({
      status: 503,
      code: "UNAVAILABLE",
      retryable: true,
      kind: "unavailable",
      title: "Сервис недоступен",
    });
    const html = await renderNotice(
      h(ProblemNotice, { problem, compact: true, onRetry: vi.fn() }),
    );
    expect(html).toContain("Сервис недоступен");
    expect(html).not.toContain("Повторить");
  });

  it("не даёт длинной диагностике схлопнуть контейнер", () => {
    expect(source).toContain(".problem-notice > div {");
    expect(source).toContain("flex: 1 1 auto;");
    expect(source).toContain("overflow-wrap: anywhere;");
    expect(source).toContain(".problem-notice small {");
  });
});
