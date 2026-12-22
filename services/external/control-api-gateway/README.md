---
id: SVC-MC-013
title: control-api-gateway
type: service
status: approved
owner: developer
version: 2.1.2
updated: 2026-12-23
---

# control-api-gateway

Owner-facing HTTP/WebSocket boundary для production Control Center.

## Ответственность

- проверяет OIDC/browser session, exact Origin, CSRF и rate limits;
- требует semantic `Idempotency-Key` и `If-Match` для применимых mutations;
- преобразует OpenAPI requests в generated control-plane gRPC clients;
- потоково передаёт bounded multipart audio в `stt-tts-service` через
  generated `sttapi`, не буферизуя запись целиком;
- нормализует typed domain errors в стабильный HTTP/error contract;
- авторизует каждую Run subscription через тот же control-plane owner rule,
  что HTTP;
- одним owner session socket доставляет platform invalidations, authoritative
  graph snapshots и ordered resumable Run deltas.

Gateway не читает PostgreSQL, не вычисляет permissions, lifecycle, terminal
state или `nextActions`, не владеет event store и не обращается к Mattermost.
Actor/organization/project/lineage не принимаются из browser payload.

## HTTP lifecycle

- `GET /api/v1/search` передаёт server-side `projectRef`, `limit` и opaque
  `pageToken`; 500 ms debounce принадлежит только PWA;
- `PUT /api/v1/projects/{projectRef}/agents/{agentRef}/avatar` вызывает
  атомарный streaming `UploadAgentAvatar`, который фиксирует Artifact, binding
  и Agent version в одной owner transaction;
- environment agents/readiness используют только
  `/api/v1/runtime-environments/{environmentRef}/agents` и `/readiness`;
- provider device flow разделён на start, verification и reauthorization, а
  API-key account удаляется отдельным `DELETE /api/v1/provider-accounts/{ref}`;
- `POST /api/v1/projects/{projectRef}/speech/transcriptions` принимает одну
  multipart `audio` part до 25 MiB и возвращает текст с безопасным receipt без
  actor, tenant, credential и provider account metadata.

Для загрузки файлов через `POST /api/v1/artifacts` и
`POST /api/v1/projects/{projectRef}/artifacts` нужен `Content-Length`.
Шлюз передаёт тело в Control Plane частями до 64 КиБ и проверяет заявленный
объём. Для непустого файла до 512 МиБ включительно передача, проверка и
сохранение занимают до пяти минут в пределах срока сессии, токена и
входящего запроса. Для каждого чтения сохраняется ограничение простоя
`CONTROL_API_GATEWAY_REQUEST_TIMEOUT` (по умолчанию 15 секунд).
При превышении транспортного предела шлюз возвращает HTTP 413
`PAYLOAD_TOO_LARGE`. При превышении настроенного в Control Plane предела
на один файл он возвращает HTTP 413 `FILE_SIZE_LIMIT_EXCEEDED` без
автоматического повтора.

Администратор установки задаёт через `PUT /api/v1/administration/file-limits`
единый предел размера файла `fileSizeLimitMib` (1–512 МиБ). По умолчанию
допускается 512 МиБ. Настройка распространяется на новые задания и последующие
сообщения. Пустое поле у сотрудника означает наследование. Размер одного
файла ограничен меньшим из системного и индивидуального значений.
Control Plane проверяет права администратора и версию перед изменением
`installation_file_limits` в PostgreSQL. Повтор с тем же ключом и прежней
версией возвращает сохранённую квитанцию при совпадении пользователя и запроса.
Изменение не создаёт события. Сохранённые значения доступны в
`GET /api/v1/administration`. Настройки доступны независимо от зеркал ClamAV.
При изменении лимитов нельзя менять настройки сканера той же командой.

STT transport проверяет multipart/media type/declared size до открытия
защищённого RPC, отправляет chunks не более 64 KiB последовательно и наследует
request cancellation/deadline. Permission, server-owned policy, credential,
media signature и фактический размер проверяет `stt-tts-service` до provider
effect. Audio, transcript, secret и provider content не записываются в логи.
Direct STT operation зарегистрирована в отдельном `ProofOperations` профиле с
обязательным project scope; дочерние policy/credential RPC получают только
canonical continuation от проверенного parent `platform.stt.transcribe`.

