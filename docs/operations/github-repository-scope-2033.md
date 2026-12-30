---
id: OPS-DOC-GITHUB-SCOPE-2033
title: Личные репозитории GitHub и проверяемая область подключения
type: operations
status: approved
owner: developer
version: 1.0.6
updated: 2026-12-30
---

# Область GitHub и личный ключ инициатора

Основания — #2033, #1967, #1859, #1976, `GUIDE-DOC-003`, `GUIDE-DOC-006`.
Пакет GitHub 6.5 сохраняет 47 исходных операций и добавляет
`github.identity.read` и `github.repository.list`. Старые6.0–6.4 остаются
полными точными историческими пакетами; новая область и новые политики им
не присваиваются. Ограниченный размер каталога увеличен с48до64 операций.

## Сценарий и полномочия

| Инициатор → внешний интерфейс | Owner и внутренний путь | Полномочия и результат |
| --- | --- | --- |
| Пользователь → создание подключения | `CreateConnection` → CP configuration owner | Подключение 6.6 создаётся с явным `ALL_ACCESSIBLE` и `INITIATOR_REQUIRED`; PAT не сохраняется как общий |
| Пользователь → «Мои подключения», добавить/заменить/отозвать | Прежние personal credential RPC → собственная tenant/user binding → Secret Broker | Значение write-only, descriptor не возвращается в браузер; shared fallback отсутствует |
| Пользователь → найти репозитории | Прежний `TestPersonalIntegrationCredential` с bounded `githubDiscoveryPage` → immutable personal test snapshot → Claim/Begin/Complete | Worker получает exact собственную revision; `/user` и `/user/repos`, одна страница≤100. Завершение связано с lease/fence, generation, binding version/revision и configuration digest |
| Пользователь → чтение результата | Прежний `GetPersonalIntegrationCredential` либо personal catalog | Безопасные ID/login, ID/fullName, тип владельца и наблюдаемые read/push/archived/private. Это не grant и не доказательство прав каждого endpoint PAT |
| Управляющий подключением → SELECTED | Прежний `UpdateConnection` → собственная актуальная discovery history | Сервер сверяет каждую пару ID/fullName со своими completed receipts того же actor, generation, revision, connection version и configuration/definition pins. Чужой admin не выбирает чужую binding |
| Агент/workflow → typed resource operation | Прежний managed MCP → runtime-controller → CP immutable invocation/personal pin → gateway Begin → typed GitHub adapter | Root initiator берётся из runs, не из payload/Gate approver. Текущие `/user`, bounded explicit-membership `/user/repos`, `/repos/{owner}/{repo}` и exact canonical ID/name проверяются до операции |
| Обычный project employee → source bundle | Прежний specialized Prepare/claim/Begin/CAS/recovery | Prepare содержит typed repo locator; owner фиксирует отдельную personal revision из native invocation pin. Snapshot/Gate включают ID/name; personal/shared revision колонки взаимоисключающие |
| Фоновый configuration source/writeback | Прежний native source/work owner → gateway | Только явно разрешённая service identity и PROJECT_SHARED. SELECTED выводит exact ID/name из сохранённой настройки; ALL_ACCESSIBLE не становится неявным фоновым назначением |

`ALL_ACCESSIBLE` означает актуальный явный доступ текущего ключа из
аутентифицированного `/user/repos` с `owner,collaborator,organization_member`.
Сам по себе публичный GET произвольного репозитория не даёт такого доступа.
Каждый resource input содержит `repository_id` и `repository_full_name`;
эти поля являются адресом требуемого ресурса, а не источником authority.
Gateway сверяет ID, canonical name, владельца, актуальное членство и read
permission. Для записи применяется закрытая матрица классов операций и archived;
сам endpoint провайдера остаётся обязательной границей точного права PAT.
Успешный health/discovery не помещает WRITE в verified capabilities.

