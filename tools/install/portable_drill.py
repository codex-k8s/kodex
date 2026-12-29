"""Адресная проба резервного копирования с журналами штатных операторов локального стенда."""

from contextlib import nullcontext
import json
from pathlib import Path
import re
import sys
import tempfile
import uuid

import portable_wizard as wizard
from portable_operation import Scope, reconcile, INVALID, Pending, Review, invoke, perform, receipt, workspace
from portable_maintenance import DocumentPanel
from portable_release_steps import target, fingerprint, LIMIT

CONTEXT = "k3d-kodex"
NAMESPACE_UID = "3aaa56c8-6cc1-4709-b16a-f3d9c5d28b7d"
INTRO = ("Стенд k3d-kodex. Подготовка сохраняет файлы без применения. Для изменения нужен проверенный план "
         "или квитанция. Выберите строку со звёздочкой и укажите документ 0600.")
ACTIONS = {"review": "Показать шаг", "apply": "Выполнить…", "receipt": "Журнал шага"}
STEPS = {
    "render-pull": "Подготовить пробу загрузки образа",
    "render-backup": "Подготовить задание резервного копирования",
    "render-readback": "Подготовить задание проверки репозитория",
    "render-restore": "Подготовить цели пробного восстановления",
    "render-approval": "Подготовить документ допуска к пробе",
    "custody-plan": "Запланировать выдачу доступа к данным",
    "custody-apply": "Создать материал доступа по плану",
    "custody-readback": "Сверить созданный материал доступа",
    "restore-inputs": "Создать входные данные восстановления",
    "restore-inputs-readback": "Сверить входные данные восстановления",
    "capture": "Записать принадлежность временного объекта",
    "cleanup-resource": "Удалить временный объект по квитанции",
    "readback-absence": "Проверить отсутствие временного объекта",
    "reader-plan": "Запланировать ремонт доступа читателя",
    "reader-apply": "Запустить одноразовый ремонт доступа",
    "reader-readback": "Проверить вход читателя после ремонта",
    "static-plan": "S3 · подготовить план переключения",
    "static-return-patch": "S3 · подготовить возврат конфигурации",
    "static-broken-pod-delete": "S3 · подготовить замену неисправного Pod",
    "static-apply": "S3 · переключить учётную запись",
    "static-readback": "S3 · сверить состояние операции",
    "static-return": "S3 · вернуть исходное состояние",
    "static-recover-pod": "S3 · заменить неисправный Pod",
}
OFFLINE_STATIC = ("static-plan", "static-return-patch", "static-broken-pod-delete")
MUTATIONS = {"custody-apply", "restore-inputs", "cleanup-resource", "reader-apply",
             "static-apply", "static-return", "static-recover-pod"}
NO_OUTPUT = {"cleanup-resource", "readback-absence", "reader-readback"}
DOCUMENTS = {"plan": "План", "approval": "Разрешение владельца", "snapshot": "Снимок конфигурации",
             "current-sts": "Текущий StatefulSet", "pod": "Неисправный Pod", "receipt": "Квитанция",
             "render": "Цели восстановления", "intent": "Запись о намерении", "manifest": "Манифест объекта",
             "static-identity-receipt": "Квитанция переключения S3"}
