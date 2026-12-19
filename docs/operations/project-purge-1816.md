---
id: OPS-PROJECT-PURGE-1816
title: Завершение безвозвратного удаления проектов
type: operation-plan
status: approved
owner: manager
version: 1.2.0
updated: 2026-12-17
---

# Issue #1816

Источник: замечание владельца16.10.2026 и общий MVP checklist.
Единица — полный Control Plane backend path; основание PR#1815.

## Подтверждённое состояние

Два проекта имеют owner purge receipt PENDING от15.10, lifecycle
PURGE_PENDING, version3; активных Run/архивных tasks нет. У малого проекта
пять object receipts и одна сессия, у большого1704 receipts и442 сессии.
Ресурсы соседних установок и filesystem checkout не входят в удаление.

У малого проекта два inventory entries одного исторического archive key
созданы до штатного переноса общей сессии в проект. Server-owned lineage
уже привязан к проекту, но неизменяемый key остался под исходным `_system`.
Worker требует исключительно текущий project prefix и закрыто останавливается.
Кроме того, worker использует artifact store для archive receipts, хотя
архиватор пишет в отдельный bucket. Отсутствие объекта в неверном store не
является доказательством удаления архива.

## Контракт и жизненный цикл

| Переход | Полномочия и результат |
| --- | --- |
| Owner purge | Существующие UI/API/gateway/CP command, authority, OCC, idempotency; terminal всего project graph и durable receipt |
| Inventory | Тот же exact organization/project/receipt; незавершённый archive writer блокирует внешние эффекты |
| Artifact cleanup | Точный project artifact prefix либо persisted subject key/revision/version с artifact/run/session/conversation lineage перенесённого SYSTEM-диалога; path identity producer не подменяет root initiator или owner. Отсутствие foreign/shared owner, Delete и readback отсутствия |
| Archive cleanup | Отдельный archive store; exact persisted archive/task + session lineage и version. `_system` допустим только для подтверждённой перенесённой сессии, не по caller prefix |
| PVC cleanup | До effects paginated проверка всех точных inventory PVC consumers; current identity/hash и UID precondition. Прежний global hash допустим только для точной SYSTEM-session/conversation frozen проекта по тому же правилу promotion runtime-controller; чужие и активные ресурсы закрыты |
| Partial failure/retry | Никакого DONE; те же receipts/версии и идемпотентное отсутствие собственных ресурсов, без расширения scope |
| Finalize | Повтор inventory/receipt/project/active tasks/digest в owner transaction; защищённое удаление БД и единственное событие PROJECT_CHANGED со статусом PURGED |
| Two replicas | Exact-version object deletion и UID PVC precondition; единый owner receipt/transaction определяет terminal. Replacement прекращает текущую попытку; следующая заново проверяет принадлежность и consumers, а не повторяет DELETE прежнего UID |

Новые endpoint/grants/worker и ручной SQL UPDATE не вводятся. Используется
обычный периодический worker. Рабочие инструкции удаления, события и authority
не подменяются диагностическими сообщениями пользователя.

## Проверки

- [x] Unit: разные artifact/archive stores, moved-system archive, чужой/shared
  owner и version, active consumer, отсутствующий PVC, повтор и replacement UID.
- [ ] Disposable PostgreSQL: archive/task/session lineage, active task guard,
  terminal cleanup и сохранность чужого проекта.
- [ ] Применимые Go/config/render проверки и независимое review точного SHA.
- [ ] Code-first source rollout и штатное завершение ранее запрошенных purge.
- [ ] Chrome: screenshot корзины, Console/Network; owner readback и backend logs.

Текущие состояния — read-only наблюдение, не успешное удаление. Секретные
значения, object keys, содержимое файлов и личные данные здесь не сохраняются.

## Журнал

