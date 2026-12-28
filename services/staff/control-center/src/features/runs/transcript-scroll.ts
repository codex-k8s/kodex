import { onBeforeUnmount, onMounted, onUpdated, type Ref } from "vue";
import type { TranscriptBookmark } from "./run-activity";

// Между записью scrollTop и событием scroll могут вырасти вложения.
// Сравниваем с фактическим смещением после прокрутки, включая округление браузера.
const endPositions = new WeakMap<HTMLElement, number>();

export function scrollTranscriptToEnd(log: HTMLElement) {
  log.scrollTop = log.scrollHeight;
  endPositions.set(log, log.scrollTop);
}

export function keptTranscriptEnd(log: HTMLElement): boolean {
  const position = endPositions.get(log);
  endPositions.delete(log);
  return position !== undefined && Math.abs(log.scrollTop - position) < 1;
}

interface ReadingAnchor {
  item: HTMLElement;
  top: number;
  scrollTop: number;
}

// Выбираем запись, а не общий контейнер группы. В раскрытой группе записи
// выше видимой области могут догрузиться независимо от остальной ленты.
export function readingAnchor(log: HTMLElement): ReadingAnchor | undefined {
  const box = log.getBoundingClientRect();
  const entries = log.querySelectorAll<HTMLElement>(
    ".run-activity-item, .run-transcript__tool-group > details > summary, .assistant-message, :scope > [data-message]",
  );
  for (const item of entries) {
    const rect = item.getBoundingClientRect();
    if (rect.height > 0 && rect.bottom > box.top && rect.top < box.bottom)
      return { item, top: rect.top - box.top, scrollTop: log.scrollTop };
  }
}

// Вкладка хранит только ключ и положение строки. Содержимое и доступ к нему
// каждый раз определяет заново загруженная лента.
export function transcriptBookmark(
  anchor?: ReadingAnchor,
): TranscriptBookmark | undefined {
  const id = anchor?.item.dataset.readingId;
  if (!anchor || !id) return;
  return {
    id,
    top: anchor.top,
    details:
      anchor.item.tagName === "SUMMARY"
        ? Boolean(anchor.item.closest("details")?.open)
        : Boolean(anchor.item.querySelector(".run-tool-event__details[open]")),
  };
}

export function restoreTranscriptBookmark(
  log: HTMLElement,
  bookmark: TranscriptBookmark,
) {
  const item = Array.from(
    log.querySelectorAll<HTMLElement>("[data-reading-id]"),
  ).find((row) => row.dataset.readingId === bookmark.id);
  if (!item) return false;
  const group = item.closest<HTMLDetailsElement>(
    ".run-transcript__tool-group > details",
  );
  if (group && (item.tagName !== "SUMMARY" || bookmark.details))
    group.open = true;
  if (bookmark.details) {
    const details = item.querySelector<HTMLDetailsElement>(
      ".run-tool-event__details",
    );
    if (details) details.open = true;
  }
  const rect = item.getBoundingClientRect();
  if (!rect.height) return false;
  // После смены ширины строка может стать короче прежнего смещения.
  const offset = bookmark.top <= -rect.height ? 0 : bookmark.top;
  log.scrollTop += rect.top - log.getBoundingClientRect().top - offset;
  return true;
}

export function restoreAnchor(log: HTMLElement, anchor?: ReadingAnchor) {
  if (
    !anchor ||
    !log.contains(anchor.item) ||
    Math.abs(log.scrollTop - anchor.scrollTop) > 1
  )
    return false;
  const rect = anchor.item.getBoundingClientRect();
  if (!rect.height) return false;
  const delta = rect.top - log.getBoundingClientRect().top - anchor.top;
  if (Math.abs(delta) >= 1) log.scrollTop += delta;
  anchor.scrollTop = log.scrollTop;
  return true;
}

// Измениться может высота содержимого при неизменных размерах окна чата.
// Наблюдаем списки и самостоятельные реплики, включая поздний рендер файлов.
export function useTranscriptScroll(
  root: Ref<HTMLElement | undefined>,
  following: Ref<boolean>,
  latest: () => void,
  enabled: () => boolean,
) {
  let anchor: ReadingAnchor | undefined;
  let observer: ResizeObserver | undefined;
  let observed = new Set<Element>();
  function remember() {
    const log = root.value;
    anchor = log && !following.value ? readingAnchor(log) : undefined;
  }
  function adjust() {
    const log = root.value;
    if (!log || !enabled() || !log.clientHeight) return;
    if (following.value) latest();
    else if (!restoreAnchor(log, anchor)) remember();
  }
  function observe() {
    const log = root.value;
    if (!log || !enabled() || typeof ResizeObserver === "undefined") {
      observer?.disconnect();
      observed.clear();
      anchor = undefined;
      return;
    }
    observer ??= new ResizeObserver(adjust);
    const current = new Set<Element>([
      log,
      ...log.querySelectorAll(
        ".run-activity-list, :scope > .assistant-message, :scope > [data-message]",
      ),
    ]);
    for (const node of observed)
      if (!current.has(node)) observer.unobserve(node);
    for (const node of current) if (!observed.has(node)) observer.observe(node);
    observed = current;
  }
  function inspect(event: MouseEvent) {
    if (
      !enabled() ||
      !(event.target instanceof Element) ||
      !event.target.closest("summary")
    )
      return;
    following.value = false;
    remember();
  }
  onMounted(observe);
  onUpdated(observe);
  onBeforeUnmount(() => observer?.disconnect());
  return {
    remember,
    adjust,
    inspect,
    reconcileScroll: (log: HTMLElement) => restoreAnchor(log, anchor),
    bookmark: () => transcriptBookmark(anchor),
  };
}
