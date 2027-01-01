import {
  serverPermissionTokens,
  type PermissionLabel,
  type ServerPermissionKey,
} from "./permission-message-catalog";

// Закрытый реестр безопасных сообщений владельца состояния: ru, en.
export const serverTokenTranslations = {
  CAPABILITY_GATE_REQUEST_NAME: [
    "Согласование текста в чате",
    "Chat text review",
  ],
  CAPABILITY_GATE_REQUEST_DESCRIPTION: [
    "Позволяет сотруднику отправить ответ или выбранные строки на решение автору чата. Решение принимает человек.",
    "Lets the employee submit a reply or selected lines to the chat author for a human decision.",
  ],
  CHAT_TEXT_REVIEW_TITLE: ["Согласование текста", "Text review"],
  CHAT_TEXT_REVIEW_SCOPE: [
    "Решение касается только показанного текста. После решения сотрудник продолжит этот чат. Для записи во внешнюю систему нужно отдельное разрешение.",
    "The decision covers only the text shown. The employee will continue this chat after your decision. External changes require separate permission.",
  ],
  CHAT_TEXT_REVIEW_UNAVAILABLE: [
    "Не удалось подтвердить редакцию. Проверьте права и границы выбранного ответа.",
    "The revision could not be verified. Check permissions and the selected response range.",
  ],
  CHAT_TEXT_REVIEW_RESUMED: [
    "Решение по тексту принято. Сотрудник продолжит работу в чате.",
    "Decision recorded. The employee will continue in this chat.",
  ],
  CHAT_TEXT_REVIEW_LINES: ["Строки", "Lines"],
  RUNTIME_WAITING_SCHEDULER: [
    "В очереди. Планировщик пока не смог разместить задачу. Следующая проверка пройдёт автоматически.",
    "Queued. The scheduler could not place the task yet. The next check is automatic.",
  ],
  WORKLOAD_WAITING_SCHEDULER: [
    "Исполнитель ожидает места на подходящем узле.",
    "Waiting for placement on an eligible node.",
  ],
  WORKLOAD_WAITING_REGISTRY: [
    "Исполнитель ожидает загрузки образа из реестра.",
    "Waiting for the runtime image to download from the registry.",
  ],
  WORKLOAD_PREPARING_WORKSPACE: [
    "Исполнитель готовит рабочую область.",
    "The runtime is preparing the workspace.",
  ],
  RUNTIME_WAITING_NODES: [
    "В очереди пока нет доступных вычислительных узлов. Запуск начнётся автоматически.",
    "Queued until a compute node becomes available. Execution will start automatically.",
  ],
  RUNTIME_WAITING_CPU: [
    "В очереди. Не хватает свободных процессорных ресурсов. Запуск начнётся автоматически.",
    "Queued until enough CPU is available. Execution will start automatically.",
  ],
  RUNTIME_WAITING_MEMORY: [
    "В очереди. Не хватает свободной оперативной памяти. Запуск начнётся автоматически.",
    "Queued until enough memory is available. Execution will start automatically.",
  ],
  RUNTIME_WAITING_DISK: [
    "В очереди. Не хватает места для временных файлов. Запуск начнётся автоматически.",
    "Queued until enough temporary storage is available. Execution will start automatically.",
  ],
  RUNTIME_WAITING_SLOTS: [
    "В очереди. Все места для запуска на подходящих узлах заняты. Запуск начнётся автоматически.",
    "Queued until a slot on an eligible node is free. Execution will start automatically.",
  ],
  RUNTIME_WAITING_CAPACITY: [
    "В очереди: ожидает свободных ресурсов. Запуск начнётся автоматически.",
    "Queued: waiting for available resources. Execution will start automatically.",
  ],
  RUNTIME_REQUEST_EXCEEDS_CAPACITY: [
    "В очереди: запрос ресурсов превышает ёмкость любого доступного узла. Измените окружение или добавьте ресурсы.",
    "Queued: the resource request exceeds every eligible node. Adjust the environment or add capacity.",
  ],
  ROLE_RUNTIME_CONTRACT_STALE: [
    "История сохранена. Для продолжения попросите администратора обновить образ в окружении сотрудника. После обновления вернитесь в этот чат.",
    "History is saved. To continue, ask an administrator to update the image in the agent’s environment, then return to this chat.",
  ],
  DEFAULT_ROLE_IMAGE_STALE: [
    "Запуск остановлен до старта исполнителя. После обновления стандартного образа можно повторить запрос.",
    "The run stopped before execution. You can retry after the default image is updated.",
  ],
  RUNTIME_CHECKPOINT_MISSING: [
    "Исполнитель остановился до сохранения первого хода. Запуск завершён, запрос автоматически не повторялся.",
    "The runtime stopped before saving the first turn. The run ended without automatically repeating the request.",
  ],
  WORKSPACE_WRITER_UNCONFIRMED: [
    "Не удалось подтвердить готовность рабочей папки или сохранение последнего шага в истории OpenCode.",
    "We could not confirm that the workspace is ready or that OpenCode saved the latest turn.",
  ],
  SESSION_EFFECT_PENDING: [
    "Результат внешнего действия ещё не подтверждён. Дождитесь сверки перед повтором.",
    "The external action is still unconfirmed. Wait for reconciliation before retrying.",
  ],
  RUNTIME_MATERIALIZATION_FAILED: [
    "Не удалось подготовить среду для этого шага. Проверьте состояние запуска и покажите администратору подробности ошибки.",
    "The environment for this step could not be prepared. Check the run status and share the error details with an administrator.",
  ],
  RUNTIME_STARTUP_TIMEOUT: [
    "Исполнитель не успел подготовиться. Запуск остановлен без автоматического повтора.",
    "The runtime did not become ready before its startup deadline. The run stopped without an automatic retry.",
  ],
  RUNTIME_SAVING_WORKSPACE: [
    "Сохраняем файлы после предыдущего задания. Работа продолжится автоматически.",
    "Saving files from the previous task. Work will resume automatically.",
  ],
  RUNTIME_RESTORING_WORKSPACE: [
    "Восстанавливаем рабочую папку. Работа продолжится автоматически.",
    "Restoring the working directory. Work will resume automatically.",
  ],
  RUNTIME_PREPARING_IMAGES: [
    "Подготовка образов. Исполнение начнётся автоматически.",
    "Preparing images. Execution will start automatically.",
  ],
  RUNTIME_RECIPE_REFRESH_FAILED: [
    "Не удалось обновить образ окружения. Запуск остановлен. Попросите администратора проверить сборку и допуск образа.",
    "Could not update the environment image. The run stopped. Ask an administrator to check the build and image approval.",
  ],
  RUNTIME_IMAGE_PREPARATION_REGISTRY_UNAVAILABLE: [
    "Не удалось загрузить образ из реестра. Повторите запуск после восстановления доступа.",
    "The image could not be pulled from the registry. Retry the run when access is restored.",
  ],
  RUNTIME_IMAGE_PREPARATION_IMAGE_REJECTED: [
    "Образ рабочего окружения не прошёл проверку. Повторите запуск. Если ошибка повторится, обратитесь к администратору.",
    "The workspace image failed its checks. Try running again. If the problem persists, contact your administrator.",
  ],
  RUNTIME_IMAGE_PREPARATION_NODE_CHANGED: [
    "Не удалось подтвердить готовность узла перед запуском. Повторите запуск. Если ошибка повторится, обратитесь к администратору.",
    "Could not confirm that the node was ready before the run. Try running again. If the problem persists, contact your administrator.",
  ],
  RUNTIME_IMAGE_PREPARATION_DEADLINE_EXCEEDED: [
    "Истекло время подготовки образов. Исполнение не началось.",
    "Image preparation timed out before execution started.",
  ],
  RUNTIME_IMAGE_PREPARATION_WORKSPACE_UNAVAILABLE: [
    "Не удалось подтвердить, где размещена рабочая папка для запуска.",
    "The placement of the run's workspace could not be verified.",
  ],
  WORKLOAD_SCHEDULED: [
    "Задание передано исполнителю",
    "Task handed to the worker",
  ],
  WORKLOAD_STARTING: ["Подготовка исполнителя", "Preparing execution runtime"],
  INTEGRATION_APPROVAL_REVOKED: [
    "Временное разрешение отозвано; новые действия требуют согласования",
    "Temporary approval revoked; new actions require consent",
  ],
  INTEGRATION_APPROVAL_EXPIRED: [
    "Срок временного разрешения истёк; действие не началось",
    "Temporary approval expired; the action has not started",
  ],
  WORKFLOW_EVIDENCE_DELIVERY_LIMIT: [
    "Запуск остановлен: полный результат интеграций не помещается в продолжение либо исчерпан предел технических продолжений. Квитанции и файлы сохранены; внешнее действие не повторялось.",
    "The run stopped because its complete integration outcome exceeds the continuation budget or its technical continuation limit. Receipts and files are retained; no external operation was repeated.",
  ],
  WORKFLOW_REWORK_QUEUED: [
    "Назначены новые попытки доработки и зависимых проверок",
    "Fresh rework and dependent-check attempts have been scheduled",
  ],
  WORKFLOW_EXECUTION_STARTED: ["Процесс запущен", "Workflow started"],
  WORKFLOW_STAGE_QUEUED: ["Этап поставлен в очередь", "Workflow stage queued"],
  WORKFLOW_GATE_SUPERSEDED: [
    "Прежнее согласование утратило актуальность после одобренной доработки",
    "Previous result approval was superseded by approved rework",
  ],
  LEGACY_REWORK_READ_LIMIT: [
    "Запуск остановлен: результат чтения не помещается во ввод продолжения. Квитанция чтения и материалы сохранены; начните отдельный процесс с меньшим вводом.",
    "The run stopped because the read result exceeds the continuation input budget. Its receipt and artifacts are retained; start a separate workflow with smaller input.",
  ],
  WORKFLOW_RESULT_ACCEPTED: [
    "Обязательные результаты этапа прошли автоматическую проверку",
    "Required stage results passed automated checks",
  ],
  REPOSITORY_BUNDLE_CHANGED: [
    "Состояние публикации набора файлов обновлено",
    "Repository bundle publication updated",
  ],
  PROVIDER_RESULT_UNVERIFIABLE: [
    "Не удалось подтвердить ответ модели. Начните новый ход.",
    "The model response could not be verified. Start a new turn.",
  ],
  PROVIDER_RESULT_UNKNOWN: [
    "Не удалось получить подтверждённый ответ модели. Начните новый ход.",
    "A verified model response was not received. Start a new turn.",
  ],
  PROVIDER_AUTHENTICATION_REQUIRED: [
    "Для продолжения нужно подключить аккаунт модели.",
    "Connect a model account to continue.",
  ],
  PROVIDER_USAGE_LIMIT_EXCEEDED: [
    "Достигнут лимит использования модели. Проверьте квоту аккаунта.",
    "The model usage limit was reached. Check the account quota.",
  ],
  PROVIDER_OVERLOADED: [
    "Модель временно перегружена. Повторите запрос позже.",
    "The model is temporarily overloaded. Try again later.",
  ],
  PROVIDER_POLICY_DENIED: [
    "Запрос отклонён политикой провайдера. Проверьте настройки доступа.",
    "The provider policy rejected the request. Check the access settings.",
  ],
  RUNTIME_CONFIGURATION_STALE: [
    "Настройки запуска изменились. Начните новый ход.",
    "The run settings changed. Start a new turn.",
  ],
  RUNTIME_PROVIDER_UNAVAILABLE: [
    "Не удалось завершить обмен с моделью. Перед повтором проверьте результаты уже выполненных действий.",
    "Communication with the model did not complete. Check the results of prior actions before retrying.",
  ],
  RUNTIME_INTERRUPTED: [
    "Исполнение прервано. Перед продолжением проверьте результаты уже выполненных действий.",
    "Execution was interrupted. Check the results of prior actions before continuing.",
  ],
  WORK_MESSAGE_PUMP: [
    "Возобновление обработки ожидающих сообщений",
    "Resuming pending messages",
  ],
  RUNTIME_WORKSPACE_INVALID: [
    "Не удалось подготовить или проверить рабочую папку. Перед повтором проверьте, какие изменения сохранились.",
    "Could not prepare or verify the workspace. Check which changes were saved before retrying.",
  ],
  RUNTIME_RESULT_INVALID: [
    "Не удалось подтвердить результат работы. Перед повтором проверьте, какие действия уже выполнены.",
    "Could not verify the result. Check which actions have already completed before retrying.",
  ],
  RUNTIME_WORKLOAD_EXITED: [
    "Исполнитель завершил работу с ошибкой. Перед повтором проверьте, какие действия уже выполнены.",
    "The worker exited with an error. Check which actions have already completed before retrying.",
  ],
  RUNTIME_ENVIRONMENT_EVICTED: [
    "Окружение исполнения выселено. Причину следует проверить перед повторным запуском.",
    "The execution environment was evicted. Check the cause before retrying.",
  ],
  RUNTIME_TEMP_STORAGE_EXHAUSTED: [
    "Исполнитель исчерпал лимит временного диска. Перед повторным запуском проверьте размер сборки и кеша.",
    "The executor reached its temporary storage limit. Check build and cache sizes before retrying.",
  ],
  RUNTIME_MEMORY_EXHAUSTED: [
    "Исполнителю не хватило памяти. Проверьте лимит памяти окружения и свободную память узла перед повторным запуском.",
    "The executor ran out of memory. Check the environment memory limit and the node's available memory before retrying.",
  ],
  REQUIRED_WORKFLOW_FAILED: [
    "Запуск завершён с ошибкой: обязательный дочерний процесс не выполнен.",
    "The run failed because a required child workflow did not complete successfully.",
  ],
  RUNTIME_LEASE_EXPIRED: [
    "Срок аренды исполнения истёк",
    "Runtime lease expired",
  ],
  SYSTEM_ROLE_IMAGE_SOURCE_ACCESS: [
    "Доступ к исходникам образов ролей",
    "Role image source access",
  ],
  RUNTIME_CLAIM_ELIGIBILITY_CHANGED: [
    "Запуск остановлен: изменились необходимые разрешения или зависимости",
    "Run stopped: required permissions or dependencies changed",
  ],
  PROVIDER_ACCOUNT_DELETION_REQUESTED: [
    "Удаление учётной записи провайдера запрошено",
    "Provider account deletion requested",
  ],
  PROVIDER_ACCOUNT_VERIFICATION_REQUESTED: [
    "Запрошена проверка текущего credential",
    "Current credential verification requested",
  ],
  PROVIDER_ACCOUNT_QUEUED_WORK_PROCESSED: [
    "Выбранные задания очереди обработаны",
    "Selected queued work processed",
  ],
  AUTOMATION_VARIABLE_NAME: ["Название Автоматизации", "Automation name"],
  AUTOMATION_VARIABLE_TASK: [
    "Исходная задача Автоматизации",
    "Original automation task",
  ],
  AUTOMATION_VARIABLE_SCHEDULED_AT: [
    "Рассчитанное время запуска",
    "Scheduled execution time",
  ],
  AUTOMATION_VARIABLE_TIMEZONE: [
    "Часовой пояс Автоматизации",
    "Automation timezone",
  ],
  AUTOMATION_VARIABLE_REVISION: [
    "Сохранённая неизменяемая ревизия Автоматизации",
    "Saved immutable automation revision",
  ],
  GATE_CONSEQUENCE_CONTINUE: [
    "Разрешить продолжение работы.",
    "Allow work to continue.",
  ],
  GATE_CONSEQUENCE_EXTERNAL_EFFECT: [
    "Разрешить указанное внешнее действие после повторной проверки полномочий. Результат будет подтверждён отдельной квитанцией.",
    "Allow the specified external action after a fresh authority check. A separate receipt will confirm its result.",
  ],
  GATE_CONSEQUENCE_REJECT_RUN: [
    "Отклонить результат и завершить запуск с ошибкой.",
    "Reject the result and finish the run with an error.",
  ],
  GATE_CONSEQUENCE_REJECT_EFFECT: [
    "Отклонить только внешнее действие. Запуск не завершается.",
    "Reject only the external action. The run does not terminate.",
  ],
  GATE_CONSEQUENCE_CANCEL_RUN: ["Отменить запуск.", "Cancel the run."],
  GATE_CONSEQUENCE_CANCEL_EFFECT: [
    "Отменить только внешнее действие. Запуск не завершается.",
    "Cancel only the external action. The run does not terminate.",
  ],
  GATE_CONSEQUENCE_REQUEST_CHANGES: [
    "Продолжить предыдущий шаг с замечаниями, без немедленного внешнего действия.",
    "Continue the previous step with feedback, without an immediate external action.",
  ],
  RUNTIME_ARTIFACT_READ: [
    "Прочитан файл рабочего окружения",
    "Runtime file read",
  ],
  RUNTIME_ENVIRONMENT_IMPACT_PREPARED: [
    "Подготовлен план обновления потребителей окружения",
    "Environment consumer update plan prepared",
  ],
  AGENT_INSTRUCTIONS_IMPACT_PREPARED: [
    "Подготовлен план обновления потребителей инструкций",
    "Instruction consumer update plan prepared",
  ],
  PROMPT_TEMPLATE_IMPACT_PREPARED: [
    "Подготовлен план обновления потребителей шаблона",
    "Prompt template consumer update plan prepared",
  ],
  CAPABILITY_AGENT_MANAGE_NAME: [
    "Управление сотрудниками",
    "Employee management",
  ],
  CAPABILITY_AGENT_MANAGE_DESCRIPTION: [
    "Создание и изменение сотрудников в разрешённой области",
    "Create and update employees within the allowed scope",
  ],
  CAPABILITY_ARTIFACT_MANAGE_NAME: ["Файлы и знания", "Files and knowledge"],
  CAPABILITY_ARTIFACT_MANAGE_DESCRIPTION: [
    "Чтение, создание, изменение и удаление файлов, а также управление связями знаний в разрешённой области",
    "Read, create, update and delete files, and manage knowledge bindings within the allowed scope",
  ],
  CAPABILITY_GATE_RESOLVE_NAME: ["Принятие решений", "Approval decisions"],
  CAPABILITY_GATE_RESOLVE_DESCRIPTION: [
    "Обработка доступных запросов подтверждения",
    "Resolve accessible approval requests",
  ],
  CAPABILITY_INTEGRATION_GRANT_NAME: [
    "Разрешения интеграций",
    "Integration grants",
  ],
  CAPABILITY_INTEGRATION_GRANT_DESCRIPTION: [
    "Управление разрешёнными подключениями интеграций",
    "Manage authorized integration connections",
  ],
  CAPABILITY_PROJECT_MANAGE_NAME: [
    "Управление Проектами",
    "Project management",
  ],
  CAPABILITY_PROJECT_MANAGE_DESCRIPTION: [
    "Изменение доступных Проектов",
    "Update accessible Projects",
  ],
  CAPABILITY_RUN_DELEGATE_NAME: ["Делегирование задач", "Task delegation"],
  CAPABILITY_RUN_DELEGATE_DESCRIPTION: [
    "Передача задач разрешённым сотрудникам и Процессам",
    "Delegate tasks to allowed employees and workflows",
  ],
  CAPABILITY_RUN_LAUNCH_NAME: ["Запуск задач", "Task execution"],
  CAPABILITY_RUN_LAUNCH_DESCRIPTION: [
    "Запуск разрешённых сотрудников и Процессов",
    "Launch allowed employees and workflows",
  ],
  CAPABILITY_SCHEDULE_MANAGE_NAME: [
    "Управление автоматизациями",
    "Automation management",
  ],
  CAPABILITY_SCHEDULE_MANAGE_DESCRIPTION: [
    "Изменение доступных автоматизаций",
    "Update accessible automations",
  ],
  SYSTEM_ROLE_OWNER_DESCRIPTION: [
    "Системная роль владельца организации",
    "System role for the organization owner",
  ],
  SYSTEM_ROLE_ADMINISTRATOR_DESCRIPTION: [
    "Системная роль администратора",
    "System administrator role",
  ],
  SYSTEM_ROLE_OPERATOR_DESCRIPTION: [
    "Системная роль оператора",
    "System operator role",
  ],
  SYSTEM_ROLE_MEMBER_DESCRIPTION: [
    "Системная роль участника",
    "System member role",
  ],
  SYSTEM_ROLE_AUDITOR_DESCRIPTION: [
    "Системная роль аудитора",
    "System auditor role",
  ],
  PROVIDER_AUTH_UNAVAILABLE: [
    "Авторизация провайдера недоступна",
    "Provider authorization unavailable",
  ],
  PROVIDER_AUTH_REJECTED: [
    "Провайдер отклонил авторизацию",
    "Provider rejected authorization",
  ],
  PROVIDER_UNAVAILABLE: ["Провайдер недоступен", "Provider unavailable"],
  PROVIDER_RATE_LIMITED: [
    "Достигнут лимит запросов провайдера",
    "Provider rate limit reached",
  ],
  PROVIDER_REQUEST_REJECTED: [
    "Провайдер отклонил запрос",
    "Provider rejected the request",
  ],
  PROVIDER_RESPONSE_INVALID: [
    "Провайдер вернул некорректный ответ",
    "Provider returned an invalid response",
  ],
  PROVIDER_EMPTY_RESULT: [
    "Провайдер не вернул результат",
    "Provider returned no result",
  ],
  PROVIDER_TOOL_INVALID: [
    "Провайдер запросил недопустимый инструмент",
    "Provider requested an invalid tool",
  ],
  PROVIDER_TOOL_LIMIT: [
    "Достигнут лимит вызовов инструментов",
    "Tool call limit reached",
  ],
  RUNTIME_PROFILE_UNSUPPORTED: [
    "Профиль исполнения не поддерживается",
    "Runtime profile is unsupported",
  ],
  RUNTIME_INPUT_INVALID: [
    "Входные данные исполнения недопустимы",
    "Runtime input is invalid",
  ],
  RUNTIME_INPUT_TOO_LARGE: [
    "Входные данные превышают допустимый размер",
    "Runtime input exceeds the size limit",
  ],
  ARTIFACT_SCANNER_UNAVAILABLE: [
    "Антивирусная проверка временно недоступна. Дождитесь восстановления сканера или обратитесь к администратору.",
    "Virus scanning is temporarily unavailable. Wait for the scanner to recover or contact your administrator.",
  ],
  FILE_SIZE_LIMIT_EXCEEDED: [
    "Файл слишком большой. Отправьте файл меньшего размера или попросите администратора увеличить лимит.",
    "The file is too large. Send a smaller file or ask an administrator to raise the limit.",
  ],
  RESULT_ARCHIVE_FILE_LIMIT: [
    "Результаты не опубликованы. В архиве слишком много файлов для антивирусной проверки. Попросите сотрудника разбить архив на части или обратитесь к администратору.",
    "Results were not published. The archive contains too many files for the antivirus scan. Ask the employee to split it into smaller archives or contact an administrator.",
  ],
  RESULT_PUBLICATION_BLOCKED: [
    "Результаты не опубликованы. Файл не прошёл проверку безопасности. Проверьте формат и содержимое файлов или обратитесь к администратору.",
    "Results were not published. A file failed a security check. Review the file formats and contents or contact an administrator.",
  ],
  RUNTIME_ARTIFACT_INVALID: [
    "Не удалось проверить или сохранить файлы рабочего каталога",
    "Could not validate or save workspace files",
  ],
  ROLE_IMAGE_REVIEW_REQUIRED: [
    "Запуск не создан. Попросите администратора проверить сборку и допуск образа.",
    "No run was created. Ask an administrator to check the build and image approval.",
  ],
  WORKSPACE_SNAPSHOT_FAILED: [
    "Не удалось сохранить снимок рабочей области. История доступна. Для продолжения откройте новый чат.",
    "The workspace snapshot failed. The history is available. Open a new chat to continue.",
  ],
  RUNTIME_DELIVERY_ACCESS_DENIED: [
    "Не удалось подтвердить доступ к сообщениям перед отправкой модели",
    "Could not confirm message access before contacting the model",
  ],
  RUNTIME_WORKFLOW_INCOMPLETE: [
    "Процесс завершился до выполнения всех этапов",
    "Workflow ended before all steps were executed",
  ],
  WORKFLOW_REJECTED: [
    "Результат этапа отклонён. Решение и комментарий доступны в истории процесса.",
    "The step result was rejected. See the workflow history for the decision and comments.",
  ],
  WORKFLOW_STEPS_UNFULFILLED: [
    "Процесс не выполнил все запланированные этапы",
    "Workflow did not execute every planned step",
  ],
  RUNTIME_MCP_UNAVAILABLE: [
    "Инструменты исполнения недоступны",
    "Runtime tools unavailable",
  ],
  RUNTIME_INITIALIZATION_FAILED: [
    "Не удалось подготовить рабочую область сотрудника.",
    "Agent workspace initialization failed.",
  ],
  RUNTIME_INIT_UNKNOWN_UNKNOWN: [
    "Подготовка рабочего каталога завершилась ошибкой. Причина неизвестна.",
    "Workspace initialization failed. The cause is unknown.",
  ],
  RUNTIME_INIT_INPUT_DECODE_INPUT_INVALID: [
    "Не удалось проверить входные данные подготовки. Входные данные недопустимы.",
    "Initialization input validation failed. The input is invalid.",
  ],
  RUNTIME_INIT_EGRESS_TRUST_UNKNOWN: [
    "Не удалось подготовить доверенные сертификаты. Причина неизвестна.",
    "Trusted certificate preparation failed. The cause is unknown.",
  ],
  RUNTIME_INIT_EGRESS_TRUST_FILESYSTEM_IO_FAILED: [
    "Не удалось подготовить доверенные сертификаты. Не удалось выполнить операцию с рабочими файлами.",
    "Trusted certificate preparation failed. A workspace file operation failed.",
  ],
  RUNTIME_INIT_CONTEXT_SNAPSHOT_INPUT_INVALID: [
    "Не удалось проверить закреплённый контекст выполнения. Входные данные недопустимы.",
    "Pinned execution context validation failed. The input is invalid.",
  ],
  RUNTIME_INIT_CALLBACK_SETUP_UNKNOWN: [
    "Не удалось подготовить защищённый канал входных файлов. Причина неизвестна.",
    "Protected input file channel setup failed. The cause is unknown.",
  ],
  RUNTIME_INIT_WORKSPACE_LAYOUT_UNKNOWN: [
    "Не удалось подготовить рабочие каталоги. Причина неизвестна.",
    "Workspace directory preparation failed. The cause is unknown.",
  ],
  RUNTIME_INIT_WORKSPACE_LAYOUT_CONTEXT_CANCELLED: [
    "Не удалось подготовить рабочие каталоги. Подготовка отменена.",
    "Workspace directory preparation failed. Initialization was cancelled.",
  ],
  RUNTIME_INIT_WORKSPACE_LAYOUT_DEADLINE_EXCEEDED: [
    "Истекло время подготовки рабочей области. Попросите администратора проверить хранилище и службу управления.",
    "Workspace preparation timed out. Ask an administrator to check storage and the control plane.",
  ],
  RUNTIME_INIT_WORKSPACE_LAYOUT_READ_ONLY: [
    "Не удалось подготовить рабочие каталоги. Рабочая область доступна только для чтения.",
    "Workspace directory preparation failed. The workspace is read-only.",
  ],
  RUNTIME_INIT_WORKSPACE_LAYOUT_QUOTA_EXCEEDED: [
    "Не удалось подготовить рабочие каталоги. Недостаточно разрешённого места для записи.",
    "Workspace directory preparation failed. Insufficient permitted space is available for writing.",
  ],
  RUNTIME_INIT_WORKSPACE_LAYOUT_FILESYSTEM_IO_FAILED: [
    "Не удалось подготовить рабочие каталоги. Не удалось выполнить операцию с рабочими файлами.",
    "Workspace directory preparation failed. A workspace file operation failed.",
  ],
  RUNTIME_INIT_INPUT_MANIFEST_INPUT_INVALID: [
    "Не удалось проверить список входных файлов. Входные данные недопустимы.",
    "Input file manifest validation failed. The input is invalid.",
  ],
  RUNTIME_INIT_ARTIFACT_TRANSFER_UNKNOWN: [
    "Не удалось получить проверенные входные файлы. Причина неизвестна.",
    "Verified input file download failed. The cause is unknown.",
  ],
  RUNTIME_INIT_ARTIFACT_TRANSFER_AUTHENTICATION_REJECTED: [
    "Не удалось получить проверенные входные файлы. Проверка подлинности запроса отклонена.",
    "Verified input file download failed. Request authentication was rejected.",
  ],
  RUNTIME_INIT_ARTIFACT_TRANSFER_AUTHORITY_REJECTED: [
    "Не удалось получить проверенные входные файлы. Доступ к источнику отклонён.",
    "Verified input file download failed. Source access was denied.",
  ],
  RUNTIME_INIT_ARTIFACT_TRANSFER_SOURCE_UNAVAILABLE: [
    "Не удалось получить проверенные входные файлы. Закреплённый источник недоступен.",
    "Verified input file download failed. The pinned source is unavailable.",
  ],
  RUNTIME_INIT_ARTIFACT_TRANSFER_UPSTREAM_UNAVAILABLE: [
    "Не удалось получить проверенные входные файлы. Источник временно недоступен.",
    "Verified input file download failed. The source is temporarily unavailable.",
  ],
  RUNTIME_INIT_ARTIFACT_TRANSFER_TRANSPORT_UNAVAILABLE: [
    "Не удалось получить проверенные входные файлы. Не удалось связаться с защищённым источником.",
    "Verified input file download failed. The protected source could not be reached.",
  ],
  RUNTIME_INIT_ARTIFACT_TRANSFER_PIN_MISMATCH: [
    "Не удалось получить проверенные входные файлы. Метаданные файла не совпали с закреплёнными.",
    "Verified input file download failed. File metadata does not match its pins.",
  ],
  RUNTIME_INIT_ARTIFACT_TRANSFER_CONTENT_DIGEST_MISMATCH: [
    "Не удалось получить проверенные входные файлы. Контрольная сумма полученного файла не совпала.",
    "Verified input file download failed. The downloaded file digest does not match.",
  ],
  RUNTIME_INIT_ARTIFACT_TRANSFER_CONTEXT_CANCELLED: [
    "Не удалось получить проверенные входные файлы. Подготовка отменена.",
    "Verified input file download failed. Initialization was cancelled.",
  ],
  RUNTIME_INIT_ARTIFACT_TRANSFER_DEADLINE_EXCEEDED: [
    "Не удалось получить проверенные входные файлы. Истёк срок подготовки.",
    "Verified input file download failed. The initialization deadline expired.",
  ],
  RUNTIME_INIT_ARTIFACT_TRANSFER_READ_ONLY: [
    "Не удалось получить проверенные входные файлы. Рабочая область доступна только для чтения.",
    "Verified input file download failed. The workspace is read-only.",
  ],
  RUNTIME_INIT_ARTIFACT_TRANSFER_QUOTA_EXCEEDED: [
    "Не удалось получить проверенные входные файлы. Недостаточно разрешённого места для записи.",
    "Verified input file download failed. Insufficient permitted space is available for writing.",
  ],
  RUNTIME_INIT_ARTIFACT_TRANSFER_FILESYSTEM_IO_FAILED: [
    "Не удалось получить проверенные входные файлы. Не удалось выполнить операцию с рабочими файлами.",
    "Verified input file download failed. A workspace file operation failed.",
  ],
  RUNTIME_INIT_INPUT_PROTECTION_UNKNOWN: [
    "Не удалось защитить подготовленные входные файлы. Причина неизвестна.",
    "Prepared input file protection failed. The cause is unknown.",
  ],
  RUNTIME_INIT_INPUT_PROTECTION_READ_ONLY: [
    "Не удалось защитить подготовленные входные файлы. Рабочая область доступна только для чтения.",
    "Prepared input file protection failed. The workspace is read-only.",
  ],
  RUNTIME_INIT_INPUT_PROTECTION_QUOTA_EXCEEDED: [
    "Не удалось защитить подготовленные входные файлы. Недостаточно разрешённого места для записи.",
    "Prepared input file protection failed. Insufficient permitted space is available for writing.",
  ],
  RUNTIME_INIT_INPUT_PROTECTION_FILESYSTEM_IO_FAILED: [
    "Не удалось защитить подготовленные входные файлы. Не удалось выполнить операцию с рабочими файлами.",
    "Prepared input file protection failed. A workspace file operation failed.",
  ],
  RUNTIME_INIT_CONTEXT_FILES_UNKNOWN: [
    "Не удалось подготовить навыки и память выполнения. Причина неизвестна.",
    "Execution skill and memory preparation failed. The cause is unknown.",
  ],
  RUNTIME_INIT_CONTEXT_FILES_CONTEXT_CANCELLED: [
    "Не удалось подготовить навыки и память выполнения. Подготовка отменена.",
    "Execution skill and memory preparation failed. Initialization was cancelled.",
  ],
  RUNTIME_INIT_CONTEXT_FILES_DEADLINE_EXCEEDED: [
    "Не удалось подготовить навыки и память выполнения. Истёк срок подготовки.",
    "Execution skill and memory preparation failed. The initialization deadline expired.",
  ],
  RUNTIME_INIT_CONTEXT_FILES_READ_ONLY: [
    "Не удалось подготовить навыки и память выполнения. Рабочая область доступна только для чтения.",
    "Execution skill and memory preparation failed. The workspace is read-only.",
  ],
  RUNTIME_INIT_CONTEXT_FILES_QUOTA_EXCEEDED: [
    "Не удалось подготовить навыки и память выполнения. Недостаточно разрешённого места для записи.",
    "Execution skill and memory preparation failed. Insufficient permitted space is available for writing.",
  ],
  RUNTIME_INIT_CONTEXT_FILES_FILESYSTEM_IO_FAILED: [
    "Не удалось подготовить навыки и память выполнения. Не удалось выполнить операцию с рабочими файлами.",
    "Execution skill and memory preparation failed. A workspace file operation failed.",
  ],
  RUNTIME_UNAVAILABLE: [
    "Исполнение временно недоступно",
    "Runtime temporarily unavailable",
  ],
  RUNTIME_LIMIT_EXCEEDED: [
    "Достигнут лимит исполнения",
    "Runtime limit exceeded",
  ],
  OWNER_GATE_EXPIRED: [
    "Срок согласования истёк. Процесс завершён без одобрения результата.",
    "Approval waiting time expired. The process ended without approval.",
  ],
  RUNTIME_TIMEOUT: [
    "Превышено время выполнения",
    "Execution time limit exceeded",
  ],
  INTEGRATION_AUTH_REJECTED: [
    "Интеграция отклонила авторизацию",
    "Integration rejected authorization",
  ],
  INTEGRATION_CREDENTIAL_UNAVAILABLE: [
    "Учётные данные интеграции недоступны",
    "Integration credentials unavailable",
  ],
  EMAIL_HEALTH_READY: ["готов", "ready"],
  EMAIL_HEALTH_NOT_CONFIGURED: ["не настроен", "not configured"],
  EMAIL_HEALTH_AUTH_REJECTED: [
    "доступ отклонён; проверьте авторизацию и разрешение протокола",
    "access rejected; check authentication and protocol access",
  ],
  EMAIL_HEALTH_CREDENTIAL_UNAVAILABLE: [
    "учётные данные недоступны",
    "credentials unavailable",
  ],
  EMAIL_HEALTH_TLS_UNAVAILABLE: [
    "защищённое соединение недоступно; проверьте TLS",
    "secure connection unavailable; check TLS",
  ],
  EMAIL_HEALTH_NETWORK_UNAVAILABLE: [
    "сетевое соединение недоступно",
    "network connection unavailable",
  ],
  EMAIL_HEALTH_RESPONSE_INVALID: [
    "некорректный ответ сервера",
    "invalid server response",
  ],
  EMAIL_HEALTH_SCAN_LIMIT: [
    "превышен предел проверки сообщений",
    "message scan limit exceeded",
  ],
  EMAIL_HEALTH_CONFIGURATION_INVALID: [
    "некорректная настройка протокола",
    "invalid protocol configuration",
  ],
  EMAIL_HEALTH_UNAVAILABLE: [
    "протокол недоступен; причина не уточнена",
    "protocol unavailable; reason unspecified",
  ],
  EMAIL_HEALTH_NOT_READY: [
    "почтовый протокол не готов",
    "mail protocol not ready",
  ],
  INTEGRATION_UNAVAILABLE: ["Интеграция недоступна", "Integration unavailable"],
  INTEGRATION_RATE_LIMITED: [
    "Достигнут лимит запросов интеграции",
    "Integration rate limit reached",
  ],
  INTEGRATION_CONFIGURATION_INVALID: [
    "Конфигурация интеграции недопустима",
    "Integration configuration is invalid",
  ],
  INTEGRATION_QUERY_PROFILE_UNSUPPORTED: [
    "Выражение использует неподдерживаемую конструкцию запроса",
    "The expression uses an unsupported query construct",
  ],
  INTEGRATION_OPERATOR_QUALIFICATION_REQUIRED: [
    "Для этого действия нужен подтверждённый оператором профиль установки",
    "This action requires an operator-qualified installation profile",
  ],
  INTEGRATION_CAPABILITY_UNSUPPORTED: [
    "Действие не поддерживается интеграцией",
    "Integration capability is unsupported",
  ],
  INTEGRATION_ROUTE_NOT_OWNED: [
    "Маршрут интеграции не принадлежит текущей области",
    "Integration route is outside the current ownership scope",
  ],
  INTEGRATION_NOT_STARTED: [
    "Согласованное действие не началось. Проверьте права и статус поручения.",
    "The approved action did not start. Check permissions and the task status.",
  ],
  INTEGRATION_REQUEST_REJECTED: [
    "Интеграция отклонила запрос",
    "Integration rejected the request",
  ],
  INTEGRATION_RESPONSE_INVALID: [
    "Интеграция вернула некорректный ответ",
    "Integration returned an invalid response",
  ],
  INTEGRATION_OUTCOME_UNKNOWN: [
    "Исход операции интеграции неизвестен",
    "Integration outcome is unknown",
  ],
  ACCESS_BINDING_CHANGED: [
    "Правило доступа изменено",
    "Access binding changed",
  ],
  ACCESS_ROLE_CHANGED: ["Роль доступа изменена", "Access role changed"],
  AGENT_AVATAR_UPDATED: [
    "Аватар сотрудника обновлён",
    "Employee avatar updated",
  ],
  AGENT_CONFIG_OVERLAY_CHANGED: [
    "Дополнительная конфигурация сотрудника изменена",
    "Employee configuration overlay changed",
  ],
  AGENT_CONTEXT_BINDING_CHANGED: [
    "Контекст сотрудника изменён",
    "Employee context binding changed",
  ],
  AGENT_CREATED_READY: ["Сотрудник создан", "Employee created"],
  AGENT_INSTRUCTIONS_UPDATED: [
    "Инструкции сотрудника обновлены",
    "Employee instructions updated",
  ],
  AGENT_PERMISSIONS_UPDATED: [
    "Разрешения сотрудника обновлены",
    "Employee permissions updated",
  ],
  AGENT_RUNTIME_CONFIGURATION_PUBLISHED: [
    "Конфигурация исполнения сотрудника опубликована",
    "Employee runtime configuration published",
  ],
  AGENT_RUNTIME_ENVIRONMENT_BOUND: [
    "Окружение назначено сотруднику",
    "Environment assigned to the employee",
  ],
  AGENT_UPDATED: ["Сотрудник обновлён", "Employee updated"],
  ARTIFACT_AVAILABLE: ["Файл доступен", "File available"],
  ARTIFACT_BINDING_UPDATED: ["Связь файла обновлена", "File binding updated"],
  ARTIFACT_DELETED: ["Файл перемещён в корзину", "File moved to trash"],
  ARTIFACT_DOWNLOADED: ["Файл скачан", "File downloaded"],
  ARTIFACT_PREVIEWED: ["Открыт просмотр файла", "File preview opened"],
  ARTIFACT_PURGED: ["Файл удалён безвозвратно", "File permanently deleted"],
  ARTIFACT_RESTORED: ["Файл восстановлен", "File restored"],
  ARTIFACT_REVISION_CREATED: [
    "Создана новая версия файла",
    "File revision created",
  ],
  ARTIFACT_UPLOADED: ["Файл загружен", "File uploaded"],
  ASSISTANT_CONVERSATION_ARCHIVED: [
    "Диалог архивирован",
    "Conversation archived",
  ],
  ASSISTANT_CONVERSATION_RESTORED: [
    "Диалог восстановлен",
    "Conversation restored",
  ],
  ASSISTANT_CONVERSATION_PURGED: [
    "Диалог удалён безвозвратно",
    "Conversation permanently deleted",
  ],
  ASSISTANT_CONVERSATION_CREATED: ["Диалог создан", "Conversation created"],
  ASSISTANT_CONVERSATION_PROJECT_CHANGED: [
    "Диалог перенесён в Проект",
    "Conversation moved to project",
  ],
  ASSISTANT_CONVERSATION_TITLE_UPDATED: [
    "Название диалога обновлено",
    "Conversation title updated",
  ],
  ASSISTANT_EXECUTING: [
    "Помощник выполняет задачу",
    "Assistant is executing the task",
  ],
  ASSISTANT_INSTRUCTIONS_UPDATED: [
    "Инструкции помощника обновлены",
    "Assistant instructions updated",
  ],
  ASSISTANT_PLAN_APPLIED: ["План помощника применён", "Assistant plan applied"],
  ASSISTANT_PLAN_CONFLICT: [
    "План конфликтует с текущим состоянием",
    "Plan conflicts with the current state",
  ],
  ASSISTANT_PLAN_DRAFT_UPDATED: [
    "Черновик плана обновлён",
    "Plan draft updated",
  ],
  ASSISTANT_PLAN_PROPOSED: [
    "Помощник предложил план",
    "Assistant proposed a plan",
  ],
  ASSISTANT_PLAN_REJECTED: [
    "План помощника отклонён",
    "Assistant plan rejected",
  ],
  ASSISTANT_PLAN_VALIDATED: [
    "План помощника проверен",
    "Assistant plan validated",
  ],
  ASSISTANT_READY: ["Помощник готов", "Assistant ready"],
  ASSISTANT_RECOVERING: [
    "Помощник восстанавливается",
    "Assistant is recovering",
  ],
  ASSISTANT_RECOVERY_REQUESTED: [
    "Запрошено восстановление помощника",
    "Assistant recovery requested",
  ],
  ASSISTANT_TURN_ACCEPTED: [
    "Сообщение принято помощником",
    "Assistant message accepted",
  ],
  ASSISTANT_TURN_QUEUED: ["Сообщение поставлено в очередь", "Message queued"],
  ASSISTANT_TURN_CANCELLED: [
    "Ход помощника остановлен",
    "Assistant turn stopped",
  ],
  SET_FILE_LIMITS: ["Изменены лимиты файлов", "File limits updated"],
  ATTACHMENT_SET_DRAFT_CREATED: [
    "Черновик вложений создан",
    "Attachment draft created",
  ],
  ATTACHMENT_SET_DRAFT_REVISED: [
    "Черновик вложений обновлён",
    "Attachment draft updated",
  ],
  ATTACHMENT_SET_FINALIZED: ["Вложения подготовлены", "Attachments finalized"],
  CALLBACK_CONTINUATION_QUEUED: [
    "Продолжение по результату поставлено в очередь",
    "Result callback continuation queued",
  ],
  CALLBACK_CONTINUATION_PUBLIC: [
    "Продолжаю работу после решения или результата действия",
    "Continuing after the decision or action result",
  ],
  CHILD_AGENT_FAILED_RETRYABLE: [
    "Поручение не выполнено. Заключение не получено. Координатор может повторить эту проверку отдельно.",
    "The assignment failed. The review is missing. The coordinator can retry this check separately.",
  ],
  CHILD_AGENT_FAILED_REVIEW: [
    "Поручение не выполнено. Заключение не получено. Проверьте уже выполненные действия перед новым поручением.",
    "The assignment failed. The review is missing. Check prior actions before assigning new work.",
  ],
  CHILD_AGENT_RESULT_DELIVERED: [
    "Результат дочернего сотрудника доставлен",
    "Child employee result delivered",
  ],
  CHILD_AGENT_STARTED: ["Дочерний сотрудник запущен", "Child employee started"],
  CHILD_CALLBACK_REGISTERED: [
    "Ожидание результата дочернего запуска зарегистрировано",
    "Child result callback registered",
  ],
  CHILD_RUN_DELEGATED: [
    "Задача передана дочернему запуску",
    "Task delegated to a child run",
  ],
  CONTEXT_WINDOW_IMAGE_UNSUPPORTED: [
    "Выбранный образ не подтверждает поддержку бюджета контекста. Выберите новый проверенный RoleImage или наследуйте окно каталога.",
    "The selected image has no verified context budget support. Select a new verified RoleImage or inherit the catalog window.",
  ],
  INFERENCE_CACHE_POLICY_UNSUPPORTED: [
    "Маршрут не подтверждает запрошенную гарантию кеша либо настройка ослабляет его обязательные ограничения. Выберите совместимую политику или другой маршрут.",
    "The route cannot enforce the requested cache guarantee, or the preference weakens mandatory route constraints. Select a compatible policy or another route.",
  ],
  CONFIG_OVERLAY_INVALID_OR_PROTECTED: [
    "Конфигурация содержит ошибку или защищённое поле",
    "Configuration contains an invalid or protected field",
  ],
  DEFAULT_PROVIDER_ACCOUNT_NAME: [
    "Основная учётная запись провайдера",
    "Default provider account",
  ],
  DEFAULT_RUNTIME_ENVIRONMENT: ["Основное окружение", "Default environment"],
  DEFAULT_RUNTIME_ENVIRONMENT_DESCRIPTION: [
    "Окружение исполнения по умолчанию",
    "Default runtime environment",
  ],
  DEFAULT_RUNTIME_NAME: ["Основное исполнение", "Default runtime"],
  EMAIL_EFFECT_RECONCILED: [
    "Решение по почтовой операции зафиксировано",
    "Email effect reconciliation recorded",
  ],
  EMAIL_EFFECT_REPORTED: [
    "Исход почтовой операции зарегистрирован",
    "Email effect outcome recorded",
  ],
  EMAIL_MAILBOX_CREDENTIAL_CREATED: [
    "Учётные данные почты сохранены",
    "Mailbox credential saved",
  ],
  EMAIL_MAILBOX_GIT_PUBLICATION_PENDING: [
    "Почтовая конфигурация из Git ожидает применения",
    "Git mailbox configuration is awaiting application",
  ],
  EMAIL_MAILBOX_GIT_SOURCE_RECORDED: [
    "Источник почтовой конфигурации записан",
    "Mailbox configuration source recorded",
  ],
  EMAIL_MAILBOX_OWNERSHIP_CHANGED: [
    "Правила владения почтовым подключением изменены",
    "Mailbox connection ownership rules changed",
  ],
  EMAIL_MAILBOX_PUBLICATION_FAILED: [
    "Не удалось применить почтовую конфигурацию",
    "Mailbox configuration application failed",
  ],
  EMAIL_MAILBOX_PUBLICATION_PENDING: [
    "Почтовая конфигурация ожидает применения",
    "Mailbox configuration is awaiting application",
  ],
  EMAIL_MAILBOX_PUBLICATION_READY: [
    "Почтовая конфигурация применена",
    "Mailbox configuration applied",
  ],
  INSTRUCTIONS_TOO_SHORT: [
    "Добавьте более подробные инструкции",
    "Provide more detailed instructions",
  ],
  INTEGRATION_ACTION_COMPLETED: [
    "Действие интеграции завершено",
    "Integration action completed",
  ],
  INTEGRATION_ACTION_STARTED: [
    "Действие интеграции началось",
    "Integration action started",
  ],
  PERSONAL_EMAIL_MAILBOX_METADATA_ACCESS_ASSIGNED: [
    "Назначен доступ к метаданным личного почтового подключения",
    "Metadata access to the personal mailbox connection granted",
  ],
  PROTECTED_INPUT: ["Защищённые входные данные", "Protected input"],
  INTEGRATION_ACTION_SUCCEEDED: [
    "Действие интеграции выполнено успешно",
    "Integration action succeeded",
  ],
  INTEGRATION_ACTION_FAILED: [
    "Действие интеграции отклонено или завершилось ошибкой",
    "Integration action was rejected or failed",
  ],
  INTEGRATION_ADMISSION_BLOCKED: [
    "Допуск вызова заблокирован: текущие полномочия или закреплённые зависимости недоступны",
    "Invocation admission is blocked: current authority or pinned dependencies are unavailable",
  ],
  INTEGRATION_ACTION_OUTCOME_UNKNOWN: [
    "Результат действия интеграции неизвестен",
    "Integration action outcome is unknown",
  ],
  TELEGRAM_PERSONAL_DESTINATION_CONFIGURED: [
    "Начата проверка личного бота Telegram",
    "Personal Telegram bot verification started",
  ],
  TELEGRAM_PERSONAL_DESTINATION_REVOKED: [
    "Личный бот Telegram отключён",
    "Personal Telegram bot disabled",
  ],
  TELEGRAM_SUBSCRIPTION_CONFIGURED: [
    "Подписка Telegram настроена",
    "Telegram subscription configured",
  ],
  TELEGRAM_DELIVERY_UPDATED: [
    "Состояние доставки Telegram обновлено",
    "Telegram delivery state updated",
  ],
  INTEGRATION_CONNECTION_CREATED: ["Подключение создано", "Connection created"],
  INTEGRATION_CONNECTION_DELETED: ["Подключение удалено", "Connection deleted"],
  INTEGRATION_CONNECTION_TEST_COMPLETED: [
    "Проверка подключения завершена",
    "Connection test completed",
  ],
  INTEGRATION_CONNECTION_TEST_PROBE_ADMITTED: [
    "Разрешена попытка проверки подключения",
    "Connection test attempt authorized",
  ],
  INTEGRATION_CONNECTION_TEST_RETRY_SCHEDULED: [
    "Повторная проверка подключения назначена",
    "Connection test retry scheduled",
  ],
  INTEGRATION_CONNECTION_UPDATED: [
    "Подключение обновлено",
    "Connection updated",
  ],
  INTEGRATION_OPERATION_APPROVALS_UPDATED: [
    "Режимы согласования подключения обновлены",
    "Connection approval policies updated",
  ],
  INTEGRATION_OPERATION_APPROVALS_UNCHANGED: [
    "Режимы согласования подключения проверены",
    "Connection approval policies checked",
  ],
  INTEGRATION_CREDENTIAL_CONFIGURED: [
    "Учётные данные настроены",
    "Credentials configured",
  ],
  INTEGRATION_CREDENTIAL_PERSONAL_REQUIRED: [
    "Требуется личный ключ в разделе «Мои подключения»",
    "A personal key is required in My connections",
  ],
  INTEGRATION_CREDENTIAL_POLICY_UPDATED: [
    "Политика выбора учётных данных обновлена",
    "Credential selection policy updated",
  ],
  INTEGRATION_CREDENTIALS_REQUIRED: [
    "Перед запуском настройте все обязательные личные подключения",
    "Configure all required personal connections before launch",
  ],
  PERSONAL_INTEGRATION_CREDENTIAL_CREATED: [
    "Личное подключение создано; добавьте ключ и проверьте доступ",
    "Personal connection created; add a key and verify access",
  ],
  PERSONAL_INTEGRATION_CREDENTIAL_CONFIGURED: [
    "Личный ключ сохранён; требуется проверка доступа",
    "Personal key saved; access verification required",
  ],
  PERSONAL_INTEGRATION_CREDENTIAL_REVOKED: [
    "Личный ключ отозван для новых вызовов",
    "Personal key revoked for new calls",
  ],
  KUBERNETES_STAGING_CLEANUP_REPAIR_QUEUED: [
    "Возобновлена очистка временных данных Kubernetes; место освободится после подтверждённого удаления.",
    "Kubernetes staging cleanup resumed; storage is released after confirmed deletion.",
  ],
  KUBERNETES_CAPTURE_REPAIR_QUEUED: [
    "Возобновлено сохранение принятой истории Kubernetes без повторного исполнения.",
    "Kubernetes accepted-history capture resumed without executing the command again.",
  ],
  KUBERNETES_TOOL_STOPPED: [
    "Запрос на остановку действия в Kubernetes записан. Неопределённый результат сохраняется для сверки.",
    "Stop request for the Kubernetes action recorded. An uncertain outcome is retained for reconciliation.",
  ],
  KUBERNETES_IDENTITY_SETUP_CANCELLED: [
    "Настройка доступа к Kubernetes отменена; возможный результат записи сохранён для сверки",
    "Kubernetes access setup cancelled; a possible write outcome is retained for reconciliation",
  ],
  KUBERNETES_IDENTITY_SETUP_PREPARED: [
    "Настройка доступа к Kubernetes подготовлена; передайте файл через локальную команду",
    "Kubernetes access setup prepared; upload the file using the local command",
  ],
  KUBERNETES_IDENTITY_UPLOAD_CLAIMED: [
    "Исполнитель получил ограниченный допуск для настройки доступа к Kubernetes",
    "A worker received bounded admission for Kubernetes access setup",
  ],
  SSH_IDENTITY_SETUP_CANCELLED: [
    "Запрос на отмену настройки доступа по SSH записан. Возможный результат записи сохранён для сверки.",
    "SSH access setup cancellation request recorded. A possible write outcome is retained for reconciliation.",
  ],
  SSH_IDENTITY_SETUP_PREPARED: [
    "Подготовлена загрузка ключа SSH через локальную команду",
    "SSH key upload prepared for the local command",
  ],
  SSH_IDENTITY_SETUP_EVIDENCE_RECORDED: [
    "Результат настройки доступа по SSH записан для сверки",
    "SSH access setup outcome recorded for reconciliation",
  ],
  PERSONAL_INTEGRATION_CREDENTIAL_TEST_QUEUED: [
    "Проверка личного ключа поставлена в очередь",
    "Personal key verification queued",
  ],
  PERSONAL_INTEGRATION_CREDENTIAL_TEST_COMPLETED: [
    "Проверка личного ключа завершена",
    "Personal key verification completed",
  ],
  PERSONAL_INTEGRATION_CREDENTIAL_TEST_CLAIMED: [
    "Исполнитель получил проверку личного ключа",
    "Worker claimed personal key verification",
  ],
  PERSONAL_INTEGRATION_CREDENTIAL_TEST_EXPIRED: [
    "Срок проверки личного ключа истёк; повторите проверку",
    "Personal key verification expired; verify again",
  ],
  PERSONAL_INTEGRATION_CREDENTIAL_TEST_CANCELLED: [
    "Проверка личного ключа отменена из-за изменения доступа или настроек",
    "Personal key verification cancelled after access or configuration changed",
  ],
  PERSONAL_INTEGRATION_CREDENTIAL_PROBE_ADMITTED: [
    "Разрешена однократная проверка личного ключа",
    "One personal key probe admitted",
  ],
  PERSONAL_INTEGRATION_CALL_ADMITTED: [
    "Разрешён однократный вызов с личным подключением",
    "One personal integration call admitted",
  ],
  PERSONAL_INTEGRATION_CALL_BLOCKED: [
    "Вызов с личным подключением отклонён до внешнего действия",
    "Personal integration call blocked before external work",
  ],
  INTEGRATION_CREDENTIAL_INVALID: [
    "Учётные данные недействительны",
    "Credentials are invalid",
  ],
  INTEGRATION_CREDENTIAL_NOT_CONFIGURED: [
    "Учётные данные не настроены",
    "Credentials are not configured",
  ],
  INTEGRATION_EFFECT_GATE_NODE_NAME: [
    "Подтверждение внешнего действия",
    "External action approval",
  ],
  INTEGRATION_EFFECT_GATE_PROMPT: [
    "Проверьте последствия внешнего действия и примите решение",
    "Review the external action effects and make a decision",
  ],
  INTEGRATION_EFFECT_GATE_TITLE: [
    "Решение по внешнему действию",
    "External action decision",
  ],
  KUBERNETES_CHILD_GATE_APPROVE: [
    "Разрешить одно действие исходного плана после повторной проверки допуска",
    "Allow one original-plan action after a fresh authorization check",
  ],
  KUBERNETES_CHILD_GATE_REJECT: [
    "Отклонить оставшиеся действия этого вызова и вернуть результат сотруднику",
    "Reject this invocation's remaining actions and return its outcome to the agent",
  ],
  KUBERNETES_CHILD_GATE_CANCEL: [
    "Отменить оставшиеся действия этого вызова и вернуть результат сотруднику",
    "Cancel this invocation's remaining actions and return its outcome to the agent",
  ],
  INTEGRATION_EFFECT_OWNER_DECISION_REQUIRED: [
    "Внешнее действие требует решения владельца",
    "External action requires an owner decision",
  ],
  INTEGRATION_GRANT_UPDATED: [
    "Разрешение интеграции обновлено",
    "Integration grant updated",
  ],
  INTEGRATION_INVOCATION_COMPLETED: [
    "Вызов интеграции завершён",
    "Integration invocation completed",
  ],
  INTEGRATION_TEST_SUCCEEDED: [
    "Подключение проверено успешно",
    "Connection test succeeded",
  ],
  INTERACTION_AUTHORITY_CHANGED: [
    "Подключение или разрешения изменены. Отправка отменена.",
    "The connection or permissions changed. Delivery was cancelled.",
  ],
  INTERACTION_DELIVERY_APPROVAL_REQUIRED: [
    "Для доставки результата требуется решение владельца.",
    "Owner approval is required to deliver the result.",
  ],
  INTERACTION_DELIVERY_GATE_PROMPT: [
    "Разрешить доставку результата запуска в указанный внешний канал?",
    "Allow delivery of the run result to the specified external channel?",
  ],
  INTERACTION_DELIVERY_GATE_TITLE: [
    "Подтверждение доставки во внешний канал",
    "External channel delivery approval",
  ],
  INTERACTION_DELIVERY_FAILED: [
    "Не удалось доставить сообщение",
    "Message delivery failed",
  ],
  INTERACTION_DELIVERY_OUTCOME_UNKNOWN: [
    "Исход доставки неизвестен",
    "Delivery outcome is unknown",
  ],
  INTERACTION_DELIVERY_RECONCILIATION_REQUIRED: [
    "Требуется сверить исход доставки",
    "Delivery outcome requires reconciliation",
  ],
  INTERACTION_DELIVERY_RECOVERED: [
    "Доставка восстановлена",
    "Delivery recovered",
  ],
  INTERACTION_DELIVERY_RECOVERY_COMPLETE: [
    "Восстановление доставки завершено",
    "Delivery recovery completed",
  ],
  INTERACTION_DELIVERY_RETRYING: [
    "Повторная попытка доставки",
    "Retrying delivery",
  ],
  INTERACTION_DELIVERY_RETRY_EXHAUSTED: [
    "Попытки доставки исчерпаны",
    "Delivery retries exhausted",
  ],
  INTERACTION_DELIVERY_SUCCEEDED: ["Сообщение доставлено", "Message delivered"],
  INTERACTION_IDENTITY_CHANGED: [
    "Привязка внешней учётной записи изменена",
    "External identity binding changed",
  ],
  MANAGED_CONFIGURATION_CHANGED: [
    "Управляемая конфигурация изменена",
    "Managed configuration changed",
  ],
  MATTERMOST_EVENT_ALREADY_PROCESSED: [
    "Событие Mattermost уже обработано",
    "Mattermost event already processed",
  ],
  MATTERMOST_GATE_COMMAND_HELP: [
    "Выберите допустимое решение для запроса подтверждения",
    "Choose an allowed decision for the approval request",
  ],
  MATTERMOST_GATE_RESOLVED: [
    "Решение из Mattermost принято",
    "Mattermost decision accepted",
  ],
  MATTERMOST_GATE_STALE: [
    "Запрос подтверждения больше не актуален",
    "Approval request is no longer current",
  ],
  MATTERMOST_INBOUND_ROUTE_UNAVAILABLE: [
    "Маршрут входящего сообщения недоступен",
    "Inbound message route is unavailable",
  ],
  MATTERMOST_INBOUND_RUN: ["Запуск из Mattermost", "Run from Mattermost"],
  MATTERMOST_RUN_ACCEPTED: [
    "Запуск из Mattermost принят",
    "Run from Mattermost accepted",
  ],
  MEMORY_RECORD_CHANGED: ["Запись памяти изменена", "Memory record changed"],
  NEW_ASSISTANT_CONVERSATION: ["Новый диалог", "New conversation"],
  OIDC_USER_NAME: ["Пользователь", "User"],
  INSTALLATION_AVAILABILITY_REQUESTED: [
    "Принят план готовности служб",
    "Service readiness plan accepted",
  ],
  INSTALLATION_AVAILABILITY_APPLYING: [
    "Выполняется план готовности служб",
    "Applying service readiness plan",
  ],
  INSTALLATION_AVAILABILITY_SUCCEEDED: [
    "Готовность служб подтверждена",
    "Service readiness verified",
  ],
  INSTALLATION_AVAILABILITY_FAILED: [
    "Подготовка служб остановлена",
    "Service preparation stopped",
  ],
  INSTALLATION_BACKUP_REQUESTED: [
    "Копия базы. Заявка принята",
    "Database backup. Requested",
  ],
  INSTALLATION_BACKUP_CREATING: [
    "Копия базы. Создаём архив",
    "Database backup. Creating archive",
  ],
  INSTALLATION_BACKUP_VERIFYING: [
    "Копия базы. Сверяем архив",
    "Database backup. Checking archive",
  ],
  INSTALLATION_BACKUP_TESTING: [
    "Копия базы. Проверяем восстановление",
    "Database backup. Testing restore",
  ],
  INSTALLATION_BACKUP_SUCCEEDED: [
    "Копия базы. Готово",
    "Database backup. Complete",
  ],
  INSTALLATION_BACKUP_FAILED: ["Копия базы. Ошибка", "Database backup. Failed"],
  INSTALLATION_BACKUP_UNCONFIRMED: [
    "Копия базы. Требуется сверка",
    "Database backup. Verification required",
  ],
  INSTALLATION_MAINTENANCE_CHANGED: [
    "Изменён режим обслуживания",
    "Maintenance mode changed",
  ],
  ONBOARDING_COMPLETED: [
    "Начальная настройка завершена",
    "Initial setup completed",
  ],
  OWNER_CHANGES_QUEUED: [
    "Изменения владельца поставлены в очередь",
    "Owner changes queued",
  ],
  OWNER_DECISION_REQUIRED: [
    "Требуется решение владельца",
    "Owner decision required",
  ],
  OWNER_GATE_CANCELLED: [
    "Запрос решения отменён",
    "Decision request cancelled",
  ],
  OWNER_GATE_NODE_NAME: ["Решение владельца", "Owner decision"],
  OWNER_GATE_NODE_ROLE: ["Подтверждение владельцем", "Owner approval"],
  OWNER_GATE_RESOLVED: ["Решение владельца принято", "Owner decision accepted"],
  OWNER_GATE_REVIEW_PROMPT: [
    "Проверьте результат и примите решение",
    "Review the result and make a decision",
  ],
  OWNER_GATE_REVIEW_TITLE: [
    "Проверка результата владельцем",
    "Owner result review",
  ],
  PLATFORM_ACCESS_UPDATED: [
    "Доступ к платформе обновлён",
    "Platform access updated",
  ],
  PROJECT_ACCESS_UPDATED: [
    "Доступ к Проекту обновлён",
    "Project access updated",
  ],
  PROJECT_FOLDER_CREATED: ["Папка проекта создана", "Project folder created"],
  PROJECT_CREATED: ["Проект создан", "Project created"],
  PROJECT_UPDATED: ["Проект обновлён", "Project updated"],
  PROJECT_ICON_CHANGED: ["Иконка проекта изменена", "Project icon changed"],
  WORKFLOW_ICON_CHANGED: ["Иконка процесса изменена", "Workflow icon changed"],
  PROJECT_TRASHED: ["Проект перемещён в корзину", "Project moved to trash"],
  PROJECT_RESTORED: ["Проект восстановлен", "Project restored"],
  PROJECT_PURGE_REQUESTED: [
    "Запрошено окончательное удаление проекта",
    "Permanent project deletion requested",
  ],
  PROJECT_PURGED: ["Проект удалён безвозвратно", "Project permanently deleted"],
  PROJECT_PURGE_RECOVERY_RESOLVED: [
    "Подтверждено продолжение удаления проекта",
    "Project deletion recovery confirmed",
  ],
  PROVIDER_ACCOUNT_AUTHORIZED: [
    "Учётная запись провайдера авторизована",
    "Provider account authorized",
  ],
  PROVIDER_ACCOUNT_CREATED: [
    "Учётная запись провайдера создана",
    "Provider account created",
  ],
  PROVIDER_ACCOUNT_REVOKED: [
    "Учётная запись провайдера отозвана",
    "Provider account revoked",
  ],
  PROVIDER_ACCOUNT_UPDATED: [
    "Учётная запись провайдера обновлена",
    "Provider account updated",
  ],
  MODEL_PROVIDER_ROUTE_REGISTRATION_SUBMITTED: [
    "Заявка на модельный маршрут отправлена",
    "Model provider route request submitted",
  ],
  MODEL_PROVIDER_ROUTE_REGISTRATION_APPROVED: [
    "Заявка на модельный маршрут одобрена",
    "Model provider route request approved",
  ],
  MODEL_PROVIDER_ROUTE_REGISTRATION_DECLINED: [
    "Заявка на модельный маршрут отклонена",
    "Model provider route request declined",
  ],
  MODEL_PROVIDER_ROUTE_REGISTRATION_CANCELLED: [
    "Заявка на модельный маршрут отозвана",
    "Model provider route request withdrawn",
  ],
  MODEL_PROVIDER_ROUTE_INSTALLATION_TRANSITIONED: [
    "Состояние выпуска модельного маршрута изменено",
    "Model provider route rollout status updated",
  ],
  PROVIDER_MODEL_OFFER_REVISION: [
    "Сохранена редакция предложения модели",
    "Model offer revision saved",
  ],
  PROVIDER_AUTHORIZATION_FAILED: [
    "Авторизация провайдера завершилась ошибкой",
    "Provider authorization failed",
  ],
  PROVIDER_CREDENTIAL_REFRESH_COMMITTED: [
    "Обновление учётных данных провайдера сохранено",
    "Provider credential refresh committed",
  ],
  PROVIDER_DEVICE_AUTHORIZATION_STARTED: [
    "Начата авторизация устройства",
    "Device authorization started",
  ],
  RESULT_ARTIFACT_AVAILABLE: [
    "Файл результата доступен",
    "Result file available",
  ],
  IMAGE_ADMISSION_POLICY_CHANGED: [
    "Политика допуска образа изменилась",
    "Image admission policy changed",
  ],
  IMAGE_ADMISSION_FAILED: [
    "Проверка допуска образа завершилась с ошибкой",
    "Image admission check failed",
  ],
  IMAGE_ADMISSION_LEASE_EXPIRED: [
    "Срок работы проверки истёк; допуск образа завершён с ошибкой",
    "Admission worker lease expired; image admission failed",
  ],
  ROLE_IMAGE_BUILD_COMPLETED: [
    "Сборка образа роли завершена",
    "Role image build completed",
  ],
  ROLE_IMAGE_BUILD_LEASE_EXPIRED: [
    "Срок работы сборщика истёк; сборка завершена с ошибкой",
    "Build worker lease expired; build failed",
  ],
  ROLE_IMAGE_PROMOTED: [
    "Образ роли допущен к использованию",
    "Role image promoted",
  ],
  ROLE_IMAGE_PROMOTION_REQUESTED: [
    "Запрошен допуск образа роли",
    "Role image promotion requested",
  ],
  ROLE_IMAGE_RECIPE_CHANGED: [
    "Рецепт образа роли изменён",
    "Role image recipe changed",
  ],
  ROOT_PROCESS_COMPLETED: [
    "Основной Процесс завершён",
    "Root workflow completed",
  ],
  RUNTIME_ENVIRONMENT_CREATED: ["Окружение создано", "Environment created"],
  RUNTIME_ENVIRONMENT_DELETED: ["Окружение удалено", "Environment deleted"],
  RUNTIME_ENVIRONMENT_DISABLED: ["Окружение отключено", "Environment disabled"],
  RUNTIME_ENVIRONMENT_DRAFT_CHANGED: [
    "Черновик окружения изменён",
    "Environment draft changed",
  ],
  RUNTIME_ENVIRONMENT_ENABLED: ["Окружение включено", "Environment enabled"],
  RUNTIME_ENVIRONMENT_PUBLISHED: [
    "Ревизия окружения опубликована",
    "Environment revision published",
  ],
  RUNTIME_ENVIRONMENT_SELECTED_REBOUND: [
    "Выбранные привязки окружения обновлены",
    "Selected environment bindings updated",
  ],
  RUNTIME_EXECUTION_COMPLETED: [
    "Исполнение завершено",
    "Runtime execution completed",
  ],
  RUNTIME_LEASE_RENEWED: ["Срок исполнения продлён", "Runtime lease renewed"],
  MODEL_MEASUREMENT_RECORDED: [
    "Измерение модели сохранено",
    "Model measurement recorded",
  ],
  RUNTIME_PROGRESS_RECORDED: [
    "Ход выполнения сохранён",
    "Runtime progress recorded",
  ],
  RUNTIME_SECRET_CREATED: ["Секрет создан", "Secret created"],
  RUNTIME_SECRET_DRAFT_CHANGED: [
    "Черновик секрета изменён",
    "Secret draft changed",
  ],
  RUNTIME_SECRET_OPERATION_FAILED: [
    "Операция с секретом завершилась ошибкой",
    "Secret operation failed",
  ],
  RUNTIME_SECRET_REVEALED: [
    "Значение секрета просмотрено",
    "Secret value viewed",
  ],
  RUNTIME_SECRET_REVOKED: ["Секрет отозван", "Secret revoked"],
  RUNTIME_SECRET_ROTATED: ["Секрет обновлён", "Secret rotated"],
  RUNTIME_SECRET_SELECTED_REBOUND: [
    "Выбранные привязки секрета обновлены",
    "Selected secret bindings updated",
  ],
  RUNTIME_TOOL_CALL_RECORDED: [
    "Вызов инструмента сохранён",
    "Tool call recorded",
  ],
  RUNTIME_WORK_CLAIMS_MATERIALIZED: [
    "Задания исполнения подготовлены",
    "Runtime work claims materialized",
  ],
  RUN_CANCELLED: ["Запуск отменён", "Run cancelled"],
  RUN_CANCELLED_BY_OWNER: [
    "Запуск отменён владельцем",
    "Run cancelled by owner",
  ],
  RUN_COMPLETED: ["Запуск завершён", "Run completed"],
  RUN_COORDINATION_ROLE: ["Координатор запуска", "Run coordinator"],
  RUN_CREATED: ["Запуск создан", "Run created"],
  RUN_METADATA_UPDATED: ["Сведения о запуске обновлены", "Run details updated"],
  RUN_NODE_CANCELLED: ["Этап запуска отменён", "Run node cancelled"],
  RUN_RETRY_CREATED: ["Повтор запуска создан", "Run retry created"],
  RUN_TURN_STARTED: ["Новый шаг сессии запущен", "New session turn started"],
  SCHEDULE_ARCHIVED: ["Автоматизация архивирована", "Automation archived"],
  SCHEDULE_CREATED: ["Автоматизация создана", "Automation created"],
  SCHEDULE_DELETED: ["Автоматизация удалена", "Automation deleted"],
  SCHEDULE_OCCURRENCE_FAILED: [
    "Запуск по расписанию завершился ошибкой",
    "Scheduled occurrence failed",
  ],
  SCHEDULE_OCCURRENCE_MATERIALIZED: [
    "Запуск по расписанию подготовлен",
    "Scheduled occurrence materialized",
  ],
  SCHEDULE_UPDATED: ["Автоматизация обновлена", "Automation updated"],
  SESSION_ARCHIVE_TASK_DEAD_LETTER: [
    "Не удалось завершить архивирование сессии",
    "Session archival could not be completed",
  ],
  SESSION_ARCHIVE_TASK_READY: [
    "Архивирование сессии подготовлено",
    "Session archival ready",
  ],
  SESSION_ARCHIVE_TASK_SUCCEEDED: [
    "Архивирование сессии завершено",
    "Session archival completed",
  ],
  SESSION_WORKSPACE_OBSERVED: [
    "Состояние рабочей области подтверждено",
    "Workspace state observed",
  ],
  SESSION_CONTINUATION: ["Продолжение сессии", "Session continuation"],
  SESSION_CONTINUED: ["Сессия продолжена", "Session continued"],
  SKILL_BUNDLE_CHANGED: ["Пакет навыка изменён", "Skill bundle changed"],
  SYSTEM_ASSISTANT_COMMAND: [
    "Команда системного помощника",
    "System assistant command",
  ],
  SYSTEM_ASSISTANT_CORE_PROMPT_UPDATED: [
    "Основные инструкции помощника обновлены",
    "Assistant core instructions updated",
  ],
  SYSTEM_ASSISTANT_HEARTBEAT_RECORDED: [
    "Состояние системного помощника подтверждено",
    "System assistant heartbeat recorded",
  ],
  SYSTEM_ASSISTANT_LABEL: ["Системный помощник", "System assistant"],
  SYSTEM_ASSISTANT_NAME: ["Kodex", "Kodex"],
  SYSTEM_ASSISTANT_PROVIDER_POLICY_UPDATED: [
    "Политика провайдеров помощника обновлена",
    "Assistant provider policy updated",
  ],
  SYSTEM_ASSISTANT_PURPOSE: [
    "Помощь в управлении платформой",
    "Help manage the platform",
  ],
  PROJECT_ASSISTANT_ROLE: ["Помощник Проекта", "Project assistant"],
  PROJECT_ASSISTANT_CREATED: [
    "Помощник Проекта создан",
    "Project assistant created",
  ],
  SYSTEM_ASSISTANT_ROLE_DESCRIPTION: [
    "Системный помощник владельца платформы",
    "Platform owner's system assistant",
  ],
  SYSTEM_ASSISTANT_RUNTIME_ENVIRONMENT_UPDATED: [
    "Окружение системного помощника обновлено",
    "System assistant environment updated",
  ],
  SUPPORT_VIEW_START: [
    "Начат просмотр от имени участника",
    "Started viewing as a member",
  ],
  SUPPORT_VIEW_STOP: [
    "Просмотр от имени участника завершён",
    "Stopped viewing as a member",
  ],
  SUPPORT_VIEW_EXPIRED: [
    "Время просмотра от имени участника истекло",
    "Member view expired",
  ],
  SUPPORT_VIEW_REVOKED: [
    "Право просмотра от имени участника отозвано",
    "Member view permission was revoked",
  ],
  SUPPORT_VIEW_READ: [
    "Просмотр данных от имени участника",
    "Viewed data as a member",
  ],
  SUPPORT_VIEW_DENIED: [
    "Отказ в просмотре от имени участника",
    "Member view denied",
  ],
  CHAT_ROOM_ACTIVITY: [
    "Действие в общем чате проекта",
    "Project group chat activity",
  ],
  CHAT_OVERVIEW_READ: [
    "Просмотр переписки в режиме обзора чатов",
    "Read a conversation in chat overview mode",
  ],
  CHAT_SHARE_PRIVATE: ["Общий доступ к чату закрыт", "Chat sharing disabled"],
  CHAT_SHARE_PROJECT: [
    "Чат открыт для чтения участникам проекта",
    "Chat shared with project members for reading",
  ],
  CHAT_SHARE_MEMBERS: [
    "Чат открыт для чтения выбранным участникам",
    "Chat shared with selected members for reading",
  ],
  SYSTEM_BASE_ROLE_IMAGE: ["Базовый системный образ", "Base system role image"],
  SYSTEM_ROLE_ADMINISTRATOR: ["Администратор", "Administrator"],
  SYSTEM_ROLE_AUDITOR: ["Аудитор", "Auditor"],
  SYSTEM_ROLE_BOOTSTRAP: [
    "Начальная настройка системной роли",
    "System role initial setup",
  ],
  SYSTEM_ROLE_MEMBER: ["Участник", "Member"],
  SYSTEM_ROLE_PROJECT_MEMBER: ["Участник проекта", "Project member"],
  SYSTEM_ROLE_PROJECT_MEMBER_DESCRIPTION: [
    "Просмотр выбранного проекта без прав на управление",
    "View the selected project without management permissions",
  ],
  SYSTEM_ROLE_OPERATOR: ["Оператор", "Operator"],
  SYSTEM_ROLE_OWNER: ["Владелец", "Owner"],
  WEB_ONLY_CORE_SUMMARY: [
    "Управление платформой через веб-интерфейс",
    "Manage the platform through the web interface",
  ],
  WORKFLOW_CREATED: ["Процесс создан", "Workflow created"],
  WORKFLOW_UPDATED: ["Процесс обновлён", "Workflow updated"],
} as const satisfies Record<string, readonly [string, string]>;

