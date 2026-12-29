export const providerLifecycleMessages = {
  ru: {
    confirm: "Подтвердить команду",
    title: "Зависимости и удаление",
    refresh: "Перечитать состояние",
    kind: "Вид зависимости",
    search: "Поиск зависимостей",
    all: "Все виды",
    visible: "Видимых зависимостей: {count}",
    hidden:
      "Скрытых зависимостей: {count}. Они также учитываются сервером при удалении.",
    more: "Следующая страница",
    empty: "В этом фильтре видимых зависимостей нет",
    select: "Выбрать Run для отмены",
    selected: "Выбрано: {count} из 64",
    cancelQueued: "Отменить выбранные ожидающие Run: {count}",
    cancelConfirm:
      "Отменить выбранные ожидающие Run? Активное исполнение не будет прервано.",
    delete: "Запросить удаление",
    deleteConfirm:
      "Запросить удаление этой учётной записи? Новые назначения и запуски будут закрыты; активные зависимости и очистка могут задержать завершение.",
    pendingCleanup: "Осталось задач очистки: {count}",
    counts: "Все зависимости удаления",
    pending: "Исход прежней команды неизвестен. Новая команда не заменяет её.",
    retry: "Повторить исходную команду",
    originalVersion: "Исходная версия: {version}",
    result: "Результаты выбранных Run",
    resultItem: "Выбранный Run {index}",
    warmHelp:
      "Проверьте рабочую среду системного помощника; сервер завершит очистку после освобождения зависимости.",
    verification: "Проверка текущей авторизации",
    verificationScope:
      "Проверяется доступность каталога с текущими учётными данными; это не гарантия исполнения любой модели.",
    modelProbe: "Проверить вызов модели",
    modelProbeScope:
      "Минимальный запрос к модели {model} с текущими учётными данными",
    modelProbeConfirmation:
      "Будет отправлен короткий запрос к модели {model}. Лимит ответа — до 64 токенов, для Responses и моделей с настроенным рассуждением — до 1024. Провайдер может списать плату за запрос.",
    modelProbeSubmit: "Отправить пробный запрос",
    modelProbeProfileRequired:
      "Прямой запрос для этого профиля недоступен. Для настроенной модели используйте пробный запуск OpenCode.",
    catalogFromProbe: "Доступность подтверждена запросом к модели",
    catalogFromListingAndProbes: "Каталог API и проверенные вызовы моделей",
    requested: "Запрошено",
    completed: "Завершено",
    kinds: {
      AGENT: "Сотрудники с фиксированной учётной записью",
      PROVIDER_POOL: "Пулы учётных записей сотрудников",
      AUTOMATION: "Автоматизации",
      ACTIVE_TURN: "Активные Run",
      QUEUED_TURN: "Ожидающие Run",
      WARM_RUNTIME: "Рабочая среда системного помощника",
    },
    actions: {
      START_DEVICE: "Первоначальная авторизация устройства",
      DELETE: "Удаление учётной записи",
      VERIFY: "Проверка авторизации",
      REAUTHORIZE: "Повторная авторизация",
      CANCEL_QUEUED: "Отмена ожидающих Run",
    },
    states: {
      PENDING_BLOCKERS: "Ожидание зависимостей",
      CLEANUP_QUEUED: "Очистка в очереди",
      CLEANING: "Очистка выполняется",
      FAILED: "Очистка не завершилась",
      DELETED: "Удалено",
      PENDING: "Проверка в очереди",
      VERIFIED: "Проверено",
      STALE: "Источник изменился",
    },
    reasons: {
      WAITING_FOR_DEPENDENCIES: "Удаление ожидает освобождения зависимостей",
      CREDENTIAL_CLEANUP_PENDING: "Очистка учётных данных запланирована",
      CREDENTIAL_CLEANUP_IN_PROGRESS: "Учётные данные очищаются",
      CREDENTIAL_CLEANUP_FAILED:
        "Очистка завершилась ошибкой; состояние можно перечитать или повторить разрешённое удаление",
      ACCOUNT_DELETED: "Учётная запись удалена после очистки",
      VERIFICATION_PENDING: "Проверка текущих учётных данных запрошена",
      CREDENTIAL_REACHABILITY_VERIFIED: "Доступность каталога подтверждена",
      CREDENTIAL_VERIFICATION_FAILED:
        "Проверка доступности не завершилась успешно",
      MODEL_PROBE_VERIFIED: "Минимальный вызов подтверждён",
      MODEL_PROBE_FAILED: "Вызов модели не подтверждён",
      MODEL_PROBE_TIMEOUT:
        "Время проверки истекло. Провайдер мог принять запрос. Проверьте историю перед повтором.",
      MODEL_PROBE_BUDGET:
        "Модели не хватило токенов для завершения ответа. Проверьте лимит модели.",
      MODEL_PROBE_INVALID_REPLY:
        "Ответ не соответствует модели или протоколу. Проверьте идентификатор и формат API.",
      MODEL_PROBE_AUTHORIZATION_REJECTED:
        "Провайдер отклонил доступ. Проверьте ключ и права на модель.",
      MODEL_PROBE_NETWORK:
        "Сервер недоступен. Проверьте сеть и адрес провайдера.",
      MODEL_PROBE_UNAVAILABLE:
        "Модель недоступна. Проверьте её ID и наличие на сервере.",
      VERIFICATION_SOURCE_CHANGED:
        "Учётные данные изменились после запроса проверки",
    },
    outcomes: {
      CANCELLED: "Отменён",
      ALREADY_TERMINAL: "Уже завершён",
      BLOCKED: "Отмена сейчас недоступна",
      PERMISSION_REQUIRED: "Недостаточно прав",
      STALE: "Состояние изменилось",
      NOT_FOUND: "Run недоступен",
    },
  },
  en: {
    confirm: "Confirm command",
    title: "Dependencies and deletion",
    refresh: "Refresh current state",
    kind: "Dependency kind",
    search: "Search dependencies",
    all: "All kinds",
    visible: "Visible dependencies: {count}",
    hidden:
      "Hidden dependencies: {count}. The server also includes them when deciding deletion.",
    more: "Next page",
    empty: "No visible dependencies match this filter",
    select: "Select Run to cancel",
    selected: "Selected: {count} of 64",
    cancelQueued: "Cancel selected queued Runs: {count}",
    cancelConfirm:
      "Cancel the selected queued Runs? Active execution will not be interrupted.",
    delete: "Request deletion",
    deleteConfirm:
      "Request deletion of this account? New assignments and launches will be closed; active dependencies and cleanup may delay completion.",
    pendingCleanup: "Remaining cleanup tasks: {count}",
    counts: "All deletion dependencies",
    pending:
      "The previous command outcome is unknown. A new command cannot replace it.",
    retry: "Retry the original command",
    originalVersion: "Original version: {version}",
    result: "Selected Run outcomes",
    resultItem: "Selected Run {index}",
    warmHelp:
      "Check the system assistant runtime; the server finishes cleanup after the dependency is released.",
    verification: "Current authorization verification",
    verificationScope:
      "Checks catalog reachability with the current credentials; this does not guarantee execution of every model.",
    modelProbe: "Test a model request",
    modelProbeScope: "Minimal request to {model} with the current credentials",
    modelProbeConfirmation:
      "A short request will be sent to {model}. Output is capped at 64 tokens, or 1,024 for Responses or models configured for reasoning. Your provider may charge for the request.",
    modelProbeSubmit: "Send test request",
    modelProbeProfileRequired:
      "Direct verification is unavailable for this profile. Use an OpenCode test run for a configured model.",
    catalogFromProbe: "Availability verified by a model request",
    catalogFromListingAndProbes:
      "Provider API catalog and verified model requests",
    requested: "Requested",
    completed: "Completed",
    kinds: {
      AGENT: "Employees with a fixed account",
      PROVIDER_POOL: "Employee account pools",
      AUTOMATION: "Automations",
      ACTIVE_TURN: "Active Runs",
      QUEUED_TURN: "Queued Runs",
      WARM_RUNTIME: "System assistant runtime",
    },
    actions: {
      START_DEVICE: "Initial device authorization",
      DELETE: "Account deletion",
      VERIFY: "Authorization verification",
      REAUTHORIZE: "Reauthorization",
      CANCEL_QUEUED: "Queued Run cancellation",
    },
    states: {
      PENDING_BLOCKERS: "Waiting for dependencies",
      CLEANUP_QUEUED: "Cleanup queued",
      CLEANING: "Cleanup running",
      FAILED: "Cleanup failed",
      DELETED: "Deleted",
      PENDING: "Verification queued",
      VERIFIED: "Verified",
      STALE: "Source changed",
    },
    reasons: {
      WAITING_FOR_DEPENDENCIES: "Deletion is waiting for dependencies",
      CREDENTIAL_CLEANUP_PENDING: "Credential cleanup is queued",
      CREDENTIAL_CLEANUP_IN_PROGRESS: "Credentials are being cleaned up",
      CREDENTIAL_CLEANUP_FAILED:
        "Cleanup failed; refresh the state or retry deletion if permitted",
      ACCOUNT_DELETED: "The account was deleted after cleanup",
      VERIFICATION_PENDING: "Current credential verification was requested",
      CREDENTIAL_REACHABILITY_VERIFIED: "Catalog reachability is verified",
      CREDENTIAL_VERIFICATION_FAILED:
        "Reachability verification did not succeed",
      MODEL_PROBE_VERIFIED: "Minimal request verified",
      MODEL_PROBE_FAILED: "Model request could not be verified",
      MODEL_PROBE_TIMEOUT:
        "Test timed out. The provider may have accepted it. Check request history before retrying.",
      MODEL_PROBE_BUDGET:
        "The model ran out of tokens. Check its output limit.",
      MODEL_PROBE_INVALID_REPLY:
        "Unexpected model or response format. Check the model ID and protocol.",
      MODEL_PROBE_AUTHORIZATION_REJECTED:
        "Access denied. Check the key and model permissions.",
      MODEL_PROBE_NETWORK:
        "Server unreachable. Check the network and provider endpoint.",
      MODEL_PROBE_UNAVAILABLE:
        "Model unavailable. Check its ID and availability on the server.",
      VERIFICATION_SOURCE_CHANGED:
        "Credentials changed after verification was requested",
    },
    outcomes: {
      CANCELLED: "Cancelled",
      ALREADY_TERMINAL: "Already terminal",
      BLOCKED: "Cancellation is currently unavailable",
      PERMISSION_REQUIRED: "Permission required",
      STALE: "State changed",
      NOT_FOUND: "Run unavailable",
    },
  },
} as const;
