import { expect, type Page } from "@playwright/test";
import type { Run } from "../../src/shared/api/generated/openapi/types.gen";
import { syntheticCatalogRun, syntheticLogicalWork } from "./catalog-run";
import type { PlatformSnapshotEnvelope } from "../../src/shared/api/generated/asyncapi/PlatformSnapshotEnvelope";

export type SyntheticSnapshotReader = (
  projectRef?: string,
) => PlatformSnapshotEnvelope["snapshot"] | undefined;
export type SyntheticSnapshotInstaller = (
  kind: PlatformSnapshotEnvelope["kind"],
  read: SyntheticSnapshotReader,
) => void;

export function scopedSyntheticSnapshot(
  projectRef: string,
  read: () => PlatformSnapshotEnvelope["snapshot"],
): SyntheticSnapshotReader {
  return (scope) =>
    scope === projectRef ? structuredClone(read()) : undefined;
}

export function assertSyntheticAdaptivePageSize(value: string | null): void {
  expect(value).toMatch(/^[1-9]\d*$/);
  const size = Number(value);
  expect(size).toBeGreaterThanOrEqual(8);
  expect(size).toBeLessThanOrEqual(100);
}
export async function checkRunsCatalog(
  page: Page,
  projectRef: string,
  capture: () => Promise<void>,
  invalidate: (runs: Run[]) => void,
  installSnapshot?: SyntheticSnapshotInstaller,
): Promise<void> {
  const run = (index: number) => syntheticCatalogRun(index, projectRef);
  const firstRun = run(0);
  const active = [
    firstRun,
    ...Array.from({ length: 8 }, (_, index) => run(index + 1)),
  ];
  const terminal: Run = { ...run(20), state: "FAILED" };
  let runs = [...active, terminal];
  const queries: {
    query: string;
    cursor: string | null;
    states: string[];
    mine: string | null;
  }[] = [];
  await page.route("**/api/v1/runs?**", async (route) => {
    const params = new URL(route.request().url()).searchParams;
    if (params.get("logicalWorksOnly") !== "true") {
      await route.fulfill({
        json: { items: runs.slice(0, 6), total: runs.length },
      });
      return;
    }
    expect(params.get("projectRef")).toBe(projectRef);
    assertSyntheticAdaptivePageSize(params.get("pageSize"));
    const query = params.get("query") ?? "";
    const cursor = params.get("pageToken");
    const states = params.getAll("states");
    const mine = params.get("mineOnly");
    queries.push({ query, cursor, states, mine });
    const filtered = runs.filter(
      (item) =>
        (!states.length || states.includes(item.state)) &&
        (!mine || item.ref === firstRun.ref) &&
        (!query || (query === "Участник fixture" && item.ref === firstRun.ref)),
    );
    await route.fulfill({
      json: {
        items: [],
        works: (cursor ? filtered.slice(8) : filtered.slice(0, 8)).map(
          (item) => {
            const work = syntheticLogicalWork(item);
            return {
              ...work,
              sessions: work.sessions.map((session) => ({
                ...session,
                title: "Участник fixture",
              })),
            };
          },
        ),
        total: filtered.length,
        nextPageToken: !cursor && filtered.length > 8 ? "runs_next" : undefined,
      },
    });
  });
  installSnapshot?.(
    "RUN",
    scopedSyntheticSnapshot(projectRef, () => ({
      catalog: { runs, page: {}, gates: [], gatesPage: {} },
    })),
  );
  await page.goto(`/projects/${projectRef}/runs`);
  const board = page.locator(".runs-board");
  const rows = board
    .locator(".run-table__row")
    .filter({ hasNot: page.locator(".runs-board__child") });
  await expect(rows).toHaveCount(8);
  await expect(page.locator(".workboard-section__count")).toHaveText("10");
  const first = rows.first();
  const expand = first.getByRole("button", { name: /^Раскрыть:/ });
  await expand.click();
  const session = board.getByRole("link", {
    name: "Участник fixture",
    exact: true,
  });
  await expect(session).toHaveAttribute(
    "href",
    `/projects/${projectRef}/runs/${firstRun.ref}?chat=1&sessionRef=${firstRun.sessionRef}`,
  );
  await first.getByRole("button", { name: /^Свернуть:/ }).click();
  await expect(session).toHaveCount(0);
  await board.getByRole("button", { name: "Показать ещё" }).click();
  await expect(rows).toHaveCount(10);
  expect(queries.some((entry) => entry.cursor === "runs_next")).toBe(true);
  const geometry = await page.evaluate(() => ({
    viewport: innerWidth,
    document: document.documentElement.scrollWidth,
    overflow: Array.from(document.querySelectorAll("body *"))
      .filter(
        (element) => element.getBoundingClientRect().right > innerWidth + 1,
      )
      .slice(0, 20)
      .map((element) => ({
        tag: element.tagName,
        className: element.getAttribute("class"),
        right: Math.round(element.getBoundingClientRect().right),
      })),
  }));
  expect(
    geometry.document,
    JSON.stringify(geometry.overflow),
  ).toBeLessThanOrEqual(geometry.viewport);
  await capture();
  await page.getByRole("button", { name: "Завершённые", exact: true }).click();
  await expect(rows.locator(".runs-board__identity a")).toHaveText([
    terminal.title,
  ]);
  expect(queries.at(-1)?.states).toContain("FAILED");
  await page.getByRole("button", { name: "Активные", exact: true }).click();
  await expect(page.locator(".workboard-section__count")).toHaveText("9");
  runs = [...active, run(99), terminal];
  invalidate(runs);
  await expect(page.locator(".workboard-section__count")).toHaveText("10");
  await page.getByRole("button", { name: "Мои", exact: true }).click();
  await expect(page.locator(".workboard-section__count")).toHaveText("1");
  expect(queries.at(-1)?.mine).toBe("true");
  const search = page.getByRole("searchbox", {
    name: "Найти по названию, заданию, цели или инициатору",
    exact: true,
  });
  await search.fill("Участник fixture");
  await expect.poll(() => queries.at(-1)?.query).toBe("Участник fixture");
  await expect(rows).toHaveCount(1);
  await search.fill("No synthetic match");
  await expect.poll(() => queries.at(-1)?.query).toBe("No synthetic match");
  await expect(page.locator(".workboard-section__count")).toHaveText("0");
  await expect(rows).toHaveCount(0);
}
