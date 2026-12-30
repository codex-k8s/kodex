"""Сверка поверхности CLI с опубликованным перечнем. Исходники читаются без исполнения."""

import argparse
import ast
import json
from pathlib import Path
import re
import stat
import subprocess

ROOT = Path(__file__).resolve().parents[2]
REPORT = ROOT / "docs/operations/command-inventory-2531.md"
WORD = r"[a-z][a-z0-9._-]*"
QUOTED = re.compile(r"""['"](""" + WORD + r""")['"]""")
FLAGS = re.compile(r"(?<![\w-])--[a-zA-Z][\w-]*")
EXCLUDED = re.compile(r"(^|/)(fixtures?|tests?|testdata|mockups|node_modules|__tests__)/|(^|[./_-])(test|spec)([._-]|$)")
PROFILES = {
    "мастер": ("План, проверка, установка, продолжение, проба тома и перенос",
               "Оператор ОС и kubeconfig цели", "Установка и восстановление → Рассчитать план, Проверить установку, Проверить том, Установить, Проверить продолжение, Продолжить установку, Сверить состояние, Сохранить профиль", "portable_desktop → portable_wizard → install.sh --portable-release", "Настольный. Продолжение до первой публикации и после неё. Переносимый профиль загружается с параметрами новой цели", "test_portable_desktop.py, test_portable_wizard.py"),
    "копия базы": ("Копия Control Plane, сверка и пробное восстановление новой или сохранённой копии",
                   "Владелец установки. Подключает оператор k3d-kodex с get и pods/exec, приватный каталог, для пробы локальный Docker",
                   "Администрирование → Резервная копия базы. Мастер → Копия базы → Проверить источник, Сохранить копию, Сверить копию, Пробное восстановление или Подключить к Control Center", "POST /api/v1/administration/backups, GET /api/v1/administration → portable_backup → control-plane-pre-migration-backup.mjs и portable_rehearsal",
                   "Веб и мастер. Только локальный архив Control Plane", "test_portable_archive_equivalence.py, test_portable_backup.py, test_maintenance_backup.py, TestInstallationMaintenanceComponent"),
    "готовность": ("Проверка служб и увеличение минимального времени готовности",
                   "Чтение с organization.manage в организации установки. План подтверждает владелец. Исполнителю нужны get и patch Deployment в kodex-system",
                   "Администрирование → Режим обслуживания → Готовность к обновлению → Применить план готовности. Подключение в мастере → Доступность",
                   "GET /api/v1/administration → GetAdministration. POST /api/v1/administration/availability → RequestInstallationAvailability → portable_availability → Kubernetes apps/v1",
                   "Веб для пяти служб. Подключение исполнителя в k3d-kodex выполняется на узле установки",
                   "TestServiceReadiness, TestInstallationMaintenanceComponent, platform-views.synthetic.spec.ts, test_portable_availability.py"),
    "исполнитель установки": ("Исполнение заявок на копию базы или готовность служб",
                   "Оператор установки. Заявки подтверждает владелец",
                   "Установка и восстановление → Копия базы или Доступность → Подключить к Control Center",
                   "POST /api/v1/administration/backups или /api/v1/administration/availability → очередь Control Plane",
                   "Веб после подключения отдельной пользовательской службы для каждого режима",
                   "test_maintenance_backup.py, test_portable_availability.py"),
    "канал": ("Подключение отдельного сервиса связи и переключение режима обслуживания",
              "Профиль создаёт оператор поставки. Режим переключает администратор установки с organization.manage",
              "Мастер → Вход и сеть → Профиль развёртывания. Администрирование → Режим обслуживания → Проверить состояние, включить или выключить",
              "deployment_profile.render → maintenance_channel.attach. GET /api/v1/administration, PUT /api/v1/administration/maintenance, GET /maintenance/v1/check, GET /maintenance/api/v1/administration, POST /maintenance/api/v1/administration/backups, POST /maintenance/api/v1/administration/availability",
              "Параметр включения канала задаётся при подготовке профиля. Переключение веб-панели, проверка служб и заявки владельца на копию или подготовку служб. При сбое bootstrap после перезагрузки доступны подготовка служб и команды копирования с повторной проверкой прав. При полном отключении шлюза только проверка связи",
              "test_portable_settings_equivalence.py, test_maintenance_channel.py, TestInstallationMaintenanceComponent, platform-views.synthetic.spec.ts"),
    "отчёт образа": ("Просмотр отчёта о рисках конкретной ревизии",
              "Владелец или администратор с доступом к рецепту и артефакту. Для исходных материалов нужен локальный оператор с доступом к Pod реестра",
              "Образы → рецепт → Отчёт об уязвимостях (#vulnerability-report). Мастер → Доступность → Сверить отчёт сканера",
              "getImageVulnerabilityReport и версия уровня организации. portable_image_evidence → read-image-vulnerabilities.py",
              "Веб показывает опубликованный отчёт. Мастер сверяет исходные материалы в k3d-kodex по ведомости владельца без изменения допуска",
              "vulnerability-api.test.ts, vulnerability-report-store.test.ts, test_portable_observations_equivalence.py, test_portable_image_evidence.py, test_read_image_vulnerabilities.py"),
    "сборка образа": ("Сборка, допуск и публикация образа сотрудника",
              "Автор рецепта в пределах предоставленных прав. Сборку и проверку выполняют отдельные системные роли",
              "Образы → рецепт → Пересобрать. Образы → История → отчёт об уязвимостях",
              "POST /api/v1/projects/{projectRef}/role-image-recipes/{recipeRef}/commands либо /api/v1/organization/role-image-recipes/{recipeRef}/commands",
              "Внутренние обработчики вызываются при сборке. Подробный ход отдельных этапов требует сверки",
              "Тесты role-image-builder и role-images"),
    "архив сессии": ("Перенос и подготовка восстановления сессии",
              "Контроллер и исполнитель архива с ограниченным доступом к целевой версии",
              "Продолжение сессии в чате", "session-archive → controller, worker, prepare-restore",
              "Фоновый вызов. Подробная диагностика в мастере требует доступа к Pod исполнителя",
              "test-session-archive-seaweedfs-e2e"),
    "обслуживание": ("Изоляция API, ротация ключей, смена проекции и возврат трафика", "Оператор выпуска, права Kubernetes на целевые объекты",
                     "Администрирование → Режим обслуживания → Проверить состояние и включить. Мастер → Политика RPC. После возврата проверить службы и снять паузу в Control Center", "GET /api/v1/administration, PUT /api/v1/administration/maintenance, GET /maintenance/v1/check. Шаги перехода через portable_policy",
                     "Control Center запускает сервис, проверяет связь и права, передаёт панель и восстанавливает её после перезагрузки. Переходы 125 и 126 на 127, 126 и 127 на 128, 128 на 129, 129 на 130 и 130 на 131 выполняет мастер оператора. Веб пока не запускает смену политики", "test_portable_policy.py, authority-catalog-transition.cli.test.mjs"),
    "проверка архива": ("Состояние хранилища и последняя операция текущей сессии",
                    "Веб требует доступа к запуску и выбранной сессии. Режим отладки доступен владельцу и администратору. В мастере нужны права чтения Pod и их журналов",
                    "Чат → выбрать одну сессию → Режим отладки → Хранение сессии. Мастер → Доступность → Проверить архив сессии",
                    "GET /api/v1/runs/{runRef} → sessionReadiness.latestArchiveTask. portable_session_watch → watch-session-archive.mjs",
                    "Веб показывает ход, попытки, номер задачи и причину ошибки. В k3d-kodex мастер проверяет выполнение до регистрации результата без показа исходных журналов. Отсутствие наблюдений не означает успех",
                    "chat-navigation.synthetic.spec.ts, test_portable_observations_equivalence.py, test_portable_session_watch.py и тесты watch-session-archive"),
    "диагностика": ("Исследование состава образа в BuildKit на стенде разработки", "Локальный оператор k3d-kodex с доступом к BuildKit",
                    "Состав опубликованного образа доступен в карточке образа сотрудника", "image-inventory-probe.sh",
                    "Отладка произвольного локального исполняемого файла до публикации образа требует доступа разработчика к хосту и не передаётся веб-клиенту",
                    "Проверка состава по закреплённому дайджесту"),
    "стенд": ("Подготовка, запуск и проверка стенда разработки", "Разработчик с локальным доступом",
              "Разработка и CI", "dev.sh up → стенд из исходников, status и smoke → проверка, full-e2e → изолированное испытание",
              "Профиль KODEX_DEV_* запускает локальную разработку и E2E из исходников. Команда down удаляет фиксированные пространства имён без проверки принадлежности. Для оператора есть отдельная очистка по UID", "test-full-local-e2e-entrypoint"),
    "сборка": ("Сборка, генерация и проверка исходников", "Разработчик или CI",
               "Разработка и CI", "Makefile → генерация, сборка, test-install-contract и test-web-only-release",
               "Тесты исходников и генерация контрактов требуют исходного дерева и зависимостей сборщика. Владелец проверяет и выбирает подписанный выпуск в Администрировании", "Профиль Makefile"),
    "процесс": ("Запуск сервиса или шлюза из манифеста установки", "Служебная идентичность компонента",
                "Шаг сценария", "Мастер → Установка → развёртывание Deployment или Job → точка входа образа", "Жизненным циклом управляет Kubernetes. Оператор проверяет доступность служб в Администрировании", "Тесты модуля Go, test_portable_availability.py"),
}


CONTROL = "services/internal/control-plane/cmd/cli/main.go"
AUTHORITY = "services/internal/internal-rpc-authority/cmd/cli/main.go"
MAIL = "services/internal/email-bridge/cmd/cli/main.go"
BACKUP = "services/jobs/backup-controller/cmd/backup-controller/main.go"
RESTORE_OPERATOR = "services/internal/internal-rpc-authority/cmd/internal-rpc-authority-restore-operator/main.go"
RESTORE_DISPATCH = "services/internal/internal-rpc-authority/internal/app/restore_jobs.go"
BACKUP_DISPATCH = "services/jobs/backup-controller/internal/app/config.go"
PORTABLE = "tools/install/portable-release.sh"
UPDATE = "tools/release/check-update.mjs"


def internal(purpose, access, caller, check):
    return purpose, access, "Шаг сценария", caller, "Внутренний вызов без отдельной формы", check


def authority_step(purpose, access, executor, step, check):
    return (purpose, access, "Мастер → Политика RPC → Состояние и восстановление доверия → " + step, executor,
            "Настольный. Только испытательный стенд. Сверка плана, UID цели и результата штатного исполнителя",
            "test_portable_authority.py, " + check)


def drill_step(purpose, access, executor, step, check):
    return (purpose, access, "Мастер → Цели пробы → Проба на отдельном стенде", executor,
            "Настольный. Только отдельная установка k3d-kodex. " + step, "test_portable_drill.py, " + check)


def maintenance_step(purpose, executor, step, check, access="Оператор выпуска с правами на целевую установку"):
    return (purpose, access, "Мастер → Выпуск → Миграции и остановка служб → " + step, executor,
            "Настольный. Только поддерживаемые профилем фазы и документы. Допуск проверяет штатный исполнитель",
            "test_portable_maintenance.py, " + check)


PROFILES.update({
    "запуск мастера": ("Открыть мастер или передать параметры текстовому установщику", "Оператор ОС",
        "Установка и восстановление", "install.sh → portable_desktop или portable_wizard",
        "Настольный. Вход через --desktop. --portable-wizard запускает текстовый сценарий",
        "test_portable_desktop.py, test_portable_wizard.py"),
    "состав установки": ("Выбрать и проверить компоненты по закрытому файлу установки", "Оператор цели, для подготовки локального узла root",
        "Мастер → Установка → Установка по компонентам → Проверить состав, Установить, Сверить результат",
        "install.sh --check-configuration → --components --non-interactive --env-file", "Настольный. Файл .kodex-env и состав проверяет сам установщик. Запуск узла отделён от остальных компонентов",
        "test_portable_components.py, install-contract-test.sh"),
    "профиль установки": ("Подготовить настройки до первого запуска, включая канал обслуживания",
        "Оператор с доверенными исходными файлами и личным каталогом для результата",
        "Установка → Вход и сеть → Профиль развёртывания",
        "portable_deployment_profile → deployment_profile.parse_profile, render_profile, read_render_profile",
        "Настольный. Редактор JSON, просмотр изменений по ресурсам, сохранение новых файлов и сверка без доступа к кластеру",
        "test_portable_settings_equivalence.py, test_deployment_profile.py, test_portable_desktop.py"),
    "вход поставки": ("Передать управление переносимой установке", "Оператор установки",
        "Мастер → Рассчитать план или Проверить установку", "install.sh → portable-release.sh --mode",
        "Настольный. Режимы install.sh --portable-release запускаются по фазам из раздела «Установка». У каждой фазы собственная проверка ниже", "test_portable_wizard.py"),
    "применение": ("План, проверка новой или существующей цели, установка и сверка по UID и дайджесту",
        "Оператор с файлами выпуска, для доступа к цели kubeconfig", "Мастер → Рассчитать план, Проверить установку, Установить, Сверить состояние",
        "portable_wizard → portable-release.sh → deploy-platform.sh", "Настольный. preflight-install автоматически выбирается для новой установки",
        "test_portable_wizard.py, test_portable_desktop.py"),
    "продолжение": ("Завершить первую установку до или после публикации полномочий", "Оператор с точной целью, квитанцией bootstrap и приватным каталогом",
        "Мастер → Этап для продолжения → Проверить продолжение → Продолжить установку", "portable_wizard.resume_installation → resume-authority-bootstrap или resume-authority-published",
        "Настольный. Сначала --resume-check-only, затем повторная сверка и применение", "test_portable_wizard.py"),
    "восстановление установки": ("Продолжить частичный запуск рабочих служб после первой публикации полномочий",
        "Оператор с исходным приватным каталогом, kubeconfig цели, правами чтения, pods/exec PostgreSQL и применения ресурсов поставки",
        "Мастер → Установка → Продолжение установки и обновление → Продолжить частичную установку или Сверить продолжение установки",
        "portable_wizard.resume_workloads → portable-release.sh --mode resume-workloads → authority_registry.py preflight-workloads → deploy-platform.sh",
        "Настольный. Подтверждение после --resume-check-only с --expected-resume-inventory-sha256. Составной профиль BuildKit, API, egress, ClamAV, AppArmor, наблюдаемости и образов",
        "test_portable_upgrade_delivery.py, test_portable_desktop.py, test_portable_wizard.py, test_upgrade_delivery.py, test_authority_registry.py, test_kubernetes_api_profile.py"),
    "обновление установки": ("Обновить установку и сверить состояние после прерывания",
        "Оператор цели, kubeconfig, обе UID, SHA-256 рендера, версия обслуживания и квитанция обновления",
        "Мастер → Установка → Проверить очередь → Обновить без миграций либо Продолжение установки и обновление → Обновить после миграции",
        "portable-release.sh → deploy-platform.sh → bootstrap_upgrade.py и installation_parked_queue.py",
        "Настольный. План по двум манифестам, получение квитанции установки, повторная проверка очереди либо обновление после принятой миграции и сверка исхода",
        "test_portable_upgrade_delivery.py, test_bootstrap_upgrade.py, test_installation_parked_queue.py, test_portable_desktop.py"),
    "проверка выпуска в браузере": ("Проверить файлы официального релиза, Ed25519, тег, коммит, образы, хеши и совместимость со снимком установки",
        "organization.manage для всей организации, локальные файлы и независимо проверенный SHA коммита",
        "/administration → Обновления → Проверить файлы релиза → Сверить снимок установки → Сравнить версии без выбора канала",
        "GET /api/v1/administration → releaseUpdate и WATCH_RELEASE_UPDATE. После передачи управления и перезагрузки вкладки отчёт приходит из GET /maintenance/api/v1/administration. ReleaseUpdatePanelBundle и ReleaseUpdatePanelComparison проверяют локальные файлы",
        "Веб. Официальный выпуск, проверка installation-release.json, версии, профиля web-only и трёх схем без выбора канала, для stable и rc или точного тега prealpha либо beta. Сравнение образов двух подписанных выпусков. Смену доверенного издателя проводит оператор установки",
        "release-bundle.test.ts, e2e/release-update.synthetic.spec.ts, e2e/platform-views.synthetic.spec.ts, update-manifest.test.mjs"),
    "подпись выпуска": internal("Собрать и подписать комплект для публикации", "Издатель с ключом подписания",
        "Подготовка официального выпуска или выпуска форка → check-update.mjs prepare", "update-manifest.test.mjs"),
    "поиск выпуска": ("Выбор канала и кандидата обновления, запись и чтение проверки",
        "На узле установки доступ к подписанному выпуску и снимку, в веб-интерфейсе organization.manage",
        "Администрирование → Обновления → Проверить файлы релиза → Выбрать старший тег из файла. Мастер → Выпуск → Найти выпуск",
        "GET /api/v1/administration → releaseUpdate. ReleaseTagPicker соответствует select. На узле check-update.mjs discover, poll, record, status",
        "Веб показывает отчёт платформы, при отсутствии кандидата выбирает тег локально. Мастер проверяет Git и снимок, ведёт отдельный отчёт с ключом издателя поставки",
        "release-tag-selection.test.ts, release-update.synthetic.spec.ts, test_portable_release_discovery.py, update-check-status.test.mjs"),
    "получение выпуска": ("Получить подписанные файлы выпуска на узле установки",
        "Оператор ОС с доверенной поставкой, доступом к GitHub и своим каталогом 0700. Доступ к кластеру не требуется",
        "Администрирование → Обновления для сравнения. Мастер → Выпуск → Проверить выпуск, Сохранить комплект, Сверить сохранённый",
        "install.sh --signed-release → check-update.mjs acquire. Мастер portable_release_acquisition.py → check-update.mjs review",
        "Настольный. Точный тег, загрузка с GitHub или местные файлы, повторное чтение. В мастере только ключ издателя из поставки. В CLI профиль организации передаётся через --source-profile. Для установки, сверки и обновления принимается только web-only",
        "test_portable_release_acquisition.py, test_portable_desktop.py, update-release-source.test.mjs, update-manifest.test.mjs"),
    "подготовка обновления": ("Подготовить кандидата обновления и проверить квитанцию и файл фиксации версий",
        "organization.manage для всей организации. Запись на узле требует прав оператора, доверенного ключа и приватного каталога",
        "/administration → Обновления → Проверить файлы релиза → Сверить снимок установки → Сверить квитанцию подготовки. Мастер → Выпуск → Подготовить обновление → Установка → Продолжение установки и обновление",
        "check-update.mjs stage → stage-receipt.json → verify-stage --output-lock. В браузере ReleaseUpdatePanelComparison и ReleaseUpdatePanelHandoff",
        "Настольный и веб. Мастер для точного тега выполняет record, stage и verify-stage. Веб сверяет квитанцию, независимые хеши и файл для рендера. Поиск переносит старший тег с закреплённой ревизией. Сборка манифеста из двух выпусков и получение квитанции доступны в мастере",
        "test_portable_release_acquisition.py, test_portable_desktop.py, release-bundle.test.ts, e2e/release-update.synthetic.spec.ts, update-release-source.test.mjs"),
    "потоки": internal("Создать и проверить три потока JetStream для Control Plane, отзыва сессий и состояния браузера",
        "Учётная запись bootstrap NATS", "deploy-platform.sh → control-plane-broker-bootstrap → cli broker bootstrap", "go test ./cmd/cli в control-plane"),
    "проверка БД": ("Проверить соединение либо состояние версий Goose для выбранного компонента",
        "Идентичность миграций соответствующей БД, включая доступ к таблице версий",
        "Мастер → Выпуск → Базы данных и права копии → Проверить подключение или Версии схемы",
        "portable_database → cli check проверяет соединение Control Plane, cli status читает состояние Goose трёх служб",
        "Настольный. Только чтение на узле с маршрутом и доверенным TLS к БД. Для списка версий нужна существующая таблица Goose",
        "test_portable_database.py, go test ./cmd/cli соответствующего сервиса"),
    "миграция": internal("Применить штатную последовательность миграций БД компонента", "Роль миграций нужной БД",
        "Задача миграции соответствующего компонента при развёртывании → cli up", "go test ./cmd/cli соответствующего сервиса"),
    "миграция профиля": maintenance_step("Продвинуть схему только до закреплённой версии указанной функции",
        "control-plane-migration.mjs → Job → cli up-…",
        "Миграция Control Plane → профиль из реестра, каталог прав артефактов привязан к личным подключениям", "control-plane-migration.test.mjs", "Оператор выпуска с правом запуска Job и выделенная роль миграций Control Plane"),
    "миграция с резервом": maintenance_step("Выполнить ограниченную миграцию с проверкой и восстановлением прав чтения резервных копий",
        "backup-controller-maintenance-cli.mjs → control-plane-migration.mjs → cli up-…",
        "Приостановить резервное копирование → Миграция Control Plane → Возобновить резервное копирование. Для workspace-backup нужна исходная остановленная среда", "control-plane-immutable-migration.test.mjs", "Оператор миграции и остановленного резервного копирования, роль миграций Control Plane"),
    "ремонт прав копии": ("Восстановить права чтения резервной копии после прерванного обслуживания",
        "Роль миграций Control Plane при остановленных потребителях",
        "Мастер → Выпуск → Базы данных и права копии → Восстановить права чтения резервной копии",
        "portable_database → cli inspect-workspace-backup-acl и restore-workspace-backup-acl-reviewed используют SQL restore-workspace-backup-acl",
        "Настольный. Закрытый реестр версий, список недостающих прав, подтверждение и сверка в транзакции",
        "test_portable_database.py, test-workspace-backup-upgrade-postgres"),
    "выдача полномочий": ("Подготовить материал, объекты и специальную миграцию издателя полномочий очистки артефактов",
        "Оператор инфраструктуры доверия с доступом к выделенным объектам Kubernetes и роли миграций",
        "Мастер → Политика RPC → Доставка доверия и издатель очистки → Издатель очистки",
        "portable_trust_delivery → artifact-retention-issuer-*.mjs → cli up-artifact-retention-issuer",
        "Настольный. Сверка исходной схемы, план, подтверждение и проверка активации роли",
        "test_portable_trust_delivery.py, artifact-retention-issuer-migration.test.mjs"),
    "наблюдение доверия": authority_step("Проверить актуальность полномочий или отслеживать её изменение",
        "Доступ читающей роли полномочий", "authority-freshness-transition.mjs → cli freshness-status, freshness-watch",
        "Версия и срок актуальности или Наблюдать 45 секунд", "go test ./cmd/cli в internal-rpc-authority"),
    "активация доверия": authority_step("Активировать проверку актуальности для начальной версии 1",
        "Роль активации в staging и явное подтверждение", "authority-freshness-transition.mjs → cli freshness-activate",
        "Включить проверку актуальности", "authority-freshness-transition.test.mjs"),
    "наблюдение ротации": ("Получить состояние или следить за конкретной операцией ротации",
        "Оператор полномочий с доступом к чтению, для watch требуется идентификатор операции", "Мастер → Политика RPC → Проверить состояние ротации. При таймауте на шаге публикации выбрать «Сверить ротацию новым заданием чтения»",
        "authority-rotation-transition.mjs → cli rotation-status, rotation-watch", "Настольный. Состояние и восстановление доверия → Состояние ротации или Сверить ротацию по номеру операции. Проверяется существующее задание rotation-watch с исходным планом и точным UUID вне перехода. Для профилей поставки сохраняется их собственное чтение",
        "test_portable_authority.py, authority-rotation-transition.test.mjs"),
    "прерывание ротации": authority_step("Прервать намерение ротации до необратимой смены версии",
        "Выделенная роль полномочий staging, явное подтверждение", "authority-rotation-transition.mjs → cli rotation-abort",
        "Прервать подготовленную ротацию", "authority-rotation-transition.test.mjs"),
    "происхождение": authority_step("Восстановить сведения о происхождении прежней ревизии полномочий",
        "Оператор восстановления staging с файлом доказательства и подтверждением", "authority-legacy-provenance-repair.mjs → cli legacy-provenance-repair",
        "Восстановить происхождение ревизии", "authority-legacy-provenance-repair.test.mjs"),
})


