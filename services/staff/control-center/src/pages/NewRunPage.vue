<script setup lang="ts">
import { supportViewRef } from "@/shared/api/support-context";
import IntegrationCredentialPreflightNotice from "@/shared/ui/IntegrationCredentialPreflightNotice.vue";
import VoiceTextarea from "@/shared/ui/VoiceTextarea.vue";
import PromptTargetPreview from "@/features/agents/detail/PromptTargetPreview.vue";
import type { PromptTarget } from "@/features/agents/detail/prompt-context";
import {
  Bot,
  ChevronDown,
  Files,
  FolderKanban,
  History,
  Play,
  Workflow as WorkflowIcon,
} from "@lucide/vue";
import {
  computed,
  nextTick,
  onScopeDispose,
  reactive,
  ref,
  useId,
  watch,
} from "vue";
import { useI18n } from "vue-i18n";
import { useRoute, useRouter } from "vue-router";

import {
  createArtifactPickerLoader,
  createSessionPickerLoader,
  readNewRunTarget,
} from "@/features/new-run/api";
import LaunchImageNotice from "@/features/new-run/components/LaunchImageNotice.vue";
import {
  requiresImageReview,
  useLaunchImageRefresh,
} from "@/features/new-run/launch-image";
import { loadAttachmentEligibility } from "@/features/new-run/attachment-eligibility";
import NewRunFilePicker, {
  type NewRunFilePickerLabels,
} from "@/features/new-run/components/NewRunFilePicker.vue";
import NewRunSessionPicker, {
  type NewRunSessionPickerLabels,
} from "@/features/new-run/components/NewRunSessionPicker.vue";
import NewRunNotificationChannels from "@/features/new-run/components/NewRunNotificationChannels.vue";
import {
  notificationPreferenceKey,
  notificationSelectionAtSend,
  readNotificationPreference,
  saveNotificationPreference,
} from "@/features/new-run/notification-preferences";
import NewRunSessionPolicy from "@/features/new-run/components/NewRunSessionPolicy.vue";
import { type NewRunTargetType } from "@/features/new-run/model";
import { usePlatformStore } from "@/features/platform/store";
import { useRunNotificationChannels } from "@/features/telegram-notifications/run-selection";
import { telegramSubscriptionStateMessages } from "@/features/telegram-notifications/messages";
import { useRealtimeStore } from "@/features/realtime/store";
import {
  createExecutionTargetPickerLoader,
  isEligibleAgent,
  isEligibleWorkflow,
  selectedExecutionTargetOption,
  type ExecutionTargetPickerOption,
} from "@/shared/api/execution-target-picker";
import type {
  Agent,
  Artifact,
  AttachmentSetPurpose,
  Run,
  RunAttachmentEligibility,
  Workflow,
  WorkflowInputField,
} from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { runPath } from "@/shared/routes";
import { idempotencyKey } from "@/shared/api/mutation";
import { tabOwnerKey, tabString, useTabValue } from "@/shared/lib/tab-state";
import RunModelSelector from "@/features/new-run/components/RunModelSelector.vue";
import ChatComposer from "@/shared/ui/ChatComposer.vue";
import ChatAvatar from "@/shared/ui/ChatAvatar.vue";
import AsyncState from "@/shared/ui/AsyncState.vue";
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import AttachmentComposer from "@/shared/ui/AttachmentComposer.vue";
import {
  folderRunTitle,
  messageWithFolder,
} from "@/shared/ui/attachment-folder";
import type {
  AttachmentComposerHandle,
  AttachmentComposerState,
  ExistingAttachmentSelection,
} from "@/shared/ui/attachment-composer";
import PageFrame from "@/shared/ui/PageFrame.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";

const supportReadOnly = Boolean(supportViewRef());
const platform = usePlatformStore();
const realtime = useRealtimeStore();
const route = useRoute();
const router = useRouter();
const { locale, t } = useI18n();
const fieldNamePrefix = `new-run-${useId()}`;

const projectRef = computed(() => String(route.params.projectRef));
const project = computed(() => platform.projects[projectRef.value]);
const chatLaunch = computed(() => route.query.chat === "1");
const chatTargetLoading = ref(false);
const chatTargetFailure = ref<"missing" | "access" | "ineligible">("missing");
const chatTargetProblem = ref<AppProblem>();
const chatTargetSpecified = computed(
  () =>
    (route.query.targetType === "AGENT" ||
      route.query.targetType === "WORKFLOW") &&
    typeof route.query.targetRef === "string" &&
    Boolean(route.query.targetRef.trim()),
);
const launchOwner = () => {
  const bootstrap = platform.bootstrap;
  const user = bootstrap?.currentUser;
  return tabOwnerKey(bootstrap?.organizationRef, user?.ref);
};
const launchContext = () =>
  JSON.stringify([
    projectRef.value,
    route.query.targetType,
    route.query.targetRef,
    chatLaunch.value,
  ]);
const sessionMode = ref<"NEW" | "CONTINUE">("NEW");
const selectedSession = ref<Run>();
// Новый запуск сохраняет прежний ключ, по которому чат передаёт черновик.
// Текст и ключ повтора продолжения восстанавливаем только для выбранного запуска.
const draftContext = () =>
  sessionMode.value === "NEW"
    ? launchContext()
    : JSON.stringify([
        launchContext(),
        sessionMode.value,
        selectedSession.value?.sessionRef,
        selectedSession.value?.ref,
      ]);
const draftTask = useTabValue(
  launchOwner,
  draftContext,
  "launch-task",
  "",
  tabString,
);
const draftTitle = useTabValue(
  launchOwner,
  draftContext,
  "launch-title",
  "",
  tabString,
);
const launchReceipt = useTabValue(
  launchOwner,
  draftContext,
  "launch-intent",
  { input: "", key: "" },
  (value) => {
    if (
      value &&
      typeof value === "object" &&
      "input" in value &&
      "key" in value &&
      typeof value.input === "string" &&
      typeof value.key === "string"
    ) {
      return { input: value.input, key: value.key };
    }
    return { input: "", key: "" };
  },
);
const currentUserName = computed(
  () => platform.bootstrap?.currentUser.displayName ?? t("common.noData"),
);
const canLaunch = computed(
  () => !supportReadOnly && project.value?.nextActions.includes("CREATE_RUN"),
);
const notificationKeys = computed(() => {
  const user = platform.bootstrap?.currentUser.ref;
  const organization = platform.bootstrap?.organizationRef;
  if (!user || !organization || !canLaunch.value) return undefined;
  return {
    legacy: notificationPreferenceKey(organization, user, projectRef.value),
    explicit: notificationPreferenceKey(
      organization,
      user,
      projectRef.value,
      true,
    ),
  };
});
const notificationOwner = computed(() => notificationKeys.value?.legacy);
const preferredNotificationRefs = ref<string[]>();
const explicitNotificationRefs = ref<string[]>();
const {
  notificationSubscription,
  mattermostChannels,
  notificationStatus,
  notificationChannels: availableNotificationChannels,
  explicitPersonalSelection,
  notificationBase,
  notificationBaseOnly,
  refreshNotificationChannel,
} = useRunNotificationChannels(
  () => notificationOwner.value,
  () => projectRef.value,
);
watch(
  notificationOwner,
  (owner) => {
    preferredNotificationRefs.value = owner
      ? readNotificationPreference(owner)
      : undefined;
    explicitNotificationRefs.value = notificationKeys.value
      ? readNotificationPreference(notificationKeys.value.explicit)
      : undefined;
  },
  { immediate: true },
);

