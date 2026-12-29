import { effectScope, nextTick, reactive, ref, watch } from "vue";
import { AppProblem } from "@/shared/api/problem";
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
  it.each(["run_root", "run_root_continued", "run_child"])(
    "после возврата строки требует точное чтение, игнорирует запоздалый ответ и повторы — %s",
    async (target) => {
      vi.useFakeTimers();
      const scope = effectScope();
      const work = fixture("run_root");
      work.sessions = work.sessions.map((session) => ({
        ...session,
        runRef: "run_child",
      }));
      const denied = reactive(new Set<string>());
      const read = vi
        .fn<typeof loadLogicalWorkPage>()
        .mockResolvedValue({ items: [work], total: 1 });
      const verify = vi.fn();
      try {
        const catalog = scope.run(() =>
          useLogicalWorks(
            () => "owner",
            () => ({}),
            () => 10,
            read,
            denied,
            verify,
          ),
        );
        if (!catalog) throw new Error("Не удалось создать каталог работ");
        // Отказ получен уже после отправки запроса первой страницы.
        denied.add(target);
        await nextTick();
        expect(catalog.ready.value).toBe(true);
        expect(verify).not.toHaveBeenCalled();
        expect(catalog.items.value).toEqual([]);
        expect(catalog.total.value).toBe(0);
        await catalog.reload();
        expect(verify).toHaveBeenCalledTimes(1);
        expect(verify).toHaveBeenCalledWith(target, expect.any(AbortSignal));
        expect(catalog.items.value).toEqual([]);
        // Уведомления не должны запускать повтор для неизменной страницы.
        catalog.invalidate();
        await vi.advanceTimersByTimeAsync(500);
        expect(verify).toHaveBeenCalledTimes(1);
        read.mockResolvedValueOnce({ items: [], total: 0 });
        await catalog.reload();
        catalog.invalidate();
        await vi.advanceTimersByTimeAsync(500);
        expect(verify).toHaveBeenCalledTimes(2);
        expect(catalog.items.value).toEqual([]);
        const signal = verify.mock.calls[1]?.[1] as AbortSignal;
        catalog.invalidate();
        await vi.advanceTimersByTimeAsync(500);
        expect(verify).toHaveBeenCalledTimes(2);
        expect(signal.aborted).toBe(false);
        denied.delete(target);
        expect(catalog.items.value).toEqual([work]);
        expect(catalog.total.value).toBe(1);
        scope.stop();
        expect(signal.aborted).toBe(true);
      } finally {
        scope.stop();
        vi.useRealTimers();
      }
    },
  );

  it.each(["видима", "скрыта", "другой владелец", "отказ", "закрыта"])(
    "после 429 повторяет чтение один раз в той же области — %s",
    async (mode) => {
      vi.useFakeTimers();
      const tab = Object.assign(new EventTarget(), {
        visibilityState: "visible",
      });
      vi.stubGlobal("document", tab);
      const scope = effectScope();
      const owner = ref("owner");
      const limited = new AppProblem({
        status: 429,
        code: "RATE_LIMITED",
        kind: "unavailable",
        retryable: true,
        retryAfterSeconds: 2,
      });
      const read = vi
        .fn<typeof loadLogicalWorkPage>()
        .mockRejectedValueOnce(limited);
      if (mode === "отказ") read.mockRejectedValue(limited);
      else read.mockResolvedValue({ items: [fixture("result")], total: 1 });
      try {
        const catalog = scope.run(() =>
          useLogicalWorks(
            () => owner.value,
            () => ({}),
            () => 10,
            read,
          ),
        );
        await vi.advanceTimersByTimeAsync(1999);
        expect(read).toHaveBeenCalledTimes(1);
        if (mode === "скрыта") tab.visibilityState = "hidden";
        if (mode === "другой владелец") owner.value = "";
        if (mode === "закрыта") scope.stop();
        await vi.advanceTimersByTimeAsync(5000);
        if (mode === "скрыта") {
          expect(read).toHaveBeenCalledTimes(1);
          tab.visibilityState = "visible";
          tab.dispatchEvent(new Event("visibilitychange"));
          await vi.advanceTimersByTimeAsync(500);
        }
        if (mode === "другой владелец" || mode === "закрыта") {
          expect(read).toHaveBeenCalledTimes(1);
          expect(catalog?.items.value).toEqual([]);
          return;
        }
        expect(read).toHaveBeenCalledTimes(2);
        if (mode === "отказ") expect(catalog?.problem.value).toBe(limited);
        else expect(catalog?.items.value).toEqual([fixture("result")]);
      } finally {
        scope.stop();
        vi.unstubAllGlobals();
        vi.useRealTimers();
      }
    },
  );

  it("при возврате сети восстанавливает только прерванное чтение", async () => {
    vi.useFakeTimers();
    const browser = new EventTarget();
    vi.stubGlobal("window", browser);
    const scope = effectScope();
    const read = vi
      .fn<typeof loadLogicalWorkPage>()
      .mockRejectedValueOnce(
        new AppProblem({
          status: 0,
          code: "UNKNOWN",
          kind: "unavailable",
          retryable: true,
        }),
      )
      .mockResolvedValue({ items: [fixture("online")], total: 1 });
    try {
      const catalog = scope.run(() =>
        useLogicalWorks(
          () => "owner",
          () => ({}),
          () => 10,
          read,
        ),
      );
      await nextTick();
      expect(catalog?.problem.value?.status).toBe(0);
      browser.dispatchEvent(new Event("online"));
      browser.dispatchEvent(new Event("online"));
      await vi.advanceTimersByTimeAsync(3000);
      expect(catalog?.problem.value).toBeUndefined();
      expect(catalog?.items.value[0]?.rootRunRef).toBe("online");
      browser.dispatchEvent(new Event("online"));
      await vi.advanceTimersByTimeAsync(3000);
      expect(read).toHaveBeenCalledTimes(2);
    } finally {
      scope.stop();
      vi.unstubAllGlobals();
      vi.useRealTimers();
    }
  });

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

  it("ограничивает ожидание при непрерывном потоке и отменяет таймер предыдущей области", async () => {
    vi.useFakeTimers();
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
      for (let i = 0; i < 10; i++) {
        catalog.invalidate(1000);
        await vi.advanceTimersByTimeAsync(100);
      }
      expect(read).toHaveBeenCalledTimes(2);
      catalog.invalidate(900);
      owner.value = "other";
      await nextTick();
      expect(read).toHaveBeenCalledTimes(3);
      catalog.invalidate(500);
      await vi.advanceTimersByTimeAsync(500);
      expect(read).toHaveBeenCalledTimes(4);
      await vi.advanceTimersByTimeAsync(1000);
      expect(read).toHaveBeenCalledTimes(4);
    } finally {
      scope.stop();
      vi.useRealTimers();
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
  it("останавливает поиск чата среди 87 работ в фоне, сверяет окно с начала и закрывает его при отзыве доступа", async () => {
    vi.useFakeTimers();
    const tab = Object.assign(new EventTarget(), {
      visibilityState: "visible",
    });
    vi.stubGlobal("document", tab);
    const scope = effectScope();
    const rows = Array.from({ length: 87 }, (_, index) =>
      fixture("run_" + String(index)),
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
    try {
      const catalog = scope.run(() => {
        const current = useLogicalWorks(
          () => "owner",
          () => ({}),
          () => 20,
          read,
        );
        // Прямая ссылка раскрывает ветку выбранной работы за первой страницей.
        watch(
          [current.nextPageToken, current.loading, current.loadingMore],
          ([token, loading, more]) => {
            if (
              token &&
              !loading &&
              !more &&
              !current.problem.value &&
              !current.items.value.some((row) => row.rootRunRef === "run_86")
            )
              void current.loadMore();
          },
        );
        return current;
      });
      if (!catalog) throw new Error("Missing catalog scope");
      function visibility(state: string) {
        tab.visibilityState = state;
        tab.dispatchEvent(new Event("visibilitychange"));
      }
      visibility("hidden");
      await vi.advanceTimersByTimeAsync(1_000);
      expect(read).toHaveBeenCalledTimes(1);
      expect(catalog.items.value).toHaveLength(20);
      expect(catalog.loadingMore.value).toBe(false);
      catalog.invalidate();
      visibility("visible");
      await vi.advanceTimersByTimeAsync(401);
      expect(read.mock.calls.map(([, size, token]) => [size, token])).toEqual([
        [20, undefined],
        [40, undefined],
        [40, "40"],
        [40, "80"],
      ]);
      expect(catalog.items.value).toEqual(rows);
      read.mockClear();
      // Уходим во время обновления окна. Не продолжаем выдачу со старой
      // страницы после возврата и не применяем промежуточный набор.
      read.mockResolvedValueOnce({
        items: rows.slice(0, 40),
        total: rows.length,
        nextPageToken: "partial",
      });
      const inFlight = catalog.reload();
      visibility("hidden");
      await inFlight;
      expect(read).toHaveBeenCalledTimes(1);
      expect(catalog.items.value).toEqual(rows);
      read.mockClear();
      for (let index = 0; index < 9; index++) catalog.invalidate();
      await vi.advanceTimersByTimeAsync(1_000);
      expect(read).not.toHaveBeenCalled();
      read.mockRejectedValueOnce(
        new AppProblem({
          status: 403,
          kind: "forbidden",
          code: "FORBIDDEN",
          retryable: false,
        }),
      );
      visibility("visible");
      await vi.advanceTimersByTimeAsync(401);
      expect(read.mock.calls.map(([, size, token]) => [size, token])).toEqual([
        [87, undefined],
      ]);
      expect(catalog.items.value).toEqual([]);
      expect(catalog.total.value).toBeUndefined();
      expect(catalog.nextPageToken.value).toBeUndefined();
      expect(catalog.ready.value).toBe(false);
      expect(catalog.problem.value?.kind).toBe("forbidden");
    } finally {
      scope.stop();
      vi.unstubAllGlobals();
      vi.useRealTimers();
    }
  });

  it.each(["scope", "expired", "denied"])(
    "при возврате не продолжает прежний курсор после изменения доступа к работе (%s)",
    async (mode) => {
      vi.useFakeTimers();
      const tab = Object.assign(new EventTarget(), {
        visibilityState: "visible",
      });
      vi.stubGlobal("document", tab);
      const scope = effectScope();
      const owner = ref("owner");
      const read = vi.fn<typeof loadLogicalWorkPage>().mockResolvedValueOnce({
        items: [fixture("run_old")],
        total: 2,
        nextPageToken: "obsolete",
      });
      try {
        const catalog = scope.run(() =>
          useLogicalWorks(
            () => owner.value,
            () => ({}),
            () => 1,
            read,
          ),
        );
        if (!catalog) throw new Error("Missing catalog scope");
        await vi.advanceTimersByTimeAsync(0);
        if (mode === "scope") {
          tab.visibilityState = "hidden";
          await catalog.loadMore();
          read.mockResolvedValueOnce({ items: [fixture("run_new")], total: 1 });
          owner.value = "other";
        } else {
          const expired = mode === "expired";
          read.mockRejectedValueOnce(
            new AppProblem({
              status: expired ? 412 : 403,
              kind: expired ? "conflict" : "forbidden",
              code: expired ? "STALE_CURSOR" : "FORBIDDEN",
              retryable: false,
            }),
          );
          const page = catalog.loadMore();
          tab.visibilityState = "hidden";
          await page;
          if (expired)
            read.mockResolvedValueOnce({
              items: [fixture("run_new")],
              total: 1,
            });
        }
        await vi.advanceTimersByTimeAsync(1_000);
        expect(read).toHaveBeenCalledTimes(2);
        tab.visibilityState = "visible";
        tab.dispatchEvent(new Event("visibilitychange"));
        await vi.advanceTimersByTimeAsync(1_000);
        expect(read.mock.calls.map(([, size, token]) => [size, token])).toEqual(
          [
            [1, undefined],
            [1, mode === "scope" ? undefined : "obsolete"],
            ...(mode === "expired" ? [[2, undefined]] : []),
          ],
        );
        expect(catalog.items.value.map(({ rootRunRef }) => rootRunRef)).toEqual(
          mode === "denied" ? [] : ["run_new"],
        );
      } finally {
        scope.stop();
        vi.unstubAllGlobals();
        vi.useRealTimers();
      }
    },
  );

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
