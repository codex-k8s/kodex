<script setup lang="ts">
import {
  computed,
  nextTick,
  onBeforeUnmount,
  reactive,
  ref,
  useId,
  watch,
} from "vue";
import { useRoute, useRouter } from "vue-router";

import { usePlatformStore } from "@/features/platform/store";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import {
  loadProjectTrash,
  moveProjectToTrash,
  purgeProjectFromTrash,
  restoreProjectFromTrash,
  searchProjects,
} from "@/features/projects/api";
import ProjectList from "@/features/projects/ProjectList.vue";
import ProjectPurgeRecoveryDialog from "@/features/projects/ProjectPurgeRecoveryDialog.vue";
import ProjectFormFields from "@/features/projects/ProjectFormFields.vue";
import { catalogInvalidated } from "@/features/catalogs/api";
import type {
  Project,
  NextAction,
} from "@/shared/api/generated/openapi/types.gen";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import PageFrame from "@/shared/ui/PageFrame.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import { useCursorInfiniteScroll } from "@/shared/ui/async-entity-picker";
import { useAdaptiveCursorPageSize } from "@/shared/ui/cursor-list";

const platform = usePlatformStore();
const purgeConfirmationField = `project-purge-${useId()}`;
const route = useRoute();
const router = useRouter();
const trashMode = computed(() => route.query.trash === "1");
const dialog = ref(false);
const busy = ref(false);
const problem = ref<AppProblem>();
const lifecycleTarget = ref<Project>();
const recoveryTarget = ref<{ ref: string; name: string }>();
watch(
  () => [trashMode.value, route.query.purgeRecovery],
  () => {
    const value = route.query.purgeRecovery;
    recoveryTarget.value =
      trashMode.value &&
      typeof value === "string" &&
      /^prj_[A-Za-z0-9_-]{1,100}$/.test(value)
        ? { ref: value, name: "" }
        : undefined;
  },
  { immediate: true },
);
function openRecovery(project: Project): void {
  recoveryTarget.value = { ref: project.ref, name: project.name };
  void router.replace({
    query: { ...route.query, trash: "1", purgeRecovery: project.ref },
  });
}
function closeRecovery(): void {
  recoveryTarget.value = undefined;
  const next = { ...route.query };
  delete next.purgeRecovery;
  void router.replace({ query: next });
}
const lifecycleAction = ref<"TRASH" | "RESTORE" | "PURGE">("TRASH");
const purgeConfirmation = ref("");
const lifecycleBusy = ref(false);
const lifecycleProblem = ref<AppProblem>();
const form = reactive({ name: "", purpose: "", language: "ru" as "ru" | "en" });
const actions = ref<NextAction[]>([]);
const canCreate = computed(
  () => !trashMode.value && actions.value.includes("CREATE_PROJECT"),
);
const canViewTrash = computed(() =>
  ["OWNER", "ADMINISTRATOR"].includes(platform.bootstrap?.platformRole ?? ""),
);
const items = ref<Project[]>([]);
const loading = ref(false);
const listProblem = ref<AppProblem>();
const pageToken = ref<string>();
const scrollRoot = ref<HTMLElement>();
const listRoot = ref<HTMLElement>();
const trashToggle = ref<HTMLButtonElement>();
const sentinel = ref<HTMLElement>();
const query = computed(() =>
  typeof route.query.q === "string" ? route.query.q : "",
);
let controller: AbortController | undefined;
let generation = 0;
let timer: ReturnType<typeof setTimeout> | undefined;
const cursors = new Set<string>();
const pageSize = useAdaptiveCursorPageSize({
  container: listRoot,
  itemSelector: ".project-list__item",
  itemCount: () => items.value.length,
  estimatedItemHeight: 76,
  estimatedColumns: 1,
});

useCursorInfiniteScroll({
  cursor: pageToken,
  root: scrollRoot,
  sentinel,
  enabled: () =>
    Boolean(pageToken.value) && !loading.value && !listProblem.value,
  loadMore: () => load(true),
});

async function submit(): Promise<void> {
  if (!canCreate.value) return;
  busy.value = true;
  problem.value = undefined;
  try {
    const project = await platform.saveProject(form);
    dialog.value = false;
    await router.push(`/projects/${project.ref}`);
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    busy.value = false;
  }
}

