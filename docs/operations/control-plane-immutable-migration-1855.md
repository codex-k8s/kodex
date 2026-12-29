---
id: OPS-CP-IMMUTABLE-MIGRATION-1855
title: Адресная immutable-миграция outbox Control Plane
type: operation-plan
status: approved
owner: manager
version: 1.3.6
updated: 2026-12-28
---

# Миграция outbox — #1855

Источник: <https://github.com/codex-k8s/kodex/issues/1855> и проверка #1830.
Это закрытый профиль `outbox-index` существующего
`tools/release/control-plane-migration.mjs`, только для `k3d-kodex`,
`kodex-system`, migration version `20261025000100`. Остальные migration profiles
не получают права этого профиля; отдельный `server-workflow` описан ниже. Новые ключи, роли, NetworkPolicy,
host mounts, доступ моделей и универсальный deploy framework не создаются.

## Диагностика подключения CLI

`/usr/local/bin/control-plane-cli check` использует тот же явно выбранный
`CONTROL_PLANE_POSTGRES_ADMIN_DSN_FILE`, что и `up/status`, но выполняет только
разбор pgx config, открытие database/sql handle и один `PingContext`. Goose,
`StatusContext`, чтение/создание таблицы версий и migration SQL не вызываются.
Успешный stdout: `PostgreSQL connection check completed` и перевод строки.
Это проверка выбранного соединения, а не schema readiness, runtime grants,
права на DDL или разрешение миграции. Штатный migration tool не запускает её
автоматически; отдельный live diagnostic Job требует своего разрешения.

Начальный ping всех трёх команд ограничен десятью секундами и меньшим caller
deadline; отмена до/во время/сразу после ping запрещает успешный исход.
`up/status` затем используют исходный caller context, без нового migration
deadline и без повторов SQL. `status` Goose способен инициализировать таблицу
версий и потому не является read-only заменой `check`.

| Исход | Goose / состояние / событие | Авторитетный результат |
| --- | --- | --- |
| `check` PASS | Никаких Goose/migration SQL и domain events | Только fixed stdout после успешного ping; handle закрывается |
| Config/file/parse FAIL | Goose не вызывается | Exit1; закрытые `stage/error_class`, без DSN/path/error text |
| Ping FAIL/deadline/cancel | Goose не вызывается, повторов нет | Exit1; typed cause остаётся приватной, stdout успеха отсутствует |
| `up/status` после ping | Единственный прежний Goose path; новый event не создаётся | Goose version state/readback прежнего migration lifecycle |
| Goose FAIL/partial | Migration SQL не повторяется | Exit1; закрытая диагностика; прежний authoritative migration readback |

Классификация сначала проверяет типизированные PostgreSQL/TLS/config ошибки,
затем cancellation/deadline и общий stdlib-only network classifier.
SQLSTATE нормализует `errorclass.Postgres`; неизвестная причина остаётся
`unknown`. Если pgx database/sql adapter уже заменил ошибку на
`driver.ErrBadConn`, исход — `bad_connection`: исходные TLS/DNS причины не
угадываются. Raw upstream errors, hostname, user, database, query и DSN не
печатаются. На CLI process boundary та же защита действует для broker path.

## Порядок и граница доступности

Обычный RollingUpdate нового CP перед индексом ненадёжен: bounded claim может
завершить новый процесс до Ready; `maxUnavailable=0` сохранит старые Pod с
дорогими запросами. Сначала требуется согласованное окно недоступности CP.
Отсутствие активных модельных ходов, задач и других поставок проверяет оператор.
API/PWA, PostgreSQL, брокер и соседние приложения этим инструментом не меняются.

| Фаза | Полномочие и эффект | Восстановление |
| --- | --- | --- |
| `plan` | Только read; UID/RV/spec CP, namespace/cluster, SA/Secret/CA metadata, source/build/publication pins | Новый приватный plan, эффектов нет |
| `check` | Один create-only read-only Job, canonical init и CLI `check`; CP остаётся2Ready | Durable CHECK_CREATE_INTENT; UNKNOWN разрешает только readback прежнего имени/UID |
| `stop` | Durable intent, CAS exact UID/RV, replicas `2→0` и собственный marker | Polling budget120секунд для exact Deployment/ReplicaSet Pod join; UNKNOWN требует inspect |
| `apply` | Только после stop/join; один create-only exact Job | Durable CREATE_INTENT запрещает повторный create, включая отсутствие Job после UNKNOWN |
| `inspect` | Только Kubernetes read; безопасный статус и journal readback | Фактический Job UID, imageID и exact goose version; без повторения effects |
| `resume` | После authoritative Job terminal и прекращения всех его процессов: CAS replicas `0→2` | Возвращает прежний exact CP image независимо от PASS/FAIL миграции; ожидает2 Ready с polling budget120секунд |

После `resume` новый bounded CP устанавливается отдельным свежим штатным
`scoped-release.mjs` plan. Migration tool не меняет CP image. Ни `stop`, ни
`resume`, ни `apply` не запускаются автоматически при ошибке другой фазы.
API reads имеют отдельный timeout30секунд (процесс kubectl —35секунд);
текущий read может завершиться после polling budget, поэтому это не обещание
общей длительности команды120секунд. Все запросы и число effects ограничены.
До stop нужен свежий check PASS: exact Job/Pod UID, imageID, init/main exit0,
restart0 и фиксированный success stdout CLI. Его completionTime не старше5минут;
повторный inspect не продлевает эту свежесть. Failed, RUNNING, UNKNOWN или stale
check оставляет CP без PATCH. Оператор обязан завершить восстановление CP после terminal Job, в том числе
после DDL FAIL. Если CREATE_INTENT уже записан, но Job не найден, исход UNKNOWN:
resume и новый create закрыты до отдельного разбора владельцем; отсутствие
объекта не доказывает отсутствие ещё исполняющегося запроса create.

