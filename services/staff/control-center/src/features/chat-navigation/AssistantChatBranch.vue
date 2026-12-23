<script setup lang="ts">
import MeasuredListPage from "@/shared/ui/MeasuredListPage.vue";
import { measuredListPages } from "@/shared/ui/cursor-list";
import { computed, watch } from "vue";
import { useI18n } from "vue-i18n";
import { ListFilter } from "@lucide/vue";
import { useRoute } from "vue-router";
import {
  assistantChatPath,
  assistantChatSelection,
  readConversations,
  useAssistantStore,
} from "@/features/assistant";
import { usePlatformStore } from "@/features/platform/store";
import type {
  AssistantConversation,
  AssistantScope,
} from "@/shared/api/generated/openapi/types.gen";
import { AppProblem } from "@/shared/api/problem";
import { tabOwnerKey, useTabValue } from "@/shared/lib/tab-state";
import ScrollLoader from "@/shared/ui/ScrollLoader.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import { useChatArchive } from "./archive";
import ChatArchiveButton from "./ChatArchiveButton.vue";
import ChatNavRow from "./ChatNavRow.vue";
import { useChatTreePage } from "./catalog";

const props = defineProps<{
  scope: AssistantScope;
  projectRef?: string;
  entryTitle: string;
  assistantRef?: string;
  profileRef?: string;
  imageUrl?: string | null;
}>();
const route = useRoute();
const { locale } = useI18n();
const timeFormat = computed(
  () =>
    new Intl.DateTimeFormat(locale.value, {
      hour: "2-digit",
      minute: "2-digit",
    }),
);
const dateFormat = computed(
  () =>
    new Intl.DateTimeFormat(locale.value, { month: "short", day: "numeric" }),
);
function dialogTime(iso: string) {
  const when = new Date(iso);
  if (!Number.isFinite(when.getTime())) return;
  return [dateFormat.value.format(when), timeFormat.value.format(when)].join(
    " · ",
  );
}
function dialogDetails(item: Dialogue) {
  const project =
    !props.projectRef && item.projectRef
      ? platform.projects[item.projectRef]?.name
      : undefined;
  return [project, dialogTime(item.updatedAt)].filter(Boolean).join(" · ");
}
const assistant = useAssistantStore();
const platform = usePlatformStore();
const owner = () =>
  tabOwnerKey(
    platform.bootstrap?.organizationRef,
    platform.bootstrap?.currentUser.ref,
  );
const context = () =>
  JSON.stringify([props.scope, props.projectRef, props.profileRef]);
const expanded = useTabValue(
  owner,
  context,
  "assistant-dialogs-expanded",
  false,
  (value) => value === true,
);
const state = useTabValue<AssistantConversation["state"]>(
  owner,
  context,
  "assistant-dialogs-state",
  "ACTIVE",
  (value) => (value === "ARCHIVED" || value === "CLOSED" ? value : "ACTIVE"),
);
const entryPath = computed(() =>
  assistantChatPath(props.scope, props.projectRef),
);
const selectedRef = computed(() =>
  route.path === entryPath.value
    ? assistantChatSelection(route.query.conversationRef)
    : null,
);
watch(
  selectedRef,
  (ref) => {
    if (ref) expanded.value = true;
  },
  { immediate: true },
);

type Dialogue = Pick<
  AssistantConversation,
  "ref" | "title" | "projectRef" | "updatedAt"
>;
const { items, loading, cursor, problem, load } = useChatTreePage<Dialogue>(
  () =>
    owner() &&
    expanded.value &&
    props.assistantRef &&
    (props.scope !== "PROJECT" || (props.projectRef && props.profileRef))
      ? JSON.stringify([owner(), context(), props.assistantRef, state.value])
      : "",
  async (pageToken, signal) => {
    const page = await readConversations(
      props.projectRef,
      pageToken,
      signal,
      {
        state: state.value,
        assistantScope: props.scope,
        assistantRef: props.assistantRef,
      },
      30,
    );
    if (
      page.items.some(
        (item) =>
          item.assistantScope !== props.scope ||
          item.assistantRef !== props.assistantRef ||
          item.assistantProfileRef !== props.profileRef ||
          item.state !== state.value ||
          (props.projectRef && item.projectRef !== props.projectRef),
      )
    )
      throw new AppProblem({
        status: 502,
        code: "INVALID_ASSISTANT_SCOPE",
        retryable: true,
        kind: "unavailable",
      });
    return {
      items: page.items.map(({ ref, title, projectRef, updatedAt }) => ({
        ref,
        title,
        projectRef,
        updatedAt,
      })),
      nextPageToken: page.nextPageToken,
    };
  },
  (item) => item.ref,
);