## Realtime

`WSS /api/v1/session/stream` является единственным browser realtime transport.
Client передаёт platform cursor и bounded список Run cursors, а затем динамически
подписывает и отписывает Runs в том же socket. Каждая Run получает собственные
snapshot/catch-up/deltas и восстанавливает gap независимо от остальных потоков.
Duplicate игнорируется, slow client закрывается по bounded backpressure и
возобновляется с сохранённых cursors. Raw stdout, stderr, Codex JSONL, provider
payload, secret и file body запрещены.

При полной загрузке шлюз отдельно читает каждый разрешённый каталог. Для
`PROJECT`, `AGENT`, `RUN` и `ARTIFACT` одной области он получает общий
`GetOverview` в конце начальной группы и до отправки сверяет курсор с Control
Plane. Обзор организации для недоступного проекта остаётся отдельным.
При сдвиге курсора вперёд или слишком большой промежуточной проекции шлюз
отбрасывает группу и однократно выполняет раздельные чтения. При уже непустой
очереди сигналов он сразу начинает с раздельных чтений. Смена организации,
откат курсора или сбой проверки прерывают загрузку. Данные не переносятся между
сокетами, проектами и повторными загрузками.

При обработке до четырёх уже поступивших последовательных `RUN_CHANGED` или
`ARTIFACT_CHANGED` одного вида и проекта шлюз может получить каталог один раз.
Каждый сигнал сохраняет собственный курсор и проверку полного размера кадра.
После группы изменений запусков шлюз перечитывает графы подписок. Отзыв доступа,
разрыв или смена области прерывают такую обработку. При неизменном курсоре и
пустой очереди обычный heartbeat не перечитывает каталоги платформы. Ошибки
проверки курсора различимы по этапу `PLATFORM_CURSOR_GET` и полю `error_class`
без записи идентификаторов и данных пользователя.

Backend OIDC login использует same-origin `POST /api/v1/session/authorization`
и `/api/v1/session/callback`. Обязательный `CONTROL_API_GATEWAY_OIDC_BROWSER_ORIGIN`
задаёт точный public origin и входит в allowlist; redirect остаётся `/auth/callback`.
Access/refresh tokens хранятся только в зашифрованной durable family.
`GET /api/v1/session` и `PUT /api/v1/session` возвращают безопасные expiry и
renewAfter. Только PUT с exact Origin и double-submit CSRF продлевает idle и
при необходимости выполняет однократный refresh в пределах исходной SSO policy.
Прежний bearer login остаётся с режимом REAUTHENTICATION и старым bearer ceiling.
Durable logout/CAS отклоняет поздний refresh. Матрица и ограничения:
`docs/operations/browser-session-renewal-1086.md`; новый PWA lifecycle проверяется отдельно.

## Локализация ошибок

Backend возвращает stable code/message key и безопасные parameters. Go gateway
выбирает текст из embedded RU/EN YAML по доверенной locale пользователя, а PWA
локализует собственный UI из согласованного RU/EN-каталога. Gateway не
возвращает raw downstream message или stack trace.

## Health/readiness

`/healthz` проверяет process. `/readyz` читает локальный snapshot browser/
transport configuration и прямых sidecars; control-plane, NATS producer,
runtime и optional adapters не вызываются на probe. Их рабочий outage даёт
typed `Unavailable`/HTTP `502/503/504`.

JWKS LKG ограничен двумя минутами без продления на повторной ошибке. Signature,
rollback, conflicting revision и expiry немедленно fail closed.

## HTTP lifecycle управляемых конфигураций (#1045)

Источник требований: #1018, #1019, #1022 и корректирующие #1045/#1046.
Проверенная browser session задаёт actor и organization; query/body refs
служат только локаторами. Generated controlplaneclient выбирает exact RPC
и зарегистрированный authority operation. Owner проверяет resource eligibility
до OCC/idempotency; gateway не принимает managedBy/source/actor от клиента.

