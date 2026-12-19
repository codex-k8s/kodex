import {
  defineComponent,
  nextTick,
  reactive,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { expect, it, vi } from "vitest";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import ScrollLoader from "./ScrollLoader.vue";

it("загружает один раз за курсор, повторяет после ошибки вручную и игнорирует старый контекст", async () => {
  const calls: IntersectionObserverCallback[] = [];
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      constructor(cb: IntersectionObserverCallback) {
        calls.push(cb);
      }
      observe() {}
      disconnect() {}
    },
  );
  const props = reactive({
    cursor: "first",
    contextKey: "A",
    busy: false,
    failed: false,
  });
  const emit = vi.fn();
  const source = ScrollLoader as unknown as {
    setup: (
      props: unknown,
      context: SetupContext,
    ) => { marker: Ref<HTMLElement>; retry: () => void };
  };
  let state!: ReturnType<typeof source.setup>;
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup(_props, context) {
        state = source.setup(props, { ...context, emit });
        return () => null;
      },
    }),
  );
  app.provide(ssrContextKey, {});
  app.mount({});
  const show = (index = calls.length - 1) => {
    const callback = calls[index];
    if (!callback) throw new Error("Нет наблюдателя за видимостью");
    callback(
      [{ isIntersecting: true } as IntersectionObserverEntry],
      {} as IntersectionObserver,
    );
  };
  try {
    state.marker.value = {} as HTMLElement;
    await nextTick();
    show();
    show();
    expect(emit).toHaveBeenCalledTimes(1);
    props.busy = true;
    await nextTick();
    props.busy = false;
    props.failed = true;
    await nextTick();
    show();
    expect(emit).toHaveBeenCalledTimes(1);
    state.retry();
    expect(emit).toHaveBeenCalledTimes(2);
    props.failed = false;
    props.cursor = "second";
    await nextTick();
    show(0);
    show();
    expect(emit).toHaveBeenCalledTimes(3);
    props.cursor = "first";
    await nextTick();
    show();
    expect(emit).toHaveBeenCalledTimes(3);
    props.contextKey = "B";
    await nextTick();
    show();
    expect(emit).toHaveBeenCalledTimes(4);
    app.unmount();
    show();
    expect(emit).toHaveBeenCalledTimes(4);
  } finally {
    vi.unstubAllGlobals();
  }
});
