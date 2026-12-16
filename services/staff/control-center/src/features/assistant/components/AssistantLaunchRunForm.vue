<script setup lang="ts">
import { computed, ref, useId, watch } from "vue";

import type { EditablePlanOperation } from "@/features/assistant/model";
import {
  useAssistantExecutionSelection,
  synchronizeWorkflowInput,
  createAssistantExecutionFormActions,
} from "@/features/assistant/execution-form-shared";
import {
  assistantWorkflowInputDraft,
  prepareAssistantWorkflowInput,
} from "@/features/assistant/run-input";
import { watchAssistantExecutionTarget } from "@/features/assistant/execution-target-readback";
import {
  launchWorkflowPublication,
  readLaunchRecipeDetails,
} from "@/features/assistant/launch-recipe";
import { environmentReadinessMessage } from "@/features/runtime/environment-readiness-message";
import {
  isEligibleAgent,
  isEligibleWorkflow,
  type ExecutionTargetPickerOption,
} from "@/shared/api/execution-target-picker";
import { requestSignal } from "@/shared/api/client";
import { getAgentRuntimeConfiguration } from "@/shared/api/generated/openapi/sdk.gen";
import type {
  Agent,
  RuntimeEnvironmentSet,
  Workflow,
} from "@/shared/api/generated/openapi/types.gen";
import { unwrap } from "@/shared/api/problem";
import { useI18n } from "vue-i18n";
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import SafeStructuredData from "@/shared/ui/SafeStructuredData.vue";
import { formatAttachmentSize } from "@/shared/ui/attachment-composer";

const props = defineProps<{
  operation: EditablePlanOperation;
  projectRef?: string;
  disabled: boolean;
  inline?: boolean;
}>();
const { locale, t } = useI18n();
const fieldPrefix = `assistant-launch-${useId()}`;
const workflowInputName = (key: string) => `${fieldPrefix}-input-${key}`;
const emit = defineEmits<{
  valid: [value: boolean];
  publicationReady: [value: boolean];
  dirty: [];
  parameter: [key: string, value: string | Record<string, unknown> | undefined];
  target: [
    value: { kind: string; ref?: string; name: string; version?: number },
  ];
}>();
const selected = ref<ExecutionTargetPickerOption>();
const targetProblem = ref(false);
const selectedEnvironment = ref<RuntimeEnvironmentSet>();
const environmentProblem = ref(false);
const rawInput = ref<Record<string, string>>({});
const invalidInitialInputKeys = ref<Set<string>>(new Set());

const {
  parameter,
  stringParameter,
  targetType,
  targetRef,
  workflow,
  selectedOption,
} = useAssistantExecutionSelection(() => props.operation, selected);

const attachmentSetRef = computed(() => stringParameter("attachmentSetRef"));
const workflowPublication = computed(() =>
  launchWorkflowPublication(
    workflow.value?.ref === targetRef.value &&
      workflow.value.projectRef === props.projectRef
      ? workflow.value
      : undefined,
    stringParameter("expectedWorkflowRevisionRef"),
    stringParameter("coordinatorAgentRef"),
  ),
);
const coordinatorRef = computed(() =>
  workflowPublication.value === "CURRENT"
    ? stringParameter("coordinatorAgentRef")
    : undefined,
);
watch(
  () =>
    targetType.value !== "WORKFLOW" || workflowPublication.value === "CURRENT",
  (ready) => emit("publicationReady", ready),
  { immediate: true },
);
const recipeDetails =
  ref<Awaited<ReturnType<typeof readLaunchRecipeDetails>>>();
const recipeLoading = ref(false);
const recipeRetry = ref(0);
watch(
  [
    () => props.projectRef,
    targetType,
    coordinatorRef,
    attachmentSetRef,
    recipeRetry,
  ],
  async ([projectRef, type, coordinatorRef, files], _, onCleanup) => {
    recipeDetails.value = undefined;
    recipeLoading.value = Boolean(projectRef && type);
    if (!projectRef || !type) return;
    const request = new AbortController();
    onCleanup(() => request.abort());
    try {
      const details = await readLaunchRecipeDetails(
        {
          projectRef,
          targetType: type,
          coordinatorRef,
          attachmentSetRef: files || undefined,
        },
        request.signal,
      );
      if (!request.signal.aborted) recipeDetails.value = details;
    } catch (error) {
      if (!request.signal.aborted) throw error;
    } finally {
      if (!request.signal.aborted) recipeLoading.value = false;
    }
  },
  { immediate: true },
);

