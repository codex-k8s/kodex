import { expect, it } from "vitest";
import { readingAnchor, restoreAnchor } from "./transcript-scroll";

function fixture() {
  let top = 70;
  const item = {
    getBoundingClientRect: () => ({ top, bottom: top + 50, height: 50 }),
  };
  const log = {
    scrollTop: 200,
    getBoundingClientRect: () => ({ top: 100, bottom: 400 }),
    querySelectorAll: () => [
      { getBoundingClientRect: () => ({ top: 0, bottom: 0, height: 0 }) },
      { getBoundingClientRect: () => ({ top: 20, bottom: 70, height: 50 }) },
      item,
    ],
    contains: (child: unknown) => child === item,
  } as unknown as HTMLElement;
  return {
    log,
    shift: (value: number) => {
      top += value;
    },
  };
}

it("сохраняет смещение частично видимой строки после вставки и позднего роста текста", () => {
  const { log, shift } = fixture();
  const anchor = readingAnchor(log);
  expect(anchor?.top).toBe(-30);
  shift(560);
  expect(restoreAnchor(log, anchor)).toBe(true);
  expect(log.scrollTop).toBe(760);
  shift(-560 + 92);
  expect(restoreAnchor(log, anchor)).toBe(true);
  expect(log.scrollTop).toBe(852);
});

it("не перебивает новую прокрутку и не возвращается к исчезнувшей записи", () => {
  const { log, shift } = fixture();
  const anchor = readingAnchor(log);
  shift(230);
  log.scrollTop = 90;
  expect(restoreAnchor(log, anchor)).toBe(false);
  expect(log.scrollTop).toBe(90);
  expect(restoreAnchor(fixture().log, anchor)).toBe(false);
});
