---
id: GOV-DOC-001
title: Кодификация документов и задач
type: governance
status: approved
owner: manager
version: 2.2.29
updated: 2026-12-22
---

# Кодификация документов и задач

- `OPS-CHAT-NAVIGATION-001` — [Логическая работа, история и закрепления](../operations/unified-chat-navigation.md).
- `ACC-DOC-2487` — [Локальная приёмка единого чата](../acceptance/unified-chat-local.md).

- `OPS-DOC-2145-CAPTURE-RETENTION` — [Сохранённый Kubernetes OUTPUT: discovery и восстановление cleanup](../operations/kubernetes-capture-retention-2145.md).

- `OPS-DOC-GITHUB-SCOPE-2033` — [Личные репозитории GitHub и область подключения](../operations/github-repository-scope-2033.md).

- `OPS-DOC-PERSONAL-CREDENTIALS-2033` — [Персональные подключения и допуск запуска](../operations/personal-credentials-2033.md) (draft).
- `OPS-DOC-PERSONAL-TOKEN-ALLOWANCE-2033` — [Конечный допуск персонального TOKEN вызова](../operations/personal-token-allowance-2033.md).
- `OPS-DOC-PAIRED-TOKEN-RELEASE-2067` — [Read-only план парной поставки CP и Integration Gateway](../operations/paired-token-release-2067.md).

- `RUN-INT-SERVER-2029` — [Опциональные Server/DC-профили Jira и Confluence](../operations/atlassian-server-profiles-2029.md).

- `OPS-DOC-STAGING-CAPACITY-1931` — [Проверка фактической ёмкости staging перед работой](../operations/staging-capacity-preflight-1931.md).
- `OPS-NODE-RUNNER-CACHE-1977` — [Адресная очистка воспроизводимого runner cache узлов](../operations/node-runner-cache-1977.md).

- `OPS-DOC-1859` — [Публикация CLEAN bundle исходников одним commit](../operations/repository-bundle-publication-1859.md).

- `OPS-DOC-1470` — [Независимость служебной идентичности и восстановление readers](../operations/mvp-1470-service-identity.md).
- `OPS-DOC-1763` — [Совместная отладка прототипа системного помощника](../operations/assistant-prototype-debug-1763.md).
- `RUN-DOC-1797-STORAGE` — [Перенос хранилища локальной ноды](../runbooks/local-node-storage.md).
- `OPS-RUNTIME-MEMORY-001` — [Диагностика нехватки памяти исполнителя](../operations/runtime-memory-failure.md).
- `OPS-OUTBOX-1855` — [Восстановление доставки событий после большой истории](../operations/outbox-claim-stabilization-1855.md).
- `OPS-DOC-WORKFLOW-DRAFT-1870` — [Создание и чтение черновика процесса без этапов](../operations/workflow-metadata-draft-1870.md).
- `OPS-DOC-TERMINAL-GATE-1873` — [Окончательный отказ закрытого Gate после deadline](../operations/terminal-gate-deadline-1873.md).

- `OPS-DOC-GATE-CONSEQUENCES-1928` — [Последствия решения Human Gate](../operations/owner-gate-consequences-1928.md).
- `OPS-DOC-WORKFLOW-GATE-1872` — [Точные решения Gate опубликованного этапа](../operations/workflow-gate-decisions-1872.md).
- `OPS-DOC-COMPLETION-RECEIPT-1881` — [Согласованное чтение receipt при завершении с артефактами](../operations/completion-receipt-preflight-1881.md).
- `OPS-DOC-NATS-STARTUP-1895` — [Закрытая диагностика подключения API к NATS](../operations/nats-startup-diagnostic-1895.md).
- `OPS-DOC-INTEGRATION-COMPLETION-1899` — [Идемпотентность completion при восстановлении интеграции](../operations/integration-completion-generation-1899.md).
- `OPS-DOC-USAGE-COMPLETENESS-1840` — [Полнота измеренного расхода токенов](../operations/usage-completeness-1840.md).
- `OPS-DOC-BACKUP-READER-1887` — [Адресное восстановление назначенной backup reader identity](../operations/backup-reader-reconcile-1887.md).
- `OPS-DOC-ARTIFACT-COMMIT-ACK-1889` — [Сохранность артефакта при неизвестном результате COMMIT](../operations/artifact-commit-ack-1889.md).

Документ задает устойчивые идентификаторы и реестр документации.

- `OPS-DOC-SENTRY-INTEGRATIONS-2140` — [Управляемая интеграция Sentry](../operations/sentry-integrations-2140.md).

- `OPS-DOC-OBSERVABILITY-INTEGRATIONS-2140` — [Управляемые подключения к системам наблюдаемости](../operations/observability-integrations-2140.md).

