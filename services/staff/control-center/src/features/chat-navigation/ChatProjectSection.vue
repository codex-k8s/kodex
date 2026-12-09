<script setup lang="ts">
import { computed, onBeforeUnmount, watch } from "vue";
import { useRoute } from "vue-router";
import { usePlatformStore } from "@/features/platform/store";
import { loadCatalog } from "@/features/catalogs/api";
import { readProjectAssistant } from "@/features/assistant/api";
import {
  logicalWorkPath,
  type useLogicalWorks,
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
import AssistantChatBranch from "./AssistantChatBranch.vue";
import ChatNavRow from "./ChatNavRow.vue";
import { resourceIconPath } from "./entity-icon-api";
import ChatPinButton from "./ChatPinButton.vue";
import { pinKey } from "./pins";
import { useChatTreePage } from "./catalog";
import {
  chatNodeKey,
  compareLastUse,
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
  workCatalog?: ReturnType<typeof useLogicalWorks>;
}>();
const emit = defineEmits<{
  expand: [key: string, value: boolean];
  open: [key: string];
  read: [key: string, timestamp: number];
  pin: [identity: ChatPinIdentity];
  loadWorks: [];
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
const works = computed(() => props.workCatalog?.items.value ?? []);
const worksLoading = computed(
  () => !props.workCatalog || props.workCatalog.loading.value,
);
const loadingMore = computed(
  () => props.workCatalog?.loadingMore.value ?? false,
);
const nextPageToken = computed(() => props.workCatalog?.nextPageToken.value);
const workProblem = computed(() => props.workCatalog?.problem.value);
watch(
  scope,
  (current) => {
    if (current) emit("loadWorks");
  },
  { immediate: true },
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
  kind: "AGENT" | "WORKFLOW";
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
            kind: "AGENT",
            image: agent.avatar?.contentPath ?? agent.avatarUrl,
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
            kind: "WORKFLOW",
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
type WorkRow = (typeof workRows.value)[number];
type WorkSessionRow = WorkRow["children"][number];
interface TargetSession {
  work: WorkRow;
  child: WorkSessionRow;
}
const targetSessions = computed(() => {
  const result = new Map<string, TargetSession[]>();
  const append = (key: string, value: TargetSession) => {
    const children = result.get(key);
    if (children) children.push(value);
    else result.set(key, [value]);
  };
  for (const work of workRows.value) {
    for (const child of work.children) {
      const agentRef =
        child.agentRef ??
        (work.target.type === "AGENT" && work.children.length === 1
          ? work.target.ref
          : undefined);
      if (agentRef) append(chatNodeKey("AGENT", agentRef), { work, child });
      if (work.target.type === "WORKFLOW")
        append(chatNodeKey("WORKFLOW", work.target.ref), { work, child });
    }
  }
  return result;
});
function openTarget(target: TargetRow): void {
  if (!props.expanded[target.key]) emit("expand", target.key, true);
  emit("open", target.key);
}
function agentImage(agentRef?: string): string | undefined {
  if (!agentRef) return;
  const agent =
    platform.agents[agentRef] ??
    catalogItems.value.find((item) => item.agent?.ref === agentRef)?.agent;
  return agent?.avatar?.contentPath ?? agent?.avatarUrl;
}
function workImage(work: WorkRow): string | undefined {
  const { target } = work;
  return target.type === "WORKFLOW"
    ? resourceIconPath(platform.workflows[target.ref]?.iconContentPath)
    : agentImage(target.ref);
}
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
      ? ""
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
    if (props.section === "runs") return;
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
        @retry="workCatalog?.reload()"
      />
      <div v-for="work in workRows" :key="work.key">
        <ChatNavRow
          :title="work.title"
          :path="logicalWorkPath(work, undefined, true)"
          :image="workImage(work)"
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
          <ChatNavRow :title="$t('chatNavigation.sessions')" group-icon="AGENT">
            <ChatPinButton
              :title="$t('chatNavigation.sessionBranch', { work: work.title })"
              :pinned="pinnedItem('WORK_SESSIONS', work.rootRunRef)"
              :disabled="pinDisabled"
              @toggle="
                emit('pin', childPinIdentity('WORK_SESSIONS', work.rootRunRef))
              "
            />
          </ChatNavRow>
          <ChatNavRow
            v-for="child in work.children"
            :key="child.key"
            :title="child.title"
            :path="logicalWorkPath(work, child.sessionRef, true)"
            :image="agentImage(child.agentRef)"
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
        @click="workCatalog?.loadMore()"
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
      <AssistantChatBranch
        v-if="assistant"
        scope="PROJECT"
        :project-ref="projectRef"
        :entry-title="assistant.name"
        :assistant-ref="assistant.agentRef"
        :profile-ref="assistant.ref"
        :image-url="agentImage(assistant.agentRef)"
      />
      <ProblemNotice
        v-if="catalogProblem"
        :problem="catalogProblem"
        @retry="load()"
      />
      <div v-for="target in targetRows" :key="target.key">
        <ChatNavRow
          :title="target.title"
          :path="target.path"
          :image="target.image"
          :state="target.state"
          :expanded="
            targetSessions.get(target.key)?.length
              ? Boolean(expanded[target.key])
              : undefined
          "
          @expand="emit('expand', target.key, !expanded[target.key])"
          @open="openTarget(target)"
        >
          <ChatPinButton
            :title="target.title"
            :pinned="pinnedItem(target.kind, target.ref)"
            :disabled="pinDisabled"
            @toggle="emit('pin', childPinIdentity(target.kind, target.ref))"
          />
        </ChatNavRow>
        <div
          v-if="
            expanded[target.key] &&
            (targetSessions.get(target.key)?.length ||
              nextPageToken ||
              worksLoading ||
              workProblem)
          "
          class="chat-project-section__children"
        >
          <ChatNavRow
            v-for="{ work, child } in targetSessions.get(target.key)"
            :key="child.key"
            :title="work.title"
            :extra="child.title !== work.title ? child.title : undefined"
            :path="logicalWorkPath(work, child.sessionRef, true)"
            :image="agentImage(child.agentRef)"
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
          <ProblemNotice
            v-if="workProblem"
            :problem="workProblem"
            @retry="workCatalog?.reload()"
          />
          <p v-else-if="worksLoading" role="status">
            {{ $t("common.loading") }}
          </p>
          <button
            v-else-if="nextPageToken"
            class="button button--ghost"
            type="button"
            :disabled="loadingMore"
            @click="workCatalog?.loadMore()"
          >
            {{ $t(loadingMore ? "common.loading" : "chatNavigation.loadMore") }}
          </button>
        </div>
      </div>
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
</style>
