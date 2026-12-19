<script setup lang="ts">
import { onMounted, ref } from "vue";
import { useRouter } from "vue-router";

import { usePlatformStore } from "@/features/platform/store";
import { useSessionStore } from "@/features/session/store";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";

import { callbackReturnPath } from "./callback";

const session = useSessionStore();
const platform = usePlatformStore();
const router = useRouter();
const problem = ref<AppProblem>();

async function restartLogin(): Promise<void> {
  problem.value = undefined;
  try {
    await session.beginLogin();
  } catch (error) {
    problem.value = asProblem(error);
  }
}

function matchesApplicationRoute(path: string): boolean {
  const route = router.resolve(path);
  return (
    !!route.name &&
    !route.meta.public &&
    !route.matched.some((record) => record.redirect)
  );
}

onMounted(async () => {
  try {
    const completion = await session.completeLogin();
    if (completion.kind !== "login") {
      await router.replace(callbackReturnPath(completion));
      return;
    }
    await platform.loadBootstrap();
    await router.replace(
      callbackReturnPath(
        completion,
        platform.bootstrap?.onboardingComplete ?? false,
        matchesApplicationRoute,
      ),
    );
  } catch (error) {
    problem.value = session.problem ?? asProblem(error);
  }
});
</script>

<template>
  <main class="auth-gate">
    <section class="auth-card">
      <div class="brand-mark" aria-hidden="true">
        <img :src="'/logo.png'" alt="" />
      </div>
      <template v-if="session.phase === 'access-pending'">
        <h1>{{ $t("auth.accessPendingTitle") }}</h1>
        <p>{{ $t("auth.accessPendingDescription") }}</p>
        <button
          class="button button--primary"
          type="button"
          @click="restartLogin"
        >
          {{ $t("auth.checkAccess") }}
        </button>
      </template>
      <template v-else>
        <h1>{{ $t(problem ? "auth.failed" : "auth.callback") }}</h1>
        <p v-if="!problem" role="status">{{ $t("common.loading") }}</p>
        <ProblemNotice v-else :problem="problem" @retry="restartLogin" />
        <template
          v-if="
            problem?.kind === 'unauthorized' ||
            (problem?.kind === 'unavailable' && !problem.retryable)
          "
        >
          <p v-if="problem.kind === 'unauthorized'">
            {{ $t("auth.callbackSignInRequired") }}
          </p>
          <button
            class="button button--primary"
            type="button"
            @click="restartLogin"
          >
            {{ $t("auth.signIn") }}
          </button>
        </template>
      </template>
    </section>
  </main>
</template>
