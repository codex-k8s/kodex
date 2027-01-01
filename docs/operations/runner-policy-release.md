---
id: OPS-DOC-1258
title: Ограниченная выкладка runner и admission policy
type: runbook
status: approved
owner: manager
version: 1.2.2
updated: 2027-01-01
---

# Ограниченная выкладка runner и admission policy

Источники: #1031, #1223, #1258, #2593, `GUIDE-DOC-003`, `GUIDE-DOC-006`,
`ARCH-MC-010` и решение владельца от 2026-09-08 об ускоренной выкладке
неиспользуемого disposable приложения с допустимым простоем. Этот документ
описывает процедуру, а не результат выполненной приёмки.

Новый application source не заменяет runner внутри Kubernetes Job или
закреплённого RoleImage. В данном профиле новый runner сначала становится
точной trusted base для следующей сборки. Полный пользовательский build,
scan, SBOM, provenance, admission, promotion, публикация и выбранный rebind
остаются обязательными. Импорт OCI archive сам по себе не доказывает эту цепочку.

Каждая команда `runner-policy-transition.mjs` и `default-runner-transition.mjs` требует абсолютный
`--kubeconfig "$KUBECONFIG_PATH"` вместе с `--context`. Путь закрепляется в
bundle и плане. `prepare` также закрепляет UID PostgreSQL Pod/StatefulSet,
system identifier и OID базы; каждый owner read сверяет их до и после SQL.
Используется только контейнер `postgresql`, локальный socket, порт5432,
очищенное окружение и `psql -X --no-password`. Для portable публикации OCI `seed-local-image-supply-chain.sh` также требует
`--kubeconfig`; выбранный context может отличаться от `current-context` файла.
Старый bundle без этих pins
нужно заново подготовить чтением; он не допускается к apply.

## Границы и жизненный цикл

| Сценарий | Actor и authority | Владелец, эффект и отказ | Авторитетный readback |
| --- | --- | --- | --- |
| Подготовка | root SRE, явно выданный staging context | Чтение exact UID, spec, policy и owner DB; изменения отсутствуют | Private bundle, cluster/namespace UID, digests |
| Окно остановки | Тот же SRE, разрешение владельца | API временно получает replicas=0; прежнее число связано с digest bundle; Pod template и browser family не переписываются | Deployment UID/RV, отсутствие API replicas |
| Reader и пауза | Тот же SRE | Совместимый image-admission-controller принимает старое и versioned имя; `IMAGE_ADMISSION_CONTROLLER_PAUSE_NEW_RUNS=true` запрещает новые claim/promote cycles, но завершает существующие фазы | Ready controller, terminal Jobs, отсутствие рабочих PVC и pending owner states |
| Публикация базы | Отдельная существующая promotion identity | Только точный runner OCI digest; TLS с CA, точным SNI, client/application credentials; durable intent до import; UNKNOWN не повторяется автоматически | Registry digest readback; старые digest остаются доступны |
| Новая policy | SRE, Kubernetes RBAC/CAS | Новые immutable ConfigMap и Parameters, новая revision; старые ресурсы сохраняются. Catalog меняет только standard base | Полный canonical SHA256 payload и отдельные names/UID |
| Изменение входного контракта #2519 | SRE с разрешённым контекстом, точным UID установки и квитанцией опубликованного runner | `prepare` и повторное вычисление на `inspect/plan/apply` связывают новый дайджест с Git-ревизией образа. CP получает default и контракт одним CAS, builder переключается в своей фазе, RC в `sandbox`. При несовпадении источника, версии или потребителя окно остаётся закрытым | Перед `open` проверяются immutable policy, Parameters, обе ссылки default и оба поля контракта у трёх готовых Deployment. Исторические версии и квитанции сохраняются |
| Системная публикация #2519 | Bootstrap CP в транзакции организации системного помощника | При смене контракта и образа CP создаёт новое поколение штатного рецепта, сборку, системный артефакт, дочернюю версию окружения и запись аудита. Публикация вручную выбранных образов этим переходом запрещена | Контрольные суммы исходных опубликованных строк до и после исключения ровно подтверждённых новых строк обязаны совпасть. Проверяются связь поколений, авторство и параметры нового образа. Любое другое изменение закрывает переход |
| Стандартные окружения проектов #2519 | Тот же bootstrap CP в области каждого активного проекта с системным субъектом `sys_platform` | `prepare` закрепляет каждый активный штатный рецепт, текущие и закреплённые версии, привязки и настройки. В той же транзакции CP публикует по одному артефакту на разрешённый рецепт, переносит соответствующие версии и фиксирует аудит | После запуска CP до открытия API проверяется точное соответствие множества рецептов и групп версий, происхождение детей и аудит каждой публикации. Перенос после открытия, ручной образ или добавочная строка не допускаются |
| Согласованная пара default #2519 | Оператор того же закрытого окна с закреплённым пакетом политики | Если оба потребителя уже согласованы, default выполняет подтверждённое чтение с нулём записей. Частичное переключение не исправляется произвольным повтором | Сверка UID и полных спецификаций, активной политики, привязки sandbox и свидетельства закрытого окна до возвращения API |
| Смена образов допуска | Тот же оператор после публикации обоих OCI-образов | Пара точных ссылок из прежних репозиториев входит в новую revision. Аннотация tools получает дайджест из новой ссылки. Действуют те же maintenance, drain и CAS, что при смене runner | Два image pins в immutable policy и parameters, exact Job после переключения |
| Consumer switch | SRE, UID/resourceVersion CAS | VAP binding остаётся Deny; Control Plane получает политику, образ и каталог. BuildKit переключает базовый образ до сервиса сборки. Сервис сборки получает тот же образ и каталог, контроллер получает точное имя политики. При новой работе или drift следующая фаза закрыто отказывается | Spec digest каждого изменённого ресурса, ready rollout |
| Resume | SRE после переключения consumers | Удаляется только прежнее точное read permission, новые циклы возобновляются; API получает исходное число replicas | Новые Job policy pins, неизменность всех ранее опубликованных строк и проверка разрешённой системной публикации |
| Пользовательский RoleImage | Обычная проверенная owner session, существующие специализированные команды и grants | UI create/validate/build/admission/promotion/publish/rebind; версия, idempotency и effects принадлежат CP и существующим workers | Artifact/receipt/provenance/node pull и exact image новых runner Jobs |

