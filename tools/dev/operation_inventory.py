"""Сверка поверхности CLI с опубликованным перечнем. Исходники читаются без исполнения."""

import argparse
import ast
import json
from pathlib import Path
import re
import subprocess

ROOT = Path(__file__).resolve().parents[2]
REPORT = ROOT / "docs/operations/command-inventory-2531.md"
WORD = r"[a-z][a-z0-9._-]*"
QUOTED = re.compile(r"""['"](""" + WORD + r""")['"]""")
FLAGS = re.compile(r"(?<![\w-])--[a-zA-Z][\w-]*")
EXCLUDED = re.compile(r"(^|/)(fixtures?|tests?|testdata|mockups|node_modules|__tests__)/|(^|[./_-])(test|spec)([._-]|$)")
PROFILES = {
    "мастер": ("План, проверка, установка, продолжение, проба тома и перенос",
               "Оператор ОС и kubeconfig цели", "Установка и восстановление", "portable_wizard", "Настольный", "test_portable_desktop.py, test_portable_wizard.py"),
    "копия базы": ("Копия Control Plane, сверка и пробное восстановление новой или сохранённой копии",
                   "Владелец установки. Подключает оператор k3d-kodex с get и pods/exec, приватный каталог, для пробы локальный Docker",
                   "Администрирование → Резервная копия базы. Подключение каталога в мастере → Копия базы", "POST /api/v1/administration/backups, GET /api/v1/administration → portable_backup → control-plane-pre-migration-backup.mjs и portable_rehearsal",
                   "Веб. Только локальный архив Control Plane", "test_portable_backup.py, test_maintenance_backup.py, TestInstallationMaintenanceComponent"),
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
    "вход": ("Выбор установщика и компонентов", "Оператор хоста", "Установка и восстановление",
             "install.sh → portable_desktop", "Часть. Нет выбора компонентов хоста", "test-install-contract"),
    "поставка": ("Создание, обновление и сверка установки", "Оператор кластера",
                 "Установка и восстановление", "portable_wizard → portable-release.sh",
                 "Часть. Нужны обновление и продолжение отдельных фаз", "test-install-contract"),
    "маршруты": ("Изменение каталога и исходящего доступа", "Оператор установки",
                 "/administration/providers", "/api/v1/provider-route-registrations",
                 "Мастер → Маршруты и Control Center → Заявки. Ручная изоляция при аварии отдельно", "test_provider_catalog_rollout.py, test_provider_route_review.py, test_provider_catalog_online.py"),
    "канал": ("Проверка и подготовка профиля установки, включая отдельный сервис связи при maintenance_channel",
              "Профиль создаёт оператор поставки. Режим переключает администратор установки с organization.manage",
              "Администрирование → Режим обслуживания → Проверить состояние, включить или выключить",
              "GET /api/v1/administration, PUT /api/v1/administration/maintenance, GET /maintenance/v1/check, GET /maintenance/api/v1/administration, POST /maintenance/api/v1/administration/backups, POST /maintenance/api/v1/administration/availability",
              "Переключение веб-панели, проверка служб и заявки владельца на копию или подготовку служб. При сбое bootstrap после перезагрузки доступны подготовка служб и команды копирования с повторной проверкой прав. При полном отключении шлюза только проверка связи",
              "test_maintenance_channel.py, TestInstallationMaintenanceComponent, platform-views.synthetic.spec.ts"),
    "отчёт образа": ("Просмотр отчёта о рисках конкретной ревизии",
              "Владелец или администратор с доступом к рецепту и артефакту",
              "Образы → рецепт → Отчёт об уязвимостях (#vulnerability-report)",
              "getImageVulnerabilityReport и версия уровня организации",
              "Веб для опубликованного отчёта. Чтение исходных данных сканера остаётся операцией установки",
              "vulnerability-api.test.ts, vulnerability-report-store.test.ts"),
    "сборка образа": ("Сборка, допуск и публикация образа сотрудника",
              "Автор рецепта в пределах предоставленных прав. Сборку и проверку выполняют отдельные системные роли",
              "Образы → рецепт → Пересобрать и История",
              "/api/v1/projects/{projectRef}/role-image-recipes/{recipeRef}/commands",
              "Внутренние обработчики вызываются при сборке. Подробный ход отдельных этапов требует сверки",
              "Тесты role-image-builder и role-images"),
    "архив сессии": ("Перенос и подготовка восстановления сессии",
              "Контроллер и исполнитель архива с ограниченным доступом к целевой версии",
              "Продолжение сессии в чате", "session-archive → controller, worker, prepare-restore",
              "Фоновый вызов. Для подробной диагностики архива пока требуется доступ к кластеру",
              "test-session-archive-seaweedfs-e2e"),
    "обслуживание": ("Изоляция API, ротация ключей, смена проекции и возврат трафика", "Оператор выпуска, права Kubernetes на целевые объекты",
                     "Администрирование → Режим обслуживания → Проверить состояние и включить. Мастер → Политика RPC. После возврата проверить службы и снять паузу в Control Center", "GET /api/v1/administration, PUT /api/v1/administration/maintenance, GET /maintenance/v1/check. Шаги перехода через portable_policy",
                     "Control Center запускает сервис, проверяет связь и права, передаёт панель и восстанавливает её после перезагрузки. Переходы 125 и 126 на 127, 126 и 127 на 128, 128 на 129 выполняет мастер оператора. Веб пока не запускает смену политики", "test_portable_policy.py, authority-catalog-transition.cli.test.mjs"),
    "схема": ("Миграции и проверка версии хранилища", "Идентичность миграций компонента",
              "Мастер → установка", "portable-release.sh → Job", "Часть. Нет отдельных операций ремонта", "test-install-contract"),
    "доверие": ("Активация, восстановление и наблюдение за ротацией", "Оператор полномочий",
                "Нет", "Локальный CLI полномочий", "Нужны сверка, план и подтверждение", "go test ./cmd/cli"),
    "резерв": ("Копирование и восстановление данных", "Оператор резервных копий",
               "Нет", "Локальная оснастка", "Нужен выбор копии и сверка восстановления", "Проверка восстановления на отдельной установке"),
    "проверка архива": ("Состояние хранилища и последняя операция текущей сессии",
                    "Веб требует доступа к запуску и выбранной сессии. Режим отладки доступен владельцу и администратору",
                    "Чат → выбрать одну сессию → Режим отладки → Хранение сессии",
                    "GET /api/v1/runs/{runRef} → sessionReadiness.latestArchiveTask",
                    "Веб показывает ход, попытки, номер задачи и причину ошибки. Классификация строк журналов Pod до регистрации результата остаётся диагностикой оператора",
                    "chat-navigation.synthetic.spec.ts и тесты watch-session-archive"),
    "диагностика": ("Исследование состава образа в BuildKit на стенде разработки", "Локальный оператор k3d-kodex с доступом к BuildKit",
                    "Состав опубликованного образа доступен в карточке образа сотрудника", "image-inventory-probe.sh",
                    "Отладка произвольного локального исполняемого файла до публикации образа требует доступа разработчика к хосту и не передаётся веб-клиенту",
                    "Проверка состава по закреплённому дайджесту"),
    "выпуск": ("Подготовка, сверка и применение выпуска", "Оператор выпуска", "Нет",
               "Оснастка выпуска", "Нужна привязка плана к шагам выпуска", "Тесты tools/release"),
    "установка": ("Подготовка инфраструктуры и профиля", "Оператор установки",
                  "Мастер → план", "Оснастка установки", "Проверить отдельные шаги вне мастера", "test-install-contract"),
    "стенд": ("Подготовка и проверка стенда разработки", "Разработчик с локальным доступом",
              "Нет", "dev.sh и локальные утилиты", "Технический контур разработки", "test-full-local-e2e-entrypoint"),
    "сборка": ("Сборка, генерация и проверка исходников", "Разработчик или CI",
               "Нет", "Makefile и сценарии CI", "Технический этап сборки", "Профиль Makefile"),
    "процесс": ("Запуск компонента, обработчика или служебной задачи", "Служебная идентичность компонента",
                "Нет", "Точка входа образа", "Внутренний запуск по манифесту", "Тесты модуля Go"),
}


