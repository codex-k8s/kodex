import { nextTick } from "vue";
import type { AutomationEvent } from "@/shared/api/generated/openapi/types.gen";

export function eventLabel(event: AutomationEvent, t: (key: string) => string) {
  // У входящего вебхука допустимы имена TEST и FAILED. Только тестовая
  // отправка получает идентификатор доставки без исходного запуска.
  if (
    event.eventType === "TEST" &&
    !event.parentRunRef &&
    event.actions.some((action) => action.deliveryRef)
  )
    return t("eventRules.testDelivery");
  if (
    event.parentRunRef &&
    ["SUCCEEDED", "FAILED", "CANCELLED"].includes(event.eventType)
  ) {
    return (
      t("eventRules.sourceState") +
      " · " +
      t("eventRules.status." + event.eventType)
    );
  }
  return event.eventType;
}

export function refreshDelay(events: AutomationEvent[]) {
  let later = false;
  for (const event of events) {
    if (event.state === "PENDING") return 2500;
    for (const action of event.actions) {
      if (["PENDING", "QUEUED", "CLAIMED", "SENDING"].includes(action.state))
        return 2500;
      if (action.state === "RETRY_WAIT" || action.state === "STARTED")
        later = true;
    }
  }
  return later ? 10000 : 0;
}

// Если после квитанции пропала кнопка отмены или повтора, фокус остаётся
// на том же событии. Уже выбранный другой элемент не перехватываем.
export async function keepEventFocus(log: HTMLElement) {
  const doc = log.ownerDocument;
  const previous = doc.activeElement;
  if (!previous || !log.contains(previous)) return;
  const row = previous.closest("article");
  await nextTick();
  if (
    previous.isConnected ||
    !log.isConnected ||
    doc.activeElement !== doc.body
  )
    return;
  const target = row?.isConnected && log.contains(row) ? row : log;
  target.focus({ preventScroll: true });
}
