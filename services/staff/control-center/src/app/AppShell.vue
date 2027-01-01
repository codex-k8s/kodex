<script setup lang="ts">
import {
  Activity,
  Bot,
  Clock3,
  FileStack,
  FolderKanban,
  Gauge,
  GripVertical,
  Home,
  KeyRound,
  Layers3,
  Container,
  LockKeyhole,
  Menu,
  PlugZap,
  RefreshCw,
  Search,
  Settings,
  ListChecks,
  UsersRound,
  Workflow,
  X,
} from "@lucide/vue";
import {
  computed,
  nextTick,
  onBeforeUnmount,
  onMounted,
  provide,
  ref,
  watch,
} from "vue";
import { useI18n } from "vue-i18n";
import { useProblemMessage } from "@/shared/ui/problem-message";
import { useRoute, useRouter } from "vue-router";

import { projectDirectory, safeVfsReturn } from "@/features/files/vfs-location";
import { buildBreadcrumbs, type BreadcrumbLabels } from "@/app/breadcrumbs";
import {
  activeNavigationSection,
  configurationRouteProjectRef,
  routeProjectRef,
} from "@/app/navigation-context";
import { resolveShellRealtimeState } from "@/app/realtime-presentation";
import { synchronizeSessionBootstrap } from "@/app/session-bootstrap";
import AssistantWorkspace from "@/features/assistant/components/AssistantWorkspace.vue";
import { resolveAssistantContext } from "@/features/assistant/context";
import { useAssistantStore } from "@/features/assistant/store";
import { useAccessStore } from "@/features/access/store";
import BrandingLogo from "@/features/branding/BrandingLogo.vue";
import { chatReadThrough } from "@/features/chat-navigation/read-through";
import ChatRooms from "@/features/chat-rooms/ChatRooms.vue";
import SharedChats from "@/features/chat-navigation/SharedChats.vue";
import ChatNavigation from "@/features/chat-navigation/ChatNavigation.vue";
import { systemChatPath } from "@/features/chat-navigation/model";
import {
  tabNumberRecord,
  tabOwnerKey,
  tabString,
  useTabValue,
} from "@/shared/lib/tab-state";
import {
  usePlatformStore,
  watchSupportOverview,
} from "@/features/platform/store";
import { brandingLogoSource } from "@/features/branding/model";
import OnboardingReturn from "@/features/onboarding/components/OnboardingReturn.vue";
import { useOnboardingStore } from "@/features/onboarding/store";
import { useRealtimeStore } from "@/features/realtime/store";
import { useRoleImagesStore } from "@/features/role-images/store";
import { useRuntimeStore } from "@/features/runtime/store";
import {
  canonicalSearchRoute,
  SearchCoordinator,
} from "@/features/search/model";
import { useSessionStore } from "@/features/session/store";
import { runDefaultTaskTitleKey } from "@/features/workboard/model";
import type { Run } from "@/shared/api/generated/openapi/types.gen";
import ProjectPicker from "@/features/projects/ProjectPicker.vue";
import { useSpeechInput } from "@/features/speech/useSpeechInput";
import { selectProjectRef } from "@/shared/project-context";
import {
  currentLocale,
  persistLocale,
  type SupportedLocale,
} from "@/shared/locale";
import { useConfirmationScope } from "@/shared/ui/confirmation";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { useServerMessage } from "@/shared/ui/server-message";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import CurrentUserSummary from "@/shared/ui/CurrentUserSummary.vue";
import RealtimeStatus from "@/shared/ui/RealtimeStatus.vue";
import { useCursorInfiniteScroll } from "@/shared/ui/async-entity-picker";
import { useAdaptiveCursorPageSize } from "@/shared/ui/cursor-list";
import type { RealtimeStatusLabels } from "@/shared/ui/realtime-status";
import {
  useDismissibleLayer,
  type DismissibleLayerCloseReason,
} from "@/shared/ui/useDismissibleLayer";

const route = useRoute();
const router = useRouter();
const platform = usePlatformStore();
const onboarding = useOnboardingStore();
const access = useAccessStore();
const realtime = useRealtimeStore();
const roleImages = useRoleImagesStore();
const runtime = useRuntimeStore();
const session = useSessionStore();
synchronizeSessionBootstrap(session, platform);
const brandName = computed(() => platform.branding?.displayName || "Kodex");
const brandLogo = computed(() =>
  brandingLogoSource(platform.branding?.logoPng),
);
watch(
  () => platform.bootstrap?.organizationRef,
  (organization, previous) => {
    if (organization && organization !== previous) void platform.loadBranding();
  },
  { immediate: true },
);

useSpeechInput();
const { locale, t } = useI18n();
const problemMessage = useProblemMessage();
const serverMessage = useServerMessage();
const mobileOpen = ref(false);
const online = ref(navigator.onLine);
const search = ref("");
const searchInput = ref<HTMLInputElement>();
const searchOpen = ref(false);
const searchPending = computed(
  () => platform.loading.search || platform.searchQuery !== search.value.trim(),
);
const mobileSearchOpen = ref(false);
const preloadFailed = ref(
  document.documentElement.dataset.kodexPreload === "failed",
);
const searchRoot = ref<HTMLElement>();
const searchResultsRoot = ref<HTMLElement>();
const searchSentinel = ref<HTMLElement>();
const searchPageSize = useAdaptiveCursorPageSize({
  container: searchResultsRoot,
  itemSelector: ".search-result",
  itemCount: () => platform.searchResults.length,
  estimatedViewportHeight: 620,
  estimatedItemHeight: 62,
  minimum: 5,
  maximum: 50,
});
const realtimeStarted = ref(false);
const searchCoordinator = new SearchCoordinator();