## Предварительные условия

1. Полный clean source SHA содержит канонический файл
   `services/internal/control-plane/cmd/cli/migrations/20261025000100_outbox_unpublished_predecessor_index.sql`.
   Это последняя миграция в source. Build receipt `control-plane` обязан иметь
   **тот же exact SHA**; publication plan/evidence относятся к тому же
   context/cluster/namespace и digest. Ancestor build в этом узком профиле
   не принимается. После интеграции tool/docs образ при необходимости собирается
   заново штатным stable build/publish механизмом.
   Этот же образ обязан включать CLI `check` с bounded10секунд Ping и без Goose;
   версия `status` для read-only connection probe не используется.
2. Подготовлены приватные `0700` каталог, `0600` plan/render/evidence. Передаётся
   штатный offline render `deploy/k8s/overlays/staging/control-plane`;
   используются только его `Job/control-plane-migrate` и точные existing refs.
   Отсутствие `app.kubernetes.io/part-of` разрешено только на исходном render;
   если метка присутствует, допускается только `kodex`. Namespace, staging,
   component, CLI, env и mounts проверяются строго; новая Job всегда получает
   `part-of=kodex`. Full release lock и ручная правка labels не нужны.
   Отсутствие живого базового Job после TTL допустимо. Нельзя передавать старый
   host-source render вместо immutable base.
3. Existing SA `control-plane-migrator`, Secret
   `control-plane-postgres-migration` и CA ConfigMap
   `control-plane-postgresql-ca` должны иметь существующую authority. Для SA и
   Secret требуется `app.kubernetes.io/part-of=kodex`; для CA — exact
   `trust.cert-manager.io/bundle` и единственный controller ownerRef на
   `Bundle/control-plane-postgresql-ca`, совпадающий с actual Bundle UID/RV.
   Bundle source — только `kodex-installation-ca/tls.crt`, target — `ca.pem`
   только в `kodex-system`; actual spec должен совпасть с canonical
   `deploy/k8s/base/platform-state/ca-bundles.yaml` принятого source.
   Tool запрашивает metadata и публичные source/target refs Bundle,
   без data/stringData, содержимого сертификата и без чтения DSN.
   UID/RV закреплены и проверяются до остановки/создания и при migration readback.
   Existing Secret mutable: на всё окно исключаются сторонние writers/rotation.
   Эти rechecks не являются атомарной блокировкой Kubernetes credential rotation.
4. Прежний CP — healthy immutable replicas2, без hostPath; одновременные
   rollout/config writers приостановлены. Plan фиксирует его spec digest и image.
   Подмена UID, spec или metadata marker закрыто отклоняется.
5. Registry DNS/CA/node trust уже настроены существующим stable delivery.
   Image имеет вид `registry.local.kodex/kodex/control-plane@sha256:...`.
   Publication PASS означает `REGISTRY_PUBLICATION_ONLY`, а не node pull PASS:
   actual imageID впервые проверяется у exact check Job-owned Pod.
6. V2 plan закрепляет UID Pod/StatefulSet PostgreSQL и hash
   `tools/release/control-plane-migration-precondition.sql` из принятого source.
   Existing `Operator.sql` kubectl/psql transport используется только для
   `BEGIN REPEATABLE READ READ ONLY` с statement5s/lock500ms. Проверяются old goose
   `20261020000200`, отсутствие индекса и нулевые owner-счётчики runs/nodes/turns,
   leases/builds/admissions/promotions/archive/catalog/renewal, включая ожидания
   владельца и UNKNOWN renewal. Secret/DSN/query text/payload в результате нет.
   После stop дополнительно требуется отсутствие всех прежних claim sessions.

## Команды оператора

`QA_SOURCE`, `CP_SHA`, `PUB_PLAN`, `PUB_EVIDENCE`, `MIGRATION_DIR`
ниже содержат только пути/публичный SHA, не значения credentials. `PUB_EVIDENCE`
— свежий двухстрочный `apply.jsonl` либо подтверждённый `readback.jsonl` штатной
publication: INTENT exact plan hash → PASS. Failed/UNKNOWN receipt не подходит.

```bash
umask 077
mkdir -m 700 "$MIGRATION_DIR"
kubectl --context k3d-kodex kustomize \
  "$QA_SOURCE/deploy/k8s/overlays/staging/control-plane" > "$MIGRATION_DIR/base.yaml"
node tools/release/control-plane-migration.mjs plan \
  --context k3d-kodex --profile outbox-index \
  --source "$QA_SOURCE" --revision "$CP_SHA" --base-render "$MIGRATION_DIR/base.yaml" \
  --publication-plan "$PUB_PLAN" --publication-evidence "$PUB_EVIDENCE" \
  --plan "$MIGRATION_DIR/plan.json"
```

Оператор читает plan, подтверждает exact SHA/digest, исходные UID/RV, окно
недоступности и отсутствие моделей. Сначала выполняет check при работающем CP:

```bash
node tools/release/control-plane-migration.mjs check \
  --context k3d-kodex --profile outbox-index \
  --plan "$MIGRATION_DIR/plan.json" --evidence "$MIGRATION_DIR/attempt.jsonl" \
  --confirm APPLY-STAGING-CP-MIGRATION
```

