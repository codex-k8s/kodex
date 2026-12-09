---
id: OPS-MODEL-OFFERS-2512
title: Справочник, предложения и тарифы моделей
type: operations
status: approved
owner: developer
version: 1.0.0
updated: 2026-12-09
---

# Справочник, предложения и тарифы моделей

Связанные задачи — эпик #2510 и #2512. Установочный каталог задаёт допустимые маршруты и пределы исполнения. Справочник описывает внешние предложения. Аккаунт определяет разрешённое подключение. Runtime profile задаёт точный маршрут, модель и параметры вызова.

## Исходное состояние

| Путь | Проверка на `b6aef3578` | Пробел | Изменение |
| --- | --- | --- | --- |
| Справочник | `GET /api/v1/model-discovery` читает прошитую проекцию, provenance, retired и custom metadata | Снимок от 14 ноября, нет канонического ID, входного предела и тарифов | Обновление квалифицированного артефакта, типизированные сведения с явными неизвестными значениями |
| Подключение | Организационный и личный аккаунты имеют отдельные PWA состояния, проверку прав, credential lifecycle и видимые результаты `/models` | Выбор доступен только для установочного определения, параметры предложения скрыты | Показ источника, маршрута, предложений и проверки внутри страницы аккаунтов, переход из настройки модели |
| Модель сотрудника или помощника | `GET /api/v1/model-capabilities` связывает provider definition, account, observed catalog revision и digest | Справочные и фактически допущенные модели представлены на разных экранах, ссылки на точное предложение нет | Навигация с контекстом аккаунта и модели, повторная авторитетная проверка перед выбором |
| Редактирование | Статический файл custom overrides не обновляется при refresh | Ручные предложения и изменения из UI не сохраняются | Account-scoped версии предложения, неизменяемые редакции и проверка версии при обновлении |
| Тарифы | Токены доступны отдельно от rate limits и account budgets | Историческая оценка не привязана к тарифу конкретного provider и плана | Раздельное хранение тарифа и показ оценки при достаточных измерениях |

## Авторитетные пути

| Сценарий | Инициатор, граница и owner | Переход, повторы и потребители |
| --- | --- | --- |
| Поиск в справочнике | Пользователь организации → `GET /api/v1/model-discovery` → `PlatformQueryService.ListModelDiscovery` → проверка `organization.view` в control-plane → квалифицированная проекция | Read-only. Курсор закрепляет параметры поиска, fingerprint проекции и активные route digests. UI узнаёт дату и источник. No outbox, актуальность дочитывается по HTTP |
| Публикация импорта | Developer получает bounded public artifact и исходник схемы с digest. Утилита проверяет проекцию до замены, артефакты входят в один OCI control-plane | Невалидный import оставляет прежний комплект. Публикация OCI переключает полный комплект. Остальные источники данных сохраняются. Удалённая запись справочника остаётся `REMOVED` |
| Добавление аккаунта | Пользователь → `POST /api/v1/provider-accounts` → существующая exact command authority → проверка личного владельца либо `provider.account.manage`, проверка включённого definition → PostgreSQL | Существующий idempotency receipt. Для организации после commit публикуется `PROVIDER_ACCOUNT_CHANGED`. Личный аккаунт обновляется чтением его владельца |
| Credential и проверка API | Владелец или роль с полномочием → существующие authorization и verification commands → control-plane task/claim → авторизованный Secret Broker → exact configured HTTPS model API | `GET /models` доказывает видимость ID. Лимиты, tool calling и успешный вызов модели требуют отдельного evidence. Проверка не возвращает credentials. Состояние берётся из точного readback аккаунта |
| Чтение предложения | Пользователь → `GET /api/v1/provider-accounts/{providerAccountRef}/model-offers` → exact account owner/read guard control-plane → versioned records | Возвращаются только предложения точного аккаунта, включая сохранённые архивные записи. Закрытое чтение чужого аккаунта. No outbox |
| Ручное предложение | Владелец личного аккаунта либо пользователь `provider.account.manage` точного аккаунта → `POST .../model-offers` → owner transaction | Сервер назначает realm, account, provider, ref и номер редакции. Ключ идемпотентности связан с actor, account и canonical body. Повтор возвращает тот же результат. New metadata не добавляет право исполнения. Readback из списка предложений, no outbox |
| Правка либо архивирование предложения | Тот же actor → `PATCH .../model-offers/{modelOfferRef}` с `If-Match` → контроль точного аккаунта до версии и receipt | Успех добавляет неизменяемую редакцию и меняет текущий указатель в одной транзакции. Архивирование сохраняет историю. Ошибка и устаревшая версия не меняют указатель. Readback из списка предложений, no outbox |
| Выбор и запуск модели | Пользователь → существующий account-specific `ListModelCapabilities` и команда настройки → проверка аккаунта, allowlisted alias, свежей catalog revision и runtime preferences → immutable runtime revision и защищённый OpenCode adapter | Действующие настройки не переназначаются при refresh, архивировании или удалении. Справочная и ручная metadata не может менять host, TLS/IP, протокол, credentials, SDK либо допустимые параметры. Результат и usage читаются по прежней истории запуска |
| Оценка использования | Control-plane после выбора фактического аккаунта и модели закрепляет один действующий план и версию предложения в сохраняемой `RuntimeRevision`. Действующая lease авторизует `CompleteExecution` и фиксирует точный итоговый usage | Оценка сохраняется атомарно в прежнем `TURN_COMPLETED`, вместе с terminal readback и outbox. Повтор завершения возвращает прежнюю квитанцию. PWA показывает отдельную оценку учтённых токенов. Повторный расчёт по текущему справочнику или изменённому тарифу не выполняется |