PROFILES.update({
    "фоновый резерв": internal("Снять проверенную копию по расписанию и применить политику хранения",
        "Идентичность backup-controller с доступом к источникам и репозиторию S3",
        "Нагрузка backup-controller → serve по умолчанию → планировщик", "go test ./internal/app в backup-controller"),
    "резерв по запросу": ("Проверить источники, создать копию в S3 и применить политику хранения",
        "Доступ резервного исполнителя к источникам и репозиторию, включая удаление по политике",
        "Мастер → Цели пробы → Копирование и хранение в S3 → Создать копию и применить правила хранения",
        "backup-controller inspect-backup-policy → backup-reviewed → общие с backup проверка, копирование и хранение",
        "Настольный. Просмотр источников и каждого ID удаления, привязка плана под блокировкой, ID проверенной копии",
        "test_portable_backup_run.py, go test ./internal/runner в backup-controller"),
    "чтение резерва": ("Найти копии с квитанцией, прочитать метаданные и заново сверить данные без записи",
        "Оператор с правом чтения репозитория и версий S3. Доступ к исходным БД не нужен",
        "Мастер → Цели пробы → Копии в S3 → Найти копии, Открыть копию, Сверить содержимое",
        "portable_backup_catalog → backup-controller list-verified, inspect-backup, inspect-verification",
        "Настольный. Список или прямой ID, состав и отпечаток манифеста, отдельная сверка данных и состояния блокировки",
        "test_portable_backup_catalog.py, go test ./internal/runner в backup-controller"),
    "сверка резерва": ("Проверить копию с квитанцией или без неё и подтвердить запись",
        "Оператор с правом чтения версий, блокировки и записи квитанции в S3",
        "Мастер → Цели пробы → Копии в S3 → Показать манифест → Записать квитанцию",
        "portable_backup_catalog → backup-controller inspect-candidate, verify-reviewed → общая проверка verify → inspect-backup",
        "Настольный. Подтверждение точной версии, проверка под блокировкой, отдельное чтение квитанции",
        "test_portable_backup_catalog.py, go test ./internal/runner в backup-controller"),
    "срок хранения": ("Удалить копии согласно минимальному возрасту и количеству сохраняемых",
        "Право удаления в репозитории", "Мастер → Цели пробы → Копирование и хранение в S3 → Применить правила хранения",
        "backup-controller inspect-retention → retain-reviewed → общие с retain выбор и удаление",
        "Настольный. Список ID до подтверждения, сверка состава под блокировкой и оставшихся ID после удаления",
        "test_portable_backup_run.py, go test ./internal/runner в backup-controller"),
    "отпечаток целей": ("Рассчитать SHA-256 набора целей и сверить привязку допуска к пробе",
        "Оператор с правом чтения своих локальных файлов целей и допуска. Для сохранения нужен личный каталог",
        "Мастер → Цели пробы → Проверить цели, Сохранить отчёт, Сверить отчёт",
        "portable_restore_targets → backup-controller fingerprint-targets",
        "Настольный. Отпечаток, сравнение с ожидаемыми идентификаторами и сроком допуска, локальный отчёт без реквизитов доступа",
        "test_portable_restore_targets.py и test_portable_desktop.py"),
    "готовность восстановления": ("Проверить пустоту выделенных целей восстановления",
        "Оператор стенда с реквизитами репозитория и изолированных целей", "Мастер → Цели пробы → Копии в S3 → Проверить пустоту целей",
        "portable_backup_catalog → backup-controller preflight-restore",
        "Настольный. Проверка отпечатка и EMPTY_TARGETS_READY для изолированных целей стенда",
        "test_portable_backup_catalog.py и go test ./internal/runner в backup-controller"),
    "пробное восстановление": ("Выполнить пробное восстановление из репозитория в изолированные цели",
        "Оператор отдельного стенда с правом создать Job и проверить неизменяемый Secret допуска владельца",
        "Мастер → Цели пробы → Копирование и хранение в S3 → Восстановить в изолированные цели стенда",
        "portable_restore_authority → Job preflight-restore → Job restore-drill-reviewed → общая с restore-drill проба",
        "Настольный. Сверка UID стенда и заданий, пустоты целей, идентификаторов и срока допуска, версии манифеста и квитанции",
        "test_portable_restore_authority.py, test_portable_backup_run.py, test_portable_restore_targets.py, go test ./internal/runner в backup-controller"),
    "чтение пробы": ("Проверить запись пробы по идентификаторам копии, восстановления, допуска и отпечатку целей",
        "Чтение репозитория и независимый план пробы",
        "Мастер → Цели пробы → Копии в S3 → Открыть копию → Сверить квитанцию пробы",
        "portable_backup_catalog → backup-controller inspect-restore-drill",
        "Настольный. Подтверждает существующую запись пробы. Текущее содержимое и очистку целей нужно проверять отдельно",
        "test_portable_backup_catalog.py, go test ./internal/runner в backup-controller"),
    "чтение целей": ("Проверить наличие восстановленного содержимого или остатки после очистки",
        "Реквизиты репозитория и целей стенда, исторический допуск той же пробы",
        "Мастер → Цели пробы → Копии в S3 → Сверить объекты пробы или Проверить остаток",
        "portable_backup_catalog → backup-controller inspect-restore-targets, inspect-restore-cleanup",
        "Настольный. Сверка точной копии и квитанции до чтения версий объектов. Без удаления",
        "test_portable_backup_catalog.py и go test ./internal/s3backup в backup-controller"),
    "очистка пробы": ("Удалить версии объектов S3 изолированной пробы",
        "Права удаления на целях стенда, доступ к репозиторию и действующий допуск той же пробы",
        "Мастер → Цели пробы → Копии в S3 → Проверить остаток → Очистить объекты пробы",
        "portable_backup_catalog → backup-controller cleanup-restore-drill",
        "Настольный. План с точными целями, подтверждение, сверка остатка до и после записи",
        "test_portable_backup_catalog.py и go test ./internal/runner ./internal/s3backup в backup-controller"),
    "подготовка пробы": drill_step("Подготовить задания копии, пробы и проверки, допуски и временные объекты",
        "Оператор с ограниченными правами на целевые объекты Kubernetes и разрешением на выбранное действие", "scoped_backup_drill.py → шаблоны Job → backup-controller",
        "Привязка окружения, целей и образа, проверка допуска и удаление временных объектов по UID", "test_scoped_backup_drill.py"),
    "доступ резерва": drill_step("Восстановить права существующего читателя резервных копий",
        "Оператор с правом запустить адресный Job ремонта", "scoped_backup_reader.py → одноразовый Job",
        "План прав, подтверждение и проверка результата без автоматического повтора", "test_scoped_backup_reader.py"),
    "учётная запись S3": drill_step("Переключить статическую идентичность резервного копирования и вернуть исходное состояние",
        "Оператор конкретной установки с разрешением владельца", "static_backup_identity_plan.py → static_backup_identity_operator.py",
        "План, проверка назначения, подтверждение переключения или восстановления Pod и проверка возврата", "test_static_backup_identity_operator.py, test_static_backup_identity_plan.py"),
    "остановка резерва": maintenance_step("Остановить резервное копирование при миграции, отменить остановку или возобновить работу",
        "backup-controller-maintenance-cli.mjs",
        "Приостановить, отменить остановку или возобновить резервное копирование по плану", "backup-controller-maintenance-cli.test.mjs", "Оператор миграций с правами на целевую нагрузку и согласованным дайджестом плана"),
    "ключи черновиков": internal("Создать, проверить или скопировать набор ключей и проверить защиту от отката",
        "Оператор установки с приватными файлами ключей", "bootstrap-secret-drafts.sh и draft-key-recovery.py → secret-draft-keys",
        "go test ./cmd/secret-draft-keys в secret-broker"),
    "смена ключей": ("Сменить ревизию ключей черновиков с проверкой исходной версии",
        "Оператор с правом читать резерв, создавать новые резервы, заменять проекцию и читать состояние брокера",
        "Мастер → Вход и сеть → Ключи установки → Подготовить смену, Сменить ключ, Сверить состояние",
        "secret-draft-keys rotate → bootstrap-secret-drafts.sh rotate",
        "Настольный. До смены нужны подтверждение текущей ревизии брокером и проверенный резерв. После замены требуется подтверждение новой ревизии",
        "test_portable_keys.py, [test_portable_keys_equivalence.py](#сверка-ключей-установки-в-мастере-и-cli), go test ./cmd/secret-draft-keys в secret-broker"),
    "возврат ключей": ("Сохранить, проверить и восстановить набор ключей черновиков при повторной установке",
        "Оператор с правом читать и создавать резерв и проекцию, читать состояние брокера",
        "Мастер → Вход и сеть → Ключи установки → Сохранить резерв, Экспортировать резерв, Восстановить",
        "draft-key-recovery.py → bootstrap-secret-drafts.sh restore",
        "Настольный. Только при сохранённом состоянии брокера и точном совпадении набора",
        "test_portable_keys.py, [test_portable_keys_equivalence.py](#сверка-ключей-установки-в-мастере-и-cli), test-secret-draft-key-recovery-api"),
    "локальные секреты": ("Удалить неиспользуемый Secret или сбросить локальное состояние",
        "Оператор одноразового кластера, проверенный sudo-маркер и чистая ревизия",
        "Мастер → Вход и сеть → Секреты локального стенда",
        "portable_local_secret → runtime-secret-maintenance.sh → runtime-secret-maintenance",
        "Настольный. Проверка кластера, план с UID, явное подтверждение и сверка. Только локальный стенд",
        "test_portable_local_secret.py, go test ./cmd/runtime-secret-maintenance в control-plane"),
    "маршруты": ("Подать, отменить, одобрить или отклонить заявку на маршрут и проследить публикацию",
        "provider.account.manage. Решение принимает владелец установки или администратор с provider.route.approve при проверке организационной области",
        "/administration/providers → Заявки", "GET и POST /api/v1/provider-route-registrations, POST /{registrationRef}/cancel, /approve, /decline. Обработчик provider_catalog_online",
        "Веб для штатной публикации после подключения исполнителя. Для локального HTTP нужен прямой маршрут с явным портом в доверенной частной сети. Последний участок до модели передаёт запросы и ключ без шифрования",
        "test_provider_catalog_online.py, test_provider_route_review.py"),
    "публикация маршрутов": ("Подключить, проверить и остановить обработчик публикации",
        "Оператор установки с пользовательской службой, доступом к кластеру и приватным каталогом", "Мастер → Маршруты → Включить публикацию, Проверить состояние, Остановить публикацию",
        "provider_catalog_service → provider_catalog_rollout serve → provider_catalog_online", "Настольный. Выполняется на узле установки", "test_provider_catalog_online.py"),
    "ручной маршрут": ("Подготовить отдельный план и вручную провести или сверить шаги изменения каталога при изоляции",
        "Оператор с kubeconfig, подтверждённым планом и доказательствами состояния API",
        "Мастер → Маршруты → Отдельная публикация маршрута",
        "provider_catalog_rollout.py → проверка заявки, проекций и сетевых потребителей",
        "Настольный. Выгрузка заявки и каталога, проверка адресов и TLS для HTTPS, план, одобрение, сверка фаз и неизвестного ответа",
        "test_portable_manual_route.py, test_provider_catalog_rollout.py"),
})


PROFILES.update({
    "фазы поставки": internal("Собрать план загрузки, проверить состояние, применить и удалить только подтверждённые ресурсы",
        "Оператор с kubeconfig и доступом к целевым объектам", "install.sh или portable-release.sh → deploy-platform.sh → portable_state.py", "test_portable_state.py"),
    "состояние установки": internal("Сохранить и проверить квитанцию установки, перечень объектов и завершение bootstrap",
        "Оператор с приватным каталогом установки", "portable-release.sh и deploy-platform.sh → фиксация исходного состояния и проверка завершения",
        "test_capture_release_installation.py, test_bootstrap_completion.py"),
    "проверка обновления": internal("Проверить и зафиксировать переход старой установки на новую схему",
        "Оператор с исходным и целевым состоянием, доказательствами миграции", "deploy-platform.sh → bootstrap_upgrade.py → проверка доказательств миграции",
        "test_bootstrap_upgrade.py, test_bootstrap_migration_rollout.py"),
    "параметры поставки": internal("Построить и проверить параметры образов, доступа, хранения, антивируса и наблюдаемости по профилю",
        "Чтение входных файлов установки", "Подготовка итоговых ресурсов → deployment_profile.py и render-web-only.sh → профиль компонента",
        "test_deployment_profile.py, test-install-contract, test_helm_bootstrap.py"),
    "проверки установки": internal("Проверить носители и готовность компонентов на целевом кластере",
        "Чтение ресурсов цели, для пробы создание и удаление временного тома", "Проверка установки и проба тома в portable_wizard, сверка служб в deploy-platform.sh",
        "test_portable_storage_probe.py, test_assistant_readback.py"),
    "материалы": ("Подготовить приватные материалы и проекции учётных данных сервисов",
        "Приватный каталог оператора, права на целевые Secret для применения",
        "Мастер → Установка → Установка по компонентам → Закрытые данные",
        "install.sh secrets → generate-material.sh, materialize-secrets.sh и помощники",
        "Настольный. Внутренние шаги выполняет установщик", "test_portable_components.py, test_materialize_secrets_context.py"),
    "доступ NATS": internal("Создать и сверить пользователей и материалы подключения NATS",
        "Оператор файлов брокера и его учётных записей", "Подготовка служебных подключений → materialize-nats-runtime-users.sh и reconcile-nats-runtime-users.sh",
        "test-install-contract"),
    "подготовка хоста": ("Настроить узел, сеть и доступ узла к реестру образов до первого запуска", "root на целевом узле и независимый вход по SSH",
        "Мастер → Установка → Установка по компонентам → Подготовка узла, Реестр образов",
        "prepare-host.sh preflight → apply → readback. install.sh registry → configure-node-registry.sh → node-registry-activation.sh для проверки применения настроек K3s", "Настольный. Второй вход по SSH оператор сохраняет и проверяет лично",
        "test_portable_components.py, registry-credential-files-test.py, node-registry-activation-test.py, install-contract-test.sh"),
    "сброс хоста": ("Удалить установку с согласованного пустого узла", "root и подтверждение с независимым входом и проверенной копией",
        "Мастер → Установка → Установка по компонентам → Сброс пустого узла → Проверить узел, Сбросить узел",
        "reset-host.sh --confirm-destroy", "Настольный. Защита имени и загрузки узла, сверка внешнего SHA-256 копии, отдельное подтверждение и проверка удаления",
        "test_portable_components.py, install-contract-test.sh"),
    "чистка установки": ("Снять инвентаризацию, установить принадлежность объектов и удалить подтверждённые остатки локальной установки",
        "Оператор k3d с доступом к Docker и отдельным разрешением владельца на полную очистку",
        "Мастер → Установка → Очистка прежней установки",
        "portable_cleanup → installation_inventory.py → installation_cleanup.py → installation_apply.py или installation_images.py",
        "Настольный. Исключения по пространствам имён, UID, версии и журнал каждой фазы. Стирание данных и установка программы проверки образов подтверждаются отдельно",
        "test_portable_cleanup.py, test-installation-cleanup"),
    "чистка образов": internal("Проверить локальные имена и удалить выбранные образы среды исполнения",
        "Точечный доступ к среде исполнения узла", "installation_images.py → installation-runtime", "Сверка плана и результата на одноразовом узле"),
    "вход и сертификаты": ("Установить сертификаты, службу входа и параметры OIDC", "Оператор кластера, для Keycloak администратор целевой области",
        "Мастер → Установка → Установка по компонентам → Сертификаты, Вход через Keycloak",
        "install.sh cert-manager и identity → bootstrap-cert-manager.sh, infra/identity и configure-keycloak.sh", "Настольный. Конфигурация области kodex из файла и штатная сверка. Пользовательский вход проверяется в браузере",
        "test_portable_components.py, install-contract-test.sh"),
    "панели": ("Подключить выбранные административные панели и мониторинг", "Оператор Kubernetes с правом установки компонентов",
        "Мастер → Установка → Установка по компонентам → Вход через Keycloak, Панели и мониторинг, Административные панели",
        "install.sh management → infra/management-surfaces/bootstrap.sh", "Настольный. Выбор состава панелей, применение и readback, затем вход в браузере",
        "test_portable_components.py, install-contract-test.sh"),
    "публичный вход": ("Подготовить или заменить публичный вход и восстановить состояние после сбоя",
        "Оператор узла и публичной маршрутизации", "Мастер → Вход и сеть → Публичный вход",
        "portable_public_edge → infra/public-ingress → bootstrap.sh, edge-plan, edge-release, edge-rebind, edge-boot-recovery",
        "Настольный. План привязки, подтверждение, проверка доступности и восстановление либо откат", "test_portable_public_edge.py"),
    "исполнитель входа": internal("Выполнить привязанный к узлу шаг настройки точки входа", "Системная служба узла",
        "Подготовка или восстановление публичного входа → edge-unit-worker", "Проверка привязки к узлу при восстановлении"),
    "GitHub и ARC": ("Настроить права автоматизации GitHub и исполнителей ARC", "Владелец репозитория и оператор целевого кластера",
        "Мастер → Установка → Установка по компонентам → Реестр образов, Исполнители GitHub",
        "configure-github.sh → infra/github и install.sh arc → infra/arc", "Настольный. Штатный репозиторий codex-k8s/kodex, привязка текущей чистой ревизии, проверка политик и исполнителей",
        "test_portable_components.py, install-contract-test.sh"),
    "контроль сборки": internal("Проверить владельца запуска, подготовить параметры и политики исполнителей", "Служебное окружение сборки и проверяемый владелец",
        "Настройка ARC и выполнение GitHub Actions → подготовка параметров, проверка допуска задания", "Проверка отказа при смене владельца запуска"),
    "поставка Actions": ("Запустить сборку и развёртывание через GitHub Actions по закреплённой ревизии", "Владелец GitHub, оператор с доступом к цели и проверенному профилю",
        "Мастер → Установка → Установка по компонентам → Поставка из Actions",
        "install.sh platform → release-platform.sh → GitHub Actions", "Настольный. Точная ревизия, web-only, сверка номеров сборки и подготовки, штатный readback",
        "test_portable_components.py, install-contract-test.sh"),
    "доступ к хосту": ("Подготовить и проверить доступ оператора Teleport",
        "Установщик на отдельном узле разработки и обычный пользователь на своём рабочем месте",
        "Мастер → Вход и сеть → Доступ Teleport",
        "portable_teleport → infra/teleport/bootstrap-host.sh, bootstrap.sh и install-tsh-client.sh. Перед изменением узла remote-dev.sh teleport и up сверяют состав маршрута через bootstrap.sh --mode inventory",
        "Настольный. Подготовка нового узла и продолжение своей подтверждённой попытки через host-checkpoint.sh, сверка уже работающего хоста, привязка маршрута с проверкой UID и resourceVersion и восстановлением по route-checkpoint.py, клиент и вход GitHub. При обнаружении прежнего выпуска Helm установка останавливается без его удаления. SSH и права API проверяются независимо",
        "test_portable_teleport.py, test_portable_teleport_helm.py, test_portable_teleport_resume.py, remote-disposable-cluster-contract-test.sh"),
    "установка служб": ("Подготовить базовые службы и реестр первичной установки", "Оператор кластера и хранилища",
        "Мастер → Установка → Установка по компонентам → Службы доверия, Реестр образов",
        "install.sh trust и registry → infra/bootstrap-registry и infra/service-infrastructure", "Настольный. Параметры из закрытого файла, подтверждение и штатная проверка обеих служб",
        "test_portable_components.py, install-contract-test.sh"),
    "доступ SSH": ("Подготовить целевой узел SSH Compose, применить или откатить конфигурацию",
        "Оператор конкретного узла с его разрешённым профилем", "Мастер → Вход и сеть → Узел SSH Compose",
        "portable_ssh → tools/ssh-compose/target.py → bootstrap.py",
        "Настольный. Сохранение сетевого правила и плана, подтверждение установки или отзыва на узле с проверкой ключей и сохранением данных",
        "test_portable_ssh.py, test_target.py"),
    "ключ SSH": ("Создать пару ключей подписи владельца SSH Compose", "Локальный владелец личного каталога",
        "Мастер → Вход и сеть → Ключи установки → Создать пару SSH Compose, Проверить пару",
        "ssh-compose-owner-keygen", "Настольный. Новые файлы в личном каталоге. Установку на узел выполняют отдельно",
        "test_portable_keys.py, [test_portable_keys_equivalence.py](#сверка-ключей-установки-в-мастере-и-cli)"),
    "служба SSH": internal("Ограничить выполнение запросов на управляемом узле", "Назначенная идентичность удалённого узла",
        "Запрос по SSH или запуск службы → закреплённая команда помощника на узле", "Проверка отказа для неподдерживаемой команды"),
    "первичный провайдер": ("Проверить каталог моделей и импортировать либо восстановить подключение при установке",
        "Оператор с закрытым файлом и доступом к целевым объектам Kubernetes и базе Control Plane",
        "Мастер → Маршруты → Начальная настройка провайдера → Каталог и файл подключения, Первый запуск и восстановление",
        "model-provider.py и provider-bootstrap.py. Сборка вызывает render, deploy-platform.sh вызывает check-installation",
        "Настольный. До входа в веб и для восстановления. Для действующей установки штатные заявки ведёт Control Center",
        "test_portable_provider.py, test_model_provider.py, provider-bootstrap-test.py"),
    "проверка маршрута": internal("Проверить модель, маршрут и соответствие заявки перед публикацией",
        "Служба публикации каталога", "provider_catalog_rollout и provider_catalog_online → проверка заявки. Для HTTPS проверяются публичные адреса и TLS. Для локального HTTP по IPv4 или DNS закрепляются частные адреса RFC 1918 и порт, исключаются сети Pod, Service и адреса узлов",
        "test_model_provider_tls_proof.py, test_provider_catalog_rollout.py, test_local_model_network.py"),
    "изоляция провайдера": ("Включить, отключить или согласовать профиль изоляции AppArmor поставщика",
        "Оператор с правами на целевые объекты, проверку БД и подтверждённым окном обслуживания",
        "Мастер → Вход и сеть → Изоляция поставщика → Подготовить план, Применить, Сверить состояние, Продолжить",
        "provider_sandbox_profile.py → provider_sandbox_transition.py → проверка блокировок и готовности контроллера",
        "Настольный. Подготовка кандидата из исходного манифеста, проверка сервера, отдельное подтверждение и продолжение по журналу",
        "test_portable_sandbox.py, test_provider_sandbox_transition.py, test_provider_sandbox_fence_native.py"),
    "проба провайдера": internal("Проверить набор Pod перед разрешением платной пробы", "Доступ на чтение нагрузки",
        "Подготовка пробы → provider_probe_rollout.py", "test_provider_probe_rollout.py"),
    "начало восстановления доверия": ("Подготовить восстановление БД полномочий до выбранной точки во времени",
        "Владелец операции, отдельный restore-operator с mTLS и служебным токеном",
        "Мастер → Политика RPC → Восстановление БД полномочий → Подготовить восстановление БД полномочий",
        "inspect-manifest → prepare-reviewed → общий с prepare вызов RestoreControllerService.PrepareRestore",
        "Настольный. Стенд с проверенным образом. Манифест CNPG, время, задание, сверка QUIESCING и PREPARED",
        "test_portable_authority_restore.py, go test ./internal/app в internal-rpc-authority"),
    "завершение восстановления доверия": ("Завершить подтверждённое восстановление БД полномочий",
        "Тот же контур restore-operator с привязкой к восстановлению, кластеру, манифесту и времени",
        "Мастер → Политика RPC → Восстановление БД полномочий → Подтвердить независимое восстановление",
        "inspect-manifest → complete-reviewed → общий с complete вызов RestoreControllerService.CompleteRestore",
        "Настольный. Состояние PREPARED и точный манифест, проверка доказательств PITR контроллером и сверка COMPLETED",
        "test_portable_authority_restore.py, go test ./internal/app в internal-rpc-authority"),
    "восстановление доверия": internal("Разделить управление восстановлением, выполнение PostgreSQL PITR и возврат работоспособности",
        "Раздельные служебные идентичности controller, pitr и recovery", "Заявка restore-operator → RunRestoreController, RunRestorePITR, RunRestoreRecovery",
        "go test ./internal/app в internal-rpc-authority"),
    "запуск доверия": internal("Сформировать начальный материал, проверить его и запустить роли доверия",
        "Раздельные идентичности издателя, публикации, проверки и наблюдения", "Развёртывание internal-rpc-authority → начальные контейнеры, фоновые службы и проверка готовности",
        "go test ./internal/app в internal-rpc-authority"),
    "ключи запуска": internal("Подготовить исходные материалы полномочий установки",
        "Оператор начальной установки, закрытый каталог", "generate-material.sh → fresh-install-key-material и internal-rpc-authority-bootstrap-material", "Проверка набора файлов новой установки"),
    "прогон интеграции": internal("Проверить подключение сервиса с синтетическими данными", "Идентичность проверяемой интеграции",
        "Проверка установки → integration-synthetic или stt-provider-smoke", "Проверка отказа при недоступности тестового подключения"),
    "проекция исходящего доступа": internal("Проверить допуск и материализовать проекции почты и интеграций",
        "Служебная идентичность соответствующего вида доступа", "Подготовка или обновление egress-gateway → команды допуска и проекции",
        "Тесты egress-gateway"),
})


