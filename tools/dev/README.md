---
id: GUIDE-DOC-LOCAL-DEV-001
title: Локальный запуск Kodex
type: guide
status: approved
owner: manager
version: 1.0.3
updated: 2026-12-29
---

# Локальный запуск

## Ранний provider ACK

Наблюдатели `provider-input-ack-capture.py` и `provider-failure-capture.py`
с `--assistant-scope SYSTEM` по умолчанию принимают
только глобальный SYSTEM без проектного контекста. Для SYSTEM на странице
проекта требуется явный `--expected-project-ref <точный-project-ref>` из
свежего owner readback: ACK должен содержать ровно этот opaque ref. Scope не
выводится из project, и контекст экрана не становится источником полномочий.
Для `NONE` и `PROJECT` флаг добавляет ту же точную проверку. Неверный или
несовпадающий pin закрыто отклоняется; tuple, image, task, redaction и повторное
чтение того же Pod UID сохраняются. Failure-наблюдатель проверяет этот pin
при initial ACK, в follow stream и при каждом ограниченном rejoin; непустой
project никогда не выводится автоматически из наблюдаемого ACK.

Точные параметры доступны через `./dev.sh identity --help` и `--help`
соответствующего helper. Перед запуском проверяются локальный kubeconfig,
принадлежность существующих ресурсов и приватный каталог состояния.
Удалённый hot reload описан отдельно в `docs/runbooks/remote-hot-reload.md`.

Единственный профиль стенда — `web-only`. Подключите тестовый сервер
Mattermost в разделе интеграций после запуска. Для внешней проверки
нужны общедоступный HTTPS-адрес и разрешение на тестовую доставку.
При переходе со старого локального профиля используйте тот же каталог состояния.

## Отдельный этап SSO

Из корня клона после безопасной загрузки `KODEX_LOCAL_OWNER_USERNAME`,
`KODEX_LOCAL_OWNER_EMAIL` и `KODEX_LOCAL_OWNER_PASSWORD`:

```bash
./dev.sh identity \
  --kubeconfig /home/s/.kube/kodex-dev-local \
  --context default \
  --state-directory /home/s/.local/state/kodex-local-trusted \
  --management-surfaces control-center
```

Этап использует штатные bootstrap, генерацию материалов и настройку
Keycloak. Он не требует provider authorization или сборки runner, не
разворачивает прикладные сервисы и не доказывает вход через Control Center.
Результат этого этапа нельзя обозначать как успешную приёмку приложения.

`--management-surfaces control-center` исключает чтение и запись Secrets
Grafana/Headlamp и настройку их OIDC clients. Режим `all` сохранён для
полного контура; его нельзя применять к общим ресурсам без проверки
принадлежности. Параметр поддерживается также командами
`materialize-identity-secrets.sh` и `configure-keycloak.sh`.

Профиль управляемого Keycloak применяет роль для входа в Control Center к
учётным записям realm. Для ручной проверки создайте обычную учётную запись в
этом realm и войдите в отдельном профиле браузера. До первого назначения
Control Center показывает «Учётная запись создана» и «Проверить доступ».
Назначьте ей роль в Kodex и выполните повторную проверку доступа. Роль входа
в Keycloak применяется только на внешнем слое Control Center. Если обе
разрешённые роли отсутствуют, OAuth2 Proxy отклоняет вход.

После успешной генерации файлов сохраняется отдельный
`generated-material-contract-revision.json`. Он разрешает продолжить
bootstrap с теми же материалами, но не означает завершения настройки
NATS или успешного развёртывания. Несовпадение контракта не приводит к
удалению namespace или материалов: требуется отдельное решение о восстановлении.

## Локальный HTTPS и системное доверие

После bootstrap локального CA, этапа SSO и общего render можно отдельно
выпустить публичный сертификат Control Center и установить существующий CA
в системное хранилище этой машины:

```bash
python3 tools/dev/bootstrap-local-https.py \
  --kubeconfig /home/s/.kube/kodex-dev-local --context default \
  --render /home/s/.local/state/kodex-local-trusted/render-trusted.yaml \
  --ca-file /home/s/.local/state/kodex-local-trusted/kodex-local-ca.crt
```

