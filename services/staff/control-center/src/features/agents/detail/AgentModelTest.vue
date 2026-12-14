<script setup lang="ts">
import { computed, onScopeDispose, ref } from "vue";
import { useI18n } from "vue-i18n";
import { usePlatformStore } from "@/features/platform/store";
import type {
  AgentRuntimeConfiguration,
  Run,
  RunInput,
} from "@/shared/api/generated/openapi/types.gen";
import { idempotencyKey } from "@/shared/api/mutation";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { runPath } from "@/shared/routes";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import {
  fixedModelAccount,
  inspectModelTest,
  modelTestInput,
} from "./model-test";

const props = defineProps<{
  projectRef: string;
  configuration: AgentRuntimeConfiguration;
  blocked: boolean;
}>();
const platform = usePlatformStore();
const { t } = useI18n();
const account = computed(() => fixedModelAccount(props.configuration));
const busy = ref(false);
const problem = ref<AppProblem>();
const trial = ref<{
  run: Run;
  configuration: AgentRuntimeConfiguration;
  verified: boolean;
}>();
const activeTrial = computed(
  () =>
    trial.value &&
    !["SUCCEEDED", "FAILED", "CANCELLED"].includes(trial.value.run.state),
);
const lifetime = new AbortController();
onScopeDispose(() => lifetime.abort());
let submission: { input: RunInput; key: string } | undefined;

async function launch(): Promise<void> {
  if (busy.value || props.blocked || activeTrial.value || !account.value)
    return;
  const configuration = props.configuration;
  if (
    submission?.input.expectedAgentRuntimeConfigurationRef !==
      configuration.ref ||
    submission.input.projectRef !== props.projectRef
  )
    submission = {
      input: modelTestInput(
        props.projectRef,
        configuration,
        t("runtime.modelTest.title"),
      ),
      key: idempotencyKey(),
    };
  const { input, key } = submission;
  busy.value = true;
  problem.value = undefined;
  try {
    const run = await platform.launch(input, key);
    if (lifetime.signal.aborted) return;
    if (
      run.projectRef !== input.projectRef ||
      run.target.ref !== input.targetRef ||
      run.target.type !== "AGENT" ||
      run.ref !== run.rootRunRef
    )
      throw new Error("Model test creation identity mismatch");
    submission = undefined;
    trial.value = { run, configuration, verified: false };
  } catch (error) {
    if (!lifetime.signal.aborted) problem.value = asProblem(error);
  } finally {
    busy.value = false;
  }
}

async function refresh(): Promise<void> {
  const current = trial.value;
  if (!current || busy.value) return;
  busy.value = true;
  problem.value = undefined;
  try {
    const result = await inspectModelTest(
      current.run,
      current.configuration,
      lifetime.signal,
    );
    if (!lifetime.signal.aborted) {
      trial.value = {
        run: result.run,
        verified: result.verified,
        configuration: current.configuration,
      };
      problem.value = result.diagnosticProblem;
    }
  } catch (error) {
    if (!lifetime.signal.aborted) problem.value = asProblem(error);
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <details v-if="account || trial" class="runtime-model-test">
    <summary>{{ $t("runtime.modelTest.title") }}</summary>
    <p>{{ $t("runtime.modelTest.confirm") }}</p>
    <p v-if="blocked">{{ $t("runtime.modelTest.blocked") }}</p>
    <p v-if="account">
      {{
        $t("runtime.modelTest.route", {
          provider: configuration.provider,
          model: configuration.model,
          account,
        })
      }}
    </p>
    <button
      v-if="account"
      class="button"
      type="button"
      :disabled="blocked || busy || activeTrial"
      @click="launch"
    >
      {{ $t("runtime.modelTest.start") }}
    </button>
    <template v-if="trial">
      <p role="status">
        {{ $t(`states.${trial.run.state}`) }}
        <template v-if="trial.run.state === 'SUCCEEDED'">
          ·
          {{
            $t(
              trial.verified
                ? "runtime.modelTest.verified"
                : "runtime.modelTest.unverified",
            )
          }}
        </template>
      </p>
      <p v-if="trial.verified">
        {{
          $t("runtime.modelTest.route", {
            provider: trial.configuration.provider,
            model: trial.configuration.model,
            account: fixedModelAccount(trial.configuration),
          })
        }}
      </p>
      <RouterLink class="button" :to="runPath(trial.run.ref, projectRef)">{{
        $t("runtime.modelTest.open")
      }}</RouterLink>
      <button class="button" type="button" :disabled="busy" @click="refresh">
        {{ $t("common.refresh") }}
      </button>
    </template>
    <ProblemNotice v-if="problem" :problem="problem" compact />
  </details>
</template>

<style scoped>
.runtime-model-test summary {
  cursor: pointer;
}
.runtime-model-test p {
  overflow-wrap: anywhere;
}
.runtime-model-test .button + .button {
  margin-inline-start: var(--space-2);
}
</style>
