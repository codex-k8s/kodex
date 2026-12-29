export const routeReviewMessages = {
  ru: {
    local: {
      add: "Добавить локального провайдера",
      steps:
        "Укажите адрес и тип API. После проверки адреса подтвердите сетевой доступ. Ключ понадобится после публикации маршрута.",
      url: "Базовый URL",
      urlHint:
        "Можно вставить полный адрес каталога с /api/v1/models. Для подключения оставим /api/v1.",
      normalized: "Адрес для подключения — {url}",
      api: "Тип API",
      apiKey: "API-ключ",
      saved: "Ключ сохранён в службе секретов.",
      safety:
        "После отправки поле очистится. Ключ хранится в службе секретов и не отображается повторно.",
      invalid:
        "Укажите частный IPv4 или внутреннее DNS-имя с портом. Используйте HTTP без параметров и реквизитов.",
      failed: "Не удалось подготовить заявку. Повторите попытку.",
      consent: "Разрешаю HTTP для этого адреса и типа API",
      warning:
        "По HTTP ключ API и содержимое запросов передаются открытым текстом. Используйте только доверенную локальную сеть.",
      review: "Проверить адрес",
      checking: "Проверяются адрес и каталог",
      afterConnection: "Список моделей появится после проверки ключа.",
      waiting:
        "После публикации вы сможете ввести ключ. Если закрыть окно, подключение можно продолжить из списка заявок.",
      connect: "Проверить и подключить",
      models: "Модели сервера",
      polling: "Каталог проверяется. Список обновится автоматически.",
      stillPending:
        "Проверка каталога продолжается. Чтобы узнать результат, повторите загрузку списка.",
      empty: "В каталоге этого подключения нет моделей.",
      manual:
        "Если сервер не выдаёт список, введите точный ID модели для пробного запроса.",
      invalidModel: "Укажите допустимый ID модели длиной до 128 символов.",
      refresh: "Обновить список моделей",
      reload: "Повторить загрузку списка",
      more: "Показать ещё",
      failure: {
        UNAVAILABLE:
          "Не удалось подключиться к серверу. Проверьте адрес, порт и доступ из сети платформы.",
        AUTHORIZATION_REJECTED:
          "Сервер отклонил ключ. Проверьте права и замените ключ при необходимости.",
        UNVERIFIED_SOURCE:
          "Сервер не вернул совместимый список моделей. Проверьте тип API или укажите модель вручную.",
      },
    },
    expired: "Срок подтверждения истёк. Дождитесь повторной проверки.",
    create: "Создать и одобрить",
    approve: "Одобрить",
    decline: "Отклонить",
    title: "Проверка маршрута",
    reason: "Причина отказа",
    network: "Разрешаемые сетевые адреса",
    models: "Модели",
    endpoint: "Адрес и протокол",
    expires: "Подтвердите до {time}",
    confirm: "Подтверждаю сетевой доступ к перечисленным адресам",
    choose: "Выберите причину",
    notice:
      "Одобрение действует только для проверенной версии заявки. Аккаунт можно подключить после публикации.",
    steps: {
      WAITING: "В очереди на автоматическую проверку",
      CHECKING: "Проверяются DNS, сертификат и каталог",
      VERIFIED: "План проверен",
      CHECK_FAILED: "Проверка не пройдена",
      APPROVED: "Ожидает публикации",
      CATALOG: "Подготовка каталога",
      EGRESS: "Проверка сетевого шлюза",
      BROKER: "Проверка службы секретов",
      CONTROL_PLANE: "Обновление Control Plane",
      VERIFYING: "Сверка версий служб",
      PUBLISHED: "Опубликован",
      RECOVERY_REQUIRED: "Требуется сверка публикации",
      DECLINED: "Отклонена",
      CANCELLED: "Отозвана",
    },
    reasons: {
      NETWORK_POLICY: "Сетевые ограничения",
      UNSUPPORTED_MODELS: "Модели не поддерживаются",
      DUPLICATE_ROUTE: "Такой маршрут уже есть",
      BUSINESS_POLICY: "Не соответствует правилам организации",
      DNS_FAILED: "Не удалось получить адреса сервера.",
      TLS_FAILED:
        "Не удалось установить защищённое соединение. Проверьте доступность сервера и его сертификат.",
      ADDRESS_DENIED: "Среди адресов сервера есть запрещённый.",
      CATALOG_CONFLICT: "Маршрут несовместим с действующим каталогом.",
      TARGET_CHANGED: "Установка изменилась. Требуется повторная проверка.",
      COMPONENT_UNAVAILABLE: "Одна из служб не подтвердила готовность.",
    },
  },
  en: {
    local: {
      add: "Add local provider",
      steps:
        "Enter the endpoint and API type. Review the network addresses and approve access. You will need the key once the route is published.",
      url: "Base URL",
      urlHint:
        "You can paste the full catalog URL ending in /api/v1/models. The connection will use /api/v1.",
      normalized: "Connecting to {url}",
      api: "API type",
      apiKey: "API key",
      saved: "Key stored in Secret Broker.",
      safety:
        "This field is cleared after submission. Secret Broker stores the key and never displays it again.",
      invalid:
        "Enter a private IPv4 address or internal DNS name with a port. Use HTTP without query parameters or credentials.",
      failed: "Could not prepare this request. Try again.",
      consent: "Allow HTTP for this endpoint and API type",
      warning:
        "HTTP sends your API key and request contents in plain text. Use only a trusted local network.",
      review: "Check endpoint",
      checking: "Checking address and catalog",
      afterConnection:
        "Models will be listed once the API key has been checked.",
      waiting:
        "Enter your key once the route is published. If you close this dialog, resume from the requests list.",
      connect: "Check and connect",
      models: "Server models",
      polling: "Checking the catalog. The list will update automatically.",
      stillPending:
        "The catalog check is still in progress. Retry loading the list to see the result.",
      empty: "The catalog for this connection has no models.",
      manual:
        "If the server does not list models, enter the exact model ID to send a test request.",
      invalidModel: "Enter a valid model ID of up to 128 characters.",
      refresh: "Refresh model list",
      reload: "Retry loading the list",
      more: "Show more",
      failure: {
        UNAVAILABLE:
          "Could not connect to the server. Check the endpoint, port and network access from the platform.",
        AUTHORIZATION_REJECTED:
          "The server rejected the key. Check permissions and replace the key if needed.",
        UNVERIFIED_SOURCE:
          "The server did not return a compatible model list. Check the API type or enter a model ID manually.",
      },
    },
    expired: "This plan has expired. Wait for verification to finish again.",
    create: "Create and approve",
    approve: "Approve",
    decline: "Decline",
    title: "Review provider route",
    reason: "Reason for declining",
    network: "Allowed network addresses",
    models: "Models",
    endpoint: "Endpoint and protocol",
    expires: "Confirm by {time}",
    confirm: "Allow network access to the listed addresses",
    choose: "Select a reason",
    notice:
      "Verification applies to this request version. Connect your account after publication.",
    steps: {
      WAITING: "Queued for automated checks",
      CHECKING: "Checking DNS, certificate and catalog",
      VERIFIED: "Plan verified",
      CHECK_FAILED: "Checks failed",
      APPROVED: "Awaiting publication",
      CATALOG: "Preparing catalog",
      EGRESS: "Checking egress gateway",
      BROKER: "Checking secret broker",
      CONTROL_PLANE: "Updating Control Plane",
      VERIFYING: "Verifying service revisions",
      PUBLISHED: "Published",
      RECOVERY_REQUIRED: "Publication needs reconciliation",
      DECLINED: "Declined",
      CANCELLED: "Cancelled",
    },
    reasons: {
      NETWORK_POLICY: "Network policy",
      UNSUPPORTED_MODELS: "Unsupported models",
      DUPLICATE_ROUTE: "Route already exists",
      BUSINESS_POLICY: "Organization policy",
      DNS_FAILED: "Could not resolve the host.",
      TLS_FAILED:
        "Could not establish a secure connection. Check server availability and its certificate.",
      ADDRESS_DENIED: "The host resolves to a blocked address.",
      CATALOG_CONFLICT: "The route conflicts with the active catalog.",
      TARGET_CHANGED: "Installation changed. Verify again.",
      COMPONENT_UNAVAILABLE: "A service has not confirmed readiness.",
    },
  },
};
