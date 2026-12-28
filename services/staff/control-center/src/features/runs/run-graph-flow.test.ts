import { describe, expect, it } from "vitest";

import {
  runGraphFitTransform,
  runGraphFitViewOptions,
  runGraphInitialFitOptions,
  runGraphContinuationTurns,
  runGraphRetryAttempts,
  createRunGraphFlowElements,
} from "@/features/runs/run-graph-flow";
import {
  layoutRunGraph,
  runGraphContentBounds,
  runGraphNodeHeight,
  runGraphNodeWidth,
} from "@/features/runs/run-graph-layout";
import type {
  RunEdge,
  RunNode,
} from "@/shared/api/generated/openapi/types.gen";

function required<T>(value: T | undefined): T {
  if (value === undefined) throw new Error("Missing graph test fixture");
  return value;
}

const nodes: RunNode[] = ["original", "retry", "execution"].map(
  (ref, index) => ({
    ref,
    runRef: "run_terminal",
    type: index === 2 ? "AGENT_EXECUTION" : "ROOT_PROCESS",
    state: "FAILED",
    displayName: `Завершённый шаг ${String(index + 1)}`,
    attempt: 1,
    artifactRefs: [],
    childRunRefs: [],
    createdAt: `2026-10-10T00:00:0${String(index)}Z`,
    nextActions: [],
  }),
);
const edges: RunEdge[] = [
  {
    ref: "retry_edge",
    runRef: "run_terminal",
    sourceNodeRef: "original",
    targetNodeRef: "retry",
    type: "RETRY_OF",
    label: "",
  },
  {
    ref: "delegation_edge",
    runRef: "run_terminal",
    sourceNodeRef: "retry",
    targetNodeRef: "execution",
    type: "DELEGATED_TO",
    label: "",
  },
];

describe("runGraphInitialFitOptions", () => {
  it.each([1, 160, 339, 340, 341, 480])(
    "fit сохраняет положительный масштаб при высоте %s и фиксированных панелях",
    (height) => {
      const layout = layoutRunGraph(nodes, edges);
      for (const compact of [false, true]) {
        const options = runGraphFitViewOptions(1201, compact);
        const viewport = runGraphFitTransform(
          layout.bounds,
          1201,
          height,
          options,
        );
        expect(viewport.zoom).toBeGreaterThan(0);
        expect(Object.values(viewport).every(Number.isFinite)).toBe(true);
        const initial = runGraphInitialFitOptions(
          1201,
          nodes,
          edges,
          "execution",
          compact,
          height,
        );
        expect(initial.minZoom).toBeGreaterThan(0);
      }
    },
  );
  it.each([
    { width: 1184, height: 787, compact: false },
    { width: 700, height: 480, compact: true },
    { width: 412, height: 480, compact: true },
  ])(
    "завершённые три узла открываются читаемо при ширине $width",
    ({ width, height, compact }) => {
      const layout = layoutRunGraph(nodes, edges);
      const overview = runGraphFitViewOptions(width, compact);
      const overviewViewport = runGraphFitTransform(
        layout.bounds,
        width,
        height,
        overview,
      );
      expect(overview.nodes).toBeUndefined();
      expect(overviewViewport.zoom).toBeLessThan(0.85);

      for (const selectedRef of ["original", "execution"]) {
        const initial = runGraphInitialFitOptions(
          width,
          nodes,
          edges,
          selectedRef,
          compact,
          height,
        );
        expect(initial.nodes?.[0]).toBe(selectedRef);
        const viewport = runGraphFitTransform(
          runGraphContentBounds(layout, initial.nodes),
          width,
          height,
          initial,
        );
        expect(viewport.zoom).toBeGreaterThanOrEqual(0.85);
        for (const item of layout.nodes.filter((item) =>
          initial.nodes?.includes(item.node.ref),
        )) {
          expect(item.x * viewport.zoom + viewport.x).toBeGreaterThan(0);
          expect(item.y * viewport.zoom + viewport.y).toBeGreaterThan(0);
          expect(
            (item.x + runGraphNodeWidth) * viewport.zoom + viewport.x,
          ).toBeLessThan(width);
          expect(
            (item.y + runGraphNodeHeight) * viewport.zoom + viewport.y,
          ).toBeLessThan(height);
        }
      }
    },
  );

  it("добавляет ближайшего предшественника выбранной завершённой карточки, если хватает места", () => {
    expect(
      runGraphInitialFitOptions(1184, nodes, edges, "execution", false, 787)
        .nodes,
    ).toEqual(["execution", "retry"]);
  });

  it("сохраняет полный начальный обзор малого графа, когда текст остаётся читаемым", () => {
    expect(
      runGraphInitialFitOptions(1920, nodes, edges, "execution", true, 780),
    ).toEqual(runGraphFitViewOptions(1920, true));
  });
});

