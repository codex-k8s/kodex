---
id: OPS-DOC-1046-CONFIGURATION-SOURCE
title: Источники исполняемых RoleImage и IntegrationDefinition
type: operations
status: approved
owner: developer
version: 1.4.0
updated: 2026-12-17
---

# Границы источника конфигурации

Источник требований: Issue #1046, Epic #1018, исходный CFG и MVP-UI-42/47.
Матрица задаёт реализацию оставшейся части unit; наличие документа не означает
готовность runtime. До owner/consumer/deploy проверок этот путь имеет статус NOT RUN.

RoleImage и IntegrationDefinition используют отдельные специализированные
команды настройки и обновления Git source. Существующий UI draft сначала
разрешается внутри owner boundary. Source не назначает organization, project,
root actor, managed revision, credential locator или номер поколения из payload.
Запрос выбирает доступную integration connection, repository, ref и path.
Owner проверяет собственное управление агрегатом и connection, разрешённый
repository scope и доступный read operation. URL с credentials недопустим.

Источник сохраняет точный root actor, connection/version, credential revision,
repository/ref/path и собственное монотонное поколение. Периодический refresh
повторно проверяет действующие полномочия root actor и connection. Секрет
остаётся в credential store, CP хранит только утверждённый private descriptor.

| Переход | Authority, OCC и idempotency | Устойчивый результат и потребитель |
| --- | --- | --- |
| Configure UI → GIT/QUEUED | Специализированная команда, exact set version и connection version; receipt внутри owner TX | Source generation, immutable work snapshot, audit; события нет, PWA читает safe source через историю конфигурации |
| Повтор Configure | Сначала повторная owner eligibility, затем тот же intent receipt | Никакого второго source/work |
| Configure с неопубликованным UI draft | Exact set OCC и право управления источником | Текущий DRAFT/VALID становится DISCARDED в той же TX; bytes и история сохраняются, события нет, receipt и история показывают переход |
| Refresh READY/BLOCKED → QUEUED | Owner command либо CP timer; актуальный root actor/credential и source generation | Новая работа с последующим exact claim, audit; события нет, integration-gateway читает owner-assigned work, PWA — историю конфигурации |
| Claim QUEUED → CLAIMED | Exact integration-gateway workload; bounded lease и монотонное claim generation | Immutable snapshot + fence, audit; события нет, worker читает claim, PWA — историю конфигурации; private descriptor не попадает в публичный DTO |
| Renew CLAIMED | Полный work/source/attempt/claimant/generation/fence; lease ещё действует | Продление в пределах общего work expiry; события нет, read path — устойчивый lease и renew receipt |
| Complete same commit | Exact claim и текущие source/credential/actor; digest совпадает с принятым | READY без новой published revision/build; receipt и audit; события нет, authoritative read — история конфигурации |
| Complete forward commit | Worker читает exact commit/path и подтверждает fast-forward от server-pinned predecessor; CP проверяет bytes/digest и typed validator | Новая immutable revision; RoleImage owner атомарно создаёт recipe generation/build и ROLE_IMAGE_RECIPE_CHANGED; IntegrationDefinition — published package. Source event отсутствует, receipt/audit и история конфигурации авторитетны |
| Invalid document | Exact claim; diagnostic не содержит value/credential | INVALID candidate и SYNC_BLOCKED, прежняя published revision остаётся; receipt/audit, события нет, read — история конфигурации |
| Credential/root permission revoked | Повторная owner eligibility перед claim и complete | SYNC_BLOCKED, прежние claims закрыты; published revision сохраняется; audit, события нет, read — история конфигурации |
| Lease expiry/crash | Reclaim закрывает старый claim, назначает новую attempt/generation/fence | Старый complete отклонён; повторный provider read безопасен, прежний effect receipt не повторяется; события нет, claim и история конфигурации авторитетны |
| Provider failure | Закрытый error registry, bounded retry budget | Retry либо SYNC_BLOCKED; receipt/audit, события нет, authoritative source read через историю конфигурации |
| Ref/path reconfiguration | Явная специализированная owner команда с OCC | Новое source generation, прежняя work lineage отозвана атомарно; отдельный baseline ancestry нового source; события нет, command receipt и история конфигурации авторитетны |
| DETACH | Existing specialized detach, owner/set OCC | Source/work terminal в одной TX, новая UI draft с parent revision, published не заменяется; audit/receipt, события нет, read — история конфигурации |
| COPY | Existing specialized copy, owner/set OCC | Новый UI set/draft без активного Git source; исходная синхронизация не меняется; audit/receipt, события нет, read — история нового set |

