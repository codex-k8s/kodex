---
id: ARCH-SSH-COMPOSE-1838
title: Защищённая доставка Compose через SSH
type: architecture
status: approved
owner: architect
version: 1.2.2
updated: 2027-01-01
---

# Границы поставки

Issue #1838, эпик #1830. Решение владельца, переданное manager24.10.2026:
использовать существующий integration-gateway, exact renew/fencing,
lease-bound SSH credential projection, durable remote journal/watchdog и
CP-owned merge receipt. Нового внешнего сервиса и универсального remote exec нет.
Этот документ фиксирует утверждённый контракт, а не результат его приёмки.

В штатном профиле Connection определяет один project/repository, public IP, TCP22,
непривилегированного remote user, exact host key, опубликованный loopback port и
reference-only platform secret. Actor/project/root назначает CP; config locator
и input модели не являются authority. Public IP попадает в exact /32 либо /128
environment render; неподготовленное назначение закрыто недоступно.
Для отдельного испытательного стенда согласован [план локального допуска](#одна-локальная-цель-для-испытаний-1838).
Во всех окружениях без явной операторской проекции действует прежняя граница.

# Карта сценариев

| Инициатор/операция | Полномочия и endpoint | Owner и потребитель |
| --- | --- | --- |
| Владелец создаёт connection | OIDC/CSRF + integration.manage, штатный IntegrationConnection API; secret.view в exact project | CP проверяет config/secret ownership, OCC/idempotency/audit/event; PWA читает только metadata |
| Inspect сотрудника SRE | pinned runtime grant → invoke_integration → ResolveIntegrationInvocation | CP разрешает target и источник из успешного exact merge invocation; worker читает source через отдельный GitHub credential |
| Deploy сотрудника SRE | exact inspect receipt → Human Gate одного эффекта | CP связывает merge SHA/tree/bundle/target/secret revision; SSH worker получает короткую lease и подписанный permit |
| Credential projection | mTLS + bearer + exact operation/lease/fence/generation | Secret Broker повторно спрашивает CP, читает только pinned Secret и возвращает key только worker |
| Remote effect | exact public IP + host-key pin + owner permit | forced-command helper проверяет scope, durable generation/effect и source tree, запускает фиксированный Compose |
| Результат | receipt target/SHA/digests + actual HTTP health | worker CompleteIntegrationInvocation атомарно фиксирует effect receipt/event; UI/сотрудник получают safe projection |

# Источник релиза

`ssh.compose.inspect` использует успешный CP-owned receipt реального
`github.pull_request.merge`. Project/repository, SHA и source connection
разрешаются сервером, не извлекаются из текста модели. Worker читает exact
commit/tree/blobs через api.github.com, запрещает truncated tree, symlinks,
submodules, traversal и превышение bounds. Полный source bundle и его digest
связаны с immutable inspect receipt. Deploy повторно проверяет source
connection/grant и bytes; revocation или недоступность не разрешают fallback.

`kodex-deploy.json` содержит уже готовый runtime image по digest и argv
небольшого Python/Node приложения. OCI builder и сборка на1ГБ хосте не нужны.
Helper создаёт Compose, монтируя только собственный source directory readonly
и отдельный writable state volume. Namespace/daemon Docker принадлежит
непривилегированному rootless deploy user. Bootstrap выполняется repo-owned
кодом установки, credentials и сервером управляет только root QA-агент.

## Источник GitHub с выбором репозитория (#1838, #1942)

Для чтения исходников через служебный GitHub используется только
`PROJECT_SHARED`. Для создания нужен доступ `integration.manage` к виду
ресурсов «Интеграции» в организации. Выберите GitHub и режим «Общая
сервисная учётная запись», укажите имя учётной записи и настройте ключ.
В карточке подключения нажмите «Найти доступные репозитории» и выберите
режим «Только выбранные репозитории» (`SELECTED`). Отметьте **один**
репозиторий, нажмите «Сохранить область подключения» и дождитесь повторной
проверки. Если проверка прервалась, нажмите «Проверить подключение».
После подтверждения состояния `CONNECTED` в разделе «Разрешения» до
слияния выдайте сотруднику SRE на том же подключении, где пройдёт слияние,
три операции чтения с политикой `NONE` — `github.commit.read`,
`github.repository.content.list` и `github.repository.content.read`.
Инициатору требуется действующий доступ `integration.manage` к источнику.
Отдельно проверяются его права на цель и секрет проекта.

Для `SELECTED` используйте серверный процесс `SERVER_DAG_V1`. При слиянии
Control Plane сверяет версию подключения со снимком хода, выполнившего слияние.
Изменение этой версии, в том числе при выдаче разрешений после слияния,
закрывает выпуск по прежней квитанции даже при совпадении имени репозитория.

| Переход | Что проверяет владелец и исполнитель |
| --- | --- |
| Слияние → проверка v1 либо запрос сборки APPLICATION | Control Plane читает успешную квитанцию слияния в данном проекте. В серверном процессе принятая зависимость принадлежит тому же корню и точной цели. Числовой ID и полное имя репозитория из сохранённого ввода слияния совпадают с областью операции, подключением и всеми тремя разрешениями текущего хода. |
| Выдача, продление и чтение | Владелец повторно проверяет инициатора и привязки снимка. Перед чтением коммита Integration Gateway проверяет от имени того же служебного пользователя текущую доступность в его каталоге, ID, имя и доступ на чтение через GitHub. Несовпадение или недоступность останавливает получение исходников. |
| Продолжение, статус и выкладка | Действуют прежние проверки квитанции, полномочий, совпадения исходного снимка и отдельное согласование каждой записи. Смена подключения, области, ключа или отзыв разрешения запрещают продолжение по старому снимку. Неизвестный исход требует сверки. |

`ALL_ACCESSIBLE`, выбор нескольких репозиториев и личная привязка
инициатора для этого пути недопустимы. Личный ключ требует собственного
допуска к вызову GitHub, которого аренда SSH не даёт. Исторический договор
с полями `owner` и `repository` сохраняется только для его точной версии.
Для новых снимков с областью GitHub требуется согласованное обновление
Control Plane и Integration Gateway до возобновления выдачи работ.
Сначала остановите новые выдачи и завершите старые аренды. После записи
новых снимков используйте только совместимые программы чтения.

# Матрица жизненного цикла

| Переход | Инвариант и событие/read path |
| --- | --- |
| create/resolve | CP проверяет current actor/project/root/grant и immutable input; одна owner-транзакция создаёт invocation/audit и прежний integration event |
| WAITING_APPROVAL | Exact target/release показаны владельцу; approval не меняет input либо owner |
| reject/expiry gate | Прежний terminal invocation/Gate transition; effect не запускается |
| claim | Exact workload/instance, свежие lease/fence/generation и source/secret eligibility; worker не получает owner PAT либо cluster-admin |
| renew | Та же attempt/generation, monotonically extended short expiry до фиксированного hard deadline; cancel/revoke/terminal запрещают новый permit |
| complete | Exact lease и immutable effect/input/release receipt; success требует actual health; атомарный прежний integration event/continuation |
| disconnect/worker crash/lease expiry | Write → UNKNOWN_OUTCOME; journal запрещает повтор effect; новый claim только RECOVER_READ_ONLY |
| cancel/revoke/root terminal | Owner закрывает lease; EOF/watchdog прекращает remote attempt. Возможный внешний partial effect остаётся UNKNOWN, root не оживает |
| read-only recovery | Exact owner-authorized receipt read; отсутствие ответа не доказывает отсутствие эффекта; новые mutations запрещены |
| retry | Новый intent/attempt только после разрешения предыдущего UNKNOWN; прежний effect key не меняется при неопределённом ACK |
| reboot helper/host | Устойчивый journal сохраняет reservation/fences; old permit не возобновляет Compose |
| delete/purge проекта | Прежний owner terminal/purge graph отзывает grants; произвольное удаление приложения на внешнем сервере не подразумевается |

Общая lease/operation policy других adapters не расширяется. Длинный SSH
consumer имеет собственный bounded путь и renew; старые invocations не
переинтерпретируются как SSH. Context7 отклонил авторизацию; проверены
официальные API `golang.org/x/crypto/ssh`, `ssh/knownhosts` и Docker Compose.

## Одна локальная цель для испытаний (#1838)

Решение владельца от 01.01.2027 для #1838 в составе #2593 допускает одну
выделенную локальную цель по точному IP и порту с проверкой ключа хоста.
Первый этап сохраняет **TCP 22**. Оператор явно выбирает один статический
частный IPv4 отдельной тестовой машины и её полный открытый ключ Ed25519.
Общего доступа к частным сетям нет. Порядок [подготовки профиля](../../tools/ssh-compose/README.md#единственная-локальная-цель-испытаний)
не включает настройку маршрута. Сквозная проверка из кластера имеет статус
`NOT RUN`, выпуск до подтверждения подходящей машины и пути к ней — `BLOCKED`.

### Пригодность цели

[Изолированный опыт с QEMU](../acceptance/beta4-ssh.md) подтверждает работу
Compose внутри Ubuntu 24.04 на 1 CPU и 1 ГиБ. У той машины не было сетевой
карты, клиент и sshd работали в одном госте. Другой опыт с управляемым SSH
#2156 предусматривает Secret Broker, отдельную квалификацию, TCP 2222 и
Unix-сокет QEMU. Ни один опыт не подтверждает путь от integration-gateway
к выделенной машине на TCP 22. Квалификация, учётная запись, маршрут,
ключи, допуск и ёмкость исполнения #2156 остаются самостоятельными.

Для QEMU сначала подтвердить выделенный IP на интерфейсе **самого гостя**,
маршрут только к нему из разрешённой нагрузки и соответствие фактического
слушателя. В `tools/ssh-compose/bootstrap.py` проверка `preflight` сверяет
IP с локальными адресами, ключ с sshd, версию Ubuntu, cgroup v2 и отдельный
rootless Docker с Compose. Проброс порта на чужом адресе, общий адрес узла,
один Unix-сокет и изменение проверки локальности исключены. Нужны независимые
свидетельства изоляции до преобразования адресов и на входе в гостя. Если
виден только общий исходящий IP узла и принадлежность трафика установить
нельзя, испытание останавливается. Настройка машины и её сетевого экрана
требует отдельного разрешения на выбранную цель. Допуск #1837 относится
только к назначенному в той задаче серверу.

### Единственный источник допуска

1. Сохранить `--ssh-compose-connection` и его повторяемость только для
   прежних публичных целей. В `tools/release/render-web-only.sh` предусмотреть
   отдельный необязательный вход локального испытания с контрольной суммой
   SHA-256 точных байтов. При отсутствии обоих параметров прежний результат
   рендера и проверки сохраняются. Неполная пара, второй локальный вход,
   повтор поля, неизвестное поле и несовпадение суммы останавливают рендер.
   Установщик по умолчанию ничего не включает.
2. Единственный операторский документ содержит публичные поля
   `project_ref`, `owner`, `repository`, `address`, `user`, `host_key`,
   `published_port`, `runtime_image` и явное подтверждение SSH-порта 22.
   Это ровно восемь полей области Compose и закреплённый порт. Документ
   не содержит секрета или его дескриптора. Использовать разбор и
   канонизацию `tools/ssh-compose/target.py` и `libs/go/sshcompose`.
   Все девять значений строковые. Канонический JSON содержит отсортированные
   по имени поля без пробелов между элементами и без завершающего перевода
   строки. Оператор, рендер, службы и helper сверяют одну и ту же сумму.
   Иное представление отклоняется даже при совпадении его собственной суммы.
   Существующий `target_ref` выводится из восьми полей по прежним правилам.
   Проверять все поля и порт, сокращённого идентификатора недостаточно.
   Ссылка `ssh_secret_ref` остаётся девятым полем подключения, её принадлежность,
   назначение и ревизию проверяет Control Plane (CP).
3. Из проверенных данных один раз вывести точную цель для плана установки,
   неизменяемой проекции и сетевого правила. Для CP, integration-gateway
   и проверки области в control-api-gateway достаточно одной общей
   проекции с проверяемым дайджестом, доступной контейнерам только для
   чтения. Отдельных списков по службам нет. При явном включении неверная
   проекция блокирует запуск обслуживающей реплики. Отсутствие настройки
   исключает локальную цель. На машине доверенная граница — установленная
   оператором конфигурация helper из сверенного плана. Никогда не строить
   разрешение из предъявленного подписанного разрешения, пользовательского подключения,
   решения владельца о выпуске, аргументов инструмента или обнаруженного сетевого адреса.
4. Допуск возможен только для канонического одиночного IPv4 из RFC 1918.
   Исключить пересечение с адресами Pod, Service, узлов, шлюзов, API,
   метаданных, реестра, соседних нагрузок и существующих назначений.
   Назначение, резервирование IP и отсутствие конфликтов подтверждает
   оператор по актуальной топологии до установки. Неопределённость закрывает
   путь. Отклонять DNS, CIDR во входе, диапазоны, IPv6 и IPv4-mapped для
   локального режима, loopback, link-local, multicast, специальные адреса,
   иной порт и произвольные параметры SSH. `published_port` по-прежнему
   задаёт публикацию приложения только на loopback гостя.

### Где действует проверка

[Пакет ssh-compose 1.1.0](../../contracts/integrations/v1/definitions/ssh-compose.yaml)
закрепляет `PUBLIC_IP`, `SSH_PINNED` и порт 22. Сохранить общий валидатор
`PUBLIC_IP`, старые версии, формат подключения и алгоритм идентичности.
Для точного поставляемого пакета 1.1.0 с проверенным дайджестом предусмотреть
отдельную проверку конфигурации с операторским контекстом. Она заменяет
только предикат адреса при полном совпадении локальной цели. Остальные
проверки обязательны. Сравнение по одному имени адаптера, флаг разрешения
частных адресов и повторная попытка после произвольной ошибки запрещены.
В CP сохранить `mailpolicy.ValidateAddresses` на публичной ветви. Для локальной
ветви использовать единый точный допуск в обеих точках
`ssh_compose_admission.go`, без изменения общей почтовой политики.

В `libs/go/sshcompose` прежняя проверка без допуска остаётся публичной.
Отделить разбор структуры от права на использование. Один и тот же явный
контекст точной цели нужен для конфигурации и области, подписи и проверки
permit, транспорта, запуска helper, формирования Compose и восстановления
после перезапуска. Удаление `IsPrivate` из общего `Target.Validate` открыло
бы все эти пути. Проверить также `TargetFromResourceScope` при чтении
кандидатов, решения и доказательства поставки. Просмотр истории не даёт
права на новое исполнение. Для отозванной цели сохранить безопасные
сведения об исходе без возможности принять старое решение заново.

Сетевое изменение ограничено одним дополнительным правилом для
`kodex-system` с обоими селекторами `app.kubernetes.io/name=integration-gateway`
и `app.kubernetes.io/component=integration-worker`, единственным
`ipBlock` с маской `/32` и одним TCP 22. Сверить объединение всех
применимых NetworkPolicy в итоговом окружении и реальную изоляцию.
Правило действует на уровне Pod. Право на команду определяет CP, адрес
перед соединением независимо проверяет worker. У Secret Broker, runner,
модели, прокси и других нагрузок новых сетевых разрешений нет.
Подключение в PWA не меняет сеть. Исключены динамический контроллер
разрешений, общий CONNECT, новый SSH-протокол, новая роль и новый RPC.

### Матрица жизненного цикла локального допуска

Внешние пути приведены относительно `/api/v1`. Для команд PWA действуют
прежние OIDC, CSRF, область инициатора, версия и идемпотентность операции.
Все строки описывают обязательные условия предстоящей проверки.

| Шаг и источник полномочий | Проверка у владельца состояния | Результат и наблюдение |
| --- | --- | --- |
| Оператор готовит цель, рендер и bootstrap | Сверить SHA-256 входа, полную цель, план, адрес, ключ, пользователя без root, helper и его доверие к подписи CP | Одна проекция, одно правило, ключ подписи только у CP. Нет события приложения. Сверить фактическую конфигурацию всех реплик и гостя до допуска |
| Владелец создаёт или меняет `/integration-connections`, `/integration-connections/{connectionRef}` | Gateway → `CreateIntegrationConnection` или `UpdateIntegrationConnection`. CP проверяет пакет при создании и изменении, `integration.manage`, `project.manage`, `secret.view`, резервирование секрета и точную цель | Одна штатная запись с аудитом и событием либо отказ до записи. Проверить повторное чтение и невозможность подмены при импорте |
| Владелец проверяет `/integration-connections/{connectionRef}/commands` | `TestIntegrationConnection` → `ClaimIntegrationConnectionTests` → `issueSSHComposeTestPermit`. Повторная сверка проекта, инициатора, секрета, снимка, цели, поколения и аренды | Только INSPECT без источника и записи, одна попытка до 10 с. `CompleteIntegrationConnectionTest` фиксирует результат проверки подключения |
| Выдача через `/integration-grant-candidates/*` и `/integration-connections/{connectionRef}/grants` | `ChangeIntegrationGrant`. CP повторяет проверку при поиске, выдаче и использовании. Проверить также выдачу из карточки сотрудника. Gateway сверяет область `SSH_TARGET` | Право ровно на сотрудника, проект, подключение и операцию. Событие и аудит штатной команды. Отзыв остаётся доступен при снятом локальном допуске |
| SRE, новый ход с актуальной RuntimeRevision | `invoke_integration` → `ResolveIntegrationInvocation`. CP определяет корень, проект и участника. Для `ssh.compose.inspect` с релизом нужен точный успешный merge и прежние права чтения GitHub | Обычная проверка готовности без merge не даёт права на deploy. CP сохраняет снимок, аудит и событие. Вход не выбирает адрес, ключ или команду |
| Запрос `ssh.compose.deploy` и решение владельца | CP проверяет предшественника, target, SHA и дайджесты. `/owner-gates/{gateRef}/resolution` → `ResolveOwnerGate`, только `HUMAN_EACH_EFFECT` для этого эффекта | Показать точную цель и релиз. Отказ, истечение, чужой проект или смена привязки исключают запись. Успешное решение само по себе не подтверждает выпуск |
| Получение и продление попытки | `ClaimSSHComposeInvocations`, `RenewSSHComposeInvocation`. CP заново разрешает снимок и ACL, проверяет workload, lease, fence, generation, сроки и совпадение сохранённых данных | Сохраняются короткая аренда 30 с, предел deploy 600 с и более ранние сроки. Неизменные попытка и effect key при продлении. Нет продления после отзыва |
| Выдача ключа и SSH | Worker проверяет цель до обращения за ключом и до соединения. `ProjectSSHComposeCredential` → `ResolveSSHComposeCredentialProjection` повторяет проверку CP. Только защищённый транспорт и действующая аренда | Broker выдаёт только закреплённую ревизию worker. Прямой TCP, точное имя и адрес peer, полный Ed25519 до клиентской аутентификации. Нет секрета в модели, журнале или результате |
| Исполнение и закрытие | Helper сверяет подпись, локальную цель, период действия, поколение и журнал. Только фиксированная команда. `CompleteIntegrationInvocation` повторно проверяет полномочия, снимок и квитанцию | Успех требует целевого SHA, дайджестов, поколения и health. Прежняя атомарная запись исхода и события продолжает процесс. Владелец видит историю, `GetIntegrationInvocation` остаётся источником результата |
| Разрыв после возможной записи, потеря ACK, перезапуск | `UNKNOWN_OUTCOME`, только `RECOVER_READ_ONLY` с новым поколением либо разрешённый `ssh.compose.status` по `deployment_invocation_ref` | STATUS читает тот же журнал без deploy и нового чтения исходников. При недоступной цели неопределённость сохраняется, прежнее разрешение не возобновляется |
| Отмена, отзыв прав, истечение, завершение корня | Штатное закрытие аренды, прекращение продлений, EOF и watchdog. Не выдавать разрешение после утраты допуска. Сохранить блокировку очереди при постоянном отказе | Сохранить аудит, причину и возможный неизвестный эффект. Возврат настройки не разблокирует прежнюю попытку. Удаление подключения не удаляет приложение |

Для [APPLICATION #1942](../acceptance/beta4-application-release.md) точная
цель проверяется и в `application.build`, и в `application.status`.
Сохраняются отдельное решение о сборке, подтверждение допуска образа,
источник и поток OCI. Для этого профиля `inspect_invocation_ref` указывает
на успешный `application.status`. Обычный INSPECT не заменяет квитанцию
выпуска. Локальный допуск не открывает доступ к реестру.

### Отказы, порядок поставки и проверка

| Изменение при неизменных остальных полях | Обязательный исход |
| --- | --- |
| IP сменился, включая соседний адрес той же подсети | Старая конфигурация не следует за машиной. Новый IP отвергается до выдачи полномочий и соединения. Удалить устаревшее правило до повторного назначения адреса |
| Открытый ключ в подключении изменён либо сервер на прежнем IP предъявляет другой ключ | В первом случае отказ при проверке цели. Во втором случае оборвать SSH до аутентификации и команды. Автоматического доверия новому ключу нет |
| TCP 2222, иной порт, попытка переназначить SSH через `published_port` | Отказ при разборе, сверке цели или рендера. Не должно быть сетевого обращения на другой порт |
| Допуск отсутствует, отличается в CP, gateway, helper или в итоговой сети | Блокировать активацию при расхождении. Каждая сторона независимо отклоняет несовпадающую цель. Не расширять правило и не переключаться на другое назначение |
| Чужие проект, репозиторий, пользователь, образ, секрет, устаревшие решение, ревизия, разрешение или попытка | Отказ на соответствующей границе CP. Снятие сетевого правила не заменяет закрытия уже выданной аренды |

1. До изменений сохранить отрицательные примеры на текущей версии.
   Проверить прежние публичные IPv4/IPv6, отсутствие локального входа,
   неизменность старых пакетов и #2156. Добавить отрицательные примеры из таблицы
   в соответствующих слоях Python, Go и окончательного рендера
   (`test_target.py`, `scripts/tests/ssh-compose-render-test.py`).
2. После реализации проверить одинаковый вывод цели и отказов, CP с
   одноразовым PostgreSQL (`scripts/tests/ssh-compose-postgres-test.sh`),
   нормализацию Gate и кандидатов, показ в PWA, транспорт worker с тестовым
   SSH-сервером, проверку подписи, журнал и перезапуск helper. Включить
   замену разрешения между проверкой и выдачей ключа, во время продления
   и при восстановлении. Убедиться в отсутствии второй записи.
3. Только при отдельном допуске к стенду остановить новые выдачи,
   сверить отсутствие активных попыток, установить и перечитать узкую
   конфигурацию, проверить разрешённый маршрут и изоляцию остальных
   нагрузок на контролируемых тестовых целях. Затем проверить SRE
   `gpt-6.1-sol/high` через PWA с реальным merge, решением, выпуском,
   потерей подтверждения и STATUS после адресного перезапуска. Сверить
   число эффектов, health, сохранность данных и историю.
4. При снятии допуска, смене IP или ключа остановить выдачу, закрыть
   зависимые права и попытки штатными командами, дождаться прекращения
   удалённой работы. При возможной записи сохранить UNKNOWN и журнал.
   Снять только собственное правило и проекцию, подтвердить отсутствие
   доступа и сохранность остальных путей. Новый адрес или ключ требует
   нового сверенного плана и привязки без одновременного разрешения двух
   целей. Не возвращать несовместимые версии поверх активной истории.

# Историческая контрольная точка25.10.2026

Пакет был зарегистрирован с `readiness: NOT_READY`: наличие кода не разрешает
использовать его до сквозной приёмки. Эта историческая контрольная точка сохраняет прежнюю
реализацию, а не подтверждает завершение unit. PostgreSQL component-контур
завершился `FAIL`; миграции прошли, lease/custody/concurrency полностью не
проверены. Не выполнены совмещение с
SERVER_DAG_V1 #1836 и его accepted dependency/rejoin proof, изолированная
сквозная проверка SSH/broker/worker и live-приёмка выделенного target.

Обязательная последующая проверка purpose `SSH_COMPOSE` включает запрет ENV,
attach/reveal, старые опубликованные RuntimeRevision/ENV, ротацию и гонку
binding↔reservation. При смене target/source connection, grant либо SSH
revision owner-транзакция закрывает зависимые SSH leases; RUNNING WRITE
остаётся UNKNOWN_OUTCOME. Health-test connection при активной зависимости
возвращает conflict, сохраняя текущую lease.

Compose использует `restart: no`. Boot helper запускает только существующий
container точного project/image/resources/readonly source и собственного state
volume с устойчивым SUCCEEDED/health receipt. Неопределённый старый deploy при
reboot не возобновляется. Процесс остановленного worker не является rollback
уже созданного приложения.

Bootstrap пока требует отдельной операторской проверки: preflight/apply,
частичный PENDING, readback, rollback, повторный boot и Ubuntu24 rootless
AppArmor/cgroup prerequisites. Loopback published port не является публичным
HTTP endpoint; публикация через проверенный операторский proxy остаётся
отдельным требованием приёмки целевого окружения. Код не меняет firewall.

# Передача релиза Go+SQLite: BLOCKED

Последнее уточнение владельца25.10.2026: QA приложение использует Go+SQLite,
сборка выполняется вне Ubuntu1CPU1GB; private test-repo не разрешает публичную
публикацию сервисного образа. Этот выбор не подтверждает готовность поставки.

Исполняемый путь читает только `kodex-deploy.json` в корне exact merged Git tree.
Формальный manifest: `contracts/integrations/v1/ssh-compose-release.schema.json`.
Обязательны `image` (полный OCI reference с digest), `command` (argv),
`containerPort` и `healthPath`. Image должен совпадать с owner-configured
`Target.RuntimeImage`. Приложение слушает `PORT`, пишет SQLite только под
`STATE_DIR=/state`, отдаёт HTTP200 на healthPath. `/app` — readonly source mount;
готовый Go binary в сервисном image должен находиться вне этого mount, например
`/usr/local/bin/app`. На target нет `build` и установки зависимостей.

Source bundle ограничен2MiB/256files/256KiB-file и не доставляет готовый Go
binary. Public base image не заменяет сборку и доставку binary. Для private
сервисного OCI пока отсутствуют доказанный off-host build того же merged SHA,
CP-owned provenance/readback exact image digest и lease-bound private pull
auth/custody. Helper использует фиксированный пустой Docker client config;
PAT проекта и ownerPAT на target не передаются. Публичная публикация private
кода и fallback на иной image запрещены как обход отсутствующего пути.

GitHub6.0.0 объявляет typed Actions workflow/run/job операции. Их наличие не
доказывает CI: SRE grants на эти операции не выданы и live workflow/artifact
receipt отсутствует. Этот путь допустим только для отдельной проверки build и
private delivery; он не добавлен настоящим unit. Изменение RuntimeImage также
меняет TargetRef, поэтому обновление immutable helper pin требует явной
операторской перенастройки. Автоматическая смена target либо adoption старого
bootstrap не выполняется. Фактический PDLC deploy Go+SQLite остаётся BLOCKED.

# Фактические проверки контрольной точки25.10.2026

Исходный committed checkpoint: `c01f03134d9b2afad56f1c7536d79653577f72bf`.
PG3 выполнялся на его28 изменённых/новых исходных файлах до последующих правок
документации и отдельного изменения file cap. Source manifest:
`postgres-3-source-manifest.json`, SHA256
`94dab0de7bb471d8ca23b1b30388f39524b5b8954560e28654ab0cc2dc8d152d`.
Полные локальные receipts хранятся в
`/home/s/.cache/kodex-qa-20261024/ssh-1838/`; они не содержат credentials.

| Проверка | Фактический результат |
| --- | --- |
| CP repository/app/gRPC compile; helper unit; API SSH scope/gate projection; gateway SSH release/loopback transport unit | `PASS`, `pre-pg3-checks.json`, все4 exit0 |
| StrictNamedArgs18 SSH queries/21 call sites; release manifest1 positive/7 negative | `PASS`, `pre-pg3-sql-args.json`, `release-manifest-schema.log` |
| OpenAPI/frontend codegen; frontend typecheck; service identity5 tests | `PASS`, локальные receipts до PG3 |
| Full environment render обоих профилей | `FAIL`, неизменённый baseline `backup-controller` с нулевым release revision; exact SSH /32,/128 TCP22 и CP-only signer projection assertions прошли; `environment-render4.log` |
| SSH PG1 | `FAIL`: DB adapter CHECK; forward migration расширена закрытым SSH adapter/kind, последующие migration chains прошли |
| SSH PG2 | `FAIL`: fixture передавала transport UUID в public-ref read; fixture исправлена, PG3 прошёл эту стадию |
| SSH PG3, handle95012, exit1 | `FAIL`, `postgres-3.log`: полный migration chain прошёл; write-only SAVE→VALIDATE→PUBLISH и exact completion replay прошли; остальные сценарии остановились до проверяемого lifecycle |
| PG cleanup | После каждого terminal контейнеры fixture отсутствуют; данные target/staging не использовались |
| SERVER_DAG_V1 accepted dependency/rejoin, browser, bootstrap/target/live deploy | `NOT RUN`; private Go+SQLite image delivery также `BLOCKED` |

Доказанный оставшийся production blocker: `validateSSHComposeConfiguration`
передаёт `integration.manage` цель `RESOURCE_INSTANCE/PROJECT`.
`access.Permission("integration.manage")` допускает только `INTEGRATION`,
а `access.Evaluate` отклоняет несовпадение `ResourceKinds` до любой binding.
Поэтому создание/изменение SSH connection возвращает `forbidden` и для owner.
На историческом SHA этот guard не был исправлен после PG3: разрешённый лимит трёх PG-попыток исчерпан.
Health generation/rotation/revoke/delete/old completion и обе гонки
binding↔reservation не достигнуты, их нельзя считать `PASS` либо доказательством
нарушения custody. Тест с ожидаемым conflict получил более ранний forbidden,
а не успешное принятие ранее раскрытого ключа.

Остаются отдельные границы до готовности: accepted dependency/rejoin proof
#1836 вместо одной project-bound merge связи; безопасная проекция exact merged
SHA/bundle в Human Gate; проверка read-only recovery после ротации/revocation.
Последняя — непроверенная гипотеза ограничения доступности, не доказанный
fail-open. Нужны новое решение владельца по authorization/PG и отдельная
сквозная приёмка; историческая readiness оставалась `NOT_READY`. Push/PR/deploy тогда не выполнялись.

После PG3 отдельно увеличен только bounded file cap128→256: существующий
разрешённый шаблон содержит141 blob и раньше отклонялся до приложения.
Новые синтетические fixtures полного дерева на141 и256 файлов принимаются,
257 файлов отклоняются независимо в `Bundle.Canonical` и gateway Git-tree
reader. Byte/path/blob/tree/image bounds сохранены. Полный helper unit и
узкий gateway release unit прошли последовательно, exit0 (1.970с и5.982с),
`file-cap-checks.json`. Эти unit не проверяли исправленную авторизацию:
она не изменялась. File cap и документация отличаются от source manifest PG3;
результат PG3 не переносится на последующий SHA как успешный PG-контур.

## Forwardport на SERVER_DAG_V1 (27.10.2026)

Миграция `20261027000100_ssh_compose_runtime.sql` применяется только после
`20261026001000`. Изменения003..010 не переписываются. Профиль `ssh-compose`
повторяет все schema/ACL/bundle/purge проверки predecessor010 и отдельно
проверяет purpose, bounded immutable snapshot, closed enums и guards SSH.
Операторские check/stop/readback/inspect/resume остаются штатными; результат
нового metadata proof до native запуска имеет статус `NOT RUN`.

В server DAG merge не выбирается как последний успешный вызов проекта.
Декларация DEPLOYMENT задаёт SubjectStepKey; immutable вход должен ссылаться
на accepted INTEGRATION_RECEIPT точного merge того же root и repository.
Inspect и deployment связываются с exact origin RuntimeRevision/lease/generation,
а не max generation. Все source READ grants, SSH purpose/revision, target,
image и Git object pins проверяются заново владельцем перед выдачей permit.
Обе проверки APPLICATION в environment publish и historical admission
сохраняются; SSH credential не становится переменной окружения модели.

Known-success deploy повторно не исполняется после business rejection либо
owner-approved fresh attempt. Используются существующие logical effect intent
и full execution rejoin003/009/010 с exact release/admission digest; второго
receipt registry нет. UNKNOWN допускает только STATUS/readback; итоговое
SUCCEEDED без remote receipt и health не принимается. Локальный native provider
fixture сообщает synthetic результат, а не доказывает настоящий SSH/health.
Gate показывает owner-assigned merged SHA, tree SHA, bundle SHA256 и image
в безопасном shared preview; SSH secret descriptors и private execution pins
в public Gate не выдаются. Legacy ordinary runs сохраняют прежний release key.

Source readiness `READY` означает наличие зарегистрированного typed consumer.
Это не live acceptance: до активации нужны совместимые CP/API/secret-broker/IG,
новая authority policy revision99, отдельная owner signing key custody,
pinned remote helper и проверенный exact target. Secret.purpose и новые
snapshots после записи требуют совместимого forward recovery; downgrade,
удаление purpose либо очищение истории не являются rollback. Три исторических
PG FAIL/STOP сохранены в evidence, новый план выполняет root отдельно после
review зафиксированного SHA. Настоящие SSH/Compose/модельные проверки пока
`NOT RUN`; private Go/SQLite build/provenance/pull prerequisites не подменяются
публичным base image или host shell.


## Исправление admission и сохранение Git mode

Подтверждённые source findings контрольной точки `8f29b9a50` сохраняются в
истории review. Successor проверяет canonical `integration.manage` root actor
отдельно для GitHub source connection при prepare, claim, renew и broker
projection. Owner назначает actor из root graph; payload и сохранённые agent
READ grants не заменяют это право. DEPLOY подтверждает renew перед Git release
read и повторно после него; INSPECT сначала подтверждает broker admission,
затем читает Git один раз до SSH. STATUS не читает новый release.

`admissionBlocked` и `admissionBlockReason=CURRENT_ADMISSION_DENIED` — отдельные
метаданные допуска в существующем GetIntegrationInvocation. Причина не является
provider error, receipt или доказательством отсутствия effect. Прежние state,
safeErrorCode, result, receipt, snapshot и execution generation не меняются.
В начальном профиле нет unblock/rebind: возврат полномочий не возобновляет старую
попытку. Для нового намерения нужен отдельный явный owner сценарий; текущая
реализация поддерживает только Cancel исполнения с сохранением UNKNOWN.

| Сценарий | Owner-транзакция и очередь | Consumer |
| --- | --- | --- |
| READY либо UNKNOWN, все текущие pins и ACL допустимы | Прежний claim/permit; UNKNOWN получает только STATUS | Прежний результат, marker отсутствует |
| Постоянный Forbidden/NotFound target/source/package/pins | Откат candidate savepoint, exact CAS исходного invocation, monotonic block, один audit и TURN_PROGRESS | READY немедленно возвращает attention; UNKNOWN сохраняется вместе с closed reason |
| Страница32 кандидатов полностью отклонена | COMMIT всех marker без claims; следующий poll получает следующий prefix | Это успешная пустая страница claim, не provider success |
| Blocked invocation, доступ восстановлен | Selector исключает marker до LIMIT; lease и новое поколение не выдаются | Причина остаётся видимой; автоматического повтора нет |
| Context/Unavailable/serialization/root lock contention | Marker не фиксируется; транзакция откатывается | Прежний typed transient отказ |
| Owner Cancel | Закрывает root/leases; UNKNOWN и исходный receipt не подменяются | История показывает отмену исполнения отдельно от неизвестного эффекта |
| Повреждённый marker либо неизвестная reason | Get/caster/RC закрыто отклоняют результат | Нет успешного receipt или polling READY до timeout |

Candidate savepoint начинается до target actor ACL. Marker привязан к exact
invocation/state/generation/input digest/snapshot и root; root lock берётся
NOWAIT, чтобы не ждать обратный root→invocation lock order. Claims, permanent
markers, audit и events принадлежат одной owner-транзакции. Marker исключается
до LIMIT, а не только в памяти worker. Dynamic scan не используется как замена
устойчивому progress.

Git entry100644 материализуется как0644,100755 — как0755 независимо от umask.
Mode задаётся на новом открытом descriptor. Immutable replay проверяет и bytes,
и mode без исправления существующего файла. Связь commit/tree/blob сохраняется;
symlink, иной Git mode, shell fallback и произвольное повышение прав запрещены.

Новые native fixtures создают бизнес-состояние только штатными командами:
rotate/reconnect; ограниченный root actor с отозванным source ACL; prefix32
отклонённых invocations и независимый healthy target. Проверяются atomic marker,
one audit/event, неизменность UNKNOWN и прогресс следующего poll. Отдельные
schema clones проверяют отсутствующий admission CHECK и отключённый guard.
Само наличие этих fixtures не означает их исполнения: до root native receipt
их статус `NOT RUN`. Proto codegen, module suites, browser и current011 migration
proof привязываются к окончательному SHA отдельно; исторические FAIL/STOP не
переписываются. До actual011 metadata операторский SSH predecessor010 остаётся
историческим профилем, а не готовым планом поставки после011.


Поставка successor выполняется при остановленных источниках SSH claims и без
активных SSH consumers. DDL применяется штатным отдельным checkpoint. API,
PWA и runtime-controller с пониманием marker/event поставляются до активации
нового CP/IG writer; полная совместимость подтверждается exact readback всех
реплик. Старый RC иначе продолжал бы ожидать READY, а старый API не знает
новую closed summary. После первого admission marker либо соответствующего
event возврат к несовместимому consumer не является допустимым rollback:
нужен совместимый roll-forward; marker, UNKNOWN и историю не очищают.
