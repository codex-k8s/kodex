---
id: EXT-MC-002
title: Egress gateway
type: service
status: approved
owner: security
version: 1.4.1
updated: 2026-12-30
---

# Egress gateway

## Startup с необязательными projections

Отсутствующая или неподходящая mail/integration либо включённая native projection оставляет соответствующий
listener закрытым: readiness503, CONNECT не авторизуется, DNS/dial не выполняются.
Такой listener получает ёмкость общего connection budget от основного listener;
новый независимый бюджет не создаётся. Его parsing/timeouts и закрытая policy
сохраняются. Для двух исполняемых policies разные ёмкости по-прежнему отклоняются.

| Этап | Результат |
|---|---|
| Нет optional projection | Закрытый listener, общий бюджет активного gateway; остальные listeners запускаются |
| Валидная optional projection | Её policy и readiness проверяются независимо; бюджет остаётся общим |
| Startup с неверной основной policy | Все совместимые listeners остаются закрытыми |
| Cancel/restart | Общий bounded drain/join; новый процесс заново проверяет projections и полномочия |

Регрессия `go test ./...` включает полный active startup с каноническим бюджетом256,
синтетическими ключами и отсутствующими optional projections, cancel/join, отказ
CONNECT после наследования бюджета и запрет разных бюджетов исполняемых policies.
Изменение требует нового immutable gateway image; живой rollout проверяется отдельно.

`egress-gateway` — самостоятельный platform deployable для ограниченного
исходящего трафика. В профиле сквозного HTTPS он принимает только bodyless HTTP `CONNECT` к
утверждённому `FQDN:443`, проверяет фактический TLS `ClientHello` и выполняет
внешний dial только к проверенному literal IP. Gateway не завершает TLS, не
имеет application credentials и не меняет проверку сертификата либо hostname
в TLS stack потребителя. Маршруты с завершением TLS на шлюзе описаны ниже.

## Опубликованный runtime-контракт

| Параметр | Значение |
|---|---|
| Namespace | `kodex-system` |
| Service | `egress-gateway` |
| Полный Service DNS | `egress-gateway.kodex-system.svc.cluster.local` |
| CONNECT port | `8080/TCP`, имя `connect`; bodyless `CONNECT` и compatibility `GET /readyz` |
| STT CONNECT port | `8081/TCP`, имя `stt-connect`; только профиль `openai-stt` и workload `stt-tts-service` |
| Mail CONNECT port | `8082/TCP`, имя `mail-connect`; только `email-mail/email-bridge/email.transport`, отдельная immutable проекция |
| OpenAPI CONNECT port | `8083/TCP`, имя `openapi-connect`; отдельный ClusterIP Service `egress-gateway-openapi` выбирает только Pod текущего поколения owner-проекции, остальные listener не переключаются |
| Runtime CONNECT port | `8084/TCP`, имя `runtime-connect`; прежний authenticated runtime profile |
| Optional native CONNECT port | `8085/TCP`, имя `native-connect`; отдельный Service `egress-gateway-native`, только integration-gateway и immutable operator pins; по умолчанию отсутствует |
| Локальные модели | `8089/TCP`, имя `model-connect`. Только Secret Broker и только при наличии локальных маршрутов в каталоге |
| Technical Service | `egress-gateway-technical.kodex-system.svc.cluster.local`; публикует и not-ready Pod для закрытого readback |
| Technical port | `9090/TCP`, имя `metrics` |
| Endpoint Pod labels | `app.kubernetes.io/name=egress-gateway`, `app.kubernetes.io/component=platform-egress` |
| Liveness | `GET /healthz` на technical port; проверяет только жизнь процесса |
| Compatibility readiness | bodyless `GET /readyz` без query на `8080` и `8081`: `204` только при effective `ACTIVE/READY`, иначе `503`; другие non-CONNECT routes закрыты |
| Technical readiness | `GET /readyz` на technical port |
| Policy readback | `GET /policy` на technical port; только process/policy/resolver state, revision и SHA-256 digest |

