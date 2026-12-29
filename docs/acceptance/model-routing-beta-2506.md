---
id: QA-MODEL-ROUTING-2506
title: Модели, маршруты и диагностика первой беты
type: acceptance
status: approved
owner: developer
version: 1.0.0
updated: 2026-12-29
---

# Модели, маршруты и диагностика первой беты

Дополнение к [проверкам #2506](beta1-2506.md). Локальная самопроверка в общей
рабочей копии. При повторном запуске серверных проверок HEAD был
`e371ba68ed539efbad7ac1d6194b8c8e565c3102`. Параллельно велись изменения
других задач. Браузерные проверки выполнены до коммита на изменениях
`6737c3c4f` и `990611a77` с тестовым HTTP API.

| Задача | Результат и граница проверки |
| --- | --- |
| [#2210](../operations/catalog-runtime-diff-1046.md) | PASS. PostgreSQL проверил основной маршрут и резерв с отдельными провайдером и моделью, восстановление основного при сохранении закреплённого резерва, личные аккаунты двух пользователей и отказ при попытке прочитать чужой. В защищённой истории видны аккаунт, провайдер, модель и причина выбора. Нельзя вывести конкретную сетевую ошибку из одной причины `PRIMARY_UNAVAILABLE`. |
| [#2512](../operations/model-offers-2512.md) | PASS. Девять тестов обновления справочника проверили сохранение ручных правок, неизвестные лимиты, удалённые модели и отказ до замены корректного снимка. В PostgreSQL после изменения и архивации тарифа оценка завершённого запуска использовала закреплённую редакцию. В интерфейсе проверены создание предложения и явная нулевая цена. |
| [#2515](../operations/model-input-inspection-2515.md) | PASS. До исправления четыре формы присваиваний и многострочные ключи оставляли тестовый маркер в тексте. После исправления OpenCode 2.4.6 передал пять тестовых присваиваний локальному HTTP-обработчику. После замены этих присваиваний на маски канонический JSON совпал со снимком. Проверены идентификатор измерения, целостность, чтение частями, отказ постороннему, сроки доступа и свежесть входа. Ранее сохранённые снимки отправки остаются в исходном виде до истечения семи дней. |
| [#2578](../operations/local-model-provider-2578.md) | PASS в изоляции. Настоящие llama.cpp b13801 и Qwen3 0.6B Q8_0 на CPU. Отказ без ключа, каталог с контекстом 8192, потоковый чат без инструментов и второй диалог с единственным вызовом `kodex_get_stock`. Реальный адаптер OpenCode и тестовый бинарник Egress Gateway передали запрос с подписанным допуском. Обработчик перенаправил HTTP на Unix-сокет. Тестовый инструмент получил 1, результат 47 вернулся с тем же `tool_call_id`, ответ модели содержал 47. |

Отдельный прогон `TestPersonalModelAccountLaunchComponent` перед коммитом
`7486678c8` прошёл на базе `f15d0e89b`. Сотрудник с общим аккаунтом выполнил
`DelegateExecution` с действующей арендой. При выдаче дочернего задания
`ClaimExecution` вернул личный аккаунт исходного пользователя. Диагностика
дочернего запуска подтвердила ту же запись с причиной `PERSONAL`.
Запуски без готовой личной записи и без интерактивного инициатора отклонены.

## Повтор

- [Сценарий с Qwen](../operations/local-model-provider-2578.md#проверка-с-настоящей-моделью-без-кластера)
  использует `scripts/tests/opencode-llama-test.sh`. Оба запуска прошли с проверенным
  OpenCode 2.4.6. В `make test-opencode-native` прошли 31 тест Node.js
  и 35 тестов Go в пакете OpenCode, включая сжатие истории, продолжение
  сессии и проверку параметров рассуждения обоих протоколов. Пропущенный
  здесь тест с llama-server выполнен отдельной командой.
- С `-race` проверены маршруты `runtimecontract`, локальный HTTP в Egress
  Gateway и пакет `providercredential` в Secret Broker. В `tools/install`
  прошёл 51 тест сетевых ограничений, проверки TLS, публикации каталога
  и рассмотрения маршрутов.
- Для интерфейса в `services/staff/control-center` выполнены ESLint изменённых
  файлов, `tsc --noEmit -p tsconfig.e2e.json` и 270 тестов Vitest.
  В Chromium, Firefox и WebKit прошли 96 сценариев Playwright из
  `runtime-detail`, `assistant-retry`, `provider-lifecycle` и `model-discovery`
  профиля `synthetic`. Причина выбора проверена на ширинах 390, 1440 и 2900.
- Команды из корня для каталога и 12 групп на одноразовой PostgreSQL приведены ниже.

```bash
python3 -B tools/dev/test_model_provider_catalog_refresh.py
KODEX_TEST_POSTGRES_STORAGE=ram ./scripts/tests/control-plane-postgres-test.sh \
  '^Test(AlternativeProviderAccountLaunch|PersonalModelAccountLaunch|ProviderModelOfferRevision|ProviderModelProbe|ProviderRegistrationAccount|ModelProviderCatalog|ModelDiscoveryEligibility|ProviderRouteRegistration|ProviderModelCatalogExpiry|ProviderModelCatalogRetainsLegacyObservation|RuntimeActivityMessagesAndToolLifecycle|ProviderCredentialRenewal)Component$'
```

Контракты и поведение сверялись через Context7 по документации llama.cpp,
OpenCode, Docker, Go, Protobuf, PostgreSQL, Node.js, Vue и Playwright.
Версии исполняемых файлов сверялись отдельно.

**NOT RUN в этой проверке** — платные API, публикация маршрута из браузера
в рабочую установку, смена ключа и повтор после перезапуска платформы.
Для этих шагов ведётся отдельный [журнал первой беты](beta1-2506.md).