// Подписи известных платформенных прав не зависят от технического имени в API.
const platformCapabilityMessageKeys = {
  "platform.gate.request": {
    name: "serverMessages.CAPABILITY_GATE_REQUEST_NAME",
    description: "serverMessages.CAPABILITY_GATE_REQUEST_DESCRIPTION",
  },
  "platform.artifact.manage": {
    name: "assistant.planEditor.capabilities.platform_artifact_manage",
    description: "serverMessages.CAPABILITY_ARTIFACT_MANAGE_DESCRIPTION",
  },
  "platform.run.delegate": {
    name: "assistant.planEditor.capabilities.platform_run_delegate",
    description: "serverMessages.CAPABILITY_RUN_DELEGATE_DESCRIPTION",
  },
  "platform.run.launch": {
    name: "assistant.planEditor.capabilities.platform_run_launch",
    description: "serverMessages.CAPABILITY_RUN_LAUNCH_DESCRIPTION",
  },
} as const;

export function platformCapabilityMessages(key: string) {
  if (!Object.hasOwn(platformCapabilityMessageKeys, key)) return undefined;
  return platformCapabilityMessageKeys[
    key as keyof typeof platformCapabilityMessageKeys
  ];
}

export const serverMessageTokens = new Set([
  ...Object.keys(serverTokenTranslations),
  ...Object.keys(serverPermissionTokens),
]);

export function serverMessagesFor(
  locale: "ru" | "en",
  permissions: Record<ServerPermissionKey, PermissionLabel>,
): Record<string, string> {
  const column = locale === "ru" ? 0 : 1;
  return Object.fromEntries<string>([
    ...Object.entries(serverTokenTranslations).map(
      ([key, messages]): [string, string] => [key, messages[column]],
    ),
    ...Object.entries(serverPermissionTokens).map(
      ([key, [permission, field]]): [string, string] => [
        key,
        permissions[permission][field],
      ],
    ),
  ]);
}
