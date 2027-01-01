---
id: OPS-DOC-WORKFLOW-REWORK-1947
title: Возврат замечаний автору в серверном DAG
type: operation-contract
status: approved
owner: developer
version: 1.0.5
updated: 2027-01-01
---

# Граница профиля

Подзадача #1947 эпика #1836. Этот документ задаёт контракт нового полного unit;
сам по себе он не подтверждает реализацию, native-проверку или поставку.
Исходный source checkpoint — `4cad806e7e375440034affcc1c06d720afc1592d`.
Полнота контекста manager относится отдельно к #1943 и forward012.

Новый переход включён только в явно опубликованной версии `SERVER_DAG_V1`
с `reworkPolicy: OWNER_APPROVED_UPSTREAM_V1`. Отсутствие policy сохраняет прежний
same-step recovery и прежние canonical published bytes. Старый episode/Gate
после rollout не получает новые последствия. Изменение policy — обычное новое
owner-публикуемое workflow version, а не перепривязка действующего Run.

## Поздняя квитанция после составления плана

Контроль для #1947 охватывает исходные узлы авторов и всех зависимых
шагов в неизменном плане. Независимая ветвь за его пределами.
Пример — две ветви стартовали от одной версии PR. Рецензент вернул
замечание, пока вторая ветвь ещё завершала ранее разрешённое слияние.

| Действие | Источник полномочий и проверка | Изменение, наблюдение и повтор |
| --- | --- | --- |
| Разбор замечания и открытие решения | Завершение точной попытки менеджера либо штатный путь без менеджера. Control Plane перечитывает в той же организации и корне исходные узлы плана, их принятые результаты и подтверждения внешних действий. | При уже подтверждённом слиянии или выкладке доступны только отказ и отмена. Одно OWNER_GATE_OPENED и штатная доставка. Сам план сохраняется без правок. |
| Чтение открытого решения | После проверки видимости решения и запуска Control Plane заново сверяет узлы по закреплённой версии процесса. Для списка, карточки и событий применяется одна проекция. | При позднем подтверждении убрать одобрение и его последствия, показать WORKFLOW_IRREVERSIBLE_EFFECT_REPAIR_REQUIRED. Чтение не создаёт событий. Исторический снимок закрытого решения не пересчитывается. |
| Одобрение по прежней карточке | Владелец с gate.resolve через действующую команду разрешения решения, с проверкой версии и ключа повтора. Под блокировкой корня после завершения активных попыток повторно сверить идентичность, счётчики и эффекты всей группы. | При позднем эффекте отказать до замены решений и выдачи задания. Транзакция откатывается, нет нового события, узла, разрешения или обращения к провайдеру. Повтор требует той же проверки. При отсутствии эффекта действует обычный порядок выдачи. |
| Отказ, отмена, истечение срока | Действующие проверки разрешений, версии и срока. Запрет повторного действия не препятствует закрытию. | Штатное завершение без новых попыток. Для разбора последствий использовать исходные квитанции. Автоматического обратного действия нет. |

## Регрессии, воспроизведённые в сквозном прогоне

На исходниках `b80edf0910e08a7d63ccf76d48063832076d8312` и доставленных
CP `4d085b9e8` / API `26c584149` подтверждены два отдельных разрыва:

- После штатного assistant UPDATE_WORKFLOW и APPLIED receipt HTTP GET теряет
  `reworkPolicy` и в отдельном черновике, и в выбранной опубликованной проекции.
  Причина — два списка полей `flattenWorkflow`. Потеря HTTP-поля сама по себе
  не доказывает потерю сохранённой policy владельца.
- После физического FAILED, разбора менеджером, recovery APPROVE и принятого
  второго результата зависимый этап остаётся QUEUED при нуле активных исполнений.
  Общий claim проверяет прежний FAILED anchor ребра WAITING_FOR, хотя dispatcher
  закрепил принятый результат новой попытки. Исторический FAILED нельзя менять
  на SUCCEEDED для устранения очереди.

