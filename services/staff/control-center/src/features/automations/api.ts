import { requestSignal } from "@/shared/api/client";
import {
  commandSchedule as commandScheduleRequest,
  createSchedule as createScheduleRequest,
  deleteSchedule as deleteScheduleRequest,
  getSchedule,
  listScheduleRevisions,
  listScheduleRuns,
  listSchedules,
  saveScheduleDraft,
  publishScheduleDraft,
  restoreSchedule,
  previewSchedule,
  updateSchedule as updateScheduleRequest,
} from "@/shared/api/generated/openapi/sdk.gen";
import type {
  Schedule,
  ScheduleCommand,
  ScheduleInput,
  ScheduleRevisionPage,
  ScheduleRunOccurrencePage,
  SchedulePreviewInput,
} from "@/shared/api/generated/openapi/types.gen";
import { mutate, csrfToken, type MutationHeaders } from "@/shared/api/mutation";
import { AppProblem, asProblem, unwrap } from "@/shared/api/problem";

import {
  sameInput,
  verifyScheduleCommandReadback,
  verifyScheduleDeleteReadback,
  verifyScheduleReadback,
} from "./model";

export interface SchedulePage {
  items: Schedule[];
  nextPageToken?: string;
}

export async function loadSchedulePreview(
  body: SchedulePreviewInput,
  signal: AbortSignal,
) {
  return (
    await unwrap(
      previewSchedule({
        body,
        headers: { "X-CSRF-Token": csrfToken() },
        signal: AbortSignal.any([signal, requestSignal()]),
      }),
    )
  ).data;
}

export function mutationHeaders(headers: MutationHeaders): {
  "Idempotency-Key": string;
  "X-CSRF-Token": string;
} {
  return {
    "Idempotency-Key": headers["Idempotency-Key"],
    "X-CSRF-Token": headers["X-CSRF-Token"],
  };
}

export function versionedHeaders(headers: MutationHeaders): {
  "Idempotency-Key": string;
  "If-Match": string;
  "X-CSRF-Token": string;
} {
  if (!headers["If-Match"])
    throw new Error("Schedule version header is unavailable");
  return { ...mutationHeaders(headers), "If-Match": headers["If-Match"] };
}

export async function loadSchedulePage(
  projectRef: string,
  query: string,
  pageToken?: string,
  signal: AbortSignal = requestSignal(),
  pageSize = 20,
): Promise<SchedulePage> {
  return (
    await unwrap(
      listSchedules({
        path: { projectRef },
        query: {
          pageSize,
          ...(query.trim() ? { query: query.trim() } : {}),
          ...(pageToken ? { pageToken } : {}),
        },
        signal,
      }),
    )
  ).data;
}

export async function readSchedule(
  scheduleRef: string,
  signal: AbortSignal = requestSignal(),
): Promise<Schedule> {
  return (
    await unwrap(
      getSchedule({ path: { scheduleRef }, signal: requestSignal(signal) }),
    )
  ).data;
}

export async function saveSchedule(
  projectRef: string,
  input: ScheduleInput,
  current?: Schedule,
): Promise<Schedule> {
  const mutation = current
    ? await mutate(
        (headers) =>
          updateScheduleRequest({
            path: { scheduleRef: current.ref },
            body: input,
            headers: versionedHeaders(headers),
            signal: requestSignal(),
          }),
        current.version,
      )
    : await mutate((headers) =>
        createScheduleRequest({
          path: { projectRef },
          body: input,
          headers: mutationHeaders(headers),
          signal: requestSignal(),
        }),
      );
  return verifyScheduleReadback(
    input,
    mutation.data,
    await readSchedule(mutation.data.ref),
  );
}

export async function commandSchedule(
  schedule: Schedule,
  action: ScheduleCommand["action"],
): Promise<Schedule> {
  const mutation = await mutate(
    (headers) =>
      commandScheduleRequest({
        path: { scheduleRef: schedule.ref },
        body: { action },
        headers: versionedHeaders(headers),
        signal: requestSignal(),
      }),
    schedule.version,
  );
  return verifyScheduleCommandReadback(
    mutation.data,
    await readSchedule(mutation.data.ref),
  );
}

