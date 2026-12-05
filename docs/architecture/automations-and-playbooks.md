---
id: ARCH-MC-009
title: Workflow, делегирование и расписания
type: architecture
status: approved
owner: architect
version: 1.1.1
updated: 2026-12-05
---

# Workflow, делегирование и расписания

## Workflow version

Workflow draft проходит validation и публикуется immutable version. Specification
содержит purpose, coordinator Agent, allowlisted Agents, bounded input,
instructions, concurrency, timeout, completion criteria, Human Gates и result
schema. Manual Run pin-ит exact version и source `CONTROL_CENTER` либо
`SYSTEM_ASSISTANT`.

Workflow не кодирует Mattermost room, Git repository, Kubernetes workload или
другую external entity. Такие references поступают только через typed
IntegrationGrant и bounded launch input.

## Делегирование

Coordinator runtime получает platform MCP server с typed tool
`delegate_agent`. При наличии выданных integration grants тот же server
добавляет `invoke_integration`; системному помощнику вместо них доступен
`propose_configuration_plan`. Completion, callback и публикация bounded
artifacts выполняются через защищённый runner callback contract, а Human Gate
открывается owner-транзакцией по опубликованной WorkflowVersion. Они не
маскируются несуществующими MCP tools.

MCP — протокол runtime-вызова. Каждый tool maps в специализированную
control-plane command и имеет закрытую input/output schema. Generic CRUD или
universal command proxy не используется.

`delegate_agent` принимает target ref из server catalog и bounded work input.
Control-plane повторно проверяет parent active attempt, Workflow policy,
capability, target eligibility и limits и одной транзакцией создаёт child Run,
Agent node, `DELEGATED_TO` edge, RuntimeRevision, task, audit и outbox events.
Root actor/policy/lineage назначаются сервером.

Child completion создаёт один callback receipt и отдельный FIFO Turn parent
Session. Explicit `return_to_coordinator` и terminal fallback расходуют одну
receipt; duplicate delivery не создаёт второй continuation.

## Human Gate

Agent либо Workflow открывает Gate через typed MCP tool. Owner transaction
фиксирует root/run/node/turn/attempt, recipient policy, safe context digest,
version, expiry и `WAITING_HUMAN` graph state. Runtime Pod не удерживается ради
многодневного решения.

Web resolution является основной. Optional Mattermost capability может подать
то же решение, но первая valid version — единственный winner. Continuation
создаёт свежую RuntimeRevision и attempt ровно один раз.

## Schedule

Schedule хранит target kind/ref, version policy, timezone, preset/cron, bounded
input, session policy, concurrency/misfire, retry и notification policy.
Mattermost destination не обязателен.

Owner API принимает закрытые presets `HOURLY`, `DAILY`, `WEEKDAYS`, `WEEKLY`,
локальное время, день недели для weekly и IANA timezone. Control-plane
валидирует timezone и сам материализует внутреннее cron-представление; frontend
не вычисляет следующий запуск. При несуществующем локальном времени во время
DST-перехода occurrence переносится на первую существующую минуту после
разрыва. Для пропущенного времени создаётся не более одного bounded occurrence,
после чего `next_run_at` сразу переводится в будущее.

Automation-scheduler не вычисляет cron lifecycle и не создаёт Run локально. Он:

1. claim-ит due occurrences специализированным RPC;
2. получает exact occurrence/version/attempt/fence/input digest;
3. просит control-plane materialize-ить Run source `SCHEDULE`;
4. фиксирует typed result либо отдаёт lease на bounded retry.

Несколько replicas безопасны за счёт owner-side lock/claim. Отключение или
архивирование target атомарно приостанавливает связанные Schedule и закрывает
ещё не материализованные claims. Обратное включение target не запускает
Schedule скрыто: владелец включает каждое расписание явно. Уже
материализованный Run продолжает работать по immutable snapshot, а его cancel
и terminal occurrence закрывают leases/grants одной owner-транзакцией.
Claim атомарно сохраняет immutable snapshot имени, target, schedule version и
bounded input вместе с digest и заранее двигает `next_run_at`. Materialization
использует только этот snapshot, поэтому параллельное изменение Schedule не
меняет уже принятую occurrence. Пока occurrence `CLAIMED` или `MATERIALIZED`,
тот же Schedule повторно не claim-ится. Истёкший `CLAIMED` occurrence не
теряется: control-plane выдаёт для той же immutable occurrence новый lease и
монотонное поколение, после чего прежние lease/fence закрыто отклоняются.

