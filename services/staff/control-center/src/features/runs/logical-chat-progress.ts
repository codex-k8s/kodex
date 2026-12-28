import { reduceRunEvent } from "@/features/platform/run-reducer";
import type { Run, RunEvent } from "@/shared/api/generated/openapi/types.gen";
import type { ChatExecutionHistory } from "./logical-chat";

// В общей области отделяем изменения списка работ проекта от счётчиков
// токенов, версий графа и замены объектов теми же данными при переподключении.
export function workCatalogKey(
  projectRef: string | undefined,
  runs: Run[],
  options?: { trackQueue: boolean },
): string {
  return JSON.stringify(
    runs
      .filter((run) => run.projectRef === projectRef)
      .map((run) => [
        run.ref,
        run.rootRunRef,
        run.sessionRef,
        run.state,
        options?.trackQueue ? run.queueReason : null,
        run.title,
        run.target.ref,
        run.target.version,
      ]),
  );
}

// Граф и журнал принадлежат одному подтверждённому корню. Применяем лишь
// непрерывный прогресс. Переходы, смена состава или пропуск требуют чтения.
export function advanceChatProgress(
  current: ChatExecutionHistory,
  through: number,
  bucket?: Record<number, RunEvent>,
): ChatExecutionHistory | undefined {
  const ref = current.run.ref;
  if (
    !bucket ||
    current.graph.runRef !== ref ||
    current.run.rootRunRef !== ref ||
    !Number.isSafeInteger(through) ||
    through <= current.graph.sequence ||
    (current.events.at(-1)?.sequence ?? 0) !== current.graph.sequence
  )
    return;
  const run = { ...current.run };
  const graph = {
    ...current.graph,
    nodes: [...current.graph.nodes],
    edges: [...current.graph.edges],
  };
  const events = [...current.events];
  const refs = new Set(events.map((event) => event.ref));
  const projection = {
    runs: { [ref]: run },
    graphs: { [ref]: graph },
    events: {},
    gates: {},
    artifacts: {},
  };
  for (let cursor = graph.sequence + 1; cursor <= through; cursor++) {
    const event = bucket[cursor];
    if (
      !event ||
      event.runRef !== ref ||
      event.sequence !== cursor ||
      refs.has(event.ref) ||
      (event.type !== "TURN_PROGRESS" &&
        event.type !== "TOOL_CALL_RECORDED" &&
        event.type !== "PLAN_UPDATED") ||
      event.run.state !== run.state ||
      event.run.version < run.version ||
      event.edge ||
      event.gate ||
      event.incident ||
      event.artifact ||
      (event.node &&
        !current.graph.nodes.some(
          (node) =>
            node.ref === event.node?.ref &&
            node.runRef === event.node.runRef &&
            node.state === event.node.state &&
            node.attempt === event.node.attempt,
        )) ||
      reduceRunEvent(projection, event) !== "applied"
    )
      return;
    refs.add(event.ref);
    events.push(event);
  }
  return { run, graph, events };
}

// Любой инструмент может получить подробности, доступные только инициатору.
// WebSocket передаёт уведомление, а историю запрашиваем с текущими правами.
export function needsToolDetails(event: RunEvent): boolean {
  return !!event.toolCall;
}

const fileTools = new Set([
  "read_file",
  "search_files",
  "get_file_manifest",
  "get_file_metadata",
  "preview_file",
]);

export function fileActivity(event: RunEvent): boolean {
  return !!event.toolCall && fileTools.has(event.toolCall.tool);
}

// При отзыве удаляем из отображаемой строки всё, что требует нового чтения.
export function withoutToolDetails(event: RunEvent): RunEvent {
  if (!event.toolCall) return event;
  if (fileActivity(event)) {
    return {
      ...event,
      toolCall: {
        ...event.toolCall,
        grantRef: undefined,
        safeResult: "",
        safeParameters: { activityRefreshing: true },
      },
    };
  }
  const safeParameters = { ...event.toolCall.safeParameters };
  // Пока проверяются права, сохраняем только факт отображения строки.
  // Повторная проверка не должна превращать её в скрытое служебное событие.
  if (safeParameters.userActivity) safeParameters.activityRefreshing = true;
  delete safeParameters.searchActivity;
  delete safeParameters.workspaceActivity;
  delete safeParameters.userActivity;
  return { ...event, toolCall: { ...event.toolCall, safeParameters } };
}

// При изменении прав на файлы оставляем в чате другие результаты и ввод.
export function withoutFileDetails(
  entry: ChatExecutionHistory,
): ChatExecutionHistory {
  return {
    ...entry,
    events: entry.events.map((event) =>
      fileActivity(event) ? withoutToolDetails(event) : event,
    ),
  };
}

// В журнале достаточно перечитать часть от первого файлового события.
export function beforeFileDetails(
  entry: ChatExecutionHistory,
): ChatExecutionHistory {
  const first = entry.events.findIndex(fileActivity);
  return first < 0 ? entry : { ...entry, events: entry.events.slice(0, first) };
}
