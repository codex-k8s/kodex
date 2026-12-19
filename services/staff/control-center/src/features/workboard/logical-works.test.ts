import { effectScope, nextTick, ref } from "vue";
import { describe, expect, it, vi } from "vitest";
import type { LogicalWork } from "@/shared/api/generated/openapi/types.gen";
import {
  logicalWorkPath,
  loadLogicalWorkPage,
  useLogicalWorks,
  type LogicalWorkPage,
} from "./logical-works";

function fixture(ref: string, projectRef = "project_fixture"): LogicalWork {
  return {
    rootRunRef: ref,
    latestRunRef: `${ref}_continued`,
    executionRootRefs: [ref, `${ref}_continued`],
    projectRef,
    title: "Проверка результата",
    state: "RUNNING",
    target: {
      type: "WORKFLOW",
      ref: "workflow_fixture",
      displayName: "Проверка",
      version: 1,
    },
    initiatorName: "Владелец проекта",
    source: "CONTROL_CENTER",
    lastUsedAt: "2026-12-01T10:00:00Z",
    sessions: [
      {
        sessionRef: "session_fixture",
        runRef: `${ref}_continued`,
        title: "Рецензент",
        state: "RUNNING",
        lastUsedAt: "2026-12-01T10:00:00Z",
      },
    ],
  };
}

