---
id: GO-DOC-003
title: Наблюдаемость Go-сервисов
type: guide
status: approved
owner: developer
version: 1.1.15
updated: 2026-12-23
---

# Наблюдаемость Go-сервисов

`GO-DOC-003` задает единый контракт логов, метрик, traces и Sentry для
внутренних сервисов, gateway и фоновых задач. Доменная эксплуатационная модель
остается в `OPS-DOC-001`, а этот документ определяет способ реализации.

## Граница ошибок и логи

Общая readiness владельца состояния не зависит от downstream worker, которому
этот же владелец нужен для startup/authority. Иначе удаление Service endpoint
создаёт цикл отказа. Health фонового пути и допустимость его результата остаются
отдельными: transport failure не создаёт observation, пустой claim не доказывает
готовность capability. Собственные инфраструктурные проверки остаются закрытыми.

Проверка readiness, которая создаёт временные файлы в рабочем томе,
согласует собственные scan/write/cleanup с другими служебными проверками,
публикацией результата и очисткой того же тома. Если операции выполняются
разными процессами, одного mutex недостаточно. Ожидание согласования
ограничивается caller context и отдельным бюджетом; crash освобождает
блокировку. Нельзя устранять гонку исключением пользовательских путей из
security/quota обхода или безусловным игнорированием filesystem ошибок.

- Ошибка логируется ровно один раз на transport boundary: HTTP error
  middleware, gRPC error/recovery interceptor, entry point job или fan-in
  параллельной операции.
- Domain service, repository и client возвращают ошибку с осмысленным `%w`,
  но не логируют ее.
- `InvalidArgument`, `Unauthenticated`, `PermissionDenied`, `NotFound`,
  `AlreadyExists`, `FailedPrecondition` и `Canceled` не являются server error.
- `Internal`, `Unavailable`, `Unknown`, `DataLoss` и panic записываются с
  `method`, `code`, проверенным `correlation_id`, а при наличии span — с
  `trace_id` и `span_id`.
- Классификация ожидаемых и неожиданных кодов задается одним переиспользуемым
  предикатом. Interceptor, logger и Sentry observer не поддерживают
  независимые неполные списки кодов.
- Controlled degradation логируется только в месте принятия fallback-решения и
  не повторяется на верхней границе.
- Runtime log messages, attribute keys и тексты ошибок — на английском.

### Как объяснить причину отказа

В момент решения о повторе, деградации или завершении передайте исходный
`err` в `errorclass.Cause`. Укажите действие и этап. Добавьте доступные
длительность, номер попытки, код зависимости, результат и следующее действие.
Для фоновой работы с контекстом используйте `WarnContext` или `ErrorContext`.
Сохраняйте более точные предметные поля, если они уже объясняют причину.

```go
logger.WarnContext(ctx, "workspace commit failed",
    "stage", "sync", "attempt", attempt,
    "duration_ms", time.Since(start).Milliseconds(),
    errorclass.Cause(err))
```

Например, при заполнении диска в Linux оператор увидит `stage=sync`,
`cause.errno=28` и `cause.error="no space left on device"`. Если
`cause.class=unknown`, добавьте распознавание конкретного типа или
проверенное описание операции в месте возникновения ошибки. Проверьте
на синтетической ошибке наличие причины, кода и сохранность цепочки.
Сверяйте конечный результат отдельно от успешной доставки уведомления.

Внутри сервиса используйте `fmt.Errorf("...: %w", err)`, если допускается
составной текст. Когда наружу можно вернуть только фиксированное описание,
используйте `errorclass.Wrap("read workspace manifest", err)`. Не передавайте
в описание поля запроса и произвольный текст SDK. Учитывайте, что обёртка
сохраняет доступ к причине через `errors.Is/As`, в том числе для решений
о повторах и для экспортёров, обходящих всю цепочку. Не переносите в метки
метрик идентификаторы, типы ошибок и диагностические строки.

Логи и error reporting не содержат request/response body, gRPC metadata, SQL,
Redis command arguments, DSN, token, cookie, телефон, email, внешний subject и
иные персональные данные.

