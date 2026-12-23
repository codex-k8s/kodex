<script setup lang="ts">
import MeasuredListPage from "@/shared/ui/MeasuredListPage.vue";
import { measuredListPages } from "@/shared/ui/cursor-list";
import { computed } from "vue";
import { useRoute } from "vue-router";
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
import ChatArchiveButton from "./ChatArchiveButton.vue";
import ChatPinButton from "./ChatPinButton.vue";
import { pinKey } from "./pins";

type SessionRow = LogicalWorkSession & {
  key: string;
  unread: boolean;
  image?: string;
};
const props = defineProps<{
  work: LogicalWork & { key: string; image?: string; children: SessionRow[] };
  expanded: Readonly<Record<string, boolean>>;
  pinned: ReadonlySet<string>;
  pinDisabled: boolean;
  archived?: boolean;
}>();
const emit = defineEmits<{
  archive: [];
  open: [key: string];
  expand: [key: string, open: boolean];
  pin: [identity: ChatPinIdentity];
}>();
const label = useChatSessionLabel();
const route = useRoute();
const sessions = computed(() => props.work.children);
// В личной переписке одна сессия не требует ещё одного уровня.
// При переходе из таблицы сохраняем точный адрес открытого общего чата.
const single = computed(() =>
  props.work.target.type === "AGENT" && sessions.value.length === 1
    ? sessions.value[0]
    : undefined,
);
const direct = computed(() =>
  props.work.executionRootRefs.includes(String(route.params.runRef)) &&
  !route.query.sessionRef
    ? undefined
    : single.value,
);
const open = computed(() =>
  !single.value && sessions.value.length
    ? Boolean(props.expanded[props.work.key])
    : undefined,
);
const kind = computed(() =>
  props.work.target.type === "WORKFLOW" ? "workflow" : "agent",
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
  <div class="chat-tree-branch" :data-work="work.rootRunRef">
    <ChatNavRow
      :title="work.title"
      :subject="work.target.displayName"
      :image="work.image"
      :kind="kind"
      :entity-ref="work.target.ref"
      :path="logicalWorkPath(work, direct?.sessionRef, true)"
      :state="work.state"
      :unread="sessions.some((child) => child.unread)"
      :expanded="open"
      @expand="emit('expand', work.key, !open)"
      @open="emit('open', work.key)"
    >
      <ChatArchiveButton
        v-if="!work.earliestActiveRootRef"
        :title="work.title"
        :archived="archived"
        @toggle="emit('archive')"
      />
      <ChatPinButton
        v-if="open"
        branch
        :title="$t('chatNavigation.sessionBranch', { work: work.title })"
        :pinned="pinned.has(pinKey(group))"
        :disabled="pinDisabled"
        @toggle="emit('pin', group)"
      />
      <ChatPinButton
        :title="work.title"
        :pinned="pinned.has(pinKey(identity(single)))"
        :disabled="pinDisabled"
        @toggle="emit('pin', identity(single))"
      />
    </ChatNavRow>
    <div v-if="open" class="chat-navigation__group">
      <MeasuredListPage
        v-for="page in measuredListPages(sessions)"
        :key="page.offset"
        plain
        :enabled="
          page.enabled &&
          !page.items.some(
            (child) => child.sessionRef === route.query.sessionRef,
          )
        "
      >
        <ChatNavRow
          v-for="child in page.items"
          :key="child.key"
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
      </MeasuredListPage>
    </div>
  </div>
</template>
