<script setup lang="ts">
import { useVariableDescription } from "./variable-labels";
import {
  taskPosition,
  instructionSize,
  taskMarker,
} from "@/features/managed-configurations/task-message";
import TaskMessageHelp from "@/features/managed-configurations/TaskMessageHelp.vue";
import { LoaderCircle, Save, ShieldCheck } from "@lucide/vue";
import { computed, onBeforeUnmount, ref, shallowRef, watch } from "vue";
import { useI18n } from "vue-i18n";
import { useProblemMessage } from "@/shared/ui/problem-message";

import { createTemplateVariableLoader } from "@/features/agents/detail/api";
import {
  createPromptVariableLoader,
  previewContextPrompt,
  type PromptTarget,
} from "./prompt-context";
import EmployeeTemplateButton from "./EmployeeTemplateButton.vue";
import CodeEditorSurface from "@/features/agents/detail/CodeEditorSurface.vue";
import { agentDetailCopy } from "@/features/agents/detail/copy";
import type {
  CodeEditorCompletionItem,
  CodeEditorCompletionProvider,
} from "@/features/agents/detail/code-editor";
import {
  extractTemplateVariables,
  templateVariableInsertion,
  type TemplateVariablePickerItem,
} from "@/features/agents/detail/model";
import TemplateVariableCatalog from "@/features/agents/detail/TemplateVariableCatalog.vue";
import type {
  PromptTemplateDiagnostic,
  PromptTemplatePreview,
} from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import SafeMarkdown from "@/shared/ui/SafeMarkdown.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";

const variableDescription = useVariableDescription();
const props = defineProps<{
  modelValue: string;
  state: "DRAFT" | "VALID" | "INVALID" | "PUBLISHED";
  validationMessages: readonly string[];
  canEdit: boolean;
  canValidate: boolean;
  canPublish: boolean;
  busy: boolean;
  dirty: boolean;
  projectRef: string;
  agentRef?: string;
  agentVersion?: number;
  runtimeRevisionRef?: string;
}>();
const emit = defineEmits<{
  "update:modelValue": [value: string];
  save: [];
  validate: [];
  publish: [];
}>();
const { locale, t } = useI18n();
const problemMessage = useProblemMessage();
const copy = computed(() => agentDetailCopy(locale.value));
const editor = shallowRef<{
  insertAtCursor(value: string): void;
}>();
const materializedPreview = ref<PromptTemplatePreview>();
const materializedBusy = ref(false);
const materializedProblem = ref<AppProblem>();
const target = computed<PromptTarget | undefined>(() =>
  props.agentRef && props.agentVersion
    ? {
        projectRef: props.projectRef,
        targetKind: "AGENT",
        targetRef: props.agentRef,
        context: {
          expectedAgentVersion: props.agentVersion,
          task: locale.value.startsWith("ru")
            ? "Пример задачи"
            : "Example task",
        },
      }
    : undefined,
);
const contextKey = computed(() => JSON.stringify(target.value ?? {}));
let materializedController: AbortController | undefined;
let previewTimer: ReturnType<typeof setTimeout> | undefined;
const taskValid = computed(() => taskPosition(props.modelValue).valid);
const withinLimit = computed(
  () => instructionSize(props.modelValue, "agent").valid,
);
const previewPlaceholder = computed(() => {
  if (withinLimit.value) return t("agents.liveInstructionEmpty");
  return locale.value.startsWith("ru")
    ? "Когда вы сократите текст, предпросмотр обновится автоматически."
    : "The preview will refresh automatically when you shorten the text.";
});
const taskError = computed(() => t("errors.PROMPT_TASK_MESSAGE_REQUIRED"));
const validationLabels = computed(() =>
  props.validationMessages.map((message) =>
    problemMessage(
      message,
      "errors.PROMPT_TEMPLATE_INVALID",
      "templateAvailability",
    ),
  ),
);
const usedVariables = computed(() =>
  extractTemplateVariables(props.modelValue),
);
const loadVariables = computed(() =>
  target.value
    ? createPromptVariableLoader(target.value)
    : createTemplateVariableLoader(props.projectRef, {
        agentRef: props.agentRef,
        runtimeRevisionRef: props.runtimeRevisionRef,
      }),
);
const diagnostics = computed(
  () =>
    materializedProblem.value?.diagnostics ??
    materializedPreview.value?.diagnostics ??
    [],
);

