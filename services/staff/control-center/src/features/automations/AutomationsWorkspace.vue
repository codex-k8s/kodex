<script setup lang="ts">
import {
  Archive,
  Bot,
  CalendarClock,
  History,
  LoaderCircle,
  Pause,
  Pencil,
  Play,
  Plus,
  Search,
  Trash2,
  Workflow,
} from "@lucide/vue";
import {
  computed,
  onBeforeUnmount,
  onMounted,
  ref,
  watch,
  watchEffect,
} from "vue";
import { useI18n } from "vue-i18n";

import AutomationArchiveDialog from "@/features/automations/AutomationArchiveDialog.vue";
import AutomationEditorDialog from "@/features/automations/AutomationEditorDialog.vue";
import {
  assistantPlanAppliedEvent,
  type AssistantPlanAppliedDetail,
} from "@/features/assistant/events";
import {
  commandSchedule,
  keepDraft,
  publishDraft,
  restoreCopy,
  loadSchedulePage,
  loadScheduleRevisionPage,
  loadScheduleRunPage,
  readSchedule,
  removeSchedule,
  saveSchedule,
} from "@/features/automations/api";
import {
  scheduleCapabilities,
  scheduleMatchesFilter,
  type ScheduleFilter,
} from "@/features/automations/model";
import { usePlatformStore } from "@/features/platform/store";
import type {
  Schedule,
  ScheduleCommand,
  ScheduleInput,
  ScheduleRevision,
  ScheduleRunOccurrence,
} from "@/shared/api/generated/openapi/types.gen";
import { AppProblem, asProblem } from "@/shared/api/problem";
import { requestConfirmation } from "@/shared/ui/confirmation";
import AsyncState from "@/shared/ui/AsyncState.vue";
import EntityIcon from "@/shared/ui/EntityIcon.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { useCursorInfiniteScroll } from "@/shared/ui/async-entity-picker";
import { useAdaptiveCursorPageSize } from "@/shared/ui/cursor-list";

const props = defineProps<{
  projectRef: string;
  initialScheduleRef?: string;
}>();
const emit = defineEmits<{ select: [scheduleRef: string] }>();
const platform = usePlatformStore();
const i18n = useI18n();
const locale = i18n.locale;

const search = ref("");
const state = ref<ScheduleFilter>("CURRENT");
const stateManuallySelected = ref(false);
const scheduleRefs = ref<string[]>([]);
const nextPageToken = ref<string>();
const listLoading = ref(false);
const moreLoading = ref(false);
const listProblem = ref<AppProblem>();
const selectedRef = ref("");
const copyName = ref("");
const lifecycle = new AbortController();
const inactive = () => lifecycle.signal.aborted;
function selectSchedule(scheduleRef: string): void {
  selectedRef.value = scheduleRef;
  emit("select", scheduleRef);
}
const selectedSection = ref<"OVERVIEW" | "VERSIONS" | "RUNS">("OVERVIEW");
const editorOpen = ref(false);
const editorScheduleRef = ref("");
const editorBusy = ref(false);
const editorProblem = ref<AppProblem>();
const commandBusy = ref("");
const archiveScheduleRef = ref("");
const deleteScheduleRef = ref("");
const problem = ref<AppProblem>();
const revisions = ref<ScheduleRevision[]>([]);
const revisionsToken = ref<string>();
const revisionsLoading = ref(false);
const revisionsProblem = ref<AppProblem>();
const runOccurrences = ref<ScheduleRunOccurrence[]>([]);
const runsToken = ref<string>();
const runsLoading = ref(false);
const runsProblem = ref<AppProblem>();
const listSentinel = ref<HTMLElement>();
const listRoot = ref<HTMLElement>();
const revisionRoot = ref<HTMLElement>();
const revisionSentinel = ref<HTMLElement>();
const runRoot = ref<HTMLElement>();
const runSentinel = ref<HTMLElement>();

let listController: AbortController | undefined;
let historyController: AbortController | undefined;
let runsController: AbortController | undefined;
let searchTimer: ReturnType<typeof setTimeout> | undefined;
useCursorInfiniteScroll({
  cursor: nextPageToken,
  contextKey: () => JSON.stringify([props.projectRef, search.value]),
  root: listRoot,
  sentinel: listSentinel,
  enabled: () =>
    !listProblem.value &&
    Boolean(nextPageToken.value) &&
    !listLoading.value &&
    !moreLoading.value,
  loadMore: () => loadList(false),
});

const project = computed(() => platform.projects[props.projectRef]);
const canCreate = computed(() =>
  project.value?.nextActions.includes("CREATE_SCHEDULE"),
);
const schedules = computed(() =>
  scheduleRefs.value.flatMap((ref) => {
    const schedule = platform.schedules[ref];
    return schedule?.projectRef === props.projectRef ? [schedule] : [];
  }),
);
const filteredSchedules = computed(() =>
  schedules.value.filter((schedule) =>
    scheduleMatchesFilter(schedule, state.value),
  ),
);
const pageSize = useAdaptiveCursorPageSize({
  container: listRoot,
  itemSelector: ".automation-row",
  itemCount: () => filteredSchedules.value.length,
  estimatedItemHeight: 76,
});
const revisionPageSize = useAdaptiveCursorPageSize({
  container: revisionRoot,
  itemSelector: ".automation-details__revision",
  itemCount: () => revisions.value.length,
  estimatedViewportHeight: 520,
  estimatedItemHeight: 180,
  minimum: 4,
  maximum: 100,
});
const maximumRunPageSize = 100;
const runPageSize = useAdaptiveCursorPageSize({
  container: runRoot,
  itemSelector: ".automation-details__run",
  itemCount: () => runOccurrences.value.length,
  estimatedViewportHeight: 520,
  estimatedItemHeight: 190,
  minimum: 4,
  maximum: maximumRunPageSize,
});
useCursorInfiniteScroll({
  cursor: revisionsToken,
  contextKey: selectedRef,
  root: revisionRoot,
  sentinel: revisionSentinel,
  enabled: () =>
    !revisionsProblem.value &&
    Boolean(revisionsToken.value) &&
    !revisionsLoading.value,
  loadMore: () => loadRevisions(false),
});
useCursorInfiniteScroll({
  cursor: runsToken,
  contextKey: selectedRef,
  root: runRoot,
  sentinel: runSentinel,
  enabled: () =>
    !runsProblem.value && Boolean(runsToken.value) && !runsLoading.value,
  loadMore: () => loadRuns(false),
});
const selectedSchedule = computed(() => scopedSchedule(selectedRef.value));
const visibleRunOccurrences = computed(() =>
  runOccurrences.value.map((occurrence) => {
    const snapshot = platform.runs[occurrence.run.ref];
    if (
      snapshot?.projectRef !== props.projectRef ||
      snapshot.source !== "SCHEDULE" ||
      snapshot.version < occurrence.run.version ||
      snapshot.lastEventSequence < occurrence.run.lastEventSequence
    )
      return occurrence;
    return { ...occurrence, run: { ...occurrence.run, ...snapshot } };
  }),
);
const selectedOutsideFilter = computed(
  () =>
    !!selectedSchedule.value &&
    !filteredSchedules.value.some(
      (schedule) => schedule.ref === selectedSchedule.value?.ref,
    ),
);
const selectedCapabilities = computed(() =>
  selectedSchedule.value
    ? scheduleCapabilities(selectedSchedule.value)
    : undefined,
);
const editorSchedule = computed(() => scopedSchedule(editorScheduleRef.value));
const archiveSchedule = computed(() =>
  scopedSchedule(archiveScheduleRef.value),
);
const deleteCandidate = computed(() => scopedSchedule(deleteScheduleRef.value));
const editorAllowed = computed(() =>
  editorScheduleRef.value
    ? !!editorSchedule.value &&
      scheduleCapabilities(editorSchedule.value).canEdit
    : !!canCreate.value,
);

