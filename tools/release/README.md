# Независимое обновление приложений

## Полный набор образов новой установки

`build-release.sh` собирает все записи `images.json`, включая отдельный
`image-admission-controller` с target `admission-controller-runtime`.
`make test-web-only-release` проверяет весь список через точку входа сборки:
точные targets, специализированный runner и передачу его digest в role base.
Проверка использует синтетические BuildKit/publisher и не обращается в registry.
Она не квалифицирует реальные образы, RoleImage, publication или node pull;
живое доказательство полного выпуска остаётся критерием #1977.

## Переход этой серверной установки на штатный профиль

По решению владельца #1810 готовится отдельный переход с hot reload на
immutable OCI и две реплики совместимых сервисов. План, exact проверки и
текущее состояние — [OPS-PUBLIC-STABLE-001](../../docs/operations/public-stable-1810.md).
Это не команда глобального dev bootstrap и не смена режима других установок.

`fetch-stable-charts.mjs --output /absolute/new-private-directory` анонимно
получает только три закреплённых chart существующих системных Helm release.
SHA256 проверяется по repo-owned locks; credentials пользовательского Helm
не используются. Каталог новый0700, архивы0600, перезаписи нет.
`stable-system-helm-plan.mjs --context k3d-kodex --charts /absolute/directory
--output /absolute/new-plan.json` выполняет только read-only/server dry-run.
Закрытый профиль `infra/stable-system/helm-profiles.json` допускает две реплики
cert-manager/cainjector/webhook/trust-manager, kube-state-metrics и Alertmanager,
resource bounds и exact PDB. Сравниваются все объекты исходного и нового render:
Secret, ключи, сертификаты, RBAC, PVC, images и любой посторонний объект должны
остаться неизменными. В плане только commitments, metadata и перечень изменений;
Helm values/render с возможными secrets остаются в памяти. Plan v2 связывает
все165 объектов текущих chart по UID/configuration; Secret/ConfigMap читаются
только через UID/RV, без data. Operator Prometheus без leader election остаётся1
вместе с ранее согласованными singleton.

`stable-system-helm-release.mjs apply|inspect|readback|rollback` принимает
`--context k3d-kodex --charts /absolute/chart-directory --plan /private/v2-plan
--output /private/new-journal`. Apply/rollback требуют `--approved-plan-sha`
после review и отдельного owner gate; кроме apply нужен `--journal` исходного
apply. Старые планы v1 не принимаются. Перед upgrade повторяются полный render,
revision, UID/configuration и clean source guards. Намерение fsync записывается
до Helm; неизвестный ответ не повторяется, проверяется exact revision/operation
и сохранённый render/values commitment. `inspect` не означает serving acceptance.
Readback проверяет две актуальные owned replica и прежние image IDs main/init.
Restore выполняется новой forward revision из exact первоначальных values,
с сохранением созданных PDB UID. Ручное снятие pending Helm lock, массовый
rollback «на предыдущую revision», удаление PVC/Secret/PDB и force запрещены.
Failed/pending частичный переход не выдаётся за готовность.

`stable-native-plan.mjs --context k3d-kodex --output /private/new-plan.json`
готовит отдельный read-only/server dry-run native K3s-профиля. Три текущих vendor
image связаны с index→linux/amd64 manifest→config и source serving image IDs.
CoreDNS/metrics-server сохраняют точные существующие AddOn/Service/RBAC;
для устойчивости профиля планируются только два соответствующих `.skip`
маркера. Это не `--disable` с удалением компонентов. Traefik получает
HelmChartConfig того же HelmChart, без второго release/ingress. Полный Helm
render разрешает только replica/resource/image/strategy и exact PDB; маршруты,
Service, TLS, RBAC и остальные объекты неизменны. Chart скачивается только из
существующего K3s API, проверяется lock SHA, сохраняется рядом с планом0600.
Это пока plan: native apply/recovery/перезапуск K3s ещё не выполнены.

Для двух AddOn существует `stable-native-addon-release.mjs
apply|inspect|readback|rollback --context k3d-kodex --plan /private/v2-plan
--output /private/new-journal`. Apply/rollback требуют `--approved-plan-sha`
после review/отдельного owner gate. Кроме apply нужен исходный `--journal`.
Повторный rollback после неизвестного create/patch дополнительно принимает
`--recovery-journal` завершённого первого восстановления, чтобы не подменять
causal receipt одним отсутствием ресурса. Непроверенное отсутствие после
create intent закрыто отклоняется. Созданные PDB удаляются только после source
serving proof, с exact UID/resourceVersion preconditions; `.skip` снимается
последним по marker inode receipt. Source manifests не переписываются.
Offline Docker tests проверяют настоящий marker worker без network/host mounts;
осиротевший lock не сносится автоматически. Traefik этим driver не меняется:
для HCC остаётся отдельный native controller workflow. Plan v1 не принимается.

