import { beforeEach, describe, expect, it, vi } from "vitest";

import {
  inlineLaunchRecipe,
  launchWorkflowPublication,
  readLaunchRecipeDetails,
} from "./launch-recipe";

import type {
  AssistantPlan,
  AssistantTurn,
} from "@/shared/api/generated/openapi/types.gen";

const api = vi.hoisted(() => ({
  getAgent: vi.fn(),
  getProject: vi.fn(),
  readAttachmentSet: vi.fn(),
}));
vi.mock("@/shared/api/generated/openapi/sdk.gen", () => api);
vi.mock("@/shared/api/attachment-sets", () => ({
  readAttachmentSet: api.readAttachmentSet,
}));
vi.mock("@/shared/api/client", () => ({
  requestSignal: (signal: AbortSignal) => signal,
}));

const scope = {
  projectRef: "prj_fixture",
  targetType: "WORKFLOW" as const,
  coordinatorRef: "agent_fixture",
  attachmentSetRef: "attach_fixture",
};
const attachmentSet = {
  ref: scope.attachmentSetRef,
  projectRef: scope.projectRef,
  purpose: "WORKFLOW_INPUT",
  state: "FINALIZED",
  itemCount: 2,
  items: [
    { displayName: "result.md", position: 2 },
    { displayName: "task.md", position: 1 },
  ],
};

function response<T>(data: T) {
  return { data, response: new Response(null, { status: 200 }) };
}

beforeEach(() => {
  vi.resetAllMocks();
  api.getProject.mockResolvedValue(
    response({ ref: scope.projectRef, name: "Проект" }),
  );
  api.getAgent.mockResolvedValue(
    response({
      ref: scope.coordinatorRef,
      projectRef: scope.projectRef,
      name: "Координатор",
    }),
  );
  api.readAttachmentSet.mockResolvedValue(attachmentSet);
});

describe("Резюме рецепта запуска", () => {
  it("допускает только закреплённые поля и координатора текущей публикации", () => {
    const workflow = {
      publishedRevisionRef: "rev_published",
      revisionRef: "rev_published",
      coordinatorAgentRef: scope.coordinatorRef,
    };
    const publication = (changes: Partial<typeof workflow> = {}) =>
      launchWorkflowPublication(
        { ...workflow, ...changes },
        "rev_published",
        scope.coordinatorRef,
      );
    expect(publication()).toBe("CURRENT");
    expect(publication({ publishedRevisionRef: "rev_new" })).toBe("STALE");
    expect(publication({ revisionRef: "rev_draft" })).toBe("STALE");
    expect(publication({ coordinatorAgentRef: "agent_new" })).toBe("STALE");
    expect(launchWorkflowPublication(workflow, "", scope.coordinatorRef)).toBe(
      "UNPINNED",
    );
    expect(
      launchWorkflowPublication(
        undefined,
        "rev_published",
        scope.coordinatorRef,
      ),
    ).toBe("PENDING");
  });
  it("читает точного координатора и сохраняет порядок закреплённых файлов", async () => {
    const signal = new AbortController().signal;
    const details = await readLaunchRecipeDetails(scope, signal);
    expect(api.getAgent).toHaveBeenCalledWith({
      path: { agentRef: scope.coordinatorRef },
      signal,
    });
    expect(api.readAttachmentSet).toHaveBeenCalledWith(
      scope.attachmentSetRef,
      signal,
    );
    expect(details).toMatchObject({
      projectName: "Проект",
      coordinatorName: "Координатор",
      files: [{ displayName: "task.md" }, { displayName: "result.md" }],
    });
  });

  it.each([
    { projectRef: "prj_foreign" },
    { purpose: "ASSISTANT_MESSAGE" },
    { ref: "attach_foreign" },
    { state: "DRAFT" },
    { itemCount: 3 },
  ])("отклоняет чужой или незавершённый набор %j", async (invalid) => {
    api.readAttachmentSet.mockResolvedValue({ ...attachmentSet, ...invalid });
    const details = await readLaunchRecipeDetails(
      scope,
      new AbortController().signal,
    );
    expect(details.files).toBeUndefined();
    expect(details.projectName).toBe("Проект");
  });

  it("не отображает имя координатора чужого проекта и отменяет устаревший результат", async () => {
    api.getAgent.mockResolvedValue(
      response({
        ref: scope.coordinatorRef,
        projectRef: "prj_foreign",
        name: "Другой координатор",
      }),
    );
    const controller = new AbortController();
    expect(
      (await readLaunchRecipeDetails(scope, controller.signal)).coordinatorName,
    ).toBeUndefined();
    const pending = readLaunchRecipeDetails(scope, controller.signal);
    controller.abort();
    await expect(pending).rejects.toHaveProperty("name", "AbortError");
  });
});

describe("Выбор рецепта в переписке", () => {
  const plan: AssistantPlan = {
    ref: "plan_fixture",
    version: 3,
    revision: 2,
    state: "DRAFT",
    projectRef: scope.projectRef,
    conversationRef: "conversation_fixture",
    applied: false,
    auditSummary: "Запуск",
    validationProblems: [],
    nextActions: ["EDIT"],
    contentDigest: "a".repeat(64),
    operations: [
      {
        ref: "operation_fixture",
        type: "LAUNCH_RUN",
        action: "EXECUTE",
        title: "Запуск",
        summary: "Задача",
        selected: true,
        permitted: true,
        validationProblems: [],
        target: { kind: "WORKFLOW", name: "Процесс" },
        parameters: {},
        before: {},
        after: {},
      },
    ],
  };
  const turn: AssistantTurn = {
    ref: "turn_fixture",
    sequence: 1,
    role: "ASSISTANT",
    source: { origin: "ORDINARY" },
    content: "Проверьте рецепт",
    state: "COMPLETED",
    createdAt: "2026-12-10T00:00:00Z",
    plan,
  };
  const conversation = {
    ref: plan.conversationRef,
    projectRef: plan.projectRef,
    state: "ACTIVE" as const,
    turns: [turn],
  };
  it("оставляет действия только у последнего предложения", () => {
    expect(inlineLaunchRecipe(conversation)).toBe(plan);
    expect(
      inlineLaunchRecipe({ ...conversation, state: "ARCHIVED" }),
    ).toBeUndefined();
    expect(
      inlineLaunchRecipe({ ...conversation, projectRef: "prj_foreign" }),
    ).toBeUndefined();
    expect(
      inlineLaunchRecipe({ ...conversation, ref: "other_conversation" }),
    ).toBeUndefined();
  });
  it.each<Partial<AssistantPlan>>([
    { state: "REJECTED" },
    { state: "APPLIED" },
    { applied: true },
    { operations: [...plan.operations, ...plan.operations] },
    {
      operations: plan.operations.map((operation) => ({
        ...operation,
        permitted: false,
      })),
    },
    {
      operations: plan.operations.map((operation) => ({
        ...operation,
        selected: false,
      })),
    },
    {
      operations: plan.operations.map((operation) => ({
        ...operation,
        type: "CREATE_AGENT",
      })),
    },
  ])("не открывает прошлый рецепт вместо последнего варианта %j", (update) => {
    const next = {
      ...turn,
      ref: "turn_next",
      sequence: 2,
      plan: { ...plan, ...update, ref: "plan_next" },
    };
    expect(
      inlineLaunchRecipe({ ...conversation, turns: [turn, next] }),
    ).toBeUndefined();
  });
});