Helper разрешает только точный IPv4 loopback Kubernetes API, проверяет локальные labels,
совпадение CA с кластером и точные публичные ресурсы из render. Он применяет
только сертификат и три ingress Control Center без force-conflicts; SSO уже
должен иметь готовый сертификат. Через `sudo -n` устанавливается только
публичный CA в `/usr/local/share/ca-certificates/kodex-local-ca.crt` и
обновляется системное доверие. Другой существующий CA не перезаписывается.
Chrome получает доверие через NSS на общем этапе `bootstrap-cluster.sh`;
после изменения доверия уже открытый браузер может потребовать перезапуска.
Подготовка k3d явно привязывает Kubernetes API к выбранному IPv4 loopback
на порту `6443`; публикация API на `0.0.0.0` не считается готовым локальным
контуром. `--replace-owned` допускает пересоздание только точного k3d-кластера с ожидаемыми
read-only mount и закрытым набором namespace; чужая namespace или workload в `default`
закрыто запрещают замену.
Тот же bootstrap устанавливает и проверяет точный repo-owned AppArmor-профиль
`kodex-provider-runtime`, необходимый для внутреннего bubblewrap sandbox при
включённом системном запрете unprivileged user namespaces. Отдельный безопасный
readback доступен через `sudo -n tools/dev/configure-provider-sandbox.sh --mode readback`.

Сертификаты обслуживают `control.127.0.0.1.nip.io` и
`sso.127.0.0.1.nip.io`. Успешный TLS не означает готовности приложения:
до развёртывания backend Control Center может отвечать HTTP 404.
Документация cert-manager по SelfSigned/CA issuer, Certificate и Ingress
проверена через Context7; публичный ключ CA доверяется только локально.

Если при смене адреса хоста после перезагрузки ServiceLB сохраняет старый
`DEST_IPS`, repo-owned `reconcile-local-ingress.sh` проверяет local context,
единственный узел и владение Traefik, после чего заменяет только устаревший
ServiceLB Pod. Для автоматического повтора при запуске пользовательского
systemd и раз в две минуты:

```bash
bash tools/dev/configure-local-ingress-timer.sh \
  --context default --kubeconfig /home/s/.kube/kodex-dev-local --mode apply
bash tools/dev/configure-local-ingress-timer.sh \
  --context default --kubeconfig /home/s/.kube/kodex-dev-local --mode readback
```

Installer не пишет в кластер напрямую: он создаёт только два точных user-unit,
не перезаписывает чужие unit и требует kubeconfig владельца mode `0600` с
loopback API. Сам service запускает узкий reconcile; если API ещё не поднялся,
следующее срабатывание timer повторит проверку. Автозапуск относится к
пользовательской сессии, а не к system-level boot без входа пользователя.
После установки отдельно проверяют `systemctl --user list-timers
kodex-local-ingress-reconcile.timer`, readback `reconcile-local-ingress.sh` и
HTTPS без `-k`. Фактический reboot-тест остаётся отдельной проверкой.

## Защищённый ввод credential интеграции

После отдельного разрешения владельца helper настраивает только credential
уже созданного точного Context7/GitHub connection. Перед запуском штатным
owner GET подтверждают ref, version, package pins, `credentialsConfigured=false`
и `CONFIGURE_CREDENTIAL`. Ключи SSO и выбранной интеграции helper читает только
из `/home/s/.codex/agent-secrets.env`; значения не передают через CLI.

Для Node24 локальный HTTPS с установленным выше системным CA требует явного
`NODE_USE_SYSTEM_CA=1` при запуске Node. Это включает системное доверие вместе
с bundled CA и сохраняет проверки TLS/hostname. Успешный Chromium SSO отдельно
не доказывает, что Node fetch использует то же хранилище. Параметр применяют к
Node-процессу; секреты или дополнительное окружение Chromium не наследует.

Из корня клона, с несекретными переменными из свежего GET:

```bash
NODE_USE_SYSTEM_CA=1 node tools/dev/protected-secret-input.mjs \
  --mode integration-credential \
  --origin https://control.127.0.0.1.nip.io \
  --identity-origin https://sso.127.0.0.1.nip.io \
  --connection-ref "$connection_ref" --expected-version "$connection_version" \
  --definition-key github --secret-key CODEX_GITHUB_AGENT_INTEGRATION_TOKEN \
  --idempotency-key "$credential_operation_uuid" \
  --confirm CONFIGURE_EXACT_INTEGRATION_CREDENTIAL
```