async function load(more = false): Promise<void> {
  if (more && (!pageToken.value || loading.value || listProblem.value)) return;
  if (!more && !query.value.trim()) {
    applyRealtimeSnapshot();
    return;
  }
  controller?.abort();
  const request = new AbortController();
  controller = request;
  const current = ++generation;
  loading.value = true;
  listProblem.value = undefined;
  try {
    const inTrash = trashMode.value;
    const requestedPageToken = more ? pageToken.value : undefined;
    const requestedPageSize = pageSize.value;
    const requestedQuery = query.value.trim();
    const fetchPage = () =>
      inTrash
        ? loadProjectTrash(
            requestedPageToken,
            request.signal,
            requestedPageSize,
          )
        : searchProjects(
            requestedQuery,
            requestedPageToken,
            request.signal,
            requestedPageSize,
          );
    let page: Awaited<ReturnType<typeof fetchPage>>;
    try {
      page = await fetchPage();
    } catch (error) {
      const readProblem = asProblem(error);
      if (
        readProblem.status !== 0 ||
        !readProblem.retryable ||
        request.signal.aborted
      )
        throw error;
      await new Promise((resolve) => setTimeout(resolve, 250));
      request.signal.throwIfAborted();
      page = await fetchPage();
    }
    if (request.signal.aborted || current !== generation) return;
    const next = more ? [...items.value, ...page.items] : page.items;
    if (
      new Set(next.map((item) => item.ref)).size !== next.length ||
      (more && page.nextPageToken && cursors.has(page.nextPageToken))
    )
      throw new Error("Invalid project page cursor or duplicate entry");
    if (!more) cursors.clear();
    if (page.nextPageToken) cursors.add(page.nextPageToken);
    items.value = next;
    pageToken.value = page.nextPageToken;
    actions.value =
      "nextActions" in page && Array.isArray(page.nextActions)
        ? (page.nextActions as NextAction[])
        : [];
    if (!inTrash && route.query.create === "1" && canCreate.value)
      dialog.value = true;
  } catch (error) {
    if (!request.signal.aborted && current === generation)
      listProblem.value = asProblem(error);
  } finally {
    if (current === generation) loading.value = false;
  }
}

function applyRealtimeSnapshot(): void {
  if (query.value.trim()) return;
  controller?.abort();
  generation += 1;
  cursors.clear();
  const snapshot = platform.realtimeSnapshot("PROJECT");
  pageToken.value = undefined;
  items.value = trashMode.value
    ? platform.projectTrashList
    : platform.projectList;
  pageToken.value = trashMode.value
    ? platform.projectTrashNextPageToken
    : snapshot?.nextPageToken;
  if (pageToken.value) cursors.add(pageToken.value);
  actions.value = trashMode.value ? [] : platform.projectCollectionActions;
  listProblem.value = undefined;
  loading.value = !snapshot;
  if (snapshot && route.query.create === "1" && canCreate.value)
    dialog.value = true;
}
let firstProjectLoad = true;
watch(
  [query, trashMode],
  () => {
    controller?.abort();
    generation += 1;
    if (timer) clearTimeout(timer);
    items.value = [];
    pageToken.value = undefined;
    listProblem.value = undefined;
    loading.value = true;
    if (!query.value.trim()) {
      applyRealtimeSnapshot();
      firstProjectLoad = false;
      return;
    }
    timer = setTimeout(() => void load(), firstProjectLoad ? 0 : 150);
    firstProjectLoad = false;
  },
  { immediate: true },
);
watch(
  () => [
    platform.realtimeSnapshot("PROJECT")?.nextPageToken ?? "",
    platform.projectList
      .map((project) => `${project.ref}:${String(project.version)}`)
      .sort()
      .join("|"),
    platform.projectTrashNextPageToken ?? "",
    platform.projectTrashList
      .map((project) => `${project.ref}:${String(project.version)}`)
      .sort()
      .join("|"),
  ],
  () => applyRealtimeSnapshot(),
  { flush: "sync" },
);
const unsubscribe = platform.$onAction(({ name, args, after, onError }) => {
  if (
    name !== "clearOwnerState" &&
    name !== "reloadPlatformState" &&
    !(name === "reloadPlatformKind" && catalogInvalidated("projects", args[0]))
  )
    return;
  controller?.abort();
  const expected = ++generation;
  if (timer) clearTimeout(timer);
  timer = undefined;
  pageToken.value = undefined;
  cursors.clear();
  const retain =
    name === "reloadPlatformKind" &&
    [
      "RUN",
      "AGENT",
      "WORKFLOW",
      "INTEGRATION_CONNECTION",
      "INTEGRATION_GRANT",
    ].includes(args[0]);
  if (!retain) items.value = [];
  if (!retain) actions.value = [];
  loading.value = name !== "clearOwnerState";
  if (name === "clearOwnerState") {
    dialog.value = false;
    lifecycleTarget.value = undefined;
    recoveryTarget.value = undefined;
    return;
  }
  after(() => {
    if (generation === expected) void load();
  });
  onError((error) => {
    if (generation === expected) {
      items.value = [];
      loading.value = false;
      listProblem.value = asProblem(error);
    }
  });
});