## Frontmatter

```yaml
---
id: AREA-DOC-001
title: Название
type: guide
status: approved
owner: architect
version: 0.1.0
updated: 2026-07-28
---
```

Обязательные поля:

- `id` — непереиспользуемый идентификатор;
- `title` — человекочитаемое название;
- `type` — назначение документа;
- `status` — `draft`, `review`, `approved` или `deprecated`;
- `owner` — роль-владелец;
- `version` — версия содержания;
- `updated` — дата смыслового изменения.

В PR к слиянию включаются только готовые документы со статусом `approved`.

## Области

| Префикс    | Назначение           |
| ---------- | -------------------- |
| `ROOT`     | корневой обзор       |
| `AGENT`    | инструкции агентам   |
| `GOV`      | управление и процесс |
| `PRD`      | продукт              |
| `ARCH`     | архитектура          |
| `DOM`      | домены               |
| `ADR`      | решения              |
| `CONTRACT` | контракты            |
| `REPO`     | структура            |
| `GO`       | Go/backend           |
| `FE`       | frontend             |
| `INFRA`    | инфраструктура       |
| `DEPLOY`   | развертывание        |
| `K8S`      | Kubernetes           |
| `SVC`      | компоненты и API     |
| `TOOL`     | инструменты          |
| `OPS`      | эксплуатация         |
| `RUN`      | runbook              |
| `ACC`      | приемка              |
| `QA`       | тестирование         |
| `GUIDE`    | общий гайд           |
| `TPL`      | шаблон               |

Задача получает код `<AREA>-<NNN>`. Большая работа оформляется эпиком с
подзадачами, каждая из которых дает один проверяемый результат.

## Реестр

- `OPS-IMAGE-UPGRADE-2067` — [Обновление immutable images без повторного bootstrap](../operations/image-only-upgrade-2067.md).
- `OPS-CP-IMMUTABLE-MIGRATION-1855` — [Адресная immutable-миграция outbox](../operations/control-plane-immutable-migration-1855.md).
- `OPS-CODE-QUALITY-1823` — [Подготовка кода к построчному ревью](../operations/code-quality-1823.md).
- `OPS-PROTOTYPE-HANDOFF-1031` — [Единый прототип перед построчным ревью](../operations/prototype-review-handoff-1031.md).

