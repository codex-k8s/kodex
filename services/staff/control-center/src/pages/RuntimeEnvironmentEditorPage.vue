<script setup lang="ts">
import RuntimePolicyNavigation from "@/features/runtime/RuntimePolicyNavigation.vue";
import {
  policySections,
  policySectionFor,
  type PolicySection,
} from "@/features/runtime/environment-sections";
import { commandsBlockedByFiles } from "@/features/runtime/workspace-permissions";
import WorkspaceCommandSummary from "@/features/runtime/WorkspaceCommandSummary.vue";
import VoiceTextarea from "@/shared/ui/VoiceTextarea.vue";
import EnvironmentImpactDialog from "@/features/runtime/EnvironmentImpactDialog.vue";
import RuntimeEnvironmentFieldListsEditor from "@/features/runtime/RuntimeEnvironmentFieldListsEditor.vue";
import RuntimeEnvironmentImageEditorLink from "@/features/runtime/RuntimeEnvironmentImageEditorLink.vue";
import type { EnvironmentImageEditorRecipe } from "@/features/runtime/environment-image-editor-link";
import RuntimeEnvironmentToolsEditor from "@/features/runtime/RuntimeEnvironmentToolsEditor.vue";
import { environmentDisplayField } from "@/features/runtime/environment-display-field";
import {
  assertPromotedRuntimeImageIdentity,
  restoreRuntimeImageOption,
  runtimeImageInventoryState,
  runtimeImageOption,
  runtimeImagePagePresentation,
  toolsForRuntimeImage,
} from "@/features/runtime/image-tools-selection";
import {
  verifiedImageInventoryAvailable,
  verifiedImageTools,
} from "@/shared/lib/verified-image-tools";
import RuntimeEnvironmentPolicyFields from "@/features/runtime/RuntimeEnvironmentPolicyFields.vue";
import PublicationImpactSelection from "@/features/runtime/PublicationImpactSelection.vue";
import {
  readPublicationAttempt,
  rememberPublicationAttempt,
  publicationRefusalClearsIntent,
  forgetPublicationAttempt,
  type PublicationAttempt,
} from "@/features/runtime/publication-attempt";
import {
  readPublicationImpact,
  restorePublicationImpact,
  publicationSelection,
} from "@/features/runtime/publication-impact";
import {
  Boxes,
  History,
  CheckCircle2,
  CircleAlert,
  Cpu,
  KeyRound,
  Power,
  PowerOff,
  ServerCog,
  ShieldCheck,
  Trash2,
  Save,
  Send,
  Link2,
  Ellipsis,
  RotateCcw,
} from "@lucide/vue";
import {
  computed,
  nextTick,
  onMounted,
  onBeforeUnmount,
  reactive,
  ref,
  watch,
} from "vue";
import { useI18n } from "vue-i18n";
import {
  onBeforeRouteLeave,
  onBeforeRouteUpdate,
  useRoute,
  useRouter,
} from "vue-router";

import {
  compactIdentifier,
  environmentReadiness,
  hasEnvironmentAction,
} from "@/features/runtime/environment-capabilities";
import {
  defaultRuntimeEnvironmentPolicy,
  effectiveRuntimeResources,
  editableRuntimeEnvironmentPolicy,
  editableSecretBindings,
  normalizeRuntimeEnvironmentInput,
  validateEnvironmentInput,
} from "@/features/runtime/environment-form";
import {
  requiresRuntimeEnvironmentPolicyReauth,
  type RuntimeEnvironmentPolicyDraftOperation,
} from "@/features/runtime/environment-reauth-draft";
import { useRuntimeStore } from "@/features/runtime/store";
import { usePlatformStore } from "@/features/platform/store";
import {
  createEnvironmentDraft,
  readEnvironmentDraft,
  saveEnvironmentDraft,
  transitionEnvironmentDraft,
  environmentDraftFingerprint,
  prepareEnvironmentPublication,
  publishEnvironmentDraft,
} from "@/features/runtime/environment-drafts";
import {
  rememberEnvironmentDraft,
  consumeEnvironmentDraftReference,
  environmentDraftReauthKey,
} from "@/features/runtime/environment-draft-reauth";
import { consumeRuntimeEnvironmentPolicyReauthCompletion } from "@/features/session/reauth";
import { useSessionStore } from "@/features/session/store";
import type {
  RoleImageArtifact,
  RuntimeEnvironmentInput,
  RuntimeEnvironmentSet,
  RuntimeEnvironmentDraft,
  RuntimeEnvironmentDraftSpecification,
  RevisionImpactPlan,
} from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import type { AsyncEntityOption } from "@/shared/ui/async-entity-picker";
import { useCursorInfiniteScroll } from "@/shared/ui/async-entity-picker";
import { useAdaptiveCursorPageSize } from "@/shared/ui/cursor-list";
import AsyncState from "@/shared/ui/AsyncState.vue";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import PageFrame from "@/shared/ui/PageFrame.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import { useServerMessage } from "@/shared/ui/server-message";

type EditorSection =
  | "GENERAL"
  | "IMAGE_TOOLS"
  | "VALUES"
  | "SECRETS"
  | "POLICY"
  | "READINESS"
  | "HISTORY";

const route = useRoute();
const router = useRouter();
const { t, locale } = useI18n();
const localizeServerMessage = useServerMessage();
const runtime = useRuntimeStore();
const platform = usePlatformStore();
const session = useSessionStore();
const assistantForm = computed(() => route.query.assistantForm === "1");
const projectRef = computed(() => String(route.params.projectRef));
const environmentRef = computed(() => {
  const value = route.params.environmentRef;
  return typeof value === "string" ? value : undefined;
});
const current = computed<RuntimeEnvironmentSet | undefined>(() =>
  environmentRef.value ? runtime.environments[environmentRef.value] : undefined,
);
const versions = computed(() =>
  environmentRef.value
    ? (runtime.environmentVersions[environmentRef.value] ?? [])
    : [],
);
const versionList = ref<HTMLElement>();
const versionSentinel = ref<HTMLElement>();
const versionPageSize = useAdaptiveCursorPageSize({
  container: versionList,
  itemSelector: "article",
  itemCount: () => versions.value.length,
  estimatedViewportHeight: 640,
  estimatedItemHeight: 112,
  minimum: 6,
  maximum: 100,
});
const busy = ref(false);
const problem = ref<AppProblem>();
const deleteOpen = ref(false);
const impactVersionRef = ref<string>();
watch(environmentRef, () => {
  impactVersionRef.value = undefined;
});
const discardDraftOpen = ref(false);
const serverDraft = ref<RuntimeEnvironmentDraft>();
const draftSavedAtDisplay = computed(() => {
  const savedAt = serverDraft.value?.savedAt;
  const date = savedAt ? new Date(savedAt) : undefined;
  return date && Number.isFinite(date.getTime())
    ? new Intl.DateTimeFormat(locale.value, {
        dateStyle: "short",
        timeStyle: "short",
      }).format(date)
    : t("runtimeOverlay.environmentSavedUnknown");
});
const publicationPlan = ref<RevisionImpactPlan>();
const publicationUnknown = ref(false);
const publicationAttempt = ref<PublicationAttempt>();
let publicationKey = "";
const loadingDraft = ref(false);
const initialFingerprint = ref("");
const leaveOpen = ref(false);
let leaveTarget: string | undefined;
let approvedLeaveTarget: string | undefined;
let initializationGeneration = 0;
const policySelected = ref(false);
const draftController = new AbortController();
let disposed = false;
const draftReference = computed(() =>
  typeof route.query.draftRef === "string" ? route.query.draftRef : undefined,
);
const specification = computed<RuntimeEnvironmentDraftSpecification>(() => {
  const normalized = normalizeRuntimeEnvironmentInput(input);
  return {
    name: normalized.name,
    description: normalized.description,
    imageArtifactRef: normalized.imageArtifactRef,
    tools: normalized.tools,
    values: normalized.values,
    secretBindings: normalized.secretBindings,
    ...(policySelected.value ? { policy: normalized.policy } : {}),
  };
});
const draftDirty = computed(
  () =>
    !serverDraft.value ||
    environmentDraftFingerprint(specification.value) !==
      environmentDraftFingerprint(serverDraft.value.specification),
);
const draftEditable = computed(
  () =>
    !serverDraft.value ||
    !["PUBLISHED", "DISCARDED"].includes(serverDraft.value.state),
);
const localChanges = computed(
  () =>
    !loadingDraft.value &&
    !!initialFingerprint.value &&
    environmentDraftFingerprint(specification.value) !==
      (serverDraft.value
        ? environmentDraftFingerprint(serverDraft.value.specification)
        : initialFingerprint.value),
);
const reauthRestored = ref(false);
const activeSection = ref<EditorSection>("GENERAL");
const policySection = ref<PolicySection>("workspace");
const policyErrors = computed(
  () =>
    new Set(
      validationErrors.value
        .filter(({ field }) => field.startsWith("policy."))
        .map(({ field }) => policySectionFor(field)),
    ),
);
const defaultPolicyDraft = () => ({
  ...defaultRuntimeEnvironmentPolicy(),
  resources: {},
});
const input = reactive<RuntimeEnvironmentInput>({
  name: "",
  description: "",
  imageArtifactRef: "",
  tools: [],
  values: [],
  secretBindings: [],
  policy: defaultPolicyDraft(),
});
const commandsBlocked = computed(
  () =>
    policySelected.value &&
    input.policy.managedWorkspace &&
    commandsBlockedByFiles(input.policy.resources.workspacePermissions),
);
const expandedCommandMode = computed(() => {
  const mode = input.policy.resources.workspaceCommands?.mode;
  return policySelected.value &&
    input.policy.managedWorkspace &&
    (mode === "YOLO" || mode === "DENYLIST")
    ? mode
    : undefined;
});
const effectiveResources = computed(() =>
  effectiveRuntimeResources(input.policy.resources),
);
const nameFieldValue = environmentDisplayField(
  () => input.name,
  (value) => {
    input.name = value;
  },
  localizeServerMessage,
);
const descriptionFieldValue = environmentDisplayField(
  () => input.description,
  (value) => {
    input.description = value;
  },
  localizeServerMessage,
);
const selectedImage = ref<AsyncEntityOption>();
const imageArtifact = ref<RoleImageArtifact>();
const imageRecipe = ref<EnvironmentImageEditorRecipe>();
const imageEditorTarget = computed(() => {
  const image = current.value?.currentVersion.image;
  if (image?.artifactRef === input.imageArtifactRef) return image;
  const artifact = imageArtifact.value;
  if (artifact?.ref === input.imageArtifactRef)
    return {
      artifactRef: artifact.ref,
      recipeRef: artifact.recipeRef,
      recipeGeneration: artifact.recipeGeneration,
    };
  return undefined;
});
const imageLoading = ref(false);
const imageProblem = ref<AppProblem>();
const imageInventory = computed(() =>
  imageArtifact.value?.ref === input.imageArtifactRef
    ? runtimeImageInventoryState(imageArtifact.value)
    : undefined,
);
const imageInventoryReady = computed(() => imageInventory.value === "verified");
const imagePublicationReady = computed(() => {
  const artifact = imageArtifact.value;
  const expected = imageEditorTarget.value;
  const organizationRef = platform.bootstrap?.organizationRef;
  if (
    imageLoading.value ||
    imageProblem.value ||
    !artifact ||
    !expected ||
    !organizationRef ||
    artifact.organizationRef !== organizationRef ||
    artifact.scopeKind !== "PROJECT" ||
    artifact.projectRef !== projectRef.value ||
    !artifact.recipeRef ||
    !Number.isSafeInteger(artifact.recipeGeneration) ||
    artifact.recipeGeneration < 1
  )
    return false;
  try {
    assertPromotedRuntimeImageIdentity(artifact, expected);
  } catch {
    return false;
  }
  return (
    imageInventoryReady.value ||
    (imageInventory.value === "unavailable" && input.tools.length === 0)
  );
});
const imageBadgeLabel = computed(() =>
  imageLoading.value
    ? t("common.loading")
    : imageProblem.value
      ? t("runtime.imageNeedsReplacement")
      : imageInventoryReady.value
        ? t("runtime.promotedAndVerified")
        : imageInventory.value === "invalid"
          ? t("runtime.imageInventoryInvalidShort")
          : t("runtime.imageInventoryStatusShort"),
);
let imageGeneration = 0;
let imageController: AbortController | undefined;
function cancelImageRequest(): void {
  imageGeneration += 1;
  imageController?.abort();
  imageArtifact.value = undefined;
  imageRecipe.value = undefined;
  imageProblem.value = undefined;
  imageLoading.value = false;
}
watch(
  () => [projectRef.value, environmentRef.value, input.imageArtifactRef],
  cancelImageRequest,
  { flush: "sync" },
);
const validation = computed(() =>
  validateEnvironmentInput(input).filter(
    ({ field }) => policySelected.value || !field.startsWith("policy."),
  ),
);
const validationList = ref<HTMLElement>();
const preparationProblems = computed(() =>
  environmentRef.value || serverDraft.value
    ? []
    : validation.value.filter(
        ({ message }) =>
          message === "runtime.errors.nameRequired" ||
          message === "runtime.errors.imageRequired",
      ),
);
const validationErrors = computed(() =>
  validation.value.filter((item) => !preparationProblems.value.includes(item)),
);
const serverReadiness = computed(() =>
  environmentRef.value
    ? runtime.environmentReadiness[environmentRef.value]
    : undefined,
);
const boundAgents = computed(() =>
  environmentRef.value
    ? (runtime.environmentAgents[environmentRef.value] ?? [])
    : [],
);
const impactConsumerNames = computed(() =>
  Object.fromEntries(boundAgents.value.map((agent) => [agent.ref, agent.name])),
);
const boundAgentList = ref<HTMLElement>();
const boundAgentSentinel = ref<HTMLElement>();
const boundAgentPageSize = useAdaptiveCursorPageSize({
  container: boundAgentList,
  itemSelector: ".chip-list > span:not(.cursor-sentinel)",
  itemCount: () => boundAgents.value.length,
  estimatedViewportHeight: 240,
  estimatedItemHeight: 36,
  minimum: 6,
  maximum: 100,
});
useCursorInfiniteScroll({
  cursor: () =>
    current.value && runtime.environmentAgentCursors[current.value.ref],
  contextKey: () => current.value?.ref ?? "",
  root: boundAgentList,
  sentinel: boundAgentSentinel,
  enabled: () =>
    !runtime.problems[`environment-agents:${current.value?.ref ?? ""}`] &&
    Boolean(
      current.value && runtime.environmentAgentCursors[current.value.ref],
    ) &&
    !runtime.loading[`environment-agents:${current.value?.ref ?? ""}`],
  loadMore: () =>
    current.value &&
    runtime.loadEnvironmentAgents(
      current.value.ref,
      false,
      undefined,
      boundAgentPageSize.value,
    ),
});
const readiness = computed(() =>
  environmentReadiness(input, current.value, serverReadiness.value),
);
const canPublish = computed(
  () =>
    !loadingDraft.value &&
    (!draftReference.value ||
      serverDraft.value?.ref === draftReference.value) &&
    (!environmentRef.value || !!current.value) &&
    (!current.value || hasEnvironmentAction(current.value, "UPDATE")),
);
const versionDigest = computed(() =>
  current.value
    ? compactIdentifier(current.value.currentVersion.digest)
    : undefined,
);
const publishedPolicy = computed(() => current.value?.currentVersion.policy);
const allSections: readonly { id: EditorSection; icon: typeof Boxes }[] = [
  { id: "GENERAL", icon: ServerCog },
  { id: "IMAGE_TOOLS", icon: Boxes },
  { id: "VALUES", icon: Cpu },
  { id: "SECRETS", icon: KeyRound },
  { id: "POLICY", icon: ShieldCheck },
  { id: "READINESS", icon: CheckCircle2 },
  { id: "HISTORY", icon: History },
];
const sections = computed(() =>
  environmentRef.value
    ? allSections
    : allSections.filter(({ id }) => id !== "HISTORY"),
);

