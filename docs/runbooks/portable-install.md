---
id: RUN-DEPLOY-1979
title: Опциональный профиль внешней инфраструктуры
type: runbook
status: approved
owner: sre
version: 1.8.11
updated: 2026-12-23
---

# Опциональный профиль внешней инфраструктуры

## Настольный мастер до запуска Control Center

На машине оператора с графическим сеансом, Python с Tk и зависимостями
переносимого установщика откройте `./install.sh --desktop`. Интерфейс работает
локально от текущей учётной записи, не открывает сетевой порт. Для доступа к
кластеру нужен kubeconfig оператора. Не передавайте ключи в аргументах.

1. Выберите свой рабочий каталог с правами 0700. Для новой установки укажите
   либо готовый installation.json, либо контекст, kubeconfig (0600), render и
   его SHA-256 из ведомости. Во втором случае заполните «Вход и сеть».
   Для переноса укажите portable-profile.json и локальные параметры цели.
2. Рассчитайте план. Сверьте ревизию, хеш и миграции. Нажмите «Проверить
   установку». При повторном открытии мастер читает сохранённые квитанции.
   Для другого профиля нужен отдельный каталог. Перед изменениями мастер
   повторно проверяет применимость плана.
3. Проверьте UID кластера. При необходимости выберите класс хранения и
   подтвердите пробу записи. Завершение очистки после сбоя само по себе
   не доказывает доступность записи. Установку подтвердите отдельно.
