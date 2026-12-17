import { computed, watch } from "vue";
import { usePlatformStore } from "@/features/platform/store";
import { useTabValue } from "@/shared/lib/tab-state";

export function useChatDebug(owner: () => string) {
  const platform = usePlatformStore();
  const canDebug = computed(() => {
    const role = platform.bootstrap?.platformRole;
    return role === "OWNER" || role === "ADMINISTRATOR";
  });
  const debugMode = useTabValue(
    owner,
    () => "",
    "run-chat-debug",
    false,
    (value) => value === true,
  );
  watch(
    [canDebug, debugMode],
    ([allowed]) => {
      if (!allowed) debugMode.value = false;
    },
    { immediate: true, flush: "sync" },
  );
  return {
    canDebug,
    debugMode,
    chatDebug: computed(() => canDebug.value && debugMode.value),
  };
}