def release_step(purpose, executor, step, check, access="Оператор выпуска с правами на целевые ресурсы Kubernetes"):
    return (purpose, access, "Мастер → Выпуск → Пошаговое обновление служб → " + step, executor,
            "Настольный. Закрытые шаги исполнителя, повторная сверка цели и отдельное подтверждение",
            "test_portable_release_steps.py, " + check)


PROFILES.update({
    "отмена остановки": maintenance_step("Отменить начатое закрытие API", "component-api-maintenance.mjs --action cancel",
        "Отменить закрытие API до изоляции для миграции истории файлов", "component-api-maintenance-cli.test.mjs"),
    "подготовка миграции": maintenance_step("Принять или архивировать доказательства миграции существующего компонента",
        "component-migration-adoption.mjs и component-migration-archive.mjs",
        "Сверить архив и восстановление, принятие или непрерывность миграции", "component-migration-adoption.test.mjs, component-migration-archive.test.mjs"),
    "управление миграцией": maintenance_step("Остановить потребителей, проверить БД и провести переход схемы, повтор или отмену",
        "control-plane-migration.mjs → Job и контроль сохранённых доказательств",
        "Миграция Control Plane → Профиль → Шаг", "control-plane-migration.test.mjs"),
    "ремонт миграции": maintenance_step("Исправить доступ к артефактам, наблюдаемость или ревизию исходящего доступа в ходе миграции",
        "control-plane-migration.mjs → парные фазы plan-… и apply-…",
        "Миграция Control Plane → Подготовить исправление или Применить исправление", "personal-integrations-migration-recovery.test.mjs"),
    "доказательства схемы": internal("Собрать и проверить данные для ограничений отдельных переходов схемы",
        "Разработчик выпуска, доступ к исходным схемам и материалам перехода", "Подготовка профиля миграции → generate-…-proof.py и проверка совместимости",
        "Сверка воспроизводимости полученного доказательства по закреплённой версии"),
    "материалы доверия": internal("Подготовить или прочитать проверяемые доказательства исполнения и обращения к полномочиям",
        "Оператор с чтением утверждённых источников и доступом к каталогу доказательств", "Смена версии полномочий → подготовка допуска, подтверждение Job и проверка исполняемого файла",
        "authority-executable-readback.test.mjs, authority-freshness-job-proof.test.mjs"),
    "наблюдатель доверия": authority_step("Начать или продолжить наблюдение за доказательством выполнения Job полномочий",
        "Оператор с допуском чтения заданий и их исполняемого файла", "authority-freshness-job-proof-watcher.mjs", "Снять доказательство исполнения задания", "authority-freshness-job-proof-watcher.test.mjs"),
    "доставка доверия": ("Обновить схему, издателя или потребителей полномочий с проверкой готовности",
        "Оператор выпуска с правами на целевые ресурсы Kubernetes",
        "Мастер → Политика RPC → Доставка доверия и издатель очистки → Доставка доверия",
        "portable_trust_delivery → authority-rotation-source-delivery, authority-distribute-status-migration, authority-publisher-image и authority-sidecar-rollout",
        "Настольный. План с версией и образом, подтверждение, наблюдение и допустимый возврат",
        "test_portable_trust_delivery.py, authority-sidecar-rollout.test.mjs, authority-rotation-source-delivery.cli.test.mjs"),
    "возврат доверия": authority_step("Проверить нарушение доступности и восстановить чтение полномочий",
        "Оператор стенда с правами на сетевые правила или локальным доступом k3s", "authority-freshness-outage и authority-reader-recovery",
        "Проверить потерю связи на 40 секунд или Восстановить чтение полномочий", "authority-freshness-outage.test.mjs, authority-reader-recovery.test.mjs"),
    "адресный выпуск": release_step("Провести ограниченный выпуск или восстановить выбранный компонент",
        "scoped-release.mjs, restore-hot-go.mjs и application-restart.mjs",
        "Ограниченный выпуск, Перезапуск службы или Возврат к локальной сборке Go", "scoped-release.test.mjs"),
    "стабильный выпуск": release_step("Обновить компонент, интерфейс или инфраструктуру по закреплённым образам",
        "stable-…-release.mjs и stable-platform-infra.mjs",
        "Службы Go, Control Center, Проверка допуска образов, Инфраструктура платформы, Системные пакеты Helm, встроенные компоненты K3s и Traefik", "stable-go-release.test.mjs, stable-frontend-release.test.mjs"),
    "публичное переключение": release_step("Сменить публичные клиенты и направить трафик на подготовленные службы",
        "stable-public-identity-plan, stable-public-helm, stable-public-clients.mjs и stable-public-cutover.mjs",
        "Исходное состояние, Клиенты публичного входа, Публичные пакеты Helm или Переключение публичных адресов", "stable-public-cutover.test.mjs"),
    "план инфраструктуры": internal("Подготовить состав компонентов и планы Helm, сетевых маршрутов и входа",
        "Оператор с доступом к конфигурации выпуска", "Подготовка стабильного выпуска → stable-inventory, stable-…-plan и получение закреплённых пакетов",
        "stable-inventory.test.mjs, stable-public-identity-plan.test.mjs"),
    "доступ реестра": release_step("Настроить получение образов, маршрутизацию и состояние реестра на узле",
        "stable-node-registry, stable-registry-release, stable-pull-bootstrap и node-registry-host-route",
        "Зеркало, Подготовка получения образов, Служба реестра или Маршрут к реестру на узлах", "stable-node-registry.test.mjs",
        "Оператор Kubernetes и затронутого узла"),
    "исполнитель узла": internal("Установить или проверить маркер и локальную конфигурацию реестра на узле",
        "Ограниченный исполнитель узла", "Этап стабильного выпуска → stable-native-marker-worker.sh или stable-node-registry-worker.sh", "stable-native-marker.test.mjs, stable-node-registry.test.mjs"),
    "публикация образов": ("Подготовить, проверить и опубликовать образы выпуска",
        "Издатель с правом записи в конкретный реестр или оператор проверки состояния узлов",
        "Мастер → Выпуск → Интерфейс, Telegram и образы → Публикация образа в реестре или Проверка образов компонентов",
        "portable_change_delivery → component-publication и stable-image-publication. Официальный GHCR → publish-official-oci.yml → publish-official-oci.py",
        "Настольный. Регистрация образа и загрузка узлами проверяются отдельно. Выпуск в GHCR выполняется только в CI с допуском verify-github-owner-gate.sh",
        "test_portable_change_delivery.py, component-publication.test.mjs, stable-image-publication.test.mjs"),
    "сборка выпуска": internal("Подготовить исходники, инструменты и сборку выпуска, проверить происхождение образов",
        "CI или сборщик, для выгрузки ограниченное право записи в реестр", "Сборка выпуска → build-release.sh или build-stable-local.sh → сборщики и издатели OCI",
        "Сверка манифеста и дайджестов полученного выпуска"),
    "проверка выпуска": internal("Проверить источники и фиксацию версии, допуск запуска и ограничения профиля до публикации",
        "CI или оператор с чтением данных запуска и файлов выпуска", "Подготовка и проверка выпуска → оснастка проверки схем, входных артефактов и метаданных",
        "Отказ при подмене ревизии или дайджеста"),
    "пауза допуска": ("Приостановить или вернуть обработку допуска образов и проверить доказательства",
        "Оператор выпуска с правами на узле k3s", "Мастер → Выпуск → Исполнители и допуск образов → Пауза допуска образов",
        "portable_runner_delivery → image-admission-hold-delivery, image-admission-proof-hold и image-admission-quiesce",
        "Настольный. План паузы и квитанция, проверка остановки обработчиков, продолжение с места прерывания, восстановление и возврат",
        "test_portable_runner_delivery.py, image-admission-quiesce.test.mjs, image-admission-proof-hold.test.mjs"),
    "пауза почты": maintenance_step("Приостановить, заменить или возобновить обработчик почты",
        "control-plane-mailbox-maintenance и mailbox-worker-pause",
        "Обслуживание почты в Control Plane или Приостановить получение почты", "control-plane-mailbox-maintenance.test.mjs"),
    "переход исполнителей": ("Перевести исполнителей на новую политику, образ, назначение роли или полномочия",
        "Оператор выпуска со своим подключением к кластеру", "Мастер → Выпуск → Исполнители и допуск образов → Политика исполнителей",
        "portable_runner_delivery → default-runner-transition, runner-policy-transition, runtime-role-policy-binding и worker-grant-transition",
        "Настольный. Выбор набора служб, план с версиями и подтверждение поэтапной смены с проверкой старых исполнителей",
        "test_portable_runner_delivery.py, runner-policy-transition.test.mjs, worker-grant-transition.test.mjs"),
    "состояние служб": ("Сверить состав служб, процесс Pod, передачу лидерства, продолжение исполнения или доступность MCP",
        "Оператор целевой установки, с доступом к её БД для закрытых показателей. Для процесса Pod требуется узел staging",
        "Мастер → Выпуск → Контроллер и очередь → Проверить или Сверить результат",
        "portable_runtime → component-serving-readback, runtime-pod-observe, runtime-leader-handoff, runtime-continuation-content-readback и managed-mcp-health-readback",
        "Настольный. Для передачи лидерства нужен отдельный свободный стенд и подтверждение плана",
        "test_portable_observations_equivalence.py, test_portable_runtime.py, runtime-pod-observe.test.mjs, runtime-leader-handoff.test.mjs"),
    "ремонт метаданных": ("Удалить записи о вытесненных Pod Control Plane после проверки отсутствия процессов",
        "Оператор k3d-kodex с доступом к Docker, чтением состояния установки и правом удалить указанные Pod",
        "Мастер → Вход и сеть → Диагностика k3d → Очистка записей Control Plane",
        "evicted-pod-metadata-recovery.py → plan, apply, status",
        "Настольный. Только профиль web-only с тремя работающими репликами, сохранённой целью и проверкой UID и версий",
        "test_portable_diagnostics.py, [test_portable_diagnostics_equivalence.py](#сверка-диагностики-k3d-в-мастере-и-cli), test-evicted-pod-metadata-recovery"),
    "смена сеансов": ("Подготовить хранилище сеансов, политику cookies и окно смены билетов WebSocket",
        "Оператор стенда с правами чтения, создания и изменения нужных ресурсов, для копии нужен pods/exec",
        "Мастер → Выпуск → Сеансы и вход → Проверить изменения, Выполнить, Сверить по файлу",
        "portable_sessions → proxy-session-store, proxy-session-cookies и websocket-transition",
        "Настольный. Создание с отдельной проверкой готовности, закрытая копия, переключение и срок старых билетов. Вход проверяют отдельно",
        "test_portable_sessions.py, proxy-session-store.test.mjs, websocket-transition.test.mjs"),
    "зависимости клиента": ("Заменить согласованную пару исходников и кэша зависимостей интерфейса",
        "Оператор выпуска с доступом к каталогу зависимостей, Docker и Deployment интерфейса",
        "Мастер → Выпуск → Интерфейс, Telegram и образы → Зависимости интерфейса",
        "portable_change_delivery → frontend-dependency-transition.mjs",
        "Настольный. Контрольный план, план возврата, подтверждение и проверка готовности. Изменение обёрток требует отдельного выпуска",
        "test_portable_change_delivery.py, frontend-dependency-transition.test.mjs"),
    "связанные токены": ("Сверить парное обновление Control Plane и Integration Gateway для профиля персональных токенов",
        "Оператор с допуском на чтение состояния установки, узлов, PostgreSQL и журналов",
        "Мастер → Политика RPC → Сверить парное обновление служб → Собрать план, Повторно сверить план, Сверить итог",
        "paired-token-release-cli.mjs → проверка исполнителей, образов, подтверждений перехода и изоляции API",
        "Настольный. Только чтение в период изоляции API. План и итог не запускают обновление или возврат трафика",
        "test_portable_paired_release.py, paired-token-release-cli.test.mjs, paired-token-release-terminal.test.mjs"),
    "подключение Telegram": ("Создать ресурсы подключения, подготовить исходящий доступ и исправить состояние перехода",
        "Оператор выпуска с правами на целевые ресурсы Kubernetes",
        "Мастер → Выпуск → Интерфейс, Telegram и образы → Telegram. Исправление по плану в Миграциях и остановке служб",
        "portable_change_delivery → telegram-resource-create, telegram-egress-revision-candidate и telegram-port-repair",
        "Настольный. Создание без активации, загрузка образа, проверка после прерывания. telegram-authority-owner.native.mjs запускается только в изолированных тестах PostgreSQL",
        "test_portable_change_delivery.py, telegram-resource-create.test.mjs, telegram-port-repair.test.mjs"),
    "сканер": release_step("Обновить службу проверки артефактов", "artifact-scanner-release.mjs",
        "Сканер артефактов",
        "artifact-scanner-release.test.mjs, probe-artifact-antivirus.test.mjs, test-scanner-rollout-api"),
    "доступ API": ("Сверить сетевые ограничения доступа к Kubernetes API и обновить адреса",
        "Оператор кластера с допуском владельца или оператор локального стенда", "Мастер → Вход и сеть → Доступ к API",
        "portable_api_access → kubernetes-api-egress.sh и reconcile-local-api-egress.mjs",
        "Настольный. Проверка адресов цели, подтверждение и сверка политик и расписания проверки", "test_portable_api_access.py"),
    "служебный запуск": internal("Подготовить конфигурацию и проверить готовность внутри образа",
        "Идентичность соответствующего контейнера", "Манифест Kubernetes или точка входа образа → сценарий запуска контейнера", "Сверка манифеста и готовности компонента"),
    "диагностика стенда": internal("Подготовить диагностические данные для проверки локального стенда",
        "Разработчик с доступом к одноразовой среде", "Локальный прогон или проверка восстановления → служебные диагностические сценарии",
        "Сверка вывода без секретов и отказ для неверной цели"),
})


PROFILES.update({
    "файл Kubernetes": ("Экспортировать один локальный контекст, получить размер и SHA-256 закрытого файла",
        "Владелец личного подключения с локальным kubectl и правом читать свой kubeconfig",
        "/integrations → Мои подключения → Личное подключение Kubernetes → Подготовить загрузку",
        "managed-kubernetes-identity.py → локальная проверка. Веб принимает только метаданные",
        "Мастер → Вход и сеть → Файлы Kubernetes → Экспортировать контекст, получить метаданные",
        "test_portable_kubernetes.py, kubernetes-identity-setup.test.ts, test-managed-kubernetes-identity-setup"),
    "загрузка Kubernetes": ("Передать точный kubeconfig по разовому допуску и сверить результат",
        "Инициатор с личной привязкой и допуском, для проверки кластера get пространства kube-system",
        "/integrations → Мои подключения → Личное подключение Kubernetes → Подготовить загрузку, скачать допуск, сверить или отменить",
        "GET и POST /api/v1/me/integration-connections/{connectionRef}/kubernetes-setups, отмена по setupRef. Локальный клиент → broker по TLS",
        "Мастер → Вход и сеть → Файлы Kubernetes → Передать файл, сверить результат. После загрузки нужна проверка подключения в Control Center",
        "test_portable_kubernetes.py, kubernetes-identity-setup-api.test.ts, KubernetesIdentitySetupPanel.test.ts"),
    "данные Secret": ("Подготовить метаданные объекта Secret или изменения JSON, передать закрытое содержимое и сверить состояние",
        "Инициатор с соответствующей привязкой подключения и разовым допуском к цели и операции",
        "/integrations → Подключения → Защищённые данные Secret → Подготовить загрузку, скачать допуск, сверить или отменить",
        "GET и POST /api/v1/me/integration-connections/{connectionRef}/kubernetes-resource-materials, отмена по materialRef. Локальный клиент → broker по TLS",
        "Мастер → Вход и сеть → Файлы Kubernetes → Выбор операции, получение метаданных, передача и сверка. Изменение Secret требует отдельного допуска",
        "test_portable_kubernetes.py, kubernetes-resource-material.test.ts, kubernetes-resource-material-api.test.ts"),
    "вход клиента": ("Получить и сохранить локальную сессию для проверки файлов или перенаправления портов",
        "Пользователь с приватным входным файлом и доверенным адресом",
        "Мастер → Вход и сеть → Туннель Kubernetes → Создать сессию",
        "POST /api/v1/session → проверка текущей сессии через owner-session-client",
        "Настольный. Только новый файл в личном каталоге. При отказе прежняя сессия требует явного выбора",
        "owner-session-client.test.mjs, managed-kubernetes-port-forward-cli.test.mjs"),
    "источник файла": ("Прочитать доступный источник файла и состояние его очистки",
        "Инициатор исходного запуска с run.view, для исходных данных дополнительно видимость артефакта",
        "/integrations → Подключения → операции запуска Kubernetes → Проверить этот источник",
        "GET /api/v1/integration-invocations/{invocationRef}/kubernetes-file-inputs и /{sourceRef}",
        "Веб для доступного источника, размера файла, версии и состояния очистки", "test-managed-kubernetes-file-local, kubernetes-file-cleanup.test.ts"),
    "очистка файла": ("Повторно запустить очистку после исчерпания автоматических попыток",
        "Тот же инициатор, run.view, действующее artifact.upload и ремонт разрешён сервером",
        "/integrations → Подключения → источник файла → Возобновить очистку",
        "POST /api/v1/integration-invocations/{invocationRef}/kubernetes-file-inputs/{sourceRef}/cleanup-repair с версией очистки",
        "Веб при repairAvailable. Подтверждение версии и размера, отмена и повторная сверка при потере ответа", "kubernetes-file-cleanup.test.ts"),
    "профиль туннеля": ("Показать разрешённые пары портов и ограничения потока",
        "Пользователь с доступом к исходному запуску, узлу и потоку", "/integrations → Подключения → TCP-соединения разрешённого туннеля → Обновить сведения",
        "GET /api/v1/runs/{runRef}/nodes/{nodeRef}/kubernetes-stream-inputs", "Веб и мастер → Вход и сеть → Туннель Kubernetes → Найти потоки, прочитать профиль", "test_portable_kubernetes.py, kubernetes-port-forward.test.ts"),
    "локальный туннель": ("Связать выбранный порт на 127.0.0.1 с разрешённой парой потока",
        "Владелец локальной сессии и допуска к потоку, право занять локальный порт", "/integrations → Подключения → TCP-соединения разрешённого туннеля → Открыть соединение",
        "managed-kubernetes-port-forward.mjs forward → /api/v1/integration-invocations/{invocationRef}/kubernetes-streams/{streamRef}/port-forward-connections",
        "Веб открывает отдельное соединение. Мастер → Вход и сеть → Туннель Kubernetes → Прочитать профиль, открыть порты и остановить", "test_portable_kubernetes.py, test-managed-kubernetes-port-forward-local"),
    "распознавание изображения": internal("Собрать XLSX из одной рабочей копии по выбору сотрудника",
        "Разрешённый python3 в текущей рабочей области", "Команда сотрудника → python3 -I -m kodex_ocr → локальный файл", "test_kodex_ocr.py"),
    "запуск сотрудника": internal("Выполнить назначенный ход сотрудника",
        "Идентичность конкретной попытки с выданными правами", "Запуск или продолжение сессии → runtime-controller → agent-runner", "test-agent-runner"),
    "хранение артефактов": internal("Исполнить назначенную очистку артефактов по правилам хранения",
        "Исполнитель с отдельным допуском на очистку", "Задание хранения Control Plane → artifact-retention", "test-artifact-retention-claim-postgres"),
    "планировщик": internal("Проверить наступление срока запуска автоматизации",
        "Служебная идентичность планировщика", "Периодическая проверка automation-scheduler → Control Plane", "test-automation-scheduler"),
    "данные очереди": ("Сменить ревизию исходников контроллера с сохранением существующей очереди",
        "Оператор k3d-kodex с доступом к контроллеру и закреплённым исходникам",
        "Мастер → Выпуск → Контроллер и очередь → Обновить исходники с очередью",
        "portable_runtime → queued-runtime-source-update.mjs",
        "Настольный. Проверка состояния очереди, подтверждение плана и сверка обслуживаемой ревизии",
        "test_portable_runtime.py, queued-runtime-source-update.test.mjs"),
    "параметры стенда": ("Проверить запас места и состояние вытесненных Pod на стенде",
        "Оператор k3d-kodex с чтением метаданных узлов и kubelet. Для проверки процессов нужен локальный Docker",
        "Мастер → Вход и сеть → Диагностика k3d → Свободное место или Процессы вытесненных Pod",
        "staging-capacity-preflight.py, prove-k3d-evicted-pods.py. deploy-local.sh отдельно вызывает validate-terminal-jobs для проверки завершённых заданий",
        "Настольный. Отдельные пороги восстановления и ограниченной проверки, доказательство остановки процессов без удаления",
        "test_portable_diagnostics.py, [test_portable_diagnostics_equivalence.py](#сверка-диагностики-k3d-в-мастере-и-cli), test-staging-capacity-preflight"),
    "проекция каталога": internal("Собрать закреплённую поисковую проекцию моделей без изменения настроек провайдера",
        "Сборщик с проверяемыми входными файлами и дайджестами", "Обновление данных сборки → model-provider-catalog-refresh.py",
        "test_model_provider_catalog_refresh.py"),
    "образы стенда": internal("Собрать, загрузить и проверить локальные образы выбранных компонентов",
        "Разработчик с локальным сборщиком и доступом к реестру стенда", "Развёртывание dev.sh up → локальная сборка и загрузка образов",
        "test_build_local_backup_controller.py и проверка состава локального образа"),
    "перенастройка стенда": ("Сменить версии ограничений локальных исполнителей либо согласовать материалы и доступ",
        "Оператор одноразового стенда с доступом к целевым политикам",
        "Мастер → Установка → Перенастройка стенда",
        "portable_local_transition → transition-runtime-initializer-mounts.py, recover-local-image-admission-reader, reconcile-local-material и reconcile-local-proxy-session-store",
        "Настольный. Миграцию правил в манифесте выполняет deploy-local.sh через migrate-worker-grant-strategy.sh. Запись материалов и создание хранилища сеансов при запуске выполняет dev.sh",
        "test_portable_local_transition.py, test_transition_runtime_initializer_mounts.py"),
    "локальная ёмкость": ("Проверить и изменить резерв диска, размещение данных или лимит CPU PostgreSQL",
        "Оператор локального узла с разрешением на конкретное изменение",
        "Мастер → Вход и сеть → Ресурсы локального стенда → Подготовить план, Применить, Сверить состояние",
        "portable_capacity → local-node-storage.py, local-root-reserve.py, local-postgresql-cpu.py",
        "Настольный. Только локальный узел. Перенос, продолжение, исправление загрузки, возврат или удаление прежней копии подтверждаются отдельно",
        "test_portable_capacity.py"),
    "локальные кэши": ("Проверить принадлежность локальных артефактов сборки и очистить выбранные файлы",
        "Владелец локальных каталогов сборки. Для образов на узлах нужен доступ к k3d-kodex и Docker",
        "Мастер → Установка → Локальные кэши или Кэш исполнителей на узлах",
        "portable_local_cache → local-*-cache.py, portable_node_cache → node-runner-cache.py",
        "Настольный. Экспорт и очистка по плану. Только архив разработки #1797 исключён. transfer-own-runner-oci.py содержит закрытый список 12 исходников, discard-moved-runner-oci.py привязан к прежнему каталогу и отпечатку, discard-abandoned-runner-oci.py к SOURCES[10]. Эти три программы не принимают новые архивы установки",
        "test_portable_local_cache.py, test_portable_node_cache.py"),
    "локальный вход": internal("Ввести защищённые данные в изолированной локальной сессии владельца",
        "Владелец локального стенда", "Приёмка SSO, подключения интеграции или проектного секрета → локальный клиент и разрешённый интерфейс",
        "Сверка отсутствия закрытых данных в журнале"),
    "пробный запуск": internal("Выполнить проверку отдельной службы или временной среды и собрать безопасный результат",
        "Исполнитель приёмки с доступом к изолированному стенду", "Проверка стенда → локальные испытания интеграций и инструментов",
        "Сверка результата и удаления временных ресурсов"),
})


