<script setup lang="ts">
import { Copy } from "@lucide/vue";
import { computed, onBeforeUnmount, onMounted, ref, useId, watch } from "vue";
import { useI18n } from "vue-i18n";

import { backupPlan } from "./backup-plan";
import MaintenanceBackup from "./MaintenanceBackup.vue";
import MaintenancePreparation from "./MaintenancePreparation.vue";
import MaintenanceServices from "./MaintenanceServices.vue";
import MaintenanceChannel from "./MaintenanceChannel.vue";
import { usePlatformStore } from "@/features/platform/store";
import { useRealtimeStore } from "@/features/realtime/store";
import type {
  MaintenanceState,
  RequestInstallationBackupRequest,
} from "@/shared/api/generated/openapi/types.gen";
import {
  preferMaintenanceService,
  recentMaintenanceLink,
  rememberMaintenanceLink,
  verifyMaintenanceLink,
} from "@/shared/api/maintenance-link";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import { idempotencyKey } from "@/shared/api/mutation";
import { AppProblem, asProblem } from "@/shared/api/problem";
import {
  requestConfirmation,
  type ConfirmationRequest,
} from "@/shared/ui/confirmation";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";

const props = defineProps<{ state: MaintenanceState }>();
const platform = usePlatformStore();
const preparing = ref(false);
const realtime = useRealtimeStore();
const { t } = useI18n();
const titleId = useId();
const confirming = ref(false);
const saving = ref(false);
const refreshing = ref(false);
const uncertain = ref(false);
const relay = ref<"manual" | "automatic" | undefined>(
  platform.administrationViaService ? "automatic" : undefined,
);
const handover = ref(false);
const returnFailed = ref(false);
// Только инициировавшая вкладка и только окно из подтверждённой квитанции.
const startingVersion = ref<number>();
const problem = ref<AppProblem>();
const readFailure = ref<AppProblem>();
const needsCheck = computed(() => uncertain.value || !!readFailure.value);
const throttled = computed(
  () => readFailure.value?.status === 429 && readFailure.value.retryable,
);
const retryable = computed(() => {
  const error = readFailure.value;
  return (
    throttled.value ||
    (!!error?.retryable && (error.status === 0 || error.status >= 500))
  );
});
// Дополнительное чтение только во время явного наблюдения. При потере связи
// прежний снимок скрыт. Проверка прав выполняется сервером при каждом чтении.
const watchingServices = ref(false);
const watchingBackup = ref(false);
const monitoring = computed(
  () =>
    ["REQUESTED", "APPLYING"].includes(props.state.availability?.step ?? "") ||
    watchingServices.value ||
    watchingBackup.value ||
    ["REQUESTED", "CREATING", "VERIFYING", "TESTING", "UNCONFIRMED"].includes(
      props.state.backup?.step ?? "",
    ),
);
const lastObservation = ref<Date>();
let failures = 0;
let scheduled = false;
const copyingVersion = ref(false);
const copiedVersion = ref<{ version: number; copied: boolean }>();
const maintenanceVersion = computed(() => {
  const { enabled, version } = props.state;
  if (
    enabled &&
    !saving.value &&
    !needsCheck.value &&
    Number.isSafeInteger(version) &&
    version > 0
  )
    return version;
  return undefined;
});
const actionLabel = computed(() =>
  t(
    props.state.enabled
      ? "administration.maintenance.resume"
      : "administration.maintenance.enable",
  ),
);
let refreshTimer: ReturnType<typeof setTimeout>;
let refreshRequested = false;
let mounted = true;
const panel = new AbortController();
let pendingRead: Promise<void> | undefined;
let expectedMode: boolean | undefined;
// Маркер ожидания остаётся внутри текущей панели. После обрыва проверяем
// состояние от сервера, не отправляя прежнюю команду повторно.
const pendingBackup = ref<{
  targetSha256: string;
  version: number;
  action: RequestInstallationBackupRequest["action"];
}>();

async function copyMaintenanceVersion(): Promise<void> {
  const version = maintenanceVersion.value;
  if (version === undefined || copyingVersion.value) return;
  copiedVersion.value = undefined;
  copyingVersion.value = true;
  let copied: boolean;
  try {
    await navigator.clipboard.writeText(String(version));
    copied = true;
  } catch {
    copied = false;
  }
  copyingVersion.value = false;
  if (mounted && maintenanceVersion.value === version)
    copiedVersion.value = { version, copied };
}