const compactSection = computed<EditorSection | PolicySection>({
  get: () =>
    activeSection.value === "POLICY"
      ? policySection.value
      : activeSection.value,
  set(value) {
    const group = policySections.find((key) => key === value);
    if (group) {
      policySection.value = group;
      openSection("POLICY");
      return;
    }
    const target = sections.value.find((section) => section.id === value);
    if (target) openSection(target.id);
  },
});

function sectionTabId(section: EditorSection): string {
  return `environment-tab-${section.toLocaleLowerCase()}`;
}

function sectionPanelId(section: EditorSection): string {
  return `environment-panel-${section.toLocaleLowerCase()}`;
}

function openSection(section: EditorSection): void {
  activeSection.value = section;
}

async function showCommandMode() {
  policySection.value = "workspace";
  openSection("POLICY");
  await nextTick();

  const selector =
    document.querySelector<HTMLElement>(
      '#environment-panel-policy [name="workspace-command-mode"]',
    ) ??
    document.querySelector<HTMLElement>(
      "#environment-panel-policy .managed-workspace-option input",
    );
  selector?.scrollIntoView({ block: "center" });
  selector?.focus({ preventScroll: true });
}
async function moveSection(event: KeyboardEvent, index: number): Promise<void> {
  const last = sections.value.length - 1;
  let next = index;
  if (event.key === "ArrowRight") next = index === last ? 0 : index + 1;
  else if (event.key === "ArrowLeft") next = index === 0 ? last : index - 1;
  else if (event.key === "Home") next = 0;
  else if (event.key === "End") next = last;
  else return;
  event.preventDefault();
  const section = sections.value[next]?.id;
  if (!section) return;
  activeSection.value = section;
  await nextTick();
  document.getElementById(sectionTabId(section))?.focus();
}

function sync(value = current.value): void {
  if (!value) return;
  input.name = value.name;
  input.description = value.description;
  input.imageArtifactRef = value.currentVersion.image.artifactRef;
  input.tools = value.currentVersion.tools.map((item) => ({ ...item }));
  selectedImage.value = {
    ref: value.currentVersion.image.artifactRef,
    title: value.currentVersion.image.reference,
    description: value.currentVersion.image.recipeRef,
    meta: `generation ${String(value.currentVersion.image.recipeGeneration)}`,
  };
  input.values = value.currentVersion.values.map((item) => ({ ...item }));
  input.secretBindings = editableSecretBindings(
    value.currentVersion.secretDescriptors,
  );
  input.policy = editableRuntimeEnvironmentPolicy(value.currentVersion.policy);
  policySelected.value = true;
  initialFingerprint.value = environmentDraftFingerprint(specification.value);
}

function applyServerDraft(draft: RuntimeEnvironmentDraft): void {
  if (disposed) return;
  if ((draft.environmentRef || undefined) !== environmentRef.value)
    throw new Error("Runtime environment draft target mismatch");
  serverDraft.value = draft;
  applyRestoredInput({
    ...draft.specification,
    policy: draft.specification.policy ?? defaultPolicyDraft(),
  });
  policySelected.value = !!draft.specification.policy;
  initialFingerprint.value = environmentDraftFingerprint(specification.value);
}

function resetInput(): void {
  applyRestoredInput({
    name: "",
    description: "",
    imageArtifactRef: "",
    tools: [],
    values: [],
    secretBindings: [],
    policy: {
      ...defaultPolicyDraft(),
      managedWorkspace: true,
      resources: { workspaceCommands: { mode: "YOLO" } },
    },
  });
  policySelected.value = true;
  initialFingerprint.value = environmentDraftFingerprint(specification.value);
}

function applyRestoredInput(value: RuntimeEnvironmentInput): void {
  const restoreImage =
    !!value.imageArtifactRef &&
    imageArtifact.value?.ref !== value.imageArtifactRef;
  input.name = value.name;
  input.description = value.description;
  input.imageArtifactRef = value.imageArtifactRef;
  input.tools = value.tools.map((item) => ({ ...item }));
  input.values = value.values.map((item) => ({ ...item }));
  input.secretBindings = value.secretBindings.map((item) => ({ ...item }));
  input.policy = {
    ...(value.policy.managedWorkspace !== undefined
      ? { managedWorkspace: value.policy.managedWorkspace }
      : {}),
    resources: { ...value.policy.resources },
    volumes: value.policy.volumes.map((item) => ({ ...item })),
    networkDestinations: [...value.policy.networkDestinations],
    webAccess: {
      mode: value.policy.webAccess.mode,
      ...(value.policy.webAccess.excludedDomains?.length
        ? { excludedDomains: [...value.policy.webAccess.excludedDomains] }
        : {}),
      rules: value.policy.webAccess.rules.map((item) => ({
        ...item,
        httpMethods: [...item.httpMethods],
      })),
    },
    kubernetesAccess: value.policy.kubernetesAccess,
  };

  if (
    !value.imageArtifactRef ||
    selectedImage.value?.ref !== value.imageArtifactRef
  ) {
    selectedImage.value = value.imageArtifactRef
      ? {
          ref: value.imageArtifactRef,
          title: value.imageArtifactRef,
          description: t("runtime.restoredImageSelection"),
        }
      : undefined;
    imageArtifact.value = undefined;
  }
  if (restoreImage) void loadImageArtifact(undefined, value.imageArtifactRef);
}