На6ab83711: полная CP Go suite PASS; полная disposable PostgreSQL suite
PASS159.160s и Avatar suite PASS; read-only worker/runner checks PASS.
`scripts/tests/web-only-release-test.sh` PASS. Общий
`make test-web-only-release` FAIL на устаревшем `rootCAsSecrets` ожидании
PWA test при актуальном `rootCAs`: тот же FAIL воспроизведён на основании
4147a9d7, TLS в этом unit не меняется.

Независимые review6ab83711 обнаружили P2: исходные global PVC и subject
result artifacts после Move→Purge без нового turn. Добавлены точные
server-owned lineage проверки и положительные/отрицательные regression
tests; финальные результаты ниже фиксируются после запуска.

Review1ed5848 выявил дополнительное ошибочное предположение: location
runtime artifact содержит identity producer, а created_by — root initiator.
Условие совпадения этих разных actor удалено; authority по-прежнему требует
exact immutable receipt и полной текущей server-owned lineage. Regression
fixture создаёт результат через настоящий CompleteExecution и читает его
persisted receipt, не угадывая identity producer по initiator.

### Применение cd6a4aba

- PASS: полная CP Go suite на Go1.26.6; полная disposable PostgreSQL suite
  157.978s, Avatar1.889s, read-only worker/runner checks. Адресная регрессия
  moved archive/result и project trash/session archive — PASS3.699s.
- PASS: независимые product/security/architecture reviews точного cd6a4aba,
  без P0/P1/P2; review не заменяет живую приёмку.
- PASS: source-only code-first rollout CP/API gateway с сохранением двух
  реплик, публичного SSO, sidecars и сети. Spec readback и host/Pod hashes
  worker/owner queries совпадают; CP обе реплики2/2, рестартов0.
- PASS: малый из двух ранее подтверждённых проектов удалён обычным worker;
  durable receipt DONE, удалено126 строк, project отсутствует. Корзина
  обновилась по WebSocket без reload страницы.
- PASS: другой контрольный проект и его файл доступны200;42 байта и digest
  не изменились. Runtime warm Pod и шесть остальных PVC сохранены.
- FAIL: большой проект после external cleanup остановлен на owner finalize:
  `prepared content cleanup must finish before project purge`. Никаких
  ручных SQL UPDATE, вызовов финализации вне worker или подмены DONE нет.
- У большого проекта два подготовленных объекта ADOPTED и один
  WAITING_OWNER с10.10, cleanup_attempts3, без object version/ETag.
  Worker artifact-retention установлен2/2, но этот terminal waiting state
  автоматически повторно не забирается. Пустой HEAD неизвестного Put не
  разрешает объявить подтверждённое удаление либо подделать receipt.
- NOT RUN: dedicated active-writer PostgreSQL regression и полная приёмка
  удаления обоих живых проектов; общий PWA assertion FAIL описан выше.

Продолжение требует отдельного штатного аудируемого repair/resolve для
неопределённого prepared intent с явным решением владельца. Нельзя лечить
это отключением guard либо ручным переводом WAITING_OWNER/CLEANED.
После разрешения этого состояния отдельно проверить finalization ADOPTED
ledger и сохранность чужого проекта. До этого Issue и checklist не закрыты.

## Решение владельца19.10: подтверждаемое восстановление

Владелец выбрал вариант1. Полные units: CP — Issue#1816/PR#1817;
gateway — #1818; PWA — #1819. Разработка идёт в отдельных worktree/PR,
контракты и порядок зависимостей CP→gateway→PWA заданы здесь. Merge/ready
не разрешены. Действующее WAITING_OWNER не снимается самим агентом.

Решение — отказ владельца от неопределённого результата с сохранением
обязательства очистки. Это не CLEANED и не доказательство отсутствия bytes.
Используется surviving prepared_content ledger, без второго Put либо поиска
по другим buckets. Новый OWNER_ABANDONED запрещает adopt/link/replay результата.
Минимальные storage/key/digest/size pins остаются worker после удаления проекта;
filename, media type и иные пользовательские metadata удаляются.

