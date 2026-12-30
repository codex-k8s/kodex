import { renderToString } from "@vue/server-renderer";
import { createSSRApp, h } from "vue";
import { expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import type { RunEvent } from "@/shared/api/generated/openapi/types.gen";
import { runActivityFixture } from "@/test-utils/run-activity-fixture";
import ModelCostEstimates from "./ModelCostEstimates.vue";
import { buildRunTranscriptItems } from "./run-activity";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

const run = runActivityFixture({ activitySummary: "", lastEventSequence: 4 });
const execution = {
  runRef: run.ref,
  sessionRef: run.sessionRef,
  nodeRef: "nod_agent",
  turnRef: "trn_example",
  turnNumber: 1,
  attempt: 1,
};
const answer: RunEvent = {
  ref: "evt_final",
  runRef: run.ref,
  nodeRef: execution.nodeRef,
  execution,
  sequence: 3,
  type: "TURN_PROGRESS",
  messageKind: "FINAL_MESSAGE",
  message: {
    source: { origin: "ORDINARY" },
    ref: "msg_final",
    phase: "FINAL",
    revision: 1,
    text: "Полный ответ",
  },
  summary: "Итог",
  occurredAt: "2026-12-30T00:00:00Z",
  graphRevision: 1,
  run,
};
const receipt: RunEvent = {
  ...answer,
  ref: "evt_completed",
  sequence: 4,
  type: "TURN_COMPLETED",
  runState: "SUCCEEDED",
  nodeState: "SUCCEEDED",
  message: undefined,
  modelCostEstimate: {
    state: "ESTIMATED",
    measurementRef: "usage_example01",
    amount: "0.00036",
    currency: "USD",
  },
  occurredAt: "2026-12-30T00:00:17Z",
};

it("сохраняет сумму и неизвестную оценку после свёртки двух итогов без дублей", async () => {
  const next = { ...execution, turnNumber: 2, turnRef: "trn_second" };
  const unknown: RunEvent = {
    ...receipt,
    ref: "evt_unknown",
    execution: next,
    sequence: 7,
    occurredAt: "2026-12-30T00:02:42Z",
    modelCostEstimate: { state: "UNKNOWN", measurementRef: "usage_example02" },
  };
  const items = buildRunTranscriptItems([
    unknown,
    receipt,
    answer,
    receipt,
    {
      ...answer,
      ref: "evt_second",
      execution: next,
      sequence: 6,
      occurredAt: "2026-12-30T00:02:00Z",
    },
  ]);
  expect(items).toHaveLength(2);
  expect(items[0]).toMatchObject({
    summary: "Полный ответ",
    occurredAt: answer.occurredAt,
  });
  const app = createSSRApp({ render: () => h(ModelCostEstimates, { items }) });
  app.use(i18n);
  const previous = i18n.global.locale.value;
  i18n.global.locale.value = "ru";
  try {
    const html = await renderToString(app);
    expect(html).toContain("0.00036 USD");
    expect(html).toContain("Оценка неизвестна");
    expect(html).toContain(receipt.occurredAt);
    expect(html).toContain(unknown.occurredAt);
    expect(html.match(/<\/dd>/g)).toHaveLength(2);
    expect(html).not.toContain("usage_example");
  } finally {
    i18n.global.locale.value = previous;
  }
});

it("не переносит сумму между попытками и не скрывает служебный отказ", () => {
  const retry = buildRunTranscriptItems([
    answer,
    { ...receipt, execution: { ...execution, attempt: 2 } },
  ]);
  expect(retry).toHaveLength(2);
  expect(retry[0]?.modelCostEstimate).toBeUndefined();
  expect(retry[1]?.modelCostEstimate).toEqual(receipt.modelCostEstimate);
  const failed = buildRunTranscriptItems([
    answer,
    { ...receipt, nodeState: "FAILED" },
  ]);
  expect(failed).toHaveLength(2);
  expect(failed[0]?.modelCostEstimate).toBeUndefined();
  expect(failed[1]?.modelCostEstimate).toEqual(receipt.modelCostEstimate);
  expect(
    buildRunTranscriptItems([answer])[0]?.modelCostEstimate,
  ).toBeUndefined();
});

it("не переносит расчёт из другого потока или узла", () => {
  for (const other of [
    { ...receipt, nodeRef: "nod_foreign" },
    { ...receipt, runRef: "run_foreign", run: { ...run, ref: "run_foreign" } },
  ]) {
    const items = buildRunTranscriptItems([answer, other]);
    expect(items[0]?.modelCostEstimate).toBeUndefined();
  }
});
