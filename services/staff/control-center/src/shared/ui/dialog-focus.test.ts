import { describe, expect, it } from "vitest";

import {
  initialDialogFocusTarget,
  ownsUnfocusedKey,
  trappedFocusTarget,
} from "@/shared/ui/dialog-focus";

function element(name: string): HTMLElement {
  return { dataset: { name } } as unknown as HTMLElement;
}

describe("dialog focus trap", () => {
  const first = element("first");
  const middle = element("middle");
  const last = element("last");
  const elements = [first, middle, last];

  it("переносит Tab с последнего элемента на первый", () => {
    expect(trappedFocusTarget(elements, last, false)).toBe(first);
  });

  it("переносит Shift+Tab с первого элемента на последний", () => {
    expect(trappedFocusTarget(elements, first, true)).toBe(last);
  });

  it("возвращает внешний фокус внутрь диалога", () => {
    expect(trappedFocusTarget(elements, element("outside"), false)).toBe(first);
    expect(trappedFocusTarget(elements, element("outside"), true)).toBe(last);
  });

  it("не перехватывает последовательный переход внутри диалога", () => {
    expect(trappedFocusTarget(elements, middle, false)).toBeUndefined();
    expect(trappedFocusTarget(elements, middle, true)).toBeUndefined();
  });
});

describe("отложенный начальный focus диалога", () => {
  const initial = element("initial");
  const chosen = element("chosen");
  const outside = element("outside");
  function panel(target?: HTMLElement): HTMLElement {
    return {
      contains: (item: Element) => item === initial || item === chosen,
      querySelector: () => target ?? null,
    } as unknown as HTMLElement;
  }
  it("выбирает назначенное поле только пока focus вне панели", () => {
    expect(initialDialogFocusTarget(panel(initial), outside)).toBe(initial);
  });
  it("не крадёт focus, выбранный до отложенного callback", () => {
    expect(initialDialogFocusTarget(panel(initial), chosen)).toBeUndefined();
    expect(initialDialogFocusTarget(panel(initial), initial)).toBeUndefined();
  });
  it("сохраняет focus панели, если начальное поле не назначено", () => {
    const container = panel();
    expect(initialDialogFocusTarget(container, outside)).toBe(container);
  });
});

it("после исчезновения кнопки клавиши доступны только верхнему диалогу", () => {
  const body = element("body");
  const dialogs: HTMLElement[] = [];
  const page = { body, activeElement: body, querySelectorAll: () => dialogs };
  const outer = { ownerDocument: page } as unknown as HTMLElement;
  const inner = { ownerDocument: page } as unknown as HTMLElement;
  dialogs.push(outer, inner);
  const event = { target: body } as unknown as KeyboardEvent;
  expect(ownsUnfocusedKey(outer, event)).toBe(false);
  expect(ownsUnfocusedKey(inner, event)).toBe(true);
  dialogs.pop();
  expect(ownsUnfocusedKey(outer, event)).toBe(true);
  page.activeElement = element("button");
  expect(ownsUnfocusedKey(outer, event)).toBe(false);
});
