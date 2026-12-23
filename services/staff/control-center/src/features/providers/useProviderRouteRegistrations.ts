import { onScopeDispose, ref, shallowRef, watch } from "vue";
import { idempotencyKey } from "@/shared/api/mutation";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import {
  cancelProviderRouteRegistration,
  listProviderRouteRegistrations,
} from "./route-registration-api";
import type { ProviderRouteRegistration } from "./route-registration";

export function useProviderRouteRegistrations(
  owner: () => string,
  enabled: () => boolean,
  onPublished?: () => void,
) {
  const items = shallowRef<ProviderRouteRegistration[]>([]);
  const canDecide = ref(false);
  const loading = ref(false);
  const problem = shallowRef<AppProblem>();
  const cancelProblem = shallowRef<AppProblem>();
  const cancellingRef = ref<string>();
  let timer: ReturnType<typeof setTimeout> | undefined;
  let listRequest: AbortController | undefined;
  let cancelRequest: AbortController | undefined;
  let cancelAttempt: { ref: string; version: number; key: string } | undefined;

  function invalidateListing(): void {
    clearTimeout(timer);
    timer = undefined;
    listRequest?.abort();
    listRequest = undefined;
    loading.value = false;
  }

  function reset(): void {
    invalidateListing();
    cancelRequest?.abort();
    cancelRequest = undefined;
    cancelAttempt = undefined;
    canDecide.value = false;
    items.value = [];
    problem.value = undefined;
    cancelProblem.value = undefined;
    cancellingRef.value = undefined;
  }

  async function refresh(): Promise<void> {
    if (!enabled() || listRequest) return;
    clearTimeout(timer);
    const request = new AbortController();
    listRequest = request;
    loading.value = true;
    problem.value = undefined;
    try {
      const readback = await listProviderRouteRegistrations(request.signal);
      if (listRequest === request) {
        const published = readback.items.some(
          (entry) =>
            entry.state === "PUBLISHED" &&
            items.value.some(
              (known) =>
                known.ref === entry.ref &&
                known.registrationSha256 === entry.registrationSha256 &&
                known.version < entry.version &&
                known.state !== "PUBLISHED",
            ),
        );
        items.value = readback.items;
        canDecide.value = readback.canDecide;
        if (published) onPublished?.();
      }
    } catch (error) {
      if (listRequest === request) {
        canDecide.value = false;
        const failure = asProblem(error);
        if (failure.status === 401 || failure.status === 403) items.value = [];
        problem.value = failure;
      }
    } finally {
      if (listRequest === request) {
        invalidateListing();
        scheduleReadback();
      }
    }
  }

  function scheduleReadback(): void {
    if (
      !enabled() ||
      !items.value.some((item) =>
        [
          "SUBMITTED",
          "APPROVED",
          "APPLYING",
          "RECONCILIATION_REQUIRED",
        ].includes(item.state),
      )
    )
      return;
    timer = setTimeout(
      () => {
        if (typeof document !== "undefined" && document.hidden)
          scheduleReadback();
        else void refresh();
      },
      problem.value ? 30000 : 10000,
    );
  }

  function accept(item: ProviderRouteRegistration): void {
    if (!enabled()) return;
    invalidateListing();
    const current = items.value.find((known) => known.ref === item.ref);
    if (!current) items.value = [item, ...items.value];
    else if (item.version >= current.version)
      items.value = items.value.map((known) =>
        known.ref === item.ref ? item : known,
      );
    scheduleReadback();
  }

  async function cancel(item: ProviderRouteRegistration): Promise<void> {
    if (
      !enabled() ||
      cancelRequest ||
      item.state !== "SUBMITTED" ||
      !items.value.includes(item)
    )
      return;
    const request = new AbortController();
    cancelRequest = request;
    cancellingRef.value = item.ref;
    cancelProblem.value = undefined;
    try {
      if (
        cancelAttempt?.ref !== item.ref ||
        cancelAttempt.version !== item.version
      )
        cancelAttempt = {
          ref: item.ref,
          version: item.version,
          key: idempotencyKey(),
        };
      const cancelled = await cancelProviderRouteRegistration(
        item,
        cancelAttempt.key,
        request.signal,
      );
      if (cancelRequest !== request) return;
      cancelAttempt = undefined;
      accept(cancelled);
    } catch (error) {
      if (cancelRequest !== request) return;
      cancelProblem.value = asProblem(error);
      // Применение решения оператора могло опередить отмену.
      invalidateListing();
      void refresh();
    } finally {
      if (cancelRequest === request) {
        cancelRequest = undefined;
        cancellingRef.value = undefined;
      }
    }
  }

  watch(
    [owner, enabled],
    () => {
      reset();
      void refresh();
    },
    { immediate: true, flush: "sync" },
  );
  onScopeDispose(reset);

  return {
    items,
    canDecide,
    loading,
    problem,
    cancelProblem,
    cancellingRef,
    refresh,
    accept,
    cancel,
  };
}