def profile(path):
    if path in ("Makefile", "tools/code-quality/package.json", "services/staff/control-center/package.json"):
        return "сборка"
    if path.startswith("libs/go/sshcompose/cmd/"):
        return "поставка"
    if path.startswith("services/jobs/backup-controller/cmd/"):
        return "резерв"
    if path == "tools/install/deployment_profile.py":
        return "канал"
    if path == "tools/diagnostics/read-image-vulnerabilities.py":
        return "отчёт образа"
    if path == "services/jobs/session-archive/cmd/session-archive/main.go":
        return "архив сессии"
    if (path.startswith("services/jobs/role-image-builder/cmd/") or
            path.startswith("tools/diagnostics/watch-image-admission") or
            path == "deploy/k8s/base/image-supply-chain/image-admission.sh"):
        return "сборка образа"
    if path.startswith("deploy/k8s/base/") and path.endswith(".sh"):
        return "процесс"
    if path.endswith("/maintenance_backup_service.py"):
        return "исполнитель установки"
    if path.endswith(("/portable_backup.py", "/control-plane-pre-migration-backup.mjs")):
        return "копия базы"
    if path.endswith("/portable_availability.py"):
        return "готовность"
    if path == "install.sh":
        return "вход"
    if path.endswith(("/portable_desktop.py", "/portable_wizard.py")):
        return "мастер"
    if path.endswith("/portable-release.sh"):
        return "поставка"
    if "provider_catalog_" in path or "model-provider-registration-validate" in path:
        return "маршруты"
    if path.endswith(("/portable_policy.py", "/component-api-maintenance.mjs", "/component-api-traffic.mjs",
                      "/authority-rotation-transition.mjs", "/control-plane-policy-projection.mjs")):
        return "обслуживание"
    if path.endswith("/cmd/cli/main.go"):
        return "доверие" if "internal-rpc-authority" in path else "схема"
    if path.endswith("/main.go") and path.startswith("services/"):
        return "процесс"
    if "backup" in path or "/restore-" in path and "hot-go" not in path:
        return "резерв"
    if path == "tools/diagnostics/watch-session-archive.mjs":
        return "проверка архива"
    if path.startswith("tools/diagnostics/"):
        return "диагностика"
    if path.startswith(("tools/release/", "tools/deploy/", "tools/ssh-compose/")):
        return "выпуск"
    if path.startswith(("tools/install/", "infra/", "deploy/")):
        return "установка"
    if path.startswith("tools/dev/") or path == "dev.sh":
        return "стенд"
    return "сборка"


