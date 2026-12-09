<script setup lang="ts">
import { GripVertical } from "@lucide/vue";
import {
  computed,
  effectScope,
  nextTick,
  onBeforeUnmount,
  ref,
  shallowReactive,
  useId,
  watch,
} from "vue";
import { useI18n } from "vue-i18n";
import { loadProject, searchProjects } from "@/features/projects/api";
import { usePlatformStore } from "@/features/platform/store";
import {
  logicalWorkPath,
  useLogicalWorks,
} from "@/features/workboard/logical-works";
import { asProblem } from "@/shared/api/problem";
import type {
  ChatPin,
  ChatPinIdentity,
  Project,
} from "@/shared/api/generated/openapi/types.gen";
import {
  tabBooleanRecord,
  tabNumberRecord,
  useTabValue,
} from "@/shared/lib/tab-state";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import ChatAvatar from "@/shared/ui/ChatAvatar.vue";
import AssistantChatBranch from "./AssistantChatBranch.vue";
import ChatNavRow from "./ChatNavRow.vue";
import { resourceIconPath } from "./entity-icon-api";
import ChatProjectSection from "./ChatProjectSection.vue";
import ChatPinButton from "./ChatPinButton.vue";
import { useChatTreePage } from "./catalog";
import {
  chatNodeKey,
  chatSections,
  compareLastUse,
  targetChatPath,
  type ChatSection,
} from "./model";
import { pinKey, useChatPins } from "./pins";

const props = defineProps<{ owner: string; projectRef?: string }>();
const emit = defineEmits<{ selectProject: [ref: string] }>();
const { t } = useI18n();
const platform = usePlatformStore();
const owner = () => props.owner;
const expanded = useTabValue(
  owner,
  () => "",
  "navigation.expanded",
  {},
  tabBooleanRecord,
);
const lastUsed = useTabValue(
  owner,
  () => "",
  "navigation.lastUsed",
  {},
  tabNumberRecord,
);
const readThrough = useTabValue(
  owner,
  () => "",
  "navigation.readThrough",
  {},
  tabNumberRecord,
);
const {
  page,
  loading: pinsLoading,
  saving,
  problem: pinsProblem,
  toggle,
  move,
  reorder,
  reload: reloadPins,
} = useChatPins(owner);
const pinned = computed(
  () => new Set<string>(page.value?.items.map(pinKey) ?? []),
);
const pinDisabled = computed(() => saving.value || !page.value);
const pinKeyboardHint = useId();
const draggingPin = ref<string>();
const pinDrop = ref<{ key: string; after: boolean }>();
function clearPinDrag(): void {
  draggingPin.value = undefined;
  pinDrop.value = undefined;
}
function startPinDrag(event: DragEvent, pin: ChatPin): void {
  if (pinDisabled.value || !event.dataTransfer) {
    event.preventDefault();
    return;
  }
  draggingPin.value = pinKey(pin);
  event.dataTransfer.effectAllowed = "move";
  event.dataTransfer.setData("text/plain", draggingPin.value);
}
function markPinDrop(event: DragEvent, pin: ChatPin): void {
  const key = pinKey(pin);
  if (!draggingPin.value || pinDisabled.value) return;
  if (key === draggingPin.value) {
    pinDrop.value = undefined;
    return;
  }
  if (!(event.currentTarget instanceof HTMLElement)) return;
  const row = event.currentTarget.getBoundingClientRect();
  event.preventDefault();
  if (event.dataTransfer) event.dataTransfer.dropEffect = "move";
  const after = event.clientY > row.top + row.height / 2;
  if (pinDrop.value?.key !== key || pinDrop.value.after !== after)
    pinDrop.value = { key, after };
}
function completePinDrop(event: DragEvent, pin: ChatPin): void {
  const source = draggingPin.value;
  const destination = pinDrop.value;
  clearPinDrag();
  if (!source || pinDisabled.value || destination?.key !== pinKey(pin)) return;
  event.preventDefault();
  void reorder(source, destination.key, destination.after);
}
async function keyboardPinMove(
  event: KeyboardEvent,
  pin: ChatPin,
): Promise<void> {
  const grip = event.currentTarget;
  if (
    pinDisabled.value ||
    !(grip instanceof HTMLButtonElement) ||
    (event.key !== "ArrowUp" && event.key !== "ArrowDown")
  )
    return;
  event.preventDefault();
  const hadFocus = document.activeElement === grip;
  await move(pin, event.key === "ArrowUp" ? -1 : 1);
  await nextTick();
  if (hadFocus && grip.isConnected && document.activeElement === document.body)
    grip.focus({ preventScroll: true });
}

