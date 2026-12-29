import type {
  ChatRoom,
  ChatRoomMessage,
  ChatRoomMember,
} from "@/shared/api/generated/openapi/types.gen";

// До совместного обновления сервера и PWA отсутствие поля сохраняет прежний
// выбор адресатов. Полученный пустой список не разрешает ни одного запуска.
export function canLaunch(room: ChatRoom, ref: string) {
  const allowed = room.launchableAgentRefs;
  return (
    allowed === undefined || (Array.isArray(allowed) && allowed.includes(ref))
  );
}

export function recipients(
  mentions: string[],
  reply?: ChatRoomMessage,
): string[] {
  return [
    ...new Set(reply?.fromAgent ? [...mentions, reply.authorRef] : mentions),
  ];
}
export function lookup(members: ChatRoomMember[], ref: string) {
  return members.find((member) => member.ref === ref)?.name;
}

export const roomImageLimit = 10;

export function acceptsImages(files: File[]) {
  return (
    files.filter(
      (file) =>
        file.type.startsWith("image/") ||
        /\.(?:png|jpe?g|gif|webp|bmp|heic|avif|svg|tiff?)$/iu.test(file.name),
    ).length <= roomImageLimit
  );
}

export function mergeRows<T extends { ref: string }>(
  current: T[],
  incoming: T[],
): T[] {
  return [
    ...new Map(
      [...current, ...incoming].map((item) => [item.ref, item]),
    ).values(),
  ];
}

// При обновлении перепроверяем все видимые страницы. Старые строки исчезают,
// даже если первая страница после отзыва прав осталась без изменений.
export async function readWindow<T extends { ref: string }>(
  read: (cursor?: string) => Promise<{ items: T[]; nextCursor: string }>,
  minimum: number,
  signal: AbortSignal,
) {
  let cursor: string | undefined;
  let items: T[] = [];
  const seen = new Set<string>();
  do {
    signal.throwIfAborted();
    const page = await read(cursor);
    signal.throwIfAborted();
    items = mergeRows(items, page.items);
    cursor = page.nextCursor;
    if (cursor && seen.has(cursor))
      throw new Error("Repeated chat room cursor");
    seen.add(cursor);
  } while (cursor && items.length < minimum);
  return { items, cursor };
}

// У всех сообщений беседы одно окно просмотра. Выбор меняется при нажатии,
// до завершения запроса, чтобы запоздавший ответ не перекрыл новый снимок.
export function createRoomGallery() {
  let dismiss: (() => void) | undefined;
  return {
    select(close: () => void) {
      if (dismiss !== close) dismiss?.();
      dismiss = close;
    },
    release(close: () => void) {
      if (dismiss === close) dismiss = undefined;
    },
  };
}
