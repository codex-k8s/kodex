---
id: RUN-INT-SERVER-2029
title: Опциональные Server/DC-профили Jira и Confluence
type: operations
status: approved
owner: backend
version: 1.3.2
updated: 2026-12-30
---

# Опциональный Server/DC

Источник: [#2029](https://github.com/codex-k8s/kodex/issues/2029), в составе
приёмки [#1830](https://github.com/codex-k8s/kodex/issues/1830).
`jira-server-dc@1.6.0` и `confluence-server-dc@1.7.0` — отдельные определения
ограниченной первой вертикали. Существующие `jira` и `confluence` используют
Cloud API и сохраняют прежние версии, digests и поведение. Тип размещения
выбирает владелец подключения; ошибочный endpoint не переключает его молча.

## Контракты и происхождение

Спецификации находятся в `contracts/integrations/providers/<key>/v1/openapi.yaml`.
Это самостоятельно описанный поднабор по официальной документации
[Jira 9.12.8 REST v2](https://docs.atlassian.com/software/jira/docs/api/REST/9.12.8/)
и [Confluence 8.5.9 REST v1](https://docs.atlassian.com/ConfluenceServer/rest/8.5.9/).
Официальная полная OpenAPI-схема не заявляется и не копируется. Примеры
синтетические; `x-kodex-provenance` фиксирует происхождение и покрытие.
Совместимость других версий и особенности конкретных лицензий требуют
отдельной проверки. Контракты не дают прав и не включают arbitrary HTTP tool.

Оба OpenAPI проверяются `kin-openapi@v0.149.0` с запретом внешних `$ref` и
бюджетом 256 KiB. Синтетические HTTP-прогоны сверяют реальные native requests
и responses со спецификациями. Типизированные packages в
`contracts/integrations/v1/definitions` отдельно фиксируют capabilities,
scope, risk, Human Gate, output и retry policy; shipped registry генерируется
штатным `make gen-integration-packages`.

| Definition | Операции и provider endpoints |
| --- | --- |
| `jira-server-dc` | `identity.read`: GET `/rest/api/2/myself`; `project.read`: GET `/rest/api/2/project/{key}`; `issue.search`: GET `/rest/api/2/search`; `issue.read`: GET `/rest/api/2/issue/{key}`; `issue.description.update`: GET `/rest/api/2/mypermissions`, GET `/rest/api/2/issue/{key}/editmeta`, PUT `/rest/api/2/issue/{id}` и повторное чтение; `issue.create`: POST `/rest/api/2/issue`; `issue.comment.list/write`: GET/POST `/rest/api/2/issue/{key}/comment`; `issue.comment.read`: GET `/rest/api/2/issue/{key}/comment/{id}`; `issue.transition.list/apply`: GET/POST `/rest/api/2/issue/{key}/transitions` |
| `confluence-server-dc` | `identity.read`: GET `/rest/api/user/current`; `space.read`: GET `/rest/api/space/{key}`; `page.search`: GET `/rest/api/content`; `page.read`: GET `/rest/api/content/{id}`; `page.create` и `page.comment.create`: POST `/rest/api/content` с типизированными вариантами; `page.update`: PUT `/rest/api/content/{id}`; `page.comment.list`: GET `/rest/api/content/{id}/child/comment` |

Все operation keys имеют соответствующий префикс `jira.` либо `confluence.`.
Вызов может включать несколько фиксированных GET для проверки scope или
поиска прежнего эффекта перед единственной записью. Поднабор не включает
attachments, удаление, произвольный JQL/CQL, произвольные дополнительные поля Jira,
transition screens с обязательными полями, archived/draft pages и обход
нестандартных plugin endpoints. Успешный identity/health GET не доказывает
write permission и не обещает поддержку всего API.

## Настройка

`base_url` — HTTPS origin, например `https://tracker.example.invalid`, без
пути, userinfo, query или fragment. Обязательный `context_path` — `/` для
корня либо явно заданный `/tracker`/`/docs` без завершающего slash. Запрещены
traversal, escaped separators, query и вложенная authority. Контекст добавляет
native adapter перед фиксированным REST path и включает в exact resource scope:

- Jira: `base_url`, `context_path`, `project_key`; дополнительно настроен
  `issue_type`, доступный текущей credential. Поддерживается обычный ключ
  проекта из заглавных букв, цифр и `_`, начинающийся с буквы.
- Confluence: `base_url`, `context_path`, `space_key`; числовой Cloud
  `space_id` не подставляется вместо Server space key.

Credential хранится прежним secret backend, с точным revision/UID/digest.
`auth_scheme=BEARER` использует разрешённый PAT. `BASIC` требует явного
`username`; он может не быть email. Токен/пароль не является configuration
field, не возвращается пользователю и не попадает в provider URL.
Профиль не меняет credential ownership: персональный binding и launch
preflight продолжают принадлежать control-plane. Нового общего ключа нет.

Оператор материализует только согласованный exact FQDN в egress policy,
доверенную CA и прежний защищённый secret transport. Redirect, plaintext,
`insecureSkipVerify`, IP literal и произвольный внешний `$ref` не разрешаются.
Provider next links никогда не становятся HTTP destination.

## Многострочный текст ответа

В `jira.issue.read` поле `description` и в `confluence.page.read` поле `body`
возвращаются с каноническими окончаниями строк LF: парные CRLF заменяются на LF
перед прежней проверкой capability output и вычислением response digest.
Обычный LF, Unicode и содержимое текста сохраняются. Одиночный CR, NUL,
превышение размера и неверные идентификаторы по-прежнему закрыто отклоняются.
Нормализация не применяется к URL, HTTP headers, input, source state либо
сырой странице для write reconciliation; версия, marker и сравнение исходного
body перед записью используют прежние значения.

Это совместимость текстовой проекции ([#2071](https://github.com/codex-k8s/kodex/issues/2071)),
а не новый endpoint или дополнительное разрешение. Синтетические проверки
выполняют `Adapter.Execute` для обоих профилей, проверяют receipt digest,
неизменный input/effect, CRLF/LF, Unicode, empty, NUL, одиночный CR, размер
и отказ для чужого project/space до повторного storage fetch.

## Authority и жизненный цикл

Путь остаётся прежним: root initiator и активная runtime revision → managed
MCP → control-plane проверяет identity/tenant, connection/capability/grant и
Human Gate → назначает immutable input/effect/lease → generated protected
claim → gateway проверяет exact definition/version/digest, scope и input до
чтения credential → фиксированный provider API → bounded typed output и
receipt → owner completion/audit → исходный сотрудник.
Ключи из prompt, OpenAPI и provider response не назначают authority.
Авторитетные состояние invocation, журнал, квитанции и recovery принадлежат
control-plane. Миграция `20261125000100` добавляет точные операции к проверке
персональных credentials. Создание страницы и комментария ограничено
настроенным пространством и действующей политикой подтверждения.

| Сценарий | Поведение |
| --- | --- |
| Чтение | Bounded retries только прежних временных transport/429/502/503/504; 401/403/404 и неверный ответ не повторяются как временная недоступность |
| Пагинация | `limit` 1–50 для поиска, 1–20 для комментариев. `cursor` — каноническое смещение 0–10000. Шлюз отклоняет противоречивые метаданные; каждый запрос страницы читает текущий ответ провайдера |
| Jira search | Можно перечислить задачи проекта или задать `text`, `assignee_username` либо оба фильтра. Шлюз экранирует значения и фиксирует проект в JQL |
| Confluence search | Можно перечислить страницы пространства или передать точный `title` |
| Комментарии | Jira выдаёт видимые комментарии задачи. Confluence выдаёт комментарии верхнего уровня под текущей страницей и принимает обычный текст при создании. При неполной квитанции Confluence дополнительный GET проверяет ID, страницу и маркер эффекта |
| Scope | Jira проверяет фактический project issue перед записью. Confluence проверяет metadata до storage fetch, затем повторно проверяет space/current/version в body response |
| Jira transition | Только ID из текущего доступного списка, без дополнительных обязательных полей; иначе отказ до POST |
| Jira create | Поиск exact effect label, project и прежнего summary/description; совпавший эффект возвращается без POST, неоднозначный результат закрыто отклоняется |
| Confluence create | Проверяется parent space, затем точный title/body/parent и hash marker эффекта; совпавшая страница читается без POST |
| Confluence update | Exact page space, `expected_version` и следующая версия; совпавший body/title/marker на следующей версии читается без PUT; конфликт закрывается до PUT либо provider 409 |
| Неопределённая запись | Не более одной mutation attempt, без HTTP transport replay. Потеря ответа, timeout/cancel после отправки, 5xx или неверный success остаются UNKNOWN; успешный эффект задним числом не отменяется |
| Cancel/revoke/delegation | Прежние owner lifecycle и root initiator; preflight не заменяет повторную проверку перед вызовом и не продлевает grant |
| `RECOVER_READ_ONLY` | Jira create/comment/description и Confluence page create/update поддерживают адресную сверку. Для комментария Confluence без подтверждённой квитанции сохраняется UNKNOWN. Оператор сверяет комментарии страницы перед дальнейшим решением |

Create-marker — дополнительная проверка при допустимом исполнении, а не
внешняя атомарная idempotency гарантия. Она не разрешает перевод UNKNOWN в
READY, параллельный повтор create, смену effect key или ручное редактирование
owner state. Изменение/нормализация marker провайдером может потребовать
ручного решения; отсутствие подтверждения не становится PASS.

## Согласование описания Jira Server/DC

Для [#2537](https://github.com/codex-k8s/kodex/issues/2537) используется
профиль OpenAPI `1.5.0` по [Jira 9.12.8 REST v2](https://docs.atlassian.com/software/jira/docs/api/REST/9.12.8/).
Миграция `20261230000200` сохраняет старые наборы прав. Новому подключению
с конкретным `project_key` администратор явно задаёт `description_renderer=WIKI`
и `description_limit` в единицах UTF-16 после проверки редактора и предела
на этом экземпляре. Общая область `INSTANCE` не поддерживается для изменения
описания. Отдельно выдайте сотруднику чтение `jira.issue.read` и запись
`jira.issue.description.update` с обязательным `HUMAN_EACH_EFFECT`.
Для персонального режима профиль `JIRA_SERVER_DESCRIPTION_WRITE_V1`
связан с проверенной учётной записью инициатора. Права на изменение
конкретного объекта проверяются и для общего ключа.

| Действие | Проверки и результат |
| --- | --- |
| Подготовка источника | Сотрудник вызывает `jira.issue.read` с ключом задачи и `for_description_update=true`. Шлюз проверяет `GET /mypermissions?issueKey=…` для `EDIT_ISSUES` и `GET /issue/{key}/editmeta` для системного строкового поля `description` с операцией `set`. Если Jira указала редактор, требуется `wiki-renderer`. Из двух ограничений длины применяется меньшее. Затем `GET /issue/{key}` возвращает исходную редакцию. |
| Запрос решения | Сотрудник передаёт через MCP только `issue_key`, `source_receipt_ref` и `description_wiki`. Сервис управления разрешает квитанцию успешного чтения в том же запуске, для того же сотрудника, подключения, проекта и действующего разрешения. Он привязывает ID, ключ, `updated`, исходный текст, его SHA-256 и предложение к одному неизменяемому вызову. |
| Решение | В «Решениях» видны цель и оба полных текста. Переход через `ResolveOwnerGate` требует полномочий и актуальной версии. До подтверждения выдачи нет. Отказ завершает вызов как `REJECTED` без квитанции записи. Другая редакция требует собственного решения. |
| Исполнение | После одобрения действуют штатные проверки полномочий, выдачи задания и допуска к ключу. Шлюз вновь проверяет `EDIT_ISSUES`, `editmeta`, проект, ключ, числовой ID, `updated`, текст и его исходный SHA-256. При расхождении запись не начинается. Для новой редакции нужны повторное чтение и отдельное согласование. |
| Запись и квитанция | Единственный `PUT /issue/{id}` содержит только `fields.description` и служебную метку в `historyMetadata`. Метка не вставляется в текст. После ответа шлюз читает задачу повторно и сверяет новую редакцию. Сервис сохраняет квитанцию с ключом эффекта, ID, временем и SHA-256, фиксирует завершение в журнале и возвращает результат инициатору. |
| Потеря ответа | `RECOVER_READ_ONLY` делает только GET. Требуется более новая редакция с точным текстом и ровно одна запись в `expand=changelog` с тем же автором из `/myself`, изменением только описания и меткой `kodex.jira.description.v1` с тем же `extraData.effectKey`. Если Jira не сохраняет или не отдаёт метку, результат остаётся `UNKNOWN`. До сверки вручную повторять запись нельзя. |

При сверке потерянного ответа шлюз проверяет полноту истории. Начало
`startAt` должно быть нулевым, а `total` — совпадать с числом элементов
`histories`. Если указан `maxResults`, он не может быть меньше этого числа.
Время помеченной правки должно быть позже исходной редакции и не позже
редакции контрольного чтения. В записи обязательны исходное значение
`fromString` и результат `toString`. Допустим явный `null` в значении
пустого исходного описания. При сравнении переводов строк CRLF и LF
равнозначны. Неполная страница, отсутствие данных, дубликат метки
или несовпадение любого текста оставляют результат неизвестным.
Сверьте историю с владельцем проекта. Не отправляйте ещё один PUT.

При подготовке изменения шлюз записывает в квитанцию чтения
`provider_effect_ref=jira-description-source:<ключ задачи>:<предел UTF-16>`.
Последний компонент — меньшее из `description_limit` и возвращённого
редактором `maxLength`. Если Jira не указала `maxLength`, действует
`description_limit`. Сервис проверяет ключ и предел из квитанции до создания
решения. При смене настроек учитывается также текущее ограничение подключения.
Обычная или старая квитанция без предела не подходит. Повторите чтение с
`for_description_update=true`. Если Jira уменьшила предел за время ожидания,
повторная проверка не разрешит отправить слишком длинный текст.

Предложение ограничено 16 384 байтами UTF-8, исходный текст — 32 768 байтами.
Служебное экранирование HTML в JSON не сокращает эти пределы. Полный ответ
чтения задачи с выбранными полями ограничен 256 КиБ. Проекция результата
с метаданными в квитанции, включая обязательное экранирование JSON, должна
поместиться в 64 КиБ. При превышении чтение завершается ошибкой без обрезки.
Для отображения исходной редакции CRLF заменяется на LF, а SHA-256 вычисляется
до такой замены. Новый текст передаётся без преобразований в Jira Wiki.
Оформите ссылку как `[Документ|https://example.invalid]`, список как `* Пункт`,
таблицу как `||Заголовок||` и `|Значение|`. Автоматического преобразования
Markdown нет. Пустое предложение, HTML, макросы и известные несовместимые
конструкции Markdown отклоняются. Если смысл или формат нельзя сохранить,
остановитесь до согласования. Рекомендации к подзадачам оставьте в чате.

API этой версии не документирует атомарное условие записи по `updated`.
Между последним GET и PUT возможна конкурентная правка. При проверке исключите
параллельное редактирование в этот короткий промежуток. На отдельной тестовой
задаче измените описание во время ожидания решения и убедитесь в отказе до PUT.
Затем повторите подготовку, проверьте отказ владельца и отзыв `EDIT_ISSUES`.
Для успешного случая верните права, запросите новое согласование у сотрудника,
сверьте оба текста в «Решениях», подтвердите и откройте результат в Jira.
Проверьте тему, статус, список подзадач, комментарии и единственную запись
в истории после повторного открытия решения.

## Область инстанса

Явная конфигурация `scope_kind: INSTANCE` позволяет использовать ресурсы,
видимые ключу на настроенном сервере. В этом режиме не задают `project_key` или
`space_key` в подключении. Обычный поиск работает без фильтра, а для поиска
в конкретном проекте или пространстве агент передаёт соответствующий ключ
отдельным полем. Чтение по номеру страницы или ключу задачи сохраняет проверку
соответствия ответа фактическому объекту. Если ввод для чтения метаданных
проекта или пространства пуст, возвращается первый видимый объект.

Для записи в режиме инстанса нужна политика `HUMAN_EACH_EFFECT`. Владелец видит
ключ задачи Jira либо точные координаты проекта и тип новой задачи. Для записи
в Confluence во вводе указывают ключ пространства и применимый ID страницы.
Шлюз проверяет разрешения ключа и фактическую цель перед отправкой. Подключения,
закреплённые за предыдущими выпусками, сохраняют исходный контракт.

## Доставка, проверка, возврат

Нужен совместимый immutable release как минимум control-plane (shipped
registry) и всех replicas integration-gateway (registry и handlers). Не
выдавать новые capabilities до завершения rollout всех consumers; старый
gateway не должен получить новое определение. Использовать штатный release
lock с source SHA/image digest; файлы или shell patches внутри Pod не нужны.
Конфигурация окружения и secret refs принадлежат приватному deployment repo.

Локально выполнить `make check-integration-package-codegen`, тесты
`libs/go/integrationpackage`, полный `go test -race ./...` и `go vet ./...`
в модуле gateway. Результаты и точный SHA перечисляются в PR отдельно от
живой приёмки; наличие сценариев в этом документе не означает PASS.
`scripts/tests/control-plane-postgres-test.sh '^TestAtlassianServerDefinitionsComponent$'`
проверяет registration и сохранение точных pins/context в отдельной disposable
PostgreSQL, отсутствие у нового подключения credentials/grants и отказ без
явного context. Это не создаёт provider effect и не заменяет живую приёмку.

Ручная приёмка в выделенном synthetic project/space: создать Connection
выбранного Server/DC definition, настроить личную credential, ограниченный
grant и сотрудника. Через сотрудника прочитать identity и разрешённый
project/space, поиск с несколькими страницами, exact issue/page. Через Human
Gate создать одну тестовую задачу, комментарий и допустимый transition;
создать и обновить одну тестовую страницу с exact version. Сверить provider
readback, invocation/receipt/audit и ответ сотрудника, отдельно 401/403/404,
отозванный ключ, чужой project/space и конфликт версии. Не проверять отказ
разрушением реальных данных. Прямой curl и synthetic fixture не заменяют
этот installed end-to-end путь.

Возврат — сначала закрыть новые grants/запуски и дождаться либо адресно
сверить незавершённые effects штатным lifecycle, затем вернуть совместимые
image pins. Не удалять connections, secrets, receipts или историю ради
rollback. Новых schema migrations нет; наличие новых pinned definitions
не делает старый binary совместимым с их исполнением. Cloud connections
не перенастраиваются автоматически.

Ограниченные optional поля создания Jira1.1.0, переход035 и сохранение точных
старых pins описаны отдельно в [#2038](jira-create-fields-2038.md).
