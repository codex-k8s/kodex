<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { useI18n } from "vue-i18n";

import { usePlatformStore } from "@/features/platform/store";
import type { MaintenanceState } from "@/shared/api/generated/openapi/types.gen";
import {
  maintenanceServiceNames,
  validAvailabilityChanges,
} from "@/shared/api/maintenance-observation";
import {
  requestConfirmation,
  resolveConfirmation,
} from "@/shared/ui/confirmation";

const props = defineProps<{
  state: MaintenanceState;
  busy: boolean;
  separate: boolean;
  refresh: () => Promise<MaintenanceState | undefined>;
}>();
const emit = defineEmits<{ lock: [value: boolean] }>();
const { t } = useI18n();
const platform = usePlatformStore();
const prefix = "administration.maintenance.preparation.";
const plan = computed(() => props.state.availability);
const locked = ref(false);
const notice = ref<string>();
let disposed = false;
let dialog = false;

function matches(state: MaintenanceState) {
  const proposal = state.availability;
  const rows = state.services;
  if (
    !proposal ||
    !Array.isArray(rows) ||
    proposal.step !== "READY" ||
    !Number.isSafeInteger(proposal.version) ||
    proposal.version < 1 ||
    !/^[0-9a-f]{64}$/.test(proposal.planSha256) ||
    !(Date.parse(proposal.offeredUntil) > Date.now()) ||
    rows.length !== maintenanceServiceNames.length ||
    !maintenanceServiceNames.every((name) =>
      rows.some((row) => row.service === name),
    ) ||
    !rows.every((row) => row.status === "READY" || row.status === "INTERVAL")
  )
    return false;
  const changes = proposal.changes;
  return (
    validAvailabilityChanges(changes) &&
    changes.length > 0 &&
    changes.length === rows.filter((row) => row.status === "INTERVAL").length &&
    changes.every(
      (item) =>
        item.status === "PENDING" &&
        rows.some(
          (row) =>
            row.service === item.service &&
            row.status === "INTERVAL" &&
            row.minReadySeconds === item.beforeSeconds,
        ),
    )
  );
}

onBeforeUnmount(() => {
  disposed = true;
  if (dialog) resolveConfirmation(false);
  if (locked.value) emit("lock", false);
});

async function request() {
  const original = plan.value;
  if (!original || locked.value || props.busy || !matches(props.state)) return;
  const { version, planSha256 } = original;
  const separate = props.separate;
  const window = props.state.version;
  const fingerprint = props.state.channelFingerprint;
  function same(state?: MaintenanceState) {
    return (
      !disposed &&
      props.separate === separate &&
      !!state &&
      state.version === window &&
      state.channelFingerprint === fingerprint &&
      state.availability?.version === version &&
      state.availability.planSha256 === planSha256 &&
      matches(state)
    );
  }
  locked.value = true;
  emit("lock", true);
  notice.value = undefined;
  const changed = prefix + "changed";
  try {
    if (!same(await props.refresh()) || !same(props.state)) {
      notice.value = changed;
      return;
    }
    const changes = original.changes
      .map((item) =>
        t(prefix + "interval", {
          service: t(
            "administration.maintenance.services.names." + item.service,
          ),
          before: item.beforeSeconds,
          after: item.afterSeconds,
        }),
      )
      .join(", ");
    const stop = watch(
      () => [props.state, props.separate],
      () => {
        if (dialog && !same(props.state)) {
          notice.value = changed;
          resolveConfirmation(false);
        }
      },
      { flush: "sync" },
    );
    dialog = true;
    const agreed = await requestConfirmation({
      title: t(prefix + "title"),
      message: t(prefix + "impact", { changes, plan: planSha256 }),
      confirmLabel: t(prefix + "apply"),
    });
    dialog = false;
    stop();
    if (!agreed || disposed) return;
    if (!same(await props.refresh()) || !same(props.state)) {
      notice.value = changed;
      return;
    }
    try {
      await platform.requestAvailability(
        { planSha256 },
        version,
        separate ? (fingerprint ?? "") : false,
      );
    } catch {
      // Даже при потере ответа сверяем квитанцию чтением. Повторного POST нет.
    }
    const current = (await props.refresh())?.availability;
    if (
      !current ||
      current.planSha256 !== planSha256 ||
      current.version <= version ||
      current.step === "READY"
    )
      notice.value = prefix + "unknown";
  } finally {
    locked.value = false;
    if (!disposed) emit("lock", false);
  }
}
</script>
<template>
  <div v-if="plan" class="preparation">
    <strong role="status">{{ t(prefix + plan.step) }}</strong>
    <p v-if="plan.problem">{{ t(prefix + plan.problem) }}</p>
    <p v-else-if="plan.step === 'READY'">
      {{ t(prefix + (matches(state) ? "hint" : "expired")) }}
    </p>
    <ul>
      <li v-for="change in plan.changes" :key="change.service">
        {{
          t(prefix + "interval", {
            service: t(
              "administration.maintenance.services.names." + change.service,
            ),
            before: change.beforeSeconds,
            after: change.afterSeconds,
          })
        }}
        <span>{{ t(prefix + change.status) }}</span>
      </li>
    </ul>
    <p v-if="notice" role="alert">{{ t(notice) }}</p>
    <button
      v-if="matches(state)"
      type="button"
      class="button button--primary"
      :disabled="busy || locked"
      @click="request"
    >
      {{ t(prefix + "apply") }}
    </button>
  </div>
</template>
<style scoped>
.preparation {
  display: grid;
  min-width: 0;
  gap: 8px;
  padding: 12px;
  border-top: 1px solid var(--border);
  overflow-wrap: anywhere;
}
p,
ul {
  margin: 0;
  padding: 0;
}
ul {
  list-style: none;
}
li {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: 4px 12px;
}
span,
p {
  color: var(--muted);
  font-size: 0.875rem;
}
button {
  justify-self: start;
  max-width: 100%;
  white-space: normal;
}
</style>
