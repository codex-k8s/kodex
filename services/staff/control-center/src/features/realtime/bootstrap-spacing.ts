// Вкладки одного сайта получают разрешение начать полную синхронизацию
// по очереди. Никаких билетов, данных пользователя или снимков между ними
// не передаём. Узкая пауза разделяет только старты, не время жизни сокетов.
const intervalMs = 700;
const maximumWaitMs = 7500;

export function spaceBootstrapStarts(
  signal: AbortSignal,
): Promise<void> | undefined {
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
