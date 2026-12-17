---
id: QA-WORKSPACE-COMMANDS-2519
title: Прямые команды рабочей области OpenCode
type: acceptance
status: approved
owner: developer
version: 1.0.0
updated: 2026-12-17
---

# Команды рабочей области

Карта раздела 3 [проверки чата](chat-workspace-2519.md), [#2519](https://github.com/codex-k8s/kodex/issues/2519).
Пути HTTP относительно `/api/v1`. Источник пользователя и организации для
всех запросов — проверенная сессия шлюза и подписанный контекст Control Plane.
Существующий владелец окружения проверяется до версии. Каждая команда записи
использует прежний ключ идемпотентности и при изменении существующего объекта
его ожидаемую версию. Ошибки прав, версии и формы прерывают изменение.

| Вызов через control-api-gateway | Владелец и переход | Событие и чтение |
| --- | --- | --- |
| POST projects/{projectRef}/runtime-environment-drafts → CreateRuntimeEnvironmentDraft, PUT runtime-environment-drafts/{draftRef} → SaveRuntimeEnvironmentDraft, POST .../validation → ValidateRuntimeEnvironmentDraft | Control Plane проверяет проект, право изменения и политику ресурсов. Черновик → проверенная версия, полномочий исполнения нет | Без события публикации. GET runtime-environment-drafts/{draftRef} → GetRuntimeEnvironmentDraft |
| POST .../{draftRef}/publication → PublishRuntimeEnvironmentDraft, POST projects/{projectRef}/runtime-environments → CreateRuntimeEnvironmentSet, POST runtime-environments/{environmentRef}/versions → PublishRuntimeEnvironmentVersion или .../rollbacks → RollbackRuntimeEnvironment | Control Plane закрепляет ресурсы, образ, список программ и режим в версии окружения. Расширенный режим доступен в проекте, системный помощник его не получает | RUNTIME_ENVIRONMENT_CHANGED в транзакции владельца. PWA повторяет GET runtime-environments/{environmentRef} → GetRuntimeEnvironmentSet |
| PUT agents/{agentRef}/runtime-environment-binding → BindAgentRuntimeEnvironment | Control Plane проверяет сотрудника, доступ к выбранной опубликованной версии и версию привязки | AGENT_RUNTIME_CHANGED. Клиент перечитывает конфигурацию сотрудника |
| ClaimExecution → runtime-controller → runner → get_workspace_policy → run_workspace_tool | Новый ход или повтор получает точные RuntimeRevision, digest, lease, fence, generation и рабочую область. Исполнитель закрепляет настройки при INITIALIZE. При RUN повторно ограничивает команду и аргументы. Подмена через вызов запрещена | Успех, код ошибки, отмена, таймаут либо неизвестный исход относятся к локальному процессу. Нового доменного события нет. Состояние исполнения хранит Control Plane |
| Завершение, отзыв, истечение аренды, отмена | Без действующего допуска новые вызовы закрыты. Остановка команды и потомков предшествует QUIESCE и сохранению. Повторный запуск с неизвестным результатом не автоматический | Прежний terminal callback по текущей попытке, при недоказанной остановке успешного подтверждения нет. Повтор использует новую попытку |

Поле `resources.workspaceCommands` внутри политики окружения не изменяет
привязки существующих исполнений. Без него разрешены только выбранные программы
образа, как и для `CORPORATE`. Режим `DENYLIST` исключает прямой запуск
указанных имён. `YOLO` разрешает установленные команды. В обоих режимах
интерпретатор может запустить другую программу. Границу доступа обеспечивают
контейнер без учётных данных, отдельный PID namespace, ограничения записи,
сетевая политика и квоты. Список имён не запрещает операции внутри скрипта.

Для ручной проверки сравнить старую и новую привязки, изменение через черновик,
отказ при попытке изменить чужое окружение, отсутствие инструмента у помощника,
прямой отказ запрещённой команды, исполнение скрипта из work и остановку
дочернего процесса по таймауту. Сверить список и режим по get_workspace_policy.

## Источники стандартной базы и этапов сборки

Требование — пункт 4 [плана приёмки](chat-workspace-2519.md). Просмотр не
изменяет рецепт, состав образа или полномочия сборки. Во всех строках таблицы
отсутствуют мутации, повторное выполнение и события. Чтение можно повторить.

| Действие | Источник и проверка | Результат |
| --- | --- | --- |
| Установка стандартной базы | Локальный установщик после проверки OCI и происхождения либо проверенная блокировка релиза. Считываем Dockerfile по точной Git-ревизии, фиксируем SHA-256 текста, цель и digest манифеста | Каталог Control Plane сверяет digest с закреплённой базой и проверяет текст. Отсутствие снимка не разрешает подмену текущим деревом |
| Пользователь открывает шаблон, редактор или предпросмотр | GET /api/v1/role-environments → control-api-gateway → RoleImageService.ListRoleEnvironments. Подтверждённая сессия и отдельный допуск каталога. Control Plane проецирует только исходник платформы | PWA сопоставляет точный FROM и digest. Защитные этапы до запуска показаны как шаблон с обозначенными местами для вычисляемых значений |
| Открытие рецепта, версии или истории | GET /api/v1/projects/{projectRef}/role-image-recipes/{recipeRef} и .../revisions → GetRoleImageRecipe и ListRoleImageRecipeRevisions. Для /api/v1/organization/role-image-recipes/{recipeRef} — GetOrganizationRoleImageRecipe и ListOrganizationRoleImageRecipeRevisions. Control Plane проверяет владельца, область и чтение исходника | Текст пользовательской стадии соответствующей версии, для сборки — только её сохранённый generatedDockerfile. Без права source исходников нет. Если точная база неизвестна, показывается отсутствие снимка |
| Отказ или смена области | Отказ доступа либо отсутствие сущности возвращается тем же клиентам. Несовпадение digest исключает показ текущей базы для прежней ревизии | Повторное чтение с проверкой прав. Сборка по-прежнему проверяет закреплённый FROM и не принимает информацию о происхождении из формы |
