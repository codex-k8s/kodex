<script setup lang="ts">
import { onBeforeUnmount, ref, shallowRef, watch } from "vue";
import { useI18n } from "vue-i18n";
import { usePlatformStore } from "@/features/platform/store";
import { getAdministration } from "@/shared/api/generated/openapi/sdk.gen";
import type {
  MaintenanceState,
  ReleaseUpdateStatus,
  RequestInstallationBackupRequest,
} from "@/shared/api/generated/openapi/types.gen";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import {
  maintenanceRoute,
  recentMaintenanceLink,
  rememberMaintenanceLink,
  verifyMaintenanceLink,
} from "@/shared/api/maintenance-link";
import { acceptMaintenanceRead } from "@/shared/api/maintenance-observation";
import { asProblem } from "@/shared/api/problem";
import {
  requestConfirmation,
  resolveConfirmation,
} from "@/shared/ui/confirmation";
import { backupPlan } from "./backup-plan";
import { isReleaseReport } from "@/features/realtime/release-update-observation";
import ReleaseUpdatePanel from "./ReleaseUpdatePanel.vue";
import MaintenanceBackup from "./MaintenanceBackup.vue";
import MaintenancePreparation from "./MaintenancePreparation.vue";
import MaintenanceServices from "./MaintenanceServices.vue";

const props = defineProps<{
  expected: string;
  verifiedAt: Date;
  resuming?: boolean;
}>();
const emit = defineEmits<{
  activity: [verify: (() => Promise<boolean>) | undefined, busy: boolean];
}>();
const { t } = useI18n();
const platform = usePlatformStore();
const preparing = ref(false);
const snapshot = shallowRef<MaintenanceState>();
const release = shallowRef<ReleaseUpdateStatus>();
const observed = ref<Date>();
const servicesOpen = ref(false);
const backupOpen = ref(true);
const busy = ref(false);
const notice = ref<string>();
const unavailable = ref<string>();
const scope = ownerRequestSignal();
let read: AbortController | undefined;
let expiry: number;
let confirming = false;
let disposed = false;

// Связь с проверочным файлом не подтверждает доступ к панели.
// Удерживаем оператора здесь только по свежему ответу с проверенными правами.
watch(
  [snapshot, busy, preparing],
  ([state, saving, applying]) =>
    !disposed &&
    emit("activity", state ? verifyReturn : undefined, saving || applying),
  { flush: "sync" },
);

function clear() {
  read?.abort();
  window.clearTimeout(expiry);
  snapshot.value = undefined;
  release.value = undefined;
  unavailable.value = "auth.maintenanceNoAccess";
  if (confirming) resolveConfirmation(false);
}

scope.addEventListener("abort", clear, { once: true });
onBeforeUnmount(() => {
  disposed = true;
  emit("activity", undefined, false);
  scope.removeEventListener("abort", clear);
  clear();
});

// Отметка вкладки не выдаёт полномочий. Читаем состояние без заполнения
// основного приложения, для каждой команды повторяем обе проверки.
async function observe(probe = false) {
  const expected = props.expected;
  if (disposed || scope.aborted || recentMaintenanceLink() !== expected) {
    clear();
    return;
  }
  read?.abort();
  const controller = new AbortController();
  read = controller;
  const signal = AbortSignal.any([
    scope,
    controller.signal,
    AbortSignal.timeout(6000),
  ]);
  try {
    if (probe && !(await verifyMaintenanceLink(expected, signal))) {
      if (!controller.signal.aborted) clear();
      return;
    }
    const { data, response } = await getAdministration({
      ...maintenanceRoute(true),
      signal,
      cache: "no-store",
    });
    if (controller.signal.aborted) return;
    const state = data?.maintenance;
    if (
      signal.aborted ||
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
      clear();
      if ([502, 503, 504].includes(response?.status ?? 0))
        unavailable.value = "auth.maintenanceGatewayUnavailable";
      return;
    }
    if (!acceptMaintenanceRead(snapshot.value, state)) {
      clear();
      return;
    }
    window.clearTimeout(expiry);
    expiry = window.setTimeout(clear, 18000);
    observed.value = new Date();
    unavailable.value = undefined;
    // Обновляем отчёт только по авторизованному чтению окна. Сам факт
    // доступности проверочного файла не разрешает работу с комплектом.
    // При автоматическом восстановлении входа форма могла бы исчезнуть
    // прямо во время выбора файлов. Для неё нужен явный переход оператора.
    release.value =
      props.resuming && isReleaseReport(data?.releaseUpdate)
        ? data.releaseUpdate
        : undefined;
    snapshot.value = state;
    return state;
  } catch {
    if (!controller.signal.aborted) clear();
  }
}

