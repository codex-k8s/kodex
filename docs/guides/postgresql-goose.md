---
id: GO-DOC-002
title: PostgreSQL, именованные SQL-запросы и goose
type: guide
status: approved
owner: developer
version: 1.2.25
updated: 2027-01-02
---

# PostgreSQL, именованные SQL-запросы и goose

`GO-DOC-002` задает единый способ доступа Go-сервисов к PostgreSQL и изменения
схемы.

## Библиотеки и границы

- PostgreSQL adapter использует `pgx/v5` и `pgxpool`, если отдельное
  архитектурное решение не требует другой библиотеки.
- Миграции выполняются `pressly/goose/v3`.
- Домен зависит только от repository port и не импортирует PostgreSQL packages.
- Каждый сервис владеет своими таблицами, миграциями и schema history.
- Прямое чтение таблиц другого сервиса запрещено.

Ошибка PostgreSQL при чтении или блокировке owner-строки не доказывает
отсутствие владения, версии либо допуска. В частности, `FOR UPDATE NOWAIT`
с `55P03` остаётся инфраструктурным отказом с rollback, а не доменным
`Conflict`, который может завершить граф исполнения. `QueryRow.Scan`
отдельно различает `pgx.ErrNoRows`, ошибку запроса и успешно прочитанную
несовместимую строку. Это относится также к выдаче writer, подготовке тома
и переходу поколения restore. Следующий claim заново проверяет authority;
повтор неизвестного COMMIT этим правилом не разрешается. Проверка конкуренции
должна удерживать настоящую строку другой транзакцией, подтверждать отсутствие
terminal events/receipts и успешный допуск после освобождения блокировки.

`SKIP LOCKED` применяется к выбору свободной задачи очереди. Подтверждение или
renewal уже выданной exact attempt использует отдельную блокировку её владельца
с ограниченным ожиданием: пропуск занятой строки не должен разрушать живую
подготовку внешнего ресурса. После ожидания заново проверяются срок, текущий
fence, состояние графа и authority. Истечение бюджета даёт отказ с rollback;
успешный lock сам по себе не разрешает внешний effect. Тест подтверждает
настоящее ожидание через `pg_blocking_pids`, ограничение caller deadline и
сохранение exact tuple после освобождения строки.

При параллельной выдаче заданий SSH и Kubernetes позиция обхода
блокируется отдельно для организации и очереди. Если её уже держит
другая реплика, остальные очереди продолжают работу. Проверка отсутствия
позиции перед вставкой читает снимок таблицы. Пустой результат
`SKIP LOCKED` сам по себе не означает, что строки нет. При пустом
опросе с неизменной позицией не выполняется перезапись. При конфликте
сериализации повторяется вся транзакция выдачи в исходном бюджете
запроса, включая проверку источника и полномочий. Потеря ответа после
фиксации не даёт разрешения повторить действие.

Актуальные API библиотек проверяются через Context7 перед реализацией или
обновлением версий.