`RUNNING` требует inspect/check того же plan/journal, без повторного create.
`PASS` подтверждает только доступность соединения с точным DSN/TLS внутри
доверенного CLI процесса; credentials не попадают в operator output. Ожидаемый
stdout: `PostgreSQL connection check completed`. Иной вывод не даёт PASS.
Новый operational plan содержит `checkIdentity:"plan-id-v1"`: имя readonly
Check Job включает версию миграции и 12 hex от доменно-разделённого hash
`plan.id`/profile. Оно неизменно для этого plan; Job сохраняется без TTL.
После UNKNOWN допустим только readback того же имени/UID, без нового create.
Retained operational plan без `checkIdentity` читается с прежним именем
версии/attempt; инструмент не переписывает его. Неизвестное значение поля
отклоняется. Старый инструмент, не поддерживающий поле, для нового plan
не используется. Удаление Job и parent receipts не выполняется.

Если прежний readonly CHECK доказанно terminal, CP ещё работает и нет STOP
marker/DDL Job, новый независимый pre-STOP plan может получить свежий CHECK,
сохранив старые Job/UID/journal. Это не новая DDL attempt: имя up Job и лимит
`attempt1–2` неизменны; existing DDL Job либо STOP marker закрывает такой plan.
Живой или неопределённый CHECK сначала требует разрешения его прежнего
lifecycle. Пятиминутная свежесть PASS перед STOP не увеличивается.
После PASS и fresh owner-preflight разрешается отдельный stop:

```bash
node tools/release/control-plane-migration.mjs stop \
  --context k3d-kodex --profile outbox-index \
  --plan "$MIGRATION_DIR/plan.json" --evidence "$MIGRATION_DIR/attempt.jsonl" \
  --confirm APPLY-STAGING-CP-MIGRATION
```

`STOPPED` доказывает отсутствие живых процессов exact Deployment lineage,
включая terminating старые Pod. Перед созданием up Job инструмент повторяет
закрытый readonly owner-preflight и требует0 прежних claim sessions. Root может
дополнительно сохранить расширенный metadata snapshot прежнего ordering key.
Перед `up` требуется exact исходная goose version `20261020000200` и indexAbsent;
уже применённая версия и любые другие pending migrations закрывают новый create,
поскольку embedded CLI `up` применяет все ожидающие версии.

```bash
node tools/release/control-plane-migration.mjs apply \
  --context k3d-kodex --profile outbox-index \
  --plan "$MIGRATION_DIR/plan.json" --evidence "$MIGRATION_DIR/attempt.jsonl" \
  --confirm APPLY-STAGING-CP-MIGRATION
node tools/release/control-plane-migration.mjs inspect \
  --context k3d-kodex --profile outbox-index \
  --plan "$MIGRATION_DIR/plan.json" --evidence "$MIGRATION_DIR/attempt.jsonl"
```

Job имеет `backoffLimit:0`, deadline300секунд, TTL86400, requests25m/32Mi,
limits250m/128Mi, `Always` pull, один container с
`/usr/local/bin/control-plane-cli up`, uid/gid10001, read-only root, dropALL,
seccompRuntimeDefault, `automountServiceAccountToken:false`. Только миграторский
DSN file mount и CA mount; source/cache mounts и envFrom отсутствуют.
И check, и up сохраняют canonical `wait-for-postgresql` init: exact pinned
postgres18.3-alpine3.23 image, фиксированные host/port5432, `pg_isready` timeout2s
и sleep2s под общим deadline Job300s. Init не получает auth/DSN/CA mounts, envFrom
или SQL; он проверяет accepting server, а exact TLS/auth проверяет CLI Ping.
Allow rules NetworkPolicy могут примениться после старта Pod, поэтому первый
неудачный Ping не доказывает постоянный конфигурационный запрет. Concrete причина
первого failed Job остаётся UNKNOWN; отсутствие startup barrier доказано.
Mode CA задаётся явным decimal288, DSN volume292. Schema SQL ограничивает DDL
lock timeout8секундами и statement timeout30секундами внутри goose-транзакции.
При lock timeout нет ручного cancel/skip/drop или бесконечного retry.

`RUNNING` означает лишь наблюдаемую незавершённую Job. `PASS` требует exact
goose version **и** одного exact Job-owned Pod без restart, с успешным exit и
фактическим imageID. `READBACK_UNCONFIRMED` и `FAIL` возвращают exit1.
Ни лог, ни Complete по отдельности не доказывают успешную поставку.

После authoritative terminal Job и прекращения всех её процессов обязательно
восстановить прежний CP, даже если migration readback дал FAIL/UNCONFIRMED:

```bash
node tools/release/control-plane-migration.mjs resume \
  --context k3d-kodex --profile outbox-index \
  --plan "$MIGRATION_DIR/plan.json" --evidence "$MIGRATION_DIR/attempt.jsonl" \
  --confirm APPLY-STAGING-CP-MIGRATION
```

Resume не зависит от доступности исходного checkout и свежести credential
metadata: он восстанавливает exact прежний CP spec. Он запрещён при ещё
исполняемой/неизвестной Job, чужом UID, изменённом CP spec или незавершённых
процессах мигратора. Failed DDL может вернуть прежнюю деградацию outbox;
`RESUMED` подтверждает доступность прежнего бинарника, а не исправление #1855.

## UNKNOWN, restart и возврат