// Отзыв роли может изменить доступные действия без смены версии расписания.
watchEffect(() => {
  if (editorOpen.value && !editorAllowed.value) editorOpen.value = false;
  if (
    archiveScheduleRef.value &&
    !archiveSchedule.value?.nextActions.includes("ARCHIVE")
  )
    archiveScheduleRef.value = "";
  if (
    deleteScheduleRef.value &&
    !deleteCandidate.value?.nextActions.includes("DELETE")
  )
    deleteScheduleRef.value = "";
});
watch(
  () => props.projectRef,
  () => {
    editorOpen.value = false;
    archiveScheduleRef.value = "";
    deleteScheduleRef.value = "";
    resetHistory();
  },
);

function scopedSchedule(ref: string): Schedule | undefined {
  const schedule = platform.schedules[ref];
  return schedule?.projectRef === props.projectRef ? schedule : undefined;
}
watch(
  () => [props.projectRef, props.initialScheduleRef],
  async (_value, previous, cleanup) => {
    if (!props.initialScheduleRef) return;
    const controller = new AbortController();
    cleanup(() => controller.abort());
    try {
      const schedule = await readSchedule(
        props.initialScheduleRef,
        controller.signal,
      );
      if (controller.signal.aborted) return;
      if (
        schedule.projectRef !== props.projectRef ||
        schedule.ref !== props.initialScheduleRef
      )
        throw new Error("Schedule link scope mismatch");
      replaceSchedule(schedule);
      const current = scopedSchedule(schedule.ref);
      // Первый переход подстраивает изначальный фильтр под открытую запись.
      if (
        previous === undefined &&
        current &&
        !stateManuallySelected.value &&
        !search.value.trim() &&
        !scheduleMatchesFilter(current, state.value)
      ) {
        state.value = current.state;
      }
      selectedRef.value = schedule.ref;
    } catch (error) {
      if (!controller.signal.aborted) problem.value = asProblem(error);
    }
  },
  { immediate: true },
);
const custom = computed(() =>
  locale.value.startsWith("en")
    ? {
        actions: "Automation actions",
        allStates: "All states",
        archive: "Archive",
        archiveDescription:
          "Future runs will be cancelled. Immutable revisions and run history remain available read-only.",
        archiveTitle: "Archive automation?",
        automationRef: "Automation ref",
        currentStates: "Current",
        current: "Current",
        createdAt: "Created",
        delete: "Delete",
        deleted: "Deleted",
        deleteDescription:
          "The automation will be terminally deleted. Immutable revisions and existing run history remain available read-only.",
        deleteTitle: "Delete automation permanently?",
        edit: "Edit automation",
        lastResult: "Last result",
        list: "Project automations",
        loadMore: "Load more",
        noMatches: "No matching automations",
        noMatchesText: "Change the search text or state filter.",
        noRevisions: "No immutable revisions were returned.",
        noRuns: "This automation has no runs yet.",
        revision: "Revision",
        revisionRef: "Revision ref",
        runRef: "Run ref",
        schedule: "Schedule",
        search: "Search automations on the server",
        selectedOutsideFilter:
          "This previously selected automation is outside the current filter.",
        target: "Target",
        technicalDetails: "Technical details",
        version: "Resource version",
      }
    : {
        actions: "Действия с автоматизацией",
        allStates: "Все состояния",
        archive: "Архивировать",
        archiveDescription:
          "Будущие запуски будут отменены. Неизменяемые ревизии и история запусков останутся доступны только для чтения.",
        archiveTitle: "Архивировать автоматизацию?",
        automationRef: "Ссылка автоматизации",
        currentStates: "Действующие",
        current: "Текущая",
        createdAt: "Создана",
        delete: "Удалить",
        deleted: "Удалена",
        deleteDescription:
          "Автоматизация будет окончательно удалена. Неизменяемые ревизии и существующая история запусков останутся доступны только для чтения.",
        deleteTitle: "Удалить автоматизацию?",
        edit: "Изменить автоматизацию",
        lastResult: "Последний результат",
        list: "Автоматизации Проекта",
        loadMore: "Загрузить ещё",
        noMatches: "Подходящих автоматизаций нет",
        noMatchesText: "Измените строку поиска или фильтр состояния.",
        noRevisions: "Неизменяемые ревизии не найдены.",
        noRuns: "У этой автоматизации ещё нет запусков.",
        revision: "Ревизия",
        revisionRef: "Ссылка ревизии",
        runRef: "Ссылка запуска",
        schedule: "Расписание",
        search: "Поиск автоматизаций на сервере",
        selectedOutsideFilter:
          "Ранее выбранная автоматизация не входит в текущий фильтр.",
        target: "Цель",
        technicalDetails: "Технические сведения",
        version: "Версия ресурса",
      },
);

function mergeByRef<T extends { ref: string }>(
  current: readonly T[],
  incoming: readonly T[],
): T[] {
  const values = new Map(current.map((item) => [item.ref, item]));
  for (const item of incoming) values.set(item.ref, item);
  return [...values.values()];
}

function mergeRunOccurrences(
  current: readonly ScheduleRunOccurrence[],
  incoming: readonly ScheduleRunOccurrence[],
): ScheduleRunOccurrence[] {
  const key = (occurrence: ScheduleRunOccurrence) =>
    `${occurrence.scheduleRef}\u0000${occurrence.scheduleRevisionRef}\u0000${occurrence.run.ref}`;
  const values = new Map(current.map((item) => [key(item), item]));
  for (const item of incoming) values.set(key(item), item);
  return [...values.values()];
}

function replaceSchedule(schedule: Schedule): void {
  const current = platform.schedules[schedule.ref];
  if (!current || current.version <= schedule.version)
    platform.schedules[schedule.ref] = schedule;
  if (!scheduleRefs.value.includes(schedule.ref))
    scheduleRefs.value = [...scheduleRefs.value, schedule.ref];
}

