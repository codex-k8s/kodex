---
id: CONTRACT-DOC-002
title: Внутренние Proto/gRPC-контракты
type: contract-guide
status: approved
owner: architect
version: 1.0.5
updated: 2026-12-28
---

# Внутренние Proto/gRPC-контракты

Исходные контракты располагаются по пути:

```text
contracts/proto/<service>/v<major>/*.proto
```

## Просмотр от имени участника (#2543)

Владелец состояния — Control Plane. В профилях `trusted-cluster` и `service-v1`
сессию определяет проверенный OIDC-реквизит. Для подписанного контекста
`control-api-gateway` действуют те же требования к источнику `OIDC_SESSION`,
ревизии и идентификатору сессии. Сервер сопоставляет организацию, исходного
пользователя и дайджест сессии. Для OIDC под управлением платформы он также
сверяет действующую запись входа с той же ревизией. Субъект из запроса и HTTP
заголовки не могут назначить пользователя или расширить доступ.

| Переход | Решение сервера и ответ |
| --- | --- |
| Начало через `POST /api/v1/support/views` → `StartSupportView` | Владелец либо администратор с отдельным правом `support.view`, подтверждение входа с ACR и AMR за последние пять минут и причина от 1 до 500 символов. Цель — другой действующий участник организации без административных полномочий. На сессию допускается один просмотр на десять минут. Повтор с прежним ключом не продлевает срок. Другой участник или причина при том же ключе отклоняются |
| Восстановление через `GET /api/v1/support/view` → `GetSupportView` | Реальный оператор получает состояние своей сессии. В `ACTIVE` возвращаются ссылка просмотра, выбранный пользователь и время окончания, в `IDLE`, `EXPIRED` и `REVOKED` сведения о прежнем участнике скрыты |
| Начальная загрузка через `GET /api/v1/bootstrap` → `GetBootstrapState` | В `ACTIVE` поля `current_user` и `platform_role` соответствуют выбранному участнику, `support_view_ref` идентифицирует просмотр. В остальных состояниях клиент получает свой профиль без ссылки. При смене режима в ходе чтения клиент должен повторить начальную загрузку |
| Работа вкладки | Gateway передаёт `X-Kodex-Support-View` или параметр GET `supportViewRef` для прямой ссылки как метаданные RPC `x-kodex-support-view`. Обе формы одновременно отклоняются. Для обычного запроса в режиме просмотра обязательно точное совпадение ссылки. Вне режима запрос с прежней ссылкой также отклоняется. При рассинхронизации `PermissionDenied` с причиной `SUPPORT_VIEW_CHANGED` превращается в HTTP 403 с `X-Kodex-Support-Ended: 1` |
| Чтение | На входе действуют закрытый перечень `authorization.supportRead` и только права выбранной учётной записи. К ним не прибавляются полномочия оператора. Команды, подписки, секреты и диагностика запрещены. Перед передачей результата и очередной части файла сервер снова сверяет доступ. Если заголовки уже отправлены, утрата доступа прерывает скачивание |
| Выход через `POST /api/v1/support/views/{viewRef}/stop` → `StopSupportView` | Оператор закрывает указанный просмотр своей сессии. Повтор для того же закрытого просмотра безопасен. Прежняя ссылка не завершает новый просмотр |
| Истечение, отзыв и выход из OIDC | При обращении сервер учитывает срок и заново проверяет полномочия и учётные записи. Закрытие управляемой сессии OIDC завершает просмотр в той же транзакции. Повторный вход не восстанавливает прежний просмотр |

Аудит связывает оператора, участника, причину и действие через запись просмотра.
Причина остаётся в защищённой таблице. В общий журнал не копируются сообщения,
содержимое файлов, токены или причина. Отдельных доменных событий, фоновых
задач и делегируемых разрешений нет. После смены режима вкладка заново получает
состояние через `GetSupportView` и `GetBootstrapState`. Проверка с изолированной
PostgreSQL выполняется командой
`bash scripts/tests/control-plane-postgres-test.sh '^TestSupportViewsComponent$'`.

## Срок стадии выполнения в чате (#2519)

Таймер показывает остаток до ограничения текущего этапа. Он не предсказывает
время ответа и не меняет лимит, права или аренду. Владелец события — Control Plane.

| Переход | Источник и проверка | Проекция |
| --- | --- | --- |
| Подготовка и повтор | ClaimExecution от runtime-controller, блокировка узла в организации, попытка и очередное поколение | NODE_STATE_CHANGED с абсолютным сроком OPEN. Повтор подготовки сохраняет исходный срок |
| Ожидание ресурсов | Тот же вызов переводит подготовку в SUSPENDED и отзывает право прежней задачи | При смене причины в событии сохраняется остаток на момент остановки. До создания задачи таймера нет |
| Возобновление | Новая задача получает сохранённый остаток | Следующее событие подготовки заменяет остановленный таймер |
| Запуск и ход | ReportExecutionProgress от runtime-controller, проверенные lease, fence и generation. Контроллер передаёт срок своего таймера, ограниченный сроком выполнения | TURN_PROGRESS с POD_STARTUP или TURN только для закрытых кодов контроллера. Ошибочная комбинация отклоняется |
| Завершение, отмена, ожидание человека, отзыв аренды и смена попытки | Существующий переход запуска или узла и его sequence | Прежний таймер скрывается. Истечение времени на устройстве никаких команд и событий не создаёт |

Снимок `RunEvent.stageTiming` сохраняется вместе с дельтой и outbox того же
события. Отдельных попыток, прав, повторов и публикаций для него нет. Через
`GET /api/v1/runs/{runRef}/events` и поток событий gateway передаёт одну
авторизованную проекцию по существующему праву просмотра запуска. Чат сверяет
привязку запуска, узла, сессии, хода и попытки. При пропуске последовательности
используется штатное восстановление истории, старым событиям срок не назначается.

