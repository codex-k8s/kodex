---
id: OPS-DOC-INDEPENDENT-RELEASES-001
title: Независимые релизы и переход worker grants
type: operations
status: approved
owner: manager
version: 1.5.0
updated: 2026-12-28
---

# Независимые релизы

Источник: решение владельца, #1204 и #1031. Реализация выполняется поэтапно;
описанный конечный режим не считается уже проверенным на staging/production.

Обычный релиз меняет только выбранный deployable. Security bootstrap, смена
ключей, общая policy и authority runtime имеют отдельные входы и revisions.
Совместимость относится к протоколу и возможностям, не к общему Git SHA.
Batch состоит из независимых обновлений с ограничением параллелизма и
поэлементным результатом. Ошибка одного участника не откатывает соседей.

### Доставка с рабочего места оператора #2531

Для работы при отключённой платформе откройте «Выпуск → Интерфейс, Telegram
и образы» в настольном мастере. Используйте чистую ревизию поставки,
приватный kubeconfig испытательного кластера, отдельный каталог 0700 и
закрытые документы 0600. Проверьте шаг, затем подтвердите выполнение.
После смены цели или документов проверка повторяется. У каждого применения
своя квитанция, привязанная к UID кластера и отпечатку плана. Вывод
вспомогательных процессов и содержимое документов в окно не переносятся.

| Сценарий | Шаги | Как подтвердить результат |
| --- | --- | --- |
| Зависимости интерфейса | Укажите точные исходники, SHA и каталог подготовленного кэша только для чтения. Получите план серверной проверки. Выберите его для применения | «Сверить развёртывание» проверяет UID, ревизию, кэш и готовность. Для возврата сначала рассчитайте новый план по исходному и подтвердите его отдельно |
| Публикация образа в реестре | Укажите архив OCI, каталог инструментов и квитанцию сборки. Для сохранённого образа выберите соответствующий шаг и укажите компонент. После подготовки выберите созданный `plan.json` | «Сверить результат» адресно проверяет реестр. Возможность загрузки узлами проверяется отдельно |
| Проверка образов компонентов | Подготовьте публикацию из файла описания набора. Выберите полученный документ для проверки загрузки на целевые узлы | «Сверить результат» выпускает проверенный файл для миграции. Службы на этом шаге не переключаются |
| Объекты Telegram | Рассчитайте план по файлам цели и публикации interaction-gateway. Примените его в исходном каталоге | «Сверить объекты» проверяет UID и назначенные адреса без активации. Если отсутствуют объекты, по которым ещё не было намерения создания, исполнитель разрешит продолжить после повторного подтверждения. Исчезновение объекта после намерения блокирует повтор |
| Исходящий доступ Telegram | Выберите кандидата и план миграции. Проверьте план загрузки образа на узлы и отдельно подтвердите загрузку | «Сверить результат» получает проверенного кандидата. Для применения выберите его в «Миграции и остановка служб» |
| Исправление порта Telegram | Загрузите план и журнал миграции со штатным путём к kubeconfig | После проверки завершения задания и исходной службы получается только план. Его применение доступно в «Миграции и остановка служб» |

Если ответ потерян, начните со сверки по тому же плану и журналу. Ответ
`UNKNOWN` оставляет попытку незавершённой. При отказе сверки сохраняйте
план и журнал для разбора. Издатель официальных образов в GHCR остаётся
в `publish-official-oci.yml`, который проверяет допуск владельца и файлы
черновика релиза. Эмуляция этого допуска на рабочем месте отсутствует.
Проверка `telegram-authority-owner.native.mjs` относится к испытанию
на одноразовой PostgreSQL.

Проверки окна, отмены, отказа при смене цели и потери ответа находятся
в `tools/install/test_portable_change_delivery.py`.

### Адресное обновление portable PWA

Для #1977 `scoped-release.mjs --profile portable-pwa` принимает ровно один
`staff-control-center` установленного `web-only` профиля. Его штатный label
`environment=production` не требует переименования в staging: область задают
явное разрешение оператора, точные kubeconfig/context, cluster/namespace UID и
Deployment UID/spec. Обычный профиль по-прежнему отклоняет production label.
Новый профиль не допускает другие компоненты, source mounts, sidecars, init
containers, hostPath, изменение executable или перенос образа в другой registry.