`stable-go-release.mjs` предоставляет `plan|apply|inspect|readback|rollback`;
принимается только plan v3 с clean executor SHA. `plan` выполняет server-side
dry-run каждого target без persist. Apply/rollback требуют отдельного допуска
владельца на exact план после review. Для rollback обязательны исходный private
apply journal и сохранённые pins. Обычные сервисы возвращаются к исходному
spec/replicas, архиватор — строго к paused source с safe Role. Его доступность
восстанавливается отдельным свежим forward plan исправленного compiled OCI,
а не выдачей отозванного `deletecollection`. Recovery не объявляет релиз готовым.
CPU/memory/scratch bounds main и spool-init берутся из canonical Deployment
того же clean executor SHA. Hot toolchain requests без limits не переносятся
в compiled профиль. Sidecar ресурсы не меняются; inverse включает прежние
ресурсы без копирования неизменённых credentials.

`stable-frontend-release.mjs` отдельно переключает nginx/TLS/Service/Ingress
и immutable публичный runtime config; hostnames/SSO middleware сохраняются до
самостоятельной публичной OIDC-фазы. Факт локальной сборки или synthetic
recovery не заменяет registry/node pull и live browser приёмку.

Для bootstrap самого pull gateway используется
`stable-pull-bootstrap.mjs plan|apply|inspect|readback`. Он принимает private
`--publication-plan` v2 только для standalone `registry-pull-authorizer`,
связывает checked OCI и exact node identities и использует существующий
`import-local-image.sh`. Применение требует отдельного допуска на exact план;
`NODE_CACHE_ONLY` не означает публикацию, activation или fresh pull. При
unknown import сначала inspect/readback, старый изменившийся план не повторяется.
Seed не меняет Deployment; безопасный immutable cache при отмене сохраняется,
а rollback активации gateway принадлежит отдельной registry-поставке.

`stable-registry-release.mjs plan|apply|inspect|readback|rollback` управляет
только пятью существующими registry Deployment. Для `plan` нужны `--context`,
`--bootstrap-plan` и новый private `--output`; для остальных фаз — `--plan`,
`--journal` исходного apply и новый `--output`. Apply/rollback дополнительно
требуют `--approved-plan-sha` после отдельного допуска владельца. Activation
проверяет настоящий cache readback, приостанавливает старые Pod и сохраняет
PVC, credentials и маршруты. Три writer-роли получают отдельные immutable
HTTP-state Secret, общие для двух реплик каждой роли. Значения не попадают
в план/журнал. Rollback сверяет downstream drift, восстанавливает exact source
spec и удаляет только собственные Secret без действующих consumers.
Historical terminal Pod не считается репликой только при полном terminated
proof всех regular/init/ephemeral containers и проверенном owner lineage.
Это две сервисные реплики на том же диске, не HA содержимого или сервера.

`stable-admission-release.mjs plan|apply|inspect|readback|rollback` отдельно
переключает admission orchestrator. `plan` принимает `--context`, проверенный
`--publication-plan` v2 standalone controller и новый private `--output`.
Остальные фазы используют `--plan`; кроме apply нужен исходный `--journal`,
а apply/rollback требуют `--approved-plan-sha` после отдельного owner gate.
При owner idle и сохранённых pins старый binary сначала drain/join; затем
создаются отсутствующие Lease/PDB и добавляется только exact get/update Lease.
Проверяется не только serving digest двух Pod, но и свежий holder UID одного
из них. Потерянные ответы не повторяются. Rollback возвращает exact source
spec/labels и прежние Role rules после остановки новых Pod; Lease/PDB остаются,
holder/transitions не перезаписываются. Свежий forward plan закрепляет их
существующие UID. Уже наблюдаемое восстановление не повторяет PATCH.

Задача: #1222, общий план: #1204.

`scoped-release.mjs` обновляет digest образа или подготовленный source checkout
основного контейнера выбранного Deployment и собственную аннотацию релиза. Общие Secrets, trust, grants,
ConfigMaps, миграции, sidecar images, replicas и strategy не меняются.
Один target и группа используют одинаковый механизм.

## Выбор source и image

