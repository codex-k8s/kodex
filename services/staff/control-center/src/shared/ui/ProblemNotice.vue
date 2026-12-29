<script setup lang="ts">
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import { useProblemMessage } from "@/shared/ui/problem-message";

import type { AppProblem } from "@/shared/api/problem";
import { artifactProblemKey } from "@/shared/api/artifact-upload";
import IntegrationCredentialPreflightNotice from "./IntegrationCredentialPreflightNotice.vue";

const props = defineProps<{
  problem?: AppProblem;
  fallbackKey?: string;
  messageScope?: string;
  compact?: boolean;
  onRetry?: () => void;
}>();
const translator = useI18n();
const problemMessage = useProblemMessage();
const heading = computed(() => {
  if (props.problem?.code === "FRESH_AUTHENTICATION_REQUIRED")
    return translator.t("common.freshAuthenticationRequired");
  if (props.problem?.code === "RESOURCE_IN_USE")
    return translator.t("common.resourceInUse");
  if (props.problem?.kind === "forbidden")
    return translator.t("common.forbidden");
  if (props.problem?.kind === "conflict")
    return translator.t("common.conflict");
  if (props.problem?.code === "PROMPT_TEMPLATE_INVALID")
    return translator.t("common.invalidTemplate");
  if (props.problem?.kind === "unavailable")
    return translator.t("common.unavailable");
  return translator.t("common.error");
});
const message = computed(() => {
  const fileError = props.problem && artifactProblemKey(props.problem);
  if (fileError) return translator.t(fileError);
  if (props.problem?.code === "FRESH_AUTHENTICATION_REQUIRED")
    return translator.t("common.freshAuthenticationHelp");
  if (props.problem?.code === "PERSONAL_MODEL_ACCOUNT_REQUIRED")
    return translator.t("runtime.personalAccountHelp");
  return problemMessage(
    props.problem?.code ?? "",
    props.fallbackKey ??
      (props.problem?.status === 0 && props.problem.kind === "unavailable"
        ? "errors.connectionLost"
        : props.problem?.kind === "unavailable" && props.problem.status >= 500
          ? "errors.UNAVAILABLE"
          : "errors.default"),
    props.messageScope,
  );
});
</script>

<template>
  <IntegrationCredentialPreflightNotice
    v-if="problem?.integrationCredentialIssues.length"
    :issues="problem.integrationCredentialIssues"
  />
  <section v-else class="problem-notice" role="alert">
    <div>
      <strong>{{ heading }}</strong>
      <p
        v-if="
          problem?.code !== 'PROMPT_TEMPLATE_INVALID' ||
          !problem.diagnostics.length
        "
      >
        {{ message }}
      </p>
      <ul v-if="problem?.diagnostics.length">
        <li
          v-for="diagnostic in problem.diagnostics"
          :key="`${diagnostic.code}-${diagnostic.line}-${diagnostic.column}`"
        >
          {{
            problemMessage(
              diagnostic.code,
              "errors.PROMPT_TEMPLATE_INVALID",
              "templateAvailability",
            )
          }}
          <code v-if="diagnostic.variableName">{{
            diagnostic.variableName
          }}</code>
          · {{ diagnostic.line }}:{{ diagnostic.column }}
        </li>
      </ul>
      <RouterLink
        v-if="problem?.code === 'PERSONAL_MODEL_ACCOUNT_REQUIRED'"
        :to="{ name: 'personal-provider-accounts' }"
      >
        {{ $t("providers.personalTitle") }}
      </RouterLink>
      <small v-if="problem?.correlationId">{{ problem.correlationId }}</small>
    </div>
    <button
      v-if="problem?.retryable && !compact && onRetry"
      class="button button--secondary"
      type="button"
      @click="onRetry()"
    >
      {{ $t("common.retry") }}
    </button>
  </section>
</template>

<style scoped>
.problem-notice {
  box-sizing: border-box;
  width: 100%;
  min-width: 0;
}
.problem-notice > div {
  min-width: 0;
  flex: 1 1 auto;
  overflow-wrap: anywhere;
}
.problem-notice small {
  display: block;
  max-width: 100%;
  overflow-wrap: anywhere;
}
</style>