useCursorInfiniteScroll({
  cursor: () => platform.searchNextPageToken,
  contextKey: () => platform.searchQuery,
  root: searchResultsRoot,
  sentinel: searchSentinel,
  enabled: () =>
    !platform.problems.search &&
    searchOpen.value &&
    Boolean(platform.searchNextPageToken) &&
    !searchPending.value &&
    !platform.loading.searchMore &&
    !platform.problems.searchMore,
  loadMore: () => platform.loadMoreSearch(searchPageSize.value),
});

const projectRef = computed(
  () =>
    routeProjectRef(route.params) ??
    (route.name === "configuration-catalog" || route.name === "onboarding"
      ? routeProjectRef(route.query)
      : configurationRouteProjectRef(route.name, route.params, route.query)),
);
const activeSection = computed(() =>
  activeNavigationSection(route.name, route.params.kind),
);
const assistantRouteScope = computed(() => {
  if (route.name === "chat-kodex") return "SYSTEM" as const;
  if (route.name === "chat-project-assistant") return "PROJECT" as const;
  return undefined;
});
const embeddedAssistant = computed(
  () => assistantRouteScope.value !== undefined,
);
const chatRoute = computed(
  () =>
    embeddedAssistant.value ||
    (route.query.chat === "1" &&
      ["run", "project-run", "new-run"].includes(String(route.name))),
);
const tabOwner = () =>
  tabOwnerKey(
    platform.bootstrap?.organizationRef,
    platform.bootstrap?.currentUser.ref,
  );
useConfirmationScope(() =>
  session.phase === "authenticated" ? tabOwner() : "",
);
const readThrough = useTabValue(
  tabOwner,
  () => "",
  "navigation.readThrough",
  {},
  tabNumberRecord,
);
provide(chatReadThrough, readThrough);
const navigationReady = computed(() => Boolean(route.name && tabOwner()));
const navigationMode = useTabValue<"platform" | "chats">(
  tabOwner,
  () => "",
  "navigation.mode",
  "platform",
  (value) => (value === "chats" ? value : "platform"),
);
const platformPath = useTabValue(
  tabOwner,
  () => "",
  "navigation.platformPath",
  "",
  tabString,
);
const chatPath = useTabValue(
  tabOwner,
  () => "",
  "navigation.chatPath",
  "",
  tabString,
);
const chatProjectRef = useTabValue(
  tabOwner,
  () => "",
  "navigation.chatProject",
  "",
  tabString,
);
const pickerRef = computed(() =>
  navigationMode.value === "chats"
    ? chatProjectRef.value || undefined
    : projectRef.value,
);
const pickedProject = computed(() =>
  pickerRef.value ? platform.projects[pickerRef.value] : undefined,
);
const sidebar = ref<HTMLElement>();
const menuToggle = ref<HTMLButtonElement>();
function dismissMenu() {
  if (!mobileOpen.value) return;
  mobileOpen.value = false;
  menuToggle.value?.focus({ preventScroll: true });
}
function toggleMenu() {
  if (mobileOpen.value) {
    dismissMenu();
    return;
  }
  mobileOpen.value = true;
  void nextTick(() => {
    sidebar.value
      ?.querySelector<HTMLButtonElement>(
        '.app-navigation-mode [aria-pressed="true"]',
      )
      ?.focus({ preventScroll: true });
  });
}
function activateMenuLink(event: MouseEvent) {
  if (
    mobileOpen.value &&
    event.target instanceof Element &&
    event.target.closest("a[href]") &&
    !event.ctrlKey &&
    !event.metaKey &&
    !event.shiftKey &&
    !event.altKey
  )
    dismissMenu();
}
const sidebarWidthMin = 264;
const sidebarWidthMax = 448;
const sidebarWidthStep = 12;
const sidebarWidthDefault = 348;
function clampSidebarWidth(width: number): number {
  return Math.min(
    sidebarWidthMax,
    Math.max(sidebarWidthMin, Math.round(width)),
  );
}
const sidebarWidthStorage: Pick<Storage, "getItem" | "setItem"> = {
  getItem(key) {
    try {
      const current = window.sessionStorage.getItem(key);
      if (current !== null) return current;
    } catch {
      // Настройка браузера остаётся доступной при запрете sessionStorage.
    }
    let initial = String(sidebarWidthDefault);
    try {
      initial = window.localStorage.getItem(key) ?? initial;
    } catch {
      // В приватном режиме сохраняем текущую ширину в памяти вкладки.
    }
    try {
      window.sessionStorage.setItem(key, initial);
    } catch {
      // Ширина этой вкладки доступна до её закрытия.
    }
    return initial;
  },
  setItem(key, value) {
    try {
      window.sessionStorage.setItem(key, value);
    } finally {
      window.localStorage.setItem(key, value);
    }
  },
};
const sidebarWidth = useTabValue(
  tabOwner,
  () => "",
  "navigation.width",
  sidebarWidthDefault,
  (value) =>
    typeof value === "number" && Number.isFinite(value)
      ? clampSidebarWidth(value)
      : sidebarWidthDefault,
  () => sidebarWidthStorage,
);
const sidebarDrag = ref<{
  id: number;
  owner: string;
  startX: number;
  startWidth: number;
  width: number;
}>();
const displayedSidebarWidth = computed(
  () => sidebarDrag.value?.width ?? sidebarWidth.value,
);
watch(tabOwner, () => {
  sidebarDrag.value = undefined;
});
function startSidebarResize(event: PointerEvent): void {
  if (
    event.button !== 0 ||
    !navigationReady.value ||
    sidebarDrag.value ||
    !(event.currentTarget instanceof HTMLElement)
  )
    return;
  event.preventDefault();
  event.currentTarget.focus({ preventScroll: true });
  event.currentTarget.setPointerCapture(event.pointerId);
  sidebarDrag.value = {
    id: event.pointerId,
    owner: tabOwner(),
    startX: event.clientX,
    startWidth: sidebarWidth.value,
    width: sidebarWidth.value,
  };
}
function moveSidebarResize(event: PointerEvent): void {
  const drag = sidebarDrag.value;
  if (!drag || drag.id !== event.pointerId) return;
  drag.width = clampSidebarWidth(drag.startWidth + event.clientX - drag.startX);
}
function finishSidebarResize(event: PointerEvent, commit: boolean): void {
  const drag = sidebarDrag.value;
  if (!drag || drag.id !== event.pointerId) return;
  if (commit && drag.owner === tabOwner()) sidebarWidth.value = drag.width;
  sidebarDrag.value = undefined;
}
function keyboardSidebarResize(event: KeyboardEvent): void {
  if (!navigationReady.value || sidebarDrag.value) return;
  const widths: Partial<Record<string, number>> = {
    ArrowLeft: sidebarWidth.value - sidebarWidthStep,
    ArrowRight: sidebarWidth.value + sidebarWidthStep,
    Home: sidebarWidthMin,
    End: sidebarWidthMax,
  };
  const target = widths[event.key];
  if (typeof target !== "number") return;
  event.preventDefault();
  sidebarWidth.value = clampSidebarWidth(target);
}
const sidebarScope = () =>
  JSON.stringify([navigationMode.value, pickerRef.value]);
