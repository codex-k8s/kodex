import { useI18n } from "vue-i18n";
import type {
  TemplateVariableLoader,
  TemplateVariableLoadRequest,
} from "./api";
import { useServerMessage } from "@/shared/ui/server-message";

// Только подписи. Набор переменных, типы, значения и доступ определяет сервер.
type Label = readonly [ru: string, en: string];
const labels = new Map<string, Label>([
  ["agent.name", ["Имя текущего ИИ-сотрудника", "Current AI employee’s name"]],
  ["agent.purpose", ["Назначение сотрудника", "Employee purpose"]],
  [
    "agent.description",
    ["Описание роли сотрудника", "Employee role description"],
  ],
  ["agent.ref", ["Идентификатор сотрудника", "Employee ID"]],
  ["automation.ref", ["Идентификатор автоматизации", "Automation ID"]],
  ["user.name", ["Имя инициатора", "Initiator’s name"]],
  ["user.ref", ["Идентификатор инициатора", "Initiator ID"]],
  [
    "user.locale",
    [
      "Язык интерфейса инициатора при отправке запроса, если передан",
      "Initiator’s interface language at submission, if supplied",
    ],
  ],
  [
    "installation.locale",
    [
      "Базовый язык интерфейса установки",
      "Default interface language of the installation",
    ],
  ],
  ["organization.name", ["Название организации", "Organization name"]],
  ["organization.ref", ["Идентификатор организации", "Organization ID"]],
  ["project.name", ["Название проекта", "Project name"]],
  ["project.ref", ["Идентификатор проекта", "Project ID"]],
  ["project.locale", ["Язык проекта", "Project language"]],
  [
    "environment.ref",
    ["Идентификатор рабочего окружения", "Runtime environment ID"],
  ],
  [
    "runtime.environment.ref",
    ["Идентификатор опубликованного окружения", "Published environment ID"],
  ],
  [
    "runtime.environment.image.reference",
    ["Точная ссылка на образ окружения", "Exact runtime image reference"],
  ],
  [
    "runtime.environment.image.digest",
    ["Хеш образа окружения", "Runtime image digest"],
  ],
  [
    "runtime.environment.tools",
    [
      "Проверенные инструменты в выбранном образе",
      "Verified tools in the selected image",
    ],
  ],
  [
    "runtime.employee_template",
    [
      "Шаблон для создания сотрудника помощником",
      "Employee template for the assistant",
    ],
  ],
  [
    "runtime.delegator",
    [
      "Имя и идентификатор сотрудника, передавшего задачу напрямую",
      "Name and ID of the employee who directly delegated the task",
    ],
  ],
  [
    "runtime.policy",
    [
      "Ресурсы, сроки, команды и сеть в текущей версии окружения",
      "Resources, time limits, commands and network rules in this environment revision",
    ],
  ],
  [
    "tools.summary",
    ["Сводка доступных инструментов", "Available tools summary"],
  ],
  [
    "integrations.items",
    [
      "Разрешённые подключения и операции",
      "Granted connections and operations",
    ],
  ],
  [
    "integrations.summary",
    ["Сводка доступных интеграций", "Available integrations summary"],
  ],
  ["task", ["Задача текущего запуска", "Current task"]],
  [
    "target.ref",
    ["Идентификатор подготовленной цели запуска", "Prepared run target ID"],
  ],
  ["turn.ref", ["Идентификатор текущего хода", "Current turn ID"]],
  ["node.ref", ["Идентификатор узла запуска", "Run node ID"]],
  ["run.ref", ["Идентификатор запуска", "Run ID"]],
  ["session.ref", ["Идентификатор сессии", "Session ID"]],
  [
    "input.values",
    ["Входные данные запуска с учётом типов полей", "Typed run inputs"],
  ],
  ["workflow.ref", ["Идентификатор процесса", "Workflow ID"]],
  ["workflow.name", ["Название процесса", "Workflow name"]],
  ["workflow.purpose", ["Назначение процесса", "Workflow purpose"]],
  [
    "workflow.stage.key",
    ["Ключ текущего этапа процесса", "Current workflow stage key"],
  ],
  ["step.name", ["Название этапа", "Step name"]],
  ["step.key", ["Ключ этапа", "Step key"]],
  ["step.purpose", ["Назначение этапа", "Step purpose"]],
  [
    "step.expected_result",
    ["Ожидаемый результат этапа", "Expected step result"],
  ],
]);
const sources = new Map<string, Label>([
  ["gate", ["сообщения для принятия решения", "the decision request"]],
  ["input", ["текущего сообщения или запуска", "the current message or run"]],
  ["project", ["выбранных знаний проекта", "selected project knowledge"]],
  ["run", ["версии окружения текущего запуска", "the current run revision"]],
  ["session", ["исходных данных сессии", "session inputs"]],
  ["workflow", ["входных данных процесса", "workflow inputs"]],
]);
for (const [source, [ru, en]] of sources) {
  labels.set(source + ".files", ["Файлы " + ru, "Files from " + en]);
  labels.set(source + ".files_dir", [
    "Каталог файлов " + ru,
    "File directory for " + en,
  ]);
  labels.set(source + ".files_count", [
    "Количество файлов " + ru,
    "File count for " + en,
  ]);
  labels.set(source + ".manifest_path", [
    "Путь к списку файлов " + ru,
    "File manifest path for " + en,
  ]);
}
export function variableLabel(name: string, locale: string) {
  return labels.get(name)?.[locale.startsWith("en") ? 1 : 0];
}

// Сервер не знает перевода, который видит пользователь. Ищем в выданных
// ему определениях, сохраняя исходную область и привязку курсора к снимку.
export async function searchVariables(
  load: TemplateVariableLoader,
  request: TemplateVariableLoadRequest,
  describe: ReturnType<typeof useVariableDescription>,
) {
  const term = request.query.trim().toLowerCase();
  if (!term) return load(request);
  const seen = new Set<string>();
  let cursor = request.cursor;
  for (;;) {
    request.signal.throwIfAborted();
    if (cursor) {
      if (seen.has(cursor)) throw new Error("Repeated variable cursor");
      seen.add(cursor);
    }
    const page = await load({ ...request, query: "", pageSize: 100, cursor });
    request.signal.throwIfAborted();
    const items = page.items.filter(({ variable }) =>
      [variable.name, describe(variable)].some((value) =>
        value.toLowerCase().includes(term),
      ),
    );
    if (items.length || !page.nextCursor)
      return { items, nextCursor: page.nextCursor };
    cursor = page.nextCursor;
  }
}

export function useVariableDescription() {
  const { locale } = useI18n();
  const serverMessage = useServerMessage();
  return (variable: { name: string; description: string }) =>
    variableLabel(variable.name, locale.value) ??
    serverMessage(variable.description);
}
