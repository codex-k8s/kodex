<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useRouter } from "vue-router";

import MaintenanceChannel from "@/features/administration/MaintenanceChannel.vue";
import { useSessionStore } from "@/features/session/store";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";

const session = useSessionStore();
const router = useRouter();

// При перезагрузке панели во время обслуживания основной шлюз может
// временно не отвечать. Только повторная проверка сеанса открывает экран.
const resuming = computed(() => session.phase === "maintenance");
const gatewayUnavailable = computed(
  () =>
    session.phase === "error" &&
    !session.loginFailed &&
    session.problem?.retryable === true &&
    [502, 503, 504].includes(session.problem.status),
);
const waitingForAdministration = computed(
  () =>
    router.currentRoute.value.name === "administration" &&
    !session.loginFailed &&
    (resuming.value || gatewayUnavailable.value),
);
const verifyReturn = ref<() => Promise<boolean>>();
const returning = ref(false);
const returnFailed = ref(false);
const busy = ref(false);
function serviceActivity(
  verify: (() => Promise<boolean>) | undefined,
  working: boolean,
) {
  verifyReturn.value = verify;
  if (!verify) returnFailed.value = false;
  busy.value = working;
}

// После явной передачи возвращаем управление по выбору оператора. При
// потере доступа возобновляем проверку сеанса, не повторяя саму команду.
const holdService = computed(
  () =>
    returning.value || busy.value || (resuming.value && !!verifyReturn.value),
);
// Возвращаем и обычные вкладки к работе после остановки шлюза.
// Отдельный канал доступен только на странице администрирования.
const retrySession = computed(
  () =>
    (gatewayUnavailable.value || waitingForAdministration.value) &&
    !holdService.value,
);
watch(
  retrySession,
  (waiting, _, cleanup) => {
    if (!waiting || typeof window === "undefined") return;
    // Сервис может подтвердить окно, пока основная проверка ещё в сети.
    // Поздний ответ не должен закрыть форму или диалог оператора.
    const controller = new AbortController();
    const { signal } = controller;
    // Один фоновый запрос после паузы. Не пересоздаём канал на каждом цикле.
    let timer: number;
    function schedule() {
      timer = window.setTimeout(() => {
        if (signal.aborted || !retrySession.value) return;
        void session.probe("maintenance", signal).finally(() => {
          if (!signal.aborted && retrySession.value) schedule();
        });
      }, 15000);
    }
    schedule();
    cleanup(() => {
      controller.abort();
      window.clearTimeout(timer);
    });
  },
  { immediate: true, flush: "sync" },
);

function startLogin(): void {
  // История знает открытый адрес, пока маршрутизатор ещё загружает страницу.
  void session.beginLogin(router.options.history.location).catch(() => {
    // Store уже сохранил авторитетное состояние ошибки для пользователя.
  });
}

async function retryAuthentication(): Promise<void> {
  if (session.loginFailed) return startLogin();
  if (busy.value || returning.value) return;
  returning.value = true;
  returnFailed.value = false;
  try {
    const verify = verifyReturn.value;
    if (verify && !(await verify())) {
      returnFailed.value = verify === verifyReturn.value;
      return;
    }
    await session.probe();
  } finally {
    returning.value = false;
  }
}
</script>

<template>
  <main class="auth-gate">
    <section class="auth-card">
      <div class="brand-mark" aria-hidden="true">
        <img :src="'/logo.png'" alt="" />
      </div>
      <template v-if="session.phase !== 'checking'">
        <h1>
          {{
            $t(
              resuming
                ? "auth.maintenanceService"
                : waitingForAdministration
                  ? "auth.waitingTitle"
                  : "auth.title",
            )
          }}
        </h1>
        <p v-if="session.phase === 'unauthenticated'">
          {{ $t("auth.description") }}
        </p>
      </template>
      <p v-if="session.phase === 'checking'" role="status">
        {{ $t("auth.checking") }}
      </p>
      <button
        v-else-if="session.phase === 'unauthenticated'"
        class="button button--primary button--large"
        type="button"
        @click="startLogin"
      >
        {{ $t("auth.signIn") }}
      </button>
      <template v-else>
        <div v-if="waitingForAdministration" class="maintenance-wait">
          <MaintenanceChannel
            disconnected
            :resuming="resuming"
            @activity="serviceActivity"
          />
          <p v-if="returnFailed" role="alert">
            {{ $t("administration.maintenance.returnFailed") }}
          </p>
          <p v-if="!holdService" role="status">
            {{ $t("auth.waitingForAdministration") }}
          </p>
          <button
            type="button"
            class="button button--secondary"
            :disabled="busy || returning"
            @click="retryAuthentication"
          >
            {{
              $t(
                resuming
                  ? "administration.maintenance.returnToPrimary"
                  : "auth.recheck",
              )
            }}
          </button>
        </div>
        <ProblemNotice
          v-else
          :problem="session.problem"
          :fallback-key="
            gatewayUnavailable
              ? 'auth.sessionRecovering'
              : !session.loginFailed && session.problem?.kind === 'unavailable'
                ? 'auth.sessionUnavailable'
                : undefined
          "
          @retry="retryAuthentication"
        />
        <!-- Повторяем только чтение состояния входа. Прежняя команда не воспроизводится. -->
        <button
          v-if="
            session.phase === 'error' &&
            !session.loginFailed &&
            !session.problem?.retryable
          "
          class="button button--secondary"
          type="button"
          @click="session.probe()"
        >
          {{ $t("auth.recheck") }}
        </button>
      </template>
    </section>
  </main>
</template>

<style scoped>
.auth-card:has(.maintenance-wait) {
  width: min(760px, 100%);
  min-width: 0;
}
.maintenance-wait {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 16px;
  margin-top: 16px;
}
.maintenance-wait p {
  margin: 0;
  color: var(--muted);
  font-size: 0.875rem;
}
.maintenance-wait button {
  justify-self: center;
  white-space: normal;
}
@media (max-width: 480px) {
  .auth-card:has(.maintenance-wait) {
    padding: 20px;
  }
}
</style>
