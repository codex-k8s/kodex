---
id: QA-BETA4-GITLAB
title: Проверка операций GitLab CE для beta.4
type: acceptance
status: approved
owner: developer
version: 1.0.0
updated: 2026-12-30
---

# Проверка операций GitLab CE для beta.4

Для [#2260](https://github.com/codex-k8s/kodex/issues/2260) и [#2593](https://github.com/codex-k8s/kodex/issues/2593)
адаптер Integration Gateway получил квитанции по **41 из 41** операций
[пакета GitLab 2.1.0](../../contracts/integrations/v1/definitions/gitlab.yaml).
На временном GitLab CE создана и закрыта одна задача, слит один запрос
слияния, два задания отменены и третье завершилось успешно.

**Граница результата.** В этом прогоне `PASS` относится к вызовам
`Adapter.Execute` и `Adapter.Recover` с реальными GitLab и GitLab Runner.
Тест подставлял личный ключ в памяти перед HTTPS-запросом и моделировал
полномочия и решение Kodex. Проверка маршрута #2040 через Kubernetes,
выдачи ключей, действий сотрудников в Control Center, сохранения квитанций
в Control Plane и выпуска приложения здесь имеет статус `NOT RUN`.
Их учитывают отдельно в [общей матрице](beta4-operations.md).

## Условия повтора

1. Разверните изолированный GitLab CE с точным DNS-именем и TLS 1.3.
   Не публикуйте порты на хосте. В этом прогоне сервер и Runner работали в
   отдельной внутренней сети Docker. TCP-прокси пропускал только указанное
   имя SNI. Тест использовал фиксированный IP прокси, проверял имя и CA,
   запрещал перенаправления.
2. Создайте закрытый проект с README в `main`, задачами, запросами слияния
   и CI. Закрепите Runner за проектом с меткой `beta4`. Используйте тестовые
   данные и отдельные учётные записи. Здесь область `PROJECT`, путь
   `beta4_hub/adapter`, ID 2. У команды отдельный проект `beta4_hub/journal`
   с ID 1. Изменения адаптера в него не направлялись.
3. Выдайте автору и рецензенту по роли Developer и ключу `api`, читателю
   Reporter и `read_api`, ответственному за слияние Maintainer и `api`.
   Передавайте в вызов путь и ID проекта. Для `scope.health.read` и
   `project.list` достаточно настроек подключения. Для всех операций, кроме
   `scope.health.read`, использован `GITLAB_SCOPED_RESOURCE_V2`.
   Политика чтения — `NONE`, каждого изменения — `HUMAN_EACH_EFFECT`.
4. Повторите действия таблицы в указанном порядке. Сверяйте
   `EffectKey`, `InputDigest`, `ProviderEffectRef` и SHA-256 исходных байтов
   результата с `ResponseDigest`. При потере ответа на создание вызывайте
   только `Recover` с тем же ключом эффекта и неизменным входом.
5. Сверьте задачи, комментарии, ветки, SHA, состояния MR и CI отдельным
   чтением GitLab. До слияния проверьте точную вершину MR и решение.
   После отзыва ключа повторите чтение без замены учётной записи.

## Версии и привязка

| Объект | Версия или SHA-256 |
| --- | --- |
| Kodex, исходный коммит | `e8604866e4b9134d8b6e3fb9783adee410c9e989` |
| Определение GitLab 2.1.0 | `ce4be39772c9051cedf9ec4f5ed41d38d0ded0e5352befa3e79576558ba07bbb` |
| `gitlab/gitlab-ce` 19.7.0 | `sha256:ee679d1bf127f7494bf39b8028193b4fab2dc71705856c19fc6f78ef94fc3716` |
| `gitlab/gitlab-runner` 19.7.0 | `sha256:d98406bb9822398c685e22861fb70a0305f9bb6cd6c36138f862de91a4d7ead3` |
| Тестовый бинарный файл Go с временной оснасткой | `266308bf325313ec3d2d060c558e1ae40f0dc600085fb7ad74742863b1c02239` |
| Локальный журнал результатов, 60 вызовов | `fdbe8ecffbf8c7390e5021769ff2d7aa3713eae337c972f00dc219854c181a7c` |

Исходное состояние `main` — `3d64ee3234c14f2a15f20c9f5ad9b5dd944d8939`.
Автор добавил `guide.md` с номером `9007199254740993` и временем UTC
в ветку `pdlc-2593`, SHA `9ad04d2622225ea194775d2feb79ebbcfa107d75`.
Ветка `ci-2593` добавила к этой версии только `.gitlab-ci.yml`,
SHA `eebce79ac01f99d9dd29649235ba5ac765cf5392`. Runner проверял наличие
номера и UTC в файле, печатал `beta4-ci-ok` и ждал 42 секунды для отмены.
У двух ревизий совпал blob `guide.md`. Проверка CI ограничена этим файлом.

## Квитанции адаптера

Указаны операции с префиксом `gitlab.`. Для каждой строки проверка
ожидаемого результата и квитанции дала `PASS`. В последнем столбце
приведены первые 12 знаков `ResponseDigest`. Две квитанции с одинаковой
ссылкой провайдера могут иметь разные входы, ключи эффектов и ответы.

| Операция | Исполнитель | Вход и проверенный результат | Ссылка в квитанции | Ответ |
| --- | --- | --- | --- | --- |
| `scope.health.read` | Автор | Область PROJECT, ID пользователя 3 | `gitlab-scope:PROJECT` | `19c6fdafa527` |
| `project.list` | Автор | Один проект | `gitlab.project.list:1` | `e69990749bbb` |
| `project.metadata.read` | Читатель | ID 2, закрытый проект | `gitlab-project:2` | `df06c0ec39fb` |
| `issue.create` | Автор | Точный номер CSV, после потери 201 восстановлена задача №1 | `gitlab-issue:1` | `2dc8de93270c` |
| `issue.read` | Читатель | Совпал заголовок №1 | `gitlab-issue:1` | `d33a75c9ab7e` |
| `issue.update` | Автор | Новый заголовок про UTC | `gitlab-issue:1` | `3b9410e86b09` |
| `issue.list` | Читатель | Одна задача | `gitlab-issues:1` | `b19e2eeb26bb` |
| `issue.note.create` | Автор | Временный комментарий №2 к задаче №1 | `gitlab.issue.note.create:eff_9b5e39f84e40faa4d344fdceb580e13d` | `cceefc975b6d` |
| `issue.note.read` | Читатель | Текст №2 совпал | `gitlab.issue.note.read:eff_88f2b1431f8123236415f85c8ea48052` | `cceefc975b6d` |
| `issue.note.update` | Автор | Новый текст №2 про UTC | `gitlab.issue.note.update:eff_78a3a53a6bc3bc582689c64314c6cf77` | `fdc167933dd6` |
| `issue.note.list` | Читатель | По одному элементу, страница 1 с переходом на 2 | `gitlab.issue.note.list:1` | `e4393581d09d` |
| `issue.note.list` | Читатель | Страница 2, один элемент | `gitlab.issue.note.list:2` | `0da4878a7f53` |
| `issue.note.delete` | Автор | №2 удалён, последующий GET вернул 404 | `gitlab.issue.note.delete:eff_40f071ef56af0254e35986c28bbbc240` | `11a49f853eb8` |
| `branch.create` | Автор | pdlc-2593 от исходной main | `gitlab-branch:pdlc-2593` | `1751b178e51e` |
| `commit.create` | Автор | Создан guide.md | `gitlab-commit:9ad04d2622225ea194775d2feb79ebbcfa107d75` | `a2a2d1144d71` |
| `branch.read` | Рецензент | Вершина pdlc-2593 совпала с коммитом | `gitlab.branch.read:eff_89678bcbde4a4b666e690c45e080322b` | `9305c50cb681` |
| `branch.list` | Читатель | Две ветки | `gitlab.branch.list:1` | `043b1315ae3f` |
| `commit.read` | Рецензент | Точный SHA изменения | `gitlab.commit.read:eff_3a9ad22e7e4ac35b7ede179c6028a415` | `7257bc0cfac8` |
| `commit.list` | Рецензент | Два коммита в pdlc-2593 | `gitlab.commit.list:1` | `d965bf9e3a78` |
| `commit.diff` | Рецензент | Один изменённый файл | `gitlab.commit.diff:1` | `f78089db3a3f` |
| `repository.tree.list` | Рецензент | Два элемента дерева | `gitlab.repository.tree.list:1` | `8267aca062ca` |
| `repository.file.read` | Рецензент | Содержимое совпало после декодирования Base64 | `gitlab-blob:d4ec93d65b742efb8a319abc43ca2d2ed74bafe5` | `d83ca184f7fe` |
| `repository.search` | Рецензент | Одно совпадение длинного номера на pdlc-2593 | `gitlab.repository.search:1` | `cd6d9d010ec8` |
| `merge_request.create` | Автор | pdlc-2593 → main, после потери 201 восстановлен !1 | `gitlab-merge-request:1` | `e37193fb4d02` |
| `merge_request.list` | Рецензент | Один MR | `gitlab.merge_request.list:1` | `5454e00cb9f4` |
| `merge_request.read` | Рецензент | Открыт !1 с ожидаемой исходной веткой | `gitlab-merge-request:1` | `61ac277e55e4` |
| `merge_request.update` | Автор | Новый заголовок !1 | `gitlab.merge_request.update:eff_05fb4864791b3a56099171fe90a40ae9` | `9e7a9e95e21a` |
| `merge_request.diff.list` | Рецензент | Один изменённый файл !1 | `gitlab.merge_request.diff.list:1` | `f78089db3a3f` |
| `merge_request.discussion.create` | Рецензент | Комментарий №4 к !1 с SHA проверки | `gitlab-note:4` | `00ce1bb04543` |
| `merge_request.discussion.list` | Автор | Найден №4 среди двух обсуждений | `gitlab.merge_request.discussion.list:1` | `93526ec444fc` |
| `merge_request.approval.read` | Рецензент | До согласования !1, approved=false | `gitlab-mr-approvals:2:1` | `6d86ea4d75af` |
| `branch.create` | Автор | ci-2593 от вершины pdlc-2593 | `gitlab-branch:ci-2593` | `febbb597cacc` |
| `commit.create` | Автор | Создан .gitlab-ci.yml | `gitlab-commit:eebce79ac01f99d9dd29649235ba5ac765cf5392` | `11faceb0a595` |
| `pipeline.list` | Рецензент | Один запуск на ci-2593 | `gitlab.pipeline.list:1` | `122cdab6e581` |
| `pipeline.read` | Рецензент | Запуск №1 в работе | `gitlab-pipeline:1` | `9a3608cb238a` |
| `job.list` | Рецензент | Одно задание в запуске №1 | `gitlab.job.list:1` | `288cc28ba61b` |
| `job.read` | Рецензент | Задание №1 check-export в работе | `gitlab.job.read:eff_b5f55182b9af192e605d3d3bfbd1736b` | `e0478bba414d` |
| `job.cancel` | Автор | №1 перешло из canceling в canceled | `gitlab.job.cancel:eff_46f9d5f8292ba95d07be4ac179538158` | `e01dd7fb2d19` |
| `pipeline.retry` | Автор | У запуска №1 появилось задание №2 | `gitlab-pipeline:1` | `6f38f78d68a6` |
| `pipeline.cancel` | Автор | После ответа running задание №2 перешло в canceled | `gitlab.pipeline.cancel:eff_b103c5ca02f30032ea9b0974c74ed021` | `9a3608cb238a` |
| `job.retry` | Автор | Повтор №2 создал №3 | `gitlab.job.retry:eff_38b1120ad51d270495d66144bab54d17` | `fdd3d39f5b82` |
| `job.trace.read` | Рецензент | В журнале №3 есть beta4-ci-ok | `gitlab.job.trace.read:eff_f95b51a1a7c0686ab6ff3d285c27fda1` | `1bbc265d4a5a` |
| `pipeline.read` | Читатель | Запуск №1 завершился успешно | `gitlab-pipeline:1` | `42cd2d30ef09` |
| `merge_request.approval.read` | Ответственный | После согласования !1, approved=true и один голос | `gitlab-mr-approvals:2:1` | `8f9f23821edd` |
| `merge_request.merge` | Ответственный | Слияние !1 по проверенному SHA, состояние merged | `gitlab.merge_request.merge:eff_a7409a60a3f20dad9ba10b02a9c2958f` | `0b8eeee816cd` |
| `branch.create` | Автор | disposable-beta4 от новой main | `gitlab-branch:disposable-beta4` | `fe9323fc42ae` |
| `branch.read` | Читатель | Вершина disposable-beta4 совпала с новой main | `gitlab.branch.read:eff_0785c57254902208319cc40ba8ae49ca` | `702b5d6ebbfa` |
| `branch.delete` | Автор | Удаление disposable-beta4 дало 204, затем GET 404 | `gitlab.branch.delete:eff_2c2102ac4f95f48d5ddff05fde09cc50` | `11a49f853eb8` |
| `issue.note.create` | Автор | Ответ №8 с номером MR и SHA слияния | `gitlab.issue.note.create:eff_494d783bc9c0232e5167d9245cdf9042` | `da590244835c` |
| `issue.note.read` | Читатель | Текст №8 совпал | `gitlab.issue.note.read:eff_1acd7a3da0edfac5edd1892ff8fa11ed` | `da590244835c` |
| `issue.update` | Автор | Задача №1 закрыта | `gitlab-issue:1` | `3cd0c78a55ca` |
| `project.metadata.read` | Ответственный | Перед отзывом ключа проверен ID 2 | `gitlab-project:2` | `df06c0ec39fb` |

## Сверка отказов и восстановления

- `PASS`. Подмена ID проекта 2 на 17 при сохранении его пути завершилась
  `INTEGRATION_RESPONSE_INVALID`. Попытка читателя создать задачу дала
  `INTEGRATION_REQUEST_REJECTED` после шести GET. Созданных задач на этом
  этапе не было. После отзыва ключа ответственного GitLab вернул 401,
  а проверка области — `INTEGRATION_AUTH_REJECTED`. Квитанций нет.
- `PASS`. Для задачи №1 и MR !1 тестовый транспорт дважды воспроизвёл
  потерю ответа, по одному разу на каждый объект после фактического 201.
  Оба вызова вернули неопределённый исход. Каждая сверка сделала семь GET,
  нашла один объект с одной меткой и вернула исходный ключ эффекта.
- `PASS`. До и после одобрения MR !1 запрос на слияние без grant дважды
  завершился `INTEGRATION_GRANT_INVALID` без HTTP и без квитанции.
  В обоих случаях MR остался открытым. Рецензент одобрил точный SHA
  напрямую в GitLab через [API согласований](https://docs.gitlab.com/api/merge_request_approvals/).
  В пакет Kodex входит только чтение этого согласования. После проверки CI
  и моделирования отдельного допуска ответственный слил MR. Единственный PUT
  на слияние вернул 200. Новая вершина `main`
  `8dcde4ae50cfc6b4bb9e93287e1e7cc080398227` совпала с `merge_commit_sha`
  и содержит проверенный коммит в списке родителей.
- Первая проверка удаления ветки — `FAIL` в сценарии оснастки.
  GitLab автоматически удалил `pdlc-2593` при слиянии. Включены
  `remove_source_branch_after_merge` и `force_remove_source_branch`.
  Шлюз получил 404 и отклонил удаление без квитанции. Состояние проверили
  чтением. Для положительного сценария создали отдельную ветку
  `disposable-beta4`, проверили её вершину и удалили её один раз — `PASS`.
- При первом опросе только что запущенного CI путь списка заданий дал 404
  до появления запуска. После появления записи продолжили чтением.
  Отмену проверяли по состояниям заданий, поскольку успешный ответ на отмену
  запуска ещё содержал `running`. Итог заданий 1, 2, 3 — `canceled`,
  `canceled`, `success`.
- Контрольное чтение обнаружило один комментарий пользователя в задаче
  (№8) и один в MR (№4). Удалённая временная заметка №2 отсутствует.
  В журнале адаптера 227 HTTP-запросов, включая 205 GET и 22 запроса на
  изменение. Из них 21 завершился кодом 2xx. Из 60 вызовов 52 вернули
  проверенную квитанцию. В эти числа не входят подготовка, вызовы Runner,
  одобрение рецензента и отдельное контрольное чтение через API.

В Context7 использована документация GitLab по автономной установке,
сертификатам, регистрации Runner и одобрению MR с привязкой к SHA.

Локальные проверки набора тестов GitLab на указанной версии исходников
завершились со статусом `PASS` за 123 секунды без учёта сборки.
В каталоге `services/external/integration-gateway` выполнена команда
`go test -race -p 2 ./internal/integration -run '^TestGitLab' -count=1 -timeout=12m`.
Этот набор проверяет тестовые ответы и границы контракта отдельно
от вызовов временного сервера.