SELECTED содержит1–100 уникальных пар ID/name. Дубликаты, aliases, URL,
traversal, неизвестные поля, потерянные IDs и подмена canonical name закрыто
отклоняются. Отказ провайдера не запускает расширяющий fallback.
Discovery использует только числовую страницу; provider Link URL не
открывается. Per-call поиск явного членства ограничен100страницами по100
репозиториев и общим deadline операции; превышение бюджета закрывается,
не выдавая неполный положительный результат. Это эксплуатационное ограничение
для аккаунтов с очень большим числом репозиториев.

## Сверка публикации при прерывании

Для #2260 адаптер проверяет задачу GitHub, комментарий к задаче и комментарий
к запросу изменений перед созданием и сразу после потери ответа. В пределах
одного вызова шлюз ищет точную метку в разрешённой области и читает журнал
до конца. Предел — 100 страниц по 100 объектов. Пустой массив завершает поиск,
если нет следующей страницы. Ответ `null`, пропуск следующего номера или
исчерпание бюджета не разрешают создать объект. При найденной метке
нужны одно совпадение, точный текст с меткой, ссылка API на тот же репозиторий
или задачу, для задачи также точный заголовок. В профилях 6.5.0 и 6.6.0 шлюз сверяет
числовой ID автора с текущим ответом `GET /user`. Профили 6.0–6.4 сохраняют
прежнюю границу одного репозитория без чтения профиля пользователя.

При расхождении, в том числе после ручной правки текста, исход неизвестен.
Сверьте историю в проекте и сохранённое задание. Запрещён автоматический
повтор с другим ключом. Фоновая команда `RECOVER_READ_ONLY` для этих трёх
операций по-прежнему не выдаётся. Подтверждение слияния требует отдельного
решения для текущего кандидата, `merged=true` и полного SHA результата.
Неполный ответ не создаёт успешной квитанции и не открывает развёртывание.

## Ссылки на рецензии GitHub

В пакете 6.6.0 сотрудник вызывает `github.pull_request.review.create`,
`read` или `list` через тот же управляемый MCP. Владелец вызова сохраняет
прежние ограничения подключения, репозитория и полномочий инициатора.
Шлюз использует `/repos/{owner}/{repo}/pulls/{number}/reviews` для создания
и списка, а для чтения добавляет идентификатор рецензии к этому пути.
Адрес берётся только из `html_url` ответа GitHub. Шлюз не открывает его
и не подставляет вычисленную ссылку, если поле отсутствует.

| Операция | Ответ и проверка |
| --- | --- |
| `create` | После одного POST нужны совпадение текста, состояния и SHA, положительный ID и точный URL. При сомнительном результате исход `UNKNOWN`. Повторять запись нельзя. |
| `read` | ID должен совпасть с запрошенным. Ответ сохраняет `id`, `body`, `state`, `commit_id` и `url`. |
| `list` | В строке `items` каждый элемент содержит те же пять полей. Страница привязана к `pull_request_number`. Ошибка в одной ссылке отклоняет всю страницу. |

Единственная допустимая форма ссылки —
`https://github.com/{owner}/{repo}/pull/{number}#pullrequestreview-{id}`.
Репозиторий берётся из проверенной области, номер запроса из вызова,
идентификатор рецензии из ответа. Ошибка чтения даёт
`INTEGRATION_RESPONSE_INVALID`. Владелец процесса проверяет ссылку в квитанции
`COMMENT` повторно по принятому результату предыдущего этапа и сверяет хеш
всего ответа. События, правила согласования и полномочия не изменились.

Миграция `20261230000600` сохраняет точные политики GitHub 6.0–6.5.
Закреплённые версии и прежние квитанции остаются без ссылки. Для сверки
старой рецензии используйте разрешённый `read` подключения 6.6.0.
Создание новой рецензии требует действующего согласования `HUMAN_SCOPED`
или отдельного решения `HUMAN_EACH_EFFECT`.

## Политики и жизненный цикл

READ использует NONE. Обычные WRITE, включая comments/reviews/branches/PR,
по умолчанию HUMAN_SCOPED с возможностью HUMAN_EACH_EFFECT. Связь reusable
consent включает repository ID/name и прежние typed object/branch pins.
Merge, destructive/CI операции и `repository.bundle.publish` сохраняют
HUMAN_EACH_EFFECT без NONE либо scoped обхода. Исторические пакеты сохраняют
свои прежние ограничения. Никакие одобрения GitHub не создаются при проверке
credential или discovery.

