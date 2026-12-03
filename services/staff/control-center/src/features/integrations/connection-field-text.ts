import type {
  IntegrationConfigurationField,
  IntegrationFieldDisplay,
  IntegrationLocalizedFieldText,
} from "@/shared/api/generated/openapi/types.gen";

type Languages<T> = readonly [ru: T, en: T];
type FieldText = readonly [label: string, help: string];

const fieldText: Record<string, Languages<FieldText>> = {
  base_url: [
    ["Адрес {name}", "Введите базовый адрес API с https://."],
    ["{name} URL", "Enter the base API URL, starting with https://."],
  ],
  scope_kind: [
    [
      "Область доступа",
      "Выберите, с какими ресурсами будет работать подключение.",
    ],
    ["Access scope", "Choose which resources this connection can use."],
  ],
  scope_mode: [
    [
      "Область доступа",
      "Выберите поддерживаемую область ресурсов подключения.",
    ],
    ["Access scope", "Choose the resource scope supported by this connection."],
  ],
  project_path: [
    [
      "Путь проекта",
      "Укажите полный путь проекта, например team/subgroup/project.",
    ],
    [
      "Project path",
      "Enter the full project path, for example team/subgroup/project.",
    ],
  ],
  group_path: [
    ["Путь группы", "Укажите полный путь группы, например team/subgroup."],
    ["Group path", "Enter the full group path, for example team/subgroup."],
  ],
  include_subgroups: [
    ["Включать подгруппы", "Выберите, включать ли проекты из подгрупп."],
    ["Include subgroups", "Choose whether to include projects from subgroups."],
  ],
  context_path: [
    ["Путь приложения", "Введите путь после имени сервера, например /jira."],
    [
      "Application path",
      "Enter the path after the server name, for example /jira.",
    ],
  ],
  auth_scheme: [
    ["Способ аутентификации", "Выберите формат, который поддерживает сервер."],
    ["Authentication method", "Choose the scheme your server supports."],
  ],
  username: [
    ["Имя пользователя", "Укажите имя пользователя, связанное с реквизитами."],
    ["Username", "Enter the username associated with these credentials."],
  ],
  project_key: [
    ["Ключ проекта", "Введите ключ проекта, например TEAM."],
    ["Project key", "Enter the project key, for example TEAM."],
  ],
  issue_type: [
    ["Тип задачи", "Введите название типа задач, используемого в проекте."],
    ["Issue type", "Enter an issue type used by the project."],
  ],
  issue_create_fields: [
    [
      "Поля для создания задач",
      "Укажите объект JSON со значениями дополнительных полей Jira.",
    ],
    [
      "Issue creation fields",
      "Enter a JSON object with values for additional Jira fields.",
    ],
  ],
  space_id: [
    [
      "Идентификатор пространства",
      "Введите идентификатор пространства Confluence.",
    ],
    ["Space ID", "Enter the Confluence space ID."],
  ],
  space_key: [
    ["Ключ пространства", "Введите ключ пространства Confluence."],
    ["Space key", "Enter the Confluence space key."],
  ],
  organization_slug: [
    [
      "Организация Sentry",
      "Введите короткий идентификатор организации из URL Sentry.",
    ],
    ["Sentry organization", "Enter the organization slug from the Sentry URL."],
  ],
  project_slug: [
    ["Проект Sentry", "Введите короткий идентификатор проекта из URL Sentry."],
    ["Sentry project", "Enter the project slug from the Sentry URL."],
  ],
  target_ref: [
    ["Целевой ресурс", "Укажите ссылку на настроенный целевой ресурс."],
    ["Target", "Enter the reference of the configured target."],
  ],
  service_subject_ref: [
    [
      "Служебная учётная запись",
      "Укажите ссылку на учётную запись для подключения.",
    ],
    [
      "Service identity",
      "Enter the reference of the identity used by the connection.",
    ],
  ],
  organization_id: [
    ["Организация Grafana", "Введите идентификатор организации Grafana."],
    ["Grafana organization", "Enter the Grafana organization ID."],
  ],
  dashboard_uid: [
    ["Панель Grafana", "Введите UID панели из её адреса в Grafana."],
    ["Grafana dashboard", "Enter the dashboard UID from its Grafana URL."],
  ],
  datasource_uid: [
    ["Источник данных", "Введите UID источника данных Prometheus в Grafana."],
    ["Data source", "Enter the UID of the Prometheus data source in Grafana."],
  ],
  tenant_id: [
    [
      "Идентификатор арендатора",
      "Укажите идентификатор, который сервер использует для выбора данных.",
    ],
    ["Tenant ID", "Enter the tenant ID the server uses to select data."],
  ],
  rule_namespace: [
    [
      "Пространство имён правил",
      "Введите имя пространства, выделенного для правил.",
    ],
    ["Rule namespace", "Enter the namespace assigned to these rules."],
  ],
  project_ref: [
    ["Проект Kodex", "Укажите ссылку на проект Kodex."],
    ["Kodex project", "Enter the Kodex project reference."],
  ],
  owner: [
    ["Владелец репозитория", "Введите имя владельца или организации."],
    ["Repository owner", "Enter the owner or organization name."],
  ],
  repository: [
    ["Репозиторий", "Введите имя репозитория."],
    ["Repository", "Enter the repository name."],
  ],
  repositories: [
    ["Репозитории", "Укажите репозитории в формате владелец/репозиторий."],
    ["Repositories", "Enter repositories in owner/repository format."],
  ],
  address: [
    ["Адрес SSH-сервера", "Введите публичный IP-адрес SSH-сервера."],
    ["SSH server address", "Enter the public IP address of the SSH server."],
  ],
  user: [
    ["Пользователь SSH", "Введите имя пользователя на целевом сервере."],
    ["SSH user", "Enter the username on the target server."],
  ],
  host_key: [
    ["Ключ SSH-сервера", "Укажите открытый ключ SSH-сервера."],
    ["SSH host key", "Enter the server’s public SSH host key."],
  ],
  published_port: [
    ["Порт приложения", "Укажите опубликованный порт приложения."],
    ["Application port", "Enter the published application port."],
  ],
  runtime_image: [
    ["Образ запуска", "Укажите ссылку на образ для запуска приложения."],
    [
      "Runtime image",
      "Enter the image reference used to start the application.",
    ],
  ],
  ssh_secret_ref: [
    ["Ссылка на реквизиты SSH", "Укажите ссылку на сохранённые реквизиты SSH."],
    [
      "SSH credential reference",
      "Enter the reference of the saved SSH credential.",
    ],
  ],
  resource_path: [
    ["Путь ресурса", "Введите путь к ресурсу относительно адреса API."],
    ["Resource path", "Enter the resource path relative to the API URL."],
  ],
  journal: [
    ["Журнал", "Введите имя журнала, который проверяет подключение."],
    ["Journal", "Enter the journal name checked by the connection."],
  ],
  from_address: [
    ["Адрес отправителя", "Введите адрес электронной почты отправителя."],
    ["Sender address", "Enter the sender’s email address."],
  ],
  mailbox_id: [
    ["Почтовый ящик", "Введите идентификатор подключённого почтового ящика."],
    ["Mailbox", "Enter the ID of the connected mailbox."],
  ],
  team_name: [
    ["Команда Mattermost", "Введите имя команды из её адреса в Mattermost."],
    ["Mattermost team", "Enter the team name from its Mattermost URL."],
  ],
  channel_name: [
    ["Канал Mattermost", "Введите имя канала из его адреса в Mattermost."],
    ["Mattermost channel", "Enter the channel name from its Mattermost URL."],
  ],
  bot_id: [
    ["Бот Telegram", "Укажите числовой идентификатор бота."],
    ["Telegram bot", "Enter the numeric bot ID."],
  ],
  chat_id: [
    [
      "Чат Telegram",
      "Укажите идентификатор чата, куда отправляются уведомления.",
    ],
    ["Telegram chat", "Enter the ID of the chat that receives notifications."],
  ],
  topic: [
    ["Тема чата", "Укажите идентификатор темы в чате Telegram."],
    ["Chat topic", "Enter the Telegram topic ID."],
  ],
  quiet_enabled: [
    ["Тихие часы", "Укажите, нужно ли отложить уведомления в заданные часы."],
    [
      "Quiet hours",
      "Choose whether to defer notifications during quiet hours.",
    ],
  ],
  quiet_start: [
    ["Начало тихих часов", "Введите время начала в формате ЧЧ:ММ."],
    ["Quiet hours start", "Enter the start time in HH:MM format."],
  ],
  quiet_end: [
    ["Конец тихих часов", "Введите время окончания в формате ЧЧ:ММ."],
    ["Quiet hours end", "Enter the end time in HH:MM format."],
  ],
  quiet_timezone: [
    ["Часовой пояс", "Введите имя часового пояса, например Europe/Saratov."],
    ["Time zone", "Enter a time zone name, for example Europe/Saratov."],
  ],
  queue_limit: [
    ["Размер очереди", "Укажите, сколько уведомлений может ожидать отправки."],
    ["Queue size", "Enter how many notifications can wait for delivery."],
  ],
  rate_per_minute: [
    [
      "Темп отправки",
      "Укажите число уведомлений, которое можно отправить за минуту.",
    ],
    ["Delivery rate", "Enter the maximum notifications sent per minute."],
  ],
  delivery_ttl_seconds: [
    ["Срок доставки", "Укажите время ожидания отправки в секундах."],
    [
      "Delivery time limit",
      "Enter how many seconds a notification can wait for delivery.",
    ],
  ],
  service_identity: [
    [
      "Служебная учётная запись GitHub",
      "Укажите её имя при использовании общего ключа.",
    ],
    [
      "GitHub service identity",
      "Enter its name when using a shared credential.",
    ],
  ],
};

