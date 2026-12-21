<script setup lang="ts">
import {
  organizationRuntimeResourceScope,
  type RuntimeResourceScope,
} from "@/features/runtime/resource-scope";
import { createRuntimeResourceCatalogs } from "@/features/runtime/resource-catalog-api";
import VoiceTextarea from "@/shared/ui/VoiceTextarea.vue";
import OwnerInstructionBudget from "./OwnerInstructionBudget.vue";
import {
  ownerInstructionBytes,
  ownerInstructionLimit,
} from "../owner-instructions";
import {
  AlertTriangle,
  ArrowLeft,
  Check,
  ChevronDown,
  Maximize2,
  Play,
  Pencil,
  Save,
  Trash2,
} from "@lucide/vue";
import { computed, onScopeDispose, ref, shallowRef, useId, watch } from "vue";
import { useI18n } from "vue-i18n";

import AssistantCodeEditorModal from "@/features/assistant/components/AssistantCodeEditorModal.vue";
import AssistantProjectFileRevisionSummary from "./AssistantProjectFileRevisionSummary.vue";
import { isProjectFileOperation } from "../project-file-plan";
import AssistantCapabilityPlanForm from "@/features/assistant/components/AssistantCapabilityPlanForm.vue";
import AssistantIntegrationGrantPlanForm from "@/features/assistant/components/AssistantIntegrationGrantPlanForm.vue";
import { createIntegrationGrantReadBundle } from "../integration-grant-read-bundle";
import { createProjectIntegrationGrantReadBundle } from "../project-integration-grant-read-bundle";
import {
  commonProjectGrantBatchContext,
  type ProjectGrantBatchContext,
} from "../project-grant-batch-context";
import AssistantSystemIntegrationGrantPlanForm from "./AssistantSystemIntegrationGrantPlanForm.vue";
import AssistantProjectIntegrationGrantPlanForm from "./AssistantProjectIntegrationGrantPlanForm.vue";
import { projectIntegrationGrantReceiptRef } from "../project-integration-grant-plan";
import { systemIntegrationGrantReceiptRef } from "../system-integration-grant-plan";
import { projectAssistantConnectionPlanOwner } from "../project-connection-plan";
import AssistantLaunchRunForm from "@/features/assistant/components/AssistantLaunchRunForm.vue";
import AssistantSchedulePlanForm from "@/features/assistant/components/AssistantSchedulePlanForm.vue";
import AssistantRuntimeConfigurationPlanForm from "./AssistantRuntimeConfigurationPlanForm.vue";
import AssistantWorkflowPlanForm from "@/features/assistant/components/AssistantWorkflowPlanForm.vue";
import AssistantEnvironmentRevisionForm from "@/features/assistant/components/AssistantEnvironmentRevisionForm.vue";
import AssistantEnvironmentDraftCard from "@/features/assistant/components/AssistantEnvironmentDraftCard.vue";
import AssistantEnvironmentFieldsForm from "@/features/assistant/components/AssistantEnvironmentFieldsForm.vue";
import AssistantEnvironmentToolsForm from "@/features/assistant/components/AssistantEnvironmentToolsForm.vue";
import AssistantEnvironmentPolicyForm from "@/features/assistant/components/AssistantEnvironmentPolicyForm.vue";
import AssistantAgentEnvironmentBindingForm from "@/features/assistant/components/AssistantAgentEnvironmentBindingForm.vue";
import { prepareConnectionConfiguration } from "@/features/integrations/connection-setup";
import { loadExactIntegrationDefinition } from "@/features/integrations/definition-lookup";
import IntegrationPublicConfigurationFields from "@/features/integrations/ui/IntegrationPublicConfigurationFields.vue";
import { loadRoleEnvironmentCatalog } from "@/features/role-images/api";
import RoleImageSourceLayers from "@/features/role-images/RoleImageSourceLayers.vue";
import RoleImageDockerfileEditor from "@/features/role-images/RoleImageDockerfileEditor.vue";
import { validateDockerfile } from "@/features/role-images/model";
import ProjectFormFields from "@/features/projects/ProjectFormFields.vue";
import AgentFormFields from "@/features/platform/AgentFormFields.vue";
import TaskMessageHelp from "@/features/managed-configurations/TaskMessageHelp.vue";
import { instructionSize } from "@/features/managed-configurations/task-message";
import AgentProfileFields from "@/features/agents/detail/AgentProfileFields.vue";
import TemplateSourceField from "@/features/agents/detail/TemplateSourceField.vue";
import CodeEditorSurface from "@/features/agents/detail/CodeEditorSurface.vue";
import type { AgentProfileDraft } from "@/features/agents/detail/model";
import {
  parseAssistantSecretSuggestions,
  type AssistantSecretSuggestion,
} from "@/features/assistant/secret-suggestions";
import { usePlatformStore } from "@/features/platform/store";
import { useRuntimeStore } from "@/features/runtime/store";
import {
  editableOperations,
  editableAssistantOperationProjectRef,
  hasAssistantProjectHelperLocator,
  friendlyPlanOperationType,
  honestEditedPlanSummaries,
  operationActionLabel,
  operationInputs,
  systemAssistantImageOperationScope,
  operationParameter,
  operationTargetLabel,
  updateOperationParameter,
  type EditablePlanOperation,
} from "@/features/assistant/model";
import type {
  AssistantPlan,
  AssistantPlanOperationInput,
  AssistantPlanReceipt,
  IntegrationDefinition,
  RoleEnvironment,
} from "@/shared/api/generated/openapi/types.gen";
import { listAgents } from "@/shared/api/generated/openapi/sdk.gen";
import { unwrap } from "@/shared/api/problem";
import { ownerRequestSignal } from "@/shared/api/owner-lifetime";
import type { AppProblem } from "@/shared/api/problem";
import AsyncEntityPicker from "@/shared/ui/AsyncEntityPicker.vue";
import type { AsyncEntityOption } from "@/shared/ui/async-entity-picker";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import SafeStructuredData from "@/shared/ui/SafeStructuredData.vue";
import StatusBadge from "@/shared/ui/StatusBadge.vue";
import DismissiblePopover from "@/shared/ui/DismissiblePopover.vue";
import { requestConfirmation } from "@/shared/ui/confirmation";
import { platformCapabilityMessages } from "@/shared/ui/server-message-catalog";

const props = defineProps<{
  plan: AssistantPlan;
  receipt?: AssistantPlanReceipt;
  busy?: boolean;
  readonly?: boolean;
  problem?: AppProblem;
  canRequestChanges?: boolean;
  variant?: number;
  inline?: boolean;
}>();
const emit = defineEmits<{
  close: [];
  save: [summary: string, operations: AssistantPlanOperationInput[]];
  validate: [];
  apply: [];
  reject: [];
  requestChanges: [note?: string];
  prepareSecret: [suggestion: AssistantSecretSuggestion];
}>();
const { t } = useI18n();
const runtime = useRuntimeStore();
const platform = usePlatformStore();
const footerActionsOpen = ref(false);
const draftContinuationPlan = computed(() => {
  const receipt = props.receipt ?? props.plan.receipt;
  if (
    props.plan.state !== "APPLIED" ||
    !receipt ||
    receipt.outcome !== "APPLIED" ||
    receipt.planRef !== props.plan.ref ||
    receipt.planRevision !== props.plan.revision
  )
    return;
  return { ...props.plan, receipt };
});
function projectConnectionReady(operation: EditablePlanOperation): boolean {
  try {
    const input = operationInputs([operation])[0];
    return Boolean(
      platform.bootstrap &&
      input &&
      projectAssistantConnectionPlanOwner(
        input,
        platform.bootstrap.organizationRef,
      ),
    );
  } catch {
    return false;
  }
}
function allowRawOperationEdit(operation: EditablePlanOperation): boolean {
  return (
    !isProjectFileOperation(operation.value.type) &&
    operation.value.type !== "CREATE_PROJECT_ASSISTANT_MEMORY_NOTE" &&
    operation.value.type !==
      "PREPARE_PROJECT_ASSISTANT_INTEGRATION_CONNECTION" &&
    !friendlyPlanOperationType(operation)
  );
}
const systemResourceScope = computed(() =>
  organizationRuntimeResourceScope(platform.bootstrap),
);
const resourceCatalogs = computed(() =>
  platform.bootstrap
    ? createRuntimeResourceCatalogs(platform.bootstrap.organizationRef)
    : undefined,
);
const readyRuntimes = computed(() =>
  Object.values(platform.runtimes).filter((item) => item.ready),
);
const summary = ref("");
const operations = ref<EditablePlanOperation[]>([]);
const showPlanDetails = ref(false);
const hasFriendlyOperations = computed(() =>
  operations.value.some(friendlyPlanOperationType),
);
const allOperationsFriendly = computed(
  () =>
    operations.value.length > 0 &&
    operations.value.every(friendlyPlanOperationType),
);
const selectedImages = ref<Record<string, AsyncEntityOption>>({});
const roleImageAgentNames = ref<Record<string, string>>({});
const roleImageEnvironments = ref<RoleEnvironment[]>([]);
const roleImageCatalogProblem = ref(false);
const assistantRuntimeValidity = ref<Record<string, boolean>>({});
const assistantRuntimeTouched = ref(false);
function systemImageOperation(operation: EditablePlanOperation): boolean {
  return (
    operation.value.type === "CREATE_SYSTEM_ASSISTANT_ROLE_IMAGE_RECIPE" ||
    operation.value.type === "UPDATE_SYSTEM_ASSISTANT_ROLE_IMAGE_RECIPE"
  );
}
function imageOperation(operation: EditablePlanOperation): boolean {
  return (
    systemImageOperation(operation) ||
    operation.value.type === "CREATE_ROLE_IMAGE_RECIPE" ||
    operation.value.type === "UPDATE_ROLE_IMAGE_RECIPE"
  );
}
function roleImageEnvironmentName(
  operation: EditablePlanOperation,
): string | undefined {
  const environment = roleImageEnvironments.value.find(
    (item) => item.key === fieldValue(operation, "environmentKey"),
  );
  return environment ? t(environment.nameMessageKey) : undefined;
}
const projectTextMediaTypes = [
  "text/plain",
  "text/markdown",
  "text/csv",
  "application/json",
] as const;
const projectBinaryMediaTypes = [
  "image/png",
  "image/jpeg",
  "image/webp",
  "application/pdf",
] as const;
const maximumProjectFileBytes = 1 << 20;
function roleImageReady(operation: EditablePlanOperation): boolean {
  if (roleImageCatalogProblem.value) return false;
  if (systemImageOperation(operation)) {
    try {
      const input = operationInputs([operation])[0];
      if (
        !input ||
        !systemAssistantImageOperationScope(
          input,
          platform.bootstrap?.organizationRef,
        )
      )
        return false;
    } catch {
      return false;
    }
  }
  if (
    operation.value.type === "CREATE_ROLE_IMAGE_RECIPE" &&
    !roleImageAgentNames.value[fieldValue(operation, "agentRef")]
  )
    return false;
  const environment = roleImageEnvironments.value.find(
    (item) => item.key === fieldValue(operation, "environmentKey"),
  );
  const name = fieldValue(operation, "name").trim();
  const dockerfile = fieldValue(operation, "dockerfile");
  return Boolean(
    environment?.available &&
    name.length > 0 &&
    name.length <= 160 &&
    new TextEncoder().encode(dockerfile).length <= 65536 &&
    validateDockerfile(dockerfile).length === 0,
  );
}
function projectFileReady(operation: EditablePlanOperation): boolean {
  const fileName = (
    operation.value.type === "CREATE_PROJECT_FILE_REVISION"
      ? operation.value.target.name
      : fieldValue(operation, "fileName")
  ).trim();
  const mediaType = fieldValue(operation, "mediaType");
  const content = fieldValue(operation, "content");
  const encoding = projectFileEncoding(operation);
  if (!projectFileReplacing(operation)) {
    return Boolean(
      fieldValue(operation, "contentRef") &&
      /^sha256:[a-f0-9]{64}$/u.test(fieldValue(operation, "digest")) &&
      operationParameter(operation, "sizeBytes") ===
        operation.value.parameters.sizeBytes &&
      mediaType === operation.value.parameters.mediaType &&
      (operation.value.type === "CREATE_PROJECT_FILE_REVISION" ||
        fileName === operation.value.parameters.fileName),
    );
  }
  if (
    !fileName ||
    fileName === "." ||
    fileName === ".." ||
    /[\\/\0\r\n]/u.test(fileName) ||
    ![...projectTextMediaTypes, ...projectBinaryMediaTypes].includes(
      mediaType as (typeof projectTextMediaTypes)[number],
    )
  )
    return false;
  if (encoding === "BASE64") {
    return (
      projectBinaryMediaTypes.includes(
        mediaType as (typeof projectBinaryMediaTypes)[number],
      ) &&
      projectFileBytes(operation) > 0 &&
      projectFileBytes(operation) <= maximumProjectFileBytes
    );
  }
  if (
    encoding !== "UTF8" ||
    !projectTextMediaTypes.includes(
      mediaType as (typeof projectTextMediaTypes)[number],
    ) ||
    new TextEncoder().encode(content).length > maximumProjectFileBytes ||
    content.includes("\0")
  )
    return false;
  if (mediaType === "application/json") {
    try {
      JSON.parse(content);
    } catch {
      return false;
    }
  }
  return true;
}
function projectFileBytes(operation: EditablePlanOperation): number {
  if (projectFileEncoding(operation) === "BASE64") {
    const content = fieldValue(operation, "content");
    if (
      !content ||
      content.length % 4 !== 0 ||
      !/^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$/u.test(
        content,
      )
    )
      return 0;
    try {
      return atob(content).length;
    } catch {
      return 0;
    }
  }
  return new TextEncoder().encode(fieldValue(operation, "content")).length;
}

function projectFileEncoding(operation: EditablePlanOperation): string {
  const explicit = fieldValue(operation, "contentEncoding");
  if (explicit) return explicit;
  return projectBinaryMediaTypes.includes(
    fieldValue(
      operation,
      "mediaType",
    ) as (typeof projectBinaryMediaTypes)[number],
  )
    ? "BASE64"
    : "UTF8";
}
function projectFileReplacing(operation: EditablePlanOperation): boolean {
  const parameters: unknown = JSON.parse(operation.parametersText);
  return (
    typeof parameters === "object" &&
    parameters !== null &&
    Object.hasOwn(parameters, "content")
  );
}
function replaceProjectFileContent(operation: EditablePlanOperation): void {
  updateOperationParameter(operation, "content", "");
}
const connectionDefinitions = ref<Record<string, IntegrationDefinition>>({});
const connectionCatalogProblem = ref(false);
const connectionInputs = ref<Record<string, Record<string, string>>>({});
const connectionInputsTouched = ref(false);
const runFormValidity = ref<Record<string, boolean>>({});
const runFormPublicationReady = ref<Record<string, boolean>>({});
const runFormTouched = ref(false);
const workflowFormValidity = ref<Record<string, boolean>>({});
const workflowFormTouched = ref(false);
const environmentFormValidity = ref<Record<string, boolean>>({});
const environmentFormTouched = ref(false);
const environmentFieldsValidity = ref<Record<string, boolean>>({});
const environmentFieldsTouched = ref(false);
const environmentToolsValidity = ref<Record<string, boolean>>({});
const environmentToolsTouched = ref(false);
const environmentPolicyValidity = ref<Record<string, boolean>>({});
const environmentPolicyTouched = ref(false);
const projectFormValidity = ref<Record<string, boolean>>({});
const agentFormValidity = ref<Record<string, boolean>>({});
const agentProfileValidity = ref<Record<string, boolean>>({});
const bindingFormValidity = ref<Record<string, boolean>>({});
const bindingFormTouched = ref(false);
const scheduleFormValidity = ref<Record<string, boolean>>({});
const scheduleFormTouched = ref(false);
const capabilityFormValidity = ref<Record<string, boolean>>({});
const capabilityFormTouched = ref(false);
const integrationGrantValidity = ref<Record<string, boolean>>({});
const integrationGrantTouched = ref(false);
const grantExpanded = ref<Record<string, boolean>>({});
const grantContextId = `assistant-grant-context-${useId()}`;
const projectGrantContexts = ref<
  Record<string, ProjectGrantBatchContext | undefined>
