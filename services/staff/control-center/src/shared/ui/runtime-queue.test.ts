import { describe, expect, it } from "vitest";
import { runtimeQueueMessage } from "./runtime-queue";

describe("серверная ресурсная очередь", () => {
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