const optionText: Record<string, Languages<string>> = {
  PROJECT: ["Проект", "Project"],
  GROUP: ["Группа", "Group"],
  SPACE: ["Пространство", "Space"],
  INSTANCE: ["Вся инсталляция {name}", "Entire {name} instance"],
  ALL_ACCESSIBLE: ["Все доступные репозитории", "All accessible repositories"],
  SELECTED: ["Выбранные репозитории", "Selected repositories"],
  BASIC: ["Имя пользователя и пароль (Basic)", "Username and password (Basic)"],
  BEARER: ["Токен доступа (Bearer)", "Access token (Bearer)"],
  true: ["Да", "Yes"],
  false: ["Нет", "No"],
  DASHBOARD_ANNOTATIONS: ["Аннотации панели", "Dashboard annotations"],
  DASHBOARD_READ: ["Чтение панели", "Read dashboard"],
  WHOLE_ENDPOINT: ["Весь адрес API", "Entire API endpoint"],
  WHOLE_ORGANIZATION: ["Вся организация", "Entire organization"],
  API_MANAGED_NAMESPACE: [
    "Управление правилами в пространстве имён",
    "Manage rules in a namespace",
  ],
  RULER_NAMESPACE_READ: [
    "Чтение правил в пространстве имён",
    "Read rules in a namespace",
  ],
  API_ONLY_ORGANIZATION_RULE_DELETE: [
    "Удаление правил организации через API",
    "Delete organization rules through the API",
  ],
};

