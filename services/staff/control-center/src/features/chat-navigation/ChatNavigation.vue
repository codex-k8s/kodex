<script setup lang="ts">
import { supportViewRef } from "@/shared/api/support-context";
import MeasuredListPage from "@/shared/ui/MeasuredListPage.vue";
import { measuredListPages } from "@/shared/ui/cursor-list";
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
import { workCatalogKey } from "@/features/runs/logical-chat-progress";
import { usePlatformStore } from "@/features/platform/store";
import { useRealtimeStore } from "@/features/realtime/store";
import {
  logicalWorkPath,
  useLogicalWorks,
} from "@/features/workboard/logical-works";
import { asProblem } from "@/shared/api/problem";
import { projectPath, runPath } from "@/shared/routes";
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
import ScrollLoader from "@/shared/ui/ScrollLoader.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import { useRoute } from "vue-router";
import {
  sessionNumber,
  useChatSessionLabel,
} from "@/shared/lib/chat-session-label";
import { provideChatSelection } from "./selection";
import AssistantChatBranch from "./AssistantChatBranch.vue";
import ChatNavRow from "./ChatNavRow.vue";
import { resourceIconPath } from "./entity-icon-api";
import ChatProjectSection from "./ChatProjectSection.vue";
import ChatPinButton from "./ChatPinButton.vue";
import { useChatTreePage } from "./catalog";
import {
  provideChatReadRecovery,
  type ChatReadRecovery,
} from "./read-recovery";
import { useAssistantCardRevision } from "./project-assistant";
import {
  chatNodeKey,
  chatSections,
  compareLastUse,
  targetChatPath,
  type ChatSection,
} from "./model";
import { useRoomLabels } from "@/shared/ui/chat-room-labels";
import { pinKey, pinnedConversation, useChatPins } from "./pins";

const supportReadOnly = Boolean(supportViewRef());
const props = defineProps<{
  owner: string;
  projectRef?: string;
  readThrough: Readonly<Record<string, number>>;
}>();
const emit = defineEmits<{ selectProject: [ref: string] }>();
const { t } = useI18n();
const roomLabels = useRoomLabels();
const route = useRoute();
const sessionLabel = useChatSessionLabel();
const navigation = ref<HTMLElement>();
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
// AppShell открывает поток после монтирования. Начальные PROJECT, RUN и
// доступные виды уже войдут в первый запрос дерева. При ошибке или медленном
// соединении читаем независимо. Последующие обновления не задерживаем.
const realtime = useRealtimeStore();
const recoverRead = provideChatReadRecovery(realtime.platformState);
const firstConnectionSettled = () =>
  realtime.platformState.state === "live" || realtime.platformState.attempt > 0;
const opening = ref(
  !firstConnectionSettled() &&
    !realtime.platformSequence &&
    !platform.realtimeAvailableKinds.length,
);
watch(
  [firstConnectionSettled, owner, () => props.projectRef],
  () => {
    opening.value = false;
  },
  { once: true, flush: "sync" },
);
const initialSnapshot = () =>
  opening.value && realtime.platformState.state === "recovering";
const canRead = ref(
  typeof document === "undefined" ||
    (!document.hidden &&
      (firstConnectionSettled() ||
        (typeof navigator !== "undefined" && !navigator.onLine) ||
        typeof WebSocket === "undefined")),
);
if (!canRead.value) {
  const start = () => {
    // Таймер и первый снимок realtime не должны запускать дерево в фоне.
    if (document.hidden) return;
    dispose();
    canRead.value = true;
  };
  const fallback = setTimeout(start, 350);
  const stop = watch(firstConnectionSettled, start);
  document.addEventListener("visibilitychange", start);
  function dispose() {
    clearTimeout(fallback);
    stop();
    document.removeEventListener("visibilitychange", start);
  }
  onBeforeUnmount(dispose);
}
const readOwner = () => (canRead.value ? owner() : "");
let projectRefresh: ReturnType<typeof setTimeout> | undefined;
const recoverRoot: ChatReadRecovery = (issue, signal, read) =>
  recoverRead(issue, signal, async () => {
    // Обновление по событию проекта уже включает список и закрепления.
    if (projectRefresh === undefined) await read();
  });
