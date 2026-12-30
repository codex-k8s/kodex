---
id: QA-BETA4-GITHUB
title: Проверки GitHub для beta.4
type: acceptance
status: approved
owner: developer
version: 1.0.0
updated: 2026-12-31
---

# Проверки GitHub для beta.4

Для [#2593](https://github.com/codex-k8s/kodex/issues/2593) локально проверена
ревизия `95faf57d5fd51b29af21cb4b86b095eaf43b428f` с [пакетом GitHub
6.8.0](../../contracts/integrations/v1/definitions/github.yaml). Приёмку через
Control Center и живую запись в `codex-k8s/test-repo` этим прогоном не выполняли.
Статусы прежних выпусков относятся только к их собственным ревизиям.

## Что проверено

| Задача | Результат локальной проверки | Живой сценарий beta.4 |
| --- | --- | --- |
| [#1858](https://github.com/codex-k8s/kodex/issues/1858) | PASS. Обновление 65 537, 86 960 и 262 144 байт, точные ветка, путь, исходный SHA объекта, байты и SHA-256, одна запись и квитанция `github-commit:` с хешем результата | NOT RUN. После явного решения обновить существующий документ и сопоставить все страницы с исходным SHA-256 |
| [#1859](https://github.com/codex-k8s/kodex/issues/1859) | PASS в локальном Git по HTTPS. 108 файлов, один родитель и один коммит, исходная ветка и посторонний файл сохранены. Сверка из отдельного рабочего каталога, отказ при неверном родителе, отсутствующей ветке и попытке заменить предложение | NOT RUN. Нужны проверенные файлы, отдельное решение по всему манифесту, сверка опубликованной ветки и восстановление после потери подтверждения |
| [#1976](https://github.com/codex-k8s/kodex/issues/1976) | PASS с ответами в памяти. Создание, чтение и список рецензий, ID больше 32 бит, текст, состояние, SHA и ссылка. Подмена ссылки или результата после POST оставляет исход неизвестным без второй записи | NOT RUN. Нужен один COMMENT сотрудника в разрешённом PR, затем чтение, сверка ссылки, SHA, текста и квитанции в CLEAN-артефакте |
| [#1967](https://github.com/codex-k8s/kodex/issues/1967) | PASS для запрета NONE на запись в 6.8.0 и неизменяемых правил прежних версий. Полный сценарий из исходной постановки не подтверждён | NOT RUN. Для повторного действия внутри согласованной области требуется проверить сохранение решения и отсутствие лишнего Gate |

До исправления #1858 запросы с неверным Base64 и превышением 256 КиБ в
профиле с выбором репозитория вызывали три чтения GitHub. Декодер принимал
перенос строки в Base64 и передавал содержимое на запись. Теперь адаптер
проверяет эти случаи до первого обращения к провайдеру. Варианты 262 144 и
262 145 байт имеют одну длину Base64, поэтому сравниваются и декодированные
байты. Для допустимых данных в 6.8.0 остаются три обязательных чтения
пользователя, членства и репозитория, затем ровно один PUT. В 6.4.0
выполняется один PUT. Для недопустимых данных число запросов равно нулю.
Сохранены ограничения создания файла 24 КиБ, суженного определения 24 КиБ
и безопасного ответа 64 КиБ.

## Разрешения и воспроизведение

Для проверки выбрать личное подключение `INITIATOR_REQUIRED`. Использовать
только служебную учётную запись разработки и ключ с доступом к единственному
тестовому репозиторию. До выдачи прав получить страницу доступных
репозиториев и сохранить `SELECTED` с точной парой ID и
`codex-k8s/test-repo`. Повторно проверить личное подключение после изменения
конфигурации. Чтение [списка репозиториев](https://docs.github.com/en/rest/repos/repos#list-repositories-for-the-authenticated-user)
требует Metadata read и само по себе не подтверждает права записи.

| Получатель | Действия в Kodex | Требования провайдера и решения в Kodex |
| --- | --- | --- |
| Разработчик | `github.repository.content.read`, `github.branch.read`, `github.commit.read`, `github.repository.content.update` | [Contents write](https://docs.github.com/en/rest/repos/contents#create-or-update-file-contents), текущий push. Для #1858 выбрать HUMAN_EACH_EFFECT и подтвердить один документ в рабочей ветке |
| Разработчик с проверенным пакетом | `github.repository.bundle.publish` | Contents write и push. Только HUMAN_EACH_EFFECT для точной базы, файлов и новой ветки предложения. Создание PR требует отдельной операции |
| Рецензент | `github.pull_request.read`, `github.pull_request.review.create`, `github.pull_request.review.read`, `github.pull_request.review.list` | [Pull requests write](https://docs.github.com/en/rest/pulls/reviews#create-a-review-for-a-pull-request). Согласовать COMMENT по одному репозиторию, номеру PR и событию, проверить SHA рассматриваемой версии. Отдельно дать создание артефакта Kodex |
| Поддержка | Чтение обращения, `github.issue.comment.create`, `github.issue.create` | [Issues write](https://docs.github.com/en/rest/issues/issues#create-an-issue). Для ответа область включает номер исходной задачи. Отдельный живой сценарий ведётся в #1978 |

Согласование рецензии относится к действию сотрудника. Оно не означает
GitHub APPROVE или разрешение на слияние. Не выдавать сотрудникам ключ
владельца или право публикации через произвольную команду. Выбранные
проверки не требуют изменения файлов GitHub Actions.

### Действующая политика и границы прежних результатов

В [#2033 и PR #2147](https://github.com/codex-k8s/kodex/pull/2147)
появился профиль с обязательной проверкой текущего членства и
[новой политикой подтверждений](https://github.com/codex-k8s/kodex/blob/f21815aa95f7cc92592a76b9480767eaa10d3872/docs/operations/github-repository-scope-2033.md#L53-L59).
В перечне разрешённых политик
[обновления файла](https://github.com/codex-k8s/kodex/blob/f21815aa95f7cc92592a76b9480767eaa10d3872/contracts/integrations/v1/definitions/github.yaml#L975-L983)
и [создания ревью](https://github.com/codex-k8s/kodex/blob/f21815aa95f7cc92592a76b9480767eaa10d3872/contracts/integrations/v1/definitions/github.yaml#L2169-L2177)
есть только HUMAN_SCOPED и HUMAN_EACH_EFFECT. Согласие на область в первом
случае включает репозиторий, путь и ветку, во втором — репозиторий, PR и
событие. Срок и предел действий устанавливаются в самом решении.
За пределами области нужно новое решение. Слияние и развёртывание требуют
собственных решений. Общий доступ к записи без подтверждения по старой
постановке #1967 в версии 6.8.0 закрыт.

Исторически проверены [публикация 108 файлов и сверка Git](https://github.com/codex-k8s/kodex/issues/1859#issuecomment-6413729683)
и [промежуточные записи сотрудника](https://github.com/codex-k8s/kodex/issues/1967#issuecomment-6492924728)
по прежней политике. Проверки beta.4 не используют эти результаты для
подтверждения живой работы новой версии.

## Команды локальной проверки

Из корня чистой рабочей копии с Go 1.26.12 прошли все пять команд `go test`.
В control-plane проверены границы области, привязка файлов и квитанций к
репозиторию, сроки аренды, уведомление об исходе и политика содержимого
пакета с имитацией ответа антивируса. Оснастка каталога
проверяет имена операций поставки, для части операций использует
совместимые ответы 6.4.0. Границы #1858 дополнительно проверены на
`SELECTED` 6.8.0. Для рецензий применяется действующая версия и
историческое представление без URL.

```bash
export GOPROXY=off GOSUMDB=off GOMAXPROCS=2
go -C libs/go/integrationpackage test -p 1 -count=1 -timeout=90s . -run '^Test(GitHub|NativeGitHub|Managed|ExplicitPolicy)'
go -C libs/go/repositorybundle test -p 1 -count=1 -timeout=90s .
go -C services/external/integration-gateway test -p 1 -count=1 -timeout=120s ./internal/integration -run '^Test(GitHub(ContentMutationByteBoundaries|ContentInputExpansionPreservesSafeResponseBudget|AutonomousContentPreservesMergeGate|Review.*|Scoped.*|PDLC.*|Ready.*|PullCommentAuthorityAndCreateRejoin)|RepositoryBundle.*|Managed.*)$'
go -C services/external/integration-gateway test -p 1 -count=1 -timeout=90s ./internal/integration -run '^TestEveryAdvertisedOperation$/^github\.'
go -C services/internal/control-plane test -p 1 -count=1 -timeout=90s ./internal/repository/postgres/platform -run '^Test(ManagedGitHubScopeKeepsBoundary|WorkflowGitHubScopeReceiptProjection|WorkflowGitHubFileIntentPinsRepository|RepositoryBundle(LeaseEpochAndExpiry|DecodedContentPolicy|PolicyRegistryPreservesFrozenReceipts|CallbackTask))$'
```

Компонентные проверки PostgreSQL, браузер, сборка образа, развёртывание,
живые вызовы GitHub и проверка доступа сотрудника в настоящий прогон
не входили. Настройки GitHub и существующие разрешения не менялись.