# В смешанных командах новая ветвь диспетчера требует явного решения о правах
# и интерфейсе. Перезапись документа сама по себе не закрывает этот пробел.
MODE_PROFILES = {
    "tools/install/portable_session_watch.py": {"проверка архива": ("watch",)},
    "tools/install/portable_image_evidence.py": {"отчёт образа": ("verify",)},
    "tools/install/portable_teleport.py": {
        "доступ к хосту": ("host", "resume", "route", "client", "login", "review", "apply", "readback"),
    },
    "tools/install/portable_ssh.py": {
        "доступ SSH": ("policy", "plan", "install", "revoke", "review", "apply", "readback"),
    },
    "tools/install/portable_api_access.py": {
        "доступ API": ("policy", "reconcile", "timer", "review", "apply", "readback"),
    },
    "tools/install/portable_public_edge.py": {
        "публичный вход": ("bootstrap", "plan", "apply", "recover", "rollback", "peer-plan", "rebind", "boot-plan",
                            "boot", "reconcile", "review", "readback"),
    },
    "tools/install/portable_runner_delivery.py": {
        "переход исполнителей": ("policy", "default", "binding", "worker", "prepare", "inspect", "plan", "apply", "recovery-plan", "recovery-apply", "review"),
        "пауза допуска": ("proof", "pause", "delivery", "observe", "resume", "receipt", "recover", "recover-resume",
                           "open-plan", "open", "open-resume", "rollback", "rollback-observe", "rollback-resume"),
    },
    "tools/install/portable_change_delivery.py": {
        "зависимости клиента": ("frontend", "rollback-plan", "observe", "review", "receipt"),
        "публикация образов": ("registry", "components", "retained-plan", "prepare", "readback", "qualify"),
        "подключение Telegram": ("telegram", "egress", "port", "plan", "apply", "status"),
    },
    "tools/install/portable_upgrade_delivery.py": {
        "подготовка обновления": ("prepare", "capture", "review"),
        "обновление установки": ("apply", "observe", "receipt"),
        "восстановление установки": ("resume", "inspect"),
    },
    "tools/install/portable_local_transition.py": {
        "перенастройка стенда": ("initializer", "reader", "egress", "proxy", "review", "apply", "readback"),
    },
    "tools/install/portable_cleanup.py": {
        "чистка установки": ("inventory", "admission", "producers", "workloads", "pods", "storage", "claims", "objects",
                             "namespaces", "image-plan", "images", "review", "apply", "readback"),
    },
    "tools/install/portable_local_cache.py": {
        "локальные кэши": ("build", "oci", "host", "go", "material", "list", "review", "apply", "readback"),
    },
    "tools/install/portable_node_cache.py": {
        "локальные кэши": ("plan", "export", "review", "apply", "readback"),
    },
    "tools/install/portable_trust_delivery.py": {
        "выдача полномочий": ("assets", "material", "migration", "activate-login", "preflight"),
        "доставка доверия": ("schema", "image", "source", "sidecar", "plan", "apply", "status", "nodes", "observe", "review",
                               "apply-migration", "observe-migration", "apply-publisher", "observe-publisher", "rollback", "receipt"),
    },
    "tools/install/portable_local_secret.py": {
        "локальные секреты": ("orphan", "reset", "review", "apply", "readback"),
    },
    "tools/install/portable_database.py": {
        "проверка БД": ("check", "control-plane", "email-bridge", "internal-rpc-authority", "review"),
        "ремонт прав копии": ("repair", "apply", "readback"),
    },
    "tools/install/portable_runtime.py": {
        "данные очереди": ("queue",),
        "состояние служб": ("component", "handoff", "pod", "continuation", "mcp", "review", "apply", "readback"),
    },
    "tools/install/portable_capacity.py": {
        "локальная ёмкость": ("cpu", "reserve", "apply", "resume", "retire", "rollback", "repair-boot", "plan", "observe"),
    },
    "tools/install/portable_authority_restore.py": {
        "начало восстановления доверия": ("review", "apply", "readback", "prepare"),
        "завершение восстановления доверия": ("complete",),
    },
    "tools/install/portable_sessions.py": {
        "смена сеансов": ("install", "fresh", "cookies", "cutover", "backup", "window", "retire", "review", "apply", "readback"),
    },
    "tools/install/portable_backup_run.py": {
        "резерв по запросу": ("backup-reviewed", "review", "apply", "receipt"),
        "срок хранения": ("retain-reviewed",),
        "пробное восстановление": ("restore-drill-reviewed",),
    },
    "tools/install/portable_drill.py": {
        "подготовка пробы": ("render-pull", "render-backup", "render-readback", "render-restore", "render-approval",
            "custody-plan", "custody-apply", "custody-readback", "restore-inputs", "restore-inputs-readback",
            "capture", "cleanup-resource", "readback-absence", "review", "apply", "receipt"),
        "доступ резерва": ("reader-plan", "reader-apply", "reader-readback"),
        "учётная запись S3": ("static-plan", "static-return-patch", "static-broken-pod-delete", "static-apply",
            "static-readback", "static-return", "static-recover-pod"),
    },
    "tools/install/portable_manual_route.py": {
        "ручной маршрут": ("extract", "export-request", "plan", "approve", "apply-next", "readback", "reconcile",
            "acknowledge", "review", "apply"),
        "проверка маршрута": ("tls",),
    },
    "tools/install/portable_maintenance.py": {
        "управление миграцией": ("migration", "review", "apply", "receipt", "plan", "inspect", "stop", "resume",
            "abort", "check", "retry", "handoff", "activate", "start-readers",
            "github-repository-scope", "workspace-unbound-stop", "workspace-archive-abi",
            "opencode-native-sessions", "workflow-workspace", "managed-workspace", "artifact-optional-antivirus",
            "integration-resource-policies", "integration-resource-policies-backup", "authority-proof-counter",
            "authority-proof-counter-backup", "jira-create-fields", "jira-create-fields-backup",
            "personal-credentials", "personal-credentials-backup", "platform-oidc-identity",
            "platform-oidc-identity-backup", "workflow-content-page", "workflow-content-page-backup",
            "workflow-pdlc", "workflow-pdlc-backup", "github-pr", "github-pr-backup", "github-autonomous",
            "github-autonomous-backup", "workspace-restore", "workspace-volume-ssh", "workflow-upstream-rework",
            "workflow-exception-context", "workflow-review-qa-evidence", "legacy-workflow-rework", "ssh-compose",
            "server-workflow", "project-purge-authority", "owner-gate-expiry", "outbox-index",
            "repository-bundle", "legacy", "mailbox-observation", "materialization-global",
            "default-runner-readiness", "artifact-retention-trigger", "runtime-profile-default",
            "prompt-service-v3", "provider-managed-renewal", "provider-financial-observations",
            "artifact-antivirus-admission", "project-purge-recovery", "project-purge-indexed-graph",
            "project-purge-audit-references", "project-purge-deferred-graph",
        ),
        "миграция профиля": (
            "workflow-file-provenance-backup", "personal-integrations", "sentry-observability",
            "telegram-notifications",
        ),
        "миграция с резервом": (
            "github-repository-scope-backup", "workspace-backup", "personal-integrations-backup",
            "sentry-observability-backup", "telegram-notifications-backup",
        ),
        "остановка резерва": ("backup-stop", "backup-resume", "backup-unbound", "cancel-stop", "status"),
        "отмена остановки": ("api-close", "api-open", "api-cancel"),
        "пауза почты": ("worker", "mail", "pause", "replace"),
        "подготовка миграции": ("archive", "adoption", "continuity"),
        "ремонт миграции": ("artifact-socket-repair", "artifact-grant-repair", "artifact-grant-catalog",
            "observability-repair", "egress-revision-repair"),
    },
    "tools/install/portable_authority.py": {
        "наблюдение доверия": ("freshness-status", "freshness-watch", "review", "apply", "receipt"),
        "активация доверия": ("freshness-activate",),
        "наблюдение ротации": ("status", "rotation-watch"),
        "прерывание ротации": ("abort",),
        "происхождение": ("repair",),
        "наблюдатель доверия": ("watcher",),
        "возврат доверия": ("outage", "readers"),
    },
    "tools/install/portable_release_steps.py": {
        "адресный выпуск": ("application-restart", "restore-hot-go", "scoped-release"),
        "стабильный выпуск": ("plan", "apply", "status", "stable-go-release", "stable-frontend-release",
            "stable-admission-release", "stable-platform-infra", "stable-system-helm-release",
            "stable-native-addon-release", "stable-native-traefik-release"),
        "доступ реестра": ("stable-node-registry", "stable-pull-bootstrap", "stable-registry-release",
            "node-registry-host-route"),
        "публичное переключение": ("stable-public-clients", "stable-public-cutover", "stable-public-helm",
            "stable-public-identity-plan"),
        "сканер": ("artifact-scanner-release",),
    },
    "tools/install/portable_components.py": {
        "состав установки": ("plan", "apply", "status"),
        "подготовка хоста": ("host",),
        "сброс хоста": ("reset-plan", "reset-apply", "reset-status"),
        "вход и сертификаты": ("cert-manager", "identity"),
        "панели": ("management",), "установка служб": ("registry", "trust"),
        "GitHub и ARC": ("arc",), "поставка Actions": ("platform",), "материалы": ("secrets",),
    },
    "tools/install/portable_paired_release.py": {
        "связанные токены": ("plan", "status", "terminal-status"),
    },
    "tools/install/portable_provider.py": {
        "первичный провайдер": ("validate", "preset-zai-coding-plan", "prepare-registration", "prepare-auth",
                                "verify-metadata", "seed", "recover", "import"),
    },
    "tools/install/portable_release_discovery.py": {
        "поиск выпуска": ("discover", "poll", "record", "status"),
    },
    "tools/install/portable_sandbox.py": {
        "изоляция провайдера": ("enable", "disable", "reconcile", "plan", "apply", "readback", "resume"),
    },
    "tools/install/portable_diagnostics.py": {
        "параметры стенда": ("recovery", "bounded-qa", "prove"),
        "ремонт метаданных": ("plan", "apply", "status"),
    },
    "tools/install/portable_keys.py": {
        "возврат ключей": ("state", "preserve", "export", "restore"),
        "смена ключей": ("prepare", "rotate"), "ключ SSH": ("keygen", "verify"),
    },
    "tools/install/portable_kubernetes.py": {
        "файл Kubernetes": ("export", "inspect"), "загрузка Kubernetes": ("upload", "observe"),
        "данные Secret": ("kubernetes.create", "kubernetes.replace", "kubernetes.apply", "kubernetes.edit", "kubernetes.patch"),
    },
    "tools/install/portable_kubernetes_tunnel.py": {
        "вход клиента": ("login",), "профиль туннеля": ("list", "next", "profile"),
        "локальный туннель": ("forward", "stop"),
    },
    "tools/dev/managed-kubernetes-identity.py": {
        "файл Kubernetes": ("export", "inspect"), "загрузка Kubernetes": ("upload", "observe"),
    },
    "tools/dev/managed-kubernetes-file.mjs": {
        "вход клиента": ("login",),
        "источник файла": ("list", "get", "cleanup-list", "cleanup-get"),
        "очистка файла": ("cleanup-repair",),
    },
    "tools/dev/managed-kubernetes-port-forward.mjs": {
        "вход клиента": ("login",), "профиль туннеля": ("list", "profile"), "локальный туннель": ("forward",),
    },
    "dev.sh": {"стенд": ("up", "down", "identity", "status", "smoke", "e2e", "full-e2e")},
    "tools/dev/remote-dev.sh": {
        "стенд": ("host-preflight", "host-apply", "host-readback", "up", "status", "smoke", "e2e", "acceptance", "down"),
        "доступ к хосту": ("teleport",),
        "локальные секреты": ("orphan-plan", "orphan-apply", "reset-local"),
    },
    CONTROL: {
        "потоки": ("broker bootstrap",),
        "проверка БД": ("check", "status"),
        "миграция": ("up",),
        "миграция профиля": ("up-artifact-retention-grant-catalog", "up-personal-integrations",
            "up-sentry-observability", "up-telegram-notifications", "up-workflow-file-provenance"),
        "миграция с резервом": ("up-github-repository-scope-backup-compatible", "up-workspace-backup-compatible",
            "up-personal-integrations-backup-maintenance", "up-sentry-observability-backup-maintenance",
            "up-telegram-notifications-backup-maintenance"),
        "ремонт прав копии": ("restore-workspace-backup-acl", "inspect-workspace-backup-acl", "restore-workspace-backup-acl-reviewed"),
    },
    MAIL: {"проверка БД": ("status",), "миграция": ("up",)},
    AUTHORITY: {
        "проверка БД": ("status",),
        "миграция": ("up",),
        "выдача полномочий": ("up-artifact-retention-issuer",),
        "наблюдение доверия": ("freshness-status", "freshness-watch"),
        "активация доверия": ("freshness-activate",),
        "наблюдение ротации": ("rotation-status", "rotation-watch"),
        "прерывание ротации": ("rotation-abort",),
        "происхождение": ("legacy-provenance-repair",),
    },
    RESTORE_OPERATOR: {
        "начало восстановления доверия": ("inspect-manifest", "prepare", "prepare-reviewed"),
        "завершение восстановления доверия": ("complete", "complete-reviewed"),
    },
    "tools/install/portable_backup_catalog.py": {
        "сверка резерва": ("inspect-candidate", "verify-reviewed"),
        "чтение резерва": ("list-verified", "inspect-backup", "inspect-verification"),
        "чтение пробы": ("inspect-restore-drill",),
        "готовность восстановления": ("preflight-restore",),
        "чтение целей": ("inspect-restore-targets", "inspect-restore-cleanup"),
        "очистка пробы": ("cleanup-restore-drill",),
    },
    "tools/install/portable_restore_targets.py": {
        "отпечаток целей": ("targets-check", "targets-save", "targets-readback"),
    },
    "tools/install/portable_release_acquisition.py": {
        "получение выпуска": ("release-review", "release-save", "release-readback"),
        "подготовка обновления": ("release-stage",),
    },
    BACKUP: {
        "фоновый резерв": ("serve",),
        "резерв по запросу": ("backup", "inspect-backup-policy", "backup-reviewed"),
        "чтение резерва": ("list-verified", "inspect-backup", "inspect-verification"),
        "сверка резерва": ("inspect-candidate", "verify", "verify-reviewed"),
        "срок хранения": ("retain", "inspect-retention", "retain-reviewed"),
        "отпечаток целей": ("fingerprint-targets",),
        "готовность восстановления": ("preflight-restore",),
        "пробное восстановление": ("restore-drill", "restore-drill-reviewed"),
        "чтение пробы": ("inspect-restore-drill",),
        "чтение целей": ("inspect-restore-targets", "inspect-restore-cleanup"),
        "очистка пробы": ("cleanup-restore-drill",),
    },
    "services/internal/secret-broker/cmd/secret-draft-keys/main.go": {
        "ключи черновиков": ("check", "copy", "generate", "guard-check"),
        "смена ключей": ("rotate",),
    },
    "tools/install/bootstrap-secret-drafts.sh": {
        "ключи черновиков": ("ensure",), "смена ключей": ("rotate",), "возврат ключей": ("restore",),
    },
    "install.sh": {
        "запуск мастера": ("--desktop", "--portable-wizard"),
        "получение выпуска": ("--signed-release",),
        "вход поставки": ("--portable-release",),
        "состав установки": ("host", "cert-manager", "identity", "trust", "management", "registry", "arc", "secrets", "platform"),
    },
    PORTABLE: {
        "применение": ("plan", "preflight", "preflight-install", "apply", "readback"),
        "обновление установки": ("upgrade",),
        "продолжение": ("resume-authority-published", "resume-authority-bootstrap"),
        "восстановление установки": ("resume-workloads",),
    },
    "tools/install/deploy-platform.sh": {
        "фазы поставки": ("defer-public-tls", "prepare-preflight", "preflight", "apply", "readback"),
        "обновление установки": ("upgrade",),
        "продолжение": ("resume-authority-published", "resume-authority-bootstrap"),
        "восстановление установки": ("resume-workloads",),
    },
    UPDATE: {
        "подпись выпуска": ("prepare",),
        "получение выпуска": ("acquire", "review"),
        "подготовка обновления": ("stage", "verify-stage"),
        "проверка выпуска в браузере": ("verify",),
        "поиск выпуска": ("discover", "select", "poll", "record", "status"),
    },
    "tools/install/provider_catalog_rollout.py": {
        "публикация маршрутов": ("check-next", "serve"),
        "ручной маршрут": ("extract", "export-request", "plan", "approve", "apply-next", "readback", "reconcile"),
    },
    "tools/release/component-api-maintenance.mjs": {
        "обслуживание": ("plan", "apply", "close", "open", "status"),
        "отмена остановки": ("cancel",),
    },
    "tools/release/authority-rotation-transition.mjs": {
        "обслуживание": ("plan", "apply", "observe", "resume", "rotate", "status"),
        "прерывание ротации": ("abort",),
    },
    "tools/release/authority-freshness-transition.mjs": {
        "миграция": ("up",),
        "наблюдение доверия": ("freshness-status", "freshness-watch"),
        "активация доверия": ("freshness-activate", "plan", "apply", "observe"),
    },
    "tools/release/control-plane-migration.mjs": {
        "управление миграцией": ("plan", "apply", "inspect", "stop", "resume", "abort", "check", "retry", "handoff", "activate", "start-readers"),
        "ремонт миграции": ("plan-artifact-socket-repair", "apply-artifact-socket-repair", "plan-artifact-grant-repair",
            "apply-artifact-grant-repair", "plan-artifact-grant-catalog", "apply-artifact-grant-catalog",
            "plan-egress-revision-repair", "apply-egress-revision-repair", "plan-observability-repair", "apply-observability-repair"),
    },
}


def group_modes(path, modes):
    if path not in MODE_PROFILES:
        return [(profile(path), modes)]
    groups = MODE_PROFILES[path]
    expected = [name for names in groups.values() for name in names]
    if sorted(expected) != sorted(modes):
        raise ValueError(f"{path}: review command mapping, discovered {sorted(modes)}, expected {sorted(expected)}")
    return [(key, list(names)) for key, names in groups.items()]


