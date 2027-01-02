---
title: Операции интеграций для приёмки beta.4
type: acceptance
status: approved
owner: developer
updated: 2027-01-02
---

# Операции интеграций для приёмки beta.4

Исходные 220 операций на 3a216fc6b дополнены шестью операциями Git
из [#2594](https://github.com/codex-k8s/kodex/issues/2594).
На a7d8ed771 всего 226 операций в 13 пакетах.
Профиль APPLICATION [#1942](beta4-application-release.md) добавляет две
операции SSH Compose. После их регистрации в пакете 1.1.0 в каталоге
228 операций. До включения совместимого профиля доступ к новым операциям
остаётся закрытым.
Сверять с изменениями определений и с
фактически установленными версиями перед каждым прогоном. Реальные Server/DC
и Cloud проверяются отдельно. Прохождение одной редакции не переносится в другую.

В колонке «Контракт» проверять запрос, схему ответа и границы размера.
В колонке «Стенд» сверять вызов сотрудника и наблюдаемый результат в самой
системе. В колонке «Отказ» проверять чужую область, отзыв доступа и
отсутствие лишнего эффекта. В колонке «Повтор» фиксировать поведение при
потере ответа, повторном чтении или неоднозначной записи. Для записи нужна
сверка фактического числа изменений. Статус PASS требует ссылки на отчёт
с точным SHA, версией пакета, ролью, входом, наблюдением и квитанцией.
Неприменимость требует обоснования. Отсутствие живого доступа отмечать NOT RUN.

## Проверка контрактов

На `15d65f162af24ccdf82e600caabcc949299669c8` сверены все 228 строк
с определениями 13 пакетов, включая класс риска и версию. Из каталога
`services/external/integration-gateway` выполнена команда

```sh
go test -p 2 -race ./internal/integration -run '^(TestEveryAdvertisedOperation|TestWorkspaceGitTransport|TestSentryHTTPS.*)$' -count=1 -timeout 4m -json
```

В [тесте каталога](../../services/external/integration-gateway/internal/integration/catalog_test.go)
каждой операции соответствует отдельный успешный подтест. Для Sentry и
серверных редакций Jira и Confluence в его имя входит ключ пакета.
Использованы тестовые данные, локальные ответы и проверки адаптеров.
PASS в столбце «Контракт» не подтверждает подключение реального поставщика,
выдачу разрешения сотруднику или прохождение операции через интерфейс.
У Sentry [отдельно проверены варианты ответов и отказов](beta4-sentry.md).

## GitHub

[Пакет github 6.8.0](../../contracts/integrations/v1/definitions/github.yaml) · 52 операции.

В версии 6.8.0 операции отправки ветки и создания PR имеют риск WRITE.
По умолчанию для каждой записи требуется отдельное решение человека.
Для трёх новых методов Git на `a7d8ed771f4a641ef28bb79aa6da8121d63fb75b`
прошли только локальные тесты контракта с тестовыми ответами провайдера.
В каталоге `services/external/integration-gateway` запущены
`go test -race -p 2 ./internal/integration -run '^TestEveryAdvertisedOperation$/^(github|gitlab)\.git\.' -count=1 -timeout=90s`
и `go test -race -p 2 ./internal/integration -run '^TestWorkspaceGitTransport$' -count=1 -timeout=90s`.
Проверены отказ при несовпадении селектора, отказ при запрете
записи и восстановление предложения по ключу эффекта. При сверке
изменённый заголовок сохраняет неопределённость. Транспорт Git отдельно
проверен на локальном HTTPS-сервере. Отдельная проверка чтения через GitHub
на стенде приведена в таблице.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `github.identity.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.repository.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.repository.metadata.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.issue.create` | WRITE | PASS | PASS | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) · [Стенд](beta4-github.md#обращение-в-поддержку) |
| `github.issue.list` | READ | PASS | PASS | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) · [Стенд](beta4-github.md#обращение-в-поддержку) |
| `github.issue.read` | READ | PASS | PASS | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) · [Стенд](beta4-github.md#обращение-в-поддержку) |
| `github.issue.comment.create` | WRITE | PASS | PASS | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) · [Стенд](beta4-github.md#обращение-в-поддержку) |
| `github.issue.update` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.repository.content.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.repository.content.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.repository.bundle.publish` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.repository.content.create` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.repository.content.update` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.repository.content.delete` | DESTRUCTIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.branch.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.branch.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.branch.create` | WRITE | PASS | PASS | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) · [Стенд](beta4-github.md#создание-ветки-github) |
| `github.branch.delete` | DESTRUCTIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.commit.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.commit.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.pull_request.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.pull_request.read` | READ | PASS | PASS | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) · [Стенд](beta4-github.md#рецензия-к-рабочей-ветке) |
| `github.pull_request.create` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.pull_request.update` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.pull_request.merge` | DESTRUCTIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.pull_request.review.list` | READ | PASS | PASS | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) · [Стенд](beta4-github.md#рецензия-к-рабочей-ветке) |
| `github.pull_request.review.read` | READ | PASS | PASS | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) · [Стенд](beta4-github.md#рецензия-к-рабочей-ветке) |
| `github.pull_request.review.create` | WRITE | PASS | PASS | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) · [Стенд](beta4-github.md#рецензия-к-рабочей-ветке) |
| `github.issue.comment.list` | READ | PASS | PASS | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) · [Стенд](beta4-github.md#обращение-в-поддержку) |
| `github.issue.comment.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.issue.comment.update` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.issue.comment.delete` | DESTRUCTIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.check_run.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.check_run.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.actions.workflow.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.actions.workflow.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.actions.workflow.dispatch` | SENSITIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.actions.run.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.actions.run.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.actions.run.rerun` | SENSITIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.actions.run.cancel` | DESTRUCTIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.actions.job.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.actions.job.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.pull_request.file.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.pull_request.comment.create` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.pull_request.comment.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.pull_request.comment.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.pull_request.comment.update` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.pull_request.ready` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `github.git.fetch` | READ | PASS | PASS | NOT RUN | NOT RUN | [Тесты Git](beta4-git-boundary.md) · [Стенд](beta4-github.md#чтение-ветки-github-1-января) |
| `github.git.push` | WRITE | PASS | PASS | NOT RUN | NOT RUN | [Тесты Git](beta4-git-boundary.md) · [Существующая ветка](beta4-github.md#обновление-рабочей-ветки-github) · [Отказ для новой](beta4-github.md#создание-ветки-github) |
| `github.git.propose` | WRITE | PASS | PASS | NOT RUN | NOT RUN | [Тесты Git](beta4-git-boundary.md) · [Стенд](beta4-github.md#открытие-pr-в-github) |

## GitLab

[Пакет gitlab 2.3.0](../../contracts/integrations/v1/definitions/gitlab.yaml) · 44 операции.

На реальном GitLab CE проверены 41 операция пакета 2.1.0 и три новых
метода Git пакета 2.2.0. Для версии 2.3.0 повторены проверки
[контракта](#проверка-контрактов) на локальных ответах.

Здесь колонка «Адаптер» отражает отдельный прогон на GitLab CE 19.7.0
с подстановкой решения в тесте. Отказы и восстановление в этом прогоне
указаны в [отчёте](beta4-gitlab.md). Проверки полномочий, повторов и
сквозного пути через сотрудника в Kodex учитываем независимо.

| Операция | Действие | Контракт | Адаптер | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `gitlab.scope.health.read` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.project.list` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.repository.search` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.project.metadata.read` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.repository.file.read` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.issue.read` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.issue.list` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.issue.create` | WRITE | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.issue.update` | WRITE | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.merge_request.read` | READ | PASS | PASS | PASS | NOT RUN | PASS | [GitLab CE](beta4-gitlab.md) · [Стенд](beta4-git.md#работа-с-личным-gitlab-1-января) |
| `gitlab.merge_request.approval.read` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.merge_request.discussion.create` | WRITE | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.branch.create` | SENSITIVE | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.commit.create` | SENSITIVE | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.merge_request.create` | SENSITIVE | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.pipeline.read` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.pipeline.retry` | SENSITIVE | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.branch.list` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.branch.read` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.branch.delete` | DESTRUCTIVE | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.commit.list` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.commit.read` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.commit.diff` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.repository.tree.list` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.issue.note.list` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.issue.note.read` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.issue.note.create` | WRITE | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.issue.note.update` | WRITE | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.issue.note.delete` | DESTRUCTIVE | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.merge_request.list` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.merge_request.update` | WRITE | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.merge_request.merge` | DESTRUCTIVE | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.merge_request.discussion.list` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.pipeline.list` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.pipeline.cancel` | DESTRUCTIVE | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.job.list` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.job.read` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.job.retry` | SENSITIVE | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.job.cancel` | DESTRUCTIVE | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.job.trace.read` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.merge_request.diff.list` | READ | PASS | PASS | PASS | NOT RUN | PASS | [GitLab CE](beta4-gitlab.md) · [Стенд](beta4-git.md#работа-с-личным-gitlab-1-января) |
| `gitlab.git.fetch` | READ | PASS | PASS | PASS | NOT RUN | PASS | [GitLab CE](beta4-gitlab.md#обмен-git-и-предложение-изменений) · [Стенд](beta4-git.md#работа-с-личным-gitlab-1-января) |
| `gitlab.git.push` | SENSITIVE | PASS | PASS | PASS | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md#обмен-git-и-предложение-изменений) · [Стенд](beta4-git.md#работа-с-личным-gitlab-1-января) |
| `gitlab.git.propose` | SENSITIVE | PASS | PASS | PASS | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md#обмен-git-и-предложение-изменений) · [Стенд](beta4-git.md#работа-с-личным-gitlab-1-января) |

## Jira Server / Data Center

[Пакет jira-server-dc 1.6.0](../../contracts/integrations/v1/definitions/jira-server-dc.yaml) · 11 операций.

Здесь и у Confluence Server/DC «Контракт» относится к локальным тестам,
«Стенд» — к действиям через сотрудника в локальном проекте на тестовых
серверах. Отдельно учтены [квитанции](beta4-atlassian.md#сверка-квитанций).
«Отказ» и «Повтор» отражают только проделанные на стенде сценарии.
Для чтения повтор означает повторное получение того же объекта или списка.
При [потере ответа](beta4-atlassian.md#потеря-ответа-при-изменении-описания)
история Jira отставала от времени редакции на 1 мс. Автоматическая сверка
оставила результат неизвестным без второй записи.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `jira.identity.read` | READ | PASS | PASS | NOT RUN | NOT RUN | [Отчёт](beta4-atlassian.md#jira-server) |
| `jira.project.read` | READ | PASS | PASS | NOT RUN | NOT RUN | [Отчёт](beta4-atlassian.md#jira-server) |
| `jira.issue.search` | READ | PASS | PASS | NOT RUN | NOT RUN | [Отчёт](beta4-atlassian.md#jira-server) |
| `jira.issue.read` | READ | PASS | PASS | PASS | PASS | [Отчёт](beta4-atlassian.md#jira-server) |
| `jira.issue.description.update` | WRITE | PASS | PASS | PASS | UNKNOWN | [Отчёт](beta4-atlassian.md#jira-server) |
| `jira.issue.create` | WRITE | PASS | PASS | PASS | PASS | [Отчёт](beta4-atlassian.md#jira-server) |
| `jira.issue.comment.write` | WRITE | PASS | PASS | NOT RUN | NOT RUN | [Отчёт](beta4-atlassian.md#jira-server) |
| `jira.issue.comment.list` | READ | PASS | PASS | NOT RUN | NOT RUN | [Отчёт](beta4-atlassian.md#jira-server) |
| `jira.issue.comment.read` | READ | PASS | PASS | NOT RUN | NOT RUN | [Отчёт](beta4-atlassian.md#jira-server) |
| `jira.issue.transition.list` | READ | PASS | PASS | NOT RUN | NOT RUN | [Отчёт](beta4-atlassian.md#jira-server) |
| `jira.issue.transition.apply` | WRITE | PASS | PASS | NOT RUN | NOT RUN | [Отчёт](beta4-atlassian.md#jira-server) |

## Confluence Server / Data Center

[Пакет confluence-server-dc 1.7.0](../../contracts/integrations/v1/definitions/confluence-server-dc.yaml) · 10 операций.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `confluence.page.comment.list` | READ | PASS | PASS | NOT RUN | PASS | [Отчёт](beta4-atlassian.md#confluence-server) |
| `confluence.page.comment.create` | WRITE | PASS | PASS | NOT RUN | NOT RUN | [Отчёт](beta4-atlassian.md#confluence-server) |
| `confluence.page.comment.inline.create` | WRITE | PASS | PASS | PASS | NOT RUN | [Отчёт](beta4-atlassian.md#confluence-server) |
| `confluence.page.comment.reply` | WRITE | PASS | PASS | NOT RUN | NOT RUN | [Отчёт](beta4-atlassian.md#confluence-server) |
| `confluence.identity.read` | READ | PASS | PASS | NOT RUN | NOT RUN | [Отчёт](beta4-atlassian.md#confluence-server) |
| `confluence.space.read` | READ | PASS | PASS | NOT RUN | PASS | [Отчёт](beta4-atlassian.md#confluence-server) |
| `confluence.page.search` | READ | PASS | PASS | NOT RUN | NOT RUN | [Отчёт](beta4-atlassian.md#confluence-server) |
| `confluence.page.read` | READ | PASS | PASS | NOT RUN | PASS | [Отчёт](beta4-atlassian.md#confluence-server) |
| `confluence.page.create` | WRITE | PASS | PASS | NOT RUN | NOT RUN | [Отчёт](beta4-atlassian.md#confluence-server) |
| `confluence.page.update` | WRITE | PASS | PASS | NOT RUN | NOT RUN | [Отчёт](beta4-atlassian.md#confluence-server) |

## Jira

[Пакет jira 1.3.0](../../contracts/integrations/v1/definitions/jira.yaml) · 22 операций.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `jira.project.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.issue.search` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.issue.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.issue.create` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.issue.comment.write` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.issue.update_limited` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.issue.link.write` | SENSITIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.project.user.search` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.project.user.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.issue.transition.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.issue.transition.apply` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.issue.comment.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.issue.comment.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.issue.comment.update` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.issue.comment.delete` | DESTRUCTIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.issue.link.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.issue.link.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.issue.link.delete` | DESTRUCTIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.attachment.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.attachment.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.attachment.upload` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `jira.attachment.delete` | DESTRUCTIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |

## Confluence

[Пакет confluence 1.3.0](../../contracts/integrations/v1/definitions/confluence.yaml) · 16 операций.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `confluence.space.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `confluence.page.search` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `confluence.page.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `confluence.page.create` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `confluence.page.update` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `confluence.attachment.upload` | SENSITIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `confluence.space.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `confluence.page.descendant.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `confluence.page.comment.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `confluence.page.comment.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `confluence.page.comment.create` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `confluence.page.comment.update` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `confluence.page.comment.delete` | DESTRUCTIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `confluence.attachment.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `confluence.attachment.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `confluence.attachment.delete` | DESTRUCTIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |

## Sentry Self-hosted

[Пакет sentry-self-hosted 1.0.0](../../contracts/integrations/v1/definitions/sentry-self-hosted.yaml) · 13 операций.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `sentry.project.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.issue.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.issue.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.event.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.issue.status.update` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.issue.event.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.issue.comment.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.issue.comment.create` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.issue.assignment.update` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.release.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.release.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.alert.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.alert.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |

## Sentry Self-hosted — вся организация

[Пакет sentry-self-hosted-organization 1.0.0](../../contracts/integrations/v1/definitions/sentry-self-hosted-organization.yaml) · 13 операций.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `sentry.organization.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.project.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.release.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.release.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.release.create` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.release.update` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.alert.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.alert.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.detector.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.detector.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.alert.create` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.alert.update` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.alert.delete` | DESTRUCTIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |

## Sentry Cloud

[Пакет sentry 1.0.0](../../contracts/integrations/v1/definitions/sentry.yaml) · 13 операций.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `sentry.project.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.issue.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.issue.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.event.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.issue.status.update` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.issue.event.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.issue.comment.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.issue.comment.create` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.issue.assignment.update` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.release.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.release.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.alert.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.alert.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |

## Sentry Cloud — вся организация

[Пакет sentry-organization 1.0.0](../../contracts/integrations/v1/definitions/sentry-organization.yaml) · 13 операций.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `sentry.organization.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.project.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.release.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.release.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.release.create` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.release.update` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.alert.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.alert.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.detector.list` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.detector.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.alert.create` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.alert.update` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |
| `sentry.organization.alert.delete` | DESTRUCTIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [HTTPS](beta4-sentry.md) |

## Управляемый SSH

[Пакет ssh-managed 1.0.0](../../contracts/integrations/v1/definitions/ssh-managed.yaml) · 14 операций.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `ssh.target.inspect` | READ | PASS | PASS | NOT RUN | NOT RUN | [Инженер](beta4-application-release.md#вызов-ssh-сотрудником-и-отзыв-доступа) |
| `ssh.system.read` | READ | PASS | PASS | NOT RUN | NOT RUN | [Система последовательно](beta4-application-release.md#восьмая-проверка-ssh) |
| `ssh.process.list` | READ | PASS | PASS | NOT RUN | NOT RUN | [Процессы последовательно](beta4-application-release.md#восьмая-проверка-ssh) |
| `ssh.file.list` | READ | PASS | PASS | NOT RUN | NOT RUN | [Пустая папка](beta4-application-release.md#седьмая-проверка-ssh) |
| `ssh.file.stat` | READ | PASS | PASS | NOT RUN | NOT RUN | [Сверка](beta4-application-release.md#сверка-версии-и-содержимого-ведомости) |
| `ssh.file.read` | READ | PASS | PASS | NOT RUN | NOT RUN | [Сверка](beta4-application-release.md#сверка-версии-и-содержимого-ведомости) |
| `ssh.file.create` | WRITE | PASS | PASS | NOT RUN | NOT RUN | [Согласование](beta4-application-release.md#создание-ведомости-после-завершения-хода) |
| `ssh.file.replace` | WRITE | PASS | PASS | NOT RUN | NOT RUN | [Замена](beta4-application-release.md#восьмая-проверка-ssh) |
| `ssh.file.delete` | DESTRUCTIVE | PASS | PASS | NOT RUN | NOT RUN | [Удаление](beta4-application-release.md#удаление-проверенной-ведомости) |
| `ssh.service.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `ssh.service.restart` | SENSITIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `ssh.service.reload` | SENSITIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `ssh.receipt.read` | READ | PASS | PASS | NOT RUN | NOT RUN | [Квитанция](beta4-application-release.md#восьмая-проверка-ssh) |
| `ssh.journal.read` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |

## Произвольная SSH-команда

[Пакет ssh-execute 1.0.0](../../contracts/integrations/v1/definitions/ssh-execute.yaml) · 2 операций.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `ssh.identity.inspect` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `ssh.execute` | SENSITIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |

## SSH Compose

[Пакет ssh-compose 1.1.0](../../contracts/integrations/v1/definitions/ssh-compose.yaml) · 5 операций.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `ssh.compose.inspect` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `ssh.compose.deploy` | WRITE | PASS | NOT RUN | NOT RUN | NOT RUN | [Каталог](#проверка-контрактов) |
| `ssh.compose.status` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Проверка SSHv1](beta4-ssh.md) |
| `application.build` | SENSITIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Профиль выпуска](beta4-application-release.md) |
| `application.status` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Профиль выпуска](beta4-application-release.md) |
