export const kubernetesIdentitySetupMessages = {
  ru: {
    title: "Личное подключение Kubernetes",
    sharedTitle: "Сервисное подключение Kubernetes",
    sharedHint:
      "Для общего подключения укажите идентификатор кластера, заданный оператором, и идентификатор активной служебной учётной записи. После сохранения откройте сервисное подключение Kubernetes и настройте доступ. Не вставляйте сюда kubeconfig, адрес API или токен.",
    personalHint:
      "Укажите идентификатор кластера, заданный оператором. Оставьте служебную учётную запись пустой. Каждый пользователь настраивает свой доступ в разделе «Мои подключения».",
    identityRequirement:
      "Для проверки кластера учётной записи нужно право get на пространство имён kube-system. Права на чтение и изменение ресурсов и выполнение команд проверяются отдельно.",
    description:
      "На своём компьютере откройте мастер Kodex → «Вход и сеть» → «Файлы Kubernetes» и выберите Kubeconfig. В браузер перенесите только размер и SHA-256. Мастер передаёт файл напрямую защищённому серверу. Ниже также приведены команды для терминала.",
    export:
      "1. В мастере укажите исходный файл и оба имени контекста. Нажмите «Экспортировать контекст». Не передавайте исходный kubeconfig или файл экспорта в браузер, чат либо сотруднику.",
    exportContext: "Контекст из Control Center — {value}",
    requirementsUnavailable:
      "Требования локального экспорта недоступны или изменились. Обновите подключение; новая подготовка заблокирована.",
    inspect: "2. Получите размер и SHA256 именно экспортированного файла",
    digest: "SHA256 файла",
    bytes: "Размер файла в байтах",
    begin: "Подготовить загрузку",
    admission: "3. Скачайте одноразовый допуск",
    download: "Скачать допуск для мастера или CLI",
    protect:
      "В свойствах файла оставьте доступ только себе. Файл содержит одноразовый секрет. Не передавайте его сотруднику, в чат или аргументы команд.",
    upload:
      "4. Выберите допуск в мастере и нажмите «Передать файл». При потере ответа выберите «Сверить результат».",
    refresh: "Прочитать состояние",
    cancel: "Отменить настройку",
    unknown:
      "Результат записи не подтверждён. Прочитайте состояние по исходному ключу; повторная загрузка автоматически не выполняется.",
    selector: "Найти настройку",
    setupRef: "Ссылка настройки",
    beginKey: "Ключ исходной подготовки",
    key: "Ключ или ссылка",
    recovery:
      "Повторное чтение не восстанавливает одноразовый допуск. Если он утрачен, отмените незавершённую настройку перед новой подготовкой.",
    testRequired:
      "Identity сохранена. Обновите подключение и выполните его проверку: создание identity ещё не подтверждает актуальные права Kubernetes.",
    reload: "Обновить подключение для проверки",
    identity: "Identity: {ref}, ревизия {revision}",
    expiry: "Допуск до {value}",
    states: {
      PREPARED: "Ожидает локальной загрузки",
      ATTEMPTING: "Загрузка начата",
      COMPLETED: "Требуется проверка подключения",
      CANCELLED: "Настройка отменена",
      EXPIRED: "Допуск истёк",
      UNKNOWN: "Результат загрузки неизвестен; повтор запрещён",
      ACK_REJECTED: "Ответ загрузки отклонён; требуется новая настройка",
    },
    reasons: {
      SETUP_EXPIRED_PENDING_CLOSURE:
        "Допуск истёк; сервер завершает закрытие настройки.",
      SETUP_COMPLETION_REQUIRED:
        "Необходимо сверить завершение исходной загрузки.",
      SETUP_ACK_REJECTED: "Ответ загрузки не соответствует выданному допуску.",
      SETUP_ACK_CONFLICT: "Получены противоречивые сведения о загрузке.",
    },
  },
  en: {
    title: "Personal Kubernetes connection",
    sharedTitle: "Service Kubernetes connection",
    sharedHint:
      "For shared access, enter the operator’s cluster target ID and an active service identity ID. After saving, open the service Kubernetes connection to configure access. Do not paste a kubeconfig, API URL or token here.",
    personalHint:
      "Enter the operator’s cluster target ID and leave the service identity blank. Each user sets up access under My connections.",
    identityRequirement:
      "The current profile requires the selected identity to get Namespace kube-system for cluster verification. Identity health does not confirm CRUD, exec or whole-cluster permissions.",
    description:
      "Open the Kodex desktop wizard → «Вход и сеть» → «Файлы Kubernetes» → Kubeconfig. Only enter the size and SHA-256 here. The wizard uploads directly to the secure broker. Terminal commands are also shown below.",
    export:
      "1. Export the selected local context into a new private file. Never send the source or exported kubeconfig to the browser, chat or agent.",
    exportContext: "This connection's canonical context name: {value}",
    requirementsUnavailable:
      "Local export requirements are unavailable or changed. Refresh the connection; new setup is blocked.",
    inspect: "2. Inspect the exact exported file",
    digest: "File SHA256",
    bytes: "File size in bytes",
    begin: "Prepare upload",
    admission: "3. Download the one-time admission",
    download: "Download admission for wizard or CLI",
    protect:
      "Restrict the admission file permissions: it contains a one-time secret. Do not share it with an agent, chat or command arguments.",
    upload:
      "4. Select the admission file in the wizard and click «Передать файл». If the response is lost, click «Сверить результат».",
    refresh: "Read setup status",
    cancel: "Cancel setup",
    unknown:
      "The mutation outcome is unconfirmed. Read status using the original key; upload is never repeated automatically.",
    selector: "Find setup",
    setupRef: "Setup reference",
    beginKey: "Original Begin key",
    key: "Key or reference",
    recovery:
      "Reading status cannot recover the one-time admission. If lost, cancel the unfinished setup before preparing another.",
    testRequired:
      "Identity was stored. Refresh and test the connection: identity creation does not confirm current Kubernetes permissions.",
    reload: "Refresh connection for testing",
    identity: "Identity: {ref}, revision {revision}",
    expiry: "Admission expires at {value}",
    states: {
      PREPARED: "Awaiting local upload",
      ATTEMPTING: "Upload started",
      COMPLETED: "Connection test required",
      CANCELLED: "Setup cancelled",
      EXPIRED: "Admission expired",
      UNKNOWN: "Upload outcome unknown; retry prohibited",
      ACK_REJECTED: "Upload acknowledgement rejected; new setup required",
    },
    reasons: {
      SETUP_EXPIRED_PENDING_CLOSURE:
        "Admission expired; the server is closing the setup.",
      SETUP_COMPLETION_REQUIRED: "Reconcile the original upload completion.",
      SETUP_ACK_REJECTED:
        "The upload acknowledgement does not match its admission.",
      SETUP_ACK_CONFLICT: "Conflicting upload facts were received.",
    },
  },
};
