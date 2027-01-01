---
id: SVC-MC-017
title: agent-runner
type: service
status: approved
owner: developer
version: 3.1.8
updated: 2026-12-28
---

# agent-runner

Управляемый плагин OpenCode v2.4.6 читает текущие инструкции из файла в
приватном HOME исполнителя. Runner материализует файл из закреплённой
`RuntimeRevision` каждого хода. Плагин подаёт текущую редакцию на границе запроса
к модели, в том числе при compaction и после восстановления сессии.
Пользовательская задача остаётся сообщением `USER`.
[Контракт V2 и проверки](../../../docs/operations/opencode-native-adapter-2108.md)

Потоковый file consumer описан в
[`runner-file-transfer-1026.md`](../../../docs/operations/runner-file-transfer-1026.md):
отдельный bounded file client и authenticated relative GET bridge сохраняют
command deadlines и exact RuntimeRevision/catalog authority.

`agent-runner` — защищённый runtime ABI внутри каждого promoted role image. Это
не legacy service и не общий long-lived bot. Для обычного turn отдельный runner
стартует внутри нового execution-scoped Pod этой роли; системный помощник имеет
отдельный warm режим.

## Граница ответственности

Runner:

- читает и строго валидирует immutable `kodex.agent-runner-input.v10`;
- принимает только явный `assistant_scope=NONE|SYSTEM|PROJECT`; PROJECT
  связывается с точным профилем и проектом. Обе разновидности помощника получают
  toolkit, но только SYSTEM допускается в warm runtime; прежний boolean
  discriminator закрыто отклоняется;
- подтверждает exact organization/project/run/node/session/turn/attempt/fence,
  полный execution binding и MCP binding через execution-scoped callback;
- применяет готовые server-materialized instructions без повторного rendering;
- init container материализует exact VFS manifests/files;
- role runtime повторно проверяет manifests, размеры и digests без записи в
  read-only input mounts;
- материализует provider binding и MCP config;
- запускает provider runtime прямым `exec` без shell workflow;
- передаёт coalesced safe progress;
- завершает child processes и формирует signed bounded terminal handoff.

Runner не создаёт Project/Agent/Run, не вычисляет graph lifecycle, не принимает
actor/owner/lineage из prompt, не читает PostgreSQL и не обращается к Kubernetes
API. У него нет Mattermost token, registry writer/admin или managed integration
credentials. External channel delivery выполняет optional interaction adapter
после core terminal transaction.

## Role image

Role image содержит собственное окружение роли: OS packages, языки, CLI,
браузеры, OCR/office tools либо другое ПО. После недоверенного installation
step supply chain добавляет trusted `kodex-init` и
`kodex-agent-runner`, фиксирует runtime ABI и допускает exact digest.

Таким образом, образ юридического сотрудника может содержать PDF/OCR, образ
аналитика — Python/R, а образ разработчика — compiler/Git tools. Выбор display
role name не выдаёт инструмент; authority определяется RuntimeRevision,
capabilities и grants.

## MCP

MCP остаётся runtime-протоколом. Каждый server/tool имеет стабильную
типизированную schema, timeout, required flag и allowlist. Config генерируется
из server-owned RuntimeRevision; secret values в TOML не записываются.

Provider process читает только broker-owned immutable Secret subPath и
публичный pinned digest из ConfigMap. Role runtime не получает credential
mounts или secret env. MCP proxy и callbacks проверяют один exact binding:
project/session/turn/attempt/lease/fence/generation/method/input digest и
RuntimeRevision digest.

- platform MCP: `delegate_agent`, `invoke_integration` по exact grants и
  `propose_configuration_plan` только для системного помощника;
- integration MCP: специализированные adapters `integration-gateway`;
- generic external API proxy и произвольная command authority запрещены.

Terminal completion, child callback и публикация bounded artifacts идут через
защищённый runner callback contract. Продолжение Session создаёт владелец
состояния через специализированный owner API, а Human Gate материализуется из
опубликованной WorkflowVersion; эти действия не объявляются отдельными MCP
tools.

