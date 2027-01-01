---
id: OPS-SSH-COMPOSE-1838
title: Операторский bootstrap SSH/Compose
type: runbook
status: approved
owner: sre
version: 1.3.1
updated: 2027-01-01
---

# Операторский bootstrap SSH/Compose (#1838)

Сквозная приёмка текущего forwardport имеет статус `NOT_READY`; shipped consumer
зарегистрирован как `READY`, но доставка и live отдельно не подтверждены. Команды описывают
проверяемый оператором путь; они не являются разрешением подключаться к target
или результатом live-приёмки. Private SSH key вводится через write-only
project secret с purpose `SSH_COMPOSE`; модель и эти public tools его не читают.

В публичном режиме `target.py --connection` принимает отдельный owned regular JSON с девятью строковыми полями:
`project_ref`, `owner`, `repository`, `address`, `user`, `host_key`,
`published_port`, `runtime_image`, `ssh_secret_ref`. `address` — один public IP,
`host_key` — полный заранее сверенный Ed25519 pin, `runtime_image` — готовый
образ по OCI digest для v1 или `APPLICATION` для v2. DNS/CIDR/root/неприкреплённый image отклоняются.

```bash
python3 tools/ssh-compose/target.py network-policy --connection connection.json
python3 tools/ssh-compose/target.py bootstrap-plan --connection connection.json \
  --owner-keys owner-public.json --authorized-key deploy-public.pub \
  --helper-sha256 <sha256> > bootstrap-plan.json
```

`owner-public.json` содержит только public trust map CP signing keys.
Отдельная owner CLI `libs/go/sshcompose/cmd/ssh-compose-owner-keygen` создаёт
новые `--private-file` и `--public-file` только в owned0700 directory; private
signing bytes предназначены исключительно CP Secret
`kodex-ssh-compose-signing`/`private-key`, а не gateway или target. На target
доставляются public trust map, public SSH authorized key, pinned helper binary
и public plan. Переносом private credentials управляет только владелец.

### Единственная локальная цель испытаний