| HTTP базовый путь /api/v1/ | POST /drafts | POST /{configurationRef}/revisions/{revisionRef}/validation | POST .../publication | POST .../consumer-bindings |
| --- | --- | --- | --- | --- |
| `prompt-template-configurations` | `CreatePromptTemplateDraft` | `ValidatePromptTemplateDraft` | `PublishPromptTemplateDraft` | `RebindPromptTemplateConsumers` |
| `role-image-configurations` | `CreateRoleImageRevisionDraft` | `ValidateRoleImageRevisionDraft` | `PublishRoleImageRevisionDraft` | `RebindRoleImageConsumers` |
| `integration-definition-configurations` | `CreateIntegrationDefinitionDraft` | `ValidateIntegrationDefinitionDraft` | `PublishIntegrationDefinitionDraft` | `RebindIntegrationDefinitionConsumers` |
| `system-stt-configurations` | `CreateSystemSTTConfigurationDraft` | `ValidateSystemSTTConfigurationDraft` | `PublishSystemSTTConfigurationDraft` | `RebindSystemSTTConsumers` |

В каждой строке draft создаёт серверную ревизию DRAFT; validation возвращает
VALID/INVALID с диагностикой; publish фиксирует PUBLISHED; rebind меняет
только явно выбранные bindings после проверки impact digest и версий
потребителей. Existing configuration требует If-Match, все mutations требуют
Idempotency-Key и CSRF. Configuration/ref/version назначает control-plane.
Состояние и idempotency receipt сохраняет owner transaction, gateway не
публикует события; потребитель результата здесь PWA, runtime читает точную
закреплённую ревизию своим защищённым read path.

| Дополнительный HTTP путь | RPC | Результат |
| --- | --- | --- |
| GET /managed-configurations/{ref}/revisions | ListManagedConfigurationHistory | bounded items, configuration, total и nextPageToken |
| GET /managed-configurations/{ref}/revisions/{revisionRef}/impact | GetManagedConfigurationImpact | exact consumer bindings, target revision и digest |
| POST /managed-configurations/{ref}/detachment | DetachGitManagedConfiguration | UI source ownership без выдуманной новой ревизии |
| POST /managed-configurations/{ref}/copies | CopyGitManagedConfiguration | отдельный server-owned ref и DRAFT |
| GET /system-stt-configuration | GetSystemSTTConfiguration | безопасная конфигурация и provider blockers; НЕ разрешение пользователя на STT |

Отказы owner сохраняют Problem mapping: InvalidArgument → 400,
PermissionDenied → 403, NotFound → 404, Aborted/OCC → 412,
FailedPrecondition → 409, Unavailable → 503. Неизвестный/повреждённый
producer response закрыто отклоняется. Source content и name не проходят
общую строковую enum/i18n нормализацию, иначе редактор потеряет исходный текст.

Доказательство mapping: TestManagedConfigurationRoutesCallExactTypedRPC
проверяет все перечисленные маршруты, точные RPC, idempotency/OCC и pagination.
Дополнительные тесты проверяют сохранение source, отсутствие caller authority,
невалидные revisions, owner denial и duplicate consumers.

Выборочное переключение потребителей environment/secret revisions и полный
SkillBundle/MemoryRecord lifecycle зависят от завершения #1046. Этот раздел
не заявляет готовность всего #1045 до подключения этих producer contracts.

## Черновики окружений (#1045, #1046)

| HTTP /api/v1/ | Внутренний RPC | Авторитетный результат |
| --- | --- | --- |
| POST projects/{projectRef}/runtime-environment-drafts | CreateRuntimeEnvironmentDraft | Создание отдельного DRAFT, без публикации |
| GET runtime-environment-drafts/{draftRef} | GetRuntimeEnvironmentDraft | Сохранённая спецификация и version |
| PUT runtime-environment-drafts/{draftRef} | SaveRuntimeEnvironmentDraft | Сохранение, сброс предыдущей валидации |
| POST runtime-environment-drafts/{draftRef}/validation | ValidateRuntimeEnvironmentDraft | VALID/digest либо INVALID/diagnostics |
| POST runtime-environment-drafts/{draftRef}/publication | PublishRuntimeEnvironmentDraft | PUBLISHED и publishedEnvironmentRef |
| DELETE runtime-environment-drafts/{draftRef} | DiscardRuntimeEnvironmentDraft | DISCARDED, опубликованное окружение не меняется |