const projectWorkCatalogs = shallowReactive(
  new Map<
    string,
    {
      catalog: ReturnType<typeof useLogicalWorks>;
      stop: () => void;
    }
  >(),
);
function ensureProjectWorks(projectRef: string): void {
  if (!owner() || projectWorkCatalogs.has(projectRef)) return;
  const scope = effectScope(true);
  const catalog = scope.run(() => {
    const current = useLogicalWorks(
      owner,
      () => ({ projectRef }),
      () => 20,
    );
    watch(
      () => [
        platform.realtimeSnapshot("RUN", projectRef),
        ...platform
          .realtimeRuns(projectRef)
          .map((run) => `${run.ref}:${run.state}`),
      ],
      () => current.invalidate(),
    );
    return current;
  });
  if (catalog)
    projectWorkCatalogs.set(projectRef, { catalog, stop: () => scope.stop() });
}
function clearProjectWorks(): void {
  for (const work of projectWorkCatalogs.values()) work.stop();
  projectWorkCatalogs.clear();
}
watch(
  owner,
  () => {
    clearPinDrag();
    clearProjectWorks();
  },
  { flush: "sync" },
);
onBeforeUnmount(clearProjectWorks);
const unavailableProject = ref(false);
const { items, cursor, loading, problem, load } = useChatTreePage(
  () => (owner() ? JSON.stringify([owner(), props.projectRef]) : ""),
  async (cursor, signal) => {
    const reference = props.projectRef;
    if (!reference) return searchProjects("", cursor, signal, 30);
    const currentOwner = owner();
    const active = () =>
      !signal.aborted &&
      props.projectRef === reference &&
      owner() === currentOwner;
    try {
      const project = await loadProject(reference, signal);
      if (!active()) return { items: [] };
      if (project.lifecycle !== "ACTIVE") {
        unavailableProject.value = true;
        emit("selectProject", "");
        return { items: [] };
      }
      unavailableProject.value = false;
      platform.projects[project.ref] = project;
      return { items: [project] };
    } catch (error) {
      if (
        active() &&
        ["not-found", "forbidden"].includes(asProblem(error).kind)
      ) {
        unavailableProject.value = true;
        emit("selectProject", "");
      }
      throw error;
    }
  },
  (project) => project.ref,
);
const projects = computed(() =>
  items.value
    .filter((project) => project.lifecycle === "ACTIVE")
    .map((project) => ({
      ...project,
      key: projectKey(project.ref),
      title: project.name,
    }))
    .sort((left, right) => compareLastUse(lastUsed.value, left, right)),
);
const selectedProjectIcon = computed(() =>
  props.projectRef
    ? resourceIconPath(projects.value[0]?.iconContentPath)
    : undefined,
);
let timer: ReturnType<typeof setTimeout> | undefined;
watch(
  () =>
    Object.values(platform.projects)
      .map(
        (project) =>
          `${project.ref}:${project.lifecycle}:${String(project.version)}`,
      )
      .sort()
      .join("|"),
  () => {
    clearTimeout(timer);
    timer = setTimeout(() => {
      void load();
      void reloadPins();
    }, 500);
  },
);
onBeforeUnmount(() => clearTimeout(timer));

