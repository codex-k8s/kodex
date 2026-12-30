---
title: Операции интеграций для приёмки beta.4
type: acceptance
status: approved
owner: developer
updated: 2026-12-30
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

## GitHub

[Пакет github 6.7.0](../../contracts/integrations/v1/definitions/github.yaml) · 52 операции.

Для трёх новых методов Git на `a7d8ed771f4a641ef28bb79aa6da8121d63fb75b`
прошли только локальные тесты контракта с тестовыми ответами провайдера.
В каталоге `services/external/integration-gateway` запущены
`go test -race -p 2 ./internal/integration -run '^TestEveryAdvertisedOperation$/^(github|gitlab)\.git\.' -count=1 -timeout=90s`
и `go test -race -p 2 ./internal/integration -run '^TestWorkspaceGitTransport$' -count=1 -timeout=90s`.
Проверены отказ при несовпадении селектора, отказ при запрете
записи и восстановление предложения по ключу эффекта. При сверке
изменённый заголовок сохраняет неопределённость. Транспорт Git отдельно
проверен на локальном HTTPS-сервере. Живой GitHub не использовался.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `github.identity.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.repository.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.repository.metadata.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.issue.create` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.issue.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.issue.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.issue.comment.create` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.issue.update` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.repository.content.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.repository.content.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.repository.bundle.publish` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.repository.content.create` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.repository.content.update` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.repository.content.delete` | DESTRUCTIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.branch.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.branch.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.branch.create` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.branch.delete` | DESTRUCTIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.commit.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.commit.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.pull_request.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.pull_request.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.pull_request.create` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.pull_request.update` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.pull_request.merge` | DESTRUCTIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.pull_request.review.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.pull_request.review.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.pull_request.review.create` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.issue.comment.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.issue.comment.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.issue.comment.update` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.issue.comment.delete` | DESTRUCTIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.check_run.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.check_run.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.actions.workflow.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.actions.workflow.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.actions.workflow.dispatch` | SENSITIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.actions.run.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.actions.run.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.actions.run.rerun` | SENSITIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.actions.run.cancel` | DESTRUCTIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.actions.job.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.actions.job.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.pull_request.file.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.pull_request.comment.create` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.pull_request.comment.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.pull_request.comment.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.pull_request.comment.update` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.pull_request.ready` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `github.git.fetch` | READ | PASS | NOT RUN | NOT RUN | NOT RUN | [Тесты Git](beta4-git-boundary.md) |
| `github.git.push` | SENSITIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Тесты Git](beta4-git-boundary.md) |
| `github.git.propose` | SENSITIVE | PASS | NOT RUN | NOT RUN | NOT RUN | [Тесты Git](beta4-git-boundary.md) |

## GitLab

[Пакет gitlab 2.2.0](../../contracts/integrations/v1/definitions/gitlab.yaml) · 44 операции.

Первые 41 операции проверялись в версии 2.1.0, три новых метода Git
прошли отдельный прогон версии 2.2.0. Статус контракта новых методов
относится к тем же локальным тестам, что описаны выше для GitHub.

Здесь колонка «Адаптер» отражает отдельный прогон на GitLab CE 19.7.0
с подстановкой решения в тесте. Отказы и восстановление в этом прогоне
указаны в [отчёте](beta4-gitlab.md). Проверки полномочий, повторов и
сквозного пути через сотрудника в Kodex учитываем независимо.

