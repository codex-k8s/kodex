<script setup lang="ts">
import {
  Archive,
  Bot,
  Box,
  ChevronDown,
  Hammer,
  Maximize2,
  Link2,
  PackageCheck,
  RotateCcw,
  ShieldCheck,
  Square,
  TerminalSquare,
} from "@lucide/vue";
import {
  computed,
  nextTick,
  onBeforeUnmount,
  onMounted,
  ref,
  shallowRef,
  useId,
  watch,
} from "vue";
import { useI18n } from "vue-i18n";
import { useProblemMessage } from "@/shared/ui/problem-message";
import { useRoute, useRouter } from "vue-router";
import { environmentImageRevision } from "@/features/runtime/environment-image-editor-link";

import WorkspaceCatalogEditor from "./WorkspaceCatalogEditor.vue";
import RoleImageSourceLayers from "@/features/role-images/RoleImageSourceLayers.vue";
import RoleImageDockerfileEditor from "@/features/role-images/RoleImageDockerfileEditor.vue";
import { revisionSource, reviewDockerfileBase } from "./source-layers";
import RoleImageLineage from "./RoleImageLineage.vue";
import RoleImageAdmissionFailureNotice from "./RoleImageAdmissionFailureNotice.vue";
import RoleImageAdmissionRejectionNotice from "./RoleImageAdmissionRejectionNotice.vue";
import RoleImageVulnerabilityReportWorkspace from "./RoleImageVulnerabilityReportWorkspace.vue";
import { currentRoleImageAdmissionRejected } from "./admission-rejection";
import { currentRoleImageAdmissionFailure } from "./admission-failure";
import ConfigurationCopyDialog from "@/features/managed-configurations/ConfigurationCopyDialog.vue";
import { verifiedImageInventoryAvailable } from "@/shared/lib/verified-image-tools";
import { recipeCopySource } from "@/features/managed-configurations/copy-source";
import type {
  ManagedConfiguration,
  RoleImageRecipe,
} from "@/shared/api/generated/openapi/types.gen";
import {
  buildIsActive,
  buildRevisionIdentity,
  canPromoteRoleImage,
  canRequestBuild,
  latestBuild,
  roleImageState,
  validateDockerfile,
} from "@/features/role-images/model";
import { useRoleImagesStore } from "@/features/role-images/store";
import { usePlatformStore } from "@/features/platform/store";
import { requestAssistantRoleImageBuildDebug } from "@/features/assistant/events";
import ModalDialog from "@/shared/ui/ModalDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import CodeDiff from "@/shared/ui/CodeDiff.vue";
import CodeEditor from "@/shared/ui/CodeEditor.vue";
import { useServerMessage } from "@/shared/ui/server-message";
import LocalEntityPicker from "@/shared/ui/LocalEntityPicker.vue";
import { useCursorInfiniteScroll } from "@/shared/ui/async-entity-picker";
import { useAdaptiveCursorPageSize } from "@/shared/ui/cursor-list";
import { requestConfirmation } from "@/shared/ui/confirmation";
import { requireRuntimeOrganizationRef } from "@/features/runtime/resource-scope";
import {
  roleImageScopeKey,
  roleImageCatalogPath,
  assertRoleImageResourceIdentity,
  type RoleImageResourceScope,
} from "./resource-scope";

