// Вкладки одного сайта получают разрешение начать полную синхронизацию
// по очереди. Никаких билетов, данных пользователя или снимков между ними
// не передаём. Узкая пауза разделяет только старты, не время жизни сокетов.
// При массовом восстановлении вкладок API также обслуживает текущие
// команды и события. Ограничиваем ожидание, даже если одна вкладка зависла.

export function spaceBootstrapStarts(
  signal: AbortSignal,
  resuming: boolean,
): Promise<void> | undefined {
  const intervalMs = resuming ? 1500 : 700;
  const maximumWaitMs = resuming ? 14_000 : 7500;
  let locks: LockManager | undefined;
  try {
    locks = (navigator as Partial<Navigator>).locks;
  } catch {
    return;
  }
  if (!locks || signal.aborted) return;
  const manager = locks;
  return new Promise<void>((ready) => {
    const waiter = new AbortController();
    function cancel() {
      waiter.abort();
      finish();
    }
    function finish() {
      signal.removeEventListener("abort", cancel);
      window.clearTimeout(timeout);
      ready();
    }
    // Замороженная вкладка может не выпустить блокировку вовремя.
    // Ожидание ограничено. Актуальность подписки проверяет вызывающий.
    const timeout = window.setTimeout(cancel, maximumWaitMs);
    signal.addEventListener("abort", cancel, { once: true });
    try {
      void manager
        .request("kodex.realtime.bootstrap", { signal: waiter.signal }, () => {
          if (waiter.signal.aborted) return;
          finish();
          return new Promise<void>((release) =>
            window.setTimeout(release, intervalMs),
          );
        })
        .catch(finish);
    } catch {
      finish();
    }
  });
}
