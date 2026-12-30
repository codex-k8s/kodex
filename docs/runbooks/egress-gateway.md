---
id: RUNBOOK-MC-015
title: Регламент эксплуатации Egress Gateway
type: runbook
status: approved
owner: SRE
version: 1.2.3
updated: 2026-12-30
---

# Egress Gateway Runbook

## Назначение и ownership

`egress-gateway` — platform deployable в namespace `kodex-system`.
Repository owner управляет schema, immutable policy, expected revision/digest,
образом, Service и endpoint labels. Gateway не владеет provider management
lifecycle и не имеет application credentials. Production rollout, rollback и
любое обращение к live cluster выполняются только после отдельного owner OK.

## Безопасный readback

Technical Service
`egress-gateway-technical.kodex-system.svc.cluster.local:9090` с
`publishNotReadyAddresses=true` публикует:

- `/healthz` — жив ли собственный процесс, без сетевых вызовов;
- `/readyz` — одновременно ли process `READY`, policy `ACTIVE` и resolver
  `VALIDATED`;
- `/policy` — только `processState`, `policyState`, `revision`, canonical
  SHA-256 `digest` и `resolverState`;
- `/metrics` — bounded-cardinality service metrics.

Эти endpoints доступны только точному monitoring namespace/Pod selector.
Readback не принимает hostname, policy, destination или credentials от caller.

Для обычного обращения к модели на `8084` сравните изменения
`kodex_egress_gateway_model_post_outcomes_total` у готовых реплик за окно
исполнения. `forwarded` с `4XX` или `5XX` показывает, что шлюз передал ответ
провайдера. `upstream_tls` с `NONE` указывает на сбой TLS до заголовков.
`proxy_io` с `2XX` указывает на сбой передачи после заголовков. Счётчик
агрегирует вызовы без идентификаторов. В общем трафике корреляция с одним
запросом требует отдельного подтверждения по времени или изолированной проверки.

Чтобы различить отказы провайдера, сравните за то же окно
`kodex_egress_gateway_model_post_http_errors_total` по `status_class` и `code`.
Счётчик увеличивается при получении заголовков ответа на разрешённый модельный
POST, в том числе если поток позднее оборвался. Метка `code` содержит только
`400`, `401`, `403`, `404`, `408`, `409`, `413`, `422`, `429`, `500`, `502`,
`503`, `504` или `OTHER` в соответствующем классе. Например, `429` указывает
на ограничение со стороны upstream, но код сам по себе не раскрывает его вид.
Сформированный шлюзом `502` после сбоя соединения или TLS учитывается только
в прежнем счётчике исходов без класса upstream. Оба семейства сохраняют только
агрегаты без URL, заголовков, текста запроса или ответа.

Для Prometheus с замерами до и после окна исполнения:

```promql
sum by (status_class, code) (
  increase(kodex_egress_gateway_model_post_http_errors_total[5m])
)
```

Для единичной проверки нового ряда сравните `/metrics` у тех же готовых Pod
до и после тестового запуска. Если Pod перезапустился или начального замера
нет, отсутствие прироста в Prometheus не подтверждает отсутствие отказа.
Регрессия `TestModelPOSTOutcomes` проверяет `400` и `429` через подписанный
CONNECT к локальному тестовому серверу. Внешний вызов для этой проверки не нужен.

Тот же consumer URL
`http://egress-gateway.kodex-system.svc.cluster.local:8080` обслуживает
HTTP CONNECT и узкую compatibility-проверку: только bodyless `GET /readyz` без
query получает `204` при том же effective readiness либо `503`. Иные методы и
пути на `8080` закрыто отклоняются; consumer не получает доступ к `9090`.

