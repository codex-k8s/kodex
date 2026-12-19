import { afterEach, describe, expect, it, vi } from "vitest";
import {
  defineComponent,
  nextTick,
  shallowReactive,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { createI18n } from "vue-i18n";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import OfficePdfPreview from "./OfficePdfPreview.vue";

interface Preview {
  pdf: Ref<Blob | undefined>;
  failed: Ref<boolean>;
}
class Converter {
  static readonly workers: Converter[] = [];
  constructor() {
    Converter.workers.push(this);
  }
  onmessage?: (event: MessageEvent<unknown>) => void;
  postMessage = vi.fn();
  terminate = vi.fn();
  respond(data: unknown) {
    this.onmessage?.(new MessageEvent("message", { data }));
  }
}
function converter(index: number) {
  const worker = Converter.workers[index];
  if (!worker) throw new Error("Missing converter");
  return worker;
}

function mount(body = new Blob(["first"])) {
  vi.stubGlobal("Worker", Converter);
  const component = OfficePdfPreview as unknown as {
    setup(props: object, context: SetupContext): Preview;
  };
  const props = shallowReactive({ body, kind: "docx" });
  let preview: Preview | undefined;
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup(_, ctx) {
        preview = component.setup(props, ctx);
        return () => null;
      },
    }),
  );
  app.use(createI18n({ legacy: false, locale: "ru" }));
  app.provide(ssrContextKey, {});
  app.mount({});
  if (!preview) throw new Error("Missing preview state");
  return { state: preview, props, close: () => app.unmount() };
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
  Converter.workers.length = 0;
});

describe("Срок жизни локального PDF", () => {
  it("отбрасывает запоздавший PDF прежней версии и освобождает поток после ответа", async () => {
    const { state, props, close } = mount();
    await vi.waitFor(() => expect(Converter.workers).toHaveLength(1));
    const first = converter(0);
    expect(first.postMessage).toHaveBeenCalledOnce();
    props.body = new Blob(["second"]);
    await vi.waitFor(() => expect(Converter.workers).toHaveLength(2));
    expect(first.terminate).toHaveBeenCalledOnce();
    first.respond(new ArrayBuffer(16));
    expect(state.pdf.value).toBeUndefined();
    const current = converter(1);
    current.respond(new ArrayBuffer(42));
    expect(state.pdf.value?.size).toBe(42);
    expect(current.terminate).toHaveBeenCalledOnce();
    props.body = new Blob(["third"]);
    await nextTick();
    expect(state.pdf.value).toBeUndefined();
    close();
  });
  it("не запускает поток для закрытого предпросмотра", async () => {
    const { close } = mount();
    close();
    await nextTick();
    expect(Converter.workers).toHaveLength(0);
  });
  it("прекращает обработку при закрытии документа", async () => {
    const { state, close } = mount();
    await vi.waitFor(() => expect(Converter.workers).toHaveLength(1));
    close();
    const worker = converter(0);
    expect(worker.terminate).toHaveBeenCalledOnce();
    worker.respond(new ArrayBuffer(42));
    expect(state.pdf.value).toBeUndefined();
  });
  it("прерывает зависший поток и игнорирует запоздавший результат", async () => {
    vi.useFakeTimers();
    const { state, close } = mount();
    await vi.advanceTimersByTimeAsync(20_001);
    const worker = converter(0);
    expect(worker.terminate).toHaveBeenCalledOnce();
    expect(state.failed.value).toBe(true);
    worker.respond(new ArrayBuffer(42));
    expect(state.pdf.value).toBeUndefined();
    close();
  });
  it("не передаёт пустой оригинал конвертеру", () => {
    const { state, close } = mount(new Blob());
    expect(Converter.workers).toHaveLength(0);
    expect(state.failed.value).toBe(true);
    close();
  });
});
