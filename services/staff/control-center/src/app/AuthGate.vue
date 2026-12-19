<script setup lang="ts">
import { useRouter } from "vue-router";

import { useSessionStore } from "@/features/session/store";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";

const session = useSessionStore();
const router = useRouter();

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
        <h1>{{ $t("auth.title") }}</h1>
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
        <ProblemNotice
          :problem="session.problem"
          :fallback-key="
            !session.loginFailed && session.problem?.kind === 'unavailable'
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