| Код                | Файл                                                        |
| ------------------ | ----------------------------------------------------------- |
| `AGENT-DOC-001`    | `AGENTS.md`                                                 |
| `DOC-MC-001`       | `docs/README.md`                                            |
| `GOV-DOC-001`      | `docs/governance/codification.md`                           |
| `GOV-DOC-002`      | `docs/governance/open-decisions.md`                         |
| `GOV-DOC-003`      | `docs/governance/testing-strategy.md`                       |
| `GOV-DOC-004`      | `docs/governance/project-template-adoption.md`              |
| `CONTRACT-DOC-002` | `contracts/proto/README.md`                                 |
| `CONTRACT-DOC-003` | `contracts/asyncapi/README.md`                              |
| `CONTRACT-MC-004`  | `contracts/authorization/README.md`                         |
| `SVC-DOC-002`      | `contracts/README.md`                                       |
| `PRD-MC-001`       | `docs/product/README.md`                                    |
| `PRD-MC-002`       | `docs/product/personas.md`                                  |
| `PRD-MC-003`       | `docs/product/business-processes.md`                        |
| `PRD-MC-004`       | `docs/product/user-scenarios.md`                            |
| `PRD-MC-005`       | `docs/product/requirements.md`                              |
| `PRD-MC-006`       | `docs/product/installable-applications.md`                  |
| `ARCH-MC-001`      | `docs/architecture/README.md`                               |
| `UX-MC-002`        | `docs/design/web-first-reset-prompt-pack.md`                |
| `UX-MC-003`        | `docs/design/mockups/index.md`                              |
| `DESIGN-DOC-002`   | `docs/design/mvp-redesign/index.md`                         |
| `DESIGN-DOC-003`   | `docs/design/mvp-redesign/implementation-plan.md`           |
| `ARCH-DOC-002`     | `docs/architecture/technology-stack.md`                     |
| `ARCH-MC-002`      | `docs/architecture/high-level-architecture.md`              |
| `ARCH-MC-003`      | `docs/architecture/domain-map.md`                           |
| `ARCH-MC-004`      | `docs/architecture/service-boundaries.md`                   |
| `ARCH-MC-005`      | `docs/architecture/integration-map.md`                      |
| `ARCH-MC-006`      | `docs/architecture/data-model.md`                           |
| `ARCH-MC-007`      | `docs/architecture/runtime-and-sessions.md`                 |
| `ARCH-MC-008`      | `docs/architecture/attachments-and-artifacts.md`            |
| `ARCH-MC-009`      | `docs/architecture/automations-and-playbooks.md`            |
| `ARCH-MC-010`      | `docs/architecture/runtime-controller.md`                   |
| `ARCH-MC-011`      | `docs/architecture/web-first-platform-reset.md`             |
| `ARCH-MC-012`      | `docs/architecture/installable-applications.md`             |
| `ARCH-SSH-COMPOSE-1838` | `docs/architecture/ssh-compose-1838.md`                   |
| `OPS-SSH-COMPOSE-1838` | `tools/ssh-compose/README.md`                            |
| `DOM-MC-001`       | `docs/domains/README.md`                                    |
| `OPS-MC-001`       | `docs/operations/README.md`                                 |
| `OPS-INTEGRATION-RESULT-2081` | `docs/operations/ordinary-integration-result-2081.md` |
| `OPS-MODEL-DISCOVERY-2139` | `docs/operations/model-discovery-2139.md` |
| `OPS-MODEL-OFFERS-2512` | `docs/operations/model-offers-2512.md` |
| `OPS-MODEL-INPUT-2515` | `docs/operations/model-input-inspection-2515.md` |
| `OPS-MATTERMOST-NOTIFICATIONS-2513` | `docs/operations/mattermost-run-notifications-2513.md` |
| `ACC-RUNTIME-MODEL-2510` | `docs/acceptance/runtime-model-inspection-2510.md` |
| `QA-OPS-2529` | `docs/acceptance/operations-2529.md` |
| `QA-SEARXNG-2551` | `docs/acceptance/searxng-2551.md` |
| `QA-CRAWL-2552` | `docs/acceptance/crawl-2552.md` |
| `QA-RUNTIME-CONTEXT-2553` | `docs/acceptance/runtime-context-2553.md` |
| `OPS-DOC-MODEL-DISCOVERY-DELIVERY-2139` | `docs/operations/model-discovery-authority-delivery-2139.md` |
| `OPS-DOC-EVICTED-METADATA-2033` | `docs/operations/evicted-pod-metadata-recovery-2033.md` |
| `OPS-AUTHORITY-DATABASE-1093` | `docs/operations/authority-database-boundary-1093.md` |
| `OPS-DOC-OWNER-GATE-EXPIRY-1869` | `docs/operations/owner-gate-expiry-1869.md` |
| `OPS-DOC-1198` | `docs/operations/mvp-1198-runtime-proof.md` |
| `OPS-DOC-1229` | `docs/operations/api-release-drain-1229.md` |
| `OPS-DOC-1242` | `docs/operations/mvp-1242-integrations-proof.md` |
| `OPS-DOC-1243` | `docs/operations/mvp-1243-voice-proof.md` |
| `OPS-DOC-1239` | `docs/operations/mvp-1239-lifecycle-proof.md` |
| `OPS-DOC-1240` | `docs/operations/mvp-1240-ui-proof.md` |
| `OPS-DOC-1383` | `docs/operations/proxy-session-store-1383.md` |
| `OPS-DOC-1241` | `docs/operations/mvp-1241-auth-proof.md` |
| `OPS-DOC-1258` | `docs/operations/runner-policy-release.md` |
| `OPS-DOC-1260` | `docs/operations/mvp-1260-execution-map.md` |
| `OPS-DOC-1262` | `docs/operations/role-image-acceptance.md` |
| `OPS-DOC-1341` | `docs/operations/mvp-1341-populated-readonly.md` |
| `OPS-DOC-1419` | `docs/operations/mvp-1419-configuration-ui-lifecycle.md` |
| `OPS-DOC-1330` | `docs/operations/mvp-1330-access-scope-proof.md` |
| `OPS-DOC-1274` | `docs/operations/mvp-1274-browser-proof.md` |
| `OPS-DOC-1763` | `docs/operations/assistant-prototype-debug-1763.md` |
| `OPS-DOC-SELFDEV-001` | `docs/operations/self-development-dogfooding.md` |
| `OPS-DOC-SELFDEV-002` | `docs/operations/self-development-handoff.md` |
| `OPS-PUBLIC-STABLE-001` | `docs/operations/public-stable-1810.md` |
| `QA-DOC-SELFDEV-001` | `docs/qa/full-qa-task.md` |
| `QA-DOC-SELFDEV-002` | `docs/qa/bootstrap-1797-evidence-ledger.md` |
| `QA-PDLC-1830` | `docs/qa/staging-pdlc-1830.md` |
| `RUN-QA-HOST-1837` | `docs/runbooks/qa-test-host-firewall.md` |
| `ADR-MC-000`       | `docs/decisions/README.md`                                  |
| `ADR-DOC-004`      | `docs/decisions/0014-domain-events-transactional-outbox.md` |
| `GUIDE-MC-001`     | `docs/guides/README.md`                                     |
| `GUIDE-DOC-003`    | `docs/guides/distributed-security.md`                       |
| `GUIDE-DOC-004`    | `docs/guides/delivery-waves.md`                             |
| `GUIDE-DOC-005`    | `docs/guides/rpc-http-error-contract.md`                    |
| `GUIDE-DOC-006`    | `docs/guides/protected-lifecycle.md`                        |
| `REPO-DOC-001`     | `docs/guides/repository-structure.md`                       |
| `GO-DOC-001`       | `docs/guides/backend-go.md`                                 |
| `GO-DOC-002`       | `docs/guides/postgresql-goose.md`                           |
| `GO-DOC-003`       | `docs/guides/observability-go.md`                           |
| `GO-DOC-004`       | `docs/guides/event-delivery-go.md`                          |
| `GO-DOC-005`       | `docs/guides/interservice-communication.md`                 |
| `GO-DOC-006`       | `docs/guides/shared-go-libraries.md`                        |
| `GO-DOC-007`       | `docs/guides/provider-financial-observations.md`             |
| `GO-LIB-MAIL-POLICY-001` | `libs/go/mailpolicy/README.md` |
| `GO-LIB-DNS-RESOLVER-001` | `libs/go/dnsresolver/README.md` |
| `SVC-MC-005`       | `services/internal/runtime-controller/README.md`            |
| `SVC-MC-017`       | `services/jobs/agent-runner/README.md`                      |
| `JOB-MC-003`       | `services/jobs/backup-controller/README.md`                 |
| `RUN-MC-008`       | `docs/runbooks/runtime-controller.md`                       |
| `FE-DOC-001`       | `docs/guides/frontend-vue.md`                               |
| `INFRA-DOC-001`    | `docs/guides/infrastructure.md`                             |
| `SVC-DOC-001`      | `services/README.md`                                        |
| `SVC-MC-003`       | `services/internal/internal-rpc-authority/README.md`        |
| `RUN-MC-006`       | `docs/runbooks/internal-rpc-authority.md`                   |
| `SVC-MC-013`       | `services/external/control-api-gateway/README.md`           |
| `RUN-MC-013`       | `docs/runbooks/control-api-gateway.md`                      |
| `RUN-MC-001`       | `docs/runbooks/README.md`                                   |
| `RUN-MC-002`       | `docs/runbooks/fresh-install.md`                            |
| `OPS-OPENCODE-1982` | `docs/operations/opencode-runtime-1982.md` |
| `RUN-DEPLOY-1979` | `docs/runbooks/portable-install.md` |
| `RUN-MC-007`       | `docs/runbooks/control-plane.md`                            |
| `RUN-MC-012`       | `docs/runbooks/integration-gateway.md`                      |
| `OPS-INT-1028`     | `docs/operations/integration-gateway-1028.md`               |
| `OPS-EMAIL-1037`   | `docs/operations/email-bridge-1037.md`                      |
| `OPS-SECRET-DRAFTS-1068` | `docs/operations/secret-drafts-1068.md`                |
| `OPS-SECRET-DRAFT-GUARD-1068` | `services/internal/secret-broker/internal/integration/stagingguard/README.md` |
| `RUN-EMAIL-1037`   | `docs/runbooks/email-bridge.md`                            |
| `RUN-MC-016`       | `docs/runbooks/automation-scheduler.md`                     |
| `RUN-MC-022`       | `docs/runbooks/interaction-gateway.md`                      |
| `RUN-MC-023`       | `docs/runbooks/identity-and-management-surfaces.md`         |
| `RUN-MC-024`       | `docs/runbooks/backup-controller.md`                        |
| `RUN-QA-S3-1003`   | `docs/runbooks/backup-static-identity-plan.md`                |
| `OPS-DOC-1313` | `docs/operations/authority-freshness-1313.md` |
| `OPS-DOC-1381` | `docs/operations/image-admission-proof-hold-1381.md` |
| `OPS-DOC-1390` | `docs/operations/authority-rotation-1390.md` |
| `OPS-DOC-1392` | `docs/operations/image-admission-hold-delivery-1392.md` |
| `OPS-DOC-1434` | `docs/operations/authority-source-delivery-1434.md` |
| `OPS-DOC-1450` | `docs/operations/frontend-dependency-delivery-1450.md` |
| `OPS-EMAIL-1371` | `docs/operations/email-agent-1371.md` |
| `OPS-EMAIL-1378` | `docs/operations/email-combined-1378.md` |
| `OPS-RUNNER-1382` | `docs/operations/runner-binary-provenance-1382.md` |

При добавлении управляемого документа реестр обновляется в том же PR.
