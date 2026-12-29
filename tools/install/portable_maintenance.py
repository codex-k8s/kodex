"""Настольное обслуживание Control Plane. Все решения о допустимости перехода принимает штатный исполнитель."""

import json
from pathlib import Path
import re
import uuid

import portable_wizard as wizard
from portable_operation import (Scope, reconcile, OperationPanel, Pending, Review, invoke, perform, prior, receipt,
                                unresolved_legacy, witness, workspace, INVALID)
from portable_release_steps import target, fingerprint, LIMIT

WORKFLOW = "workflow-file-provenance-backup"
TELEGRAM = ("telegram-notifications", "telegram-notifications-backup")
PERSONAL = ("personal-integrations", "personal-integrations-backup")
SENTRY = ("sentry-observability", "sentry-observability-backup")
BACKUP = (WORKFLOW, PERSONAL[1], TELEGRAM[1], SENTRY[1], "github-repository-scope-backup")
COMPONENT = (WORKFLOW, *PERSONAL, *TELEGRAM, *SENTRY, "github-repository-scope", "github-repository-scope-backup",
             "workspace-unbound-stop")
LEGACY = (
    "legacy", "mailbox-observation", "materialization-global", "default-runner-readiness",
    "artifact-retention-trigger", "runtime-profile-default", "prompt-service-v3", "provider-managed-renewal",
    "provider-financial-observations", "artifact-antivirus-admission", "project-purge-recovery",
    "project-purge-indexed-graph", "project-purge-audit-references", "project-purge-deferred-graph",
)
IMMUTABLE = (
    "workflow-file-provenance-backup", "personal-integrations", "personal-integrations-backup",
    "telegram-notifications", "telegram-notifications-backup", "sentry-observability",
    "sentry-observability-backup", "github-repository-scope", "github-repository-scope-backup",
    "workspace-unbound-stop", "workspace-archive-abi", "opencode-native-sessions", "workflow-workspace",
    "managed-workspace", "artifact-optional-antivirus", "integration-resource-policies",
    "integration-resource-policies-backup", "authority-proof-counter", "authority-proof-counter-backup",
    "jira-create-fields", "jira-create-fields-backup", "personal-credentials", "personal-credentials-backup",
    "platform-oidc-identity", "platform-oidc-identity-backup", "workflow-content-page",
    "workflow-content-page-backup", "workflow-pdlc", "workflow-pdlc-backup", "github-pr", "github-pr-backup",
    "github-autonomous", "github-autonomous-backup", "workspace-backup", "workspace-restore",
    "workspace-volume-ssh", "workflow-upstream-rework", "workflow-exception-context",
    "workflow-review-qa-evidence", "legacy-workflow-rework", "ssh-compose", "server-workflow",
    "project-purge-authority", "owner-gate-expiry", "outbox-index", "repository-bundle",
)
TOOLS = {
    "migration": ("Миграция Control Plane", "control-plane-migration"),
    "backup-stop": ("Приостановить резервное копирование", "backup-controller-maintenance-cli"),
    "backup-resume": ("Возобновить резервное копирование", "backup-controller-maintenance-cli"),
    "backup-unbound": ("Вернуть резерв без привязанной миграции", "backup-controller-maintenance-cli"),
    "api-close": ("Закрыть API до миграции истории файлов", "component-api-maintenance"),
    "api-cancel": ("Отменить закрытие API до изоляции", "component-api-maintenance"),
    "api-open": ("Открыть API после изоляции", "component-api-maintenance"),
    "mail": ("Обслуживание почты в Control Plane", "control-plane-mailbox-maintenance"),
    "worker": ("Приостановить получение почты", "mailbox-worker-pause"),
    "archive": ("Сверить архив и восстановление", "component-migration-archive"),
    "adoption": ("Сверить принятие миграции", "component-migration-adoption"),
    "continuity": ("Сверить непрерывность миграции", "component-migration-adoption"),
}
REPAIRS = {
    "artifact-socket-repair": "канал артефактов",
    "artifact-grant-repair": "права артефактов",
    "artifact-grant-catalog": "каталог прав артефактов",
    "observability-repair": "наблюдаемость Telegram",
    "egress-revision-repair": "ревизия исходящих соединений Telegram",
}
MODES = {"plan": "Собрать план", "apply": "Применить", "status": "Сверить результат", "inspect": "Проверить состояние",
         "stop": "Остановить потребителей", "resume": "Возобновить работу", "abort": "Прервать переход",
         "check": "Запустить проверку БД", "retry": "Запросить новую попытку",
         "handoff": "Передать управление", "activate": "Активировать", "start-readers": "Запустить читателей",
         "cancel-stop": "Отменить остановку до начала миграции", "replace": "Заменить версию", "pause": "Приостановить"}
