"""Сверка планов и результатов доверия без подключения к стенду и без изменения его ресурсов."""

import hashlib
import json
import os
from pathlib import Path
import shutil
import sys
import time
import unittest
from unittest.mock import patch

import yaml
import portable_authority as trust
from test_portable_observations_equivalence import BASE, CONFIG, CONTEXT, ObservationSandbox

DATA = Path("deploy/k8s/base/internal-rpc-authority-data")
SOURCE = Path("/srv/kodex-dev/synthetic")
IDENTITY = "internal-rpc-authority"
NAMESPACE = "kodex-system"
ISSUER = "registry.invalid/authority@sha256:" + "b" * 64
WORKER = "registry.invalid/worker@sha256:" + "f" * 64
JOB = "mc-admit-" + "a" * 32 + "-admit"
TOOLS = {"status": "rotation-transition", "abort": "rotation-transition", "freshness-status": "freshness-transition",
         "freshness-activate": "freshness-transition", "watcher": "freshness-job-proof-watcher",
         "outage": "freshness-outage"}


def stage_public_source(files):
    """Только копии публичных исходников в новом дереве внутри tmpfs для inspectSource."""
    if Path.cwd() != Path("/src") or not (BASE / "fixture").samefile(CONFIG):
        raise RuntimeError("Isolated fixture required")
    # Никаких изменений маски для разрешения чтения. Даже при 077 режимы
    # задаются лишь новым копиям исходников, без журналов, конфигурации и Git.
    SOURCE.mkdir(parents=True)
    SOURCE.chmod(0o755)
    for origin, relative in files:
        if (relative.is_absolute() or ".." in relative.parts or relative.suffix not in (".yaml", ".sql")
                or origin.is_symlink() or not origin.is_file()):
            raise ValueError("Invalid public source fixture")
        target = SOURCE / relative
        target.parent.mkdir(parents=True, exist_ok=True)
        for directory in target.parents:
            if directory == SOURCE:
                break
            directory.chmod(0o755)
        shutil.copyfile(origin, target)
        target.chmod(0o644)


def uid(index):
    return f"10000000-0000-4000-8000-{index:012d}"


# Принимаем только чтение, имитацию получения отпечатка и точный dry-run плана.
# Подкоманды exec не выполняются, create без dry-run и любая запись запрещены.
CLIENT = r'''#!/usr/bin/python3 -IS
import json, os, sys
from pathlib import Path

root = Path(__file__).parent
config = Path("/home/s/.kube/config")
fixture = json.loads((root / "responses").read_bytes())
mode = (root / "mode").read_text()
a = sys.argv[1:]


def fail():
    (root / "unexpected").write_text(a[0] if a else "missing")
    sys.exit(2)


def emit(value):
    print(value if isinstance(value, str) else json.dumps(value), end="")
    sys.exit(0)


path = Path(a[1]) if a[0] == "--kubeconfig" else Path(os.environ["KUBECONFIG"])
if a[0] == "--kubeconfig":
    a = a[2:]
if path.read_bytes() != config.read_bytes() or path.stat().st_mode & 0o777 != 0o600 or a[:2] != ["--context", "k3d-kodex"]:
    fail()
a = a[2:]
if a[0] in ("--request-timeout=12s", "--request-timeout=30s"):
    a = a[1:]
if a == ["config", "view", "--minify", "--flatten", "--raw", "-o", "json"]:
    emit(config.read_text())
if a == ["get", "namespace", "kube-system", "--ignore-not-found", "-o", "json"]:
    emit(fixture["cluster"])
if a == ["config", "current-context"]:
    emit("k3d-kodex")
if a[:3] == ["get", "namespace", "kodex-system"] and a[-2:] == ["-o", "json"]:
    if mode == "deny":
        (root / "denied").touch()
        print("private-diagnostic", file=sys.stderr)
        sys.exit(1)
    ns = fixture["namespace"]
    if mode == "foreign":
        ns["metadata"]["labels"]["kodex.dev/environment"] = "production"
    emit(ns)
if a == ["auth", "can-i", "create", "jobs", "-n", "kodex-system"]:
    emit("yes")
if a == ["create", "--dry-run=server", "-f", "-", "-o", "json"]:
    job = json.load(sys.stdin)
    if job["kind"] != "Job" or job["metadata"]["namespace"] != "kodex-system":
        fail()
    (root / "preview").write_text(json.dumps(job))
    emit(job)
if a[0] == "get" and a[-2:] == ["-o", "json"] and a[1:3] == ["job", fixture["job_name"]]:
    if mode == "watch":
        value = fixture["watch_job"]
        marker = root / "observed"
        if marker.exists():
            value["status"] = dict(succeeded=1)
        marker.touch()
        emit(value)
    if "--ignore-not-found" in a:
        emit("")
if a == ["get", "validatingadmissionpolicybinding", "kodex-image-admission-controller-jobs", "-o", "json"]:
    emit(fixture["validatingadmissionpolicybinding/kodex-image-admission-controller-jobs"])
if a[0] == "get" and a[2:4] == ["-n", "kodex-system"] and a[4:] == ["-o", "json"]:
    emit(dict(items=fixture[a[1]]))
if a[0] == "get" and a[3:6] == ["-n", "kodex-system", "-o"]:
    key = a[1] + "/" + a[2]
    if a[6:] == ["name"] and key in ("secret/internal-rpc-authority-postgres-migration",
                                    "configmap/internal-rpc-authority-postgresql-ca"):
        emit(key)
    if a[6:] == ["json"] and key in fixture:
        emit(fixture[key])
if a[0] == "logs" and a[1] == fixture.get("log") and a[2:6] == ["-n", "kodex-system", "-c", "migrate"]:
    emit(fixture["result"])
if a[0] == "exec" and a[2:5] == ["-n", "kodex-system", "-c"]:
    if a[5:] == ["image-admission-controller", "--", "sha256sum", "/opt/kodex/render-image-admission-job.sh"]:
        emit(fixture["renderer"])
    if a[6:9] == ["--", "/usr/local/bin/internal-rpc-authority-executable-proof", "--role"]:
        role = a[9]
        if a[5] == "internal-rpc-authority-" + role and role in ("issuer", "verifier"):
            emit(dict(version=1, role=role, pid=7, startTicks="9", binarySHA256=fixture["binaries"][role]))
fail()
'''