### Сквозной контракт

1. Owner/admin → GET `/api/v1/projects/{projectRef}/purge-recovery` →
   `PlatformQueryService.GetProjectPurgeRecovery` → domain service → CP
   единый read-only SQL snapshot. Actor/org из проверенного transport, не body.
2. Preview `ProjectPurgeRecovery`: `projectRef`, `version` (durable recovery
   version receipt), `snapshotDigest`, `state`, `unknownContentCount`,
   `cleanupPendingCount`, `projectPresent`, `canResolve`, `resolutionRef`,
   `projectVersion`. Ключи объектов/имена файлов и содержимое не выдаются.
3. Человек читает предупреждение и отдельно подтверждает потерю результата.
   POST того же route с `snapshotDigest`, `acknowledgeUnknownOutcome=true`,
   If-Match recovery.version, Idempotency-Key и CSRF →
   `PlatformCommandService.ResolveProjectPurgeRecovery` → закрытая command
   `RESOLVE_PROJECT_PURGE_RECOVERY` → owner transaction.
4. Owner lock order: receipt→project при наличии→exact ledgers; scope/роль
   проверяются до OCC/idempotency effect. Нужны frozen project, terminal
   источник, expired writer, отсутствие cleanup lease/adoption, exact digest
   и generation. Решение, новая generation, immutable resolution receipt,
   audit/idempotency и PROJECT_CHANGED существующего проекта атомарны.
5. Тот же CP maintenance lifecycle исполняет отдельный bounded claim этих
   обязательств. Storage identity неизменяема; exact positive receipt
   сохраняется до Delete, после Delete проверяется отсутствие exact version.
   Состояние `OWNER_ABANDONED` само по себе не выдаёт completion физической
   очистки. После удаления проекта read/повтор доступен owner через surviving
   purge receipt и ledger origin, не через воскрешение project.

| Переход | Результат и evidence |
| --- | --- |
| Preview / stale / чужой actor | Нет mutation, object I/O, audit/event; чужой ресурс скрыт, stale resolve отклонён |
| WAITING_OWNER → owner decision | OWNER_ABANDONED + durable exact resolution; не deletion receipt |
| Claim / две реплики | SKIP LOCKED, bounded lease, monotonic generation, immutable target; один текущий claimant |
| HEAD404 | OBSERVING и следующая ограниченная проверка; не CLEANED, без TTL удаления descriptor |
| Positive matching HEAD | Exact version/ETag pinned до Delete; mismatch ничего не удаляет |
| Delete + exact readback404 | DELETED_CONFIRMED для physical cleanup; generation/fence обязательны |
| Timeout/crash/lease expiry | Descriptor/approval сохраняются; новая попытка fenced, без второго Put |
| Retry после исчерпания | Только новое явное owner действие с fresh preview/OCC; original approval immutable |
| Project purge | Только resolution-backed detach; cleanupPending честно остаётся в surviving receipt/read path |
| ADOPTED purge | Ранний scrub по exact OBJECTS_CLEARED/inventory proof, до detach/revision DELETE; не fake artifact retention state |

Фоновые технические переходы не создают новых внешних domain events:
авторитетный read path — recovery snapshot surviving purge receipt; UI
подтверждение и обычный PROJECT_PURGED используют прежний WebSocket path.
Смена версии snapshot не принимается как новое согласие автоматически.

### Checklist продолжения

- [x] CP: forward-only schema, owner query/command, полный worker lifecycle,
  known/unknown receipt, late Put, isolation и ADOPTED finalization.
- [x] Gateway #1818: OpenAPI, exact RPC/client profile/authority, generated
  adapters и negative HTTP/CSRF/OCC/idempotency.
- [x] PWA #1819: понятная причина в корзине, preview/modal/acknowledgement,
  outside close, stale refresh без повторного согласия, realtime и mobile.