| Переход | Авторитетное доказательство и эффект |
| --- | --- |
| Ответ workflow владельцу | Proto владельца содержит собственные published/draft pins; HTTP копирует policy каждой редакции отдельно, отсутствие сохраняет отсутствие |
| Recovery принят | Прежний Gate создаёт свежую attempt; completion и immutable journal сохраняют exact физический producer. Это не новое согласование бизнес-результата или внешнего WRITE |
| Зависимый claim после отказавшего anchor | Только SERVER_DAG_V1: immutable input равен последней принятой записи anchor той же organization/root/step; положительный SUCCEEDED producer связан origin, agent, run/project и номером business attempt |
| Нет точного доказательства | NULL, непринятая либо иная запись не удовлетворяет зависимость; новый lease/RR не выдаётся. Старый физический WAITING_FOR остаётся обязательным для прежних процессов |
| Cancel/timeout/terminal/replay | Исторические узлы, edges и journal не переписываются; сохраняются прежние закрытие графа/grants, сроки и выдача свежего RuntimeRevision при действительном claim |

Регрессия `TestWorkflowReworkPolicyReadbackPreservesRevisionBoundaries`
проводит owner Proto через настоящее HTTP JSON и generated OpenAPI reader.
`TestWorkflowRecoveredPredecessorUnblocksDependencyComponent` использует
штатные create/publish/launch/failure/manager/Gate/retry/capture/claim в отдельной
PostgreSQL: зависимый этап не стартует до согласования и принятия повторного
результата, затем получает ровно одну аренду, сохраняя исходный FAILED.
Последняя проверка включена в `make test-workflow-server-postgres`.

Изменения не добавляют DDL, API-полей, внешнего эффекта или разрешения.
Нативные и staging-результаты привязываются отдельно к проверенному SHA;
описание исправления не является свидетельством поставки или полного PDLC.

## Отредактированный контракт и authority

| Путь | Полномочие, pins и результат |
| --- | --- |
| Owner UI либо assistant plan → workflow create/update | Прежние actor/project, specialized owner command, OCC и idempotency. Assistant payload не публикует себя и не задаёт root actor |
| OpenAPI → gateway caster → Proto → CP spec | Optional closed reworkPolicy и ARTIFACT_REVIEW сохраняются без default/repair; unknown поля и вид отклоняются до записи |
| ARTIFACT_REVIEW publication | subjectStepKey — точный published direct dependency, subjectResultKey — точный ARTIFACT predicate этого шага; reviewer независим от автора. Ссылки не выдают доступа |
| Runner final declaration | Старый schema kodex.workflow-result.v1; у ARTIFACT_REVIEW только key, source и verdict. source строго CAPTURED_ARTIFACT с artifactRef/revision/digest; verdict PASS либо CHANGES_REQUIRED |
| Owner evaluator | Exact completed lease/RR/attempt + captured input snapshot. Source обязан совпасть с принятым subject/result receipt; markdown, имя роли и URL не являются verdict |
| Recovery episode | Versioned UPSTREAM_REWORK, server-derived subject/targets и immutable source pins. Manager только объясняет; маршрут из произвольного текста запрещён |
| Owner Gate | Прежние resolve authority/OCC/idempotency; безопасный typed rework plan с авторами и affected перепроверками. APPROVE разрешает эту свежую попытку, не принимает результат |
| Dispatch/claim → provider | Только после owner transition; fresh run/node/turn/RuntimeRevision/grants. Root, agent и published steps разрешает сервер |
| Completion → journal/event → API/WS/PWA | Старый append-only receipt не переписывается. CURRENT/STALE_DEPENDENCY/HISTORICAL projection отделяет эффективную приёмку от исторического accepted |