const savedNotificationChoiceUnavailable = computed(
  () =>
    explicitNotificationRefs.value !== undefined &&
    !explicitPersonalSelection.value,
);
const notificationChannels = computed(() =>
  savedNotificationChoiceUnavailable.value
    ? undefined
    : availableNotificationChannels.value,
);
const selectedNotificationRefs = computed(() => {
  const channels = notificationChannels.value ?? [];
  const personalRefs = [
    notificationSubscription.value?.personalLaunchChannel?.ref,
    mattermostChannels.value.PERSONAL?.ref,
  ];
  const preferred = preferredNotificationRefs.value;
  const explicit = explicitPersonalSelection.value
    ? explicitNotificationRefs.value
    : undefined;
  return channels
    .filter(({ ref }) =>
      explicit
        ? explicit.includes(ref)
        : personalRefs.includes(ref) || !preferred || preferred.includes(ref),
    )
    .map(({ ref }) => ref);
});
function selectNotificationChannels(refs: string[]): void {
  const keys = notificationKeys.value;
  if (!keys || !notificationChannels.value) return;
  const selected = notificationChannels.value
    .filter(({ ref }) => refs.includes(ref))
    .map(({ ref }) => ref);
  if (explicitPersonalSelection.value) {
    explicitNotificationRefs.value = selected;
    saveNotificationPreference(keys.explicit, selected);
  } else {
    preferredNotificationRefs.value = selected;
    saveNotificationPreference(keys.legacy, selected);
  }
}
const notificationSummary = computed(() => {
  if (notificationChannels.value) {
    const labels = notificationChannels.value
      .filter(({ ref }) => selectedNotificationRefs.value.includes(ref))
      .map(({ label }) => label);
    return labels.length
      ? t("runs.newRun.controlCenterAndChannels", {
          channels: labels.join(", "),
          base: notificationBase.value,
        })
      : notificationBaseOnly.value;
  }
  if (notificationStatus.value === "LOADING") return t("common.loading");
  if (savedNotificationChoiceUnavailable.value)
    return t("runs.newRun.savedNotificationChoiceUnavailable");
  if (notificationStatus.value === "UNAVAILABLE")
    return t("runs.newRun.projectNotificationSettings");
  if (!notificationSubscription.value?.canManage)
    return t("runs.newRun.projectNotificationSettings");
  return notificationSubscription.value.subscription?.state === "ACTIVE"
    ? t("runs.newRun.controlCenterAndChannels", {
        channels: t("runs.newRun.telegramChannel"),
        base: notificationBase.value,
      })
    : notificationBaseOnly.value;
});
const notificationDetail = computed(() => {
  if (
    !notificationSubscription.value?.canManage ||
    notificationChannels.value?.length
  )
    return undefined;
  const state = notificationSubscription.value.subscription?.state;
  if (state === "ACTIVE") return t("runs.newRun.projectTelegramEnabled");
  return t(
    state
      ? telegramSubscriptionStateMessages[state]
      : "telegramNotifications.absent",
  );
});
const canManageNotifications = computed(
  () =>
    notificationSubscription.value?.canManage ??
    project.value?.nextActions.includes("EDIT") ??
    false,
);
const busy = ref(false);
const problem = ref<AppProblem>();
const selectedArtifactItems = ref<Artifact[]>([]);
const attachmentComposer = ref<AttachmentComposerHandle>();
const attachmentHeading = ref<HTMLElement>();
const chatMessageField = ref<{ focus: () => void }>();
const attachmentState = ref<AttachmentComposerState>({
  count: 0,
  uploadedCount: 0,
  totalBytes: 0,
  busy: false,
  hasErrors: false,
  overLimit: false,
  ready: true,
});
const filePickerOpen = ref(false);
const sessionPickerOpen = ref(false);
const selectedTargetValue = ref<Agent | Workflow>();
const form = reactive({
  targetType: "WORKFLOW" as NewRunTargetType,
  targetRef: "",
  get title() {
    return draftTitle.value;
  },
  set title(value: string) {
    draftTitle.value = value;
  },
  get task() {
    return draftTask.value;
  },
  set task(value: string) {
    draftTask.value = value;
  },
  sessionRef: "",
});
const workflowDraft = useTabValue<Record<string, string | number | boolean>>(
  launchOwner,
  () =>
    JSON.stringify([
      projectRef.value,
      form.targetRef,
      selectedTargetValue.value?.version,
    ]),
  "workflow-input",
  {},
  (value) => {
    if (!value || typeof value !== "object" || Array.isArray(value)) return {};
    return Object.fromEntries(
      Object.entries(value).filter(
        ([, field]) =>
          typeof field === "string" ||
          typeof field === "boolean" ||
          (typeof field === "number" && Number.isFinite(field)),
      ),
    );
  },
);
function updateWorkflowValue(
  key: string,
  value: string | number | boolean,
): void {
  workflowDraft.value = { ...workflowDraft.value, [key]: value };
}
function workflowValue(key: string): string | number | undefined {
  const value = Object.hasOwn(workflowDraft.value, key)
    ? workflowDraft.value[key]
    : undefined;
  return typeof value === "boolean" ? undefined : value;
}
function workflowBoolean(key: string): boolean {
  return (
    Object.hasOwn(workflowDraft.value, key) && workflowDraft.value[key] === true
  );
}
function updateWorkflowInput(field: WorkflowInputField, event: Event): void {
  const element = event.target as HTMLInputElement;
  const value =
    field.valueType === "NUMBER" && element.value
      ? element.valueAsNumber
      : element.value;
  updateWorkflowValue(
    field.key,
    typeof value === "number" && !Number.isFinite(value) ? "" : value,
  );
}
const continuationPreviewTarget = ref<PromptTarget>();
const continuationPreview = ref<{ refresh: () => Promise<void> }>();
const continuationPreviewBusy = ref(false);
const continuationPreviewRequested = ref(false);
const continuationPreviewChecked = ref(false);
const continuationPreviewStale = computed(
  () =>
    sessionMode.value === "CONTINUE" &&
    continuationPreviewRequested.value &&
    !continuationPreviewChecked.value,
);
function isContinuationMode(): boolean {
  return sessionMode.value === "CONTINUE";
}
const continuationPreviewIdentity = computed(() =>
  JSON.stringify({
    project: projectRef.value,
    mode: sessionMode.value,
    run: selectedSession.value?.ref,
    session: selectedSession.value?.sessionRef,
    task: form.task,
    target: [
      form.targetType,
      form.targetRef,
      selectedTargetValue.value?.version,
    ],
    attachments: attachmentState.value,
    selected: selectedArtifactItems.value.map((item) => item.ref),
  }),
);
watch(
  continuationPreviewIdentity,
  () => {
    continuationPreviewTarget.value = undefined;
    continuationPreviewChecked.value = false;
  },
  { flush: "sync" },
);
async function previewContinuation(): Promise<void> {
  const selected = selectedSession.value;
  if (
    !selected ||
    sessionMode.value !== "CONTINUE" ||
    !canSubmit.value ||
    busy.value ||
    continuationPreviewBusy.value
  )
    return;
  continuationPreviewBusy.value = true;
  continuationPreviewRequested.value = true;
  problem.value = undefined;
  try {
    const task = form.task.trim();
    const attachmentSetRef = await attachmentComposer.value?.finalize();
    if (
      selectedSession.value !== selected ||
      !isContinuationMode() ||
      form.task.trim() !== task
    )
      return;
    continuationPreviewTarget.value = {
      projectRef: projectRef.value,
      targetKind: "SESSION_CONTINUATION",
      targetRef: selected.sessionRef,
      context: { task, ...(attachmentSetRef ? { attachmentSetRef } : {}) },
    };
    await nextTick();
    await continuationPreview.value?.refresh();
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    continuationPreviewBusy.value = false;
  }
}

const targetLoader = computed(() =>
  createExecutionTargetPickerLoader(projectRef.value, form.targetType),
);
const selectedTarget = computed(() => selectedTargetValue.value);
const selectedTargetOption = computed(() =>
  selectedExecutionTargetOption(form.targetType, selectedTarget.value),
);
const selectedWorkflow = computed(() =>
  form.targetType === "WORKFLOW"
    ? (selectedTarget.value as Workflow | undefined)
    : undefined,
);
const chatDescription = computed(() =>
  [project.value?.name, selectedTarget.value?.purpose.trim()]
    .filter(Boolean)
    .join(" · "),
);
const chatTargetImage = computed(() => {
  if (selectedWorkflow.value) return selectedWorkflow.value.iconContentPath;
  const avatar = (selectedTarget.value as Agent | undefined)?.avatar;
  return avatar?.source === "ARTIFACT" ? avatar.contentPath : undefined;
});
const coordinatorName = computed(() => {
  const agent =
    platform.agents[selectedWorkflow.value?.coordinatorAgentRef ?? ""];
  return agent?.projectRef === projectRef.value ? agent.name : undefined;
});
const attachmentSelections = computed<ExistingAttachmentSelection[]>(() =>
  selectedArtifactItems.value.map((artifact) => ({
    artifact,
    scanState: artifact.scanState,
    ref: artifact.ref,
    name: artifact.fileName,
    mediaType: artifact.mediaType,
    size: artifact.sizeBytes,
  })),
);
const attachmentPurpose = computed<AttachmentSetPurpose>(() => {
  if (sessionMode.value === "CONTINUE") return "SESSION_TURN";
  return form.targetType === "WORKFLOW" ? "WORKFLOW_INPUT" : "RUN_INPUT";
});
const inputContext = () =>
  JSON.stringify([draftContext(), form.targetType, form.targetRef]);
