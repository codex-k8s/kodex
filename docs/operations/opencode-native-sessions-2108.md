---
id: OPS-OPENCODE-NATIVE-2108
title: OpenCode, текущий runbook и история квалификации #2108
type: runbook
status: approved
owner: developer
version: 1.4.40
updated: 2026-12-29
---

# OpenCode: нативные сессии и восстановление

## Обновление LiteLLM

Для маршрута `LITELLM` укажите версию прокси в `route_version`. Она входит в
идентификатор маршрута. Допуск к запуску не зависит от списка версий в Kodex.
OpenCode для каждого запроса отправляет `cache.no-cache=true`,
`cache.no-store=true` и `disable_fallbacks=true`. Статус `BYPASS_READ_WRITE`
описывает отправляемые инструкции. Фактическое поведение зависит от прокси.
Обязательные требования к кешу префиксов проверяются отдельно. После изменения
маршрута прежнее подтверждение этих требований больше не действует.

Перед обновлением проверьте точный образ прокси на изолированном Redis
и тестовой модели, которая возвращает порядковый номер вызова.

1. Включите кеш. Дважды отправьте один запрос без флагов и проверьте,
   что ответ повторился, а модель вызвана один раз.
2. Отправьте тот же запрос с флагами Kodex. Счётчик должен вырасти.
   Обычный запрос должен вернуть первоначальное значение.
3. С новым текстом сначала отправьте запрос с флагами, затем два обычных.
   Первый обычный вызов должен получить новый ответ, второй — повторить его.
4. Если проверка не пройдена, остановите ввод этого маршрута в эксплуатацию.
   Не очищайте общий кеш для проверки.

## Потеря исполнителя до первой контрольной точки (#2521)

Пользователь входит через SSO. Gateway передаёт проверенный контекст, Control Plane разрешает организацию, читателя запуска, цель и право её запуска. Идентификаторы в запросе только указывают на ресурс. Проекции действий не заменяют эту проверку. Все переходы принадлежат Control Plane.

| Сценарий | Команда и условие | Результат и наблюдение |
| --- | --- | --- |
| Прочитать состояние | GET `/api/v1/runs/{runRef}`, граф, список и события → Query API → защищённый снимок | Чтение не создаёт событий. Для повтора проверяются текущая цель и доступность сессии. Причина в `RunSessionReadiness` относится к точной сессии. |
| Повтор и продолжение | POST `/api/v1/runs/{runRef}/commands` → `RetryRun` с If-Match, POST `/api/v1/sessions/{sessionRef}/turns` → `AddSessionTurn` либо `LaunchRun` с прежней сессией. После проверки прав и идемпотентности новая попытка повторно проверяет хранилища под блокировкой сессии | При блокировке отказ с конфликтом без нового запуска, хода, события или изменения очереди. При допуске прежний путь создания запуска и связи RETRY_OF. Повтор принятой команды перечитывает квитанцию при текущих правах. |
| Первый claim, renew и остановка | Runtime Controller → `ClaimExecution`, `RenewExecution`, `ObserveWorkspace`. Действуют прежние проверки workload, версии входа, поколения, fence, Pod и PVC | Действующий писатель сохраняет исключительное право записи. `BLOCKED` не доказывает остановку. При доказанном отказе до main только штатный RELEASED снимает точный начальный intent. |
| Истечение аренды | `ClaimExecution` закрывает аренду и возвращает активный узел в очередь. Пока нет подтверждённого освобождения, допустимо позднее подтверждение | Новая аренда не выдаётся поверх старого писателя. Истечение фиксируется аудитом. Само истечение не означает завершения запуска. |
| Освобождение после запуска main без первой контрольной точки | Сверка в `ClaimExecution` связывает освобождённый каталог, прежнюю EXPIRED аренду, узел, сессию и ревизию с незавершённой записью INITIALIZING | Единожды закрывается граф этого корня с `RUNTIME_CHECKPOINT_MISSING`, событиями изменённых запусков, узлов и закрытых решений. Подписчики перечитывают граф. Принятые результаты, очередь и право прежнего исполнителя подтвердить контрольную точку сохраняются. Неизвестный результат записи не повторяется. |
| Отмена, поздний CompleteExecution и повтор | Прежний CancelRun закрывает граф. Только прежний fence и действующая привязка писателя допускают позднюю запись по CAS | Запись контрольной точки не открывает завершённый граф и не создаёт событие графа. Состояние видно при новом чтении. Для новой попытки требуются свежие права, новая RuntimeRevision и отсутствие невыясненных действий. |
| Архив, удаление, исчерпание попыток и ожидание решения | Прежние задачи архива, запрет после DEAD_LETTER снимка и жизненный цикл решений не меняются | Не снимают чужие права записи и не восстанавливают очищенную историю. Дополнительных задач и событий нет. |

При доступной истории (`LIVE`) неподтверждённая остановка писателя даёт `WORKSPACE_WRITER_UNCONFIRMED`, а невыясненный результат внешнего действия даёт `SESSION_EFFECT_PENDING`. В первом случае можно открыть отдельный чат, во втором следует дождаться сверки и обновить страницу. Пока первая контрольная точка отсутствует, сохраняется причина `STORAGE_NOT_LIVE`. При последовательном обновлении сначала доставить поддержку новых причин в PWA и API Gateway, затем обновить Control Plane.

Для ручной проверки на одноразовых данных прервать подготовку после BIND, затем в отдельном запуске оборвать исполнителя после начала работы до первой контрольной точки. Сравнить ответ API, события и чат после перезагрузки. Проверить отмену, открытие нового чата без пересылки старого запроса, позднее подтверждение и явный повтор при доступной сессии. Не снимать блокировки вручную.

## Текущая инструкция

Установленный runner использует OpenCode v2.4.6 и приватный V2 HTTP API.
Форматы, переключение установки, восстановление и штатный запуск проверок
описаны в [runbook V2](opencode-native-adapter-2108.md). Результаты реальных
запусков и ограничения перечислены в [матрице эпика](../acceptance/runtime-model-inspection-2510.md).

Обычное продолжение восстанавливает проверенный снимок остановленной SQLite
и использует актуальный workspace. Экспорт и импорт OpenCode позволяют
перенести завершённый диалог, включая результаты инструментов и inline-вложения.
Ожидающие записи inbox и их статус требуют снимка и журнала доставок Kodex.

После сбоя хода сотрудника Control Plane может снова разрешить отправку в
исходном чате. Для этого нужны сохранённый checkpoint текущей версии,
освобождённая аренда писателя, доступное рабочее пространство и отсутствие
внешнего действия с невыясненным результатом. Право на запуск и совместимость
профиля проверяются по текущим настройкам. Новое сообщение создаёт отдельный
ход той же сессии, а результат прерванного хода остаётся в истории.

Если техническое продолжение окончательно отказало на подготовке образа,
планировщик сверяет прежнее сообщение с точным запуском и сессией. Запись
получает `FAILED / DELIVERY_UNAVAILABLE`, только когда подготовка завершилась
отказом, а аренда, RuntimeRevision и допуск самой доставки никогда не
выдавались. При паузе, новом активном ходе или заблокированной строке
планировщик откладывает сверку. Причина доступна при чтении сообщения, версия
повышается вместе с записью результата, а отдельной отправки в OpenCode или
нового исполнения нет. Сообщения с выданной арендой по-прежнему сверяются по
нативным квитанциям и журналу Kodex.

При проверенной остановке Pod с сохранённым checkpoint очередь остаётся в
журнале прежней сессии. Если в сессии осталось сообщение и писатель уже
освобождён, действия остановки и возобновления позволяют запустить доставку
по сохранённой квитанции. Повторно вводить текст и загружать файл не нужно.
Проверка владельца при выдаче следующей аренды сверяет прежнюю версию файла
и исходные идентификаторы сообщения и нативной доставки.

Чтобы отправить текст после ошибки или отмены, чат проверяет точную сессию
через действующий предварительный запрос. Отказ в прикреплении файла оставляет
доступным текст, если сервер допустил адресата. Отправка повторно проверяет
допуск под блокировкой сессии. Если завершённый ход ещё удерживает владение
записью после закрытия или истечения аренды, сервер возвращает
`SESSION_STOP_PENDING` при предварительной проверке. После подтверждения
остановки проверку можно повторить. Прежние записи очереди сохраняются, а
следующая аренда и раннер сверяют сохранённую контрольную точку и полномочия.

## История квалификации #2108

Ниже приведены результаты предшествующего адаптера. Команды, версии и пути
в этой части описывают тот стенд. Для эксплуатации используйте текущий runbook.

Последующий аудит пункта10.1.8 обнаружил и устранил пробел в runner:
неполный provider SSE без finish мог вызывать повторные upstream model steps
до общего deadline. Детерминированная регрессия реальным OpenCode наблюдала505
запросов за20с. Исправление187ec6b доставлено новым immutable runner и двумя
полными RoleImage. Последний раздел содержит отдельные результаты доставки,
native recovery и ограничения повторного restart; прежние результаты не
подменяют квалификацию исправления.

Новая чистая установка прошла живую проверку native compaction, продолжения,
workspace, делегирования и GitHub Human Gate. Повторный адресный apply и
перезапуск основных компонентов подтверждены отдельным readback. Точные
результаты и ограничения приведены в конце документа; независимое review и
готовность PR к слиянию этим не подтверждаются.

Обнаруженный при ранней проверке отказ `RUNTIME_PROFILE_UNSUPPORTED` устранён:
runner preflight использует общий `ValidateRuntimePreferences` вместо запрета
любого непустого overlay/reasoning. Новые runner и полные RoleImage доставлены;
опубликованные настройки, живое сжатие и checkpoint после отзыва права проверены.
Отрицательные проверки неизвестных полей и неподдержанного строгого `NO_STORE`
сохраняются. Ранний неуспешный запуск остаётся отдельным FAIL в evidence.

