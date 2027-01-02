---
id: GUIDE-DOC-003
title: Безопасность распределенных сервисов и служебного состояния
type: guide
status: approved
owner: architect
version: 1.7.103
updated: 2027-01-02
---

# Безопасность распределенных сервисов и служебного состояния

Если старый consumer игнорирует новые поля ответа допуска, presence deadline
в новом ответе недостаточно. Запрос явно объявляет закрытую поддерживаемую
версию контракта; отсутствие либо неизвестная версия отклоняются до расхода
одноразового admission. Новый consumer отдельно отклоняет ответ старого owner
без deadline. Проверка обеих смешанных версий предшествует projected-key read
и внешнему dispatch; это gate приложения, а не неподтверждённое правило broker.

Срок нового внешнего dispatch и срок приёмки результата уже допущенного эффекта
не смешиваются. Personal TOKEN admission получает конечный серверный deadline
из текущих разрешающих bindings исходного root actor и owner lease; успешный
поздний COMMIT ACK не выдаёт descriptor после этого срока. Consumer сохраняет
минимум исходного claim envelope и fresh admission deadline до native request.
Восстановление grant не продлевает ранее выданный envelope; повтор одноразового
admission не создаёт новый dispatch. Durable receipt/reconciliation сохраняет
прежний owner lease/fence/generation и не выдаёт новые credentials.
Карта и ограничения: [персональный TOKEN allowance](../operations/personal-token-allowance-2033.md).


При чтении защищённого результата срок текущего разрешения сохраняется до
фактической выдачи. Для allow-only engine среди уже действующих разрешающих
альтернатив выбирается поздний `ValidUntil`; действующая бессрочная альтернатива
означает отсутствие этого ограничения. Будущая привязка не продлевает текущий
допуск. Несколько обязательных permissions, lease, parent и runtime deadline
ограничивают выдачу своим минимумом. Wall timestamp преобразуется в monotonic
bound при evaluation; lock wait, storage GET, COMMIT acknowledgement и повторное
чтение не продлевают первоначальное окно. Финальная проверка выполняется после
блокирующих действий и COMMIT до передачи результата. Контур включает настоящее
истечение ACL при Connection wait либо задержанном подтверждении COMMIT, а не
только проверку просроченного запроса на входе. Матрицы: SSH048 и Kubernetes OUTPUT.

Тот же срок ограничивает выдачу pre-Start credit, а не только чтение результата.
Owner сохраняет минимум действующих обязательных permissions и execution lease
в immutable attempt до первого внешнего действия. Успешный COMMIT с поздним ACK
не выдаёт credit после этого срока; metadata read сохраняет UNREPORTED без
признака допуска. Новая действующая ACL alternative либо повторный Get не
продлевает прежнюю attempt. Позднее внешнее observation можно записать privately,
но atomic publication требует живого исходного deadline на финальном UPDATE.
Recovery, читающий исходную recipe, сохраняет также срок original-resource view
и повторно проверяет именно её owner/project eligibility перед использованием.

Для общей точки входа нескольких служб сверять список клиентов по всей
цепочке от сертификата в Deployment до проверки mTLS и допуска конкретного
метода. Проверять соединение с реальным серверным обработчиком TLS для каждой
поддерживаемой роли, неизвестного клиента и неоднозначного сертификата.
Добавление нового клиента не должно открывать методы соседней роли. Прямые
методы с отдельным протоколом авторизации требуют явного списка методов и
проверки клиента до входа в обработчик. Неизвестный метод отклоняется.

Проверка RPC admission использует настоящий producer registry соответствия
operation/permission → full method. Fixture, которая вручную повторяет строку
из handler, не доказывает достижимость установленного пути: обе копии могут
одинаково расходиться с профилем клиента. Positive test проходит registry →
interceptor → handler; соседний method и прежнее незарегистрированное имя
остаются отрицательными случаями. Исправление имени не добавляет alias либо
fallback к прежней authority. Матрица: [managed Kubernetes](../operations/managed-kubernetes-2145.md).

Предел архива проверяется до обработки расширений контейнерного формата.
Высокоуровневый tar decoder может прочитать весь PAX/GNU payload до выдачи
очередного member; проверка member.size после iteration не ограничивает эту
аллокацию. Для закрытого OCI layout сначала проверяются сырые512-byte headers,
допустимые типы, размеры и границы файла; extensions/sparse/links отклоняются
до высокоуровневого parser. Регрессия доказывает отказ до вызова decoder с
огромным объявленным размером, используя маленький файл без большой аллокации.
Отдельно ограничивается фактический поток записи archive, а не только его размер
после завершения export. Hash либо корректный manifest не отменяет эти бюджеты.

Независимая дополнительная policy закрепляет собственные file, revision и
digest. Ревизия основной policy не служит для неё значением по умолчанию:
обновление основного профиля не меняет полномочия или identity дополнительного.
Producer, render и consumer сверяют полный отдельный набор pins; проверка
обязательно использует разные ревизии основной и дополнительной policy,
а несовпадение любого выбранного pin закрывает соответствующий профиль.

Если readiness потребителя требует promotion снимка, а promotion требует
его readback, delivery запускает весь обязательный набор readers до ожидания
их готовности. Pending подтверждает только собственный intent, exact UID/spec
и действующую изоляцию; он не заменяет READY/CRI readback, promotion или
terminal authority receipt. Внешний Service сохраняется изолированным до
конечного допуска. Отдельный старт не является разрешением произвольных
background effects: свежий owner drain и штатные claim/Begin/approvals
сохраняются. Повторное исполнение не переписывает original source/image/DDL
и не выдаёт второй CAS после неоднозначного ответа без readback.
Последовательный запуск получает новый owner READ для каждого необходимого
writer после дорогого rejoin предыдущих readers. Operation, registry и snapshot
остаются прежними; обновление времени старого proof запрещено. Последняя
проверка изоляции и TTL перед CAS сохраняется: медленный read не продлевает
допуск и не разрешает истёкший effect. Уже подтверждённый собственный запуск
не повторяется ради обновления допуска.

Возврат внешнего Service после рутинной schema migration имеет собственный
terminal consumer и не переиспользует admission proof прежней authority
rotation. Неизменная authority подтверждается baseline до изоляции и свежим
owner READ после проверки migration/cohort; old watcher timeout не разрешает
переписать original journal. Обязательные registry members, actual backend,
owner operation, source/input/Job UID и новый API open receipt связываются явно.
Final gate сравнивает fresh API UID и полный spec с этим receipt: готовность
current workload относительно его же current template не назначает authority.
Новый readonly executor требует явного source compatibility и сохраняет
исходные images/locks/receipts. UNKNOWN после PATCH ACK loss разрешается через
readback, без автоматического повторения эффекта.

Squash merge не создаёт ancestry исходного executor. Исторический readonly
observer может использовать только отдельно выбранный канонический commit,
который действительно является ancestor нового executor и имеет полностью
тот же Git tree, что exact исходный source. Оба pins сохраняются в новом
plan и проверяются перед fresh owner READ; старые receipts не меняются.
Совпадение отдельных файлов, имя PR или похожий commit message не заменяют
такое доказательство. Расширение одного закрытого observer не разрешает
обход source-проверок других effect либо rotation paths.

При проверке ротации число всех получателей delivery и обязательный startup
набор — разные величины. Обязательные `(workload, role, generation)` выводятся
из exact pinned registry; owner проверяет membership, consumer связывает его
count и digest с тем же registry. Дополнительные receipts от optional jobs не
меняют обязательный набор и не заменяют отсутствующий required reader.
Timeout наблюдающего Job не отменяет продолжающуюся owner operation: свежий
status связывается с исходным operation ID без повторной ротации.
Исправленный restore executor допускается только явно указанным exact ancestor,
закреплённым в новом плане. Исходные rotation/status plans и image pins не меняются.
План восстановления и свежее подтверждение — разные записи. Перед effect новый
status Job может подтвердить тот же operation/policy/snapshot/registry/target и
required набор; меняются только observedAt, provenance status Job и фактический
count optional receipts. Исходный proof остаётся в плане, новый — в fsync audit
до INTENT. Окно свежести30s проверяется у нового proof непосредственно
перед effect; подготовка плана не продлевает срок старого readback.

Transport сохраняет исходные bytes структурированного stdout до строгого
декодирования. Общий `trim()` недопустим для TSV/JSONPath inventory: завершающий
разделитель может означать обязательное пустое поле. Нормализация whitespace
выполняется отдельно только для объявленных scalar responses. Повреждённая
строка по-прежнему отклоняется; восстановление разделителей парсером запрещено.
Проверка проходит настоящий command adapter, а не только mock готового объекта.

Профиль мониторинга отдельной установки ограничивает не только target selectors,
но и operator watch scope, RBAC и sidecar discovery. Пустой namespace selector
и `searchNamespace: ALL` не допускаются для такого профиля. Dashboard reader
читает ConfigMaps только выбранных namespace и не получает доступ к Secrets.
Host collectors и kubelet reconciliation требуют отдельного cluster-wide допуска.
Общие CRD не перезаписываются установщиком одного продукта; совместимость
проверяется до apply, а точные UID целевых namespace сверяются повторно.

Завершение model stream не доказывает завершение модельного шага. Native
`step-finish` допускает дальнейшее исполнение только с квалифицированной
причиной: обычный stop, tool calls либо length для штатной compaction.
Пустая, неизвестная, ошибочная или отфильтрованная причина закрыто останавливает
consumer при первом событии; общий deadline не заменяет эту границу и не
оправдывает повторные запросы после оборванного потока. Owner выполняет прежние
abort/process-group join/checkpoint, а не новый агентный цикл или replay эффектов.
Нормализованные upstream нулевые counters остаются UNKNOWN, а не доказательством
полного нулевого расхода. Матрица: [native failures](../operations/opencode-native-sessions-2108.md).

Frozen catalog фиксирует состав и pins, но не сохраняет отозванное право.
Discovery, в том числе пустые search/manifest, проверяет текущий purpose grant
до выдачи успешной страницы. Фильтрация отдельных записей не заменяет этот
допуск: иначе запрет превращается в ложный успешный пустой результат.
Проверка текущей строки grant согласуется с конкурентным изменением; terminal
журнал отказавшей попытки не является разрешением на чтение.
Матрица: [OpenCode file catalog](../operations/opencode-native-sessions-2108.md).

При смене образов на той же схеме completion receipt связывает весь
подготовленный Kubernetes render, включая RBAC и workloads. Capture
воспроизводит render из закреплённых входов. Проверка и apply читают один
private snapshot, а readback сверяет SHA256 фактически прочитанных байтов.
Квитанции старых bootstrap Jobs служат доказательством прежних эффектов.
Stock upgrade проверяет текущую пару registry/publisher вместе с маркерами
ротации до первой записи. Его apply и immutable reconciliation исключают оба
ресурса из области записи. Изменения пары проходят собственный owner lifecycle.
Имя materializer Job закрепляется за source SHA, который задаёт область
promotion tags. Recipe digest связывает релиз, исполняемый spec и содержимое
immutable script ConfigMap. Повтор одного source присоединяется к точному
Job, а конфликт recipe и незавершённый прежний writer отклоняются до create.

При смене image policy runtime AppArmor-проекция и admission binding обновляются
вместе: точный immutable source, `nodeReadbackImage`, ABI, профиль и digest marker
должны совпадать у producer и admission. Отдельный перенос binding на image policy
при сохранённой runtime-проекции запрещён. Восстановление согласованности требует
проверки прежнего immutable source и полной проекции; неизвестный binding,
изменённый marker или ослабленный `Deny` закрыто отклоняются. Сначала создаётся
новая проекция, затем связываются admission и controller; до завершения rollout
новые исполнения остановлены. Профиль AppArmor при этом не меняется, прошлые
bootstrap effects не повторяются, итоговый render проходит общий preflight.
Последующее переключение default runner проверяет тот же контракт renderer
по фактическим source, projection, binding и controller из Kubernetes API.
Совпадение только имени binding или runner digest недостаточно; stale marker,
другая ABI, дополнительные поля проекции и неподтверждённый source закрыты.

Перенос runtime-проекции между policy использует отдельный явно выбранный режим
того же delivery-инструмента. Его immutable plan закрепляет kubeconfig/context,
namespace/source UID и PostgreSQL Pod/StatefulSet/backend identity. SQL fence
сохраняет запрет новых execution claims и workspace grants до положительного
join старого producer и согласованного возврата controller. Начальные schema pins
установки не переписываются после forward migration: отдельный выбранный набор
текущих версий проверяется непосредственно в БД и входит в identity операции.
Неизвестный исход stop/create требует readback прежнего журнала; новый render
или state directory не заменяет доказательство завершения прежнего перехода.

UID producer закрепляется по исходному inventory и передаётся во все stop/ready
проверки; свежий GET не назначает заменённый Deployment новым владельцем старой
lineage. Readback после CAS обязан сохранить UID preimage, а после create — UID
ответа API. При несовпадении approved inventory не обновляется и следующие
policy writes запрещены. Одинаковые имя, spec и Ready не доказывают continuity.

Свежий профиль с несколькими репликами signed worker использует grant v2 с
`metadata.uid` из Downward API. Общий v1 revision watermark не разделяет
экземпляры: ротация одной реплики может отклонять действующий credential другой.
Сначала обновляются все readers/schema, затем issuance; instance не заменяет
подпись, общий credential-generation floor, срок и per-instance replay guard.
Native init sidecar сохраняет своё место и порядок завершения. Матрица:
[гранты экземпляров](../operations/worker-grant-instances-2108.md).

Публичный registry hostname должен быть достижим отдельно из node runtime и
каждого Pod consumer. Host DNS/readback не доказывает маршрут внутри Pod.
При явном ingress profile Pod-level `hostAliases` связывает точный hostname с
проверенным Service UID/ClusterIP; TLS сохраняет публичный SNI и доверенную CA,
NetworkPolicy — exact namespace/Pod/port. Для promoted pull дополнительно
проверяется закрытый SNI passthrough к pull Service; source registry route не
подразумевает такой допуск. Рабочий build/pull проверяется теми же identities,
без global DNS override, wildcard egress или insecure fallback.

Чистая установка материализует namespace и точные параметры admission раньше
bindings и защищаемых ресурсов. Порядок YAML-документов не заменяет граф зависимостей:
`parameterNotFoundAction=Deny` сохраняется, отсутствие параметров не обходится
отключением policy. После частичного apply сначала восстанавливается недостающий
параметр из закреплённого render с проверкой ownership/preimage, затем продолжается
обычный защищённый путь. До этого workloads и их producers не запускаются.

При локальном разрешении TLS hostname через `hostAliases` адрес закрепляется
за проверенным Service UID/ClusterIP и ready EndpointSlice/Pod. Именованный
target port проверяется до числового container port; один DNS alias не доказывает
назначение. SNI/HTTP Host/проверка CA сохраняются, NetworkPolicy ограничивается
точными namespace/Pod selectors/port. Замена Service не наследует прежний допуск.

Установщики не передают credentials в argv ни локальных процессов, ни команд
внутри Pod. Для Keycloak 26.7.1 используются stdin и штатные
`KC_CLI_CLIENT_SECRET` / `KC_CLI_PASSWORD`; секретные поля клиентской конфигурации
поступают через JSON-файл с правами 0600 в отдельном каталоге 0700. Каждый вызов
удаляет собственные JSON и auth cache после завершения, включая ошибку команды;
фиксированный общий файл в `/tmp` и `exec`, обходящий cleanup trap, запрещены.
Секреты не передаются через `jq --arg` и не попадают в Kubernetes exec arguments.

Полная очистка установки ограничивается exact cluster/node/namespace UID и
доказанным графом принадлежности ресурсов. Namespace label или использование
Secret/PVC самим приложением не доказывает исключительное владение. Перед
удалением проверяются чужие consumers, дочерние UID, shared capabilities и
физические пути. Адресный DELETE несёт UID/resourceVersion preconditions;
потерянный ответ разрешается readback, replacement не наследует прежний допуск.
Отсутствие Pod в API не доказывает остановку writer: перед уничтожением тома
нужен положительный runtime join на точном узле. Недоступность узла не разрешает
force-delete или global prune. Исполняемый локальный путь и ограничения:
[чистая установка](../runbooks/fresh-install.md).
При согласованном уничтожении local-path данных недостаточно строкового префикса:
проверяются claim UID, canonical path, device/inode, exact node/container и
отсутствие вложенных mount points. Rejoin после частичного удаления сохраняет
тот же объект; новый inode не наследует разрешение. Общий недоступный webhook
не отключается ради cleanup: независимое завершение writers и освобождение
принадлежащего установке диска выполняются отдельно от зависимых API deletions.
Порядок очистки следует графу producers: Service предшествует Endpoint/EndpointSlice,
Ingress предшествует Certificate и Secret. Восстановленный контроллером объект с
новым UID требует свежего доказательства ownership; прежний DELETE intent не
разрешает удалить replacement. Namespace bootstrap сохраняется до удаления самого
namespace, чтобы не создавать бесконечную регенерацию default SA и root CA.

