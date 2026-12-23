import { renderToString } from "@vue/server-renderer";
import { createSSRApp, h } from "vue";
import { createI18n } from "vue-i18n";
import { afterEach, describe, expect, it, vi } from "vitest";

import type {
  RunEvent,
  RunStageTiming,
} from "@/shared/api/generated/openapi/types.gen";
import {
  runActivityFixture,
  runActivityNodeFixture,
} from "@/test-utils/run-activity-fixture";
import {
  currentStageTiming,
  type StageTimerValue,
  remainingTime,
  validStageEvent,
} from "./run-stage-timing";
import RunStageTimer from "./RunStageTimer.vue";

const instant = "2026-12-17T10:00:00Z";
const deadlineAt = "2026-12-17T10:01:01Z";

function snapshot(timing: RunStageTiming) {
  const run = runActivityFixture({ activitySummary: "", lastEventSequence: 3 });
  if (timing.stage === "IMAGE_PREPARATION") {
    run.state = "QUEUED";
    Object.assign(run, {
      queueReason: timing.pausedSeconds
        ? "WAITING_RESOURCES"
        : "PREPARING_IMAGES",
    });
  }
  const node = runActivityNodeFixture(run.ref);
  node.turnRef = "trn_fixture01";
  node.state = timing.stage === "IMAGE_PREPARATION" ? "QUEUED" : "RUNNING";
  const event: RunEvent = {
    ref: "evt_fixture01",
    runRef: run.ref,
    sequence: 1,
    graphRevision: 1,
    type: run.state === "QUEUED" ? "NODE_STATE_CHANGED" : "TURN_PROGRESS",
    nodeRef: node.ref,
    nodeState: node.state,
    node,
    run,
    summary: "",
    occurredAt: instant,
    stageTiming: timing,
    execution: {
      runRef: run.ref,
      turnRef: node.turnRef,
      nodeRef: node.ref,
      sessionRef: run.sessionRef,
      attempt: 1,
      turnNumber: 1,
    },
  };
  return { run, node, event, nodes: [node], events: [event] };
}

async function render(timing: StageTimerValue | undefined) {
  if (!timing) throw new Error("Срок этапа отсутствует");
  const app = createSSRApp({ render: () => h(RunStageTimer, { timing }) });
  app.use(
    createI18n({
      legacy: false,
      locale: "ru",
      messages: {
        ru: {
          runs: {
            stageTiming: {
              IMAGE_PREPARATION: "Подготовка",
              TURN: "Лимит времени на выполнение хода",
              POD_STARTUP: "Запуск",
              WORKSPACE: "Запуск · рабочая область",
              REGISTRY: "Лимит времени на запуск · загрузка образа",
              PLACEMENT: "Лимит времени на запуск · выбор узла",
              until: "до {time}",
              paused: "пауза · осталось {remaining}",
              confirming: "ждём подтверждения",
            },
          },
        },
      },
    }),
  );
  return renderToString(app);
}