def metadata(name, index):
    return dict(name=name, uid=uid(index), namespace=NAMESPACE)


def status(name, image):
    return dict(name=name, ready=True, restartCount=0, state=dict(running={}), imageID=image,
                containerID="containerd://" + hashlib.sha256(name.encode()).hexdigest())


def issuer(role="issuer"):
    name = IDENTITY + "-" + role
    return dict(name=name, image=ISSUER, command=["/usr/local/bin/" + name])


def write(path, value):
    path.write_text(json.dumps(value))
    path.chmod(0o600)
    return path


def namespace():
    labels = {"app.kubernetes.io/part-of": "kodex", "kodex.dev/environment": "staging",
              "kubernetes.io/metadata.name": NAMESPACE}
    return dict(cluster=dict(kind="Namespace", metadata=dict(name="kube-system", uid=uid(1))),
                namespace=dict(kind="Namespace", metadata=dict(name=NAMESPACE, uid=uid(2), labels=labels)),
                job_name=JOB)


def outage():
    labels = {"app.kubernetes.io/name": "control-api-gateway", "kodex.dev/internal-rpc-authority-issuer": "enabled"}
    pod = dict(metadata=dict(metadata("api-1", 3), labels=labels))

    def selector(name):
        return dict(podSelector=dict(matchLabels={"app.kubernetes.io/name": name}))

    peers = [selector("control-plane"), selector("internal-rpc-authority-readback-attestor")]
    policy = dict(metadata=dict(metadata("api-egress", 4), resourceVersion="7"),
                  spec=dict(selector("control-api-gateway"), policyTypes=["Egress"],
                            egress=[dict(ports=[dict(port=8443, protocol="TCP")], to=peers)]))
    return {"pod/api-1": pod, "networkpolicies": [policy], "networkpolicy/api-egress": policy}


def rotation():
    documents = {}
    for name in ("serviceaccount.yaml", "networkpolicy.yaml"):
        for doc in yaml.safe_load_all((SOURCE / DATA / name).read_bytes()):
            documents[doc["kind"].lower() + "/" + doc["metadata"]["name"]] = doc
    app = dict(name="publisher", command=["/usr/local/bin/internal-rpc-authority-publisher"],
               image="ghcr.io/codex-k8s/kodex/internal-rpc-authority@sha256:" + "a" * 64)
    documents["deployment/internal-rpc-authority-publisher"] = dict(spec=dict(template=dict(spec=dict(containers=[app]))))
    return documents


