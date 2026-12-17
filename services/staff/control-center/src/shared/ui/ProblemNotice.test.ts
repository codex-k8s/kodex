import { readFileSync } from "node:fs";

import { createSSRApp, h, type VNode } from "vue";
import { renderToString } from "@vue/server-renderer";
import { createI18n } from "vue-i18n";
import { describe, expect, it, vi } from "vitest";

import { AppProblem } from "@/shared/api/problem";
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
          serverMessages: {
            ROLE_IMAGE_BUILD_PENDING: "Образ поставлен на сборку",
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
    ["ROLE_IMAGE_BUILD_PENDING", "Образ поставлен на сборку"],
    ["ROLE_IMAGE_REVIEW_REQUIRED", "Проверьте сборку"],
  ])(
    "поясняет отказ запуска %s без автоматического повтора",
    async (code, message) => {
      const problem = new AppProblem({
        status: 409,
        code,
        retryable: false,
        kind: "conflict",
        title: "Скрыто",
      });
      const html = await renderNotice(
        h(ProblemNotice, { problem, onRetry: vi.fn() }),
      );
      expect(html).toContain(message);
      expect(html).not.toContain("Скрыто");
      expect(html).not.toContain("Повторить");
    },
  );

  it("отличает используемый объект от конфликта версии", async () => {
    const html = await renderNotice(
      h(ProblemNotice, {
        problem: new AppProblem({
          status: 409,
          code: "RESOURCE_IN_USE",
          retryable: false,
          kind: "conflict",
          title: "Сначала уберите связанные назначения",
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
        title: "Сервис недоступен",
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
