"""Два подтверждения владельца в независимом от Control Center контуре восстановления БД полномочий."""

from copy import deepcopy
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import time
import uuid

import portable_wizard as wizard
from portable_operation import (
    INVALID, OperationPanel, Pending, Review, Scope, digest, invoke, perform, prior, receipt, reconcile, witness, workspace,
)
from portable_release_steps import target
from portable_restore_authority import resource, checked_uid, check_single_execution, complete, contains

STEPS = {"prepare": "Подготовить восстановление БД полномочий", "complete": "Подтвердить независимое восстановление"}
ACTIONS = {"review": "Сверить план", "apply": "Создать задание…", "readback": "Проверить переход"}
INTRO = ("Только отдельный стенд. Согласуйте остановку выдачи полномочий и время восстановления. "
         "Сохраните UUID до запуска. Используйте один UUID и время для обоих этапов.")
NS = "kodex-system"
OPERATOR = "internal-rpc-authority-restore-operator"
COORD = "internal-rpc-authority-restore-coordination"
DB = "internal-rpc-authority-primary"
BACKUP = "internal-rpc-authority-backup"
ENV = "INTERNAL_RPC_AUTHORITY_"
ATTEMPT = "kodex.dev/restore-attempt"
TEMPLATE = wizard.ROOT / "deploy/k8s/base/internal-rpc-authority-restore/runtime.yaml"
IMAGE = re.compile(r"(?:ghcr\.io/codex-k8s/kodex|registry\.local\.kodex/kodex)/internal-rpc-authority@sha256:([a-f0-9]{64})")


def inspect(config, when):
    """Тот же Go-код проверяет локальную пару снимков и актуальный манифест перед вызовом контроллера."""
    data = {"backup": resource(config, NS, "backups.postgresql.cnpg.io", BACKUP),
            "cluster": resource(config, NS, "clusters.postgresql.cnpg.io", DB), "recoveryTarget": when}
    payload = json.dumps(data, ensure_ascii=False, separators=(",", ":"), allow_nan=False).encode()
    wizard.require(len(payload) <= 129 << 10, INVALID)
    env = {key: os.environ[key] for key in ("HOME", "PATH", "GOPATH", "GOMODCACHE", "GOCACHE", "TMPDIR", "GOTMPDIR")
           if key in os.environ}
    env.update(GOENV="off", GOWORK="off", GOTOOLCHAIN="local", GOPROXY="off", CGO_ENABLED="0", GOMAXPROCS="4")
    with tempfile.TemporaryDirectory() as directory:
        tool = Path(directory) / "operator"
        subprocess.run(["go", "build", "-mod=readonly", "-buildvcs=false", "-p=3", "-o", str(tool), "./cmd/" + OPERATOR],
                       cwd=wizard.ROOT / "services/internal/internal-rpc-authority", env=env, stdin=subprocess.DEVNULL,
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=300, check=True)
        result = invoke([str(tool), "inspect-manifest"], 20, payload=payload).decode().strip()
    wizard.require(wizard.HEX.fullmatch(result) and result != "0"*64, INVALID)
    return result


def coordination(config):
    control = resource(config, NS, "configmap", COORD)
    owner = checked_uid(control, "ConfigMap", COORD, NS)
    state = json.loads(control["data"]["state.json"], object_pairs_hook=wizard.unique_fields)
    wizard.require(state["database_cluster_id"] == DB and type(state["coordination_revision"]) is int and
                   state["coordination_revision"] > 0, INVALID)
    return owner, state


def source(config, approved):
    active = resource(config, NS, "cronjob", OPERATOR)
    template_uid = checked_uid(active, "CronJob", OPERATOR, NS)
    controller = "internal-rpc-authority-restore-controller"
    deployment = resource(config, NS, "deployment", controller)
    controller_uid = checked_uid(deployment, "Deployment", controller, NS)
    images = [item["image"] for item in deployment["spec"]["template"]["spec"]["containers"]
              if item["name"] == "restore-controller"]
    wizard.require(len(images) == 1 and IMAGE.fullmatch(images[0]) and images[0].endswith("@sha256:" + approved)
                   and approved != "0"*64 and active["spec"]["suspend"] is True, INVALID)
    canonical = next(row for row in wizard.yaml.safe_load_all(TEMPLATE.read_bytes())
                     if row and row["kind"] == "CronJob" and row["metadata"]["name"] == OPERATOR)
    template = canonical["spec"]["jobTemplate"]["spec"]
    template["template"]["spec"]["containers"][0]["image"] = images[0]
    wizard.require(contains(active["spec"]["jobTemplate"]["spec"], template), INVALID)
    for suffix in ("pitr", "recovery"):
        worker = "internal-rpc-authority-restore-" + suffix
        scheduled = resource(config, NS, "cronjob", worker)
        checked_uid(scheduled, "CronJob", worker, NS)
        pod = scheduled["spec"]["jobTemplate"]["spec"]["template"]["spec"]
        wizard.require(not scheduled["spec"].get("suspend") and pod["serviceAccountName"] == worker and
                       len(pod["containers"]) == 1 and pod["containers"][0]["image"] == images[0] and
                       pod["containers"][0]["command"] == ["/usr/local/bin/" + worker], INVALID)
    return template_uid, controller_uid, template