def migrator():
    job = yaml.safe_load((SOURCE / DATA / "migration-job.yaml").read_bytes())
    job["metadata"].update(metadata("internal-rpc-authority-migrate", 5), resourceVersion="7")
    job["status"] = dict(succeeded=1)
    pod = job["spec"]["template"]["spec"]
    pod["volumes"].append(dict(name="dev-source", hostPath=dict(type="Directory", path=str(SOURCE))))
    module = "services/internal/internal-rpc-authority"
    app = pod["containers"][0]
    app["volumeMounts"].append(dict(name="dev-source", mountPath="/workspace", readOnly=True))
    app.update(image="docker.io/library/golang:1.26.12-alpine3.24@sha256:"
                     "331a6c8bb44067c328e5bf9b1dece056b1583432ece8f14fd160166c12fc98ef",
               workingDir="/workspace/" + module, command=["/workspace/tools/dev/run-go-command.sh"],
               args=[module, "./cmd/cli", "up"])
    return job


def consumers():
    names = ("control-plane", "secret-broker", "stt-tts-service", "control-api-gateway", "email-bridge",
             "runtime-controller", "integration-gateway", "automation-scheduler", "session-archive", "role-image-builder")
    items, pods = [], {}
    for i, name in enumerate(names):
        apps = [issuer(), issuer("verifier")] if i < 3 else [issuer()]
        spec = dict(containers=apps)
        deployment = dict(kind="Deployment", metadata=dict(metadata(name, i + 30), generation=1),
                          spec=dict(template=dict(spec=spec), replicas=1), status=dict(observedGeneration=1))
        rs = dict(kind="ReplicaSet", metadata=dict(metadata(name + "-rs", i + 50),
                  ownerReferences=[dict(uid=uid(i + 30), controller=True)]))
        pod = dict(kind="Pod", metadata=dict(metadata(name + "-pod", i + 70),
                   ownerReferences=[dict(uid=uid(i + 50), controller=True)]), spec=spec,
                   status=dict(phase="Running", containerStatuses=[status(c["name"], ISSUER) for c in apps]))
        items.extend((deployment, rs, pod))
        pods["pod/" + name + "-pod"] = pod
    return pods | {"deployments,statefulsets,daemonsets,replicasets,pods": items}


