<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";
import { useI18n } from "vue-i18n";

import { remainingTime, type StageTimerValue } from "./run-stage-timing";

const props = defineProps<{ timing: StageTimerValue }>();
const { t, locale } = useI18n();
const now = ref(Date.now());
const deadline = computed(() =>
  props.timing.deadlineAt ? Date.parse(props.timing.deadlineAt) : undefined,
);
const until = computed(() =>
  deadline.value === undefined
    ? undefined
    : new Date(deadline.value).toLocaleString(locale.value, {
        day: "numeric",
        month: "short",
        hour: "2-digit",
        minute: "2-digit",
        second: "2-digit",
      }),
);
const left = computed(() => (deadline.value ?? now.value) - now.value);

// Используем абсолютное время, чтобы фоновое ограничение таймеров вкладки не продлевало срок.
onMounted(() => {
  watch(
    deadline,
    (end, _, onCleanup) => {
      let timer: number | undefined;
      function updateDeadline() {
        now.value = Date.now();
        if (end === undefined || end <= now.value) return;
        // Браузер ограничивает задержку одного таймера знаковым 32-битным числом.
        timer = window.setTimeout(
          updateDeadline,
          Math.min(end - now.value, 2_147_483_647),
        );
      }
      updateDeadline();
      onCleanup(() => window.clearTimeout(timer));
    },
    { immediate: true },
  );
});
</script>

<template>
  <div class="run-stage-timer" role="status">
    <span>{{
      t(`runs.stageTiming.${timing.startupStep ?? timing.stage}`)
    }}</span>
    <template v-if="timing.pausedSeconds !== undefined">
      <span>{{
        t("runs.stageTiming.paused", {
          remaining: remainingTime(timing.pausedSeconds, locale),
        })
      }}</span>
    </template>
    <template v-else-if="until && left > 0">
      <time :datetime="timing.deadlineAt">{{
        t("runs.stageTiming.until", { time: until })
      }}</time>
    </template>
    <span v-else>{{ t("runs.stageTiming.confirming") }}</span>
  </div>
</template>

<style scoped>
.run-stage-timer {
  display: flex;
  flex: none;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: center;
  gap: 2px 10px;
  padding: 4px 10px;
  color: var(--muted);
  font-size: 0.78rem;
  font-variant-numeric: tabular-nums;
}
</style>
