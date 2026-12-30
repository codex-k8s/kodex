import { afterEach, expect, it, vi } from "vitest";
import { revealChatRow } from "./reveal-chat-row";

afterEach(() => vi.unstubAllGlobals());

function setup() {
  let resize = () => {};
  const disconnect = vi.fn();
  const frames = new Map<number, FrameRequestCallback>();
  const request = vi.fn((callback: FrameRequestCallback) => {
    frames.set(1, callback);
    return 1;
  });
  vi.stubGlobal("requestAnimationFrame", request);
  vi.stubGlobal("cancelAnimationFrame", (id: number) => frames.delete(id));
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(callback: () => void) {
        resize = callback;
      }
      observe() {}
      disconnect = disconnect;
    },
  );
  const panel = new EventTarget();
  const tree = { contains: () => true };
  const ownerDocument: { activeElement: object | null } = {
    activeElement: null,
  };
  const scroll = vi.fn();
  const element = {
    ownerDocument,
    scrollIntoView: scroll,
    closest: (selector: string) => (selector === ".sidebar" ? panel : tree),
  } as unknown as HTMLElement;
  const stop = revealChatRow(element);
  function paint() {
    const callbacks = Array.from(frames.values());
    frames.clear();
    callbacks.forEach((callback) => callback(0));
  }
  return {
    resize,
    scroll,
    paint,
    request,
    stop,
    disconnect,
    panel,
    ownerDocument,
  };
}

it("объединяет изменения размеров панели и дерева вне обработки размеров", () => {
  const view = setup();
  view.resize();
  view.resize();
  expect(view.scroll).not.toHaveBeenCalled();
  expect(view.request).toHaveBeenCalledTimes(1);
  view.paint();
  expect(view.scroll).toHaveBeenCalledExactlyOnceWith({
    block: "nearest",
    inline: "nearest",
  });
  view.resize();
  view.paint();
  expect(view.scroll).toHaveBeenCalledTimes(2);
  view.stop();
});
it.each(["wheel", "touchstart", "pointerdown", "keydown", "cleanup", "focus"])(
  "отменяет отложенное перемещение при %s",
  (action) => {
    const view = setup();
    view.resize();
    if (action === "cleanup") view.stop();
    else if (action === "focus")
      view.ownerDocument.activeElement = { closest: () => ({}) };
    else view.panel.dispatchEvent(new Event(action));
    view.paint();
    expect(view.disconnect).toHaveBeenCalledTimes(1);
    expect(view.scroll).not.toHaveBeenCalled();
  },
);