// Загрузка новой страницы строится по актуальному owner-профилю, когда из
// открытого диалога приходит сохранённое имя или меняется доступность.
const visibleConversation = computed(() => {
  const item = assistant.selectedConversation;
  if (
    !item ||
    item.assistantRef !== props.assistantRef ||
    item.assistantProfileRef !== props.profileRef
  )
    return undefined;
  return JSON.stringify([item.ref, item.title, item.state]);
});
watch(visibleConversation, () => {
  const item = assistant.selectedConversation;
  if (
    item &&
    visibleConversation.value &&
    item.ref === selectedRef.value &&
    item.state !== state.value
  )
    state.value = item.state;
  else if (expanded.value && !loading.value) void load();
});
watch(
  [selectedRef, items, loading, cursor, problem],
  ([ref, dialogs, busy, cursor, error]) => {
    if (
      ref &&
      cursor &&
      !busy &&
      !error &&
      !dialogs.some((item) => item.ref === ref) &&
      assistant.selectedConversation?.state === state.value
    )
      void load(true);
  },
);
const {
  archived,
  update: archive,
  problem: archiveProblem,
} = useChatArchive(owner, context);
const localArchive = (item: Dialogue) =>
  state.value !== "ARCHIVED" && archived(item.ref, item.updatedAt);
const archivedItems = computed(() => items.value.filter(localArchive));
const visibleItems = computed(() =>
  items.value.filter((item) => !localArchive(item)),
);
</script>

<template>
  <ChatNavRow
    :title="entryTitle"
    :path="entryPath"
    :image="imageUrl"
    :entity-ref="assistantRef"
    :kind="scope === 'SYSTEM' ? 'kodex' : 'agent'"
    :expanded="assistantRef ? expanded : undefined"
    @open="expanded = true"
    @expand="expanded = !expanded"
  >
    <slot name="actions" />
  </ChatNavRow>
  <div
    v-if="expanded && assistantRef"
    class="assistant-chat-branch chat-navigation__group"
  >
    <label class="assistant-chat-branch__tools">
      <ListFilter :size="14" aria-hidden="true" />
      <span>{{ $t("chatNavigation.dialogues") }}</span>
      <select
        v-model="state"
        class="assistant-chat-branch__filter"
        :aria-label="$t('assistant.historyState')"
      >
        <option value="ACTIVE">{{ $t("chatNavigation.activeDialogs") }}</option>
        <option value="CLOSED">{{ $t("chatNavigation.closedDialogs") }}</option>
        <option value="ARCHIVED">{{ $t("assistant.trashState") }}</option>
      </select></label
    >
    <MeasuredListPage
      v-for="page in measuredListPages(visibleItems)"
      :key="page.offset"
      plain
      :enabled="
        page.enabled && !page.items.some((item) => item.ref === selectedRef)
      "
    >
      <ChatNavRow
        v-for="item in page.items"
        :key="item.ref"
        :image="imageUrl"
        :entity-ref="assistantRef"
        :kind="scope === 'SYSTEM' ? 'kodex' : 'agent'"
        :title="item.title || $t('assistant.newConversation')"
        :path="assistantChatPath(scope, projectRef, item.ref)"
        :extra="dialogDetails(item)"
        :aria-name="item.title || $t('assistant.newConversation')"
      >
        <ChatArchiveButton
          v-if="state !== 'ARCHIVED'"
          :title="item.title || $t('assistant.newConversation')"
          @toggle="archive(item.ref, item.updatedAt, false)"
        />
      </ChatNavRow>
    </MeasuredListPage>
    <p v-if="archiveProblem" role="alert">
      {{ $t("chatNavigation.archiveError") }}
    </p>
    <details v-if="archivedItems.length" class="chat-local-archive">
      <summary>
        {{ $t("chatNavigation.archived") }} · {{ archivedItems.length }}
      </summary>
      <ChatNavRow
        v-for="item in archivedItems"
        :key="item.ref"
        :image="imageUrl"
        :entity-ref="assistantRef"
        :kind="scope === 'SYSTEM' ? 'kodex' : 'agent'"
        :title="item.title || $t('assistant.newConversation')"
        :path="assistantChatPath(scope, projectRef, item.ref)"
        :extra="dialogDetails(item)"
      >
        <ChatArchiveButton
          archived
          :title="item.title || $t('assistant.newConversation')"
          @toggle="archive(item.ref, item.updatedAt, true)"
        />
      </ChatNavRow>
    </details>
    <ProblemNotice
      v-if="problem"
      :problem="problem"
      @retry="load(Boolean(cursor))"
    />
    <ScrollLoader
      v-else-if="loading || cursor"
      :cursor="cursor"
      :busy="loading"
      :context-key="JSON.stringify([owner(), context(), assistantRef, state])"
      @load="load(true)"
    />
    <p v-else-if="!items.length">{{ $t("common.empty") }}</p>
  </div>
</template>

<style scoped>
.assistant-chat-branch {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  min-width: 0;
}
.assistant-chat-branch__tools {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  margin-inline-start: 12px;
  font-size: 0.78rem;
  color: var(--muted);
}
.assistant-chat-branch__filter {
  margin-inline-start: auto;
  width: auto;
  min-width: 0;
  max-width: 60%;
  padding: 3px;
  font: inherit;
  background: transparent;
  color: var(--accent-strong);
  border-color: transparent;
  cursor: pointer;
}
.assistant-chat-branch__filter:hover,
.assistant-chat-branch__filter:focus-visible {
  border-color: var(--border);
}
.assistant-chat-branch p {
  margin: 5px 8px;
  color: var(--muted);
  font-size: 0.8rem;
}
</style>
