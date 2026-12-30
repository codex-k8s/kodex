---
id: GUIDE-DOC-006
title: Защищённые агрегаты и граф фонового выполнения
type: guide
status: approved
owner: architect
version: 1.1.117
updated: 2026-12-30
---

# Защищённые агрегаты и граф фонового выполнения

Идентификатор новой защищённой операции проверяется сквозь все фактические
consumer: canonical registry, proof policy, target admission и доменный handler.
Генерация JSON сама по себе не доказывает, что локальный authorizer принимает
синтаксис имени или что worker имеет зарегистрированный producer. В частности,
технические operation/permission keys сохраняют закрытую грамматику допуска;
новое неопубликованное имя исправляют во всех producer и consumer, а не расширяют
общий validator ради совпадения одного fixture. Регрессия запускает production
startup authorizer с generated policy и настоящими client operation maps,
проверяет exact caller/method/permission и отказ посторонней workload. Этот факт
не заменяет проверку signed grant, owner state и конечного RPC пути.

Удаление уже принятого временного payload и его служебная квитанция не являются
новой выдачей native effect либо live output. Такой переход выполняется только
по отдельному текущему owner claim/fence, точной версии объекта и неизменным
source pins; прежний live delivery deadline не продлевается и не используется
как разрешение новой доставки. Общий guard отделяет закрытый набор полей очистки
от state, tuple, digest, ACK и authority полей: добавленное в будущем поле по
умолчанию остаётся неизменным. Успех требует подтверждения удаления точной
версии, а не только отправки Delete. Metadata принятых байтов сохраняются;
очистка не делает неподтверждённый хвост частью результата и не отменяет
возможность опубликовать поздно подтверждённый префикс.

Сборка сохранённого результата не требует копировать полный transcript в память.
Она читает только закреплённые версии и ограниченные frame buffers, проверяет
дайджест каждого frame и всего канала и использует закрытый временный файл с
общей квотой текущих физических байтов. Временный файл не доказывает durable
acceptance: потеря процесса оставляет исходные stage и канонические квитанции
источником восстановления. Перед закрытием зависимостей завершаются все readers
и writers; публикация использует прежний inspect/AV/prepared-content/adoption
путь, а недоступная безопасная файловая система закрывает readiness этого пути.
Завершение origin turn не завершает его canonical invocation. `READY` и
`RUNNING` с точными organization/run/node/root связями остаются активной работой
root, даже когда Human Gate уже `APPROVED` либо операция не требует Gate.
Счётчик root одинаков для обычного adapter, KUBE и SSH; имя purpose не выбирает
отдельную семантику завершения. Он не выдаёт effect authority и не создаёт новый
turn. `WAITING_APPROVAL` сохраняет прежний OPEN Gate consumer. `SUCCEEDED`,
`FAILED` и `CANCELLED` не считаются незавершённой работой: результат мог быть
прочитан origin, а поздний результат проходит существующий idempotent scheduler.
`UNKNOWN_OUTCOME` не добавляется в этот счётчик и не создаёт auto continuation.
Ребро `CONTINUES` другого invocation того же origin не означает потребления
ещё ожидающего sibling: READY/RUNNING проверяются отдельно по каждой owner row.

Истечение аренды OpenCode требует контрольной точки остановленного исполнителя
до выдачи новой аренды. Если корневой запуск в `WAITING_HUMAN`, остановившийся
исполнитель передаёт контрольную точку по исходным lease, fence и поколению
с проверкой владения сессией. Запись хранит состояние сессии и точный расход
исполнителя. Она сохраняет решения открытыми и результат запуска прежним.
В `SERVER_DAG_V1` восстановление проверяет незавершённые внешние действия
физических исполнений своей сессии. Независимая ветвь может возобновиться.
Ветвь с собственным открытым согласованием ждёт решения. После согласования
она продолжает ждать подтверждённого результата поставщика. Для остальных
профилей проверка по-прежнему охватывает весь корневой граф с делегированными
исполнениями. Выбор кандидата и проверка владельца при выдаче аренды используют
одинаковые границы.

