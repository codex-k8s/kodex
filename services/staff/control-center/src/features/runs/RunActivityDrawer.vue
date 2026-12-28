<script setup lang="ts">
import { supportViewRef } from "@/shared/api/support-context";
import { computed, ref, useId, watch } from "vue";
import { useI18n } from "vue-i18n";

import {
  buildRunActivityItems,
  executionKey,
  ordinaryRunActiveTranscriptItemId,
  type PresentedRunEvent,
  type RunActivityItem,
  type RunChatNotice,
  type RunChatReadingPosition,
} from "@/features/runs/run-activity";
import { indexVisibleRunSessionOwnership } from "@/features/runs/run-session-graph";
import type {
  Artifact,
  LogicalWorkSession,
  Run,
  RunNode,
  WorkMessage,
} from "@/shared/api/generated/openapi/types.gen";
import RunChatSessions from "@/features/runs/RunChatSessions.vue";
import { currentStageTiming } from "@/features/runs/run-stage-timing";
import { runtimeQueueMessage } from "@/shared/ui/runtime-queue";
import RunStageTimer from "@/features/runs/RunStageTimer.vue";
import ChatFilesPanel from "./ChatFilesPanel.vue";
import RunTranscript from "@/features/runs/RunTranscript.vue";

const props = withDefaults(
  defineProps<{
    open: boolean;
    filesOpen?: boolean;
    run: Run;
    activityRuns?: readonly Run[];
    nodes: RunNode[];
    events: PresentedRunEvent[];
    artifacts: Artifact[];
    initiatorSummary?: string;
    initialNodeRef?: string;
    selection?: string;
    workSessions?: LogicalWorkSession[];
    labelSession?: (
      session: Pick<LogicalWorkSession, "sessionRef" | "title">,
    ) => string;
    otherExecutions?: {
      run: Run;
      nodes: RunNode[];
      events: PresentedRunEvent[];
      initiatorSummary?: string;
    }[];
    debug?: boolean;
    readingPosition?: RunChatReadingPosition;
    workMessages?: WorkMessage[];
    commandBusy?: boolean;
    hideHistory?: boolean;
    earlierRoot?: string;
    historyBusy?: boolean;
    historyFailed?: boolean;
    launchNotice?: RunChatNotice;
    externalSessionFilter?: boolean;
  }>(),
  {
    initiatorSummary: undefined,
    activityRuns: () => [],
    initialNodeRef: undefined,
    selection: undefined,
    otherExecutions: () => [],
    workMessages: () => [],
  },
);
const contextField = `run-activity-context-${useId()}`;
const emit = defineEmits<{
  loadEarlier: [];
  download: [artifact: Artifact];
  closeFiles: [];
  retryFiles: [];
  selectSession: [nodeRef: string | undefined];
  readingPosition: [position: RunChatReadingPosition];
  cancelMessage: [message: WorkMessage];
  editMessage: [message: WorkMessage];
  clarifyMessage: [message: WorkMessage];
}>();
const { t } = useI18n();
const localSelection = ref("");
const selectedNodeRef = computed(() =>
  props.workSessions ? (props.selection ?? "") : localSelection.value,
);
function selectSession(event: Event): void {
  const ref = (event.target as HTMLSelectElement).value;
  if (!props.workSessions) localSelection.value = ref;
  emit("selectSession", ref || undefined);
}
const sessionNodes = computed(() =>
  props.nodes.filter((node) => node.type === "AGENT_EXECUTION"),
);
const sessionLabels = computed(
  () => new Map(sessionNodes.value.map((node) => [node.ref, node.displayName])),
);
const sessionAgents = computed(
  () =>
    new Map(
      props.workSessions?.map((session) => [
        session.sessionRef,
        session.agentRef,
      ]),
    ),
);
const workSessionLabels = computed(
  () =>
    new Map(
      props.workSessions?.map((session) => [
        session.sessionRef,
        props.labelSession?.(session) ?? session.title,
      ]),
    ),
);
const sessionOwnership = computed(() =>
  indexVisibleRunSessionOwnership(props.nodes),
);
const activeNode = computed(() =>
  sessionNodes.value.find((node) => node.ref === selectedNodeRef.value),
);
const notStarted = computed(() => {
  const node = activeNode.value;
  return Boolean(
    node &&
    !node.startedAt &&
    ["PLANNED", "QUEUED", "WAITING"].includes(node.state),
  );
});