const realtimeVersion = computed(() => {
  const snapshot = platform.realtimeSnapshot("SCHEDULE", props.projectRef);
  return JSON.stringify([
    snapshot?.scopeKey,
    snapshot?.nextPageToken,
    Object.values(platform.schedules)
      .filter((schedule) => schedule.projectRef === props.projectRef)
      .map((schedule) => [schedule.ref, schedule.version]),
  ]);
});

function applyRealtimeList(): boolean {
  if (search.value.trim()) return false;
  const snapshot = platform.realtimeSnapshot("SCHEDULE", props.projectRef);
  listController?.abort();
  listController = undefined;
  nextPageToken.value = undefined;
  moreLoading.value = false;
  if (!snapshot) {
    scheduleRefs.value = [];
    listLoading.value = true;
    return true;
  }
  scheduleRefs.value = Object.values(platform.schedules)
    .filter((schedule) => schedule.projectRef === props.projectRef)
    .map((schedule) => schedule.ref);
  nextPageToken.value = snapshot.nextPageToken;
  listProblem.value = undefined;
  listLoading.value = false;
  return true;
}

// Запись загруженной HTTP-страницы в общий кэш меняет и наблюдаемую
// версию. Её собственный курсор нельзя заменять курсором первой страницы.
let appendedVersion: string | undefined;
async function loadList(reset = false): Promise<void> {
  if (!reset && moreLoading.value) return;
  if (!reset && !nextPageToken.value) return;
  if (reset) {
    listController?.abort();
    listController = undefined;
    nextPageToken.value = undefined;
    moreLoading.value = false;
    listLoading.value = true;
    listProblem.value = undefined;
  } else moreLoading.value = true;
  if (reset && applyRealtimeList()) return;
  const controller = (listController ??= new AbortController());
  const requestedProject = props.projectRef;
  try {
    const page = await loadSchedulePage(
      requestedProject,
      search.value,
      reset ? undefined : nextPageToken.value,
      controller.signal,
      pageSize.value,
    );
    if (controller.signal.aborted || requestedProject !== props.projectRef)
      return;
    const pageRefs = page.items.map((schedule) => schedule.ref);
    scheduleRefs.value = reset
      ? pageRefs
      : [...new Set([...scheduleRefs.value, ...pageRefs])];
    nextPageToken.value = page.nextPageToken || undefined;
    for (const schedule of page.items) replaceSchedule(schedule);
    appendedVersion = realtimeVersion.value;
  } catch (error) {
    if (!controller.signal.aborted) listProblem.value = asProblem(error);
  } finally {
    if (listController === controller) {
      listLoading.value = false;
      moreLoading.value = false;
      listController = undefined;
    }
  }
}

watch([search, () => props.projectRef], () => {
  listController?.abort();
  listController = undefined;
  nextPageToken.value = undefined;
  moreLoading.value = false;
  if (searchTimer) clearTimeout(searchTimer);
  searchTimer = setTimeout(() => void loadList(true), 500);
});

watch(realtimeVersion, (version) => {
  const local = version === appendedVersion;
  appendedVersion = undefined;
  if (!local) applyRealtimeList();
});

watch(
  [schedules, filteredSchedules],
  ([allSchedules, visibleSchedules]) => {
    if (selectedRef.value === props.initialScheduleRef) return;
    if (allSchedules.some((schedule) => schedule.ref === selectedRef.value))
      return;
    selectedRef.value = visibleSchedules[0]?.ref ?? "";
  },
  { immediate: true },
);

watch(selectedRef, () => {
  copyName.value = "";
  selectedSection.value = "OVERVIEW";
  resetHistory();
});

watch(selectedSection, (section) => {
  if (section === "VERSIONS" && revisions.value.length === 0)
    void loadRevisions(true);
});

watch(
  [
    selectedSection,
    () => selectedSchedule.value?.nextRunAt,
    () => selectedSchedule.value?.lastOutcome,
  ],
  ([section]) => {
    if (section === "RUNS") void loadRuns(true);
  },
);

function resetHistory(): void {
  historyController?.abort();
  historyController = undefined;
  revisions.value = [];
  revisionsToken.value = undefined;
  revisionsProblem.value = undefined;
  runsController?.abort();
  runsController = undefined;
  runsLoading.value = false;
  runOccurrences.value = [];
  runsToken.value = undefined;
  runsProblem.value = undefined;
}

async function loadRevisions(reset = false): Promise<void> {
  const scheduleRef = selectedRef.value;
  if (
    !scheduleRef ||
    revisionsLoading.value ||
    (!reset && !revisionsToken.value)
  )
    return;
  if (reset) {
    historyController?.abort();
    historyController = new AbortController();
    revisions.value = [];
    revisionsToken.value = undefined;
  }
  revisionsLoading.value = true;
  revisionsProblem.value = undefined;
  const controller = historyController ?? new AbortController();
  try {
    const page = await loadScheduleRevisionPage(
      scheduleRef,
      reset ? undefined : revisionsToken.value,
      controller.signal,
      revisionPageSize.value,
    );
    if (controller.signal.aborted || scheduleRef !== selectedRef.value) return;
    revisions.value = reset
      ? page.items
      : mergeByRef(revisions.value, page.items);
    revisionsToken.value = page.nextPageToken || undefined;
  } catch (error) {
    if (!controller.signal.aborted) revisionsProblem.value = asProblem(error);
  } finally {
    if (!controller.signal.aborted) revisionsLoading.value = false;
  }
}

async function loadRuns(reset = false): Promise<void> {
  const scheduleRef = selectedRef.value;
  if (!scheduleRef || (!reset && (runsLoading.value || !runsToken.value)))
    return;
  runsController?.abort();
  const controller = new AbortController();
  runsController = controller;
  const pageSize = reset
    ? Math.min(
        maximumRunPageSize,
        Math.max(runPageSize.value, runOccurrences.value.length),
      )
    : runPageSize.value;
  runsProblem.value = undefined;
  runsLoading.value = true;
  try {
    const page = await loadScheduleRunPage(
      scheduleRef,
      reset ? undefined : runsToken.value,
      controller.signal,
      pageSize,
    );
    if (controller.signal.aborted || scheduleRef !== selectedRef.value) return;
    runOccurrences.value = reset
      ? page.items
      : mergeRunOccurrences(runOccurrences.value, page.items);
    runsToken.value = page.nextPageToken || undefined;
  } catch (error) {
    if (controller.signal.aborted || scheduleRef !== selectedRef.value) return;
    if (reset) {
      runOccurrences.value = [];
      runsToken.value = undefined;
    }
    runsProblem.value = asProblem(error);
  } finally {
    if (runsController === controller) {
      runsController = undefined;
      runsLoading.value = false;
    }
  }
}