watch(
  () => JSON.stringify([props.operation.value.ref, parameter("input")]),
  () => {
    const draft = assistantWorkflowInputDraft(parameter("input"));
    invalidInitialInputKeys.value = draft.invalidKeys;
    rawInput.value = draft.rawInput;
  },
  { immediate: true },
);

watchAssistantExecutionTarget(
  [() => props.projectRef, targetType, targetRef] as const,
  selected,
  targetProblem,
  "Assistant run target readback mismatch",
);

watch(
  [() => props.projectRef, targetType, targetRef] as const,
  ([projectRef, type, ref], _previous, onCleanup) => {
    selectedEnvironment.value = undefined;
    environmentProblem.value = false;
    if (!projectRef || type !== "AGENT" || !ref) return;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    void (async () => {
      try {
        const view = (
          await unwrap(
            getAgentRuntimeConfiguration({
              path: { agentRef: ref },
              signal: requestSignal(controller.signal),
            }),
          )
        ).data;
        if (controller.signal.aborted) return;
        if (
          view.configuration.agentRef !== ref ||
          view.environment.projectRef !== projectRef
        )
          throw new Error("Assistant run environment readback mismatch");
        selectedEnvironment.value = view.environment;
      } catch {
        if (!controller.signal.aborted) environmentProblem.value = true;
      }
    })();
  },
  { immediate: true },
);

function inputObject(): Record<string, unknown> | undefined {
  const value = parameter("input");
  return typeof value === "object" && value !== null && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : undefined;
}

function preparedWorkflowInput(): {
  value: Record<string, unknown>;
  problems: Record<string, boolean>;
} {
  const prepared = prepareAssistantWorkflowInput(
    workflow.value?.inputFields ?? [],
    rawInput.value,
  );
  for (const key of invalidInitialInputKeys.value)
    prepared.problems[key] = true;
  return prepared;
}

watch(workflow, (current) => {
  synchronizeWorkflowInput(
    current,
    preparedWorkflowInput,
    inputObject,
    (value) => {
      emit("parameter", "input", value);
      emit("dirty");
    },
  );
});

const inputProblems = computed(() => preparedWorkflowInput().problems);
const summaryInput = computed(() => preparedWorkflowInput().value);
function summaryValue(value: unknown): string {
  if (typeof value === "boolean") return t(value ? "common.yes" : "common.no");
  if (typeof value === "number" || typeof value === "string")
    return String(value);
  return t("common.noData");
}
const valid = computed(() => {
  if (
    !props.projectRef ||
    !targetType.value ||
    !targetRef.value ||
    selected.value?.ref !== targetRef.value ||
    selected.value.targetType !== targetType.value ||
    selected.value.target.projectRef !== props.projectRef ||
    !stringParameter("title").trim() ||
    !stringParameter("task").trim() ||
    !inputObject() ||
    (attachmentSetRef.value && !recipeDetails.value?.files)
  )
    return false;
  return (
    targetType.value !== "WORKFLOW" || !Object.keys(inputProblems.value).length
  );
});
watch(valid, (value) => emit("valid", value), { immediate: true });