const modelChoice = useTabValue(
  launchOwner,
  inputContext,
  "launch-model-choice",
  "",
  tabString,
);
const attachmentEligibility = ref<RunAttachmentEligibility>();
const attachmentEligibilityBusy = ref(false);
const attachmentEligibilityProblem = ref<AppProblem>();
const attachmentEligibilityReload = ref(0);
const imageReviewRequired = computed(() => requiresImageReview(problem.value));
let imageContextVersion = 0;
watch(
  [
    launchOwner,
    launchContext,
    canLaunch,
    () => form.targetType,
    () => form.targetRef,
    sessionMode,
    () => selectedSession.value?.ref,
  ],
  () => {
    imageContextVersion++;
    if (imageReviewRequired.value) problem.value = undefined;
  },
  { flush: "sync" },
);
useLaunchImageRefresh(
  () =>
    imageReviewRequired.value && canLaunch.value && launchOwner()
      ? projectRef.value
      : undefined,
  () => form.targetRef,
  () => attachmentEligibilityReload.value++,
);
const targetSupportsFiles = computed(
  () => attachmentEligibility.value?.eligible === true,
);
const folderTask = computed(() =>
  chatLaunch.value &&
  canLaunch.value &&
  targetSupportsFiles.value &&
  form.targetType === "AGENT" &&
  sessionMode.value === "NEW" &&
  form.targetRef === route.query.targetRef &&
  selectedTarget.value?.ref === form.targetRef
    ? form.task
    : undefined,
);
const attachmentEligibilityMessage = computed(() => {
  if (!selectedTarget.value) return t("runs.chooseTargetBeforeFiles");
  if (sessionMode.value === "CONTINUE" && !selectedSession.value)
    return t("runs.chooseSession");
  if (attachmentEligibilityBusy.value) return t("common.loading");
  if (attachmentEligibility.value && !targetSupportsFiles.value) {
    return t(
      `runs.attachmentEligibility.${attachmentEligibility.value.reason}`,
    );
  }
  return t("runs.inputFilesHint");
});
watch(
  () =>
    [
      projectRef.value,
      form.targetType,
      form.targetRef,
      selectedTarget.value?.version,
      sessionMode.value,
      selectedSession.value?.ref,
      attachmentEligibilityReload.value,
      canLaunch.value,
    ] as const,
  async ([project, targetType, targetRef, , mode, runRef], _, onCleanup) => {
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    attachmentEligibility.value = undefined;
    attachmentEligibilityProblem.value = undefined;
    attachmentEligibilityBusy.value = false;
    if (
      !launchOwner() ||
      !canLaunch.value ||
      !targetRef ||
      selectedTarget.value?.ref !== targetRef ||
      selectedTarget.value.projectRef !== project ||
      (mode === "CONTINUE" && !runRef)
    )
      return;
    attachmentEligibilityBusy.value = true;
    try {
      const result = await loadAttachmentEligibility(
        {
          projectRef: project,
          targetType,
          targetRef,
          ...(mode === "CONTINUE" ? { runRef } : {}),
        },
        controller.signal,
      );
      if (!controller.signal.aborted) attachmentEligibility.value = result;
    } catch (error) {
      if (!controller.signal.aborted)
        attachmentEligibilityProblem.value = asProblem(error);
    } finally {
      if (!controller.signal.aborted) attachmentEligibilityBusy.value = false;
    }
  },
  { immediate: true, flush: "sync" },
);
const workflowInputValid = computed(() => {
  if (sessionMode.value !== "NEW") return true;
  for (const field of selectedWorkflow.value?.inputFields ?? []) {
    if (!field.required || field.valueType === "BOOLEAN") continue;
    const value = workflowValue(field.key);
    if (value === undefined || String(value).trim() === "") return false;
  }
  return true;
});
const canSubmit = computed(
  () =>
    Boolean(canLaunch.value) &&
    (!modelChoice.value ||
      attachmentEligibility.value?.modelChoices?.some(
        (item) => item.ref === modelChoice.value,
      ) === true) &&
    !savedNotificationChoiceUnavailable.value &&
    realtime.platformState.state === "live" &&
    Boolean(selectedTarget.value) &&
    Boolean(form.task.trim()) &&
    workflowInputValid.value &&
    attachmentState.value.ready &&
    (attachmentState.value.count === 0 || targetSupportsFiles.value) &&
    (sessionMode.value === "NEW" || Boolean(form.sessionRef)),
);
const artifactLoader = computed(() =>
  createArtifactPickerLoader(projectRef.value),
);
const sessionLoader = computed(() =>
  createSessionPickerLoader({
    projectRef: projectRef.value,
    targetRef: form.targetRef,
    targetType: form.targetType,
  }),
);

function text(key: string, values?: Record<string, unknown>): string {
  return values ? t(key, values) : t(key);
}

const sessionPolicyLabels = computed(() => ({
  legend: text("runs.sessionPolicy"),
  newTitle: text("runs.newSession"),
  newDescription: text("runs.newRun.session.newDescription"),
  continueTitle: text("runs.continueSession"),
  continueDescription: text("runs.newRun.session.continueDescription"),
}));
const filePickerLabels = computed<NewRunFilePickerLabels>(() => ({
  title: text("runs.newRun.files.pickerTitle"),
  subtitle: text("runs.newRun.files.pickerSubtitle", {
    project: project.value?.name ?? "",
  }),
  close: text("common.close"),
  cancel: text("common.cancel"),
  confirm: text("runs.newRun.files.confirm"),
  selected: text("common.selected"),
  selectionEmpty: text("runs.newRun.files.selectionEmpty"),
  selectedCount: (count) => text("runs.newRun.files.selectedCount", { count }),
  remove: (name) => text("runs.newRun.files.remove", { name }),
  viewMode: text("runs.newRun.files.viewMode"),
  listView: text("runs.newRun.files.listView"),
  gridView: text("runs.newRun.files.gridView"),
  unavailable: text("runs.newRun.files.unavailable"),
  revision: (revision) => text("common.version", { version: revision }),
  scanStates: {
    PENDING: text("states.PENDING"),
    SCANNING: text("states.SCANNING"),
    CLEAN: text("states.CLEAN"),
    NOT_SCANNED: text("states.NOT_SCANNED"),
    QUARANTINED: text("states.QUARANTINED"),
    FAILED: text("states.FAILED"),
  },
  picker: {
    label: text("runs.newRun.files.pickerLabel"),
    searchPlaceholder: text("runs.newRun.files.searchPlaceholder"),
    loading: text("runs.newRun.files.loading"),
    loadingMore: text("runs.newRun.files.loadingMore"),
    empty: text("runs.newRun.files.empty"),
    error: text("runs.newRun.files.error"),
    retry: text("common.retry"),
  },
}));
const sessionPickerLabels = computed<NewRunSessionPickerLabels>(() => ({
  title: text("runs.newRun.session.pickerTitle"),
  subtitle: text("runs.newRun.session.pickerSubtitle"),
  close: text("common.close"),
  states: {
    QUEUED: text("states.QUEUED"),
    RUNNING: text("states.RUNNING"),
    WAITING_HUMAN: text("states.WAITING_HUMAN"),
    CANCELLING: text("states.CANCELLING"),
    SUCCEEDED: text("states.SUCCEEDED"),
    FAILED: text("states.FAILED"),
    CANCELLED: text("states.CANCELLED"),
  },
  picker: {
    label: text("runs.newRun.session.pickerLabel"),
    searchPlaceholder: text("runs.newRun.session.searchPlaceholder"),
    loading: text("runs.newRun.session.loading"),
    loadingMore: text("runs.newRun.session.loadingMore"),
    empty: text("runs.newRun.session.empty"),
    error: text("runs.newRun.session.error"),
    retry: text("common.retry"),
  },
}));

function clearInputFiles(): void {
  selectedArtifactItems.value = [];
  attachmentComposer.value?.clear();
  filePickerOpen.value = false;
}

// Для другой цели создаётся отдельный загрузчик с ключом черновика.
// При размонтировании он очищает локальные данные, сохраняя ссылки во вкладке.
function detachInputFiles(): void {
  selectedArtifactItems.value = [];
  filePickerOpen.value = false;
}
watch(inputContext, detachInputFiles, { flush: "sync" });

async function removeUnavailableInputFiles(): Promise<void> {
  clearInputFiles();
  await nextTick();
  if (chatLaunch.value) chatMessageField.value?.focus();
  else attachmentHeading.value?.focus();
}

function resetTargetContext(): void {
  detachInputFiles();
  selectedSession.value = undefined;
  sessionMode.value = "NEW";
  form.sessionRef = "";
  sessionPickerOpen.value = false;
}

function resetProjectForm(): void {
  form.targetType = "WORKFLOW";
  form.targetRef = "";
  selectedTargetValue.value = undefined;
  resetTargetContext();
}

function selectTargetType(targetType: NewRunTargetType): void {
  if (form.targetType === targetType) return;
  form.targetType = targetType;
  form.targetRef = "";
  selectedTargetValue.value = undefined;
}

function selectTarget(option: ExecutionTargetPickerOption): void {
  if (
    option.targetType !== form.targetType ||
    option.target.projectRef !== projectRef.value
  )
    return;
  selectedTargetValue.value = option.target;
  form.targetRef = option.ref;
}

function updateTargetRef(value: string | null | readonly string[]): void {
  const ref = typeof value === "string" ? value : "";
  form.targetRef = ref;
  if (selectedTargetValue.value?.ref !== ref)
    selectedTargetValue.value = undefined;
}

function setSessionMode(mode: "NEW" | "CONTINUE"): void {
  sessionMode.value = mode;
  if (mode === "NEW") {
    selectedSession.value = undefined;
    form.sessionRef = "";
    sessionPickerOpen.value = false;
    return;
  }
  sessionPickerOpen.value = true;
}