function toggleTrash(): void {
  const next = { ...route.query };
  if (trashMode.value) delete next.trash;
  else next.trash = "1";
  void router.push({ query: next });
}

async function confirmLifecycle(): Promise<void> {
  const target = lifecycleTarget.value;
  if (!target || lifecycleBusy.value) return;
  const action = lifecycleAction.value;
  if (action === "PURGE" && purgeConfirmation.value !== target.name) return;

  const location = route.fullPath;
  const rowIndex = items.value.findIndex(
    (project) => project.ref === target.ref,
  );
  lifecycleBusy.value = true;
  lifecycleProblem.value = undefined;
  try {
    if (action === "PURGE") {
      const changed = await purgeProjectFromTrash(target);
      platform.trashedProjects[changed.ref] = changed;
    } else if (action === "RESTORE") {
      const changed = await restoreProjectFromTrash(target);
      Reflect.deleteProperty(platform.trashedProjects, changed.ref);
      platform.projects[changed.ref] = changed;
    } else {
      const changed = await moveProjectToTrash(target);
      Reflect.deleteProperty(platform.projects, changed.ref);
      platform.trashedProjects[changed.ref] = changed;
    }
    lifecycleTarget.value = undefined;
    purgeConfirmation.value = "";
    if (
      action !== "PURGE" &&
      route.fullPath === location &&
      query.value.trim()
    ) {
      items.value = items.value.filter((project) => project.ref !== target.ref);
      void load();
    } else {
      applyRealtimeSnapshot();
    }

    await nextTick();
    if (
      route.fullPath === location &&
      document.activeElement === document.body
    ) {
      const rows = listRoot.value?.querySelectorAll(".project-list__item");
      const index = Math.min(Math.max(rowIndex, 0), (rows?.length ?? 0) - 1);
      const next = rows?.[index]?.querySelector<HTMLElement>(
        "a[href], button:not([disabled])",
      );
      (next ?? trashToggle.value)?.focus({ preventScroll: true });
    }
  } catch (error) {
    const failure = asProblem(error);
    lifecycleProblem.value = failure;
    if (
      failure.code === "KUBERNETES_STAGING_RECONCILIATION_REQUIRED" ||
      failure.code === "ARTIFACT_PURGE_RECONCILIATION_REQUIRED"
    ) {
      lifecycleTarget.value = undefined;
      openRecovery(target);
    }
  } finally {
    lifecycleBusy.value = false;
  }
}
function openLifecycle(
  project: Project,
  action: "TRASH" | "RESTORE" | "PURGE",
): void {
  lifecycleAction.value = action;
  lifecycleTarget.value = project;
  lifecycleProblem.value = undefined;
  purgeConfirmation.value = "";
}
onBeforeUnmount(() => {
  unsubscribe();
  controller?.abort();
  generation += 1;
  if (timer) clearTimeout(timer);
});
</script>

