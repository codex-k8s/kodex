---
id: CONTRACT-DOC-003
title: AsyncAPI, доменные события и NATS
type: contract-guide
status: approved
owner: architect
version: 1.2.2
updated: 2026-12-30
---

# AsyncAPI, доменные события и NATS

Исходные контракты располагаются по пути:

```text
contracts/asyncapi/<owner>/v<major>/asyncapi.yaml
```

Используется AsyncAPI 3.0. Contract описывает бизнесовый факт и consumer
semantics, а не только JSON schema.

## Channel и NATS subject

`channel.address` совпадает с каноническим `eventName`:

```yaml
channels:
  recordCreated:
    address: example.record_created
```

Имя имеет форму `<bounded-context>.<fact>` либо
`<bounded-context>.<aggregate>.<fact>`. Tenant, environment, aggregate ID,
actor и PII в subject не включаются.

Одно `eventName` навсегда связано с точными `eventVersion` и `schemaVersion`.
Несовместимое событие получает новое имя или новый major package по
утвержденному migration plan.

## Canonical envelope

Каждое state-changing event содержит:

```text
eventId
eventName
eventVersion
schemaVersion
occurredAt
aggregateType
aggregateId
aggregateVersion
eventSequence
correlationId
causationId?
organizationId?
traceContext?
data
```

- `eventId` глобально уникален и используется как broker dedup ID.
- `occurredAt` задается владельцем факта в UTC.
- `aggregateVersion` относится к состоянию aggregate.
- `eventSequence` монотонна в точном ordering key.
- `data` является immutable безопасным snapshot либо явно описанной delta.
- Payload не содержит secrets и несанкционированные PII.

`maxLength` текстового поля ограничивает число Unicode code points, а не
байтов UTF-8. Producer ограничивает snapshot до сохранения immutable outbox;
consumer проверяет тот же предел отдельно от byte budget всего envelope.
В browser platform wake невалидный UTF-8 отклоняется до JSON decode:
замена повреждённых символов декодером не считается допустимым
восстановлением. Общий transport budget не расширяет более узкий лимит
конкретного события.

Optional metadata разрешено только утвержденными extensions. Произвольные
additional properties запрещены.

## Operation semantics

Каждая publish operation фиксирует:

```yaml
x-publisher: example-service
x-consumers:
  - service: example-projection
    purpose: REPLACE_RECORD_PROJECTION
x-delivery:
  mode: AT_LEAST_ONCE
  deduplicationKey: eventId
  orderingKey: eventName+aggregateType+aggregateId
  sequenceField: eventSequence
```

Для каждого consumer дополнительно указываются:

- exact effect;
- authoritative ownership;
- eligibility/lifecycle policy;
- merge/replace/delete behavior;
- duplicate, stale и gap behavior;
- transaction, в которой фиксируются effect, inbox и cursor;
- внешний read path, если payload недостаточен.

Список consumers является частью контракта. «Любой сервис может подписаться»
не считается утвержденным ownership.

## Ordering и проекции

Базовый ordering key:

```text
[eventName, aggregateType, aggregateId]
```

При утвержденной организационной изоляции:

```text
[organizationId, eventName, aggregateType, aggregateId]
```

Разные keys обрабатываются параллельно и могут переставляться. Если несколько
event streams обновляют одну projection, контракт выбирает одну merge model:

1. полный snapshot и атомарная замена по aggregate version;
2. field-level versions и явный merge.

Частичный update с продвижением общей версии запрещен.

## Producer

Producer:

1. строит и валидирует canonical envelope до append;
2. атомарно сохраняет aggregate, audit/receipt и outbox row;
3. после commit передает доставку общему relay;
4. не импортирует NATS SDK в domain service.

NATS publisher передает `eventId` как `Nats-Msg-Id`, публикует исходный payload
в subject `eventName` и ждет acknowledgement ожидаемого stream.

## Consumer

Consumer:

1. проверяет channel, event/schema version и envelope;
2. вычисляет тот же ordering key;
3. вызывает durable inbox processor;
4. фиксирует local effect, inbox row и cursor одной PostgreSQL transaction;
5. подтверждает JetStream message только после commit.

Duplicate/stale не повторяют effect. Sequence gap и conflicting payload
закрываются ошибкой и не подтверждаются как успех.

## Запрещено