- [ ] Применимые unit/disposable PostgreSQL/codegen/render/frontend checks,
  три направления review и source/image readback разрешённого rollout.
- [ ] Chrome screenshot/Console/Network и контроль чужого проекта. Человек
  сам подтверждает живое разрешение неизвестной загрузки; до этого NOT RUN.

### Проверки реализации19.10

Первый целевой disposable PostgreSQL прогон: PASS6.947s —
`TestProjectPurgeRecoveryComponent`, `TestPreparedContentBindingComponent`,
`TestProjectTrashBoundaryComponent`; все forward migrations и повторный up
до20261019000100 — PASS. Это синтетическая проверка, не выполнение решения
владельца над живым проектом. После неё уточнён общий бюджет claim, включая
истёкшие попытки; итоговый прогон фиксируется ниже на точном SHA.

Полная CP Go suite и vet — PASS на текущем дереве. Contract registry7 и
release migration CLI22 — PASS. Промежуточные ошибки запуска из неверного
cwd/PATH и старое negative expectation policy97 исправлены, повторные
соответствующие проверки — PASS. Эти результаты ещё не заменяют проверки
итоговой ревизии и живого интерфейса.

Для policy проверен штатный codegen97. Установленный прототип использует
`trusted-cluster`: новый exact RPC registry приходит вместе с кодом CP и
gateway. Подписанные protected policy/key history не переписываются. SQL
документация PostgreSQL18 через Context7: SELECT, row locking и SKIP LOCKED;
проверены фиксированный порядок receipt→ledger и ограниченный claim.

Rollback исходников после первого owner resolution не является совместимым:
старый enum/guard не понимает OWNER_ABANDONED. Миграция forward-only; при
ошибке остановить новый claim и исправить forward, не откатывать resolution
либо подменять deletion receipt. До применения сохраняется отдельный private
CP dump с проверкой архива; это не полный platform restore drill.

Первый независимый review9bbab174/1c0fcaf3/85c1a86: product без P0/P1/P2;
security и architecture нашли по одному P2. Исправлены INSERT guards
начального ledger/receipt и справедливая очередь по ближайшему due вместо
неизменяемого времени запроса проекта. Новые forged INSERT и fairness двух
проектов проверены отдельными disposable регрессиями; окончательное review
после исправлений фиксируется отдельно, старое подтверждение не переносится.

Широкий `^Test.*Component$` на9bbab174 — FAIL370.584s: четыре старых
сценария использовали общую изменённую БД (rollback core prompt/поколение
egress), ещё две fixture не настраивали обязательный artifact scanner.
Фикстуры переведены на существующий isolated template helper; в двух точках
задан предусмотренный synthetic scanner. Рабочие security checks и assertions
не отключались. Повтор выполняется на исправленной ревизии.

Повторный security review5477ddad уточнил тот же P2: surviving receipt нельзя
удалять, отвязывать от origin или выводить из поддерживаемого lifecycle.
Добавлены DELETE/immutable origin/proof guards, закрытая матрица
PENDING→OBJECTS_CLEARED→DONE и уникальность organization/projectRef.
Readonly preflight живого контура: duplicate origin0. Отрицательные проверки
после фактического disposable purge требуют42501; duplicate origin —23505.
Адресный recovery/ADOPTED/fairness прогон после receipt guards — PASS6.564s;
новый индекс и окончательная ревизия проверяются повторно.

На43900e24/2cfdf626/cb5b301e три независимых направления review не нашли
P0/P1/P2. Финальный targeted PostgreSQL с текущими receipt guards/index,
recovery/ADOPTED/fairness, prepared ledger, обычным trash/purge и проектными
профилями — PASS37.980s. Forward/replay migration и worker/runner readback —
PASS. Публичный compiled PWA bundle85c1a86 собран и опубликован по exact
digest; frontend/libs/contracts между85c1a86 иcb5b301e идентичны.