При материализации и завершении связанного запуска control-plane сохраняет
одно `SCHEDULE_CHANGED` на изменённое срабатывание в той же транзакции.
Повтор команды возвращает сохранённый результат. Прежняя причина ошибки
материализации остаётся в истории попыток. После успешного создания запуска
она очищается в текущем срабатывании. Версия настроек расписания сохраняется.
Шлюз получает актуальную проекцию через авторизованный `ListSchedules`.
Порядок доставки определяется последовательностью событий платформы.

### Архивация Schedule

`Schedule` является защищённым исполняемым видом. Внешний actor определяется
OIDC session и server-owned authority proof; `scheduleRef` остаётся только
locator. Рабочая карта архивации:

```text
POST /api/v1/schedules/{scheduleRef}/commands action=ARCHIVE
-> control-api-gateway
-> PlatformCommandService.ArchiveSchedule
-> MANAGE_SCHEDULES по сохранённому Project владельца Schedule
-> idempotency receipt + SELECT FOR UPDATE + expected version
-> Schedule=ARCHIVED, enabled=false, next_run_at=NULL
-> DUE|CLAIMED occurrence=CANCELLED и lease/fence очищены
-> audit + SCHEDULE_CHANGED + command receipt
-> один PostgreSQL commit
-> GetSchedule возвращает read-only исторический snapshot
```

`GetSchedule` и `ListSchedules` используют один eligibility rule: Owner и
Administrator видят ресурс в своей Organization, Project member требует
`VIEW`, а `nextActions` добавляет изменения только при `MANAGE_SCHEDULES`.
Архивированный Schedule всегда имеет только `OPEN`.

| Переход | Блокировка и authority | Атомарный результат |
| --- | --- | --- |
| get archived | organization + Project eligibility по сохранённому owner | безопасный snapshot и ETag, без mutation actions |
| archive active/paused | Schedule `FOR UPDATE`, `MANAGE_SCHEDULES`, OCC, idempotency | terminal state, cleared next run, cancelled future occurrences/leases, audit/event/receipt |
| archive replay | тот же actor/operation/key и тот же intent digest | сохранённый результат без второго события или audit |
| archive stale version | owner resolution выполняется до OCC | `VERSION_MISMATCH`, изменений нет |
| update/enable archived | terminal state под блокировкой | закрытый conflict, изменений нет |
| claim after archive | owner-side worker query требует `ACTIVE` и `enabled` | claim отсутствует |
| materialize against cancelled lease | exact occurrence/lease/fence больше не существует | скрытый `NOT_FOUND`, Run не создаётся |
| already materialized Run | immutable occurrence уже связан с Run | Schedule архивируется, Run продолжает обычный lifecycle |

## Результат и уведомления

Terminal Run сохраняет structured result и Artifact bindings. Notification
policy создаёт отдельные delivery attempts. Optional adapter failure остаётся
retryable incident и не меняет успешный Run outcome.

## Проверяемый lifecycle

| Путь | Обязательный атомарный эффект |
| --- | --- |
| workflow launch | Session/Turn/root Run/node/revision/task/audit/outbox |
| delegate | child Run/node/edge/revision/task/audit/outbox |
| callback | receipt + parent FIFO Turn + edge/event exactly once |
| gate open | Gate + graph waiting + event |
| gate resolve | winner receipt + Gate terminal + one continuation |
| schedule due | occurrence claim exact attempt/fence/input |
| schedule materialize | occurrence linked to one Run + event |
| schedule archive | Schedule terminal + future occurrences/leases cancelled + audit/platform event; materialized Run unchanged |
| cancel | full graph/claims/leases/grants/gates terminal |
| retry | new attempt/revision/lease + immutable predecessor lineage |
