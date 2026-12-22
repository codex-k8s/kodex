<script setup lang="ts">
import { computed, ref, shallowRef, watch } from "vue";
import { useI18n } from "vue-i18n";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import type { RunSessionReadiness } from "@/shared/api/generated/openapi/types.gen";
import { assertSessionReadiness } from "@/features/platform/run-snapshot";
import { readChatRecipient, type LogicalChatSnapshot } from "./logical-chat";

const props = defineProps<{
  chat: LogicalChatSnapshot;
  sessionRef: string;
  organization: string;
}>();
const { t, locale } = useI18n();
const opened = ref(false);
const reload = ref(0);
const loading = ref(false);
const checked = ref<Date>();
const readiness = shallowRef<RunSessionReadiness>();
const task = computed(() => readiness.value?.latestArchiveTask);
const runRef = computed(
  () =>
    props.chat.work.sessions.find(
      (session) => session.sessionRef === props.sessionRef,
    )?.runRef,
);

// Читаем только выбранного получателя, пока открыта диагностика.
// Не запрашиваем историю сообщений и не заменяем снимок ленты.
watch(
  [opened, runRef, () => props.sessionRef, () => props.organization, reload],
  ([open, expected, session, organization], _, cleanup) => {
    readiness.value = undefined;
    checked.value = undefined;
    loading.value = false;
    if (!open || !expected) return;
    const controller = new AbortController();
    const scope = ownerRequestSignal();
    let timer: number | undefined;
    function stop() {
      controller.abort();
      window.clearTimeout(timer);
      readiness.value = undefined;
      checked.value = undefined;
      loading.value = false;
    }
    cleanup(() => {
      scope.removeEventListener("abort", stop);
      stop();
    });
    if (scope.aborted) return;
    scope.addEventListener("abort", stop, { once: true });
    async function check() {
      loading.value = true;
      try {
        const current = await readChatRecipient(
          props.chat,
          session,
          organization,
          controller.signal,
        );
        if (controller.signal.aborted) return;
        assertSessionReadiness(current);
        if (
          current.ref !== expected ||
          !current.sessionReadiness ||
          !props.chat.work.executionRootRefs.includes(current.rootRunRef)
        )
          return stop();
        readiness.value = current.sessionReadiness;
        checked.value = new Date();
        timer = window.setTimeout(() => void check(), 10000);
      } catch {
        if (!controller.signal.aborted) stop();
      } finally {
        if (!controller.signal.aborted) loading.value = false;
      }
    }
    void check();
  },
  { flush: "sync" },
);
function toggle(event: Event) {
  if (event.currentTarget instanceof HTMLDetailsElement)
    opened.value = event.currentTarget.open;
}
</script>
<template>
  <details class="session-storage" @toggle="toggle">
    <summary>{{ t("sessionArchive.title") }}</summary>
    <div v-if="opened" class="report">
      <template v-if="readiness && checked">
        <strong>{{
          t("sessionArchive.storage." + readiness.storageState)
        }}</strong>
        <template v-if="task">
          <span
            >{{ t("sessionArchive.kind." + task.kind) }} ·
            {{ t("sessionArchive.step." + task.state) }} ·
            {{
              t("sessionArchive.attempt", {
                current: task.attempt,
                total: task.maximumAttempts,
              })
            }}</span
          >
          <span v-if="task.safeErrorCode !== 'NONE'" role="status">{{
            t("sessionArchive.reason." + task.safeErrorCode)
          }}</span>
          <span
            >{{ t("sessionArchive.task") }} <code>{{ task.ref }}</code></span
          >
        </template>
        <span v-else>{{ t("sessionArchive.empty") }}</span>
        <small>{{
          t("sessionArchive.checked", {
            time: checked.toLocaleTimeString(locale),
          })
        }}</small>
      </template>
      <span v-else role="status">{{
        t(loading ? "common.loading" : "sessionArchive.unavailable")
      }}</span>
      <button
        type="button"
        class="button button--secondary"
        :aria-disabled="loading || undefined"
        @click="!loading && reload++"
      >
        {{ t("common.refresh") }}
      </button>
    </div>
  </details>
</template>
<style scoped>
.session-storage {
  font-size: 0.875rem;
  overflow-wrap: anywhere;
  min-width: 0;
  max-height: min(28dvh, 15rem);
  overflow: auto;
  flex: none;
}
summary {
  cursor: pointer;
  color: var(--muted);
  padding-block: 4px;
}
.report {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 16px;
  padding-block: 6px;
}
.report > * {
  min-width: 0;
}
small {
  color: var(--muted);
}
</style>