export async function removeSchedule(schedule: Schedule): Promise<Schedule> {
  const mutation = await mutate(
    (headers) =>
      deleteScheduleRequest({
        path: { scheduleRef: schedule.ref },
        headers: versionedHeaders(headers),
        signal: requestSignal(),
      }),
    schedule.version,
  );
  const readback = await readSchedule(mutation.data.ref)
    .then((value) => ({ kind: "found" as const, schedule: value }))
    .catch((error: unknown) => {
      const problem = asProblem(error);
      if (problem.kind === "not-found") return { kind: "not-found" as const };
      throw problem;
    });
  return verifyScheduleDeleteReadback(mutation.data, readback);
}

export async function loadScheduleRevisionPage(
  scheduleRef: string,
  pageToken?: string,
  signal: AbortSignal = requestSignal(),
  pageSize = 20,
): Promise<ScheduleRevisionPage> {
  return (
    await unwrap(
      listScheduleRevisions({
        path: { scheduleRef },
        query: {
          pageSize,
          ...(pageToken ? { pageToken } : {}),
        },
        signal,
      }),
    )
  ).data;
}

export async function loadScheduleRunPage(
  scheduleRef: string,
  pageToken?: string,
  signal: AbortSignal = requestSignal(),
  pageSize = 20,
): Promise<ScheduleRunOccurrencePage> {
  const page = (
    await unwrap(
      listScheduleRuns({
        path: { scheduleRef },
        query: {
          pageSize,
          ...(pageToken ? { pageToken } : {}),
        },
        signal,
      }),
    )
  ).data;
  if (
    page.items.some(
      (occurrence) =>
        occurrence.scheduleRef !== scheduleRef ||
        !occurrence.scheduleRevisionRef ||
        !Number.isSafeInteger(occurrence.scheduleRevision) ||
        occurrence.scheduleRevision < 1 ||
        !occurrence.run.ref,
    )
  )
    throw new AppProblem({
      status: 502,
      code: "SCHEDULE_RUN_OCCURRENCE_MISMATCH",
      retryable: true,
      kind: "unavailable",
    });
  return page;
}

function scheduleMismatch(): never {
  throw new AppProblem({
    status: 502,
    code: "SCHEDULE_READBACK_MISMATCH",
    retryable: false,
    kind: "unavailable",
  });
}
function scheduleDraftPath(item: Schedule) {
  return { projectRef: item.projectRef, scheduleRef: item.ref };
}
async function changedSchedule(previous: Schedule, mutated: Schedule) {
  if (
    previous.ref !== mutated.ref ||
    previous.projectRef !== mutated.projectRef ||
    mutated.version <= previous.version
  )
    scheduleMismatch();
  const result = await readSchedule(mutated.ref);
  if (
    result.projectRef !== previous.projectRef ||
    result.version !== mutated.version
  )
    scheduleMismatch();
  return result;
}
export async function keepDraft(item: Schedule, body: ScheduleInput) {
  const mutation = await mutate(
    (headers) =>
      saveScheduleDraft({
        path: scheduleDraftPath(item),
        body,
        headers: versionedHeaders(headers),
        signal: requestSignal(),
      }),
    item.version,
  );
  const result = await changedSchedule(item, mutation.data);
  if (
    !result.draft ||
    !sameInput(result.draft, body) ||
    result.currentRevision.ref !== item.currentRevision.ref ||
    result.currentRevision.digest !== item.currentRevision.digest ||
    result.state !== item.state
  )
    scheduleMismatch();
  return result;
}
export async function publishDraft(item: Schedule) {
  if (!item.draft) scheduleMismatch();
  const mutation = await mutate(
    (headers) =>
      publishScheduleDraft({
        path: scheduleDraftPath(item),
        headers: versionedHeaders(headers),
        signal: requestSignal(),
      }),
    item.version,
  );
  const result = await changedSchedule(item, mutation.data);
  if (
    result.draft ||
    result.currentRevision.revision <= item.currentRevision.revision
  )
    scheduleMismatch();
  return verifyScheduleReadback(item.draft, mutation.data, result);
}
export async function restoreCopy(item: Schedule, name: string) {
  const mutation = await mutate(
    (headers) =>
      restoreSchedule({
        path: scheduleDraftPath(item),
        body: { name },
        headers: versionedHeaders(headers),
        signal: requestSignal(),
      }),
    item.version,
  );
  if (
    mutation.data.ref === item.ref ||
    mutation.data.projectRef !== item.projectRef
  )
    scheduleMismatch();
  const result = verifyScheduleCommandReadback(
    mutation.data,
    await readSchedule(mutation.data.ref),
  );
  if (
    result.projectRef !== item.projectRef ||
    result.name !== name ||
    result.state !== "PAUSED" ||
    result.nextRunAt
  )
    scheduleMismatch();
  return result;
}
