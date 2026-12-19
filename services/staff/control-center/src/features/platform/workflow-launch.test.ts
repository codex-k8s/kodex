import { renderToString } from "@vue/server-renderer";
import { createSSRApp } from "vue";
import { describe, expect, it, vi } from "vitest";
import type { Workflow } from "@/shared/api/generated/openapi/types.gen";
vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));
import { i18n } from "@/app/i18n";
import WorkflowCard from "@/features/workflows/catalog/WorkflowCard.vue";
import { workflowLaunchReadiness, showWorkflowLaunch } from "./workflow-launch";
const workflow: Workflow = {
  ref: "workflow",
  version: 4,
  projectRef: "project",
  name: "Процесс",
  purpose: "Проверка",
  state: "PUBLISHED",
  cardSummary: {
    stageCount: 0,
    uniqueAgentCount: 0,
    parallelGroupCount: 0,
    hasHumanGate: false,
    activeRunCount: 0,
    pendingGateCount: 0,
  },
  publishedRevisionRef: "revision",
  inputFields: [],
  steps: [],
  validationMessages: [],
  updatedAt: "2026-09-06T00:00:00Z",
  nextActions: [],
  launchReadiness: {
    workflowVersion: 4,
    revisionRef: "revision",
    contextDigest: "a".repeat(64),
    reason: "READY",
    allowedToSubmit: true,
    operationalState: "UNKNOWN",
  },
};
describe("Workflow launch admission", () => {
  it.each(["UNKNOWN", "BLOCKED"] as const)(
    "не запрещает разрешённую отправку при operational %s",
    (operationalState) => {
      expect(
        workflowLaunchReadiness({
          ...workflow,
          launchReadiness: { ...workflow.launchReadiness, operationalState },
        })?.allowedToSubmit,
      ).toBe(true);
    },
  );
  it("показывает UNPUBLISHED после сохранения Draft, несмотря на published body", () => {
    expect(
      workflowLaunchReadiness({
        ...workflow,
        state: "DRAFT",
        launchReadiness: {
          ...workflow.launchReadiness,
          reason: "UNPUBLISHED",
          allowedToSubmit: false,
        },
      })?.reason,
    ).toBe("UNPUBLISHED");
  });
  it("не принимает старую проверку версии", () => {
    expect(
      workflowLaunchReadiness({ ...workflow, version: 5 }),
    ).toBeUndefined();
  });
  it("не разрешает DRAFT по противоречивой проекции", () => {
    expect(
      workflowLaunchReadiness({ ...workflow, state: "DRAFT" }),
    ).toBeUndefined();
  });
});

it.each([
  "PERMISSION_REQUIRED",
  "UNPUBLISHED",
  "DEPENDENCY_UNAVAILABLE",
  "READY",
] as const)("видимость запуска в карточке при %s", async (reason) => {
  const item = {
    ...workflow,
    launchReadiness: {
      ...workflow.launchReadiness,
      reason,
      allowedToSubmit: reason === "READY",
    },
  };
  const app = createSSRApp(WorkflowCard, { workflow: item }).use(i18n);
  app.component("RouterLink", { template: "<a><slot /></a>" });
  const html = await renderToString(app);
  const label = i18n.global.t("common.launch");
  expect(html.includes('aria-label="' + label + '"')).toBe(
    reason !== "PERMISSION_REQUIRED",
  );
  expect(html.includes("disabled")).toBe(
    reason === "UNPUBLISHED" || reason === "DEPENDENCY_UNAVAILABLE",
  );
});
it("не показывает запуск по противоречивой или устаревшей проверке", () => {
  expect(showWorkflowLaunch({ ...workflow, version: 5 })).toBe(false);
  expect(
    showWorkflowLaunch({
      ...workflow,
      launchReadiness: {
        ...workflow.launchReadiness,
        reason: "PERMISSION_REQUIRED",
      },
    }),
  ).toBe(false);
});
