<script setup lang="ts">
import ResourceIconEditor from "@/features/chat-navigation/ResourceIconEditor.vue";
import { Check, Play, Plus, Save, Trash2, Upload } from "@lucide/vue";
import VoiceTextarea from "@/shared/ui/VoiceTextarea.vue";
import TemplateSourceField from "@/features/agents/detail/TemplateSourceField.vue";
import PromptTargetPreview from "@/features/agents/detail/PromptTargetPreview.vue";
import {
  workflowEditorAfterAuthoritativeUpdate,
  workflowEditorInput,
  gateDecisionOptions,
  initialGateDecisions,
  workflowStagePromptTarget,
} from "@/features/platform/workflow-editor";
import {
  computed,
  nextTick,
  onBeforeUnmount,
  reactive,
  ref,
  useId,
  watch,
} from "vue";
import { useRoute } from "vue-router";
import { useI18n } from "vue-i18n";
import { useUnsavedChanges } from "@/shared/ui/unsaved-changes";
import { requestConfirmation } from "@/shared/ui/confirmation";
import WorkflowReworkPolicyControl from "@/features/workflows/WorkflowReworkPolicyControl.vue";
import WorkflowResultContractEditor from "@/features/workflows/WorkflowResultContractEditor.vue";
import {
  missingWorkflowFileAccess,
  newWorkflowStepKey,
  validWorkflowDAG,
  workflowEvidenceProfileSteps,
  workflowModeSteps,
  workflowReviewSubjects,
} from "@/features/workflows/result-contract";
import type {
  WorkflowInputFieldInput,
  WorkflowStepInput,
  WorkflowResultRequirement,
} from "@/shared/api/generated/openapi/types.gen";
import { usePlatformStore } from "@/features/platform/store";
import {
  showWorkflowLaunch,
  workflowLaunchReadiness,
} from "@/features/platform/workflow-launch";
import { AppProblem, asProblem } from "@/shared/api/problem";
import AsyncState from "@/shared/ui/AsyncState.vue";
import PageFrame from "@/shared/ui/PageFrame.vue";
import { useProblemMessage } from "@/shared/ui/problem-message";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import type { AsyncEntityOptionPage } from "@/shared/ui/async-entity-picker";
import type { AsyncEntityOption } from "@/shared/ui/async-entity-picker";
import {
  loadAgentCatalogPage,
  loadAssignedAgent,
} from "@/features/agents/catalog/api";
import WorkflowOverviewFields from "@/features/workflows/WorkflowOverviewFields.vue";
import WorkflowStepDisclosure from "@/features/workflows/WorkflowStepDisclosure.vue";
import EffectiveCapabilityCatalog from "@/features/agents/detail/EffectiveCapabilityCatalog.vue";
const platform = usePlatformStore();
const route = useRoute();
const editorId = useId();
const inputControlName = (index: number, control: string) =>
  `${editorId}-input-${String(index)}-${control}`;
const stepControlName = (index: number, control: string) =>
  `${editorId}-step-${String(index)}-${control}`;
