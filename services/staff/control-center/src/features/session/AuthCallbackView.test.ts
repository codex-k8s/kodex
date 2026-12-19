import { router as applicationRouter } from "@/app/router";
import {
  assistantChatPath,
  assistantChatSelection,
} from "@/features/assistant/chat-route";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { readFileSync } from "node:fs";
import {
  createSSRApp,
  defineComponent,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { renderToString } from "vue/server-renderer";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import { AppProblem } from "@/shared/api/problem";
import AuthCallbackView from "./AuthCallbackView.vue";
const session = vi.hoisted(() => ({
  problem: undefined as AppProblem | undefined,
  phase: "checking",
  completeLogin: vi.fn(),
  beginLogin: vi.fn(),
}));
const platform = vi.hoisted(() => ({
  loadBootstrap: vi.fn(),
  bootstrap: { onboardingComplete: true },
}));
const router = vi.hoisted(() => ({ replace: vi.fn(), resolve: vi.fn() }));
vi.mock("@/features/session/store", () => ({ useSessionStore: () => session }));
vi.mock("@/features/platform/store", () => ({
  usePlatformStore: () => platform,
}));
vi.mock("vue-router", async (importOriginal) => {
  const actual = await importOriginal<typeof import("vue-router")>();
  return {
    ...actual,
    createWebHistory: actual.createMemoryHistory,
    useRouter: () => router,
  };
});
vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));
interface State {
  problem: Ref<AppProblem | undefined>;
  restartLogin(): Promise<void>;
}
function mount() {
  let state: State | undefined;
  const renderer = createNoopRenderer();
  const source = AuthCallbackView as unknown as {
    setup(props: unknown, context: SetupContext): State;
  };
  const app = renderer
    .createApp(
      defineComponent({
        setup(props, context) {
          state = source.setup(props, context);
          return () => null;
        },
      }),
    )
    .use(i18n);
  app.provide(ssrContextKey, {});
  app.mount({});
  if (!state) throw new Error("Callback setup is unavailable");
  const captured = state;
  return {
    state: captured,
    render: async () =>
      renderToString(
        createSSRApp({
          ...AuthCallbackView,
          setup: () => captured,
        }).use(i18n),
      ),
    unmount: () => app.unmount(),
  };
}
beforeEach(() => {
  vi.clearAllMocks();
  i18n.global.locale.value = "ru";
  session.problem = undefined;
  session.phase = "checking";
  session.beginLogin.mockResolvedValue(undefined);
  platform.loadBootstrap.mockResolvedValue(undefined);
  router.resolve.mockImplementation((path: string) =>
    applicationRouter.resolve(path),
  );
});
describe("AuthCallbackView: новый вход после закрытого отказа", () => {
  it("подтверждённая учётная запись без назначения открывает только приветствие", async () => {
    session.phase = "access-pending";
    session.completeLogin.mockRejectedValue(
      new AppProblem({
        status: 403,
        code: "OIDC_ACCESS_PENDING",
        kind: "forbidden",
        retryable: false,
      }),
    );
    const fixture = mount();
    try {
      await vi.waitFor(() =>
        expect(fixture.state.problem.value?.code).toBe("OIDC_ACCESS_PENDING"),
      );
      const html = await fixture.render();
      expect(html).toContain(i18n.global.t("auth.accessPendingTitle"));
      expect(html).toContain(i18n.global.t("auth.accessPendingDescription"));
      expect(html).toContain(i18n.global.t("auth.checkAccess"));
      expect(html).not.toContain('role="alert"');
      expect(platform.loadBootstrap).not.toHaveBeenCalled();
      await fixture.state.restartLogin();
      expect(session.beginLogin).toHaveBeenCalledOnce();
    } finally {
      fixture.unmount();
    }
  });
  it.each(["ru", "en"] as const)(
    "401 показывает явный вход без auto replay (%s)",
    async (locale) => {
      i18n.global.locale.value = locale;
      session.completeLogin.mockRejectedValue(
        new AppProblem({
          status: 401,
          code: "UNAUTHENTICATED",
          kind: "unauthorized",
          retryable: false,
        }),
      );
      const fixture = mount();
      try {
        await vi.waitFor(() =>
          expect(fixture.state.problem.value?.kind).toBe("unauthorized"),
        );
        const html = await fixture.render(),
          expected = locale === "ru" ? "Войти" : "Sign in";
        expect(html).toMatch(
          new RegExp(`<button[^>]*>\\s*${expected}\\s*</button>`),
        );
        expect(html).not.toContain(i18n.global.t("auth.callback"));
        expect(html).toContain(i18n.global.t("auth.failed"));
        expect(html).toContain(i18n.global.t("auth.callbackSignInRequired"));
        expect(session.completeLogin).toHaveBeenCalledOnce();
        expect(session.beginLogin).not.toHaveBeenCalled();
        expect(router.replace).not.toHaveBeenCalled();
        const source = readFileSync(
          new URL("./AuthCallbackView.vue", import.meta.url),
          "utf8",
        );
        expect(source).toMatch(
          /<button[^]*?@click="restartLogin"[^]*?auth.signIn/,
        );
        await fixture.state.restartLogin();
        expect(session.beginLogin).toHaveBeenCalledOnce();
        expect(session.completeLogin).toHaveBeenCalledOnce();
      } finally {
        fixture.unmount();
      }
    },
  );
  it.each([
    {
      kind: "unavailable" as const,
      status: 503,
      code: "UNAVAILABLE",
      retryable: true,
    },
    {
      kind: "unknown" as const,
      status: 400,
      code: "UNKNOWN",
      retryable: false,
    },
    {
      kind: "forbidden" as const,
      status: 403,
      code: "FORBIDDEN",
      retryable: false,
    },
  ])("$kind не заменяется новым входом", async (problem) => {
    session.completeLogin.mockRejectedValue(new AppProblem(problem));
    const fixture = mount();
    try {
      await vi.waitFor(() =>
        expect(fixture.state.problem.value?.kind).toBe(problem.kind),
      );
      const html = await fixture.render();
      expect(html).toContain(i18n.global.t("auth.failed"));
      expect(html).not.toContain(i18n.global.t("auth.callbackSignInRequired"));
      expect(html).not.toMatch(/<button[^>]*>\s*Войти\s*<\/button>/);
      if (problem.retryable) expect(html).toContain("Повторить");
      else expect(html).not.toContain("<button");
      expect(session.beginLogin).not.toHaveBeenCalled();
      expect(session.completeLogin).toHaveBeenCalledOnce();
    } finally {
      fixture.unmount();
    }
  });
  it.each([
    [assistantChatPath("SYSTEM", undefined, "cnv_fixture"), "chat-kodex"],
    [
      assistantChatPath("PROJECT", "prj_fixture", "cnv_fixture"),
      "chat-project-assistant",
    ],
    [
      "/projects/prj_fixture/runs/run_fixture?chat=1&sessionRef=ses_fixture",
      "project-run",
    ],
    ["/runs/run_fixture?chat=1&nodeRef=nod_fixture", "run"],
    [
      "/projects/prj_fixture/runs/new?chat=1&targetType=WORKFLOW&targetRef=wfl_fixture",
      "new-run",
    ],
  ])(
    "возвращает в чат %s по реальному маршруту после загрузки прав",
    async (path, name) => {
      session.completeLogin.mockResolvedValue({
        kind: "login",
        returnPath: path + "&state=ignored&code=ignored",
      });
      const fixture = mount();
      try {
        await vi.waitFor(() =>
          expect(router.replace).toHaveBeenCalledExactlyOnceWith(path),
        );
        expect(platform.loadBootstrap).toHaveBeenCalledBefore(router.replace);
        const route = applicationRouter.resolve(path);
        expect(route.name).toBe(name);
        if (name.startsWith("chat-"))
          expect(assistantChatSelection(route.query.conversationRef)).toBe(
            "cnv_fixture",
          );
        expect(session.completeLogin).toHaveBeenCalledOnce();
        expect(session.beginLogin).not.toHaveBeenCalled();
      } finally {
        fixture.unmount();
      }
    },
  );

  it("успешный callback сохраняет bootstrap и canonical return path", async () => {
    session.completeLogin.mockResolvedValue({ kind: "login" });
    const fixture = mount();
    try {
      await vi.waitFor(() => expect(router.replace).toHaveBeenCalledWith("/"));
      expect(platform.loadBootstrap).toHaveBeenCalledOnce();
      expect(session.beginLogin).not.toHaveBeenCalled();
    } finally {
      fixture.unmount();
    }
  });
});