Собственный HTTPS endpoint LiteLLM или vLLM проходит установочную code-first регистрацию. Требуются разрешённый протокол, exact base URL, закреплённые адреса, проверка TLS и утверждённые SDK и операции. В интерфейсе можно подключить аккаунт любого уже зарегистрированного definition. Отдельная регистрация произвольного endpoint из PWA потребовала бы control-plane admission и согласованной материализации exact grant в брокере, сетевом proxy и runtime. [Установочный контур](model-discovery-2139.md)

Для оценки нужны точные версия тарифа, валюта и единица, а также совместимые измерения. При включённых кешированных токенах обычный вход считается после их вычитания. Выделенные операции чтения и записи кеша учитываются по одному разу. Если тариф зависит от неизвестного региона, условия или срока кеша, оценка неизвестна. Стоимость подписки и фактические списания остаются отдельными измерениями.

Подсчёт использует итоговые наблюдаемые счётчики native-сессии в границах одной runtime revision. При отдельной ставке за рассуждения эти токены исключаются из обычного выхода. При отсутствии такой ставки они остаются частью выходных токенов. Если провайдер не вернул числовое измерение, счётчики перекрываются, нет применимой ставки или имеется несколько активных планов, событие содержит `UNKNOWN` без валюты и суммы. Терминальная оценка охватывает только учтённые токены. Сведения об отдельных HTTP-попытках не суммируются с ней.

Таблица `provider_model_offer_revisions` появляется в forward-миграции `20261209000900`. Редакции создаются действием пользователя. Исторические выполнения, которым версия тарифа не была назначена при захвате, сохраняют прежние измерения без оценки. Перезапуск bootstrap не меняет предложения и ранее назначенные тарифы.

## Источники и критерии

- Справочник получен `2026-12-09T17:15:12Z`. Исходный artifact содержит 333 поставщика и 11 123 предложения. Источник schema `1a62186137d87deaac2df9863116b62a1979e3f4` закреплён отдельно от artifact digest. [Справочник](https://models.dev/_experimental_v2.0_api.json) · [Закреплённая схема](https://github.com/anomalyco/models.dev/blob/1a62186137d87deaac2df9863116b62a1979e3f4/packages/core/src/schema-v2.ts)
- Context7 использован для models.dev и OpenCode. Возможности исполнителя сверены с закреплённым исходником OpenCode `v2.4.6`, включая typed limits и reasoning controls. Появление последующей версии само по себе не меняет квалификацию установленного адаптера. [Конфигурация v2.4.6](https://github.com/anomalyco/opencode/blob/v2.4.6/packages/schema/src/config/provider.ts)
- OpenAI и Anthropic различают обычный вход, чтение кеша и записи с разным сроком. Gemini отдельно описывает платную обработку и хранение кеша. xAI и Mistral показывают доступные модели и параметры своих API. [OpenAI](https://developers.openai.com/api/docs/pricing) · [Anthropic](https://platform.claude.com/docs/en/about-claude/pricing) · [Gemini](https://ai.google.dev/gemini-api/docs/pricing) · [xAI](https://docs.x.ai/developers/models) · [Mistral](https://docs.mistral.ai/models/)
- Для Z.ai Coding Plan отдельный endpoint и подписка. DeepSeek публикует временные тарифы. Alibaba Model Studio делит предложения по регионам, тарифам и объёму входа. Присутствие записи OpenRouter не обеспечивает доступ конкретного аккаунта к каждому upstream route. [Z.ai](https://docs.z.ai/devpack/tool/opencode) · [DeepSeek](https://api-docs.deepseek.com/quick_start/pricing/) · [Alibaba](https://www.alibabacloud.com/help/en/model-studio/model-pricing) · [OpenRouter](https://openrouter.ai/docs/api/api-reference/models/list-all-models-and-their-properties)
- Для LiteLLM цена может переопределяться оператором. У vLLM доступные IDs и инструменты зависят от конфигурации сервера. Для обоих совместимость устанавливается на зарегистрированном endpoint под его полномочиями. [LiteLLM](https://docs.litellm.ai/docs/proxy/model_cost_map) · [vLLM](https://docs.vllm.ai/en/latest/serving/openai_compatible_server/)

Проверять отдельно повреждённый импорт, одинаковый ID у двух providers, неизвестный тариф, нулевой тариф с достоверным источником, подписку, удалённую upstream запись, повтор операции, конкурирующее редактирование, закрытый аккаунт и отклонение модели вне allowlist. Живой запрос должен подтвердить выбранные account, provider, protocol, model и допустимые параметры на разрешённом тестовом подключении.

Штатные контуры проверок направления включают `python3 -B tools/dev/test_model_provider_catalog_refresh.py`, `make test-control-plane-postgres`, `go -C services/internal/control-plane test ./internal/domain/service/modeloffer ./internal/domain/service/modeldiscovery`, а также синтетические сценарии PWA `e2e/model-discovery.synthetic.spec.ts` и `e2e/provider-lifecycle.synthetic.spec.ts`.