<template>
  <PageFrame :title="$t('projects.title')" :subtitle="$t('projects.subtitle')">
    <template #actions>
      <button
        v-if="canViewTrash"
        ref="trashToggle"
        class="button"
        type="button"
        @click="toggleTrash"
      >
        {{ $t(trashMode ? "projects.backToProjects" : "projects.trash") }}
      </button>
      <button
        v-if="canCreate"
        class="button button--primary"
        type="button"
        @click="dialog = true"
      >
        {{ $t("projects.new") }}
      </button>
    </template>
    <ProblemNotice v-if="listProblem" :problem="listProblem" @retry="load()" />
    <p v-if="loading && !items.length" role="status">
      {{ $t("common.loading") }}
    </p>
    <p v-else-if="!items.length && !listProblem">
      <template v-if="trashMode">{{ $t("projects.trashEmpty") }}</template>
      <template v-else-if="query.trim()">{{
        $t("projects.noMatches")
      }}</template>
      <template v-else-if="canCreate">{{ $t("projects.emptyTitle") }}</template>
      <template v-else>{{ $t("projects.noneAvailable") }}</template>
    </p>
    <div ref="listRoot">
      <ProjectList
        :items="items"
        :trashed="trashMode"
        @trash="openLifecycle($event, 'TRASH')"
        @restore="openLifecycle($event, 'RESTORE')"
        @purge="openLifecycle($event, 'PURGE')"
        @recovery="openRecovery"
      />
    </div>
    <div class="projects-list-footer">
      <span ref="sentinel" class="projects-list-sentinel" aria-hidden="true" />
    </div>
    <ProjectPurgeRecoveryDialog
      v-if="recoveryTarget && trashMode && canViewTrash"
      :key="recoveryTarget.ref"
      :project-ref="recoveryTarget.ref"
      :project-name="
        recoveryTarget.name ||
        items.find((project) => project.ref === recoveryTarget?.ref)?.name ||
        $t('projects.recovery.deletedProject')
      "
      @close="closeRecovery"
    />
    <ModalDialog
      v-if="lifecycleTarget"
      :title="
        $t(
          lifecycleAction === 'PURGE'
            ? 'projects.purge'
            : lifecycleAction === 'RESTORE'
              ? 'projects.restore'
              : 'projects.trashProject',
        )
      "
      :busy="lifecycleBusy"
      size="sm"
      @close="lifecycleTarget = undefined"
    >
      <p>
        <strong>{{ lifecycleTarget.name }}</strong>
      </p>
      <p>
        {{
          $t(
            lifecycleAction === "PURGE"
              ? "projects.purgeDescription"
              : lifecycleAction === "RESTORE"
                ? "projects.restoreDescription"
                : "projects.trashDescription",
          )
        }}
      </p>
      <label v-if="lifecycleAction === 'PURGE'" class="field">
        <span>{{ $t("projects.purgeConfirmName") }}</span>
        <input
          v-model="purgeConfirmation"
          :id="purgeConfirmationField"
          :name="purgeConfirmationField"
          autocomplete="off"
          data-dialog-initial-focus
        />
      </label>
      <ProblemNotice
        v-if="lifecycleProblem"
        :problem="lifecycleProblem"
        compact
      />
      <template #actions>
        <button
          class="button"
          type="button"
          :disabled="lifecycleBusy"
          @click="lifecycleTarget = undefined"
        >
          {{ $t("common.cancel") }}
        </button>
        <button
          class="button"
          :class="
            lifecycleAction === 'RESTORE' ? 'button--primary' : 'button--danger'
          "
          type="button"
          :aria-disabled="lifecycleBusy || undefined"
          :disabled="
            lifecycleAction === 'PURGE' &&
            purgeConfirmation !== lifecycleTarget.name
          "
          @click="confirmLifecycle"
        >
          {{
            $t(
              lifecycleAction === "PURGE"
                ? "projects.purge"
                : lifecycleAction === "RESTORE"
                  ? "projects.restore"
                  : "projects.trashProject",
            )
          }}
        </button>
      </template>
    </ModalDialog>
    <ModalDialog
      v-if="dialog"
      :title="$t('projects.new')"
      :busy="busy"
      @close="dialog = false"
    >
      <form
        id="project-form"
        class="form-grid"
        :inert="busy"
        @submit.prevent="submit"
      >
        <ProjectFormFields
          :name="form.name"
          :purpose="form.purpose"
          :language="form.language"
          :disabled="busy"
          initial-focus
          @update:name="form.name = $event"
          @update:purpose="form.purpose = $event"
          @update:language="form.language = $event"
        />
        <ProblemNotice
          v-if="problem"
          class="field--wide"
          :problem="problem"
          compact
        />
      </form>
      <template #actions
        ><button
          class="button"
          type="button"
          :disabled="busy"
          @click="dialog = false"
        >
          {{ $t("common.cancel") }}</button
        ><button
          class="button button--primary"
          form="project-form"
          :disabled="busy"
          type="submit"
        >
          {{ $t("common.create") }}
        </button></template
      >
    </ModalDialog>
  </PageFrame>
</template>

<style scoped>
.button[aria-disabled="true"] {
  opacity: 0.5;
  cursor: not-allowed;
}

.projects-list-footer {
  display: flex;
  min-height: 48px;
  align-items: center;
  justify-content: flex-end;
}
.projects-list-sentinel {
  width: 1px;
  height: 1px;
}
</style>
