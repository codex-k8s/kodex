import { renderToString } from "@vue/server-renderer";
import { createSSRApp } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { describe, expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import type {
  OwnerGate,
  RunGraph,
} from "@/shared/api/generated/openapi/types.gen";
import {
  runActivityFixture,
  runActivityNodeFixture,
} from "@/test-utils/run-activity-fixture";
import RunProgress from "./RunProgress.vue";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));
const run = runActivityFixture({ activitySummary: "", lastEventSequence: 3 });
run.target.type = "WORKFLOW";
run.gateRefs = ["gat_example"];
const node = runActivityNodeFixture(run.ref);
const gate: OwnerGate = {
  ref: "gat_example",
  organizationRef: "org_example",
  scopeKind: "PROJECT",
  version: 2,
  runRef: run.ref,
  projectRef: run.projectRef,
  nodeRef: node.ref,
  title: "Передача результата",
  contextSummary: "",
  consequencesSummary: "",
  requestedBy: run.initiator,
  state: "CHANGES_REQUESTED",
  decisionComment: "Сверить новую редакцию",
  allowedDecisions: [],
  decisionConsequences: [],
  nextActions: [],
  openedAt: run.createdAt,
  decidedAt: "2026-08-28T08:01:00Z",
};
const headSha = "b".repeat(40);
const digest = "a".repeat(64);
const imageDigest = "sha256:" + "c".repeat(64);
const graph: RunGraph = {
  runRef: run.ref,
  sequence: 1,
  revision: 1,
  edges: [],
  nodes: [
    {
      ...node,
      workflowResults: [
        {
          attempt: 1,
          runRef: run.ref,
          effectiveState: "HISTORICAL",
          accepted: false,
          reason: "CHANGES_REQUIRED",
          results: [],
          evidence: [
            {
              key: "review",
              kind: "REVIEW",
              receiptRef: "erc_review",
              digest,
              verdict: "CHANGES_REQUIRED",
              headSha,
            },
          ],
        },
        {
          attempt: 2,
          runRef: "run_fixed",
          effectiveState: "CURRENT",
          accepted: true,
          reason: "",
          results: [
            {
              key: "deploy",
              kind: "DEPLOYMENT",
              digest,
              imageDigest,
              healthOk: true,
            },
          ],
        },
      ],
    },
  ],
};
async function render(
  locale: "ru" | "en",
  gates: OwnerGate[],
  expanded = true,
  snapshot = graph,
) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/decisions", component: RunProgress }],
  });
  const previous = i18n.global.locale.value;
  i18n.global.locale.value = locale;
  try {
    return await renderToString(
      createSSRApp(RunProgress, {
        run,
        graph: snapshot,
        gates,
        gateLabel: (item: OwnerGate) => item.title,
        returnGate: "",
        artifacts: [],
        events: {},
        expanded,
      })
        .use(router)
        .use(i18n),
    );
  } finally {
    i18n.global.locale.value = previous;
  }
}
describe("Обзор этапов и решений", () => {
  it.each([
    [
      "ru",
      "Этапы и решения",
      "Нужны изменения",
      "Образ поставки",
      "Принято этапов — 1",
    ],
    [
      "en",
      "Stages and decisions",
      "Changes required",
      "Release image",
      "Accepted stages — 1",
    ],
  ] as const)(
    "связывает замечание с его версией и отделяет новую поставку (%s)",
    async (locale, title, rework, release, count) => {
      const html = await render(locale, [gate]);
      for (const text of [
        title,
        rework,
        release,
        count,
        headSha,
        imageDigest,
        "erc_review",
        gate.decisionComment ?? "Не указан",
        "/decisions?projectRef=prj_example&amp;gateRef=gat_example",
      ])
        expect(html).toContain(text);
      expect(html.indexOf(headSha)).toBeLessThan(html.indexOf(imageDigest));
    },
  );
  it("убирает подробности после сворачивания, отзыва доступа или смены области", async () => {
    for (const html of [
      await render("ru", [gate], false),
      await render("ru", []),
      await render("ru", [
        { ...gate, runRef: "run_other" },
        { ...gate, projectRef: "prj_other" },
        { ...gate, ref: "gat_other" },
        { ...gate, state: "OPEN" },
      ]),
    ]) {
      expect(html).not.toContain(gate.title);
      expect(html).not.toContain(gate.decisionComment);
      expect(html).not.toContain("/decisions");
    }
  });
});

it.each([
  ["ru", "Попытка этапа 2", "Предыдущие этапы"],
  ["en", "Stage attempt 2", "Previous stages"],
] as const)(
  "показывает номер повторной попытки этапа из графа процесса (%s)",
  async (locale, label, previous) => {
    const author = {
      ...node,
      ref: "nod_author",
      runRef: "run_author",
      displayName: "Автор",
      attempt: 1,
    };
    const retry = { ...author, ref: "nod_retry", runRef: "run_retry" };
    const snapshot: RunGraph = {
      ...graph,
      nodes: [author, retry],
      edges: [
        {
          type: "RETRY_OF",
          ref: "edg_retry",
          runRef: graph.runRef,
          sourceNodeRef: author.ref,
          targetNodeRef: retry.ref,
          label: "",
          serverWorkflowRetry: {
            originNodeRef: author.ref,
            workflowVersionRef: "wfv_version",
            workflowVersionDigest: digest,
            stepKey: "step-1",
            previousBusinessAttempt: 1,
            businessAttempt: 2,
          },
        },
      ],
    };
    const html = await render(locale, [], true, snapshot);
    expect(html).toContain(label);
    expect(html).not.toContain(previous);
    expect(
      await render(locale, [], true, { ...snapshot, edges: [] }),
    ).not.toContain(label);
  },
);

it("объясняет отказ в приёмке и показывает переход к ходу работы конкретной попытки", async () => {
  const snapshot: RunGraph = {
    ...graph,
    nodes: [
      {
        ...node,
        state: "SUCCEEDED",
        progressSummary:
          'Готово.\n\n{"schema":"kodex.workflow-result.v1","results":[{"key":"report","source":{"kind":"CURRENT_COMPLETION"}}]}',
        workflowResults: [
          {
            attempt: 1,
            runRef: node.runRef,
            accepted: false,
            reason: "RESULT_INVALID",
            results: [],
          },
        ],
      },
    ],
  };
  const html = await render("ru", [], true, snapshot);
  expect(html).toContain("Обязательные результаты не приняты");
  expect(html).toContain(
    "Ответ должен содержать один JSON-объект по форме этапа без пояснений вокруг него.",
  );
  expect(html).toContain("Ход работы · " + node.displayName);
  expect(html).not.toContain("CURRENT_COMPLETION");
  expect(await render("en", [], true, snapshot)).toContain(
    "The response must contain one JSON object in the format required by this stage, with no surrounding text.",
  );
});