const assistantForm = computed(() => route.query.assistantForm === "1");
const { t } = useI18n();
const problemMessage = useProblemMessage();
const projectRef = computed(() => String(route.params.projectRef));
const workflowRef = computed(() => String(route.params.workflowRef));
const workflow = computed(() => platform.workflows[workflowRef.value]);
const canEdit = computed(() => workflow.value?.nextActions.includes("EDIT"));
const firstStepHintId = `${editorId}-first-step-hint`;
const launchReadiness = computed(() => workflowLaunchReadiness(workflow.value));
const canLaunch = computed(
  () => launchReadiness.value?.allowedToSubmit === true,
);
const launchExplanation = computed(() =>
  busy.value
    ? t("common.loading")
    : dirty.value
      ? t("runtime.localChanges")
      : !launchReadiness.value
        ? t("workflowLaunch.missing")
        : !canLaunch.value
          ? t(`workflowLaunch.reasons.${launchReadiness.value.reason}`)
          : t(
              `workflowLaunch.operational.${launchReadiness.value.operationalState}`,
            ),
);
const assignedAgents = ref<Record<string, AsyncEntityOption>>({});
const assignedAgentsLoading = ref(false);
const assignedAgentsProblem = ref<AppProblem>();
const assignedAgentsRetry = ref(0);
async function searchAgents(
  query: string,
  pageToken: string | undefined,
  signal: AbortSignal,
  pageSize = 40,
): Promise<AsyncEntityOptionPage> {
  const project = projectRef.value;
  const page = await loadAgentCatalogPage(
    { projectRef: project, query, pageToken, pageSize },
    signal,
  );
  if (page.items.some((agent) => agent.projectRef !== project))
    throw new Error("Workflow agent selector scope mismatch");
  return {
    items: page.items
      .filter((agent) => !agent.system)
      .map((agent) => ({
        ref: agent.ref,
        title: agent.name,
        description: agent.purpose,
        meta: agent.roleDescription,
      })),
    nextPageToken: page.nextPageToken,
  };
}
function selectedAgent(ref: string) {
  if (!ref) return undefined;
  return (
    assignedAgents.value[ref] ?? {
      ref,
      title: t(
        assignedAgentsLoading.value
          ? "common.loading"
          : "workflows.assignedAgentUnavailable",
      ),
      disabled: true,
    }
  );
}
function selectAgent(value: unknown, step?: WorkflowStepInput): void {
  if (!canEdit.value || busy.value) return;
  const ref = typeof value === "string" ? value : "";
  if (step) step.agentRef = ref;
  else form.coordinatorAgentRef = ref;
}
const busy = ref(false);
const publishedCapabilitiesStep = ref("");
const openStepIndex = ref<number | undefined>();
function toggleStep(index: number, event: Event) {
  if ((event.currentTarget as HTMLDetailsElement).open)
    openStepIndex.value = index;
  else if (openStepIndex.value === index) openStepIndex.value = undefined;
}
function publishedStep(position: number) {
  return workflow.value?.state === "PUBLISHED"
    ? workflow.value.steps.find((step) => step.position === position)
    : undefined;
}
function promptTarget(position: number) {
  return workflow.value && !dirty.value
    ? workflowStagePromptTarget(workflow.value, position)
    : undefined;
}
function savedPromptTarget(position: number) {
  return workflow.value
    ? workflowStagePromptTarget(workflow.value, position)
    : undefined;
}
const problem = ref<AppProblem>();
let loadGeneration = 0;
const form = reactive({
  reworkPolicy: "" as "" | "OWNER_APPROVED_UPSTREAM_V1",
  executionMode: "MANAGER_DRIVEN" as "MANAGER_DRIVEN" | "SERVER_DAG_V1",
  resultEvidenceProfile: undefined as
    | "GITHUB_REVIEW_QA_V1"
    | "GITHUB_PDLC_V1"
    | undefined,
  name: "",
  purpose: "",
  coordinatorAgentRef: "",
  maxConcurrency: 2,
  timeoutSeconds: 7200,
  completionCriteria: "",
  inputFields: [] as WorkflowInputFieldInput[],
  steps: [] as WorkflowStepInput[],
});
const savedForm = ref("");
const serverMode = computed(() => form.executionMode === "SERVER_DAG_V1");
const validDAG = computed(
  () =>
    !serverMode.value ||
    validWorkflowDAG(
      form.steps,
      form.maxConcurrency,
      form.name +
        form.purpose +
        form.completionCriteria +
        form.steps
          .map((step) => step.name + step.purpose + step.expectedResult)
          .join(""),
      "ref",
      form.reworkPolicy,
      form.resultEvidenceProfile,
      true,
    ),
);
function changeEvidenceProfile(event: Event): void {
  if (
    !canEdit.value ||
    busy.value ||
    !(event.target instanceof HTMLSelectElement)
  )
    return;
  const value = event.target.value;
  if (
    value !== "" &&
    value !== "GITHUB_REVIEW_QA_V1" &&
    value !== "GITHUB_PDLC_V1"
  )
    return;
  form.resultEvidenceProfile = value || undefined;
  form.steps = workflowEvidenceProfileSteps(
    form.steps,
    form.resultEvidenceProfile,
  );
}
function modeEditable(): boolean {
  return canEdit.value === true && !busy.value;
}
async function changeMode(event: Event): Promise<void> {
  const target = event.target as HTMLSelectElement;
  const mode = target.value;
  target.value = form.executionMode;
  if (
    !modeEditable() ||
    (mode !== "MANAGER_DRIVEN" && mode !== "SERVER_DAG_V1") ||
    mode === form.executionMode
  )
    return;
  const before = JSON.stringify(form);
  const generation = loadGeneration;
  const context = `${projectRef.value}/${workflowRef.value}`;
  if (
    !(await requestConfirmation(t("workflowResults.modeChange"))) ||
    !modeEditable() ||
    loadGeneration !== generation ||
    context !== `${projectRef.value}/${workflowRef.value}` ||
    JSON.stringify(form) !== before
  )
    return;
  form.steps = workflowModeSteps(form.steps, mode, "ref", true);
  form.executionMode = mode;
  if (mode !== "SERVER_DAG_V1") form.resultEvidenceProfile = undefined;
  if (mode !== "SERVER_DAG_V1") form.reworkPolicy = "";
}
// Повторный вызов после await читает актуальные режим и разрешение редактирования.
function reworkModeEditable(): boolean {
  return modeEditable() && serverMode.value;
}
async function changeReworkPolicy(
  value: "" | "OWNER_APPROVED_UPSTREAM_V1",
): Promise<void> {
  if (!reworkModeEditable() || value === form.reworkPolicy) return;
  const before = JSON.stringify(form),
    generation = loadGeneration;
  const context = `${projectRef.value}/${workflowRef.value}`;
  if (
    !(await requestConfirmation(t("workflowResults.reworkChange"))) ||
    !reworkModeEditable() ||
    loadGeneration !== generation ||
    context !== `${projectRef.value}/${workflowRef.value}` ||
    JSON.stringify(form) !== before
  )
    return;
  form.reworkPolicy = value;
}
function changeResultStep(
  step: WorkflowStepInput,
  field: "ref" | "dependsOn" | "resultRequirements",
  value: unknown,
): void {
  if (!canEdit.value || busy.value || !form.steps.includes(step)) return;
  if (field === "ref" && typeof value === "string") step.ref = value;
  else if (field === "dependsOn" && Array.isArray(value))
    step.dependsOn = value as string[];
  // Ввод может быть незавершённым; validDAG закрывает сохранение до полной проверки.
  else if (field === "resultRequirements" && Array.isArray(value))
    step.resultRequirements = value as WorkflowResultRequirement[];
}
const dirty = computed(
  () => savedForm.value !== "" && JSON.stringify(form) !== savedForm.value,
);
const needsFirstStep = computed(
  () =>
    workflow.value?.nextActions.includes("VALIDATE") && form.steps.length === 0,
);
const missingFileSteps = computed(() =>
  serverMode.value
    ? form.steps.flatMap((step, index) =>
        missingWorkflowFileAccess(
          step.resultRequirements,
          step.requiredCapabilityKeys,
        )
          ? [index + 1]
          : [],
      )
    : [],
);
const reviewSubjects = computed(() =>
  workflowReviewSubjects(
    form.steps,
    "ref",
    form.reworkPolicy,
    form.resultEvidenceProfile,
  ),
);
const publicationHintId = `${editorId}-publication-hint`;
const fileAccessHint = computed(() =>
  missingFileSteps.value.length
    ? t("workflowResults.missingFileSteps", {
        steps: missingFileSteps.value.join(", "),
      })
    : undefined,
);
const publicationHint = computed(() => {
  const invalid = reviewSubjects.value.invalidSteps;
  if (!serverMode.value || !invalid.length) return fileAccessHint.value;
  return [
    t("workflowResults.reviewSubjectSteps", { steps: invalid.join(", ") }),
    t("workflowResults.reviewSubjectHelp"),
    fileAccessHint.value,
  ]
    .filter(Boolean)
    .join(" ");
});
watch(
  () => [
    projectRef.value,
    assignedAgentsRetry.value,
    form.coordinatorAgentRef,
    ...form.steps.map((step) => step.agentRef),
  ],
  async (_values, _previous, onCleanup) => {
    const project = projectRef.value;
    const refs = [
      ...new Set(
        [
          form.coordinatorAgentRef,
          ...form.steps.map((step) => step.agentRef),
        ].filter((ref): ref is string => Boolean(ref)),
      ),
    ];
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    assignedAgents.value = {};
    assignedAgentsLoading.value = refs.length > 0;
    assignedAgentsProblem.value = undefined;
    const resolved: Record<string, AsyncEntityOption> = {};
    let firstFailure: unknown;
    for (let offset = 0; offset < refs.length; offset += 4) {
      const batch = await Promise.allSettled(
        refs
          .slice(offset, offset + 4)
          .map((ref) => loadAssignedAgent(project, ref, controller.signal)),
      );
      if (controller.signal.aborted) return;
      for (const result of batch) {
        if (result.status === "rejected") {
          firstFailure ??= result.reason ?? new Error("Agent lookup failed");
          continue;
        }
        const agent = result.value;
        resolved[agent.ref] = {
          ref: agent.ref,
          title: agent.name,
          description: agent.purpose,
        };
      }
    }
    if (controller.signal.aborted) return;
    assignedAgents.value = resolved;
    assignedAgentsLoading.value = false;
    if (firstFailure !== undefined)
      assignedAgentsProblem.value = asProblem(firstFailure);
  },
  { immediate: true },
);
watch(workflow, (current) => {
  if (!current) return;
  const refreshed = workflowEditorAfterAuthoritativeUpdate(
    form,
    savedForm.value,
    projectRef.value,
    workflowRef.value,
    current,
  );
  if (!refreshed) return;
  Object.assign(form, refreshed);
  savedForm.value = JSON.stringify(form);
});
useUnsavedChanges(dirty, () => t("managed.discard"));
const validCompletionText = computed(
  () => Array.from(form.completionCriteria).length <= 2000,
);
const validStepText = computed(() =>
  form.steps.every(
    (step) =>
      (!step.humanGate || step.gateDecisions.length > 0) &&
      !!step.purpose.trim() &&
      !step.purpose.includes("\0") &&
      step.expectedResult.length <= 1000 &&
      !step.expectedResult.includes("\0"),
  ),
);
function addInputField() {
  if (!canEdit.value || busy.value) return;
  const fieldId = inputControlName(form.inputFields.length, "label");
  form.inputFields.push({
    label: "",
    description: "",
    valueType: "TEXT",
    required: false,
    options: [],
  });
  void nextTick(() => document.getElementById(fieldId)?.focus());
}
function removeInputField(index: number) {
  if (!canEdit.value) return;
  form.inputFields.splice(index, 1);
}
function updateFieldOptions(field: WorkflowInputFieldInput, event: Event) {
  field.options = (event.target as HTMLInputElement).value
    .split("\n")
    .map((item) => item.trim())
    .filter(Boolean);
}
function toggleCapability(
  step: WorkflowStepInput,
  key: string,
  enabled: boolean,
) {
  if (!canEdit.value || busy.value) return;
  const index = step.requiredCapabilityKeys.indexOf(key);
  if (index >= 0 && !enabled) step.requiredCapabilityKeys.splice(index, 1);
  else if (index < 0 && enabled) step.requiredCapabilityKeys.push(key);
}
function setApprovalTimeout(step: WorkflowStepInput, event: Event) {
  const value = (event.target as HTMLInputElement).value;
  if (value === "") delete step.approvalTimeoutSeconds;
  else step.approvalTimeoutSeconds = Number(value);
}