Дополнительный `subjectResultKey` optional/omitempty; для прежних result kinds он
запрещён. Git REVIEW/QA сохраняют exact headSha и прежнюю форму. ARTIFACT_REVIEW
не подменяет ARTIFACT-отчёт: при необходимости отчёт — отдельный result predicate.

## Lifecycle

| Событие | Owner transition и потребители |
| --- | --- |
| REVIEW/QA/ARTIFACT_REVIEW CHANGES_REQUIRED | Закрытая причина плюс exact published subject. Append rejected reviewer attempt, один UPSTREAM_REWORK episode; существующие event/manager/Gate механизмы |
| Human REQUEST_CHANGES | Только exact result Gate и опубликованный rework profile; target выводится из subject predicate либо собственного author step. Обязателен сохранённый owner comment |
| Manager completion | Analysis — недоверенные данные; никакого self-approval, изменения target или acceptance |
| Owner APPROVE | Root lock, current exact episode/Gate, deadline/authority/caps/quiescence и pending UNKNOWN barrier. Один owner transition создаёт новые author attempts, сохраняет старые узлы и journal |
| Пока автор выполняется | Старые consumer PASS не эффективны. Никакого root SUCCEEDED или принятия stale Gate на новом output |
| Автор принят | В топологическом порядке создаются настоящие fresh attempts affected consumers с новыми exact accepted input snapshots. Независимая ветвь остаётся эффективной |
| Повторные reviewer PASS | Принимаются только exact новые subject revision/digest/head и новый Gate опубликованного physical producer |
| Replay/lost ACK | Тот же stored owner outcome; новый Run/attempt/event не создаётся |
| Late callback прежней attempt | Не восстанавливает effective acceptance и не меняет immutable inputs; прежние lease/generation/terminal guards |
| REJECT/CANCEL/expiry/root deadline | Прежнее атомарное закрытие графа/leases/grants/episodes. Причина человека не выдумывается для system expiry |
| Revoke/configuration drift | Fresh launch/claim отклоняется; состояние authority не восстанавливается из старого snapshot |
| UNKNOWN внешний WRITE | Продолжение заблокировано до authoritative read-only recovery; новый WRITE не подменяет неизвестный предыдущий |
| Известный SUCCESS | Прежний exact logical effect rejoin остаётся read-only. Новый intent/head/content требует собственного допуска. Уже выполненный affected MERGE/DEPLOY закрыто требует owner repair |

## Эффективная приёмка и хранение

Один bounded owner predicate проверяет latest accepted attempt, exact Gate и
свежесть всех dependency receipts. Проверка транзитивна только по валидированному
published DAG до 12 этапов и 8 зависимостей. Тот же predicate используется dispatch, final root
completion, runtime input eligibility и public full/delta projection. Timestamp,
первый/последний произвольный artifact или физический SUCCEEDED не заменяют pins.

Historical journal и physical inputs неизменяемы. Новый author/recheck получает
новый physical node с прежним logical anchor и business attempt+1. Same-input
retry остаётся отдельным прежним путём; его SQL guard не расширяется до
произвольного retarget. Старые artifact revisions сохраняются по действующему
retention, но не становятся current accepted input нового turn.

Прежние пределы: 12 этапов, 4 бизнес-попытки каждого этапа, 48 episodes, 2 одновременных
исполнения, общий deadline и durable capture budget. Rework не обнуляет счётчики.
Gate не предлагает APPROVE, если необходимые повторения исчерпали бюджет.
Forward013 добавляет только owner-proven transition и guards после frozen012;
применённые миграции и их proofs не переписываются. Exact pre/post/purge proof
определяется итоговой композицией, не предполагается по истории.

## Обязательное доказательство

Native RED старого same-review recovery, затем A1 → R1 CHANGES_REQUIRED →
manager/Gate → ровно A2 → реальные R2/Q2 на новых inputs. Отдельно: Q1 PASS
становится stale, независимая ветвь сохраняется, replay/late callback не создают
повторов, old Gate не принимает новый output, revoke/cancel/expiry/deadline,
attempt4/episode48/capture/concurrency2, UNKNOWN и известный SUCCESS rejoin.