Повтор широкого набора на5477ddad — FAIL384.893s: остались три сценария
общей workflow fixture без scanner. Одна настройка существующего synthetic
scanner в общей fixture закрывает этот системный аналог; production-код
не меняется. Итоговый broad прогон выполняется отдельно, прежний FAIL не
переименован в PASS. Дополнительная копия перед миграцией: private CP dump
375857764байт, проверка архива PASS; full restore NOT RUN.

Полный broad PostgreSQL на97098012 — PASS404.741s; forward/replay migration,
worker grant и runner readback — PASS. Все ранее обнаруженные fixture FAIL
исправлены без ослабления рабочих проверок.

Живой Chrome выявил403 нового preview при доступной корзине: embedded
target-owned service identity policy не материализовала два новых RPC.
Добавлены ровно две USER/org-only classification, закреплённые digest
исходных bindings; policy пересоздана штатным генератором. Проверка полноты
встроена в обязательный authority codegen entrypoint; unit проверяет допуск
gateway и отказ runtime/job callers. Blanket allowlist не вводился.

### Итог разрешённого rollout19.10

Проверенный код CP578a304b, gatewayc7e9f01c, PWAfc7ead5f; три независимых
направления review на этих SHA не нашли P0/P1/P2. Полная Go suite CP и gateway
— PASS. Последний целевой PWA прогон15 тестов и полный ESLint — PASS;
typecheck/production build — PASS внутри закреплённого build. Полный PostgreSQL
PASS404.741s относится к97098012; последующая дельта CP меняет только embedded
policy, её проверки и документацию, не SQL/worker. Проверка materialization
policy и её5 unit — PASS. Полный disposable browser E2E — NOT RUN; известный
общий OpenAPI validation FAIL описан в журнале #1818 и не скрыт.

Миграция20261019000100 применена штатным migration tool: PASS, Job UID
94524769-de4d-4701-bb5f-af4ccee75cf8. После применения файл не менялся.
CP/API обслуживают sourcefc7ead5f из отдельного чистого клона; host/Pod
SHA256 embedded policy совпадает. Compiled nginx PWA использует OCI digest
sha256:098d53ada537ca3242a6f57f56b6a3393cd5f666dc46eb4f61f8f5e09ec48b7d.
Публикация и оба scoped release — PASS; CP/API/PWA updated/ready2 из2.
Существующий hot-source mask сохранён; source-mask нового клона подготовлен
до применения. SSO и соседние компоненты не менялись.

Живой Chrome: recovery GET200, ETag1, WAITING_OWNER, unknown1, canResolve=true;
понятная причина в корзине. Desktop и390×844 просмотрены по скриншотам:
горизонтального переполнения нет, checkbox пустой, submit disabled. Outside
click и Escape закрывают окно; после повторного открытия checkbox пустой,
ложного stale нет. Console без error/warn, неожиданных HTTP ошибок нет;
realtime после восстановления подключён. Recovery POST не выполнялся.
В ограниченной выборке backend логов последних7 минут error/fatal/panic нет.
Файл контрольного другого проекта: HTTP200,42байта, исходный SHA256 совпал;
карантинный файл по-прежнему403 (ожидаемый отказ).

Живое решение владельца, HTTP202 после него, исчезновение проекта и последующая
физическая очистка — NOT RUN: агент не подтверждает необратимую потерю за
человека. «Kodex | Dev» остаётся PURGE_PENDING до отдельного checkbox и клика
в интерфейсе. Другой ранее зависший проект уже DONE и отсутствует в списке.
Никаких ручных UPDATE, поддельных CLEANED или сброса receipt не выполнялось.
Последующие коммиты журналов не меняют проверенный исполняемый код.

### Повторное зависание после решения владельца19.10