def admission(revision):
    binaries = dict(issuer="d" * 64, verifier="e" * 64)
    cap = dict(version=1, protocol=2, revision=revision, imageVersion=revision, go="go1.26.12",
               binaries=binaries, imageBinaries=binaries, rendererSHA256="3" * 64,
               recipe="CGO_ENABLED=0 GOWORK=off GOOS=linux GOARCH=amd64 GOAMD64=v1 go build -trimpath "
                      "-buildvcs=false ./cmd/internal-rpc-authority-{issuer,verifier}")
    write(BASE / "capability", cap)
    data = dict(authorityImage=WORKER, authorityIssuerImage=ISSUER, policyRevision="3")
    data["policySHA256"] = hashlib.sha256((json.dumps(data, sort_keys=True, separators=(",", ":")) + "\n").encode()).hexdigest()
    app = dict(name="image-admission-controller",
               env=[dict(name="IMAGE_ADMISSION_CONTROLLER_POLICY_CONFIG_MAP", value="policy")])
    controller = dict(metadata=metadata(app["name"], 6), spec=dict(replicas=1, template=dict(spec=dict(containers=[app]))))
    reader = dict(kind="Pod", metadata=dict(metadata("controller", 7), ownerReferences=[dict(uid=uid(6), controller=True)]),
                  status=dict(phase="Running"))
    policy = dict(metadata=dict(metadata("policy", 8), resourceVersion="7", labels={"kodex.dev/owner-intent": "true"}),
                  immutable=True, data=data)
    ref = dict(name="policy", namespace=NAMESPACE, parameterNotFoundAction="Deny")
    binding = dict(metadata=dict(uid=uid(9)), spec=dict(paramRef=ref, validationActions=["Deny"]))
    pod = dict(metadata=dict(metadata("owner-pod", 10), ownerReferences=[dict(uid=uid(11), controller=True)]),
               spec=dict(initContainers=[issuer(), dict(name=IDENTITY + "-socket-init", image=WORKER),
                                         dict(name="platform-worker-grant-agent", image=WORKER)]),
               status=dict(phase="Running", initContainerStatuses=[status(IDENTITY + "-issuer", ISSUER)]))
    rows = {"deployment/image-admission-controller": controller, "configmap/policy": policy,
            "imageadmissionpolicyparameters/policy": dict(metadata=dict(uid=uid(12)), spec=data),
            "validatingadmissionpolicybinding/kodex-image-admission-controller-jobs": binding,
            "deployments,replicasets,pods,jobs": [reader], "binaries": binaries, "renderer": cap["rendererSHA256"],
            "pods": [pod], "pod/owner-pod": pod}
    for phase, name, key, work, number in (("admit", JOB, "admission", "image-admission", 11),
                                          ("promote", JOB[:-5] + "promote", "promotion", "image-promotion", 13)):
        job = dict(metadata=dict(metadata(name, number), labels={"kodex.dev/image-admission-orchestrated": "true",
                   "kodex.dev/image-admission-phase": phase}, annotations={"kodex.dev/admission-policy-revision": "3"}),
                   spec=dict(template=dict(spec=dict(containers=[dict(name="owner")]))))
        if phase == "admit":
            rows["watch_job"] = job
        rows["job/" + name] = dict(job, status=dict(succeeded=1))
        write(BASE / key, dict(version=1, namespaceUID=uid(2), revision=revision, binarySHA256=binaries["issuer"],
                               job=name, jobUID=uid(number), jobSpecSHA256=trust.fingerprint(job["spec"]), workload=work,
                               policySHA256=data["policySHA256"], image=ISSUER, imageID=ISSUER))
    return rows


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class TrustEquivalence(ObservationSandbox, unittest.TestCase):
    actions = trust.ACTIONS

    def isolated(self, task):
        mounts = ["--tmpfs", "/srv", "--ro-bind", trust.wizard.ROOT / DATA, BASE / "data",
                  "--ro-bind", shutil.which("yq"), BASE / "yq"]
        self.sandbox(__file__, task, CLIENT, mounts)

    def test_status(self):
        self.isolated("status")

    def test_abort(self):
        self.isolated("abort")

    def test_activation(self):
        self.isolated("freshness-activate")

    def test_freshness(self):
        self.isolated("freshness-status")

    def test_outage(self):
        self.isolated("outage")

    def test_watcher(self):
        self.isolated("watcher")

    def prepare(self, task):
        self.init_release()
        self.task = task
        self.tool = trust.wizard.ROOT / "tools/release" / ("authority-" + TOOLS[task] + ".mjs")
        self.directory = BASE / "desktop"
        self.directory.mkdir(mode=0o700)
        # Клиент inspectSource проверяет чистоту, ревизию, права и имя origin.
        # Каталог и локальная запись origin существуют только в изоляции без сети.
        stage_public_source((path, DATA / path.name) for path in (BASE / "data").iterdir())
        for args in (["init", "-q"], ["config", "remote.origin.url", "https://github.com/codex-k8s/kodex.git"],
                     ["add", "deploy"], ["-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
                                          "commit", "-qm", "Макет миграции"]):
            self.cli(["git", "-C", SOURCE, *args])
        revision = self.cli(["git", "-C", SOURCE, "rev-parse", "HEAD"]).strip()
        self.fixture = namespace()
        self.fields = {"source": SOURCE, "revision": revision}
        if task in ("status", "abort"):
            self.fixture.update(rotation())
            if task == "abort":
                self.fields.update({"intent-id": uid(15), "source-revision": "12", "source-digest-sha256": "a" * 64})
        if task.startswith("freshness"):
            self.fixture["job/internal-rpc-authority-migrate"] = migrator()
        if task in ("freshness-activate", "watcher"):
            self.fixture.update(admission(revision))
            if task == "watcher":
                self.fields = {"job": JOB, "capability": BASE / "capability"}
            else:
                self.fixture.update(consumers())
                self.fields.update({name: BASE / name for name in ("capability", "admission", "promotion")})
        if task == "outage":
            self.fixture.update(outage())
            self.fields = {"pod": "api-1", "mode": "Служба сверки"}
        write(BASE / "responses", self.fixture)

    def command(self, step):
        return ["node", self.tool, step, "--context", CONTEXT]

    def plan(self, *, reject=False):
        result = BASE / "console.json"
        args = self.command("plan") + ["--output", result]
        if self.task not in ("watcher", "outage"):
            args.extend(["--action", self.task])
        if self.task == "freshness-activate":
            index = write(BASE / "proofs", [str(BASE / key) for key in ("admission", "promotion")])
            args.extend(["--job-proofs", index])
        for key, value in self.fields.items():
            if key not in ("admission", "promotion"):
                args.extend(["--" + key, "attestor" if key == "mode" else value])
        response = self.cli(args, ok=not reject)
        if reject:
            self.assertFalse(result.exists())
            self.assertTrue((BASE / "denied").exists(), response[:350])
            return
        return self.read_plan(result, response)

    def read_plan(self, path, message):
        self.assertEqual(path.stat().st_mode & 0o777, 0o600)
        plan = json.loads(path.read_bytes())
        self.assertIn(trust.fingerprint(plan), message)
        self.assertEqual(plan["context"], CONTEXT)
        if self.task == "watcher":
            self.assertEqual(plan["boundary"]["job"]["name"], JOB)
        elif self.task == "outage":
            self.assertEqual(len(plan["changes"]), 1)
            self.assertEqual(len(plan["changes"][0]["after"]["egress"][0]["to"]), 1)
        else:
            self.assertEqual(plan["action"], self.task)
            self.assertEqual(plan["revision"], self.fields["revision"])
        if self.task == "freshness-activate":
            self.assertEqual(len(plan["consumers"]), 13)
            self.assertEqual(len(plan["futureJobs"]["proofs"]), 2)
        return plan

    def invoke(self, action, confirm=None):
        button = self.button(action)
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)), action)
        with patch("tkinter.messagebox.askokcancel", return_value=bool(confirm)) as dialog:
            button.invoke()
            self.assertEqual(dialog.call_count, int(confirm is not None))
            if confirm is not None:
                self.assertEqual(dialog.call_args.kwargs["default"], "cancel")
                self.assertIn(uid(1), dialog.call_args.args[1])
                self.assertIn(trust.TOOLS[self.task][0], dialog.call_args.args[1])
                if not confirm:
                    return
            self.assertTrue(button.instate(("disabled",)))
            deadline = time.monotonic() + 30
            while button.instate(("disabled",)) and self.button("review").instate(("disabled",)):
                self.assertLess(time.monotonic(), deadline)
                self.window.update()
                time.sleep(0.01)
            self.window.update()
            message = self.status.cget("text")
            self.safe(message)
            self.assertFalse((BASE / "unexpected").exists())
            return message

    def exercise(self):
        self.fill("Операция", trust.TOOLS[self.task][0])
        self.window.update()
        self.fill("Шаг", "Собрать план")
        self.fill("Личный каталог (0700)", self.directory)
        for key, value in self.fields.items():
            label = (trust.FILES | trust.TEXT | {"mode": "Отключить на время"})[key]
            self.fill(label, value)
        self.mode("deny")
        self.plan(reject=True)
        self.mode("deny")
        self.assertIn(uid(1), self.invoke("review"))
        self.invoke("apply", False)
        self.assertFalse((BASE / "denied").exists())
        denied = self.invoke("apply", True)
        self.assertIn("План не подтверждён", denied)
        self.assertNotIn("Повтор этой попытки заблокирован", denied)
        self.assertTrue((BASE / "denied").exists())
        self.assertTrue(self.button("apply").instate(("disabled",)))
        self.assertFalse(list(self.directory.glob("*.json")))
        self.mode("normal")
        expected = self.plan()
        self.assertIn(uid(1), self.invoke("review"))
        result = self.invoke("apply", True)
        self.assertIn("План сохранён", result)
        plan_file, = self.directory.glob("authority-" + self.task + "-plan-*.json")
        self.assertIn(plan_file.name, result)
        actual = self.read_plan(plan_file, result)
        intent = "intentID" if self.task in ("abort", "status") else "intent"
        self.assertNotEqual(expected[intent], actual[intent])
        self.assertEqual(expected | {intent: actual[intent]}, actual)
        self.assertTrue(self.button("apply").instate(("disabled",)))
        self.followup(plan_file, actual)

    def completed(self, plan):
        # Подготовлены только ответы на чтение. Задания, команды ротации
        # и изменения правил сети ни консоль, ни мастер здесь не запускают.
        if self.task == "outage":
            return
        if self.task in ("status", "abort"):
            job = json.loads((BASE / "preview").read_bytes())
            self.assertEqual(job["metadata"]["annotations"]["kodex.dev/rotation-plan-sha256"], trust.fingerprint(plan))
            result = dict(status="EMPTY", observedAt="2026-12-29T00:00:00.000Z")
            if self.task == "abort":
                result.update(status="ABORTED", intentId=uid(15), protocolVersion=2,
                              sourceRevision=12, sourceDigestSHA256="a" * 64)
        else:
            template = self.fixture["job/internal-rpc-authority-migrate"]
            spec = json.loads(json.dumps(template["spec"]))
            del spec["ttlSecondsAfterFinished"]
            spec["backoffLimit"] = 0
            args = spec["template"]["spec"]["containers"][0]["args"]
            args[2] = self.task
            identity = plan["intent"]
            result = dict(version=1, maximumAgeSeconds=300)
            if self.task == "freshness-activate":
                args.extend(["--expected-version", "1", "--activation-id", identity,
                             "--confirm", "ACTIVATE-STAGING-AUTHORITY-FRESHNESS"])
                result.update(version=2, maximumAgeSeconds=30, activationId=identity)
            labels = {"kodex.dev/freshness-intent": identity, "kodex.dev/freshness-plan-sha256": trust.fingerprint(plan)}
            job = dict(spec=spec, metadata=dict(metadata("authority-freshness-" + identity, 17), annotations=labels))
        job["metadata"]["uid"] = uid(17)
        job["status"] = dict(succeeded=1)
        self.fixture["log"] = "job/" + job["metadata"]["name"]
        self.fixture[self.fixture["log"]] = job
        self.fixture["result"] = result
        write(BASE / "responses", self.fixture)

    def followup(self, plan_file, actual):
        watcher = self.task == "watcher"
        step = "watch" if watcher else "observe"
        args = self.command(step) + ["--plan", plan_file]
        if watcher:
            cli_proof = BASE / "claim"
            args.extend(["--proof", cli_proof, "--evidence", BASE / "evidence"])
        else:
            self.completed(actual)
        self.mode(step)
        expected = json.loads(self.cli(args))
        (BASE / "observed").unlink(missing_ok=True)
        self.fill("Шаг", trust.MODES[step])
        self.window.update()
        self.fill("План шага", plan_file)
        self.assertIn(trust.fingerprint(actual), self.invoke("review"))
        message = self.invoke("apply", True)
        if watcher:
            self.assertEqual(expected["status"], "PASS")
            self.assertIn("Проверка задания прошла", message)
            gui_proof, = self.directory.glob("*.proof.json")
            self.assertIn(gui_proof.name, message)
            cli = json.loads(cli_proof.read_bytes())
            gui = json.loads(gui_proof.read_bytes())
            self.assertEqual(cli | {"timestampUTC": gui["timestampUTC"]}, gui)
            self.assertEqual(gui["job"], JOB)
            self.assertEqual(gui["binarySHA256"], self.fixture["binaries"]["issuer"])
            self.assertIn("Исполнитель подтвердил завершение", self.invoke("receipt"))
        elif self.task == "outage":
            self.assertEqual(expected["states"], [dict(name="api-egress", state="RESTORED")])
            self.assertIn("Сетевые правила восстановлены", message)
        elif self.task.startswith("freshness"):
            self.assertEqual(expected["status"], "SUCCEEDED")
            self.assertEqual(expected["jobUID"], uid(17))
            self.assertIn("Версия · 2. Срок актуальности · 30 с" if self.task == "freshness-activate" else
                          "Версия · 1. Срок актуальности · 300 с", message)
        else:
            self.assertEqual(expected["phase"], "SUCCEEDED")
            self.assertEqual(expected["state"], self.fixture["result"])
            self.assertIn("Ротация · " + expected["state"]["status"], message)
            if self.task == "abort":
                self.assertIn(uid(15), message)
                self.assertIn("a" * 64, message)
        if not watcher:
            self.mode("foreign")
            self.cli(args, ok=False)
            self.assertIn(trust.fingerprint(actual), self.invoke("review"))
            self.assertIn("повторите сверку состояния с тем же планом", self.invoke("apply", True))
        self.assertFalse((BASE / "unexpected").exists())


if __name__ == "__main__":
    if Path.cwd() != Path("/src") or not (BASE / "fixture").samefile(CONFIG):
        raise SystemExit("Isolated fixture required")
    # В одноразовом процессе воспроизводим строгую маску запуска всего набора.
    os.umask(0o077)
    case = TrustEquivalence()
    case.prepare(sys.argv[1])
    case.open_tool("Состояние и восстановление доверия…", CONTEXT, CONFIG, case.exercise, "Политика RPC")
    print("PASS")