DIGEST = "[a-f0-9]{64}"
UID = "[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}"
LOCATOR = "[a-zA-Z0-9][a-zA-Z0-9:-]{0,127}"
PARAMS = {
    "run": ("Номер пробы", "[a-z][a-z0-9-]{0,31}"),
    "role": ("Получатель доступа", ("backup", "repository")),
    "object-storage-secret": ("Имя исходного Secret", "[a-z][a-z0-9-]{0,62}"),
    "image": ("Образ по дайджесту", r"registry\.local\.kodex/kodex/backup-controller@sha256:" + DIGEST),
    "prefix": ("Префикс репозитория", "[a-z][a-z0-9-]{0,50}"),
    "operation": ("Проверка", ("list-verified", "verify", "inspect-backup", "inspect-verification", "inspect-restore-drill")),
    "backup-id": ("ID копии", "[0-9]{8}T[0-9]{6}Z-[a-f0-9]{16}"),
    "restore-id": ("ID пробы", LOCATOR), "approval-id": ("ID допуска", LOCATOR),
    "target-sha": ("Отпечаток целей", "sha256:" + DIGEST),
    "expires-at": ("Окончание допуска (UTC)", r"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ"),
    "namespace-uid": ("UID области восстановления", UID), "expected-uid": ("Ожидаемый UID", UID),
    "owner-nonce": ("Публичная метка владельца", "[a-f0-9]{32}"),
    "approved-plan-sha": ("Утверждённый SHA-256 плана", DIGEST),
    "expect-plan-sha256": ("Проверенный SHA-256 плана", DIGEST),
}
ARGUMENTS = {
    "render-pull": "run image", "render-backup": "run image prefix", "render-restore": "run image prefix",
    "render-readback": "run image prefix operation", "render-approval": "run backup-id target-sha expires-at",
    "custody-plan": "run role object-storage-secret", "custody-apply": "plan approved-plan-sha",
    "custody-readback": "plan approved-plan-sha expected-uid",
    "restore-inputs": "plan approved-plan-sha render namespace-uid",
    "restore-inputs-readback": "intent expected-uid", "capture": "manifest run expected-uid",
    "cleanup-resource": "receipt", "readback-absence": "receipt",
    "reader-plan": "run", "reader-apply": "plan approved-plan-sha", "reader-readback": "plan approved-plan-sha receipt",
    "static-plan": "snapshot run owner-nonce", "static-return-patch": "plan expect-plan-sha256 current-sts",
    "static-broken-pod-delete": "plan expect-plan-sha256 current-sts pod",
    "static-apply": "plan approval", "static-readback": "plan approval", "static-return": "plan approval",
    "static-recover-pod": "plan approval",
}


def slots(step, fields):
    keys = ARGUMENTS[step].split()
    if step == "render-readback":
        if fields["operation"] != "list-verified":
            keys.append("backup-id")
        if fields["operation"] == "inspect-restore-drill":
            keys.extend(("restore-id", "approval-id", "target-sha"))
    extra = ["static-identity-receipt"] if step in (
        "render-backup", "render-restore", "render-readback", "custody-plan") else []
    return keys, extra


def program(step):
    if step.startswith("reader-"):
        return "scoped_backup_reader.py", step[7:]
    if step in OFFLINE_STATIC:
        return "static_backup_identity_plan.py", step[7:]
    if step.startswith("static-"):
        return "static_backup_identity_operator.py", step[7:]
    return "scoped_backup_drill.py", step


def offline(step):
    return step in OFFLINE_STATIC or step.startswith("render-")


def selected(fields):
    return next(key for key, title in STEPS.items() if title == fields["step"])


def inputs(step, fields):
    keys, extra = slots(step, fields)
    values, documents, digests = {}, {}, {}
    for key in keys + [name for name in extra if fields.get(name)]:
        value = fields[key]
        if key in DOCUMENTS:
            path = wizard.path_of(value)
            wizard.require(path.resolve() == path, INVALID)
            documents[key] = json.loads(wizard.read_file(path, LIMIT, private=True), object_pairs_hook=wizard.unique_fields)
            wizard.require(isinstance(documents[key], dict), INVALID)
            digests[key] = fingerprint(documents[key])
        else:
            pattern = PARAMS[key][1]
            wizard.require(value in pattern if isinstance(pattern, tuple) else re.fullmatch(pattern, value), INVALID)
            values[key] = value
    for name in ("approved-plan-sha", "expect-plan-sha256"):
        if name in values:
            wizard.require(digests["plan"] == values[name], INVALID)
    return values, documents, digests


def reader_details(result, proof, approved):
    """Выводит только проверенные координаты этой попытки и два штатных имени БД."""
    resources = proof.get("resources")
    wizard.require(proof.get("planSHA256") == approved and proof.get("state") == "JOB_CREATED_NOT_VERIFIED" and
                   isinstance(resources, list) and len(resources) == 3 and
                   all(isinstance(item, dict) for item in resources) and
                   [item.get("kind") for item in resources] == ["Secret", "ConfigMap", "Job"], INVALID)
    identity = resources[-1].get("identity")
    job, pod = result.get("jobUID"), result.get("podUID")
    databases = ["control_plane", "internal_rpc_authority"]
    wizard.require(isinstance(identity, dict) and identity.get("uid") == job and job != pod and
                   all(isinstance(uid, str) and wizard.UID.fullmatch(uid) for uid in (job, pod)) and
                   result == dict(state="READER_AUTHENTICATION_VERIFIED", planSHA256=approved,
                                  jobUID=job, podUID=pod, databases=databases), INVALID)
    return f"\nUID задания · {job}\nUID Pod · {pod}\nПроверенные базы данных · " + ", ".join(databases)