async function loadImageArtifact(
  recipeRef: string | undefined,
  artifactRef: string,
): Promise<RoleImageArtifact | undefined> {
  cancelImageRequest();
  const generation = imageGeneration;
  const project = projectRef.value;
  const environment = environmentRef.value;
  const controller = new AbortController();
  imageController = controller;
  const applicable = () =>
    !disposed &&
    !controller.signal.aborted &&
    generation === imageGeneration &&
    project === projectRef.value &&
    environment === environmentRef.value &&
    artifactRef === input.imageArtifactRef;
  imageLoading.value = true;
  imageProblem.value = undefined;
  try {
    const restored = recipeRef
      ? undefined
      : await restoreRuntimeImageOption(
          {
            loadPage: (_scope, query, cursor, signal, pageSize) =>
              runtime.searchPromotedRoleImagePage(
                project,
                query,
                cursor,
                signal,
                pageSize,
              ),
            loadArtifact: (_scope, recipe, artifact, signal) =>
              runtime.loadPromotedRoleImageArtifact(
                project,
                recipe,
                artifact,
                signal,
              ),
          },
          { kind: "PROJECT", projectRef: project },
          artifactRef,
          controller.signal,
        );
    if (!applicable()) return;
    const recipe = recipeRef ?? restored?.recipeRef;
    if (!recipe)
      throw new Error("Restored image recipe identity is unavailable");
    const result = await runtime.loadPromotedRoleImageArtifact(
      project,
      recipe,
      artifactRef,
      controller.signal,
      (recipe) => {
        if (applicable()) imageRecipe.value = recipe;
      },
    );
    if (applicable()) {
      if (restored)
        assertPromotedRuntimeImageIdentity(result.artifact, {
          artifactRef,
          recipeRef: restored.recipeRef,
          recipeGeneration: restored.generation,
        });
      imageArtifact.value = result.artifact;
      selectedImage.value = {
        ...selectedImage.value,
        ref: artifactRef,
        title: localizeServerMessage(result.recipeName),
        description: result.artifact.promotedReference,
      };
      return result.artifact;
    }
  } catch (error) {
    if (applicable()) imageProblem.value = asProblem(error);
  } finally {
    if (applicable()) imageLoading.value = false;
  }
}

async function loadImagePage(
  query: string,
  cursor?: string,
  signal?: AbortSignal,
  pageSize = 30,
) {
  const page = await runtime.searchPromotedRoleImagePage(
    projectRef.value,
    query,
    cursor,
    signal,
    pageSize,
  );
  return {
    ...page,
    items: runtimeImagePagePresentation(
      page.items.map((item) => ({
        ...item,
        title: localizeServerMessage(item.title),
      })),
      (generation) => t("roleImages.generationLabel", { generation }),
    ),
  };
}

async function selectImage(option: AsyncEntityOption): Promise<void> {
  if (!("recipeRef" in option) || !("artifactRef" in option)) return;
  const tools = input.tools.map((tool) => ({ ...tool }));
  const project = projectRef.value;
  const environment = environmentRef.value;
  selectedImage.value = option;
  input.imageArtifactRef = String(option.artifactRef);
  const request = loadImageArtifact(
    String(option.recipeRef),
    String(option.artifactRef),
  );
  const generation = imageGeneration;
  const artifact = await request;
  if (
    !artifact ||
    disposed ||
    generation !== imageGeneration ||
    project !== projectRef.value ||
    environment !== environmentRef.value ||
    artifact.ref !== input.imageArtifactRef
  )
    return;
  try {
    const selected = runtimeImageOption(option);
    assertPromotedRuntimeImageIdentity(artifact, {
      artifactRef: selected.ref,
      recipeRef: selected.recipeRef,
      recipeGeneration: selected.generation,
    });
    if (verifiedImageInventoryAvailable(artifact))
      input.tools = toolsForRuntimeImage(tools, artifact);
  } catch (error) {
    imageArtifact.value = undefined;
    imageProblem.value = asProblem(error);
  }
}

async function load(): Promise<void> {
  const environment = environmentRef.value;
  const project = projectRef.value;
  const generation = initializationGeneration;
  const previousProblem = problem.value;
  const applicable = () =>
    !disposed &&
    generation === initializationGeneration &&
    environment === environmentRef.value &&
    project === projectRef.value;
  if (!environment) return;
  await Promise.all([
    runtime.loadEnvironment(environment),
    runtime.loadEnvironmentVersions(environment, true, versionPageSize.value),
  ]);
  if (!applicable()) return;
  sync();
  if (current.value)
    await Promise.all([
      loadImageArtifact(
        current.value.currentVersion.image.recipeRef,
        current.value.currentVersion.image.artifactRef,
      ),
      runtime.loadEnvironmentReadiness(current.value.ref),
      runtime.loadEnvironmentAgents(
        current.value.ref,
        true,
        undefined,
        boundAgentPageSize.value,
      ),
    ]);
  const readKeys = [
    `environment:${environment}`,
    `environment-versions:${environment}`,
    `environment-readiness:${environment}`,
    `environment-agents:${environment}`,
  ] as const;
  if (
    applicable() &&
    current.value?.ref === environment &&
    current.value.projectRef === project &&
    !imageProblem.value &&
    !readKeys.some((key) => runtime.problems[key] || runtime.loading[key]) &&
    problem.value === previousProblem
  )
    problem.value = undefined;
}

function currentOperation(): RuntimeEnvironmentPolicyDraftOperation {
  return current.value ? "PUBLISH" : "CREATE";
}

async function restoreAfterFreshAuthentication(): Promise<void> {
  const completed = consumeRuntimeEnvironmentPolicyReauthCompletion(
    window.sessionStorage,
    {
      ...(environmentRef.value ? { environmentRef: environmentRef.value } : {}),
      ...(current.value ? { expectedVersion: current.value.version } : {}),
      operation: currentOperation(),
      projectRef: projectRef.value,
      ...(assistantForm.value ? { surface: "assistant" as const } : {}),
    },
  );
  if (!completed) return;
  const reference = consumeEnvironmentDraftReference(
    projectRef.value,
    environmentRef.value,
    window.sessionStorage,
  );
  if (!reference) return;
  const project = projectRef.value;
  const environment = environmentRef.value;
  const generation = initializationGeneration;
  const draft = await readEnvironmentDraft(
    project,
    reference.ref,
    draftController.signal,
  );
  if (
    disposed ||
    draftController.signal.aborted ||
    generation !== initializationGeneration ||
    project !== projectRef.value ||
    environment !== environmentRef.value
  )
    return;
  if (draft.ref !== reference.ref || draft.version !== reference.version)
    throw new Error(
      "Runtime environment draft version changed during reauthentication",
    );
  applyServerDraft(draft);
  await router.replace({ query: { ...route.query, draftRef: reference.ref } });
  reauthRestored.value = true;
}

async function initialize(): Promise<void> {
  const generation = ++initializationGeneration;
  const reference = draftReference.value;
  const project = projectRef.value;
  loadingDraft.value = true;
  try {
    if (!environmentRef.value) resetInput();
    await load();
    if (disposed || generation !== initializationGeneration) return;
    if (reference) {
      const draft = await readEnvironmentDraft(
        project,
        reference,
        draftController.signal,
      );
      if (
        draftController.signal.aborted ||
        generation !== initializationGeneration
      )
        return;
      applyServerDraft(draft);
    } else serverDraft.value = undefined;
    await restoreAfterFreshAuthentication();
  } catch (error) {
    if (!disposed && generation === initializationGeneration)
      problem.value = asProblem(error);
  } finally {
    if (!disposed && generation === initializationGeneration) {
      loadingDraft.value = false;
      revealTimeouts();
    }
  }
}

function revealTimeouts() {
  if (
    route.hash === "#timeouts" &&
    current.value &&
    !problem.value &&
    !loadingDraft.value
  ) {
    const generation = initializationGeneration;
    policySection.value = "timeouts";
    openSection("POLICY");
    void nextTick(() => focusTimeouts(generation));
  }
}

function focusTimeouts(generation: number) {
  if (
    disposed ||
    generation !== initializationGeneration ||
    route.hash !== "#timeouts" ||
    activeSection.value !== "POLICY"
  )
    return;
  document.getElementById(sectionTabId("POLICY"))?.scrollIntoView({
    block: "nearest",
    inline: "nearest",
  });
  const heading = document
    .getElementById(sectionPanelId("POLICY"))
    ?.querySelector<HTMLElement>("[data-timeouts-heading]");
  heading?.focus({ preventScroll: true });
  heading?.scrollIntoView({ block: "start" });
}

async function save(): Promise<void> {
  await persistDraft(true);
}

async function persistDraft(attachReference: boolean): Promise<boolean> {
  if (
    busy.value ||
    !canPublish.value ||
    !draftEditable.value ||
    !draftDirty.value
  )
    return false;
  const invalidPolicy = validationErrors.value.find(({ field }) =>
    field.startsWith("policy."),
  );
  if (invalidPolicy) {
    if (leaveOpen.value) finishLeave(false);
    problem.value = undefined;
    policySection.value = policySectionFor(invalidPolicy.field);
    openSection("POLICY");
    await nextTick();
    if (disposed || activeSection.value !== "POLICY") return false;
    const panel = document.getElementById("environment-policy-panel");
    const group = panel?.querySelector<HTMLElement>(
      `[data-group="${policySection.value}"]`,
    );
    const field =
      group?.querySelector<HTMLElement>(
        '[aria-invalid="true"]:not(:disabled)',
      ) ??
      group?.querySelector<HTMLElement>(
        "input:not(:disabled), textarea:not(:disabled), select:not(:disabled)",
      ) ??
      group ??
      validationList.value;
    const disclosure = field?.closest("details");
    if (disclosure) disclosure.open = true;
    field?.focus({ preventScroll: true });
    field?.scrollIntoView({ block: "center" });
    return false;
  }
  busy.value = true;
  problem.value = undefined;
  try {
    const saved = serverDraft.value
      ? await saveEnvironmentDraft(
          serverDraft.value,
          specification.value,
          draftController.signal,
        )
      : await createEnvironmentDraft(
          projectRef.value,
          specification.value,
          draftController.signal,
          current.value,
        );
    if (disposed) return false;
    applyServerDraft(saved);
    if (attachReference)
      await router.replace({ query: { ...route.query, draftRef: saved.ref } });
    return true;
  } catch (error) {
    if (!disposed) problem.value = asProblem(error);
    return false;
  } finally {
    if (!disposed) busy.value = false;
  }
}

async function validateDraft(): Promise<void> {
  if (
    busy.value ||
    !serverDraft.value ||
    !draftEditable.value ||
    draftDirty.value
  )
    return;
  busy.value = true;
  problem.value = undefined;
  const draft = serverDraft.value;
  try {
    applyServerDraft(
      await transitionEnvironmentDraft(
        "validate",
        draft,
        draftController.signal,
      ),
    );
    reauthRestored.value = false;
  } catch (error) {
    await handleDraftPolicyProblem(asProblem(error), draft);
  } finally {
    if (!disposed) busy.value = false;
  }
}

function matchesCurrentDraft(draft: RuntimeEnvironmentDraft): boolean {
  return (
    !disposed &&
    !draftController.signal.aborted &&
    serverDraft.value?.ref === draft.ref &&
    serverDraft.value.version === draft.version &&
    draft.projectRef === projectRef.value &&
    (draft.environmentRef || undefined) === environmentRef.value
  );
}

async function handleDraftPolicyProblem(
  normalized: AppProblem,
  draft: RuntimeEnvironmentDraft,
): Promise<void> {
  if (!matchesCurrentDraft(draft)) return;
  if (!requiresRuntimeEnvironmentPolicyReauth(normalized)) {
    problem.value = normalized;
    return;
  }
  try {
    rememberEnvironmentDraft(draft, window.sessionStorage);
    await session.beginRuntimeEnvironmentPolicyReauth({
      ...(environmentRef.value ? { environmentRef: environmentRef.value } : {}),
      operation: currentOperation(),
      projectRef: projectRef.value,
      ...(assistantForm.value ? { surface: "assistant" as const } : {}),
    });
  } catch (reauthError) {
    window.sessionStorage.removeItem(environmentDraftReauthKey);
    if (matchesCurrentDraft(draft)) problem.value = asProblem(reauthError);
  }
}

