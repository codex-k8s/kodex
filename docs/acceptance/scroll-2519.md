---
id: QA-SCROLL-2519
title: Прокрутка списков и истории в Control Center
type: acceptance
status: approved
owner: developer
version: 1.0.3
updated: 2026-12-19
---

# Прокрутка списков и истории в Control Center

Карта для [задачи #2519](https://github.com/codex-k8s/kodex/issues/2519), [PR #2520](https://github.com/codex-k8s/kodex/pull/2520) и [проверок F01–F06](agent-freedom-2519.md). Пути в таблицах относятся к `services/staff/control-center/src`. Приведены точки входа и ожидаемые результаты. Результаты браузерных проверок фиксируются отдельно с указанием сборки, числа записей и фактических запросов.

## Общий механизм

В `shared/ui/async-entity-picker.ts` функция `useCursorInfiniteScroll` наблюдает за меткой в своей области прокрутки. Если метка находится вне переданного элемента, наблюдается окно браузера. Каждая смена непустого курсора повторно связывает наблюдение, поэтому короткая страница не оставляет пустую область. Повторный курсор, занятость, ошибка и отложенные уведомления после отключения останавливают автоматическую загрузку. История запросов сбрасывается при смене контекста или сбросе курсора. Переход из занятого состояния в свободное сам по себе не сбрасывает историю.

`shared/ui/ScrollLoader.vue` передаёт событие `load`, объявляет состояние и предлагает ручной повтор при ошибке. У списков со своей разметкой состояние и повтор принадлежат конкретной панели. HTTP-запрос отменяет владелец данных через AbortController или отклоняет ответ по поколению запроса. `shared/ui/cursor-list.ts` вычисляет размер страницы по области и высоте строк. Отдельно проверяются новые данные, полученные через WebSocket.

## Глубокая история одной работы

При открытии чата с 18 продолжениями Chrome запросил 23 графа, 23 журнала и 36 карточек результатов. Пара одновременных открытий исчерпала допуск шлюза, появились ответы 429, включая обновление браузерной сессии. Лимит сервера оставляем в силе. Первое окно истории должно ограничивать именно сетевые чтения, включая загрузку карточек. Счётчик отрисованных сообщений этого не делает.

| Вход и полномочия | Чтение и связывание | Выход, ошибка и потребители |
|---|---|---|
| Пользователь открывает чат или возвращается к нему. GET /runs с logicalWorksOnly и workRef, проверенная сессия и область проекта в Control API | Шлюз вызывает ListRuns с прежним контекстом субъекта. В одном снимке PostgreSQL Control Plane сначала проверяет run.view для каждой работы. В том же порядке, что executionRootRefs, выбирается первый доступный незавершённый корень earliestActiveRootRef | Пустое значение допустимо для завершённой работы. Ссылка вне списка недопустима. Поле не выдаёт права на запуск и не содержит сообщений. У каталога сохраняется прежний курсор. Записи, событий и ключей повтора нет |
| Открытие последних сообщений, в том числе по ссылке на старый запуск | Загружаем последние исполнения и все исполнения начиная с первого незавершённого. Граф, журнал, сообщения и карточки файлов читаются по прежним защищённым операциям. При выборе отдельной сессии проверяем точного адресата | Заголовок и доступность действий учитывают одновременно выполняемые ветки. Ошибка загрузки не расширяет права. Новая сессия, организация, изменение прав и смена отладки исключают применение запоздалого ответа |
| Прокрутка вверх, клавиатура и возврат после потери связи | Верхняя метка сначала показывает уже прочитанные строки, затем добавляет более ранние исполнения. Перед применением сверяем текущий состав, сохраняем позицию и не дублируем строки | Подгрузка и повтор после ошибки только читают историю. Отправка команд и повторное исполнение исключены. Обновление прав требует повторного чтения видимых подробностей |

Проверять в двух окнах одного чата. Сверить число запросов, отсутствие 429, совпадение полного набора ключей после прокрутки, сохранение активной ветки и положения видимой строки после досылки.

## Экраны и обработчики

| Экран | Компонент и владелец загрузки | Что сверять |
|---|---|---|
| Общий чат, сессия, модальное окно | `RunPage`, `RunTranscript.showEarlier`, `runs/transcript-scroll.ts`, `transcript-subscriptions.ts` | Метка сверху в истории. Записи открываются по 50, включая длинную группу инструментов. Сравнить первую видимую строку и её смещение после вставки и позднего изменения высоты. Сохранить детали, непрочитанное и открытую карточку |
| Помощники проекта и организации | `AssistantWorkspace.showEarlierTurns`, `assistant/store.ts` с `loadMoreHistory`, раздельные области истории для телефона и широкого экрана | Не запрашивать скрытый список. При возврате соединения не дублировать сессии и сообщения |
| Проекты и ветви дерева чатов | `ChatNavigation.load`, `ChatProjectSection.load`, `workCatalog.loadMore`, `AssistantChatBranch.load`, `chat-navigation/catalog.ts` | Раскрытая ветвь, текущий адрес и порядок закреплений не меняются при добавлении. Смена проекта и поиска инвалидирует старый курсор |
| Главная, глобальный поиск | `AppShell` и `platform.loadMoreSearch`, `HomeAttentionCenter`, `HomeGateRows`, `HomeResultRows`, `HomeResultCatalog.load`, `home/result-catalog.ts` | У карточек локальное открытие порциями по пять и отдельные серверные курсоры. При изменении поисковой фразы не передавать старый курсор |
| Проекты и корзина | `ProjectsPage.load`, `applyRealtimeSnapshot` | Не смешивать страницы поиска, активных и удалённых проектов |
| Работы и решения | `RunsPage`, `RunsBoard`, `workboard/logical-works.ts`, `DecisionsPage.loadCatalog`, `workboard/gate-catalog.ts` | Один корень работы на строку. Сверить общий счётчик, фильтры, поиск, раскрытие и адреса дочерних сессий |
| ИИ-сотрудники | `AgentsPage`, `AgentCatalog`, `agents/catalog/store.ts`, `EffectiveCapabilityCatalog.load`, `TemplateVariableCatalog.loadMore` | Состояние после смены проекта, версии, поиска, источника переменных и прав |
| Процессы и общие каталоги | `WorkflowsPage`, `OrganizationCatalog.load`, `WorkflowDetailPage` | Список и каталог выбора в редакторе имеют разные курсоры |
| Автоматизации | `AutomationsWorkspace.loadList`, `loadRevisions`, `loadRuns` | После снимка из WebSocket вторая HTTP-страница не должна получить отменённый сигнал, третья использует курсор второй. Отдельно проверить историю версий и запусков |
| Аудит | `AuditPage.loadMore`, `platform.loadMoreAudit` | Смена проекта, запроса и показа технических событий. Ошибка допускает повтор. Фокус и открытые технические сведения сохраняются при прокрутке |
| Участники, группы, роли и назначения | `AccessPage`, `ParticipantsPanel`, `GroupsPanel`, `RolesPanel`, `BindingsPanel`, `access/use-access-cursor-list.ts`, `access/store.ts` | Проверить четыре независимых курсора и фильтр отозванных назначений |
| Окружения и их версии | `RuntimeEnvironmentsPage.load`, `RuntimeEnvironmentEditorPage`, `runtime/store.ts` с `loadEnvironmentAgents` и `loadEnvironmentVersions` | Курсор таблицы окружений не управляет списком связанных сотрудников. После смены окружения сбросить историю |
| Образы и уязвимости | `RoleImageCatalog`, `RoleImageEditor`, `RoleImageVulnerabilityReport`, `role-images/store.ts`, `vulnerability-report-store.ts` | Каталог, редакции и область находок догружаются независимо. Проверить смену отчёта, уровня риска и границы проекта |
| Секреты и последствия публикации | `RuntimeSecretsWorkspace`, `RuntimeSecretDraftImpact`, `PublicationImpactSelection`, `SecretImpactDialog`, `EnvironmentImpactDialog`, `RoleImageImpactSelection` | Не применять страницу другой версии. Не терять сделанный выбор при загрузке новой страницы |
| Контекст, конфигурации, публикация в Git | `ContextCatalog.load`, `ContextEditor.loadHistory`, `ConfigurationCatalog.load`, `ConfigurationEditor.load` и `showImpact`, `GitWriteBackPanel` и `writeback/controller.ts` | Проверить списки, историю, сравнение редакций и последствия публикации по отдельности. Открывать запрос только для видимой панели |
| Файлы | `FilesWorkspace`, `VfsBrowser.load`, `ArtifactBindingTargets.load`, `ArtifactRevisionHistory`, `files/revision-history.ts` | Отдельная область для каждой истории, папки, корзины, поиска и списка привязок |
| Kubernetes | `KubernetesToolPanel`, `KubernetesCaptureHistoryPanel`, `KubernetesStreamInputPanel`, `KubernetesPortForwardPanel`, `runs/kubernetes-list.ts` | Добавлять при прокрутке. При фоновой сверке заново прочитать просмотренное окно, удалить исчезнувшие записи, при отказе в доступе убрать данные. Смена узла отменяет предыдущие чтения |
| Провайдеры, аккаунты, модели | `ProviderAccountsWorkspace` и `providers/store.ts` с `loadMoreDefinitions` и `loadMore`, `ProviderAccountLifecyclePanel.load`, `ModelDiscoveryCatalog.search`, `ProviderModelOffersPanel.observe` и `findImportedOffers` | Проверить раздельные потоки определений, аккаунтов, истории, поиска и предложений |
| Интеграции и разрешения | `IntegrationsPage.loadDirectoryPage`, `loadCatalogPage`, `loadConnections`, `IntegrationCatalogPanel`, `IntegrationConnectionsPanel`, `IntegrationGrantsPanel`, `InteractionIdentitiesPanel.load` | В каталоге соединений сверять оба источника. Проверить каталог интеграций, разрешения, личные и общие записи |
| Личные подключения, почта, согласия, репозитории | `PersonalConnectionsPanel.loadAll`, `PersonalApprovalConsentsPanel`, `EmailMailboxConfigurationPanel` и `email-mailbox-editor.ts`, `GitHubRepositoryScopeSelector` и `github-repository-scope.ts` | Сверить составные курсоры подключения и почты, источники учётных данных и сохранение выбранных репозиториев при переходе между страницами одной учётной записи |
| Каналы и доставка уведомлений | `CommunicationChannels.refresh`, `MattermostNotifications.refresh`, `TelegramNotifications.more`, `telegram-notifications/state.ts` | История доставок принадлежит выбранному каналу и текущему владельцу |

## Выбор из каталога

Общий компонент `shared/ui/AsyncEntityPicker.vue` использует `useAsyncEntityCollection`, `loadItems` либо `loadPage`. Для каждого вызывающего компонента проверить поиск, выбор, сброс фильтра, повторное открытие и уход со страницы во время запроса. В списке с несколькими выбранными элементами сохраняется выбор за пределами видимой части. Закрытие выпадающего списка останавливает запрос. После нажатия Enter проверить применённое значение и фокус.

| Область | Компоненты, использующие общий селектор |
|---|---|
| Навигация и запуск | `ProjectPicker`, `HomePage`, `AuditPage`, `GateProjectFilter`, `NewRunPage`, `NewRunSessionPicker`, `NewRunFilePicker`, `AttachmentComposer` |
| Доступ | `AccessScopeEditor`, `BindingEditorDialog`, `EffectiveAccessPanel`, `PlatformMembershipEditorDialog`, загрузчики `access/entity-pickers.ts` |
| Помощники | `AssistantAgentEnvironmentBindingForm`, `AssistantEnvironmentBindingDialog`, `AssistantLaunchRunForm`, `AssistantPlanEditor`, `AssistantSchedulePlanForm`, `AssistantWorkflowPlanForm`, `SystemAssistantIntegrationGrantsPanel` |
| Сотрудники и процессы | `AgentEnvironmentPanel`, `AgentRuntimePanel`, `OverlayHistoryPanel`, `AutomationEditorDialog`, `WorkflowsPage`, `WorkflowDetailPage`, `WorkflowOverviewFields` |
| Окружения | `RuntimeEnvironmentEditorPage`, `RuntimeEnvironmentFieldListsEditor`, `RuntimeEnvironmentImageToolsSelector`, `RuntimeTimeoutDialog` |
| Конфигурации и контекст | `ConfigurationEditor`, `ConfigurationFields`, `GitSourcePanel`, `PromptScopeFields`, `ContextBindingPanel`, `ContextEditor`, загрузчики `context-resources/selectors.ts` |
| Интеграции и провайдеры | `IntegrationsPage`, `IntegrationGrantsPanel`, `InteractionIdentitiesPanel`, `MattermostNotifications`, `TelegramNotifications`, `ProviderAccountSelector`, `ProviderAccountsWorkspace`, `ProviderModelSelector` |

## Папки и служебные файлы в длинной переписке

При загрузке 18 запусков с двумя файлами отчётности на запуск Chrome обращался к карточке каждого файла. Повторное открытие и прокрутка приводили к 429. Запись события сама по себе не доказывает, что файл лежит в корне выдачи.

| Действие | Источник и границы | Проверка |
| --- | --- | --- |
| Участник открывает историю или дочитывает её сверху | Шлюз передаёт подтверждённого субъекта в ListRunEvents. Control Plane читает журнал и актуальную проекцию прав в одном снимке PostgreSQL. В пути папки учитываются точные организация, проект, запуск, файл, версия и права run.view и artifact.view. Чтение не создаёт событий и не меняет позицию серверного журнала. | Вложенный файл с зарезервированным именем остаётся обычным результатом. Право только на файл не раскрывает путь запуска. После отзыва обновление скрывает недоступные сведения. |
| Лента решает, нужно ли запрашивать карточку | Для завершённого исполнения в обычном режиме можно пропустить дополнительный запрос за служебным файлом, когда запись журнала уже подтверждает его назначение, привязку и текущий допуск. Неопределённость, новая версия или ошибка требуют обычного чтения. | Проверить число запросов после возврата в длинный чат, режим отладки, повторное подключение и сохранение позиции чтения. Скачивание и предпросмотр всегда проходят самостоятельную проверку прав. |

## Границы и воспроизведение

- Вкладки, шаги настройки, переключение листов и документов, раскрытие текста и сведений о вызове не запрашивают следующую страницу каталога. `SkillManifestFiles` и `IntegrationPackageField` открывают форму редактирования уже полученного значения. `ProjectOverviewPage` и `ProjectResources` показывают краткие сводки со ссылками на каталоги.
- В выпадающем селекторе с более чем 50 вариантами проверять реальное число узлов `role=option`, `aria-posinset`, `aria-setsize`, `aria-activedescendant` и сохранение выбора. Для встроенной сетки файлов используется заданная высота и число столбцов.
- В списках работ, аудита, проектов, сотрудников, окружений, образов, управляемых конфигураций и в общем каталоге организации после 96 записей полные блоки по 32 строки за пределами области просмотра с запасом в восемь высот окна (от 1200 до 8192 пикселей) заменяются блоками измеренной высоты. Блоки с фокусом, выделенным текстом или открытыми сведениями остаются на месте. В таблицах проверять сквозной номер строки после повторного появления и пропуск пустого блока при измерении высоты строки. Для остальных каталогов проверять фактическое количество узлов отдельно. Адаптивный размер HTTP-страницы ограничивает запрос, сам по себе он не ограничивает число уже добавленных элементов.
- Для каждой области сопоставить все полученные идентификаторы с исходным набором до конца выдачи. Зафиксировать число запросов по каждому курсору, повторное пересечение метки, отказ второй страницы, ручное восстановление, смену контекста и опоздавший ответ. Проверить размеры 1440, 1024, 768 и 390 пикселей, Console, Network, клавиатуру и видимую область после возврата назад.
- Для повторного поиска обработчиков из `services/staff/control-center/src` использовать `rg -n 'ScrollLoader|useCursorInfiniteScroll|useAccessCursorList|<AsyncEntityPicker|new IntersectionObserver|nextPageToken|nextCursor|nextDiscoveryPage|@more=' -g '*.vue' -g '*.ts' -g '!*test*' -g '!**/generated/**'`. Отдельно проверить кнопки с `@click` и локальные фрагменты с `slice` без курсора.