const branchKinds = {
  agents: "PROJECT_AGENTS",
  workflows: "PROJECT_WORKFLOWS",
  runs: "PROJECT_WORKS",
} as const;
function sectionKey(
  section: ChatSection,
  projectRef = props.projectRef,
): string {
  return chatNodeKey("SECTION", section, projectRef);
}
function projectKey(projectRef: string): string {
  return chatNodeKey("PROJECT", projectRef);
}
function branchIdentity(
  projectRef: string,
  section: ChatSection,
): ChatPinIdentity {
  return { kind: branchKinds[section], ref: projectRef };
}
function projectIdentity(project: Project): ChatPinIdentity {
  return { kind: "PROJECT", ref: project.ref };
}
function setExpanded(key: string, value: boolean): void {
  expanded.value = { ...expanded.value, [key]: value };
}
function useNode(key: string, projectRef?: string): void {
  const used = Date.now();
  lastUsed.value = {
    ...lastUsed.value,
    [key]: used,
    ...(projectRef ? { [projectKey(projectRef)]: used } : {}),
  };
}
function markRead(key: string, timestamp: number): void {
  if ((readThrough.value[key] ?? 0) >= timestamp) return;
  readThrough.value = { ...readThrough.value, [key]: timestamp };
}
function pinnedPath(pin: ChatPin): string | undefined {
  if ((pin.kind === "AGENT" || pin.kind === "WORKFLOW") && pin.projectRef)
    return targetChatPath(pin.projectRef, pin.kind, pin.ref);
  if (pin.kind === "WORK")
    return logicalWorkPath(
      { rootRunRef: pin.ref, projectRef: pin.projectRef },
      undefined,
      true,
    );
  if (pin.kind === "SESSION" && pin.workRef)
    return logicalWorkPath(
      { rootRunRef: pin.workRef, projectRef: pin.projectRef },
      pin.ref,
      true,
    );
  return undefined;
}
function pinTitle(pin: ChatPin): string {
  if (pin.kind === "WORK_SESSIONS")
    return t("chatNavigation.sessionBranch", { work: pin.title });
  const section = chatSections.find(
    (category) => branchKinds[category] === pin.kind,
  );
  return section
    ? t("chatNavigation.projectBranch", {
        project: pin.title,
        section: t(`chatNavigation.${section}`),
      })
    : pin.title;
}
const sectionIcons = {
  agents: "AGENT",
  workflows: "WORKFLOW",
  runs: "RUN",
} as const;
function pinGroupIcon(pin: ChatPin) {
  if (pin.kind === "WORK_SESSIONS") return "AGENT";
  const section = chatSections.find(
    (category) => branchKinds[category] === pin.kind,
  );
  return section ? sectionIcons[section] : undefined;
}
function agentImage(agentRef?: string): string | undefined {
  const agent = agentRef ? platform.agents[agentRef] : undefined;
  return agent?.avatar?.contentPath ?? agent?.avatarUrl;
}
function pinImage(pin: ChatPin): string | undefined {
  if (pin.kind === "PROJECT") {
    const project =
      platform.projects[pin.ref] ??
      projects.value.find((candidate) => candidate.ref === pin.ref);
    return resourceIconPath(project?.iconContentPath);
  }
  if (pin.kind === "AGENT") return agentImage(pin.ref);
  if (pin.kind === "WORKFLOW")
    return resourceIconPath(platform.workflows[pin.ref]?.iconContentPath);
  if (!pin.projectRef || (pin.kind !== "WORK" && pin.kind !== "SESSION"))
    return;
  const workRef = pin.kind === "WORK" ? pin.ref : pin.workRef;
  const work = projectWorkCatalogs
    .get(pin.projectRef)
    ?.catalog.items.value.find((candidate) => candidate.rootRunRef === workRef);
  if (pin.kind === "SESSION")
    return agentImage(
      work?.sessions.find((session) => session.sessionRef === pin.ref)
        ?.agentRef,
    );
  const target = work?.target ?? platform.runs[pin.ref]?.target;
  return target?.type === "WORKFLOW"
    ? resourceIconPath(platform.workflows[target.ref]?.iconContentPath)
    : agentImage(target?.ref);
}
function openPin(pin: ChatPin): void {
  const section = chatSections.find(
    (category) => branchKinds[category] === pin.kind,
  );
  if (section) {
    setExpanded(sectionKey(section, pin.ref), true);
    emit("selectProject", pin.ref);
  } else if (pin.kind === "PROJECT") emit("selectProject", pin.ref);
  else if (pin.kind === "WORK_SESSIONS") {
    setExpanded(sectionKey("runs", pin.projectRef), true);
    if (pin.projectRef) {
      setExpanded(pinKey(branchIdentity(pin.projectRef, "runs")), true);
      emit("selectProject", pin.projectRef);
    }
    setExpanded(chatNodeKey("WORK", pin.ref), true);
  } else if (
    pin.projectRef &&
    (pin.kind === "AGENT" || pin.kind === "WORKFLOW")
  ) {
    const section = pin.kind === "AGENT" ? "agents" : "workflows";
    if (!props.projectRef || props.projectRef === pin.projectRef) {
      setExpanded(sectionKey(section), true);
      setExpanded(pinKey(branchIdentity(pin.projectRef, section)), true);
      setExpanded(pinKey(pin), true);
      ensureProjectWorks(pin.projectRef);
    }
  }
  useNode(pinKey(pin), pin.projectRef);
}
</script>