Для отдельного тестового окружения действует [матрица #1838](../../docs/architecture/ssh-compose-1838.md#одна-локальная-цель-для-испытаний-1838).
Профиль выключен по умолчанию. Оператор предварительно подтверждает
резервирование одного статического IPv4 из RFC 1918 за выделенной VM,
отсутствие пересечений с инфраструктурой и проверенный открытый ключ
сервера. Нужна отдельная проверка изоляции на обеих сторонах маршрута.
Назначение IP подтверждается в госте до установки и при `readback` по
`ip -json address show`. Ровно одна запись должна принадлежать активному
интерфейсу кроме loopback, иметь `family=inet`, `scope=global` и быть
готовой к работе. Helper также сверяет наличие адреса на одном активном
интерфейсе при загрузке и каждом вызове. Эти проверки не доказывают
отсутствия подмены маршрута или доступности соседних адресов.

Подготовьте отдельный JSON до 4096 байт. Все значения строковые.
Восемь полей `project_ref`, `owner`, `repository`, `address`, `user`,
`host_key`, `published_port`, `runtime_image` должны точно совпасть с
подключением. Девятое поле `port` всегда имеет значение `"22"`.
`published_port` относится только к приложению. Не включайте в документ
`ssh_secret_ref` и учётные данные. Для подключения в PWA по-прежнему
используется `ssh_secret_ref` вместо `port`.

Сохраните файл в формате `target.canonical` с девятью строковыми значениями,
полями в порядке возрастания имён, без пробелов между элементами и без
перевода строки в конце. Сверьте SHA-256 байтов с одобренной оператором копией.
Используйте тот же файл и ту же сумму для обеих команд подготовки.

```bash
python3 -B tools/ssh-compose/target.py network-policy \
  --local-target local-target.json --local-target-sha256 "$LOCAL_TARGET_SHA256"
python3 -B tools/ssh-compose/target.py bootstrap-plan \
  --local-target local-target.json --local-target-sha256 "$LOCAL_TARGET_SHA256" \
  --owner-keys owner-public.json --authorized-key deploy-public.pub \
  --helper-sha256 "$HELPER_SHA256" > bootstrap-plan.json
```

К штатному `tools/release/render-web-only.sh` для чистого закреплённого
исходного дерева добавьте однократно
`--ssh-compose-local-target local-target.json --ssh-compose-local-target-sha256 "$LOCAL_TARGET_SHA256"`.
Публичные подключения сохраняют прежние параметры. Защитные проверки
RPC обязательны, режим `trusted-cluster` для локального допуска исключён.
Проекция для служб и `localTargetSHA256` в плане helper используют тот же
SHA-256. Другой формат запрещён даже при совпадении его собственной суммы.
Имя неизменяемого ConfigMap содержит первые 24 знака дайджеста, проверяется
весь дайджест.

На итоговом рендере повторите офлайн-проверку. Убедитесь, что единственная
новая цель для integration-worker ограничена `/32` и TCP 22, проекция
есть только у CP и двух шлюзов. Выдача ключа остаётся у Secret Broker
по действующей аренде. Новый IP или ключ требует остановки старых выдач,
проверки неизвестных исходов, снятия прежнего правила и отдельного плана.
Квалификация и подключение #2156 не участвуют.

```bash
set -o pipefail
yq -o=json -I=0 '.' "$RENDERED" | python3 -B tools/ssh-compose/local_profile.py \
  --check --target local-target.json --sha256 "$LOCAL_TARGET_SHA256"
```

Для регрессии используйте `python3 -B -m unittest discover -s tools/ssh-compose -p test_target.py`,
`python3 -B scripts/tests/ssh-compose-render-test.py` на чистой ревизии и
`KODEX_TEST_POSTGRES_STORAGE=ram KODEX_CONTROL_PLANE_TEST_GO_PARALLELISM=1 bash scripts/tests/control-plane-postgres-test.sh '^TestSSHComposeLocalWorkflowComponent$'`.
Тесты применяют синтетические данные и не заменяют проверку владельцем
на выделенной машине.

### Пара ключей владельца в мастере

На личном узле с доверенной поставкой, Python с Tk и Go по версии модуля
откройте `./install.sh --desktop` → «Вход и сеть» → «Ключи установки».
Выберите свой каталог `0700` и нажмите «Создать пару SSH Compose».
Контекст Kubernetes для этой операции не требуется. Сверьте каталог и имена
`owner-private.key`, `owner-public.json` перед подтверждением. Мастер запускает
штатный генератор без загрузки модулей из сети, проверяет права и совпадение
открытой части в новых файлах. Окно показывает отпечаток открытого ключа.
Доступ к узлу или к Control Plane при этом не меняется.

Если окно закрылось во время записи, откройте тот же каталог и выберите
«Проверить пару». Сверка открытой части не доказывает успешного подписания.
Оба файла должны принадлежать оператору. При частичной записи или несовпадении
сохраните каталог для разбора, не распространяйте непроверенную пару и
используйте для следующей генерации другой личный каталог. Закрытый файл
не передают в Control Center, на целевой узел или в журналы.

### Проверка цели и отзыв в мастере

В `./install.sh --desktop` откройте «Вход и сеть → Узел SSH Compose».
Выберите личный каталог с режимом 0700. «Сохранить сетевое правило»
формирует файл для разрешённого адреса, применение политики остаётся
за администратором кластера. В «Подготовить план узла» укажите описание
подключения, два файла открытых ключей и независимо сверенный SHA-256
программы. Проверьте адрес, пользователя, порт и отпечаток плана перед
записью. Отмена подтверждения сохраняет все прежние файлы.

Установку и отзыв запускает локальный оператор с правами root на самом
выделенном узле. Используйте доверенную копию мастера и тот же план
с его согласованным SHA-256. «Установить SSH Compose» требует файла
проверенной программы. До «Отозвать доступ и остановить службы» мастер
сверяет ключ хоста, UID, журнал и единственную строку разрешённого ключа.
Отзыв сохраняет журнал и рабочие данные. При потере ответа выберите
прежнюю операцию и «Сверить результат». Для отзыва проверяются пустой
файл ключа, остановка службы и отключение автозапуска. При неполном
состоянии исключите повторы и проверьте журнал на узле.

### Подготовка узла

Оператор заранее устанавливает проверенные пакеты Docker/rootless extras,
Compose plugin, uidmap, slirp4netns и поддерживаемую cgroupv2 конфигурацию на
Ubuntu22.04/24.04/26.04. На Ubuntu24 и новее требуется загруженный штатный AppArmor
профиль rootlesskit: в проверенной Ubuntu26.04 он принадлежит пакету `apparmor`,
а не `docker-ce-rootless-extras`. Глобальный sysctl не ослабляется. Rootful Docker socket должен быть
выключен. Автоматической загрузки пакетов и `curl|sh` в bootstrap нет.

На самом выделенном target root выполняет `bootstrap.py` с неизменным
`--plan` и `--expected-digest` плана. Для `preflight` и `apply` дополнительно
нужен `--helper` с уже проверенными бинарными bytes. Команды никогда сами не
подключаются по SSH. `preflight` сверяет host key, локальный exact IP, Ubuntu,
пакеты/cgroup и hash helper. `apply` до первого изменения сохраняет PENDING,
создаёт отдельного пользователя, forced-command authorized key, root-owned
helper/config, rootless Docker, user slice bounds и boot unit.

После любого сбоя сначала выполняется `readback` того же plan digest.
Повторять `apply` при наличии marker нельзя. Неопределённый PENDING не является
успехом: оператор сначала сверяет account/home/uid и точные созданные пути.
`rollback` отзывает только собственный SSH authorized key, останавливает
выделенный user manager и отключает linger; source/state/journal сохраняются.
Частичный bootstrap до записи uid требует ручной операторской сверки, без
автоматического усыновления существующего пользователя.

Compose публикует приложение только на loopback `published_port`; настройка
публичного HTTP80 через проверенный proxy — отдельная операторская проверка
целевого окружения. Bootstrap не меняет firewall, SSH daemon, чужие проекты
либо глобальную сеть. Перед live необходимо проверить apply/readback/rollback,
reboot только committed container, отказ UNKNOWN resume и ресурсные bounds
на реальном Ubuntu1CPU1GB без swap. Сейчас эти проверки `NOT RUN`.

Безопасные локальные проверки без target, credentials и subprocess effects:

```bash
cd tools/ssh-compose
python3 -m unittest -v test_target.py
```

Проверенные внешние документы: Docker [rootless](https://docs.docker.com/engine/security/rootless/),
[troubleshoot](https://docs.docker.com/engine/security/rootless/troubleshoot/),
[Ubuntu](https://docs.docker.com/engine/install/ubuntu/).
Context7 был недоступен из-за отклонённой авторизации; используются официальные
источники. Команды установки и root credentials модельному SRE не передаются.

Уточнение29.10.2026: фактический выделенный target работает на Ubuntu26.04.
Context7 `/docker/docs` подтвердил поддержку26.04LTS официальным Docker Engine
и поставку AppArmor-профиля rootlesskit в deb-пакете `docker-ce-rootless-extras`.
Bootstrap допускает эту LTS, сохраняя прежние проверки host key/IP, root-owned
пакетов, cgroup, helper digest и отсутствия rootful socket. Другие новые версии
не допускаются автоматически. Набор `test_target.py` содержит шесть проверок,
включая отказ26.04 при чужом host key/доступном для записи пакете и ранний отказ
неподдержанной26.10. Это проверки preflight без SSH и внешних изменений;
Реальные package/bootstrap/readback квалифицируются отдельно от этих unit-проверок.

Живой операторский checkpoint29.10.2026 на чистом030f6316: публичные пакеты
Docker29.9.2/rootless extras и Compose5.6.1 установлены из официального
`resolute` repository с проверенным Docker signing fingerprint; без upgrade
прочих пакетов. `bootstrap.py preflight/apply/readback` вернули PASS на
выделенной Ubuntu26.04. Подтверждены отдельный non-root account, forced-command,
rootless/systemd/cgroupv2, slice640MiB/90%CPU/256tasks и отсутствие rootful socket.
Профиль AppArmor принадлежит штатному `apparmor` и загружен, глобальное
ограничение user namespaces сохранено. Это подготовка инфраструктуры, не
приёмка SSH-вызова сотрудника, deploy/health, rollback или reboot. Эти эффекты
ещё `NOT RUN`; приложение хост-агент не реализовывал и не развёртывал.

### Отдельная проекция ключа подписи CP

Опциональный repo-owned component
`deploy/k8s/components/control-plane-ssh-compose-signing` добавляется в разрешённый
overlay после создания `kodex-ssh-compose-signing` с единственным ключом
`private-key`: ровно64 бинарных bytes результата owner keygen. Значение не
попадает в Git, ConfigMap, диагностический архив или модель. Mount read-only,
mode0440, доступен только основному контейнеру CP с прежним fsGroup контура;
gateway, runtime, scanner и target не получают signing private key. На target
доставляется только public trust map. Компонент не создаёт Secret и не расширяет
RBAC/egress. Без него SSH deploy закрыто недоступен; наличие записи adapter READY
само по себе не доказывает доступность подписи.

UID основного контейнера и fsGroup Pod проверяются раздельно: в базе fsGroup10001,
а в обследованном staging overlay fsGroup1001 при UID10001 основного контейнера.
Компонент не меняет ни одну из этих identity; оператор сверяет сохранённый
securityContext, а не требует от живого overlay значений базы.

Перед адресным включением оператор сверяет cluster/namespace UID, сохраняет
приватный снимок exact Deployment и отсутствие прежней настройки, проверяет
64-byte Secret и итоговый render. При подключении к уже работающему staging
применяется только этот patch с проверкой resourceVersion; полный render
остальных ресурсов не применяется. После rollout сверяются обе ready реплики,
exact image/source SHA, env path и единственный read-only mount. Возврат убирает
только добавленные env/mount/volume при совпадении исходного UID и ожидаемого
значения, затем проверяет rollout. Ключ сохраняется в приватном custody для
разбора неопределённого исхода; это не процедура ротации или отзыва remote trust.

| Переход | Авторитетный вход и эффект | Проверка/отказ |
| --- | --- | --- |
| Подготовка | Оператор, разрешённый staging, точные UID и новый keygen output; приложение ключ не генерирует | Несовпадение UID, существующая настройка либо неверная длина закрывает apply |
| Включение | Exact Secret→read-only CP mount; deployment patch после приватного INTENT | Неизвестный результат сначала читается; повторное создание ключа или blind apply запрещены |
| Рабочий вызов | CP выдаёт подписанный exact SSH lease, worker видит только свой invocation и SSH credential | Нет signer/secret/grant/merge proof — отказ; runtime не получает private signing bytes |
| Возврат | Оператор снимает только собственную проекцию; данные target и journal сохраняются | Старый lease не получает новых полномочий; UNKNOWN remote outcome требует status, не повторного deploy |

Для прежнего private Go+SQLite профиля delivery остаётся **BLOCKED**.
Обязательный root path — `kodex-deploy.json`, schema —
`contracts/integrations/v1/ssh-compose-release.schema.json`. Source bundle не
является Go build artifact. Нужны проверенные off-host build/provenance exact
merged SHA→OCI digest и private pull credential custody; сейчас эти входы не
материализованы. Public base image допустим как base, публичная публикация
образа private проекта не разрешена. OwnerPAT/TEST_REPO_GITHUB_PAT не переносятся
на target. GitHub Actions declarations без grants и реального CI receipt не
считаются поставкой. Неподготовленный private pull закрыто завершается ошибкой.

Для текущего forwardport Context7 app connector проверил
`/websites/pkg_go_dev_golang_org_x_crypto_ssh`: FixedHostKey/HostKeyCallback,
ограничение ClientConfig.Timeout установлением TCP и обязательное закрытие
соединения при cancel. Это уточняет прежний исторический отказ прямого
Context7 route, не изменяя ключи и доверенную границу. SSH protocol tests
используют isolated loopback transport и synthetic ключи; ни bootstrap, ни
внешний SSH-подключение эти тесты не выполняют.

## Сборщик для профиля APPLICATION

Для #1942 используется отдельный образ инструментов. Профиль для
Linux amd64 закрепляет Go 1.26.12 и `modernc.org/sqlite v1.54.0`.
Модули и их контрольные суммы записаны в
[modules.mod](application-builder/modules.mod) и
[modules.sum](application-builder/modules.sum). Включено ровно восемь
модулей. Для приложения используйте собственный путь модуля, тот же набор
версий и соответствующие суммы. В корне нужны основной пакет Go и
`kodex-deploy.json` с полями `containerPort` и `healthPath`. Сервис слушает
порт из `PORT` и использует каталог `/state` для SQLite. Проверенный путь
файла — `/state/application.db`. Сборка выполняется без CGO.

### Подготовка

Входом служат доверенная ревизия этого репозитория и заранее заполненный
локальный кеш Go. Подготовка не читает прикладной репозиторий и не обращается
в сеть. Нужны Linux, Python 3.11 или новее и доступ к указанному локальному
кешу. Каталог `$out` должен быть новым приватным каталогом оператора с
режимом 0700. Из корня репозитория выполните

```sh
umask 077
python3 -B tools/ssh-compose/prepare_builder.py \
  --gomodcache "$(go env GOMODCACHE)" --output "$out/context.tar"
```

Контекст содержит только Dockerfile, три файла контрольного приложения
и перечисленные в [modules.sha256](application-builder/modules.sha256)
файлы публичных модулей. Отсутствие хотя бы одного, подмена содержимого
или ссылка вместо файла прерывают подготовку. Проверить готовый архив
можно командой `sha256sum "$out/context.tar"`. Повтор в новый файл на
той же ревизии и с тем же кешем должен дать ту же сумму. Совпадение
контекста ещё не подтверждает происхождение итогового образа.

### Автономная сборка и проверка

На доверенном BuildKit нужен заранее полученный базовый образ Go с точным
дайджестом из Dockerfile. Доступ сборочного узла во внешнюю сеть должен
быть закрыт на время проверки. Флаг `--network=none` относится к шагам
`RUN`, разрешение имени базового образа контролируется отдельно. Перед
началом убедитесь, что путь результата свободен. Пример для локального
Buildx с уже подготовленным сборщиком

```sh
docker buildx build --builder kodex-local-dev --platform linux/amd64 \
  --network=none --provenance=false --sbom=false \
  --build-arg SOURCE_DATE_EPOCH=0 \
  --output "type=oci,dest=$out/application-builder.tar,rewrite-timestamp=true" \
  - < "$out/context.tar"
```

Шаг проверки читает модули только из локального каталога, собирает
статическую программу и выполняет запрос SQLite в памяти. В готовый образ
переходит только кеш модулей. Для самого приложения рецепт закреплён в
`libs/go/sshcompose`, применяется `GOPROXY=off` и изолированная сеть.
Перед публикацией оператор отдельно проверяет состав, происхождение,
SBOM, уязвимости и подпись образа инструментов. Встроенные аттестации
в локальном OCI отключены для получения единственного манифеста платформы.
Это не отменяет проверок оператора и обязательного допуска самого приложения.

После разрешённой публикации в `kodex/application-builder` сверяют манифест
linux/amd64 через реестр, записывают точную ссылку по дайджесту в политику
и проверяют доступ от имени BuildKit. Команды выше не публикуют образ,
не изменяют политику и не выдают сотруднику полномочия. Полный порядок
установки описан в [протоколе #1942](../../docs/acceptance/beta4-application-release.md).

Отдельное подключение SSH Compose для такого выпуска задаёт
`runtime_image=APPLICATION`. Ограничение [контракта #1838](../../docs/architecture/ssh-compose-1838.md)
на публичный IP и точный TCP 22 сохраняется. Квалификация частного адреса
для управляемого SSH #2156 не даёт разрешения на выкладку через SSH Compose.
