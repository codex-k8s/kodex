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

// Браузер задаёт начальный выбор. Даже его отсутствие закрепляем во вкладке,
// чтобы после возврата в проект не подменить адресатов выбором другого чата.
const noPreference = "unset";
const unavailableStorage = new WeakMap<Window, Map<string, string>>();
function rememberTabChoice(key: string, value: string): void {
  try {
    window.sessionStorage.setItem(key, value);
    unavailableStorage.get(window)?.delete(key);
  } catch {
    const choices = unavailableStorage.get(window) ?? new Map<string, string>();
    choices.set(key, value);
    unavailableStorage.set(window, choices);
  }
}

function storedChoice(key: string): string {
  const cached = unavailableStorage.get(window)?.get(key);
  if (cached !== undefined) return cached;
  try {
    const current = window.sessionStorage.getItem(key);
    if (current !== null) return current;
  } catch {
    // При запрете хранилища вкладка помнит настройки до перезагрузки.
  }
  let initial = noPreference;
  try {
    initial = window.localStorage.getItem(key) ?? noPreference;
  } catch {
    // Раздельное хранилище вкладки может оставаться доступным.
  }
  rememberTabChoice(key, initial);
  return initial;
}

// Повреждённая запись не должна включать доставку по умолчанию.
// Сервер повторно разрешает выбранные каналы перед запуском.
export function readNotificationPreference(key: string): string[] | undefined {
  const stored = storedChoice(key);
  if (stored === noPreference) return undefined;
  try {
    return decodeNotificationRefs(JSON.parse(stored)) ?? [];
  } catch {
    return [];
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
  const value = JSON.stringify(refs);
  rememberTabChoice(key, value);
  try {
    window.localStorage.setItem(key, value);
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
