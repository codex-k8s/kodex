---
id: OPS-INTERACTION-1030
title: Доставка Mattermost и привязка внешнего пользователя
type: operational-contract
status: approved
owner: platform
version: 1.4.4
updated: 2026-12-28
---

# Контракт #1030

Источник: эпик #1018, `MVP-UI-42`, Issue #1030. Владельцем подключения,
пользовательской привязки, grants, receipts и переходов Run остаётся
`control-plane`; `interaction-gateway` исполняет только точные Mattermost
операции. Значения credentials в документе отсутствуют.

## Карта доставки

| Фаза | Инициатор и полномочия | Команда и состояние владельца | Результат и потребитель |
| --- | --- | --- | --- |
| Создание | Core lifecycle и активный connection grant | Для notification/result mirror сервер создаёт `WAITING_APPROVAL` и отдельный OwnerGate с точными pins | Решение владельца до внешнего действия |
| Решение | Проверенный субъект с `gate.resolve` на ресурсе | `APPROVE` переводит intent в `DUE`, `REJECT`/`CANCEL` — в `CANCELLED` | Receipt, `OWNER_GATE_RESOLVED`, неизменные state/version core Run |
| Claim | Проверенный workload interaction-gateway | `ClaimInteractionDeliveries`, точный lease/fence/generation | Одна доставка непосредственно перед исполнением |
| Подготовка | Только выданный connection snapshot | Exact credential file, HTTPS origin, team/channel lookup | Нет внешнего изменяющего действия |
| Отправка | Активная арендованная попытка | Mattermost `POST /api/v4/posts` в точном канале | Только HTTP 201 и совпадающие post/channel/thread образуют success |
| Completion | Тот же workload и lease | `CompleteInteractionDelivery`; idempotency key включает lease и generation | `SUCCEEDED`, `FAILED` при confirmed-no-effect либо `UNKNOWN_OUTCOME` |
| Истечение | Время БД владельца | Неоконченная claimed delivery становится `UNKNOWN_OUTCOME` | Не возвращается в автоматическую очередь отправки |
| Сверка | Авторитетный read path control-plane | Incident и сохранённый delivery outcome | Ошибка optional delivery не меняет core Run на FAILED |

Создание и решение отдельного OwnerGate атомарно публикуют `OWNER_GATE_OPENED`
и `OWNER_GATE_RESOLVED`. Для claim/completion/expiry отдельное доменное событие
consumer не требуется: очередь и incidents читаются через защищённые RPC
владельца. События core Run не подменяются событиями доставки Mattermost.

Изменение разрешения или выключение подключения закрывает ожидающие
запросы на внешнюю отправку и их согласования в той же транзакции.
Уже выданная обработчику отправка получает статус
`UNKNOWN_OUTCOME`. Миграция 637 закрывает прежние неподтверждённые optional
доставки, сохраняя их авторитетный read path. Она не создаёт одобрение задним числом.

Тайм-аут или HTTP 5xx после попытки отправки не доказывает отсутствие post.
Только ошибка до отправки либо документированный отказ HTTP 400/401/403/404/
413/429 разрешает отметить confirmed-no-effect. Неизвестный результат и
несовпадение readback не превращаются в success.

Внешний вызов ограничен меньшим из срока цикла и lease с резервом на
completion. Gateway не арендует сразу несколько последовательных сообщений,
которые могли бы протухнуть, ожидая предыдущую отправку.

## Сеть и входящие события

Все HTTP-запросы идут через deployment-owned egress proxy и TLS 1.3 к точному
origin из allowlist. Перенаправления запрещены, ответ ограничен 4 MiB,
WebSocket frame ограничен 1 MiB, входящий текст ограничен 16 KiB.
Названия и идентификаторы team/channel сверяются с authoritative vendor
readback. Событие WebSocket подтверждается `GetPost`: другой канал, автор,
thread, изменённый текст либо удалённый post не принимаются.

