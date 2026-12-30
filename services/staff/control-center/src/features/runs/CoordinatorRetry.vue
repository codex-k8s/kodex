<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from "vue";
import type {
  Run,
  RunNode,
  RunNodeRetry,
} from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import {
  inspectCoordinatorRetry,
  submitCoordinatorRetry,
} from "./coordinator-retry";

const props = defineProps<{ run: Run; node: RunNode; busy: boolean }>();
const emit = defineEmits<{
  queued: [nodeRef: string];
  pending: [value: boolean];
}>();
const decision = ref<RunNodeRetry>();
const checked = ref(false);
const problem = ref<AppProblem>();
const refresh = ref(0);
let generation = 0;
let submitting = false;
function release() {
  if (!submitting) return;
  submitting = false;
  emit("pending", false);
}
onBeforeUnmount(release);
watch(
  [() => props.run.ref, () => props.run.version, () => props.node.ref, refresh],
  async (_, __, onCleanup) => {
    const controller = new AbortController();
    const current = ++generation;
    onCleanup(() => {
      controller.abort();
      generation++;
    });
    decision.value = undefined;
    checked.value = false;
    problem.value = undefined;
    try {
      const view = await inspectCoordinatorRetry(
        props.run,
        props.node,
        controller.signal,
      );
      if (generation === current) decision.value = view;
    } catch (error) {
      if (generation !== current) return;
      const failure = asProblem(error);
      if (failure.status !== 403 && failure.status !== 404)
        problem.value = failure;
    }
  },
  { immediate: true },
);

async function submit() {
  if (submitting || props.busy || !decision.value || !checked.value) return;
  const current = generation;
  submitting = true;
  emit("pending", true);
  try {
    const next = await submitCoordinatorRetry(
      props.run,
      props.node,
      decision.value,
      checked.value,
    );
    if (generation === current) {
      decision.value = undefined;
      emit("queued", next);
    }
  } catch (error) {
    if (generation === current) {
      problem.value = asProblem(error);
      decision.value = undefined;
    }
  } finally {
    release();
  }
}
</script>
<template>
  <ProblemNotice v-if="problem" :problem="problem" compact @retry="refresh++" />
  <section
    v-else-if="decision"
    class="coordinator-retry"
    :aria-label="$t('runs.retryNode')"
  >
    <strong>{{
      $t("runs.retryNodeTitle", {
        name: node.displayName,
        attempt: node.attempt,
      })
    }}</strong>
    <p>{{ $t("runs.retryNodeWarning") }}</p>
    <label
      ><input v-model="checked" type="checkbox" :disabled="busy" />
      {{ $t("runs.retryNodeReviewed") }}</label
    >
    <button
      type="button"
      class="button button--primary"
      :disabled="busy || !checked"
      @click="submit"
    >
      {{ $t("runs.retryNode") }}
    </button>
  </section>
</template>
<style scoped>
.coordinator-retry {
  display: grid;
  justify-items: start;
  gap: 0.55rem;
  padding: 0.75rem;
  border: 1px solid currentColor;
  border-radius: 0.65rem;
  overflow-wrap: anywhere;
}
.coordinator-retry p {
  margin: 0;
}
</style>
