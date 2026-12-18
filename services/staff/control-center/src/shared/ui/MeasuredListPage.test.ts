import {
  defineComponent,
  nextTick,
  reactive,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { describe, it, expect, vi } from "vitest";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { measuredListPages } from "./cursor-list";
import MeasuredListPage from "./MeasuredListPage.vue";

describe("Измеренные блоки таблиц", () => {
  it("сохраняет границы при вставке и оставляет растущий хвост", () => {
    const rows = Array.from({ length: 10003 }, (_, index) => index);
    const pages = measuredListPages(rows);
    expect(pages.flatMap((p) => p.items)).toEqual(rows);
    expect(pages.at(-1)?.enabled).toBe(false);
    expect(pages.filter((p) => p.enabled).length).toBeGreaterThan(300);
    expect(measuredListPages(rows.slice(0, 100))[0]).toEqual(pages[0]);
  });
  it("возвращает видимую страницу, сохраняет активную и игнорирует запоздалое пересечение", async () => {
    let intersect!: IntersectionObserverCallback;
    vi.stubGlobal("window", { getSelection: () => null });
    vi.stubGlobal(
      "IntersectionObserver",
      class {
        constructor(cb: IntersectionObserverCallback) {
          intersect = cb;
        }
        observe() {}
        disconnect() {}
      },
    );
    const props = reactive({ enabled: true });
    const source = MeasuredListPage as unknown as {
      setup: (
        props: unknown,
        context: SetupContext,
      ) => { element: Ref<HTMLElement>; height: Ref<number> };
    };
    let state!: ReturnType<typeof source.setup>;
    const app = createNoopRenderer().createApp(
      defineComponent({
        setup(_props, context) {
          state = source.setup(props, context);
          return () => null;
        },
      }),
    );
    app.provide(ssrContextKey, {});
    app.mount({});
    try {
      const focused = vi.fn().mockReturnValue(false);
      const opened = vi.fn().mockReturnValue(null);
      state.element.value = {
        matches: focused,
        querySelector: opened,
      } as unknown as HTMLElement;
      await nextTick();
      const update = (visible: boolean) =>
        intersect(
          [
            {
              target: state.element.value,
              isIntersecting: visible,
              boundingClientRect: { height: 2400 },
            } as unknown as IntersectionObserverEntry,
          ],
          {} as IntersectionObserver,
        );
      update(false);
      expect(state.height.value).toBe(2400);
      update(true);
      expect(state.height.value).toBe(0);
      focused.mockReturnValueOnce(true);
      update(false);
      expect(state.height.value).toBe(0);
      opened.mockReturnValueOnce({});
      update(false);
      expect(state.height.value).toBe(0);
      props.enabled = false;
      await nextTick();
      update(false);
      expect(state.height.value).toBe(0);
    } finally {
      app.unmount();
      vi.unstubAllGlobals();
    }
  });
});