function selectSession(run: Run): void {
  selectedSession.value = run;
  form.sessionRef = run.sessionRef;
  sessionPickerOpen.value = false;
}

function clearSession(): void {
  selectedSession.value = undefined;
  form.sessionRef = "";
}

function confirmArtifacts(artifacts: Artifact[]): void {
  selectedArtifactItems.value = artifacts;
  filePickerOpen.value = false;
}

function detachSelectedArtifact(reference: string): void {
  selectedArtifactItems.value = selectedArtifactItems.value.filter(
    (artifact) => artifact.ref !== reference,
  );
}

function inputComponentType(field: WorkflowInputField): string {
  if (field.valueType === "NUMBER") return "number";
  if (field.valueType === "DATE") return "date";
  return "text";
}

function workflowInput(): Record<string, string | number | boolean> {
  const result: Record<string, string | number | boolean> = {};
  for (const field of selectedWorkflow.value?.inputFields ?? []) {
    if (field.valueType === "BOOLEAN") {
      result[field.key] = workflowBoolean(field.key);
      continue;
    }
    const value = workflowValue(field.key);
    if (value !== undefined && value !== "") result[field.key] = value;
  }
  return result;
}

async function submit(): Promise<void> {
  if (
    !canSubmit.value ||
    continuationPreviewStale.value ||
    busy.value ||
    !selectedTarget.value
  )
    return;
  const generation = loadGeneration;
  const imageContext = imageContextVersion;
  const modelChoiceRef = modelChoice.value;
  const anchor = launchContext();
  const draft = draftContext();
  const owner = launchOwner();
  const samePage = () =>
    generation === loadGeneration &&
    anchor === launchContext() &&
    !!owner &&
    owner === launchOwner();
  const current = () => samePage() && draft === draftContext();
  const exactProject = projectRef.value;
  const targetType = form.targetType;
  const targetRef = form.targetRef;
  const title = form.title.trim();
  const authorText = form.task.trim();
  const folderMap = attachmentState.value.folderMap;
  const task = messageWithFolder(authorText, folderMap);
  if (
    folderMap &&
    (folderTask.value === undefined || Array.from(task).length > 32768)
  )
    return;
  const expectedWorkflowRevisionRef =
    selectedWorkflow.value?.publishedRevisionRef;
  const input = selectedWorkflow.value ? workflowInput() : undefined;
  const session =
    sessionMode.value === "CONTINUE" ? selectedSession.value : undefined;
  busy.value = true;
  problem.value = undefined;
  try {
    const requestedNotifications = notificationChannels.value
      ? {
          channelRefs: selectedNotificationRefs.value,
          ...(explicitPersonalSelection.value
            ? { explicitPersonal: true }
            : {}),
        }
      : undefined;
    const attachmentSetRef =
      await attachmentComposer.value?.finalize(folderMap);
    if (
      !current() ||
      !canLaunch.value ||
      folderMap !== attachmentState.value.folderMap ||
      (folderMap &&
        (!attachmentSetRef ||
          folderTask.value?.trim() !== authorText ||
          imageContext !== imageContextVersion)) ||
      (attachmentSetRef && !targetSupportsFiles.value) ||
      savedNotificationChoiceUnavailable.value ||
      modelChoiceRef !== modelChoice.value ||
      targetRef !== form.targetRef ||
      targetType !== form.targetType
    )
      return;
    const notificationSelection = notificationSelectionAtSend(
      requestedNotifications,
      selectedNotificationRefs.value,
    );
    const attachmentsAndNotifications = {
      ...(modelChoiceRef ? { modelChoiceRef } : {}),
      ...(attachmentSetRef ? { attachmentSetRef } : {}),
      ...(notificationSelection ? { notificationSelection } : {}),
    };
    const submission = {
      projectRef: exactProject,
      targetRef,
      targetType,
      title: title || (folderMap ? folderRunTitle(authorText) : ""),
      task,
      ...(expectedWorkflowRevisionRef ? { expectedWorkflowRevisionRef } : {}),
      ...(input ? { input } : {}),
      ...attachmentsAndNotifications,
    };
    const fingerprint = JSON.stringify([session?.ref, submission]);
    if (launchReceipt.value.input !== fingerprint || !launchReceipt.value.key)
      launchReceipt.value = { input: fingerprint, key: idempotencyKey() };
    const key = launchReceipt.value.key;
    const run = session
      ? await platform.continueSession(
          session.sessionRef,
          {
            runRef: session.ref,
            task,
            ...attachmentsAndNotifications,
          },
          key,
        )
      : await platform.launch(submission, key);
    if (!current()) return;
    clearInputFiles();
    if (
      imageContext === imageContextVersion &&
      modelChoice.value === modelChoiceRef
    )
      modelChoice.value = "";
    launchReceipt.value = { input: "", key: "" };
    if (form.title.trim() === title) form.title = "";
    if (form.task.trim() === authorText) form.task = "";
    if (input && JSON.stringify(workflowInput()) === JSON.stringify(input))
      workflowDraft.value = {};
    await router.push({
      path: runPath(run.ref, exactProject),
      query: chatLaunch.value ? { chat: "1" } : {},
    });
  } catch (error) {
    if (current()) {
      const failure = asProblem(error);
      if (modelChoiceRef && failure.status === 409)
        attachmentEligibilityReload.value++;
      if (!requiresImageReview(failure) || imageContext === imageContextVersion)
        problem.value = failure;
    }
  } finally {
    if (samePage()) busy.value = false;
  }
}

let loadGeneration = 0;
let targetRead: AbortController | undefined;
onScopeDispose(() => {
  loadGeneration++;
  targetRead?.abort();
});
async function load(): Promise<void> {
  const generation = ++loadGeneration;
  targetRead?.abort();
  const controller = new AbortController();
  targetRead = controller;
  const owner = launchOwner();
  const requestedProject = projectRef.value;
  const requestedType = route.query.targetType;
  const requestedRef = route.query.targetRef;
  const chat = chatLaunch.value;
  const targetSpecified = chatTargetSpecified.value;
  const current = () =>
    generation === loadGeneration &&
    !controller.signal.aborted &&
    owner === launchOwner();
  chatTargetLoading.value = chat;
  chatTargetFailure.value = "missing";
  chatTargetProblem.value = undefined;
  busy.value = false;
  problem.value = undefined;
  resetProjectForm();
  if (!owner) return;
  try {
    await platform.loadProject(requestedProject);
    if (!current() || !canLaunch.value) return;
    if (requestedType === "AGENT" || requestedType === "WORKFLOW")
      form.targetType = requestedType;
    if (typeof requestedRef !== "string" || (chat && !targetSpecified)) return;
    const type = form.targetType;
    const target = await readNewRunTarget(
      type,
      requestedRef,
      controller.signal,
    );
    if (!current()) return;
    if (target.ref !== requestedRef || target.projectRef !== requestedProject) {
      chatTargetFailure.value = "access";
      return;
    }
    if (
      !(type === "AGENT"
        ? isEligibleAgent(target as Agent)
        : isEligibleWorkflow(target as Workflow)) ||
      (chat &&
        type === "WORKFLOW" &&
        (!("publishedRevisionRef" in target) ||
          !target.publishedRevisionRef ||
          target.revisionRef !== target.publishedRevisionRef))
    ) {
      chatTargetFailure.value = "ineligible";
      return;
    }
    selectedTargetValue.value = target;
    form.targetRef = target.ref;
    resetTargetContext();
  } catch (error) {
    if (!current() || !chat) return;
    const failure = asProblem(error);
    chatTargetFailure.value = "access";
    if (failure.kind !== "not-found" && failure.kind !== "forbidden")
      chatTargetProblem.value = failure;
  } finally {
    if (current()) chatTargetLoading.value = false;
  }
}

watch(
  () => [form.targetType, form.targetRef],
  () => resetTargetContext(),
);
watch(
  [projectRef, () => selectedWorkflow.value?.coordinatorAgentRef],
  ([project, agentRef]) => {
    if (agentRef && platform.agents[agentRef]?.projectRef !== project)
      void platform.loadAgent(agentRef);
  },
);
watch(
  [
    launchOwner,
    projectRef,
    chatLaunch,
    () => route.query.targetType,
    () => route.query.targetRef,
  ],
  () => {
    void load();
  },
  { immediate: true },
);
watch(
  () => sessionPickerOpen.value,
  async (open) => {
    if (open) return;
    await nextTick();
    document
      .querySelector<HTMLElement>("#new-run-session-picker-trigger")
      ?.focus();
  },
);
</script>