| Операция | Действие | Контракт | Адаптер | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `gitlab.scope.health.read` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.project.list` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.repository.search` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.project.metadata.read` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.repository.file.read` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.issue.read` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.issue.list` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.issue.create` | WRITE | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.issue.update` | WRITE | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.merge_request.read` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.merge_request.approval.read` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.merge_request.discussion.create` | WRITE | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.branch.create` | SENSITIVE | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.commit.create` | SENSITIVE | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.merge_request.create` | SENSITIVE | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.pipeline.read` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.pipeline.retry` | SENSITIVE | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.branch.list` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.branch.read` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.branch.delete` | DESTRUCTIVE | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.commit.list` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.commit.read` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.commit.diff` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.repository.tree.list` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.issue.note.list` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.issue.note.read` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.issue.note.create` | WRITE | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.issue.note.update` | WRITE | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.issue.note.delete` | DESTRUCTIVE | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.merge_request.list` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.merge_request.update` | WRITE | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.merge_request.merge` | DESTRUCTIVE | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.merge_request.discussion.list` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.pipeline.list` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.pipeline.cancel` | DESTRUCTIVE | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.job.list` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.job.read` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.job.retry` | SENSITIVE | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.job.cancel` | DESTRUCTIVE | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.job.trace.read` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.merge_request.diff.list` | READ | NOT RUN | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md) |
| `gitlab.git.fetch` | READ | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md#обмен-git-и-предложение-изменений) |
| `gitlab.git.push` | SENSITIVE | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md#обмен-git-и-предложение-изменений) |
| `gitlab.git.propose` | SENSITIVE | PASS | PASS | NOT RUN | NOT RUN | NOT RUN | [GitLab CE](beta4-gitlab.md#обмен-git-и-предложение-изменений) |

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
| `jira.project.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.issue.search` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.issue.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.issue.create` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.issue.comment.write` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.issue.update_limited` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.issue.link.write` | SENSITIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.project.user.search` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.project.user.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.issue.transition.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.issue.transition.apply` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.issue.comment.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.issue.comment.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.issue.comment.update` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.issue.comment.delete` | DESTRUCTIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.issue.link.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.issue.link.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.issue.link.delete` | DESTRUCTIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.attachment.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.attachment.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.attachment.upload` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `jira.attachment.delete` | DESTRUCTIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |

## Confluence

[Пакет confluence 1.3.0](../../contracts/integrations/v1/definitions/confluence.yaml) · 16 операций.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `confluence.space.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `confluence.page.search` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `confluence.page.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `confluence.page.create` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `confluence.page.update` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `confluence.attachment.upload` | SENSITIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `confluence.space.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `confluence.page.descendant.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `confluence.page.comment.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `confluence.page.comment.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `confluence.page.comment.create` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `confluence.page.comment.update` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `confluence.page.comment.delete` | DESTRUCTIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `confluence.attachment.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `confluence.attachment.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `confluence.attachment.delete` | DESTRUCTIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |

## Sentry Self-hosted

[Пакет sentry-self-hosted 1.0.0](../../contracts/integrations/v1/definitions/sentry-self-hosted.yaml) · 13 операций.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `sentry.project.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.issue.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.issue.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.event.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.issue.status.update` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.issue.event.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.issue.comment.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.issue.comment.create` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.issue.assignment.update` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.release.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.release.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.alert.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.alert.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |

## Sentry Self-hosted — вся организация

[Пакет sentry-self-hosted-organization 1.0.0](../../contracts/integrations/v1/definitions/sentry-self-hosted-organization.yaml) · 13 операций.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `sentry.organization.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.project.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.release.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.release.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.release.create` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.release.update` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.alert.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.alert.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.detector.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.detector.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.alert.create` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.alert.update` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.alert.delete` | DESTRUCTIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |

## Sentry Cloud

[Пакет sentry 1.0.0](../../contracts/integrations/v1/definitions/sentry.yaml) · 13 операций.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `sentry.project.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.issue.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.issue.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.event.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.issue.status.update` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.issue.event.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.issue.comment.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.issue.comment.create` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.issue.assignment.update` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.release.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.release.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.alert.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.alert.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |

## Sentry Cloud — вся организация

[Пакет sentry-organization 1.0.0](../../contracts/integrations/v1/definitions/sentry-organization.yaml) · 13 операций.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `sentry.organization.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.project.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.release.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.release.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.release.create` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.release.update` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.alert.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.alert.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.detector.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.detector.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.alert.create` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.alert.update` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `sentry.organization.alert.delete` | DESTRUCTIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |

## Управляемый SSH

[Пакет ssh-managed 1.0.0](../../contracts/integrations/v1/definitions/ssh-managed.yaml) · 14 операций.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `ssh.target.inspect` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `ssh.system.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `ssh.process.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `ssh.file.list` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `ssh.file.stat` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `ssh.file.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `ssh.file.create` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `ssh.file.replace` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `ssh.file.delete` | DESTRUCTIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `ssh.service.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `ssh.service.restart` | SENSITIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `ssh.service.reload` | SENSITIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `ssh.receipt.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `ssh.journal.read` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |

## Произвольная SSH-команда

[Пакет ssh-execute 1.0.0](../../contracts/integrations/v1/definitions/ssh-execute.yaml) · 2 операций.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `ssh.identity.inspect` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `ssh.execute` | SENSITIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |

## SSH Compose

[Пакет ssh-compose 1.1.0](../../contracts/integrations/v1/definitions/ssh-compose.yaml) · 5 операций.

| Операция | Действие | Контракт | Стенд | Отказ | Повтор | Доказательство |
| --- | --- | --- | --- | --- | --- | --- |
| `ssh.compose.inspect` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `ssh.compose.deploy` | WRITE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | — |
| `ssh.compose.status` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | [Проверка SSHv1](beta4-ssh.md) |
| `application.build` | SENSITIVE | NOT RUN | NOT RUN | NOT RUN | NOT RUN | [Профиль выпуска](beta4-application-release.md) |
| `application.status` | READ | NOT RUN | NOT RUN | NOT RUN | NOT RUN | [Профиль выпуска](beta4-application-release.md) |