## Собственная конфигурация помощника через managed MCP

Сценарий #1797 использует существующий `get_configuration_catalog` с закрытым
selector `assistant_configuration_catalog: {kind: CURRENT_CONFIGURATION,
assistant_ref: <собственный agent_ref>}`. `assistant_ref` — только locator,
не источник полномочий. Query, pagination, account/profile override и другие
selectors для этого вида запрещены. Новое имя инструмента или RPC не вводится.

| Этап | Проверка и владелец |
| --- | --- |
| Runtime → `/runtime/mcp`, `tools/call` | Runtime-controller проверяет execution ticket и exact binding; прежний `RecordRunToolCall` проверяет `platform.configuration.read` перед чтением |
| Controller → `RuntimeWorkService.SearchAssistantResources` | Тот же generated client и зарегистрированный workload/method; Proto kind `CURRENT_CONFIGURATION` |
| CP service → repository | Caller `runtime-controller`, permission `platform.runtime.assistant.resources.search`; ограниченные request поля |
| Authoritative CP snapshot | Lease/fence/generation, незавершённые run/node/session/turn и immutable revision lineage; текущие root initiator/membership, exact source helper и canonical configuration-view eligibility |
| Собственный target | Для SYSTEM и PROJECT требуется `assistant_ref == sourceRef` из lease; SYSTEM сохраняет ORGANIZATION, PROJECT — exact project/profile; project экран не меняет область SYSTEM |
| Ответ → MCP consumer | Новый `AssistantCurrentConfiguration` содержит только безопасную typed модель; controller закрыто проверяет scope/agent/binding, unknown fields/enums, версии, digest и размер |

`current_configuration` содержит свежие опубликованные config/overlay pins,
полный опубликованный шаблон инструкций, SYSTEM core/owner instructions и их
ревизии, environment/binding/image pins, tools, ресурсы/тома/сеть/RBAC,
несекретные environment values и каталог template variables. Доступность
переменных берётся из свежего canonical prompt-preview context, а не из
подставленных клиентом значений. Template digest относится к исходной immutable
ревизии шаблона; SYSTEM `published_instructions` дополнительно содержит owner
instructions, которые закреплены отдельной owner revision. Секреты представлены
только `name`, логическим `secret_ref`, `revision`; значения, Kubernetes
имена/namespace/key/UID/resourceVersion и content digest не выдаются.

Отдельный `execution_snapshot` содержит безопасные pins уже назначенного CP
immutable `RunnerInput` текущего exact run/node/session/turn/attempt. Он не
подменяет свежие настройки и не получает новый срок, lease или полномочия.
Изменение current во время хода не переписывает этот snapshot. Int64 внутри
`current_configuration` представлены каноническими ProtoJSON decimal strings;
`execution_snapshot` использует прежние bounded JSON числа.
У организационного SYSTEM bootstrap current image может быть полностью unset:
он остаётся пустым, а фактически выбранные image reference/digest читаются из
immutable `execution_snapshot`. Частичная image identity или пустой PROJECT
image закрыто отклоняются; current не восстанавливается из snapshot хода.

| Lifecycle | Исход чтения |
| --- | --- |
| Действующий собственный execution | Один `REPEATABLE READ` snapshot текущего состояния CP; сохранённый turn snapshot выдаётся отдельно |
| Foreign/missing target, scope/profile mismatch, revoked actor/membership | Закрытый NotFound/Forbidden; resource/version/payload не раскрываются |
| Terminal/cancel/delete/lease expiry | Прежний authoritative lease resolver не выдаёт состояние через неактивную lease |
| Retry/continuation | Новая server-owned lease/attempt/revision; старые fence/generation не подходят |
| Read/repeat/rejoin | Query не изменяет состояние, не создаёт idempotency receipt или domain event; существующие безопасные tool started/completed events сохраняются без полного результата |

Материализация переиспользует прежние RPC registration, client operation,
startup/readiness, exact NetworkPolicy и deployment controller/CP. Runner
получает descriptor динамически в том же каталоге managed MCP; UI JWT,
произвольное чтение и доступ к чужой БД отсутствуют. Самонастройка по-прежнему
требует отдельного typed plan и подтверждения владельца с его OCC pins.

Proto является источником истины для внутреннего синхронного API. Generated Go
code размещается рядом с потребителем и вручную не редактируется.

## Текущая readiness управляемого Context7

Инициатор periodic/retry фоновой проверки — CP в прежнем
`RuntimeWorkService.ClaimIntegrationConnectionTests`. Actor/org и workload
разрешаются сервером. Только exact `integration-gateway` и закрытый Context7
с активной парой READ/NONE grants получают `MANAGED_MCP_REFRESH`; ключ остаётся
в прежней защищённой credential projection gateway. Task фиксирует immutable
package/config/credential/connection pins, purpose, predecessor и attempt.

Второй server-owned origin — stale-only startup в прежнем `ClaimExecution`:
последний completed SUCCEEDED gateway receipt имеет неизменившиеся semantic
pins, exact actual effective READ/NONE pair подтверждена, active probe отсутствует.
После полного rollback materialization кандидата CP в owner-транзакции повторяет
guards и ставит одну существующую maintenance DUE attempt1 с predecessor success,
audit и command receipt. Это не пользовательская команда и не дочерний Run;
gateway остаётся единственным probe claimant/executor. Cold/failed/changed pins
не получают этот путь, существующий pending cycle и его createdAt не сбрасываются.

Прежние startup barrier, adapter.Test initialize/tools/list, lease/fence и
CompleteIntegrationConnectionTest используются без нового RPC или listener.
Refresh начинается после четырёх минут; допустимость proof остаётся пять минут.