for name, title in REPAIRS.items():
    MODES["plan-" + name] = "Подготовить исправление · " + title
    MODES["apply-" + name] = "Применить исправление · " + title
ACTIONS = {"review": "Проверить шаг", "apply": "Выполнить шаг…", "receipt": "Журнал шага"}
HISTORY = ("archive", "adoption", "continuity")
PAIR_TITLES = {
    "backup-maintenance": "Остановка резерва", "stopped": "Остановка резерва", "api-open": "Открытие API",
    "api-close": "Закрытие API", "closed": "Закрытие API", "isolation": "Изоляция API",
    "api-isolation": "Изоляция API", "publication": "Публикация", "predecessor": "Предыдущая попытка",
    "migration": "Миграция", "restore": "Восстановление", "authority": "Ротация",
    "authority-status": "Состояние ротации", "cp-projection": "Проекция Control Plane",
    "api-restore": "Возврат API", "api-restoration-open": "Повторное открытие API",
}
FILES = {
    "target": "Описание цели", "plan": "План шага", "evidence": "Журнал шага", "base-render": "Базовый манифест",
    "component-publication": "Публикация компонента", "portable-target": "Переносимая цель",
    "personal-prerequisites": "Подготовка личных подключений", "dossier": "Досье миграции",
    "personal-artifact-grant-inputs": "Исходные права артефактов",
    "artifact-grant-catalog-inputs": "Исходный каталог прав",
    "telegram-port-repair-plan": "Исправление порта Telegram",
    "telegram-egress-revision-candidate": "Кандидат исходящего доступа Telegram",
    "telegram-observability-repair-plan": "Исправление наблюдаемости Telegram",
    "telegram-egress-revision-repair-plan": "Исправление исходящего доступа Telegram",
}
for key, label in PAIR_TITLES.items():
    FILES[key + "-plan"] = label + " · план"
    FILES[key + "-evidence"] = label + " · журнал"
INTRO = ("Выберите шаг. Звёздочкой помечены обязательные файлы 0600. "
         "Для нового журнала оставьте поле пустым. Для продолжения укажите исходный журнал.")
PENDING = {"RUNNING", "DRAINING", "CONVERGING", "ABORT_PENDING", "READERS_STARTED_PENDING_RETIRE",
           "READERS_STARTED_PENDING_READINESS", "PENDING_AUTHORITY", "STAGED_PENDING_AUTHORITY"}
OBSERVED = {"UNCHANGED", "OBSERVED", "BEFORE", "CREATE_NOT_ATTEMPTED", "STOPPED_NOT_CREATED",
            "RESERVATION_NOT_APPLIED", "RESERVED_NOT_CREATED"}
SUCCESS = {"STOPPED", "RESUMED", "OPEN", "CLOSED", "PASS", "ABORTED_NOT_APPLIED", "ACKNOWLEDGED",
           "ARTIFACT_SOCKET_REPAIRED", "ARTIFACT_GRANT_REPAIRED", "ARTIFACT_GRANT_CATALOG_APPLIED",
           "UNBOUND_NOT_STARTED", "STAGED"}
TELEGRAM_FLAGS = ("telegram-port-repair-plan", "telegram-observability-repair-plan", "telegram-egress-revision-repair-plan")
READERS = ("authority", "authority-status", "api-open")
BACKUP_READERS = (*READERS, "cp-projection", "api-restore")


def profiles(tool):
    if tool == "migration":
        return (*IMMUTABLE, *LEGACY)
    if tool in ("backup-unbound", "api-close", "api-cancel"):
        return (WORKFLOW,)
    if tool.startswith("backup-"):
        return BACKUP
    return ("—",)


def modes(tool, profile):
    wizard.require(tool in TOOLS and profile in profiles(tool), INVALID)
    if tool in HISTORY:
        return ["inspect"]
    if tool == "worker":
        return ["plan", "pause", "resume"]
    if tool == "mail":
        return ["plan", "stop", "replace", "resume", "inspect"]
    if tool != "migration":
        result = ["plan", "apply", "status"]
        if profile == WORKFLOW and tool == "backup-stop":
            result.append("cancel-stop")
        return result
    result = ["plan", "apply", "inspect"]
    if profile in IMMUTABLE:
        result += ["stop", "check", "resume"]
    if profile == WORKFLOW:
        result.append("abort")
    if profile in COMPONENT:
        result.append("handoff")
    if profile in PERSONAL:
        result += ["retry", "start-readers"]
    if profile in TELEGRAM:
        result += ["start-readers", "activate"]
    for key in REPAIRS:
        if profile in TELEGRAM and key.startswith(("observability", "egress")) or (
                profile in PERSONAL and key.startswith("artifact") and
                (key != "artifact-grant-catalog" or profile == PERSONAL[1])):
            result += ["plan-" + key, "apply-" + key]
    return result