Замена версии подключения или immutable credential descriptor отменяет старый
listener даже при прежнем имени Secret. Удаление подключения также отменяет
listener. Ошибка authoritative discovery отменяет прежние подписки до получения
следующего подтверждённого snapshot. Новое поколение,
включая быстро отменённое промежуточное, ждёт завершения всей цепочки
предшественников. При shutdown SDK reader дренируется до закрытия каналов.

ACK создаётся `control-plane` атомарно с acceptance receipt. Listener только
передаёт проверенное сообщение владельцу и не создаёт отдельный post.
`mattermost.acknowledgements` является внутренней delivery capability, а не
доступным агенту инструментом. Claim содержит acceptance receipt и exact
team/channel/root. Gateway сверяет канал и читает root перед отправкой, а
completion передаёт team/channel/post/thread владельцу. Повреждённый readback
после возможной отправки закрывается как `UNKNOWN_OUTCOME`.

### Отключение и повторное подключение (#2571)

Доставка в состоянии `DUE` блокирует изменение параметров и удаление
подключения. Отключить его можно сразу. При отключении или отзыве
разрешения Control Plane закрывает затронутые подтверждения и сообщения
с запросом решения по процессу. Само решение остаётся доступным в Control Center.
Отзыв после выдачи аренды не гарантирует остановку шлюза. Между проверкой
канала и корневого сообщения и отправкой ACK шлюз может не узнать об отзыве.
Внешний запрос может завершиться даже после истечения аренды.

| Событие | Действие Control Plane |
| --- | --- |
| Отзыв привязки или смена версии подключения | Подтверждение остаётся связанным с исходной привязкой. Перенос в другую версию или на другого пользователя запрещён. |
| Утрата допуска для `DUE` или `FAILED` | В транзакции отзыва доставка переходит в `CANCELLED`. Квитанция и история сохраняются. |
| Утрата допуска для `CLAIMED` | Владелец снимает аренду и фиксирует `UNKNOWN_OUTCOME`. Позднее завершение по старой аренде отклоняется. Нужна сверка фактического результата во внешней системе. |
| Повторное подключение | Новая привязка получает только новые сообщения. Отменённые и неопределённые отправки не повторяются, уже успешные остаются в истории. |
| Очередь прежней установки | Перед выдачей аренд обработчик закрывает до 50 устаревших доставок за опрос. Право на каждую выдачу проверяется отдельно, включая действующее членство в организации для ACK. |

Отдельного события о снятии этих доставок нет. Владелец хранит решение
в очереди и показывает неопределённый исход в журнале инцидентов.

### Восстановление после неопределённого исхода ACK

1. Сверьте ветку исходного сообщения в Mattermost и журнал инцидентов Kodex.
   Не отправляйте подтверждение повторно. Отсутствие сообщения при проверке
   не доказывает, что запрос не будет исполнен.
2. В разделе «Интеграции» явно отключите Mattermost. Перед изменением параметров
   или удалением подключения подождите 45 секунд. Шлюз получает аренду ACK
   на 45 секунд без продления и резервирует время на завершение. Сервер
   проверяет исходный срок отозванной аренды и дополнительно выдерживает
   полный интервал от последнего изменения записи, включая прежние установки.
3. Измените параметры либо удалите отключённое подключение. Для ACK с
   исходной квитанцией, отключённым разрешением и закрытой арендой обе
   операции сохраняют запись и инцидент в состоянии `UNKNOWN_OUTCOME`.
   Поздний ответ по старой аренде отклоняется. Новый ACK не создаётся.
   Сверка внешней системы остаётся ручной, она не изменяет историю Kodex.
4. Для повторного подключения включите интеграцию, проверьте канал,
   восстановите разрешения и заново привяжите пользователя к актуальной версии.

Исключение касается только подтверждений. Неопределённый исход доставки
запроса решения по-прежнему блокирует изменение параметров и удаление.
Проверки изменения пакета и политики сохраняют запрет и при неизвестном
результате ACK.