const {
  page: savedPins,
  loading: pinsLoading,
  saving,
  problem: pinsProblem,
  toggle,
  move,
  reorder,
  reload: reloadPins,
} = useChatPins(readOwner, recoverRoot);
// Скрываем недоступный запуск и его закреплённые сессии без записи в настройки.
const page = computed(() => {
  const saved = savedPins.value;
  if (!saved || !platform.runReadDenials.size) return saved;
  return {
    ...saved,
    items: saved.items.filter(
      (pin) => !platform.runReadDenials.has(pin.workRef ?? pin.ref),
    ),
  };
});
const pinned = computed(
  () => new Set<string>(page.value?.items.map(pinKey) ?? []),
);
const pinDisabled = computed(
  () => supportReadOnly || saving.value || !page.value,
);
const pinKeyboardHint = useId();
const pinList = ref<HTMLElement>();

async function removePin(pin: ChatPin) {
  const list = pinList.value;
  const button = document.activeElement;
  const index = page.value?.items.findIndex(
    (item) => pinKey(item) === pinKey(pin),
  );
  if (!list || index === undefined || index < 0) return;
  const focused = button instanceof HTMLButtonElement && list.contains(button);
  await toggle(pin);
  await nextTick();
  if (
    !focused ||
    button.isConnected ||
    !list.isConnected ||
    document.activeElement !== document.body
  )
    return;
  const rows = list.querySelectorAll<HTMLElement>(
    ".chat-navigation__pin-item .chat-nav-row__link",
  );
  (rows[index] ?? rows[index - 1] ?? list).focus();
}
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
function pinsWork(pin: ChatPin): boolean {
  return ["WORK", "SESSION", "WORK_SESSIONS"].includes(pin.kind);
}
function ensureProjectWorks(projectRef: string): void {
  if (!readOwner() || projectWorkCatalogs.has(projectRef)) return;
  const scope = effectScope(true);
  const catalog = scope.run(() => {
    const current = useLogicalWorks(
      owner,
      () => ({ projectRef }),
      () => 20,
      undefined,
      platform.runReadDenials,
      platform.recheckDeniedRun,
      (issue, signal, read) =>
        recoverRead(issue, signal, async () => {
          // Каталог общий для двух веток, прямой ссылки и закреплений.
          if (
            projects.value.some((project) => project.ref === projectRef) ||
            (currentProject.value === projectRef &&
              selectedRun.value &&
              (!props.projectRef || props.projectRef === projectRef)) ||
            page.value?.items.some(
              (pin) => pin.projectRef === projectRef && pinsWork(pin),
            )
          )
            await read();
        }),
    );
    watch(
      () =>
        workCatalogKey(projectRef, [
          ...platform.realtimeRuns(),
          ...platform.realtimeRuns(projectRef),
        ]),
      // Одно событие запуска приходит во все окна. Разносим автоматическое
      // обновление дерева, не задерживая открытие чата и прокрутку.
      () => current.invalidate(400 + Math.floor(Math.random() * 1200)),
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
watch(page, (pins) => {
  for (const pin of pins?.items ?? []) {
    if (pin.projectRef && pinsWork(pin)) ensureProjectWorks(pin.projectRef);
  }
});
const unavailableProject = ref(false);
const assistantRevision = useAssistantCardRevision(platform, initialSnapshot);
const { items, cursor, loading, problem, load } = useChatTreePage(
  () => (readOwner() ? JSON.stringify([readOwner(), props.projectRef]) : ""),
  async (cursor, signal) => {
    const reference = props.projectRef;
    const cardRevision = assistantRevision.value;
    if (!reference) {
      const page = await searchProjects("", cursor, signal, 30);
      return {
        ...page,
        items: page.items.map((project) => ({ ...project, cardRevision })),
      };
    }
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
      return { items: [{ ...project, cardRevision }] };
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
  recoverRoot,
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
// Сопоставляем лишь полный первый ответ. Состав, доступные действия и
// содержимое карточек должны совпасть, включая изменения без новой версии.
function matchesProjectPage(): boolean {
  const entries = Object.values(platform.projects);
  return (
    entries.length === items.value.length &&
    items.value.every((project) => {
      const live = platform.projects[project.ref];
      return (
        live?.version === project.version &&
        live.lifecycle === project.lifecycle &&
        live.name === project.name &&
        live.iconContentPath === project.iconContentPath &&
        live.workflowCount === project.workflowCount &&
        live.agentCount === project.agentCount &&
        JSON.stringify(live.nextActions) === JSON.stringify(project.nextActions)
      );
    })
  );
}
watch(
  () =>
    readOwner()
      ? Object.values(platform.projects)
          .map(
            (project) =>
              `${project.ref}:${project.lifecycle}:${String(project.version)}`,
          )
          .sort()
          .join("|")
      : undefined,
  (current, previous) => {
    clearTimeout(projectRefresh);
    projectRefresh = undefined;
    if (previous === undefined || current === undefined) return;
    if (
      previous === "" &&
      initialSnapshot() &&
      !cursor.value &&
      !loading.value &&
      !problem.value &&
      page.value &&
      !pinsProblem.value &&
      matchesProjectPage()
    )
      return;
    projectRefresh = setTimeout(() => {
      projectRefresh = undefined;
      void load();
      void reloadPins();
    }, 500);
  },
);
onBeforeUnmount(() => clearTimeout(projectRefresh));

const branchKinds = {
  agents: "PROJECT_AGENTS",
  workflows: "PROJECT_WORKFLOWS",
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
function pinnedPath(pin: ChatPin): string | undefined {
  if ((pin.kind === "AGENT" || pin.kind === "WORKFLOW") && pin.projectRef)
    return targetChatPath(pin.projectRef, pin.kind, pin.ref);
  // Уже сохранённая ссылка на список ведёт в таблицу проекта.
  if (pin.kind === "PROJECT_WORKS") return projectPath(pin.ref) + "/runs";
  if (pin.kind === "WORK" || pin.kind === "WORK_SESSIONS")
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
function pinWork(pin: ChatPin) {
  if (!pin.projectRef) return;
  return projectWorkCatalogs
    .get(pin.projectRef)
    ?.catalog.items.value.find(
      (work) => work.rootRunRef === (pin.workRef ?? pin.ref),
    );
}
const conversations = computed(() => {
  const entries = new Map<string, { title: string; subject: string }>();
  for (const pin of page.value?.items ?? []) {
    if (pin.kind !== "SESSION") continue;
    const chat = pinnedConversation(pin, pinWork(pin));
    if (chat) entries.set(pinKey(pin), chat);
  }
  return entries;
});
function pinTitle(pin: ChatPin): string {
  if (pin.kind === "PROJECT_WORKS") return t("chatNavigation.runs");
  if (pin.kind === "WORK_SESSIONS")
    return t("chatNavigation.sessionBranch", { work: pin.title });
  if (pin.kind === "SESSION") {
    const work = pinWork(pin);
    const conversation = conversations.value.get(pinKey(pin));
    if (conversation) return conversation.title;
    const child = work?.sessions.find((item) => item.sessionRef === pin.ref);
    if (work && child) return sessionLabel(child, work.sessions);
  }
  const section = chatSections.find(
    (category) => branchKinds[category] === pin.kind,
  );
  return section ? t(`chatNavigation.${section}`) : pin.title;
}
function pinSessionNumber(pin: ChatPin) {
  if (pin.kind !== "SESSION") return;
  const work = pinWork(pin);
  const child = work?.sessions.find((item) => item.sessionRef === pin.ref);
  if (work && child) return sessionNumber(child, work.sessions);
}
function pinAvatar(pin: ChatPin) {
  if (pin.kind === "PROJECT")
    return { kind: "project" as const, entityRef: pin.ref };
  const work = pinWork(pin);
  if (pin.kind === "SESSION")
    return {
      kind: "agent" as const,
      entityRef:
        work?.sessions.find((item) => item.sessionRef === pin.ref)?.agentRef ??
        pin.ref,
    };
  const target = work?.target ?? platform.runs[pin.ref]?.target;
  return {
    kind:
      pin.kind === "WORKFLOW" || target?.type === "WORKFLOW"
        ? ("workflow" as const)
        : target?.type === "SYSTEM_ASSISTANT"
          ? ("kodex" as const)
          : ("agent" as const),
    entityRef: target?.ref ?? pin.ref,
  };
}
const sectionIcons = {
  agents: "AGENT",
  workflows: "WORKFLOW",
} as const;
function pinGroupIcon(pin: ChatPin) {
  if (pin.kind === "PROJECT_WORKS") return "RUN";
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
  const work = pinWork(pin);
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
function sectionOpen(section: ChatSection): boolean {
  return expanded.value[sectionKey(section)] ?? Boolean(props.projectRef);
}
// Число сотрудников проекта не включает отдельный профиль помощника.
// Убираем пустую ветку только после ответа обоих каталогов.
const emptyBranches = ref<Record<string, boolean>>({});
watch([owner, () => props.projectRef], () => {
  emptyBranches.value = {};
});
function available(project: Project, section: ChatSection) {
  if (
    section === "workflows" &&
    project.workflowCount === 0 &&
    project.ref !== currentProject.value
  )
    return false;
  return !emptyBranches.value[pinKey(branchIdentity(project.ref, section))];
}
const currentProject = computed(() =>
  typeof route.params.projectRef === "string" ? route.params.projectRef : "",
);
const selectedRun = computed(() =>
  typeof route.params.runRef === "string" ? route.params.runRef : undefined,
);
const workCatalog = computed(
  () => projectWorkCatalogs.get(currentProject.value)?.catalog,
);
const selectedWork = computed(() => {
  const ref = selectedRun.value;
  return ref
    ? workCatalog.value?.items.value.find((work) =>
        work.executionRootRefs.includes(ref),
      )
    : undefined;
});
// Ссылка из графа может содержать идентификатор продолжения. В дереве
// и закреплениях используем один и тот же исходный адрес работы.
provideChatSelection(() => {
  const work = selectedWork.value;
  return work ? runPath(work.rootRunRef, work.projectRef) : route.path;
});
// Цель прямой ссылки узнаём из корня работы, даже если ветка ещё закрыта.
watch(
  [readOwner, currentProject, selectedRun, () => props.projectRef],
  () => {
    const project = currentProject.value;
    if (
      project &&
      selectedRun.value &&
      (!props.projectRef || props.projectRef === project)
    )
      ensureProjectWorks(project);
  },
  { immediate: true },
);
watch(
  [
    () => {
      const ref = selectedRun.value;
      return ref &&
        !platform.runReadDenials.has(ref) &&
        !workCatalog.value?.hasLoadedExecution(ref)
        ? ref
        : undefined;
    },
    () => workCatalog.value?.nextPageToken.value,
    () => workCatalog.value?.loading.value,
    () => workCatalog.value?.loadingMore.value,
    () => workCatalog.value?.problem.value,
  ],
  ([ref, cursor, loading, more, problem]) => {
    if (ref && cursor && !loading && !more && !problem)
      void workCatalog.value?.loadMore();
  },
  { immediate: true },
);
const currentSection = computed<ChatSection | undefined>(() => {
  if (route.name === "chat-project-assistant") return "agents";
  const type = selectedRun.value
    ? selectedWork.value?.target.type
    : route.query.targetType;
  if (type === "WORKFLOW") return "workflows";
  if (type === "AGENT") return "agents";
  return undefined;
});
const selectedTarget = computed(() =>
  selectedRun.value
    ? selectedWork.value?.target.ref
    : typeof route.query.targetRef === "string"
      ? route.query.targetRef
      : undefined,
);
function revealCurrent() {
  const project = currentProject.value;
  const section = currentSection.value;
  if (
    !owner() ||
    !section ||
    !project ||
    (props.projectRef && project !== props.projectRef)
  )
    return;
  setExpanded(sectionKey(section), true);
  if (!props.projectRef)
    setExpanded(pinKey(branchIdentity(project, section)), true);
  if (selectedWork.value && route.query.sessionRef)
    setExpanded(chatNodeKey("WORK", selectedWork.value.rootRunRef), true);
  if (selectedTarget.value)
    setExpanded(
      chatNodeKey(
        section === "workflows" ? "WORKFLOW" : "AGENT",
        selectedTarget.value,
      ),
      true,
    );
}
watch(
  [
    owner,
    () => props.projectRef,
    () => route.fullPath,
    currentSection,
    selectedTarget,
  ],
  revealCurrent,
  { immediate: true },
);
watch([projects, currentProject, cursor, loading, problem], () => {
  if (
    !props.projectRef &&
    currentProject.value &&
    cursor.value &&
    !problem.value &&
    !loading.value &&
    !projects.value.some((item) => item.ref === currentProject.value)
  )
    void load(true);
});
function showSection(section: ChatSection) {
  void nextTick(() => {
    navigation.value
      ?.querySelector<HTMLElement>('[data-section="' + section + '"]')
      ?.scrollIntoView({ block: "start" });
  });
}
function openPin(pin: ChatPin): void {
  const section = chatSections.find(
    (category) => branchKinds[category] === pin.kind,
  );
  if (section) {
    setExpanded(sectionKey(section, pin.ref), true);
    emit("selectProject", pin.ref);
    showSection(section);
  } else if (pin.kind === "PROJECT") {
    setExpanded(sectionKey("agents", pin.ref), true);
    emit("selectProject", pin.ref);
    showSection("agents");
  } else if (pin.kind === "WORK_SESSIONS") {
    setExpanded(chatNodeKey("WORK", pin.ref), true);
    if (selectedRun.value === pin.ref) revealCurrent();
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
  <nav
    ref="navigation"
    class="chat-navigation"
    :aria-label="$t('chatNavigation.chats')"
  >
    <AssistantChatBranch
      scope="SYSTEM"
      :entry-title="$t('chatNavigation.kodex')"
      :assistant-ref="platform.assistant?.ref"
      :image-url="agentImage(platform.assistant?.ref)"
    />
    <ChatNavRow
      :title="roomLabels.rooms"
      group-icon="SHARED"
      heading
      actionable
      @open="
        $router.replace({
          query: { ...route.query, sharedChat: undefined, chatRoom: 'list' },
        })
      "
    />
    <ChatNavRow
      :title="$t('chatShare.inbox')"
      group-icon="SHARED"
      heading
      actionable
      @open="$router.replace({ query: { ...route.query, sharedChat: 'list' } })"
    />
    <ChatNavRow
      :title="$t('chatNavigation.pinned')"
      group-icon="PINNED"
      heading
      :expanded="page?.items.length ? (expanded.pinned ?? true) : undefined"
      @expand="setExpanded('pinned', !(expanded.pinned ?? true))"
    />
    <div
      v-if="!page?.items.length || (expanded.pinned ?? true)"
      ref="pinList"
      tabindex="-1"
      role="group"
      :aria-label="$t('chatNavigation.pinned')"
      class="chat-navigation__group"
    >
      <ProblemNotice
        v-if="pinsProblem"
        :problem="pinsProblem"
        @retry="reloadPins"
      />
      <p v-else-if="(!canRead || pinsLoading) && !page" role="status">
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
          'chat-navigation__pin-item--target':
            draggingPin && draggingPin !== pinKey(pin),
          'chat-navigation__pin-item--drop-before':
            pinDrop?.key === pinKey(pin) && !pinDrop.after,
          'chat-navigation__pin-item--drop-after':
            pinDrop?.key === pinKey(pin) && pinDrop.after,
        }"
        @dragenter="markPinDrop($event, pin)"
        @dragover="markPinDrop($event, pin)"
        @drop="completePinDrop($event, pin)"
      >
        <ChatNavRow
          :title="
            pin.kind === 'SESSION'
              ? (conversations.get(pinKey(pin))?.title ?? pin.title)
              : pinTitle(pin)
          "
          :subject="conversations.get(pinKey(pin))?.subject"
          :session-number="pinSessionNumber(pin)"
          :priority="0"
          v-bind="pinAvatar(pin)"
          :extra="
            pinGroupIcon(pin)
              ? (pin.projectName ?? pin.title)
              : pin.projectName !== pin.title
                ? pin.projectName
                : undefined
          "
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
            @toggle="removePin(pin)"
          />
        </ChatNavRow>
      </div>
    </div>
    <Teleport to="#chat-project-pin" v-if="projectRef && projects[0]">
      <ChatPinButton
        :title="projects[0].name"
        :pinned="pinned.has(pinKey(projectIdentity(projects[0])))"
        :disabled="pinDisabled"
        @toggle="toggle(projectIdentity(projects[0]))"
      />
    </Teleport>
    <p v-if="unavailableProject && !projectRef" role="status">
      {{ $t("chatNavigation.projectUnavailable") }}
    </p>
    <ProblemNotice
      v-if="problem"
      :problem="problem"
      @retry="load(Boolean(cursor))"
    />
    <p v-else-if="(!canRead || loading) && !projects.length" role="status">
      {{ $t("common.loading") }}
    </p>
    <template v-for="section in chatSections" :key="section">
      <ChatNavRow
        :title="$t(`chatNavigation.${section}`)"
        :group-icon="sectionIcons[section]"
        heading
        :data-section="section"
        :expanded="projects.length ? sectionOpen(section) : undefined"
        @expand="setExpanded(sectionKey(section), !sectionOpen(section))"
      >
        <ChatPinButton
          v-if="projectRef && projects[0]"
          :title="$t(`chatNavigation.${section}`)"
          :pinned="pinned.has(pinKey(branchIdentity(projectRef, section)))"
          :disabled="pinDisabled"
          @toggle="toggle(branchIdentity(projectRef, section))"
        />
      </ChatNavRow>
      <div v-if="sectionOpen(section)" class="chat-navigation__group">
        <p
          v-if="
            !projectRef &&
            canRead &&
            !projects.some((p) => available(p, section)) &&
            !loading &&
            !problem
          "
        >
          {{ $t("common.empty") }}
        </p>
        <MeasuredListPage
          v-for="group in measuredListPages(projects)"
          :key="group.offset"
          plain
          :enabled="
            group.enabled &&
            !group.items.some(
              (row) =>
                row.ref === currentProject ||
                expanded[pinKey(branchIdentity(row.ref, section))],
            )
          "
        >
          <div
            v-for="project in group.items"
            v-show="projectRef || available(project, section)"
            :key="project.ref"
            class="chat-tree-branch"
          >
            <ChatNavRow
              v-if="!projectRef"
              :title="project.name"
              kind="project"
              :entity-ref="project.ref"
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
                :pinned="
                  pinned.has(pinKey(branchIdentity(project.ref, section)))
                "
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
              :assistant-check="{
                revision: assistantRevision,
                card:
                  project.cardRevision === assistantRevision
                    ? project
                    : undefined,
              }"
              :project-ref="project.ref"
              :expanded="expanded"
              :last-used="lastUsed"
              :read-through="readThrough"
              :pinned="pinned"
              :pin-disabled="pinDisabled"
              :work-catalog="projectWorkCatalogs.get(project.ref)?.catalog"
              :selected-target="
                project.ref === currentProject && section === currentSection
                  ? selectedTarget
                  : undefined
              "
              @load-works="ensureProjectWorks(project.ref)"
              @empty="
                emptyBranches[pinKey(branchIdentity(project.ref, section))] =
                  $event
              "
              @expand="setExpanded"
              @open="useNode($event, project.ref)"
              @pin="toggle"
            />
          </div>
        </MeasuredListPage>
      </div>
    </template>
    <ScrollLoader
      v-if="!problem && cursor"
      :cursor="cursor"
      :busy="loading"
      :context-key="JSON.stringify([readOwner(), projectRef])"
      :root="navigation?.closest<HTMLElement>('.sidebar')"
      @load="load(true)"
    />
  </nav>
</template>

<style scoped>
.chat-navigation {
  min-width: 0;
  padding-bottom: 12px;
}
.chat-navigation {
  --tree-step: 16px;
  flex: none;
}
.chat-navigation :deep(.chat-navigation__group) {
  margin-inline-start: 11px;
  padding-inline-start: calc(var(--tree-step) - 12px);
  border-inline-start: 1px solid var(--border);
}
.chat-navigation
  :deep(
    .chat-tree-branch:has([aria-current])
      > .chat-nav-row:not(.chat-nav-row--active)
  ) {
  color: var(--accent-strong);
}
.chat-navigation__drag {
  flex: 0 0 24px;
  width: 24px;
  min-width: 0;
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
/* Пока переносим закрепление, вся соседняя строка принимает сброс.
   При смене цели с подписи на ссылку WebKit может пропустить drop. */
.chat-navigation__pin-item--target::before {
  position: absolute;
  inset: 0;
  z-index: 1;
  content: "";
}
.chat-navigation__pin-item--drop-before::after,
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
.chat-navigation__pin-item--drop-before::after {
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