def python_modes(source):
    tree = ast.parse(source)
    for node in ast.walk(tree):
        if isinstance(node, ast.Call) and isinstance(node.func, ast.Attribute):
            if node.func.attr == "add_parser" and node.args and isinstance(node.args[0], ast.Constant):
                yield node.args[0].value
            for key in node.keywords:
                if key.arg == "choices":
                    yield from QUOTED.findall(ast.unparse(key.value))
        if isinstance(node, ast.For) and isinstance(node.target, ast.Name):
            if node.target.id in ("mode", "action", "command", "phase"):
                yield from QUOTED.findall(ast.unparse(node.iter))


DESKTOP_ACTIONS = {"tools/install/portable_desktop.py", "tools/install/provider_catalog_service.py",
                   "tools/install/portable_availability.py", "tools/install/portable_backup.py", "tools/install/maintenance_backup_service.py", "tools/install/portable_policy.py"}


def surface(path, source):
    if Path(path).name == "package.json":
        scripts = json.loads(source).get("scripts", {})
        return sorted(scripts), sorted(set(FLAGS.findall(" ".join(scripts.values()))))
    if Path(path).name == "Makefile":
        # Только явные цели верхнего уровня. Зависимости и команды рецепта
        # не образуют самостоятельный интерфейс.
        targets = set()
        for names in re.findall(r"^([a-zA-Z0-9_][a-zA-Z0-9_.-]*(?:[ \t]+[a-zA-Z0-9_][a-zA-Z0-9_.-]*)*)[ \t]*:(?!=)", source, re.M):
            targets.update(names.split())
        return sorted(targets), sorted(set(FLAGS.findall(source)))
    modes = set()
    flags = set(FLAGS.findall(source))
    if path.endswith(".py"):
        modes.update(python_modes(source))
    if path.endswith(".go"):
        modes.update(re.findall(r'(?m)^\s*(?:const\s+)?(?:\w+Command|command[A-Z]\w*)\s*(?:command\s*)?=\s*"(' + WORD + r')"', source))
        flags.update("-" + name for name in re.findall(r'\b(?:flag|flags|fs)\.\w+\("(' + WORD + r')"', source))
    for group in re.findall(r'(?:--mode |\bin |^\s*)(' + WORD + r'(?:\|' + WORD + r')+)(?=\)|\s|$)', source, re.M):
        modes.update(group.split("|"))
    if path.endswith((".mjs", ".js", ".cjs")):
        # В оснастке выпуска режим обычно сверяется со списком. На той же строке
        # часто находятся параметры сторонних команд и кодировки файлов.
        selector = r"\b(?:argv|args|command|action|mode|phase|arguments)(?:\[\d+\])?"
        for choices in re.findall(r"\[([^\[\]]+)\]\s*\.includes\(\s*" + selector + r"\s*\)", source):
            modes.update(QUOTED.findall(choices))
        selector = rf"""(?:{selector}|\boptions\[['"]--(?:mode|action|phase)['"]\])"""
        modes.update(re.findall(selector + r"""\s*(?:===?|!==?)\s*['"](""" + WORD + r""")['"]""", source))
        modes.update(re.findall(r"""\bcase\s+['"](""" + WORD + r""")['"]\s*:""", source))
    else:
        for line in source.splitlines():
            if path.endswith(".go") and "case " in line and "Command" not in line:
                continue
            if re.search(r'\bcase\s+["\']|(?:argv|Args|command|action|mode|phase|arguments)(?:\[\d+\])?\s*(?:===?|!==?)', line):
                modes.update(QUOTED.findall(line))
    if path in DESKTOP_ACTIONS:
        names = {"ACTIONS"}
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
    return sorted(modes), sorted(flags)


