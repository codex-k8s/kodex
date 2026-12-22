import { documentFetch } from "./document-lifetime";

// Только открытый отпечаток проверочного файла для той же вкладки. Не подтверждает полномочия.
const key = "kodex.maintenance.check";
const preferredKey = "kodex.maintenance.preferred";
const lifetime = 10 * 60 * 1000;

export function rememberMaintenanceLink(proof?: string): void {
  try {
    if (proof && /^[a-f0-9]{64}$/.test(proof))
      window.sessionStorage.setItem(key, String(Date.now()) + "." + proof);
    else {
      window.sessionStorage.removeItem(key);
      window.sessionStorage.removeItem(preferredKey);
    }
  } catch {
    // Вкладка без хранилища продолжает текущую проверку до перезагрузки.
  }
}

export function recentMaintenanceLink(): string | undefined {
  try {
    const saved = window.sessionStorage.getItem(key);
    const fields = saved?.match(/^([0-9]{13})\.([a-f0-9]{64})$/);
    const age = Date.now() - Number(fields?.[1]);
    if (fields && age >= 0 && age < lifetime) return fields[2];
    if (saved) rememberMaintenanceLink();
  } catch {
    return;
  }
}

// Предпочтение маршрута относится только к окну, в которое пользователь
// перешёл после проверки прав. Само по себе оно не открывает приложение.
export function preferMaintenanceService(proof?: string): void {
  try {
    if (proof && proof === recentMaintenanceLink())
      window.sessionStorage.setItem(preferredKey, proof);
    else window.sessionStorage.removeItem(preferredKey);
  } catch {
    // Без хранилища при перезагрузке сработает обычная проверка сеанса.
  }
}

export function prefersMaintenanceService(): boolean {
  const proof = recentMaintenanceLink();
  try {
    return !!proof && window.sessionStorage.getItem(preferredKey) === proof;
  } catch {
    return false;
  }
}

// Адрес сервиса задаёт приложение. Значение из хранилища только сверяет текущее окно.
export function maintenanceRoute(separate: boolean) {
  return separate
    ? {
        baseUrl: window.location.origin + "/maintenance",
        redirect: "error" as const,
        mode: "same-origin" as const,
      }
    : {};
}

export async function verifyMaintenanceLink(
  expected: string,
  signal: AbortSignal,
): Promise<boolean> {
  if (!/^[a-f0-9]{64}$/.test(expected)) return false;
  const response = await documentFetch("/maintenance/v1/check", {
    method: "GET",
    cache: "no-store",
    credentials: "same-origin",
    mode: "same-origin",
    redirect: "error",
    referrerPolicy: "no-referrer",
    signal,
  });
  if (
    response.status === 200 &&
    response.headers.get("content-type")?.split(";")[0]?.trim() ===
      "text/plain" &&
    response.headers.get("content-length") === "64" &&
    !response.headers.has("content-encoding")
  )
    return (await response.text()) === expected && !signal.aborted;
  await response.body?.cancel();
  return false;
}