Владелец сохранил решение: project version4, prepared intent OWNER_ABANDONED,
recovery OBSERVING. Повторное согласие не требуется. Live worker обеих реплик
доходит до finalize, но пяти­минутный budget отменяет SQL построения графа.
PostgreSQL context указывает на динамические INSERT project_purge_targets;
блокирующих внешних транзакций у выполняющего purge нет. История содержит
около55тыс. run_events; прежние маленькие component fixtures этот масштаб
не проверяли. EXPLAIN подтвердил, что прежний index condition ограничивал
только transaction_id, а relation_id оставался join filter.

Новая forward migration20261019000200 ограничивает indexed lookup точным
catalog-owned relation_id для каждого ребра и каждой таблицы. Финальное
удаление использует типизированное равенство всех PK-колонок сохранённого
row_key вместо вычисления JSON для каждой пары victim/target. Устойчивый PK
сохраняет корректность после ON DELETE SET NULL. Табличные/edge fingerprints,
tenant/project проверки, row locks, receipts, context и atomic PROJECT_PURGED
не меняются; отдельного события или grant нет. Rollback/timeout оставляют
прежний PENDING, повтор использует тот же authoritative inventory. Миграция
проверяет точный ожидаемый SQL-шаблон и закрыто отклоняет неизвестную форму.
Применённая20261019000100 не редактируется.

- [x] Disposable: recovery/trash/immutable moved lineage, большая история55тыс.,
  чужие события сохранены, terminal receipt и очистка private targets.
- [x] Migration CLI: exact new profile, replay, stale readback; unit/code checks.
- [x] Независимые product/security/architecture review точного SHA.
- [x] Private pre-migration backup, штатная migration, live worker DONE.
- [x] Chrome корзина/Console/Network, сохранность другого проекта и receipt.

Первый исправленный live проход дошёл до boundary validation вместо timeout:
две организационные audit_events с project_id=NULL ссылались на сотрудника
удаляемого проекта. Непроектная история не должна удаляться по этой ссылке.
Read-only TEMP closure выявила audit_events/null2/foreign0, не меняя рабочих
строк. Forward migration20261019000300 до построения графа снимает только
assistant_agent_id у audit того же tenant, не принадлежащего удаляемому
проекту, если FK указывает на его точного сотрудника. Сам audit, root actor,
action/resource/outcome/summary и другой project сохраняются. Guard не
ослаблен: другая организация по-прежнему закрыто отклоняется. Контекст
создан только внутри подтверждённой purge transaction после inventory proof;
rollback возвращает также снятые ссылки. Проектный audit удаляется как прежде.
Synthetic global и foreign-project audit проверяют сохранение данных и NULL
только этой физической ссылки. Применённая000200 не редактируется.

Следующий live проход дошёл до DELETE и откатился по
required_workflow_launches_workflow_version_id_fkey. Двенадцать новых NO ACTION
FK внутри graph не были DEFERRABLE, хотя прежний purge использует SET
CONSTRAINTS ALL DEFERRED. Forward000400 приводит ровно внутренние связи двух
известных новых таблиц к DEFERRABLE INITIALLY IMMEDIATE; не меняет ON DELETE,
состав графа или commit-проверку integrity. Добавлен fail-closed runtime
guard на любое будущее такое рассогласование и component schema assertion.
Применённые000100/000200/000300 не меняются. Это устранение пропущенной
интеграции новых tables в прежний lifecycle, не отключение foreign keys.

### Подтверждённое завершение19.10

Исполняемый SHA5eb66f38f4659c58a9fb883d86e22a3bebeaebde. Полные CP Go tests
и vet — PASS. Итоговые component recovery/trash — PASS5.570s;
trash/workflow launch с owner cancel, retry и nested outcomes — PASS36.823s.
На итоговом SHA большая история55000 событий удалена за14.418s, suite
PASS25.811s; чужая история сохранилась. Migration CLI25 — PASS, три
направления review итоговой дельты без P0/P1/P2. Полный повтор всех PostgreSQL
component suites и disposable browser E2E на5eb66f38 — NOT RUN; это адресная
проверка исправления, не новая полная приёмка MVP.