Consumer задаёт
`HTTPS_PROXY=http://egress-gateway.kodex-system.svc.cluster.local:8080`.
STT использует только порт `8081`; CNI не допускает этот workload к `8080`.
Все включённые listeners делят один глобальный connection budget. При rollout новые
CONNECT и незавершённые рукопожатия закрываются сразу; установленные туннели
получают общий bounded shutdown budget для завершения эффекта, затем
принудительно закрываются. Listener ожидаются параллельно, поэтому один
долгий туннель не лишает остальные времени завершения. CONNECT проверяет
readiness до ответа и до внешнего dial.
Заголовки `X-Kodex-Egress-Revision`, `X-Kodex-Egress-Digest`,
`X-Kodex-Egress-Profile`, а для STT также `X-Kodex-Egress-Workload` и
`X-Kodex-Egress-Operation` подтверждают реально обслуживаемый snapshot на
`GET /readyz` и `CONNECT 200`. Они не принимаются как полномочия из запроса.
В `NO_PROXY` должны остаться `localhost`, loopback и внутренние зоны `.svc` и
`.svc.cluster.local`, чтобы внутренние service calls не направлялись наружу.
`NetworkPolicy` разрешает CONNECT не к объекту Service, а к указанным устойчивым
Pod labels в точном namespace и на точном порту.

На `/metrics` счётчик `kodex_egress_gateway_model_post_outcomes_total` учитывает
один итог каждого разрешённого модельного POST на `8084`. Метка `status_class`
содержит класс ответа upstream (`1XX`–`5XX`) или `NONE` до получения ответа.
`forwarded` означает передачу всего HTTP-ответа, в том числе `4XX` и `5XX`.
Причины до ответа обозначаются `upstream_dns`, `upstream_dial`, `upstream_tls`,
`upstream_timeout`, `upstream_cancelled` или `upstream_unknown`. Отдельные
`proxy_*` относятся к обработке и передаче уже полученного ответа. Маршрут с
закреплёнными IP обращается к ним напрямую. Счётчик содержит только эти категории
и не включает адреса, данные запроса и идентификаторы исполнения.

Secret Broker допускается только из `kodex-system` с обоими labels
`app.kubernetes.io/name=secret-broker` и
`app.kubernetes.io/component=secret-broker` к `8080/TCP` и `8089/TCP`. Первый
используется для внешнего каталога и авторизации устройства, второй для проверки
локальных моделей. STT и почта для брокера закрыты.
Регрессия `make test-egress-broker-network-policy` (бюджет150 секунд)
проверяет двусторонний путь и объединение правил входящего трафика в `web-only`,
чужие namespace/name/component, UDP и порты8081/8082. Удаление peer,
расширение selector и отдельная allow-all policy должны приводить к FAIL.
Это render-проверка; реальный CNI и успешный свежий provider catalog после
rollout фиксируются отдельно в #1160/#1158.

Нулевой image digest в repository base — только явный render input pattern.
Принадлежащие unit overlays находятся в
`deploy/k8s/overlays/{staging,production}/egress-gateway`. Перед rollout
`tools/render-egress-gateway.sh` обязан заменить ровно один image input на
построенный и допущенный exact OCI digest из exact node-reachable registry;
нулевое значение не является заявлением о существующем образе.

## Локальный сервер инференса

Владелец или уполномоченный администратор выбирает в Control Center протокол
сервера, например `CHAT_COMPLETIONS` для llama-server, и указывает базовый URL
`http://192.168.10.50:8080/v1`. При использовании HTTP на участке от шлюза
до сервера ключ и содержимое запроса передаются открытым текстом. Используйте
такой маршрут только в доверенной сети.