Actor/organization берутся из проверенной browser authority. При создании
route project лишь сужает полномочия; при чтении/изменении владелец разрешает
проект через draftRef и проверяет `project.manage`. Payload не назначает owner.
Создание черновика существующего окружения требует пары environmentRef и
expectedEnvironmentVersion. Последующие команды требуют If-Match версии
черновика и Idempotency-Key; ETag ответа относится к этому же draft.

Сохранение допускает незавершённые имя/образ и не запускает публикацию.
Валидация и публикация выполняются отдельными owner-командами. Control-plane
атомарно проверяет свежесть зависимостей, VALID/digest, OCC окружения и
сохраняет публикацию; её событие и потребители принадлежат тому же владельцу.
Черновые команды не создают исполняемую runtime revision; их авторитетный
read path — GET draft. Ответ публикации возвращает ссылку, по которой PWA
читает опубликованное окружение, а не выдаёт локальный draft за публикацию.

Свободный текст, значения переменных и команды инструментов переносятся
типизированным caster без общей строковой i18n/enum нормализации. Secret
bindings содержат только ссылки. Все ответы no-store, массивы всегда `[]`.
Тесты проверяют шесть точных RPC, source round-trip, policy enums, OCC,
подстановку projectRef, отказ без версии и owner 403/404/412.

## Общие каталоги и виртуальные файлы (#1045)

| HTTP GET /api/v1/ | RPC | Результат для PWA |
| --- | --- | --- |
| agents | ListAgents | ИИ-сотрудники доступных проектов |
| workflows | ListWorkflows | Процессы доступных проектов |
| schedules | ListSchedules | Автоматизации доступных проектов |
| runtime-environments | ListRuntimeEnvironmentSets | Безопасные описания окружений |
| runtime-secrets | ListRuntimeSecrets | Метаданные без значений секретов |
| project-memberships | ListProjectMemberships | Участники доступных проектов, поиск и cursor |
| managed-configurations | ListManagedConfigurations | Компактные метаданные конфигураций и текущих ревизий |
| vfs/nodes | ListVFSNodes | Типизированные элементы виртуальной папки |
| vfs/search | SearchVFS | Серверный поиск разрешённых виртуальных ресурсов |

Источник actor/organization тот же проверенный browser context. Optional
projectRef лишь сужает owner query; отсутствие фильтра не даёт доступа к чужим
проектам. Одна HTTP-операция вызывает один RPC, без обхода проектов через fanout.
Control-plane разрешает eligibility, lifecycle и scan state; путь VFS не
используется как authority или ключ физического хранилища. Чтения не создают
события или mutable state, ответ и cursor являются авторитетным read path.

Каталог конфигураций дополнительно фильтруется по закрытому kind. Он не
передаёт source content каждой ревизии: полный текст остаётся в существующем
защищённом history read path. Компактная текущая ревизия сохраняет точные
ref/version/state/digest, а не подменяет отсутствующий текст пустой строкой.
Проектный `/projects/{projectRef}/members` также принимает query и pagination.
Глобальный membership сохраняет producer projectRef для группировки; у
участника платформы этого поля нет. VFS также передаёт типы AUTOMATION,
ENVIRONMENT и AVATAR без подмены их обычным файлом.

Query, pageSize и pageToken ограничены до RPC, включая защиту от переполнения
при преобразовании int в int32. Names/paths VFS сохраняются дословно, enum
переводится только из закрытого реестра kind. Пустые списки представлены [];
secret metadata всегда no-store. Unknown kind и повреждённый producer response
отклоняются с 502. Глобальная выборка и bounded SQL pagination владельца
дорабатываются в #1046; HTTP mapping не является доказательством этой части.

Проверки: TestOrganizationCatalogsForwardFiltersAndCursorWithoutProjectFanout,
TestOrganizationCatalogRejectsInvalidBoundsBeforeRPC,
TestOrganizationCatalogPropagatesAuthoritativeDenial,
TestProjectMembershipsForwardSearchAndPagination,
TestManagedCatalogPreservesSummaryAndFilters,
TestManagedCatalogRejectsMalformedInputsAndProducer,
TestVFSRoutesPreserveTypedSourceAndPagination,
TestVFSRejectsMalformedPathAndUnknownProducerKind.

