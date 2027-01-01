import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { readFileSync } from "node:fs";
import {
  defineComponent,
  h,
  nextTick,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { afterEach, expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import type {
  Workflow,
  WorkflowInput,
} from "@/shared/api/generated/openapi/types.gen";
import { AppProblem } from "@/shared/api/problem";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));
vi.mock("vue-router", () => ({
  useRoute: () => ({
    params: { projectRef: "prj_fixture", workflowRef: "wfl_fixture" },
    query: {},
  }),
}));
vi.mock("@/shared/ui/unsaved-changes", () => ({ useUnsavedChanges: vi.fn() }));
vi.mock("@/features/platform/store", () => ({ usePlatformStore: () => store }));
vi.mock("@/features/agents/catalog/api", () => ({
  loadAgentCatalogPage: vi.fn(),
  loadAssignedAgent: (projectRef: string, ref: string) =>
    Promise.resolve({ ref, projectRef, name: "Исполнитель" }),
}));
vi.mock("@/features/agents/detail/TemplateSourceField.vue", () => ({
  default: defineComponent({ render: () => h("span") }),
}));
vi.mock("@/features/agents/detail/PromptTargetPreview.vue", () => ({
  default: defineComponent({ render: () => h("span") }),
}));
vi.mock("@/features/agents/detail/EffectiveCapabilityCatalog.vue", () => ({
  default: defineComponent({ render: () => h("span") }),
}));
import Component from "./WorkflowDetailPage.vue";
import { resolveConfirmation } from "@/shared/ui/confirmation";
import type { WorkflowEditorInput } from "@/features/platform/workflow-editor";

const workflow: Workflow = {
  ref: "wfl_fixture",
  version: 1,
  projectRef: "prj_fixture",
  name: "Процесс",
  purpose: "Проверка",
  coordinatorAgentRef: "agt_fixture",
  state: "DRAFT",
  launchReadiness: {
    allowedToSubmit: false,
    reason: "UNPUBLISHED",
    workflowVersion: 1,
    operationalState: "UNKNOWN",
    contextDigest: "a".repeat(64),
  },
  completionCriteria: "Исходный критерий",
  inputFields: [],
  steps: [
    {
      ref: "stage_fixture",
      position: 1,
      name: "Этап",
      purpose: "Задача",
      expectedResult: "Результат",
      agentRef: "agt_fixture",
      parallel: false,
      parallelGroup: 0,
      humanGate: false,
      timeoutSeconds: 600,
      gateDecisions: [],
      requiredCapabilityKeys: [],
    },
  ],
  cardSummary: {
    stageCount: 1,
    uniqueAgentCount: 1,
    parallelGroupCount: 0,
    hasHumanGate: false,
    activeRunCount: 0,
    pendingGateCount: 0,
  },
  validationMessages: [],
  updatedAt: "2026-10-07T00:00:00Z",
  nextActions: ["EDIT"],
};
const store = {
  workflows: { [workflow.ref]: workflow },
  loadWorkflow: vi.fn(() => Promise.resolve()),
  loadCapabilities: vi.fn(() => Promise.resolve()),
  changeWorkflow: vi.fn(() => Promise.resolve()),
  saveWorkflow: vi.fn(
    (projectRef: string, input: Required<WorkflowInput>, workflow: Workflow) =>
      Promise.resolve({
        projectRef,
        completionCriteria: input.completionCriteria,
        workflowRef: workflow.ref,
      }),
  ),
};
const disposers: Array<() => void> = [];
afterEach(() => {
  resolveConfirmation(false);
  disposers.splice(0).forEach((dispose) => dispose());
  store.workflows[workflow.ref] = workflow;
});
function mount() {
  let state!: {
    form: WorkflowEditorInput;
    changeReworkPolicy: (
      value: "" | "OWNER_APPROVED_UPSTREAM_V1",
    ) => Promise<void>;
    applyGateSettings: (step: WorkflowEditorInput["steps"][number]) => void;
    validStepText: Ref<boolean>;
    validCompletionText: Ref<boolean>;
    validDAG: Ref<boolean>;
    dirty: Ref<boolean>;
    needsFirstStep: Ref<boolean>;
    fileAccessHint: Ref<string | undefined>;
    publicationHint: Ref<string | undefined>;
    canLaunch: Ref<boolean>;
    problem: Ref<AppProblem | undefined>;
    load: (preserveDraft?: boolean) => Promise<void>;
    save: () => Promise<void>;
    command: (action: "VALIDATE" | "PUBLISH" | "ARCHIVE") => Promise<void>;
  };
  const renderer = createNoopRenderer();
  const app = renderer
    .createApp(
      defineComponent({
        setup(_, context) {
          state = (
            Component as unknown as {
              setup: (props: object, context: SetupContext) => typeof state;
            }
          ).setup({}, context);
          return () => null;
        },
      }),
    )
    .use(i18n);
  app.provide(ssrContextKey, {});
  app.mount({});
  disposers.push(() => app.unmount());
  return state;
}

