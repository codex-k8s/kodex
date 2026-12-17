const focusableSelector = [
  'a[href]:not([tabindex="-1"])',
  'button:not([disabled]):not([tabindex="-1"])',
  'input:not([disabled]):not([type="hidden"]):not([tabindex="-1"])',
  'select:not([disabled]):not([tabindex="-1"])',
  'textarea:not([disabled]):not([tabindex="-1"])',
  '[tabindex]:not([tabindex="-1"])',
].join(",");

export function focusableElements(container: HTMLElement): HTMLElement[] {
  return Array.from(container.querySelectorAll<HTMLElement>(focusableSelector));
}

export function trappedFocusTarget(
  elements: readonly HTMLElement[],
  activeElement: Element | null,
  backwards: boolean,
): HTMLElement | undefined {
  if (elements.length === 0) return undefined;
  const current = elements.indexOf(activeElement as HTMLElement);
  if (current < 0) return backwards ? elements.at(-1) : elements[0];
  if (backwards && current === 0) return elements.at(-1);
  if (!backwards && current === elements.length - 1) return elements[0];
  return undefined;
}

// Вызывается после nextTick: уже выбранный внутри панели focus сохраняется.
export function initialDialogFocusTarget(
  container: HTMLElement,
  activeElement: Element | null,
): HTMLElement | undefined {
  if (container.contains(activeElement)) return;
  return (
    container.querySelector<HTMLElement>("[data-dialog-initial-focus]") ??
    container
  );
}

// После отключения или удаления кнопки браузер может перевести фокус на body.
// Для такого события клавиатуру получает только верхняя модальная панель.
export function ownsUnfocusedKey(
  panel: HTMLElement,
  event: KeyboardEvent,
): boolean {
  const page = panel.ownerDocument;
  if (event.target !== page.body || page.activeElement !== page.body)
    return false;
  const dialogs = page.querySelectorAll('[role="dialog"][aria-modal="true"]');
  return dialogs[dialogs.length - 1] === panel;
}