>({});
const commonProjectGrantContext = computed(() => {
  try {
    return commonProjectGrantBatchContext(
      operationInputs(operations.value),
      projectGrantContexts.value,
      platform.bootstrap?.organizationRef,
    );
  } catch {
    return undefined;
  }
});
function compactGrantOperation(operation: EditablePlanOperation): boolean {
  return (
    (operation.value.type === "CHANGE_INTEGRATION_GRANT" &&
      compactGrantBatch.value) ||
    (operation.value.type === "CHANGE_PROJECT_ASSISTANT_INTEGRATION_GRANT" &&
      compactProjectGrantBatch.value)
  );
}
function grantOperationDetailsVisible(
  operation: EditablePlanOperation,
): boolean {
  return (
    !compactGrantOperation(operation) ||
    showPlanDetails.value ||
    grantExpanded.value[operation.value.ref] === true
  );
}
function capabilityPresentation(operation: EditablePlanOperation) {
  if (operation.value.type !== "CHANGE_CAPABILITY") return;
  const name = operation.value.target.name.trim();
  if (!name) return;
  try {
    const key = operationParameter(operation, "capabilityKey");
    const enabled = operationParameter(operation, "enabled");
    const messages =
      typeof key === "string" ? platformCapabilityMessages(key) : undefined;
    if (!messages || typeof enabled !== "boolean") return;
    return {
      heading: [name, t(messages.name)].join(" · "),
      effect: t(
        enabled
          ? "assistant.planEditor.grantEnableShort"
          : "assistant.planEditor.grantDisableShort",
      ),
      description: t(messages.description),
    };
  } catch {
    return;
  }
}
const grantReadBundle = shallowRef(createIntegrationGrantReadBundle());
onScopeDispose(() => grantReadBundle.value.close());
const projectGrantReadBundle = shallowRef(
  createProjectIntegrationGrantReadBundle(),
);
onScopeDispose(() => projectGrantReadBundle.value.close());
const compactProjectGrantBatch = computed(
  () =>
    operations.value.filter(
      (operation) =>
        operation.value.type === "CHANGE_PROJECT_ASSISTANT_INTEGRATION_GRANT",
    ).length > 1,
);
const compactGrantBatch = computed(
  () =>
    operations.value.filter(
      (operation) => operation.value.type === "CHANGE_INTEGRATION_GRANT",
    ).length > 1,
);
const grantSnapshotConflict = computed(
  () =>
    props.plan.state === "INVALID" &&
    props.plan.operations.some(
      (operation) =>
        [
          "CHANGE_INTEGRATION_GRANT",
          "CHANGE_PROJECT_ASSISTANT_INTEGRATION_GRANT",
        ].includes(operation.type) &&
        operation.validationProblems.some(
          (problem) =>
            problem === "snapshot-conflict" || problem === "version-conflict",
        ),
    ),
);
const inputProblem = ref("");
const draftGeneration = ref(0);
const validationProblemKeys: Record<string, string> = {
  invalid: "invalid",
  "not-permitted": "notPermitted",
  "runtime-unavailable": "runtimeUnavailable",
  "snapshot-conflict": "snapshotConflict",
  "target-unavailable": "targetUnavailable",
  "version-conflict": "versionConflict",
};
type EditorTarget =
  | { kind: "SUMMARY" }
  | {
      kind: "OPERATION_SUMMARY" | "PARAMETERS" | "BEFORE" | "AFTER";
      operationIndex: number;
    };
const editorTarget = ref<EditorTarget>();

const adjusting = ref(false);
const changeNote = ref("");
function resetDraft(): void {
  adjusting.value = false;
  changeNote.value = "";
  footerActionsOpen.value = false;
  grantExpanded.value = {};
  projectGrantContexts.value = {};
  grantReadBundle.value.close();
  grantReadBundle.value = createIntegrationGrantReadBundle();
  projectGrantReadBundle.value.close();
  projectGrantReadBundle.value = createProjectIntegrationGrantReadBundle();
  // Дочерние формы сообщают о валидности при монтировании. После обновления
  // плана их нужно создать заново, даже если ссылки на операции не изменились.
  draftGeneration.value += 1;
  showPlanDetails.value = false;
  summary.value = props.plan.auditSummary;
  operations.value = editableOperations(props.plan.operations);
  connectionInputs.value = Object.fromEntries(
    operations.value
      .filter(
        (operation) =>
          operation.value.type === "CREATE_INTEGRATION_CONNECTION" ||
          operation.value.type ===
            "PREPARE_PROJECT_ASSISTANT_INTEGRATION_CONNECTION" ||
          operation.value.type === "UPDATE_INTEGRATION_CONNECTION",
      )
      .map((operation) => {
        const configuration = operationParameter(
          operation,
          "publicConfiguration",
        );
        const values =
          typeof configuration === "object" &&
          configuration !== null &&
          !Array.isArray(configuration)
            ? (configuration as Record<string, unknown>)
            : {};
        return [
          operation.value.ref,
          Object.fromEntries(
            Object.entries(values).map(([key, value]) => [
              key,
              Array.isArray(value)
                ? value.map(String).join(", ")
                : typeof value === "string" ||
                    typeof value === "number" ||
                    typeof value === "boolean"
                  ? String(value)
                  : "",
            ]),
          ),
        ];
      }),
  );
  connectionInputsTouched.value = false;
  runFormValidity.value = {};
  runFormPublicationReady.value = {};
  runFormTouched.value = false;
  workflowFormValidity.value = {};
  workflowFormTouched.value = false;
  environmentFormValidity.value = {};
  environmentFormTouched.value = false;
  environmentFieldsValidity.value = {};
  environmentFieldsTouched.value = false;
  environmentToolsValidity.value = {};
  environmentToolsTouched.value = false;
  environmentPolicyValidity.value = {};
  environmentPolicyTouched.value = false;
  projectFormValidity.value = {};
  agentFormValidity.value = {};
  agentProfileValidity.value = {};
  bindingFormValidity.value = {};
  bindingFormTouched.value = false;
  scheduleFormValidity.value = {};
  scheduleFormTouched.value = false;
  capabilityFormValidity.value = {};
  capabilityFormTouched.value = false;
  integrationGrantValidity.value = {};
  integrationGrantTouched.value = false;
  assistantRuntimeTouched.value = false;
  assistantRuntimeValidity.value = {};
  inputProblem.value = "";
}

// Повторный снимок той же редакции не должен сбрасывать ввод в чате.
watch(
  () => (props.inline ? JSON.stringify(props.plan) : props.plan),
  resetDraft,
  { immediate: true },
);
function clearFileReplacementBuffers(): void {
  for (const operation of operations.value) {
    if (!isProjectFileOperation(operation.value.type)) continue;
    const parameters = { ...operation.value.parameters };
    delete parameters.content;
    operation.parametersText = JSON.stringify(parameters, null, 2);
  }
}
watch(
  () => props.plan,
  (_plan, _previous, onCleanup) => {
    const signal = ownerRequestSignal();
    signal.addEventListener("abort", clearFileReplacementBuffers, {
      once: true,
    });
    onCleanup(() =>
      signal.removeEventListener("abort", clearFileReplacementBuffers),
    );
  },
  { immediate: true },
);
watch(
  () => props.readonly,
  (readonly) => {
    if (readonly) clearFileReplacementBuffers();
  },
  { flush: "sync" },
);
onScopeDispose(clearFileReplacementBuffers);

watch(
  () =>
    props.plan.operations.some(
      (operation) => operation.type === "CREATE_AGENT",
    ),
  (hasAgent) => {
    if (hasAgent) void platform.loadRuntimes();
  },
  { immediate: true },
);

watch(
  () => props.plan,
  (plan, _previous, onCleanup) => {
    connectionDefinitions.value = {};
    connectionCatalogProblem.value = false;
    const keys = [
      ...new Set(
        plan.operations
          .filter(
            (operation) =>
              operation.type === "CREATE_INTEGRATION_CONNECTION" ||
              operation.type ===
                "PREPARE_PROJECT_ASSISTANT_INTEGRATION_CONNECTION" ||
              operation.type === "UPDATE_INTEGRATION_CONNECTION",
          )
          .map((operation) => operation.parameters.definitionKey)
          .filter((value): value is string => typeof value === "string"),
      ),
    ];
    if (!keys.length) return;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    void Promise.all(
      keys.map((key) => loadExactIntegrationDefinition(key, controller.signal)),
    )
      .then((definitions) => {
        if (controller.signal.aborted) return;
        connectionDefinitions.value = Object.fromEntries(
          definitions.map((definition) => [definition.key, definition]),
        );
        for (const operation of operations.value) {
          const definition = definitions.find(
            (item) =>
              item.key === operationParameter(operation, "definitionKey"),
          );
          if (!definition) continue;
          const raw = { ...connectionInputs.value[operation.value.ref] };
          for (const field of definition.configurationFields)
            if (field.valueType === "BOOLEAN" && raw[field.key] === undefined)
              raw[field.key] = "false";
          connectionInputs.value = {
            ...connectionInputs.value,
            [operation.value.ref]: raw,
          };
        }
      })
      .catch(() => {
        if (!controller.signal.aborted) connectionCatalogProblem.value = true;
      });
  },
  { immediate: true },
);

function connectionDefinition(
  operation: EditablePlanOperation,
): IntegrationDefinition | undefined {
  try {
    const key = operationParameter(operation, "definitionKey");
    return typeof key === "string"
      ? connectionDefinitions.value[key]
      : undefined;
  } catch {
    return undefined;
  }
}

function secretSuggestions(
  operation: EditablePlanOperation,
): AssistantSecretSuggestion[] | undefined {
  try {
    return parseAssistantSecretSuggestions(
      operationParameter(operation, "secretSuggestions"),
    );
  } catch {
    return undefined;
  }
}

function connectionProblems(
  operation: EditablePlanOperation,
): Partial<Record<string, string>> {
  try {
    const definition = connectionDefinition(operation);
    if (!definition?.available) return { definitionKey: "UNAVAILABLE" };
    if (
      operation.value.type ===
        "PREPARE_PROJECT_ASSISTANT_INTEGRATION_CONNECTION" &&
      (definition.definitionVersion !==
        operationParameter(operation, "definitionVersion") ||
        definition.digest !== operationParameter(operation, "definitionDigest"))
    )
      return { definitionKey: "UNAVAILABLE" };
    const raw = connectionInputs.value[operation.value.ref] ?? {};
    const initial = operationParameter(operation, "publicConfiguration");
    if (
      typeof initial !== "object" ||
      initial === null ||
      Array.isArray(initial)
    )
      return { publicConfiguration: "INVALID_VALUE" };
    const known = new Set(
      definition.configurationFields.map((field) => field.key),
    );
    if (Object.keys(raw).some((key) => !known.has(key)))
      return { publicConfiguration: "UNKNOWN_FIELD" };
    return prepareConnectionConfiguration(definition.configurationFields, raw)
      .problems;
  } catch {
    return { publicConfiguration: "INVALID_VALUE" };
  }
}

function connectionProblemLabel(code: string | undefined): string {
  if (code === "REQUIRED") return t("assistant.planEditor.connectionRequired");
  if (code === "INVALID_HTTPS_URL")
    return t("assistant.planEditor.connectionHttpsUrl");
  return t("assistant.planEditor.connectionInvalidValue");
}

function connectionErrorMessages(
  operation: EditablePlanOperation,
): Record<string, string> {
  const problems = connectionProblems(operation);
  return Object.fromEntries(
    (connectionDefinition(operation)?.configurationFields ?? []).map(
      (field) => [
        field.key,
        problems[field.key] ? connectionProblemLabel(problems[field.key]) : "",
      ],
    ),
  );
}

function setConnectionField(
  operation: EditablePlanOperation,
  key: string,
  value: string,
): void {
  const definition = connectionDefinition(operation);
  if (!definition?.configurationFields.some((field) => field.key === key))
    return;
  const raw = { ...connectionInputs.value[operation.value.ref], [key]: value };
  connectionInputs.value = {
    ...connectionInputs.value,
    [operation.value.ref]: raw,
  };
  connectionInputsTouched.value = true;
  const prepared = prepareConnectionConfiguration(
    definition.configurationFields,
    raw,
  );
  if (!Object.keys(prepared.problems).length)
    updateOperationParameter(operation, "publicConfiguration", prepared.value);
}

watch(
  () => props.plan,
  (plan, _previous, onCleanup) => {
    roleImageAgentNames.value = {};
    roleImageEnvironments.value = [];
    roleImageCatalogProblem.value = false;
    const projectRef = plan.projectRef;
    const createRoleImage = plan.operations.some(
      (operation) => operation.type === "CREATE_ROLE_IMAGE_RECIPE",
    );
    if (
      !plan.operations.some(
        (operation) =>
          operation.type === "CREATE_ROLE_IMAGE_RECIPE" ||
          operation.type === "UPDATE_ROLE_IMAGE_RECIPE" ||
          operation.type === "CREATE_SYSTEM_ASSISTANT_ROLE_IMAGE_RECIPE" ||
          operation.type === "UPDATE_SYSTEM_ASSISTANT_ROLE_IMAGE_RECIPE",
      )
    )
      return;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    void (async () => {
      try {
        const names: Record<string, string> = {};
        if (createRoleImage && projectRef) {
          const visitedTokens = new Set<string>();
          let pageToken: string | undefined;
          do {
            const page = (
              await unwrap(
                listAgents({
                  path: { projectRef },
                  query: { pageSize: 100, ...(pageToken ? { pageToken } : {}) },
                  signal: controller.signal,
                }),
              )
            ).data;
            for (const agent of page.items) names[agent.ref] = agent.name;
            pageToken = page.nextPageToken;
            if (pageToken && visitedTokens.has(pageToken))
              throw new Error("Agent catalog returned a repeated page token");
            if (pageToken) visitedTokens.add(pageToken);
          } while (pageToken);
        }
        const environments = await loadRoleEnvironmentCatalog(
          controller.signal,
        );
        if (controller.signal.aborted) return;
        roleImageAgentNames.value = names;
        roleImageEnvironments.value = environments;
      } catch {
        if (!controller.signal.aborted) roleImageCatalogProblem.value = true;
      }
    })();
  },
  { immediate: true },
);

