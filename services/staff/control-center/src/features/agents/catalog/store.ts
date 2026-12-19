import { defineStore } from "pinia";
import { computed, ref } from "vue";

import { loadAgentCatalogPage } from "@/features/agents/catalog/api";
import type { Agent } from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";

function appendUnique(current: Agent[], incoming: Agent[]): Agent[] {
  const byRef = new Map(current.map((agent) => [agent.ref, agent]));
  for (const agent of incoming) byRef.set(agent.ref, agent);
  return [...byRef.values()];
}

export const useAgentCatalogStore = defineStore("agent-catalog", () => {
  const projectRef = ref("");
  const query = ref("");
  const pageSize = ref(20);
  const items = ref<Agent[]>([]);
  const nextPageToken = ref<string>();
  const loading = ref(false);
  const loadingMore = ref(false);
  const problem = ref<AppProblem>();
  const consumedPageTokens = new Set<string>();
  let generation = 0;

  const hasMore = computed(() => Boolean(nextPageToken.value));

  function applySnapshot(
    nextProjectRef: string,
    values: Agent[],
    nextPageTokenValue?: string,
    nextPageSize = pageSize.value,
  ): void {
    generation += 1;
    projectRef.value = nextProjectRef;
    query.value = "";
    pageSize.value = nextPageSize;
    items.value = appendUnique([], values);
    nextPageToken.value = undefined;
    nextPageToken.value = nextPageTokenValue;
    consumedPageTokens.clear();
    loading.value = false;
    loadingMore.value = false;
    problem.value = undefined;
  }

  async function load(
    nextProjectRef: string,
    nextQuery = "",
    retain = false,
    nextPageSize = pageSize.value,
  ): Promise<void> {
    const current = ++generation;
    const normalizedQuery = nextQuery.trim();
    const keepItems =
      retain &&
      projectRef.value === nextProjectRef &&
      query.value === normalizedQuery &&
      pageSize.value === nextPageSize;
    projectRef.value = nextProjectRef;
    query.value = normalizedQuery;
    pageSize.value = nextPageSize;
    if (!keepItems) items.value = [];
    nextPageToken.value = undefined;
    consumedPageTokens.clear();
    loading.value = true;
    loadingMore.value = false;
    problem.value = undefined;
    try {
      const page = await loadAgentCatalogPage({
        projectRef: nextProjectRef,
        query: normalizedQuery,
        pageSize: nextPageSize,
      });
      if (generation !== current) return;
      items.value = appendUnique([], page.items);
      nextPageToken.value = page.nextPageToken;
    } catch (error) {
      if (generation === current) problem.value = asProblem(error);
    } finally {
      if (generation === current) loading.value = false;
    }
  }

  async function loadMore(nextPageSize = pageSize.value): Promise<void> {
    const pageToken = nextPageToken.value;
    if (
      !pageToken ||
      loading.value ||
      loadingMore.value ||
      consumedPageTokens.has(pageToken)
    )
      return;

    const current = generation;
    const currentProjectRef = projectRef.value;
    const currentQuery = query.value;
    pageSize.value = nextPageSize;
    consumedPageTokens.add(pageToken);
    loadingMore.value = true;
    problem.value = undefined;
    try {
      const page = await loadAgentCatalogPage({
        projectRef: currentProjectRef,
        query: currentQuery,
        pageToken,
        pageSize: nextPageSize,
      });
      if (generation !== current) return;
      items.value = appendUnique(items.value, page.items);
      nextPageToken.value =
        page.nextPageToken && !consumedPageTokens.has(page.nextPageToken)
          ? page.nextPageToken
          : undefined;
    } catch (error) {
      if (generation === current) {
        consumedPageTokens.delete(pageToken);
        problem.value = asProblem(error);
      }
    } finally {
      if (generation === current) loadingMore.value = false;
    }
  }

  function prepareRefresh(retain = false): void {
    generation += 1;
    if (!retain) items.value = [];
    nextPageToken.value = undefined;
    consumedPageTokens.clear();
    loading.value = true;
    loadingMore.value = false;
    problem.value = undefined;
  }

  function clear(): void {
    generation += 1;
    projectRef.value = "";
    query.value = "";
    pageSize.value = 20;
    items.value = [];
    nextPageToken.value = undefined;
    loading.value = false;
    loadingMore.value = false;
    problem.value = undefined;
    consumedPageTokens.clear();
  }

  return {
    projectRef,
    query,
    pageSize,
    items,
    loading,
    loadingMore,
    problem,
    hasMore,
    nextPageToken,
    applySnapshot,
    load,
    loadMore,
    prepareRefresh,
    clear,
  };
});