Штатно применены000200/000300/000400 с exact readback PASS. Последний Job UID
cda36fa9-333c-4795-a945-cdfa5da06790. CP source5eb66f38 доставлен scoped release,
две обновлённые реплики готовы; host/Pod SHA256 файла000400 совпадает.
API/PWA не пересобирались: исполняемый frontend/gateway код не менялся.
Private pre-migration dump375950939байт, archive TOC PASS; full restore NOT RUN.

Authoritative readback13:08:57UTC: receipt DONE,320270 связанных строк,
projectPresent=false. purged_at13:06:12.261659UTC соответствует началу
SQL statement, не отдельному измерению времени commit. Private targets/context
пусты, PROJECT_PURGED ровно один. Chrome самостоятельно получил realtime update:
«Корзина пуста»; после fresh reload то же. Скриншоты просмотрены, Console без
error/warn, relevant Network200, соединение подключено.

Две непроектные записи audit сохранены: count2 и SHA256 всех полей, кроме
assistant_agent_id, совпали до/после; сняты только эти две ссылки. Контрольный
файл другого проекта —200,42байта, прежний SHA256. Surviving recovery GET200
после удаления: projectPresent=false, OBSERVING, cleanupPendingCount1,
canResolve=false. Это честный технический контроль прежнего неизвестного Put,
не незавершённое удаление проекта и не подтверждённая физическая очистка этого
неопределённого объекта. Ledger detached, имена/тип и описательные данные сняты;
нового owner согласия или ручных UPDATE не потребовалось.

Предыдущие FAIL/NOT RUN в журнале сохранены как история; они не переименованы
задним числом. Последующие финальные journal-коммиты не меняют исполняемый код.

## Папки результатов #2519

Владелец или администратор организации отправляет `POST /api/v1/projects/{projectRef}/purge` из корзины.
Control API Gateway проверяет сессию и CSRF, передаёт в `PurgeProject` проверенный
контекст, `If-Match` и ключ идемпотентности. Control Plane разрешает проект
в пределах организации, проверяет роль участника и версию проекта.
Ответ 202 подтверждает переход к `PURGE_PENDING`. Штатная фоновая обработка
и автоматическая очистка по сроку используют одну процедуру завершения.

| Шаг | Условие, результат и повтор |
| --- | --- |
| Миграция 20261217000300 → 20261217000400 | В режиме обслуживания мигратор проверяет владельца, исходный текст, права, родительский ключ и оба графа. В одной транзакции меняются только контрольные суммы и размеры графа. Без бизнес-события. Повтор проверяют по журналу Goose и каталогу. |
| Частичная очистка | До подтверждения внешних операций папка остаётся привязана к документу. Конфликт или несовпадение графа отменяет транзакцию завершения без события. Повтор проверяет исходную опись, версию и квитанцию. |
| Завершение | `FinalizeProjectPurge` передаёт идентификаторы организации и проекта вместе с дайджестом описи в `purge_project_database`. Связь `vfs_result_files.artifact_id → artifact_heads.id` удаляет папку каскадно. Путь не определяет права. Та же транзакция отмечает квитанцию DONE и публикует через outbox одно `PROJECT_CHANGED` со статусом `PURGED` для обновления списка проектов. Отдельного события папки нет. |

При неизвестном исходе проверить версию, историю и каталог текущего задания.
Повторно запускать удаление вручную не требуется. Возврат схемы возможен
только компенсирующей миграцией с проверкой полного графа.

Локальные проверки в отдельной PostgreSQL выполняются командами
`bash scripts/tests/control-plane-postgres-test.sh --vfs-result-folder-upgrade`
и `bash scripts/tests/control-plane-postgres-test.sh '^Test(ProjectPurgeRecoveryAdopted|RuntimeImagePreparation)Component$'`.