const props = defineProps<{
  projectRef?: string;
  organizationScope?: Extract<RoleImageResourceScope, object>;
  recipeRef?: string;
}>();
const resourceScope = computed<RoleImageResourceScope>(() => {
  if (props.organizationScope) return props.organizationScope;
  if (!props.projectRef)
    throw new Error("Role image editor project scope is unavailable");
  return props.projectRef;
});
const scopeKey = computed(() => roleImageScopeKey(resourceScope.value));
const catalogPath = computed(() => roleImageCatalogPath(resourceScope.value));
const { t } = useI18n();
const problemMessage = useProblemMessage();
const localizeServerMessage = useServerMessage();
const router = useRouter();
const route = useRoute();
const linkedImageRevision = computed(() =>
  environmentImageRevision(route.query, props.recipeRef),
);
const store = useRoleImagesStore();
const platform = usePlatformStore();
const fieldNamePrefix = `role-image-${useId()}`;
const name = ref("");
const roleDefinitionRef = ref("");
const environmentKey = ref("");
const dockerfile = ref("");
const editBaseline = shallowRef<RoleImageRecipe>();
const loadingForm = ref(false);
const diffOpen = ref(false);
const templateConfirmationPending = ref(false);
const programSelection = ref<{
  generation: number;
  tools: RoleImageRecipe["declaredTools"];
}>();
const buildsExpanded = ref(false);
const reusedVersion = ref<number>();
const revisionsExpanded = ref(false);
const revisionRoot = ref<HTMLElement>();
const revisionSentinel = ref<HTMLElement>();
const vulnerabilityReportRoot = ref<HTMLDetailsElement>();
const openedBuildSources = ref(new Set<string>());
function toggleBuildSource(ref: string, event: Event): void {
  const details = event.currentTarget;
  if (!(details instanceof HTMLDetailsElement)) return;
  if (details.open) openedBuildSources.value.add(ref);
  else openedBuildSources.value.delete(ref);
}
const confirmationAction = ref<"ARCHIVE" | "RESTORE">();
const promotionPending = ref(false);
const copyOpen = ref(false);
const copySource = computed(() =>
  recipe.value && !props.organizationScope
    ? recipeCopySource(recipe.value)
    : undefined,
);
function copied(configuration: ManagedConfiguration): void {
  copyOpen.value = false;
  void router.push({
    name: "configuration",
    params: { kind: configuration.kind, configurationRef: configuration.ref },
    query: { projectRef: configuration.projectRef },
  });
}
const recipe = computed(() => {
  const value = props.recipeRef ? store.recipes[props.recipeRef] : undefined;
  if (!value) return undefined;
  try {
    assertRoleImageResourceIdentity(
      resourceScope.value,
      value,
      requireRuntimeOrganizationRef(platform.bootstrap?.organizationRef),
    );
    return value;
  } catch {
    return undefined;
  }
});
const recipeDisplayName = computed(() =>
  recipe.value ? localizeServerMessage(recipe.value.name) : t("roleImages.new"),
);
const entityLabel = computed(() =>
  t(
    recipe.value?.scopeKind === "ORGANIZATION"
      ? "roleImages.assistantEntity"
      : "roleImages.entity",
  ),
);
const nameFieldValue = computed({
  get: () =>
    recipe.value && !recipe.value.nextActions.includes("UPDATE")
      ? recipeDisplayName.value
      : name.value,
  set: (value: string) => {
    name.value = value;
  },
});
const sourceVisible = computed(() =>
  recipe.value
    ? recipe.value.sourceAvailable &&
      typeof recipe.value.environment.dockerfile === "string"
    : !props.recipeRef && store.createAllowed[scopeKey.value] === true,
);
const builds = computed(() =>
  props.recipeRef ? (store.builds[props.recipeRef] ?? []) : [],
);
const currentBuild = computed(() => latestBuild(builds.value));
const artifact = computed(() =>
  props.recipeRef ? store.artifacts[props.recipeRef] : undefined,
);
const currentArtifact = computed(() =>
  currentBuild.value?.stage === "COMPLETED" &&
  currentBuild.value.recipeRef === recipe.value?.ref &&
  currentBuild.value.recipeGeneration === recipe.value.generation &&
  artifact.value?.recipeRef === recipe.value.ref &&
  artifact.value.buildRef === currentBuild.value.ref &&
  artifact.value.recipeGeneration === currentBuild.value.recipeGeneration
    ? artifact.value
    : undefined,
);
const declaredTools = computed(
  () =>
    recipe.value?.declaredTools ?? currentArtifact.value?.declaredTools ?? [],
);
const admissionFailure = computed(() =>
  currentRoleImageAdmissionFailure(
    recipe.value,
    currentBuild.value,
    props.recipeRef ? store.admissionFailures[props.recipeRef] : undefined,
  ),
);
const admissionRejected = computed(
  () =>
    !admissionFailure.value &&
    currentRoleImageAdmissionRejected(
      recipe.value,
      currentBuild.value,
      artifact.value,
    ),
);
const rejectedWithScannerEvidence = computed(
  () =>
    admissionRejected.value &&
    [
      currentArtifact.value?.sbomSha256,
      currentArtifact.value?.vulnerabilityEvidenceSha256,
    ].every(
      (digest) => typeof digest === "string" && /^[a-f0-9]{64}$/.test(digest),
    ),
);
const revisions = computed(() =>
  props.recipeRef ? (store.revisions[props.recipeRef] ?? []) : [],
);
const revisionSources = computed(
  () =>
    new Map(
      revisions.value.map((revision) => [
        revision.ref,
        revisionSource(revision, builds.value),
      ]),
    ),
);
const currentSource = computed(() => {
  const build = currentBuild.value;
  return build?.sourceAvailable &&
    build.recipeRef === recipe.value?.ref &&
    build.recipeGeneration === recipe.value.generation &&
    build.dockerfile === dockerfile.value &&
    recipe.value.environment.environmentKey === environmentKey.value
    ? build.generatedDockerfile
    : undefined;
});
const revisionPageSize = useAdaptiveCursorPageSize({
  container: revisionRoot,
  itemSelector: ".revision-row",
  itemCount: () => revisions.value.length,
  estimatedViewportHeight: 520,
  estimatedItemHeight: 96,
  minimum: 6,
  maximum: 100,
});
useCursorInfiniteScroll({
  cursor: () => recipe.value && store.revisionNextPageToken[recipe.value.ref],
  contextKey: () => recipe.value?.ref ?? "",
  root: revisionRoot,
  sentinel: revisionSentinel,
  enabled: () =>
    !store.problem &&
    Boolean(recipe.value && store.revisionNextPageToken[recipe.value.ref]) &&
    !store.loadingDetail &&
    !store.loadingMoreRevisions,
  loadMore: () =>
    recipe.value &&
    store.loadMoreRevisions(
      resourceScope.value,
      recipe.value.ref,
      revisionPageSize.value,
    ),
});
const promotionReceipt = computed(() => {
  const current = currentArtifact.value;
  if (!current) return;
  const receipt = store.promotionReceipts[current.recipeRef];
  return receipt?.imageArtifactRef === current.ref &&
    receipt.recipeRef === current.recipeRef &&
    receipt.provenanceSha256 === current.provenanceSha256 &&
    receipt.manifestDigest === current.manifestDigest
    ? receipt
    : undefined;
});
const promotionVisualState = computed(() => {
  const current = currentArtifact.value;
  if (admissionFailure.value) return "FAILED";
  if (
    current?.admissionVerdict === "REJECTED" ||
    current?.promotionState === "REJECTED"
  )
    return "REJECTED";
  if (current?.admissionVerdict !== "ACCEPTED") return "PENDING";
  if (
    recipe.value?.promotedImageReady &&
    recipe.value.activeImageArtifactRef === current.ref
  )
    return "PROMOTED";
  const receipt = promotionReceipt.value;
  if (receipt?.state === "FAILED") return "FAILED";
  if (
    receipt?.state === "PROMOTING" ||
    receipt?.state === "PROMOTED" ||
    current.promotionState === "CLAIMED" ||
    current.promotionState === "AUTHORIZED"
  )
    return "PROMOTING";
  if (current.promotionRequested || receipt?.state === "QUEUED")
    return current.promotionState === "PROMOTED" ? "PROMOTING" : "QUEUED";
  return "PENDING";
});
const promotionLabel = computed(() => {
  if (admissionFailure.value) return t("roleImages.promotionBlockedByFailure");
  if (promotionVisualState.value === "REJECTED")
    return t("roleImages.promotionBlockedByAdmission");
  if (promotionVisualState.value !== "PENDING")
    return t(`states.${promotionVisualState.value}`);
  if (currentArtifact.value?.admissionVerdict === "ACCEPTED")
    return t("roleImages.awaitingPromotion");
  return undefined;
});
const summaryStatus = computed<{ state: string; label?: string }>(() => {
  if (!recipe.value) return { state: "PENDING" };
  if (admissionFailure.value)
    return { state: "FAILED", label: t("roleImages.admissionFailed") };
  const state = roleImageState(recipe.value, currentBuild.value);
  if (state !== "COMPLETED" && state !== "PROMOTED") return { state };
  if (currentArtifact.value?.admissionVerdict === "REJECTED")
    return { state: "REJECTED", label: t("roleImages.admissionRejected") };
  if (currentArtifact.value?.admissionVerdict !== "ACCEPTED")
    return { state: "PENDING", label: t("roleImages.awaitingAdmission") };
  return { state: promotionVisualState.value, label: promotionLabel.value };
});
const dependencies = computed(() =>
  props.recipeRef ? (store.dependencies[props.recipeRef] ?? []) : [],
);
const selectedEnvironment = computed(() =>
  store.environments.find((item) => item.key === environmentKey.value),
);
const baseReview = computed(() =>
  reviewDockerfileBase(
    dockerfile.value,
    selectedEnvironment.value?.dockerfileTemplate,
  ),
);
const dockerfileBaseChanged = computed(() => baseReview.value.changed);
const showPortableAction = computed(() =>
  Boolean(
    baseReview.value.portable &&
    baseReview.value.update &&
    selectedEnvironment.value?.available &&
    sourceVisible.value &&
    (!recipe.value || recipe.value.nextActions.includes("UPDATE")),
  ),
);
const templateAction = computed(() =>
  showPortableAction.value
    ? t("roleImages.usePortableReference")
    : baseReview.value.update
      ? t("roleImages.updateDockerfilePins")
      : t("roleImages.applyDockerfileTemplate"),
);
const historicalDockerfileBase = computed(() => {
  const saved = recipe.value?.environment;
  return (
    dockerfileBaseChanged.value &&
    saved !== undefined &&
    saved.environmentKey === environmentKey.value &&
    saved.dockerfile === dockerfile.value
  );
});
const saveHelp = computed(() => {
  if (baseReview.value.portable) {
    return t(
      showPortableAction.value
        ? "roleImages.portableReferenceHelp"
        : "roleImages.portableReferenceManual",
    );
  }
  if (historicalDockerfileBase.value)
    return t("roleImages.historicalDockerfileBase");
  return t(
    recipe.value ? "roleImages.saveAndBuildHelp" : "roleImages.createHelp",
  );
});
const dockerfileMessages = computed(() => {
  const messages = validateDockerfile(dockerfile.value);
  if (
    dockerfileBaseChanged.value &&
    !historicalDockerfileBase.value &&
    !baseReview.value.portable
  )
    messages.push("roleImages.dockerfileBaseChanged");
  return messages.map((key) => t(key));
});
const hasLocalChanges = computed(() =>
  Boolean(
    recipe.value &&
    sourceVisible.value &&
    (name.value !== recipe.value.name ||
      environmentKey.value !== recipe.value.environment.environmentKey ||
      dockerfile.value !== recipe.value.environment.dockerfile ||
      (editBaseline.value &&
        (name.value !== editBaseline.value.name ||
          environmentKey.value !==
            editBaseline.value.environment.environmentKey ||
          dockerfile.value !== editBaseline.value.environment.dockerfile))),
  ),
);
const requestBuildBlocked = computed(
  () =>
    store.mutating ||
    hasLocalChanges.value ||
    Boolean(currentBuild.value && buildIsActive(currentBuild.value)),
);
const canSave = computed(
  () =>
    !loadingForm.value &&
    sourceVisible.value &&
    name.value.trim().length > 0 &&
    Boolean(selectedEnvironment.value?.available) &&
    !dockerfileBaseChanged.value &&
    dockerfileMessages.value.length === 0 &&
    (!props.recipeRef ||
      Boolean(
        recipe.value?.nextActions.includes("UPDATE") && editBaseline.value,
      )),
);
const roleOptions = computed(() =>
  store.roleDefinitions.map((role) => ({
    ref: role.ref,
    title: role.label,
    meta: t("roleImages.agentsCount", { count: role.agentCount }),
  })),
);
const roleLabel = computed(() => {
  if (props.organizationScope) return t("assistant.settings.systemScope");
  const ref = recipe.value?.roleDefinitionRef ?? roleDefinitionRef.value;
  if (!ref) return t("roleImages.reusableImage");
  return (
    store.roleDefinitionByRef.get(ref)?.label ?? t("roleImages.unknownRole")
  );
});
const environmentLabel = computed(() => {
  const key = environmentKey.value;
  if (!key) return t("common.noData");
  const environment = store.environmentByKey.get(key);
  return environment ? t(environment.nameMessageKey) : key;
});
let disposed = false;
let loadGeneration = 0;
let contextGeneration = 0;

function contextIsCurrent(generation: number): boolean {
  return !disposed && generation === contextGeneration;
}

function canApplySavedDraft(
  generation: number,
  baseline: RoleImageRecipe,
): boolean {
  return (
    contextIsCurrent(generation) &&
    editBaseline.value === baseline &&
    sourceVisible.value &&
    recipe.value?.nextActions.includes("UPDATE") === true
  );
}

