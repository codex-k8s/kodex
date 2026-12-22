// Только открытый отпечаток проверочного файла для той же вкладки. Не подтверждает полномочия.
const key = "kodex.maintenance.check";
const lifetime = 10 * 60 * 1000;

export function rememberMaintenanceLink(proof?: string): void {
  try {
    if (proof && /^[a-f0-9]{64}$/.test(proof))
      window.sessionStorage.setItem(key, String(Date.now()) + "." + proof);
    else window.sessionStorage.removeItem(key);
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