function targetName(input: ScheduleInput): string {
  const active = selectedSchedule.value?.target;
  if (active?.ref === input.targetRef && active.type === input.targetType)
    return active.displayName;
  const found =
    input.targetType === "AGENT"
      ? platform.agents[input.targetRef]
      : platform.workflows[input.targetRef];
  return found?.projectRef === props.projectRef ? found.name : input.targetRef;
}
function scheduleLabel(schedule: Schedule | ScheduleInput): string {
  const preset = i18n.t(`automations.presetValue.${schedule.preset}`);
  if (schedule.preset === "CUSTOM")
    return `${preset} · ${schedule.cronExpression ?? ""}`;
  const day = schedule.dayOfWeek
    ? ` · ${i18n.t(`automations.day.${schedule.dayOfWeek}`)}`
    : "";
  const time =
    schedule.preset === "HOURLY" ? "" : ` · ${schedule.timeOfDay ?? ""}`;
  return `${preset}${day}${time}`;
}

function revisionLabel(revision: ScheduleRevision): string {
  return `${i18n.t(`automations.presetValue.${revision.preset}`)} · ${revision.cronExpression} · ${revision.timezone}`;
}

function revisionTargetLabel(revision: ScheduleRevision): string {
  const current = selectedSchedule.value?.target;
  const name =
    revision.target.displayName ||
    (current?.type === revision.target.type &&
    current.ref === revision.target.ref
      ? current.displayName
      : "");
  return `${name || revision.target.ref} · v${String(revision.targetVersion)}`;
}

function formatDate(value: string): string {
  return new Intl.DateTimeFormat(locale.value, {
    dateStyle: "medium",
    timeStyle: "short",
  }).format(new Date(value));
}

function task(value: Schedule | ScheduleRevision): string {
  const item =
    "currentRevision" in value
      ? value.currentRevision.automationText
      : value.automationText;
  return typeof item === "string" ? item : i18n.t("common.noData");
}

function statusLabel(schedule: Schedule): string | undefined {
  return schedule.state === "DELETED" ? custom.value.deleted : undefined;
}

function outcomeLabel(value?: string): string {
  if (!value) return "—";
  const [state = "", ...details] = value.split(":");
  const label = i18n.te(`states.${state}`) ? i18n.t(`states.${state}`) : state;
  return details.length > 0 ? `${label} · ${details.join(":")}` : label;
}

function openCreate(): void {
  if (!canCreate.value) return;
  editorScheduleRef.value = "";
  editorProblem.value = undefined;
  editorOpen.value = true;
}

function openEdit(schedule: Schedule): void {
  if (!scheduleCapabilities(schedule).canEdit) return;
  editorScheduleRef.value = schedule.ref;
  editorProblem.value = undefined;
  editorOpen.value = true;
}

async function refreshExact(ref: string): Promise<Schedule> {
  const schedule = await readSchedule(ref);
  replaceSchedule(schedule);
  return platform.schedules[ref] ?? schedule;
}

const editorCanSubmit = () => editorAllowed.value && editorOpen.value;
async function submitEditor(
  input: ScheduleInput,
  current?: Schedule,
): Promise<void> {
  if (
    !editorOpen.value ||
    !editorAllowed.value ||
    (current?.ref ?? "") !== editorScheduleRef.value
  )
    return;
  editorBusy.value = true;
  editorProblem.value = undefined;
  try {
    const result = current
      ? await keepDraft(current, input)
      : await saveSchedule(props.projectRef, input);
    if (
      lifecycle.signal.aborted ||
      result.projectRef !== props.projectRef ||
      !editorCanSubmit()
    )
      return;
    replaceSchedule(result);
    selectSchedule(result.ref);
    search.value = "";
    editorOpen.value = false;
    resetHistory();
  } catch (error) {
    const nextProblem = asProblem(error);
    if (nextProblem.kind === "conflict" && current)
      await refreshExact(current.ref).catch(() => undefined);
    editorProblem.value = nextProblem;
  } finally {
    editorBusy.value = false;
  }
}

async function applyRevision(
  item: Schedule,
  action: "PUBLISH" | "RESTORE",
): Promise<void> {
  const restore = action === "RESTORE";
  if (restore && !canCreate.value) return;
  const name = copyName.value.trim();
  if (
    commandBusy.value ||
    !item.nextActions.includes(action) ||
    (restore ? !name : !item.draft)
  )
    return;
  const title = i18n.t(
    restore ? "eventRules.restoreSchedule" : "eventRules.publishSchedule",
  );
  if (
    !(await requestConfirmation(
      {
        title,
        message:
          (restore ? name : (item.draft?.name ?? item.name)) +
          "\n" +
          i18n.t(restore ? "eventRules.restoreHint" : "eventRules.publishHint"),
        confirmLabel: title,
      },
      lifecycle.signal,
    ))
  )
    return;
  if (
    lifecycle.signal.aborted ||
    selectedRef.value !== item.ref ||
    commandBusy.value
  )
    return;
  commandBusy.value = item.ref;
  problem.value = undefined;
  try {
    const current = await refreshExact(item.ref);
    if (inactive() || selectedRef.value !== item.ref) return;
    if (
      current.projectRef !== props.projectRef ||
      current.version !== item.version ||
      !current.nextActions.includes(action)
    ) {
      throw new AppProblem({
        status: 409,
        kind: "conflict",
        retryable: false,
        code: "SCHEDULE_VERSION_CONFLICT",
      });
    }
    const result = restore
      ? await restoreCopy(current, name)
      : await publishDraft(current);
    if (inactive() || !scopedSchedule(item.ref)) return;
    replaceSchedule(result);
    if (restore) {
      search.value = "";
      state.value = "CURRENT";
      selectSchedule(result.ref);
    }
    resetHistory();
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    commandBusy.value = "";
  }
}

async function runCommand(
  scheduleRef: string,
  action: ScheduleCommand["action"],
): Promise<void> {
  commandBusy.value = scheduleRef;
  problem.value = undefined;
  try {
    const schedule = await refreshExact(scheduleRef);
    const requiredAction =
      action === "PAUSE"
        ? "DISABLE"
        : action === "ARCHIVE"
          ? "ARCHIVE"
          : "ENABLE";
    if (!schedule.nextActions.includes(requiredAction)) return;
    replaceSchedule(await commandSchedule(schedule, action));
  } catch (error) {
    const nextProblem = asProblem(error);
    if (nextProblem.kind === "conflict")
      await refreshExact(scheduleRef).catch(() => undefined);
    problem.value = nextProblem;
  } finally {
    commandBusy.value = "";
  }
}

async function confirmArchive(): Promise<void> {
  const scheduleRef = archiveScheduleRef.value;
  if (!scheduleRef) return;
  await runCommand(scheduleRef, "ARCHIVE");
  if (!problem.value) archiveScheduleRef.value = "";
}

