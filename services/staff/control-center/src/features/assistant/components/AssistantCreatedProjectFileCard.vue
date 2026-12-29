<script setup lang="ts">
import { computed, ref } from "vue";

import { assistantCreatedProjectFileTarget } from "@/features/assistant/model";
import { watchAssistantReadback } from "@/features/assistant/readback-lifecycle";
import { requestSignal } from "@/shared/api/client";
import { getArtifact } from "@/shared/api/generated/openapi/sdk.gen";
import type {
  Artifact,
  AssistantPlan,
} from "@/shared/api/generated/openapi/types.gen";
import { unwrap } from "@/shared/api/problem";
import StatusBadge from "@/shared/ui/StatusBadge.vue";

const props = defineProps<{ plan: AssistantPlan; operationRef: string }>();
const target = computed(() =>
  assistantCreatedProjectFileTarget(props.plan, props.operationRef),
);
const artifact = ref<Artifact>();
const loading = ref(false);
const problem = ref(false);
const refresh = watchAssistantReadback(target, {
  loading,
  problem,
  reset: () => {
    artifact.value = undefined;
  },
  read: async (value, signal) =>
    (
      await unwrap(
        getArtifact({
          path: { artifactRef: value.artifactRef },
          signal: requestSignal(signal),
        }),
      )
    ).data,
  apply: (value, next) => {
    if (next.ref !== value.artifactRef || next.projectRef !== value.projectRef)
      throw new Error("Assistant file readback mismatch");
    artifact.value = next;
  },
});
</script>

<template>
  <section v-if="target" class="assistant-created-file" aria-live="polite">
    <header>
      <strong>{{ $t("assistant.createdFile.title") }}</strong>
      <StatusBadge v-if="artifact" :state="artifact.lifecycleState" />
    </header>
    <p v-if="loading && !artifact">{{ $t("common.loading") }}</p>
    <p v-if="problem" class="field-error" role="alert">
      {{ $t("assistant.createdFile.loadFailed") }}
    </p>
    <template v-if="artifact">
      <p>
        <strong>{{ artifact.fileName }}</strong>
      </p>
      <p>{{ $t("assistant.createdFile.next") }}</p>
    </template>
    <div class="assistant-created-file__actions">
      <button
        class="button"
        type="button"
        :disabled="loading"
        @click="refresh()"
      >
        {{ $t("common.refresh") }}
      </button>
      <RouterLink
        v-if="artifact"
        class="button button--primary"
        :to="{
          name: 'files',
          params: { projectRef: target.projectRef },
          query: { artifactRef: target.artifactRef },
        }"
      >
        {{ $t("assistant.createdFile.open") }}
      </RouterLink>
    </div>
  </section>
</template>

<style scoped src="./assistant-result-card.css"></style>
