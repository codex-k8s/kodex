import { describe, expect, it, vi } from "vitest";
import { AppProblem } from "@/shared/api/problem";
import type { Run, RunGraph } from "@/shared/api/generated/openapi/types.gen";
import { hydrateRunArtifacts, runArtifactReferences } from "./run-artifacts";

describe("точные файлы снимка запуска", () => {
  it("дожидается Retry-After и повторяет только чтение недоступного файла", async () => {
    vi.useFakeTimers();
    try {
      const read = vi
        .fn<(ref: string) => Promise<void>>()
        .mockRejectedValueOnce(
          new AppProblem({
            kind: "unavailable",
            code: "RATE_LIMITED",
            status: 429,
            retryable: true,
            retryAfterSeconds: 1,
          }),
        )
        .mockResolvedValue(undefined);
      const result = hydrateRunArtifacts(
        ["art_limited", "art_ready"],
        read,
        new AbortController().signal,
      );
      const finished = expect(result).resolves.toBeUndefined();
      await vi.advanceTimersByTimeAsync(999);
      expect(read).toHaveBeenCalledTimes(2);
      await vi.runAllTimersAsync();
      await finished;
      expect(read.mock.calls).toEqual([
        ["art_limited"],
        ["art_ready"],
        ["art_limited"],
      ]);
    } finally {
      vi.useRealTimers();
    }
  });
  it("не повторяет чтение после отзыва прав", async () => {
    const problem = new AppProblem({
      kind: "forbidden",
      status: 403,
      code: "FORBIDDEN",
      retryable: false,
    });
    const read = vi.fn().mockRejectedValue(problem);
    await expect(
      hydrateRunArtifacts(["art_closed"], read, new AbortController().signal),
    ).rejects.toBe(problem);
    expect(read).toHaveBeenCalledOnce();
  });
  it("объединяет ссылки корня и дочерних узлов без дубликатов", () => {
    expect(
      runArtifactReferences(
        {
          ref: "run_root",
          rootRunRef: "run_root",
          artifactRefs: ["art_root"],
        } as Run,
        {
          runRef: "run_root",
          nodes: [{ artifactRefs: ["art_child", "art_root"] }],
        } as RunGraph,
      ),
    ).toEqual(["art_root", "art_child"]);
  });
  it("читает результат продолжения из события, пропускает чужой проект и смену работы", () => {
    const build = (ref: string, projectRef: string) => ({
      run: {
        ref,
        projectRef,
        rootRunRef: ref,
        artifactRefs: [],
      } as unknown as Run,
      graph: { runRef: ref, nodes: [] } as unknown as RunGraph,
      events: [
        { type: "ARTIFACT_AVAILABLE", artifactRef: "art_" + ref },
      ] as import("./logical-chat").ChatExecutionHistory["events"],
    });
    const first = build("run_first", "prj_one");
    const more = build("run_extra", "prj_one");
    const unrelated = build("run_other", "prj_other");
    const { run, graph } = first;
    expect(runArtifactReferences(run, graph, [first, more, unrelated])).toEqual(
      ["art_run_first", "art_run_extra"],
    );
    expect(runArtifactReferences(run, graph, [more, unrelated])).toEqual([]);
  });
  it("не принимает чужой граф или недопустимую ссылку", () => {
    const run = {
      ref: "run_root",
      rootRunRef: "run_root",
      artifactRefs: [],
    } as unknown as Run;
    expect(() =>
      runArtifactReferences(run, {
        runRef: "run_foreign",
        nodes: [],
      } as unknown as RunGraph),
    ).toThrow("identity");
    expect(() =>
      runArtifactReferences({ ...run, artifactRefs: ["bad!"] }, {
        runRef: "run_root",
        nodes: [],
      } as unknown as RunGraph),
    ).toThrow("invalid");
  });
  it("читает все ссылки, одновременно не больше четырёх", async () => {
    let active = 0,
      peak = 0;
    const read: string[] = [];
    await hydrateRunArtifacts(
      Array.from({ length: 13 }, (_, i) => `art_${String(i)}`),
      async (ref) => {
        active++;
        peak = Math.max(peak, active);
        await Promise.resolve();
        read.push(ref);
        active--;
      },
      new AbortController().signal,
    );
    expect(peak).toBe(4);
    expect(read).toHaveLength(13);
  });
  it("не начинает новые чтения после отмены", async () => {
    const controller = new AbortController();
    controller.abort();
    let calls = 0;
    await expect(
      hydrateRunArtifacts(
        ["art_root"],
        () => {
          calls++;
          return Promise.resolve();
        },
        controller.signal,
      ),
    ).rejects.toThrow();
    expect(calls).toBe(0);
  });
});
