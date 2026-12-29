import {
  defineComponent,
  type Ref,
  ssrContextKey,
  type SetupContext,
} from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { afterEach, expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import { AppProblem } from "@/shared/api/problem";
import { apiResponse } from "@/test-utils/api-response";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import ChatShareButton from "./ChatShareButton.vue";
import SharedChats from "./SharedChats.vue";

vi.mock("@/shared/locale", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/shared/locale")>()),
  currentLocale: () => "ru",
}));
const reads = vi.hoisted(() => ({
  listSharedChats:
    vi.fn<
      (options: {
        query: { cursor?: string; overview?: boolean };
      }) => Promise<unknown>
    >(),
  readSharedChat: vi.fn(),
  getChatShare: vi.fn(),
  replaceChatShare: vi.fn(),
}));
vi.mock("@/shared/api/generated/openapi/sdk.gen", () => reads);
vi.mock("@/shared/api/client", () => ({
  requestSignal: (signal: AbortSignal) => signal,
}));

interface Sharing {
  update(save?: boolean): Promise<void>;
  current: Ref<{ version: number; members: { ref: string }[] } | undefined>;
  draft: Ref<{ audience: string; recipients: string[] }>;
  close(): void;
}
interface Directory {
  messages: Ref<{ ref: string; actor: string }[]>;
  canOverview: Ref<boolean>;
  overview: Ref<boolean>;
  list: Ref<{ sessionRef: string }[]>;
  cursor: Ref<string>;
  load(more: boolean): Promise<void>;
}
let unmount: (() => void) | undefined;
afterEach(() => {
  unmount?.();
  unmount = undefined;
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.resetAllMocks();
});

function view(target = "list") {
  return mount<Directory>(SharedChats, { target });
}
async function mount<T>(component: unknown, props: object) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/", component: { render: () => null } }],
  });
  await router.push("/");
  vi.useFakeTimers();
  vi.stubGlobal("document", new EventTarget());
  vi.stubGlobal("window", new EventTarget());
  let state!: T;
  const page = component as {
    setup(props: object, context: SetupContext): T;
  };
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup(_, context) {
        state = page.setup(props, context);
        return () => null;
      },
    }),
  );
  app.provide(ssrContextKey, { modules: new Set<string>() });
  app.use(router).use(i18n);
  app.mount({});
  unmount = () => app.unmount();
  await vi.advanceTimersByTimeAsync(1);
  return state;
}

it("при обновлении первой страницы перепроверяет и вторую, откуда отозвали доступ", async () => {
  const first = {
    items: [{ sessionRef: "one", title: "Текущий" }],
    nextCursor: "one",
  };
  const second = {
    items: [{ sessionRef: "two", title: "Прежний" }],
    nextCursor: "two",
  };
  reads.listSharedChats
    .mockImplementationOnce(() => apiResponse(first))
    .mockImplementationOnce(() => apiResponse(second))
    .mockImplementationOnce(() => apiResponse(first))
    .mockImplementationOnce(() => apiResponse({ items: [] }));
  const state = await view();
  expect(state.cursor.value).toBe("one");
  void state.load(true);
  void state.load(true);
  await vi.advanceTimersByTimeAsync(1);
  expect(state.cursor.value).toBe("two");
  expect(state.list.value).toEqual([...first.items, ...second.items]);
  await vi.advanceTimersByTimeAsync(10000);
  expect(
    reads.listSharedChats.mock.calls.map(([params]) => params.query.cursor),
  ).toEqual([undefined, "one", undefined, "one"]);
  expect(state.cursor.value).toBe("");
  expect(state.list.value).toEqual(first.items);
  expect(reads.readSharedChat).not.toHaveBeenCalled();
});

