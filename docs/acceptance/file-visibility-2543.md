---
id: QA-FILE-VISIBILITY-2543
title: Видимость личных файлов и отзыв доступа по задаче 2543
type: acceptance
status: approved
owner: developer
version: 1.0.0
updated: 2026-12-29
---

# Где видны личные файлы

Статическая сверка [#2543](https://github.com/codex-k8s/kodex/issues/2543)
с [правилами доступа](../domains/artifacts-knowledge.md) на
`df351c99bfe8fb6348971f4b94113ea8d8be2aae`. Номера строк относятся к этой
ревизии. Для неё повторный запуск тестов и проверка на стенде **NOT RUN**.
Ниже указаны фактически найденные проверки и границы каждой из них.

Пути сервера даны от [репозитория PostgreSQL](../../services/internal/control-plane/internal/repository/postgres/platform/),
пути PWA от [src](../../services/staff/control-center/src/). В столбце проверок
**Л** обозначает строки `private_files_component_test.go` (`TestPrivateFilesComponent`),
**П** — `support_view_component_test.go` (`TestSupportViewsComponent`).
В первом наборе действуют два участника, администратор и владелец. Во втором
проверяется видимость от имени участника без сложения его прав с правами оператора.

| Место выдачи | Где проверять доступ | Что покрыто и что осталось |
| --- | --- | --- |
| «Файлы и знания», «Все файлы», подбор вложения | `queries.go` (`ListArtifacts`), в `sql/` запросы `queries_listartifacts_*` и `catalog_artifacts_count.sql` | Л 51–104, П 39–153. Одноимённые личные файлы, общий материал, две страницы, число строк, цели привязки. Равенство интерфейса и API для четырёх независимых входов не проверено |
| Главная, «Недавние результаты», обзор проекта | `queries.go` (`GetOverview`), `HomeResultCatalog.vue` 49–66, `ProjectOverviewPage.vue` 168, 300–313 | П 39–153 проверяет ответ с проектом и без проекта. После отзыва отдельного файла возможен старый список и счётчик, см. ниже |
| Структура, VFS, папки знаний и рабочие каталоги | `sql/vfs_list_nodes.sql` 327–363, `FilesWorkspace.vue`, `VfsBrowser.vue` | Л 185–264, 440–488, `TestVFSFolderKnowledgeComponent`. Проверки запуска, папки, файла, поиска и числа узлов. В PWA есть `FilesWorkspace.loading.test.ts` и `VfsBrowser.realtime.test.ts` |
| Корзина, известный идентификатор, изменение привязки, удаление, восстановление, очистка | `sql/artifact_effective_actions.sql`, `permissions.go`, `artifacts.go` | Л 51–104, 133–205. Проверяются чужая карточка и отдельные команды. Полного произведения ролей и команд в этих тестах нет |
| Черновик, неотправленный набор, повтор команды | `attachment_sets.go` 520–560, `commands.go` 134, 182, `permissions.go` 654 | Л 103–133, 304–345. Смешанный набор и исчезновение последней общей привязки. Старая квитанция и изменение набора больше не возвращают скрытый файл |
| Первое и следующее сообщения, личный чат, его обзор, разрешённая публикация | `sql/private_chat_allowed.sql`, `artifact_eligibility.go`, `chat_rooms.go` 256 | `private_chat_component_test.go` 49–119, 192–210, `chat_rooms_component_test.go` 80–101, 210–224, 313–316. Публикация беседы сама по себе не даёт файл. Отдельно проверена потеря членства в комнате |
| Карточка запуска, история, граф и события, общий процесс | `artifact_eligibility.go` (`projectArtifactResults`, `filterArtifactReferences`), `sql/artifact_effective_references.sql` | Л 207–303, `TestPrivateAgentChatComponent`, `TestChatRoomFileEventsComponent`. Ошибка, отмена и архив воспроизведены синтетически. Проверены доступ к общему результату и смена курсора без раскрытия закрытой ссылки |
| История версий, миниатюра, предпросмотр, оригинал, старая ссылка | `artifacts.go` 983–1157, `sql/artifacts_downloadartifact_*`, шлюз `command_endpoints.go` 966–1027 | Л 51–104, 346–410, П 132–149, `TestImmutableArtifactRevisionComponent`. Отзыв скачивания при сохранённой карточке, разовый допуск к точной версии и субъекту. Для идущей передачи есть ограничение ниже |
| Карточка сотрудника, аватар, знания, подсказки, глобальный поиск | `sql/queries_search_select_eligible_resources.sql`, `sql/prompt_preview_knowledge.sql`, `sql/prompt_claim_files_optin.sql` | Л 51–104, П 39–153 и `TestVFSFolderKnowledgeComponent` покрывают поиск и привязки. Отдельная проверка отзыва каждой миниатюры, аватара и подсказки во всех ролях не найдена |
| Инструменты сотрудника, поиск и чтение файла в ходе работы | `sql/runtime_claimexecution_select_claimable_agent_executions.sql`, `artifacts.go` | Л 493–519. При действующем назначении проверяются свой и чужой файл. Отзыв посреди работы реальной модели не проверен |
| Аудит | `sql/queries_listauditevents_select_audit_events_organization_id_ref_action.sql` 42–59 | Л 103–133. Файл, чужой черновик, смешанный набор, автор и число записей. Доступ к журналу не открывает эти строки |
| Уведомления и отправка результата | `sql/mattermost_notification_source.sql`, `sql/telegram_source_candidate.sql`, `sql/interaction_terminal_create_approval.sql` 29–32 | Обычная подписка отбирает события запуска. В согласованном результате Mattermost шаблон `interaction.ru.yaml` 9 показывает сохранённое число файлов всех шагов. Не проверено изменение доступа между подготовкой и отправкой |
| Экспорт | `features/files/result-archive.ts` 76–128, `result-archive.test.ts` | Обход VFS и отдельное скачивание каждой версии. Нет подтверждения отзыва во время сборки ZIP в браузере с независимыми входами |
| Сеанс просмотра, кэш, вкладки, возврат назад | `App.vue` 27, `features/platform/store.ts` 627–632, `features/files/artifact-catalog-revision.ts` 42, сервер `authorization/support.go` 203–212 | П 132–149, 286–308, 484 и далее, `TestSupportDownloadChecksEveryChunk`. При завершении режима повторная выдача закрывается. Успешная проверка самого режима ещё не подтверждает право на отдельный файл |

## Границы отзыва на проверенной ревизии

1. При работе без WebSocket оставить режим просмотра активным и убрать
   последнюю общую привязку файла. В `app/AppShell.vue` 945–954 обзор
   обновляется при запуске и смене проекта. Сигнал `supportVerification`
   доходит до папок, но главная использует прежнюю карту файлов, а обзор
   хранит прежние `recentArtifacts`. Даже повторное чтение с `upsert`
   в `features/platform/store.ts` 568 оставляет пропавшие элементы в карте.
2. У созданного помощником файла проекта отозвать доступ и нажать «Обновить».
   В `AssistantCreatedProjectFileCard.vue` 23–55, 69–99 при отказе сохраняются
   прежняя карточка, имя и ссылка. Это косвенный путь для проектного файла.
3. При скачивании большой версии отдельно отозвать режим просмотра и отдельно
   только право на файл. В `internal/transport/grpc/commands_assets_integrations.go`
   471–515 проверка файла предшествует циклу передачи. Между частями
   `CheckSupportResponse` в `support_access.go` 45–56 проверяет состояние
   просмотра. Повторная проверка самого файла между частями не найдена.
   Уже сохранённые пользователем байты нельзя отозвать.

## Как повторить

В [журнале итерации](iteration-2543.md) приведены отдельные прогоны PostgreSQL
на `b3ee316d2`, `f023b353e`, `8491532c8`, клиентских тестов на `26938c575`,
браузерной оснастки на `be2db623b` и выдачи файла участнику комнаты на
`f2143832a`. Самостоятельный вход администратора на стенде отмечен **FAIL**,
полная матрица четырёх независимых входов — **NOT RUN**.

Для синтетических данных запустить из корня в изолированной PostgreSQL

```sh
scripts/tests/control-plane-postgres-test.sh '^(TestPrivateFilesComponent|TestSupportViewsComponent|TestPrivateAgentChatComponent|TestChatRoomsComponent|TestChatRoomFileEventsComponent|TestVFSFolderKnowledgeComponent|TestImmutableArtifactRevisionComponent)$'
```

В четырёх независимых профилях создать различимые личные файлы, общий файл
и общий результат процесса. Сопоставить строки, счётчики, имена, ссылки и
действия каждой поверхности с ответом API от того же лица. Повторить при
просмотре от имени каждого участника, затем при отзыве отдельного права,
выходе, смене пользователя и истечении срока. Оставить открытыми соседние
вкладки и предпросмотр, задержать предыдущий ответ и проверить возврат назад,
перезагрузку и старую ссылку. Личные файлы другого участника должны исчезать
вместе с метаданными, а разрешённый общий результат оставаться доступным.