def identifiers(phase, restore):
    name = "authority-" + phase + "-" + restore.replace("-", "")
    return (name, *(str(uuid.uuid5(uuid.UUID(restore), name + "-" + key)) for key in ("idempotency", "correlation")))


def job(plan, attempt):
    phase, restore = plan["phase"], plan["restore"]
    name, key, trace = identifiers(phase, restore)
    spec = deepcopy(plan["template"])
    pod = spec["template"]["spec"]
    pod["securityContext"]["fsGroup"] = 29006
    fields = {"RESTORE_ACTION": phase + "-reviewed", "RESTORE_ID": restore, "RECOVERY_TARGET": plan["when"],
              "IDEMPOTENCY_KEY": key, "CORRELATION_ID": trace}
    env = pod["containers"][0]["env"]
    for row in env:
        field = row["name"].removeprefix(ENV)
        if field in fields:
            row["value"] = fields.pop(field)
    wizard.require(not fields, INVALID)
    env.append(dict(name=ENV+"EXPECTED_BACKUP_MANIFEST_SHA256", value=plan["manifest"]))
    labels = {"app.kubernetes.io/name": OPERATOR, "kodex.dev/environment": "staging"}
    spec["template"]["metadata"]["labels"] = labels
    return dict(apiVersion="batch/v1", kind="Job", metadata=dict(namespace=NS, name=name,
                labels=labels, annotations={ATTEMPT: attempt}), spec=spec)


def validate_job(actual, expected, *, dry_run=False):
    uid = None if dry_run else checked_uid(actual, "Job", expected["metadata"]["name"], NS)
    check_single_execution(actual, expected)
    pod = actual["spec"]["template"]["spec"]
    container = pod["containers"][0]
    wizard.require(not any(pod.get(key) for key in ("hostNetwork", "hostPID", "hostIPC", "initContainers")) and
                   not any(container.get(key) for key in ("args", "envFrom", "lifecycle")) and
                   not container["securityContext"].get("privileged"), INVALID)
    return uid


def submit(config, document, *, dry_run=False):
    args = ["kubectl", "--context", config["context"], "--request-timeout=15s"]
    if document["kind"] == "Job":
        args += ["-n", NS]
    args += ["create", "-f", "-", "-o", "json"]
    if dry_run:
        args.append("--dry-run=server")
    output = invoke(args, 20, kubeconfig=config["kubeconfig"], payload=json.dumps(document).encode(), keep=2 << 20)
    return json.loads(output, object_pairs_hook=wizard.unique_fields)


def current(config, plan):
    owner, state = coordination(config)
    wizard.require(owner == plan["owner"], INVALID)
    match = (state["restore_id"] == plan["restore"] and state["recovery_target_unix"] == plan["unix"]
             and state["backup_manifest_digest_sha256"] == plan["manifest"])
    return state, match