| Переход | Авторитетное изменение, событие и consumer |
| --- | --- |
| Добавление/замена PAT | Собственная binding, новая immutable revision/generation, CHECK_REQUIRED; прежние verification/discovery очищаются. Прежний audit/idempotency, отдельного domain event нет, read path — собственная credential |
| Test create → claim → Begin | Прежнее DUE → CLAIMED → PROBING, одна lease и одно расходование admission. Повтор Begin запрещён; новая arbitrary task/URL не создаётся. Read path — owner test ledger |
| Successful exact completion | READY и безопасная страница одной owner transaction; test SUCCEEDED, lease закрыта. Чтение через personal GET/catalog; отдельного domain event нет |
| Failed/expired/unavailable probe | FAILED либо отмена, lease закрыта; READY/discovery не остаются. Частичный provider ответ не принимается. Проверка другого пользователя не меняется |
| Configuration/definition/version drift | Прежний owner cancel закрывает jobs/leases, verification/discovery не используются. UpdateConnection публикует существующее INTEGRATION_CONNECTION_CHANGED; grants/dependencies сохраняют прежние fences |
| Revoke/rotation до внешнего bundle эффекта | Только consumers этой личной binding закрываются в той же owner transaction; Gate/invocation/task закрываются прежним specialized cancel path |
| Revoke/rotation после bundle Begin | Запись не повторяется: UNKNOWN сохраняет прежний candidate/manifest/tree/commit и read-only reconciliation; старый write lease отзывается. Другой ключ и новый idempotency key не разрешают новый push |
| Bundle claim/approve/Begin | Каждая новая работа сверяет current root initiator, own binding generation/revision, grants, source eligibility и exact native Gate. Shared key при personal policy не читается |
| Cancel/delete/root terminal/lease expiry | Прежний bundle lifecycle остаётся authoritative: до Begin known-no-effect closure, после Begin UNKNOWN/read-only. Receipt/rejoin сохраняют прежние exact source pins |
| Delegation/retry/wait/resume/restart | Прежний runs root и immutable invocation pin сохраняют инициатора; approver/последний собеседник его не заменяют. Каждый новый вызов проходит fresh personal Begin |

Shared-режим нового пакета требует явно указанного `service_identity`; gateway сверяет его с каноническим login свежего `/user`, поэтому метка не позволяет подменить служебную учётную запись.
Переключение сохраняет прежние disabled/OCC/no-active-consumer guards.
Фоновые source/writeback не получают личный PAT пользователя, настроившего
расписание. Эти операции не имеют интерактивного инициатора и используют
отдельную разрешённую service identity по #2033.

Пакет исходников `github.repository.bundle.publish` сохраняет прежний protected contract: только HUMAN_EACH_EFFECT с exact server-derived proposal/branch/manifest и отдельным Gate. Обычные branch/PR/comment/review WRITE допускают scoped consent по опубликованной матрице; это не распространяется на bundle либо merge. READ не создаёт Gate.

Проверка GitHub прав разделена по операциям. Code/content/branch/bundle/merge/actions требуют текущего repository push; issue/comment/review/PR collaboration используют текущую authenticated membership и окончательную проверку author/triage permissions точным provider endpoint. Наблюдаемый CanPush не объявляется универсальным правом записи. Архивный репозиторий закрыт для новых WRITE.

Управляемые сужения определения сохраняют personal default, discovery proof и явную service identity независимо от значения metadata.version. Worker resource kind берётся из закреплённого scope, а не из номера shipped release. Source/writeback effect validation добавляет exact ID/name из frozen owner configuration перед проверкой фактической schema; пользовательские IDs здесь не используются.

## Ручная проверка