describe("каталог логических работ", () => {
  it("перечитывает раскрытое окно укрупнёнными страницами и сохраняет размер курсора до смены фильтра", async () => {
    const scope = effectScope();
    const query = ref("");
    const rows = Array.from({ length: 260 }, (_, i) =>
      fixture("run_" + String(i)),
    );
    const read = vi.fn<typeof loadLogicalWorkPage>((_, size, cursor) => {
      const start = Number(cursor ?? 0);
      return Promise.resolve({
        items: rows.slice(start, start + size),
        total: rows.length,
        nextPageToken:
          start + size < rows.length ? String(start + size) : undefined,
      });
    });
    const catalog = scope.run(() =>
      useLogicalWorks(
        () => "owner",
        () => ({ query: query.value }),
        () => 20,
        read,
      ),
    );
    if (!catalog) throw new Error("Missing catalog scope");
    try {
      await vi.waitFor(() => expect(catalog.ready.value).toBe(true));
      for (let i = 0; i < 3; i++) await catalog.loadMore();
      read.mockClear();
      await catalog.reload();
      await catalog.loadMore();
      expect(read.mock.calls.map(([, size, token]) => [size, token])).toEqual([
        [80, undefined],
        [80, "80"],
      ]);
      read.mockClear();
      await catalog.reload();
      await catalog.loadMore();
      expect(read.mock.calls.map(([, size, token]) => [size, token])).toEqual([
        [100, undefined],
        [100, "100"],
        [100, "200"],
      ]);
      expect(catalog.items.value).toEqual(rows);
      query.value = "другой поиск";
      await nextTick();
      expect(read.mock.calls.at(-1)?.slice(1, 3)).toEqual([20, undefined]);
    } finally {
      scope.stop();
    }
  });

  it("объединяет обновления скрытой вкладки и не переносит их на нового владельца", async () => {
    vi.useFakeTimers();
    const tab = Object.assign(new EventTarget(), {
      visibilityState: "visible",
    });
    vi.stubGlobal("document", tab);
    const scope = effectScope();
    const owner = ref("owner");
    const read = vi.fn().mockResolvedValue({ items: [], total: 0 });
    const catalog = scope.run(() =>
      useLogicalWorks(
        () => owner.value,
        () => ({}),
        () => 10,
        read,
      ),
    );
    try {
      if (!catalog) throw new Error("Missing catalog scope");
      await nextTick();
      catalog.invalidate();
      tab.visibilityState = "hidden";
      tab.dispatchEvent(new Event("visibilitychange"));
      await vi.advanceTimersByTimeAsync(1000);
      catalog.invalidate();
      await vi.advanceTimersByTimeAsync(1000);
      expect(read).toHaveBeenCalledTimes(1);
      tab.visibilityState = "visible";
      tab.dispatchEvent(new Event("visibilitychange"));
      await vi.advanceTimersByTimeAsync(1000);
      expect(read).toHaveBeenCalledTimes(2);
      tab.visibilityState = "hidden";
      catalog.invalidate();
      owner.value = "other";
      await vi.advanceTimersByTimeAsync(1000);
      expect(read).toHaveBeenCalledTimes(3);
      tab.visibilityState = "visible";
      tab.dispatchEvent(new Event("visibilitychange"));
      await vi.advanceTimersByTimeAsync(1000);
      expect(read).toHaveBeenCalledTimes(3);
    } finally {
      scope.stop();
      vi.unstubAllGlobals();
      vi.useRealTimers();
    }
  });
  it("оставляет устойчивые ссылки на работу и сессию после продолжения", () => {
    const work = fixture("run_first");
    expect(logicalWorkPath(work)).toBe(
      "/projects/project_fixture/runs/run_first",
    );
    expect(logicalWorkPath(work, undefined, true)).toBe(
      "/projects/project_fixture/runs/run_first?chat=1",
    );
    expect(logicalWorkPath(work, "session_fixture")).toBe(
      "/projects/project_fixture/runs/run_first?chat=1&sessionRef=session_fixture",
    );
  });

  it("добавляет страницы по корням и сохраняет серверный счётчик", async () => {
    const scope = effectScope();
    try {
      const read = vi
        .fn()
        .mockResolvedValueOnce({
          items: [fixture("run_first")],
          total: 7,
          nextPageToken: "page_next",
        })
        .mockResolvedValueOnce({
          items: [fixture("run_second")],
          total: 7,
          nextPageToken: "page_third",
        });
      const catalog = scope.run(() =>
        useLogicalWorks(
          () => "owner",
          () => ({
            projectRef: "project_fixture",
            mineOnly: true,
            query: "Рецензент",
          }),
          () => 1,
          read,
        ),
      );
      if (!catalog) throw new Error("Missing catalog scope");
      await vi.waitFor(() => expect(catalog.ready.value).toBe(true));
      await catalog.loadMore();
      expect(catalog.items.value.map(({ rootRunRef }) => rootRunRef)).toEqual([
        "run_first",
        "run_second",
      ]);
      expect(catalog.total.value).toBe(7);
      expect(read).toHaveBeenLastCalledWith(
        { projectRef: "project_fixture", mineOnly: true, query: "Рецензент" },
        1,
        "page_next",
        expect.any(AbortSignal),
      );
    } finally {
      scope.stop();
    }
  });

  it("сохраняет загруженное окно при обновлении корней по серверному курсору", async () => {
    const scope = effectScope();
    try {
      const read = vi
        .fn<typeof loadLogicalWorkPage>()
        .mockResolvedValueOnce({
          items: [fixture("run_first")],
          total: 2,
          nextPageToken: "old_cursor",
        })
        .mockResolvedValueOnce({ items: [fixture("run_second")], total: 2 })
        .mockResolvedValueOnce({
          items: [fixture("run_new")],
          total: 2,
          nextPageToken: "new_cursor",
        })
        .mockResolvedValueOnce({ items: [fixture("run_first")], total: 2 });
      const catalog = scope.run(() =>
        useLogicalWorks(
          () => "owner",
          () => ({}),
          () => 1,
          read,
        ),
      );
      if (!catalog) throw new Error("Missing catalog scope");
      await vi.waitFor(() => expect(catalog.ready.value).toBe(true));
      await catalog.loadMore();
      await catalog.reload();
      expect(catalog.items.value.map(({ rootRunRef }) => rootRunRef)).toEqual([
        "run_new",
        "run_first",
      ]);
      expect(read.mock.calls.map((options) => options[2])).toEqual([
        undefined,
        "old_cursor",
        undefined,
        "new_cursor",
      ]);
    } finally {
      scope.stop();
    }
  });

  it("игнорирует поздний ответ предыдущего проекта и владельца", async () => {
    const scope = effectScope();
    try {
      const owner = ref("owner_one");
      const projectRef = ref("project_one");
      let completeOld!: (page: LogicalWorkPage) => void;
      const old = new Promise<LogicalWorkPage>((resolve) => {
        completeOld = resolve;
      });
      const read = vi
        .fn<typeof loadLogicalWorkPage>()
        .mockReturnValueOnce(old)
        .mockResolvedValueOnce({
          items: [fixture("run_other", "project_two")],
          total: 1,
        });
      const catalog = scope.run(() =>
        useLogicalWorks(
          () => owner.value,
          () => ({ projectRef: projectRef.value }),
          () => 1,
          read,
        ),
      );
      if (!catalog) throw new Error("Missing catalog scope");
      owner.value = "owner_two";
      projectRef.value = "project_two";
      await nextTick();
      completeOld({ items: [fixture("run_old", "project_one")], total: 1 });
      await vi.waitFor(() =>
        expect(catalog.items.value.map(({ rootRunRef }) => rootRunRef)).toEqual(
          ["run_other"],
        ),
      );
      expect(read.mock.calls[0]?.[3].aborted).toBe(true);
    } finally {
      scope.stop();
    }
  });
});