const credentialText: Record<string, Languages<FieldText>> = {
  token: [
    ["Токен доступа {name}", "Введите токен, выданный для этого подключения."],
    ["{name} access token", "Enter the token issued for this connection."],
  ],
  api_key: [
    ["Ключ API {name}", "Введите ключ API, выданный сервисом."],
    ["{name} API key", "Enter the API key issued by the service."],
  ],
  api_token: [
    [
      "Токен API {name}",
      "Введите токен API с нужными подключению полномочиями.",
    ],
    [
      "{name} API token",
      "Enter the API token with the permissions this connection needs.",
    ],
  ],
  bot_token: [
    [
      "Токен бота Telegram",
      "Введите токен бота, который отправляет уведомления.",
    ],
    [
      "Telegram bot token",
      "Enter the token for the bot that sends notifications.",
    ],
  ],
  password: [
    ["Пароль", "Введите пароль учётной записи подключения."],
    ["Password", "Enter the password of the account used for the connection."],
  ],
};

function choose<T>(entry: Languages<T>, language: string): T {
  return entry[language.toLowerCase().split("-")[0] === "ru" ? 0 : 1];
}

function localizedText(
  translations: IntegrationLocalizedFieldText | undefined,
  language: string,
): IntegrationFieldDisplay {
  const tag = language.toLowerCase();
  const base = tag.split("-")[0] ?? tag;
  const english = translations?.en;
  const standard = translations?.[base];
  const exact = translations?.[tag];
  return {
    ...english,
    ...standard,
    ...exact,
    optionLabels: {
      ...english?.optionLabels,
      ...standard?.optionLabels,
      ...exact?.optionLabels,
    },
  };
}