async function confirmDelete(): Promise<void> {
  const scheduleRef = deleteScheduleRef.value;
  if (!scheduleRef) return;
  commandBusy.value = scheduleRef;
  problem.value = undefined;
  try {
    const schedule = await refreshExact(scheduleRef);
    if (!schedule.nextActions.includes("DELETE")) return;
    replaceSchedule(await removeSchedule(schedule));
    deleteScheduleRef.value = "";
  } catch (error) {
    const nextProblem = asProblem(error);
    if (nextProblem.kind === "conflict")
      await refreshExact(scheduleRef).catch(() => undefined);
    problem.value = nextProblem;
  } finally {
    commandBusy.value = "";
  }
}

function handleAssistantPlanApplied(event: Event): void {
  const detail = (event as CustomEvent<AssistantPlanAppliedDetail>).detail;
  if (
    detail.projectRef !== props.projectRef ||
    !detail.kinds.includes("SCHEDULE")
  )
    return;
  applyRealtimeList();
}

onMounted(() => {
  window.addEventListener(
    assistantPlanAppliedEvent,
    handleAssistantPlanApplied,
  );
  void loadList(true);
});

onBeforeUnmount(() => {
  lifecycle.abort();
  window.removeEventListener(
    assistantPlanAppliedEvent,
    handleAssistantPlanApplied,
  );
  listController?.abort();
  historyController?.abort();
  runsController?.abort();
  if (searchTimer) clearTimeout(searchTimer);
});
</script>