| Переход | Owner result / событие / consumer |
| --- | --- |
| DUE → CLAIMED | Одна task/lease, новое generation и fence; ledger читается прежним claim RPC, события нет |
| CONNECTED refresh → SUCCEEDED | Новый настоящий receipt; connection state/version и RuntimeRevision неизменны; события нет, authoritative read — CP health ledger |
| Refresh → FAILED | DEGRADED закрывает readiness; прежние audit/idempotency/outbox INTEGRATION_CONNECTION_CHANGED в одной транзакции |
| Recovery → SUCCEEDED | Только собственный последний probe failure с теми же config/credential/package и активной парой grants; CONNECTED, audit/outbox прежнего события |
| Lease expiry | Прежняя task terminal FAILED, lease очищена; поздний complete отклонён. После 30 секунд новая task/predecessor, максимум три attempts; ledger read, события нет |
| Retry exhaustion | Новых tasks нет; свежесть не продлевается, startup/call закрыто отклоняются; явный owner Test остаётся поддерживаемым recovery path |
| Stale latest SUCCEEDED, same pins, no active probe | CP-owned startup ставит ровно одну native maintenance DUE и сохраняет audit/receipt; кандидат остаётся в очереди без RuntimeRevision/lease/Pod grant; события нет, authoritative read — CP health ledger |
| Disable/revoke/delete/config drift | Незавершённый refresh CANCELLED; новое proof не публикуется и ресурс не воскресает; ledger read, прежние события соответствующей owner command |
| Первый/expired proof и exact собственный DUE/CLAIMED probe | Private pending оставляет только этот candidate в очереди, не создаёт RuntimeRevision/lease/Pod grant или событие; другие candidates продолжают. Общий wait не более 30 секунд от immutable created_at первой attempt этого цикла; retry/restart его не сбрасывают |
| Expired receipt / worker outage | Fresh RuntimeRevision не выдаётся; closed eligibility stage managed_mcp. Readiness worker не заменяет upstream receipt |
| Каждый MCP call | Прежний ResolveIntegrationInvocation читает CP-owned текущий proof, active execution lease и immutable/current config/credential/package/grant pins до постановки invocation; события чтения нет |
| Перед внешним READ | Прежний ClaimIntegrationInvocations повторяет тот же current-health check; selected ApprovalPolicy и invocation fences остаются обязательными |

Controller проверяет структуру immutable profile, а CP — текущую freshness.
Первоначальный receipt по-прежнему проверяется на runner startup. Нельзя
подменять старый immutable input новым временем, считать успешную прошлую
проверку бессрочной или продолжать call после отзыва одной части grant pair.
Отсутствующий exact probe, stale lease, истёкшее ожидание, failed refresh или
изменение pins немедленно дают прежний closed отказ. Enabled Context7 dependency
не исчезает молча из required startup при DEGRADED connection: callable authority
не расширяется, а запуск без обязательного профиля отклоняется.
Query/refresh не получают новую authority на shell, arbitrary MCP или credential.

## Поиск опубликованного процесса и запуск из обычного execution

Пользователь не обязан передавать Workflow refs или ключи полей. Обычный
сотрудник с immutable и текущим `platform.run.launch` использует MCP
`get_workflow_catalog(query, page_token)` → generated
`RuntimeWorkService.GetExecutionWorkflowCatalog` → domain service → CP owner
repository. Exact caller — runtime-controller, permission
`platform.runtime.execution.workflow.catalog`, policy93. Server разрешает root
USER/project из действующей lease/fence/generation/RuntimeRevision; query и
cursor не назначают actor или область. SYSTEM/PROJECT этот tool не получают.

Canonical `workflow.view` и `workflow.launch` проверяются до LIMIT10+1.
Каталог содержит published name/purpose, точные ref/version/spec digest,
полную input schema и readiness. UNKNOWN не становится READY. Cursor связан
с root/project/RuntimeRevision/query; отзыв текущего права, terminal/cancel,
expiry или смена поколения закрывают повторное чтение. Query ограничен пятью
секундами, MCP projection32KiB; schema не усекается при превышении бюджета.
Чтение не создаёт business receipt, audit или domain event; consumer проверяет
typed pins/cardinality/readiness и использует прежний readiness MCP path.

Тот же tool и RPC имеют три взаимоисключающих typed режима. Без selector
сохраняется discovery `query/page_token`. `publication_read` содержит точные
`workflow_ref/published_ref/spec_digest/workflow_version`; owner в одном
RepeatableRead snapshot разрешает текущую публикацию тем же decoder и
предикатом `workflow.view` + `workflow.launch`. CP выдаёт version1 whitelist:
полные steps/instructions/DAG/capabilities, input defaults, coordinator,
completion criteria, concurrency, deadlines и human gates. ResultSchema
сохраняется только как ограниченная локальная JSON Schema с известными
keywords; `{}` допустим, неизвестная непустая schema закрыто отклоняется,
не отбрасывается. Произвольный spec/config, credentials, headers и secret
values не выдаются; `$ref` и resolver отсутствуют.

Для явно закреплённого `SERVER_DAG_V1` публикация использует version2 whitelist:
`execution_mode` и до четырёх `result_requirements` каждого этапа входят в
канонические байты и digest. Ограниченный профиль содержит до12этапов,
до8точных зависимостей и не более2одновременных исполнений. Требования не
принимаются в version1; исторические байты version1 не получают новые поля.
`approval_timeout_seconds` сохраняет прежний Proto номер13, `depends_on` и
`result_requirements` занимают новые14и15; `execution_mode` версии —16.
Consumer проверяет закрытый вид и поля условий, но не назначает authority,
CLEAN либо успешный результат. Owner отдельно проверяет независимость REVIEW,
актуальные bindings и происхождение доказательств. Поля Proto и codec сами
не включают серверный scheduler: активация режима требует полного owner
lifecycle, forward migration и согласованных API/UI потребителей по #1836.