const sidebarScroll = useTabValue(
  tabOwner,
  sidebarScope,
  "navigation.scroll",
  0,
  (value) =>
    typeof value === "number" && Number.isFinite(value) && value >= 0
      ? value
      : 0,
);
let pendingSidebarScroll = false;
watch(
  [tabOwner, sidebarScope, sidebar],
  ([owner, , element], _previous, cleanup) => {
    if (!owner || !element) return;
    const intended = sidebarScroll.value;
    pendingSidebarScroll = true;
    const finish = () => {
      pendingSidebarScroll = false;
      observer.disconnect();
      element.removeEventListener("wheel", finish);
      element.removeEventListener("touchstart", finish);
      element.removeEventListener("keydown", finish);
    };
    const restore = () => {
      if (element.querySelector('.chat-navigation [aria-current="page"]')) {
        finish();
        return;
      }
      element.scrollTop = intended;
      if (element.scrollTop >= intended) finish();
    };
    const observer = new MutationObserver(restore);
    observer.observe(element, { childList: true, subtree: true });
    element.addEventListener("wheel", finish, { passive: true });
    element.addEventListener("touchstart", finish, { passive: true });
    element.addEventListener("keydown", finish);
    restore();
    cleanup(finish);
  },
  { flush: "post" },
);
function rememberSidebarScroll(): void {
  if (!pendingSidebarScroll && sidebar.value)
    sidebarScroll.value = sidebar.value.scrollTop;
}
const chatLaunch = computed(
  () => route.name === "new-run" && route.query.chat === "1",
);
const fullBleedRunWorkspace = computed(
  () =>
    embeddedAssistant.value ||
    chatLaunch.value ||
    route.name === "run" ||
    route.name === "project-run",
);
function switchNavigation(mode: "platform" | "chats"): void {
  if (!navigationReady.value || mode === navigationMode.value) return;
  if (mode === "chats" && !chatPath.value)
    chatProjectRef.value = projectRef.value ?? "";
  const destination =
    mode === "chats"
      ? chatPath.value || systemChatPath
      : platformPath.value || "/";
  const resolved = router.resolve(destination);
  void router.push(
    resolved.matched.length
      ? resolved
      : mode === "chats"
        ? systemChatPath
        : "/",
  );
}
const project = computed(() =>
  projectRef.value ? platform.projects[projectRef.value] : undefined,
);
const pendingCount = computed(() => platform.pendingGateCount ?? 0);
const realtimeState = computed(() =>
  resolveShellRealtimeState({
    online: online.value,
    started: realtimeStarted.value,
    streamState: realtime.platformState.state,
  }),
);
const realtimeLabels = computed<RealtimeStatusLabels>(() => ({
  "initial-loading": t("states.CONNECTING"),
  live: t("states.CONNECTED"),
  "background-refresh": t("states.TESTING"),
  reconnecting: t("app.reconnecting"),
  offline: online.value ? t("states.NOT_CONNECTED") : t("app.offline"),
}));
function runDisplayTitle(run: Run): string {
  const key = runDefaultTaskTitleKey(run);
  return key ? t(key) : run.title;
}
function selectAncestor(event: Event) {
  const select = event.target as HTMLSelectElement;
  const item = breadcrumbs.value.find((item) => item.path === select.value);
  select.value = "";
  if (item?.path) void router.push(item.path);
}
const breadcrumbs = computed(() => {
  const agentRef =
    typeof route.params.agentRef === "string"
      ? route.params.agentRef
      : undefined;
  const workflowRef =
    typeof route.params.workflowRef === "string"
      ? route.params.workflowRef
      : undefined;
  const runRef =
    typeof route.params.runRef === "string" ? route.params.runRef : undefined;
  const environmentRef =
    typeof route.params.environmentRef === "string"
      ? route.params.environmentRef
      : undefined;
  const configurationKind =
    typeof route.params.kind === "string" ? route.params.kind : undefined;
  const labels: BreadcrumbLabels = {
    home: t("nav.home"),
    onboarding: t("nav.onboarding"),
    projects: t("nav.projects"),
    project: t("app.project"),
    agents: t("nav.agents"),
    agent: t("nav.agent"),
    workflows: t("nav.workflows"),
    workflow: t("nav.workflow"),
    newRun: t("nav.newRun"),
    runs: t("nav.runs"),
    run: t("nav.run"),
    files: t("nav.files"),
    filesTrash: t("files.trash"),
    skills: t("contextResources.skills"),
    skill: t("contextResources.skill"),
    newSkill: t("contextResources.newSkill"),
    memory: t("contextResources.memory"),
    memoryEntry: t("contextResources.memoryEntry"),
    newMemory: t("contextResources.newMemory"),
    automations: t("nav.automations"),
    environments: t("nav.environments"),
    environment: t("nav.environment"),
    newEnvironment: t("nav.newEnvironment"),
    secrets: t("nav.secrets"),
    organizationSecrets: t("assistant.resources.organizationSecrets"),
    assistantEnvironment: t("assistant.resources.environment"),
    members: t("nav.members"),
    roleImages: t("roleImages.title"),
    organizationImages: t("assistant.resources.organizationImages"),
    roleImage: t("roleImages.entity"),
    roleImageEditor: t("roleImages.editorTitle"),
    newRoleImage: t("roleImages.new"),
    integrations: t("nav.integrations"),
    decisions: t("nav.decisions"),
    administration: t("nav.administration"),
    providers: t("nav.providers"),
    personalProviders: t("providers.personalTitle"),
    access: t("nav.access"),
    audit: t("nav.audit"),
  };
  return buildBreadcrumbs(
    {
      ...(project.value &&
      (!route.query.view || route.query.view === "artifacts") &&
      projectDirectory(project.value.ref, route.query.folder)
        ? {
            fileFolder: route.query.folder,
            fileReturn: safeVfsReturn(route.query.vfsReturn, project.value.ref),
          }
        : {}),
      routeName: typeof route.name === "string" ? route.name : undefined,
      ...(configurationKind === "skills" || configurationKind === "memory"
        ? { contextResourceKind: configurationKind }
        : {}),
      contextResourceNew: route.params.resourceRef === "new",
      ...(project.value
        ? { project: { ref: project.value.ref, name: project.value.name } }
        : {}),
      ...(agentRef && platform.agents[agentRef]
        ? { agentName: platform.agents[agentRef].name }
        : {}),
      ...(workflowRef && platform.workflows[workflowRef]
        ? { workflowName: platform.workflows[workflowRef].name }
        : {}),
      ...(runRef && platform.runs[runRef]
        ? { runName: runDisplayTitle(platform.runs[runRef]) }
        : {}),
      ...(environmentRef && runtime.environments[environmentRef]
        ? { environmentName: runtime.environments[environmentRef].name }
        : {}),
      integrationDefinition: configurationKind === "INTEGRATION_DEFINITION",
      ...(configurationKind &&
      [
        "PROMPT_TEMPLATE",
        "ROLE_IMAGE",
        "INTEGRATION_DEFINITION",
        "SYSTEM_STT",
      ].includes(configurationKind)
        ? { configurationKindName: t(`managed.kinds.${configurationKind}`) }
        : {}),
    },
    labels,
  );
});
const assistantStore = useAssistantStore();
const assistantContext = computed(() => {
  const resolved = resolveAssistantContext(route, {
    projects: platform.projects,
    agents: platform.agents,
    workflows: platform.workflows,
    runs: platform.runs,
    roleImages: roleImages.recipes,
    environments: runtime.environments,
    organizationRef: platform.bootstrap?.organizationRef,
    environmentReadBlocked:
      typeof route.params.environmentRef === "string" &&
      Boolean(
        runtime.loading[`environment:${route.params.environmentRef}`] ||
        runtime.problems[`environment:${route.params.environmentRef}`],
      ),
  });
  if (
    route.query.assistantForm === "1" &&
    assistantStore.context &&
    (assistantStore.projectRef === resolved.projectRef ||
      (((route.name === "configuration" &&
        route.params.kind === "INTEGRATION_DEFINITION") ||
        route.name === "integrations") &&
        !resolved.projectRef))
  )
    return {
      descriptor: assistantStore.context,
      projectRef: assistantStore.projectRef,
    };
  return resolved;
});
const assistantRunEvents = computed(() => {
  if (assistantContext.value.descriptor.entityKind !== "RUN") return [];
  const runRef = assistantContext.value.descriptor.entityRef;
  return Object.values(platform.events[runRef] ?? {}).sort(
    (a, b) => a.sequence - b.sequence,
  );
});
watch(
  [
    () =>
      platform.realtimeSnapshot("SYSTEM_ASSISTANT", assistantStore.projectRef),
    () => platform.assistant,
    // Курсор страницы может остаться прежним, когда изменились ходы диалога.
    () =>
      Object.values(platform.conversations).map(({ ref, version, turns }) => [
        ref,
        version,
        turns,
      ]),
  ],
  () => {
    if (!platform.assistant) {
      assistantStore.clearRealtimeState();
      return;
    }
    if (
      !assistantStore.context ||
      platform.assistantRealtimeScopeKey !== (assistantStore.projectRef ?? "")
    )
      return;
    assistantStore.applyRealtimeSnapshot(
      platform.assistant,
      Object.values(platform.conversations),
      assistantStore.projectRef,
      platform.assistantConversationNextPageToken,
    );
  },
);