Журнал fsync сохраняет intent до effects. После неизвестного stop/resume
сначала отдельный inspect того же plan/journal. Если desired state уже виден,
повторный вызов лишь ожидает readback. Если PATCH не применился, повторный CAS
допустим только после durable inspect точного прежнего RV; blind retry запрещён.
Если после UNKNOWN stop всё ещё виден прежний spec, resume не объявляет
`UNCHANGED`: запоздавший stop ещё возможен. После inspect сначала завершается
тот же CAS stop/join, затем разрешается resume; старый RV уже не сможет вновь
остановить восстановленный CP.
После CREATE_INTENT apply никогда не создаёт вторую Job. Первая наблюдённая
Job UID закрепляется и после lost ACK; её replacement отклоняется.
Те же правила применяются отдельно к CHECK_CREATE_INTENT/CHECK_READBACK.

## Явная attempt2 после известной failed попытки

V1 plan первой поставки остаётся доступен для исторического inspect/resume.
Новый check/stop/create требует V2. Attempt2 создаётся только явным plan с
двумя ссылками на существующие приватные **неизменяемые** parent receipts:

```bash
node tools/release/control-plane-migration.mjs plan \
  --context k3d-kodex --profile outbox-index \
  --source "$QA_SOURCE" --revision "$CP_SHA" --base-render "$MIGRATION_DIR/base.yaml" \
  --publication-plan "$PUB_PLAN" --publication-evidence "$PUB_EVIDENCE" \
  --predecessor-plan "$PREVIOUS_PLAN" --predecessor-evidence "$PREVIOUS_JOURNAL" \
  --plan "$MIGRATION_DIR/plan.json"
```

Требуются exact parent plan hash/source/publication proof; actual failed Job UID
совпадает с durable create/readback receipts, Job spec/marker не изменились,
все её Pod-процессы завершились. Parent journal должен содержать FAIL readback
и RESUME_ACK, не иметь active writer lock; current old CP — тот же UID/spec,
image и2Ready. Readonly old-goose/indexAbsent/zero-owner gate проходит заново.
UNKNOWN без доказанного failed terminal, отсутствующая Job, чужой UID, незавершённый
Pod или утраченный parent receipt закрывают retry. Child закрепляет parent bytes
hash; последующее изменение parent journal блокирует check/stop/apply.
Для этого допускается отдельная приватная копия metadata-only parent plan/journal
с теми же exact bytes: дальнейший readback исходного журнала не меняет snapshot.
Копии — owned regular0600, без symlink/hardlink; credentials туда не входят.

Child использует фиксированное DDL имя `...-attempt2` и отдельное
plan-scoped имя CHECK, сохраняет исходные Jobs и receipts; его stop меняет
marker только CAS `parentPlanHash→childPlanHash`.
Child после этого проходит весь check/stop/apply/resume lifecycle заново на
точном свежем source/image. Повторная attempt2 из attempt2 и automatic attempt3
не поддерживаются. Новый child plan не является разрешением на живой запуск:
нужны review итогового SHA и отдельное решение root на exact plan/window.

При SIGKILL локальный journal lock сохраняется: inspect остаётся доступен
read-only и возвращает `evidenceReadOnly:true`. Этот режим не пишет durable
readback и не открывает mutations. Владелец отдельно проверяет owner/inode
exact lock, PID и отсутствие работающего writer; только после подтверждённого
завершения процесса допускается удаление **этого локального lock**, без
изменения plan/journal. PID reuse/живой процесс запрещает снятие lock. Затем
повторяется обычный inspect и нужная фаза. Автоматического unlink lock нет.
Утрата plan/journal или постоянное отсутствие Job после DDL CREATE_INTENT требует
отдельного owner recovery, а не нового plan/idempotency key.

После PASS дополнительно проверить index definition/validity, goose version,
продвижение прежнего outbox ordering key и browser realtime delta/resync.
Индекс остаётся forward-only; возврат старого приложения его не удаляет.
Полная приёмка восстановления realtime этим operator unit не объявляется.

## Явная attempt2 после failed connection-check