Artifact review проверяет exact accepted revision/digest; одинаковые слова PASS
в markdown не влияют на typed verdict. Owner/public/WS/PWA формы, оба Gate views,
assistant configuration и editable controls должны сохранять одно значение.
Проверки codegen drift/wire bounds и browser выполняются отдельно на frozen SHA;
старое измерение wire не является proof нового поля. Real PDLC/live acceptance
не подменяется local unit либо source review.

Consumer-first rollout выполняет только оператор root после полного baseline и
независимого review. Новые durable episode формы могут требовать совместимого
roll-forward; old history не очищают ради downgrade. Здесь нет автоматического
merge, staging действия либо нового grant для сотрудника.

## Точные отложенные переходы и закрытая история

В approved plan каждый автор и каждый affected recheck закреплены logical anchor и
точными previousAttempt/nextAttempt. Монотонный floor начинает действовать в той же
owner-транзакции, до появления отложенного physical node. Старый PASS сразу перестаёт
быть current; его запись остаётся accepted как исторический факт. Следующий frontier
создаётся только после whole-root pending barrier и с полным свежим dependency snapshot.
Новая ошибка следующей попытки не потребляет прежнее approval.

Параллельный старый отказ, уже точно включённый в approved plan, не создаёт второй
конфликтующий episode. Это исключение ограничено origin и previousAttempt данного
плана; соседний отказ либо новый counter снова требуют manager/owner transition.

Только устаревшие OPEN ordinary result Gates точных old producers закрываются атомарно
с APPROVE как `state=CANCELLED`, `resolutionKind=SUPERSEDED`, без owner decision CANCEL.
Каждый такой Gate требует fresh gate.resolve. Соседние, integration/delivery Gates и
terminal history не меняются. Событие содержит действительное состояние root; клиент
не трактует supersession как отмену root или свежего автора.

Constraint решения сохраняет прежние OPEN/EXPIRED/человеческие ветви при пустом
`closure_kind`. Для SUPERSEDED допустим только CANCELLED с пустым decision,
сохранёнными resolved_by/resolved_at и без integration invocation. Exact trigger
дополнительно доказывает одобренный upstream plan. Старый CHECK до замены
проверяется дословно; возврат старого CHECK выявляется отрицательным schema test.

Optional `effectiveState` публичной записи: CURRENT, HISTORICAL, STALE_DEPENDENCY,
REWORK_PENDING, WAITING_OWNER либо BLOCKED. При отсутствии поля действует legacy
проекция. Публичный reworkPlan содержит только schema, keys, counters и closed blocker;
приватные node/lease/RR/plan routing pins не выдаются. nextAttempt=0 в preview означает
недоступность пятой попытки при явном blocker, а не новую попытку с нулевым номером.

013 добавляет один private DEFERRABLE NO ACTION FK к exact approved Gate и один closed
closure discriminator. Authorized purge сохраняет прежнее canonical тело и проверяет
inverse graph: известный graph012 плюс только названный FK. Новый fingerprint вычисляется
из каталога; source-count expectation не является native metadata proof. Active-root
capture retention005 остаётся неизменным и удерживает прежние exact revisions до terminal.

Поставка требует отдельно подтверждённого predecessor012, operator pre/post proof013,
all-consumer rollout и только затем публикации нового profile. Адресные проверки
контекста #1943 не подтверждают готовность всего нового профиля или его поставку.

## Проверка миграции013

Закрытый operator profile `workflow-upstream-rework` принимает только переход
`20261026001200` → `20261026001300`. До остановки компонентов он читает полный
predecessor012 и отсутствие новых объектов в одном read-only REPEATABLE READ
snapshot. Сохранённое заключение прошлого запуска не заменяет эту проверку.

