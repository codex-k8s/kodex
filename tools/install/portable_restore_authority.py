"""Проверка допуска владельца и однократное создание Job из штатной изолированной пробы."""

import base64
from dataclasses import dataclass
import json
import re
import time

import portable_restore_targets as targets
import portable_wizard as wizard
from portable_kubernetes import _module
from portable_operation import INVALID, Pending, Review, Scope, digest, invoke, perform, prior, receipt, reconcile
from portable_release_steps import target

drill = _module("scoped_backup_drill")
ACTION = "restore-drill-reviewed"
APPROVAL = "backup-controller-restore-approval"
ATTEMPT = "kodex.dev/restore-attempt"
PLAN = "kodex.dev/restore-plan"
TITLE = "Восстановление на отдельном стенде"
HELP = ("Подготовьте цели и проверку доступа на k3d-kodex. Владелец отдельно создаёт неизменяемый допуск. "
        "Сверьте отпечатки с исходным планом. Для проверки запущенного задания откройте «Последняя попытка».")


@dataclass(frozen=True)
class Plan(Review):
    rows: tuple


def resource(config, namespace, kind, name):
    args = ["-n", namespace] if namespace else []
    return wizard.kubectl(config, *args, "get", kind, name, "--ignore-not-found", "-o", "json")


def checked_uid(value, kind, name, namespace=None):
    meta = value["metadata"]
    wizard.require(value["kind"] == kind and meta["name"] == name and meta.get("namespace") == namespace
                   and not meta.get("deletionTimestamp") and wizard.UID.fullmatch(meta["uid"]), INVALID)
    return meta["uid"]


def submit(config, document):
    result = invoke(["kubectl", "--context", drill.CONTEXT, "--request-timeout=12s", "create", "-f", "-", "-o", "json"],
                    18, payload=drill.canonical(document), keep=1 << 20, kubeconfig=config["kubeconfig"])
    return json.loads(result, object_pairs_hook=wizard.unique_fields)


def operator(config, namespace):
    """Отдельная роль запускает задание, но не может самостоятельно выпустить или заменить допуск."""
    for verb in ("create", "delete", "deletecollection", "patch", "update", "launch"):
        launch = verb == "launch"
        attrs = dict(namespace=namespace, group="batch" if launch else "", resource="jobs" if launch else "secrets",
                     verb="create" if launch else verb)
        if verb in ("delete", "patch", "update"):
            attrs["name"] = APPROVAL
        review = dict(apiVersion="authorization.k8s.io/v1", kind="SelfSubjectAccessReview",
                      spec=dict(resourceAttributes=attrs))
        result = submit(config, review)
        status = result["status"]
        wizard.require(result["kind"] == review["kind"] and result["apiVersion"] == review["apiVersion"]
                       and not status.get("evaluationError") and status["allowed"] is launch
                       and not (launch and status.get("denied")), INVALID)


def complete(job):
    status = job.get("status", {})
    conditions = {row["type"] for row in status.get("conditions", []) if row["status"] == "True"}
    return ("Complete" in conditions and "Failed" not in conditions and status.get("succeeded") == 1
            and not status.get("failed") and not status.get("active") and not status.get("terminating"))


def contains(actual, expected):
    """Допустимы поля сервера, но все списки, пины и команды должны полностью совпасть."""
    if type(actual) is not type(expected):
        return False
    if isinstance(expected, dict):
        return all(key in actual and contains(actual[key], value) for key, value in expected.items())
    if isinstance(expected, list):
        return len(actual) == len(expected) and all(contains(x, y) for x, y in zip(actual, expected))
    return actual == expected


def check_single_execution(job, expected):
    wizard.require(contains(job, expected), INVALID)
    # Эти поля появляются после обработки шаблона API. Не принимаем
    # параллельный запуск или изменение условий завершения одноразового задания.
    defaults = dict(parallelism=1, completions=1, suspend=False, completionMode="NonIndexed")
    wizard.require(contains({**defaults, **job["spec"]}, defaults), INVALID)


def check_job(job, expected):
    metadata = expected["metadata"]
    uid = checked_uid(job, "Job", metadata["name"], metadata["namespace"])
    check_single_execution(job, expected)
    pod = job["spec"]["template"]["spec"]
    wizard.require(not any(pod.get(key) for key in ("hostNetwork", "hostPID", "hostIPC"))
                   and not pod["containers"][0].get("command") and not pod["containers"][0].get("envFrom"), INVALID)
    return uid


def parameters(fields):
    backup, restore, owner = (fields["targets_" + key + "_id"] for key in ("backup", "restore", "approval"))
    run = restore.removeprefix("qa-restore-")
    wizard.require(fields["environment"] == "Стенд" and fields["context"] == drill.CONTEXT
                   and re.fullmatch("[a-z][a-z0-9-]{0,31}", run) and restore == "qa-restore-" + run
                   and owner == "qa-approval-" + run and targets.BACKUP.fullmatch(backup)
                   and re.fullmatch("qa-1830-[a-z0-9-]{1,43}", fields["prefix"])
                   and all(targets.DIGEST.fullmatch(fields[key]) and fields[key] != "sha256:" + "0"*64
                           for key in ("revision", "target", "manifest")), INVALID)
    return run, dict(BACKUP_ID=backup, RESTORE_ID=restore, EXPECTED_APPROVAL_ID=owner,
                     EXPECTED_TARGET_SHA256=fields["target"], REVIEWED_MANIFEST_SHA256=fields["manifest"])


