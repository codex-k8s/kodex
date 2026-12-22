<script setup lang="ts">
import { Copy } from "@lucide/vue";
import { computed, onBeforeUnmount, onMounted, ref, useId, watch } from "vue";
import { useI18n } from "vue-i18n";

import MaintenanceBackup from "./MaintenanceBackup.vue";
import MaintenanceServices from "./MaintenanceServices.vue";
import MaintenanceChannel from "./MaintenanceChannel.vue";
import { usePlatformStore } from "@/features/platform/store";
import { useRealtimeStore } from "@/features/realtime/store";
import type {
  MaintenanceState,
  RequestInstallationBackupRequest,
} from "@/shared/api/generated/openapi/types.gen";
import { rememberMaintenanceLink } from "@/shared/api/maintenance-link";
import { idempotencyKey } from "@/shared/api/mutation";
import { AppProblem, asProblem } from "@/shared/api/problem";
import { requestConfirmation } from "@/shared/ui/confirmation";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";

const props = defineProps<{ state: MaintenanceState }>();
const platform = usePlatformStore();
const realtime = useRealtimeStore();
const { t } = useI18n();
const titleId = useId();
const confirming = ref(false);
const saving = ref(false);
const refreshing = ref(false);
const uncertain = ref(false);
const problem = ref<AppProblem>();
const readFailure = ref<AppProblem>();
const needsCheck = computed(() => uncertain.value || !!readFailure.value);
const retryable = computed(() => {
  const error = readFailure.value;
  return !!error?.retryable && (error.status === 0 || error.status >= 500);
});
// Дополнительное чтение только во время явного наблюдения. При потере связи
// прежний снимок скрыт. Проверка прав выполняется сервером при каждом чтении.
const watchingServices = ref(false);
const watchingBackup = ref(false);
const monitoring = computed(
  () =>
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
    delay = Math.min(30000, 2000 * 2 ** Math.min(failures - 1, 4));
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

async function refresh() {
  if (!mounted || refreshing.value || saving.value) return;
  clearTimeout(refreshTimer);
  scheduled = false;
  refreshRequested = false;
  refreshing.value = true;
  try {
    const actual = await platform.refreshMaintenance();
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
    failures++;
    readFailure.value = asProblem(error);
    if (!retryable.value) {
      pendingBackup.value = undefined;
      rememberMaintenanceLink();
    }
  } finally {
    refreshing.value = false;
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

function actionBlocked(): boolean {
  return (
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

async function createBackup(
  action: RequestInstallationBackupRequest["action"],
): Promise<void> {
  if (actionBlocked()) return;
  const previous = props.state.backup;
  if (!previous) return;
  const { version, targetSha256 } = previous;
  const prefix = "administration.maintenance.backup.";
  function matches(value?: MaintenanceState) {
    const offer = value?.backup;
    return (
      !!offer &&
      offer.version === version &&
      offer.targetSha256 === targetSha256 &&
      Number.isSafeInteger(version) &&
      version > 0 &&
      /^[a-f0-9]{64}$/.test(targetSha256) &&
      ["READY", "SUCCEEDED", "FAILED"].includes(offer.step) &&
      Date.parse(offer.offeredUntil) > Date.now()
    );
  }
  const preview = await refresh();
  if (!preview || actionBlocked()) return;
  if (!matches(preview)) return showBackupConflict();
  confirming.value = true;
  const agreed = await requestConfirmation({
    title: t(prefix + action),
    confirmLabel: t(prefix + action),
    message:
      (previous.step === "FAILED" && previous.problem === "RECEIPT_REQUIRED"
        ? t(prefix + "expiredCheck") + " "
        : "") +
      t(prefix + "confirm", { target: targetSha256 }) +
      " " +
      t(prefix + (action === "CREATE_AND_TEST" ? "testImpact" : "skipImpact")),
  });
  confirming.value = false;
  if (!agreed || !mounted || needsCheck.value) return;
  if (refreshing.value || !matches(props.state)) return showBackupConflict();
  saving.value = true;
  problem.value = undefined;
  try {
    await platform.requestBackup({ action, targetSha256 }, version);
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    saving.value = false;
  }
  pendingBackup.value = { version, targetSha256, action };
  await refresh();
}

async function changeMode(): Promise<void> {
  if (actionBlocked()) return;
  const { enabled, version } = props.state;
  const preview = await refresh();
  if (!preview || actionBlocked()) return;
  if (preview.enabled !== enabled || preview.version !== version) {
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
  confirming.value = true;
  const agreed = await requestConfirmation({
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
  });
  confirming.value = false;
  if (!agreed || actionBlocked()) return;
  if (props.state.version !== version) {
    showModeConflict();
    return;
  }

  problem.value = undefined;
  saving.value = true;
  try {
    await platform.saveMaintenance(!enabled, version, idempotencyKey());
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
    <p v-if="retryable && pendingBackup" role="status">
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
    <MaintenanceBackup
      v-if="!needsCheck && state.backup"
      :value="state.backup"
      :busy="saving || confirming || refreshing"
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
    />
    <MaintenanceChannel
      v-if="state.channelState && (!readFailure || retryable)"
      :state="state"
      :disconnected="!!readFailure"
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
        :disabled="refreshing || saving || confirming"
        :aria-busy="refreshing || undefined"
        @click="refresh"
      >
        {{ $t("administration.maintenance.reconcile") }}
      </button>
      <button
        v-if="!needsCheck"
        class="button button--primary"
        type="button"
        :aria-disabled="confirming || saving || refreshing || undefined"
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