function scheduleRefresh(): void {
  if (!mounted || refreshing.value || saving.value || scheduled) return;
  // Не сдвигаем проверку при каждом событии в загруженной очереди.
  let delay = 400;
  if (readFailure.value) {
    if (!retryable.value) return;
    delay = Math.max(
      (readFailure.value.retryAfterSeconds ?? 0) * 1000,
      Math.min(30000, 2000 * 2 ** Math.min(failures - 1, 4)),
    );
  } else if (!refreshRequested) {
    if (!props.state.enabled && !monitoring.value) return;
    delay = monitoring.value ? 5000 : 10000;
  }
  scheduled = true;
  refreshTimer = setTimeout(() => void refresh(), delay);
}

function requestRefresh(): void {
  if (!refreshRequested && !readFailure.value) {
    clearTimeout(refreshTimer);
    scheduled = false;
  }
  refreshRequested = true;
  scheduleRefresh();
}

function observeServices(open: boolean): void {
  if (watchingServices.value === open) return;
  watchingServices.value = open;
  if (open) requestRefresh();
  else if (
    !monitoring.value &&
    !props.state.enabled &&
    !readFailure.value &&
    !refreshRequested
  ) {
    clearTimeout(refreshTimer);
    scheduled = false;
  }
}

// Перед переключением сверяем и независимый файл, и полномочия текущего пользователя.
// Повтор разрешён только для чтения. POST никогда не меняет адрес после отправки.
async function throughService() {
  const { channelFingerprint, version } = props.state;
  if (
    !props.state.enabled ||
    !channelFingerprint ||
    recentMaintenanceLink() !== channelFingerprint ||
    !(await verifyMaintenanceLink(
      channelFingerprint,
      AbortSignal.timeout(4000),
    )) ||
    !mounted
  )
    throw new Error("Maintenance channel verification failed");
  const actual = await platform.refreshMaintenance(true);
  if (
    !actual?.enabled ||
    actual.version !== version ||
    actual.channelFingerprint !== channelFingerprint ||
    actual.channelState !== "PROBE_REQUIRED" ||
    recentMaintenanceLink() !== channelFingerprint
  ) {
    relay.value = undefined;
    throw new Error("Maintenance window changed");
  }
  return actual;
}

async function observe(target?: "primary" | "service") {
  if (target) returnFailed.value = false;
  if (target === "service" || (!target && relay.value === "manual")) {
    const actual = await throughService();
    if (mounted) preferMaintenanceService(actual.channelFingerprint);
    relay.value = "manual";
    return actual;
  }
  try {
    const actual = await platform.refreshMaintenance();
    if (mounted) preferMaintenanceService();
    relay.value = undefined;
    return actual;
  } catch (error) {
    const failure = asProblem(error);
    if (
      (target === "primary" && !relay.value) ||
      !failure.retryable ||
      !(
        [502, 503, 504].includes(failure.status) ||
        (target === "primary" && failure.code === "MAINTENANCE_READ_MISMATCH")
      ) ||
      !props.state.channelFingerprint ||
      recentMaintenanceLink() !== props.state.channelFingerprint
    )
      throw error;
    try {
      const actual = await throughService();
      // После неудачного возврата оставляем проверенный канал до решения
      // оператора. Фоновое чтение не должно переключить его за спиной.
      if (target === "primary") {
        preferMaintenanceService(actual.channelFingerprint);
        relay.value = "manual";
        returnFailed.value = true;
      } else relay.value = "automatic";
      return actual;
    } catch (secondary) {
      if (
        target === "primary" ||
        [401, 403, 429].includes(asProblem(secondary).status)
      )
        throw secondary;
      throw error;
    }
  }
}