До plan оператор проверяет совместимость API и неизменность schema, публикует
штатный OCI image, квалифицирует exact digest на узлах и сохраняет provenance.
Manifest имеет прежнюю форму `version:1, targets:[{name,image,build}]`, где
`build.sourceSHA` — source образа, а `build.provenanceSHA256` — digest сохранённого
доказательства публикации/квалификации этого компонента. Само наличие этих полей
не доказывает admission, node pull или совместимость. Plan и manifest — owned
regular files0600; executor — чистый точный checkout. Прежний полный base lock
сохраняется. `component-source-sha` и `component-upgrade-sha256` описывают новый
образ; rollback manifest сохраняет прежние значения вместе с exact image.

```bash
node tools/release/scoped-release.mjs plan --profile portable-pwa \
  --kubeconfig "$KUBECONFIG_FILE" --context "$CONTEXT" \
  --manifest "$PRIVATE/pwa-image.json" --output "$PRIVATE/pwa-plan.json"
node tools/release/scoped-release.mjs apply --profile portable-pwa \
  --kubeconfig "$KUBECONFIG_FILE" --context "$CONTEXT" \
  --plan "$PRIVATE/pwa-plan.json" --evidence "$PRIVATE/pwa-journal.jsonl" \
  --confirm APPLY-STAGING-APPLICATIONS
```

| Переход | Полномочия и условие | Эффект / authoritative read |
| --- | --- | --- |
| plan | Разрешённый operator target; готовый exact PWA, immutable image и provenance | Только Kubernetes GET и private plan; cluster/namespace/executor/spec закреплены |
| apply | Те же pins, свежий UID/spec и Kubernetes RBAC | fsync intent, один JSON Patch с UID/resourceVersion tests; только image и provenance |
| readback | Deployment controller завершил rolling update | Exact spec, observed generation, replicas; отдельно проверить actual Pod/CRI digest и UI |
| UNKNOWN / retry | ACK или наблюдение потеряны | Original journal сохраняется; повтор apply с ним запрещён, сначала readback, без второго PATCH |
| rollback | Проверенная совместимость прежнего PWA и original rollback manifest | Новый plan проверяет expected image/release ID; БД и bootstrap не затрагиваются |

Конфигурация, Service/Ingress, API, credentials, authority и миграции не меняются.
Node/Pod readback и браузерная приёмка обязательны отдельно от локального теста.
Проверка: `node --test tools/release/scoped-release*.test.mjs
tools/release/application-restart.test.mjs`. Документы Kubernetes через Context7:
`/kubernetes/website`, Deployment RollingUpdate и JSON Patch resourceVersion test.

### Адресное обновление portable Integration Gateway

Для #1204 профиль `scoped-release.mjs --profile portable-integration-gateway`
принимает ровно один `integration-gateway` из установленного `web-only`
профиля. Применяйте его к совместимому изменению одного образа. Изменение
контрактов, схемы, credentials или конфигурации требует согласованной поставки
затронутых компонентов.

Используйте те же команды `plan` и `apply`, указав профиль
`portable-integration-gateway` и manifest с целью `integration-gateway`.
Перед apply опубликуйте образ и подтвердите exact digest на целевых узлах.
Plan сверяет исходный digest, provenance, ServiceAccount, strategy и форму
authority sidecars. Apply закрепляет UID и spec Deployment, меняет только
образ приложения и три annotations релиза. Authority issuer, grant agent с
привязкой к Pod UID и socket init остаются частью прежнего PodSpec.

После apply сверьте digest и готовность всех реплик и выполните согласованную
операцию интеграции. При `UNKNOWN` сначала прочитайте фактическое состояние
Deployment и реплик. Для отката используйте исходный `rollback` из плана как
единственную цель нового plan после сверки совместимости и доступа к старому
digest. Тесты portable release проверяют обе цели отдельно.

## Подтверждённая причина и порядок внедрения

В cdefb3d3 hot-reload renderer назначает девяти grant workloads `Recreate`
и одну реплику. Это workaround для общего watermark: timestamp revision
одного Pod делает действующий grant другого Pod устаревшим. Production base
с двумя репликами сам по себе эту гонку не устраняет.