async function discardDraft(): Promise<void> {
  if (busy.value || !serverDraft.value || !draftEditable.value) return;
  busy.value = true;
  problem.value = undefined;
  try {
    await transitionEnvironmentDraft(
      "discard",
      serverDraft.value,
      draftController.signal,
    );
    if (disposed) return;
    discardDraftOpen.value = false;
    serverDraft.value = undefined;
    if (current.value) sync();
    else resetInput();
    await router.replace({ query: { ...route.query, draftRef: undefined } });
  } catch (error) {
    if (!disposed) problem.value = asProblem(error);
  } finally {
    if (!disposed) busy.value = false;
  }
}

async function preparePublication(): Promise<void> {
  if (busy.value || !serverDraft.value || draftDirty.value || !canPublish.value)
    return;
  busy.value = true;
  problem.value = undefined;
  try {
    const stored = readPublicationAttempt(
      "RUNTIME_ENVIRONMENT",
      serverDraft.value.ref,
      window.sessionStorage,
    );
    if (stored) {
      const report = await restorePublicationImpact(
        stored.planRef,
        draftController.signal,
        platform.bootstrap?.organizationRef,
      );
      if (
        report.plan.kind !== "RUNTIME_ENVIRONMENT" ||
        report.plan.draftRef !== serverDraft.value.ref ||
        report.plan.draftVersion !== stored.version
      )
        throw new Error("Environment publication recovery scope mismatch");
      publicationPlan.value = report.plan;
      publicationAttempt.value = stored;
      publicationKey = stored.key;
      publicationUnknown.value = true;
      if (report.plan.state === "EXPIRED") {
        publicationUnknown.value = false;
        publicationAttempt.value = undefined;
        forgetPublicationAttempt(
          "RUNTIME_ENVIRONMENT",
          stored.ownerRef,
          window.sessionStorage,
        );
      }
      return;
    }
    if (
      !imagePublicationReady.value ||
      serverDraft.value.state !== "VALID" ||
      !serverDraft.value.validationDigest
    )
      return;
    publicationPlan.value = await prepareEnvironmentPublication(
      serverDraft.value,
      draftController.signal,
    );
    publicationKey = crypto.randomUUID();
    publicationAttempt.value = undefined;
    publicationUnknown.value = false;
  } catch (error) {
    if (!disposed) problem.value = asProblem(error);
  } finally {
    if (!disposed) busy.value = false;
  }
}

async function recoverPublication(): Promise<void> {
  if (busy.value || !serverDraft.value || !publicationPlan.value) return;
  busy.value = true;
  problem.value = undefined;
  try {
    const fresh = await readEnvironmentDraft(
      projectRef.value,
      serverDraft.value.ref,
      draftController.signal,
    );
    const report = await readPublicationImpact(
      publicationPlan.value,
      draftController.signal,
      "",
      undefined,
      40,
      platform.bootstrap?.organizationRef,
    );
    if (report.plan.state === "EXPIRED") {
      publicationPlan.value = report.plan;
      publicationUnknown.value = false;
      publicationAttempt.value = undefined;
      forgetPublicationAttempt(
        "RUNTIME_ENVIRONMENT",
        fresh.ref,
        window.sessionStorage,
      );
      return;
    }
    if (
      fresh.state !== "PUBLISHED" ||
      report.plan.state !== "APPLIED" ||
      fresh.ref !== report.plan.draftRef ||
      (report.plan.sourceRef &&
        fresh.publishedEnvironmentRef !== report.plan.sourceRef) ||
      !fresh.publishedEnvironmentRef
    )
      throw new Error("Environment publication outcome is not confirmed");
    serverDraft.value = fresh;
    publicationPlan.value = report.plan;
    publicationUnknown.value = false;
    forgetPublicationAttempt(
      "RUNTIME_ENVIRONMENT",
      fresh.ref,
      window.sessionStorage,
    );
    publicationAttempt.value = undefined;
    await runtime.loadEnvironment(fresh.publishedEnvironmentRef);
  } catch (error) {
    if (!disposed) problem.value = asProblem(error);
  } finally {
    if (!disposed) busy.value = false;
  }
}

async function retryPublication(): Promise<void> {
  const attempt = publicationAttempt.value,
    plan = publicationPlan.value;
  if (!attempt || !plan || busy.value) return;
  busy.value = true;
  problem.value = undefined;
  try {
    const fresh = await readEnvironmentDraft(
      projectRef.value,
      attempt.ownerRef,
      draftController.signal,
    );
    const report = await readPublicationImpact(
      plan,
      draftController.signal,
      "",
      undefined,
      40,
      platform.bootstrap?.organizationRef,
    );
    if (report.plan.state !== "PREPARED") {
      busy.value = false;
      await recoverPublication();
      return;
    }
    if (
      fresh.state !== "VALID" ||
      fresh.version !== attempt.version ||
      report.plan.draftVersion !== attempt.version
    )
      throw new Error(
        "Original environment publication intent is no longer applicable",
      );
    serverDraft.value = fresh;
    publicationPlan.value = report.plan;
    publicationKey = attempt.key;
    publicationUnknown.value = false;
    busy.value = false;
    await publish(attempt.selectedItemRefs);
  } catch (error) {
    if (!disposed) problem.value = asProblem(error);
  } finally {
    if (!disposed) busy.value = false;
  }
}
async function publish(selected: string[]): Promise<void> {
  const hadUnknownAttempt = publicationAttempt.value !== undefined;
  if (
    busy.value ||
    !serverDraft.value ||
    serverDraft.value.state !== "VALID" ||
    !serverDraft.value.validationDigest ||
    draftDirty.value ||
    !canPublish.value ||
    (!hadUnknownAttempt && !imagePublicationReady.value) ||
    !publicationPlan.value ||
    publicationUnknown.value
  )
    return;
  busy.value = true;
  problem.value = undefined;
  try {
    const attempt: PublicationAttempt = {
      kind: "RUNTIME_ENVIRONMENT",
      ownerRef: serverDraft.value.ref,
      planRef: publicationPlan.value.ref,
      version: serverDraft.value.version,
      selectedItemRefs: [...selected],
      key: publicationKey,
    };
    publicationSelection(publicationPlan.value, selected);
    rememberPublicationAttempt(attempt, window.sessionStorage);
    publicationAttempt.value = attempt;
    publicationUnknown.value = true;
    const result = await publishEnvironmentDraft(
      serverDraft.value,
      publicationPlan.value,
      selected,
      draftController.signal,
      publicationKey,
    );
    if (disposed) return;
    publicationUnknown.value = false;
    forgetPublicationAttempt(
      "RUNTIME_ENVIRONMENT",
      serverDraft.value.ref,
      window.sessionStorage,
    );
    publicationAttempt.value = undefined;
    const published = result.draft;
    serverDraft.value = published;
    const ref = published.publishedEnvironmentRef;
    if (!ref) throw new Error("Published environment reference is missing");
    // Публикация уже подтверждена authoritative readback. Закрываем план до
    // смены маршрута, чтобы terminal APPLIED не оставался поверх редактора и
    // его watcher не показывал запоздалую сетевую ошибку после успеха.
    publicationPlan.value = undefined;
    await router.replace({
      name: "runtime-environment",
      params: { projectRef: projectRef.value, environmentRef: ref },
      query: assistantForm.value ? { assistantForm: "1" } : {},
    });
    await runtime.loadEnvironment(ref);
    if (draftController.signal.aborted) return;
    const saved = runtime.environments[ref];
    if (!saved || saved.projectRef !== projectRef.value)
      throw new Error("Published environment readback is unavailable");
    reauthRestored.value = false;
    sync(saved);
    await loadImageArtifact(
      saved.currentVersion.image.recipeRef,
      saved.currentVersion.image.artifactRef,
    );
    await runtime.loadEnvironmentVersions(ref, true, versionPageSize.value);
  } catch (error) {
    if (disposed) return;
    const normalized = asProblem(error);
    if (publicationRefusalClearsIntent(hadUnknownAttempt, normalized.status)) {
      forgetPublicationAttempt(
        "RUNTIME_ENVIRONMENT",
        serverDraft.value.ref,
        window.sessionStorage,
      );
      publicationAttempt.value = undefined;
      publicationUnknown.value = false;
    }
    await handleDraftPolicyProblem(normalized, serverDraft.value);
  } finally {
    if (!disposed) busy.value = false;
  }
}

async function rollback(versionRef: string): Promise<void> {
  if (
    busy.value ||
    localChanges.value ||
    !current.value ||
    !hasEnvironmentAction(current.value, "ROLLBACK")
  )
    return;
  busy.value = true;
  problem.value = undefined;
  try {
    const saved = await runtime.restoreEnvironment(current.value, versionRef);
    await runtime.loadEnvironmentVersions(
      saved.ref,
      true,
      versionPageSize.value,
    );
    sync(saved);
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    busy.value = false;
  }
}

async function setEnabled(enabled: boolean): Promise<void> {
  if (busy.value || localChanges.value || !current.value) return;
  const action = enabled ? "ENABLE" : "DISABLE";
  if (!hasEnvironmentAction(current.value, action)) return;
  busy.value = true;
  problem.value = undefined;
  try {
    const saved = await runtime.setEnvironmentEnabled(current.value, enabled);
    sync(saved);
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    busy.value = false;
  }
}

async function remove(): Promise<void> {
  if (!current.value || !hasEnvironmentAction(current.value, "DELETE")) return;
  busy.value = true;
  problem.value = undefined;
  try {
    await runtime.removeEnvironment(current.value);
    await router.replace(
      `/projects/${encodeURIComponent(projectRef.value)}/environments`,
    );
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    busy.value = false;
  }
}

useCursorInfiniteScroll({
  cursor: () =>
    environmentRef.value &&
    runtime.environmentVersionCursors[environmentRef.value],
  contextKey: () => environmentRef.value ?? "",
  root: versionList,
  sentinel: versionSentinel,
  enabled: () => {
    const ref = environmentRef.value;
    return Boolean(
      ref &&
      !runtime.problems[`environment-versions:${ref}`] &&
      runtime.environmentVersionCursors[ref] &&
      !runtime.loading[`environment-versions:${ref}`],
    );
  },
  loadMore: () => {
    const ref = environmentRef.value;
    if (ref)
      return runtime.loadEnvironmentVersions(ref, false, versionPageSize.value);
  },
});

function confirmLeave(target: string): boolean {
  if (approvedLeaveTarget === target) {
    approvedLeaveTarget = undefined;
    return true;
  }
  if (!localChanges.value) return true;
  if (busy.value) return false;
  leaveTarget = target;
  leaveOpen.value = true;
  return false;
}

function finishLeave(leave: boolean): void {
  leaveOpen.value = false;
  const target = leaveTarget;
  leaveTarget = undefined;
  if (leave && target) {
    approvedLeaveTarget = target;
    void router.push(target);
  }
}

async function saveAndLeave(): Promise<void> {
  if (await persistDraft(true)) finishLeave(true);
}

function beforeUnload(event: BeforeUnloadEvent): void {
  if (!localChanges.value) return;
  event.preventDefault();
}

