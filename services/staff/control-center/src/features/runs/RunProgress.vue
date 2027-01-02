<script setup lang="ts">
import { computed, ref, watch, onMounted } from "vue";
import { useI18n } from "vue-i18n";
import type {
  Artifact,
  OwnerGate,
  Run,
  RunEvent,
  RunGraph,
  RunNode,
} from "@/shared/api/generated/openapi/types.gen";
import ResultFileCard from "@/features/files/ResultFileCard.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { useServerMessage } from "@/shared/ui/server-message";
import {
  currentStageProgress,
  elapsedRunTime,
  executionFiles,
} from "./run-progress";
import WorkflowAttemptResults from "./WorkflowAttemptResults.vue";

const props = defineProps<{
  run: Run;
  graph: RunGraph;
  gates: OwnerGate[];
  gateLabel: (gate: OwnerGate) => string;
  returnGate: string;
  events: Record<number, RunEvent>;
  artifacts: Artifact[];
  expanded: boolean;
}>();
const emit = defineEmits<{
  activity: [node: RunNode];
  "update:expanded": [open: boolean];
  "update:returnGate": [gateRef: string];
}>();
function toggle(event: Event) {
  if (event.target instanceof HTMLDetailsElement)
    emit("update:expanded", event.target.open);
}
const { t, locale } = useI18n();
const decisionDate = computed(
  () =>
    new Intl.DateTimeFormat(locale.value, {
      dateStyle: "medium",
      timeStyle: "short",
    }),
);
const files = computed(() =>
  executionFiles(
    props.graph,
    props.events,
    props.artifacts,
    props.run.projectRef,
  ),
);
const serverMessage = useServerMessage();
const stages = computed(() => currentStageProgress(props.graph));
const elapsed = computed(() => elapsedRunTime(props.run));
const decisions = computed(() =>
  props.gates
    .filter(
      (gate) =>
        gate.state !== "OPEN" &&
        gate.runRef === props.run.ref &&
        gate.projectRef === props.run.projectRef &&
        props.run.gateRefs.includes(gate.ref),
    )
    .sort((a, b) => b.openedAt.localeCompare(a.openedAt)),
);

