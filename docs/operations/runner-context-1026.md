---
id: OPS-RUNNER-1026
title: Материализация Skills и памяти в agent-runner
type: operations
status: approved
owner: backend
version: 1.6.1
updated: 2027-01-01
---

# Контракт Skills/Memory

## Частичный расход и отказ после выполнения (#1073)

Источник GO-DOC-003 → CP назначает immutable revision/attempt/lease → runner
вызывает изолированный provider broker по UDS → provider возвращает проверенный
расход и native effects → runner передаёт timeline и terminal callback по
HTTPS/mTLS/bearer → controller проверяет exact execution binding → CP атомарно
фиксирует completion receipt, расход и terminal graph. Новых прав и событий нет;
используются существующие native-tool-call и CompleteExecution/read paths.

| Отказ | Обязательный результат |
| --- | --- |
| До provider execution | FAILED без выдуманного расхода |
| Provider execution вернул частичный результат и ошибку | FAILED с уже измеренным Usage, без повторного запуска provider |
| Чтение/commit обновлённого credential | Ошибка не подтверждает credential effect; broker сохраняет измеренный Usage и проверенные tool calls |
| Native timeline callback | FAILED сохраняет Usage; неподтверждённая timeline не выдаётся за успешно записанную |
| Workspace/quota/result/artifact/archive | FAILED сохраняет Usage независимо от публикации результата |
| Отмена или истечение execution context | Отдельный bounded completion budget доставляет тот же exact attempt payload |
| Потеря completion ACK | Повторяет неизменный callback receipt, не provider effect |

Операционная подготовка runtime отделена от управления turn, чтобы regression
проходил сам runTurn с настоящим HTTPS callback и управляемым локальным provider.
Production startup по-прежнему проверяет immutable context, workspace, profile,
артефакты и рабочий MCP до первой внешней операции. Эта оснастка не является
live provider/workspace acceptance.

Системная проверка также охватывает ошибки thread/read, provider shutdown и
captureRollout: наружу выходит только ранее проверенный Usage delta текущего
turn и безопасная native timeline, без неподтверждённого SessionID/архива/ответа.
Ошибка следующего protocol message не меняет последнее валидное измерение.
Broker сохраняет bounded read grace после отмены, закрывает дальнейшую запись
request и присоединяет callback отмены при выходе. Проверены Context7
`/golang/go/go1.26.7`: WithoutCancel, WithTimeout, AfterFunc и cancel/join.

Controller companion #1025 должен согласовать termination grace и admission с
суммой provider shutdown, credential commit, terminal delivery и cleanup. До
интеграции и render этого companion SIGTERM/deploy acceptance не заявляется.