<template>
  <PageFrame
    :class="{ 'new-run-chat': chatLaunch }"
    :title="
      chatLaunch ? (selectedTarget?.name ?? $t('runs.new')) : $t('runs.new')
    "
    :subtitle="chatLaunch ? chatDescription : $t('runs.newRun.subtitle')"
  >
    <template v-if="chatLaunch && selectedTarget" #avatar>
      <ChatAvatar
        class="new-run-chat__avatar"
        :kind="selectedWorkflow ? 'workflow' : 'agent'"
        :entity-ref="selectedTarget.ref"
        :name="selectedTarget.name"
        :image-url="chatTargetImage"
      />
    </template>
    <AsyncState
      :loading="(platform.loading.project && !project) || chatTargetLoading"
      :problem="project ? undefined : platform.problems.project"
      @retry="load"
    >
      <section
        v-if="canLaunch && chatLaunch && !selectedTarget"
        class="empty-state"
      >
        <h2>{{ $t("runs.newRun.chatTargetUnavailable") }}</h2>
        <ProblemNotice
          v-if="chatTargetProblem"
          :problem="chatTargetProblem"
          compact
        />
        <p v-else role="status">
          {{ $t(`runs.newRun.chatTargetFailure.${chatTargetFailure}`) }}
        </p>
        <div class="launch-summary__actions">
          <button
            v-if="chatTargetSpecified"
            class="button button--ghost"
            type="button"
            @click="load"
          >
            {{ $t("common.refresh") }}
          </button>
          <RouterLink
            class="button"
            :to="{ name: 'new-run', params: { projectRef } }"
          >
            {{ $t("runs.chooseTarget") }}
          </RouterLink>
        </div>
      </section>
      <form
        v-else-if="canLaunch"
        class="new-run-layout"
        :class="{
          'new-run-layout--chat': chatLaunch,
          'new-run-layout--workflow': chatLaunch && selectedWorkflow,
        }"
        @submit.prevent="submit"
      >
        <div class="new-run-body">
          <div class="new-run-main">
            <div
              v-if="!chatLaunch"
              class="project-context"
              role="group"
              :aria-label="$t('runs.newRun.projectContextLabel')"
            >
              <FolderKanban :size="18" aria-hidden="true" />
              <span class="project-context__name">
                {{ $t("app.project") }}:
                <strong>{{ project?.name }}</strong>
              </span>
              <span class="project-context__hint">
                {{ $t("runs.newRun.projectContextPreserved") }}
              </span>
              <RouterLink class="project-context__change" to="/projects">
                {{ $t("runs.newRun.changeProject") }}
              </RouterLink>
            </div>

            <section
              v-if="!chatLaunch"
              class="panel new-run-section"
              aria-labelledby="new-run-target-title"
            >
              <header class="section-heading section-heading--split">
                <div>
                  <h2 id="new-run-target-title">{{ $t("runs.targetType") }}</h2>
                  <p>{{ $t("runs.newRun.targetHint") }}</p>
                </div>
                <fieldset class="target-type-switch">
                  <legend class="sr-only">
                    {{ $t("runs.newRun.targetTypeLabel") }}
                  </legend>
                  <label>
                    <input
                      type="radio"
                      name="new-run-target-type"
                      value="AGENT"
                      :checked="form.targetType === 'AGENT'"
                      @change="selectTargetType('AGENT')"
                    />
                    <Bot :size="16" aria-hidden="true" />
                    <span>{{ $t("runs.agent") }}</span>
                  </label>
                  <label>
                    <input
                      type="radio"
                      name="new-run-target-type"
                      value="WORKFLOW"
                      :checked="form.targetType === 'WORKFLOW'"
                      @change="selectTargetType('WORKFLOW')"
                    />
                    <WorkflowIcon :size="16" aria-hidden="true" />
                    <span>{{ $t("runs.workflow") }}</span>
                  </label>
                </fieldset>
              </header>

              <div class="form-grid">
                <div class="field field--wide">
                  <span>{{ $t("common.target") }}</span>
                  <AsyncEntityPicker
                    :key="`${projectRef}:${form.targetType}`"
                    :model-value="form.targetRef"
                    :load-page="targetLoader"
                    :selected="selectedTargetOption"
                    :trigger-label="$t('common.target')"
                    :placeholder="$t('runs.chooseTarget')"
                    :search-placeholder="$t('runs.chooseTarget')"
                    @update:model-value="updateTargetRef"
                    @select="selectTarget"
                  />
                  <small v-if="selectedWorkflow">
                    {{
                      $t("common.version", {
                        version: selectedWorkflow.version,
                      })
                    }}
                    · {{ $t("workflows.coordinator") }}:
                    {{ coordinatorName ?? $t("common.noData") }}
                  </small>
                  <small
                    v-else-if="selectedTarget && form.targetType === 'AGENT'"
                  >
                    {{ selectedTarget.purpose }}
                  </small>
                </div>

                <label v-if="sessionMode === 'NEW'" class="field">
                  <span>
                    {{ $t("runs.runTitle") }}
                    <span class="field-optional">{{
                      $t("common.optional")
                    }}</span>
                  </span>
                  <input
                    v-model="form.title"
                    :id="`${fieldNamePrefix}-title`"
                    :name="`${fieldNamePrefix}-title`"
                    maxlength="240"
                    :placeholder="$t('runs.newRun.titlePlaceholder')"
                  />
                  <small>{{ $t("runs.newRun.titleOptionalHint") }}</small>
                </label>

                <div v-if="sessionMode === 'NEW'" class="field">
                  <span>{{ $t("runs.newRun.initiatorAndSource") }}</span>
                  <div class="run-identity">
                    <span class="run-identity__avatar" aria-hidden="true">
                      {{ currentUserName.slice(0, 1).toUpperCase() }}
                    </span>
                    <strong>{{ currentUserName }}</strong>
                    <span aria-hidden="true">·</span>
                    <span>{{ $t("runs.newRun.manualSource") }}</span>
                  </div>
                  <small>{{ $t("runs.newRun.initiatorHint") }}</small>
                </div>

                <label class="field field--wide">
                  <span>
                    {{ $t("runs.task") }}
                    <span class="required-mark" aria-hidden="true">*</span>
                  </span>
                  <VoiceTextarea
                    v-model="form.task"
                    required
                    maxlength="32768"
                    rows="4"
                    :placeholder="$t('runs.newRun.taskPlaceholder')"
                  />
                  <small>{{ $t("runs.newRun.taskHint") }}</small>
                </label>
              </div>
            </section>

            <section
              v-if="
                sessionMode === 'NEW' && selectedWorkflow?.inputFields.length
              "
              class="panel new-run-section form-grid"
              aria-labelledby="new-run-workflow-input-title"
            >
              <header class="section-heading field--wide">
                <h2 id="new-run-workflow-input-title">
                  <Play v-if="chatLaunch" :size="17" aria-hidden="true" />
                  {{
                    $t(
                      chatLaunch
                        ? "runs.newRun.processRecipe"
                        : "runs.workflowInput",
                    )
                  }}
                </h2>
                <p v-if="!chatLaunch">{{ $t("runs.workflowInputHint") }}</p>
              </header>
              <template
                v-for="field in selectedWorkflow.inputFields"
                :key="field.key"
              >
                <label
                  v-if="field.valueType === 'LONG_TEXT'"
                  class="field field--wide"
                >
                  <span
                    >{{ field.label
                    }}<span
                      v-if="field.required"
                      aria-hidden="true"
                      class="required-mark"
                    >
                      *</span
                    ></span
                  >
                  <VoiceTextarea
                    :model-value="workflowValue(field.key)"
                    @update:model-value="updateWorkflowValue(field.key, $event)"
                    :name="`${fieldNamePrefix}-workflow-${field.key}`"
                    :required="field.required"
                    maxlength="32768"
                    :aria-describedby="
                      field.description ? `hint-${field.key}` : undefined
                    "
                  />
                  <small v-if="field.description" :id="`hint-${field.key}`">
                    {{ field.description }}
                  </small>
                </label>
                <label v-else-if="field.valueType === 'SELECT'" class="field">
                  <span
                    >{{ field.label
                    }}<span
                      v-if="field.required"
                      aria-hidden="true"
                      class="required-mark"
                    >
                      *</span
                    ></span
                  >
                  <select
                    :value="workflowValue(field.key)"
                    @change="updateWorkflowInput(field, $event)"
                    :name="`${fieldNamePrefix}-workflow-${field.key}`"
                    :required="field.required"
                  >
                    <option value="" :disabled="field.required">
                      {{ $t("common.noData") }}
                    </option>
                    <option
                      v-for="option in field.options"
                      :key="option"
                      :value="option"
                    >
                      {{ option }}
                    </option>
                  </select>
                  <small v-if="field.description">{{
                    field.description
                  }}</small>
                </label>
                <label
                  v-else-if="field.valueType === 'BOOLEAN'"
                  class="workflow-checkbox"
                >
                  <input
                    :checked="workflowBoolean(field.key)"
                    @change="
                      updateWorkflowValue(
                        field.key,
                        ($event.target as HTMLInputElement).checked,
                      )
                    "
                    :name="`${fieldNamePrefix}-workflow-${field.key}`"
                    type="checkbox"
                  />
                  <span>
                    <strong>{{ field.label }}</strong>
                    <small v-if="field.description">{{
                      field.description
                    }}</small>
                  </span>
                </label>
                <label v-else class="field">
                  <span
                    >{{ field.label
                    }}<span
                      v-if="field.required"
                      aria-hidden="true"
                      class="required-mark"
                    >
                      *</span
                    ></span
                  >
                  <input
                    :value="workflowValue(field.key)"
                    @input="updateWorkflowInput(field, $event)"
                    :name="`${fieldNamePrefix}-workflow-${field.key}`"
                    :type="inputComponentType(field)"
                    :step="field.valueType === 'NUMBER' ? 'any' : undefined"
                    :required="field.required"
                    :maxlength="field.valueType === 'TEXT' ? 4000 : undefined"
                  />
                  <small v-if="field.description">{{
                    field.description
                  }}</small>
                </label>
              </template>
            </section>

            <div class="new-run-two-column">
              <section
                v-if="!chatLaunch"
                class="panel new-run-section"
                aria-labelledby="new-run-session-title"
              >
                <header class="section-heading">
                  <h2 id="new-run-session-title">
                    {{ $t("runs.sessionPolicy") }}
                  </h2>
                </header>
                <NewRunSessionPolicy
                  :model-value="sessionMode"
                  :continue-disabled="!selectedTarget"
                  :labels="sessionPolicyLabels"
                  @update:model-value="setSessionMode"
                />
                <div
                  v-if="sessionMode === 'CONTINUE'"
                  class="session-selection"
                >
                  <span class="session-selection__label">{{
                    $t("runs.previousWork")
                  }}</span>
                  <button
                    id="new-run-session-picker-trigger"
                    class="entity-picker-trigger"
                    type="button"
                    aria-haspopup="dialog"
                    :aria-expanded="sessionPickerOpen"
                    @click="sessionPickerOpen = true"
                  >
                    <History :size="18" aria-hidden="true" />
                    <span>
                      <strong>
                        {{ selectedSession?.title ?? $t("runs.chooseSession") }}
                      </strong>
                    </span>
                    <ChevronDown :size="17" aria-hidden="true" />
                  </button>
                </div>
              </section>

              <RunModelSelector
                v-if="!chatLaunch"
                v-model="modelChoice"
                :choices="attachmentEligibility?.modelChoices"
                :disabled="busy || attachmentEligibilityBusy"
                :continuation="sessionMode === 'CONTINUE'"
              />
              <section
                v-if="!chatLaunch"
                class="panel new-run-section new-run-section--notifications"
                aria-labelledby="new-run-notifications-title"
              >
                <header class="section-heading">
                  <h2 id="new-run-notifications-title">
                    {{ $t("runs.notifications") }}
                  </h2>
                </header>
                <div class="new-run-notifications">
                  <NewRunNotificationChannels
                    v-if="notificationChannels?.length"
                    :channels="notificationChannels"
                    :model-value="selectedNotificationRefs"
                    :base="notificationBase"
                    :base-only="notificationBaseOnly"
                    :disabled="busy"
                    @update:model-value="selectNotificationChannels"
                  />
                  <div
                    v-else
                    class="new-run-notifications__status"
                    role="status"
                  >
                    <strong>{{ notificationSummary }}</strong>
                    <small v-if="notificationDetail">{{
                      notificationDetail
                    }}</small>
                  </div>
                  <RouterLink
                    v-if="canLaunch"
                    :to="{
                      name: 'integrations',
                      query: { section: 'communications', projectRef },
                    }"
                    target="_blank"
                    rel="noopener"
                  >
                    {{ $t("runs.newRun.configureNotifications") }}
                  </RouterLink>
                  <button
                    v-if="
                      notificationStatus !== 'LOADING' &&
                      (savedNotificationChoiceUnavailable ||
                        (notificationStatus === 'UNAVAILABLE' &&
                          canManageNotifications))
                    "
                    class="button"
                    type="button"
                    @click="refreshNotificationChannel"
                  >
                    {{ $t("vfs.refresh") }}
                  </button>
                </div>
              </section>
            </div>

            <section
              v-if="!chatLaunch"
              class="panel new-run-section"
              aria-labelledby="new-run-files-title"
            >
              <header class="section-heading section-heading--split">
                <div>
                  <h2
                    id="new-run-files-title"
                    ref="attachmentHeading"
                    tabindex="-1"
                  >
                    {{ $t("runs.inputFiles") }}
                    <span v-if="attachmentState.count" class="count-badge">{{
                      attachmentState.count
                    }}</span>
                  </h2>
                  <p v-if="!attachmentEligibilityProblem" role="status">
                    {{ attachmentEligibilityMessage }}
                  </p>
                </div>
                <button
                  v-if="targetSupportsFiles"
                  class="button"
                  type="button"
                  :disabled="busy"
                  @click="filePickerOpen = true"
                >
                  <Files :size="17" aria-hidden="true" />
                  {{ $t("runs.newRun.files.choose") }}
                </button>
                <button
                  v-else-if="attachmentState.count"
                  class="button"
                  type="button"
                  :disabled="busy"
                  @click="removeUnavailableInputFiles"
                >
                  {{ $t("runs.removeInputFiles") }}
                </button>
              </header>
              <ProblemNotice
                v-if="attachmentEligibilityProblem"
                :problem="attachmentEligibilityProblem"
                @retry="attachmentEligibilityReload++"
              />

              <AttachmentComposer
                v-show="targetSupportsFiles"
                ref="attachmentComposer"
                :key="inputContext()"
                :draft-owner="launchOwner()"
                :draft-context="inputContext()"
                :purpose="attachmentPurpose"
                :project-ref="projectRef"
                :external-selections="attachmentSelections"
                :disabled="busy || !targetSupportsFiles"
                @change="attachmentState = $event"
                @detach-external="detachSelectedArtifact"
              />
              <RouterLink
                class="files-manage-link"
                :to="`/projects/${projectRef}/files`"
              >
                {{ $t("runs.manageFiles") }}
              </RouterLink>
            </section>

            <section v-if="sessionMode === 'CONTINUE'" class="panel stack">
              <button
                v-if="!continuationPreviewTarget"
                type="button"
                class="button"
                :disabled="!canSubmit || busy || continuationPreviewBusy"
                @click="previewContinuation"
              >
                {{ $t("promptContext.continuation") }}
              </button>
              <PromptTargetPreview
                v-if="continuationPreviewTarget"
                ref="continuationPreview"
                :target="continuationPreviewTarget"
                :disabled="busy"
                @checked="continuationPreviewChecked = $event"
              />
            </section>
            <LaunchImageNotice
              v-if="imageReviewRequired"
              :project-ref="projectRef"
              :agent="
                form.targetType === 'AGENT'
                  ? (selectedTarget as Agent)
                  : undefined
              "
              :workflow-revision="selectedWorkflow?.publishedRevisionRef"
              :eligibility="attachmentEligibility"
              :checking="attachmentEligibilityBusy"
              :correlation-id="problem?.correlationId"
              @refresh="attachmentEligibilityReload++"
            />
            <ProblemNotice
              v-else-if="problem && !problem.integrationCredentialIssues.length"
              message-scope="runs.launchErrors"
              :problem="problem"
              compact
            />
            <IntegrationCredentialPreflightNotice
              v-if="problem?.integrationCredentialIssues.length"
              :issues="problem.integrationCredentialIssues"
            />
          </div>

          <component
            v-if="!chatLaunch || selectedWorkflow"
            :is="chatLaunch ? 'details' : 'aside'"
            :open="chatLaunch || undefined"
            class="panel launch-summary"
            aria-labelledby="new-run-summary-title"
          >
            <summary v-if="chatLaunch" id="new-run-summary-title">
              {{ $t("runs.launchSummary") }}
            </summary>
            <header v-else class="section-heading">
              <h2 id="new-run-summary-title">{{ $t("runs.launchSummary") }}</h2>
            </header>
            <dl>
              <div>
                <dt>{{ $t("app.project") }}</dt>
                <dd>{{ project?.name ?? $t("common.noData") }}</dd>
              </div>
              <div>
                <dt>{{ $t("common.target") }}</dt>
                <dd>{{ selectedTarget?.name ?? $t("common.noData") }}</dd>
              </div>
              <div v-if="selectedWorkflow">
                <dt>{{ $t("workflows.coordinator") }}</dt>
                <dd>{{ coordinatorName ?? $t("common.noData") }}</dd>
              </div>
              <div v-if="!chatLaunch && sessionMode === 'NEW'">
                <dt>{{ $t("runs.runTitle") }}</dt>
                <dd>
                  {{ form.title || $t("runs.newRun.titleWillBeSuggested") }}
                </dd>
              </div>
              <div v-if="chatLaunch && form.task.trim()">
                <dt>{{ $t("runs.task") }}</dt>
                <dd class="launch-summary__input">
                  {{
                    attachmentState.folderMap
                      ? attachmentState.folderMap + "\n\n" + form.task
                      : form.task
                  }}
                </dd>
              </div>
              <div
                v-for="field in chatLaunch ? selectedWorkflow?.inputFields : []"
                :key="field.key"
              >
                <dt>{{ field.label }}</dt>
                <dd class="launch-summary__input">
                  {{
                    field.valueType === "BOOLEAN"
                      ? $t(
                          workflowBoolean(field.key)
                            ? "common.yes"
                            : "common.no",
                        )
                      : (workflowValue(field.key) ?? $t("common.noData"))
                  }}
                </dd>
              </div>
              <div v-if="targetSupportsFiles || attachmentState.count">
                <dt>{{ $t("runs.inputFiles") }}</dt>
                <dd>
                  <ul
                    v-if="chatLaunch && attachmentState.fileNames?.length"
                    class="launch-summary__files"
                  >
                    <li
                      v-for="(file, index) in attachmentState.fileNames"
                      :key="index"
                    >
                      {{ file }}
                    </li>
                  </ul>
                  <template v-else>{{ attachmentState.count }}</template>
                </dd>
              </div>
              <div v-if="!chatLaunch">
                <dt>{{ $t("runs.sessionPolicy") }}</dt>
                <dd>
                  <template v-if="sessionMode === 'NEW'">
                    {{ $t("runs.newSession") }}
                  </template>
                  <template v-else>
                    {{ selectedSession?.title ?? $t("runs.chooseSession") }}
                  </template>
                </dd>
              </div>
              <div v-if="!chatLaunch || notificationChannels?.length">
                <dt>{{ $t("runs.notifications") }}</dt>
                <dd>{{ notificationSummary }}</dd>
              </div>
            </dl>
            <p v-if="!chatLaunch" class="launch-summary__authority">
              {{ $t("runs.newRun.authorityHint") }}
            </p>
            <div v-if="!chatLaunch" class="launch-summary__actions">
              <button
                class="button button--primary button--large"
                type="submit"
                :disabled="busy || !canSubmit || continuationPreviewStale"
              >
                <Play :size="17" aria-hidden="true" />
                {{ busy ? $t("common.loading") : $t("common.launch") }}
              </button>
              <RouterLink
                class="button button--large"
                :to="`/projects/${projectRef}`"
              >
                {{ $t("common.cancel") }}
              </RouterLink>
            </div>
          </component>
        </div>
        <footer v-if="chatLaunch" class="new-run-chat__composer">
          <ChatComposer
            ref="chatMessageField"
            v-model="form.task"
            :name="`${fieldNamePrefix}-message`"
            :label="$t('runs.task')"
            :placeholder="
              $t(
                selectedWorkflow
                  ? 'runs.newRun.taskPlaceholder'
                  : 'runs.newRun.chatPlaceholder',
              )
            "
            :maxlength="32768"
            :disabled="busy"
            :send-label="$t('common.send')"
            :send-disabled="!canSubmit"
            send-type="submit"
          >
            <template #context>
              <RunModelSelector
                v-model="modelChoice"
                :choices="attachmentEligibility?.modelChoices"
                :disabled="busy || attachmentEligibilityBusy"
                :continuation="sessionMode === 'CONTINUE'"
              />
              <NewRunNotificationChannels
                v-if="notificationChannels?.length"
                :key="launchContext()"
                :channels="notificationChannels"
                :model-value="selectedNotificationRefs"
                :base="notificationBase"
                :base-only="notificationBaseOnly"
                :disabled="busy"
                chat
                @update:model-value="selectNotificationChannels"
              >
                <RouterLink
                  v-if="canLaunch"
                  :to="{
                    name: 'integrations',
                    query: { section: 'communications', projectRef },
                  }"
                  target="_blank"
                  rel="noopener"
                >
                  {{ $t("runs.newRun.configureNotifications") }}
                </RouterLink>
              </NewRunNotificationChannels>
              <div
                v-else-if="
                  savedNotificationChoiceUnavailable &&
                  notificationStatus !== 'LOADING'
                "
                role="alert"
              >
                {{ $t("runs.newRun.savedNotificationChoiceUnavailable") }}
                <button
                  class="button"
                  type="button"
                  @click="refreshNotificationChannel"
                >
                  {{ $t("vfs.refresh") }}
                </button>
              </div>
            </template>
            <template #attachments>
              <div
                v-show="targetSupportsFiles"
                class="new-run-chat__attachments"
              >
                <AttachmentComposer
                  ref="attachmentComposer"
                  :key="launchContext()"
                  :draft-owner="launchOwner()"
                  :draft-context="launchContext()"
                  :folder-task="folderTask"
                  :purpose="attachmentPurpose"
                  :project-ref="projectRef"
                  :external-selections="attachmentSelections"
                  :disabled="busy || !targetSupportsFiles"
                  compact
                  @change="attachmentState = $event"
                  @detach-external="detachSelectedArtifact"
                />
              </div>
              <ProblemNotice
                v-if="attachmentEligibilityProblem"
                :problem="attachmentEligibilityProblem"
                @retry="attachmentEligibilityReload++"
              />
              <p
                v-else-if="attachmentEligibility && !targetSupportsFiles"
                class="secondary-text"
                role="status"
              >
                {{ attachmentEligibilityMessage }}
              </p>
              <button
                v-if="!targetSupportsFiles && attachmentState.count"
                class="button"
                type="button"
                :disabled="busy"
                @click="removeUnavailableInputFiles"
              >
                {{ $t("runs.removeInputFiles") }}
              </button>
            </template>
          </ChatComposer>
        </footer>
      </form>

      <section v-else-if="supportReadOnly" class="empty-state" role="status">
        <h2>{{ $t("supportView.label") }}</h2>
      </section>
      <section v-else class="empty-state" role="status">
        <h2>{{ $t("common.forbidden") }}</h2>
        <p>{{ $t("common.forbiddenText") }}</p>
      </section>
    </AsyncState>

    <NewRunFilePicker
      v-if="filePickerOpen"
      :open="filePickerOpen"
      :selected-artifacts="selectedArtifactItems"
      :load-items="artifactLoader"
      :labels="filePickerLabels"
      :locale="locale"
      :disabled="!targetSupportsFiles"
      @close="filePickerOpen = false"
      @confirm="confirmArtifacts"
    />
    <NewRunSessionPicker
      v-if="sessionPickerOpen"
      :open="sessionPickerOpen"
      :selected-session-ref="form.sessionRef"
      :load-items="sessionLoader"
      :labels="sessionPickerLabels"
      :locale="locale"
      @close="sessionPickerOpen = false"
      @select="selectSession"
      @clear="clearSession"
    />
  </PageFrame>
