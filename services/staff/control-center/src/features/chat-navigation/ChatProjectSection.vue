<script setup lang="ts">
import MeasuredListPage from "@/shared/ui/MeasuredListPage.vue";
import { measuredListPages } from "@/shared/ui/cursor-list";
import { useRoute } from "vue-router";
import { computed, onBeforeUnmount, shallowRef, watch } from "vue";
import { useChatArchive } from "./archive";
import ChatWorkBranch from "./ChatWorkBranch.vue";
import { isAssistantMessage } from "./read-through";
import { usePlatformStore } from "@/features/platform/store";
import { loadCatalog } from "@/features/catalogs/api";
import { useChatAssistantPage, type AssistantCheck } from "./project-assistant";
import { type useLogicalWorks } from "@/features/workboard/logical-works";
import {
  isEligibleAgent,
  isEligibleWorkflow,
} from "@/shared/api/execution-target-picker";
import type {
  ChatPinIdentity,
  LogicalWork,
} from "@/shared/api/generated/openapi/types.gen";
import ScrollLoader from "@/shared/ui/ScrollLoader.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import AssistantChatBranch from "./AssistantChatBranch.vue";
import ChatNavRow from "./ChatNavRow.vue";
import { resourceIconPath } from "./entity-icon-api";
import ChatPinButton from "./ChatPinButton.vue";
import { pinKey } from "./pins";
import { useChatTreePage } from "./catalog";
import {
  chatNodeKey,
  groupTargetWorks,
  compareLastUse,
  targetChatPath,
  type ChatSection,
} from "./model";

const props = defineProps<{
  owner: string;
  projectRef: string;
  section: ChatSection;
  assistantCheck: AssistantCheck;
  expanded: Readonly<Record<string, boolean>>;
  lastUsed: Readonly<Record<string, number>>;
  readThrough: Readonly<Record<string, number>>;
  pinned: ReadonlySet<string>;
  pinDisabled: boolean;
  selectedTarget?: string;
  workCatalog?: ReturnType<typeof useLogicalWorks>;
}>();
const emit = defineEmits<{
  expand: [key: string, value: boolean];
  open: [key: string];
  pin: [identity: ChatPinIdentity];
  loadWorks: [];
  empty: [value: boolean];
}>();

const platform = usePlatformStore();
const scope = () =>
  props.owner
    ? JSON.stringify([props.owner, props.projectRef, props.section])
    : "";
