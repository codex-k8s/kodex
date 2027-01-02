import { scheduleRevisionFixture } from "@/test-utils/schedule-revision-fixture";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type {
  Run,
  Schedule,
  ScheduleInput,
  ScheduleRevision,
  ScheduleRunOccurrence,
} from "@/shared/api/generated/openapi/types.gen";

const mocks = vi.hoisted(() => ({
  command: vi.fn(),
  create: vi.fn(),
  delete: vi.fn(),
  get: vi.fn(),
  list: vi.fn(),
  revisions: vi.fn(),
  runs: vi.fn(),
  update: vi.fn(),
  saveDraft: vi.fn(),
  publishDraft: vi.fn(),
  restore: vi.fn(),
}));

vi.mock("@/shared/api/generated/openapi/sdk.gen", () => ({
  commandSchedule: mocks.command,
  createSchedule: mocks.create,
  deleteSchedule: mocks.delete,
  getSchedule: mocks.get,
  listScheduleRevisions: mocks.revisions,
  listScheduleRuns: mocks.runs,
  listSchedules: mocks.list,
  updateSchedule: mocks.update,
  saveScheduleDraft: mocks.saveDraft,
  publishScheduleDraft: mocks.publishDraft,
  restoreSchedule: mocks.restore,
}));
vi.mock("@/shared/api/client", () => ({
  requestSignal: () => new AbortController().signal,
}));

import {
  commandSchedule,
  loadSchedulePage,
  loadScheduleRevisionPage,
  loadScheduleRunPage,
  removeSchedule,
  saveSchedule,
  keepDraft,
  publishDraft,
  restoreCopy,
} from "./api";

const input: ScheduleInput = {
  name: "Ежедневная сводка",
  targetRef: "agent_sales",
  targetType: "AGENT",
  preset: "DAILY",
  timeOfDay: "09:00",
  timezone: "Europe/Saratov",
  input: { task: "Подготовить сводку" },
  sessionPolicy: "NEW_EACH_RUN",
  notificationPolicy: "CONTROL_CENTER_ONLY",
  dstGapPolicy: "SHIFT_FORWARD",
  dstFoldPolicy: "RUN_ONCE_EARLIEST",
  misfirePolicy: "COALESCE",
  overlapPolicy: "FORBID",
  automationText: "",
  promptInputs: {},
};

function revision(value = 4): ScheduleRevision {
  return scheduleRevisionFixture(input, value, String(value).repeat(64));
}

function schedule(overrides: Partial<Schedule> = {}): Schedule {
  return {
    ref: "schedule_daily",
    version: 4,
    projectRef: "project_sales",
    name: input.name,
    target: revision().target,
    state: "ACTIVE",
    preset: input.preset,
    timeOfDay: input.timeOfDay,
    timezone: input.timezone,
    input: input.input,
    sessionPolicy: input.sessionPolicy,
    notificationPolicy: input.notificationPolicy,
    dstGapPolicy: "SHIFT_FORWARD",
    dstFoldPolicy: "RUN_ONCE_EARLIEST",
    misfirePolicy: "COALESCE",
    overlapPolicy: "FORBID",
    automationText: "",
    promptInputs: {},
    targetVersion: 2,
    targetDigest: "b".repeat(64),
    cronExpression: "0 9 * * *",
    currentRevision: revision(),
    nextActions: ["EDIT", "DISABLE", "ARCHIVE", "DELETE"],
    ...overrides,
  };
}

function response<T>(data: T, status = 200) {
  return { data, response: new Response(null, { status }) };
}

function occurrence(
  overrides: Partial<ScheduleRunOccurrence> = {},
): ScheduleRunOccurrence {
  return {
    scheduleRef: "schedule_daily",
    scheduleRevisionRef: "schedule_revision_4",
    scheduleRevision: 4,
    run: { ref: "run_1" } as Run,
    ...overrides,
  };
}

