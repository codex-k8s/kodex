import { describe, expect, it } from "vitest";
import { serverTokenTranslations } from "./server-message-catalog";
import { runActivityFixture } from "@/test-utils/run-activity-fixture";
import {
  logicalWorkQueueMessages,
  runtimeQueueMessage,
  runtimeStartupMessage,
} from "./runtime-queue";

describe("серверная ресурсная очередь", () => {
  it("не обещает возобновление после окончательного отказа снимка той же сессии", () => {
    const run = {
      state: "RUNNING",
      queueReason: "SAVING_WORKSPACE",
      sessionRef: "ses_current",
      sessionReadiness: {
        sessionRef: "ses_current",
        reason: "WORKSPACE_SNAPSHOT_FAILED",
        storageState: "LIVE",
      },
    } as const;
    expect(runtimeQueueMessage(run)).toBeUndefined();
    expect(runtimeQueueMessage({ ...run, sessionRef: "ses_other" })).toBe(
      "i18n:RUNTIME_SAVING_WORKSPACE",
    );
  });

  it.each(["SAVING_WORKSPACE", "RESTORING_WORKSPACE"] as const)(
    "показывает %s для узла в очереди до завершения работы",
    (queueReason) => {
      expect(runtimeQueueMessage({ state: "QUEUED", queueReason })).toBe(
        "i18n:RUNTIME_" + queueReason,
      );
      expect(runtimeQueueMessage({ state: "RUNNING", queueReason })).toBe(
        "i18n:RUNTIME_" + queueReason,
      );
      expect(
        runtimeQueueMessage({ state: "SUCCEEDED", queueReason }),
      ).toBeUndefined();
    },
  );
  it("показывает ожидание и слишком большой запрос по отдельной причине владельца", () => {
    expect(
      runtimeQueueMessage({
        state: "QUEUED",
        queueReason: "WAITING_RESOURCES",
      }),
    ).toBe("i18n:RUNTIME_WAITING_CAPACITY");
    expect(
      runtimeQueueMessage({
        state: "QUEUED",
        queueReason: "REQUEST_EXCEEDS_CAPACITY",
      }),
    ).toBe("i18n:RUNTIME_REQUEST_EXCEEDS_CAPACITY");
    expect(
      runtimeQueueMessage({ state: "QUEUED", queueReason: "PREPARING_IMAGES" }),
    ).toBe("i18n:RUNTIME_PREPARING_IMAGES");
  });
  it.each(["CPU", "MEMORY", "DISK", "SLOTS", "NODES"])(
    "уточняет только активное ожидание ресурсов узлом очереди %s",
    (code) => {
      const run = {
        state: "QUEUED",
        queueReason: "WAITING_RESOURCES",
      } as const;
      const node = {
        type: "AGENT_EXECUTION",
        state: "QUEUED",
        progressSummary: "i18n:RUNTIME_WAITING_" + code,
      } as const;
      expect(runtimeQueueMessage(run, [node])).toBe(node.progressSummary);
      expect(runtimeQueueMessage(run, [{ ...node, state: "FAILED" }])).toBe(
        "i18n:RUNTIME_WAITING_CAPACITY",
      );
      expect(
        runtimeQueueMessage(run, [
          { ...node, progressSummary: "i18n:RUNTIME_WAITING_OTHER" },
        ]),
      ).toBe("i18n:RUNTIME_WAITING_CAPACITY");
      expect(
        runtimeQueueMessage({ ...run, queueReason: "PREPARING_IMAGES" }, [
          node,
        ]),
      ).toBe("i18n:RUNTIME_PREPARING_IMAGES");
    },
  );
  it("учитывает перевод HTTP и отличает действующую аренду от очереди", () => {
    const run = { state: "QUEUED", queueReason: "WAITING_RESOURCES" } as const;
    for (const text of serverTokenTranslations.RUNTIME_WAITING_SCHEDULER) {
      const node = {
        type: "AGENT_EXECUTION",
        state: "QUEUED",
        progressSummary: text,
      } as const;
      expect(runtimeQueueMessage(run, [node])).toBe(
        "i18n:RUNTIME_WAITING_SCHEDULER",
      );
      expect(runtimeStartupMessage(run, [node])).toBeUndefined();
    }
    for (const text of serverTokenTranslations.WORKLOAD_WAITING_SCHEDULER) {
      const node = {
        type: "AGENT_EXECUTION",
        state: "RUNNING",
        progressSummary: text,
      } as const;
      expect(runtimeStartupMessage({ state: "RUNNING" }, [node])).toBe(
        "i18n:WORKLOAD_WAITING_SCHEDULER",
      );
      expect(
        runtimeStartupMessage({ state: "FAILED" }, [node]),
      ).toBeUndefined();
    }
  });
  it("не выдаёт обычный запуск или завершение за ожидание", () => {
    expect(runtimeQueueMessage({ state: "RUNNING" })).toBeUndefined();
    expect(
      runtimeQueueMessage({
        state: "RUNNING",
        queueReason: "WAITING_RESOURCES",
      }),
    ).toBeUndefined();
    expect(
      runtimeQueueMessage({
        state: "CANCELLED",
        queueReason: "WAITING_RESOURCES",
      }),
    ).toBeUndefined();
    expect(runtimeQueueMessage()).toBeUndefined();
  });
});

describe("Причина очереди в списке запусков", () => {
  it("использует только однозначную работу и активное ожидание в доступном снимке", () => {
    const run = {
      ...runActivityFixture({ activitySummary: "", lastEventSequence: 2 }),
      state: "QUEUED",
      queueReason: "WAITING_RESOURCES",
    } as const;
    const work = {
      projectRef: run.projectRef,
      rootRunRef: run.ref,
      latestRunRef: run.ref,
      executionRootRefs: [run.ref],
      state: run.state,
    };
    expect(logicalWorkQueueMessages([work], [run]).get(run.ref)).toBe(
      "i18n:RUNTIME_WAITING_CAPACITY",
    );
    expect(logicalWorkQueueMessages([work], []).size).toBe(0);
    for (const changed of [
      { ...run, projectRef: "other" },
      { ...run, state: "RUNNING" as const },
      { ...run, parentRunRef: "parent" },
      { ...run, rootRunRef: "other" },
      { ...run, ref: "other" },
    ])
      expect(logicalWorkQueueMessages([work], [changed]).size).toBe(0);
    for (const changed of [
      { ...work, state: "CANCELLED" as const },
      { ...work, latestRunRef: "other" },
      { ...work, executionRootRefs: [run.ref, "other"] },
      { ...work, executionRootRefs: ["other"] },
    ])
      expect(logicalWorkQueueMessages([changed], [run]).size).toBe(0);
  });
});
