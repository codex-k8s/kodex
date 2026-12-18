import { createSSRApp, h, type Component } from "vue";
import { i18n } from "@/app/i18n";
vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));
import { renderToString } from "@vue/server-renderer";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";

import { AppProblem } from "@/shared/api/problem";
import AsyncState from "@/shared/ui/AsyncState.vue";
import ModalDialog from "@/shared/ui/ModalDialog.vue";

beforeAll(() => {
  vi.stubGlobal("window", {
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  });
});

afterAll(() => vi.unstubAllGlobals());

async function render(
  component: Component,
  props: Record<string, unknown> = {},
): Promise<string> {
  const app = createSSRApp({
    render: () => h(component, props),
  });
  app.component("RouterLink", { render: () => null });
  app.use(i18n);
  return renderToString(app);
}

describe("authoritative UI states and accessibility", () => {
  it("объявляет loading и empty состояния assistive technology", async () => {
    const loading = await render(AsyncState, { loading: true });
    expect(loading).toContain('role="status"');
    expect(loading).toContain('aria-label="Загрузка…"');

    const empty = await render(AsyncState, {
      empty: true,
      emptyTitle: "Сотрудников пока нет",
      emptyText: "Создайте первого сотрудника",
    });
    expect(empty).toContain("<h2>Сотрудников пока нет</h2>");
    expect(empty).toContain("Создайте первого сотрудника");
  });

  it.each([
    [409, "STALE_VERSION", "Данные изменились"],
    [403, "ACCESS_DENIED", "Недостаточно прав"],
  ])(
    "показывает локализованную безопасную ошибку %s",
    async (status, code, expected) => {
      const problem = new AppProblem({
        status,
        code,
        retryable: true,
        kind: status === 403 ? "forbidden" : "conflict",
        detail: "raw-provider-secret-must-not-render",
      });
      const html = await render(AsyncState, { problem, onRetry: vi.fn() });

      expect(html).toContain('role="alert"');
      expect(html).toContain(expected);
      expect(html).toContain("Повторить");
      expect(html).not.toContain("raw-provider-secret-must-not-render");
    },
  );

  it("переводит временную ошибку по коду и скрывает заголовок и детали API", async () => {
    const problem = new AppProblem({
      status: 503,
      code: "UNAVAILABLE",
      retryable: true,
      kind: "unavailable",
      title: "RAW_SERVICE_TITLE",
      detail: "raw-provider-secret-must-not-render",
    });
    const html = await render(AsyncState, { problem });

    expect(html).toContain("Функция временно недоступна");
    expect(html).toContain("Сервис временно недоступен");
    expect(html).not.toMatch(
      /RAW_SERVICE_TITLE|UNAVAILABLE|common[.]|errors[.]/,
    );
    expect(html).not.toContain("raw-provider-secret-must-not-render");
  });

  it("задаёт dialog semantics и блокирует закрытие busy-формы", async () => {
    const html = await render(ModalDialog, {
      title: "Новый сотрудник",
      busy: true,
    });

    expect(html).toContain('role="dialog"');
    expect(html).toContain('aria-modal="true"');
    expect(html).toMatch(/aria-labelledby="modal-title-[^"]+"/);
    expect(html).toMatch(/<h2 id="modal-title-[^"]+"[^>]*>/);
    expect(html).toContain("Новый сотрудник</h2>");
    expect(html).toContain("modal--md");
    expect(html).toContain('tabindex="-1"');
    expect(html).toMatch(/<button[^>]*aria-label="Закрыть"[^>]*disabled/);
  });

  it("применяет запрошенный семантический размер dialog", async () => {
    const html = await render(ModalDialog, {
      title: "Предпросмотр файла",
      size: "xl",
    });

    expect(html).toContain("modal--xl");
  });
});