function readableCode(code: string): string {
  const words = code.replace(/[_.-]+/g, " ").toLowerCase();
  return words.charAt(0).toUpperCase() + words.slice(1);
}

export function connectionFieldText(
  field: IntegrationConfigurationField,
  language: string,
  definitionName: string | undefined,
): Required<Pick<IntegrationFieldDisplay, "label" | "help">> &
  IntegrationFieldDisplay {
  const translated = localizedText(field.localized, language);
  const builtIn = fieldText[field.key];
  const [label, help] = builtIn ? choose(builtIn, language) : [];
  const name = definitionName || "API";
  return {
    ...translated,
    label:
      translated.label ||
      label?.replace("{name}", name) ||
      (field.label === field.key ? readableCode(field.key) : field.label) ||
      readableCode(field.key),
    help:
      translated.help ||
      help ||
      field.help ||
      choose(
        [
          "Введите значение, которое требуется для подключения.",
          "Enter the value needed by this connection.",
        ],
        language,
      ),
    placeholder: translated.placeholder || field.placeholder,
  };
}

export function connectionOptionText(
  code: string,
  language: string,
  definitionName: string | undefined,
  labels: Record<string, string> | undefined,
): string {
  const label = labels?.[code];
  if (label) return label;
  const builtIn = optionText[code];
  if (builtIn)
    return choose(builtIn, language).replace(
      "{name}",
      definitionName || choose(["сервиса", "service"], language),
    );
  return code.startsWith("https://") ? code : readableCode(code);
}

export function connectionSelectPlaceholder(
  key: string,
  language: string,
): string {
  return key === "scope_kind" || key === "scope_mode"
    ? choose(["Выберите область доступа", "Choose an access scope"], language)
    : choose(["Выберите значение", "Choose a value"], language);
}

export function connectionApprovalText(
  policy: string,
  language: string,
): string {
  switch (policy) {
    case "NONE":
      return choose(["Без подтверждения", "No approval required"], language);
    case "HUMAN_EACH_EFFECT":
      return choose(
        ["Подтверждать каждое действие", "Approve every action"],
        language,
      );
    case "HUMAN_SCOPED":
      return choose(
        [
          "Подтверждать в заданной области",
          "Approve within the selected scope",
        ],
        language,
      );
    default:
      return choose(
        ["Порядок подтверждения недоступен", "Approval policy unavailable"],
        language,
      );
  }
}

export function connectionConfigurationProblem(
  code: string | undefined,
  language: string,
): string {
  switch (code) {
    case "REQUIRED":
      return choose(
        ["Заполните обязательное поле.", "Complete this required field."],
        language,
      );
    case "INVALID_HTTPS_URL":
      return choose(
        [
          "Укажите полный URL с протоколом https://.",
          "Enter the complete URL starting with https://.",
        ],
        language,
      );
    case "INVALID_RESOURCE_PATH":
      return choose(
        [
          "Укажите абсолютный путь без параметров, фрагмента и перехода к родительскому каталогу.",
          "Enter an absolute path without query parameters, a fragment or parent directories.",
        ],
        language,
      );
    case "INVALID_VALUE":
      return choose(
        [
          "Значение не соответствует схеме подключения.",
          "The value doesn’t match the connection schema.",
        ],
        language,
      );
    default:
      return "";
  }
}

export function connectionCredentialText(
  key: string | undefined,
  language: string,
  definitionName: string | undefined,
  translations: IntegrationLocalizedFieldText | undefined,
  authenticationScheme?: string,
): IntegrationFieldDisplay {
  const translated = localizedText(translations, language);
  const known: Languages<FieldText> | undefined =
    key === "token" && authenticationScheme === "BASIC"
      ? [
          [
            "Пароль или токен API",
            "Введите пароль или токен API для указанного пользователя.",
          ],
          [
            "Password or API token",
            "Enter the password or API token for the selected username.",
          ],
        ]
      : key
        ? credentialText[key]
        : undefined;
  if (!known) return translated;
  const [label, help] = choose(known, language);
  return {
    label: translated.label || label.replace("{name}", definitionName || "API"),
    help: translated.help || help,
    placeholder: translated.placeholder,
  };
}
