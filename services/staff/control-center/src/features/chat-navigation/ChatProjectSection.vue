<script setup lang="ts">
import { computed, onBeforeUnmount, watch } from "vue";
import { useRoute } from "vue-router";
import { sameOriginAvatarUrl } from "@/features/agents/catalog/model";
import { usePlatformStore } from "@/features/platform/store";
import { loadCatalog } from "@/features/catalogs/api";
import { readProjectAssistant } from "@/features/assistant/api";
import {
  logicalWorkPath,
  useLogicalWorks,
} from "@/features/workboard/logical-works";
import {
  isEligibleAgent,
  isEligibleWorkflow,
} from "@/shared/api/execution-target-picker";
import { asProblem } from "@/shared/api/problem";
import type {
  ChatPinIdentity,
  LogicalWork,
  RunEvent,
} from "@/shared/api/generated/openapi/types.gen";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import ChatNavRow from "./ChatNavRow.vue";
import { resourceIconPath } from "./entity-icon-api";
import ChatPinButton from "./ChatPinButton.vue";
import { pinKey } from "./pins";
import { useChatTreePage } from "./catalog";
import {
  chatNodeKey,
  compareLastUse,
  projectAssistantChatPath,
  targetChatPath,
  type ChatSection,
} from "./model";

const props = defineProps<{
  owner: string;
  projectRef: string;
  section: ChatSection;
  expanded: Readonly<Record<string, boolean>>;
  lastUsed: Readonly<Record<string, number>>;
  readThrough: Readonly<Record<string, number>>;
  pinned: ReadonlySet<string>;
  pinDisabled: boolean;
}>();
const emit = defineEmits<{
  expand: [key: string, value: boolean];
  open: [key: string];
  read: [key: string, timestamp: number];
  pin: [identity: ChatPinIdentity];
}>();
const route = useRoute();
const platform = usePlatformStore();
const scope = () =>
  props.owner
    ? JSON.stringify([props.owner, props.projectRef, props.section])
    : "";
const catalog = useChatTreePage(
  () => (props.section === "runs" ? "" : scope()),
  (cursor, signal) =>
    loadCatalog(
      props.section === "workflows" ? "workflows" : "agents",
      "",
      signal,
      cursor,
      props.projectRef,
      30,
    ),
  (item) => item.ref,
);
const assistants = useChatTreePage(
  () => (props.section === "agents" ? scope() : ""),
  async (_cursor, signal) => {
    try {
      const profile = await readProjectAssistant(props.projectRef, signal);
      return { items: profile.state === "ACTIVE" ? [profile] : [] };
    } catch (error) {
      if (["not-found", "forbidden"].includes(asProblem(error).kind))
        return { items: [] };
      throw error;
    }
  },
  (profile) => profile.ref,
);
const {
  items: works,
  nextPageToken,
  loading: worksLoading,
  loadingMore,
  problem: workProblem,
  reload,
  loadMore,
  invalidate,
} = useLogicalWorks(
  () => (props.section === "runs" ? props.owner : ""),
  () => ({ projectRef: props.projectRef }),
  () => 20,
);
const {
  items: catalogItems,
  cursor,
  loading: catalogLoading,
  problem: catalogProblem,
  load,
} = catalog;
const { items: assistantItems, problem: assistantProblem } = assistants;
const assistant = computed(() => assistantItems.value[0]);
interface TargetRow {
  key: string;
  ref: string;
  title: string;
  path: string;
  icon: "AGENT" | "WORKFLOW";
  image?: string;
  state: string;
}
const targetRows = computed(() =>
  catalogItems.value
    .flatMap<TargetRow>((item) => {
      const agent = item.agent;
      const workflow = item.workflow;
      if (item.projectRef !== props.projectRef) return [];
      if (
        agent &&
        agent.ref !== assistant.value?.agentRef &&
        isEligibleAgent(agent)
      )
        return [
          {
            key: chatNodeKey("AGENT", agent.ref),
            ref: agent.ref,
            title: agent.name,
            path: targetChatPath(item.projectRef, "AGENT", item.ref),
            icon: "AGENT",
            image: sameOriginAvatarUrl(
              agent.avatar?.contentPath ?? agent.avatarUrl,
            ),
            state: agent.state,
          },
        ];
      if (workflow && isEligibleWorkflow(workflow))
        return [
          {
            key: chatNodeKey("WORKFLOW", workflow.ref),
            ref: workflow.ref,
            title: workflow.name,
            path: targetChatPath(item.projectRef, "WORKFLOW", item.ref),
            icon: "WORKFLOW",
            image: resourceIconPath(workflow.iconContentPath),
            state: workflow.state,
          },
        ];
      return [];
    })
    .sort((left, right) => compareLastUse(props.lastUsed, left, right)),
);

