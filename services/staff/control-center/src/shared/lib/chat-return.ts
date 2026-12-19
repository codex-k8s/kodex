// Восстанавливаем только контекст конкретного маршрута. Ссылки не дают прав
// на запуск или чтение. Отсутствие одной части пары исключает обе.
export function appendChatReturn(
  path: string,
  input: URLSearchParams,
  result: URLSearchParams,
): void {
  const field = (key: string) => {
    const values = input.getAll(key);
    return values.length === 1 ? values[0] : undefined;
  };
  if (
    /^\/(?:chats\/kodex|projects\/[A-Za-z0-9_-]+\/chats\/assistant)\/?$/.test(
      path,
    )
  ) {
    const dialog = field("conversationRef");
    if (dialog && /^cnv_[A-Za-z0-9_-]{1,120}$/.test(dialog))
      result.set("conversationRef", dialog);
    return;
  }
  if (!/^\/(?:projects\/[A-Za-z0-9_-]+\/)?runs\/[A-Za-z0-9_-]+\/?$/.test(path))
    return;
  if (field("chat") === "1") result.set("chat", "1");
  if (!/\/runs\/new\/?$/.test(path)) {
    const session = field("sessionRef");
    if (session && /^ses_[A-Za-z0-9_-]{1,124}$/.test(session))
      result.set("sessionRef", session);
    const node = field("nodeRef");
    if (node && /^nod_[A-Za-z0-9_-]{1,124}$/.test(node))
      result.set("nodeRef", node);
    return;
  }
  if (!path.startsWith("/projects/")) return;
  const type = field("targetType");
  const ref = field("targetRef");
  if (
    type &&
    ref &&
    ((type === "AGENT" && /^agt_[A-Za-z0-9_-]{1,124}$/.test(ref)) ||
      (type === "WORKFLOW" && /^wfl_[A-Za-z0-9_-]{1,124}$/.test(ref)))
  ) {
    result.set("targetType", type);
    result.set("targetRef", ref);
  }
}