У инфраструктурных фаз нет domain event: авторитетны Kubernetes resource
readback и owner DB. Существующие доменные commands, audit/outbox/inbox,
lease/claim/retry и terminal events не меняются. Неизвестный исход внешней
операции сохраняет intent; новый prefix не разрешает повтор эффекта.

До закрытия шлюза проверьте, что завершены сборки, допуск и продвижение
образов, все запуски и аренды. Запуск в состоянии `WAITING_HUMAN` может
продолжиться даже без действующей аренды. Оставьте шлюз доступным для
решения человека и дождитесь завершения запуска. Затем повторите проверку.

[Сверка политики](../../tools/release/runner-policy-readback.sql) принимает
только запуски в состояниях `SUCCEEDED`, `FAILED`, `CANCELLED` и аренды
в состояниях `COMPLETED`, `CANCELLED`, `EXPIRED`. При смене и согласовании
профиля изоляции [проверка под блокировкой](../../tools/install/provider_sandbox_transition.py)
также требует завершения всех узлов графа, включая запланированные и ожидающие.
Для узлов допустимы те же конечные состояния, что для запуска, и `SKIPPED`.
Неизвестное состояние блокирует переход.

SQL проверки политики выполняется только на чтение с ограничением времени.
После паузы не должно быть незавершённых admission Jobs и
рабочих PVC; terminal history удаляется только обычным lifecycle controller.
Новая работа блокирует дальнейший переход. Это профиль с простоем приложения,
он не доказывает конкурентную смену policy под build-нагрузкой.

`nodeReadbackImage`, runtime contract revision/digest, signer/trust,
credential generation и прежний runtime-controller default по умолчанию
сохраняются. После отдельной подтверждённой публикации runner можно передать
его exact pull reference через `--node-readback-image`; его digest обязан
совпадать с новым trusted runner digest. Новая пользовательская сборка получает обычный promoted `roles@digest`;
этот путь уже поддерживается runtime-controller. Существующие окружения и
attempts не перепривязываются автоматически. Default новых проектов можно
менять отдельной конфигурационной поставкой только после фактической
публикации нового artifact; данный инструмент default не меняет.

## Явный portable target для разрешённого тестового стенда

Решение владельца #2108 разрешает candidate в указанном локальном Kubernetes.
Portable renderer сохраняет `environment=production` как часть canonical profile;
менять эту метку ради staging helper запрещено. Вместо этого оба CLI
`runner-policy-transition.mjs` и `default-runner-transition.mjs` принимают
`--portable-target <private-json>` только при таком отдельном разрешении.

Canonical consumers могут читать policy через exact immutable `configMapKeyRef`.
Переход сохраняет такую форму и переключает только зарегистрированные ключи на
новую policy. Старый default runner остаётся закреплён прежней ConfigMap до
отдельного runtime binding/default перехода. Optional references, Secret,
неизвестный ключ, дубликат env и чужая ConfigMap закрыто отклоняются.

Если render содержит отдельную provider sandbox projection, перед default
переходом она перебазируется штатным `provider_sandbox_profile.reconcile_policy` на policy,
выбранную admission-controller. Сохраняется прежнее явное значение AppArmor,
обновляются exact source digest, node readback image, runtime env/marker и Deny
binding. Если включена подготовка образов, остановленный runtime-controller
получает новый default runner вместе с новой runtime-проекцией. Его startup
проверяет exact image в dry-run Pod под тем же Deny binding. Историческая
image policy и её Jobs остаются неизменными. Промежуточный
default readback не заменяет итоговый portable readback всей проекции; старый
source или расходящиеся env/binding считаются drift.