- event без publisher или consumers;
- command/request под видом события;
- dynamic subject из payload;
- direct NATS publish из handler;
- ack до durable effect;
- broker offset вместо inbox;
- aggregate ID или event name как Prometheus label;
- изменение payload в relay;
- использование aggregate version как sequence другого ordering key.

Подробные runtime-инварианты задают `GO-DOC-004` и `GO-DOC-005`.

## Карта browser realtime-сценария

Инициатором является аутентифицированная browser session владельца или
участника. `control-api-gateway` получает actor и organization только из
проверенного session context; переданный браузером `projectRef` является лишь
селектором проекции и не является источником полномочий. Gateway повторно
передаёт его в специализированный control-plane RPC, где владелец данных
проверяет eligibility.

При открытии приложения browser передаёт последний применённый platform cursor
и выбранный project scope. Gateway подписывается на organization-scoped NATS
wake-сигналы, повторно читает cursor и отдаёт ограниченные снимки доступных
каталогов. Каждый снимок получен через типизированный RPC и преобразован тем же
публичным projection mapper, что и HTTP. Browser атомарно заменяет только
указанный `kind` и scope, затем принимает `PLATFORM_READY` на том же cursor.

Обычная mutation атомарно фиксирует состояние, audit и outbox event в
control-plane. NATS payload не становится browser authority: gateway проверяет
organization, строгую последовательность, event/kind registry и после wake
повторно читает авторитетную проекцию. Browser применяет `DELTA` snapshot только
при следующем cursor. Duplicate игнорируется; gap, неизвестный kind, ошибка
проекции или смена scope закрываются `PLATFORM_RESYNC_REQUIRED` либо ошибкой
stream. Авторитетный HTTP resync разрешён только для этого recovery path.

Изменение названия, назначения или рабочего языка активного проекта через
`UpdateProject` добавляет одну запись `PROJECT_METADATA_CHANGED` в той же
транзакции. Поля проекта в сигнал не входят. `projectRef` совпадает с
`aggregateRef`, а `aggregateVersion` указывает новую версию. Повтор
той же команды возвращает существующую квитанцию. Отклонённая команда
записи не создаёт. Сигнал в том же организационном потоке инициирует
авторитетное чтение каталога `PROJECT` и снимок `DELTA` в текущей
WebSocket-сессии. Отказ чтения вызывает полную синхронизацию с проверкой
области. Создание, корзина, восстановление и удаление
проекта используют `PROJECT_CHANGED` с полной синхронизацией зависимых
каталогов. При доставке новой версии сначала обновляется потребитель
gateway, затем control-plane начинает выпускать новый вид события.

