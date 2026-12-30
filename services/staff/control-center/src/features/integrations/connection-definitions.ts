import { computed, shallowRef, watch } from "vue";
import type { IntegrationDefinition } from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { selectedProjectRef } from "@/shared/project-context";
import { loadShippedIntegrationDefinitions } from "./definition-lookup";

type Catalog = Readonly<Record<string, IntegrationDefinition>>;

// Снимок ограничивает подключения и пакеты независимо. Запрашиваем только
// недостающие строки для текущего набора подключений, не меняя каталог и курсор.
export function useConnectionDefinitions(
  catalog: () => Catalog,
  keys: () => string[],
  revision: () => number,
  owner: AbortSignal,
) {
  const extra = shallowRef<Catalog>({});
  const problem = shallowRef<AppProblem>();
  const retry = shallowRef(0);
  const missing = computed(() =>
    [...new Set(keys().filter((key) => !Object.hasOwn(catalog(), key)))].sort(),
  );
  watch(
    [() => missing.value.join("|"), revision, retry],
    async (_value, _old, onCleanup) => {
      extra.value = {};
      problem.value = undefined;
      if (owner.aborted || !missing.value.length) return;
      const scope = selectedProjectRef();
      const request = new AbortController();
      const signal = AbortSignal.any([owner, request.signal]);
      const current = () => !signal.aborted && scope === selectedProjectRef();
      onCleanup(() => request.abort());
      try {
        const matches = await loadShippedIntegrationDefinitions(
          missing.value,
          undefined,
          signal,
        );
        if (current())
          extra.value = Object.fromEntries(
            matches.map((item) => [item.key, item]),
          );
      } catch (error) {
        if (current()) problem.value = asProblem(error);
      }
    },
    { immediate: true },
  );
  return {
    definitions: computed(() => ({ ...extra.value, ...catalog() })),
    problem,
    retry: () => {
      retry.value += 1;
    },
  };
}