Остановка Pod до истечения аренды требует той же проверки, что и пропажа
обратного вызова. В [#2506](https://github.com/codex-k8s/kodex/issues/2506)
срок из снимка исполнителя может уже пройти, пока серверные часы стоят на
паузе. При `CompleteExecution` сервер прежде всего проверяет собственный остаток
бюджета. Если он исчерпан, сохраняется штатное завершение по тайм-ауту.
Иначе при вытеснении Pod, остановке процесса или истечении физического срока
владелец проверяет точную аренду и её поколение, исходный узел, связь
`WAITING_FOR` и незавершённое действие с открытым или одобренным решением.
Подтверждённая команда `STOP` сохраняет приоритет.

В одной транзакции сервер учитывает расход и полученный снимок, завершает
эту аренду как `EXPIRED`, возвращает узел в `QUEUED`, записывает аудит и одно
событие `NODE_STATE_CHANGED`. Повтор той же команды читает квитанцию.
Отсутствие снимка не разрешает создать новый контекст. Согласование,
идентификатор действия и его результат сохраняются. При `UNKNOWN_OUTCOME`
доступна только сверка. Переход не применяется к другой ветви, решению
прошлого поколения или ошибке исполнения без соответствующего согласования.

При первой выдаче одобренной записи порядок завершения хода сотрудника
и согласования не меняет требований к правам инициатора. Если человек
одобрил обычную запись до завершения хода, сервер проверяет `agent.launch`
в личном чате и дополнительно `workflow.launch` на этапе `SERVER_DAG_V1`.
Утрата права до выдачи закрывает невыданное действие. Действующая аренда
модели позволяет сообщить об отказе и закончить текущий ход. Ранее выданные
действия завершаются и сверяются по прежним правилам.
В личном чате и серверном процессе состояния корня `WAITING_HUMAN` и
`RUNNING` требуют одинаковой проверки исходной попытки и полномочий.
Это относится и к разовому согласию (`HUMAN_EACH_EFFECT`), и к согласию
на заданную область (`HUMAN_SCOPED`). Во втором случае после остановки Pod
сервер связывает решение с последней арендой исходного хода. Для завершённого
с ошибкой шага `SERVER_DAG_V1` сохранённые идентификаторы редакции и аренды
должны совпасть с этой попыткой. Перед выдачей действия сервер повторно
проверяет область, срок согласия и полномочия.
При утрате допуска до первой выдачи действие получает `FAILED` без аренды
и квитанции о внешней записи. Общая причина отказа — `INTEGRATION_NOT_STARTED`.
Для согласия на область сервер отдельно отмечает отзыв
(`INTEGRATION_APPROVAL_REVOKED`) и истечение срока (`INTEGRATION_APPROVAL_EXPIRED`).
В личном чате перед выдачей новой аренды для продолжения или повторной
попытки `ClaimExecution` заново проверяет `agent.launch` у инициатора.
При утрате права сервер завершает запуск, сохраняя исход действия в журнале.

Текстовое решение [#2540](../acceptance/chat-text-review-2540.md)
открывается после успешного завершения хода. Ожидание уже не связано
с действующей арендой модели. Если ответ взят из предыдущего запуска
этой сессии, видимость обоих запусков проверяется при чтении, решении
и повторе команды. Отзыв доступа к источнику скрывает редакцию и действия,
в том числе в событиях и истории.

Вид credentials является явным закрытым вариантом текущего authoritative package
и binding. Отсутствие вида в сохранённой квитанции означает неизвестные metadata,
а не TOKEN, отсутствие credentials либо право generic setup. Сохранённые квитанции
и их байты не переписываются; отображение допускает UNKNOWN с причиной обновления.
Setup и исполнение независимо требуют свежего известного вида, точных package pins
и текущего owner binding. Broker-owned identity передаётся только как purpose/ref/
revision; отсутствие этого варианта не заменяется фиктивным Secret descriptor.
Списки, адресное чтение и personal catalog применяют один вывод из точного пакета,
не присваивая старой immutable revision вид текущего shipped package.
Общие grant/capability/input checks переиспользуются после закрытого допуска
соответствующего вида credentials. TOKEN presence guard остаётся на ordinary
entry и не служит проверкой наличия broker-owned identity; purpose consumer
не создаёт фиктивный TOKEN descriptor ради прохождения общего validator.

Отзыв текущего владельца ресурса ограждает уже выданные READ leases вместе с
очередью и открытыми Gate. Проверка только после общей отмены запуска может
скрыть незакрытый owner transition; native-сценарий отзывает владельца при
работающем root и проверяет отказ полного допустимого stale completion.
Лимит maintenance batch не является границей authority: новый READ completion
повторяет текущую owner/pin проверку до invocation lock, даже если строка ещё не
попала в очередной batch. Проверка охватывает и частичные данные в FAILED/UNKNOWN:
флаг Success не определяет наличие READ bytes. Пустая failure metadata остаётся
отдельным завершением lease. Историческая успешная квитанция проходит прежнее
exact replay сравнение. Это локальное завершение READ authority не доказывает остановку
внешнего изменения: начатые mutations и UNKNOWN сохраняют прежние факты и запрет resend.

Forward recovery частично завершённого cohort не требует запуска прежних
writers ради нового admission. Узкая явно разрешённая следующая попытка хранит
исходный immutable plan и backup boundary, меняет только заранее определённое
имя Job и получает отдельные intent/UID/readbacks. Перед её единственным create
нужны exact failed parent Job/Pod join, stopped cohort и текущий catalog/history
своего промежуточного head и mode. Неизвестный ACK, отсутствие Job либо истечение
времени не возвращают create credit. Терминальные consumers разрешают только
выбранную устойчиво признанную попытку; исходная failure history сохраняется.

Исправление конфигурации после успешного DDL не переписывает исходный migration
plan либо уже записанный префикс журнала. Узкий repair задаёт отдельные source,
config и plan hashes, допустимую точную дельту и fresh terminal/owner/join proof.
Каждый handoff, повторное чтение, projection и финальный consumer использует
один и тот же repair pin; отсутствие pin не означает возврат к прежнему spec.
После завершения authority rotation новый repair использует terminal owner read,
а не повторяет допуск промежуточного DELIVER. Fresh proof связывает исходную
operation, publisher/registry, полный набор readers и target; прежние receipts
и исход операции не переписываются. План, каждый effect и повторное apply
проверяют тот же terminal contract. Проверка сценария воспроизводит именно
порядок RETIRED → repair → API restore → backup resume.
Новый intent записывается и fsync-ится до эффекта, а потерянный ACK допускает
только штатное чтение исхода. Успешный YAML render не доказывает допустимость
Kubernetes spec: имена ContainerPort и строкового Service.targetPort проверяются
по IANA port-name boundary до нового migration plan и DDL.

Authoritative status разделяет подтверждённую доставку snapshot и завершение
фазы после readbacks. Consumer, который должен впервые запуститься для такого
readback, не зависит от ещё отсутствующего completion receipt. Его admission
может читать уже устойчивую DELIVERED history только по полной owner/phase/
intent/registry/input/predecessor binding; наличие объекта само по себе не
заменяет эту связь. Добавление такого read path не продвигает owner phase и не
выдаёт искусственные readbacks. Исправление опубликованной SQL-функции идёт
новой forward-only миграцией с сохранением OID/owner/ACL и ledger; прежние
snapshots, plans и журналы не переписываются.

Custom RoundTripper fixtures не заменяют проверку production HTTP/TLS transport.
Provider path с CONNECT доказывается отдельным bounded native loop через
настоящий gateway и TLS server: ephemeral CA, exact SNI, redirect rejection,
credential redaction и отсутствие replay после неопределённого ответа.
Test-only DNS/dial mapping не появляется в поставляемом binary либо API config.

Чистый EOF внешнего HTTP response не доказывает успешное завершение, если
request context либо pin deadline уже истекли. Обёртка ответа проверяет lifetime
до и после чтения, прежде чем отменить собственный cleanup timer: HTTP/2 peer
может завершить body без transport error одновременно с отменой запроса.
Частичные bytes сохраняются только внутри защищённой boundary вместе с ошибкой;
они не дают нового output credit или успешного terminal receipt. Проверяются
настоящий TLS путь и детерминированная последовательность cancel → bytes+EOF.

Digest результата связывает bytes, но не заменяет проверку семантики квитанции.
Подтверждение Complete сохраняет присланный observed outcome либо явно разрешённый
terminal override владельца. При закрытии потока локальные revoke/cancel не
переписывают подтверждённый удалённый exit; UNKNOWN не повышается до SUCCESS по
одному совпадению JSON digest. Более известное историческое состояние требует
отдельного типизированного readback с собственным доказательством происхождения.

Наличие provider response field проверяется отдельно от его нулевого значения.
Explicit `null` у используемых координат не превращается в отсутствие optional
поля либо успешный receipt. Допустимые варианты ответа связываются со свежим
provider proof: например, channel sender не подменяет bot identity обычного
чата. Неверный ответ после dispatch сохраняет UNKNOWN без повторного effect.

Бюджет отдельного provider call ограничивается внутри допустимого worker
operation budget. Проверяется весь материализованный путь default ConfigMap →
app configuration → adapter constructor → health/preflight → dispatch, включая
максимальный допустимый operation budget. Успешный constructor и fixtures с
меньшим timeout не доказывают работоспособность установленного профиля.

Допуск нового workload/issuer проверяет все встроенные producers namespace,
включая pending Deployment/StatefulSet/DaemonSet/ReplicationController/Job/CronJob
без созданного Pod. Проверяются SA, labels и Secret refs identity полного Pod
template, включая вложенный CronJob jobTemplate и typed inline CSI
nodePublishSecretRef. Имя или label selector не заменяет полный scan.
Исключаются только assigned собственный Deployment0 и его ReplicaSet0 с exact
UID, положительным observedGeneration и без Pods. Namespace metadata projection
не читает env/commands/Secret values и сохраняет пустые TSV columns; неизвестная
или повреждённая строка закрывает admission. Успешный create ACK закрепляет API UID,
полную безопасную projection и Service allocation в durable journal до первого
GET; replacement между ACK и GET не может быть усыновлён по тому же nonce.
Повреждённый успешный ACK не переименовывается в lost ACK и закрывает последующий
status. При настоящем lost ACK новый create после intent по-прежнему запрещён.
Матрица:
[ввод Telegram receiver](../operations/telegram-notifications-2143.md#порядок-authority107).

Подтверждение тишины сканирует все встроенные Kubernetes workload producers,
включая ReplicationController без ещё созданного Pod. Нулевой status replicas
не закрывает его template authority; service account и Secret refs проверяются
до допуска. Список запрошенных API kinds и parser registry совпадают, а synthetic
backend возвращает только запрошенные kinds, чтобы тест не скрыл пробел
настоящего scan.

Положительный stopped readback не является вечным правом повторного использования.
Split maintenance связывает одну остановку с единственным исполняемым планом;
resume удерживает общий journal lock и до внешнего PATCH необратимо закрывает
эту boundary. Lock только локального migration plan не защищает от другого
плана с тем же stopped proof. UNKNOWN/поздний PATCH сохраняет запрет reuse;
новая попытка требует новой фактической остановки и maintenance identity.
Матрица: [backup044](../operations/github-repository-scope-2033.md#точные-backup-acl-и-неизменная-миграция044).
Исправление executor после stop не переписывает source операции: successor
назначается явно в новом immutable resume plan отдельным executor SHA, сохраняя
исходные source/target/backend и owner SQL pins. Apply/status проверяют текущий
executor; terminal readback и общий одноразовый журнал остаются обязательными.
Без явной привязки смена checkout закрыто отклоняется.
Maintenance scope и полный authority scope могут отличаться только по закрытому
профильному правилу: exact ресурсы/UID и installation seals сопоставляются
отдельно, сохраняя оба исходных hashes. Узкий admission не расширяется переписью
старого плана и не заменяет доказательство остальных authority ресурсов.
Terminal и final rejoin проверяют обе границы. Матрица:
[Telegram107](../operations/telegram-notifications-2143.md#узкая-api-boundary-и-исправленный-delivery-executor).

Отказ workspace join может оставить закрытый диагностический этап в пустом
termination file до completion callback. Отдельная failure schema не является
положительным quiescence record, не перезаписывает прежние bytes и не разрешает
recovery. Ошибка её записи сохраняет исходный failure и не повторяет effect.
Матрица: [#2149](../operations/opencode-native-sessions-2108.md#сохраняемый-этап-отказа-workspace-join--2149).

Native compaction и история сессии не являются источником текущих полномочий.
Каждый business request OpenCode получает актуальные owner instructions через
штатный `config.instructions` из нового private read-only файла текущего turn;
restore не переносит этот файл, а task остаётся USER input. Native summary
сохраняет отдельный upstream prompt. Проверка включает post-compaction model
wire, смену A→B после export/import, отсутствие дублей и replay effects:
[#2136](../operations/opencode-native-sessions-2108.md#текущие-owner-instructions-после-auto-compaction--2136).

При остановке Deployment serving inventory определяется одновременно selector
компонента и точным Deployment→ReplicaSet→Pod lineage: изменение labels не
прячет прежний writer. Сохранённый bootstrap/migration Job Pod исключается из
replicas только по текущему Job UID, известному execution template и полному
подтверждению остановки всех контейнеров; terminal phase, label или NodeLost
не заменяют этот proof. Новый зарегистрированный CLI command одновременно
включается в exact terminal inventory consumer с привязкой к версии Job:
проверка только producer args оставляет завершённый rollout недостижимым.
Незнакомая команда, дополнительные args, работающий контейнер и чужой lineage
по-прежнему закрыто отклоняются. Такое исключение не выдаёт migration/check PASS
и не разрешает повтор DDL. Матрица: [#1977](../operations/control-plane-immutable-migration-1855.md#serving-lineage-и-сохранённая-история-jobs--1977).

У краткоживущего join witness сохраняется исходный monotonic ceiling до начала
blocking read/dry-run. Его проверяют заново после каждого blocking участка,
после durable INTENT перед внешним CAS и перед записью ACK, если между join и
ACK выполнялись другие чтения. Новое owner allowance и повторный wall timestamp
не продлевают первоначальный join. Истечение до INTENT не создаёт effect;
после INTENT оставляет закрытый UNKNOWN/readback, без автоматического resubmit.

Один durable journal обслуживается единственным in-flight async переходом,
включая status/reconciliation. Process-exclusive lock файла не сериализует
параллельные вызовы на том же handle. Конкурентный или reentrant caller получает
явный BUSY, а не очередь после потенциального UNKNOWN. После await заново
сверяются prefix/pending INTENT; положительный BEFORE не разрешает вторую
физическую CAS-попытку. Матрица и regressions:
[#2067](../operations/paired-token-release-2067.md).

В парном обновлении длительный server dry-run и полный снимок owner получают
до выдачи первого короткого native witness. После него повторно проверяются
точные spec/UID, свежесть исходного owner и закрытая граница API. Resume ACK
закрепляет Pod UID последнего готового readback с неменьшим resourceVersion.
Подмена Pod с неизменным Deployment RV проверяется отдельно по исходным
STOP UID и по содержимому обеих resume квитанций при завершении пары.
Native join сопоставляет sandbox, сохраняющий возможность исполнения в
защищённом namespace, с точным API Pod UID и именем до и после чтения CRI.
Снимок до чтения одновременно задаёт lineage Deployment. Для её UID,
включая API terminal Pod, требуется полное отсутствие в CRI.
[Матрица #2067](../operations/paired-token-release-2067.md).

Парное восстановление API Service и rollback используют общую блокировку
перехода. INTENT восстановления запрещает rollback этой пары до отдельной
повторной изоляции с новым допуском. Потеря ответа оставляет один INTENT.
Положительный ACK требует exact Service postimage и готовых EndpointSlice,
привязанных к тем же Pod Gateway. [Матрица #2067](../operations/paired-token-release-2067.md#восстановление-api-service-после-парного-обновления).

Новый reader/issuer, отсутствующий в установленном профиле, получает отдельный
протокол ввода: assigned UID, exact spec/image и dormant replicas0 связываются с
устойчивым create receipt до registry CAS. Schema handoff сохраняет его spec и
не объявляет READY; требовать старта до доставки необходимых authority keys
создаёт недостижимый цикл. Запуск требует свежего owner DELIVER той же source,
установки и операции. Потерянный ACK восстанавливается по own start intent,
exact spec и полному ready inventory без повторного старта; terminal required-set proof/RETIRE и
открытие API остаются отдельным допуском. Сохранённый boolean или caller proof
не заменяет authoritative read path. Для уже существующих cohorts их прежние
counts, join и terminal guards сохраняются.

Если новый CP image требует новую policy projection, прежний schema resume не
запускает его со старой policy. После DDL весь cohort остаётся положительно
joined на нуле (`STAGED_PENDING_AUTHORITY`). Отдельный pointer CAS допускается
только полным свежим owner inspect schema/Job/Pod/join, связанным с исходным
migration plan. Установка новой immutable projection сохраняет replicas0.
Последующий start принимает только exact spec из ACK этого же projection journal
и свежий owner DELIVER; положительная readiness всех Pods остаётся обязательной.
Чужой pointer, устаревший source, дополнительный env и неподтверждённый ACK
не являются основанием менять ожидаемый migration spec.

Открытие пользовательского API после обновления требует подтверждённой readiness
всего serving inventory: owner lineage, полный набор containers/init/ephemeral,
точные image digests и весь заданный template spec, включая config/secret volumes
и service account. Counters Deployment либо готовый main container не заменяют
этот proof. Если API должен работать для служебного policy readback, пользовательский
Service остаётся отдельно изолированным после положительного join старых writers.
Возврат маршрута связан с exact завершённым owner protocol и свежим authoritative
status, а не только с прежним ACK или completed Job. Исполняемый порядок:
[обслуживание API](../runbooks/portable-install.md#закрытие-api-при-согласованном-обновлении-компонентов).

Сравнение Deployment template с фактическим Pod учитывает только доказанные
defaults API: отсутствующий `enableServiceLinks` допускает добавленное `true`.
Явное `false` сохраняется без нормализации; неизвестные поля, изменённые containers,
credentials/config volumes и неподтверждённые статусы не становятся готовностью.
Проверены Context7 `/kubernetes/kubernetes` и
[исходник Kubernetes v1.35.5](https://github.com/kubernetes/kubernetes/blob/v1.35.5/pkg/apis/core/v1/defaults.go):
`SetDefaults_Pod` применяет это значение к Pod отдельно от PodTemplate.

После BIND отмена Pod немедленно закрывает command admission executor и отменяет
активную команду. Ограниченное ожидание разрешает только `QUIESCE` прежней
trusted роли с тем же binding. Полностью записанный положительный ACK executor
предшествует публикации quiescence record; он не заменяет sealed provider join,
owner fence либо physical Pod join. Timeout, потерянный ACK и отсутствие record
оставляют workspace закрытым. Изменение shutdown будущих Pod не восстанавливает
доказательства старого writer. Матрица и локальная квалификация:
[#2108](../operations/opencode-native-sessions-2108.md#отмена-после-bind-и-остановка-executor).

Отказ до первоначального допуска writer требует отдельного доказательства
`STOPPED_BEFORE_BIND`: exact retained Pod/UID, исходный доступный Node/UID,
полный never-started status всех пишущих контейнеров и закреплённый первый
initializer, который не пишет PVC до owner BIND. Одна terminal phase, отсутствие
Pod либо истёкший credential не заменяют доказательство остановки. Owner в одной
транзакции проверяет закрытый exact lease, отсутствие ACK/join/effects и снимает
лишь прежний intent, сохраняя immutable receipt. Существующий verified native
checkpoint и дерево файлов сохраняются; удалить можно только пустой начальный
native stub без истории. Terminal run не возобновляется: новый ход получает
свежую authority через существующую owner-команду. Потеря ответа перечитывает
receipt, неизвестный исход удерживает ресурсы. Матрица и доставка целого unit:
[#2108](../operations/opencode-native-sessions-2108.md#остановка-до-первого-bind).

При явной смене модели в проектном чате аккаунт хранилища остаётся
исходным. Аккаунт исполнения определяется по привязке, действовавшей
на номере конкретного хода. Перед выдачей аренды, фиксацией результата
и освобождением писателя после остановки до запуска модели владелец
сверяет ревизию исполнения с этой привязкой, а хранилище с сессией.
После подтверждённого BIND и остановки до запуска модели требуются точные
аренда, ревизия, поколение рабочего каталога и подтверждение остановки.
Повтор освобождения сохраняет контрольную точку. Следующий ход получает
свежий допуск к выбранному маршруту и проверенную историю даже после
нескольких таких остановок. Смена аккаунта не разрешает пропуск поколений
при проверке архива.

Проверка опубликованной runtime policy охватывает owner snapshot, runner preflight,
broker и native config consumer. Дополнительная локальная проверка использует
общий типизированный validator, а не устаревший запрет всего непустого overlay.
Регрессионная проверка должна проходить через фактическую admission-границу
consumer: успешный тест генератора конфигурации отдельно недостаточен.
Неизвестные поля, неподдержанная строгая cache policy и отсутствие managed workspace
по-прежнему закрыто отклоняются до запуска provider.

Отзыв права на публикацию итогового artifact не разрешает отбросить подтверждение
остановленного native writer. Completion сохраняет exact lease/fence/generation,
checkpoint CAS и исходный idempotency intent; owner фиксирует FAILED без новых
artifacts либо сохраняет прежний terminal verdict. Проверка текущего права и
возможная публикация сериализуются с изменением агента. До staging новые objects
не создаются; после staging точные непринятые версии удаляются только при известном
исходе commit. Неподтверждённый writer не превращается в пустую сессию.
Матрица и границы квалификации: [#2108](../operations/opencode-native-sessions-2108.md).

Runtime и preview координатора используют одинаковый закрытый набор допустимых
capabilities, затем пересекают его с текущими полномочиями инициатора, агента и
gate. `platform.artifact.manage` для собственного managed workspace не выдаётся
по роли координатора: он должен быть явно предоставлен агенту владельцем.
Выданное разрешение не теряется при материализации workflow stage. Интеграции,
запуск других процессов, чужие workspace и owner decisions этим не разрешаются.
Матрица: [OpenCode workflow workspace](../operations/opencode-native-sessions-2108.md).

Обычное продолжение после Human Gate не усекает завершённый результат интеграции.
Большой ответ передаётся через owner manifest и reader непосредственного
`CONTINUES`: действующие lease/RR, actor visibility, исходное решение и receipt,
точный materialized task и полный digest проверяются при каждом чтении страницы.
Отказ reader не разрешает повторить внешнее действие. Путь workflow evidence
сохраняет собственные predicates; полномочия этих путей не объединяются по одному
source ref. Матрица: [#2081](../operations/ordinary-integration-result-2081.md).

Ресурсное ожидание до claim не создаёт RuntimeRevision, lease либо проекцию
credentials. Очередь остаётся у владельца, а не в памяти controller; root без
активных execution nodes может вернуться в QUEUED. Допуск заново проверяет обычные
grants/initiator/session/account и создаёт единственный свежий execution.
Исходный срок credentials ограничивает подготовку Pod и не продлевается renewal
аренды. Матрица и границы наблюдения Kubernetes:
[#2079](../operations/runtime-resource-queue-2079.md).

Owner-команды рецепта и запись допуска образа повторяют целую SERIALIZABLE
транзакцию только после известного abort и завершённого rollback. Каждая попытка
заново проверяет actor/tenant, managed source, OCC и live attempt/fence/policy;
build/scan/push не входят в callback. Неизвестный COMMIT и отказ cleanup не
повторяются автоматически. Прежние receipts и события сохраняются атомарно;
точные границы и матрица: [#2060](../operations/role-image-owner-transactions-2060.md).

Перегрузка модели сохраняется отдельным закрытым кодом только после проверки
структурированного terminal failure и exact execution binding. Текст модели,
общая недоступность, timeout, auth и quota не разрешают смену модели. Сам код
не создаёт successor: автоматическая замена требует опубликованной версии
политики, свежего RuntimeRevision и подтверждённой остановки прежнего writer.
Матрица и границы реализации:
[#1973](../operations/model-capacity-fallback-1973.md).

Бюджет owner completion проверяется на полном опубликованном наборе результатов,
включая совместные ARTIFACT/FILE/COMMENT и SQL journal guard после доставки
outcomes. Успешная техническая передача не доказывает, что последующая приёмка
укладывается в тот же RPC-срок. Переиспользование SQL-плана не кэширует grants,
eligibility или решение авторизации; transaction-local planning scope
восстанавливает прежний режим до последующих команд и pooled reuse, а отказ
требует rollback. Нельзя исправлять стоимость планирования увеличением общего
тайм-аута либо ослаблением предикатов. Матрица:
[#1927](../operations/workflow-completion-planning-1927.md).

Приёмка результата проверяет фактический payload producer, включая явно
заданные необязательные поля, в обоих слоях — доменном evaluator и SQL guard.
Положительный fixture только с опущенными defaults не доказывает совместимость
native MCP вызова. Исправление схемы не позволяет повторить известный успешный
внешний эффект; retry отдельно доказывает read-only rejoin прежнего receipt.

Большая история завершённых интеграций передаётся продолжению целиком через
server-materialized digest manifest и защищённый reader непосредственного
`CONTINUES`. Reader заново проверяет live lease/RR, lineage и eligibility,
сверяет полный digest и исходный materialized task до выдачи страницы.
Обычные READ и отрицательные outcomes не отбрасываются ради task budget.
Сохранённый ref/hash не выдаёт authority и не переживает закрытие runtime lease.
Переполнение полного источника остаётся typed failure. Матрица:
[#1972](../operations/workflow-evidence-history-1972.md).

Новая конфигурация проверяет уникальность требований внутри каждого этапа до
подготовки применимого плана, записи и публикации. Повтор capability закрыто
отклоняется, а не удаляется молча. Одинаковое требование разных этапов допустимо.
Усиление mutation-проверки не меняет форму и доступность исторических снимков.

Команда, обещающая полную карточку агрегата, читает каноническую проекцию в
собственной owner-транзакции после изменения. Минимальные ref/version нельзя
сериализовать как полную карточку с нулевыми enabled/state, инструкциями и
действиями. Durable receipt закрепляет возвращённую версию: replay после
следующих изменений сохраняет прежний результат, а не читает новую карточку
под старым idempotency key. Сохранение, валидация, публикация и forward rollback
проверяются вместе с active bindings, outbox и отсутствием повторного события.

Ребро зависимости серверного процесса связывает логический этап, а не требует
переписать исходный физический отказ после успешного recovery. Допуск зависимого
исполнения сверяет точный закреплённый owner input с последней принятой записью
того же organization/root/step и положительным завершающим producer той же
бизнес-попытки. Один accepted-флаг, чужая попытка либо неизвестная provenance
не заменяют это соединение. Старые узлы, решения и журналы остаются неизменными;
прежние процессы продолжают проверять физические зависимости. HTTP-проекция
сохраняет опубликованную policy и отдельную черновую policy независимо, без
заимствования значения из другой редакции.


Менеджер исключения получает сохранённое решение точного source Gate и закреплённые
данные разбираемого шага. Текст комментария, диагноз модели и artifactRef не являются
полномочиями. Reader для manager не снимает общий coordinator fence: текущий owner
episode назначает exact manager node/ref, source closed capture и опубликованные
accepted dependency receipts; frozen RR/catalog и свежие ACL/effective CLEAN точной
ревизии проверяются независимо. Новая ревизия не подменяет старый pin. После
complete/cancel/expiry/revoke история сохраняется, прежний runtime read закрыт.
Не записывать обычные step inputs в businessAttempt0 ради обхода его provenance
инварианта. Immutable планирование, CLI dispatch и readback используют один закрытый
registry профилей владельца: копии списка известных профилей не доказывают готовность
исполняемого пути. Матрица: [#1943](../operations/workflow-exception-context-1943.md).

Явный evidence profile не расширяет authority по наличию payload-полей. Native
receipt должен связываться с опубликованным result key, exact dependency head,
producing epoch и неизменяемыми source pins. Отрицательное заключение сохраняет
проверенные facts отдельно от accepted results: они не становятся входом
зависимого шага как успешный результат. Captured command/log bytes подтверждают
происхождение и содержимое, а не автоматически сам факт выполнения команды.
Если model заканчивается раньше разрешённого native effect, completed capture
и lease не оживают: owner удерживает physical envelope до единственного join,
создающего fresh CONTINUES/RR. Outcome overflow сохраняет native fact и закрывает
граф устойчивым typed failure вместо усечения или повторного внешнего действия.
Пример закрытого профиля: [native COMMENT и QA report](../operations/workflow-review-qa-evidence-1949.md).

Добавление evidence profile согласованно включает все consumers: приёмку native
intent и результата, удержание physical run до owner delivery, join при обоих
порядках completion, исключение из обычного Gate continuation и сохранение
captured artifacts. Разные списки операций в этих местах могут завершить run
до доставки подтверждённых фактов. Внутри owner используется один закрытый
реестр delivery operations; он не заменяет published requirement, current grant,
frozen RR либо eligibility. SQL guard и Go evaluator разрешают receipt через
один авторитетный reader с сохранением row locks и их volatility. Hash новых
доказательств имеет единый byte frame для Go/SQL, не зависит от JSON escaping;
исторические snapshots/digests не переписываются. Каждый новый профиль отдельно
проходит model-first/effect-first и проверку фактического downstream claim.

Часы всего SERVER DAG принадлежат его существующему `ROOT_PROCESS`, а не
первому planned anchor: реальные физические исполнители могут уже находиться
в дочерних runs. Autonomous expiry, owner command и выбор раннего execution
перед Gate expiry используют одну точную область org/root/run и pinned workflow.
Нематериализованный anchor при terminal closure отменяется; запрещено делать его
FAILED, выдумывать turn/RR или менять materialization ради закрытия графа.
Полный owner envelope сохраняет подтверждённые результаты и uncertain WRITE,
закрывает leases/Gates и не мешает claim другого root. Матрица:
[#1935](../operations/server-root-deadline-1935.md).

Исторический SERVER business retry между двумя дочерними runs не является
root-to-root retry. Полный reader доказывает exact logical origin, опубликованную
политику, предыдущий immutable final journal/COMPLETED tuple и одобренный recovery,
затем передаёт bounded typed read proof всем строгим consumers. Same-root само по
себе недостаточно; technical final может отличаться от первого physical node.
Terminal/cancel не стирает историю и не требует нового active grant для её чтения;
текущая reader eligibility сохраняется. Матрица:
[#1939](../operations/server-workflow-retry-snapshot-1939.md).

Повтор результата terminal child не переписывает старый run, RR, callback или
receipt. Он получает свежий physical attempt и отдельную owner-proved delivery
boundary. Queued старое продолжение нельзя выдать модели со stale input;
живое продолжение нельзя скрыто отменить ради повторного WRITE. Приёмка нового
результата повторно соединяет exact owner decision, final execution provenance
и все сохранённые producers, включая early CONTINUES artifacts. Отказ
материализации delivery не отменяет уже подтверждённый внешний факт: нужен
durable отказ/terminal path и защищённый owner readback.
Матрица узкого прежнего профиля: [#1924](../operations/legacy-workflow-rework-1924.md).

Новая business attempt не разрешает повтор уже успешного внешнего WRITE.
При повторном исполнении owner сопоставляет опубликованный logical intent,
точный semantic input и текущие authority pins с существующим immutable receipt.
Совпадение допускает только защищённый read-only rejoin; новый lease/callID сам
по себе не создаёт новый эффект. Изменённое либо несвязанное намерение закрыто
отклоняется. Матрица ограниченного SERVER-профиля:
[#1836](../operations/server-workflow-effect-rejoin-1836.md).

Необязательный срок Gate задаётся только опубликованной owner-политикой этапа
и фиксируется при OPEN из одного момента времени БД. Истечение не подменяет
решение человека: exact Gate становится EXPIRED, зависимый граф и полномочия
закрываются атомарно; закрытые Gate не истекают повторно. Общий default и
обратное заполнение сроков запрещены. Поздний owner command фиксирует истечение
до возврата отказа и сохраняет его при replay. Ранний workflow deadline остаётся
отдельным исходом. При выборе ранней причины учитываются параллельные ветви
всего корня, а событие относится к действительно отказавшему узлу. Публичный
срок проверяется до сужения числового типа; переполнение не назначает новую
политику. Матрица и граница поставки: [#1869](../operations/owner-gate-expiry-1869.md).

Ошибка ответа COMMIT не доказывает rollback. Owner write, подготовивший объект
до transaction, сохраняет его exact version при неизвестном commit outcome,
включая transport error и cancel; возвращается прежняя ошибка, без fabricated
success или SQL/PUT retry. Непосредственная компенсация допустима до попытки
COMMIT либо при доказанном rollback (`pgx.ErrTxCommitRollback`), но не по одному
`ErrTxClosed`. Повтор исходного намерения заново проверяет authority и читает
сохранённый receipt. Возможный orphan не удаляется без owner-bound доказательства
отсутствия ссылки; отдельные ledger/purge paths сохраняют свои правила.
Матрица двух owner writes и regression с реально потерянным server COMMIT ACK:
[#1889](../operations/artifact-commit-ack-1889.md).

Preflight completion с artifacts использует ту же canonical
organization/actor/operation/idempotency-key lock, что и основной Execute:
matching receipt и intent разрешаются до требования активного lease.
Отсутствующий receipt сохраняет все свежие lease/grant/CLEAN/actor checks;
ObjectStore выполняется после commit preflight. Повтор не создаёт новую
attempt и не открывает terminal graph. Матрица и независимый decoded-payload
regression: [#1881](../operations/completion-receipt-preflight-1881.md).

Gate результата этапа наследует только exact `GateDecisions` опубликованного
этапа, закреплённого за execution root/node/agent и immutable RuntimeRevision.
Координатор не наследует aggregate Gate из наличия Human Gate у своих этапов:
каждый такой этап сохраняет отдельный materialized node и собственное
согласование. Новая публикация не меняет список текущего исполнения;
integration/delivery policies не смешиваются с workflow step policy.
Матрица: [#1872](../operations/workflow-gate-decisions-1872.md).

Прогноз последствий OPEN Gate выводится из специализированного перехода владельца,
а не только отсутствия активных физических узлов. Для SERVER-процесса APPROVE
обещает завершение лишь при принятии всех последних бизнес-попыток, отсутствии
других Gate, recovery и незавершённых действий; гипотетически одобряется только
точный producer текущего Gate. Recovery, integration и delivery обещают продолжение.
Прогноз не выдаёт grant и не заменяет свежие owner/OCC-проверки решения. Закрытая
история использует сохранённый исход перехода, а не нынешнее состояние графа.
Матрица: [#1928](../operations/owner-gate-consequences-1928.md).

Preview физического удаления использует тот же канонический retention
predicate, что фактический owner guard. Его boolean входит в version-pinned
impact digest, а закрытый blocker доставляется через API/VFS/PWA без
выдуманных active consumers. Soft delete и physical purge имеют разные
условия; отказ preview не заменяет свежую проверку под owner lock перед
внешним удалением.

Закрытый Gate проверяется после fresh authority и receipt replay, до применения
его исторических clocks. Он не инициирует новый expiry ни terminal root, ни
ещё активного root после завершённого дочернего этапа. Известное закрытие даёт
окончательный AlreadyResolved, а SQL failure не превращается в skip. Closed-only
row lock не меняет порядок блокировок OPEN expiry; перед эффектом выполняется
повторная проверка. Матрица и адресная проверка:
[#1873](../operations/terminal-gate-deadline-1873.md).

Чтение изменяемой конфигурации для редактора отделяется от допуска к
публикации/исполнению. Metadata-only workflow в DRAFT или ARCHIVED может
не иметь этапов; все bounds полей и eligibility сохраняются. VALID/PUBLISHED
draft и immutable published snapshot остаются непустыми. Postmutation
actor-action readback проверяется тем же reader, включая archive и доступные
replay. Terminal eligibility не расширяется: прежний command resolver может
скрывать архивный ресурс до receipt, сохраняя query read. Ошибка до commit откатывает
receipt/audit/outbox вместе с ресурсом.
Матрица: [#1870](../operations/workflow-metadata-draft-1870.md).

Продолжение после решения владельца переносит авторитетные Gate ref/version,
решение и точное сохранённое замечание в новый immutable task в транзакции
создания turn и lineage. Замечание владельца отделяется от результата внешнего
провайдера; отрицательное решение не описывается как одобрение. Feedback не
заменяет grant, не разрешает повторный effect и не открывает terminal root.
Публичная проекция callback сохраняет типизированное скрытие внутренней задачи.
Для SERVER_DAG_V1 восстановление attempt0 и попыток 2–4 также переносит в
новую immutable task причину exact episode, сохранённые ref/version/APPROVE/comment
его Gate и ограниченный текст completed manager analysis. Отсутствие manager
analysis не заменяется вымышленным разбором. Эти публичные пояснения не
принимают предыдущий результат, не отменяют published predicates и не разрешают
повтор UNKNOWN effect. Источник комментария — сохранённая owner-запись в той же
транзакции, а не повторно интерпретируемый request. Переполнение task закрыто
отклоняется без усечения сохранённого комментария.
Матрица и сквозной путь: [#1863](../operations/integration-gate-intent-1075.md#замечание-владельца-в-продолжении-1863).

Финальное удаление большого owner-графа проверяется на реалистичной истории,
а не только на пустом проекте. Точные relation_id входят в индексируемые
предикаты каждого ребра/таблицы; сравнение сохранённых устойчивых ключей
использует типизированные PK-колонки, не декартово JSON-сравнение. Оптимизация
не заменяет fingerprint графа, tenant boundary, row locks, lifecycle guards,
внешний inventory proof или одну terminal-транзакцию. Истёкший budget не
объявляется DONE и не разрешает ручное удаление receipt.

Readiness snapshot графа проверяет не только RETRY_OF, но и root-to-root
CONTINUES: оба owner-readable root относятся к одной непустой session,
предшественник SUCCEEDED, exact server-owned edge принадлежит новому root.
Внутреннее CONTINUES между attempts одного run не даёт cross-root полномочий.
Отсутствующее/дублирующее ребро, цикл, другая сессия или несовпадающий retry pin
закрыто отклоняются на owner, gateway и frontend boundaries. Это проверка
авторитетного чтения, без нового grant или события.

Корневой узел помощника имеет тип `AGENT_EXECUTION`, поэтому проверка
`RETRY_OF` не может отождествлять корень с `ROOT_PROCESS`. Для такого ребра
оба узла не имеют родителя и принадлежат точным owner-readable root runs
помощника; сотрудник узла совпадает с `AssistantRunPin`, обе привязки целиком
равны, сессия непустая и общая, номер попытки увеличен ровно на один.
Это узкое правило чтения применяется одинаково в control-plane, WebSocket
проекции и PWA; произвольный `AGENT_EXECUTION` не подтверждает lineage.
Оно не расширяет допуск `CONTINUES`, не создаёт grant и не меняет retry policy.

Окончательный PermissionDenied точного CompleteExecution закрывает собственные
runtime Pod/ticket/projection/сеть и tracker независимо от наличия deadline:
cancel/interrupt также отзывают lease. Transient outage не подменяется отзывом,
не даёт ложного terminal receipt и не разрешает удалить чужую attempt.

Организационный audit или audit другого проекта не становится собственностью
удаляемого проекта из-за FK на его сотрудника. В защищённой purge-транзакции
после exact inventory proof снимается только физическая assistant_agent_id
ссылка того же tenant на удаляемого сотрудника; audit/root actor/action/resource
сохраняются. Собственная проектная история удаляется по прежнему owner-графу.
Отвязка не разрешает чужую организацию, обычный runtime UPDATE или обход
immutable guard и откатывается вместе с неуспешным terminal.

Новые NO ACTION FK внутри замкнутого project purge graph должны быть
DEFERRABLE INITIALLY IMMEDIATE. Обычные транзакции сохраняют проверку FK;
только purge откладывает их до удаления полного графа в той же транзакции.
Fingerprint таблиц и действий FK не доказывает deferrability: отдельная
проверка schema и runtime guard обязательны до terminal-перехода.

Проверка удаления защищённой строки внутри purge опирается на точный
`project_purge_targets.row_key` и закрытый контекст текущей транзакции/процесса.
Родительская строка может быть уже удалена при отложенных FK, поэтому повторный
JOIN к ней не является устойчивым источником права удаления. Обычный runtime
не может создать контекст или расширить список targets. Отзыв `PUBLIC` не
отменяет отдельные grants из `ALTER DEFAULT PRIVILEGES`: для служебных таблиц
явно отзываются runtime INSERT/UPDATE/DELETE/TRUNCATE/REFERENCES/TRIGGER.
Необходимый существующим invoker guards SELECT сохраняется; он не разрешает
менять authority. Проверяется effective privilege фактической LOGIN-роли,
включая наследование, и отказ настоящих SQL mutations
([#1916](https://github.com/codex-k8s/kodex/issues/1916)). Новая связь обновляет
fingerprint только после сверки прежнего графа без собственного нового ребра.
Это относится и к каскадным связям. Одноразовая проверка свежей установки и
обновления должна подтвердить фактическое удаление новых проектных строк
и сохранение точных строк другого проекта в рабочем owner-пути.

Смена формата устойчивого состояния проверяется также в materializer очистки:
успешный snapshot/restore не доказывает достижимость GC нового формата.
Отдельно квалифицируются retention, exact object version, отсутствие чужого
workspace и terminal receipt удаления. Устаревший format predicate нельзя
оставлять как поддержку legacy либо компенсировать ручным удалением объектов.
Для native archive #2108 применяется только format3; workspace format2 имеет
собственный consumer и owner lifecycle.

Служебные таблицы разрешения purge не могут быть источником полномочий,
если runtime способен записывать в них напрямую. Для новых таблиц проверяются
не только PUBLIC ACL, но и default privileges владельца, наследуемые и прямые
права каждого runtime LOGIN, права на столбцы и grant option. Отзыв table-level
права не доказывает отсутствие column-level grant. Ограничения сохраняются
и при `SET ROLE`: `INHERIT FALSE` не запрещает переключение
в альтернативную роль с `SET TRUE`. Проверка охватывает все роли, достижимые
таким переключением. ADMIN OPTION у runtime или доступной ему роли также
закрыто отклоняется: он позволяет самостоятельно выдать SET/INHERIT и обойти
их первоначальное ограничение без собственного CREATEROLE. Runtime сохраняет только
чтение, необходимое действующим INVOKER guards; запись контекста принадлежит
защищённой owner-функции. Перевод guard в SECURITY DEFINER не является
равноценной заменой: он меняет `current_user` и требует отдельной проверки
всех ветвей authority. Миграция проверяет эффективные права и точное тело
функции разрешения, а не только её сигнатуру. Процедура —
[OPS-DOC-PURGE-AUTHORITY-1916](../operations/project-purge-authority-1916.md).

Повтор предварительной проверки инфраструктуры отличают от повтора основного
эффекта. Failed probe не разрешает новый запуск, пока не доказаны terminal/join
точной прежней Job, неизменность квитанций и отсутствие intents основного
эффекта. Если probe предшествует остановке сервиса, проверяется также отсутствие
STOP/RESUME intents и сохранение прежнего service spec. Новый ограниченный
attempt получает собственную Job и повторяет precondition; старые Jobs и
журналы сохраняются. UNKNOWN и утрата доказательств не превращаются в failed
probe. Матрица — [OPS-CP-IMMUTABLE-MIGRATION-1855](../operations/control-plane-immutable-migration-1855.md).

Диагностика отказа worker различает подтверждённую текущую причину, прошлую
историю и неизвестность. Exit code либо потеря локального потока не доказывают
отказ внешнего провайдера или конкретного ресурса. Закрытое наблюдение до
cleanup не меняет semantic intent повторного completion по тому же ключу;
результат принадлежит прежней owner-транзакции, usage/archive не теряются.
Матрица локального OOM-пути — [OPS-RUNTIME-MEMORY-001](../operations/runtime-memory-failure.md).

Completion фоновой работы связывает ключ идемпотентности с назначенным владельцем
поколением attempt/lease. Неизменный отчёт того же поколения повторяет прежнюю
квитанцию; новый recovery claim с другим lease/fence/generation не переиспользует
ключ старого отчёта. Ключ внешнего эффекта при этом сохраняется и не разрешает
новую запись. Изменённый payload того же поколения закрыто отклоняется.
Матрица интеграций — [OPS-DOC-INTEGRATION-COMPLETION-1899](../operations/integration-completion-generation-1899.md).

`childRunRefs` принадлежит точному узлу, а не всем узлам родительского run.
Ordinary child подтверждается серверными `DELEGATED_TO`/`CALLBACK_TO` и
materialized target внутри одного organization/root. Required Workflow
подтверждается persisted launch с exact origin/proxy/child root и связанными
рёбрами. Parent run сам по себе не доказывает происхождение. `PLANNED` и
`ROOT_PROCESS` не наследуют children; историческая связь materialized узлов
сохраняется после terminal. HTTP graph, полный realtime snapshot и event delta
используют одинаковое правило, не декодируют payload/summary как authority.

Workflow prompt получает компактный полный DAG из exact pinned опубликованной
ревизии: назначения, зависимости, порядок, parallel group и Human Gate.
Эта owner-проекция является данными, не эффективным frontier или разрешением
делегирования. Published version number берётся из authoritative version row,
а не сохранённого draft spec или workflow OCC. Snapshot/materialization digests
связывают новое содержание; исторические snapshots не переписываются.

Aggregate catalog не должен выдавать недопущенную exact ревизию и не должен
позволять ей блокировать соседние допустимые объекты. Пропуск разрешён только
по различимому отказу eligibility/отсутствию ресурса владельца; адресный read
сохраняет отказ. Повреждение найденного package, mismatch current pins и
ошибка чтения не относятся к отсутствию eligibility и закрывают весь read.
Фильтр и cursor применяются после единого authoritative eligibility rule;
пропуск не включает исторический decoder и не создаёт права на mutation.

Каталог собственных прав помощника использует ту же проверенную read-only
проекцию exact published package, что каталог назначенного сотрудника.
Корректный, но несовместимый с текущим executable registry пакет доступен
для диагностики как `PACKAGE_UNAVAILABLE`, `grantable=false`. Enable и
invocation по-прежнему проходят отдельный executable decoder и закрыто
отклоняются. Ошибки owner scope, binding, content digest, parser и чтения не
превращаются в диагностический успех и не скрываются blanket suppression.

Перепривязка consumer между configuration sets проверяет глобальную связь по
организации/kind/consumer, а не только версию нового set. Явное expected absence
разрешает только INSERT; существующая связь меняется только UPDATE с точными
revision/version. Отсутствующая связь не создаётся в режиме MATCH. Impact
commitment учитывает связи других sets того же kind и project/org scope;
список для выбора по-прежнему ограничен target set и read eligibility.
Stale digest/pins возвращают version mismatch без частичных effects, receipt,
audit или events. Успех сохраняет их в одной owner-транзакции; exact replay
возвращает прежний receipt и не перепривязывает consumer повторно.

Initial SYSTEM binding без физического version pin включается в owner impact
по effective текущей ревизии только для канонического организационного помощника.
После публикации выбранный consumer получает явный exact pin: прежний snapshot
проверяется по неизменившимся agent/binding versions и exact parent новой ревизии.
Это исключение принадлежит одной publication-транзакции; обычный rebind, PROJECT
и другие агенты не получают NULL fallback либо обход OCC.

Пустой результат claim не доказывает отсутствие изменений: истечение lease и
terminal непригодного кандидата сохраняют audit и command receipt в той же
транзакции. Только действительно неизменившийся idle poll может их пропустить.
Queued execution с terminal SessionStorage `ERROR|PURGED` сверяется до join
runtime eligibility: отсутствующая credential или конфигурация не скрывает
неисполняемый граф. Server-owned ClaimExecution ограниченно блокирует точные
tenant/session/node/storage, закрывает весь root graph существующим atomic
terminal path и сохраняет audit, receipt и ordered run/node/gate events.
Storage не переводится обратно в `LIVE`, свежий grant/RuntimeRevision не выдаётся.
`SNAPSHOT_READY|SNAPSHOTTING|DELETE_PVC_READY|ARCHIVED|RESTORE_READY|RESTORING`
остаются ожиданием, а не terminal failure.

Terminal storage reconciliation сохраняет различимую закрытую диагностику
до terminal command: stage/class и exact run/node/session refs, без archive
descriptor, исходного содержимого и credentials. Наличие такого наблюдения
не доказывает commit транзакции; replay или rollback не объявляются новым
terminal effect. Отсутствие общего eligibility warning не является
доказательством пригодности сессии.

Адресный Run и workspace RunGraph вычисляют session readiness одним owner
predicate в той же защищённой read-транзакции. Отсутствующая или повреждённая
storage metadata не превращается в готовность. UI блокирует продолжение только
по точной текущей conversation/session/run привязке; историческая ошибка другого
хода не переносится на новую сессию. Read-проекция не выдаёт grant и не заменяет
повторную серверную проверку перед claim.

Перед возобновлением provider thread подтверждённый read-only locator rollout
хранится отдельно от execution binding. Он проверяется по trusted session,
canonical workspace, regular single-link inode, owner/mode и размеру. Отказ
resume/bind не назначает thread/turn или usage. Только после bounded abort/join
writer тот же подтверждённый inode может дать свежий sealed archive descriptor;
старые size/digest не переиспользуются. Замена inode, неизвестный writer либо
невалидный locator закрывают capture. Исторический storage ERROR не чинится
переписыванием tuple или ослаблением admission.

| Переход storage-blocked execution | Результат владельца |
| --- | --- |
| create во время snapshot/restore | Queue сохраняется; claim не запускает provider до `LIVE` |
| claim при `ERROR|PURGED` | Одна owner-транзакция завершает root tree как `FAILED`, закрывает leases/turns/gates/effects; durable receipt, audit и ordered events |
| claim при transit state | Нет terminal-перехода и новых runtime grants; очередь ждёт штатный archive/restore |
| renew/complete после terminal reconcile | Прежняя lease/grant закрыто отклоняется существующим terminal fence |
| owner cancel до reconcile | Штатный OCC cancel закрывает весь граф независимо storage; последующий reconcile не повторяет эффект |
| replay/повторный poll после reconcile | Сохранённый command receipt либо отсутствие открытого кандидата; новых terminal events нет |
| retry/continuation | Новая attempt проходит обычную свежую authority и storage eligibility; terminal storage не восстанавливается автоматически |

Устойчивый cleanup receipt может повторно сообщать прежний produced descriptor
после его отдельной очистки. Владелец принимает доказанное exact terminal
завершение идемпотентно, не создаёт повторный эффект и сохраняет защиту от
current/foreign descriptor и циклов. Receipt upload/delete не заменяет свежую
authority; tombstone сохраняет owner binding для ограниченного разрешённого
replay, не открывая удалённый ресурс обычному каталогу.

`GUIDE-DOC-006` задаёт переносимый способ проектирования control plane,
планировщиков, оркестраторов, фоновых задач и других unit, где одна операция
связывает полномочия, несколько агрегатов, аренду, повтор и внешний результат.
Правила дополняют общую структуру `GO-DOC-001`, PostgreSQL-профиль
`GO-DOC-002`, события `GO-DOC-004` и распределённую безопасность
`GUIDE-DOC-003`.

Unresolved native effect обязан удерживать exact captured report/log revisions,
которыми владелец разрешил effect, независимо от terminal root, отменённого lease
или отозванного grant. Такое удержание не выдаёт reader eligibility и снимается
только после известного authoritative outcome либо точного project purge.
Admission удерживает ACTIVE HEAD SHARE до commit intent; purge получает HEAD
UPDATE и новым statement повторно проверяет retention. Снимок retention до
ожидания HEAD не разрешает удалять bytes после принятого intent. Проверка включает
оба порядка блокировок, UNKNOWN после cancel/expiry/revoke, known-terminal release
и отсутствие pin для посторонней revision.

## Защищённый вид ресурса

Ресурс считается защищённым, если его изменение способно:

- выдать или отозвать permission, роль, членство, привязку credential или
  делегирование;
- запустить, продолжить, повторить либо остановить исполнение;
- подтвердить решение владельца, scan/admission или иное заключение о
  допустимости;
- изменить расписание, аренду, попытку, заявку, доказательство завершения или
  проекцию, используемую для выдачи полномочий.

Для защищённого вида универсальный `create|update|transition|delete` запрещён.
Закрытый реестр перечисляет все такие виды и их специализированные команды.
Каждая команда имеет отдельные разрешение, источник полномочий, поиск
владельца, OCC/идемпотентность, конечный автомат, аудит и событие либо путь
чтения. Если хотя бы одна обязательная операция завершения, отмены, удаления
или повтора не имеет достижимого специализированного пути, вид нельзя открывать
даже для универсального создания.

При создании несущего полномочия ресурса сервер назначает владельца, начальное
состояние и область grant. Назначаемые роли, actors и permissions должны
входить в разрешённое вызывающему множество; включение себя в роль, повышение
собственных полномочий и выдача себе новой capability закрыто отклоняются.
Разрешение уровня проекта не заменяет проверку сохранённого `owner_actor_id`,
корневого инициатора или ребра делегирования. Административное исключение
допустимо только как явная permission и отдельный аудируемый сценарий.

## Идентичность графа

Фоновая работа имеет одну неизменяемую связку:

```text
organization + project + owner/root actor
+ root session/turn/attempt
+ current session/turn/attempt
+ parent process + launching delegation edge
+ immutable input digest + RuntimeRevision version/digest
+ workload + authority generation + grant JTI/fence
```

Идентификатор из запроса не подтверждает ни один компонент этой связки.
Сервер разрешает её из проверенного transport/signed context и заблокированного
состояния владельца. Grant фоновой задаче связывается с точными workload,
audience, полным методом, permission, session, turn, attempt, неизменяемым
хэшем входа и монотонным поколением. Заявка или grant на весь проект без этих
координат запрещены.

Дочерний процесс создаётся только через принадлежащее серверу ребро
делегирования:

- source содержит точные parent process/session/turn/attempt/input;
- target содержит точные role/session/turn/attempt/input и поколение grant;
- корневые actor, policy, playbook, trigger route и исходный неизменяемый снимок
  наследуются от заблокированного parent;
- вызывающая сторона доказывает право запустить именно это ребро;
- межсессионный дочерний процесс разрешён, но чужое либо несовпадающее ребро
  скрыто отклоняется;
- завершение parent либо закрывает весь обязательный дочерний граф, либо
  отклоняется при незавершённом дочернем процессе.

При материализации этапа Workflow CP передаёт в child input исходные значения
exact canonical root и его immutable опубликованной версии. Дополнительный
input делегирования может только дополнять их: совпадающее значение допустимо,
отличающаяся подмена закрыто отклоняется до создания child и его effects.
Общий key/byte budget проверяется после объединения. Повреждённый root/spec
является недоступностью авторитетного источника, не caller validation и не
основанием terminal eligibility. Ordinary delegation без Workflow сохраняет
прежний input; nested Workflow использует собственный canonical root.
История новой Session, callback artifacts и имя Workflow не заменяют эту
передачу. Значения данных не становятся authority, grants либо файловым доступом;
исторические inputs/RuntimeRevision не переписываются.

Подтверждаемое структурное изменение Workflow сохраняет каждое исходное ребро
оставленных этапов и объединяет его с зависимостями нового серверного фронта.
Без изменения порядка и parallel-групп исходный DAG сохраняется точно.
Удалённый либо перемещённый после своего потребителя prerequisite, повторный
key/dependency и явный caller-controlled DAG отклоняются до effects. Новым
этапам ключ назначает сервер. Before/OCC и вычисленный заново After проверяются
в owner boundary; After содержит точный применяемый draft, а не выдаёт authority.
Агрегация ждёт всех parallel peers; публикация создаёт новую immutable версию,
не переписывая historical execution pins, граф и inputs прежних запусков.

Ограничения human-text Workflow согласованы с Unicode `maxLength` схемы;
некорректный UTF-8 отклоняется, общий размер инструкций остаётся байтовым.
Обычная команда и подтверждаемый план используют один predicate. Диагностика
invalid proposal сохраняет прежний отказ и содержит только закрытые stage/field
реального rejecting guard, а не текст payload или ошибку зависимости. Consumer
принимает лишь точный canonical code/domain/detail и закрытый набор metadata;
неизвестные поля не становятся подсказкой, locator или разрешением повторить
эффект. Native ошибка и durable FAILED receipt сообщают согласованный код.

## Авторитетный граф выполнения

Минимальный граф для запуска по расписанию:

```text
Schedule
-> ScheduleOccurrence
-> ScheduledRun(attempt)
-> Session
-> Turn
-> TurnAttempt
-> ProcessRun / delegation tree
-> OwnerGate, если требуется
-> WorkClaim / worker grant
-> immutable result, receipt, audit, event или versioned read
```

Отсутствующий узел фиксируется как неприменимый с причиной. Нельзя хранить
только envelope планировщика, если session/turn/process уже материализованы.
`ScheduledRun` или эквивалентная неизменяемая запись связывает occurrence и
каждую отдельную attempt с точными версиями session, turn, process,
`RuntimeRevision` и итогового входа. Retry создаёт новую attempt и сохраняет
предыдущую, а не перезаписывает привязку.

Для Workflow и опубликованного этапа deadline назначается DB clock при первом
допустимом claim. Очередь до claim и интервалы ожидания решения человека
исключены из бюджета исполнения. Ожидание остальных результатов, continuation
и reclaim расходуют оставшийся бюджет. Пересекающиеся согласования дают одну
паузу для корня, часы параллельных этапов без согласования продолжают идти. Immutable RuntimeRevision
и exact runner ABI связывают все ancestor clocks с version/digest источника;
controller keeper и runner/provider независимо cancel/join по их минимуму.
Lease продление, делегирование, leased read и новый integration effect не
продлевают срок. Owner expiry атомарно закрывает полный граф как
`FAILED/RUNTIME_TIMEOUT`, сохраняя уже начатый WRITE как `UNKNOWN_OUTCOME`.
Late success не меняет terminal verdict; подтверждённые usage/archive pins
сохраняются только после исходной проверки результата и до отзыва lease.
Полная матрица и forward-only cutover приведены в
[ARCH-MC-007](../architecture/runtime-and-sessions.md#устойчивый-срок-workflow-и-этапа).

### Матрица переходов

До реализации developer составляет отдельную строку для каждого применимого
перехода. Объединять разные виды задач в одну строку без одинаковой семантики
полномочий и жизненного цикла запрещено.

Если контракт отдаёт приоритет аварийному возврату безопасной конфигурации,
optional cleanup не становится его предусловием: недоступный workload либо
внешний endpoint не должны блокировать guarded owner transition. Полномочия,
UID/version/full-spec и запрет изменения чужих ресурсов при этом сохраняются.
Незакрытая компенсация остаётся отдельным UNKNOWN с origin/receipts/inputs;
успешный возврат сам по себе не разрешает final PASS или удаление этих inputs.

| Переход               | Обязательная блокировка и проверка                                                                  | Атомарный результат                                                                                  |
| --------------------- | --------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------- |
| create/materialize    | owner, версии источников, допустимость, отсутствие конфликтующей привязки                           | новые узлы, неизменяемые input/revision, receipt, аудит, события                                     |
| claim/start           | точный предшественник в очереди, FIFO/session fence, workload/grant/attempt                         | одна победившая lease, attempt и claim                                                               |
| renew                 | lease token/fence, незавершённая session→turn→attempt→process/delegation                            | только продление той же attempt; terminal/stale закрыто отклоняется                                  |
| complete              | точный конечный результат worker, проверки открытых дочерних процессов и работ                      | turn/attempt/process/run/result и claims согласованы                                                 |
| cancel                | весь материализованный граф и owner                                                                 | lease/grants/claims/gates отозваны, связанные узлы завершены                                         |
| delete/cleanup        | отсутствие активной работы либо её согласованное закрытие                                           | достижимый `DELETED`, tombstone и авторитетное чтение                                                |
| retry                 | завершённый/просроченный предшественник, лимит, неизменяемый bounded SourceRef и предыдущая attempt | новая attempt/grant/revision и полный current execution tuple после закрытия старых gate/claim/lease |
| lease expiry          | блокировка строки точной lease и полная неизменяемая привязка                                       | старый граф закрыт до возврата в очередь/dead letter; один победитель                                |
| dead letter           | исчерпание лимита и доказательство завершения                                                       | поток заблокирован до ограниченного аудируемого repair/skip                                          |
| owner waiting         | точная привязка root/delivery/schedule                                                              | turn/process/occurrence/run переходят в `WAITING_OWNER`, leases отозваны                             |
| owner decision/expiry | receipt доставки или expiry по времени PostgreSQL, OCC/fence                                        | ровно один decision/expiry закрывает или продолжает весь граф                                        |

Завершение только одного envelope при живом дочернем исполнении запрещено.
Старт второй реплики фонового controller не является authority для общей
очистки его Jobs. Перед retry новый exact owner claim подтверждается renew;
старый writer разрешается только по прежней attempt/input и полной owner
связке, удаляется с UID/RV preconditions и joined до нового writer. Cleanup
своей попытки не удаляет replacement по имени; неизвестный Create не означает
владения. Namespace-wide sweep по одному managed label запрещён. Матрица
архиватора и cutover приведена в [OPS-PUBLIC-STABLE-001](../operations/public-stable-1810.md#архиватор-изоляция-попыток-двух-реплик).
Каждый путь terminal/cancel/delete/retry/expiry повторяет одну проверку owner и
отзывает все grants/leases/claims в той же PostgreSQL-транзакции. Путь чтения
скрывает claim как активный, если его авторитетный граф уже завершён, даже до
фоновой очистки.

Гонка claim/renew/cancel, owner click/expiry и complete/retry разрешается
row/OCC/fence-моделью с одним победителем. Повтор с тем же idempotency scope и
request hash возвращает сохранённый результат; новый эффект не создаётся.

Для Report/Renew/Complete/Fail сборки образа semantic intent исключает только
назначаемый заново transport CorrelationRef. Исходный Principal проходит
свежую проверку без изменений; actor/organization/project/permission/workload,
credential revision/authentication, lease/token/attempt/fence/OCC и payload
остаются в commitment. Новый correlation не создаёт второй effect, а чужая
authority и изменённый intent закрыто отклоняются. Сохранённые receipt hashes
не переписываются и не получают fallback decoder: cutover выполняется при
отсутствии активных сборок, последующие команды используют новые keys.

Для worker-команд сборки RoleImage известный rollback40001/40P01 повторяет
всю owner transaction после bounded cleanup, с прежними principal/key/intent,
OCC/attempt/fence/token и исходным deadline. Предел — три попытки; обычная
недоступность, cleanup failure и authority/lease rejection не дают права повтора.
Receipt и обязательные audit/outbox атомарны. Неизвестный commit разрешается
только через exact scoped receipt этого owner path без внешних действий;
BuildKit/push и новый attempt автоматически не запускаются. Матрица и native
проверка: [#2050](../operations/role-image-worker-transactions-2050.md).

Полученный batch runtime claims продлевается с момента получения ответа, а
не только после последовательной материализации Pod. Каждый keeper немедленно
и периодически вызывает существующий exact lease/fence/generation renew;
отказ отменяет материализацию. Финальная публикация Pod и warm dispatch
сериализованы с renew и проходят свежий owner fence до эффекта. Передача tracker
сначала отменяет и дожидается keeper, затем продлевает ту же lease: двух
конкурирующих владельцев heartbeat нет. Shutdown отменяет и дожидается всех
keepers до закрытия RPC клиента. TTL, attempt, authority и owner expiry/requeue
при этом не расширяются; transport 404 сам по себе не доказывает expiry.

## Решение владельца

Mailbox Human Gate проверяется независимо от generic integration approval policy.
Для email с generic `NONE` подтверждение exact mailbox gate открывает только
исходную invocation с теми же organization/project/root/input и активной версией
grant. Завершившийся сотрудник не блокирует этот effect, если root ещё находится
в `WAITING_HUMAN` и точный gate одобрен; это не оживляет terminal root, отозванную
lease либо grant. Claim и последующая email authorization используют одинаковое
ограждение. Повторное одобрение не создаёт новую invocation или отправку.

### Ограниченное восстановление доставки runtime heartbeat

Источник — тот же `RuntimeWorkService.RenewExecution` и authoritative
`WorkLease.expires_at`. Контроллер передаёт только прежние exact lease/fence/
generation; actor и workload проверяются обычным transport/owner command.
Нет нового endpoint, grant, attempt, события или локального продления TTL.
Ответ принимается только с совпавшими pins и допустимым ещё не истёкшим expiry.
Предыдущее подтверждённое expiry ограничивает весь новый RPC и его повторы;
ответ после этого срока не восстанавливает исполнение. Наблюдение сетевого
сбоя не доказывает revoke, но и не назначает новый срок полномочий.

| Переход heartbeat | Контроллер и владелец состояния |
| --- | --- |
| Claim → materialization | До первой подтверждённой renewal нет повторов по предполагаемому TTL; свежий exact owner ответ обязателен до публикации |
| Периодическая materialization / публикация | Только `Unavailable/DeadlineExceeded`, ограниченные число/задержки и прежнее expiry; публикация сериализована с renewal и отдельно ограничена expiry |
| Keeper → tracker | Keeper отменён и joined; последний успешный renew передаёт tracker подтверждённый expiry, без второго heartbeat writer |
| Track → drain | Тот же expiry; graceful stop не выдаёт authority, renew ограничен независимым drain budget и потерей leadership |
| Renew success | Owner повторно проверяет exact живую lease/graph; контроллер принимает только matching pins и свежий expiry, без подмены input/revision |
| Permission/NotFound/stale/mismatch | Немедленный закрытый отказ без повторов, Stop/Delete и завершение локального coordinator; owner terminal не переписывается |
| Временная доставка без подтверждённого expiry | Один bounded RPC, затем закрытый отказ; неизвестный commit не считается renewal success |
| Подтверждённое expiry / исчерпание попыток | RPC прекращён, workload закрыт; устаревший success не оживляет terminal/root и не запускает retry attempt |
| Cancel/delete/root terminal/lease expiry | Прежняя owner-транзакция отзывает leases/grants всего графа; свежий renew отвергается, исторические receipts не назначают новый expiry |
| Callback завершился во время recovery | Локальный watcher joined; callback сохраняет terminal result, heartbeat не создаёт второе completion |

Небольшой запас до authoritative expiry используется только для раннего
прекращения RPC и локального cleanup, никогда для расширения срока. Heartbeat
не разрешает новый пользовательский effect при отказе его отдельной authority.
Проверки покрывают три фазы, ошибочный ответ, повторный exact tuple, revoke,
parent cancellation, expiry и отсутствие публикации/воскрешения после отказа.

### Обязательный дочерний Workflow обычного сотрудника

Native `launch_workflow` использует только closed
`RuntimeWorkService.LaunchWorkflowExecution`; runtime-controller не получает
owner `LaunchRun`. CP разрешает organization/project/root actor из текущих
lease/fence/generation и immutable revision, проверяет materialized и current
`platform.run.launch`, а также exact `workflow.launch` корневого пользователя.
Клиент передаёт только locator существующего опубликованного Workflow, task,
title и input. `AGENT_DELEGATION` назначается сервером. Configuration plan и
право SYSTEM/PROJECT помощника для этого пути не требуются и не наследуются.

Workflow сохраняет собственный root, version-pinned steps и canonical claim
scope. Отдельная required relation закрепляет origin root/run/node/session/
turn/attempt/generation/input/revision, дочерний root, опубликованную workflow
version и local callback edge. Parent/root не подменяет workflow step scope.
Graph содержит local proxy node; события и durable callback receipts используют
существующий ordered run-event и continuation путь.

| Переход required Workflow | Owner-транзакция и результат |
| --- | --- |
| launch/materialize | Project-scoped сериализация до row locks; свежая authority; canonical WF root, immutable relation, proxy/edges, receipt/audit/events |
| claim/start | Текущие root actor, origin capability и exact workflow permission всех required ancestors; собственный свежий RuntimeRevision W |
| renew | Exact W lease/fence/attempt; parent cancel атомарно отзывает W lease, поэтому stale renew закрыто отклоняется |
| parent complete | `OPEN` relation не допускает terminal parent; continuation ждёт все required results |
| W complete | Один terminal relation/proxy transition и durable callback P; FAILED/CANCELLED result не допускает parent SUCCEEDED |
| parent/root terminal или cancel | Та же транзакция закрывает все required roots и их leases/turns/gates/effects; terminal parent не получает новый callback turn |
| owner W cancel/reject | Закрывает собственный canonical graph W и required subtree; живой P получает durable CANCELLED/FAILED callback |
| retry | Новый origin/root/attempt и новая relation; прежние coordinates и result не переписываются |
| lease expiry / eligibility failure | Существующий ClaimExecution terminal path и та же required reconciliation; не новый timer |
| owner gate / changes requested | Существующий OCC gate и fresh continuation; required results остаются обязательными; generic gate expiry — NONE/N/A |
| delete / purge | Сначала штатный terminal/trash, затем exact project purge graph и row-targeted protected cleanup; обычный delete relation запрещён |
| replay / unknown response | Exact active authority проверяется до receipt replay; accepted intent не создаёт второй child при новом transport key |

Bounded required graph ограничивает cardinality и глубину; переход terminal
не допускает частично закрытый envelope. Ошибка audit/event/receipt откатывает
все вложенные terminal transitions. Авторитетный readback: canonical Run/Graph,
server-owned launch/callback refs в ответе native operation и callback Turn;
payload actor, tenant, source и parent/root lineage не являются authority.

`OwnerGate` закрепляет назначенные сервером root actor, recipient, process,
current session/turn/attempt/input, policy, schedule/occurrence/`ScheduledRun`,
delivery ID, canonical payload digest и фактический post/interaction receipt.
Общая permission или actor ID из payload не разрешают решение.

Для проектного согласования до сверки версии, разбора решения и выдачи
сохранённой квитанции проверяется тот же доступ к корневому запуску, что при
чтении карточки. Если `run.view` или правила личного чата закрывают запуск,
любая версия команды возвращает `NOT_FOUND`, включая повтор после решения.
Затем отдельно требуется `gate.resolve`. Для согласования текста дополнительно
проверяется принадлежность запуска инициатору.

- До авторитетного receipt доставки решение закрыто отклоняется.
- Истёкшая карточка не выдаётся на доставку.
- Ограниченный обработчик expiry выбирает просроченную строку по времени
  PostgreSQL.
- Click и expiry блокируют одну строку и дают ровно один конечный эффект.
- `APPROVED`, `REJECTED`, `EXPIRED`, `CANCELLED` и
  `CHANGES_REQUESTED` имеют разные явно документированные переходы.
- `CHANGES_REQUESTED` не отображается автоматически в `FAILED`: если
  продуктовый контракт требует продолжения, прежние attempt/grants закрываются,
  а тот же process получает новые созданные сервером turn, input и
  `RuntimeRevision`; граф расписания хранит отдельную привязку продолжения.
- Повторный `CHANGES_REQUESTED` проходит тот же переход из `CONTINUATION`:
  новый gate/feedback/attempt не перезаписывает историю и атомарно обновляет
  current tuple процесса, occurrence и `ScheduledRun`.

## Свежая `RuntimeRevision`

Исторический `current_version_id` окружения в terminal `DELETED` не считается
действующим потребителем секрета. Отзыв и recovery материала используют один
инвариант: текущая версия любого не удалённого окружения, включая `DISABLED`,
существующая agent binding и immutable revision активного запуска независимо
удерживают соответствующий секрет/его ревизию. Удаление ENV не снимает защиту
binding или активного запуска. История окружений и завершённых запусков
сохраняется без обязанности бессрочно хранить материал секретов; текущая
активная ревизия самого секрета остаётся доступной до штатного отзыва.
Owner/scope, OCC, idempotency и exact UID/RV cleanup при этом не меняются.
Claim повторно связывает cached candidate с активным ENV, агентом и exact
binding/version/digest до записи RuntimeRevision. Зависимые row locks берутся
ENV → agent → binding через `FOR SHARE SKIP LOCKED` внутри малого savepoint:
изменение либо занятая строка освобождают частичные locks и оставляют работу
в очереди, ошибка SQL закрыто отклоняется. Успешные locks сохраняются до owner
commit. Historical version pin не заменяется текущим head; fallback для пустого
pin разрешён только существующему системному профилю помощника. Caller context
ограничивает прочие database waits. Этот fence не заменяет отдельный свежий
допуск секрета при credential projection.
Область конфигурации выводится из точных agent/ENV metadata: системный помощник
с общим ENV может иметь проектный контекст conversation/session/run. Такой
контекст не превращает ENV в проектный ресурс. Для обычного агента сохраняется
совпадение проекта ENV, агента и запуска; исключение разрешено лишь точному
системному профилю с `ORGANIZATION` ENV и отсутствующим проектом агента/ENV.
Регрессия: `TestDeletedEnvironmentSecretRetentionComponent` ([#1875](https://github.com/codex-k8s/kodex/issues/1875)).

Новая привязка либо rollback исторической версии ENV повторно проверяет весь
сохранённый дескриптор секрета через тот же scoped resolver, что create/publish:
точные ref/revision, namespace/name/key, UID/RV и digest. Ревизия обязана быть
явной и `ACTIVE`, сам секрет — `ACTIVE`; замена исторического pin текущей
ревизией запрещена. Область выводится из ENV/agent metadata, включая системный
профиль с проектным контекстом запуска. `SHARE NOWAIT` на exact Secret/revision
сохраняются до commit; занятая строка даёт временную ошибку без изменения
owner state. Claim выполняет ту же проверку внутри своего candidate savepoint:
непригодный секрет использует существующий отказ `runtime_environment`, а
storage/lock error не превращается в terminal отказ графа либо metadata miss.

Terminal retirement recovery отличается от completion активной операции.
Только завершённые legacy `CREATE|ROTATE` и `PUBLISH/COMPLETED` опубликованного
draft обрабатываются в `READ COMMITTED` под прежними scoped locks Secret и
operation/draft. Отдельный retention SELECT после получения Secret lock видит
победивший admission commit. Retirement, cleanup intent и audit атомарны;
точные claimant/generation draft и UID/RV материала сохраняются. Известная
нетерминальная операция откатывает probe без effects и проходит прежний
`SERIALIZABLE` путь заново. Если locked recheck уже terminal, он возвращает
Conflict до любых effects или ответа `DELETE`; SQL/auth error не разрешает
fallback. Ожидание блокировки в `SERIALIZABLE` само по себе не обновляет snapshot
и не доказывает свежесть retention.

| Сценарий | Авторитетный результат |
| --- | --- |
| Historical `ACTIVE` R1 при текущей R2 | Exact R1 допускается; receipt replay сохраняет pin |
| R1 `RETIRED` либо Secret `REVOKED` | Publish/bind/rebind/rollback закрыто отклоняются без owner effects |
| Admission удерживает SHARE и фиксирует ссылку первым | Terminal recovery после ожидания видит ссылку и возвращает `KEEP` |
| Terminal recovery удерживает Secret lock первым | Admission временно недоступен; после retirement новый допуск R1 отклоняется |
| Ошибка descriptor/retention/retirement/cleanup intent | Полный rollback, разрешение удалить материал не выдаётся |
| Очистка ciphertext опубликованного draft | Отдельный точный intent/ACK; `KEEP` опубликованного материала не разрешает удалить его |

Регрессии: `TestHistoricalEnvironmentSecretAdmissionComponent` и
`TestHistoricalSecretRecoveryConcurrencyComponent`
([#1876](https://github.com/codex-k8s/kodex/issues/1876)).

**Отзыв секрета при конкурентном допуске** ([#1878](https://github.com/codex-k8s/kodex/issues/1878))

| Переход | Полномочия, состояние и наблюдаемый результат |
| --- | --- |
| `DELETE /api/v1/runtime-secrets/{secretRef}` | Шлюз проверяет сессию и CSRF. В `PrepareRevokeRuntimeSecret` владелец control-plane разрешает организацию, проект и `secret.revoke`, проверяет `If-Match` и ключ идемпотентности. `PREPARED` сохраняет версию и текущую ревизию секрета. |
| `ConsumeRuntimeSecretOperation` | Только брокер с точным допуском получает `CLAIMED`, поколение и срок аренды. Подготовка и захват сохраняют секрет активным, без события изменения и разрешения удалить материал. |
| `CompleteRuntimeSecretOperation` | Только метод брокера `platform.runtime-secrets.operations.complete`. Сервер читает ID и вид операции в организации, выбирает `READ COMMITTED` лишь для `REVOKE` и сверяет оба поля под `FOR UPDATE OF operation, secret`. Остальные завершения сохраняют `SERIALIZABLE`. Под блокировкой повторно проверяются права автора, захват, поколение, аренда, версия и текущая ревизия. |
| Сначала публикация или привязка | После получения блокировки отдельный запрос читает свежие ссылки текущих окружений, привязок и активных `RuntimeRevision`. Любая ссылка даёт `ResourceInUse`. При отказе в доступе, конфликте, истечении аренды или ошибке записи транзакция откатывается без события и очистки. |
| Сначала отзыв | При записи квитанции повторно проверяется срок аренды. Состояние `REVOKED`, аудит, снимок и одно событие `RUNTIME_SECRET_CHANGED` фиксируются вместе. Только после подтверждения брокер может выполнить очистку. Ожидающая публикация отклоняется, занятая привязка получает временный отказ, после фиксации допуск отозванной ревизии невозможен. |
| Повтор и отказ брокера | Точное повторное завершение возвращает сохранённый результат без нового события. Ошибку фиксирует `FailRuntimeSecretOperation` для того же захвата с аудитом без изменения секрета. Авторитетные источники результата — квитанция операции и чтение секрета. |

Проверка `TestHistoricalSecretRecoveryConcurrencyComponent/revoke` использует
маркер без внешних полномочий в одноразовой PostgreSQL. Порядок ожидания
проверяется через `pg_blocking_pids`. Брокер и Kubernetes извне не вызываются.

Декларация `platform.run.delegate` не создаёт разрешённые цели делегирования.
План процесса связывает этап с фактическим исполнителем, а не с текстовым
поручением координатору найти другого исполнителя. Процесс, в котором все этапы
принадлежат координатору и нет обязательного делегирования, не может объявлять
делегирование необходимым инструментом этапа. Проверка draft/публикации должна
отклонять этот нематериализуемый профиль; исторический план не переписывается.
Структурно корректная конфигурация остаётся доступной для чтения и исправления,
даже если новый semantic guard запрещает её выполнение. Readiness закрывает
запуск, а не весь каталог; повреждённая структура по-прежнему отклоняется.

Для `SERVER_DAG_V1` наличие других исполнителей не требует выдавать менеджеру
`platform.run.delegate`: штатным переходом владеет сервер, проверяющий результаты.
В `MANAGER_DRIVEN` прежняя проверка полномочий координатора сохраняется.
Допуск и публикация конфигурации сами по себе не доказывают работу планировщика.

Физический узел серверного шага получает неизменяемые logical origin,
business attempt, run, turn, agent и runtime attempt. Материализованный узел
не возвращается в PLANNED для повторного назначения. Capture завершения
атомарно сохраняет точные producing RuntimeRevision, completed lease/generation
и immutable revision/content pins фактически вставленных файлов. NULL означает
отсутствие capture; пустой batch означает завершение без файлов и также неизменяем.
Capture не является приёмкой: CLEAN, доступность и обязательные бизнес-результаты
проверяются отдельно. Повтор completion читает прежний receipt; он не заменяет
capture и не создаёт новую попытку. Прямое удаление provenance запрещено;
удаление проекта использует только точный защищённый purge target.

Журнал бизнес-попыток принадлежит logical anchor и пополняется ровно одной
записью за завершение, без изменения прежнего префикса. Каждая запись связывает
business attempt с точными final physical node, run, turn, runtime attempt,
RuntimeRevision и completed lease/generation; technical continuation не меняет
business attempt. Snapshot входов закрепляет целиком принятую запись объявленного
предшественника и не меняется после назначения physical node, включая пустой
snapshot. Проверка происхождения в БД не заменяет бизнес-проверку: перед записью
принятого результата сервер отдельно проверяет обязательные predicates,
доступность evidence и отсутствие незавершённых действий. Проверка хранения
журнала сама по себе не доказывает автоматический dispatch или приёмку PDLC.

`CURRENT_COMPLETION` выбирает единственный файл с именем из опубликованного
требования внутри capture текущего завершения. `CAPTURED_ARTIFACT` дополнительно
требует exact revision/digest в frozen catalog завершающей RuntimeRevision и
производителя в закрытой обратной цепочке CONTINUES той же бизнес-попытки.
Разветвление, пропущенное звено, другой run/agent/origin или неоднозначное имя
не превращаются в выбор последнего подходящего файла. Текущий root actor,
project/agent/run/artifact eligibility, effective CLEAN и content receipt
проверяются заново; HEAD lock удерживается до общей owner-транзакции, историческая
ревизия не подменяется текущей версией HEAD. Каталог следующего технического хода
должен объединять принятые dependency pins и собственные завершённые captures
этой попытки: ожидание бизнес-приёмки для собственных промежуточных файлов
создало бы взаимную блокировку между публикацией PR и проверкой его наличия.

Продолжение процесса наследует входные значения только из доступного текущему
actor завершённого Run той же session/tenant/target. Новый task не подменяет
эти значения. Каталог, single read и command проверяют их против текущей
опубликованной схемы; добавление несовместимого обязательного поля закрывает
продолжение. Кэш целевого профиля не кэширует eligibility чужого input.
Preview показывает те же унаследованные значения; иной caller input отклоняется.
Новая owner-транзакция сохраняет их immutable snapshot прежним LaunchRun путём.
У очереди и interrupt порядок принятия сообщений может отличаться от порядка
исполнения; текущая задача определяется exact submission pin, а не последним
сообщением истории. Предыдущая история и исходные task bytes не переписываются.
Continuation после result gate получает в свежем prompt snapshot последнее
состояние/решение gate точного текущего шага/root. Старое сообщение ребёнка
«ожидает решения» не заменяет этот owner read. Проекция исключает integration
invocations и не выдаёт полномочий: она не разрешает агенту нажать approve,
использовать чужой gate или выполнить send. Unknown/противоречивое решение
закрыто отклоняется; исторические snapshots не меняются.
Диагностический артефакт о недоступном инструменте не является требуемым
бизнес-результатом и не подтверждает его приёмку.

Добавление хода помощника, включая retry и interrupt, проверяет готовность
текущего привязанного окружения до отмены прежнего хода и изменения очереди.
Смена платформенного default image не переписывает опубликованные версии
окружений или исторические inputs. Устаревший pin отклоняется до создания хода;
переход выполняется публикацией новой версии с явным impact/rebind потребителей.
Отказ не создаёт domain event: результат читается через текущую конфигурацию
окружения и список диалогов, очередь остаётся неизменной.

Право помощника использовать configuration tools выводится из принадлежащего
серверу SYSTEM либо PROJECT профиля и точной связки organization/project,
root actor, conversation/session/turn/node/attempt и immutable revision.
Классификация автора события не является источником этого права: проектный
помощник сохраняет автора AGENT, не становится SYSTEM_ASSISTANT и не выдаёт
прав обычному сотруднику. Неизвестный профиль, чужой владелец, несовпадающий
snapshot либо terminal execution закрыто отклоняются. До выполнения эффекта
сохраняется RUNNING; SUCCEEDED/FAILED используют ту же привязку и terminal
fence. Этот путь не заменяет отдельную проверку точного integration grant.

SYSTEM core принадлежит организации, а выбранный в диалоге проект — контекст
экрана, не владелец системного помощника. Непустой context разрешается только
для существующего ACTIVE проекта той же организации. Для PROJECT профиля и
обычного сотрудника сохраняется точная привязка проекта самого агента.
Отсутствующий или чужой context закрыто отклоняется до seal/claim; continuation
закрепляет свежую базу, не переписывая прежнюю immutable историю.

Материализованные `SessionContext` и continuation notice имеют исполняемый
consumer вплоть до фактического provider input, а не только запись в snapshot
или projection. Свежий provider thread получает ограниченную историю как данные;
`thread/resume` не переигрывает уже сохранённую историю и получает только новое
сообщение продолжения, привязанное к текущим revision/session/turn/attempt.
Это сообщение доставляется один раз без дополнительного дублирующего delta;
повтор terminal callback не запускает provider turn заново. Роль сообщения
в истории не становится источником новых полномочий.

`PURPOSE` продолжения может ссылаться на полное текущее задание через
версионированную серверную проекцию его точных размера, digest и
run/node/session/turn/revision/attempt только при доказанной доставке
неизменённых байтов задания в том же provider input. Для предварительного
просмотра используется отдельный prospective вид без выдуманных turn pins.
`INPUT`, ограничения владельца и сохранённая история не усекаются ради
размера notice. Собственный шаблон владельца с `{{.task}}` по-прежнему
получает полное задание; превышение consumer bound закрыто отклоняется.
Исторические sealed snapshots и опубликованные renderer/instruction версии
не переписываются. Связка producer → фактический consumer проверяется одним
синтетическим immutable input для нового и продолженного provider thread.

Свежая root-попытка Workflow, включая Retry в прежней Session, не наследует
выполненность шагов из истории provider, старых callback или `RETRY_OF`.
CP до seal закрепляет свежую owner-проекцию current root/node/session/turn/
attempt, exact опубликованной версии и состояний её шагов в обязательном
PLATFORM `CONSTRAINTS` существующего snapshot. При continuation проекция
перечитывается из текущего owner состояния, а не копируется из прошлого ввода.
Same-root continuation определяется проверенным `CONTINUES`, а не наличием
истории; завершённые шаги этого root не повторяются. Каталог до первого child
result может быть пустым: это само по себе не blocker первого допустимого шага.
Все данные и guidance остаются advisory, не переносят artifacts/grants и не
заменяют свежий owner frontier при effect. История и прежние immutable pins
сохраняются; ошибочное поведение исправляется поставляемым системным контекстом,
не управляющим сообщением от имени пользователя.

| Проекция Workflow prompt | Сохраняемый инвариант |
| --- | --- |
| Initial claim / новый Retry root | Только шаги нового root; прежний INTAKE не считается выполненным |
| Same-root callback / continuation | Только текущие callback receipts и permitted result pins; прежние SemanticValues не переиспользуются |
| Durable snapshot / rejoin | JSON-представление до seal сохраняет все поля и точные числа; Prompt и оба digest совпадают после roundtrip |
| Неизвестная lineage / несовпадающие pins | Закрытый отказ до materialization; grants, историю и старый snapshot не исправляют |

Инструкции публикации результата поставляются всем новым execution через
версионированный PLATFORM `FILES`, а не исправляющим сообщением пользователя.
В outbox помещаются только запрошенные допущенные файлы; промежуточные архивы,
копии репозитория и материалы сборки остаются вне каталога результата.
Доказательства контрактов публикуются отдельными UTF-8 файлами или валидным
JSON. Неподдерживаемый запрошенный формат не подменяется молча: агент сообщает
ограничение. Финальный текст не доказывает публикацию: owner сохраняет прежний
artifact inspection и атомарный terminal commit. Исторический sealed `FILES`
не переписывается новой инструкцией. Отказ completion callback фиксируется
закрытыми stage/reason/code и доверенными execution pins без сырых payload,
credentials и remote error details; запись отказа не подтверждает commit.

Все роли используют один файловый порядок: уже материализованный attachment
сначала находят по имени и точному пути в FILES/manifest, сверяют исходные
size/digest и читают разрешённым локальным инструментом. Редактирование идёт
только в отдельной рабочей копии INPUT либо собственных файлах workspace;
оригиналы, SESSION/context и знания остаются read-only. Каталог через API
применяется для ещё не материализованных разрешённых файлов, в том числе
результатов предыдущей роли. Локальная копия, имя и справочник не выдают
полномочий и не подтверждают публикацию результата. Локальное чтение не
является запасным транспортом после remote denial/failure.

Этот порядок задаётся платформой для сотрудников, SYSTEM и PROJECT
помощников, включая дочерние execution и warm/continuation, а не отдельным
пользовательским промптом. Cwd — `/workspace/work`; `WORKSPACE.md` содержит
карту каталогов и порядок первых действий. Редактируемые INPUT-копии лежат
в `/workspace/work/input`, прочие рабочие файлы — в `/workspace/work`.
Оригиналы и история — `/workspace/input`, контекст — `/workspace/context`,
знания — `/workspace/knowledge`; защита обеспечивается read-only mounts
и проверкой путей, а не только инструкцией. Пользователь называет файл или
задачу; агент самостоятельно разрешает имя по текущему дереву и manifest,
при неоднозначности различая происхождение и версию, без угадывания ID.
При работе с исходниками агент сначала смотрит разрешённое дерево/индекс,
затем полностью читает нужные файлы. Полное byte-integrity/EOF сканирование
пакета и содержательное чтение — разные доказательства; весь репозиторий
не выводится в prompt автоматически. Явное требование полного чтения
конкретного источника сохраняется. Разрешённое локальное чтение до EOF
не требует повторного remote read_file или вывода каждого байта в tool response.
Справочник не выдаёт Git/network/credential/publication grants и не делает
локальные файлы устойчивыми результатами. После join прежнего provider
следующее исполнение заново создаёт рабочую область и копии из pinned
оригиналов; результат до terminal сохраняется разрешённым artifact/Git path.

Полные current `RuntimeRevision.instructions` доставляются native
`turn/start.additionalContext` каждого хода: numbered application entries
сохраняют exact UTF-8 bytes одного snapshot, а отдельный application entry
назначает его SHA256/bytes/chunk count и заменяет прежние runtime instructions.
Каждое значение ограничено3000bytes до provider truncation1000approx.tokens
(4000bytes в закреплённом upstream); порядок задают закрытые
числовые ключи, соединение без разделителей воспроизводит весь исходный текст.
Model/reasoning pins передаются прежними explicit turn fields. В Codex0.160 изменение
`thread/resume.developerInstructions` не заменяет generic developer message
сохранённой истории. Поэтому thread/start/resume получает только устойчивую
инструкцию привязки, без задачи или прав attempt; полная текущая инструкция
доставляется application context developer fragments и явно заменяет старые
runtime instructions. CollaborationMode не используется для этого: model
catalog может предпочесть встроенный preset и проигнорировать custom text.
Experimental API handshake нужен только для закреплённого additionalContext
и не расширяет реестр методов, tools или серверные grants. Файл
`/workspace/AGENTS.md` сохраняет точные
байты для локального чтения и provenance, но не доказывает доставку модели:
parent вне discovered project root может не читаться, а provider doc budget
может обрезать файл. Встроенная base Codex не заменяется; старое содержимое
rollout не становится текущими инструкциями. Дополнительный continuation
notice может содержать только exact opt-in ссылочную проекцию свежей базы;
полные main instructions/core pins сохраняются и доставляются отдельно,
исторические snapshots без marker материализуются неизменно.

Транспортный JSONL frame app-server имеет отдельный ограниченный бюджет8MiB:
полный terminal aggregate может быть больше квоты отдельного смыслового поля.
Это предел платформы, не обещание upstream максимума. Очередь8frames сохраняет
прежний предел64MiB queued raw bytes; scanner и единственный pending frame
ограничены отдельно. Это не верхняя граница RSS: transient decoder copies
имеют собственную зависимость от bounded frame. Semantic1MiB, final/published
limits, strict JSON/identity/authority checks и message count100000 остаются
неизменны. Более крупный кадр закрыто отклоняется, без усечения либо выдачи
непроверенного payload. Stop/full-queue сохраняет cancel/close/join.
Логи сообщают только закрытый stream_error subtype; public diagnostic не
приобретает сырых parser/reader ошибок. Retained rollout item не равен stdout
wire frame: его размер не доказывает конкретный rejecting guard.

| Файловый путь исполнения | Граница и результат |
| --- | --- |
| Уже материализованный источник | Точные текущие FILES pins и проверка оригинальных байтов; обязательный источник читается до EOF, без повторного remote чтения того же вложения |
| Отсутствующий локально результат другой роли | Собственный разрешённый каталог, полная пагинация и проверка происхождения; parent entry_ref не переиспользуется |
| Невалидная форма entry_ref | Закрытый локальный отказ до metadata RPC; FILE_INPUT_INVALID допускает только одно исправление аргументов по собственному каталогу, не угадывание ссылки |
| Валидный, но отсутствующий/недоступный tuple, отозванная lease либо audit failure | Обычный закрытый отказ без автоматического retry, другого транспорта или расширения grants |
| Cancel/delete/terminal/expiry и новая attempt | Прежние fences и owner-транзакции сохраняются; новые файлы, каталог и pins принадлежат свежему execution, исторические snapshots не переписываются |

Continuation после дочерней работы несёт в самом новом вводе результаты
из точных server-owned callback receipts: run/node, terminal state, безопасное
резюме и ссылки на artifacts. Для Workflow туда же входят ещё не
материализованные шаги закреплённой опубликованной версии. Отсутствующие
шаги без нового завершённого дочернего результата не создают continuation:
иначе пустое ожидание превращается в бесконечный цикл попыток. Resume
provider thread не считается доставкой обновлённого SessionContext;
результаты остаются недоверенными данными, не источником authority.
Прежний USER ввод сохраняется целиком либо полностью исключается вместе с
более старым контекстом при исчерпании JSON-encoded бюджета; обрезанный префикс
не выдаётся за исходное сообщение, JSON или завершённую typed-операцию.

Версия immutable исполняемой спецификации не совпадает с OCC-версией её
наблюдаемого lifecycle. Heartbeat, provisioning и health report могут менять
последнюю, сохраняя identity/digest desired specification. Владелец связывает
полный набор исполняемых зависимостей отдельным fingerprint и монотонной spec
version; изменение и последующий возврат зависимости создают новые refs,
чтобы прежний report не авторизовал новую attempt. Проверка полного runtime
digest у consumer сохраняется; исключать из неё version ради обхода churn
запрещено. Adoption текущего состояния не переписывает исторические snapshots.

Перед каждым новым turn, occurrence attempt и продолжением сервер заново
разрешает итоговую конфигурацию из точного набора активных grants и
авторитетных версий. Запрос не выбирает существующую revision как источник
полномочий.

Callback обычного сотрудника сохраняет каталог делегирования по текущей
`platform.run.delegate` и тем же project/tenant/target eligibility. Входящее
ребро `CONTINUES` само по себе не отзывает эту capability: следующий child
получает новое server-owned ребро от текущего узла и свежую revision.
Отзыв capability закрывает каталог и команду; опубликованный Workflow
по-прежнему предлагает только ещё не материализованные шаги своей версии.

Опубликованный Workflow предлагает только текущий серверный фронт: у каждого
`WAITING_FOR` predecessor exact root состояние должно быть `SUCCEEDED`.
`PLANNED`, `QUEUED`, `RUNNING`, ожидание Gate и любой terminal failure не
разрешают queue-ahead. Owner command после проверки lease/capability/relationship
повторно проверяет этот predicate до materialization, receipt, audit и child
effects; отказ использует прежний typed conflict без автоматического retry.
Каталог остаётся advisory, ordinary delegation не получает Workflow-ограничение,
а nested Workflow использует собственный root. Готовые parallel peers допустимы;
scheduler не обходит зависимости. Ранее материализованный заблокированный граф
этим preflight не исправляется и остаётся под штатным cancel/deadline lifecycle.

Исправление локально неверного входа делегирования не является повтором
исполняемой команды. Различимый typed отказ shape/recipient-step/task/input
возникает до owner command; ограниченная подсказка модели разрешается только
после принятого владельцем terminal FAILED activity receipt. Модель может
исправить вход один раз по текущему server-owned каталогу. Сервер не выбирает
пару за неё, не расширяет targets и не повторяет RPC. Принятый effect,
неизвестный outcome, transport/permission/stale/expiry либо отказ activity
projection сохраняют закрытый отказ без recoverable guidance. Текст ошибки
удалённого сервиса не может приобрести полномочия локального typed маркера.

Снимок неизменяемо закрепляет как минимум:

- session, role/agent, chat/room и привязку provider;
- prompt/profile, policy, playbook/trigger и применимые artifacts;
- только разрешённые точные привязки repository/workspace/integration/credential,
  а не объединение всего проекта;
- image, manifest, source и все component versions/digests;
- предшественника, неизменяемый дайджест входа и собственный дайджест проекции.

Отсутствующая, устаревшая, скрытая, неразрешённая или изменившаяся зависимость
закрыто останавливает создание. Ссылочное событие либо содержит полный
безопасный снимок, либо точные aggregate ID+version и имеет достижимый
защищённый путь чтения/повторного присоединения закреплённой версии для каждого
consumer. Этот путь включает producer/client operation profile, регистрацию
полномочий, generated client и readiness тем же рабочим RPC.

## Расписания и provider account pool

`Schedule` принимает только закрытый набор исполнимых целевых видов, например
точные Agent или Playbook, и закрепляет target version/digest, prompt/artifact,
session policy, room/delivery, maximum duration, overlap/coalesce/misfire,
retry/backoff/dead-letter. `FORBID`, `SKIP`, `QUEUE` и coalesce имеют разные
авторитетные состояния и receipts; скрытое решение планировщика запрещено.

Привязка provider выбирается только из точного role/session grant после
проверки активного состояния, возможностей модели, свежести наблюдения,
usage/limit и revision policy. Поддерживаемые режимы:

- ручное переопределение — проверенный выбор из разрешённого множества;
- `least_used` — overflow-safe сравнение рациональных utilization/limit;
- `weighted` — математически корректный детерминированный алгоритм по
  стабильному снимку/cursor.

Исчерпанные, устаревшие, недопустимые кандидаты и кандидаты с нулевым весом
исключаются до выбора. Одинаковые неизменяемые входы дают воспроизводимый
результат; суммы и перекрёстное умножение имеют доказанные границы либо
используют арифметику с защитой от переполнения.

## Происхождение конфигурации и поиска

У конфигурации, которой могут управлять UI и Git, сервер хранит
`managed_by=ui|git`, идентичность source, неизменяемые revision/commit и
дайджест проекции. Изменение принадлежащего Git объекта через UI закрыто
отклоняется до явной `detach|copy`; Git reconcile изменяет только объект с
совпадающими source и revision и оставляет drift/readback. Клиент не может
изменить `managed_by` обычным update.

Полный SHA коммита в ссылке источника GitHub или GitLab закрепляет выбранную
версию файла. Gateway сверяет коммит из первого ответа провайдера с выбранным
SHA до чтения дерева или файла. Владелец повторяет проверку по неизменяемому
снимку работы до принятия ревизии. Для имени ветки или тега применяются обычные
проверки текущего коммита и ancestry. Историческая точная квитанция остаётся
читаемой при повторе той же команды.

Поиск, FTS, vector и иные проекции не создают полномочий. Происхождение
запроса, revision модели/policy, версия исходного агрегата, content digest и
дайджест проекции принадлежат серверу. Устаревший или несовпадающий vector не
участвует в ранжировании; авторитетный PostgreSQL fallback и tenant/owner
eligibility применяются к каждому результату. Delete/terminal без события
имеет tombstone/audit/read path.

## Проверка полноты реализации

Developer до review прикладывает:

1. список защищённых видов и специализированных RPC;
2. граф выполнения и матрицу всех переходов выше;
3. набор authority/grant и источники owner/delegation;
4. границу транзакции, ограждение с одним победителем и область idempotency;
5. terminal event либо точный путь read/tombstone;
6. материализацию producer/client/consumer/profile/readiness/deploy;
7. ручные negative scenarios для чужого owner, stale attempt, replay,
   межсессионного дочернего процесса, expiry и частично материализованного
   графа.

Product reviewer проверяет различимость состояний, достижимость обычного и
операторского жизненного цикла, семантику доставки и соответствие каждого
исхода утверждённому продукту. Security проверяет назначаемые сервером
полномочия, tenant/owner изоляцию, привязку grant, replay/idempotency и отзыв
полномочий на каждом terminal path. Architecture reviewer проходит граф
инициатор→владелец состояния→consumer, все переходы, системные аналоги и полный
контур развёртывания.

Ответ автора и статус `resolved` не являются доказательством. Проверяется
новый точный SHA, исходный путь отказа и все аналогичные команды/виды/профили.

В `Web-first baseline` production-дефект виден из статического достижимого пути
и остаётся замечанием без проверки в живом окружении. Применимые unit,
component, contract, render и lifecycle suites выполняются по `GOV-DOC-003`.
Отсутствие отдельного разрешения на disposable/live среду фиксируется как
`NOT RUN` и не ослабляет найденный дефект.

Связанные документы: `AGENT-DOC-001`, `GO-DOC-001`, `GO-DOC-002`,
`GO-DOC-004`, `GO-DOC-005`, `GUIDE-DOC-003`, `GUIDE-DOC-004`,
`INFRA-DOC-001`.

Задержка проекции exact credential не равна отклонению credential провайдером.
Только специализированный owner READ/NONE health-test может передать закрытый
код ожидания проекции. Owner повторяет его с прежним immutable snapshot,
новой fenced attempt и bounded бюджетом; current package/credential/config,
enabled и workload route проверяются снова. Обычный invocation, WRITE,
auth rejection, digest mismatch и произвольная сетевая ошибка нового retry
не получают. Исчерпание ожидания проекции означает недоступность, не доказанную
невалидность credential; authoritative read path — ledger test/connection.

При сравнении delivery precondition с общим OCC агрегата служебный HEALTH или
изменение отдельного grant не должны молча становиться отзывом неизменённой
конфигурации. Исключение оформляется закрытым набором typed transitions и
owner-transaction append-only receipt exact previous/current version. Исходный
immutable snapshot/version не переписывается, прежний неизвестный drift не
усыновляется, а real revoke/config/credential transitions сохраняют отказ.
Все readers нового receipt вводятся до writers либо в явном maintenance окне;
старый reader rollback после активации не считается совместимым. Для mailbox
точная карта и recovery находятся в `OPS-EMAIL-1037`.

Неизвестный исход внешнего Put не равен отсутствию объекта при одном HEAD404.
Если владелец разрешает отказаться от результата, это отдельное аудируемое
решение по точному снимку, а не подтверждение физической очистки. Прежний
результат нельзя повторно присвоить, принять либо загрузить вторым Put.
Минимальная техническая обязанность с точной identity хранилища, ключом,
хешем, размером и поколением переживает удаление родительского проекта.
Положительная версия/ETag фиксируется до Delete; только отсутствие этой
точной версии после удаления даёт подтверждённый исход. Неизвестный HEAD404
оставляет наблюдение без TTL удаления descriptor. Сбой либо истечение lease
ограничивает попытки и требует нового решения после исчерпания бюджета.
Пример полного пути — `OPS-PROJECT-PURGE-1816`; его recovery read остаётся
доступен владельцу по surviving receipt после удаления проекта.

Защита назначаемых сервером authority/receipt полей охватывает и INSERT, и
UPDATE. Проверка только перехода UPDATE не закрывает прямое создание сразу
терминального либо подтверждённого объекта. Начальный INSERT допускает лишь
каноническое исходное состояние; полномочия и решения возникают исключительно
через специализированную команду владельца состояния.

## Запись в память помощника проекта ([#2514](https://github.com/codex-k8s/kodex/issues/2514))

`CREATE_PROJECT_ASSISTANT_MEMORY_NOTE` — единственная операция в плане для записи
короткой заметки в память текущего помощника проекта. В действующей PROJECT
сессии `get_configuration_catalog` показывает схему с точной целью, а
`propose_configuration_plan` вызывает существующий `RuntimeWorkService.ProposeAssistantPlan`
с проверенными lease, fence и поколением. Control Plane получает пользователя,
проект и помощника из сохранённого разговора. Поля `agentRef`, `noteTitle`,
`note` и `retentionUntil` не назначают полномочий. Цель должна совпасть с
помощником этой сессии, а срок задаётся абсолютной датой RFC 3339.

| Переход | Проверка и результат | Событие или авторитетное чтение |
| --- | --- | --- |
| Предложение | Точная PROJECT lease, активный проект, свой помощник и `agent.manage`. Владелец фиксирует версию сотрудника и записывает `DRAFT` | Событие плана и чтение только владельцем разговора. Записи памяти ещё нет |
| Просмотр и проверка | Интерфейс показывает текст, срок и доступ к памяти. `ValidateAssistantPlan` сверяет версию плана и цели, полномочия и срок | `VALID` либо `INVALID` для точной редакции. Изменение текста требует нового предложения |
| Подтверждение | `ApplyAssistantPlan` с ожидаемой версией, точной подтверждённой редакцией и ключом идемпотентности. Штатные `CreateMemoryRecord` и `BindAgentMemoryRecord` выполняются с повторной авторизацией. Привязка использует новую точную ревизию и ожидаемую версию сотрудника | В одной транзакции создаются запись, привязка, аудит и квитанция плана. `AGENT_CHANGED` для привязки и штатное событие плана передают метаданные |
| Потеря ответа, конфликт или отзыв | Повтор по прежнему ключу возвращает прежнюю квитанцию после авторизации. Устаревший сотрудник или сбой привязки откатывает запись и события. Отказ от плана не запускает исполнение | События записи не повторяются. При конфликте сохранённый результат читается через квитанцию плана |
| Следующий ход | Свежая `RuntimeRevision` выбирает активную привязку через действующую политику `agent.view`, проверяет срок и точную ревизию | Чтение существующего runtime context. Новая запись не меняет уже выданный снимок |
| Архивирование, истечение срока или удаление записи | Действующие команды памяти и проверки runtime исключают недоступную ревизию из новых снимков | История согласования отдельно сохраняет точный текст утверждавшегося предложения |

Заметку видят пользователи с правом просмотра этого помощника. Она подходит
для знаний проекта с такой областью видимости. Предложение остаётся частью
истории разговора владельца и живёт по её правилам хранения. Системный
помощник не имеет собственного проекта для такой привязки. Обычный сотрудник
не получает доступ к инструменту конфигурационных планов.

Добавление вида операции в Proto и OpenAPI использует прежние RPC. Перед
выкладкой runtime-controller с новой схемой обновляются gateway, PWA и Control
Plane. Компонентный тест `TestProjectAssistantMemoryNoteComponent` использует
одноразовый PostgreSQL.

## Настройка модели обычного сотрудника через проектного помощника ([#1841](https://github.com/codex-k8s/kodex/issues/1841))

`PREPARE_AGENT_RUNTIME_CONFIGURATION` — специализированная операция плана.
Она не меняет профиль сотрудника через `UPDATE_AGENT` и не расширяет
`PREPARE_ASSISTANT_RUNTIME_CONFIGURATION`: у двух команд общий внутренний
примитив публикации, но разные закрытые resolver цели.

Карта контракта: запрос пользователя в PROJECT-диалоге → текущий runtime tool
`propose_assistant_plan` → `RuntimeWorkService.ProposeAssistantPlan` с exact
lease/fence/generation → CP выводит actor/tenant/project из owner-состояния →
ordinary-agent resolver + `agent.manage` → owner-план DRAFT с before/after,
версией агента, runtime-profile revision и account catalog/model pins → UI
редактирует только желаемые model/profile/effort/search/account policy → owner
`validateAssistantPlan` и `applyAssistantPlan` с `If-Match`/idempotency → одна
транзакция CP сохраняет runtime policy/configuration, опубликованный overlay,
receipt и audit. На каждую применённую операцию возникает ровно одно
`AGENT_CHANGED` сотрудника, на переход плана — одно
`SYSTEM_ASSISTANT_CHANGED`, с проверенным owner actor и в той же транзакции.
UI читает план, receipt и актуальную конфигурацию. Следующий turn получает новую immutable
RuntimeRevision штатным materialization путём; активный turn остаётся прежним.
Runtime-controller не получает права самостоятельно применять план.

| Переход | Проверка и результат | Событие / авторитетное чтение |
| --- | --- | --- |
| Подготовка | Действующая PROJECT lease, active exact project, обычная цель без assistant profile, `agent.manage`; новые сотрудники адресуются только реальным ref после CREATE_AGENT | DRAFT плана; штатное событие плана, чтение плана |
| Безопасный READ | Fresh lease + `agent.view`, exact project; только allowlist metadata и pins, без TOML/ENV/credentials | События нет; `AGENT_RUNTIME_CONFIGURATION` |
| Редактирование DRAFT | Owner/target/version/pins неизменяемы; желаемые поля заново валидируются; drift не усыновляется | Новая revision DRAFT; штатное событие плана |
| Validate | Owner access, eligibility, profile/account/model/overlay pins и отсутствие чужого draft проверяются заново | VALID либо проблемы; чтение плана |
| Apply | Повторная авторизация до OCC/receipt, точный snapshot; runtime и overlay атомарны | APPLIED + exact receipt и `AGENT_CHANGED`, либо STALE/CONFLICT; штатное событие плана |
| Потерянный ACK / replay | Прежний idempotency key, текущая owner boundary; прежний receipt без повторных эффектов | События повторно нет; чтение receipt |
| STALE refresh | Явное owner-редактирование создаёт новую revision с новым before/pins; смешанная owner identity отклоняется | DRAFT новой revision; чтение плана |
| Отзыв доступа / archive / чужой проект | Закрытый отказ до изменения runtime; assistant targets всегда исключены | События конфигурации нет; авторитетный read по текущим правам |
| Чужой overlay draft / частичная ошибка | Не перезаписывать draft; rollback всех runtime/overlay эффектов общей транзакции | Публикации нет; чтение плана и текущей конфигурации |
| Отказ от предложения / удаление проекта | До Apply публикаций нет; существующий lifecycle проекта, без отдельной cancel-task/lease/grant этой операции | События конфигурации нет; штатное событие удаления проекта и чтение владельца |
| Retry / следующий turn | Новый runtime snapshot штатного turn; конфигурация не запускает run и не создаёт grant | Штатные события turn; version-pinned RuntimeRevision |

Proto enum, OpenAPI enum, runtime schema, CP command registry и UI editor
изменяются вместе. Порядок обновления: **runtime-controller → CP → API gateway
→ PWA**. Новый RC принимает ровно две закрытые формы безопасного чтения:
legacy `model_configuration` из 5 полей и v2 из 14 полей. У каждой формы
проверяется весь известный состав; смешанные, неполные v2 и неизвестные поля
отклоняются. Legacy READ возвращается без синтеза отсутствующих policy/overlay
pins и не считается полной конфигурацией для планирования. Новая prepare-команда
всегда получает свежие pins от CP, независимо от прежнего read snapshot.

До обновления CP новый RC сохраняет прежний READ. После обновления CP доступны
v2 READ и новая операция; прежний CP закрыто отклоняет неизвестную операцию.
При rollback сначала возвращается прежний CP, затем RC; API/PWA откатываются
согласованно, чтобы новая операция не предлагалась старому CP. Схема PostgreSQL
не меняется. Опубликованные настройки восстанавливаются штатным owner-планом,
а не ручным SQL. Локальные component/unit проверки не являются live-приёмкой.


## Старые Evicted Pods с неизвестным execution tail

`Failed/Evicted` без container/init/ephemeral status не доказывает прекращение
writer. Readiness не исключает такие Pods только по phase. Отдельная metadata
recovery может удалить лишь exact owner-bound UID/RV после двух свежих полных
CRI/containerd snapshots всех закреплённых nodes, при отсутствии target UID и
неразрешённых tasks. Private full preimage и сами bounded proof metadata
сохраняются/fsync до каждого эффекта; один hash без исходного proof недостаточен.
UNKNOWN разрешается отдельным readback исходного journal, без нового намерения
или force. Scope, пример и матрица:
[Evicted metadata recovery](../operations/evicted-pod-metadata-recovery-2033.md).


## Восстановление сохранения принятого вывода Kubernetes

Это технический lifecycle существующей artifact task, а не повтор invocation.
Инициатор: исходный пользователь → Tool `capture_statuses` до первой revision →
`GET /api/v1/kubernetes-captures/{captureRef}` → CAG typed client →
`ManagedKubernetesCaptureService.GetManagedKubernetesCaptureStatus` → CP
разрешает capture через прежние stream/effect/child/plan/invocation/root и
проверяет original root actor, tenant/project и текущий `run.view`.
Публичный ответ не содержит task binding, fence, storage locator или bytes.

Явное восстановление → `POST .../{captureRef}/repair` с пустым body,
`If-Match` и idempotency → тот же owner resolver → дополнительный canonical
`artifact.upload` → прежняя capture task переходит из `WAITING_OWNER` в `READY`.
Новая попытка и её fence назначаются штатным artifact-retention claim. Полный
`attempt_count` и task generation монотонны; отдельный server-owned baseline
ограничивает новый цикл тремя техническими попытками. Repair не обнуляет
историю, не меняет immutable source, prepared-content intent или native graph.
Неизвестный результат прежнего PUT допускает только точный Head/Get readback,
не новый PUT. Исходный actor проверяется заново до возврата repair receipt. Из canonical
`requireAccessUntil` сохраняется earliest finite bound каждого required permission;
ожидание root/stream/capture/idempotency lock и COMMIT ACK не продлевает этот bound,
даже если к тому времени появился новый unbounded alternative. После блокирующих
чтений и перед COMMIT permission проверяется заново; после COMMIT истёкший bound
не выдаёт metadata/receipt. Для отказанного Refresh PWA удаляет cached view и
repair affordance, включая fallback из Tool props; следующий явный Get может
вернуть вид только после нового допуска.

| Переход | Условие и результат | Событие / авторитетное чтение |
| --- | --- | --- |
| Get / Tool discovery | Exact original root, tenant/project, current visibility; только safe metadata | События нет; Tool Get/List и capture Get |
| Repair | Original root + `run.view` + `artifact.upload` проверяются до OCC/idem; только retained current `WAITING_OWNER` без active attempt | Owner transaction: READY + новый repair generation + неизменяемый idem receipt и audit; доменного execution/turn event нет, capture Get |
| Same-key replay / потерянный ACK | Тот же actor/key/intent после fresh owner visibility; старый receipt, новый цикл не создаётся | Одно Get с исходным key; автоматического POST нет |
| Claim / renew | Прежний artifact-retention lifecycle, новая attempt/fence; native lease не продлевается | Capture Get; самостоятельного execution event нет |
| Retry exhaustion | Три попытки нового цикла; общий счётчик сохраняется | WAITING_OWNER, Tool/capture Get; без owner Gate и без turn continuation |
| Publication | Все прежние immutable version/hash, AV, provenance и adoption checks | Canonical artifact lifecycle и capture Get; не native SUCCESS |
| Stop / revoke execution | Execution закрывается прежним owner graph; принятый ACK-prefix не стирается и repair не открывает native transport | Прежний execution event/read path и capture/artifact history |
| Retention expiry / superseded source / чужой actor | Закрытый отказ, counters/source не меняются | Capture Get по текущим правам; repair event отсутствует |

Статус cleanup после исчерпания его отдельной квоты, полный purge/restore graph
и установочная проверка worker/authority остаются самостоятельными обязательными
частями unit; этот repair-путь не выдаёт их готовность из одного publication receipt.


## Repairable publication и cleanup prepared content

`WAITING_OWNER` у публикации не превращает её immutable one-PUT prepared intent
в мусор. Если повторная owner attempt использует тот же уникальный intent,
cleanup не удаляет и не маскирует его объект: новый PUT после unknown исхода
не разрешается, а `CLEANED` не является подходящим replay для публикации.
Prepared output освобождается после принятой публикации либо необратимых
`REJECTED`/`SUPERSEDED`, при закрытом writer и отсутствии active attempt.
Явное восстановление удаления меняет только cleanup cycle; общий счётчик,
точный object receipt, предыдущие fences и accepted stream facts сохраняются.

Проверки различают два сценария: восстановимая публикация сохраняет unknown
prepared и затем сверяет прежнюю версию без нового PUT; obsolete publication
освобождает только свой prepared object, не лишая successor accepted source.


### Необратимая попытка и отдельная custody сверки

Новая owner/lease generation после потерянного ACK не разрешает повторять
необратимое внешнее действие. До IO owner устойчиво связывает attempt с exact
immutable intent и версией объекта; ключ этой попытки не зависит от последующей
worker generation. Смена custody выдаёт только право на авторитетную сверку уже
допущенного действия. Ещё не начатые отдельные версии могут получить свои новые
bounded attempts прежнего намерения без сброса прежней истории.

Если SDK или adapter умеет retry, для такой attempt используется отдельный
закрытый режим того же клиента с одной request attempt; fallback на обычный
retrying метод запрещён. Обычные unrelated consumers сохраняют прежние retry
гарантии. Pending intent/receipt удерживается до terminal owner reconciliation,
а terminal readback сохраняет безопасную историю попыток после удаления locators.


Параллельный purge родительского проекта не является запасным путём повторного
внешнего Delete после UNKNOWN. Создание manual intent сериализуется project lock
раньше собственных idempotency/aggregate locks; Trash/Purge/automatic due под
exclusive project lock проверяет свежую pending custody. До terminal сверки
сохраняются прежний project lifecycle и доступный readback с закрытой причиной,
без выдачи owner abandonment либо нового effect. Другой явный typed intent
требует отдельного источника полномочий и не возникает автоматически из retry.

## Назначение роли участника проекта (#2584)

| Переход | Полномочия и состояние в control-plane | Итог и повтор |
| --- | --- | --- |
| Запуск и обновление установки | В транзакции bootstrap системный субъект создаёт отсутствующую системную роль PROJECT_MEMBER с одной версией для PROJECT и единственным ключом project.view | Без назначений и событий. Повторный запуск сохраняет прежние версии и привязки |
| Список ролей в форме привязки | HTTP → ListAccessRoles, субъект проверенной сессии с access.view в организации. Роли, сформированные для PROJECT_MEMBERSHIP, исключаются до применения ограничения страницы, в том числе при поиске | Чтение по курсору, без события. Существующее членство читается через ListAccessBindings |
| Создание и изменение привязки | HTTP → CreateAccessBinding или ChangeAccessBinding, access.manage в организации. Сервер проверяет принадлежность, текущую активную версию, отсутствие служебной привязки членства у любой версии, каждый ключ и область. Для PROJECT нужен точный проект. При изменении сохраняется субъект, версия привязки сверяется по If-Match | Владелец фиксирует привязку и одно MEMBERSHIP_CHANGED, повтор с тем же ключом идемпотентности не выдаёт права заново. Отказ без изменений и событий |
| Уточнение условий прежней версии | ChangeAccessBinding допускает ранее закреплённую версию активной роли только при том же субъекте, версии роли и области. Новое начало не может быть раньше прежнего, окончание не может быть позже. Удалять прежнюю границу или снимать requireOwner нельзя. Прочитанная версия привязки и версия в UPDATE совпадают с If-Match | Сужение и сохранение условий подчиняются обычной проверке полномочий, интервала и событий изменения. Для расширения условий или продления истёкшей выдачи требуется текущая версия роли. Отказ без изменений и событий |
| Отзыв | HTTP → RevokeAccessBinding, access.manage в организации, проверка принадлежности и If-Match. Служебным членством управляет отдельная команда. Отзыв обычной привязки доступен и при устаревшей версии роли | REVOKED и одно MEMBERSHIP_CHANGED в транзакции владельца. Повтор с тем же ключом не создаёт события |
| Обзор и восстановление соединения | Шлюз и открытые вкладки перечитывают доступ после события. GetOverview и чтение проекта проверяют действующее право пользователя по состоянию владельца | До выдачи и после отзыва проект не виден при отсутствии других разрешений. Создание новой версии роли не меняет ранее выданные привязки |
