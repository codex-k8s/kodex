import { ref, shallowRef, watch } from "vue";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { readWithRetry } from "@/shared/api/read-retry";

type Page<T> = { items: T[]; nextPageToken?: string };

// Субъекты и членства приходят разными страницами. Для открытой карточки
// дочитываем только нужный список до точного совпадения. Основную страницу
// и её курсор это чтение не меняет.
export function useParticipantLookup<T>(
  target: () => { ref: string; cursor: string } | undefined,
  read: (cursor: string, signal: AbortSignal) => Promise<Page<T>>,
  subjectRef: (item: T) => string | undefined,
) {
  const found = shallowRef<T>();
  const loading = ref(false);
  const problem = shallowRef<AppProblem>();
  const attempt = ref(0);
  watch(
    [target, attempt],
    async ([request], _, onCleanup) => {
      found.value = undefined;
      problem.value = undefined;
      loading.value = !!request;
      if (!request) return;
      const controller = new AbortController();
      const signal = AbortSignal.any([controller.signal, ownerRequestSignal()]);
      signal.addEventListener(
        "abort",
        () => {
          found.value = undefined;
          problem.value = undefined;
          loading.value = false;
        },
        { once: true },
      );
      onCleanup(() => controller.abort());
      const seen = new Set<string>();
      let cursor: string | undefined = request.cursor;
      try {
        while (cursor) {
          const token: string = cursor;
          if (seen.has(token)) throw new Error("Repeated participant cursor");
          seen.add(token);
          const page: Page<T> = await readWithRetry(
            () => read(token, signal),
            undefined,
            signal,
          );
          signal.throwIfAborted();
          const item = page.items.find(
            (candidate) => subjectRef(candidate) === request.ref,
          );
          if (item) {
            found.value = item;
            break;
          }
          cursor = page.nextPageToken;
        }
      } catch (error) {
        if (!signal.aborted) problem.value = asProblem(error);
      } finally {
        if (!controller.signal.aborted) loading.value = false;
      }
    },
    { immediate: true },
  );
  return { found, loading, problem, retry: () => attempt.value++ };
}