def run_step(step, folder, values, documents, kubeconfig):
    script, command = program(step)
    args = [sys.executable, "-B", wizard.ROOT / "tools/dev" / script, command]
    for name, value in values.items():
        args.extend(("--" + name, value))
    if script == "static_backup_identity_operator.py":
        args.extend(("--state", folder))
    output = folder / f"{step}-{uuid.uuid4().hex}.json"
    if step not in NO_OUTPUT:
        args.extend(("--output", output))
    with tempfile.TemporaryDirectory(dir=folder) as temp:
        for name, value in documents.items():
            path = Path(temp) / (name + ".json")
            wizard.write_json(path, value)
            args.extend(("--" + name, path))
        result = json.loads(invoke(args, 960, kubeconfig=kubeconfig), object_pairs_hook=wizard.unique_fields)
        wizard.require(isinstance(result, dict), INVALID)
    detail = ""
    if step not in NO_OUTPUT:
        data = json.loads(wizard.read_file(output, LIMIT, private=True), object_pairs_hook=wizard.unique_fields)
        detail = f"\n{output.name}\nSHA-256 · {fingerprint(data)}"
    if step == "reader-readback":
        detail = reader_details(result, documents["receipt"], values["approved-plan-sha"])
    uid = result.get("uid", "")
    if re.fullmatch(UID, uid):
        detail += "\nUID · " + uid
    if step == "reader-apply":
        wizard.require(result["state"] == "JOB_CREATED_NOT_VERIFIED", INVALID)
        return Pending("Задание создано. Проверьте вход читателя по квитанции." + detail)
    if step == "cleanup-resource":
        wizard.require(result["state"] == "DELETE_REQUESTED_REQUIRE_ABSENCE_READBACK", INVALID)
        return Pending("Удаление запрошено. Проверьте отсутствие объекта по квитанции.")
    if step in ("custody-readback", "restore-inputs-readback"):
        wizard.require(result["state"] == "VERIFIED_READ_ONLY" and uid == values["expected-uid"] and
                       data["match"] is True and data["identity"]["uid"] == uid, INVALID)
    if step == "static-readback":
        wizard.require(data == {"state":"READBACK_ONLY", "planSHA256":fingerprint(documents["plan"])}, INVALID)
        return "Штатный журнал S3 сверен. Для продолжения операции требуется подтверждение." + detail
    if step == "readback-absence":
        wizard.require(result["state"] == "ABSENT" and uid == documents["receipt"]["identity"]["uid"], INVALID)
    if offline(step):
        return "Сохранён файл. В кластере ничего не изменено." + detail
    if step.endswith("-plan"):
        return "План сохранён. Перед изменением проверьте его и получите разрешение." + detail
    return "Исполнитель подтвердил шаг «" + STEPS[step] + "»." + detail


def resource_details(document):
    namespace, kind, name = (document[key] for key in ("namespace", "kind", "name"))
    uid = document["identity"]["uid"]
    wizard.require(re.fullmatch(r"kodex-(?:system|qa-restore-[a-z0-9-]{1,32})", namespace) and
                   re.fullmatch(r"[a-z][a-z0-9-]{0,62}", name) and re.fullmatch(UID, uid) and
                   kind in ("Namespace", "Job", "Secret", "Deployment", "ConfigMap", "NetworkPolicy", "Service",
                            "ServiceAccount", "Issuer", "Certificate"), INVALID)
    return uid, f"{kind} · {namespace} / {name} · {uid}"


