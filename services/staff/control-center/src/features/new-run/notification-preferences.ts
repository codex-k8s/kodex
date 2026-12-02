const opaqueRef = /^[A-Za-z0-9_-]{8,128}$/;

export function notificationPreferenceKey(
  organization: string,
  user: string,
  project: string,
): string {
  return `kodex.notificationChannels.v1:${JSON.stringify([organization, user, project])}`;
}

// Сохранённые ссылки служат подсказкой формы. Сервер повторно разрешает каналы перед запуском.
export function readNotificationPreference(key: string): string[] {
  try {
    const value: unknown = JSON.parse(window.localStorage.getItem(key) ?? "[]");
    if (!Array.isArray(value) || value.length > 8) return [];
    return [
      ...new Set(
        value.filter(
          (ref): ref is string =>
            typeof ref === "string" && opaqueRef.test(ref),
        ),
      ),
    ];
  } catch {
    return [];
  }
}

export function saveNotificationPreference(key: string, refs: string[]): void {
  try {
    window.localStorage.setItem(key, JSON.stringify(refs));
  } catch {
    // При недоступном хранилище текущий выбор остаётся применим к запуску.
  }
}