def observe(config, folder, group, phase, restore):
    with wizard.lock_directory(folder):
        record = prior(folder, group)
        if not record:
            return receipt(folder, group, STEPS)
        stem = f"{group}-{record['attempt']}"
        plan = wizard.read_json(folder / (stem + ".review.json"))
        wizard.require(plan["phase"] == phase and plan["restore"] == restore and
                       digest([plan["restore"], plan["when"]]) == group.plan and
                       record["evidence"] == witness(digest(plan)), INVALID)
        state, matches = current(config, plan)
        expected = job(plan, record["attempt"])
        name = expected["metadata"]["name"]
        actual = resource(config, NS, "job", name)
        uid = validate_job(actual, expected)
        marker = folder / (stem + ".uid.json")
        if marker.exists():
            wizard.require(wizard.read_json(marker) == {"uid": uid}, INVALID)
        else:
            wizard.write_json(marker, {"uid": uid})
        if actual.get("status", {}).get("failed"):
            return "Задание завершилось ошибкой. Сверьте состояние контроллера до дальнейших действий."
        if not complete(actual):
            return "Задание ещё выполняется. Повторите проверку перехода."
        allowed = ("QUIESCING", "PREPARED", "COMPLETED") if phase == "prepare" else ("COMPLETED",)
        # Prepare, финальное подтверждение служб и Complete продвигают ревизию.
        # Снимок, не продвинувшийся после согласования, не доказывает переход.
        wizard.require(matches and state["phase"] in allowed and state["coordination_revision"] > plan["revision"] and
                       state[phase + "_idempotency_key"] == identifiers(phase, restore)[1], INVALID)
        reconcile(folder, group, phase, "VERIFIED", [uid, state["coordination_revision"], state["phase"]],
                  evidence=digest(plan))
        return {"QUIESCING": "Выдача полномочий останавливается. Дождитесь подтверждений служб.",
                "PREPARED": "Подготовка подтверждена. Дождитесь независимой проверки восстановления.",
                "COMPLETED": "Контроллер подтвердил восстановление. Проверьте доступность служб."}[state["phase"]]


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS, INVALID)
    phase = next(key for key, title in STEPS.items() if title == fields["phase"])
    restore, when = fields["restore"], fields["when"]
    wizard.require(wizard.UID.fullmatch(restore) and uuid.UUID(restore).version in range(1, 9) and
                   re.fullmatch(r"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ", when), INVALID)
    unix = int(datetime.strptime(when,"%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc).timestamp())
    folder = workspace(fields["directory"])
    with target(fields) as (config, identity):
        ns = resource(config, "", "namespace", NS)
        namespace = checked_uid(ns, "Namespace", NS)
        wizard.require(ns["metadata"]["labels"]["kodex.dev/environment"] == "staging", INVALID)
        group = Scope("authority-pitr-" + phase, digest([identity[1], namespace]), digest([restore, when]))
        if action == "readback":
            return observe(config, folder, group, phase, restore)
        wizard.require(wizard.HEX.fullmatch(fields["image"]), INVALID)
        status = submit(config, dict(apiVersion="authorization.k8s.io/v1", kind="SelfSubjectAccessReview",
                        spec=dict(resourceAttributes=dict(namespace=NS,group="batch",resource="jobs",verb="create"))))["status"]
        wizard.require(status["allowed"] is True and not status.get("denied") and not status.get("evaluationError"), INVALID)
        source_uid, controller_uid, template = source(config, fields["image"])
        owner, state = coordination(config)
        manifest = inspect(config, when)
        if phase == "prepare":
            wizard.require(state["restore_id"] != restore and (state["phase"] == "OPEN" or
                           state["phase"] == "COMPLETED" and 0 < state["safe_window_not_before"] <= time.time()), INVALID)
            effect = "Выдача полномочий остановится. После подтверждений служб начнётся восстановление PostgreSQL."
        else:
            wizard.require(state["phase"] == "PREPARED" and state["restore_id"] == restore and
                           state["backup_manifest_digest_sha256"] == manifest and state["recovery_target_unix"] == unix, INVALID)
            effect = "Контроллер проверит доказательства восстановления и зафиксирует завершение."
        name = identifiers(phase, restore)[0]
        wizard.require(resource(config, NS, "job", name) is None, INVALID)
        plan = dict(phase=phase, restore=restore, when=when, unix=unix, manifest=manifest, template=template, owner=owner,
                    operator=source_uid, controller=controller_uid, revision=state["coordination_revision"])
        candidate = job(plan, "0"*32)
        validate_job(submit(config, candidate, dry_run=True), candidate, dry_run=True)
        summary = (f"{STEPS[phase]} · {config['context']} · {identity[1]}\n{NS} · {namespace}\n{effect}\n"
                   f"{DB} · {BACKUP} · {when}\nUUID · {restore}\nSHA-256 манифеста · {manifest}\nЗадание · {name}")
        review = Review(phase, summary, (identity, digest(plan), folder, folder.stat().st_ino))
        if action == "review":
            return review

        def validate():
            observed, _ = current(config, plan)
            wizard.require(wizard.namespace_uid(config,"kube-system") == identity[1] and
                           wizard.namespace_uid(config,NS) == namespace and
                           observed["coordination_revision"] == plan["revision"] and
                           source(config, fields["image"]) == (source_uid,controller_uid,template), INVALID)

        def create():
            attempt = prior(folder, group)["attempt"]
            stem = f"{group}-{attempt}"
            wizard.write_json(folder / (stem + ".review.json"), plan)
            document = job(plan, attempt)
            uid = validate_job(submit(config, document), document)
            wizard.write_json(folder / (stem + ".uid.json"), {"uid": uid})
            return Pending("Задание создано. Проверьте переход по UUID и времени. UID · " + uid)

        return perform(folder, group, review, approved, create, validate=validate, evidence=digest(plan))


class RestorePanel(OperationPanel):
    def __init__(self, parent, context, kubeconfig):
        super().__init__(parent, "Восстановление БД полномочий", INTRO)
        self.field("phase", "Этап", options=list(STEPS.values()))
        self.field("directory", "Личный журнал (0700)", path="directory", readonly=True)
        self.field("context", "Контекст", initial=context)
        self.field("kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        self.field("restore", "UUID восстановления", initial=str(uuid.uuid4()))
        self.field("when", "Время UTC (ГГГГ-ММ-ДДTчч:мм:ссZ)")
        self.field("image", "Согласованный SHA-256 образа")
        self.bind(ACTIONS, execute, INTRO)
