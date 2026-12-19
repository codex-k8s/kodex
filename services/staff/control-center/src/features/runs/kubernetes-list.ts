interface Page<T> {
  items: T[];
  nextPageToken: string;
}

// При прокрутке продолжаем точную страницу. При сверке с сервером читаем
// открытое окно заново, чтобы удалённые или недоступные записи исчезли.
// Вызывающая сторона сверяет поколение чтения перед публикацией результата.
export async function readKubernetesList<T, P extends Page<T>>(
  previous: readonly T[],
  token: string,
  signal: AbortSignal,
  key: (item: T) => string,
  read: (cursor: string) => Promise<P>,
) {
  const minimum = token ? 0 : previous.length;
  const items = token ? [...previous] : [];
  const seen = new Set(items.map(key));
  const cursors = new Set<string>();
  let cursor = token;
  for (;;) {
    signal.throwIfAborted();
    if (cursor) cursors.add(cursor);
    const page = await read(cursor);
    signal.throwIfAborted();
    for (const item of page.items) {
      const ref = key(item);
      if (seen.has(ref)) throw new Error("Duplicate Kubernetes list item");
      seen.add(ref);
      items.push(item);
    }
    cursor = page.nextPageToken;
    if (cursor && (!page.items.length || cursors.has(cursor)))
      throw new Error("Kubernetes list cursor did not advance");
    if (!cursor || items.length >= minimum) return { ...page, items };
  }
}