describe("automation API boundary", () => {
  beforeEach(() => {
    Object.values(mocks).forEach((mock) => mock.mockReset());
    vi.stubGlobal("document", {
      cookie: `__Host-kodex-csrf=${"a".repeat(43)}`,
    });
  });

  it("сохраняет отдельный черновик с точной активной редакцией", async () => {
    const draft = { ...input, name: "Новая сводка" };
    const saved = schedule({ draft, version: 5 });
    mocks.saveDraft.mockResolvedValue(response(saved));
    mocks.get.mockResolvedValue(response(saved));
    await expect(keepDraft(schedule(), draft)).resolves.toEqual(saved);
    expect(mocks.saveDraft.mock.calls[0]?.[0]).toMatchObject({
      path: { projectRef: saved.projectRef, scheduleRef: saved.ref },
      headers: { "If-Match": '"4"' },
      body: draft,
    });
    expect(mocks.publishDraft).not.toHaveBeenCalled();
    mocks.get.mockResolvedValue(
      response({ ...saved, currentRevision: revision(5) }),
    );
    await expect(keepDraft(schedule(), draft)).rejects.toMatchObject({
      code: "SCHEDULE_READBACK_MISMATCH",
    });
  });
  it("подтверждает публикацию по новой редакции и отсутствию черновика", async () => {
    const before = schedule({ draft: input, nextActions: ["PUBLISH"] });
    const result = schedule({ version: 5, currentRevision: revision(5) });
    mocks.publishDraft.mockResolvedValue(response(result));
    mocks.get.mockResolvedValue(response(result));
    await expect(publishDraft(before)).resolves.toEqual(result);
    mocks.get.mockResolvedValue(response({ ...result, draft: input }));
    await expect(publishDraft(before)).rejects.toMatchObject({
      code: "SCHEDULE_READBACK_MISMATCH",
    });
    expect(mocks.update).not.toHaveBeenCalled();
  });
  it("при восстановлении допускает только отдельную копию на паузе", async () => {
    const archived = schedule({ state: "ARCHIVED", nextActions: ["RESTORE"] });
    const copy = schedule({
      state: "PAUSED",
      ref: "schedule_copy",
      name: "Копия",
    });
    mocks.restore.mockResolvedValue(response(copy));
    mocks.get.mockResolvedValue(response(copy));
    await expect(restoreCopy(archived, copy.name)).resolves.toEqual(copy);
    expect(mocks.restore.mock.calls[0]?.[0]).toMatchObject({
      path: { projectRef: archived.projectRef, scheduleRef: archived.ref },
      headers: { "If-Match": '"4"' },
      body: { name: copy.name },
    });
    const enabled = { ...copy, state: "ACTIVE" };
    mocks.restore.mockResolvedValue(response(enabled));
    mocks.get.mockResolvedValue(response(enabled));
    await expect(restoreCopy(archived, copy.name)).rejects.toMatchObject({
      code: "SCHEDULE_READBACK_MISMATCH",
    });
  });
  it("передаёт server-side query и cursor списка", async () => {
    mocks.list.mockResolvedValue(
      response({ items: [schedule()], nextPageToken: "next_schedule" }),
    );

    const page = await loadSchedulePage(
      "project_sales",
      "  сводка  ",
      "cursor_schedule",
    );

    expect(page.nextPageToken).toBe("next_schedule");
    expect(mocks.list).toHaveBeenCalledWith(
      expect.objectContaining({
        path: { projectRef: "project_sales" },
        query: {
          pageSize: 20,
          pageToken: "cursor_schedule",
          query: "сводка",
        },
      }),
    );
  });

  it("обновляет по OCC и возвращает только authoritative GET readback", async () => {
    const current = schedule();
    const updated = schedule({
      version: 5,
      targetVersion: 2,
      targetDigest: "b".repeat(64),
      cronExpression: "0 9 * * *",
      currentRevision: revision(5),
    });
    mocks.update.mockResolvedValue(response(updated));
    mocks.get.mockResolvedValue(response(updated));

    const result = await saveSchedule(current.projectRef, input, current);

    expect(result).toEqual(updated);
    expect(mocks.update.mock.calls[0]?.[0]).toMatchObject({
      body: input,
      headers: { "If-Match": '"4"' },
      path: { scheduleRef: current.ref },
    });
    expect(mocks.get).toHaveBeenCalledWith(
      expect.objectContaining({ path: { scheduleRef: current.ref } }),
    );
  });

  it("отклоняет несовпавший readback после update", async () => {
    const updated = schedule({
      version: 5,
      targetVersion: 2,
      targetDigest: "b".repeat(64),
      cronExpression: "0 9 * * *",
      currentRevision: revision(5),
    });
    mocks.update.mockResolvedValue(response(updated));
    mocks.get.mockResolvedValue(
      response(schedule({ version: 5, name: "Чужая автоматизация" })),
    );

    await expect(
      saveSchedule("project_sales", input, schedule()),
    ).rejects.toMatchObject({ code: "SCHEDULE_READBACK_MISMATCH" });
  });

  it("выполняет lifecycle-команду с OCC и сохраняет immutable revision", async () => {
    const paused = schedule({
      version: 5,
      state: "PAUSED",
      nextActions: ["EDIT", "ENABLE", "ARCHIVE", "DELETE"],
    });
    mocks.command.mockResolvedValue(response(paused));
    mocks.get.mockResolvedValue(response(paused));

    const result = await commandSchedule(schedule(), "PAUSE");

    expect(result.state).toBe("PAUSED");
    expect(result.currentRevision.ref).toBe(schedule().currentRevision.ref);
    expect(mocks.command.mock.calls[0]?.[0]).toMatchObject({
      body: { action: "PAUSE" },
      headers: { "If-Match": '"4"' },
    });
  });

  it("terminal delete подтверждает DELETED через exact readback", async () => {
    const deleted = schedule({
      version: 5,
      state: "DELETED",
      nextActions: ["OPEN"],
    });
    mocks.delete.mockResolvedValue(response(deleted));
    mocks.get.mockResolvedValue({
      error: { code: "NOT_FOUND", status: 404 },
      response: new Response(undefined, { status: 404 }),
    });

    const result = await removeSchedule(schedule());

    expect(result.state).toBe("DELETED");
    expect(mocks.delete.mock.calls[0]?.[0]).toMatchObject({
      headers: { "If-Match": '"4"' },
      path: { scheduleRef: "schedule_daily" },
    });
  });

  it("страницы revisions и runs запрашивает по exact schedule ref и cursor", async () => {
    mocks.revisions.mockResolvedValue(
      response({ items: [revision()], nextPageToken: "revision_cursor" }),
    );
    mocks.runs.mockResolvedValue(
      response({ items: [occurrence()], nextPageToken: "run_cursor" }),
    );

    await loadScheduleRevisionPage("schedule_daily", "revision_before");
    const page = await loadScheduleRunPage("schedule_daily", "run_before");

    expect(mocks.revisions).toHaveBeenCalledWith(
      expect.objectContaining({
        path: { scheduleRef: "schedule_daily" },
        query: { pageSize: 20, pageToken: "revision_before" },
      }),
    );
    expect(mocks.runs).toHaveBeenCalledWith(
      expect.objectContaining({
        path: { scheduleRef: "schedule_daily" },
        query: { pageSize: 20, pageToken: "run_before" },
      }),
    );
    expect(page.items[0]).toMatchObject({
      scheduleRef: "schedule_daily",
      scheduleRevisionRef: "schedule_revision_4",
      scheduleRevision: 4,
      run: { ref: "run_1" },
    });
  });

  it("закрыто отклоняет run occurrence другой автоматики или без exact revision", async () => {
    mocks.runs.mockResolvedValueOnce(
      response({
        items: [occurrence({ scheduleRef: "schedule_other" })],
        nextPageToken: "",
      }),
    );

    await expect(loadScheduleRunPage("schedule_daily")).rejects.toMatchObject({
      code: "SCHEDULE_RUN_OCCURRENCE_MISMATCH",
    });

    mocks.runs.mockResolvedValueOnce(
      response({
        items: [occurrence({ scheduleRevisionRef: "" })],
        nextPageToken: "",
      }),
    );

    await expect(loadScheduleRunPage("schedule_daily")).rejects.toMatchObject({
      code: "SCHEDULE_RUN_OCCURRENCE_MISMATCH",
    });
  });
});