const selectedCount = computed(
  () => operations.value.filter((operation) => operation.value.selected).length,
);
const exactRevisionValidated = computed(
  () =>
    props.plan.state === "VALID" &&
    props.plan.validatedRevision === props.plan.revision,
);
const draftMatchesSavedPlan = computed(() => {
  try {
    return (
      summary.value === props.plan.auditSummary &&
      !connectionInputsTouched.value &&
      !runFormTouched.value &&
      !workflowFormTouched.value &&
      !environmentFormTouched.value &&
      !environmentFieldsTouched.value &&
      !environmentToolsTouched.value &&
      !environmentPolicyTouched.value &&
      !bindingFormTouched.value &&
      !scheduleFormTouched.value &&
      !capabilityFormTouched.value &&
      !integrationGrantTouched.value &&
      !assistantRuntimeTouched.value &&
      JSON.stringify(operationInputs(operations.value)) ===
        JSON.stringify(
          operationInputs(editableOperations(props.plan.operations)),
        )
    );
  } catch {
    return false;
  }
});
const editable = computed(
  () =>
    !props.readonly &&
    !props.busy &&
    !["APPLIED", "REJECTED"].includes(props.plan.state),
);
const friendlyInputsReady = computed(() =>
  operations.value.every(
    (operation) =>
      !operation.value.selected ||
      ((operation.value.type !== "PREPARE_RUNTIME_ENVIRONMENT_REVISION" ||
        Boolean(environmentResourceScope(operation))) &&
        ((operation.value.type !== "CREATE_INSTRUCTION_DRAFT" &&
          operation.value.type !== "BIND_AGENT_RUNTIME_ENVIRONMENT") ||
          Boolean(operationProjectRef(operation))) &&
        (!(
          operation.value.type === "CREATE_INTEGRATION_CONNECTION" ||
          operation.value.type ===
            "PREPARE_PROJECT_ASSISTANT_INTEGRATION_CONNECTION" ||
          operation.value.type === "UPDATE_INTEGRATION_CONNECTION"
        ) ||
          !Object.keys(connectionProblems(operation)).length) &&
        (operation.value.type !==
          "PREPARE_PROJECT_ASSISTANT_INTEGRATION_CONNECTION" ||
          projectConnectionReady(operation)) &&
        (operation.value.type !== "LAUNCH_RUN" ||
          runFormValidity.value[operation.value.ref] === true) &&
        ((operation.value.type !== "CREATE_WORKFLOW" &&
          operation.value.type !== "UPDATE_WORKFLOW") ||
          workflowFormValidity.value[operation.value.ref] === true) &&
        (operation.value.type !== "PREPARE_RUNTIME_ENVIRONMENT_REVISION" ||
          environmentFormValidity.value[operation.value.ref] === true) &&
        ((operation.value.type !== "CREATE_RUNTIME_ENVIRONMENT_DRAFT" &&
          operation.value.type !== "PREPARE_RUNTIME_ENVIRONMENT_REVISION") ||
          environmentFieldsValidity.value[operation.value.ref] === true) &&
        ((operation.value.type !== "CREATE_RUNTIME_ENVIRONMENT_DRAFT" &&
          operation.value.type !== "PREPARE_RUNTIME_ENVIRONMENT_REVISION") ||
          environmentToolsValidity.value[operation.value.ref] === true) &&
        ((operation.value.type !== "CREATE_RUNTIME_ENVIRONMENT_DRAFT" &&
          operation.value.type !== "PREPARE_RUNTIME_ENVIRONMENT_REVISION") ||
          environmentPolicyValidity.value[operation.value.ref] === true) &&
        (operation.value.type !== "CREATE_RUNTIME_ENVIRONMENT_DRAFT" ||
          secretSuggestions(operation) !== undefined) &&
        ((operation.value.type !== "CREATE_PROJECT" &&
          operation.value.type !== "UPDATE_PROJECT") ||
          projectFormValidity.value[operation.value.ref] === true) &&
        (operation.value.type !== "CREATE_AGENT" ||
          agentFormValidity.value[operation.value.ref] === true) &&
        (operation.value.type !== "CREATE_PROJECT_ASSISTANT" ||
          Boolean(
            props.plan.projectRef &&
            fieldValue(operation, "name").trim() &&
            fieldValue(operation, "purpose").trim() &&
            fieldValue(operation, "instructions").trim(),
          )) &&
        (operation.value.type !== "UPDATE_AGENT" ||
          agentProfileValidity.value[operation.value.ref] === true) &&
        (![
          "PREPARE_ASSISTANT_RUNTIME_CONFIGURATION",
          "PREPARE_AGENT_RUNTIME_CONFIGURATION",
        ].includes(operation.value.type) ||
          assistantRuntimeValidity.value[operation.value.ref] === true) &&
        (operation.value.type !== "CREATE_INSTRUCTION_DRAFT" ||
          (fieldValue(operation, "instructions").trim().length >= 20 &&
            instructionSize(fieldValue(operation, "instructions"), "plan")
              .valid)) &&
        (operation.value.type !== "UPDATE_SYSTEM_ASSISTANT_INSTRUCTIONS" ||
          ownerInstructionBytes(fieldValue(operation, "instructions")) <=
            ownerInstructionLimit) &&
        (operation.value.type !== "BIND_AGENT_RUNTIME_ENVIRONMENT" ||
          bindingFormValidity.value[operation.value.ref] === true) &&
        ((operation.value.type !== "CREATE_SCHEDULE" &&
          operation.value.type !== "UPDATE_SCHEDULE") ||
          scheduleFormValidity.value[operation.value.ref] === true) &&
        (operation.value.type !== "CHANGE_CAPABILITY" ||
          capabilityFormValidity.value[operation.value.ref] === true) &&
        ((operation.value.type !== "CHANGE_INTEGRATION_GRANT" &&
          operation.value.type !==
            "CHANGE_SYSTEM_ASSISTANT_INTEGRATION_GRANT" &&
          operation.value.type !==
            "CHANGE_PROJECT_ASSISTANT_INTEGRATION_GRANT") ||
          integrationGrantValidity.value[operation.value.ref] === true) &&
        (!imageOperation(operation) || roleImageReady(operation)) &&
        (!isProjectFileOperation(operation.value.type) ||
          (Boolean(friendlyPlanOperationType(operation)) &&
            projectFileReady(operation)))),
  ),
);
const canSave = computed(
  () =>
    editable.value &&
    summary.value.trim().length > 0 &&
    selectedCount.value > 0 &&
    friendlyInputsReady.value &&
    !["APPLIED", "REJECTED"].includes(props.plan.state),
);
const runPublicationsReady = computed(() =>
  operations.value.every(
    ({ value }) =>
      !value.selected ||
      value.type !== "LAUNCH_RUN" ||
      runFormPublicationReady.value[value.ref] === true,
  ),
);
const canValidate = computed(
  () =>
    !props.readonly &&
    !props.busy &&
    runPublicationsReady.value &&
    !["APPLIED", "REJECTED"].includes(props.plan.state) &&
    props.plan.state !== "VALID",
);
const launchRecipe = computed(() => {
  const selected = props.plan.operations.filter(
    (operation) => operation.selected,
  );
  return selected.length === 1 && selected[0]?.type === "LAUNCH_RUN";
});
const canApply = computed(
  () =>
    !props.readonly &&
    !props.busy &&
    exactRevisionValidated.value &&
    draftMatchesSavedPlan.value &&
    friendlyInputsReady.value &&
    runPublicationsReady.value &&
    props.plan.nextActions.includes("APPLY_PLAN"),
);
const canReject = computed(() => editable.value);
watch(
  () => props.busy || props.readonly,
  (inactive) => {
    if (inactive) footerActionsOpen.value = false;
  },
);

async function requestChanges(): Promise<void> {
  const allowed = () => editable.value && props.canRequestChanges;
  if (!allowed()) return;
  const source = props.plan;
  if (
    !draftMatchesSavedPlan.value &&
    !(await requestConfirmation(
      t("assistant.planEditor.unsavedRevisionConfirm"),
    ))
  )
    return;
  if (source !== props.plan || !allowed()) return;
  if (props.inline) emit("requestChanges", changeNote.value.trim());
  else emit("requestChanges");
}

function save(): void {
  inputProblem.value = "";
  try {
    for (const operation of operations.value) {
      if (
        !operation.value.selected ||
        (operation.value.type !== "CREATE_INTEGRATION_CONNECTION" &&
          operation.value.type !==
            "PREPARE_PROJECT_ASSISTANT_INTEGRATION_CONNECTION" &&
          operation.value.type !== "UPDATE_INTEGRATION_CONNECTION")
      )
        continue;
      const definition = connectionDefinition(operation);
      if (!definition || Object.keys(connectionProblems(operation)).length)
        return;
      const prepared = prepareConnectionConfiguration(
        definition.configurationFields,
        connectionInputs.value[operation.value.ref] ?? {},
      );
      updateOperationParameter(
        operation,
        "publicConfiguration",
        prepared.value,
      );
    }
    const revised = honestEditedPlanSummaries(
      props.plan,
      summary.value.trim(),
      operationInputs(operations.value),
      {
        plan: t("assistant.planEditor.editedPlanSummary"),
        operation: t("assistant.planEditor.editedOperationSummary"),
      },
    );
    emit("save", revised.auditSummary, revised.operations);
  } catch {
    inputProblem.value = t("assistant.planEditor.jsonError");
  }
}

const editorValue = computed(() => {
  const target = editorTarget.value;
  if (!target) return "";
  if (target.kind === "SUMMARY") return summary.value;
  const operation = operations.value[target.operationIndex];
  if (!operation) return "";
  if (target.kind === "OPERATION_SUMMARY") return operation.value.summary;
  if (target.kind === "PARAMETERS") return operation.parametersText;
  if (target.kind === "BEFORE") return operation.beforeText;
  return operation.afterText;
});
const editorTitle = computed(() => {
  const target = editorTarget.value;
  if (!target) return "";
  if (target.kind === "SUMMARY") return t("assistant.planEditor.summary");
  if (target.kind === "OPERATION_SUMMARY")
    return t("assistant.planEditor.operationSummary");
  if (target.kind === "PARAMETERS") return t("assistant.planEditor.parameters");
  if (target.kind === "BEFORE") return t("assistant.planEditor.before");
  return t("assistant.planEditor.after");
});
const editorLanguage = computed<"json" | "text">(() =>
  editorTarget.value?.kind === "PARAMETERS" ||
  editorTarget.value?.kind === "BEFORE" ||
  editorTarget.value?.kind === "AFTER"
    ? "json"
    : "text",
);

function saveEditor(value: string): void {
  const target = editorTarget.value;
  if (!target) return;
  if (target.kind === "SUMMARY") summary.value = value;
  else {
    const operation = operations.value[target.operationIndex];
    if (!operation) return;
    if (target.kind === "OPERATION_SUMMARY") operation.value.summary = value;
    else if (target.kind === "PARAMETERS") operation.parametersText = value;
    else if (target.kind === "BEFORE") operation.beforeText = value;
    else operation.afterText = value;
  }
  editorTarget.value = undefined;
}

function optionalNumber(event: Event): number | undefined {
  const value = (event.target as HTMLInputElement).value;
  if (!value) return undefined;
  const parsed = Number(value);
  return Number.isSafeInteger(parsed) && parsed >= 0 ? parsed : undefined;
}

const initialCapabilities = [
  "platform.artifact.manage",
  "platform.run.delegate",
  "platform.run.launch",
] as const;

function fieldValue(operation: EditablePlanOperation, key: string): string {
  const value = operationParameter(operation, key);
  return typeof value === "string" ? value : "";
}

function isSystemAssistantEnvironment(
  operation: EditablePlanOperation,
): boolean {
  return fieldValue(operation, "systemAssistantRef").length > 0;
}
function operationProjectRef(
  operation: EditablePlanOperation,
): string | undefined {
  return editableAssistantOperationProjectRef(
    props.plan,
    operation,
    platform.bootstrap?.organizationRef,
  );
}
function isProjectAssistantHelper(operation: EditablePlanOperation): boolean {
  return Boolean(
    hasAssistantProjectHelperLocator(operation.value) &&
    operationProjectRef(operation),
  );
}
function environmentResourceScope(
  operation: EditablePlanOperation,
): RuntimeResourceScope | undefined {
  try {
    const current = operationInputs([operation])[0];
    if (
      !current ||
      (hasAssistantProjectHelperLocator(current) &&
        !operationProjectRef(operation))
    )
      return;
  } catch {
    return;
  }
  if (isSystemAssistantEnvironment(operation)) {
    if (
      fieldValue(operation, "systemAssistantRef") !==
      (platform.assistant?.ref ?? platform.bootstrap?.assistant.ref)
    )
      return;
    return systemResourceScope.value;
  }
  const projectRef = operationProjectRef(operation);
  return projectRef ? { kind: "PROJECT", projectRef } : undefined;
}
function loadEnvironmentImagePage(
  operation: EditablePlanOperation,
  query: string,
  cursor: string | undefined,
  signal: AbortSignal,
  pageSize = 30,
) {
  const scope = environmentResourceScope(operation);
  if (!scope || !resourceCatalogs.value) return Promise.resolve({ items: [] });
  return resourceCatalogs.value.images.loadPage(
    scope,
    query,
    cursor,
    signal,
    pageSize,
  );
}

function agentProfile(operation: EditablePlanOperation): AgentProfileDraft {
  return {
    name: fieldValue(operation, "name"),
    purpose: fieldValue(operation, "purpose"),
    roleDescription: fieldValue(operation, "roleDescription"),
  };
}

function updateAgentProfile(
  operation: EditablePlanOperation,
  profile: AgentProfileDraft,
): void {
  for (const key of ["name", "purpose", "roleDescription"] as const)
    updateOperationParameter(operation, key, profile[key]);
}

function setField(
  operation: EditablePlanOperation,
  key: string,
  event: Event,
): void {
  updateOperationParameter(
    operation,
    key,
    (event.target as HTMLInputElement | HTMLTextAreaElement).value,
  );
}

function setProjectFileName(
  operation: EditablePlanOperation,
  event: Event,
): void {
  const value = (event.target as HTMLInputElement).value;
  updateOperationParameter(operation, "fileName", value);
  operation.value.target.name = value;
}

function setProjectFileType(
  operation: EditablePlanOperation,
  event: Event,
): void {
  const mediaType = (event.target as HTMLSelectElement).value;
  const encoding = projectBinaryMediaTypes.includes(
    mediaType as (typeof projectBinaryMediaTypes)[number],
  )
    ? "BASE64"
    : "UTF8";
  if (projectFileEncoding(operation) !== encoding)
    updateOperationParameter(operation, "content", "");
  updateOperationParameter(operation, "mediaType", mediaType);
  updateOperationParameter(operation, "contentEncoding", encoding);
}