function applyGateSettings(step: WorkflowStepInput) {
  if (!step.humanGate) delete step.approvalTimeoutSeconds;
  else if (!step.gateDecisions.length)
    step.gateDecisions = initialGateDecisions();
}

function toggleDecision(
  step: WorkflowStepInput,
  decision: WorkflowStepInput["gateDecisions"][number],
) {
  const index = step.gateDecisions.indexOf(decision);
  if (index >= 0) step.gateDecisions.splice(index, 1);
  else step.gateDecisions.push(decision);
}
function addStep() {
  if (
    !canEdit.value ||
    busy.value ||
    form.steps.length >= (serverMode.value ? 12 : 200)
  )
    return;
  openStepIndex.value = form.steps.length;
  form.steps.push({
    ...(serverMode.value
      ? {
          ref: newWorkflowStepKey(form.steps.map((step) => step.ref)),
          dependsOn: [],
          resultRequirements: [],
        }
      : {}),
    position: form.steps.length + 1,
    name: "",
    purpose: "",
    agentRef: "",
    parallel: false,
    parallelGroup: 0,
    timeoutSeconds: 1800,
    expectedResult: "",
    humanGate: false,
    gateDecisions: initialGateDecisions(),
    requiredCapabilityKeys: [],
  });
}
function removeStep(index: number) {
  if (!canEdit.value) return;
  const current = openStepIndex.value;
  form.steps.splice(index, 1);
  if (current === index)
    openStepIndex.value = form.steps.length
      ? Math.min(index, form.steps.length - 1)
      : undefined;
  else if (current !== undefined && current > index)
    openStepIndex.value = current - 1;
  form.steps.forEach((step, position) => {
    step.position = position + 1;
  });
}
async function load(preserveDraft = false) {
  const current = ++loadGeneration;
  const project = projectRef.value;
  const target = workflowRef.value;
  problem.value = undefined;
  try {
    await Promise.all([
      platform.loadWorkflow(target),
      platform.loadCapabilities(),
    ]);
    if (current !== loadGeneration) return;
    if (workflow.value && workflow.value.projectRef !== project)
      throw new Error("Workflow project scope mismatch");
    if (workflow.value && !preserveDraft) {
      Object.assign(form, workflowEditorInput(workflow.value));
      savedForm.value = JSON.stringify(form);
    }
  } catch (error) {
    if (current === loadGeneration) problem.value = asProblem(error);
  }
}
async function save() {
  if (
    !workflow.value ||
    !canEdit.value ||
    busy.value ||
    !validStepText.value ||
    !validDAG.value ||
    !validCompletionText.value
  )
    return;
  const invalidField = [
    { field: "NAME", value: form.name, maxLength: 160 },
    { field: "PURPOSE", value: form.purpose, maxLength: 1000 },
  ].find(
    ({ value, maxLength }) =>
      !value.trim() ||
      Array.from(value).length > maxLength ||
      value.includes("\0"),
  );
  if (invalidField) {
    problem.value = new AppProblem({
      status: 400,
      code: `WORKFLOW_${invalidField.field}_INVALID`,
      kind: "unknown",
      retryable: false,
    });
    return;
  }
  const current = loadGeneration;
  busy.value = true;
  problem.value = undefined;
  try {
    await platform.saveWorkflow(
      projectRef.value,
      { ...form, reworkPolicy: form.reworkPolicy || undefined },
      workflow.value,
    );
    if (current === loadGeneration) await load();
  } catch (error) {
    if (current === loadGeneration) problem.value = asProblem(error);
  } finally {
    busy.value = false;
  }
}
async function command(action: "VALIDATE" | "PUBLISH" | "ARCHIVE") {
  if (
    !workflow.value?.nextActions.includes(action) ||
    busy.value ||
    dirty.value ||
    (action === "VALIDATE" && needsFirstStep.value) ||
    (action !== "ARCHIVE" && publicationHint.value)
  )
    return;
  busy.value = true;
  try {
    await platform.changeWorkflow(workflow.value, action);
    await load();
  } catch (error) {
    problem.value = asProblem(error);
  } finally {
    busy.value = false;
  }
}
function launchRoute(): string {
  const query = new URLSearchParams({
    targetType: "WORKFLOW",
    targetRef: workflow.value?.ref ?? "",
  });
  return `/projects/${projectRef.value}/runs/new?${query.toString()}`;
}
watch(
  () => [projectRef.value, workflowRef.value],
  () => {
    publishedCapabilitiesStep.value = "";
    void load();
  },
  { immediate: true },
);
onBeforeUnmount(() => {
  loadGeneration += 1;
});
</script>
<template>
  <Teleport to="#assistant-form-slot" :disabled="!assistantForm" defer>
    <PageFrame
      :title="workflow?.name ?? $t('workflows.title')"
      :subtitle="workflow?.purpose"
      ><template #actions
        ><StatusBadge
          v-if="workflow"
          :state="dirty ? 'DRAFT' : workflow.state"
          :label="dirty ? $t('runtime.localChanges') : undefined"
        />
        <ResourceIconEditor
          v-if="workflow && !assistantForm && !dirty"
          :target="workflow"
        />
        <RouterLink
          v-if="canLaunch && !dirty && !busy"
          class="button button--primary"
          aria-describedby="workflow-launch-explanation"
          :to="launchRoute()"
          ><Play :size="16" />{{ $t("common.launch") }}</RouterLink
        ><button
          v-else-if="showWorkflowLaunch(workflow)"
          class="button button--primary"
          type="button"
          disabled
          :title="launchExplanation"
          aria-describedby="workflow-launch-explanation"
        >
          <Play :size="16" />{{ $t("common.launch") }}</button
        ><button
          v-if="workflow?.nextActions.includes('VALIDATE')"
          class="button"
          type="button"
          :disabled="busy || dirty || needsFirstStep || !!publicationHint"
          :aria-describedby="
            needsFirstStep
              ? firstStepHintId
              : publicationHint
                ? publicationHintId
                : undefined
          "
          :title="
            needsFirstStep ? $t('workflows.firstStepRequired') : publicationHint
          "
          @click="command('VALIDATE')"
        >
          <Check :size="16" />{{ $t("workflows.validate") }}</button
        ><button
          v-if="workflow?.nextActions.includes('PUBLISH')"
          class="button button--primary"
          type="button"
          :disabled="busy || dirty || !!publicationHint"
          :aria-describedby="publicationHint ? publicationHintId : undefined"
          :title="publicationHint"
          @click="command('PUBLISH')"
        >
          <Upload :size="16" />{{ $t("workflows.publish") }}
        </button></template
      >
      <p
        v-if="workflow && launchReadiness?.reason !== 'PERMISSION_REQUIRED'"
        id="workflow-launch-explanation"
        role="status"
      >
        {{ launchExplanation }}
      </p>
      <AsyncState
        :loading="platform.loading.workflow"
        :problem="platform.problems.workflow"
        @retry="load"
        ><div v-if="workflow" class="workflow-layout">
          <ProblemNotice
            v-if="assignedAgentsProblem"
            :problem="assignedAgentsProblem"
            compact
            @retry="assignedAgentsRetry += 1"
          />
          <ul
            v-if="(workflow.draft ?? workflow).validationMessages.length"
            class="problem"
            role="status"
          >
            <li
              v-for="message in (workflow.draft ?? workflow).validationMessages"
              :key="message"
            >
              {{ problemMessage(message, "errors.validation") }}
            </li>
          </ul>
          <fieldset
            id="workflow-editor"
            class="workflow-editor"
            :disabled="!canEdit || busy"
          >
            <legend class="sr-only">{{ $t("workflows.steps") }}</legend>
            <div class="form-grid">
              <WorkflowReworkPolicyControl
                v-if="serverMode"
                :value="form.reworkPolicy"
                :disabled="!canEdit || busy"
                @change="changeReworkPolicy"
              />
              <WorkflowOverviewFields
                v-model:name="form.name"
                v-model:purpose="form.purpose"
                v-model:timeout-seconds="form.timeoutSeconds"
                v-model:max-concurrency="form.maxConcurrency"
                :concurrency-limit="serverMode ? 2 : 100"
                v-model:completion-criteria="form.completionCriteria"
                :coordinator-agent-ref="form.coordinatorAgentRef"
                :selected-coordinator="selectedAgent(form.coordinatorAgentRef)"
                :load-agents="searchAgents"
                :project-ref="projectRef"
                :disabled="!canEdit || busy"
                @select-coordinator="selectAgent($event.ref)"
                @clear-coordinator="selectAgent('')"
              />
              <label class="field">
                <span>{{ $t("workflowResults.mode") }}</span>
                <select
                  :id="`${editorId}-mode`"
                  :name="`${editorId}-mode`"
                  :value="form.executionMode"
                  :disabled="!canEdit || busy"
                  @change="changeMode"
                >
                  <option
                    v-for="mode in ['MANAGER_DRIVEN', 'SERVER_DAG_V1']"
                    :key="mode"
                    :value="mode"
                  >
                    {{ $t(`workflowResults.modes.${mode}`) }}
                  </option>
                </select>
              </label>
              <label v-if="serverMode" class="field">
                <span>{{ $t("workflowResults.evidenceProfile") }}</span>
                <select
                  :value="form.resultEvidenceProfile ?? ''"
                  @change="changeEvidenceProfile"
                  :disabled="busy || !canEdit"
                  :aria-label="$t('workflowResults.evidenceProfile')"
                >
                  <option value="">
                    {{ $t("workflowResults.evidenceStandard") }}
                  </option>
                  <option value="GITHUB_REVIEW_QA_V1">
                    {{ $t("workflowResults.evidenceNative") }}
                  </option>
                  <option value="GITHUB_PDLC_V1">
                    {{ $t("workflowResults.evidencePDLC") }}
                  </option>
                </select>
                <small>{{
                  $t(
                    form.resultEvidenceProfile
                      ? "workflowResults.evidenceHelp"
                      : "workflowResults.evidenceStandardHelp",
                  )
                }}</small>
              </label>
              <p v-if="serverMode">{{ $t("workflowResults.bounds") }}</p>
              <p v-if="!validDAG" class="field-error" role="status">
                {{ $t("workflowResults.invalid") }}
              </p>
            </div>
            <section class="editor-section">
              <div class="section-header">
                <div>
                  <h2>{{ $t("workflows.inputFields") }}</h2>
                  <p>{{ $t("workflows.inputFieldsHint") }}</p>
                </div>
                <button
                  v-if="canEdit"
                  class="button"
                  type="button"
                  :disabled="busy"
                  @click="addInputField"
                >
                  {{ $t("workflows.addInputField") }}
                </button>
              </div>
              <div v-if="form.inputFields.length" class="input-field-list">
                <article
                  v-for="(field, index) in form.inputFields"
                  :key="field.key ?? index"
                  class="input-field-card panel form-grid"
                >
                  <label class="field"
                    ><span>{{ $t("workflows.inputLabel") }}</span
                    ><input
                      v-model.trim="field.label"
                      :id="inputControlName(index, 'label')"
                      :name="inputControlName(index, 'label')"
                      required
                      maxlength="160" /></label
                  ><label class="field"
                    ><span>{{ $t("workflows.inputType") }}</span
                    ><select
                      v-model="field.valueType"
                      :id="inputControlName(index, 'type')"
                      :name="inputControlName(index, 'type')"
                    >
                      <option value="TEXT">
                        {{ $t("workflows.inputTypes.TEXT") }}
                      </option>
                      <option value="LONG_TEXT">
                        {{ $t("workflows.inputTypes.LONG_TEXT") }}
                      </option>
                      <option value="NUMBER">
                        {{ $t("workflows.inputTypes.NUMBER") }}
                      </option>
                      <option value="BOOLEAN">
                        {{ $t("workflows.inputTypes.BOOLEAN") }}
                      </option>
                      <option value="DATE">
                        {{ $t("workflows.inputTypes.DATE") }}
                      </option>
                      <option value="SELECT">
                        {{ $t("workflows.inputTypes.SELECT") }}
                      </option>
                    </select></label
                  ><label class="field field--wide"
                    ><span>{{ $t("workflows.inputDescription") }}</span
                    ><input
                      v-model.trim="field.description"
                      :id="inputControlName(index, 'description')"
                      :name="inputControlName(index, 'description')"
                      maxlength="500" /></label
                  ><label
                    v-if="field.valueType === 'SELECT'"
                    class="field field--wide"
                    ><span>{{ $t("workflows.inputOptions") }}</span
                    ><VoiceTextarea
                      :disabled="!canEdit || busy"
                      :value="field.options.join('\n')"
                      required
                      @input="updateFieldOptions(field, $event)" /></label
                  ><label class="check-field"
                    ><input
                      v-model="field.required"
                      :id="inputControlName(index, 'required')"
                      :name="inputControlName(index, 'required')"
                      type="checkbox"
                    />{{ $t("workflows.inputRequired") }}</label
                  ><button
                    v-if="canEdit"
                    class="button button--danger input-field-remove"
                    type="button"
                    @click="removeInputField(index)"
                  >
                    {{ $t("common.delete") }}
                  </button>
                </article>
              </div>
              <p v-else class="empty-inline">
                {{ $t("workflows.noInputFields") }}
              </p>
            </section>
            <div class="section-header">
              <h2>{{ $t("workflows.steps") }}</h2>
              <button
                v-if="canEdit"
                class="button"
                type="button"
                @click="addStep"
                :disabled="busy || form.steps.length >= (serverMode ? 12 : 200)"
              >
                <Plus :size="16" />{{ $t("common.create") }}
              </button>
            </div>
            <p v-if="needsFirstStep" :id="firstStepHintId" class="empty-inline">
              {{ $t("workflows.firstStepRequired") }}
            </p>
            <p
              v-if="
                publicationHint &&
                (canEdit ||
                  workflow.nextActions.includes('PUBLISH') ||
                  workflow.nextActions.includes('VALIDATE'))
              "
              :id="publicationHintId"
              class="field-error"
              role="status"
            >
              {{ publicationHint }}
            </p>
            <div class="workflow-step-list">
              <WorkflowStepDisclosure
                v-for="(step, index) in form.steps"
                :key="index"
                :open="openStepIndex === index"
                :number="index + 1"
                :name="step.name"
                :agent-title="selectedAgent(step.agentRef ?? '')?.title"
                :dependency-plan="
                  serverMode
                    ? {
                        dependsOn: step.dependsOn,
                        earlier: form.steps
                          .slice(0, index)
                          .map((prior) => prior.ref),
                      }
                    : undefined
                "
                :parallel="step.parallel"
                :parallel-group="step.parallelGroup"
                :human-gate="step.humanGate"
                :needs-attention="
                  !step.name.trim() ||
                  !step.purpose.trim() ||
                  step.purpose.includes('\0') ||
                  step.expectedResult.length > 1000 ||
                  step.expectedResult.includes('\0') ||
                  (step.humanGate && !step.gateDecisions.length)
                "
                @toggle="toggleStep(index, $event)"
              >
                <WorkflowResultContractEditor
                  v-if="serverMode"
                  :evidence-profile="form.resultEvidenceProfile"
                  :review-subjects="reviewSubjects.allowed"
                  :step-key="step.ref ?? ''"
                  :dependencies="step.dependsOn"
                  :required-capabilities="step.requiredCapabilityKeys"
                  :requirements="step.resultRequirements"
                  :predecessors="
                    form.steps.slice(0, index).map((prior) => ({
                      key: prior.ref ?? '',
                      name: prior.name,
                      artifactKeys: (prior.resultRequirements ?? [])
                        .filter((item) => item.kind === 'ARTIFACT')
                        .map((item) => item.key),
                    }))
                  "
                  :disabled="!canEdit || busy"
                  @key="changeResultStep(step, 'ref', $event)"
                  @dependencies="changeResultStep(step, 'dependsOn', $event)"
                  @requirements="
                    changeResultStep(step, 'resultRequirements', $event)
                  "
                />
                <div class="form-grid">
                  <label class="field"
                    ><span>{{ $t("workflows.stepName") }}</span
                    ><input
                      v-model.trim="step.name"
                      :id="stepControlName(index, 'name')"
                      :name="stepControlName(index, 'name')"
                      required
                  /></label>
                  <div class="field">
                    <span>{{ $t("workflows.stepAgent") }}</span
                    ><AsyncEntityPicker
                      :model-value="step.agentRef || null"
                      :selected="selectedAgent(step.agentRef ?? '')"
                      :load-page="searchAgents"
                      :disabled="!canEdit || busy"
                      :trigger-label="$t('workflows.stepAgent')"
                      @update:model-value="selectAgent($event, step)"
                    />
                  </div>
                  <div class="field--wide workflow-prompt-layout">
                    <div class="workflow-prompt-editor">
                      <span>{{ $t("common.purpose") }}</span>
                      <TemplateSourceField
                        v-model="step.purpose"
                        :target="savedPromptTarget(step.position)"
                        :label="$t('common.purpose')"
                        :disabled="!canEdit || busy"
                      />
                    </div>
                    <PromptTargetPreview
                      class="workflow-prompt-aside"
                      :target="promptTarget(step.position)"
                      :disabled="busy || dirty"
                      :disabled-reason="$t('promptContext.saveStage')"
                    />
                  </div>
                  <label v-if="!serverMode" class="check-field"
                    ><input
                      v-model="step.parallel"
                      :id="stepControlName(index, 'parallel')"
                      :name="stepControlName(index, 'parallel')"
                      type="checkbox"
                    />{{ $t("workflows.parallel") }}</label
                  ><label class="check-field"
                    ><input
                      v-model="step.humanGate"
                      @change="applyGateSettings(step)"
                      :id="stepControlName(index, 'human-gate')"
                      :name="stepControlName(index, 'human-gate')"
                      type="checkbox"
                    />{{ $t("workflows.humanGate") }}</label
                  >
                  <fieldset
                    v-if="step.humanGate"
                    class="choice-field field--wide"
                  >
                    <legend>{{ $t("workflows.gateDecisions") }}</legend>
                    <label
                      v-for="decision in gateDecisionOptions"
                      :key="decision"
                      class="check-field"
                    >
                      <input
                        type="checkbox"
                        :id="stepControlName(index, `gate-${decision}`)"
                        :name="stepControlName(index, `gate-${decision}`)"
                        :checked="step.gateDecisions.includes(decision)"
                        @change="toggleDecision(step, decision)"
                      />{{ $t(`workflows.gateDecision.${decision}`) }}
                    </label>
                    <span
                      v-if="!step.gateDecisions.length"
                      role="status"
                      class="field-error"
                      >{{ $t("workflows.chooseGateDecision") }}</span
                    >
                  </fieldset>
                  <p
                    v-if="
                      canEdit &&
                      step.agentRef &&
                      !step.requiredCapabilityKeys.includes(
                        'platform.artifact.manage',
                      )
                    "
                    class="field--wide field-hint"
                  >
                    {{ $t("workflows.fileAccessHint") }}
                  </p>
                  <details class="field--wide step-advanced">
                    <summary>{{ $t("common.advanced") }}</summary>
                    <div class="form-grid advanced-grid">
                      <label v-if="!serverMode && step.parallel" class="field"
                        ><span>{{ $t("workflows.parallelGroup") }}</span
                        ><input
                          v-model.number="step.parallelGroup"
                          :id="stepControlName(index, 'parallel-group')"
                          :name="stepControlName(index, 'parallel-group')"
                          type="number"
                          min="0"
                          max="50"
                      /></label>
                      <label class="field"
                        ><span>{{ $t("workflows.stepTimeout") }}</span
                        ><input
                          v-model.number="step.timeoutSeconds"
                          :id="stepControlName(index, 'timeout-seconds')"
                          :name="stepControlName(index, 'timeout-seconds')"
                          type="number"
                          min="1"
                          max="86400"
                          required
                      /></label>
                      <div class="field field--wide">
                        <span>{{ $t("workflows.expectedResult") }}</span
                        ><TemplateSourceField
                          :disabled="!canEdit || busy"
                          :target="savedPromptTarget(step.position)"
                          v-model="step.expectedResult"
                          :label="$t('workflows.expectedResult')"
                        />
                        <span
                          :class="{
                            'text-danger': step.expectedResult.length > 1000,
                          }"
                          >{{ step.expectedResult.length }} / 1000</span
                        >
                      </div>
                      <label v-if="step.humanGate" class="field">
                        <span>{{ $t("workflows.approvalTimeout") }}</span>
                        <input
                          :id="
                            stepControlName(index, 'approval-timeout-seconds')
                          "
                          :name="
                            stepControlName(index, 'approval-timeout-seconds')
                          "
                          type="number"
                          min="1"
                          max="604800"
                          :value="step.approvalTimeoutSeconds ?? ''"
                          @input="setApprovalTimeout(step, $event)"
                        />
                        <span>{{ $t("workflows.approvalTimeoutHelp") }}</span>
                      </label>

                      <fieldset class="choice-field field--wide">
                        <legend>
                          {{ $t("workflows.requiredCapabilities") }}
                        </legend>
                        <div
                          v-if="
                            workflow.publishedRevisionRef &&
                            publishedStep(step.position)?.agentRef
                          "
                          class="published-capabilities"
                        >
                          <button
                            type="button"
                            class="button button--secondary"
                            :aria-expanded="
                              publishedCapabilitiesStep ===
                              publishedStep(step.position)!.ref
                            "
                            @click="
                              publishedCapabilitiesStep =
                                publishedCapabilitiesStep ===
                                publishedStep(step.position)!.ref
                                  ? ''
                                  : publishedStep(step.position)!.ref
                            "
                          >
                            {{ $t("capabilityAuthority.publishedStep") }}
                          </button>
                          <EffectiveCapabilityCatalog
                            v-if="
                              publishedCapabilitiesStep ===
                              publishedStep(step.position)!.ref
                            "
                            :agent-ref="publishedStep(step.position)!.agentRef!"
                            :project-ref="projectRef"
                            :workflow-ref="workflowRef"
                            :workflow-version-ref="
                              workflow.publishedRevisionRef
                            "
                            :step-key="publishedStep(step.position)!.ref"
                            mode="READ"
                            @refresh="load(true)"
                          />
                        </div>
                        <EffectiveCapabilityCatalog
                          v-if="step.agentRef"
                          :agent-ref="step.agentRef"
                          :project-ref="projectRef"
                          mode="REQUIREMENTS"
                          :selected-keys="step.requiredCapabilityKeys"
                          :can-manage="Boolean(canEdit)"
                          :busy="busy"
                          @toggle="
                            (key, enabled) =>
                              toggleCapability(step, key, enabled)
                          "
                        />
                      </fieldset>
                    </div>
                  </details>
                </div>
                <button
                  v-if="canEdit"
                  class="icon-button"
                  type="button"
                  :aria-label="$t('common.delete')"
                  @click="removeStep(index)"
                >
                  <Trash2 :size="16" />
                </button>
              </WorkflowStepDisclosure>
            </div>
            <ProblemNotice v-if="problem" :problem="problem" compact /><button
              v-if="canEdit"
              class="button button--primary workflow-save"
              type="button"
              :disabled="
                busy || !validStepText || !validCompletionText || !validDAG
              "
              @click="save"
            >
              <Save :size="16" />{{ $t("common.save") }}
            </button>
          </fieldset>
        </div></AsyncState
      ></PageFrame
    >
  </Teleport>
