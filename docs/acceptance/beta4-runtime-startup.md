---
id: QA-BETA4-RUNTIME-STARTUP-1941
title: Диагностика остановки сотрудника до готовности Pod
type: acceptance
status: approved
owner: developer
version: 1.0.0
updated: 2027-01-01
---

# Отказ между загрузкой образа и готовностью сотрудника

Связанные проверки охватывают [подготовку входов #1941](../operations/runtime-initialization-failure.md),
[временный диск #1856](../operations/runtime-memory-failure.md) и
[загрузку образа #2352](../operations/runtime-image-preparation-2352.md).
Условия раннего отказа и освобождения PVC различаются. Даже подтверждённая
фаза Failed сама по себе не доказывает остановку писателя сессии.

## Матрица жизненного цикла

| Этап и источник | Проверка и срок | Действие и результат |
| --- | --- | --- |
| Владелец запуска допускает исполнителя проекта | Control Plane выбирает образ и назначает неизменяемую попытку. Runtime Controller проверяет готовность ноды, дайджесты и давность квитанции подготовки | При холодной загрузке Pod подготовки не получает билет сотрудника. Просроченная квитанция, сбой реестра, отказ допуска и отмена сохраняют прежние пути. Отказ не запускает модель |
| Создан рабочий Pod. Контроллер получил первое наблюдение до READY | GET по имени точной аренды с проверкой метаданных владельца, ревизии и попытки. Отдельно различаем фазу Failed и выход контейнера в Running | Для обычного хода сохраняется предельный срок запуска. Подтверждённая остановка до запуска основного процесса с PVC сохраняет прежний ускоренный путь |
| Срок запуска наступил во время ожидания callback | Для известной причины у Failed без READY контроллер ещё раз читает Pod до очистки. Запрос ограничен остатком аренды, контекстом исполнения и меньшим из секунды и бюджета запроса. Подтверждаем тот же UID, фазу и закрытую причину | При совпадении сохраняем причину через прежний CompleteExecution. Сроки проекции, исполнения, полномочий и callback не продлеваются |
| Ошибка workspace-init | Проверяется закрытая пара этапа и причины, привязанная к тому же UID. Совпадение включает признак проверки записи | Сохраняется RUNTIME_INITIALIZATION_FAILED с RUNTIME_INIT_*. Отсутствующая или испорченная запись для подтверждённого выхода даёт UNKNOWN |
| Выселение или нехватка памяти | Действует проверка точного сообщения kubelet и соответствующего тома. Текущее завершение OOMKilled известного контейнера имеет приоритет | Прежний код RUNTIME_UNAVAILABLE с резюме RUNTIME_TEMP_STORAGE_EXHAUSTED, RUNTIME_ENVIRONMENT_EVICTED либо RUNTIME_MEMORY_EXHAUSTED |
| Пустой или иной UID, смена причины, Running, спорная привязка, общий Pod, ошибка чтения | Не переносить предыдущее наблюдение. Успевший callback имеет приоритет | Прежняя ограниченная остановка и RUNTIME_STARTUP_TIMEOUT при подтверждённом запросе остановки. Потеря лидерства или аренды не разрешает доставку от прежнего владельца |
| Доставка и очистка | Владелец проверяет lease, fence и generation. Идемпотентность по аренде и коду отказа. Повтор при временном сбое сохраняет исходный запрос | После подтверждения сохраняется прежняя история запуска и событие владельца для API и PWA. Затем DeleteTurn с прежним протоколом остановки писателя. При конфликте ключа нет очистки по спорной доставке. Новых прав, повторов работы и событий нет |

Это локальная проверка обработки наблюдений. Исторический отказ #1941
остаётся UNKNOWN. Измерения рабочего каталога в [протоколе изоляции](beta4-runtime-isolation.md)
не устанавливают пиковое потребление отдельного тома /tmp.

## Сверка на изменениях к 86572c8e9

На исходном коде пять случаев TestTrackStartupPreservesTerminalReason
завершались ошибкой. На виртуальных часах срок запуска в 29 секунд истекал
раньше 120 секунд ожидания обратного вызова. Контроллер вызывал StopTurn
до подтверждения владельца и записывал общий тайм-аут запуска.
После исправления все пять случаев прошли. Проверены и двенадцать
дополнительных случаев, включая позднее первое наблюдение, просроченную
сверку, смену UID, иной результат инициализации, потерю аренды, выигравший
callback и конфликт квитанции. Первое наблюдение, поступившее уже после
срока запуска, не служит доказательством более ранней остановки.

Локально прошли 58 адресных тестов контроллера и 28 тестов исполнителя
верхнего уровня, а также go vet изменённых пакетов. Тест холодной загрузки
воспроизвёл виртуальные 59 секунд, перезапуск контроллера и просрочку при
чтении ноды. Повтор с реестром, PostgreSQL, настоящим Pod и PWA на этой
ревизии не проводился. Предыдущие замеры есть в [протоколе среды](beta4-runtime.md).

В корне репозитория проверить изменения можно следующими командами.

```bash
export GOMAXPROCS=2
(
  cd services/internal/runtime-controller
  go test -mod=readonly -p 1 -count=1 -timeout=90s -run '^Test(Track|RuntimeStartup|StartupClock|Initialization|ImagePreparation|RuntimeImagePreparation|ObserveRuntimeImagePreparation|TurnPodState|TerminalContainerMemory|Evicted|TemporaryStorage|CommittedMemoryObservation|WorkspaceUnboundStop|WorkspaceBind|SchedulingCapacity|RuntimeInitializer|ArtifactTransfer|ArtifactSpool(Preparation|Unlinks|Rejects)|ParallelReadOnlyInputs|ArtifactProjection|ArtifactGETSpool)' ./internal/app ./internal/workload ./internal/callback
  go vet -mod=readonly -p 1 ./internal/app ./internal/workload
)
(
  cd services/jobs/agent-runner
  go test -mod=readonly -p 1 -count=1 -timeout=90s -run '^Test(PrivateUsage|ManagedQuota|FileQuotas|CanaryDoesNot|CanaryEnforces|WritableUsage|WorkspaceTemporarySlot|InterruptedCompletion|ArtifactInitialization|Initialization|MaterializeBoundWorkingDirectory|InitialArtifact|ExecutorPinsInitialization|WorkspaceEntryRemoval)' ./internal/workspace ./internal/managedworkspace ./internal/callback ./internal/app
)
```

В отдельной тестовой установке сверить точные образы и один ход при
холодной загрузке. Затем проверить отказ получения синтетического входа до
READY. После удаления Pod открыть историю заново и сравнить причину с
квитанцией владельца. Проверить отсутствие вызова модели, повторной работы
и новых результатов при отказе. Не создавать дефицит ресурсов на общем узле.