Postcondition проверяет прежние schema/authority/retention/purge invariants,
точные новые тела изменённых функций и двенадцать новых функций: сигнатуры,
владельца, ACL, язык, volatility, search_path, defaults и возвращаемый тип.
Отдельно проверяются столбцы, DEFERRABLE FK, constraint, частичный индекс,
триггеры и необходимые column privileges. Старые exported validators010–012
не принимают013. Ошибка postcondition блокирует продолжение; повтор inspect
и resume не запускает уже применённый DDL второй раз.

Публичная точка входа `make test-workflow-upstream-rework-postgres` выполняет
upgrade отдельным прогоном до 240 секунд. Функциональные сценарии, контекст
менеджера и проверки каталога работают в следующем прогоне до 840 секунд
на одноразовой PostgreSQL. У каждого прогона есть 10 секунд на завершение.
На снимке `3c3ca063f` прежний предел 600 секунд истёк при проверке
последнего набора изменений схемы. Повтор с прогретой сборкой занял
548 секунд, из них 502,595 секунды на сами тесты. С подготовкой базы
и холодной сборкой до 160 секунд новый предел оставляет запас около
четверти времени. Сроки согласований и выполнения шагов не меняются.
Негативные schema fixtures независимо меняют ACL, SECURITY DEFINER, search_path,
тело функции, overload, FK, trigger либо constraint. Они не создают готовые
бизнес-состояния. Наличие target не означает успешного запуска.

Эта композиция не включает ещё разрабатываемую миграцию01150 по #1953.
До её интеграции оператор013 не готов к staging: необходимо пересчитать точные
pre/post proofs всей цепочки и повторить native-проверки на чистом общем SHA.
Резервный порядок после появления новых durable данных — совместимый
roll-forward; удаление журналов и downgrade схемы не используются.

## Назначение первых шагов до первой аренды

Миграция `20261210000100_workflow_queued_initial_step.sql` исправляет запуск
опубликованного `SERVER_DAG_V1` с профилем `OWNER_APPROVED_UPSTREAM_V1`.
Корень ждёт первой аренды в `QUEUED`, и диспетчер назначает независимые
шаги. Ранее общий триггер доработки требовал `RUNNING` либо `WAITING_HUMAN`
уже при таком назначении, поэтому отклонял всю транзакцию запуска.

| Переход | Источник полномочий и результат |
| --- | --- |
| Запуск из опубликованной редакции | Инициатор проходит обычную проверку проекта и процесса. В одной транзакции владелец назначает только исходные независимые шаги. Для назначения используются существующая строка `PLANNED`, точная редакция, первая техническая и бизнес-попытки и пустой набор входов. Корень остаётся в очереди. События создания и назначения выходят из той же транзакции |
| Получение и продление аренды | Модель получает отдельный допуск через существующий claim и новый `RuntimeRevision`. Прежние ограничения одновременно активных узлов сохраняются |
| Завершение, ошибка и ожидание решения | После claim действуют прежние проверки входов, фиксации результата и подтверждений. Доработка требует точного решения по нужному узлу |
| Отмена, отклонение, истечение аренды и повтор | Прежний владелец закрывает или возобновляет аренду и права. Исключение очереди применимо только до первого запуска корня, без действующего исключения процесса. Вставить новую попытку либо назначить зависимый шаг этим переходом нельзя |
| Удаление и повтор миграции | Полномочия purge и номера версий сохраняются. Повтор `up` не меняет триггер и данные |

При прямом переходе с `20261209001400` сохраняются схема строк, история
выполнения, OID, свойства функции и права триггера. Штатный установщик
проверяет отдельные отпечатки исходной и новой схем, в том числе с правами
резервного копирования. Проверка сохранения метаданных использует реальный
upgrade и повтор `up` на одноразовой базе. Откат схемы допускается только
новой компенсирующей миграцией.
