---
id: RUN-MC-013
title: Диагностика control-api-gateway
type: runbook
status: approved
owner: sre
version: 2.4.1
updated: 2026-12-28
---

# Диагностика control-api-gateway

## Граница

Gateway проверяет browser session/OIDC, Origin, CSRF, rate limits,
`Idempotency-Key` и `If-Match`, затем вызывает generated control-plane clients.
Он не читает PostgreSQL, не вычисляет permissions/lifecycle/next actions и не
владеет event store.

Public host, Origin и OIDC endpoints задаются deployment parameters. В коде нет
фиксированного пользовательского домена.

## Browser session

OAuth2 Proxy cookie пропускает browser к UI, Keycloak SSO подтверждает login, а
`__Host-kodex-session` является отдельной прикладной API session. Realm token
lifespan равен 300 секундам; только client `kodex-control-center` имеет
readback-проверяемый override `access.token.lifespan=3600`.

API session имеет sliding idle TTL 15 минут. В последней трети TTL gateway
перевыпускает session и CSRF cookies по `PUT /api/v1/session` после успешной
проверки OIDC binding, exact Origin, CSRF header/cookie и application/project
context. Subject, organization, OIDC `sid`, revision, session ID, bearer и CSRF binding не
меняются; новый expiry ограничен исходным bearer. При `401`, rejected Origin,
CSRF failure или binding mismatch отсутствие `Set-Cookie` является ожидаемым
fail-closed результатом.

WebSocket handshake и обычные GET/HEAD не продлевают API session. Control
Center вызывает bounded renewal mutation каждые пять минут; reconnect после
idle expiry создаёт новую session через warm SSO.

В нескольких вкладках `localStorage` lease допускает один renewal request, а
`BroadcastChannel` передаёт подтверждённое время следующего renewal. Успех
оставляет общий пятиминутный cooldown, expired lease может забрать другая
вкладка, failure освобождает lease для bounded retry. Поэтому открытие или
возврат нескольких вкладок не создаёт request storm.

При logout Control Center останавливает renewal loop, отменяет и дожидается
текущего renewal, после чего вызывает `DELETE /api/v1/session`. Gateway
синхронно фиксирует browser session ID в авторитетном JetStream-потоке
`CONTROL_API_SESSION_REVOCATIONS` и только после broker ack очищает
session/CSRF cookies. Каждая реплика gateway проверяет durable revocation до
OIDC/application context и при недоступном либо повреждённом потоке закрыто
отклоняет запрос. Поэтому запоздавший renewal или копия старой session cookie
в другом browser context не восстанавливают доступ; новый login получает новый
browser session ID.

После подтверждённого выхода вкладка передаёт соседним вкладкам в том же
профиле браузера время начала запроса выхода через кратковременную запись в
`localStorage`. При запрете записи используется `BroadcastChannel`.
Получатель закрывает текущий экран, отменяет продление и отбрасывает
запоздалые ответы. Сигнал не выдаёт доступа и не вызывает повторный DELETE.
Если запрос пересёкся с новым входом, вкладка закрывает прежнюю выдачу
и заново получает начальные данные и сведения о сеансе с сервера.
Ответы на запросы, начатые до сигнала, не восстанавливают доступ. При недоступности обоих средств связи
остаётся серверная проверка при
возврате в окно или запросе. Смена поколения при чтении или продлении
также требует нового входа и загрузки состояния пользователя.

Runtime NATS identity gateway имеет только publish на
`kodex.control_api.session_revocation.*`, exact `STREAM.INFO`/`STREAM.MSG.GET`
для этого потока, realtime subscriptions и response inbox. Права
`STREAM.CREATE|UPDATE|DELETE|PURGE` принадлежат только одноразовой broker
bootstrap identity; wildcard `$JS.API.>` runtime workload запрещён.
Upgrade со старого permission contract выполняет installer: cutoff отзывает
все ранее выпущенные runtime user JWT, после него выпускаются exact-permission
credentials, обновляется account JWT и Kubernetes Secrets, затем по очереди
перезапускаются NATS, control-plane и gateway. Повторный запуск сверяет
versioned policy и не ротирует уже актуальные credentials. Applied revision
записывается только после точного byte-level readback всех Secrets, проверки,
что прежние JWT находятся до revocation cutoff, новые JWT выпущены после него,
и успешного rollout. Прерывание после локальной подготовки оставляет pending
evidence и на следующем запуске повторяет cluster materialization.

## Probes