const supportReadOnly = Boolean(supportViewRef());
const artifactsByRef = computed(
  () => new Map(props.artifacts.map((artifact) => [artifact.ref, artifact])),
);
function applyArtifact(item: RunActivityItem): Artifact | undefined {
  // Событие не содержит путь VFS. Только чтение конкретной версии с проверкой
  // прав может дополнить его. Не переносим путь на другую ревизию или запуск.
  // В режиме просмотра старое событие остаётся в истории и после
  // отзыва. Без точного чтения оно не подтверждает доступ к файлу.
  const snapshot = item.artifact;
  const fallback = supportReadOnly ? undefined : snapshot;
  const ref = item.artifactRef ?? snapshot?.ref;
  const current = ref && artifactsByRef.value.get(ref);
  if (!current) return fallback;
  if (!snapshot) return current;
  if (
    current.ref !== snapshot.ref ||
    current.projectRef !== snapshot.projectRef ||
    current.runRef !== snapshot.runRef ||
    current.source !== snapshot.source ||
    current.version < snapshot.version
  )
    return fallback;
  if (
    current.currentRevisionRef !== snapshot.currentRevisionRef ||
    current.revision !== snapshot.revision ||
    current.digest !== snapshot.digest
  )
    return {
      ...snapshot,
      folderPath: undefined,
      previewAvailable: false,
      nextActions: [],
    };
  return current;
}
const items = computed(() => {
  const rootItems = buildRunActivityItems(
    props.run,
    props.nodes,
    props.events,
    props.initiatorSummary,
  );
  const relatedItems = props.otherExecutions.flatMap(
    ({ run, nodes, events, initiatorSummary }) =>
      buildRunActivityItems(run, nodes, events, initiatorSummary),
  );
  const sentMessages = props.workMessages.map(
    (message): RunActivityItem => ({
      id: message.ref,
      kind: "initiator",
      actor: message.authorName,
      occurredAt: message.createdAt,
      summary:
        message.mode === "STOP"
          ? t("runs.delivery.stopRequest")
          : message.mode === "RESUME"
            ? t("runs.delivery.resumeRequest")
            : message.text,
      phase: "USER",
      messageKind: "USER_MESSAGE",
      workMessage: message,
      inputFiles: message.attachmentSetRef
        ? {
            attachmentSetRef: message.attachmentSetRef,
            purpose: "SESSION_TURN",
          }
        : undefined,
      revision: message.version,
      historical: false,
    }),
  );
  const allItems = [...rootItems, ...relatedItems, ...sentMessages];
  return [...new Map(allItems.map((item) => [item.id, item])).values()].map(
    (item) => ({
      ...item,
      // У ответа actor.ref может указывать на узел конкретного запуска.
      // У входного задания автор и адресат могут быть разными сотрудниками.
      avatarAgentRef:
        item.kind === "agent" &&
        item.phase !== "USER" &&
        item.execution &&
        sessionAgents.value.has(item.execution.sessionRef)
          ? sessionAgents.value.get(item.execution.sessionRef)
          : item.avatarAgentRef,
      contextLabel:
        props.workSessions && item.execution
          ? workSessionLabels.value.get(item.execution.sessionRef)
          : !props.initialNodeRef &&
              sessionNodes.value.length > 1 &&
              item.nodeRef
            ? sessionLabels.value.get(
                sessionOwnership.value.get(item.nodeRef) ?? "",
              )
            : undefined,
      artifact: applyArtifact(item),
    }),
  );
});
const filteredItems = computed(() =>
  selectedNodeRef.value
    ? items.value.filter((item) =>
        props.workSessions
          ? item.workMessage?.recipients.some(
              (entry) => entry.sessionRef === selectedNodeRef.value,
            ) ||
            item.execution?.sessionRef === selectedNodeRef.value ||
            item.inputSessionRef === selectedNodeRef.value ||
            item.inputFiles?.sessionRef === selectedNodeRef.value ||
            item.artifact?.sessionRef === selectedNodeRef.value
          : item.nodeRef &&
            sessionOwnership.value.get(item.nodeRef) === selectedNodeRef.value,
      )
    : items.value,
);
const activeRun = computed(() => {
  const node = props.nodes.find((entry) => entry.ref === selectedNodeRef.value);
  const runRef = node?.runRef ?? props.run.ref;
  return runRef === props.run.ref
    ? props.run
    : props.activityRuns.find((entry) => entry.ref === runRef);
});
const stageTiming = computed(() => {
  if (props.hideHistory || notStarted.value) return;
  const clocks = [
    {
      run: activeRun.value ?? props.run,
      nodes: props.nodes,
      events: props.events,
    },
    ...props.otherExecutions,
  ]
    .map((source) =>
      currentStageTiming(
        source,
        props.workSessions ? selectedNodeRef.value : undefined,
        props.workSessions ? undefined : selectedNodeRef.value,
      ),
    )
    .filter(Boolean);
  return clocks.length === 1 ? clocks[0] : undefined;
});
const executionStates = computed(() => {
  const states = new Map<string, string>();
  const nodes = [
    ...props.nodes,
    ...props.otherExecutions.flatMap((x) => x.nodes),
  ];
  const byRef = new Map(nodes.map((node) => [node.ref, node]));
  for (const { execution } of filteredItems.value) {
    const key = executionKey(execution);
    if (!key || !execution || states.has(key)) continue;
    const node = byRef.get(execution.nodeRef);
    if (
      node &&
      node.runRef === execution.runRef &&
      node.turnRef === execution.turnRef &&
      node.attempt === execution.attempt &&
      node.type === "AGENT_EXECUTION"
    )
      states.set(key, node.state === "WAITING" ? "WAITING_HUMAN" : node.state);
  }
  return states;
});
const activeItemId = computed(() => {
  if (props.workSessions) return undefined;
  if (!selectedNodeRef.value && props.run.source !== "SYSTEM_ASSISTANT") {
    if (props.run.state !== "RUNNING") return null;
    // Общая лента выбирает последний exact кандидат, а не состояние coordinator.
    // Каждый child требует собственный owner snapshot того же root/project.
    const candidates = new Set(
      [
        props.run,
        ...props.activityRuns.filter(
          (entry) =>
            entry.ref !== props.run.ref &&
            entry.rootRunRef === props.run.rootRunRef &&
            entry.projectRef === props.run.projectRef &&
            entry.source !== "SYSTEM_ASSISTANT",
        ),
      ].map((entry) =>
        ordinaryRunActiveTranscriptItemId(
          entry,
          props.nodes,
          filteredItems.value,
        ),
      ),
    );
    return (
      filteredItems.value.filter((item) => candidates.has(item.id)).at(-1)
        ?.id ?? null
    );
  }
  if (!activeRun.value) return null;
  return activeRun.value.source === "SYSTEM_ASSISTANT"
    ? undefined
    : ordinaryRunActiveTranscriptItemId(
        activeRun.value,
        props.nodes,
        filteredItems.value,
      );
});

