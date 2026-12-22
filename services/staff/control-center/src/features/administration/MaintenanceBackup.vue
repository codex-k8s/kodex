<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import type {
  InstallationBackupStatus,
  RequestInstallationBackupRequest,
} from "@/shared/api/generated/openapi/types.gen";
import { formatFileSize } from "@/shared/lib/file-size";
const props = defineProps<{
  value: InstallationBackupStatus;
  busy: boolean;
  readOnly?: boolean;
  open: boolean;
}>();
const emit = defineEmits<{
  observe: [open: boolean];
  request: [action: RequestInstallationBackupRequest["action"]];
}>();
const { t, locale } = useI18n();
const test = ref(true);
const prefix = "administration.maintenance.backup.";
const requestable = computed(() =>
  ["READY", "SUCCEEDED", "FAILED"].includes(props.value.step),
);
function useOffer(until: () => string | undefined) {
  const online = ref(false);
  // Срок предложения может истечь, даже когда сервер повторно отдаёт тот же снимок.
  watch(
    [() => props.open, until],
    ([open, until], _, cleanup) => {
      const remaining = Date.parse(until ?? "") - Date.now();
      online.value = open && remaining > 0;
      if (!online.value || typeof window === "undefined") return;
      const timer = window.setTimeout(
        () => {
          online.value = false;
        },
        Math.min(remaining, 2147483647),
      );
      cleanup(() => window.clearTimeout(timer));
    },
    { immediate: true },
  );
  return online;
}
const online = useOffer(() => props.value.offeredUntil);
const rehearsal = useOffer(() => props.value.rehearsalUntil);
const action = computed(() => (test.value ? "CREATE_AND_TEST" : "CREATE"));
function toggle(event: Event) {
  if (event.currentTarget instanceof HTMLDetailsElement)
    emit("observe", event.currentTarget.open);
}
</script>
<template>
  <details class="backup" :open="open" @toggle="toggle">
    <summary aria-live="polite" aria-atomic="true">
      {{ t(prefix + "title") }} · {{ t(prefix + "steps." + value.step) }}
    </summary>
    <div class="content">
      <p>{{ t(prefix + "description") }}</p>
      <p v-if="value.step !== 'READY'">
        <strong>{{
          t(
            prefix +
              (value.action === "TEST_LATEST"
                ? "existingTrial"
                : value.action === "CREATE_AND_TEST"
                  ? "withTrial"
                  : "withoutTrial"),
          )
        }}</strong>
        ·
        <time :datetime="value.updatedAt">{{
          new Date(value.updatedAt).toLocaleString(locale)
        }}</time>
      </p>
      <p v-if="value.problem" role="alert">
        {{
          value.problem === "RECEIPT_REQUIRED" && value.step === "FAILED"
            ? t(
                prefix +
                  (value.action === "TEST_LATEST"
                    ? "expiredTrial"
                    : "expiredCheck"),
              )
            : t(prefix + "problems." + value.problem)
        }}
      </p>
      <p v-if="value.archiveSha256 && value.archiveBytes">
        {{ formatFileSize(value.archiveBytes, locale) }} · SHA-256
        <code>{{ value.archiveSha256 }}</code>
      </p>
      <p v-if="!readOnly && !online && requestable" role="status">
        {{ t(prefix + "offline") }}
      </p>
      <template v-else-if="!readOnly && requestable">
        <button
          v-if="
            rehearsal &&
            value.archiveSha256 &&
            value.archiveBytes &&
            (value.step === 'SUCCEEDED' || value.action === 'TEST_LATEST')
          "
          type="button"
          class="button"
          :disabled="busy"
          @click="emit('request', 'TEST_LATEST')"
        >
          {{ t(prefix + "TEST_LATEST") }}
        </button>
        <label
          ><input v-model="test" type="checkbox" :disabled="busy" />
          {{ t(prefix + "trial") }}</label
        >
        <button
          class="button"
          type="button"
          :disabled="busy"
          @click="emit('request', action)"
        >
          {{ t(prefix + action) }}
        </button>
      </template>
    </div>
  </details>
</template>
<style scoped>
.backup {
  min-width: 0;
  overflow-wrap: anywhere;
}
summary {
  cursor: pointer;
  font-weight: 600;
}
.content {
  display: grid;
  justify-items: start;
  gap: 10px;
  margin-top: 12px;
}
p {
  margin: 0;
  color: var(--muted);
}
p[role="alert"] {
  color: inherit;
}
</style>