const panel = ref<HTMLElement>();
function rememberGate(event: MouseEvent, gateRef: string) {
  if (
    event.button === 0 &&
    !event.ctrlKey &&
    !event.metaKey &&
    !event.altKey &&
    !event.shiftKey
  )
    emit("update:returnGate", gateRef);
}
// Возвращаем фокус только на снова доступную ссылку. Не перехватываем
// управление, если пользователь уже выбрал другой элемент.
function restoreGate() {
  const key = props.returnGate;
  if (!key || !panel.value) return;
  const link = Array.from(
    panel.value.querySelectorAll<HTMLAnchorElement>("a[data-gate]"),
  ).find((item) => item.dataset.gate === key);
  if (!link) return;
  emit("update:returnGate", "");
  if (document.activeElement === document.body) link.focus();
}
onMounted(restoreGate);
watch(decisions, restoreGate, { flush: "post" });
</script>
<template>
  <details class="run-progress" :open="expanded" @toggle="toggle">
    <summary>
      <strong>{{ t("workflowResults.overview") }}</strong>
      <span v-if="stages.rework" class="run-progress__notice">{{
        t("workflowResults.freshness.REWORK_PENDING")
      }}</span>
      <span v-if="stages.active.length">{{
        t("workflowResults.activeStages", { names: stages.active.join(", ") })
      }}</span>
      <span v-if="run.target.type === 'WORKFLOW' && stages.published">{{
        t("workflowResults.currentAccepted", { count: stages.accepted })
      }}</span>
      <span v-if="elapsed">{{
        t("workflowResults.elapsed", { time: elapsed })
      }}</span>
    </summary>
    <div ref="panel" v-if="expanded" class="run-progress__body">
      <article v-for="node in graph.nodes" :key="node.ref">
        <div class="run-progress__stage">
          <button
            type="button"
            class="run-progress__open"
            @click="$emit('activity', node)"
          >
            {{ node.displayName }}
          </button>
          <small v-if="stages.stageAttempts.has(node.ref)">{{
            t("workflowResults.stageAttempt", {
              attempt: stages.stageAttempts.get(node.ref),
            })
          }}</small>
          <small v-else>{{
            t("runs.attempt", { attempt: node.attempt })
          }}</small>
          <StatusBadge :state="node.state" />
        </div>
        <p v-if="stages.incoming.has(node.ref)">
          {{
            t("workflowResults.afterStages", {
              names: stages.incoming.get(node.ref)?.join(", "),
            })
          }}
        </p>
        <ResultFileCard
          v-for="artifact in files.get(node.ref)"
          :key="artifact.currentRevisionRef"
          :artifact="artifact"
        />
        <WorkflowAttemptResults
          v-if="node.workflowResults?.length"
          :attempts="node.workflowResults"
          :sessions="graph.nodes"
          :artifacts="artifacts"
          :project-ref="run.projectRef"
          @activity="emit('activity', $event)"
        />
      </article>
      <article v-for="gate in decisions" :key="gate.ref">
        <div class="run-progress__stage">
          <RouterLink
            class="run-progress__open"
            :data-gate="gate.ref"
            @click="rememberGate($event, gate.ref)"
            :to="{
              path: '/decisions',
              query: { projectRef: gate.projectRef, gateRef: gate.ref },
            }"
          >
            {{ gateLabel(gate) }}
          </RouterLink>
          <StatusBadge :state="gate.state" />
          <time
            v-if="gate.decidedAt && Number.isFinite(Date.parse(gate.decidedAt))"
            :datetime="gate.decidedAt"
            >{{ decisionDate.format(new Date(gate.decidedAt)) }}</time
          >
        </div>
        <p v-if="gate.resolutionKind === 'SUPERSEDED'">
          {{ t("workflowResults.superseded") }}
        </p>
        <p v-if="gate.decisionComment">
          {{
            gate.textReview
              ? gate.decisionComment
              : serverMessage(gate.decisionComment)
          }}
        </p>
      </article>
    </div>
  </details>
</template>

<style scoped>
.run-progress {
  flex: none;
  min-width: 0;
  margin-bottom: 10px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
  overflow-wrap: anywhere;
}
.run-progress summary {
  padding: 12px;
  min-height: 44px;
  font-size: 0.875rem;
  cursor: pointer;
}
.run-progress summary span {
  margin-inline-start: 14px;
  color: var(--muted);
}
.run-progress summary .run-progress__notice {
  color: var(--warning);
}
.run-progress__body {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 360px), 1fr));
  max-height: 40dvh;
  overflow: auto;
  border-top: 1px solid var(--border);
  background: var(--border);
  gap: 1px;
}
.run-progress article {
  display: grid;
  align-content: start;
  gap: 8px;
  padding: 8px 12px;
  background: var(--surface);
  min-width: 0;
  font-size: 0.875rem;
}
.run-progress__stage {
  display: flex;
  align-items: center;
  gap: 4px 10px;
  flex-wrap: wrap;
}
.run-progress__open {
  min-height: 44px;
  display: inline-flex;
  align-items: center;
  max-width: 100%;
  padding: 0;
  border: 0;
  background: transparent;
  text-align: start;
  font-weight: 600;
  color: var(--accent);
  text-decoration: underline;
  text-underline-offset: 3px;
  cursor: pointer;
}
.run-progress p {
  margin: 0;
  white-space: pre-wrap;
}
.run-progress time,
.run-progress small {
  color: var(--muted);
}
@media (max-width: 600px) {
  .run-progress summary span {
    display: block;
    margin: 4px 0 0 14px;
  }
}
</style>
