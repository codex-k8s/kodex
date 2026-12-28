import {
  defineComponent,
  type Ref,
  ssrContextKey,
  type SetupContext,
} from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { afterEach, expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import { apiResponse } from "@/test-utils/api-response";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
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
}));
vi.mock("@/shared/api/generated/openapi/sdk.gen", () => reads);
vi.mock("@/shared/api/client", () => ({
  requestSignal: (signal: AbortSignal) => signal,
}));

interface Directory {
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

async function view() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/", component: { render: () => null } }],
  });
  await router.push("/");
  vi.useFakeTimers();
  vi.stubGlobal("document", new EventTarget());
  let state!: Directory;
  const page = SharedChats as unknown as {
    setup(props: object, context: SetupContext): Directory;
  };
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup(_, context) {
        state = page.setup({ target: "list" }, context);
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
