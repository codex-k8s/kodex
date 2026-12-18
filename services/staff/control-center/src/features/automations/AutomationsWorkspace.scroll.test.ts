import { afterEach, expect, it, vi } from "vitest";
import {
  defineComponent,
  nextTick,
  reactive,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { createI18n } from "vue-i18n";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import AutomationsWorkspace from "./AutomationsWorkspace.vue";

const { loadSchedulePage, snapshot } = vi.hoisted(() => ({
  loadSchedulePage: vi.fn(),
  snapshot: { scopeKey: "p", nextPageToken: "second" },
}));
vi.mock("./api", () => ({ loadSchedulePage }));
vi.mock("@/features/platform/store", () => ({
  usePlatformStore: () =>
    reactive({ schedules: {}, projects: {}, realtimeSnapshot: () => snapshot }),
}));

afterEach(() => vi.unstubAllGlobals());

it("сохраняет курсор HTTP после записи второй страницы в общий кэш автоматизаций", async () => {
  vi.stubGlobal("window", new EventTarget());
  const source = AutomationsWorkspace as unknown as {
    setup(
      props: unknown,
      context: SetupContext,
    ): {
      loadList: (reset: boolean) => Promise<void>;
      nextPageToken: Ref<string | undefined>;
      scheduleRefs: Ref<string[]>;
    };
  };
  let state!: ReturnType<typeof source.setup>;
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup(_props, context) {
        state = source.setup({ projectRef: "p" }, context);
        return () => null;
      },
    }),
  );
  app.provide(ssrContextKey, {});
  app.use(createI18n({ legacy: false, locale: "ru", messages: { ru: {} } }));
  app.mount({});
  try {
    const row = {
      ref: "schedule_two",
      projectRef: "p",
      version: 1,
      state: "ACTIVE",
      nextActions: [],
    };
    loadSchedulePage
      .mockResolvedValueOnce({ items: [row], nextPageToken: "third" })
      .mockResolvedValueOnce({ items: [{ ...row, ref: "schedule_three" }] });
    await state.loadList(false);
    await nextTick();
    expect(state.nextPageToken.value).toBe("third");
    await state.loadList(false);
    await nextTick();
    expect(state.nextPageToken.value).toBeUndefined();
    expect(state.scheduleRefs.value).toEqual([
      "schedule_two",
      "schedule_three",
    ]);
    for (const [index, cursor] of ["second", "third"].entries()) {
      expect(loadSchedulePage).toHaveBeenNthCalledWith(
        index + 1,
        "p",
        "",
        cursor,
        expect.objectContaining({ aborted: false }),
        expect.any(Number),
      );
    }
  } finally {
    app.unmount();
  }
});