onBeforeRouteLeave((to) => confirmLeave(to.fullPath));
onBeforeRouteUpdate((to, from) => {
  if (
    to.params.projectRef !== from.params.projectRef ||
    to.params.environmentRef !== from.params.environmentRef ||
    to.query.draftRef !== from.query.draftRef
  )
    return confirmLeave(to.fullPath);
  return true;
});

watch(
  () => [projectRef.value, environmentRef.value],
  () => {
    activeSection.value = "GENERAL";
    policySection.value = "workspace";
    void initialize();
  },
);
// Переход по якорю внутри того же редактора не должен перезагружать черновик.
watch(() => route.hash, revealTimeouts);
watch(draftReference, (value) => {
  if (value !== serverDraft.value?.ref) void initialize();
});
watch(
  () => input.policy,
  () => {
    policySelected.value = true;
  },
  { deep: true, flush: "sync" },
);
onMounted(() => {
  window.addEventListener("beforeunload", beforeUnload);
  void initialize();
});
onBeforeUnmount(() => {
  window.removeEventListener("beforeunload", beforeUnload);
  finishLeave(false);
  disposed = true;
  cancelImageRequest();
  draftController.abort();
});
</script>

<template>
  <Teleport to="#assistant-form-slot" :disabled="!assistantForm" defer>
    <PageFrame
      class="environment-editor-page"
      :title="current?.name ?? $t('runtime.newEnvironment')"
    >
      <template #actions>
        <div class="environment-editor-actions">
          <button
            class="button button--primary"
            type="button"
            :aria-label="$t('managed.saveDraft')"
            :disabled="busy || !canPublish || !draftEditable || !draftDirty"
            @click="save"
          >
            <Save :size="16" aria-hidden="true" />{{ $t("common.save") }}
          </button>
          <button
            class="button"
            type="button"
            :disabled="busy || !serverDraft || !draftEditable || draftDirty"
            @click="validateDraft"
          >
            <CheckCircle2 :size="16" aria-hidden="true" />{{
              $t("managed.validate")
            }}
          </button>
          <button
            class="button button--primary"
            type="button"
            :disabled="
              busy ||
              !canPublish ||
              !imagePublicationReady ||
              serverDraft?.state !== 'VALID' ||
              !serverDraft?.validationDigest ||
              draftDirty
            "
            @click="preparePublication"
          >
            <Send :size="16" aria-hidden="true" />{{ $t("managed.publish") }}
          </button>
          <details class="environment-secondary-actions">
            <summary class="button">
              <Ellipsis :size="16" aria-hidden="true" />{{
                $t("common.actions")
              }}
            </summary>
            <div class="environment-secondary-actions__menu">
              <RouterLink
                class="button"
                :to="`/projects/${encodeURIComponent(projectRef)}/environments`"
              >
                {{ $t("common.cancel") }}
              </RouterLink>
              <button
                v-if="serverDraft && !draftDirty"
                class="button"
                type="button"
                :disabled="busy"
                @click="preparePublication"
              >
                {{ $t("publicationImpact.restore") }}
              </button>
              <button
                v-if="current && hasEnvironmentAction(current, 'DISABLE')"
                class="button"
                type="button"
                :disabled="busy || localChanges"
                @click="setEnabled(false)"
              >
                <PowerOff :size="16" aria-hidden="true" />{{
                  $t("common.disable")
                }}
              </button>
              <button
                v-if="current && hasEnvironmentAction(current, 'ENABLE')"
                class="button"
                type="button"
                :disabled="busy || localChanges"
                @click="setEnabled(true)"
              >
                <Power :size="16" aria-hidden="true" />{{ $t("common.enable") }}
              </button>
              <button
                v-if="serverDraft && draftEditable"
                class="button button--danger"
                type="button"
                :disabled="busy"
                @click="discardDraftOpen = true"
              >
                <Trash2 :size="16" aria-hidden="true" />{{
                  $t("runtime.discardDraft")
                }}
              </button>
              <button
                v-if="current && hasEnvironmentAction(current, 'DELETE')"
                class="button button--danger"
                type="button"
                :disabled="busy"
                @click="deleteOpen = true"
              >
                <Trash2 :size="16" aria-hidden="true" />{{
                  $t("common.delete")
                }}
              </button>
            </div>
          </details>
        </div>
      </template>

      <section class="environment-draft-state" role="status">
        <strong v-if="localChanges">{{ $t("runtime.localChanges") }}</strong>
        <StatusBadge v-else-if="serverDraft" :state="serverDraft.state" />
        <StatusBadge v-else-if="current" state="PUBLISHED" />
        <StatusBadge v-else state="DRAFT" />
        <span v-if="serverDraft">{{
          $t("managed.revision", { revision: serverDraft.version })
        }}</span>
        <span v-if="serverDraft?.baseVersionRef && serverDraft.baseRevision">
          {{ $t("runtimeOverlay.environmentShortBase") }}:
          {{ serverDraft.baseRevision }}
        </span>
        <span v-if="serverDraft" class="environment-draft-state__saved">
          {{ $t("runtimeOverlay.environmentShortSavedAt") }}:
          <time v-if="serverDraft.savedAt" :datetime="serverDraft.savedAt">{{
            draftSavedAtDisplay
          }}</time>
          <span v-else>{{ draftSavedAtDisplay }}</span>
        </span>
        <details v-if="serverDraft" class="environment-draft-state__details">
          <summary>
            {{ $t("common.details") }}
            <code v-if="serverDraft.validationDigest">{{
              compactIdentifier(serverDraft.validationDigest)
            }}</code>
          </summary>
          <dl>
            <div>
              <dt>{{ $t("runtimeOverlay.environmentBase") }}</dt>
              <dd v-if="serverDraft.baseVersionRef && serverDraft.baseRevision">
                {{ serverDraft.baseRevision }} ·
                <code>{{ serverDraft.baseVersionRef }}</code>
              </dd>
              <dd v-else>
                {{
                  $t(
                    serverDraft.environmentRef
                      ? "runtimeOverlay.environmentBaseUnknown"
                      : "runtimeOverlay.environmentNew",
                  )
                }}
              </dd>
            </div>
            <div>
              <dt>{{ $t("runtimeOverlay.environmentSavedAt") }}</dt>
              <dd>
                <code>{{
                  serverDraft.savedAt ??
                  $t("runtimeOverlay.environmentSavedUnknown")
                }}</code>
              </dd>
            </div>
            <div v-if="serverDraft.validationDigest">
              <dt>{{ $t("runtimeOverlay.environmentValidationDigest") }}</dt>
              <dd>
                <code>{{ serverDraft.validationDigest }}</code>
              </dd>
            </div>
          </dl>
        </details>
        <p
          v-for="diagnostic in serverDraft?.diagnostics"
          :key="diagnostic"
          role="alert"
        >
          {{
            diagnostic === "ENVIRONMENT_VALIDATION_FAILED"
              ? $t("runtime.draftInvalid")
              : $t("runtime.draftValidationFailed")
          }}
        </p>
        <RouterLink
          v-if="serverDraft?.publishedEnvironmentRef"
          :to="`/projects/${encodeURIComponent(projectRef)}/environments/${encodeURIComponent(serverDraft.publishedEnvironmentRef)}`"
          >{{ $t("common.open") }}</RouterLink
        >
      </section>
      <ModalDialog
        v-if="leaveOpen"
        :title="$t('runtime.localChanges')"
        :busy="busy"
        @close="finishLeave(false)"
      >
        <ProblemNotice v-if="problem" :problem="problem" />
        <template #actions>
          <button class="button" :disabled="busy" @click="finishLeave(false)">
            {{ $t("runtime.stay") }}
          </button>
          <button class="button" :disabled="busy" @click="finishLeave(true)">
            {{ $t("runtime.leaveWithoutSaving") }}
          </button>
          <button
            class="button button--primary"
            :disabled="busy || !canPublish || !draftEditable"
            @click="saveAndLeave"
          >
            <Save :size="16" />{{ $t("runtime.saveAndLeave") }}
          </button>
        </template>
      </ModalDialog>
      <ModalDialog
        v-if="discardDraftOpen"
        :title="$t('runtime.discardDraft')"
        :busy="busy"
        @close="discardDraftOpen = false"
      >
        <p>{{ $t("runtime.discardDraftConfirm") }}</p>
        <template #actions
          ><button
            class="button"
            :disabled="busy"
            @click="discardDraftOpen = false"
          >
            {{ $t("common.cancel") }}</button
          ><button
            class="button button--danger"
            :disabled="busy"
            @click="discardDraft"
          >
            {{ $t("runtime.discardDraft") }}
          </button></template
        >
      </ModalDialog>

      <aside v-if="reauthRestored" class="reauth-restored" role="status">
        <ShieldCheck :size="18" aria-hidden="true" />
        <div>
          <strong>{{ $t("runtime.reauthCompleted") }}</strong>
          <p>{{ $t("runtime.reauthExplicitSaveRequired") }}</p>
        </div>
      </aside>

      <AsyncState
        :loading="
          environmentRef
            ? runtime.loading[`environment:${environmentRef}`]
            : false
        "
        :problem="
          environmentRef
            ? runtime.problems[`environment:${environmentRef}`]
            : undefined
        "
        @retry="load"
      >
        <select
          class="environment-section-select"
          :aria-label="$t('runtime.editorSections')"
          v-model="compactSection"
        >
          <template v-for="section in sections" :key="section.id">
            <optgroup
              v-if="section.id === 'POLICY'"
              :label="$t('runtime.section.POLICY')"
            >
              <option v-for="key in policySections" :key="key" :value="key">
                {{ $t("runtime.jump." + key)
                }}{{
                  policyErrors.has(key) ? " · " + $t("runtime.jump.error") : ""
                }}
              </option>
            </optgroup>
            <option v-else :value="section.id">
              {{ $t("runtime.section." + section.id) }}
            </option>
          </template>
        </select>
        <nav
          class="environment-tabs"
          role="tablist"
          :aria-label="$t('runtime.editorSections')"
        >
          <button
            v-for="(section, index) in sections"
            :id="sectionTabId(section.id)"
            :key="section.id"
            class="environment-tab"
            :class="{ 'environment-tab--active': activeSection === section.id }"
            type="button"
            role="tab"
            :aria-selected="activeSection === section.id"
            :aria-controls="sectionPanelId(section.id)"
            :tabindex="activeSection === section.id ? 0 : -1"
            @click="openSection(section.id)"
            @keydown="moveSection($event, index)"
          >
            <component :is="section.icon" :size="16" aria-hidden="true" />
            {{ $t(`runtime.section.${section.id}`) }}
          </button>
        </nav>

        <div class="environment-editor-layout">
          <form
            v-if="activeSection !== 'HISTORY'"
            class="panel environment-editor"
            :class="{
              'environment-editor--policy': activeSection === 'POLICY',
            }"
            novalidate
            @submit.prevent="save"
          >
            <RuntimePolicyNavigation
              v-if="activeSection === 'POLICY'"
              v-model="policySection"
              :errors="policyErrors"
            />
            <fieldset
              class="environment-form-fields"
              :disabled="busy || !draftEditable || !canPublish"
            >
              <section
                v-if="activeSection === 'GENERAL'"
                :id="sectionPanelId('GENERAL')"
                class="editor-section"
                role="tabpanel"
                :aria-labelledby="sectionTabId('GENERAL')"
              >
                <div class="section-header">
                  <div>
                    <h2>{{ $t("runtime.environmentGeneral") }}</h2>
                  </div>
                  <StatusBadge v-if="current" :state="current.state" />
                </div>
                <label class="field">
                  <span>{{ $t("common.name") }}</span>
                  <input
                    v-model="nameFieldValue"
                    name="runtime-environment-name"
                    required
                    maxlength="120"
                  />
                </label>
                <label class="field">
                  <span>{{ $t("common.description") }}</span>
                  <VoiceTextarea
                    v-model="descriptionFieldValue"
                    name="runtime-environment-description"
                    :disabled="busy || !draftEditable || !canPublish"
                    maxlength="1000"
                  />
                </label>
                <div class="safe-summary">
                  <div>
                    <span>{{ $t("runtime.revision") }}</span>
                    <strong>
                      {{
                        current
                          ? `rev ${String(current.currentVersion.revision)}`
                          : $t("runtime.notPublished")
                      }}
                    </strong>
                  </div>
                  <div>
                    <span>{{ $t("runtime.versionDigest") }}</span>
                    <code>{{ versionDigest ?? "—" }}</code>
                  </div>
                  <div>
                    <span>{{ $t("runtime.updatedAt") }}</span>
                    <strong>
                      {{
                        current
                          ? new Date(current.updatedAt).toLocaleString()
                          : "—"
                      }}
                    </strong>
                  </div>
                </div>
              </section>

              <section
                v-else-if="activeSection === 'IMAGE_TOOLS'"
                :id="sectionPanelId('IMAGE_TOOLS')"
                class="editor-section"
                role="tabpanel"
                :aria-labelledby="sectionTabId('IMAGE_TOOLS')"
              >
                <div class="section-header">
                  <div>
                    <h2>{{ $t("runtime.imageAndTools") }}</h2>
                    <p>
                      {{
                        $t(
                          commandsBlocked
                            ? "runtime.filePermissions.limited"
                            : expandedCommandMode
                              ? "runtime.expandedCommands"
                              : "runtime.imageAndToolsHelp",
                        )
                      }}
                    </p>
                  </div>
                </div>
                <label class="field">
                  <span>{{ $t("runtime.exactImage") }}</span>
                  <AsyncEntityPicker
                    v-model="input.imageArtifactRef"
                    :selected="selectedImage"
                    :load-page="loadImagePage"
                    :trigger-label="$t('runtime.exactImage')"
                    :placeholder="$t('runtime.choosePromotedImage')"
                    :search-placeholder="$t('runtime.searchPromotedImage')"
                    @select="selectImage"
                  />
                </label>
                <ProblemNotice v-if="imageProblem" :problem="imageProblem" />
                <article
                  v-if="selectedImage"
                  class="selected-image"
                  :aria-busy="imageLoading"
                >
                  <Boxes :size="22" aria-hidden="true" />
                  <div class="selected-image__content">
                    <div class="selected-image__header">
                      <strong>{{ selectedImage.title }}</strong>
                      <StatusBadge
                        class="selected-image__badge"
                        :state="
                          imageInventoryReady
                            ? 'ACCEPTED'
                            : imageProblem
                              ? 'CONFLICT'
                              : imageLoading
                                ? 'PENDING'
                                : 'UNAVAILABLE'
                        "
                        :label="imageBadgeLabel"
                      />
                    </div>
                    <details class="selected-image__details">
                      <summary>{{ $t("common.details") }}</summary>
                      <p>{{ selectedImage.description }}</p>
                      <code>{{ input.imageArtifactRef }}</code>
                    </details>
                    <RuntimeEnvironmentImageEditorLink
                      v-if="imageEditorTarget && !imageLoading"
                      :resource-scope="{ kind: 'PROJECT', projectRef }"
                      :image="imageEditorTarget"
                      :recipe="imageRecipe"
                      :pinned="
                        imageEditorTarget.artifactRef ===
                        current?.currentVersion.image.artifactRef
                      "
                    />
                  </div>
                </article>

                <button
                  type="button"
                  class="button button--secondary command-settings"
                  @click="showCommandMode"
                >
                  {{ $t("runtime.configureCommands") }}
                </button>
                <RuntimeEnvironmentToolsEditor
                  v-if="!imageProblem"
                  :expanded-mode="expandedCommandMode"
                  :commands-blocked="commandsBlocked"
                  :tools="input.tools"
                  :catalog="verifiedImageTools(imageArtifact)"
                  :inventory-available="imageInventoryReady"
                  :inventory-invalid="imageInventory === 'invalid'"
                  :image-selected="!!input.imageArtifactRef"
                  :loading="imageLoading"
                  :disabled="busy || !draftEditable || !canPublish"
                  @update:tools="input.tools = $event"
                />
              </section>

              <section
                v-else-if="activeSection === 'VALUES'"
                :id="sectionPanelId('VALUES')"
                class="editor-section"
                role="tabpanel"
                :aria-labelledby="sectionTabId('VALUES')"
              >
                <RuntimeEnvironmentFieldListsEditor
                  mode="VALUES"
                  :values="input.values"
                  :secret-bindings="input.secretBindings"
                  :project-ref="projectRef"
                  :disabled="busy || !canPublish || !draftEditable"
                  @update:values="input.values = $event"
                />
              </section>

              <section
                v-else-if="activeSection === 'SECRETS'"
                :id="sectionPanelId('SECRETS')"
                class="editor-section"
                role="tabpanel"
                :aria-labelledby="sectionTabId('SECRETS')"
              >
                <RuntimeEnvironmentFieldListsEditor
                  mode="SECRETS"
                  :values="input.values"
                  :secret-bindings="input.secretBindings"
                  :descriptors="current?.currentVersion.secretDescriptors"
                  :project-ref="projectRef"
                  :disabled="busy || !canPublish || !draftEditable"
                  @update:secret-bindings="input.secretBindings = $event"
                />
              </section>

              <section
                v-else-if="activeSection === 'POLICY'"
                :id="sectionPanelId('POLICY')"
                class="editor-section"
                role="tabpanel"
                :aria-labelledby="sectionTabId('POLICY')"
              >
                <div
                  id="environment-policy-panel"
                  role="tabpanel"
                  :aria-label="$t('runtime.jump.' + policySection)"
                >
                  <RuntimeEnvironmentPolicyFields
                    :policy="input.policy"
                    :section="policySection"
                    @show-commands="showCommandMode"
                    :disabled="busy || !draftEditable || !canPublish"
                    @update:policy="input.policy = $event"
                  />
                </div>
                <label class="policy-selection"
                  ><input
                    v-model="policySelected"
                    id="runtime-environment-policy-selected"
                    name="runtime-environment-policy-selected"
                    type="checkbox"
                  />{{ $t("runtime.includePolicy") }}</label
                >
              </section>

              <section
                v-else
                :id="sectionPanelId('READINESS')"
                class="editor-section"
                role="tabpanel"
                :aria-labelledby="sectionTabId('READINESS')"
              >
                <div class="section-header">
                  <div>
                    <h2>{{ $t("runtime.readiness") }}</h2>
                    <p>{{ $t("runtime.readinessHelp") }}</p>
                  </div>
                </div>
                <div class="readiness-list">
                  <article
                    v-for="check in readiness"
                    :key="check.key"
                    class="readiness-check"
                  >
                    <CheckCircle2
                      v-if="check.state === 'READY'"
                      :size="19"
                      class="readiness-icon readiness-icon--ready"
                      aria-hidden="true"
                    />
                    <CircleAlert
                      v-else
                      :size="19"
                      class="readiness-icon"
                      aria-hidden="true"
                    />
                    <div>
                      <strong>{{
                        $t(`runtime.readinessCheck.${check.key}`)
                      }}</strong>
                    </div>
                    <StatusBadge
                      :state="
                        check.state === 'READY'
                          ? 'READY'
                          : check.state === 'UNAVAILABLE'
                            ? 'UNAVAILABLE'
                            : 'NEEDS_ATTENTION'
                      "
                      :label="$t(`runtime.readinessState.${check.state}`)"
                    />
                  </article>
                </div>
                <section v-if="current" class="effective-preview">
                  <h3>{{ $t("agents.title") }} · {{ boundAgents.length }}</h3>
                  <div
                    v-if="boundAgents.length"
                    ref="boundAgentList"
                    class="chip-list chip-list--cursor"
                  >
                    <span v-for="agent in boundAgents" :key="agent.ref">
                      {{ agent.name }}
                    </span>
                    <span
                      v-if="runtime.environmentAgentCursors[current.ref]"
                      ref="boundAgentSentinel"
                      class="cursor-sentinel"
                      aria-hidden="true"
                    />
                  </div>
                  <p v-else class="secondary-text">{{ $t("common.empty") }}</p>
                </section>
                <details class="environment-summary">
                  <summary>{{ $t("runtime.effectivePolicyPreview") }}</summary>
                  <div class="effective-preview">
                    <div class="section-header">
                      <div>
                        <p>
                          {{
                            $t(
                              publishedPolicy
                                ? "runtime.publishedPolicyHelp"
                                : "runtime.effectivePolicyPreviewHelp",
                            )
                          }}
                        </p>
                      </div>
                      <StatusBadge
                        :state="publishedPolicy ? 'PUBLISHED' : 'DRAFT'"
                        :label="
                          publishedPolicy
                            ? $t('runtime.serverCalculated')
                            : $t('runtime.afterPublish')
                        "
                      />
                    </div>
                    <template v-if="current && publishedPolicy">
                      <dl class="policy-summary">
                        <WorkspaceCommandSummary
                          :version="current.currentVersion"
                        />
                        <div>
                          <dt>{{ $t("runtime.denyByDefault") }}</dt>
                          <dd>{{ $t("common.yes") }}</dd>
                        </div>
                        <div>
                          <dt>{{ $t("runtime.webAccessMode") }}</dt>
                          <dd>
                            {{
                              $t(
                                `runtime.webAccessModeLabel.${publishedPolicy.network.webAccess.mode}`,
                              )
                            }}
                          </dd>
                        </div>
                        <div
                          v-if="
                            publishedPolicy.network.webAccess.excludedDomains
                              ?.length
                          "
                        >
                          <dt>{{ $t("runtime.exclusions") }}</dt>
                          <dd>
                            {{
                              publishedPolicy.network.webAccess.excludedDomains.join(
                                ", ",
                              )
                            }}
                          </dd>
                        </div>
                        <div>
                          <dt>{{ $t("runtime.effectiveEgressRules") }}</dt>
                          <dd>{{ publishedPolicy.network.egress.length }}</dd>
                        </div>
                        <div>
                          <dt>{{ $t("runtime.effectiveVolumes") }}</dt>
                          <dd>{{ publishedPolicy.volumes.length }}</dd>
                        </div>
                      </dl>
                      <div class="digest-grid">
                        <div
                          v-for="(digest, key) in {
                            resources: publishedPolicy.resourcesDigest,
                            volumes: publishedPolicy.volumesDigest,
                            network: publishedPolicy.networkDigest,
                          }"
                          :key="key"
                        >
                          <span>{{ $t(`runtime.policyDigest.${key}`) }}</span>
                          <code>{{ compactIdentifier(digest) }}</code>
                        </div>
                      </div>
                    </template>
                    <p v-else class="secondary-text">
                      {{ $t("runtime.effectivePolicyAfterPublish") }}
                    </p>
                  </div>
                </details>
                <details class="environment-summary">
                  <summary>{{ $t("runtime.safeEffectivePreview") }}</summary>
                  <section class="effective-preview">
                    <p>{{ $t("runtime.safeEffectivePreviewHelp") }}</p>
                    <dl>
                      <div>
                        <dt>{{ $t("runtime.revision") }}</dt>
                        <dd>
                          {{
                            current
                              ? `rev ${String(current.currentVersion.revision)}`
                              : $t("runtime.notPublished")
                          }}
                        </dd>
                      </div>
                      <div>
                        <dt>{{ $t("runtime.versionDigest") }}</dt>
                        <dd>
                          <code>{{ versionDigest ?? "—" }}</code>
                        </dd>
                      </div>
                      <div>
                        <dt>{{ $t("runtime.variables") }}</dt>
                        <dd>{{ input.values.length }}</dd>
                      </div>
                      <div>
                        <dt>{{ $t("runtime.secretReferences") }}</dt>
                        <dd>{{ input.secretBindings.length }}</dd>
                      </div>
                      <div>
                        <dt>{{ $t("runtime.exactImage") }}</dt>
                        <dd>
                          <code>{{ input.imageArtifactRef || "—" }}</code>
                        </dd>
                      </div>
                      <div>
                        <dt>
                          {{
                            $t(
                              expandedCommandMode
                                ? "runtime.commandMode"
                                : "runtime.verifiedTools",
                            )
                          }}
                        </dt>
                        <dd>
                          {{
                            expandedCommandMode
                              ? $t(
                                  `runtime.commandModes.${expandedCommandMode}`,
                                )
                              : input.tools.length
                          }}
                        </dd>
                      </div>
                      <div>
                        <dt>{{ $t("runtime.resources") }}</dt>
                        <dd>
                          {{ effectiveResources.cpuRequestMilli }}/{{
                            effectiveResources.cpuLimitMilli
                          }}m CPU · {{ effectiveResources.memoryRequestMib }}/{{
                            effectiveResources.memoryLimitMib
                          }}
                          MiB ·
                          {{ $t("runtime.ephemeralStorageRequest") }}
                          {{ effectiveResources.ephemeralStorageRequestMib }} ·
                          {{ $t("runtime.ephemeralStorageLimit") }}
                          {{ effectiveResources.ephemeralStorageLimitMib }}
                        </dd>
                      </div>
                      <div>
                        <dt>{{ $t("runtime.ephemeralVolumes") }}</dt>
                        <dd>{{ input.policy.volumes.length }}</dd>
                      </div>
                      <div>
                        <dt>{{ $t("runtime.networkPolicy") }}</dt>
                        <dd>
                          {{ $t("runtime.denyByDefault") }} ·
                          {{ input.policy.networkDestinations.length }}
                        </dd>
                      </div>
                    </dl>
                    <p
                      v-if="!publishedPolicy"
                      class="boundary-note"
                      role="note"
                    >
                      <CircleAlert :size="17" aria-hidden="true" />
                      {{ $t("runtime.effectivePolicyAfterPublish") }}
                    </p>
                  </section>
                </details>
              </section>

              <ul
                v-if="preparationProblems.length"
                class="validation-list validation-list--preparation"
                :aria-label="$t('runtime.environmentPreparation')"
              >
                <li v-for="item in preparationProblems" :key="item.field">
                  {{
                    item.field === "imageArtifactRef" &&
                    activeSection !== "IMAGE_TOOLS"
                      ? $t("runtime.environmentImagePreparation")
                      : $t(item.message)
                  }}
                </li>
              </ul>
              <ul
                v-if="validationErrors.length"
                ref="validationList"
                tabindex="-1"
                class="validation-list"
                role="alert"
              >
                <li
                  v-for="item in validationErrors"
                  :key="`${item.field}:${item.message}`"
                >
                  <template v-if="item.message === 'runtime.timeoutRangeError'">
                    {{ $t("runtime." + item.field.split(".").at(-1)) }} ·
                    {{ $t("runtime.durationRangeError") }}
                  </template>
                  <template v-else>{{ $t(item.message) }}</template>
                </li>
              </ul>
              <ProblemNotice v-if="problem" :problem="problem" />
              <section
                v-if="problem?.kind === 'conflict'"
                class="conflict-panel"
              >
                <p>{{ $t("runtime.environmentConflict") }}</p>
                <button class="button" type="button" @click="load">
                  {{ $t("runtime.reload") }}
                </button>
              </section>
            </fieldset>
          </form>

          <section
            v-else
            :id="sectionPanelId('HISTORY')"
            role="tabpanel"
            :aria-labelledby="sectionTabId('HISTORY')"
          >
            <aside class="panel revision-panel">
              <div class="section-header">
                <div>
                  <h2>{{ $t("runtime.revisionHistory") }}</h2>
                  <p>{{ $t("runtime.revisionHistoryHelp") }}</p>
                </div>
              </div>
              <div
                v-if="versions.length"
                ref="versionList"
                class="revision-scroll"
                :aria-busy="
                  environmentRef
                    ? runtime.loading[`environment-versions:${environmentRef}`]
                    : false
                "
              >
                <article v-for="version in versions" :key="version.ref">
                  <div class="revision-meta">
                    <div class="revision-summary">
                      <strong>rev {{ version.revision }}</strong>
                      <small>{{
                        new Date(version.createdAt).toLocaleString()
                      }}</small>
                    </div>
                    <code :title="version.digest">{{
                      compactIdentifier(version.digest)
                    }}</code>
                  </div>
                  <div class="revision-actions">
                    <button
                      v-if="
                        version.ref !== current?.currentVersion.ref &&
                        current &&
                        hasEnvironmentAction(current, 'ROLLBACK')
                      "
                      class="icon-button"
                      type="button"
                      :disabled="busy || localChanges"
                      :title="$t('runtime.rollback')"
                      :aria-label="$t('runtime.rollback')"
                      @click="rollback(version.ref)"
                    >
                      <RotateCcw :size="18" aria-hidden="true" />
                    </button>
                    <StatusBadge
                      v-else-if="version.ref === current?.currentVersion.ref"
                      state="ACTIVE"
                    />
                    <button
                      class="icon-button"
                      type="button"
                      :disabled="busy"
                      :title="$t('impact.inspect')"
                      :aria-label="$t('impact.inspect')"
                      @click="impactVersionRef = version.ref"
                    >
                      <Link2 :size="18" aria-hidden="true" />
                    </button>
                  </div>
                </article>
                <div
                  v-if="
                    environmentRef &&
                    runtime.environmentVersionCursors[environmentRef]
                  "
                  ref="versionSentinel"
                  class="revision-sentinel"
                  aria-hidden="true"
                />
                <p
                  v-if="
                    environmentRef &&
                    runtime.loading[`environment-versions:${environmentRef}`]
                  "
                  class="secondary-text revision-loading"
                  role="status"
                >
                  {{ $t("common.loading") }}
                </p>
              </div>
              <p v-else class="secondary-text">
                {{ $t("runtime.revisionHistoryEmpty") }}
              </p>
            </aside>
          </section>
        </div>
      </AsyncState>
    </PageFrame>
    <ModalDialog
      v-if="publicationPlan"
      :title="$t('publicationImpact.title')"
      size="lg"
      :busy="busy"
      @close="publicationPlan = undefined"
    >
      <ProblemNotice v-if="problem" :problem="problem" />
      <button
        v-if="publicationUnknown"
        type="button"
        class="button"
        :disabled="busy"
        @click="recoverPublication"
      >
        {{ $t("common.refresh") }}
      </button>
      <button
        v-if="publicationUnknown && publicationAttempt"
        type="button"
        class="button"
        :disabled="busy"
        @click="retryPublication"
      >
        {{ $t("publicationImpact.retryOriginal") }}
      </button>
      <PublicationImpactSelection
        :plan="publicationPlan"
        :busy="busy || publicationUnknown"
        :consumer-names="impactConsumerNames"
        @publish="publish"
      />
    </ModalDialog>
    <EnvironmentImpactDialog
      v-if="impactVersionRef && environmentRef"
      :key="`${environmentRef}:${impactVersionRef}`"
      :environment-ref="environmentRef"
      :version-ref="impactVersionRef"
      @close="impactVersionRef = undefined"
    />
    <ModalDialog
      v-if="deleteOpen && current"
      :title="`${t('common.delete')} «${current.name}»?`"
      :busy="busy"
      size="md"
      @close="deleteOpen = false"
    >
      <div class="environment-delete-confirmation">
        <Trash2 :size="24" aria-hidden="true" />
        <div>
          <strong>{{ current.name }}</strong>
          <p>{{ current.description }}</p>
          <StatusBadge :state="current.state" />
        </div>
      </div>
      <template #actions>
        <button
          class="button"
          type="button"
          :disabled="busy"
          @click="deleteOpen = false"
        >
          {{ t("common.cancel") }}
        </button>
        <button
          class="button button--danger"
          type="button"
          :disabled="busy"
          @click="remove"
        >
          <Trash2 :size="16" aria-hidden="true" />
          {{ t("common.delete") }}
        </button>
      </template>
    </ModalDialog>
  </Teleport>
