import { onScopeDispose, ref, shallowRef, watch } from "vue";
import { AppProblem, asProblem } from "@/shared/api/problem";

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
) {
  const items = shallowRef<T[]>([]);
  const loading = ref(false);
  const cursor = ref<string>();
  const problem = shallowRef<AppProblem>();
  let request: AbortController | undefined;
  const visited = new Set<string>();

  async function load(more = false): Promise<void> {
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
      const page = await read(pageToken, signal);
      if (!current()) return;
      if (!more) visited.clear();
      if (pageToken) visited.add(pageToken);
      if (page.nextPageToken && visited.has(page.nextPageToken)) {
        throw new AppProblem({
          status: 502,
          code: "INVALID_CATALOG_CURSOR",
          retryable: true,
          kind: "unavailable",
        });
      }
      const accumulated = new Map(
        (more ? items.value : []).map((item) => [identity(item), item]),
      );
      for (const item of page.items) accumulated.set(identity(item), item);
      items.value = [...accumulated.values()];
      cursor.value = page.nextPageToken;
    } catch (error) {
      if (!current()) return;
      const issue = asProblem(error);
      if (
        issue.kind === "forbidden" ||
        issue.kind === "not-found" ||
        issue.kind === "unauthorized"
      ) {
        items.value = [];
        cursor.value = undefined;
      }
      problem.value = issue;
    } finally {
      if (current()) loading.value = false;
    }
  }
  watch(
    scope,
    () => {
      request?.abort();
      items.value = [];
      loading.value = false;
      problem.value = undefined;
      cursor.value = undefined;
      visited.clear();
      void load();
    },
    { immediate: true },
  );
  onScopeDispose(() => request?.abort());
  return { items, loading, cursor, problem, load };
}