[#1918](https://github.com/codex-k8s/kodex/issues/1918) закрывает отдельный путь:
предварительная Job может завершиться Failed до STOP и до любого DDL,
например, при недоступном node DNS. Удалять такую Job и повторять create
с прежним именем нельзя. Оператор выполняет inspect прежнего плана, устраняет
причину и создаёт attempt2 с теми же `--predecessor-plan` и
`--predecessor-evidence`, что показаны выше. Новый source/image допустим только
после обычной проверки чистого SHA и immutable publication; версия миграции
и профиль должны совпадать с предшественником.

План отмечает предшественника как `stage=CHECK`. Его UID относится к check Job,
а не к DDL Job. Прежний CP ещё не получил marker остановки, поэтому начальное
состояние требует отсутствия profile annotation. После нового STOP marker
принадлежит уже child plan. Это не ослабляет прежний путь `stage=MIGRATION`,
который требует failed DDL, RESUME_ACK и marker parent plan.

| Состояние предшественника | Допустимое действие и доказательство |
| --- | --- |
| Check RUNNING или UNKNOWN | Только наблюдение прежнего plan/Job; нет новой попытки |
| Check Failed до эффектов | CHECK_READBACK FAIL, одна CHECK_CREATE_INTENT, единый UID, точные spec/marker и отсутствие живых Pod разрешают один новый plan |
| Check PASS до эффектов, STOP больше не принимает прежнюю freshness | Новый независимый pre-STOP plan получает свой readonly CHECK при работающем CP и отсутствии STOP marker/DDL Job; старые Job/UID/receipts сохраняются. Явный CHECK predecessor attempt2 также остаётся поддержан |
| Есть STOP/RESUME intent либо DDL Job/intent | Путь CHECK запрещён; нельзя переименовать неопределённый эффект в безвредную предварительную проверку |
| Нет Job, чужой UID, изменённый spec или активный Pod | Закрытый отказ, без create и удаления старых ресурсов |
| Parent journal изменился после plan2 | Новые check/stop/apply запрещены; хеш журнала привязан к child plan |
| Attempt2 завершилась неудачей | Attempt3 запрещена; диагностика и независимые проверки продолжаются отдельно |

Child повторяет owner precondition и connection-check, затем обычные
stop/join → DDL → readback → resume. Сохраняются все старые Jobs и квитанции.
До child STOP CP остаётся на прежнем числе реплик; миграция создаётся только
после нового положительного check. Безотносительно причины отказа check
никакой успех миграции или доступность immutable-релиза не предполагаются.

Для PASS-предшественника сохраняется пятиминутное ограничение check перед STOP:
старый PASS не продлевает полномочия, а открывает только отдельную свежую проверку.
Любой STOP/PAIR_STOP, HANDOFF/PAIR_HANDOFF, RESUME либо DDL intent закрывает этот
путь; успешная DDL не становится предшественником для повторного исполнения.

## Regular patch-file для portable pair — #1977

Штатные переходы CP/RC используют существующий primitive #1350 из
`scoped-release.mjs`: JSON patch записывается в regular file0600 внутри
нового private каталога0700. Dry-run и actual patch читают один файл; UID,
resourceVersion и полный before-spec CAS сохраняются. Полный spec не попадает
в argv. `finally` удаляет файл и каталог при успехе и при отказе.

Причина прежнего отказа — Linux ENXIO при попытке kubectl повторно открыть
`/dev/stdin`, полученный от Node child pipe. Это transport boundary, а не
разрешение повторять неопределённый patch. Mailbox сохраняет прежний экспорт
`withMailboxPatchFile`, который ссылается на тот же общий primitive.

| Состояние | Следующий шаг и сохранённая граница |
| --- | --- |
| Dry-run отказал | Actual patch и pair intent не выполняются; plan и журнал сохраняются |
| Actual patch дал UNKNOWN | Отдельный inspect связывает прежние UID/spec/RV; дальнейшая та же фаза проходит прежние journal/CAS guards |
| Patch подтверждён | Файл удаляется, затем прежний observer проверяет stage и положительное завершение процессов |
| Новый CLI читает retained plan | Application source, Job/spec, schema, ABI и plan bytes не меняются; инструмент не переписывает прежние receipts |

Локальная проверка использует реальный `kubectl patch --local`: прежний stdin
отклоняется, regular file проходит exact CAS, stale RV отклоняется. Portable
CLI fixture проводит все пять pair-переходов через этот настоящий локальный
patch engine; dry-run/actual failures и lost ACK проверяют cleanup и отсутствие
слепого повтора. Кластер и внешние сервисы для этих тестов не используются.

## Serving lineage и сохранённая история Jobs — #1977

Portable pair и основной CP observer читают namespace inventory ReplicaSets,
Pods и Jobs через компактную проекцию identity/labels/ownerReferences без spec и
annotations соседних workloads. Полные объекты выбранных Pods и их Job owners
читаются отдельными bounded запросами; UID/lineage сверяются с discovery и
повторным metadata snapshot. Общий buffer Kubernetes transport не увеличивается.
В serving scope входят Pods с app name компонента и все точные
Deployment→ReplicaSet descendants, даже если их labels изменились. Узкий selector
по component label не заменяет эту проверку: Service может выбирать по app name.

| Наблюдение | Поведение |
| --- | --- |
| Завершённый bootstrap/migration/check CLI Pod | Исключается из serving replicas только при текущем Job UID/controller lineage, известных имени/ServiceAccount/CLI command/image, совпадении template и завершении всех main/init/ephemeral containers |
| Неизвестный Job, foreign ReplicaSet либо изменённый execution | Закрытый отказ; label и terminal phase не назначают ownership |
| Running/waiting container, неполные статусы, NodeLost/Unknown | Нет положительного join; сохранённая история не скрывает возможного writer |
| Собственный Deployment Pod с изменёнными labels | Остаётся в inventory через ReplicaSet UID и препятствует ложному stopped/ready |

История не удаляется, новые Job/Pod не создаются этим observer. Исключение из
serving replicas не является миграционным PASS: фактическая migration/check
Job по-прежнему проходит отдельный exact readback и schema postcondition.

## Локальная проверка

```bash
make test-control-plane-migration
```

Node tests используют canonical base и реальные subprocess CLI с изолированным
kubectl fixture. Покрываются authority/source/publication drift, отсутствие
secret payload reads, lifecycle, потеря ACK create/stop/resume, SIGKILL,
UNKNOWN/CAS fences, чужие UID, timeout/join и возврат прежнего image после FAIL,
check/init identity/expiry и known-failed attempt2 с неизменяемыми parent receipts.
Живые stop/DDL/resume/node pull и browser acceptance — отдельные NOT RUN до
явного запуска root. Context7 недоступен (`Invalid API key`); сверены официальные
[Kubernetes Job](https://kubernetes.io/docs/concepts/workloads/controllers/job/)
и [object identity](https://kubernetes.io/docs/concepts/overview/working-with-objects/).
Проверен также официальный [NetworkPolicy Pod lifecycle](https://kubernetes.io/docs/concepts/services-networking/network-policies/#pod-lifecycle).


## SERVER_DAG_V1: закрытый переход 002 → 010 — #1836

Профиль `server-workflow` использует тот же immutable оператор и порядок
`plan → check → stop → apply → inspect → resume`, тот же staging context,
namespace, migrator identity и неизменные mounts. Он принимает только прежнюю
Goose `20261026000200` и полный последовательный source003…010 с последней
миграцией `20261026001000_workflow_effect_execution_rejoin.sql`. Source SHA, clean tree,
канонический render, build receipt и publication должны совпадать точно.
Более поздний source head, пропущенный файл, частично применённая schema или
прежний профиль `project-purge-authority` не дают обхода этого ограничения.
Миграции003…009 и их уже применённые bytes не переписываются.

Для всех команд раздела «Команды оператора» выбирается
`--profile server-workflow`; остальные аргументы, приватные plan/evidence,
свежий check не старше5минут, явный confirm и журнал UNKNOWN остаются прежними.
Precondition и postcondition назначаются инструментом:
`server-workflow-migration-precondition.sql` и
`server-workflow-migration-postcondition.sql`; их bytes входят в plan.
Клиент не передаёт SQL или ожидаемую Goose версию из payload.

| Граница | Обязательная проверка | Закрытый исход |
| --- | --- | --- |
| До plan/check/stop | Goose002, отсутствие9новых колонок,6guards/constraints и4helpers; прежние reader/retention и purge authority ACL; нулевые active work counters | Частичная schema, другой owner/ACL или активная работа не дают STOP/apply |
| После stop | Exact CP Deployment/ReplicaSet/Pod lineage завершён; те же owner counters нулевые, старых claim sessions нет | Новая работа или неизвестный результат остановки требуют inspect, не CREATE |
| После единственной up Job | Goose010;9колонок,6constraints,2indexes,6trigger guards и4helpers; exact bodies/metadata, INVOKER, runtime EXECUTE и PUBLIC revoke | Exit0/лог Goose без schema proof не дают PASS |
| VFS/retention/purge | Сохранены canonical reader и1859retention с узким SERVER дополнением;105relations/284FK, прежние283FK неизменны и добавлен только exact physical-origin FK; guard fingerprint соответствует всему графу | Изменение старых ACL/CLEAN/UNKNOWN или purge edge закрывает PASS |
| После terminal | Прежний CP возвращается тем же CAS/resume; новый CP доставляется отдельным release | Migration PASS не доказывает dispatcher, runtime или browser acceptance |

Окно недоступности CP обязательно: нельзя запускать migration одновременно с
его workers или активным workflow/run/model turn. Оно не требует изменения
API/PWA, брокера, общих credentials, runner admission policy или иных приложений.
Перед остановкой оператор прекращает запуск новой работы штатным порядком
текущего QA-профиля; инструмент сам не отменяет пользовательские runs/gates.
Ненулевой счётчик закрывает план вместо автоматической отмены. После успешного
resume оператор читает exact version/Pod imageID, затем отдельным новым plan
доставляет совместимый CP и выполняет приёмку SERVER_DAG_V1.

DDL forward-only: этот профиль не выполняет `down`, ручной DELETE history или
очистку новых журналов. До первой активации SERVER_DAG_V1 прежний exact CP
можно вернуть существующим resume после terminal мигратора; это восстановление
процесса, а не доказательство бизнес-совместимости любого старого образа. После
записи SERVER roots, capture/attempt/input/exception/effect journals приложение
восстанавливается только совместимым roll-forward/forward-compatible образом.
Обычный старый CP не объявляется безопасным rollback для активного SERVER графа.

Node-тесты используют настоящие planner/CLI/readback с изолированным fake
Kubernetes transport и canonical Job render. Они доказывают operator protocol,
но не исполняют DDL и не подтверждают PostgreSQL schema. До отдельной проверки
этих SQL на disposable PostgreSQL18 их native исход остаётся `NOT RUN`;
staging migration и реальный workflow имеют отдельные receipts и приёмку.

## Отдельный переход010→custody017+SSH

Профиль `--profile workspace-volume-ssh` предназначен для полного перехода
от exact Goose010 через011…017 и20261027000100. Исторический `ssh-compose`
сохраняет прежнюю единственную SSH-миграцию и не принимает combined-схему.
Новый annotation `kodex.dev/cp-workspace-volume-ssh-migration-plan` отделяет
план и CAS от старого SSH-профиля; immutable image/source/publication receipts
и запрет повторного неизвестного Create остаются обязательными.

| Этап | Авторитетная проверка | Отказ и восстановление |
| --- | --- | --- |
| Plan/check | Полный010 ACL/bundle/purge proof; отсутствие011…017 и SSH; нулевые счётчики активной работы | Частично установленная схема и ненулевые счётчики запрещают изменения |
| Stop/up | Exact CP UID/RV/spec CAS, завершённые Pod; одна immutable up Job из чистого source SHA с полной цепочкой | Неизвестный Create не повторяется; сначала inspect по записанному lineage |
| Postcondition | READ ONLY REPEATABLE READ: actual109tables/303FK, полный purge guard, каталоги015/016/017,6custody functions и все связанные triggers, SSH metadata | Exit0/Goose log не заменяют proof; несовпадение закрывает приёмку |
| Исторические правила | Полная вложенная014 проекция; исключены только четыре новые таблицы и одна побайтно проверенная DEPLOYMENT-ветка | Изменение старого evidence guard либо новой SSH-ветки отклоняется |
| Resume | После terminal Job — прежний deployment только через записанный CAS; повторный inspect не запускает DDL | Повторная доставка нового совместимого CP является отдельным release |

DDL остаётся forward-only. Включение V2 и первые записи нового протокола
не выполняются этим оператором; перед ними необходимы согласованная доставка
всех consumers и отдельная приёмка. После новых записей возврат к произвольному
старому CP не считается безопасным. План возврата использует совместимый
roll-forward либо заранее проверенное восстановление в изолированную область.

SQL воспроизводится `python3 tools/release/generate-workspace-volume-ssh-proof.py
--check`. Native-проверка и контрпримеры запускаются через
`make test-workspace-volume-predecessor-postgres`; ограниченный RAM-профиль
описан в `GUIDE-MC-009`. Это не доказательство выполнения миграции на staging,
готовности immutable-релиза или полного PDLC.


## Возврат сервисов к подтверждённой ART 050

Профиль `workflow-file-provenance-backup` связывает отказ с исходным планом
и журналами миграции и backup. После создания плана команда `abort` с теми
же `--context`, `--kubeconfig`, `--plan`, `--evidence` и `--confirm`
проверяет полный каталог ART 050 и фактическое состояние обеих Job.
У отсутствующей Job должны отсутствовать create intent и связанные Pods.
Если CHECK завершился или DDL вернула штатный отказ, проверяются точные
Job UID, spec, фактический образ и завершение процессов Pod. Running,
потерянная Job после intent и неизвестное состояние оставляют возврат закрытым.

Команда записывает запрет дальнейшего CREATE до запуска прежнего Control Plane.
Затем подтверждает исходный образ, готовность его реплик и неизменный каталог
ART 050. При потерянном ответе повтор использует readback того же плана. Если PATCH
не дошёл до сервера, перед повтором нужен обычный записывающий `inspect`
с той же версией подтверждённого ресурса.
Статус `ABORTED_NOT_APPLIED` является условием для восстановления backup на
050. Внешний API возвращается после проверки прежнего образа gateway за
изолированным Service, восстановленного backup и свежей authority 110.
Событие отказа и журнал сохраняются для аудита.

После остановки backup, но до привязки журнала к миграции, оператор может
выбрать `backup-controller-maintenance-cli.mjs plan --action resume
--unbound-workflow-file-provenance true` с исходными `--stopped-plan` и
`--stopped-evidence`. Резервное чтение возвращается после нового readback
каталога ART 050 и проверки отсутствия DDL Job и её Pods. Под lock записывается
`UNBOUND_NOT_APPLIED`. Старый stop journal после этого больше не допускает
привязку миграции.

Если stop ещё не создал `INTENT`, команда
`backup-controller-maintenance-cli.mjs cancel-stop` с исходными `--plan`,
`--evidence` и `--approved-plan-sha` проверяет исходный готовый backup,
отсутствие DDL writer и точный каталог ART 050. Она записывает
`UNBOUND_NOT_STARTED` под lock исходного журнала. Поздний `apply` по
этому stop plan отклоняется. Команда не масштабирует Deployment.

Для поставки 051 план закрытия API создаётся через
`component-api-maintenance.mjs plan --action close --workflow-file-provenance true`.
Он закрепляет UID и исходную конфигурацию API Service. Если шлюз уже закрыт,
а Service ещё обслуживает исходный selector, восстановление создаётся через
`plan --action cancel` с исходными `--closed-plan` и `--closed-evidence`.
Перед `apply` проверяются каталог ART 050, отсутствие DDL Job и её Pods.
Команда блокирует изоляцию Service по отменённому плану, затем возвращает
исходный Deployment gateway. При потере ответа повтор сверяет UID и журнал.
До возврата шлюза сохраняется проверка точного состояния исходного Service.

Для возврата после изоляции Service создайте штатный backup stop plan
до начала обслуживания. В план изоляции передайте
`--workflow-file-backup-stop-plan` с его путём и
`--workflow-file-isolation-evidence` с будущим путём журнала изоляции.
Включите исходный Control Plane в адресный API target. План закрепит
готовый Deployment Control Plane, точный stop plan и журнал изоляции.
Миграция допускает только этот stop plan.

Если миграция ещё не привязана, сначала отмените неначатую остановку
backup либо выполните unbound resume уже остановленного backup. Затем
за изолированным Service откройте исходный gateway штатным `open`.
План возврата трафика создаётся через `component-api-traffic.mjs plan
--action restore --migration-profile workflow-file-provenance-backup
--workflow-file-unbound true` с SHA исходного исполнителя изоляции,
журналами закрытия, изоляции, открытия и свежим baseline authority 110.
`apply` повторяет readback и записывает запрет поздней миграции в исходный
журнал изоляции до изменения Service. После привязки миграции применяется
процедура `abort` выше.

## Перенос закрытого Service с 049 на 051

Этот маршрут продолжает `personal-integrations-backup`, завершённый на ART 050
за закрытым Service. Сохраните исходные планы и журналы изоляции, внутреннего
`OPEN`, миграции и ротации. `TERMINAL_ACCEPTED` исходного cohort и подтверждённая
ART Job 050 должны присутствовать в исходной истории. Используйте новый план
`stop` резервного контроллера с профилем `workflow-file-provenance-backup`.
Дождитесь подтверждения остановки и отсутствия активных backup sessions.

Создайте обычный новый `close` API Deployment с явным target, который включает
тот же Service и API Deployment, а также прежний Control Plane. Выполните `close`
и дождитесь положительного join. Селектор Service при этом остаётся прежним.
Для переноса укажите путь к новому журналу изоляции и оба прежних журнала:

```sh
node tools/release/component-api-traffic.mjs plan \
  --action isolate --migration-profile workflow-file-provenance-backup \
  --adopt-personal-isolation true \
  --context "$CONTEXT" --kubeconfig "$KUBECONFIG_FILE" --target "$API_TARGET" \
  --plan "$NEXT_ISOLATION_PLAN" \
  --closed-plan "$NEXT_CLOSE_PLAN" --closed-evidence "$NEXT_CLOSE_JOURNAL" \
  --isolation-plan "$PERSONAL_ISOLATION_PLAN" --isolation-evidence "$PERSONAL_ISOLATION_JOURNAL" \
  --api-open-plan "$PERSONAL_OPEN_PLAN" --api-open-evidence "$PERSONAL_OPEN_JOURNAL" \
  --workflow-file-backup-stop-plan "$NEXT_BACKUP_STOP_PLAN" \
  --workflow-file-isolation-evidence "$NEXT_ISOLATION_JOURNAL" \
  --authority-plan "$ROTATION_PLAN" --authority-evidence "$ROTATION_JOURNAL"
```

При отдельном исходном исполнителе ротации действуют штатные проверки
`--authority-executor-sha` и точного Git-дерева. `apply` принимает хеш плана,
новый журнал, те же входы `--closed-*`, `--isolation-*`, `--api-open-*` и
`--authority-*`, а также явные context и kubeconfig. Новый план закрепляет
хеши старого плана изоляции, старого OPEN и миграции 049 и UID Job ART 050.
Перед PATCH выполняются свежий readback RETIRED authority 110, полный каталог
ART 050 и stop/join нового backup. Backup journal остаётся заблокирован для
конкурирующего resume до завершения операции. PATCH меняет только аннотацию
Service с CAS по UID/resourceVersion и проверкой прежнего spec. Селектор,
порты и IP Service сохраняются.

После подтверждённого `ISOLATED` используйте новый журнал для плана 051.
Старый план открытия перестаёт совпадать с действующей изоляцией. Потерянный
ответ разрешается `status` по новому плану и журналу. Публичный возврат
трафика в этом маршруте требует успешного postcondition 051. При отказе
миграции Service остаётся изолированным. Восстановление процессов за ним
использует обычные подтверждённые журналы. Для обычной поставки, начавшейся
с уже признанной обслуживающей ART 050, правила отката из предыдущего
раздела продолжают действовать.

## Миграции и остановка служб в настольном мастере

В чистой рабочей копии исполнителя откройте «Выпуск» → «Миграции и
остановка служб». Выберите каталог 0700 вне Git и контекст с личным
kubeconfig 0600. Путь этого файла может быть закреплён в других
доказательствах. Не переносите его в ходе обслуживания. Работайте в
согласованном окне, имея независимый доступ к узлу на время остановки API.
Прикрепляйте файлы 0600 по назначению в таблице. Для продолжения
используйте исходные пути планов и журналов.

1. В «Миграция Control Plane» выберите точный профиль, например
   `outbox-index`. Для «Собрать план» укажите исходники и их коммит,
   базовый манифест и материалы публикации. Помеченные звёздочкой файлы
   обязательны. Сохраните путь плана и его SHA-256. В этом окне профили
   выбираются из закрытых списков штатного исполнителя.
2. Если профиль требует остановки резервного копирования, сначала получите
   её план и подтвердите применение в «Приостановить резервное копирование».
   Дождитесь `STOPPED` через «Сверить результат». Прикрепите план и журнал
   остановки к миграции. Для возврата после перехода используйте «Возобновить
   резервное копирование» с материалами остановки и миграции. Для исторического
   `workspace-backup` исполнитель требует отсутствия активных потребителей.
3. Для ранней отмены миграции истории файлов доступны отдельные операции
   отмены остановки резерва и закрытия API до изоляции. После привязки
   миграции либо изоляции эти действия не заменяют восстановление. Используйте
   «Вернуть резерв без привязанной миграции» только при доказанном отсутствии
   привязки. Открытие API после изоляции требует её плана и журнала.
4. На каждом шаге выберите «Проверить шаг», сверьте кластер, профиль, версию
   схемы и план. Отмена подтверждения «Выполнить шаг» не вызывает команду.
   Для приведённой выше процедуры последовательно выберите остановку,
   проверку БД, применение и возобновление с проверкой результата между
   шагами. Журнал по умолчанию имеет путь плана с дополнительным суффиксом
   `.jsonl`. После прерывания сначала откройте «Журнал шага» с тем же планом
   и выполните «Проверить состояние» по исходному журналу. Проверка может
   дописать наблюдение в журнал. Повторную попытку допускает сам профиль.
5. Для исправлений личных подключений и Telegram выберите профиль исходной
   миграции и парные шаги подготовки и применения. Проверьте согласованный
   SHA-256 либо приложите подготовленный план исправления. Для проверки
   архива укажите планы и журналы миграции и восстановления. Для проверки
   принятия и непрерывности укажите досье. Сохраните отчёт сверки.
6. Для почтового профиля отдельно приостановите получение почты. Пройдите
   остановку, замену и возобновление Control Plane с планом миграции
   `mailbox-observation`. Верните рабочие Pod получения почты по тому же
   плану паузы и убедитесь в готовности двух реплик.