function latestMessages(work: LogicalWork): Map<string, number> {
  const visibleSessionRefs = new Set(
    work.sessions.map((session) => session.sessionRef),
  );
  const messageTimes = new Map<string, number>();
  for (const session of work.sessions) {
    const timestamp = Date.parse(session.lastMessageAt ?? "");
    if (Number.isFinite(timestamp))
      messageTimes.set(session.sessionRef, timestamp);
  }
  for (const rootRef of work.executionRootRefs) {
    for (const event of Object.values(platform.events[rootRef] ?? {})) {
      if (!isAssistantMessage(event)) continue;
      const sessionRef = event.execution?.sessionRef;
      if (!sessionRef || !visibleSessionRefs.has(sessionRef)) continue;
      const timestamp = Date.parse(event.occurredAt);
      if (Number.isFinite(timestamp))
        messageTimes.set(
          sessionRef,
          Math.max(messageTimes.get(sessionRef) ?? 0, timestamp),
        );
    }
  }
  return messageTimes;
}
function isAssistantMessage(event: RunEvent): boolean {
  return Boolean(
    event.actor &&
    ["AGENT", "SYSTEM_ASSISTANT"].includes(event.actor.kind) &&
    event.message?.text.trim() &&
    (event.message.phase === "COMMENTARY" || event.message.phase === "FINAL"),
  );
}
const workRows = computed(() =>
  works.value
    .map((work) => {
      const latest = latestMessages(work);
      return {
        ...work,
        key: chatNodeKey("WORK", work.rootRunRef),
        messageAt: Math.max(0, ...latest.values()),
        children: work.sessions
          .map((session) => ({
            ...session,
            key: chatNodeKey("SESSION", session.sessionRef, work.rootRunRef),
            messageAt: latest.get(session.sessionRef) ?? 0,
          }))
          .sort((left, right) => compareLastUse(props.lastUsed, left, right)),
      };
    })
    .sort((left, right) => compareLastUse(props.lastUsed, left, right)),
);
watch([workRows, () => route.fullPath], ([rows]) => {
  const selected = rows.find((work) => work.rootRunRef === route.params.runRef);
  if (!selected || route.query.chat !== "1") return;
  const child = selected.children.find(
    (item) => item.sessionRef === route.query.sessionRef,
  );
  if (child) emit("read", child.key, child.messageAt);
  else if (!route.query.sessionRef) {
    emit("read", selected.key, selected.messageAt);
    for (const session of selected.children)
      emit("read", session.key, session.messageAt);
  }
});
function isUnread(item: { key: string; messageAt: number }): boolean {
  return item.messageAt > (props.readThrough[item.key] ?? 0);
}
function childPinIdentity(
  kind: ChatPinIdentity["kind"],
  ref: string,
  workRef?: string,
): ChatPinIdentity {
  return { kind, ref, projectRef: props.projectRef, workRef };
}
function pinnedItem(
  kind: ChatPinIdentity["kind"],
  ref: string,
  workRef?: string,
): boolean {
  return props.pinned.has(pinKey(childPinIdentity(kind, ref, workRef)));
}
let timer: ReturnType<typeof setTimeout> | undefined;
watch(
  () =>
    props.section === "runs"
      ? [
          platform.realtimeSnapshot("RUN", props.projectRef),
          ...platform
            .realtimeRuns(props.projectRef)
            .map((run) => `${run.ref}:${run.state}`),
        ]
      : props.section === "agents"
        ? Object.values(platform.agents)
            .filter((item) => item.projectRef === props.projectRef)
            .map((item) => `${item.ref}:${String(item.version)}`)
            .join("|")
        : Object.values(platform.workflows)
            .filter((item) => item.projectRef === props.projectRef)
            .map((item) => `${item.ref}:${String(item.version)}`)
            .join("|"),
  () => {
    if (props.section === "runs") {
      invalidate();
      return;
    }
    clearTimeout(timer);
    timer = setTimeout(() => {
      void catalog.load();
      if (props.section === "agents") void assistants.load();
    }, 400);
  },
);
onBeforeUnmount(() => clearTimeout(timer));
</script>