async function setProjectBinaryFile(
  operation: EditablePlanOperation,
  event: Event,
): Promise<void> {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  if (!file) return;
  const extension = file.name.split(".").pop()?.toLowerCase();
  const byExtension: Record<string, string> = {
    png: "image/png",
    jpg: "image/jpeg",
    jpeg: "image/jpeg",
    webp: "image/webp",
    pdf: "application/pdf",
  };
  const mediaType = projectBinaryMediaTypes.includes(
    file.type as (typeof projectBinaryMediaTypes)[number],
  )
    ? file.type
    : extension
      ? byExtension[extension]
      : undefined;
  if (!mediaType || file.size === 0 || file.size > maximumProjectFileBytes) {
    updateOperationParameter(operation, "content", "");
    input.value = "";
    return;
  }
  const bytes = new Uint8Array(await file.arrayBuffer());
  let binary = "";
  for (let offset = 0; offset < bytes.length; offset += 0x8000)
    binary += String.fromCharCode(...bytes.subarray(offset, offset + 0x8000));
  updateOperationParameter(operation, "fileName", file.name);
  operation.value.target.name = file.name;
  updateOperationParameter(operation, "mediaType", mediaType);
  updateOperationParameter(operation, "contentEncoding", "BASE64");
  updateOperationParameter(operation, "content", btoa(binary));
}

function setRoleImageEnvironment(
  operation: EditablePlanOperation,
  event: Event,
): void {
  const key = (event.target as HTMLSelectElement).value;
  const environment = roleImageEnvironments.value.find(
    (item) => item.key === key,
  );
  if (!environment?.available) return;
  updateOperationParameter(operation, "environmentKey", key);
  updateOperationParameter(
    operation,
    "dockerfile",
    environment.dockerfileTemplate,
  );
}

function launchHandlers(operation: EditablePlanOperation) {
  return {
    valid(ready: boolean) {
      runFormValidity.value[operation.value.ref] = ready;
    },
    publicationReady(ready: boolean) {
      runFormPublicationReady.value[operation.value.ref] = ready;
    },
    dirty() {
      runFormTouched.value = true;
    },
    parameter(
      key: string,
      value: string | Record<string, unknown> | undefined,
    ) {
      updateOperationParameter(operation, key, value);
    },
    target(value: {
      kind: string;
      ref?: string;
      name: string;
      version?: number;
    }) {
      operation.value.target = { ...value };
    },
  };
}

function selectedImage(
  operation: EditablePlanOperation,
): AsyncEntityOption | undefined {
  const ref = fieldValue(operation, "imageArtifactRef");
  return ref
    ? (selectedImages.value[ref] ?? {
        ref,
        title: ref,
        description: t("assistant.planEditor.environmentSelectedImage"),
      })
    : undefined;
}

function rememberSelectedImage(option: AsyncEntityOption): void {
  selectedImages.value = { ...selectedImages.value, [option.ref]: option };
}

function loadImagePage(
  query: string,
  cursor: string | undefined,
  signal: AbortSignal,
  pageSize = 30,
) {
  if (!props.plan.projectRef) return Promise.resolve({ items: [] });
  return runtime.searchPromotedRoleImagePage(
    props.plan.projectRef,
    query,
    cursor,
    signal,
    pageSize,
  );
}

function setImageArtifact(
  operation: EditablePlanOperation,
  value: string | null | readonly string[],
): void {
  if (typeof value === "string" || value === null) {
    const next = value ?? "";
    if (next !== fieldValue(operation, "imageArtifactRef")) {
      updateOperationParameter(operation, "imageArtifactRef", next);
      updateOperationParameter(operation, "tools", []);
    }
  }
}

function capabilityChecked(
  operation: EditablePlanOperation,
  key: string,
): boolean {
  const value = operationParameter(operation, "capabilities");
  return Array.isArray(value) && value.includes(key);
}

function setCapability(
  operation: EditablePlanOperation,
  key: string,
  event: Event,
): void {
  const current = operationParameter(operation, "capabilities");
  const selected = Array.isArray(current)
    ? current.filter((item): item is string => typeof item === "string")
    : [];
  const next = (event.target as HTMLInputElement).checked
    ? [...new Set([...selected, key])]
    : selected.filter((item) => item !== key);
  updateOperationParameter(operation, "capabilities", next);
}

function snapshot(value: string): Record<string, unknown> {
  try {
    const parsed: unknown = JSON.parse(value);
    return typeof parsed === "object" &&
      parsed !== null &&
      !Array.isArray(parsed)
      ? (parsed as Record<string, unknown>)
      : {};
  } catch {
    return {};
  }
}

function validationProblemLabel(problem: string): string {
  const match = /^operation-(\d+)-(.+)$/.exec(problem);
  if (!match) {
    return t("assistant.planEditor.validationProblems.unknown");
  }
  const operation = match[1] ?? "?";
  const reason = match[2] ?? "";
  const key = validationProblemKeys[reason];
  if (!key || !Object.hasOwn(validationProblemKeys, reason)) {
    return t("assistant.planEditor.validationProblems.unknownOperation", {
      operation,
    });
  }
  return t(`assistant.planEditor.validationProblems.${key}`, { operation });
}
</script>