const supportingCatalogVersion = computed(() =>
  props.organizationScope
    ? undefined
    : JSON.stringify([
        props.projectRef,
        Object.values(platform.agents)
          .filter((agent) => agent.projectRef === props.projectRef)
          .map((agent) => [
            agent.ref,
            agent.version,
            agent.roleDefinitionRef,
            agent.roleDefinitionName,
            agent.roleDescription,
            agent.name,
          ]),
        Object.values(platform.roleEnvironments).map((environment) => [
          environment.key,
          environment.nameMessageKey,
          environment.available,
        ]),
      ]),
);
watch(supportingCatalogVersion, () => {
  if (disposed || props.organizationScope) return;
  store.applySupportingCatalogSnapshot(
    Object.values(platform.agents).filter(
      (agent) => agent.projectRef === props.projectRef,
    ),
    Object.values(platform.roleEnvironments),
  );
});
watch(
  [() => store.environments, sourceVisible, () => props.recipeRef],
  ([environments, visible, recipeRef]) => {
    if (!visible || recipeRef || environmentKey.value || dockerfile.value)
      return;
    const recommended = environments.find(
      (environment) => environment.available && environment.recommended,
    );
    if (!recommended) return;
    environmentKey.value = recommended.key;
    dockerfile.value = recommended.dockerfileTemplate;
  },
  { immediate: true },
);

function setEditBaseline(value: RoleImageRecipe): void {
  // Snapshot не разделяет изменяемые source/OCC поля с realtime store.
  editBaseline.value = {
    ...value,
    environment: {
      ...value.environment,
      ...(value.environment.packageKeys
        ? { packageKeys: [...value.environment.packageKeys] }
        : {}),
      ...(value.environment.toolKeys
        ? { toolKeys: [...value.environment.toolKeys] }
        : {}),
    },
  };
}

function clearDraft(): void {
  editBaseline.value = undefined;
  name.value = "";
  roleDefinitionRef.value = "";
  environmentKey.value = "";
  dockerfile.value = "";
  diffOpen.value = false;
  openedBuildSources.value.clear();
  buildsExpanded.value = false;
  revisionsExpanded.value = false;
  copyOpen.value = false;
  confirmationAction.value = undefined;
  templateConfirmationPending.value = false;
  programSelection.value = undefined;
}

function sync(value = recipe.value): void {
  if (!value) return;
  name.value = value.name;
  roleDefinitionRef.value = value.roleDefinitionRef ?? "";
  environmentKey.value = value.environment.environmentKey;
  dockerfile.value = sourceVisible.value
    ? (value.environment.dockerfile ?? "")
    : "";
  if (sourceVisible.value && recipe.value?.nextActions.includes("UPDATE"))
    setEditBaseline(value);
  else editBaseline.value = undefined;
}

async function load(): Promise<void> {
  const current = ++loadGeneration;
  loadingForm.value = true;
  const tasks: Promise<void>[] = [
    store.loadSupportingCatalogs(
      resourceScope.value,
      props.organizationScope
        ? undefined
        : {
            agents: Object.values(platform.agents).filter(
              (agent) => agent.projectRef === props.projectRef,
            ),
            environments: Object.values(platform.roleEnvironments),
          },
    ),
  ];
  if (props.recipeRef)
    tasks.push(
      store.loadDetail(
        resourceScope.value,
        props.recipeRef,
        true,
        revisionPageSize.value,
      ),
    );
  try {
    await Promise.all(tasks);
    if (disposed || current !== loadGeneration) return;
    sync();
  } finally {
    if (current === loadGeneration) loadingForm.value = false;
  }
}

function selectEnvironment(key: string): void {
  const environment = store.environments.find((entry) => entry.key === key);
  if (!sourceVisible.value || !environment?.available) return;
  if (!props.recipeRef && !environmentKey.value && !dockerfile.value)
    dockerfile.value = environment.dockerfileTemplate;
  environmentKey.value = key;
}

function mayApplyDockerfileTemplate(): boolean {
  return (
    sourceVisible.value &&
    !store.mutating &&
    (!recipe.value || recipe.value.nextActions.includes("UPDATE"))
  );
}

async function applyDockerfileTemplate(): Promise<void> {
  const environment = selectedEnvironment.value;
  if (
    !mayApplyDockerfileTemplate() ||
    !environment?.available ||
    !environment.dockerfileTemplate ||
    environment.dockerfileTemplate === dockerfile.value ||
    templateConfirmationPending.value
  )
    return;
  const currentContext = contextGeneration;
  const source = dockerfile.value;
  const template = environment.dockerfileTemplate;
  const update = baseReview.value.update;
  if (source) {
    templateConfirmationPending.value = true;
    let confirmed = false;
    try {
      confirmed = await requestConfirmation({
        message: update
          ? t(
              showPortableAction.value
                ? "roleImages.portableReferenceConfirm"
                : "roleImages.updateDockerfilePinsConfirm",
              {
                previous: update.previous,
                next: update.next,
              },
            )
          : t("roleImages.applyDockerfileTemplateConfirm"),
        confirmLabel: templateAction.value,
        tone: "primary",
      });
    } finally {
      if (contextIsCurrent(currentContext))
        templateConfirmationPending.value = false;
    }
    if (!confirmed) return;
  }
  if (
    contextIsCurrent(currentContext) &&
    mayApplyDockerfileTemplate() &&
    selectedEnvironment.value?.key === environment.key &&
    selectedEnvironment.value.available &&
    selectedEnvironment.value.dockerfileTemplate === template &&
    dockerfile.value === source
  )
    dockerfile.value = update?.source ?? template;
}

async function save(): Promise<void> {
  if (
    disposed ||
    store.mutating ||
    !canSave.value ||
    !selectedEnvironment.value
  )
    return;
  const baseline = editBaseline.value;
  const currentContext = contextGeneration;
  const keepsEnvironmentSelection =
    baseline?.environment.environmentKey === selectedEnvironment.value.key;
  const selection = {
    environmentKey: selectedEnvironment.value.key,
    dockerfile: dockerfile.value.replace(/\r\n?/g, "\n"),
    ...(keepsEnvironmentSelection && baseline.environment.packageKeys
      ? { packageKeys: [...baseline.environment.packageKeys] }
      : {}),
    ...(keepsEnvironmentSelection && baseline.environment.toolKeys
      ? { toolKeys: [...baseline.environment.toolKeys] }
      : {}),
    ...(keepsEnvironmentSelection && baseline.environment.installationBlock
      ? { installationBlock: baseline.environment.installationBlock }
      : {}),
  };
  try {
    if (recipe.value && baseline) {
      const submittedDraft = [
        name.value,
        environmentKey.value,
        dockerfile.value,
      ];
      const saved = await store.update(resourceScope.value, baseline, {
        name: name.value.trim(),
        environment: selection,
      });
      if (!canApplySavedDraft(currentContext, baseline)) return;
      if (
        submittedDraft.every(
          (value, index) =>
            value ===
            [name.value, environmentKey.value, dockerfile.value][index],
        )
      )
        sync(saved);
      else setEditBaseline(saved);
      return;
    }
    const created = await store.create(resourceScope.value, {
      ...(!props.organizationScope && roleDefinitionRef.value
        ? { roleDefinitionRef: roleDefinitionRef.value }
        : {}),
      name: name.value.trim(),
      environment: selection,
    });
    if (!contextIsCurrent(currentContext)) return;
    await router.replace({
      path: `${catalogPath.value}/${encodeURIComponent(created.ref)}`,
      query: route.query,
    });
  } catch {
    // Store сохраняет нормализованную problem-модель для видимого состояния.
  }
}

async function runCommand(
  action: "REQUEST_BUILD" | "ARCHIVE" | "RESTORE",
): Promise<void> {
  if (!recipe.value || store.mutating || hasLocalChanges.value) return;
  try {
    const context = contextGeneration;
    reusedVersion.value = undefined;
    const receipt = await store.command(
      resourceScope.value,
      recipe.value,
      action,
    );
    if (!contextIsCurrent(context)) return;
    if (action === "REQUEST_BUILD" && receipt.reused) {
      reusedVersion.value = receipt.recipe.version;
    }
    confirmationAction.value = undefined;
  } catch {
    // Store сохраняет нормализованную problem-модель для видимого состояния.
  }
}

async function requestBuild(): Promise<void> {
  const current = recipe.value;
  if (
    disposed ||
    !current ||
    !canRequestBuild(current) ||
    requestBuildBlocked.value
  )
    return;
  await runCommand("REQUEST_BUILD");
}

async function cancelCurrentBuild(): Promise<void> {
  const current = currentBuild.value;
  if (
    !recipe.value ||
    !current ||
    store.mutating ||
    hasLocalChanges.value ||
    !recipe.value.nextActions.includes("CANCEL_BUILD") ||
    !buildIsActive(current) ||
    !(await requestConfirmation({
      message: t("roleImages.cancelBuildConfirm"),
      confirmLabel: t("roleImages.cancelBuild"),
      tone: "danger",
    }))
  )
    return;
  try {
    await store.command(
      resourceScope.value,
      recipe.value,
      "CANCEL_BUILD",
      current.ref,
    );
  } catch {
    // Store сохраняет нормализованную problem-модель для видимого состояния.
  }
}

async function confirmLifecycle(): Promise<void> {
  if (!confirmationAction.value) return;
  await runCommand(confirmationAction.value);
}