const diagnosticLabels: Partial<Record<string, string>> = {
  PROMPT_TEMPLATE_VARIABLE_UNKNOWN: "agents.liveInstructionUnknownVariable",
  PROMPT_TEMPLATE_SYNTAX_INVALID: "agents.liveInstructionSyntaxError",
  PERMISSION_REQUIRED: "agents.liveInstructionPermissionRequired",
  RUNTIME_CONTEXT_REQUIRED: "agents.liveInstructionRuntimeRequired",
};

function diagnosticLabel(diagnostic: PromptTemplateDiagnostic): string {
  if (diagnostic.code === "PROMPT_MATERIALIZATION_TOO_LARGE")
    return locale.value.startsWith("ru")
      ? "Собранный запрос превышает 256 КиБ. Уменьшите шаблон, объём данных или число вложений. Текст не был обрезан."
      : "The assembled request exceeds 256 KiB. Reduce the template, data or attachment count. No text was truncated.";
  if (diagnostic.code === "PROMPT_TASK_MESSAGE_REQUIRED")
    return taskError.value;
  const key = diagnosticLabels[diagnostic.code];
  return key
    ? t(key)
    : problemMessage(
        diagnostic.code,
        "errors.PROMPT_TEMPLATE_INVALID",
        "templateAvailability",
      );
}

function insertVariable(item: TemplateVariablePickerItem): void {
  if (!props.canEdit || props.busy || item.disabled) return;
  editor.value?.insertAtCursor(
    item.variable.name === "task"
      ? taskMarker
      : templateVariableInsertion(item.variable),
  );
}

async function refreshMaterializedPreview(): Promise<void> {
  const selection = target.value;
  const text = props.modelValue;
  if (!selection || !text.trim() || !withinLimit.value) return;
  materializedController?.abort();
  const controller = new AbortController();
  materializedController = controller;
  materializedBusy.value = true;
  materializedProblem.value = undefined;
  try {
    const preview = await previewContextPrompt(
      selection,
      text,
      controller.signal,
      false,
      true,
    );
    if (!controller.signal.aborted && materializedController === controller)
      materializedPreview.value = preview;
  } catch (error) {
    if (!controller.signal.aborted && materializedController === controller) {
      materializedPreview.value = undefined;
      materializedProblem.value = asProblem(error);
    }
  } finally {
    if (materializedController === controller) {
      materializedController = undefined;
      materializedBusy.value = false;
    }
  }
}

const completeVariables: CodeEditorCompletionProvider = async (
  query,
  signal,
): Promise<CodeEditorCompletionItem[]> => {
  const loader = loadVariables.value;
  const page = await loader({ cursor: undefined, query, signal });
  if (signal.aborted || loader !== loadVariables.value) return [];
  return page.items
    .filter((item) => !item.disabled)
    .map((item) => ({
      label: item.variable.name,
      apply:
        item.variable.name === "task"
          ? taskMarker
          : templateVariableInsertion(item.variable),
      detail: [
        item.scope,
        item.variable.valueType,
        variableDescription(item.variable),
        item.variable.example,
      ]
        .filter(Boolean)
        .join(" · "),
      type: "variable",
    }));
};

function stopPreview(): void {
  if (previewTimer !== undefined) clearTimeout(previewTimer);
  previewTimer = undefined;
  materializedController?.abort();
  materializedController = undefined;
  materializedBusy.value = false;
}
watch(
  [() => props.modelValue, contextKey],
  ([text]) => {
    stopPreview();
    materializedProblem.value = undefined;
    materializedPreview.value = undefined;
    if (!target.value || !text.trim() || !withinLimit.value) return;
    materializedBusy.value = true;
    previewTimer = setTimeout(() => {
      previewTimer = undefined;
      void refreshMaterializedPreview();
    }, 350);
  },
  { immediate: true, flush: "sync" },
);
onBeforeUnmount(stopPreview);
</script>