После публикации каталога Secret Broker проверяет `GET /v1/models` либо
запрашивает модель через `POST /v1/chat/completions`. Исполнитель использует
свой обычный вход `8084` с подписанным допуском на ту же редакцию маршрута.
На обоих входах CONNECT и SNI должны указывать внутреннее имя этой редакции
на порту 443. Шлюз завершает TLS и сверяет метод, путь и заголовок ключа.
Имя сервера и порт для HTTP берутся только из каталога, соединение открывается
по закреплённому частному IPv4 без повторного DNS. Смена DNS не переносит
полномочия на другой IP. Ответы 3xx отклоняются, у 4xx и 5xx передаётся только
статус. Шлюз не хранит ключ. Порт 8080 не принимает внутреннее имя маршрута.

Если список не загрузился, сопоставьте редакцию каталога в `GET /policy` с
опубликованной. Проверьте, что процесс llama-server слушает сетевой адрес
на нужном порту, правила сети пропускают TCP от шлюза к закреплённому IP,
а маршрут из сети кластера не пересекается с сетями Pod и Service. При 401
или 403 проверьте ключ, при 404 — путь и поддерживаемые сервером методы.
Не включайте ключ в команды диагностики.

## Machine policy

Опциональный [native-профиль](../../../docs/operations/native-integration-egress-2040.md)
задаёт exact private/public pins для typed GitLab/Jira/Confluence, отдельный8085
и generation selector, не меняя public DNS/OpenAPI rules либо model provider.
Полный набор env listener/file/digest материализует штатный release renderer.
Неверный optional файл закрывает только native listener; CA/SNI и личный
credential binding сохраняются. Проверка: `make test-native-integration-egress`.

Почтовые endpoints не добавляются в общий список HTTPS. Отдельный
[runbook](../../../docs/operations/egress-mail-1029.md) задаёт closed
SMTP/POP3/IMAP transport pairs, producer из typed mailbox configuration,
точные runtime/CNI IP pins и обязательную проверку TLS в EMAIL.
`tools/render-egress-mail.sh` создаёт согласованный render без Kubernetes API.
Пустой bootstrap source оставляет mail readiness `503` и не открывает ни одного
внешнего mail destination. Проверка: `tools/verify-egress-mail.sh`.

Файл policy монтируется из отдельного immutable content-addressed `ConfigMap`.
Kustomize hash входит в имя объекта и автоматически переключает точную ссылку
Deployment при новом содержимом. Deployment задаёт ожидаемые version и
canonical SHA-256 digest независимо от файла. Digest вычисляет тот же Go
canonicalizer `cmd/policy-digest`, который использует runtime. При загрузке gateway
строго отвергает неизвестные и повторяющиеся JSON-поля, неполную конфигурацию,
неверные bounds, несовпадение version либо digest. Runtime mutation отсутствует.
При таком отказе порты `8080` и `8081` обслуживают только compatibility `/readyz=503`,
любой CONNECT закрыто отклоняется, а ограниченный `/policy` readback показывает
`policyState=INVALID` без ложной
loaded revision/digest. Некорректный resolver primitive аналогично оставляет
policy `ACTIVE`, resolver `INVALID` и трафик закрытым. Исправная конфигурация
resolver публикуется как `CONFIGURED`; это не утверждение об успешном DNS
запросе или доступности внешнего провайдера. Внешний DNS не блокирует readiness
Pod: каждый CONNECT отдельно проверяет полный свежий DNS snapshot и при отказе
закрывается до внешнего dial.

Активная revision разрешает только:

- `api.openai.com:443`;
- `auth.openai.com:443`;
- `chatgpt.com:443`;
- `api.github.com:443`;
- `github.com:443`.

Этот список относится к исходному listener. Профиль `openai-stt` разрешает
только `api.openai.com:443`, включает workload и operation в canonical digest
и обязателен для запуска STT listener. Полная карта сценария и границы
ответственности: [OPS-MVP-EGRESS-1029](../../../docs/operations/egress-stt-1029.md).

Wildcard, suffix/pattern, IP literal, uppercase/trailing-dot alias и любой
другой порт запрещены. Schema принимает только lowercase ASCII FQDN без
завершающей точки; канонический контракт находится в
`contracts/egress/v1/egress-gateway-policy.schema.json`.