const globalLinks = computed(() => [
  { name: "home", label: t("nav.home"), path: "/", icon: Home },
  {
    name: "projects",
    label: t("nav.projects"),
    path: "/projects",
    icon: FolderKanban,
  },
  {
    name: "decisions",
    label: t("nav.decisions"),
    path: "/decisions",
    count: pendingCount.value,
    icon: KeyRound,
  },
  {
    name: "integrations",
    label: t("nav.integrations"),
    path: "/integrations",
    icon: PlugZap,
  },
]);
const administrationLink = computed(() => ({
  label: t("nav.administration"),
  path: "/administration",
  icon: Settings,
}));
const projectLinks = computed(() => {
  const prefix = projectRef.value
    ? `/projects/${encodeURIComponent(projectRef.value)}`
    : "";
  return [
    {
      name: "project",
      label: t("nav.overview"),
      path: prefix,
      icon: Gauge,
    },
    {
      name: "agents",
      label: t("nav.agents"),
      path: `${prefix}/agents`,
      icon: Bot,
    },
    {
      name: "workflows",
      label: t("nav.workflows"),
      path: `${prefix}/workflows`,
      icon: Workflow,
    },
    {
      name: projectRef.value ? "project-runs" : "runs",
      label: t("nav.runs"),
      path: `${prefix}/runs`,
      icon: Activity,
    },
    {
      name: "files",
      label: t("nav.files"),
      path: `${prefix}/files`,
      icon: FileStack,
    },
    {
      name: "automations",
      label: t("nav.automations"),
      path: `${prefix}/automations`,
      icon: Clock3,
    },
    {
      name: "runtime-environments",
      label: t("nav.environments"),
      path: `${prefix}/environments`,
      icon: Layers3,
    },
    {
      name: "runtime-secrets",
      label: t("nav.secrets"),
      path: `${prefix}/secrets`,
      icon: LockKeyhole,
    },
    {
      name: "role-images",
      label: t("roleImages.title"),
      path: `${prefix}/role-images`,
      icon: Container,
    },
    {
      name: "project-access",
      label: t("nav.members"),
      path: `${prefix}/members`,
      icon: UsersRound,
    },
  ].filter(
    (link) =>
      (projectRef.value || !["project", "role-images"].includes(link.name)) &&
      (link.name !== "project-access" ||
        Boolean(
          platform.realtimeSnapshot(
            "MEMBERSHIP",
            projectRef.value || undefined,
          ),
        )),
  );
});