watch(
  [() => props.expected, () => props.verifiedAt],
  ([expected], previous) => {
    if (previous[0] !== expected) {
      clear();
      unavailable.value = undefined;
    }
    if (!busy.value || confirming) void observe();
  },
  { immediate: true },
);

// При возвращении из отдельного окна основной маршрут должен сам подтвердить
// состояние операций. Успех проверки сеанса не подтверждает их результат.
async function verifyReturn(): Promise<boolean> {
  const unavailableForReturn = () =>
    busy.value || preparing.value || disposed || scope.aborted;
  const previous = snapshot.value;
  if (!previous || unavailableForReturn()) return false;
  const signal = AbortSignal.any([scope, AbortSignal.timeout(6000)]);
  try {
    const { data, response } = await getAdministration({
      signal,
      cache: "no-store",
    });
    if (signal.aborted || unavailableForReturn() || !snapshot.value)
      return false;
    if ([401, 403].includes(response?.status ?? 0)) {
      rememberMaintenanceLink();
      clear();
      return true;
    }
    if (
      !data ||
      response?.status !== 200 ||
      recentMaintenanceLink() !== props.expected
    )
      return false;
    const main = data.maintenance;
    if (!acceptMaintenanceRead(snapshot.value, main)) return false;
    if (!main || !main.enabled || main.version > previous.version) {
      // Права отозваны или окно уже закрыто. Старые операции больше не доступны.
      if (main && main.version <= previous.version) return false;
      rememberMaintenanceLink();
      clear();
      return true;
    }
    return (
      main.channelState === "PROBE_REQUIRED" &&
      main.channelFingerprint === props.expected
    );
  } catch {
    return false;
  }
}

async function createBackup(
  action: RequestInstallationBackupRequest["action"],
) {
  const original = snapshot.value;
  if (busy.value || preparing.value || !original?.backup) return;
  const plan = backupPlan(original.backup, action, t);
  function matches(current?: MaintenanceState) {
    return (
      current?.version === original?.version &&
      current?.channelFingerprint === original?.channelFingerprint &&
      plan.matches(current)
    );
  }
  busy.value = true;
  notice.value = undefined;
  const changed = "administration.maintenance.backup.changed";
  try {
    if (!matches(await observe(true))) {
      notice.value = changed;
      return;
    }
    confirming = true;
    const stop = watch(
      snapshot,
      (current) => {
        if (!matches(current)) {
          notice.value = changed;
          resolveConfirmation(false);
        }
      },
      { flush: "sync" },
    );
    const agreed = await requestConfirmation(plan.confirmation);
    stop();
    confirming = false;
    if (!agreed) return;
    if (!matches(await observe(true)) || !matches(snapshot.value)) {
      notice.value = changed;
      return;
    }
    try {
      await platform.requestBackup(
        { action, targetSha256: plan.targetSha256 },
        plan.version,
        original.channelFingerprint ?? "",
      );
    } catch (error) {
      if ([401, 403].includes(asProblem(error).status)) {
        rememberMaintenanceLink();
        clear();
        return;
      }
    }
    // Потеря ответа не означает отказа. Даже при 202 читаем сохранённое состояние.
    const current = (await observe(true))?.backup;
    if (
      !current ||
      current.version <= plan.version ||
      current.action !== action ||
      current.targetSha256 !== plan.targetSha256
    )
      notice.value = "auth.maintenanceUnconfirmed";
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <section
    v-if="snapshot && (snapshot.services?.length || snapshot.backup || release)"
    class="recovery"
    :aria-label="t('auth.maintenanceService')"
  >
    <p v-if="notice && snapshot.backup" role="alert">{{ t(notice) }}</p>
    <MaintenanceBackup
      v-if="snapshot.backup"
      :value="snapshot.backup"
      :open="backupOpen"
      :busy="busy || preparing"
      @observe="backupOpen = $event"
      @request="createBackup"
    />
    <MaintenanceServices
      v-if="snapshot.services?.length"
      :services="snapshot.services"
      :observed="observed"
      :open="servicesOpen"
      @observe="servicesOpen = $event"
    >
      <MaintenancePreparation
        v-if="servicesOpen && snapshot.availability"
        :state="snapshot"
        :busy="busy"
        separate
        :refresh="() => observe(true)"
        @lock="preparing = $event"
      />
    </MaintenanceServices>
    <ReleaseUpdatePanel v-if="release" :update="release" />
  </section>
  <p v-else-if="unavailable" class="recovery-notice" role="status">
    {{ t(unavailable) }}
  </p>
  <p v-else-if="!snapshot" class="recovery-notice" role="status">
    {{ t("auth.checking") }}
  </p>
</template>

<style scoped>
.recovery-notice {
  width: 100%;
  margin: 0;
  color: var(--muted);
}
.recovery {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 12px;
  min-width: 0;
  width: 100%;
  text-align: start;
  overflow-wrap: anywhere;
}
</style>
