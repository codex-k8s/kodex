<script setup lang="ts">
import { computed } from "vue";
import { logicalWorkPath } from "@/features/workboard/logical-works";
import {
  sessionNumber,
  useChatSessionLabel,
} from "@/shared/lib/chat-session-label";
import type {
  ChatPinIdentity,
  LogicalWork,
  LogicalWorkSession,
} from "@/shared/api/generated/openapi/types.gen";
import ChatNavRow from "./ChatNavRow.vue";
import ChatPinButton from "./ChatPinButton.vue";
import { pinKey } from "./pins";
import { chatNodeKey } from "./model";

type SessionRow = LogicalWorkSession & {
  key: string;
  unread: boolean;
  image?: string;
};
const props = defineProps<{
  work: LogicalWork & { key: string; image?: string; children: SessionRow[] };
  members?: SessionRow[];
  targetKey?: string;
  expanded: Readonly<Record<string, boolean>>;
  pinned: ReadonlySet<string>;
  pinDisabled: boolean;
}>();
const emit = defineEmits<{
  open: [key: string];
  expand: [key: string, open: boolean];
  pin: [identity: ChatPinIdentity];
}>();
const label = useChatSessionLabel();
const sessions = computed(() => props.members ?? props.work.children);
// В каталоге одной цели единственное участие сразу открывает адресный чат.
// В общем списке всегда доступен корень, даже если у него пока один участник.
const direct = computed(() =>
  props.targetKey && sessions.value.length === 1
    ? sessions.value[0]
    : undefined,
);
const branch = computed(() =>
  props.targetKey
    ? chatNodeKey("TARGET_WORK", props.work.rootRunRef, props.targetKey)
    : props.work.key,
);
const open = computed(() =>
  !direct.value && sessions.value.length
    ? Boolean(props.expanded[branch.value])
    : undefined,
);
const kind = computed(() =>
  props.work.target.type === "SYSTEM_ASSISTANT"
    ? "kodex"
    : props.work.target.type === "WORKFLOW"
      ? "workflow"
      : "agent",
);
function identity(session?: SessionRow): ChatPinIdentity {
  const { rootRunRef, projectRef } = props.work;
  return session
    ? {
        kind: "SESSION",
        ref: session.sessionRef,
        projectRef,
        workRef: rootRunRef,
      }
    : { kind: "WORK", ref: rootRunRef, projectRef };
}
const group = computed<ChatPinIdentity>(() => ({
  kind: "WORK_SESSIONS",
  ref: props.work.rootRunRef,
  projectRef: props.work.projectRef,
}));
</script>
<template>
  <div
    class="chat-tree-branch"
    :data-work="targetKey ? undefined : work.rootRunRef"
  >
    <ChatNavRow
      :title="work.title"
      :subject="work.target.displayName"
      :priority="targetKey ? 1 : 2"
      :image="work.image"
      :kind="kind"
      :entity-ref="work.target.ref"
      :path="logicalWorkPath(work, direct?.sessionRef, true)"
      :state="direct?.state ?? work.state"
      :unread="sessions.some((child) => child.unread)"
      :expanded="open"
      @expand="emit('expand', branch, !open)"
      @open="emit('open', direct?.key ?? work.key)"
    >
      <ChatPinButton
        v-if="!targetKey && open"
        branch
        :title="$t('chatNavigation.sessionBranch', { work: work.title })"
        :pinned="pinned.has(pinKey(group))"
        :disabled="pinDisabled"
        @toggle="emit('pin', group)"
      />
      <ChatPinButton
        :title="work.title"
        :pinned="pinned.has(pinKey(identity(direct)))"
        :disabled="pinDisabled"
        @toggle="emit('pin', identity(direct))"
      />
    </ChatNavRow>
    <div v-if="open" class="chat-navigation__group">
      <ChatNavRow
        v-for="child in sessions"
        :key="child.key"
        :priority="targetKey ? 1 : 2"
        :title="child.title"
        :session-number="sessionNumber(child, work.sessions)"
        :path="logicalWorkPath(work, child.sessionRef, true)"
        :image="child.image"
        kind="agent"
        :entity-ref="child.agentRef"
        :state="child.state"
        :unread="child.unread"
        @open="emit('open', child.key)"
      >
        <ChatPinButton
          :title="label(child, work.sessions)"
          :pinned="pinned.has(pinKey(identity(child)))"
          :disabled="pinDisabled"
          @toggle="emit('pin', identity(child))"
        />
      </ChatNavRow>
    </div>
  </div>
</template>
