<script setup lang="ts">
import { computed, ref } from "vue";
import type { PresentedRunEvent } from "../../src/features/runs/run-activity";
import RunActivityDrawer from "../../src/features/runs/RunActivityDrawer.vue";
import RunGraphCanvas from "../../src/features/runs/RunGraphCanvas.vue";
import { projectRunSessionGraph } from "../../src/features/runs/run-session-graph";
import ModalDialog from "../../src/shared/ui/ModalDialog.vue";
import type {
  Run,
  RunNode,
  RunEdge,
} from "../../src/shared/api/generated/openapi/types.gen";

const params = new URLSearchParams(location.search);
const large = params.has("large");
const fileRead = params.has("fileRead");
const messagePreview = params.has("messagePreview");
const nodes = ref<RunNode[]>([]);
const edges = ref<RunEdge[]>([]);
const selectedRef = ref("coordinator_0");
function addNode(ref: string, parent?: string, coordinator = false): RunNode {
  const index = nodes.value.length;
  const createdAt = new Date(
    Date.UTC(2026, 0, 1, 0, 0, index * 2),
  ).toISOString();
  const node: RunNode = {
    ref,
    runRef: "run_example",
    type: "AGENT_EXECUTION",
    state: "SUCCEEDED",
    displayName: coordinator ? "Координатор" : `Исполнитель ${String(index)}`,
    agentRef: coordinator ? "agent_coordinator" : `agent_${String(index)}`,
    parentNodeRef: parent,
    createdAt,
    startedAt: createdAt,
    finishedAt: new Date(Date.parse(createdAt) + 1000).toISOString(),
    attempt: 1,
    artifactRefs: [],
    childRunRefs: [],
    nextActions: [],
  };
  nodes.value.push(node);
  return node;
}
function link(
  source: string,
  target: string,
  type: RunEdge["type"] = "DELEGATED_TO",
) {
  edges.value.push({
    ref: `edge_${String(edges.value.length)}`,
    runRef: "run_example",
    sourceNodeRef: source,
    targetNodeRef: target,
    type,
    label: "",
  });
}
const history = addNode("history_root");
history.type = "ROOT_PROCESS";
history.displayName = "Предыдущий запуск";
const root = addNode("root");
root.type = "ROOT_PROCESS";
root.displayName = "Текущий запуск";
link(history.ref, root.ref, "CONTINUES");
let previous = addNode("coordinator_0", root.ref, true);
link(root.ref, previous.ref);
for (let phase = 1; phase <= (large ? 20 : 2); phase++) {
  for (let branch = 0; branch < (large ? 3 : 1); branch++) {
    const child = addNode(
      `child_${String(phase)}_${String(branch)}`,
      previous.ref,
    );
    link(previous.ref, child.ref);
    if (large && branch === 1) {
      const nested = addNode(`nested_${String(phase)}`, child.ref);
      link(child.ref, nested.ref);
      link(nested.ref, child.ref, "CALLBACK_TO");
    }
    link(child.ref, previous.ref, "CALLBACK_TO");
  }
  const next = addNode(`coordinator_${String(phase)}`, previous.ref, true);
  link(previous.ref, next.ref, "CONTINUES");
  previous = next;
}
previous.state = "QUEUED";
delete previous.startedAt;
delete previous.finishedAt;
const sessionGraph = computed(() =>
  projectRunSessionGraph({
    runRef: "run_example",
    revision: 1,
    sequence: 62,
    nodes: nodes.value,
    edges: edges.value,
  }),
);
const workDialog = ref<RunNode | "all">();
const run: Run = {
  ref: "run_example",
  rootRunRef: "run_example",
  sessionRef: "ses_example",
  projectRef: "prj_example",
  version: 1,
  attempt: 1,
  graphRevision: 1,
  lastEventSequence: 62,
  createdAt: "2026-01-01T00:00:00Z",
  state: "RUNNING",
  source: "CONTROL_CENTER",
  initiator: { ref: "usr_example", displayName: "Владелец" },
  target: {
    type: "AGENT",
    ref: "agent_coordinator",
    displayName: "Координатор",
    version: 1,
  },
  title: "Синтетический запуск",
  titleSource: "USER_EDITED",
  activitySummary: "",
  usage: {
    totalTokens: 0,
    inputTokens: 0,
    cachedInputTokens: 0,
    cacheWriteInputTokens: 0,
    modelContextWindow: 0,
    outputTokens: 0,
    reasoningOutputTokens: 0,
  },
  artifactRefs: [],
  gateRefs: [],
  nextActions: [],
};
const entries = ref<PresentedRunEvent[]>(
  Array.from({ length: 60 }, (_, index) => {
    const nodeRef = index % 2 === 0 ? "coordinator_0" : "child_1_0";
    return {
      ref: `event_${String(index)}`,
      runRef: run.ref,
      nodeRef,
      sequence: index + 1,
      type: "TURN_PROGRESS",
      summary: "",
      displaySummary: "",
      execution: {
        runRef: run.ref,
        nodeRef,
        sessionRef: run.sessionRef,
        turnRef: `turn_${nodeRef}`,
        turnNumber: 1,
        attempt: 1,
      },
      message: {
        ref: `message_${String(index)}`,
        phase: "COMMENTARY",
        source: { origin: "ORDINARY" },
        revision: 1,
        text:
          messagePreview && index === 50
            ? [
                ...Array.from(
                  { length: 32 },
                  (_, line) => `Учебный абзац ${String(line + 1)}.`,
                ),
                "[Последняя ссылка](#test-message)",
                "| Название | Результат |\n| --- | --- |\n| Учебная строка | Готово |",
                "```text\nСтрока для проверки\n```",
              ].join("\n\n")
            : `Запись ${String(index + 1).padStart(2, "0")}`,
      },
      graphRevision: 1,
      occurredAt: new Date(Date.UTC(2026, 0, 1, 0, 0, index)).toISOString(),
      run: {
        ref: run.ref,
        version: 1,
        state: run.state,
        graphRevision: 1,
        lastEventSequence: index + 1,
        artifactRefs: [],
        gateRefs: [],
        usage: run.usage,
        nextActions: [],
      },
    };
  }),
);
const baseToolEvent = entries.value.at(-2);
if (baseToolEvent) {
  const toolCall: NonNullable<PresentedRunEvent["toolCall"]> = {
    ref: "call_example",
    tool: fileRead ? "read_file" : "catalog.lookup",
    safeParameters: fileRead
      ? { purpose: "PROJECT_FILE" }
      : { query: "report", credential: "PARAMETER_CANARY" },
    state: "RUNNING",
    revision: 1,
    durationMs: 0,
    safeResult: "RUNNING",
    auditRef: "aud_example",
  };
  const toolEvent: PresentedRunEvent = {
    ...baseToolEvent,
    ref: "evt_tool_start",
    sequence: 61,
    occurredAt: "2026-01-01T00:02:00Z",
    type: "TOOL_CALL_RECORDED",
    message: undefined,
    toolCall,
  };
  entries.value.push(toolEvent, {
    ...toolEvent,
    ref: "evt_tool_end",
    sequence: 62,
    occurredAt: "2026-01-01T00:02:01Z",
    toolCall: {
      ...toolCall,
      state: "SUCCEEDED",
      revision: 2,
      durationMs: 20,
      safeResult: JSON.stringify(
        fileRead
          ? {
              version: 1,
              kind: "read_file_page",
              size_bytes: 4096,
              offset_bytes: 4,
              next_offset_bytes: 71,
              eof: false,
            }
          : {
              matches: 3,
              detail: "a".repeat(1840) + "OMITTED_TAIL",
              token: "RESULT_CANARY",
            },
      ),
    },
  });
}
const active = computed(() =>
  nodes.value.filter((n) => n.state === "RUNNING").map((n) => n.ref),
);
function advance() {
  const next = addNode("live_child", previous.ref);
  next.state = "RUNNING";
  link(previous.ref, next.ref);
  selectedRef.value = next.ref;
}
</script>
<template>
  <main>
    <header>
      <button
        @click="advance"
        :disabled="nodes.some((n) => n.ref === 'live_child')"
      >
        Добавить активную ветку</button
      ><output data-testid="selection">{{ selectedRef }}</output>
    </header>
    <RunGraphCanvas
      :nodes="sessionGraph.nodes"
      :edges="sessionGraph.edges"
      :selected-ref="selectedRef"
      :active-node-refs="active"
      compact
      @select="selectedRef = $event.ref"
      @activity="workDialog = 'all'"
      @details="workDialog = $event"
    />
    <ModalDialog
      v-if="workDialog"
      :title="
        workDialog === 'all'
          ? $t('runs.activityAll')
          : $t('runs.activityForNode', { name: workDialog.displayName })
      "
      size="xl"
      @close="workDialog = undefined"
    >
      <RunActivityDrawer
        open
        :run="run"
        :nodes="nodes"
        :artifacts="[]"
        :events="entries"
        :initial-node-ref="workDialog === 'all' ? undefined : workDialog.ref"
      />
    </ModalDialog>
  </main>
</template>
<style scoped>
main {
  height: 100dvh;
  display: grid;
  grid-template-rows: 48px minmax(0, 1fr);
}
header {
  display: flex;
  gap: 16px;
  align-items: center;
  padding: 8px;
}
</style>