def pairs(*groups):
    return [group + suffix for group in groups for suffix in ("-plan", "-evidence")]


def slots(tool, profile, mode):
    """Формирует только предусмотренные исполнителем обязательные и дополнительные вложения."""
    wizard.require(mode in modes(tool, profile), INVALID)
    if tool in HISTORY:
        return (pairs("migration", "restore") if tool == "archive" else ["dossier"]), []
    required = [] if mode == "plan" else ["plan"]
    optional = [] if mode == "plan" or tool == "worker" else ["evidence"]
    if mode == "plan" and tool.startswith(("backup-", "api-")):
        required.append("target")
    if tool in ("backup-resume", "backup-unbound") and mode == "plan":
        required += pairs("stopped")
        if tool == "backup-resume":
            required += pairs("migration")
            if profile in TELEGRAM:
                optional += [*pairs(*BACKUP_READERS), *TELEGRAM_FLAGS]
            if profile in PERSONAL:
                optional += pairs("api-open")
    if tool in ("api-open", "api-cancel"):
        required += pairs("closed")
        if tool == "api-open":
            required += pairs("isolation")
    if tool == "mail" and mode == "resume":
        required.append("migration-plan")
    if tool != "migration":
        return required, optional
    if mode == "plan":
        if profile in IMMUTABLE:
            optional += pairs("predecessor")
            required += ["base-render"]
            if profile in COMPONENT:
                required += ["component-publication", "portable-target"]
            else:
                required += pairs("publication")
        else:
            optional += ["base-render"]
        if profile in BACKUP:
            required += pairs("backup-maintenance")
        if profile in PERSONAL or profile == WORKFLOW:
            required += pairs("api-isolation")
        if profile in SENTRY:
            optional += pairs("api-isolation")
        if profile in PERSONAL:
            required += ["personal-prerequisites", *pairs("api-close")]
    if mode == "inspect" and profile in (*PERSONAL, *SENTRY, WORKFLOW):
        optional += pairs("api-restoration-open")
    if profile in PERSONAL:
        if mode in ("start-readers", "resume") or "-artifact-" in mode and "catalog" not in mode:
            required += pairs(*READERS)
        elif mode == "inspect" or "catalog" in mode:
            optional += pairs(*READERS)
        if "artifact-grant-repair" in mode:
            required.append("personal-artifact-grant-inputs")
        if "artifact-grant-catalog" in mode:
            optional.append("artifact-grant-catalog-inputs")
    if profile in TELEGRAM and (mode in ("inspect", "resume", "handoff", "activate", "start-readers") or
                                mode.endswith("-repair")):
        if mode not in ("inspect", "resume", "handoff"):
            required += pairs(*READERS, "cp-projection")
        elif mode != "handoff":
            optional += pairs(*READERS, "cp-projection")
        if mode != "handoff":
            optional += pairs("api-restore")
        optional.append(TELEGRAM_FLAGS[0])
        if mode != "handoff":
            for key, repair in zip(TELEGRAM_FLAGS[1:], ("observability-repair", "egress-revision-repair")):
                if mode == "apply-" + repair:
                    required.append(key)
                elif mode != "plan-" + repair:
                    optional.append(key)
        if mode == "plan-egress-revision-repair":
            required.append("telegram-egress-revision-candidate")
    return required, optional


def parse(fields):
    tool = next(key for key, row in TOOLS.items() if row[0] == fields["tool"])
    mode = next(key for key, label in MODES.items() if label == fields["mode"])
    return tool, fields["profile"], mode