def approval(config, namespace, run, pins):
    secret = resource(config, namespace, "secret", APPROVAL)
    uid = checked_uid(secret, "Secret", APPROVAL, namespace)
    wizard.require(secret["immutable"] is True and secret["type"] == "Opaque" and set(secret["data"]) == {"approval.json"}
                   and contains(secret["metadata"]["labels"], drill.labels(run)), INVALID)
    raw = base64.b64decode(secret["data"]["approval.json"], validate=True)
    wizard.require(len(raw) <= 4096, INVALID)
    value = json.loads(raw, object_pairs_hook=wizard.unique_fields)
    expires = value["expiresAt"]
    wizard.require(type(value["schemaVersion"]) is int and value == dict(
        schemaVersion=1, backupId=pins["BACKUP_ID"], approvalId=pins["EXPECTED_APPROVAL_ID"],
        restoreId=pins["RESTORE_ID"], targetSetSha256=pins["EXPECTED_TARGET_SHA256"], expiresAt=expires)
        and 0 < targets.timestamp(expires, INVALID) - time.time_ns() <= 7200 * 10**9, INVALID)
    return uid, secret["metadata"]["resourceVersion"], expires


def build_job(template, pins, expires, binding, attempt):
    job = template
    job["metadata"]["annotations"] = {ATTEMPT: attempt, PLAN: binding}
    container = job["spec"]["template"]["spec"]["containers"][0]
    container["args"] = [ACTION]
    for key, value in dict(pins, EXPECTED_APPROVAL_EXPIRY=expires).items():
        container["env"].append(dict(name="BACKUP_CONTROLLER_" + key, value=value))
    return job


def observe(config, folder, group, template, pins):
    with wizard.lock_directory(folder):
        record = prior(folder, group)
        if not record or record["state"] == "VERIFIED":
            return receipt(folder, group, {ACTION: TITLE})
        path = folder / f"{group}-{record['attempt']}"
        proof = wizard.read_json(path.with_suffix(".plan.json"))
        job = build_job(template, pins, proof["expires"], proof["binding"], record["attempt"])
        meta = job["metadata"]
        actual = resource(config, meta["namespace"], "job", meta["name"])
        if not actual:
            return "Задание не найдено. Повтор запрещён. Сверьте квитанцию пробы в репозитории."
        uid = check_job(actual, job)
        marker = path.with_suffix(".uid.json")
        if marker.exists():
            wizard.require(wizard.read_json(marker) == {"uid": uid}, INVALID)
        else:
            wizard.write_json(marker, {"uid": uid})
            wizard.sync_directory(folder)
        if complete(actual):
            wizard.require(reconcile(folder, group, ACTION, "VERIFIED", [uid, proof]), INVALID)
            return "Проба завершена. Контроллер сверил квитанцию. UID · " + uid
        if actual.get("status", {}).get("failed"):
            return "Задание завершилось ошибкой. Сверьте частичный результат. Нужны новые цели и допуск."
        return "Задание ещё не завершено. Повторите сверку. UID · " + uid


def execute(action, fields, approved, folder):
    wizard.require(action in ("review", "apply", "receipt"), INVALID)
    run, pins = parameters(fields)
    image = "registry.local.kodex/kodex/backup-controller@" + fields["revision"]
    rendered = drill.restore_resources(run, image, fields["prefix"])
    template, namespace = rendered["restoreJob"], rendered["namespace"]
    with target(fields) as (config, identity):
        source = resource(config, "", "namespace", drill.SOURCE_NAMESPACE)
        wizard.require(checked_uid(source, "Namespace", drill.SOURCE_NAMESPACE) == drill.SOURCE_UID
                       and contains(source["metadata"]["labels"], {"kodex.dev/environment": "staging",
                           "kodex.dev/local-profile": "hot-reload", "app.kubernetes.io/part-of": "kodex"}), INVALID)
        ns = resource(config, "", "namespace", namespace)
        uid = checked_uid(ns, "Namespace", namespace)
        wizard.require(contains(ns["metadata"]["labels"], drill.labels(run)), INVALID)
        group = Scope("s3-" + ACTION, digest([identity[1], uid]), digest([pins, template]))
        if action == "receipt":
            return observe(config, folder, group, template, pins)
        operator(config, namespace)
        preflight = rendered["preflightJob"]
        pre = resource(config, namespace, "job", preflight["metadata"]["name"])
        check_uid = check_job(pre, preflight)
        wizard.require(complete(pre), INVALID)
        grant = approval(config, namespace, run, pins)
        name = template["metadata"]["name"]
        wizard.require(resource(config, namespace, "job", name) is None, INVALID)
        proof = digest([str(group), grant, check_uid])
        details = (f"{TITLE} · {drill.CONTEXT}\n{namespace} · {uid}\nКопия · {pins['BACKUP_ID']}\n"
                   f"Префикс · {fields['prefix']}\nДопуск · {pins['EXPECTED_APPROVAL_ID']} до {grant[2]}\n"
                   f"Создать одно задание {name}. Будут созданы базы и объекты пробы.")
        plan = Plan(ACTION, details, (folder, identity, proof),
                    ("Образ · " + fields["revision"], "Цели · " + fields["target"], "Манифест · " + fields["manifest"]))
        if action == "review":
            return plan

        def validate():
            wizard.require(wizard.namespace_uid(config, namespace) == uid and
                           approval(config, namespace, run, pins) == grant, INVALID)

        def create():
            attempt = prior(folder, group)["attempt"]
            path = folder / f"{group}-{attempt}"
            job = build_job(template, pins, grant[2], proof, attempt)
            wizard.write_json(path.with_suffix(".plan.json"), dict(binding=proof, expires=grant[2]))
            wizard.sync_directory(folder)
            created = check_job(submit(config, job), job)
            wizard.write_json(path.with_suffix(".uid.json"), {"uid": created})
            wizard.sync_directory(folder)
            return Pending("Задание создано. Нажмите «Последняя попытка» для сверки. UID · " + created)

        return perform(folder, group, plan, approved, create, validate=validate)
