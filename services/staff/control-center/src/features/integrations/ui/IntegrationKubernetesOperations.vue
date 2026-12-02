<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref } from "vue";
import { usePlatformStore } from "@/features/platform/store";
import KubernetesCaptureHistoryPanel from "@/features/runs/KubernetesCaptureHistoryPanel.vue";
import KubernetesStreamInputPanel from "@/features/runs/KubernetesStreamInputPanel.vue";
import KubernetesToolPanel from "@/features/runs/KubernetesToolPanel.vue";
import AsyncState from "@/shared/ui/AsyncState.vue";

const props = defineProps<{ runRef: string; nodeRef: string }>();
const platform = usePlatformStore();
const controller = new AbortController();
const ready = ref(false);
const run = computed(() => platform.runs[props.runRef]);
const problem = computed(() => platform.runProblems[props.runRef]);
const validSession = computed(() => {
  const root = run.value?.rootRunRef;
  return (
    !!root &&
    platform.graphs[root]?.nodes.some(
      (node) =>
        node.ref === props.nodeRef &&
        node.runRef === props.runRef &&
        (node.type === "ROOT_PROCESS" || node.type === "AGENT_EXECUTION"),
    )
  );
});
async function load(): Promise<void> {
  ready.value = false;
  await platform.loadRun(props.runRef, controller.signal);
  if (!controller.signal.aborted) ready.value = true;
}
onMounted(load);
onScopeDispose(() => controller.abort());
</script>

<template>
  <section
    class="stack"
    :aria-label="$t('kubernetesTool.title')"
    data-testid="integration-kubernetes-operations"
  >
    <AsyncState :loading="!ready" :problem="problem" @retry="load">
      <template v-if="validSession">
        <RouterLink
          v-if="run"
          :to="{ name: 'run', params: { runRef: run.rootRunRef } }"
        >
          {{ $t("runs.title") }}
        </RouterLink>
        <KubernetesToolPanel
          :run-ref="runRef"
          :node-ref="nodeRef"
          :show-captures="false"
        />
        <KubernetesCaptureHistoryPanel :run-ref="runRef" :node-ref="nodeRef" />
        <KubernetesStreamInputPanel :run-ref="runRef" :node-ref="nodeRef" />
      </template>
      <p v-else role="status">{{ $t("kubernetesTool.unavailable") }}</p>
    </AsyncState>
  </section>
</template>
