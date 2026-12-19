import { describe, expect, it, vi } from "vitest";
import { moveTabFocus, revealActiveTab } from "./section-tabs";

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
});