it.each(["я", "🧭"])(
  "не отправляет save при 2001 Unicode-символе, сохраняя грязный текст (%s)",
  async (character) => {
    const state = mount();
    await vi.waitFor(() =>
      expect(state.form.completionCriteria).toBe(workflow.completionCriteria),
    );
    const value = character.repeat(2001);
    state.form.completionCriteria = value;
    await nextTick();
    expect(state.validCompletionText.value).toBe(false);
    expect(state.dirty.value).toBe(true);
    const before = JSON.stringify(state.form);
    await state.save();
    expect(store.saveWorkflow).not.toHaveBeenCalled();
    expect(JSON.stringify(state.form)).toBe(before);
    expect(state.form.completionCriteria).toBe(value);
    expect(state.dirty.value).toBe(true);
  },
);

it.each(["я", "🧭"])(
  "разрешает save ровно 2000 Unicode-символов без изменения текста (%s)",
  async (character) => {
    const state = mount();
    await vi.waitFor(() =>
      expect(state.form.completionCriteria).toBe(workflow.completionCriteria),
    );
    const value = character.repeat(2000);
    state.form.completionCriteria = value;
    await nextTick();
    expect(state.validCompletionText.value).toBe(true);
    await state.save();
    expect(store.saveWorkflow).toHaveBeenCalledTimes(1);
    expect(store.saveWorkflow.mock.calls[0]?.[0]).toBe(workflow.projectRef);
    expect(store.saveWorkflow.mock.calls[0]?.[2]).toEqual(workflow);
    // Снимок аргумента берётся в момент save, до последующего load формы.
    await expect(store.saveWorkflow.mock.results[0]?.value).resolves.toEqual({
      projectRef: workflow.projectRef,
      completionCriteria: value,
      workflowRef: workflow.ref,
    });
  },
);

it("не сохраняет серверный процесс без обязательных результатов этапа", async () => {
  const state = mount();
  await vi.waitFor(() =>
    expect(state.form.completionCriteria).toBe(workflow.completionCriteria),
  );
  state.form.executionMode = "SERVER_DAG_V1";
  await nextTick();
  expect(state.validDAG.value).toBe(false);
  const before = JSON.stringify(state.form);
  await state.save();
  expect(store.saveWorkflow).not.toHaveBeenCalled();
  expect(JSON.stringify(state.form)).toBe(before);
});

it("сохраняет название и назначение пустого черновика с его текущей версией", async () => {
  const empty = { ...workflow, steps: [], version: 3 };
  store.workflows[workflow.ref] = empty;
  const state = mount();
  await vi.waitFor(() => expect(state.form.name).toBe(empty.name));
  state.form.name = "Новое название";
  state.form.purpose = "Новое назначение";
  state.form.executionMode = "SERVER_DAG_V1";
  expect(state.validDAG.value).toBe(true);
  await state.save();
  expect(store.saveWorkflow).toHaveBeenCalledWith(
    empty.projectRef,
    expect.objectContaining({
      name: "Новое название",
      purpose: "Новое назначение",
      executionMode: "SERVER_DAG_V1",
      steps: [],
    }),
    empty,
  );
});