В disposable проекте создать GitHub подключение, открыть «Мои подключения»,
добавить synthetic PAT и найти личные/организационные репозитории. Проверить
пустую последнюю страницу и переходы между страницами, выбрать несколько
репозиториев и сохранить SELECTED. До повторной проверки ключа запуск
закрыт. Проверить READ/NONE, scoped comment и отдельный merge Gate. Второй
пользователь не получает первую credential либо её discovery receipts.
После revoke/rotation повторный вызов, stale completion и новый bundle Begin
отклоняются; начатый неизвестный push только согласуется чтением.

Нативные GitHub вызовы в тестах направляются в local synthetic HTTP fixture.
Личный discovery для изменения выбора показывает все актуально доступные собственному ключу репозитории, включая ещё не выбранные; обычный agent `github.repository.list` ограничен текущим SELECTED. Наблюдение по-прежнему не выдаёт grant.

Реальные GitHub writes, кластерные изменения, production и чужие credentials
не требуются. Полный установленный двухпользовательский сценарий и точные
immutable schema/image/backup pins квалифицируются отдельно от unit/synthetic
результатов; отсутствие такого запуска не является PASS.

Опциональный GitHub-профиль `make test-integration-deployed-e2e` запускают
только в одноразовой установке с явно разрешённым приватным репозиторием.
`KODEX_INTEGRATION_E2E_GITHUB_PAT_FILE` указывает на отдельный файл PAT `0600`
с областью этого репозитория. Профиль создаёт личное подключение, берёт ID и canonical name из проверенной
страницы поиска и выполняет READ через MCP сначала в ALL_ACCESSIBLE. После
перехода в SELECTED и повторной проверки личного ключа тот же репозиторий
допускается к одному WRITE после отдельного Human Gate. После отзыва
личной привязки следующий запуск отклоняется с
`INTEGRATION_CREDENTIALS_REQUIRED`. Внешний эффект проверяется по одному
уникальному маркеру. Очистка требует терминального запуска, прежнего ID
репозитория и единственного совпадения. Ответ на закрытие подтверждается
чтением этого issue. Это проверка одного пользователя и одного репозитория. Межпользовательские запреты входят
в отдельную owner-приёмку.

## Проверенные внешние документы