1. #1220: additive schema и control-plane reader принимают v1 и v2.
2. После готовности всех CP consumers включается v2 signer с Pod UID из
   Kubernetes Downward API. Instance не приходит из пользовательского request.
3. После проверки совместного обслуживания включаются RollingUpdate и scoped
   application release. Общий `up` остаётся bootstrap/reconcile операцией.
4. Проверяются повторные одиночные релизы, mixed versions, batch, отказ участника,
   откат, restart sidecar и outage/rotation authority под нагрузкой.
5. Завершаются прежние STT/runtime/workspace/QA64 и итоговый baseline #1031.

## Grant lifecycle и совместимость

| Переход | Проверка и результат |
| --- | --- |
| v1 issuance | Прежняя подпись и workload-wide revision без изменения wire |
| v2 issuance | Подписанный `v=2`, canonical nonzero UUID `instance_id`, revision=iat, exact workload/SPIFFE/key generation и срок |
| Первый instance | В одной PostgreSQL transaction блокируется общий generation floor и создаётся instance watermark |
| Refresh | Revision растёт только внутри instance; exact envelope digest при повторе обязателен |
| Соседний Pod | Другой подписанный instance того же поколения не двигает revision прежнего |
| Новое поколение | Общий floor исключает прежнее поколение также для неизвестного instance и старого v1 consumer |
| Истечение/повреждение | Закрытый отказ до proof; полномочия не продлеваются |
| Частичный сбой | Transaction rollback сохраняет оба watermark; restart читает устойчивое состояние |
| Откат приложения | Схема и watermarks сохраняются; старый CP нельзя вернуть при активных v2 writers |

Trust origin: отдельный workload signer утверждает instance; после проверки
подписи CP передаёт его typed owner port. Instance только разделяет поток
обновлений, не назначает actor/project/permission. Owner resolver отдельно
проверяет действующий граф, claim/lease и полномочия перед каждым proof.
Grant admission не публикует domain event: authoritative read path —
синхронный PostgreSQL AcceptWorkerGrant. Бизнесовые события не меняются.

Таблица v1 сохраняется как общий generation floor и прежний v1 revision.
V2 не двигает v1 revision внутри поколения. Первое v2 поколение резервирует
revision=1; реальные timestamp revisions v1 остаются выше. SQL блокирует
строку до commit, поэтому concurrent устаревший запрос не использует прежний
statement snapshot. Instance watermarks не очищаются при истечении токена.

Миграция forward-only; откат бинаря не выполняет goose down. Перед v2 rollout
проверяются все CP consumers, а не только один endpoint балансировщика.
Произвольный старый бинарь не обязан понимать новый контракт: независимость
сохраняется в явно поддерживаемом диапазоне контрактов.

## Оставшиеся части общего плана

### Управляемая активация disposable hot-reload

Для #1221/#1222 используется `tools/release/worker-grant-transition.mjs`.
Оператор SRE с уже выданным доступом запускает его из точного согласованного
checkout на host. QA и developer credentials этот доступ не получают.
Это отдельная security-фаза, а не обычный application release. Скрипт не
меняет source/images, signer keys, поколения, shared ConfigMaps, schema и
replay history. Он не предназначен для production. Обычная установка продукта
по-прежнему использует immutable application images; ограничение этого
одноразового dev-перехода не изменяет install contract.

Read-only `inspect` проверяет всех CP Pods через владельца Deployment/ReplicaSet,
готовность завершённого rollout, чистый source mount каждого reader и source writer,
наличие совместимого изменения `29652a817cc548282f03747da3ea98717f9e32af`.
В этом профиле проверка source/Pod не является криптографической аттестацией
бинаря. Отдельно нужны фактические защищённые RPC и restart recovery.
Для image-only reader этот инструмент закрыто отказывает: требуется отдельный
проверенный capability manifest, а не предположение по общему Git SHA.

Исключение #1304 относится только к image writer `platform-worker-grant-agent`
в `role-image-builder`. Закрытый repo-owned
`tools/release/role-image-builder-writer-capability.json` фиксирует единственный
image digest, canonical source revision и Git trees семи модулей, Go build recipe
и SHA256 executable. Нет CLI для подстановки произвольного manifest или доверия
аннотации. Reader CP остаётся на прежнем source workflow; image-only CP отклоняется.

