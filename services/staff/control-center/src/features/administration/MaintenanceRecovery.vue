<script setup lang="ts">
import { ref, shallowRef, watch } from "vue";
import { useI18n } from "vue-i18n";
import { getAdministration } from "@/shared/api/generated/openapi/sdk.gen";
import type { MaintenanceState } from "@/shared/api/generated/openapi/types.gen";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import {
  maintenanceRoute,
  recentMaintenanceLink,
  rememberMaintenanceLink,
} from "@/shared/api/maintenance-link";
import MaintenanceBackup from "./MaintenanceBackup.vue";
import MaintenanceServices from "./MaintenanceServices.vue";

const props = defineProps<{ expected: string; verifiedAt: Date }>();
const { t } = useI18n();
const snapshot = shallowRef<Pick<MaintenanceState, "services" | "backup">>();
const observed = ref<Date>();
const servicesOpen = ref(false);
const backupOpen = ref(true);

// У окна нет прав. Каждая сверка требует отдельного ответа шлюза с действующей
// сессией. До восстановления входа не заполняем store и не создаём команды.
watch(
  [() => props.expected, () => props.verifiedAt],
  async ([expected, verifiedAt], previous, cleanup) => {
    if (previous[0] !== expected) snapshot.value = undefined;
    const controller = new AbortController();
    const invalidate = () => {
      controller.abort();
      snapshot.value = undefined;
    };
    const timer = window.setTimeout(invalidate, 18000);
    const scope = ownerRequestSignal();
    scope.addEventListener("abort", invalidate, { once: true });
    cleanup(() => {
      controller.abort();
      window.clearTimeout(timer);
      scope.removeEventListener("abort", invalidate);
    });
    const signal = AbortSignal.any([
      controller.signal,
      AbortSignal.timeout(6000),
    ]);
    try {
      if (scope.aborted || recentMaintenanceLink() !== expected)
        return invalidate();
      const { data, response } = await getAdministration({
        ...maintenanceRoute(true),
        signal,
        cache: "no-store",
      });
      if (controller.signal.aborted) return;
      if (signal.aborted) return invalidate();
      const state = data?.maintenance;
      if (
        response?.status !== 200 ||
        !state?.enabled ||
        state.channelState !== "PROBE_REQUIRED" ||
        state.channelFingerprint !== expected ||
        !Number.isSafeInteger(state.version) ||
        state.version <= 0 ||
        recentMaintenanceLink() !== expected
      ) {
        if (
          [200, 401, 403].includes(response?.status ?? 0) &&
          recentMaintenanceLink() === expected
        )
          rememberMaintenanceLink();
        return invalidate();
      }
      snapshot.value = { services: state.services, backup: state.backup };
      observed.value = verifiedAt;
    } catch {
      if (!controller.signal.aborted) invalidate();
    }
  },
  { immediate: true },
);
</script>

<template>
  <section
    v-if="snapshot?.services?.length || snapshot?.backup"
    class="recovery"
  >
    <strong>{{ t("auth.maintenanceReadOnly") }}</strong>
    <MaintenanceBackup
      v-if="snapshot.backup"
      :value="snapshot.backup"
      :open="backupOpen"
      busy
      read-only
      @observe="backupOpen = $event"
    />
    <MaintenanceServices
      v-if="snapshot.services?.length"
      :services="snapshot.services"
      :observed="observed"
      :open="servicesOpen"
      @observe="servicesOpen = $event"
    />
  </section>
</template>

<style scoped>
.recovery {
  display: grid;
  gap: 12px;
  min-width: 0;
  width: 100%;
  text-align: start;
  overflow-wrap: anywhere;
}
</style>