Исправление private umask (#1026): materializeAt явно назначает через File.Chmod
точные 0750 каждому вложенному каталогу Skills/Memory и 0440 каждому файлу и
manifest. Descriptor открыт через confined os.Root; directory open запрещает
symlink. После назначения выполняется Stat readback, ошибки закрывают readiness
и очищают partial tree. Manifest по-прежнему фиксируется последним, verifyTree
и обязательный read-only mount не ослаблены. Process-wide umask не меняется.

Матрица: validated immutable snapshot → очистка прежнего дерева → nested
directory/file materialization → mode/size/digest readback → manifest → полный
verifyTree → startup barrier. Fetch/Chmod/Sync/Close/verification failure не
публикует готовый context; retry заново материализует точный snapshot. Это
локальный файл, нового domain event/authority или внешнего эффекта нет.

Локальный targeted contextfiles race PASS 8.704 s включает isolated subprocess
с umask 077, nested supporting files, Memory/manifest modes, cleanup после
source failure, закрытый descriptor Chmod failure и реальные bwrap writable
workspace/immutable Skill/Memory/new-context/symlink/traversal controls.
Полный runner vet/build PASS; gofmt и git diff --check PASS.
Исходный общий baseline 5bc370485 FAIL на materializeAt/verifyTree сохранён
как production defect создания 0750/0440 с учётом umask.
Context7 /golang/go: Root confinement, MkdirAll/OpenFile modes before umask,
File.Chmod и descriptor Fchmod. InputArtifact путь уже вызывает explicit
protectReadOnlyWorkspaceTrees; его materialization не изменена.

Источник: #1026, #1046, #1018; принятые MVP-UI-37 и MVP-UI-61.
SkillBundle, KodexMemoryRecord, role instructions, AGENTS.md, environment tools
и knowledge artifacts остаются разными типами. Никакой VFS path не является
источником полномочий либо путём материализации.

После фактического provider выполнения безопасная native tool timeline
фиксируется до повторной проверки workspace/quota. Если проверка отклоняет
результат, Run завершается ошибкой без result artifacts; уже совершённые
действия остаются в authoritative timeline. Startup barrier, свежая authority
callback и отсутствие raw command/output в событиях сохраняются. Это позволяет
отличить последующий quota failure от отказа запуска provider и выполняет
инвариант наблюдаемости частичного результата `AGENT-DOC-001`.

Дефект #1072: одновременные canary обходили временные файлы друг друга и
давали ложный `RUNTIME_IO_ERROR`; исходный regression воспроизвёл четыре
ошибки на здоровом workspace. Canary, публикация provenance, очистка outbox
и служебная запись prompt/instructions теперь согласованы `flock` на inode
workspace directory. Ожидание ограничено1s и более коротким caller context;
helper остаётся в общем2s бюджете. Lock не создаёт файлов, не наследуется
через exec и освобождается при закрытии FD либо гибели процесса. Он не
меняет ACL и не исключает пользовательские пути из quota/security checks.
Workspace volume — локальный `emptyDir`; lock не полагается на NFS session PVC.

Проверяются параллельные canary, publish/reset, отдельный процесс держателя,
отмена ожидающего, освобождение после crash и отказ symlink root. Первый
вариант regression с непрерывным повторным захватом одним worker исчерпал
новый1s lock budget; проверка filesystem race разделена на конечные
одновременные раунды, а ограничение contention проверяется отдельно.
Через Context7 проверен `/golang/sys`; семантика Linux `LOCK_EX|LOCK_NB`,
open-file-description и close проверена по
[flock(2)](https://man7.org/linux/man-pages/man2/flock.2.html).

## Producer и mounts

`libs/go/runtimecontract/context_snapshot.go` задаёт `RuntimeContextSnapshot`
со schema `kodex.runtime-context.v1`. Общая стыковка:

- `RunnerInput.ContextSnapshot *RuntimeContextSnapshot`, JSON `context_snapshot`;
- CP `RuntimeRevisionSnapshot.skill_bundles=69` отображается в `Skills`,
  `memory_records=70` в `Memories`; contract checkpoint CP `78a64f854`;
- CP сохраняет exact snapshot перед initial, workflow stage, automation,
  continuation и retry, включая явные пустые наборы;
- snapshot digest входит в RuntimeRevision и warm compatibility; изменение
  контекста несовместимо с повторным использованием старого materialized Pod;
- общий execution binding уже включает всё содержимое RunnerInput;
- отсутствие согласованного snapshot не разрешает взять latest, локальную
  память Codex, environment_tools или knowledge artifacts вместо него.

Snapshot содержит organization/project/agent из внешней execution lineage и
digest; каждый ресурс содержит revision ref/number/digest, exact binding
ref/version и provenance. Skill содержит bundle_ref, scan engine/digest/time,
name/description и file pins. Memory содержит record_ref, title/summary и retention.
CP проверяет lifecycle, project/agent scope, PUBLISHED/CLEAN, review и отсутствие
redaction до выдачи; эти mutable состояния не дублируются в runtime wire.
Request не может выдать себе binding либо review. Global assistant без Project
получает только явно пустые Skills/Memory, пока owner не определил иной scope.

File pin содержит относительный bundle path, artifact ref/revision,
`sha256:` digest и size. Байты не включаются в runtime JSON:
32 MiB/file, 64 MiB/bundle, 512 MiB суммарно. Snapshot остаётся в пределах
существующего 2 MiB input; превышение отклоняется, не обрезается.
Digest snapshot: SHA256 lowercase hex от Go JSON typed snapshot с пустым
полем digest. Порядок массивов сохраняется producer; consumer не пересортировывает
их перед проверкой.

| Компонент | Mount | Доступ |
| --- | --- | --- |
| runtime init | отдельный volume `/workspace/context` | RW до startup barrier |
| runner | тот же volume `/workspace/context` | RO |
| provider | тот же volume `/workspace/context` | RO |
| agent shell | наследует provider mount namespace | RO |
| agent workspace/outbox | существующий `/workspace` | прежний writable scope и quota |

Контекст не помещается в writable CODEX_HOME. Init полностью очищает предыдущие
`skills`, `memory`, `manifest.json`, получает файлы, проверяет их и публикует
manifest последним. Ошибка оставляет runtime неготовым. Provider не получает
authority credentials либо право обновлять это дерево. Права файлов 0440,
директорий 0750; группа 29000 наследуется от принадлежащего controller volume.
Проверка рабочего пути требует фактического read-only filesystem, одного hardlink,
точного набора файлов и отсутствия symlink, устройств, FIFO и traversal.

## Точный callback

Используется существующий HTTPS/mTLS execution-scoped путь controller:

`GET /v1/executions/{lease}/artifacts/{artifactRef}`

Закрытые query fields: `context_kind=SKILL_BUNDLE`, `skill_ref`,
`skill_revision_ref`, `skill_path`, `artifact_revision`. Существующие bearer и
execution headers неизменны. Controller сначала разрешает active execution,
полную RuntimeRevision/attempt/fence и точную запись snapshot, затем вызывает
принадлежащий CP защищённый exact artifact read. Совпадение ID без membership
недостаточно. Обычный artifact callback не становится raw proxy.

Ответ 200 содержит exact Content-Type, Content-Length и
`X-Kodex-Artifact-Digest`. Runner ограниченно пишет один поток и проверяет digest.
Чужой scope, removed binding, revoked grant, expired retention, incomplete
snapshot и несовпавшая revision отклоняются до процесса. Новых доменных событий
нет; owner read paths RuntimeRevision, claim и completion остаются у CP.

## Жизненный цикл

| Переход | Producer | Consumer |
| --- | --- | --- |
| Initial | CP разрешает grants/bindings, фиксирует snapshot | Init загружает exact files, runner проверяет перед запуском |
| Workflow stage | CP назначает stage/agent/attempt pins | Тот же проверенный путь, без чтения текущего stage state |
| Automation | CP назначает occurrence/attempt snapshot | Никакого самостоятельного поиска контекста по расписанию |
| Continuation | Новая RuntimeRevision и service blocks | Старое дерево не принимается по manifest attempt/revision |
| Retry | Новая attempt/grant, immutable pins | Материализация заново, без переноса mutable context |
| Renew lease | Та же attempt и snapshot | Нельзя подменить snapshot продлением lease |
| Remove/retention/revoke | Owner закрывает eligibility/grant | Новая попытка не получает удалённый контекст; expiry проверяется перед процессом |
| Complete/cancel/expiry | Owner закрывает execution graph | Процесс останавливается существующим lifecycle; completion exact attempt |

Для always-hot SystemAssistant manifest сохраняет session и exact snapshot,
но не номер очередной attempt: одинаковые pins допускают следующий turn без
записи в RO volume. Execution binding каждой attempt остаётся отдельным.
Изменение pins требует нового Pod. Обычный runner дополнительно сверяет
runtime revision, turn и attempt в manifest. Retention ограничивает deadline
активного процесса, а не только проверяется при старте.

Повторное использование provider thread допустимо только при совпавшем
predecessor context digest. При удалении или изменении контекста CP/controller
должны выдать новый thread с серверным continuation prompt, без прежнего
CodexSessionID: очистка файлов не удаляет память из истории старого thread.
Consumer не выводит полномочия из приватного архива Codex.

## Provider discovery

Перед thread/start либо thread/resume runner устанавливает единственный
extra root `/workspace/context/skills`, перечитывает skills/list с forceReload,
отключает найденные unbound Skills и сверяет exact name/description/path
вторым чтением. Отсутствующий pinned Skill или неотключённый посторонний Skill
закрыто останавливает запуск. В turn/start Skills передаются нативными input
items `type=skill`; память передаётся отдельно как `kodex.provider-memory.v1`
с полными typed records и immutable runtime/context digests.

Локальные `features.memories`, `memories.generate_memories` и
`memories.use_memories` явно выключены. Пустая память передаётся как `records:[]`,
а не пропускается. Исходный серверный prompt остаётся отдельным input item.

## Координация и проверка

Bohr владеет CP Proto/SQL/policy и shared RunnerInput wiring. Root владеет
controller hydration/callback lookup, warm replacement, workspace policy и
deploy/mount/admission render. #1026 не меняет эти файлы параллельно.
Эта карта фиксирует интерфейс интеграции, а не заявляет, что producer/controller
стыковка уже готова. Полный результат требует проверки интегрированного дерева.

Проверены Context7 `/openai/codex` и официальные
[Skills](https://learn.chatgpt.com/docs/build-skills),
[Memories](https://learn.chatgpt.com/docs/customization/memories).
SKILL.md имеет YAML frontmatter name/description и инструкции; memory local state
Codex не является платформенным API. Provider representation проверяется отдельно
от source digest и не подменяет принадлежащий серверу prompt.

Точные поля `skills/extraRoots/set`, `skills/list`, `skills/config/write` и
native Skill input сверены также с JSON Schema, сгенерированной самим
зафиксированным `@openai/codex@0.152.0` через
`codex app-server generate-json-schema`. Это проверка формата, не live model call.

| Критерий | Воспроизводимое доказательство | Граница проверки |
| --- | --- | --- |
| Exact snapshot, tenant, bindings, digest, retention | runtimecontract `TestRuntimeContextSnapshotExactPins`, `TestContextSnapshotIsBoundToExecutionAndWarmCompatibility`, `TestMemoryRetentionBoundsActiveExecution` | Локальные unit/race |
| Bounded fetch без arbitrary path | callback `TestSkillCallbackUsesExactExecutionAndContextPins`; contextfiles `TestPartialAndOverBudgetFetchNeverPublishManifest` | Fake HTTPS, без живого controller |
| Очистка removed context, новая attempt, warm pins | contextfiles `TestMaterializesExactSkillAndMemoryThenClearsRemovedContext`, `TestWarmContextReusesOnlyIdenticalPins` | Реальные временные файлы |
| Traversal, symlink, hardlink, FIFO, corruption | contextfiles `TestContextRejectsCorruptUnsafeAndAdditionalFiles`, `TestMaterializerDoesNotFollowOldSymlinks` | Реальная файловая система |
| RO context и writable workspace | `TestContextReadOnlyMountAndWritableWorkspaceProcesses` | bwrap, non-root UID 1000, create/read/replace/delete и запрещённые записи |
| Native Skills и typed Memory | codex `TestProviderContextUsesNativeSkillAndExactMemoryPins`, `TestProviderDiscoveryReconcilesExactSkillsInRealProcess` | Реальный fake app-server process, без model API |
| Публичный targeted профиль | `make test-agent-runner`; `go test -race -count=1 ./...` в runner и runtimecontract; `go vet ./...` в runner | Существующий schema/render; новые mounts проверяет root |
| Полная owner/controller стыковка и thread reset | Интеграционный тест после CP/controller изменений | NOT RUN в consumer WT |
| Live provider, staging, deploy, полный baseline | Отдельный допуск и итоговая проверка root | NOT RUN |

Runtime ошибки содержат только безопасную машинную причину, без bodies, paths,
provenance payload или credential. Deploy, live provider и общий baseline
выполняются только root после отдельного допуска. Ручное исправление snapshot,
chmod вместо read-only mount и unsafe fallback запрещены.

## Ограниченная проверка записи

Из интеграционного checkpoint controller `2f4619188` перенесены только
принадлежащие runner изменения и согласованное правило shared workspace
policy: `/workspace/context` read-only. CP consumer этого правила реализован
в #1046 (`8125c13db`, включён в `98a71da1e`); прежние snapshots с четырьмя
правилами несовместимы, поэтому требуется совместная поставка producer/runner.
Текущий draft дополнительно содержит exact controller prerequisite для
согласованного v7 контракта; после слияния #1025 его diff нормализуется.

Readiness больше не выполняет файловые syscall из HTTP handler. Monitor
запускает `runtime-workspace-canary` с бюджетом 2 секунды, затем 1 секунда
отводится на cleanup после SIGTERM. Процесс ограниченно завершается и
ожидается; credentials из environment не передаются. Проверка повторяется
через 5 секунд, результат старше 10 секунд отвергается. Остановка monitor
отменяет проверку, ожидает её завершения и очищает readiness snapshot.

Canary проверяет create/read/atomic-replace/read/delete в writable дереве,
исключает immutable context из writable quota, отвергает FIFO/hardlink и
удаляет временные файлы при кооперативной отмене. Зависший файловый syscall
не маскируется положительным health. Init и completion используют тот же
ограниченный helper. Проверки non-root записи, cancellation/cleanup,
timeout/kill/Wait и отсутствия I/O в readiness входят в runner race suite.

При передаче артефактов role-runtime удерживает блокировку рабочей области
от начала сбора до завершения отправки, включая повторы. Создание и удаление
служебного каталога меняет время модификации родителя и мешает повторно
открыть проверенный файл. Пока идёт передача, фоновая проба может не получить
блокировку в пределах своего срока. Такой результат не подтверждает готовность.
После завершения или отмены отправки блокировка снимается. Режимы без
публикации артефактов эту блокировку при отправке не берут.

## Учёт расхода после ответа провайдера (#1073)

Источником Usage является завершённый ответ provider broker. Последующий
локальный отказ не отменяет уже потраченные input/output/cache/reasoning tokens.
`runTurn` сохраняет native timeline, затем передаёт исходный Result в завершение
turn. Все локальные FAILED callbacks используют исходный Usage; коды ошибок
остаются прежними, включая нормализацию workspace failure в
`RUNTIME_INPUT_INVALID`.

| Путь | Terminal callback | Usage и восстановление |
| --- | --- | --- |
| Отказ до ответа провайдера | FAILED с прежним безопасным кодом | Нулевой, расход не выдумывается |
| Отказ workspace/quota после ответа | FAILED / RUNTIME_INPUT_INVALID | Из Result, также после отмены контекста |
| Непригодное final message | FAILED / PROVIDER_RESPONSE_INVALID | Из Result; пустота, размер и UTF-8 проверяются до публикации |
| Отказ PublishResult | FAILED / RUNTIME_INPUT_INVALID | Из Result, успешные artifacts не объявляются |
| Отказ сбора artifacts либо completion validation | FAILED / PROVIDER_RESPONSE_INVALID | Из Result; непригодные artifacts/archive не передаются |
| Terminal provider failure либо успех | Существующий FAILED/SUCCEEDED | Исходный Usage сохраняется |
| Потеря ACK completion | Повтор того же bounded callback | Байты payload и Usage не меняются; новый provider turn не запускается |

Authority пути не меняется: exact execution ticket и mTLS → существующий
controller completion endpoint → owner receipt/runtime transition. Runner не
публикует новое событие и не меняет owner schema. Owner-side effect/receipt
дедупликация остаётся у controller/CP; локальная оснастка не выдаётся за проверку
их PostgreSQL реализации.

`TestExecutedTurnFailurePreservesUsageInRetriedCallback` проверяет эти ветки
через фактический TLS client, exact revision/attempt headers и callback fixture,
которая сохраняет receipt, возвращает временную ошибку вместо ACK и сравнивает
повтор побайтно. PublishResult и сбор artifacts исполняются на настоящем
временном workspace. Workspace-check передаётся как внутренний port; production
использует прежний bounded helper без изменения его deadline или safeErrorCode.

Публичная проверка: `make test-agent-runner`; отдельная race-регрессия:
`go test -race ./internal/app -run TestExecutedTurnFailurePreservesUsageInRetriedCallback -count=1`
из каталога runner. Ручная проверка после интеграции: получить известный Usage,
вызвать post-provider отказ и сверить FAILED receipt с исходным расходом.
Live provider и развёртывание этим локальным тестом не проверяются.

Локальный результат #1073: targeted callback race PASS 6.696s; полный runner
race PASS (app 15.846s), vet/build PASS; `make test-agent-runner` PASS, включая
runtimecontract, runner и schema/RBAC/NetworkPolicy render. Первый полный race
упал на AF_UNIX limit из-за длинного private TMPDIR, повтор с коротким каталогом
прошёл без изменения production либо тестовых assertions. Live provider,
новый Docker image и staging/production для исправления не запускались.

## Аудит текущего OpenCode runtime ([#2514](https://github.com/codex-k8s/kodex/issues/2514))

Проверяемая исходная ревизия `b6aef3578` использует OpenCode 2.4.6.
Исторический раздел Provider discovery описывает прежний Codex app-server.
В текущем runtime CP выбирает допустимые назначения и закрепляет их версии
в RuntimeRevision. Контроллер передаёт типизированный snapshot и привязанный
к исполнению file callback. Init проверяет версии, дайджесты, layout и
выдаёт runtime отдельный read-only mount. Runner сверяет те же pins перед
запуском OpenCode. Config и нативный plugin закрывают инструменты по умолчанию.

| Сценарий | Существующий механизм | Проверка исходной ревизии | Пробел и изменение |
| --- | --- | --- | --- |
| Оригинал, рабочая копия, результаты и знания | Read-only `/workspace/input`, `/workspace/knowledge`, копии в `/workspace/work/input`. Черновики в work, публикация через ограниченный outbox. Remote artifact read через текущий file catalog | Прослежено статически; изолированные runner/callback проверки выделены | Нужна многоходовая проверка чтения, поиска, записи, публикации, скачивания с точной сверкой байтов |
| Передача файла сотруднику | Вложение и delegated scope разрешаются владельцем отдельно для каждого получателя. В Model admission повторно проверяются права | PASS, native fixture с synthetic upstream проверяет байты и отказ по отзыву | Проверить делегирование и скачивание результата с двумя разрешёнными областями и запретом для второй |
| Локальные инструменты сотрудника и помощников | Workspace MCP доступен для допущенного проектного сотрудника с workspace-write. Помощники имеют owner-selected каталоги, привязанные к роли и контексту | Прослежено статически; принудительное наличие установленной команды полномочий не даёт | Отдельно проследить и выполнить штатный путь работы с файлами для каждого из трёх профилей, включая отсутствие полномочий |
| Чтение памяти | Owner revision содержит title и summary, материализует read-only запись. Обычный V2 prompt добавляет typed records в user message | Подтверждено по runner коду | Передавать текущий контекст без внутренних метаданных, в том числе у work-message pump. Старый user message может сохранять более раннюю редакцию |
| Запись и новый запуск | Owner CRUD памяти независимо от runtime. Опубликованная неизменяемая ревизия доступна в новой сессии через привязку | Статически доказано отсутствие штатного runtime memory-write tool | Сохранить read-only mount. Допустить только авторизованную команду владельца с версией, scope, идемпотентностью и безопасным аудитом |
| Native skill и относительные файлы | Публикация и проверка версии есть. Runner дословно добавляет корневой `SKILL.md` к текущим инструкциям. Native tool и пути к его ресурсам отсутствуют в catalog | Статически подтверждено; real native binding NOT RUN | Использовать только текущие проверенные bundles с доступом к разрешённым относительным путям, управляемым каталогом имён и описаний |
| Скрипты skill | Публикационная политика принимает заданные типы документов и ресурсов. Полномочие на команду приходит из отдельной программы окружения | Статически подтверждено отсутствие общего shell/native bash | Любое исполнение связывать с уже утверждённой командой окружения. Проверить явный отказ вне её разрешения |
| Интернет | Execution policy раздельно определяет tools и egress, включая host/domain и HTTP method. Браузер инструментов и сетевой доступ имеют разные источники допуска | Наблюдение закреплённого upstream и установленных сетевых правил NOT RUN | Локальные HTTPS fixtures для разрешённого адреса, запрета домена, отключённого режима, redirect и запрета записи |

Context7 подтвердил прогрессивное чтение `SKILL.md`, ссылок и файлов для
Codex CLI. Индекс OpenCode в Context7 предоставил документацию `dev`, поэтому
реализацию native `skill` и разрешения сверили с тегом 2.4.6.
[Skills в Codex](https://learn.chatgpt.com/docs/build-skills) ·
[Инструмент skill v2.4.6](https://github.com/anomalyco/opencode/blob/v2.4.6/packages/core/src/tool/plugin/skill.ts) ·
[Загрузка skills v2.4.6](https://github.com/anomalyco/opencode/blob/v2.4.6/packages/core/src/config/plugin/skill.ts)

### Исходники сценариев навыка

Импорт папки навыка сохраняет относительные имена вида
`scripts/check.sh` и `scripts/examples/check.sh`. Сервер допускает эти
файлы как ограниченный UTF-8 текст без NUL. Общая проверка артефактов и
проверка пакета сохраняют карантин для исполняемых заголовков, включая
shebang `#!`. Для этого формата исходник начинается с команды или комментария.

Схемы нативного `skill` и `read_skill_file` перечисляют ID навыков из текущего
снимка. Отображаемое имя помогает найти навык в списке. Вызов принимает точный ID.
OpenCode показывает точный относительный путь при выборе навыка.
`read_skill_file` возвращает до 256 КиБ исходного текста из опубликованной
версии. Файл лежит в области контекста только для чтения. Для запуска
сотрудник сохраняет рабочую копию в `work` и вызывает заранее разрешённый
`bash` с путём этой копии через `workspace_run_workspace_tool`. Допуск
команды зависит от образа и опубликованного окружения. В новой ревизии без
привязки к навыку OpenCode исключает прежнее содержимое из запроса модели.

Подготовка контекста читает до двух закреплённых файлов одновременно. Файл
остается привязан к своей редакции, размеру и дайджесту. Инициализатор проверяет
все результаты до публикации манифеста. Временный HTTP 503 до начала чтения
можно повторить в пределах прежнего таймаута с повторной проверкой доступа.
При сбое инициализатор дожидается обоих обработчиков и удаляет неполный
контекст.

### Сетевые возможности

Управляемый инструмент `read_public_web` доступен для обычного хода сотрудника
с опубликованным режимом `FULL_PUBLIC` либо разрешением `GET` в
`ALLOWLIST_READ_ONLY` или `ALLOWLIST_FULL`. Запуски
системного и проектного помощников исключены из этого профиля. Штатные
`webfetch` и веб-поиск OpenCode выключены. Команды окружения выполняются
в изолированном исполнителе без реквизитов веб-прокси. Маршрут модели
проверяется отдельно.

| Переход | Источник допуска и проверка | Авторитетный результат |
| --- | --- | --- |
| Публикация, привязка и новый запуск | Владелец использует обычную привилегированную публикацию среды. Control Plane фиксирует привязку, права и режим сети в immutable RuntimeRevision | Каталог MCP содержит инструмент для подходящего хода. Каталог описывает инструмент и не выдаёт сетевой допуск |
| Вызов | Защищённый runtime вызывает MCP с точным токеном исполнения. Runtime Controller передаёт координаты текущей аренды и адрес запроса в `RuntimeWorkService.AuthorizeRuntimeWebRead`. Control Plane сверяет действующую аренду, редакцию, инициатора, права и опубликованную привязку | При отказе запроса во внешнюю сеть нет. Допуск закреплён за проверенным адресом и запросом |
| Запрос и перенаправление | Runtime Controller выдаёт краткоживущий подписанный допуск на точный `GET` и адрес. Контроллер передаёт допуск через TLS 1.3 на отдельный порт egress с проверкой SNI и выделенного CA. Egress проверяет область запроса, все DNS-адреса и сертификат HTTPS-сайта. Для каждого перенаправления нужна свежая проверка владельца | Ответ возвращается как ограниченный UTF-8 текст. Учётные данные, cookies и возможность записи в инструменте отсутствуют |
| Выдача, отзыв и отмена | Перед возвратом байтов Runtime Controller ещё раз проверяет текущий допуск на адрес ответа. Смена редакции, отзыв прав или завершение аренды закрывают выдачу. Отмена и общий таймаут закрывают локальный запрос | Штатное аудиторское событие MCP хранит состояние вызова и метод `GET`. Модель получает адрес в аргументах инструмента и ограниченный текст в его результате. Для следующей попытки создаётся новый допуск после проверки |

Разрешены публичные HTTPS-адреса на порту 443. В `FULL_PUBLIC` также
можно явно выбрать HTTP на порту 80 без гарантии подлинности сайта.
Переход с HTTPS на HTTP запрещён. Чтение возвращает до 32 КиБ UTF-8 текста
при успешном HTTP-ответе. Допускаются не более трёх переадресаций за 12 секунд
общего бюджета. Источник передаётся модели как внешние данные.

В управляемом рабочем каталоге с разрешением на запись доступен отдельный
`workspace_download_public_file`. Аргументы `url` и `path` задают источник
и новый файл в `work`. Произвольный формат передаётся потоком в пределах
свободной квоты. На каждый запрос к сайту действует срок подписанного допуска
20 секунд, на всю цепочку также действуют сроки инструмента и передачи файла.
Подтверждение хеша завершает загрузку после проверки текущего доступа.
[Карта вызовов и проверка отказов](../acceptance/network-2519.md).

Для защищённого источника с закреплённым JSON-ресурсом доступен профиль
`https-json` при настроенном подключении и отдельном разрешении интеграции.
[Исходники webfetch v2.4.6](https://github.com/anomalyco/opencode/blob/v2.4.6/packages/core/src/tool/plugin/webfetch.ts)

#### Поставка допуска к публичному чтению

При обновлении защищённой установки с policy 123 используйте
`--policy-transition RUNTIME_WEB_READ_123_124`. Переход добавляет только
`AuthorizeRuntimeWebRead` для `runtime-controller`. Исходник policy 123,
реестр получателей ключей и схема БД сохраняются. Render с политикой 124
и фактическую immutable projection сверяйте по отпечаткам конкретной установки.
Для новой установки policy 124 уже входит в штатный render.

1. Закрепите чистый исходный SHA и разрешённый portable target. Передавайте
   явные `--context` и `--kubeconfig`. Выполните close через
   `component-api-maintenance.mjs`, затем isolate через
   `component-api-traffic.mjs` с профилем 123→124. Сохраните отдельные
   планы и журналы. Перед каждым apply сверяйте `--approved-plan-sha`.
   Дождитесь остановки старых gateway Pods и пустых EndpointSlice.
2. Выполните `authority-rotation-transition.mjs plan --action rotate` с
   `--source`, `--revision`, `--portable-target`, профилем 123→124,
   параметрами `--maintenance-plan`, `--maintenance-evidence`,
   `--traffic-plan` и `--traffic-evidence`. Выполните apply сохранённого
   плана с отдельным `--evidence` и `--confirm APPLY-RUNTIME-WEB-READ-AUTHORITY`.
   Подтвердите CAS реестра, перезапуск publisher и идентичность Job.
   При потере ACK используйте resume исходной операции и её журнала.
3. Выполните open через `component-api-maintenance.mjs` с журналами close
   и isolation. Оставьте Service изолированным, пока gateway подтверждает
   получение политики. Запланируйте `control-plane-policy-projection.mjs`
   с тем же target, профилем и четырьмя путями admission. Выполните apply
   с отдельным журналом и `--confirm APPLY-RUNTIME-WEB-READ-PROJECTION`.
   После rollout Control Plane выполните observe. Сверьте указатель Deployment,
   UID immutable ConfigMap, точные OCI digest Control Plane, runtime-controller
   и egress-gateway и итоговые сетевые правила рендера.
4. Для возврата Service подготовьте отдельный
   `authority-rotation-transition.mjs plan --action status` и вызовите apply.
   `component-api-traffic.mjs plan --action restore` и apply должны подтвердить
   свежий owner `RETIRED` с предусмотренными readbacks, готовность Control Plane
   и gateway, точную projection 124 и исходный журнал isolation. Для планирования
   и применения restore используйте отдельные status Job. На больших установках
   запустите соответствующий status Job после `WAITING_FOR_AUTHORITY_STATUS`
   при `--await-authority-status true`. Возвращайте трафик только с доказанным
   исходом предыдущего шага и в пределах окна свежести.

Применяется тот же [протокол изоляции и восстановления трафика](unified-chat-navigation.md#защищённая-поставка-policy-121).

### Текущий контекст запроса модели

Runner передаёт заголовки и выдержки разрешённых записей памяти основному
model request как данные при текущем пользовательском сообщении. Метод
используется и для работы из очереди. В запрос не попадают ссылки записей,
дайджесты, provenance и другие атрибуты хранения. Пустая ревизия не добавляет
память к запросу. Сами записи не записываются в native user message и не
добавляются к отдельному запросу compaction. Существующий разговор сохраняется,
включая ранее присланные пользователем сведения и сформированные моделью ответы.

Native `skill` описывает и загружает только навыки текущей ревизии. Выданное
модели имя навыка обозначает элемент текущего каталога. Путь ресурса задаётся
относительно данного навыка. `read_skill_file` проверяет принадлежность пути
каталогу, размер и digest фактических байтов. Поддерживаются файлы UTF-8
Markdown, text, JSON и CSV до 256 КиБ. Произвольные файловые пути, кодовый
режим, native `read` и shell остаются закрыты. Публикация ресурса не выдаёт
право запустить программу. Изображения могут быть ресурсами опубликованного
bundle, их чтение этим текстовым инструментом заканчивается явным отказом.

Прямой результат инструмента навыка хранится в истории. При переходе в новый
provider process модель получает предложение актуальной загрузки вместо
старого прямого payload. Неизвестный и недопущенный путь возвращает безопасную
ошибку. Выданный пользователю ответ модели может содержать уже известные ей
сведения. Эта защита распоряжается новыми чтениями и повторной передачей
прямых tool payload, не переписывая ответы и историю.

В fixture с точным OpenCode 2.4.6 проверены описание до загрузки, явный выбор
нативного навыка, загрузка манифеста и относительного файла, запрещённый путь,
отсутствие публичного произвольного native read, перенос истории и отзыв навыка
при новом процессе. Синтетический HTTP upstream проверяет отправленный запрос.
Запись новой памяти сотрудником требует отдельного owner-контракта. Read-only
память и существующие команды управления памятью не получают новых прав.

### Полномочия на запись памяти

Создание и редакция записи памяти выполняются через существующий интерфейс
проекта с проверкой `project.manage` или `agent.manage` в зависимости от
области. При ссылке на исходный запуск требуется `run.view`. Привязка
ревизии к сотруднику отдельно проверяет видимость записи и `agent.manage`.
В карточке сотрудника перейдите в раздел доступа, откройте «Память», сохраните
запись, привяжите нужную ревизию и создайте новую сессию сотрудника. Контроль
из другой области должен вернуть закрытый отказ.

Создание, изменение и привязка проходят через gateway с актуальным OIDC
контекстом пользователя и проверкой доменного состояния. Помощник проекта
может предложить одну запись для своей постоянной памяти. После подтверждения
Control Plane сверяет проект, сотрудника, редакцию и текущие полномочия,
создаёт запись и привязывает её точную ревизию в одной транзакции. Повтор
проверяется по квитанции действия. Память доступна в новой сессии после
материализации текущей привязки. Для обычного сотрудника сохраняется
пользовательский путь через раздел «Память». Каталог runtime доступен
на чтение.

В разделе доступа сотрудника и настройках обоих помощников «Фактические
возможности» читают одну серверную проекцию. Для помощника проекта сохраняется
точная привязка к проекту, для системного помощника проверяется область
организации и действующее серверное полномочие `organization.manage`.
Доступность в каталоге относится к текущим настройкам и правам пользователя,
контракт отдельного исполнения по-прежнему определяется его RuntimeRevision.

### Рабочая область и проверенные команды

В отдельном тестовом проекте выберите допущенную точную ревизию образа и
включите рабочую область OpenCode в политике окружения. Проверенный черновик
с пустым выбором команд можно опубликовать при недоступном составе образа.
Команду можно добавить только из подтверждённого состава. Сервер повторно
сверяет образ и выбор при подготовке плана и публикации.

Привяжите окружение и опубликованную редакцию навыка к сотруднику. Проверьте
файловые полномочия в «Фактических возможностях». В новом чате прикрепите
контрольный файл и попросите прочитать его, открыть относительный ресурс
подключённого навыка и записать результат в рабочую область. Права на
публикацию проверяются отдельно. После завершения скачайте опубликованный
артефакт и сверяйте байты с эталоном. Скрипту из пакета нужны команда из
подтверждённого состава и соответствующие полномочия исполнения.

Текстовый ход в управляемой рабочей области доступен и без файлового
полномочия. Такой Pod запускается без исполнителя команд и его сокета.
Модельный контейнер получает рабочие тома только для чтения, а инструменты
рабочей области отсутствуют в каталоге хода. Эффективное файловое полномочие
по-прежнему определяется неизменяемой `RuntimeRevision` и проверяется
перед файловой операцией.