Для работы через интерфейс откройте `./install.sh --desktop` → «Вход и сеть»
→ «Изоляция поставщика». Переход выполняется с узла оператора под его
правами Kubernetes и PostgreSQL. Его используют в том числе в период
остановки API. Не запускайте одновременно вторую операцию в другом каталоге.

1. Выберите включение `kodex-provider-runtime`, отключение профиля или
   согласование политики. Отключение снимает защиту профиля для новых запусков.
   При включении предварительно проверьте наличие AppArmor на всех узлах.
2. Укажите точный контекст, доверенный kubeconfig, отдельный личный каталог
   `0700` и прежний манифест с SHA-256 из независимой ведомости.
   При необходимости выберите квитанцию завершения установки с SHA-256.
   Историческая сверенная квитанция требует явного выбора. Версии схем
   с отдельным SHA-256 допустимы только при согласовании политики.
3. «Подготовить план» создаёт `candidate.yaml` в каталоге операции тем же
   преобразованием, что и CLI, без перезаписи прежнего манифеста. В ходе
   проверки план сверяется с объектами кластера, проверяются отсутствие
   активных запусков и допустимость изменений на сервере. Сверьте профиль,
   UID кластера и оба SHA-256. До подтверждения записи в кластер нет.
4. После проверки резервной копии и остановки запусков, расписаний и
   вебхуков нажмите «Применить». Для согласования политики обработчик
   останавливает контроллер и проверяет отсутствие прежних Pod. Дождитесь
   готовности контроллера. Перед возвращением трафика проверьте проекцию
   и выполните остальные шаги выпуска своего профиля.
5. Если соединение прервалось, сохраните файлы операции. Выберите прежние
   параметры, нажмите «Сверить состояние». Для незаконченной операции
   появится действие «Продолжить». Оно требует нового подтверждения,
   прежних UID, свежей сверки журнала и повторного получения блокировок.
   При расхождении не начинайте переход заново.

Локальные тесты панели `test_portable_sandbox.py` входят в
`make test-install-contract`. В них подменены Kubernetes, PostgreSQL и
наблюдение за Pod. Для проверки реальных блокировок предназначен отдельный
`make test-provider-sandbox-native`.

Live-перенос выполняет `tools/install/provider_sandbox_transition.py` с явными
`--kubeconfig`, `--context` и `--reconcile-policy`. Previous render содержит
фактические старую и новую immutable policy, выбранный image-admission-controller,
старую runtime-проекцию, runtime-controller, Deny binding и installation profile.
Candidate получается только через `provider_sandbox_profile.py --reconcile-policy`;
оба SHA закрепляются до `plan`. При подготовке образов включите точную
immutable ConfigMap прежнего default, если ссылка отличается от старой policy.
После готовности runtime-controller `default-runner-transition.mjs` повторно
проверяет согласованность проекции. В обычной поставке он обновляет Control
Plane и подтверждает его стабилизацию. При смене контракта обе ссылки уже
согласованы и подтверждаются чтением, как описано ниже.
При откате держите API закрытым. Дождитесь завершения активных
аренд и остановки Pod runtime-controller. Восстановите согласованные прежние
binding и default runner в остановленном шаблоне, затем прежний default Control
Plane. Подтвердите его стабилизацию перед возвращением реплик и трафика.

После forward migration начальный installation profile может сохранять прежние
schema heads. В этом случае передаются `--schema-heads-file` и
`--schema-heads-sha256`: private JSON содержит три фактические положительные
версии `control-plane`, `internal-rpc-authority`, `email-bridge`. Это отдельный
immutable input плана; каждая версия проверяется чтением БД до и после перехода,
а прежний installation ConfigMap не переписывается.