def registered_paths():
    result = {}

    def add(directory, groups):
        for key, names in groups.items():
            for name in names.split():
                path = str(Path(directory) / name)
                if path in result or path in MODE_PROFILES:
                    raise ValueError(f"{path}: conflicting operation profiles")
                result[path] = key

    # Явные технические точки входа. Для нового пути нужен профиль даже при --write.
    add("tools/install", {
        "восстановление установки": "portable_workload_profile.py",
        "GitHub и ARC": "configure-github.sh",
        "возврат ключей": "draft-key-recovery.py",
        "вход и сертификаты": "bootstrap-cert-manager.sh prepare-keycloak-smtp.py verify-oidc-target.sh",
        "готовность": "maintenance_availability_queue.py portable_availability.py",
        "доступ NATS": "materialize-nats-runtime-users.sh reconcile-nats-runtime-users.sh",
        "изоляция провайдера": "provider_sandbox_transition.py",
        "исполнитель установки": "maintenance_backup_service.py",
        "канал": "maintenance_channel.py",
        "копия базы": "maintenance_backup.py maintenance_backup_queue.py portable_backup.py portable_rehearsal.py",
        "маршруты": "provider_catalog_online.py provider_route_review.py",
        "мастер": "portable_desktop.py portable_wizard.py portable_operation.py portable_local_history.py",
        "обновление установки": "portable_queue_upgrade.py",
        "материалы": (
            "egress_bootstrap_projection.py egress_secret_access.py email_projection.py generate-material.sh "
            "materialize-secrets.sh reconcile-pull-docker-config.sh"
        ),
        "обслуживание": "portable_policy.py",
        "пробное восстановление": "portable_restore_authority.py",
        "параметры поставки": (
            "buildkit_runtime_profile.py clamav_profile.py component_image_profile.py dns-address-normalization.sh "
            "image_policy_inputs.py kubernetes_api_profile.py load-env.sh local_object_storage_tls.py "
            "native_integration_egress.py observability_profile.py observability_qualification.py "
            "oidc_authority_profile.py promoted_registry.py provider_sandbox_profile.py registry_source.py "
            "render-image-admission-no-observability.sh ssh_identity_profile.py ssh_qualification_profile.py "
            "workspace_storage_profile.py write-env-file.sh"
        ),
        "первичный провайдер": "model-provider.py provider-bootstrap.py",
        "подготовка хоста": "configure-ipv6-ingress-bridge.sh configure-node-registry.sh node-registry-activation.sh prepare-host.sh",
        "поставка Actions": "release-platform.sh",
        "проба провайдера": "provider_probe_rollout.py",
        "проверка маршрута": "model_provider_tls_proof.py provider_catalog_request.py local_model_network.py",
        "проверка обновления": (
            "bootstrap_migration_adoption.py bootstrap_migration_custody.py bootstrap_migration_rollout.py "
            "bootstrap_upgrade.py"
        ),
        "проверки установки": "assistant_readback.py portable_preflight.py portable_storage_probe.py",
        "профиль установки": "deployment_profile.py portable_deployment_profile.py",
        "публикация маршрутов": "provider_catalog_service.py",
        "сборка выпуска": "artifact-download.sh",
        "сброс хоста": "reset-host.sh",
        "состояние установки": (
            "bootstrap_completion.py capture_release_installation.py installation_parked_queue.py "
            "verified_installed_release.py"
        ),
        "фазы поставки": (
            "authority_registry.py ensure_namespace.py portable_state.py release_materializer.py target_kubectl.py"
        ),
    })
    add("tools/release", {
        "адресный выпуск": "application-restart.mjs restore-hot-go.mjs scoped-release.mjs",
        "возврат доверия": "authority-freshness-outage.mjs authority-reader-recovery.mjs",
        "выдача полномочий": (
            "artifact-retention-issuer-assets.mjs artifact-retention-issuer-material.mjs "
            "artifact-retention-issuer-migration.mjs"
        ),
        "доказательства схемы": (
            "generate-authority-proof-counter-proof.py generate-github-autonomous-proof.py generate-github-pr-proof.py "
            "generate-github-repository-scope-proof.py generate-jira-create-fields-proof.py "
            "generate-personal-credentials-proof.py generate-personal-integrations-proof.py "
            "generate-platform-oidc-identity-proof.py generate-sentry-observability-proof.py "
            "generate-session-workspace-proof.py generate-telegram-notifications-proof.py "
            "generate-workflow-content-page-proof.py generate-workflow-pdlc-proof.py "
            "generate-workflow-review-qa-proof.py generate-workspace-backup-compatibility.py "
            "generate-workspace-checkpoint-proof.py generate-workspace-restore-proof.py "
            "generate-workspace-volume-ssh-proof.py"
        ),
        "доставка доверия": (
            "authority-distribute-status-migration.mjs authority-publisher-image.mjs "
            "authority-rotation-source-delivery.mjs authority-sidecar-rollout.mjs"
        ),
        "доступ реестра": (
            "node-registry-host-route.mjs stable-node-registry.mjs stable-pull-bootstrap.mjs stable-registry-release.mjs"
        ),
        "зависимости клиента": "frontend-dependency-transition.mjs",
        "исполнитель узла": "stable-native-marker-worker.sh stable-node-registry-worker.sh",
        "материалы доверия": (
            "authority-executable-readback.mjs authority-freshness-capability.mjs authority-freshness-job-proof.mjs "
            "authority-rotation-source-capability.mjs"
        ),
        "наблюдатель доверия": "authority-freshness-job-proof-watcher.mjs",
        "обслуживание": "component-api-traffic.mjs control-plane-policy-projection.mjs",
        "остановка резерва": "backup-controller-maintenance-cli.mjs",
        "параметры поставки": "render-web-only.sh",
        "пауза допуска": "image-admission-hold-delivery.mjs image-admission-proof-hold.mjs image-admission-quiesce.mjs",
        "пауза почты": "control-plane-mailbox-maintenance.mjs mailbox-worker-pause.mjs",
        "переход исполнителей": (
            "default-runner-transition.mjs runner-policy-transition.mjs runtime-role-policy-binding.mjs "
            "worker-grant-transition.mjs"
        ),
        "план инфраструктуры": (
            "fetch-stable-charts.mjs stable-inventory.mjs stable-native-plan.mjs "
            "stable-system-helm-plan.mjs"
        ),
        "подготовка миграции": "component-migration-adoption.mjs component-migration-archive.mjs",
        "подключение Telegram": (
            "telegram-authority-owner.native.mjs telegram-egress-revision-candidate.mjs telegram-port-repair.mjs "
            "telegram-resource-create.mjs"
        ),
        "проверка выпуска": (
            "control-api-drain-profile.mjs frontend-drain-profile.mjs image-admission-hold-capability.mjs "
            "policy-tools-metadata.mjs portable-runner-target-cli.mjs runner-binary-provenance.py schema-heads.py "
            "service-identity-policy.mjs validate-host-cidr.go validate-image-dockerfile-path.sh "
            "validate-release-lock.sh verify-github-build-run.sh verify-github-owner-gate.sh "
            "verify-observability-parser-profile.py"
        ),
        "происхождение": "authority-legacy-provenance-repair.mjs",
        "публикация образов": "component-publication.mjs publish-official-oci.py stable-image-publication.mjs",
        "публичное переключение": ("stable-public-clients.mjs stable-public-cutover.mjs stable-public-helm.mjs "
            "stable-public-identity-plan.mjs"),
        "ремонт метаданных": "evicted-pod-metadata-recovery.py",
        "сборка выпуска": (
            "build-recipe.py build-release.sh build-stable-local.sh buildctl-chunked.py create-application-source.mjs "
            "install-render-tools.sh oci-publisher/cmd/oci-publisher/main.go pin-backup-controller-release.sh "
            "prepare-application-source.mjs publish-stable-image-worker.sh role-base-source.py "
            "role-image-input-publisher/main.go shims/docker"
        ),
        "связанные токены": (
            "paired-authority-publisher-read.mjs paired-runtime-absence.py paired-token-native-join.mjs "
            "paired-token-release-cli.mjs"
        ),
        "смена сеансов": "proxy-session-cookies.mjs proxy-session-store.mjs websocket-transition.mjs",
        "состояние служб": (
            "component-serving-readback.mjs managed-mcp-health-readback.mjs runtime-continuation-content-readback.mjs "
            "runtime-leader-handoff.mjs runtime-pod-observe.mjs"
        ),
        "стабильный выпуск": (
            "stable-admission-release.mjs stable-frontend-release.mjs stable-go-release.mjs "
            "stable-native-addon-release.mjs stable-native-traefik-release.mjs stable-platform-infra.mjs "
            "stable-system-helm-release.mjs"
        ),
    })
    add("tools/deploy", {
        "вход и сертификаты": "configure-keycloak.sh keycloak-session-policy.py",
        "доступ API": "kubernetes-api-egress.sh reconcile-local-api-egress.mjs",
        "доступ NATS": "configure-nats-application-account.sh materialize-nats-operator-files.sh",
        "копия базы": "control-plane-pre-migration-backup.mjs",
        "материалы": "generate-identity-material.sh keycloak-private-request.sh materialize-identity-secrets.sh",
        "сканер": "artifact-scanner-release.mjs",
    })
    add("tools/dev", {
        "данные Secret": "managed-kubernetes-resource-material.py",
        "данные очереди": "queued-runtime-source-update.mjs",
        "диагностика стенда": (
            "provider-failure-capture.py provider-input-ack-capture.py provider-network-probe.go "
            "refresh-image-admission-diagnostics.mjs refresh-image-admission-transport-trace.mjs "
            "restore-image-admission-script.mjs"
        ),
        "доступ резерва": "scoped_backup_reader.py",
        "локальная ёмкость": "local-node-storage.py local-postgresql-cpu.py local-root-reserve.py",
        "локальные кэши": (
            "discard-abandoned-runner-oci.py discard-moved-runner-oci.py local-build-cache.py local-go-build-cache.py "
            "local-host-image-cache.py local-material-install-cache.py local-oci-cache.py node-runner-cache.py "
            "transfer-own-runner-oci.py"
        ),
        "локальные секреты": "reset-local.sh runtime-secret-maintenance.sh",
        "локальный вход": (
            "project-secret-owner-ui-broker.mjs project-secret-owner-ui-input.mjs protected-owner-ui-input.mjs "
            "protected-secret-input.mjs"
        ),
        "образы стенда": (
            "build-local-backup-controller.sh build-local-control-plane.sh build-local-image-supply-chain.sh "
            "build-local-integration.sh build-local-runner.sh build-local-session-archive.sh build-local-stt.sh "
            "check-workspace-command-image.py ensure-local-buildx-builder.sh import-local-image.sh "
            "seed-local-image-supply-chain.sh"
        ),
        "параметры стенда": "prove-k3d-evicted-pods.py staging-capacity-preflight.py",
        "перенастройка стенда": (
            "migrate-worker-grant-strategy.sh reconcile-local-material.sh reconcile-local-proxy-session-store.mjs "
            "recover-local-image-admission-reader.mjs transition-runtime-initializer-mounts.py"
        ),
        "подготовка пробы": "scoped_backup_drill.py",
        "пробный запуск": (
            "email-agent-acceptance.mjs email-mailbox-acceptance.mjs local-role-image-supply-chain-e2e.mjs "
            "opencode-cluster-qualification.py probe-artifact-antivirus.mjs release-http-acceptance.mjs "
            "role-image-acceptance.mjs role-image-forward-upgrade.mjs role-image-native-plan.mjs "
            "role-image-runtime-proof.mjs stt-http-acceptance.mjs workspace-volume-native-probe.py"
        ),
        "проекция каталога": "model-provider-catalog-refresh.py",
        "сборка": (
            "cleanup-completed-worktrees.py github-api-environment-plan.mjs github-body-preflight.py "
            "operation_inventory.py prepare-operator-manifest.mjs selfdev-journal-archive.mjs source-git-trust.mjs"
        ),
        "доступ к хосту": "install-tsh-client.sh",
        "стенд": (
            "bootstrap-cluster.sh bootstrap-local-https.py component-manifest.mjs configure-k3d-edge.sh "
            "configure-k3d-node-registry.sh configure-local-api-endpoint.sh configure-local-ingress-timer.sh "
            "configure-local-node-registry.sh configure-provider-sandbox.sh deploy-local.sh "
            "email-mailbox-materialization-fixture.mjs frontend-cache-identity.sh full-local-e2e.sh "
            "go-hot-instance-root.sh go-shutdown-budget.sh htpasswd.py "
            "install-user-material-tools.sh install-user-nss-tools.sh install-user-render-tools.sh "
            "lib/cluster-identity.sh lib/identity-fixture.sh lib/local-credentials.sh lib/local-image-build.sh "
            "lib/node-registry.sh lib/user-tool-input.sh local-vite-route.py local_credentials.py local_hot_reload.py "
            "preflight-public-hosts.sh prepare-e2e-oidc-group.sh prepare-email-acceptance-input.mjs "
            "prepare-k3d-hot-reload-cluster.sh prepare-local-access-identities.sh prepare-local-credentials.sh "
            "prepare-local-integration-fixture.sh prepare-playwright-browser.sh prepare-smoke-output.sh "
            "prime-frontend-cache.sh prime-go-cache.py prime-render-go-cache.py read-local-mail-configuration.sh "
            "reconcile-local-ingress.sh render-current-local.sh render-local-mail.sh render-local.sh "
            "resolve-local-dockerfile-frontend.sh resolve-local-profile.sh run-authority-socket-init.sh run-frontend.sh "
            "run-go-command.sh run-go-hot-child.sh run-go-hot-reload.sh stale-playwright-processes.mjs "
            "stt-fixture-setup.mjs trusted_cluster_render.py "
            "verify-discovery-readback.sh verify-hot-reload.sh verify-local-email-render.sh "
            "verify-local-integration-render.sh verify-local-profile-render.sh "
            "verify-local-session-archive-publication.py verify-local-stt-render.sh verify-provider-affinity.sh "
            "workspace-packages/install.sh workspace_packages.py"
        ),
        "учётная запись S3": "static_backup_identity_operator.py static_backup_identity_plan.py",
        "чистка образов": "installation-runtime/main.go",
        "чистка установки": (
            "installation_apply.py installation_cleanup.py installation_images.py installation_inventory.py"
        ),
    })
    add("tools", {
        "диагностика": "diagnostics/image-inventory-probe.sh",
        "доступ SSH": "ssh-compose/bootstrap.py ssh-compose/target.py",
        "отчёт образа": "diagnostics/read-image-vulnerabilities.py",
        "проверка архива": "diagnostics/watch-session-archive.mjs",
        "сборка": (
            "check-sql-boundary/main.go code-quality/assess-clones.mjs code-quality/check-addressed-ignores.mjs "
            "code-quality/clone-worklist.mjs code-quality/go-docs/main.go code-quality/package.json "
            "code-quality/scan-duplicates.mjs code-quality/summarize-report.mjs "
            "codegen/check-control-api-gateway-asyncapi.sh codegen/email-bridge-schema.mjs generate-mail-admission.sh "
            "render-automation-scheduler.sh render-egress-gateway.sh render-egress-mail.sh render-image-admission-job.sh "
            "render-role-image-builder.sh verify-egress-gateway.sh verify-egress-mail.sh "
            "verify-image-supply-chain-fixtures.sh"
        ),
        "сборка образа": "diagnostics/watch-image-admission-phase.mjs diagnostics/watch-image-admission.mjs",
        "служба SSH": (
            "managed-ssh-helper/cmd/managed-ssh-helper/main.go managed-ssh-helper/cmd/managed-ssh-shell/main.go "
            "managed-ssh-helper/cmd/ssh-qualification/main.go"
        ),
    })
    add("infra", {
        "GitHub и ARC": "arc/bootstrap.sh github/bootstrap-actions-policy.sh",
        "вход и сертификаты": "identity/bootstrap.sh",
        "доступ к хосту": "teleport/bootstrap-host.sh teleport/bootstrap.sh teleport/host-checkpoint.sh teleport/route-checkpoint.py",
        "исполнитель входа": "public-ingress/edge-unit-worker.mjs",
        "контроль сборки": (
            "arc/job-started-owner-gate.sh arc/lib/registry-host.sh arc/render-helm-values.sh "
            "arc/render-network-policy.sh github/materialize-actions-policy-inputs.sh"
        ),
        "панели": "management-surfaces/bootstrap.sh management-surfaces/scoped-monitoring.py",
        "параметры поставки": "portable-services/files/prepare.py portable-services/plan.py",
        "публичный вход": (
            "public-ingress/bootstrap.sh public-ingress/edge-boot-recovery.mjs public-ingress/edge-plan.mjs "
            "public-ingress/edge-rebind.mjs public-ingress/edge-release.mjs"
        ),
        "установка служб": "bootstrap-registry/bootstrap.sh service-infrastructure/bootstrap.sh",
    })
    add("libs/go", {
        "ключ SSH": "sshcompose/cmd/ssh-compose-owner-keygen/main.go",
        "сборка": (
            "controlplaneclient/cmd/policygen/main.go integrationpackage/cmd/packagegen/main.go "
            "integrationpackage/cmd/policycompatgen/main.go"
        ),
        "служба SSH": "sshcompose/cmd/ssh-compose-helper/main.go",
    })
    add("deploy/k8s/base", {
        "сборка образа": "image-supply-chain/image-admission.sh",
        "служебный запуск": (
            "clamav-db-updater/update.sh control-plane/skill-scanner/healthcheck.sh image-supply-chain/cleanup.sh "
            "image-supply-chain/registry-readiness.sh image-supply-chain/release-artifact-materializer.sh "
            "image-supply-chain/scan-memory-budget.sh platform-state/nats/render-config.sh "
            "platform-state/postgresql/20-bootstrap-passwords.sh "
            "platform-state/postgresql/reconcile-runtime-credentials.sh"
        ),
    })
    add("services/external", {
        "проверка маршрута": "egress-gateway/cmd/model-provider-registration-validate/main.go",
        "прогон интеграции": "integration-gateway/cmd/integration-synthetic/main.go",
        "проекция исходящего доступа": (
            "egress-gateway/cmd/integration-admission/main.go egress-gateway/cmd/integration-projection/main.go "
            "egress-gateway/cmd/mail-admission/main.go egress-gateway/cmd/mail-projection/main.go "
            "egress-gateway/cmd/policy-digest/main.go"
        ),
        "процесс": (
            "control-api-gateway/cmd/control-api-gateway/main.go egress-gateway/cmd/egress-gateway/main.go "
            "integration-gateway/cmd/integration-gateway/main.go interaction-gateway/cmd/interaction-gateway/main.go"
        ),
    })
    add("services/internal", {
        "восстановление доверия": (
            "internal-rpc-authority/cmd/internal-rpc-authority-restore-controller/main.go "
            "internal-rpc-authority/cmd/internal-rpc-authority-restore-pitr/main.go "
            "internal-rpc-authority/cmd/internal-rpc-authority-restore-recovery/main.go"
        ),
        "запуск доверия": (
            "internal-rpc-authority/cmd/internal-rpc-authority-executable-proof/main.go "
            "internal-rpc-authority/cmd/internal-rpc-authority-issuer/main.go "
            "internal-rpc-authority/cmd/internal-rpc-authority-local-readiness/main.go "
            "internal-rpc-authority/cmd/internal-rpc-authority-platform-worker-grant-agent/main.go "
            "internal-rpc-authority/cmd/internal-rpc-authority-publisher/main.go "
            "internal-rpc-authority/cmd/internal-rpc-authority-readback-attestor/main.go "
            "internal-rpc-authority/cmd/internal-rpc-authority-socket-init/main.go "
            "internal-rpc-authority/cmd/internal-rpc-authority-verifier/main.go"
        ),
        "ключи запуска": (
            "internal-rpc-authority/cmd/fresh-install-key-material/main.go "
            "internal-rpc-authority/cmd/internal-rpc-authority-bootstrap-material/main.go"
        ),
        "локальные секреты": "control-plane/cmd/runtime-secret-maintenance/main.go",
        "прогон интеграции": "stt-tts-service/cmd/stt-provider-smoke/main.go",
        "процесс": (
            "control-plane/cmd/control-plane/main.go email-bridge/cmd/email-bridge/main.go "
            "runtime-controller/cmd/runtime-controller/main.go secret-broker/cmd/secret-broker/main.go "
            "stt-tts-service/cmd/stt-tts-service/main.go"
        ),
    })
    add("services/jobs", {
        "архив сессии": (
            "session-archive/cmd/session-archive/main.go session-archive/cmd/workspace-reader/main.go "
            "session-archive/cmd/workspace-writer/main.go"
        ),
        "распознавание изображения": "agent-runner/kodex_ocr.py",
        "запуск сотрудника": "agent-runner/cmd/agent-runner/main.go",
        "планировщик": "automation-scheduler/cmd/automation-scheduler/main.go",
        "сборка": (
            "agent-runner/build-go-tool.sh agent-runner/check-document-tools.sh agent-runner/npm-toolchain/install.mjs "
            "agent-runner/npm-toolchain/package.json"
        ),
        "сборка образа": (
            "role-image-builder/cmd/image-admission-bridge/main.go "
            "role-image-builder/cmd/image-admission-controller/main.go "
            "role-image-builder/cmd/image-tool-inventory-validator/main.go "
            "role-image-builder/cmd/image-vulnerability-report-validator/main.go "
            "role-image-builder/cmd/registry-pull-authorizer/main.go "
            "role-image-builder/cmd/registry-write-authorizer/main.go role-image-builder/cmd/role-image-builder/main.go"
        ),
        "хранение артефактов": "artifact-retention/cmd/artifact-retention/main.go",
    })
    add("services/staff", {
        "сборка": (
            "control-center/package.json control-center/tools/generate-asyncapi.mjs "
            "control-center/tools/run-openapi-codegen.mjs"
        ),
        "служебный запуск": "control-center/nginx-entrypoint.sh",
    })
    add("scripts", {
        "сборка": (
            "build-agent-runner-image.sh check-go-toolchain.sh check-openapi-toolchain.sh check-proto-codegen.sh "
            "check-proto-toolchain.sh check-runtime-controller-inbox-schema.sh generate-proto.sh "
            "govulncheck-go-modules.sh lib/kubernetes-api-input.sh render-internal-rpc-authority.sh "
            "render-runtime-controller.sh resolve-kubernetes-api-endpoint-cidrs.sh"
        ),
    })
    add(".", {
        "сборка": "Makefile",
    })
    return result


PATH_PROFILES = registered_paths()


def profile(path):
    if path not in PATH_PROFILES:
        raise ValueError(f"{path}: missing operation profile")
    return PATH_PROFILES[path]


def python_modes(source):
    tree = ast.parse(source)
    values = {}
    for node in tree.body:
        if isinstance(node, ast.Assign) and isinstance(node.targets[0], ast.Name):
            values[node.targets[0].id] = node.value

    def choices(node):
        if isinstance(node, ast.Name):
            node = values.get(node.id)
        if isinstance(node, ast.Dict):
            items = node.keys
        elif isinstance(node, (ast.List, ast.Set, ast.Tuple)):
            items = node.elts
        else:
            return
        for item in items:
            if isinstance(item, ast.Constant) and isinstance(item.value, str):
                yield item.value

    for node in ast.walk(tree):
        if isinstance(node, ast.Call) and isinstance(node.func, ast.Attribute):
            if node.func.attr == "add_parser" and node.args and isinstance(node.args[0], ast.Constant):
                yield node.args[0].value
            if node.func.attr == "add_argument":
                for key in node.keywords:
                    if key.arg == "choices":
                        yield from choices(key.value)
        if isinstance(node, ast.For) and isinstance(node.target, ast.Name):
            if any(isinstance(call, ast.Call) and isinstance(call.func, ast.Attribute)
                   and call.func.attr == "add_parser" and call.args and isinstance(call.args[0], ast.Name)
                   and call.args[0].id == node.target.id for call in ast.walk(node)):
                yield from choices(node.iter)
        if (isinstance(node, ast.Compare) and isinstance(node.left, ast.Subscript)
                and ast.unparse(node.left.value) in ("sys.argv", "argv")):
            for candidate in node.comparators:
                if isinstance(candidate, ast.Constant) and isinstance(candidate.value, str):
                    yield candidate.value


def go_surface(source):
    source = re.sub(r"(?m)^\s*//.*$", "", source)
    modes = set(re.findall(r'(?m)^\s*(?:const\s+)?(?:\w+Command|command[A-Z]\w*)\s*(?:command\s*)?=\s*"(' + WORD + r')"', source))
    # Не смешиваем соседние строки ошибок, типы отказов и SQL-файлы с аргументами.
    selector = r"\b(?:os\.Args\[\d+\]|(?:args|arguments)\[\d+\]|(?:command|action|mode)\b)"
    if re.search(r"\boperation\s*:=\s*os\.Args", source):
        selector += r"|\boperation\b"
    selector = "(?:" + selector + ")"
    pair = r'\bargs\[0\]\s*==\s*"(' + WORD + r')"\s*&&\s*args\[1\]\s*==\s*"(' + WORD + r')"'
    modes.update(" ".join(parts) for parts in re.findall(pair, source))
    source = re.sub(pair, "", source)
    modes.update(re.findall(selector + r'\s*(?:==|!=)\s*"(' + WORD + r')"', source))
    # Учитываем только ветви переключателя аргументов с тем же отступом.
    switches = {}
    # В Go длинный список значений case можно переносить после запятой.
    source = re.sub(r'(?m)^([ \t]*case\s+[^:]+):', lambda match: " ".join(match[0].splitlines()), source)
    for line in source.splitlines():
        match = re.match(r"^(\s*)switch\s+(.*)\s*\{", line)
        if match:
            switches[match[1]] = bool(re.search(selector, match[2]))
        case = re.match(r"^(\s*)case\s+([^:]+):", line)
        if case and switches.get(case[1], "switch " not in source):
            modes.update(QUOTED.findall(case[2]))
    receivers = {"flag", "flags", "fs"}
    receivers.update(re.findall(r"\b(\w+)\s*:?=\s*flag\.NewFlagSet\(", source))
    receiver = r"\b(?:" + "|".join(sorted(receivers)) + r")\."
    flag_type = r"(?:String|Bool|Int|Int64|Uint|Uint64|Float64|Duration|Func|BoolFunc|Text)"
    declared = re.findall(receiver + flag_type + r'\(\s*"(' + WORD + r')"', source)
    bound = re.findall(receiver + r'(?:' + flag_type + r')?Var\(\s*[^,]+,\s*"(' + WORD + r')"', source)
    return modes, {"-" + name for name in declared + bound}


def shell_modes(path, source):
    if path == "tools/release/shims/docker":
        yield from re.findall(r'\[\[\s*"\$\{1:-\}"\s*==\s*(' + WORD + r')(?=\s)', source)
    if path == "install.sh" and "all_components=" in source:
        yield from re.findall(r'\[\[\s*"\$\{1:-\}"\s*==\s*(--[\w-]+)', source)
        for group in re.findall(r"^all_components=\(([^)]+)\)", source, re.M):
            yield from group.split()
        return
    names = ["mode", "action", "command", "command_name", "phase", "stage", "native_action", "mirror_mode"]
    if "--mode)" in source:
        names = [name for name in names if "--" + name + ")" in source]
        for group in re.findall(r"--mode\s+(" + WORD + r"(?:\|" + WORD + r")+)", source):
            yield from group.split("|")
    if re.search(r'(?m)^command_name=\$\{1:-\}', source):
        names = ["command_name"]
    selector = r'["\x27]?\$(?:\{)?(?:' + "|".join(names) + r'|1)(?::-[\w-]*)?\}?["\x27]?'
    for block in re.findall(r"\bcase\s+" + selector + r"\s+in\b(.*?)\besac\b", source, re.S):
        for group in re.findall(r"(?:\A|;;|\n)\s*(" + WORD + r"(?:\|" + WORD + r")*)\)", block):
            yield from group.split("|")
    selector = selector.replace("|1)", ")")
    yield from re.findall(selector + r'\s*(?:==|!=)\s*["\x27]?(' + WORD + r')(?=["\x27\s])', source)


def javascript_modes(source):
    selector = r"(?<!\.)\b(?:argv|args|command|action|mode|phase|arguments)(?:\[\d+\])?"
    selector = rf"""(?:{selector}|\boptions\[['"]--(?:mode|action|phase)['"]\])"""
    # Значения массивов разрешаем только при сравнении с селектором операции.
    choice_selector = rf"(?:{selector}|plan\.action)"
    for choices in re.findall(r"\[([^\[\]]+)\]\s*\.includes\(\s*" + choice_selector + r"\s*,?\s*\)", source):
        yield from QUOTED.findall(choices)
    arrays = dict(re.findall(r"\b(?:const|let)\s+(\w+)\s*=\s*(?:new\s+Set\s*\(\s*)?\[([^\[\]]+)\]", source))
    pending = set(re.findall(r"\b(\w+)\.(?:includes|has)\(\s*" + selector + r"\s*,?\s*\)", source))
    while pending:
        values = arrays.pop(pending.pop(), "")
        yield from QUOTED.findall(values)
        pending.update(re.findall(r"\.\.\.(\w+)", values))
    for match in re.finditer(r"(" + selector + r""")\s*(?:===?|!==?)\s*['"](""" + WORD + r""")['"]""", source):
        name, value = match.groups()
        # Локальная метка исходного и итогового состояния не выбирает команду выпуска.
        if (name == "phase" and value in ("before", "after")
                and re.search(r"""\bphase\s*=(?!=)[^;\n]*?['"](?:before|after)['"]""", source)):
            continue
        yield value
    for block in re.findall(r"switch\s*\(\s*" + selector + r"\s*\)\s*\{(.*?)\}", source, re.S):
        yield from re.findall(r"""\bcase\s+['"](""" + WORD + r""")['"]\s*:""", block)