function changeProject(ref: string): void {
  if (navigationMode.value === "chats") {
    chatProjectRef.value = ref;
    if (ref && projectRef.value && ref !== projectRef.value)
      void router.push(systemChatPath);
    return;
  }
  const sections: Record<string, string> = {
    agents: "agents",
    workflows: "workflows",
    runs: "runs",
    "project-runs": "runs",
    files: "files",
    automations: "automations",
    "runtime-environments": "environments",
    "runtime-secrets": "secrets",
    "project-access": "members",
  };
  const section = activeSection.value
    ? sections[activeSection.value]
    : undefined;
  if (ref)
    void router.push(
      `/projects/${encodeURIComponent(ref)}${section ? `/${section}` : ""}`,
    );
  else void router.push(section ? `/${section}` : "/projects");
}

function submitSearch(): void {
  if (search.value.trim().length < 2) {
    searchOpen.value = true;
    void platform.search(search.value, searchPageSize.value);
    searchCoordinator.cancel();
    return;
  }
  searchOpen.value = true;
  mobileOpen.value = false;
  searchCoordinator.flush(search.value, (normalized) => {
    void platform.search(normalized, searchPageSize.value);
  });
}

function openMobileSearch(): void {
  closeSearch("route");
  mobileSearchOpen.value = true;
  void nextTick(() => searchInput.value?.focus());
}

function closeSearch(
  reason:
    | DismissibleLayerCloseReason
    | "programmatic"
    | "route" = "programmatic",
): void {
  searchOpen.value = false;
  mobileSearchOpen.value = false;
  searchCoordinator.cancel();
  platform.cancelSearch();
  if (reason === "programmatic")
    void nextTick(() => searchInput.value?.focus());
}

function changeLocale(value: SupportedLocale): void {
  persistLocale(value);
  locale.value = value;
}

function setOnline(): void {
  online.value = navigator.onLine;
}

function markPreloadFailed(): void {
  preloadFailed.value = true;
}

function refreshAfterPreloadFailure(): void {
  globalThis.location.assign(globalThis.location.href);
}

watch(search, (value) => {
  platform.cancelSearch();
  searchOpen.value = value.trim().length > 0;
  if (value.trim().length < 2) {
    void platform.search(value, searchPageSize.value);
    searchCoordinator.cancel();
    return;
  }
  searchCoordinator.schedule(value, (normalized) => {
    void platform.search(normalized, searchPageSize.value);
  });
});
watch(
  projectRef,
  (value, previous) => {
    selectProjectRef(value);
    if (
      realtimeStarted.value &&
      value !== previous &&
      !platform.bootstrap?.supportViewRef
    )
      realtime.changeProjectScope();
  },
  { immediate: true },
);
watch(
  () => [
    projectRef.value ?? "",
    platform.realtimeSnapshot("PROJECT", projectRef.value)?.scopeKey ?? "",
    platform.projectList
      .map((item) => `${item.ref}:${String(item.version)}`)
      .sort()
      .join("|"),
  ],
  ([currentRef, snapshotScope]) => {
    if (
      !currentRef ||
      !snapshotScope ||
      platform.projects[currentRef] ||
      routeProjectRef(route.params) !== currentRef
    )
      return;
    if (navigationMode.value === "chats") {
      if (chatProjectRef.value === currentRef) chatProjectRef.value = "";
      void router.replace(systemChatPath);
      return;
    }
    void router.replace("/projects");
  },
  { flush: "post" },
);
watch(
  [tabOwner, () => route.fullPath],
  ([owner, path]) => {
    mobileOpen.value = false;
    closeSearch("route");
    if (!owner || !route.name) return;
    if (chatRoute.value) {
      navigationMode.value = "chats";
      chatPath.value = path;
      if (
        chatProjectRef.value &&
        projectRef.value &&
        chatProjectRef.value !== projectRef.value
      )
        chatProjectRef.value = projectRef.value;
    } else {
      navigationMode.value = "platform";
      platformPath.value = path;
    }
  },
  { immediate: true },
);
useDismissibleLayer(searchRoot, closeSearch, {
  enabled: computed(() => searchOpen.value || mobileSearchOpen.value),
  returnFocusTo: searchInput,
});
watch(
  () => session.connectionIdentity,
  (next, previous) => {
    if (next && previous && next !== previous && realtimeStarted.value)
      realtime.refreshSession(session.renewedElsewhere);
  },
);
onMounted(() => {
  locale.value = currentLocale();
  document.documentElement.lang = locale.value;
  window.addEventListener("online", setOnline);
  window.addEventListener("offline", setOnline);
  window.addEventListener("kodex:preload-error", markPreloadFailed);
  // Shell монтируется сразу, чтобы состояние сессии оставалось наблюдаемым.
  // Realtime и owner readback запускаем после initial navigation: так resync
  // получает точный project scope и не загружает глобальные данные за экран,
  // который был виден только до завершения асинхронного route guard.
  void router.isReady().then(() => {
    selectProjectRef(projectRef.value);
    realtimeStarted.value = true;
  });
});
// Через канал обслуживания нельзя получить билет основного WebSocket.
// Его опрос заменяет проверка панели. После возврата заново читаем состояние.
const maintenanceOnly = computed(
  () => route.name === "administration" && platform.administrationViaService,
);
watchSupportOverview(
  realtimeStarted,
  projectRef,
  () => route.name === "home" || route.name === "project",
);
watch(
  [realtimeStarted, maintenanceOnly],
  async ([started, separate], _, cleanup) => {
    if (!started || platform.bootstrap?.supportViewRef) return;
    if (separate) realtime.closePlatform();
    const transfer = new AbortController();
    cleanup(() => transfer.abort());
    await session.setMaintenanceChannel(separate);
    if (
      !transfer.signal.aborted &&
      !separate &&
      session.phase === "authenticated"
    )
      realtime.openPlatform();
  },
  { flush: "sync" },
);
onBeforeUnmount(() => {
  void session.setMaintenanceChannel(false);
  platform.cancelSearch();
  searchCoordinator.cancel();
  window.removeEventListener("online", setOnline);
  window.removeEventListener("offline", setOnline);
  window.removeEventListener("kodex:preload-error", markPreloadFailed);
  realtime.closePlatform();
  runtime.clear();
  access.clearOwnerState();
  // При смене сессии данные очищает наблюдатель в main.ts,
  // который работает и при уже закрытой оболочке.
});
</script>

