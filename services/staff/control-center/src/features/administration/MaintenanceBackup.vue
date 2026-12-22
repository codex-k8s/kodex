<script setup lang="ts">
import { computed, ref } from "vue";
import { useI18n } from "vue-i18n";
import type {
  InstallationBackupStatus,
  RequestInstallationBackupRequest,
} from "@/shared/api/generated/openapi/types.gen";
import { formatFileSize } from "@/shared/lib/file-size";
const props = defineProps<{
  value: InstallationBackupStatus;
  busy: boolean;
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
const online = computed(
  () => Date.parse(props.value.offeredUntil) > Date.now(),
);
const action = computed(() => (test.value ? "CREATE_AND_TEST" : "CREATE"));
function toggle(event: Event) {
  if (event.currentTarget instanceof HTMLDetailsElement)
    emit("observe", event.currentTarget.open);
}
</script>
<template>
  <details class="backup" :open="open" @toggle="toggle">
    <summary>
      {{ t(prefix + "title") }} ·
      <span role="status">{{ t(prefix + "steps." + value.step) }}</span>
    </summary>
    <div class="content">
      <p>{{ t(prefix + "description") }}</p>
      <p v-if="value.step !== 'READY'">
        <strong>{{
          t(
            prefix +
              (value.action === "CREATE_AND_TEST"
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
        {{ t(prefix + "problems." + value.problem) }}
      </p>
      <p v-if="value.archiveSha256 && value.archiveBytes">
        {{ formatFileSize(value.archiveBytes, locale) }} · SHA-256
        <code>{{ value.archiveSha256 }}</code>
      </p>
      <p v-if="!online && requestable" role="status">
        {{ t(prefix + "offline") }}
      </p>
      <template v-else-if="requestable">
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