DESKTOP_ACTIONS = {
    "tools/install/portable_session_watch.py", "tools/install/portable_image_evidence.py",
    "tools/install/portable_change_delivery.py", "tools/install/portable_upgrade_delivery.py",
    "tools/install/portable_local_transition.py", "tools/install/portable_ssh.py", "tools/install/portable_api_access.py",
    "tools/install/portable_public_edge.py", "tools/install/portable_runner_delivery.py", "tools/install/portable_teleport.py",
    "tools/install/maintenance_backup_service.py", "tools/install/portable_authority.py",
    "tools/install/portable_authority_restore.py", "tools/install/portable_availability.py",
    "tools/install/portable_backup.py", "tools/install/portable_backup_catalog.py",
    "tools/install/portable_backup_run.py", "tools/install/portable_capacity.py",
    "tools/install/portable_cleanup.py", "tools/install/portable_components.py",
    "tools/install/portable_database.py", "tools/install/portable_deployment_profile.py",
    "tools/install/portable_desktop.py", "tools/install/portable_diagnostics.py",
    "tools/install/portable_drill.py", "tools/install/portable_keys.py",
    "tools/install/portable_kubernetes.py", "tools/install/portable_kubernetes_tunnel.py",
    "tools/install/portable_local_cache.py", "tools/install/portable_local_secret.py",
    "tools/install/portable_maintenance.py", "tools/install/portable_manual_route.py",
    "tools/install/portable_node_cache.py", "tools/install/portable_paired_release.py",
    "tools/install/portable_policy.py", "tools/install/portable_provider.py",
    "tools/install/portable_release_acquisition.py", "tools/install/portable_release_discovery.py",
    "tools/install/portable_release_steps.py", "tools/install/portable_restore_targets.py",
    "tools/install/portable_runtime.py", "tools/install/portable_sandbox.py",
    "tools/install/portable_sessions.py", "tools/install/portable_trust_delivery.py",
    "tools/install/provider_catalog_service.py",
}


def python_flags(source):
    tree = ast.parse(source)
    for node in ast.walk(tree):
        if isinstance(node, ast.Call) and isinstance(node.func, ast.Attribute) and node.func.attr == "add_argument":
            for arg in node.args:
                if isinstance(arg, ast.Constant) and isinstance(arg.value, str) and arg.value.startswith("-"):
                    yield arg.value
        if isinstance(node, ast.For) and isinstance(node.target, ast.Name):
            for call in ast.walk(node):
                if (isinstance(call, ast.Call) and isinstance(call.func, ast.Attribute)
                        and call.func.attr == "add_argument" and call.args and isinstance(call.args[0], ast.Name)
                        and call.args[0].id == node.target.id):
                    yield from FLAGS.findall(ast.unparse(node.iter))


def javascript_flags(path, source):
    if path == UPDATE:
        # check-update строит имена в рантайме из списков обязательных и дополнительных полей.
        for names in re.findall(r"(?:\b(?:verificationOptions|options)\((.*?)\)|\bscheduledOptions\s*=\s*(\[[^\]]+\]))", source, re.S):
            yield from ("--" + name for name in QUOTED.findall("".join(names)))
        return
    yield from re.findall(r"""\b(?:options|args|argv)\[\s*['"](--[\w-]+)['"]\s*\]""", source)
    for options in re.findall(r"\b(?:allowed|names)\s*=\s*new\s+(?:Set|Map)\s*\(\[(.*?)\]\)\s*(?:;|$)", source, re.S):
        yield from FLAGS.findall(options)
    yield from re.findall(r"""\b(?:args|argv)\[\d+\]\s*(?:===?|!==?)\s*['"](--[\w-]+)['"]""", source)
    for choices in re.findall(r"\[([^\[\]]+)\]\s*\.includes\(\s*(?:key|flag|arg|option)\s*\)", source):
        yield from FLAGS.findall(choices)


def shell_flags(source):
    # Ветка case с параметром, а не произвольное упоминание в командной строке kubectl.
    for values in re.findall(r"(?:^|;;|\bin)\s*(-{1,2}[\w-]+(?:\|-{1,2}[\w-]+)*)\)", source, re.M):
        yield from values.split("|")
    yield from re.findall(r"""\$(?:1|\{1:-\})["']?\s*(?:==|!=|=)\s*["']?(-{1,2}[\w-]+)""", source)


def helper_source(path):
    file = ROOT / path
    if not file.is_file() or file.is_symlink():
        raise ValueError(f"{path}: missing command dispatcher")
    return file.read_text()


def scan(path, source):
    if Path(path).name == "package.json":
        scripts = json.loads(source).get("scripts", {})
        return sorted(scripts), [], sorted(set(FLAGS.findall(" ".join(scripts.values()))))
    if Path(path).name == "Makefile":
        # Только явные цели верхнего уровня. Зависимости и команды рецепта
        # не образуют самостоятельный интерфейс.
        targets = set()
        for names in re.findall(r"^([a-zA-Z0-9_][a-zA-Z0-9_.-]*(?:[ \t]+[a-zA-Z0-9_][a-zA-Z0-9_.-]*)*)[ \t]*:(?!=)", source, re.M):
            targets.update(names.split())
        return sorted(targets), [], sorted(set(FLAGS.findall(source)))
    modes, declared = set(), set()
    if path.endswith(".py"):
        modes.update(python_modes(source))
        declared.update(python_flags(source))
        if path.startswith("tools/install/") and re.search(r"\b(?:bootstrap_completion|completion)\.add_arguments\(parser\)", source):
            helper = helper_source("tools/install/bootstrap_completion.py")
            function = next(fn for fn in ast.parse(helper).body if isinstance(fn, ast.FunctionDef) and fn.name == "add_arguments")
            declared.update(python_flags(ast.unparse(function)))
    if path.endswith(".go"):
        modes, declared = go_surface(source)
        if path == RESTORE_OPERATOR:
            # Владелец выбирает действие через переменную оператора Job.
            modes.update(re.findall(r'\bconfig\.Action\s*(?:==|!=)\s*"(' + WORD + ')"', source))
        declared.update(re.findall(r'\b(?:args|arguments|os\.Args)\[\d+\]\s*(?:==|!=)\s*"(--[\w-]+)"', source))
    if path.endswith(".sh") or source.startswith(("#!/usr/bin/env bash", "#!/bin/sh")):
        modes.update(shell_modes(path, source))
        declared.update(shell_flags(source))
    if path.endswith((".mjs", ".js", ".cjs", ".ts")):
        modes.update(javascript_modes(source))
        if path == "tools/dev/protected-secret-input.mjs":
            modes.update(re.findall(r"""\bvalue\.mode\s*===\s*['"](""" + WORD + r""")['"]""", source))
        declared.update(javascript_flags(path, source))
    if path in DESKTOP_ACTIONS:
        if path.endswith("/portable_kubernetes.py"):
            # Операции материала наследуются от обработчика CLI. Новая операция требует сверки интерфейса.
            commands = ast.parse(helper_source("tools/dev/managed-kubernetes-resource-material.py"))
            node = next(node for node in commands.body if isinstance(node, ast.Assign)
                        and ast.unparse(node.targets[0]) == "OPERATIONS")
            modes.update(ast.literal_eval(node.value))
        names = {"ACTIONS"}
        if path.endswith(("/portable_runner_delivery.py", "/portable_trust_delivery.py", "/portable_change_delivery.py", "/portable_upgrade_delivery.py")):
            names.add("STEPS")
            if not path.endswith("/portable_upgrade_delivery.py"):
                names.add("TOOLS")
            if "from portable_maintenance import ACTIONS" in source:
                shared = ast.parse(helper_source("tools/install/portable_maintenance.py"))
                buttons = next(node for node in shared.body if isinstance(node, ast.Assign)
                               and ast.unparse(node.targets[0]) == "ACTIONS")
                modes.update(ast.literal_eval(buttons.value))
                names.remove("ACTIONS")
        if path.endswith(("/portable_authority.py", "/portable_release_steps.py")):
            names.add("TOOLS")
        if path.endswith("/portable_maintenance.py"):
            names.update(("TOOLS", "IMMUTABLE", "LEGACY", "REPAIRS", "MODES"))
        if path.endswith(("/portable_teleport.py", "/portable_ssh.py", "/portable_api_access.py", "/portable_public_edge.py",
                          "/portable_local_transition.py", "/portable_cleanup.py", "/portable_local_cache.py", "/portable_node_cache.py",
                          "/portable_local_secret.py", "/portable_database.py", "/portable_runtime.py", "/portable_authority_restore.py", "/portable_sessions.py", "/portable_manual_route.py", "/portable_drill.py", "/portable_backup_run.py")):
            names.add("STEPS")
        if path.endswith("/portable_capacity.py"):
            names.add("OPERATIONS")
        if path.endswith("/portable_components.py"):
            names.add("PARTS")
        if path.endswith("/portable_sandbox.py"):
            names.add("MODES")
        if path.endswith("/portable_backup_catalog.py"):
            names.add("CLEANUP_ACTIONS")
        if path.endswith("/portable_release_acquisition.py"):
            names.add("STAGE_ACTIONS")
        if path.endswith("/portable_policy.py"):
            names.update(("STEPS", "PROFILES"))
        if path.endswith("/maintenance_backup_service.py"):
            names.add("READINESS")
        for node in ast.parse(source).body:
            if isinstance(node, ast.Assign) and ast.unparse(node.targets[0]) in names:
                modes.update(ast.literal_eval(node.value))
                names.remove(ast.unparse(node.targets[0]))
        if names:
            raise ValueError(f"{path}: missing action groups {sorted(names)}")
    return sorted(modes - {""}), sorted(declared), sorted(set(FLAGS.findall(source)) - declared)


def surface(path, source):
    modes, declared, other = scan(path, source)
    return modes, sorted(declared + other)


def inventory():
    tracked = subprocess.check_output(["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard"],
                                      cwd=ROOT, text=True).split("\0")
    seen = set()
    for path in sorted(set(tracked)):
        file = ROOT / path
        if EXCLUDED.search(path) or not file.is_file() or file.is_symlink():
            continue
        if file.name in ("Makefile", "package.json"):
            source = file.read_text()
            if file.name == "package.json" and not json.loads(source).get("scripts"):
                continue
        elif file.name == "main.go":
            source = "\n".join(f.read_text() for f in sorted(file.parent.glob("*.go"))
                               if not f.name.endswith("_test.go") and not f.is_symlink())
            if path == BACKUP:
                source += "\n" + helper_source(BACKUP_DISPATCH)
            if path == RESTORE_OPERATOR:
                source += "\n" + helper_source(RESTORE_DISPATCH)
        elif file.suffix == ".go":
            if (file.parent / "main.go").is_file():
                continue
            source = file.read_text()
            if not re.search(r"^func\s+main\s*\(", source, re.M):
                continue
        elif file.suffix in (".sh", ".py", ".mjs", ".js", ".cjs", ".ts") or not file.suffix:
            if not file.suffix:
                if not file.stat().st_mode & (stat.S_IXUSR | stat.S_IXGRP | stat.S_IXOTH):
                    continue
                with file.open("rb") as stream:
                    if stream.read(2) != b"#!":
                        continue
            source = file.read_text()
            if not path.startswith("tools/install/") and file.suffix != ".sh" and not re.search(r"^#!|__main__|process\.argv|import\.meta\.main|require\.main", source):
                continue
        else:
            continue
        seen.add(path)
        modes, declared, other = scan(path, source)
        for key, names in group_modes(path, modes):
            if key not in PROFILES:
                raise ValueError(f"{path}: unknown operation profile {key}")
            yield path, key, names, declared, other
    absent = (PATH_PROFILES.keys() | MODE_PROFILES.keys()) - seen
    if absent:
        raise ValueError(f"Missing registered entry points: {sorted(absent)}")


