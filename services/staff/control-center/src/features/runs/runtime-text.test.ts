import { describe, expect, it } from "vitest";
import { runActivityNodeFixture } from "@/test-utils/run-activity-fixture";

import {
  invalidWorkflowResultNodes,
  presentRuntimeText,
  activeProgressKey,
  preparationProgressKey,
  runtimeProgressKey,
  runNodeProgressFallbackKey,
  runNodeSummary,
  workflowReviewLabels,
} from "@/features/runs/runtime-text";

const identity = (value: string): string => value;

describe("сводка узла без progressSummary", () => {
  it("не отражает неизвестное состояние как внутренний identifier", () => {
    expect(runNodeProgressFallbackKey("UNKNOWN_INTERNAL_STATE" as never)).toBe(
      "common.unknownStatus",
    );
  });
  it.each([
    ["PLANNED", "runs.waitingForActivity"],
    ["QUEUED", "runs.waitingForActivity"],
    ["RUNNING", "states.RUNNING"],
    ["WAITING", "states.WAITING"],
    ["SUCCEEDED", "states.SUCCEEDED"],
    ["FAILED", "states.FAILED"],
    ["CANCELLED", "states.CANCELLED"],
    ["SKIPPED", "states.SKIPPED"],
  ] as const)("не подменяет состояние %s ожиданием старта", (state, key) => {
    expect(runNodeProgressFallbackKey(state)).toBe(key);
  });
});