def documents(fields):
    tool, profile, mode = parse(fields)
    required, optional = slots(tool, profile, mode)
    files, pins = {}, {}
    for key in required + optional:
        value = fields.get(key, "")
        if key in optional and not value:
            continue
        path = wizard.path_of(value)
        wizard.require(path.resolve() == path, INVALID)
        files[key] = value
        pins[key] = wizard.checksum(wizard.read_file(path, LIMIT, private=True))
    for group in PAIR_TITLES:
        if group + "-evidence" in required + optional:
            wizard.require((group + "-plan" in files) == (group + "-evidence" in files), INVALID)
    wizard.require(len(set(files.values())) == len(files), INVALID)
    if mode == "plan" and tool in ("mail", "migration"):
        source = wizard.path_of(fields["source"])
        wizard.require(source.resolve() == source and source.is_dir() and re.fullmatch("[0-9a-f]{40}", fields["revision"]),
                       INVALID)
        files.update(source=str(source), revision=fields["revision"])
    if tool == "migration" and mode == "inspect" and profile in PERSONAL and fields.get("read-only") == "Только чтение":
        files["evidence-read-only"] = "true"
    if fields.get("executor") and ("telegram-port-repair-plan" in files or
            tool == "migration" and mode == "inspect" and profile == "repository-bundle"):
        wizard.require(re.fullmatch("[a-f0-9]{40}", fields["executor"]), INVALID)
        name = "revalidate-postcondition-revision" if profile == "repository-bundle" else "telegram-port-repair-executor-sha"
        files[name] = fields["executor"]
    return files, pins


def plan_record(tool, profile, files, digest, uid):
    data = wizard.read_file(Path(files["plan"]), LIMIT, private=True)
    wizard.require(wizard.checksum(data) == digest, INVALID)
    plan = json.loads(data, object_pairs_hook=wizard.unique_fields)
    wizard.require(isinstance(plan, dict) and plan.get("clusterUID", uid) == uid, INVALID)
    if tool == "migration":
        wizard.require(plan["kind"] == "CONTROL_PLANE_MIGRATION" and plan.get("profile", "legacy") == profile, INVALID)
    elif tool.startswith("api-"):
        wizard.require(plan["action"] == tool.removeprefix("api-"), INVALID)
    elif tool.startswith("backup-"):
        wizard.require(plan["migrationProfile"] == profile and plan["action"] ==
                       ("stop" if tool == "backup-stop" else "resume") and
                       bool(plan.get("resumeUnbound")) == (tool == "backup-unbound"), INVALID)
    elif tool == "mail":
        wizard.require(plan["kind"] == "CP_MAILBOX_MAINTENANCE", INVALID)
    return plan


def arguments(tool, profile, mode, context, kube, files, pins, output, plan, commit, repair):
    required, optional = slots(tool, profile, mode)
    flags = set(required + optional)
    if mode == "plan" and tool in ("mail", "migration"):
        flags.update(("source", "revision"))
    if mode == "inspect" and profile in PERSONAL:
        flags.add("evidence-read-only")
    if mode == "inspect" and profile == "repository-bundle":
        flags.add("revalidate-postcondition-revision")
    if "telegram-port-repair-plan" in files:
        flags.add("telegram-port-repair-executor-sha")
    wizard.require(set(required) <= set(files) <= flags, INVALID)
    argv = ["node", str(wizard.ROOT / "tools/release" / (TOOLS[tool][1] + ".mjs"))]
    if tool in HISTORY:
        if tool == "continuity":
            argv += ["--continuity"]
        argv += [context, kube]
        for key in required:
            argv += [files[key], pins[key]]
        return argv
    argv += [mode, "--context", context]
    opts = files.copy()
    opts.setdefault("plan", str(output))
    if tool != "worker" and (mode != "plan" or tool.startswith("backup-")):
        opts.setdefault("evidence", opts["plan"] + ".jsonl")
    if tool not in ("mail", "worker"):
        opts["kubeconfig"] = kube
    if tool.startswith(("api-", "backup-")):
        if mode == "plan":
            opts["action"] = "resume" if tool == "backup-unbound" else tool.split("-")[1]
            if tool.startswith("backup-"):
                opts["migration-profile"] = profile
            if tool == "backup-unbound":
                opts["unbound-workflow-file-provenance"] = "true"
            if tool == "api-close":
                opts["workflow-file-provenance"] = "true"
            if "stopped-plan" in opts:
                previous = json.loads(wizard.read_file(Path(opts["stopped-plan"]), LIMIT, private=True))
                if previous["sourceSHA"] != commit:
                    wizard.require(re.fullmatch("[0-9a-f]{40}", previous["sourceSHA"]), INVALID)
                    opts["stopped-source-sha"] = previous["sourceSHA"]
        elif mode in ("apply", "cancel-stop"):
            opts["approved-plan-sha"] = fingerprint(plan)
    if tool == "mail" and mode in ("stop", "replace", "resume"):
        opts["confirm"] = "APPLY-STAGING-CP-MAILBOX-MAINTENANCE"
    if tool == "migration":
        opts["profile"] = profile
        if mode != "inspect" and not mode.startswith("plan"):
            opts["confirm"] = "APPLY-STAGING-CP-MIGRATION"
        if "api-restoration-open-plan" in opts:
            opts["api-restoration-source-sha"] = plan["source"]["revision"]
        if mode.startswith("plan-") and mode.endswith("-repair") and profile in TELEGRAM:
            opts["telegram-" + mode[5:] + "-plan"] = str(output)
        if profile in PERSONAL and ("-artifact-" in mode and ("catalog" not in mode or
                "artifact-grant-catalog-inputs" in opts) or mode in ("inspect", "resume", "handoff", "start-readers")
                and commit != plan["source"]["revision"]):
            opts["personal-executor-sha"] = commit
        if mode.startswith("apply-artifact-"):
            wizard.require(wizard.HEX.fullmatch(repair), INVALID)
            key = "artifact-grant-catalog-plan-sha" if "catalog" in mode else "personal-" + mode[6:] + "-sha"
            opts[key] = repair
    for key, value in opts.items():
        wizard.require(value and not value.startswith("-"), INVALID)
        argv.extend(("--" + key, value))
    return argv