Работа: [#2108](https://github.com/codex-k8s/kodex/issues/2108), дочерняя
[#1982](https://github.com/codex-k8s/kodex/issues/1982).
Исходная точка передачи содержала только локально квалифицированный adapter.
Последующая установленная квалификация относится к новому разрешённому стенду;
приёмка Issues остаётся отдельным решением владельца.

При обновлении runner проверяется согласованность image policy с сохранённой
runtime AppArmor-проекцией. `provider_sandbox_profile.py --reconcile-policy`
меняет только render: требует точный прежний immutable source, полную проекцию,
marker controller и закрытый binding; переносит тот же профиль на текущий source.
Неизвестные ссылки и неподтверждённое содержимое закрыто отклоняются.
`runtime-role-policy-binding.mjs` отказывается отдельно переводить binding,
если тот ссылается на runtime-проекцию. Порядок применения:

| Переход | Предусловие | Результат и проверка |
| --- | --- | --- |
| План | Точные cluster/namespace UID, исходные resource seals и обе policy | Только проверенный render, без изменения кластера |
| Остановка producer | Нет активных execution leases и volume grants | Runtime-controller остановлен; Human Gate и checkpoints сохранены |
| Новая проекция | Immutable source и прежний профиль подтверждены | Создан content-addressed ConfigMap; никакого расширения разрешений |
| Admission и controller | Producer остановлен, UID/seal прежнего binding неизменны | Оба используют одну новую проекцию; `Deny` и ABI сохраняются |
| Возобновление | Exact readback проекции, binding и шаблона controller | Исходное число реплик, успешный rollout и общий portable preflight |
| Прерывание | Durable журнал применённых шагов | Readback фактического состояния; неизвестный исход не повторяется вслепую |

Измерения проходят полный callback: native/HTTP observer runner →
`RunnerProgressRequest.model_measurement` → подписанный exact execution context
`POST /v1/executions/{lease}/progress` → закрытый decoder runtime-controller →
`ReportExecutionProgress` → owner lease/fence/generation → immutable receipt и
существующий Run event → HTTP/WebSocket/PWA. Поле измерения не назначает actor,
project, session или attempt; их разрешает сервер из текущей lease. Повтор
измерения использует прежнюю квитанцию; terminal/stale/revoked lease отклоняется.
При отказе decode запрос не доходит до owner и не превращает модельный шаг
в успешный бизнес-результат. Тест HTTP callback включает фактическую сериализацию
runner, оба источника измерений, duplicate/unknown/alias/mixed payload и чужую revision.

## Карта владельцев и переходов

| Сценарий | Владелец / проверка | Результат и потребитель |
| --- | --- | --- |
| Новый ход | CP: current initiator, grants, account, immutable RuntimeRevision, lease/fence | Controller проверяет exact signed input; broker запускает приватный OpenCode |
| Создание native session | Только broker после owner claim, один POST `/session` | Полученный upstream ID связывается с exact Kodex session; prompt не выбирает ID |
| Следующий ход | CP выбирает прежний подтверждённый binding и совместимость; права/credentials разрешаются заново | Official import + exact session; только новый ввод и текущие инструкции |
| Native tool | Управляемый MCP → прежний owner/gateway | Текущие grants, Human Gate и effect reconciliation остаются обязательными |
| Compaction | Штатный OpenCode threshold и разрешённая модель | Наблюдение/usage; не новый business turn и не SUCCESS |
| Обычный final | Completed ordinary assistant message + согласованный SSE terminal | Broker публикует итог; summary/error/length stop не проходят |
| Stop/timeout | Owner прекращает admission effects; native abort/process join | Частичный результат сохраняется только с доказанной границей; неизвестный tool не повторяется |
| Потеря SSE/POST | Нет автоматического повторного POST | Неопределённый результат, остановка provider; дальнейшее действие после reconciliation |
| Lease expiry | CP отзывает прежнюю lease/grants и возвращает допустимую работу в очередь; незавершённый native writer блокирует claim | Только точный остановленный writer может записать checkpoint и usage через прежний fence/CAS; исход run не меняется, graph event отсутствует; readback session_storage/run |
| Повторный claim после expiry | Закреплённый checkpoint, отсутствие неопределённых effects, свежие права и RuntimeRevision | Новая lease/generation; прежние полномочия не возвращаются |
| Поздний чужой или заменённый writer | Exact lease/fence/generation + current storage writer CAS | Отказ до изменения checkpoint, usage или состояния; событий нет |
| Повтор checkpoint receipt | Точный idempotency key и текущая owner boundary | Прежний receipt; повторного учёта usage, event или tool effect нет |
| Export | Join native process → официальный export → join exporter | Private file/hash; ещё не owner checkpoint receipt |
| Restore | Exact owner scope/digest/version + согласованный workspace checkpoint | Новый приватный HOME, текущий runtime input; отсутствие state закрывает запуск |
| Cutover | Drain старых executions и явно выбранная оператором очистка старых сессий | Нет legacy decoder или неявного преобразования auth; подключения и внешние объекты не удаляются |

Bindings, checkpoint и terminal receipts принадлежат существующему control
plane. Их read/claim/complete paths должны использовать прежние owner
транзакции, idempotency, OCC, terminal closure и authoritative readback;
native API не становится новым источником прикладных полномочий.

Для `DELETE_OBJECT` отдельного native archive применяется format3 и прежняя
owner-граница: session без workspace, exact tenant/session/archive/object
version, завершённая retention и отсутствие активной задачи того же объекта.
Инициатор — materializer control-plane; исполнитель — workload `session-archive`
через специализированные claim/renew/complete/fail RPC. Полномочия следуют из
проверенного workload и owner lease/fence/generation, а не ключа объекта в payload.
Префикс `session-archive/v3` согласован у producer, claim, owner-проверки
удаления проекта, worker удаления и конфигурации backup-controller. Перенос
SYSTEM-сессии в проект сохраняет immutable ключ `/_system/`; право удалить его
доказывается актуальным owner lineage в PostgreSQL, а не переписыванием ключа.
Worker использует отдельное архивное хранилище, проверяет exact version и
отсутствие этой версии после Delete; одинаковый ключ в хранилище артефактов
не затрагивается. Старый префикс не допускается как запасной вариант.

| Переход native `DELETE_OBJECT` | Результат владельца / наблюдение |
| --- | --- |
| Materialize | `SUPERSEDED` либо `AVAILABLE` закрытой session → новая `READY` task с immutable object/version и input digest; отдельного события нет, авторитетны task и archive |
| Claim | `READY` → `CLAIMED`, новая attempt/generation/fence и ограниченный lease; отдельного события нет, исполнитель читает exact claim |
| Renew | Продлевается лишь та же активная claim; stale/foreign отклоняется, нового события нет |
| Complete | Exact receipt → `SUCCEEDED`, archive `DELETED`, claim закрыта; если это current archive закрытой session, storage `PURGED` и штатный `RUN_CHANGED` для связанных run, иначе отдельного события нет |
| Fail / expiry | Claim закрывается; bounded backoff → `READY` либо `DEAD_LETTER`; физическое удаление не объявляется выполненным, отдельного события нет, состояние читается владельцем из task/receipt |
| Project purge | Owner lifecycle отменяет ещё не начатую task; активные работы проверяются перед удалением полного графа, GC не создаёт новые задачи для `PURGE_PENDING` |
| Replay / неопределённый ответ | Прежняя receipt при текущей authority; нового эффекта или события нет; отсутствие ответа не подтверждает физическое удаление |

Миграция041 включает две новые FK writer в полный purge graph только после
проверки прежних 111 узлов/306 рёбер без точной новой пары. Итог — 111/308,
с прежним алгоритмом, owner ACL и `DEFERRABLE INITIALLY IMMEDIATE` для новых
связей. Неизвестная дополнительная FK закрыто отклоняет cutover. Исторические
schema proofs не расширяются; текущие проверки явно отделяют полный граф от
inverse-проекций. Проверены через Context7 документы PostgreSQL18
[`CREATE TABLE`](https://www.postgresql.org/docs/18/sql-createtable.html),
[`SET CONSTRAINTS`](https://www.postgresql.org/docs/18/sql-set-constraints.html) и
[`pg_constraint`](https://www.postgresql.org/docs/18/catalog-pg-constraint.html).

Первый native writer получает `INITIALIZING` intent в той же транзакции,
что lease и immutable RuntimeRevision. Последующий writer захватывает только
подтверждённый `LIVE` checkpoint без прежнего незавершённого writer.

Сквозное чтение этого intent: владелец с проверенным BFF/transport context →
`GET /api/v1/runs/{ref}` → generated `PlatformQueryService.GetRun` → canonical
assistant-context eligibility и scoped snapshot CP → `RunSessionReadiness` →
Proto `RUN_SESSION_STORAGE_STATE_INITIALIZING` → HTTP `INITIALIZING` → PWA.
Locator из URL не назначает actor/project/owner. Чтение не имеет idempotency,
не меняет version/state и не создаёт события. До первого подтверждённого
checkpoint причина остаётся `STORAGE_NOT_LIVE`, продолжение закрыто.

| Состояние native session | Проекция и доступный путь |
| --- | --- |
| Первый claim, writer ещё не подтвердил checkpoint | `INITIALIZING`, `STORAGE_NOT_LIVE`; обычное защищённое чтение без HTTP500 |
| Первый процесс завершился ошибкой или Stop без checkpoint | Тот же неподтверждённый intent; terminal run не делает storage готовым |
| Подтверждённый checkpoint | Прежний owner transition в `LIVE`; eligibility continuation повторно проверяется сервером |
| Lease expiry, stale complete или retry | Чтение не выдаёт новый grant и не разрешает пустую замену истории; действуют прежние fence/recovery guards |

Потерянный initial create не превращается в разрешение создать другую пустую
сессию. Completion связывает exact lease/revision, следующее native generation,
сохранённый native ID и текущую workspace generation. Успешный native outcome
без checkpoint отклоняется и исполнителем, и owner.

Архиватор использует формат 3 для официального native export как непрозрачного
файла. Его SHA256, размер, ID, версия и owner metadata закреплены до передачи
worker. Он не декодирует историю и не восстанавливает JSONL старого runtime.
Формат 2 для workspace сохраняется. Миграция отказывается работать при наличии
старых сессий и сама пользовательские данные не удаляет.

Image-owned `tool.execute.before` hook подписывает native session/call identity,
точные arguments и текущую RuntimeRevision отдельной процессной capability.
Loopback bridge проверяет её до передачи managed tool, удаляет envelope и
связывает owner receipt с native call вместо нестабильного SDK request ID.
SDK получает обратно свой correlation ID. Это не grant: текущие полномочия и
input/version checks остаются у владельца. В `SERVER_DAG_V1` незавершённые
внешние действия удерживают восстановление своей сессии. Серверный процесс
связывает их с физическими исполнениями. Соседняя независимая ветвь может
продолжить после сохранения своей контрольной точки. Остальные профили
учитывают действия по всему корневому графу с делегированными исполнениями.
Границы сверены с [правилами серверного процесса](server-workflow-effect-rejoin-1836.md#модель-и-human-gate).

После cancellation/timeout точный stopped writer может прислать поздний
checkpoint через тот же owner command. Проверяются исходные fence/generation,
immutable revision и текущий native writer CAS; metadata и подтверждённый usage
сохраняются без изменения terminal verdict и без нового graph event.
Authoritative read path — `session_storage` и обычный readback run/graph.
Точный receipt replay идемпотентен, а поздний writer не перезаписывает более новый.
Само продолжение требует отдельного разрешённого пользовательского перехода.

Hook не имеет npm dependencies. Read-only config directory предотвращает
автоматический npm bootstrap во время turn. Его подпись может оставаться в
закрытом native transcript как неавторитетная transport metadata; секретный
ключ туда не попадает. Штатный messages-transform hook удаляет только эту
metadata перед обычным inference и compaction, не меняя сообщения или результаты
инструментов.

## Исходная квалификация отдельного adapter

Таблица фиксирует точку передачи до полного cutover. Последующие результаты
PostgreSQL, установки и живых сценариев приведены в конце документа.

Тесты запускают **настоящий** закреплённый binary. Синтетические HTTP endpoints
заменяют только модель и внешний MCP effect, а не OpenCode или его compactor.

```sh
cd services/jobs/agent-runner
KODEX_TEST_OPENCODE_BINARY=/absolute/path/to/qualified/opencode \
  GOTOOLCHAIN=go1.26.10 go test -count=1 -race -v ./internal/opencode
```

Без явного binary native-тесты дают `SKIP`; это не PASS квалификации.
Обычные unit-тесты не требуют скачивания runtime или model credentials.

| Проверка | Локальный результат |
| --- | --- |
| Exact native ID после замены процесса, прежний private XDG | PASS |
| 12 managed tool calls, 3 штатные compaction, обычный final | PASS |
| 144 tool calls, 36 compaction, 256 сохранённых messages | PASS |
| Official export/import в новый HOME, последующий business turn | PASS |
| Обновлённый system input, без повторения прежних tools | PASS |
| Полная история ~804 KB, максимальный фактический model HTTP body ~18 KB | PASS, synthetic forced threshold; это не tokenizer count |
| Duplicate JSON, чужие IDs, незавершённый tool, подмена digest/links | Unit-контур |
| Установленный Kodex / Pod replacement / S3 / WORKFLOW | NOT RUN для нового candidate |
| Полный cutover / UI / owner lifecycle / установка | Ветка продолжения, не готова к merge: общий PostgreSQL-контур FAIL |

Синтетический token pressure ускоряет достижение штатного порога, а не
имитирует многочасовую нагрузку или реальные пределы облачной модели.
Нормализованные counters OpenCode учитывают uncached input отдельно от
cache read/write, visible output отдельно от reasoning. Accounting не
доказывает физический reuse KV и не подтверждает отсутствие retention.

## Ограничения исходной точки передачи

Изолированный native adapter можно квалифицировать независимо от включения в
платформу. WIP перехода owner/controller/installer на native contract нельзя
считать установленной функцией по тестам этого пакета. Полный PostgreSQL-прогон
обнаружил незавершённые bootstrap fixtures, старые archive paths, зависимости
purge graph и сценарии terminal/retry. Тогда их требовалось устранить до cutover;
миграция041, новые образы и RoleImage ещё не были установлены. Это историческая
граница adapter-среза, а не состояние последующей установленной квалификации.

Точка воспроизведения native harness: `make test-opencode-native`, с явным
`KODEX_TEST_OPENCODE_BINARY`. Опциональный `KODEX_TEST_LITELLM_REDIS=1` запускает
изолированные LiteLLM1.104.2/Redis7.2 по digest, без доступа к внешней модели.
Полный native пакет с race после исправления SSE-учёта прошёл за210.074s,
включая managed effects, compaction, pruning, official export/import и
изолированный LiteLLM/Redis. Это локальный synthetic model
контур, не квалификация реального облачного account либо аппаратного inference.

В source `810c0eba1a7348036f8bdf61e6632d0c36c6876c` очередь V1 SSE сохраняет
ссылку на payload до сериализации (`session/processor.ts`,
`server/routes/instance/httpapi/handlers/event.ts`). Поэтому первое
`message.updated` может уже содержать `time.completed`, хотя `step-finish`
ещё не доставлен. Наблюдатель теперь ждёт обе части и сохраняет ограниченное
окно последних завершений для дедупликации. Регрессия воспроизводит раннее
завершение, повторные события и 4097 последовательных сообщений без накопления
всего transcript. Бюджет полного пакета — 300s, внешнего запуска — 360s;
индивидуальные ограничения native-сценариев сохранены.

## Каталог моделей после удаления Codex runtime

Срез #2108 оставляет один источник наблюдений `REMOTE_API`. CP выбирает только
аккаунт exact настроенного OpenCode definition, действующий credential и API_KEY.
Отсутствующая конфигурация не создаёт задач опроса. Число и имя удалённого enum
REMOTE_CODEX резервируются в Proto; decoder прежнего источника отсутствует.

| Путь | Authority, состояние и потребитель |
| --- | --- |
| PWA → gateway → ListModelCapabilities | Проверенные OIDC/внутренние полномочия, прежняя account eligibility; READY только по текущему REMOTE_API receipt; public endpoint и RPC не меняются |
| CP worker → ClaimProviderModelCatalogTasks | CP владеет account/credential/version и immutable task; отсутствующий или чужой definition не получает claim; API_KEY назначен из проверенного состояния |
| Generated client → ObserveProviderModelCatalog → secret-broker | Exact task/request digest, workload/method, account/credential pins, deadline; configured definition и API_KEY проверяются **до** чтения секрета |
| Broker → configured provider /models | Прежние exact TLS/egress/credential boundary и allowlist; URL из task/payload не принимается |
| Complete → CP receipt → gateway/PWA | Lease/fence/generation и текущие owner pins; одна транзакция сохраняет observation и закрывает task; REMOTE_CODEX/unknown не становятся READY |

| Lifecycle задачи каталога | Результат и read path |
| --- | --- |
| Create/claim | Прежние атомарные task/fence/request digest; без domain event, owner ledger CP |
| Renew | Не поддерживается; фиксированный deadline не продлевается |
| Complete | Прежний exact receipt, идемпотентность и один атомарный PROVIDER_ACCOUNT_CHANGED при новом completion; consumer — текущая platform projection, повтор события не создаёт |
| Cancel/delete/revoke/config drift | Прежние owner guards закрывают применение; удалённый/чужой definition не получает новую задачу; authority не восстанавливается по receipt |
| Expiry/retry | Прежний terminal expiry; повторный опрос создаёт новую task с новыми pins, без переноса device authority |
| Dead-letter/WAITING_OWNER/CHANGES_REQUESTED | Не являются состояниями этого task kind; не преобразуются в успех |

Новых deployment, listener, transport permission или secret key нет. Источник
контракта проверен через Context7 `/protocolbuffers/protocolbuffers.github.io`:
[резервирование удалённых enum](https://protobuf.dev/programming-guides/proto3/#reserved).
Это карта изменения; результаты проверок фиксируются отдельно по SHA.

## Явная проверка API-подключения

`POST /api/v1/provider-accounts/{providerAccountRef}/verification` заменяет
снятый device-only endpoint без alias. PWA отправляет прежние If-Match,
idempotency key и CSRF; gateway использует generated
`VerifyProviderAccountAuthorization`, operation
`platform.command.provider-accounts.authorization.verify`. Actor приходит из
проверенной OIDC session/service context; accountRef остаётся locator.
CP сначала разрешает account в tenant/owner boundary, затем OCC и receipt.

| Переход проверки подключения | Состояние, событие, потребитель |
| --- | --- |
| Create verification | Exact enabled AUTHORIZED account, current credential, configured provider и API_KEY; owner transaction создаёт PENDING с account version/credential revision, audit/receipt и PROVIDER_ACCOUNT_CHANGED; PWA получает PENDING, не успешный probe |
| Claim/renew | Сам verification не имеет lease; привязанный catalog task использует прежний claim/fence/deadline; renewal отсутствует |
| Complete | Один exact REMOTE_API observation до deadline → VERIFIED или FAILED; атомарный PROVIDER_ACCOUNT_CHANGED, PWA/realtime readback; identity credential не меняется |
| Repeat/lost response | Свежая owner eligibility до receipt; прежний verification ref и текущий readback, без второго probe intent/event |
| Disable/revoke/delete/config drift | Owner guards и отмена catalog task закрывают применение; verification STALE/FAILED по прежнему owner sweep, событие на изменённый account; поздний complete не восстанавливает доступ |
| Deadline/expiry | Прежний bounded sweep переводит PENDING в FAILED; PROVIDER_ACCOUNT_CHANGED и authoritative account verification read |
| Retry | Новая явная owner-команда с новым key создаёт новый verification и новую catalog task; credentials не обновляются автоматически |
| Dead-letter/WAITING_OWNER/CHANGES_REQUESTED | Не поддерживаются этим видом; нет преобразования в VERIFIED |

Bootstrap API credential может не иметь interactive authorization attempt:
допуск требует exact настроенный definition/current credential, а брокер перед
remote GET декодирует только его typed API material. Любая сохранённая
AUTHORIZED попытка другого метода закрывает проверку. Новых workloads, keys,
listener или сетевых направлений нет; меняются существующие generated RPC,
operation profile, authority registry и target-owned service policy.

Материализация API key также требует обязательный owner-derived definition
во всём пути reservation → domain port → generated RPC → broker port → typed
credential. Пустой либо старый definition не подменяется локальным default.
Reservation принимает только API_KEY и exact настроенный route после account
eligibility; публикация, ambiguous commit, reference readback и compensation
сохраняют прежние task/account/attempt/UID/version/digest границы.

## Bootstrap новой установки и начальные egress-проекции

Release и локальный render получают одну конфигурацию через
`tools/install/model-provider.py`: Git-owned exact definition/model, typed
credential из приватного API-key файла и отдельный cache namespace key.
Локальные `codex login`, автоматический импорт старых auth-файлов и SQL default
`openai-codex` удалены. `provider-bootstrap.py` принимает только canonical
credential либо новый seed с точным именем, namespace epoch, labels, annotations
и digest; прежний неполный snapshot не читается как вход миграции. Seed создаётся
лишь до появления owner state; повторная установка разрешает current credential
через authoritative owner readback/CAS. Потерянный ответ create не разрешает
повторить внешний эффект без чтения deterministic identity.

Изменение provider меняет digest базовой egress policy. Оба renderer вызывают
`egress_bootstrap_projection.py`, который использует существующие Go-команды
`mail-projection` и `integration-projection` и связывает пустые начальные
ConfigMap, mounts, digest env и email runtime с фактической базовой policy.
Этот offline producer отклоняет непустые или опубликованные поколения; он не
подменяет CP publisher и не переписывает live-конфигурацию. Локальная почтовая
проекция затем материализует текущий typed source также по итоговой policy,
а не по исходному файлу из `deploy/k8s/base`.

Для браузерной проверки использован Context7 `/microsoft/playwright`:
[pageerror и pageErrors](https://github.com/microsoft/playwright/blob/main/docs/src/api/class-page.md).
Synthetic provider fixture использует API_KEY, обязательное bootstrap-поле
speechTranscription и проверяет отсутствие исключений страницы. Прогон проверяет
verification через новый endpoint, замену ключа, realtime readback и UNKNOWN
replay. Он не является доказательством доступности реального провайдера или
кластерной приёмки.


Квалификация полной установки выявила регрессию predecessor optional antivirus:
полная замена `runtime_file_source_visible` потеряла чтение `artifact_history` и
ограничение SERVER_DAG по `workflow_runtime_artifact_pins`. Исправление входит в
ещё не поставленную миграцию041, которая сверяет точный predecessor перед заменой.
Публичные metadata readback и миграционный verifier требуют новый source digest;
возврат прежней функции закрыто отклоняется. Обычные файлы сохраняют явный
`NOT_SCANNED`; skills и структурированные workflow evidence по-прежнему требуют
`CLEAN`. Это не новый grant и не перенос данных прежней установки.

### Допуск reasoning и независимый путь распознавания речи

Путь настройки reasoning: опубликованный overlay и выбранная модель → проверенный
каталог возможностей аккаунта → effective effort в immutable RuntimeRevision →
RunnerInput → проверка точного provider/model → model options OpenCode → штатный
SDK Responses либо Chat Completions. Разрешены `low`, `medium`, `high`; Messages
не переводит их неявно в другой протокол. Исходные overlay-поля прежнего runtime
для personality, web search, history и login shell отклоняются. Exact retry
использует закреплённый effective effort; настройки не назначают полномочий.

Для закреплённого source `810c0eba1a7348036f8bdf61e6632d0c36c6876c` проверены
[session/llm.ts](https://github.com/anomalyco/opencode/blob/810c0eba1a7348036f8bdf61e6632d0c36c6876c/packages/opencode/src/session/llm.ts)
и [provider/transform.ts](https://github.com/anomalyco/opencode/blob/810c0eba1a7348036f8bdf61e6632d0c36c6876c/packages/opencode/src/provider/transform.ts).
Context7 `/anomalyco/opencode` использован для поиска V1 model/agent options;
совместимость подтверждает закреплённый source и настоящий бинарник, а не latest
документация. Native wire-тест проверяет отсутствие параметра и `low`/`high`
для обоих API. Он не доказывает поддержку конкретной облачной моделью.

STT сохраняет отдельный фиксированный транспорт OpenAI и собственные полномочия:
владелец организации публикует SYSTEM_STT → версия/digest привязаны к STT_SERVICE →
caller получает текущий `platform.stt.use` → владелец состояния повторно проверяет
account, immutable credential generation, config revision/digest и прямой маршрут
`opencode-openai` на официальный OpenAI endpoint → secret-broker читает точные
Secret UID/resourceVersion/content digest и декодирует только новый owner-bound
credential envelope → STT получает ключ на ограниченное время для своего adapter.
Чужой gateway, LiteLLM и старый auth envelope не допускаются. Идентификатор account
из запроса не является полномочием. Ошибка допуска возвращает отказ без вызова
провайдера; успешная проекция не меняет состояние и не публикует domain event.
Авторитетный read path — текущая SYSTEM_STT configuration и credential projection.
Результат распознавания не проходит через native transcript OpenCode; это отдельная
возможность платформы. Без допущенного прямого OpenAI account STT показывает
отсутствие готовности, не использует ключ произвольной модели.

Пока native resume квалифицирован для неизменной пары model/runtime profile и
точного provider account. Несовместимая смена отклоняется владельцем уже при
запросе продолжения; она не создаёт бесконечно ожидающий run и не подменяет
сессию пустой историей. Новый явно запрошенный run может открыть новую сессию
с другой разрешённой моделью. Исходные native checkpoint и audit сохраняются.
Это не автоматический fork/перенос transcript между моделями.

Bootstrap и warm reconciliation используют одинаковое правило: включённый
AUTHORIZED account с текущей credential revision и способом API_KEY. Отсутствие
authorization attempt допускается только как установленная bootstrap credential;
при наличии attempt устаревший способ не выбирается. DEVICE_CODE не имеет
приоритета, а REAUTHORIZATION_REQUIRED исключается из нового исполняемого пула.
Новая immutable конфигурация фиксирует только прошедшие актуальную проверку
catalog/model кандидаты; исходная сессия не получает скрытый fallback аккаунта.

Полный PostgreSQL baseline имеет явный общий лимит Go `15m`; deadlines отдельных
сценариев остаются прежними. Первый широкий повтор завершился `FAIL` по прежнему
неявному лимиту `10m` во время штатного ожидания lease expiry, без предшествующих
ошибок assertions. Этот исход не считается PASS. Расширенный набор квалифицируется
повторно целиком; отдельные адресные проверки его не заменяют.

Повтор на исходном коде `33f37cc21` завершён: полный PostgreSQL18.3 component-набор
PASS648,946с, завершающие read-only/owner проверки PASS. Native harness этого кода
с настоящими OpenCode1.19.5/LiteLLM1.104.2/Redis и synthetic inference — PASS270,439с:
144managed effects,36compactions,256retained messages, export804136bytes,
максимальный model HTTP body17736bytes. Эти локальные результаты не подтверждают
CI, установленный кластер или аппаратный/облачный cache profile.

## Настройки исполнения через существующий overlay

Для #2108 предпочтения context/cache принадлежат опубликованной revision overlay
агента. Git-owned provider descriptor задаёт endpoint/model ceilings,
qualification и обязательные ограничения маршрута. Overlay не изменяет descriptor,
qualification, credentials, cache namespace key или источник authority. UI-owned
предпочтения не могут ослабить обязательную route policy. Служебный config digest
остаётся дайджестом исходного Git descriptor; overlay имеет собственные
source/version/digest в прежней RuntimeRevision.

| Сценарий | Сквозной путь и инвариант |
| --- | --- |
| Создать/изменить draft | Проверенный actor → прежний agent overlay endpoint → generated RPC → owner boundary агента, затем version/idempotency → immutable draft. Произвольные provider options, salt, endpoint и qualification не входят в editable schema |
| Validate/publish | Прежние специализированные команды overlay; CP проверяет exact provider/model и cache enforcement до публикации. Ошибка не меняет active revision; обязательные ограничения Git нельзя отменить предпочтением UI |
| Git-owned конфигурация | Действуют прежние source ownership и отдельный copy/detach. UI не переписывает Git-owned объект; настройки разных владельцев не используют одно поле хранения |
| Readback | Прежний runtime configuration view показывает requested overlay и effective context/cache с UNKNOWN/UNSUPPORTED и причиной. Чтение не меняет состояние и не создаёт события |
| Claim/retry/continuation | CP разрешает свежие права и опубликованный overlay, закрепляет revision. Exact retry сохраняет immutable snapshot; continuation получает новое разрешённое состояние |
| Runner | Проверяет signed input и ту же typed policy, передаёт только штатные compaction/prune и квалифицированные cache controls native adapter. Qualification не пересчитывается из ответа модели |
| Terminal/cancel/delete/expiry | Прежние owner transitions закрывают leases/grants; изменение overlay не оживляет run и не продлевает срок исполнения |
| Ошибка cache enforcement | Обязательная неподдержанная политика отклоняется до model HTTP request. NO_REUSE и NO_STORE остаются независимыми; transport не выбирает более слабый fallback |

Изменения используют прежние RPC registration, clients, readiness и deploy
ownership CP/gateway/runner. Отдельных фоновых задач, событий или второго
policy owner не добавляется; audit/idempotency/event cardinality существующих
команд overlay сохраняются. Матрица задаёт проверяемый путь реализации, а не
свидетельствует об установленной приёмке.

Редактор агента предлагает наследование маршрута, auto-compaction/prune,
optimization/reuse scope и строгие no-reuse/no-store/required через ту же TOML
схему, что проверяет CP. Настройки проходят draft → validate → publish;
несовместимый строгий запрос остаётся INVALID и не меняет published revision.
Фактическая конфигурация показывает запрошенные и действующие native policies.
Старые Codex overlay поля и hosted-search selector удалены, включая managed
assistant schema и неполный legacy read projection. Поиск через managed tools
остаётся отдельным разрешением, не параметром модели.

Локальная проверка редактора: unit/runtimecontract с race, CP unit, PostgreSQL
publication/history/rollback и SYSTEM/PROJECT assistants, gateway HTTP и
controller callback race, producer/consumer managed MCP, UI unit и Chromium
на 390/1440/2900 px. Настоящий OpenCode + LiteLLM/Redis с synthetic model
повторно прошёл native harness: 144 tools, 36 compactions, 256 retained messages,
export 804318 bytes, максимальный model HTTP body 17738 bytes; 246.813 s.
Это forced-threshold квалификация, не многочасовая нагрузка и не cluster E2E.
Полная установка, несколько provider definitions и установленная приёмка
по-прежнему не подтверждены этим срезом.

## Несколько маршрутов: сквозная карта установки

Каталог установки — один Git-owned immutable документ с закрытым набором
provider definitions и точным default provider/model. Это требования текущего
продолжения #2108; наличие этой карты не означает завершённую реализацию.
В RunnerInput по-прежнему входит только выбранный descriptor, не весь каталог.
Учётные записи и API keys создаются через прежний owner lifecycle; наличие
маршрута в каталоге не выдаёт право использовать чужой account.

| Сценарий | Полный путь и граница состояния |
|---|---|
| Чистая установка | Проверенный owner input → installer closed catalog → immutable ConfigMap/digest → CP registration и broker/egress configuration. Default model должен принадлежать exact default definition; пустая/дублирующаяся/неоднозначная конфигурация отклоняется до apply |
| API key account | Проверенный actor и tenant → прежний provider-account endpoint/RPC → owner definition eligibility → exact attempt/account credential command → broker выбирает один descriptor по owner definition. Чужая definition не разрешает чтение секрета; credential envelope закрепляет definition |
| Каталог моделей | Owner task/claim/request digest → проверенный service principal → exact account/version/credential/definition → broker HTTP по одному маршруту → ограниченное наблюдение → owner completion CAS. Model alias другого маршрута и payload definition не назначают authority |
| Выбор в UI | Каталог definitions/accounts/models → существующий agent runtime publication с exact catalog pins → owner transaction/version/idempotency → immutable runtime configuration. Один model ID у двух провайдеров не делает их взаимозаменяемыми |
| Claim/continuation/retry | Текущие grants + выбранный account/definition/model → свежая RuntimeRevision → один descriptor в signed RunnerInput → broker → OpenCode adapter. Exact retry сохраняет прежний snapshot; несовместимый native binding блокируется, не очищается |
| Egress | Signed configuration digest/base URL/addresses → exact registered route → TLS hostname/CA и destination pins. Несколько definitions на одном host не разрешают выбирать произвольный descriptor только по имени; runtime сравнивает полный подписанный route |
| Изменение Git-каталога | Установочный drain и положительный join активных writers предшествуют смене immutable конфигурации. Existing UI selections не переписываются. Удалённая definition закрывается, её queued/catalog tasks истекают по прежнему owner lifecycle; новый claim/renew не получает старый маршрут |
| Stop/delete/terminal/expiry | Прежние owner transactions закрывают весь execution graph и grants. Каталог не создаёт альтернативный переход, retry или «оживление» терминального run; events/read paths и cardinality прежних task kinds сохраняются |
| Отказ/default | Неполный default, неизвестный provider/model, неподтверждённая строгая policy либо отсутствующий egress route дают закрытый отказ. Другой account/provider не выбирается как неявный fallback |

Producer/client registration, RPC, inbox/effects и deploy ownership остаются у
существующих CP, broker, controller, gateway и runner. Qualification относится к
exact API/model/proxy/route, а не к факту наличия нескольких definitions.

Каталог имеет формат `kodex.model-provider-catalog/v1` и общий source revision,
явные default provider/model, не более 16 независимых descriptors. Старый
одиночный installer-файл не читается. Bootstrap key создаёт account только
для default provider; дополнительные accounts проходят обычную авторизацию
API key и удалённую проверку моделей. Один alias не выбирает provider.

Для прямого Messages catalog используется `GET <base_url>/models` с
`x-api-key` и закреплённым `anthropic-version: 2023-06-01`; для LiteLLM catalog
используется Bearer credential proxy. Неполная pagination даёт UNVERIFIED,
не выдуманный полный список. Через Context7 проверены официальный
`/anthropics/anthropic-sdk-typescript`, `models.ts` и `client.ts`; текущий SDK
не считается доказательством поддержки установленным OpenCode. Synthetic
broker-тест проверяет конкретные headers и cross-definition отказ; реальная
доступность account подтверждается только установленной проверкой.

Контракт каталога зарегистрирован как `model-provider-catalog-v1`; egress schema
ссылается на него, а он — на единственную схему runtime descriptor v10. Проверки
разрешают эти ссылки из закрытого локального реестра без сетевой загрузки.
Для `github.com/google/jsonschema-go` через Context7 проверен `ResolveOptions.Loader`,
его сигнатура сверена с исходником закреплённого v0.3.0.

## Измерения model requests: сквозной путь

Требование #2108 разделяет обычные шаги, штатную compaction и auxiliary calls.
Карта была составлена до реализации. Локальные проверки и кластерная приёмка
отчётно разделяются; наличие схемы пути не подтверждает установленный результат.
Native `step-finish` даёт нормализованный расход, но время получения SSE event
не является TTFT фактического HTTP request. В закреплённом upstream
`session/llm/request.ts` вызывает `chat.headers` с agent/session/model и
передаёт headers в SDK; image-owned fetch hook уже охватывает реальные запросы,
включая SDK retries. Эти seams квалифицируются на настоящем бинарнике.

| Сценарий | Полномочия, переход и потребитель |
|---|---|
| Начало request | RunnerInput и admitted image назначают route; native hook передаёт только закрытую классификацию обычного/summary/auxiliary вызова. Внутренняя metadata удаляется fetch hook до upstream; model ID и payload не назначают authority |
| TTFT/завершение HTTP | Тот же fetch wrapper измеряет каждый фактический request и первый содержательный streaming output по закрытому API. Timing начинается непосредственно перед send, не на начале бизнес-хода. Неполный/неизвестный ответ остаётся UNKNOWN/PARTIAL; отсутствующий token не становится нулевым TTFT |
| Native usage | Observer получает `step-finish` в exact native session, отдельно классифицирует summary и обычное сообщение и валидирует counters. Нормализованный native input уже включает cache reads/writes в общей сумме; подмножества не прибавляются повторно. Cost без квалифицированного источника остаётся UNKNOWN |
| Доставка | Приватный loopback hook path привязан к свежему bearer и текущему execution; ограниченный callback идёт через существующий runner progress → runtime-controller → CP ReportExecutionProgress. CP разрешает tenant/root/node/session/turn/attempt и lease/fence по авторитетному состоянию, а не по metadata измерения |
| Устойчивый результат | CP сохраняет закрытую безопасную measurement projection в существующем run event и outbox одной owner transaction. Stable receipt не допускает двойного учёта повторной доставки. Model request и native step — разные единицы: SDK retry не выдаётся за новый бизнес-Turn или новый native step |
| Stop/terminal/revoke | Прежние owner transitions закрывают lease/grant; новые observations от stale writer отклоняются. Уже подтверждённые измерения сохраняются в истории. Неизмеренный хвост не реконструируется как нулевой расход; metrics не разрешают повтор внешнего effect |
| UI/метрики | Защищённый event read/realtime показывает request/step phase и completeness; Prometheus использует только закрытые source/phase/outcome/completeness и token-kind labels. Prompt, reasoning, salt, credential, session ID и model alias не попадают в общие labels. Measurement не меняет RUNNING/COMPACTING phase и не объявляет SUCCESS |

Общий native OpenTelemetry в этом срезе не включается автоматически:
проверенный `session/llm.ts` не отключает запись inputs/outputs в SDK telemetry.
Нужен узкий secret-free measurement path без экспорта prompt/transcript.

### Исполняемые consumers и границы доказательств

При установленной проверке первый progress выявил nil dereference в broker
reader: оставшаяся ветка считалась tool call. Reader теперь отдельно допускает
проверенные progress и measurements, а tool ledger изменяет только ненулевой
`ToolCall`. Регрессия передаёт recovery/running/compacting и оба источника
измерений через настоящий framed writer/reader; callback получает исходный
порядок, а terminal failure остаётся failure. Неизвестная фаза и смешанное
объединение отклоняются до callback. Изменение не создаёт grant, lease,
checkpoint, retry или разрешение повторить effect; прежние owner transitions
из таблицы выше сохраняются. Установленный результат требует нового runner
digest и отдельного повторного запуска, локальный тест его не заменяет.

`ModelMeasurement` — закрытая проекция максимум4096байт. Native `step-finish`
сохраняет PARTIAL usage, отдельно cache-read/cache-write/reasoning; HTTP wrapper
не выдумывает usage из latency. Время первого содержательного delta (включая
reasoning либо аргументы tool) измеряется от фактического fetch. Это не точное
время генерации первого токена внутри провайдера. Неполный SSE, отсутствие
измерения либо прекращение потока сохраняют неполноту. Parser держит ограниченную
часть frame, не создаёт `tee`, не меняет bytes и уважает backpressure.

Приватный `/model-measurements` доступен только на прежнем provider loopback
bridge с fresh bearer и exact RuntimeRevision. Model ID, session ID и tenant
в payload отсутствуют. Broker сериализует native и HTTP observations; после
positive native join выполняет bounded HTTP shutdown до terminal frame.
Consumer callback доставляет одну immutable receipt с ограниченными retries.
CP перед чтением квитанции повторяет active lease/fence/root/deadline guards.
Ключ назначается из owner lease ID, generation и measurement ref; повтор не
добавляет audit/outbox/metrics. Lookup использует прежний indexed idempotency
store, а не сканирует всю историю при каждом шаге.

Новое событие — прежний `TURN_PROGRESS`, cardinality один на принятую квитанцию,
origin exact execution. Оно не меняет progress summary узла. Run outbox сохраняет
прежние sequence/root pins; gateway после wake читает exact authoritative event
через защищённый `ListRunEvents`, затем общий HTTP/WebSocket mapper сохраняет
measurement. Структура в Proto/OpenAPI/browser AsyncAPI одинакова. Отдельная
schema migration не нужна: typed projection хранится в существующем `safe_delta`.
Новый decoder закрыто проверяет её и не вводит reader старого runtime.

PWA показывает сводку только **загруженной** истории, отдельно обычные шаги,
сжатие и auxiliary requests. Receipt повторно не складывается, измерение не
получает индикатор текущей работы. Неизвестный TTFT и стоимость отображаются
явно. Измеренные cache tokens не доказывают физическую изоляцию, отсутствие
retention или ускорение.

После подтверждённого owner commit CP обновляет process-local operational
Prometheus counters/histograms. Crash или потерянный COMMIT acknowledgement
могут пропустить такое обновление; эти counters не являются durable billing.
Авторитетный readback — сохранённые run events. Dashboard содержит отдельные
phase/usage/TTFT panels; служебные идентификаторы и значения модели в labels
не включаются. `/metrics` размещён на существующем technical listener, без
нового публичного endpoint или изменения сетевой authority.

Проверены официальные исходники закреплённого OpenCode
`810c0eba1a7348036f8bdf61e6632d0c36c6876c` (`session/llm/request.ts`,
`packages/plugin/src/index.ts`) и через Context7 Node.js24.22.2 Web Streams
`pull`/`cancel`/`highWaterMark`. Node docs объясняют API, а совместимость с Bun
в OpenCode подтверждается отдельным real-binary harness. Штатный
`make test-opencode-native` также запускает bounded transport tests: все три
API, fragmentation, отмена, отдельные HTTP attempts и oversized frame.

## Удаление оставшихся диагностик прежнего движка

После переключения native driver удалены неиспользуемые app-server call/stream,
account/read, rollout-source и token-usage классификаторы, таблица Codex notifications
и старые process/request quotas. Общий закрытый JSON decoder остаётся только
транспортом приватного broker, а не reader прежних сессий. Secret-broker больше
не содержит стадий CLI model/list/cache/process наблюдателя. Capture tool принимает
текущий producer record с закрытыми stage/class и не декодирует старые записи.
Сведения native terminal/checkpoint и provenance проходят прежние проверки;
отказ процесса не становится успешным result. Это не подтверждение кластерной
приёмки: она записывается отдельно после установки immutable image.

## ABI5 в owner guard архивных задач

Живой сценарий #2108 обнаружил несовместимость producer ABI5 с двумя ABI4
предикатами `guard_workspace_archive_task`: SNAPSHOT не создавался после
подтверждённой quiescence/release. Миграция042
`20261112000100_workspace_archive_runtime_abi.sql` проверяет точный predecessor
и заменяет лишь эти два предиката. OID, ACL, сигнатура, security mode, volatility,
язык и search_path сохраняются; строки истории, workspace и task не меняются.
Исторические миграции040/041 и их verifiers не расширяются. Доставка использует
профиль `workspace-archive-abi` существующего immutable migration tool, drain и
readback. Профиль042 сохраняет канонические три replica portable deployment;
прежние stable-профили сохраняют свои две. CAS/journal фиксируют точный старый
image и spec, повторный resume не создаёт новую миграцию. Обратной goose-миграции нет: возврат требует совместимого forward fix.

Сквозной путь: controller с exact workload authority → `ObserveWorkspace` →
owner lease/RR/fence и positive join → `CHECKPOINT_PENDING`/release →
`ClaimSessionArchiveTasks` архивного worker → owner SNAPSHOT intent и SQL guard →
immutable worker grant → PVC/S3 snapshot → owner archive receipt → явный новый
бизнес-ход → RESTORE intent/guard → exact generation restore → свежий writer.
Версия/idempotency task не заменяет tenant, session, agent/workflow и lineage.

| Переход | Обязательное доказательство и результат | Событие / read path |
|---|---|---|
| Create/claim SNAPSHOT | CHECKPOINT_PENDING, positive join, released writer, exact ABI5/RR/source; одна задача поколения | Существующий owner audit и session storage readback |
| Renew | Exact task/attempt/generation/fence и grant; вход неизменяем | Существующий task receipt/readback |
| Retry/lease expiry | Новая attempt/grant; reconciliation-only для неопределённого внешнего исхода | Существующий owner task lifecycle |
| Complete SNAPSHOT | Проверенные object version/digest и tree metadata; CHECKPOINT_READY; PVC не удаляется | Immutable archive receipt и session storage readback |
| RESTORE claim/complete | Явно разрешённый новый ход, точный source archive, новое поколение; native checkpoint обязателен отдельно | Существующие owner receipts и новое readback состояния |
| Cancel/terminal | Outcome run не меняется поздним checkpoint; новая работа не возникает автоматически | Существующий terminal event; storage-only completion читает session_storage |
| Delete/dead-letter | Прежние ownership, retention и ограниченный retry budget; миграция их не меняет | Существующие task/owner read paths |
| WAITING_OWNER/CHANGES_REQUESTED | Не создают новый writer или archive grant сами по себе | Существующий owner gate/workflow read path |
| Отказ до Pod/BIND | Отдельный `STOPPED_BEFORE_BIND` принимает только точный positive stopped witness; отсутствие Pod остаётся unknown | Immutable owner receipt и workspace/native readback; матрица ниже |

Актуальный PostgreSQL baseline включает `TestWorkspaceWriterOwnerComponent` и
`TestWorkflowWorkspaceOwnerComponent`. Их оснастка отдельно передаёт native
checkpoint через настоящий поздний owner completion после отмены и проверяет
сохранение CANCELLED. Это synthetic worker metadata, а не доказательство
физического PVC/S3 или native export. Проверка миграции запускается через
`scripts/tests/control-plane-postgres-test.sh --workspace-archive-abi-upgrade`: она
проверяет drift predecessor, точные атрибуты и repeat. Отдельный
`--workspace-archive-abi-fresh-install` доказывает пустой bootstrap и всю цепочку
миграций на новой disposable БД.

Managed read сохраняет порционный лимит32768 байт независимо от полного лимита
файла1MiB. Неправильный диапазон возвращает безопасную диагностику без данных
файла; исправление аргументов не разрешает повтор неизвестного внешнего эффекта.
Кластерный сценарий с ошибочным `maximum_bytes=1048576` был отклонён корректно;
успех записи не считается успехом последующего чтения.

Профиль доставки042 проверяет канонический portable Deployment с тремя replica,
метками `production/web-only` и отсутствием `local-profile`; локальный stable
профиль прежних миграций сохраняет две replica. Отключённая наблюдаемость допускает
только точный `OTEL_SDK_DISABLED=true`, без произвольных дополнительных env.
Проверочный Job с `imagePullPolicy=Always` обязан подтвердить настоящий node pull
до остановки control-plane. Импорт image в containerd не заменяет эту проверку.

Для локальной установки alias `registry.local.kodex` явно связывается с текущим
promoted pull endpoint флагом `--bind-platform-registry` скриптов
`tools/dev/configure-{k3d,local}-node-registry.sh`. Это меняет только фиксированный
alias и выбранный endpoint; остальные registry entries сохраняются. Exact TLS,
mTLS и application credentials берутся из штатного node-pull material, без
plaintext или skip-verify. Readback проверяет alias отдельно. Проверены через
Context7 официальные [правила K3s private registry](https://docs.k3s.io/installation/private-registry):
auth/TLS назначаются hostname endpoint, конфигурация применяется на каждом узле
с перезапуском K3s. Неуспешный check Job сохраняется как отдельная попытка; новая
попытка миграции связывается с его terminal receipt.

Кластерная доставка042 подтвердила schema postcondition и восстановление трёх
replica control-plane. Штатные workspace SNAPSHOT и RESTORE выполнились с первой
попытки, но следующий native turn завершился до inference после
`NATIVE_SESSION_RECOVERING`, без positive provider join. Полный resume остаётся
FAIL. Исходный export не изменился; отдельный offline import/start/exact session
read в закреплённом runner image под UID10002 прошёл. Это не доказывает рабочий
broker path. Безопасная диагностика теперь сохраняет первую границу отказа при
ошибке завершения MCP bridge и различает native import/start/bind/join/export.
Незавершённый intent следующего native поколения не удаляется ради retry:
восстановление требует согласованного owner lifecycle и сохранения исходного
checkpoint, файлов и неопределённого хвоста.

В следующей установленной диагностической сборке подтверждён тот же отказ resume;
хеш runner внутри RoleImage совпал со сборкой. Регрессионный тест воспроизвёл
причину: recovery progress занимал sequence1, а reader принимал process observation
только на sequence1. Исправление допускает ровно один recovery prefix, сохраняя
exact UID/input/checkpoint/process binding и исходный порядок холодного запуска.
Источники сценария: #2108, GUIDE-DOC-003 и GUIDE-DOC-006. Инициатором остаётся
авторизованный session continuation через gateway и owner command; owner выбирает
checkpoint и immutable input. Изменение затрагивает только внутренний broker
между provider writer и runner; новых endpoint, grants и domain events нет.
Проверенный progress попадает в существующий runtime callback и owner read path,
но не изменяет authoritative session state или idempotency/version.

| Переход broker | Разрешённый результат и граница |
|---|---|
| Холодный старт | Exact process observation только sequence1 |
| Начало восстановления | Один recovery progress sequence1; OpenCode, exact UID, валидные checkpoint metadata |
| Успешный import/start | Exact process observation sequence2; затем обычные activities |
| Ошибка import/start | Неуспешный terminal без выдуманного process proof; успешный итог запрещён |
| Повтор/чужой binding/промежуточная работа | Закрытый отказ до доставки неверного activity |
| Stop/cancel/timeout | Прежний owner lifecycle и обязательный positive writer join; progress их не заменяет |
| Retry/lease expiry/dead-letter | Прежние attempts/fences; broker не выдаёт новый grant и не повторяет effect |
| Complete/delete | Прежний terminal/checkpoint/retention; recovery progress не меняет владельца состояния |
| WAITING_OWNER/CHANGES_REQUESTED | Прежний gate; observation не разрешает продолжение |

Локальный тест порядка кадров сам по себе не доказывает установленный resume,
сохранность файлов после Stop или отсутствие повторных effects. Эти сценарии
требуют нового полного runner/RoleImage и отдельной кластерной проверки.

## Очистка прежней версии архива

Задание `DELETE_OBJECT` для сохранённого архива получает из его
неизменяемой квитанции поколение, исходную контрольную точку, модельную сессию
и `RuntimeRevision`. Контрольная точка в текущей рабочей области может быть уже
новее. При выдаче проверяются область архива, истечение срока хранения,
допустимое состояние и точные ключ и версия объекта. Воркер повторяет
проверку ключа и версии по квитанции перед вызовом хранилища.

После исчерпания попыток очередной проход GC сохраняет `DEAD_LETTER` для
той же версии. Ограничения действующего lease и сверка подтверждения остаются
обязательными. Квитанция без точной версии или с ключом вне исходной сессии и поколения
не создаёт задание GC. Уже записанное `READY` с неподходящей привязкой
переходит в `CANCELLED` с причиной `SESSION_ARCHIVE_GC_RECEIPT_INVALID`.
Этот переход сохраняет объект и квитанцию. Он не меняет действующие claims.
Объекты, оставшиеся после неудавшейся записи снимка, очищаются
по отдельному пути существующего механизма.

## Конкуренция owner claim после подготовки workspace

Установленная проверка WORKFLOW выявила отказ до первого model request:
`NOWAIT` на строке `sessions` вернул `55P03`, а adapter преобразовал его в
`Conflict`. Owner ошибочно завершил весь граф как `RUNTIME_INPUT_INVALID`,
хотя CREATE/PREPARE тома уже имели положительные квитанции. Тот же путь
использует обычный AGENT. Readiness до запуска не доказывает отсутствие
конкуренции при последующем claim.

Источник требования — #2108 и GUIDE-DOC-006. Авторизованный owner запускает
AGENT либо WORKFLOW через `POST /api/v1/runs`, gateway и `LaunchRun`.
Runtime-controller вызывает внутренний `ClaimExecution`; control-plane
разрешает initiator из сохранённого root, проверяет текущие grants и блокирует
точную session/workspace. Payload не назначает authority. Ошибка PostgreSQL
теперь возвращает `Unavailable` и откатывает транзакцию claim целиком. Уже
подтверждённые CREATE/PREPARE из прежних транзакций сохраняются. Следующий
ограниченный цикл controller снова выполняет все owner-проверки; leases,
RuntimeRevision и provider writer не появляются до успешного допуска.

| Сценарий / переход | Состояние, ответ и наблюдение |
|---|---|
| AGENT: session занята другой транзакцией | Unavailable; run/node/workspace и idempotency receipt не меняются; событий нет; `GET /runs/{ref}` остаётся авторитетным чтением |
| WORKFLOW: session координатора занята | Unavailable; root и плановые этапы не получают FAILED/CANCELLED; событий нет; `GET /runs/{ref}/graph` сохраняет граф |
| Следующий claim AGENT после известного rollback | Свежая проверка actor/grants/version; один RuntimeRevision/lease и прежний `TURN_STARTED` только после commit |
| Следующий claim WORKFLOW после известного rollback | Дополнительно exact опубликованная версия и координатор; один допуск координатора, без запуска плановых этапов от имени host |
| Отсутствующая owner-строка или доказанный mismatch | Прежний закрытый доменный отказ; инфраструктурная ошибка не выдаётся за отсутствие строки |
| Renew / complete / cancel / delete / lease expiry | Их owner-предикаты и события не изменены; временный отказ claim не продлевает lease и не оживляет terminal run |
| Retry / dead-letter / WAITING_OWNER / CHANGES_REQUESTED | Ошибка SQL не создаёт attempt, grant, повтор внешнего effect либо решение gate; действуют существующие специализированные переходы |

Общие аналоги проверены в назначении writer, CREATE/PREPARE тома и подготовке
restore: ошибка запроса отделена от отсутствия строки и проверки прочитанных
полей. Native claim уже различал SQL failure и `RowsAffected != 1`.
Тест использует настоящий PostgreSQL и отдельного держателя блокировки;
драйверный tracer лишь сообщает о фактическом `55P03`, не подменяя SQL или
ошибку. Проверяются неизменность графа/authority/receipt и успешный повтор
того же запроса после известного rollback. Это не заменяет новую установленную
приёмку WORKFLOW. Через Context7 проверены pgx `QueryRow.Scan`, `ErrNoRows`,
`errors.Is/As` и `pgconn.PgError`; зависимость остаётся v5.10.0.

## Базовая egress policy и publisher интеграций

Приёмка #2108 выявила второй независимый отказ перед GitHub tools:
model-provider render изменил базовую policy gateway, но сохранил прежний
`CONTROL_PLANE_EMAIL_GATEWAY_POLICY_DIGEST`. Publisher интеграций правильно
отклонил Deployment с несовпадающим digest на этапе
`kubernetes_deployment_source`. Наличие готового inference route не доказывает
готовность integration route.

Оба renderer, release и local, вызывают общий bootstrap consumer. После
квалифицированного Go producer он назначает control-plane тот же точный digest,
который получает gateway. Отсутствующие, повторные, косвенные и некорректные поля
закрыто отклоняются. Отдельное связывание owner consumer не меняет поколения
mail/integration projections; непустая проекция по-прежнему запрещает повторный
bootstrap. Для действующей установки применяется адресный fenced rollout
Deployment с сохранением текущих проекций и проверкой фактического readback.
Изменение не добавляет endpoint, grant или новое внешнее действие: существующий
publisher продолжает собственный owner lifecycle. Полный render проверяется
с несколькими provider definitions; live GitHub tools требуют отдельной приёмки.

## Полномочия собственного workspace координатора

После устранения `55P03` установленный WORKFLOW дошёл до owner claim, но Pod
не был построен: fixed coordinator allowlist оставлял только
`platform.run.delegate`, хотя владелец уже выдал этому агенту
`platform.artifact.manage`, а окружение требовало managed workspace.
`configureManagedWorkspacePod` правильно закрыл неполный snapshot. Это отдельный
отказ `RUNTIME_MATERIALIZATION_FAILED` до model request, а не успешный workflow.

Источник — #2108 и workspace координатора по schema040. Owner grant задаётся
через команду агента; `POST /runs` запускает опубликованный workflow, а
`ClaimExecution` разрешает его точного координатора и создаёт immutable revision.
SQL candidate и общий preview/runtime prompt materializer допускают делегирование
и работу с артефактами, но оба разрешения проходят прежнее пересечение actor,
agent и gate authority. Полномочия не выводятся из задания либо native summary.

| Переход | Authority, состояние и событие |
|---|---|
| Initial / continuation координатора | Выданный artifact grant сохраняется в новом RR; без grant он не появляется; прежний `TURN_STARTED` после owner commit |
| Claim / renew / workspace BIND | Точные agent/session/workflow version, workspace generation и lease сохраняются; snapshot не заменяет свежий допуск |
| Delegation / результат / reviewer | Прежние server-owned edges и опубликованные этапы; artifact grant не выдаёт `platform.run.launch` или integration grants |
| Отзыв artifact grant | Старый RR не разрешает новый tool effect; существующие current-grant проверки закрывают доступ |
| Complete / cancel / delete / lease expiry | Прежний owner terminal и закрытие claims/grants; positive writer join остаётся обязательным |
| Retry / dead-letter / WAITING_OWNER / CHANGES_REQUESTED | Только штатный переход и свежая revision; новый allowlist не оживляет terminal run и не подтверждает gate |
| SERVER_DAG_V1 exception manager | Прежний отдельный read/diagnostic профиль; delegation ему не добавляется |

Локальная проверка owner lifecycle теперь требует сохранения явно выданного
artifact capability в AGENT и WORKFLOW snapshot. Проверки координатора без
этого grant по-прежнему требуют только delegation и не допускают чужие файлы.
Кластерный запуск и последствия отказа до BIND проверяются отдельно; наличие
локального теста не освобождает неопределённого writer и не доказывает delivery.


## Подтверждение известной physical attempt при занятом root

Установленный workflow после исправления coordinator capability записал файл и
создал server-owned delegation. Подготовка дочернего PVC остановилась до helper
Job: первая attempt осталась без положительного результата, а повторная
reconciliation закономерно не получила право инициализировать том. Это FAIL
сквозного workflow, несмотря на успешный coordinator turn.

Отдельная PostgreSQL-проверка воспроизводит общий дефект: `RenewWorkspaceVolumeTask`
и report использовали `SKIP LOCKED`, предназначенный для очереди claim. Занятый
root немедленно превращался в `Unavailable`. Известный report теперь после
проверки durable task/lease/fence блокирует точный root с бюджетом не более двух
секунд и более ранним caller deadline. Выбор новых tasks сохраняет `SKIP LOCKED`.
Дальнейший порядок root → session → volume → task, свежая проверка origin и
неизменные CAS сохраняются. Physical Create/Prepare этим кодом не повторяются.

| Переход | Полномочия, состояние и доставка |
|---|---|
| Create / claim | Прежний owner intent, immutable snapshot, attempt/event/grant; занятые кандидаты очереди пропускаются |
| Renew известной attempt | Точные service method, task/lease/fence/generation до root lock; после ожидания проверяются current attempt, expiry, actor и origin; меняется только expiry, authoritative read — attempt ledger, нового события нет |
| Complete / поздний physical report | Тот же ограниченный root lock; прежние positive fact, owner receipt, audit/outbox и запрет повторного внешнего действия |
| Fail / cancel / delete | Существующий owner terminal отзывает grant; ожидание lock не оживляет завершённую задачу и не подтверждает неизвестный результат |
| Lease expiry / retry / dead-letter | Прежний bounded reconciliation-only retry без write credit; старые attempts и physical uncertainty сохраняются |
| WAITING_OWNER / CHANGES_REQUESTED | Политика business graph не меняется; report не принимает human decision и не продлевает business deadline |
| Deadline ожидания | `Unavailable`, rollback и отсутствие physical admission; не `PASS` и не разрешение очистить writer/PVC |

Проверка на настоящем PostgreSQL удерживает root отдельной транзакцией,
подтверждает ожидание через `pg_blocking_pids`, затем освобождает его и сверяет
неизменные lease/fence/generation. Отдельный короткий caller deadline проверяет
закрытый отказ. Сценарий включён для CREATE/PREPARE в AGENT и WORKFLOW lifecycle.
Через Context7 проверены PostgreSQL18 `SELECT` locking clause, READ COMMITTED и
`pg_blocking_pids`; в runtime используется тот же закреплённый PostgreSQL18.3.
Отсутствие исходного helper Job не объявляется исправленным задним числом:
установленная повторная приёмка требует нового разрешённого запуска.


## Изолированный native adapter на локальном Kubernetes

`tools/dev/opencode-cluster-qualification.py` переносит существующую native
оснастку в отдельный новый namespace, не подменяя OpenCode, LiteLLM или Redis.
Она принимает exact `--kubectl`, `--kubeconfig`, `--context`,
`--cluster-uid` и новый приватный `--state`. Режим `plan` требует чистый commit,
собирает тестовый executable из этого SHA и закрепляет его digest вместе с
`--runner-image registry.example.invalid/team/agent-runner@sha256:<64 hex>`. Режимы
`apply`, `readback`, `cleanup` требуют тот же `--plan-sha256`. Они не читают
проектный dotenv, платформенные Secrets или пользовательский workspace.

Context и registry выбираются явно; их имена не заменяют проверку cluster UID.
План закрепляет точный набор Node UID, Ready и amd64, а следующие команды
перечитывают эту границу. Mutable tags, URL/credentials в image reference и
управляющие символы отклоняются. Go-сборка получает только необходимые пути
инструментов/cache и закреплённые параметры, без credentials и Go overrides
окружения оператора. Набор включает текущие owner instructions после compaction
и export/import; переименование context не является способом сменить target.

Если закреплённый runner уже закеширован на конкретном узле, оператор может
передать его точное имя в `plan --node`. План закрепляет соответствующий UID и
обязательное правило выбора узла. Обычный планировщик продолжает контролировать
ресурсы и taints. Перед загрузкой тестового бинарника и при успешном readback
проверяется фактическое назначение Pod.

План содержит только новый Namespace, запрет ingress/egress, immutable ConfigMap
с синтетическим relay и один Pod с тремя закреплёнными образами. Нет Service,
PVC, hostPath, host network, RBAC либо service-account token. Redis и proxy
слушают loopback; upstream связан Unix-сокетом. Новый случайный proxy key
создаётся внутри Pod, атомарно публикуется в private file и не входит в argv,
план или evidence. Запросы модели и инструменты синтетические; платных вызовов
этот профиль не делает. NetworkPolicy не объявляется физической изоляцией
памяти и требует работающего enforcement выбранного CNI.

Source/cluster/node/Pod UID и фактические imageID сохраняются в приватном
readback. Бюджет тестов480 секунд, Pod720 секунд, объёмы emptyDir и ресурсы
контейнеров ограничены. `PASS` требует exit0, завершение тестов без SKIP и точные
imageID. Незавершённый Pod означает `RUNNING`, завершённый отказ — `FAIL`.
Очистка сначала сверяет созданные UID и полный namespaced inventory; соседний
объект, неизвестный CRD либо Secret блокирует удаление namespace. Сама команда
удаления имеет UID/resourceVersion preconditions и требует последующего readback
отсутствия namespace. Общее удаление workloads, образов или Redis не выполняется.

Публичная локальная проверка безопасности оснастки:
`make test-opencode-cluster-qualification`. Настоящий Docker-контур LiteLLM
остаётся в `make test-opencode-native`. Кластерный профиль проверяет длинную
историю, native compaction/export/import, managed tool identity, cache hints,
прерывание и реальные protocol adapters. Он не является доказательством
сквозного Kodex Session/RuntimeRevision/PVC/S3, workflow либо GitHub effects:
эти сценарии проходят отдельную установленную приёмку.


## Текущий допуск файлового каталога после отзыва capability

Установленная приёмка #2108 обнаружила различие между discovery и выдачей
содержимого: после отзыва `platform.artifact.manage` прежний frozen catalog
продолжал возвращать успешный пустой manifest. Проверка отдельных sources уже
исключала файлы; это не доказательство выдачи чужого содержимого. Однако пустой
успешный ответ скрывал отзыв и позволял модели продолжать уже запрещённый цикл.

Карта: команда владельца `REVOKE_CAPABILITY` через API агента изменяет текущую
capability с `If-Match` и idempotency receipt; следующий managed file tool
передаёт проверенный execution context в owner RPC. Общий owner read разрешает
lease/fence/generation, frozen catalog/purpose, root actor и текущего агента
до поиска или чтения. Для PROJECT/WORKSPACE_INPUT нужен текущий artifact grant;
для RUN_RESULT сохраняются отдельные серверные права координатора и exact
exception-manager node. Ни одно из них не открывает PROJECT. SKILL
по-прежнему использует текущую привязку skill и видимость её revision.
Идентификатор каталога и прошлый snapshot не назначают authority.

| Переход или путь | Проверяемая граница и результат |
| --- | --- |
| Create / claim | Новый immutable каталог фиксирует разрешённые purposes; текущий grant проверяется снова при чтении |
| Search / manifest, включая пустой результат | Отзыв даёт закрытый `NotFound` до выдачи страницы и успешного audit чтения |
| Metadata / preview / body | Общий допуск и прежний source eligibility проверяют exact pins; отсутствие содержимого не считается успешным чтением |
| Concurrent grant update | Shared lock текущего агента удерживается до завершения owner read; изменённая строка в Repeatable Read требует полного bounded retry после rollback |
| Renew / continuation / retry | Renew не продлевает grant; continuation/retry получает свежую revision, не переиспользует прежние полномочия |
| Complete / cancel / delete / lease expiry / dead-letter | Прежние terminal predicates и fence остаются обязательными; новый допуск не возобновляет execution и не создаёт effect |
| WAITING_OWNER / WAITING_HUMAN / CHANGES_REQUESTED | Решение gate не подменяется; отсутствие живого claimed lease закрывает чтение |
| Отказ чтения | Доменных событий изменения состояния нет; авторитетные пути — текущий agent grant, состояние run/lease и журнал инструментального вызова |

Запись неуспешного tool outcome остаётся учётом попытки, а не повторной выдачей
права на содержимое. Общие аналоги — пять file tools, отдельный body RPC и
RUN_RESULT координатора — проверяются вместе. Схема БД и внешний API не меняются.
Через Context7 проверены PostgreSQL18 `Repeatable Read`, `SELECT FOR SHARE`
и конфликт обновлённой строки: [изоляция](https://www.postgresql.org/docs/18/transaction-iso.html),
[блокировки](https://www.postgresql.org/docs/18/explicit-locking.html).

## Завершение после отзыва права на итоговый артефакт

Живая проверка #2108 обнаружила второй failure path: текущий file catalog после
отзыва закрывается, но автоматический `result.md` в завершении отклоняется ещё
при подготовке S3. Вместе с ним теряется подтверждение остановленного native
writer. Исправление ниже прошло последующую локальную и установленную
квалификацию; прежний FAIL остаётся в evidence. Источник требования — #2108
и GUIDE-DOC-006.

| Переход | Полномочия, состояние и результат |
| --- | --- |
| Grant/claim | Владелец явно выдаёт capability. Обычный claim закрепляет lease/fence/generation, RR и single-writer intent; grant не выводится из checkpoint |
| Revoke до staging | Проверенный runtime-controller передаёт прежний exact completion. Текущее право закрывает новые S3 writes. Наличие native metadata позволяет лишь передать исходный intent основной owner-транзакции |
| Revoke после staging | Owner-транзакция повторно проверяет текущего агента и actor. Уже подготовленные объекты не публикуются; после известного commit удаляются по точной версии прежним cleanup |
| Complete при отказе публикации | Exact lease, fence, generation и native checkpoint проверяются полностью. Owner атомарно сохраняет checkpoint/usage, завершает run как FAILED с безопасной причиной и без artifacts, закрывает leases/grants и штатный граф. Отказ не превращается в SUCCESS либо право загрузки |
| Replay | Прежний idempotency scope/intent digest возвращает тот же FAILED без повторных artifacts/events; изменённый intent отклоняется |
| Cancel/expiry/terminal | Прежний terminal verdict не меняется. Допустим только существующий exact stopped-writer fact без новых artifacts и без возобновления run |
| Continuation/retry | Новый owner transition, свежие права и RR; только подтверждённый совместимый checkpoint допускает native resume. Неподтверждённый writer остаётся BLOCKED, SQL reset и пустая сессия не используются |
| Неверная provenance/неизвестный COMMIT | Полный закрытый отказ; checkpoint не подтверждается по словам модели или состоянию Pod. Неизвестный commit не разрешает уничтожение потенциально принятых S3 versions |

Существующие completion RPC, авторизация workload, audit/idempotency и terminal
события сохраняют своих владельцев и cardinality. Отказ публикации не создаёт
`ARTIFACT_AVAILABLE`; сохранённый native checkpoint читается через прежний
защищённый session-storage path. Отдельный runtime, callback или permission не
добавляется. Workspace ACK/positive writer join остаются самостоятельными
обязательными предусловиями; один owner component test их физически не доказывает.

Локальная регрессия на production-коде до исправления: FAIL6.035с для обоих
моментов отзыва. После исправления целевой PostgreSQL-контур PASS31.889с:
AGENT до/после staging, позднее завершение после Cancel и WORKFLOW coordinator;
проверены отсутствие новых artifacts/events, точный replay, cleanup подготовленного
объекта, сохранённый checkpoint и continuation/RetryRun без возврата capability.
Также прошли прежние проверки completion receipt и неизвестного COMMIT ACK.
Это component evidence с synthetic checkpoint metadata, не положительный writer
join в установленном Pod. Последующая доставка и полный PostgreSQL-прогон
зафиксированы ниже отдельно от этой целевой проверки.

Полный прогон на `0abc4fd5b120cb17fdec1c50bfc607ea46ece384` завершился
FAIL709.832с. Он обнаружил несовместимость двух прежних проверок с новым
контрактом: read-only observer вызывал запрос с `FOR SHARE`, а проверка
readonly-output ожидала прежнего отказа всего completion. Исправленная оснастка
использует транзакцию, допускающую блокировку строк, без записи данных.
Отдельно сохраняется отказ completion без native checkpoint; затем проверяется
свежий отзыв чтения на ещё действующей аренде. Завершение с checkpoint должно
дать FAILED, закрыть writer/lease и сохранить checkpoint при нуле artifacts и
`ARTIFACT_AVAILABLE`. Новая регрессия включена в стандартный
`make test-control-plane-postgres`; прежний FAIL не заменяется целевым PASS,
полный повтор обязателен.

Целевые Go-тесты исправленной оснастки завершились PASS289.168с. Вся команда
получила exit127 после них: исполнитель изменил список suite в работающем
Bash-файле, нарушив чтение его оставшейся части. Это ошибка процедуры запуска,
не успешный итог публичной команды и не новый отказ production-кода. Полный
контур затем повторён на зафиксированных неизменяемых файлах.

## Установленная квалификация нового локального контура

Эта проверка относится к заново установленному разрешённому стенду с
синтетическими проектами. Старое состояние не импортировалось. Она не является
приёмкой прежнего корпоративного внедрения, DGX либо всех облачных адаптеров.
Приватные inventory, журналы команд, owner receipts и native exports остаются
в разрешённом локальном контуре; публичный документ содержит только результаты.

| Область | Проверенный результат и границы |
|---|---|
| Полный PostgreSQL | `make test-control-plane-postgres` на `318e93a67351573c974a2e89fc8e82d4b3d96f42`: PASS, основной пакет813.232с, заключительный read-only пакет2.437с. Прежний широкий FAIL сохранён отдельно |
| Доставка | Control-plane source `318e93a67351573c974a2e89fc8e82d4b3d96f42`, runner source `cc1920dbd13aefbf222a861139117806cbeee674`; два полных RoleImage собраны, допущены и опубликованы штатным pipeline. Фактические Pod imageID сверены с immutable pins |
| Отзыв права | Первое чтение manifest успешно; после owner revoke следующий вызов получает `TOOL_UNAVAILABLE`. Run завершается FAILED без итогового артефакта, native checkpoint сохраняется. Новый разрешённый turn продолжает ту же native session без tools; прежние сообщения сохранены точно |
| Настройка через UI | Chrome MCP: изменение pruning, сохранение черновика, серверная проверка, публикация и API readback новой revision. Отдельно обязательный NO_STORE отклонён без изменения опубликованной политики |
| Долгий бизнес-turn | Реальный OpenCode1.19.5 V1 и прямой OpenAI Responses, `gpt-5-mini-2025-08-07`:312.500236с,17 managed calls, включая16 последовательных страниц,5 штатных compactions,23 HTTP-запроса модели, нормальный SUCCEEDED |
| История и файл | Из native export восстановлены все246000 исходных байт синтетического файла, без повторённых offsets и с точными chunk/source SHA256. Сохранены34 native messages и5 summary; export584303байта |
| Продолжение после compaction | Новый процесс, тот же native ID/PVC, generation2;48.757271с, ноль tools, новый маркер бизнес-ввода дошёл до ответа. Все34 прежних сообщения глубоко равны началу нового export; добавлены только новый user и assistant |
| Параллельные проекты | Одновременно первый проект восстановил прежнюю рабочую сессию на новом RoleImage. После положительного join физически сверены43байта основного файла и25байт Stop-маркера, generation7 и прежний native ID. Отрицательная попытка другого проекта ранее закрыто отклонена |
| Workspace/S3 | Авторитетный ledger двух проверяемых сессий содержит9 успешных SNAPSHOT и7 RESTORE, каждый с первой attempt;9 format2 archive receipts. Восстановленные поколения подтверждены чтением точных байт файлов и native checkpoint. Metadata receipt не подменяет отдельный физический readback |
| Наблюдаемость |18 обычных model steps и5 summary steps раздельно в API и Chrome; все23 HTTP-запроса имеют TTFT. UI показывает действительную фазу сжатия, PARTIAL usage и неизвестную стоимость |

Это forced-threshold тест: отдельный Git-owned route задаёт номинальный context
24576 и output4096. Максимальный фактически учтённый обычный input составил26277
токенов: штатное сжатие использует наблюдённый предыдущий usage, а реальное окно
провайдера больше тестового порога. Результат доказывает срабатывание и продолжение,
но не жёсткое ограничение каждого запроса24576токенами или точность tokenizer
оценки. Полное HTTP body живого провайдера не сохранялось; измерение body остаётся
отдельным результатом синтетического native harness. Этот прогон не объявляется
многочасовой нагрузкой или доказательством постоянного RSS.

Обычные шаги:247467 input,7564 output,134272 provider-reported cached input.
Сжатие:28329 input,15041 output, cached input0. Cache-write0 сохраняется вместе
с PARTIAL, а не превращается в доказательство отсутствия записи. Маршрут
использует NO_HINTS; billing hit не доказывает физическую проектную изоляцию.
Продолжение отдельно использовало13709 input и524 output. Фактическая стоимость
неизвестна; отсутствие цены нельзя показывать как нулевой расход.

Установленный render и release lock закреплены на orchestration source
`652a0466ea726c5d925e011a6c3c964bd0ff19d7`, schema042 и индивидуальных source SHA
каждого образа. Полный `portable-release.sh --mode readback` прошёл с исходным
bootstrap completion receipt, без повторения миграций и bootstrap effects.
Повторный адресный apply прошёл:414 конфигурационных ресурсов и416 шагов с
закрытием/открытием API. Неопределённый acknowledgement одной CAS-записи
сопоставлен с прежними UID/seal и точным desired state без повторения записи.
Завершённые bootstrap Jobs, credentials, PVC и namespace lifecycle не повторялись.

Затем API, runtime-controller, control-plane и secret-broker остановлены с
положительным подтверждением и запущены в обратном порядке. Неопределённый
acknowledgement старта broker разрешён readback, доказавшим неприменение записи;
следующая attempt использовала свежий CAS. Проверены10 готовых Pod, точные
container/init imageID и нулевые restart counters. Повторный полный portable
readback после перезапуска — PASS. Первичная ошибка проверочного selector,
захватившего завершённый migration Job по общему label, исправлена проверкой
Deployment UID → ReplicaSet UID → Pod UID; исходный FAIL оснастки сохранён.

Дополнительный изолированный native harness на Kubernetes прошёл8 проверок
без SKIP:144 tools,36 compactions,256 messages, export804317байт и максимум
17738байт фактического model HTTP body. LiteLLM выполнил18 запросов с4 compactions
и12 effects; seeded response-cache read/write bypass подтверждён. Во время
207.368319с получены57 наблюдений cgroup: peak native710684672байта,
LiteLLM718848000байт, Redis19587072байта; OOM и restart отсутствуют. Это конечная
проверка ресурсов, не доказательство отсутствия утечки на многочасовой нагрузке.
Точный изолированный namespace удалён, отсутствие подтверждено readback.

После перезапуска PROJECT assistant продолжил прежнюю native session из
format3 S3-архива: SNAPSHOT, DELETE_PVC и RESTORE завершились с первой attempt.
Прежняя привязка на старую версию default environment сначала закрыто отклонила
turn; штатная owner-команда привязала актуальную опубликованную версию полного
RoleImage, после чего turn прошёл. Native generation2 физически сверена с owner
SHA256. Новая SYSTEM-сессия также ответила успешно и сохранила generation1.
После штатных15минут простоя SNAPSHOT и DELETE_PVC прошли с первой attempt;
физическое отсутствие старого PVC подтверждено до нового turn. RESTORE создал
PVC с другим UID, continuation завершился за37.486605с без tools. После полного
graceful shutdown физически сверены generation2/export189675байт и owner SHA256;
native ID не изменился, оба исходных сообщения глубоко равны началу четырёх
сообщений нового export. Пять фактических container/init imageID совпали с runner.
Ранняя SYSTEM-сессия этой же новой установки с DEAD_LETTER snapshot остаётся
ERROR: продолжение закрыто отклонено, пустой fallback и SQL reset не применялись.

GitHub CI и независимое review не выводятся из локальных или кластерных
результатов. PR остаётся draft до завершения обязательной приёмки и ручного
шлюза владельца.

## Отказ неполного model stream и матрица native recovery

Проверены точные upstream
[processor.ts](https://github.com/anomalyco/opencode/blob/810c0eba1a7348036f8bdf61e6632d0c36c6876c/packages/opencode/src/session/processor.ts),
[retry.ts](https://github.com/anomalyco/opencode/blob/810c0eba1a7348036f8bdf61e6632d0c36c6876c/packages/opencode/src/session/retry.ts)
и compaction.ts. Context7 `/anomalyco/opencode` вернул смешанные V1 config и
V2 spec; V2 гарантии не перенесены на установленный1.19.5. Источник проверки —
именно real-binary harness и version-pinned исходники.

`turnObserver` проверяет native `step-finish.reason`: только `stop`, `tool-calls`
и `length` допускают дальнейшую обработку. Пустое значение, `unknown`, `other`,
`error`, `content-filter` и неподтверждённое новое значение дают `ErrProtocol`.
Это не ограничение числа успешных шагов и не новый loop/retry механизм.

| Сценарий | Владелец и переход | Результат / authoritative read |
| --- | --- | --- |
| Валидный stop/tool-calls/length | Native loop сохраняет управление tools/compaction, owner lease не меняется | Прежние progress/measurements, бизнес-final по-прежнему требует ordinary stop |
| Неизвестный/неполный finish | Exact native session observer → Execute error → прежний runtime defer Abort/Stop | Положительный process-group join до official export; failed completion сохраняет только подтверждённый checkpoint, не выдаёт новых grants |
| Ошибка summary | Native error не становится final или SUCCESS | Предшествующие принятые tool outputs сохраняются в stopped export; owner audit/effect ledger остаются источником effects |
| Context overflow | Штатный upstream compactor/recovery, без собственного повторного промпта | Закрытый отказ при недоступном сжатии; нет автоматического provider fallback |
| Однократный429 | Retry принадлежит upstream и прежнему deadline | Успешное продолжение12 tools/3 compactions без повторения ordinal effect |
| Неверные counters | Отрицательные synthetic counters upstream нормализует в0 | Native measurement остаётся UNKNOWN; успешный текст не означает COMPLETE accounting или нулевой счёт |

`TestNativeFailureRecoveryBounds` запускает пять сценариев настоящим OpenCode:
ошибку summary, постоянный overflow, однократный rate limit, отрицательные counters
и обрезанный SSE. При ошибке summary проверяются4 сохранённых tool outputs;
неполный SSE после исправления остановлен после1–2 запросов, без final и tools.
Второй запрос может успеть начаться до доставки SSE; отсутствие такого in-flight
запроса не обещается.
Проверка consumer отдельно перебирает все допустимые и недопустимые причины.
Первичный результат получен локально; установленная квалификация приведена ниже.

Матрица включена в штатный `make test-opencode-native` и изолированный кластерный
runner. Бюджет полного локального native suite увеличен с300 до420с из-за пяти
новых real-process сценариев; внешний предел480с. Бюджеты бизнес-run не меняются.

Локальная квалификация исправления: целевая race-матрица PASS29.458с, полный
`make test-opencode-native` PASS274.867с с реальными OpenCode/LiteLLM/Redis и
synthetic upstream. Полный runner `go test -race ./...`, `go vet ./...`,
`go build ./...` и4 проверки кластерной оснастки PASS. Это локальные проверки,
отдельные от CI и установленной квалификации.

## Доставка исправления неполного SSE и повторное восстановление

Исполняемый source `187ec6b21803ae4d06ac1a268139c3d58bb9e88b` установлен
в разрешённом тестовом контуре. Default runner:
`sha256:5c22bc8d5ed1e798dd438faa9eb23c075fc67546d8fb8f6348b9e28d100a44e6`.
Оба полных RoleImage прошли build, provenance/SBOM, admission, promotion и
штатные owner bindings: `sha256:0a42aa496892c508d6b1612d50238e7c1d26a696dfb3835d70a53d538d04e862`
и `sha256:89a8931838908ab6f0e6a59bce4426d009e3ceb06b8020f0aba420897c222dac`.
Schema042/input10/ABI5 не менялись. Release lock содержит индивидуальный source
каждого компонента; это не заявление о пересборке остальных сервисов на187ec6b.

Полный readback нового lock и повторный адресный apply прошли:417 ресурсов,
419 шагов, исходный bootstrap receipt без повторного bootstrap. Изолированный
кластерный suite на новом runner прошёл9 тестов за250с без restart: настоящий
OpenCode и LiteLLM/Redis, synthetic upstream. Неполный SSE остановлен после
двух фактических запросов без tools/final. Долгий сценарий:144 tools,
36 compactions,256 messages,804133 export bytes и17736 maximum wire bytes.
Pruning:150 messages,78 markers,681395 export bytes. Все пять failure/recovery
сценариев выполнены; точный временный namespace удалён и отсутствие проверено.

После graceful restart платформы три business continuation завершились
`SUCCEEDED`. У AGENT два чтения файлов сохранили прежние SHA256 и не создали
записей; SYSTEM не вызывал tools. PROJECT выполнил одно разрешённое чтение
`get_configuration_catalog`: поставляемый core prompt v54 требует его в начале
новой задачи. Исходный smoke с требованием нуля tools остаётся `FAIL`; отдельная
проверка подтверждает сохранность истории и отсутствие записей/внешних effects.
Это не ослабление production validation и не повтор платного запуска ради PASS.

После положительного writer join физические checkpoints совпали с owner SHA:
AGENT generation8 сохранил все24 прежних messages среди28; SYSTEM generation3 —
все4 среди6; PROJECT generation3 — все5 среди8. Во всех случаях native ID
не изменился, исходные message values сравнивались полностью. Все15 фактических
container/init imageID трёх execution Pods соответствовали новым runner/RoleImage,
restarts отсутствовали. WORKFLOW, GitHub Human Gate и forced-threshold business
compaction относятся к ранее указанным source pins и целиком на187ec6b не
повторялись; новые proofs квалифицируют доставку и продолжение сессий.

Сам graceful restart завершился и10 платформенных Pods стали готовы с exact
images. Однако строгая проверка нуля startup restarts дала `FAIL`: два
`internal-rpc-authority-issuer` по одному разу завершились на этапе `POSTGRES`
до активации authority и затем восстановились. Безопасная диагностика не
содержит SQLSTATE или точной причины (`UNKNOWN`); причинность не установлена.
За последующие207с новых restart не наблюдалось. Исходные failure receipts
сохранены; Pod не заменялись ради нулевого счётчика. Это ограничение текущего
restart evidence, а не доказательство устранения причины.

Независимые product/security/architecture review и owner gate остаются впереди;
PR остаётся draft. Недоступные DGX/корпоративные профили и многочасовой soak не
объявляются проверенными. Grafana/Prometheus — обязательная доступная часть
приёмки, её отсутствие не является исключением внешнего профиля.
Цена live-вызовов остаётся UNKNOWN.

## Материализация AST на фактическом native model wire

`make test-opencode-native` сначала вызывает production `prompt.Materialize`
в control-plane через `TestNativeWireMaterializations`, затем передаёт созданные
synthetic fixtures настоящему OpenCode в `TestNativeMaterializedTemplatesOnWire`.
Собственного renderer в runner или оснастке нет. Скрипт создаёт приватный временный
каталог, запись fixture требует нового файла; каталог удаляется после проверки.
Кластерный `opencode-cluster-qualification.py plan` генерирует fixture тем же
тестом и закрепляет SHA256/байты в immutable ConfigMap плана. Native Pod получает
только read-only synthetic fixture; новые credentials, network grants и PVC
не требуются. Отсутствие fixture означает SKIP, который кластерный readback
не принимает за PASS.

Карта проверки: synthetic текущие зависимости → общий owner renderer →
неизменяемые `RunnerInput.Instructions`/digest → общий `DecodePromptService` →
V1 prompt.system → штатный OpenCode SDK → фактический HTTP body synthetic модели.
Четыре хода проверяют вложенный template, `with`, `printf`, изменённые `if/range`,
а также заново разрешённые равные значения. Между первым и вторым ходом выполнены
positive process join, official export/import в новый HOME и exact native resume.
Каждый HTTP request содержит текущие system bytes ровно один раз; прежние
отличающиеся инструкции отсутствуют в system, business inputs не дублируются.
Pinned повтор материализации воспроизводит прежние bytes/digest.

Целевая локальная race-проверка PASS14.713с: четыре фактических model requests,
wire16708/16823/16938/17047байт. Равный заново разрешённый prompt сохранил digest;
общий body вырос за счёт штатной истории, поэтому одинаковый полный HTTP body
не обещается. Проверка подтверждает стык renderer/consumer/SDK и не подменяет
отдельные owner authorization, Preview API и live cluster business проверки.
Production binaries этой проверкой не изменены; установленный runner source187ec6b
сохраняется до изменения его исполняемого кода.

## Ограниченный мониторинг отдельной установки

Канонический `infra/management-surfaces/bootstrap.sh` принимает профиль
`--monitoring-scope kodex` вместе с `--management-surfaces control-center-grafana`,
точными `--kubeconfig`, `--context` и ожидаемыми UID `kube-system`, `observability`,
`kodex-system`. Проверка UID предшествует изменениям. Существующие общие CRD
только читаются; chart не обновляет их. Preflight может сохранить полный render
через `--monitoring-render-file` в новый файл0600 внутри принадлежащего оператору
каталога0700. Readback не применяет namespace manifests.

Путь конфигурации: owner installer flags → закреплённый chart88.5.4 и OCI lock →
типизированные values → проверенный post-render → Helm release → operator только
в `observability` → один ServiceMonitor control-plane → Prometheus → Grafana
через прежний OAuth2 group gate. Chart/render/config hashes и resource inventory
сохраняются до apply; повторный apply сохраняет тот же профиль. Native runtime,
модельные credentials и checkpoint lifecycle мониторинг не меняет.

В этом профиле отсутствуют node-exporter, host mounts, kubelet discovery,
общие cluster rules и сбор чужих workloads. Оператор имеет write authority
только в собственном `observability`; его единственная общая роль читает
namespace metadata и запрашиваемый StorageClass. Prometheus читает discovery
только в двух указанных namespace. Grafana sidecar читает только ConfigMaps
этих namespace, без Secrets. NetworkPolicy разрешает exact API Service/endpoints,
DNS и выбранные Pod selectors; широкого internet egress нет. Образы всех
исполняемых компонентов и config reloader закреплены OCI digests.

`make test-management-surfaces` проверяет настоящий render закреплённого chart,
RBAC, соответствие сетевого selector Pod labels, отказ при расширении scope,
mutable image и hostNetwork. Для Helm4 используется штатный `postrenderer/v1`
subprocess plugin во временном каталоге; host plugin/config не изменяется.
Проверены Context7 `/helm/helm`, `/prometheus-operator/prometheus-operator`,
[manifest Helm4.3.0](https://github.com/helm/helm/blob/v4.3.0/pkg/postrenderer/testdata/plugins/postrenderer-v1/plugin.yaml)
и values/templates точного chart88.5.4. Локальный render не доказывает успешный
live scrape, readiness или доступность dashboard: они проверяются отдельно.

Установленная проверка профиля на source `d48b78386b51ac25324e4eefec31aa1c42b4d15b`:
`make test-management-surfaces` PASS, включая шесть проверок scoped render;
серверная dry-run41ресурса PASS, конфликтующих объектов нет. Первоначальный
apply, повторный apply и канонический readback PASS. Три control-plane endpoints
имеют `up=1`, других scrape targets нет. Восемь положительных/отрицательных
проверок RBAC PASS; десять фактических container/init imageID соответствуют
закреплённым manifest digests, включая Linux amd64 child manifests.
Общие десять CRD сохранили UID/spec, Control Center proxy сохранил UID/spec/generation.

После адресной graceful замены Grafana/Prometheus Pods новые UID готовы с прежними
PVC UID; исторический TSDB query возвращает прежние значения. Chrome прошёл
существующий SSO gate, Grafana13.2.0 открыла штатный dashboard control-plane,
datasource proxy действительно прочитал Prometheus. Неавторизованный запрос
получил302. Это не тест запрета каждой возможной непривилегированной группы.

Дополнительный ограниченный business turn на установленном runner187ec6b
завершился SUCCEEDED за143.103814с: manifest и четыре чтения, ноль записей/внешних
effects, две настоящие native compactions. Шесть NORMAL и два COMPACTION HTTP
измерения совпали с приростом counters; обе фазы показаны в Grafana для tokens,
TTFT и duration. Все36 прежних message values сохранились среди49; native ID
прежний, checkpoint generation3 подтверждён physical/owner hash после writer join.
Usage136263input/9349output/58112cached/5056reasoning, PARTIAL; стоимость UNKNOWN.
Cache-write0 не доказывает NO_STORE. Это тест пониженного порога24576,
не многочасовая нагрузка и не новый claim о hard context cap.

У обоих OAuth2 Grafana Pods при первом старте произошло по два restart:
`connection refused` во время OIDC discovery. Они восстановились; последующее
наблюдение не обнаружило новых restart. Это сохранённое ограничение startup
evidence, а не нулевой счётчик либо установленная причина временной недоступности.
Прежние ограничения authority-issuer restart, независимого review и внешних
provider/hardware профилей сохраняются.

## Отказы хранения настоящего native checkpoint

`TestNativeCheckpointStorageFailures` включён в канонический native package и
кластерный набор. Отдельный дочерний тест запускает закреплённый OpenCode,
сохраняет synthetic user message через V1 `NoReply` и после positive join
получает настоящий официальный export около33КБ. Модель не вызывается.

Только этот дочерний процесс временно получает soft `RLIMIT_FSIZE=4096`;
hard limit и лимиты родителя/хоста не меняются. Официальный export при отказе
записи не выдаёт checkpoint metadata и не оставляет частичный файл. Исходный
sealed export остаётся byte-for-byte прежним, повторный export после возврата
лимита имеет прежний SHA. Отсутствующий parent directory и занятый destination
также закрыто отклоняются без перезаписи подтверждённых bytes.

Пять invalid restore — отсутствующий файл, обрезанный JSON, чужой nativeID,
неподдержанная версия и неверный digest — не запускают import и не создают новую
пустую native БД. Корректный official import после отказов восстанавливает все
исходные message values; повторный import в уже инициализированный HOME
отклоняется. Это проверка ошибки ограниченного размера файла и unavailable path,
а не заполнение shared filesystem до ENOSPC или имитация полного диска кластера.

Целевая локальная race-проверка PASS15.217с с настоящим бинарником и0modelrequests.
Первый прогон FAIL из-за неверного fixture: удалялся последний перевод строки,
поэтому JSON оставался корректным. Fixture теперь удаляет закрывающий JSON token;
production decoder не ослаблялся.

Полный повторный `make test-opencode-native` на source
`e10a0f7ebec3bf3a1f6373d794e0e626602fd7a3` завершился PASS311.179с,
без SKIP, с настоящими OpenCode/LiteLLM/Redis и synthetic upstream.
Канонический кластерный plan/apply/readback на том же source завершил все11
native сценариев PASS за291.209с; exact imageID сверены, restart0.
Новый storage-сценарий занял15.33с в кластере и восстановил исходные message
values после всех отказов. Это isolated adapter qualification в отдельном
namespace, не повтор business E2E. Production binary и RoleImage не менялись.

## WORKFLOW на установленном runner187ec6b

Один дополнительный ограниченный smoke прежнего опубликованного процесса
завершился SUCCEEDED за365.827с: координатор, исполнитель, рецензент, две
делегации и десять CLEAN artifacts с проверенными digest. Рецензент прочитал
два артефакта исполнителя через managed tools. Выполнены ровно две записи —
по одной координатором и исполнителем; внешних effects нет. Пять execution Pods
подтвердили25 container/init imageID текущих runner/полного RoleImage,
restart0; три сессии используют разные PVC и native ID.

Строгая проверка «все tools SUCCEEDED» дала **FAIL**: рецензент после чтения
артефактов дополнительно вызвал `read_workspace_file` с абсолютным путём
`/workspace/work/workflow-2108.txt` и получил закрытый generic отказ. Один отказ
сохранён и в native export; точная более узкая причина не установлена.
Повторного вызова или записи рецензентом не было. Успешный terminal business
status не превращает этот FAIL в PASS; отдельные проверки графа, артефактов,
образов контейнеров и сохранности состояния прошли. Вся дополнительная
проверка отмечена PARTIAL, платного повтора ради чистого результата не было.

После positive writer join физически прочитаны все три официальных checkpoint:
generation3/1/1,226774/44887/120608байт, SHA совпали с owner metadata.
Файлы координатора32байта и исполнителя29байт имеют ожидаемые hashes; исходное
наблюдение до освобождения writer закрыто отказало и сохранено отдельно.
Usage200674input/10898output/115328cached/4416reasoning, PARTIAL; стоимостьUNKNOWN.
Бюджет smoke540с,30tool calls и350000observed tokens не исчерпан.
Это проверка делегирования внутри платформы, не независимое review данного PR
и не owner approve. GitHub test objects и прежний Human Gate не изменялись.

## Настоящий LiteLLM для Responses и Messages

Прежний `TestNativeBundledProtocolAdapters` проверял bundled SDK и transport hook
через синтетический HTTP endpoint, в том числе для route kind LITELLM. Он не
доказывал поведение настоящего proxy для Responses/Messages. Прежний реальный
LiteLLM/Redis сценарий покрывал Chat Completions. Эти области доказательств
не взаимозаменяемы.

`TestNativeLiteLLMRedisBypass` теперь дополнительно запускает настоящий OpenCode
с bundled OpenAI/Anthropic SDK через тот же изолированный LiteLLM1.104.2 и Redis.
Aliases разрешаются в точные синтетические upstream model IDs; Responses и
Messages сохраняют свой протокол. Для каждого API сначала доказывается работа
response cache, затем обход уже заполненного кеша и отсутствие записи обходного
ответа по фактическому счётчику upstream requests. HTTP200 сам по себе недостаточен.

В upstream проверяются `prompt_cache_key` и автоматический `cache_control`;
proxy-only `cache` и `disable_fallbacks` туда не попадают. Дополнительные probes
на основе захваченного native request удаляют hints и доказывают отсутствие их
повторной инъекции proxy. Эти probes не выдаются за отдельный native NO_HINTS
turn: штатный SDK для этого режима проверяется соседней adapter suite.

Синтетический primary затем возвращает500. Контрольный запрос с разрешённым
fallback действительно достигает настроенного запасного маршрута. Точные
controls исходного native request закрыто запрещают такой переход: ответ —
ошибка, счётчик запасного маршрута не меняется. Все upstream локальны и
синтетические; real provider credentials, чужой proxy и общий Redis не используются.

Точка входа остаётся `make test-opencode-native` с закреплённым
`KODEX_TEST_OPENCODE_BINARY` и `KODEX_TEST_LITELLM_REDIS=1`. Кластерная точка
`tools/dev/opencode-cluster-qualification.py` включает расширение без отдельного
runtime режима. Бюджеты, ownership cleanup и private Unix transport сохраняются.
Квалификация не доказывает физическую изоляцию KV, облачный billing или NO_STORE
upstream inference cache. Новые production adapters и второй LLM gateway
не добавляются.


## Диагностика initial PostgreSQL authority при повторной установке

Повторный restart выявил два кратковременных terminal issuer container с
`stage=POSTGRES error_class=UNKNOWN`. Все приложения затем достигли Ready;
строгая проверка отсутствия restart осталась FAIL. Старый журнал не содержит
исходной причины, поэтому сетевой отказ, credential и SQLSTATE по нему не
восстанавливаются. Это не доказательство дефекта native OpenCode.

Исправление сохраняет typed cause на пути private DSN → pgx parse → pool →
Ping → `AfterConnect`/точный `SET ROLE` → identity readback. Внешний issuer/
verifier CLI добавляет только `postgres_step` и `postgres_cause` из закрытых
множеств; старые publisher callers получают фиксированный безопасный `Error()`.
Общие классификаторы PostgreSQL/TLS/network берутся из `observability/errorclass`.
Ошибки `securefile` остаются обезличенными. Нет нового RPC, owner command,
события, retry loop, миграции или изменения credentials.

| Переход | Полномочия и результат | Read path / consumers |
| --- | --- | --- |
| Запуск issuer/verifier | Прежний workload config и exact LOGIN/TLS; startup deadline принадлежит Run | Kubernetes container metadata и закрытый CLI diagnostic |
| Parse/file rejection | Нет подключения, worker или выдачи proof | READ_DSN/PARSE_DSN; raw DSN и пути не выводятся |
| Ping/SET ROLE rejection | Pool закрывается; listeners/workers не запускаются, права не расширяются | PING_POOL; исходные SQLSTATE/network/TLS типы доступны локально |
| Успешный ping | Прежний pool передаётся Run; capability проверяется перед acquire | Прежние readiness/write-path проверки |
| Cancel/deadline | Прежний bounded context; ошибка не превращается в success/retry | Отдельный context_state и безопасный класс причины |
| Stop/terminal/restart | Прежние join/close и Kubernetes restart policy | Нового domain event нет; история прежних FAIL сохраняется |

Локально выполнены настоящий pgx Ping на закрытом loopback порту, malformed
private DSN, sentinel/unprintable cause проверки, весь authority `go test -race`,
`go vet`, `go build`. `make test-internal-rpc-authority-postgres` прошёл на
disposable PostgreSQL18.3: миграция/bootstrap, concurrency и новый настоящий
запрет issuer LOGIN принять publisher role (`42501`), затем успешный issuer
SET ROLE/readback. Это подтверждает диагностику и сохранение запрета, но ещё
не определяет причину прошлых двух live restart и не доказывает её устранение.

Доставка authority использует отдельный существующий recipe из `images.json`
через `build-stable-local.sh --component internal-rpc-authority`. Закрытый
publication consumer проверяет исходный archive и точные `65532:65532`/
`internal-rpc-authority-verifier` из Dockerfile, затем штатные plan/apply/readback
с promotion identity. Это не означает выдачу платформенным сотрудникам
registry-admin и не меняет policy/signers. Смена sidecar image сохраняет
UID/seal preconditions и не повторяет исторические bootstrap Jobs.


## Ограниченное ожидание initial PostgreSQL connectivity authority

Новый immutable diagnostic candidate действительно наблюдал
`postgres_step=PING_POOL postgres_cause=connection_refused` при старте issuer;
после Kubernetes restart Pod стал Ready. Это доказательство нового наблюдения,
не восстановление отсутствующей причины старых журналов UNKNOWN.

Предикат authority теперь допускает следующий initial ping только для
типизированного connection refusal. Общий механизм вынесен из прежнего
control-plane startup в `serviceruntime.WaitStartupProbe`; оба consumer
используют его, не меняя TLS/LOGIN/capability или SQL. Приоритетные
PostgreSQL/TLS/parse отказы, DNS/reset/timeout/неизвестный текст терминальны.

| Переход | Результат / эффект / авторитетное чтение |
| --- | --- |
| Create pool / initial claim readiness | Exact config и прежний startup context; нет business claim либо нового grant |
| Refused → success | Тот же pool, ping≤10секунд, пауза1секунда; затем прежний Run запускает workers |
| Refused → permanent rejection | Pool закрыт, отказ не скрывается прежним transient; workers не стартуют |
| Cancel/deadline до, внутри или после ping | Успех не принимается после отмены, pool закрыт; первичная причина и budget отдельно |
| Retry без исходного deadline | Запрещён; следующий ping не запускается |
| Business terminal/delete/retry/lease/dead-letter | Переходы домена не изменяются: helper применяется только до startup barrier |
| Restart/readback | Только Kubernetes metadata и закрытый diagnostic; нового domain event нет |

Схема, runtime ABI, session checkpoints и owner approvals не меняются.
Rollback — прежние immutable images, без goose down и удаления новых данных.
Проверка нормального нового запуска не является многочасовой гарантией сети.

## Managed checkout и завершение отчётов

В managed-only workspace файловые инструменты создают отчёт от trusted role,
а не provider UID. После положительного завершения provider и остановки executor
runner собирает эти файлы с проверкой точного владельца, группы, mode, единственной
ссылки, no-follow и квот. Provider publication для прежнего немодифицированного
профиля остаётся отдельным строгим путём. Служебный workspace result сохраняет
собственное происхождение и проверяется отдельно от пользовательского отчёта.
Ошибки артефактов не меняют успешность внешнего эффекта и не разрешают его повтор.

Checkout сохраняет проверку свежих grants до и после чтения и SHA-pinned
commit/tree/file projections до атомарной локальной публикации. Закрытые
`checkout_stage` и `checkout_code` различают `REMOTE`, `STAGING`, `INSTALL`,
`OWNER_AFTER` и `UNKNOWN`; структурированный лог использует общий runtime logger.
Путь, provider payload и OS error в диагностике не публикуются. Отказ после
неизвестного исхода не становится автоматическим retry.

Локальные unit/race/vet и offline контейнерные проверки доказывают только
синтетические сценарии; установленный checkout и полный workflow требуют
отдельной проверки immutable кандидата. Диагностика сама по себе не доказывает
исправление причины отказа checkout.


## Native recovery и cache policy после compaction: дополнительная квалификация

Дополнение к ранее пройденной long-history/pruning матрице проверяет недостающие
переходы на точном OpenCode1.19.5 с SHA256
`7df4e4136301f16589b0f30bf91a61380fca5f8ef22dd36570f5ebe1d4ec802c`.
History, compaction, pruning и import остаются штатными механизмами upstream.
Исходные старые сессии после owner reset не восстанавливаются.

| Сценарий | Проверяемая граница |
| --- | --- |
| Ошибка summary → stop/join → official export/import → новый ход | Четыре принятых managed outputs сохраняют native partID и точные bytes; продолжение завершает всего12 steps, без повторов; первый recovery request получает retained outputs и свежие инструкции |
| Принятый effect с потерянным ответом → cancel/Abort/join → import → read-only ход | После owner reconciliation и отзыва tool authority остаётся ровно один принятый synthetic effect; новый процесс не повторяет его и сохраняет новый business input ровно один раз |
| Responses и Messages через настоящий LiteLLM1.104.2/Redis | Второй business turn и третий после переноса checkpoint в пустой HOME проходят native auto-compaction; все три исходных input сохранены по одному разу |
| Requested → effective → observed controls | Synthetic OPTIMIZE qualification привязана к точному model/API/route digest; изменённый route даёт optional NONE/UNKNOWN либо required rejection; каждый NORMAL/COMPACTION request сохраняет effective API-specific hint и proxy bypass/fallback fence |
| Transport authority → durable history | Cache namespace отсутствует в official export; свежие plugin/revision устанавливаются вне imported native transcript |

Реальный proxy проверяет cache read/write bypass на заполненном disposable Redis,
прохождение Responses key и Messages ephemeral marker после alias resolution,
а также прежний запрет fallback. Synthetic OBSERVED attestation в тесте нужна
для проверки resolver/consumer boundary; она не квалифицирует внешний provider.
`PhysicalIsolation=NOT_PROVEN` остаётся неизменным. NO_STORE, billing, реальный
cache hit и hosted GLM/LiteLLM capability из этих тестов не следуют.

Для LiteLLM fixture rootless Docker использует UID0, отображаемый в host UID
владельца daemon. Для обычного daemon остаётся host UID/GID. Это сохраняет private0600,
cap-drop ALL, no-new-privileges, read-only root LiteLLM и internal network; chmod для
посторонних не применяется. Неизвестный rootful userns-remap явно отклоняется.

Целевой локальный запуск (не повторяет неизменённую полную историческую матрицу):

```sh
GOTOOLCHAIN=go1.26.10 GOWORK=off GOMAXPROCS=2 \
KODEX_TEST_OPENCODE_BINARY=/absolute/private/path/opencode \
KODEX_TEST_LITELLM_REDIS=1 \
go -C services/jobs/agent-runner test -race -v ./internal/opencode \
  -run '^TestNative(BundledProtocolAdapters|AbortClosesInterruptedToolBeforeExport|FailedSummaryCheckpointResumesWithoutReplayingTools|LiteLLMRedisBypass)$' \
  -count=1 -timeout=180s
```

Локальный целевой прогон с настоящим pinned binary и pinned LiteLLM/Redis
прошёл с `-race`:4 верхнеуровневых теста,10 подтестов,0 SKIP,55.470секунды.
Отдельно прошли `go vet ./internal/opencode`, `go build ./internal/opencode`
и `git diff --check`. Failed-summary recovery:4→12 effects,3 compactions,
12 retained outputs, maximum wire31130bytes. Для обоих proxy APIs:
23 upstream calls,2 compactions во втором ходе и2 после восстановления.
Это локальное evidence; live actual-route сценарий ниже остаётся NOT RUN.

### Подготовленный live сценарий: только синтетические локальные effects

Статус этого сценария — NOT RUN до отдельного owner-controlled запуска после
immutable delivery. Исполнитель — штатный OpenCode через actual GLM/LiteLLM route
установки. Owner сначала сверяет installed revision, effective context policy,
requested/effective cache projection и exact route qualification; изменение route
не наследует прежнюю capability. Public evidence содержит только generic counts,
status и digest, без endpoint, namespace, prompt bodies или account identifiers.

1. В новом synthetic workspace создать один run с native session и восемью
   последовательными managed file create/read steps. Файлы содержат только
   детерминированные synthetic numbered blocks и контрольные суммы; сеть,
   integration WRITE, commit/push и внешние issue/page/MR не запрашиваются.
   Размер блока выбирается по effective context budget так, чтобы штатный
   compactor сработал до последнего шага, а запрос оставался внутри admitted limit.
2. Ограничить сценарий одним run, тремя business turns, максимум24 managed calls,
   120000 input tokens,6000 output tokens и шестью минутами. Достижение бюджета
   завершает проверку как INCOMPLETE; compaction не имитируется и лимит provider
   ради неё не превышается. До запуска owner сверяет денежный лимит actual route.
3. Во втором ходе той же session прочитать уже созданные synthetic files и
   вернуть их контрольные суммы с новым текущим instruction marker. Readback
   проверяет same native session, новый input ровно один раз, минимум одну native
   compaction, отсутствие повторных create effects и положительный writer join.
4. После штатной остановки и durable checkpoint выполнить третий read-only ход
   новым процессом через official import. Сравнить исходные files/checksums и
   retained native message identities. Отдельная synthetic cancellation должна
   закончиться Abort/join; продолжение допускается после owner reconciliation,
   без повторного выполнения принятого effect.
5. Сохранить только bounded measurements: NORMAL/COMPACTION counts, token usage,
   TTFT, duration, checkpoint digest/size и requested/effective/observed cache
   status. Отсутствие provider-level evidence означает UNKNOWN, даже при HTTP200.
   Проверки NO_HINTS и optional OPTIMIZE — отдельные owner-owned policy revisions;
   отсутствие qualified mechanism не считается доказательством cache isolation.

Это конечный бюджетный сценарий восстановления, а не доказательство многочасовой
стабильности или отсутствия роста RSS. Для такой приёмки нужен отдельный длительный
прогон установленного immutable кандидата и наблюдение ресурсов.


## Остановка до первого BIND

Резервирование workspace и native writer intent предшествует запуску Pod.
Если cold image pull переживает срок начального credential, первый initializer
может завершиться до BIND. Прежний stopped-writer путь требует ACK, поэтому
самостоятельно освободить `WRITER_PENDING` и `INITIALIZING` он не может.
Увеличение TTL либо prefetch не являются восстановлением уже закрытой attempt.

Контракт `STOPPED_BEFORE_BIND` — отдельная фаза существующего
`RuntimeWorkService.ObserveWorkspace`. Actor/tenant выводятся из прежнего
проверенного workload context; input содержит только locator, старый fence и
immutable execution pins. Controller читает retained deleting Pod с exact UID,
закреплённый Pod spec и исходный Node UID, созданный до Pod и всё ещё Ready.
Требуются terminal `Failed`, полный статус каждого контейнера, restartCount=0,
отсутствие прошлых запусков и любых начавшихся последующих init/main containers.
Допустимы только все Waiting либо единожды неуспешно завершившийся первый
`runtime-bind-workspace` initializer с точным image digest. `NodeLost`, unknown,
замена Pod/Node/PVC, изменённые command/env/hooks/mounts и другой активный PVC
consumer закрыто отклоняются. Перечитываются Pod, Node и sealed PVC.

Первый initializer выполняет `VerifyPreparedVolume`, затем owner BIND и только
после ACK вызывает `EnsureSharedWorkspaceDirectory`/`PrepareBoundGeneration`.
Поэтому отказ до ACK не пишет PVC. Последующий initializer и main containers
не могут начать работу по проверенному порядку init. Закрытый owner lease
запрещает и запоздалый BIND старого kubelet после принятия stopped fact.

Owner разрешает recovery только exact закрытой lease и терминального origin,
при `WRITER_PENDING`, отсутствии ACK/join/destructive task и отсутствии nonREAD
invocation/bundle publication этого origin. В одной транзакции сохраняются
immutable receipt, retirement native intent и возврат workspace в прежнее
`EMPTY` либо `RESTORED`. Для `INITIALIZING` удаляется исключительно начальная
пустая строка без native identity/checkpoint/content/archive. Для `LIVE`
очищаются только старые writer refs: весь проверенный checkpoint, identity,
content generation и архивные pins сохраняются. Files/PVC не удаляются.
Receipt не является ACK, join, native checkpoint либо новым execution grant.

Сохраняется прежняя граница retention: project purge удерживает workspace в
`EMPTY`, пока отдельный storage-owner lifecycle не достигнет `PURGED`.
Начальный no-BIND recovery сам по себе не обещает физического удаления такого
workspace и не создаёт разрешения на DELETE PVC. Успешный последующий writer,
checkpoint и штатное архивирование проверяются отдельно; расширение удаления
не входит в этот recovery.

| Сценарий | Допуск и переход | Событие / чтение / consumer |
|---|---|---|
| Claim первой attempt | Прежний owner назначает immutable RR/lease, `WRITER_PENDING` и пустой native intent | Существующий claim response и retained ticket |
| Отказ до BIND, lease ещё активна | Никакого retirement; controller сначала проходит обычный terminal/cancel lifecycle | Существующий terminal event и owner readback |
| Положительный stopped witness, lease закрыта | Exact old tuple без ACK/join/effects; атомарный receipt и снятие только прежнего intent | Существующий audit; immutable ObserveWorkspace receipt |
| Отказ resume до BIND | `RESTORED` и прежний verified native checkpoint сохраняются | Workspace/native readback; следующая owner claim читает тот же checkpoint |
| ACK уже существует, main не запускался | Новый путь запрещён; прежние positive join/release/checkpoint обязательны | Прежний quiescence consumer и archive lifecycle |
| ACK/main/effect/UNKNOWN_OUTCOME обнаружены | Пустая сессия не создаётся; неизвестная работа не повторяется | Прежние effect receipts и native pending-effects eligibility |
| Потерян ответ owner | Тот же запрос возвращает прежние bytes; пустой `unbound_stop` читает только существующий receipt | Durable lease-scoped read/rejoin без новой authority |
| Owner commit перед удалением finalizer | Controller заново сверяет exact физический proof и снимает только старый finalizer | Retained Pod; повтор следующего poll безопасен |
| Pod уже отсутствует | Без ранее сохранённого receipt — unknown; со receipt разрешён cleanup только private dependencies старой attempt | Immutable receipt; PVC и новые attempts не затрагиваются |
| Явный новый ход / retry | Прежняя owner-команда: AddSessionTurn сотрудника либо LaunchRun того же workflow; fresh RR/lease/fence | Существующие run events/claim; старый terminal verdict неизменен |
| Replay старого receipt после нового claim | Только исторический fact; новый writer intent не меняется | Immutable receipt с current_tuple=false |
| Cancel, deadline, revoke, delete, dead-letter | Старые authority/grant guards сохраняются; storage fact не возобновляет run | Существующий terminal/retention/purge lifecycle |
| WAITING_OWNER / CHANGES_REQUESTED | Сами не разрешают BIND, retry или новое выполнение | Существующий owner gate и workflow read path |
| Недоступен Node/API/PVC, incomplete status, source drift | Fail closed; retained ресурсы и workspace/history сохраняются | Следующий bounded controller poll, без выдуманного stop |

Forward migration `20261113000100_workspace_unbound_stop.sql` создаёт immutable
lease-scoped receipts с ограниченными SELECT/INSERT runtime grants, сохраняет
predecessor guards и расширяет только точный no-BIND retirement predicate.
Project purge graph получает ровно одну таблицу и две внутренние FK-грани;
FK остаются deferrable, удаление receipt возможно лишь для exact row key
авторизованного project purge. Archive ABI5 guard не меняется.

Доставка использует профиль `workspace-unbound-stop` существующего immutable
migration CLI: drain/точный predecessor042 → migration043 → read-only
postcondition → новый CP и controller с тем же Proto/runtimecontract → resume.
Readiness нового CP требует таблицу и trigger043. Частичная доставка не
квалифицирована; отдельная доставка CP без043 не содержит это исправление.
Никакие credentials, lease сроки, runtime ABI или runner image этим unit не
расширяются.

Локальная квалификация использует disposable PostgreSQL, настоящие owner
commands и synthetic Kubernetes API fixtures. Проверены initial retirement,
active checkpoint/restore preservation для сотрудника и workflow, late BIND,
receipt replay после нового writer, predecessor drift, upgrade/repeat и fresh
install; старые terminal/native/purge/schema counterfactual проверки сохранены.
Команды: `scripts/tests/control-plane-postgres-test.sh
--workspace-unbound-stop-upgrade` и отдельный
`--workspace-unbound-stop-fresh-install`. Это не доказательство реального cold
pull, kubelet ImageID/status semantics, PVC/S3 либо доставки на кластер:
живой сценарий и точный readback остаются отдельной приёмкой после review.
Kubernetes lifecycle и init semantics сверены через Context7 с официальной
документацией [Pod lifecycle](https://kubernetes.io/docs/concepts/workloads/pods/pod-lifecycle/).

## Уменьшение окна контекста для отдельной роли (#2108)

В опубликованном ConfigOverlay разрешено необязательное целое поле:

```toml
[context]
window_tokens = 16384
```

Отсутствие поля наследует окно выбранной модели. Значение должно быть строго
больше `maximumOutputTokens` и не больше `contextWindowTokens` каталога и
платформенного предела 2000000. Отрицательные, нулевые, дробные, переполненные,
неизвестные поля и увеличение каталожного окна отклоняются. Пустое поле формы
явно возвращает наследование; неверное число не превращается в наследование.
Owner schema сообщает границы выбранной модели, форма показывает запрошенное
значение и ожидаемое действующее окно после проверки и публикации. Safe preview
содержит requested `[context]` и effective/catalog/output `[Kodex.Context]`.

Единственный resolver runtimecontract используется проверкой владельца,
preview, проверкой runtime input и материализацией native config. Меняется только
`model.limit.context`; исходный ModelProvider, каталог, route/configuration digest,
provider account и cache authority не меняются. Это предпочтение native движка,
а не новый hard cap запросов или дополнительный summarizer. OpenCode1.19.5 сам
проверяет последнее assistant usage относительно `context - output`, когда
`limit.input` отсутствует. Сумма usage нескольких turns не доказывает достижение
порога. При каталоге32768/output2048 явное окно16384 снижает этот порог до14336.

| Переход | Проверка и сохранение |
| --- | --- |
| Draft / validate | Авторизованный actor и OCC агента; тип/пределы из owner schema, затем поддержка выбранного образа; неподдержанный образ даёт `CONTEXT_WINDOW_IMAGE_UNSUPPORTED`, публикация не меняется |
| Publish / rollback / смена model config | Повторная проверка модели и выбранного образа в owner transaction; rollback создаёт новую публикацию, прежняя история неизменна |
| Смена environment binding | Явный budget требует поддержки нового точного image; отказ откатывает binding и agent version |
| Launch / session / attachment | Текущие опубликованные overlay и environment/image сверяются до исполнения; права и grants не расширяются |
| Claim / warm | Повторно проверяется точный image artifact/digest кандидата, а не latest recipe либо версия OpenCode |
| Turn / continuation | Следующая immutable RuntimeRevision фиксирует точный опубликованный overlay и image pins; native checkpoint/workspace сохраняются по прежнему lifecycle |
| Exact retry | Прежние overlay bytes/digest и RR transport binding сохраняются; изменение budget меняет RR digest и не проходит под старой binding |
| Cancel / terminal | Никакого нового resume, grant, tool effect или очистки workspace; прежние terminal/unknown-effect ограничения сохраняются |

Явное поле доступно только новым полным RoleImages с проверенным feature proof
`inputFeatures: ["context.window_tokens"]` на **каждой** допущенной платформе.
Это поддержка материализатора Kodex, не capability размещённой модели.
Отсутствующее/старое evidence и platform-owned bootstrap дают unsupported,
даже если bootstrap снабдить синтаксически корректным inventory. Overlay без поля
сохраняет прежнее поведение и не требует нового inventory. Версия ABI5/v10,
OpenCode version, recipe, label, prompt или дата сборки не доказывают поддержку.

Feature испускает только настоящий trusted runner в `image-tool-inventory`.
Build wrapper копирует trusted runner после owner install и запускает его с
readonly final rootfs/no-network; затем копирует только canonical manifest.
Admission проверяет trusted base, native SLSA/platform subject, manifest hash и
image/provenance/spec/build/runtime/platform pins. Owner строго декодирует
inventory и повторно сверяет raw SHA и artifact bindings. Новое optional поле
включено в canonical manifest/digest и существующий signed admission evidence;
отсутствие поля сохраняет прежние canonical bytes. DDL и ABI bump не нужны.

Поставка требует decoder-first или согласованного cutover: control-plane,
control-api-gateway, runtime-controller, PWA, новый agent-runner/trusted role base
и новые admission-tools (`image-tool-inventory-validator` и
`image-admission-bridge` из role-image-builder). Тот же shared decoder входит в
owner role-image service и CLI validator; builder/controller и external admission
image собираются из одного source. Старый strict decoder отвергает manifest с
новым полем. После сохранения такого inventory откат только одного CP/admission
binary небезопасен даже при снятом budget: hydration исторического artifact всё
равно читает inventory. Сначала обновить consumers, затем emitting trusted base и
собрать/допустить полный RoleImage; bootstrap остаётся в режиме наследования.

Локальная проверка закреплённого native1.19.5 использует synthetic model/tool
harness без hosted credentials. При исходном каталоге32768, overlay16384 и
output2048 реальный native loop проходит12 managed steps и compaction; исходный
каталог не меняется. Это не live-route qualification. Для live нужны отдельно
ограниченные три turns, чтение/hash файла, compaction event, restart/resume и
точный receipt источника/образа; integration WRITE и скрытое увеличение бюджетов
для этого не требуются.

## Отмена после BIND и остановка executor

Role, provider и workspace executor остаются обычными контейнерами Pod с двумя
прежними init containers. Одновременный SIGTERM больше не закрывает executor UDS
до позднего запроса trusted роли: lifecycle cancellation немедленно запрещает
`INITIALIZE`/`RUN` и отменяет активную команду, но оставляет только `QUIESCE`
с прежним binding. Kernel peer admission по-прежнему требует UID10001; executor
остаётся PID1, UID10002/GID29000 в отдельном PID namespace без credentials.

Executor сохраняет этот handshake максимум70 секунд: существующий синхронный
MCP budget60 плюс прежние10 секунд quiescence роли. Это покрывает bounded final
broker delivery57 секунд и последующий handshake10 секунд. HTTP shutdown5 секунд
и final descendant reap3 секунды помещаются в прежний Pod grace150 секунд.
Execution deadline, callback authority, двухэтапный BIND/ACK и owner fences не
продлеваются. Request cancellation активной команды независима от короткого
контекста доставки stopped-command ACK.

| Переход | Результат, эффект и авторитетная граница |
| --- | --- |
| Обычный exact `QUIESCE` | Executor закрывает admission и положительно собирает потомков; полный JSON с Content-Length записывается и flush завершается до закрытия server |
| SIGTERM до ACK | Активная команда отменяется; новые `INITIALIZE`/`RUN` отклоняются; остаётся только прежний trusted `QUIESCE` в bounded окне |
| Чужие UID/binding, повтор закрытого instance | Отказ без нового command effect, rebinding и replay |
| Ошибка cleanup, неполная запись, failed flush или timeout | Положительный ACK не выдаётся; отсутствие подтверждения не становится успешной остановкой |
| Role получила положительный executor ACK | Только затем вызывается прежний publisher, который отдельно требует sealed provider join и точные execution pins |
| Нет ACK либо provider proof/owner record отвергнут | Measured failure сохраняет допустимый native checkpoint; workspace остаётся закрытым, будущий writer не допускается |
| Cancel/delete/expiry/retry | Прежние owner transitions отзывают authority; новый код не оживляет terminal run и не создаёт replacement grant |
| Старый BLOCKED workspace без quiescence record | Этот fix не создаёт отсутствующее историческое доказательство и не разрешает force-clear, reset либо автоматический retry |

Локальная квалификация использует закреплённый OpenCode1.19.5 с synthetic
model/MCP и disposable fixture image
`python@sha256:eb2c62658b8d51bff0acc408504b76521d02030de56a8a3c1e830083e89b89d2`.
Контейнерные сценарии исполняют настоящий `ServeExecutor` с PID1, двумя отдельными
PID namespaces, фиксированными UID, cap-drop ALL, read-only root и network=none.
Только synthetic volumes получают исходные UID/mode; репозиторий, HOME,
credentials и Docker socket внутрь не монтируются. Инициализатор получает только
CHOWN для этих volumes; production executor и client не получают capabilities.

Тот же late-ACK сценарий на старом production executor из1664b61a завершается
отказом на доверенном `QUIESCE` после SIGTERM. Новый executor допускает этот ACK,
останавливает активную команду и с ошибкой завершает no-ACK сценарий по deadline.
Handler tests отдельно проверяют failed-flush/закрытый instance; app tests
проверяют measured failure и порядок ACK→publisher без подделки broker witness.
Настоящий native process после отмены сохраняет official export, очищает managed
HOME и продолжает импортированную историю read-only без повтора принятого effect.

Это локальная синтетическая квалификация. Установленные Cancel/Stop, положительный
owner join и новый turn из сохранённой сессии требуют отдельного readback нового
полного immutable cohort; локальные тесты не являются этим доказательством.
Команды воспроизведения приведены в [README runner](../../services/jobs/agent-runner/README.md#квалификация-executor-после-sigterm).

## Текущие owner instructions после auto-compaction — #2136

На закреплённом OpenCode1.19.5 обычная auto-compaction создаёт synthetic user
continuation без прежнего `system`. Следующий business request выбирает latest
user; исходный per-message `Prompt.System` поэтому не является долговечным каналом
текущих owner instructions. Это видно в точных upstream
[compaction.ts](https://github.com/anomalyco/opencode/blob/810c0eba1a7348036f8bdf61e6632d0c36c6876c/packages/opencode/src/session/compaction.ts#L489)
и [request.ts](https://github.com/anomalyco/opencode/blob/810c0eba1a7348036f8bdf61e6632d0c36c6876c/packages/opencode/src/session/llm/request.ts#L51).

Runner материализует только `input.Instructions` в новый файл0400 внутри
provider-only HOME0700 и добавляет его абсолютный путь к штатному
`config.instructions`, сохраняя existing skill paths. Project config остаётся
отключённым; файл не называется `AGENTS.md`, не выбирается моделью, не читается из
workspace и не переносится official export/import. Повторное создание того же
файла запрещено; невалидный UTF-8, NUL, более1MiB и небезопасный HOME закрыто
останавливают подготовку. Новый turn получает новую материализацию, включая
пустой текущий набор. Известный preparation failure удаляет private HOME до
возможного запуска native process. Перед restore/start этот допуск снимается:
unknown writer сохраняет прежний lifecycle с обязательным положительным join.

| Граница | Authority и проверка |
| --- | --- |
| Первый NORMAL request | Текущие owner instructions через explicit local config path, без дублирующего `Prompt.System` |
| NORMAL после auto-compaction | Штатный `Instruction.system()` заново читает current file перед каждым agent-loop model request |
| Новый turn и restore | Новый private HOME и current instructions B; прежний A не становится system authority |
| User task и repository AGENTS | Task остаётся USER input; project config выключен, содержимое рабочего дерева не повышается до SYSTEM |
| Native summary request | Отдельный upstream compactor/prompt, без собственного summarizer и без обещания owner instructions на summary wire |
| Неизвестный writer outcome | Прежние cancel/join/checkpoint guards сохраняются; instruction file не разрешает очистку старого writer |

Real-binary counterfactual со старым `Prompt.System` получил13 NORMAL requests,
3 compactions и9 post-compaction requests без current marker. Regression с новым
файлом выполняет два turns A→B в разных процессах с official export/import той же
native session: каждый turn получил13 NORMAL requests,3 compactions и9
post-compaction requests. Current owner и skill marker присутствуют ровно один
раз в каждом business request; stale marker, synthetic task/project data и
credential sentinel в SYSTEM отсутствуют. Все24 synthetic managed effects
выполнены последовательно; business input в export не продублирован, текущий
ephemeral owner text в export не сохранён. Отдельный прежний `user.System`
создан штатным NoReply API и сохранён в export/import ровно один раз: он остаётся
историческими metadata и не возвращается в SYSTEM нового turn.

```bash
KODEX_TEST_OPENCODE_BINARY=/absolute/path/to/qualified/opencode \
  go test ./internal/opencode -run '^TestNativeCurrentInstructionsSurviveCompaction$' -count=1 -v
```

Команда выполняется из `services/jobs/agent-runner`. Это локальная synthetic
qualification с exact pinned executable, без платной модели и внешних writes.
Она не доказывает installed provider-language/task-count acceptance и не
приписывает конкретное отклонение бизнес-результата только compaction.

## Потеря ACK terminal tool activity — #2142

Завершённый инструмент и запись его activity — разные операции. Если owner
временно недоступен при записи второй ревизии, controller повторяет только
тот же `RecordRunToolCallRequest`: одинаковые idempotency key, lease/fence,
generation, call ref, status, redacted result и duration. Owner receipt
разрешает восстановить потерянный ACK; это не новый execution grant.
Tool dispatch, внешний API и файловая операция находятся вне retry loop.

| Условие | Поведение |
|---|---|
| Terminal revision2, `Unavailable`/`DeadlineExceeded` | Максимум один повтор после100мс в исходном caller context |
| Initial authorizing revision1 | Повтора нет: прежний закрытый отказ сохраняется |
| Permission/auth/conflict/rate-limit/прочий отказ | Не повторяется; новый доступ не выдаётся |
| Caller canceled/deadline expired | Новый RPC не открывается, срок не продлевается |
| Две неудачные попытки | Ошибка сохраняется; успех инструмента либо rollback внешнего effect не выдумываются |
| RPC200 без event ref | По-прежнему отказ; пустой receipt не повторяется и не становится PASS |

Это transport recovery только terminal metadata, без positive auth cache,
повторного model/tool вызова либо ослабления Human Gate. Каждый новый tool
request проходит прежнюю начальную owner-проверку. Неизвестный исход реальной
записи требует существующего receipt/readback/reconciliation, а не повторения
внешнего действия после ошибки activity.

Проверки `TestTerminalProjectionRetryReusesExactReceipt`,
`TestProjectionRetryNeverReplaysAdmissionOrPermanentFailure`,
`TestProjectionRetryHonorsCallerCancellation`,
`TestMCPProjectionRetryNeverRedispatchesIntegration` и
`TestProjectionStillRejectsMissingOwnerEvent` исполняют callback-код с
синтетическим owner. Полный MCP path отдельно считает один invocation при
повторе terminal projection. Это не доказательство exactly-once произвольного
внешнего API и не приёмка установленного image: она фиксируется отдельно по
source SHA/digest и живому readback.


## Сохраняемый этап отказа workspace join — #2149

Agent-runner сохраняет закрытую диагностику до completion callback, если executor
не подтвердил остановку либо публикация positive quiescence record отклонена.
Это best-effort запись только в пустой принадлежащий kubelet `/dev/termination-log`:
`{"schema":"kodex.workspace-quiescence-failure.v1","stage":"EXECUTOR_JOIN"}`.
Кроме `EXECUTOR_JOIN` возможны `EXECUTOR_UNAVAILABLE`, `WRITER_ACK`,
`PROVIDER_JOIN`, `RECORD_ENCODE` и `RECORD_WRITE`. При наличии подтверждённой
причины вместо общего `PROVIDER_JOIN` записывается один из этапов
`ARCHIVE_CAPTURE`, `ARCHIVE_RESTORE`, `PROCESS_STOP`, `PROCESS_START`,
`HOME_PREPARE`, `BROKER_STREAM`, `BROKER_ARCHIVE`, `BROKER_TUPLE` или
`BROKER_FRAME`. Неизвестная причина обозначается `UNKNOWN`.
Исходная ошибка, prompt, tool output, файловый путь и credentials не копируются.

Failure schema намеренно не проходит `DecodeWorkspaceQuiescence`. Непустая
termination-запись, включая уже опубликованный positive record и неизвестный
частичный результат, не перезаписывается. Missing path, symlink/hardlink и
nonregular descriptor закрыто отклоняются. Не создаются файлы, каталоги и
параллельное workspace-хранилище диагностики. Отказ записи не меняет первоначальный
`RUNTIME_UNAVAILABLE`, measured usage и отсутствие публикуемых artifacts.

| Lifecycle | Результат и граница |
| --- | --- |
| Create / BIND / claim | Исходные проверки и owner ACK сохраняются; failure marker не даёт admission. |
| Renew / исполнение | Инструменты, lease и effect receipts не меняются; диагностических retries нет. |
| Complete с positive join | Публикуется прежний record; failure marker отсутствует. |
| Executor / provider join failure | Сохраняется закрытый этап до callback; workspace остаётся закрытым. |
| Stop / cancel / timeout | Прежний независимый cleanup budget; неизвестная остановка остаётся отказом. |
| Lease expiry / stale writer | Маркер не восстанавливает lease, fence либо полномочия. |
| Retry / continuation | Только прежний owner-протокол; по failure marker продолжать нельзя. |
| Pod loss / restart / delete | Запись best-effort; отсутствие сообщения не доказывает остановку. Старые blocked workspace не меняются. |

До удаления Pod после потери журналов проверьте поле
`status.containerStatuses[].state.terminated.message` у основного контейнера.
Диагностика содержит только схему и этап. Пустое сообщение означает отсутствие
свидетельства. Получать сырые журналы или повторять команду для этого не нужно.

Тесты с временным файлом проверяют успешный ответ модели и отменённый ход
при отказе исполнителя. В каждом случае проверены сохранение диагностики
до обратного вызова и отказ записи. Наблюдается один вызов модели,
одно завершение с прежними измерениями и без публикации результатов.
Декодер положительного подтверждения отклоняет диагностическую запись. Сборка и живая
доставка фиксируются отдельно. Эта доработка сохраняет причину будущего отказа,
а не исправляет пока не установленную причину прошлой ошибки writer join.