it("не проверяет пустой черновик и сохраняет независимую готовность опубликованной версии", async () => {
  const current: Workflow = {
    ...workflow,
    state: "PUBLISHED",
    publishedRevisionRef: "wfv_fixture",
    launchReadiness: {
      workflowVersion: workflow.version,
      revisionRef: "wfv_fixture",
      allowedToSubmit: true,
      reason: "READY",
      operationalState: "READY",
      contextDigest: "a".repeat(64),
    },
    draft: {
      ref: "wfd_fixture",
      version: 1,
      revision: 1,
      state: "DRAFT",
      coordinatorAgentRef: workflow.coordinatorAgentRef,
      steps: [],
      inputFields: [],
      validationMessages: [],
    },
    nextActions: ["EDIT", "VALIDATE"],
  };
  store.workflows[workflow.ref] = current;
  const state = mount();
  await vi.waitFor(() => expect(state.form.name).toBe(current.name));
  expect(state.needsFirstStep.value).toBe(true);
  expect(state.canLaunch.value).toBe(true);
  await state.command("VALIDATE");
  expect(store.changeWorkflow).not.toHaveBeenCalled();
});

it.each(["VALIDATE", "PUBLISH"] as const)(
  "останавливает %s при обязательном файле без права на выпуск результата",
  async (action) => {
    const current: Workflow = {
      ...workflow,
      executionMode: "SERVER_DAG_V1",
      nextActions: ["EDIT", action],
      steps: workflow.steps.map((step) => ({
        ...step,
        resultRequirements: [
          {
            kind: "ARTIFACT",
            key: "report",
            fileName: "report.md",
            mediaType: "text/markdown",
          },
        ],
      })),
    };
    store.workflows[workflow.ref] = current;
    const state = mount();
    await vi.waitFor(() => expect(state.form.steps).toHaveLength(1));
    expect(state.dirty.value).toBe(false);
    expect(state.fileAccessHint.value).toContain("Файлы и знания");
    expect(state.fileAccessHint.value).toContain("1");
    await state.command(action);
    expect(store.changeWorkflow).not.toHaveBeenCalled();
    const [step] = state.form.steps;
    if (!step) throw new Error("Missing file producer step");
    expect(step.requiredCapabilityKeys).toEqual([]);
    step.requiredCapabilityKeys.push("platform.artifact.manage");
    expect(state.fileAccessHint.value).toBeUndefined();
    await state.command(action);
    expect(store.changeWorkflow).not.toHaveBeenCalled();
  },
);

it("передаёт проверку сохранённого черновика с этапом владельцу процесса", async () => {
  const current: Workflow = { ...workflow, nextActions: ["EDIT", "VALIDATE"] };
  store.workflows[workflow.ref] = current;
  const state = mount();
  await vi.waitFor(() => expect(state.form.steps).toHaveLength(1));
  expect(state.needsFirstStep.value).toBe(false);
  await state.command("VALIDATE");
  expect(store.changeWorkflow).toHaveBeenCalledWith(current, "VALIDATE");
});

it("показывает неверное поле и сохраняет введённые данные для повторной попытки", async () => {
  const state = mount();
  await vi.waitFor(() => expect(state.form.name).toBe(workflow.name));
  state.form.name = "";
  state.form.purpose = "Текст остаётся в форме";
  await state.save();
  expect(state.problem.value?.code).toBe("WORKFLOW_NAME_INVALID");
  expect(store.saveWorkflow).not.toHaveBeenCalled();

  state.form.name = "Исправленное название";
  store.saveWorkflow.mockRejectedValueOnce(
    new AppProblem({
      status: 503,
      code: "UNAVAILABLE",
      retryable: true,
      kind: "unavailable",
    }),
  );
  await state.save();
  expect(state.problem.value?.code).toBe("UNAVAILABLE");
  expect(state.form.purpose).toBe("Текст остаётся в форме");
  expect(state.form.name).toBe("Исправленное название");
  expect(state.dirty.value).toBe(true);
  await state.save();
  expect(store.saveWorkflow).toHaveBeenCalledTimes(2);
  expect(state.problem.value).toBeUndefined();
});

it("связывает кнопку сохранения с ограничениями текста и графа", () => {
  const source = readFileSync(
    new URL("./WorkflowDetailPage.vue", import.meta.url),
    "utf8",
  );
  expect(source).toMatch(
    /:disabled="\s*busy \|\| !validStepText \|\| !validCompletionText \|\| !validDAG\s*"/,
  );
});