Через Context7 `/websites/github_en_rest` проверены GET /user,
GET /user/repos, affiliation и pagination, GET repository и permissions.
Через `/websites/vuejs` проверены watch cleanup и onScopeDispose. Источники:
[GitHub repositories](https://docs.github.com/en/rest/repos/repos),
[GitHub users](https://docs.github.com/en/rest/users/users),
[Vue watchers](https://vuejs.org/guide/essentials/watchers),
[Vue scope disposal](https://vuejs.org/api/reactivity-advanced#onscopedispose).

## Точные backup ACL и неизменная миграция044

Исправление #2033/#2139 не редактирует `20261114120000_github_repository_scope.sql`
и не повторяет её для уже применённой044. Ошибка была в disposable capture:
он воспроизводил table SELECT, но пропускал действующие schema USAGE,
sequence SELECT/USAGE и sequence default ACL initializer
`deploy/k8s/base/platform-state/postgresql/reconcile-runtime-credentials.sh`.
Native fixture и генератор restore читают один отмеченный SQL-блок этого
initializer; manifest закрепляет путь и SHA256 его SQL. Это не копия ACL
произвольного установленного PostgreSQL.

`github-repository-scope-backup` различает две полные schema qualifications:
`TABLE_ONLY_BACKUP` (ранее закреплённый table-only catalog) и
`CANONICAL_BACKUP` (полный действующий initializer). Обе сравниваются целиком;
normal catalog, смесь этих вариантов, лишние права, grant option, посторонние
roles/memberships, неизвестные relation/function/trigger и изменённый purge
отклоняются. Это квалификации схемы, а не дополнительные runtime readers.
Новый postcondition явно возвращает `backupQualification`; один discriminator
без exact metadata не разрешает миграцию или resume.

| Переход | Авторитетный результат и восстановление |
| --- | --- |
| Остановить backup producers | Отдельный адресный maintenance plan/journal сохраняет UID/spec/replicas; полный namespace lineage и PostgreSQL `activeBackupSessions=0` подтверждают границу до normalization |
| Exact043 canonical/table-only → normalization | Зарегистрированная `up-github-repository-scope-backup-compatible` проверяет полный каталог и idle owner; одна transaction снимает только schema USAGE и sequence rU/default S до прежнего exact table-only043 |
| Подтверждённый normalize commit → Goose | Один `UpTo044` применяет неизменную опубликованную миграцию; нормализация не открывает общий `up` и не допускает произвольную версию |
| Goose PASS/FAIL/cancel | Независимый ограниченный cleanup читает фактически применённую043 либо044 и возвращает canonical ACL; исходная ошибка не превращается в PASS |
| Потерян normalize ACK | Goose не вызывается при неизвестном commit; отдельный readback определяет exact043, затем зарегистрированный restore восстанавливает canonical без повторения DDL |
| Потерян Goose ACK | Чтение версии и полного каталога различает043/044; explicit restore возвращает canonical, повтор команды на044 не исполняет Goose |
| Restore FAIL/UNKNOWN | Не повторять effects автоматически; backup worker остаётся остановленным до свежего exact canonical proof и readback прежней попытки |
| Уже установленная044 | Новый readback явно квалифицирует известный ACL-вариант; restore только переводит normal/table-only/canonical в canonical. Никакие другие установки не объявляются проверенными |

Restore сохраняет sequence ACL и schema/default S в нормализованном полном
каталоге. Исключены только отдельно проверенные table SELECT/default r;
UPDATE, grant option, чужой grantor и неизвестный объект не скрываются этой
нормализацией. Восстановление направлено только вперёд, не возвращает table-only
состояние и не редактирует business rows либо историю goose.

Полный namespace discovery встроенных producers включает Deployment,
StatefulSet, DaemonSet, CronJob, Job, ReplicaSet, ReplicationController и Pod.
Отсутствие Pod у ReplicationController не означает тишину: его `spec.template`
уже содержит service account/Secret refs и позволяет создать writer. Чужой
controller с backup identity либо credential закрыто отклоняется до stop/DDL,
даже если текущий `status.replicas=0`. Исключение PostgreSQL и positive join
собственного Deployment при этом не расширяются. CRD discovery не добавляется.

Через Context7 `/websites/kubernetes_io` проверены
[ReplicationController API](https://kubernetes.io/docs/reference/kubernetes-api/core/replication-controller-v1/)
и [controller lifecycle](https://kubernetes.io/docs/concepts/workloads/controllers/replicationcontroller/):
`spec.template` имеет тип PodTemplateSpec, controller создаёт недостающие replicas.

Backup-controller останавливается только `backup-controller-maintenance-cli.mjs`
с отдельным portable target, содержащим его exact Deployment UID и общие
cluster/namespace/installation seals. CLI требует явные `--kubeconfig` и
`--context`; фазы `plan --action stop|resume --evidence`, `apply --approved-plan-sha` и
`status` сохраняют отдельные owned0600 plans/journals. Plan закрепляет единственные
canonical plan/evidence paths; копия журнала по другому пути не создаёт новую
boundary. Resume закрепляет пути следующих references и передаёт
`--stopped-plan`, `--stopped-evidence`, `--migration-plan`, `--migration-evidence`.
Новый migration plan профиля `github-repository-scope-backup` получает
`--backup-maintenance-plan` и `--backup-maintenance-evidence`; эти пути и stop
plan hash неизменно входят в migration plan. Resource sets backup и cohort
различаются, поэтому сравниваются общие installation seals, не общий target hash.

Первая mutating фаза связывает stop maintenanceID с единственным exact migration
plan через `BACKUP_MIGRATION_BOUND`. Общий stop journal блокируется раньше
migration journal. Backup resume удерживает оба locks и перед PATCH записывает
`BACKUP_RESUME_INTENT` в оба журнала: даже поздний/неизвестный PATCH закрывает
повторное использование boundary любым планом. Подготовленный read-only plan
не даёт права обойти binding. Повторная попытка после resume требует новой
фактической остановки и нового maintenanceID. Locks не снимаются автоматически
после SIGKILL; read-only status/inspect остаются доступны, recovery не повторяет
effects по отсутствию ответа.

Успешный порядок044: stop backup → migration check/stop/apply → handoff/resume
всего нового cohort → свежий canonical owner/terminal readback → backup resume.
После `BACKUP_RESUME_INTENT` mutating фазы прежнего migration plan недоступны;
поэтому backup не возобновляется между DDL и handoff/resume CP. Если044 не
применена, bounded cleanup возвращает canonical043; это разрешает только
явно проверенный backup resume. Обратное восстановление CP/cohort043 данным
helper не реализовано и не объявляется готовым: API остаётся закрытым, дальнейшая
доставка требует отдельного проверенного recovery path. Статус canonical ACL
не является утверждением доступности CP либо пользовательского API.

Public sequence guard отдельно закрепляет единственную штатную
`public.goose_db_version_id_seq`: integer identity shape, dependency на
`goose_db_version.id`, owner/migrator rUw и backup none/rU, без посторонних
principals/grant options. Неизвестная public sequence отклоняется до первого
GRANT. Native regression проверяет прежний failure и отсутствие нового grant
после исправления. Применённая044 и её schema history при этом неизменны.

Безопасная локальная проверка:

```sh
make test-github-repository-scope-upgrade-postgres
make test-backup-controller-maintenance
make test-component-publication
make test-control-plane-migration
```

Capture выполняется только публичной disposable PostgreSQL-оснасткой с приватным
каталогом0700: для каждого `KODEX_GITHUB_SCHEMA_CAPTURE_MODE=normal|backup|table-only-backup`
задаются `KODEX_GITHUB_SCHEMA_CAPTURE_DIRECTORY` и
`--github-repository-scope-upgrade`, затем генератор получает
`--capture-directory` и проверяется `--check`. Ни captures, ни CLI tests
не используют live credentials или Kubernetes. Обязательные PostgreSQL18
GRANT/sequence/default-privilege semantics проверены через Context7
`/websites/postgresql/18`: [GRANT](https://www.postgresql.org/docs/18/sql-grant.html),
[ALTER DEFAULT PRIVILEGES](https://www.postgresql.org/docs/18/sql-alterdefaultprivileges.html).

Canonical PostgreSQL exception проверяется по Git-owned StatefulSet, включая
контейнер/image/commands/args/env, probes/hooks, securityContext и точный состав
volumes/mounts; дополнительные main/init/ephemeral containers запрещены.
Discovery сохраняет только hash этого проверенного публичного профиля.
YAML1.1 octal0400/0550 разбираются `python3 -I` с существующим PyYAML;
Context7 `/yaml/pyyaml` проверяет `safe_load_all`/`SafeLoader`, не Python object
constructors. Источник: [PyYAML constructor](https://github.com/yaml/pyyaml/blob/main/lib/yaml/constructor.py).

## Сохранённые workspace при ACL-only maintenance

043/044 backup restore не изменяет workspace metadata, byte storage, writer
custody или native history. Требование пустой `session_workspace_storage`
принадлежало старому переходу015–028 и не переносится на эту ACL-only операцию.
Эти старые SQL и применённая044 сохраняются неизменными.

Один shared read-only query `github-repository-scope-workspace-idle.sql`
входит в precondition до первого effect и повторяется в normalization/restore:
нет активных runs/run nodes/runtime leases/archive tasks, volume tasks в
READY/CLAIMED и volume attempts с ACTIVE grant. Expired ACTIVE не считается
CLOSED. Historical EMPTY/RESTORED/CHECKPOINT_READY/BLOCKED/WRITER_PENDING rows
не удаляются, не переводятся в released и не объявляются quiescent по этому
допуску. Full schema/ACL/retention/purge guard остаётся прежним.

Disposable native regression сохраняет полный hash retained EMPTY+BLOCKED
строк до/после canonical043 restore и перехода immutable044 с cleanup. Orphan
ACTIVE expired grant и READY volume task создаются только в отдельной
counterfactual rollback transaction; оба должны отклониться до effects.
Никакие живые workspace rows, PVC или task receipts для этой проверки не нужны.