<template>
  <div
    class="app-shell"
    :class="{ 'app-shell--chat': chatRoute }"
    :style="{ '--sidebar-width': `${displayedSidebarWidth}px` }"
    @keydown.esc="dismissMenu"
  >
    <a class="skip-link" href="#main-content">{{
      $t("common.skipToContent")
    }}</a>
    <header class="topbar">
      <button
        class="icon-button mobile-only"
        type="button"
        :aria-label="$t('app.menu')"
        :aria-expanded="mobileOpen"
        aria-controls="primary-navigation"
        ref="menuToggle"
        @click="toggleMenu"
      >
        <Menu :size="20" aria-hidden="true" />
      </button>
      <RouterLink
        class="brand"
        to="/"
        :aria-label="brandName"
        :title="brandName"
      >
        <span class="brand-mark" aria-hidden="true">
          <BrandingLogo :source="brandLogo" />
        </span>
        <span class="brand-name">{{ brandName }}</span>
      </RouterLink>
      <div class="topbar-project-picker chat-pin-reveal">
        <ProjectPicker
          :key="pickerRef"
          :project="pickedProject"
          @select="changeProject"
        />
        <div id="chat-project-pin" />
      </div>
      <div ref="searchRoot" class="global-search-wrap">
        <form
          class="global-search"
          :class="{ 'global-search--open': mobileSearchOpen }"
          role="search"
          @submit.prevent="submitSearch"
        >
          <label class="sr-only" for="global-search">{{
            $t("app.search")
          }}</label>
          <input
            id="global-search"
            ref="searchInput"
            v-model="search"
            name="global-search"
            type="search"
            :placeholder="$t('app.search')"
            aria-controls="global-search-results"
            :aria-expanded="searchOpen"
          />
        </form>
        <section
          v-if="searchOpen"
          id="global-search-results"
          ref="searchResultsRoot"
          class="global-search-results"
          :aria-label="$t('app.searchResults')"
          aria-live="polite"
        >
          <header>
            <strong>{{ $t("app.searchResults") }}</strong>
            <button
              class="icon-button"
              type="button"
              :aria-label="$t('app.closeSearch')"
              @click="closeSearch('programmatic')"
            >
              <X :size="18" aria-hidden="true" />
            </button>
          </header>
          <p v-if="search.trim().length < 2" class="muted">
            {{ $t("app.searchHint") }}
          </p>
          <p v-else-if="searchPending" class="muted" role="status">
            {{ $t("common.loading") }}
          </p>
          <ProblemNotice
            v-else-if="platform.problems.search"
            :problem="platform.problems.search"
            @retry="submitSearch"
          />
          <p v-else-if="platform.searchResults.length === 0" class="muted">
            {{ $t("app.searchEmpty") }}
          </p>
          <div v-else class="search-results-list">
            <RouterLink
              v-for="result in platform.searchResults"
              :key="`${result.kind}:${result.ref}`"
              class="search-result"
              :to="canonicalSearchRoute(result)"
              @click="closeSearch('route')"
            >
              <span>
                <small>{{ $t(`app.searchKind.${result.kind}`) }}</small>
                <strong>{{ serverMessage(result.title) }}</strong>
                <span>{{ result.subtitle }}</span>
              </span>
              <StatusBadge :state="result.state" />
            </RouterLink>
            <div
              v-if="
                platform.searchNextPageToken ||
                platform.loading.searchMore ||
                platform.problems.searchMore
              "
              ref="searchSentinel"
              class="search-results-sentinel"
              role="status"
            >
              <span v-if="platform.loading.searchMore">{{
                $t("common.loading")
              }}</span>
              <button
                v-else-if="platform.problems.searchMore"
                class="button"
                type="button"
                @click="platform.loadMoreSearch(searchPageSize)"
              >
                {{ $t("common.retry") }}
              </button>
            </div>
          </div>
        </section>
      </div>
      <button
        class="icon-button mobile-only"
        type="button"
        :aria-label="$t('app.openSearch')"
        :aria-expanded="mobileSearchOpen"
        @click="openMobileSearch"
      >
        <Search :size="19" aria-hidden="true" />
      </button>
      <div class="topbar-actions">
        <div id="assistant-launcher-slot" class="assistant-launcher-slot" />
        <RouterLink class="decision-link" to="/decisions">
          <KeyRound :size="17" aria-hidden="true" />
          <span class="decision-link__label">{{ $t("nav.decisions") }}</span>
          <span v-if="pendingCount" class="count-badge">{{
            pendingCount
          }}</span>
        </RouterLink>
        <RealtimeStatus
          v-if="!maintenanceOnly && !platform.bootstrap?.supportViewRef"
          class="connection-status"
          :state="realtimeState"
          :labels="realtimeLabels"
          :detail="
            realtime.platformState.problemCode
              ? problemMessage(
                  realtime.platformState.problemCode,
                  'errors.PLATFORM_UNAVAILABLE',
                )
              : undefined
          "
        />
        <CurrentUserSummary
          v-if="platform.bootstrap"
          :user="platform.bootstrap.currentUser"
          :platform-role="platform.bootstrap.platformRole"
          :locale="locale as SupportedLocale"
          :can-logout="session.canLogout"
          @change-locale="changeLocale"
          @logout="session.logout"
        />
      </div>
    </header>

    <div v-if="preloadFailed" class="preload-failure" role="alert">
      <span>{{ $t("app.preloadFailed") }}</span>
      <button class="button" type="button" @click="refreshAfterPreloadFailure">
        <RefreshCw :size="16" aria-hidden="true" />
        {{ $t("app.refreshPage") }}
      </button>
    </div>

    <button
      v-if="mobileOpen"
      class="sidebar-backdrop mobile-only"
      type="button"
      :aria-label="$t('common.close')"
      @click="dismissMenu"
    />
    <aside
      id="primary-navigation"
      ref="sidebar"
      @click="activateMenuLink"
      class="sidebar"
      @scroll.passive="rememberSidebarScroll"
      :class="{ 'sidebar--open': mobileOpen }"
    >
      <div
        class="segmented-control app-navigation-mode"
        role="group"
        :aria-label="$t('chatNavigation.mode')"
      >
        <button
          type="button"
          :aria-pressed="navigationMode === 'platform'"
          :disabled="!navigationReady"
          @click="switchNavigation('platform')"
        >
          {{ $t("chatNavigation.platform") }}
        </button>
        <button
          type="button"
          :aria-pressed="navigationMode === 'chats'"
          :disabled="!navigationReady"
          @click="switchNavigation('chats')"
        >
          {{ $t("chatNavigation.chats") }}
        </button>
      </div>
      <ChatNavigation
        v-if="navigationMode === 'chats'"
        :owner="tabOwner()"
        :read-through="readThrough"
        :project-ref="chatProjectRef || undefined"
        @select-project="changeProject"
      />
      <nav v-else :aria-label="$t('app.navigation')">
        <RouterLink
          v-for="link in globalLinks"
          :key="link.name"
          :to="link.path"
          class="nav-link"
          :class="{ 'nav-link--active': activeSection === link.name }"
        >
          <span class="nav-link__label"
            ><component :is="link.icon" :size="17" aria-hidden="true" />
            <span>{{ link.label }}</span></span
          ><span v-if="link.count" class="count-badge">{{ link.count }}</span>
        </RouterLink>
      </nav>
      <nav
        v-if="navigationMode === 'platform' && projectLinks.length"
        class="project-nav"
        :aria-label="$t('app.projectNavigation')"
      >
        <p :title="project?.name ?? $t('app.project')">
          {{ project?.name ?? $t("app.allProjects") }}
        </p>
        <RouterLink
          v-for="link in projectLinks"
          :key="link.name"
          :to="link.path"
          class="nav-link nav-link--project"
          :class="{ 'nav-link--active': activeSection === link.name }"
          ><span class="nav-link__label"
            ><component :is="link.icon" :size="16" aria-hidden="true" />
            <span>{{ link.label }}</span></span
          ></RouterLink
        >
      </nav>
      <div class="sidebar-footer">
        <RouterLink
          v-if="
            ['OWNER', 'ADMINISTRATOR'].includes(
              platform.bootstrap?.platformRole ?? '',
            )
          "
          :to="onboarding.returnTo"
          class="nav-link"
          :class="{ 'nav-link--active': route.name === 'onboarding' }"
        >
          <span class="nav-link__label"
            ><ListChecks :size="17" aria-hidden="true" /><span>{{
              $t("onboarding.yourSetup")
            }}</span></span
          >
        </RouterLink>
        <RouterLink
          v-if="platform.bootstrap?.nextActions.includes('EDIT')"
          :to="administrationLink.path"
          class="nav-link nav-link--administration"
          :class="{ 'nav-link--active': activeSection === 'administration' }"
        >
          <span class="nav-link__label"
            ><component
              :is="administrationLink.icon"
              :size="17"
              aria-hidden="true"
            />
            <span>{{ administrationLink.label }}</span></span
          >
        </RouterLink>
      </div>
    </aside>
    <div
      v-if="navigationReady"
      class="sidebar-resize"
      :class="{ 'sidebar-resize--active': sidebarDrag }"
      role="separator"
      aria-orientation="vertical"
      :aria-label="$t('chatNavigation.sidebarWidth')"
      aria-controls="primary-navigation"
      :aria-valuemin="sidebarWidthMin"
      :aria-valuemax="sidebarWidthMax"
      :aria-valuenow="displayedSidebarWidth"
      tabindex="0"
      @pointerdown="startSidebarResize"
      @pointermove="moveSidebarResize"
      @pointerup="finishSidebarResize($event, true)"
      @pointercancel="finishSidebarResize($event, false)"
      @lostpointercapture="finishSidebarResize($event, false)"
      @keydown="keyboardSidebarResize"
    >
      <GripVertical :size="14" aria-hidden="true" />
    </div>

    <div
      id="main-content"
      class="app-content"
      :class="{ 'app-content--run-workspace': fullBleedRunWorkspace }"
    >
      <nav
        v-if="!chatRoute"
        class="breadcrumbs"
        :aria-label="$t('app.breadcrumbs')"
      >
        <ol>
          <li v-if="route.name === 'files' && breadcrumbs.length > 4">
            <select
              class="folder-ancestors"
              :aria-label="$t('app.breadcrumbs')"
              @change="selectAncestor"
            >
              <option value="">…</option>
              <option
                v-for="item in breadcrumbs.slice(0, -2)"
                :key="item.path"
                :value="item.path"
              >
                {{ item.label }}
              </option>
            </select>
          </li>
          <li
            v-for="item in route.name === 'files' && breadcrumbs.length > 4
              ? breadcrumbs.slice(-2)
              : breadcrumbs"
            :key="`${item.path}:${item.label}`"
          >
            <RouterLink v-if="item.path" :to="item.path" :title="item.label">{{
              item.label
            }}</RouterLink>
            <span v-else :title="item.label" aria-current="page">{{
              item.label
            }}</span>
          </li>
        </ol>
      </nav>
      <OnboardingReturn v-if="route.name !== 'onboarding'" />
      <p
        v-if="
          (route.name === 'runtime-environment-new' ||
            route.name === 'runtime-environment') &&
          !project?.nextActions.includes('EDIT')
        "
        role="status"
      >
        {{ $t("common.forbidden") }}
      </p>
      <RouterView v-else />
      <AssistantWorkspace
        launcher-target="#assistant-launcher-slot"
        :context="assistantContext.descriptor"
        :project-ref="assistantContext.projectRef"
        :live="realtime.platformState.state === 'live'"
        :run-events="assistantRunEvents"
        :embedded="embeddedAssistant"
        :route-scope="assistantRouteScope"
      />
    </div>

    <Teleport to="body">
      <ChatRooms
        v-if="
          navigationReady &&
          platform.bootstrap &&
          typeof route.query.chatRoom === 'string' &&
          route.query.chatRoom
        "
        :key="tabOwner() + ':' + route.query.chatRoom"
        :target="route.query.chatRoom"
        :project-ref="chatProjectRef || undefined"
        :user-ref="platform.bootstrap.currentUser.ref"
      />
      <SharedChats
        v-if="
          navigationReady &&
          platform.bootstrap &&
          !route.query.chatRoom &&
          typeof route.query.sharedChat === 'string' &&
          route.query.sharedChat
        "
        :key="tabOwner()"
        :target="route.query.sharedChat"
        :project-ref="chatProjectRef || undefined"
      />
    </Teleport>
    <nav class="mobile-tabs" :aria-label="$t('app.navigation')">
      <RouterLink
        to="/"
        :class="{ 'mobile-tabs__active': activeSection === 'home' }"
        ><Home :size="18" aria-hidden="true" /><span>{{
          $t("nav.home")
        }}</span></RouterLink
      >
      <RouterLink
        to="/projects"
        :class="{
          'mobile-tabs__active':
            activeSection === 'projects' ||
            (projectRef !== undefined && activeSection !== 'project-runs'),
        }"
        ><FolderKanban :size="18" aria-hidden="true" /><span>{{
          $t("nav.projects")
        }}</span></RouterLink
      >
      <RouterLink
        to="/runs"
        :class="{
          'mobile-tabs__active':
            activeSection === 'runs' || activeSection === 'project-runs',
        }"
        ><Activity :size="18" aria-hidden="true" /><span>{{
          $t("nav.runs")
        }}</span></RouterLink
      >
      <RouterLink
        to="/decisions"
        :class="{ 'mobile-tabs__active': activeSection === 'decisions' }"
        ><KeyRound :size="18" aria-hidden="true" /><span>{{
          $t("nav.decisions")
        }}</span></RouterLink
      >
    </nav>
  </div>