def result(tool, profile, mode, raw, output, identity, plan):
    if tool == "worker":
        if mode == "plan":
            wizard.require(raw.strip() == b"Mailbox worker pause plan ready", INVALID)
            value = {}
        else:
            replicas = 0 if mode == "pause" else 2
            wizard.require(raw.decode().strip() == f"Mailbox worker {mode} verified: replicas={replicas}", INVALID)
            return f"Проверка рабочих Pod прошла. Реплик · {replicas}."
    else:
        value = json.loads(raw, object_pairs_hook=wizard.unique_fields)
    if tool in HISTORY:
        schemas = {"archive": "archive-readback/v1", "adoption": "adoption-readback/v2",
                   "continuity": "continuity-readback/v1"}
        wizard.require(value["schema"] == "kodex.component-migration-" + schemas[tool] and
                       value["clusterUID"] == identity[1] and wizard.HEX.fullmatch(value["schemaCatalogSHA256"]), INVALID)
        wizard.write_json(output, value)
        return "Архив и состояние схемы сверены. Отчёт · " + output.name
    if mode == "plan":
        digest = wizard.checksum(wizard.read_file(output, LIMIT, private=True))
        generated = plan_record(tool, profile, {"plan": str(output)}, digest, identity[1])
        sha = fingerprint(generated)
        wizard.require(tool == "worker" or (value["status"] in ("PLANNED", "PLAN_ONLY") and value["planSHA256"] == sha),
                       INVALID)
        return f"План сохранён · {output.name}\nSHA-256 · {sha}"
    if mode.startswith("plan-"):
        digest = value.get("repairSHA256", value.get("planSHA256"))
        wizard.require(value.get("status") == "PLAN_ONLY" and wizard.HEX.fullmatch(digest), INVALID)
        if profile in TELEGRAM:
            proposal = json.loads(wizard.read_file(output, LIMIT, private=True), object_pairs_hook=wizard.unique_fields)
            wizard.require(fingerprint(proposal) == digest, INVALID)
            return f"Исправление подготовлено · {output.name}\nSHA-256 · {digest}"
        return "SHA-256 исправления · " + digest
    if tool.startswith(("backup-", "api-")):
        if mode == "cancel-stop":
            wizard.require(value["state"] == "BEFORE" and value["boundaryClosed"] is True and
                           value["outcome"] == "UNBOUND_NOT_STARTED", INVALID)
            status = value["outcome"]
        else:
            wizard.require(value["type"] == "OBSERVED" and value["maintenanceID"] == plan["maintenanceID"] and
                           value["deploymentUID"] == plan["deploymentUID"], INVALID)
            status = value["state"]
    else:
        status = value["status"]
    detail = "Состояние шага · " + status if isinstance(status, str) else ""
    if status in PENDING:
        return Pending(detail + ". Дождитесь завершения и сверьте состояние с исходным журналом.")
    if mode in ("status", "inspect") and status in OBSERVED:
        return detail + ". Завершение перехода пока не подтверждено."
    wizard.require(status in SUCCESS, INVALID)
    return detail + ". Перед следующим шагом сверьте состояние служб."


