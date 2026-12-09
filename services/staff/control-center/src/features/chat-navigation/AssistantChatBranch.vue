<script setup lang="ts">
import { computed, watch } from "vue";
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
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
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

type Dialogue = Pick<AssistantConversation, "ref" | "title" | "projectRef">;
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
      items: page.items.map(({ ref, title, projectRef }) => ({
        ref,
        title,
        projectRef,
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
  if (expanded.value) void load();
});
</script>

<template>
  <ChatNavRow
    :title="entryTitle"
    :path="entryPath"
    :image="imageUrl"
    :expanded="expanded"
    @expand="expanded = !expanded"
  >
    <slot name="actions" />
  </ChatNavRow>
  <div v-if="expanded" class="assistant-chat-branch">
    <select
      v-model="state"
      class="assistant-chat-branch__filter"
      :aria-label="$t('assistant.historyState')"
    >
      <option value="ACTIVE">{{ $t("states.ACTIVE") }}</option>
      <option value="CLOSED">{{ $t("states.CLOSED") }}</option>
      <option value="ARCHIVED">{{ $t("assistant.trashState") }}</option>
    </select>
    <ChatNavRow
      v-for="item in items"
      :key="item.ref"
      :title="item.title || $t('assistant.newConversation')"
      :path="assistantChatPath(scope, projectRef, item.ref)"
      :extra="
        !projectRef && item.projectRef
          ? platform.projects[item.projectRef]?.name
          : undefined
      "
    />
    <ProblemNotice v-if="problem" :problem="problem" @retry="load()" />
    <p v-else-if="loading" role="status">{{ $t("common.loading") }}</p>
    <button v-else-if="cursor" class="button" type="button" @click="load(true)">
      {{ $t("common.loadMore") }}
    </button>
    <p v-else-if="!items.length">{{ $t("common.empty") }}</p>
  </div>
</template>

<style scoped>
.assistant-chat-branch {
  display: grid;
  min-width: 0;
  margin-inline-start: 23px;
  padding-inline-start: 4px;
  border-inline-start: 1px solid var(--border);
}
.assistant-chat-branch__filter {
  margin: 4px;
  min-width: 0;
  width: auto;
}
.assistant-chat-branch p {
  margin: 5px 8px;
  color: var(--muted);
  font-size: 0.8rem;
}
</style>