it("включает обзор только явно и убирает прежнюю выдачу до повторной проверки", async () => {
  const ordinary = { canOverview: true, items: [] };
  const inspected = {
    canOverview: true,
    items: [{ sessionRef: "one", title: "Только в режиме обзора" }],
  };
  reads.listSharedChats
    .mockImplementationOnce(() => apiResponse(ordinary))
    .mockImplementationOnce(() => apiResponse(inspected))
    .mockImplementationOnce(() => apiResponse(ordinary));
  const state = await view();
  expect(state.canOverview.value).toBe(true);
  expect(state.overview.value).toBe(false);
  state.overview.value = true;
  await vi.advanceTimersByTimeAsync(1);
  expect(state.list.value).toEqual(inspected.items);
  state.overview.value = false;
  expect(state.list.value).toEqual([]);
  await vi.advanceTimersByTimeAsync(1);
  expect(
    reads.listSharedChats.mock.calls.map(([options]) => options.query.overview),
  ).toEqual([undefined, true, undefined]);
});

it("после отзыва обзора скрывает управление и заново загружает обычную выдачу", async () => {
  const ordinary = { canOverview: true, items: [] };
  const entry = { sessionRef: "private", title: "Только для проверки" };
  const allowed = { sessionRef: "member", title: "С общим доступом" };
  reads.listSharedChats
    .mockImplementationOnce(() => apiResponse(ordinary))
    .mockImplementationOnce(() =>
      apiResponse({ canOverview: true, items: [entry] }),
    )
    .mockRejectedValueOnce(
      new AppProblem({
        code: "FORBIDDEN",
        kind: "forbidden",
        status: 403,
        retryable: false,
      }),
    )
    .mockImplementation(() =>
      apiResponse({ canOverview: false, items: [allowed] }),
    );
  const state = await view();
  state.overview.value = true;
  await vi.advanceTimersByTimeAsync(1);
  expect(state.list.value).toEqual([entry]);
  await vi.advanceTimersByTimeAsync(10002);
  expect(state.canOverview.value).toBe(false);
  expect(state.overview.value).toBe(false);
  expect(state.list.value).toEqual([allowed]);
  expect(
    reads.listSharedChats.mock.calls.map(([options]) => options.query.overview),
  ).toEqual([undefined, true, true, undefined]);
});

it("скрывает переключатель при отзыве доступа к обычному списку", async () => {
  reads.listSharedChats
    .mockImplementationOnce(() => apiResponse({ canOverview: true, items: [] }))
    .mockRejectedValueOnce(
      new AppProblem({
        code: "FORBIDDEN",
        kind: "forbidden",
        status: 403,
        retryable: false,
      }),
    );
  const state = await view();
  expect(state.canOverview.value).toBe(true);
  await vi.advanceTimersByTimeAsync(10002);
  expect(state.canOverview.value).toBe(false);
  expect(state.overview.value).toBe(false);
  expect(reads.listSharedChats).toHaveBeenCalledTimes(2);
});

it.each([true, false])(
  "при скрытии сотрудника очищает подписи на всех страницах истории, догрузка %s",
  async (more) => {
    const page = (ref: string, agent: string, nextCursor?: string) =>
      apiResponse({
        chat: { agent },
        items: [{ ref, actor: agent, fromUser: false }],
        nextCursor,
      });
    reads.readSharedChat
      .mockImplementationOnce(() => page("one", "Прежнее имя", "one"))
      .mockImplementationOnce(() => page("two", "Прежнее имя", "two"))
      .mockImplementationOnce(() =>
        more ? page("three", "") : page("one", "", "one"),
      );
    const state = await view("session");
    await state.load(true);
    expect(state.messages.value[1]?.actor).toBe("Прежнее имя");
    await state.load(more);
    expect(state.messages.value.map((m) => m.ref)).toEqual(
      more ? ["one", "two", "three"] : ["one", "two"],
    );
    expect(state.messages.value.every((m) => !m.actor)).toBe(true);
  },
);