describe("продолжения и возвраты", () => {
  it("различает два поручения по ребру повтора без подмены хода", () => {
    const first = {
      ...required(nodes[2]),
      ref: "child01",
      agentRef: "logistics",
      parentNodeRef: "parent01",
    };
    const next = {
      ...first,
      ref: "child02",
      parentNodeRef: "parent02",
      runRef: "otherRun",
    };
    const retry = {
      ...required(edges[0]),
      sourceNodeRef: first.ref,
      targetNodeRef: next.ref,
    };
    const all = [first, next];
    expect([...runGraphRetryAttempts(all, [retry])]).toEqual([
      [first.ref, 1],
      [next.ref, 2],
    ]);
    expect(runGraphContinuationTurns(all, [retry]).size).toBe(0);
    expect(
      runGraphRetryAttempts([first, { ...next, agentRef: "other" }], [retry])
        .size,
    ).toBe(0);
    expect(
      runGraphRetryAttempts(all, [
        retry,
        { ...retry, sourceNodeRef: next.ref, targetNodeRef: first.ref },
      ]).size,
    ).toBe(0);
  });

  it("нумерует явные ходы сотрудника, сохраняя раздельные имена, запуски и retry", () => {
    const first: RunNode = {
      ...required(nodes[2]),
      ref: "turn_1",
      agentRef: "agent_example",
    };
    const second: RunNode = {
      ...first,
      ref: "turn_2",
      parentNodeRef: first.ref,
    };
    const third: RunNode = {
      ...first,
      ref: "turn_3",
      parentNodeRef: second.ref,
    };
    const unrelated: RunNode = {
      ...first,
      ref: "other_agent",
      agentRef: "another_agent",
      parentNodeRef: first.ref,
    };
    const connection = (
      source: string,
      target: string,
      type: RunEdge["type"] = "CONTINUES",
    ): RunEdge => ({
      ...required(edges[0]),
      ref: `${source}_${target}`,
      sourceNodeRef: source,
      targetNodeRef: target,
      type,
    });
    const all = [first, second, third, unrelated];
    const links = [
      connection(first.ref, second.ref),
      connection(second.ref, third.ref),
      connection(first.ref, unrelated.ref),
    ];
    expect([...runGraphContinuationTurns(all, links)]).toEqual([
      [first.ref, 1],
      [second.ref, 2],
      [third.ref, 3],
    ]);
    expect(
      runGraphContinuationTurns(all, [
        connection(first.ref, second.ref, "RETRY_OF"),
      ]).size,
    ).toBe(0);
    expect(
      runGraphContinuationTurns(
        [first, { ...second, runRef: "run_other" }],
        links,
      ).size,
    ).toBe(0);
    const cyclic = [
      connection(first.ref, second.ref),
      connection(second.ref, first.ref),
    ];
    expect(
      runGraphContinuationTurns(
        [{ ...first, parentNodeRef: second.ref }, second],
        cyclic,
      ).size,
    ).toBe(0);
  });

  it("подключает возврат к ближним сторонам карточек и сохраняет исходную связь", () => {
    const returning: RunEdge = {
      ...required(edges[1]),
      ref: "callback",
      sourceNodeRef: "execution",
      targetNodeRef: "retry",
      type: "CALLBACK_TO",
    };
    const result = createRunGraphFlowElements(nodes, [...edges, returning], {
      futureRefs: new Set(),
      activeRefs: new Set(),
      nodeAccessibleLabel: (n) => n.displayName,
      edgeAccessibleLabel: (e) => e.label,
    });
    expect(result.edges.at(-1)).toMatchObject({
      source: "execution",
      target: "retry",
      sourceHandle: "return-source",
      targetHandle: "return-target",
      data: { edge: returning },
    });
  });
});