<template>
  <section class="automations-workspace" :aria-label="custom.list">
    <div class="automations-workspace__toolbar">
      <label class="automations-workspace__search">
        <Search :size="16" aria-hidden="true" />
        <span class="sr-only">{{ custom.search }}</span>
        <input
          v-model="search"
          name="automation-search"
          type="search"
          :placeholder="custom.search"
        />
      </label>
      <label>
        <span class="sr-only">{{ $t("common.status") }}</span>
        <select
          v-model="state"
          name="automation-state"
          :aria-label="$t('common.status')"
          @change="stateManuallySelected = true"
        >
          <option value="CURRENT">{{ custom.currentStates }}</option>
          <option value="ALL">{{ custom.allStates }}</option>
          <option value="ACTIVE">{{ $t("states.ACTIVE") }}</option>
          <option value="PAUSED">{{ $t("states.PAUSED") }}</option>
          <option value="NEEDS_ATTENTION">
            {{ $t("states.NEEDS_ATTENTION") }}
          </option>
          <option value="ARCHIVED">{{ $t("states.ARCHIVED") }}</option>
          <option value="DELETED">{{ custom.deleted }}</option>
        </select>
      </label>
      <span class="automations-workspace__count mono">{{
        filteredSchedules.length
      }}</span>
      <button
        v-if="canCreate"
        class="button button--primary"
        type="button"
        @click="openCreate"
      >
        <Plus :size="16" aria-hidden="true" />
        {{ $t("automations.new") }}
      </button>
    </div>

    <ProblemNotice v-if="problem" :problem="problem" compact />
    <AsyncState
      :loading="listLoading"
      :problem="listProblem"
      :empty="
        schedules.length === 0 &&
        !selectedSchedule &&
        !search.trim() &&
        state === 'CURRENT'
      "
      :empty-title="$t('automations.emptyTitle')"
      :empty-text="
        $t(canCreate ? 'automations.emptyText' : 'automations.emptyReadOnly')
      "
      @retry="loadList(true)"
    >
      <section
        v-if="filteredSchedules.length === 0 && !selectedSchedule"
        class="empty-state automations-workspace__empty"
      >
        <h2>{{ custom.noMatches }}</h2>
        <p>{{ custom.noMatchesText }}</p>
        <div
          v-if="nextPageToken"
          ref="listSentinel"
          class="automation-list-sentinel"
        >
          <LoaderCircle
            v-if="moreLoading"
            class="spin"
            :size="18"
            aria-hidden="true"
          />
        </div>
      </section>
      <div v-else class="automations-workspace__layout">
        <div ref="listRoot" class="automations-list">
          <div class="automations-list__head desktop-only" aria-hidden="true">
            <span>{{ $t("common.name") }} · {{ custom.target }}</span>
            <span>{{ custom.schedule }}</span>
            <span>{{ $t("common.status") }} · {{ custom.version }}</span>
            <span>{{ $t("automations.nextRun") }}</span>
            <span>{{ custom.lastResult }}</span>
          </div>
          <p
            v-if="filteredSchedules.length === 0"
            class="automations-list__empty"
            role="status"
          >
            <strong>{{ custom.noMatches }}</strong>
            <span>{{ custom.noMatchesText }}</span>
          </p>
          <div v-else role="list">
            <div
              v-for="schedule in filteredSchedules"
              :key="schedule.ref"
              role="listitem"
            >
              <button
                class="automation-row"
                :class="{
                  'automation-row--selected': selectedRef === schedule.ref,
                }"
                type="button"
                :aria-current="
                  selectedRef === schedule.ref ? 'true' : undefined
                "
                @click="selectSchedule(schedule.ref)"
                @dblclick="openEdit(schedule)"
              >
                <span class="automation-row__identity">
                  <EntityIcon kind="AUTOMATION" :size="16" />
                  <span class="automation-row__identity-copy">
                    <strong>{{ schedule.name }}</strong>
                    <small>
                      <Bot
                        v-if="schedule.target.type === 'AGENT'"
                        :size="14"
                        aria-hidden="true"
                      />
                      <Workflow v-else :size="14" aria-hidden="true" />
                      {{ schedule.target.displayName }}
                    </small>
                  </span>
                </span>
                <span class="automation-row__schedule">
                  <strong>{{ scheduleLabel(schedule) }}</strong>
                  <small>{{ schedule.timezone }}</small>
                </span>
                <span class="automation-row__state">
                  <StatusBadge
                    :state="schedule.state"
                    :label="statusLabel(schedule)"
                  />
                  <small class="mono">v{{ schedule.version }}</small>
                </span>
                <span class="automation-row__next">
                  <span class="automation-row__fact-label">
                    {{ $t("automations.nextRun") }}
                  </span>
                  {{
                    schedule.state === "ACTIVE" && schedule.nextRunAt
                      ? formatDate(schedule.nextRunAt)
                      : "—"
                  }}
                </span>
                <span class="automation-row__outcome">
                  <span class="automation-row__fact-label">{{
                    custom.lastResult
                  }}</span>
                  {{ outcomeLabel(schedule.lastOutcome) }}
                </span>
              </button>
            </div>
          </div>
          <div ref="listSentinel" class="automation-list-sentinel">
            <LoaderCircle
              v-if="moreLoading"
              class="spin"
              :size="18"
              aria-hidden="true"
            />
          </div>
        </div>

        <aside v-if="selectedSchedule" class="automation-details">
          <header>
            <div>
              <h2>{{ selectedSchedule.name }}</h2>
              <div class="automation-details__status">
                <StatusBadge
                  :state="selectedSchedule.state"
                  :label="statusLabel(selectedSchedule)"
                />
                <span class="mono">v{{ selectedSchedule.version }}</span>
              </div>
            </div>
            <CalendarClock :size="22" aria-hidden="true" />
          </header>
          <p
            v-if="selectedOutsideFilter"
            class="automation-details__filter-note"
            role="status"
          >
            {{ custom.selectedOutsideFilter }}
          </p>
          <nav
            class="automation-details__tabs"
            :aria-label="$t('automations.sectionsLabel')"
          >
            <button
              v-for="section in ['OVERVIEW', 'VERSIONS', 'RUNS'] as const"
              :key="section"
              class="automation-details__tab"
              :class="{
                'automation-details__tab--active': selectedSection === section,
              }"
              type="button"
              :aria-current="selectedSection === section ? 'page' : undefined"
              @click="selectedSection = section"
            >
              {{ $t(`automations.sections.${section}`) }}
            </button>
          </nav>

          <div v-if="selectedSection === 'OVERVIEW'">
            <section v-if="selectedSchedule.draft" class="automation-revision">
              <strong>{{ $t("eventRules.draftEdited") }}</strong>
              <p>{{ $t("eventRules.draftHelp") }}</p>
              <dl>
                <div>
                  <dt>{{ $t("eventRules.draft") }}</dt>
                  <dd>{{ selectedSchedule.draft.name }}</dd>
                </div>
                <div>
                  <dt>{{ custom.target }}</dt>
                  <dd>{{ targetName(selectedSchedule.draft) }}</dd>
                </div>
                <div>
                  <dt>{{ custom.schedule }}</dt>
                  <dd>
                    {{ scheduleLabel(selectedSchedule.draft) }} ·
                    {{ selectedSchedule.draft.timezone }}
                  </dd>
                </div>
                <div>
                  <dt>{{ $t("common.input") }}</dt>
                  <dd>{{ selectedSchedule.draft.automationText }}</dd>
                </div>
              </dl>
              <button
                v-if="selectedSchedule.nextActions.includes('PUBLISH')"
                class="button button--primary"
                :disabled="!!commandBusy"
                type="button"
                @click="applyRevision(selectedSchedule, 'PUBLISH')"
              >
                {{ $t("eventRules.publishSchedule") }}
              </button>
            </section>
            <strong v-if="selectedSchedule.draft">{{
              $t("eventRules.published")
            }}</strong>
            <dl>
              <div>
                <dt>{{ custom.target }}</dt>
                <dd>{{ selectedSchedule.target.displayName }}</dd>
              </div>
              <div>
                <dt>{{ custom.schedule }}</dt>
                <dd>
                  {{ scheduleLabel(selectedSchedule) }} ·
                  {{ selectedSchedule.timezone }}
                </dd>
              </div>
              <div>
                <dt>{{ $t("common.input") }}</dt>
                <dd>{{ task(selectedSchedule) }}</dd>
              </div>
              <div>
                <dt>{{ custom.revision }}</dt>
                <dd>{{ selectedSchedule.currentRevision.revision }}</dd>
              </div>
              <div>
                <dt>{{ $t("automations.nextRun") }}</dt>
                <dd>
                  {{
                    selectedSchedule.state === "ACTIVE" &&
                    selectedSchedule.nextRunAt
                      ? formatDate(selectedSchedule.nextRunAt)
                      : "—"
                  }}
                </dd>
              </div>
              <div>
                <dt>{{ custom.lastResult }}</dt>
                <dd>{{ outcomeLabel(selectedSchedule.lastOutcome) }}</dd>
              </div>
            </dl>
            <details class="automation-details__technical">
              <summary>{{ custom.technicalDetails }}</summary>
              <dl>
                <div>
                  <dt>{{ custom.automationRef }}</dt>
                  <dd class="mono">{{ selectedSchedule.ref }}</dd>
                </div>
                <div>
                  <dt>{{ custom.revisionRef }}</dt>
                  <dd class="mono">
                    {{ selectedSchedule.currentRevision.ref }}
                  </dd>
                </div>
              </dl>
            </details>
          </div>

          <section
            v-else-if="selectedSection === 'VERSIONS'"
            ref="revisionRoot"
            class="automation-details__history"
          >
            <div class="automation-details__history-heading">
              <History :size="18" aria-hidden="true" />
              <h3>{{ $t("automations.versionHistory") }}</h3>
            </div>
            <ProblemNotice
              v-if="revisionsProblem"
              :problem="revisionsProblem"
              @retry="loadRevisions(!revisionsToken)"
              compact
            />
            <div
              v-if="revisionsLoading && revisions.length === 0"
              class="automation-details__loading"
            >
              <LoaderCircle class="spin" :size="20" aria-hidden="true" />
            </div>
            <p
              v-else-if="revisions.length === 0"
              class="automation-details__empty"
            >
              {{ custom.noRevisions }}
            </p>
            <article
              v-for="revision in revisions"
              :key="revision.ref"
              class="automation-details__revision"
            >
              <div>
                <strong>{{ custom.revision }} {{ revision.revision }}</strong>
                <span
                  v-if="revision.ref === selectedSchedule.currentRevision.ref"
                  class="automation-details__current"
                  >{{ custom.current }}</span
                >
              </div>
              <p>{{ revisionLabel(revision) }}</p>
              <p>{{ task(revision) }}</p>
              <dl>
                <div>
                  <dt>{{ custom.revisionRef }}</dt>
                  <dd class="mono">{{ revision.ref }}</dd>
                </div>
                <div>
                  <dt>Digest</dt>
                  <dd class="mono">{{ revision.digest }}</dd>
                </div>
                <div>
                  <dt>{{ custom.target }}</dt>
                  <dd>{{ revisionTargetLabel(revision) }}</dd>
                </div>
                <div>
                  <dt>{{ custom.createdAt }}</dt>
                  <dd>{{ formatDate(revision.createdAt) }}</dd>
                </div>
              </dl>
            </article>
            <div
              v-if="revisionsToken"
              ref="revisionSentinel"
              class="cursor-sentinel"
              aria-hidden="true"
            />
          </section>

          <section v-else ref="runRoot" class="automation-details__history">
            <div class="automation-details__history-heading">
              <History :size="18" aria-hidden="true" />
              <h3>{{ $t("automations.runHistory") }}</h3>
            </div>
            <ProblemNotice
              v-if="runsProblem"
              :problem="runsProblem"
              @retry="loadRuns(!runsToken)"
              compact
            />
            <div
              v-if="runsLoading && runOccurrences.length === 0"
              class="automation-details__loading"
            >
              <LoaderCircle class="spin" :size="20" aria-hidden="true" />
            </div>
            <p
              v-else-if="runOccurrences.length === 0"
              class="automation-details__empty"
            >
              {{ custom.noRuns }}
            </p>
            <article
              v-for="occurrence in visibleRunOccurrences"
              :key="`${occurrence.scheduleRef}:${occurrence.scheduleRevisionRef}:${occurrence.run.ref}`"
              class="automation-details__run"
            >
              <div>
                <strong>{{ occurrence.run.title }}</strong
                ><StatusBadge :state="occurrence.run.state" />
              </div>
              <p>
                {{
                  occurrence.run.activitySummary ||
                  occurrence.run.resultSummary ||
                  "—"
                }}
              </p>
              <dl>
                <div>
                  <dt>{{ custom.runRef }}</dt>
                  <dd class="mono">{{ occurrence.run.ref }}</dd>
                </div>
                <div>
                  <dt>{{ custom.automationRef }}</dt>
                  <dd class="mono">{{ occurrence.scheduleRef }}</dd>
                </div>
                <div>
                  <dt>{{ custom.revision }}</dt>
                  <dd>{{ occurrence.scheduleRevision }}</dd>
                </div>
                <div>
                  <dt>{{ custom.revisionRef }}</dt>
                  <dd class="mono">{{ occurrence.scheduleRevisionRef }}</dd>
                </div>
                <div>
                  <dt>{{ custom.createdAt }}</dt>
                  <dd>{{ formatDate(occurrence.run.createdAt) }}</dd>
                </div>
              </dl>
              <RouterLink
                class="button"
                :to="`/projects/${projectRef}/runs/${occurrence.run.ref}`"
                >{{ $t("common.open") }}</RouterLink
              >
            </article>
            <div
              v-if="runsToken"
              ref="runSentinel"
              class="cursor-sentinel"
              aria-hidden="true"
            />
          </section>

          <form
            v-if="
              canCreate &&
              selectedSchedule.state === 'ARCHIVED' &&
              selectedSchedule.nextActions.includes('RESTORE')
            "
            class="automation-revision"
            @submit.prevent="applyRevision(selectedSchedule, 'RESTORE')"
          >
            <strong>{{ $t("eventRules.restoreSchedule") }}</strong>
            <span>{{ $t("eventRules.restoreHint") }}</span>
            <label class="field"
              >{{ $t("eventRules.copyName")
              }}<input
                v-model="copyName"
                name="copy-name"
                required
                maxlength="160"
            /></label>
            <button
              type="submit"
              class="button"
              :disabled="!!commandBusy || !copyName.trim()"
            >
              {{ $t("eventRules.restoreSchedule") }}
            </button>
          </form>
          <div class="automation-details__actions" :aria-label="custom.actions">
            <button
              v-if="selectedCapabilities?.canEdit"
              class="button button--primary"
              type="button"
              @click="openEdit(selectedSchedule)"
            >
              <Pencil :size="16" aria-hidden="true" />{{ custom.edit }}
            </button>
            <button
              v-if="selectedCapabilities?.canPause"
              class="button"
              type="button"
              :disabled="commandBusy === selectedSchedule.ref"
              @click="runCommand(selectedSchedule.ref, 'PAUSE')"
            >
              <Pause :size="16" aria-hidden="true" />{{
                $t("automations.pause")
              }}
            </button>
            <button
              v-if="selectedCapabilities?.canEnable"
              class="button"
              type="button"
              :disabled="commandBusy === selectedSchedule.ref"
              @click="runCommand(selectedSchedule.ref, 'ENABLE')"
            >
              <Play :size="16" aria-hidden="true" />{{ $t("common.enable") }}
            </button>
            <button
              v-if="selectedCapabilities?.canArchive"
              class="button"
              type="button"
              @click="archiveScheduleRef = selectedSchedule.ref"
            >
              <Archive :size="16" aria-hidden="true" />{{ custom.archive }}
            </button>
            <button
              v-if="selectedCapabilities?.canDelete"
              class="button button--danger"
              type="button"
              @click="deleteScheduleRef = selectedSchedule.ref"
            >
              <Trash2 :size="16" aria-hidden="true" />{{ custom.delete }}
            </button>
          </div>
        </aside>
      </div>
    </AsyncState>

    <AutomationEditorDialog
      :current-user="platform.bootstrap?.currentUser"
      v-if="editorOpen"
      :draft-target-name="
        editorSchedule?.draft ? targetName(editorSchedule.draft) : undefined
      "
      :busy="editorBusy"
      :problem="editorProblem"
      :project-ref="projectRef"
      :schedule="editorSchedule"
      @change="editorProblem = undefined"
      @close="editorOpen = false"
      @submit="submitEditor"
    />
    <AutomationArchiveDialog
      v-if="archiveSchedule"
      :schedule="archiveSchedule"
      :title="custom.archiveTitle"
      :description="custom.archiveDescription"
      :cancel-label="$t('common.cancel')"
      :confirm-label="custom.archive"
      :busy="commandBusy === archiveSchedule.ref"
      @close="archiveScheduleRef = ''"
      @confirm="confirmArchive"
    />
    <AutomationArchiveDialog
      v-if="deleteCandidate"
      :schedule="deleteCandidate"
      :title="custom.deleteTitle"
      :description="custom.deleteDescription"
      :cancel-label="$t('common.cancel')"
      :confirm-label="custom.delete"
      :busy="commandBusy === deleteCandidate.ref"
      kind="DELETE"
      @close="deleteScheduleRef = ''"
      @confirm="confirmDelete"
    />
  </section>