describe("Срок стадии в чате", () => {
  afterEach(() => {
    vi.useRealTimers();
  });
  it("отличает замороженную подготовку от нового срока и не расходует паузу", async () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date(instant));
    const paused = { stage: "IMAGE_PREPARATION", pausedSeconds: 51 } as const;
    const source = snapshot(paused);
    expect(currentStageTiming(source)).toEqual(paused);
    const before = await render(paused);
    vi.setSystemTime(new Date(deadlineAt));
    expect(await render(paused)).toBe(before);
    expect(before).toContain("пауза · осталось 00:51");
    expect(before).not.toContain("datetime");
    const next = snapshot({ stage: "IMAGE_PREPARATION", deadlineAt });
    next.event.sequence = 2;
    next.events.push(...source.events);
    expect(currentStageTiming(next)).toEqual({
      stage: "IMAGE_PREPARATION",
      deadlineAt,
    });
  });
  it("уточняет стадию подготовки без перезапуска отсчёта и не переносит её в ход", async () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date(instant));
    const source = snapshot({ stage: "POD_STARTUP", deadlineAt });
    for (const [summary, progress, label] of [
      ["i18n:WORKLOAD_WAITING_SCHEDULER", "", "выбор узла"],
      ["", "WORKLOAD_WAITING_REGISTRY", "загрузка образа"],
      ["Исполнитель готовит рабочую область.", "", "рабочая область"],
    ] as const) {
      source.event.summary = summary;
      source.event.progress = progress;
      const markup = await render(currentStageTiming(source));
      expect(markup).toContain(label);
      expect(markup).not.toContain("осталось");
      expect(markup).toContain("до ");
    }
    source.events.push({
      ...source.event,
      sequence: 2,
      stageTiming: { stage: "TURN", deadlineAt },
    });
    const markup = await render(currentStageTiming(source));
    expect(markup).toContain("Лимит времени на выполнение хода");
    expect(markup).not.toContain("рабочая область");
  });
  it("не выводит в таймер произвольный текст и не принимает статус чужого этапа", async () => {
    const source = snapshot({ stage: "POD_STARTUP", deadlineAt });
    source.event.summary = "i18n:WORKLOAD_WAITING_SCHEDULER сторонний текст";
    source.event.progress = "RUNTIME_WAITING_NODES";
    const markup = await render(currentStageTiming(source));
    expect(markup).toContain("Запуск");
    expect(markup).not.toMatch(/сторонний|выбор узла|WAITING/);
  });
  it("использует новый срок хода и ожидает сервер после его истечения", async () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date(instant));
    const source = snapshot({ stage: "POD_STARTUP", deadlineAt: instant });
    const turn = { stage: "TURN", deadlineAt } as const;
    source.events.push({
      ...source.event,
      sequence: 2,
      stageTiming: turn,
    });
    expect(currentStageTiming(source)).toEqual(turn);
    const markup = await render(turn);
    expect(markup).not.toContain("осталось");
    expect(markup).toContain("до ");
    expect(markup).toContain(deadlineAt);
    vi.setSystemTime(new Date(deadlineAt));
    expect(await render(turn)).toContain("ждём подтверждения");
    expect(remainingTime(604800)).toBe("7 сут. 00:00:00");
    expect(remainingTime(86400 + 3661, "en")).toBe("1 d 01:01:01");
    expect(remainingTime(3661)).toBe("01:01:01");
    expect(remainingTime(0.1)).toBe("00:01");
  });
  it("не наследует время в другом сеансе, после смены попытки, отмены и завершения", () => {
    const source = snapshot({ stage: "TURN", deadlineAt });
    expect(currentStageTiming(source, "ses_other")).toBeUndefined();
    expect(currentStageTiming(source, undefined, "nod_other")).toBeUndefined();
    source.node.attempt++;
    expect(currentStageTiming(source)).toBeUndefined();
    source.node.attempt--;
    source.events.push({
      ...source.event,
      sequence: 2,
      type: "TURN_COMPLETED",
      stageTiming: undefined,
    });
    expect(currentStageTiming(source)).toBeUndefined();
    source.events.pop();
    source.run.state = "CANCELLED";
    expect(currentStageTiming(source)).toBeUndefined();
  });
  it("отклоняет подмену вида времени, попытки и значения", () => {
    const source = snapshot({ stage: "POD_STARTUP", deadlineAt });
    const event = source.event;
    expect(validStageEvent(event)).toBe(true);
    for (const invalid of [null, [], { stage: "UNSUPPORTED", deadlineAt }])
      expect(
        validStageEvent({ ...event, stageTiming: invalid as RunStageTiming }),
      ).toBe(false);
    for (const timing of [
      { stage: "IMAGE_PREPARATION", pausedSeconds: 0 },
      { stage: "POD_STARTUP", deadlineAt, pausedSeconds: 12 },
      { stage: "TURN", deadlineAt: "bad" },
      { stage: "TURN", pausedSeconds: 15 },
      { stage: "TURN" },
    ] as const)
      expect(validStageEvent({ ...event, stageTiming: timing })).toBe(false);
    expect(validStageEvent({ ...event, execution: undefined })).toBe(false);
    expect(validStageEvent({ ...event, stageTiming: undefined })).toBe(true);
  });
});
