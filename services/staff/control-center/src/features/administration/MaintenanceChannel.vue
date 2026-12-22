<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import { documentFetch } from "@/shared/api/document-lifetime";
import type { MaintenanceState } from "@/shared/api/generated/openapi/types.gen";
import {
  recentMaintenanceLink,
  rememberMaintenanceLink,
} from "@/shared/api/maintenance-link";
import StatusBadge from "@/shared/ui/StatusBadge.vue";

const props = defineProps<{
  state?: MaintenanceState;
  disconnected: boolean;
}>();
const { t, locale } = useI18n();
const verifiedAt = ref<Date>();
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
  if (!props.state) return check.value === "verified" ? "separate" : undefined;
  if (!props.state.enabled && props.state.channelState === "IDLE")
    return "idle";
  if (props.state.enabled && props.state.channelState === "PREPARING")
    return "starting";
  if (!proof.value) return "failed";
  if (props.disconnected && check.value === "verified") return "separate";
  return check.value;
});

watch(
  [proof, () => props.state?.version],
  ([expected], _, cleanup) => {
    check.value = "checking";
    if (props.state) rememberMaintenanceLink();
    if (!expected) return;
    let active = true;
    let next: ReturnType<typeof setTimeout>;
    let request: AbortController;
    cleanup(() => {
      active = false;
      clearTimeout(next);
      request.abort();
    });
    async function verify() {
      request = new AbortController();
      const timeout = setTimeout(() => request.abort(), 4000);
      let matches = false;
      try {
        const response = await documentFetch("/maintenance/v1/check", {
          method: "GET",
          cache: "no-store",
          credentials: "same-origin",
          mode: "same-origin",
          redirect: "error",
          referrerPolicy: "no-referrer",
          signal: request.signal,
        });
        // Служба возвращает один файл ровно из 64 символов без завершающего перевода строки.
        if (
          response.status === 200 &&
          response.headers.get("content-type")?.split(";")[0]?.trim() ===
            "text/plain" &&
          response.headers.get("content-length") === "64" &&
          !response.headers.has("content-encoding")
        ) {
          matches = (await response.text()) === expected;
        } else await response.body?.cancel();
      } catch {
        matches = false;
      } finally {
        clearTimeout(timeout);
      }
      if (!active) return;
      if (!props.state && recentMaintenanceLink() !== expected) {
        check.value = "failed";
        return;
      }
      check.value = matches && !request.signal.aborted ? "verified" : "failed";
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
</script>
<template>
  <div v-if="status" class="channel" role="status">
    <StatusBadge
      :state="
        status === 'verified'
          ? 'ACTIVE'
          : status === 'failed'
            ? 'UNKNOWN'
            : 'PENDING'
      "
      :tone="
        status === 'verified'
          ? 'success'
          : status === 'failed'
            ? 'warning'
            : 'neutral'
      "
      :label="t('administration.maintenance.channel')"
    />
    <span>
      {{ t("administration.maintenance.link." + status) }}
      <time
        v-if="status === 'separate' && verifiedAt"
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
.channel span:last-child {
  flex: 1 1 17rem;
}
</style>