Неизвестный commit, force-push/divergence, одинаковый commit с другим digest,
несовпадение path, content SHA, source generation или credential pins закрыто
отклоняются. Provider response не является произвольным разрешением читать другой
repository/path: запрос целиком следует неизменяемому owner snapshot.

## Исполнение и доставка

Публичные RPC: `ConfigureRoleImageGitSource`,
`ConfigureIntegrationDefinitionGitSource`, `RefreshRoleImageGitSource`,
`RefreshIntegrationDefinitionGitSource`. Их `MutationContext` относится к
configuration set; source fields не подменяют authority. Ответ содержит set и
safe `git_source`, также доступный через существующий managed read path.

HTTP mapping: `POST /api/v1/role-image-configurations/{configurationRef}/git-source`
и `.../git-source/refresh` вызывают два RoleImage RPC;
`POST /api/v1/integration-definition-configurations/{configurationRef}/git-source`
и `.../git-source/refresh` — два IntegrationDefinition RPC. Gateway требует
CSRF, idempotency key и If-Match версии set, затем использует generated CP client.

Worker RPC принадлежат `ManagedConfigurationSourceWorkService`:
`ClaimManagedConfigurationSourceWork`, `RenewManagedConfigurationSourceWork`,
`CompleteManagedConfigurationSourceWork`, `FailManagedConfigurationSourceWork`.
Operation IDs: `platform.configuration-sources.work.claim|renew|complete|fail`.
Все используют exact `UNARY_PROTO_SHA256`, caller `integration-gateway`, без
resource/version/attempt/idempotency/project metadata hints. Полная work lease
передаётся в protobuf и проверяется owner по durable состоянию.

Claim ограничен 16 работами; consumer запрашивает столько, сколько успевает
обработать в lease. Lease — 60 секунд, renewal не выходит за общий deadline
15 минут. Максимальный документ — 256 KiB, UTF-8, точный configured format.
Complete всегда передаёт content, в том числе для UNCHANGED: CP повторяет
digest/typed validation и не доверяет одному признаку совпадения commit.
INITIAL допустим лишь без predecessor, UNCHANGED — при совпадении commit,
FAST_FORWARD — при отличающемся commit и подтверждённой provider ancestry.

Worker failure — закрытый enum `UNAVAILABLE`, `CREDENTIAL_REJECTED`,
`ACCESS_DENIED`, `NOT_FOUND`, `DIVERGED`, `CONTENT_INVALID`, `RESPONSE_INVALID`.
UNSPECIFIED не принимается. Повтор exact completed tuple возвращает receipt,
другой payload после complete — конфликт. Ошибки CP: InvalidArgument для
невалидного запроса, NotFound для скрытого owner resource, Aborted для stale
version/state/fence, AlreadyExists для повторного ключа с другим intent,
Unavailable для временного сбоя владельца. Транспортная ошибка не выдаётся за
provider outcome.

Existing integration-gateway worker получает отдельный configuration source
work kind через CP Proto/gRPC и existing protected operation profile. Runtime
Run/Turn/integration grant для такого чтения не создаётся. Новый listener,
deployable и прямое чтение чужой БД не требуются. Startup barrier, cancel/join,
bounded retry и readiness принадлежат существующему consumer.

