<script setup lang="ts">
import { computed, onScopeDispose, ref, shallowRef, useId, watch } from "vue";
import { useI18n } from "vue-i18n";
import type { PersonalTelegramDestination } from "@/shared/api/generated/openapi/types.gen";
import { ownerInvalidationSignal } from "@/shared/api/owner-lifetime";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import type { ConnectionChoice } from "./model";
import {
  disablePersonalDestination,
  readPersonalDestination,
  savePersonalDestination,
  validChatID,
} from "./personal-destination-api";

const props = withDefaults(
  defineProps<{ projectRef: string; active?: boolean }>(),
  { active: true },
);
const emit = defineEmits<{
  connection: [value: ConnectionChoice | undefined];
  saving: [value: boolean];
  changed: [];
}>();
const { t } = useI18n();
const id = useId();
const scope = new AbortController();
const owner = ownerInvalidationSignal();
const signal = AbortSignal.any([scope.signal, owner]);
const scopeEnded = () => signal.aborted;
const destination = shallowRef<PersonalTelegramDestination>();
const problem = shallowRef<AppProblem>();
const loading = ref(false);
const saving = ref(false);
const checked = ref(false);
const editing = ref(false);
const refreshing = ref(false);
const checkTimedOut = ref(false);
const chat = ref("");
const token = ref("");
let timer: ReturnType<typeof setTimeout> | undefined;
let checks = 0;
let readRequest: AbortController | undefined;
const checking = computed(() => destination.value?.state === "CHECKING");
const needsToken = computed(() => !destination.value?.credentialConfigured);
const showForm = computed(
  () =>
    checked.value &&
    !checking.value &&
    (editing.value || destination.value?.state !== "READY"),
);
const canSubmit = computed(
  () =>
    props.active &&
    showForm.value &&
    !loading.value &&
    !saving.value &&
    !problem.value &&
    validChatID(chat.value.trim()) &&
    (!needsToken.value || !!token.value.trim()),
);
const verified = computed<ConnectionChoice | undefined>(() => {
  const value = destination.value;
  return value?.state === "READY" && !problem.value
    ? { ref: value.connectionRef, name: t("telegramNotifications.ownBot") }
    : undefined;
});

watch(verified, (value) => emit("connection", value));
watch(saving, (value) => emit("saving", value));

function clearCheckTimer() {
  if (timer !== undefined) clearTimeout(timer);
  timer = undefined;
}

function pauseReading() {
  clearCheckTimer();
  readRequest?.abort();
  readRequest = undefined;
  loading.value = false;
  refreshing.value = false;
}

function stop() {
  pauseReading();
  chat.value = "";
  token.value = "";
  emit("connection", undefined);
  emit("saving", false);
}
signal.addEventListener("abort", stop, { once: true });
onScopeDispose(() => scope.abort());

function queueCheck(reset = false) {
  clearCheckTimer();
  if (reset) checks = 0;
  if (scopeEnded() || !props.active || !checking.value) return;
  if (checks >= 42) {
    checkTimedOut.value = true;
    return;
  }
  timer = setTimeout(() => {
    timer = undefined;
    checks++;
    void load(true);
  }, 3000);
}

async function load(background = false) {
  if (
    scopeEnded() ||
    !props.active ||
    loading.value ||
    saving.value ||
    refreshing.value
  )
    return;
  const request = new AbortController();
  readRequest = request;
  const readSignal = AbortSignal.any([signal, request.signal]);
  if (background) refreshing.value = true;
  else {
    loading.value = true;
    problem.value = undefined;
    checkTimedOut.value = false;
  }
  try {
    const current = await readPersonalDestination(props.projectRef, readSignal);
    if (readSignal.aborted) return;
    const wasChecking = checking.value;
    destination.value = current;
    if (!background || !checked.value || wasChecking)
      chat.value = current?.chatId ?? "";
    checked.value = true;
    problem.value = undefined;
    if (wasChecking && current?.state !== "CHECKING") emit("changed");
  } catch (error) {
    if (readSignal.aborted) return;
    const failure = asProblem(error);
    if (["forbidden", "unauthorized", "not-found"].includes(failure.kind)) {
      destination.value = undefined;
      checked.value = false;
      token.value = "";
      chat.value = "";
    }
    problem.value = failure;
  } finally {
    if (!readSignal.aborted && readRequest === request) {
      readRequest = undefined;
      loading.value = false;
      refreshing.value = false;
      queueCheck(!background);
    }
  }
}