<template>
  <nav class="chat-navigation" :aria-label="$t('chatNavigation.chats')">
    <AssistantChatBranch
      scope="SYSTEM"
      :entry-title="$t('chatNavigation.kodex')"
      :assistant-ref="platform.assistant?.ref"
      :image-url="agentImage(platform.assistant?.ref)"
    />
    <ChatNavRow
      :title="$t('chatNavigation.pinned')"
      group-icon="PINNED"
      :expanded="page?.items.length ? (expanded.pinned ?? true) : undefined"
      @expand="setExpanded('pinned', !(expanded.pinned ?? true))"
    />
    <div
      v-if="!page?.items.length || (expanded.pinned ?? true)"
      class="chat-navigation__group"
    >
      <ProblemNotice
        v-if="pinsProblem"
        :problem="pinsProblem"
        @retry="reloadPins"
      />
      <p v-else-if="pinsLoading && !page" role="status">
        {{ $t("common.loading") }}
      </p>
      <p v-else-if="page?.items.length === 0">{{ $t("common.empty") }}</p>
      <p
        v-if="(page?.items.length ?? 0) > 1"
        :id="pinKeyboardHint"
        class="sr-only"
      >
        {{ $t("chatNavigation.pinKeyboard") }}
      </p>
      <div
        v-for="pin in page?.items ?? []"
        :key="pinKey(pin)"
        class="chat-navigation__pin-item"
        :class="{
          'chat-navigation__pin-item--drop-before':
            pinDrop?.key === pinKey(pin) && !pinDrop.after,
          'chat-navigation__pin-item--drop-after':
            pinDrop?.key === pinKey(pin) && pinDrop.after,
        }"
        @dragover="markPinDrop($event, pin)"
        @drop="completePinDrop($event, pin)"
      >
        <ChatNavRow
          :title="pinTitle(pin)"
          :extra="pin.projectName !== pin.title ? pin.projectName : undefined"
          :path="pinnedPath(pin)"
          :group-icon="pinGroupIcon(pin)"
          :image="pinImage(pin)"
          actionable
          @open="openPin(pin)"
        >
          <button
            v-if="(page?.items.length ?? 0) > 1"
            class="icon-button chat-navigation__drag"
            type="button"
            :title="$t('chatNavigation.reorderPin', { name: pinTitle(pin) })"
            :aria-label="
              $t('chatNavigation.reorderPin', { name: pinTitle(pin) })
            "
            :aria-describedby="pinKeyboardHint"
            :aria-disabled="pinDisabled"
            :draggable="!pinDisabled"
            @dragstart="startPinDrag($event, pin)"
            @dragend="clearPinDrag"
            @keydown="keyboardPinMove($event, pin)"
          >
            <GripVertical :size="16" aria-hidden="true" />
          </button>
          <ChatPinButton
            :title="pinTitle(pin)"
            :pinned="true"
            :disabled="pinDisabled"
            @toggle="toggle(pin)"
          />
        </ChatNavRow>
      </div>
    </div>
    <div
      v-if="projectRef && projects[0]"
      class="chat-navigation__project chat-pin-reveal"
    >
      <ChatAvatar :name="projects[0].name" :image-url="selectedProjectIcon" />
      <span class="chat-navigation__project-name" :title="projects[0].name">{{
        projects[0].name
      }}</span>
      <ChatPinButton
        :title="projects[0].name"
        :pinned="pinned.has(pinKey(projectIdentity(projects[0])))"
        :disabled="pinDisabled"
        @toggle="toggle(projectIdentity(projects[0]))"
      />
    </div>
    <p v-if="unavailableProject && !projectRef" role="status">
      {{ $t("chatNavigation.projectUnavailable") }}
    </p>
    <ProblemNotice v-if="problem" :problem="problem" @retry="load()" />
    <p v-else-if="loading && !projects.length" role="status">
      {{ $t("common.loading") }}
    </p>
    <template v-for="section in chatSections" :key="section">
      <ChatNavRow
        :title="$t(`chatNavigation.${section}`)"
        :group-icon="sectionIcons[section]"
        :expanded="expanded[sectionKey(section)] ?? true"
        @expand="
          setExpanded(
            sectionKey(section),
            !(expanded[sectionKey(section)] ?? true),
          )
        "
      >
        <ChatPinButton
          v-if="projectRef && projects[0]"
          :title="$t(`chatNavigation.${section}`)"
          :pinned="pinned.has(pinKey(branchIdentity(projectRef, section)))"
          :disabled="pinDisabled"
          @toggle="toggle(branchIdentity(projectRef, section))"
        />
      </ChatNavRow>
      <div
        v-if="expanded[sectionKey(section)] ?? true"
        class="chat-navigation__group"
      >
        <p v-if="!projects.length && !loading && !problem">
          {{ $t("common.empty") }}
        </p>
        <div v-for="project in projects" :key="project.ref">
          <ChatNavRow
            v-if="!projectRef"
            :title="project.name"
            :image="resourceIconPath(project.iconContentPath)"
            :expanded="
              Boolean(expanded[pinKey(branchIdentity(project.ref, section))])
            "
            @expand="
              setExpanded(
                pinKey(branchIdentity(project.ref, section)),
                !expanded[pinKey(branchIdentity(project.ref, section))],
              )
            "
          >
            <ChatPinButton
              :title="
                $t('chatNavigation.projectBranch', {
                  project: project.name,
                  section: $t(`chatNavigation.${section}`),
                })
              "
              :pinned="pinned.has(pinKey(branchIdentity(project.ref, section)))"
              :disabled="pinDisabled"
              @toggle="toggle(branchIdentity(project.ref, section))"
            />
          </ChatNavRow>
          <ChatProjectSection
            v-if="
              projectRef ||
              expanded[pinKey(branchIdentity(project.ref, section))]
            "
            :class="{ 'chat-navigation__group': !projectRef }"
            :owner="owner()"
            :section="section"
            :project-ref="project.ref"
            :expanded="expanded"
            :last-used="lastUsed"
            :read-through="readThrough"
            :pinned="pinned"
            :pin-disabled="pinDisabled"
            :work-catalog="projectWorkCatalogs.get(project.ref)?.catalog"
            @load-works="ensureProjectWorks(project.ref)"
            @expand="setExpanded"
            @open="useNode($event, project.ref)"
            @read="markRead"
            @pin="toggle"
          />
        </div>
      </div>
    </template>
    <button
      v-if="cursor"
      class="button button--ghost"
      type="button"
      :disabled="loading"
      @click="load(true)"
    >
      {{ $t(loading ? "common.loading" : "chatNavigation.loadMore") }}
    </button>
  </nav>
