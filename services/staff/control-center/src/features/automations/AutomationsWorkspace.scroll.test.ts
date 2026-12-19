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

it("закрывает формы при отзыве действий без изменения версии расписания", async () => {
  vi.stubGlobal("window", new EventTarget());
  const source = AutomationsWorkspace as unknown as {
    setup(
      props: unknown,
      context: SetupContext,
    ): {
      platform: {
        schedules: Record<
          string,
          {
            ref: string;
            projectRef: string;
            version: number;
            state: string;
            nextActions: string[];
          }
        >;
        projects: Record<string, { nextActions: string[] }>;
      };
      editorOpen: Ref<boolean>;
      archiveScheduleRef: Ref<string>;
      deleteScheduleRef: Ref<string>;
      openCreate(): void;
      openEdit(schedule: unknown): void;
      submitEditor(input: unknown, current?: unknown): Promise<void>;
      editorProblem: Ref<unknown>;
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
      ref: "s",
      projectRef: "p",
      version: 4,
      state: "ACTIVE",
      nextActions: ["EDIT", "ARCHIVE", "DELETE"],
    };
    state.platform.projects.p = { nextActions: ["CREATE_SCHEDULE"] };
    state.platform.schedules.s = row;
    state.openEdit(row);
    state.archiveScheduleRef.value = "s";
    state.deleteScheduleRef.value = "s";
    await nextTick();
    expect(state.editorOpen.value).toBe(true);
    state.platform.schedules.s = { ...row, nextActions: [] };
    await nextTick();
    expect(state.editorOpen.value).toBe(false);
    expect(state.archiveScheduleRef.value).toBe("");
    expect(state.deleteScheduleRef.value).toBe("");
    state.openCreate();
    expect(state.editorOpen.value).toBe(true);
    state.platform.projects.p = { nextActions: [] };
    await nextTick();
    expect(state.editorOpen.value).toBe(false);
    await state.submitEditor({}, row);
    expect(state.editorProblem.value).toBeUndefined();
  } finally {
    app.unmount();
  }
});
