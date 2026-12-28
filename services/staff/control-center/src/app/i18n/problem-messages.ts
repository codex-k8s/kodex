export const problemMessages = {
  ru: {
    ACCESS_DENIED: "Недостаточно прав для этого действия.",
    RUN_EVENTS_UNAVAILABLE: "История событий временно недоступна.",
    RUN_NOT_FOUND: "Запуск не найден или у вас нет к нему доступа.",
    RUN_UNAVAILABLE:
      "Не удаётся получить обновления запуска. Данные могут устареть.",
    INVALID_RESUME: "Не удалось возобновить обновления. Обновите страницу.",
    STREAM_UNAVAILABLE:
      "Не удаётся получить обновления. Данные могут устареть.",
    PLATFORM_UNAVAILABLE: "Обновления платформы временно недоступны.",
    GAP_UNRECOVERABLE:
      "Часть обновлений недоступна. Обновите страницу, чтобы увидеть текущее состояние.",
    STOPPING: "Сервис перезапускается. Подождите несколько секунд.",
    validation: "Проверка не пройдена. Проверьте заполненные поля.",
    runFailed: "Не удалось завершить запуск. Проверьте историю выполнения.",
    buildFailed: "Не удалось собрать образ. Проверьте рецепт сборки.",
    syncFailed:
      "Не удалось обновить данные из Git. Проверьте подключение и путь к файлу.",
    operationUnsupported:
      "Эту операцию нельзя импортировать. Проверьте её описание в OpenAPI.",
    INVALID_INTEGRATION_PAGE:
      "Не удалось загрузить список интеграций. Сервер вернул некорректную страницу. Обновите список.",
    connectionLost:
      "Нет ответа от сервера. Проверьте соединение и текущее состояние операции.",
    INTERNAL:
      "При обработке запроса произошла ошибка. Проверьте результат операции перед повтором.",
    INVALID_REQUEST: "Проверьте введённые данные и обязательные поля.",
    PERMISSION_DENIED: "У вас нет прав на это действие.",
    RESOURCE_IN_USE:
      "Сначала уберите связанные назначения, затем повторите действие.",
    STATE_CONFLICT:
      "Действие недоступно в текущем состоянии объекта. Обновите данные.",
    VERSION_OR_STATE_CONFLICT:
      "Объект изменился. Обновите данные и проверьте изменения.",
    REQUEST_CANCELED:
      "Ожидание ответа прервано. Проверьте результат операции перед повтором.",
    DEADLINE_EXCEEDED:
      "Время ожидания ответа истекло. Проверьте результат операции перед повтором.",
    ORIGIN_REJECTED:
      "Доступ с этого сайта запрещён. Откройте Kodex по адресу вашей организации.",
    INVALID_UPSTREAM_RESPONSE:
      "Сервис вернул неполные данные. Обновите страницу.",
    UPSTREAM_RESPONSE_INVALID:
      "Не удалось проверить ответ сервиса. Обновите страницу.",
    PAYLOAD_TOO_LARGE: "Слишком много данных. Уменьшите объём запроса.",
    UPSTREAM_PAYLOAD_TOO_LARGE:
      "Ответ сервиса слишком велик. Уменьшите объём запрошенных данных.",
    UNSUPPORTED_MEDIA_TYPE:
      "Формат данных не поддерживается. Выберите другой формат.",
    PROVIDER_DEVICE_AUTHORIZATION_UNAVAILABLE:
      "Не удалось подключить устройство. Повторите авторизацию позже.",
    TRANSCRIPTION_RATE_LIMITED:
      "Слишком много запросов на распознавание речи. Запись не отправлялась повторно.",
    KUBERNETES_CONFIGURATION_PLAN_UNSUPPORTED:
      "Этот план изменения настроек Kubernetes не поддерживается.",
    LEGACY_REWORK_SCOPE_UNSUPPORTED:
      "В этом процессе доработка поддерживает только материалы и одно чтение за раз.",
    LEGACY_REWORK_WRITE_REQUIRES_RECONCILIATION:
      "Запись во внешней системе уже выполнялась. Сверьте результат по квитанции.",
    LEGACY_REWORK_PARENT_BUSY:
      "Дождитесь завершения работы координатора и обновите согласование.",
    LEGACY_REWORK_DELIVERY_BLOCKED:
      "Не удалось передать исправленный результат координатору. Проверьте согласования, права и исходные материалы.",
    PROMPT_TEMPLATE_VARIABLE_UNKNOWN:
      "Неизвестная переменная шаблона. Выберите переменную из списка.",
    PROMPT_TEMPLATE_SYNTAX_INVALID: "Проверьте синтаксис шаблона.",
    PROMPT_TEMPLATE_EXECUTION_INVALID:
      "Тип переменной несовместим с операцией шаблона.",
    PROMPT_SLOT_INVALID:
      "Поместите вставку шаблона отдельно от других выражений.",
    PROMPT_CONTEXT_INVALID:
      "Проверьте переменные и доступный контекст инструкции.",
    PROMPT_TASK_MESSAGE_REQUIRED:
      "Вставьте задание первого сообщения один раз вне условий и циклов.",
    EMAIL_MAILBOX_SYNTAX_INVALID:
      "Проверьте синтаксис YAML в описании почтового ящика.",
    EMAIL_MAILBOX_CONFIGURATION_INVALID: "Проверьте параметры почтового ящика.",
    EMAIL_MAILBOX_CREDENTIAL_MISMATCH:
      "Учётные данные не подходят для этого почтового ящика.",
    ENVIRONMENT_VALIDATION_FAILED:
      "Не удалось проверить окружение. Проверьте образ, инструменты и параметры доступа.",
    ROLE_IMAGE_CONFIGURATION_INVALID:
      "Настройки образа несовместимы с текущим каталогом.",
    REVISION_CONTENT_INVALID: "Проверьте содержимое новой версии документа.",
    REVISION_SYNTAX_INVALID:
      "Проверьте синтаксис документа и выбранный формат.",
    REVISION_SEMANTICS_INVALID: "Проверьте значения полей и связи между ними.",
    BASE_PULL_FAILED:
      "Не удалось загрузить базовый образ. Проверьте адрес и доступ к реестру.",
    INSTALLATION_FAILED:
      "Не удалось установить зависимости образа. Проверьте команды установки.",
    PROVENANCE_INVALID:
      "Не удалось подтвердить происхождение собранного образа.",
    RUNTIME_FINALIZATION_FAILED: "Не удалось подготовить образ к запуску.",
    SOLVE_FAILED: "Не удалось выполнить этапы сборки образа. Проверьте рецепт.",
    STAGING_PUSH_FAILED:
      "Не удалось сохранить образ в реестре. Проверьте доступ на запись.",
    OPERATION_ID_REQUIRED: "Укажите идентификатор операции.",
    OPERATION_ID_UNSUPPORTED: "Идентификатор операции не поддерживается.",
    HTTP_METHOD_UNSUPPORTED: "Метод HTTP не поддерживается.",
    PATH_UNSUPPORTED: "Путь операции не поддерживается.",
    SERVER_ORIGIN_UNSUPPORTED: "Проверьте адрес сервера и использование HTTPS.",
    SECURITY_SCHEME_UNSUPPORTED: "Способ авторизации не поддерживается.",
    INPUT_SCHEMA_UNSUPPORTED: "Схема входных данных не поддерживается.",
    PARAMETER_UNSUPPORTED: "Параметр операции не поддерживается.",
    REQUEST_BODY_UNSUPPORTED: "Формат тела запроса не поддерживается.",
    RESPONSES_UNSUPPORTED: "Описание ответов операции не поддерживается.",
    RESPONSE_MEDIA_UNSUPPORTED: "Формат ответа не поддерживается.",
    CALLBACKS_UNSUPPORTED: "Обратные вызовы не поддерживаются.",
    PROXY_RESPONSE_CACHE_VERSION_UNQUALIFIED:
      "Не удалось проверить кеширование ответов в этой версии прокси.",
    REQUIRED_POLICY_HAS_NO_ENFORCEMENT:
      "Настройки модели не гарантируют соблюдение обязательной политики кеширования.",
    QUALIFICATION_UNAVAILABLE:
      "Не удалось подтвердить поддержку выбранной политики кеширования.",
    NO_STORE_UNSUPPORTED: "Провайдер не поддерживает запрет хранения данных.",
    EXACT_ROUTE_NOT_QUALIFIED:
      "Для выбранного маршрута модели не подтверждена поддержка политики кеширования.",
  },
  en: {
    ACCESS_DENIED: "You do not have permission for this action.",
    RUN_EVENTS_UNAVAILABLE: "The event history is temporarily unavailable.",
    RUN_NOT_FOUND: "The run was not found or you do not have access to it.",
    RUN_UNAVAILABLE: "Cannot receive run updates. The data may be out of date.",
    INVALID_RESUME: "Could not resume updates. Refresh the page.",
    STREAM_UNAVAILABLE: "Cannot receive updates. The data may be out of date.",
    PLATFORM_UNAVAILABLE: "Platform updates are temporarily unavailable.",
    GAP_UNRECOVERABLE:
      "Some updates are missing. Refresh the page to see the current state.",
    STOPPING: "The service is restarting. Wait a few seconds.",
    validation: "Validation failed. Check the fields you entered.",
    runFailed: "The run could not finish. Check the run history.",
    buildFailed: "The image could not be built. Check the build recipe.",
    syncFailed: "Could not sync from Git. Check the connection and file path.",
    operationUnsupported:
      "This operation cannot be imported. Check its OpenAPI definition.",
    INVALID_INTEGRATION_PAGE:
      "The server returned an invalid page of integrations. Refresh the list.",
    connectionLost:
      "No response from the server. Check your connection and the current operation status.",
    INTERNAL:
      "The server could not process the request. Check the outcome before trying again.",
    INVALID_REQUEST: "Check the values you entered and all required fields.",
    PERMISSION_DENIED: "You do not have permission for this action.",
    RESOURCE_IN_USE: "Remove the linked assignments first, then try again.",
    STATE_CONFLICT:
      "This action is unavailable in the current state. Refresh the data.",
    VERSION_OR_STATE_CONFLICT:
      "This item has changed. Refresh the data and review the changes.",
    REQUEST_CANCELED:
      "The wait for a response was interrupted. Check the outcome before trying again.",
    DEADLINE_EXCEEDED:
      "The request timed out. Check the outcome before trying again.",
    ORIGIN_REJECTED:
      "Access from this site is blocked. Open Kodex at your organization’s address.",
    INVALID_UPSTREAM_RESPONSE:
      "The service returned incomplete data. Refresh the page.",
    UPSTREAM_RESPONSE_INVALID:
      "The service response could not be verified. Refresh the page.",
    PAYLOAD_TOO_LARGE: "Too much data. Reduce the size of the request.",
    UPSTREAM_PAYLOAD_TOO_LARGE: "The response is too large. Request less data.",
    UNSUPPORTED_MEDIA_TYPE:
      "This data format is not supported. Choose another format.",
    PROVIDER_DEVICE_AUTHORIZATION_UNAVAILABLE:
      "Could not connect the device. Try authorizing it later.",
    TRANSCRIPTION_RATE_LIMITED:
      "Too many transcription requests. The recording was not sent again.",
    KUBERNETES_CONFIGURATION_PLAN_UNSUPPORTED:
      "This Kubernetes configuration plan is not supported.",
    LEGACY_REWORK_SCOPE_UNSUPPORTED:
      "Rework in this workflow supports only artifacts and one read at a time.",
    LEGACY_REWORK_WRITE_REQUIRES_RECONCILIATION:
      "An external write was attempted. Check the receipt for the outcome.",
    LEGACY_REWORK_PARENT_BUSY:
      "Wait for the coordinator to finish, then refresh the approval.",
    LEGACY_REWORK_DELIVERY_BLOCKED:
      "Could not deliver the revision to the coordinator. Check approvals, permissions and source materials.",
    PROMPT_TEMPLATE_VARIABLE_UNKNOWN:
      "Unknown template variable. Select a variable from the list.",
    PROMPT_TEMPLATE_SYNTAX_INVALID: "Check the template syntax.",
    PROMPT_TEMPLATE_EXECUTION_INVALID:
      "The variable type is incompatible with the template operation.",
    PROMPT_SLOT_INVALID: "Place the template slot in a separate expression.",
    PROMPT_CONTEXT_INVALID:
      "Check the instruction variables and available context.",
    PROMPT_TASK_MESSAGE_REQUIRED:
      "Insert the first message once outside conditions and loops.",
    EMAIL_MAILBOX_SYNTAX_INVALID:
      "Check the YAML syntax in the mailbox definition.",
    EMAIL_MAILBOX_CONFIGURATION_INVALID: "Check the mailbox settings.",
    EMAIL_MAILBOX_CREDENTIAL_MISMATCH:
      "The credentials do not match this mailbox.",
    ENVIRONMENT_VALIDATION_FAILED:
      "Could not validate the environment. Check the image, tools and access settings.",
    ROLE_IMAGE_CONFIGURATION_INVALID:
      "The image settings are incompatible with the current catalog.",
    REVISION_CONTENT_INVALID:
      "Check the contents of the new document revision.",
    REVISION_SYNTAX_INVALID: "Check the document syntax and selected format.",
    REVISION_SEMANTICS_INVALID:
      "Check the field values and their relationships.",
    BASE_PULL_FAILED:
      "Could not download the base image. Check the registry address and access.",
    INSTALLATION_FAILED:
      "Could not install image dependencies. Check the installation commands.",
    PROVENANCE_INVALID: "Could not verify the origin of the built image.",
    RUNTIME_FINALIZATION_FAILED: "Could not prepare the image for execution.",
    SOLVE_FAILED: "Could not complete the image build steps. Check the recipe.",
    STAGING_PUSH_FAILED:
      "Could not save the image to the registry. Check write access.",
    OPERATION_ID_REQUIRED: "Provide an operation ID.",
    OPERATION_ID_UNSUPPORTED: "This operation ID is not supported.",
    HTTP_METHOD_UNSUPPORTED: "This HTTP method is not supported.",
    PATH_UNSUPPORTED: "This operation path is not supported.",
    SERVER_ORIGIN_UNSUPPORTED: "Check the server address and HTTPS settings.",
    SECURITY_SCHEME_UNSUPPORTED: "This authentication method is not supported.",
    INPUT_SCHEMA_UNSUPPORTED: "This input schema is not supported.",
    PARAMETER_UNSUPPORTED: "This operation parameter is not supported.",
    REQUEST_BODY_UNSUPPORTED: "This request body format is not supported.",
    RESPONSES_UNSUPPORTED: "This response definition is not supported.",
    RESPONSE_MEDIA_UNSUPPORTED: "This response format is not supported.",
    CALLBACKS_UNSUPPORTED: "Callbacks are not supported.",
    PROXY_RESPONSE_CACHE_VERSION_UNQUALIFIED:
      "Response caching could not be verified for this proxy version.",
    REQUIRED_POLICY_HAS_NO_ENFORCEMENT:
      "The model settings cannot enforce the required caching policy.",
    QUALIFICATION_UNAVAILABLE:
      "Support for the selected caching policy could not be verified.",
    NO_STORE_UNSUPPORTED:
      "The provider does not support disabling data storage.",
    EXACT_ROUTE_NOT_QUALIFIED:
      "The selected model route has not been verified for this caching policy.",
  },
};
