import type { ObjectDirective } from "vue";

function tabs(group: HTMLElement) {
  return Array.from(
    group.querySelectorAll<HTMLButtonElement>(
      ":scope > button:not(:disabled):not([hidden]):not([aria-disabled=true])",
    ),
  );
}

// Не прокручиваем всю страницу при переходе на уже выбранную вкладку по ссылке.
export function revealActiveTab(group: HTMLElement) {
  const buttons = tabs(group);
  const selected =
    buttons.find((button) =>
      button.matches("[aria-selected=true],[aria-current=page]"),
    ) ?? buttons[0];
  if (!selected) return;
  for (const button of buttons) button.tabIndex = button === selected ? 0 : -1;
  revealTab(group, selected);
}

function revealTab(group: HTMLElement, selected: HTMLButtonElement) {
  if (group.scrollWidth <= group.clientWidth) return;
  const { left, right } = group.getBoundingClientRect();
  const rect = selected.getBoundingClientRect();
  if (rect.left < left) group.scrollLeft += Math.floor(rect.left - left);
  else if (rect.right > right)
    group.scrollLeft += Math.ceil(rect.right - right);
}

// Стрелки перемещают фокус. Enter и пробел оставляем кнопке, чтобы навигация
// по вкладкам не меняла URL и не закрывала несохранённый редактор.
export function moveTabFocus(event: KeyboardEvent) {
  if (
    event.altKey ||
    event.ctrlKey ||
    event.metaKey ||
    event.shiftKey ||
    event.defaultPrevented
  )
    return;
  if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) return;
  const group = event.currentTarget as HTMLElement;
  const buttons = tabs(group);
  const index = buttons.findIndex((button) => button === event.target);
  if (index < 0) return;
  const next = {
    ArrowLeft: (index + buttons.length - 1) % buttons.length,
    ArrowRight: (index + 1) % buttons.length,
    Home: 0,
    End: buttons.length - 1,
  }[event.key];
  if (next === undefined) return;
  event.preventDefault();
  const destination = buttons[next];
  if (!destination) return;
  destination.focus();
  // Браузер может оставить за краем уже частично видимую кнопку.
  revealTab(group, destination);
}

const groupObservers = new WeakMap<
  HTMLElement,
  { observer: ResizeObserver; observed: Set<HTMLButtonElement> }
>();

// Счётчик, перевод или новая соседняя вкладка могут сдвинуть выбранную
// кнопку за край, хотя ширина самой полосы не менялась.
function observeTabs(group: HTMLElement) {
  const state = groupObservers.get(group);
  if (!state) return;
  const current = new Set(tabs(group));
  for (const button of state.observed)
    if (!current.has(button)) state.observer.unobserve(button);
  for (const button of current)
    if (!state.observed.has(button))
      state.observer.observe(button, { box: "border-box" });
  state.observed = current;
}

export const vSectionTabs: ObjectDirective<HTMLElement> = {
  mounted(group) {
    group.addEventListener("keydown", moveTabFocus);
    revealActiveTab(group);
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => {
      // При обходе стрелками фокус может отличаться от выбранного раздела.
      const focused = tabs(group).find(
        (tab) => tab === group.ownerDocument.activeElement,
      );
      if (focused) revealTab(group, focused);
      else revealActiveTab(group);
    });
    observer.observe(group);
    groupObservers.set(group, { observer, observed: new Set() });
    observeTabs(group);
  },
  updated(group, { value, oldValue }) {
    observeTabs(group);
    if (
      value !== oldValue ||
      !group.querySelector(
        ":scope > button:enabled[tabindex='0']:is([aria-selected=true],[aria-current=page])",
      )
    )
      revealActiveTab(group);
  },
  unmounted(group) {
    group.removeEventListener("keydown", moveTabFocus);
    groupObservers.get(group)?.observer.disconnect();
    groupObservers.delete(group);
  },
};