Readiness, которой необходимы все права, проверяет каждое отдельно через
`AND has_table_privilege(...)`. Список прав через запятую внутри одного
`has_*_privilege` означает наличие хотя бы одного, а не всех. Отрицательное
условие `NOT has_*_privilege(..., 'A,B')` может намеренно запрещать любое из них;
механическая замена всех списков недопустима. Component-тест отзывает каждое
обязательное право по отдельности и подтверждает отказ, затем восстанавливает
ровно прежний grant и проверяет успешный допуск. Query error и отрицательный
результат assertion не смешиваются в диагностике и не разрешают retry mutation.
Семантика подтверждена [официальной документацией PostgreSQL18](https://www.postgresql.org/docs/18/functions-info.html#FUNCTIONS-INFO-ACCESS-TABLE).

## Структура PostgreSQL adapter

```text
internal/repository/postgres/<capability>/
├── sql/
│   ├── aggregate__create.sql               # -- name: aggregate__create :exec
│   ├── aggregate__get_by_id.sql            # -- name: aggregate__get_by_id :one
│   └── aggregate__list.sql                 # -- name: aggregate__list :many
├── args.go                                 # domain -> pgx.StrictNamedArgs
├── errors.go                               # SQLSTATE/driver error -> domain error
├── queries.go                              # go:embed и загрузка SQL по имени
├── repository.go                           # реализация domain repository port
└── scan.go                                 # pgx row -> domain types
```

`repository.go` координирует запросы и транзакции, но не содержит SQL literals.
`args.go` и `scan.go` не реализуют бизнес-правила: они преобразуют
представления и вызывают доменные constructors.

## Именованные SQL-файлы

Один production query хранится в одном `.sql` файле. Первая содержательная
строка имеет точный вид:

```sql
-- name: membership__list_for_scope :many
SELECT id, actor_id, tenant_id, role, active
FROM resource_memberships
WHERE actor_id = @actor_id
  AND tenant_id = @tenant_id
ORDER BY id;
```

Допустимые operation suffix:

- `:one` - ожидается ровно одна строка;
- `:many` - ожидается список строк;
- `:exec` - результат строк не читается.

Правила имен:

- `<aggregate>__<operation>.sql`;
- имя после `-- name:` совпадает с именем файла без расширения;
- имя уникально в пределах adapter;
- аргументы именованные: `@argument`;
- порядок результата явный, `SELECT *` запрещен;
- порядок списка задается `ORDER BY`, если API обещает стабильный порядок.

`queries.go` явно встраивает каждый production SQL отдельной директивой
`//go:embed sql/<query>.sql` и связывает его с конкретным полем `querySet`.
Загрузчик закрыто падает при пустом теле, несовпадении имени или cardinality.
Загрузчик каталога отклоняет отсутствующий и неизвестный SQL-файл.
Runtime-обход каталога и map по именам запросов не используются.
SQL не собирается конкатенацией пользовательских значений.

## Аргументы и сканирование

- Для аргументов используется `pgx.StrictNamedArgs`, чтобы отсутствующее или
  лишнее имя закрыто отклонялось. Обычный `pgx.NamedArgs` не используется для
  production query: он допускает отсутствующие и игнорирует лишние аргументы.
- SQL-тип входного placeholder соответствует передаваемому Go-типу. Если
  `int64` сравнивается с текстовым полем JSON, параметр вводится как
  `@revision::bigint::text`, а не `@revision::text`: `pgx` выбирает codec по
  parameter OID подготовленного statement и не обязан преобразовывать число
  в Go-строку. Native-проверка исполняет запрос с фактическими typed args;
  успешный DDL либо mock boolean не доказывает правильное кодирование. Путь
  `ExtendedQueryBuilder.Build` и `pgtype.Map` проверен через Context7
  `/jackc/pgx`; локальный consumer использует зафиксированную версию модуля.
- `scan.go` проверяет nullable/required поля и вызывает constructors value
  objects/entities.
- Поврежденное состояние БД не пропускается в домен как частично валидная
  сущность.
- Изменение тела существующей SQL-функции сохраняет её именованные входные
  параметры и выходные столбцы. Если миграция меняет только проверенный фрагмент
  тела, она использует полное `pg_get_functiondef` с проверкой единственности
  замены; сборка сокращённого объявления из одних типов может потерять имена,
  на которые ссылается тело. Readback проверяет сохранённую сигнатуру вместе
  с OID/ACL и новым телом. Ссылки на столбцы проверяются на фактической схеме
  predecessor, а native-применение миграции предшествует проверке сценариев.
- Ошибка `no rows`, conflict, constraint violation и unavailable отображается в
  устойчивую domain error.
- Сырой SQL, аргументы с PII/secrets и полный driver error не возвращаются в
  transport.
- Параметры SQL-функций имеют отдельный префикс `p_` либо используются через
  позиционные ссылки `$1`, `$2` внутри функции. Совпадение имени параметра с
  колонкой присоединённой таблицы запрещено: SQL может выбрать колонку без
  ошибки компиляции. Предикаты eligibility проверяются положительным сценарием
  и отказами при изменении authority и lifecycle, а не только созданием функции.

## Транзакции

Независимые горячие глобальные счётчики не размещаются в одной MVCC строке,
если один из них меняется внутри SERIALIZABLE owner event transaction:
разные колонки не изолируют tuple-level conflict. Durable proof watermark
выделяется отдельным UPDATE-only allocator; отсутствие строки не разрешает
runtime reseed. Перенос выполняется forward migration с сохранением watermark,
остановкой старых issuers и закрытым legacy allocator. Старый image не является
rollback. Полный lifecycle и квалификация: [#2062](../operations/authority-proof-counter-2062.md).

Повторяющиеся разрешение scope и `BeginTx` внутри одного service adapter
допустимо объединять только с сохранением точных server-selected `TxOptions`
у native wrappers. `Serializable`, `RepeatableRead`, `ReadOnly` и отсутствие
access-mode override не взаимозаменяемы: изменение режима может сломать lock
path или snapshot consistency. Helper не выбирает resource permission,
protected command, owner, deadline, rollback либо commit; эти решения остаются
у исходной операции. Scope error передаётся без подмены, ошибка начала
транзакции сохраняет прежнее domain mapping. Частичный результат последующего
reader не превращается в успешный ответ и не отбрасывается общим wrapper,
если native контракт возвращает его вместе с ошибкой.

- Транзакционная граница соответствует одному доменному намерению.
- Уровень изоляции выбирается явно для сценариев, где от него зависит
  корректность.
- Все ошибки `Begin`, query/exec, rows iteration, `Commit` и `Rollback`
  обрабатываются.
- Частичный результат при ошибке не возвращается как успешный.
- Retry serialization/deadlock выполняется ограниченно и только для доказанно
  идемпотентной операции.

Если транзакция сериализует изменения неключевых полей, используйте
`FOR NO KEY UPDATE`. Такой режим сохраняет конфликт с другими writers и
позволяет параллельной транзакции проверить внешний ключ через `FOR KEY SHARE`.
Удаление и изменение ключа продолжают требовать конфликтующую блокировку.

При `READ COMMITTED` ожидание блокировки внутри `UPDATE` не обновляет снимок
остальных таблиц для условия `NOT EXISTS`. Если переход общего агрегата зависит
от отсутствия открытых дочерних объектов, сначала отдельным запросом блокируется
существующая строка общего владельца, затем следующим запросом проверяется
условие. Все конкурирующие writers используют ту же блокировку и согласованный
порядок её захвата; отдельный lock без участия остальных writers недостаточен.
В trigger проверяются фактические правила снимков его SQL statements; перенос
проверки в helper сам по себе не доказывает свежесть. Это правило не переносится
на `REPEATABLE READ`/`SERIALIZABLE` как обещание нового снимка после lock.
Проверка удерживает реальную блокировку другой транзакцией, подтверждает ожидание
через `pg_blocking_pids` и проверяет оба зафиксированных результата. Открытый
соседний Human Gate сохраняет `WAITING_HUMAN`, закрытие последнего снимает только
это ожидание. Основание: [PostgreSQL18](https://www.postgresql.org/docs/18/transaction-iso.html#XACT-READ-COMMITTED);
воспроизводимый сценарий: [#2145](../operations/managed-kubernetes-2145.md#capacity-и-остановка-worker).

Startup bootstrap с несколькими репликами также получает SERIALIZABLE snapshot до
ожидания owner-row lock. Блокировка неизменённой строки не обновляет snapshot:
последующий reconcile изменённой строки может завершиться 40001. Типизированная
SQL/context cause сохраняется приватно сквозь domain mapping; безопасный Error и
process reporter не форматируют payload драйвера. Повтор целого bootstrap допустим
только для доказанного 40001/40P01 после подтверждённого rollback либо известного
server abort. Неизвестный COMMIT/cleanup не повторяется; прежний startup deadline,
cancel и ограниченное число попыток сохраняются. Детерминированная проверка
использует завершённый QueryEnd и actual server Lock wait, а не TraceQueryStart
как доказательство snapshot. Матрица: [#1919](../operations/control-plane-bootstrap-1919.md).

Row lock адресует реальный owner aggregate, а не compatibility view: `FOR SHARE`
на view разворачивается на все её underlying relations, включая nullable side
внешнего JOIN. Сначала сверяются итоговая schema и фактические UPDATE privileges
runtime-роли: PostgreSQL требует UPDATE privilege даже для `FOR SHARE`.
Не выдавать UPDATE на immutable revisions ради чтения. Если canonical writers,
retention и purge защищены HEAD lock, reader удерживает тот же HEAD; exact
revision/content и effective scan остаются immutable reads с прежними ACL.
SQLSTATE классифицируется до безопасного mapping, а diagnostic содержит только
закрытые stage/class, без SQL, параметров, сообщений БД и provider payload.

Чтение, которое удерживает lease через `FOR SHARE` в `REPEATABLE READ`, может
получить `40001` при конкурентном renew между snapshot и захватом блокировки.
Повтор охватывает всю транзакцию после подтверждённого rollback: новый snapshot,
свежие actor/tenant/lease/fence/generation и eligibility checks. Общий request
budget и число попыток ограничены; stale/cancel/expiry/forbidden не повторяются,
частичный результат не выдаётся. Отказ rollback закрыто останавливает повтор.

Авторитетный `SERIALIZABLE` READ с одноразовым download grant и audit может
получить `40001` и при audit INSERT, и при Commit. Driver SQLSTATE распознаётся
до безопасного domain error mapping, без сохранения SQL/аргументов. Повтор
разрешён только после подтверждённого rollback либо известного PostgreSQL
abort и закрытия невыданного object Reader; весь owner path заново проверяет
principal, eligibility, exact revision/content receipt и grant. Неизвестный
commit/network result, отказ доступа или cleanup не повторяются. Сохраняются
исходные exhausted error mappings и ограниченные число/начало повторов.
Reader выдаётся только после commit, с исходным caller context: отмена
временного retry context при возврате не должна прерывать последующий stream.
Disposable concurrency проверяет bytes/digest, один committed grant/audit
на successful READ, отсутствие утечки Reader и отрицательные tenant/pin cases.

Одноразовый допуск, который целиком используется внутри одной команды,
выдаётся и погашается условным `INSERT … SELECT`. Проверка охватывает
организацию, проект, субъекта, права просмотра и скачивания, состояние
файла, версию и точную ревизию. У выдачи и погашения одна отметка времени.
При нуле вставленных строк доступ к содержимому закрыт. Отдельный поиск и
`UPDATE` только что созданного допуска приводили к конфликтам сериализации
даже между читателями разных файлов. Это правило не применяется к допускам,
которые передаются другому потребителю или действуют между транзакциями.

Чтение артефакта допускает до восьми попыток с разбросом задержки
в окне 10–250 мс и общим бюджетом начала повторов 5 секунд. Пределы
повтора изменений не увеличиваются. Задержка ограничена оставшимся бюджетом.
Отмена не запускает следующую попытку. На изолированном PostgreSQL четыре
и восемь независимых предпросмотров должны пройти без взаимных конфликтов.
Проверяются байты, дайджест и ровно один погашенный допуск и одна запись
аудита на результат. Отдельно проверяется обработка `40001` при записи
аудита и фиксации. Подтверждённая отмена транзакции не разрешает повтор
при неизвестном результате фиксации или ошибке закрытия потока.

Для составного proof нескольких database bound native identity внутри каждого
snapshot не заменяет заключительную сверку обоих database OID и SystemID.
Pod/StatefulSet может остаться прежним после DROP/RESTORE одной БД. Финальная
общая read-only epoch-сверка и Pod/owner checks выполняются до выдачи proof и
внутри его исходного deadline; новый read не продлевает прежнее полномочие.

Составной авторитетный snapshot не читается несколькими независимыми
statement через pool. Если aggregate собирается из основной строки и дочерних
коллекций, все части читаются в одной read-only `REPEATABLE READ` transaction
либо одним SQL path с эквивалентной snapshot-семантикой. Иначе конкурентный
commit может смешать version `N` основной записи с version `N+1` дочерней и
превратить корректное состояние в ложную ошибку целостности.

Для `Get`, `BatchGet` и `List` действует одно правило snapshot consistency.
Дорогой eligibility predicate каталога вычисляется один раз для уникального
полного набора его authority-аргументов в том же snapshot, а не заново для
каждой дочерней capability row. Материализация не выносит проверку из
транзакции, не ослабляет count/page/cursor и не превращается в stale cache.
Открытые `Rows` закрываются и проверяются до следующего statement. Commit,
rollback и закрытие получают контекст вызывающего lifecycle; обязательный
rollback после отмены request выполняется через отдельный bounded shutdown
контекст, переданный composition root, без скрытого `context.Background()`.

В selector точного immutable artifact сначала материализуются допустимые
producer/revision/content pins и замкнутая lineage с прежней проверкой уникальности
имени до eligibility. Mutable HEAD блокируется `FOR SHARE ... NOWAIT` внутри этой
границы; выбранная историческая ревизия не обязана совпадать с current revision HEAD. Затем
canonical effective CLEAN и scalar eligibility точных catalog targets вычисляются
для выбранных pins. Соединение независимых полных RUN/AGENT каталогов не должно
повторять AV/ACL для их декартова произведения. Это не кеш полномочий: все проверки
остаются в том же statement/snapshot под HEAD lock; NULL/unknown, неверный frozen
catalog и недоступная ревизия закрыто отклоняются. Regression использует плотную
одноразовую native history, прежний request budget и конфликтующую HEAD-блокировку.

Подготовка типизированного плана не загружает полную UI-проекцию подключения
со всеми дочерними grants, если потребителю нужны только ref, version и
definition pins. Минимальный приватный header читается внутри прежней
авторитетной транзакции с exact owner/tenant boundary; существующие admission,
grant snapshot и повторная authorization перед исполнением сохраняются.
Оптимизация не добавляет кеш полномочий, не меняет блокировки или request
budget. Отсутствие лишнего fan-out проверяется счётчиком query identity в
disposable fixture, без записи SQL, аргументов или секретных результатов.

## Роли подключения и достижимость

- Runtime, migrator, bootstrap/reconciler и read-only diagnostics используют
  разные PostgreSQL roles с минимальными permissions.
- Если bootstrap отзывает `CONNECT` у `PUBLIC`, migration до первого runtime
  запуска явно выдаёт `CONNECT` каждому утверждённому точному `LOGIN`
  principal, включая `CURRENT`, `NEXT`, reconciler и restore controller.
  Членство `NOINHERIT` в capability-role не доказывает возможность открыть
  соединение и не заменяет этот grant.
- Runtime и migration manifests указывают на один фактически существующий
  environment-owned `Service` или exact egress gateway, а не на
  предполагаемый pod selector.
- DSN не определяет сетевую authority самостоятельно: destination дополнительно
  ограничивается `NetworkPolicy`, TLS server name и доверенной CA.
- Ротация credentials сохраняет ограниченный overlap, проверяет новое
  подключение до отзыва прежнего и не выводит DSN или password.
- Ошибки parse, connect и `Ping` отображаются в bounded diagnostics без host,
  user, database и query parameters.

## RLS и идентичность сессии

Область tenant/actor в RLS связывается с неизменяемым `session_user`, точным
LOGIN principal, устойчивыми поколением/состоянием credential и текущей
транзакцией. GUC, установленная вызывающей стороной, actor/organization из
аргумента SQL или членство в общей роли не являются идентичностью. Если
приложение активирует контекст транзакции, его подписывает принадлежащая серверу
граница, а каждая policy/привилегированная функция повторно проверяет principal
и поколение до доступа.

- Runtime получает только минимальные привилегии table/function и `FORCE RLS`.
- Прямой grant к таблице не обходит ограждение owner/tenant либо
  `SECURITY DEFINER` API.
- Открытая session со статусом `RETIRED` перестаёт проходить ограждение каждого
  statement даже до завершения backend.
- Readiness подключается точным runtime principal и проверяет фактические
  привилегии, RLS и отрицательный путь cross-tenant/direct-DML.
- Поиск owner выполняется внутри доверенной tenant boundary до OCC и
  idempotency; неизвестный либо чужой ресурс скрыто отклоняется.

Жизненный цикл credential имеет устойчивую монотонную верхнюю отметку и
закрытые `CURRENT|NEXT|PREVIOUS|RETIRED`. Любое впервые встреченное generation
должно
быть выше watermark; меньшее поколение допустимо только как уже сохранённый
predecessor. `RETIRED` не воскресает после отката ConfigMap/Secret revision.
Promotion разрешён только для сохранённого `NEXT` после независимого readback
точного LOGIN. Retirement согласованно выполняет `NOLOGIN`, отзыв членства,
ограниченные termination/readback и устойчивый статус.

Управление LOGIN принадлежит отдельной минимальной controller role с
`NOLOGIN`. Миграционный/bootstrap path до записи intent создаёт или принимает
точный LOGIN, выдаёт controller только необходимые `ADMIN OPTION`, управление
ролью и фактические возможности `pg_signal_backend`, затем проверяет их
readback. `NOINHERIT`, `SET ROLE`, владение функцией и поддерживаемые версии
PostgreSQL проверяются как фактическая семантика; runtime не получает
`CREATEROLE`.

## Extensions и `SECURITY DEFINER`

Каждое используемое extension устанавливается code-first до первого вызова в
точную защищённую schema. Для `pgcrypto` вызовы `digest`/`hmac` всегда
квалифицируются схемой; добавлять доступную для записи `public` в `search_path`
запрещено. Миграция отзывает лишний `PUBLIC`, выдаёт только требуемые
`USAGE/EXECUTE` и проверяет фактические schema/owner/version.

Функция `SECURITY DEFINER`:

- имеет точного owner, который реально способен выполнить все statements;
- использует фиксированный безопасный `search_path` только из `pg_catalog` и
  schema, а внешние функции всё равно schema-qualified;
- принимает ограниченные типизированные входы и повторно проверяет
  tenant/principal;
- недоступна `PUBLIC` и вызывается только явно разрешёнными roles;
- не строит динамический SQL из данных вызывающей стороны;
- закрыто откатывает business state, receipt/audit и lifecycle при
  невозможности revoke/terminate/readback;
- имеет статическую проверку и readback фактических привилегий, а не только
  декларативных атрибутов роли.

## Миграции goose

Исправление уже применённой функции оформляется новой forward-миграцией.
При `CREATE OR REPLACE FUNCTION` native проверка сравнивает OID, owner, ACL,
типы и имена аргументов, volatility, security mode и search_path: сохранение
owner/ACL само по себе не доказывает сохранение остальных атрибутов.
Исторический schema verifier не расширяется до новой версии. Новая миграция
получает короткую проверку собственных условий и изменяемых объектов, native
upgrade/fresh/repeat и функциональные регрессии затронутых прав и lifecycle.
Полные снимки прежних каталогов, тексты всех функций и цепочки inverse
проекций не копируются в каждый новый verifier. Общие регрессионные проверки
живут отдельно от installer readback; требования конкретной установки не
становятся альтернативными публичными schema contracts.
Необязательные поля producer проверяются в положительных сквозных fixtures:
default без поля не доказывает совместимость фактически отправляемого поля.
Пример: `maximum_bytes` в миграции032 и `OPS-DOC-WORKFLOW-REVIEW-QA-1949`.

Schema capture использует тот же утверждённый SQL initializer, что установленная
среда, с закреплённым source hash. Table SELECT не заменяет schema USAGE,
sequence ACL либо sequence default privileges. Полная schema qualification
не удаляет эти sections ради совпадения hash; известные варианты сравниваются
целиком, а восстановление переводит только известный каталог в canonical.
Grant ON ALL SEQUENCES требует закрытого реестра public sequences и точных
ownership/dependency/ACL, даже если основной schema catalog ограничен
собственной схемой. Неизвестный объект не получает права до обнаружения
расхождения итогового hash.
Split maintenance требует stopped producer proof и независимый bounded cleanup;
отсутствие текущих PostgreSQL sessions не запрещает новую попытку worker.
Матрица: [backup044](../operations/github-repository-scope-2033.md#точные-backup-acl-и-неизменная-миграция044).

Native upgrade повторяет фактический bootstrap, включая применённые
`ALTER DEFAULT PRIVILEGES` backup reader. Создание только owner/runtime ролей
может дать ложный PASS: новая relation наследует SELECT другой штатной роли,
который закрытый catalog guard считает посторонним. Применённые migrations и
исторические verifiers не меняются ради этого случая. Отдельный maintenance
profile сначала доказывает exact backup authority и idle owner, затем выполняет
ограниченный ACL transition с атомарным rollback и подтверждённым возвратом прав.
Каждый SQL readback, включая возврат после частичного failure, исполняется в
native проверке; синтаксический анализ файла не заменяет PostgreSQL execution.
Пример и матрица — `OPS-DOC-WORKSPACE-BACKUP-1966`.

Миграции находятся в `cmd/cli/migrations` и встраиваются в CLI через
`embed.FS`.

Имя файла:

```text
YYYYMMDDHHMMSS_<service>_<change>.sql
```

Минимальный файл:

```sql
-- +goose Up
CREATE TABLE domain_entities (
    id text PRIMARY KEY,
    created_at timestamptz NOT NULL
);
```

Для PostgreSQL function/trigger или другого блока с внутренними `;`
используются:

```sql
-- +goose StatementBegin
...
-- +goose StatementEnd
```

Политика проекта forward-only:

- примененная миграция не редактируется, не переименовывается и не меняет
  порядок;
- production CLI не предоставляет штатную команду `down`;
- rollback схемы выполняется новой компенсирующей forward migration;
- миграции не запускаются неявно при старте application server;
- deploy явно выполняет CLI-команду `up` отдельным Kubernetes Job до rollout.

Проверка фактически применённой схемы сохраняет семантику ограничений.
Нормализация `pg_get_constraintdef`/predicate не удаляет смысловые скобки и
не отождествляет разные AND/OR-группировки. Проверка trigger учитывает события,
набор колонок `tgattr`, WHEN, enabled state, функцию и её authority; совпадение
имени функции само по себе не доказывает защиту всех UPDATE. Эти отказы
проверяются исполнением того же read-only запроса на отдельных disposable
схемах с адресно изменёнными CHECK и trigger, а не только mock boolean.

Component-проверка указывает фактическую схему своего template. Один и тот же
Goose head не различает010+SSH и017+SSH: выбор closed verifier учитывает
фактически применённую017. Старый verifier не расширяется ради нового template.
Проверки прежних workflow-инвариантов могут использовать явно помеченную
inverse014-проекцию полного017+SSH proof, сохраняя отдельные actual version,
graph и catalog assertions. Нельзя назвать inverse version реально
обслуживаемой версией БД. Все прежние DDL counterfactuals сохраняются.
Изменившийся CHECK получает отдельный successor query с exact discriminator;
исходный historical query остаётся неизменным. Пример — expiry с закрытой
веткой `closure_kind='SUPERSEDED'`, не разрешающей новое решение человека.
Test-only pgx tracing использует только SQLSTATE, constraint, query digest,
время/признаки отказа и разобранные function/line frames, без
SQL/arguments/Message/Detail/Where. API `QueryTracer` проверен через Context7
`/jackc/pgx`.

Selector с общим параметризованным SQL проверяется на наполненной native-базе
при `force_custom_plan` и `force_generic_plan` в прежнем API deadline. Один
успешный адресный повтор не исключает деградацию общего prepared plan.
Буквальный поиск CONNECTION допускается перенести до materialized admission
только внутри точного organization и без нового лимита: каждый выбранный ref
всё ещё проходит полный admission и visibility; count/page применяются после
них. Для остальных стадий исходный контекст сохраняется. До плановых проб
проверяется обычный публичный read path, чтобы прогрев не скрывал исходный
отказ. Настройки PostgreSQL не меняются глобально. Семантика PREPARE и
`plan_cache_mode` проверена через Context7 `/websites/postgresql`.

Повторное планирование сложной exact authority function внутри одной выборки
может исчерпать RPC budget даже при неизменных данных. Адресная оптимизация
может временно выбрать transaction-local generic plan только для доказанного
selector, восстановив исходный mode до дальнейших statements и пустого
результата. Ошибка требует owner rollback; pooled session не меняется.
Generic plan не кэширует eligibility и не заменяет повторных проверок каждого
объекта. Регрессия покрывает реальный deadline, custom/generic/auto, replay и
утечки режима на том же physical connection. Пример:
[#1972](../operations/workflow-evidence-history-1972.md).

Для owner-approved web-first reset установка создаётся с нуля. Активный
control-plane содержит одну baseline migration, которая создаёт только новую
схему. В этом reset запрещены legacy backfill, aliases, compatibility tables,
dual-read и dual-write. Повторный `up` на уже применённой baseline является
идемпотентным readback, а не новой миграцией данных.

После первого развертывания baseline любое изменение заполненной схемы требует
отдельного owner-approved lifecycle. Совместимые добавления, bounded backfill,
online indexes и destructive contract описываются точными последовательными
forward migrations и проверяются на disposable копии поддерживаемой схемы.
Наличие такой будущей последовательности не разрешает возвращать в текущий
reset compatibility facade или параллельный старый/новый путь.

`-- +goose NO TRANSACTION` ставится до `-- +goose Up` и применяется только к
файлу, где PostgreSQL запрещает transaction wrapper или где backfill сам
фиксирует ограниченные порции. Смешивать `CREATE INDEX CONCURRENTLY` с
транзакционным `ALTER TABLE` в одном файле запрещено. Политика разрешения
дубликатов задается явно; молчаливый выбор строки без детерминированного
порядка запрещен.

Пустой или неполный `Down` не считается rollback: удаление версии из goose
history без обратного изменения схемы создает ложное состояние. Поэтому
операционные инструкции не используют `goose down`.

## CLI миграций

`cmd/cli` предоставляет как минимум:

- `up` — применить все миграции deployable в forward-only порядке;
- `status` — показать безопасный статус без DSN.

`goose.StatusContext` может инициализировать таблицу версий; его нельзя
использовать как read-only проверку подключения. Если deployable предоставляет
команду `check`, она разбирает конфигурацию и выполняет только ограниченный
`PingContext`, не вызывает Goose и не подтверждает состояние миграций или
полномочия runtime. Начальный ping `check/up/status` учитывает отмену и меньший
deadline вызывающего; его timeout не превращается в retry SQL миграций.

Дополнительные команды, например bootstrap broker state, не маскируются под
миграции PostgreSQL и документируются контрактом соответствующего deployable.

CLI:

- устанавливает dialect `postgres`;
- использует migrations только своего сервиса;
- завершает процесс ненулевым кодом при partial/failed migration;
- не печатает DSN, password или значения секретов;
- пригоден для повторяемого Kubernetes Job.

## Проверки

Профиль определяется `GOV-DOC-003`. Для fresh baseline обязательны как минимум
синтаксическая проверка, запуск на пустой disposable PostgreSQL, повторный `up`,
bootstrap readback и отсутствие legacy объектов. Upgrade-path становится
обязательным только после появления второй поддерживаемой версии схемы.

## Проверенная документация

При подготовке документа через Context7 проверены:

- `/pressly/goose`: SQL annotations `Up`, `Down`,
  `StatementBegin`/`StatementEnd`, embedded migrations и запуск через Go API;
- `/jackc/pgx`: `pgxpool`, transactions, `CollectRows`, `NamedArgs` и
  `StrictNamedArgs`.

Связанные документы: `REPO-DOC-001`, `GO-DOC-001`, `GUIDE-DOC-003`,
`INFRA-DOC-001`.

## Проверка полного набора SQL-привилегий

`has_table_privilege` и аналогичные функции PostgreSQL трактуют строку нескольких
прав через запятую как наличие хотя бы одного права. Readiness, migration proof
и проверки ACL, которым нужен весь набор, проверяют каждое право отдельно с AND
либо отвергают наличие любого недостающего права. Список в одном вызове не
доказывает полноту допуска. Отрицательная component-проверка использует отдельное
подключение с непривилегированным `session_user`: поочерёдно снимает каждое право
и проверяет закрытый отказ, затем восстанавливает только это право. `SET ROLE`
не меняет `session_user`; owner/superuser не подходит для такой проверки.

Минимальный `GRANT SELECT,INSERT` не снимает `UPDATE`/`DELETE`, полученные новой
таблицей через `ALTER DEFAULT PRIVILEGES`. Для immutable pin/receipt-таблиц миграция
сначала явно снимает все права у `PUBLIC` и runtime, затем выдаёт только нужный
набор. Readiness либо component-регрессия проверяет и необходимые, и лишние
effective права, включая column-level mutation и grant option. Необходимость
`UPDATE` для `FOR UPDATE`/`FOR SHARE` проверяется по фактическим lock aliases:
блокировка связанного owner-агрегата не требует права менять каждый JOIN pin.
Обычный mutation trigger не заменяет минимальный ACL, а отдельные purge права
и граф не выводятся из runtime grant.

Источник: [PostgreSQL 18, функции проверки доступа](https://www.postgresql.org/docs/18/functions-info.html#FUNCTIONS-INFO-ACCESS).
Матрица исполнения: [Kubernetes gateway](../operations/kubernetes-gateway-stream-consumer-2145.md).