def observations(tool, value, plan):
    """Одно наблюдение не завершает соседнюю фазу. Проверка соединения не доказывает применение DDL."""
    if tool.startswith(("backup-", "api-")):
        state = value["state"]
        expected = {"backup-stop": "STOPPED", "backup-resume": "RESUMED", "backup-unbound": "RESUMED",
                    "api-close": "CLOSED", "api-open": "OPEN", "api-cancel": "OPEN"}
        if state == expected[tool]:
            yield "apply", "VERIFIED"
        elif state == "BEFORE" and value.get("resourceVersion") and value["resourceVersion"] == plan.get("beforeResourceVersion"):
            yield "apply", "NOT_APPLIED"
        return
    if tool == "mail":
        stage = value.get("stage")
        if stage == "stopped" and value.get("podsGone") is True:
            yield "stop", "VERIFIED"
        elif stage == "replaced" and value.get("podsGone") is True:
            yield "replace", "VERIFIED"
        elif stage == "resumed" and value.get("availableReplicas") == plan["specs"]["resumed"]["replicas"]:
            yield "resume", "VERIFIED"
        elif stage == "before" and value.get("resourceVersion") and value["resourceVersion"] == plan["beforeResourceVersion"]:
            yield "stop", "NOT_APPLIED"
        return
    if tool != "migration":
        return
    status = value["status"]
    if status == "PASS":
        if value.get("operation") == "check":
            yield "check", "VERIFIED"
        elif value.get("attempt") == 2:
            yield "retry", "VERIFIED"
        elif value.get("operation", "up") == "up":
            yield "apply", "VERIFIED"
    elif status in ("RESERVATION_NOT_APPLIED", "STOPPED_NOT_CREATED", "CREATE_NOT_ATTEMPTED"):
        yield "apply", "NOT_APPLIED"
    if value.get("cpStage") == "STOPPED" and value.get("podsGone") is True:
        yield "stop", "VERIFIED"
    if value.get("cpStage") == "RESUMED" and value.get("cpReady") is True:
        yield "resume", "VERIFIED"


CATALOG_APPLY = "apply-artifact-grant-catalog"


def catalog_attempt(folder, group, journal):
    # Не переносим разрешение между разными журналами или старыми попытками
    # без привязки к исходному плану и области.
    wizard.require(not unresolved_legacy(folder, group), INVALID)
    attempt = prior(folder, group)
    if attempt and attempt["state"] == "STARTED":
        wizard.require(attempt["action"] == CATALOG_APPLY and attempt["evidence"] == witness(journal), INVALID)
        return attempt