Отклонённое владельцем сообщение не создаёт ACK и не разрывает подписку
канала: неправильный input, недоступный resource, отсутствие permission и
неприменимое состояние относятся к конкретному сообщению. Ошибка аутентификации
workload или недоступность владельца по-прежнему переводит listener в degraded.

## Human Gate

Серверная delivery несёт `gate_ref`, `gate_version` и `run_ref`. Gateway пишет
эту связку в props bot post и сверяет полный success readback. Версия
передаётся десятичной строкой, чтобы JSON не терял точность `int64`.

Для ответа gateway сначала читает сам post, затем root post через Mattermost
API. Root должен принадлежать тому же каналу и текущему bot user, не быть
удалённым или вложенным ответом. Props обычного пользователя не превращаются
в gate context. Полученные team/channel, digest внешнего пользователя и точная
gate/run/version передаются в `AcceptInteractionMessage`.

Владелец разрешает активную server-owned `InteractionIdentity`, связанную с
версией подключения, в субъект Kodex. Его `gate.resolve` или `agent.launch`/
`workflow.launch` проверяются на конкретном ресурсе; payload не содержит
самоназначенного actor. Gate decision дополнительно должен совпасть с
серверной delivery, gate/run/version и one-winner/OCC-переходом владельца.
Повторное событие возвращает квитанцию только при совпадении текущих
привязки и субъекта с сохранёнными. После перепривязки прежнее событие
отклоняется до чтения квитанции команды, в том числе с исходным ключом
идемпотентности. Новый запуск и второе подтверждение не создаются.
В версии пакета 2.2.1 подсказка предлагает одобрить, отклонить либо
отменить. Владелец отдельно сверяет допустимость выбора для данного решения.

Административная привязка выполняется отдельными командами
`BindInteractionIdentity`/`RevokeInteractionIdentity`, читается через
`ListInteractionIdentities`. В сведениях о подключении выберите «Привязать
пользователя», укажите ID команды и канала, введите ID пользователя Mattermost
из 26 латинских букв и цифр и выберите активного пользователя Kodex.
Браузер вычисляет SHA-256 по байтам UTF-8 исходного ID с сохранением регистра,
как шлюз по `post.UserId`. На сервер передаётся только хеш ID пользователя.
Для ввода готового хеша оставьте поле ID пустым и вставьте 64 шестнадцатеричные
цифры в нижнем регистре в поле SHA-256.

## Типизированные операции MCP

Пакет Mattermost `2.2.0` содержит 18 capabilities. Две системные подписки
`mattermost.inbound` и `mattermost.gate_decisions` не доступны как вызываемые
агентом MCP tools. Остальные 16 операций исполняются только владельцем
`interaction-gateway`:

- чтение команды, канала и участников;
- список, чтение и поиск posts, чтение threads;
- список вложений и ограниченное чтение file ranges;
- чтение, добавление и удаление reactions;
- отправка, notification, result mirror и обновление собственного bot post.

Каждая попытка сверяет version/digest пакета, exact scope, canonical input
digest, risk и approval policy. Ответ проверяется по schema и связывается
с effect key, input digest и response digest. Изменяющая операция без
подтверждённого результата завершается `UNKNOWN_OUTCOME`.

Connection test и invocation получают private `definition_package` вместе с
точными version/digest от владельца. Gateway разбирает пакет каждой claim и
проверяет его через общий `ValidateExecutableRevision`: UI/Git revision может
сужать контракт поставленного adapter, но не менять маршрут, владельца,
credential, сеть или output schema. Отсутствующий, повреждённый или не
совпадающий с pins пакет отклоняется до чтения credential и обращения к
Mattermost. Глобальный registry не меняется, поэтому параллельные подключения
с разными revisions не подменяют пакет друг друга.

Configuration, input, risk, approval и срок операции берутся из выбранной
revision. Health check также выполняет объявленную typed read operation и
проверяет output; его бюджет ограничен обоими пределами capability и health.
Если read operation требует `HUMAN_EACH_EFFECT`, автоматический connection
test закрыто отклоняется без внешнего вызова.

