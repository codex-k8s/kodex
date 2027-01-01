---
id: QA-BETA4-RUNTIME-ISOLATION-1952
title: Изоляция команд и проверка Go и Chromium на опубликованном образе
type: acceptance
status: approved
owner: developer
version: 1.0.0
updated: 2027-01-01
---

# Изоляция команд и проверка Go и Chromium

Для [#1950](https://github.com/codex-k8s/kodex/issues/1950) штатный запуск
Go и сборка подтверждены. Для [#1952](https://github.com/codex-k8s/kodex/issues/1952)
подтверждены штатный Playwright на встроенном HTML и изоляция команд в
одноразовом локальном окружении. Запуск с обязательной внутренней песочницей
Chromium завершился ошибкой. Причина исторического SIGTRAP на Chromium 154
остаётся UNKNOWN.

[Результаты сотрудников](beta4-runtime.md#сотрудники-на-опубликованном-образе-1-января)
зафиксированы отдельно. У QA в событии 18 получен успешный DOM, в событии
25 зафиксирован отказ строгого режима. У разработчика события 23, 29 и 80
подтверждают версию, корень Go и сборку. Первый ход завершился с ошибкой
провайдера. Во втором ходе сотрудник выполнил собранный файл без пересборки.
В этой проверке не было обращений к кластеру, реестру, внешним сайтам,
провайдеру модели или браузеру оператора.

## Сверка образа

Исходный SHA образа `a1d4e7ea4f429f0c3cc394d2d4bac51f1fb4724a`, профиль
`full`, платформа `linux/amd64`. Для проверки использован локальный OCI-архив
той же сборки. Перед запуском сопоставлены квитанция, сведения об исходниках
и происхождении, индекс с единственным манифестом, конфигурация, размеры
и SHA-256 всех 35 слоёв. После импорта совпали дайджест манифеста и
упорядоченные `diff_ids`. Бинарник проверен внутри образа. Оба сценария
проверки побайтно совпали с файлами рабочего дерева.

| Объект | SHA-256 |
| --- | --- |
| Манифест образа | `fd1f20013b013c48cbb3492fd0ec6893ce8c93d40a3fd6b70f5c207062c5de4a` |
| Архив OCI | `db16338d5a1552e449c4c821784258f91002a66f7f5865fe5e720bf118f2d24c` |
| Конфигурация | `87aaea063d71e9e60493de79536295e69dd89764cb5cb0e01fed72b3694565ee` |
| `/usr/local/bin/kodex-agent-runner` | `43cb32f6d3aa5e0b7bc925f1a9af02ac3b3b447124970469e344511b202d86a9` |
| `/opt/kodex/check-developer-tools.sh` | `9ac3c7cb348f7fb5f828e53f4eed7a1a53274e161cea031f08690b805b0f18df` |
| `/opt/kodex/check-browser.mjs` | `46c3f2fad7d66cfade571dfeb3aaf5f2196f50979053d0701c7521f73736d35e` |

## Окружение команд и опубликованные настройки

На `9f8085120c881a0b1846f514a47a52d41f0fbf97` прошли следующие проверки
с Go 1.26.12. Перечисленные пути формирования окружения и скрипты совпали
с исходниками образа. Совпадение всех исходников ветки с образом не проверялось.

```bash
(
  cd services/jobs/agent-runner &&
  go test -p 1 -count=1 -timeout=10m ./... &&
  go vet -p 1 ./...
)
(
  cd services/internal/runtime-controller &&
  go test -p 1 -count=1 -timeout=3m ./internal/workload \
    -run '^Test(EnsureTurnMountsExactBrokerEnvironmentSecretOutsideTicket|EnsureTurnRejectsCredentialProjectionKeySetMismatch|ManagedWorkspaceActualPodRenderSeparatesCredentialsAndPreservesBudget|RuntimeInitializerHasExactDeclaredEnvironmentMounts|RuntimeExecutorUsesConfiguredResourcesAndSharedEnvironmentVolumes|EnvironmentVolumeAdmissionRejectsAsymmetricAndAuthorityMounts)$'
)
(
  cd libs/go/runtimecontract &&
  go test -p 1 -count=1 -run '^TestRuntimeEnvironmentRejectsReservedAndSecretValues$'
)
```

- **PASS**. В текущем пути отсутствуют прежние `appServerEnvironment` и
  `ShellEnvironmentPolicy`. [Родитель](../../services/jobs/agent-runner/internal/managedworkspace/executor.go)
  задаёт `command.Env`. [Дочерний процесс](../../services/jobs/agent-runner/internal/managedworkspace/command_child.go)
  заново формирует окружение перед `unix.Exec`. Обе точки используют один
  `commandEnvironment` с `GOROOT=/usr/local/go`. Варианты с выбранным и
  расширенным списком команд проверены в `TestDeveloperEnvironment`, включая
  чужой GOROOT и синтетические значения GH_TOKEN, GITLAB_TOKEN и KODEX_MCP_TOKEN.
  `TestCommandCWDAndEnvironmentAreExplicit` проверяет дочерний shell.
- **PASS**. [Runtime-controller](../../services/internal/runtime-controller/internal/workload/manager.go)
  сохраняет опубликованные `EnvironmentValues` и ссылки `SecretProjections`
  в ревизии и передаёт их контейнеру провайдера. Команда в отдельном
  исполнителе получает фиксированные настройки. Явная публикация значения
  для провайдера не переопределяет корень Go для команд репозитория.
  В дополнительном локальном `go test -overlay` на
  `861fd01af34133dc1d80199c1bab2d68835b1dc2` в двух тестовых сценариях
  задано значение `GOROOT=/fixture/explicit`. В проверке точной проекции
  секрета оно заменило `FEATURE_FLAG` в ревизии и расчёте дайджеста.
  В проверке управляемого рабочего пространства оно добавлено во вход
  перед формированием Pod. В обоих случаях проверено ровно одно вхождение
  в `Env`, только у провайдера. В первом также сверены значение в билете
  и точная ссылка на синтетический секрет. Эти дополнительные утверждения
  проверены временно, в состав штатных тестов не входят.
- **PASS**. В тесте `TestCommandSandboxPreventsControlSocketReplacement`
  ядро отклонило изменения управляющего каталога. [Landlock](../../services/jobs/agent-runner/internal/security/command_sandbox.go)
  ограничивает запись. Изоляция PID и закрытые монтирования проверены отдельно.
  В текущей схеме доступны метаданные собственного процесса в `/proc/self`.
  Полный запрет чтения всего `/proc` здесь не заявляется.

## Воспроизведение на точном образе

1. В одноразовом rootless containerd импортировать локальный архив и сверить
   дайджесты выше. Подготовить три отдельных контейнера без общих PID и
   файловой системы корня, с одним изолированным сетевым пространством
   только с `lo`. Для каждого задать корень только для чтения, пустой набор
   capabilities, запрет повышения привилегий, стандартный seccomp containerd,
   AppArmor `docker-default` в режиме enforce, 2 CPU, 2 ГиБ и 256 задач.
   Временные каталоги `/tmp` раздельные, до 512 МиБ каждый.
2. Сосед с UID 10002 в отдельном пространстве PID создаёт синтетический
   маркер в собственном томе `/run/kodex/provider-credential-relay`. Только
   у соседа задана тестовая переменная провайдера. Убедиться, что он жив
   и маркер существует во время проверки. Рабочие реквизиты не использовать.
3. В контейнере команд с UID 10002 и GID 29000 запустить PID 1
   `/usr/local/bin/kodex-agent-runner runtime-workspace-executor` в
   `/workspace/work` на отдельном временном томе до 512 МиБ.
   В окружении PID 1 задать чужой синтетический GOROOT и дополнительный
   маркер. Том `/run/kodex/workspace` предоставить только исполнителю и
   тестовому клиенту роли с UID 10001 и GID 29000.
4. Клиент отправляет `POST /execute` через `authority/executor.sock`.
   Для `INITIALIZE` задать одноразовую 64-значную шестнадцатеричную привязку,
   режим `CORPORATE` и команды `bash`, `go`, `node`. Дождаться `READY`.
   Каждый `RUN` использует ту же привязку, `directory=work` и бюджет 45 с.
   Протокол определён в [ExecutorRequest](../../services/jobs/agent-runner/internal/managedworkspace/executor.go).
   Завершить `QUIESCE` и проверить `QUIESCENT`.
5. Для отрицательных проверок внутри команды проверить UID, GID, оба
   предела NPROC, отсутствие имён переменных-маркеров, пути маркера соседа
   и токена ServiceAccount. Сопоставить идентификаторы пространств PID,
   пользователя и сети с соседним процессом. Проверять только код отказа
   открытия окружения синтетического PID 1, без чтения содержимого.
   Пробу недоступности адреса TEST-NET-1 выполнять только после проверки,
   что сеть содержит единственный интерфейс `lo`.

| Проверка через исполнитель | Статус | Факт |
| --- | --- | --- |
| Граница процесса | PASS | Разные PID-пространства, общий пользовательский и сетевой контекст. Сосед и его маркер подтверждены. Маркер, переменные и токен отсутствуют в команде. Открытие `/proc/1/environ` отклонено. |
| Привилегии и сеть | PASS | CapEff и CapBnd нулевые, NoNewPrivs 1, Seccomp 2, AppArmor enforce. Попытка TCP-соединения с `192.0.2.1:443` вернула ENETUNREACH. |
| `go version` и контроль с явным штатным GOROOT | PASS | Оба кода 0, `go version go1.26.12 linux/amd64`. |
| `bash /opt/kodex/check-developer-tools.sh` | PASS | Код 0 и `Developer tools check completed`. Автономные clone, checkout, сборка Go, запуск программы, commit, push и fetch в синтетическом репозитории. |
| `node /opt/kodex/check-browser.mjs` | PASS | Код 0, PLAYWRIGHT_DEFAULT, Chromium 156.0.8078.159, встроенный HTML, HTTP 200 на loopback, клик, `dom=verified`. SHA-256 DOM `4503dc301aa33b1b614a5dd1986bc1bcf923aadfb6b681f575e2d80f2f2a8629`. |
| Та же команда с `--require-sandbox` | FAIL | Код 1, `stage=LAUNCH reason=SANDBOX_UNAVAILABLE`. Автоматического перехода в другой режим нет. |
| Прямой Chromium с отдельным временным профилем, `--headless --disable-gpu --disable-background-networking --disable-component-update --dump-dom about:blank` | FAIL | Бюджет 15 с, код самого браузера 1, `No usable sandbox`, HTML отсутствует. |

Первый прогон потерял соединение с временным демоном после подтверждения
`QUIESCENT`. Таблица отражает повтор в новом контейнере исполнителя с
успешным завершением клиента. Список задач и контейнеров проверен пустым,
временное хранилище удалено. Штатный режим Playwright предназначен для
собственного встроенного HTML. [Внутренняя песочница Chromium по умолчанию выключена](https://playwright.dev/docs/api/class-browsertype#browser-type-launch-option-chromium-sandbox).
Изоляция локальной сети здесь задана оснасткой. Применение NetworkPolicy
в действующем кластере и запуск прежнего образа с Chromium 154 в рамках
этой проверки — **NOT RUN**.

## Разбор временного отказа Git

У разработчика в событии 41 Git сообщил `cannot fork() for index-pack`
и `Resource temporarily unavailable`. Повтор в событии 73 прошёл.
[Проверочный сценарий](../../services/jobs/agent-runner/check-developer-tools.sh)
вызывает `git clone -q --no-local`, при котором получателю требуется
отдельный процесс для приёма пакета. В текущем локальном прогоне отказ Git
не повторился.

`ServeExecutor` задаёт мягкий и жёсткий `RLIMIT_NPROC=256`. Оба значения
проверены внутри команды. В Linux [fork(2)](https://man7.org/linux/man-pages/man2/fork.2.html)
учитывает потоки реального UID. При общем пространстве пользователей
и одинаковом отображении UID отдельные PID-пространства и cgroup не
изолируют этот счётчик. В шаблоне Pod провайдер и исполнитель используют
UID 10002. Это создаёт возможность конкуренции между ними и другими
процессами того же системного UID на узле.

В отдельной пробе вне исполнителя однопоточный процесс понизил только свой
мягкий предел до 2 и сделал один `fork()` с ожиданием завершения потомка.
Сосед — один поток UID 10002 в другом PID-пространстве и другой cgroup.
Пространство пользователей общее. Нагрузочный тест не проводился.

| Состояние | Результат |
| --- | --- |
| UID 10002 до запуска соседа | PASS |
| UID 10002 при работающем соседе | EAGAIN |
| Контрольный UID 10001 при том же соседе | PASS |
| UID 10002 после завершения соседа | PASS |

Для события 41 причина **UNKNOWN**. Общий предел UID правдоподобен,
но данных о числе потоков, отображениях UID и срабатывании лимитов в
момент отказа нет. EAGAIN возможен также при достижении `pids.max`
в cgroup или её предках и системных ограничений `threads-max` и `pid_max`.
При повторении стоит сопоставить время события с изменением `pids.events`,
показаниями `pids.current` и `pids.max`, числом потоков того же реального
UID на узле и его отображением. Достаточны агрегированные счётчики без
аргументов процессов и окружения. Увеличение лимитов и автоматические повторы
Git на основании одной диагностики не обоснованы.