## Матрица угроз и сценариев

| Сценарий | Закрывающая граница | Проверяемый результат |
|---|---|---|
| Неутверждённый Pod обращается к gateway | CNI ingress: exact namespace и Pod labels consumer | Пакет не достигает listener; Service DNS не является authority |
| Hostile, conflicting либо body-bearing CONNECT | Строгий bounded parser request-line и headers | Reject до `200` и до внешнего dial |
| Допустимый CONNECT, но SNI отсутствует, malformed, duplicate, отличается или скрыт ECH | Bounded parser фактического TLS ClientHello | Tunnel закрыт, счётчик внешних dial не меняется |
| DNS NXDOMAIN, timeout, truncated без TCP recovery, loop, CNAME/answer overflow, mixed public/private либо private-only | Server-owned A/AAAA resolver с полной validation snapshot | Fail closed; unsafe snapshot не кэшируется |
| Public snapshot сменяется private после TTL | Повторный resolve после expiry и revalidation каждого cached address перед dial | Rebinding отклонён; dial получает только literal AddrPort |
| Caller пытается выбрать policy, version или destination | Immutable loaded policy и expected version/digest Deployment | Request не расширяет authority |
| Штатная передача HTTPS через CONNECT | Сам шлюз проверяет разрешённое имя, SNI и фактический адрес до соединения | Допуск по FQDN обеспечен только при доверенном исполнении кода шлюза |
| Компрометация процесса шлюза | Сохраняются изоляция Pod, ограничения ресурсов и итоговая NetworkPolicy. Нет токена ServiceAccount, прав RBAC, доступа к хосту и реквизитов потребителя | У правила TCP/443 нет ограничения по адресу назначения. Код внутри процесса не связан его собственными проверками FQDN, SNI, DNS и лимитами соединений. Служебные ключи самого шлюза входят в область инцидента |
| Slowloris, oversized input, half-open tunnel, connection flood | Header/ClientHello bounds, deadlines, global/per-source limits, cancel/join | Нет неограниченных goroutine и buffers |
| Policy partial, invalid или digest mismatch | Startup validation и readiness barrier | Process не готов и CONNECT listener не обслуживает трафик |
| Consumer пытается обойти gateway | Итоговая consumer NetworkPolicy без direct external HTTPS | Consumer достигает только gateway Pod labels:8080 |