describe("presentRuntimeText", () => {
  it("сохраняет условия рецензирования этапа без внутренних кодов и ссылок", () => {
    const format = (text: string) =>
      presentRuntimeText(
        workflowReviewLabels(text, (key) =>
          key === "workflowResults.passed"
            ? "Проверка пройдена"
            : "Нужны изменения",
        ),
        identity,
      );
    expect(
      format("Без пояснения вердикт CHANGES_REQUIRED. С пояснением — `PASS`."),
    ).toBe(
      "Без пояснения вердикт Нужны изменения. С пояснением — Проверка пройдена.",
    );
    expect(
      format("Вердикт CHANGES_REQUIRED (run_fixture001) RUNTIME_INTERRUPTED."),
    ).toBe("Вердикт Нужны изменения.");
    for (const text of [
      "Unit tests PASS",
      "https://example.test/CHANGES_REQUIRED",
      "service:CHANGES_REQUIRED",
      "i18n:`CHANGES_REQUIRED`",
      "TASK_CHANGES_REQUIRED",
    ]) {
      expect(workflowReviewLabels(text, () => "перевод")).toBe(text);
    }
    expect(format("NOT_PASS i18n:CHANGES_REQUIRED")).toBeUndefined();
    expect(format('{"verdict":"CHANGES_REQUIRED"}')).toBeUndefined();
  });
  it("убирает осиротевшие скобки в сводке, сохраняя формулы и вызовы функций", () => {
    const echo = (s: string) => s;
    expect(
      presentRuntimeText(
        "Ответ логиста (run_fixture001) получен (RUNTIME_INTERRUPTED, повтор разрешён).",
        echo,
      ),
    ).toBe("Ответ логиста получен (повтор разрешён).");
    expect(
      presentRuntimeText(
        "Посчитано (36 / (18 × N)) через calc() (run_fixture001).",
        echo,
      ),
    ).toBe("Посчитано (36 / (18 × N)) через calc().");
    expect(
      presentRuntimeText("Введите () и calc()", echo, "USER_MESSAGE"),
    ).toBe("Введите () и calc()");
  });
  it("распознаёт только известные статусы выполнения для локализации", () => {
    expect(runtimeProgressKey("WORKLOAD_SCHEDULED")).toBe(
      "runs.runtimeProgress.workloadScheduled",
    );
    expect(runtimeProgressKey("MODEL_REQUEST_RUNNING")).toBe(
      "runs.runtimeProgress.modelRequestRunning",
    );
    expect(runtimeProgressKey("RUNTIME_PROVIDER_UNAVAILABLE")).toBe(
      "runs.runtimeProgress.providerUnavailable",
    );
    expect(runtimeProgressKey("i18n:RUNTIME_PROVIDER_UNAVAILABLE")).toBe(
      "runs.runtimeProgress.providerUnavailable",
    );
    for (const prefix of ["", "i18n:"]) {
      expect(runtimeProgressKey(prefix + "RUNTIME_INTERRUPTED")).toBe(
        "serverMessages.RUNTIME_INTERRUPTED",
      );
    }
    expect(runtimeProgressKey("ARBITRARY_INTERNAL_STATUS")).toBeUndefined();
  });
  it("скрывает служебные коды и внутренние ссылки runtime", () => {
    expect(
      presentRuntimeText(
        "MODEL_REQUEST_RUNNING run_secret_internal_reference",
        identity,
      ),
    ).toBeUndefined();
  });

  it("скрывает слитный служебный код в скобках из пользовательской сводки", () => {
    expect(
      presentRuntimeText(
        "Запись не выполнена: владелец отменил вызов (INTEGRATIONCANCELLEDBYOWNER). Повторный вызов не выполнялся.",
        identity,
      ),
    ).toBe(
      "Запись не выполнена: владелец отменил вызов. Повторный вызов не выполнялся.",
    );
  });

  it.each([
    "USER_MESSAGE",
    "ASSISTANT_MESSAGE",
    "INTERMEDIATE_MESSAGE",
    "FINAL_MESSAGE",
  ] as const)("сохраняет полезный текст %s", (messageKind) => {
    expect(
      presentRuntimeText("KODEX_CONTINUATION_RESULT_OK", identity, messageKind),
    ).toBe("`KODEX_CONTINUATION_RESULT_OK`");
  });

  it("не оборачивает повторно уже размеченный машинный токен", () => {
    expect(
      presentRuntimeText("`KODEX_RESULT_OK`", identity, "FINAL_MESSAGE"),
    ).toBe("`KODEX_RESULT_OK`");
  });

  it("скрывает заявку и версию процесса в сводке хода", () => {
    expect(
      presentRuntimeText(
        "Принято (`wlaunch_Py2bQF9gZTdAQ0TUKP3Bb8N_`, wfv_9Dw3bS7-1Mc_mUvrYPiVjOP-).",
        (s) => s,
      ),
    ).toBe("Принято.");
  });

  it("не показывает внутреннюю ссылку внутри ответа агента", () => {
    expect(
      presentRuntimeText(
        "Готово: run_secret_internal_reference",
        identity,
        "FINAL_MESSAGE",
      ),
    ).toBe("Готово");
  });
});

describe("Индикация активного шага", () => {
  it("показывает причину очереди и подготовку до начала работы", () => {
    for (const code of [
      "RUNTIME_WAITING_MEMORY",
      "RUNTIME_PREPARING_IMAGES",
      "WORKLOAD_STARTING",
      "WORKLOAD_PREPARING_WORKSPACE",
    ]) {
      expect(
        activeProgressKey({
          state: "QUEUED",
          preparationKey: preparationProgressKey("i18n:" + code),
        }),
      ).toBe("serverMessages." + code);
    }
    expect(
      activeProgressKey({ state: "RUNNING", eventType: "RUN_CREATED" }),
    ).toBe("runs.waitingForActivity");
    expect(activeProgressKey({ state: "QUEUED" })).toBe("states.QUEUED");
    expect(activeProgressKey({ state: "CLAIMED" })).toBe("states.CLAIMED");
    expect(preparationProgressKey("Исполнитель готовит рабочую область.")).toBe(
      "serverMessages.WORKLOAD_PREPARING_WORKSPACE",
    );
    expect(preparationProgressKey("Preparing execution runtime")).toBe(
      "serverMessages.WORKLOAD_STARTING",
    );
    expect(
      preparationProgressKey("Подготовка исполнителя отложена"),
    ).toBeUndefined();
    expect(preparationProgressKey("i18n:ARBITRARY_STATUS")).toBeUndefined();
    expect(
      activeProgressKey({
        state: "RUNNING",
        serviceProgressCode: "MODEL_REQUEST_RUNNING",
      }),
    ).toBe("runs.runtimeProgress.modelRequestRunning");
  });
});

