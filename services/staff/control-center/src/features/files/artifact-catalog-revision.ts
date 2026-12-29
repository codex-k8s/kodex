import { computed, onMounted, onBeforeUnmount, watch } from "vue";
import { supportViewRef } from "@/shared/api/support-context";
import { usePlatformStore } from "@/features/platform/store";

// При общей навигации по структуре нет фильтра по одному проекту.
export function useArtifactCatalogRevision(project: () => string | undefined) {
  const platform = usePlatformStore();
  return computed(() => {
    const projectRef = project();
    const snapshot = platform.realtimeSnapshot("ARTIFACT", projectRef);
    return [
      snapshot?.scopeKey ?? "",
      snapshot?.artifactGeneration ?? "",
      // После отзыва за пределами первой страницы меняется только счётчик.
      snapshot?.total ?? "",
      snapshot?.nextPageToken ?? "",
      ...Object.values(platform.artifacts)
        .filter((artifact) => !projectRef || artifact.projectRef === projectRef)
        .sort((left, right) => left.ref.localeCompare(right.ref))
        .map((artifact) => `${artifact.ref}:${String(artifact.version)}`),
    ].join("|");
  });
}

// В режиме просмотра нет подписки WebSocket. После возвращения проверяем
// только открытую папку или поиск, сохраняя пользовательский запрос.
export function onSupportFilesResume(refresh: () => void) {
  function visible() {
    if (!document.hidden) refresh();
  }
  onMounted(() => document.addEventListener("visibilitychange", visible));
  onBeforeUnmount(() =>
    document.removeEventListener("visibilitychange", visible),
  );
}

// Сигнал поступает раз в цикл проверки режима. Из другой области его не принимаем.
export function onSupportFilesVerified(refresh: () => void) {
  const view = supportViewRef();
  if (!view) return;
  const platform = usePlatformStore();
  watch(
    () => platform.supportVerification,
    () => {
      if (view === supportViewRef() && !document.hidden) refresh();
    },
  );
}

// Начинаем с первой страницы, так как отзыв сдвигает все последующие курсоры.
// Останавливаемся на уже открытом объёме. Применяется только целый результат.
export async function readVisiblePages<T>(
  count: number,
  signal: AbortSignal,
  load: (
    cursor: string | undefined,
    size: number,
  ) => Promise<{
    items: readonly T[];
    nextCursor?: string | null;
    total?: number;
  }>,
) {
  const items: T[] = [];
  const consumed = new Set<string>();
  let cursor: string | undefined;
  let total: number | undefined;
  do {
    if (cursor) consumed.add(cursor);
    const page = await load(cursor, Math.min(100, count - items.length));
    signal.throwIfAborted();
    items.push(...page.items);
    total = page.total;
    cursor = page.nextCursor || undefined;
    if (
      (cursor && (!page.items.length || consumed.has(cursor))) ||
      (total !== undefined && total < items.length)
    )
      throw new Error("Invalid file page sequence");
  } while (cursor && items.length < count);
  return { items, nextCursor: cursor, total, consumed };
}