watch(
  () => [props.initialNodeRef, props.selection] as const,
  ([initialNodeRef, selection]) => {
    localSelection.value = selection ?? initialNodeRef ?? "";
  },
  { immediate: true },
);
</script>

<template>
  <section v-if="open" class="run-activity-drawer" style="position: relative">
    <ChatFilesPanel
      v-if="filesOpen && run.projectRef"
      :items="filteredItems"
      :project-ref="run.projectRef"
      :earlier-root="earlierRoot"
      :history-busy="historyBusy"
      :history-failed="historyFailed"
      @close="emit('closeFiles')"
      @earlier="emit('loadEarlier')"
      @retry="emit('retryFiles')"
    />
    <div
      v-if="
        !hideHistory &&
        !externalSessionFilter &&
        !initialNodeRef &&
        (workSessions ? workSessions.length : sessionNodes.length > 1)
      "
      class="run-activity-drawer__tools"
    >
      <RunChatSessions
        v-if="workSessions"
        :sessions="workSessions"
        :selection="selection"
        @select="emit('selectSession', $event)"
      />
      <label v-else class="run-activity-drawer__session-filter">
        <span>{{ $t("runs.sessionFilter") }}</span>
        <select
          :value="selectedNodeRef"
          :id="contextField"
          :name="contextField"
          @change="selectSession"
        >
          <option value="">{{ $t("runs.allSessions") }}</option>
          <option
            v-for="session in sessionNodes"
            :key="session.ref"
            :value="session.ref"
          >
            {{ session.displayName }} · {{ $t(`states.${session.state}`) }}
          </option>
        </select>
      </label>
    </div>

    <div v-if="hideHistory" class="run-activity-drawer__body">
      <p v-if="launchNotice" role="status">{{ launchNotice.text }}</p>
    </div>
    <p v-else-if="notStarted" class="run-activity-drawer__empty" role="status">
      {{
        launchNotice?.imageFailure ||
        (activeRun &&
          runtimeQueueMessage(activeRun) &&
          launchNotice?.runRef === activeRun.ref)
          ? launchNotice.text
          : $t("runs.activityNotStarted")
      }}
    </p>
    <RunTranscript
      :workflow="run.target.type === 'WORKFLOW'"
      v-else
      :key="selectedNodeRef"
      class="run-activity-drawer__body"
      :items="filteredItems"
      :earlier-root="earlierRoot"
      :history-busy="historyBusy"
      :history-failed="historyFailed"
      @load-earlier="emit('loadEarlier')"
      :launch-notice="launchNotice"
      :active-item-id="activeItemId"
      :execution-states="executionStates"
      :debug="debug"
      :reading-position="readingPosition"
      :command-busy="commandBusy"
      :artifact-project-ref="run.projectRef"
      :recipient-scope="workSessions ? selectedNodeRef || undefined : undefined"
      :label-recipient="labelSession"
      conversation
      chronological
      @download="emit('download', $event)"
      @reading-position="emit('readingPosition', $event)"
      @cancel-message="emit('cancelMessage', $event)"
      @edit-message="emit('editMessage', $event)"
      @clarify-message="emit('clarifyMessage', $event)"
    />
    <RunStageTimer v-if="stageTiming" :timing="stageTiming" />
    <footer v-if="$slots.composer" class="run-activity-drawer__composer">
      <slot name="composer" />
    </footer>
  </section>
