<script setup lang="ts">
import {
  Activity,
  Bot,
  Clock3,
  FileStack,
  FolderKanban,
  Gauge,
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
  ref,
  watch,
} from "vue";
import { useI18n } from "vue-i18n";
import { useRoute, useRouter } from "vue-router";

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
import { usePlatformStore } from "@/features/platform/store";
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
  root: searchResultsRoot,
  sentinel: searchSentinel,
  enabled: () =>
    searchOpen.value &&
    Boolean(platform.searchNextPageToken) &&
    !platform.loading.search &&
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
const fullBleedRunWorkspace = computed(
  () => route.name === "run" || route.name === "project-run",
);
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
      projectRef.value || !["project", "role-images"].includes(link.name),
  );
});

function changeProject(ref: string): void {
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
  mobileSearchOpen.value = true;
  searchOpen.value = false;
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
    if (realtimeStarted.value && value !== previous)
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
    void router.replace("/projects");
  },
  { flush: "post" },
);
watch(
  () => route.fullPath,
  () => {
    mobileOpen.value = false;
    closeSearch("route");
  },
);
useDismissibleLayer(searchRoot, closeSearch, {
  enabled: computed(() => searchOpen.value || mobileSearchOpen.value),
  returnFocusTo: searchInput,
});
watch(
  () => session.connectionIdentity,
  (next, previous) => {
    if (next && previous && next !== previous && realtimeStarted.value)
      realtime.refreshSession();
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
    realtime.openPlatform();
  });
});
onBeforeUnmount(() => {
  platform.cancelSearch();
  searchCoordinator.cancel();
  window.removeEventListener("online", setOnline);
  window.removeEventListener("offline", setOnline);
  window.removeEventListener("kodex:preload-error", markPreloadFailed);
  realtime.closePlatform();
  runtime.clear();
  access.clearOwnerState();
  // Public route не меняет владельца. Сохраняем единственный актуальный
  // bootstrap; logout/ошибка сессии по-прежнему закрывают owner state.
  if (session.phase !== "authenticated") platform.clearOwnerState();
});
</script>

<template>
  <div class="app-shell" @keydown.esc="mobileOpen = false">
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
        @click="mobileOpen = !mobileOpen"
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
      <div class="topbar-project-picker">
        <ProjectPicker
          :key="projectRef"
          :project="project"
          @select="changeProject"
        />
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
          class="connection-status"
          :state="realtimeState"
          :labels="realtimeLabels"
          :detail="realtime.platformState.problemTitle"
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
      @click="mobileOpen = false"
    />
    <aside
      id="primary-navigation"
      class="sidebar"
      :class="{ 'sidebar--open': mobileOpen }"
    >
      <nav :aria-label="$t('app.navigation')">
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
        v-if="projectLinks.length"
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
      id="main-content"
      class="app-content"
      :class="{ 'app-content--run-workspace': fullBleedRunWorkspace }"
    >
      <nav class="breadcrumbs" :aria-label="$t('app.breadcrumbs')">
        <ol>
          <li v-for="item in breadcrumbs" :key="`${item.path}:${item.label}`">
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
      <RouterView />
    </div>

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
    <AssistantWorkspace
      launcher-target="#assistant-launcher-slot"
      :context="assistantContext.descriptor"
      :project-ref="assistantContext.projectRef"
      :live="realtime.platformState.state === 'live'"
      :run-events="assistantRunEvents"
    />
  </div>
</template>