function changed(key: string, value: string): void {
  emit("parameter", key, value);
  emit("dirty");
}
function clearWorkflowPublication(): void {
  emit("parameter", "expectedWorkflowRevisionRef", undefined);
  emit("parameter", "coordinatorAgentRef", undefined);
}
function setTargetType(event: Event): void {
  const value = (event.target as HTMLSelectElement).value;
  if (value !== "AGENT" && value !== "WORKFLOW") return;
  clearWorkflowPublication();
  emit("parameter", "targetType", value);
  emit("parameter", "targetRef", "");
  emit("parameter", "input", {});
  if (attachmentSetRef.value) emit("parameter", "attachmentSetRef", "");
  emit("target", { kind: value, name: "" });
  selected.value = undefined;
  rawInput.value = {};
  emit("dirty");
}
function setTargetRef(value: string | null | readonly string[]): void {
  if (value !== null && typeof value !== "string") return;
  const ref = value ?? "";
  if (ref !== targetRef.value) clearWorkflowPublication();
  emit("parameter", "targetRef", ref);
  if (!ref) {
    selected.value = undefined;
    emit("target", { kind: targetType.value ?? "AGENT", name: "" });
  }
  emit("dirty");
}
function selectTarget(option: ExecutionTargetPickerOption): void {
  if (
    option.targetType !== targetType.value ||
    option.target.projectRef !== props.projectRef ||
    (option.targetType === "AGENT"
      ? !isEligibleAgent(option.target as Agent)
      : !isEligibleWorkflow(option.target as Workflow))
  )
    return;
  if (option.ref !== targetRef.value) clearWorkflowPublication();
  selected.value = option;
  emit("target", {
    kind: option.targetType,
    ref: option.ref,
    name: option.title,
    version: option.target.version,
  });
  emit("parameter", "targetRef", option.ref);
  emit("parameter", "input", {});
  rawInput.value = {};
  emit("dirty");
}
const { load: loadPage, change: setWorkflowInput } =
  createAssistantExecutionFormActions(
    () => props.projectRef,
    targetType,
    rawInput,
    invalidInitialInputKeys,
    preparedWorkflowInput,
    (input) => emit("parameter", "input", input),
    () => emit("dirty"),
  );
</script>

