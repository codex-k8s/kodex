---
id: RUN-MC-022
title: Диагностика interaction-gateway
type: runbook
status: approved
owner: sre
version: 1.0.0
updated: 2026-08-23
---

# Диагностика interaction-gateway

Шлюз входит в `web-only`. Проверяйте готовность шлюза и состояние каждого
внешнего подключения отдельно. Отсутствие подключения не блокирует запуск.

## Capabilities

- `mattermost.inbound`;
- `mattermost.notifications`;
- `mattermost.result_mirror`;
- `mattermost.gate_decisions`.

Каждая capability включается отдельным server-owned IntegrationGrant. Единого
`mattermostMode` нет. External Team/Channel/Post/User IDs являются только
локаторами adapter-а и не доказывают actor/project authority.

## Конфигурация

Сверьте HTTPS-адрес с настройками активного подключения и текущим поколением
политики. Порт 8088 предназначен для Mattermost. Неисправный DNS исключает
адрес из списка разрешений до успешной повторной проверки. Секрет
читается по безопасной file reference; symlink, broad mode, oversized/nonregular
file и путь вне root закрыто отклоняются. В manifest и log нет token value.

## Probes

`/healthz` проверяет процесс. `/readyz` читает локальный config/authority
snapshot; Mattermost и control-plane не вызываются на каждую probe. Недоступный
external WebSocket/REST переводит конкретный source/delivery в degraded либо
retryable state, но Pod и core Run не становятся failed автоматически.

## Решение Human Gate

Adapter переводит разрешённую локализованную команду в typed control-plane
resolution с verified source/grant. Web и Mattermost конкурируют за одну
server-owned version: первый valid winner продолжает Run, второй получает
stale/conflict readback. Adapter не создаёт continuation самостоятельно.

## Диагностика delivery

Проверить connection/grant state, exact source locator, attempt count,
next-attempt time и safe error key через Administration. После terminal delivery
failure создаётся optional incident `CoreAffected=false`. Не публиковать
результат вручную и не менять успешный core Run.

Пользовательские ответы выбираются из `internal/i18n/messages.ru.yaml` или
`messages.en.yaml` по проверенной locale. Runtime diagnostics остаются на
английском и не содержат message text, post body или credentials.
