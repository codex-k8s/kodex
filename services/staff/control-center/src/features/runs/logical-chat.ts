import {
  getRun,
  getRunGraph,
  listRunEvents,
  listRuns,
} from "@/shared/api/generated/openapi/sdk.gen";
import type {
  LogicalWork,
  Run,
  RunEvent,
  RunGraph,
} from "@/shared/api/generated/openapi/types.gen";
import { requestSignal } from "@/shared/api/client";
import { unwrap } from "@/shared/api/problem";
import { readWithRetry } from "@/shared/api/read-retry";

import { assertRunOwner } from "./run-owner";

const chatReadDelays = [0, 1_000, 2_000] as const;
// Один корень требует граф, журнал и отдельные проверки прав на вложения.
// Число сообщений в нём может быть любым.
export const chatHistoryPageSize = 4;

export interface ChatExecutionHistory {
  run: Run;
  graph: RunGraph;
  events: RunEvent[];
}

export interface LogicalChatSnapshot {
  work: LogicalWork;
  executions: ChatExecutionHistory[];
}

// Адрес чата остаётся у первой работы. Статус и граф относятся к текущему
// выполнению. Выбор получателей в поле отправки не меняет контекст шапки.
export function chatHeaderContext(
  snapshot: LogicalChatSnapshot,
  sessionRef?: string,
  recipient?: Run,
) {
  const { work, executions } = snapshot;
  const session = sessionRef
    ? work.sessions.find((item) => item.sessionRef === sessionRef)
    : undefined;
  if (sessionRef && !session) return;
  const state = session?.state ?? work.state;
  const root = session
    ? recipient?.ref === session.runRef && recipient.sessionRef === sessionRef
      ? recipient.rootRunRef
      : session.runRef
    : work.latestRunRef;
  const latest = executions.find(({ run }) => run.ref === root);
  // Сводное состояние может определять ещё работающая параллельная ветка.
  const active = ["QUEUED", "CANCELLING", "WAITING_HUMAN", "RUNNING"].includes(
    state,
  );
  const matching = active
    ? executions.filter(({ run }) => run.state === state)
    : [];
  const execution =
    !session && active && latest?.run.state !== state
      ? (matching.at(-1) ?? latest)
      : latest;
  // Команда физического корня затрагивает весь граф. Не предлагаем её
  // для дочерней сессии, при расхождении снимков или нескольких активных ветках.
  const commandRun =
    execution &&
    execution.run.state === state &&
    (session ? session.runRef === execution.run.ref : matching.length <= 1)
      ? execution.run
      : undefined;
  return { state, execution, commandRun };
}

export async function readLogicalChat(
  anchor: Run,
  organizationRef: string,
  debug: boolean,
  signal: AbortSignal,
  previous?: LogicalChatSnapshot,
  unchanged?: (entry: ChatExecutionHistory) => boolean,
  depth = chatHistoryPageSize,
): Promise<LogicalChatSnapshot> {
  assertRunOwner(anchor, organizationRef);
  const { data } = await readWithRetry(
    () =>
      unwrap(
        listRuns({
          query: {
            logicalWorksOnly: true,
            workRef: anchor.rootRunRef,
            projectRef: anchor.projectRef,
          },
          signal: requestSignal(signal),
        }),
      ),
    chatReadDelays,
    signal,
  );
  const work = data.works?.[0];
  if (
    !work ||
    data.works?.length !== 1 ||
    work.projectRef !== anchor.projectRef ||
    !work.executionRootRefs.includes(anchor.rootRunRef) ||
    !work.executionRootRefs.includes(work.rootRunRef) ||
    work.executionRootRefs.at(-1) !== work.latestRunRef ||
    (work.earliestActiveRootRef &&
      !work.executionRootRefs.includes(work.earliestActiveRootRef)) ||
    new Set(work.executionRootRefs).size !== work.executionRootRefs.length ||
    new Set(work.sessions.map((session) => session.sessionRef)).size !==
      work.sessions.length
  )
    throw new Error("Logical work response has an invalid identity");

  const cached = new Map(
    (previous?.work.rootRunRef === work.rootRunRef
      ? previous.executions
      : []
    ).map((execution) => [execution.run.ref, execution]),
  );
  const executions: ChatExecutionHistory[] = [];
  // Пока работа идёт, изменения очереди и текущего хода не затрагивают
  // историю уже завершённых исполнений. Состав работы всегда берём с сервера.
  const active = ["QUEUED", "CANCELLING", "WAITING_HUMAN", "RUNNING"].includes(
    work.state,
  );
  // Не теряем прочитанную часть при новой досылке. Если нет точной границы
  // активных веток, загружаем их все до выбора адресата команд.
  const roots = work.executionRootRefs;
  const previousFirst =
    previous?.work.rootRunRef === work.rootRunRef
      ? previous.executions[0]?.run.ref
      : undefined;
  const first = Math.max(
    0,
    Math.min(
      roots.length - depth,
      previousFirst && roots.includes(previousFirst)
        ? roots.indexOf(previousFirst)
        : roots.length,
      active ? roots.indexOf(work.earliestActiveRootRef ?? "") : roots.length,
    ),
  );
  // При завершении повторно проверяем все графы. Последующие сигналы
  // соседних работ не должны запускать ту же проверку на каждый сигнал.
  // Ручное обновление, возврат, переподключение и отзыв прав по-прежнему
  // запрашивают всю историю без предиката unchanged.
  const alreadyChecked =
    previous?.work.state === work.state &&
    previous.work.latestRunRef === work.latestRunRef &&
    previous.work.lastUsedAt === work.lastUsedAt &&
    previous.work.executionRootRefs.length === work.executionRootRefs.length &&
    work.executionRootRefs.every(
      (ref, i) => previous.work.executionRootRefs[i] === ref,
    );
  const sessionRuns = new Set(work.sessions.map((session) => session.runRef));
  const readExecution = (ref: string) => {
    const entry = cached.get(ref);
    if (
      (active || alreadyChecked) &&
      entry &&
      unchanged &&
      ref !== work.latestRunRef &&
      !sessionRuns.has(ref) &&
      entry.run.projectRef === work.projectRef &&
      entry.run.rootRunRef === ref &&
      entry.graph.runRef === ref &&
      ["SUCCEEDED", "FAILED", "CANCELLED"].includes(entry.run.state) &&
      (entry.events.at(-1)?.sequence ?? 0) === entry.graph.sequence &&
      entry.run.lastEventSequence === entry.graph.sequence &&
      unchanged(entry)
    ) {
      assertRunOwner(entry.run, organizationRef);
      return Promise.resolve(entry);
    }
    return readChatExecutionHistory(
      ref,
      work.projectRef,
      organizationRef,
      debug,
      signal,
      entry,
    );
  };
  // Чтение графа может повлечь чтение журнала. Оставляем место в очереди
  // браузера для событий, загрузки вложений и других открытых вкладок.
  const parallelReads = 2;
  for (
    let offset = first;
    offset < work.executionRootRefs.length;
    offset += parallelReads
  ) {
    const rootRefs = work.executionRootRefs.slice(
      offset,
      offset + parallelReads,
    );
    executions.push(...(await Promise.all(rootRefs.map(readExecution))));
  }
  return { work, executions };
}

