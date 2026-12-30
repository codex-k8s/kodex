---
title: Проверка открытых задач и выпуск третьей беты
type: acceptance
status: approved
owner: manager
updated: 2026-12-30
---

# Третья бета Kodex

Срез от 30 декабря 2026 года. В репозитории 135 открытых задач и один
[PR #2583](https://github.com/codex-k8s/kodex/pull/2583). База
`a5a519a60d2f263b142fa5996c296996d273126e`. Целевой срок — вечер
2 января 2027 года по Саратову.

## План

- [x] Сверить основной код и предыдущий [журнал проверок](verification-2143.md).
- [x] Для каждой карточки сопоставить требования с реализацией и проверкой.
  Закрывать подтверждённые задачи с доказательством и обновлять эпики.
- [x] Подтвердить состояние архива журнала #2111. На `433379362` прошли
  30 проверок и публичная сверка архива. Лимит активного файла сохранён.
- [x] #2582 и #2143. Проверить доступность при отказе ClamAV и доставку
  уведомления о согласовании текста. См. [результаты](verification-2143.md).
- [ ] #2562. Разделить ожидание первой дельты, простой и общий срок обращения.
  Отобразить результаты по каждому запросу, отдельно от итога хода.
- [ ] #2563. Проверить обработку фотографий и таблиц самим сотрудником,
  сохранить исходные документы без автоматического разбора платформой.
- [ ] #1969. Не прерывать весь список при недоступности одного пакета.
- [ ] Проверить область оставшихся сценариев #2256, #2480, #2260 и #2537.
  Различать автономные стенды, имитацию транспорта и работающую установку.
- [ ] Повторить тесты затронутых компонентов, статические проверки,
  рендер, проверку прав, Chrome на двух ширинах и проверку восстановления.
- [ ] Проверить итоговый SHA, статус проверок и обсуждения, слить после
  прохождения допуска. Выпустить v0.1.0-beta.3, сверить тег с main,
  подписи, полный комплект и доступность образов. Обновить статусы.

## Сроки запросов модели, #2562

| Путь | Полномочия и состояние | Исход и потребитель |
|---|---|---|
| Редактор окружения → существующий HTTP API → шлюз → команды конфигурации Control Plane | Владелец проверяет роль, область, ожидаемую версию черновика и ключ команды. Настройки первого фрагмента и паузы входят в политику ресурсов и хеш. | Некорректные значения отклоняются до публикации. Новая ревизия применяется к следующему исполнению. Историческая политика сохраняется. |
| Выдача → runtime-controller → RunnerInput → OpenCode | Контроллер передаёт сроки только по выданному исполнению. Runner ограничивает обращение временем хода. Заголовки и служебные события не заменяют прогресс. | Дельта текста, рассуждения или вызова инструмента продлевает только срок простоя. Завершение, разрыв, отмена потребителем и истечение срока освобождают наблюдателя. Наблюдатель не повторяет запросы или инструменты. |
| Попытка HTTP → локальный callback → runtime-controller → RPC → контрольная плоскость | Идентичность выведена из проверенной аренды, поколения и ревизии. Ключ попытки и существующий механизм квитанций сохраняются. | TURN_PROGRESS хранит ограниченные метаданные. История и WebSocket используют прежние правила чтения. Текст, аргументы, секреты и причины из непроверенного сообщения не копируются. |
| Продолжение, отзыв, отмена и истечение | Действуют прежние проверки выдачи, завершения и отзыва. Отдельная попытка транспорта не создаёт право запуска, новый ход или повтор внешнего действия. | Отдельного доменного события нет. Состояние хода читается по записи выполнения. Отсутствие измерения не трактуется как нулевая задержка. |

### Проверка длительности и повторов

На `a6da59e01` прошли тесты и `go vet ./...` в agent-runner,
26 проверок Node.js и восемь сценариев TestNativeV2RequestDeadline
с OpenCode 2.4.6. HTTP-сервер теста считает фактические запросы
и измеряет время до разрыва соединения. Для повторения укажите путь
к этому бинарнику в `KODEX_TEST_OPENCODE_BINARY` и в каталоге
`services/jobs/agent-runner` выполните
`go test -count=1 -v -run TestNativeV2RequestDeadline ./internal/opencode`.

| Ответ тестового сервера | Запросы | Итог |
| --- | ---: | --- |
| Полный поток | 1 | Ход успешен |
| Нет заголовков или есть только служебные события | 1 на сценарий | Соединение закрыто через 1,005–1,006 с |
| Нет первой дельты или нет прогресса после неё | 1 на сценарий | Соединение закрыто через 0,999–1,007 с |
| Исчерпан общий срок запроса | 1 | Соединение закрыто через 5,001 с |
| HTTP 429 и успех | 2 | Ход успешен |
| Два ответа HTTP 429 | 2 | Ход завершён с ошибкой |

До ограничения повторов SDK два теста с отсутствующей первой или следующей
дельтой обращались к серверу дважды и показывали успех за счёт второго
ответа. Теперь повтор при HTTP 429 ограничен оставшимся общим сроком.
Проверены исходники v2.4.6, включая обработчик повтора сессии. Эти
измерения относятся к локальному HTTP-серверу.

## Проверки после отбора

- [x] #1730. На `d0bdf654d` прошли шесть проверок приватного файла, в том
  числе сохранение специальных символов и отказ при несовпадении.
  В новом профиле Chrome вошли владельцем через Keycloak с проектной парой.
- [x] #1968. В отдельном проекте через Chrome без перезагрузки созданы
  и проверены инструкции, опубликована ревизия 2. Восстановление первой
  создало третью. Для возврата, создания и проверки короткого черновика
  ответы команд полностью совпали с последующим GET для версий 5, 6 и 7.
  Сотрудник оставался включённым и готовым. Доступные действия изменились
  с VALIDATE на PUBLISH, ошибок Console или HTTP в карточке не наблюдали.

## Инвентаризация GitHub

Срез 30 декабря. Для отложенных задач приведено недостающее подтверждение или граница работ. Снятие прежнего профиля не подтверждает выполнение старого сценария. Проверки предыдущих версий сохраняют собственный SHA.

### Взяты в #2583 на момент отбора (20)

| Задача | Основание и остаток |
|---|---|
| [#2582](https://github.com/codex-k8s/kodex/issues/2582) | Три действующие реплики и две изолированные. Подтверждены вход, текстовый ход, отказ файлов при просрочке и приём после восстановления. См. verification-2143.md. |
| [#2563](https://github.com/codex-k8s/kodex/issues/2563) | В образе есть Tesseract. Проверяем локальную команду для русского текста и таблиц, число проходов, независимую проверку XLSX и время модели. |
| [#2562](https://github.com/codex-k8s/kodex/issues/2562) | В model_measurement.mjs был только общий предел. Нужны три таймера, причина остановки и проверка фактических повторов SDK. |
| [#2537](https://github.com/codex-k8s/kodex/issues/2537) | 1fa842d7b, docs/acceptance/pdlc-after-beta2.md. Jira 9.12.8 приняла правку и вернула текст. После потери ответа расхождение времени на 1 мс оставило UNKNOWN без повтора. Нужен путь сотрудник → решение → страница Jira. |
| [#2480](https://github.com/codex-k8s/kodex/issues/2480) | d11ada8b9. Отдельный Git и CI, подпись, 26 загрузок OCI, неверный ключ и смена тега проверены. Образы содержали только метаданные, GitHub API имитировался. Нужна установка рабочего форка с очередью. |
| [#2260](https://github.com/codex-k8s/kodex/issues/2260) | docs/acceptance/beta2-pdlc-2260.md подтверждает цепочку на PostgreSQL с имитацией API. В 67e2d51d4 исправлены согласования GitLab CE. Остаётся ручной проход ролями от обращения до выпуска на одной установке. |
| [#2256](https://github.com/codex-k8s/kodex/issues/2256) | d11ada8b9, installation-after-beta2.md. На двух k3d прошли четыре профиля IdP/TLS до preflight, перенос плана и томов. Нужны четыре полные установки, повтор apply и чтение версии после восстановления. |
| [#2143](https://github.com/codex-k8s/kodex/issues/2143) | Четыре квитанции реального Telegram. Воспроизведён и исправлен пропуск уведомления по тексту. Проверки транспорта с имитацией отделены в telegram-after-beta2.md. |
| [#1976](https://github.com/codex-k8s/kodex/issues/1976) | github_collaboration.go:225–235. projectGitHubReview возвращает только ID, body, state и commit_id. TestGitHubReviewLargeIdentifierRoundtrip проверяет ID. Для create/read/list нужны проверенный URL, новый контракт и реальный COMMENT. |
| [#1974](https://github.com/codex-k8s/kodex/issues/1974) | 5967bd8ac и session-renewal-proof.test.ts. На 433379362 PASS границ 65537 и 1048576 байт, UTF-8, cursor. В integration-pilot-20261030.md живые этапы по отдельности. Нужен единый двухвкладочный прогон с повторным входом. |
| [#1971](https://github.com/codex-k8s/kodex/issues/1971) | 5967bd8ac. TestAssistantWorkflowRejectsDuplicateCapabilities и TestWorkflowCapabilityUniquenessAtMutationBoundary проверяют отказ до записи и чтение истории. Для закрытия нужен повтор через помощника с проверкой версии до и после. |
| [#1969](https://github.com/codex-k8s/kodex/issues/1969) | 890828448. Оба каталога сохраняют PACKAGE_UNAVAILABLE, обычный bundle даёт RECIPIENT_UNAVAILABLE. Новый тест воспроизвёл forbidden до правки. После неё обе группы PostgreSQL PASS, проверены отказ выдачи права и повреждённый digest. |
| [#1968](https://github.com/codex-k8s/kodex/issues/1968) | 5967bd8ac. TestInstructionCommandProjectionComponent PASS на 433379362, полный Agent совпадает с GET, включая повтор. Нет подтверждения цепочки создать → проверить → опубликовать → откатить в браузере без обновления. |
| [#1925](https://github.com/codex-k8s/kodex/issues/1925) | f82d3b990, TestServerTextBudgetUTF8Boundary и TestAssistantWorkflowTextBudgetBoundary. Раскрыта граница 8192/8193 байта. Не найден повтор сохранения шести шагов через проектного помощника на зафиксированном SHA. |
| [#1922](https://github.com/codex-k8s/kodex/issues/1922) | b273f1fbb ограничил обзор правами и проектом. На 433379362 TestOverviewEligibilityComponent PASS для отзыва и старого активного запуска за 20 завершёнными. Нужна живая проверка под ограниченным участником. |
| [#1878](https://github.com/codex-k8s/kodex/issues/1878) | runtime_secrets.go:343,654 сохраняет SERIALIZABLE для Complete REVOKE. docs/guides/protected-lifecycle.md:1247 отделяет проверенное восстановление #1876. Нужны исправление и проверка обоих порядков блокировки. |
| [#1855](https://github.com/codex-k8s/kodex/issues/1855) | 6e4f23546 устранил задержку outbox индексом и ограничил время захвата. На 433379362 TestOutboxPublishedHistoryComponent PASS. Нужны живые наблюдения RUN burst, пропуска, переподключения и отзыва прав на одном SHA. |
| [#1849](https://github.com/codex-k8s/kodex/issues/1849) | dd773e4c8 сохраняет выбор проекта. На 433379362 Chromium PROVIDERS_INTEGRATIONS и fixtures/grant-candidates.ts PASS 3/3, один синтетический READ. Для закрытия нужен один настоящий READ и сверка списка на выделенном проекте. |
| [#1730](https://github.com/codex-k8s/kodex/issues/1730) | 1682f59ed, test_local_credentials.py. Шесть тестов прошли. Для #2582 использовался действующий сеанс владельца, поэтому проверяем новый вход отдельно. |
| [#248](https://github.com/codex-k8s/kodex/issues/248) | egress-gateway.md:161–168 и distributed-security.md:2138 описывают исключение TCP/443 и штатную проверку. Нужна единая явная оговорка о границах при компрометации самого процесса, включая новый режим HTTP. |

### Отложено (15)

| Задача | Основание и остаток |
|---|---|
| [#2580](https://github.com/codex-k8s/kodex/issues/2580) | В beta2-2210.md проверен выбор маршрута. Параллельных независимых попыток, слепой оценки, выбора победителя и переноса результата в продолжение нет. Нужна отдельная модель полномочий. |
| [#1942](https://github.com/codex-k8s/kodex/issues/1942) | full-pdlc-debugging-backlog-20261030.md. Доступен SSH inspect. Не найден полный путь APPLICATION от принятого merge до передачи допущенного OCI и запуска с сохранением SQLite через отдельный Deployment Gate. |
| [#1909](https://github.com/codex-k8s/kodex/issues/1909) | role-image-builder/internal/build/materializer.go, fad2b24a7. Check по-прежнему возвращает общий ErrMaterialization. Нет подтверждённого этапа исходного падения, проверки исправления на новых Pod и сборки с допуском. |
| [#1868](https://github.com/codex-k8s/kodex/issues/1868) | docs/operations/browser-session-renewal-1086.md:159 и integration-pilot-20261030.md фиксируют только корреляцию и повторные успехи. Производитель пустого HTTP 200 модуля не установлен. Нужны корреляция и повторная проверка. |
| [#1835](https://github.com/codex-k8s/kodex/issues/1835) | public-stable-1810.md подтверждает две реплики CoreDNS. Не найдено подтверждения CAS-замены upstream с чтением Corefile, обеих записей A/AAAA, TEST Context7 и запуска помощника после изменения. |
| [#1825](https://github.com/codex-k8s/kodex/issues/1825) | Запрошен общий порядок сохранения данных перед передачей. Нет карты всех путей и подтверждения для каждого получателя. Заключение о соответствии не выдавалось. |
| [#1786](https://github.com/codex-k8s/kodex/issues/1786) | В задаче только ссылка agent-plugins.org. В contracts/integrations/v1/definitions есть пакеты интеграций и MCP, реализация формата плагинов и тест загрузки не найдены. Нужны определение области и критерии приёмки. |
| [#1729](https://github.com/codex-k8s/kodex/issues/1729) | distributed-security.md прямо оставляет доверие к workload в trusted-cluster и перенос защиты на #1729. 14 тестов рендера подтверждают ограничения пар. Нет итоговой модели угроз, миграции и доказательства изоляции. |
| [#1657](https://github.com/codex-k8s/kodex/issues/1657) | resumable_sessions.go:329–343. Сохранены предел 10 000 кандидатов и таймаут 15 с. В resumable_sessions_component_test.go нет измерения p95 ≤ 1 с на 10 000 сессий с несколькими владельцами и проверкой после рестарта. |
| [#1528](https://github.com/codex-k8s/kodex/issues/1528) | libs/go/controlplaneclient/client.go:183–198 создаёт resolver и DialLocal при старте. mvp-1470-service-identity.md фиксирует зависимость. Нет изоляции сбоя capability и проверки восстановления без рестарта. |
| [#1527](https://github.com/codex-k8s/kodex/issues/1527) | mvp-1470-service-identity.md:26–32 отдельно откладывает отзыв сертификата. Нормальная ротация authority не подтверждает доставку запрета по отпечатку и отказ на каждом RPC уже открытого соединения. |
| [#1492](https://github.com/codex-k8s/kodex/issues/1492) | 938c7f498 и runtime_materialization_resolve_proof.sql проверяют аренду, связи, поколение и сроки. Нет общего предиката текущих состояний run/node/session/turn и подтверждения совместной работы разных релизов. |
| [#1482](https://github.com/codex-k8s/kodex/issues/1482) | В package-lock.json на 433379362 все семь версий совпадают с 5db6fc957, включая openapi-ts 0.99.0 и vitest 4.1.6. Локальный npm ci прошёл. Требуются разбор применимости, обновление и штатный аудит. |
| [#1471](https://github.com/codex-k8s/kodex/issues/1471) | mvp-1470-service-identity.md:26 и service-generation-cold-start-2017.md. Есть стабильная идентичность роли. Не найдены бюджет и адресный отзыв одной реплики с проверкой работы второй и запрета после рестарта. |
| [#198](https://github.com/codex-k8s/kodex/issues/198) | Реестр идей после #179. По условиям карточки каждое предложение требует самостоятельного разбора. Не является единицей выпуска. |

### Осталась часть требований (86)

| Задача | Основание и остаток |
|---|---|
| [#2554](https://github.com/codex-k8s/kodex/issues/2554) | 0caeea8f5, roleimagebuild/dockerfile.go. Публичный FROM и проверка зеркала реализованы. beta1-installation-2256.md оставляет сборку и запуск на двух чистых целях, обновление, автономный режим и откат. |
| [#2543](https://github.com/codex-k8s/kodex/issues/2543) | Режим просмотра и матрица личных файлов реализованы в 0743bbaeb. docs/acceptance/beta1-2506.md оставляет независимые входы двух участников, администратора и владельца, проверку отзыва на всех экранах. |
| [#2532](https://github.com/codex-k8s/kodex/issues/2532) | operations-2529.md и 3f28cbefa. Для CP и API в 130 замерах замены и 213 замерах ClamAV минимум три адреса. Нет полной матрицы миграций, ротаций, сбоев с проверкой очереди и обоснований оставшихся окон. |
| [#2531](https://github.com/codex-k8s/kodex/issues/2531) | 0040ee9e0, tools/dev/operation_inventory.py. Сверка 546 файлов и 146 профилей прошла, окно мастера и сверка CLI частично проверены. Нужны проверки каждого профиля по ролям с отменой и восстановлением. |
| [#2391](https://github.com/codex-k8s/kodex/issues/2391) | image-only-upgrade-2067.md фиксирует, что проверка v0.35.2 не сняла замечание GO-2026-6253 в демоне. Исправленная поставка и повторная проверка синтетической сборки не подтверждены. |
| [#2386](https://github.com/codex-k8s/kodex/issues/2386) | 365024ea3, image-only-upgrade-2067.md. Парсер v0.31.2, daemon и CLI v0.35.2 закреплены. В beta1-2506.md рабочий BuildKit не заменяли. Нужны фактическая версия и сквозной допуск образа. |
| [#2352](https://github.com/codex-k8s/kodex/issues/2352) | cf9184ace и 1ca917959. Образ готовится до аренды, есть компонентные тесты. runtime-model-inspection-2510.md фиксирует виртуальные часы. Остаются реальный холодный запуск, отмена, рестарт и смена узла. |
| [#2263](https://github.com/codex-k8s/kodex/issues/2263) | Перечни исходников подготовлены. Личный просмотр точной версии владельцем не подтверждён. Автоматическая проверка не заменяет это решение. |
| [#2253](https://github.com/codex-k8s/kodex/issues/2253) | Эпик остаётся открытым. Установки, независимая проверка и отдельный допуск прототипа зависят от #2256, #2263, #2480 и других подзадач. |
| [#2168](https://github.com/codex-k8s/kodex/issues/2168) | docs/acceptance/integration-delivery-beta-2506.md. На 98762b8df проверены мост и PostgreSQL, отдельно SMTP/IMAP по TLS и три режима согласия. Нет отправки установленным сотрудником в разрешённый ящик и повтора после перезапуска. |
| [#2156](https://github.com/codex-k8s/kodex/issues/2156) | 98762b8df, TestSSHExecutionOwnerComponent и test-ssh-native-helper-process. Проверены отдельный шлюз, изолированный SSH и потеря ответа. Не подтверждён весь путь через UI с отзывом, sudo и отдельным execute на выбранном хосте. |
| [#2145](https://github.com/codex-k8s/kodex/issues/2145) | TestKubernetesChildGateOwnerComponent и TestKubernetesPortForwardOwnerComponent прошли на одноразовой БД. В docs/acceptance/integration-delivery-beta-2506.md нет сквозного вызова сотрудником API кластера с отзывом потока. |
| [#2140](https://github.com/codex-k8s/kodex/issues/2140) | 4633c71c3, docs/operations/sentry-integrations-2140.md и observability-integrations-2140.md. Профили и адаптеры есть. Требуется пройти чтение, согласованную запись и отзыв от сотрудника до API и аудита после перезапуска. |
| [#2139](https://github.com/codex-k8s/kodex/issues/2139) | Поиск и профили есть в a00907b00 и 4ed73fc4c. Нужна общая проверка обновления закреплённого справочника, сохранения ручных правок и разрешённого маршрута. |
| [#2108](https://github.com/codex-k8s/kodex/issues/2108) | Реальная модель, продолжение и сжатие подтверждены в runtime-model-inspection-2510.md. Остаётся квалификация строгих политик кеша и восстановления на одном установленном комплекте. |
| [#2079](https://github.com/codex-k8s/kodex/issues/2079) | runtime-resource-queue-2079.md и runtime-resource-queue-2519.md. Остаются перезапуск контроллера во время ожидания и запрос крупнее любого узла на живой установке. |
| [#2067](https://github.com/codex-k8s/kodex/issues/2067) | 8ee47e569, test_bootstrap_image_upgrade.py. Режим обновления без смены схемы и квитанции реализованы. Нет протокола двух последовательных apply на установленной цели с неизменностью пяти Job и данных. |
| [#2066](https://github.com/codex-k8s/kodex/issues/2066) | cd0fa85da, 20968c0bf. Базовые зависимости обновлены, go.mod уже на 1.26.12. В beta1-2506.md локальная проверка отделена от поставки. Нет единого доказательства допуска полного RoleImage и хода на нём. |
| [#2040](https://github.com/codex-k8s/kodex/issues/2040) | 82f7d0071. Внедрён отдельный CONNECT по точным адресам, есть TestNativeProxyIsOptionalExactAndHasNoDirectFallback. По docs/operations/native-integration-egress-2040.md не подтверждён путь личного ключа и роли в установке. |
| [#2038](https://github.com/codex-k8s/kodex/issues/2038) | 3e162bc22. Внедрены fields_json, reporter_self, миграция 035. TestJiraServerCreateFieldsRecoveryRequiresExactIntent проверяет сверку. Ещё нужна отдельная приёмка создания с полями и предпросмотром решения на Jira Server/DC. |
| [#2033](https://github.com/codex-k8s/kodex/issues/2033) | 4633c71c3. Личные ключи, предварительная проверка и UI реализованы. В docs/operations/personal-credentials-2033.md остаются сквозная запись двумя пользователями, отзыв при продолжении и восстановление установленной версии. |
| [#2030](https://github.com/codex-k8s/kodex/issues/2030) | 3ed4ff751 и portable-install.md:632–857 добавляют platform-managed OIDC. На 433379362 8/8 TestStandardOIDC*Component и 8/8 test_oidc_authority_profile.py. Нужна проверка внешнего IdP, двух организаций, отзыва и перезапуска. |
| [#1989](https://github.com/codex-k8s/kodex/issues/1989) | f7b1f08f0. tools/release/oci-publisher и buildctl-chunked-test.py проверяют небольшие части, сверку и отказ. Не найден протокол публикации полной зафиксированной поставки через ограниченный канал. |
| [#1986](https://github.com/codex-k8s/kodex/issues/1986) | 9c17c36c7. Есть infra/portable-services, проверки рендера и portable-services-native-test.py. Нет установленной проверки обоих профилей с повтором apply, сохранностью данных и подтверждением прав сотрудников. |
| [#1978](https://github.com/codex-k8s/kodex/issues/1978) | docs/acceptance/beta2-pdlc-2260.md. Поддержка, задача и делегирование связаны на PostgreSQL с имитацией GitHub. Нужны реальное обращение и ответ сотрудника через MCP, техническая задача, файлы и сверка без повтора. |
| [#1977](https://github.com/codex-k8s/kodex/issues/1977) | 68e439831, node-runner-cache-1977.md. Есть закрепление образов и подготовка узлов. installation-after-beta2.md подтверждает лишь часть свежей установки. Полный выпуск, допуск, рабочий процесс и возврат не приняты. |
| [#1975](https://github.com/codex-k8s/kodex/issues/1975) | Миграция 20261030000100_workflow_content_page.sql и TestWorkflowPDLCContentPageParameter согласуют maximum_bytes. Нет подтверждённого прохода сотрудника MCP с 4096 байтами и автоматического запуска следующего шага. |
| [#1973](https://github.com/codex-k8s/kodex/issues/1973) | Замены и причины видны в model-capacity-fallback-1973.md и beta2-2210.md. Нужна реальная доступность Terra с требуемым режимом и тест перегрузки именно на целевом маршруте. |
| [#1972](https://github.com/codex-k8s/kodex/issues/1972) | TestWorkflowEvidenceLargeReadHistoryKeepsBoundedContinuation и TestWorkflowPDLCFileBusinessRetryComponent покрывают страницы и повтор по прежним входам. В full-pdlc-debugging-backlog-20261030.md не закрыта доставка входов при новом запуске. |
| [#1967](https://github.com/codex-k8s/kodex/issues/1967) | TestIntegrationAutonomousGitHubInvocationComponent и пилот 38be75a8 подтверждают промежуточную запись и COMMENT. Нет всего прохода команды с пакетом без лишних решений и раздельными согласованиями слияния и выпуска. |
| [#1964](https://github.com/codex-k8s/kodex/issues/1964) | e0458ee17 и aeec8b4b4 проверяют подготовку тома и политику Pod. Не подтверждены все права двух UID после восстановления и повторного подключения на одном комплекте. |
| [#1953](https://github.com/codex-k8s/kodex/issues/1953) | runtime-workspace-durability-1953.md. Покрыты раздельные тома и восстановление. Открыта связанная приёмка #1964 и прохождение разработки сотрудником до передачи на ревью. |
| [#1952](https://github.com/codex-k8s/kodex/issues/1952) | runtime-browser-control-1952.md фиксирует сбой Chromium. Исправление подготовки окружения не подтверждает DOM в запущенном сотруднике. |
| [#1950](https://github.com/codex-k8s/kodex/issues/1950) | f9e11dddf и imageinventory/sandbox_exec.go задают GOROOT. Нужна компиляция сотрудником в опубликованном образе без ручных переменных. |
| [#1949](https://github.com/codex-k8s/kodex/issues/1949) | workflow_evidence_component_test.go проверяет квитанцию COMMENT, отчёт QA и Issue. В пилоте 38be75a8 есть отдельное ревью. Нужны запуск тестов сотрудником QA, реальный дефект и проверка отсутствия повторной публикации. |
| [#1947](https://github.com/codex-k8s/kodex/issues/1947) | 4f08470a4 и TestWorkflowUpstreamPlanReturnsToAuthorAndInvalidatesBothReviews реализуют возврат через решение. Нужны проверка файлов и повторных рецензий в UI, для #1830 отдельно требуется автоматический режим без промежуточного решения. |
| [#1943](https://github.com/codex-k8s/kodex/issues/1943) | TestWorkflowExceptionContextComponent и docs/operations/workflow-exception-context-1943.md покрывают комментарий решения и доступ к версиям файлов. Не найден повтор в Chrome с ответом менеджера по переданным замечаниям. |
| [#1941](https://github.com/codex-k8s/kodex/issues/1941) | runtime-initialization-failure.md и 801906fba. Стадия ошибки сохраняется. Требуется живой повтор с двумя читающими ролями и проверкой истории после очистки. |
| [#1931](https://github.com/codex-k8s/kodex/issues/1931) | cdecb775d, test_staging_capacity_preflight.py. Все 28 тестов проверки фактических ФС прошли. Нет единого протокола инцидента с замерами до/после и сверкой прежних SHA файлов, схемы и графа после восстановления. |
| [#1927](https://github.com/codex-k8s/kodex/issues/1927) | 5e8cec1e7, docs/operations/workflow-completion-planning-1927.md. Ограничены выборка и планирование SQL, три завершения укладываются в 5 с. В пилоте пройдены два шага. Ещё нужна связная сверка файла и повтора после перезапуска. |
| [#1924](https://github.com/codex-k8s/kodex/issues/1924) | TestLegacyWorkflowReworkComponent и docs/operations/legacy-workflow-rework-1924.md описывают новую попытку с отдельной квитанцией. Нужны проверка двух версий через UI/API в QA-проекте и подтверждение независимого ревью. |
| [#1911](https://github.com/codex-k8s/kodex/issues/1911) | 35312fbc8 и 0d7e30a91 ограничивают повторы. store.integration.test.ts PASS на 433379362, включая 429. Не доказаны причина медленного графа и восстановление после адресного перезапуска с единственным результатом. |
| [#1907](https://github.com/codex-k8s/kodex/issues/1907) | e1e80da3c, 9ffa043b3. backup-verification-readback-1907.md сохраняет UNKNOWN первичного отказа. Есть диагностика и регрессии блокировок. Не подтверждены повторная проверка той копии, восстановление и очистка. |
| [#1859](https://github.com/codex-k8s/kodex/issues/1859) | TestRepositoryBundlePublicationComponent покрывает публикацию пакета. В docs/operations/repository-bundle-publication-1859.md остаётся публикация сотрудником через решение с проверкой единственного коммита и потери ответа. |
| [#1858](https://github.com/codex-k8s/kodex/issues/1858) | 36815a92f. TestGitHubContentMutationByteBoundaries проверяет разделение входных 256 КиБ и ответа 64 КиБ. Не найдено обновление документа больше 64 КиБ через сотрудника и решение со сверкой SHA-256 в GitHub. |
| [#1856](https://github.com/codex-k8s/kodex/issues/1856) | provider-tmp выделен в workload/manager.go. Требуется воспроизвести вытеснение по диску и восстановление из результатов сотрудника без повторного внешнего действия. |
| [#1850](https://github.com/codex-k8s/kodex/issues/1850) | d821fc6fd и image-tools-selection.test.ts различают отсутствие и ошибку inventory. Нет подтверждения штатной публикации от системного образа с настоящим доказательством и проверкой после reload. portable-install.md:1467. |
| [#1848](https://github.com/codex-k8s/kodex/issues/1848) | docs/acceptance/business-processes-2522.md, 2a4f3d709. TestIntegrationGateFeedbackComponent покрывает раннее одобрение и отрицательные исходы. Нет повторной проверки раннего GitHub-ответа с файлом сотрудника и историей в staging. |
| [#1841](https://github.com/codex-k8s/kodex/issues/1841) | 84c6768ac добавил PREPARE_AGENT_RUNTIME_CONFIGURATION. На 433379362 testPreparedAgentRuntimeConfigurationPipeline PASS. Нужны план живого помощника, применение и чтение gpt-6.1-sol/high в следующем задании. |
| [#1840](https://github.com/codex-k8s/kodex/issues/1840) | dfc0bd663 и b4b242b60 передают полноту вплоть до интерфейса. На 433379362 TestUsageCompletenessComponent и RunTokenUsage PASS. Нужна проверка реального хода с UNKNOWN и сохранности истории после перезапуска. |
| [#1838](https://github.com/codex-k8s/kodex/issues/1838) | a2919fc46, ssh-compose-1838.md. Есть команды SSH и восстановление по журналу. В integration-pilot-20261030.md проверен inspect. Не принят выпуск сотрудником после merge и Gate с потерей ответа и повторным status. |
| [#1837](https://github.com/codex-k8s/kodex/issues/1837) | ec232e3f6, qa-test-host-firewall.md. Есть конфигурация, тесты сети и возврата. Нет свидетельства применения именно на выделенной цели, подтверждения вторым соединением и сохранности после перезагрузки. |
| [#1836](https://github.com/codex-k8s/kodex/issues/1836) | 5967bd8ac, docs/operations/integration-pilot-20261030.md. Сервер запускал QA за аналитиком до и после перезапуска. Нет полной цепочки разработки с рецензиями, возвратом автору, согласованиями и выпуском на одном SHA. |
| [#1830](https://github.com/codex-k8s/kodex/issues/1830) | docs/operations/full-pdlc-debugging-backlog-20261030.md и docs/acceptance/beta2-pdlc-2260.md. Прошли ограниченный пилот и синтетическая цепочка. Нет трёх полных живых прогонов до выпуска на одном SHA, включая перезапуск. |
| [#1826](https://github.com/codex-k8s/kodex/issues/1826) | retry-child-graph-1826.md. Исправлен граф повторов. Причина исторического NOTIFICATION_INVALID неизвестна, нет полной повторной приёмки на новых образах. |
| [#1823](https://github.com/codex-k8s/kodex/issues/1823) | Этап #1828 принят отдельно. Не подтверждены обработка всех групп дубликатов, исключений и полный повтор по текущей версии. |
| [#1812](https://github.com/codex-k8s/kodex/issues/1812) | Подготовлен ограниченный сценарий. Нужны приём почты, смысловая проверка и личное решение владельца об отправке приглашения. Работа с реальными кандидатами в выпуск не входит. |
| [#1810](https://github.com/codex-k8s/kodex/issues/1810) | 95bf54352, public-stable-1810.md. Подтверждены HTTPS, SSO, WebSocket, 2/2 и неизменность соседних маршрутов. Зафиксирован повторный сбой MIME. Нет полного протокола сетевого pull и проверки смены лидера без дублей. |
| [#1797](https://github.com/codex-k8s/kodex/issues/1797) | docs/qa/bootstrap-1797-evidence-ledger.md и docs/operations/self-development-handoff.md. Есть частичные результаты самонастройки. Не подтверждены все 65 разделов и итоговый PR команды с проверенными результатами и готовностью к ревью. |
| [#1791](https://github.com/codex-k8s/kodex/issues/1791) | 0743bbaeb, portable-install.md. Настройки владения зависимостями и проверки цели есть. Нужна полная управляемая установка на выделенной ноде, повтор с чтением владения и проверка размещения, HTTPS и OIDC. |
| [#1732](https://github.com/codex-k8s/kodex/issues/1732) | f4f28a805. В deploy-local.sh:2156 ConfigMap применяются до привязок и NetworkPolicy. 14 тестов trusted_cluster_render прошли. Не найден отчёт о первом и повторном --stage data на чистой цели с проверкой готовности. |
| [#1727](https://github.com/codex-k8s/kodex/issues/1727) | Подтверждена проверка и публикация навыка через Chrome в локальном k3d. Недоступность сканера проверена отдельно. Повтор на указанном в задаче staging не подтверждён. |
| [#1711](https://github.com/codex-k8s/kodex/issues/1711) | c53c71d9c заменил Kanban на logical-work-pages. ui-acceptance.live.spec.ts:682,696 ожидает готовые окружения и допускает FIXTURE_UNAVAILABLE. Нужна штатная подготовка обоих проектов и проверка страниц. |
| [#1708](https://github.com/codex-k8s/kodex/issues/1708) | 3c2951fa4 и ui-acceptance.live.spec.ts собирают диагностику. Причина console 4114022a… не установлена. Нужны повторы RoleImage и секретов второго проекта и итоговый широкий Chrome без этого сообщения. |
| [#1707](https://github.com/codex-k8s/kodex/issues/1707) | 3c2951fa4 и ui-acceptance.live.spec.ts учитывают HTTP_ERRORS. Не установлена причина ошибок домашнего экрана. Нужны повторные измерения на 1280 и 2560, сверка статуса и корреляции и широкий Chrome. |
| [#1687](https://github.com/codex-k8s/kodex/issues/1687) | e55535a56 сокращает повторное чтение. В store.integration.test.ts PASS обработки 429. Нет измерений пика двух вкладок одной учётной записи, причины лимита и чистого последовательного прогона wide и CFG. |
| [#1643](https://github.com/codex-k8s/kodex/issues/1643) | integration/adapter.go:504, Recover выполняет отдельные чтения Jira, Confluence, GitLab, GitHub ready и тестового журнала, иначе UNKNOWN. Нужны явная матрица всех записей и проверки потери ответа, отзыва и перезапуска. |
| [#1538](https://github.com/codex-k8s/kodex/issues/1538) | 37995c0ae, 9acaf701f, 613b907f6. Исправлены ожидание готовности и восстановление OIDC в Chrome smoke. Не подтверждена причина конкретного Failed to fetch и повтор remote-dev.sh smoke без рестартов и потери сессии. |
| [#1472](https://github.com/codex-k8s/kodex/issues/1472) | playwright.synthetic.config.ts запускает Firefox и WebKit, для WebKit голос подменён оснасткой. Нет полной матрицы MVP-UI/CFG, живых MediaRecorder и входа на двух вкладках в обеих системах. |
| [#1390](https://github.com/codex-k8s/kodex/issues/1390) | d55c5d5cc, 0b2230016. Есть authority-rotation-transition.mjs, журнал и resume. 46 тестов ротации и перезапуска прошли. authority-rotation-1390.md оставляет реальную активацию и перезапуск под нагрузкой непроверенными. |
| [#1373](https://github.com/codex-k8s/kodex/issues/1373) | authority-rotation-transition.mjs и application-restart.mjs покрывают переход и рестарт приложений. Нет доказательства адресного перезапуска ровно одной роли issuer/verifier и ротации с контролем запросов на стенде. |
| [#1223](https://github.com/codex-k8s/kodex/issues/1223) | independent-releases.md и api-release-drain-1229.md. Есть адресный выпуск и drain. Нет общего результата для повторов под нагрузкой, ротации с отказами, бизнес-эффектов и всех MVP-UI/CFG на одной версии. |
| [#1204](https://github.com/codex-k8s/kodex/issues/1204) | 95e44b543, independent-releases.md. Реализованы отдельные выпуски и переход поколений. Приёмка #1223 с отказом участника группы, возвратом и ротацией под нагрузкой не завершена. |
| [#1198](https://github.com/codex-k8s/kodex/issues/1198) | 7ada203d8, mvp-1198-runtime-proof.md. Привязка выдачи к аренде и диагностика добавлены. Не найдено отчёта повтора CODEX_SHELL с сопоставлением Pod, файлов, результатов и отдельного отказа квоты. |
| [#1031](https://github.com/codex-k8s/kodex/issues/1031) | 5c50b5c69, prototype-review-handoff-1031.md. Слиты 13 исходных PR и есть множество отдельных приёмок. Не подтверждены все 61 UI и 3 CFG со всеми вариантами, внешним STT, квотами и итоговым профилем на одной версии. |
| [#1017](https://github.com/codex-k8s/kodex/issues/1017) | В run-activity.ts и RunTranscript.test.ts уже есть read_file и безопасное представление вызова. Полный журнал прочитанных в Git документов и привязка прочтений к результату отсутствуют. Новый исполнитель использует OpenCode. |
| [#1016](https://github.com/codex-k8s/kodex/issues/1016) | Чтение большого результата исправлялось в #1972. Не подтверждён адресный повтор неоднозначного отказа без дублирования ранее завершённых узлов и согласований. |
| [#1003](https://github.com/codex-k8s/kodex/issues/1003) | e04cf986f, backup-restore.md. Есть контроллер, точные версии S3, retention и восстановление по допуску. Нет общей проверки всех категорий из уточнения, включая архивы сессий и исключение восстановления PURGED. |
| [#993](https://github.com/codex-k8s/kodex/issues/993) | 4e5864381, scheduler_component_test.go и docs/acceptance/business-processes-2522.md подтверждают расписание, паузу и архив. В docs/domains/automations-processes.md ARCHIVED терминален. Требование restore нужно согласовать с контрактом. |
| [#849](https://github.com/codex-k8s/kodex/issues/849) | Ложных ссылок на kodex-image-pull больше нет, test_portable_component_secrets.py проверяет выдачу конфигурации. portable-install.md:1362 оставляет настройку узла оператору. Нужен свежий pull на existing Kubernetes без неё. |
| [#776](https://github.com/codex-k8s/kodex/issues/776) | tools/install/observability_profile.py и portable-install.md поддерживают явное отключение. Не найден полный профиль установки закреплённого Collector, Relay и управляемой выдачи DSN с проверкой готовности. |
| [#518](https://github.com/codex-k8s/kodex/issues/518) | staging-capacity-preflight-1931.md и node-runner-cache-1977.md покрывают проверку дисков и кэш узла. Нет общего плана хранения выпусков и GC реестра с защитой текущего кандидата, возврата и сверкой дайджестов. |
| [#256](https://github.com/codex-k8s/kodex/issues/256) | 1f861f2ea снял исходный профиль. В runbooks/image-supply-chain.md сохранены требования допуска, mTLS и сверки. Квалификация этой цепочки для актуальной поставки открыта в #1977. Старый Vault и вывод Kaniko не подтверждены. |
| [#255](https://github.com/codex-k8s/kodex/issues/255) | 1f861f2ea удалил старый профиль. public-stable-1810.md и backup-restore.md покрывают реплики и копии. Нет полного восстановления с PITR, JetStream, потерей узла и замерами RPO/RTO. |
| [#250](https://github.com/codex-k8s/kodex/issues/250) | Долговременная память существует. У задачи есть зависимость от отдельного решения после #197. Не подтверждены все критерии поиска и замены версий. Данные не очищались. |
| [#216](https://github.com/codex-k8s/kodex/issues/216) | Профиль GOV-DOC-003 действует. Полное распространение стратегии после прототипа требует отдельного решения и прогона на выбранном сервисе. |

### Подтверждено и закрыто (9)

| Задача | Основание и остаток |
|---|---|
| [#2510](https://github.com/codex-k8s/kodex/issues/2510) | Подзадачи #2511–#2516 закрыты. Продолжение после замены Pod, два адресата Mattermost, модели и диагностика подтверждены в runtime-model-inspection-2510.md и beta2-diagnostics-2515.md. |
| [#2111](https://github.com/codex-k8s/kodex/issues/2111) | На 433379362 прошли 30 тестов selfdev-journal-archive и --verify. Сохранены 22 файла и исходный срез 239207 байт. Активный журнал 90454 байта. |
| [#2086](https://github.com/codex-k8s/kodex/issues/2086) | 7654d68eb, c7c803cc9, 5bde843a5. На 433379362 TestArtifactOptionalRuntimeComponent PASS для NOT_SCANNED, повтора, чтения и вложений. Отдельная установленная приёмка не заявляется. |
| [#2081](https://github.com/codex-k8s/kodex/issues/2081) | 5a0bdac06 и docs/acceptance/crawl-2552.md. Повтор PostgreSQL PASS в TestIntegrationGateFeedbackComponent, включая APPROVE_LARGE, UTF-8, страницы до EOF, SHA-256 и отмену. TestIntegrationOutcomesClosedPage также прошёл. |
| [#2046](https://github.com/codex-k8s/kodex/issues/2046) | 00935bbdb, 94d7c21b7. test_complete_optional_render_binds_images_provider_and_egress прошёл за 479,7 с. Проверены authority, digest и аннотации обоих вариантов текущего единого OpenCode. Внешнюю установку не повторяли. |
| [#1851](https://github.com/codex-k8s/kodex/issues/1851) | c3b489f4f, b46292118, 1ee9923d1 восстановили снимки и чтение после WS. На 433379362 Chromium PROVIDERS_INTEGRATIONS PASS 3/3 в 390, 768 и 1440, с проверкой выбора и выдачи. Изменён лишь занятый порт копии. |
| [#1814](https://github.com/codex-k8s/kodex/issues/1814) | docs/operations/artifact-antivirus-admission-1814.md:216–240. В PR #1815 подтверждены настоящий EICAR, CLEAN на 42 байтах, повтор без дубля, карантин HTML и 403, браузер, PostgreSQL и аватары. |
| [#1731](https://github.com/codex-k8s/kodex/issues/1731) | f4f28a805 заменил pin на jq=1.8.2-r0. build-local-image-supply-chain.sh требует сверки OCI digest. assistant-prototype-debug-1763.md:7701–7708, 7839–7840 подтверждает штатную сборку и readback supply-chain. |
| [#1000](https://github.com/codex-k8s/kodex/issues/1000) | На 433379362 TestBootstrapComponent/enterprise_access_restricts_exact_agent_and_project PASS с каталогом, без его подготовки FAIL. OIDC, роли, области и симуляция есть в access.go, отрицательные роли в access-check.synthetic.spec.ts PASS. |

### Относится к снятому профилю (5)

| Задача | Основание и остаток |
|---|---|
| [#531](https://github.com/codex-k8s/kodex/issues/531) | 1f861f2ea удалил direct-production. web-first-platform-reset.md отменяет его манифесты. Точного профиля и пары labels из условия больше нет. Актуальный одноимённый генератор не разрешает старое удаление. |
| [#499](https://github.com/codex-k8s/kodex/issues/499) | 1f861f2ea и web-first-platform-reset.md отменили переключатель direct-production и прежний grant. Для нынешнего запуска действуют ClaimExecution, аренда и привязка попытки из mvp-1198-runtime-proof.md. |
| [#310](https://github.com/codex-k8s/kodex/issues/310) | 1f861f2ea, web-first-platform-reset.md:355. Профиль Wave A и его broker/exchanger выведены. Нынешние архивы сессий реализованы отдельным services/jobs/session-archive. Старый протокол STS этим не подтверждён. |
| [#271](https://github.com/codex-k8s/kodex/issues/271) | web-first-platform-reset.md:355–359 отменяет migration/cutover jobs, прежний бот и их договоры. Для текущей поставки операции нет. Состояние старых серверных учётных записей этим не подтверждено. |
| [#244](https://github.com/codex-k8s/kodex/issues/244) | 152f509e7 удалил прежний transport/grpc/management/server.go и провайдеры прототипа. closedFailureCategory в текущем шлюзе отсутствует, integration/adapter.go использует SafeError и UnknownOutcomeError. Прежнего пути нет. |

## Отзыв доступа к открытому проекту, #1922 и #2584

В Chrome на локальной установке участник без назначений увидел ноль
проектов. После выдачи project.view, agent.view, run.view на один
проект появилась одна карточка с одним сотрудником без действий
изменения и запуска. После отзыва открытая вкладка сохранила содержимое
карточки и потеряла соединение. В логах шлюза ошибки NotFound на этапе
чтения AGENT повторялись после каждой попытки получить начальный снимок.

| Действие | Источник прав и запись | Событие, чтение и видимый результат |
| --- | --- | --- |
| Создать или отозвать назначение | Владелец через форму доступа. Существующая команда привязки и версия назначения в Control Plane | После события смены прав вкладка заново запрашивает состояние. Повтор чтения не меняет назначений. |
| Восстановить соединение | Сессия v2 и билет пользователя. Ссылка проекта задаёт фильтр. Доступ определяет GetProject в Control Plane | При отказе или отсутствии проекта передаётся только разрешённый каталог PROJECT с обзором без выбранного проекта. Зависимые чтения не мешают сообщить об отзыве. |
| Изменение во время начального чтения | Проверка организации и позиции журнала по GetPlatformEventCursor | Если курсор сдвинулся, прежняя сборка отбрасывается. Одиночное чтение также останавливается после скрытого проекта. Ошибка зависимости не подменяется отказом в доступе. |
| Обновить интерфейс | Текущая подписка и подтверждённый список проектов | Вкладка покидает недоступный проект. Нужна повторная проверка отзыва без перезагрузки и после неё. Нового события или фонового задания нет. |