it("при отзыве доступа к проекту удаляет только выбывшего из черновика и очищает список при скрытии", async () => {
  const page = (members: string[], version = 1) =>
    apiResponse({
      version,
      audience: "PRIVATE",
      recipients: [],
      members: members.map((ref) => ({ ref, name: ref })),
    });
  reads.getChatShare
    .mockImplementationOnce(() => page(["first", "second"]))
    .mockImplementationOnce(() => page(["second"]))
    .mockImplementationOnce(() => page(["second"]))
    .mockImplementationOnce(() => page(["second"], 2));
  const state = await mount<Sharing>(ChatShareButton, {
    sessionRef: "session",
  });
  await state.update();
  state.draft.value = { audience: "MEMBERS", recipients: ["first", "second"] };
  await vi.advanceTimersByTimeAsync(10001);
  expect(state.current.value?.members.map((m) => m.ref)).toEqual(["second"]);
  expect(state.draft.value.recipients).toEqual(["second"]);
  window.dispatchEvent(new Event("pagehide"));
  expect(state.current.value).toBeUndefined();
  await vi.advanceTimersByTimeAsync(20000);
  expect(reads.getChatShare).toHaveBeenCalledTimes(2);
  window.dispatchEvent(new Event("pageshow"));
  await vi.advanceTimersByTimeAsync(1);
  expect(state.draft.value.recipients).toEqual(["second"]);
  await vi.advanceTimersByTimeAsync(10001);
  expect(state.current.value?.version).toBe(2);
  expect(state.draft.value).toEqual({ audience: "PRIVATE", recipients: [] });
  state.close();
  await vi.advanceTimersByTimeAsync(20000);
  expect(reads.getChatShare).toHaveBeenCalledTimes(4);
  expect(reads.replaceChatShare).not.toHaveBeenCalled();
});

it("при уходе со страницы закрывает обзор и при возврате запрашивает обычный список", async () => {
  reads.listSharedChats.mockImplementation(({ query }) =>
    apiResponse({
      canOverview: true,
      items: [{ sessionRef: query.overview ? "other" : "shared" }],
    }),
  );
  const state = await view();
  state.overview.value = true;
  await vi.advanceTimersByTimeAsync(1);
  expect(state.list.value).toEqual([{ sessionRef: "other" }]);
  window.dispatchEvent(new Event("pagehide"));
  expect(state.list.value).toEqual([]);
  expect(state.canOverview.value).toBe(false);
  expect(state.overview.value).toBe(false);
  await vi.advanceTimersByTimeAsync(20000);
  expect(reads.listSharedChats).toHaveBeenCalledTimes(2);
  window.dispatchEvent(new Event("pageshow"));
  await vi.advanceTimersByTimeAsync(1);
  expect(state.list.value).toEqual([{ sessionRef: "shared" }]);
  expect(reads.listSharedChats).toHaveBeenCalledTimes(3);
});

it("не возвращает сообщения по запоздалому ответу после ухода со страницы", async () => {
  const page = () =>
    apiResponse({
      chat: { agent: "Сотрудник" },
      items: [{ ref: "one", actor: "Сотрудник", fromUser: false }],
    });
  let finish!: () => void;
  reads.readSharedChat
    .mockImplementationOnce(page)
    .mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finish = () => resolve(page());
        }),
    )
    .mockImplementationOnce(() =>
      apiResponse({ chat: { agent: "" }, items: [] }),
    );
  const state = await view("other");
  expect(state.messages.value).toHaveLength(1);
  await vi.advanceTimersByTimeAsync(10001);
  window.dispatchEvent(new Event("pagehide"));
  finish();
  await vi.advanceTimersByTimeAsync(1);
  expect(state.messages.value).toEqual([]);
  window.dispatchEvent(new Event("pageshow"));
  await vi.advanceTimersByTimeAsync(1);
  expect(reads.readSharedChat).toHaveBeenCalledTimes(3);
  expect(state.messages.value).toEqual([]);
});
