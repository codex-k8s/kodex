---
id: OPS-DOC-2060
title: Повтор owner-команд рецепта и записи допуска образа
type: runbook
status: approved
owner: sre
version: 1.1.0
updated: 2026-12-17
---

# Owner-транзакции RoleImage

Источник: [#2060](https://github.com/codex-k8s/kodex/issues/2060), продолжение
[#1977](https://github.com/codex-k8s/kodex/issues/1977). Один deployable unit:
`control-plane`. Worker build lifecycle уже покрыт
[#2050](role-image-worker-transactions-2050.md); диагностика admission Job относится
к отдельной #2042. Изменение не требует миграций, новых deployment flags,
пересборки внешнего scanner либо изменения policy.

## Подготовка пользовательского образа при запуске (#2519)

| Переход | Исполнение и наблюдение |
| --- | --- |
| Запрос | SSO пользователя → Gateway → команды Control Plane `LaunchRun`, `AddSessionTurn`, `RetryRun`. Обычный допуск готового образа не требует права на сборку. |
| Старая версия контракта | При недопустимости закреплённого образа владелец откатывает изменения запуска до точки сохранения. Новая сессия, попытка, события запуска и квитанция принятия запуска не создаются. |
| Выбор рецепта | Только для проверенного инициатора с `image.build` на точный ресурс. Агент берётся из разрешённой цели в проекте. Сверяются опубликованный исходник, поколение, прежний допущенный образ и доверенная база. Изменённый исходник, штатный рецепт, старую базу и отсутствие полномочий этот путь не исправляет. |
| Постановка | Блокировка рецепта и проверка неизменяемого входа исключают второй запрос. При смене политики выпускается штатное обновление политики рецепта. Запись сборки, ссылка на ревизию, аудит и событие `ROLE_IMAGE_RECIPE_CHANGED` фиксируются одной транзакцией. Повторный запрос читает существующий результат. |
| Исполнение | Действующий builder получает работу через `ClaimBuild`. Аренда, продление, завершение, ограниченные попытки после истечения и отказ с исчерпанием попыток остаются в штатном процессе сборки. Открытая работа не отменяется. Прерванную, отклонённую или исчерпавшую попытки сборку автоматически не перезапускать. |
| Проверка и публикация | Проверка SBOM, уязвимостей, подписи и происхождения остаётся обязательной. Продвижение образа требует `image.promote`, применение к окружению и выбранным сотрудникам проходит через обычную проверку влияния. Никаких прав на публикацию запуск не выдаёт. |
| Ответ и повтор | HTTP 409 сообщает о подготовке (`ROLE_IMAGE_BUILD_PENDING`) или необходимости проверить образ (`ROLE_IMAGE_REVIEW_REQUIRED`). Повтор запуска после публикации и применения снова проверяет текущие права и фактическую готовность цели. Историю и очередь прежних запусков не меняет. |

Для процесса из нескольких сотрудников сборки ставятся одной транзакцией,
если остальные участники уже готовы. Проверка при чтении не создаёт задач.
Если продолжение или запуск процесса уже скрыты из-за несовместимого
контракта, подготовку можно запросить прямым запуском сотрудника или
на странице его образа. Делегирование, расписания и служебные запуски
не получают полномочий пользователя на сборку.

Локальная проверка `make test-runtime-image-update-postgres` использует
одноразовую базу, синтетические подтверждения публикации и штатную аренду
сборщика. Внешняя сборка, сканирование и публикация в реестре в эту проверку
не входят.

## Граница и жизненный цикл

| Сценарий | Инициатор и вход | Owner-проверки каждой попытки | Эффект и потребитель |
| --- | --- | --- | --- |
| Команда recipe PROJECT | Проверенный gateway principal, специализированный manage RPC, server-selected scope | Actor/tenant, project/role access, managed lineage, exact mutation intent/key, recipe OCC | Атомарные recipe/build, audit, receipt и прежнее `ROLE_IMAGE_RECIPE_CHANGED`; read projection и существующий builder |
| Команда recipe ORGANIZATION | Тот же RPC через organization endpoint, без project locators | Дополнительно прежний organization access; scope не берётся из prompt | Та же owner-транзакция и прежние consumers |
| REQUEST_BUILD | Явная команда с exact recipe version | Те же owner-проверки; eligibility/lineage не кэшируются | Одна новая owner build; BuildKit/push исполняются позже worker, вне retry callback |
| Запись ACCEPTED/REJECTED | Проверенный admission workload, exact artifact/attempt/fence/lease/policy и immutable evidence pins | Scoped receipt, artifact OCC, текущая live attempt, authority revision, token, current policy, inventory и report | Атомарные artifact/attempt closure, vulnerability report/history, receipt/audit и прежнее событие; promotion остаётся отдельным закрытым сценарием |
| Exact replay после потери ответа | Прежние actor/tenant/key/intent | Прежний receipt path; для manage авторизация предшествует replay | Сохранённый ответ, без нового build/report/event |
| Stale/cancel/revoke/expiry/foreign scope | Прежние specialized commands и current owner state | Существующие проверки выполняются заново; повтор не возрождает lease/attempt | Отказ без новых effects; terminal/expiry readers и controller recovery не меняются |
| Неизвестный COMMIT | Потерянный transport acknowledgement | Автоматический повтор запрещён | `Unavailable`; caller сверяет exact receipt/read path, не повторяет внешний effect вслепую |

Повтор охватывает всю SERIALIZABLE-транзакцию со свежим snapshot, не отдельный
SQL UPDATE. Используется существующий loop максимум на три попытки с ожиданиями
5/10ms и исходным caller context. Только типизированные PostgreSQL40001/40P01
и известный server abort разрешают повтор. Rollback завершается до следующей
попытки с отдельным ограниченным контекстом1s; его отказ снимает retry marker.
Обычный Unavailable, неизвестный COMMIT, OCC, permission/policy/token rejection
и постоянная SQL-ошибка не повторяются. Partial result не выдаётся.

Существующий формат idempotency не меняется. Для `RecordAdmission` exact replay
сохраняет весь прежний envelope, включая correlation ID; произвольный новый
correlation ID не считается тем же intent. Нельзя заявлять такой replay
проверенным или менять старые receipts ради него. `Manage` использует прежний
server-materialized mutation intent и допускает новый transport correlation.

Обновляется только control-plane. Остальные component pins, CA/mTLS/JWS,
registry, image/file admission и storage сохраняются. Rollback к старому image
не требует DDL rollback: схемы и payloads прежние, но известный дефект возвратится.
Actual deployment требует собственных immutable image pins и проверки совместимости.

## Проверки

`TestRoleImageOwnerTransactionRetryComponent` использует отдельную случайную БД,
скопированную из пустого migrated template: настоящие CREATE/REQUEST_BUILD и
claim/record с synthetic inventory/report. Нативный SQL-trigger выдаёт40001
или40P01 на installation sequence append после предыдущих owner writes.
Проверяются PROJECT/ORGANIZATION, ACCEPTED/REJECTED, две фактические SQL-попытки,
один committed build/report/receipt/event и неизменность state при exact replay.
Nontransactional sequence доказывает число попыток, а не число вызовов fake.

`TestRoleImageOwnerTransactionRetryBoundsComponent` проверяет исчерпание трёх
попыток, постоянный SQLSTATE23505, stale version, foreign tenant, cancellation
и неверные admission token/fence/attempt/policy. Snapshot owner state остаётся
прежним. Unit `TestRoleImageOwnerCommitRetryBoundary` проверяет actual commit
classifier вместе с loop/cleanup: unknown acknowledgement и cleanup failure
не повторяются, private driver text не выдаётся.

```sh
scripts/tests/control-plane-postgres-test.sh '^TestRoleImageOwner(TransactionRetry|CommitRetry)'
```

Оснастка запускает только disposable PostgreSQL с synthetic configuration,
не scanner и не внешние APIs. Проверены документы pgx v5.10.0 через Context7:
BeginTx/Commit/Rollback и безопасный Rollback уже закрытой transaction. Решение
о допустимости повтора остаётся у owner, библиотека его автоматически не принимает.

Ручная installed-проверка: закрепить новый control-plane digest в разрешённой
одноразовой установке, выполнить одну synthetic build → scan → record, прочитать
owner verdict/report и убедиться в отсутствии дублированных effects. Успешный
merge, unit/native tests или Ready Pod не доказывают installed qualification.