<template>
  <article class="instructions-panel panel">
    <div class="instructions-panel__head">
      <div>
        <h2>{{ $t("agents.instructions") }}</h2>
        <p>{{ copy.instructions.markdown }}</p>
      </div>
      <div class="instructions-panel__head-actions">
        <RouterLink
          v-if="canEdit && projectRef"
          class="button"
          :to="{
            name: 'configuration-catalog',
            params: { kind: 'PROMPT_TEMPLATE' },
            query: { projectRef },
          }"
        >
          {{ $t("agents.instructionTemplates") }}
        </RouterLink>
        <StatusBadge :state="dirty ? 'DRAFT' : state" />
      </div>
    </div>
    <EmployeeTemplateButton
      v-if="canEdit"
      :key="contextKey"
      :current="modelValue"
      :disabled="busy"
      @apply="emit('update:modelValue', $event)"
    />
    <TaskMessageHelp
      :source="modelValue"
      :preview="materializedPreview"
      :target="target"
      agent-draft
      :published-source="state === 'PUBLISHED' && !dirty"
      :disabled="!canEdit || busy"
      @insert="emit('update:modelValue', $event)"
    />
    <div class="instructions-panel__workspace">
      <div class="instructions-panel__editor">
        <CodeEditorSurface
          ref="editor"
          :model-value="modelValue"
          language="markdown"
          :label="$t('agents.instructions')"
          :description="copy.instructions.markdown"
          :readonly="!canEdit || busy"
          :validation-messages="validationLabels"
          :min-lines="18"
          :completion-provider="completeVariables"
          @update:model-value="emit('update:modelValue', $event)"
        />
      </div>
      <section
        class="instructions-panel__preview"
        :aria-label="$t('agents.liveInstructionPreview')"
        :aria-busy="materializedBusy"
      >
        <div class="instructions-panel__preview-bar">
          <h3>{{ $t("agents.liveInstructionPreview") }}</h3>
          <span
            v-if="materializedBusy"
            role="status"
            class="instructions-panel__preview-loading"
          >
            <LoaderCircle class="spin" :size="14" aria-hidden="true" />
            {{ $t("agents.liveInstructionUpdating") }}
          </span>
        </div>
        <details
          v-if="materializedPreview?.exampleVariables?.length"
          class="instructions-panel__examples"
        >
          <summary>
            {{ $t("agents.liveInstructionExamples") }} ({{
              materializedPreview.exampleVariables.length
            }})
          </summary>
          <ul>
            <li
              v-for="name in materializedPreview.exampleVariables"
              :key="name"
            >
              <code>{{ name }}</code>
            </li>
          </ul>
        </details>
        <details
          v-if="materializedPreview?.editorPreview"
          class="instructions-panel__examples"
        >
          <summary>
            {{
              locale.startsWith("ru")
                ? "Точный текст примера без форматирования"
                : "Exact example text without formatting"
            }}
          </summary>
          <pre>{{ materializedPreview.editorPreview }}</pre>
        </details>
        <SafeMarkdown
          v-if="materializedPreview?.editorPreview"
          literal
          preview
          :content="materializedPreview.editorPreview"
        />
        <p
          v-else-if="!materializedBusy && !materializedProblem"
          class="instructions-panel__empty"
        >
          {{ previewPlaceholder }}
        </p>
        <ProblemNotice
          v-if="materializedProblem && !diagnostics.length"
          :problem="materializedProblem"
          compact
          @retry="refreshMaterializedPreview"
        />
        <ul
          v-if="diagnostics.length"
          class="instructions-panel__materialized-diagnostics"
          role="alert"
        >
          <li
            v-for="diagnostic in diagnostics"
            :key="`${diagnostic.code}-${diagnostic.variableName ?? ''}-${diagnostic.line}-${diagnostic.column}`"
          >
            {{ diagnostic.variableName ? `${diagnostic.variableName} · ` : "" }}
            {{ diagnosticLabel(diagnostic) }} · {{ diagnostic.line }}:{{
              diagnostic.column
            }}
          </li>
        </ul>
      </section>
    </div>

    <div class="instructions-panel__footer">
      <slot name="binding" />
      <div v-if="canEdit" class="instructions-panel__actions">
        <button
          class="button"
          type="button"
          :disabled="busy || !dirty || !modelValue.trim() || !withinLimit"
          @click="emit('save')"
        >
          <Save :size="16" aria-hidden="true" />{{
            copy.instructions.saveDraft
          }}
        </button>
        <button
          v-if="canValidate"
          class="button"
          type="button"
          :disabled="busy || dirty"
          @click="emit('validate')"
        >
          <ShieldCheck :size="16" aria-hidden="true" />{{
            $t("agents.validate")
          }}
        </button>
        <button
          v-if="canPublish"
          class="button button--primary"
          type="button"
          :disabled="busy || dirty || state !== 'VALID' || !taskValid"
          @click="emit('publish')"
        >
          {{ $t("agents.publish") }}
        </button>
      </div>
    </div>

    <aside class="instructions-panel__variables">
      <div class="instructions-panel__variables-head">
        <h3>{{ copy.instructions.variables }}</h3>
        <StatusBadge state="AVAILABLE" />
      </div>
      <p>{{ copy.instructions.variablesHelp }}</p>
      <TemplateVariableCatalog
        :load-items="loadVariables"
        :context-key="contextKey"
        :agent-ref="agentRef"
        :runtime-revision-ref="runtimeRevisionRef"
        :project-ref="projectRef"
        :disabled="!canEdit || busy"
        @select="insertVariable"
      />
      <div class="instructions-panel__used">
        <strong>{{ copy.instructions.usedVariables }}</strong>
        <div v-if="usedVariables.length" class="instructions-panel__tokens">
          <code v-for="variable in usedVariables" :key="variable">{{
            variable
          }}</code>
        </div>
        <span v-else>{{ copy.instructions.noVariables }}</span>
      </div>
    </aside>

    <section
      v-if="validationMessages.length"
      class="instructions-panel__validation"
    >
      <h3>{{ copy.instructions.validation }}</h3>
      <ul>
        <li v-for="(message, index) in validationLabels" :key="index">
          {{ message }}
        </li>
      </ul>
    </section>
    <slot name="history" />
  </article>