Immutable owner `spec_digest` не подменяется digest безопасной проекции.
CP и RC используют единый typed canonical JSON codec: unknown/duplicate keys,
повреждённый UTF-8, pins/hash mismatch и source больше 1MiB дают закрытый
отказ без частичной конфигурации. RC возвращает UTF-8 страницы не более
16KiB с `offset_bytes/next_offset_bytes/eof/page_sha256/configuration_sha256`;
продолжение требует тот же configuration digest и immutable publication pins.
Каждая страница заново проверяет lease, actor и текущую eligibility. Cardinality
полной конфигурации — ровно одна выбранная публикация, business effects — ноль.

`active_runs_read` использует те же выбранные pins и отдельный bounded cursor.
Owner разрешает только Workflow roots выбранного текущего project в состояниях
`QUEUED/RUNNING/WAITING_HUMAN/CANCELLING`. Canonical `run.view` применяется
до LIMIT10+1: скрытые rows, их количество и locator не раскрываются. Каждый
элемент содержит собственную immutable publication запуска, а не текущую
версию Workflow. Cursor связан с mode, actor/org/project/RuntimeRevision и
выбранными pins; query/mode/pins нельзя сменить между страницами. Результат
только advisory в пределах actor-visible nonterminal roots, не обещание
глобального отсутствия дубликата. Atomic launch/required-child guards и
idempotency receipt остаются единственным authority для запуска.

Terminal/cancel, lease expiry, stale fence/generation, текущий revoke и
publication drift закрывают повторные чтения; нет fallback latest, новой
lease, grant, audit или события от read. Новый wire selector не является
источником authority. Для активации требуются согласованные CP/RC и штатный
Proto codegen; имена MCP/RPC, machine policy и compiled runner inventory не
меняются, отдельная пересборка runner для этих режимов не требуется. Native
доставка и фактическое многопейджевое чтение проверяются отдельно от unit.

`launch_workflow` требует `expected_published_ref`, `expected_spec_digest` и
`expected_workflow_version`, полученные из каталога. Это preconditions, не
authority. Existing LaunchWorkflowExecution проверяет текущий root/lease/cap
до idempotency replay. Новый intent удерживает owner Workflow row и сравнивает
все pins до atomic child/required-edge/audit/events. Stale pins дают conflict,
без fallback latest. Exact уже принятый semantic intent после новой публикации
возвращает прежний child/receipt с cardinality1. Required-child completion,
cancel/fail/deadline/owner gate и canonical callback lifecycle неизменны.
Client registration, policygen и final render обязаны содержать новую RPC;
compiled runner catalog и bound custom images доставляются до native приёмки.

## Package и версии

### Адресное чтение Workflow и назначенных сотрудников

`WORKFLOW_METADATA` (enum14) разрешает безопасное чтение опубликованной схемы
eligible процесса по найденному имени вне текущего WORKFLOW экрана. Прежний
leased RPC и свежий root actor, GetWorkflow eligibility/`workflow.view`, точная
PROJECT boundary сохраняются. Typed `WorkflowConfiguration` envelope переносит
отдельную закрытую JSON projection: workflow/project/version, state/name,
published ref/revision, coordinator, concurrency/timeout и ordered steps с
dependencies/human gates. Draft, инструкции, defaults, ResultSchema и grants
исключены. Отсутствие publication выражается revision0 и пустыми этапами, не
подменяется draft. Consumer проверяет exact enum/source/target/version/SHA,
закрытую типизированную модель и bounded страницы до EOF. Full
`WORKFLOW_CONFIGURATION` и UPDATE сохраняют прежний current-context gate;
metadata конфигурации не подменяет immutable revision конкретного Run.

`AGENT_RUNTIME_CONFIGURATION` читает безопасные runtime metadata найденного
eligible сотрудника SYSTEM/PROJECT помощником, независимо от текущего экрана, через
`get_configuration_catalog` → `RuntimeWorkService.SearchAssistantResources`.
Собственный `assistant_ref` и exact `entity_kind=AGENT`/`entity_ref` являются
locators. CP в одной `REPEATABLE READ` транзакции выводит root USER из активной
lease/fence/generation, проверяет source helper, organization и inherited project
authority. Затем тот же resolver, `agent.view` и owner read, что у
`GetAgentRuntimeConfiguration`, читают fresh versioned snapshot. PROJECT
ограничен собственным проектом, SYSTEM — eligible ресурсами root USER в tenant.
Текущий экран не является authority. Полный `AGENT_CONFIGURATION` с инструкциями
по-прежнему требует совпадения immutable/fresh AGENT context, version и
`CREATE_INSTRUCTION_DRAFT|UPDATE_AGENT`; изменение конфигурации не разрешается чтением.
`CURRENT_CONFIGURATION` остаётся строго собственным.

Typed `agent_runtime_configuration` содержит agent/project/version, canonical
JSON и SHA256. Закрытая проекция включает current model configuration
ref/version/digest/provider/model, шесть CPU/memory/ephemeral request/limit
параметров с точными milliCPU/MiB единицами, binding ref/version/digest,
ENV name/ref/version и exact published version ref/revision/digest, image
artifact/recipe/generation/reference/digest, `configured_tools` только с именами
настроенных tools и отдельный `verified_tool_inventory` с SHA256. Inventory
сверяется с exact ACCEPTED/PROMOTED artifact, immutable provenance и image
digest; configured tools не выдаются за подтверждённые бинарники образа.
SHA `verified_tool_inventory_sha256` связывает exact canonical whitelist
JSON inventory в этом snapshot, не исходные bytes admission receipt.
Admission bridge сохраняет SHA exact прочитанного файла; owner scanner до
проекции независимо проверяет этот source SHA, typed manifest SHA и
artifact/provenance binding. Проекция сохраняет image/provenance/manifest pins,
но не требует совпадения source JSON field order с typed reserialization.
В частности, admission script `jq -sc` добавляет конечный LF к inventory-файлу:
его source SHA остаётся допустимым, хотя typed `json.Marshal` LF не добавляет.
Commands, ENV values, Secret descriptors/values, prompt и runtime grants
отсутствуют. Query, list offset, account/profile override, подмена helper
и caller authority запрещены; target ref разрешает CP внутри fresh eligibility.
RC проверяет закрытую модель, exact target/project/server version, canonical
bytes, image/inventory pins и ограничение 1MiB;
выдаёт UTF-8 страницы до16KiB с общим digest, byte offsets, page SHA256 и EOF.
Продолжение требует прежний configuration SHA256; каждую страницу CP заново
разрешает по действующей lease. Повреждение и drift закрыто отклоняются.