RoleImage managed revision связывается с реальной recipe generation/build.
Direct UI recipe create/update также создаёт server-owned managed lineage;
Git-owned recipe изменяется только через source sync либо detach/copy. Build,
scan, promotion и RuntimeEnvironment используют immutable pins. Новый runtime
v7 требует role runtime contract revision 2; старый образ не подставляется при
недоступности новой сборки.

IntegrationDefinition использует типизированный canonical package и точные
adapter/operation/schema pins. UI/GIT origin не расширяет registry поддерживаемых
adapter effects и не выдаёт дополнительных permissions. Consumers читают
нормализованную published projection с exact version/digest.

Private `IntegrationConnectionTestClaim.definition_package`,
`IntegrationInvocationClaim.definition_package` и
`ManagedConfigurationSourceWork.definition_package` передают canonical package
в пределах существующего лимита 256 KiB. Consumer строго разбирает документ,
сверяет key/version/digest и поддерживаемые adapter/operations. Несовпадение либо
отсутствие обязательного package закрыто отклоняется; fallback на shipped digest
не подменяет выбранную UI/GIT revision. Public DTO не содержит эти bytes.

Полная проверка включает creator → HTTP → specialized CP command → durable
work → protected integration-gateway claim → provider exact commit read → CP
atomic accept/effect → published readback, а также все строки матрицы, consumer
readiness и оба итоговых environment renders. Live Git provider smoke отдельно
остаётся NOT RUN без безопасной среды.

## Предпросмотр определения интеграции из Git

Для конфигурации под управлением UI оператор выбирает подключение GitHub или GitLab,
репозиторий, полный SHA коммита и путь к JSON или YAML. В запросе настройки
`previewOnly: true` включает подготовку к отдельной публикации. Control Plane
проверяет право управления конфигурацией и подключением, точный репозиторий,
версию подключения и действующий реквизит. Сохранённое поколение источника
закрепляет версию конфигурации. Работа чтения получает эти признаки от владельца.

| Переход | Проверка | Результат |
| --- | --- | --- |
| Подготовка | Версия конфигурации и подключения, идемпотентность, полный SHA | UI владеет конфигурацией. Действующая ревизия и черновик доступны. В очередь поступает работа чтения. |
| Чтение и проверка | Точное поколение, полномочия исходного оператора, действующий реквизит, SHA коммита и файла, совместимость пакета | Проверенный предпросмотр связан с завершённой работой. История возвращает операции, риск, области, согласование по умолчанию и имена обязательных полей. |
| Отказ и повтор чтения | Действующий lease и ограниченный бюджет попыток | Повтор использует тот же запрос чтения. Окончательный отказ отображается в источнике. Несовместимый манифест не создаёт предпросмотр. |
| Публикация | Право текущего оператора, точный предпросмотр и If-Match, повторная проверка исходных полномочий, подключения, дайджестов и пакета | В одной транзакции закрывается черновик, публикуется ревизия, закрепляется Git-источник и удаляется предпросмотр. Повтор с исходным ключом получает квитанцию публикации. |
| Замена источника или архив | Точная версия конфигурации, новое поколение либо закрытие источника | Старые открытые работы отозваны, байты кандидата удалены. Новое редактирование конфигурации требует подготовки по свежей версии. |

`POST /api/v1/integration-definition-configurations/{configurationRef}/git-source/preview/{previewRef}/apply`
принимает `If-Match` версии конфигурации, `Idempotency-Key` и CSRF. Шлюз вызывает
`PlatformCommandService.ApplyIntegrationDefinitionGitSourcePreview` с точным
`UNARY_PROTO_SHA256`, обязательными ресурсом, версией и ключом идемпотентности.
В подписанном профиле команда добавляется в policy revision 116. В доверенном
профиле тот же вызов требует проверенной пользовательской сессии и mTLS
Control API Gateway. Work RPC используют исходные операции и передают
признак предпросмотра в закреплённой работе.

`MANAGED_CONFIGURATION_CHANGED` отправляется в существующий поток изменений.
При переходах работы вызывается обновление владельца источника. Подготовка и
публикация фиксируются в журнале изменений конфигурации. Control Center
перечитывает историю по уведомлению. Байты манифеста и значения реквизитов
остаются внутри владельца. Отдельные команды настройки подключений и выдачи
разрешений определяют их жизненный цикл.

