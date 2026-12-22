<script setup lang="ts">
import { computed, watch } from "vue";
import { useRouter } from "vue-router";

import MaintenanceChannel from "@/features/administration/MaintenanceChannel.vue";
import { useSessionStore } from "@/features/session/store";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";

const session = useSessionStore();
const router = useRouter();

// При перезагрузке панели во время обслуживания основной шлюз может
// временно не отвечать. Только повторная проверка сеанса открывает экран.
const waitingForAdministration = computed(
  () =>
    router.currentRoute.value.name === "administration" &&
    session.phase === "error" &&
    !session.loginFailed &&
    session.problem?.retryable === true &&
    [502, 503, 504].includes(session.problem.status),
);
watch(
  waitingForAdministration,
  (waiting, _, cleanup) => {
    if (!waiting) return;
    let active = true;
    // Один фоновый запрос после паузы. Не пересоздаём канал на каждом цикле.
    let timer: number;
    function schedule() {
      timer = window.setTimeout(() => {
        if (!active || !waitingForAdministration.value) return;
        void session.probe("maintenance").finally(() => {
          if (active && waitingForAdministration.value) schedule();
        });
      }, 15000);
    }
    schedule();
    cleanup(() => {
      active = false;
      window.clearTimeout(timer);
    });
  },
  { immediate: true },
);

function startLogin(): void {
  // История знает открытый адрес, пока маршрутизатор ещё загружает страницу.
  void session.beginLogin(router.options.history.location).catch(() => {
    // Store уже сохранил авторитетное состояние ошибки для пользователя.
  });
}

function retryAuthentication(): void {
  if (session.loginFailed) startLogin();
  else void session.probe();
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
            $t(waitingForAdministration ? "auth.waitingTitle" : "auth.title")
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
        <MaintenanceChannel v-if="waitingForAdministration" disconnected />
        <ProblemNotice
          :problem="session.problem"
          :fallback-key="
            waitingForAdministration
              ? 'auth.waitingForAdministration'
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