<template>
  <div
    class="assistant-launch-form"
    :class="{ 'assistant-launch-form--inline': inline }"
  >
    <div class="assistant-launch-fields">
      <label class="field field--wide">
        <span
          >{{ $t("assistant.planEditor.runTitle")
          }}<span aria-hidden="true" class="required-mark"> *</span></span
        >
        <input
          :value="stringParameter('title')"
          :id="`${fieldPrefix}-title`"
          :name="`${fieldPrefix}-title`"
          maxlength="240"
          required
          :disabled="disabled"
          @input="changed('title', ($event.target as HTMLInputElement).value)"
        />
      </label>
      <label class="field">
        <span>{{ $t("assistant.planEditor.runTargetType") }}</span>
        <select
          :value="targetType"
          :id="`${fieldPrefix}-target-type`"
          :name="`${fieldPrefix}-target-type`"
          :disabled="disabled"
          @change="setTargetType"
        >
          <option value="AGENT">
            {{ $t("assistant.planEditor.runAgent") }}
          </option>
          <option value="WORKFLOW">
            {{ $t("assistant.planEditor.runWorkflow") }}
          </option>
        </select>
      </label>
      <div class="field">
        <span>{{ $t("assistant.planEditor.runTarget") }}</span>
        <AsyncEntityPicker
          :key="targetType"
          :model-value="targetRef"
          :selected="selectedOption"
          :load-page="loadPage"
          :context-key="`${projectRef}:${targetType}`"
          :trigger-label="$t('assistant.planEditor.runTarget')"
          :placeholder="$t('assistant.planEditor.runChooseTarget')"
          :search-placeholder="$t('assistant.planEditor.runSearchTarget')"
          :disabled="disabled || !projectRef || !targetType"
          @update:model-value="setTargetRef"
          @select="selectTarget"
        />
        <small v-if="targetProblem" class="field-error" role="alert">
          {{ $t("assistant.planEditor.runTargetUnavailable") }}
        </small>
        <small
          v-if="
            !disabled &&
            targetType === 'WORKFLOW' &&
            ['UNPINNED', 'STALE'].includes(workflowPublication)
          "
          class="field-error"
          role="status"
        >
          {{
            $t(
              workflowPublication === "STALE"
                ? "assistant.planEditor.runPublicationChanged"
                : "assistant.planEditor.runPublicationUnpinned",
            )
          }}
        </small>
        <small
          v-if="selectedEnvironment && !selectedEnvironment.ready"
          class="field-error"
          role="status"
        >
          {{ $t("assistant.planEditor.runEnvironmentUnavailable") }}
          {{ selectedEnvironment.name }}.
          {{
            selectedEnvironment.readinessBlockers
              .map((code) => environmentReadinessMessage(code, t))
              .join(" · ")
          }}
        </small>
        <small v-else-if="environmentProblem" class="field-error" role="status">
          {{ $t("assistant.planEditor.runEnvironmentCheckFailed") }}
        </small>
      </div>
      <label class="field field--wide">
        <span
          >{{ $t("assistant.planEditor.runTask")
          }}<span aria-hidden="true" class="required-mark"> *</span></span
        >
        <textarea
          :value="stringParameter('task')"
          :id="`${fieldPrefix}-task`"
          :name="`${fieldPrefix}-task`"
          :rows="inline ? 2 : 5"
          required
          maxlength="32768"
          :disabled="disabled"
          @input="changed('task', ($event.target as HTMLTextAreaElement).value)"
        />
      </label>
      <template v-if="workflow?.inputFields.length">
        <strong v-if="!inline">{{
          $t("assistant.planEditor.runWorkflowInput")
        }}</strong>
        <label
          v-for="field in workflow.inputFields"
          :key="field.key"
          class="field"
          :class="{
            'field--wide': field.valueType === 'LONG_TEXT',
            'field--boolean': field.valueType === 'BOOLEAN',
          }"
        >
          <span
            >{{ field.label
            }}<span
              v-if="field.required && field.valueType !== 'BOOLEAN'"
              class="required-mark"
              aria-hidden="true"
            >
              *</span
            ></span
          >
          <select
            v-if="field.valueType === 'SELECT'"
            :required="field.required"
            :value="rawInput[field.key] ?? ''"
            :id="workflowInputName(field.key)"
            :name="workflowInputName(field.key)"
            :disabled="disabled"
            @change="
              setWorkflowInput(
                field,
                ($event.target as HTMLSelectElement).value,
              )
            "
          >
            <option value=""></option>
            <option
              v-for="choice in field.options"
              :key="choice"
              :value="choice"
            >
              {{ choice }}
            </option>
          </select>
          <input
            v-else-if="field.valueType === 'BOOLEAN'"
            :id="workflowInputName(field.key)"
            :name="workflowInputName(field.key)"
            type="checkbox"
            :checked="rawInput[field.key] === 'true'"
            :disabled="disabled"
            @change="
              setWorkflowInput(
                field,
                ($event.target as HTMLInputElement).checked ? 'true' : 'false',
              )
            "
          />
          <textarea
            v-else-if="field.valueType === 'LONG_TEXT'"
            :value="rawInput[field.key] ?? ''"
            :id="workflowInputName(field.key)"
            :name="workflowInputName(field.key)"
            :rows="inline ? 2 : 4"
            :required="field.required"
            maxlength="32768"
            :disabled="disabled"
            @input="
              setWorkflowInput(
                field,
                ($event.target as HTMLTextAreaElement).value,
              )
            "
          />
          <input
            v-else
            :value="rawInput[field.key] ?? ''"
            :id="workflowInputName(field.key)"
            :name="workflowInputName(field.key)"
            :type="
              field.valueType === 'NUMBER'
                ? 'number'
                : field.valueType === 'DATE'
                  ? 'date'
                  : 'text'
            "
            :maxlength="field.valueType === 'TEXT' ? 4000 : undefined"
            :step="field.valueType === 'NUMBER' ? 'any' : undefined"
            :required="field.required"
            :disabled="disabled"
            @input="
              setWorkflowInput(field, ($event.target as HTMLInputElement).value)
            "
          />
          <small v-if="field.description">{{ field.description }}</small>
          <small v-if="inputProblems[field.key]" class="field-error">
            {{ $t("assistant.planEditor.runInputInvalid") }}
          </small>
        </label>
        <p v-if="inputProblems.unknown" class="field-error" role="alert">
          {{ $t("assistant.planEditor.runUnknownInput") }}
        </p>
      </template>
      <details
        v-if="
          targetType === 'AGENT' &&
          inputObject() &&
          Object.keys(inputObject() ?? {}).length
        "
      >
        <summary>{{ $t("assistant.planEditor.runAdditionalInput") }}</summary>
        <SafeStructuredData :value="inputObject() ?? {}" literal />
      </details>
    </div>
    <aside
      v-if="projectRef && targetType"
      class="panel assistant-launch-summary"
      :aria-labelledby="`${fieldPrefix}-summary`"
    >
      <h3 :id="`${fieldPrefix}-summary`">{{ $t("runs.launchSummary") }}</h3>
      <dl>
        <div>
          <dt>{{ $t("app.project") }}</dt>
          <dd>
            {{
              recipeDetails?.projectName ??
              $t(recipeLoading ? "common.loading" : "common.noData")
            }}
          </dd>
        </div>
        <div>
          <dt>{{ $t("common.target") }}</dt>
          <dd>{{ selected?.title ?? $t("common.noData") }}</dd>
        </div>
        <div v-if="targetType === 'WORKFLOW'">
          <dt>{{ $t("workflows.coordinator") }}</dt>
          <dd>
            {{
              recipeDetails?.coordinatorName ??
              $t(recipeLoading ? "common.loading" : "common.noData")
            }}
          </dd>
        </div>
        <div v-if="stringParameter('title').trim()">
          <dt>{{ $t("runs.runTitle") }}</dt>
          <dd>{{ stringParameter("title") }}</dd>
        </div>
        <div v-if="stringParameter('task').trim()">
          <dt>{{ $t("runs.task") }}</dt>
          <dd>{{ stringParameter("task") }}</dd>
        </div>
        <div v-for="field in workflow?.inputFields" :key="field.key">
          <dt>{{ field.label }}</dt>
          <dd>{{ summaryValue(summaryInput[field.key]) }}</dd>
        </div>
        <div>
          <dt>{{ $t("runs.inputFiles") }}</dt>
          <dd>
            <ul v-if="recipeDetails?.files?.length">
              <li v-for="file in recipeDetails.files" :key="file.position">
                {{ file.displayName }} ·
                {{ formatAttachmentSize(file.sizeBytes, locale) }}
              </li>
            </ul>
            <template v-else-if="!attachmentSetRef || recipeDetails?.files">
              {{ $t("runs.newRun.files.selectionEmpty") }}
            </template>
            <template v-else-if="recipeLoading">{{
              $t("common.loading")
            }}</template>
            <template v-else>
              <span role="status">{{ $t("runs.chatFilesUnavailable") }}</span>
              <button
                type="button"
                class="button button--ghost"
                @click="recipeRetry++"
              >
                {{ $t("common.retry") }}
              </button>
            </template>
          </dd>
        </div>
      </dl>
    </aside>
    <p v-if="!valid" class="field-error" role="status">
      {{ $t("assistant.planEditor.runNotReady") }}
    </p>
    <p v-if="!inline" class="assistant-plan-friendly__hint">
      {{ $t("assistant.planEditor.runNextSteps") }}
    </p>
  </div>