async function change(disable: boolean) {
  const current = destination.value;
  if (
    scopeEnded() ||
    !props.active ||
    saving.value ||
    loading.value ||
    refreshing.value ||
    (disable && (!current?.credentialConfigured || !!problem.value)) ||
    (!disable && !canSubmit.value)
  )
    return;
  clearCheckTimer();
  saving.value = true;
  problem.value = undefined;
  try {
    if (disable && current) {
      const result = await disablePersonalDestination(
        props.projectRef,
        current.version,
        signal,
      );
      if (scopeEnded()) return;
      destination.value = result;
    } else {
      const credential = token.value.trim();
      token.value = "";
      const result = await savePersonalDestination(
        props.projectRef,
        {
          chatId: chat.value.trim(),
          ...(credential && { botToken: credential }),
        },
        current?.version,
        signal,
      );
      if (scopeEnded()) return;
      destination.value = result;
    }
    if (!scopeEnded()) {
      editing.value = false;
      emit("changed");
    }
  } catch (error) {
    if (!scopeEnded()) problem.value = asProblem(error);
  } finally {
    if (!scopeEnded()) {
      saving.value = false;
      queueCheck(true);
    }
  }
}

function cancelEdit() {
  editing.value = false;
  chat.value = destination.value?.chatId ?? "";
  token.value = "";
}

watch(
  () => props.active,
  (active) => {
    if (active) void load(checked.value);
    else pauseReading();
  },
  { immediate: true, flush: "sync" },
);
</script>

<template>
  <section
    class="personal-telegram"
    :aria-labelledby="id"
    :aria-busy="loading || saving"
  >
    <h4 :id="id">{{ t("telegramNotifications.ownBot") }}</h4>
    <p v-if="loading && !checked" role="status">{{ t("common.loading") }}</p>
    <ProblemNotice v-if="problem" :problem="problem" compact />
    <p v-if="checking && !checkTimedOut" role="status">
      {{ t("telegramNotifications.botChecking") }}
    </p>
    <p v-else-if="checkTimedOut" role="status">
      {{ t("telegramNotifications.botCheckSlow") }}
    </p>
    <p v-else-if="destination?.state === 'CHECK_FAILED'" role="status">
      {{ t("telegramNotifications.botCheckFailed") }}
    </p>
    <p v-else-if="destination?.state === 'READY'" role="status">
      {{ t("telegramNotifications.botVerified", { chat: destination.chatId }) }}
    </p>

    <div
      v-if="(problem && !checking) || checkTimedOut"
      class="personal-telegram__actions"
    >
      <button
        class="button"
        type="button"
        :disabled="loading || saving || refreshing"
        @click="load()"
      >
        {{ t("telegramNotifications.retryBotStatus") }}
      </button>
    </div>

    <form
      v-if="showForm"
      class="personal-telegram__form"
      @submit.prevent="change(false)"
    >
      <p class="muted">{{ t("telegramNotifications.botInstructions") }}</p>
      <div class="personal-telegram__fields">
        <label class="field">
          <span>
            {{
              t(
                needsToken
                  ? "telegramNotifications.botToken"
                  : "telegramNotifications.newBotToken",
              )
            }}
          </span>
          <input
            v-model="token"
            type="password"
            autocomplete="off"
            spellcheck="false"
            maxlength="256"
            :disabled="saving || !!problem"
            :required="needsToken"
          />
        </label>
        <label class="field">
          <span>{{ t("telegramNotifications.chatID") }}</span>
          <input
            v-model="chat"
            type="text"
            inputmode="text"
            autocomplete="off"
            maxlength="17"
            :disabled="saving || !!problem"
            required
          />
        </label>
      </div>
      <p v-if="destination?.state === 'READY'" class="muted">
        {{ t("telegramNotifications.botChangeClosesSubscription") }}
      </p>
      <div class="personal-telegram__actions">
        <button class="button" type="submit" :disabled="!canSubmit">
          {{ t("telegramNotifications.verifyBot") }}
        </button>
        <button
          v-if="editing && destination?.state === 'READY'"
          class="button"
          type="button"
          :disabled="saving"
          @click="cancelEdit"
        >
          {{ t("common.cancel") }}
        </button>
      </div>
    </form>

    <div
      v-if="destination?.credentialConfigured"
      class="personal-telegram__actions"
    >
      <button
        v-if="!showForm && destination.state === 'READY'"
        class="button"
        type="button"
        :disabled="saving || loading || !!problem"
        @click="editing = true"
      >
        {{ t("telegramNotifications.editBot") }}
      </button>
      <button
        class="button button--danger"
        type="button"
        :disabled="saving || loading || !!problem"
        @click="change(true)"
      >
        {{ t("telegramNotifications.disableBot") }}
      </button>
    </div>
  </section>
</template>

<style scoped>
.personal-telegram,
.personal-telegram__form,
.personal-telegram__fields {
  display: grid;
  gap: var(--space-3, 0.75rem);
  min-width: 0;
}
.personal-telegram {
  padding: var(--space-4, 1rem);
  border: 1px solid var(--border, #dce1e8);
  border-radius: var(--radius-md, 0.5rem);
}
.personal-telegram :is(h4, p) {
  margin: 0;
}
.personal-telegram__fields {
  grid-template-columns: repeat(auto-fit, minmax(min(14rem, 100%), 1fr));
}
.personal-telegram__actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2, 0.5rem);
}
.personal-telegram__actions > button {
  max-inline-size: 100%;
  white-space: normal;
}
</style>