Для доставки сначала применяются миграции `20261205000200` и `20261205000300`.
Вторая включает таблицу предпросмотра в проверяемый граф удаления проекта.
Затем обновляются Control Plane, Integration Gateway, Control API Gateway и Control Center.
В подписанном профиле доступность операции применения подтверждается после
загрузки и сверки ревизии политики. При необходимости остановить обновление
используется стандартный режим обслуживания и forward recovery.

## Поиск и чтение страниц из пакетов GitHub (#2519)

Для [кодовой базы пакетов](https://github.com/codex-k8s/kodex-integrations)
используйте две конфигурации и два отдельных подключения OpenAPI / MCP.
В обоих файлах совпадает ключ адаптера `openapi-mcp`.
Отличить их позволяют путь, полный SHA коммита, SHA-256 файла и SHA-256
нормализованной редакции. Проверка целостности не устанавливает авторство
коммита. Выбирайте ревизию после проверки изменений и доверия к источнику.

1. В «Интеграции» откройте каталог и создайте отдельную копию шаблона
   «OpenAPI / MCP» для каждого пакета. Используйте конфигурацию организации
   с управлением через интерфейс. Не публикуйте пустой шаблон.
2. В редакторе откройте «Источник Git» → «Проверить определение из Git».
   Нажмите SearXNG или Crawl4AI. Проверьте репозиторий
   `codex-k8s/kodex-integrations`, путь из таблицы и формат JSON.
   Путь указывает на пакет. Файл `openapi.yaml` предназначен для его сборки.
3. Выберите включённое общее подключение GitHub в состоянии `CONNECTED`.
   Нужны действующий реквизит, доступ к выбранному репозиторию,
   операция `github.repository.content.read` с `READ/NONE` и право
   `integration.manage` оператора на подключение. Для ограниченной области
   GitHub укажите конкретные репозитории и служебную идентичность.
   Режим «Все доступные» не подходит для закрепления такого источника.
   Имя репозитория должно совпадать с сохранённым полным путём, включая регистр.
   Редактор показывает причину, если выбранный репозиторий не входит в область
   подключения. Перед отправкой он перечитывает настройки. Сервер повторно
   проверяет права. Если подходящего подключения нет, можно [импортировать
   копию из ZIP](#импорт-из-zip-при-ограниченном-доступе-подключения).
   Такая копия не синхронизируется с Git.
4. Вставьте проверенный SHA коммита из 40 строчных шестнадцатеричных
   символов. Смена пакета очищает это поле. После проверки введите
   SHA-256 исходного файла из независимого чтения той же ревизии в поле
   «Ожидаемая SHA-256 файла». Оно необязательно. Несовпадение блокирует
   публикацию. Проверяйте отдельно путь, операции, риск и согласование.
5. Нажмите «Опубликовать из Git». При успехе текущая редакция опубликована
   и совпадает с принятой редакцией источника. Проверяются обе суммы,
   подключение, провайдер, поколение, репозиторий, путь и коммит.
   При потере ответа повторяйте исходную команду с сохранённым ключом.
   Если версия уже изменилась, перечитайте историю и проверьте фактическую
   редакцию перед отказом от повтора.
6. В «Влияние ревизии» выберите отдельное целевое подключение OpenAPI / MCP.
   Сверьте его адрес `base_url`, допуск сети и реквизит в хранилище.
   Адрес сервера не входит в безопасную проекцию предпросмотра Git.
   Подтвердите привязку только для нужного подключения. Перед подтверждением
   интерфейс повторно читает источник, редакцию, привязку и влияние.
   Изменённый или заблокированный источник требует повторной проверки.
7. В карточке подключения введите токен через действие настройки реквизита.
   Пустой шаблон не требует токена. У опубликованной привязки должны быть
   способ доставки `TOKEN` и разрешённое действие `CONFIGURE_CREDENTIAL`.
   После смены привязки реквизит настраивается заново.
8. Выполните проверку подключения, затем назначьте сотруднику необходимую
   операцию. Для отзыва отключите разрешение и проверьте недоступность операции.
   Для новой проверенной версии создайте копию под управлением интерфейса,
   повторите предпросмотр и публикацию, перепривяжите выбранное подключение
   и заново проверьте его и разрешения. Исходная редакция остаётся в истории.

Пример для [ревизии 28caec1](https://github.com/codex-k8s/kodex-integrations/tree/28caec1178686379f9443bde7ea87fac357f8eed).
Для других ревизий сверяйте операции и суммы заново.

| Путь | Проверка подключения | Основная операция |
| --- | --- | --- |
| `searxng/package.json` | `op.39e32f1e30973e00` GET /config | `op.4561657f86a58366` GET /search, READ, NONE |
| `crawl4ai/package.json` | `op.1d667a4ce35994b1` GET /health | `op.52f7ff1b17fb2b34` GET /md, READ, NONE или `op.2297b043a784ec57` POST /md, WRITE, HUMAN_EACH_EFFECT |

В локальной копии репозитория пакетов получите суммы байтов из Git без
перекодировки файла. При любой ошибке чтения результат использовать нельзя.

```bash
set -eo pipefail
commit=28caec1178686379f9443bde7ea87fac357f8eed
git show "$commit:searxng/package.json" | sha256sum
git show "$commit:crawl4ai/package.json" | sha256sum
```

Импорт не разворачивает SearXNG и Crawl4AI и не меняет сетевые правила.
До назначения доступа обеспечьте проверяемый HTTPS, авторизацию и защиту
от обращения к внутренним адресам через запросы страниц и перенаправления.

### Импорт из ZIP при ограниченном доступе подключения

Если подключения к репозиторию нет, создайте отдельную копию под управлением
интерфейса. В доверенной копии Git выберите проверенный коммит. Например,
для обоих файлов из предыдущего примера выполните следующую команду.

```bash
git archive --format=zip --output=packages.zip "$commit" searxng/package.json crawl4ai/package.json
```

В пустом редакторе `/configurations/INTEGRATION_DEFINITION/new` с форматом
JSON нажмите «Выбрать ZIP из Git». Выберите путь, введите полный SHA коммита
и SHA-256 исходных байтов файла из независимого доверенного источника.
Комментарий архива можно подменить. Совпадение SHA коммита само по себе
не доказывает авторство или происхождение файла.

Браузер принимает однодисковый ZIP32 до 8 МиБ с 2048 записями или меньше,
без ссылок и повторяющихся имён. Локально распаковывается только выбранный
JSON до 256 КиБ. Нажмите «Проверить пакет», сверьте адреса, операции и
согласования, затем «Заполнить редактор». Сохраните, проверьте и опубликуйте
черновик. Для второго пакета повторите эти действия в новом редакторе.
Привязка и разрешения остаются отдельными шагами 6–8. Источник копии
остаётся UI. Для автоматической синхронизации требуется разрешённое подключение
и серверная проверка Git.

### Запуск подготовленных служб из каталога

1. Для локальной установки оператор следует [инструкции внешнего проекта](https://github.com/codex-k8s/kodex-integrations/blob/28caec1178686379f9443bde7ea87fac357f8eed/deploy/local.md).
   Сначала проверяют кластер и образы, фильтрующие прокси, запрет прямых
   исходящих обращений, CA и отдельные секреты. Только для новой установки
   используется `deploy/local.py install`. Для уже установленной сверяют
   актуальный профиль и применяют штатное обновление Helm.
2. Убедиться, что в `kodex-integrations` развернут профиль `managed: true`.
   Для выбранных служб `searxng` и `crawl4ai` Helm создаёт Deployment
   с нулём реплик и RoleBinding `search-integrations` для ServiceAccount
   `kodex-system/control-plane`. Единственные права этой роли — `get`
   на deployments и `update` на deployments/scale по точным именам.
   Остановка из интерфейса убирает Pod приложения и его TLS-прокси.
   Служебные сетевые ресурсы и внешние фильтрующие прокси сохраняются.
3. Обновить Control Plane, Control API Gateway, Integration Gateway и Control
   Center вместе с конфигурацией. В `trusted-cluster` проверить встроенный
   реестр control-plane. Для подписанного профиля использовать поставку
   политики 126 с переходом `SEARCH_SERVICES_125_126` от 125 и сверкой
   проекции и потребителей. Обе операции требуют пользователя и точного
   шлюза. В кластере сверить NetworkPolicy `integration-gateway-exact-runtime-paths`
   и доступ только к отмеченным Pod поиска на TCP 8443. Только контейнер
   `integration-gateway` монтирует `search-integrations-ca` в
   `/var/run/config/kodex/integration-gateway/search`. При отсутствии
   `ca.crt` эти два подключения недоступны. Подмена CA или публичный
   резервный маршрут запрещены.
4. Администратор организации установки с `organization.manage` открывает
   «Интеграции» → «Каталог» → «Службы веб-поиска». Запустить одну службу,
   дождаться готовности Pod и обновить состояние. Повторить для второй.
   Указать для новых подключений адреса `https://searxng.kodex-integrations.svc`
   и `https://crawl4ai.kodex-integrations.svc` соответственно. Выполнить
   шаги импорта и назначения выше. Для чтения страницы без согласования
   выбрать только GET редакции Crawl4AI 1.1.0. Запросить публичный URL
   через `query.url` и `query.f=raw`. Для POST сохранить отдельное согласование.
5. Если статус не обновился, перечитать обе службы и журнал
   `search-service.scale.admit`. Этот журнал подтверждает допуск попытки.
   При конфликте сверить новую версию до следующей команды. При ошибке запуска
   проверить Kubernetes Events и доступность образов, секретов и прокси.
   Для отзыва отключить grants и подключения, остановить службу и проверить
   независимую работу второй. Обновление, откат проверенной версии образов
   и удаление ресурсов с сохранением данных выполняет оператор по внешней
   инструкции. Обновление Helm не должно запускать выключенные службы.

Для автономной проверки выполнить `make test-authority-policy-codegen`,
`bash scripts/tests/integration-gateway-render-test.sh` и
`bash tools/verify-egress-gateway.sh`. Последние две команды проверяют
локальные сборки манифестов. Критерии проверки на стенде перечислены
в [карте управления](../acceptance/search-control-2519.md).

## Состояние исполняемого checkpoint

Owner source commands/work, периодический refresh READY через существующий
consumer claim cycle, immutable package accept и Git RoleImage → recipe/build
реализованы. SYNC_BLOCKED требует явного Refresh после исправления причины;
автоматический таймер не создаёт бесконечную цепочку failed attempts.
Configure поддерживает только JSON/YAML. Policy revision 62 регистрирует четыре
public commands и четыре worker RPC с exact protobuf digest.

Targeted disposable PostgreSQL на рабочем дереве: PASS 2.367s. Сценарий проверяет
Configure, claim, private package pins, accept и exact/changed replay, periodic
UNCHANGED без новой revision, explicit refresh, retry с новым attempt/fence,
отклонение старого renew, detach claimed work и запрет complete, а также
Git RoleImage → одна QUEUED build с immutable mapping и повторный receipt.
Targeted owner/domain/transport/app race, полный CP vet/build, client/policygen
race/vet, SQL boundary, Proto lint/build/codegen replay, policy codegen и
authority ABI render: PASS на том же дереве перед фиксацией checkpoint.

Этот checkpoint не завершает весь CFG: direct UI recipe → managed lineage,
query/build projection, полный write-back с Human Gate и provider effect receipt
остаются частью #1046. Сквозной live Git provider, HTTP/browser с настоящим
consumer, полный baseline после интеграции model catalog и общий triple review
здесь NOT RUN. Публикация нового образа до build/admission/promotion не заявляется.