def inventory():
    tracked = subprocess.check_output(["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard"],
                                      cwd=ROOT, text=True).split("\0")
    for path in sorted(set(tracked)):
        file = ROOT / path
        if EXCLUDED.search(path) or not file.is_file() or file.is_symlink():
            continue
        if file.name in ("Makefile", "package.json"):
            source = file.read_text()
            if file.name == "package.json" and not json.loads(source).get("scripts"):
                continue
        elif path.endswith("/main.go"):
            source = "\n".join(f.read_text() for f in sorted(file.parent.glob("*.go"))
                               if not f.name.endswith("_test.go") and not f.is_symlink())
        elif file.suffix in (".sh", ".py", ".mjs", ".js", ".cjs"):
            source = file.read_text()
            if path not in DESKTOP_ACTIONS and file.suffix != ".sh" and not re.search(r"^#!|__main__|process\.argv|import\.meta\.main|require\.main", source):
                continue
        else:
            continue
        yield path, profile(path), *surface(path, source)


def report():
    lines = [
        "---", "id: OPS-CLI-2531", "title: Реестр консольных операций", "type: operations",
        "status: approved", "owner: developer", "version: 1.0.0", "updated: 2026-12-22", "---",
        "", "# Реестр консольных операций", "",
        "Исходная ревизия для сравнения — `c0a0d45b75f1e0c8e9223d7d7bda4964bb96f808`. Таблицы связаны по профилю. Нижняя таблица включает также вызываемые сценарии и флаги дочерних программ. "
        "Это индекс для проверки изменений, а не список допустимых аргументов. Точный синтаксис задаёт связанный исходник. "
        "Колонка проверки указывает способ проверки. Результаты фиксируются отдельно в [журнале](../acceptance/operations-2529.md).",
        "", "Для изменения запустите `python3 tools/dev/operation_inventory.py --write`, проверьте различия и уточните профили. "
        "Без аргументов проверка отклоняет расхождение. Исходники проверяются без запуска команд.",
        "", "| Профиль | Назначение | Права | Экран и действие | API или исполнитель | Покрытие | Проверка |",
        "| --- | --- | --- | --- | --- | --- | --- |",
    ]
    for key, fields in PROFILES.items():
        lines.append("| " + " | ".join((key, *fields)) + " |")
    lines.extend(["", "## Точки входа и обёртки", "", "| Исходник | Профиль | Режимы и варианты | Флаги |", "| --- | --- | --- | --- |"])
    for path, key, modes, flags in inventory():
        # Длинные перечни целей и скриптов разбиты на части для чтения с телефона.
        for offset in range(0, max(1, len(modes)), 20):
            options = ", ".join(flags) if not offset else ""
            names = ", ".join(modes[offset:offset + 20])
            lines.append(f"| [{path}](../../{path}) | {key} | {names or '—'} | {options or '—'} |")
    return "\n".join(lines)+"\n"


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--write", action="store_true")
    result = report()
    if parser.parse_args().write:
        REPORT.write_text(result)
    elif not REPORT.is_file() or REPORT.read_text() != result:
        raise SystemExit("CLI inventory drift: review tools/dev/operation_inventory.py --write")