export async function readChatExecutionHistory(
  ref: string,
  projectRef: string | undefined,
  organizationRef: string,
  debug: boolean,
  signal: AbortSignal,
  previous?: ChatExecutionHistory,
): Promise<ChatExecutionHistory> {
  const path = { runRef: ref };
  const { data: workspace } = await readWithRetry(
    () =>
      unwrap(
        getRunGraph({
          path,
          signal: requestSignal(signal),
        }),
      ),
    chatReadDelays,
    signal,
  );
  const { run, graph } = workspace;
  assertRunOwner(run, organizationRef);
  if (
    run.ref !== ref ||
    run.rootRunRef !== ref ||
    run.projectRef !== projectRef ||
    graph.runRef !== ref ||
    !Number.isSafeInteger(graph.sequence) ||
    graph.sequence < 0 ||
    graph.sequence < (previous?.graph.sequence ?? 0)
  )
    throw new Error("Run chat history scope changed");

  const events = await readChatEvents(
    ref,
    graph.sequence,
    debug,
    signal,
    previous?.events,
  );
  return { run, graph, events };
}

export async function readChatEvents(
  ref: string,
  through: number,
  debug: boolean,
  signal: AbortSignal,
  previous: readonly RunEvent[] = [],
): Promise<RunEvent[]> {
  const path = { runRef: ref };
  const events = [...previous];
  const seen = new Set(events.map((event) => event.ref));
  let cursor = events.at(-1)?.sequence ?? 0;
  while (cursor < through) {
    const { data: page } = await readWithRetry(
      () =>
        unwrap(
          listRunEvents({
            path,
            query: {
              afterSequence: cursor,
              limit: 500,
              ...(debug ? { debug } : {}),
            },
            signal: requestSignal(signal),
          }),
        ),
      chatReadDelays,
      signal,
    );
    const before = cursor;
    for (const event of page.items) {
      if (event.sequence > through) break;
      if (
        event.sequence !== cursor + 1 ||
        event.runRef !== ref ||
        event.run.ref !== ref ||
        seen.has(event.ref)
      )
        throw new Error("Run chat history is inconsistent");
      events.push(event);
      seen.add(event.ref);
      cursor = event.sequence;
    }
    if (cursor < through && (page.complete || cursor === before))
      throw new Error("Run chat history ended before its snapshot");
  }
  return events;
}

export async function readChatRecipient(
  snapshot: LogicalChatSnapshot,
  sessionRef: string,
  organizationRef: string,
  signal: AbortSignal,
): Promise<Run> {
  const session = snapshot.work.sessions.find(
    (entry) => entry.sessionRef === sessionRef,
  );
  if (!session) throw new Error("Run chat recipient was removed");
  const { data: run } = await unwrap(
    getRun({
      path: { runRef: session.runRef },
      signal: requestSignal(signal),
    }),
  );
  assertRunOwner(run, organizationRef);
  if (
    run.ref !== session.runRef ||
    run.sessionRef !== sessionRef ||
    run.projectRef !== snapshot.work.projectRef ||
    !snapshot.work.executionRootRefs.includes(run.rootRunRef)
  )
    throw new Error("Run chat recipient scope changed");
  return run;
}