</template>
<style scoped>
.text-danger {
  color: var(--danger);
}
.workflow-layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 18px;
}
.workflow-editor {
  display: grid;
  gap: 14px;
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
}
.editor-section {
  display: grid;
  gap: 12px;
}
.section-header p,
.launch-panel p,
.empty-inline,
.secondary-copy {
  margin: 4px 0 0;
  color: var(--muted);
}
.input-field-list {
  display: grid;
  gap: 10px;
}
.input-field-card {
  position: relative;
}
.input-field-remove {
  justify-self: end;
}
.workflow-step-list {
  display: grid;
  gap: 8px;
  min-width: 0;
  max-height: min(68vh, 720px);
  overflow-y: auto;
  overscroll-behavior: contain;
  scrollbar-gutter: stable;
}
.workflow-prompt-layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(330px, 0.42fr);
  align-items: start;
  gap: 14px;
  min-width: 0;
}
.workflow-prompt-editor {
  display: grid;
  align-content: start;
  gap: 6px;
  min-width: 0;
}
.workflow-prompt-editor :deep(.cm-editor) {
  height: 390px;
  min-height: 390px;
}
.workflow-prompt-aside {
  padding-top: 20px;
}
.workflow-prompt-aside :deep(.variable-catalog__list) {
  max-height: 360px;
}
.workflow-save {
  justify-self: start;
}
.check-field {
  display: flex;
  align-items: center;
  gap: 8px;
}
.check-field input {
  width: 20px;
  min-height: 20px;
}
.step-advanced {
  border-top: 1px solid var(--border);
  padding-top: 10px;
}
.step-advanced summary {
  cursor: pointer;
  color: var(--text-secondary);
}
.advanced-grid {
  margin-top: 12px;
}
.choice-field {
  display: flex;
  flex-wrap: wrap;
  gap: 10px 16px;
  margin: 0;
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: 8px;
}
.choice-field legend {
  padding: 0 6px;
  color: var(--text-secondary);
}
.published-capabilities {
  display: grid;
  justify-items: start;
  gap: 12px;
  min-width: 0;
  width: 100%;
}
.published-capabilities:has(> button[aria-expanded="true"]) {
  padding-bottom: 12px;
  border-bottom: 1px solid var(--border);
}
.launch-panel {
  display: grid;
  align-content: start;
  gap: 12px;
}
@media (max-width: 1100px) {
  .workflow-prompt-layout {
    grid-template-columns: minmax(0, 1fr);
  }
  .workflow-prompt-aside {
    padding-top: 0;
  }
  .workflow-prompt-editor :deep(.cm-editor) {
    height: clamp(240px, 36vh, 390px);
    min-height: 240px;
  }
}
@media (max-width: 950px) {
  .workflow-layout {
    grid-template-columns: 1fr;
  }
}
</style>