Долговечное ожидание Human Gate не удерживает Pod. Control-plane фиксирует
`WAITING_HUMAN`, закрывает текущую attempt и после решения создаёт новую
RuntimeRevision/Pod. MCP timeout не используется как многодневный wait.

## Warm mode

Warm runner системного помощника стартует provider session заранее и получает
server-owned turns последовательно через защищённый callback. Idle loop не
считается Turn. При revision mismatch, stale ticket или callback loss runtime
закрыто отклоняет работу; controller восстанавливает desired Pod. Turn с новыми
files не переиспользует warm Pod и получает собственную init materialization.

## Workspace

Новые owner snapshots передают `prompt-service-v2` provenance отдельными полями
runtime input: service revision/digest и target kind. Runner проверяет JSON
envelope, точный набор обязательных PLATFORM slots и effective capabilities.
USER_TEMPLATE content не определяет служебный формат или continuation; похожий
XML/JSON marker внутри текста остаётся пользовательским содержимым.
Continuation добавляет проверенные PLATFORM sections, включая RUNTIME_CHANGES,
вместе с текущей revision delta. Дубликаты JSON keys/slots, неизвестные
поля/версии, неполные секции и materialization больше 256 KiB отклоняются.

Warm owner тоже использует canonical materializer: idle capabilities пусты,
core/owner инструкции передаются буквально, без выполнения template markers.
Snapshot marker `promptRuntimeContractVersion=1` включает новые поля в immutable
digest. Historical snapshots без marker сохраняют прежний digest и legacy XML
semantics; untyped v2/raw инструкции не получают угадываемого fallback.
Для ранее неисполняемого snapshot нужна свежая owner revision, не его перезапись.
Поставка согласованно обновляет Control Plane, контроллер, runner и закреплённый
SHA-256 схемы v10 по [регламенту смены контракта](../../../docs/operations/runner-policy-release.md#изменение-схемы-входа-runner).

Перед nested mounts одноразовый `workspace-prepare` запускает защищённую
`runtime-prepare-workspace` от UID 10001 с единственным mount `/workspace`.
Он создаёт `.kodex` через прежний owner/symlink guard, без runtime input,
credentials или сетевых клиентов. Это не исправление чужих прав: уже существующий
чужой parent закрыто отклоняется. Последующий `workspace-init` с UID 10001
заполняет `input` и `knowledge`; в role/provider
containers эти mounts read-only. Session PVC смонтирован только в
`/workspace/.kodex/state`. Writable workspace/result outbox ограничен 1 GiB,
10 000 files и Kubernetes `emptyDir.sizeLimit`; root filesystem read-only,
`fsGroup=29000`, seccomp и optional provider AppArmor согласованы с admission.

Тот же порядок применяется к warm и turn. `.kodex` — единственный промежуточный
parent nested workspace mount; `input`, `knowledge` и `context` находятся прямо
под `/workspace`. V8 input schema не меняется: preparer не читает payload.
`make test-workspace-parent-container` (360 секунд, `KODEX_WORKSPACE_TEST_IMAGE`
с exact локальным image SHA) проверяет настоящий container startup и production
directory materializer, replay и отрицательные owner/symlink/traversal границы.
Этот тест не вызывает provider и не подменяет живую readiness runtime.

До готовности runtime выполняется bounded canary create/write/`fsync`/atomic
replace/read/delete с cleanup. Диагностика ограничена точными reason codes
`READ_ONLY`, `QUOTA_EXCEEDED`, `PATH_OUTSIDE_WORKSPACE`, `RUNTIME_IO_ERROR` и
не содержит body либо path.

## Безопасность вывода

Raw provider JSONL, stdout/stderr, arbitrary tool payload, prompts и secret
values не публикуются в logs, NATS или WebSocket. Runtime возвращает stable
safe code/message key и bounded status. Пользовательский текст локализуется по
проверенной locale из YAML i18n, а runtime diagnostics остаются на английском.

Runner владеет read ends stdout/stderr app-server и завершает их отдельным
bounded drain после process exit. `Cmd.Wait` не закрывает pipes под активными
readers. Если потомок удерживает descriptor, shutdown закрывает всю process
group и owned pipes; normal stop при этом сохраняет buffered protocol messages,
реальный diagnostic overflow и non-zero exit.

## Immutable RuntimeRevision

Execution binding охватывает identity и все применимые поля materialization:
exact model/reasoning overlay, runtime/provider policy, готовый prompt и его
version/digests, promoted image, image tools, environment/secret descriptors,
effective capabilities, grants, delegation targets, VFS attachment sets и
files, session context, workspace policy и Codex session. Изменение одного поля
без новой server-owned binding отклоняется до provider process.

Runner не разрешает `latest` refs и не вычисляет permissions из локального или
caller state. Config overlay проходит strict TOML decode с запретом unknown и
authority keys. Model и reasoning проверяются по закрытому runtime catalog,
каждый image tool обязан существовать как executable в exact image, а MCP
readiness требует точного каталога tools, соответствующего RuntimeRevision.

Для initial Agent, Process stage и Automation task передаётся как точное user
message, а готовый prompt хранится в `AGENTS.md`. Для Continuation и Retry user
message дополнительно содержит exact revision/attempt и текущие
model/reasoning/image/tools/MCP/files/config bindings, а также обязательные
`workflow-stage`, `automation`, `session-continuation` и
`effective-capabilities` blocks.

VFS inputs материализуются только после digest verification. `environment_tools`
остаются инструментами image, knowledge artifacts остаются файлами: ни один из
этих видов не является SkillBundle либо KodexMemoryRecord.

Отдельный контракт Skills/Memory и стыковка с CP/controller описаны в
[`OPS-RUNNER-1026`](../../../docs/operations/runner-context-1026.md).
`RuntimeContextSnapshot` закрепляет typed revisions, bindings, provenance,
scan evidence и retention; review eligibility проверяет CP. Материализация использует отдельное read-only дерево
`/workspace/context`, bounded file callback и полную проверку набора файлов.
Нативный provider Skill получает проверенный `SKILL.md`; память передаётся
отдельной typed projection, без записи внутреннего Codex memory store.
Готовность producer/controller wiring проверяется на интегрированном SHA,
наличие одних типов или consumer-функций её не доказывает.

## Как восстановить ход по JSON-журналу

Соберите записи контейнеров `role-runtime` и `provider-runtime`. Отберите события
по `turn_ref` и `attempt`. Для связи с графом используйте
`run_ref`, `node_ref` и `session_ref`, когда они присутствуют. Это поля записи,
их не нужно превращать в индексные метки. Ищите первый сбой в порядке исполнения.

1. При отказе подготовки проверьте `preparation_stage` и `duration_ms`.
   Поле `cause.operation` уточняет проверку, `cause.type` и `cause.class`
   помогают определить источник. Для системных ошибок доступны
   `cause.errno` и `cause.error`. Например, при чтении входного файла
   можно отличить его отсутствие от отказа в доступе.
   После подготовки начинается исполнение провайдера. У событий `activity=model_request`
   сверяйте источник, фазу, исход, длительность и время до первого токена.
   Отсутствие измерения не означает нулевую задержку. Для `tool_call` видны тип,
   состояние и длительность. В `provider-runtime` запись `runtime MCP tool finished`
   отражает один подписанный вызов. Поле `tool_kind` различает `kodex` и `workspace`,
   `operation` берётся из каталога хода. Неизвестное имя заменяется на `UNKNOWN`.
   Для команды рабочей области учитывается её итог даже при успешном обмене MCP.
   При потере ответа или неверной квитанции `state=UNKNOWN`. Перед повторением
   проверьте фактический результат в истории запуска. В `role-runtime` поле
   `callback_ms` измеряет доставку события отдельно от работы инструмента.
   При ошибке запуска MCP тот же набор полей хода связывает `stage` с отказом подготовки.
2. Если провайдер вернул отказ с кодом, в конце исполнения сохраняется
   `provider_failure_code` из закрытого перечня. Его можно сопоставить с
   `failure_code` доставки, даже когда остановка workspace позже тоже дала сбой.
   Сопоставьте `execution_error` и `activity_failed` с последующим закрытием workspace.
   При `quiescence_stage=PROVIDER_JOIN` поле `join_reason` различает отсутствие
   подтверждения, отсутствие доверенной отметки и несовпадение исполнения.
   Если проверка провайдера прошла, проверьте писателя и формат записи.
   Журнал не даёт разрешения на запись.
3. В `runtime completion delivery finished` поля `task_succeeded` и `delivered`
   независимы. Отказ задачи может быть подтверждён контроллером. При отказе HTTP
   проверьте `cause.status_code`, `retryable` и число попыток `delivery_attempts`.
   Событие `runtime callback retry scheduled` показывает номер неудачной
   попытки `delivery_attempt` и запланированную задержку `backoff_ms`.
   Если финальной записи нет, проверьте завершение контейнера и доступность сборщика.

## Workspace и результат

`/workspace/input`, `/workspace/knowledge` и provider credential snapshot
read-only; запись разрешена только в attempt workspace с bounded quota.
Readiness выполняет реальный create/read/atomic replace/read/delete canary через
те же `openat`/`O_NOFOLLOW` primitives, что и рабочий outbox. При успешном
`workspace-write` runner атомарно публикует
`workspace-write-result.json` с exact RuntimeRevision, attempt и execution
binding provenance, затем включает файл в bounded completion artifacts.

Runner является процессом внутри ephemeral либо warm role Pod. Отдельных
Deployment, Service и Kubernetes RBAC у него нет. ServiceAccount не получает
token; default-deny и warm exact egress находятся в `runtime-workloads`, а
per-attempt NetworkPolicy/RBAC materializes runtime-controller из immutable
environment policy. Наблюдаемость процесса использует общий Go runtime;
готовность workload и terminal safe codes наблюдаются владельцем lifecycle —
runtime-controller.

## Квалификация executor после SIGTERM

Отмена немедленно запрещает новые команды и отменяет текущую; только exact
trusted `QUIESCE` остаётся доступным в bounded окне70 секунд. Полный ACK
предшествует публикации workspace record, а отсутствие ACK сохраняет закрытый
outcome владельца. Матрица и границы доказательств:
[#2108](../../../docs/operations/opencode-native-sessions-2108.md#отмена-после-bind-и-остановка-executor).

Из корня репозитория, с уже доступным локальным Unix Docker и закреплённым
fixture image (скачивание внутри теста запрещено):

```sh
executor_fixture_dir=$(mktemp -d /tmp/kodex-executor-fixture.XXXXXX)
trap 'rm -rf "$executor_fixture_dir"' EXIT
CGO_ENABLED=0 GOTOOLCHAIN=go1.26.12 \
  go -C services/jobs/agent-runner test -c \
  -o "$executor_fixture_dir/executor.test" ./internal/managedworkspace
chmod 0555 "$executor_fixture_dir/executor.test"
KODEX_TEST_EXECUTOR_CONTAINERS=1 \
KODEX_TEST_EXECUTOR_BINARY="$executor_fixture_dir/executor.test" \
GOTOOLCHAIN=go1.26.12 go -C services/jobs/agent-runner test -count=1 \
  -timeout=180s -run '^TestNativeExecutorSIGTERMQuiescence$' -v ./internal/opencode
```

Тест самостоятельно удаляет только помеченные собственным scope контейнеры и
volumes. Он проверяет настоящий PID1 executorUID10002, отдельный trusted
clientUID10001, чужие UID/binding, запрещённые после TERM команды, отмену
активной команды, поздний ACK и ошибку при отсутствии ACK. Root процесса
инициализации synthetic volumes получает лишь CHOWN; executor/client работают
с cap-drop ALL, network=none и read-only root. Этот fixture не является
допущенным RoleImage и не квалифицирует установленную среду.

Отдельная проверка реального OpenCode 2.4.6 требует явный локальный binary с
SHA256 `7df4e4136301f16589b0f30bf91a61380fca5f8ef22dd36570f5ebe1d4ec802c`:

```sh
KODEX_TEST_OPENCODE_BINARY=/absolute/private/path/opencode \
GOTOOLCHAIN=go1.26.12 go -C services/jobs/agent-runner test -race -count=1 \
  -timeout=120s -v ./internal/opencode \
  -run '^TestNative(AbortClosesInterruptedToolBeforeExport|LifecycleCancellationRetainsJoinedExport)$'
```

Model/MCP в этой проверке synthetic; hosted credentials и внешние WRITE не
используются. Проверяются official export/import и отсутствие повторного effect,
а не освобождение исторического BLOCKED writer без положительного record.

## Обновление зависимостей полного образа

Этапы компиляции и сборки закреплены на Go 1.26.12. Для Node.js 24.24.0
закреплены SHA-256 индексов официальных образов `bookworm` и `bookworm-slim`.
Обновление выполняется согласованно с host installer,
встроенным Go guard и release capability tools. `build-go-tool.sh` пересобирает
CLI с нижними границами уязвимых зависимостей только для уже присутствующих
модулей; более новая выбранная версия сохраняется.

`npm-toolchain` хранит exact manifests/locks. Проверка установленного дерева
различает поддержанные major Undici6 и8, включая зависимости внутри pnpm.
Изменение lock либо успешный локальный тест не заменяет сборку полного образа
и штатный SBOM/vulnerability/signature admission его точного digest.

## Локальная проверка

```bash
make test-agent-runner
```

Требуются Go, jq, kubectl, yq и bubblewrap с доступным user namespace.
Проверка не использует API credentials и не обращается к живому кластеру.

## Карта критериев #1026

| Критерий | Конкретное доказательство |
| --- | --- |
| Immutable input, отсутствие caller authority | `runtimecontract.TestRunnerInputRejectsRuntimeMaterializationDriftAndRevokedGrant`: изменение task/model/prompt/image/tool/file/credential/grant нарушает binding |
| Initial, workflow, automation, continuation, retry | `app.TestMaterializedPromptCoversAllRunnerLaunchKinds`; `TestBuildInitialPromptUsesExactServerTask`; `TestBuildContinuationPromptIncludesExactRevisionDeltaAndServiceBlocks` |
| Exact model/reasoning/config | `codex.TestPrepareHomeMaterializesOnlyBoundEnvironment`; `TestTurnStartPinsModelReasoningAndPersonalityOnEveryAttempt`: `gpt-6-astra`, effort/personality передаются в `turn/start`, включая resume |
| Отказ до процесса | `codex.TestExecuteLocalRejectsUnknownSelectionBeforeProcessOrCredentialAccess`; `readiness.TestCheckMCPRejectsUnknownMissingAndDuplicateToolsBeforeProviderStart` |
| VFS и session isolation | `app.TestWriteInputManifestsUsesCanonicalFullCatalog`; `TestMaterializeInputArtifactsRejectsManifestMismatchBeforeWorkspaceMutation`; `TestNextAttemptClearsOutboxWithoutFollowingForeignSymlink`; `runtimecontract.TestWarmCompatibilityDigestIgnoresTurnIdentityAndRejectsRuntimeDrift` |
| MVP-UI-61, положительная запись | `app.TestWorkspaceSubprocessWriteAndCompletionProvenance`: отдельный детерминированный процесс в bubblewrap создаёт вложенный файл, читает, заменяет inode через rename, читает и удаляет; runner собирает result и exact revision/attempt provenance в валидный completion |
| Отдельные отрицательные записи | `app.TestWorkspaceSubprocessRejectsProtectedWrites`: immutable, credential, foreign, symlink, traversal; `workspace.TestRunCanaryRejectsSymlinkEscape` |
| Bounded completion | `app.TestCompletionKeepsProvenanceAtArtifactLimit`; `TestCollectArtifactsDoesNotBlockOnFIFO`; `callback.TestCompleteRejectsMismatchedAttemptBeforeTransport` |
| Readiness/deploy | `make test-agent-runner`: runtimecontract, runner, проверка схемы v10 и локальный render `runtime-workloads`, ServiceAccount/RBAC/default-deny/exact warm egress |

Subprocess acceptance проверяет реальные операции файловой системы, но заменяет
недетерминированную модель тестовым процессом. Это не live Codex/API smoke и не
доказательство полного развёрнутого пути UI → controller → role Pod → storage.
Полный baseline и общее product/security/architecture review выполняются
отдельно на интегрированном SHA. Контракт согласован с #1025: полный wire input
защищён общим execution binding, bounded input проверяется по digest, warm
compatibility учитывает стабильный профиль доступа, а не attempt-local identity.
Новый альтернативный input contract runner не вводит.

## Жизненный цикл и полномочия

| Переход | Producer → runner → авторитетный результат |
| --- | --- |
| Initial Agent | Проверенный actor/grant у владельца → immutable revision/input → exact task и готовый `AGENTS.md` → execution-scoped completion |
| Workflow stage | Опубликованная стадия и server-materialized service block → тот же runner path → completion конкретной node/attempt |
| Automation | Владелец запуска materializes automation block/revision → тот же runner path → completion конкретной attempt |
| Continuation | Владелец закрывает прежнюю attempt и назначает новую revision → явное user message с bindings и service blocks → новый completion |
| Retry | Новая attempt/grant/revision от владельца → свежий outbox, прежняя session только по pinned archive → новый completion; старые artifacts не переиздаются |
| Revoked/cancel/expiry | Авторитетный callback/MCP отказывает по lease/grant; runner не создаёт replacement grant и не вычисляет permissions из prompt |
| Terminal | Broker завершает provider, runner собирает bounded artifacts → callback с execution binding, revision и attempt → owner transaction и дальнейшие события принадлежат runtime-controller |

Runner не владеет PostgreSQL/OCC, pagination, schedule или terminal events.
Его граница: immutable input → validated profile → MCP readiness тем же
авторизованным путём → provider → `/v1/executions/{lease}/complete`.
Серверный отзыв действующего grant проверяется callback, а не локальным
пересчётом immutable snapshot.

Через Context7 проверена документация OpenAI Codex: `config.toml`,
`CODEX_HOME`, MCP configuration и app-server `thread/resume`/`turn/start`
(`effort`, `personality`). Источник:
https://github.com/openai/codex/blob/main/codex-rs/app-server/README.md.

Формат описан в `contracts/runtime-controller/v10/agent-runner-input.schema.json`.
При запуске `internal/model/input.go` и при передаче хода тёплому runner
`internal/callback/client.go` вызывают `runtimecontract.DecodeRunnerInput`.
Отдельная загрузка JSON-схемы в Pod для этого не требуется.
Поле `runtime_profile_ref` содержит существующий `RuntimeSelection.ref`, то есть
stable key профиля CP (в том числе `builtin-safe-runtime`), а не prefixed ID
агрегата. Его отдельный validator совпадает с внешним контрактом: 8–128 ASCII
символов `A-Za-z0-9_-`. Остальные opaque refs сохраняют строгую проверку
prefix/suffix. Ключ по-прежнему входит в immutable revision и execution binding;
валидная форма не заменяет owner selection или authority. JSON-схема v10
редактируется как исходный контракт; generated Proto/SDK этим изменением не
затрагиваются. Controller schema regression проверяет actual bootstrap key
для warm и turn вплоть до runner decode, включая отрицательные границы.
Supply chain: `docs/domains/images-supply-chain.md`.

Защита `input`/`knowledge` сохраняет mode точных root-owned корней emptyDir
`/workspace/input` и `/workspace/knowledge` с fsGroup 29000. Init не владеет
этими корнями и не вызывает для них chmod. Вложенные каталоги и обычные файлы
должны принадлежать init: descriptor-relative обход без symlink назначает
02750/0440, отклоняет чужого владельца, hardlink и специальные файлы.
Оба рабочих контейнера получают целые тома readOnly; это обязательная часть
Pod ABI, включая запрет создания файла в исходно writable корне emptyDir.
`make test-workspace-parent-container` проверяет настоящий non-root init,
повтор защиты и чтение/запрет записи для UID 10001 и 10002.

### Совместимость MCP-каталога (#1404, #1406)

Runner принимает optional `outputSchema` из MCP 2025-06-18 как JSON Schema
объекта; отсутствие поля совместимо со старым descriptor. Неизвестные поля
самого descriptor, невалидная schema, лишние/пропущенные/повторные tool names
закрыто отклоняются. `DisallowUnknownFields`, mTLS, exact grants и digests
сохраняются. Это исправляет конфликт с обязательным `propose_run_metadata`,
у которого runtime-controller уже публикует `outputSchema`.

`runtimecontract.RuntimeMCPToolNames` задаёт ожидаемый набор для readiness,
Codex status. Существующий tool approval guard не меняется. Пять VFS tools появляются только при
`RuntimeFileToolsAvailable`: turn + project + lease/fence/generation + валидный
FileCatalog. Runtime-controller использует тот же предикат публикации VFS.
Отсутствующий/невалидный catalog не расширяет набор инструментов.

`make test-runtime-mcp-catalog` запускает два ограниченных Go-теста: настоящий
controller `serveMCP(tools/list)` сохраняет синтетический wire response в
одноразовом private каталоге, затем настоящий runner проверяет его через
initialize/initialized/tools-list. Варианты: обычный Agent, system assistant,
VFS, email+VFS, делегирование, workflow и публикация пакета GitHub с exact grant.
Последний профиль также проверяет отказ при лишнем/отсутствующем инструменте.
Новый MCP-каталог требует нового runner внутри допущенного RoleImage, даже
при неизменном JSON input ABI. Тест включён в `make test-agent-runner`; отдельные
Go suites без fixture env явно пропускают только этот cross-module профиль.
Loopback fixture не доказывает live mTLS/provider/email effect.

Startup пишет один safe JSON log `Runtime MCP startup failed` с закрытым stage:
CONFIGURATION, TLS_IDENTITY, LOCAL_SOCKET, CALLBACK_AUTHORITY, INITIALIZE,
INITIALIZED_NOTIFICATION, CATALOG_TRANSPORT, CATALOG_SCHEMA, CATALOG_BINDING
либо UNKNOWN. Поля URL, token, provider error, prompt/input и catalog contents
не логируются. INITIALIZE/CATALOG_TRANSPORT обозначают фазу, а не доказанную
причину сетевого отказа. Public terminal `RUNTIME_MCP_UNAVAILABLE`, completion
receipt, retry/UNKNOWN и provider execution boundary не меняются.

Поставка требует нового trusted agent-runner base с provenance, затем новой
forward RoleImage revision/build/scan/admission/promotion и отдельного rebind
environment. CP или runtime-controller source rollout не заменяет binary в
старом pinned image. Старый controller совместим с исправленным reader;
старые image/revisions/pins сохраняются. Откат на старый runner возвращает
известный startup failure; fallback/удаление schemas у producer не применяется.
Новый live Run и внешний эффект требуют отдельного owner GO. Выполнение
общих tests/build/rollout фиксируется отдельно; наличие тестов не означает PASS.
