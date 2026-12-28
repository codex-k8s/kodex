<script setup lang="ts">
import { onBeforeUnmount, ref, shallowRef, useId } from "vue";
import { RouterLink } from "vue-router";
import type { OwnerGate } from "@/shared/api/generated/openapi/types.gen";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import { runPath } from "@/shared/routes";
import SafeMarkdown from "@/shared/ui/SafeMarkdown.vue";
import {
  shortenedStagePreview,
  stageResult,
  type StageWorkspace,
} from "../stage-result";

const props = defineProps<{
  gate: OwnerGate;
  read: (ref: string, signal: AbortSignal) => Promise<StageWorkspace>;
}>();
const regionId = useId();
const result = shallowRef<ReturnType<typeof stageResult>>();
const loading = ref(false);
const unavailable = ref(false);
let request: AbortController | undefined;

function close() {
  request?.abort();
  request = undefined;
  loading.value = false;
  unavailable.value = false;
  result.value = undefined;
}

async function toggle() {
  if (result.value || loading.value) {
    close();
    return;
  }
  close();
  const controller = new AbortController();
  request = controller;
  const owner = ownerRequestSignal();
  if (owner.aborted) {
    unavailable.value = true;
    return;
  }
  owner.addEventListener("abort", close, {
    once: true,
    signal: controller.signal,
  });
  loading.value = true;
  try {
    const current = props.gate;
    const workspace = await props.read(current.runRef, controller.signal);
    if (!controller.signal.aborted)
      result.value = stageResult(current, workspace);
  } catch {
    // Отказ в доступе, неполная история и удалённый запуск оставляют только превью.
  } finally {
    if (!controller.signal.aborted) {
      loading.value = false;
      unavailable.value = !result.value;
    }
  }
}

onBeforeUnmount(close);
</script>

<template>
  <div class="stage-result">
    <strong v-if="!result">{{
      $t(
        shortenedStagePreview(gate.contextSummary)
          ? "decisions.shortenedResult"
          : "decisions.resultPreview",
      )
    }}</strong>
    <button
      class="button"
      type="button"
      :aria-controls="regionId"
      :aria-expanded="Boolean(result)"
      :aria-busy="loading"
      @click="toggle"
    >
      {{
        $t(
          loading
            ? "common.cancel"
            : result
              ? "decisions.hideResult"
              : "decisions.showResult",
        )
      }}
    </button>
    <div :id="regionId">
      <template v-if="result">
        <p>
          {{
            $t("decisions.resultAttempt", {
              name: result.node.displayName,
              turn: result.turn,
              attempt: result.node.attempt,
              revision: result.message.revision,
            })
          }}
        </p>
        <RouterLink
          v-if="result.currentAttempt"
          :to="{
            path: runPath(gate.runRef, gate.projectRef),
            query: { nodeRef: result.node.ref },
          }"
          >{{ $t("decisions.openResultNode") }}</RouterLink
        >
        <SafeMarkdown :content="result.message.text" />
        <details>
          <summary>{{ $t("decisions.resultSource") }}</summary>
          <pre>{{ result.message.text }}</pre>
        </details>
      </template>
      <template v-else>
        <p v-if="loading" role="status">{{ $t("common.loading") }}</p>
        <p v-if="unavailable" role="alert">
          {{ $t("decisions.resultUnavailable") }}
        </p>
        <SafeMarkdown :content="gate.contextSummary" preview />
      </template>
    </div>
  </div>
</template>

<style scoped>
.stage-result {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  justify-items: start;
  gap: 8px;
  margin-top: 8px;
  overflow-wrap: anywhere;
}
.stage-result > div {
  min-width: 0;
  width: 100%;
}
.stage-result summary {
  cursor: pointer;
}
.stage-result pre {
  padding: 12px;
  background: var(--panel);
  white-space: pre-wrap;
}
</style>
