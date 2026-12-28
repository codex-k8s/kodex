import {
  computed,
  onScopeDispose,
  shallowRef,
  shallowReactive,
  watch,
  type ComputedRef,
} from "vue";
import * as api from "@/shared/api/kubernetes-file-input";
import type { KubernetesFileCleanupReadback } from "@/shared/api/generated/openapi/types.gen";
import { canRepairFileCleanup } from "@/shared/lib/kubernetes-file-input";
import { idempotencyKey } from "@/shared/api/mutation";
import { ownerInvalidationSignal } from "@/shared/api/owner-lifetime";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import type { KubernetesFileContext } from "./kubernetes-file-input";
// Храним только ключи неподтверждённых операций в пределах текущей сессии.
// Обновление списка может временно размонтировать даже открытую панель.
const attempts = new WeakMap<AbortSignal, Map<string, string>>();

function pendingRepairs(owner: AbortSignal) {
  const existing = attempts.get(owner);
  if (existing) return existing;
  const keys = shallowReactive(new Map<string, string>());
  attempts.set(owner, keys);
  owner.addEventListener("abort", () => keys.clear(), { once: true });
  return keys;
}

// Отдельное чтение не наследует provenance из props. Неизвестный POST сверяется один раз без повторной записи.
export function useKubernetesFileCleanup(
  context: ComputedRef<KubernetesFileContext & { sourceRef: string }>,
  port: Pick<
    typeof api,
    "readKubernetesFileCleanup" | "repairKubernetesFileCleanup"
  > = api,
) {
  const current = shallowRef<KubernetesFileCleanupReadback>(),
    problem = shallowRef<AppProblem>(),
    busy = shallowRef(false),
    closed = shallowRef(false),
    owner = ownerInvalidationSignal();
  let generation = 0,
    controller: AbortController | undefined;
  const pending = pendingRepairs(owner);
  const identity = computed(() =>
    JSON.stringify([context.value.invocationRef, context.value.sourceRef]),
  );
  const uncertain = computed(() => pending.has(identity.value));
  function acknowledge(key: string) {
    if (key && pending.get(identity.value) === key)
      pending.delete(identity.value);
  }
  const inactive = computed(() => closed.value || owner.aborted);
  const canRepair = computed(
    () =>
      !inactive.value &&
      !busy.value &&
      !uncertain.value &&
      !!current.value &&
      canRepairFileCleanup(current.value.cleanupView),
  );
  function cancel() {
    generation++;
    controller?.abort();
    controller = undefined;
  }
  function active(id: number) {
    return !inactive.value && id === generation;
  }
  function close() {
    closed.value = true;
    cancel();
    current.value = undefined;
    problem.value = undefined;
    busy.value = false;
  }
  owner.addEventListener("abort", close, { once: true });
  onScopeDispose(() => {
    owner.removeEventListener("abort", close);
    close();
  });
  async function refresh() {
    if (inactive.value || busy.value) return;
    cancel();
    const id = generation,
      selected = { ...context.value };
    controller = new AbortController();
    const signal = AbortSignal.any([controller.signal, owner]);
    busy.value = true;
    problem.value = undefined;
    const pendingKey = pending.get(identity.value) ?? "";
    // Даже пока read in flight не показывается ранее разрешённый статус.
    current.value = undefined;
    try {
      const result = await port.readKubernetesFileCleanup(
        selected.invocationRef,
        selected.sourceRef,
        signal,
        pendingKey,
      );
      if (active(id)) {
        current.value = result;
        if (result.cleanupReceipt) acknowledge(pendingKey);
      }
    } catch (error) {
      if (active(id)) {
        current.value = undefined;
        problem.value = asProblem(error);
      }
    } finally {
      if (active(id)) busy.value = false;
    }
  }
  async function repair(
    confirm: (
      view: KubernetesFileCleanupReadback["cleanupView"],
      signal: AbortSignal,
    ) => Promise<boolean>,
  ) {
    if (!canRepair.value || !current.value) return;
    cancel();
    const id = generation,
      selected = { ...context.value },
      view = current.value.cleanupView;
    controller = new AbortController();
    const signal = AbortSignal.any([controller.signal, owner]);
    busy.value = true;
    let confirmed = false;
    try {
      confirmed = await confirm(view, signal);
    } finally {
      if (!confirmed && active(id)) busy.value = false;
    }
    if (!confirmed || !active(id)) return;
    if (uncertain.value) {
      busy.value = false;
      return;
    }
    const pendingKey = idempotencyKey();
    pending.set(identity.value, pendingKey);
    problem.value = undefined;
    try {
      const result = await port.repairKubernetesFileCleanup(
        selected.invocationRef,
        view,
        signal,
        pendingKey,
      );
      if (active(id)) {
        current.value = result;
        if (result.cleanupReceipt) acknowledge(pendingKey);
      }
    } catch (error) {
      if (!active(id)) return;
      current.value = undefined;
      problem.value = asProblem(error);
      try {
        const result = await port.readKubernetesFileCleanup(
          selected.invocationRef,
          selected.sourceRef,
          signal,
          pendingKey,
        );
        if (active(id)) {
          current.value = result;
          if (result.cleanupReceipt) {
            acknowledge(pendingKey);
            problem.value = undefined;
          }
        }
      } catch (error) {
        if (active(id)) {
          current.value = undefined;
          problem.value = asProblem(error);
        }
      }
    } finally {
      if (active(id)) busy.value = false;
    }
  }
  watch(
    [
      () => context.value.invocationRef,
      () => context.value.runRef,
      () => context.value.nodeRef,
      () => context.value.sourceRef,
    ],
    () => {
      cancel();
      current.value = undefined;
      problem.value = undefined;
      busy.value = false;
      void refresh();
    },
    { immediate: true, flush: "sync" },
  );
  return {
    current,
    problem,
    busy,
    uncertain,
    inactive,
    canRepair,
    refresh,
    repair,
  };
}