Системные подписки и доставки также получают private package и connection
version. Они проверяют actual configuration, enabled source capability и
бюджет выбранной revision. Входящий gate decision проходит её input schema;
неподдержанный либо исключённый из revision вариант не доходит до owner RPC.
Notification/result mirror требует отдельные `approval_gate_ref/version` и
проверяет локализованный message по actual schema до чтения credential.
ACK остаётся связанным с исходной принятой source capability, а запрос решения
gate — с `mattermost.gate_decisions`; они не получают выдуманный approval.

Поиск принудительно ограничен каналом и не принимает пользовательские search
operators. File download требует attachment membership в предварительно
прочитанном post и exact Content-Range; публичные ссылки не выдаются. Агент
не может изменить bot post, содержащий Human Gate. Credential читается из
точного read-only Secret key с проверкой content digest и ограниченным
временем ожидания проекции.

Connection tests и invocations арендуются по одной непосредственно перед
исполнением. Completion сохраняет lease/fence/generation и резерв времени;
receipt от другого effect/input не принимается.

## Проверка checkpoint

Локальная точка входа из каталога unit:

```bash
go test ./... -count=1 -race -timeout=90s
go vet ./...
go build ./...
```

Тесты проверяют exact team/channel, отсутствие redirect, ограниченный body,
HTTP success/error/timeout, lease deadline, отдельную identity каждой попытки,
readback без `core_run_affected` и последовательную смену WebSocket listeners. Сетевой
WebSocket fixture работает только на loopback без реальных credentials.

Это промежуточная реализация полного unit, не объявление готовности #1030.
Локальный component fixture соединяет claim validation, exact credential,
официальный SDK, HTTP provider responses и effect receipt; отдельно проверяет
ACK и readiness подключения. Fixture подменяет только HTTP transport, не
отключает scope/schema/credential проверки. Kubernetes readiness сохраняет
workload-local границу `GUIDE-DOC-003`; доступность конкретного подключения
проверяется реальной typed connection-test операцией.

Целевой PostgreSQL-прогон включает health routing, identity/revoke, durable ACK,
UNKNOWN_OUTCOME и exact workload для connection tests. Зависимые HTTP/PWA
управления identity и финальная общая приёмка остаются отдельными unit эпика.
Live Mattermost и staging не запускались.

Managed revision tests дополнительно проверяют конкурентное исполнение UI и
Git revisions, выбранный deadline, неизменность registry, отклонение неверных
package bytes/pins и недопустимого автоматического health check. Это evidence
для connection tests и MCP invocations. Дополнительные системные тесты
проверяют отсутствие любого provider-запроса при missing/mismatched package,
approval и connection version; exact approved delivery, выбранный deadline,
запрет gated inbound и остановку подписки при потере owner discovery.
Owner PostgreSQL-сценарии отдельно проверяют approve/reject/cancel, stale pins
и отзыв grant. Полный CFG lifecycle, Git write-back и live acceptance ещё не
завершены; эти результаты не подменяют итоговую приёмку.

## Совместная Сборка С Выдачей Ключей

На `95373bb34` сохранён актуальный main `8026633a9` и подключён полный
authority checkpoint #1059 (`0765f3dad`). Индивидуальный signer получает
private key; gateway читает только application grant; CP получает отдельный
public trust в optional-профиле. Issuer LOGIN, publisher Secret permissions
и readback/restore/PostgreSQL пути материализуются установщиком.

Дополнительные публичные проверки: `make test-interaction-gateway-render`
сверяет оба профиля, socket UID/GID, write/read mounts grant, private key
изоляцию и CP public trust; `make test-interaction-gateway-postgres` проверяет
health routing, user binding/revoke, durable ACK, UNKNOWN и exact workload
перед replay в одноразовой PostgreSQL. Общие проверки #1059 запускаются
отдельно, потому что правильный mount сам по себе не доказывает доставку.

