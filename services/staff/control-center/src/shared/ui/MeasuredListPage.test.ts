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
  it("сворачивает короткие группы только внутри большого каталога", () => {
    const models = ["a", "b"];
    expect(measuredListPages(models, models.length)[0]?.enabled).toBe(false);
    expect(measuredListPages(models, 9726)[0]).toEqual({
      offset: 0,
      enabled: true,
      items: models,
    });
  });
  it("возвращает видимую страницу, сохраняет активную и игнорирует запоздалое пересечение", async () => {
    let intersect!: IntersectionObserverCallback;
    const viewport = Object.assign(new EventTarget(), {
      getSelection: () => null,
      innerHeight: 844,
    });
    vi.stubGlobal("window", viewport);
    let margin: string | undefined;
    vi.stubGlobal(
      "IntersectionObserver",
      class {
        constructor(
          cb: IntersectionObserverCallback,
          options: IntersectionObserverInit,
        ) {
          intersect = cb;
          margin = options.rootMargin;
        }
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
    const props = reactive({ enabled: true, listSize: 4 });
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
      const bounds = vi.fn().mockReturnValue({ top: 5000, bottom: 7400 });
      state.element.value = {
        matches: focused,
        querySelector: opened,
        getBoundingClientRect: bounds,
      } as unknown as HTMLElement;
      await nextTick();
      // На телефоне при быстром возврате в начало браузер группирует
      // пересечения. Следующий блок нужен до того, как он появится на экране.
      expect(Number.parseInt(margin ?? "0", 10)).toBeGreaterThanOrEqual(
        8 * 844,
      );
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
      // Подгрузка моделей меняет и уже свёрнутые группы провайдеров.
      props.listSize++;
      await nextTick();
      expect(state.height.value).toBe(0);
      update(false);
      expect(state.height.value).toBe(2400);
      // Прокрутка опередила отложенный callback наблюдателя.
      bounds.mockReturnValueOnce({ top: 220, bottom: 2620 });
      viewport.dispatchEvent(new Event("scroll"));
      expect(state.height.value).toBe(0);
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
      // Раскрытие ветки из другого представления должно вернуть уже
      // свёрнутый блок до следующего события прокрутки.
      update(false);
      expect(state.height.value).toBe(2400);
      const stale = intersect;
      props.enabled = false;
      await nextTick();
      expect(state.height.value).toBe(0);
      bounds.mockClear();
      viewport.dispatchEvent(new Event("scroll"));
      expect(bounds).not.toHaveBeenCalled();
      update(false);
      expect(state.height.value).toBe(0);
      props.enabled = true;
      await nextTick();
      expect(intersect).not.toBe(stale);
      focused.mockReturnValueOnce(true);
      update(false);
      expect(focused).toHaveBeenLastCalledWith(":focus-within");
      expect(state.height.value).toBe(0);
      update(false);
      expect(state.height.value).toBe(2400);
    } finally {
      app.unmount();
      vi.unstubAllGlobals();
    }
  });
});
