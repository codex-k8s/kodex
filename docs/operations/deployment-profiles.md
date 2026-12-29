---
id: OPS-MC-002
title: Профили развертывания
type: operations
status: approved
owner: sre
version: 1.4.0
updated: 2026-12-29
---

# Профили развертывания

## `web-only`

`deploy/k8s/profiles/web-only` — единственный профиль поставки. Он включает:

- `staff-control-center` и `control-api-gateway`;
- `platform-state`: fresh PostgreSQL для `control-plane` и internal RPC
  authority, NATS JetStream, server/client TLS и exact NetworkPolicy;
- `control-plane` с единой fresh baseline schema;
- transactional outbox relay;
- `runtime-controller`, `agent-runner` ABI и always-hot system assistant;
- `role-image-builder` и image admission/supply chain;
- `integration-gateway`, готовый при нуле connections и credentials;
- `automation-scheduler`, OIDC, internal RPC authority и platform egress;
- `backup-controller` с owner-created credentials, PostgreSQL CA bundle,
  retention и отдельным owner-gated restore drill.

Подключения Mattermost, Git и внешних бизнес-систем не входят в
startup/readiness. Kubernetes является средой выполнения самой платформы и
role Pod, но Kubernetes connection как пользовательская интеграция не обязателен.

## Подключение Mattermost

Шлюз `interaction-gateway` входит в поставку и обслуживает также Telegram.
После установки администратор открывает «Интеграции», добавляет подключение
Mattermost и указывает HTTPS-адрес, команду, канал и ссылку на секрет.
Права на входящие сообщения, уведомления, передачу результатов и согласование
назначаются отдельно. Смена подключения не требует переустановки.

Контроллер публикует точные адреса включённых подключений через отдельный
порт CONNECT 8088. При неподходящем ответе DNS адрес исключается из разрешённых.
Проверьте публикацию нового поколения и TLS перед повторной проверкой связи.
При отключении сохраняются история и ссылки на секреты. При неизвестном
результате отправки сначала сверьте журнал с сообщениями канала.

## Установка, обновление и восстановление

Выбирать профиль в мастере не требуется. Параметры входа, TLS, хранилища и
инфраструктуры задаются отдельно. Платформа использует внешний Mattermost.
Для подключения, смены сервера или отключения достаточно раздела «Интеграции».

1. Перед обновлением сохраните резервную копию и исходный подписанный комплект.
   Проверьте в Control Center снимок установки и целевой выпуск. В снимке,
   манифестах и файлах версий обоих выпусков должен быть указан `web-only`.
   Другие значения отклоняются. Не меняйте опубликованные пакеты и метки.
2. Обновите установку штатным мастером. Если обновление прервалось, откройте
   мастер с тем же каталогом и комплектом, сверьте состояние выполненного шага
   и продолжите с незавершённого шага.
3. Проверьте подключения, ссылки на секреты, историю и права в разделе
   интеграций. Для проверки доставки используйте отдельный канал.
4. Для возврата к предыдущему выпуску используйте согласованную резервную
   копию и соответствующий ей проверенный комплект `web-only` по инструкции
   восстановления.

## Общие инварианты

- все внутренние images закреплены по `repository@sha256` в release lock;
- mutable tag, zero digest и template placeholder закрыто отклоняются;
- public host, origin, OIDC endpoints, registry, Kubernetes API Service CIDR,
  список endpoint CIDR и список endpoint ports являются
  параметрами render, а не hardcoded значениями;
- прямые инфраструктурные зависимости Pod: PostgreSQL, NATS, локальный storage,
  issuer/verifier sidecar и egress boundary;
- соседний бизнес-сервис не входит в Kubernetes readiness;
- `/healthz` означает жизнь процесса, `/readyz` читает локальный рассчитанный
  snapshot без сетевого fan-out;
- полный service graph проверяется после rollout отдельной диагностикой;
- role image build и platform release build используют изолированные
  identities и разные promotion credentials.

Management surfaces выбираются отдельно от application-профиля:

- `all` — Control Center, Grafana/Prometheus/Alertmanager и Headlamp;
- `control-center-grafana` — Control Center и monitoring без Headlamp;
- `control-center` — только OAuth2 boundary Control Center.

Исключённая surface не считается скрытой или выключенной: её chart, OAuth2
Proxy, Keycloak client, Secret, Ingress, NetworkPolicy и привилегированный
binding не материализуются. Локальный hot-reload по умолчанию использует
`control-center-grafana`.

`platform-state` не фиксирует installation-specific `StorageClass`: PVC
используют default class выбранного кластера. Shipped baseline использует один
PostgreSQL Pod и один NATS Pod, поэтому stream replication factor равен `1`.
Замена их на внешние HA endpoints допускается только при сохранении exact DNS,
TLS, database role и NATS account contracts; значение replication factor тогда
материализуется тем же release profile, а не меняется вручную после render.

Manifest не содержит secret values. До применения StatefulSet владелец
материализует `kodex-installation-ca`,
`kodex-postgresql-bootstrap` и `kodex-nats-credentials` по
`RUN-MC-002`. CA bundle переносится в клиентские ConfigMap через trust-manager;
клиентские Pod не получают server private key.

## Render

Release lock создаёт `tools/release/build-release.sh`. Поддерживаемый manifest
рендерит `tools/release/render-web-only.sh` с профилем `web-only`.

`build-release.sh` первым собирает закреплённый в репозитории
`infra/admission-tools/Dockerfile`, получает digest из BuildKit metadata и
только затем собирает остальные образы. Внешняя переменная с произвольным
tools image не используется: build dependency и runtime pull reference
материализуются из одного digest в том же release lock.

Для установки нужны три параметра Kubernetes API.

- `KODEX_KUBERNETES_API_SERVICE_CIDR` — один host CIDR ClusterIP сервиса
  `kubernetes`;
- `KODEX_KUBERNETES_API_ENDPOINT_CIDRS` — непустой ограниченный список
  host CIDR готовых API EndpointSlice;
- `KODEX_KUBERNETES_API_ENDPOINT_PORTS` — непустой ограниченный список
  фактических TCP-портов этих endpoints.

Значения получают перед render из текущих Service и EndpointSlice через
`scripts/resolve-kubernetes-api-endpoint-cidrs.sh`. Service и endpoint правила
материализуются раздельно: на кластерах с enforcement после DNAT обращение к
ClusterIP проверяется уже по фактическому адресу control plane. Пустой список,
широкая подсеть, повтор CIDR/порта или ручной кластерный хардкод закрыто
отклоняются.

Render не применяет ресурсы в кластер. Применение, reset и deploy выполняет
только владелец после отдельного решения.