| Lifecycle runtime metadata read eligible AGENT | Авторитетный результат |
| --- | --- |
| Действующая exact lease SYSTEM/PROJECT и eligible target | Один согласованный fresh owner snapshot, без изменения состояния; экран может быть RUN/WORKFLOW |
| Ordinary agent, foreign helper/tenant, чужой PROJECT target, скрытый entity | Закрытый отказ без ENV/image payload |
| Отзыв view, image/inventory mismatch, drift page digest | Закрытый отказ; прежний snapshot не превращается в новое разрешение |
| Cancel/terminal/expiry/stale fence/generation | Прежний owner lease resolver отклоняет read |
| Retry/continuation | Новые server-owned attempt/revision/lease; старый selector не выдаёт authority |
| Repeat/rejoin | Нет idempotency receipt, business audit/event, grant или mutation |
| Изменение ENV/tool configuration | Только существующая отдельная специализированная owner/OCC операция |

Новый kind/message генерируется штатным Proto codegen. Имена MCP/RPC,
transport permission, client operation, readiness и deploy ownership CP/RC
сохраняются; динамический descriptor доставляет kind без нового runner image.
Context7: `/golang/go` — strict JSON decoding, `/jackc/pgx` — bounded transaction
и QueryRow/Scan. Native приёмка нового пути фиксируется отдельно от unit.

`AGENT_CONFIGURATION` использует тот же leased catalog только для текущего
`AGENT` context SYSTEM/PROJECT помощника. Запрос содержит собственный
`assistant_ref` и точную пару `entity_kind=AGENT`, `entity_ref` сохранённого
контекста; произвольный сотрудник, Workflow recipient, query, pagination и
account/profile override запрещены. `CURRENT_CONFIGURATION` остаётся own-only.
CP заново выводит actor из owner lease, проверяет source helper, organization/
project, `agent.view` и допустимость `CREATE_INSTRUCTION_DRAFT` либо
`UPDATE_AGENT` по `agent.manage`. Одно и то же намерение и agent version должны
совпасть в immutable RuntimeRevision и свежей owner context projection.

Typed `agent_configuration` несёт `agent_ref`, `project_ref`, OCC `version`,
canonical JSON и SHA256 точных bytes. Закрытая модель сохраняет name, purpose,
role, avatar, state, enabled и безопасные runtime labels. Native
`publishedInstructions` и фактически выбранные `effectiveInstructions` отдельно
содержат полный content, revision ref/number и digest; managed `PROMPT_TEMPLATE`
выбирается тем же SQL, что штатный `GetEffectivePromptTemplate`. Binding ref/
version/revision и effective flag не подменяют фактически выбранный шаблон.
Native content ограничен 64KiB, managed template — 256KiB, весь snapshot —
1MiB. Усечения и рендеринга исходного текста нет. Environment values, secrets,
provider credentials и hidden runtime materialization в модель не входят.
Consumer проверяет exact owner/context/version, закрытые поля и вложенные
модели, digest текста и canonical bytes; повреждение не становится частичным
успешным ответом. Чтение не заменяет существующие OCC/owner confirmation
последующего `CREATE_INSTRUCTION_DRAFT` или `UPDATE_AGENT`.

| Lifecycle адресного AGENT read | Авторитетный результат |
| --- | --- |
| Exact действующий SYSTEM/PROJECT helper и текущий AGENT | Один полный `REPEATABLE READ` owner snapshot |
| Ordinary agent, чужой helper/entity/organization/project, Workflow context | Закрытый отказ без instruction payload |
| Отзыв actor/view/manage, context version drift | Свежая eligibility отклоняет read |
| Cancel/terminal/expiry/stale fence/generation | Прежний owner lease resolver отклоняет read |
| Repeat/rejoin | Нет mutation, idempotency receipt, audit/domain event или новых grants |
| Последующая подготовка/Apply | Прежние специализированные операции, immutable plan и owner/OCC проверки |

Новый enum/message генерируется из Proto для CP и runtime-controller. Имя
инструмента, RPC, transport permission и runner operation profile неизменны.
Новый kind приходит в динамическом `tools/list` прежнего инструмента; публичная
wire-проверка producer/consumer покрывает SYSTEM/PROJECT AGENT context без
ослабления закрытого runner catalog и без изменения runner image.

`WORKFLOW_CONFIGURATION` расширяет тот же leased configuration catalog:
`assistant_ref` остаётся собственным помощником, а парные `entity_kind=WORKFLOW`
и `entity_ref` выбирают только Workflow сохранённого контекста execution.
Сервер повторно проверяет root actor, SYSTEM/PROJECT source, organization/project,
lease/fence/generation и совпадение immutable/current context version. В обеих
проекциях требуется `UPDATE_WORKFLOW`; состояние должно допускать штатный EDIT.
Query, pagination, account/profile override и неизвестные поля запрещены.