- `/healthz` — текущий HTTP process;
- `/readyz` — уже рассчитанный snapshot локального issuer sidecar, realtime
  consumer и точного контракта durable session-revocation stream;
- control-plane, NATS producer, runtime и Mattermost не опрашиваются на каждую
  Kubernetes probe.

Недоступный OIDC/JWKS либо control-plane рабочий request нормализуется в
`502/503/504` со stable error/message key. Initial JWKS outage не блокирует
startup: verifier закрыт до успешного refresh, а запрос получает локализованный
`503`. Пользовательский текст выбирается из YAML i18n по locale; raw
gRPC/provider diagnostics не возвращаются.

## Realtime owner session

Для единственного `/api/v1/session/stream` проверить:

1. handshake требует действующую owner session, exact Origin и CSRF subprotocol;
2. browser открывает один socket и передаёт platform cursor и не более 32 Run
   subscriptions в `SESSION_RESUME`;
3. dynamic `SUBSCRIBE_RUN`/`UNSUBSCRIBE_RUN` не перезапускает route и не
   сбрасывает остальные подписки;
4. authorization каждой Run subscription использует тот же owner rule, что
   HTTP Run detail;
5. новая Run subscription получает authoritative snapshot/catch-up и точный
   cursor, последующие deltas возрастают по sequence;
6. разрыв одного Run восстанавливается независимо и не очищает platform state
   или другие Runs;
7. недоступный диапазон приводит к новому snapshot, не phantom node, а duplicate
   event не применяется дважды;
8. slow client получает bounded backpressure/close и может reconnect со всеми
   сохранёнными cursors.

RunEvent readback обязан сохранять server-resolved `actor`, `messageKind` и
bounded `toolCall`. Для planned workflow node state `PLANNED` допустим до
materialization; gateway не заменяет его локальным `QUEUED` и не скрывает из
snapshot.

WebSocket не передаёт raw stdout/stderr, Codex JSONL, provider response,
arbitrary tool payload, secret или file body. Artifact скачивается отдельным
HTTP path после owner authorization.

## Speech-to-text

`POST /api/v1/projects/{projectRef}/speech/transcriptions` принимает ровно одну
multipart part `audio`. Browser заранее передаёт `X-Audio-Size`; gateway
отклоняет неизвестный project context, отсутствующий permission/config,
неподдерживаемый media type и размер больше 25 MiB до provider effect.

Gateway открывает generated `sttapi` client stream через mTLS и signed local
authority proof `platform.stt.transcribe`, последовательно отправляет chunks не
более 64 KiB и не читает следующий chunk до завершения `Send`. Request cancel и
deadline отменяют upstream RPC. Ответ содержит только transcript, request и
correlation IDs, authority/config revisions, model, язык и terminal stage;
audio, transcript, credentials, provider account и raw provider diagnostics не
логируются.

Операция STT не входит в control-plane RPC registry: gateway добавляет её в
отдельный `ProofOperations` профиль и требует project scope. Policy и credential
projections получают полномочия только как canonical continuation проверенного
parent `platform.stt.transcribe`; самостоятельная child issuance запрещена.

## Assistant HTTP lifecycle

- создание conversation не принимает авторитетный title; context entity и
  allowed operations разрешает control-plane;
- ручной title update требует `If-Match`, `Idempotency-Key` и CSRF;
- draft edit создаёт новую revision, validation работает с точной revision;
- apply принимает только validated revision, reject создаёт receipt без effect;
- `409` не преобразуется в локальное исправление payload: клиент повторно читает
  plan/version/receipt и показывает server-owned state.

## Частые причины

| Симптом           | Проверить                                                                  |
| ----------------- | -------------------------------------------------------------------------- |
| `401`             | OIDC issuer/audience, bearer ceiling, API idle expiry и bounded JWKS LKG   |
| `403`             | exact Origin/CSRF и server-owned permission                                |
| `409`             | `If-Match`, idempotency intent либо stale Human Gate winner                |
| `503`             | JWKS/control-plane working path; это не причина делать gateway Pod unready |
| STT `400/413/415` | multipart boundary, `X-Audio-Size`, одна `audio` part и media type          |
| STT `502/503/504` | exact STT mTLS/authority target и рабочий provider path                    |
| WS reconnect loop | NATS client material, subject policy, sequence/catch-up                    |
| старая локаль     | trusted user locale и наличие key в RU/EN YAML                             |

LKG JWKS не продлевается повторными ошибками и ограничен двумя минутами;
signature/revision rollback/expiry fail closed немедленно.