</template>

<style scoped>
.automation-revision {
  display: grid;
  gap: 0.625rem;
  padding: 1rem;
  border: 1px solid var(--border);
  border-radius: 12px;
  margin-bottom: 1rem;
  overflow-wrap: anywhere;
}
.automation-revision .button {
  justify-self: start;
  white-space: normal;
}

.automations-workspace {
  min-height: 620px;
  overflow: hidden;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
}
.automations-workspace__toolbar {
  display: flex;
  min-height: 58px;
  align-items: center;
  gap: 8px;
  padding: 10px 14px;
  border-bottom: 1px solid var(--border);
}
.automations-workspace__toolbar select {
  min-height: var(--control-height);
}
.automations-workspace__search {
  display: flex;
  width: min(460px, 55vw);
  align-items: center;
  gap: 7px;
  padding: 0 9px;
  border: 1px solid var(--border-strong);
  border-radius: 6px;
}
.automations-workspace__search input {
  width: 100%;
  min-height: var(--control-height);
  padding: 0;
  border: 0;
  outline: 0;
}
.automations-workspace__count {
  margin-left: auto;
  color: var(--muted);
}
.automations-workspace > .problem-notice {
  margin: 10px 14px 0;
}
.automations-workspace__layout {
  display: grid;
  min-height: 540px;
  grid-template-columns: minmax(0, 1fr) minmax(340px, 28vw);
}
.automations-list {
  min-width: 0;
  max-height: 72vh;
  overflow: auto;
  container: automation-list / inline-size;
}
.automations-list__head,
.automation-row {
  display: grid;
  grid-template-columns:
    minmax(230px, 1.35fr) minmax(160px, 0.9fr)
    126px 138px minmax(110px, 0.7fr);
  gap: 12px;
  align-items: center;
}
.automations-list__head {
  position: sticky;
  z-index: 2;
  top: 0;
  min-height: 40px;
  padding: 0 14px;
  border-bottom: 1px solid var(--border);
  background: var(--panel);
  color: var(--subtle);
  font-size: 0.72rem;
  font-weight: 600;
}
.automation-row {
  width: 100%;
  min-height: 72px;
  padding: 9px 14px;
  border: 0;
  border-bottom: 1px solid var(--hairline);
  background: var(--surface);
  color: inherit;
  text-align: left;
  cursor: pointer;
}
.automation-row:hover,
.automation-row--selected {
  background: var(--accent-soft);
}
.automation-row > span {
  min-width: 0;
}
.automation-row strong,
.automation-row small {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.automation-row__identity strong,
.automation-row__schedule strong {
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  white-space: normal;
}
.automation-row__identity {
  display: flex;
  align-items: center;
  gap: 10px;
}
.automation-row__identity-copy {
  min-width: 0;
}
.automation-row small,
.automation-row__next,
.automation-row__outcome {
  color: var(--muted);
  font-size: 0.78rem;
}
.automation-row__identity small {
  display: flex;
  align-items: center;
  gap: 5px;
  margin-top: 4px;
}
.automation-row__state {
  display: grid;
  gap: 4px;
}
.automation-row__fact-label {
  display: none;
}
@container automation-list (max-width: 840px) {
  .automations-list__head {
    display: none;
  }
  .automation-row {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: 7px 14px;
    padding-block: 12px;
  }
  .automation-row__identity {
    grid-column: 1 / -1;
  }
  .automation-row__state {
    justify-items: end;
  }
  .automation-row__fact-label {
    display: block;
    color: var(--subtle);
  }
}
.automation-list-sentinel {
  display: flex;
  min-height: 52px;
  align-items: center;
  justify-content: center;
}
.automations-list__empty {
  display: grid;
  gap: 6px;
  margin: 0;
  padding: 24px 14px;
  color: var(--muted);
}
.automations-list__empty strong {
  color: var(--text);
}
.automation-details {
  max-height: 72vh;
  overflow: auto;
  padding: 16px;
  border-left: 1px solid var(--border);
}
.automation-details header,
.automation-details__history-heading,
.automation-details__revision > div,
.automation-details__run > div {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px;
}
.automation-details header {
  padding-bottom: 14px;
  border-bottom: 1px solid var(--border);
}
.automation-details header h2 {
  margin: 0;
  overflow-wrap: anywhere;
  font-size: 1.05rem;
}
.automation-details header > svg,
.automation-details__history-heading {
  color: var(--accent);
}
.automation-details__status {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 8px;
}
.automation-details__filter-note {
  margin: 10px 0 0;
  color: var(--muted);
  font-size: 0.78rem;
}
.automation-details__tabs {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 4px;
  padding: 10px 0;
  border-bottom: 1px solid var(--border);
}
.automation-details__tab {
  min-height: 36px;
  padding: 6px 8px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--muted);
  font: inherit;
  font-size: 0.78rem;
  cursor: pointer;
}
.automation-details__tab:hover,
.automation-details__tab--active {
  background: var(--accent-soft);
  color: var(--accent);
}
.automation-details__tab--active {
  font-weight: 700;
}
.automation-details dl {
  margin: 0;
}
.automation-details__technical {
  margin-top: 10px;
  color: var(--muted);
  font-size: 0.78rem;
}
.automation-details__technical summary {
  cursor: pointer;
}
.automation-details__technical dd {
  overflow-wrap: anywhere;
}
.automation-details dl div {
  display: grid;
  grid-template-columns: 112px minmax(0, 1fr);
  gap: 10px;
  padding: 10px 0;
  border-bottom: 1px solid var(--hairline);
}
.automation-details dt {
  color: var(--subtle);
  font-size: 0.76rem;
}
.automation-details dd {
  margin: 0;
  overflow-wrap: anywhere;
}
.automation-details__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  padding-top: 14px;
}
.automation-details__history {
  display: grid;
  gap: 10px;
  padding-top: 14px;
  max-height: min(520px, calc(100dvh - 280px));
  overflow: auto;
}
.automation-details__history-heading {
  justify-content: flex-start;
  align-items: center;
}
.automation-details__history-heading h3 {
  margin: 0;
  color: var(--text);
  font-size: 0.9rem;
}
.automation-details__revision,
.automation-details__run {
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: 7px;
}
.automation-details__revision p,
.automation-details__run p {
  margin: 8px 0;
  color: var(--muted);
  font-size: 0.78rem;
  overflow-wrap: anywhere;
}
.automation-details__revision dl,
.automation-details__run dl {
  margin: 8px 0;
}
.automation-details__revision dl div,
.automation-details__run dl div {
  grid-template-columns: 92px minmax(0, 1fr);
  padding: 6px 0;
}
.automation-details__current {
  padding: 3px 7px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--accent);
  font-size: 0.72rem;
}
.automation-details__loading {
  display: flex;
  min-height: 80px;
  align-items: center;
  justify-content: center;
}
.automation-details__empty {
  color: var(--muted);
}
.automations-workspace__empty {
  margin: 16px;
}
.spin {
  animation: rotate 0.8s linear infinite;
}
@keyframes rotate {
  to {
    transform: rotate(360deg);
  }
}
@media (max-width: 980px) {
  .automations-workspace__layout {
    grid-template-columns: minmax(0, 1fr) 320px;
  }
}
@media (max-width: 760px) {
  .automations-workspace {
    min-height: 0;
    overflow: visible;
    border-right: 0;
    border-left: 0;
    border-radius: 0;
  }
  .automations-workspace__toolbar {
    flex-wrap: wrap;
    padding: 10px 0;
  }
  .automations-workspace__search {
    width: 100%;
  }
  .automations-workspace__count {
    margin-left: auto;
  }
  .automations-workspace__layout {
    display: block;
    min-height: 0;
  }
  .automations-list {
    min-width: 0;
    max-height: none;
    overflow: visible;
  }
  .automation-row {
    min-height: 132px;
    padding: 12px 2px;
  }
  .automation-row__next {
    grid-column: 1 / -1;
  }
  .automation-row__outcome {
    display: none;
  }
  .automation-details {
    max-height: none;
    padding: 16px 0;
    border-top: 1px solid var(--border);
    border-left: 0;
  }
  .automation-details__actions .button {
    min-height: 44px;
  }
}
</style>
