import { computed, watch } from "vue";
import { usePlatformStore } from "@/features/platform/store";
import { tabOwnerKey, useTabValue } from "@/shared/lib/tab-state";

export function useChatDebug() {
  const platform = usePlatformStore();
  const canDebug = computed(() => {
    const role = platform.bootstrap?.platformRole;
    return role === "OWNER" || role === "ADMINISTRATOR";
  });
  const debugMode = useTabValue(
    () =>
      tabOwnerKey(
        platform.bootstrap?.organizationRef,
        platform.bootstrap?.currentUser?.ref,
      ),
    () => "",
    "run-chat-debug",
    false,
    (value) => value === true,
  );
  watch(canDebug, (allowed) => {
    if (!allowed) debugMode.value = false;
  });
  return {
    canDebug,
    debugMode,
    chatDebug: computed(() => canDebug.value && debugMode.value),
  };
}