Черновик инструкций сотрудника ([#1855](https://github.com/codex-k8s/kodex/issues/1855))
обновляет каталог `AGENT`. Текст черновика в сигнал не входит.

| Переход | Права, результат и доставка |
| --- | --- |
| Создание и сохранение | `POST /api/v1/agents/{agentRef}/instruction-drafts` → `CreateInstructionDraft`. Шлюз проверяет сессию и CSRF. Control-plane разрешает сотрудника в организации и проекте и проверяет `agent.manage`, `If-Match` и ключ идемпотентности. Подтверждённая операция плана помощника использует ту же команду с повторной проверкой автора. |
| Проверка | `POST /api/v1/agents/{agentRef}/instruction-commands` с `VALIDATE` → `ValidateInstructionDraft` с теми же проверками. Состояние `VALID` или `INVALID` сохраняется без смены действующей привязки. |
| Фиксация | Для каждого успешного изменения control-plane сохраняет версию сотрудника, аудит, квитанцию и одно `AGENT_INSTRUCTIONS_DRAFT_CHANGED` в той же транзакции. Повтор и отказ не выпускают сигнал. Публикация и откат сохраняют `INSTRUCTIONS_PUBLISHED`. |
| Получение | Шлюз сверяет организацию, проект, вид и курсор. В выбранной области он повторно читает `ListAgents` и `GetOverview` с текущими правами сессии, выдаёт `PLATFORM_SNAPSHOT` в режиме `DELTA`. Для чужого проекта передаётся только курсор. Дубликат игнорируется. Разрыв, отказ доступа при чтении, смена членства или `AGENT_CHANGED` требуют полной синхронизации. |
| Обновление версий | Сначала обновляется шлюз, затем control-plane. Прежняя PWA принимает снимок известного вида `AGENT` и обновляет каталог. Новая дополнительно перечитывает карточку помощника при необходимости. При откате сначала возвращают прежнего производителя. |

Подтверждённое изменение версии режима обслуживания сохраняет
`INSTALLATION_MAINTENANCE_CHANGED` в той же транзакции. Организацию и ссылку
сигнала определяет запись установки. Повтор команды, прежнее значение режима
и отказ записи не выпускают сигнал. Gateway передаёт `PLATFORM_CURSOR`
вида `RUN` с именем этого события. Кадр содержит только сигнал изменения
допуска, без режима, счётчиков и ссылки на проект.

Открытая карточка обслуживания обновляет собственное административное
представление через `GetAdministration`. Владелец данных повторно проверяет
полномочие. При повторном присоединении к потоку карточка перечитывает
действующее состояние, включая случай пропущенного сигнала. Обычная смена
режима использует то же соединение. Сначала развёртывается gateway с
распознаванием нового сигнала, затем его producer в control-plane. Браузер
предыдущей версии принимает курсор известного вида `RUN` как обычное
продвижение последовательности.

Открытая карточка обновлений регистрирует наблюдение после negotiated
`SESSION_READY.releaseUpdateWatch`. `WATCH_RELEASE_UPDATE` и
`UNWATCH_RELEASE_UPDATE` несут только точную ссылку запроса текущего сокета.
При открытии и на обычном heartbeat gateway читает узкую проекцию через
`PlatformQueryService.GetAdministration`. Полномочие `organization.manage`
сверяет Control Plane. `RELEASE_UPDATE_WATCH_STATUS` несёт изменившийся
защищённый отчёт либо безопасный результат отказа или недоступности.
Отчёт повторяет поля `ReleaseUpdateStatus` из HTTP и срок текущего допуска,
если он ограничен. Истёкший срок закрывает запись отчёта в сокет и показ
в браузере. Переподключение открывает новое адресное наблюдение. Закрытие
страницы отменяет только его, а прежние версии используют исходное чтение.
Сценарий чтения не меняет курсор платформы и не создаёт запись в outbox.

При смене проекта прежняя WebSocket session закрывается, её незавершённые
снимки больше не применяются, и новая session начинает bootstrap в новом
server-checked scope. Серверный поиск, cursor-догрузка, тяжёлые detail views и
mutation остаются HTTP-операциями; обычное обновление уже загруженного каталога
не создаёт повторный HTTP readback.

WebSocket snapshot contract `control-api-gateway` находится в
[`control-api-gateway/v1/asyncapi.yaml`](control-api-gateway/v1/asyncapi.yaml).
Он использует `wss`, а не broker: consumer заменяет channel snapshot, а
gateway каждый раз читает авторитетное состояние через защищённый
`control-plane` RPC. Модели генерируются командой
`make gen-control-api-gateway-asyncapi`.

Для этого contract каждый используемый envelope, payload и closed enum обязан
быть named component. Имена generated Go/TypeScript models выводятся только из
source component, а не из порядка обхода schema. Актуальный
`@asyncapi/parser` сначала валидирует весь документ, затем небольшой
repository-owned generator закрыто принимает только local refs, string enums,
closed object schemas, bounded arrays и простые scalar fields. Неизвестная
schema shape завершает generation ошибкой до изменения output. Generator
воспроизводимо пересоздаёт только принадлежащие ему generated directories;
fail-only check запрещает anonymous symbols, потерю wire-name `type` и
generated JSON codecs. Ручные правки generated files запрещены.

Generated models служат воспроизводимым structural contract. Строгая JSON
граница расположена вне generated directory: входные closed enums и все
external projection enums проверяются до использования или отправки;
unknown/empty/null и out-of-range значения закрыто отклоняются. Канонический
тип projection задаёт OpenAPI, поэтому WebSocket не копирует доменную модель и
не сериализует внутренние Proto oneof/enum names.

Общая публичная модель сохраняет одинаковый набор полей в HTTP и WebSocket.
Регрессионная проверка включает все применимые варианты состояния, в том числе
immutable workflow-узлы с `planned=true`, а не только уже материализованные
executions. Один named `RunNode` проверяется и внутри снимка графа, и внутри
события; исправление рассинхронизации в source schema не разрешает удалять
публичное поле в mapper либо принимать неизвестные поля permissive decoder.