Ответ содержит typed envelope `workflow_ref`, `project_ref`, OCC `version`,
canonical `configuration_json` и SHA256 этих точных bytes. JSON ограничен 1MiB
и содержит полный authoritative before snapshot существующего UPDATE_WORKFLOW:
editable fields со стабильными step keys и полный draft с dependencies,
instructions, gates и defaults. Consumer проверяет закрытые поля, hash,
полный graph без усечения и соответствие editable projection исходному draft.
Этот snapshot не переписывает опубликованную Workflow revision либо Run input.

`RECIPIENT_INTEGRATION_GRANTS` принимает те же парные locators. Без них
получателем остаётся exact сохранённый AGENT/WORKFLOW context. Из Workflow
разрешён адресный AGENT только среди coordinator/Steps текущего draft с тем же
context version и project. Чтение дополнительно требует UPDATE_WORKFLOW,
canonical AGENT context eligibility и GRANT admission каждой записи. С другого
AGENT context нельзя читать произвольного сотрудника. Поля context entity
kind/ref/version ответа отдельно связывают исходный Workflow, а recipient pins
относятся к выбранному сотруднику. Locators и graph membership не выдают grants.

Каталог отличает безопасный metadata read от исполняемости package. Exact
published binding читается только после strict Parse и совпадения key/version/
digest. Несовместимая с текущим adapter ревизия видна как
`reason=PACKAGE_UNAVAILABLE`, `grantable=false`; сохранённый
`current_grant_enabled` остаётся фактом конфигурации, а не правом исполнения.
Malformed content, неизвестный package, mismatch pins и отказ SQL не становятся
успешным unavailable snapshot. Exact unbound ревизии, отсутствующие в текущем
source registry, исключаются до LIMIT/OFFSET. Execution resolver, mutation
admission и owner/OCC checks не получают legacy compatibility либо fallback.

| Сценарий | Авторитетный результат |
| --- | --- |
| Действующий Workflow context | Один RR snapshot полного draft/OCC либо назначенного AGENT grant catalog |
| Foreign project/tenant, unassigned AGENT, другой Workflow | Закрытый отказ без target payload |
| Отзыв actor/EDIT/GRANT authority, context drift | Свежая owner eligibility отклоняет read |
| Cancel/terminal/expiry/stale fence/generation | Прежний exact lease resolver отклоняет read; retry требует новую lease |
| Повтор/rejoin | Read не создаёт mutation, receipt, event, lease или grant |
| Следующий UPDATE_WORKFLOW | Прежняя owner confirmation и snapshot/OCC; чтение не заменяет проверки Apply |

Producer → прежний generated RPC/client → CP owner snapshot → закрытый callback
caster материализуются вместе. Native runner получает descriptor динамически
из runtime-controller, без нового image, transport permission или credentials.

```proto
syntax = "proto3";

package example.v1;

option go_package =
  "<module>/services/internal/example/internal/generated/example/v1;examplev1";
```

- package содержит major version;
- несовместимое изменение создает новый `v<major>`;
- удаленные field numbers и names резервируются;
- field number не переиспользуется с другим смыслом;
- package owner зарегистрирован в `contracts/registry.yaml`.

## Service и методы

- Один service объединяет связную capability, а не все операции компонента.
- Method называется command/query намерением: `CreateRecord`, `GetRecord`,
  `ListRecords`, а не transport/SQL действием.
- Каждый method имеет собственные request/response messages.
- Generated `Empty` допустим только при фактическом отсутствии результата;
  успешная mutation обычно возвращает ID/version или безопасный snapshot.
- Batch/list имеют явные лимиты, стабильный порядок и pagination contract.

## Authority

Обычный request не содержит доверенные `actorId`, `tenantId`, `organizationId`,
`permission` или workload identity. Эти значения приходят из проверенной gRPC
metadata/signed context либо разрешаются владельцем данных.

Если идентификатор нужен как бизнесовый filter, контракт отдельно объясняет,
почему caller вправе его выбирать и как service проверяет ownership.

## Mutation

State-changing request включает:

- idempotency key;
- expected version для изменения существующего aggregate;
- только business input;
- immutable reference/version внешнего snapshot, если он утвержден сценарием.

Owner, server timestamp, aggregate version и event sequence назначаются
сервером. Idempotency и `expectedVersion` не заменяют authorization.

Unknown outcome после `Unavailable` повторяется только с тем же idempotency key
и тем же семантическим request.

## Presence и validation

- Optional field используется только когда нужно различить «не передано» и
  zero value.
- Невалидное нулевое значение enum не получает бизнесовый смысл по умолчанию.
- Закрытые enum отклоняют unknown на входной границе.
- Строки, collections и payload имеют max limits.
- Timestamp проверяется и нормализуется по утвержденной precision.
- UUID/ID/decimal/money получают устойчивое representation и domain caster.

Proto validation выполняется до domain handler. Validation schema не заменяет
domain constructors и cross-field invariants.

## Ошибки

Внутренний API использует типизированные domain errors, отображенные в
канонические gRPC codes по `GUIDE-DOC-005`:

- request validation -> `InvalidArgument`;
- отсутствующий ресурс -> `NotFound`;
- authority denial -> `PermissionDenied`;
- unauthenticated caller -> `Unauthenticated`;
- OCC/idempotency conflict -> `Aborted` или утвержденный conflict code;
- dependency outage -> `Unavailable`;
- unexpected defect -> `Internal`.

Текст status безопасен, стабилен и не содержит SQL, token, PII или provider
diagnostics.

## Реализация

Server path:

```text
interceptors -> handler -> request caster -> domain service
             -> response caster -> status mapping
```

Client path:

```text
domain client port -> service adapter -> generated client
                   -> deadline + mTLS + signed context
```

Generated request не передается в домен, а generated client не импортируется
domain service напрямую. Полный профиль задают `GO-DOC-001` и `GO-DOC-005`.

## Ограниченный каталог для подтверждаемой настройки

### Public scope собственного PROJECT подключения