Для Context7 выбирают только `--definition-key context7 --secret-key CONTEXT7_API_KEY`.
UI-копия GitHub требует также всех четырёх exact managed pins по штатному
owner history/impact; отсутствие этих pins не разрешает копию автоматически.
Новая опубликованная UI-ревизия может соответствовать следующей версии
SHIPPED-пакета: текущие content, digest и capability schemas должны точно
совпасть с актуальным каталогом после нормализации только `origin`. Исторический
copy provenance доказывает исходную копию, а не полномочия новой ревизии.
При обновлении дополнительно проверяются исходная ревизия `SUPERSEDED`, её
точный digest и строго возрастающая версия пакета; drift, произвольное
редактирование и rollback закрыто отклоняются. Привязку новой ревизии
подтверждает свежий owner impact, а не переданные CLI идентификаторы.
`PASS` включает один PUT с OCC/idempotency, receipt и fresh readback.
Отказ выводит только `status`, прежний закрытый `code` и локальный `phase`:
`PREFLIGHT|SSO|BOOTSTRAP|CONNECTION|CATALOG|CREDENTIAL|READBACK`.
`BOOTSTRAP` включает первый owner-session metadata GET до bootstrap API.
`UNKNOWN` сохраняет прежний запрет повторять mutation до штатного readback.
TLS verification не отключают, origins и credential scope не расширяют.