Если публичный mapping сворачивает несколько причин в один HTTP503, native
owner до свёртки сохраняет закрытый класс, а transport — точный этап. Диагностика
не меняет исходный sentinel, retry или authority. Один фактический ответ получает
одну запись с тем же назначенным сервером correlation и существующим trace;
исходный SDK error не сериализуется. Успешное восстановление неизвестного ACK
по exact readback не переименовывается в отказ. Непокрытая причина остаётся
unknown; наличие лога не доказывает исправление доступности.
Пример и карта: [#1905](../operations/api-availability-diagnostic-1905.md).

CLI boundary не сериализует цепочку ошибок через `%v`/`Error()`, даже если
наружный domain error обычно имеет безопасный текст: иной startup path может
вернуть driver error с секретами. Для диагностики отказа достаточно закрытой
typed stage, нормализованного domain kind и error class; SQLSTATE выводится
только по явному allowlist. Joined timeout/cancel фиксируется отдельно от
первичного отказа, чтобы окончание retry budget не скрывало PostgreSQL или
domain rejection. Sentinel tests включают вложенные ошибки и неизвестные поля.

Service startup также сохраняет typed connection cause приватно и выводит
только закрытый класс и этап из полного реестра прежних фиксированных причин.
Неизвестные ошибки не разбираются через `Error()`. Начальный PostgreSQL ping
имеет отдельный ограниченный бюджет внутри общего startup deadline; cancel
до/во время/после ping закрывает отвергнутый pool и не допускает дальнейший
startup. Проверка не добавляет retry SQL, сетевые разрешения или credentials.
Typed PostgreSQL/TLS policy принадлежит сервису; CLI и service используют один
его classifier, а SDK-neutral `Postgres/Network` mappings — общий `errorclass`.

Сохранение причины распространяется и на `AfterConnect`/проверку capability:
замена ошибки `SET ROLE` либо чтения identity общим `errors.New` уничтожает
SQLSTATE ещё до внешнего classifier. Repository сохраняет исходную ошибку
через безопасный domain wrapper; `Error()` возвращает только фиксированный
текст, `Unwrap()` доступен локальной диагностике. Это не даёт права на retry.
Отсутствующая типизированная причина остаётся `unknown`; этап чтения private
файла не оправдывает вывод его пути или обход `securefile`.

Для control-plane [#1862](https://github.com/codex-k8s/kodex/issues/1862) задаёт
закрытую диагностику, а [#1866](https://github.com/codex-k8s/kodex/issues/1866) —
узкую устойчивость initial connectivity: process lifecycle → прежняя
config/TLS/pool preparation → ping не дольше10секунд → прежний startup.
Только типизированный класс `connection_refused` допускает следующий ping
того же pool после отменяемой паузы1секунда. Все probes и паузы используют
исходный `StartupTimeout` context `Run`; общий deadline не перезапускается и
не увеличивается. Иной класс, включая auth/TLS/config/DNS/reset/timeout,
терминален; текст ошибки не разрешает retry. Fail/cancel закрывает только созданный pool и
возвращается до storage/worker initialization; success передаёт pool владельцу
`Run`, который закрывает его после worker join. Общий startup budget и порядок
эффектов не меняются. Новый domain event не создаётся: авторитетный read path —
закрытая process diagnostic и Kubernetes container terminal/Ready metadata.
Исходная причина прошлых restart остаётся UNKNOWN без нового наблюдения.

| Исход initial connectivity | Pool и продолжение | Диагностика |
| --- | --- | --- |
| Refused при активном budget | Тот же pool, пауза и следующий ping; SQL/bootstrap/workers не запускаются | Typed cause остаётся приватной |
| Refused → success | Один pool передаётся `Run`; прежний startup продолжается однократно | Нет ложного terminal failure |
| Другой отказ, в том числе после refused | Pool закрывается один раз; дальнейших probes/effects нет | Текущий terminal stage/class, без masking прежним refused |
| Deadline/cancel до ping | Следующего probe нет; отвергнутый pool закрывается | `errors.Is` сохраняет context outcome |
| Deadline/cancel во время probe/паузы после refused | Pool закрывается один раз; следующий ping и effects запрещены | Первичный refused отдельно от `wait_status=deadline|canceled`; оба private causes доступны `errors.Is` |

Service-owned policy не импортирует migration wait-loop: email CLI допускает
более широкий набор transient classes и владеет другим apply lifecycle.
`serviceruntime.IdleBackoff` управляет паузами idle workers и не является
startup barrier. Здесь используются существующие service typed classifier и
общие `Postgres/Network`; новый универсальный retry framework не вводится.

При отказе продления lease keeper, tracker и drain записывают закрытое
наблюдение исходного RPC и request/parent context до собственного cleanup
cancel. Точные trusted claim/execution pins различаются явно; отсутствующие
координаты не выдумываются. Такой лог не доказывает отзыв lease или owner commit
и не разрешает повтор, увеличение срока или продолжение исполнения.

Диагноз отказа исполнения не выводится из произвольного Kubernetes message.
Текущий typed Pod reason и известный container termination допускаются лишь
после exact managed metadata / execution tuple проверки; наблюдённый UID одного
GET не заменяет историческую привязку либо owner lease/fence/generation.
Mutable Pod не меняет callback intent: mapping допускается только по уже
проверенному immutable diagnostic до единственной serialization, сохраняя
usage/artifacts/archive и байты retry. Late postcommit probe остаётся закрытой
операторской диагностикой, без изменения принятого результата.
Матрица и ограничения: [#1856](../operations/runtime-memory-failure.md).

## Общая библиотека

Composition root читает shared telemetry env через `RuntimeConfigFromEnv`.
Ручная неполная копия `RuntimeConfig` не должна терять `Disabled`, Sentry pins
или sampler; сервисный Config не дублирует required shared env, иначе disabled
профиль ошибочно требует отсутствующие exporters. Prometheus при отключении
exporters остаётся рабочим; enabled-профиль сохраняет все проверки TLS/DSN.

Переиспользуемый код находится в `libs/go/observability`:

- отдельный Prometheus registry с меткой `service`;
- Go/process/build collectors;
- gRPC и HTTP middleware;
- collectors состояния pgxpool и go-redis pool;
- OTLP/gRPC tracer provider и W3C `tracecontext`/`baggage`;
- готовая инструментация `otelgrpc`, `otelpgx` и `redisotel`;
- `slog` handler с trace identifiers;
- Sentry observer для `libs/go/grpcserver`.

Сервисный пакет `internal/observability/metrics` содержит только бизнесовые
метрики и закрытые локальные технические события, которые нельзя обобщить.

HTTP-обёртки сохраняют `Unwrap` и ошибку `FlushError`: реализация одного
`Flush()` не должна превращать неудачный native flush в успешный результат
`ResponseController`. При выдаче данных с конечным owner disclosure deadline
handler устанавливает native write deadline до private bytes и сохраняет его
до завершения flush. Более короткий срок запроса и отмена также ограничивают
запись; cancel callback завершается до возврата handler. Отсутствие поддержки
deadline закрыто отклоняется. После ошибки начатый ответ прерывается, а не
дополняется вторым JSON; очистка deadline до flush запрещена. Уже переданные
transport байты нельзя отозвать, успешная запись не является receipt доставки.
Регрессия с настоящим TLS: #2145.

## Метрики

В потоковом адаптере отметка завершения сообщения не заменяет получение его
измерений. Upstream может сериализовать ранее поставленное в очередь событие
после изменения исходного объекта. Наблюдатель согласует terminal и usage по
точному сообщению, дедуплицирует повторные части в ограниченном окне и дожидается
измерений финального сообщения до закрытия потока. История целиком в памяти не
накапливается; неопределённый исход не превращается в успешное завершение.
Регрессия закреплённого OpenCode: [#2108](../operations/opencode-native-sessions-2108.md).

Обязательные технические семейства:

- Go runtime: heap, GC, goroutines, scheduler;
- process: CPU, resident memory, file descriptors, start time;
- gRPC/HTTP: request rate, code, duration histogram, in-flight;
- PostgreSQL: acquired/idle/total/max/constructing, acquire count/duration,
  waits/cancel, created/destroyed connections;
- Redis: total/idle/pending, hit/miss/wait/timeout, stale/unusable connections.

Разрешены только labels из закрытых множеств: `service`, зарегистрированный
`method`/`route`, canonical `code`, `pool`, `role`, `capability`, `operation`,
`outcome`. Идентификаторы пользователей, организаций, запросов, correlation,
trace, SQL и URL labels запрещены.

HTTP method нормализуется закрытым allowlist стандартных методов. Любое
расширение или произвольный method token отображается в одно значение `OTHER`;
сырой `request.Method` не передается в metric vector. Аналогично неизвестные
route, operation, provider status и outcome отображаются в заранее объявленное
fallback-значение, а не создают новую серию.

Streaming server metrics и trace охватывают весь RPC от входа в общую цепочку,
включая auth, malformed request, admission и отказ до первого сообщения.
In-flight gauge увеличивается до этих проверок и гарантированно уменьшается при
любом исходе. Correlation назначается сервером один раз на stream, доступен
error boundary и success path, но никогда не используется как metric label.

Бизнесовые метрики описывают устойчивые outcomes утвержденных доменных
сценариев и transactional outbox, а не произвольные идентификаторы.

Если use case возвращает частичный результат вместе с ошибкой, уже совершенные
внешние действия и устойчивые изменения состояния учитываются в метриках до
регистрации error outcome цикла. Например, принятые провайдером сообщения и
выполненные expiration не исчезают из счетчиков из-за последующей ошибки
получения следующего элемента. Частичный результат не превращает цикл в
успешный: метрики действий и outcome цикла изменяются независимо.

Этот инвариант действует на всей цепочке возврата: adapter не заменяет
измеренный частичный результат пустым при последующей ошибке credential
refresh, захвата архива, cleanup либо доставки callback. Ошибочный transport
envelope переносит только ранее проверенные измерения и безопасные факты;
он не подтверждает итог исполнения или внешний effect. Terminal delivery
использует самостоятельный ограниченный бюджет и неизменный payload при
повторе. Grace периода Pod должно хватать на последовательные обязательные
остановку provider, credential callback, terminal delivery и cleanup.

## Traces

- Экспорт выполняется по OTLP/gRPC; Jaeger является backend, а не импортом в
  бизнес-код.
- `service.name`, `service.version` и `deployment.environment.name`
  обязательны.
- Входящий W3C context продолжается; sampling — `ParentBased` с
  настраиваемым ratio.
- gRPC spans создаются стандартным `otelgrpc` stats handler.
- pgx использует `otelpgx` без SQL statement, query parameters и connection
  details.
- Redis использует `redisotel` с выключенным `db.statement`.
- Shutdown обязан дождаться batch exporter в собственном ограниченном бюджете.
- Недоступный collector не меняет бизнесовый ответ, но ошибка экспорта видна в
  диагностике SDK.

## Sentry

Sentry используется только для неожиданных ошибок и panic:

- DSN хранится в Kubernetes Secret с encryption at rest и exact RBAC;
- client создается без глобального Hub и без default PII;
- event содержит synthetic exception, method/code/correlation/trace tags;
- request, metadata, исходная ошибка и значение panic не отправляются;
- expected domain/client errors не создают event;
- shutdown вызывает bounded flush с собственным контекстом, независимым от
  tracing shutdown и других cleanup-операций.

Sentry performance tracing не включается: распределенные traces принадлежат
OpenTelemetry.

## Сетевой путь telemetry

Включенная интеграция имеет реальный ограниченный сетевой путь. Наличие DSN,
OTLP endpoint или созданного SDK client при блокирующей `NetworkPolicy` не
считается работающей наблюдаемостью.

- Внутренний OTLP exporter обращается к exact namespace/service/port.
- Внешний Sentry либо другой SaaS использует allowlisted egress proxy, если
  устойчивый exact destination нельзя выразить `NetworkPolicy`.
- Application policy разрешает только app→proxy; proxy разрешает только
  утвержденные hostname/port и запрещает private, loopback, link-local и
  cluster destinations.
- `HTTPS_PROXY` и `NO_PROXY` не направляют внутренние service calls наружу.
- Открытый outbound HTTPS/443 для всего pod не является допустимой заменой.

Недоступность необязательного exporter не меняет бизнесовый ответ, но не
скрывается: состояние exporter/proxy отражается bounded metric, alert и
диагностикой без DSN, URL path, payload или credential. Если telemetry
dependency объявлена обязательной конкретным эксплуатационным профилем, она
входит в startup/readiness с bounded timeout.

## Composition root

Порядок подключения:

1. проверить типизированную конфигурацию;
2. создать registry, Sentry и tracer provider;
3. установить tracing в pgx config до создания pool;
4. инструментировать Redis client до первого запроса;
5. зарегистрировать pool collectors и бизнесовые metrics;
6. подключить gRPC stats handler и цепочку
   `technical metrics -> correlation -> business metrics -> recovery -> error`;
7. обернуть технический HTTP mux общим middleware;
8. при shutdown остановить servers, отменить и дождаться workers, затем
   выполнить flush traces и Sentry с независимыми bounded contexts.

Созданный `Runtime.Logger` передаётся явно всем runtime-путям этого
deployable. Наличие telemetry runtime не устанавливает глобальный `slog`
logger: вызов package-level logger не доказывает JSON/trace контракт.
Адресный тест использует настоящий shared logger, проверяет безопасные
поля и trace identifiers без подмены глобального logger.

Composition root принимает два явно различимых контекста по `GO-DOC-001`:

- `lifecycleCtx` отменяется сигналом процесса и управляет startup, серверами и
  workers;
- `backgroundCtx` создается один раз в `main` и используется только как
  родитель для bounded shutdown/flush contexts.

Tracing shutdown и Sentry flush не используют уже отмененный `lifecycleCtx`.
Каждая операция получает отдельный context и собственный deadline от
`backgroundCtx`; один context нельзя последовательно переиспользовать между
ними. `libs/go/observability` и сервисные пакеты не создают
`context.Background()` и не скрывают управление жизненным циклом: контекст
передает вызывающий composition root.

## Dashboards и алерты

Четыре общих dashboard устанавливаются один раз из
`deploy/k8s/base/observability` и имеют переменную `service`:

1. Go runtime/process;
2. HTTP/gRPC;
3. PostgreSQL;
4. Redis.

Сервис не копирует эти ConfigMap в собственный overlay. Его отдельный dashboard
принадлежит бизнесовому домену и располагается рядом с манифестами сервиса.
ConfigMap dashboard имеет label `grafana_dashboard=1`; Grafana sidecar читает
такие ConfigMap во всех namespace.

Матрица размещения:

| Артефакт                                                           | Каноническое место                                         | Владение                 |
| ------------------------------------------------------------------ | ---------------------------------------------------------- | ------------------------ |
| Registry, runtime/transport/pool metrics, tracing и Sentry runtime | `libs/go/observability`                                    | общий Go-код             |
| Общие gRPC error/recovery interceptors                             | `libs/go/grpcserver`                                       | общий Go-код             |
| Бизнесовые метрики и bounded outcomes                              | `services/<zone>/<service>/internal/observability/metrics` | один сервис              |
| Четыре технических dashboard с селектором `service`                | `deploy/k8s/base/observability/dashboards`                 | один экземпляр на контур |
| Бизнесовый dashboard                                               | `deploy/k8s/base/<service>/dashboards`                     | один сервис              |
| `ServiceMonitor` и правила alerts с service thresholds/runbook     | `deploy/k8s/base/<service>`                                | один сервис              |

Общий dashboard не импортируется как ресурс service kustomization. Общий
observability overlay применяется bootstrap-процессом один раз, а service
overlay независимо поставляет сервисные monitor, alerts и бизнесовый
dashboard. Dashboard UID глобально уникален: копия общего UID в другом
namespace также считается ошибкой.

Минимальные alerts покрывают server error rate, p99 latency, насыщение и
отмены PostgreSQL pool, Redis timeouts и критичные бизнесовые outcomes. Каждый
alert содержит severity и абсолютный HTTPS URL доступного runbook. Относительный
путь репозитория не является рабочей ссылкой для Alertmanager или Grafana.
`runbook_url` каждого правила обязан быть абсолютным HTTPS URL.

Принадлежащий deployable dashboard не ограничивается транспортом. Для
применимых зависимостей и сценариев он показывает:

- частоту запросов, ошибки, latency/in-flight и startup/readiness;
- Go heap, goroutines, GC/scheduler, CPU и process limits;
- каждый именованный runtime/relay PostgreSQL pool и Redis pool;
- outbox/inbox claimed, published/processed, retry, terminal/dead-letter,
  ordering blockage и repair outcome;
- защищённый жизненный цикл: queued/claimed/running/waiting-owner/continuation,
  expiry lease, grants/claims и конечные исходы;
- критичные доменные изменения и счётчики частичных эффектов независимо от
  итогового исхода цикла.

Каждый запрос панели использует только закрытые labels из этого документа.
Произвольный resource ID, event name, route, status, ответ provider или текст
ошибки не добавляется ради детализации. Alert для terminal/blocked path
ссылается на точный абсолютный HTTPS runbook, который содержит авторитетные
read/repair и запрет ручного изменения состояния.

## Проверки

Профиль определяется `GOV-DOC-003`. До staging проверяются закрытая
кардинальность labels, отсутствие PII, полный unexpected-code predicate,
независимый shutdown exporters, render dashboards/alerts и доступность
абсолютных HTTPS `runbook_url`.

## Проверенная документация библиотек

На 2026-07-25 через Context7 проверены:

- Sentry Go SDK: отдельный client/Hub, capture и bounded flush;
- OpenTelemetry Go/contrib: OTLP exporter, resource, propagation,
  `otelgrpc.NewServerHandler`;
- Prometheus `client_golang`: custom registry, Go/process/build collectors,
  `promhttp.HandlerFor` и `InstrumentMetricHandler`.

Используемые версии закрепляются в `libs/go/observability/go.mod`.

Связанные документы: `GO-DOC-001`, `GUIDE-DOC-003`, `INFRA-DOC-001`.

Отказ init до запуска модели имеет отдельную закрытую stage/reason, а не
предполагаемую provider cause. Bounded termination record проверяется по текущему
owned Pod и immutable execution tuple; stale/malformed/missing запись даёт
UNKNOWN, без parsing raw stderr. Причина сохраняется existing owner failure
summary до normal cleanup, а private UID/tuple остаются safe log metadata после
owner ACK. Локальный record и лог не подменяют durable owner commit. Смена Pod
не наследует grace прежнего UID; диагностика не расширяет lease/retry либо
полномочия. Пример: [#1941](../operations/runtime-initialization-failure.md).

## Измерения фактических model requests

Каждый вариант закрытого объединения событий проверяется и обрабатывается
явно на всём пути producer/broker/callback. Добавление progress или measurement
не разрешает трактовать оставшуюся ветку как tool call и разыменовывать пустой
указатель. Проверка framed transport включает новые варианты, смешанную нагрузку
и неизвестную фазу; наблюдение не заменяет terminal result.

Native step, бизнес-ход и HTTP attempt являются разными единицами. TTFT
измеряется от actual send до первого содержательного streaming delta, а не
по времени SSE-события agent runtime. HTTP retries получают отдельные receipts;
summary/обычный/auxiliary вызов классифицируется в доверенном adapter. Private
classification metadata удаляется до upstream и не становится authority.

Доставка measurement использует exact owner lease и immutable receipt. Перед
повторной выдачей receipt проверяются текущие authority, fence, deadline и
terminal state. Callback не меняет фазу исполнения. Для длинных сессий нельзя
сканировать всю историю на каждом шаге; indexed semantic receipt и bounded
stream processing сохраняют постоянный локальный working set.

Post-commit Prometheus counters не являются durable billing: crash или потеря
COMMIT acknowledgement может оставить пропуск. Авторитетный источник —
сохранённое owner event с защищённым read path. Неизвестные usage/TTFT/cost не
заменяются нулём, cache-read/cache-write/reasoning не прибавляются повторно к
input/output. Provider accounting не доказывает физическую изоляцию кеша.
Все labels берутся из закрытого словаря; prompt, salt, alias и execution IDs
в общие metrics не попадают. Пример: #2108.

Для authority после наблюдения `PING_POOL/connection_refused` действует тот же
узкий профиль initial connectivity, что у control-plane: общий
`serviceruntime.WaitStartupProbe`, probe≤10секунд, отменяемая пауза1секунда,
исходный startup deadline. Сервисный предикат отклоняет PostgreSQL/TLS/parse
ошибки до проверки network refusal; joined credential refusal не становится
разрешением retry. Исторический отказ остаётся в evidence; успешный новый
rollout не переписывает его в PASS.

Readiness adapter различает ошибку `QueryRow.Scan` и успешно прочитанный
отрицательный результат роли/схемы. Сервисный safe domain wrapper сохраняет
прежний sentinel для transport mapping и закрытую причину для `errors.Is/As`;
его `Error` не форматирует SQL/DSN/provider message. Нельзя уничтожать причину
простым `Unavailable`, а затем объявлять любой такой отказ transient.
Начальный connectivity ping и неповторяемая authority/schema assertion имеют
разные этапы диагностики. Пример полного lifecycle и теста настоящей БД:
[email-bridge startup](../operations/email-bridge-1037.md#начальный-postgresql-barrier-при-повторной-установке-2108).