</template>

<style scoped>
.environment-form-fields {
  display: contents;
  border: 0;
  margin: 0;
  padding: 0;
  min-width: 0;
}
.environment-draft-state {
  display: flex;
  gap: 8px 12px;
  align-items: center;
  flex-wrap: wrap;
  min-width: 0;
}
.environment-editor-actions {
  display: flex;
  min-width: 0;
  gap: 8px;
  flex-wrap: wrap;
  align-items: center;
}
.environment-editor-actions > .button,
.environment-secondary-actions > summary.button {
  min-height: var(--control-height, 32px);
  height: var(--control-height, 32px);
  flex: 0 0 auto;
}
.environment-secondary-actions {
  position: relative;
  min-width: 0;
}
.environment-secondary-actions > summary {
  list-style: none;
}
.environment-secondary-actions > summary::-webkit-details-marker {
  display: none;
}
.environment-secondary-actions__menu {
  position: absolute;
  z-index: 20;
  top: calc(100% + 6px);
  right: 0;
  display: grid;
  width: min(280px, calc(100vw - 32px));
  max-height: 320px;
  overflow-y: auto;
  gap: 6px;
  padding: 8px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
  box-shadow: var(--floating-shadow, 0 8px 20px #0002);
}
.environment-secondary-actions__menu .button {
  justify-content: flex-start;
  min-width: 0;
  min-height: var(--control-height, 32px);
  white-space: normal;
  text-align: left;
}
.environment-draft-state__saved {
  color: var(--text-secondary);
  font-size: 12px;
}
.environment-draft-state__details {
  min-width: 0;
  max-width: 100%;
  color: var(--text-secondary);
  font-size: 12px;
}
.environment-draft-state__details summary {
  cursor: pointer;
}
.environment-draft-state__details[open] {
  flex-basis: 100%;
}
.environment-draft-state__details dl {
  display: grid;
  gap: 8px;
  margin: 8px 0;
}
.environment-draft-state__details dl > div {
  display: grid;
  grid-template-columns: minmax(150px, 0.5fr) minmax(0, 1fr);
  gap: 4px 12px;
}
.environment-draft-state__details dd {
  min-width: 0;
  margin: 0;
}
.environment-draft-state > p[role="alert"] {
  flex-basis: 100%;
  margin: 0;
}
.environment-draft-state code {
  overflow-wrap: anywhere;
  min-width: 0;
}
.policy-selection {
  border-top: 1px solid var(--hairline);
  padding-top: 12px;
  color: var(--text-secondary);
  font-size: 0.875rem;
  display: flex;
  align-items: center;
  gap: 8px;
}
.reauth-restored {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 12px 14px;
  border: 1px solid var(--success-border, #9ed5b3);
  border-radius: 7px;
  background: var(--success-soft, #edf8f1);
  color: var(--text);
}
.reauth-restored p {
  margin: 3px 0 0;
  color: var(--text-secondary);
}
.environment-section-select {
  display: none;
}
.environment-summary {
  border-top: 1px solid var(--border);
  padding-top: 12px;
  min-width: 0;
}
.environment-summary summary {
  font-weight: 600;
  cursor: pointer;
  color: var(--accent-strong);
}
.environment-summary[open] summary {
  margin-bottom: 12px;
}
#environment-policy-panel {
  min-width: 0;
}
.environment-tabs {
  display: flex;
  overflow-x: auto;
  border-bottom: 1px solid var(--border);
}
.environment-tab {
  display: inline-flex;
  min-height: 44px;
  flex: 0 0 auto;
  align-items: center;
  gap: 7px;
  padding: 0 14px;
  border: 0;
  border-bottom: 2px solid transparent;
  background: transparent;
  color: var(--text-secondary);
  cursor: pointer;
}
.environment-tab--active {
  border-bottom-color: var(--accent);
  color: var(--accent);
  font-weight: 600;
}
.environment-editor-page :deep(.section-header) {
  margin: 0;
}
.environment-editor-page {
  container: environment-editor-page / inline-size;
}
.environment-editor-layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  max-width: 1140px;
  margin-top: 16px;
  gap: 16px;
  align-items: start;
}
.environment-delete-confirmation {
  display: grid;
  grid-template-columns: 32px minmax(0, 1fr);
  align-items: start;
  gap: 12px;
}
.environment-delete-confirmation > svg {
  color: var(--danger);
}
.environment-delete-confirmation p {
  margin: 5px 0 10px;
  color: var(--text-secondary);
}
.command-settings {
  justify-self: start;
}
.environment-editor {
  display: grid;
  min-width: 0;
  align-content: start;
  gap: 20px;
}
.environment-editor--policy {
  grid-template-columns: 196px minmax(0, 1fr);
  align-items: start;
}
.environment-editor--policy > .environment-form-fields > :not(.editor-section) {
  grid-column: 2;
}
.editor-section {
  min-width: 0;
  grid-template-columns: minmax(0, 1fr);
  display: grid;
  align-content: start;
  gap: 16px;
}
.section-header {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: 14px;
}
.section-header h2,
.section-header h3,
.section-header p,
.capability-row p,
.readiness-check p {
  margin: 0;
}
.section-header p,
.capability-row p,
.readiness-check p,
.secondary-text {
  color: var(--text-secondary);
}
.safe-summary {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 1px;
  overflow: hidden;
  border: 1px solid var(--border);
  border-radius: 7px;
  background: var(--border);
}
.safe-summary > div {
  display: grid;
  gap: 6px;
  padding: 13px;
  background: var(--surface);
}
.safe-summary span,
.secret-safe-meta dt,
.effective-preview dt {
  color: var(--text-secondary);
  font-size: 0.78rem;
}
.environment-fields,
.capability-list,
.readiness-list,
.volume-list,
.destination-list {
  display: grid;
  gap: 10px;
}
.policy-group {
  display: grid;
  gap: 14px;
  padding-bottom: 18px;
  border-bottom: 1px solid var(--hairline);
}
.policy-group:last-of-type {
  padding-bottom: 0;
  border-bottom: 0;
}
.resource-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}
.resource-grid .field small,
.access-toggle small,
.volume-mount span {
  color: var(--text-secondary);
}
</style>