<template>
  <section
    v-if="inline && launchRecipe && operations.length === 1 && operations[0]"
    class="assistant-inline-recipe"
    :aria-label="$t('assistant.launchedRun.recipe')"
  >
    <header>
      <Play :size="18" aria-hidden="true" />
      <h3>
        {{
          $t(
            fieldValue(operations[0], "targetType") === "WORKFLOW"
              ? "runs.newRun.processRecipe"
              : "assistant.launchedRun.recipe",
          )
        }}
      </h3>
      <small>{{
        $t("assistant.launchedRun.revision", { revision: plan.revision })
      }}</small>
      <StatusBadge :state="plan.state" />
      <slot
        name="details"
        :disabled="busy || !draftMatchesSavedPlan || adjusting"
      />
    </header>
    <p v-if="inputProblem" class="field-error" role="alert">
      {{ inputProblem }}
    </p>
    <p v-if="plan.state === 'STALE'" class="field-error" role="alert">
      {{ $t("assistant.planEditor.conflictText") }}
    </p>
    <p
      v-for="validationProblem in new Set([
        ...plan.validationProblems,
        ...operations[0].value.validationProblems,
      ])"
      :key="validationProblem"
      class="field-error"
      role="alert"
    >
      {{ validationProblemLabel(validationProblem) }}
    </p>
    <AssistantLaunchRunForm
      :key="draftGeneration"
      :operation="operations[0]"
      :project-ref="plan.projectRef"
      :disabled="!editable || adjusting"
      inline
      v-on="launchHandlers(operations[0])"
    />
    <footer>
      <template v-if="adjusting">
        <label class="field">
          <span>{{ $t("assistant.launchedRun.correction") }}</span>
          <textarea
            v-model="changeNote"
            rows="2"
            maxlength="4000"
            :disabled="!editable"
            :placeholder="$t('assistant.launchedRun.correctionHint')"
          />
          <small>{{ $t("assistant.launchedRun.correctionNotice") }}</small>
        </label>
        <button
          type="button"
          class="button button--primary"
          :disabled="!editable || !canRequestChanges || !changeNote.trim()"
          @click="requestChanges"
        >
          {{ $t("assistant.launchedRun.correctionDraft") }}
        </button>
        <button
          type="button"
          class="button"
          :disabled="busy"
          @click="adjusting = false"
        >
          {{ $t("common.cancel") }}
        </button>
      </template>
      <template v-else>
        <button
          v-if="canApply"
          type="button"
          class="button button--primary"
          @click="emit('apply')"
        >
          <Check :size="16" aria-hidden="true" />
          {{ $t("assistant.launchedRun.confirm") }}
        </button>
        <button
          v-else-if="
            draftMatchesSavedPlan && canValidate && friendlyInputsReady
          "
          type="button"
          class="button button--primary"
          @click="emit('validate')"
        >
          {{ $t("assistant.launchedRun.checkParameters") }}
        </button>
        <button
          v-else-if="
            !draftMatchesSavedPlan ||
            !runPublicationsReady ||
            plan.state === 'STALE' ||
            (plan.state === 'VALID' && !exactRevisionValidated)
          "
          type="button"
          class="button button--primary"
          :disabled="!canSave"
          @click="save"
        >
          <Save :size="16" aria-hidden="true" />
          {{ $t("assistant.launchedRun.saveChanges") }}
        </button>
        <button
          v-if="!draftMatchesSavedPlan"
          type="button"
          class="button"
          :disabled="!editable"
          @click="resetDraft"
        >
          {{ $t("assistant.launchedRun.reset") }}
        </button>
        <button
          v-if="canRequestChanges"
          type="button"
          class="button"
          :disabled="!editable"
          @click="adjusting = true"
        >
          <Pencil :size="16" aria-hidden="true" />
          {{ $t("assistant.launchedRun.adjust") }}
        </button>
      </template>
    </footer>
  </section>
  <section
    v-else
    class="assistant-plan-editor"
    aria-labelledby="assistant-plan-title"
  >
    <header class="assistant-plan-editor__header">
      <button
        class="icon-button"
        type="button"
        :aria-label="$t('assistant.planEditor.back')"
        :disabled="busy"
        @click="emit('close')"
      >
        <ArrowLeft :size="19" aria-hidden="true" />
      </button>
      <div>
        <h2 id="assistant-plan-title">
          {{
            $t("assistant.planVariant", {
              variant: variant ?? 1,
            })
          }}
        </h2>
        <p>
          {{
            $t("assistant.planEditor.revision", {
              revision: plan.revision,
              count: plan.operations.length,
            })
          }}
        </p>
      </div>
      <StatusBadge :state="plan.state" />
    </header>

    <div class="assistant-plan-editor__body">
      <section class="assistant-plan-notice">
        <Check :size="18" aria-hidden="true" />
        <span>{{ $t("assistant.planEditor.atomic") }}</span>
      </section>
      <ProblemNotice v-if="problem" :problem="problem" compact />
      <p v-if="inputProblem" class="field-error" role="alert">
        {{ inputProblem }}
      </p>
      <section
        v-if="plan.validationProblems.length"
        class="assistant-plan-validation"
        role="alert"
      >
        <AlertTriangle :size="20" aria-hidden="true" />
        <div>
          <h3>{{ $t("assistant.planEditor.validationProblems.title") }}</h3>
          <ul class="assistant-validation-list">
            <li
              v-for="validationProblem in plan.validationProblems"
              :key="validationProblem"
            >
              {{ validationProblemLabel(validationProblem) }}
            </li>
          </ul>
        </div>
      </section>

      <section
        v-if="receipt?.outcome === 'CONFLICT'"
        class="assistant-plan-conflict"
        role="alert"
      >
        <header>
          <AlertTriangle :size="20" aria-hidden="true" />
          <div>
            <h3>{{ $t("assistant.planEditor.conflictTitle") }}</h3>
            <p>{{ $t("assistant.planEditor.conflictText") }}</p>
          </div>
        </header>
        <dl>
          <template
            v-for="conflict in receipt.conflicts"
            :key="`${conflict.operationRef}:${conflict.field}`"
          >
            <dt>{{ conflict.field }}</dt>
            <dd>
              <span>{{ $t("assistant.planEditor.expected") }}</span>
              <SafeStructuredData :value="conflict.expected" />
              <span>{{ $t("assistant.planEditor.actual") }}</span>
              <SafeStructuredData :value="conflict.actual" />
            </dd>
          </template>
        </dl>
      </section>

      <section
        v-else-if="receipt"
        class="assistant-plan-receipt"
        aria-live="polite"
      >
        <StatusBadge :state="receipt.outcome" />
        <p>
          {{
            $t("assistant.planEditor.receipt", {
              revision: receipt.planRevision,
              count: receipt.operationReceipts.length,
            })
          }}
        </p>
      </section>

      <template v-if="draftContinuationPlan">
        <AssistantEnvironmentDraftCard
          v-for="operation in draftContinuationPlan.operations.filter(
            (item) =>
              item.type === 'PREPARE_RUNTIME_ENVIRONMENT_REVISION' ||
              item.type === 'CREATE_RUNTIME_ENVIRONMENT_DRAFT',
          )"
          :key="`environment-continuation-${operation.ref}`"
          :plan="draftContinuationPlan"
          :operation-ref="operation.ref"
          @navigate="emit('close')"
        />
      </template>

      <button
        v-if="hasFriendlyOperations"
        class="button button--ghost assistant-plan-details-toggle"
        type="button"
        :aria-expanded="showPlanDetails"
        @click="showPlanDetails = !showPlanDetails"
      >
        {{
          $t(
            showPlanDetails
              ? "assistant.planEditor.hideDetails"
              : "assistant.planEditor.showDetails",
          )
        }}
      </button>

      <div v-show="!allOperationsFriendly || showPlanDetails" class="field">
        <span class="assistant-field-label">
          <span>{{ $t("assistant.planEditor.summary") }}</span>
          <button
            class="icon-button"
            type="button"
            :aria-label="$t('assistant.planEditor.openFieldEditor')"
            :title="$t('assistant.planEditor.openFieldEditor')"
            @click.prevent="editorTarget = { kind: 'SUMMARY' }"
          >
            <Maximize2 :size="15" aria-hidden="true" />
          </button>
        </span>
        <VoiceTextarea
          v-model="summary"
          name="assistant-plan-summary"
          :disabled="!editable"
          rows="3"
          maxlength="2000"
          :aria-label="$t('assistant.planEditor.summary')"
        />
      </div>

      <p
        v-if="commonProjectGrantContext"
        :id="grantContextId"
        class="assistant-plan-editor__grant-context"
      >
        <strong>{{ $t("assistant.settings.projectScope") }}</strong>
        <span
          >{{ $t("assistant.planEditor.grantConnection") }}:
          {{ commonProjectGrantContext.connectionName }}</span
        >
      </p>
      <div
        class="assistant-plan-operations"
        :role="commonProjectGrantContext ? 'group' : undefined"
        :aria-labelledby="
          commonProjectGrantContext ? grantContextId : undefined
        "
        :class="{
          'assistant-plan-operations--grant-batch':
            compactGrantBatch || compactProjectGrantBatch,
        }"
      >
        <article
          v-for="(operation, index) in operations"
          :key="`${draftGeneration}:${operation.value.ref}`"
          class="assistant-plan-operation"
          :class="[
            `assistant-plan-operation--${operationActionLabel(operation.value.action)}`,
            {
              'assistant-plan-operation--compact-grant':
                compactGrantOperation(operation) &&
                !grantOperationDetailsVisible(operation),
            },
          ]"
        >
          <header>
            <label class="assistant-plan-operation__select">
              <input
                v-model="operation.value.selected"
                :name="`assistant-operation-selected-${index}`"
                type="checkbox"
                :disabled="!editable || !operation.value.permitted"
                :aria-label="
                  capabilityPresentation(operation)?.heading ||
                  (compactGrantOperation(operation)
                    ? operation.value.title ||
                      operationTargetLabel(operation.value.target)
                    : undefined)
                "
              />
              <span
                v-show="grantOperationDetailsVisible(operation)"
                class="assistant-operation-kind"
              >
                {{
                  $t(
                    `assistant.planEditor.actions.${operationActionLabel(operation.value.action)}`,
                  )
                }}
              </span>
            </label>
            <span
              v-show="grantOperationDetailsVisible(operation)"
              class="assistant-plan-operation__title"
            >
              {{
                capabilityPresentation(operation)?.heading ||
                operation.value.title ||
                operationTargetLabel(operation.value.target)
              }}
            </span>
            <span class="assistant-plan-operation__number"
              >#{{ index + 1 }}</span
            >
          </header>

          <div
            v-if="capabilityPresentation(operation)"
            class="assistant-capability-presentation"
          >
            <p>
              <strong>{{ capabilityPresentation(operation)?.effect }}</strong>
            </p>
            <p>{{ capabilityPresentation(operation)?.description }}</p>
            <p class="assistant-capability-presentation__summary">
              {{ operation.value.summary }}
            </p>
          </div>

          <dl
            v-show="!friendlyPlanOperationType(operation) || showPlanDetails"
            class="assistant-plan-operation__identity"
          >
            <div>
              <dt>{{ $t("assistant.planEditor.commandType") }}</dt>
              <dd>{{ operation.value.type }}</dd>
            </div>
            <div>
              <dt>{{ $t("assistant.planEditor.action") }}</dt>
              <dd>{{ operation.value.action }}</dd>
            </div>
            <div>
              <dt>{{ $t("assistant.planEditor.permitted") }}</dt>
              <dd>
                {{ $t(operation.value.permitted ? "common.yes" : "common.no") }}
              </dd>
            </div>
          </dl>

          <label
            v-show="!friendlyPlanOperationType(operation) || showPlanDetails"
            class="field"
          >
            <span>{{ $t("assistant.planEditor.operationTitle") }}</span>
            <input
              v-model="operation.value.title"
              :name="`assistant-operation-title-${index}`"
              maxlength="300"
              :disabled="!editable"
            />
          </label>
          <div
            v-show="!friendlyPlanOperationType(operation) || showPlanDetails"
            class="field"
          >
            <span class="assistant-field-label">
              <span>{{ $t("assistant.planEditor.operationSummary") }}</span>
              <button
                class="icon-button"
                type="button"
                :aria-label="$t('assistant.planEditor.openFieldEditor')"
                :title="$t('assistant.planEditor.openFieldEditor')"
                @click.prevent="
                  editorTarget = {
                    kind: 'OPERATION_SUMMARY',
                    operationIndex: index,
                  }
                "
              >
                <Maximize2 :size="15" aria-hidden="true" />
              </button>
            </span>
            <VoiceTextarea
              v-model="operation.value.summary"
              :name="`assistant-operation-summary-${index}`"
              rows="2"
              maxlength="2000"
              :disabled="!editable"
              :aria-label="$t('assistant.planEditor.operationSummary')"
            />
          </div>

          <fieldset
            v-show="!friendlyPlanOperationType(operation) || showPlanDetails"
            class="assistant-plan-target"
          >
            <legend>{{ $t("assistant.planEditor.target") }}</legend>
            <div class="assistant-plan-target__summary">
              <span class="assistant-plan-target__action">
                {{
                  $t(
                    `assistant.planEditor.actions.${operationActionLabel(operation.value.action)}`,
                  )
                }}
              </span>
              <strong>{{
                operationTargetLabel(operation.value.target)
              }}</strong>
              <small>{{ operation.value.target.kind }}</small>
            </div>
            <label v-if="allowRawOperationEdit(operation)" class="field">
              <span>{{ $t("assistant.planEditor.targetKind") }}</span>
              <input
                v-model="operation.value.target.kind"
                :name="`assistant-operation-target-kind-${index}`"
                maxlength="120"
                :disabled="!editable"
              />
            </label>
            <label v-if="allowRawOperationEdit(operation)" class="field">
              <span>{{ $t("assistant.planEditor.targetName") }}</span>
              <input
                v-model="operation.value.target.name"
                :name="`assistant-operation-target-name-${index}`"
                maxlength="300"
                :disabled="!editable"
              />
            </label>
            <label v-if="allowRawOperationEdit(operation)" class="field">
              <span>{{ $t("assistant.planEditor.targetRef") }}</span>
              <input
                v-model="operation.value.target.ref"
                :name="`assistant-operation-target-ref-${index}`"
                maxlength="300"
                :disabled="!editable"
              />
            </label>
            <label v-if="allowRawOperationEdit(operation)" class="field">
              <span>{{ $t("assistant.planEditor.targetVersion") }}</span>
              <input
                type="number"
                :name="`assistant-operation-target-version-${index}`"
                min="0"
                step="1"
                :value="operation.value.target.version"
                :disabled="!editable"
                @input="operation.value.target.version = optionalNumber($event)"
              />
            </label>
            <label v-if="allowRawOperationEdit(operation)" class="field">
              <span>{{ $t("assistant.planEditor.expectedVersion") }}</span>
              <input
                type="number"
                :name="`assistant-operation-expected-version-${index}`"
                min="0"
                step="1"
                :value="operation.value.expectedVersion"
                :disabled="!editable"
                @input="
                  operation.value.expectedVersion = optionalNumber($event)
                "
              />
            </label>
          </fieldset>

          <div
            v-if="friendlyPlanOperationType(operation)"
            class="assistant-plan-friendly"
          >
            <p
              v-if="editable"
              class="assistant-plan-friendly__hint"
              v-show="grantOperationDetailsVisible(operation)"
            >
              {{ $t("assistant.planEditor.friendlyHint") }}
            </p>
            <AssistantLaunchRunForm
              v-if="operation.value.type === 'LAUNCH_RUN'"
              :key="`${plan.ref}:${plan.version}:${operation.value.ref}`"
              :operation="operation"
              :project-ref="plan.projectRef"
              :disabled="!editable"
              v-on="launchHandlers(operation)"
            />
            <AssistantWorkflowPlanForm
              v-else-if="
                operation.value.type === 'CREATE_WORKFLOW' ||
                operation.value.type === 'UPDATE_WORKFLOW'
              "
              :operation="operation"
              :project-ref="plan.projectRef"
              :disabled="!editable"
              @valid="workflowFormValidity[operation.value.ref] = $event"
              @dirty="workflowFormTouched = true"
              @parameter="
                (key, value) => updateOperationParameter(operation, key, value)
              "
            />
            <template
              v-else-if="
                operation.value.type === 'PREPARE_RUNTIME_ENVIRONMENT_REVISION'
              "
            >
              <AssistantEnvironmentRevisionForm
                :operation="operation"
                :disabled="!editable"
                :helper-applied="
                  plan.state === 'APPLIED' &&
                  isProjectAssistantHelper(operation)
                "
                @valid="environmentFormValidity[operation.value.ref] = $event"
                @dirty="environmentFormTouched = true"
                @parameter="
                  (key, value) =>
                    updateOperationParameter(operation, key, value)
                "
              />
              <label class="field">
                <span>{{ $t("runtime.exactImage") }}</span>
                <AsyncEntityPicker
                  :model-value="fieldValue(operation, 'imageArtifactRef')"
                  :selected="selectedImage(operation)"
                  :load-page="
                    (query, cursor, signal, pageSize) =>
                      loadEnvironmentImagePage(
                        operation,
                        query,
                        cursor,
                        signal,
                        pageSize,
                      )
                  "
                  :trigger-label="$t('runtime.exactImage')"
                  :placeholder="$t('runtime.choosePromotedImage')"
                  :search-placeholder="$t('runtime.searchPromotedImage')"
                  :disabled="!editable || !environmentResourceScope(operation)"
                  @update:model-value="setImageArtifact(operation, $event)"
                  @select="rememberSelectedImage"
                />
              </label>
              <AssistantEnvironmentFieldsForm
                :operation="operation"
                :project-ref="operationProjectRef(operation) || ''"
                :disabled="!editable"
                :resource-scope="environmentResourceScope(operation)"
                :secret-catalog="resourceCatalogs?.secrets"
                @valid="environmentFieldsValidity[operation.value.ref] = $event"
                @dirty="environmentFieldsTouched = true"
                @parameter="
                  (key, value) =>
                    updateOperationParameter(operation, key, value)
                "
              />
              <AssistantEnvironmentToolsForm
                :operation="operation"
                :project-ref="operationProjectRef(operation) || ''"
                :selected-image="selectedImage(operation)"
                :resource-scope="environmentResourceScope(operation)"
                :image-catalog="resourceCatalogs?.images"
                :disabled="!editable"
                @resolved-image="rememberSelectedImage"
                @valid="environmentToolsValidity[operation.value.ref] = $event"
                @dirty="environmentToolsTouched = true"
                @parameter="
                  (key, value) =>
                    updateOperationParameter(operation, key, value)
                "
              />
              <AssistantEnvironmentPolicyForm
                :operation="operation"
                :disabled="!editable"
                @valid="environmentPolicyValidity[operation.value.ref] = $event"
                @dirty="environmentPolicyTouched = true"
                @parameter="
                  (key, value) =>
                    updateOperationParameter(operation, key, value)
                "
              />
            </template>
            <AssistantAgentEnvironmentBindingForm
              v-else-if="
                operation.value.type === 'BIND_AGENT_RUNTIME_ENVIRONMENT'
              "
              :operation="operation"
              :project-ref="operationProjectRef(operation)"
              :disabled="!editable"
              @valid="bindingFormValidity[operation.value.ref] = $event"
              @dirty="bindingFormTouched = true"
              @parameter="
                (key, value) => updateOperationParameter(operation, key, value)
              "
            />
            <AssistantSchedulePlanForm
              v-else-if="
                operation.value.type === 'CREATE_SCHEDULE' ||
                operation.value.type === 'UPDATE_SCHEDULE'
              "
              :operation="operation"
              :project-ref="plan.projectRef"
              :disabled="!editable"
              @valid="scheduleFormValidity[operation.value.ref] = $event"
              @dirty="scheduleFormTouched = true"
              @parameter="
                (key, value) => updateOperationParameter(operation, key, value)
              "
            />
            <AssistantCapabilityPlanForm
              v-else-if="operation.value.type === 'CHANGE_CAPABILITY'"
              :operation="operation"
              :project-ref="plan.projectRef"
              :disabled="!editable"
              @valid="capabilityFormValidity[operation.value.ref] = $event"
              @dirty="capabilityFormTouched = true"
              @parameter="
                (key, value) => updateOperationParameter(operation, key, value)
              "
            />
            <AssistantIntegrationGrantPlanForm
              v-else-if="operation.value.type === 'CHANGE_INTEGRATION_GRANT'"
              :operation="operation"
              :project-ref="plan.projectRef"
              :read-bundle="grantReadBundle"
              :compact="compactGrantBatch"
              @expanded="grantExpanded[operation.value.ref] = $event"
              :disabled="!editable"
              @valid="integrationGrantValidity[operation.value.ref] = $event"
              @dirty="integrationGrantTouched = true"
              @parameter="
                (key, value) => updateOperationParameter(operation, key, value)
              "
            />
            <AssistantProjectIntegrationGrantPlanForm
              v-else-if="
                operation.value.type ===
                'CHANGE_PROJECT_ASSISTANT_INTEGRATION_GRANT'
              "
              :operation="operation"
              :read-bundle="projectGrantReadBundle"
              :compact="compactProjectGrantBatch"
              :shared-context="Boolean(commonProjectGrantContext)"
              @context="projectGrantContexts[operation.value.ref] = $event"
              @expanded="grantExpanded[operation.value.ref] = $event"
              :applied-grant-ref="
                projectIntegrationGrantReceiptRef(
                  plan,
                  operation.value.ref,
                  receipt ?? plan.receipt,
                )
              "
              :disabled="!editable"
              @valid="integrationGrantValidity[operation.value.ref] = $event"
              @dirty="integrationGrantTouched = true"
              @parameter="
                (key, value) => updateOperationParameter(operation, key, value)
              "
            />
            <AssistantSystemIntegrationGrantPlanForm
              v-else-if="
                operation.value.type ===
                'CHANGE_SYSTEM_ASSISTANT_INTEGRATION_GRANT'
              "
              :operation="operation"
              :applied-grant-ref="
                systemIntegrationGrantReceiptRef(
                  plan,
                  operation.value.ref,
                  receipt ?? plan.receipt,
                )
              "
              :disabled="!editable"
              @valid="integrationGrantValidity[operation.value.ref] = $event"
              @dirty="integrationGrantTouched = true"
              @parameter="
                (key, value) => updateOperationParameter(operation, key, value)
              "
            />
            <div
              v-else-if="operation.value.type === 'TEST_INTEGRATION_CONNECTION'"
              class="assistant-plan-confirmation"
            >
              <div class="assistant-plan-confirmation__heading">
                <Check aria-hidden="true" :size="18" />
                <h3>
                  {{ $t("assistant.planEditor.integrationTestTitle") }}
                </h3>
              </div>
              <dl>
                <dt>{{ $t("assistant.planEditor.integrationTestTarget") }}</dt>
                <dd>{{ operationTargetLabel(operation.value.target) }}</dd>
                <dt>{{ $t("assistant.planEditor.expectedVersion") }}</dt>
                <dd>{{ operation.value.expectedVersion }}</dd>
              </dl>
              <p>{{ $t("assistant.planEditor.integrationTestBoundary") }}</p>
            </div>
            <div
              v-else-if="
                operation.value.type === 'ARCHIVE_AGENT' ||
                operation.value.type === 'ARCHIVE_WORKFLOW'
              "
              class="assistant-plan-confirmation assistant-plan-confirmation--warning"
            >
              <div class="assistant-plan-confirmation__heading">
                <AlertTriangle aria-hidden="true" :size="18" />
                <h3>
                  {{
                    $t(
                      operation.value.type === "ARCHIVE_AGENT"
                        ? "assistant.planEditor.archiveAgentTitle"
                        : "assistant.planEditor.archiveWorkflowTitle",
                    )
                  }}
                </h3>
              </div>
              <dl>
                <dt>{{ $t("assistant.planEditor.archiveTarget") }}</dt>
                <dd>{{ operationTargetLabel(operation.value.target) }}</dd>
                <dt>{{ $t("assistant.planEditor.expectedVersion") }}</dt>
                <dd>{{ operation.value.expectedVersion }}</dd>
              </dl>
              <p>{{ $t("assistant.planEditor.archiveBoundary") }}</p>
            </div>
            <div
              v-else-if="
                operation.value.type === 'PUBLISH_INTEGRATION_DEFINITION'
              "
              class="assistant-plan-publication"
            >
              <p>
                {{ $t("assistant.planEditor.integrationPublicationBoundary") }}
              </p>
              <dl>
                <dt>
                  {{ $t("assistant.planEditor.integrationPublicationName") }}
                </dt>
                <dd>{{ operation.value.target.name }}</dd>
                <dt>
                  {{
                    $t("assistant.planEditor.integrationPublicationRevision")
                  }}
                </dt>
                <dd>{{ operationParameter(operation, "revisionRef") }}</dd>
                <dt>{{ $t("assistant.planEditor.expectedVersion") }}</dt>
                <dd>{{ operation.value.expectedVersion }}</dd>
              </dl>
              <p>
                {{ $t("assistant.planEditor.integrationPublicationNextSteps") }}
              </p>
            </div>
            <section
              v-else-if="
                operation.value.type === 'CREATE_PROJECT_ASSISTANT_MEMORY_NOTE'
              "
              class="assistant-plan-friendly__snapshot"
            >
              <h4>{{ operationParameter(operation, "noteTitle") }}</h4>
              <SafeStructuredData
                :value="operationParameter(operation, 'note')"
                literal
              />
              <p>
                {{
                  $t("assistant.planEditor.memoryRetention", {
                    date: operationParameter(operation, "retentionUntil"),
                  })
                }}
              </p>
              <p>{{ $t("assistant.planEditor.memoryVisibility") }}</p>
              <p>{{ $t("assistant.planEditor.memoryHistory") }}</p>
            </section>
            <template v-else>
              <label
                v-if="
                  operation.value.target.kind !== 'PROJECT' &&
                  operation.value.target.kind !== 'ARTIFACT' &&
                  operation.value.target.kind !== 'ROLE_IMAGE_RECIPE' &&
                  operation.value.type !== 'CREATE_AGENT' &&
                  operation.value.type !== 'UPDATE_AGENT' &&
                  ![
                    'PREPARE_ASSISTANT_RUNTIME_CONFIGURATION',
                    'PREPARE_AGENT_RUNTIME_CONFIGURATION',
                  ].includes(operation.value.type) &&
                  operation.value.type !== 'CREATE_INSTRUCTION_DRAFT' &&
                  operation.value.type !==
                    'UPDATE_SYSTEM_ASSISTANT_INSTRUCTIONS'
                "
                class="field"
              >
                <span>{{ $t("assistant.planEditor.entityName") }}</span>
                <input
                  :value="fieldValue(operation, 'name')"
                  :name="`assistant-operation-name-${index}`"
                  :maxlength="
                    operation.value.type === 'CREATE_RUNTIME_ENVIRONMENT_DRAFT'
                      ? 120
                      : 160
                  "
                  :disabled="!editable"
                  @input="setField(operation, 'name', $event)"
                />
              </label>
              <label
                v-if="
                  operation.value.target.kind !== 'PROJECT' &&
                  operation.value.target.kind !== 'ARTIFACT' &&
                  operation.value.target.kind !== 'RUNTIME_ENVIRONMENT_DRAFT' &&
                  operation.value.target.kind !== 'ROLE_IMAGE_RECIPE' &&
                  operation.value.target.kind !== 'INTEGRATION_CONNECTION' &&
                  operation.value.type !==
                    'PREPARE_PROJECT_ASSISTANT_INTEGRATION_CONNECTION' &&
                  operation.value.type !== 'CREATE_AGENT' &&
                  operation.value.type !== 'UPDATE_AGENT' &&
                  ![
                    'PREPARE_ASSISTANT_RUNTIME_CONFIGURATION',
                    'PREPARE_AGENT_RUNTIME_CONFIGURATION',
                  ].includes(operation.value.type) &&
                  operation.value.type !== 'CREATE_INSTRUCTION_DRAFT' &&
                  operation.value.type !==
                    'UPDATE_SYSTEM_ASSISTANT_INSTRUCTIONS'
                "
                class="field"
              >
                <span>{{ $t("assistant.planEditor.entityPurpose") }}</span>
                <textarea
                  :value="fieldValue(operation, 'purpose')"
                  :name="`assistant-operation-purpose-${index}`"
                  rows="3"
                  maxlength="2000"
                  :disabled="!editable"
                  @input="setField(operation, 'purpose', $event)"
                />
              </label>
              <template v-if="operation.value.target.kind === 'ARTIFACT'">
                <div class="assistant-project-file-form">
                  <AssistantProjectFileRevisionSummary
                    v-if="
                      operation.value.type === 'CREATE_PROJECT_FILE_REVISION'
                    "
                    :operation="operation.value"
                    :edited="projectFileReplacing(operation)"
                    :plan="draftContinuationPlan ?? plan"
                  />
                  <div
                    v-if="
                      plan.state !== 'APPLIED' &&
                      !projectFileReplacing(operation)
                    "
                    class="assistant-project-file-form__content"
                  >
                    <p class="muted">{{ $t("fileRevision.staged") }}</p>
                    <button
                      v-if="editable"
                      class="button"
                      type="button"
                      @click="replaceProjectFileContent(operation)"
                    >
                      {{ $t("fileRevision.replace") }}
                    </button>
                  </div>
                  <label
                    v-if="operation.value.type === 'CREATE_PROJECT_FILE'"
                    class="field"
                  >
                    <span>{{
                      $t("assistant.planEditor.projectFileName")
                    }}</span>
                    <input
                      :value="fieldValue(operation, 'fileName')"
                      :name="`assistant-project-file-name-${index}`"
                      maxlength="255"
                      :disabled="!editable || !projectFileReplacing(operation)"
                      @input="setProjectFileName(operation, $event)"
                    />
                  </label>
                  <label class="field">
                    <span>{{
                      $t("assistant.planEditor.projectFileType")
                    }}</span>
                    <select
                      :value="fieldValue(operation, 'mediaType')"
                      :name="`assistant-project-file-type-${index}`"
                      :disabled="!editable || !projectFileReplacing(operation)"
                      @change="setProjectFileType(operation, $event)"
                    >
                      <option value="text/markdown">Markdown</option>
                      <option value="text/plain">Text</option>
                      <option value="text/csv">CSV</option>
                      <option value="application/json">JSON</option>
                      <template
                        v-if="operation.value.type === 'CREATE_PROJECT_FILE'"
                      >
                        <option value="image/png">PNG</option>
                        <option value="image/jpeg">JPEG</option>
                        <option value="image/webp">WebP</option>
                        <option value="application/pdf">PDF</option>
                      </template>
                    </select>
                  </label>
                  <label
                    v-if="
                      projectFileReplacing(operation) &&
                      projectFileEncoding(operation) === 'UTF8'
                    "
                    class="field assistant-project-file-form__content"
                  >
                    <span>{{
                      $t("assistant.planEditor.projectFileContent")
                    }}</span>
                    <textarea
                      :value="fieldValue(operation, 'content')"
                      :name="`assistant-project-file-content-${index}`"
                      rows="7"
                      :maxlength="maximumProjectFileBytes"
                      :disabled="!editable"
                      spellcheck="false"
                      @input="setField(operation, 'content', $event)"
                    />
                    <small>
                      {{
                        $t("assistant.planEditor.projectFileBytes", {
                          count: projectFileBytes(operation),
                        })
                      }}
                    </small>
                  </label>
                  <label
                    v-else-if="projectFileReplacing(operation)"
                    class="field assistant-project-file-form__content assistant-project-file-form__upload"
                  >
                    <span>{{
                      $t("assistant.planEditor.projectFileBinary")
                    }}</span>
                    <input
                      :name="`assistant-project-file-binary-${index}`"
                      type="file"
                      accept="image/png,image/jpeg,image/webp,application/pdf"
                      :disabled="!editable"
                      @change="setProjectBinaryFile(operation, $event)"
                    />
                    <small>
                      {{
                        $t("assistant.planEditor.projectFileBinaryStatus", {
                          name:
                            fieldValue(operation, "fileName") ||
                            $t("assistant.planEditor.projectFileBinaryMissing"),
                          count: projectFileBytes(operation),
                        })
                      }}
                    </small>
                  </label>
                  <p
                    v-if="!projectFileReady(operation)"
                    class="field-error"
                    role="alert"
                  >
                    {{ $t("assistant.planEditor.projectFileInvalid") }}
                  </p>
                  <p
                    v-if="plan.state !== 'APPLIED'"
                    class="assistant-plan-friendly__hint"
                  >
                    {{ $t("assistant.planEditor.projectFileBoundary") }}
                  </p>
                </div>
              </template>
              <template v-else-if="operation.value.target.kind === 'PROJECT'">
                <ProjectFormFields
                  :name="fieldValue(operation, 'name')"
                  :purpose="fieldValue(operation, 'purpose')"
                  :language="fieldValue(operation, 'language')"
                  :disabled="!editable"
                  @valid="projectFormValidity[operation.value.ref] = $event"
                  @update:name="
                    updateOperationParameter(operation, 'name', $event)
                  "
                  @update:purpose="
                    updateOperationParameter(operation, 'purpose', $event)
                  "
                  @update:language="
                    updateOperationParameter(operation, 'language', $event)
                  "
                />
              </template>
              <template
                v-else-if="operation.value.type === 'CREATE_PROJECT_ASSISTANT'"
              >
                <p class="assistant-plan-friendly__hint">
                  {{ $t("assistant.projectProfile.createHelp") }}
                </p>
                <label class="field">
                  <span>{{ $t("assistant.projectMove.destination") }}</span>
                  <input
                    :value="
                      platform.projects[plan.projectRef ?? '']?.name ??
                      plan.projectRef
                    "
                    readonly
                  />
                </label>
                <label class="field">
                  <span>{{ $t("assistant.settings.instructions") }}</span>
                  <CodeEditorSurface
                    language="markdown"
                    :label="$t('assistant.settings.instructions')"
                    :model-value="fieldValue(operation, 'instructions')"
                    :readonly="!editable"
                    @update:model-value="
                      updateOperationParameter(
                        operation,
                        'instructions',
                        $event,
                      )
                    "
                  />
                </label>
              </template>
              <template
                v-else-if="
                  operation.value.target.kind === 'RUNTIME_ENVIRONMENT_DRAFT'
                "
              >
                <label class="field">
                  <span>{{
                    $t("assistant.planEditor.environmentDescription")
                  }}</span>
                  <textarea
                    :value="fieldValue(operation, 'description')"
                    :name="`assistant-environment-description-${index}`"
                    rows="3"
                    maxlength="1000"
                    :disabled="!editable"
                    @input="setField(operation, 'description', $event)"
                  />
                </label>
                <label class="field">
                  <span>{{
                    $t("assistant.planEditor.environmentImageArtifact")
                  }}</span>
                  <AsyncEntityPicker
                    :model-value="fieldValue(operation, 'imageArtifactRef')"
                    :selected="selectedImage(operation)"
                    :load-page="loadImagePage"
                    :trigger-label="
                      $t('assistant.planEditor.environmentImageArtifact')
                    "
                    :placeholder="
                      $t('assistant.planEditor.environmentChooseImage')
                    "
                    :search-placeholder="
                      $t('assistant.planEditor.environmentSearchImage')
                    "
                    :disabled="!editable || !plan.projectRef"
                    @update:model-value="setImageArtifact(operation, $event)"
                    @select="rememberSelectedImage"
                  />
                </label>
                <p class="assistant-plan-friendly__hint">
                  {{ $t("assistant.planEditor.environmentDraftNextSteps") }}
                </p>
                <AssistantEnvironmentFieldsForm
                  v-if="
                    operation.value.type === 'CREATE_RUNTIME_ENVIRONMENT_DRAFT'
                  "
                  :operation="operation"
                  :project-ref="plan.projectRef || ''"
                  :disabled="!editable"
                  @valid="
                    environmentFieldsValidity[operation.value.ref] = $event
                  "
                  @dirty="environmentFieldsTouched = true"
                  @parameter="
                    (key, value) =>
                      updateOperationParameter(operation, key, value)
                  "
                />
                <AssistantEnvironmentToolsForm
                  :operation="operation"
                  :project-ref="plan.projectRef || ''"
                  :selected-image="selectedImage(operation)"
                  :disabled="!editable"
                  @resolved-image="rememberSelectedImage"
                  @valid="
                    environmentToolsValidity[operation.value.ref] = $event
                  "
                  @dirty="environmentToolsTouched = true"
                  @parameter="
                    (key, value) =>
                      updateOperationParameter(operation, key, value)
                  "
                />
                <AssistantEnvironmentPolicyForm
                  :operation="operation"
                  :disabled="!editable"
                  @valid="
                    environmentPolicyValidity[operation.value.ref] = $event
                  "
                  @dirty="environmentPolicyTouched = true"
                  @parameter="
                    (key, value) =>
                      updateOperationParameter(operation, key, value)
                  "
                />
                <section
                  v-if="
                    operation.value.type ===
                      'CREATE_RUNTIME_ENVIRONMENT_DRAFT' &&
                    secretSuggestions(operation)?.length
                  "
                  class="assistant-plan-friendly__secret-suggestions"
                >
                  <h4>{{ $t("assistant.planEditor.secretSuggestions") }}</h4>
                  <p class="assistant-plan-friendly__hint">
                    {{ $t("assistant.planEditor.secretSuggestionsBoundary") }}
                  </p>
                  <article
                    v-for="suggestion in secretSuggestions(operation) ?? []"
                    :key="suggestion.name"
                  >
                    <strong>{{ suggestion.name }}</strong>
                    <p v-if="suggestion.description">
                      {{ suggestion.description }}
                    </p>
                    <p>{{ suggestion.sourceHelp }}</p>
                    <button
                      v-if="
                        plan.projectRef &&
                        platform.projects[
                          plan.projectRef
                        ]?.nextActions.includes('CREATE_SECRET')
                      "
                      class="button"
                      type="button"
                      :disabled="busy || plan.state === 'REJECTED'"
                      @click="emit('prepareSecret', suggestion)"
                    >
                      {{ $t("assistant.planEditor.openSuggestedSecret") }}
                    </button>
                  </article>
                </section>
                <p
                  v-if="
                    operation.value.type ===
                      'CREATE_RUNTIME_ENVIRONMENT_DRAFT' &&
                    secretSuggestions(operation) === undefined
                  "
                  class="field-error"
                  role="alert"
                >
                  {{ $t("assistant.planEditor.secretSuggestionsInvalid") }}
                </p>
              </template>
              <template
                v-else-if="
                  operation.value.target.kind === 'INTEGRATION_CONNECTION' ||
                  operation.value.type ===
                    'PREPARE_PROJECT_ASSISTANT_INTEGRATION_CONNECTION'
                "
              >
                <p
                  v-if="
                    operation.value.type ===
                    'PREPARE_PROJECT_ASSISTANT_INTEGRATION_CONNECTION'
                  "
                  class="assistant-plan-friendly__hint"
                >
                  {{ $t("assistant.planEditor.projectConnectionBoundary") }}
                  {{ operation.value.target.name }}
                </p>
                <div class="field">
                  <span>{{
                    $t("assistant.planEditor.connectionDefinition")
                  }}</span>
                  <strong>{{
                    connectionDefinition(operation)?.name ||
                    fieldValue(operation, "definitionKey")
                  }}</strong>
                  <small>{{
                    $t("assistant.planEditor.connectionDefinitionFixed")
                  }}</small>
                </div>
                <p
                  v-if="connectionCatalogProblem"
                  class="field-error"
                  role="alert"
                >
                  {{ $t("assistant.planEditor.connectionCatalogUnavailable") }}
                </p>
                <p
                  v-else-if="
                    connectionDefinition(operation)?.available === false
                  "
                  class="field-error"
                  role="alert"
                >
                  {{ $t("assistant.planEditor.connectionCatalogUnavailable") }}
                </p>
                <IntegrationPublicConfigurationFields
                  :fields="
                    connectionDefinition(operation)?.configurationFields ?? []
                  "
                  :definition-name="connectionDefinition(operation)?.name"
                  :values="connectionInputs[operation.value.ref] ?? {}"
                  :problems="connectionErrorMessages(operation)"
                  submitted
                  :disabled="!editable"
                  @change="
                    (key, value) => setConnectionField(operation, key, value)
                  "
                />
                <p
                  v-if="connectionProblems(operation).publicConfiguration"
                  class="field-error"
                  role="alert"
                >
                  {{
                    $t("assistant.planEditor.connectionConfigurationInvalid")
                  }}
                </p>
                <p class="assistant-plan-friendly__hint">
                  {{ $t("assistant.planEditor.connectionCredentialNextSteps") }}
                </p>
              </template>
              <template
                v-else-if="operation.value.target.kind === 'ROLE_IMAGE_RECIPE'"
              >
                <p
                  v-if="systemImageOperation(operation)"
                  class="assistant-plan-friendly__hint"
                >
                  {{ $t("assistant.planEditor.systemImageBoundary") }}
                </p>
                <div
                  v-if="
                    operation.value.type === 'CREATE_ROLE_IMAGE_RECIPE' &&
                    (editable ||
                      roleImageAgentNames[fieldValue(operation, 'agentRef')])
                  "
                  class="field"
                >
                  <span>{{ $t("assistant.planEditor.roleImageAgent") }}</span>
                  <strong>{{
                    roleImageAgentNames[fieldValue(operation, "agentRef")] ||
                    $t("assistant.planEditor.roleImageAgentUnavailable")
                  }}</strong>
                  <small v-if="editable">{{
                    $t("assistant.planEditor.roleImageAgentFixed")
                  }}</small>
                </div>
                <label class="field">
                  <span>{{ $t("assistant.planEditor.roleImageName") }}</span>
                  <input
                    :value="fieldValue(operation, 'name')"
                    :name="`assistant-role-image-name-${index}`"
                    maxlength="160"
                    :disabled="!editable"
                    @input="setField(operation, 'name', $event)"
                  />
                </label>
                <label v-if="editable" class="field">
                  <span>{{
                    $t("assistant.planEditor.roleImageEnvironment")
                  }}</span>
                  <select
                    :value="fieldValue(operation, 'environmentKey')"
                    :name="`assistant-role-image-environment-${index}`"
                    :disabled="
                      !editable ||
                      roleImageCatalogProblem ||
                      !roleImageEnvironments.length
                    "
                    @change="setRoleImageEnvironment(operation, $event)"
                  >
                    <option
                      v-if="
                        !roleImageEnvironments.some(
                          (item) =>
                            item.key ===
                            fieldValue(operation, 'environmentKey'),
                        )
                      "
                      :value="fieldValue(operation, 'environmentKey')"
                    >
                      {{ fieldValue(operation, "environmentKey") }}
                    </option>
                    <option
                      v-for="environment in roleImageEnvironments"
                      :key="environment.key"
                      :value="environment.key"
                      :disabled="!environment.available"
                    >
                      {{ $t(environment.nameMessageKey) }}
                      {{
                        environment.recommended
                          ? `· ${$t("roleEnvironments.recommended")}`
                          : ""
                      }}
                    </option>
                  </select>
                </label>
                <div
                  v-else-if="roleImageEnvironmentName(operation)"
                  class="field"
                >
                  <span>{{
                    $t("assistant.planEditor.roleImageEnvironment")
                  }}</span>
                  <strong>{{ roleImageEnvironmentName(operation) }}</strong>
                </div>
                <RoleImageSourceLayers
                  v-if="editable || fieldValue(operation, 'dockerfile')"
                  class="assistant-plan-dockerfile"
                  :source="fieldValue(operation, 'dockerfile')"
                  :environments="roleImageEnvironments"
                  :preview="editable"
                >
                  <RoleImageDockerfileEditor
                    :model-value="fieldValue(operation, 'dockerfile')"
                    :label="$t('roleImages.dockerfile')"
                    :validation-messages="
                      validateDockerfile(
                        fieldValue(operation, 'dockerfile'),
                      ).map((key) => $t(key))
                    "
                    :readonly="!editable"
                    @update:model-value="
                      updateOperationParameter(operation, 'dockerfile', $event)
                    "
                /></RoleImageSourceLayers>
                <p v-else class="assistant-plan-friendly__hint">
                  {{ $t("assistant.planEditor.roleImageHistoricalSource") }}
                </p>
                <p
                  v-if="editable && roleImageCatalogProblem"
                  class="field-error"
                  role="alert"
                >
                  {{ $t("assistant.planEditor.roleImageCatalogUnavailable") }}
                </p>
                <p v-if="editable" class="assistant-plan-friendly__hint">
                  {{
                    $t(
                      systemImageOperation(operation)
                        ? "assistant.planEditor.systemImageNextSteps"
                        : operation.value.action === "CREATE"
                          ? "assistant.planEditor.roleImageCreateNextSteps"
                          : "assistant.planEditor.roleImageUpdateNextSteps",
                    )
                  }}
                </p>
              </template>
              <AssistantRuntimeConfigurationPlanForm
                v-else-if="
                  [
                    'PREPARE_ASSISTANT_RUNTIME_CONFIGURATION',
                    'PREPARE_AGENT_RUNTIME_CONFIGURATION',
                  ].includes(operation.value.type)
                "
                :operation="operation"
                :disabled="!editable"
                @valid="assistantRuntimeValidity[operation.value.ref] = $event"
                @dirty="assistantRuntimeTouched = true"
                @parameter="
                  (key, value) =>
                    updateOperationParameter(operation, key, value)
                "
              />
              <template v-else-if="operation.value.type === 'CREATE_AGENT'">
                <AgentFormFields
                  in-plan
                  :name="fieldValue(operation, 'name')"
                  :purpose="fieldValue(operation, 'purpose')"
                  :role-description="fieldValue(operation, 'roleDescription')"
                  :initial-instructions="fieldValue(operation, 'instructions')"
                  :runtime-ref="fieldValue(operation, 'runtimeRef')"
                  :runtimes="readyRuntimes"
                  :runtime-problem="platform.problems.runtimes"
                  runtime-expanded
                  allow-default-runtime
                  :disabled="!editable"
                  @valid="agentFormValidity[operation.value.ref] = $event"
                  @update:name="
                    updateOperationParameter(operation, 'name', $event)
                  "
                  @update:purpose="
                    updateOperationParameter(operation, 'purpose', $event)
                  "
                  @update:role-description="
                    updateOperationParameter(
                      operation,
                      'roleDescription',
                      $event,
                    )
                  "
                  @update:initial-instructions="
                    updateOperationParameter(operation, 'instructions', $event)
                  "
                  @update:runtime-ref="
                    updateOperationParameter(operation, 'runtimeRef', $event)
                  "
                />
                <fieldset class="assistant-plan-friendly__capabilities">
                  <legend>
                    {{ $t("assistant.planEditor.agentCapabilities") }}
                  </legend>
                  <label v-for="key in initialCapabilities" :key="key">
                    <input
                      type="checkbox"
                      :name="`assistant-agent-capability-${index}-${key}`"
                      :checked="capabilityChecked(operation, key)"
                      :disabled="!editable"
                      @change="setCapability(operation, key, $event)"
                    />
                    {{
                      $t(
                        `assistant.planEditor.capabilities.${key.replaceAll(".", "_")}`,
                      )
                    }}
                  </label>
                </fieldset>
                <p class="assistant-plan-friendly__hint">
                  {{ $t("assistant.planEditor.agentNextSteps") }}
                </p>
              </template>
              <AgentProfileFields
                v-else-if="operation.value.type === 'UPDATE_AGENT'"
                :model-value="agentProfile(operation)"
                :disabled="!editable"
                @valid="agentProfileValidity[operation.value.ref] = $event"
                @update:model-value="updateAgentProfile(operation, $event)"
              />
              <template
                v-else-if="operation.value.type === 'CREATE_INSTRUCTION_DRAFT'"
              >
                <TaskMessageHelp
                  :source="fieldValue(operation, 'instructions')"
                  limit-kind="plan"
                  agent-draft
                  :disabled="!editable || !operationProjectRef(operation)"
                  @insert="
                    updateOperationParameter(operation, 'instructions', $event)
                  "
                />
                <TemplateSourceField
                  :model-value="fieldValue(operation, 'instructions')"
                  :label="
                    $t(
                      isProjectAssistantHelper(operation)
                        ? 'assistant.planEditor.helperInstructions'
                        : 'assistant.planEditor.agentInstructions',
                    )
                  "
                  :disabled="!editable || !operationProjectRef(operation)"
                  :target="
                    operationProjectRef(operation) &&
                    operation.value.target.ref &&
                    operation.value.expectedVersion
                      ? {
                          projectRef: operationProjectRef(operation)!,
                          targetKind: 'AGENT',
                          targetRef: operation.value.target.ref,
                          context: {
                            expectedAgentVersion:
                              operation.value.expectedVersion,
                          },
                        }
                      : undefined
                  "
                  @update:model-value="
                    updateOperationParameter(operation, 'instructions', $event)
                  "
                />
                <p class="assistant-plan-friendly__hint">
                  {{
                    $t(
                      isProjectAssistantHelper(operation)
                        ? plan.state === "APPLIED"
                          ? "assistant.planEditor.helperInstructionDraftPrepared"
                          : "assistant.planEditor.helperInstructionDraftNextSteps"
                        : "assistant.planEditor.instructionDraftNextSteps",
                    )
                  }}
                </p>
              </template>
              <template
                v-else-if="
                  operation.value.type ===
                  'UPDATE_SYSTEM_ASSISTANT_INSTRUCTIONS'
                "
              >
                <TemplateSourceField
                  :model-value="fieldValue(operation, 'instructions')"
                  :label="
                    $t('assistant.planEditor.systemAssistantInstructions')
                  "
                  :disabled="!editable"
                  @update:model-value="
                    updateOperationParameter(operation, 'instructions', $event)
                  "
                />
                <OwnerInstructionBudget
                  :bytes="
                    ownerInstructionBytes(fieldValue(operation, 'instructions'))
                  "
                />
                <p class="assistant-plan-friendly__hint">
                  {{
                    $t(
                      "assistant.planEditor.systemAssistantInstructionsBoundary",
                    )
                  }}
                </p>
              </template>
            </template>
            <details
              v-if="!isProjectFileOperation(operation.value.type)"
              v-show="grantOperationDetailsVisible(operation)"
              class="assistant-plan-friendly__snapshot"
            >
              <summary>
                {{ $t("assistant.planEditor.transitionDetails") }}
              </summary>
              <template v-if="capabilityPresentation(operation)">
                <h4>{{ $t("assistant.planEditor.operationTitle") }}</h4>
                <p>{{ operation.value.title }}</p>
                <h4>{{ $t("assistant.planEditor.parametersTitle") }}</h4>
                <SafeStructuredData
                  :value="snapshot(operation.parametersText)"
                  literal
                />
              </template>
              <h4>{{ $t("assistant.planEditor.before") }}</h4>
              <SafeStructuredData
                :value="snapshot(operation.beforeText)"
                literal
              />
              <h4>{{ $t("assistant.planEditor.afterDetails") }}</h4>
              <SafeStructuredData
                :value="snapshot(operation.afterText)"
                literal
              />
            </details>
          </div>

          <div
            v-if="allowRawOperationEdit(operation)"
            class="field field--code"
          >
            <span class="assistant-field-label">
              <span>{{ $t("assistant.planEditor.parameters") }}</span>
              <button
                class="icon-button"
                type="button"
                :aria-label="$t('assistant.planEditor.openFieldEditor')"
                :title="$t('assistant.planEditor.openFieldEditor')"
                @click.prevent="
                  editorTarget = { kind: 'PARAMETERS', operationIndex: index }
                "
              >
                <Maximize2 :size="15" aria-hidden="true" />
              </button>
            </span>
            <VoiceTextarea
              v-model="operation.parametersText"
              :name="`assistant-operation-parameters-${index}`"
              rows="4"
              spellcheck="false"
              :disabled="!editable"
              :aria-label="$t('assistant.planEditor.parameters')"
            />
          </div>
          <div
            v-if="allowRawOperationEdit(operation)"
            class="assistant-plan-transition"
          >
            <div class="field field--code">
              <span class="assistant-field-label">
                <span>{{ $t("assistant.planEditor.before") }}</span>
                <button
                  class="icon-button"
                  type="button"
                  :disabled="!editable"
                  :aria-label="$t('assistant.planEditor.openFieldEditor')"
                  :title="$t('assistant.planEditor.openFieldEditor')"
                  @click.prevent="
                    editorTarget = { kind: 'BEFORE', operationIndex: index }
                  "
                >
                  <Maximize2 :size="15" aria-hidden="true" />
                </button>
              </span>
              <VoiceTextarea
                v-model="operation.beforeText"
                :name="`assistant-operation-before-${index}`"
                rows="5"
                spellcheck="false"
                :disabled="!editable"
                :aria-label="$t('assistant.planEditor.before')"
              />
            </div>
            <div class="field field--code">
              <span class="assistant-field-label">
                <span>{{ $t("assistant.planEditor.after") }}</span>
                <button
                  class="icon-button"
                  type="button"
                  :aria-label="$t('assistant.planEditor.openFieldEditor')"
                  :title="$t('assistant.planEditor.openFieldEditor')"
                  @click.prevent="
                    editorTarget = { kind: 'AFTER', operationIndex: index }
                  "
                >
                  <Maximize2 :size="15" aria-hidden="true" />
                </button>
              </span>
              <VoiceTextarea
                v-model="operation.afterText"
                :name="`assistant-operation-after-${index}`"
                rows="4"
                spellcheck="false"
                :disabled="!editable"
                :aria-label="$t('assistant.planEditor.after')"
              />
            </div>
          </div>
          <p v-if="operation.value.unavailableReason" class="field-error">
            {{ operation.value.unavailableReason }}
          </p>
          <ul
            v-if="operation.value.validationProblems.length"
            class="assistant-validation-list"
          >
            <li
              v-for="validationProblem in operation.value.validationProblems"
              :key="validationProblem"
            >
              {{ validationProblemLabel(validationProblem) }}
            </li>
          </ul>
        </article>
      </div>
    </div>

    <footer class="assistant-plan-editor__footer">
      <p
        v-if="grantSnapshotConflict && canRequestChanges && editable"
        class="assistant-plan-editor__grant-conflict"
      >
        {{ $t("assistant.planEditor.grantRefreshHint") }}
      </p>
      <span>
        {{
          $t("assistant.planEditor.selected", {
            selected: selectedCount,
            total: operations.length,
          })
        }}
      </span>
      <div class="assistant-plan-editor__actions">
        <div class="assistant-plan-editor__secondary-actions">
          <button
            v-if="canRequestChanges && editable"
            class="button"
            type="button"
            :disabled="busy"
            @click="requestChanges"
          >
            {{
              $t(
                grantSnapshotConflict
                  ? "assistant.planEditor.grantRefreshPlan"
                  : launchRecipe
                    ? "assistant.launchedRun.adjust"
                    : "common.requestChanges",
              )
            }}
          </button>
          <button
            v-if="canReject"
            class="button button--danger"
            type="button"
            :disabled="busy"
            @click="emit('reject')"
          >
            <Trash2 :size="17" aria-hidden="true" />
            {{ $t("common.reject") }}
          </button>
          <button
            v-if="canSave"
            class="button"
            type="button"
            :disabled="busy"
            @click="save"
          >
            <Save :size="17" aria-hidden="true" />
            {{ $t("assistant.planEditor.saveRevision") }}
          </button>
        </div>
        <div
          v-if="(canRequestChanges && editable) || canReject || canSave"
          class="assistant-plan-editor__mobile-actions"
        >
          <DismissiblePopover
            v-model:open="footerActionsOpen"
            :ariaLabel="$t('common.actions')"
            placement="bottom-end"
            width="sm"
            block
          >
            <template #trigger="{ toggle, attrs }">
              <button
                v-bind="attrs"
                class="button"
                type="button"
                :disabled="busy"
                @click="toggle"
              >
                {{ $t("common.actions") }}
                <ChevronDown :size="16" aria-hidden="true" />
              </button>
            </template>
            <template #default="{ close }">
              <div class="assistant-plan-editor__action-menu">
                <button
                  v-if="canRequestChanges && editable"
                  class="button"
                  type="button"
                  :disabled="busy"
                  @click="
                    close();
                    requestChanges();
                  "
                >
                  {{
                    $t(
                      grantSnapshotConflict
                        ? "assistant.planEditor.grantRefreshPlan"
                        : launchRecipe
                          ? "assistant.launchedRun.adjust"
                          : "common.requestChanges",
                    )
                  }}
                </button>
                <button
                  v-if="canReject"
                  class="button button--danger"
                  type="button"
                  :disabled="busy"
                  @click="
                    close();
                    emit('reject');
                  "
                >
                  <Trash2 :size="17" aria-hidden="true" />
                  {{ $t("common.reject") }}
                </button>
                <button
                  v-if="canSave"
                  class="button"
                  type="button"
                  :disabled="busy"
                  @click="
                    close();
                    save();
                  "
                >
                  <Save :size="17" aria-hidden="true" />
                  {{ $t("assistant.planEditor.saveRevision") }}
                </button>
              </div>
            </template>
          </DismissiblePopover>
        </div>
        <div class="assistant-plan-editor__primary-actions">
          <button
            v-if="canValidate"
            class="button button--primary"
            type="button"
            :disabled="busy"
            @click="emit('validate')"
          >
            {{ $t("assistant.planEditor.validate") }}
          </button>
          <button
            v-if="canApply"
            class="button button--primary"
            type="button"
            :disabled="busy"
            @click="emit('apply')"
          >
            {{
              $t(
                launchRecipe
                  ? "assistant.launchedRun.confirm"
                  : "assistant.planEditor.apply",
              )
            }}
          </button>
        </div>
      </div>
    </footer>
    <AssistantCodeEditorModal
      v-if="editorTarget"
      :title="editorTitle"
      :model-value="editorValue"
      :language="editorLanguage"
      :object-required="editorLanguage === 'json'"
      :busy="busy || !editable"
      @close="editorTarget = undefined"
      @save="saveEditor"
    />
  </section>