SRE запускает существующий CLI на host с root-доступом к CRI и `/proc`.
`k3s crictl inspect` читается через pipe без вывода raw JSON. Проверяются exact
Pod UID/name/namespace, container name/ID/imageID, CRI state/restart attempt/PID
и единственный ожидаемый executable argument. `/proc/PID/exe` проверяется по
пути и SHA256; start ticks, inode/device и повторный CRI readback защищают от
замены процесса во время чтения. В evidence попадает только закрытый набор
identity/digest, без env/cmdline/секретов.

Каждый inspect/plan/apply заново проверяет actual writers. План закрепляет
capability digest и process identity; apply закрыто отклоняет drift. После
95s observation непосредственно перед единственным PATCH выполняется повторное
чтение. После rollout/drain все новые writer Pods снова проверяются перед PASS.
Чужой target, tag, неизвестный image/hash/command и restart требуют readback и
нового плана; автоматического fallback или повторного PATCH нет. Схема,
generation floor, lifecycle и порядок четырёх фаз сохраняются.

Источник canonical binary — `6fe0412154b09d37ec654f1dc394e5ca6de48a20`;
прикладные исходники authority и шести локальных зависимостей идентичны checked
main на момент #1304. Локальная Go1.26.10 linux/amd64/GOAMD64=v1 pure-Go сборка
по manifest recipe дала `39d06542b3dce25b294498e8b428d3969ee6de170e39e0dd9f4d2e0527149570`.
Root зафиксировал такой же hash actual `/proc/PID/exe` для image из manifest.
Это доказательство совпадения writer bytes с воспроизводимой сборкой, а не
новая общая OCI attestation или проверка всех binaries этого image.
Live activation/две durable streams/outage/rotation остаются NOT RUN для
исполнителя #1304 и проверяются root после exact-head merge.

`worker-grant-readback.sql` — фиксированное чтение в `READ ONLY` transaction
с `statement_timeout=10s` через существующий SRE local PostgreSQL entrypoint.
Один SELECT читает generation floors, instance watermarks и количества активных
runs/claimed runtime leases из одного snapshot.
Результат содержит только workload, Pod UID, числовые revisions/generations и
timestamps; не содержит токены, подписи, payload или пользовательские данные.
SQL запускается только для этого Issue/runbook; произвольные SQL не добавляются
в параметры. Локальный disposable PostgreSQL harness выполняет тот же файл.

| Переход | Инициатор и полномочия | Предусловие / эффект | Результат и восстановление |
| --- | --- | --- | --- |
| inspect / plan | SRE, выданный exact kubecontext | CP readers совместимы, additive schema доступна, writer source известен | Только private metadata, без domain event; authoritative read — Deployment + PostgreSQL |
| activate | SRE → Kubernetes JSON Patch, UID/resourceVersion CAS | Один здоровый v1 Pod, Recreate; каждому writer назначается Downward API Pod UID | Новый Pod выпускает v2; одна временная Recreate-пауза должна быть отражена в HTTP/task evidence |
| overlap | Тот же SRE CAS | v2 уже включён; один здоровый Pod → две реплики без изменения template | Проверить рабочие RPC обеих реплик и durable registration; Ready сам по себе недостаточен |
| rolling | Тот же SRE CAS | Два неизменных Pod UID: 95s продвижения обоих durable watermark либо отдельное свежее A→B→A доказательство для idle runtime-controller; поколение неизменно, grants не истекли | Только стратегия RollingUpdate/maxUnavailable0/maxSurge1; отсутствие доказательства закрыто блокирует переход |
| settle | Тот же SRE CAS | Две здоровые v2 реплики с RollingUpdate | Возврат к одной реплике; grants/revocation/history не откатываются |
| CAS drift / потеря ACK / timeout | SRE, без автоматического повтора | План или actual readback не совпал / исход PATCH неизвестен | Сохранить INTENT/PATCH_ATTEMPT/APPLIED и terminal evidence; read-only inspect, новый план только после выяснения исхода |