</template>

<style scoped>
.instructions-panel {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  min-width: 0;
  gap: 14px;
}
.instructions-panel__head,
.instructions-panel__variables-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}
.instructions-panel h2,
.instructions-panel h3,
.instructions-panel p {
  margin: 0;
}
.instructions-panel__head-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.instructions-panel__head p,
.instructions-panel__variables > p {
  margin-top: 4px;
  color: var(--muted);
  font-size: 0.82rem;
}
.instructions-panel__workspace {
  --instructions-workspace-height: clamp(480px, 65vh, 680px);
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px;
  align-items: stretch;
}
.instructions-panel__editor {
  display: grid;
  grid-template-rows: minmax(0, 1fr);
  min-width: 0;
  min-height: 0;
  height: var(--instructions-workspace-height);
}
.instructions-panel__editor :deep(.code-editor) {
  display: grid;
  grid-template-rows: auto minmax(0, 1fr) auto;
  min-height: 0;
}
.instructions-panel__editor :deep(.code-editor-voice),
.instructions-panel__editor :deep(.code-editor__viewport),
.instructions-panel__editor :deep(.cm-editor) {
  height: 100%;
  min-height: 0;
}
.instructions-panel__editor :deep(.cm-scroller) {
  overflow: auto;
}
.instructions-panel__preview {
  min-width: 0;
  min-height: 0;
  height: var(--instructions-workspace-height);
  overflow: auto;
  overscroll-behavior: contain;
  border: 1px solid var(--border-strong);
  border-radius: 8px;
  background: var(--surface);
}
.instructions-panel__preview-bar {
  display: flex;
  flex-wrap: wrap;
  min-height: 36px;
  align-items: center;
  gap: 6px;
  padding: 7px 11px;
  border-bottom: 1px solid var(--border);
  color: var(--muted);
  font-size: 0.78rem;
}
.instructions-panel__preview-loading {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  margin-left: auto;
}
.instructions-panel__preview :deep(.safe-markdown) {
  padding: 16px;
}
.instructions-panel__examples,
.instructions-panel__empty {
  padding: 12px 16px;
  color: var(--muted);
  font-size: 0.82rem;
}
.instructions-panel__examples pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.instructions-panel__examples summary {
  cursor: pointer;
}
.instructions-panel__examples ul {
  margin: 0.5rem 0 0;
  padding-inline-start: 1.25rem;
}
.instructions-panel__examples code {
  overflow-wrap: anywhere;
}
.instructions-panel__footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
}
.instructions-panel__materialized-diagnostics {
  display: grid;
  gap: 6px;
  padding: 12px 32px 16px;
  margin: 0;
  color: var(--warning);
  font-size: 0.78rem;
}
.instructions-panel__variables {
  display: grid;
  grid-template-rows: auto auto minmax(0, 1fr) auto;
  min-height: 0;
  min-width: 0;
  gap: 12px;
  padding: 14px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--panel);
}
.instructions-panel__variables :deep(.variable-catalog) {
  grid-template-rows: auto auto minmax(0, 1fr);
}
.instructions-panel__variables :deep(.variable-catalog__list) {
  min-height: 0;
  max-height: 320px;
}
.instructions-panel__variables h3 {
  font-size: 0.92rem;
}
.instructions-panel__used {
  display: grid;
  gap: 8px;
  padding-top: 10px;
  border-top: 1px solid var(--border);
  max-height: 90px;
  overflow: auto;
}
.instructions-panel__used > span {
  color: var(--subtle);
  font-size: 0.78rem;
}
.instructions-panel__tokens {
  display: flex;
  gap: 6px;
  flex-wrap: wrap;
}
.instructions-panel__tokens code {
  padding: 3px 5px;
  border: 1px solid color-mix(in srgb, var(--accent) 25%, var(--border));
  border-radius: 4px;
  color: var(--accent-strong);
  background: var(--accent-soft);
  font-family: var(--font-mono);
  font-size: 0.74rem;
  overflow-wrap: anywhere;
}
.instructions-panel__variable-option {
  display: grid;
  width: 100%;
  min-width: 0;
  gap: 6px;
}
.instructions-panel__variable-option > span:first-child {
  display: grid;
  gap: 3px;
}
.instructions-panel__variable-meta {
  display: flex;
  min-width: 0;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
}
.instructions-panel__variable-fields {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  margin-top: 3px;
}
.instructions-panel__variable-fields code {
  padding: 2px 4px;
  border-radius: 4px;
  background: var(--canvas);
  font-size: 0.7rem;
}
.instructions-panel__variable-option strong,
.instructions-panel__variable-option small {
  overflow-wrap: anywhere;
}
.instructions-panel__variable-option small {
  color: var(--muted);
  font-size: 0.72rem;
}
.instructions-panel__variable-option small code {
  color: inherit;
  font-size: inherit;
}
.instructions-panel__variable-meta code {
  color: var(--accent-strong);
  font-family: var(--font-mono);
  font-size: 0.7rem;
}
.instructions-panel__variable-meta span {
  color: var(--subtle);
  font-size: 0.7rem;
}
.instructions-panel__actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  flex-wrap: wrap;
  margin-left: auto;
}
.instructions-panel__validation {
  padding: 12px;
  border: 1px solid color-mix(in srgb, var(--danger) 35%, var(--border));
  border-radius: 8px;
  color: var(--danger);
  background: var(--danger-soft);
}
.instructions-panel__validation h3 {
  font-size: 0.88rem;
}
.instructions-panel__validation ul {
  margin: 7px 0 0;
  padding-left: 20px;
}
@media (max-width: 960px) {
  .instructions-panel__workspace {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
