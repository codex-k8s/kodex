<script setup lang="ts">
import { ArrowDown, ArrowUp } from "@lucide/vue";
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import { loadProject, searchProjects } from "@/features/projects/api";
import { usePlatformStore } from "@/features/platform/store";
import { logicalWorkPath } from "@/features/workboard/logical-works";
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
import EntityIcon from "@/shared/ui/EntityIcon.vue";
import ChatNavRow from "./ChatNavRow.vue";
import { resourceIconPath } from "./entity-icon-api";
import ChatProjectSection from "./ChatProjectSection.vue";
import ChatPinButton from "./ChatPinButton.vue";
import { useChatTreePage } from "./catalog";
import {
  chatNodeKey,
  chatSections,
  compareLastUse,
  systemChatPath,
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
  reload: reloadPins,
} = useChatPins(owner);
const pinned = computed(
  () => new Set<string>(page.value?.items.map(pinKey) ?? []),
);
const pinDisabled = computed(() => saving.value || !page.value);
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
const selectedIconFailed = ref(false);
watch(selectedProjectIcon, () => {
  selectedIconFailed.value = false;
});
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
function pinIcon(pin: ChatPin) {
  if (pin.kind === "AGENT" || pin.kind === "SESSION") return "AGENT";
  if (pin.kind === "WORKFLOW") return "WORKFLOW";
  if (pin.kind === "WORK" || pin.kind === "WORK_SESSIONS") return "RUN";
  return "PROJECT";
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
  }
  useNode(pinKey(pin), pin.projectRef);
}
</script>

<template>
  <nav class="chat-navigation" :aria-label="$t('chatNavigation.chats')">
    <ChatNavRow
      :title="$t('chatNavigation.kodex')"
      :path="systemChatPath"
      icon="AGENT"
    />
    <ChatNavRow
      :title="$t('chatNavigation.pinned')"
      :expanded="expanded.pinned ?? true"
      @expand="setExpanded('pinned', !(expanded.pinned ?? true))"
    />
    <div v-if="expanded.pinned ?? true" class="chat-navigation__group">
      <ProblemNotice
        v-if="pinsProblem"
        :problem="pinsProblem"
        @retry="reloadPins"
      />
      <p v-else-if="pinsLoading && !page" role="status">
        {{ $t("common.loading") }}
      </p>
      <p v-else-if="page?.items.length === 0">{{ $t("common.empty") }}</p>
      <ChatNavRow
        v-for="(pin, index) in page?.items ?? []"
        :key="pinKey(pin)"
        :title="pinTitle(pin)"
        :extra="pin.projectName !== pin.title ? pin.projectName : undefined"
        :path="pinnedPath(pin)"
        :icon="pinIcon(pin)"
        @open="openPin(pin)"
        @expand="openPin(pin)"
      >
        <button
          class="icon-button chat-navigation__action"
          type="button"
          :title="$t('chatNavigation.movePinUp', { name: pinTitle(pin) })"
          :aria-label="$t('chatNavigation.movePinUp', { name: pinTitle(pin) })"
          :disabled="pinDisabled || index === 0"
          @click="move(pin, -1)"
        >
          <ArrowUp :size="13" aria-hidden="true" />
        </button>
        <button
          class="icon-button chat-navigation__action"
          type="button"
          :title="$t('chatNavigation.movePinDown', { name: pinTitle(pin) })"
          :aria-label="
            $t('chatNavigation.movePinDown', { name: pinTitle(pin) })
          "
          :disabled="pinDisabled || index === (page?.items.length ?? 0) - 1"
          @click="move(pin, 1)"
        >
          <ArrowDown :size="13" aria-hidden="true" />
        </button>
        <ChatPinButton
          :title="pinTitle(pin)"
          :pinned="true"
          :disabled="pinDisabled"
          @toggle="toggle(pin)"
        />
      </ChatNavRow>
    </div>
    <div v-if="projectRef && projects[0]" class="chat-navigation__project">
      <img
        v-if="selectedProjectIcon && !selectedIconFailed"
        :src="selectedProjectIcon"
        alt=""
        @error="selectedIconFailed = true"
      />
      <EntityIcon v-else kind="PROJECT" :size="15" />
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
            icon="PROJECT"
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
  margin: 5px 0;
  padding-inline-start: 6px;
  color: var(--muted);
  font-size: 0.79rem;
}
.chat-navigation__project > img,
.chat-navigation__project :deep(.entity-icon) {
  flex: 0 0 20px;
  width: 20px;
  height: 20px;
  border-radius: 5px;
  object-fit: cover;
}
.chat-navigation__project-name {
  flex: 1 1 auto;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.chat-navigation__action {
  flex: 0 0 18px;
  width: 18px;
  min-height: 28px;
  padding: 0;
}
.chat-navigation p {
  margin: 4px 6px;
  color: var(--muted);
  font-size: 0.8rem;
}
</style>