async function refresh(target?: "primary" | "service") {
  if (!mounted || refreshing.value || saving.value) return;
  clearTimeout(refreshTimer);
  scheduled = false;
  refreshRequested = false;
  let finish!: () => void;
  pendingRead = new Promise<void>((resolve) => {
    finish = resolve;
  });
  refreshing.value = true;
  const lifetime = ownerRequestSignal();
  try {
    const actual = await observe(target);
    if (target || relay.value) {
      handover.value = false;
      startingVersion.value = undefined;
    }
    if (pendingBackup.value) {
      const current = actual?.backup;
      if (!current) problem.value = undefined;
      else if (
        current.targetSha256 !== pendingBackup.value.targetSha256 ||
        current.version <= pendingBackup.value.version ||
        current.action !== pendingBackup.value.action
      ) {
        if (!problem.value || problem.value.retryable) showBackupConflict();
      } else if (problem.value?.retryable) problem.value = undefined;
      pendingBackup.value = undefined;
    }
    if (!actual?.backup) watchingBackup.value = false;
    if (!actual?.services) observeServices(false);
    if (!actual) return;
    lastObservation.value = new Date();
    failures = 0;
    readFailure.value = undefined;
    if (uncertain.value && actual.enabled === expectedMode)
      problem.value = undefined;
    expectedMode = undefined;
    uncertain.value = false;
    return actual;
  } catch (error) {
    // Прерывание чтения при перезагрузке не отзывает отметку той же вкладки.
    if (lifetime.aborted) return;
    const failure = asProblem(error);
    if (target === "service" && (failure.status !== 429 || !failure.retryable))
      startingVersion.value = undefined;
    if (
      target === "service" ||
      (relay.value === "manual" && failure.status !== 429)
    ) {
      relay.value = undefined;
      handover.value = failure.status !== 429;
      refreshRequested = true;
    }
    failures++;
    readFailure.value = failure;
    if (!retryable.value) {
      pendingBackup.value = undefined;
      rememberMaintenanceLink();
    }
  } finally {
    refreshing.value = false;
    pendingRead = undefined;
    finish();
    scheduleRefresh();
  }
}

function showModeConflict(): void {
  problem.value = new AppProblem({
    status: 412,
    code: "VERSION_MISMATCH",
    kind: "conflict",
    retryable: false,
    title: t("administration.maintenance.changedDuringConfirm"),
  });
}

function actionBlocked(requireMain = false): boolean {
  return (
    preparing.value ||
    (requireMain && !!relay.value) ||
    !mounted ||
    confirming.value ||
    saving.value ||
    refreshing.value ||
    needsCheck.value
  );
}

function showBackupConflict(): void {
  problem.value = new AppProblem({
    status: 412,
    code: "BACKUP_OFFER_CHANGED",
    kind: "conflict",
    retryable: false,
    title: t("administration.maintenance.backup.changed"),
  });
}

// Проверки продолжаются и при открытом окне. Принимаем ответ только
// после уже начатого чтения и только для всё ещё доступного предложения.
async function confirmCurrent(
  request: ConfirmationRequest,
  matches: () => boolean,
  conflict: () => void,
): Promise<boolean> {
  const change = new AbortController();
  const signal = AbortSignal.any([
    panel.signal,
    ownerRequestSignal(),
    change.signal,
  ]);
  const valid = () => !needsCheck.value && matches();
  if (signal.aborted || !valid()) return false;
  confirming.value = true;
  const stop = watch(
    valid,
    (current) => {
      if (!current) change.abort();
    },
    { flush: "sync" },
  );
  try {
    const agreed = await requestConfirmation(request, signal);
    if (agreed && pendingRead) await pendingRead;
    if (change.signal.aborted || !valid()) {
      if (mounted && !needsCheck.value) conflict();
      return false;
    }
    return agreed && !signal.aborted;
  } finally {
    stop();
    confirming.value = false;
  }
}

async function createBackup(
  action: RequestInstallationBackupRequest["action"],
): Promise<void> {
  if (actionBlocked()) return;
  const previous = props.state.backup;
  if (!previous) return;
  const { matches, confirmation, version, targetSha256 } = backupPlan(
    previous,
    action,
    t,
  );
  const preview = await refresh();
  if (!preview || actionBlocked()) return;
  if (!matches(preview)) return showBackupConflict();
  const selected = relay.value;
  const confirmedWindow = preview.version;
  const agreed = await confirmCurrent(
    confirmation,
    () =>
      selected === relay.value &&
      preview.channelFingerprint === props.state.channelFingerprint &&
      confirmedWindow === props.state.version &&
      matches(props.state),
    showBackupConflict,
  );
  if (!agreed || actionBlocked()) return;
  saving.value = true;
  problem.value = undefined;
  try {
    if (selected && !matches(await throughService())) {
      requestRefresh();
      return showBackupConflict();
    }
    if (!mounted) return;
    await platform.requestBackup(
      { action, targetSha256 },
      version,
      selected ? (preview.channelFingerprint ?? "") : false,
    );
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    saving.value = false;
    if (refreshRequested) scheduleRefresh();
  }
  pendingBackup.value = { version, targetSha256, action };
  await refresh();
}