</template>

<style scoped>
.chat-navigation {
  min-width: 0;
  padding-bottom: 12px;
}
.chat-navigation__group {
  margin-inline-start: 10px;
  padding-inline-start: 4px;
  border-inline-start: 1px solid var(--hairline);
}
.chat-navigation__project {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 6px;
  min-height: 44px;
  margin: 5px 0;
  padding-inline-start: 7px;
  --chat-avatar-size: 30px;
  color: var(--muted);
  font-size: 0.79rem;
}
.chat-navigation__project-name {
  flex: 1 1 auto;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.chat-navigation__drag {
  flex: 0 0 24px;
  width: 24px;
  min-height: 34px;
  padding: 0;
  color: var(--muted);
  cursor: grab;
}
.chat-navigation__drag:active {
  cursor: grabbing;
}
.chat-navigation__pin-item {
  position: relative;
}
.chat-navigation__pin-item--drop-before::before,
.chat-navigation__pin-item--drop-after::after {
  position: absolute;
  inset-inline: 0;
  z-index: 1;
  height: 2px;
  background: var(--accent);
  border-radius: 2px;
  pointer-events: none;
  content: "";
}
.chat-navigation__pin-item--drop-before::before {
  top: 0;
}
.chat-navigation__pin-item--drop-after::after {
  bottom: 0;
}
.chat-navigation p {
  margin: 4px 6px;
  color: var(--muted);
  font-size: 0.8rem;
}
</style>