const catalog = useChatTreePage(
  scope,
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
const assistants = useChatAssistantPage(
  () => (props.section === "agents" ? scope() : ""),
  () => props.projectRef,
  () => props.assistantCheck,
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
// До конца нажатия откладываем показ профиля и фильтрацию каталога.
// Вкладка может восстановить раскрытую ветку с диалогами над ссылкой.
const heldSlot = shallowRef<AbortController>();
const assistant = computed(() =>
  heldSlot.value ? undefined : assistantItems.value[0],
);
function releaseSlot() {
  heldSlot.value?.abort();
  heldSlot.value = undefined;
}
function holdSlot(event: PointerEvent) {
  if (
    !event.isPrimary ||
    event.button !== 0 ||
    !assistants.loading.value ||
    assistant.value
  )
    return;
  releaseSlot();
  const controller = new AbortController();
  heldSlot.value = controller;
  const options = { signal: controller.signal, capture: true };
  const finish = (end: PointerEvent) => {
    if (end.pointerId !== event.pointerId) return;
    if (end.type === "pointercancel") return releaseSlot();
    // В WebKit после pointerup ещё предстоят mouseup и нативный click.
    requestAnimationFrame(() => {
      if (heldSlot.value === controller) releaseSlot();
    });
  };
  window.addEventListener("pointerup", finish, options);
  window.addEventListener("pointercancel", finish, options);
  window.addEventListener("blur", releaseSlot, { signal: controller.signal });
}
onBeforeUnmount(releaseSlot);

interface TargetRow {
  key: string;
  ref: string;
  title: string;
  path?: string;
  kind: "AGENT" | "WORKFLOW";
  image?: string;
  state?: string;
}
const catalogTargets = computed(() =>
  catalogItems.value.flatMap<TargetRow>((item) => {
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
  }),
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
const workRows = computed(() =>
  works.value
    .filter(
      (work) =>
        work.target.type ===
        (props.section === "agents" ? "AGENT" : "WORKFLOW"),
    )
    .map((work) => {
      const latest = latestMessages(work);
      return {
        ...work,
        key: chatNodeKey("WORK", work.rootRunRef),
        image: workImage(work),
        children: work.sessions
          .map((session) => {
            const key = chatNodeKey(
              "SESSION",
              session.sessionRef,
              work.rootRunRef,
            );
            const messageAt = latest.get(session.sessionRef) ?? 0;
            return {
              ...session,
              key,
              messageAt,
              unread: messageAt > (props.readThrough[key] ?? 0),
              image: agentImage(session.agentRef),
            };
          })
          .sort((left, right) => compareLastUse(props.lastUsed, left, right)),
      };
    })
    .sort((left, right) => compareLastUse(props.lastUsed, left, right)),
);
const {
  archived,
  update: archive,
  problem: archiveProblem,
} = useChatArchive(
  () => props.owner,
  () => JSON.stringify([props.projectRef, props.section]),
);
const isArchived = (work: LogicalWork) =>
  !work.earliestActiveRootRef && archived(work.rootRunRef, work.latestRunRef);
const mainRows = computed(() =>
  groupTargetWorks(workRows.value.filter((work) => !isArchived(work))),
);
const archiveRows = computed(() =>
  groupTargetWorks(workRows.value.filter(isArchived)),
);
const targetWorks = computed(() => groupTargetWorks(workRows.value));
const route = useRoute();
function toggleBranch(key: string, open: boolean) {
  emit("expand", key, open);
}
const targetRows = computed(() => {
  const targets = new Map(catalogTargets.value.map((row) => [row.key, row]));
  // Право на чтение старой работы не даёт права запускать её цель.
  // Если в доступном каталоге цели больше нет, оставляем только историю.
  if (!cursor.value && !catalogLoading.value && !catalogProblem.value) {
    for (const [key, rows] of targetWorks.value) {
      const work = rows[0];
      if (!work || targets.has(key)) continue;
      const { ref, type, displayName } = work.target;
      if (
        type === "SYSTEM_ASSISTANT" ||
        (type === "AGENT" && ref === assistant.value?.agentRef)
      )
        continue;
      targets.set(key, {
        key,
        ref,
        kind: type,
        title: displayName,
        image: work.image,
      });
    }
  }
  return [...targets.values()].sort((left, right) =>
    compareLastUse(props.lastUsed, left, right),
  );
});
const noTargets = computed(
  () =>
    !catalogLoading.value &&
    !worksLoading.value &&
    !workProblem.value &&
    !nextPageToken.value &&
    !assistants.loading.value &&
    !heldSlot.value &&
    !assistantProblem.value &&
    !catalogProblem.value &&
    !cursor.value &&
    !targetRows.value.length &&
    !assistant.value,
);
watch(noTargets, (value) => emit("empty", value), { immediate: true });
watch(
  [
    catalogItems,
    () => props.selectedTarget,
    catalogLoading,
    cursor,
    catalogProblem,
  ],
  ([rows, selected, loading, token, error]) => {
    if (!selected || !token || loading || error) return;
    if (!rows.some((item) => item.ref === selected)) void load(true);
  },
);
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
function workImage(work: LogicalWork): string | undefined {
  const { target } = work;
  return target.type === "WORKFLOW"
    ? resourceIconPath(
        (
          platform.workflows[target.ref] ??
          catalogItems.value.find((item) => item.workflow?.ref === target.ref)
            ?.workflow
        )?.iconContentPath,
      )
    : agentImage(target.ref);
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
    props.section === "agents"
      ? Object.values(platform.agents)
          .filter((item) => item.projectRef === props.projectRef)
          .map((item) => `${item.ref}:${String(item.version)}`)
          .join("|")
      : Object.values(platform.workflows)
          .filter((item) => item.projectRef === props.projectRef)
          .map((item) => `${item.ref}:${String(item.version)}`)
          .join("|"),
  () => {
    clearTimeout(timer);
    timer = setTimeout(() => {
      void catalog.load();
    }, 400);
  },
);
onBeforeUnmount(() => clearTimeout(timer));
</script>

<template>
  <div class="chat-project-section" @pointerdown.capture="holdSlot">
    <p v-if="archiveProblem" role="alert">
      {{ $t("chatNavigation.archiveError") }}
    </p>
    <ProblemNotice
      v-if="assistantProblem && !heldSlot"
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
    <!-- Профиль и каталог загружаются независимо. Резервируем высоту
         обычной строки, чтобы ответ не сдвигал ссылку под указателем. -->
    <ChatNavRow
      v-else-if="assistants.loading.value || heldSlot"
      :title="$t('common.loading')"
      :class="{ 'chat-assistant-spacer': !assistants.loading.value }"
      role="status"
    />
    <ProblemNotice
      v-if="catalogProblem"
      :problem="catalogProblem"
      @retry="load(Boolean(cursor))"
    />
    <MeasuredListPage
      v-for="group in measuredListPages(targetRows)"
      :key="group.offset"
      plain
      :enabled="
        group.enabled &&
        !group.items.some(
          (row) => expanded[row.key] || row.ref === selectedTarget,
        )
      "
    >
      <div
        v-for="target in group.items"
        :key="target.key"
        class="chat-tree-branch"
      >
        <ChatNavRow
          :title="target.title"
          :path="target.path"
          :image="target.image"
          :kind="target.kind === 'AGENT' ? 'agent' : 'workflow'"
          :entity-ref="target.ref"
          :state="target.state"
          :expanded="
            targetWorks.get(target.key)?.length
              ? Boolean(expanded[target.key])
              : undefined
          "
          @expand="emit('expand', target.key, !expanded[target.key])"
          @open="openTarget(target)"
        >
          <ChatPinButton
            v-if="target.path"
            :title="target.title"
            :pinned="pinnedItem(target.kind, target.ref)"
            :disabled="pinDisabled"
            @toggle="emit('pin', childPinIdentity(target.kind, target.ref))"
          />
        </ChatNavRow>
        <div
          v-if="expanded[target.key] && targetWorks.get(target.key)?.length"
          class="chat-navigation__group"
        >
          <MeasuredListPage
            v-for="page in measuredListPages(mainRows.get(target.key) ?? [])"
            :key="page.offset"
            plain
            :enabled="
              page.enabled &&
              !page.items.some(
                (row) =>
                  expanded[row.key] ||
                  row.executionRootRefs.includes(String(route.params.runRef)),
              )
            "
          >
            <ChatWorkBranch
              v-for="work in page.items"
              :key="work.key"
              :work="work"
              @archive="archive(work.rootRunRef, work.latestRunRef, false)"
              :expanded="expanded"
              :pinned="pinned"
              :pin-disabled="pinDisabled"
              @open="emit('open', $event)"
              @expand="toggleBranch"
              @pin="emit('pin', $event)"
            />
          </MeasuredListPage>
          <details
            v-if="archiveRows.has(target.key)"
            class="chat-local-archive"
          >
            <summary>
              {{ $t("chatNavigation.archived") }} ·
              {{ archiveRows.get(target.key)?.length }}
            </summary>
            <ChatWorkBranch
              v-for="work in archiveRows.get(target.key)"
              :key="work.key"
              :work="work"
              archived
              :expanded="expanded"
              :pinned="pinned"
              :pin-disabled="pinDisabled"
              @archive="archive(work.rootRunRef, work.latestRunRef, true)"
              @open="emit('open', $event)"
              @expand="toggleBranch"
              @pin="emit('pin', $event)"
            />
          </details>
        </div>
      </div>
    </MeasuredListPage>
    <ProblemNotice
      v-if="workProblem"
      :problem="workProblem"
      @retry="nextPageToken ? workCatalog?.loadMore() : workCatalog?.reload()"
    />
    <ScrollLoader
      v-else-if="nextPageToken"
      :cursor="nextPageToken"
      :busy="loadingMore || worksLoading"
      :context-key="scope()"
      @load="workCatalog?.loadMore()"
    />
    <p
      v-if="(catalogLoading || worksLoading) && !targetRows.length"
      role="status"
    >
      {{ $t("common.loading") }}
    </p>
    <p v-else-if="noTargets">
      {{ $t("common.empty") }}
    </p>
    <ScrollLoader
      v-if="!catalogProblem && cursor"
      :cursor="cursor"
      :busy="catalogLoading"
      :context-key="scope()"
      @load="load(true)"
    />
  </div>
</template>

<style scoped>
.chat-project-section {
  min-width: 0;
}
.chat-assistant-spacer {
  visibility: hidden;
}
.chat-project-section p {
  margin: 4px 6px;
  color: var(--muted);
  font-size: 0.8rem;
}
</style>