async function changeMode(): Promise<void> {
  if (actionBlocked(true)) return;
  const { enabled, version } = props.state;
  const preview = await refresh();
  if (!preview || actionBlocked()) return;
  if (
    relay.value ||
    preview.enabled !== enabled ||
    preview.version !== version
  ) {
    showModeConflict();
    return;
  }
  const impact =
    preview.activeRuns !== undefined && preview.queuedRuns !== undefined
      ? t("administration.maintenance.impact", {
          active: preview.activeRuns,
          queued: preview.queuedRuns,
        })
      : t("administration.maintenance.countsUnavailable");
  const agreed = await confirmCurrent(
    {
      title: actionLabel.value,
      message:
        impact +
        " " +
        t(
          enabled
            ? "administration.maintenance.resumeConfirm"
            : "administration.maintenance.enableConfirm",
        ),
      confirmLabel: actionLabel.value,
    },
    () =>
      !relay.value &&
      props.state.version === version &&
      props.state.enabled === enabled &&
      props.state.activeRuns === preview.activeRuns &&
      props.state.queuedRuns === preview.queuedRuns,
    showModeConflict,
  );
  if (!agreed || actionBlocked(true)) return;
  if (props.state.version !== version) {
    showModeConflict();
    return;
  }

  problem.value = undefined;
  saving.value = true;
  try {
    const receipt = await platform.saveMaintenance(
      !enabled,
      version,
      idempotencyKey(),
    );
    if (mounted && !enabled && props.state.version === receipt)
      startingVersion.value = receipt;
  } catch (error) {
    problem.value = asProblem(error);
    uncertain.value = true;
    expectedMode = !enabled;
  } finally {
    saving.value = false;
  }
  lastObservation.value = undefined;
  if (uncertain.value) await refresh();
  else scheduleRefresh();
}

watch(
  () => props.state.version,
  (version) => {
    if (startingVersion.value !== version) startingVersion.value = undefined;
    handover.value = false;
  },
);
watch(
  () => props.state.enabled,
  () => scheduleRefresh(),
);
watch(
  () => realtime.maintenanceChangeSequence,
  (sequence) => {
    if (sequence > 0) requestRefresh();
  },
);
watch(
  () => realtime.platformState.state,
  (state) => {
    if (state === "live") requestRefresh();
  },
);
watch(
  () => realtime.platformSequence,
  () => {
    if (
      !props.state.enabled ||
      (props.state.activeRuns === 0 && props.state.queuedRuns === 0) ||
      uncertain.value
    )
      return;
    requestRefresh();
  },
);
onMounted(scheduleRefresh);
onBeforeUnmount(() => {
  mounted = false;
  panel.abort();
  clearTimeout(refreshTimer);
});
</script>