</template>

<style scoped>
.assistant-launch-form,
.assistant-launch-fields {
  display: grid;
  gap: 12px;
  min-width: 0;
}
.assistant-launch-summary dl {
  display: grid;
  gap: 8px;
}
.assistant-launch-summary dl > div {
  display: grid;
  grid-template-columns: minmax(0, 35%) minmax(0, 1fr);
  gap: 8px;
}
.assistant-launch-summary dt {
  color: var(--muted);
}
.assistant-launch-summary dd {
  margin: 0;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
.assistant-launch-summary ul {
  margin: 0;
  padding-inline-start: 1.1rem;
}
.assistant-launch-form .field {
  min-width: 0;
}
.assistant-launch-form details {
  min-width: 0;
}
.assistant-launch-form--inline {
  align-items: start;
}
.assistant-launch-form--inline .assistant-launch-fields {
  padding: 14px;
  border: 1px solid var(--border);
  border-radius: 10px;
}
.assistant-launch-fields .field--wide,
.assistant-launch-form > p {
  grid-column: 1 / -1;
}
.assistant-launch-fields .field--boolean {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  align-self: center;
}
.assistant-launch-fields .field--boolean input {
  order: -1;
  width: 18px;
  min-height: 18px;
  accent-color: var(--accent);
}
.assistant-launch-fields .field--boolean small {
  flex: 1 1 100%;
}
.assistant-launch-fields .required-mark {
  color: var(--danger);
}
.assistant-launch-summary h3,
.assistant-launch-summary dl {
  margin: 0;
}
.assistant-launch-summary h3 {
  font-size: 0.94rem;
}
.assistant-launch-summary dl {
  margin-top: 10px;
  font-size: 0.85rem;
}
.assistant-launch-summary dl > div {
  padding-top: 7px;
  border-top: 1px solid var(--hairline);
  overflow-wrap: anywhere;
}
.assistant-launch-form--inline .assistant-launch-summary {
  min-width: 0;
}
@container recipe (min-width: 760px) {
  .assistant-launch-form--inline {
    grid-template-columns: minmax(0, 1.6fr) minmax(280px, 1fr);
  }
  .assistant-launch-form--inline .assistant-launch-fields {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
