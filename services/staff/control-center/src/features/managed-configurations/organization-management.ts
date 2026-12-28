import { computed, ref, shallowRef, watch } from "vue";
import { usePlatformStore } from "@/features/platform/store";
import { queryEffectiveAccess } from "@/shared/api/generated/openapi/sdk.gen";
import { requestSignal } from "@/shared/api/client";
import { csrfToken } from "@/shared/api/mutation";
import { asProblem, unwrap, type AppProblem } from "@/shared/api/problem";

// Просмотр каталога не даёт права менять определения организации.
export function useOrganizationManagement(active: () => boolean) {
  const platform = usePlatformStore();
  const allowed = ref(false);
  const pending = ref(false);
  const problem = shallowRef<AppProblem>();
  const attempt = ref(0);
  watch(
    [
      active,
      () => platform.bootstrap?.organizationRef,
      () => platform.bootstrap?.currentUser.ref,
      () => platform.bootstrap?.platformRole,
      attempt,
    ] as const,
    ([enabled, organizationRef], _, onCleanup) => {
      allowed.value = false;
      problem.value = undefined;
      pending.value = false;
      if (!enabled || !organizationRef) return;
      pending.value = true;
      const controller = new AbortController();
      onCleanup(() => controller.abort());
      void (async () => {
        try {
          const { data } = await unwrap(
            queryEffectiveAccess({
              body: {
                target: {
                  kind: "ORGANIZATION",
                  resourceKind: "ORGANIZATION",
                  resourceRef: organizationRef,
                },
                permissionKeys: ["organization.manage"],
              },
              headers: { "X-CSRF-Token": csrfToken() },
              signal: requestSignal(controller.signal),
            }),
          );
          if (controller.signal.aborted) return;
          const [decision] = data.items;
          allowed.value =
            data.items.length === 1 &&
            decision?.permissionKey === "organization.manage" &&
            decision.target.kind === "ORGANIZATION" &&
            decision.target.resourceRef === organizationRef &&
            decision.decision === "ALLOWED";
        } catch (error) {
          if (!controller.signal.aborted) problem.value = asProblem(error);
        } finally {
          if (!controller.signal.aborted) pending.value = false;
        }
      })();
    },
    { immediate: true, flush: "sync" },
  );
  return {
    allowed,
    pending: computed(() => active() && (!platform.bootstrap || pending.value)),
    problem,
    retry: () => attempt.value++,
  };
}
