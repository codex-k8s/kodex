export function revealChatRow(element: HTMLElement): () => void {
  const tree = element.closest(".chat-navigation");
  const panel = element.closest(".sidebar");
  if (!tree || !panel) return () => {};
  // Ветки выше выбранного чата загружаются независимо и меняют его положение.
  // После первого действия пользователя оставляем прокрутку под его управлением.
  const input = new AbortController();
  let frame: number | undefined;
  const reveal = () => {
    frame = undefined;
    // При откреплении открытого чата выбор переходит к строке под
    // сотрудником. Соседнее закрепление с фокусом должно остаться видно.
    const focused =
      element.ownerDocument.activeElement?.closest(".chat-nav-row");
    if (focused && focused !== element && tree.contains(focused)) {
      stop();
      return;
    }
    element.scrollIntoView({ block: "nearest", inline: "nearest" });
  };
  const observer = new ResizeObserver(() => {
    // Прокрутка может изменить размеры панели. Не меняем их в том же
    // цикле, в котором браузер рассылает уведомления о размерах.
    if (!input.signal.aborted) frame ??= requestAnimationFrame(reveal);
  });
  function stop() {
    if (frame !== undefined) cancelAnimationFrame(frame);
    observer.disconnect();
    input.abort();
  }
  for (const event of ["wheel", "touchstart", "pointerdown", "keydown"]) {
    panel.addEventListener(event, stop, {
      passive: true,
      signal: input.signal,
    });
  }
  observer.observe(tree);
  observer.observe(panel);
  return stop;
}
