<script setup lang="ts">
import { Copy } from "@lucide/vue";
import { computed, onBeforeUnmount, ref, useId, watch } from "vue";
import { useI18n } from "vue-i18n";

import { usePlatformStore } from "@/features/platform/store";
import { useRealtimeStore } from "@/features/realtime/store";
import type { MaintenanceState } from "@/shared/api/generated/openapi/types.gen";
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
const copyingVersion = ref(false);
const copiedVersion = ref<{ version: number; copied: boolean }>();
const maintenanceVersion = computed(() => {
  const { enabled, version } = props.state;
  if (
    enabled &&
    !saving.value &&
    !uncertain.value &&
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
  if (!mounted || !refreshRequested || refreshing.value || saving.value) return;
  clearTimeout(refreshTimer);
  refreshTimer = setTimeout(() => void refresh(), 400);
}

function requestRefresh(): void {
  refreshRequested = true;
  scheduleRefresh();
}

async function refresh(): Promise<void> {
  if (!mounted || refreshing.value || saving.value) return;
  clearTimeout(refreshTimer);
  refreshRequested = false;
  refreshing.value = true;
  try {
    const actual = await platform.refreshMaintenance();
    if (uncertain.value && actual?.enabled === expectedMode)
      problem.value = undefined;
    expectedMode = undefined;
    uncertain.value = false;
  } catch (error) {
    if (uncertain.value) problem.value = asProblem(error);
  } finally {
    refreshing.value = false;
    scheduleRefresh();
  }
}

async function changeMode(): Promise<void> {
  if (confirming.value || saving.value || refreshing.value || uncertain.value)
    return;
  const { enabled, version } = props.state;
  confirming.value = true;
  const agreed = await requestConfirmation({
    title: actionLabel.value,
    message: t(
      enabled
        ? "administration.maintenance.resumeConfirm"
        : "administration.maintenance.enableConfirm",
    ),
    confirmLabel: actionLabel.value,
  });
  confirming.value = false;
  if (!mounted || !agreed) return;
  if (props.state.version !== version) {
    problem.value = new AppProblem({
      status: 412,
      code: "VERSION_MISMATCH",
      kind: "conflict",
      retryable: false,
      title: t("administration.maintenance.changedDuringConfirm"),
    });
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
  if (uncertain.value) await refresh();
  else scheduleRefresh();
}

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
    <p>
      {{
        $t(
          state.enabled
            ? "administration.maintenance.closedHint"
            : "administration.maintenance.openHint",
        )
      }}
    </p>
    <dl v-if="state.enabled" aria-live="polite">
      <div>
        <dt>{{ $t("administration.maintenance.active") }}</dt>
        <dd>{{ state.activeRuns ?? "—" }}</dd>
      </div>
      <div>
        <dt>{{ $t("administration.maintenance.queued") }}</dt>
        <dd>{{ state.queuedRuns ?? "—" }}</dd>
      </div>
      <div>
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
    <ProblemNotice v-if="problem" :problem="problem" compact />
    <footer>
      <button
        class="button"
        :class="{ 'button--primary': !uncertain }"
        type="button"
        :aria-disabled="confirming || saving || refreshing || undefined"
        :aria-busy="saving || refreshing || undefined"
        @click="uncertain ? refresh() : changeMode()"
      >
        {{
          uncertain ? $t("administration.maintenance.reconcile") : actionLabel
        }}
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
}
.maintenance-panel button[aria-disabled="true"] {
  cursor: wait;
  opacity: 0.6;
}
</style>
