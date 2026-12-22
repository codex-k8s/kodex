import { createSSRApp } from "vue";
import { renderToString } from "vue/server-renderer";
import { createI18n } from "vue-i18n";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";

import type { SessionPhase } from "@/features/session/store";
import { AppProblem } from "@/shared/api/problem";
import AuthGate from "./AuthGate.vue";

const session = vi.hoisted(() => ({
  phase: "checking" as SessionPhase,
  problem: undefined as AppProblem | undefined,
  loginFailed: false,
  beginLogin: vi.fn(),
  probe: vi.fn(),
}));
vi.mock("@/features/session/store", () => ({
  useSessionStore: () => session,
}));

async function renderGate(): Promise<string> {
  const app = createSSRApp(AuthGate);
  app.use(createRouter({ history: createMemoryHistory(), routes: [] }));
  app.use(
    createI18n({
      legacy: false,
      locale: "ru",
      messages: {
        ru: {
          auth: {
            title: "Вход в Kodex",
            description: "Войдите через провайдера организации.",
            checking: "Проверяем защищённую сессию…",
            sessionRecovering:
              "Сервер не ответил при проверке входа. Проверяем связь каждые 15 секунд.",
            sessionUnavailable: "Сервер не ответил при проверке входа.",
            signIn: "Войти",
            recheck: "Проверить сессию ещё раз",
          },
          common: {
            error: "Ошибка",
            forbidden: "Недостаточно прав",
            retry: "Повторить",
            unavailable: "Сервис недоступен",
          },
          errors: { default: "Не удалось проверить сессию" },
        },
      },
    }),
  );
  return await renderToString(app);
}

beforeEach(() => {
  vi.clearAllMocks();
  session.phase = "checking";
  session.problem = undefined;
  session.loginFailed = false;
});

describe("AuthGate: начальная проверка сессии", () => {
  it("до ответа показывает нейтральный статус, а не ложный экран входа", async () => {
    const html = await renderGate();
    expect(html).toContain('role="status"');
    expect(html).toContain("Проверяем защищённую сессию…");
    expect(html).not.toContain("Вход в Kodex");
    expect(html).not.toContain("Войдите через");
    expect(html).not.toContain("<button");
    expect(html).not.toContain('role="alert"');
    expect(session.beginLogin).not.toHaveBeenCalled();
    expect(session.probe).not.toHaveBeenCalled();
  });

  it("после авторитетного 401 сохраняет экран и кнопку входа", async () => {
    session.phase = "unauthenticated";
    const html = await renderGate();
    expect(html).toContain("Вход в Kodex");
    expect(html).toContain("Войдите через");
    expect(html).toContain("<button");
    expect(html).toContain("Войти</button>");
    expect(html).not.toContain("Проверяем защищённую сессию…");
  });

  it.each([502, 503, 504])(
    "объясняет недоступность проверки сессии при HTTP %i без повторной отправки",
    async (status) => {
      session.phase = "error";
      session.problem = new AppProblem({
        status,
        code: "UNKNOWN",
        kind: "unavailable",
        retryable: true,
      });
      const html = await renderGate();
      expect(html).toContain("Сервер не ответил при проверке входа");
      expect(html).toContain("15 секунд");
      expect(html).toContain("Повторить");
      expect(html).not.toContain("UNKNOWN");
      session.loginFailed = true;
      expect(await renderGate()).not.toContain(
        "Сервер не ответил при проверке входа",
      );
      expect(session.probe).not.toHaveBeenCalled();
      expect(session.beginLogin).not.toHaveBeenCalled();
    },
  );

  it("предлагает повторить только чтение сессии после неопределённой ошибки", async () => {
    session.phase = "error";
    const html = await renderGate();
    expect(html).toContain("Проверить сессию ещё раз");
    expect(html).not.toContain("Войдите через");
    expect(session.probe).not.toHaveBeenCalled();
    expect(session.beginLogin).not.toHaveBeenCalled();
    session.loginFailed = true;
    expect(await renderGate()).not.toContain("Проверить сессию ещё раз");
    session.loginFailed = false;
    session.phase = "forbidden";
    expect(await renderGate()).not.toContain("Проверить сессию ещё раз");
  });

  it.each(["error", "forbidden"] as const)(
    "не заменяет завершившийся %s бесконечной загрузкой",
    async (phase) => {
      session.phase = phase;
      const html = await renderGate();
      expect(html).toContain('role="alert"');
      expect(html).toContain("Не удалось проверить сессию");
      expect(html).not.toContain('role="status"');
      expect(html).not.toContain("Войти</button>");
    },
  );
});