По [решению владельца #1343](https://github.com/codex-k8s/kodex/issues/1343)
hot reload — основной dev профиль на весь период разработки и последующих
ручных циклов, включая замечания после первой приёмки MVP. Для монтируемого
Go/Vue кода по умолчанию используется scoped source workflow ниже. Не требуется
пересобирать неизменный toolchain image или переводить все dev units на immutable
images ради нового Git SHA. Смена dev профиля — отдельное решение владельца;
[общие границы и сохранность данных](../../docs/runbooks/remote-hot-reload.md#профиль-разработки)
зафиксированы в runbook.

| Что изменилось | Необходимая подготовка и поставка |
| --- | --- |
| Только монтируемый application code | Проверенный новый source checkout, scoped plan/apply, actual source/process readback |
| Go/npm manifests или locks | Штатная подготовка exact dependencies/cache и проверка runtime-доступности; сама по себе не требует Docker build toolchain image |
| Dockerfile/base, OS packages, toolchain, native dependencies или встроенные assets | Сборка и доставка изменившегося образа с exact digest; незатронутые образы сохраняются |
| Встроенный runner/runtime/RoleImage binary | Явная image build/admission/promotion/digest цепочка до нового Job/Pod; прежние active attempt pins и immutable inputs сохраняются |

Подготовка кэша не снимает guards быстрого source release. Если manifests/locks
отличаются, требуется соответствующий dependency/config workflow; нельзя
обходить отказ CLI или выдавать старый кэш за подготовленный. Source update
не заменяет доставку встроенного binary, DB migration и config/security переход.
Обычные переносимые установки сохраняют immutable application image профиль
без hostPath; это не обязательная смена способа разработки на текущем сервере.

## Предварительные условия

- Node.js с поддержкой ES modules и `kubectl`; точный Kubernetes context.
- Уже подготовленный staging: `kodex.dev/local-profile=hot-reload` либо
  `kodex.dev/environment=staging`, `app.kubernetes.io/part-of=kodex`.
- `RollingUpdate`, `maxUnavailable: 0`, положительный числовой `maxSurge` и
  доступное текущее число replicas. Для workers уже активирован grant v2.
- Для image target образ собран, доставлен в registry и допущен существующим admission policy.
  Скрипт не обходит admission и не публикует неподтвержденные образы.
- Приложение совместимо с действующими API, событиями и схемой БД.
  Этот инструмент не выводит совместимость из Git SHA.

## Использование

Приватный JSON manifest версии 1 содержит `targets`: массив объектов с `name`
и выбранным `source` либо `image`. Для image target значение имеет вид
`repository@sha256:<64 hex>`. Перечень приложений закрытый; authority
infrastructure через этот путь обновлять нельзя.

В hot-reload профиле вместо `image` или вместе с ним можно задать
`source: {"path":"/srv/kodex-dev/workspace-new","revision":"<40 hex commit>"}`.
Скрипт запускается на доверенном dev host и проверяет оба checkout: точный root,
origin, commit и чистое дерево без приватного env внутри. Новые Go dependencies
должны быть заранее подготовлены штатным host prime; иначе новая replica не
сможет воспроизводимо собрать приложение. Для выбранных Go modules применяется
`python3 tools/dev/prime-go-cache.py plan|prime --profile staging-hot-reload`
с exact clean source/revision, shared cache root, явными `--module` и отдельным
private evidence. Полная команда и границы общего lock находятся в
[runbook](../../docs/runbooks/remote-hot-reload.md#подготовка-go-cache-перед-ограниченной-выкладкой).
Это не image rebuild и не запуск глобального render/up. Если cache не подготовлен,
новая replica не станет Ready, а старая останется доступной.

Go-приложение получает отдельный read-only `dev-application-source` mount.
Существующие mounts issuer/verifier/init остаются на прежнем checkout. Frontend
меняет только собственный source directory, не runner, runtime image или общий
кэш зависимостей. Изменение package.json/package-lock.json требует отдельной
подготовки runtime/cache и этим быстрым source-путём закрыто отклоняется.
После `prime-frontend-cache.sh` используется отдельный
[`frontend-dependency-transition.mjs`](../../docs/operations/frontend-dependency-delivery-1450.md):
source/cache CAS, immutable intent, readback и новый rollback plan. Обычный
source guard не ослабляется; Node image и соседние workloads не меняются.

Перед первым source release PWA новая чистая рабочая копия проходит отдельную
подготовку вложенных mountpoints. Команда не устанавливает зависимости и не
меняет Kubernetes: создаёт только отсутствующие Git-ignored каталоги под
проверенными дескрипторами Linux dev host. Существующие файлы и каталоги не
перезаписываются; symlink, чужая revision и изменения tracked files запрещены.

Создавайте новый source штатной командой, а не копированием рабочей среды:

```bash
node tools/release/create-application-source.mjs \
  --repository /srv/kodex-dev/workspace-current \
  --source /srv/kodex-dev/workspace-new --revision <40-hex-commit> \
  --confirm CREATE-STAGING-SOURCE
```

Команда создаёт только отсутствующий Git worktree на точной revision, с маской
022 для новых исходников и mountpoints. Исходная маска приватных журналов
восстанавливается при успехе и ошибке. Ignored files, env и credentials из
исходной рабочей копии не копируются; существующие файлы не получают chmod.
Если подготовка не завершилась, каталог остаётся для диагностики, а не
удаляется автоматически. Повтор в тот же каталог закрыто отклоняется.

Для этого Linux source-профиля tracked regular files должны быть читаемы,
tracked executables исполняемы, а каталоги читаемы и проходимы независимо от
UID/GID контейнера: проверяются соответствующие POSIX other-биты. Нечитаемая
рабочая копия, symlink или нестандартный tracked entry отвергаются до PATCH с
безопасным кодом ошибки. Проверка не использует привилегированную способность
оператора прочитать файл как доказательство runtime-доступа. Иные ACL, LSM или
нестандартные файловые системы требуют отдельной проверки профиля; права
исходников не заменяют live startup/readiness. Приватный каталог нельзя
исправлять массовым chmod: подготовьте новый чистый source.

```bash
node tools/release/prepare-application-source.mjs \
  --source /srv/kodex-dev/workspace-new --revision <40-hex-commit> \
  --confirm PREPARE-STAGING-SOURCE
```

`plan` и повторный preflight `apply` проверяют готовность `node_modules` и
`public/config` до PATCH. Неизвестный вложенный mount отклоняется до релиза,
а не обнаруживается после остановки контейнера. Read-only source и кэш
зависимостей остаются read-only.

HTTP-монитор `tools/dev/release-http-acceptance.mjs` запрашивает HTML-корень с
`Accept: text/html`, а JSON API с `Accept: application/json`. Cookie authority,
refresh и запись каждого реального отказа одинаковы; non-200 не превращается
в успешный результат ради прохождения проверки. Связанные дефекты: #1229, #1233.

```bash
node tools/release/scoped-release.mjs plan \
  --context staging --manifest /private/applications.json \
  --output /private/application-plan.json
node tools/release/scoped-release.mjs apply \
  --context staging --plan /private/application-plan.json \
  --evidence /private/application-release.jsonl --parallelism 2 \
  --timeout-seconds 300 --confirm APPLY-STAGING-APPLICATIONS
```

На dev host, где оператору выдан только passwordless k3s CLI, к обеим фазам
добавляется `--k3s-sudo`. Plan закрепляет `accessProfile=k3s-sudo`; apply без
того же флага закрыто отклоняется и не меняет Deployment.

План закрепляет cluster UID, Deployment UID и digest полного текущего spec,
не сохраняя сам spec или значения env. PATCH повторно проверяет resourceVersion.
Конкурирующее изменение не перетирается. План и журнал создаются исключительно
как новые файлы, поэтому повтор после обрыва не запускает слепую мутацию.

Ошибка одного target фиксируется отдельно, другие targets продолжаются с тем же
лимитом параллелизма. Старые доступные экземпляры сохраняет Deployment controller.
Автоматического rollback, повторного PATCH или пересоздания Deployment нет.

В записи `PATCH_ATTEMPT` находится `rollback`: target для нового плана отката.
Он проверяет digest текущего приложения и точный предыдущий release ID.
Откатывается только приложение; sidecar, revocation и replay state остаются
действующими. После timeout/crash сначала нужен readback фактического состояния.

Если единственная replica приложения уже не Ready, обычный `plan` сохраняет
zero-downtime guard и закрыто отказывает. Для такого incident используется
отдельный одиночный `recovery-plan`/`recovery-apply` с точной публичной ссылкой
на GitHub Issue. Он принимает только стабильный Deployment из одной unready
replica, сохраняет те же UID/resourceVersion/spec и application-only проверки.
Новую surge replica создаёт обычный RollingUpdate; инструмент не удаляет старый
Pod и не меняет sidecars, security/config или соседние workloads.

```bash
node tools/release/scoped-release.mjs recovery-plan \
  --context staging --incident https://github.com/codex-k8s/kodex/issues/1234 \
  --manifest /private/one-unready-application.json \
  --output /private/application-recovery-plan.json
node tools/release/scoped-release.mjs recovery-apply \
  --context staging --incident https://github.com/codex-k8s/kodex/issues/1234 \
  --plan /private/application-recovery-plan.json \
  --evidence /private/application-recovery.jsonl --parallelism 1 \
  --timeout-seconds 300 --confirm APPLY-STAGING-APPLICATION-RECOVERY
```

## Границы текущей реализации

- Production здесь намеренно запрещён. Для него требуется отдельное решение,
  runtime identity и проверка профиля; модель scoped patch переносима без SSH.
- Source rollout предназначен только для hot-reload dev host. В стандартном
  окружении используются исполняемые образы приложений с точным digest.
- После отдельной публикации нового trusted runner сначала
  `runtime-role-policy-binding.mjs plan --runner-reference <exact-ref>`
  заранее связывает runtime admission с новой активной policy. `apply` читает
  закреплённый runner из приватного plan и не требует повторять reference.
  Затем команда
  `default-runner-transition.mjs` согласованно переключает exact default image
  у `runtime-controller` и `control-plane`. `plan` закрепляет UID,
  resourceVersion и digest спецификаций, `apply` меняет только два literal env,
  а `inspect` читает частичный исход без повторного PATCH. Старый warm Pod
  заменяет штатная reconciliation при следующей RuntimeRevision. После первого
  rolling update `control-plane` инструмент выполняет второй закреплённый
  проход. Он запускается уже без реплик с прежним default image и не позволяет
  старому bootstrap вернуть системное runtime environment назад во время
  overlap. План закрыто отклоняется, пока binding не указывает на policy с тем
  же exact `nodeReadbackImage`.
- Конфигурация, expand/contract migrations, включение grant v2 и security rotation
  выполняются отдельно, не маскируются под обычный application release.
- После смены immutable runner policy инструмент
  `runtime-role-policy-binding.mjs` связывает admission runtime Pods с той же
  активной policy и exact `nodeReadbackImage`. Plan/apply сохраняют `Deny` и
  проверяют UID/resourceVersion; UNKNOWN требует readback.

Ротация authority key sets имеет отдельный forward-only lifecycle и
операторский readback `authority-rotation-transition.mjs`. Точный порядок,
безопасный abort до первой доставки и resume после неизвестного результата
описаны в [OPS-DOC-1390](../../docs/operations/authority-rotation-1390.md).
Инструмент материализует repo-owned status Job из exact publisher image, делает
UID/resourceVersion CAS только registry ConfigMap и перезапускает только
publisher Deployment. Наличие прежней completed migration Job не требуется.
- Render и локальные тесты не доказывают live zero-downtime. Групповые,
  повторные и rollback сценарии на staging относятся к #1223.

## Миграции Control Plane в hot-reload

Для immutable staging `k3d-kodex` существует закрытый профиль `outbox-index`
с отдельными `plan → check → stop → apply/inspect → resume`. Он сохраняет прежний CP
image на время миграции и принимает exact stable build/publication receipts.
Перед stop требуется exact read-only connection check, а явная attempt2 связывается
с известным failed/resumed parent; UNKNOWN не открывает новый create.
Порядок с адресным maintenance, UNKNOWN/crash recovery и проверкой доступности
описан в [OPS-CP-IMMUTABLE-MIGRATION-1855](../../docs/operations/control-plane-immutable-migration-1855.md).
Для SERVER_DAG_V1 закрытый профиль `server-workflow` проводит только переход
Goose `20261026000200 → 20261026001000`, со всей цепочкой003…010 и отдельными
readonly pre/postcondition SQL. Он переиспользует этот maintenance protocol;
старый `project-purge-authority` не принимает новую версию. Exact schema/ACL,
VFS retention и purge graph проверяются до PASS. Подробные ограничения
активации и forward-only recovery — в разделе SERVER_DAG_V1 того же runbook.
Остальные профили ниже сохраняют собственный прежний контракт.

`control-plane-migration.mjs` создаёт отдельный exact-version Job и сохраняет
приватный журнал intent/readback. Если базовый `control-plane-migrate` уже
удалён штатным TTL, read-only plan получает `--base-render` с приватным
`render.yaml` текущего контура. Инструмент извлекает только migration Job,
закрепляет UID, resourceVersion и spec digest живого Deployment
`control-plane`, повторно проверяет render/source/migration digest перед
созданием и не повторяет Job после неизвестного ответа.

```bash
node tools/release/control-plane-migration.mjs plan \
  --context staging --profile materialization-global \
  --base-render /private/render.yaml \
  --source /srv/kodex-dev/exact-source --revision <exact-sha> \
  --plan /private/cp-migration-plan.json
node tools/release/control-plane-migration.mjs apply \
  --context staging --profile materialization-global \
  --plan /private/cp-migration-plan.json \
  --evidence /private/cp-migration-evidence.jsonl \
  --confirm APPLY-STAGING-CP-MIGRATION
```

Для forward-only обновления server-owned default runtime profile используется
профиль `runtime-profile-default`; он не останавливает работающие реплики
Control Plane и не изменяет существующие Agent runtime revisions.

## Локальная проверка механизма

```bash
node --test tools/release/scoped-release.test.mjs tools/release/application-source.test.mjs tools/release/worker-grant-transition.test.mjs tools/release/image-writer-capability.test.mjs
```

Проверяются изоляция sidecar sources, сохранение trust/env, отказ небезопасной
стратегии, legacy grants и чужого профиля, source revision/rollback binding,
конкурентность группы и независимый исход каждого target. Полный bootstrap
`remote-dev.sh up` не является обычным application release и может заново
согласовать весь dev render; для повседневной выкладки используется этот
выборочный путь. Staging activation и пользовательская доступность проверяются
отдельно в #1223.

Переход Recreate/v1 → instance grants/v2 → RollingUpdate выполняет отдельный
`worker-grant-transition.mjs`: [порядок, ограничения и evidence](../../docs/operations/independent-releases.md#управляемая-активация-disposable-hot-reload).

Его exact active inventory исключает только terminal `Succeeded`/`Failed` Pods
из всех принадлежащих Deployment ReplicaSet; история не удаляется. Pod старого
RS с `replicas: 0` остаётся блокирующим, если он Running/Pending/Unknown.
`deletionTimestamp` сам по себе не исключает Pod: нетерминальный terminating
predecessor блокирует переход. Неизвестная/отсутствующая phase также не скрывается. Проверки
Ready, числа активных replicas и Deployment UID/resourceVersion/spec сохраняются.
Regression #1405 входит в `worker-grant-transition.test.mjs`.

Для единственного image writer `role-image-builder` используется закрытый
`role-image-builder-writer-capability.json`: exact image + CRI/process readback
через SRE host root. Новых CLI flags нет; CP reader/source guards сохраняются.


`runner-policy-transition.mjs`: [отдельная выкладка runner base и admission policy](../../docs/operations/runner-policy-release.md).
Профиль использует разрешённое окно остановки приложения, сохраняет прежние
immutable policies и опубликованные pins; обычный application release его не запускает.
Проверка application release охватывает также native grant sidecars в
`initContainers`; одной аннотации v2 без точного Pod UID каждого writer недостаточно.
CP проверяется адресными mTLS RPC обеих реплик; для runtime-controller
используется отдельный idle A→B→A proof из `runtime-leader-handoff.mjs`,
передаваемый как `--handoff-proof` и в plan, и в apply. Точные команды,
authority/lifecycle, пределы доказательства и запрет повторного сигнала после
неопределённого ACK приведены в том же runbook.

## Приёмка независимых версий

Issue #1253. `tools/dev/component-manifest.mjs` имеет три read-only режима:
`inventory` собирает фактические версии без заявления о совместимости,
`capture` создаёт кандидат manifest, `verify` проверяет заранее зафиксированный
manifest. Ни один режим не обновляет Kubernetes или источники. Это профиль
`component-revisions`; старый bootstrap/render profile сохраняется без флага.

Manifest включает cluster UID, namespace UID и полный набор Deployment,
StatefulSet и DaemonSet в `kodex-system`. Для каждого фиксируются UID, digest
полной спецификации, exact immutable image references, фактические imageIDs,
source roots/revisions отдельно для всех `/workspace` mounts и native sidecars.
Pods выбираются через controller ownerReferences; одноимённые labels у Job не
участвуют. Проверяются observed generation, число реплик, Ready, завершённые
init containers, совпадение Pod command/args/env/mounts/volumes и аннотаций с
шаблоном. У Air читается digest `/proc/PID/exe` единственного работающего
процесса, включая ещё работающий удалённый inode. Чтение `build/main` не
подменяет эту проверку. Начальная и конечная Kubernetes snapshots должны
совпасть. Pod UID и restart counts сохраняются как наблюдение; законная замена
Pod той же спецификации и binary digest не требует нового manifest.

Это проверка source mount, процесса и Kubernetes metadata, не криптографическая
аттестация сборки из исходников. Для PWA Vite фиксируются exact imageID и
read-only source mount; работа пользовательского пути доказывается browser
smoke/discovery отдельно. Ready и manifest сами по себе не закрывают QA64,
контракты провайдеров, runtime Jobs, schema, rotation или внешние эффекты.

Сначала `inventory --context "$CONTEXT" --output "$NEW_INVENTORY"` собирает
component names, source revisions и imageIDs для заполнения матрицы. Его статус
`INVENTORIED` не является PASS, такой файл нельзя передать в verify как manifest.
Перед capture release plan готовит private compatibility JSON:

```json
{
  "version": 1,
  "components": [
    {
      "component": "Deployment/control-plane",
      "revisions": {"source": ["<точные source revisions по возрастанию>"], "imageIDs": ["<точные imageIDs по возрастанию>"]},
      "provides": {"control-plane-rpc": "<64 hex contract digest>"},
      "requires": []
    },
    {
      "component": "Deployment/control-api-gateway",
      "revisions": {"source": ["<точные source revisions по возрастанию>"], "imageIDs": ["<точные imageIDs по возрастанию>"]},
      "provides": {},
      "requires": [{"component": "Deployment/control-plane", "contract": "control-plane-rpc", "acceptedSHA256": ["<64 hex supported contract digest>"]}]
    }
  ],
  "evidence": [{"path": "/private/approved-compatibility.md", "sha256": "<64 hex file digest>"}]
}
```

Пример показывает две записи, а не полный cluster profile: обязательна
ровно одна запись для **каждого** наблюдаемого workload, включая инфраструктуру.
`source` содержит sorted unique revisions всех его mounts; `imageIDs` — sorted
unique фактические IDs всех контейнеров, включая init. У image-only workload
`source: []`. Матрица содержит все затронутые wire/schema/runtime зависимости
и доказательства поддерживаемых digest для точных component revisions. Для
компонента без таких зависимостей допустимы пустые provides/requires с явным
обоснованием в evidence. Набор не выводится автоматически из Git SHA.

Инструмент сверяет полный набор компонентов, revisions и imageIDs матрицы,
наличие producer и попадание его contract digest в закрытый consumer список.
Файлы доказательств читаются и проверяются по SHA256. Содержание технических
утверждений и полноту графа проверяет автор release plan по каноническим
контрактам и выполненным проверкам; CLI не называет произвольную декларацию
новой доказанной совместимостью. После любого изменения версии требуется
актуализировать матрицу и доказательства, затем создать новый manifest.
Секреты, payload, provider inputs и персональные данные в эти файлы не входят.

```bash
node tools/dev/component-manifest.mjs capture --context "$CONTEXT" \
  --compatibility "$PRIVATE_COMPATIBILITY" --output "$NEW_MANIFEST"
node tools/dev/component-manifest.mjs verify --context "$CONTEXT" \
  --manifest "$NEW_MANIFEST" --output "$NEW_EVIDENCE"
./tools/dev/remote-dev.sh status --env-file "$REMOTE_ENV" \
  --expected-sha "$HARNESS_SHA" --component-manifest "$NEW_MANIFEST"
./tools/dev/remote-dev.sh smoke --env-file "$REMOTE_ENV" \
  --expected-sha "$HARNESS_SHA" --component-manifest "$NEW_MANIFEST"
./tools/dev/remote-dev.sh acceptance --env-file "$REMOTE_ENV" \
  --expected-sha "$HARNESS_SHA" --component-manifest "$NEW_MANIFEST" \
  --resource-prefix "$NEW_PREFIX" --run-timeout-ms 1800000
```

Общий бюджет readback — 10 минут, отдельного kubectl/git запуска — до 30 секунд
(у source inspector git — 10 секунд). Timeout закрыто отклоняет проверку.
Пути output всегда новые: перезапись manifest/evidence запрещена. `capture`
выдаёт `CAPTURED`, а не `PASS`. Оператор сверяет кандидат с согласованным
release plan до приёмки; изменившийся UID/spec/source/image/contract не
исправляется автоматическим recapture. `verify` закрыто отказывает и требует
диагностики. Возвращаемый `manifestSHA256` относится к закреплённому manifest,
а не к каждому последующему timestamp наблюдения.

`--expected-sha` в этом профиле закрепляет **оснастку**, а serving versions
берутся из component manifest. Browser report и visual evidence получают
`sourceRole: harness` и `servingManifestSHA256`; прежний `sourceSHA` сохраняется
как совместимое поле SHA оснастки. Full summary содержит `evidenceProfile` и
SHA256 файла manifest. Поддержанный readback выполняется до и после browser
и после всех batch, без глобального `up`, пересборки archive/STT образов или
перехода соседей на общий source. Тест механизма Air/Vite доступен отдельно
через явный `--batch hot-reload` без component manifest.

Локальная публичная проверка: `make test-full-local-e2e-entrypoint`. Она
включает Node negative/CLI fixtures и shell entrypoint contract, не обращается
к staging и не является live acceptance. Актуальная документация Kubernetes
Deployment/ReplicaSet/Pod readback проверена через Context7 `/kubernetes/website`.

## Authority freshness и отдельный issuer image

Полный порядок additive SQL → security sidecars → future Job producer →
CAS activation30s, capability/readback, независимые partition и точное
восстановление описаны в [OPS-DOC-1313](../../docs/operations/authority-freshness-1313.md).
Application-only scoped release не изменяет эти ресурсы. `runner-policy-transition`
дополнительно принимает `--authority-issuer-image` при сохранении текущего
`--runner-digest`; перед resource phase используются additive `schema` и `admission`.

Для #1313 узкий `tools/dev/build-local-image-supply-chain.sh --component authority-security`
с обязательным `--context` собирает только authority runtime и admission reader,
импортирует их в локальный k3s image store и проверяет manifest digests.
Точные аргументы и граница single-host профиля приведены в OPS-DOC-1313;
это не registry push и не global `up`.

Короткоживущие admission/promotion Jobs наблюдаются через
`authority-freshness-job-proof-watcher.mjs`. Для RoleImage перехода контроллер
сначала создаёт server-owned reservation с `spec.suspend=true` по
[OPS-DOC-1381](../../docs/operations/image-admission-proof-hold-1381.md).
Watcher plan версии 2 закрепляет exact Job name, UID, held/released spec,
policy и capability; `watch` пишет fsync intent до снятия hold и ждёт running
executable плюс terminal success. `image-admission-proof-hold.mjs` включает
bounded режим, снимает exact hold только при совпавшем watcher `INTENT` и
поддерживает readback-only `resume` после `UNKNOWN`. Старый plan до создания
Job остаётся совместимым, но не используется для нового RoleImage proof.
Полные команды, исходы и guards приведены в OPS-DOC-1313 и OPS-DOC-1381.
Одиночный `authority-freshness-job-proof.mjs`
поддерживается только когда exact Job уже находится в состоянии running.

Перед первым включением hold после изменения controller/VAP используется
отдельный переход [OPS-DOC-1392](../../docs/operations/image-admission-hold-delivery-1392.md).
`image-admission-hold-capability.mjs` связывает exact clean source, immutable
`image-admission` manifest и ожидаемый executable SHA-256. Затем
`image-admission-hold-delivery.mjs` одним immutable plan выполняет bounded
`pause → reader → policy-jobs → policy-release → binding-release → open`.
Для циклического controller сначала `image-admission-quiesce.mjs` останавливает
только controller, доказывает exact Failed/no-work terminal inventory, запускает
его paused для штатного cleanup и ждёт natural Job TTL. Delivery принимает
готовый quiesce receipt и оставляет controller paused; отдельный fresh open plan
проверяет полный delivery evidence и выполняет единственный CAS `pause=false`.
Каждая mutating фаза меняет один resource по UID/resourceVersion/spec CAS;
фактический reader подтверждается CRI identity и `/proc/PID/exe`. `observe` и
`resume` только читают authoritative state после неопределённого исхода и не
повторяют patch. До включения hold обратные фазы возвращают controller/VAP по
UID/resourceVersion/spec CAS; созданные policy resources удаляются с Kubernetes
DELETE preconditions. Общий `remote-dev up` для этой security/config фазы
запрещён.

## Серверное хранилище browser proxy session

Изменение backend OAuth2-proxy не является application-only release.
`proxy-session-store.mjs` готовит отдельную TLS/ACL/PVC dependency и выполняет
проверяемый CAS cutover двух control-center proxy replicas с одним штатным
повторным входом. Фазы install/readiness/maintenance/cutover/login, backup и
ограничения rollback описаны в
[OPS-DOC-1383](../../docs/operations/proxy-session-store-1383.md).
Сроки Keycloak/BFF и reuse не расширяются. Старый backup не восстанавливает
отозванные сессии; slow-provider lease defect отслеживается отдельно в #1388.


## Проекция OIDC policy приложения CP: восстановление #1476

`control-plane-policy-projection.mjs` исправляет конкретный случай: publisher
сохранил policy revision77 с тремя `__KODEX_OIDC_ISSUER__`, и новая реплика CP
не проходит проверку credential binding. Инструмент не меняет registry,
подписанные snapshots, keys, policy revision, floors или историю ротации.
Он создаёт immutable ConfigMap с отрендеренным input приложения CP и меняет
только его policy path/mount. Значения issuer/audience берутся из текущей
конфигурации CP; разрешения, методы и остальные поля policy сохраняются.
Это environment projection исходного документа, не новая authority publication.

Допускается незавершённая замена CP, если все требуемые старые реплики available,
RollingUpdate имеет maxUnavailable0 и положительный maxSurge. Это отдельный
ремонт известного дефекта; guards обычного scoped release не изменяются.
Plan закрепляет namespace/deployment/registry/config identity и fingerprints.
Apply создаёт только новую projection ConfigMap и выполняет CAS patch CP.
Неопределённый результат сначала проверяется через observe; повторный apply
без authoritative readback запрещён. Существующие ConfigMaps не удаляются.

Запуск из exact clean checkout, новым приватным plan path:

```sh
node tools/release/control-plane-policy-projection.mjs plan \
  --context default --k3s-sudo --output /private/new-projection-plan.json
node tools/release/control-plane-policy-projection.mjs apply \
  --context default --k3s-sudo --plan /private/new-projection-plan.json \
  --confirm APPLY-STAGING-CP-POLICY-PROJECTION
node tools/release/control-plane-policy-projection.mjs observe \
  --context default --k3s-sudo --plan /private/new-projection-plan.json
```

`--k3s-sudo` использует выданный staging доступ sudo -n k3s kubectl. Без него
используется kubectl с явно выбранным context. APPLIED доказывает только
совпадение spec/config; rollout, protected RPC, OIDC и пользовательский run
проверяются отдельно. Возврат к старому пути вновь активирует известный
неотрендеренный документ; поэтому при неуспехе сохраняются старые доступные
реплики и выполняется адресное исправление, а не слепой rollback policy/keys.

Остаток #1476: устранить публикацию template в будущем rotation flow и определить
жизненный цикл удаления/замены проекции при следующей policy. Не закрывать Issue
по одному исправлению startup. Независимый контур #1470 остаётся отдельной работой.

Локальные проверки:

```sh
node --test tools/release/authority-policy-environment.test.mjs \
  tools/release/control-plane-policy-projection.test.mjs
```

Для SSH/Compose действует отдельный профиль `ssh-compose`: только переход
`20261026001000 → 20261027000100`. Preflight требует exact server010 schema,
все bundle/retention/purge/ACL-инварианты, отсутствие новых SSH columns/functions
и нулевые штатные active counters. Прежний `server-workflow` не принимает новый
Goose head. После штатных check/stop один immutable migrator применяет новый DDL;
readback выполняет `ssh-compose-migration-postcondition.sql` с полным наследуемым
SERVER proof и отдельными purpose/snapshot/enum/trigger/function/ACL checks.
Ни значения Secret, ни DSN через эти metadata queries не читаются.
Неизвестный исход требует inspect того же intent; повтор DDL не разрешается.
Rollback схемы не поддерживается: дальнейшее восстановление только совместимым
образом и forward migration, без удаления purpose, receipt или immutable pins.

## Возврат API после выпуска каталога провайдеров на policy 125

Сначала оператор подготавливает и одобряет точный план публикации через
`tools/install/provider_catalog_rollout.py`. После штатного `close` API передайте
его квитанцию обычному `component-api-traffic.mjs plan --action isolate` и
добавьте четыре параметра выпуска.

```bash
--provider-catalog-plan "$catalog_plan" \
--provider-catalog-plan-sha256 "$catalog_plan_sha256" \
--provider-catalog-state "$catalog_state_directory" \
--provider-catalog-authority-target "$authority_target"
```

Пути абсолютные. `catalog_plan_sha256` относится к байтам плана выпуска.
`authority_target` использует ту же установку и тот же контекст и штатный scope из
шести ресурсов для authority с OIDC ConfigMap. Примените isolate обычной
командой `apply` с хешем traffic-плана и сохраните её квитанцию.

Дождитесь `PUBLISHED` в штатном издателе каталога. Затем выполните
`component-api-maintenance.mjs plan --action open` и `apply` со штатными
close/isolate receipts. Gateway запускается с изолированным Service.
Для `component-api-traffic.mjs plan --action restore` и `apply` передайте
обычные close/isolate receipts и добавьте `--api-open-plan` и
`--api-open-evidence`. При `status` достаточно обычных аргументов своего плана
и журнала. Этот профиль повторно проверяет текущий authority snapshot,
квитанцию публикации, работающие компоненты и границы текущего окна перед
изменением Service. Таймаут записи разрешается через `status` того же плана.

Поддерживаются свежая установка с подтверждённым `PROMOTED` genesis и
действующая установка с полностью закрытой `RETIRED` ротацией. Команда
завершается ошибкой при изменившихся issuer, registry, workload или owner pins,
незавершённой публикации и отсутствии квитанции открытия Gateway. При
незавершённом выпуске оператор возвращается к штатному `reconcile` с тем же
планом и журналом публикации.
