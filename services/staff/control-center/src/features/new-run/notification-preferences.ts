import type { RunNotificationSelection } from "@/shared/api/generated/openapi/types.gen";

const opaqueRef = /^[A-Za-z0-9_-]{8,128}$/;

export function notificationPreferenceKey(
  organization: string,
  user: string,
  project: string,
  explicitPersonal = false,
): string {
  const version = explicitPersonal ? "v2" : "v1";
  return `kodex.notificationChannels.${version}:${JSON.stringify([organization, user, project])}`;
}

// Сохранённые ссылки служат подсказкой формы. Сервер повторно разрешает каналы перед запуском.
export function readNotificationPreference(key: string): string[] | undefined {
  try {
    const stored = window.localStorage.getItem(key);
    return stored === null
      ? undefined
      : decodeNotificationRefs(JSON.parse(stored));
  } catch {
    return undefined;
  }
}

export function decodeNotificationRefs(value: unknown): string[] | undefined {
  if (!Array.isArray(value) || value.length > 8) return undefined;
  return [
    ...new Set(
      value.filter(
        (ref): ref is string => typeof ref === "string" && opaqueRef.test(ref),
      ),
    ),
  ];
}

export function saveNotificationPreference(key: string, refs: string[]): void {
  try {
    window.localStorage.setItem(key, JSON.stringify(refs));
  } catch {
    // При недоступном хранилище текущий выбор остаётся применим к запуску.
  }
}

// Во время подготовки вложений доступ может измениться. Новый канал не получает
// уже отправляемый текст, а отказ от личной доставки не превращается в подписку.
export function notificationSelectionAtSend(
  requested: RunNotificationSelection | undefined,
  available: readonly string[],
): RunNotificationSelection | undefined {
  if (!requested) return;
  return {
    ...requested,
    channelRefs: requested.channelRefs.filter((ref) => available.includes(ref)),
  };
}
