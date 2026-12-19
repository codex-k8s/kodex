import {
  computed,
  inject,
  provide,
  shallowReactive,
  shallowRef,
  watch,
  type InjectionKey,
} from "vue";
import { useRoute } from "vue-router";

// Одна работа может быть видна в закреплениях и у цели запуска.
// При переходе сохраняем место клика, для прямой ссылки выбираем ветку цели.
function createSelection(currentPath: () => string) {
  const links = shallowReactive(new Map<symbol, number>());
  const preferred = shallowRef<symbol>();
  const current = computed(() => {
    if (preferred.value && links.has(preferred.value)) return preferred.value;
    let best: symbol | undefined;
    for (const [id, priority] of links) {
      if (!best || priority > (links.get(best) ?? 0)) best = id;
    }
    return best;
  });
  return { links, current, preferred, currentPath };
}
const key: InjectionKey<ReturnType<typeof createSelection>> =
  Symbol("chat-navigation");

export function provideChatSelection(currentPath: () => string) {
  provide(key, createSelection(currentPath));
}

export function sameChat(
  path: string,
  routePath: string,
  query: Record<string, unknown>,
) {
  const [pathname, search] = path.split("?");
  if (pathname !== routePath) return false;
  const params = new URLSearchParams(search);
  return [
    "chat",
    "targetType",
    "targetRef",
    "conversationRef",
    "sessionRef",
  ].every((name) => (query[name] ?? null) === params.get(name));
}

export function useChatSelection(
  path: () => string | undefined,
  priority: () => number,
) {
  const route = useRoute();
  const id = Symbol();
  const tree = inject(key);
  const matches = computed(() => {
    const url = path();
    return (
      !!url && sameChat(url, tree?.currentPath() ?? route.path, route.query)
    );
  });
  watch(
    [matches, priority],
    ([active, rank], _old, cleanup) => {
      if (!active || !tree) return;
      tree.links.set(id, rank);
      cleanup(() => {
        tree.links.delete(id);
        if (tree.preferred.value === id) tree.preferred.value = undefined;
      });
    },
    { immediate: true },
  );
  return {
    active: computed(() => (tree ? tree.current.value === id : matches.value)),
    choose: () => {
      if (tree) tree.preferred.value = id;
    },
  };
}
