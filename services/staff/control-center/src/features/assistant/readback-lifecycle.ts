import { watch, type Ref, type WatchSource } from "vue";

import { ownerInvalidationSignal } from "@/shared/api/owner-lifetime";
import { AppProblem } from "@/shared/api/problem";

type AssistantReadbackBinding<Target, Result> = {
  loading: Ref<boolean>;
  problem: Ref<boolean>;
  reset: () => void;
  read: (target: Target, signal: AbortSignal) => Promise<Result>;
  apply: (target: Target, result: Result) => void;
  restore?: (target: Target) => boolean;
};

// Проверку точного ресурса выполняет apply только после проверки отмены чтения.
export function watchAssistantReadback<Target extends object, Result>(
  target: WatchSource<Target | undefined>,
  binding: AssistantReadbackBinding<Target, Result>,
): () => Promise<void> {
  let refresh: (() => Promise<void>) | undefined;
  watch(
    target,
    (value, _previous, onCleanup) => {
      binding.reset();
      binding.loading.value = false;
      binding.problem.value = false;
      if (!value) return;
      const controller = new AbortController();
      const owner = ownerInvalidationSignal();
      const revoked = () => {
        controller.abort();
        binding.reset();
        binding.problem.value = false;
        binding.loading.value = false;
      };
      owner.addEventListener("abort", revoked, { once: true });
      const closed = () => controller.signal.aborted;
      let generation = 0;
      onCleanup(() => {
        owner.removeEventListener("abort", revoked);
        controller.abort();
        refresh = undefined;
      });
      refresh = async () => {
        if (closed()) return;
        const attempt = ++generation;
        const stale = () => closed() || generation !== attempt;
        binding.loading.value = true;
        let received = false;
        try {
          const result = await binding.read(value, controller.signal);
          if (stale()) return;
          received = true;
          binding.apply(value, result);
          binding.problem.value = false;
        } catch (error) {
          if (stale()) return;
          // Не оставляем ссылку на недоступный ресурс или на неподтверждённую цель.
          if (
            received ||
            (error instanceof AppProblem &&
              [401, 403, 404, 410].includes(error.status))
          )
            binding.reset();
          binding.problem.value = true;
        } finally {
          if (!stale()) binding.loading.value = false;
        }
      };
      if (!binding.restore?.(value)) void refresh();
    },
    { immediate: true },
  );
  return async () => {
    await refresh?.();
  };
}