const promotionTarget = computed(() => {
  const current = recipe.value;
  const build = currentBuild.value;
  const candidate = currentArtifact.value;
  if (
    !current ||
    !build ||
    !candidate ||
    current.state !== "ACTIVE" ||
    promotionVisualState.value !== "PENDING" ||
    candidate.promotionState !== "PENDING" ||
    !canPromoteRoleImage(current, candidate)
  )
    return;
  // Снимок значений сохраняется и при обновлении объекта на месте.
  const key = JSON.stringify([
    scopeKey.value,
    current.ref,
    current.version,
    current.generation,
    build.ref,
    build.version,
    build.attempt,
    candidate.ref,
    candidate.version,
    candidate.manifestDigest,
    candidate.provenanceSha256,
  ]);
  return { current, build, candidate, key };
});
const promotionBlocked = computed(
  () => store.mutating || store.loadingDetail || hasLocalChanges.value,
);

function availablePromotion() {
  if (disposed || promotionBlocked.value) return;
  return promotionTarget.value;
}

async function promote(): Promise<void> {
  const target = availablePromotion();
  if (!target || promotionPending.value) return;
  const context = contextGeneration;
  promotionPending.value = true;
  try {
    const action = t("assistant.roleImageBuild.promote");
    const confirmed = await requestConfirmation({
      title: action,
      message: [
        recipeDisplayName.value,
        t("roleImages.generationLabel", {
          generation: target.current.generation,
        }) +
          " · " +
          t("roleImages.attempt", { attempt: target.build.attempt }),
        t("assistant.roleImageBuild.buildRef") + " " + target.build.ref,
        "",
        t("assistant.roleImageBuild.promoteConfirm"),
      ].join("\n"),
      confirmLabel: action,
      tone: "primary",
    });
    const fresh = availablePromotion();
    if (!confirmed || !contextIsCurrent(context) || fresh?.key !== target.key)
      return;
    await store.promote(resourceScope.value, fresh.current, fresh.candidate);
  } catch {
    // Store сохраняет нормализованную problem-модель для видимого состояния.
  } finally {
    promotionPending.value = false;
  }
}

watch(
  [
    sourceVisible,
    () => recipe.value?.nextActions.includes("UPDATE"),
    () =>
      recipe.value?.nextActions.includes("UPDATE") ? undefined : recipe.value,
  ],
  ([visible, editable]) => {
    if (visible && (!props.recipeRef || editable)) return;
    editBaseline.value = undefined;
    if (visible) sync();
    else dockerfile.value = "";
    diffOpen.value = false;
    if (!visible) openedBuildSources.value.clear();
  },
  { flush: "sync" },
);
watch(
  () => [scopeKey.value, props.recipeRef],
  () => {
    contextGeneration += 1;
    reusedVersion.value = undefined;
    clearDraft();
    void load();
  },
  { flush: "sync" },
);
watch(
  () => platform.roleImageRealtimeRevision,
  () => {
    if (disposed || !props.recipeRef) return;
    // Realtime обновляет status/metadata, но не source и исходную OCC-версию.
    void store.loadDetail(resourceScope.value, props.recipeRef, false);
  },
);
onMounted(() => void load());
watch(
  [() => route.hash, () => currentArtifact.value?.ref],
  async () => {
    if (route.hash !== "#vulnerability-report") return;
    await nextTick();
    if (!disposed && vulnerabilityReportRoot.value) {
      vulnerabilityReportRoot.value.open = true;
      vulnerabilityReportRoot.value.scrollIntoView({ block: "start" });
    }
  },
  { flush: "post" },
);
onBeforeUnmount(() => {
  disposed = true;
  loadGeneration += 1;
  contextGeneration += 1;
  clearDraft();
  store.dispose();
});
</script>

