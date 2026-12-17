import { describe, expect, it } from "vitest";
import type { Run, RunGraph } from "@/shared/api/generated/openapi/types.gen";
import { hydrateRunArtifacts, runArtifactReferences } from "./run-artifacts";

describe("точные файлы снимка запуска", () => {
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