Authority proof revision принадлежит устойчивому server-owned allocator и не
конкурирует за одну строку с platform event sequence. Разделение storage не
меняет подпись, issuer/generation/tenant/method admission либо consumer replay
history. Отсутствующий counter и exhausted JS-safe range закрыты; runtime не
получает INSERT/DELETE/TRUNCATE для reseed. Forward migration сохраняет старый
watermark и запрещает legacy allocation, поэтому mixed-version restart и
возврат старого image не являются безопасным rollback. Порядок и проверяемые
границы: [#2062](../operations/authority-proof-counter-2062.md).

Закрытый fallback необязательной integration/mail projection не должен останавливать
остальные egress listeners из-за собственного default connection budget. Только
readiness-only policy может наследовать ёмкость общего бюджета до начала приёма
подключений. Она сохраняет запрет всех CONNECT и самостоятельную readiness; права
основной policy не наследуются. Несогласованные бюджеты исполняемых policies
отклоняются. Проверяется полный startup/drain с недоступными optional projections,
отрицательный CONNECT и отсутствие умножения глобальной ёмкости.

Опциональный bootstrap component image profile допускает адресный переход только
stateless egress, registry pull-authorizer, control-plane, secret-broker, runtime-controller
либо staff-control-center Deployment по exact source/digest с привязкой к исходному полному
release lock. Registry authority сохраняется; mutable tag, неизвестный predecessor,
произвольный workload и любые дополнительные resource/security deltas отклоняются.
Provenance фиксируется в Pod template annotations. Без явного профиля image delta
не допускается. Проверки пустого runtime, schema, завершённых bootstrap Jobs и
опубликованной authority history обязательны до и после продолжения. Этот механизм
не объявляет новый полный release квалифицированным и не разрешает schema rollback.

Набор component profiles ограничен шестью явно зарегистрированными целями;
child profile сохраняет собственный canonical JSON SHA и прежнюю provenance при
добавлении второй цели. У authorizer меняется только его image и явно проверенный
runtime env; registry/guard containers, credentials и transport остаются прежними.
Runtime совпадает с base lock: единственный OpenCode поставляется в каноническом
`kodex/agent-runner`; отдельный optional engine repository не допускается.
BuildKit base и installer/node readers используют exact promoted digest;
остальные identities не расширяются. Неизвестный runtime, конфликт env/valueFrom, повтор
компонента, другой registry и дополнительные resource/security deltas закрыты.
У control-plane и secret-broker дополнительно обязательны неизменные schema heads исходного lock;
меняется только основной container image/provenance, без migrations и sidecars.
У PWA допускается только единственный container staff-control-center: нет изменений
API-контрактов, runtime, credentials, ServiceAccount либо других ресурсов. Отсутствие
optional cursor в HTTP-странице означает конец списка; отсутствие обязательного
items остаётся ошибкой формы, null/нестроковый либо слишком длинный cursor отклоняется.

Проверка настроенного provider definition и поддержанного способа авторизации
предшествует чтению credential из secret backend. Валидный task digest и точный
Secret descriptor не разрешают чтение для чужого либо снятого runtime route.
Отсутствующий definition не получает неявного default или fallback каталога.

Gateway model catalog сначала пересекает typed remote IDs с exact deployment
allowlist. Невыбранные aliases не возвращаются, не используются как endpoint/model
inputs и не меняют доступность выбранной модели. Matching IDs проходят прежнюю
validation; повтор approved ID отклоняет observation. Полный response без
`has_more`, body/record/deadline limits, TLS/credential affinity и отсутствие
redirect/fallback обязательны. Доступность в `/models` не подтверждает turn/tool
compatibility; reasoning/default/token capabilities из неё не выдумываются.

Обычный service-v1 получает generation из включённой server-owned регистрации с
нижним пределом уже принятых signed grants. Историческое имя таблицы
`trusted_workload_generations` не переключает RPC transport: mTLS/SPIFFE/method
admission и explicit trusted-cluster сохраняют собственные границы. Отсутствующая
регистрация не заменяется default1 либо watermark. Signed acceptance проверяет
enabled/registered floor до продвижения собственной истории. Новые SQL-команды
после committed disable закрыты; уже начавшаяся операция не обещает отмены
задним числом. Проверки подписи, времени, instance/replay и пользовательских
прав сохраняются. Контракт: [cold service generation](../operations/service-generation-cold-start-2017.md).

Завершённые bootstrap Jobs могут исчезнуть по Kubernetes TTL. Portable installer
сохраняет private operator-owned completion receipt с cluster/namespace UID,
точными Job UID/spec fingerprints и observed seals до долгих следующих фаз.
Continuation/readback могут принять отсутствие лишь пяти уже завершённых bootstrap
Jobs при явно закреплённом receipt. Live schema/history/fence проверки сохраняются;
другой UID, active/Failed либо новый Job spec закрыто отклоняются. Receipt не даёт
права повторить migration/bootstrap effect. Исторический импорт требует сохранённого
успешного preflight, preimage/namespace identities, source/archive pins и отдельного
opt-in reconciled origin. Доверенный install operator отвечает за происхождение
исторического evidence; неподтверждённый completion остаётся блокером.

Замена immutable images при неизменной схеме использует отдельный явный
same-schema contract: он сохраняет все пять прежних bootstrap effects,
проверяет original cluster/namespace, fingerprints и native catalog, но не
создаёт новую миграцию. Новый origin не заменяет forward receipt; закрытые
режимы и порядок описаны в [#2067](../operations/image-only-upgrade-2067.md).

Полная замена SQL eligibility-функции при развитии policy обязана сохранять
все действующие owner, immutable revision и workflow frontier ограничения.
Проверяется фактическая цепочка миграций, включая SYSTEM/PROJECT и
SERVER_DAG consumers; успех отдельной миграции либо ослабление только scan state
этого не доказывает. Metadata verifier должен отвергать прежнее тело функции
после смены обязательной boundary. Ordinary file admission не расширяет допуск
skills, executable bundles и структурированных workflow evidence.

## Bootstrap consumers и опциональная observability

Глобальная активация initial authority snapshot не может предшествовать запуску
issuer/readback каждого обязательного startup consumer. Readiness прикладного
контейнера, image materialization и builder dependencies остаются самостоятельными
gates; порядок установщика не должен создавать цикл между ними и активацией ключей.
Пустая начальная проекция конфигурации создаётся только при отсутствии объекта,
проверяет авторитетного владельца и не затирает опубликованное поколение.

Отключение SDK observability независимо от security profile и охватывает native
sidecars и будущие managed Jobs. Разрешение такого env в admission выводится из
параметров владельца, а не из label создаваемого Job. Immutable wrapper штатного
renderer меняет только этот env; остальные executable и authority проверки
сохраняются. Profile repair допускает лишь exact публичное преобразование
закреплённого predecessor, UID/resourceVersion CAS, preimage и полный readback.
Известный либо неизвестный эффект существующего Job не разрешает его пересоздать.
Добавление нового long-running workload применяет тот же canonical renderer,
включая native sidecars; raw kustomize не заменяет environment transform.
Явный режим сверяется с UID/image-bound runtime projection действующего publisher.
Восстановление уже запущенного receiver сохраняет original creator/schema/authority
receipts и отдельный immutable repair plan. Оно требует полного stop/join перед
сменой template, exact UID/spec/RV CAS и свежего owner proof перед каждым effect.
Неизвестный ACK разрешает лишь проверку принятого состояния; повреждённый успешный
ACK закрывает дальнейшие effects. Все последующие resume/inspect и backup consumers
обязаны передать тот же repair pin и проверить завершённый effective spec.
Профиль, порядок и recovery описаны в [portable install](../runbooks/portable-install.md).

Nested BuildKit профиль отделён от agent runtime и не отключает user namespace.
Явные namespace capabilities вместо privileged допустимы только для точного
доверенного build daemon с pinned image; custom context закрывается. Отсутствие
sandbox error не доказывает build/push или image admission. Default не меняется,
host namespaces и `noProcessSandbox` не являются fallback.

## Отдельные полномочия PR и переход Ready

Права обычного Issue не расширяются на pull request при добавлении совместной
работы: отдельный PR grant проверяет тип выбранного объекта и принадлежность
комментария exact PR в выданном репозитории. Общий provider endpoint не является
основанием объединять полномочия. Новая возможность не появляется в старых
неизменяемых packages; их snapshots, политики и catalog admission сохраняются.

Переход Draft→Ready не является одобрением или слиянием. Node ID разрешает
адаптер из авторитетного repository/PR read, payload не выбирает GraphQL либо
node. При отсутствии provider head CAS обязательны exact head до и после
единственного изменения; drift сохраняет UNKNOWN и не допускает результат
workflow. Потерянный ответ восстанавливается только чтением. Уже наблюдённый
Ready не требует повторной мутации и не выдаётся за проверку качества кода.
См. [операционный контракт #1967](../operations/github-autonomous-pdlc-1967.md).

Новая policy проходит весь путь эффекта: exact каталог и frozen grant,
invocation CHECK/trigger, worker selection, adapter и durable completion.
Успешная запись `READY` не доказывает возможность worker claim. Во всех слоях
сохраняются один закрытый набор операций, exact authority pins и отдельные
Human Gate для merge/deploy. Неподдержанная exact версия остаётся
`PACKAGE_UNAVAILABLE`; специальное ограничение получателя не скрывает причину
и не выдаёт executable fallback.

## Ожидаемые политики из полного desired render

После изменения базовой egress policy renderer связывает один проверенный digest
с gateway и всеми publisher consumers владельца состояния. В частности,
`CONTROL_PLANE_EMAIL_GATEWAY_POLICY_DIGEST` управляет публикацией и почтовых,
и интеграционных проекций; он обязан совпадать с
`EGRESS_GATEWAY_EXPECTED_POLICY_DIGEST` после добавления model-provider routes.
Проверка полного render охватывает оба consumer, а live readback — фактически
обслуживаемые Deployment и immutable policy. Исправление ожидаемого digest
не переписывает текущие поколения проекций и не отключает проверку источника.

При сверке NetworkPolicy ожидаемое состояние строится из полного repo-owned
kustomization deployable, включая components и patches. Чтение только сырых
YAML-файлов базы теряет унаследованные ограничения и даёт неверное сравнение.
Expected не выводится из фактически проверяемого render. Каждая ожидаемая policy
сопоставляется с одним ресурсом по kind, namespace и name; затем проверяется
полный spec с точными destinations и ports. Лишняя, удалённая или перенесённая
в другой namespace запись не принимается как допустимое расширение.
Ошибка компиляции любой базы или пустой обязательный набор expected закрывают
всю проверку, включая середину stream из нескольких баз. Отрицательные cases отдельно затрагивают component-owned
поля и отказ получения expected; успешное сравнение остальных ресурсов не
заменяет эту границу. Правило относится к проверке desired state и не доказывает
фактическую доступность маршрута либо применение policy в кластере.

## Адресный repair служебной PostgreSQL identity

UID Pod и containerID не доказывают PostgreSQL backend, к которому обращается
клиент внутри контейнера. Служебный preimage закрепляет явные kubeconfig,
context и cluster/namespace UID, затем точный socket либо TLS endpoint,
port, database и user. Унаследованные `PGHOST`, `PGSERVICE`, client rc и другие
настройки не могут перенаправить операцию. До и после копирования проверяются
system identifier и database OID вместе с неизменной identity процесса;
64-битный identifier передаётся десятичной строкой без округления через Number.
Проверка оглавления dump не доказывает успешный restore или общий snapshot с S3.

Backup reader и runtime имеют разные полномочия. Совместимость с backup
не разрешает скрывать произвольный ACL при проверке схемы: до inverse projection
проверяются точная зарегистрированная роль, её атрибуты, SELECT без grant option,
grantor, column ACL и schema-scoped defaults. Неизвестная роль, DML либо EXECUTE
не становятся допустимыми из-за существования backup. Временное снятие SELECT
допустимо только в отдельном maintenance-профиле с остановленным owner,
отсутствующими backup consumers и ограниченным восстановлением прав. Успешная
migration Job проходит полный pinned postcondition перед resume; неизвестный
commit не даёт права повторить DDL. См. `OPS-DOC-WORKSPACE-BACKUP-1966`.

Ошибка аутентификации одного workload не разрешает общую ротацию ролей.
Оператор закрепляет exact cluster/namespace/workload и revision источника,
проверяет отсутствие активных consumers затрагиваемого credential и применяет
закрытый target-only режим. Пароль и канонические grants других ролей не
меняются. Необходимые реквизиты получают только bounded операторский workload
через отдельную immutable проекцию, без выдачи модели или записи значений
в план/журнал. INTENT предшествует первому эффекту; неизвестный исход требует
readback, а не нового запуска. Успех подтверждает реальная аутентификация
назначенной identity через тот же exact TLS/SNI/CA путь и чтение каждого
заявленного источника. Наличие SCRAM verifier или успешная admin session
не заменяют эту проверку. Конкретный оператор backup reader описан в
`OPS-DOC-BACKUP-READER-1887`.

Проекция файлового credential повторяет преобразование штатного producer/consumer:
завершающий LF файла `openssl rand -hex` не является частью PostgreSQL password.
Нормализация выполняется только в этом типизированном поле, как в native deploy;
общий Secret decoder и ключи иных интеграций сохраняют исходные bytes. Ошибка
аутентификации сама по себе не доказывает необходимость ротации роли: сначала
проверяются формат и равенство проекции штатному пути, без вывода значений.

Создание Pod и наличие декларации NetworkPolicy не доказывают готовности
фактического канала. Перед одноразовыми restore effects применяется bounded
read-only startup barrier через тот же exact target/TLS/auth путь. Повторять
ради готовности можно только проверку соединения; write, restore, cleanup и
неизвестный внешний эффект повтором такой проверки не разрешаются.

## Прототипный профиль trusted-cluster

Решение владельца от 2026-09-16 (#1728, приёмка #1031) вводит явный профиль
`trusted-cluster`: разрешённые workload доверены, кластер является доверенной
DMZ. Для этого профиля внутренний RPC использует обычный gRPC/HTTP без mTLS,
issuer/verifier sidecar, подписи каждого запроса, authority socket и
publisher/restore/rotation readiness. Это отдельный профиль, а не автоматический
fallback при ошибке защищённого транспорта. Сохранённая реализация ниже
применяется к защищённому профилю и не удаляется этим переходом.

Оба участника выбирают профиль конфигурацией. Заголовок запроса не переключает
защищённый сервер. Caller в trusted metadata — утверждение доверенного сервиса,
не подтверждённая сертификатом identity; permission и тип actor берутся только
из закрытого target-owned реестра. Unknown/duplicate/mixed profile закрыто
отклоняются. Компрометация разрешённого workload выходит за пределы этой
прототипной модели; post-MVP план восстановления защиты — #1729.

Обязательные границы, которые профиль НЕ отменяет:

- HTTPS browser ingress, OIDC/session, CSRF/Origin и ограничения upload;
- authoritative actor/org/project, resource ownership и точные capabilities;
- доменные lease/claim/attempt, idempotency/OCC, cancel/retry/terminal и audit;
- deny-by-default и точные пары ingress+egress NetworkPolicy, namespaces и
  минимальные ServiceAccount/RBAC; внутренние Service только ClusterIP;
- TLS с hostname verification к внешним провайдерам и защита secret values.

Каждый рабочий сервис самостоятельно разрешает exact DNS egress к
`kube-system/kube-dns` по UDP/TCP53, если его рабочий путь использует имена
Service. Такое правило не должно зависеть от issuer sidecar label: в
`trusted-cluster` sidecar отсутствует, но DNS нужен тому же domain consumer.
То же правило проверяется для одноразового archive worker в `kodex-runtime`: DNS
его controller в `kodex-system` не разрешает DNS дочернему Pod. Проверяется
полный render worker selector → kube-dns → exact S3 ingress/egress и TLS CA.
Readiness фонового controller подтверждает фактический owner RPC, а не только
доступность Kubernetes API; отказ claim закрывает readiness до успешного цикла.

Карта транспортного перехода (доменные события и переходы не меняются):

| Инициатор                                | Источник полномочий и путь                                                                                         | Владелец и результат                                                                                                                        |
| ---------------------------------------- | ------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------- |
| Browser navigation/project API           | HTTPS gateway → проверенная OIDC session → внутренний RPC с пользовательским credential; projectRef только locator | CP повторно проверяет credential, разрешает tenant/project и permission; query либо прежняя owner-транзакция с OCC/idempotency/audit/outbox |
| Browser WebSocket                        | Проверенная session и одноразовый ticket → gateway → тот же CP authorization                                       | Прежние cursor/rejoin и разрешённая realtime projection; транспорт не выдаёт дополнительных прав                                            |
| Служебный worker                         | Разрешённая NetworkPolicy пара и exact caller/method → owner-resolved служебный principal                          | CP проверяет текущие claim/lease/attempt; прежние атомарные complete/cancel/retry/expiry и события                                          |
| Runtime/task или внешний provider effect | Отдельное server-owned делегирование с exact session/turn/attempt/input                                            | Не понижается до SERVICE_OWNER_RESOLVED; нужны прежние доменные grant/revoke/receipt проверки                                               |

Для служебного principal `trusted-cluster` читает server-owned PostgreSQL-реестр
`trusted_workload_generations`, а не создаёт фиктивный подписанный worker grant.
Forward migration регистрирует закрытый набор workload; runtime имеет только
SELECT. Reader не понижает ранее сохранённый generation floor защищённого
профиля, отклоняет неизвестный/отключённый workload и переживает замену Pod.
Возврат отключённой регистрации требует большего поколения. Этот реестр не
выдаёт task grant и не заменяет проверки session/turn/attempt и владения.

Runtime credential projection в этом профиле не имитирует подписанный proof.
Её сквозной контракт (#1728) имеет следующие отдельные переходы:

| Переход                              | Полномочия и проверка                                                                                                                                  | Результат и авторитетное чтение                                                                                                                                                                            |
| ------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Materialize runtime/system assistant | Runtime controller → разрешённый exact RPC secret-broker → owner RPC CP; broker передаёт только profile/caller/method и точную execution lease с fence | CP в одном repeatable-read snapshot назначает actor/org/project из lease/revision/root run, проверяет весь существующий execution и provider/secret scope; broker создаёт projection по точным descriptors |
| Повтор materialize                   | Те же lease/generation/attempt/input/revision и действующий fence; серверное поколение workload не от caller                                           | Прежний идемпотентный content-addressed projection; изменение входа не расширяет старый допуск                                                                                                             |
| Recovery/validate                    | Broker повторно читает owner по сохранённому snapshot без fence; CP заново разрешает lineage и сравнивает все authority поля и generation              | Только boolean current; нельзя продлить исходный срок projection. Нет нового доменного события, read path — ValidateRuntimeCredentialProjection                                                            |
| Cancel/delete/terminal/lease expiry  | Прежняя owner-транзакция закрывает lease/grants; последующий owner read не находит активный exact execution                                            | Recovery удаляет только exact projection descriptor по прежним UID/resourceVersion preconditions; нового события projection нет, состояние владельца читается через ValidateRuntimeCredentialProjection    |
| Retry                                | Новая attempt/lease/revision и прежние owner events/grants                                                                                             | Старый snapshot не подходит новой attempt; новый materialize проходит весь путь заново                                                                                                                     |

Поле `rpc_profile` в authority является discriminator, но не источником прав:
его принимает только явно настроенный trusted owner от разрешённого broker.
При первом resolve actor/tenant/project, revision, expiry и proof JTI пусты;
CP возвращает server-owned authority. При recovery snapshot полностью сравнивается
с владельцем. `proof_jti` остаётся пустым, source revision/digest связываются с
execution generation/runtime revision digest. Защищённый профиль сохраняет
старый proof-контракт и не принимает trusted discriminator.

Callback runner → runtime-controller использует отдельный server-owned
`callback_tls.profile=trusted-cluster`: только private Pod IP controller и
HTTP:8444, без CA/client certificate mounts. Это поле входит в immutable
execution/MCP binding, но не меняет доменный RuntimeRevision digest, из которого
transport locator уже исключён. Readiness и рабочий MCP используют один transport
с exact destination и без proxy; protected профиль сохраняет mTLS.
Каждый progress, complete, artifact, native-tool-call, credential refresh и MCP
по-прежнему требует execution ticket и exact method/org/project/run/node/session/
turn/attempt/input/revision/binding. Cancel/terminal/expiry закрывают прежнюю lease
у CP; retry получает новую attempt/ticket. Callback не создаёт отдельного события:
owner-транзакции и их outbox остаются источником фактов, read path — прежний CP
execution API. Provider sandbox не получает callback ticket или transport keys.

Внутренний email adapter сохраняет канонический logical origin
`https://email-bridge.kodex-system.svc.cluster.local` из IntegrationDefinition.
Только в `trusted-cluster` транспорт явно отображает POST
`/v1/mailbox-operations` на HTTP того же Service:443 (Pod:8443), назначает
caller/profile и запрещает redirects и другие destinations. Получатель
по-прежнему требует execution binding и bearer fence, которые разрешает CP.
Это не относится к SMTP/IMAP/POP3: внешний TLS и hostname verification остаются
прежними. Из email Pod убирается RPC private key, но сохраняется PostgreSQL CA.

Динамические image admission Jobs выбирают профиль только из неизменяемой
owner policy, а admission сверяет его с server-owned parameters. Label самого
Job не разрешает понижение защиты. `trusted-cluster` входит в digest run,
поэтому Jobs двух профилей не разделяют immutable execution identity.

| Фаза image flow | Транспорт и полномочия                                                                                                              | Неизменённый результат                                                                                            |
| --------------- | ----------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------- |
| claim / admit   | image-admission → exact CP RPC по разрешённой NetworkPolicy; закрытый method registry и CP principal; без issuer/socket/grant-agent | Прежние owner claim, attempt, lease, version/idempotency и admission state; artifact tuple назначает CP           |
| promote         | image-promotion → exact CP RPC; отдельные ServiceAccount, capability и registry credential                                          | Прежний owner promotion record и проверка exact artifact/evidence; простой RPC не выдаёт право произвольного push |
| scan / sign     | RPC profile не выдаётся; прежние точные scanner/signer images, ServiceAccount и scoped registry credentials                         | Прежние отчёты и подписи; успешность сканирования не синтезируется                                                |

Retry, cancellation, cleanup и executable proof hold не меняются этим
транспортным render: авторитетными остаются CP owner records и admission
controller readback. Unit/CEL-проверка Jobs не доказывает прохождение живого
image flow; его readiness и переходы проверяются отдельно.

Периодический orchestrator не должен материализовать Kubernetes Job только
для обнаружения пустой owner queue: это превращает штатный `no-work` в
неограниченный инфраструктурный эффект. В `trusted-cluster` controller сначала
использует отдельный read-only owner RPC с точным caller/method и создаёт Job
только при положительном ответе. Ответ не является claim и не выдаёт artifact
locator; гонку после ответа закрывает прежний fenced claim. Недоступный owner
запрещает новый цикл, но не блокирует cleanup и продолжение уже созданной
цепочки. Protected-профиль расширяется таким preflight только вместе с полным
workload identity, key delivery, NetworkPolicy и readiness lifecycle.

Local renderer дополнительно закрепляет read-only source и host UID/GID для
писателей cache. Private `.env` и Git credentials не являются runtime config
и не должны читаться application Pod через source mount. Профиль переносим
между средами; сейчас разрешена только локальная активация. Staging и production
требуют отдельных разрешений владельца.

Генератор target-owned trusted-реестра явно отличает bindings защищённого
профиля от двух READ-only методов `image-admission-controller`: проверки
доступности supply work и чтения recovery terminal. Эта пара имеет собственные
полные `trusted_binding` и digest в classification; её старый protected
producer не восстанавливается ради генерации. Caller, method, permission,
actor и отсутствие project override проверяются по закрытому набору. Из этой
пары нельзя вывести новый метод, WRITE, человеческие полномочия либо protected
authority; unknown поле и изменение любого binding закрыто отклоняются.

Для реализации проверены Context7 `/kubernetes/website` (NetworkPolicy,
securityContext), `/grpc/grpc-go` (transport credentials, metadata/interceptors),
`/jackc/pgx` (QueryRow/ErrNoRows) и `/pressly/goose` (transactional SQL migrations).

## CAS поставки Kubernetes

Проверка admission перед публикацией использует общий `libs/go/kubernetesadmission`
и закрытый caller-owned реестр точных policy/binding names и expected sources.
Сначала читается policy, затем binding; expected source вызывается только после
обоих успешных чтений. Наличие UID/resourceVersion, положительное observed
поколение, type-checking status без warnings и точные spec обязательны.
Fixed caller errors не отражают provider response либо policy body. Ошибка
останавливает publisher до следующего действия; checker ничего не публикует.
Два последовательных GET не являются атомарным snapshot или допуском будущей
записи: namespace, TLS/RBAC, policy registry и native publication fences остаются
отдельными обязанностями adapter. JSON equality не нормализует nil/empty.

В SRE-переходах status update контроллера может изменить `resourceVersion`
после quiesce без изменения конфигурации. Непосредственно перед единственным
mutation request разрешено перечитать RV, только если UID, изменяемые поля,
labels и несущая конфигурацию metadata остались прежними; authority/binding
guards не снимаются. Изменившаяся конфигурация требует нового плана.
Это новое observation до отправки, а не retry. После timeout или lost ACK
команда не повторяется вслепую: используются исходный intent и authoritative
inspect/recovery. Правило не меняет доменные expectedVersion/fence/grant.

## Сохранённый защищённый профиль

Решение владельца #1470 отделяет стабильную идентичность обычного RPC от
жизненного цикла приложения: mTLS и локальный закрытый список методов не
зависят от Pod/Git SHA. Переход вводится явно; до него действующий профиль
не отключается автоматически. Task/attempt grants, actor/org/project,
Human Gates, replay, revoke и secret/file scope остаются обязательными.
Сертификат сервиса сам по себе не назначает права пользователя. Подробности
и этап восстановления — OPS-DOC-1470. Восстановление неготового reader
использует отдельный forward-only plan с exact incident/registry/source/binary
binding и CAS; обычный healthy guard не является запретом на такое
восстановление и не ослабляется для остальных релизов.

Ускоренный staging-профиль до #1527 использует срок проверенного сертификата
как границу обычного service RPC. Emergency revoke отдельного сертификата в
этом профиле требует ротации trust material. Это не применяется к user session,
task/attempt grant, Human Gate, secret scope, replay или предметному revoke:
они остаются авторитетными проверками каждого соответствующего сценария.

Readback admission policy воспроизводит все разрешённые способы её записи:
точный source render и ранее применённый repo-owned CAS transition могут иметь
разное строковое представление одного правила. Checker использует тот же
ограниченный transition над точным историческим source, что и writer, затем
сравнивает полный spec. Произвольное удаление whitespace в CEL не доказывает
эквивалентность. Исходный live spec остаётся неизменным в CAS и rollback;
добавление новой канонической формы не переписывает сохранённый plan/journal.

Runtime MCP startup проверяет фактический catalog producer по закрытому
consumer-профилю, включая optional metadata/schema утверждённой версии MCP.
Сокращённая тестовая копия tool descriptor не доказывает совместимость.
VFS tools включаются только при том же valid execution/catalog предикате,
который использует producer; наличие metadata не назначает file authority.
Ошибка startup сохраняет fail-closed terminal и диагностируется закрытой
stage без текста ответа, endpoints, credential или пользовательского input.

Публичная policy материализуется в runtime-формат без расширения полномочий.
Если совместимый старый формат требует операцию, отсутствующую в публичном
каталоге (Email legacy `mark`), владелец добавляет только DENY. Публичная
immutable revision остаётся неизменной; отсутствующие реальные операции,
дубликаты и неизвестные значения по-прежнему закрыто отклоняются.

Одновременно действующие экземпляры одного workload не сравнивают локальные
ревизии выпуска токенов с единым максимумом всех экземпляров. Закрытый формат
grant связывает подписанный instance, назначенный доверенным signer из Pod UID,
с отдельным устойчивым watermark. Общий credential-generation floor остаётся
на уровне workload и блокируется в той же транзакции: новый instance не
обходит отзыв поколения. Равная revision требует равенства envelope digest.
Reader старого формата сохраняется на этапе expand; новый producer включается
только после обновления всех consumers. `Recreate` и одна реплика не считаются
устранением конфликта grants для независимых релизов. Откат бинаря не удаляет
схему или watermark; подробный порядок задан в OPS-DOC-INDEPENDENT-RELEASES-001.

Доказательство mixed-instance использует фактически выполненный защищённый
RPC каждого instance. У leader/standby workload отсутствие фоновых RPC у
standby требует управляемой передачи лидерства с durable readback, а не
ослабления verifier или подстановки чужого grant. Idle restart proof не
заменяет проверку активных leases/effects. Supervisor budget включает полный
application drain и cleanup и остаётся внутри Pod termination grace.

Release guard учитывает всех grant writers: обычные контейнеры, native sidecars
в `initContainers` и контейнеры с каноническим writer binary под другим именем.
Аннотация формата не заменяет проверку единственного `fieldRef: metadata.uid`
каждого writer. Пропуск native sidecar не разрешает overlap v1. Активация,
доказательство двух durable instances и изменение стратегии являются разными
CAS-переходами; application release сам не включает новый формат grants.

Image writer допускается release guard только через закрытую repo-owned
capability запись: exact image digest, воспроизводимый source/build recipe и
hash фактического executable. Pod UID, container ID/imageID и process start
identity проверяются повторно до CAS и после observation; metadata аннотации
или имя image не доказывают совместимость. Такое исключение не переносится
на readers или другие workloads и не меняет grants/floors/replay policy.

Refresh namespace не удаляет последнюю копию ключей retained ciphertext.
Bootstrap/rotation сначала сохраняет отдельный immutable backup, подтверждает
его exact readback, затем публикует serving projection. Backup принадлежит
закрытому purpose, не является draft/orphan и не выдаётся обычным клиентам.
Восстановление проверяет существующий durable manifest и namespace UID, не
обнуляет antirollback или счётчики. Отсутствие ciphertext либо нулевой счётчик
не доказывают разрешение заменить неизвестный ключ.

Bootstrap/import credential публикует новый immutable объект от собственного
закрытого publisher после разрешения actual account владельцем. Он не копирует
provenance runtime writer на старый объект. Reader проверяет exact account,
UID/resourceVersion/raw digest одинаково для bootstrap и runtime; совместимость
старого формата допускается только как проверенный вход переноса. Восстановление
metadata сохраняет authoritative current revision, а не старый локальный auth-файл.
После пересоздания owner namespace существование metadata или старого Secret
не доказывает current. Свежий seed требует проверенного отсутствия owner и его
сохранённого состояния либо прочитанного пустого owner state; недоступная DB
не равна пустой. Имя seed связывает namespace UID и digest явного input, а старые
immutable объекты сохраняются. До привязки account seed остаётся только входом
канонического publisher и не доказывает runtime eligibility.

Metadata, сохранённая в durable JSON plan и повторно прочитанная из Kubernetes,
сравнивает timestamp по точному моменту, независимо от timezone/Location и
локального monotonic reading. Структурное `time.Time ==` не является проверкой
этого равенства. Нормализация представления не округляет время и не исключает
UID/resourceVersion/profile/descriptor/spec из exact fencing. Regression
проходит API plan → private Save → новый Read → Apply и отвергает изменение
самого момента, включая субсекундное, до внешнего эффекта.

Отказ выдачи межсервисного контекста различает локальную стадию чтения grant,
обращение к авторитетному proof resolver и обращение к issuer. Закрытый gRPC
code и известные enum диагностического detail можно сохранить для process
boundary; исходные сообщения, credential, correlation из detail и неизвестные
поля не копируются. Диагностика не меняет внешний status, retry budget или
решение verifier. Готовый issuer не доказывает успех предшествующего resolver,
а накопленный счётчик успешных выдач не исключает частичных отказов.

Поколения manifest signer и workload signing key принадлежат разным trust
domains; их числовое равенство не подтверждает authority. Workload watermark
сверяется с единственным CURRENT ключом нужного purpose и exact workload в
owner-published snapshot, связанном с проверенными history и attestation.
Отсутствующие/неоднозначные ключи и ошибка разбора закрывают действие; нельзя
восстанавливать частичную модель, понижать watermark или отключать receipt/RLS
для устранения такого mismatch. Regression использует различающиеся поколения.

Если acceptance credential разрешён только для Node/host, его нельзя передавать
в DOM, page.evaluate, browser request context или browser storage даже при
отключённых traces. Node-only запрос использует проверенную owner session,
exact Origin/CSRF и свежую OCC/idempotency boundary; неизвестный результат
mutation не повторяется автоматически. В браузер возвращается только отдельно
проверенный набор cookies необходимых слоёв для продолжения сценария, без
credential/response body. Внешний ForwardAuth и прикладная BFF session остаются
разными границами: клиент переносит только cookies закрытого реестра имён с
exact origin/host/path, security flags, expiry и ограничениями chunks/размера.
Ротация каждого слоя проверяется целиком до adoption; browser handoff удаляет
устаревшие части и сверяет конкурентное изменение прежнего состояния. Cookies
IdP не копируются в API transport. Отказ внешнего слоя не является основанием
для BFF refresh или повторения бизнес-запроса.
Ошибки не сохраняют сырые request/response либо cause; regression использует
synthetic sentinel и проверяет actual call path, а не текст private handoff.

Hot-reload workloads с закрытым Internet получают зависимости от доверенного
host bootstrap, в том же закреплённом контейнерном runtime. Receipt связывает
точные manifests, image, версию package manager и platform/native ABI; он
публикуется только после успешной установки и проверки загрузки зависимостей.
Pod читает этот cache без записи, закрыто отклоняет отсутствующий/устаревший
receipt и не выполняет сетевую установку. Временные данные tooling отделены
от зависимостей. Сбой bootstrap не является основанием расширять NetworkPolicy.

`GUIDE-DOC-003` задает переносимые правила для межсервисной авторизации,
подписанного служебного состояния, TLS, доставки секретов и сетевой изоляции.
Правила применимы к Go-сервисам и Kubernetes-профилям независимо от конкретного
домена. Доменные разрешения, вызывающие стороны, методы и жизненные циклы
остаются в профильных контрактах.

## Базовый принцип

Граница безопасности считается реализованной только как полный исполняемый
путь:

```text
источник полномочия
-> выпуск удостоверения или подписанного состояния
-> защищенная доставка
-> проверка транспортной идентичности и содержимого
-> устойчивое состояние защиты от отката и повтора
-> доменное решение
-> безопасный ответ и наблюдаемый отказ
```

Наличие mTLS, подписи, `NetworkPolicy`, `Secret` или проверки JWT по
отдельности не доказывает безопасность всего пути. Отсутствующая зависимость,
неизвестное состояние, ошибка разбора, откат, повтор, разрыв ротации или
несовпадение транспортной идентичности приводят к закрытому отказу до
доменного действия.

Server-stream с одним запросом связывает proof с детерминированным Proto
дайджестом этого запроса. Клиент выпускает proof до отправки первого сообщения;
сервер проверяет фактически декодированное сообщение до публикации verified
context и обращения к owner. Перечень таких методов задаётся закрыто в коде и
policy. Общий session proof без привязки содержимого не подменяет этот режим.
Повторный initial request, неверный дайджест, отсутствие mTLS или replay
закрыто отклоняются. Срок stream ограничен deadline и не продлевает grant.

При добавлении streaming RPC его exact full method и stream shape согласованно
включаются в реестр authority, client adapter, server allowlist и применимый
рабочий readiness path. Проверка проходит через фактические stream interceptors
и generated request/response, а не только handler stub; она сохраняет actor,
credential, привязку запроса и отзыв до следующего chunk. Неизвестный метод или
неверная форма stream закрыто отклоняются до обращения к owner. Unary metadata
readiness либо успешный старый content path не доказывают новый stream path.

Передача большого файла ограничивает размер отдельного chunk и общий размер,
проверяет размер и checksum полного источника, затем повторяет текущую owner
eligibility перед terminal receipt. Consumer держит partial bytes в ограниченном
приватном временном файле и не выдаёт их вызывающей стороне до receipt и EOF.
Ошибка, отмена, отзыв или повреждение удаляют этот файл; содержимое, временные
пути и удостоверения не попадают в диагностику. Разрешённый размер файла не
обеспечивается увеличением общего unary buffer до размера всего файла.

Сохранённый результат внешнего READ не сохраняет полномочия на повторную
выдачу. Fresh owner eligibility пересекается с текущей аутентификацией выбранной
provider identity и проверкой её точных прав, если источник допускает отзыв
независимо от Kodex. Проверка не повторяет исходное чтение либо mutation:
для Kubernetes это private credential reload, subject и exact SSAR, а не новый
resource GET. Данные выдаются лишь под коротким output credit; expired/unknown/
revoked закрывают выдачу без подмены identity общим ключом. WRITE receipt
содержит только разрешённые metadata эффекта и не даёт read-through-write.

Согласованный план сохраняет полное исходное наблюдение ресурса, включая
схему, содержимое, состояние и известные identity witnesses. После ожидания
Human Gate новое наблюдение проверяется против сохранённого до Begin;
совпадение адреса либо opaque plan digest не разрешает заменить остальные pins.
Owner readback передаёт эти данные явно, consumer отвергает пропуск или
повреждение и не восстанавливает их из свежего discovery. Optional witness
не превращается в обязательное дополнительное чтение; два известных разных
значения требуют нового допуска, отсутствие значения не доказывает стабильность.

В object-storage adapter один immutable `Put` не повторяется скрыто внутри
SDK при HTTP-ошибке или обрыве после передачи тела: неизвестный исход принадлежит
owner intent/receipt lifecycle, а не автоматическому повтору записи. Retry
`Head`/`Get`/`Delete` имеет отдельный контракт и не меняется вместе с `Put`.
Bounded body для подписанного S3 payload сохраняет требуемый SDK `io.Seeker`:
ограничивающая reader-обёртка не должна терять `Seek`. Для небольшого уже
inspected body допустим ограниченный in-memory snapshot с повторной проверкой
size/digest; он не попадает в PostgreSQL, audit, outbox или prompt. Проверка
охватывает реальный SDK HTTP path, exact receipt и неизвестный исход, а не
только in-memory adapter, который не выполняет payload signing.

Проверка отсутствия защищённой lock или терминальной метки различает два
исхода: завершённый авторитетный перечень не содержит точного ключа; чтение
найденной версии завершилось ошибкой. HTTP404 из HEAD/GET второго этапа не
подтверждает первый исход и не разрешает продолжить terminal workflow либо
объявить успешное освобождение lock. Adapter сохраняет отдельный признак
подтверждённого отсутствия; timeout, Forbidden, повреждение и исчезновение
найденной версии закрыто отклоняются. Регрессия проверяет сам consumer этого
признака, а также release, reclaim и проверки success/failure markers.

Постраничное native-чтение текста сохраняет тот же полный verified source:
каждая страница выдаётся только после проверки всего размера, SHA256,
owner Complete и clean EOF, полного UTF-8/NUL scan и свежего exact owner read.
Offset и следующий offset измеряются в байтах и лежат на границе UTF-8 rune;
непустой остаток требует продвижения. Source digest не подменяется digest
страницы, а отдельная страница или preview не доказывает полного чтения.
Используются прежние private spool quota, lease/fence/generation/catalog/purpose
и terminal audit. Отзыв, timeout, несовпадение pins или отказ terminal audit
закрывают выдачу текста; shell не получает credential, direct URL или filesystem
authority. Повтор той же read-only страницы не создаёт внешнего эффекта и не
разрешает authority cache либо legacy decoder.

## Карта доверия

До реализации или изменения границы безопасности фиксируются:

- авторитетный владелец идентичности, actor, tenant и разрешений;
- точная транспортная идентичность вызывающего workload;
- полный метод или операция, аудитория и срок действия полномочия;
- все обязательные слои аутентификации транспорта и приложения;
- источник, владелец и срок жизни ключей, сертификатов и пакета доверия;
- способ доставки, ротации, отзыва и восстановления после пропуска обновлений;
- принадлежащее целевой стороне состояние защиты от повтора/отката и его
  поведение при перезапуске;
- готовность, политика отказа, метрики, оповещения и инструкция реагирования;
- точное владение развёртыванием publisher, verifier, sidecar, RBAC, томов и
  сетевого пути.

Идентификатор из запроса, полезной нагрузки, параметра строки запроса или
обычного токена клиента не становится источником полномочий без проверенного
связывания с транспортом/подписанным контекстом либо с состоянием
домена-владельца.

## Публичная и привилегированная выдача

Serving executable proof учитывает фактический image profile. Distroless
проверяется нативным read-only helper либо SRE host CRI binding
Pod/container/image → PID → открытый `/proc/PID/exe`, с повторной проверкой
start time и identity. Наличие shell не предполагается. Image digest и файл
на диске не заменяют digest работающего процесса; добавление shell/root/debug
container ради readback запрещено. Native helper не принимает произвольные
пути и не читает env/credentials, неизвестный профиль закрыто отклоняется.

Публичные ORGANIZATION/PROJECT/RESOURCE_KIND scopes проверяются по каноническому
валидатору и разрешаются владельцем состояния внутри проверенного tenant.
Отсутствующие внутренние locator поля не заменяются выдуманным проектом и не
требуются от обычного клиента. Query, Explain и Simulate используют один
resolver и visibility rule; оценка получает authoritative target, а ответ
сохраняет проверенный публичный scope. Противоречащие locators, чужая
организация/проект и право на другой subject закрыто отклоняются. Симуляция
не сохраняет binding. Права просмотра/редактирования source и запуска сборки
остаются отдельными predicates; исправление UI не расширяет registry/grants.

Публичные PWA manifest, иконки и service worker имеют закрытый список точных
путей на ingress boundary. Исключение авторизации не распространяется на
каталог, suffix, API, runtime configuration или SPA fallback. Список сверяется
с фактическими manifest/icon references и регистрацией worker; новый asset
не становится публичным автоматически. Backend сохраняет проверку ingress
transport, а manifest и worker возвращаются с корректным MIME без OIDC
redirect. Worker не кэширует защищённые данные и не обходит авторизацию
network request. Проверяются итоговые профили, anonymous/authenticated HTTP,
границы похожих путей и отсутствие разрешающего cross-origin заголовка.

Владелец состояния задает один авторитетный предикат доступности ресурса для
каждого класса actor. Этот предикат одинаково применяется к:

- одиночному и пакетному чтению;
- поисковой или иной внешней проекции;
- событиям, которые создают, обновляют или удаляют проекцию;
- повторной доставке и восстановлению проекции.

Готовность исполняемой конфигурации вычисляется владельцем на полном immutable
snapshot до удаления внутренних полей из публичной проекции. Следующий owner
consumer в той же транзакции использует этот результат, а не повторяет проверку
по намеренно очищенным image/credential metadata. Текущие actor, lifecycle и
catalog eligibility проверяются отдельно; клиентский ready и старый receipt
не заменяют свежий authoritative readback.

Gateway не восполняет отсутствующую доменную проверку. Скрытый ресурс
возвращается неотличимо от отсутствующего, если сам факт его существования не
разрешен actor. Неизвестный lifecycle или сочетание статусов закрыто
отклоняется.

Публичный ref опубликованной ревизии берётся из записи владельца, а не из
одноимённого поля исходного draft/spec JSON. Immutable содержимое и его digest
при этом не переписываются. Если receipt возвращает текущую executable readiness,
его защищённый resource readback обновляется в той же транзакции: старые version
и publication pins не смешиваются с текущим допуском запуска. Preview от другого
execution actor не передаёт его права читателю; caller отдельно проходит fresh
read/full-preview boundary, а execution actor назначается из owner provenance.

VFS и одиночный Artifact read используют те же текущие resource bindings,
что и авторитетный каталог. Ref виртуальной папки не является ресурсом
авторизации. Выбор строки передаёт exact resource/ref/version/revision;
доступные действия проверяются по отдельным permission и lifecycle. Известный
блокирующий impact отображается до массовой команды. После отзыва доступа
старый event payload не раскрывает Artifact и не сохраняет прежние действия;
историческая версия не получает actions актуальной mutable версии.

Разные оси состояния не объединяются молча. Например, публикация, качество,
модерация и полнота могут образовывать eligibility rule только после явного
решения и должны одинаково трактоваться всеми read/event paths.

Проекция возможностей, preview и новая runtime materialization используют
текущие direct/group access bindings с их сроками и exact resource scope.
Историческая platform role или membership не подменяет прикладные permissions.
Запрошенная capability агента не расширяет полномочия root initiator. Для
интеграции проверяются конкретные connection/grant/version/digest и фактически
закреплённый immutable package; совпадение capability key у двух подключений
не переносит разрешение между ними. Shipped schema не заменяет более узкую
UI/Git revision. Выдача capability проверяет полномочия до OCC и receipt replay.
Managed revision вправе удалить effect capability, сохранив обязательный health
probe. Fixed adapter validator не запрещает такое сужение; Configure, выдача
claim и effect consumer отдельно требуют наличие операции в фактически
закреплённом пакете. Shipped operation и пустой default timeout не восстанавливают
удалённую capability. Typed connection configuration нормализуется только по
типам полей pinned package: JSON number допускается лишь для точного безопасного
целого INTEGER, boolean — лишь для BOOLEAN; STRING не получает coercion.
Хранимые канонические строки и provider-specific ограничения сохраняются.
Для адресного integration grant проверяются оба владельца: точное соединение
и точный Agent/Workflow внутри Project/tenant. Selector выдачи использует тот
же owner admission predicate для страницы и total, но не требует заранее
созданного grant. Selector исполнения дополнительно проверяет существующий
grant и пересечение текущих полномочий с фактическим пакетом и этапом Workflow.
Право выдать разрешение не является доказательством возможности его исполнить.
Capability пакета назначает default и обязательное непустое уникальное
`allowedApprovalPolicies`. Grant сохраняет явно выбранную policy из этого
множества; свежая immutable RuntimeRevision и invocation закрепляют exact
grant/version/selected policy во всех режимах. CP, gateway и adapter сверяют
выбор с фактической pinned package revision, не с её default. Автономная
запись `NONE` разрешена только закрытым collaborative GitHub operation keys;
`review.create` в этом режиме допускает только `COMMENT`, не решение владельца.
Destructive операции не получают автономный grant. Изменение policy/path
при незавершённом effect закрыто отклоняется; `UNKNOWN_OUTCOME` требует
штатного reconciliation. Исторические shipped package/Email descriptors
не декодируются через fallback и не переписываются: нужны новая каноническая
revision соединения и свежие exact grants. Исторический terminal receipt
остаётся read-only и не возобновляет effect.
Глобальные числовые GitHub provider ID (`review_id`, `comment_id`, check,
workflow, run и job ID) не ограничиваются `int32`: request, adapter и output
сохраняют точное целое до `9007199254740991`, безопасное для JSON/JavaScript.
Номера Issue/PR внутри репозитория и границы пагинации являются отдельными
полями и не расширяются вместе с provider ID. Более крупное, дробное или
неизвестное значение закрыто отклоняется; ошибка проверки результата записи
сохраняет `UNKNOWN_OUTCOME` и не разрешает повтор эффекта. Изменение этих
схем выпускается новой immutable package revision, без переписывания старых
digest, grants и terminal receipts.
Общий каталог соединений применяет `integration.view` к каждой строке до
выдачи; фильтр UI, cursor и idempotency receipt не заменяют эту проверку.

Leased каталог помощника `RECIPIENT_INTEGRATION_GRANTS` перечисляет безопасные
кандидаты разрешений только выбранного Agent/Workflow. Источник сценария —
адресная настройка staff-ролей помощником после подтверждения владельца:
`get_configuration_catalog` → generated adapter существующего
`RuntimeWorkService.SearchAssistantResources` →
`ListAssistantConfigurationCatalog` → owner PostgreSQL → typed callback.
Request содержит собственный `assistant_ref` как locator, но не recipient или
Project. Сервер разрешает root USER и SYSTEM/PROJECT source из действующей
lease/fence/generation, затем получателя из сохранённого контекста Run.
Контекст immutable RuntimeRevision и свежая owner-проекция должны совпадать
по kind/ref/version и разрешать `CHANGE_INTEGRATION_GRANT`. PROJECT не выходит
за свой Project; SYSTEM читает только Project выбранного получателя.
Каждая строка повторяет канонический `GRANT` admission и `integration.view`;
disabled или ещё не созданный grant не исключает кандидата. Ответ несёт exact
connection/package/project/recipient pins и текущее состояние grant без
credentials. Обычная роль, неверный source locator, потеря authority,
изменённый recipient/context pin, устаревшая generation, expiry/cancel/retry
старой lease закрыто отклоняются. Read не меняет state, не создаёт receipt
или event и не выдаёт разрешение; mutation/owner confirmation/OCC остаются
на существующем специализированном пути. Каталог собственных разрешений
PROJECT-помощника является отдельным видом и не подменяет получателя.

Повтор запуска и продолжение сессии заново разрешают сохранённую цель и её
канонический launch permission до receipt и OCC. Право чтения Run и locator
Session не дают право запуска. Историческое разрешение в receipt не переживает
отзыв актуального допуска actor.

Повтор идемпотентной очистки сохраняет immutable origin исходного target
отдельно от свежего task/lease grant. Durable receipt вместе с produced
descriptor восстанавливается по origin до нового эффекта; новый task не должен
терять прежний результат после lost ACK. Legacy history lookup ограничен
назначенным владельцем диапазоном. Только типизированный подтверждённый отказ
до эффекта допускает замену устаревших CAS pins через новое metadata observation;
timeout или общий FailedPrecondition не доказывают отсутствие эффекта.

## Browser SSO и API session

OAuth2 browser cookie, Keycloak SSO session, OIDC access token и прикладная API
session являются разными слоями. Срок одного слоя не переносится на другой
молча. Realm default остаётся минимальным общим сроком token, а исключение для
конкретного browser client задаётся per-client и подтверждается точным
readback одновременно с realm default.

В управляемом realm Keycloak с закрытой регистрацией роль `kodex-login`
добавляется в роль по умолчанию. Внешний OAuth2 Proxy Control Center допускает
realm roles `kodex-login` и `kodex-owner`. `kodex-login` является конечной
ролью без вложенных ролей. Внешняя сессия открывает страницу Control Center.
Прикладные полномочия определяет Control Plane при отдельном OIDC-обмене,
а параметры роли фиксируются при readback обеих фаз установки. Grafana и
Headlamp сохраняют собственные правила допуска.

| Сценарий | Решение на границе | Прикладной результат |
| --- | --- | --- |
| Владелец с `kodex-owner` | OAuth2 Proxy открывает Control Center после OIDC | Control Plane подтверждает действующие полномочия владельца. |
| Пользователь с `kodex-login` и без назначения | OAuth2 Proxy открывает Control Center после OIDC | Control Plane возвращает `OIDC_ACCESS_PENDING`. Интерфейс показывает ожидание. Данные и действия рабочего пространства недоступны. |
| Пользователь с `kodex-login` и назначением | OAuth2 Proxy открывает Control Center после OIDC | Control Plane открывает только назначенную область. |
| Субъект без обеих ролей | OAuth2 Proxy отклоняет вход | Прикладной обмен не начинается. |
| Повтор после назначения либо отзыва | Свежий OIDC-обмен проверяет текущую роль | Control Plane заново разрешает Subject и назначения. Обычная проверка существующей сессии сохраняет собственные правила отзыва. |

Для локального CLI cookie domain не закрепляет TCP-port. Защищённый credential
snapshot дополнительно хранит canonical origin (scheme/host/port), который
проверяется до первого сетевого запроса и сохраняется при rotation. Initial
bearer file связывается с тем же origin; другой port даже того же hostname не
становится допустимым получателем token/cookies. Успешный bootstrap требует
проверенного session metadata readback после POST до фиксации private state;
один HTTP204 не доказывает пригодность нового credential. Эти условия не
заменяют серверную проверку actor, tenant, Origin/CSRF и текущих permissions.

Прежняя bearer-backed sliding API session имеет отдельный idle TTL и абсолютную границу срока
проверенного bearer. Renewal разрешён только после успешной проверки session
cookie, подписи и expiry bearer, `subject`, organization, OIDC `sid`, session
revision, допустимого Origin, CSRF для mutation и полного application/project
context. Renewal сохраняет session ID, actor/tenant/OIDC binding, revision,
bearer и CSRF binding; меняются только времена выпуска и idle expiry. Ни одна
ветка с просроченной или повреждённой session, неверным Origin/CSRF либо
несовпавшим OIDC binding не добавляет `Set-Cookie`.

Session продлевает только отдельная mutation-операция с exact `Origin` и
двойным CSRF proof через header и host-only cookie. Обычные GET/HEAD и
автоматически приложенная browser cookie не поддерживают idle session: это не
позволяет same-site sibling origin искусственно продлевать её до bearer ceiling.

Logout сначала отменяет и дожидается текущего renewal-запроса, затем gateway
синхронно фиксирует browser session ID в server-owned durable revocation store
до абсолютного expiry bearer и только после подтверждения очищает cookies.
Все реплики gateway проверяют один авторитетный high-watermark до
OIDC/application context; клиентская cookie не является источником отзыва.
Поэтому поздний `Set-Cookie` от уже начатого renewal, копия session cookie в
другом browser context и замена pod не могут восстановить закрытую session;
новый вход с новым browser session ID остаётся доступен. Недоступный,
повреждённый или не соответствующий точному контракту revocation store
закрыто отклоняет защищённые запросы и readiness.

Lifecycle durable store принадлежит отдельной bootstrap identity. Runtime
gateway получает только точные data subjects и необходимые read-only
JetStream API subjects; wildcard `$JS.API.>` и права create/update/delete/purge
для runtime identity запрещены. Автоматический bootstrap не является recovery
от удаления авторитетного state: runtime identity физически не может выполнить
такое удаление.

Сужение permissions существующей установки не ограничивается заменой Secret:
старые подписанные user JWT отзываются через account revocation cutoff,
account JWT доставляется broker, а новые workload credentials выпускаются
строго после cutoff. Broker и consumers проходят bounded sequential rollout;
readback проверяет точные permission sets и ключи Kubernetes Secrets без
вывода credential values.

Backend OIDC session использует отдельный протокол Authorization Code + PKCE:
backend назначает state/nonce/verifier и одноразовую login transaction,
проверяет exact same-origin и HttpOnly browser binding до token endpoint.
Браузер не получает access/refresh token. Новая cookie несёт только ссылку
на зашифрованную owner family и текущую browser/CSRF binding. Public metadata
содержит server time, idle/access/absolute expiry и renewAfter; она не является
grant и не продлевает срок при чтении.

Перед refresh durable CAS переводит family в REFRESHING. Только победитель
вызывает IdP; после timeout, потерянного ответа или crash тот же refresh token
не повторяется. Неопределённая attempt требует нового входа. Успех сохраняет
новую generation и токены одной записью, полностью проверяет новый bearer и
сохраняет issuer/sub/organization/sid/session_revision/auth_time. Свежий
application proof строится из нового bearer. Absolute SSO ceiling не растёт;
Keycloak refresh rotation включена с нулевым reuse. Обычные и Remember Me SSO
idle/max задаются отдельно узким repo-owned stage `tools/deploy/keycloak-session-policy.py`:
по утверждённой политике все четыре лимита равны 12 часам. Применение новой
политики не расширяет существующую immutable browser family; новое полное
окно требует повторного входа. Прикладной idle TTL и protected fresh-auth gate
не меняются этим stage.

Family/tombstone retention превышает абсолютный SSO срок. Runtime не имеет
delete/purge/create/update stream authority; bootstrap и readiness проверяют
одинаковые точные параметры. DiscardNew не вытесняет другие family при
переполнении, per-subject CAS заменяет только текущую запись. Отсутствующее
или повреждённое состояние не восстанавливается по cookie. Logout завершает
family до очистки cookies; поздний refresh не проходит её CAS fence.
Расход elevation атомарно заменяет browser ID и CSRF и не продлевает auth_time.

Повторный вход может сохранить OIDC `sid` при смене ревизии учётных данных.
Для просмотра от имени участника (#2543) Control Plane блокирует переходы
по дайджесту `sid`. В пределах одной организации, оператора и сессии
допустим один активный просмотр. При открытии сервер сохраняет подтверждённую
`CredentialRevision`. Новое подтверждение личности должно быть свежее
`ended_at` предыдущего просмотра даже при смене ревизии.

| Действие | Проверка ревизии |
| --- | --- |
| Статус режима, начальная загрузка, чтение | При несовпадении активной ревизии запрос отклоняется без выдачи данных участника. |
| Выдача ответа или части файла | Сервер заново проверяет исходную ревизию, полномочия и тот же просмотр. |
| Повтор открытия | Исходный срок сохраняется только для той же ревизии, цели, причины и ключа. |
| Выход и отзыв OIDC | Закрывается только просмотр, связанный с соответствующей ревизией. Отзыв более раннего входа не закрывает новый просмотр. |
| Истечение | Время базы определяет окончание просмотра независимо от того, какая ревизия первой обнаружила истечение. |

При сигнале другого проекта и при отказе в доступе к проекции шлюз
передаёт в `PLATFORM_CURSOR` позицию журнала, тип события и вид ресурса
без ссылки на проект. Сигнал не подтверждает право видеть название
или идентификатор проекта. Начальный снимок исключает проект из активных,
если отдельная проверка доступа отклонена после чтения списка. Это правило
действует и при истечении прав без нового события.

При восстановлении соединения, по сигналу смены членства и при сверке
курсора по таймеру отказ `PermissionDenied` от `GetPlatformEventCursor`
завершает сеанс вкладки для организации. Шлюз отправляет `SESSION_PROBLEM`
с кодом `SESSION_EXPIRED` без автоматического повтора. Вкладка закрывает
защищённые экраны и очищает данные пользователя. Отказ чтения отдельного
проекта или каталога ограничен этим ресурсом. При временной недоступности
курсор остаётся неподтверждённым, а вкладка восстанавливает соединение
без повторного входа.

WebSocket handshake не продлевает API session: его CSRF subprotocol проверяет
realtime transport после общей HTTP boundary. Sliding activity фиксирует
только полностью проверенная session renewal mutation; reconnect с истёкшей
API session проходит новый warm SSO flow.

Зависимое состояние хранения сессии не выводится из `Run.version` или cursor
событий запуска. Archive transition будит потребителей через транзакционный
`RUN_CHANGED` с назначенным сервером anchor. Gateway перечитывает только свои
зарегистрированные корневые подписки; один owner `REPEATABLE READ` разрешает
граф, все уникальные `node.RunRef`/`node.ChildRunRefs` (не более128) и readiness.
Selector `include_run_snapshots` меняет форму ответа, но не полномочия.
Каждый участник повторно проходит owner eligibility; cross-root child требует
серверный parent, retry predecessor — owner pin и точное `RETRY_OF` ребро того
же снимка. Частичный envelope, неизвестный storage/task, чужой scope или
повреждённая lineage закрыто отклоняются. Frontend проверяет весь снимок до
атомарной замены cache; `RUN_UNAVAILABLE` удаляет только известные записи
точного root/child набора. `ERROR`/`ARCHIVED` — безопасное видимое состояние,
не доказательство утраты владения. HTTP exact-resource read не получает
дополнительного sibling authority; reconnect и пропущенный org wake требуют
свежего owner snapshot даже при прежнем run cursor, без фонового polling.

Срок idle, совпавший с immutable absolute expiry, не создаёт новые refresh:
сервер планирует только действительно продлеваемый idle либо access credential.
No-op renewal не увеличивает logical session version; lease/storage CAS revision
не выдаётся за смену полномочий. Межвкладочный Web Lock удерживается до полного
ответа, а bounded lease и BroadcastChannel передают только безопасные сроки.

`kodex.session.v2` требует новый одноразовый ticket перед каждым Upgrade.
`POST /api/v1/session/ticket` проверяет актуальную cookie/CSRF/authority;
отдельный encrypted ledger в durable browserstate не меняет JSON family и её
version. Ticket связан с family, browser binding, CSRF и logical version,
живёт не более 30 секунд и access/idle/absolute expiry. Ledger содержит максимум
16 живых digest tickets; CAS потребляет один до Upgrade во всех replicas.
Replay, corruption, неизвестный CAS outcome и stale binding не открывают socket.
Билеты соседних вкладок независимы. Tokens и ticket запрещены в URL, logs и
browser storage; PWA передаёт ticket только через subprotocol.

Переход со старой PWA допускает `kodex.session.v1` с прежней cookie/CSRF boundary
только до явно назначенного `KODEX_WS_LEGACY_UNTIL`: default OFF, абсолютный UTC
cutoff не дальше 24 часов при startup. Истёкший cutoff закрывает новые v1
handshakes, не останавливая API. Новая PWA использует только v2 без fallback.
Repo-owned `tools/release/websocket-transition.mjs` меняет только env API через
UID/resourceVersion CAS, запрещает продление cutoff и повторное включение после
retirement. Сначала включается ограниченное окно и обновляются все API readers,
затем PWA, затем выполняется retirement. Общие Secrets и trust не ротируются.

Bootstrap state browser E2E хранит только cookies OAuth2/Keycloak SSO и не
содержит прикладные API cookies. Каждый тест получает новый browser context,
проходит warm OIDC flow и создаёт собственную API session. Файл bootstrap
читается одним descriptor с `O_NOFOLLOW`, проверкой `fstat`, owner/mode,
ограничением размера и закрытой schema; запись выполняется через exclusive
temporary file `0600`, `fsync` и atomic rename внутри owner-каталога `0700`.

## Отражение credential в ответе провайдера

Типизированная проекция не делает произвольный upstream body доверенным.
Общая HTTP boundary до передачи успешного ответа adapter проверяет raw body и
декодированные JSON strings на точное отражение выданного ей credential и
encoded HTTP authorization payload. Эти байты не попадают в model result,
receipt summary или diagnostic. После начатой mutation отказ сохраняет
UNKNOWN_OUTCOME без разрешения повтора; для READ это закрытый invalid response.
HTTP401/403 сохраняют собственную auth-классификацию, их body не проецируется.
Проверка ограничена бюджетом body и не считается общим DLP либо защитой от
произвольных кодирований. Credential не используется в тексте ошибки или label.

## Наблюдение внешних возможностей с credential

Pre-read mutable provider object не является atomic ownership/provenance proof
для следующего эффекта. Узкий scope требует native immutable binding/version
либо отдельного доверенного operator-qualified backend/writer profile.
Последний не создаётся ordinary Connection checkbox/JSON: он связан с exact
target/version/key/resource, immutable deployment evidence, expiry и рабочим
readiness path. Перед изменением writer/backend оператор отзывает connections,
выполняет drain/join и только затем меняет профиль. Gateway проверяет withdrawal
и expiry непосредственно перед effect; lost response остаётся UNKNOWN.
Operator attestation и independently observed evidence различаются в результате.

При расширении Git-области discovery хранит только координаты ресурса. ID,
canonical name и успешный публичный GET не заменяют текущую принадлежность
аутентифицированной области ключа. Каждый эффект повторяет её проверку;
rename, ID mismatch и stale discovery закрываются. Specialized native workers
используют ту же personal revision/root lineage, что обычный invocation, либо
явную service identity для фоновой работы без интерактивного инициатора.
Замена либо отзыв personal binding атомарно закрывают её pre-effect consumers;
начатый эффект сохраняет прежний UNKNOWN/read-only reconciliation и не
получает shared fallback. Классификация personal/service и discovery boundary выводится из проверенного adapter/resource contract, а не из названия версии; managed сужение сохраняет эти ограничения. Это не заменяет обязательные exact version/digest pins. Специализированный consumer выводит selectors из owner snapshot и проверяет фактическую pinned schema. Реализация: `OPS-DOC-GITHUB-SCOPE-2033`.

Для metrics/logs HTTP window, число output samples и размер body ограничивают
только соответствующую часть запроса/ответа. Они не ограничивают embedded
lookback, offset, subquery и стоимость вычисления до ответа. Typed consumer
использует штатный parser с закрытым AST profile либо доказанный server profile;
ошибка parser закрывает путь до semantic use. Deadline/request cancellation
проверяется по точной совместимой версии. Пределы CPU, memory, cardinality,
max-samples и concurrency отдельно описываются как declared/observed; response
cutoff не становится доказательством server cost bound.

Endpoint authority выбирается явно. Tenant header — routing context, а не
доказательство provider isolation. Успех действительного ключа и отказ свежего
неверного ключа подтверждают только наблюдение authentication rejection.
Изоляция остаётся UNKNOWN до отдельной positive/negative матрицы двух
действительных ключей и двух tenant; её нельзя вывести из пары HTTP200/401.
Любые metric/log payloads остаются недоверенными данными, а не инструкциями,
permission metadata либо новыми grants.

Список возможностей SDK, встроенный fallback и успешный локальный запуск не
доказывают доступность provider для конкретной учётной записи. Наблюдение
связывается с назначенной владельцем задачей, текущей credential generation и
точным digest запроса до чтения секрета. В ответ попадает только закрытая
безопасная модель возможностей. Provider payload, prompt metadata и credentials
не становятся публичным каталогом или диагностикой.

Для SDK с неявным fallback требуется отдельное доказательство свежего успешного
ответа provider в изолированном состоянии текущего наблюдения. Старый кэш,
ошибка обновления и неизвестное происхождение закрыто отклоняются; пустой
подтверждённый каталог не заменяется встроенным. Свежесть наблюдения проверяется
отдельно от content digest, чтобы неизменный успешный refresh не менял pin.

Чтение каталога не получает право ротации credential. Если SDK умеет обновлять
OAuth автоматически, наблюдатель получает только externally managed access
token, а запрос нового токена закрыто отклоняется. Refresh token остаётся у
владельца соответствующего жизненного цикла. Дочерний процесс имеет закрытый
env, exact egress, ограниченный вывод, deadline и cancel/join до удаления
временного credential state; inherited proxy bypass и прямой fallback запрещены.

OpenCode получает только опубликованные version/digest-pinned preferences из
ConfigOverlay. Закрытые context/compaction/cache поля не меняют endpoint,
credentials, qualification или model limits. Git-конфигурация маршрута задаёт
обязательные ограничения, а UI overlay — допустимые предпочтения. Обязательную
область reuse нельзя расширить и обязательный запрет нельзя снять через overlay.
`NO_REUSE=true` и `NO_STORE=true` требуют исполнения независимо от дополнительного
флага `required`: unsupported/unknown отклоняются до публикации и model request.
Отсутствие hints не доказывает отсутствие кеша провайдера; физическая изоляция
не выводится из namespace или usage. Fresh owner readback отделён от immutable
snapshot хода; retry использует прежний снимок, continuation — свежую ревизию.

Каталог нескольких model providers имеет единственного Git-владельца, immutable
source revision и явный default. Account, credential и разрешённый маршрут
выбираются по точному definition, а не по имени модели или порядку каталога.
Совпадение TLS hostname не объединяет authority: подписанный runtime route
сверяется по digest, API, base path и address pins. Статический broker CONNECT
может объединять лишь одинаковые transport pins одного host. Удалённое
definition закрывает новые admissions и catalog proofs; старые consumers
останавливаются в рамках drain перед изменением installation snapshot.

Native tools не являются источником полномочий. OpenCode shell/file/network и
самостоятельная делегация закрыты; доступные инструменты назначаются exact
managed MCP grants и проверяются при каждом эффекте. Удалённые Codex
search/personality/history/shell параметры не рекламируются и не декодируются.
Неполные старые read projections не достраивают owner pins. При обновлении
upstream повторно проверяются штатные adapters, реальные tools/compaction,
positive writer join и admitted image с immutable runtime pins. Наличие
executable в inventory или успешный Go test этого не заменяет.

Authenticated runtime CONNECT поддерживает стандартную proxy authentication
negotiation Git/libcurl: полный корректный bodyless CONNECT без
`Proxy-Authorization` получает ограниченный `407 Basic` challenge и закрытие
соединения, без проверки grant, DNS или upstream dial. Challenge не выдаёт
authority: новый CONNECT заново проходит signed grant, exact destination,
TLS/SNI/CA и HTTP method policy. Присутствующие malformed/duplicate credentials,
invalid signature, прежний signer и запрещённый destination закрыто отклоняются
без challenge; неизвестный метод, неверный envelope или содержащий body запрос
не получают исключения.
Ответ не отражает credential/request values, не имеет body и использует прежний
write deadline и cancel/join. Static и другие listeners не получают anonymous
fallback; header/body/credential bytes не записываются в диагностику.

В HTTPS WebAccess scope определяется подписанными host/protocol/port/method,
а не представлением path. Корректный percent-escaped path не должен закрыто
отклоняться только из-за непустого `RawPath`: package managers используют
encoded slash для scoped packages. Шлюз проверяет exact decoded/escaped
соответствие, UTF-8, отсутствие управляющих символов, backslash, dot segments,
вложенных escapes и URL confusion, затем сохраняет исходные path/query при
TLS пересылке без второго decode. Это не исключение из grant, DNS/IP, SNI/CA,
method или redirect policy. Provider-only grant и WebSocket routes не получают
encoded-path fallback; отдельный WebAccess проверяется по собственному scope.
Отрицательные signed-wire проверки
доказывают отказ до DNS/dial; локальный тест не заменяет actual proxy download.

Закрытый реестр provider transport проверяется по закреплённой версии SDK:
штатный standalone search Codex0.160 использует только POST
`chatgpt.com/backend-api/codex/alpha/search` либо `api.openai.com/v1/alpha/search`
в зависимости от provider credential. Он проходит прежний verified
ProviderAccess grant и exact HTTPS443/SNI/CA, не выдавая пользовательский
WebAccess или новые hosts. Mock override path не становится production route.
Начальное событие app-server webSearch может содержать query="", action=null:
безопасная проекция сообщает RUNNING и отсутствие query, не выдуманный result;
проверки типа, размера и привязки thread/turn сохраняются.
В него входят точные обязательные bootstrap/account-discovery маршруты,
а не только inference endpoint. Read-only discovery не расширяет shell/WebAccess
агента, не разрешает соседние paths, HTTP writes или WebSocket upgrade.
Добавление маршрута требует доказательства host/path/method из первичного
источника и отрицательных проверок boundary; неизвестный маршрут закрыто
отклоняется. Диагностика отказа содержит только закрытый этап/класс/route и
числовой RPC code, не account payload, URL/query, headers или credentials.

Прокси с разными upstream/downstream HTTP versions формирует ответ в
протоколе, согласованном с клиентом. Upstream HTTP/2 не сериализуется текстовой
строкой `HTTP/2.0` в HTTP/1.1 connection; HTTP status, end-to-end headers и body
сохраняются с корректным downstream framing. WebSocket upgrade проверяется и
передаётся отдельным HTTP/1.1 path. Успешные upstream headers не доказывают
доставку body: закрытая диагностика различает upstream response и завершённую
либо ошибочную передачу до EOF, без содержимого/хеша ответа и credentials.
Regression проверяет реальный HTTP/2 upstream и HTTP/1.1 downstream, а не
только два HTTP/1.1 fixture endpoints.
Ответ с неизвестной длиной и допустимым body получает явное HTTP/1.1 chunked
framing с завершающим chunk и сохранением trailers. Закрытие сырого TCP
соединения не заменяет завершение HTTP body: строгий TLS-клиент может отвергнуть
close-delimited ответ без close_notify, даже после записи всех payload bytes.
Regression использует streaming upstream без Content-Length; HEAD, no-body
status и WebSocket не получают искусственного body или chunked encoding.
Протокол закреплённого provider SDK сверяется с его фактическим codegen и
сериализацией, включая известные experimental response поля: их отсутствие
в публичной schema не доказывает отсутствия в wire response. Допустимые
метаданные проходят строгую bounded type/enum проверку и отбрасываются;
account origin, environment paths или plugin IDs из такого ответа не
назначают authority, workspace текущей попытки или сетевые grants.

Provider Responses WebSocket допускает только закрытый профиль RFC 7692
`permessage-deflate`: отсутствие extension либо один header не более 256 байт,
один extension и не более четырёх уникальных параметров. Разрешены только
`server_no_context_takeover`, `client_no_context_takeover` без значения,
`server_max_window_bits` с числом 9..15 и `client_max_window_bits` без значения
в offer либо с числом 9..15. В response оба window parameters имеют числовое
значение. Используются только lowercase tokens и канонические decimal числа
без leading zero; quoted values, неизвестные/повторные параметры, несколько
headers/extensions, control characters и превышение bounds закрыто отклоняются.
Диапазон 9..15 принадлежит закреплённому Codex 0.160.0 tungstenite fork, а не
является заявлением поддержки всего диапазона RFC 8..15.

Response связан с фактическим request: unsolicited extension запрещён;
отсутствие extension означает отказ сервера от compression и допустимо.
`client_max_window_bits` разрешён только при его наличии в offer и не превышает
явный offer bound. Явный `server_max_window_bits` требует такой же либо меньший
response bound; предложенный `server_no_context_takeover` требует подтверждения.
RFC допускает дополнительные известные server/client no-context ограничения
и server window без соответствующего offer; это не разрешает произвольные
extensions. Любой subprotocol остаётся запрещён. Header negotiation сохраняется,
compressed frames передаются непрозрачно и побайтно, без decompression в gateway.
Downstream HTTP101 сначала сериализуется целиком в буфер не больше действующего
`MaximumHeaderBytes` и 64KiB, затем передаётся одним bounded Write с прежним
deadline. Переполнение отклоняется до первого downstream Write; credential bytes
буфера очищаются. Это сохраняет те же wire headers, но не разбивает handshake на
десятки крошечных TLS records, способных сработать как slow-read attack в
закреплённом SDK. Проверка byte equality и overflow не заменяет живое доказательство
обмена frames и завершения хода через WebSocket.
Прежние exact CONNECT/host/path/method/SNI/CA, ProviderAccess, DNS/public-IP,
NetworkPolicy, resource limits, idle/write/shutdown и cancel/join проверки
остаются обязательными; extension не выдаёт WebAccess или новый destination.

Для точных provider Responses routes HTTP-ответ200 с единственным корректным
`Content-Type: text/event-stream` получает `WriteTimeout` на каждый socket
Write, а не на полную длительность активного SSE. Отдельный `IdleTimeout`
ограничивает каждое upstream body Read; idle и остановка lifecycle отменяют
upstream transport и закрывают поток в прежних bounded shutdown границах.
Значения timeout policy не увеличиваются. Другие provider ответы, неизвестные
Content-Type и произвольные non-provider/non-SSE paths сохраняют прежний
write deadline; stream diagnostics не содержат headers, body и raw errors.

Первичные источники: Codex
[`rust-v0.160.0 websocket_config`](https://github.com/openai/codex/blob/rust-v0.160.0/codex-rs/codex-api/src/endpoint/responses_websocket.rs#L514-L520),
его pinned tungstenite
[`4fffad30 default offer`](https://github.com/openai-oss-forks/tungstenite-rs/blob/4fffad30fe373adbdcffab9545e9e9bf4f2fc19f/src/handshake/client.rs#L400-L426),
[`supported windows`](https://github.com/openai-oss-forks/tungstenite-rs/blob/4fffad30fe373adbdcffab9545e9e9bf4f2fc19f/src/extensions/compression/deflate/config.rs#L33-L43)
и [RFC7692 §7.1](https://www.rfc-editor.org/rfc/rfc7692.html#section-7.1).

## Многоуровневая межсервисная авторизация

mTLS подтверждает transport peer, но не заменяет обязательный bearer token,
подписанный authorization context, permission check или replay protection.
Client adapter явно собирает все принятые слои:

1. проверяемый TLS с точным server name и доверенной CA;
2. workload identity вызывающей стороны;
3. обязательный application credential;
4. точный audience, caller, actor class, полный метод и permissions;
5. correlation, expiry и replay state, если они входят в policy.

Сгенерированный RPC permission проверяется тестом против исполняемого consumer.
Доменное право и capability не заменяют transport permission: например,
`platform.stt.transcribe` преобразуется сервисом в `stt.transcribe`, но policy
не должна выдавать доменный псевдоним вместо точного transport permission.
Успешная проверка подписи verifier сама по себе не доказывает, что доменный
consumer принимает выданный контекст.

Отказ workload-local issuer/resolver классифицируется отдельно от отказа в
аутентификации. `PermissionDenied` и `Unauthenticated` закрыто отклоняются без
повтора. `Canceled`, `DeadlineExceeded` или `Unavailable` от authority-
зависимости при ещё живом контексте вызывающего запроса являются временной
недоступностью: client adapter может выполнить ровно один ограниченный по
времени повтор получения proof до открытия business RPC. Исчерпанный контекст
вызывающего запроса не повторяется. Такой отказ gateway возвращает как
retryable `503 UNAVAILABLE`, а не как `401`; реальная отмена входящего запроса
остаётся отдельным `499 CANCELLED`. После открытия business RPC скрытый повтор
команды запрещён.

Credential не передается по незашифрованному соединению. Для gRPC
`PerRPCCredentials` требует transport security. Kubernetes readiness workload
проверяет только workload-local issuer/verifier sidecar и прямую
инфраструктуру. Полный межсервисный auth path проверяют рабочий RPC и отдельный
diagnostic-контур; упрощённый незащищённый обход для них запрещён.

Локальная готовность issuer не подтверждает доступность пользовательского
действия. Такая проверка требует свежего authority пользователя и того же
producer/credential/egress пути; результат ограничивается сроками authority,
конфигурации и credential. Для платного внешнего действия diagnostic использует
документированный небиллинговый read path, явно не подменяя им live acceptance.
Контейнер аудио проверяется полным декодером с ограничениями времени, объёма
и фактически декодированных samples до отправки провайдеру. MIME и duration
из metadata не являются доказательством; decoder не получает сетевые протоколы
или право открывать произвольные ссылки из контейнера.

После криптографической проверки credential сохраняет и передаёт в доменное
решение его неизменяемые `purpose`, `producer_id`, workload/SPIFFE, полный
метод/operation и generation. Operation profile сравнивает каждое из этих
полей с закрытым реестром: совпадение workload не позволяет использовать
credential другого producer или purpose. Обобщение нескольких producer/purpose
в один «доверенный workload» запрещено; readiness проверяет тот же
producer-specific путь.

Worker/application grant не может быть разрешением на claim для всего проекта.
Он неизменяемо связывает точные workload/SPIFFE, audience, полный метод,
permission, organization/project, session, turn, attempt, дайджест неизменяемого
входа, поколение credential и ограниченные JTI/fence. Resolver перечитывает
авторитетный незавершённый граф перед выпуском свежего proof. Renew/complete
повторяют ту же связку; terminal/cancel/retry/expiry атомарно отзывают прежний
grant. Идентификаторы из полезной нагрузки RPC не расширяют область grant.

Ревизия выпуска короткоживущего grant и поколение его credential являются
разными полями. Ревизия монотонно меняется при каждом штатном обновлении токена
и используется для защиты от отката. Поколение credential выводится из точного
доверенного ключа, остаётся неизменным при таком обновлении и связывает claim,
renew и complete одной работы. Ротация ключа меняет поколение и закрыто
отклоняет продолжение работы, заявленной предыдущим credential.

Локальный signer связывает полный key ID с точными workload и поколением,
а не только с совпавшим префиксом. Его readback проверяет подпись и весь
назначенный сервером набор identity claims. Добавление workload одновременно
охватывает закрытый signer registry, индивидуальные ключи fresh install,
публичный trust потребителя, issuer profile, PostgreSQL LOGIN/CONNECT/SET,
реестр доставки, точные Secrets/RBAC и оба направления сетевого пути.
Проверки итоговых профилей сохраняют изоляцию optional consumer; наличие
только декларации операции либо Secret mount не доказывает рабочую выдачу.

Ресурс, который выдаёт полномочия либо управляет исполнением, не изменяется
универсальным CRUD. Специализированная команда назначает owner и начальное
состояние на сервере, проверяет разрешённое для назначения подмножество и
запрещает самовыдачу/самоповышение. Обычная project permission не разрешает
жизненный цикл чужого owner; исключение требует отдельной административной
permission и собственного пути аудита.

Транспорт, verifier и домен используют разные модели. Общий verifier
возвращает нейтральные проверенные утверждения; преобразование в доменный
principal выполняет адаптер сервиса после всех транспортных проверок.

## Строгая проверка подписанных данных

Подписанные документы и токены разбираются до семантического использования:

- формат, размер, число сегментов и структура JSON/Proto ограничены;
- алгоритм, `typ`, `kid`, `crit` и защищённые заголовки проверяются по закрытым
  множествам без вывода алгоритма из входных данных;
- неизвестные и повторные поля отклоняются;
- ключ выбирается только по точной паре идентичности и `kid`;
- подпись, issuer, аудитория, subject/caller, метод, разрешения, временные
  границы и транспортная идентичность проверяются как одна операция;
- ограниченная ошибка не содержит токен, утверждения, координаты ключа или
  диагностику криптографической библиотеки.

Криптографические примитивы реализуются поддерживаемой библиотекой. Проектный
код задает строгую обёртку протокола, но не пишет собственную JOSE/TLS
криптографию поверх низкоуровневых примитивов.

## Монотонное подписанное служебное состояние

Для распространяемого JWKS, манифеста доверия, снимка политики и аналогичного
защищённого состояния различаются:

- ревизия исходной публикации;
- ревизия вложенного набора ключей или политики;
- поколение сертификата/цепочки подписанта, если она меняется независимо.

Изменение любой подписываемой части выпускает новую монотонную исходную
ревизию. Изменение без увеличения ревизии и откат запрещены.

Publisher:

- при genesis новой установки создаёт материал только через CAS=0 на полном
  KV path из immutable target registry этого exact release render;
- после genesis обновляет только уже созданный точный ресурс через versioned
  CAS;
- не имеет wildcard, `delete`, произвольного `create` или доступа к
  несвязанным секретам;
- использует compare-and-swap по версии ресурса;
- после записи выполняет точное криптографическое контрольное чтение;
- не начинает использовать новый ключ до подтвержденной публикации и
  завершения окна распространения.

Перед первой внешней CAS publisher фиксирует durable rotation intent.
Нормальный граф `PREPARED -> DELIVERING -> DELIVERED -> PROMOTED -> RETIRED`
однонаправленный; `ABORTED` разрешён только из `PREPARED`. После начала
доставки crash, неизвестный ответ и пропущенный reader требуют продолжения того
же UUID, а не нового намерения. `PROMOTED` требует точный полный набор readback,
после него выдерживается ограниченное overlap-окно. Следующий `CURRENT` обязан
быть прежним полностью распространённым `NEXT`; пропуск source revision и
параллельная ротация закрыто отклоняются.

Historical predecessor для следующей key CAS разрешается только по exact
immutable publication provenance: source revision и snapshot digest связываются
с сохранёнными publication input digest, registry digest и фактической фазой.
Пересчитывать прежний input из текущих policy/manifest bytes, подставлять
предполагаемую фазу или использовать wildcard/latest lookup запрещено. Смена
policy, manifest и следующая normal rotation после `RETIRED` продолжают один
forward-only граф через этот авторитетный read path.

Verifier хранит принадлежащие целевой стороне верхнюю принятую ревизию и хэш
вне эфемерного тома pod. Состояние переживает перезапуск и обновляется
атомарным CAS между репликами. Вызывающая сторона не может создавать, удалять
или изменять эту отметку. Пустой локальный снимок не разрешает принять более
старое состояние.

Для versioned JWK keyset эта отметка включает неизменяемую историю
`generation → kid + RFC 7638 thumbprint/public-key digest + role`. История и
retired union обновляются одной транзакцией с fence и audit. Исчезнувший
`PREVIOUS` считается retired и не может появиться снова; retired key identity
не переиздаётся под новым generation. Genesis выполняет только отдельная
controller/migrator identity через явный single-winner protocol с точным
readback. Отсутствие fence, history или genesis audit в уже существующей среде
не является разрешением «первого запуска» и закрывает verifier readiness.

При кратком сетевом отказе обновления JWKS либо подписанного control-plane
снимка verifier может использовать только последний полностью проверенный
снимок не более 30 секунд от исходного server-owned `accepted_at` подтверждения.
Ошибки refresh, повтор receipt/JTI и рестарт не продлевают это окно. Обычный
context сохраняет exact TTL30, но его эффективные полномочия отдельно связаны
с immutable исходным receipt/deadline; новый receipt не оживляет старый token.
Continuation наследует минимум parent/own deadline. Истечение окна закрывает выдачу новых
полномочий и проверку новых токенов.

Last-known-good разрешён только для транспортной недоступности Kubernetes API,
JWKS publisher или control-plane readback. Повреждение подписи, digest mismatch,
rollback, повторное использование retired key identity, конфликт ревизии,
истечение ключа, certificate либо grace-периода немедленно закрывают
авторизацию и readiness соответствующего verifier; предыдущий снимок в этом
случае не используется.

Защищённый delivery readback требует одновременно exact mTLS peer и
application credential, связанный с producer/purpose/workload/SPIFFE/full
operation/permission/organization/project/delivery/generation и bounded TTL.
Issuer сохраняет durable issue/audit/revocation state, а consumer и readiness
используют тот же путь: локально успешная JWS-проверка не заменяет online
owner-readback exact issue row, credential digest и `revoked_at IS NULL`.
Пользовательский artifact download не выдаёт direct
object-store bearer URL: gateway повторно аутентифицирует actor у transport
provider, сверяет membership и полный tenant/session/turn/artifact lineage,
фиксирует one-time consumption либо revocation и не журналирует credential.

## Проверяемое контрольное чтение и повтор служебного изменения

Leader election координирует controller replicas, но не назначает доменные
grants и не заменяет authoritative attempt/fence. До запуска второго Pod
проверяют, что прежний binary действительно участвует в том же протоколе;
иначе его сначала drain/join. Exact shared Lease принадлежит deploy: runtime
не создаёт и не удаляет его, а replacement UID закрыто отклоняет. При потере
лидерства worker отменяется и join завершается до освобождения lock либо
используется естественный expiry без раннего release. Rollback не возвращает
старый holder/transition. Readback доказывает actual holder UID serving Pod,
а не выводит единственного активного контроллера из числа Ready replicas.

Состояние контрольного чтения не принимает ревизию, хэш, поколение или
произвольный хэш proof от вызывающей стороны как доказательство фактически
обслуживаемого состояния. Точная идентичность workload/role выводится из
транспортной идентичности или идентичности сессии. Значения состояния
разрешаются на стороне сервера из неизменяемого закреплённого намерения, а
криптографическое владение и обслуживаемое состояние проверяет независимая
граница до выдачи одноразового неизменяемого подтверждения. Publisher не может
выпустить подтверждение потребителя, записать защищённое контрольное чтение
или сам подтвердить собственную публикацию. Продвижение блокирует закреплённое
намерение и полный набор подтверждений/контрольных чтений в одной транзакции.

Если proof владения требуется по сети, verifier сначала выпускает
принадлежащий серверу устойчивый одноразовый challenge через отдельную
версионированную точку. Запрос не задаёт workload, role, поколения, аудиторию,
nonce или TTL. Challenge до ответа сохраняется через CAS с точным закреплённым
намерением, транспортной идентичностью, JTI/хэшем удостоверения, назначением,
поколением/thumbprint ключа, ограниченным TTL, ключом идемпотентности и
каноническим хэшем запроса. Поглощение challenge и неизменяемое подтверждение
выполняются атомарно. Точная повторная попытка после потерянного ответа
возвращает сохранённый challenge/подтверждение; другой хэш, конкурентное
повторное использование, перезапуск либо смена реплики не позволяют второй
эффект.

Readback material ротируется с overlap, превышающим задержку projected Secret
и бюджет повторного startup. Idempotent retry подписывает evidence от времени
server-issued challenge, поэтому несколько реплик не создают разные digest для
одного challenge. Неоднозначный `Unavailable` повторяется ограниченно тем же
запросом; иная ошибка закрыто останавливает активацию.

Конкурентный consume одного challenge выполняется в `SERIALIZABLE` transaction.
Только PostgreSQL `40001 serialization_failure` повторяется ограниченно с новой
transaction и неизменным idempotency payload. Локальный consumer считает UDS
authority доступным только после состояния gRPC connection `READY`; публикация
пути socket либо созданный `ClientConn` сами по себе readiness не доказывают.
Ожидание ограничивает lifecycle/startup context вызывающего workload и его
Kubernetes startup probe, а timeout отдельной dial attempt не подменяет общий
startup budget.

High-watermark хранит последний проверенный receipt, но не привязывает exact
snapshot к нему навсегда. После pod replacement тот же source revision и digest
можно подтвердить новым неистекшим receipt; регрессия generation/revision и
смена digest без signed forward history остаются запрещены.

Readiness нескольких replica проверяет текущий свежий receipt общего workload
high-watermark для exact snapshot, а не локальный receipt отдельного pod.
Readiness query получает отдельный точный набор `StrictNamedArgs`: параметры
activation/history в него не передаются.

PostgreSQL LOGIN principals authority остаются `NOINHERIT`. Пул обязан не
только выполнить проверенный `SET ROLE` после подключения, но и подтвердить
точную capability-роль перед каждой повторной выдачей соединения. Сброшенная
или неожиданно изменённая роль восстанавливается только из ожидаемого LOGIN
principal; иная session identity закрыто отклоняется.

Readiness проверяет write path собственной capability: issuer резервирует
authority proof, verifier резервирует authorization context. Выдавать одной
capability доступ к replay-таблице другой capability ради общей проверки
готовности запрещено.

Удостоверения разных назначений control-plane не переиспользуются.
Удостоверение restore controller/ключ ACK и обычное удостоверение
readback/ключ владения имеют разные явные `typ`, единственную точную аудиторию,
доверие к подписанту, пути доставки и жизненный цикл. Токен с несколькими
аудиториями, повтор между аудиториями, совпавший SPIFFE workload и разрешающий
запасной путь не заменяют проверку назначения. Каждый снимок доверия имеет
собственные `CURRENT/NEXT/PREVIOUS`, верхнюю принятую отметку,
криптографическое контрольное чтение обслуживаемого состояния и готовность.

Исполняемый процесс не подключается к PostgreSQL через общую capability-роль
`NOLOGIN`. Нужен точный несуперпользовательский `LOGIN` principal с минимальным
членством и явным `SET ROLE` при `NOINHERIT`. Fresh install создаёт закрытый
реестр principals, генерирует независимые пароли, передаёт их одноразовой
reconciliation Job через Kubernetes Secret и проверяет фактические роли до
миграций и запуска runtime. TLS использует `verify-full`, точные SNI/CA и
NetworkPolicy. Ротация выполняется отдельной owner-approved installation
revision с новым Secret, повторным reconciliation/readback и управляемым
rollout; скрытого runtime controller учётных данных нет.

Независимый verifier подписанного снимка не получает ключ доверия к его
подписанту из того же подконтрольного publisher канала. Отдельный владелец
доставляет точный открытый JWK/сертификат корня и его закреплённый fingerprint
RFC 7638 независимо от подписанного ограниченного пакета
`CURRENT/NEXT/PREVIOUS`. Fingerprint без открытого ключа не позволяет проверить
подпись; открытый ключ из того же изменяемого Secret, что и JWS, не является
начальным доверием. Verifier проверяет точные `kid`/fingerprint/открытый ключ,
затем корневой JWS, подписант снимка и только затем JWS снимка. Ротация корня
использует ограниченное перекрытие: доверенный старый корень подписывает точный
новый открытый ключ и predecessor, новый корень доказывает владение встречной
подписью, а целевая сторона хранит верхнюю принятую исходную ревизию/хэш.
Пропущенная перекрёстная подпись, откат, изменение без увеличения ревизии или
разрыв отклоняются. Назначение, аудитория, конфигурация и верхняя отметка не
переиспользуются между restore и обычным readback. Готовность проверяет реально
обслуживаемое криптографическое контрольное чтение, ротацию, пропущенное
обновление и повторное присоединение от принадлежащей целевой стороне опорной
точки.

`NOLOGIN`, отзыв членства и смена пароля не прекращают уже открытую сессию
PostgreSQL. Поэтому каждая привилегированная функция, путь чтения RLS и проба
готовности связывают неизменяемый `session_user` с устойчивыми
поколением/статусом и удерживают строку идентичности до завершения оператора
либо транзакции. Вывод из обращения сначала фиксирует на стороне сервера
ограждение `RETIRED`, затем выполняет `NOLOGIN`, отзыв членства, ротацию и
ограниченное дренирование/завершение. Прямое право на таблицу не может обходить
ограждение: каждое чтение и изменение защищённого состояния либо выполняется
через API `SECURITY DEFINER` с точной сигнатурой и той же проверкой
`session_user`, либо защищено `FORCE RLS`. Список проверяется по фактическим
правам, включая уже открытые сессии, а не только по атрибутам начального
principal.
Если действие первым захватило ограждение, оно может зафиксироваться до вывода
из обращения; если первым зафиксирован вывод из обращения, действие и его
повторная попытка закрыто отклоняются. Аварийное завершение действия освобождает
блокировку, после чего вывод из обращения завершается, а повторная попытка
видит `RETIRED`.

Общая issuer/verifier capability не является row ownership. Для watermark и
replay registry связывает LOGIN с exact workload/purpose/generation; RLS
использует эту связь и удерживает identity row lock. Прямые DML права требуют
дополнительного закрытого enforcement тех же transition invariants: свежий
независимый snapshot receipt и owner history, запрет уменьшения revision,
неизменяемость reservation и server-owned минимальный retention перед delete.
Одной проверки `IF`/`WHERE` в SQL-запросе приложения недостаточно, если DB-роль
может обойти её прямым UPDATE. Необходимы узкий защищённый SQL API либо
обязательные RLS/trigger guards; runtime не получает их изменение и TRUNCATE.

Reconciliation Job является installation-компонентом, а не постоянным runtime
controller. Она получает только bootstrap credential и закрытый Secret с
паролями известных principals, не принимает имена ролей через RPC и завершается
до запуска workloads. Runtime principal не получает `CREATEROLE`, `ADMIN
OPTION` или право менять пароль другого principal.

Одноразовые подпись/JTI не отменяют семантическую идемпотентность изменяющего
состояние RPC. Одна устойчивая CAS-транзакция хранит ключ идемпотентности,
канонический хэш запроса, JTI и полный принятый результат/подтверждение. Точная
повторная попытка после потерянного ответа возвращает сохранённый результат
без повторного эффекта; тот же ключ либо JTI с другим хэшем является инцидентом
повтора/безопасности. Координатор нескольких реплик хранит канонические записи
каждого принятого элемента, достаточные для детерминированного восстановления
частичного набора после смены лидера; хэш либо количество без состава набора
недостаточны.

Внешняя операция без документированной провайдером идемпотентности не становится
безопасной для повтора от локального idempotency key. После возможной отправки
тайм-аут, неполный ответ, потеря completion receipt и истечение lease переводят
попытку в устойчивый `UNKNOWN_OUTCOME`; автоматическая повторная отправка
запрещена. Повтор допустим только при доказанном отсутствии внешнего эффекта
либо через сверку точного provider receipt. Completion связывается с конкретными
lease, fence и поколением, а срок внешнего вызова оставляет время для записи
исхода. Это правило одинаково для сообщений, почты и остальных write adapters.

Один вызов метода SDK не доказывает одну сетевую попытку: встроенные повторы
по `Retry-After`, транспортные повторы и перенаправления проверяются отдельно.
Если owner разрешил только одну отправку, adapter явно отключает эти повторы
и не выполняет автоматический read/recreate после неоднозначного ответа.
Проверка использует настоящий ограниченный HTTP/TLS transport с подсчётом
запросов при `429`, `503` и потере ACK; fake client не доказывает эту границу.
Контрольный тест штатного SDK должен воспроизвести повтор, иначе оснастка
может скрывать причину дефекта. Последующий `GET 404` не доказывает отсутствие
ещё выполняющегося удалённого `Create` и не закрывает неизвестный material receipt.
Использованный SDK client с внутренними atomics/locks не копируется: отдельный
purpose request builder сохраняет точные TLS/auth pins и общий rate limiter,
не меняя общий client параллельных consumers.

Завершённый успешный HTTP ACK с недопустимым body не классифицируется как
потеря сетевого ACK: owner сохраняет отдельный terminal rejection и bounded
witness без raw body. Повторное чтение не принимает исправленный ACK либо иной
UID для того же intent. Истечение lease или crash без completion не доказывает
ни транспортную ошибку, ни отсутствие captured rejection. Следующее observation
допускается только после durable classified outcome каждого прежнего attempt;
unreported outcome остаётся закрытым. Worker сообщает transport-lost-ACK только
после cancel/join исходного запроса, а не по одному сигналу deadline.

Монотонная история защиты и отозванных pins привязывается к проверенной корневой
identity ресурса, а не только к его переименуемому ref. Новый alias того же
ClusterUID/NodeUID не начинает историю заново, не снимает protected names и не
восстанавливает отозванный key либо поколение. Для проверки недостаточно сравнить
текущий файл: owner читает принятую persistent историю всех aliases.

## Очистка materialization при позднем producer

Удаление материализованного объекта завершается только после устойчивого
запрета его повторного создания. Один `NotFound` либо проверка отдельного
маркера перед `Create` оставляет гонку между запросами. Для объектов с
детерминированным именем это имя остаётся занято immutable tombstone без
material; mutable pending-объект заменяется таким tombstone через exact
UID/resourceVersion CAS без промежутка удаления и повторного создания.

Если immutable credential приходится удалить с exact preconditions, поздняя
замена под прежним именем получает новый проверенный descriptor и отдельную
owner cleanup task. Она не удаляется по старому descriptor. Terminal receipt
хранит также обнаруженный descriptor до ответа и возвращает ту же пару после
потери ACK, последующей очистки замены и перезапуска. Отсутствие объекта без
маркера требует отдельного CAS Create; оно не разрешает удаление объекта,
появившегося позднее. Локальные workers входят в cancel/join, а запрет эффекта
удалённого producer переживает перезапуск verifier и materializer.

Намерение materialization и путь компенсации владелец фиксирует до внешнего
эффекта. Ошибка компенсации оставляет устойчивую cleanup task. Tombstone и
receipt не содержат credential bytes, user code или персональные данные;
сборщик мусора не может удалить их, вновь открывая имя для старого producer.

Для повторной cleanup attempt текущий task/grant не подменяется origin.
Подписанный digest запроса отдельно связывает устойчивый origin первого
выполнения того же immutable target и текущую attempt. Broker сохраняет
receipt с обнаруженным descriptor сначала под origin, затем под текущей
identity. Successor наследует origin только при неизменном target; новый
snapshot получает новый origin. Legacy lookup ограничен назначенным owner
диапазоном не более 32 поколений одного task и точным target digest.
Несовпадающие обнаруженные descriptors закрыто отклоняются.

Доказательство отсутствия эффекта допускается только для проверенного CAS
расхождения до записи fence. Потерянный ACK, общий timeout, повреждённый либо
чужой объект не являются таким доказательством. Они требуют readback того же
устойчивого origin без удаления receipt или повторного угадывания результата.

## Ротация, пропуск обновлений и однонаправленное восстановление

Клиентский digest, ETag или owner attr не доказывает content CAS, если штатный
конкурирующий writer может изменить bytes, сохранив эти атрибуты. Компенсация
credential требует сравнения точного server-owned содержимого/версии атомарно
с изменением; timestamp, read-before/write-after и повторный readback не заменяют
эту границу. Неподдерживаемый провайдером CAS закрывает mutation, а не расширяет
права на metadata либо bucket.

JSONPatch UID/resourceVersion/full-spec CAS одного Kubernetes workload не является
транзакцией с Secrets/PVC: ссылка по имени не pin-ит UID. Временная immutable auth
revision требует отдельного контроля writers, exact resource receipts и
readback обслуживаемого Pod/route. Возврат ссылки, Ready, store ACK и общий 403
не доказывают отзыв credential: нужен точный отрицательный authentication probe.
Неизвестный эффект сохраняет origin/inputs и не разрешает новый ключ или retry.

Пустота одноразовой QA области не выводится из имени identity/run. Если контракт
требует свежую область данных, её prefix связывается с immutable operation nonce,
а current objects, versions и delete markers проверяются до credential grant.
Неполный/truncated/неверный scope либо outage не означает пустоту. Начальный proof
принадлежит exact origin; rejoin после собственных effects не превращает поздние
own writes в начальную коллизию и не выдаёт доступ к namespace другой операции.

При переносе legacy metadata snapshot digest, registry digest и hash входа
публикации не взаимозаменяемы. Недостающую историческую связь разрешается
добавить отдельной owner-owned записью только после сверки полного preimage
с immutable publication input hash. Caller-supplied digest, новый текущий
policy или догадка по revision такую связь не доказывают. Исправление не
переписывает published history, ключи и revocation/replay boundaries.

Ротация является протоколом, а не заменой файла. Он обязан закрывать:

- независимую смену ключа авторизации и сертификата подписанта;
- временное перекрытие старого и нового проверочного материала;
- аварийное завершение до и после публикации;
- истечение прежнего подписанта до восстановления publisher;
- пропуск одного или нескольких промежуточных обновлений verifier;
- изменение без увеличения ревизии, реальный откат и разрыв истории.

Историческая подпись может проверяться в доказанный момент публикации только
для подтверждения уже принятого predecessor. Текущий publisher одновременно
обязан иметь действующий подписант. Новая публикация криптографически
связывается с ранее принятым хэшем.

Если транспорт хранит только последнее состояние, подписанный документ несет
ограниченную историю ревизий/хэшей либо другое доказательство пути до
принадлежащей целевой стороне опорной точки. История:

- входит в подписываемую полезную нагрузку;
- имеет строгий порядок и уникальные ревизии;
- содержит непосредственного predecessor;
- позволяет повторное присоединение только по точной паре ревизии/хэша;
- закрыто отказывает, если цель отстала дальше утвержденного окна.

Ручное удаление верхней отметки, обнуление ревизии или публикация
неподписанного начального снимка не являются восстановлением.

## Применение immutable impact plan

Readback и quiesce Deployment проверяют весь owner lineage Pod/ReplicaSet
до классификации активности. Исторический `Failed|Succeeded` исключается из
числа действующих Pod только при полном подтверждении `terminated` каждого
regular/init/ephemeral контейнера. Отсутствующие, смешанные и неизвестные
статусы остаются блокирующими; чужой terminal Pod не скрывается фильтром.
История при этом не удаляется. При удалении собственного config Secret такой
terminal consumer игнорируется только внутри доказанного owner graph уже
восстановленного Deployment; ссылка чужого или неизвестного consumer
блокирует удаление. Одна фаза Pod без container/owner proof не является join.

Восстановление поставки не возвращает доказанно опасный startup path или уже
отозванное массовое право. Если прежний образ не работает с суженными правами,
компонент остаётся остановленным до отдельного forward recovery безопасной
версии; остальные компоненты восстанавливаются только по своим exact
UID/spec/storage commitments. Такое аварийное состояние не объявляется
готовым релизом или успешной проверкой доступности. Recovery journal связывает
исходный apply intent, exact план и сохранённые pins; неизвестный write сначала
разрешается наблюдением, а не переотправкой. В recovery material сохраняются
только изменённые публичные значения: неизменённые env/Secret references и
полные PodSpec туда не копируются. Неизвестный удаляемый build knob или shell
init, который мог бы скрывать credential, закрыто отклоняется до записи плана.

План изменения зависимостей фиксирует точные исходные версии и дайджесты,
но не сохраняет отозванные полномочия. Владелец повторно проверяет текущую
source/consumer authority, admission и runtime policy перед эффектом и перед
выдачей сохранённой квитанции. OCC каждого выбранного потребителя проверяется
отдельно; прежние immutable RuntimeRevision не переписываются.

Metadata binding не доказывает применение исполняемой зависимости. Успешный
item связывает фактически созданную immutable версию и изменённый binding с
durable outcome в одной транзакции. Если все выбранные потребители группы
отклонены, промежуточная версия и её событие откатываются вместе; новая
версия без успешного потребителя не остаётся побочным эффектом плана.

## Организационные runtime-ресурсы и показ секрета

Область образа, окружения и секрета задаёт владелец состояния: закрытый
`ORGANIZATION` требует точную организацию и отсутствие проекта, `PROJECT` —
точную организацию и проект. Пустая либо неизвестная область не означает
платформенный ресурс. Один tuple проверяется в owner query, списке, курсоре,
событийной проекции, terminal receipt, encrypted staging и runtime projection.
Существующий ресурс сначала разрешается в текущей owner boundary, затем
проверяются version, idempotency и replay. Специализированная организационная
команда не принимает caller-assigned организацию; проектный credential не
может переиспользоваться для неё. Организационные каталоги не добавляются
в проектные массивы, а отзыв доступа очищает их отдельную проекцию.

План оценки влияния и каждый его потребитель несут полный immutable owner
snapshot, включая окружение без agent binding. Scope/org/project в selection
являются ожидаемым состоянием для сравнения, не источником authority. Receipt
повторно связывается с той же областью, организацией, проектом и версиями.
Изменение протокола immutable snapshot выполняется forward-only server-owned
поколением плана: старый план и его idempotency replay закрыто отклоняются,
а не дополняются областью, выведенной из пустого project. Старые snapshots
не переписываются. Повторная подготовка после авторитетного fresh read требует
нового semantic key и отдельного подтверждения; неизвестный исход публикации
сначала согласуется со штатным опубликованным receipt.

При восстановлении образа увеличение recipe generation атомарно создаёт
новую неизменяемую managed revision и её точное provenance mapping. Сборка,
допуск и план влияния нового поколения не используют mapping прежнего
поколения даже при совпадающем тексте Dockerfile. Исторические mapping и
артефакты не переписываются; повтор receipt не создаёт очередное поколение.
Область такого восстановления разрешается по существующему recipe и mapping,
а не по отсутствию project в запросе. Организационный history/impact read не
расширяет generic create/update/copy/detach на организационные ресурсы.

Fresh OIDC purpose для показа секрета связывает scope, organization, project
и secret ref, но не выдаёт доменных полномочий. Gateway сначала читает точную
metadata у владельца, затем атомарно расходует совпадающий одноразовый purpose
и заменяет browser session обычной. Owner повторно проверяет actor, текущий
доступ и свежесть до выдачи secret effect grant. PROJECT требует совпадающий
project header; ORGANIZATION запрещает его. Renewal не продлевает purpose,
а другая область, организация, секрет либо replay не достигают plaintext.
Значение не сохраняется в browser storage; ответ всегда запрещает кэширование.

У каждого immutable Secret effect имеется назначенный сервером закрытый вид
работы. Общий immediate recovery и fenced draft recovery не маршрутизируются
через `NOT_FOUND` или распознавание prefix. Unknown work kind закрыто
отклоняется; runtime не исправляет устаревшие annotations автоматически.
Retirement остаётся видимым после потерянного cleanup ACK. Новый exact DELETE
intent не подтверждается старым ACK; повтор KEEP не создаёт audit/event и не
переписывает `updated_at`.

## TLS и доставка секретов

Если контракт материализованного дерева требует точных прав, режим создания
не считается доказательством: umask может его сузить. Единственный writer до
startup barrier назначает права через открытый descriptor внутри confined
root и проверяет фактический режим, включая каждый вложенный каталог.
Ошибка назначения прав закрывает публикацию manifest и очищает частичное
дерево. Нельзя исправлять это изменением process-wide umask или ослаблением
проверки immutable/read-only дерева.

Секреты, закрытые ключи, токены и учётные данные брокера доставляются только
через проверяемый TLS:

- на стороне сервера TLS включается до перевода клиентов на HTTPS;
- клиент проверяет точный SNI/hostname и публичную CA;
- `skipTLSVerify`, незашифрованный запасной путь и доверие произвольному
  системному CA
  запрещены для внутреннего security path;
- значение секрета не помещается в манифест, журнал, метрику, трассировку или
  вывод CLI;
- workload получает только минимальный набор ключей через отдельный локальный
  для пространства имён граф аутентификации.

Installation CA выпускает точные server/client certificates по закрытому
реестру профилей, `common_name`, SAN и EKU. Installer материализует static
Kubernetes Secrets; runtime publisher обновляет только зарегистрированные
dynamic Secrets через exact `resourceNames` RBAC и монотонную generation.
Render, startup и readback проверяют разрешённые имена, EKU, TTL, SNI и
фактически обслуживаемый путь mTLS.

Projected secret file считается допустимым только при полном совпадении
следующего контракта:

- volume и container mount имеют `readOnly: true`;
- mount подключён только к тому контейнеру, которому принадлежит credential;
- provider создаёт regular file с точным режимом `0444`, когда драйвер не умеет
  назначить UID/GID non-root workload;
- приложение принимает только exact `0400`, `0440` или `0444`, ограничивает
  размер, не разрешает symlink выйти из mount boundary и отклоняет любые права
  записи/исполнения;
- путь, metadata и содержимое credential не попадают в логи и внешние ошибки.

Если документ конфигурации и credentials поставляются одним обновляемым
Secret, consumer читает их из одного закреплённого поколения AtomicWriter,
а не разрешает `..data` отдельно для каждого файла. Обслуживаемый snapshot
заменяется целиком только после строгой проверки и durable revision/digest
watermark. Ошибка загрузки или rollback закрывает новые операции; старый
snapshot не превращается в обход проверки свежести у авторитетного владельца.
Mount с `subPath` не подходит для этого lifecycle, поскольку не получает
обновления Secret.

Projected ServiceAccount token проверяется отдельным API. Kubelet вправе
публиковать его с mode `0640` как root-owned либо принадлежащий UID/GID
non-root процесса из-за Pod `fsGroup`. Во втором случае совпадение владельца и
mode само по себе не доказывает read-only boundary: приложение обязано открыть
точно разрешённый путь с `O_WRONLY` и принять его только при `EROFS`. Успешное
открытие, иной errno, group-write/execute либо выход symlink из mount boundary
приводят к закрытому отказу.

`0444` означает доступность всем процессам только внутри mount namespace
целевого контейнера, а не другим Pod или workload. Добавлять root init
container, копировать secret в writable `emptyDir`, включать group `0` либо
полагаться на неподтверждённое изменение ownership через `fsGroupPolicy`
запрещено. Итоговый render проверяет mode и обе read-only границы.

Переход с незашифрованного транспорта на TLS выполняется системно: сначала
инвентаризируются все
активные клиенты, затем им доставляется CA и точный egress, после этого
переключается серверный listener и последовательно проверяются соединение,
аутентификация и согласование секретов. Исправление только одного нового
клиента при поломке существующих потребителей запрещено.

## Ротация TLS

Обновление Kubernetes `Secret` не доказывает, что процесс начал выдавать новый
сертификат. Для сервера с перезагрузкой во время исполнения задается явный
конечный автомат:

```text
applied -> pending -> reload -> exact peer readback -> applied
```

- последний подтвержденный `applied` сохраняется до успешного readback;
- `pending` записывается атомарно и переживает перезапуск загрузчика;
- после ошибки перезагрузка повторяется, а готовность остается отрицательной;
- контрольное чтение сравнивает фактически выдаваемый конечный DER-сертификат
  с подключённым сертификатом при обязательных проверках SNI, hostname и CA;
- закрытый ключ отдельно проверяется на соответствие конечному сертификату;
- только точное совпадение атомарно продвигает `applied`.

Доверенная CA меняется через overlap:

1. выпускается независимый резервный ключ CA;
2. bundle со старой и новой CA доставляется и проверяется у всех clients;
3. серверный конечный сертификат переводится на новую CA;
4. после завершения перекрытия старая CA удаляется отдельным изменением.

Автоматическая ротация ключа CA без перекрытия запрещена. CA и конечный
сертификат имеют разные жизненные циклы и манифесты.

Та же граница `prepare -> apply -> readback -> commit` обязательна для
подписанных credentials брокера. Локальная генерация account/user JWT и запись
новых permissions не являются применением. Установщик сохраняет предыдущие
user JWT до подтверждения revocation cutoff, сравнивает точное содержимое
Kubernetes Secrets, выполняет bounded rollout брокера и клиентов и только
после этого фиксирует applied revision. Если процесс прерван между любыми
фазами, отсутствие applied revision заставляет повторить materialization и
rollout; пропуск обновления по локальному подготовленному marker запрещён.

## Сетевая изоляция

Политика запрета по умолчанию разрешает только фактические исполняемые пути.

Для каждого межсервисного сетевого consumer итоговый render должен доказывать
одновременно egress источника и ingress назначения. Проверяется объединение
всех выбирающих Pod policies: отдельная allow-policy может расширить допуск
вопреки deny-all. Namespace и workload labels задаются в одном peer (AND),
а отрицательные проверки охватывают чужой namespace/component и соседние
listener ports. Наличие Service, Ready endpoints и исходящего правила само
по себе не доказывает достижимость receiver.

- Правило исходящего трафика без `to`/назначения запрещено для базы, брокера,
  secret publisher, телеметрии и Kubernetes API.
- Исполняемые процессы и задачи миграции получают отдельные назначения и
  учётные данные.
- Агент и системный помощник не получают Kubernetes API, `Role`,
  `RoleBinding` или проецируемый ServiceAccount token. Единственный профиль
  доступа — `NONE`: create, publish, rollback, самонастройка, чтение и новый
  execution закрыто отклоняют любые другие значения до выпуска прав.
  Очистка прежних execution-ресурсов остаётся обязанностью контроллера.
- Внешний SaaS доступен через разрешённый прокси исходящего трафика, если
  точный диапазон IP не является устойчивым контрактом; открытый HTTPS-трафик
  не используется.
- Только зарегистрированный platform egress gateway может получить
  destination-less `TCP/443` как осознанную L3/L4 boundary. До dial он требует
  exact равенство bodyless CONNECT authority, фактического ClientHello SNI и
  immutable policy, запрещает ECH, полностью проверяет server-owned A/AAAA
  snapshot и повторно проверяет каждый literal address. Consumer не получает
  прямой внешний `443`, а gateway не получает application credentials,
  ServiceAccount token и доступ к хосту. В режиме сквозного CONNECT
  сертификат внешнего сервера проверяет потребитель.
- Политика процесса ограничивает штатные подключения. При компрометации
  самого шлюза его проверки FQDN, SNI и DNS, сроки и счётчики не обеспечивают
  изоляцию. Для оценки последствий действуют ограничения контейнера,
  полномочий и объединённые правила сети. Разрешение TCP/443 без назначения
  оставляет доступными адреса, достижимые на этом порту. Служебные ключи,
  проецируемые в Pod шлюза, учитываются при реагировании на инцидент.
  Сверять [матрицу угроз](../../services/external/egress-gateway/README.md#матрица-угроз-и-сценариев)
  и [инструкцию оператора](../runbooks/egress-gateway.md#проверка-сетевой-границы)
  при изменении профиля. Независимая изоляция адресатов после компрометации
  требует отдельного архитектурного решения и согласования владельца.
- Отдельный вход egress для [публичного чтения](../acceptance/network-2519.md)
  принимает только контроллер по TLS с краткосрочной подписью точного GET.
  Внутренний CONNECT для этого профиля завершается на шлюзе. Для явного
  публичного HTTP шлюз может обратиться к порту 80 после проверки адреса,
  с исключением специальных сетей в `ipBlock`. Подмена HTTPS открытым
  соединением запрещена. Источник протокола — подписанный адрес. Пользовательские
  заголовки, реквизиты и cookies не пересылаются. Каждый переход проходит
  повторную проверку действующей аренды, адреса и политики.
- DNS snapshot не живёт дольше минимального авторитетного TTL всей A/AAAA/CNAME
  цепочки. Нижний cache TTL не продлевает этот срок: короткий snapshot не
  кэшируется. Отмена или истечение TTL во время resolution закрывает выдачу;
  producer и consumer используют один resolver и проверку публичных адресов.
- Ответ NOERROR с отсутствующим семейством адресов и SOA завершается после
  проверки всей CNAME-цепочки: единственная SOA класса IN должна покрывать
  конечное имя по границам DNS labels. TTL отрицательного доказательства —
  минимум TTL SOA, SOA MINIMUM и цепочки CNAME — также ограничивает общий
  снимок. Кэшированный ответ доверенного recursive resolver не обязан иметь
  AA=true. SOA из Additional и NS referral без SOA не отменяют следующий
  ограниченный запрос; SERVFAIL, timeout, NXDOMAIN, чужая/невалидная SOA и
  непубличный адрес по-прежнему запрещают выдачу частичного A-only результата.
- Для разрешённого OpenAPI origin смена A/AAAA допускает перекрытие только
  ранее полностью проверенных публичных адресов одного hostname: не более двух
  минут после последнего наблюдения и не более 32 адресов вместе с новым
  снимком. Превышение границы либо ответ с приватным адресом закрыто отклоняется
  без частичной публикации. Producer одновременно обновляет immutable CONNECT
  policy и точную CNI NetworkPolicy; gateway перед каждым dial пересекает её
  IP с новым полным проверенным DNS snapshot. Перекрытие не продлевает DNS TTL,
  не ослабляет ClientHello SNI или проверку CA/hostname у потребителя и не
  применяется к почтовому профилю.
- OpenAPI CONNECT использует отдельный ClusterIP Service с selector точного
  поколения immutable egress-policy. Publisher сначала публикует CNI policy,
  затем закрывает маршрут старого поколения selector нового, после чего
  обновляет Pod template и проверяет полный rollout. Пока новый Pod не Ready,
  OpenAPI вызов получает ограниченный отказ; прежний Pod с устаревшими pins
  не обслуживает запросы через Service. Остальные listener используют свой
  Service и не зависят от переключения OpenAPI selector.
- Опциональный native CONNECT `egress-gateway-native:8085` отделён от public-DNS
  OpenAPI. Только оператор установки задаёт immutable exact hostname443 и
  canonical /32,/128 pins, включая RFC1918/ULA; prompt/Connection не расширяют
  сетевой допуск. Loopback/link-local/metadata/multicast/mapped и широкие сети
  запрещены. Default profile не меняется; неверный optional файл закрывает
  только native listener с общим connection budget. Host/ClientHello SNI и
  проверка CA/hostname потребителем обязательны, fallback отсутствует.
  Новый Service выбирает точный digest поколения,8085 допускает только exact
  AND peer integration-gateway в обе стороны. Проверяют полный desired/live
  union: добавление точных upstream rules не сужает прежнее core исключение
  на443, application-level allowlist остаётся обязательным. Credentials,
  grants, Begin, Human Gate и effect receipts не превращаются в сетевую policy.
  Lifecycle, ручная приёмка и отключение:
  [OPS-DOC-NATIVE-INTEGRATION-EGRESS-2040](../operations/native-integration-egress-2040.md).
- Закрытый Context7 adapter использует тот же owner-managed integration
  CONNECT listener `egress-gateway-openapi:8083`, а не общий SaaS listener
  `8080`. SHIPPED подключение без managed binding участвует в проекции только
  при ACTIVE/enabled connection и точном совпадении key/version/digest с
  текущим enabled definition и immutable shipped registry. Существующий
  managed binding не обходится shipped ветвью: действуют прежние published/
  current revision pins, проверка package/config и обязательного destination.
  До успешного owner DNS/CNI/policy/Service/Deployment readback доступ закрыт;
  credential/configuration values не входят в сетевую проекцию. Отсутствие
  CONNECT origin не разрешает прямой внешний dial, другой listener или URL.
  Свежесть required managed MCP подтверждается реальным owner ledger probe
  `initialize/tools/list`, не `last_test_outcome` и не readiness самого worker.
  CP ставит закрытые Context7 refresh tasks через прежний разрешённый claim RPC:
  active connection, current package/credential и точная пара READ/NONE grants.
  Успех для CONNECTED обновляет только immutable receipt, не configuration/
  connectionVersion. TTL остаётся пять минут. На каждом invocation CP читает
  текущий ledger и сравнивает config/credential/package и обе grant версии с
  неизменной RuntimeRevision; новый receipt не переписывает её input/digest.
  Failure закрывает readiness, а recovery допустим только после собственного
  probe failure с теми же semantic inputs. Disable, revoke, delete и drift не
  исправляются фоновой проверкой. Task origin, predecessor, lease/fence и
  поколения сохраняются; три попытки и устойчивый backoff ограничивают retry.
  Первый/expired proof допускает только ограниченное ожидание собственного
  exact DUE/CLAIMED probe: не более 30 секунд от durable первой attempt,
  без RuntimeRevision, Pod grant и health PASS. Retry/restart не продлевают
  бюджет, другие candidates не блокируются. Missing probe, stale lease,
  failed refresh, drift/revoke и истёкшее ожидание закрыто отклоняются;
  DEGRADED не превращает enabled required dependency в отсутствующий tool.
- Почтовый bridge использует отдельный listener `8082` профиля `email-mail`.
  Он не получает direct outbound: producer из того же version-pinned typed
  mailbox document выводит exact FQDN/port/mode и проверенные публичные IP.
  Runtime policy и CNI `/32`/`/128` pins создаются вместе; destination-less
  mail egress запрещён. Закрытый набор: SMTP `465/implicit`, `587/starttls`,
  POP3 `995/implicit`, `110/starttls`, IMAP `993/implicit`, `143/starttls`.
  Implicit TLS сохраняет проверку ClientHello до dial. Для STARTTLS greeting
  предшествует TLS, поэтому gateway после exact policy/DNS проверки создаёт
  opaque tunnel без TLS termination или разбора почтовых команд. Обязательные
  TLS upgrade, exact hostname/CA и запрет credentials до TLS принадлежат
  email-bridge. Изменение DNS вне pins закрывает доступ до новой согласованной
  проекции; фильтрация небезопасной части ответа и fallback запрещены.
- Отдельный сетевой профиль связывает immutable workload/operation/destination
  с принадлежащим серверу listener и точными CNI selectors; caller header не
  назначает профиль. Readiness и CONNECT возвращают фактически обслуживаемые
  revision/digest/profile. Отрицательная readiness блокирует новые внешние
  действия, а несколько listener сохраняют общий ресурсный и shutdown budget.
- Итоговый render окружения проверяется после всех overlays. Исходная база
  или patch не доказывает результирующую политику: списки могут заменяться
  целиком.
- Разрешенный selector обязан ссылаться на реально принадлежащий компонент и
  достижимый `Service`, а не на предполагаемый pod.
- Read-only pull, staging push, promotion и delete/admin цепочки поставки не
  совмещаются в одном Pod или writable volume. У них разные ServiceAccount,
  transport/application credentials, приватные ключи, NetworkPolicy и
  storage mode; публичный pull не видит внутренние credentials и монтирует
  promoted storage только read-only. Label не заменяет mTLS и scoped auth.
- Build identity не получает promotion credential или egress. Promotion
  принимает только exact digest и bounded подписанный claim admission owner,
  связанный с provenance, SBOM, vulnerability policy/version и проверенной
  signature identity; missing/stale/rejected evidence закрыто отклоняется.
- Обновление установленного компилятора не исправляет stdlib готового Go ELF.
  Security-ревизия проверяет build metadata каждого CLI и при необходимости
  собирает точный upstream module/version закреплённым компилятором. Нижние
  границы зависимостей применяются только к присутствующим модулям через MVS,
  без понижения более новых версий; замыкание проверяется ограниченным числом
  повторов и по итоговому ELF. Неполное замыкание закрыто останавливает сборку.
  Одна security-ревизия согласованно обновляет compiler в Go modules,
  digest builder stages, guard внутри Dockerfile, host installer и release
  capability tools. Встроенный payload проверяется после декодирования:
  изменение только читаемых строк Dockerfile не доказывает его совместимость.
  Нижние границы применяются и к самостоятельным сервисным module graphs;
  безопасная зависимость CLI не исправляет старую версию того же модуля в API.
- npm overrides не исправляют зависимости внутри опубликованного bundle.
  В таком случае CLI строится из exact официального source tarball с проверкой
  integrity и безопасных путей в свежий каталог, без переноса bundled modules
  и upstream lock. Отдельные manifest/lock входят в provenance; `npm ci` без
  install hooks и проверка фактического дерева предшествуют публикации CLI.
  Переписывание установленного node_modules, удаление SBOM findings и ослабление
  admission policy не являются исправлением уязвимого образа. Проверки CLI на
  хосте не заменяют допуск итогового OCI digest.
- Durable evidence сохраняет подписанный payload побайтно. Разбор и повторная
  JSON-сериализация не могут быть storage boundary: один авторитетный OCI
  manifest задаёт закрытый набор layers с exact title, media type, size и
  digest, а recovery повторно проверяет descriptors, owner binding и detached
  signature над восстановленными байтами.
- Явное human admin принятие vulnerability-риска не меняет immutable исходный
  отчёт, REJECTED receipt или общий policy threshold. Owner сначала разрешает
  ресурс и проверяет свежую human роль, затем OCC/idempotency exact tuple:
  tenant/scope, recipe/build generation/attempt, artifact/image, полный report,
  projection, исходные receipt/evidence и policy digests. Обязательные reason,
  actor/time и decision назначаются или проверяются владельцем; payload actor,
  assistant grant и PROJECT/service identity не дают права одобрения.
  ACCEPT_RISK атомарно сохраняет append-only decision/history/audit/event и
  создаёт новую PENDING attempt/fence, а не меняет прежний verdict на ACCEPTED.
  Worker восстанавливает исходные bytes и получает новый подписанный receipt
  вместе с подписанным decision binding; promotion проверяет всю цепочку.
  Scanner/integrity/provenance/runtime ABI/tools/signature failures никогда
  не override. Решение действует только для exact immutable tuple, без broad
  temporary waiver, автоматического переноса на новую сборку или fallback.
  Без полной typed projection разрешён только UNAVAILABLE/REBUILD_FOR_REPORT:
  ни backfill, ни исторический reader, ни ручной DB repair не создают eligibility.
  Чтение выдаёт все severity и grouped occurrences через bounded version-pinned
  page; arbitrary URLs/raw paths не выходят наружу. Превышение бюджета —
  технический отказ, не усечение отчёта. Новый evidence format/policy и migration,
  CP/gateway/worker/signer/promotion материализуются до controller resume.
  Внешнее явно пустое scanner fix state вместе с явно пустым массивом версий
  допускается проецировать только в канонический UNKNOWN. Отсутствующие/null
  поля, неизвестный state и противоречащие версии не получают неявных defaults.
  Immutable history не допускает UPDATE/DELETE в active/archive/trash lifecycle.
  Retention-исключение принадлежит только existing authorized permanent Project
  purge с exact server-owned protected purge context и полным terminal graph;
  оно очищает только project history, никогда organization history. Caller-set
  GUC, disable triggers и произвольный history cleanup не являются authority.
- Курсор страницы связывает проверенные actor/tenant, immutable projection,
  admission revision, фактические фильтры и размер страницы. Optional expected
  digest, узнанный из первой страницы и переданный в следующей, отдельно
  проверяется против авторитетного report до выдачи результата; он не меняет
  filter fingerprint самого курсора. Переход от отсутствующего expected pin
  к точному pin не инвалидирует курсор, а неверный pin, изменённые filters,
  tenant, actor, revision либо projection закрыто отклоняются.
- Размер транспортного layer не ограничивает полноту логического SBOM:
  evidence v5 хранит SBOM и исходный vulnerability report четырьмя фиксированными
  последовательными частями. Каждая часть не больше 16MiB, сумма всех layers
  не больше 64MiB; короткая последняя непустая часть допускает только пустые
  завершающие части. Закрытый набор из 26 descriptors связывает exact title,
  media type, порядок, размер и digest. Помимо исходных payload и signatures,
  он включает полную `vulnerability-report.json` projection с её signature,
  `risk-acceptance.json` с её signature и signature самого admission receipt.
  В normal admission оба risk layers присутствуют пустыми; отсутствие decision
  не разрешает произвольный binding. Receipt v3 и signature binding v2 связывают
  точные attempt/fence, projection SHA256 и risk SHA256. Recovery сначала проверяет транспорт,
  затем восстанавливает исходные байты и сверяет исходные hashes/signatures.
  Урезание данных, увеличение бюджета и совместимый запасной decoder прежнего
  формата запрещены; прежний неподходящий artifact требует новой штатной сборки
  и допуска, а не перезаписи immutable evidence.
- Технический отказ worker не является vulnerability verdict. Отдельная
  owner-команда закрывает точный artifact/build/attempt по immutable digest,
  fence и authority generation, отзывает claim и фиксирует audit/event/receipt
  одной транзакцией; evidence и verdict остаются неназначенными. Истечение
  claim определяется часами PostgreSQL и закрывается свежей maintenance
  identity, а не просроченным grant. Jobs и workspace удаляются только после
  подтверждённого owner terminal; повтор сохраняет исходный closed error code.
  Сбой terminal callback сохраняет закрытую диагностику gRPC code без remote
  error, claim или payload; marker завершения появляется только после receipt.
  Если owner уже закрыл прежнюю attempt при смене сборки, worker читает её
  через отдельный типизированный owner RPC с обычной проверенной identity.
  Исходная квитанция claim разрешается внутри точных tenant/actor/workload
  границ; полный immutable tuple и terminal snapshot связывают artifact,
  build, attempt, version, fence, generation и source/risk digests. Только
  известный terminal enum разрешает штатную очистку прежних Job/workspace и
  новый claim. `PermissionDenied`, `NotFound`, expiry старого tuple и отсутствие
  ресурса не доказывают terminal. Чтение не меняет verdict/history, не
  возобновляет claim/grant и не разрешает stale completion либо promotion.
  Если consumer — controller, отдельный readonly caller profile разрешает
  только original receipt внутри server-resolved actor/tenant; координаты
  прежнего claimant и source pins не принимаются из payload. Поколения
  credentials разных workloads не сравниваются. Reader-first delivery меняет
  только exact controller image и pause-флаг по UID/resourceVersion/spec CAS,
  сохраняет прежнюю immutable policy и orchestration revision. Такой reader
  удаляет только завершённые exact managed Jobs/PVC после owner terminal proof;
  отказ, live claim и активный Job сохраняют workspace. Новая работа остаётся
  приостановленной до canonical supply-chain apply/readback нового worker image.
  Canonical Deployment явно задаёт resume-флаг `false`; отсутствие временно
  добавленного env в manifest не снимает его при merge apply. Readback проверяет
  ровно один literal `false` одновременно в render и живом Deployment, а не
  выводит возобновление из Ready либо успешного применения остальных ресурсов.
  Если прежний recovery PATCH владеет pause.value, canonical SSA не применяет
  broad force-conflicts: штатная доставка передаёт только это поле своему
  manager после owner/source/policy readback и пустого managed inventory.
  Контроллер должен быть остановлен; UID/resourceVersion/full-spec CAS и
  exact single-field readback обязательны. Неизвестный или неоднозначный
  field owner закрыто отклоняется; failure не возобновляет controller через EXIT.
  Проверка прежнего trusted checkout для paused image-only reader не является
  protected source cutover: она сохраняет exact realpath/clean HEAD, закрытый
  credential-free GitHub origin (с `.git` либо без), runtime file access и
  существующие readonly mounts CP/gateway/PWA. Ignored owner-private `.env`
  допускается только по metadata, без чтения, загрузки, переноса или нового
  mount. Общий protected source inspector не допускает secret-bearing env.
  Единственный структурный env mountpoint нового clean clone — пустой ignored
  untracked `.env`: regular single-link файл текущего владельца с exact `0600`.
  Его отсутствие устраняет exclusive anchored create без чтения либо перезаписи
  existing owner file. Непустой файл, symlink, hardlink, другой владелец/режим или
  private env другого имени закрыто отклоняется protected inspector; публичные
  tracked examples не являются runtime input. ConfigMap mask остаётся обязательной.
  Dockerfile-specific context задаётся deny-all allowlist фактических COPY-входов с последними
  private exclusions; ignore-файл входит в input digest/cache key. Closed COPY
  сам по себе не доказывает исключение private files из передаваемого context.
- Read-only availability включает не только claimable admission, но и
  owner-maintenance устаревших PENDING/CLAIMED внутри того же tenant. Иначе
  новая policy скрывает единственную старую работу раньше достижения её
  terminalization. Maintenance использует прежний специализированный claim,
  не расширяет candidate eligibility и не создаёт scanner verdict. Owner
  одной транзакцией закрывает artifact/attempt/promotion, отзывает authority,
  сохраняет точные terminal snapshots в idempotency receipt и аудит; при
  отсутствии нового candidate возвращает NotFound только после commit.
  Replay прежнего receipt не выполняет новые effects. Если отдельного события
  нет, существующее eligible чтение latest recipe/candidate является
  авторитетным terminal read path; REJECTED не даёт права promotion.
  Повторная сборка получает свежие server-owned policy/runtime pins, а не
  принимает прежний immutable artifact под обновлённой policy.
- Локальный одноразовый helper доступа к credentials задаёт каждому kubectl
  явный приватный cache-dir вне repository и проверяет owner/mode/inode перед
  ограниченным cleanup. Отсутствие HOME в очищенном окружении не доказывает
  отсутствие credential/discovery cache в рабочем каталоге. Значения выбранных
  credentials передаются только exact HTTPS native form, без tool arguments,
  логов, cookie injection и отключения TLS/CSP.
  Owner-approved UI fill отдельно связывает local same-UID Chrome PID/start/socket, exact page и свежие server-owned project/environment/sole-consumer OCC pins; Node-only credentials не получают этого исключения.
  Только пустое masked поле exact Secret заполняется закреплённым DOM handle, без navigation retarget, reveal, trace/body/логов или автоматического Save/Publish.
  Fresh-auth, owner confirmation и impact selection остаются штатными UI guards; неизвестный исход fill не повторяется, наружу выходят только закрытые коды.
- Materializer недоверенного build input принадлежит deployable, получает
  отдельную pull-only mTLS/application identity и destination-bound egress.
  Он принимает только exact OCI manifest digest и single-layer descriptor,
  ограниченно потоково проверяет media type, size и payload digest и сохраняет
  байты в private `emptyDir`. Hash и разбор архива выполняются над тем же
  открытым потоком; повторное чтение изменяемого RWX path после проверки
  запрещено. Context, package и tool используют один и тот же инвариант.
- Произвольный installation block исполняется только в удалённом sandboxed
  worker после trusted materialization и физически не получает credential
  files, secret mounts, registry push identity или client egress. Redaction не
  заменяет эту границу. Protected runtime binaries восстанавливаются после
  недоверенного `RUN` из exact trusted base, а admission сверяет pinned base,
  ABI revision/digest, labels и OCI `User`/`Entrypoint`/`Cmd`.
- Staging write endpoint принимает только client certificate выделенной
  BuildKit push role из Pod, выбранного exact `NetworkPolicy`; builder client
  не получает эту identity, application secret или egress. Readiness BuildKit
  выполняет тот же userns-isolated `RUN` с process sandbox и реальный bounded
  push в отдельный readiness repository; `debug workers` без build/push не
  считается готовностью пути. `privileged: true` допустим только при
  обязательном `hostUsers: false` и namespace-root: кластерный host user
  namespace, `newuidmap` и `noProcessSandbox` запрещены.
- Смена образа BuildKit закрепляет UID и полные исходные и целевые Pod specs
  демона и клиента. Клиент получает ожидаемый дайджест демона из той же
  immutable policy, что и admission, или из равного значения в локальной
  проекции Pod. Унаследованная конфигурация проверяется по UID и отпечатку до
  первого изменения. Закрытый шлюз, пауза admission и отсутствие активных
  работ сохраняются до готовности обоих Deployment. Повтор после прерывания
  читает фактический spec и принимает только исходный или целевой отпечаток.
- Admission evidence до owner verdict хранится как immutable OCI artifact в
  отдельном repository с собственным server-side mTLS/application authorizer.
  Он разрешает write только admission owner, exact OCI upload methods и
  repository, запрещает DELETE/admin и выдаёт promotion только read. Owner
  фиксирует digest фактически прочитанного OCI manifest, а retry/promotion не
  зависит от `emptyDir` или PVC предыдущего Job. Signer key и promotion write
  authority физически не совмещаются.
- Promotion claim расходуется owner-транзакцией до первого внешнего copy.
  Authorization связывает artifact/version/attempt/fence/generation/digests,
  имеет срок короче Job deadline и устойчивую idempotency receipt; completion
  принимает только одноразовый authorization token. Stale claim не имеет права
  записывать pull-visible content, а orphaned authorized digest не становится
  достижимым через `RuntimeRevision` без owner completion/readback.
- Node pull использует отдельный внешний DNS/SAN, client mTLS и pull credential
  с forward-only generation. `LoadBalancer` и `NetworkPolicy` принимают только
  exact rendered node CIDR, а DaemonSet с `imagePullPolicy: Always` доказывает
  реальный CRI pull path на каждом node. Общий push/admin/promotion credential,
  `0.0.0.0/0`, `::/0` и readiness только из registry Pod запрещены.
  Host runtime получает pull credential code-first через k3s `registries.yaml`;
  конфигурация использует HTTPS и exact registry host, а её изменение требует
  restart/readback k3s на каждом node.
  Локальный preload не заменяет durable публикацию platform worker: kubelet
  вправе удалить неиспользуемый cache до следующей фоновой задачи. Repo-owned
  session-archive и role-image-builder OCI перед публикацией проходят bounded проверку всех blobs,
  descriptors, platform и exact manifest digest; private копия исходных байтов
  передаётся существующему promotion writer по mTLS/application identity.
  Controller и его worker используют один exact digest через настроенный
  promoted pull host. Node и installer получают только закрытый список
  runtime/platform repositories из `nodePullRepositories`, включая штатные
  приложения и сам pull gateway, не право произвольной публикации или role
  admission. Probe, BuildKit/base и input-reader сохраняют отдельные списки:
  расширение node pull не расширяет их полномочия. Разрешены только GET/HEAD
  manifest/blob точного repository и одного ограниченного selector; пустой
  selector, dot segments, вложенный/escaped slash и соседний repository
  отклоняются до upstream. Evidence, inputs, tags/list, upload и admin не
  становятся доступными через общий prefix. Одинаковые guards связывают repository,
  entrypoint, cache input digest/tag и platform; builder использует тот же
  promoted pull host без зависимости от сохранности preload.
  Unknown исход публикации проверяется отдельным readback без повторного import;
  task/lease/grants, UID, content generation и immutable receipts не меняются.
- `RuntimeRevision`, runtime-controller client, credential broker, workload
  admission и `ValidatingAdmissionPolicy` используют один exact promoted
  `repository@sha256`, ABI revision/digest и закрытую форму Pod: два init и три
  containers с фиксированными именами/commands. Legacy repository, mutable ref
  и произвольный extra container закрыто отклоняются.
- Security-критичные параметры `ValidatingAdmissionPolicy` задаются отдельным
  типизированным namespaced CRD с immutable spec, schema validation и exact
  `get`-RBAC вызывающего ServiceAccount. Core `ConfigMap` не используется как
  `paramKind`: его informer lifecycle после delete/recreate не является
  надёжной fail-closed границей. Если те же значения нужны runtime-компонентам,
  immutable `ConfigMap` остаётся отдельной проекцией, а release render обязан
  материализовать оба объекта из одного источника и доказать их точное
  равенство. `parameterNotFoundAction: Allow`, рестарт API server и расширение
  `list/watch` не являются допустимым восстановлением.

Kubernetes API не описывается переносимым `podSelector` на компонент
control-plane. Политика строится из фактического Service ClusterIP и готовых
точек целевого контура либо через отдельный утвержденный шлюз исходящего
трафика. Значения
одного контура не переносятся в другой.

В локальном контейнерном кластере адрес узла может измениться после перезапуска.
Долгоживущий exact API egress сверяется с ready EndpointSlice и текущим ready
control-plane node того же cluster UID. Операторский reconciler закрепляет
namespace/policy UID и закрытый набор workload selectors; меняет только точные
API назначения с OCC, не выдаёт Kubernetes доступ агентам и не расширяет
остальные правила. Stale IP не является допустимым постоянным исключением.

Host socket, ожидающий Docker/network-online, не включается в sockets.target
с обычными default dependencies: это создаёт цикл через basic.target.
Для такого конкретного relay задаются DefaultDependencies=no, shutdown ordering
и включение в multi-user.target. IP ACL обновляется только по прежним exact
node/container/network identities, полные canonical unit preimage проверяются
до замены. Чужие units, routes, certificates и глобальные targets не меняются.
Проверка сгенерированного графа не объявляется фактическим host reboot.

## Безопасное локальное обслуживание

Локальное обслуживание разрешено только отдельным owner-approved repo-owned
путём. До эффекта и после него заново проверяются exact cluster/nodes, resource
UID/spec/resourceVersion/OCC, immutable опубликованные image/policy/runtime pins
и authoritative owner idle. Namespace, label или отсутствие видимого Pod сами
по себе не доказывают отсутствие незавершённых runs, tasks, claims, leases,
grants и внешних effects. Неизвестное состояние, неполное чтение или изменение
pins закрыто останавливают обслуживание; history/receipts не удаляются для
получения искусственного idle.

Готовность нового writer после обслуживания подтверждается полным согласованным
набором ordinary/init containers и их фактических CRI image IDs, а не только
наличием ожидаемого основного контейнера. Фактические container specs совпадают
с закреплённым Deployment template; дополнительные sidecars, изменённые
commands/env, лишние либо дублированные statuses и ephemeral debug containers
не дают доказательства готовности. Исключение из запрета старых claim sessions
после запуска новой версии допустимо лишь при таком readback, положительной
готовности всех owned Pods и durable resume intent именно этого компонента.
Первый запуск и schema handoff требуют полного отсутствия прежних claims.

Счётчик ожидающих публикаций образов отличает исторический snapshot от
достижимой работы только по строгому read-only доказательству владельца.
Исключается лишь `PENDING` без запроса публикации (включая обратную ссылку),
promoted reference и любых следов claim/fence/authorization, с полным допустимым
заключением и точным завершённым build того же organization/project/scope.
Текущий активный рецепт должен иметь строго большие **обе** монотонные величины:
version и generation. Штатные request/claim требуют их точного равенства
artifact; назад они не переводятся. Число таких superseded snapshots выводится
отдельно; сами artifacts, receipts и promoted pins не меняются. Неизвестные,
неполные, текущие, requested, `CLAIMED` и `AUTHORIZED` состояния по-прежнему
блокируют обслуживание. Несовпадение одного pin или отсутствие Pod этого
исключения не доказывает и не выдаёт права повторить либо отменить публикацию.

Начальное `promotion_state=PENDING` само по себе не является живой публикацией:
admission `PENDING|CLAIMED` учитывается отдельным счётчиком, а известные terminal
`REJECTED|FAILED` без запроса и активных claim/authorization не имеют promotion
effect. Любой активный effect, неизвестное состояние или незавершённый request
продолжает блокировать переход policy. Readback не меняет eligibility или историю.

Публичный адрес runner выводится только из выбранной immutable policy:
`pullRegistryHost`, согласованного `promotedPullRepository`, поколения pull
identity и exact base digest. Значение host конкретной установки не зашивается
в guard и не берётся из произвольного caller alias. Исправление ошибочного
nodeReadbackImage выполняется новой ревизией policy даже при прежнем digest;
catalog, TLS, identities, инструменты и остальные security pins сохраняются.
Registry publication, cache import, свежий node HTTPS graph и CRI pull являются
разными доказательствами; одно нельзя объявлять другим или running ELF proof.

Переход default runner сохраняет фактическую strategy в exact full-spec CAS.
Обычный staging требует прежний `RollingUpdate/maxUnavailable=0`; только exact
trusted hot-reload со staging labels на Deployment, hot/trusted template labels,
одной полностью здоровой репликой и strategy ровно `{type:Recreate}` допускает
штатный `Recreate`. Unknown keys, другой security profile и нездоровый rollout
не получают исключения. Native omitempty в миграции нормализует лишь отсутствующий
и пустой массив volumeMounts; непустые mounts и остальные security fields
должны совпасть. Успешный goose log без полного exact readback не является PASS.

Системная постановка проверки готовности managed MCP не выдаёт полномочия
исполнения: RuntimeRevision, lease и Pod grant требуют настоящего exact fresh
gateway receipt. Startup может поставить прежнюю maintenance `DUE` лишь для
stale latest `SUCCEEDED` с неизменившимися semantic pins, текущей actual effective
парой READ/NONE и без любого active probe. Materialization кандидата полностью
откатывается, а единственный queue effect фиксируется owner-транзакцией вместе
с audit и receipt. Restart/retry не сбрасывает createdAt и бюджет существующего
цикла; cold, failed, changed и revoked состояния закрыто отклоняются. Probe
исполняет только зарегистрированный integration-gateway; root cancel не
воскрешает Run, connection disable/delete/revoke сохраняют прежние guards.

Terminal проверяется по полному закрытому набору каждого вида: для Run это
`SUCCEEDED|FAILED|CANCELLED`, для RunNode также `SKIPPED`; `QUEUED`, `PLANNED`,
`RUNNING`, состояния ожидания и `CANCELLING` не являются terminal. У Job отдельно
проверяются `Complete|Failed`, у Pod — `Succeeded|Failed`, и фактическое состояние
всех обычных, init и native sidecar containers. Успешно завершённый одноразовый
init с `reason=Completed`, `exitCode=0` и `ready=true` не считается живым
контейнером; это исключение не применяется к работающему native sidecar с
`restartPolicy=Always`. Неизвестный статус закрыто отклоняется.

Исторический Pod `Failed/Evicted` с оставшимся runtime status допускается как
отсутствующий только после двух независимых native CRI наблюдений: exact Pod UID
не имеет sandbox или containers на каждой из двух exact trusted nodes. Node
недоступен, проверена только одна нода либо CRI identity неоднозначна — idle не
доказан. Kubernetes history сохраняется; удаление исторического Pod не заменяет
это доказательство.

Пауза controller сохраняется при ошибке, timeout и неизвестном исходе;
автоматический resume через `EXIT` trap запрещён. Перед отдельным возобновлением
материализуются и читаются заново forward migrations, exact policy/CRD,
NetworkPolicy, CP/gateway и необходимые worker/bridge binaries. Только после
этого повторные owner idle и exact serving readback разрешают controller resume.

CEL-проверка Quantity учитывает точную OpenAPI-схему целевого API server:
`oneOf(string, number)` без `type` может исключить Quantity и содержащую его
карту из статической модели. `dyn` допускается только на точной границе
`resources` или `emptyDir`; прежние storage/resource limits сохраняются.
Regression использует реальный schema-to-CEL adapter закреплённой версии,
воспроизводит прежний warning и проверяет отрицательные значения. Пустой список
warnings значим только при свежем `observedGeneration == generation`; ошибка
компиляции не разрешает возобновить controller. Публичная ограниченная проверка —
`make test-workspace-policy-contract`, локальный предел процесса 120 секунд.

При смене runtime ABI проверяются одновременно producer Pod, параметры и
каждое CEL-условие, включая workspace V2. Кандидат проходит полный admission
контур с текущей ABI; та же форма с предыдущей ABI должна закрыто отклоняться.
Проверка охватывает также исполняемые SQL guards создания snapshot/restore task.
Совместимый Pod не доказывает совместимость owner-транзакции после остановки
writer. Актуальные AGENT и WORKFLOW component-сценарии проходят весь путь до
checkpoint и следующего restore на текущей схеме, а не только на predecessor.
Версия в ConfigMap без совместимого исполняемого условия не подтверждает допуск.

Для policy, объединяющей Role/RoleBinding, динамическая граница ограничена
полями `rules`/`subjects`/`roleRef` внутри точной ветки `kind` с проверкой наличия.
Для списка обычных/init контейнеров `dyn` ограничен единственным элементом
`initContainers`; пути metadata/spec и точные image/command/resource ограничения
сохраняют прежние проверки. До запуска CP/controller и в конечном readback один
native snapshot связывает полный ожидаемый spec, текущую generation и завершённую
type checking без warnings. Авторитетный status controller Kubernetes сначала
выполняет `Check`, затем одним `ApplyStatus` фиксирует observedGeneration и warnings;
точное совпадение generation доказывает завершение этой проверки. Пустые optional
`typeChecking`/`expressionWarnings` могут отсутствовать после SSA/omitempty и не
означают отказ. Устаревшая либо отсутствующая observedGeneration, неверные типы
status и любые warnings закрыто отклоняются. Это закрепляется по
[исходнику целевой версии Kubernetes](https://github.com/kubernetes/kubernetes/blob/v1.35.5/pkg/controller/validatingadmissionpolicystatus/controller.go),
а не по наличию необязательного JSON-поля. Адресная проверка этого
gate — `make test-runtime-admission-gate`, предел процесса 60 секунд.

Очистка воспроизводимых локальных кэшей и образов выбирает только явный
проверенный список. Перед каждым эффектом заново сверяются владелец, текущие
процессы и mounts, image current/restore pins и runtime references всех локальных
нод. Docker image удаляется без force и с `--no-prune`, чтобы не удалить
невыбранные untagged parents. Dependency conflict оставляет образ; timeout или
потерянный ACK требуют authoritative readback без слепого повтора. Квитанция
отдельно фиксирует подтверждённые targets, неизвестные побочные исходы,
логический объём слоёв и фактическое изменение свободного места. Общий кэш
активного пользователя не считается мусором.

## Полнота deployable

Разделение writable generations должно сохраняться во всех mounts, включая
служебную историю провайдера. Общий session PVC нельзя повторно открыть через
`.kodex/state`: private generations и history получают разные exact subPath,
а весь root доступен только доверенному initializer с owner-issued authority.
Payload/annotation и успешный mount не доказывают это полномочие.
`FSGroupChangePolicy=OnRootMismatch` не гарантирует сохранение private modes
при неподготовленном корне. Его первая нормализация допускается только в
отдельной owner-fenced подготовке нового пустого exact PVC до private data;
известный корень затем сохраняет нужные gid/permissions. Неизвестный root либо
неподтверждённая custody блокируют data consumer без recursive repair.
Проверка привязывается к реальному storage class и фактическим правам после
повторного Pod: Pod Ready или декларации securityContext недостаточно.

Accepted physical tuple сохраняется без потери полей на каждом переходе
owner snapshot→Proto→immutable runtime input. Unknown nested wire data не
отбрасываются молча. Consumer читает exact pinned PVC UID без Create/adoption,
а trusted initializer до BIND/private write проверяет sealed root и record
через nofollow descriptors. ACK для иного PVC UID не разрешает запись.
Эта проверка не заменяет положительное завершение связанных процессов.

Повторная проверка исходного launch использует каноническое право реестра и
точную серверную root-цель (`agent.launch` для AGENT либо `workflow.launch`
для WORKFLOW). Capability сотрудника и private RPC permission не заменяют RBAC
исходного актёра. Выдуманный общий permission недопустим даже при закрытом
отказе: он блокирует законную подготовку до первого model lease. Положительный
owner lifecycle проверяется на PostgreSQL вместе с отказами, не только mocks.

Подготовка должна закрывать и delayed replay первого initializer после допуска
private data. Один terminal Pod либо отсутствие Pods не запрещают поздний Create
с прежним именем. В ограниченном профиле сохраняются immutable input и completed
Job исходной инициализации без TTL; после owner ACK удаляется только positively
joined Pod по UID/RV. Retained Job/input не являются разрешением выполнять старую
attempt. Их удаление требует отдельного доказанного retirement физического PVC
и закрытия всех прежних write credits. При reconciliation неизвестный первый
initializer блокирует successor; нельзя заново назначать init/FSGroup по отсутствию
ресурса. Альтернативный протокол должен отдельно доказать тот же запрет поздней
нормализации private tree. Матрица: [#1953](../operations/runtime-workspace-durability-1953.md).

Если профиль требует единую shared group новых файлов под восстановленными
private directories, одной supplemental group недостаточно: отсутствие SGID
на mode0700 возвращает primary group writer. Профиль закрепляет primary GID
и проверяет фактический owner/group новой записи без расширения private modes.

Передача regular-file, directory FD и inode metadata использует разные
закрытые read-only операции. Расширение одного вида не меняет validator
другого: regular-file операция не принимает directory/O_PATH/writable FD.
Kernel peer, exact root/task, inode/type/owner/group, actual access flags,
CLOEXEC, отсутствие extra rights и неизменность before/after обязательны;
directory дополнительно проверяет начальный cursor. Metadata frame ограничен
полями и размером, не передаёт FD и не назначает actor/grant. Все unexpected
SCM_RIGHTS закрываются, включая отказ и усечение frame. Это не основание
добавить DAC capabilities либо исправлять чужие permissions.

Граница и воспроизводимые native probes:
[OPS-DOC-RUNTIME-WORKSPACE-1953](../operations/runtime-workspace-durability-1953.md).

Объявленный том runtime-окружения материализуется также в filesystem profile
провайдера по exact canonical mount path и закреплённому volumes digest.
`workspace-write` разрешает запись только в эти отдельные тома; `read-only`
не получает запись. Не разрешаются родитель `.kodex/volumes`, необъявленные
соседи, provider state, INPUT или произвольный caller path. Кэш и scratch
для repository tooling настраиваются в отдельном bounded томе окружения,
а не исключаются из canary либо квоты рабочего checkout. Новый том и его
ресурсный бюджет требуют обычной validation/publication и свежей RuntimeRevision.

Если общий workspace initializer запускает ту же canary объявленных томов,
он получает ровно те же exact bounded mounts, что driver и executor. Admission
требует их присутствия, равенства имён/путей, отсутствия subPath/propagation и
не разрешает их preparer либо credential relay. Инициализация не получает новых
Secret, RBAC, hostPath или источников authority; canary не пропускается ради
прохождения startup. Mount contract проверяется также до запуска провайдера.

Outbox текущего execution публикует фактический provider writer после штатного
stop/join app-server и до terminal handoff. UID10002 через nofollow directory/file
descriptors проверяет provider-owned regular inode, единственную hard link,
размер и текущую pathname identity, назначает только group29000/read0640
и сверяет результат. Private0600 и atomic replace не требуют действий модели.
Runner UID10001 не получает CAP_CHOWN, приватный provider home или authority
другого execution; symlink, foreign owner, специальные файлы и превышение
границ закрывают completion с безопасным `RUNTIME_ARTIFACT_INVALID`.
Публикация согласуется с workspace canary/cleanup через прежний directory lock.

Та же writer boundary после stop/join делает только provider-owned рабочие
каталоги `/workspace/work` доступными группе29000 для metadata/quota обхода
runner: добавляет group read/traverse через проверенный directory descriptor,
не открывая тела regular files и не меняя их mode. Корень остаётся
runnerUID10001/group29000/mode2770; runner-owned INPUT каталоги принимаются
только с уже существующим shared traversal и не изменяются. UID10002 не
передаёт runner приватный provider home, а runner не получает CAP_CHOWN.
Операция ограничена временем, числом записей и байтами; nofollow/beneath/
no-mount-crossing, identity rejoin, foreign-owner/type/link и resource guards
сохраняются. Ошибка закрывает completion с прежним безопасным кодом,
сохраняя измеренный Usage и проверенный rollout receipt. Это не исключение
рабочего дерева из canary или квоты: новый runnable checkout и scratch
по-прежнему проверяются. Во время исполнения private directory может временно
закрыть readiness; post-join нормализация не доказывает исправление этой фазы.

В framed broker подтверждение процесса остаётся первым кадром холодного запуска.
При восстановлении единственное исключение — предшествующий кадр
`NATIVE_SESSION_RECOVERING` от точного provider UID для OpenCode с проверенными
metadata checkpoint в текущем input. Следующий activity обязан содержать exact
process observation, включая execution binding; промежуточная работа, повтор или
поздняя фаза восстановления отклоняются до callback. Отказ import/start до
наблюдения процесса может завершиться только ошибкой. Progress не доказывает
identity, успешный import, join или право на новый эффект; проверка actual export
и свежих полномочий остаётся обязательной.

Официальный native export принадлежит фактическому writer/capture UID,
а не UID контейнера, передающего запрос. OpenCode и официальный stopped export
исполняются в `provider-runtime` с UID10002. RESTORE возвращает проверенный
export с тем же UID, group29000 и mode0640; затем native driver выполняет
официальный import в новый приватный HOME/XDG. Живая SQLite/WAL не копируется.
Отдельный non-root init RESTORE с UID10001 заранее создаёт только точный
корень `.kodex/state/opencode` с group29000, setgid и mode2770 по закрытому task.
Init не получает credentials object storage, RPC tokens, произвольные paths
или новую authority. Main runner UID10001 не получает CAP_CHOWN либо право
переписывать чужой export. Quiescence и положительный join всех writer
предшествуют публикации checkpoint; digest связывает exact session/generation.
SNAPSHOT/DELETE сохраняют claim/fence и минимальные capabilities. Wrong-owner
PVC не исправляется ручным chown: нужен штатный owner-bound RESTORE с
проверенным immutable archive receipt, без подмены terminal outcome.

Ошибка после native append не означает отсутствия новой истории. Проверенный
rollout tuple сохраняется и при generic process/activity/credential-refresh
отказе, но только после ограниченной остановки и join фактического writer и
readers. Произвольные exported result fields и JSON-флаг не являются proof:
внутреннее доказательство связывает source identity/SHA/size с точными
execution binding, RuntimeRevision и attempt. Между изолированными UID это
доказательство передаётся через строгий versioned IPC с аутентификацией
фактического Unix peer; consumer заново проверяет source, не получая право
chown или authority provider. Success и failure используют один verifier.
Lost ACK повторяет тот же failed completion; owner-транзакция обновляет source
и content generation без fake success, artifacts или credential effect.
Если join или проверка source не доказаны, tuple отсутствует; такой отказ
нельзя выдавать за исправленное архивирование либо заменять старыми pins.
Отозванные authority-поля lease/fence/expiry могут быть NULL в terminal
строке. Adapter сохраняет эту nullable семантику до lifecycle-проверки:
закрытая задача или отсутствующее поле дают штатный отказ полномочий, а не
ошибку декодирования, ошибочно классифицированную как временная недоступность.

Материализованные общие input/knowledge отделены от приватного spool: non-root
init защищает принадлежащие ему файлы и потомков через дескрипторы без symlink.
Исключение chmod допускается только для точного root-owned корня тома из Pod ABI
с ожидаемым fsGroup; оно не распространяется на потомков или другие пути.
Все рабочие consumers монтируют весь такой том readOnly. Проверка должна
воспроизводить root-owned корень kubelet и запрет записи обоих рабочих UID,
включая создание нового файла в корне, а не только file mode.

Приватный spool не полагается на исходный mode корня `emptyDir`: kubelet и
`fsGroup` могут оставить его world-writable. Отдельный non-root init того же
deployable создаёт фиксированный child с mode0700 и проверяет UID, тип и identity
открытого каталога; существующее небезопасное состояние закрыто отклоняется
без chmod, удаления или следования symlink. Рабочий контейнер получает только
этот child через `subPath`; другие identities не монтируют родительский том.
Init не получает authority/secret mounts. Regression воспроизводит реальные
permissions kubelet и запускает подготовку и рабочий spool-код, а не только
shell write в заранее приватный tmpfs.

Sidecar, verifier, issuer, publisher, reconciler, задача миграции и прокси
исходящего трафика считаются частью production-пути только при наличии:

- исходного кода и воспроизводимого артефакта OCI;
- записи реестра и однозначного владельца;
- ServiceAccount, минимального RBAC и namespace;
- томов, режимов доступа и доставки материала доверия/секретов;
- точных входящего и исходящего трафика;
- запуска, готовности и политики отказа;
- ограниченного завершения и порядка закрытия зависимостей;
- порядка применения из кода, диагностики и инструкции отката/восстановления.

`emptyDir`, который некому заполнить, ссылка на отсутствующий Kubernetes
Secret, selector несуществующей базы или ручной ConfigMap не являются допустимой
production-зависимостью.

## Область помощника и контекст экрана

Область исполняемого профиля назначается владельцем состояния и закрепляется
в неизменяемой runtime revision как `NONE|SYSTEM|PROJECT`; проект контекста
экрана не является областью окружения, credentials или секретов. Системный
диалог с контекстом проекта сохраняет организационный профиль, проектный
диалог — точный `assistant_profile_ref`, агент и проект этого профиля.
Caller не выбирает область через пустой project ref, имя помощника или tool
payload. Materialization RPC выбирается по закреплённому профилю; его владелец
повторно разрешает lease/fence/generation/attempt и полный session/run/actor
lineage, затем область каждого дескриптора. Изменение context, навигация,
rejoin или retry не переводят диалог на другой профиль и не выдают чужие
grants. Подмена enum/profile ref меняет digest и закрыто отклоняется.
Неизвестная область и старый runtime input не имеют decoder fallback:
переход на новый ABI требует новой server-owned revision и exact admission.

Безопасное чтение runtime metadata другого сотрудника разрешается по exact
locator, полученному из authoritative eligible поиска, а не по открытому экрану.
Owner заново выводит USER/tenant и область помощника из действующей lease,
проверяет `agent.view` и inherited project boundary в одном snapshot. READ
возвращает только versioned model/resource/binding/image metadata, без ENV
values, Secret, команд инструментов, инструкций или новых grants. PROJECT
не выходит из своего проекта; SYSTEM не обходит eligibility root USER.
Полные instructions и подтверждаемые изменения сохраняют отдельный current
server-owned context/OCC gate; metadata read не расширяет их authority.

Подготовка модели обычного сотрудника через помощника использует отдельную
`PREPARE_AGENT_RUNTIME_CONFIGURATION` (#1841). Источник — действующая PROJECT
lease; точный проект назначает сервер, `agent.manage` проверяется при подготовке,
редактировании, validate и apply. Ordinary resolver исключает system agents и
все `project_assistant_profiles`; существующая самонастройка помощника не
расширяется. Ни locator, ни прочитанная политика аккаунтов не выдают доступ.
Безопасный runtime READ возвращает только ссылки профиля/аккаунтов, веса,
модель, степень рассуждений, режим поиска и pins опубликованного overlay с
признаком наличия черновика; полные TOML, credentials и ENV отсутствуют.
Желаемые значения и before/pins фиксируются сервером. Runtime configuration и
совместимый overlay публикуются одной owner-транзакцией после человеческого
подтверждения; drift, отзыв доступа и чужой черновик закрывают применение.

Тот же принцип применяется к published Workflow metadata: owner повторяет
публичный eligibility resolver и `workflow.view`, а PROJECT остаётся в exact
source project. Отдельный закрытый read kind выдаёт только publication pins,
порядок/зависимости этапов и human gates. Draft, инструкции, input defaults,
ResultSchema и grants в эту проекцию не входят; full configuration и UPDATE
сохраняют прежний context gate. Исторические планы/файлы не заменяют текущую
publication; metadata текущего процесса не подменяет immutable revision run.

Owner-generated continuation notice и обычный `USER` имеют разные закрытые
бюджеты. Исключение до 64KiB допустимо только для последнего полного
current-bound semantic notice: CP до seal, RC и runner используют один строгий
predicate, обычный `USER` сохраняет предел 32768 Unicode codepoints. Notice
не выдаёт authority и не переписывает историю; malformed, stale и oversize
закрываются до provider effect. Доставка нового predicate требует нового
неизменяемого runner, а не только hot reload производителя или контроллера.

## Доказательство результата

Квитанция полного файлового чтения подтверждает только проверенную страницу
доверенного обработчика, не отдельный ACK её получения моделью. Она создаётся
после проверки полного source digest/size, UTF-8 без NUL и повторного exact
descriptor; связывается с lease/fence/generation, frozen catalog/purpose и
file revision/version. Terminal-проекция принимает только private typed proof,
а не caller JSON/map; потеря или нарушение proof закрывает успешную запись.
В durable SafeResult разрешён только bounded whitelist metadata: catalog/file
refs и commitments, offset/next offset, size и EOF. Имена, содержимое, сырые
аргументы, transport headers и download credentials не сохраняются. Полное
чтение доказывается последовательностью actual успешных квитанций от нуля
до EOF=size с неизменными pins, без пропусков и перекрытий; итоговый ответ
модели, старый статус completed или одна последняя страница это не заменяют.

Кнопка «Показать фрагмент» запрашивает его отдельно по корневому запуску и
конкретному событию успешного чтения. Владелец данных в одной транзакции проверяет
актуальные `run.view`, `artifact.view` и `artifact.download`, закреплённый за
исполнением каталог и точную запись чтения, допуск неизменяемой ревизии и
совпадение полного размера и дайджеста. Для личного входа общего помощника
проверяются запись каталога и те же права на файл уровня организации.
Версия объекта и ETag закрепляются при чтении только указанного диапазона.
Перед выдачей проверяются длина, дайджест фрагмента и UTF-8 без NUL. Для пустого
конца файла подтверждается точная версия объекта. Ограничение на предпросмотр
целого документа применяется к прежнему маршруту файлов, фрагмент имеет
собственный предел 16 КиБ. Успешный запрос атомарно потребляет одно разрешение
на предпросмотр и записывает аудит. Ответ запрещено кешировать. Текст остаётся
в открытом представлении, история и события сохраняют только квитанцию.
Недоступная ревизия, версия объекта или текущие полномочия закрывают чтение.

Kodex выбирает формат проверок по `GOV-DOC-003`, но ревью должно иметь
воспроизводимые доказательства:

- полный путь от issuer до доменного решения и негативные исходы;
- перезапуск, откат, повтор, истёкший подписант, пропуск ревизии и неудачная
  перезагрузка;
- точный итоговый render Kubernetes/Helm, а не только исходные фрагменты;
- отсутствие секретов и чувствительных координат в diff и диагностике;
- контрольное чтение фактически обслуживаемых сертификата/состояния после
  ротации;
- соответствие исправления всем системным аналогам, а не одной отмеченной
  строке.

В `Web-first baseline` доказательство включает production diff, сквозную карту,
unit/component negative tests, exact environment render и ручной сценарий.
Достижимый fail-open path, ошибка authority либо нарушение границы доверия
остаются блокером независимо от наличия теста. Отсутствие разрешённой live или
disposable среды фиксируется как `NOT RUN` и не ослабляет статический finding.

Статус `resolved` у review thread подтверждает завершение обсуждения, но не
заменяет проверку diff и фактического пути отказа.

## Запрещенные упрощения

- доверять идентичности или владению из полезной нагрузки запроса;
- считать mTLS полной авторизацией при наличии дополнительных слоёв
  аутентификации;
- хранить защиту от повтора/отката только в памяти или `emptyDir`;
- принимать изменение содержимого без увеличения ревизии;
- сбрасывать защищённую верхнюю отметку для восстановления;
- считать обновленный Secret доказательством перезагрузки процесса;
- использовать `skipTLSVerify`, незашифрованный транспорт секретов или
  wildcard исходящего трафика;
- заполнять обязательный том исполнения вручную;
- заявлять production path без реального issuer/publisher/verifier;
- исправлять новый клиент ценой отказа существующих потребителей.

## Проверенная документация

При подготовке документа через Context7 проверены:

- `/nats-io/nats.docs` — JetStream acknowledgement, quorum и влияние
  `sync_interval`/`fsync` на потерю уже подтвержденных сообщений;
- `/kubernetes/website` — selectors и destinations `NetworkPolicy`, а также
  discovery Service endpoints через `EndpointSlice`;
- официальная документация K3s — `registries.yaml`, TLS/auth private registry
  и обязательный restart K3s после изменения конфигурации.

Связанные документы: `AGENT-DOC-001`, `GO-DOC-001`, `GO-DOC-003`,
`GO-DOC-004`, `GO-DOC-005`, `GO-DOC-006`, `INFRA-DOC-001`.
Для защищённых агрегатов и графа выполнения дополнительно применяется
`GUIDE-DOC-006`.

Управляемый UI/GIT IntegrationPackage может удалять network destinations из
поставленного набора, сохраняя каждый оставшийся tuple целиком. Изменение host,
port, TLS, source либо configuration field не является сужением. Consumer
проверяет необходимый destination в фактическом immutable package перед
операцией; наличие destination только в shipped registry не выдаёт полномочий.
GitHub API-only package сохраняет API возможности, но не разрешает Git transport
без точного `github_git` / `github.com:443` / `TLS=REQUIRED`. SHIPPED revision
по-прежнему требует exact digest, без исторического fallback.

Systemd service с `Type=notify` сохраняет в `RestrictAddressFamilies` семейство
`AF_UNIX`, необходимое для локального `sd_notify`. Сетевые семейства разрешаются
отдельно по фактическим listeners/destinations; локальное уведомление не является
разрешением дополнительного сетевого ingress. Recovery сбрасывает только прежний
failed state принадлежащих установщику units до нового запуска. Новый отказ
проверяется после активации и probe, а readback никогда не очищает failed state.

Registry credentials, private PEM и обратимый Docker auth не передаются через
аргументы дочерних процессов, включая `jq --arg`. Используются private файлы
и `jq --rawfile`, stdin либо read-only certificate projection; JSON credentials
создаются с mode0600 в private каталоге и удаляются при завершении, включая
ошибку. CLI-флаг, принимающий PEM contents, нельзя заменять путём к файлу:
нужен поддерживаемый config/file loader с прежней exact TLS/mTLS identity.
Это относится и к сохранённому JSON сторонних registry: он может содержать
credentials, поэтому merge получает его через private file, не `--argjson`.
Режим readback не исправляет host aliases, registry files и состояние нод;
несовпадение закрыто отклоняется, запись разрешена только явному apply.

Промежуточные каталоги вложенных workspace mounts создаются узким non-root init
до контейнера с nested mounts: OCI runtime иначе может создать parent с UID 0.
Preparer видит только родительский workspace; owner/symlink guard не ослабляется
до приёма чужого каталога. Порядок одноразовых init и отсутствие у preparer
credentials закрепляются в canonical Pod admission и container regression.

Writable spool и read-only authority/credential mounts не пересекаются после
разрешения filesystem aliases внутри образа, включая `/var/run -> /run`.
Операционные каталоги размещаются отдельно с прежними ограничениями объёма,
UID и lifecycle. Ошибка создания mountpoint до entrypoint исправляется выбором
непересекающегося пути, а не снятием read-only или запуском от root.
В итоговых манифестах `web-only` проверяется согласованность ConfigMap и mountPath.

Квота файлов рабочего дерева имеет отдельные default и абсолютный потолок.
Отсутствие явного значения сохраняет default; увеличение владелец задаёт
через опубликованную версию окружения в пределах общего ceiling. Gateway,
assistant tool schema, CP и runner используют одну границу; byte quota,
protected paths и типы mounts этим не расширяются. Изменение квоты входит
в resources/revision digest и не применяется к уже закреплённой attempt.

Рабочее дерево репозитория может содержать относительные ссылки зависимостей.
Их разрешение допускается только под уже открытым work-fd через kernel-enforced
`RESOLVE_BENEATH|RESOLVE_NO_MAGICLINKS|RESOLVE_NO_XDEV`, с целью обычного файла
или каталога и сохранением owner/metadata/quota guards. Отсутствие поддержки
ядром закрыто отклоняется. Это исключение не распространяется на outbox,
архивы сессий, read-only inputs и credential mounts. Квотный обход не следует
по ссылкам повторно, учитывает их метаданные и не читает тела private файлов.
Причина отказа завершения передаётся только закрытыми stage/reason, связанными
с точными execution pins; controller фиксирует её после owner commit и до
удаления Pod. Пути, содержимое файлов и сырые исключения в эту запись не входят.

## Полнота политики для локального делегирования

Issuer, выпускающий дочерний authorization context, загружает не только свои
исходящие operation bindings, но и точные parent bindings, на которые ссылаются
его continuation profiles. Parent проверяется по operation ID, полному методу,
целевому workload и SPIFFE ID. Отсутствующее или несовпадающее ребро закрыто
отклоняется при загрузке снимка, а не обнаруживается первым пользовательским RPC.

Parent binding служит только проверочным контекстом. `Issue` и
`IssueContinuation` перед подписью требуют совпадения issuer и caller SPIFFE с
собственной signing identity. Загрузка parent не разрешает подписывать вызовы
за соседний сервис. Verifier сохраняет собственную target boundary.

Locator исходного запроса сохраняет срок родительского контекста. Проверенный
continuation может иметь более короткий срок из-за operation TTL или свежести
metadata; точное равенство этих сроков не требуется. Consumer отклоняет
просроченный или превышающий родительский срок continuation и сохраняет точное
связывание actor/tenant/project/provenance. Credential projection ограничивается
проверенным дочерним сроком, а не сроком из locator. Соседние policy и credential
continuation могут истекать в разное время: внешний вызов и availability
ограничиваются минимумом обоих сроков, срока родителя и transport deadline.

Проверки должны включать выбор bindings из фактической машинной policy, выпуск
подписанного continuation и запрет чужого issuer. Fixture с вручную собранными
parent/child bindings не заменяет проверку загрузчика. Все опубликованные RPC
sidecar получают закрытые имена операций в метриках и tracing; метка `unknown`
сама по себе не доказывает, что RPC был запрещён транспортом.

## Решение владельца о свежести отзыва, 2026-09-08

Для независимых релизов принят bounded-freshness режим: при недоступной
авторитетной стороне задержка обнаружения отзыва не должна превышать 30 секунд.
После этого без свежего подтверждения защищённые операции закрыто отклоняются.
Полученный подтверждённый отзыв применяется сразу, без периода совместного
доверия. TTL уже выданного токена, clock skew, повторное использование receipt
и каскад continuation не должны складываться с этим бюджетом.

Это целевой инвариант задачи #1204, а не утверждение о готовности текущего
rotation protocol. Его выполнение доказывается отдельно на working path,
включая network partition, рестарт, emergency revoke и сохранение durable
high-watermarks. Изменение одной константы last-known-good не является таким
доказательством и не заменяет согласованный протокол распространения отзыва.

## Обновление сессии через forward authentication

HTTP edge не записывает raw request/URI/query, headers, cookies, IP или
browser identity в access log: OAuth callback содержит одноразовый code,
а обычный query может содержать пользовательские данные. Метод и route
классифицируются закрытыми enum, остальные поля — только числовой status,
размер и duration. Неструктурированный request error log без возможности
redaction не включается; диагностика сохраняет безопасный access outcome,
startup/reload validation и авторитетные backend наблюдения. Это относится
и к штатному nginx, не только к Go gateway и proxy.

Если authentication proxy обновляет credentials через response cookies,
промежуточный HTTP gateway передаёт клиенту полный ограниченный набор cookies
этого владельца с исходными атрибутами. Разрешаются точные имена, включая
утверждённые split chunks; общий `Set-Cookie` или wildcard не заменяет этот
контракт. Cookies BFF, CSRF/login и соседнего приложения имеют отдельного
владельца и не перезаписываются auth response. Response cookies не становятся
upstream request headers. Проверка включает следующий запрос с реально
полученным обновлением, потерю обновления, отказ authority и независимые сроки
proxy/BFF; наличие неистёкшего client cookie не доказывает живую серверную сессию.

## Конкурентное обновление browser proxy session

Несколько proxy-реплик и параллельные browser requests должны согласовывать
одноразовый provider refresh через общий authoritative session store с
блокировкой и перечитыванием состояния. Клиентский single-flight между
вкладками не заменяет эту границу. Cookie-only store без распределённого
lock несовместим с таким refresh profile; увеличивать reuse или absolute TTL
ради устранения гонки нельзя. Store имеет своего deploy owner, TLS/auth,
точную сетевую границу, persistence и closed failure policy. Возврат старого
backup не должен воскрешать отозванные сессии. Vendor lease/timeout ограничения
проверяются и явно входят в supported profile (OPS-DOC-1383).

Background fetch не следует auth redirect на чужой origin: redirect hint
приводит к обычному authoritative session read и bounded re-auth lifecycle,
а не становится самостоятельно выданным 401 либо основанием для refresh loop.

## GitHub CLI и Git credentials в runtime

Токен, назначенный существующим разрешённым binding, не становится
автоматически credential обычного Git. HTTPS credential helper ограничивается
точным host и конкретной уже разрешённой операцией; секрет остаётся в среде
и credential pipe, а не в argv, URL, Git-конфигурации, логе или артефакте.
Прямой вывод helper, persistent store, host/global configuration и неявные
login/refresh/rotation запрещены. Такой helper не выдаёт repository permission
или сетевой доступ и не разрешает повтор denied/unknown эффекта.

Git endpoint и GitHub API являются разными точными destinations. `gh auth
status` делает дополнительные API-чтения и не заменяет результат разрешённой
Git-операции с независимым readback. Его отказ не доказывает невалидность токена.
Недостающий API destination добавляется только штатной owner-публикацией новой
ENV revision с validation, полным impact, exact intended bindings и preservation
proof остальных параметров; агент сам не расширяет policy ради обхода отказа.

## Антивирусный допуск точных байтов файла

Проверка формата, имени или извлечённого текста не является антивирусным
допуском. Каждый file producer, включая avatar, runtime output и staged
content помощника, проходит принадлежащий серверу scanner boundary.
Отчёт связывается с immutable object key/version/ETag/digest/size в той же
owner-транзакции; клиентский ScanState и сохранённый старый ответ не выдают
допуска. Публичное, историческое, privileged/runtime чтение и bind используют
одну эффективную eligibility-проекцию.

Недоступный сканер, устаревшая база, rotation во время scan, timeout/cancel,
усечённый либо расширенный поток, сигнал сканера об encrypted/unscannable
content и превышение лимитов не дают CLEAN. Ограничения движка на распаковку должны выдавать
закрытый verdict, а не молча пропускать остаток. Scanner socket принадлежит
доверенному сервису, не монтируется агентам и не публикуется наружу.
Исторические format-only CLEAN сохраняются как история, но без evidence
не открывают bytes или capability. AV не заменяет отдельный анализ
prompt injection и не выдаёт полномочий на внешние действия. Согласование
определяется закреплённой policy конкретного grant; `NONE` допускается только
закрытым контрактом операции и явным выбором владельца. Автономная запись файла
GitHub проверяет свежие metadata репозитория и точной существующей ветки и
отклоняет основную, защищённую, неоднозначную либо неизвестную ветку. Это не
заменяет защиту веток на стороне GitHub. Merge и deploy сохраняют отдельные
Human Gate. Матрица: [#1967](../operations/github-autonomous-pdlc-1967.md).

Готовность HTTP и RPC процесса не доказывает готовности антивируса.
Успех обновлятора и наличие сигнатур на томе также не доказывают, что daemon
загрузил эту базу. Для каждой операции, которой необходима проверка, владелец
сверяет фактически загруженную версию через тот же закрытый сокет. Отказ
сканера сохраняет доступность входа и восстановления, при этом захват работы
с файлами и допуск новых байтов остаются закрыты. Порядок проверки приведён
в [матрице отказов ClamAV](../acceptance/clamav-infrastructure-2582.md).

### Неизменяемая версия private output

Private frame staging не является публикацией artifact или антивирусным допуском.
До единственного object PUT owner фиксирует intent; timeout/lost receipt не
разрешает повторную запись, вывод об отсутствии объекта или ACK. Поздние known/
unknown факты сохраняются независимо от текущего допуска. Выдача `ACCEPTED`
повторяет полный current owner/child/pin/frame predicate под canonical lock chain;
старый snapshot после смены delivery ordinal не сохраняет право выдачи.

Непустой VersionID сам по себе не доказывает immutable version. Для S3
`suspended`/unversioned `null` — изменяемая версия: последующий PUT того же key
заменяет её содержимое, сохраняя key и VersionID. Такие receipt запрещены на
границе known immutable output вместе с empty/непредставимым VersionID.
`HeadBucket` подтверждает доступность bucket, но не включённый versioning.
Полный readiness рабочего пути обязан проверять versioning и прочие storage
условия, а конкретный write — exact key/version/ETag/digest/size. Успех local
in-memory fixture не подтверждает S3 durability. Официальные источники:
[поведение suspended versioning](https://docs.aws.amazon.com/AmazonS3/latest/userguide/AddingObjectstoVersionSuspendedBuckets.html)
и [GetBucketVersioning](https://docs.aws.amazon.com/AmazonS3/latest/API/API_GetBucketVersioning.html).

### Типизированный контейнер с исходными файлами

CLEAN JSON/Base64 либо archive-контейнер не является допуском decoded members.
Перед любым publication Gate каждый member проходит native format policy с
настоящим filename/MIME и независимый mandatory scanner по exact decoded bytes.
Receipt сохраняет каждый path/mode/size/digest и scan policy/engine/evidence;
extra/missing member, unknown format, quarantine, infected либо unavailable
scanner закрывает весь набор, не выдаёт partial CLEAN. Изменение имени/MIME,
перекодирование или omission не снимают quarantine. Новый purpose-context не
выводится из outer CLEAN и требует явного согласованного policy-контракта.

Для согласованной публикации исходников Git разрешён отдельный server-owned
`GIT_REPOSITORY_SOURCE_ONLY`: полный UTF-8 без NUL допускает HTML/SVG/XHTML и
shebang, но только с mandatory exact-byte AV и без preview/исполнения в платформе.
Обычный upload/capture не принимает purpose от caller и сохраняет карантин.
Новый profile ID закрепляется в immutable snapshot; reader использует закрытый
реестр старого и нового ID, не переименовывает старые receipts и отклоняет unknown.
После появления новых snapshots rollback обязан сохранять совместимый reader.
Полный manifest Gate показывает назначение исходников и предупреждение о возможной
автоматизации целевого Git-репозитория. Это не разрешение на произвольный shell.

PostgreSQL хранит metadata/pins/receipts; body остаётся в original immutable
ArtifactRevision/S3version. Publication удерживает exact source pins до terminal,
включая UNKNOWN после revoke/expiry/root terminal. Retention pin не даёт права
чтения: pre-effect content read повторяет fresh owner eligibility до и после
object read; recovery подтверждает past remote fact по metadata без нового
source download либо write. Unknown database commit не разрешает cleanup
existing source objects, новый idempotency key или повтор внешнего эффекта.

## Очистка объектов после переноса сессии

Неизменяемый location объекта не обязан совпадать с текущей областью после
серверного переноса сессии. Cleanup подтверждает current owner через exact
archive/task/session lineage, immutable key/version и отсутствие foreign
references; один префикс не назначает полномочий и его несовпадение не
разрешает переименовать квитанцию. Общий исходный `_system` key допускается
только для той же доказанной перенесённой сессии.

Это относится и к immutable subject-scoped result artifacts: exact key/revision/
version проверяются через current artifact/run/session/SYSTEM-conversation
lineage, а не общим разрешением `subjects/`. Identity producer в location не
обязана совпадать с root initiator и не назначает current owner. Неперенесённый
global PVC с прежним hash допускается к cleanup только через то же exact
SYSTEM-session promotion правило, что у runtime-controller; отсутствие PVC
promotion не разрешает обход consumer, organization/session labels или UID.

Identity хранилища является частью cleanup: отсутствие key/version в artifact
bucket не доказывает отсутствие архива в archive bucket. Недоступное правильное
хранилище закрывает удаление; запасной поиск/удаление по другим buckets запрещён.
Все активные writers и PVC consumers проверяются до external effects. Frozen
PURGE_PENDING graph не допускает новых claims/materialization; точный PVC
удаляется с UID precondition, а replacement не считается прежним ресурсом.

## SSH credential и неопределённый внешний deploy

Для #1838 purpose `SSH_COMPOSE` необратим и отделён от application ENV. Нельзя
резервировать ранее опубликованный в ENV/RuntimeRevision либо раскрытый
секрет; проверка истории и смена purpose сериализуются с binding одним owner
lock. Старый snapshot и rejoin не обходят текущую purpose/revision eligibility.
Rotate/revoke и смена source/target/grant закрывают зависимые leases в owner
transaction. Короткий подписанный permit связывает exact target/host key,
release/input/effect, root/session/turn/attempt и монотонное поколение.

Worker получает SSH key только через отдельный broker method после повторной
проверки CP. Ни prompt, ни ENV модели, ни универсальный shell его не получают.
Утрата ACK/cancel не разрешает повторный deploy: durable remote journal и
owner receipt сохраняют UNKNOWN_OUTCOME, recovery читает состояние без effect.
Restart после reboot допускается только для existing exact container,
подтверждённого durable successful receipt; reserved/unknown попытка не
возобновляется автоматически.

Отзыв actor access проверяется для каждого скрыто используемого integration
source, а не только для основного target. Успешный прежний receipt и agent READ
binds не заменяют текущий canonical actor ACL источника; worker подтверждает
допуск у владельца перед скрытым чтением source credential либо Git release.

Постоянный отказ нового admission не переопределяет outcome старого effect.
Для SSH owner может атомарно закрепить отдельный необратимый admission block,
сохранив state, safe error, receipt, immutable pins и поколение invocation.
Transient failure, отмена, serialization и lock contention не становятся таким
решением. Bounded очередь обязана сохранять прогресс отбраковки между polls,
в том числе при полностью отклонённой странице; один старый UNKNOWN не блокирует
неограниченно следующие допустимые вызовы. Возврат доступа не снимает marker
автоматически. Owner Cancel закрывает исполнение, но не доказывает отсутствие
внешнего эффекта и не превращает UNKNOWN в подтверждённый terminal outcome.

Для каждого защищённого сервиса сверяют полный список методов из
сгенерированного описания gRPC с фактическим маршрутом серверного перехватчика.
Регистрации обработчика и записи в политике недостаточно. Для каждого метода
нужны проверка отказа до обработчика без удостоверенного клиента и сверка
области проекта с политикой. Если проект необязателен, отсутствие допустимо,
а переданный проект проверяют вместе с происхождением. Проверка полномочий
на входе не заменяет проверку разрешения у владельца состояния.

При подключении SSH или Kubernetes broker identity срок подготовки, preflight
и допуска к записи ограничивается минимальным действующим сроком всех
необходимых разрешений исходного пользователя. При shared-настройке учитываются
`integration.view`, `integration.manage` и `organization.manage`. Владелец
состояния проверяет допуск до и после фиксации транзакции, а срок попытки
хранится в ledger. Подтверждение транзакции после срока не выдаёт брокеру
допуск. Поздний receipt сохраняется как факт и не возобновляет право на запись
или подключение credential.

Для выполнения назначенного Kubernetes capability инициатору требуется
`integration.view`, действующий точный grant и проверенный root/RuntimeRevision;
право редактирования Connection `integration.manage` не подменяет этот допуск.
Одинаковый предикат применяется при создании invocation, claim/renew и перед
owner effect. Технический broker не наследует полномочия владельца платформы.
Тот же KUBE-only use predicate обязателен в effective capabilities, свежей
RuntimeRevision, personal launch preflight и immutable invocation credential pin. Внутренний SQL projection видимости не требует
management повторно после actor/grant admission. Discriminator сам по себе не
выдаёт authority: последующая exact package/delivery validation обязательна.
Legacy TOKEN-профили сохраняют прежний management predicate.
HumanGate относится к одному immutable child и не создаёт новый lease либо
общий допуск к соседним ресурсам. Отзыв прав, expiry и terminal закрывают также
связанные ожидающие уведомления: возможная начатая отправка остаётся UNKNOWN,
а подтверждённые отправки и receipts не переписываются.

Генерация mutation из наблюдённого JSON обязана сохранять точные числовые
значения незатронутых полей, включая целые числа вне точного диапазона float64.
Успешная проверка схемы не доказывает сохранность значения. Нельзя пропускать
целые контейнеры или массивы через теряющий точность generic diff и затем
выдавать результат за узкую одобренную команду. Используется точное построение
разрешённых полей либо квалифицированный lossless механизм; тест проверяет
фактический wire и результат применения patch, включая соседние поля и элементы.

### Локальное завершение и удалённый факт потока

У внешнего потока remote exit/status, локальное закрытие, положительный join и
полнота доставки являются разными фактами. Итог вышестоящего owner graph должен
проверять сохранённый typed terminal receipt исходного effect/stream, а не
считать remote SUCCESS доказательством локального COMPLETED. Это относится и к
нулевому выводу: отсутствие frames не доказывает успешную доставку либо join.
При LOST/неподтверждённом join удалённый известный исход сохраняется без
повышения внешнего результата до SUCCESS. Частичный неизменяемый artifact может
сохранить подтверждённый префикс после Stop, но не заменяет полноту результата.


## Поздний rejoin многофазного подписанного допуска

Исходные prerequisite refs, owner/role/material receipts и accepted cohort
закрепляются до первого эффекта и сохраняются при rejoin. Совпадение двух
свежих замен не доказывает прежнюю custody. После CAS нельзя повторно применять
predicate прежнего registry либо generation0: нужен отдельный forward reader,
связывающий exact intent/UID, operation/registry/base и фактический owner SQL.

Стабильный допуск читателя не замораживает snapshot первой delivery phase.
Монотонный owner protocol вправе пройти следующие SWITCH/RETIRE epochs той же
operation; изменение epoch допускается только с причинным owner readback.
Счётчик ACK может уменьшиться лишь на новой epoch, а числовая generation Secret
не заменяет подписанный required membership. Metadata custody и readiness
являются разными доказательствами.

Runtime phase, уже удерживающая journal lock, передаёт свой проверенный
plan/events в read-only consumer. Повторный вызов внешнего inspect того же
журнала под lock не является проверкой свежести и запрещён. До внешнего открытия
API сохраняются physical isolation и отдельный fresh signed owner terminal.

Новый workload с platform-worker grant требует полного server-owned допуска:
локальный signer allowlist, exact producer/operation policy, public trust projection,
включённый durable generation registry и совместимый closed watermark CHECK.
Готовность signer или подписанный authority snapshot не заменяют owner admission
прикладного grant. Новая регистрация вводится forward-only миграцией без сброса
поколений, instance high-watermarks, прежних ACL/RLS и backup authority.
Отсутствующая регистрация остаётся отказом; v1 fallback не обходит этот контракт.

## Проверка назначения при установке компонентов

Ветви установки через CLI и мастер используют один целевой контекст.
Обёртка kubectl не выбирает подключение за Helm. Перед вызовом Helm
каждый самостоятельный сценарий сбрасывает унаследованные параметры
`HELM_KUBE*` и устанавливает `HELM_KUBECONTEXT` из проверенного назначения.
Клиенты получают тот же kubeconfig. Нельзя менять текущий контекст оператора.

Мастер до первого обращения к кластеру проверяет автономный снимок
подключения. Изменяемые внешние ссылки на учётные данные запрещены.
При подтверждении и после завершения сверяют UID кластера и уже существовавшего
пространства Kodex. Смена UID после записи требует проверки последствий
без повторной установки. Для ClusterIssuer статус Ready принимается только
для проверенного имени, параметров ACME и текущего поколения объекта.

В инсталляторе после ожидания готовности trust-manager повторно сверяют UID,
поколение, пространство имён и метки выбранного Deployment. При удалении,
незавершённой остановке старых реплик и несовпадении числа готовых, доступных
и обновлённых реплик с заданным установка требует проверки оператором.

У OAuth2 Proxy при сверке развёрнутых аргументов проверяют полный набор
ролей и групп для каждого интерфейса. Для Grafana дополнительно сверяют
поле групп и полный список доменов перенаправления. Дополнительная роль,
группа или разрешённый домен считаются изменением политики доступа.

Отсутствие исключённой службы, привязки полномочий или временного секрета
подтверждает успешное чтение конкретного имени с пустым результатом
(`kubectl get … --ignore-not-found -o name`). Запрет чтения, сбой связи
и непустой ответ останавливают сверку. Для установки без Headlamp нужны
права чтения его Deployment и привязки `kodex-headlamp-admin`, чтобы
подтвердить отсутствие обоих объектов.

## Вместимость реестра полномочий RPC

До остановки API оператор проверяет суммарный размер значений всех ключей
целевой ConfigMap после подстановки OIDC и добавления реестра получателей.
Предел составляет 1 048 576 байт. Перед заменой нужна серверная проба
полного объекта с проверенными UID и resourceVersion. При изменении
реестра план утрачивает силу.

Для политик окружения начиная с 132 применяется компактная сериализация.
Отпечаток шаблона и отпечаток результата проверяются отдельно. Эталонные
байты прежних ревизий сохраняются. Промежуточный шаг из более нового
выпуска требует воспроизводимого восстановления ровно той версии,
которая указана в плане. Изменять хеши в журналах запрещено.