<template>
  <div class="role-image-editor">
    <ProblemNotice
      v-if="store.problem"
      :problem="store.problem"
      @retry="load"
    />

    <div
      v-if="store.loadingDetail || loadingForm"
      class="editor-loading"
      role="status"
    >
      {{ t("common.loading") }}
    </div>
    <template v-else-if="!props.recipeRef || recipe">
      <section class="panel image-summary">
        <div class="image-summary__identity">
          <span class="image-summary__icon"><Box :size="22" /></span>
          <div>
            <span class="eyebrow">{{ entityLabel }}</span>
            <h2>{{ recipeDisplayName }}</h2>
            <p>{{ roleLabel }}</p>
            <p
              v-if="
                recipe && reusedVersion === recipe.version && !store.problem
              "
              role="status"
            >
              {{ t("roleImages.buildReused") }}
            </p>
          </div>
        </div>
        <StatusBadge
          v-if="recipe"
          :state="summaryStatus.state"
          :label="summaryStatus.label"
        />
        <div v-if="recipe" class="image-summary__actions">
          <ConfigurationCopyDialog
            v-if="copyOpen && copySource"
            :source="copySource"
            @close="copyOpen = false"
            @created="copied"
          />
          <button
            v-if="copySource"
            class="button"
            type="button"
            :disabled="store.mutating || hasLocalChanges"
            @click="copyOpen = true"
          >
            {{ t("managed.copy") }}
          </button>
          <RouterLink
            v-if="!organizationScope && recipe.managedLineage?.configurationRef"
            class="button"
            :to="{
              name: 'configuration',
              params: {
                kind: 'ROLE_IMAGE',
                configurationRef: recipe.managedLineage.configurationRef,
              },
              query: { projectRef },
            }"
            >{{ t("managed.history") }}</RouterLink
          >
          <button
            v-if="
              currentBuild &&
              ['FAILED', 'EXPIRED', 'DEAD_LETTER'].includes(currentBuild.stage)
            "
            class="button"
            type="button"
            @click="requestAssistantRoleImageBuildDebug(currentBuild)"
          >
            <Bot :size="16" aria-hidden="true" />
            {{ t("roleImages.debugBuildWithAssistant") }}
          </button>
          <button
            v-if="canRequestBuild(recipe)"
            class="button button--primary"
            type="button"
            :disabled="requestBuildBlocked"
            :title="currentBuild ? t('roleImages.rebuildHint') : undefined"
            @click="requestBuild"
          >
            <Hammer :size="16" aria-hidden="true" />
            {{
              t(currentBuild ? "roleImages.rebuild" : "roleImages.requestBuild")
            }}
          </button>
          <button
            v-if="
              recipe.nextActions.includes('CANCEL_BUILD') &&
              currentBuild &&
              buildIsActive(currentBuild)
            "
            class="button"
            type="button"
            :disabled="store.mutating || hasLocalChanges"
            @click="cancelCurrentBuild"
          >
            <Square :size="16" aria-hidden="true" />
            {{ t("roleImages.cancelBuild") }}
          </button>
          <button
            v-if="recipe.nextActions.includes('ARCHIVE')"
            class="button"
            type="button"
            :disabled="store.mutating || hasLocalChanges"
            @click="confirmationAction = 'ARCHIVE'"
          >
            <Archive :size="16" aria-hidden="true" />
            {{ t("common.archive") }}
          </button>
          <button
            v-if="recipe.nextActions.includes('RESTORE')"
            class="button"
            type="button"
            :disabled="store.mutating || hasLocalChanges"
            @click="confirmationAction = 'RESTORE'"
          >
            <RotateCcw :size="16" aria-hidden="true" />
            {{ t("roleImages.restoreAndBuild") }}
          </button>
          <button
            v-if="promotionTarget"
            class="button button--primary"
            type="button"
            :disabled="promotionPending || promotionBlocked"
            @click="promote"
          >
            <PackageCheck :size="16" aria-hidden="true" />
            {{ t("assistant.roleImageBuild.promote") }}
          </button>
        </div>
      </section>

      <section
        v-if="recipe && linkedImageRevision"
        class="panel linked-image-revision"
      >
        <strong>{{
          t(
            linkedImageRevision.pinned
              ? "roleImages.environmentImageRevision"
              : "roleImages.environmentImageSelection",
          )
        }}</strong>
        <span>{{
          t("roleImages.generationLabel", {
            generation: linkedImageRevision.generation,
          })
        }}</span>
        <code>{{ linkedImageRevision.artifactRef }}</code>
      </section>

      <RoleImageLineage
        v-if="recipe"
        class="panel"
        :lineage="recipe.managedLineage"
        collapsible
      />
      <section v-if="recipe" class="image-lifecycle" aria-live="polite">
        <article class="panel lifecycle-step">
          <Hammer :size="18" aria-hidden="true" />
          <div>
            <span>{{ t("roleImages.buildHistory") }}</span>
            <small v-if="currentBuild" class="lifecycle-step__build-meta">
              {{ currentBuild.progressPercent }}% ·
              {{ new Date(currentBuild.updatedAt).toLocaleString() }}
            </small>
            <small
              v-if="
                currentBuild &&
                ['FAILED', 'EXPIRED'].includes(currentBuild.stage)
              "
              >{{ t("roleImages.retryPending") }}</small
            >
          </div>
          <StatusBadge
            :state="currentBuild?.stage ?? 'PENDING'"
            :label="
              currentBuild?.stage === 'COMPLETED'
                ? t('roleImages.buildCompleted')
                : undefined
            "
          />
        </article>
        <article class="panel lifecycle-step">
          <ShieldCheck :size="18" aria-hidden="true" />
          <div>
            <span>{{ t("roleImages.admissionVerdict") }}</span>
            <small v-if="currentArtifact">{{
              currentArtifact.manifestDigest
            }}</small>
          </div>
          <StatusBadge
            :state="
              admissionFailure
                ? 'FAILED'
                : (currentArtifact?.admissionVerdict ?? 'PENDING')
            "
            :label="
              admissionFailure
                ? t('roleImages.admissionFailed')
                : currentArtifact?.admissionVerdict === 'ACCEPTED'
                  ? t('states.APPROVED')
                  : currentArtifact?.admissionVerdict === 'REJECTED'
                    ? t('states.REJECTED')
                    : t('states.PENDING')
            "
          />
        </article>
        <article class="panel lifecycle-step">
          <PackageCheck :size="18" aria-hidden="true" />
          <div>
            <span>{{ t("roleImages.promotion") }}</span>
            <small
              v-if="
                promotionVisualState === 'PROMOTED' &&
                recipe.promotedImageReference
              "
            >
              {{ recipe.promotedImageReference }}
            </small>
          </div>
          <StatusBadge :state="promotionVisualState" :label="promotionLabel" />
        </article>
      </section>

      <RoleImageAdmissionFailureNotice
        v-if="admissionFailure"
        :failure="admissionFailure"
      />
      <RoleImageAdmissionRejectionNotice
        v-else-if="rejectedWithScannerEvidence"
      />
      <section
        v-else-if="admissionRejected"
        class="admission-closed"
        role="alert"
      >
        <strong>{{ t("roleImages.admissionClosedTitle") }}</strong>
        <p>{{ t("roleImages.admissionClosedHelp") }}</p>
      </section>
      <div class="editor-layout">
        <main class="editor-main">
          <section class="panel recipe-form">
            <header class="section-header">
              <div>
                <h2>{{ t("roleImages.sourceTitle") }}</h2>
                <p>{{ t("roleImages.sourceHelp") }}</p>
              </div>
              <StatusBadge
                :state="recipe ? 'ACTIVE' : 'DRAFT'"
                :label="
                  recipe
                    ? t('roleImages.generationLabel', {
                        generation: recipe.generation,
                      })
                    : t('roleImages.localDraft')
                "
              />
            </header>
            <div class="recipe-fields">
              <label class="field">
                <span>{{ t("common.name") }}</span>
                <input
                  v-model="nameFieldValue"
                  :id="`${fieldNamePrefix}-name`"
                  :name="`${fieldNamePrefix}-name`"
                  maxlength="120"
                  :readonly="!!recipe && !recipe.nextActions.includes('UPDATE')"
                />
              </label>
              <div v-if="!organizationScope" class="field">
                <span>{{ t("roleImages.role") }}</span>
                <LocalEntityPicker
                  v-model="roleDefinitionRef"
                  :label="t('roleImages.role')"
                  :placeholder="t('roleImages.reusableImage')"
                  :options="roleOptions"
                  :selected-title="roleLabel"
                  :disabled="!!recipe"
                  :clearable="!recipe"
                />
              </div>
              <label class="field">
                <span>{{ t("roleImages.buildBase") }}</span>
                <span class="select-title-only">
                  <select
                    :id="`${fieldNamePrefix}-environment`"
                    :name="`${fieldNamePrefix}-environment`"
                    :value="environmentKey"
                    :disabled="
                      !store.environments.length ||
                      (!!recipe && !recipe.nextActions.includes('UPDATE'))
                    "
                    @change="
                      selectEnvironment(
                        ($event.currentTarget as HTMLSelectElement).value,
                      )
                    "
                  >
                    <option value="" disabled>
                      {{ t("roleImages.chooseBuildBase") }}
                    </option>
                    <option
                      v-for="environment in store.environments"
                      :key="environment.key"
                      :value="environment.key"
                      :disabled="!environment.available"
                    >
                      {{ t(environment.nameMessageKey) }}
                      {{
                        environment.recommended
                          ? `· ${t("roleImages.recommended")}`
                          : ""
                      }}
                    </option>
                  </select>
                  <span class="select-title-only__title" aria-hidden="true">{{
                    environmentKey
                      ? environmentLabel
                      : t("roleImages.chooseBuildBase")
                  }}</span>
                  <ChevronDown
                    class="select-title-only__arrow"
                    :size="16"
                    aria-hidden="true"
                  />
                </span>
                <small>{{ t("roleImages.buildBaseHelp") }}</small>
              </label>
            </div>
            <WorkspaceCatalogEditor
              v-if="
                sourceVisible &&
                (!recipe || recipe.nextActions.includes('UPDATE'))
              "
              :key="JSON.stringify([scopeKey, recipeRef, environmentKey])"
            />
            <button
              v-if="
                sourceVisible &&
                !showPortableAction &&
                selectedEnvironment?.dockerfileTemplate &&
                (!recipe || recipe.nextActions.includes('UPDATE'))
              "
              type="button"
              class="button dockerfile-template-action"
              :disabled="
                store.mutating ||
                templateConfirmationPending ||
                dockerfile === selectedEnvironment.dockerfileTemplate
              "
              @click="applyDockerfileTemplate"
            >
              {{ templateAction }}
            </button>
            <RoleImageSourceLayers
              v-if="sourceVisible"
              :source="dockerfile"
              :environments="store.environments"
              :system-base="
                recipe?.environment.environmentKey === 'system-base' &&
                !recipe.nextActions.includes('UPDATE') &&
                recipe.environment.dockerfile === dockerfile
              "
              :generated="currentSource"
              :preview="!historicalDockerfileBase"
            >
              <RoleImageDockerfileEditor
                v-model="dockerfile"
                :label="t('roleImages.dockerfile')"
                :validation-messages="dockerfileMessages"
                :readonly="
                  store.mutating ||
                  (!!recipe && !recipe.nextActions.includes('UPDATE'))
                "
            /></RoleImageSourceLayers>
            <p v-else class="source-unavailable">
              {{ t("roleImages.sourceUnavailable") }}
            </p>
            <button
              v-if="
                sourceVisible &&
                recipe &&
                dockerfile !== recipe.environment.dockerfile
              "
              type="button"
              class="button"
              :aria-expanded="diffOpen"
              @click="diffOpen = !diffOpen"
            >
              {{ t("managed.diff") }}
            </button>
            <CodeDiff
              v-if="sourceVisible && diffOpen && recipe"
              :original="recipe.environment.dockerfile ?? ''"
              :modified="dockerfile"
              :label="t('managed.diff')"
            />
            <div class="save-boundary">
              <p>{{ saveHelp }}</p>
              <button
                v-if="showPortableAction"
                class="button button--primary"
                type="button"
                :disabled="store.mutating || templateConfirmationPending"
                @click="applyDockerfileTemplate"
              >
                {{ templateAction }}
              </button>
              <button
                v-else
                class="button button--primary"
                type="button"
                :disabled="store.mutating || !canSave"
                @click="save"
              >
                {{
                  recipe
                    ? t("roleImages.saveAndBuild")
                    : t("roleImages.createAndBuild")
                }}
              </button>
            </div>
          </section>

          <details
            id="vulnerability-report"
            ref="vulnerabilityReportRoot"
            v-if="
              recipe &&
              currentBuild?.stage === 'COMPLETED' &&
              currentArtifact &&
              !admissionFailure
            "
            class="panel vulnerability-report-disclosure"
            :open="route.hash === '#vulnerability-report'"
          >
            <summary>{{ t("imageVulnerabilities.title") }}</summary>
            <RoleImageVulnerabilityReportWorkspace
              v-if="recipe && currentBuild && currentArtifact"
              :scope="resourceScope"
              :recipe="recipe"
              :build="currentBuild"
              :artifact="currentArtifact"
            />
          </details>

          <component
            v-if="recipe"
            :is="buildsExpanded ? ModalDialog : 'section'"
            class="build-history"
            :class="{ 'build-history--expanded': buildsExpanded }"
            :title="buildsExpanded ? t('roleImages.buildHistory') : undefined"
            size="full"
            @close="buildsExpanded = false"
          >
            <header class="section-header">
              <div>
                <h2>{{ t("roleImages.buildHistory") }}</h2>
                <p>{{ t("roleImages.buildHistoryHelp") }}</p>
              </div>
              <button
                v-if="!buildsExpanded && builds.length > 5"
                class="icon-button"
                type="button"
                :title="t('catalog.expand')"
                :aria-label="t('catalog.expand')"
                @click="buildsExpanded = true"
              >
                <Maximize2 :size="20" />
              </button>
            </header>
            <div
              class="build-history__scroll build-history__scroll--builds"
              role="region"
              :aria-label="t('roleImages.buildHistory')"
              tabindex="0"
            >
              <div v-if="!builds.length" class="empty-section">
                {{ t("roleImages.noBuilds") }}
              </div>
              <article
                v-for="build in builds"
                v-else
                :key="build.ref"
                class="build-row"
              >
                <div>
                  <strong>
                    {{ t("roleImages.attempt", { attempt: build.attempt }) }}
                  </strong>
                  <code>
                    {{
                      t("roleImages.generationLabel", {
                        generation: buildRevisionIdentity(build).generation,
                      })
                    }}
                  </code>
                  <small>{{
                    new Date(build.updatedAt).toLocaleString()
                  }}</small>
                </div>
                <div class="build-progress">
                  <span :style="{ width: `${build.progressPercent}%` }" />
                </div>
                <span>{{ build.progressPercent }}%</span>
                <StatusBadge :state="build.stage" />
                <p
                  v-if="build.safeErrorCode || build.diagnosticSummary"
                  class="build-diagnostic"
                >
                  {{
                    problemMessage(
                      build.safeErrorCode ?? "",
                      "errors.buildFailed",
                    )
                  }}
                </p>
                <details
                  v-if="build.diagnosticSummary"
                  class="build-diagnostic"
                >
                  <summary>{{ t("roleImages.technicalDetails") }}</summary>
                  {{ build.diagnosticSummary }}
                  <code v-if="build.diagnosticCode">{{
                    build.diagnosticCode
                  }}</code>
                </details>
                <button
                  v-if="
                    ['FAILED', 'EXPIRED', 'DEAD_LETTER'].includes(build.stage)
                  "
                  class="button build-debug-action"
                  type="button"
                  @click="requestAssistantRoleImageBuildDebug(build)"
                >
                  {{ t("roleImages.debugBuildWithAssistant") }}
                </button>
                <details
                  v-if="
                    build.sourceAvailable &&
                    typeof build.dockerfile === 'string'
                  "
                  class="build-source"
                  :open="openedBuildSources.has(build.ref)"
                  @toggle="toggleBuildSource(build.ref, $event)"
                >
                  <summary>
                    {{ t("roleImages.sourceTitle") }} ·
                    {{
                      t("roleImages.generationLabel", {
                        generation: build.recipeGeneration,
                      })
                    }}
                  </summary>
                  <p v-if="build.configurationRevisionRef">
                    {{ t("roleImages.configuration") }}:
                    {{ build.configurationRevisionRef }}
                  </p>
                  <RoleImageSourceLayers
                    v-if="openedBuildSources.has(build.ref)"
                    :source="build.dockerfile"
                    :environments="store.environments"
                    :separate-platform="!!build.generatedDockerfile"
                  />
                </details>
                <details
                  v-if="build.sourceAvailable && build.generatedDockerfile"
                  class="build-source"
                  :open="openedBuildSources.has(`${build.ref}:generated`)"
                  @toggle="toggleBuildSource(`${build.ref}:generated`, $event)"
                >
                  <summary>
                    {{ t("roleImages.generatedBuildDockerfile") }}
                  </summary>
                  <CodeEditor
                    v-if="openedBuildSources.has(`${build.ref}:generated`)"
                    :model-value="build.generatedDockerfile"
                    :label="t('roleImages.generatedBuildDockerfile')"
                    language="dockerfile"
                    readonly
                  />
                </details>
              </article>
            </div>
          </component>

          <component
            v-if="recipe"
            :is="revisionsExpanded ? ModalDialog : 'section'"
            class="build-history"
            :class="{ 'build-history--expanded': revisionsExpanded }"
            :title="
              revisionsExpanded ? t('runtime.revisionHistory') : undefined
            "
            size="full"
            @close="revisionsExpanded = false"
          >
            <header class="section-header">
              <div>
                <h2>{{ t("runtime.revisionHistory") }}</h2>
                <p>{{ t("roleImages.immutableRevisionHelp") }}</p>
              </div>
              <button
                v-if="
                  !revisionsExpanded &&
                  (revisions.length > 5 ||
                    store.revisionNextPageToken[recipe.ref])
                "
                class="icon-button"
                type="button"
                :title="t('catalog.expand')"
                :aria-label="t('catalog.expand')"
                @click="revisionsExpanded = true"
              >
                <Maximize2 :size="20" />
              </button>
            </header>
            <div
              ref="revisionRoot"
              class="build-history__scroll build-history__scroll--revisions"
            >
              <div v-if="!revisions.length" class="empty-section">
                {{ t("common.empty") }}
              </div>
              <article
                v-for="revision in revisions"
                v-else
                :key="revision.ref"
                class="revision-row"
              >
                <div>
                  <strong>rev {{ revision.revision }}</strong>
                  <span>
                    {{
                      t("roleImages.generationLabel", {
                        generation: revision.recipeGeneration,
                      })
                    }}
                  </span>
                </div>
                <code :title="revision.manifestDigest">{{
                  revision.manifestDigest
                }}</code>
                <StatusBadge
                  :state="revision.promotedReference ? 'PROMOTED' : 'COMPLETED'"
                />
                <small>{{
                  new Date(revision.createdAt).toLocaleString()
                }}</small>
                <button
                  class="button revision-programs"
                  type="button"
                  @click="
                    programSelection = {
                      generation: revision.recipeGeneration,
                      tools: revision.declaredTools,
                    }
                  "
                >
                  {{ t("roleImages.revisionTools") }}
                </button>
                <details
                  v-if="
                    sourceVisible &&
                    revisionSources.get(revision.ref)?.dockerfile
                  "
                  class="build-source"
                  :open="openedBuildSources.has('revision:' + revision.ref)"
                  @toggle="
                    toggleBuildSource('revision:' + revision.ref, $event)
                  "
                >
                  <summary>{{ t("roleImages.sourceTitle") }}</summary>
                  <RoleImageSourceLayers
                    v-if="openedBuildSources.has('revision:' + revision.ref)"
                    :source="
                      revisionSources.get(revision.ref)?.dockerfile ?? ''
                    "
                    :environments="store.environments"
                    :generated="
                      revisionSources.get(revision.ref)?.generatedDockerfile
                    "
                  />
                </details>
                <small v-else-if="sourceVisible" class="build-source">{{
                  t("roleImages.revisionSourceMissing")
                }}</small>
              </article>
              <div
                v-if="store.revisionNextPageToken[recipe.ref]"
                ref="revisionSentinel"
                class="cursor-sentinel"
                aria-hidden="true"
              />
            </div>
          </component>
        </main>

        <aside class="editor-aside">
          <section class="panel facts-panel">
            <h2>{{ t("roleImages.currentState") }}</h2>
            <dl>
              <div>
                <dt>{{ t("roleImages.generation") }}</dt>
                <dd>{{ recipe?.generation ?? "—" }}</dd>
              </div>
              <div>
                <dt>{{ t("roleImages.buildBase") }}</dt>
                <dd>{{ environmentLabel }}</dd>
              </div>
              <div>
                <dt>{{ t("roleImages.promotion") }}</dt>
                <dd>
                  {{ promotionLabel ?? t("roleImages.notPromoted") }}
                </dd>
              </div>
              <div>
                <dt>{{ t("roleImages.updatedAt") }}</dt>
                <dd>
                  {{
                    recipe
                      ? new Date(recipe.updatedAt).toLocaleString()
                      : t("common.noData")
                  }}
                </dd>
              </div>
              <div>
                <dt>{{ t("runtime.revisionHistory") }}</dt>
                <dd>{{ revisions.length }}</dd>
              </div>
            </dl>
          </section>

          <section class="panel artifact-card">
            <ShieldCheck :size="20" aria-hidden="true" />
            <h2>{{ t("roleImages.evidence") }}</h2>
            <StatusBadge v-if="artifact" :state="artifact.admissionVerdict" />
            <details v-if="artifact">
              <summary>{{ t("roleImages.technicalDetails") }}</summary>
              <dl>
                <div>
                  <dt>{{ t("roleImages.manifestDigest") }}</dt>
                  <dd>
                    <code>{{ artifact.manifestDigest }}</code>
                  </dd>
                </div>
                <div>
                  <dt>SBOM SHA-256</dt>
                  <dd>
                    <code>{{ artifact.sbomSha256 ?? "—" }}</code>
                  </dd>
                </div>
                <div>
                  <dt>{{ t("roleImages.vulnerabilityEvidence") }}</dt>
                  <dd>
                    <code>{{
                      artifact.vulnerabilityEvidenceSha256 ?? "—"
                    }}</code>
                  </dd>
                </div>
                <div>
                  <dt>{{ t("roleImages.admissionVerdict") }}</dt>
                  <dd><StatusBadge :state="artifact.admissionVerdict" /></dd>
                </div>
                <div>
                  <dt>Provenance</dt>
                  <dd>
                    <code>{{ artifact.provenanceSha256 }}</code>
                  </dd>
                </div>
                <div v-if="artifact.promotionReceiptSha256">
                  <dt>{{ t("roleImages.promotion") }}</dt>
                  <dd>
                    <code>{{ artifact.promotionReceiptSha256 }}</code>
                  </dd>
                </div>
              </dl>
            </details>
            <StatusBadge
              v-if="promotionLabel"
              :state="promotionVisualState"
              :label="promotionLabel"
            />
            <p v-else>{{ t("roleImages.noPromotedArtifact") }}</p>
          </section>
          <section class="panel artifact-card">
            <TerminalSquare :size="20" aria-hidden="true" />
            <template v-if="recipe">
              <h2>{{ t("roleImages.declaredTools") }}</h2>
              <div class="declared-tools-summary">
                <span>{{
                  t("roleImages.declaredToolsCount", {
                    count: declaredTools.length,
                  })
                }}</span>
                <button
                  class="button"
                  type="button"
                  @click="
                    programSelection = {
                      generation: recipe.generation,
                      tools: declaredTools,
                    }
                  "
                >
                  {{ t("roleImages.viewDeclaredTools") }}
                </button>
              </div>
            </template>
            <h2>{{ t("roleImages.verifiedInventory") }}</h2>
            <template
              v-if="artifact && verifiedImageInventoryAvailable(artifact)"
            >
              <code>{{ artifact.verifiedToolInventory.sha256 }}</code>
              <details
                v-for="platform in artifact.verifiedToolInventory.platforms"
                :key="platform.platform"
              >
                <summary>{{ platform.platform }}</summary>
                <code>{{ platform.platformDigest }}</code>
                <code>{{ platform.manifestSha256 }}</code>
                <ul class="tool-list">
                  <li v-for="tool in platform.tools" :key="tool.name">
                    <code>{{ tool.name }}</code>
                    <span v-if="tool.status === 'VERIFIED'"
                      >{{ tool.version }} · {{ tool.path }}</span
                    >
                    <span v-else>{{
                      t(
                        tool.status === "MISSING"
                          ? "roleImages.inventoryProbeMissing"
                          : "roleImages.inventoryProbeFailed",
                      )
                    }}</span>
                    <code v-if="tool.sha256">{{ tool.sha256 }}</code>
                  </li>
                </ul>
              </details>
            </template>
            <p v-else>{{ t("roleImages.inventoryUnavailable") }}</p>
          </section>
          <section class="panel artifact-card">
            <Link2 :size="20" aria-hidden="true" />
            <h2>{{ t("roleImages.usedByEnvironments") }}</h2>
            <ul v-if="dependencies.length" class="dependency-list">
              <li v-for="environment in dependencies" :key="environment.ref">
                <RouterLink
                  v-if="projectRef"
                  :to="`/projects/${encodeURIComponent(projectRef)}/environments/${encodeURIComponent(environment.ref)}`"
                >
                  {{ environment.name }}
                </RouterLink>
                <RouterLink
                  v-else
                  class="button"
                  to="/organization/assistant/environment"
                >
                  {{ environment.name }}
                </RouterLink>
                <span>rev {{ environment.currentVersion.revision }}</span>
              </li>
            </ul>
            <p v-else>{{ t("roleImages.noEnvironmentDependencies") }}</p>
            <RouterLink
              v-if="projectRef"
              class="button"
              :to="`/projects/${encodeURIComponent(projectRef)}/environments`"
            >
              <PackageCheck :size="16" aria-hidden="true" />
              {{ t("roleImages.openEnvironments") }}
            </RouterLink>
            <RouterLink
              v-else
              class="button"
              to="/organization/assistant/environment"
            >
              {{ t("assistant.settings.title") }}
            </RouterLink>
          </section>
        </aside>
      </div>
    </template>
    <ModalDialog
      v-if="programSelection"
      :title="t('roleImages.declaredTools')"
      size="lg"
      @close="programSelection = undefined"
    >
      <p>
        {{
          t("roleImages.generationLabel", {
            generation: programSelection.generation,
          })
        }}
      </p>
      <table v-if="programSelection.tools?.length" class="declared-tools-table">
        <thead>
          <tr>
            <th scope="col">{{ t("roleImages.programName") }}</th>
            <th scope="col">{{ t("roleImages.programVersion") }}</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="tool in programSelection.tools"
            :key="`${tool.name}@${tool.version}`"
          >
            <td>
              <code>{{ tool.name }}</code>
            </td>
            <td>{{ tool.version }}</td>
          </tr>
        </tbody>
      </table>
      <p v-else>{{ t("roleImages.noDeclaredTools") }}</p>
    </ModalDialog>
    <ModalDialog
      v-if="confirmationAction && recipe"
      :title="
        t(
          confirmationAction === 'ARCHIVE'
            ? 'roleImages.confirmArchive'
            : 'roleImages.confirmRestore',
        )
      "
      :busy="store.mutating"
      size="md"
      @close="confirmationAction = undefined"
    >
      <div class="lifecycle-confirmation">
        <Box :size="24" aria-hidden="true" />
        <div>
          <strong>{{ recipeDisplayName }}</strong>
          <p>{{ roleLabel }}</p>
        </div>
      </div>
      <template #actions>
        <button
          class="button"
          type="button"
          :disabled="store.mutating"
          @click="confirmationAction = undefined"
        >
          {{ t("common.cancel") }}
        </button>
        <button
          class="button"
          :class="{ 'button--danger': confirmationAction === 'ARCHIVE' }"
          type="button"
          :disabled="store.mutating"
          @click="confirmLifecycle"
        >
          <Archive
            v-if="confirmationAction === 'ARCHIVE'"
            :size="16"
            aria-hidden="true"
          />
          <RotateCcw v-else :size="16" aria-hidden="true" />
          {{
            confirmationAction === "ARCHIVE"
              ? t("common.archive")
              : t("roleImages.restoreAndBuild")
          }}
        </button>
      </template>
    </ModalDialog>
  </div>