<template>
  <div class="chat-project-section">
    <template v-if="section === 'runs'">
      <ProblemNotice
        v-if="workProblem"
        :problem="workProblem"
        @retry="reload"
      />
      <div v-for="work in workRows" :key="work.key">
        <ChatNavRow
          :title="work.title"
          :path="logicalWorkPath(work, undefined, true)"
          icon="RUN"
          :state="work.state"
          :unread="isUnread(work)"
          :expanded="
            work.children.length ? Boolean(expanded[work.key]) : undefined
          "
          @expand="emit('expand', work.key, !expanded[work.key])"
          @open="emit('open', work.key)"
        >
          <ChatPinButton
            :title="work.title"
            :pinned="pinnedItem('WORK', work.rootRunRef)"
            :disabled="pinDisabled"
            @toggle="emit('pin', childPinIdentity('WORK', work.rootRunRef))"
          />
        </ChatNavRow>
        <div
          v-if="expanded[work.key] && work.children.length"
          class="chat-project-section__children"
        >
          <div class="chat-project-section__session-heading">
            <span>{{ $t("chatNavigation.sessions") }}</span>
            <ChatPinButton
              :title="$t('chatNavigation.sessionBranch', { work: work.title })"
              :pinned="pinnedItem('WORK_SESSIONS', work.rootRunRef)"
              :disabled="pinDisabled"
              @toggle="
                emit('pin', childPinIdentity('WORK_SESSIONS', work.rootRunRef))
              "
            />
          </div>
          <ChatNavRow
            v-for="child in work.children"
            :key="child.key"
            :title="child.title"
            :path="logicalWorkPath(work, child.sessionRef, true)"
            icon="AGENT"
            :state="child.state"
            :unread="isUnread(child)"
            @open="emit('open', child.key)"
          >
            <ChatPinButton
              :title="child.title"
              :pinned="pinnedItem('SESSION', child.sessionRef, work.rootRunRef)"
              :disabled="pinDisabled"
              @toggle="
                emit(
                  'pin',
                  childPinIdentity(
                    'SESSION',
                    child.sessionRef,
                    work.rootRunRef,
                  ),
                )
              "
            />
          </ChatNavRow>
        </div>
      </div>
      <p v-if="worksLoading && !workRows.length" role="status">
        {{ $t("common.loading") }}
      </p>
      <p v-else-if="!workRows.length && !workProblem">
        {{ $t("workboard.noRuns") }}
      </p>
      <button
        v-if="nextPageToken"
        class="button button--ghost"
        type="button"
        :disabled="loadingMore || worksLoading"
        @click="loadMore"
      >
        {{ $t(loadingMore ? "common.loading" : "chatNavigation.loadMore") }}
      </button>
    </template>
    <template v-else>
      <ProblemNotice
        v-if="assistantProblem"
        :problem="assistantProblem"
        @retry="assistants.load()"
      />
      <ChatNavRow
        v-if="assistant"
        :title="assistant.name"
        :path="projectAssistantChatPath(projectRef)"
        icon="AGENT"
      />
      <ProblemNotice
        v-if="catalogProblem"
        :problem="catalogProblem"
        @retry="load()"
      />
      <ChatNavRow
        v-for="target in targetRows"
        :key="target.key"
        :title="target.title"
        :path="target.path"
        :icon="target.icon"
        :image="target.image"
        :state="target.state"
        @open="emit('open', target.key)"
      >
        <ChatPinButton
          :title="target.title"
          :pinned="pinnedItem(target.icon, target.ref)"
          :disabled="pinDisabled"
          @toggle="emit('pin', childPinIdentity(target.icon, target.ref))"
        />
      </ChatNavRow>
      <p v-if="catalogLoading && !targetRows.length" role="status">
        {{ $t("common.loading") }}
      </p>
      <p v-else-if="!targetRows.length && !assistant && !catalogProblem">
        {{ $t("common.empty") }}
      </p>
      <button
        v-if="cursor"
        class="button button--ghost"
        type="button"
        :disabled="catalogLoading"
        @click="load(true)"
      >
        {{ $t(catalogLoading ? "common.loading" : "chatNavigation.loadMore") }}
      </button>
    </template>
  </div>
</template>

<style scoped>
.chat-project-section {
  min-width: 0;
}
.chat-project-section__children {
  margin-inline-start: 24px;
  padding-inline-start: 6px;
  border-inline-start: 1px solid var(--border);
}
.chat-project-section p {
  margin: 4px 6px;
  color: var(--muted);
  font-size: 0.8rem;
}
.chat-project-section__session-heading {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding-inline-start: 4px;
  color: var(--muted);
  font-size: 0.75rem;
}
</style>
