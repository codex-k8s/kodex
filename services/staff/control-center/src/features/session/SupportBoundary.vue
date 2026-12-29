<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, provide, ref, watch } from "vue";
import { useRoute } from "vue-router";
import type {
  BootstrapState,
  SupportView,
} from "@/shared/api/generated/openapi/types.gen";
import {
  setSupportContext,
  supportEndedEvent,
} from "@/shared/api/support-context";
import { inspectSupportView, leaveSupportView } from "./support-api";
import { switchSupportContext, transitionKey } from "./support-switch";

const emit = defineEmits<{ verified: [view: string] }>();
const props = defineProps<{ bootstrap?: BootstrapState }>();
const route = useRoute();
const active = computed(() => props.bootstrap?.supportViewRef ?? "");
const inspectAccess = computed(
  () =>
    route.name === "access" &&
    (!route.params.section || route.params.section === "participants") &&
    ["OWNER", "ADMINISTRATOR"].includes(props.bootstrap?.platformRole ?? ""),
);
const current = ref<SupportView>();
const error = ref(false);
const exitFailed = ref(false);
const closing = ref(false);
const now = ref(Date.now());
const canStart = computed(
  () =>
    !active.value && inspectAccess.value && current.value?.canStart === true,
);
provide("kodex-support-allowed", canStart);
const seconds = computed(() =>
  Math.max(
    0,
    Math.ceil((Date.parse(current.value?.expiresAt ?? "") - now.value) / 1000),
  ),
);
const time = computed(() =>
  [Math.floor(seconds.value / 60), seconds.value % 60]
    .map((x) => String(x).padStart(2, "0"))
    .join(":"),
);
let generation = 0;
let reading = false;
let tick: number | undefined;
let poll: number | undefined;
function reset() {
  switchSupportContext();
}
async function refresh() {
  if (reading || (!active.value && !inspectAccess.value)) return;
  const token = generation;
  reading = true;
  try {
    const view = await inspectSupportView();
    if (token !== generation) return;
    if (
      active.value
        ? view.state !== "ACTIVE" ||
          view.ref !== active.value ||
          view.subjectRef !== props.bootstrap?.currentUser.ref ||
          !Number.isFinite(Date.parse(view.expiresAt)) ||
          Date.parse(view.expiresAt) <= Date.now()
        : view.state === "ACTIVE"
    ) {
      reset();
      return;
    }
    if (active.value && current.value && !document.hidden)
      emit("verified", active.value);
    current.value = view;
    error.value = false;
  } catch {
    if (token === generation) error.value = true;
  } finally {
    if (token === generation) reading = false;
  }
}
async function stop() {
  if (!active.value || closing.value) return;
  closing.value = true;
  try {
    await leaveSupportView(active.value);
    switchSupportContext(true);
  } catch {
    exitFailed.value = true;
    closing.value = false;
    void refresh();
  }
}
function storage(event: StorageEvent) {
  if (event.key === transitionKey) reset();
}
function visible() {
  if (!document.hidden) void refresh();
}
function page(event: PageTransitionEvent) {
  if (event.persisted) reset();
}
function clearTimers() {
  window.clearInterval(tick);
  window.clearInterval(poll);
}
watch(
  [active, inspectAccess, () => props.bootstrap?.currentUser.ref],
  ([view], old) => {
    if (old[0] !== undefined && old[0] !== view) {
      reset();
      return;
    }
    generation++;
    reading = false;
    error.value = false;
    current.value = undefined;
    clearTimers();
    setSupportContext(view);
    if (view) {
      document.documentElement.dataset.supportMode = "active";
      tick = window.setInterval(() => {
        now.value = Date.now();
        if (current.value && seconds.value === 0) reset();
      }, 1000);
      poll = window.setInterval(() => void refresh(), 5000);
    }
    void refresh();
  },
  { immediate: true },
);
onMounted(() => {
  window.addEventListener("storage", storage);
  window.addEventListener(supportEndedEvent, reset);
  window.addEventListener("pageshow", page);
  document.addEventListener("visibilitychange", visible);
});
onBeforeUnmount(() => {
  generation++;
  clearTimers();
  setSupportContext("");
  delete document.documentElement.dataset.supportMode;
  window.removeEventListener("storage", storage);
  window.removeEventListener(supportEndedEvent, reset);
  window.removeEventListener("pageshow", page);
  document.removeEventListener("visibilitychange", visible);
});
</script>
<template>
  <aside
    v-if="active"
    class="support-banner"
    :aria-label="$t('supportView.confirm')"
  >
    <strong>{{ $t("supportView.label") }}</strong>
    <span class="support-subject">{{
      bootstrap?.currentUser.displayName
    }}</span>
    <time v-if="current" :aria-label="$t('supportView.remaining')">{{
      time
    }}</time>
    <button class="button" type="button" :disabled="closing" @click="stop">
      {{ $t("supportView.exit") }}
    </button>
  </aside>
  <p v-if="active && exitFailed" class="support-error" role="alert">
    {{ $t("supportView.exitFailed") }}
  </p>
  <section v-if="active && error" class="support-unavailable" role="alert">
    {{ $t("supportView.unavailable") }}
    <button class="button" type="button" @click="refresh">
      {{ $t("supportView.retry") }}
    </button>
  </section>
  <slot v-else-if="!active || current" />
</template>
<style>
html[data-support-switch] body {
  visibility: hidden;
}
html[data-support-mode] {
  --support-height: 42px;
  --topbar-height: calc(58px + var(--support-height));
}
html[data-support-mode] .topbar {
  top: var(--support-height);
  height: 58px;
}
.support-banner {
  position: fixed;
  inset: 0 0 auto;
  z-index: 11000;
  background: #fff2cb;
  color: #593a00;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 12px;
  padding: 4px 12px;
  height: var(--support-height);
  font-size: 14px;
}
.support-subject {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.support-banner time {
  font-variant-numeric: tabular-nums;
}
.support-banner .button {
  min-height: 30px;
  flex-shrink: 0;
}
.support-unavailable {
  margin: 100px auto;
  text-align: center;
}
.support-error {
  position: fixed;
  inset: var(--support-height) 0 auto;
  z-index: 11000;
  padding: 12px;
  background: var(--surface);
  text-align: center;
}
@media (max-width: 600px) {
  html[data-support-mode] {
    --support-height: 70px;
  }
  .support-banner {
    display: grid;
    grid-template-columns: 1fr auto;
    grid-template-rows: 1fr 1fr;
    gap: 0 6px;
    font-size: 12px;
  }
  .support-banner time {
    grid-row: 1;
    grid-column: 2;
    justify-self: end;
  }
  .support-subject {
    min-width: 0;
  }
  .support-banner .button {
    font-size: 12px;
    padding: 2px 6px;
  }
}
</style>