У этих SRE-переходов нет domain event. Kubernetes сохраняет собственный
resourceVersion; private fsync journal сохраняет intent до PATCH и точный
readback после него. Readiness/обычные RPC продолжают использовать
канонические authority checks; запросов с изготовленным grant нет.
Переход не доказывает LKG/outage/rotation/freshness, task loss или отсутствие
duplicate effects: эти сценарии остаются отдельной приёмкой #1222/#1223.
После активации старый CP без v2 reader не является допустимым rollback.

Команды выполняются по одному target. Для каждой фазы — новые файлы, без
перезаписи предыдущих FAIL/UNKNOWN. Значения context/target задаются по preflight.

```bash
node tools/release/worker-grant-transition.mjs inspect \
  --context "$KODEX_RELEASE_CONTEXT" --target runtime-controller \
  --output "$PRIVATE_INSPECTION"
node tools/release/worker-grant-transition.mjs plan \
  --context "$KODEX_RELEASE_CONTEXT" --target runtime-controller \
  --phase activate --output "$PRIVATE_PLAN"
node tools/release/worker-grant-transition.mjs apply \
  --context "$KODEX_RELEASE_CONTEXT" --target runtime-controller \
  --plan "$PRIVATE_PLAN" --evidence "$PRIVATE_JOURNAL" \
  --confirm TRANSITION-STAGING-WORKER-GRANTS
```

Затем последовательно `overlap`, `rolling`, `settle` с собственными plan/journal
и подтверждённым исходом предыдущей фазы. Перед Recreate оператор проверяет
активные tasks/leases и выполняет разрешённый lifecycle drain; этот инструмент
не завершает пользовательские задачи и не считает отсутствие Pod отсутствием
фоновой работы. Не запускать глобальный `up`: старый dev renderer всё ещё
назначает Recreate и требует отдельного согласования с активированным v2.

