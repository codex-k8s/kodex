---
id: QA-BETA4-SENTRY
title: Проверка адаптера Sentry для beta.4 через локальный HTTPS
type: acceptance
status: approved
owner: developer
version: 1.0.0
updated: 2027-01-01
---

# Проверка адаптера Sentry через локальный HTTPS

Для [#2260](https://github.com/codex-k8s/kodex/issues/2260) и
[#2593](https://github.com/codex-k8s/kodex/issues/2593) локально проверен код
`1da5cc61368086c8ff108c5be3c9766815a162de`. Результат адаптера — **PASS 52/52**.
Обращение к Sentry Cloud, запуск Sentry Self-hosted, маршруты кластера, проверка
токенов провайдера, пользовательское согласование и Control Center — **NOT RUN**.
Образ не собирался, его дайджест отсутствует. Статусы внешней проверки в
[общей матрице](beta4-operations.md) сохраняются.

## Методика и границы

В [проверках HTTPS](../../services/external/integration-gateway/internal/integration/sentry_https_test.go)
`Adapter.Execute` получает штатные определения, синтетические реквизиты,
точные входы и область ресурса. Для Cloud выбран клиент публичного API,
для Self-hosted — клиент внутреннего маршрута. Тестовый транспорт допускает
единственное имя и порт выбранной редакции, соединение ведёт на локальный
HTTPS-сервер. Проверены TLS 1.3, точное имя SNI и Host, доверие к отдельному
тестовому сертификату, Bearer, порядок запросов, метод, путь, параметры,
JSON и отсутствие неподдерживаемого заголовка идемпотентности.
Ни один запрос не покидает локальную машину. Ответы составлены из синтетических
данных по документации и исходникам Sentry. Сами сервисы Sentry,
прокси CONNECT, сетевые политики и маршрутизация DNS в проверку не входят.

Дополнительные [проверки адаптера](../../services/external/integration-gateway/internal/integration/sentry_test.go)
валидируют запросы и ответы по [описанию части внешнего API](../../contracts/integrations/providers/sentry/v1/openapi.yaml).
Проекции отбрасывают лишние поля. Квитанция связывает ключ эффекта,
хеш входа, ссылку на ресурс провайдера и SHA-256 безопасного ответа.
Здесь проверяется квитанция адаптера до её передачи в Control Plane.
Фактические разрешения сотрудника, выдачу решения и сохранение квитанции у владельца
нужно проверять в отдельном сквозном прогоне.

## Матрица

Все пакеты версии **1.0.0**. Для каждой строки обе редакции проверены
на локальном сервере. Область `HTTPS_RESOURCE` определяется подключением.
Ссылки на ресурсы в таблицах приведены без префикса `sentry-`.
При чтении политика `NONE` не отменяет проверки гранта на конкретную операцию.

### Проект

[Cloud](../../contracts/integrations/v1/definitions/sentry.yaml) и
[Self-hosted](../../contracts/integrations/v1/definitions/sentry-self-hosted.yaml).
Префикс операций `sentry.`. Обязательны выбранная организация и проект.
Политика записи по умолчанию `HUMAN_EACH_EFFECT`, отдельно допустима
`HUMAN_SCOPED`. На запись ошибки требуется `event:write` или `event:admin`,
для комментария — также текущий пользователь и подтверждение автора.
Перед действием проверяются фактические данные проекта и ошибки.

| Операция | Право | Проверяемый результат | Ссылка в квитанции | Cloud | Self-hosted |
| --- | --- | --- | --- | --- | --- |
| `project.read` | READ | Проект и организация, по запросу 24 часовых значения received | `project:ID` | PASS | PASS |
| `issue.list` | READ | Список, поисковое условие, следующая страница | `project:ID` | PASS | PASS |
| `issue.read` | READ | Ошибка выбранного проекта | `issue:ID` | PASS | PASS |
| `event.read` | READ | Событие и ограниченная диагностика без содержимого локальных переменных | `event:ID` | PASS | PASS |
| `issue.status.update` | WRITE | Один PUT, подтверждён заданный статус | `issue:ID` | PASS | PASS |
| `issue.event.list` | READ | События с точным идентификатором ошибки и проекта | `issue:ID` | PASS | PASS |
| `issue.comment.list` | READ | Идентификаторы и текст комментариев | `issue:ID` | PASS | PASS |
| `issue.comment.create` | WRITE | Один POST, совпали автор и текст | `comment:ID` | PASS | PASS |
| `issue.assignment.update` | WRITE | Один PUT, пользователь, команда или явное снятие назначения | `issue:ID` | PASS | PASS |
| `release.list` | READ | Выпуски выбранного проекта | `project:ID` | PASS | PASS |
| `release.read` | READ | Версия и статус, без метаданных других проектов | `release:version` | PASS | PASS |
| `alert.list` | READ | Оповещения только одного проекта | `project:ID` | PASS | PASS |
| `alert.read` | READ | Проверка области до чтения оповещения | `alert:ID` | PASS | PASS |

### Организация

[Cloud](../../contracts/integrations/v1/definitions/sentry-organization.yaml) и
[Self-hosted](../../contracts/integrations/v1/definitions/sentry-self-hosted-organization.yaml).
Префикс операций `sentry.organization.`. Нужно отдельное подключение
к организации и отдельный грант. Все записи и удаление требуют
`HUMAN_EACH_EFFECT`. Проверка текущих полномочий адаптера для выпуска
допускает `project:releases`, `project:write`, `project:admin` либо `org:ci`.
Для оповещений адаптер следует [карте методов Sentry](https://github.com/getsentry/sentry/blob/26.12.2/src/sentry/workflow_engine/endpoints/organization_workflow_index.py#L131-L137)
с `alerts:write`, `org:read`, `org:write` или `org:admin`.
Sentry дополнительно проверяет доступ к объектам. Право на запись
не гарантирует доступ ко всем предварительным GET и последующей сверке.
Для пробного подключения следует отдельно проверить чтение организации,
проектов, выпусков и оповещений по [таблице полномочий Sentry](https://docs.sentry.io/api/permissions/).

| Операция | Право | Проверяемый результат | Ссылка в квитанции | Cloud | Self-hosted |
| --- | --- | --- | --- | --- | --- |
| `read` | READ | Идентичность организации | `organization:ID` | PASS | PASS |
| `project.list` | READ | Страница проектов | `organization:ID` | PASS | PASS |
| `release.list` | READ | Страница выпусков с проектами | `organization:ID` | PASS | PASS |
| `release.read` | READ | Точная версия и состав проектов | `release:orgID:version` | PASS | PASS |
| `release.create` | WRITE | Один POST, статус, ссылка на ревизию, ID и имя проекта, ответы 201 и 208 | `release:orgID:version` | PASS | PASS |
| `release.update` | WRITE | Предварительный GET, один PUT и проверка ответа | `release:orgID:version` | PASS | PASS |
| `alert.list` | READ | Страница оповещений и области проектов | `organization:ID` | PASS | PASS |
| `alert.read` | READ | Оповещение и полная область проектов | `alert:ID` | PASS | PASS |
| `detector.list` | READ | Мониторы, для каждого явная область | `organization:ID` | PASS | PASS |
| `detector.read` | READ | Точный монитор и проект либо явный null | `detector:ID` | PASS | PASS |
| `alert.create` | WRITE | Проверка монитора, один POST, получатель и повторное чтение области | `alert:ID` | PASS | PASS |
| `alert.update` | WRITE | Чтение области, один PUT, подтверждение параметров и области | `alert:ID` | PASS | PASS |
| `alert.delete` | DESTRUCTIVE | Один DELETE и пустой 204 подтверждают принятие запроса удаления | `alert:ID` | PASS | PASS |

## Исправления и отказы

- В ответах оповещений Sentry сериализует поля `targetType`,
  `targetIdentifier` и `fallthroughType` в camelCase. Предыдущая проверка
  ожидала snake_case и после действительной записи могла сообщить
  `UNKNOWN`. Исправлены запрос, ответ и локальное описание внешнего API.
  Ответы допускают служебные поля Sentry, включая идентификаторы условий
  и действий. Выбранные монитор, условие, адресат и частота сверяются.
- Список событий сверяет `groupID`, проект и формат ключа события.
  Снятие назначения подтверждается явным `assignedTo: null`.
  Пропуск `projectId` монитора приводит к отказу. Область всех проектов
  подтверждает только явный null.
- Для создания выпуска проверяются идентификатор и имя проекта
  из предварительного чтения. Ответ 208 для существующей версии проверяется
  так же, как 201. Ответ 202 не подтверждает завершение записи.
- **116** сценариев отказа включают 403 на каждой из 52 операций.
  Для всех 16 записей дополнительно проверены обрыв соединения после отправки,
  202, 429 и 503. В случаях обрыва, 202 и 503 результат неопределён,
  при 403 и 429 возвращается отказ с безопасным статусом. `Recover`
  не отправляет второго запроса и не выдаёт квитанцию.
- **44** дополнительных сценария включают 401, отсутствие автора и нужных
  полномочий, подсчёты, продолжение списка, разные формы назначения
  и адресатов, несовпадение проекта или ошибки и недоступность области.
  Если после записи нельзя прочитать область, результат остаётся неопределённым.

## Проверенные источники и ограничения

Context7 `/getsentry/sentry-docs` использован для сверки общих правил API
и доступа к ошибке. Конкретные форматы проверены по официальным материалам.

- [Текущие полномочия](https://docs.sentry.io/api/users/retrieve-the-current-credentials/),
  [страницы результатов](https://docs.sentry.io/api/pagination/),
  [организация](https://docs.sentry.io/api/organizations/retrieve-an-organization/),
  [список проектов](https://docs.sentry.io/api/organizations/list-an-organizations-projects/),
  [проект](https://docs.sentry.io/api/projects/retrieve-a-project/),
  [подсчёты](https://docs.sentry.io/api/projects/retrieve-event-counts-for-a-project/).
- [Список ошибок проекта](https://docs.sentry.io/api/events/list-a-projects-issues/)
  имеет статус deprecated. [Ошибка](https://docs.sentry.io/api/events/retrieve-an-issue/),
  [изменение](https://docs.sentry.io/api/events/update-an-issue/),
  [события](https://docs.sentry.io/api/events/list-an-issues-events/),
  [событие](https://docs.sentry.io/api/events/retrieve-an-event-for-a-project/),
  [комментарии](https://docs.sentry.io/api/events/list-an-issues-comments/),
  [добавление комментария](https://docs.sentry.io/api/events/add-a-comment-to-an-issue/).
- [Выпуски проекта](https://docs.sentry.io/api/releases/list-a-projects-releases/),
  [выпуски организации](https://docs.sentry.io/api/releases/list-an-organizations-releases/),
  [версия](https://docs.sentry.io/api/releases/retrieve-an-organizations-release/),
  [создание](https://docs.sentry.io/api/releases/create-a-new-release-for-an-organization/),
  [обновление](https://docs.sentry.io/api/releases/update-an-organizations-release/).
- [Мониторы](https://docs.sentry.io/api/monitors/fetch-an-organizations-monitors/),
  [монитор](https://docs.sentry.io/api/monitors/fetch-a-monitor/),
  [список оповещений](https://docs.sentry.io/api/monitors/fetch-alerts/),
  [получение](https://docs.sentry.io/api/monitors/fetch-an-alert/),
  [создание](https://docs.sentry.io/api/monitors/create-an-alert-for-an-organization/),
  [изменение](https://docs.sentry.io/api/monitors/update-an-alert-by-id/),
  [удаление](https://docs.sentry.io/api/monitors/delete-an-alert/).

Сверены исходники из [26.10.1](https://github.com/getsentry/sentry/tree/26.10.1/src/sentry)
и [26.12.2](https://github.com/getsentry/sentry/tree/26.12.2/src/sentry).
Для оповещений проверены сериализаторы
[26.10.1](https://github.com/getsentry/sentry/blob/26.10.1/src/sentry/workflow_engine/endpoints/serializers/action_serializer.py)
и [26.12.2](https://github.com/getsentry/sentry/blob/26.12.2/src/sentry/workflow_engine/endpoints/serializers/action_serializer.py),
[обработка данных действия](https://github.com/getsentry/sentry/blob/26.12.2/src/sentry/workflow_engine/types.py#L303-L309)
и [преобразование полей запроса](https://github.com/getsentry/sentry/blob/26.12.2/src/sentry/api/serializers/rest_framework/base.py#L105-L122).

[Комментарии в 26.10.1](https://github.com/getsentry/sentry/blob/26.10.1/src/sentry/issues/endpoints/group_notes.py)
помечены PRIVATE, в [26.12.2](https://github.com/getsentry/sentry/blob/26.12.2/src/sentry/issues/endpoints/group_notes.py)
они PUBLIC. [Чтение версии выпуска внутри проекта](https://github.com/getsentry/sentry/blob/26.12.2/src/sentry/releases/endpoints/project_release_details.py)
и [область оповещения](https://github.com/getsentry/sentry/blob/26.12.2/src/sentry/workflow_engine/endpoints/organization_workflow_project_scope.py)
остаются PRIVATE в обеих проверенных версиях Self-hosted. Доступность этих маршрутов
и соответствующих функций Cloud нужно проверить на выбранной установке.
При отказе сверки адаптер не переходит на более широкий маршрут.

## Повторение

Из чистого архива указанного коммита, Go 1.26.12, `GOMAXPROCS=2`.
Следующие локальные проверки прошли.

```sh
export GOMAXPROCS=2
(
  cd services/external/integration-gateway
  go test -p 2 ./internal/integration -run '^TestSentry' -count=1 -v
  go test -p 2 -race ./internal/integration -run '^TestSentryHTTPS' -count=1
  go vet -p 2 ./internal/integration
)
(cd libs/go/integrationpackage && go test -p 2 . -run 'Sentry' -count=1 -v)
```

Для отдельной живой приёмки нужны изолированный проект с синтетическими
событиями, доступный монитор, получатели без внешней рассылки, проверенные
маршруты и отдельные подключения и решения владельца. Зафиксировать точные
версии образов, область, наблюдаемое состояние до и после каждого эффекта,
квитанцию Control Plane и результаты чтения после перезагрузки интерфейса.
При потере ответа сначала сверить состояние в Sentry. Повторять запись
без доказательства отсутствия эффекта нельзя.
