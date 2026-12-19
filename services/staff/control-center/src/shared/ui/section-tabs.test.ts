import { describe, expect, it, vi } from "vitest";
import { moveTabFocus, revealActiveTab, vSectionTabs } from "./section-tabs";

describe("Управление вкладками", () => {
  function fixture() {
    const tabs = [0, 1, 2].map((n) => ({
      focus: vi.fn(),
      click: vi.fn(),
      tabIndex: 0,
      matches: () => n === 1,
      getBoundingClientRect: () => ({ left: 150 * n, right: 150 * (n + 1) }),
    }));
    const group = {
      querySelectorAll: () => tabs,
      scrollLeft: 0,
      clientWidth: 220,
      scrollWidth: 450,
      getBoundingClientRect: () => ({ left: 0, right: 220 }),
    };
    function key(index: number, name: string, altKey = false) {
      const event = {
        key: name,
        target: tabs[index],
        currentTarget: group,
        altKey,
        preventDefault: vi.fn(),
      };
      moveTabFocus(event as unknown as KeyboardEvent);
      return event;
    }
    return { tabs, group: group as unknown as HTMLElement, key };
  }
  it("оставляет в Tab только активный раздел и открывает его в узкой полосе", () => {
    const { tabs, group } = fixture();
    revealActiveTab(group);
    expect(tabs.map((t) => t.tabIndex)).toEqual([-1, 0, -1]);
    expect(group.scrollLeft).toBe(80);
  });
  it("переводит фокус без открытия экрана, пропускает ввод и системные сочетания", () => {
    const { tabs, key } = fixture();
    for (const [i, name, to] of [
      [0, "ArrowLeft", 2],
      [2, "ArrowRight", 0],
      [1, "Home", 0],
      [1, "End", 2],
    ] as const) {
      expect(key(i, name).preventDefault).toHaveBeenCalledOnce();
      expect(tabs[to]?.focus).toHaveBeenCalledOnce();
      expect(tabs[to]?.click).not.toHaveBeenCalled();
      vi.clearAllMocks();
    }
    expect(key(1, "Enter").preventDefault).not.toHaveBeenCalled();
    expect(key(1, "ArrowRight", true).preventDefault).not.toHaveBeenCalled();
    expect(key(1, "Tab").preventDefault).not.toHaveBeenCalled();
  });
  it("докручивает частично видимую вкладку до правого края", () => {
    const { group, key } = fixture();
    group.scrollLeft = 100;
    key(1, "End");
    expect(group.scrollLeft).toBe(330);
  });
  it("оставляет видимой выбранную вкладку при сужении окна и освобождает наблюдатель", () => {
    const { group, tabs } = fixture();
    const disconnect = vi.fn();
    const observe = vi.fn();
    const unobserve = vi.fn();
    let update: (() => void) | undefined;
    vi.stubGlobal(
      "ResizeObserver",
      class {
        constructor(callback: () => void) {
          update = callback;
        }
        observe = observe;
        unobserve = unobserve;
        disconnect = disconnect;
      },
    );
    Object.assign(group, {
      ownerDocument: { activeElement: null },
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      clientWidth: 450,
    });
    const mount = vSectionTabs.mounted as (el: HTMLElement) => void;
    const unmount = vSectionTabs.unmounted as (el: HTMLElement) => void;
    try {
      mount(group);
      expect(group.scrollLeft).toBe(0);
      expect(observe).toHaveBeenCalledWith(tabs[0], { box: "border-box" });
      expect(observe).toHaveBeenCalledWith(tabs[1], { box: "border-box" });
      Object.assign(group, { clientWidth: 220 });
      update?.();
      expect(group.scrollLeft).toBe(80);
      // Счётчик появился после загрузки без изменения ширины родителя.
      group.scrollLeft = 0;
      const selected = tabs[1];
      if (!selected) throw new Error("Нет выбранной вкладки");
      Object.assign(selected, {
        getBoundingClientRect: () => ({ left: 150, right: 337.25 }),
      });
      update?.();
      expect(group.scrollLeft).toBe(118);
      group.scrollLeft = 0;
      Object.assign(group.ownerDocument, { activeElement: tabs[2] });
      update?.();
      expect(group.scrollLeft).toBe(230);
      const removed = tabs.shift();
      const added = { ...selected };
      tabs.push(added);
      Object.assign(group, { querySelector: () => tabs[0] });
      const updated = vSectionTabs.updated as (
        el: HTMLElement,
        binding: object,
      ) => void;
      updated(group, {});
      expect(unobserve).toHaveBeenCalledWith(removed);
      expect(observe).toHaveBeenCalledWith(added, { box: "border-box" });
      unmount(group);
      expect(disconnect).toHaveBeenCalledOnce();
    } finally {
      vi.unstubAllGlobals();
    }
  });
});