Для оценки последствий сверяйте [сетевые правила](../../../deploy/k8s/base/egress-gateway/networkpolicy.yaml)
и [изоляцию контейнера](../../../deploy/k8s/base/egress-gateway/deployment.yaml)
с фактически развёрнутым профилем. [Инструкция оператора](../../../docs/runbooks/egress-gateway.md#проверка-сетевой-границы)
различает контроль процесса и независимые ограничения, включая DNS,
Traefik и отдельный маршрут чтения общедоступных страниц.

## Матрица authority

| Данные или действие | Авторитетный владелец | Недоверенный сигнал |
|---|---|---|
| Schema, policy content, expected version/digest, Deployment, Service и labels | Platform/repository owner | Runtime request |
| Допустимый workload ingress | CNI `NetworkPolicy` | Service DNS и request fields |
| Желаемый destination | Только exact взаимное совпадение CONNECT authority, ClientHello SNI и policy | CONNECT authority и SNI по отдельности |
| DNS snapshot | Server-owned resolver после полной A/AAAA/CNAME/special-purpose validation | Внешний DNS answer |
| Dial target | Проверенный literal `netip.AddrPort` | Hostname |
| TLS peer, certificate и application auth | TLS stack consumer | Gateway |
| Readiness/readback | ACTIVE policy state, version/digest и конфигурация resolver | Caller parameters и доступность внешних DNS-имён |
| Observability | Закрытые internal stage/outcome/reason | Hostname, IP, URL, SNI, headers и payload |

## Матрица состояния и lifecycle

| Объект | Переходы | Инвариант закрытого отказа |
|---|---|---|
| Process | `BOOTING -> READY | NOT_READY -> DRAINING -> STOPPED` | Readiness false до startup barrier и до начала drain |
| Policy | `UNLOADED -> VALIDATING -> ACTIVE`; ошибка -> `INVALID` | `INVALID` никогда не обслуживает CONNECT; замена только rollout |
| DNS cache | `MISS -> RESOLVING -> VALIDATED(until expiry) | REJECTED` | Stale и unsafe fallback отсутствуют |
| Connection | `ACCEPTED -> CONNECT_VALIDATED -> CLIENTHELLO_PENDING -> SNI_VALIDATED -> DNS_VALIDATED -> LITERAL_DIALED -> TUNNELING -> CLOSED` | Любой reject до `LITERAL_DIALED` гарантирует zero external connection |
| Shutdown | `READY -> DRAINING -> STOPPED` | Stop accept и незавершённых рукопожатий сразу; установленные туннели завершаются в пределах `20s`, затем принудительно закрываются; join worker `5s`, technical cleanup `5s`; Pod grace `45s` оставляет `15s` margin |
| Rollback | Выбор ранее review-approved environment render, policy object и image digest | Runtime mutation, delete/recreate и изменение существующего immutable ConfigMap отсутствуют |

Gateway не хранит business state, не использует PostgreSQL, idempotency/OCC и
не публикует domain events. Connection attempt — только ephemeral bounded
process state; поэтому Proto, AsyncAPI и domain-event контракты неприменимы.

## DNS и TLS ограничения

Resolver выполняет явные A и AAAA запросы через настроенные IP-адреса DNS,
проверяет response ID/question/RCODE, CNAME chain, число и размер записей и
вычисляет bounded TTL из фактических DNS RR. UDP truncation требует успешного
повтора по TCP. IPv6 допускается default-deny только внутри выделенного
global-unicast `2000::/3` с дополнительным explicit special-purpose deny. Если
хотя бы один адрес относится к private, loopback,
link-local, multicast, unspecified, IPv4-mapped, reserved, benchmarking,
documentation или другому IANA special-purpose prefix, отвергается весь набор.

После успешного CONNECT gateway bounded-буферизует исходные TLS records до
полного первого ClientHello, требует ровно один hostname SNI и отсутствие ECH,
затем побайтно передаёт уже прочитанные данные внешнему peer. Hostname никогда
не передаётся `net.Dialer` и не вызывает вторичное DNS-разрешение.

## Проверенные внешние спецификации

- [Go 1.26.12 `net`](https://pkg.go.dev/net),
  [`net/netip`](https://pkg.go.dev/net/netip) и
  [`crypto/tls`](https://pkg.go.dev/crypto/tls);
- [miekg/dns v1.1.72](https://pkg.go.dev/github.com/miekg/dns);
- [`env/v11` v11.4.1](https://pkg.go.dev/github.com/caarlos0/env/v11);
- [Kubernetes NetworkPolicy](https://kubernetes.io/docs/concepts/services-networking/network-policies/);
- [RFC 9110 CONNECT](https://www.rfc-editor.org/rfc/rfc9110.html#name-connect),
  [RFC 6066](https://www.rfc-editor.org/rfc/rfc6066.html),
  [RFC 8446](https://www.rfc-editor.org/rfc/rfc8446.html) и
  [RFC 9849 ECH](https://www.rfc-editor.org/rfc/rfc9849.html);
- IANA [IPv4](https://www.iana.org/assignments/iana-ipv4-special-registry/iana-ipv4-special-registry.xhtml)
  и [IPv6](https://www.iana.org/assignments/iana-ipv6-special-registry/iana-ipv6-special-registry.xhtml)
  Special-Purpose Address Registries, а также
  [IPv6 Address Space](https://www.iana.org/assignments/ipv6-address-space/ipv6-address-space.xhtml).