it("скрывает на плитке смесь пояснения и технического ответа без подмены kind пустой строкой", () => {
  const mixed =
    'Готово.\n\n{"schema":"kodex.workflow-result.v1","results":[{"key":"report","source":{"kind":"CURRENT_COMPLETION"}}]}';
  expect(presentRuntimeText(mixed, identity)).toBeUndefined();
  expect(presentRuntimeText(mixed, identity, "FINAL_MESSAGE")).toContain(
    "CURRENT_COMPLETION",
  );
});

it("привязывает отказ к отдельному запуску попытки и не переносит его на повтор", () => {
  const first = {
    ...runActivityNodeFixture("run_first"),
    state: "SUCCEEDED" as const,
  };
  const retry = { ...first, ref: "nod_retry", runRef: "run_retry" };
  const rejection = {
    runRef: first.runRef,
    attempt: 1,
    accepted: false,
    reason: "RESULT_INVALID",
    results: [],
  };
  const accepted = {
    ...rejection,
    runRef: retry.runRef,
    attempt: 2,
    accepted: true,
    reason: "",
  };
  const origin = { ...first, workflowResults: [rejection, accepted] };
  expect(invalidWorkflowResultNodes([origin, retry])).toEqual(
    new Set([first.ref]),
  );
  expect(
    invalidWorkflowResultNodes([
      {
        ...first,
        workflowResults: [{ ...rejection, runRef: retry.runRef, attempt: 2 }],
      },
      retry,
    ]),
  ).toEqual(new Set([retry.ref]));
  for (const nodes of [
    [first, retry],
    [origin, { ...first, ref: "nod_other" }],
    [{ ...first, workflowResults: [rejection, rejection] }],
    [
      {
        ...first,
        workflowResults: [{ ...rejection, reason: "CHANGES_REQUIRED" }],
      },
    ],
    [{ ...first, workflowResults: [{ ...rejection, accepted: true }] }],
    [{ ...origin, state: "FAILED" as const }],
  ])
    expect(invalidWorkflowResultNodes(nodes).size).toBe(0);
});

describe("короткий текст плитки", () => {
  const format = (text: string) =>
    runNodeSummary(
      text,
      (value) => presentRuntimeText(value, identity),
      () => "Подробнее",
    );

  it.each([
    '{"key":"receipt","source":{"kind":"CAPTURED_ARTIFACT"}}',
    '`{"kind":"CURRENT_COMPLETION"}`',
    '```json\n{"name":"unverified"',
    '"status":"NEEDS_ATTENTION"',
    '[{"source":{"kind":"CURRENT_COMPLETION"}}]',
    "`some --option`",
  ])("не выдаёт техническую цитату %s за текст результата", (quote) => {
    expect(format("**Проверьте отчёт.** В ответе приведено " + quote)).toBe(
      "Проверьте отчёт.",
    );
    expect(format("Только " + quote)).toBe("Подробнее");
  });

  it("сворачивает Markdown, ограничивает длину и скрывает внутренние ссылки", () => {
    const text = format(
      "## **Проверка**\n[Отчёт](/runs/run_internal012345?key=private) готов. " +
        "Подробности. ".repeat(30),
    );
    expect(text).toMatch(/^Проверка Отчёт готов\. .*…$/);
    expect(text).not.toContain("private");
    expect(text?.length).toBeLessThanOrEqual(120);
    expect(format("Проверка завершена.")).toBe("Проверка завершена.");
    expect(format("Проверены [2] и [3].")).toBe("Проверены [2] и [3].");
    expect(
      format("Не хватает данных. " + "Пояснение ".repeat(20) + "`code`"),
    ).toBe("Не хватает данных.");
  });
});
