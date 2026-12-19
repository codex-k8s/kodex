import { expect, it } from "vitest";
import {
  readingAnchor,
  restoreAnchor,
  restoreTranscriptBookmark,
} from "./transcript-scroll";
import { decodeRunChatReadingPosition } from "./run-activity";

it("после обновления возвращает строку внутри группы и раскрывает только её подробности", () => {
  const group = { open: false };
  const details = { open: false };
  const item = {
    dataset: { readingId: 'tool"17' },
    closest: () => group,
    querySelector: () => details,
    getBoundingClientRect: () => ({
      top: 690,
      height: group.open && details.open ? 400 : 0,
    }),
  };
  const log = {
    scrollTop: 10,
    querySelectorAll: () => [item],
    getBoundingClientRect: () => ({ top: 100 }),
  } as unknown as HTMLElement;
  const bookmark = { id: 'tool"17', top: -54, details: true };
  expect(restoreTranscriptBookmark(log, { ...bookmark, id: "missing" })).toBe(
    false,
  );
  expect(group.open).toBe(false);
  expect(restoreTranscriptBookmark(log, bookmark)).toBe(true);
  expect(log.scrollTop).toBe(654);
});

it("ограничивает смещение высотой строки и отбрасывает посторонние данные вкладки", () => {
  const base = { offset: 3080, limit: 108, following: false };
  const bookmark = { id: "call", top: -700, details: false };
  const decode = (value: unknown) =>
    decodeRunChatReadingPosition({ ...base, bookmark: value });
  expect(decode({ ...bookmark, text: "private" })).toEqual({
    ...base,
    bookmark,
  });
  expect(decode({ ...bookmark, top: Infinity })).toEqual(base);
  expect(decode({ ...bookmark, id: "X".repeat(4096) })).toEqual(base);
  expect(decode({ ...bookmark, details: "yes" })).toEqual(base);
  const log = {
    scrollTop: 0,
    querySelectorAll: () => [
      {
        dataset: { readingId: "call" },
        closest: () => null,
        getBoundingClientRect: () => ({ top: 500, height: 100 }),
      },
    ],
    getBoundingClientRect: () => ({ top: 100 }),
  } as unknown as HTMLElement;
  expect(restoreTranscriptBookmark(log, bookmark)).toBe(true);
  expect(log.scrollTop).toBe(400);
});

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