it("обновляет опубликованный снимок возможностей и сохраняет локальный черновик", async () => {
  const state = mount();
  await vi.waitFor(() => expect(state.form.name).toBe(workflow.name));
  state.form.purpose = "Локальный черновик";
  store.loadWorkflow.mockImplementationOnce(() => {
    store.workflows[workflow.ref] = {
      ...workflow,
      state: "PUBLISHED",
      publishedRevisionRef: "revision_new",
      purpose: "Другая опубликованная задача",
    };
    return Promise.resolve();
  });

  await state.load(true);

  expect(store.loadWorkflow).toHaveBeenLastCalledWith(workflow.ref);
  expect(store.workflows[workflow.ref]?.publishedRevisionRef).toBe(
    "revision_new",
  );
  expect(state.form.purpose).toBe("Локальный черновик");
  expect(state.dirty.value).toBe(true);
});

it("не применяет rework policy к изменившемуся режиму после подтверждения", async () => {
  const state = mount();
  await vi.waitFor(() =>
    expect(state.form.completionCriteria).toBe(workflow.completionCriteria),
  );
  state.form.executionMode = "SERVER_DAG_V1";
  await nextTick();
  const pending = state.changeReworkPolicy("OWNER_APPROVED_UPSTREAM_V1");
  state.form.executionMode = "MANAGER_DRIVEN";
  resolveConfirmation(true);
  await pending;
  expect(state.form.reworkPolicy).toBe("");
  state.form.executionMode = "SERVER_DAG_V1";
  await nextTick();
  const accepted = state.changeReworkPolicy("OWNER_APPROVED_UPSTREAM_V1");
  resolveConfirmation(true);
  await accepted;
  expect(state.form.reworkPolicy).toBe("OWNER_APPROVED_UPSTREAM_V1");
});

it("показывает решения сразу и не сохраняет согласование с пустым выбором", async () => {
  const state = mount();
  await state.load();
  const step = state.form.steps[0];
  if (!step) throw new Error("Missing workflow step fixture");
  step.humanGate = true;
  step.gateDecisions = [];
  state.applyGateSettings(step);
  expect(step.gateDecisions).toEqual(["APPROVE", "REJECT", "REQUEST_CHANGES"]);
  step.gateDecisions = ["REJECT"];
  state.applyGateSettings(step);
  expect(step.gateDecisions).toEqual(["REJECT"]);
  step.gateDecisions = [];
  expect(state.validStepText.value).toBe(false);
  store.saveWorkflow.mockClear();
  await state.save();
  expect(store.saveWorkflow).not.toHaveBeenCalled();
});

it.each(["VALIDATE", "PUBLISH"] as const)(
  "показывает номер этапа и блокирует %s черновика с проверкой слияния",
  async (action) => {
    const first = workflow.steps[0];
    if (!first) throw new Error("Missing step fixture");
    const repository = "owner/repo";
    const current: Workflow = {
      ...workflow,
      executionMode: "SERVER_DAG_V1",
      reworkPolicy: "OWNER_APPROVED_UPSTREAM_V1",
      nextActions: ["EDIT", action],
      steps: [
        {
          ...first,
          ref: "author",
          dependsOn: [],
          resultRequirements: [{ key: "pr", kind: "PULL_REQUEST", repository }],
        },
        {
          ...first,
          ref: "merge",
          position: 2,
          agentRef: "agt_merge",
          dependsOn: ["author"],
          resultRequirements: [
            {
              key: "merge",
              kind: "INTEGRATION_RECEIPT",
              repository,
              operation: "github.pull_request.merge",
              subjectStepKey: "author",
            },
          ],
        },
        {
          ...first,
          ref: "review",
          position: 3,
          agentRef: "agt_reviewer",
          dependsOn: ["author", "merge"],
          resultRequirements: [
            { key: "review", kind: "REVIEW", subjectStepKey: "merge" },
          ],
        },
      ],
    };
    store.workflows[workflow.ref] = current;
    const state = mount();
    await vi.waitFor(() => expect(state.form.steps).toHaveLength(3));
    expect(state.dirty.value).toBe(false);
    expect(state.publicationHint.value).toContain("этапах 3");
    expect(state.publicationHint.value).toContain("исходным PR");
    expect(state.validDAG.value).toBe(false);
    store.changeWorkflow.mockClear();
    await state.command(action);
    expect(store.changeWorkflow).not.toHaveBeenCalled();
    const requirement = state.form.steps[2]?.resultRequirements?.[0];
    if (!requirement) throw new Error("Missing review fixture");
    requirement.subjectStepKey = "author";
    expect(state.validDAG.value).toBe(true);
    expect(state.publicationHint.value).toBeUndefined();
  },
);