`PROJECT_INTEGRATION_GRANTS` сохраняет прежний exact lease/source helper/project/profile
и owner eligibility. Для GitHub каждая typed candidate содержит обязательный
`resource_scope`: только `GITHUB_REPOSITORY`, ровно public `owner`/`repository`
и SHA256 canonical JSON этих двух values. Producer получает их через
`ResourceScopeValues` проверенного exact published package и свежую public
configuration того же owner transaction; connection version и definition
version/digest остаются в родительском entry. Cursor дополнительно связывает
scope digest. Credential/headers/full configuration и full UI grants не выдаются.

| Сценарий | Граница |
| --- | --- |
| Действующий own PROJECT helper | Тот же RR owner snapshot, exact connection/pins и whitelist scope |
| Foreign/revoked/missing/expired lease | Прежний закрытый отказ; public scope не является grant |
| Unknown GitHub shape/kind/fields или digest mismatch | Producer/consumer закрыто отклоняют весь ответ, без пустого fallback |
| Повтор/page/rejoin | Fresh eligibility; cursor binding включает текущий scope commitment |
| Propose/Apply | Прежние confirmation, authority, package/snapshot/OCC; чтение не выдаёт права |

Существующий `IntegrationResourceScope` передаётся дополнительным полем shared
candidate. Его SYSTEM producer этим изменением не материализован: optional
field не доказывает SYSTEM поддержку. CP shared caster и native PROJECT
callback передают его явно. External HTTP candidate DTO использует отдельный
whitelist в gateway, не сериализует candidate целиком и это поле не выдаёт;
OpenAPI/HTTP resource scope этим пакетом не расширяется. Новый RPC/tool name,
grant, image inventory или runner rebuild не требуются; CP/RC generated
Proto и consumer доставляются согласованно перед native proof.

`RuntimeWorkService.SearchAssistantResources` обслуживает четыре взаимоисключающих
режима: обычный поиск, каталог определений интеграций и типизированный
`assistant_configuration_catalog` и чтение `assistant_task_session_read`.
Каждый режим использует тот же зарегистрированный
метод, mTLS, signed context и проверку точных lease/fence/generation. Ссылка
`assistant_ref` выбирает ресурс, но не выдаёт полномочий: сервер разрешает
инициатора, исходный диалог и сохранённую область целевого помощника до чтения.
PROJECT может настраивать только свой профиль, SYSTEM — себя либо доступный
проектный профиль. Обычный сотрудник не становится помощником из-за пустого
project ref.

### Опубликованный результат прежней задачи

MCP `read_task_session(run_ref, cursor?)` передаёт исключительно typed selector
`assistant_task_session_read`; query, configuration и definition-поля с ним
закрыто отклоняются. Ответ содержит только `assistant_task_session`.
Авторитетный root USER берётся из точной действующей assistant lease, а не из
selector или cursor. PROJECT ограничен исходным проектом; SYSTEM всё равно
проверяет canonical `run.view` и активный проект для выбранного Run и каждого
source Run его выбранной Session. FAILED читается; чтение не выдаёт resume.

Ответ версии 1 содержит публичный результат Run и USER/COMMENTARY/FINAL из
выбранной Session, без дочерних Session, reasoning, tool payload или архивных
файлов. USER сверяется с canonical turn; callback USER заменяется публичным
маркером. Execution lineage сверяется с Run/node/turn/immutable revision.
ARCHIVED/PURGED относятся к хранению, а не заменяют eligibility.

Повторяемая ограниченная read-транзакция удерживает exact lease FOR SHARE.
Страница возвращает не более десяти целых сообщений, JSON projection не более
512KiB, newest-first. Cursor привязан к серверному actor/scope/Run/Session и
source commitment (версии Session/Run и доступных source Run плюс последние
опубликованные message sequence). Он не несёт authority: scope и eligibility
перечитываются на каждой странице. Изменённый source даёт version mismatch;
продолжение требует нового чтения с пустым cursor. Общая выдача ограничена
offset 10000 и 128 source Run, query/retry budget — существующие пять секунд.
Typed projection имеет SHA256 по точным versioned JSON bytes с decimal strings
для int64; неизвестные enum/поля, mismatch digest и превышение бюджета закрыто
отклоняются producer и consumer. В durable tool activity сохраняются только
digest/count/truncated, не тексты и locators. Используются прежние generated
RPC, permission и readiness path; новые mutation/grant/migration не требуются.

Страничные виды каталога возвращают максимум десять записей закрытого вида с ограниченным
поиском и стабильным порядком; offset ограничен, нулевой next offset означает
конец. Аккаунты и модели читаются только для совместимого активного runtime
профиля. Ответ не содержит credential, auth refs, значения секретов, Dockerfile
или произвольные исполняемые параметры. Отдельный `CURRENT_CONFIGURATION`
возвращает не страницу, а описанную выше безопасную собственную typed модель.
Пустой каталог не означает разрешение
угадывать ссылки или объединять области организации и проекта.

Специализированный discovery не заменяет доменную eligibility обычного чтения:
`PROVIDER_ACCOUNTS` проверяет `provider.account.view` для каждого аккаунта,
включая отдельный instance ALLOW; `MODELS` проверяет `organization.view`, как
штатный ListModelCapabilities. Право управления помощником не назначает права
чтения другого вида ресурса. Совместимость аккаунта с runtime profile и
проверка current credential являются дополнительными условиями, не заменой
access policy. Ограничения схемы БД обязаны поддерживать тот же закрытый
набор scope/resource kind, что canonical registry, без фиктивного project.

