import {
  computed,
  onScopeDispose,
  ref,
  shallowRef,
  watch,
  type Ref,
} from "vue";
import type { IntegrationConnection } from "@/shared/api/generated/openapi/types.gen";
import { ownerInvalidationSignal } from "@/shared/api/owner-lifetime";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { selectedProjectRef } from "@/shared/project-context";

interface GrantDirectory {
  connections: Record<string, IntegrationConnection>;
  integrationRealtimeRevision: number;
  integrationConnectionNextPageToken?: string;
  readConnection(ref: string, cache: boolean): Promise<IntegrationConnection>;
}

// Первая страница каталога не определяет доступность строки со следующей
// страницы. Мастер и фильтр проверяют свой выбор отдельно от общего курсора.
export function useGrantConnection(
  directory: GrantDirectory,
  unavailable: Readonly<Ref<boolean>>,
) {
  const key = ref("");
  const loading = ref(false);
  const problem = shallowRef<AppProblem>();
  const detail = shallowRef<IntegrationConnection>();
  const owner = ownerInvalidationSignal();
  let generation = 0;
  let project: string | undefined;

  function clear() {
    generation++;
    key.value = "";
    detail.value = undefined;
    problem.value = undefined;
    loading.value = false;
  }

  function accept(value: IntegrationConnection) {
    if (
      value.ref !== key.value ||
      unavailable.value ||
      owner.aborted ||
      project !== selectedProjectRef()
    )
      return;
    if (value.version >= (detail.value?.version ?? 0)) detail.value = value;
  }

  async function refresh() {
    const current = ++generation;
    const target = key.value;
    loading.value = true;
    problem.value = undefined;
    try {
      const fresh = await directory.readConnection(target, false);
      if (current !== generation) return;
      if (
        fresh.ref !== target ||
        fresh.version <
          Math.max(
            detail.value?.version ?? 0,
            directory.connections[target]?.version ?? 0,
          )
      )
        throw new Error("Integration grant connection readback mismatch");
      accept(fresh);
    } catch (error) {
      if (current !== generation) return;
      detail.value = undefined;
      problem.value = asProblem(error);
    } finally {
      if (current === generation) {
        loading.value = false;
        if (project !== selectedProjectRef()) clear();
      }
    }
  }

  async function select(target: string) {
    clear();
    if (!target || owner.aborted || unavailable.value) return;
    project = selectedProjectRef();
    key.value = target;
    await refresh();
  }

  watch([unavailable, () => directory.integrationRealtimeRevision], () => {
    if (!key.value) return;
    if (unavailable.value || project !== selectedProjectRef()) return clear();
    const entry = directory.connections[key.value];
    if (entry && entry.version >= (detail.value?.version ?? 0)) {
      generation++;
      problem.value = undefined;
      loading.value = false;
      accept(entry);
    } else if (entry || directory.integrationConnectionNextPageToken) {
      void refresh();
    } else clear();
  });
  owner.addEventListener("abort", clear, { once: true });
  onScopeDispose(() => {
    owner.removeEventListener("abort", clear);
    clear();
  });
  const selected = computed(() =>
    unavailable.value ? undefined : detail.value,
  );
  return { key, loading, problem, selected, select, accept };
}