# В индекс включаются только пары с открытием окна мастера и отдельным вызовом CLI.
# Идентификаторы привязаны к методам unittest. Проверки отдельных обработчиков не учитываются.
RESULT = "Результат"
PREFLIGHT = "До записи"
UNPAIRED = "Нет пары"
INTERNAL = "Служебный"
COMPONENTS = "test_portable_components_equivalence.ComponentEquivalence."
DRILL = "test_portable_drill_equivalence.DrillEquivalence."
KEYS = "test_portable_keys_equivalence.KeyEquivalence."
MATERIAL = "test_portable_material_equivalence.MaterialEquivalence."
TUNNEL = "test_portable_tunnel_equivalence.TunnelEquivalence."
DELIVERY = "test_portable_delivery_equivalence.DeliveryEquivalence."
DIAGNOSTICS = "test_portable_diagnostics_equivalence.DesktopEquivalence."
SETTINGS = "test_portable_settings_equivalence.SettingsEquivalence."
ARCHIVE = "test_portable_archive_equivalence.ArchiveEquivalence."
OBSERVATIONS = "test_portable_observations_equivalence.Observations."
TRUST = "test_portable_trust_equivalence.TrustEquivalence."
CATALOG = "test_portable_catalog_equivalence.CatalogEquivalence."
MAINTENANCE = "test_portable_control_equivalence.ControlEquivalence."
RELEASE_STEPS = "test_portable_release_equivalence.ReleaseEquivalence."
HOSTS = "test_portable_hosts_equivalence.HostEquivalence."
TRUST_ACCESS = "test_portable_trust_access_equivalence.AccessEquivalence."
TRUST_RESTORE = "test_portable_trust_restore_equivalence.RestoreEquivalence."
TRUST_DELIVERY = "test_portable_trust_delivery_equivalence.DeliveryEquivalence."
ROLE = "test_portable_role_equivalence.RoleEquivalence."
RECOVERY = "test_portable_recovery_equivalence.RecoveryEquivalence."
RUNTIME = "test_portable_runtime_equivalence.RuntimeEquivalence."
MANAGED_FILE = "test_portable_managed_file_equivalence.ManagedFile.test_source_and_cleanup"
LOCAL = "test_portable_local_equivalence.LocalEquivalence."
CONTINUATION = "test_portable_continuation_equivalence.Continuation."
NATIVE_CONTINUATION = "test_portable_continuation_equivalence.NativeContinuation."
SANDBOX = "test_portable_sandbox_equivalence.SandboxEquivalence."
MIGRATION = "test_portable_migration_equivalence.Migration."
SERVICE_MODE = "test_portable_service_mode_equivalence.ServiceModeEquivalence."
PAIRS = {
    "маршруты": (RESULT, "Цикл online, PostgreSQL 18 и Vue SSR списка заявок и диалога решения. Потеря ответа, истечение свидетельства, права и отказ TLS. HTTP смоделирован, без живой публикации",
                  ("test_portable_registration_equivalence.Registration.test_verification_and_expiry",)),
    "обслуживание": (RESULT, "Версия обслуживания из SSR Control Center в capture/verify очереди. Закрытие API до CLOSED в CLI и мастере на модели Kubernetes и БД. Проверены отказ, успешная запись и потеря ответа, однократное применение и повторная сверка. Без открытия трафика и ротации",
                    (SERVICE_MODE + "test_version", SERVICE_MODE + "test_close", SERVICE_MODE + "test_close_ack")),
    "чистка установки": (RESULT, "Одинаковые инвентаризация, план и DELETE одной службы на локальной модели HTTPS. Отмена, отказ доступа, дрейф версии, исключение пространства и сверка после потери ответа. Без удаления томов и образов",
                          ("test_portable_cleanup_equivalence.Cleanup.test_workload",)),
    "запуск мастера": (RESULT, "Оба входа install.sh в изоляции, построение реального плана одного выпуска и сравнение всей квитанции. Отказ при подмене SHA. Без подключения к кластеру и установки",
                        ("test_portable_launcher_equivalence.Launcher.test_launch",)),
    "подключение Telegram": (RESULT, "Десять объектов на модели Kubernetes и выпуска. Отказ доступа, отмена, дозапись девяти после потери ответа и сверка UID. Загрузка кандидата egress на модель узла и сверка без повтора. Без активации, PostgreSQL и исправления порта",
                             ("test_portable_telegram_equivalence.TelegramEquivalence.test_dormant",
                              "test_portable_telegram_equivalence.EgressEquivalence.test_candidate")),
    "обновление установки": (RESULT, "Смена образа шлюза без миграции в модели Kubernetes и SQL. Для обновления с миграцией проверяется подготовка, отмена и дрейф исходника",
                            (MIGRATION + "test_images", MIGRATION + "test_migration",
                             "test_portable_queue_upgrade_equivalence.QueueUpgrade.test_images")),
    "проверка выпуска в браузере": (RESULT, "Web Crypto и SSR Control Center, verify и verify-stage на тех же подписанных файлах, смена профиля и снимка, отказ чужой подписи, подмены SHA и образов. Без сети, входа и браузера",
                                    ("test_portable_release_web_equivalence.ReleaseWebEquivalence.test_release",)),
    "изоляция провайдера": (RESULT, "Включение, отключение и согласование профиля на моделях API, блокировки БД и готовности Pod. Равные планы и состояния, отмена, отказ сервера и продолжение после потери подтверждения",
                            (SANDBOX + "test_enable", SANDBOX + "test_disable", SANDBOX + "test_reconcile")),
    "зависимости клиента": (RESULT, "Независимые планы, отказ на записываемом кэше и запрете чтения, потеря ответа после patch, отказ при изменении соседа, сверка и план возврата на моделях Docker и Kubernetes",
                            ("test_portable_frontend_equivalence.FrontendEquivalence.test_dependencies",)),
    "исполнитель установки": (RESULT, "Запуск двух режимов, совпадение подтверждений и SQL пустой очереди. Отмена, отказ доступа, повтор, смена запуска и отключение на моделях systemd, Kubernetes и БД",
                              ("test_portable_executor_equivalence.Executor.test_connections",)),
    "продолжение": (RESULT, "Первоначальная и опубликованная политика. Отмена, потеря ответа, повторное открытие и продолжение через install.sh до сверки служб. Проверка отпечатка и UID, внешние системы смоделированы",
                     (CONTINUATION + "test_published", CONTINUATION + "test_initial",
                      NATIVE_CONTINUATION + "test_resume_published", NATIVE_CONTINUATION + "test_resume_initial")),
    "восстановление установки": (RESULT, "Восстановление запущенных служб через install.sh с проверкой завершённых Job и отказом при смене UID. Для API и шлюза отдельно проверены отмена и потеря ответа. Kubernetes и БД смоделированы",
                                 (CONTINUATION + "test_workloads", CONTINUATION + "test_api", CONTINUATION + "test_egress",
                                  NATIVE_CONTINUATION + "test_resume_workloads")),
    "локальные секреты": (RESULT, "Удаление точного Secret с возвратом брокера и сброс двух пространств по HTTPS на модели Kubernetes. Отмена, отказ без маркера и при смене версий. sudo и проверка ссылок смоделированы",
                          (LOCAL + "test_orphan", LOCAL + "test_reset")),
    "публичный вход": (RESULT, "Одинаковые план, шесть ресурсов, четыре файла systemd и журнал. Отмена, отказ доступа, дрейф UID и снимка, отказ внешним источникам полномочий, применение и сверка на модели Kubernetes и systemd. Без публичного HTTPS и SSO",
                       ("test_portable_edge_equivalence.EdgeEquivalence.test_plan_and_apply",)),
    "источник файла": (RESULT, "Сверка всей записи и версии 4 в Vue и CLI на локальном HTTPS с TLS 1.3. Без реального подключения к API владельца",
                      (MANAGED_FILE,)),
    "очистка файла": (RESULT, "Подтверждение и возобновление после потери ответа, квитанция версии 4 в Vue и CLI на локальном HTTPS с TLS 1.3",
                     (MANAGED_FILE,)),
    "очистка пробы": (RESULT, "Удаление одной точной версии в модели S3, чтение до и после, отмена, отказ без права удаления с сохранённой копией и целями",
                     (CATALOG + "test_cleanup",)),
    "сборка образа": (RESULT, "Запрос через редактор, один POST, сверка 14 полей отчёта после отказа в допуске образа. Смена UID и отсутствие доступа отклонены. Синтетический HTTP, без реальной сборки, сканера, подписи и публикации",
                      ("test_portable_admission_equivalence.AdmissionEquivalence.test_build_report",)),
    "диагностика": (RESULT, "Скрипт проверки и image-tool-inventory на изолированной файловой системе, сверка 50 наблюдений в Vue SSR, отказ при смене образа и без права чтения. Kubernetes и BuildKit смоделированы, найденные команды проверены отдельно на модели",
                    (RUNTIME + "test_inventory",)),
    "данные очереди": (RESULT, "Перемотка двух ревизий Git с тремя заданиями, равенство квитанций, отмена, отказ доступа и смена очереди на модели Kubernetes и SQL",
                       (RUNTIME + "test_queue",)),
    "публикация образов": (RESULT, "Состав компонентов по квитанциям, загрузка точных digest и повторное чтение с моделями Git, Kubernetes и CRI. Без публикации в живой реестр и допуска GHCR",
                           ("test_portable_publication_equivalence.PublicationEquivalence.test_components",)),
    "готовность": (RESULT, "Пять служб, очередь, патчи и состояния на модели Kubernetes, отмена, отказ, дрейф и потеря ответа. Без PWA и реальной БД",
                   (RUNTIME + "test_availability",)),
    "происхождение": (RESULT, "План восстановления, Job с ConfigMap, отказ при изменении UID миграции и задания, сверка. Без PostgreSQL",
                      ("test_portable_provenance_equivalence.ProvenanceEquivalence.test_repair",)),
    "публикация маршрутов": (RESULT, "Однократное чтение пустой очереди, журнал цели, IDLE, смена запуска и остановка. Модель systemd и БД",
                             ("test_portable_route_equivalence.Publisher.test_publisher",)),
    "проверка БД": (RESULT, "Проверка TLS Control Plane и чтение Goose тремя CLI в изолированном PostgreSQL 18, отказ после отзыва SELECT",
                    (CATALOG + "test_database",)),
    "поиск выпуска": (RESULT, "Старшие стабильный и RC теги, пустой канал и запись отчёта после отказа Git. Без проверки подписей и установки",
                      ("test_portable_discovery_equivalence.DiscoveryEquivalence.test_discovery",)),
    "доступ SSH": (RESULT, "Создание NetworkPolicy и плана SSH Compose, отказ для root, отмена и повторная сверка. Без установки и SSH",
                  ("test_portable_client_equivalence.ClientEquivalence.test_ssh",)),
    "доступ к хосту": (RESULT, "Только установка клиента Teleport, отказ на повреждённом архиве, сверка версии и обёртки. Без входа",
                       ("test_portable_client_equivalence.ClientEquivalence.test_client",)),
    "ручной маршрут": (RESULT, "Одинаковая заявка после утверждения, фазы до PUBLISHED, потеря первого подтверждения и сверка. Без TLS",
                       ("test_portable_route_equivalence.Route.test_explicit_route",)),
    "связанные токены": (RESULT, "План, отказ при смене БД и сверка итоговых журналов пары служб в изоляции. Неполный список Pod отклонён. Kubernetes и БД смоделированы, возврат трафика заблокирован",
                        ("test_portable_trust_paired_equivalence.PairedEquivalence.test_tokens",)),
    "доступ резерва": (RESULT, "Однократное применение Secret, ConfigMap и Job, две проекции, сверка UID и квитанции. Отмена, смена версии и подмена политики повторов. Kubernetes и ответ БД смоделированы",
                       (RECOVERY + "test_reader",)),
    "пробное восстановление": (RESULT, "Один дамп PostgreSQL 18 восстановлен в две базы. Сверка строки и квитанций, отказ при изменении манифеста и повтор без перезаписи данных. Допуск, Kubernetes и S3 смоделированы. Без файловых объектов",
                               (RECOVERY + "test_restore",)),
    "переход исполнителей": (RESULT, "Привязка политики роли, точный патч, отмена, потеря ответа, сверка и повтор без второй записи",
                             (ROLE + "test_role", ROLE + "test_lost_role")),
    "выдача полномочий": (RESULT, "Ключ и доступ издателя. CLI и Tk на независимых PostgreSQL 18 с реальной SQL-миграцией, SCRAM и сменой роли. Продолжение после потери ответа Secret, повтор без нового пароля. Модель Kubernetes, без оркестрации migration и assets",
                         (TRUST_DELIVERY + "test_issuer",)),
    "доставка доверия": (RESULT, "Смена образа издателя в шлюзе, точный PATCH, сверка после потери ответа и перезапуска мастера. Отказ при подмене Deployment, образа Pod и исполняемого файла. Kubernetes смоделирован",
                        (TRUST_DELIVERY + "test_sidecar",)),
    "пауза допуска": (RESULT, "Удержание заданий подтверждения до указанного срока, патч и повторная сверка. Без полной остановки",
                      (TRUST_DELIVERY + "test_hold",)),
    "ремонт прав копии": (RESULT, "Возврат SELECT в PostgreSQL 18 на схеме 20261114140000, отмена, отказ устаревшему плану и повторная сверка",
                          (CATALOG + "test_acl",)),
    "перенастройка стенда": (RESULT, "Ключи исходящих соединений, выпуск CA прокси и подписи, проверка проекций и отказ после подмены",
                            (HOSTS + "test_egress",)),
    "первичный провайдер": (RESULT, "Каталог, два профиля Z.ai, смена модели и подготовка, восстановление, импорт и сверка на модели Kubernetes и SQL",
                            ("test_portable_provider_equivalence.Provider.test_catalog_command_equivalence",
                             "test_portable_provider_equivalence.Provider.test_connection_equivalence")),
    "локальные кэши": (RESULT, "Личный профиль Go на временной ФС, отказ, отмена и удаление с сохранением изменившегося файла",
                       (HOSTS + "test_cache",)),
    "начало восстановления доверия": (RESULT, "PrepareRestore до QUIESCING, сверка команд CLI и задания мастера через mTLS на локальной модели CNPG и контроллера. Без PITR",
                                      (TRUST_RESTORE + "test_prepare",)),
    "завершение восстановления доверия": (RESULT, "CompleteRestore до COMPLETED, отказ при устаревшей ревизии и сверка повтора на локальной модели контроллера. Без PITR",
                                          (TRUST_RESTORE + "test_complete",)),
    "подготовка хоста": (RESULT, "Изолированный узел Ubuntu с отдельной файловой системой. Распаковка архивов, права пользователя, защита K3s и SSH. APT, службы и сеть смоделированы. Без IPv6 и реестра",
                         (HOSTS + "test_host",)),
    "сброс хоста": (RESULT, "Сброс синтетического узла без моста IPv6 в изоляции, точный набор путей и квитанция",
                    (HOSTS + "test_reset",)),
    "локальная ёмкость": (RESULT, "Лимит CPU PostgreSQL, единственный патч, потеря ответа и повторное чтение. Без дисков",
                          (HOSTS + "test_capacity", HOSTS + "test_lost_capacity")),
    "доступ API": (RESULT, "Точные IP NetworkPolicy, пробный запуск, отмена, применение, отказ, обрыв и продолжение с остатка в модели Kubernetes. Без живого таймера",
                   (TRUST_ACCESS + "test_api",)),
    "смена сеансов": (RESULT, "Срок действия прежних билетов WebSocket и отключение, патч и повторное чтение. Без входа",
                      (TRUST_ACCESS + "test_window", TRUST_ACCESS + "test_retire")),
    "резерв по запросу": (RESULT, "Копия PostgreSQL 18 с пустым хранилищем источника в локальной модели S3, отмена и отказ чтения",
                          (CATALOG + "test_create",)),
    "срок хранения": (RESULT, "Удаление версий одной старой копии в локальной модели S3 с защитой проверенной точки",
                      (CATALOG + "test_retention",)),
    "сверка резерва": (RESULT, "Запись и чтение квитанции, отмена и отказ при порче содержимого в локальной модели S3",
                       (CATALOG + "test_verify",)),
    "чтение целей": (RESULT, "Версии объектов пробы и остаток, отказ при подмене версии в локальной модели S3",
                     (CATALOG + "test_targets",)),
    "готовность восстановления": (RESULT, "Пустая БД PostgreSQL 18 и префикс S3 в отдельной сети, отказ при обнаружении объекта",
                                   (CATALOG + "test_preflight",)),
    "адресный выпуск": (RESULT, "Перезапуск Control Plane с проверкой новых ReplicaSet и Pod, потеря ответа после изменения",
                         (RELEASE_STEPS + "test_restart", RELEASE_STEPS + "test_lost_restart")),
    "доступ реестра": (RESULT, "Только маршрут узла до реестра, включая потерю ответа и сверку. Без получения образа",
                        (RELEASE_STEPS + "test_route", RELEASE_STEPS + "test_lost_route")),
    "сканер": (RESULT, "Выпуск конфигурации сканера на двух и трёх репликах, обрыв после создания ConfigMap и после смены Deployment, продолжение с закреплённым UID. Для прямого CLI и проверочной пробы один приватный снимок подключения на операцию. Замена исходного файла после чтения не меняет цель",
                 (RELEASE_STEPS + "test_scanner", RELEASE_STEPS + "test_lost_scanner")),
    "стабильный выпуск": (RESULT, "План, исходное состояние, применение и сверка Control Center с пятью маршрутами, без браузера",
                            (RELEASE_STEPS + "test_frontend",)),
    "публичное переключение": (RESULT, "Только план публичного входа для шести Deployment и двух сертификатов, без переключения",
                                 (RELEASE_STEPS + "test_public",)),
    "пауза почты": (RESULT, "План приостановки обработчика с двумя репликами, включая отпечаток целевой спецификации",
                     (MAINTENANCE + "test_worker",)),
    "остановка резерва": (RESULT, "План остановки перед миграцией истории файлов с проверкой состава Pod и привязки БД",
                           (MAINTENANCE + "test_stop",)),
    "отмена остановки": (RESULT, "План отмены закрытия API до изоляции по исходному журналу и состоянию схемы",
                          (MAINTENANCE + "test_cancel",)),
    "управление миграцией": (RESULT, "План legacy и сверка RESERVATION_NOT_APPLIED после намерения без создания Job",
                               (MAINTENANCE + "test_migration", MAINTENANCE + "test_inspect")),
    "миграция профиля": (RESULT, "sentry-observability 044→045. Независимые планы, проверка соединения, остановка, применение, смена образов пяти компонентов и возврат служб с закрытым внешним API. Kubernetes, Job и ответы БД смоделированы",
                          (MAINTENANCE + "test_bounded",)),
    "миграция с резервом": (RESULT, "workspace-backup 015→028 при отсутствии потребителей резерва. Проверка соединения, остановка, применение, отказ при изменении прав чтения и возврат двух реплик. Kubernetes, Job и ответы БД смоделированы",
                             (MAINTENANCE + "test_backup",)),
    "ремонт миграции": (RESULT, "Каталог прав артефактов при переходе 049→050 на исходниках со схемами по 051. Потеря ответа после создания Job, сверка исходного намерения без повтора. На текущей схеме переход отклонён. Kubernetes, Docker и БД смоделированы",
                         (MAINTENANCE + "test_repair", MAINTENANCE + "test_repair_current_head",
                          MAINTENANCE + "test_repair_staged_050_051")),
    "подготовка миграции": (RESULT, "Сверка архива workflow-file-provenance-backup и истории схемы, приватный отчёт, отказ в чтении, смена схемы и подмена документов. Kubernetes и SQL смоделированы",
                             (MAINTENANCE + "test_archive",)),
    "чтение резерва": (RESULT, "Список, метаданные и повторное чтение версий на локальной модели S3 по HTTPS, отмена и повреждённое содержимое",
                        (CATALOG + "test_backup",)),
    "чтение пробы": (RESULT, "Квитанция в локальной модели S3 по HTTPS и отказ при чужом отпечатке целей. Без восстановления БД",
                      (CATALOG + "test_drill",)),
    "наблюдение доверия": (RESULT, "План и чтение версии 1 с ограничением возраста в 300 секунд",
                            (TRUST + "test_freshness",)),
    "активация доверия": (RESULT, "План для 13 потребителей и двух заданий, сверка версии 2 без активации",
                           (TRUST + "test_activation",)),
    "наблюдение ротации": (RESULT, "План проверки состояния, сверка EMPTY без запуска задания",
                            (TRUST + "test_status",)),
    "прерывание ротации": (RESULT, "План прерывания и сверка ABORTED с исходной ревизией без прерывания",
                            (TRUST + "test_abort",)),
    "возврат доверия": (RESULT, "План проверки доступности и сверка RESTORED без разрыва связи",
                        (TRUST + "test_outage",)),
    "наблюдатель доверия": (RESULT, "Доказательство задания допуска, сверка квитанции и отпечатка исполнителя",
                             (TRUST + "test_watcher",)),
    "отчёт образа": (RESULT, "Сверка слоёв OCI, отмена, смена UID и отказ на чтении. Без проверки подписи",
                       (OBSERVATIONS + "test_scanner",)),
    "проверка архива": (RESULT, "Наблюдение за исполнителем, чужой проект и отказ в доступе к журналу",
                          (OBSERVATIONS + "test_session",)),
    "состояние служб": (RESULT, "Только сверка контроллера, включая замену команды Pod или UID Deployment и отказ",
                          (OBSERVATIONS + "test_controller",)),
    "профиль установки": (RESULT, "Сохранение YAML с внешними OIDC и TLS либо комплектным входом, отказ для прежней ведомости",
                            (SETTINGS + "test_external", SETTINGS + "test_channel", SETTINGS + "test_reject_profile",
                             SETTINGS + "test_retired_release")),
    "канал": (RESULT, "Только подготовка ресурсов канала с комплектным входом, без переключения режима",
                 (SETTINGS + "test_channel", SETTINGS + "test_reject_profile")),
    "копия базы": (RESULT, "Создание и сверка локальной копии, отказ при внешнем обработчике входа. Для CLI проверены смена файла подключения, запись во время снимка и восстановление PostgreSQL. Без веб-заявки и пробы из мастера",
                     (ARCHIVE + "test_backup", ARCHIVE + "test_connection_refused", ARCHIVE + "test_changed_connection",
                      ARCHIVE + "test_concurrent_commit")),
    "мастер": (RESULT, "План, отмена, отказ при смене кластера, проверка прав и сверка после обрыва в модели Kubernetes", (DELIVERY + "test_plan_external",)),
    "вход поставки": (RESULT, "Передача плана из мастера и текстового установщика, совпадение квитанций после обрыва в модели Kubernetes",
                       (DELIVERY + "test_plan_external",)),
    "применение": (RESULT, "Реальный plan с внешними OIDC и TLS, применение и повторная сверка в модели Kubernetes", (DELIVERY + "test_plan_external",)),
    "получение выпуска": (RESULT, "Получение и повторная сверка локального подписанного комплекта",
                           (DELIVERY + "test_acquire_and_stage",)),
    "подготовка обновления": (RESULT, "Проверка квитанции подготовки и сравнение файлов версий",
                               (DELIVERY + "test_acquire_and_stage",)),
    "отпечаток целей": (RESULT, "Отпечаток, сверка допуска и отказ для служебной БД",
                        (DELIVERY + "test_target_fingerprint",)),
    "вход клиента": (RESULT, "Создание сессии туннеля, отмена, отказ и повторный выбор", (TUNNEL + "test_login",)),
    "профиль туннеля": (RESULT, "Две страницы потоков, чтение профиля и отзыв доступа на макете HTTPS",
                          (TUNNEL + "test_discovery",)),
    "локальный туннель": (RESULT, "Смена цели, отмена, передача через TCP на loopback и остановка",
                           (TUNNEL + "test_profile_changed", TUNNEL + "test_loopback")),
    "файл Kubernetes": (RESULT, "Побайтовый экспорт одного контекста и метаданные", (MATERIAL + "test_export",)),
    "загрузка Kubernetes": (RESULT, "TLS на loopback, отмена, передача, перенаправление и запрет повтора",
                            (MATERIAL + "test_identity", MATERIAL + "test_identity_redirect")),
    "данные Secret": (RESULT, "TLS на loopback для create, отмена, потеря ответа, запрет повтора, сверка",
                       (MATERIAL + "test_secret", MATERIAL + "test_secret_lost_response", MATERIAL + "test_secret_observe")),
    "параметры стенда": (RESULT, "Расчёты и доказательство отсутствия процессов",
                          (DIAGNOSTICS + "test_capacity", DIAGNOSTICS + "test_absence_proof")),
    "ремонт метаданных": (RESULT, "План и удаление вытесненного Pod на макете",
                          (DIAGNOSTICS + "test_restart_after_failed_and_unacknowledged_delete",)),
    "ключ SSH": (RESULT, "Создание и сверка файлов", (KEYS + "test_owner_signing_files",)),
    "возврат ключей": (RESULT, "Сохранение, экспорт и восстановление на макете",
                        (KEYS + "test_check_backup_after_loss_of_projection",
                         KEYS + "test_preserve_export_restore_and_unacknowledged_rotation")),
    "смена ключей": (RESULT, "Ротация, потеря ответа и отказ до подтверждения исходной ревизии в модели API",
                      (KEYS + "test_preserve_export_restore_and_unacknowledged_rotation",
                       KEYS + "test_rotation_requires_acknowledged_source")),
    "подготовка пробы": (RESULT, "Побайтовая сверка пяти документов без применения",
                         tuple(DRILL + "test_" + name for name in ("pull", "backup", "restore", "readback", "approval"))),
    "учётная запись S3": (RESULT, "Файл плана переключения по снимку без применения", (DRILL + "test_s3",)),
}
COMPONENT_RESULTS = {
    "вход и сертификаты": "ClusterIssuer с точными параметрами ACME и текущим поколением Ready. Для Keycloak конфигурация Control Center, шесть проекций, сборка Kustomize, карта клиентов и ролей, отказ при изменении TLS. Ответы Keycloak и Kubernetes смоделированы",
    "панели": "Только Control Center. Маршруты, значения OAuth2 Proxy, правила сети и сверка отсутствия Headlamp и его привязки cluster-admin. Отказ чтения или наличие каждого объекта отклоняются. Модели Helm и Kubernetes",
    "материалы": "Готовый тестовый материал, статическая и динамическая записи реестра. Отказ чтения не разрешает создание динамического секрета или начальных корней. Две области S3, проекции CA и mTLS. Неполное чтение Secret останавливает установку до S3. Модели NATS и Kubernetes, без внешнего провайдера",
    "установка служб": "Установка trust-manager и отказ при смене UID, меток, удалении или лишних репликах на моделях Helm и Kubernetes. Для реестра проверены пять объектов, авторизация на локальном HTTPS и отказ при чужом сертификате или неверном ответе. Без регистрации узла и переноса образов",
    "GitHub и ARC": "Корень репозитория и ревизия main, настройки организации, две проверки владельца, рендер Helm и сетевых политик, четыре обновления и отказ проверки прав на Secret и Pod. GitHub, Kubernetes, Helm и доступ API смоделированы",
    "поставка Actions": "Две квитанции Actions, корень репозитория и сверка main перед каждой отправкой, артефакты сборки и рендера, проверка проекций и вызовов до итоговой сверки. Модели GitHub, Kubernetes и развёртывания",
}
for group, modes in MODE_PROFILES["tools/install/portable_components.py"].items():
    if group not in ("состав установки", "подготовка хоста", "сброс хоста"):
        cases = tuple(COMPONENTS + "test_" + mode.replace("-", "_") for mode in modes)
        PAIRS[group] = RESULT, COMPONENT_RESULTS[group], cases
PAIRS["состав установки"] = (
    RESULT, "Выбор состава, применение и сверка каждого варианта для существующего Kubernetes с обязательными зависимостями. Границы моделирования указаны у компонентов. Полная установка на одном узле не выполняется",
    tuple(case for _, _, cases in PAIRS.values() for case in cases if case.startswith(COMPONENTS)))


def comparison_index():
    if set(PAIRS) - PROFILES.keys():
        raise ValueError("Unknown comparison profile")
    index = {}
    for key, fields in sorted(PROFILES.items()):
        if key in PAIRS:
            level, scope, cases = PAIRS[key]
            if level not in (RESULT, PREFLIGHT) or not cases or len(set(cases)) != len(cases) or not scope:
                raise ValueError(f"Invalid comparison: {key}")
            index[key] = level, scope, cases
        elif fields[2] in ("Шаг сценария", "Разработка и CI") or key == "архив сессии":
            index[key] = INTERNAL, "", ()
        else:
            index[key] = UNPAIRED, "", ()
    return index


def comparison_column(level, scope, cases):
    if not cases:
        return level
    links = []
    for case in cases:
        module, _, method = case.split(".")
        links.append(f"[`{method}`](../../tools/install/{module}.py)")
    return f"**{level}** · {scope} · " + ", ".join(links)