Для опубликованных `OPENAPI_MCP` подключений используется отдельный listener
`egress-gateway:8083`. Его policy поступает только из закреплённой проекции
control-plane: набор точных HTTPS origin, проверенных DNS-адресов и поколения.
Пустой набор origin является штатным до первой публикации: `GET /readyz` на
`8083` возвращает `503`, при этом общая готовность Pod и остальные listener
не зависят от наличия интеграций. Произвольный `CONNECT` вне проекции
закрыто отклоняется. Проекция не содержит credential values.

## Каталог модельных маршрутов

Установка с модельными маршрутами монтирует отдельный `provider.json` из
неизменяемого ConfigMap. Одновременно задаются
`EGRESS_GATEWAY_MODEL_PROVIDER_CONFIGURATION_FILE` и
`EGRESS_GATEWAY_MODEL_PROVIDER_CONFIGURATION_SHA256`. Некорректный файл
переводит Egress Gateway в `INVALID` и оставляет доступным технический
вход для проверки готовности. В установке с отложенным подключением
модельного провайдера обе переменные отсутствуют.

В `GET /policy` на `9090` поле `digest` относится к базовой политике,
а `modelProviderCatalogDigest` к проверенным байтам каталога. Сверяйте оба
значения для каждого обновлённого Pod. Для почтового, интеграционного и
native-профилей отдельно проверяйте готовность их входов с учётом
ожидаемого состояния проекции. Перед первым переходом со встроенного
каталога требуется выпуск новых проекций при смене базового дайджеста.
[Порядок перехода](../operations/model-offers-2512.md#заявка-на-подключение-собственного-адреса).

## Alerts и первичная диагностика

### EgressGatewayUnavailable

1. Проверить число available replicas и причину restart без вывода env values.
2. Сверить image digest и immutable ConfigMap revision с review-approved
   rollout.
3. Проверить, что probes используют `9090`, а Service выбирает точные endpoint
   labels.

### EgressGatewayNotReady или EgressGatewayPolicyInactive

1. Получить `/policy` через утверждённый monitoring path.
2. Для `policyState != ACTIVE` сверить expected revision/digest Deployment с
   canonical digest review-approved `policy.json`. Не менять ConfigMap на
   месте.
3. Для `resolverState != VALIDATED` проверить exact DNS NetworkPolicy к
   `kube-system` и bounded A/AAAA ответы. Не добавлять plaintext, host resolver
   или stale fallback.
4. Сверить каждую scraped replica: alert сравнивает число `up` с числом
   `ready=true`/`policy_active=1`, поэтому старая healthy replica не скрывает
   новую `INVALID`/`NOT_READY` replica, а полностью отсутствующий ряд
   готовности явно считается нулём.

### EgressGatewayUnsafeDNSAnswers

1. Считать событие возможным rebinding или ошибкой authoritative DNS.
2. Не добавлять rejected address в allowlist и не очищать проверки
   special-purpose ranges.
3. Убедиться по метрикам, что после reject не было нового successful literal
   dial. Hostname/IP в labels и logs отсутствуют по контракту.

### EgressGatewayClientHelloRejections

Проверить настройку `HTTPS_PROXY` consumer и наличие обычного видимого SNI.
Missing, duplicate, malformed, mismatched SNI и ECH закрыто отклоняются. Не
включать TLS termination, MITM certificate или ослабление hostname/CA checks.

### EgressGatewayLiteralDialFailures

Проверить доступность внешнего `TCP/443` после успешной DNS validation и
resource pressure gateway. Не добавлять fixed SaaS IP, hostname dial или
вторичное DNS-разрешение в `net.Dialer`.

### EgressGatewayConnectionLimitRejections

Проверить `active_connections`, global/per-source limits и длительность
tunnels. Alert означает устойчивые rejects с закрытой причиной
`connection_limit`; readiness при saturation намеренно может оставаться `1`.
Не увеличивать лимиты без проверки memory/file-descriptor budget.

## Проверка сетевой границы

### Штатная работа

Сверьте пары потребителей и портов в итоговом рендере с
[базовой NetworkPolicy](../../deploy/k8s/base/egress-gateway/networkpolicy.yaml).
Для каждого входа проверяйте namespace, метки Pod и назначение порта.
Например, для сквозного CONNECT на 8080 предусмотрены Secret Broker,
Integration Gateway и материализатор поставки. Управляемое чтение страниц
приходит от Runtime Controller на 8087. Потребители не наследуют внешний
доступ шлюза.

Перед исходящим соединением сквозной CONNECT сверяет имя, SNI, адреса DNS и
версию политики. Процесс ограничивает количество соединений и сроки обработки.
Для `OPENAPI_MCP` дополнительные разрешения CIDR не сужают общее разрешение
TCP/443. Проверяйте все правила, которые выбирают Pod, в совокупности.

### При компрометации процесса

Собственная проверка разрешённых доменов не ограничивает произвольный код
внутри шлюза. У исходящего TCP/443 нет ограничения по адресу назначения.
В базовом рендере отдельно разрешены DNS к kube-dns по TCP/UDP 53,
TCP/8443 к Traefik и TCP/80 для публичного HTTP с исключениями диапазонов
адресов. Проверку подписи запроса на чтение выполняет штатный процесс.
Дополнительные разрешения выбранного профиля учитывайте по итоговому рендеру.

1. Проверьте [параметры контейнера](../../deploy/k8s/base/egress-gateway/deployment.yaml).
   У шлюза нет реквизитов приложений и провайдеров, токена ServiceAccount,
   служебных прав RBAC, `hostNetwork`, привилегированного режима и томов хоста.
   Действуют непривилегированный UID, запрет повышения прав, корневая
   файловая система только для чтения и лимиты CPU и памяти. При оценке
   инцидента учитывайте собственные ключи подписи и TLS шлюза.
2. Сверьте события Kubernetes, сигналы доступности и предупреждения об
   исчерпании лимитов. Сроки и лимиты соединений, метрики, журналы и состояние
   готовности зависят от работающего кода. Их нельзя использовать как
   единственное доказательство целостности шлюза.
3. Для возврата используйте согласованный выпуск по процедуре ниже. Учитывайте
   отдельное восстановление доверия к затронутым ключам. Усиление независимой
   сетевой изоляции требует отдельного решения владельца, без расширения
   разрешений потребителей.

## Code-first rollout и rollback

Environment render создаётся только через
`tools/render-egress-gateway.sh staging|production <sha256> <registry-fqdn>`.
Renderer отклоняет zero/mutable digest, неизвестное окружение, cluster-local
registry host, отсутствие единственного image input и любой оставшийся zero
digest. Он не выполняет apply.

Новая policy revision изменяет review-approved `policy.json`, expected
revision/digest и получает новое hash-suffixed immutable ConfigMap name;
Deployment reference переключается Kustomize автоматически. Существующий
immutable объект не редактируется и не удаляется. Rollback повторно выбирает
ранее review-approved render с прежними image digest, expected revision/digest
и прежним content-addressed ConfigMap, создавая обычный rollout.

## Failure policy

Invalid, partial или digest-mismatched policy не открывает readiness и не
обслуживает CONNECT; technical runtime остаётся доступным для ограниченного
`policyState=INVALID` readback без loaded revision/digest. DNS failure не использует stale snapshot; readiness
восстанавливается только после успешной полной refresh validation.

Mail readiness планирует следующую проверку по фактическому ближайшему TTL,
если он короче настроенного периодического интервала. Действующий snapshot
остаётся доступен только до собственного authoritative expiry, а новый
authoritative refresh обходит ещё действующий cache и применяется атомарно
после полной проверки всех destinations.
Ошибка refresh, смена pin либо unsafe answer немедленно закрывают mail
listener. Нижняя граница задержки `100ms` не допускает busy loop при очень
коротком TTL.

После rollback повторно сверяются `/policy`, readiness, Service endpoints и
NetworkPolicy. Удалять CNI deny rules или давать consumer прямой внешний HTTPS
для ускорения восстановления запрещено.