</template>

<style scoped>
.run-activity-drawer {
  display: flex;
  width: 100%;
  height: min(78dvh, 760px);
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  overflow: hidden;
  background: var(--surface);
}
.run-activity-drawer__empty {
  padding: 16px;
  color: var(--muted);
}
.run-activity-drawer__tools {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 8px 16px;
  border-bottom: 1px solid var(--border);
  background: var(--panel);
}
.run-activity-drawer__tools label {
  display: flex;
  min-width: 0;
  flex: 1 1 auto;
  align-items: center;
  gap: 10px;
}
.run-activity-drawer__session-filter > span {
  flex: 0 0 auto;
  color: var(--muted);
  font-size: 0.76rem;
}
.run-activity-drawer__tools select {
  min-width: 0;
  max-width: 520px;
  flex: 1 1 auto;
}
.run-activity-drawer__body {
  flex: 1 1 auto;
  min-height: 0;
  padding: 12px clamp(10px, 2vw, 28px);
  overflow: auto;
  overscroll-behavior: contain;
}
.run-activity-drawer__composer {
  flex: none;
  min-height: 0;
  max-height: 75%;
  overflow: auto;
  overscroll-behavior: contain;
  padding: 8px clamp(8px, 1.5vw, 20px);
  border-top: 1px solid var(--border);
  background: var(--surface);
}
@media (max-height: 540px) {
  .run-activity-drawer__composer {
    max-height: 60%;
    padding-block: 4px;
  }
}
.run-activity-drawer__composer :deep(.field) {
  margin: 0;
}
@media (max-width: 760px) {
  .run-activity-drawer__body {
    padding: 8px;
  }
  .run-activity-drawer__tools {
    padding: 6px 8px;
  }
}
</style>