def report():
    index = comparison_index()
    totals = {level: sum(item[0] == level for item in index.values())
              for level in (RESULT, PREFLIGHT, UNPAIRED, INTERNAL)}
    rows = list(inventory())
    total = len({row[0] for row in rows})
    lines = [
        "---", "id: OPS-CLI-2531", "title: Реестр консольных операций", "type: operations",
        "status: approved", "owner: developer", "version: 1.53.0", "updated: 2026-12-30", "---",
        "", "# Реестр консольных операций", "",
        "Статическая сверка [#2531](https://github.com/codex-k8s/kodex/issues/2531) начата по исходникам "
        "ревизии `bde7144313d65404add5810170002a4a4228133e`. Изменения мастера проверяются от `86d7d1061b9040c8b9baffe1e9f6bed02e24f208`. Начальная точка сравнения "
        "`c0a0d45b75f1e0c8e9223d7d7bda4964bb96f808`.",
        "",
        f"Реестр охватывает исходные файлы ({total}) и профили операций ({len(PROFILES)}). Найдите команду в [таблице точек входа](#точки-входа-и-обёртки) "
        "и по профилю определите права, действие и проверку. Один файл может реализовывать несколько операций. "
        "Обёртки и их исполнители связаны через профиль и колонку вызова. Названия проверок обозначают способ проверки. "
        "Фактические результаты приведены отдельно в [журнале](../acceptance/operations-2529.md).",
        "",
        "У backup-controller выбор копии и попытки задают `BACKUP_CONTROLLER_BACKUP_ID`, `BACKUP_CONTROLLER_RESTORE_ID`, "
        "`BACKUP_CONTROLLER_EXPECTED_APPROVAL_ID` и `BACKUP_CONTROLLER_EXPECTED_TARGET_SHA256`. "
        "Для восстановления доверия оператор отдельно задаёт `INTERNAL_RPC_AUTHORITY_RESTORE_ACTION`, "
        "`INTERNAL_RPC_AUTHORITY_RESTORE_ID`, `INTERNAL_RPC_AUTHORITY_DATABASE_CLUSTER_ID` и `INTERNAL_RPC_AUTHORITY_RECOVERY_TARGET`. "
        "Для prepare-reviewed и complete-reviewed обязателен `INTERNAL_RPC_AUTHORITY_EXPECTED_BACKUP_MANIFEST_SHA256`. Доступ определяют серверные проверки, служебные идентичности и допуски соответствующего контура.",
        "", "## Как найти операцию", "",
        "1. **Восстановление и доступ к данным.** В [мастере и администрации](../runbooks/portable-install.md) "
        "доступна локальная копия Control Plane. Мастер также читает [копии из S3](#чтение-копий-и-квитанций-из-s3), "
        "сверяет содержимое, записывает квитанцию проверки после подтверждения, сверяет квитанцию пробы и отпечаток целей с файлом допуска. Для [репозитория резервных копий](backup-restore.md) "
        "доступны [создание копии и управление хранением](../runbooks/backup-controller.md), для отдельного стенда — проба с проверкой задания и допуска владельца. "
        "В разделе «Политика RPC» доступно [восстановление БД полномочий](authority-rotation-1390.md). Ремонт прав после прерванной миграции требует независимого от Control Center доступа оператора.",
        "2. **Работа с Kubernetes.** В [личном подключении](kubernetes-identity-setup-ui-2145.md) "
        "и при [подготовке Secret](managed-kubernetes-secret-material-2145.md) выберите «Вход и сеть» → «Файлы Kubernetes» в мастере. "
        "Для [перенаправления портов](kubernetes-gateway-stream-consumer-2145.md) откройте «Туннель Kubernetes» в том же разделе. "
        "Содержимое файлов не передаётся веб-интерфейсу. В «Ключах установки» доступны "
        "[восстановление и смена ключей черновиков](secret-drafts-1068.md) и "
        "[создание ключей подписи SSH Compose](../../tools/ssh-compose/README.md). В «Диагностике k3d» доступны "
        "[проверка места и процессов](staging-capacity-preflight-1931.md) и отдельная "
        "[очистка записей вытесненных Pod](evicted-pod-metadata-recovery-2033.md). "
        "Для [изменения профиля AppArmor](runner-policy-release.md) откройте «Изоляция поставщика». "
        "Для [первого подключения провайдера и восстановления](provider-bootstrap-1150.md) выберите «Маршруты» → «Начальная настройка провайдера».",
        "3. **Обновление и продолжение.** [Панель обновлений](../../services/staff/control-center/src/features/administration/ReleaseUpdatePanel.vue) "
        "читает состояние и открывает [локальную проверку файлов](../../services/staff/control-center/src/features/administration/ReleaseUpdatePanelBundle.vue). "
        "[Подписанный комплект](image-only-upgrade-2067.md) можно получить в мастере на узле установки. "
        "Мастер ищет релиз в Git, позволяет повторить проверку и готовит комплект для точного тега при совпадении схем. Мастер [обновляет службы с сохранённой очередью и сверяет прерванную попытку](image-only-upgrade-2067.md). При несовпадении схем подготовка обновления требует дополнительных проверок. "
        "Для неизменного плана новой установки мастер поддерживает `resume-authority-published` и `resume-authority-bootstrap`. "
        "Если часть служб уже запущена, [мастер](../runbooks/portable-install.md) "
        "продолжает установку через `resume-workloads` по исходному плану или по составному профилю. "
        "Откройте «Установка → Продолжение установки и обновление».",
        "4. **Миграции и выпуск.** Вкладка «Политика RPC» поддерживает перечисленные ниже переходы. Для произвольной "
        "[смены версии полномочий](authority-rotation-1390.md), [активации актуальности](authority-freshness-1313.md), "
        "[ограниченных миграций](control-plane-immutable-migration-1855.md) и [отдельных выпусков компонентов](independent-releases.md) "
        "для каждого профиля проверяйте целевую ревизию. Для адресных выпусков откройте [Пошаговое обновление служб](../runbooks/portable-install.md). "
        "Для Control Center до применения можно выбрать «Осмотреть состояние» → «Без журнала» с исходным планом. "
        "Осмотр не подтверждает завершение. Для сверки результата или возврата нужен журнал применения. "
        "Выпуск Control Center отдельно проверяйте в браузере, а после настройки маршрута реестра отдельно проверяйте получение образа.",
        "5. **Доступ к узлу.** На вкладке «Вход и сеть» выберите [Узел SSH Compose](../../tools/ssh-compose/README.md) "
        "или [Доступ Teleport](../runbooks/remote-hot-reload.md). Проверяйте права отдельного пользователя "
        "независимо от проверки привилегированного этапа установки.",
        "", "## Как сверять покрытие", "",
        "Пути и действия соотнесены с [маршрутами Control Center](../../services/staff/control-center/src/app/router/index.ts), "
        "[OpenAPI](../../contracts/openapi/control-api-gateway/v1/openapi.yaml), [мастером](../../tools/install/portable_desktop.py) "
        "и его [исполнителем](../../tools/install/portable_wizard.py). Для действий до запуска или при недоступности платформы "
        "точка управления находится на машине оператора. Внутреннему процессу указан вызывающий механизм. "
        "Наличие процесса или кнопки просмотра не подтверждает возможность выполнить операцию через интерфейс.",
        "",
        "Для каждой операции вручную сопоставьте результат и изменения CLI и интерфейса на одинаковых исходных данных. "
        "Проверьте отказ без прав, отмену до записи, потерю связи, восстановление состояния после перезагрузки и безопасный повтор. "
        "Для необратимых действий используйте изолированную установку. Параметры закрытых файлов вводятся на узле оператора.",
        "",
        "### Сверка диагностики k3d в мастере и CLI", "",
        "На Linux нужны Python 3 с Tk, Xvfb, xauth, Bubblewrap и доступ к пользовательским пространствам имён. "
        "Из корня поставки выполните "
        "`timeout 120s xvfb-run -a -s '-screen 0 1600x1200x24' python3 -B -m unittest discover -s tools/install -p 'test_portable_diagnostics_equivalence.py'`. "
        "Ожидаются три успешные проверки без пропусков. Настоящие команды и окно мастера работают с одноразовыми "
        "ответами Kubernetes, Docker, k3d и Git. Консольная сверка процессов выполняется с отдельным домашним каталогом без сети.",
        "",
        "1. В «Параметрах стенда» сравниваются видимые пороги и остаток для каждого узла и файловой системы "
        "в двух режимах. При отказе чтения, в том числе из-за прав файла подключения, прежний результат исчезает. "
        "Для процессов вытесненных Pod сверяются число снимков и отсутствие рабочих процессов без удаления записей.",
        "2. В «Ремонте метаданных» сравниваются план и UID. Отмена по умолчанию сохраняет план без записи намерения. "
        "После отказа до удаления и потери ответа после первого удаления требуется сверка. При новом открытии мастера "
        "выберите прежний каталог и нажмите «Сверить результат». Подтвердите оставшуюся запись. "
        "Проверка сопоставляет события журнала, точный состав удалённых и оставшихся Pod с CLI.",
        "",
        "### Сверка ключей установки в мастере и CLI", "",
        "На Linux нужны Python 3 с Tk, Xvfb, xauth, Bash, jq, Go по версии модулей и локальный кеш зависимостей. "
        "Из корня поставки выполните "
        "`timeout 180s xvfb-run -a -s '-screen 0 1600x1200x24' python3 -B -m unittest discover -s tools/install -p 'test_portable_keys_equivalence.py'`. "
        "Ожидаются три успешные проверки без пропусков. Исполняются штатные команды Go, bootstrap и окно мастера "
        "с временными ключами. Ответы Kubernetes и подтверждения брокера моделируются в закрытом каталоге.",
        "",
        "1. В «Ключах установки» отмените создание пары SSH Compose и проверьте отсутствие файлов. "
        "После подтверждения проверьте режимы файлов и отпечаток открытой части. При новом открытии окна "
        "«Проверить пару» показывает тот же отпечаток. Повторная генерация не заменяет файлы.",
        "2. Для черновиков «Сохранить резерв» при наличии объекта только проверяет его, даже если проекция утрачена. "
        "Если проверяемый объект исчез или сменил UID, остановитесь и сверьте состояние заново. "
        "Создание резерва требует отдельного подтверждения. Для возврата отсутствующей проекции укажите точный файл. "
        "Восстановление проверяет резерв и при необходимости создаёт его.",
        "3. Подготовьте следующую ревизию, отдельно подтвердите её резерв и смену проекции. "
        "При потере ответа выберите тот же файл после нового открытия мастера и нажмите «Сверить состояние». "
        "Проверка сопоставляет проекцию, оба резерва и состояние брокера с результатом CLI на том же файле. "
        "Повтор не должен создавать следующую ревизию.",
        "",
        "### Локальная сверка целей при отключённой платформе", "",
        "1. В доверенной копии поставки откройте `./install.sh --desktop` → «Цели пробы». Нужны Python с Tk, "
        "Go по версии модуля backup-controller и локальный кеш зависимостей. Подключение к Kubernetes не требуется.",
        "2. Выберите среду и принадлежащий вам `targets.json` с правами `0400` в личном каталоге `0700`. "
        "Нажмите «Проверить цели». Штатная команда `fingerprint-targets` рассчитает отпечаток без паролей и ключей.",
        "3. Для дополнительной сверки выберите защищённый таким же образом `approval.json` и впишите из независимого "
        "плана ID копии, пробы и допуска. Повторите проверку. При расхождении, истекшем сроке или сроке более 24 часов "
        "мастер закроет сохранение отчёта. Команда не выдаёт полномочий и не проверяет доступность либо пустоту целей.",
        "4. Нажмите «Сохранить отчёт», выберите каталог `0700` и подтвердите запись. Мастер повторит проверку и перечитает "
        "новый файл `restore-check-*/report.json`. Для повторной сверки после перезапуска укажите те же входные данные, "
        "нажмите «Сверить отчёт» и выберите сохранённый файл. В отчёте нет содержимого файлов целей. "
        "Восстановление не выполняется и квитанция пробы не создаётся.",
        "",
        "Проверка с синтетическими целями и локальной сборкой контроллера выполняется из корня репозитория командой "
        "`timeout 240s python3 -B -m unittest discover -s tools/install -p 'test_portable_restore_targets.py'`.",
        "", "### Чтение копий и квитанций из S3", "",
        "1. В доверенной копии поставки откройте `./install.sh --desktop` → «Цели пробы», выберите среду и нажмите "
        "«Копии в S3…». Нужны Go и локальный кеш зависимостей, как для проверки целей. Штатный контроллер при запуске "
        "также проверяет наличие `pg_dump`, `pg_restore` и `createdb` в PATH. Для чтения каталога не требуются подключение к БД и работающий Control Center.",
        "2. На машине оператора выберите свой `repository.json` с правами `0400` в каталоге `0700`. Используйте доверенный "
        "адрес HTTPS и права на чтение и перечисление версий в выбранном репозитории. Содержимое файла читает только "
        "контроллер. Укажите префикс из `BACKUP_CONTROLLER_REPOSITORY_PREFIX` и ревизию выпуска контроллера из "
        "`BACKUP_CONTROLLER_RELEASE_REVISION` в формате `sha256:` и 64 строчных шестнадцатеричных цифры. "
        "Ревизия, при которой создана копия, отображается отдельно и может отличаться.",
        "3. Нажмите «Найти копии» и выберите ID. Контроллер возвращает только полный список в пределах восьми страниц "
        "по 512 версий и 16 манифестов. При известном ID можно сразу ввести его и нажать «Открыть копию». Сверьте "
        "дату, SHA-256 манифеста, количество баз и объектов и объём с планом. На этом шаге подтверждается связь "
        "манифеста с существующей квитанцией проверки.",
        "4. Для повторного чтения данных нажмите «Сверить содержимое». Сверьте объём и подтвердите расходы на чтение "
        "и трафик. Контроллер проверит точные версии и неизменность наблюдаемой блокировки без создания квитанции. "
        "Для остановки нажмите «Отменить чтение». Если ещё идёт подготовка контроллера, дождитесь её завершения. "
        "При ошибке или перезапуске заново откройте копию по ID. Проверка начинается сначала, результат в мастере не сохраняется.",
        "Если квитанции ещё нет, укажите известный ID и выберите «Показать манифест». Сверьте SHA-256, среду, выпуск и объём. "
        "Выберите «Записать квитанцию…» только с правом на блокировку и запись в S3. После подтверждения контроллер "
        "сверит версию под блокировкой и перечитает данные. Мастер отдельно прочитает квитанцию. Если подтверждение "
        "не получено, проверьте состояние через «Открыть копию» до нового действия. Манифест сам по себе не разрешает восстановление.",
        "5. Для сверки уже завершённой пробы введите ID пробы, ID допуска и отпечаток целей из независимого плана. "
        "Нажмите «Сверить квитанцию пробы». Мастер проверит точную привязку к открытой копии и покажет время пробы. "
        "По [правилам восстановления](backup-restore.md) отдельно нужны подтверждение RPO и RTO и безопасная очистка целей.",
        "6. В среде «Стенд» для проверки изолированных целей выберите в «Целях пробы» файл `targets.json`. "
        "В «Копиях в S3» укажите отпечаток целей из независимого плана. Нажмите «Проверить пустоту целей». "
        "После подтверждения контроллер проверит подключения к PostgreSQL, отсутствие целевых баз и пустоту префикса S3. "
        "Нужен узел с доступом к целям и внутреннему тестовому сервису SeaweedFS. Поддерживаются только корзина "
        "`kodex-restore-fixture` и префиксы `e2e-restore-…` по правилам контроллера.",
        "7. После пробы дополнительно выберите `approval.json` в «Целях пробы», откройте копию по ID и заполните "
        "поля пробы из плана. «Сверить объекты пробы» проверяет версии всех объектов в S3. «Проверить остаток» "
        "показывает их количество после очистки. Контроллер сверяет исторический допуск и квитанцию. Эти действия "
        "не дают права очистки и не подтверждают содержимое баз. Неизвестный ответ требует нового чтения.",
        "8. «Перенести ID в цели пробы» заполняет только ID копии для локальной сверки с допуском. "
        "Эта кнопка не изменяет S3.",
        "9. Только на стенде с действующим допуском при ненулевом остатке можно отдельно нажать «Очистить объекты пробы». "
        "Сверьте ID, число версий и отпечаток целей. По умолчанию выбрана отмена. После подтверждения мастер ещё раз проверяет "
        "допуск, квитанцию и остаток. Контроллер с блокировкой удаляет только версии S3 по квитанции. Копия и базы сохраняются. "
        "Для завершения необходимы два подтверждения пустого остатка. При прерывании снова откройте копию и проверьте остаток. "
        "Чтение доступно и после истечения допуска, повторное удаление без действующего допуска исключено.",
        "",
        "Для проверки чтения и локальной сверки целей без сборки и подключения к S3 запустите "
        "`make test-portable-backup-views`. Проверка входит в `make test-install-contract` и использует имитацию ответов "
        "контроллера. Без Tk или дисплея сценарий скрытого окна пропускается. Для проверки с виртуальным дисплеем "
        "используйте `xvfb-run -a make test-portable-backup-views`. Паритет отпечатка с настоящим контроллером "
        "проверяется отдельной командой из раздела о локальной сверке целей.",
        "", "## Сравнение ресурсов до установки", "",
        "1. В мастере откройте «Вход и сеть» → «Профиль развёртывания». Используйте начальные параметры или откройте "
        "локальный профиль JSON без паролей. После редактирования нажмите «Проверить профиль».",
        "2. Для сравнения укажите YAML ресурсов до добавления профиля и ведомость JSON из той же проверенной поставки. "
        "Укажите имя хоста, совпадающее с публичными маршрутами. Нажмите «Сравнить ресурсы». "
        "В окне доступны только вид, пространство имён, название и характер изменения. Подпись поставки проверяется отдельно.",
        "3. Проверьте набор ресурсов и SHA-256. В «Сохранить комплект…» выберите личный каталог с правами 0700. "
        "Мастер повторно проверит данные, создаст новый подкаталог с profile.json и render.yaml и перечитает результат. "
        "Смена исходного YAML или ведомости требует нового сравнения. Файлы не применяются к кластеру.",
        "", "## Получение подписанного выпуска на узле установки", "",
        "1. В Control Center откройте «Администрирование → Обновления» и выберите точный тег. "
        "До первого запуска возьмите тег из публикации выпуска. На узле установки нужны доверенные исходники, "
        "Node.js, Git, Python с Tk и зависимости штатной проверки файла версий.",
        "2. Откройте `./install.sh --desktop` → «Выпуск», введите тег и выберите свой каталог `0700`. "
        "Для загрузки с GitHub оставьте поле местного комплекта пустым. Для местной копии выберите каталог "
        "`0700` с файлами `release-manifest.json`, `release-manifest.sig` и `release-lock.json` с правами `0600`. "
        "Обе проверки сверяют тег с GitHub. Браузер не получает доступ к каталогам узла.",
        "3. Нажмите «Проверить выпуск». Сверьте профиль, ревизию, SHA-256 файла версий и папку. "
        "Нажмите «Сохранить комплект» и подтвердите запись. При отмене папка не создаётся. "
        "Мастер повторяет проверку штатным `acquire`, сравнивает комплект с одобренным и перечитывает записанные файлы. "
        "В существующей папке принимаются только те же три файла. Установка и обновление не запускаются.",
        "4. После перезапуска укажите тот же тег, нажмите «Сверить сохранённый» и выберите созданную мастером "
        "папку `kodex-release-<SHA-256 манифеста>`. При неполной записи сохраните комплект в другом каталоге "
        "после новой проверки. Передача файла версий в рендер описана в [инструкции](image-only-upgrade-2067.md).",
        "",
        "Сверка с CLI на искусственном подписанном выпуске без сети из корня репозитория выполняется командой "
        "`timeout 180s python3 -B -m unittest discover -s tools/install -p 'test_portable_release_acquisition.py'`.",
        "", "## Индекс парных проверок GUI и CLI", "",
        f"Из {len(index)} профилей для {totals[RESULT]} можно сравнить результат указанного действия, "
        f"для {totals[PREFLIGHT]} — только шаги до записи. Число самостоятельных профилей без парного теста — {totals[UNPAIRED]}. "
        f"Служебные профили ({totals[INTERNAL]}) относятся к внутренним этапам, фоновым вызовам, разработке и CI.",
        "",
        "Это статический указатель на тесты. Последняя колонка задаёт границы сравнения. Проверка одного шага "
        "не подтверждает весь профиль. Один запуск может проверять несколько профилей. Для компонентов сравниваются "
        "приём и отклонение параметров, отмена, отказ на проверке готовности Kubernetes, журнал и защита повтора. "
        "Для cert-manager дополнительно сравниваются состав ClusterIssuer, целевой контекст Helm и "
        "проверка актуального Ready после применения. Используются временный архив, отдельная ведомость его хеша "
        "и модели Helm и kubectl. Тесты не обращаются к GitHub или рабочему кластеру.",
        "",
        "Нужны Linux с пользовательскими пространствами имён, Python с Tk и PyYAML, Xvfb, xauth, Bubblewrap, "
        "Bash, jq, yq, kustomize, kubectl, Node.js, OpenSSL, Go и заполненный локальный кеш зависимостей. "
        "Тесты внешнего доступа используют TLS на loopback. У выпуска временный ключ и имитация GitHub.",
        "",
        "В группе `--group components` сравниваются отдельные варианты установки, а не все сочетания настроек. "
        "Для реестра нужны curl и Python с bcrypt. Запросы к реестру идут по HTTPS в отдельном сетевом пространстве. "
        "В `--group continuation` есть также прогоны через установщик до итоговой сверки. Внешние службы и Kubernetes заменяет оснастка.",
        "",
        "В группе `--group settings` сравниваются файлы после локального рендера. "
        "Группа `--group observations` запускает обе программы в Bubblewrap без сети. Синтетический kubeconfig "
        "расположен внутри изоляции по штатному пути. Метаданные Kubernetes, слои реестра и журнал "
        "исполнителя предоставляет тестовый kubectl. Сверка контроллера использует одноразовый репозиторий Git. "
        "Для групп `archive` и `registration` нужны непривилегированный пользователь, полный комплект PostgreSQL 18 в PATH "
        "и минимум 4 ГиБ свободного места для штатной проверки каталога. В группе `archive` тест заменяет kubectl, запускает "
        "PostgreSQL без TCP и независимо восстанавливает обе копии с проверкой данных в отдельных базах.",
        "",
        "В группе `--group trust` мастер и CLI внутри Bubblewrap создают отдельные планы. Тест сравнивает все "
        "поля, кроме заново назначаемого идентификатора намерения. Отпечаток каждого плана проверяется целиком. "
        "Состояния заданий, журнал, отпечатки программ и правила сети предоставляет оснастка. Изменения в кластере, "
        "ротация и запуск программ внутри Pod не выполняются.",
        "",
        "В группе `--group control` в той же изоляции открывается окно «Миграции и остановка служб». "
        "Сверяются параметры программ, отмена, отказы и результаты подготовки планов или чтения состояния. "
        "Для независимых планов отдельно проверяются новые идентификаторы, пути и отпечатки. "
        "В переходах 015→028 и 044→045 сверяются применение и возврат служб по журналу. "
        "Группа `--group service_mode` проверяет закрытие API с ответом на изменение и без него. "
        "Пока реплики останавливаются, мастер различает принятый запрос и неизвестный исход. "
        "В обоих случаях повторная запись запрещена до сверки состояния. "
        "Для ремонта каталога прав артефактов нужны yq и kustomize. Временная копия истории заканчивается "
        "миграцией 051, действующая история проверяется отдельно. После потери ответа на создание Job "
        "параметр `--artifact-grant-catalog-recovery-sha` фиксирует хеш журнала перед сверкой. "
        "Создание Job, ответы Kubernetes, Docker и БД моделируются. Реальные службы не останавливаются. "
        "Группа `--group release` запускает штатные программы пошагового выпуска с моделями Kubernetes и Docker "
        "в Bubblewrap без сети. Состояние ресурсов хранится только во временном JSON. "
        "Для Control Center используется временный сертификат. При потере ответа после изменения "
        "проверяются отказ при недоступности цели, сверка и защита от повторной записи.",
        "",
        "В группе `--group hosts` проверяются подготовка и сброс узла, лимит PostgreSQL, кэш Go и ключи исходящих соединений. "
        "UID 0 действует в изолированном пользовательском пространстве без привилегий. Пакеты не устанавливаются. "
        "Удаление при сбросе разрешено имитатору только для тестовых файлов и пустых каталогов. "
        "Кэш и проекции создаются заново в изоляции. `--group client` устанавливает клиент Teleport из синтетического "
        "архива во временный каталог и готовит документы SSH Compose. `--group role` проверяет привязку политики роли "
        "на модели Kubernetes, включая повторное открытие плана после подтверждения или потери ответа.",
        "",
        "Для групп `catalog` и `recovery` дополнительно нужны программы PostgreSQL 18 в PATH и локальный кеш Go. "
        "Проверки используют временную БД и модель S3. В `--group recovery` сверяются права читателя и восстановление "
        "одной копии в две базы через CLI и локальный бинарник по параметрам задания мастера. Kubernetes и допуск "
        "смоделированы. Базы рабочей установки не читаются. "
        "В группах `trust_access`, `trust_restore`, `trust_delivery` и `trust_paired` службы и Kubernetes заменены моделями. "
        "Для `trust_delivery` дополнительно нужны программы PostgreSQL 18 в PATH. Права издателя проверяются на "
        "двух временных БД с аутентификацией SCRAM через Unix-сокет. Для `trust_restore` используется "
        "штатная программа Go с тестовым перенаправлением TCP на локальный сервер с TLS. "
        "Сверяются команды контроллера и их состояния. Восстановление к моменту времени не запускается. "
        "Группы `provider` и `route` сверяют подготовку провайдера и публикацию ручного маршрута по моделям установки "
        "без запросов к поставщику и подключения к действующим службам.",
        "",
        "В группах `admission`, `managed_file`, `registration`, `service_mode`, `runtime` и `release_web` нужны установленные зависимости Control Center. "
        "Сравнение использует компоненты или модели веб-приложения. Живой вход и проверка в браузере проводятся отдельно.",
        "",
        "В группе `--group edge` сравниваются создание плана для двух кластеров, применение и сверка. "
        "Права UID 0 действуют только в отдельном пространстве пользователей. Команды systemd, Docker и Kubernetes заменены. "
        "Мастер использует проверенный снимок подключения к источнику и повторно сверяет исходный файл перед изменениями. "
        "До обращения к API для каждого подключения проверяются один контекст, один кластер, один пользователь "
        "и соответствие их имён. Допустим встроенный токен либо встроенные данные пары сертификата и ключа. "
        "Исполняемые расширения, ссылки на внешние файлы в итоговом снимке, подмена пользователя и прокси исключены. "
        "При смене контекста, UID или файла заново проверьте оба подключения и состояние прежней попытки.",
        "",
        "Группа `--group launcher` строит план штатными входами install.sh на локальном манифесте без связи с кластером. "
        "В `--group executor` процессы исполнителей работают один цикл с моделями системных служб и БД. "
        "Группа `--group cleanup` проверяет выбор и удаление одного тестового Deployment через локальный HTTPS в Bubblewrap. "
        "Запрос защищён версией и UID. Отдельно проверяются сохранность исключённого пространства и чтение после потери ответа.",
        "",
        "Из корня репозитория выполните "
        "`timeout 3600s xvfb-run -a -s '-screen 0 1600x1200x24' python3 -B tools/dev/test_operation_equivalence.py`. "
        "Для отдельной группы добавьте `--group` и её имя, например `--group tunnel` для локального туннеля. "
        "Список групп доступен через `python3 -B tools/dev/test_operation_equivalence.py --help`. "
        "Мастер открывается в Tk, консольная программа запускается отдельно. Проверки используют временные файлы "
        "и имитацию внешних исполнителей. JSON выводит результат по каждому профилю на текущей ревизии. "
        "`PASS` требует успешного выполнения всех перечисленных тестов, `FAIL` означает сбой, "
        "`NOT RUN` — отсутствие прогона или пропуск, `N/A` — служебный профиль без отдельного сравнения.",
        "", "## Профили операций", "",
        "| Профиль | Назначение | Права | Экран и действие | API или исполнитель | Покрытие | Проверка | Сравнение GUI и CLI |",
        "| --- | --- | --- | --- | --- | --- | --- | --- |",
    ]
    for key, fields in sorted(PROFILES.items()):
        lines.append("| " + " | ".join((key, *fields, comparison_column(*index[key]))) + " |")
    lines.extend(["", "## Точки входа и обёртки", "",
        "Сканирование читает отслеживаемые и новые неигнорируемые файлы без исполнения. Включены Go, shell, Python, "
        "JavaScript, TypeScript, Makefile, сценарии package.json и вызываемые модули установщика. "
        "У Go учитываются соседние файлы команды, [диспетчер backup-controller](../../" + BACKUP_DISPATCH + ") "
        "и выбор [действия restore-operator](../../" + RESTORE_DISPATCH + ") в [задании восстановления](../../deploy/k8s/base/internal-rpc-authority-restore/runtime.yaml). "
        "Тесты, их данные и символические ссылки исключены.",
        "",
        "Варианты включают подкоманды, обнаруженные значения параметров, этапы и действия панелей. Флаги всего файла указаны "
        "один раз при первом появлении пути. В последней колонке приведены другие найденные параметры, "
        "в том числе аргументы дочерних программ. Синтаксис отдельного режима определяет исходник. "
        "Динамически составленные имена и значения из окружения требуют ручной сверки.",
        "",
        "Проверка `python3 -B tools/dev/operation_inventory.py` входит в `make test-install-contract` и отклоняет расхождение. "
        "При добавлении команды проверьте диспетчер и вызывающие обёртки, уточните профиль и тест, "
        "зарегистрируйте новую точку входа, затем выполните `python3 -B tools/dev/operation_inventory.py --write` и проверьте изменения. "
        "Незарегистрированный файл или рассогласование режимов смешанной операции с исходником блокирует и перезапись.",
        "",
        "| Исходник | Профиль | Режимы и варианты | Флаги, найденные в разборе аргументов | Остальные параметры |",
        "| --- | --- | --- | --- | --- |"])
    previous = None
    for path, key, modes, declared, other in rows:
        # Длинные перечни целей и скриптов разбиты на части для чтения с телефона.
        for offset in range(0, max(1, len(modes)), 20):
            first = previous != path
            flags = ", ".join(declared) if first else ""
            extras = ", ".join(other) if first else ""
            names = ", ".join(modes[offset:offset + 20]).replace("|", r"\|")
            lines.append(f"| [{path}](../../{path}) | {key} | {names or '—'} | {flags or '—'} | {extras or '—'} |")
            previous = path
    return "\n".join(lines)+"\n"


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--write", action="store_true")
    result = report()
    if parser.parse_args().write:
        REPORT.write_text(result)
    elif not REPORT.is_file() or REPORT.read_text() != result:
        raise SystemExit("CLI inventory drift: review tools/dev/operation_inventory.py --write")