def changes_state(mode):
    return mode not in ("plan", "inspect", "status") and not mode.startswith("plan-")


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS, INVALID)
    tool, profile, mode = parse(fields)
    folder = workspace(fields["directory"])
    group = "maintenance-" + tool + "-" + mode
    if mode != "plan" and tool not in HISTORY:
        group += "-" + wizard.checksum(wizard.read_file(wizard.path_of(fields["plan"]), LIMIT, private=True))
    files, pins = documents(fields)
    with target(fields) as (pinned, identity):
        context = pinned["context"]
        kube = wizard.path_of(fields["kubeconfig"])
        wizard.require(kube.resolve() == kube, INVALID)
        plan = plan_record(tool, profile, files, pins["plan"], identity[1]) if "plan" in files else None
        def scope(operation):
            name = "maintenance-" + tool + "-" + operation
            return Scope(name, identity[1], fingerprint(plan), name + "-" + pins["plan"])

        if action == "receipt":
            return receipt(folder, scope(mode) if plan else group, MODES)
        journal = None
        name = approved.binding[-1] if approved else group + "-" + uuid.uuid4().hex + ".json"
        wizard.require(re.fullmatch(group + "-[0-9a-f]{32}\\.json", name), INVALID)
        output = folder / name
        command = arguments(tool, profile, mode, context, str(kube), files, pins, output, plan, identity[2],
                            fields.get("repair", ""))
        summary = [fields["tool"] + " · " + fields["mode"], f"{context} · {identity[1]}", "Исполнитель · " + identity[2]]
        if profile != "—":
            summary.append("Профиль · " + profile)
        if files.get("revision"):
            summary.append("Ревизия · " + files["revision"])
        for key in ("telegram-port-repair-executor-sha", "revalidate-postcondition-revision"):
            if key in files:
                summary.append("Коммит повторной проверки · " + files[key])
        if plan:
            summary.append("SHA-256 плана · " + fingerprint(plan))
            if tool == "migration":
                version = str(plan["migrationVersion"])
                wizard.require(re.fullmatch("[0-9]{14}", version), INVALID)
                summary.append("Версия схемы · " + version)
            if tool.startswith(("backup-", "api-")):
                wizard.require(wizard.UID.fullmatch(plan["deploymentUID"]), INVALID)
                summary.append("Deployment · " + plan["deploymentUID"])
        if mode.startswith("apply-artifact-"):
            summary.append("SHA-256 исправления · " + fields["repair"])
        if mode == "plan" or tool in HISTORY or mode.startswith("plan-") and profile in TELEGRAM:
            summary.append("Файл · " + output.name)
        if "--evidence" in command:
            journal = Path(command[command.index("--evidence") + 1])
            wizard.require(not journal.is_symlink() and journal.resolve() == journal and journal != output, INVALID)
            if journal.exists() and "evidence" not in pins:
                pins["implicit"] = wizard.checksum(wizard.read_file(journal, LIMIT, private=True))
            summary.append("Журнал · " + journal.name)
        change = changes_state(mode)
        recovery = catalog_attempt(folder, scope(mode), journal) if mode == CATALOG_APPLY else None
        if recovery:
            digest = pins.get("evidence", pins.get("implicit"))
            wizard.require(digest, INVALID)
            command.extend(("--artifact-grant-catalog-recovery-sha", digest))
            summary.append("Сверка прежней попытки · " + recovery["attempt"])
            summary.append("Будет проверено существующее задание и дополнен журнал. Новое задание не создаётся.")
        elif change:
            summary.append("Подтвердите окно работ. Шаг может прервать обслуживание или изменить схему.")
        review = Review(mode, "\n".join(summary), (identity, command, pins, folder.stat().st_ino, name))
        if action == "review":
            return review

        def validate():
            wizard.require(wizard.namespace_uid(pinned, "kube-system") == identity[1], INVALID)
            latest, current = documents(fields)
            if "--evidence" in command and "evidence" not in current and journal.exists():
                current["implicit"] = wizard.checksum(wizard.read_file(journal, LIMIT, private=True))
            wizard.require(files == latest and pins == current, INVALID)
            verify_config()

        def verify_config():
            # У профилей миграции, архива и остановки путь kubeconfig закреплён в самом плане и его доказательствах.
            raw = wizard.read_file(kube, wizard.KUBECONFIG_SIZE_LIMIT, private=True)
            wizard.require(wizard.checksum(raw) == identity[0]["kubeconfigSHA256"], INVALID)

        def run():
            raw = invoke(command, 1800, keep=4 << 20, kubeconfig=pinned["kubeconfig"],
                         connection_binding=identity[0] if tool not in ("mail", "worker") else None)
            verify_config()
            message = result(tool, profile, mode, raw, output, identity, plan)
            if mode == CATALOG_APPLY:
                value = json.loads(raw, object_pairs_hook=wizard.unique_fields)
                wizard.require(value["status"] == "ARTIFACT_GRANT_CATALOG_APPLIED" and
                               value["migrationPlanSHA256"] == fingerprint(plan) and
                               value["planSHA256"] == fields["repair"] and wizard.UID.fullmatch(value["jobUID"]) and
                               value["schemaVersion"] == 20261121000100, INVALID)
                if recovery:
                    wizard.require(reconcile(folder, scope(mode), mode, "VERIFIED", value, evidence=journal), INVALID)
                message += f"\nВерсия схемы · {value['schemaVersion']}\nUID задания · {value['jobUID']}"
            if plan and mode in ("status", "inspect"):
                value = json.loads(raw, object_pairs_hook=wizard.unique_fields)
                wizard.require(plan_record(tool, profile, files, pins["plan"], identity[1]) == plan, INVALID)
                for previous, state in observations(tool, value, plan):
                    if reconcile(folder, scope(previous), previous, state, value, evidence=journal):
                        note = "Завершение подтверждено." if state == "VERIFIED" else "Действие не выполнялось."
                        message = f"{message}\n{MODES[previous]} · {note}"
            return message

        if recovery:
            wizard.require(review == approved, INVALID)
            with wizard.lock_directory(folder):
                wizard.require(catalog_attempt(folder, scope(mode), journal) == recovery, INVALID)
                validate()
                return run()
        if change:
            return perform(folder, scope(mode), review, approved, run, evidence=journal, validate=validate)
        wizard.require(review == approved, INVALID)
        with wizard.lock_directory(folder):
            validate()
            return run()