def execute(action, fields, approved=None):
    step = selected(fields)
    folder = workspace(fields["directory"])
    group = "drill-" + step
    detail = ""
    if step in ("cleanup-resource", "readback-absence"):
        uid, detail = resource_details(wizard.read_json(wizard.path_of(fields["receipt"])))
        group += "-" + uid
    wizard.require(action in ACTIONS, INVALID)
    values, documents, digests = inputs(step, fields)
    if detail:
        wizard.require(resource_details(documents["receipt"])[1] == detail, INVALID)
    plan_sha = digests.get("plan", "")
    if step == "restore-inputs-readback":
        intent = documents["intent"]
        plan_sha = intent["planSHA256"]
        wizard.require(wizard.HEX.fullmatch(plan_sha) and wizard.UID.fullmatch(intent["namespaceUID"]), INVALID)
    if step in ("restore-inputs", "restore-inputs-readback"):
        plan_sha += "-" + (values.get("namespace-uid") or documents["intent"]["namespaceUID"])

    def scope(operation):
        name = "drill-" + operation
        if detail:
            return Scope(name, NAMESPACE_UID, uid, name + "-" + uid)
        return Scope(name, NAMESPACE_UID, plan_sha)

    if action == "receipt":
        return receipt(folder, scope(step) if step in MUTATIONS else group, STEPS)
    local = offline(step)
    wizard.require(local or fields["context"] == CONTEXT, INVALID)
    with (nullcontext(({}, ())) if local else target(fields)) as (pinned, binding):
        location = "Только локальные файлы"
        if not local:
            wizard.require(wizard.namespace_uid(pinned, "kodex-system") == NAMESPACE_UID, INVALID)
            location = CONTEXT + " · " + binding[1] + "\nkodex-system · " + NAMESPACE_UID
        lines = [STEPS[step], location, str(folder)]
        if detail:
            lines.append(detail)
        if step == "reader-apply":
            lines.append("Ремонт прав чтения в БД Control Plane и издателя полномочий через одноразовое задание.")
        if step == "static-apply":
            lines.append("Изменятся настройки SeaweedFS. Для возврата исходной конфигурации потребуется второй перезапуск.")
        lines.extend(PARAMS[key][0] + " · " + value for key, value in values.items())
        lines.extend(DOCUMENTS[key] + " · " + value for key, value in digests.items())
        review = Review(step, "\n".join(lines), (binding, folder, values, digests))
        if action == "review":
            return review
        wizard.require(review == approved, INVALID)

        def run():
            message = run_step(step, folder, values, documents, pinned.get("kubeconfig"))
            previous = {"reader-readback": "reader-apply", "custody-readback": "custody-apply",
                        "restore-inputs-readback": "restore-inputs", "readback-absence": "cleanup-resource"}.get(step)
            proof = [step, values, digests, message]
            if previous and reconcile(folder, scope(previous), previous, "VERIFIED", proof):
                message += "\nИсходная попытка подтверждена."
            if step == "static-readback":
                for operation in ("static-apply", "static-return"):
                    reconcile(folder, scope(operation), operation, "RESUMABLE", proof)
                if (folder / "recover-pod.done").exists():
                    done = wizard.read_json(folder / "recover-pod.done")
                    wizard.require(done["state"] == "ABSENT" and wizard.UID.fullmatch(done["uid"]), INVALID)
                    reconcile(folder, scope("static-recover-pod"), "static-recover-pod", "VERIFIED", [proof, done])
            return message

        if step in MUTATIONS:
            return perform(folder, scope(step), review, approved, run)
        with wizard.lock_directory(folder):
            return run()


class DrillPanel(DocumentPanel):
    def __init__(self, parent, context, kubeconfig):
        super().__init__(parent, "Проба на отдельном стенде", INTRO)
        self.field("step", "Шаг", options=list(STEPS.values()))
        self.field("directory", "Личный каталог (0700)", path="directory", readonly=True)
        start = self.page.grid_size()[1]
        self.field("context", "Контекст", initial=context)
        self.field("kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        for key, (title, pattern) in PARAMS.items():
            self.field(key, title, options=pattern if isinstance(pattern, tuple) else ())
        names = ["context", "kubeconfig", *PARAMS]
        self.rows = {widget: names[widget.grid_info()["row"] - start] for widget in self.page.winfo_children()
                     if widget.grid_info()["row"] >= start}
        self.document_list()
        self.bind(ACTIONS, execute, INTRO)

    def invalidate(self, *_):
        fields = self.fields()
        step = selected(fields)
        keys, extra = slots(step, fields)
        if not offline(step):
            keys.extend(("context", "kubeconfig"))
        for widget, name in self.rows.items():
            if name in keys:
                widget.grid()
            else:
                widget.grid_remove()
        self.show_documents([key for key in keys if key in DOCUMENTS], extra, DOCUMENTS)
        super().invalidate()