</template>

<style scoped>
.new-run-layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 380px;
  gap: 16px;
  align-items: start;
}
.new-run-main {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  min-width: 0;
  gap: 14px;
}
.new-run-body {
  display: contents;
}
.new-run-chat {
  display: flex;
  flex-direction: column;
  padding: 0;
  background: var(--surface);
  container: launch / inline-size;
}
.new-run-chat :deep(.page-header) {
  display: flex;
  flex: none;
  flex-direction: row;
  align-items: center;
  gap: 12px;
  min-width: 0;
  margin: 0;
  padding: 10px var(--page-frame-gutter);
  border-bottom: 1px solid var(--border);
}
.new-run-chat :deep(.page-header h1),
.new-run-chat :deep(.page-header__subtitle) {
  margin: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.new-run-chat :deep(.page-header h1) {
  font-size: 1.15rem;
}
.new-run-chat :deep(.page-header__subtitle) {
  margin-top: 3px;
  font-size: 0.83rem;
}
.new-run-chat :deep(.page-header__actions:empty) {
  display: none;
}
.new-run-chat__avatar {
  --chat-avatar-size: 42px;
}
.new-run-layout.new-run-layout--chat {
  flex: 1 1 auto;
  min-height: 0;
  grid-template: minmax(0, 1fr) auto / minmax(0, 1fr);
  align-items: stretch;
  gap: 0;
  overflow: hidden;
}
.new-run-layout--chat .new-run-body {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  align-items: start;
  align-content: start;
  min-height: 0;
  gap: 14px;
  padding: 16px var(--page-frame-gutter);
  overflow: auto;
  overscroll-behavior: contain;
}
.new-run-layout--chat .new-run-main {
  container: launch-fields / inline-size;
}
.new-run-layout--chat .new-run-main:empty,
.new-run-layout--chat .new-run-two-column {
  display: none;
}
.new-run-layout--chat .form-grid {
  gap: 12px;
  overflow-wrap: anywhere;
}
.new-run-layout--chat .section-heading svg {
  color: var(--accent);
  flex: none;
}
.new-run-layout--chat .launch-summary {
  position: static;
  min-width: 0;
  display: block;
  padding: 12px 16px;
  font-size: 0.85rem;
}
.new-run-layout--chat .launch-summary summary {
  font-size: 0.94rem;
  font-weight: 600;
  cursor: pointer;
}
.new-run-layout--chat .launch-summary dl {
  margin-top: 10px;
}
.new-run-layout--chat .launch-summary dl div {
  grid-template-columns: minmax(0, 35%) minmax(0, 1fr);
  padding-block: 7px;
  overflow-wrap: anywhere;
}
.new-run-chat__composer {
  min-width: 0;
  max-height: 58dvh;
  overflow: auto;
  padding: 4px var(--page-frame-gutter) 12px;
  border-top: 1px solid var(--border);
  background: var(--surface);
}
.new-run-chat__attachments {
  display: flex;
  align-items: start;
  gap: 8px;
  flex-wrap: wrap;
}
@container launch (min-width: 780px) {
  .new-run-layout--workflow .new-run-body {
    grid-template-columns: minmax(0, 1.6fr) minmax(284px, 1fr);
  }
  .new-run-layout--workflow .launch-summary {
    position: sticky;
    top: 0;
  }
}
@container launch-fields (max-width: 480px) {
  .new-run-layout--chat .form-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
.project-context {
  display: flex;
  min-height: 42px;
  align-items: center;
  gap: 9px;
  padding: 7px 12px;
  border: 1px solid var(--border);
  border-radius: 7px;
  background: var(--panel);
  font-size: 13px;
}
.project-context > svg {
  flex: 0 0 auto;
  color: var(--text-secondary);
}
.project-context__name {
  min-width: 0;
}
.project-context__hint {
  color: var(--text-secondary);
}
.project-context__change {
  margin-left: auto;
  color: var(--accent);
  font-weight: 600;
}
.new-run-section {
  display: grid;
  gap: 14px;
}
.section-heading {
  min-width: 0;
}
.section-heading--split {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}
.section-heading h2 {
  display: flex;
  align-items: center;
  gap: 7px;
  margin: 0;
  font-size: 15px;
}
.section-heading p {
  margin: 4px 0 0;
  color: var(--text-secondary);
  font-size: 12px;
}
.target-type-switch {
  display: inline-grid;
  grid-template-columns: repeat(2, minmax(130px, 1fr));
  flex: 0 0 auto;
  margin: 0;
  padding: 0;
  overflow: hidden;
  border: 1px solid var(--border-strong);
  border-radius: 7px;
}
.target-type-switch label {
  position: relative;
  display: inline-flex;
  min-height: 36px;
  align-items: center;
  justify-content: center;
  gap: 6px;
  padding: 5px 10px;
  border-right: 1px solid var(--border);
  color: var(--text-secondary);
  cursor: pointer;
}
.target-type-switch label:last-child {
  border-right: 0;
}
.target-type-switch label:has(input:checked) {
  color: var(--accent);
  background: var(--accent-soft);
}
.target-type-switch label:focus-within {
  outline: 3px solid rgba(27, 111, 196, 0.45);
  outline-offset: -3px;
}
.target-type-switch input {
  position: absolute;
  width: 1px;
  height: 1px;
  min-height: 1px;
  opacity: 0;
}
.required-mark {
  color: var(--danger);
}
.field-optional {
  color: var(--text-secondary);
  font-weight: 400;
}
.run-identity {
  display: flex;
  min-height: 42px;
  align-items: center;
  gap: 8px;
  padding: 7px 10px;
  border: 1px solid var(--border);
  border-radius: 7px;
  background: var(--panel);
  font-weight: 400;
}
.run-identity__avatar {
  display: grid;
  width: 26px;
  height: 26px;
  flex: 0 0 auto;
  place-items: center;
  border-radius: 50%;
  color: var(--accent);
  background: var(--accent-soft);
  font-size: 11px;
  font-weight: 700;
}
.new-run-two-column {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px;
}
.session-selection {
  display: grid;
  gap: 6px;
}
.session-selection__label {
  font-size: 13px;
  font-weight: 600;
}
.entity-picker-trigger {
  display: flex;
  width: 100%;
  height: var(--control-height, 32px);
  min-height: var(--control-height, 32px);
  align-items: center;
  gap: 10px;
  padding: 6px 9px;
  border: 1px solid var(--border-strong);
  border-radius: 7px;
  background: var(--surface);
  color: var(--text);
  text-align: left;
  cursor: pointer;
}
.entity-picker-trigger > svg {
  flex: 0 0 auto;
  color: var(--text-secondary);
}
.entity-picker-trigger > span {
  display: grid;
  min-width: 0;
  flex: 1;
  gap: 3px;
}
.entity-picker-trigger strong {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.new-run-section--notifications {
  align-self: start;
  gap: 8px;
}
.new-run-notifications {
  display: grid;
  align-content: start;
  gap: 8px;
}
.new-run-notifications__status {
  display: grid;
  gap: 3px;
}
.new-run-notifications > a {
  justify-self: start;
}
.new-run-notifications small {
  color: var(--text-secondary);
}
.workflow-checkbox {
  display: flex;
  min-height: 48px;
  align-items: center;
  gap: 10px;
  padding: 8px 10px;
  border: 1px solid var(--border);
  border-radius: 7px;
}
.workflow-checkbox input {
  width: 20px;
  min-height: 20px;
  flex: 0 0 auto;
}
.workflow-checkbox > span {
  display: grid;
  gap: 2px;
}
.workflow-checkbox small {
  color: var(--text-secondary);
  font-weight: 400;
}
.selected-files {
  display: grid;
}
.selected-file {
  display: flex;
  min-height: 58px;
  align-items: center;
  gap: 11px;
  padding: 8px 0;
  border-top: 1px solid var(--hairline);
}
.selected-file:first-child {
  border-top: 0;
}
.selected-file__copy {
  display: grid;
  min-width: 0;
  flex: 1;
  gap: 3px;
}
.selected-file__copy strong,
.selected-file__copy small {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.selected-file__copy small {
  color: var(--text-secondary);
}
.selected-file__ready {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--success);
  font-size: 12px;
  font-weight: 600;
}
.icon-action {
  display: grid;
  width: 34px;
  height: 34px;
  flex: 0 0 auto;
  place-items: center;
  padding: 0;
  border: 1px solid transparent;
  border-radius: 6px;
  background: transparent;
  color: var(--text-secondary);
  cursor: pointer;
}
.icon-action:hover {
  border-color: var(--border);
  background: var(--panel);
  color: var(--text);
}
.files-manage-link {
  width: fit-content;
  color: var(--accent);
  font-size: 13px;
  font-weight: 600;
}
.launch-summary {
  position: sticky;
  top: 18px;
  display: grid;
  gap: 12px;
}
.launch-summary dl,
.launch-summary dl div {
  display: grid;
  margin: 0;
}
.launch-summary dl div {
  grid-template-columns: 112px minmax(0, 1fr);
  gap: 10px;
  padding: 9px 0;
  border-top: 1px solid var(--hairline);
}
.launch-summary dt {
  color: var(--text-secondary);
}
.launch-summary dd {
  min-width: 0;
  margin: 0;
  overflow-wrap: anywhere;
}
.launch-summary__authority {
  margin: 0;
  color: var(--text-secondary);
  font-size: 12px;
  line-height: 1.5;
}
.launch-summary__actions {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}
.launch-summary__actions .button {
  width: 100%;
  min-width: 0;
  min-height: var(--control-height);
  padding-inline: 10px;
}
@media (max-width: 1100px) {
  .new-run-layout {
    grid-template-columns: minmax(0, 1fr) 330px;
  }
  .new-run-two-column {
    grid-template-columns: minmax(0, 1fr);
  }
  .section-heading--split {
    align-items: flex-start;
  }
}
@media (max-width: 900px) {
  .new-run-layout {
    grid-template-columns: minmax(0, 1fr);
  }
  .launch-summary {
    position: static;
  }
  .project-context__hint {
    display: none;
  }
}
@media (max-width: 760px) {
  .new-run-main {
    gap: 12px;
  }
  .new-run-section {
    padding: 14px;
  }
  .project-context {
    min-height: 44px;
  }
  .project-context__name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .section-heading--split {
    align-items: stretch;
    flex-direction: column;
  }
  .section-heading--split > .button {
    min-height: 44px;
  }
  .target-type-switch {
    width: 100%;
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .target-type-switch label {
    min-width: 0;
    min-height: 44px;
  }
  .selected-file {
    align-items: flex-start;
  }
  .selected-file__ready {
    display: none;
  }
  .icon-action {
    width: 44px;
    height: 44px;
  }
  .launch-summary {
    padding-bottom: 0;
  }
  .launch-summary__actions {
    position: sticky;
    z-index: 3;
    bottom: 0;
    margin: 0 -16px;
    padding: 10px 16px 14px;
    border-top: 1px solid var(--border);
    background: var(--surface);
  }
  .launch-summary__actions .button {
    min-height: 48px;
  }
}
@media (max-width: 420px) {
  .project-context {
    gap: 7px;
  }
  .project-context__name {
    font-size: 12px;
  }
  .target-type-switch label {
    padding-inline: 6px;
    font-size: 12px;
  }
  .launch-summary dl div {
    grid-template-columns: 96px minmax(0, 1fr);
  }
}
.launch-summary__input {
  max-height: 7em;
  overflow: auto;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
.launch-summary__files {
  margin: 0;
  padding-inline-start: 18px;
  overflow-wrap: anywhere;
}
</style>