Apply получает ограниченную SQL-блокировку runs/nodes/leases и workspace grants,
сверяет UID PostgreSQL Pod/StatefulSet и backend identity, останавливает
runtime-controller и проверяет общий Deployment→ReplicaSet→Pod join. Затем
создаёт новую проекцию, переключает binding и остановленный template, возвращает
прежнее число replicas и ждёт Ready. Неизвестный Pod, работающий init/debug
container и активный volume grant закрывают следующий шаг. История turn Pods
сохраняется. Для завершённого хода проверяется полный terminated status и
генерируемая runtime identity. Для окружения SESSION_WORKSPACE_V2 с четвёртым
контейнером workspace-executor дополнительно проверяются профиль, состав
контейнеров подготовки, идентификаторы Pod и аренды. Только при пересчёте
политики допускается такой завершённый Pod после подтверждения терминального
состояния аренды, запуска и узла в PostgreSQL и закрытия прав записи на том.
Для Failed Pod, остановившегося во время
инициализации, дополнительно проверяются UID, имя и ServiceAccount,
выведенные из аренды, отсутствие сетевой песочницы, завершённый префикс init
и полный статус каждого ещё не запускавшегося контейнера. Plan
закрепляет UID таких Pod и сверяет точные терминальные аренды, запуски и
узлы с owner PostgreSQL. Apply повторяет проверку под тем же fence,
который защищает выдачу workspace grants. Исчезновение или подмена Pod
между plan и первым apply требуют нового плана. При восстановлении уже
начатого перехода Kubernetes может завершить удаление сохранённого Pod.
Журнал хранит исходный UID и отклоняет новые и подменённые записи.
Проверена официальная документация
[Kubernetes Pod Lifecycle](https://kubernetes.io/docs/concepts/workloads/pods/pod-lifecycle/).
При потерянном ответе используйте прежний журнал, `readback` и явный
`apply --resume --maintenance-confirmed`. Перед повторением остановки или
создания проверьте фактическое состояние.

Stop/ready читают lineage по исходному UID Deployment. Замена объекта до bridge
или между CAS и readback закрывает операцию без перепривязки inventory.
При смене шаблона Kubernetes обновляет верхнеуровневую аннотацию
`deployment.kubernetes.io/revision`. Проверка ожидаемого Deployment принимает
корректный номер новой ревизии, сохраняя проверку UID, шаблона и управляемых
аннотаций. CAS и сохранённый readback продолжают закреплять фактическое
состояние. См. [Deployment в документации Kubernetes](https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#updating-a-deployment).
Создание новой проекции связывает UID API-ответа с последующим GET; потерянный
ответ по-прежнему требует reconciliation. Plan также dry-run проверяет оба
остановленных состояния controller. PostgreSQL18 metadata сериализует database
OID явно как `bigint`, а system identifier — как строку без потери точности;
форма и совпадение identity внутри fence проверяются на настоящей БД.
Проверена документация PostgreSQL18 через Context7:
[JSON creation functions](https://www.postgresql.org/docs/18/functions-json.html).

Закрытая схема `kodex.portable-runner-target/v1` содержит `context`, `clusterUID`,
`namespaceUID`, `installationUID`, `installationSHA256` и `resources`.
SHA256 закрепляет canonical JSON `data` существующего ConfigMap
`kodex-installation-profile` через `fingerprint`; UID кластера — UID `kube-system`.
Каждая запись `resources` содержит только `apiVersion`, `kind`, `name`, `uid`.
Это адресные существующие ConfigMap, Deployment, Role и
ImageAdmissionPolicyParameters в `kodex-system`, максимум16, без дубликатов.
Файл regular0600 хранится вне Git. Значения credentials в него не входят.

Перед каждым CLI вызовом читаются реальные cluster/namespace/installation pins.
Каждый изменяемый namespaced predecessor дополнительно требует совпадения UID,
owner labels Kodex и canonical `web-only/production`. ResourceVersion и spec
по-прежнему защищены существующим CAS. Digest profile входит в bundle/plan:
подмена файла между plan/apply закрыто отклоняется. Ранее созданные versioned
policy и catalog сохраняются, новая policy увеличивает revision. Метки ресурсов,
образы sidecar, schema БД, история сессий и bootstrap Jobs не меняются.

| Переход | Дополнительная portable граница | Прежние обязательные guards |
| --- | --- | --- |
| prepare / inspect | Свежие UID установки и адресные predecessor | Только чтение, immutable policy/catalog и exact digests |
| maintenance / reader | Profile digest + UID API/controller | Отсутствие активных owner runs/builds/leases, API=0 и pause новых claim |
| resources / binding / consumers | Те же predecessor и сохранённый bundle | Terminal Jobs, отсутствие рабочих PVC, closed admission, ordered CP/builder/controller |
| resume / open | Неизменённые scope и новый policy binding | Все consumers готовы, прежнее число API replicas восстановлено |
| default runner | Точные CP/runtime-controller UID | Published node readback, закрытый runtime binding, RollingUpdate и stabilization |
| drift / UNKNOWN | Scope mismatch запрещает mutation | Прежний intent не повторяется; отдельно readback, без автоматического восстановления |

Apply использует строки `APPLY-PORTABLE-RUNNER-POLICY` и
`APPLY-PORTABLE-DEFAULT-RUNNER`; это CLI precondition, не новое разрешение владельца.
Для публикации самой базы `seed-local-image-supply-chain.sh --component runner`
принимает тот же `--portable-target`. В profile добавляется UID Deployment
`kodex-image-registry-promotion`. Отдельный verifier читает cluster/namespace/
installation и этот ресурс до чтения registry credentials; только runner component
разрешён в portable режиме. Прежние exact archive/digest, mTLS, credential files,
отдельная promotion identity и authoritative registry readback сохраняются.
`--readback-only` позволяет разрешить UNKNOWN без повторной публикации.
Старый staging путь сохраняет прежние guards и строки. Portable reader recovery
этим расширением не вводится: `recovery-plan/recovery-apply` закрыто отклоняются.
Проверка `make test-runner-policy-transition` исполняет настоящий CLI с bounded
synthetic Kubernetes fixture, включая весь portable переход и потерянный ACK.
Она не заменяет installed image/admission/native session acceptance.

## Подготовка образов и публикация базы

Работа выполняется из точного доставленного checkout после PR/merge.
Следующая команда собирает и импортирует только новый reader image:

```bash
tools/dev/build-local-image-supply-chain.sh \
  --source-root "$SOURCE" --state-directory "$READER_STATE" \
  --component image-admission
```

В `READER_STATE/image-admission-image` находится exact reference. Остальные
authority, builder, tools и registry images эта команда не заменяет.
Новый runner собирается штатным runner image builder; его state содержит
`agent-runner-image` и exact OCI archive.

```bash
tools/dev/seed-local-image-supply-chain.sh --kubeconfig "$KUBECONFIG_PATH" --context "$CONTEXT" --k3s-sudo \
  --state-directory "$RUNNER_STATE" --tool-state-directory "$TOOLS_STATE" \
  --component runner --evidence "$NEW_PUBLICATION_EVIDENCE"
```

`--k3s-sudo` предназначен для SRE на disposable k3s host: все Kubernetes
вызовы, включая current-context и port-forward, идут через
`sudo -n k3s kubectl --context "$CONTEXT"`. Docker запускается от исходного
оператора, kubeconfig не копируется. Без флага сохраняется обычный kubectl
с уже настроенным kubeconfig.

`TOOLS_STATE` содержит ранее подготовленное имя tools image; перед запуском
оно разрешается в immutable Docker image ID. Runner-профиль не публикует
control-plane helper, frontend или role-input и не требует нового общего render.
При UNKNOWN сначала выполняется точный readback без import:

```bash
tools/dev/seed-local-image-supply-chain.sh --kubeconfig "$KUBECONFIG_PATH" --context "$CONTEXT" --k3s-sudo \
  --state-directory "$RUNNER_STATE" --tool-state-directory "$TOOLS_STATE" \
  --component runner --readback-only --evidence "$NEW_READBACK_EVIDENCE"
```

## Переход конфигурации

### Изменение схемы входа runner

При смене схемы v10 вместе с образом передавайте на каждом шаге
`runner-policy-transition.mjs` от `prepare` до `open` оба параметра
`--runner-source-pin "$RUNNER_STATE/agent-runner-source.json" --runner-contract-from-source`.
Обычная поставка без второго флага сохраняет предыдущий дайджест.
Используйте новую квалификацию одного проверенного коммита с актуальными
инструментами и всеми участниками перехода. Квитанция должна относиться
к тому же опубликованному OCI-образу. Его проверка и допуск остаются обязательными.
Из Git по `sourceRevision` читается обычный файл
`contracts/runtime-controller/v10/agent-runner-input.schema.json`. SHA-256
вычисляется по выводу `jq -cS .` с завершающим переводом строки.
Ревизия контракта остаётся 5. Произвольный ввод суммы не поддерживается.

Включите в разрешённую область portable target прежние immutable ConfigMap
политики из пар `*_ROLE_RUNTIME_CONTRACT_REVISION` и
`*_ROLE_RUNTIME_CONTRACT_SHA256` трёх потребителей. Поддерживаются две
литеральные записи либо две точные ссылки на общую карту с действующими
значениями. При наличии более ранней карты у RC включите её также в снимок
для `provider_sandbox_profile.py --reconcile-policy`. Этот шаг переносит
контракт RC одновременно с профилем и образом по умолчанию независимо от
настройки подготовки образов. Прежняя ссылка default должна вести на
действующую политику либо быть её точным литералом.
Применяйте обычные `plan/apply/readback` профиля в том же окне обслуживания.
Держите пользовательский API закрытым до сверки всех потребителей.
Сборка, допуск и продвижение пользовательских образов требуют новых
квитанций при смене контракта. При неопределённом исходе выполните сверку
с фактическим состоянием по прежнему плану до следующих действий.

В режиме изменения контракта `prepare` закрепляет количество, отпечатки
опубликованных привязок и полных строк артефактов. При запуске CP образ по
умолчанию уже должен соответствовать новому контракту. Если у системного
помощника выбран платформенный образ, в фазе `control-plane` ожидается
ровно один новый артефакт этого помощника. В той же транзакции установки
CP обновляет активные проекты, поскольку доверенная основа и образ
по умолчанию теперь совпадают. Вручную выбранные образы остаются без изменений.

Для каждого проекта `prepare` устанавливает единственный активный штатный
рецепт с подтверждённым образом прежней политики, системным субъектом и
сотрудником его роли. Учитываются окружения, в которых текущая либо отдельно
закреплённая версия использует штатный образ. Сохраняются отпечатки владельца,
версий, настроек, положения текущей версии и состава привязок.
Количество обновлений определяется этим снимком. Для каждого такого рецепта
ожидается один артефакт, независимо от числа использующих его версий.
Неоднозначный владелец, несколько подходящих рецептов в одном проекте,
неподтверждённая основа или неполный перенос блокируют поставку.

Проверка связывает новое поколение каждого рецепта, его активацию,
спецификацию, сборку, доказательства и аудит общей транзакции.
Каждая исходная версия должна получить дочернюю версию с теми же
настройками и соответствующей группой привязок следующего поколения.
Сверяются количество записей аудита по каждому окружению и контрольные
суммы всех прежних артефактов, включая предыдущие штатные образы.
Старая база при новом контракте, несвязанный прирост и изменение хотя бы
одной исторической строки приводят к `PUBLISHED_ARTIFACTS_CHANGED`.
Запись `APPLIED` означает, что повторять изменение CP вслепую нельзя.
Сохраните исходные пакет, план и журнал. До сверки оставьте API закрытым.

После `sandbox` на шагах `plan`, `apply` и `inspect` инструмента
`default-runner-transition.mjs` добавьте
`--contract-bundle "$NEW_PRIVATE_BUNDLE"`. Согласованная пара даёт
`DEFAULT_RUNNER_CONTRACT_READBACK` с нулём изменяемых целей. Сверка
подтверждает принадлежность закрытому окну, UID, готовность и спецификации
обоих потребителей. Ожидается `writes: 0` в квитанции. Откат одной ссылки,
включая возврат старого потребителя, останавливает переход. Перед `open`
оператор снова проверяет контракт, default, все старые строки и точную
системную публикацию. Обычная смена образа без смены контракта сохраняет
прежнюю процедуру обновления и стабилизации CP.

### Подготовка пакета

Bundle готовится read-only по фактически выбранной controller policy и CP catalog:

```bash
node tools/release/runner-policy-transition.mjs prepare --kubeconfig "$KUBECONFIG_PATH" --context "$CONTEXT" \
  --runner-digest "$RUNNER_DIGEST" \
  --node-readback-image "$PUBLISHED_RUNNER_REFERENCE" \
  --output "$NEW_PRIVATE_BUNDLE"
```

Bundle/plan/evidence хранятся вне source с правами 0600 в private directory.
Для runner-only перехода `--reader-image` обязан совпадать с exact image уже
готового `image-admission-controller`. Смена reader image выполняется отдельной
проверенной поставкой: один лишь корректный digest не доказывает поддержку
фактически выбранного versioned policy name. Эта проверка выполняется до
`maintenance`, поэтому несовместимый reader не останавливает API.

Для обновления комплекта scan/sign/admit возьмите пару опубликованных immutable
ссылок `toolsImage` и `admissionImage` из тех же репозиториев, что записаны в
действующей policy. Укажите текущий закреплённый дайджест runner:

```bash
node tools/release/runner-policy-transition.mjs prepare --kubeconfig "$KUBECONFIG_PATH" --context "$CONTEXT" \
  --runner-digest "$CURRENT_RUNNER_DIGEST" \
  --admission-tools-image "$PUBLISHED_TOOLS_REFERENCE" \
  --admission-job-image "$PUBLISHED_JOB_REFERENCE" \
  --output "$NEW_PRIVATE_BUNDLE"
```

Для portable профиля добавьте согласованный `--portable-target`. Перед
переключением проверьте, что валидатор из пары принимает канонические байты
манифеста текущего runner и отклоняет несовместимый манифест. После `open`
пересоберите синтетический образ и проверьте дайджест контейнера scan,
получение манифеста и результат допуска. Порядок фаз общий. [#2345](https://github.com/codex-k8s/kodex/issues/2345)

При отдельной portable-проекции sandbox пересчитайте её на выбранную новую
policy через описанную выше команду `--reconcile-policy` и проверьте readback
перед живой приёмкой. Настройка AppArmor берётся из действующей проекции.

Имена файлов новые; старые FAIL/UNKNOWN не перезаписываются. Последовательность:
`maintenance`, `reader`, `resources`, `binding`, `control-plane`,
`role-image-builder`, `controller`, `resume`, `open`.

Фаза `role-image-builder` сначала обновляет аннотацию базового дайджеста
в Deployment `kodex-buildkit`. Перед изменением сервиса сборки команда ждёт
его проверки готовности с настоящими сборкой и отправкой пробного образа.
Для смены только компонентов допуска при прежнем базовом образе Deployment
BuildKit сохраняется. В профиле portable включите существующий UID
`kodex-buildkit` в список ресурсов `--portable-target`.

### Повторная сверка перед записью сервиса сборки (#2593)

Оператор один раз подтверждает пару изменений в фазе `role-image-builder`.
Kubernetes может обновить `resourceVersion` сервиса сборки при изменении
готовности, пока идёт прогрев BuildKit. После первой подтверждённой записи
команда повторно рассчитывает оставшуюся часть плана через тот же контекст
и те же проверки, включая идентичность установки и PostgreSQL, публикации,
пустую очередь, паузу контроллера и окно обслуживания API.

| Что наблюдает оператор | Решение команды |
|---|---|
| При проверке исходного плана отличается контекст, UID, спецификация или версия записи | Применение запрещено. То же правило действует для всех планов с одной записью. |
| Первая запись подтверждена, BuildKit готов на точной целевой спецификации | Проверить прежние ограничения с единственным ожидаемым изменением спецификации BuildKit. Остаться должно ровно одно изменение `role-image-builder`. |
| Сервис сборки готов, его UID, поколение, управляемые метаданные, исходная и целевая спецификации совпадают | Записать в журнал намерение с версиями из плана и свежего чтения. Отправить один JSON Patch с проверкой UID и свежей версии. |
| Изменение контекста, отсутствие готовности или другой результат пересчёта до второго намерения | `FAIL`, второй запрос не отправлять. Сверить первую запись и заново спланировать остаток фазы. |
| Конфликт версии после намерения, потеря ответа или неполный readback | `UNKNOWN`, автоматического повтора нет. Сначала сверить авторитетное состояние. |

Сохранённый план остаётся неизменным. Перед второй записью команда ещё раз
читает `role-image-builder`. В строке `INTENT` сравните `plannedResourceVersion`
и `casResourceVersion`. В этом же намерении `planSHA256` относится к исходному
плану, `remainingSHA256` к пересчитанному остатку с актуальной версией.
Поля `uid`, `beforeSHA256` и `afterSHA256` связывают намерение с объектом
и обеими спецификациями. Версии сравниваются как строки без округления.

Если журнал заканчивается `FAIL` после `APPLIED` для BuildKit, проверьте
состояние обеих служб. Код `BUILDER_CONTINUATION_CHANGED` указывает
на расхождение объекта, состава перехода или готовности.
`PLAN_PRECONDITION_CHANGED` требует сверить исходный план, комплект
и ограничения оставшейся записи. Штатные проверки источников, очередей
и политик сохраняют собственные диагностические коды.

Сведения об условиях обновления проверены по [справочнику Kubernetes API](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.38/)
через Context7.

Учтите запас диска для прежнего и нового образов на нодах во время
rolling update. Если первый patch применился, а ответ потерялся, дождитесь
readback готового BuildKit на новой основе и создайте новый план той же фазы.
Он включит оставшееся изменение сервиса сборки. Перед `controller`,
`resume` и `open` команда сверяет закрепления и готовность обоих
компонентов с выбранной политикой. Если установленный BuildKit закреплён
на иной исторической основе, план останавливается до сверки и адресного
восстановления выбранного дайджеста.

### Запуск фазы

Для каждой фазы подготовьте отдельный план без записи и примените его
с явным подтверждением.

```bash
node tools/release/runner-policy-transition.mjs plan --kubeconfig "$KUBECONFIG_PATH" --context "$CONTEXT" \
  --bundle "$NEW_PRIVATE_BUNDLE" --reader-image "$READER_IMAGE" \
  --phase "$PHASE" --output "$NEW_PRIVATE_PLAN"
node tools/release/runner-policy-transition.mjs apply --kubeconfig "$KUBECONFIG_PATH" --context "$CONTEXT" \
  --bundle "$NEW_PRIVATE_BUNDLE" --reader-image "$READER_IMAGE" \
  --plan "$NEW_PRIVATE_PLAN" --evidence "$NEW_PRIVATE_EVIDENCE" \
  --confirm APPLY-STAGING-RUNNER-POLICY
```

`reader` сначала включает `PAUSE_NEW_RUNS` и поэтому допускает уже начатые
bounded Jobs и их workspace. Они продолжают работу до terminal outcome, а
следующая фаза `resources` закрыто требует нулевые active Jobs и PVC. Это
устраняет недостижимое ожидание пустого окна между циклическими claim Jobs.
Timeout наблюдателя не означает завершение команды: продолжить тот же handle.
CAS drift не исправляется force.

Если reader Deployment уже был заменён и journal завершился `UNKNOWN`, его
восстанавливает отдельный incident-linked CAS path. Plan принимает только
точный failed plan, последний `UNKNOWN`, текущий неготовый spec и ранее
доказанный immutable reader image. Apply сверяет UID/resourceVersion/полный
spec, меняет только application image, ждёт Ready и сохраняет pause. После
readback переход планируется заново с восстановленным reader image:

```bash
node tools/release/runner-policy-transition.mjs recovery-plan --kubeconfig "$KUBECONFIG_PATH" \
  --context "$CONTEXT" --failed-plan "$FAILED_READER_PLAN" \
  --failed-evidence "$FAILED_READER_EVIDENCE" \
  --reader-image "$LAST_READY_READER_IMAGE" --incident "$BUG_URL" \
  --output "$NEW_RECOVERY_PLAN"
node tools/release/runner-policy-transition.mjs recovery-apply --kubeconfig "$KUBECONFIG_PATH" \
  --context "$CONTEXT" --plan "$NEW_RECOVERY_PLAN" \
  --reader-image "$LAST_READY_READER_IMAGE" --incident "$BUG_URL" \
  --evidence "$NEW_RECOVERY_EVIDENCE" \
  --confirm RECOVER-STAGING-RUNNER-POLICY-READER
```

```bash
node tools/release/runner-policy-transition.mjs inspect --context "$CONTEXT" \
  --bundle "$NEW_PRIVATE_BUNDLE" --output "$NEW_PRIVATE_READBACK"
```

Partial/UNKNOWN требует авторитетного readback конкретного шага. Совпадающие
уже созданные immutable ресурсы и частично расширенное exact read permission
распознаются при новом плане. Старый apply не повторяется. При ином состоянии
нужен совместимый исправляющий PR. Legacy resource names, schema, revocation,
generation floor и admission history не откатываются. После выбора versioned
policy возврат прежнего reader binary несовместим. API открывается только
после возобновления совместимых consumers; при незавершённой фазе простой
явно остаётся незавершённым, не объявляется успешной выкладкой.

## Восстановление metadata выбранной policy

Renderer требует аннотацию `kodex.dev/admission-tools-sha256`, равную digest
закреплённого `toolsImage`. Подготовка следующей policy сохраняет эту связь.
Если ранее созданная policy потеряла аннотацию (#1279), отдельный инструмент
восстанавливает только metadata существующего ConfigMap. Его immutable data,
Parameters, binding, controller, revisions и уже созданные builds не меняются.
Остановка приложения и повторная публикация пользовательской сборки не нужны.

```bash
node tools/release/policy-tools-metadata.mjs plan --context "$CONTEXT" \
  --policy "$EXACT_SELECTED_POLICY" --output "$NEW_PRIVATE_PLAN"
node tools/release/policy-tools-metadata.mjs apply --context "$CONTEXT" \
  --plan "$NEW_PRIVATE_PLAN" --evidence "$NEW_PRIVATE_EVIDENCE" \
  --confirm REPAIR-STAGING-POLICY-TOOLS-METADATA
```

Plan сверяет выбранную immutable policy, полный payload digest, Parameters,
закрытый binding и controller, затем вызывает настоящий renderer всех пяти
фаз. Apply повторяет проверки, фиксирует durable intent и выполняет UID/RV CAS.
Уже существующая другая аннотация закрыто отклоняется. Readback доказывает
неизменность payload. При UNKNOWN сначала читать фактическую аннотацию и
состояние существующей сборки; старый apply и build не повторять.

## Проверки

Цель `make test-runner-policy-transition` запускает локальную регрессию #2593
с имитацией Kubernetes. В ней готовность меняет версию записи за время
раскатки BuildKit. Проверяются точный второй запрос, исходный план и журнал,
отказ до запроса при расхождении состояния и отсутствие повтора при конфликте
после записи намерения.

Отдельные проверки доступны следующими командами.

```bash
node --test tools/release/runner-policy-transition.test.mjs
GOMAXPROCS=2 GOWORK=off go -C services/jobs/role-image-builder test -p 2 -count=1 ./...
GOMAXPROCS=2 GOWORK=off go -C services/jobs/role-image-builder build -p 2 -o /dev/null ./...
GOMAXPROCS=2 scripts/tests/control-plane-postgres-test.sh '^(TestBootstrapComponent|TestWorkerGrantInstancesComponent)$'
bash -n tools/dev/build-local-image-supply-chain.sh
bash -n tools/dev/seed-local-image-supply-chain.sh
```

SQL readback включён в disposable PostgreSQL harness. Модель проверяет
corruption, точные names/owner, forward revision, сохранение старого helper,
паузы, Deny/RBAC, CAS drift и восстановление исходного числа API replicas.
Go tests проверяют продолжение прежних фаз при запрете новых циклов.
Фактические результаты команд и live операции фиксируются отдельно с SHA.
Полная CFG/runtime приёмка, активная mixed-policy нагрузка и обычные
независимые обновления/откаты остаются в #1031/#1223.

Актуальные документы проверены через Context7: Kubernetes ValidatingAdmissionPolicy
и RBAC (Deny при отсутствии Parameters, exact resourceNames), Docker buildx
OCI output и выбор build target. Секретные значения не входят в bundle или отчёт.

Проверенные контракты транспорта: Context7 `/websites/kubernetes_io`
([выбор одного kubeconfig и context](https://kubernetes.io/docs/concepts/configuration/organize-cluster-access-kubeconfig/))
и `/websites/postgresql/18`
([Unix socket и параметры libpq](https://www.postgresql.org/docs/18/libpq-connect.html),
[psql startup/password options](https://www.postgresql.org/docs/18/app-psql.html)).
Документация не заменяет проверку actual context/UID/backend на целевой установке.

## Срок ожидания обновления

При смене политики через `runner-policy-transition.mjs` по умолчанию отводится
900 секунд на обновление BuildKit и 300 секунд на каждое другое развёртывание.
Проверка готовности BuildKit загружает закреплённый базовый образ на каждой
новой реплике. При холодном кеше реплики могут проходить проверку последовательно.
В командах `apply` и `recovery-apply` оператор может задать общий срок ожидания
каждого развёртывания через `--rollout-timeout-seconds` от 30 до 3600 секунд.
Лимиты сотрудника и правила планировщика Kubernetes сохраняются.

Если в журнале `UNKNOWN`, сначала проверьте UID, фактическое состояние и
отпечаток spec каждого объекта по исходному плану. Дождитесь готовности
развёртывания. Сверьте результат `inspect`, создайте новый план той же фазы
с отдельным журналом и проверьте, что он включает только оставшиеся операции.
Повторно применять исходный план нельзя.