## Контракты и проверка

### Доступность голосового ввода (#1045, #1020)

Источник требования: `MVP-UI-55`..`MVP-UI-60`. Авторитетный actor и организация
берутся из browser session/OIDC, а не из multipart или выбранного проекта.
`POST /api/v1/speech/transcriptions` и совместимый проектный маршрут используют
одну `platform.stt.transcribe` operation. Policy revision 45 выдаёт ей
organization-scoped proof; проект не подставляется для обхода отсутствующей
области. CSRF/Origin, organization+subject rate limit и concurrency admission
выполняет общая browser boundary до handler.

`GET /bootstrap` и результат onboarding содержат `speechTranscription`.
Control-plane сначала вычисляет eligibility по правам и конфигурации. Только
после положительного решения gateway вызывает `Transcribe.availability_check`
под свежим user-bound authority: STT проверяет policy, credential и provider
путь без audio и billable transcription. Локальная readiness не заменяет эту
проверку. Ответ ограничен пятью секундами, не кэшируется между пользователями
и даёт `available=true` только при `READY` и действующем `validUntil` не дальше
30 секунд с допуском одной секунды на часы. PWA обновляет этот снимок до expiry;
сама транскрипция всегда заново проверяет право и конфигурацию. Отказ STT не
превращает bootstrap всего приложения в ошибку.

Multipart принимает MP3/MPGA, WAV, FLAC, WebM, Ogg и MP4/M4A с закрытыми codec
parameters. Content-Length и заявленный размер проверяются до RPC; chunks,
digest и единственная part сверяются перед commit. Реальный контейнер и
длительность проверяет STT decoder. Каждый выход из handler отменяет stream;
автоматических повторов billable вызова нет. Audio/transcript не пишутся в
логи или audit; gateway возвращает только текст и безопасный receipt, без
actor/tenant/provider-account identifiers. Событий и устойчивой записи
транскрипции нет, единственный результат возвращается в текущий запрос.

Локальные тесты: `TestSpeechAvailabilityUsesProtectedStreamWithoutAudio`,
`TestSpeechAvailabilityFailsClosedWithoutBreakingBootstrap`,
`TestOrganizationSpeechSupportsBrowserFormatsAndCancelsStream`,
`TestSpeechRejectsUnsupportedFormatsAndMalformedLengthBeforeRPC`.
Полный STT provider/deploy path завершается в #1020, #1029 и #1046, PWA в
#1022; реальные русскоязычные provider и browser smoke до staging не выполнены.

- OpenAPI: `contracts/openapi/control-api-gateway/v1/openapi.yaml`;
- WebSocket: `contracts/asyncapi/control-api-gateway/v1/asyncapi.yaml`;
- deploy: `deploy/k8s/base/control-api-gateway`.

Подтверждаемое восстановление зависшего удаления проекта (#1818):
GET/POST `/api/v1/projects/{projectRef}/purge-recovery` сохраняют organization
authority даже после удаления проекта. Preview содержит recovery ETag; POST
требует отдельного согласия, exact digest, OCC, idempotency и CSRF. HTTP202
не подтверждает физическое удаление байтов. Полная матрица и ручная проверка —
[`OPS-PROJECT-PURGE-RECOVERY-API-1818`](../../../docs/operations/project-purge-recovery-api-1818.md).

Проверенная документация внешних библиотек: gRPC-Go client streaming/flow
control/context cancellation и oidc-client-ts session/events. Через Context7
`/oapi-codegen/oapi-codegen` проверена stdhttp generation: generated handler
не заменяет валидацию ограничений query/request на границе.
Дополнительно Context7 `/grpc/grpc-go`: `SendMsg` может возвращать EOF вместо
server status, поэтому STT handler читает окончательный статус через
`CloseAndRecv`; отмена контекста завершает незакрытый streaming RPC.

```bash
cd services/external/control-api-gateway
GOWORK=off go test ./...
```