4. После потери связи откройте тот же каталог и installation.json.
   Сверьте состояние. Если установка прервана после начальных задач,
   сначала проверьте продолжение и затем подтвердите его. Не удаляйте
   preimage или журнал незавершённой пробы. Если часть служб уже запущена,
   используйте [продолжение запуска служб](#продолжение-запуска-служб-в-мастере).
5. Для переноса выберите «Сохранить профиль». Файл portable-profile.json
   сохраняется в каталоге состояния. Секреты остаются на исходной машине.

### Резервное копирование в Control Center

В локальном профиле `k3d-kodex` оператор установки один раз подключает
приватное хранилище. Нужны схема с заявками на копию (начиная с `20261222000300`), политика RPC начиная с 128, версии
Control Plane и шлюза с `RequestInstallationBackup`. На компьютере оператора
нужны чистая копия выпуска, пользовательский сеанс systemd и зависимости
из следующего раздела. Запускайте мастер из сеанса с доступной командой
`node`. При подключении он проверяет Node.js и передаёт службе абсолютный
путь. Если удалили эту версию Node.js, отключите службу после окончания
работы и подключите её из сеанса с новой версией.
В мастере задайте контекст, kubeconfig и рабочий
каталог. На вкладке «Копия базы» выберите «Подключить к Control Center».
После первого цикла нажмите «Проверить подключение». Окно можно закрыть.

Владелец установки открывает «Администрирование» → «Режим обслуживания» →
«Резервная копия базы». Останавливать запуски не требуется. По умолчанию
включена проба восстановления. Снимите флажок для создания архива со сверкой
без пробы. Перед подтверждением сверьте отпечаток источника и назначения.
После перезагрузки страницы заново читается состояние задания. Кнопка
«Проверить состояние» перечитывает его без повторной отправки заявки.
Администратор проекта и обычный пользователь доступа к копиям не получают.

Долгая проба может длиться дольше двухминутной отметки доступности.
Перед подтверждением результата исполнитель повторно проверяет назначение.
При успехе отметка обновляется одновременно с квитанцией. Потеря связи
или смена подключения на этом шаге требует сверки сохранённой квитанции.
Не создавайте ещё одну копию для проверки статуса предыдущей.

Для повторной проверки последнего подтверждённого архива нажмите
«Проверить сохранённую копию». Кнопка появляется при доступном исполнителе
с поддержкой повторной проверки после миграции 20261222000500. Сверьте
размер и весь SHA-256 в подтверждении. Нажмите Escape для отмены или
подтвердите пробу. Исполнитель проверит исходную квитанцию и восстановит
архив в отдельной временной базе без сети. Применимые миграции пройдут
там же. Исходный архив и рабочая база сохранятся. Новая выгрузка не нужна.

Дождитесь надписи «Проверка сохранённой копии» и статуса «Готово».
У каждой пробы своя квитанция. Во время сверки потерянного ответа
дождитесь результата. После ошибки устраните причину и заново подтвердите
операцию. При смене источника проверьте каталог и квитанцию на компьютере
установки. Веб-панель не позволяет указывать произвольный путь к файлу.
Для другой, более ранней копии используйте локальный мастер.

Исполнитель проверяет назначение владельца на каждом шаге. Предложение и
непринятая исполнителем заявка действуют две минуты, начатая операция
ограничена 40 минутами. При потере подтверждения после создания исполнитель
сверяет имеющийся архив. Состояние «Требуется сверка» исключает новый запуск.
Если за 40 минут проверка не завершилась, служба после освобождения
блокировок пометит сверку как неудачную. Срок определяет сервер базы.
Возможный архив и журнал сохраняются. Новая копия создаётся только после
отдельного подтверждения в Control Center. Если исполнитель отключён,
подключите его к тому же каталогу. Дождитесь следующей сверки.
Проверьте квитанцию в `control-plane-backups/backup-*/cp-pre-migration-*`
на компьютере оператора и сравните SHA-256. После выхода из сеанса
проверьте службу и при необходимости подключите прежний приватный каталог
с прежними реквизитами. Смена цели требует отдельной сверки. Отключайте
службу только после завершения задания. Отключение не удаляет копии.
Архив и реквизиты подключения через браузер не передаются.

### Копия базы перед локальной миграцией

Для локальной установки `k3d-kodex` укажите на первой вкладке контекст,
kubeconfig и приватный каталог с запасом не менее 4 ГиБ. На вкладке
«Копия базы» нажмите «Проверить источник». Сверьте кластер, экземпляр
PostgreSQL и каталог. Кнопка «Сохранить копию» требует подтверждения и
запускает тот же `control-plane-pre-migration-backup.mjs`, что и консоль.
Требуются права чтения объектов и запуска команды в Pod PostgreSQL.
Для проверки оглавления нужен совместимый `pg_restore`.

Каждый запуск создаёт отдельную папку `cp-pre-migration-*` с приватными
`control-plane.dump` и `receipt.json`. Архив содержит данные базы
`control_plane`. Не публикуйте его, ограничьте срок хранения по правилам
установки. После перерыва нажмите «Сверить копию» и выберите квитанцию
в том же рабочем каталоге. При отсутствии квитанции или расхождении хеша
копия не подтверждена. Сверка файла и проверка оглавления не подтверждают
восстановление. Для пробы после создания или сверки нажмите «Пробное восстановление».
Подтверждайте только копию из доверенного источника. Хеш подтверждает
совпадение байтов с квитанцией, но содержимое архива может включать SQL.

Мастер использует локальный Docker через Unix-сокет. Заранее загрузите
образ PostgreSQL 18.3 с дайджестом из `portable_rehearsal.IMAGE`. Нужны
5 ГиБ доступной памяти. Для временных данных выделяется до 4 ГиБ в tmpfs.
Контейнер работает без сети, подключений каталогов хоста и журнала Docker.
После завершения он удаляется. При потере окна внутренний таймер завершит
его через 14 минут. Повторите сверку и пробу с той же копией.

Проверяются история Goose, версия сервера, схема и права последовательности.
Для версии `20261218000200` последовательно применяются защита личных чатов
`20261222000100`, решения по маршрутам `20261222000200`, заявки на копию
`20261222000300` и уточнение отбора файлов навыков `20261222000400`.
Для более поздней копии выполняются только недостающие переходы. После каждого шага сверяются
каталог и количество запусков, артефактов и заявок. Для новейшей версии
проверяется только восстановление. Другие
версии отклоняются. Эталоны пробы получают на чистых миграциях с правами
резервного копирования после цикла pg_dump и pg_restore той же версии.
PostgreSQL при повторном разборе выражений CHECK меняет группировку скобок.
Поэтому эталоны пробы применяются только к временной базе. Рабочая
установка продолжает требовать исходные контрольные суммы. Проба не
заменяет проверку других БД, объектного хранилища и восстановления сервиса.

### Политика RPC при переходе на 127, 128 или 129

Вкладка «Политика RPC» предназначена для оператора установки. Потребуются
права чтения целевых объектов, запуска заданий проверки и ротации, изменения
реестра и переключения Deployment и Service. Выполняйте операцию из чистой
копии выпуска на доверенной машине. На вкладке «Установка» задайте новый
каталог с правами 0700, контекст и kubeconfig. Мастер сам сверяет идентичность
установки и шести объектов. До конца операции сохраняйте каталог, исходники,
подключение и права. Установка должна иметь совместимые образы и схему.
Сначала проверьте резервную копию и отсутствие активных заданий.
На установке с политикой 127 копию перед первым переходом на 128 делайте
на вкладке «Копия базы» локального мастера. Для команды копирования из
веб-приложения уже нужна политика 128. После обновления архивы создаются
из Control Center без смены политики.

Для подготовки служб из Control Center сначала установите миграцию
`20261222000600` и совместимые образы. Для перехода с 128 выберите
«128 → 129 · Готовность служб» (`INSTALLATION_AVAILABILITY_128_129`).
Квитанции сохраняются в отдельном каталоге `rpc-129`. При использовании
отдельного канала сначала обновите профиль канала до v3 при выключенном
обслуживании. Не переносите квитанции предыдущего перехода.

До изоляции откройте «Администрирование» в Control Center. Разверните
«Готовность к обновлению», дождитесь готовности всех пяти служб. Включите
обслуживание и повторно проверьте число активных и ожидающих заданий.
Если подключён отдельный сервис обслуживания, дождитесь сообщения
«Связь подтверждена». При потере связи с основным API этот сервис позволяет
проверять доступность независимого пути. Он не подтверждает завершение ротации.
После возврата трафика дождитесь успешного чтения состояния через основной
API и проверьте готовность служб перед выключением обслуживания.

Выберите [профиль перехода](../operations/model-offers-2512.md#обновление-полномочий-установки-для-решений-по-маршрутам).
Для каждого шага нажимайте «Подготовить шаг», сверяйте цель и план, затем
«Выполнить шаг» и «Сверить результат». При ожидании повторяйте сверку.
Планирование возврата трафика включает новое задание чтения статуса и
потребует отдельного подтверждения.

1. Проверьте состояние ротации. Предыдущая операция должна быть завершена.
2. Предупредите пользователей. Остановите клиентский API и дождитесь завершения реплик.
3. Изолируйте трафик API. С этого шага и до его возврата Service не обслуживает клиентские запросы.
4. Опубликуйте каталог и начните ротацию. Дождитесь создания задания.
5. Запустите API в изоляции для подтверждения получения ключей. Дождитесь готовности реплик.
6. Назначьте проекцию Control Plane. Сверьте результат и дождитесь готовности реплик.
7. Верните трафик после завершения ротации. Для плана и применения мастер
   запрашивает два разных свежих подтверждения. При отсутствии финального
   подтверждения изоляция сохраняется. Проверьте вход и обновление списка
   заявок в Control Center.

После перерыва выберите ту же установку и шаг. Сверьте результат по
журналу выбранной ревизии, например в `rpc-129` для перехода с 128 на 129. При потере подтверждения продолжайте только по
сохранённому плану. Для API перед повтором проверяется фактическое состояние,
для ротации и смены проекции используется штатное возобновление. Не удаляйте
план после начала операции. Отклонение плана до первого изменения позволяет
начать подготовку в отдельном каталоге. При смене установки или исходников
мастер отклонит продолжение. Операции со старым профилем нельзя переносить
в новый каталог для обхода сверки.

### Проверка перед поэтапным выпуском

На установке с подключённым исполнителем откройте в Control Center
«Администрирование → Режим обслуживания → Готовность к обновлению».
Владелец увидит интервалы и перечень предлагаемых изменений. Нажмите
«Применить план готовности» и сверьте названия служб, старые и новые
значения перед подтверждением. При обновлении страницы откройте эту же
панель. Дождитесь статуса «Настройки готовности подтверждены». Если связь
прервалась, проверьте состояние каждой службы и дождитесь нового предложения
перед повтором. Уже подтверждённые изменения сохраняются.

Для первого подключения на Linux с пользовательским systemd и контекстом
`k3d-kodex` в мастере выберите приватный каталог состояния и kubeconfig.
На вкладке «Доступность» нажмите «Подключить к Control Center». Это отдельное
подключение от резервных копий. Состояние проверяется кнопкой «Проверить
подключение». Кнопка «Отключить» останавливает исполнитель и оставляет
журнал в `control-plane-readiness`. Предложение действует две минуты с
последнего продления. До начала работы отведены две минуты, после начала
на весь план отведено десять минут. Подключение не меняет службы без заявки.
Когда подходящих изменений нет, кнопка подтверждения отсутствует.

Для выполнения в самом мастере на первой вкладке выберите свой каталог состояния,
контекст и kubeconfig. На вкладке «Доступность» нажмите «Проверить службы».
Сверьте контекст, UID установки, количество готовых реплик и предложенное
время ожидания. Проверка охватывает Control API Gateway, Control Plane,
Secret Broker, Egress Gateway и Control Center. Изменение требует права
`patch` для затронутых Deployment. Оператору с правом чтения доступна
проверка без изменений.

Кнопка «Применить изменения» поднимает только `minReadySeconds` до десяти
секунд у служб с меньшим значением. До подтверждения можно отменить действие.
Проверка отклонит незавершённое обновление, вывод реплик до замены или
отсутствие резерва для новой реплики. При частичном отказе снова нажмите
«Проверить службы». Сопоставьте показания с `availability-*.json`
в рабочем каталоге. В файле сохранены отпечатки исходного и ожидаемого
состояния, намерение и подтверждённые шаги. Для оставшихся служб потребуется
новое подтверждение. После успешной сверки повторное применение недоступно.
Для публикации одобренных заявок используйте вкладку «Маршруты» по
[инструкции оператора](../operations/model-offers-2512.md#автоматическая-публикация-из-control-center).


## Compiler stages вспомогательных образов

Release preflight проверяет закреплённую Go toolchain во всех `Dockerfile` и
`*.Dockerfile` под `services/` и `infra/`. В покрытие входит
`infra/admission-tools/Dockerfile`: canonical builder собирает этот helper до
основного списка компонентов. Его compiler должен соответствовать Go floor
модулей; `GOTOOLCHAIN=local` и проверка фактической версии сохраняются.
Проверка: `scripts/tests/go-toolchain-contract-test.sh`; synthetic regression
проверяет также отклонение устаревшего helper compiler до запуска Docker.

Для замены images при прежних schema heads предусмотрен отдельный opt-in
`kodex.bootstrap-upgrade/v2` с `SAME_SCHEMA_IMAGES`. Он сохраняет все пять
bootstrap effects и требует прежний receipt вместе со свежим native catalog
proof. Порядок и границы: [обновление без миграции](../operations/image-only-upgrade-2067.md).

## Обновление принадлежащего установщику ClusterIP Service

Существующий ClusterIP Service обновляется через JSON Patch с UID/resourceVersion
preconditions и прежним approved inventory fence. Это позволяет менять selector
после Update без SSA conflict и без `--force-conflicts` или пересоздания Service.
Выделенные `clusterIP`, `clusterIPs`, `ipFamilies` и `ipFamilyPolicy` сохраняются;
явно заданное отличающееся значение отклоняется. Отсутствующий desired field не
снимает сохранённую сетевую идентичность. Headless и существующий dual-stack
обрабатываются тем же способом, без изменения состава IP families.

Preflight использует тот же CAS с server dry-run. Чужой owner reference, другой
UID, изменение spec после inventory либо гонка RV отклоняют запись. При неизвестном
ACK сначала нужен readback; старый CAS не повторяется. Создание Service и прежние
SSA-пути NodePort, LoadBalancer и ExternalName сохраняются. Изменение не расширяет
RBAC, сетевые ACL, TLS или image admission. Контракт: #2064.

Официальные источники, проверенные через Context7:
[управление полями SSA](https://kubernetes.io/docs/reference/using-api/server-side-apply/),
[Service v1 API](https://kubernetes.io/docs/reference/kubernetes-api/core/service-v1/).

## Promoted registry для BuildKit

Trusted base и readiness могут использовать promoted pull endpoint. Его отдельная
таблица в `kodex-buildkit-config/buildkitd.toml` использует существующие `pull-ca.pem`
и `base-registry-client.crt/key`; проверка TLS и прежний узкий registry ACL сохраняются.
SHA конфигурации закрепляется в Pod template BuildKit: обновление TOML требует
нового daemon Pod, одного изменения смонтированного файла недостаточно.
Формат проверен по [BuildKit v0.35.1](https://github.com/moby/buildkit/blob/v0.35.1/docs/buildkitd.toml.md).

Для замены версии BuildKit используйте `runner-policy-transition.mjs`. При
`prepare` передайте `--buildkit-image` и
`--role-image-builder-image` с точными дайджестами. Первый указывает на
официальный образ демона, второй на опубликованный образ приложения с
совместимым `buildctl`. Если базовый образ сотрудника остаётся прежним,
передайте его действующий дайджест в `--runner-digest`. Фаза
`role-image-builder` сначала обновляет демон и проверяет его готовность,
затем обновляет клиент. Возобновление проверяет обе готовые спецификации.
После прерывания повторно снимите фактическое состояние той же поставки и
постройте план незавершённой фазы.

Fresh material содержит source/promoted aliases отдельно для node pull и BuildKit
base reader. Каждая identity сохраняет собственный credential. Для существующего
material directory явный `reconcile-pull-docker-config.sh --include-buildkit-base`
обновляет только зарегистрированные файлы этих двух identities. До записи
проверяется весь набор файлов; после сбоя нужно сверить их digest и завершить
идемпотентное согласование, затем штатно материализовать projections и перечитать
их у consumers. Ручная подмена Kubernetes Secret либо общий node credential
вместо BuildKit credential не допускаются. Без флага прежний pull-only режим
сохраняется. Успех render/согласования не заменяет настоящие build/push/admission.

Issue #1979 — общая зависимость #1791. Квалификация полного immutable release,
RoleImage и фактической новой установки принадлежит #1977. Этот профиль задаёт
входы установки, а не подтверждает приёмку конкретного IdP или proxy.

## Выбор режима

Без `--deployment-profile` прежний установщик и render сохраняют своё поведение.
`install.sh --components all` по-прежнему выбирает bundled установку.
Новый локальный путь выбирается явно: `install.sh --portable-release`.
Он устанавливает приложение в подготовленный Kubernetes и не создаёт GitHub
Variables/Secrets, Actions runner, внешнего IdP или настройки общего proxy.
Инфраструктурные prerequisites подготавливаются отдельным repo-owned кодом.

| identity.mode | public_tls.mode | Результат |
|---|---|---|
| bundled | managed | Прежние OIDC workload selectors и собственный публичный TLS |
| external | managed | Внешний IdP и собственный публичный TLS приложения |
| bundled | external | Существующий bundled IdP, внешний HTTPS proxy для приложения |
| external | external | Внешние IdP и HTTPS proxy, ingress backend на HTTP/80 |

Примеры находятся в `examples/deployment-profiles/`. Они используют
зарезервированные домены и тестовые IP и не предназначены для live apply.
Профиль не содержит credentials, CA private keys или client secret. Разрешён
публичный клиент с Authorization Code и PKCE S256. Bundled bootstrap выполняется
прежней identity-стадией; external render и локальный delivery path её не вызывают.
Режима анонимного доступа к защищённому API нет.

## Источник настроек и контракт IdP

Несекретный профиль принадлежит Git конкретной установки. Внешний issuer может
иметь произвольный path. Discovery и JWKS должны совпадать с явными параметрами,
а auth/token/logout endpoints — использовать тот же HTTPS authority. Разрешён
TCP/443; другие порты, redirects и пересылка credentials на другой host закрыты.
CA материализуется прежним механизмом `kodex-oidc-ca`; preflight получает файл
той же доверенной CA. Системное доверие вместо выбранной CA не используется.
TLS1.3 соответствует текущему verifier; несовместимый IdP — блокер, не downgrade.

Для внешнего OIDC JWKS содержит до 16 ключей с уникальными непустыми `kid`.
Нужен хотя бы один открытый RSA-ключ с явными `alg: RS256` и `use: sig`.
При `OIDC_SIGNING_KEYS_REQUIRED` проверьте значения `kid`, модуль и экспоненту
RSA, в том числе у ключей, оставленных для ротации. Проверка подписи токена,
срока сертификатов ключей и входа выполняется на рабочем пути отдельно.

По умолчанию (`claims`) поддержка внешнего IdP сохраняет прежний прикладной контракт токенов: RS256,
точные issuer/audience, sub, sid, organization_id, положительный session_revision,
jti, auth_time и существующие правила expiry/refresh. Наличие discovery не
доказывает совместимость claims. Для ID token сохраняются audience клиента,
nonce и совпадение identity/session claims с access token. Проверить настройки
client/claims нужно до живого входа. Этот профиль сам не меняет общий realm.

Первоначальный owner назначается существующей явной trusted mapping: специальная
scope `kodex.owner` вместе с ролью `kodex-owner` в проверенных claims. Никто не
становится owner по порядку входа. Группы сами по себе не выдают полномочий;
прикладные bindings принадлежат control-plane. Несовместимые claims либо
отсутствие owner mapping должны быть устранены отдельным согласованным изменением.

### Прикладная authority на стороне платформы

Опциональный `--oidc-authority-profile <json>` у `render-web-only.sh` выбирает
независимый от bundled/external топологии контракт. Отсутствие flag сохраняет
`claims`; неизвестный или пустой явно выбранный profile закрыто отклоняется.
Проверяются exact source checkout, schema heads и release lock. Полученный render
передаётся штатному `install.sh --portable-release` по точному digest.

Пример несекретного Git-owned profile:

```json
{
  "schema": "kodex.oidc-authority-profile/v1",
  "managed_by": "git",
  "mode": "platform-managed",
  "policy": {
    "schema": "kodex.oidc-identity-policy/v1",
    "revision": 1,
    "issuer": "https://identity.example.invalid/realm/synthetic",
    "bootstrap_subjects": ["20000000-0000-5000-8000-000000000001"],
    "session_lifetime_seconds": 3600
  }
}
```

`bootstrap_subjects` содержит **issuer-qualified UUID**, полученный функцией
`oidcidentity.ScopedSubject` из независимо проверенных exact issuer и signed `sub`.
Это не имя, email или raw UUID из Keycloak. Указанный UUID синтетический; перед
live apply оператор явно выбирает проверенную identity владельца. Первый
произвольный login не создаёт owner. Для остальных пользователей нужны явные
действующие application bindings; AD/OIDC groups не являются готовым разрешением.

В этом режиме нужны стандартные RS256 issuer/audience/sub/sid/jti/iat/auth_time/
expiry и обычные state/nonce/PKCE, но не `organization_id`, `session_revision`,
`kodex.owner` или `kodex-owner`. Organization/actor и revision сессии разрешает CP.
Access и ID token проверяются независимо; вход не выдаёт credentials внешних API.

Источник истины — profile в deployment Git. Renderer создаёт immutable ConfigMap
с canonical policy, read-only mount только в CP, digest annotations обоих
workloads и следующие новые параметры:

- `CONTROL_PLANE_OIDC_AUTHORITY_MODE=platform-managed`;
- `CONTROL_PLANE_OIDC_IDENTITY_POLICY_FILE=/etc/kodex/oidc-identity-policy/policy.json`;
- `CONTROL_API_GATEWAY_OIDC_AUTHORITY_MODE=platform-managed`.

UI не редактирует эту policy. CP хранит immutable revision/digest history;
изменение content требует увеличения `revision`, удаление mode/file и rollback
revision закрыто отклоняются. Прежние sessions после policy advancement требуют
свежего входа. Generated ConfigMap не является вторым источником настройки.

Forward migration `20261105000100` добавляет durable OIDC policy/session state
независимо от выбранного authority mode. Для обновления exact032 используется
immutable migration profile `platform-oidc-identity`, а при настроенном штатном
backup reader — `platform-oidc-identity-backup`. Оба требуют exact032 catalog,
отсутствия частичных объектов033 и прежнего idle/claim fence до остановки owner.
После применения сверяются полный033 catalog и frozen032 predecessor. Backup
вариант отдельно проверяет ровно SELECT новых четырёх таблиц; права на sequence
не расширяются. Команда `restore-workspace-backup-acl` поддерживает exact033,
восстанавливает этот закрытый набор атомарно и откатывает всю операцию при drift.
Goose Down для033 запрещён: возврат старого image не отменяет schema/revocation.

Forward034 добавляет персональные credentials независимо от выбранной policy.
Для exact033 доступны `personal-credentials` и `personal-credentials-backup`.
Они требуют полный033 catalog/idle fence и проверяют новый catalog вместе с
полным графом project purge. Backup-reader получает только SELECT пяти новых
и трёх изменённых таблиц; `restore-workspace-backup-acl` поддерживает exact034.
Goose Down запрещён. Подробная матрица —
[персональные подключения](../operations/personal-credentials-2033.md).

### Обновление bootstrap receipts при переходах032→033 и033→034

После настоящей forward migration и `capture` доступен отдельный optional
`portable-release.sh --mode upgrade`. Требуются точный upgrade render,
новый private preimage directory, composite receipt и явный
`--allow-reconciled-bootstrap-completion`. Обычный `apply` сохраняет прежнее
поведение новой установки. Upgrade проверяет cluster/namespace, пять
bootstrap identities/specs и полный catalog целевой033/034 до первой rollout mutation;
receipt прежнего install или initial reconciliation вместо composite не подходит.

В upgrade пять bootstrap effects не запускаются заново. Остальные foundation,
authority publisher и workloads проходят штатные preflight/CAS/readback фазы.
Source revision authority задаётся закреплённым render; history/fence не
сбрасываются. Release materializer при существующем exact Job присоединяется к
его выполнению, при отсутствии создаётся один раз. Failed/чужой/неизвестный Job
требует отдельного reconciliation и не удаляется ради повтора. Capture output
нового install не заменяет composite receipt после обновления.

`tools/install/bootstrap_upgrade.py` задаёт отдельный optional profile
`kodex.bootstrap-upgrade/v1`, `managed_by: git`. Он закрепляет SHA предыдущего и
целевого raw render, оба source SHA, `from_schema_heads`/`to_schema_heads` и
`schema_profile: plain|backup`. Поддержаны только exact032→033 и033→034 при неизменных heads
internal-rpc-authority/email-bridge. Прежние install/resume modes и receipts
сохраняют поведение без выбора этого профиля.

`prepare` выполняется offline на operator host: читает private0400/0600 inputs,
проверяет byte pins и сохраняет четыре уже исполненных bootstrap Job из прежнего
render. Их commands/arguments/env/volumes и остальные поля обязаны совпадать с
целевыми; различаться могут только immutable images. Новая CP migration остаётся
в target render с `backoffLimit=0`. Предыдущая migration может иметь только
штатный backoff2 новой установки либо backoff0 прежнего upgrade; прочие поля
её effect обязаны совпадать. Операция не запускает Jobs и не принимает
изменение bootstrap effect как обновление image. Результат содержит отдельный
immutable ConfigMap с hash выбранного upgrade profile.

Secret seeds из canonical render исключаются при чтении предыдущего и целевого
render, как в штатном apply. Upgrade output не переносит их payload и не
перезаписывает работающие проекции; отдельный secret/material lifecycle остаётся
владельцем этих ресурсов. Отключённая observability допускает только штатный
`OTEL_SDK_DISABLED=true` рядом с DSN file reference; произвольные env/envFrom,
дубликаты и другие значения отклоняются.

Operator lifecycle отдельно проверяет target/namespace, provenance полного
release lock/images и отсутствие активной работы, сохраняет preimage/backup,
останавливает writers, выполняет exact migration precondition и единственный
forward-up Job. Перед create нужно проверить, что прежний CP migration Job уже
отсутствует; существующий Job требует reconciliation. При неизвестном результате
create/up выполняется readback того же UID, без автоматического повторного apply.

После успешной миграции `capture` на operator host с `kubectl` и `node` проверяет
cluster/namespace UID, прежний pinned completion receipt и четыре сохранённых
Job. Для новой CP migration нужны новый Job UID, terminal `Complete`, отсутствие
предыдущих failures, один Job-owned Pod с неизменённым executable spec,
действительный image digest и exit0 всех containers. Затем проверяются heads всех
трёх БД и полный catalog закреплённой целевой033/034 штатным plain/backup verifier.
Предыдущий033 proof не подтверждает034. Смена UID/spec либо
неуспешная проверка закрывает capture; schema version сама по себе недостаточна.

Результат — receipt `FORWARD_MIGRATION_UPGRADE`: исторические rows сохраняются,
новая row получает только реально наблюдённые UID/seal/completion time. Значения
Secret/DSN и business rows не читаются. Для последующего readback нужен явный
`--allow-reconciled-bootstrap-completion`; receipt привязан к immutable profile
целевого render. TTL-удаление подтверждённого Job не запускает его заново.
Capture не изменяет Kubernetes status и не означает завершения rollout.

| Состояние | Проверяемое действие | Результат/восстановление |
|---|---|---|
| PLANNED | Raw render/source/schema pins; неизменность четырёх effects | Offline `prepare`; никаких mutations |
| QUIESCED | Exact target, preimage/backup и idle fence | Выполняет operator lifecycle перед migration |
| MIGRATION UNKNOWN | Тот же Job/Pod UID и actual schema | Readback; новый create не выполняется |
| MIGRATION COMPLETE | Terminal Job, actual Pod/image и полный целевой033/034 catalog | Read-only `capture`, новый composite receipt |
| ROLLOUT/REJOIN | Новый render, profile и pinned receipt | Existing readback проверяет live UID/spec; отсутствующие known Jobs не повторяются |
| FAILED/DRIFT | Неизвестный effect, extra Pod/privilege либо несовпадение pins | Закрытый отказ; backup/schema compatibility определяют дальнейший operator plan |

Проверки: `test_bootstrap_upgrade.py` и прежние `test_bootstrap_completion.py`,
включая missing TTL Jobs, foreign UID, mutated command/env/image, nonterminal Job,
прошлый failure и schema rejection. Последовательный upgrade033→034 сохраняет
четыре прежних effects и выбирает034 proof; пропуск032→034 и неизвестные
версии отклоняются до cluster access. Native033/034 schema/backup proof проверяется
отдельно на disposable PostgreSQL. Семантика terminal conditions сверена с
[Kubernetes Job API v1.35](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/)
и [Job controller](https://kubernetes.io/docs/concepts/workloads/controllers/job/):
`Complete` после завершения Pods, отдельно от `SuccessCriteriaMet`.

Подпись и provider expiry проверяются при каждом native admission. Типизированные
`OIDCSessionService` requests пусты: actor, organization и revision выбираются
по verified credential и owner state. Обычные HTTP/WS требуют current eligibility.
Только отдельные self-closure RPC читают собственный существующий tombstone,
включая revoked/disabled/application-expired состояние, пока provider bearer жив.
Они не дают обычного application access и не создают user/session.

Logout сохраняет `REVOKING` family CAS до owner command; refresh и обычные запросы
сразу закрываются. CP атомарно пишет revoke и один audit, повтор читает тот же
tombstone. После точного подтверждения family стирает tokens и хранит terminal
receipt для повторного cookie cleanup. Origin/CSRF/If-Match обязательны и при
повторе; receipt принимается лишь на exact DELETE session. Потерянный ответ не
повторяет provider code/refresh. Истёкший bearer не получает обход expiry:
незавершённое закрытие остаётся fail-closed и требует нового свежего входа.
Новая platform-managed browser family запрашивает fresh authentication, чтобы
не переоткрыть прежний revoked SID/auth_time. API bearer bootstrap сохраняется
через отдельную encrypted family без фиктивного refresh token и без продления
срока access token. Refresh не меняет authority mode или owner lifetime.

Схема `20261105000100` forward-only. Policy/session high-watermarks и tombstones
не удаляются при возврате image; старый image без доказанной schema/policy
совместимости не является безопасным rollback. До миграции нужны согласованный
plan/preimage/backup, maintenance fence и проверенный forward recovery. Нельзя
переключать profile старым render либо исправлять policy SQL/sed внутри Pod.

Проверки: `python3 -B -m unittest discover -s tools/install -p
'test_oidc_authority_profile.py'`, native verifier/browser и gateway security
`go test -race`, CP typed contracts/policy и disposable PostgreSQL
`TestStandardOIDC.*Component`. Native registration/audit/revoke, layer tests,
release render, normal browser E2E и installed acceptance учитываются отдельно;
локальный PASS не означает установленную функцию.

Внешний режим передаёт один client ID, scope и явные auth/token endpoints как в
PWA runtime config, так и в server-side browser client. Никаких токенов в PWA
runtime config нет. Legacy значения сохраняются при отсутствии новых inputs.

## Внешний proxy

Внешний origin остаётся HTTPS. Из app render исключается только Certificate
`staff-control-center-public`; CA, ServersTransport, backend mTLS, TLS registry,
S3 и IdP сохраняются. Все три app маршрута используют точный Host и entrypoint
`web`. Middleware проверяет непосредственный source IP по
`trusted_proxy_cidrs`, затем фиксирует forwarded scheme и host. IP strategy
по XFF выключена.

`trusted_proxy_cidrs` принимает адреса /32 и /128 и канонические подсети
RFC 1918 или IPv6 ULA. Для ingress, который может переезжать между нодами,
укажите выделенную подсеть этих нод. Проверьте, что через неё к приложению
могут обращаться только доверенные ingress-источники. Внесите те же CIDR
в сетевой ACL перед приложением и в `forwardedHeaders.trustedIPs` Traefik.
Смена адреса внутри согласованной подсети не требует нового render.

По умолчанию оператор передаёт readback точного Traefik Deployment с
`--entryPoints.web.address=:80`, завершённым rollout и точным
`forwardedHeaders.trustedIPs`. Опциональный `public_tls.ingress` допускает
DaemonSet и отдельный container/backend port при прежнем HTTP Service port80:

```json
{
  "controller_kind": "DaemonSet",
  "entrypoint_port": 8000,
  "proxy_protocol_trusted_cidrs": ["192.0.2.19/32"]
}
```

Объект содержит ровно эти три поля. Без него прежний контракт сохраняется;
пустой `proxy_protocol_trusted_cidrs` запрещает PROXY protocol. Непустой список
задаёт точные transport peers отдельно от `trusted_proxy_cidrs` HTTPS proxy.
Traefik принимает PROXY v1/v2 только от этих peers; insecure trust запрещён.
Оператор обязан ограничить доступ к доверенному transport hop: общий relay,
которому посторонние могут отправлять собственный PROXY header, не доказывает
источник. Это отдельная сетевая проверка, не свойство JSON профиля.

`--ingress-controller <name>` выбирает имя ресурса; его kind берётся из профиля.
Прежний `--ingress-deployment` сохранён как alias. Проверка сверяет controller
status, владельцев текущих Pod (Deployment→ReplicaSet→Pod либо DaemonSet→Pod),
их исполняемую конфигурацию и полный EndpointSlice состав выбранного Service.
Service port80 должен вести на закреплённый backend port. Не допускаются
insecure trust, редирект на websecure или неоднозначный static config.
Этот код общий ingress controller не перенастраивает. Сетевая граница и
фактический source после NAT должны быть проверены оператором; middleware —
дополнительная защита, а не доказательство ограничения VM:80 firewall.
SSH и сетевые маршруты не меняются.

External identity не зависит от bundled OAuth2 Proxy middleware. Browser session,
API authorization, CSRF/Origin и server-side revocation остаются в gateway.
Защита API не заменяется доступностью HTML shell или health endpoint.

### Отложенное подключение моделей и дополнительные адреса входа

Профиль с `"model_provider": "deferred"` поддерживает установку и обновление
до регистрации учётной записи провайдера. Можно передать каталог маршрутов
моделей без ключа, чтобы позднее подключить учётную запись прямо в Control Center.
Для подготовки секретов используйте `materialize-secrets.sh --provider-mode deferred`.
Установщик проверяет инфраструктуру, схемы, развёртывания и имеющийся
bootstrap credential. Пока отсутствуют bootstrap credential и Pod помощника,
сверка завершается с `assistantReadiness=DEFERRED`. Если Pod уже появился,
установщик проверяет его готовность и состояние помощника. После подключения провайдера
запустите штатный `install.sh --portable-release --mode readback` с прежним
закреплённым рендером и `--require-model-readiness`. Затем выполните пробный
запуск модели в Control Center. Профиль без поля `model_provider` и явный
`"configured"` требуют действительные bootstrap metadata и готового помощника.

`login_origins` задаёт от одного до восьми уникальных HTTPS-адресов без
порта и пути. Первый совпадает с основным адресом рендера.

```json
{
  "version": 1,
  "identity": {"mode": "bundled"},
  "public_tls": {"mode": "managed"},
  "model_provider": "deferred",
  "login_origins": ["https://console.example.net", "https://inside.example.net"]
}
```

Для нескольких адресов настройте встроенный Keycloak через
`tools/deploy/configure-keycloak.sh --login-profile <тот-же-профиль.json>`.
Используйте обычные параметры запуска и передайте основной адрес в
`--public-origin`. Команды `apply` и `readback` проверяют адреса возврата
`/auth/callback` и `/` для каждого DNS-имени. Приложение использует прямой
вход с PKCE. Дополнительный OAuth2 Proxy для адресов панели не требуется.
При внешнем IdP зарегистрируйте те же URI и точные origins в публичном
клиенте. В `identity.end_session_url` укажите адрес выхода из discovery
этого IdP. Для внешнего TLS прокси сохраняйте исходный HTTP Host и выпускайте
сертификат на каждый адрес. В управляемом TLS сертификат платформы включает
все DNS-имена профиля.

| Переход | Что подтверждает результат |
| --- | --- |
| Установка или обновление с отложенным провайдером | Digest рендера связывает режим с профилем. Сверка Kubernetes и схем обязательна в обоих режимах. Ошибка чтения bootstrap credential останавливает установщик. |
| Подключение провайдера | Владелец подключает аккаунт через штатный интерфейс. Авторитетные текущие права и каталог определяют готовность помощника. Строгий readback проверяет его только после готовности. |
| Вход и повторная авторизация | Точный HTTPS Host и Origin выбирают callback. Защищённое состояние связывается с адресом до одноразового обмена кода. |
| Обновление сессии и выход | Шлюз проверяет Origin и CSRF. Cookie ограничена исходным host. После закрытия прикладной сессии IdP возвращает браузер на разрешённый адрес этого host. |

## Render и применение

Сборка записывает `schema_heads` трёх БД в release lock. Portable render требует
их совпадения с исходным деревом и exact checkout SHA из lock; tracked дерево
должно быть чистым. Старый lock без
этих pins остаётся допустим для legacy пути; для portable требуется новый lock.

Вызвать `tools/release/render-web-only.sh` с прежними lock/digest, публичным
origin, ingress и Kubernetes API inputs, добавив `--deployment-profile`.
External identity задаёт OIDC inputs из профиля; CLI workload selectors в этом
режиме запрещены. Immutable runtime ConfigMap получает новое имя и ссылку,
revision согласуется с readiness. Профиль и его digest сохраняются в render.

### Терминальный мастер

Подготовьте Kubernetes, выбранные IdP и ingress, хранилище, registry и exact
render штатного выпуска. Запускайте мастер на рабочем месте оператора с
доступом к целевому кластеру и приватным kubeconfig.

```sh
installation_state=$(mktemp -d)
./install.sh --portable-wizard --state-directory "$installation_state"
```

1. Выберите встроенный Keycloak или внешний OIDC, затем HTTPS в кластере или
   внешний HTTPS-прокси с HTTP/80. Укажите render, его SHA-256 из ведомости
   поставки и контекст. Мастер проверяет render и SHA-256 при вводе. При ошибке
   можно исправить путь или сумму на месте, сохранив выбор IdP и TLS. После
   ввода пути к kubeconfig мастер показывает доступные контексты из этого
   файла. Введите имя из списка или нажмите Enter, если мастер предложил
   текущий контекст. При опечатке мастер повторяет запрос имени. Если
   kubeconfig не читается или в нём нет подходящих контекстов, мастер снова
   запрашивает путь. Для недоступного файла CA он также повторяет запрос пути.
   Для внешних вариантов требуются CA и имена ресурсов ingress по топологии.
   Для собственного HTTPS укажите допустимые IPv4 и IPv6 для публичного DNS.
   Выбор сверяется с профилем внутри render. Режимы антивируса, хранения его
   базы и проекции политики берутся из render.
2. Просмотрите профиль, UID кластера, SHA исходников и ведомости выпуска
   и версии миграций. Мастер показывает путь к `preflight.json` со списком
   запланированных образов. Мастер отдельно показывает классы хранения из
   плана, выбранный класс по умолчанию и необходимость статических PV.
   Пропущенный или заданный как `null` класс использует правило выбора по
   умолчанию. Явная пустая строка требует PV без класса.
   Для каждого класса виден момент привязки PVC и политика удаления
   динамического тома. При `WaitForFirstConsumer` Kubernetes ждёт назначения
   Pod на узел. Класс без динамической выдачи требует подготовленный PV.
   Мастер проверяет эти свойства из квитанции нового формата и сохраняет
   проверку UID для прежних квитанций. См. [Storage Classes в Kubernetes](https://kubernetes.io/docs/concepts/storage/storage-classes/).
   Проверки Kubernetes, внешнего
   OIDC и доверия proxy выполняются до применения. Перед свежей установкой
   штатный preflight также проверяет подготовленные Secrets, доступ к DNS и
   HTTP-01 для собственного HTTPS, принадлежность ресурсов и server dry-run.
   При отказе внешней зависимости мастер показывает безопасный код причины и
   действие оператора. Для OIDC отдельно проверяются DNS, цепочка сертификатов,
   TLS, соответствие discovery и формат JWKS. Для прокси есть подсказки о
   доверенных адресах, порте, готовности контроллера и Endpoints. Исправьте
   конфигурацию и повторите предварительную проверку.
   План фиксирует число узлов с `DiskPressure` и число узлов без определённого
   состояния на момент проверки. Если список узлов недоступен, мастер отмечает
   это явно. При `DiskPressure` проверьте свободные байты и inode на файловых
   системах узла и образов перед подтверждением установки. Выдача томов,
   доступная ёмкость, доступ из Pod и вход требуют живой проверки.
   См. [состояние узла Kubernetes](https://kubernetes.io/docs/reference/node/node-status/)
   и [пороги вытеснения kubelet](https://kubernetes.io/docs/concepts/scheduling-eviction/node-pressure-eviction/).
3. Введите точное имя проверенного контекста для запуска установки. На этом же
   шаге `+` сохраняет `portable-profile.json` и возвращает к текущему выбору
   действий. Повторный экспорт использует тот же файл при совпадении профиля.
   При опечатке мастер повторяет запрос имени. В меню чтения и восстановления
   недопустимый номер оставляет оператора в том же меню. Enter завершает
   мастер с сохранённым планом или результатом проверки. На существующей установке
   мастер предлагает сверить фактическое состояние. После успешной штатной
   сверки видны итог, подтверждённая ревизия и версии схем. Изменение
   установленной версии выполняется штатным путём обновления конкретного выпуска.

Для CI и повторной проверки используйте те же фазы с сохранённым профилем.

```sh
./install.sh --portable-wizard --state-directory "$installation_state" \
  --config "$installation_state/installation.json" --phase plan
./install.sh --portable-wizard --state-directory "$installation_state" \
  --config "$installation_state/installation.json" --phase preflight
./install.sh --portable-wizard --state-directory "$installation_state" \
  --config "$installation_state/installation.json" --phase apply
./install.sh --portable-wizard --state-directory "$installation_state" \
  --config "$installation_state/installation.json" --phase readback
```

Команда `preflight` нужна для нового каталога состояния. Если мастер уже
закончил эту фазу, используйте его `preflight.json`. Перед apply мастер сверяет
тот же профиль, план, UID кластера и namespace, kubeconfig, CA и классы хранения.
Если до начала установки план изменился, повторите preflight в новом приватном
каталоге.
Каждая рабочая фаза использует временный приватный снимок kubeconfig со
ссылочными TLS-материалами и отдельно закреплённый CA внешнего OIDC. Снимок
удаляется после команды и не входит в профиль или журнал. Ошибку ввода можно
исправить в том же каталоге до получения успешной квитанции.

После `preimage/apply-started.sha256` повтор сверяет exact readback. Если
попытка остановилась до этой отметки, повторная команда сохраняет старый
`preimage` отдельно и повторно запускает проверки перед записью. При частичном
применении мастер предлагает сверить результат или проверить возможность
продолжения. В терминале этот путь доступен после подтверждённой первой
публикации полномочий до старта рабочих компонентов. Для других этапов есть
отдельный выбор в настольном мастере. Нужен прежний каталог состояния с
подлинной `preimage/bootstrap-completion.json`.

Чтение требует существующего пространства имён. Мастер сверяет UID кластера
и UID пространства имён, закреплённые предварительной проверкой, если они
были сохранены. Во время чтения установщик сверяет наблюдённый UID пространства
имён. Сохранённая квитанция начальных задач проходит штатную проверку.

```sh
./install.sh --portable-wizard --state-directory "$installation_state" \
  --config "$installation_state/installation.json" --phase resume-plan
# После успешной проверки сохраните отдельную резервную копию данных.
./install.sh --portable-wizard --state-directory "$installation_state" \
  --config "$installation_state/installation.json" --phase resume
```

Обе команды сначала сверяют уже установленную платформу. Статус `READ_BACK`
означает, что все проверки прошли и продолжать установку не требуется.
`PUBLISHED_AUTHORITY_RESUME_PREFLIGHT_PASSED` подтверждает возможность
возобновления с исходными render, квитанцией, kubeconfig, CA и UID. Эта фаза
читает состояние кластера. В TUI для продолжения введите имя того же контекста.

Фаза `resume` проверяет условия повторно и хранит журнал и preimage в отдельном
каталоге `resume-*`. Исходная квитанция и материалы предыдущих попыток
сохраняются. Результат `RESUMED_AND_READ_BACK` означает, что штатные проверки
установленной версии прошли. Если проверки отклонили продолжение, откройте
журнал, путь к которому показан в stderr. Для других этапов сбоя используйте
соответствующую стадию `resume-*` из инструкции ниже.

### Проба выдачи тома

После предварительной проверки выберите `!` в мастере или явно запустите
`probe-storage` в том же приватном каталоге. Введите класс из плана, если
установка использует несколько классов. Для одного класса выбор автоматический.
Оператору нужны права чтения классов и томов, а также создания и удаления
временного StorageClass, пространства имён, PVC и Pod в выбранном кластере.

```sh
./install.sh --portable-wizard --state-directory "$installation_state" \
  --config "$installation_state/installation.json" --phase probe-storage \
  --storage-class "$storage_class"
```

Проба поддерживает динамические классы с политикой удаления `Delete`.
Временный класс использует те же параметры выдачи и топологию. Отдельное имя
защищает от привязки одного из существующих PV исходного класса. Если
provisioner проверяет точное имя класса, согласуйте пробу с оператором
хранилища. Запрос составляет 64 МиБ в режиме `ReadWriteOnce`. Один Pod
записывает маркер, второй перечитывает его из того же тома. Оба используют
закреплённый в render штатный образ PostgreSQL и запускаются без учётных
данных Kubernetes. [Параметры классов хранения в Kubernetes](https://kubernetes.io/docs/concepts/storage/storage-classes/).

`STORAGE_PROBE_PASSED` подтверждает запись, чтение и освобождение пробного
тома. Результат ограничен этим размером, режимом доступа и топологией.
`STORAGE_PROBE_FAILED` показывает причину и этап отказа, если очистка завершена.
При прерывании, недоступном API или задержке очистки сохраните
`storage-probe.json`. Повтор той же команды с исходным контекстом продолжает
контрольное чтение и очистку, затем возвращает квитанцию. После
`STORAGE_PROBE_CLEANED_UP` новый явный запуск может проверить выдачу заново.
При неопределённом результате запроса создания мастер ждёт подтверждения
владения. Если объект так и не появился, перед восстановлением каталога
оператору потребуется сверить запрос по журналу API Kubernetes.

### Перенос профиля на новое рабочее место

Мастер экспортирует выбранные IdP и TLS, фактические параметры профиля и
закреплённые SHA render, исходной ревизии и ведомости выпуска. Экспорт создаёт
`portable-profile.json` с правами 0600 в каталоге состояния.

```sh
./install.sh --portable-wizard --state-directory "$installation_state" \
  --config "$installation_state/installation.json" --phase export-profile
```

Перенесите этот файл и точный render выпуска на рабочее место оператора.
Мастер подставит выбор из профиля и запросит локальные пути, контекст, внешний
CA и ресурсы ingress либо публичные IP в зависимости от топологии. При выборе
файла мастер сверяет его SHA-256 с сохранённой суммой из профиля.
Контекст можно выбрать из указанного kubeconfig по тем же правилам, что и при
новой установке. При ошибке пути к kubeconfig или CA мастер повторяет запрос с
тем же профилем.

```sh
restored_state=$(mktemp -d)
./install.sh --portable-wizard --state-directory "$restored_state" \
  --portable-profile "$portable_profile_file"
```

Для восстановления без TUI укажите `--phase restore-profile --target-inputs`
и JSON-файл с правами 0600. Допустимые ключи целевого JSON перечислены ниже.

| Профиль | Ключи |
|---|---|
| Любой | `render`, `kubeconfig`, `context` |
| Внешний OIDC | `oidc_ca_file` |
| Внешний HTTPS-прокси | `ingress_namespace`, `ingress_deployment`, `ingress_service` |
| HTTPS в кластере | Необязательные `tls_ipv4` и `tls_ipv6` со списками адресов через запятую |

```sh
./install.sh --portable-wizard --state-directory "$restored_state" \
  --portable-profile "$portable_profile_file" --target-inputs "$target_inputs_file" \
  --phase restore-profile
./install.sh --portable-wizard --state-directory "$restored_state" \
  --config "$restored_state/installation.json" --phase preflight
```

Restore проверяет точный план и сохраняет `installation.json` для штатных
фаз. В целевой среде выполняется отдельный preflight с повторной проверкой
Kubernetes, DNS, registry, хранилища и доверия к IdP и прокси. Учётные данные
подготавливаются в выбранной среде через штатные Secrets. Данные PostgreSQL,
файлы и настройки восстанавливаются по [инструкции backup и restore](backup-controller.md).
Сохранённый `preimage` содержит render и технические метаданные установки.
Его применимость к возврату определяется совместимостью схемы и выпуском.

Для мастера сверены официальные справочники
[StorageClass](https://kubernetes.io/docs/concepts/storage/storage-classes/) и
[Python subprocess](https://docs.python.org/3/library/subprocess.html).

Локальный путь принимает уже полученный exact render:

```sh
./install.sh --portable-release --mode plan \
  --render /private/release/render.yaml --render-sha256 <sha256>
./install.sh --portable-release --mode preflight \
  --context <exact-context> --render /private/release/render.yaml \
  --render-sha256 <sha256> --oidc-ca-file /private/oidc-ca.pem \
  --ingress-namespace <namespace> --ingress-deployment <deployment> --ingress-service <service>
```

`plan` не вызывает Kubernetes или сеть. `preflight` выполняет только чтение и
ограниченные запросы discovery/JWKS с TLS/SNI, без токенов, retries, redirects
и ambient proxy. DNS snapshot должен полностью входить в endpoint allowlist;
HTTPS подключение использует проверенный IP без повторного DNS lookup.
Успех отдельно показывает NOT_RUN для workload connectivity и login.

`--mode apply` требует дополнительно новый абсолютный `--preimage-directory`.
Render копируется и сверяется с переданным digest, preimage сохраняется с правами
0700/0600. Он содержит candidate render и metadata/image pins существующих
workloads; он не является backup БД или полным rollback artifact. Перед обновлением
нужны отдельные проверенные backup и совместимость миграций. Перед первой записью читается полный inventory выбранных ресурсов. Совпавшее имя
без `app.kubernetes.io/part-of=kodex` закрыто отклоняется, включая Jobs и namespaces.
Профиль не присваивает чужие namespaces: подготовить их ownership нужно своим
инфраструктурным кодом. Новые namespaces secret materializer создаёт с этим label.
Heartbeat зарегистрированного controller-owned Lease сохраняется и не считается
изменением install intent; installer не переписывает его holder/renewTime.
Inventory связан с exact context и render digest, содержит UID и hash исходного
состояния. Create не заменяется SSA upsert; update передаёт текущий resourceVersion,
а delete — атомарные UID/resourceVersion preconditions. Drift требует readback,
а не слепого повтора. Старые immutable catalogs сохраняются; их GC и legacy repair
устаревших admission objects не выполняются этим portable путём.

Затем вызываются
прежние prepare-preflight, preflight, apply и readback; preflight prerequisites
повторно проверяются перед каждой стадией. Prepare-preflight изменяет принадлежащие
установке ресурсы и поэтому выполняется только внутри явно выбранного apply.
`--mode readback` использует тот же digest и bounded dependency checks. После
проверок готовности каждый выбранный ресурс сравнивается с candidate: images,
env/config references, ConfigMap data, Ingress/NetworkPolicy/Middleware/transport,
labels и исходные pins. Только документированные Kubernetes defaults нормализуются;
лишние исполняемые/security поля и изменённые config values закрывают результат.
Pod spec сравнивается с закрытым набором defaults, включая volume defaultMode;
произвольные command/envFrom/initContainers/hostNetwork не считаются defaults.
Portable readback при неготовом Certificate завершает проверку ошибкой и не
запускает legacy auto-repair или удаление сертификата. Дополнительно
через локальный PostgreSQL socket читается migration head трёх БД, без DSN/password,
SQL repair или downgrade. Это SRE readback, не полномочие сотрудников платформы.

Переход существующего public Certificate в external TLS автоматически не
выполняется: требуется отдельная миграция с preimage и проверкой ownership.
`deferred` остаётся отдельным согласованным окном ACME прежнего установщика.

## Матрица проверки и возврат

| Сценарий | Изменение / отказ | Авторитетный readback |
|---|---|---|
| plan | Нет cluster/domain mutation | Exact render digest |
| external IdP render | Только exact OIDC network edges, browser config и runtime revision | Profile digest, Deployment env, immutable ConfigMap reference |
| external TLS render | Только app Certificate/routes и proxy middleware | Host/entrypoint, middleware order и прежний backend ServersTransport |
| malformed endpoint / broad CIDR / unknown field | Отказ до apply | Закрытый diagnostic, без body/credential |
| discovery/DNS/JWKS/CA mismatch | Отказ до mutation | Bounded dependency preflight; live login NOT RUN |
| неизвестный исход apply | Не повторять внешний effect вслепую | Прежние owner receipts, exact resources, migration head, jobs/status |
| restart / повторный apply | Прежний lifecycle и forward-only migrations | Images/config/schema, sessions/files и отсутствие повторных effects |
| rollback | Только совместимые config/image/schema | Отдельная инструкция принятого release; goose down не используется |

Локальные точки входа: `make test-web-only-release`, Go tests модуля
`libs/go/oidcverifier`, тесты gateway security/session/app. Проверяются оба профиля,
независимые режимы, отрицательные endpoint/proxy случаи, сохранение backend TLS и
семантики browser grant. Живая приёмка отдельно включает login/roles/refresh/logout,
API/WS/SSE/upload, обход proxy, spoofed headers и restart. Наличие ConfigMap,
зелёных Pod либо успешного host preflight не заменяет эту приёмку.

Справочники: [Traefik v3.6.8 entrypoints](https://github.com/traefik/traefik/blob/v3.6.8/docs/content/routing/entrypoints.md),
[Traefik v3.6.8 ServersTransport](https://github.com/traefik/traefik/blob/v3.6.8/docs/content/routing/providers/kubernetes-crd.md),
[go-oidc v3.20.0 verifier](https://github.com/coreos/go-oidc/blob/v3.20.0/oidc/verify.go).
Context7 проверен для Traefik и go-oidc; наличие документации более новой версии
не подтверждает возможности установленного controller. Версию controller и
совместимость нужно закрепить в release lock конкретной установки.

Дополнительно проверены через Context7 официальные
[Traefik v3.7.15 entrypoints](https://github.com/traefik/traefik/blob/v3.7.15/docs/content/reference/install-configuration/entrypoints.md)
и [ipAllowList](https://github.com/traefik/traefik/blob/v3.7.15/docs/content/reference/routing-configuration/http/middlewares/ipallowlist.md):
раздельные trustedIPs для forwarded headers и PROXY protocol, RemoteAddr без XFF
ipStrategy. Локальные synthetic проверки не доказывают live source restrictions.

### Один внешний адрес для optional services

[Helm unit portable services](../../infra/portable-services/README.md) (#1986)
размещает S3 API и storage UI на явных отдельных prefixes, OCI на `/v2/`.
Он применяется отдельным infrastructure prerequisite до платформы. Для S3
нужны HTTPS endpoint с prefix и path-style; отдельные hostname и внешние
службы остаются штатной альтернативой. Secret values не входят в Helm values.

## Опциональный source registry внутри Kubernetes

Для новой установки #1977 `tools/install/registry_source.py` принимает закрытый
контракт `kodex.registry-source/v1`. Этот дополнительный шаг вызывается явно
после штатного release render; без него поведение прежнего установщика сохраняется.
Он не изменяет образы, release lock, bundled/external OIDC или публичный TLS.

Синтетический пример конфигурации:

```json
{
  "schema": "kodex.registry-source/v1",
  "namespace": "synthetic-infra",
  "service": "synthetic-registry",
  "service_uid": "11111111-1111-1111-1111-111111111111",
  "pod_labels": {"app.kubernetes.io/name": "synthetic-registry"},
  "target_port": 8443,
  "ca_configmap": "synthetic-ca"
}
```

`registry.push` и `registry.node_pull` в проверенном release lock должны точно
совпадать с `<service>.<namespace>.svc.cluster.local`. Service предоставляет
HTTPS/443, endpoint — указанный TCP target port. CA ConfigMap в `kodex-system`
содержит только публичный сертификат `ca.crt`. Пароли и private keys в контракте
запрещены; source credential по-прежнему материализуется штатным Secret backend.

В owned каталоге0700 выполнить `registry_source.py render --configuration
<profile.json> --release-lock <lock.json> --lock-sha256 <sha256> --input
<fresh-render.yaml> --output <absolute-new-render.yaml>`. Выход создаётся0600
без перезаписи. В apply передаётся именно этот окончательный render и его digest.
Это контракт новой установки, а не live patch immutable admission policy.

Materializer получает read-only CA, `SSL_CERT_FILE`, точный `NO_PROXY` и
NetworkPolicy с namespace+Pod selectors в одном peer. TLS hostname verification
сохраняется. Source registry не становится адресом допуска: promoted RoleImage
repository выводится из отдельного `pullRegistryHost`, admission hash и его
параметры пересчитываются согласованно. Для штатного внутреннего pull gateway
добавляется HTTPS/443 alias к прежнему Service/5000, а внешний TCP route убирается.
Подпись, provenance, SBOM, scanner и mTLS не обходятся.

До apply выполнить режим `preflight` с теми же configuration/lock/digest и
`--context <exact-context>`. Он проверяет Service UID, selector, target port,
публичную CA и принадлежность ready EndpointSlice/Pod. Это read-only проверка
метаданных; TLS/auth реального workload и exact node pull проверяются отдельно.
Kubelet/containerd находятся вне Pod DNS: оператор адресно настраивает разрешение
имени, доверие CA и read-only pull credential на каждом целевом узле. Импорт
прикладных образов не заменяет эту проверку. Смена Service UID/IP требует нового
проверенного плана; trust-all, plaintext и внешнего fallback нет.

Проверки: `python3 -B tools/install/test_registry_source.py` (также в
`make test-web-only-release`). Fixtures синтетические; live cluster не используется.
Документация K3s private registry через Context7 проверена; конкретная настройка
узлов зависит от закреплённой версии дистрибутива и не выполняется этим overlay.

Для registry за существующим HTTPS ingress предусмотрен
`kodex.registry-source/v2`: к тем же полям добавляются `tls_hostname`,
`service_ip` и `service_port_name`. `registry.push` точно равен TLS hostname;
`registry.node_pull` остаётся отдельным immutable адресом прикладных образов.
Materializer получает единственный `hostAliases` для этого hostname на закреплённый
ClusterIP ingress Service, сохраняя исходные SNI, HTTP Host и проверку сертификата.
Публичный loopback DNS локального стенда не используется внутри Pod. Конфликтующий
alias, loopback/link-local/unspecified адрес и неизвестные поля отклоняются.
Ingress, его маршруты и общесистемный DNS этим преобразованием не изменяются.

Когда публичный promoted pull endpoint обслуживает тот же ingress Service,
explicit `kodex.registry-source/v3` дополнительно требует `promoted_tls_hostname`.
Он обязан совпадать с immutable admission policy и exact `HostSNI` passthrough
маршрутом в `kodex-image-registry-pull:5000`. Профиль добавляет только BuildKit
hostAlias и его exact namespace/Pod/port egress; mTLS identity, CA, SNI, digest,
promotion ACL и node pull конфигурация не меняются. Preflight сверяет также live
маршрут и policy. Это не настройка общесистемного DNS и не доказательство node pull.

| Состояние promoted route | Проверка / действие | Readback / отказ |
|---|---|---|
| Plan | Exact source Service UID/IP, source и pull hostname, policy и TCP route | Только render/get; коллизии и wildcard закрыты |
| Apply | До первой RoleImage build; exact previous/desired delta и fenced inventory | NetworkPolicy, immutable profile, затем BuildKit rollout; чужие workloads не затрагиваются |
| Restart / потерянный ответ | UID/seal/RV прежнего Deployment и фактический desired template | Rejoin/readback; новая build не запускается повторно |
| Readiness | Настоящий BuildKit pull/build/push с прежними mTLS identities | Не заменяется успешным DNS lookup или готовым registry Pod |
| Активная build / changed Service | Требуется отдельное завершение build либо новый approved profile | Initial repair не отменяет task/lease и не меняет authority |

Проверены через Context7 официальные Kubernetes документы
[HostAliases](https://kubernetes.io/docs/tasks/network/customize-hosts-file-for-pods/)
и [NetworkPolicy selectors](https://kubernetes.io/docs/concepts/services-networking/network-policies/).

Сквозной путь: операторский lock/profile → immutable ConfigMap и Job →
Service с точными UID/ClusterIP/selector → ready EndpointSlice и Pod с проверенным
именованным портом → HTTPS ingress → source registry. Проверка перед apply
сверяет все эти Kubernetes-связи; NetworkPolicy разрешает только выбранные
namespace/Pod labels/port. Ошибка останавливает материализацию до запуска;
событие домена не создаётся, авторитетный read path — Kubernetes и exact digest
registry. Привилегии задаёт операторский профиль, содержимое OCI их не расширяет.
Повторное применение идемпотентно; replacement Service требует нового профиля.
Готовность TLS/auth и копирование каждого digest подтверждаются отдельно живым Job.
Проверены Context7 `/websites/kubernetes_io`, официальные
[HostAliases](https://kubernetes.io/docs/tasks/network/customize-hosts-file-for-pods/)
и [именованные порты Service](https://kubernetes.io/docs/concepts/services-networking/service/).

## Закреплённый OpenCode build-рецепт без смены приложения

В #1977 возможна отдельная packaging-коррекция OpenCode download stage при
сохранении frozen application source. `build-release.sh` принимает явный
`--build-recipe-source-sha <exact40hex>`. Скрипт запускается из чистого tooling
checkout этого SHA, cwd остаётся чистым application checkout `--source-sha`.
Оба commit должны быть доступны application Git object database.

Опция разрешает заменить только stage `opencode-binary` в
`services/jobs/agent-runner/Dockerfile` внутри одноразового build context.
Другие stages должны совпадать byte-for-byte; изменения любых других
`services/`, `libs/` или `contracts/` отклоняются. Artifact checksum и native
version probe сохраняются. Живое редактирование исходников не допускается.
Без опции контекст и формат прежнего release lock сохраняются.

Полный lock дополнительно содержит `build_recipe`: schema
`kodex.build-recipe/v1`, отдельные recipe/application SHA и SHA256 Dockerfile.
`source_sha` продолжает обозначать application source, а не выдаёт packaging
commit за версию работающих сервисов. В итоговом отчёте нужны оба pin.
Повторный build после частичной публикации предваряется readback опубликованных
manifest digests; после него сравниваются сохранённые компоненты. Cache hit и
повторный push одинаковых bytes не заменяют image admission/node pull.

Штатный OpenCode download stage использует тот же pinned Node/Debian base,
что full runtime: готовые curl/CA, HTTPS-only redirects, ограниченные timeouts,
checksum и проверку версии. Повторная установка APT для этого stage не требуется.
Тест: `python3 -B tools/release/build-recipe-test.py`, включён в общий release
target. Git fixtures синтетические, внешнего registry и credentials нет.

## Общий runtime profile и promoted namespace

Full release build допускает только `--role-base-runtime-engine opencode`
и использует его по умолчанию. Единственный `agent-runner` служит также documents
base; отдельного Codex либо optional OpenCode runner в inventory нет.
Lock фиксирует `role_base_runtime_engine: opencode`; другой runtime закрыто
отклоняется до materialization/apply. Full RoleImage дополнительно проходит
совместимость ABI, admission и проверку фактического digest.

`promoted_registry.py` согласует producer и consumers по итоговому lock:
source prefix принадлежит только публикации source artifacts, внутренние
promotion repositories сохраняют канонический `kodex/`. Materializer выбирает
строго `kodex/agent-runner`; прочие targets
отклоняются. `promotedPullRepository`, node readback, certificate-guard readback
и `ImageAdmissionPolicyParameters` указывают на действительно материализованные
repositories с exact digest. Policy hash пересчитывается вместе с projection.

Каталог RoleImage использует тот же `--promoted-pull-host` и канонический
namespace `kodex/` для standard и documents base. Source repository prefix
остаётся источником публикации и не подменяет promoted namespace. Exact base
reference/digest standard совпадают с platform default RoleImage: shipped-рецепт
можно копировать без ослабления `CopyBootstrapSelection`. Копия ещё должна пройти
обычную сборку, настоящий verified inventory, admission и promotion; исправление
reference само по себе не даёт допуск и не закрывает #1850. OCI context сохраняет
собственные immutable source pins.

Та же exact promoted repository/digest пара назначается trusted runtime base в
admission parameters и rollout annotations control-plane, role-image-builder и
BuildKit. Иначе каталог может пройти копирование, а сборщик отклонит свою
configured trusted base при запуске. Helper принимает только прежний exact source
alias либо уже согласованный promoted alias выбранного lock runtime; произвольный
host, другой компонент или digest отклоняются. Повторный bind идемпотентен,
policy hash и параметры пересчитываются вместе. Source context и materializer
source references остаются отдельными; их полномочия и проверка inventory прежние.

Штатный render вызывает этот шаг самостоятельно. Optional registry-source
overlay использует тот же helper; запускать его нужно из полного pinned tools
checkout вместе с каноническим materializer script. Script SHA256 фиксируется
в аннотации ConfigMap. Изменение script/inputs выполняется до apply; это не
разрешение hot patch уже действующей immutable admission policy. TLS/mTLS,
подписи, provenance, SBOM, scanner и разделение source/promotion credentials
сохраняются.

## Установка без Prometheus Operator

`render-web-only.sh --disable-monitoring-resources` отключает экспорт OpenTelemetry
через `OTEL_SDK_DISABLED=true` и исключает ServiceMonitor, PodMonitor и
PrometheusRule из итогового render. Prometheus Operator/его CRD для такого
профиля не нужны. По умолчанию monitors и alerts сохраняются. Неизвестные
ресурсы monitoring API отклоняются, а не удаляются молча. Security policies,
RBAC, подписи образов, lifecycle gates и readiness probes не отключаются.
Установленные operator/CRD и чужие ресурсы команда не удаляет.

Для уже закреплённого render того же контракта доступен эквивалентный
postprocessor `python3 tools/install/observability_profile.py --render <yaml>
--disabled`. Версию tools закрепить отдельно, сохранить прежний render и
снова выполнить plan/preflight с новым SHA до apply. Это не миграция
application/schema и не разрешение пропустить inventory существующих ресурсов.

Inventory/readback совместимы с ответом `kubectl get -f - -o json` как объектом
либо `List` из одного объекта. GVK/namespace/name обязаны точно совпасть с
запрошенным descriptor. Пустой ответ/List означает отсутствие; несколько или
чужой объект отклоняются. Это не основание менять ownership labels существующих
ресурсов: UID/seal fencing и запрет чужих объектов продолжают действовать.

Git-managed model-provider projection получает `app.kubernetes.io/part-of=kodex`
при генерации. Portable inventory до discovery/mutations проверяет ownership
всех non-Secret ресурсов render; apply повторяет проверку desired resource.
Непомеченные ресурсы и реальные чужие объекты не принимаются автоматически.
При частичном прежнем apply сначала сверить точные intent, UID, spec и preimage;
не добавлять labels посторонним объектам для обхода защиты.

Provider credential recovery выбирает account по installation owner и точному
stable key, читает definition из авторитетной записи и допускает только Codex либо
optional OpenCode gateway. Тип credential и gateway definition обязаны совпадать
с account до создания Secret и CAS. Имя account не подменяет тип provider; fallback
между Codex и gateway или между двумя gateway отсутствует.

| Этап | Полномочия и переход | Отказ и восстановление |
|---|---|---|
| Seed → recovery | Operator после Ready control-plane; owner-scoped account и текущая credential revision | Неизвестный/неоднозначный account либо неподдержанный provider закрыто отклоняется |
| Credential import | Exact definition, account ref, version и credential ref; immutable Secret → SQL CAS с audit | Другой gateway, Codex auth для gateway, foreign owner, stale version не меняют account |
| Lost create / SQL response | Deterministic Secret identity и readback current revision | Не удалять прежний Secret; следующий запуск сначала читает сохранённый результат |
| Canonical recovery | Проверка descriptor и свежей owner projection, затем metadata CAS | Exact replay не добавляет revision/audit; token values не публикуются |

Этот шаг не обращается к модельному API и не доказывает успешный runtime turn.
Без параметра definition прежние Codex SQL operator callers сохраняют свой тип.

Egress gateway читает runtime signing и proxy CA Secrets с mode0440 через свою
группу10001: Pod задаёт `fsGroup: 10001` и `OnRootMismatch`. UID остаётся non-root,
mounts read-only, capabilities ALL отброшены. Secret bytes/mode/rotation не меняются.
Для закреплённого partial render без этой группы выполнить публичный
`tools/install/egress_secret_access.py --render <yaml>`, сохранить новый digest и
preimage, затем передать `--repair-egress-secret-access` в `resume-workloads`.
Без флага дополнительный delta отклоняется; произвольная группа, Secret или
расширение привилегий отклоняются. Этот флаг не разрешает replay bootstrap Jobs.

Пустой Role/ClusterRole (`rules: []`) API может сохранить как `rules: null`.
Preflight и фактическая запись используют одну закрытую нормализацию []→null;
readback принимает только эквивалентные пустые формы (null/absence/[]). Непустые
правила сравниваются полностью, добавление любого разрешения отклоняется.
Нормализация не включает force-conflicts и не изменяет image/schema contract.

### Адресная замена immutable bootstrap image

В рамках #1977 доступен **опциональный** профиль stateless компонента
`egress-gateway`, `registry-pull-authorizer`, `control-plane` либо
`integration-gateway`. По умолчанию он отсутствует; bundled/external identity и TLS
выбираются независимо. Stateful компоненты, миграции, RoleImage, admission policy,
authority history и credentials этот профиль не меняет. Это продолжение частичного
bootstrap, а не квалификация полного нового релиза или общий production upgrade.

Operator сначала собирает stock image и проверяет его source/provenance, тесты,
неизменность общих контрактов/библиотек и schema heads, затем exact digest через
node CRI. Требуются полный прежний release lock и отдельная запись нового
component source/image. При разных source SHA сохранить оба набора pins; не
переписывать source всего базового lock ради одного нового образа. Совместимость
кода и node pull не доказываются самим параметром установщика.

Синтетический профиль (hex-строки должны быть заменены проверенными значениями):

```json
{
  "schema": "kodex.bootstrap-component-image/v1",
  "component": "egress-gateway",
  "base_release_lock_sha256": "<64-hex exact baseline lock bytes>",
  "base_source_sha": "<40-hex baseline source>",
  "source_sha": "<40-hex component source>",
  "expected_image_ref": "images.example.invalid/base/egress-gateway@sha256:<64-hex>",
  "image_ref": "images.example.invalid/fixed/egress-gateway@sha256:<64-hex>"
}
```

Для `registry-pull-authorizer` используются соответствующие refs/source и
дополнительное обязательное поле `"runtime_engine": "codex"` либо `"opencode"`.
Значение должно совпасть с `role_base_runtime_engine` исходного lock (при отсутствии
поля lock подразумевается Codex). Меняется только контейнер `pull-authorizer`
Deployment `kodex-image-registry-pull`, его image/provenance и env
`REGISTRY_PULL_RUNTIME_ENGINE`; соседние registry и certificate-guard сохраняются.

Для `control-plane` и `secret-broker` обязательно поле `schema_heads`, полностью совпадающее с
исходным полным lock (все имена и положительные integer heads). Profile разрешает
только одноимённый основной контейнер соответствующего Deployment; sidecars, конфигурация,
replicas и bootstrap/migration Jobs сохраняются. Operator отдельно подтверждает
неизменность схемы и общих библиотек/контрактов; наличие поля этого не доказывает.
Профиль не позволяет применить изменение схемы либо откатить миграции.

Для нескольких компонентов тот же CLI принимает оболочку
`{"schema":"kodex.bootstrap-component-images/v1","profiles":[{"profile":{...},"sha256":"<64-hex>"}]}`.
Массив содержит от одного до четырёх уникальных одиночных v1 profiles; вложенные
оболочки и неизвестные цели запрещены. Child SHA вычисляется по UTF-8 bytes
`json.dumps(profile, indent=2, ensure_ascii=True) + '\n'`, с сохранением порядка
ключей JSON. Он остаётся provenance отдельного компонента; внешний SHA закрепляет
весь bundle. Уже установленный одиночный profile с теми же canonical bytes не
меняет provenance при добавлении второй цели. Не совпадающий прежний SHA требует
разбора происхождения, а не перезаписи annotations. Все profiles связаны с одним
полным base lock. Оболочка не отменяет source compatibility и CRI pull checks.

При новой установке renderer сам назначает authorizer runtime из явного release
lock и проверяет соответствие выбранной trusted role base. OpenCode разрешает
только дополнительный `kodex/agent-runner-opencode` для BuildKit base reader и
installer/node reader. Другие identities, методы, credentials и admission gates
сохраняются. Нельзя включать этот env у старого образа authorizer как замену
проверенному executable image. У Codex прежний env и разрешения не меняются.

| Путь | Полномочия / результат | При отказе |
|---|---|---|
| Operator → profile CLI | Exact profile SHA и base-lock bytes → render image/provenance | Никаких обращений к внешнему API; неизвестный image/host отклоняется |
| CI/operator → resume wrapper → preflight | Exact renders и before/profiled/after workload spec; schema/history остаются авторитетными | Нет записи при несовпадении; runtime должен оставаться пустым |
| Apply → Deployment controller → node runtime | Только закреплённый image; обычные registry/admission/readiness gates | Сохранить preimage/receipt; reconcile прерванный apply до повторного действия |

Профиль привязан к точным байтам base lock и своему SHA256. Старый image обязан
совпасть с `pull_ref` компонента в этом lock; новый — другой digest того же registry
authority. Mutable tags, другой host, дополнительные поля, чужой Deployment,
неизвестный predecessor и конфликтующие provenance annotations закрыто отклоняются.
Поддерживается только явно перечисленный компонент; расширение набора требует
отдельного проверенного контракта, а не произвольного имени workload из параметра.

Для исправления только PWA доступен opt-in `staff-control-center`: заменяется
только одноимённый container одноимённого Deployment в `kodex-system`. Сохраняются
replicas, env, volumes, ServiceAccount, API/gateway/runtime images и bootstrap Jobs.
Дополнительный sidecar закрыто отклоняется. Совместимость HTTP-контрактов и generated
client должна быть проверена до выбора отдельного image; base lock и source остаются
явно закреплёнными. Без component profile прежняя поставка не меняется.

Материализовать новый render до apply:

```bash
python3 tools/install/component_image_profile.py \
  --render candidate.yaml --configuration component-image.json \
  --configuration-sha256 "$component_profile_sha256" --base-release-lock release-lock.json
```

Сохранить новый render digest, свежий preimage/backup и точный предыдущий render.
В `portable-release.sh --mode resume-workloads` явно передать
`--component-image-profile component-image.json`,
`--component-image-profile-sha256 "$component_profile_sha256"` и
`--base-release-lock release-lock.json`, а также прежние параметры continuation.
Wrapper делает snapshot обоих JSON, проверяет pins и материализованный render до
записи в Kubernetes. `authority_registry.py preflight-workloads` получает те же
три параметра; допустим только полный exact delta image/provenance относительно
предыдущего render. Live workload обязан совпасть с before, результатом точных именованных profiles
до замены image либо after. Промежуточный вариант допускается только при явном
component image profile; произвольные комбинации не принимаются. Runtime
остаётся пустым, пять bootstrap Jobs проверяются, не переигрываются, schema и
опубликованная authority history сохраняют прежние проверки. Без опции новый
image отклоняется. `--check` у profile CLI проверяет render без его изменения.

### Подготовка component locks из штатной публикации

`tools/release/component-publication.mjs` соединяет существующие
`build-stable-local.sh` и `stable-image-publication.mjs` с component migration.
Он не строит образы, не меняет registry/CA/RBAC и не объявляет admission или
совместимость кода доказанными по успешной публикации. Operator review exact
cohort, установка native registry transport и разрешение на target обязательны.
Полные source SHA, base release lock, schema и существующие Deployment images
берутся из readback; installation seal не переписывается.

Сборка выполняется в чистом checkout нужной ревизии. Для последовательного
обновления042→043→044 нужны разные совместимые source revisions: бинарник,
требующий044, нельзя возобновить на043. Publisher принимает отдельный
`--source-checkout /private/source`: он закрепляет build source и source своего
executor отдельно, проверяет оба при apply/readback. Этот параметр повторяют
во всех фазах. Если его нет, сохраняется прежняя работа из текущего checkout.
Все обращения к выбранному кластеру выполняют с явными `--kubeconfig` и
`--context`, в том числе внутренний worker publisher.

Приватный JSON config имеет schema `kodex.component-publication-config/v1`:
`profile`, `sourceSHA`, `sourceCheckout`, `context`, `clusterUID`, `namespaceUID`,
`baseSourceSHA`, `baseReleaseLockSHA256`, путь `baseReleaseLock`, три map
`baseSchemaHeads`, `schemaHeadsBefore`, `schemaHeadsAfter`, все узлы `nodes`
с полями `name`/`uid` и ordered `components` закрытого профиля. Для каждого
компонента нужны `name`, прежний `expectedImageRef`, изменённый source `anchor`
в корне этого компонента и пути `buildReceipt`, `publicationPlan`,
`publicationEvidence` к настоящим результатам штатного publisher. Последний —
JSONL с подтверждёнными INTENT/PASS. Inputs — owned regular0600 без ссылок,
canonical compact либо pretty JSON с LF; duplicate keys отклоняются.
По умолчанию узлы проверяют образы по `registry.local.kodex/kodex`. Для
установок с уже настроенным доступом узлов к Service добавьте в config
`pullRegistry: kodex-image-registry-pull.kodex-system.svc.cluster.local`.
Параметр закрепляет внутренний Service для загрузки и CRI readback опубликованных
digest. Для нового `interaction-gateway` в Telegram-профиле задайте тот же
`pullRegistry` в `kodex.telegram-resource-create-target/v2`. Доказательство
создания фиксирует Service и digest фактического dormant Deployment. У его
sidecars сохраняется exact immutable image действующего authority publisher.
Если бинарники собраны из более ранней ревизии, повторяйте `--source-checkout`
во всех фазах `telegram-resource-create.mjs`. Чистый checkout должен быть
предком executor и соответствовать source SHA плана и публикации.
Для профиля без Prometheus Operator задайте `monitoringResources: DISABLED`
в том же target. В план и proof попадут восемь ресурсов, исключая только
ServiceMonitor и PrometheusRule. Режим OpenTelemetry задаётся отдельно.

`expectedImageRef` хранит точную текущую ссылку каждого Deployment, включая
исходный registry и repository. `qualify` проверяет разрешённый Service,
принадлежность узлов и точное совпадение digest. `readback` проверяет те же
ссылки в локальном CRI-кэше.

```bash
node tools/release/component-publication.mjs prepare \
  --configuration "$private_dir/component-config.json" \
  --output "$private_dir/component-prepared.json"
node tools/release/component-publication.mjs qualify \
  --prepared "$private_dir/component-prepared.json" \
  --kubeconfig "$kubeconfig" --context "$context" \
  --approved-plan-sha "$prepared_sha256" \
  --output "$private_dir/component-publication.json"
```

`prepare` не обращается к кластеру. Он сверяет actual build archive context,
receipt bytes, journal hash, base lock bytes и Git binary diff. Production
manifest консервативно содержит все changed files разрешённых корней, включая
тесты; SHA256 связывает полный binary diff, удаления и file modes. Это
provenance, а не автоматическое заключение о совместимости. Raw component-lock
bytes/hash находятся в prepared artifact; node proof там отсутствует.

`qualify` сейчас поддерживает только k3d: проверяет точные cluster/namespace UID,
полный список Ready узлов без DiskPressure и соответствующие Docker container
ID/labels. Он вызывает native CRI pull только для объявленных immutable images
и проверяет `inspecti.status.repoDigests` на каждом узле. Credentials остаются
в существующем node registry transport. Конфигурацию containerd, кластер и
workloads этот шаг не изменяет. Совпадение digest в локальном кеше не является
новой проверкой сетевого TLS/CA либо image admission.

При потерянном ответе нет итогового publication/PASS. Повторный `readback`
использует те же `--prepared`, `--kubeconfig`, `--context` и новый `--output`,
без `--approved-plan-sha`: он только читает CRI и не повторяет pull. Только
после полной проверки source/receipts и всех node digests появляется формат,
принимаемый `control-plane-migration.mjs --component-publication`. Статус
`NODE_QUALIFIED_NOT_DEPLOYED` не означает readiness обновлённой платформы.

Локальная проверка `make test-component-publication` исполняет настоящие CLI и
worker со synthetic Git/Kubernetes/CRI/registry boundaries: разные source и
executor, target drift, неверный digest, потерянный ответ и отсутствие повторного
pull/import. Live node readback выполняется отдельно. Проверены Context7 K3s
private registry/default endpoint fallback и actual CLI `crictl inspecti`;
используется установленный CRI client, а не неподдержанный `k3s crictl` alias.

### Согласованная пара компонентов и forward migration 043

Для `workspace-unbound-stop` существует отдельный opt-in контракт
`kodex.portable-component-migration/v1` в штатном
`tools/release/control-plane-migration.mjs`. Он допускает только CP042→043
(`20261112000100`→`20261113000100`) и пару `control-plane`,
`runtime-controller` из одного exact source SHA. RunnerInput v10 и ABI5
сохраняются. Это адресная квалификация пары; полный базовый release lock и
pins остальных images остаются прежними. Старый stable-publication путь
миграций не меняется. Same-schema component profile выше не разрешает DDL.

Полный manifest каждого component lock ограничен 128KiB исходных JSON bytes.
Producer и consumer используют один предел и точный canonical Base64 budget;
весь prepared/publication input ограничен 2MiB. Отступы не расходуют budget
компактного producer. Превышение закрыто отклоняется до публикации, без
усечения changed/production paths и без подмены исходного base release seal.

Publisher передаёт два настоящих `kodex.component-image/v1` lock: исходные
байты в `componentLockRawBase64` и их SHA256, прежний `expectedImageRef`,
source/base-lock pins, schema heads и явный проверенный cohort
`WORKSPACE_UNBOUND_STOP_UPGRADE`. Новый image вычисляется из явных `registry`,
`repositoryPrefix`, имени компонента и digest в lock. Нельзя подменять image
после проверки либо создавать фиктивную stable-publication историю для другого
publisher. Registry/context в синтетических примерах имеют вид
`registry.example.invalid` и `portable-fixture`; фактические значения оператор
передаёт через приватные inputs.

Каждому lock соответствует `kodex.component-node-proof/v1`: exact source,
lock hash, immutable image, cluster/namespace UID и положительный CRI
`repoDigestVerified` для всех объявленных node UID. Это передаваемый результат
реальной квалификации на узлах, а не команда публикации или автоматическое
доказательство совместимости. CLI повторно проверяет UID, имена и Ready узлов.
Подпись/authority publisher и проверка code compatibility остаются обязанностью
оператора, который создаёт эти приватные inputs.

`--portable-target` использует существующий
`kodex.portable-runner-target/v1`: installation ConfigMap UID/data hash,
cluster/namespace UID и exact UID трёх Deployments: CP, runtime-controller,
control-api-gateway. Сначала нужно прочитать настоящие installation seal и
ownership установленного target; отсутствие seal не разрешает его выдумать.
Gateway уже должен иметь ноль replicas с положительным join всех его Pods.
Оператор заранее закрывает admission/внешних producers, делает backup и
выполняет предусмотренный этим target maintenance lifecycle. CLI сохраняет
stock полный owner drain/precondition и не превращает WAITING_HUMAN в idle.

Inputs/plan/evidence хранятся в отдельном приватном каталоге с mode0700,
файлы — mode0600. Source checkout закреплён и не меняется между фазами.
Сначала только планирование:

```bash
node tools/release/control-plane-migration.mjs plan \
  --profile workspace-unbound-stop --context "$context" \
  --source "$source_checkout" --revision "$source_sha" \
  --base-render "$private_dir/base-render.yaml" \
  --component-publication "$private_dir/component-publication.json" \
  --portable-target "$private_dir/portable-target.json" \
  --plan "$private_dir/migration-plan.json"
```

Для следующих фаз передаются те же `--profile`, `--context`, `--plan` и
`--evidence "$private_dir/migration-evidence.jsonl"`; snapshots publication/target
уже находятся внутри плана. Exact base render мигратора сохраняется неизменным.
Изменяющие фазы требуют штатное явное
`--confirm APPLY-STAGING-CP-MIGRATION`. Последовательность:

| Фаза | Проверяемый переход / результат |
|---|---|
| `check` | Новый immutable CP image выполняет stock connection-check Job; source, target и CRI подтверждаются |
| `stop` | Повторный полный drain; CP→0 и положительный Pod join, затем runtime-controller→0 и положительный join |
| `apply` | Оба writers остановлены; stock pinned precondition, единственный forward-up Job, terminal writer join и полный 043 postcondition |
| `inspect` | Авторитетный readback Job/Pods/schema и точного состояния обоих Deployments, запись наблюдения для UNKNOWN recovery |
| `handoff` | Повторный postcondition/drain; оба templates получают новую пару только при нуле replicas; остальные поля spec сохраняются |
| `resume` | Сначала новый CP, затем новый runtime-controller; прежнее число replicas, actual CRI images и положительная readiness обоих |

Каждый Deployment patch использует UID/resourceVersion/spec CAS, server dry-run
и durable intent до эффекта. После потерянного ответа сначала выполняется
`inspect`; повтор не создаёт второй Job и не переигрывает уже наблюдённый image
patch. Drift закрывает операцию. После успешной 043 старые binaries не
возобновляются: failure остаётся под maintenance для исправления вперёд,
без DB rollback. У этого opt-in пути нет автоматического abort/resume старой
пары и до DDL: отказ check/drain либо неуспешная/неподтверждённая миграция
требуют readback и отдельного операторского решения под maintenance.
Gateway/admission возобновляет внешний maintenance lifecycle
после подтверждения всей пары. `schemaPostcondition: PASS` означает только
миграцию; итог пары подтверждают `pairReady: true`, `cpStage: UPGRADED` и
`forwardOnly: true`. Это не полная продуктовая приёмка релиза.

### GitHub scope: согласованный cohort и forward migration 044

Профили `github-repository-scope` и `github-repository-scope-backup` требуют
`kodex.portable-component-migration/v2`: пять компонентов одного source SHA в
точном порядке `control-plane`, `runtime-controller`, `integration-gateway`,
`control-api-gateway`, `staff-control-center`. Прежний normal/backup путь без
component publication закрыто отклоняется: terminal migration Job не разрешает
вернуть CP043 поверх схемы044. Для каждого компонента нужны настоящий immutable
lock, node pull proof и проверенный cohort `GITHUB_REPOSITORY_SCOPE_UPGRADE`.
RunnerInput v10 и ABI5 не меняются. Secret broker и runner этим профилем не
пересобираются и не заменяются.
Завершённый Pod команды `up-github-repository-scope-backup-compatible`
распознаётся только у exact Job `control-plane-migrate-20261114120000` после
положительного завершения всех контейнеров и проверки Job/Pod lineage,
service account, immutable image и spec. Это позволяет `inspect`/`handoff`
сохранить Job как evidence; неизвестная команда или ещё работающий Pod
по-прежнему закрыто отклоняются. Повтор DDL или удаление evidence не нужны.

Если stop выполнялся прежним executor, исправленный `backup-controller-maintenance-cli.mjs`
создаёт resume plan только при явном `--stopped-source-sha <SHA исходного stop>`.
`sourceSHA` остаётся исходным и связывает stop с миграцией; отдельный `executorSHA`
закрепляет чистый исправленный checkout для apply/status. Before/after owner SQL
hashes должны побайтово совпасть с исходными pins. Иной selector, изменённый SQL,
другой checkout при apply, чужой target/DB или отсутствие terminal cohort proof
закрыто отклоняются. Selector допустим только при создании resume plan; его
содержимое входит в exact approved plan hash. Старые планы и журналы не правятся.


`baseSchemaHeads` точно совпадает с неизменяемым seal исходной полной установки
042 либо043. `schemaHeadsBefore` отдельно требует043, `schemaHeadsAfter` —044;
их контрольные версии CP равны `20261113000100` и `20261114120000`.
Полный фактический predecessor catalog PostgreSQL проверяется до DDL;
исторический seal042 не доказывает прохождение043. Schema heads других сервисов
сохраняются. Профиль backup имеет отдельные ACL/catalog proofs и не получает
fallback к normal. Исходные source/lock/installation pins не переписываются под
видом нового полного релиза: новый cohort хранится в publication и journal.

Target закрепляет UID всех пяти Deployment. До планирования API уже должен
быть в maintenance с нулём replicas и положительным join. `stop` сначала
останавливает CP, затем остальные consumers и проверяет Pod descendants
каждого компонента. Перед DDL обязательны join всех writers и новый полный
owner drain. После DDL `handoff` требует terminal writer join, полный
postcondition044 и новый read-only owner drain; predecessor043 SQL повторно
не используется как postcondition. Drain SQL закреплён хешем accepted source и
включает integration effects, credential tests, repository bundles и config work.
При неизвестном исходе patch сначала выполняется `inspect`; UID/resourceVersion/
spec CAS и сохранённый journal предотвращают слепой повтор.

`resume` восстанавливает исходные replicas остальных четырёх компонентов, но
сохраняет API на нуле и выдаёт `gatewayMaintenance: true`. Это не готовность
пользовательского стенда: maintenance снимается отдельным штатным operator
переходом после проверки нового cohort и сохранённого preimage. Число replicas
API не угадывается. Во все фазы CLI можно передать явные `--kubeconfig` и
`--context`; пример выше сохраняет остальные exact inputs.
При повторном `resume` после запуска нового CP его outbox claim sessions
допускаются лишь при сохранённом resume intent, exact новом image и readiness
всех CP Pods. Первый запуск и `handoff` требуют нуля claims; остальные проверки
активной работы не ослабляются. Потерянный ACK запуска CP не вызывает второй patch.

Публичная проверка — `make test-control-plane-migration`: closed pins/cohort,
сохранение maintenance, full postcondition/drain, positive join, потерянный ACK,
подмена UID/source и регрессия043. Локальная оснастка не заменяет установленный
readback настоящих images, schema и пользовательского сценария.
Общий бюджет полного исторического набора CLI ограничен 1500 секундами; прежние
600 секунд исчерпывались до portable-проверок при продолжающемся последовательном
исполнении исторических профилей. Лимиты отдельных CLI-вызовов и production
maintenance не изменяются; таймаут набора по-прежнему означает неуспешную проверку.

### Следующий исправленный component profile

Refs #2025, #1977. Если прежний исправленный image уже установлен, optional
`--previous-component-image-profile previous-components.json` и
`--previous-component-image-profile-sha256 "$previous_component_profile_sha256"`
задают ровно один допустимый predecessor. Оба параметра требуют target component
profile и тот же full base release lock. Старый профиль проходит прежние byte,
immutable image/source, registry и schema checks; его components входят в target
set, а base source/image, schema heads и runtime engine совпадают.

`portable-release.sh`, `deploy-platform.sh` и `authority_registry.py
preflight-workloads` передают одинаковые pinned inputs. Wrapper копирует старый
JSON до первой проверки, повторно сверяет hash и использует snapshot при
последующих preflight/apply; после создания preimage сохраняет target profile,
base lock и predecessor profile рядом с render. Изменение исходного файла
не меняет snapshot. Private backup данных по-прежнему нужен отдельно.

Desired render строится только из target profile. Для live-readback разрешён
ещё exact predecessor, полученный штатным transform того же initial render.
Допустимы baseline/previous/target по целым Deployment при partial rollout;
смесь containers/annotations/env внутри одного Deployment не принимается.
Неизвестный image, sidecar/spec/provenance drift, неверные pins либо неполный
набор flags закрыто останавливают продолжение. Старая authority history и Jobs
не переигрываются, runtime должен оставаться пустым. Без этих опций прежний
контракт сохраняется: иной исправленный image не считается baseline.

Это допуск точного предыдущего состояния для продвижения к новой цели, а не
разрешение downgrade. Rollback всё ещё требует проверки schema/data compatibility
и отдельного pin. Preflight PASS не доказывает serving, warm или real turn.

Не применять к Job с неизвестным внешним эффектом; сначала reconciliation.
Rollback старого image допустим только после отдельной проверки схем/состояния,
не означает разрешения на schema downgrade. В приёмке отдельно записать build,
node pull, rollout/readiness и реальный функциональный прогон.

## Завершённые bootstrap Jobs после TTL

`ttlSecondsAfterFinished` может удалить завершённый Job вместе с Pod. Продолжение
частичного initial bootstrap сохраняет результат завершённых пяти Jobs: нельзя
создавать их заново только потому, что объекты исчезли из API. Точный список —
email migration, authority migration, control-plane migration, PostgreSQL runtime
credentials и broker bootstrap. Materializer и любые другие Jobs проверяются live.

Portable wrapper сохраняет `bootstrap-completion.json` в private preimage после
завершения пяти Jobs, до дальнейших зависимостей. Snapshot выполняет только чтение
Kubernetes и migration heads; receipt содержит cluster/namespace UID, Job UID,
точный fingerprint desired Job, seal observed spec и observed completion time.
Он не содержит Secret values и не выполняет SQL/bootstrap повторно. Без явно
выбранного receipt прежний preflight требует живые завершённые Jobs.

Для continuation/readback передать одинаковые параметры:

```bash
--bootstrap-completion-receipt "$receipt_file" \
--bootstrap-completion-sha256 "$receipt_sha256"
```

Wrapper проверяет private400/600 mode, владельца, единственную hardlink и exact
hash до snapshot. Receipt применяется только к этим пяти Jobs. Живой Job обязан
сохранить UID/spec и успешный terminal state; новый UID, active/Failed, другой
кластер/namespace, изменённый desired spec, неполный список либо неверный hash
закрыто отклоняются. Схемы БД читаются заново; authority history, fences, runtime
isolation и остальные readback/readiness проверки сохраняются.

| Этап | Источник полномочий / проверка | Результат |
|---|---|---|
| Install operator → capture | Kube context, пять live completed Jobs, exact spec и schema heads | Новый private receipt; повторный output не перезаписывается |
| Operator/CI → continuation | Exact receipt bytes, context/namespace UID, current schemas и live remnants | Только отсутствие уже завершённых пяти Jobs допускается без replay |
| Continuation → readback | Те же pins, обязательные остальные объекты/Jobs | Реальная готовность компонентов проверяется отдельно |

### Историческая сверка, если TTL уже сработал

Если live snapshot не был сохранён, нужен аудируемый импорт **доверенным install
operator**. Он отвечает за происхождение сохранённого успешного preflight report;
обычные пользователи платформы не управляют install state. SHA256 защищает
выбранные bytes от подмены, а не заменяет доверие к исполнителю исторической
проверки. При отсутствии доказанного прежнего completion оставить continuation
закрытым. Не генерировать success status и не восстанавливать Kubernetes Job.

`bootstrap_completion.py reconcile` требует exact private inputs: прежний
`resource-inventory.json` с пятью UID/seals, соответствующий `--inventory-render`,
`namespaces.json` из того же preimage и envelope сохранённого успешного preflight.
Для каждого JSON требуется отдельный SHA256. У envelope проверяются
`preflight_exit: 0`, `candidate_render_sha256` текущего render, закреплённые
`source_sha`/`source_archive_sha256` и `readback` со штатным
`WORKLOAD_BOOTSTRAP_RESUME_PREFLIGHT_PASSED`, `VERIFIED_NOT_REPEATED`,
`PRESERVED_NOT_REPLAYED`. Operator задаёт source/archive pins проверенного verifier.
При несовпадении source, report, context, namespace UID или Job spec импорт закрыт.
Текущие migration heads и сохранившиеся live Job UID/spec/status проверяются заново.

Команда имеет вид (все файлы private; SHA — точные 64-hex, source — 40-hex):

```bash
python3 tools/install/bootstrap_completion.py reconcile \
  --context "$context" --render candidate.yaml --output reconciled-completion.json \
  --inventory resource-inventory.json --inventory-sha256 "$inventory_sha256" \
  --inventory-render previous.yaml \
  --namespace-inventory namespaces.json --namespace-inventory-sha256 "$namespaces_sha256" \
  --verification verified-preflight.json --verification-sha256 "$verification_sha256" \
  --verification-source-sha "$verifier_source_sha" \
  --verification-archive-sha256 "$verifier_archive_sha256"
```

Результат помечен `RECONCILED_VERIFIED_PREFLIGHT`; прежнее completion time остаётся
`null`, поскольку оно не наблюдалось в этом импорте. Для его использования нужно
дополнительно явно передать `--allow-reconciled-bootstrap-completion` во все
continuation/readback callers. Полный набор исходных evidence хранится приватно;
receipt фиксирует их hashes. Это operator reconciliation прежней проверки и не
доказательство нового запуска Jobs или текущей готовности приложения. Capture
такого receipt требует privileged install workflow; доступ агента к project tools
не предоставляет доступ к install state.

Официальное поведение TTL: [Kubernetes Job TTL controller](https://kubernetes.io/docs/concepts/workloads/controllers/ttlafterfinished/),
[API v1.35 JobSpec](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/).

## Registry authority при первой установке и после частичного bootstrap

Историческая ревизия каталога в исходниках не является ревизией конкретной
установки. Для новой БД её первая публикация должна иметь revision1.
Опциональный `--authority-registry-configuration <json>` у renderer принимает
`{"schema":"kodex.authority-registry/v1","source_revision":1}`. Профиль меняет
только эту ревизию и provenance annotation, сохраняет targets/roles/generations.
Без опции прежняя ревизия каталога сохраняется. Deployment inputs владеют
ревизией: повтор сохраняет значение, последующие изменения каталога должны
проходить штатную монотонную rotation. Нельзя сбрасывать revision активной БД.
Для frozen application render доступен тот же pinned postprocessor:
`authority_registry.py render --render <yaml> --configuration <json>`.

На первой установке до запуска Control Center откройте в мастере исходный
каталог и нажмите «Проверить установку». При неизменном плане выберите «Этап
для продолжения» до проверки. Если издатель остановлен, а публикаций ещё
не было, выберите «Издатель остановлен до первой публикации». Если снимок
уже сохранён, а остальные компоненты ещё не запущены, выберите «Первая
политика уже опубликована». Нажмите
«Проверить продолжение». Мастер сначала сверит конечное состояние. Для
незавершённой установки он проверит выбранный этап без записи. После
сверки цели и этапа нажмите «Продолжить установку». Если подтверждение
отменено, изменений нет. При потере ответа начните со сверки состояния.
При отказе проверьте журнал, историю публикации и идентификаторы цели.
Мастер не останавливает издателя и не меняет исходный манифест.

Если миграции уже завершены, а первый publisher остановился до любого durable
authority effect, допускается отдельный `portable-release.sh --mode
resume-authority-bootstrap` с новым render SHA/context/private preimage.
До записи проверяются точные schema heads и completed job executable specs,
единственный owned publisher с replicas0 и завершёнными Pod, пустой runtime,
неизменные targets и0snapshot/0rotation при OPEN fence. Любое частичное durable
состояние требует отдельного существующего recovery protocol; этот режим его
не удаляет и не обходит. Publisher предварительно quiesce адресным решением
оператора с UID/RV/preimage, без удаления БД/PVC/keys.

Resume применяет только ConfigMap registry и publisher, ждёт bootstrap
projections и продолжает обычную цепь workloads/provider/materializer/RoleImage.
Миграции, database credentials и broker bootstrap повторно не запускаются.
Сохраняются UID/seal fencing, immutable images, подписи/mTLS и полный конечный
readback. После изменения schemas старый image не считается rollback.

Изменение уже owned ConfigMap/Deployment выполняется JSONPatch с обязательными
UID/resourceVersion tests после preimage seal check. Это позволяет продолжить
первый install после create/quiesce без принудительного захвата SSA fields.
Patch передаётся только через stdin; Secret этим путём не обновляется. Поля
data/spec заменяются точно по manifest, controller revision annotation
сохраняется; image/security/readback инварианты остаются прежними.
Downward API `fieldRef.apiVersion=v1` считается только закрытым API default,
изменённый fieldPath/API version не принимаются.

Server-side dry-run использует тот же CAS patch для существующих owned
ConfigMap/Deployment, а не несовместимый SSA preview. API defaults
`serviceAccount` принимаются только при точном совпадении serviceAccountName.
Неизвестные identities/поля или другой executable spec не становятся defaults.

Прежний `--disable-observability` сохраняет контракт exporters-only: он
выставляет OTEL_SDK_DISABLED, сохраняя monitors/alerts. Это также сохраняет
семантику bundled KODEX_DISABLE_OBSERVABILITY=true. Новый отдельный opt-in
`--disable-monitoring-resources` выбирается только установкой без Prometheus
Operator; установленные operator/CRD он не удаляет. Default профиль не меняется.


StatefulSet PVC templates при повторном apply сохраняются в точном API
представлении только после закрытой проверки всех исходных полей. API defaults
`apiVersion: v1`, `kind: PersistentVolumeClaim`, `volumeMode: Filesystem` и
`status.phase: Pending` учитываются при readback; другие значения не маскируются.
Это предотвращает SSA конфликт immutable/atomic volumeClaimTemplates после create.
Размер, storageClass, dataSource, accessModes, labels и неизвестные поля менять
таким продолжением нельзя. Dry-run и apply используют одну проверку, write сохраняет
UID/seal inventory fencing и resourceVersion. PVC/StatefulSet не пересоздаются,
force-conflicts не применяется. Изменения данных/хранилища требуют отдельной миграции.


Для admissionregistration.k8s.io/v1 ValidatingAdmissionPolicy/Binding write и
readback явно учитывают только defaults matchPolicy=Equivalent, пустые
namespaceSelector/objectSelector и resourceRules/excludeResourceRules.scope=*.
Это сохраняет atomic matchConstraints/matchResources при create→SSA без
force-conflicts. Полный spec и security annotations сравниваются закрыто:
другие selectors/scope, CEL, failurePolicy, validationActions и неизвестные поля
не считаются defaults. UID/seal/resourceVersion guards остаются обязательными.
CLI при отказе выводит только закрытый reason code; произвольный текст исключения,
payload и credentials не выводятся. Перед повтором apply сначала проверить весь
набор server-side dry-run, а не только первый ранее сломанный ресурс.


Authority projections ожидаются только для Secret references настоящих Pod specs
выбранного render: volumes/projected sources, env/envFrom, init containers и
imagePullSecrets. Глобальный catalog включает optional services; существование
seed Secret не означает наличие consumer. Неиспользуемый ключ optional component
не блокирует web-only. Для выбранных projections сохраняются все owner/generation/
required-key/allowed-key проверки; bootstrap и event-scoped фазы не объединяются.

Если initial authority snapshot уже опубликован, после остановленного failed apply
использовать отдельный `portable-release.sh --mode resume-authority-published` с
новым preimage. Readonly preflight требует точный registry revision1, тот же publisher
executable, пять завершённых bootstrap Jobs и schema heads, единственный publisher
Deployment и пустой runtime. В БД должны быть ровно одна rotation и один подписанный
снимок, связанные intent/source/predecessor и SHA registry, restore fence OPEN.
Publisher Ready ещё может ждать consumer readbacks. Resume не переписывает registry,
не перезапускает publisher, migrations или broker/credentials bootstrap; он проверяет
выбранные projections и продолжает workloads/materializer. После частичного старта
других Deployments этот initial resume закрыт: требуется отдельная reconciliation,
а не обнуление history или слепой повтор. Резервная копия данных обязательна отдельно;
metadata preimage не является rollback БД. Default protected профиль сохраняется.

## Продолжение частично запущенного initial graph

Все startup consumers, включая `role-image-builder`, создаются до ожидания
готовности control-plane. Их issuer/readback не зависит от готовности main
контейнера. Готовность builder по-прежнему требует его настоящие зависимости;
успешный readback не означает готовность сборки. До запуска email-bridge
установщик создаёт каноническую пустую `email-bridge-mailbox-projection`, только
если её ещё нет. Существующая mutable проекция принадлежит control-plane и
никогда не заменяется пустым bootstrap. Пустой список не означает настройку почты.

Опциональный `observability_profile.py --disabled` устанавливает
`OTEL_SDK_DISABLED=true` также для native sidecars (`initContainers` с
`restartPolicy: Always`); одноразовые init templates сохраняются. Для будущих
managed image-admission Jobs профиль монтирует content-addressed immutable
ConfigMap с производным canonical renderer через поддержанный
`IMAGE_ADMISSION_CONTROLLER_RENDERER_PATH`. Генератор меняет ровно SDK block
native authority issuer; остальные Job/PVC, identities, grants и security
context сохраняются. Перед выдачей YAML script проверяет SHA256 настоящего
штатного renderer в immutable image. Неизвестная версия закрыто отклоняется,
скрытого выполнения другой ревизии нет. Используются имеющиеся Bash/jq/awk/
sha256sum/cat; дополнительные parser/runtime пакеты в controller не требуются.
Parameter-owned label `kodex.dev/observability-profile: disabled` в
`ImageAdmissionPolicyParameters` разрешает ровно этот SDK env в CEL; label
самого Job не даёт такого разрешения. Подписи, mTLS, admission, probes и остальные
проверки остаются обязательными. Custom renderer нельзя молча заменить.
Без явного отключения observability исходный render полностью сохраняется.

### Продолжение запуска служб в мастере

Этот путь предназначен для первой установки после публикации полномочий.
Оператору нужны исходный каталог с правами `0700`, текущий доступ к
kubeconfig и CA той же установки, права на чтение ресурсов, проверку через
`pods/exec` в PostgreSQL и применение ресурсов поставки. Сохраните
`installation.json`, `preflight.json`, исходный манифест по пути из профиля
и три файла в `preimage` — `apply-started.sha256`, `candidate-render.yaml`
и `bootstrap-completion.json`. При замене исходных файлов, кластера,
пространства имён или параметров подключения продолжение закрыто.

1. В `./install.sh --desktop` откройте «Установка». Укажите исходные каталог
   и `installation.json`. В «Этап для продолжения» выберите вариант
   «Часть служб запущена» по таблице ниже. Смена варианта сбрасывает проверку.
2. Нажмите «Проверить установку», затем «Проверить продолжение». Мастер
   сверит исходный план и конечное состояние. Для уже готовой установки
   исправление пропускается. Для частичной проверяются первая публикация,
   начальные задачи, хранилища и рабочие нагрузки. До подтверждения записи
   в кластер нет.
3. Сверьте контекст, UID кластера и `kodex-system`, ревизию, число найденных
   Deployment, SHA-256 обоих манифестов и снимка ресурсов. Убедитесь, что
   выбранное исправление соответствует причине сбоя. Подготовьте актуальную
   отдельную резервную копию данных. Нажмите «Продолжить установку» и
   подтвердите план и наличие копии. По умолчанию выбрана отмена.
4. Дождитесь сообщения о завершении и проверке. При обрыве связи откройте
   прежний каталог и профиль, нажмите «Проверить установку» и «Сверить
   состояние». В каталоге `workload-resume` сохраняются намерение
   `intent.json`, журнал и созданные установщиком материалы `preimage`.
   В `preimage/reviewed-resource-inventory.json` хранится проверенный снимок
   до изменений. Рабочий `resource-inventory.json` обновляется в ходе запуска.
   Уже создание каталога блокирует повторную запись. Если результат
   неизвестен или намерение повреждено, сохраните файлы и проверьте
   состояние установки с оператором. Не удаляйте каталог для повтора.

| Вариант | Целевой манифест и ограничение |
|---|---|
| Без изменений | Точные байты исходного `preimage/candidate-render.yaml` |
| Доступ к Kubernetes API | `--repair-kubernetes-api-endpoints` применяет штатное преобразование трёх NetworkPolicy по адресам в исходном плане. Перед записью каждая политика должна совпадать с исходным или целевым вариантом |
| Чтение ключей шлюзом | `--repair-egress-secret-access` задаёт группу 10001 и `OnRootMismatch` для томов `egress-gateway`. Ключи и права файлов сохраняются |

Исправление формируется из исходного снимка. Загрузка произвольной замены
не предусмотрена. Если исправление уже есть в плане, выберите вариант без
изменений. Мастер сохраняет профиль наблюдаемости
(`--preserve-observability-profile`) и передаёт `--buildkit-runtime-profile
standard`. Другие изменения, в том числе сочетание исправлений, смена образов,
BuildKit, ClamAV и профиля песочницы, остаются отдельными операциями CLI.

Обе проверки используют `portable-release.sh --mode resume-workloads`,
`--previous-render`, `--previous-render-sha256`, целевой манифест и его SHA-256,
точный контекст, UID кластера и пространства имён и квитанцию начальных задач.
При `--resume-check-only` установщик возвращает
`WORKLOAD_BOOTSTRAP_RESUME_PREFLIGHT_PASSED` и `inventorySHA256`. Перед применением
мастер под блокировкой повторяет проверку и передаёт согласованный
`--expected-resume-inventory-sha256`. Установщик сверяет его с новым снимком
UID и содержимого ресурсов до первой записи. Замена ресурсов, неизвестный
результат начальных задач или неподтверждённое состояние уже существующего
Job материализации останавливают продолжение. Миграции и первая публикация
не повторяются.

### Условия продолжения частично запущенной установки

Если часть рабочих служб уже запущена, `resume-authority-published` закрыт.
Для `resume-workloads` нужен отдельный приватный каталог `preimage`.
Разрешены только воспроизводимые изменения выбранных штатных профилей.
Без `--preserve-observability-profile` установщик ожидает результат
`observability_profile.transform(previous, disabled=True)`. Переход на
BuildKit с вложенным пространством пользователей требует явного
`--buildkit-runtime-profile nested-userns`. Предварительная проверка сверяет
первую подписанную публикацию, ревизию 1 и хеш реестра, открытое разрешение
на работу, завершение пяти начальных Job и ожидаемые версии схем. В
`kodex-runtime` допускается отсутствие Pod или единственный Pod
`system-assistant-warm` в состоянии Pending. Обязательны образ из закреплённой
политики, штатные метки и ServiceAccount, три основных и два начальных
контейнера в ожидании. У них не должно быть imageID, перезапусков и
предыдущего состояния. Временные контейнеры запрещены.
Даже при отсутствии Pod PostgreSQL должен подтвердить отсутствие записей
в `runs` и `session_turns`. Состояние Pending возможно до публикации
первого runner в pull registry. Проверка не удаляет Pod и не объявляет его
готовым. Каждый существующий Deployment должен соответствовать исходному
или целевому варианту. Неизвестная служба или отклонение исполняемой
конфигурации блокируют продолжение. Для изменения политик применяются
условная запись с проверкой UID и resourceVersion и полная сверка результата.

Resume не повторяет migrations, bootstrap credentials, broker setup либо authority
publication. Если materializer Job уже существует, проверяются его exact spec и
результат; active Job дожидаются, completed используют, failed требует отдельной
reconciliation. Неизвестный внешний эффект не разрешает delete/recreate/retry.
Перед продолжением обязателен отдельный актуальный backup данных. Старый image
и metadata preimage не гарантируют безопасного отката схемы. После restart снова
проверить API/login и настоящий runtime turn/tool/resume; Ready Pod этого не доказывает.

Для уже применённого publisher image plan новый чистый descendant executor может
выполнить только `authority-publisher-image.mjs status --predecessor-executor-sha
<exact-old-sha>` с прежними `--plan`, `--evidence`, `--kubeconfig` и `--context`.
Прежний checkout должен оставаться чистым на закреплённом SHA; Git ancestry
проверяется до readback. Journal сохраняет исходный header и отдельную запись
`READBACK_EXECUTOR`; plan, image, UID, node proof и исходный mutation authority
не переписываются. Флаг запрещён для `nodes`, `plan` и `apply`. Этот readback
не повторяет patch и не заменяет проверку нового deployment/native runtime.

Закрытая нормализация API defaults допускает только пустые `command/args`,
пустой `emptyDir.medium` и `fieldRef.apiVersion=v1` в обычном и projected downward
API. Непустой аргумент, другой medium/fieldPath/version, дополнительный source
или неизвестное поле не являются defaults и закрывают exact readback.

| Этап / actor | Авторитетное состояние и допуск | Эффект и потерянный ответ |
|---|---|---|
| Operator: plan/preflight | Exact render SHA/context, initial signed history, schema/jobs, before/after executable | Только SELECT/get/server dry-run; отказ не разрешает apply |
| Runtime пуст | Первая публикация подтверждена, таблицы runs и session_turns пусты, остальные условия выполнены | Продолжение без создания бизнес-хода |
| Initial warm Pending | Exact image/spec identity, все контейнеры никогда не стартовали, runs/turns пусты | Pod сохранён; первый pull/start выполняет штатный controller после публикации |
| Warm работал, есть бизнес-история или неизвестный Pod | Initial-resume недопустим; неполный status также закрыт | Нет удаления, cancel, retry или нового grant; требуется отдельный lifecycle действующего исполнения |
| Проверка недоступна либо потерян ответ apply | Отсутствие доказательства не является пустым runtime | Остановка и readback; эффекты не повторяются вслепую |
| Installer: bootstrap seed | Named CP-owned mutable Secret, канонический пустой payload только при отсутствии | Create-only; после ошибки readback; существующее поколение не обновляется |
| Installer: profile assets/workloads | Git-owned exact render, fenced inventory UID/seal/RV, parameter-owned opt-in | Exact CAS/create, readback; неизвестный исход требует reconciliation |
| Issuer/publisher: activation | Настоящие consumer attestations, signed snapshot и OPEN fence | Штатный durable authority protocol; установщик не подделывает readback/activation |
| Installer: materializer | Exact Job spec и его Kubernetes status | Existing active/completed не пересоздаётся; Failed/UNKNOWN требует разбора receipt |
| Operator: restart/приёмка | Images/schema/config pins, role/API/runtime receipts и данные | Адресный restart и реальная проверка; старый image не откатывает migration |

Installer repair не создаёт бизнес-событий от имени приложения: его журнал —
private preimage/inventory и readback. Прикладные consumers сохраняют собственные
штатные events, grants и lifecycle receipts; repair не переигрывает их операции.

## Опциональный BuildKit в nested user namespace

По умолчанию `buildkit_runtime_profile.py --profile standard` ничего не меняет.
В некоторых nested Kubernetes/runc средах `privileged: true` заставляет sandbox
создать sysfs в network namespace, которым его user namespace не владеет.
Ошибка возникает до запуска прикладного контейнера; bind `/sys` в нём не исправляет
создание sandbox. Обсуждение runtime:
[runc #5309](https://github.com/opencontainers/runc/issues/5309).

Для такого контура отдельно материализовать
`python3 tools/install/buildkit_runtime_profile.py --render <yaml> --profile nested-userns`
и закрепить новый render SHA. Изменяется только точный `kodex-buildkit/buildkitd`
с прежним pinned image и `hostUsers: false`: вместо privileged назначаются
namespace capabilities ALL, `procMount: Unmasked`, Unconfined seccomp/AppArmor и
разрешённый privilege escalation внутри mapped namespace. Это доверенный build
daemon, чей стандартный privileged режим уже снимает эти ограничения; профиль
не предназначен для сотрудников, agent runtime или произвольных workload.
Неподдержанная custom security context закрыто отклоняется. Host namespaces,
Kubernetes token, доступ к чужим credentials, сетевые политики, mTLS и image
admission не расширяются. Дополнительных hostPath/volumes профиль не создаёт.

До применения проверить bounded synthetic sandbox на целевых nodes: mapped UID,
readonly sysfs, Pod cgroup limits, отсутствие credentials/сети. Это не заменяет
проверку настоящего buildkitd, Dockerfile RUN, push, materialization/admission,
RoleImage и restart. Не использовать `hostUsers: true` или `noProcessSandbox`
как запасной путь. Для partial bootstrap дополнительно передать явный профиль
в resume-workloads; одного label в candidate недостаточно для допуска delta.

Существующий `batch/v1 CronJob` обновляется через тот же закрытый реестр typed
UID/resourceVersion CAS, что и прочие поддержанные mutable resources. Это сохраняет
exact template при atomic fieldRef defaults и прежнем Update field manager,
не требуя force-conflicts. До dry-run и apply проверяются owner и inventory seal;
после записи — полный CronJob spec с закрытой нормализацией defaults. Schedule,
suspend, concurrency/history policy и service identity входят в проверку.
CronJob не удаляется/не пересоздаётся; существующие Jobs и их effects не меняются.

### Kubernetes API до и после DNAT

Переносимый render сохраняет точный Service host CIDR/TCP443 и endpoint host CIDRs/
ports для девяти зарегистрированных API clients. Control plane и secret broker
тоже читают/публикуют Kubernetes resources. Default Service route publisher
заменяется согласованным Service route из остальных clients. Выход на весь CIDR
или произвольный порт не используется; CA/hostname, RBAC и service identity прежние.
Семь endpoint anchors должны совпадать, шесть Service anchors — также; неизвестный
selector/policy, неоднозначность, subnet/except/UDP/дубликаты закрывают repair.

Для точного partial initial bootstrap опциональный флаг
`--repair-kubernetes-api-endpoints` добавляется только к `resume-workloads`.
`kubernetes_api_profile.py --render <protected-file>` воспроизводит тот же delta:
endpoint rule двух clients и Service rule publisher; остальные ресурсы неизменны.
Guard сравнивает весь candidate с предыдущим render, штатными optional SDK/BuildKit
transformations и этим явным repair. History/schema/completed Jobs, UID/inventory
fencing, preimage и empty runtime по-прежнему обязательны. Три NetworkPolicy
применяются до ожидания control plane; typed CAS сохраняет UID/resourceVersion и
проверяет весь policy/annotations после записи, без force-conflicts/пересоздания.
Это не общий произвольный network patch или разрешение повтора unknown effects.

При прежнем ProgressDeadlineExceeded сначала подтвердить причину и фактическое
состояние всех consumers. Новый guarded resume требует отдельной сверки частичной
попытки и свежего backup/preimage. HTTP401 unauthenticated probe подтверждает лишь
TLS/маршрут; это не проверка application permissions или успешный вход.

### ClamAV на локальном RWO storage

Явный `--clamav-storage-profile node-local-rwo` у renderer, portable delivery и
`deploy-platform.sh` создаёт отдельный `clamav-database-local` с ReadWriteOnce.
Scanner и единственный updater используют этот claim; антивирусный verdict,
обязательная проверка артефактов, TLS/egress и расписание updater сохраняются.
Все потребители этого тома размещаются на узле, выбранном storage provisioner:
это локальный тестовый профиль без обещания доступности при потере узла.
По умолчанию сохраняется `shared-rwx`; смена профиля требует явного параметра.

Профиль не изменяет accessModes существующего PVC и не переносит его данные.
`resume-workloads` допускает только точное преобразование закреплённого render,
проверяет опубликованную authority revision, receipt миграций и пустой runtime,
создаёт новый claim до workloads. Старый pending claim можно удалить отдельно
только после проверки ownership, отсутствия volumeName/Bound и потребителей;
для занятого тома требуется отдельное решение о данных.
`--preserve-observability-profile` у `resume-workloads` сохраняет уже
закреплённый профиль наблюдаемости побайтно на уровне структуры render вместо
повторного применения disabled overlay; любые дополнительные изменения этой
области по-прежнему отклоняются сравнением полного ожидаемого render.
Семантика проверена через Context7 по документации
[Kubernetes PersistentVolume access modes](https://kubernetes.io/docs/concepts/storage/persistent-volumes/#access-modes)
и [WaitForFirstConsumer](https://kubernetes.io/docs/concepts/storage/storage-classes/#volume-binding-mode).
Для первой установки профиль также материализует отдельный Job из точного
CronJob template с именем по digest. Delivery проверяет готовность egress gateway
и завершение этого Job до ожидания control-plane: пустой новый том получает
подписи без ожидания очередного шестичасового расписания. Повтор проверяет
существующий Job и его результат, не подменяет образ или verdict. Факт Ready
PVC не доказывает успешное сканирование.

### Опциональный ClamAV

`render-web-only.sh --clamav-mode enabled|disabled` сохраняет enabled по умолчанию.
При enabled прежние scanner/updater, freshness check и поведение scan-required
операций не меняются. Значение явно передаётся также в portable-release/deploy-platform
и resume-workloads; несогласованный flag/render закрыто отклоняется.

Disabled снимает только CP sidecar skill-scanner и его четыре volume dependencies,
приостанавливает clamav-db-updater и устанавливает replicas0 у clamav-egress-gateway.
ConfigMap/ServiceAccount/network configuration остаются неактивной конфигурацией для
повторного включения. Новый disabled install не создаёт clamav-database PVC. Уже
существующие PVC/PV и файлы не удаляются: installer не выполняет prune этих данных.
Текущая короткая updater Job не пересоздаётся/не повторяется; suspend не обещает
отмену уже начатого эффекта. Режим виден в annotation kodex.dev/clamav-mode.

Это отключение scanner dependency, а не разрешающий scanner stub. По умолчанию
artifact upload/skill validation paths при недоступном socket возвращают
Unavailable/ERROR. CLEAN и malware verdict не создаются без проверки. Без отдельного
явного режима обычных файлов ниже их приёмка остаётся BLOCKED. SBOM, image vulnerability admission, подписи, mTLS/JWS и остальные gates
не отключаются этим профилем. Не называть disabled успешным antivirus smoke.

Для включения заново отрендерить canonical source с enabled, обеспечить актуальные
подписанные базы и пройти штатную проверку scanner freshness/clean/infected. Попытка
включить уже обрезанный disabled render без canonical source отклоняется. При
partial initial bootstrap explicit disabled mode допускает только этот typed delta
поверх прежних SDK/BuildKit/API profiles; images/schema/history/Job guards прежние.

### Опциональный AppArmor-профиль provider runtime (#2027)

На узлах, где unprivileged user namespace требует именованного AppArmor-профиля,
renderer принимает `--provider-apparmor-profile kodex-provider-runtime`. Профиль
`infra/apparmor/kodex-provider-runtime` должен быть установлен штатным способом
на каждом допустимом runtime-узле; container runtime и kubelet должны подтвердить
поддержку AppArmor. Предварительно проверить именно UID/provider image и user
namespace выбранного выпуска, без credentials и внешней сети. Этот флаг не
устанавливает профиль на хост и не исправляет node prerequisites.

Опция независима от Codex/OpenCode. Без флага render сохраняет прежнее поведение.
Явный пустой аргумент `--provider-apparmor-profile ''` выбирает прежнее отсутствие
именованного профиля через новую runtime-проекцию; это не отключение bubblewrap,
user namespace, image admission, mTLS/JWS или остальных security boundaries.
Произвольные имена профилей, `Unconfined` и `RuntimeDefault` здесь не принимаются.

Источник image admission остаётся неизменным: immutable ConfigMap
`kodex-image-admission-policy`, его hash, typed parameters, image Jobs и authority
history не переписываются. Renderer создаёт отдельный immutable ConfigMap с тремя
полями `nodeReadbackImage`, `roleRuntimeContractRevision`, `providerAppArmorProfile`.
Имя/hash связывают эти данные с исходным image-policy SHA. Только runtime admission
binding и существующий env runtime-controller ссылаются на новую проекцию.
Registry overlay пересчитывает её anchors после изменения source registry.
Общие image/tag, replicas, sidecars и admission expressions этим флагом не меняются.

Для fresh install передать опцию renderer и тот же явный аргумент установщику.
Для initial `resume-workloads` она также входит в exact predecessor comparison.
После опубликованного bootstrap не запускать заново прежнюю failed install:
адресный maintenance-переход выполняется отдельной точкой входа:

```bash
python3 tools/install/provider_sandbox_profile.py \
  --render /protected/candidate.yaml --profile kodex-provider-runtime
python3 tools/install/provider_sandbox_transition.py plan \
  --kubeconfig /protected/kubeconfig \
  --context example-context \
  --previous-render /protected/previous.yaml --previous-render-sha256 <sha256> \
  --render /protected/candidate.yaml --render-sha256 <sha256> \
  --state-directory /protected/profile-operation
```

Сначала скопировать предыдущий pinned render в candidate; преобразователь меняет
только candidate. Закрепить оба SHA после преобразования. Для завершённых bootstrap
Jobs, удалённых TTL, передать предусмотренный completion receipt с SHA; исторический
reconciled receipt требует отдельного существующего opt-in. У оператора должны быть
штатные Kubernetes/DB полномочия и защищённый каталог0700; receipts/preimage0600.
Не передавать пароль PostgreSQL или provider token в командной строке.

После backup и проверки плана назначить короткое окно без запусков, расписаний и
webhooks. Смена Pod UID runtime-controller может пересоздать installation warm Pod;
проверять отсутствие активных turns/leases, а не только Ready Deployments.
`apply` с теми же аргументами и `--maintenance-confirmed` допускает только три
объекта, сохраняет preimage и сверяет UID/resourceVersion. Обычные runtime Pods,
active/unknown leases, queued/running/cancelling runs и running nodes закрывают
переход. Никакие пользовательские runs или credentials оператор не создаёт.

SQL maintenance transaction берёт фиксированные SHARE locks на runs/run_nodes/
runtime_leases и transaction advisory lock. Новые claims/записи ждут окончания
окна либо получают свой штатный timeout. Обновление блокировки идёт каждые2s,
SQL statement ограничен5s, ожидание idle-сессии30s, продление — максимум240s.
Перед каждой Kubernetes mutation проверяется живая сессия и запас25s для HTTP CAS
с пределом20s. Controller rollout ожидается максимум120s. Нельзя бесконечно
продлевать maintenance или повышать бюджеты для обхода неизвестной причины.

PostgreSQL и Kubernetes не образуют атомарную транзакцию. Уже отправленный API
write может завершиться после потери SQL-соединения; обещания отмены такого эффекта
нет. Любая ошибка оставляет `RECONCILIATION_REQUIRED`, не запускает rollback и не
повторяет create. Сначала вызвать `readback` с прежними pins/state-directory,
проверить UID/spec и состояние controller, затем при необходимости отдельно
`apply --resume --maintenance-confirmed`. Readback desired resources после потери
ответа не объявляет непрерывность прежней блокировки доказанной; receipt сохраняет
все attempts. Новый resume заново получает maintenance lock. Успешный повтор apply
не меняет ресурсы и не перезапускает controller.

| Сценарий | Владелец состояния / переход | Ожидаемый результат |
| --- | --- | --- |
| Опция не задана; Codex/OpenCode | Renderer → прежний manifest | Побайтово прежние resource values |
| Явный профиль | Operator → projection → runtime binding/RC → provider Pod | Exact три объекта; image policy/history прежние |
| Активный/чужой workload, drift/другой UID | Live cluster/DB → preflight/fence | Отказ до нового write |
| Потеря fence между чтением и записью | SQL backend → per-write gate | Новая mutation запрещена |
| Потерян ответ create/последнего patch | API effect → private receipt → readback | Unknown outcome; без слепого повтора |
| Resume/deadline/отмена | Operator → fresh fence или закрытый отказ | History сохраняется; timeout не даёт authority |
| Повтор успешного apply | Cluster + завершённый receipt | Без новых эффектов |
| Возврат к пустому профилю | Новый pinned candidate + отдельный maintenance | Forward config change; прежняя projection не удаляется |

Проверки: `make test-web-only-release` включает pure transform и synthetic CAS/
recovery; `make test-provider-sandbox-native` запускает одноразовый pinned
PostgreSQL18 в Docker без сети и проверяет реальные lock/heartbeat/backend-loss.
Эти проверки не доказывают работоспособность AppArmor на целевых узлах или turn
установленного provider. После apply отдельно подтвердить именованный профиль
provider-runtime, прежние security contexts остальных двух контейнеров warm Pod,
readiness, настоящий turn/tool/resume и отрицательный путь.
Откат приложения/схемы не входит в этот профиль; migrations не повторяются.

Для forward upgrade существующая mailbox projection проверяется через
`email_projection.py --existing-only`: seed Secret не нужен, опубликованный
payload не изменяется. Отсутствующая, immutable либо чужая проекция блокирует
upgrade без create/write. Штатная новая установка по-прежнему требует canonical
empty seed и использует create-only bootstrap с readback после потерянного ответа.

ImageAdmissionPolicyParameters имеет immutable spec. Для нового spec portable
upgrade требует остановленного admission controller, terminal managed Jobs и
отсутствия managed workspace PVC. Owned binding сохраняет parameterNotFoundAction
Deny и validationActions Deny на протяжении замены. Прежний объект удаляется
по UID/resourceVersion preconditions, foreground disappearance подтверждается,
затем foundation создаёт ровно один successor с exact spec readback. Потерянный
ответ требует reconciliation, force-conflicts не применяется. Preflight проверяет
эти guards и create --dry-run=server с generateName; он не пытается обновить
immutable spec. При неизменном spec metadata сохраняются через fenced CAS.
Server preflight проверяет custom resources уже served API, исключая только
ещё не установленные API.

Для проверки `/assistant/readyz` текущего runtime-controller leader доступен
явный флаг `--assistant-readback-transport api-proxy|port-forward` у
`portable-release.sh` и `deploy-platform.sh`. По умолчанию используется прежний
Kubernetes API Pod proxy. Если этот маршрут недоступен в выбранном CNI/egress
профиле, `port-forward` проверяет тот же endpoint через кратковременный
операторский канал Kubernetes с bind только `127.0.0.1` и случайным локальным
портом. Нужны штатные права оператора на чтение Pod/Lease и `pods/portforward`;
RBAC, NetworkPolicy и TLS Kubernetes не изменяются. Автоматического fallback нет.
До и после HTTP204 проверяются точный UID готового Pod и текущий holder Lease.
Redirect, чужой leader, неизвестный ответ и отказ канала закрывают проверку;
процесс всегда завершается и join-ится. Готовность не заменяет turn/tool/resume.

Composite bootstrap completion receipt передаётся во все вложенные readback
вызовы. После штатного TTL старые completed bootstrap Jobs могут отсутствовать:
точные исторические эффекты и актуальная schema подтверждаются квитанцией.
Заключительная проверка не должна терять её или повторно создавать bootstrap.


### Переход036→037 и backup reader

Forward update037 (`20261109000100`) использует обычную Goose-миграцию.
Operator сохраняет source/render/schema pins, прежние bootstrap receipts и
подтверждает новый migration Job/Pod. Исторические миграции не переписываются.

Перед обновлением проверяются версия036, owner затронутых таблиц,
доступность proof watermark, отсутствие объектов037 и незавершённой работы.
Количество уже выданных backup SELECT не фиксируется снимком каталога:
безопасный SELECT на подмножестве таблиц не меняет смысл миграции.
WRITE, grant option, посторонний grantor и membership backup reader
отклоняются. Режим `backup` дополнительно требует штатную backup identity.

После миграции readback037 проверяет её колонки/defaults, CHECK, функции,
triggers, owner/ACL и watermark. `backup` дополнительно требует SELECT на
явно перечисленных таблицах. Ответ имеет профиль `INTEGRATION_RESOURCE_POLICIES_V2`
либо `INTEGRATION_RESOURCE_POLICIES_BACKUP_V2`; это проверка условий и результата
текущей миграции, а не аттестация всего исторического каталога PostgreSQL.

`restore-workspace-backup-acl` на037 сохраняет проверку maintenance identity,
idle workspace boundary и известного schema head. В одной транзакции он
проверяет текущие объекты и возвращает только штатный SELECT и default SELECT.
Временного REVOKE для подгонки под schema snapshot больше нет. Ошибка откатывает
всю транзакцию; неизвестный результат сначала выясняется readback.

Квалификация включает disposable upgrade, повторный `up`, свежую установку,
реальные `pg_dump`/`pg_restore` и функциональные owner-тесты персональных прав,
согласований и recovery. Регрессии прежних workflow/SSH исполняются отдельными
тестами и не копируются в каждую новую проверку установщика. Команды:

```bash
bash scripts/tests/control-plane-postgres-test.sh --integration-resource-policies-upgrade
bash scripts/tests/control-plane-postgres-test.sh --integration-resource-policies-fresh-install
bash scripts/tests/control-plane-postgres-test.sh --integration-resource-policies-owner
```

Изменение embedded restore SQL меняет исполняемый control-plane CLI: требуется
новый immutable image. Прежняя сборка не получает исправление от обновления
installer scripts. Результат проверок не означает выполненный rollout либо
безопасность возврата к старому image после forward migration.

### Обычные файлы без антивирусной аттестации

Для явно согласованного профиля без AV передайте `--artifact-antivirus-mode disabled`
в render, portable release и deploy; у workload-resume тот же параметр. Default `required`
сохраняет прежний закрытый отказ. `--clamav-mode disabled` самостоятельно никогда не
разрешает непроверенные файлы. Оба флага независимы: антивирус можно оставить работающим,
но отключить именно его обязательность для обычных файлов только явным выбором.

Параметр материализуется как `CONTROL_PLANE_ARTIFACT_ANTIVIRUS_MODE=disabled` у CP.
Flags/render mismatch, неизвестное значение и повторный/secret-backed env отклоняются.
Не редактировать работающий Pod вручную. Использовать совместимые pinned CP/API/PWA
после миграции `20261110000100_artifact_optional_antivirus.sql`.

Проверка: загрузить допустимый текст, получить `NOT_SCANNED`, скачать exact revision с
исходным SHA-256; закрытый/активный формат не должен стать доступным. Завершить сотрудника
с обычным result-файлом и передать его следующему execution через finalized AttachmentSet.
Проверить предупреждение в истории/выборе файла и отсутствие повторного артефакта при replay.
Skills, avatars, executable bundles и структурированный workflow evidence требуют реальный AV;
это не полный workflow/PDLC smoke. В required режиме проверить отказ без scanner.

Возврат: canonical render `--artifact-antivirus-mode required` и работающий scanner с
актуальными подписанными базами. Исторические NOT_SCANNED не меняются и не становятся CLEAN.
Не выполнять down и не возвращать старый binary после появления новых receipts: безопасный
вариант — совместимый текущий binary/schema с required policy. Backup/restore определяется
обычной политикой владельца установки; этот профиль не добавляет постоянных dumps.

Не менять artifact admission policy посреди активных execution/prepared intents: закончить либо
штатно остановить их до apply. Повтор незавершённого prepared intent после смены policy может
вернуть conflict, а не переаттестовать или повторно записать объект. Migration profile
`artifact-optional-antivirus` проверяет exact037 и отсутствие активных effects, применяет только
forward038 и читает его postcondition. Специальный backup ACL/profile для этой миграции не нужен.


## Приостановка новых запусков

В «Администрировании» администратор организации установки может включить
«Режим обслуживания». Режим хранится в Control Plane и переживает перезапуск.
Уже принятый запрос с прежним ключом и тем же телом сохраняет квитанцию.
Пока действует режим, новые запросы на запуск и первые попытки из очереди
ждут открытия допуска. Ранее начатая работа может завершиться штатно,
включая решение по согласованию и внутренние шаги того же запуска.

До и после приостановки панель показывает, сколько запусков уже получили первую аренду исполнения
и сколько ждут её. Перед подтверждением панель обновляет счётчики. Они помогают оценить нагрузку, но не гарантируют, что очередь останется неизменной. Если запуск требует решения или отмены, можно открыть
его обычную страницу. После восстановления допуска очередь продолжает
работу с сохранённых записей. Расписания обрабатываются штатным планировщиком.

Кнопка «Проверить состояние» повторяет только чтение. При обрыве связи
Control Center скрывает команды, версию и счётчики до сверки. При временной
недоступности шлюза проверка выполняется автоматически с увеличением интервала
до 30 секунд. После отказа в доступе автоматический опрос прекращается.
Если ответ на переключение потерян, панель заново читает состояние установки.
Перед новой командой сверьте режим. Пока основной API закрыт, эта проверка
не подтверждает состояние служб или завершение отдельного этапа выпуска.

Перед установкой другой версии оператор выполняет проверки применимости
миграции, готовности зависимостей и внешних эффектов из плана обновления.
Панель управляет приёмом работы, а применением релиза управляет установщик.

## Закрытие API при согласованном обновлении компонентов

`tools/release/component-api-maintenance.mjs` выполняет `plan/apply/status`
для exact `control-api-gateway` Deployment; `component-api-traffic.mjs` — для
его Service. Это ограниченный период недоступности API, не zero-downtime rollout.
Оба используют один private `kodex.portable-runner-target/v1` с точными
cluster/namespace/installation UID, хешем installation data и явно перечисленными
Deployment/Service UID. При обновлении authority в том же target перечислены
control-plane, publisher и registry ConfigMap. Права и соседние ресурсы не меняются.

| Переход | Предусловие | Эффект и подтверждение | Ошибка / повтор |
| --- | --- | --- | --- |
| API `close` | Ready Deployment, исходные UID/RV/spec | Только replicas=0 и owned annotation; `CLOSED` после observedGeneration, нулевых counters и положительного join всех API Pod/контейнеров | Оставшиеся writers удерживают `CONVERGING`; lost ACK → `status`, без слепого повторного PATCH |
| Service `isolate` | Private close journal и свежий `CLOSED` | Только дополнительный nonce selector и annotation; `ISOLATED` после отсутствия всех EndpointSlice addresses и matching Pod | Terminating/not-ready адрес тоже блокирует; чужой UID/spec закрыто отклоняется |
| Обновление / API `open` | Обязательный fresh Service isolation proof, новая совместимая cohort проверена | Open-plan закрепляет **текущий** spec; восстанавливаются только сохранённые replicas. `OPEN` требует полного serving inventory, точных template/volumes и ready image digests | Старые image/template не восстанавливаются; пустой inventory при Ready counters не даёт `OPEN` |
| Service `restore` | Ready API, тот же isolation receipt; authoritative policy106 `RETIRED`, все16 readers, fresh owner status не старше30с | Возвращается исходный selector без изменения ports/IP; `RESTORED` — только spec readback | Старый completed Job не заменяет новый DB read. `RESTORED` не означает business E2E; нужен обычный live сценарий |

Публичные команды требуют `--kubeconfig /absolute/path --context <exact-context>`.
`plan --action close|open --target <private-target> --plan <private-plan>`
создаёт план Deployment; для `open` дополнительно нужны `--closed-plan`,
`--closed-evidence`, `--isolation-plan` и `--isolation-evidence` как при plan,
так и apply/status. Traffic-plan использует `--action isolate|restore` и всегда
те же `--closed-plan/--closed-evidence`; `restore` также требует
`--isolation-plan/--isolation-evidence`. Для restore-plan/apply также обязательны
`--authority-plan/--authority-evidence` исходной ротации и
`--authority-status-plan/--authority-status-evidence` нового completed status Job.
Общий `readCatalogAuthorityTerminal` повторно читает exact Job/Pod/logs/registry/
publisher и owner `RETIRED`; helper не создаёт status Job скрыто. Если прошло30с,
выполнить новый штатный status и подготовить новый restore-plan. `apply` принимает `--plan`,
`--evidence` и точный `--approved-plan-sha`; `status` — plan/evidence без approval
и не повторяет изменения. Traffic apply/status сохраняют ссылки на close receipt,
а restore — на isolation receipt. Исходники исполнителя должны быть чистыми
и совпадать с SHA плана. После неопределённого исхода сначала выполняется status
того же плана; смена target/source требует нового адресного плана.

Authority transition вызывает общий `requireClosedAPIAdmission` перед изменением:
либо API действительно остановлен, либо подтверждены прежний positive join,
текущая изоляция Service и пустые endpoints. Исторический close receipt сам
по себе не разрешает следующую операцию. Policy revision и durable source revision
остаются отдельными величинами; нельзя открывать пользовательский Service до
обязательных reader receipts/retirement. Пустой EndpointSlice не завершает старые
TCP sessions, поэтому isolate создаётся только после positive API join.
Протокол не защищает от параллельного привилегированного оператора, сознательно
меняющего те же объекты; такой drift закрывает дальнейшее выполнение.

`make test-component-api-maintenance` проверяет настоящие CLI на synthetic
Kubernetes transport: close/isolate/open, отказ restore без retirement, чужой target,
stale CAS, скрытые writers, потерю ACK и сохранение нового image при открытии.
Положительный restore с настоящим owner status проверяется вместе с authority
delivery unit; отдельный model proof его не заменяет. Это локальная квалификация,
не доказательство установленного rollout. Через Context7 проверены официальные
[Service selectors](https://kubernetes.io/docs/concepts/services-networking/service/)
и [EndpointSlice conditions](https://kubernetes.io/docs/concepts/services-networking/endpoint-slices/):
terminating endpoints могут ещё участвовать в маршрутизации; проверять только
`ready=false` недостаточно.

## Git в образе integration-gateway

Для Alpine3.23 закреплён `git=2.52.1-r0`: прежний2.52.0-r0 больше не
доступен в текущем APKINDEX и останавливает fresh build. Версия проверяется
также runtime-тестом. Digest базового Alpine сохраняется, неподписанные
пакеты, edge repository и плавающий диапазон версий не добавляются. Проверены
через Context7 правила [apk pinning](https://wiki.alpinelinux.org/wiki/Alpine_Package_Keeper)
и официальный APKINDEX веткиv3.23/main/x86_64, source commit пакета
`2f20de3527863b1b84f620fefe687921498e7240`. Фактическая OCI-сборка и runtime
readback остаются отдельными обязательными проверками candidate.

## Проверка связи при обслуживании из Control Center

Для установки с собственным SSO Kodex, одним адресом и управляемым TLS в профиле
установки версии 1 можно указать `"maintenance_channel": true`. По умолчанию
профиль выключен. При другом способе входа или внешнем завершении TLS проверка
отклонит этот вариант. Канал использует тот же публичный адрес, обязательную
проверку входа на Traefik и отдельный сервер с взаимной проверкой сертификатов.
В поставку входят реплики с начальным количеством 0, точный образ интерфейса
из поставки и отдельный маршрут `/maintenance/v1/check`. Роль Control Plane
позволяет изменять только число реплик и проверочный файл этого канала.

Откройте «Администрирование», сверьте число активных и ожидающих запусков.
При включении обслуживания приостанавливается допуск новых заданий. После
подтверждения режима Control Plane подготавливает проверочный файл и запускает
сервис. Дождитесь сообщения о подтверждённой связи. Если подтверждения нет,
оставьте основной API доступным. Сверьте выдачу сертификатов, готовность
реплики, маршрутизацию SSO и соответствие профиля установленной версии.
После выключения обслуживания проверьте возобновление допуска, остановку
реплики и очистку проверочного файла. Не накладывайте исходную конфигурацию
с нулём реплик поверх активного окна обслуживания.

Проверка подтверждает независимый путь связи с текущим окном обслуживания.
Она не даёт разрешения изолировать API, выполнять миграции или восстанавливать
базу. При потере связи с основным API открытая панель продолжает проверять канал,
скрывает устаревшие сведения и повторяет чтение состояния без повторной записи.
До восстановления основного API новая вкладка не получит права администратора.

Вкладка, в которой вы включили обслуживание, автоматически переходит на сервис
после проверки связи с подтверждённой версией окна. При отмене подтверждения,
потере квитанции или смене версии такой переход не выполняется. После возврата
на основной канал, в другой вкладке или после перезагрузки можно выбрать
«Перейти на сервис обслуживания».
Панель повторно сверит окно и права через отдельный маршрут. После успешной
проверки отображается кнопка «Вернуться на основной канал». Можно проверить
службы и, с правами владельца, запустить создание копии базы. Снять режим
обслуживания можно только после возврата на основной канал.

При ответе 502, 503 или 504 на чтение состояния панель может переключиться
автоматически. Она продолжит проверять основной маршрут и вернётся, когда
получит свежий ответ. Ошибка доступа не запускает переключение. После
перезагрузки требуется успешное подтверждение сеанса. Если сам шлюз выключен,
сервис отвечает на проверку связи, а принятые заявки продолжает выполнять
исполнитель установки.

Отдельный маршрут обслуживает три операции через тот же Control API Gateway.
GET /maintenance/api/v1/administration проверяет текущее право чтения.
POST /maintenance/api/v1/administration/backups и
POST /maintenance/api/v1/administration/availability передают подтверждённые
заявки со штатными проверками прав, CSRF и версии. Повтора через другой маршрут
нет. Профиль требует ConfigMap control-maintenance-config-v3, проекцию
только ca.crt из control-api-gateway-public-tls-material и сетевые правила
для DNS и шлюза. Обновляйте профиль при снятом режиме и нуле реплик сервиса.
Перед включением проверьте применение профиля и обновление всех реплик Control Plane.

«Проверить отдельный канал» сверяет отпечаток текущего окна. При несовпадении
не продолжайте отключение. После отправки заявки на резервную копию оставьте
эту вкладку открытой. Её можно перезагрузить. Если передача завершилась и
видна кнопка «Вернуться на основной канал», при перезагрузке в этой вкладке
сначала сверяется окно обслуживания и запрашивается состояние через сервис.
Для проверки отпечатка достаточно сервиса обслуживания. Для чтения состояния
и отправки команд нужны доступные через него Control API Gateway и Control Plane.
Если все реплики шлюза остановлены, вкладка может подтвердить только связь.
Уже принятую заявку продолжает обрабатывать исполнитель. Восстановите шлюз,
дождитесь проверки сеанса и сверьте итог этой заявки перед повтором.
Отметка вкладки не даёт прав.
Для возврата в приложение дождитесь фоновой проверки или нажмите
«Вернуться на основной канал». Для входа нужны согласованные ответы
основного сервера о состоянии приложения и сеансе.

Если при входе основной сервер
возвращает 502, 503 или 504, вкладка проверит канал и отдельно запросит
свежий снимок с проверкой прав. На экране «Восстанавливаем связь с Kodex»
владелец может создать копию, проверить сохранённую или применить план готовности служб. Перед подтверждением
и перед отправкой Control Center заново проверяет состояние сервиса,
полномочия владельца и версию предложения. Если окно закроется или право
будет отозвано, открытое подтверждение отменится. Без ответа защищённого
маршрута команды недоступны. Каждые 10 секунд повторяется проверка канала,
каждые 15 секунд вкладка пытается вернуться в приложение. При ошибке чтения
или потере прав панель скрывает прежние данные. Обновление сеанса в другой
вкладке не заменяет проверку входа.

Сверьте этап, время и SHA-256 в разделе «Резервная копия базы» до и после
возвращения в приложение. Если сервис подтвердил только связь, состояние
архива неизвестно. Не отправляйте новую заявку до выяснения результата первой.

В панели «Готовность к обновлению» видны пять служб. Для их чтения нужен
`get` только по именам Deployment из `control-maintenance/access.yaml`.
«Нет сведений» означает, что прочитать состояние не удалось. При отличии числа
реплик от требуемого или незавершённой замене реплик дождитесь стабилизации.
Для поэтапного выпуска требуется RollingUpdate, нулевой maxUnavailable,
положительный целочисленный maxSurge и минимум 10 секунд устойчивой готовности.
Продолжительность ожидания прогресса должна превышать это время. Разверните строку
«Готовность к обновлению». Пока список открыт, Control Center через пять секунд
после каждого ответа запрашивает новые данные. Время последней проверки указано
по часам браузера. Закрытие списка завершает дополнительное наблюдение.
При потере связи прежние показатели скрываются. После восстановления сеанса
проверьте версию режима и число доступных реплик. Просмотр не меняет параметры
выпуска и не приостанавливает запуски.

Если перезагрузить «Администрирование» во время перерыва, вкладка может
продолжить проверку отдельного сервиса. Время последней успешной проверки
показывается рядом с индикатором. Сверка действует десять минут от последнего
совпавшего ответа именно для этого окна обслуживания. После более долгого
перерыва в ответах дождитесь восстановления основного API. Вкладка повторяет
проверку входа раз в 15 секунд и не отправляет команды повторно. Если срок
входа истёк, войдите через SSO и перечитайте состояние операции.