<style scoped src="../features/runtime/runtime-policy-rows.css"></style>

<style scoped>
.access-toggle {
  display: flex;
  align-items: flex-start;
  gap: 11px;
  padding: 13px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
  cursor: pointer;
}
.access-toggle > span {
  display: grid;
  gap: 4px;
}
.policy-summary,
.digest-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}
.digest-grid > div {
  display: grid;
  min-width: 0;
  gap: 4px;
  padding: 10px;
  border: 1px solid var(--border);
  border-radius: 7px;
  background: var(--surface);
}
.digest-grid span {
  color: var(--text-secondary);
  font-size: 0.78rem;
}
.environment-field-row {
  display: grid;
  grid-template-columns: minmax(190px, 0.45fr) minmax(260px, 1fr) 36px;
  gap: 10px;
  align-items: end;
}
.capability-row,
.readiness-check {
  display: grid;
  grid-template-columns: 24px minmax(0, 1fr) auto;
  gap: 12px;
  align-items: start;
  padding: 14px 0;
  border-bottom: 1px solid var(--hairline);
}
.selected-image {
  display: grid;
  grid-template-columns: 22px minmax(0, 1fr);
  align-items: start;
  gap: 12px;
  padding: 14px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
}
.selected-image__content {
  min-width: 0;
}
.selected-image__header {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  gap: 8px 12px;
}
.selected-image__header > strong {
  flex: 1 1 180px;
  min-width: 0;
  overflow-wrap: anywhere;
}
.selected-image__badge {
  flex: 0 1 auto;
  min-width: 0;
  max-width: 100%;
  white-space: normal;
  overflow-wrap: anywhere;
}
.selected-image__details {
  min-width: 0;
  margin-top: 6px;
  font-size: 12px;
}
.selected-image__details > summary {
  cursor: pointer;
}
.selected-image p {
  margin: 3px 0 0;
  color: var(--text-secondary);
  overflow-wrap: anywhere;
}
.selected-image code {
  display: block;
  overflow-wrap: anywhere;
  margin-top: 6px;
  color: var(--text-secondary);
  white-space: normal;
}
.capability-row > svg,
.readiness-icon {
  color: var(--subtle);
}
.readiness-icon--ready {
  color: var(--success);
}
.boundary-note,
.secret-warning {
  display: flex;
  align-items: flex-start;
  gap: 9px;
  padding: 11px 12px;
  border: 1px solid var(--warning);
  border-radius: 7px;
  background: var(--warning-soft);
  color: var(--warning);
}
.secret-descriptor {
  display: grid;
  gap: 12px;
  padding: 14px 0;
  border-bottom: 1px solid var(--border);
}
.secret-binding-fields {
  display: grid;
  grid-template-columns: minmax(190px, 0.4fr) minmax(280px, 1fr);
  gap: 10px;
  align-items: end;
}
.secret-safe-meta,
.effective-preview dl {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px 18px;
  margin: 0;
}
.secret-safe-meta > div,
.effective-preview dl > div {
  display: grid;
  gap: 4px;
}
.secret-safe-meta dd,
.effective-preview dd {
  margin: 0;
}
.mono-input,
code {
  font-family: var(--font-mono);
}
.effective-preview {
  display: grid;
  gap: 12px;
  padding-top: 4px;
}
.chip-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.chip-list--cursor {
  max-height: 240px;
  overflow: auto;
}
.chip-list .cursor-sentinel {
  min-height: 1px;
  padding: 0;
  border: 0;
}
.chip-list span {
  padding: 4px 7px;
  border-radius: 5px;
  background: var(--canvas);
}
.validation-list {
  padding: 12px 12px 12px 30px;
  border: 1px solid var(--danger);
  border-radius: 7px;
  background: var(--danger-soft);
  color: var(--danger);
}
.validation-list--preparation {
  border-color: var(--border);
  background: var(--panel);
  color: var(--muted);
}
.conflict-panel {
  padding: 12px;
  border: 1px solid var(--warning);
  border-radius: 7px;
  background: var(--warning-soft);
}
.revision-panel {
  display: grid;
  gap: 14px;
}
.revision-scroll {
  max-height: max(220px, calc(100dvh - 350px));
  overflow-y: auto;
}
.revision-sentinel {
  min-height: 1px;
}
.revision-scroll > article {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 6px;
  padding: 10px 0;
  border-bottom: 1px solid var(--hairline);
}
.revision-meta {
  display: grid;
  gap: 3px;
  min-width: 0;
}
.revision-summary {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 3px 10px;
}
.revision-actions {
  display: flex;
  justify-content: flex-end;
  align-items: center;
  gap: 6px;
  min-width: 0;
}
.revision-actions > .icon-button {
  flex-shrink: 0;
}
.revision-loading {
  padding: 10px 0;
  text-align: center;
}
.revision-panel small,
.revision-panel code {
  display: block;
  min-width: 0;
  overflow-wrap: anywhere;
}
.revision-panel small,
.revision-panel code {
  margin: 0;
  color: var(--text-secondary);
}
.icon-button--danger {
  color: var(--danger);
}
@container environment-editor-page (width >= 590px) {
  .revision-scroll > article {
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: center;
    padding: 12px;
  }
}
@container environment-editor-page (790px <= width < 960px) {
  .environment-tab {
    padding: 0 7px;
    gap: 4px;
  }
}
@container environment-editor-page (width < 790px) {
  .environment-editor--policy {
    grid-template-columns: minmax(0, 1fr);
    gap: 14px;
  }
  .environment-editor--policy
    > .environment-form-fields
    > :not(.editor-section) {
    grid-column: 1;
  }
  .environment-tabs {
    display: none;
  }
  .environment-section-select {
    display: block;
    width: 100%;
    margin-top: 8px;
    font-weight: 600;
    min-height: 42px;
  }
  .environment-editor-layout {
    margin-top: 10px;
  }
}
@container environment-editor-page (width < 966px) {
  .volume-row {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .volume-row .icon-button {
    justify-self: end;
  }
}
@media (max-width: 700px) {
  .environment-editor-actions {
    width: 100%;
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 6px;
  }
  .environment-editor-actions > .button,
  .environment-secondary-actions > summary.button {
    width: 100%;
    min-width: 0;
    padding-inline: 8px;
    justify-content: center;
  }
  .environment-draft-state__details dl > div {
    grid-template-columns: minmax(0, 1fr);
  }
  .environment-field-row,
  .secret-binding-fields,
  .safe-summary,
  .secret-safe-meta,
  .effective-preview dl,
  .resource-grid,
  .volume-row,
  .policy-summary,
  .digest-grid {
    grid-template-columns: 1fr;
  }
  .capability-row {
    grid-template-columns: 24px minmax(0, 1fr);
  }
  .readiness-check {
    grid-template-columns: minmax(0, 1fr) auto;
    gap: 8px;
    align-items: center;
    padding: 9px 0;
  }
  .readiness-check .readiness-icon {
    display: none;
  }
  .capability-row .status-badge {
    grid-column: 2;
    justify-self: start;
  }
}
</style>
