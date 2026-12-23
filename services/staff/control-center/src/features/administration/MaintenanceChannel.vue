<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import type { MaintenanceState } from "@/shared/api/generated/openapi/types.gen";
import {
  verifyMaintenanceLink,
  recentMaintenanceLink,
  rememberMaintenanceLink,
} from "@/shared/api/maintenance-link";
import MaintenanceRecovery from "./MaintenanceRecovery.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";

const props = defineProps<{
  state?: MaintenanceState;
  disconnected: boolean;
  resuming?: boolean;
  routing?: boolean;
  automatic?: boolean;
  busy?: boolean;
}>();
const emit = defineEmits<{
  transfer: [];
  activity: [verify: (() => Promise<boolean>) | undefined, busy: boolean];
}>();
const { t, locale } = useI18n();
const verifiedAt = ref<Date>();
const manualCheck = ref(0);
const probing = ref(false);
const check = ref<"checking" | "verified" | "failed">("checking");
const proof = computed(() => {
  if (!props.state) return recentMaintenanceLink();
  const { enabled, channelState, channelFingerprint, version } = props.state;
  if (
    !enabled ||
    channelState !== "PROBE_REQUIRED" ||
    !Number.isSafeInteger(version) ||
    version <= 0 ||
    !channelFingerprint ||
    !/^[a-f0-9]{64}$/.test(channelFingerprint)
  )
    return;
  return channelFingerprint;
});
const status = computed(() => {
  if (!props.state) {
    if (check.value === "verified") return "separate";
    if (props.resuming)
      return check.value === "failed" ? "unconfirmed" : "checking";
    // Во время ручной проверки держим кнопку в DOM для фокуса клавиатуры.
    if (check.value === "checking" && verifiedAt.value) return "checking";
    return;
  }
  if (props.disconnected && !proof.value) return;
  if (!props.state.enabled && props.state.channelState === "IDLE")
    return "idle";
  if (props.state.enabled && props.state.channelState === "PREPARING")
    return "starting";
  if (!proof.value) return "failed";
  if (props.disconnected && check.value === "verified") return "separate";
  if (props.disconnected && check.value === "failed") return "lost";
  return check.value;
});

watch(
  [proof, () => props.state?.version, () => props.disconnected, manualCheck],
  ([expected], _, cleanup) => {
    check.value = "checking";
    // При переключении получаем новое подтверждение через отдельный маршрут.
    // Данные о прошлом окне из снимка панели не продлевают срок отметки.
    const separate = props.disconnected || !props.state;
    if (!separate && recentMaintenanceLink() !== expected)
      rememberMaintenanceLink();
    probing.value = false;
    if (!expected) return;
    let active = true;
    let next: ReturnType<typeof setTimeout>;
    let request: AbortController | undefined;
    cleanup(() => {
      active = false;
      clearTimeout(next);
      request?.abort();
    });
    async function verify() {
      if (!expected) return;
      if (separate && recentMaintenanceLink() !== expected) {
        check.value = "failed";
        return;
      }
      probing.value = true;
      const attempt = new AbortController();
      request = attempt;
      const timeout = setTimeout(() => attempt.abort(), 4000);
      let matches = false;
      try {
        matches = await verifyMaintenanceLink(expected, attempt.signal);
      } catch {
        matches = false;
      } finally {
        clearTimeout(timeout);
      }
      if (!active) return;
      probing.value = false;
      if (separate && recentMaintenanceLink() !== expected) {
        check.value = "failed";
        return;
      }
      check.value = matches && !attempt.signal.aborted ? "verified" : "failed";
      if (check.value === "verified") {
        verifiedAt.value = new Date();
        // Продлеваем только отметку непрерывной связи. После перезагрузки
        // без ответа основного API заново установить отметку нельзя.
        if (
          (props.state && !props.disconnected) ||
          recentMaintenanceLink() === expected
        )
          rememberMaintenanceLink(expected);
      }
      next = setTimeout(() => void verify(), matches ? 10000 : 4000);
    }
    void verify();
  },
  { immediate: true, flush: "sync" },
);
// Ждём и готовности сервиса, и окончания записи режима в панели.
// Повторная проба внутри refresh сверяет права через тот же маршрут.
watch(
  () =>
    props.automatic &&
    props.routing &&
    !props.busy &&
    !probing.value &&
    status.value === "verified",
  (ready) => {
    if (ready) emit("transfer");
  },
  { flush: "post" },
);
</script>
<template>
  <div v-if="status" class="channel">
    <StatusBadge
      v-if="!resuming"
      :state="
        status === 'verified' || status === 'separate'
          ? 'ACTIVE'
          : status === 'failed' || status === 'lost' || status === 'unconfirmed'
            ? 'UNKNOWN'
            : 'PENDING'
      "
      :tone="
        status === 'verified' || status === 'separate'
          ? 'success'
          : status === 'failed' || status === 'lost'
            ? 'warning'
            : 'neutral'
      "
      :label="t('administration.maintenance.channel')"
    />
    <span role="status">
      {{
        t(
          "administration.maintenance.link." +
            (resuming && status === "separate" ? "restored" : status),
        )
      }}
      <time
        v-if="(status === 'verified' || status === 'separate') && verifiedAt"
        :datetime="verifiedAt.toISOString()"
        aria-live="off"
      >
        {{
          t("administration.maintenance.channelVerifiedAt", {
            time: verifiedAt.toLocaleTimeString(locale),
          })
        }}
      </time>
    </span>
    <button
      v-if="proof"
      class="button button--secondary"
      type="button"
      :aria-disabled="probing || undefined"
      :aria-busy="probing || undefined"
      @click="!probing && manualCheck++"
    >
      {{ t("administration.maintenance.checkChannel") }}
    </button>
    <button
      v-if="routing && !automatic && status === 'verified'"
      class="button button--secondary"
      type="button"
      :disabled="busy || probing"
      @click="emit('transfer')"
    >
      {{ t("administration.maintenance.transfer") }}
    </button>
    <MaintenanceRecovery
      v-if="!state && status === 'separate' && proof && verifiedAt"
      :expected="proof"
      :resuming="resuming"
      :verified-at="verifiedAt"
      @activity="(verify, working) => emit('activity', verify, working)"
    />
  </div>
</template>
<style scoped>
.channel {
  display: flex;
  align-items: center;
  gap: 8px 12px;
  flex-wrap: wrap;
  font-size: 0.875rem;
}
.channel time {
  display: block;
  color: var(--muted);
}
.channel > span[role="status"] {
  flex: 1 1 17rem;
}
.channel button {
  max-width: 100%;
  white-space: normal;
}
</style>