Node24 CLI и `NODE_USE_SYSTEM_CA=1` проверены через Context7
`/websites/nodejs_latest-v24_x_api` и
[официальный Node CLI](https://nodejs.org/docs/latest-v24.x/api/cli.html#node_use_system_ca1).

## Исходники hot reload

`render-local.sh --security-profile trusted-cluster --host-uid … --host-gid …`
проверяет non-root identity и read-only source mounts. Helper
`local_hot_reload.py prepare-source-mask` создаёт только отсутствующие
`.agents`/`.kodex-dev`, проверяет существующие `.git` и `.env*` без чтения
содержимого и отклоняет симлинки. Права существующих каталогов не меняются.
Кэш должен находиться вне клона. Успешный render не заменяет проверку
фактических Pod, владельца cache marker и hot reload в браузере.

## Материалы trusted-cluster

`tools/install/materialize-secrets.sh` принимает явные
`--security-profile trusted-cluster --render <общий-render>` и проверяет
профиль render до записи Secrets. Authority projections, bootstrap roots,
authority telemetry trust и runtime execution client TLS не создаются.
Существующие authority-ресурсы не удаляются. Остальные материалы, включая
OIDC, PostgreSQL, NATS и внешнюю цепочку сборки образов, сохраняются.

Для первоначального запуска без provider account доступен
`--provider-mode deferred`, только с явным `trusted-cluster` и без
`--provider-auth-file`. Это не создаёт фиктивную авторизацию и не доказывает
работоспособность запуска моделей. По умолчанию остаются `protected` и
`configured`, требующие настоящий provider authorization file.
Secrets нового профиля получают ownership labels; существующий Secret без
совпадающих labels закрыто отклоняется, а конфликты записи не форсируются.

## Поэтапное развёртывание данных

После загрузки материалов первый этап запускается через штатный deploy:

```bash
KUBECONFIG=/home/s/.kube/kodex-dev-local bash tools/dev/deploy-local.sh \
  --context default --mode apply --security-profile trusted-cluster --stage data \
  --render /home/s/.local/state/kodex-local-trusted/render-trusted.yaml \
  --state-directory /home/s/.local/state/kodex-local-trusted
```

Этап проверяет loopback API, профиль, source/cache mounts и текущий UID/GID.
Он создаёт параметры admission до bindings, затем остальные базовые ресурсы
и четыре StatefulSet: PostgreSQL Control Plane, PostgreSQL email-bridge,
NATS и SeaweedFS. Конфликты не форсируются; существующие ресурсы требуют
локальных ownership labels либо подтверждённого Apply от `kodex-local-dev`
вместе с label `trusted-cluster`. Jobs, PVC и прежние ресурсы не удаляются.
`--mode readback` проверяет этот же этап без повторного apply.

Успех `--stage data` не означает запуска миграций, приложения или готовности
MVP. Монолитный deploy нового профиля закрыто отклоняется; прежний
`protected --stage full` сохранён отдельно.

Следующий этап — тот же вызов с `--stage migrate`: versioned S3 probe,
миграции Control Plane и email-bridge, runtime DB credentials и broker
bootstrap. Job получает суффикс digest своего манифеста; повтор того же
входа ожидает существующую Job, не удаляя её. Изменившийся вход создаёт
новую Job, forward-only миграции повторно проверяют текущее состояние БД.
Runtime DB bootstrap в `trusted-cluster` не ожидает authority roles/schema.
Для последующей миграции только Control Plane можно добавить
`--workload control-plane-migrate`: остальные bootstrap Jobs и ConfigMap не
применяются повторно. Selector допустим только с `--stage migrate`.

`--stage network --mode apply` применяет только NetworkPolicy из проверенного
render и не перезапускает StatefulSet. Это позволяет доставить точную
недостающую связь уже ожидающей Job. Сам по себе успешный apply не доказывает
отрицательную сетевую проверку или готовность приложения.

`--stage integration-egress` после `migrate` доставляет только admission
policy и bindings публикации, исходную immutable ConfigMap, RBAC, Service
`egress-gateway-openapi` с selector поколения и NetworkPolicy для
OpenAPI-интеграций. Затем выбранные Control Plane,
integration-gateway и egress-gateway обновляются через `--stage core
--workload <имя>`. При отсутствии опубликованных подключений порт `8083`
штатно отвечает `503`, не меняя общую готовность Pod. Положительный вызов
проверяется отдельно с опубликованной definition и разрешённым origin;
успешный apply стадии этого не доказывает.
При повторном `core --workload egress-gateway` helper сохраняет только
проверенные live-поля owner-проекции (поколение, digest, immutable ConfigMap)
и не откатывает их к bootstrap-поколению из render. OpenAPI Service выбирает
только Pod с этим поколением; во время смены policy старый Pod не получает
новые OpenAPI CONNECT, а остальные listener остаются на прежнем Service.

`--stage supply-chain` выполняется после `data`, `network` и `migrate`. Стадия
разворачивает пять exact registry endpoints, импортирует закреплённые OCI
артефакты штатным seed helper, затем запускает BuildKit, image admission,
role-image-builder и runtime-controller. Apply не удаляет Jobs/PVC и не
подменяет digest: каждый существующий ресурс проходит local ownership guard,
а итоговый readback сверяет immutable admission policy, pinned Deployments,
registry/PVC, user-namespaced BuildKit и конфигурацию containerd для promoted
registry. Protected-only authority registry в trusted профиле не требуется.
Перед Kubernetes apply стадия согласует node-pull material через repo-owned
helper; если exact конфигурация изменилась, helper один раз перезапускает K3s и
bounded ждёт восстановления API. Неизменная конфигурация restart не вызывает.
Успех стадии доказывает готовность инфраструктуры supply chain, но не сам
RoleImage build/admission/promotion и не model Run.

Для локального исправления только версии toolchain в ConfigMap builder без
замены его образа служит `--stage builder-runtime`. Стадия допускает изменение
только `ROLE_IMAGE_BUILDER_EXPECTED_TOOLCHAIN_SHA256`, проверяет владельца
ресурсов и совпадение toolchain и policy SHA в render, immutable admission
policy и Deployment control-plane. Затем она перезапускает только Deployment
builder и сверяет переменную в новом Pod. Если policy SHA разошлись, сначала
нужно согласовать control-plane с живой policy через новый render и `--stage
core --workload control-plane`; ослаблять проверку admission или повторять
неудачный claim нельзя.

`--stage core` запускает восемь основных Deployments. STT подключается отдельно
через `--stage core --workload stt-tts-service` после готовности Control Plane,
secret-broker и egress-gateway; отсутствие STT не задерживает начальный UI
bootstrap. Эта команда использует тот же render, проверку ownership и rollout
timeout, не выполняет платный provider smoke. Readiness не заменяет ручную
проверку voice flow. Для отдельного
обновления допускается `--workload <имя>` из закрытого списка core; остальные
Deployments не применяются повторно. Для init установки CLI secret-broker
профиль использует exact runner digest, уже импортированный локальным
helper. Runtime execution и RoleImage по-прежнему используют свой admission
и promoted image flow.

Control Plane допускает первый bootstrap организации без provider account.
В `trusted-cluster` режим `--provider-mode deferred` не создаёт credential,
фиктивный `AUTHORIZED` account или warm session: владелец входит через SSO,
создаёт account и завершает device-code authorization в Control Center.
Только после появления настоящей credential и проверенного model catalog
reconcile публикует непустую provider policy и создаёт первую warm session.
Запуск модели до этого закрыто отклоняется. Для уже настроенной установки
можно явно передать `KODEX_LOCAL_PROVIDER_AUTH_FILE`; прежнее имя
`KODEX_DEV_PROVIDER_AUTH_FILE` оставлено для совместимости. Доступность UI
сама по себе не подтверждает login/API/project или model execution.

Air закреплён на `v1.67.4` в `components.lock.json`. Prime размещает бинарь
и receipt в versioned путях `go-tools/air-<version>`: обновление инструмента
не перезаписывает исполняемый файл уже работающих Pod. Runner проверяет
версию и SHA256 из render. Совместимость с прежним `go-tools/air` разрешена
только для старого pin `v1.63.4`, до обновления соответствующего Deployment.
Это обновление инструмента требует rollout Pod, но не сборки application
image; обычные изменения Go/Vue по-прежнему обслуживают Air/Vite.

## Последовательная сборка инструментов

Если сборка полного образа исчерпывает диск при параллельной компиляции
инструментов Go и платформенных CLI, укажите `--image-profile full --serial-tools`.
Два этапа выполняются по очереди из одного проверенного контекста. Скрипт
временно экспортирует их кэш в закрытый каталог внутри `--state-directory`
и подставляет оба дайджеста в итоговую сборку. Выберите для этого каталога
том с запасом места под кэш и готовый OCI. Очистка выполняется и при ошибке.
Это подсказка кэшу BuildKit. При промахе итоговая сборка может повторить
компиляцию. Проверки готового образа и режим `--build-only` сохраняются.
Совместное использование с `--cache-directory` запрещено.

## Повторное использование exact runner OCI

`build-local-runner.sh` принимает совместно `--cache-directory` и
`--expected-manifest sha256:<digest>` для существующего private cache другого
state. Обычный вызов без этих flags сохраняет build/cache поведение.

```bash
bash tools/dev/build-local-runner.sh \
  --source-root "$exact_build_source" --state-directory "$destination_state" \
  --context k3d-kodex --image-profile full \
  --cache-directory "$existing_private_cache" \
  --expected-manifest "$approved_manifest"
```

Source должен быть clean и соответствовать исходной immutable revision:
cache key связывает source inputs и image profile, а существующая provenance
проверяет exact revision, OCI bytes и protected runner binary. Reuse требует
реальный owned каталог mode700, regular same-UID archive без symlink/hardlink,
размером до8GiB и без special/world-write mode. Существующий mode664 допустим
только внутри этого private parent; helper не меняет его права. Отсутствующий
archive/provenance или mismatch закрыто останавливается без build и без записи
global pin. Cache и provenance не записываются. После проверки того же archive
выполняются обычный exact import и запись `destination_state/agent-runner-image`
mode0600; import failure сохраняет прежний pin. Directory/archive identity
повторно проверяются перед import и перед записью pin. Это не ENV publication,
policy/default transition, deployment или доказательство serving ELF.

Причина обновления — локально подтверждённый `close of closed channel` при
`rerun=true` в Air v1.63.4. Сверены Context7 `/air-verse/air`, upstream
release v1.67.4 и код `runner/engine.go`. Отдельно проверяются изменение,
возврат исходника и неизменный restart count после reload; краткая проверка
не заменяет отложенный длительный soak.

### Корень локального Control Center с персональным Vite

При штатном рендере с hot reload используйте основной HTTPS-адрес. Для установленной
сборки с отдельным сервисом и EndpointSlice `kodex-personal-frontend-dev` в
`k3d-kodex` можно переключить корень на персональный Vite. Сначала выполните
`npm ci` в `services/staff/control-center`. Запустите Vite с базой `/` на 5173
в Docker-сети k3d-kodex, с read-only монтированием этого каталога в
`/workspace`, отдельным временным кешем и точным разрешённым хостом.
Проверьте конфигурацию API, OAuth и TLS. Их маршруты остаются у установки.

Из корня той же рабочей копии выполните
`python3 tools/dev/local-vite-route.py ИМЯ_КОНТЕЙНЕРА ФАЙЛ_ОТКАТА`.
Для записи выберите новый путь в закрытом каталоге вне репозитория.
Скрипт сверяет mount и ответ Vite, сохраняет старые маршруты и адрес,
проверяет UID и прежнее значение при изменении каждого объекта. При потере
ответа сначала сверьте оба объекта. После повторной установки или замены
контейнера проверьте UID, адрес и источник заново. Предыдущий файл отката
не переносится на новые объекты.

Проверьте открытие старой ссылки, переход в корень с параметрами, загрузку
`/@vite/client`, `/config/runtime-config.json`, подключение realtime и
изменение CSS без смены документа. Для отката сначала верните прежний Vite
на сохранённый IP, если он ещё нужен. Повторите команду с `--restore`.
Не отключайте контейнер, пока на него указывает маршрут.

## Проверка журнала разработки

Для [журнала](../../docs/operations/self-development-dogfooding.md) нужна
локальная история Git с исходными ревизиями. Из корня репозитория выполните

```sh
node --test tools/dev/selfdev-journal-archive.test.mjs
node tools/dev/selfdev-journal-archive.mjs --verify
node tools/dev/selfdev-journal-archive.mjs --verify --previous-revision c73cab25a07861273d433d16f7a8bc01a34413af
```

Последняя команда дополнительно сверяет историю записей с версией до
восстановления по #2111. Ожидается `PREVIOUS_SNAPSHOT_PREFIX_CHECKED`.
Для последующих изменений передавайте полный SHA предыдущей ревизии.
Проверка подтверждает целостность текста. Результаты испытаний среды и
решения владельца требуют отдельных доказательств.

В `be7b38d6335d` появились изменения пояснений к контрольному списку
внутри неизменяемой части. Начиная с `13a65ebc93ae` изменилась дата
в исходных строках 1–12, а в `6f66b14eaf24` новые записи стали добавлять
перед разделителем. В `1765ec184c69` размер вырос с 130606 до 133073 байт
и превысил 128 КиБ. Проверка размера срабатывала раньше проверки
канонического текста. В `c0c4a0f406f7` изменилась версия документа,
а в `d92990ce3718` вставки появились и перед первым заголовком.

[Исходный срез](../../docs/operations/self-development-archive/8bf89ff6-part-001.txt)
из `8bf89ff6e082f94279cc54fffc04d4418a3e8e3d` совпадает с журналом в
`c73cab25a07861273d433d16f7a8bc01a34413af`. Все 239207 байт сохранены
без преобразования, включая историю и пояснения к контрольному списку.
Git blob равен `947a9b4199fd3312b00e499225b38a0685613b12`, SHA-256 равен
`a1085769c62bd8179f742b44fa8f1f800c981d6b11834cd8d997a5bc287b6beb`.
Для независимой сверки выполните

```sh
git show 8bf89ff6e082f94279cc54fffc04d4418a3e8e3d:docs/operations/self-development-dogfooding.md | cmp - docs/operations/self-development-archive/8bf89ff6-part-001.txt
```

Каноническая часть восстановлена из последнего проверенного снимка перед
шестым переносом. Отметки по 21 позиции совпали с исходным срезом. Пять частей
первого архива и шесть переносов сохранены. Поле `recovery` в
[описании переносов](../../docs/operations/self-development-archive/checkpoints-manifest.json)
связывает срез с прежним описанием и 17602 байтами записей после разделителя
в диапазоне `[318195, 335797)` полной истории. При очередном переносе
сохраняются и этот диапазон, и исходные байты среза.

Новые записи добавляйте после разделителя. До превышения 128 КиБ
используйте `--roll-plan --previous-revision <полный SHA>` для последней
сохранённой версии с несколькими записями. Команда выдаёт план с полным
текстом локально и оставляет файлы без изменений. После переноса
повторите проверку с тем же SHA. Лимит каждой архивной части равен
256 КиБ, а обычных снимков активного журнала — 128 КиБ.