После `APPLIED` и штатного rollout инструмент дополнительно ждёт удаления
прежних terminating Pods до точного healthy inventory (#1297). Это ограниченное
read-only ожидание до 300 секунд с записью `WAITING_FOR_POD_DRAIN`; повторного
PATCH нет. UID/spec drift и ошибки транспорта завершают операцию отказом.
Истечение ожидания сохраняет FAIL и требует authoritative readback: наличие
применённой strategy или одной Ready replica само по себе не заменяет окончание
drain. Старые FAIL не переписываются последующим успешным inspect.

Локальные проверки:

```bash
node --test tools/release/scoped-release.test.mjs tools/release/worker-grant-transition.test.mjs
bash scripts/tests/control-plane-postgres-test.sh '^(TestBootstrapComponent|TestWorkerGrantInstancesComponent)$'
```

Context7: `/kubernetes/website` (Downward API, Deployment, JSON Patch CAS),
`/websites/postgresql_17` (read-only transaction и snapshot одного SELECT).

#### Адресное доказательство CP и передача лидерства

Для CP `rolling` вызывает существующий mTLS
`AuthorityProofResolverService/CheckReadiness` на каждом точном Pod до и после
95s. Этот контракт проверяет собственный подписанный grant reader и durable
owner state; он не является business command и не принимает изготовленный
bearer. Инструмент сопоставляет Kubernetes containerID/Pod UID с CRI PID,
читает CA/certificate/key через mount namespace этого контейнера и проверяет
точный server hostname и SPIFFE client identity. Ключ остаётся в памяти SRE
процесса, очищается после вызова и не передаётся в argv, QA либо artifacts.
Проверка из host network не доказывает DNS/NetworkPolicy рабочего клиента.
Журнал сохраняет попытку RPC до вызова и metadata после; ошибка до PATCH —
FAIL, неизвестный исход PATCH — UNKNOWN. Повтор старого плана запрещён.

Runtime-controller вызывает рабочие RPC только как leader, поэтому обычное
ожидание двух advancing rows не проверяет standby. Для #1254 отдельный
`runtime-leader-handoff.mjs` допускает только idle профиль: нет активных runs,
claimed leases и незавершённых Jobs. Он фиксирует lease holder, Deployment,
два Pod UID, точный start time application process, application и native
sidecar restart counts и generation floor. Перед каждым сигналом повторяется
preflight; свежая работа закрыто блокирует продолжение. В hot-reload профиле
инструмент адресно останавливает единственный дочерний `main` прежнего holder
через `SIGSTOP`, ждёт takeover standby и всегда возобновляет тот же exact
process через `SIGCONT`. Process связан с Pod UID, executable и start time;
pause/resume имеют отдельные fsync intent и ACK, а неопределённый ACK закрыто
останавливает proof. Это исключает restart race: graceful `SIGTERM` имеет
210–230-секундный drain, crash позволяет новому holder process успеть renew
старый Lease, а namespace PID 1 не обязан принимать `SIGSTOP`. После resume
прежний application видит потерю leadership и Air запускает новый process в
том же Pod; grant agents, Lease, environment и файлы вручную не изменяются.

| Переход | Авторитетный результат | Ошибка / отсутствие события |
| --- | --- | --- |
| A→B | Exact process A остановлен до expiry Lease, B выполняет защищённый RPC, A возобновлён и перезапущен Air в том же Pod | Неопределённый pause/resume ACK останавливает proof; cleanup повторяет только безопасный resume exact process, общий readback ограничен 240s |
| B→A | A вновь становится leader, его revision продвигается после второго handoff | Новая работа, замена Pod/reader, sidecar restart или floor drift закрыто останавливают proof |
| Proof→rolling | PASS моложе 300s, тот же cluster/Deployment/spec/Pods/processes и A leader; hash proof закреплён в plan | Новый activity/lease, stale proof или CAS drift не разрешают PATCH |

Отдельного domain event нет: authoritative read — Kubernetes Lease/Pod и
PostgreSQL watermarks. Fsync journal хранит SIGNAL_INTENT, неопределённый ACK
и readback; повторного сигнала после timeout нет. Это доказательство idle
restart recovery, не сохранения активной задачи/внешнего эффекта. Такие
сценарии по-прежнему обязательны в #1223.

```bash
node tools/release/runtime-leader-handoff.mjs \
  --context "$KODEX_RELEASE_CONTEXT" --output "$PRIVATE_HANDOFF_PROOF" \
  --evidence "$PRIVATE_HANDOFF_JOURNAL" \
  --confirm OBSERVE-IDLE-RUNTIME-LEADER-HANDOFF
node tools/release/worker-grant-transition.mjs plan \
  --context "$KODEX_RELEASE_CONTEXT" --target runtime-controller --phase rolling \
  --handoff-proof "$PRIVATE_HANDOFF_PROOF" --output "$PRIVATE_PLAN"
node tools/release/worker-grant-transition.mjs apply \
  --context "$KODEX_RELEASE_CONTEXT" --target runtime-controller \
  --handoff-proof "$PRIVATE_HANDOFF_PROOF" --plan "$PRIVATE_PLAN" \
  --evidence "$PRIVATE_JOURNAL" --confirm TRANSITION-STAGING-WORKER-GRANTS
```

Air runtime-controller получает `kill_delay=230s`: 210s application drain и
20s cleanup до 240s Pod grace. Остальные Air процессы сохраняют 90s. Новая
настройка применяется при следующем штатном application rollout; изменение
исходников SRE инструмента само по себе не меняет запущенный supervisor.

HTTP monitor принимает proxy cookie rotation также из HTML/session GET через
общую очередь owner-session-client. Redirect не выполняется, каждый non-200
сохраняется как FAIL; refresh не продлевает absolute expiry и не повторяется
после неопределённого ответа. Это исправление оснастки #1256 не превращает
предыдущие live 503/401 в PASS и требует нового естественного окна.

Дополнительные локальные проверки:

```bash
node --test tools/release/control-plane-reader-probe.test.mjs tools/release/runtime-leader-handoff.test.mjs tools/release/go-shutdown-budget.test.mjs
node --test tools/dev/owner-session-client.test.mjs tools/dev/release-http-acceptance.test.mjs
```

Context7: `/websites/nodejs_latest-v24_x_api` (HTTP2, TLS, trailers),
`/air-verse/air` (interrupt и kill_delay), `/kubernetes/website` (graceful termination).

#### Мастер проверки исполнения и очереди (#2531)

В разделе «Выпуск» откройте «Состояние служб». Здесь нужны локальные
полномочия оператора на кластер, исходники, узел либо прямое чтение базы.
У веб-приложения таких прав нет. Для операций с Kubernetes откройте мастер
из чистой рабочей копии. Выберите контекст и закрытый kubeconfig без
исполняемого обработчика входа. Для журналов и доказательств укажите личный
каталог с режимом 0700 вне рабочей копии.

| Выбор и входные данные | Результат и ограничения |
| --- | --- |
| Сверить экземпляры контроллера. Выберите ожидаемое состояние и при наличии SHA-256 спецификации Deployment | Штатная проверка сопоставляет спецификацию, UID, ReplicaSet и активные Pod. Полученный отпечаток можно использовать для повторной сверки. Готовность проверяется для образов с закреплёнными дайджестами |
| Проверить процесс Pod. На узле staging с правами root укажите файл привязки хода из проверки поставки и предел ожидания | Проверяются ревизия, попытка, образ, процесс и исполняемый файл. Сохраните выданное доказательство в закрытом каталоге |
| Сверить продолжение хода. Укажите организацию, запуск, сеанс, ход, попытку, ревизию, её версию и SHA-256 | Видны размер, корректность текста и совпадение уведомления с ревизией. Содержимое не выдаётся |
| Проверить доступность MCP. Укажите подключение, сотрудника, назначения поиска и чтения, их версии | Видны совпадения назначений и текущее состояние проверки. Причину исторического отказа это не устанавливает |
| Передать лидерство и вернуть. Выберите свободный стенд с двумя Pod | Сверьте идентификаторы и время старта обоих процессов. После подтверждения выполняется описанный выше переход A → B → A. Доказательство для следующего шага действительно до 300 секунд и требует неизменности процессов |
| Обновить исходники с очередью. Укажите рабочую копию стенда, связанную новую рабочую копию, оба SHA и эталонный ELF Control Plane | Только k3d-kodex, горячая ветка `kodex-agent/issue-1797-full21-v7`, допустимая дельта #1797 и один контроллер. Новая копия допустима в `~/worktrees/`. Проверяются фактические точки монтирования обеих служб, отсутствие исполняющихся ходов, снимок ожидающих заданий и закреплённые образы. Контроллер останавливается на время перехода Git вперёд и сверки исполняемого файла. Перед возвратом проверяется прежняя очередь. После возврата проверяются запущенная версия и готовность экземпляра |

Обе проверки базы используют только унаследованное подключение владельца
PostgreSQL по локальному сокету или с проверкой TLS `verify-full`. Вводить
данные подключения в форму не нужно. Ошибки подключения, несовпадения цели
и недостаточные права прекращают проверку без выдачи вывода команды.

Для последних двух действий нажмите «Проверить», сверьте план и нажмите
«Выполнить…». Отмена не запускает переход. Перед изменением исполнитель
повторно проверяет состав плана. Если ответ потерян, откройте тот же каталог
и укажите прежние параметры. «Сверить результат» сопоставит квитанцию с
работающей установкой без повторной остановки. Если доказательство отсутствует
или просрочено, результат остаётся неподтверждённым. Не меняйте каталог ради
повтора. Сверьте состояние контроллера, лидера и очереди с журналом инцидента.

Локальные проверки с синтетическими данными запускаются командами
`(cd tools/install && python3 -B -m unittest test_portable_runtime)` и
`node --test tools/dev/queued-runtime-source-update.test.mjs tools/release/{component-serving-readback,managed-mcp-health-readback,runtime-continuation-content-readback,runtime-leader-handoff,runtime-pod-observe,worker-grant-transition}.test.mjs`.

### Остаток приёмки

- Стабильный sidecar digest и поэтапный trust publish/readback/switch/drain/revoke.
- Last-known-good в пределах срока/отзыва, atomic adoption, bounded reconnect.
- Scoped immutable release plan, application-only apply/rollback, batch budget.
- API/events/schema expand/contract и запрет разрушительного cleanup в обычном rollout.
- Проверки доступности запросов, сохранения задач и отсутствия повторных effects.

Context7: `/kubernetes/website` (Deployment/PDB), `/websites/postgresql_17`
(ON CONFLICT и блокировки транзакций). Значения секретов не документируются.