</template>

<style scoped>
.admission-closed {
  min-width: 0;
  padding: 12px;
  border: 1px solid var(--warning);
  border-radius: 8px;
  background: var(--warning-soft);
  color: var(--warning);
  font-size: 13px;
  overflow-wrap: anywhere;
}
.admission-closed p {
  margin: 4px 0 0;
}
.role-image-editor,
.editor-main,
.editor-aside,
.recipe-form,
.build-history {
  display: grid;
  gap: 16px;
}
.lifecycle-confirmation {
  display: grid;
  grid-template-columns: 32px minmax(0, 1fr);
  gap: 12px;
  align-items: start;
}
.lifecycle-confirmation p {
  margin: 5px 0 0;
  color: var(--text-secondary);
}
.editor-loading {
  display: grid;
  min-height: 420px;
  place-items: center;
}
.select-title-only {
  position: relative;
  min-width: 0;
  height: var(--control-height, 32px);
}
.select-title-only > select {
  height: 100%;
  color: transparent;
  appearance: none;
}
.select-title-only option {
  color: var(--text);
}
.select-title-only__title {
  position: absolute;
  inset: 0 30px 0 10px;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
  line-height: var(--control-height, 32px);
  pointer-events: none;
}
.select-title-only__arrow {
  position: absolute;
  top: 50%;
  right: 9px;
  transform: translateY(-50%);
  pointer-events: none;
}
.select-title-only:has(> select:disabled) > .select-title-only__title,
.select-title-only:has(> select:disabled) > .select-title-only__arrow {
  opacity: 0.6;
}
.linked-image-revision {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 6px 12px;
  overflow-wrap: anywhere;
}
.linked-image-revision code {
  min-width: 0;
}
.image-summary {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto auto;
  align-items: center;
  gap: 16px;
}
.image-summary__identity {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: 12px;
}
.image-summary__identity h2,
.image-summary__identity p {
  margin: 0;
  overflow-wrap: anywhere;
}
.image-summary__identity p {
  color: var(--text-secondary);
}
.image-summary__icon {
  display: grid;
  width: 44px;
  height: 44px;
  flex: 0 0 auto;
  place-items: center;
  border-radius: 8px;
  background: var(--accent-soft);
  color: var(--accent-strong);
}
.image-summary__actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 8px;
}
.image-lifecycle {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
}
.lifecycle-step {
  display: grid;
  grid-template-columns: 28px minmax(0, 1fr);
  align-items: start;
  gap: 10px;
}
.lifecycle-step > svg {
  margin-top: 2px;
  color: var(--accent-strong);
}
.lifecycle-step > div {
  display: grid;
  min-width: 0;
  gap: 3px;
}
.lifecycle-step > .status-badge {
  grid-column: 2;
  justify-self: start;
  box-sizing: border-box;
  max-width: 100%;
  white-space: normal;
  overflow: visible;
  text-overflow: clip;
  overflow-wrap: anywhere;
}
.lifecycle-step span,
.lifecycle-step small {
  overflow: hidden;
  color: var(--text-secondary);
  text-overflow: ellipsis;
  white-space: nowrap;
}
.lifecycle-step > div > span,
.lifecycle-step > div > .lifecycle-step__build-meta {
  white-space: normal;
  overflow: visible;
  text-overflow: clip;
  overflow-wrap: anywhere;
}
.editor-layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(300px, 0.3fr);
  align-items: start;
  gap: 16px;
}
.vulnerability-report-disclosure {
  min-width: 0;
}
.vulnerability-report-disclosure > summary {
  padding: 12px 16px;
  cursor: pointer;
  font-size: 14px;
  font-weight: 600;
  overflow-wrap: anywhere;
}
.section-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}
.section-header h2,
.section-header p {
  margin: 0;
}
.section-header p {
  margin-top: 4px;
  color: var(--text-secondary);
}
.recipe-fields {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
}
.field {
  display: grid;
  gap: 6px;
}
.field > span {
  font-weight: 600;
}
.save-boundary {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 12px;
}
.save-boundary p {
  max-width: 680px;
  margin: 0 auto 0 0;
  color: var(--text-secondary);
}
.build-history {
  gap: 0;
}
.build-history > header {
  padding-bottom: 14px;
}
.build-row {
  display: grid;
  grid-template-columns: minmax(150px, 0.35fr) minmax(120px, 1fr) auto auto;
  align-items: center;
  gap: 12px;
  padding: 12px 0;
  border-top: 1px solid var(--border);
}
.build-row > div:first-child {
  display: grid;
  gap: 3px;
}
.build-row > div:first-child code {
  color: var(--text-secondary);
  font-size: 0.75rem;
}
.build-row small {
  color: var(--text-secondary);
}
.build-progress {
  height: 7px;
  overflow: hidden;
  border-radius: 99px;
  background: var(--canvas);
}
.build-progress span {
  display: block;
  height: 100%;
  border-radius: inherit;
  background: var(--accent);
}
.build-diagnostic {
  grid-column: 1 / -1;
  padding: 10px;
  margin: 0;
  border-radius: 6px;
  background: var(--danger-soft);
  color: var(--danger);
}
.build-diagnostic code {
  display: block;
  margin-top: 4px;
}
.build-debug-action {
  grid-column: 1 / -1;
  justify-self: start;
}
.build-source {
  grid-column: 1 / -1;
}
.build-source summary {
  color: var(--text-secondary);
  cursor: pointer;
  font-size: 0.8rem;
}
.build-source pre {
  max-height: 280px;
  padding: 12px;
  margin: 10px 0 0;
  overflow: auto;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--canvas);
}
.build-source code {
  font-family: var(--font-mono);
  font-size: 0.76rem;
  white-space: pre;
}
.revision-row {
  min-height: 88px;
  display: grid;
  grid-template-columns: minmax(140px, 0.5fr) minmax(0, 1fr) auto auto auto;
  align-items: center;
  gap: 12px;
  padding: 12px 0;
  border-top: 1px solid var(--hairline);
}
.build-history__scroll {
  max-height: 768px;
  overflow: auto;
}
.build-history__scroll--builds {
  min-width: 0;
  max-height: min(480px, 70dvh);
  overflow-x: hidden;
  overflow-y: auto;
  overscroll-behavior: contain;
}
.build-history__scroll--builds .build-row {
  min-height: 96px;
  overflow-wrap: anywhere;
}
.build-history__scroll--builds .build-row > * {
  min-width: 0;
}
.build-history__scroll--builds .build-debug-action {
  max-width: 100%;
  min-height: 32px;
  height: auto;
  white-space: normal;
}
.build-history__scroll--revisions {
  container: revision-list / inline-size;
  min-width: 0;
  max-height: 528px;
}
.build-history--expanded .build-history__scroll {
  max-height: calc(100dvh - 210px);
}
.revision-row > div {
  display: grid;
  gap: 3px;
}
.revision-row > * {
  min-width: 0;
}
.revision-row > code {
  overflow: hidden;
  font-family: var(--font-mono);
  font-size: 0.76rem;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.revision-row > small,
.revision-row > div > span {
  color: var(--text-secondary);
}
/* Ширина истории зависит и от боковых панелей. Длинный хеш получает отдельную строку. */
@container revision-list (max-width: 720px) {
  .revision-row {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: 8px;
  }
  .revision-row > code {
    grid-column: 1 / -1;
    grid-row: 2;
  }
  .revision-row > .status-badge {
    grid-area: 1 / 2;
    justify-self: end;
    max-width: 100%;
    box-sizing: border-box;
    white-space: normal;
    overflow-wrap: anywhere;
  }
  .revision-row > .revision-programs {
    justify-self: end;
    max-width: 100%;
    white-space: normal;
    overflow-wrap: anywhere;
  }
}
.empty-section {
  padding: 28px;
  border-top: 1px solid var(--border);
  color: var(--text-secondary);
  text-align: center;
}
.dockerfile-template-action {
  justify-self: start;
}
.declared-tools-summary {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.declared-tools-table {
  width: 100%;
  border-collapse: collapse;
}
.declared-tools-table th,
.declared-tools-table td {
  padding: 8px;
  border-bottom: 1px solid var(--border);
  text-align: left;
  overflow-wrap: anywhere;
}
.revision-programs {
  justify-self: start;
}
.facts-panel h2,
.artifact-card h2 {
  margin: 0;
  font-size: 1rem;
}
.facts-panel dl {
  display: grid;
  gap: 12px;
  margin: 14px 0 0;
}
.facts-panel dl > div {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: 12px;
}
.facts-panel dt {
  color: var(--text-secondary);
}
.facts-panel dd {
  margin: 0;
  text-align: right;
  overflow-wrap: anywhere;
}
.artifact-card {
  display: grid;
  gap: 10px;
}
.artifact-card > svg {
  color: var(--accent-strong);
}
.artifact-card dl,
.tool-list,
.dependency-list {
  display: grid;
  gap: 9px;
  padding: 0;
  margin: 0;
  list-style: none;
}
.artifact-card dl > div,
.tool-list li,
.dependency-list li {
  display: grid;
  gap: 3px;
  padding-bottom: 9px;
  border-bottom: 1px solid var(--hairline);
}
.artifact-card dt,
.tool-list span,
.dependency-list span,
.artifact-card > p {
  color: var(--text-secondary);
  font-size: 0.8rem;
}
.artifact-card dd,
.artifact-card > p {
  margin: 0;
}
.artifact-card code {
  display: block;
  max-width: 100%;
  overflow-wrap: anywhere;
}
@media (max-width: 1000px) {
  .image-lifecycle {
    grid-template-columns: 1fr;
  }
  .editor-layout {
    grid-template-columns: minmax(0, 1fr);
  }
  .editor-aside {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
  .facts-panel {
    grid-column: 1 / -1;
  }
}
@media (max-width: 720px) {
  .image-summary {
    grid-template-columns: minmax(0, 1fr) auto;
  }
  .image-summary__actions {
    grid-column: 1 / -1;
  }
  .recipe-fields,
  .editor-aside {
    grid-template-columns: minmax(0, 1fr);
  }
  .build-row {
    grid-template-columns: minmax(0, 1fr) auto;
  }
  .build-progress {
    grid-column: 1 / -1;
    grid-row: 2;
  }
  .save-boundary {
    align-items: stretch;
    flex-direction: column;
  }
}
@media (max-width: 640px) {
  .role-image-editor {
    padding-bottom: calc(144px + env(safe-area-inset-bottom));
  }
  .image-summary {
    grid-template-columns: minmax(0, 1fr);
    align-items: start;
    gap: 12px;
  }
  .image-summary__identity {
    width: 100%;
    align-items: flex-start;
  }
  .image-summary__identity > div {
    flex: 1;
    min-width: 0;
  }
  .image-summary > .status-badge {
    grid-column: 1 / -1;
    box-sizing: border-box;
    max-width: 100%;
    white-space: normal;
    overflow-wrap: anywhere;
  }
  .image-summary__actions {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    justify-content: stretch;
    min-width: 0;
  }
  .image-summary__actions > .button {
    min-width: 0;
    max-width: 100%;
    min-height: 44px;
    white-space: normal;
    overflow-wrap: anywhere;
    text-align: center;
  }
  .image-summary__actions > .button > svg {
    flex: 0 0 auto;
  }
  .lifecycle-step {
    grid-template-columns: 28px minmax(0, 1fr);
    padding-inline-end: 76px;
  }
  .lifecycle-step > .status-badge {
    grid-column: 1 / -1;
    justify-self: stretch;
    box-sizing: border-box;
    width: 100%;
    max-width: 100%;
    white-space: normal;
    overflow: visible;
    text-overflow: clip;
    overflow-wrap: anywhere;
  }
  .lifecycle-step > div > span {
    white-space: normal;
    overflow: visible;
    text-overflow: clip;
    overflow-wrap: anywhere;
  }
}
</style>