<template>
  <section class="panel maintenance-panel" :aria-labelledby="titleId">
    <header>
      <h2 :id="titleId">{{ $t("administration.maintenance.title") }}</h2>
      <StatusBadge
        v-if="needsCheck"
        state="UNKNOWN"
        tone="warning"
        :label="$t('administration.maintenance.unverified')"
      />
      <StatusBadge
        v-else
        :state="state.enabled ? 'MAINTENANCE' : 'READY'"
        :tone="state.enabled ? 'warning' : 'success'"
        :label="
          $t(
            state.enabled
              ? 'administration.maintenance.closed'
              : 'administration.maintenance.open',
          )
        "
      />
    </header>
    <p v-if="throttled" role="status">
      {{ t("administration.maintenance.throttled") }}
    </p>
    <p v-else-if="retryable && pendingBackup" role="status">
      {{ t("administration.maintenance.backup.waiting") }}
    </p>
    <p v-else-if="needsCheck" role="status">
      {{
        $t(
          retryable
            ? "administration.maintenance.reconnecting"
            : "administration.maintenance.checkRequired",
        )
      }}
    </p>
    <p v-else>
      {{
        $t(
          state.enabled
            ? "administration.maintenance.closedHint"
            : "administration.maintenance.openHint",
        )
      }}
    </p>
    <dl
      v-if="
        !needsCheck &&
        (state.enabled ||
          state.activeRuns !== undefined ||
          state.queuedRuns !== undefined)
      "
      aria-live="polite"
    >
      <div>
        <dt>{{ $t("administration.maintenance.active") }}</dt>
        <dd>{{ state.activeRuns ?? "—" }}</dd>
      </div>
      <div>
        <dt>{{ $t("administration.maintenance.queued") }}</dt>
        <dd>{{ state.queuedRuns ?? "—" }}</dd>
      </div>
      <div v-if="state.enabled">
        <dt>{{ $t("administration.maintenance.version") }}</dt>
        <dd class="maintenance-version-value">
          <code>{{ maintenanceVersion ?? "—" }}</code>
          <button
            v-if="maintenanceVersion !== undefined"
            class="icon-button"
            type="button"
            :aria-label="$t('administration.maintenance.copyVersion')"
            :title="$t('administration.maintenance.copyVersion')"
            :disabled="copyingVersion"
            @click="copyMaintenanceVersion"
          >
            <Copy :size="16" aria-hidden="true" />
          </button>
          <span
            v-if="copiedVersion && copiedVersion.version === maintenanceVersion"
            class="maintenance-copy-feedback"
          >
            {{
              $t(
                copiedVersion.copied
                  ? "administration.maintenance.versionCopied"
                  : "administration.maintenance.versionCopyFailed",
              )
            }}
          </span>
        </dd>
      </div>
    </dl>
    <p v-if="relay && !needsCheck && returnFailed" role="alert">
      {{ t("administration.maintenance.returnFailed") }}
    </p>
    <p v-else-if="relay && !needsCheck" role="status">
      {{ t("administration.maintenance.viaService") }}
    </p>
    <p v-if="handover && !relay && !needsCheck && state.enabled" role="alert">
      {{ t("administration.maintenance.transferFailed") }}
    </p>
    <MaintenanceBackup
      v-if="!needsCheck && state.backup"
      :value="state.backup"
      :busy="saving || confirming || refreshing || preparing"
      :open="watchingBackup"
      @observe="
        watchingBackup = $event;
        if ($event) requestRefresh();
      "
      @request="createBackup"
    />
    <MaintenanceServices
      v-if="!needsCheck && state.services"
      :services="state.services"
      :open="watchingServices"
      :observed="lastObservation"
      @observe="observeServices"
    >
      <MaintenancePreparation
        v-if="watchingServices && state.availability"
        :state="state"
        :busy="refreshing || saving || confirming"
        :separate="!!relay"
        :refresh="() => refresh()"
        @lock="preparing = $event"
      />
    </MaintenanceServices>
    <MaintenanceChannel
      v-if="state.channelState && (!readFailure || retryable)"
      :state="state"
      :disconnected="!!readFailure && !throttled"
      :routing="!relay && !needsCheck"
      :automatic="startingVersion === state.version"
      :busy="refreshing || saving || confirming || preparing"
      @transfer="
        handover = false;
        refresh('service');
      "
    />
    <ProblemNotice
      v-if="!retryable && (readFailure || problem)"
      :problem="readFailure ?? problem"
      :fallback-key="
        !readFailure && problem?.code === 'BACKUP_OFFER_CHANGED'
          ? 'administration.maintenance.backup.changed'
          : undefined
      "
      compact
    />
    <footer>
      <button
        class="button"
        :disabled="refreshing || saving || confirming || preparing || throttled"
        :aria-busy="refreshing || undefined"
        @click="refresh()"
      >
        {{ $t("administration.maintenance.reconcile") }}
      </button>
      <button
        v-if="relay"
        class="button"
        type="button"
        :disabled="refreshing || saving || confirming || preparing || throttled"
        @click="refresh('primary')"
      >
        {{ t("administration.maintenance.returnToPrimary") }}
      </button>
      <button
        v-else-if="!needsCheck"
        class="button button--primary"
        type="button"
        :aria-disabled="
          confirming || saving || refreshing || preparing || undefined
        "
        :aria-busy="saving || refreshing || undefined"
        @click="changeMode"
      >
        {{ actionLabel }}
      </button>
    </footer>
  </section>
</template>

<style scoped>
.maintenance-panel {
  display: grid;
  min-width: 0;
  gap: 12px;
}
.maintenance-panel header,
.maintenance-panel dl {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 8px 20px;
}
.maintenance-panel h2,
.maintenance-panel p,
.maintenance-panel dl,
.maintenance-panel dd {
  margin: 0;
}
.maintenance-panel dt {
  color: var(--muted);
}
.maintenance-panel dd {
  font-weight: 600;
}
.maintenance-version-value {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.maintenance-copy-feedback {
  font-size: 0.875rem;
  font-weight: 400;
}
.maintenance-panel footer {
  display: flex;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: 8px;
}
.maintenance-panel button[aria-disabled="true"] {
  cursor: wait;
  opacity: 0.6;
}
</style>
