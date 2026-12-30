import { renderToString } from "@vue/server-renderer";
import { createSSRApp, h } from "vue";
import { expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import { failedTurnRequests, requestFailuresForItem } from "./model-failures";
import ModelMeasurements from "./ModelMeasurements.vue";
import { activeTranscriptItemId, type RunActivityItem } from "./run-activity";
import { validModelMeasurement } from "@/shared/api/model-measurement";

it("показывает отдельное сжатие, UNKNOWN TTFT и не переводит измерение в активную фазу", async () => {
  const execution = {
    runRef: "run_fixture",
    nodeRef: "nod_fixture",
    sessionRef: "ses_fixture",
    turnRef: "trn_fixture",
    turnNumber: 1,
    attempt: 1,
  };
  const working: RunActivityItem = {
    id: "evt_working",
    kind: "system",
    actor: "Kodex",
    occurredAt: "2026-11-12T00:00:00Z",
    historical: false,
    state: "RUNNING",
    execution,
    serviceProgressCode: "MODEL_CONTEXT_COMPACTING",
  };
  const measured: RunActivityItem = {
    ...working,
    id: "evt_measurement",
    modelMeasurement: {
      ref: "step_fixture01",
      source: "NATIVE_STEP",
      phase: "COMPACTION",
      outcome: "COMPLETED",
      completeness: "PARTIAL",
      usage: {
        completeness: "PARTIAL",
        inputTokens: 100,
        outputTokens: 10,
        totalTokens: 110,
        cachedInputTokens: 50,
        cacheWriteInputTokens: 20,
        reasoningOutputTokens: 0,
        modelContextWindow: 0,
      },
    },
  };
  const measurement = measured.modelMeasurement;
  if (!measurement) throw new Error("Measurement fixture is missing");
  expect(activeTranscriptItemId([working, measured])).toBe(working.id);
  expect(validModelMeasurement(measurement)).toBe(true);
  expect(
    validModelMeasurement({
      ...measurement,
      completeness: "COMPLETE",
    }),
  ).toBe(false);
  const app = createSSRApp({
    render: () =>
      h(ModelMeasurements, {
        items: [working, measured, { ...measured, id: "evt_duplicate" }],
      }),
  });
  app.use(i18n);
  const previous = i18n.global.locale.value;
  i18n.global.locale.value = "ru";
  try {
    const html = await renderToString(app);
    expect(html).toContain("Сжатие контекста");
    expect(html).toContain("Стоимость неизвестна");
    expect(html).toContain("Неизвестно");
    expect(html).toContain(">100</td>");
    expect(html).not.toContain(">200</td>");
    expect(html).not.toContain("step_fixture01");
  } finally {
    i18n.global.locale.value = previous;
  }
});

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

it("отклоняет неизвестный wire source и неверную внешнюю форму измерения", () => {
  for (const value of [
    null,
    undefined,
    0,
    [],
    {
      ref: "request_fixture01",
      source: "UNREGISTERED",
      phase: "NORMAL",
      outcome: "FAILED",
      completeness: "UNKNOWN",
    },
  ])
    expect(validModelMeasurement(value)).toBe(false);
});

it("связывает только подтверждённый сбой запроса с отказом той же попытки и сохраняет историю при повторе", async () => {
  const execution = {
    runRef: "run_fixture",
    nodeRef: "node_fixture",
    sessionRef: "ses_fixture",
    turnRef: "trn_fixture",
    turnNumber: 1,
    attempt: 1,
  };
  const item: RunActivityItem = {
    id: "failed",
    kind: "system",
    actor: "Kodex",
    occurredAt: "2026-12-24T00:00:00Z",
    historical: false,
    state: "FAILED",
    execution,
  };
  const failed = {
    ref: "request_test0001",
    source: "HTTP_REQUEST",
    phase: "NORMAL",
    outcome: "FAILED",
    failure: "STREAM_CLOSED",
    completeness: "PARTIAL",
    durationMs: 123,
    ttftMs: 45,
    maxGapMs: 78,
  } as const;
  expect(validModelMeasurement({ ...failed, maxGapMs: 79 })).toBe(false);
  expect(validModelMeasurement({ ...failed, ttftMs: undefined })).toBe(false);
  expect(validModelMeasurement({ ...failed, cancelSource: "SDK" })).toBe(false);
  expect(validModelMeasurement({ ...failed, failure: "IDLE_TIMEOUT" })).toBe(
    true,
  );
  expect(
    validModelMeasurement({
      ...failed,
      failure: undefined,
      outcome: "CANCELLED",
      cancelSource: "CONSUMER",
    }),
  ).toBe(true);
  const event = { ...item, id: "request", modelMeasurement: failed };
  const other = {
    ...item,
    id: "other",
    execution: { ...execution, attempt: 2 },
  };
  const status = {
    phase: failed.phase,
    outcome: failed.outcome,
    failure: failed.failure,
    started: true,
  };
  const second = { ...status, failure: "TRANSPORT", started: false } as const;
  const firstItem: RunActivityItem = { ...item, id: "first", state: "RUNNING" };
  const statuses = failedTurnRequests([
    firstItem,
    { ...event, modelMeasurement: undefined, modelRequestStatus: status },
    {
      ...event,
      id: "later",
      modelMeasurement: undefined,
      modelRequestStatus: second,
    },
    item,
  ]);
  expect(
    requestFailuresForItem(
      { ...item, id: firstItem.id, serviceHistory: [firstItem, item] },
      statuses,
    ),
  ).toEqual([status, second]);
  expect(
    requestFailuresForItem(
      { ...other, serviceHistory: [firstItem, item] },
      statuses,
    ),
  ).toBeUndefined();
  expect(failedTurnRequests([event, other, item])).toEqual(
    new Map([[item.id, [status]]]),
  );
  const invalid = {
    ...event,
    modelMeasurement: {
      ...failed,
      failure: "PRIVATE_MARKER",
    } as unknown as typeof failed,
  };
  expect(failedTurnRequests([invalid, item]).size).toBe(0);
  for (const outcome of ["CANCELLED", "COMPLETED"] as const) {
    const value = {
      ...failed,
      ref: "request_test0002",
      outcome,
      failure: undefined,
    };
    expect(validModelMeasurement({ ...failed, outcome })).toBe(false);
    expect(
      failedTurnRequests([
        event,
        { ...event, id: "later", modelMeasurement: value },
        item,
      ]).size,
    ).toBe(0);
  }
  const app = createSSRApp({
    render: () =>
      h(ModelMeasurements, { items: [invalid, event, event, item] }),
  });
  app.use(i18n);
  const html = await renderToString(app);
  expect(html).toContain(
    i18n.global.t("modelMeasurements.failure.STREAM_CLOSED"),
  );
  expect(html).toContain(i18n.global.t("modelMeasurements.started"));
  expect(html).not.toContain("PRIVATE_MARKER");
  expect(html).not.toContain("№2");
  expect(html).toContain(i18n.global.t("modelMeasurements.gap"));
  expect(html).toContain("78");
});