Локальная Docker-сборка `95373bb34` прошла; образ запускает бинарь с
`USER 10001:10001`. Сборка не означает успешный protected RPC, настройку
реального Mattermost или deployment. `AllowedHosts` по умолчанию пуст:
внешняя сеть требует отдельно настроенного exact host и egress policy.
Ни wildcard host, ни обход проверки TLS в этом unit не добавляются.

PR остаётся интеграционным до включения зависимых CP/authority коммитов
в его base и общей проверки итогового SHA. Отдельные unit-review циклы
пропущены по решению #1018; full-prototype acceptance не подменяется
локальным provider fixture.

Проверена официальная спецификация
[Mattermost posts API](https://github.com/mattermost/mattermost-api-reference/blob/master/v4/source/posts.yaml)
и установленный официальный Go SDK `server/public v0.4.3`.
Context7 не вернул описание требуемой гарантии идемпотентности; гарантия
дедупликации `CreatePost` не предполагается.
Для file ranges дополнительно проверен официальный
[WriteFileResponse](https://github.com/mattermost/mattermost/blob/master/server/platform/shared/web/files.go),
использующий `http.ServeContent`; adapter требует точного Content-Range.


## Единый профиль и воспроизводимая проверка #2571

Новые установки используют только `web-only`. Для подключения нужны
настройки интеграции, секрет и отдельные разрешения. Выключенное подключение
не создаёт подписку. После смены версии подключения прежняя привязка
пользователя не выдаёт доступа. Перед возобновлением приёма сообщений
администратор сверяет канал, новую версию и привязку пользователя.

- `make test-mattermost-real-peer` запускает Mattermost 11.11.0 и PostgreSQL
  17.11 во внутренней сети Docker без открытых портов. Проверяются подключение,
  запрет постороннему, TLS 1.3, уведомления в канал и лично, входящее сообщение
  по WSS, подтверждение в исходной ветке, результат после допуска, отдельная
  подписка на решения и остановка с повторным включением. В конце скрипт
  проверяет удаление своих ресурсов. Допуск владельца в этом прогоне тестовый.
- `bash scripts/tests/control-plane-postgres-test.sh '^TestBootstrapComponent$/^(human_gate_resolves_once_and_completes_root|interaction_.*)$'`
  проверяет решения и полномочия владельца на отдельной настоящей PostgreSQL.
  Сценарий `retire_obsolete_ACK` проверяет отключение до отправки, отзыв при
  действующей аренде и повторное подключение. Внешний ответ воспроизводится в оснастке.
- Запустить `bash scripts/tests/control-plane-postgres-test.sh --mattermost-connected-upgrade`
  и отдельно `bash scripts/tests/control-plane-postgres-test.sh --mattermost-absent-upgrade`.
  Две независимые базы проходят путь от 20261224000200 с остановкой на 20261228000100,
  продолжением через 20261228000200 и 20261228000250 до 20261228000300.
  В одноразовой базе проверка запрещает запись версии 20261228000400 после
  выполнения DDL и ожидает отката транзакции. Проверяются точная причина
  отказа, прежняя версия и неизменность состояния интеграции. Затем проверка
  снимает временное ограничение, доводит обновление до 20261228000400 и
  повторяет его на уже обновлённой базе. На каждом этапе сверяются целые записи
  настроек, ссылок на учётные данные, разрешений, привязок, квитанций и доставок.
  Для базы без подключения появление подключения считается ошибкой.
- `(cd tools/install && python3 -B -m unittest test_bootstrap_migration_rollout test_bootstrap_migration_custody test_bootstrap_image_upgrade)`
  проверяет обе предшествующие конфигурации с синтетическим API кластера. При
  прерывании сверить исходный подписанный пакет, его квитанции и фактическую
  версию схемы. Сохранить исходные байты, старые идентификаторы заданий и
  выполненные действия. Продолжить только при совпадении зафиксированного
  плана с текущим состоянием. После потери ответа сначала прочитать результат.
  При расхождении остановить обновление и проверить происхождение ресурсов.

Эти независимые проверки не подтверждают смену подписанного выпуска на двух
живых установках и работу всей цепочки от Control Center до внешнего сервера.