class DocumentPanel(OperationPanel):
    """Показывает назначение каждого вложения и передаёт только документы выбранной фазы."""

    def document_list(self):
        from tkinter import ttk
        container = ttk.Frame(self.page)
        container.grid(row=self.page.grid_size()[1], column=0, columnspan=3, sticky="ew", pady=6)
        container.columnconfigure(0, weight=1)
        self.table = ttk.Treeview(container, columns=("role", "file"), show="headings", height=6, selectmode="browse")
        self.table.column("role", width=340)
        self.table.column("file", width=270)
        self.table.heading("role", text="Документ")
        self.table.heading("file", text="Выбранный файл")
        self.table.grid(row=0, column=0, sticky="ew")
        scroll = ttk.Scrollbar(container, orient="vertical", command=self.table.yview)
        scroll.grid(row=0, column=1, sticky="ns")
        self.table.configure(yscrollcommand=scroll.set)
        self.table.bind("<Double-1>", lambda _: self.choose())
        buttons = ttk.Frame(container)
        buttons.grid(row=1, column=0, sticky="w")
        for title, clear in (("Выбрать файл…", False), ("Убрать файл", True)):
            button = ttk.Button(buttons, text=title, command=lambda remove=clear: self.choose(remove))
            button.pack(side="left", pady=4)
            self.controls.append(button)
        self.documents = {}

    def choose(self, clear=False):
        from tkinter import filedialog
        if self.pending or not self.table.selection():
            return
        key = self.table.selection()[0]
        if clear:
            self.documents.pop(key, None)
        else:
            path = filedialog.askopenfilename(parent=self.window, title=self.table.set(key, "role"))
            if not path:
                return
            self.documents[key] = path
        self.invalidate()
        self.table.selection_set(key)
        self.table.see(key)

    def fields(self):
        return super().fields() | self.documents

    def show_documents(self, required, optional, titles):
        self.table.delete(*self.table.get_children())
        self.documents = {key: value for key, value in self.documents.items() if key in required + optional}
        for key in required + optional:
            label = titles[key] + (" *" if key in required else "")
            name = Path(self.documents[key]).name if key in self.documents else "—"
            self.table.insert("", "end", iid=key, values=(label, name))
        if required or optional:
            self.table.selection_set((required + optional)[0])


class MaintenancePanel(DocumentPanel):
    def __init__(self, parent, context, kubeconfig):
        super().__init__(parent, "Миграции и остановка служб", INTRO)
        self.field("tool", "Операция", options=[row[0] for row in TOOLS.values()])
        self.profiles = self.field("profile", "Профиль", options=profiles("migration"))
        self.modes = self.field("mode", "Шаг", options=list(MODES.values()))
        self.field("directory", "Личный каталог (0700)", path="directory", readonly=True)
        self.field("context", "Контекст", initial=context)
        self.field("kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        start = self.page.grid_size()[1]
        self.field("source", "Каталог исходников", path="directory", readonly=True)
        self.field("revision", "Коммит исходников")
        self.field("repair", "SHA-256 исправления")
        self.field("executor", "Коммит повторной проверки (если нужен)")
        self.field("read-only", "Журнал", options=("Записать наблюдение", "Только чтение"))
        self.rows = {widget: widget.grid_info()["row"] - start for widget in self.page.winfo_children()
                     if widget.grid_info()["row"] >= start}
        self.document_list()
        self.bind(ACTIONS, execute, INTRO)

    def apply_failure(self, fields):
        _, _, mode = parse(fields)
        if mode == CATALOG_APPLY:
            return (super().apply_failure(fields) + " Снова выберите тот же шаг, журнал и SHA-256 исправления, "
                    "чтобы сверить существующее задание.")
        if changes_state(mode):
            return super().apply_failure(fields)
        if mode in ("status", "inspect"):
            return ("Результат не подтверждён. Проверьте доступ и повторите сверку с теми же документами. "
                    "Не повторяйте исходное изменение.")
        return ("План не подтверждён. Проверьте доступ, параметры и файлы в личном каталоге. "
                "Затем заново проверьте шаг.")

    def invalidate(self, *_):
        tool, profile, mode = parse(self.fields())
        self.profiles.configure(values=profiles(tool))
        if profile not in profiles(tool):
            self.profiles.current(0)
            profile = profiles(tool)[0]
        options = modes(tool, profile)
        self.modes.configure(values=[MODES[key] for key in options])
        if mode not in options:
            self.modes.current(0)
            mode = options[0]
        for widget, row in self.rows.items():
            visible = (row < 2 and mode == "plan" and tool in ("mail", "migration") or
                       row == 2 and mode.startswith("apply-artifact-") or
                       row == 3 and (mode == "inspect" and profile == "repository-bundle" or
                                     "telegram-port-repair-plan" in self.documents) or
                       row == 4 and mode == "inspect" and profile in PERSONAL)
            if visible:
                widget.grid()
            else:
                widget.grid_remove()
        self.show_documents(*slots(tool, profile, mode), FILES)
        super().invalidate()