Только записи `ASSISTANTS` могут содержать `runtime_environment_ref` текущего
опубликованного окружения. Это locator, не grant: изменение требует повторного
разрешения полного assistant/profile/project/environment tuple. SYSTEM может
подготовить окружение, инструкции или перепривязку проектного помощника через
`projectAssistantRef` независимо от открытого экрана; PROJECT — только себе.
Обычная операция сотрудника по-прежнему требует точного screen context.
Сохранённые owner/version pins неизменяемы при редактировании; изменение
состояния после подготовки не устраняется скрытым перепривязыванием.

Значения reasoning принадлежат exact каталогу модели и не ограничиваются
перечнем заранее известных имён. Producer и consumer используют canonical
структурную проверку, ограничение коллекции и проверяют уникальность и
принадлежность default к этому набору.

Чтение не меняет состояние и не создаёт событие. Последующая специализированная
операция заново разрешает actor/owner, снимки каталога, версии конфигурации и
ручного черновика. Подтверждение плана не заменяет эти проверки; прежний
каталожный ответ не является grant. Публикация модели и reasoning выполняется
одной транзакцией владельца и влияет только на следующие immutable runtime
ревизии, не переписывая уже материализованный запуск.

В подтверждённом плане из нескольких операций перенос версии допустим только
для точного эффекта предыдущей выбранной canonical операции над тем же
aggregate в той же транзакции владельца. Версия и зависимости берутся из
фактически возвращённого результата, не из caller payload или произвольного
свежего read. Исходная immutable revision, её digest и snapshots не меняются.
Внешний drift, отзыв прав, другой target и неизвестный эффект по-прежнему
закрыто отклоняются; последующая ошибка откатывает все эффекты плана.

Проект целевого помощника не заменяет область исходного диалога. Ответ,
окончательное событие плана и persisted conversation используют область
источника; audit и события изменённых объектов — область своего target.
Перепривязка диалога допустима только отдельным утверждённым переходом создания
проекта, а не как побочный эффект изменения проектного помощника.

## Прямой локальный HTTP для моделей (#2578)

Владелец состояния маршрута и его допуска — Control Plane. Поле
`ProviderDefinition.local_http` вычисляется по установленному профилю.
Интерфейс предупреждает о передаче ключа и содержимого запросов открытым
текстом до ввода в действие подключения и при замене ключа. В заявке ключа нет.
Вызовы Control Center проходят через Control API Gateway под проверенной
сессией. Для команд действуют CSRF, точное полномочие RPC, ключ идемпотентности
и при изменении объекта его версия. Чтение и повтор команды сохраняют
границы организации и полномочий.

| Переход на /api/v1 | Кто принимает решение и что сохраняется | Чтение и доставка |
| --- | --- | --- |
| POST provider-route-registrations → SubmitProviderRouteRegistration | Владелец установки либо администратор с provider.route.approve и правом управления аккаунтами. Для HTTP обязательны локальный адрес с портом, DIRECT, явный API и пустой список моделей | SUBMITTED, квитанция и аудит. События нет, GET provider-route-registrations → ListProviderRouteRegistrations |
| POST …/approve, …/decline, …/cancel → Approve, Decline, CancelProviderRouteRegistration | Право решения проверяется отдельно от права отзыва. Утверждение связывает текущую версию заявки с неизменившимся и неистёкшим планом адресов. При расхождении HTTP 412 | APPROVED, DECLINED или CANCELLED. Без события, чтение списка заявок |
| Публикация установщиком | По точному плану и закреплённым адресам. APPLYING → проверка каталога, Egress Gateway, Secret Broker и Control Plane → PUBLISHED. При прерывании сверка и восстановление того же плана. Изменённый план требует нового решения | До публикации новое определение отключено. Без события, GET provider-definitions → ListProviderDefinitions возвращает признак HTTP и отпечаток заявки |
| POST provider-accounts → CreateProviderAccount, затем …/api-key-authorization → AuthorizeProviderAccountAPIKey | Для локального HTTP нужен организационный аккаунт, право решения и совпадение отпечатка при создании. Сохранение и замена ключа проходят через Secret Broker, с проверкой текущей версии аккаунта | PENDING_AUTHORIZATION → AUTHORIZED. Событие PROVIDER_ACCOUNT_CHANGED, GET provider-accounts/{ref} |
| POST …/verification → VerifyProviderAccountAuthorization | PENDING для точной версии аккаунта и ключа. Для ручной модели дополнительно фиксируются ID и дайджест конфигурации. Задача каталога привязана к организации, аккаунту, ключу, запросу, поколению, сроку и ограждению попытки | Secret Broker проверяет список либо выполняет запрос к модели через Egress Gateway. В транзакции завершения Control Plane фиксирует наблюдение, профили успешно проверенных моделей и VERIFIED либо FAILED. Событие PROVIDER_ACCOUNT_CHANGED, GET model-capabilities → ListModelCapabilities |
| Ошибка, истечение, отзыв или смена ключа | Просроченная попытка не разрешает запись. Смена источника переводит проверку в STALE. Повтор проверки требует актуального аккаунта и создаёт новую попытку. Отключение, отзыв и удаление исключают выбор аккаунта | Устаревший профиль не даёт права запуска. Для выбора сотрудником и помощником нужны актуальное наблюдение и привязка модели к аккаунту. Прежняя квитанция не восстанавливает допуск |

Новых RPC, фоновых потребителей, ручных шлюзов, дочерних сессий или
отдельных событий для HTTP нет. Остальные переходы публикации и порядок
восстановления описаны в [инструкции](../../docs/operations/model-offers-2512.md).

При получении списка от провайдера Secret Broker передаёт только проверенные
характеристики в `ProviderModelCatalogRecord`. Control Plane хранит их в
наблюдении и включает в его отпечаток. Поля лимитов и типов входных и выходных
данных в `ModelCapability` носят справочный характер. При отсутствии сведений
или расхождении аккаунтов соответствующая характеристика не объявляется.
Для ручной проверки модели сетевой сбой обозначает `MODEL_PROBE_NETWORK`.