</template>

<style scoped>
.sidebar {
  padding: 0 10px 12px;
  border-top: 12px solid var(--panel);
  scroll-padding-block: 54px 12px;
  overscroll-behavior: contain;
  scrollbar-width: thin;
  scrollbar-color: var(--border-strong) transparent;
  scrollbar-gutter: stable;
}
.sidebar-resize {
  position: fixed;
  inset-block: var(--topbar-height) 0;
  inset-inline-start: var(--sidebar-width);
  z-index: 21;
  display: grid;
  place-items: center;
  width: 10px;
  color: var(--subtle);
  cursor: col-resize;
  touch-action: none;
  user-select: none;
}
.sidebar-resize > svg {
  padding-block: 4px;
  box-sizing: content-box;
  pointer-events: none;
  transform: translateX(-4px);
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 6px;
}
.sidebar-resize:hover > svg,
.sidebar-resize--active > svg,
.sidebar-resize:focus-visible > svg {
  color: var(--accent-strong);
  border-color: var(--accent);
}
@media (max-width: 900px) {
  .sidebar-resize {
    display: none;
  }
}
.app-navigation-mode {
  position: sticky;
  top: 0;
  z-index: 3;
  flex: none;
  background: var(--surface);
  box-shadow:
    0 -12px 0 12px var(--panel),
    0 5px 0 2px var(--panel);
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  margin-bottom: 10px;
}
.app-navigation-mode > button {
  padding-inline: 5px;
}
.topbar-project-picker {
  display: flex;
  align-items: center;
  gap: 3px;
}
.topbar-project-picker > :first-child {
  min-width: 0;
  flex: 1;
}
#chat-project-pin:empty {
  display: none;
}
@media (max-width: 900px) {
  .app-navigation-mode,
  .app-navigation-mode > button {
    transition-property: background-color, color;
  }
  .sidebar:not(.sidebar--open) {
    visibility: hidden;
  }
  .sidebar {
    width: min(360px, 94vw);
  }
  .topbar-actions {
    gap: 3px;
  }
}
</style>