</template>

<style scoped>
.assistant-plan-dockerfile :deep(.dockerfile-editor__viewport) {
  min-height: 240px;
}
.assistant-plan-dockerfile :deep(.cm-editor) {
  height: clamp(240px, 36dvh, 360px);
  min-height: 240px;
}
.assistant-plan-dockerfile :deep(.cm-scroller) {
  min-height: 0;
  overflow: auto;
}
@media (max-width: 640px) {
  .assistant-plan-dockerfile :deep(.cm-editor) {
    height: clamp(240px, 36dvh, 300px);
  }
}
.assistant-plan-editor {
  display: grid;
  grid-template-rows: auto minmax(0, 1fr) auto;
  height: 100%;
  min-height: 0;
}
.assistant-plan-editor__header,
.assistant-plan-editor__footer {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 14px 16px;
  border-bottom: 1px solid var(--border);
}
.assistant-plan-editor__header > div {
  flex: 1;
  min-width: 0;
}
.assistant-plan-editor__header h2,
.assistant-plan-editor__header p {
  margin: 0;
}
.assistant-plan-editor__header p,
.assistant-plan-editor__footer > span {
  color: var(--muted);
  font-size: 0.82rem;
}
.assistant-plan-editor__body {
  min-height: 0;
  overflow: auto;
  padding: 16px;
}
.assistant-plan-details-toggle {
  margin-bottom: 10px;
  font-size: 0.8rem;
}
.assistant-field-label {
  display: flex;
  min-height: 32px;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.assistant-field-label .icon-button {
  width: 30px;
  height: 30px;
}
.assistant-plan-notice,
.assistant-plan-receipt {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 14px;
  padding: 10px 12px;
  border: 1px solid var(--accent);
  border-radius: 8px;
  background: var(--accent-soft);
}
.assistant-plan-receipt p {
  margin: 0;
}
.assistant-plan-conflict {
  margin-bottom: 14px;
  padding: 12px;
  border: 1px solid var(--warning);
  border-radius: 8px;
  background: var(--warning-soft);
}
.assistant-plan-conflict header {
  display: flex;
  gap: 10px;
}
.assistant-plan-conflict h3,
.assistant-plan-conflict p {
  margin: 0;
}
.assistant-plan-conflict dl {
  display: grid;
  gap: 8px;
  margin-bottom: 0;
}
.assistant-plan-conflict dd {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  gap: 4px 12px;
  margin: 0;
}
.assistant-plan-operations {
  display: grid;
  gap: 12px;
  margin-top: 14px;
}
.assistant-plan-editor__grant-context {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 12px;
  margin: 12px 0 0;
  min-width: 0;
  overflow-wrap: anywhere;
  font-size: 0.85rem;
}
.assistant-plan-operations--grant-batch {
  max-height: 480px;
  overflow-y: auto;
  min-width: 0;
}
.assistant-plan-operations--grant-batch > .assistant-plan-operation {
  padding: 8px;
  gap: 6px;
}
.assistant-plan-editor__grant-conflict {
  flex-basis: 100%;
  margin: 0;
}
.assistant-plan-operation {
  display: grid;
  gap: 12px;
  padding: 14px;
  border: 1px solid var(--border);
  border-left: 4px solid var(--accent);
  border-radius: 8px;
  background: var(--surface);
}
.assistant-plan-operation--delete {
  border-left-color: var(--danger);
}
.assistant-plan-operation--update {
  border-left-color: var(--warning);
}
.assistant-plan-operation--compact-grant {
  grid-template-columns: 24px minmax(0, 1fr) 28px;
  align-items: start;
}
.assistant-plan-operation.assistant-plan-operation--compact-grant > header {
  display: contents;
}
.assistant-plan-operation--compact-grant .assistant-plan-operation__select {
  grid-column: 1;
  grid-row: 1;
  min-height: 32px;
}
.assistant-plan-operation--compact-grant .assistant-plan-operation__number {
  grid-column: 3;
  grid-row: 1;
  line-height: 32px;
}
.assistant-plan-operation--compact-grant > .assistant-plan-friendly {
  grid-column: 2;
  grid-row: 1;
  gap: 0;
  min-width: 0;
}
.assistant-plan-operation--compact-grant > .field-error,
.assistant-plan-operation--compact-grant > .assistant-validation-list {
  grid-column: 2 / -1;
}
.assistant-plan-operation > header,
.assistant-plan-operation__select,
.assistant-plan-editor__footer,
.assistant-plan-editor__footer > div {
  display: flex;
  align-items: center;
  gap: 8px;
}
.assistant-plan-operation > header {
  justify-content: space-between;
}
.assistant-plan-operation__title {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
  font-weight: 600;
  line-height: 1.35;
}
.assistant-capability-presentation {
  display: grid;
  gap: 6px;
  min-width: 0;
}
.assistant-capability-presentation p {
  margin: 0;
  overflow-wrap: anywhere;
}
.assistant-capability-presentation__summary {
  white-space: pre-wrap;
}
.assistant-operation-kind {
  display: inline-flex;
  align-items: baseline;
  gap: 6px;
  font-weight: 700;
}
.assistant-plan-operation__number {
  color: var(--subtle);
  font-size: 0.78rem;
}
.assistant-plan-operation__identity {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 8px;
  margin: 0;
  padding: 9px 10px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--panel);
}
.assistant-plan-operation__identity dt,
.assistant-plan-operation__identity dd {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: 0.75rem;
}
.assistant-plan-operation__identity dt {
  color: var(--subtle);
}
.assistant-plan-operation__identity dd {
  margin: 3px 0 0;
}
.assistant-plan-target {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
  margin: 0;
  padding: 10px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--panel);
}
.assistant-plan-target legend {
  padding-inline: 4px;
  color: var(--muted);
  font-size: 0.82rem;
}
.assistant-plan-target__summary {
  display: grid;
  grid-column: 1 / -1;
  grid-template-columns: auto minmax(0, 1fr) auto;
  align-items: center;
  gap: 8px 12px;
  min-width: 0;
  padding: 10px 12px;
  border: 1px solid var(--border-strong);
  border-radius: 6px;
  background: var(--surface);
}
.assistant-plan-target__summary strong {
  min-width: 0;
  overflow-wrap: anywhere;
}
.assistant-plan-target__summary small {
  color: var(--muted);
  font-family: var(--font-mono);
  font-size: 0.72rem;
}
.assistant-plan-target__action {
  padding: 3px 7px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--accent);
  font-size: 0.75rem;
  font-weight: 700;
  white-space: nowrap;
}
.assistant-plan-friendly {
  display: grid;
  gap: 12px;
  padding: 14px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--panel);
}
.assistant-plan-friendly__hint {
  margin: 0;
  color: var(--muted);
  font-size: 0.83rem;
}
.assistant-project-file-form {
  display: grid;
  grid-template-columns: minmax(0, 2fr) minmax(12rem, 1fr);
  gap: 12px;
}
.assistant-project-file-form__content,
.assistant-project-file-form > .project-file-comparison,
.assistant-project-file-form > p {
  grid-column: 1 / -1;
}
.assistant-project-file-form__content textarea {
  min-height: 10rem;
  resize: vertical;
  font-family: var(--font-mono);
  line-height: 1.5;
  tab-size: 2;
}
.assistant-project-file-form__content small {
  color: var(--muted);
  text-align: right;
}
.assistant-project-file-form input,
.assistant-project-file-form select,
.assistant-project-file-form .button {
  min-height: 32px;
}
@media (max-width: 720px), (pointer: coarse) {
  .assistant-project-file-form input,
  .assistant-project-file-form select,
  .assistant-project-file-form .button {
    min-height: 44px;
  }
}
.assistant-project-file-form__upload {
  padding: 14px;
  border: 1px dashed var(--border-strong);
  border-radius: 8px;
  background: var(--surface-subtle, var(--panel));
}
.assistant-project-file-form__upload input[type="file"] {
  width: 100%;
  padding: 10px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--surface);
}
.assistant-plan-friendly__secret-suggestions,
.assistant-plan-friendly__secret-suggestions article {
  display: grid;
  gap: 8px;
  min-width: 0;
}
.assistant-plan-friendly__secret-suggestions {
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: 8px;
}
.assistant-plan-friendly__secret-suggestions h4,
.assistant-plan-friendly__secret-suggestions p {
  margin: 0;
  overflow-wrap: anywhere;
}
.assistant-plan-friendly__secret-suggestions article {
  padding: 10px;
  border: 1px solid var(--border);
  border-radius: 6px;
}
.assistant-plan-friendly__secret-suggestions article .button {
  justify-self: start;
}
.assistant-plan-publication {
  display: grid;
  gap: 10px;
}
.assistant-plan-confirmation {
  display: grid;
  gap: 10px;
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
}
.assistant-plan-confirmation--warning {
  border-color: var(--warning);
  background: var(--warning-soft);
}
.assistant-plan-confirmation__heading {
  display: flex;
  gap: 8px;
  align-items: center;
}
.assistant-plan-confirmation__heading h3,
.assistant-plan-confirmation p,
.assistant-plan-publication p {
  margin: 0;
}
.assistant-plan-confirmation dl,
.assistant-plan-publication dl {
  display: grid;
  grid-template-columns: minmax(0, 11rem) minmax(0, 1fr);
  gap: 8px 14px;
  margin: 0;
}
.assistant-plan-confirmation dt,
.assistant-plan-publication dt {
  color: var(--muted);
}
.assistant-plan-confirmation dd,
.assistant-plan-publication dd {
  min-width: 0;
  margin: 0;
  overflow-wrap: anywhere;
}
.assistant-plan-friendly__capabilities {
  display: grid;
  gap: 8px;
  padding: 10px;
  border: 1px solid var(--border);
  border-radius: 6px;
}
.assistant-plan-friendly__capabilities legend {
  color: var(--muted);
  font-size: 0.83rem;
}
.assistant-plan-friendly__capabilities label {
  display: flex;
  align-items: center;
  gap: 8px;
}
.assistant-plan-friendly__snapshot {
  min-width: 0;
  padding: 10px;
  border: 1px solid var(--border);
  border-radius: 6px;
}
.assistant-plan-friendly__snapshot summary {
  cursor: pointer;
  font-weight: 600;
}
.assistant-plan-friendly__snapshot h4 {
  margin: 12px 0 6px;
}
.field--code :deep(textarea) {
  font-family: var(--font-mono);
  font-size: 0.78rem;
}
.assistant-plan-transition {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}
.assistant-validation-list,
.field-error {
  margin: 0;
  color: var(--danger);
}
.assistant-plan-validation {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 12px;
  border: 1px solid color-mix(in srgb, var(--danger) 35%, var(--border));
  border-radius: 8px;
  background: color-mix(in srgb, var(--danger) 7%, var(--surface));
  color: var(--danger);
}
.assistant-plan-validation h3 {
  margin: 0 0 6px;
  font-size: 0.92rem;
}
.assistant-plan-validation .assistant-validation-list {
  padding-left: 20px;
}
.assistant-plan-editor__footer {
  justify-content: space-between;
  flex-wrap: wrap;
  border-top: 1px solid var(--border);
  border-bottom: 0;
}
.assistant-plan-editor__secondary-actions,
.assistant-plan-editor__primary-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}
.assistant-plan-editor__mobile-actions {
  display: none;
}
.assistant-plan-editor__action-menu {
  display: grid;
  gap: 4px;
  padding: 6px;
}
.assistant-plan-editor__action-menu .button {
  justify-content: flex-start;
  min-height: 44px;
  white-space: normal;
  text-align: left;
}
@media (max-width: 600px) {
  .assistant-plan-editor__footer {
    align-items: stretch;
    flex-direction: column;
    gap: 6px;
    padding: 8px 12px;
  }
  .assistant-plan-editor__footer > .assistant-plan-editor__actions {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: 8px;
  }
  .assistant-plan-editor__secondary-actions {
    display: none;
  }
  .assistant-plan-editor__mobile-actions {
    display: block;
    min-width: 0;
  }
  .assistant-plan-editor__primary-actions {
    display: contents;
  }
  .assistant-plan-editor__actions .button {
    width: 100%;
    min-width: 0;
    min-height: 44px;
    padding: 6px 10px;
    white-space: normal;
  }
}
@media (max-width: 640px) {
  .assistant-plan-target {
    grid-template-columns: 1fr;
  }
  .assistant-plan-target__summary {
    grid-template-columns: 1fr;
  }
  .assistant-plan-target__action {
    width: fit-content;
  }
  .assistant-plan-operation__identity,
  .assistant-plan-transition {
    grid-template-columns: 1fr;
  }
}
.assistant-inline-recipe {
  container: recipe / inline-size;
  display: grid;
  min-width: 0;
  gap: 12px;
  margin-block: 12px;
}
.assistant-inline-recipe > header,
.assistant-inline-recipe > footer {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
.assistant-inline-recipe h3 {
  margin: 0;
  font-size: 1rem;
}
.assistant-inline-recipe > header svg {
  color: var(--accent);
}
.assistant-inline-recipe > header small {
  color: var(--muted);
}
.assistant-inline-recipe > footer {
  padding: 10px 12px;
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 8px;
}
.assistant-inline-recipe > footer .field {
  flex: 1 1 100%;
}
</style>
