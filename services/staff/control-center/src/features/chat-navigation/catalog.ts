import { onScopeDispose, ref, shallowRef, watch } from "vue";
import { AppProblem, asProblem } from "@/shared/api/problem";
import { chatReadRecovery } from "./read-recovery";

interface TreePage<T> {
  items: T[];
  nextPageToken?: string;
}

// Запрос дерева принадлежит открытой ветке и текущему владельцу интерфейса.
export function useChatTreePage<T>(
  scope: () => string,
  read: (
    cursor: string | undefined,
    signal: AbortSignal,
  ) => Promise<TreePage<T>>,
  identity: (item: T) => string,
  recover = chatReadRecovery(),
) {
  const items = shallowRef<T[]>([]);
  const loading = ref(false);
  const cursor = ref<string>();
  const problem = shallowRef<AppProblem>();
  let request: AbortController | undefined;
  let visited = new Set<string>();
  let refresh: ReturnType<typeof setTimeout> | undefined;

  function invalidate(): void {
    clearTimeout(refresh);
    refresh = setTimeout(() => {
      refresh = undefined;
      void load();
    }, 400);
  }

  async function load(more = false, initial = false): Promise<void> {
    const currentScope = scope();
    if (!currentScope || (more && (loading.value || !cursor.value))) return;
    request?.abort();
    request = new AbortController();
    const signal = request.signal;
    const current = () => !signal.aborted && scope() === currentScope;
    const pageToken = more ? cursor.value : undefined;
    loading.value = true;
    problem.value = undefined;
    try {
      // Обновление дерева после переподключения сохраняет объём открытой
      // ветки. Заменяем строки только после проверки всех страниц окна.
      const minimum = more ? 0 : items.value.length;
      const accumulated = new Map(
        (more ? items.value : []).map((item) => [identity(item), item]),
      );
      const seen = new Set<string>(more ? visited : []);
      let next = pageToken;
      do {
        if (next) seen.add(next);
        const page = await read(next, signal);
        if (!current()) return;
        const before = accumulated.size;
        for (const item of page.items) accumulated.set(identity(item), item);
        next = page.nextPageToken;
        if (next && (seen.has(next) || accumulated.size === before)) {
          throw new AppProblem({
            status: 502,
            code: "INVALID_CATALOG_CURSOR",
            retryable: true,
            kind: "unavailable",
          });
        }
      } while (next && accumulated.size < minimum);
      visited = seen;
      items.value = [...accumulated.values()];
      cursor.value = next;
    } catch (error) {
      if (!current()) return;
      const issue = asProblem(error);
      if (more && issue.status === 412) {
        await load();
        return;
      }
      if (
        issue.kind === "forbidden" ||
        issue.kind === "not-found" ||
        issue.kind === "unauthorized"
      ) {
        items.value = [];
        cursor.value = undefined;
      }
      problem.value = issue;
      if (initial)
        recover?.(issue, signal, async () => {
          if (current() && refresh === undefined) await load();
        });
    } finally {
      if (current()) loading.value = false;
    }
  }
  watch(
    scope,
    () => {
      clearTimeout(refresh);
      refresh = undefined;
      request?.abort();
      items.value = [];
      loading.value = false;
      problem.value = undefined;
      cursor.value = undefined;
      visited.clear();
      void load(false, true);
    },
    { immediate: true },
  );
  onScopeDispose(() => {
    clearTimeout(refresh);
    request?.abort();
  });
  return { items, loading, cursor, problem, load, invalidate };
}
